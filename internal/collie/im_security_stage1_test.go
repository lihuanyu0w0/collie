package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	larkev "github.com/larksuite/oapi-sdk-go/v3/event"
	larkcallback "github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

func TestCrossChannelBlindApprovalCardBlockedAndExplicitCallbackAllowed(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	sec, err := openSecretStore(dir)
	if err != nil {
		t.Fatalf("openSecretStore: %v", err)
	}
	st := &State{
		Threads:   map[string]*Thread{mainThread: {ID: mainThread}},
		Workers:   map[string]*Worker{},
		Dismissed: map[string]bool{},
	}
	sp := &Super{
		db:      db,
		st:      st,
		secrets: sec,
		subs:    map[chan struct{}]bool{},
	}
	mgr := newIntegrationManager(sp, db, sec)
	sp.integrations = mgr
	sp.feishu = newFeishuAdapter(sp, mgr)
	sp.telegram = newTelegramAdapter(sp, mgr)
	sp.wechat = newWeChatAdapter(sp, mgr)
	mgr.Register(sp.feishu)
	mgr.Register(sp.telegram)
	mgr.Register(sp.wechat)

	ctx := context.Background()

	// Create an approval card bound to --approval-action (peer_send) and deliver it ONLY to Feishu.
	scope, err := normalizeApprovalScope(approvalActionPeerSend, "peer-bob", "", nil, []string{"确认发送", "取消"})
	if err != nil {
		t.Fatalf("normalizeApprovalScope: %v", err)
	}
	apvEntry, _, _, _, err := sp.postReplyWithRemind(
		mainThread, "是否向 Bob 发送上线知会？", "", "",
		[]string{"确认发送", "取消"}, false, nil, SourceMeta{}, false, false, "", nil, "", "", nil, scope,
	)
	if err != nil {
		t.Fatalf("postReplyWithRemind: %v", err)
	}
	if err := saveIntegrationMessage(db, IntegrationMessage{
		EntryID:    apvEntry.ID,
		Kind:       feishuKind,
		ChatID:     "oc_feishu_owner",
		ExternalID: "om_feishu_card_1",
		CreatedAt:  time.Now().Unix(),
	}); err != nil {
		t.Fatalf("saveIntegrationMessage feishu: %v", err)
	}

	assertStillPending := func(stage string) {
		t.Helper()
		rec, ok := sp.approvalStatusForEntry(apvEntry.ID)
		if !ok || rec.Status != approvalStatusPending {
			t.Fatalf("%s: approval status = (%+v, %v), want pending", stage, rec, ok)
		}
		sp.mu.Lock()
		e := sp.findEntryLocked(apvEntry.ID)
		pick := e.Pick
		sp.mu.Unlock()
		if pick != nil {
			t.Fatalf("%s: approval entry Pick mutated unexpectedly: %+v", stage, pick)
		}
	}

	// 1. Cross-channel forged Pick from Telegram (card was NEVER delivered to Telegram) -> REJECTED.
	tgSink := &managerSink{mgr: mgr, kind: telegramKind}
	if err := tgSink.EmitHuman(ctx, HumanEvent{
		Source:     telegramKind,
		DedupKey:   "tg_cross_1",
		Thread:     mainThread,
		From:       telegramKind,
		Text:       "确认发送",
		ReEntryID:  apvEntry.ID,
		Pick:       true,
		cardAction: true,
	}); err == nil {
		t.Fatal("expected cross-channel Telegram Pick for Feishu-only card to be rejected")
	}
	assertStillPending("after cross-channel telegram pick")

	// 2. Cross-channel forged Pick from WeChat (card was NEVER delivered to WeChat) -> REJECTED.
	wxSink := &managerSink{mgr: mgr, kind: wechatKind}
	if err := wxSink.EmitHuman(ctx, HumanEvent{
		Source:    wechatKind,
		DedupKey:  "wx_cross_1",
		Thread:    mainThread,
		From:      wechatKind,
		Text:      "确认发送",
		ReEntryID: apvEntry.ID,
		Pick:      true,
	}); err == nil {
		t.Fatal("expected cross-channel WeChat Pick for Feishu-only card to be rejected")
	}
	assertStillPending("after cross-channel wechat pick")

	// 3. Same-channel plain-text Pick (cardAction=false) on an --approval-action card -> REJECTED.
	fsSink := &managerSink{mgr: mgr, kind: feishuKind}
	if err := fsSink.EmitHuman(ctx, HumanEvent{
		Source:     feishuKind,
		DedupKey:   "fs_plain_pick_1",
		Thread:     mainThread,
		From:       feishuKind,
		Text:       "确认发送",
		ReEntryID:  apvEntry.ID,
		Pick:       true,
		cardAction: false,
	}); err == nil {
		t.Fatal("expected non-cardAction Pick on --approval-action card to be rejected")
	}
	assertStillPending("after non-cardAction pick on delivered channel")

	// 4. Plain-text bare digits ("1", "#1", "选1") entering from WeChat/Telegram stay normal chat text (Pick=false) and never activate approval.
	for i, bare := range []string{"1", "#1", "选1"} {
		if err := wxSink.EmitHuman(ctx, HumanEvent{
			Source:   wechatKind,
			DedupKey: "wx_bare_" + bare + "_" + string(rune('a'+i)),
			Thread:   mainThread,
			From:     wechatKind,
			Text:     bare,
		}); err != nil {
			t.Fatalf("plain bare text %q EmitHuman: %v", bare, err)
		}
	}
	assertStillPending("after WeChat bare digits")

	// 5. Legitimate explicit Feishu card callback (cardAction=true + delivered to Feishu) -> ACCEPTED and activates token.
	if err := fsSink.EmitHuman(ctx, HumanEvent{
		Source:     feishuKind,
		DedupKey:   "fs_card_ok_1",
		Thread:     mainThread,
		From:       feishuKind,
		Text:       "确认发送",
		ReEntryID:  apvEntry.ID,
		Pick:       true,
		cardAction: true,
	}); err != nil {
		t.Fatalf("legitimate Feishu cardAction Pick failed: %v", err)
	}
	rec, ok := sp.approvalStatusForEntry(apvEntry.ID)
	if !ok || rec.Status != approvalStatusActive {
		t.Fatalf("expected approval token activated by legitimate card callback, got (%+v, %v)", rec, ok)
	}

	// 6. Telegram inline button callback (handleCallbackQuery sets cardAction=true) on a Telegram-delivered approval card -> ACCEPTED.
	scopeTG, err := normalizeApprovalScope(approvalActionPeerSend, "peer-carol", "", nil, []string{"确认发给 Carol", "取消"})
	if err != nil {
		t.Fatalf("normalizeApprovalScope tg: %v", err)
	}
	tgApv, _, _, _, err := sp.postReplyWithRemind(
		mainThread, "是否向 Carol 发送更新？", "", "",
		[]string{"确认发给 Carol", "取消"}, false, nil, SourceMeta{}, false, false, "", nil, "", "", nil, scopeTG,
	)
	if err != nil {
		t.Fatalf("postReplyWithRemind tg: %v", err)
	}
	if err := saveIntegrationMessage(db, IntegrationMessage{
		EntryID:    tgApv.ID,
		Kind:       telegramKind,
		ChatID:     "10001",
		ExternalID: "555",
		CreatedAt:  time.Now().Unix(),
	}); err != nil {
		t.Fatalf("saveIntegrationMessage tg: %v", err)
	}
	tgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	t.Cleanup(tgSrv.Close)
	sp.telegram.apiBaseURL = tgSrv.URL
	tgCfg := TelegramConfig{ChatID: "10001", AllowedUserIDs: []int64{42}, Bidirectional: true}
	tgMarkup := buildTelegramOptionsMarkup(tgApv.ID, []string{"确认发给 Carol", "取消"})
	emitted := sp.telegram.handleCallbackQuery(ctx, tgSrv.Client(), "123:tok", tgCfg, 999, telegramUpdate{
		UpdateID: 100,
		CallbackQuery: &telegramCallbackQuery{
			ID:   "cb_tg_apv_1",
			From: &telegramUser{ID: 42},
			Data: tgMarkup.InlineKeyboard[0][0].CallbackData,
			Message: &telegramMessage{
				MessageID: 555,
				Chat:      telegramChat{ID: 10001, Type: "private"},
			},
		},
	}, tgSink)
	if !emitted {
		t.Fatal("expected legitimate Telegram inline callback to be emitted")
	}
	tgRec, ok := sp.approvalStatusForEntry(tgApv.ID)
	if !ok || tgRec.Status != approvalStatusActive {
		t.Fatalf("expected Telegram approval token active after inline button click, got (%+v, %v)", tgRec, ok)
	}
}

func TestTelegramAndWeChatBareDigitsNeverBlindPickApprovalCard(t *testing.T) {
	t.Parallel()

	// Verify both Telegram and WeChat Run loops emit bare digits ("1", "#1", "选1")
	// as plain text (Pick=false, ReEntryID="") even when a pending approval card exists.
	t.Run("telegram bare digits stay plain text", func(t *testing.T) {
		t.Parallel()
		var updatesServed atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case strings.HasSuffix(r.URL.Path, "/getMe"):
				_, _ = w.Write([]byte(`{"ok":true,"result":{"id":999,"is_bot":true,"first_name":"Collie","username":"collie_bot"}}`))
			case strings.HasSuffix(r.URL.Path, "/deleteWebhook"):
				_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
			case strings.HasSuffix(r.URL.Path, "/getUpdates"):
				if updatesServed.Add(1) == 1 {
					_, _ = w.Write([]byte(`{"ok":true,"result":[
						{"update_id":1,"message":{"message_id":10,"from":{"id":42},"chat":{"id":10001,"type":"private"},"text":"1"}},
						{"update_id":2,"message":{"message_id":11,"from":{"id":42},"chat":{"id":10001,"type":"private"},"text":"#1"}},
						{"update_id":3,"message":{"message_id":12,"from":{"id":42},"chat":{"id":10001,"type":"private"},"text":"选1"}}
					]}`))
					return
				}
				time.Sleep(15 * time.Millisecond)
				_, _ = w.Write([]byte(`{"ok":true,"result":[]}`))
			default:
				_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
			}
		}))
		t.Cleanup(srv.Close)

		dir := t.TempDir()
		db, _ := openDB(filepath.Join(dir, "herd.db"))
		t.Cleanup(func() { _ = db.Close() })
		sec, _ := openSecretStore(dir)
		sp := &Super{
			db: db,
			st: &State{
				Threads:   map[string]*Thread{mainThread: {ID: mainThread}},
				Workers:   map[string]*Worker{},
				Dismissed: map[string]bool{},
				Entries: []*Entry{{
					ID: "e_apv_99", Role: "collie", Thread: mainThread, At: time.Now(),
					Text: "批准外发？", Options: []string{"确认发送", "取消"}, ApprovalAction: approvalActionPeerSend,
				}},
			},
			secrets: sec,
			subs:    map[chan struct{}]bool{},
		}
		mgr := newIntegrationManager(sp, db, sec)
		tg := newTelegramAdapter(sp, mgr)
		tg.apiBaseURL = srv.URL
		tg.pollTimeoutSec = 0
		tg.pollIdleDelay = 10 * time.Millisecond
		mgr.Register(tg)
		cfgBytes, _ := json.Marshal(TelegramConfig{ChatID: "10001", AllowedUserIDs: []int64{42}, Bidirectional: true})
		mgr.mu.Lock()
		mgr.records[telegramKind] = IntegrationRecord{Kind: telegramKind, Enabled: true, Config: cfgBytes}
		mgr.mu.Unlock()
		sink := &recordingEventSink{}

		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		_ = tg.Run(ctx, IntegrationConfig{Kind: telegramKind, Enabled: true, Config: cfgBytes, Secrets: map[string]string{"bot_token": "123456789:tok"}}, sink)

		evs := sink.humanEvents()
		if len(evs) != 3 {
			t.Fatalf("telegram emitted %d events, want 3: %+v", len(evs), evs)
		}
		for _, ev := range evs {
			if ev.Pick || ev.ReEntryID != "" {
				t.Fatalf("telegram bare digit %q must NOT trigger Pick or bind ReEntryID: %+v", ev.Text, ev)
			}
		}
	})

	t.Run("wechat bare digits stay plain text", func(t *testing.T) {
		t.Parallel()
		var polls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if strings.Contains(r.URL.Path, "getupdates") {
				if polls.Add(1) == 1 {
					_, _ = w.Write([]byte(`{"ret":0,"get_updates_buf":"buf1","msgs":[
						{"message_id":"m1","seq":1,"from_user_id":"wx_owner","message_type":1,"context_token":"ctx_1","item_list":[{"type":1,"text_item":{"text":"1"}}]},
						{"message_id":"m2","seq":2,"from_user_id":"wx_owner","message_type":1,"context_token":"ctx_1","item_list":[{"type":1,"text_item":{"text":"#1"}}]},
						{"message_id":"m3","seq":3,"from_user_id":"wx_owner","message_type":1,"context_token":"ctx_1","item_list":[{"type":1,"text_item":{"text":"选1"}}]}
					]}`))
					return
				}
				time.Sleep(15 * time.Millisecond)
				_, _ = w.Write([]byte(`{"ret":0,"get_updates_buf":"buf1","msgs":[]}`))
				return
			}
			_, _ = w.Write([]byte(`{"ret":0}`))
		}))
		t.Cleanup(srv.Close)

		dir := t.TempDir()
		db, _ := openDB(filepath.Join(dir, "herd.db"))
		t.Cleanup(func() { _ = db.Close() })
		sec, _ := openSecretStore(dir)
		sp := &Super{
			db: db,
			st: &State{
				Threads:   map[string]*Thread{mainThread: {ID: mainThread}},
				Workers:   map[string]*Worker{},
				Dismissed: map[string]bool{},
				Entries: []*Entry{{
					ID: "e_apv_100", Role: "collie", Thread: mainThread, At: time.Now(),
					Text: "批准外发？", Options: []string{"确认发送", "取消"}, ApprovalAction: approvalActionPeerSend,
				}},
			},
			secrets: sec,
			subs:    map[chan struct{}]bool{},
		}
		mgr := newIntegrationManager(sp, db, sec)
		wx := newWeChatAdapter(sp, mgr)
		wx.baseURLOverride = srv.URL
		wx.pollIdleDelay = 10 * time.Millisecond
		mgr.Register(wx)
		cfgBytes, _ := json.Marshal(WeChatConfig{ILinkUserID: "wx_owner", ILinkBotID: "wx_bot", Bidirectional: true})
		mgr.mu.Lock()
		mgr.records[wechatKind] = IntegrationRecord{Kind: wechatKind, Enabled: true, Config: cfgBytes}
		mgr.mu.Unlock()
		sink := &recordingEventSink{}

		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		_ = wx.Run(ctx, IntegrationConfig{Kind: wechatKind, Enabled: true, Config: cfgBytes, Secrets: map[string]string{"bot_token": "wx_tok"}}, sink)

		evs := sink.humanEvents()
		if len(evs) != 3 {
			t.Fatalf("wechat emitted %d events, want 3: %+v", len(evs), evs)
		}
		for _, ev := range evs {
			if ev.Pick || ev.ReEntryID != "" {
				t.Fatalf("wechat bare digit %q must NOT trigger Pick or bind ReEntryID: %+v", ev.Text, ev)
			}
		}
	})
}

func TestFeishuAllowSenderFailClosedAndPairingWindow(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	sec, err := openSecretStore(dir)
	if err != nil {
		t.Fatalf("openSecretStore: %v", err)
	}
	sp := &Super{
		db:      db,
		st:      &State{Threads: map[string]*Thread{mainThread: {ID: mainThread}}, Workers: map[string]*Worker{}, Dismissed: map[string]bool{}},
		secrets: sec,
		subs:    map[chan struct{}]bool{},
	}
	mgr := newIntegrationManager(sp, db, sec)
	fa := newFeishuAdapter(sp, mgr)
	mgr.Register(fa)

	emptyCfg := FeishuConfig{AppID: "cli_empty", AllowOpenIDs: nil}
	if fa.allowSender(emptyCfg, "ou_stranger") {
		t.Fatal("allowSender must fail closed when AllowOpenIDs is empty")
	}
	if fa.allowSender(emptyCfg, "") {
		t.Fatal("allowSender must reject empty openID")
	}

	fa.mu.Lock()
	fa.activeCfg = emptyCfg
	fa.mu.Unlock()

	sink := &recordingEventSink{}
	ctx := context.Background()

	mkDM := func(evID, msgID, openID, text string) *larkim.P2MessageReceiveV1 {
		return &larkim.P2MessageReceiveV1{
			EventV2Base: &larkev.EventV2Base{Header: &larkev.EventHeader{EventID: evID}},
			Event: &larkim.P2MessageReceiveV1Data{
				Sender: &larkim.EventSender{SenderId: &larkim.UserId{OpenId: strPtr(openID)}},
				Message: &larkim.EventMessage{
					MessageId:   strPtr(msgID),
					ChatId:      strPtr("oc_p2p_1"),
					ChatType:    strPtr("p2p"),
					MessageType: strPtr("text"),
					Content:     strPtr(`{"text":"` + text + `"}`),
				},
			},
		}
	}

	// 1. Outside pairing window with empty AllowOpenIDs -> dropped.
	if err := fa.handleMessageReceive(ctx, mkDM("evt_fc_1", "om_fc_1", "ou_stranger", "hi"), sink); err != nil {
		t.Fatalf("handleMessageReceive: %v", err)
	}
	if got := len(sink.humanEvents()); got != 0 {
		t.Fatalf("expected 0 events when AllowOpenIDs is empty outside pairing window, got %d", got)
	}

	// 2. Card action with empty AllowOpenIDs -> rejected with warning toast.
	cardResp, err := fa.handleCardAction(ctx, &larkcallback.CardActionTriggerEvent{
		EventV2Base: &larkev.EventV2Base{Header: &larkev.EventHeader{EventID: "evt_card_fc"}},
		Event: &larkcallback.CardActionTriggerRequest{
			Operator: &larkcallback.Operator{OpenID: "ou_stranger"},
			Action:   &larkcallback.CallBackAction{Value: map[string]any{"action": "test_ping"}},
		},
	}, sink)
	if err != nil || cardResp == nil || cardResp.Toast == nil || cardResp.Toast.Type != "warning" {
		t.Fatalf("expected warning rejection for card action with empty AllowOpenIDs, got resp=%+v err=%v", cardResp, err)
	}

	// 3. Explicit 2-minute pairing window captures owner OpenID and persists allowlist.
	fa.mu.Lock()
	fa.pairUntil = time.Now().Add(feishuDefaultPairWindow)
	fa.mu.Unlock()
	if err := fa.handleMessageReceive(ctx, mkDM("evt_pair_1", "om_pair_1", "ou_real_owner", "pair me"), sink); err != nil {
		t.Fatalf("handleMessageReceive pairing: %v", err)
	}
	if len(sink.humanEvents()) != 0 {
		t.Fatalf("pairing capture message should complete pairing without emitting normal chat event")
	}

	// 4. After pairing: owner allowed, stranger still rejected.
	if err := fa.handleMessageReceive(ctx, mkDM("evt_after_1", "om_after_1", "ou_real_owner", "hello"), sink); err != nil {
		t.Fatalf("handleMessageReceive owner: %v", err)
	}
	if err := fa.handleMessageReceive(ctx, mkDM("evt_after_2", "om_after_2", "ou_stranger", "sneak"), sink); err != nil {
		t.Fatalf("handleMessageReceive stranger: %v", err)
	}
	evs := sink.humanEvents()
	if len(evs) != 1 || evs[0].Text != "hello" {
		t.Fatalf("after pairing expected only owner event, got %+v", evs)
	}
}

func TestWeChatOnboardClosesOnHubExitWithoutGoroutineLeak(t *testing.T) {
	t.Parallel()

	var pollCount atomic.Int32
	polledOnce := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "get_bot_qrcode"):
			_, _ = w.Write([]byte(`{"ret":0,"qrcode":"qr_ticket_1","qrcode_img_content":"https://ilinkai.weixin.qq.com/qr/1"}`))
		case strings.Contains(r.URL.Path, "get_qrcode_status"):
			if pollCount.Add(1) == 1 {
				select {
				case polledOnce <- struct{}{}:
				default:
				}
			}
			_, _ = w.Write([]byte(`{"ret":0,"status":"wait"}`))
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	sec, err := openSecretStore(dir)
	if err != nil {
		t.Fatalf("openSecretStore: %v", err)
	}
	sp := &Super{
		dir:     dir,
		s:       &Server{home: dir, node: true},
		db:      db,
		st:      &State{Threads: map[string]*Thread{mainThread: {ID: mainThread}}, Workers: map[string]*Worker{}, Dismissed: map[string]bool{}},
		secrets: sec,
		subs:    map[chan struct{}]bool{},
	}
	mgr := newIntegrationManager(sp, db, sec)
	ob := newWeChatOnboarder(sp, mgr)
	ob.baseURLOverride = srv.URL
	ob.httpClient = srv.Client()
	ob.pollInterval = 15 * time.Millisecond
	sp.integrations = mgr
	sp.wechatOnboard = ob

	view, err := ob.Start(context.Background(), WeChatOnboardStartRequest{})
	if err != nil || view.State != wechatOnboardStateWaiting {
		t.Fatalf("ob.Start: view=%+v err=%v", view, err)
	}
	select {
	case <-polledOnce:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for first QR status poll")
	}

	runCtx, cancelRun := context.WithCancel(context.Background())
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		sp.Run(runCtx)
	}()
	time.Sleep(30 * time.Millisecond)
	cancelRun()

	select {
	case <-runDone:
	case <-time.After(5 * time.Second):
		t.Fatal("Super.Run did not exit cleanly after ctx cancel")
	}

	if st := ob.Status(); st.State != wechatOnboardStateIdle {
		t.Fatalf("wechatOnboard state after hub exit = %q, want idle", st.State)
	}
	afterExit := pollCount.Load()
	time.Sleep(80 * time.Millisecond)
	if got := pollCount.Load(); got != afterExit {
		t.Fatalf("wechatOnboard pollLoop leaked after hub exit: polls grew from %d to %d", afterExit, got)
	}
	if _, err := ob.Start(context.Background(), WeChatOnboardStartRequest{}); err == nil {
		t.Fatal("wechatOnboard.Start after Close should fail")
	}
}

func TestIntegrationPolicyLocalOnlyAndDisabledIntegrations(t *testing.T) {
	// Uses t.Setenv; do not mark t.Parallel().
	t.Run("COLLIE_LOCAL_ONLY=1 disables third-party cloud relays but keeps P2P Pals", func(t *testing.T) {
		t.Setenv(collieLocalOnlyEnv, "1")
		t.Setenv(collieDisabledIntegrationsEnv, "")

		dir := t.TempDir()
		srv := &Server{home: dir, token: "test-master-token-localonly"}
		sp, err := newSuper(srv, dir)
		if err != nil {
			t.Fatalf("newSuper: %v", err)
		}
		t.Cleanup(func() {
			sp.closeReadDB()
			if sp.db != nil {
				_ = sp.db.Close()
			}
		})
		srv.sup = sp

		// Built-in cloud integrations must NOT be registered; P2P Pals MUST stay active.
		for _, kind := range []string{feishuKind, telegramKind, wechatKind, "github"} {
			if sp.integrations.Adapter(kind) != nil {
				t.Fatalf("COLLIE_LOCAL_ONLY=1 must not register %q", kind)
			}
		}
		if sp.feishu != nil || sp.telegram != nil || sp.wechat != nil || sp.feishuOnboard != nil || sp.wechatOnboard != nil {
			t.Fatalf("COLLIE_LOCAL_ONLY=1 must not instantiate cloud IM adapters/onboarders")
		}
		if sp.peers == nil {
			t.Fatal("COLLIE_LOCAL_ONLY=1 must preserve local P2P Pals manager")
		}

		// GET /api/super/integrations exposes policy and omits cloud integrations.
		req := httptest.NewRequest(http.MethodGet, "/api/super/integrations", nil)
		rec := httptest.NewRecorder()
		srv.superIntegrations(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET integrations status=%d body=%s", rec.Code, rec.Body.String())
		}
		var listPayload struct {
			Integrations []IntegrationView     `json:"integrations"`
			Policy       IntegrationPolicyView `json:"policy"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &listPayload); err != nil {
			t.Fatalf("unmarshal integrations: %v", err)
		}
		if !listPayload.Policy.LocalOnly || len(listPayload.Integrations) != 0 {
			t.Fatalf("unexpected local-only payload: %+v", listPayload)
		}

		// Configuration, onboarding, pairing, probe, test, and webhook test endpoints all return 403.
		checks := []struct {
			name    string
			handler func(http.ResponseWriter, *http.Request)
			method  string
			path    string
			kind    string
			body    string
		}{
			{"save feishu", srv.superSaveIntegration, http.MethodPost, "/api/super/integrations/feishu", "feishu", `{"enabled":true}`},
			{"test telegram", srv.superTestIntegration, http.MethodPost, "/api/super/integrations/telegram/test", "telegram", `{}`},
			{"probe feishu", srv.superProbeIntegration, http.MethodPost, "/api/super/integrations/feishu/probe", "feishu", `{}`},
			{"sample github", srv.superSampleIntegration, http.MethodPost, "/api/super/integrations/github/sample", "github", `{}`},
			{"feishu pair", srv.superFeishuPair, http.MethodPost, "/api/super/integrations/feishu/pair", "", `{}`},
			{"feishu onboard", srv.superFeishuOnboardStart, http.MethodPost, "/api/super/integrations/feishu/onboard", "", `{}`},
			{"wechat onboard", srv.superWeChatOnboardStart, http.MethodPost, "/api/super/integrations/wechat/onboard", "", `{}`},
			{"notify test", srv.superTestNotify, http.MethodPost, "/api/super/notify/test", "", `{"url":"https://example.com/hook"}`},
			{"patch settings notify_webhook", srv.superPatchSettings, http.MethodPatch, "/api/super/settings", "", `{"notify_webhook":"https://example.com/hook"}`},
			{"patch settings notify_lark", srv.superPatchSettings, http.MethodPatch, "/api/super/settings", "", `{"notify_lark":true}`},
			{"post settings notify_webhook", srv.superSaveSettings, http.MethodPost, "/api/super/settings", "", `{"settings":{"notify_webhook":"https://example.com/hook"}}`},
			{"post settings notify_lark", srv.superSaveSettings, http.MethodPost, "/api/super/settings", "", `{"settings":{"notify_lark":true}}`},
		}
		for _, tc := range checks {
			r := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
			if tc.kind != "" {
				r.SetPathValue("kind", tc.kind)
			}
			w := httptest.NewRecorder()
			tc.handler(w, r)
			if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "integration_disabled_by_policy") {
				t.Fatalf("%s: expected 403 integration_disabled_by_policy, got %d %s", tc.name, w.Code, w.Body.String())
			}
		}

		// Clearing webhook / disabling notify_lark remains allowed under policy.
		clrReq := httptest.NewRequest(http.MethodPatch, "/api/super/settings", bytes.NewBufferString(`{"notify_webhook":"","notify_lark":false}`))
		clrRec := httptest.NewRecorder()
		srv.superPatchSettings(clrRec, clrReq)
		if clrRec.Code != http.StatusOK {
			t.Fatalf("clearing notify_webhook/notify_lark under policy status=%d body=%s", clrRec.Code, clrRec.Body.String())
		}

		// Inbound /hooks/{feishu,github} (and X-GitHub-Event header) return 403, while local /hooks/ci stays 202.
		hookKey := srv.hookKey()
		for _, tc := range []struct {
			name   string
			source string
			header map[string]string
			body   string
		}{
			{"feishu url_verification", "feishu", nil, `{"type":"url_verification","challenge":"ch_123"}`},
			{"lark alias", "lark", nil, `{"type":"url_verification","challenge":"ch_456"}`},
			{"github webhook", "github", map[string]string{"X-GitHub-Event": "issues"}, `{"action":"opened","issue":{"title":"bug"}}`},
			{"github via custom path header", "custom", map[string]string{"X-GitHub-Event": "issues"}, `{"action":"opened","issue":{"title":"bug"}}`},
		} {
			hr := httptest.NewRequest(http.MethodPost, "/hooks/"+tc.source+"?key="+hookKey, bytes.NewBufferString(tc.body))
			hr.SetPathValue("source", tc.source)
			for k, v := range tc.header {
				hr.Header.Set(k, v)
			}
			hw := httptest.NewRecorder()
			srv.webhook(hw, hr)
			if hw.Code != http.StatusForbidden || !strings.Contains(hw.Body.String(), "integration_disabled_by_policy") {
				t.Fatalf("inbound hook %s: expected 403 integration_disabled_by_policy, got %d %s", tc.name, hw.Code, hw.Body.String())
			}
		}
		ciReq := httptest.NewRequest(http.MethodPost, "/hooks/ci?key="+hookKey, bytes.NewBufferString(`{"text":"local build finished"}`))
		ciReq.SetPathValue("source", "ci")
		ciRec := httptest.NewRecorder()
		srv.webhook(ciRec, ciReq)
		if ciRec.Code != http.StatusAccepted {
			t.Fatalf("local /hooks/ci under COLLIE_LOCAL_ONLY=1 status=%d body=%s, want 202", ciRec.Code, ciRec.Body.String())
		}

		// Outbound webhook notifications must also be suppressed in local-only mode.
		var whHits atomic.Int32
		whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			whHits.Add(1)
			w.WriteHeader(200)
		}))
		t.Cleanup(whSrv.Close)
		sp.mu.Lock()
		sp.st.Settings.NotifyWebhook = whSrv.URL
		sp.st.Settings.AlwaysNotify = true
		sp.notifyAt = time.Now().Add(-time.Minute)
		sp.notifyBuf = []notice{{entryID: "e_lo_1", text: "must not leave local hub"}}
		sp.mu.Unlock()
		sp.sendNotifications()
		if whHits.Load() != 0 {
			t.Fatalf("COLLIE_LOCAL_ONLY=1 leaked webhook notification (%d hits)", whHits.Load())
		}
	})

	t.Run("COLLIE_DISABLED_INTEGRATIONS selectively disables named kinds only", func(t *testing.T) {
		t.Setenv(collieLocalOnlyEnv, "")
		t.Setenv(collieDisabledIntegrationsEnv, "wechat, telegram")

		dir := t.TempDir()
		srv := &Server{home: dir, token: "test-master-token-selective"}
		sp, err := newSuper(srv, dir)
		if err != nil {
			t.Fatalf("newSuper: %v", err)
		}
		t.Cleanup(func() {
			sp.closeReadDB()
			if sp.db != nil {
				_ = sp.db.Close()
			}
		})
		srv.sup = sp

		if sp.integrations.Adapter(wechatKind) != nil || sp.integrations.Adapter(telegramKind) != nil {
			t.Fatal("disabled kinds wechat/telegram must not be registered")
		}
		if sp.integrations.Adapter(feishuKind) == nil || sp.integrations.Adapter("github") == nil {
			t.Fatal("non-disabled kinds feishu/github must remain registered")
		}

		// Disabled wechat onboard -> 403.
		r := httptest.NewRequest(http.MethodPost, "/api/super/integrations/wechat/onboard", bytes.NewBufferString(`{}`))
		w := httptest.NewRecorder()
		srv.superWeChatOnboardStart(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatalf("disabled wechat onboard status=%d, want 403", w.Code)
		}

		// Disabled telegram save -> 403.
		r2 := httptest.NewRequest(http.MethodPost, "/api/super/integrations/telegram", bytes.NewBufferString(`{"enabled":true}`))
		r2.SetPathValue("kind", telegramKind)
		w2 := httptest.NewRecorder()
		srv.superSaveIntegration(w2, r2)
		if w2.Code != http.StatusForbidden {
			t.Fatalf("disabled telegram save status=%d, want 403", w2.Code)
		}
	})

	t.Run("COLLIE_DISABLED_INTEGRATIONS=feishu,webhook closes settings, notify test, runtime webhook, and hooks", func(t *testing.T) {
		t.Setenv(collieLocalOnlyEnv, "")
		t.Setenv(collieDisabledIntegrationsEnv, "feishu,webhook")

		dir := t.TempDir()
		srv := &Server{home: dir, token: "test-master-token-wh-feishu"}
		sp, err := newSuper(srv, dir)
		if err != nil {
			t.Fatalf("newSuper: %v", err)
		}
		t.Cleanup(func() {
			sp.closeReadDB()
			if sp.db != nil {
				_ = sp.db.Close()
			}
		})
		srv.sup = sp

		for _, tc := range []struct {
			name    string
			handler func(http.ResponseWriter, *http.Request)
			method  string
			path    string
			body    string
		}{
			{"patch notify_webhook", srv.superPatchSettings, http.MethodPatch, "/api/super/settings", `{"notify_webhook":"https://example.com/hook"}`},
			{"patch notify_lark", srv.superPatchSettings, http.MethodPatch, "/api/super/settings", `{"notify_lark":true}`},
			{"test notify webhook", srv.superTestNotify, http.MethodPost, "/api/super/notify/test", `{"url":"https://example.com/hook"}`},
		} {
			req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
			rec := httptest.NewRecorder()
			tc.handler(rec, req)
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "integration_disabled_by_policy") {
				t.Fatalf("%s: expected 403, got %d %s", tc.name, rec.Code, rec.Body.String())
			}
		}

		hookKey := srv.hookKey()
		for _, src := range []string{"feishu", "lark"} {
			hr := httptest.NewRequest(http.MethodPost, "/hooks/"+src+"?key="+hookKey, bytes.NewBufferString(`{"type":"url_verification","challenge":"abc"}`))
			hr.SetPathValue("source", src)
			hw := httptest.NewRecorder()
			srv.webhook(hw, hr)
			if hw.Code != http.StatusForbidden {
				t.Fatalf("/hooks/%s status=%d, want 403", src, hw.Code)
			}
		}
		// Non-disabled github webhook remains allowed.
		ghReq := httptest.NewRequest(http.MethodPost, "/hooks/github?key="+hookKey, bytes.NewBufferString(`{"text":"issue opened"}`))
		ghReq.SetPathValue("source", "github")
		ghRec := httptest.NewRecorder()
		srv.webhook(ghRec, ghReq)
		if ghRec.Code != http.StatusAccepted {
			t.Fatalf("enabled /hooks/github status=%d, want 202", ghRec.Code)
		}

		// Runtime outbound webhook suppressed when webhook is in COLLIE_DISABLED_INTEGRATIONS.
		var whHits atomic.Int32
		whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			whHits.Add(1)
			w.WriteHeader(200)
		}))
		t.Cleanup(whSrv.Close)
		sp.mu.Lock()
		sp.st.Settings.NotifyWebhook = whSrv.URL
		sp.st.Settings.AlwaysNotify = true
		sp.notifyAt = time.Now().Add(-time.Minute)
		sp.notifyBuf = []notice{{entryID: "e_wh_dis_1", text: "blocked webhook"}}
		sp.mu.Unlock()
		sp.sendNotifications()
		if whHits.Load() != 0 {
			t.Fatalf("disabled webhook still fired (%d hits)", whHits.Load())
		}
	})
}

type slowDeliveryStubAdapter struct {
	kind    string
	gate    <-chan struct{}
	failErr error
}

func (a *slowDeliveryStubAdapter) Kind() string { return a.kind }
func (a *slowDeliveryStubAdapter) Run(ctx context.Context, _ IntegrationConfig, _ EventSink) error {
	<-ctx.Done()
	return nil
}
func (a *slowDeliveryStubAdapter) Health() IntegrationHealth {
	return IntegrationHealth{State: HealthConnected}
}
func (a *slowDeliveryStubAdapter) Test(_ context.Context, _ IntegrationConfig) TestResult {
	return TestResult{OK: true}
}
func (a *slowDeliveryStubAdapter) SendReply(ctx context.Context, e *Entry, _ string) (OutboundReceipt, error) {
	if a.gate != nil {
		select {
		case <-a.gate:
		case <-ctx.Done():
			return OutboundReceipt{}, ctx.Err()
		}
	}
	if a.failErr != nil {
		return OutboundReceipt{}, a.failErr
	}
	return OutboundReceipt{Kind: a.kind, ChatID: "chat-slow", ExternalID: "ext-" + e.ID}, nil
}
func (a *slowDeliveryStubAdapter) SyncResolved(_ context.Context, _ OutboundReceipt, _ string) error {
	return nil
}

func TestEmitHumanInFlightDeliveryProofRaceAndFailedSendFailClosed(t *testing.T) {
	t.Parallel()

	t.Run("immediate callback waits for in-flight SendReply and succeeds", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		db, err := openDB(filepath.Join(dir, "herd.db"))
		if err != nil {
			t.Fatalf("openDB: %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		sec, _ := openSecretStore(dir)
		st := &State{Threads: map[string]*Thread{mainThread: {ID: mainThread}}, Workers: map[string]*Worker{}, Dismissed: map[string]bool{}}
		sp := &Super{db: db, st: st, secrets: sec, subs: map[chan struct{}]bool{}}
		mgr := newIntegrationManager(sp, db, sec)
		sp.integrations = mgr

		gate := make(chan struct{})
		stub := &slowDeliveryStubAdapter{kind: feishuKind, gate: gate}
		mgr.Register(stub)
		mgr.mu.Lock()
		mgr.records[feishuKind] = IntegrationRecord{Kind: feishuKind, Enabled: true}
		mgr.mu.Unlock()

		entry, _, _, _, err := sp.postReplyWithRemind(
			mainThread, "是否继续发布？", "", "", []string{"继续", "取消"},
			false, nil, SourceMeta{}, false, false, "", nil, "", "", nil, approvalScope{},
		)
		if err != nil {
			t.Fatalf("postReplyWithRemind: %v", err)
		}
		sp.startInstantReply(entry, "", false)

		sink := &managerSink{mgr: mgr, kind: feishuKind}
		errCh := make(chan error, 1)
		go func() {
			errCh <- sink.EmitHuman(context.Background(), HumanEvent{
				Source:     feishuKind,
				DedupKey:   "cb_inflight_ok",
				Thread:     mainThread,
				From:       feishuKind,
				Text:       "继续",
				ReEntryID:  entry.ID,
				Pick:       true,
				cardAction: true,
			})
		}()

		time.Sleep(40 * time.Millisecond)
		close(gate)
		if err := <-errCh; err != nil {
			t.Fatalf("EmitHuman during in-flight delivery failed: %v", err)
		}
	})

	t.Run("failed in-flight SendReply still fails closed", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		db, err := openDB(filepath.Join(dir, "herd.db"))
		if err != nil {
			t.Fatalf("openDB: %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		sec, _ := openSecretStore(dir)
		st := &State{Threads: map[string]*Thread{mainThread: {ID: mainThread}}, Workers: map[string]*Worker{}, Dismissed: map[string]bool{}}
		sp := &Super{db: db, st: st, secrets: sec, subs: map[chan struct{}]bool{}}
		mgr := newIntegrationManager(sp, db, sec)
		sp.integrations = mgr

		gate := make(chan struct{})
		stub := &slowDeliveryStubAdapter{kind: feishuKind, gate: gate, failErr: errors.New("simulated network error")}
		mgr.Register(stub)
		mgr.mu.Lock()
		mgr.records[feishuKind] = IntegrationRecord{Kind: feishuKind, Enabled: true}
		mgr.mu.Unlock()

		entry, _, _, _, err := sp.postReplyWithRemind(
			mainThread, "是否继续？", "", "", []string{"继续", "取消"},
			false, nil, SourceMeta{}, false, false, "", nil, "", "", nil, approvalScope{},
		)
		if err != nil {
			t.Fatalf("postReplyWithRemind: %v", err)
		}
		sp.startInstantReply(entry, "", false)

		sink := &managerSink{mgr: mgr, kind: feishuKind}
		errCh := make(chan error, 1)
		go func() {
			errCh <- sink.EmitHuman(context.Background(), HumanEvent{
				Source:     feishuKind,
				DedupKey:   "cb_inflight_fail",
				Thread:     mainThread,
				From:       feishuKind,
				Text:       "继续",
				ReEntryID:  entry.ID,
				Pick:       true,
				cardAction: true,
			})
		}()

		time.Sleep(40 * time.Millisecond)
		close(gate)
		if err := <-errCh; err == nil {
			t.Fatal("expected EmitHuman to fail closed when in-flight SendReply failed")
		}
	})
}

func TestEmitHumanDeliveryProofStrictlyBoundToSinkKind(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	sec, _ := openSecretStore(dir)
	st := &State{Threads: map[string]*Thread{mainThread: {ID: mainThread}}, Workers: map[string]*Worker{}, Dismissed: map[string]bool{}}
	sp := &Super{db: db, st: st, secrets: sec, subs: map[chan struct{}]bool{}}
	mgr := newIntegrationManager(sp, db, sec)
	sp.integrations = mgr

	entry, _, _, _, err := sp.postReplyWithRemind(
		mainThread, "是否发布？", "", "", []string{"发布", "取消"},
		false, nil, SourceMeta{}, false, false, "", nil, "", "", nil, approvalScope{},
	)
	if err != nil {
		t.Fatalf("postReplyWithRemind: %v", err)
	}
	if err := saveIntegrationMessage(db, IntegrationMessage{
		EntryID: entry.ID, Kind: feishuKind, ChatID: "oc_fs", ExternalID: "om_fs_1", CreatedAt: time.Now().Unix(),
	}); err != nil {
		t.Fatalf("saveIntegrationMessage: %v", err)
	}

	// WeChat sink spoofing ev.Source=feishuKind must be rejected.
	wxSink := &managerSink{mgr: mgr, kind: wechatKind}
	if err := wxSink.EmitHuman(context.Background(), HumanEvent{
		Source:     feishuKind,
		DedupKey:   "spoof_src_1",
		Thread:     mainThread,
		From:       feishuKind,
		Text:       "发布",
		ReEntryID:  entry.ID,
		Pick:       true,
		cardAction: true,
	}); err == nil || !strings.Contains(err.Error(), "does not match adapter channel") {
		t.Fatalf("expected source mismatch rejection, got err=%v", err)
	}

	// WeChat sink omitting ev.Source must query wechatKind (not feishuKind) and fail closed.
	if err := wxSink.EmitHuman(context.Background(), HumanEvent{
		Source:     "",
		DedupKey:   "spoof_src_2",
		Thread:     mainThread,
		From:       wechatKind,
		Text:       "发布",
		ReEntryID:  entry.ID,
		Pick:       true,
		cardAction: true,
	}); err == nil || !strings.Contains(err.Error(), "not delivered to channel") {
		t.Fatalf("expected undelivered channel rejection for empty ev.Source, got err=%v", err)
	}
}

func TestTelegramCallbackFailurePreservesButtonsAndSkipsResolved(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	sec, _ := openSecretStore(dir)
	st := &State{Threads: map[string]*Thread{mainThread: {ID: mainThread}}, Workers: map[string]*Worker{}, Dismissed: map[string]bool{}}
	sp := &Super{db: db, st: st, secrets: sec, subs: map[chan struct{}]bool{}}
	mgr := newIntegrationManager(sp, db, sec)
	sp.integrations = mgr
	tg := newTelegramAdapter(sp, mgr)
	mgr.Register(tg)

	entry, _, _, _, err := sp.postReplyWithRemind(
		mainThread, "选择策略", "", "", []string{"方案 A", "方案 B"},
		false, nil, SourceMeta{}, false, false, "", nil, "", "", nil, approvalScope{},
	)
	if err != nil {
		t.Fatalf("postReplyWithRemind: %v", err)
	}
	// Intentionally do NOT persist a telegram integration_messages record so EmitHuman rejects.
	var mu sync.Mutex
	var answerTexts []string
	var editMarkupCalls int
	tgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/answerCallbackQuery"):
			var body struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(raw, &body)
			answerTexts = append(answerTexts, body.Text)
		case strings.HasSuffix(r.URL.Path, "/editMessageReplyMarkup"):
			editMarkupCalls++
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	t.Cleanup(tgSrv.Close)

	tg.apiBaseURL = tgSrv.URL
	tgCfg := TelegramConfig{ChatID: "10001", AllowedUserIDs: []int64{42}, Bidirectional: true}
	markup := buildTelegramOptionsMarkup(entry.ID, []string{"方案 A", "方案 B"})
	tgSink := &managerSink{mgr: mgr, kind: telegramKind}

	emitted := tg.handleCallbackQuery(context.Background(), tgSrv.Client(), "123:tok", tgCfg, 999, telegramUpdate{
		UpdateID: 200,
		CallbackQuery: &telegramCallbackQuery{
			ID:   "cb_fail_1",
			From: &telegramUser{ID: 42},
			Data: markup.InlineKeyboard[0][0].CallbackData,
			Message: &telegramMessage{
				MessageID: 777,
				Chat:      telegramChat{ID: 10001, Type: "private"},
			},
		},
	}, tgSink)
	if emitted {
		t.Fatal("expected handleCallbackQuery to return false when EmitHuman fails")
	}

	mu.Lock()
	answers := append([]string(nil), answerTexts...)
	edits := editMarkupCalls
	mu.Unlock()
	if edits != 0 {
		t.Fatalf("expected inline buttons to be preserved on EmitHuman error, got %d editMessageReplyMarkup calls", edits)
	}
	if len(answers) != 1 || strings.HasPrefix(answers[0], "Selected:") || !strings.Contains(answers[0], "Failed") {
		t.Fatalf("unexpected answerCallbackQuery texts: %+v", answers)
	}
}

func TestFeishuPairingAtomicRaceCancelExpiryAndCode(t *testing.T) {
	t.Parallel()

	newEnv := func(t *testing.T) (*FeishuAdapter, *recordingEventSink) {
		t.Helper()
		dir := t.TempDir()
		db, err := openDB(filepath.Join(dir, "herd.db"))
		if err != nil {
			t.Fatalf("openDB: %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		sec, _ := openSecretStore(dir)
		sp := &Super{
			db:      db,
			st:      &State{Threads: map[string]*Thread{mainThread: {ID: mainThread}}, Workers: map[string]*Worker{}, Dismissed: map[string]bool{}},
			secrets: sec,
			subs:    map[chan struct{}]bool{},
		}
		mgr := newIntegrationManager(sp, db, sec)
		fa := newFeishuAdapter(sp, mgr)
		mgr.Register(fa)
		fa.mu.Lock()
		fa.activeCfg = FeishuConfig{AppID: "cli_pair_test"}
		fa.mu.Unlock()
		return fa, &recordingEventSink{}
	}

	mkDM := func(evID, msgID, openID, text string) *larkim.P2MessageReceiveV1 {
		return &larkim.P2MessageReceiveV1{
			EventV2Base: &larkev.EventV2Base{Header: &larkev.EventHeader{EventID: evID}},
			Event: &larkim.P2MessageReceiveV1Data{
				Sender: &larkim.EventSender{SenderId: &larkim.UserId{OpenId: strPtr(openID)}},
				Message: &larkim.EventMessage{
					MessageId:   strPtr(msgID),
					ChatId:      strPtr("oc_p2p_" + openID),
					ChatType:    strPtr("p2p"),
					MessageType: strPtr("text"),
					Content:     strPtr(`{"text":"` + text + `"}`),
				},
			},
		}
	}

	t.Run("concurrent P2P messages bind strictly one OpenID", func(t *testing.T) {
		t.Parallel()
		fa, sink := newEnv(t)
		fa.mu.Lock()
		fa.pairUntil = time.Now().Add(feishuDefaultPairWindow)
		fa.mu.Unlock()

		const racers = 16
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(racers)
		for i := 0; i < racers; i++ {
			id := fmt.Sprintf("ou_racer_%02d", i)
			evID := fmt.Sprintf("evt_race_%02d", i)
			msgID := fmt.Sprintf("om_race_%02d", i)
			go func() {
				defer wg.Done()
				<-start
				_ = fa.handleMessageReceive(context.Background(), mkDM(evID, msgID, id, "hi"), sink)
			}()
		}
		close(start)
		wg.Wait()

		fa.mu.RLock()
		allow := append([]string(nil), fa.activeCfg.AllowOpenIDs...)
		captured := fa.pairCaptured
		fa.mu.RUnlock()
		if len(allow) != 1 || captured == "" || allow[0] != captured {
			t.Fatalf("expected strictly 1 captured OpenID, got allow=%v captured=%q", allow, captured)
		}
		if got := len(sink.humanEvents()); got != 0 {
			t.Fatalf("pairing race must not emit normal chat events for losers/winner, got %d", got)
		}
	})

	t.Run("cancelled or expired pairing window rejects binding", func(t *testing.T) {
		t.Parallel()
		fa, sink := newEnv(t)
		now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
		fa.nowFn = func() time.Time { return now }
		fa.mu.Lock()
		fa.pairUntil = now.Add(2 * time.Minute)
		fa.mu.Unlock()

		fa.StopPairing()
		_ = fa.handleMessageReceive(context.Background(), mkDM("evt_c1", "om_c1", "ou_after_cancel", "hi"), sink)
		fa.mu.RLock()
		if len(fa.activeCfg.AllowOpenIDs) != 0 {
			fa.mu.RUnlock()
			t.Fatalf("cancelled pairing window bound %v", fa.activeCfg.AllowOpenIDs)
		}
		fa.mu.RUnlock()

		fa.mu.Lock()
		fa.pairUntil = now.Add(2 * time.Minute)
		fa.mu.Unlock()
		now = now.Add(3 * time.Minute) // expired
		_ = fa.handleMessageReceive(context.Background(), mkDM("evt_e1", "om_e1", "ou_after_exp", "hi"), sink)
		fa.mu.RLock()
		if len(fa.activeCfg.AllowOpenIDs) != 0 {
			fa.mu.RUnlock()
			t.Fatalf("expired pairing window bound %v", fa.activeCfg.AllowOpenIDs)
		}
		fa.mu.RUnlock()
	})

	t.Run("optional one-time pairing code blocks wrong code and accepts matching code", func(t *testing.T) {
		t.Parallel()
		fa, sink := newEnv(t)
		fa.mu.Lock()
		fa.pairUntil = time.Now().Add(feishuDefaultPairWindow)
		fa.pairCode = "AB34XY"
		fa.mu.Unlock()

		_ = fa.handleMessageReceive(context.Background(), mkDM("evt_code_bad", "om_code_bad", "ou_hijacker", "hello"), sink)
		fa.mu.RLock()
		if len(fa.activeCfg.AllowOpenIDs) != 0 {
			fa.mu.RUnlock()
			t.Fatalf("hijacker without code bound %v", fa.activeCfg.AllowOpenIDs)
		}
		fa.mu.RUnlock()

		_ = fa.handleMessageReceive(context.Background(), mkDM("evt_code_ok", "om_code_ok", "ou_owner_code", "pair ab34xy"), sink)
		fa.mu.RLock()
		allow := append([]string(nil), fa.activeCfg.AllowOpenIDs...)
		codeLeft := fa.pairCode
		fa.mu.RUnlock()
		if len(allow) != 1 || allow[0] != "ou_owner_code" || codeLeft != "" {
			t.Fatalf("expected owner bound & pairCode cleared, got allow=%v code=%q", allow, codeLeft)
		}
	})
}

func TestWeChatOnboardConcurrentStartAndCloseReturnsImmediately(t *testing.T) {
	t.Parallel()

	var fetchStarted atomic.Int32
	var pollStarted atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "get_bot_qrcode"):
			if fetchStarted.Add(1)%2 == 0 {
				// Half of concurrent Start calls stall in fetchBotQRCode until cancelled by Close().
				<-r.Context().Done()
				return
			}
			_, _ = w.Write([]byte(`{"ret":0,"qrcode":"qr_concurrent","qrcode_img_content":"https://ilinkai.weixin.qq.com/qr/c"}`))
		case strings.Contains(r.URL.Path, "get_qrcode_status"):
			pollStarted.Add(1)
			// Simulate long-poll hang that must abort immediately on Close().
			<-r.Context().Done()
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	sec, _ := openSecretStore(dir)
	sp := &Super{
		dir:     dir,
		s:       &Server{home: dir, node: true},
		db:      db,
		st:      &State{Threads: map[string]*Thread{mainThread: {ID: mainThread}}, Workers: map[string]*Worker{}, Dismissed: map[string]bool{}},
		secrets: sec,
		subs:    map[chan struct{}]bool{},
	}
	mgr := newIntegrationManager(sp, db, sec)
	ob := newWeChatOnboarder(sp, mgr)
	ob.baseURLOverride = srv.URL
	ob.httpClient = srv.Client()
	ob.pollInterval = 10 * time.Millisecond

	const callers = 6
	var startWG sync.WaitGroup
	startWG.Add(callers)
	for i := 0; i < callers; i++ {
		go func() {
			defer startWG.Done()
			_, _ = ob.Start(context.Background(), WeChatOnboardStartRequest{})
		}()
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if fetchStarted.Load() >= 2 && pollStarted.Load() >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	closeStart := time.Now()
	ob.Close()
	if elapsed := time.Since(closeStart); elapsed > 2*time.Second {
		t.Fatalf("ob.Close() took %v, expected immediate return", elapsed)
	}

	doneStarts := make(chan struct{})
	go func() {
		startWG.Wait()
		close(doneStarts)
	}()
	select {
	case <-doneStarts:
	case <-time.After(2 * time.Second):
		t.Fatal("concurrent Start() callers did not abort after Close()")
	}

	if st := ob.Status(); st.State != wechatOnboardStateIdle {
		t.Fatalf("status after Close = %q, want idle", st.State)
	}
	if _, err := ob.Start(context.Background(), WeChatOnboardStartRequest{}); err == nil {
		t.Fatal("Start after Close must fail")
	}
}

func TestSuperFeishuPairDefaultRequiresCodeAndExplicitOptOut(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	sec, err := openSecretStore(dir)
	if err != nil {
		t.Fatalf("openSecretStore: %v", err)
	}
	if err := sec.Update(feishuKind, map[string]string{"app_secret": "sec_pair_test_value"}); err != nil {
		t.Fatalf("sec.Update: %v", err)
	}
	sp := &Super{
		db:      db,
		st:      &State{Threads: map[string]*Thread{mainThread: {ID: mainThread}}, Workers: map[string]*Worker{}, Dismissed: map[string]bool{}},
		secrets: sec,
		subs:    map[chan struct{}]bool{},
	}
	mgr := newIntegrationManager(sp, db, sec)
	fa := newFeishuAdapter(sp, mgr)
	sp.integrations = mgr
	sp.feishu = fa
	mgr.Register(fa)
	cfgBytes, _ := json.Marshal(FeishuConfig{AppID: "cli_pair_default"})
	mgr.mu.Lock()
	mgr.records[feishuKind] = IntegrationRecord{Kind: feishuKind, Enabled: true, Config: cfgBytes}
	mgr.mu.Unlock()
	fa.mu.Lock()
	fa.activeCfg = FeishuConfig{AppID: "cli_pair_default"}
	fa.mu.Unlock()
	srv := &Server{home: dir, sup: sp}

	mkDM := func(evID, msgID, openID, text string) *larkim.P2MessageReceiveV1 {
		return &larkim.P2MessageReceiveV1{
			EventV2Base: &larkev.EventV2Base{Header: &larkev.EventHeader{EventID: evID}},
			Event: &larkim.P2MessageReceiveV1Data{
				Sender: &larkim.EventSender{SenderId: &larkim.UserId{OpenId: strPtr(openID)}},
				Message: &larkim.EventMessage{
					MessageId:   strPtr(msgID),
					ChatId:      strPtr("oc_p2p_" + openID),
					ChatType:    strPtr("p2p"),
					MessageType: strPtr("text"),
					Content:     strPtr(`{"text":"` + text + `"}`),
				},
			},
		}
	}

	// 1. Default POST {} enables one-time pairing code and exposes it in both response and ExtraView.
	req := httptest.NewRequest(http.MethodPost, "/api/super/integrations/feishu/pair", bytes.NewBufferString(`{}`))
	rec := httptest.NewRecorder()
	srv.superFeishuPair(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("default pair status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK      bool   `json:"ok"`
		Active  bool   `json:"active"`
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal pair resp: %v", err)
	}
	if !resp.OK || !resp.Active || len(resp.Code) != 6 || !strings.Contains(resp.Message, resp.Code) {
		t.Fatalf("expected 6-char default pairing code in response, got %+v", resp)
	}
	extraPairing, _ := fa.ExtraView()["pairing"].(map[string]any)
	if got, _ := extraPairing["code"].(string); got != resp.Code {
		t.Fatalf("ExtraView pairing.code = %q, want %q", got, resp.Code)
	}

	// 2. Arbitrary DM from same-tenant hijacker without code is rejected; owner DM with code binds.
	sink := &recordingEventSink{}
	if err := fa.handleMessageReceive(context.Background(), mkDM("evt_hijack_1", "om_hijack_1", "ou_hijacker", "hello"), sink); err != nil {
		t.Fatalf("hijacker DM: %v", err)
	}
	fa.mu.RLock()
	if len(fa.activeCfg.AllowOpenIDs) != 0 {
		fa.mu.RUnlock()
		t.Fatalf("hijacker without one-time code bound %v", fa.activeCfg.AllowOpenIDs)
	}
	fa.mu.RUnlock()

	if err := fa.handleMessageReceive(context.Background(), mkDM("evt_owner_1", "om_owner_1", "ou_owner_ok", "hi "+strings.ToLower(resp.Code)), sink); err != nil {
		t.Fatalf("owner DM: %v", err)
	}
	fa.mu.RLock()
	allow := append([]string(nil), fa.activeCfg.AllowOpenIDs...)
	fa.mu.RUnlock()
	if len(allow) != 1 || allow[0] != "ou_owner_ok" {
		t.Fatalf("expected owner bound after matching code, got %v", allow)
	}

	// 3. Explicit legacy opt-out {"require_code":false} starts codeless pairing.
	reqOptOut := httptest.NewRequest(http.MethodPost, "/api/super/integrations/feishu/pair", bytes.NewBufferString(`{"require_code":false}`))
	recOptOut := httptest.NewRecorder()
	srv.superFeishuPair(recOptOut, reqOptOut)
	if recOptOut.Code != http.StatusOK {
		t.Fatalf("opt-out pair status=%d body=%s", recOptOut.Code, recOptOut.Body.String())
	}
	var optOutResp struct {
		Active bool   `json:"active"`
		Code   string `json:"code"`
	}
	if err := json.Unmarshal(recOptOut.Body.Bytes(), &optOutResp); err != nil {
		t.Fatalf("unmarshal opt-out resp: %v", err)
	}
	if !optOutResp.Active || optOutResp.Code != "" {
		t.Fatalf("expected codeless pairing on explicit require_code=false, got %+v", optOutResp)
	}
}

func TestNotifyConfiguredFilteredByDeploymentPolicy(t *testing.T) {
	// Uses t.Setenv; do not mark t.Parallel().
	cases := []struct {
		name           string
		localOnly      string
		disabled       string
		notifyWebhook  string
		notifyLark     bool
		wantConfigured bool
	}{
		{
			name:           "COLLIE_LOCAL_ONLY=1 suppresses legacy webhook and lark",
			localOnly:      "1",
			notifyWebhook:  "https://example.com/legacy-hook",
			notifyLark:     true,
			wantConfigured: false,
		},
		{
			name:           "disabled webhook+feishu suppresses legacy webhook and lark",
			disabled:       "webhook,feishu",
			notifyWebhook:  "https://example.com/legacy-hook",
			notifyLark:     true,
			wantConfigured: false,
		},
		{
			name:           "disabled lark alias suppresses legacy notify_lark",
			disabled:       "lark",
			notifyWebhook:  "",
			notifyLark:     true,
			wantConfigured: false,
		},
		{
			name:           "disabled webhook only keeps legacy notify_lark active",
			disabled:       "webhook",
			notifyWebhook:  "https://example.com/legacy-hook",
			notifyLark:     true,
			wantConfigured: true,
		},
		{
			name:           "disabled feishu only keeps legacy notify_webhook active",
			disabled:       "feishu",
			notifyWebhook:  "https://example.com/legacy-hook",
			notifyLark:     true,
			wantConfigured: true,
		},
		{
			name:           "unrestricted policy preserves legacy webhook",
			notifyWebhook:  "https://example.com/legacy-hook",
			notifyLark:     false,
			wantConfigured: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(collieLocalOnlyEnv, tc.localOnly)
			t.Setenv(collieDisabledIntegrationsEnv, tc.disabled)

			dir := t.TempDir()
			srv := &Server{home: dir, token: "test-master-token-notify-cfg"}
			sp, err := newSuper(srv, dir)
			if err != nil {
				t.Fatalf("newSuper: %v", err)
			}
			t.Cleanup(func() {
				sp.closeReadDB()
				if sp.db != nil {
					_ = sp.db.Close()
				}
			})
			srv.sup = sp

			sp.mu.Lock()
			sp.st.Settings.NotifyWebhook = tc.notifyWebhook
			sp.st.Settings.NotifyLark = tc.notifyLark
			sp.mu.Unlock()

			var stateRev superStateRev
			var bcastRev superBroadcasterRev
			view := srv.superStateFromLive(context.Background(), nil, workerLiveSnapshot{}, superStateOpts{
				outStateRev: &stateRev,
				outBcastRev: &bcastRev,
			}, nil)
			if view.NotifyConfigured != tc.wantConfigured {
				t.Fatalf("view.NotifyConfigured = %v, want %v", view.NotifyConfigured, tc.wantConfigured)
			}
			if stateRev.notifyConfigured != tc.wantConfigured {
				t.Fatalf("stateRev.notifyConfigured = %v, want %v", stateRev.notifyConfigured, tc.wantConfigured)
			}
			if bcastRev.notifyConfigured != tc.wantConfigured {
				t.Fatalf("bcastRev.notifyConfigured = %v, want %v", bcastRev.notifyConfigured, tc.wantConfigured)
			}
		})
	}
}
