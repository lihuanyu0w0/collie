package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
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
}
