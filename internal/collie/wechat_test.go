package collie

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newTestWeChatEnv(t *testing.T) (*Super, *IntegrationManager, *WeChatAdapter, *wechatOnboarder) {
	t.Helper()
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
		dir:     dir,
		st:      &State{Settings: Settings{NotifyLevel: "normal"}},
		secrets: sec,
	}
	mgr := newIntegrationManager(sp, db, sec)
	mgr.backoffSchedule = []time.Duration{5 * time.Millisecond}
	mgr.backoffJitter = 0
	sp.integrations = mgr

	wx := newWeChatAdapter(sp, mgr)
	wx.chunkSpacing = 0
	wx.retryBase = time.Millisecond
	wx.pollIdleDelay = 5 * time.Millisecond
	wx.sleepFn = func(ctx context.Context, d time.Duration) error { return ctx.Err() }
	sp.wechat = wx
	mgr.Register(wx)

	ob := newWeChatOnboarder(sp, mgr)
	ob.pollInterval = 10 * time.Millisecond
	ob.ttl = 2 * time.Second
	sp.wechatOnboard = ob
	return sp, mgr, wx, ob
}

func TestWeChatValidateSavePreservesBindingAndMasksSecrets(t *testing.T) {
	_, mgr, wx, _ := newTestWeChatEnv(t)

	if _, err := wx.ValidateSave(json.RawMessage(`{"base_url":"http://insecure.example.com"}`)); err == nil {
		t.Fatal("expected non-https base_url to be rejected in production mode")
	}

	// Simulate an existing bound ClawBot.
	enabled := true
	const botToken = "bot-secret-token-xyz-999"
	const ctxToken = "ctx-secret-token-abc-777"
	view, err := mgr.Save(wechatKind, SaveRequest{
		Enabled: &enabled,
		Config:  json.RawMessage(`{"base_url":"https://ilinkai.weixin.qq.com","ilink_bot_id":"44b9b8ec@im.bot","ilink_user_id":"o9cq809Luser@im.wechat","ack_on_activate":true}`),
		Secrets: map[string]string{"bot_token": botToken, "context_token": ctxToken},
	})
	if err != nil {
		t.Fatalf("Save initial binding: %v", err)
	}
	if !view.Configured || !view.SecretSet {
		t.Fatalf("expected configured & secret_set, got %+v", view)
	}
	viewRaw, _ := json.Marshal(view)
	for _, secret := range []string{botToken, ctxToken, "44b9b8ec@im.bot", "o9cq809Luser@im.wechat"} {
		if strings.Contains(string(viewRaw), secret) {
			t.Fatalf("sensitive value %q leaked into IntegrationView: %s", secret, string(viewRaw))
		}
	}

	// Updating ack_on_activate without passing ilink_user_id must preserve binding!
	if _, err := mgr.Save(wechatKind, SaveRequest{
		Config: json.RawMessage(`{"ack_on_activate":false}`),
	}); err != nil {
		t.Fatalf("Save ack toggle: %v", err)
	}
	snap := mgr.ConfigSnapshot(wechatKind)
	wc := parseWeChatConfig(snap.Config)
	if wc.ILinkUserID != "o9cq809Luser@im.wechat" || wc.ILinkBotID != "44b9b8ec@im.bot" || wc.AckOnActivate {
		t.Fatalf("binding not preserved on partial save: %+v", wc)
	}

	// Explicit clear_binding clears identifiers.
	disabled := false
	if _, err := mgr.Save(wechatKind, SaveRequest{
		Enabled:     &disabled,
		ClearSecret: true,
		ResetCursor: true,
		Config:      json.RawMessage(`{"clear_binding":true,"ack_on_activate":true}`),
	}); err != nil {
		t.Fatalf("Save clear_binding: %v", err)
	}
	snap2 := mgr.ConfigSnapshot(wechatKind)
	if wx.IsConfigured(snap2) {
		t.Fatalf("expected unbound after clear_binding, got %+v", snap2)
	}
}

func TestWeChatQRLoginOnboardFlow(t *testing.T) {
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	t.Setenv("no_proxy", "127.0.0.1,localhost")

	const (
		qrTicket  = "qr-secret-ticket-123"
		botToken  = "44b9b8ec@im.bot:060000b7_SECRET_BOT_TOKEN"
		botID     = "44b9b8ec@im.bot"
		userID    = "o9cq809Ltest@im.wechat"
	)

	var statusCalls atomic.Int32
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/ilink/bot/get_bot_qrcode":
			if r.URL.Query().Get("bot_type") != "3" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"qrcode":"` + qrTicket + `","qrcode_img_content":"https://liteapp.weixin.qq.com/q/clawbot-demo"}`))
		case "/ilink/bot/get_qrcode_status":
			if r.URL.Query().Get("qrcode") != qrTicket {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if r.Header.Get("iLink-App-ClientVersion") == "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			n := statusCalls.Add(1)
			switch {
			case n == 1:
				_, _ = w.Write([]byte(`{"status":"wait"}`))
			case n == 2:
				_, _ = w.Write([]byte(`{"status":"scaned"}`))
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status":        "confirmed",
					"bot_token":     botToken,
					"ilink_bot_id":  botID,
					"ilink_user_id": userID,
					"baseurl":       srvURL,
				})
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	_, mgr, wx, ob := newTestWeChatEnv(t)
	wx.baseURLOverride = srv.URL
	ob.baseURLOverride = srv.URL

	// Pre-seed a stale context_token from a prior binding to verify it gets cleared.
	if err := mgr.secrets.Update(wechatKind, map[string]string{"context_token": "old-stale-ctx-token"}); err != nil {
		t.Fatalf("seed stale context_token: %v", err)
	}

	view, err := ob.Start(context.Background(), WeChatOnboardStartRequest{})
	if err != nil {
		t.Fatalf("onboard Start: %v", err)
	}
	if view.State != wechatOnboardStateWaiting || !strings.HasPrefix(view.QRDataURL, "data:image/png;base64,") {
		t.Fatalf("unexpected initial onboard view: %+v", view)
	}
	vRaw, _ := json.Marshal(view)
	if strings.Contains(string(vRaw), qrTicket) {
		t.Fatalf("raw qrTicket leaked in onboard view: %s", string(vRaw))
	}

	// Wait for background polling to reach completed state.
	deadline := time.Now().Add(2 * time.Second)
	var finalView WeChatOnboardView
	for time.Now().Before(deadline) {
		finalView = ob.Status()
		if finalView.State == wechatOnboardStateCompleted {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if finalView.State != wechatOnboardStateCompleted {
		t.Fatalf("expected onboard state completed, got %+v", finalView)
	}
	finalJSON, _ := json.Marshal(finalView)
	if strings.Contains(string(finalJSON), botToken) || strings.Contains(string(finalJSON), userID) {
		t.Fatalf("credentials leaked in final onboard view: %s", string(finalJSON))
	}

	// Verify bot_token persisted in 0600 secrets.json, old context_token cleared, and binding saved.
	snap := mgr.ConfigSnapshot(wechatKind)
	if !snap.Enabled || snap.Secrets["bot_token"] != botToken {
		t.Fatalf("expected enabled + persisted bot_token, got enabled=%v hasToken=%v", snap.Enabled, snap.Secrets["bot_token"] != "")
	}
	if snap.Secrets["context_token"] != "" {
		t.Fatalf("expected stale context_token to be cleared on fresh QR bind")
	}
	wc := parseWeChatConfig(snap.Config)
	if wc.ILinkUserID != userID || wc.ILinkBotID != botID {
		t.Fatalf("unexpected saved config: %+v", wc)
	}
	fi, err := os.Stat(mgr.secrets.Path())
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("secrets.json must be 0600, err=%v mode=%v", err, fi)
	}
	// Newly bound account must be in awaiting_activation state.
	extra := wx.ExtraView()
	if extra["session_state"] != wechatSessionAwaitingActivation {
		t.Fatalf("expected awaiting_activation after bind, got %+v", extra)
	}
}

func TestWeChatLongPollActivationRenewalAndConflict(t *testing.T) {
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	t.Setenv("no_proxy", "127.0.0.1,localhost")

	const (
		botToken = "wx-bot-token-longpoll-12345"
		botID    = "bot123@im.bot"
		userID   = "user123@im.wechat"
		ctxTok1  = "ctx-token-activation-001"
		ctxTok2  = "ctx-token-renewal-002"
	)

	var (
		mu          sync.Mutex
		pollSeq     atomic.Int32
		seenBufs    []string
		sentPayloads []ilinkSendMessageReq
		headerErr   string
	)
	runCtx, cancelRun := context.WithCancel(context.Background())
	defer cancelRun()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Validate required iLink headers on every request.
		if r.Header.Get("AuthorizationType") != "ilink_bot_token" || r.Header.Get("Authorization") != "Bearer "+botToken {
			mu.Lock()
			headerErr = "missing or bad Authorization headers"
			mu.Unlock()
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		uinRaw, err := base64.StdEncoding.DecodeString(r.Header.Get("X-WECHAT-UIN"))
		if err != nil {
			mu.Lock()
			headerErr = "X-WECHAT-UIN is not valid base64"
			mu.Unlock()
		} else if _, perr := strconv.ParseUint(string(uinRaw), 10, 32); perr != nil {
			mu.Lock()
			headerErr = "X-WECHAT-UIN decoded value is not uint32: " + string(uinRaw)
			mu.Unlock()
		}

		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/ilink/bot/getupdates":
			var req ilinkGetUpdatesReq
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			seenBufs = append(seenBufs, req.GetUpdatesBuf)
			mu.Unlock()
			n := pollSeq.Add(1)
			switch n {
			case 1:
				// Inbound message from unrelated user (must be ignored) + bound user activation!
				_ = json.NewEncoder(w).Encode(ilinkGetUpdatesResp{
					Ret:           0,
					GetUpdatesBuf: "cursor-buf-1",
					Msgs: []ilinkInboundMessage{
						{FromUserID: "stranger@im.wechat", ContextToken: "stranger-ctx", ItemList: []ilinkMsgItem{{Type: 1, TextItem: &ilinkTextItem{Text: "hi"}}}},
						{FromUserID: userID, ContextToken: ctxTok1, MessageType: 1, ItemList: []ilinkMsgItem{{Type: 1, TextItem: &ilinkTextItem{Text: "你好"}}}},
					},
				})
			case 2:
				// User sends another message to renew context_token.
				_ = json.NewEncoder(w).Encode(ilinkGetUpdatesResp{
					Ret:           0,
					GetUpdatesBuf: "cursor-buf-2",
					Msgs: []ilinkInboundMessage{
						{FromUserID: userID, ContextToken: ctxTok2, MessageType: 1, ItemList: []ilinkMsgItem{{Type: 1, TextItem: &ilinkTextItem{Text: "保活"}}}},
					},
				})
			default:
				cancelRun()
				_ = json.NewEncoder(w).Encode(ilinkGetUpdatesResp{Ret: 0, GetUpdatesBuf: "cursor-buf-2"})
			}
		case "/ilink/bot/sendmessage":
			var req ilinkSendMessageReq
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			sentPayloads = append(sentPayloads, req)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ret":0}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	_, mgr, wx, _ := newTestWeChatEnv(t)
	wx.baseURLOverride = srv.URL

	enabled := true
	if _, err := mgr.Save(wechatKind, SaveRequest{
		Enabled: &enabled,
		Config:  json.RawMessage(`{"ilink_bot_id":"` + botID + `","ilink_user_id":"` + userID + `","ack_on_activate":true}`),
		Secrets: map[string]string{"bot_token": botToken},
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	sink := &managerSink{mgr: mgr, kind: wechatKind}
	if err := wx.Run(runCtx, mgr.ConfigSnapshot(wechatKind), sink); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	mu.Lock()
	hErr := headerErr
	bufs := append([]string(nil), seenBufs...)
	acks := append([]ilinkSendMessageReq(nil), sentPayloads...)
	mu.Unlock()
	if hErr != "" {
		t.Fatalf("header validation failed: %s", hErr)
	}
	if len(bufs) < 2 || bufs[0] != "" || bufs[1] != "cursor-buf-1" {
		t.Fatalf("expected cursor progression ['','cursor-buf-1',...], got %+v", bufs)
	}
	// Verify latest context_token is stored ONLY in SecretStore (not SQLite cursor).
	snap := mgr.ConfigSnapshot(wechatKind)
	if snap.Secrets["context_token"] != ctxTok2 {
		t.Fatalf("expected renewed context_token %q, got %q", ctxTok2, snap.Secrets["context_token"])
	}
	if strings.Contains(string(snap.Cursor), ctxTok1) || strings.Contains(string(snap.Cursor), ctxTok2) {
		t.Fatalf("context_token leaked into SQLite cursor: %s", string(snap.Cursor))
	}
	cur := parseWeChatCursor(snap.Cursor)
	if cur.GetUpdatesBuf != "cursor-buf-2" || cur.ContextUpdatedAt == "" || cur.ContextExpired {
		t.Fatalf("unexpected cursor state: %+v", cur)
	}
	// Verify activation & keepalive ACKs were sent with matching context_tokens.
	if len(acks) < 2 || acks[0].Msg.ContextToken != ctxTok1 || acks[1].Msg.ContextToken != ctxTok2 {
		t.Fatalf("expected 2 ACK sends with ctxTok1 and ctxTok2, got %+v", acks)
	}
	if acks[0].Msg.MessageType != 2 || acks[0].Msg.MessageState != 2 || acks[0].Msg.ToUserID != userID {
		t.Fatalf("unexpected iLink sendmessage structure: %+v", acks[0])
	}

	// Verify -14 conflict detection records conflict diagnostic.
	conflictSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ret":-14,"errcode":-14,"errmsg":"session timeout"}`))
	}))
	defer conflictSrv.Close()
	wx.baseURLOverride = conflictSrv.URL
	err := wx.Run(context.Background(), mgr.ConfigSnapshot(wechatKind), sink)
	if err == nil || !strings.Contains(err.Error(), "-14") {
		t.Fatalf("expected -14 conflict error, got %v", err)
	}
	if extra := wx.ExtraView(); !strings.Contains(extra["last_conflict_msg"].(string), "-14") {
		t.Fatalf("expected conflict diagnostic in ExtraView, got %+v", extra)
	}
}

func TestWeChatSessionWindow24hStaleTokenAndOutboxIntegration(t *testing.T) {
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	t.Setenv("no_proxy", "127.0.0.1,localhost")

	const (
		botToken = "wx-bot-token-push-999"
		botID    = "bot999@im.bot"
		userID   = "user999@im.wechat"
		ctxTok   = "ctx-token-valid-999"
	)

	var (
		mu       sync.Mutex
		sentMsgs []string
		attempts atomic.Int32
		sendMode atomic.Value
	)
	sendMode.Store("ok")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/ilink/bot/sendmessage" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		n := attempts.Add(1)
		var req ilinkSendMessageReq
		_ = json.NewDecoder(r.Body).Decode(&req)
		mode := sendMode.Load().(string)
		switch mode {
		case "ret_minus_2":
			_, _ = w.Write([]byte(`{"ret":-2,"errcode":-2,"errmsg":"context_token expired"}`))
			return
		case "retry_500_then_ok":
			if n == 1 {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`temporary error`))
				return
			}
		}
		if len(req.Msg.ItemList) > 0 && req.Msg.ItemList[0].TextItem != nil {
			mu.Lock()
			sentMsgs = append(sentMsgs, req.Msg.ItemList[0].TextItem.Text)
			mu.Unlock()
		}
		_, _ = w.Write([]byte(`{"ret":0}`))
	}))
	defer srv.Close()

	sp, mgr, wx, _ := newTestWeChatEnv(t)
	wx.baseURLOverride = srv.URL
	baseNow := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	curNow := baseNow
	wx.nowFn = func() time.Time { return curNow }

	enabled := true
	if _, err := mgr.Save(wechatKind, SaveRequest{
		Enabled: &enabled,
		Config:  json.RawMessage(`{"ilink_bot_id":"` + botID + `","ilink_user_id":"` + userID + `","ack_on_activate":true}`),
		Secrets: map[string]string{"bot_token": botToken},
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// 1. Before activation (no context_token): Test() and SendNotices() fail clearly without calling sendmessage.
	resAwait := wx.Test(context.Background(), mgr.ConfigSnapshot(wechatKind))
	if resAwait.OK || !strings.Contains(resAwait.Message, "context_token") {
		t.Fatalf("expected awaiting_activation Test failure, got %+v", resAwait)
	}
	if err := wx.SendNotices(context.Background(), []notice{{entryID: "e0", text: "blocked"}}, ""); err == nil {
		t.Fatal("expected SendNotices error while awaiting activation")
	}
	if attempts.Load() != 0 {
		t.Fatalf("sendmessage must not be called before activation, got %d call(s)", attempts.Load())
	}

	// 2. Activate session with fresh context_token -> Test() succeeds and Super outbox delivers + dedups.
	if err := mgr.secrets.Update(wechatKind, map[string]string{"context_token": ctxTok}); err != nil {
		t.Fatalf("update context_token: %v", err)
	}
	wx.saveCursor(WeChatCursor{ContextUpdatedAt: baseNow.Format(time.RFC3339), ContextExpired: false})

	resOK := wx.Test(context.Background(), mgr.ConfigSnapshot(wechatKind))
	if !resOK.OK || !strings.Contains(resOK.Message, "24") {
		t.Fatalf("expected Test OK with 24h window info, got %+v", resOK)
	}

	// Super outbox respects AlwaysNotify / 75s Web-active silence and deduplicates entryID.
	sp.Seen("https://collie.example.com")
	sp.mu.Lock()
	sp.st.Settings.AlwaysNotify = false
	sp.queueNotifyWithOriginLocked("collie", "wx-web-silenced", "", nil, false, false)
	sp.notifyBuf[len(sp.notifyBuf)-1].entryID = "e-wx-silenced"
	sp.mu.Unlock()
	sp.sendNotifications()

	mu.Lock()
	afterSilence := len(sentMsgs)
	mu.Unlock()
	if afterSilence != 1 { // only the Test() message so far
		t.Fatalf("expected Web-active silence to suppress WeChat push, sentMsgs=%+v", sentMsgs)
	}

	// Enable AlwaysNotify + retry 500 -> delivers once even with duplicate entryID.
	attempts.Store(0)
	sendMode.Store("retry_500_then_ok")
	sp.mu.Lock()
	sp.st.Settings.AlwaysNotify = true
	sp.notifyAt = time.Time{}
	sp.queueNotifyWithOriginLocked("collie", "wx-decision-push", "", nil, false, false, "方案A", "方案B")
	sp.notifyBuf[len(sp.notifyBuf)-1].entryID = "e-wx-1"
	sp.queueNotifyWithOriginLocked("collie", "wx-decision-push", "", nil, false, false, "方案A", "方案B")
	sp.notifyBuf[len(sp.notifyBuf)-1].entryID = "e-wx-1"
	sp.mu.Unlock()
	sp.sendNotifications()
	if attempts.Load() != 2 {
		t.Fatalf("expected transient 500 retry (2 attempts), got %d", attempts.Load())
	}

	mu.Lock()
	if len(sentMsgs) != 2 || !strings.Contains(sentMsgs[1], "wx-decision-push") || !strings.Contains(sentMsgs[1], "方案A") {
		mu.Unlock()
		t.Fatalf("unexpected sentMsgs after outbox delivery: %+v", sentMsgs)
	}
	mu.Unlock()

	// 3. At 21h: session_state becomes expiring_soon.
	curNow = baseNow.Add(21 * time.Hour)
	if extra := wx.ExtraView(); extra["session_state"] != wechatSessionExpiringSoon {
		t.Fatalf("expected expiring_soon at 21h, got %+v", extra)
	}

	// 4. At 24h+: session_state becomes expired and SendNotices refuses to send (avoiding silent fake-ret:0 drop).
	curNow = baseNow.Add(24*time.Hour + time.Minute)
	attempts.Store(0)
	if extra := wx.ExtraView(); extra["session_state"] != wechatSessionExpired {
		t.Fatalf("expected expired at 24h+, got %+v", extra)
	}
	resExp := wx.Test(context.Background(), mgr.ConfigSnapshot(wechatKind))
	if resExp.OK || !strings.Contains(resExp.Message, "24 小时") {
		t.Fatalf("expected 24h expired error from Test(), got %+v", resExp)
	}
	if attempts.Load() != 0 {
		t.Fatalf("expired 24h window must not blindly call sendmessage, got %d call(s)", attempts.Load())
	}

	// 5. Server-side ret: -2 before 24h immediately marks context_expired without retrying.
	curNow = baseNow.Add(2 * time.Hour)
	wx.saveCursor(WeChatCursor{ContextUpdatedAt: baseNow.Format(time.RFC3339), ContextExpired: false})
	attempts.Store(0)
	sendMode.Store("ret_minus_2")
	resRet2 := wx.Test(context.Background(), mgr.ConfigSnapshot(wechatKind))
	if resRet2.OK || !strings.Contains(resRet2.Message, "ret: -2") {
		t.Fatalf("expected ret:-2 expiry error from Test(), got %+v", resRet2)
	}
	if attempts.Load() != 1 {
		t.Fatalf("ret:-2 must not retry, got %d attempt(s)", attempts.Load())
	}
	if !parseWeChatCursor(mgr.Cursor(wechatKind)).ContextExpired {
		t.Fatal("expected cursor.ContextExpired=true after ret:-2")
	}
	if extra := wx.ExtraView(); extra["session_state"] != wechatSessionExpired {
		t.Fatalf("expected session_state=expired after ret:-2, got %+v", extra)
	}
}

func TestWeChatOnboardHTTPHandlers(t *testing.T) {
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	t.Setenv("no_proxy", "127.0.0.1,localhost")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/ilink/bot/get_bot_qrcode":
			_, _ = w.Write([]byte(`{"qrcode":"http-qr-ticket","qrcode_img_content":"https://liteapp.weixin.qq.com/q/http-demo"}`))
		case "/ilink/bot/get_qrcode_status":
			_, _ = w.Write([]byte(`{"status":"wait"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	sp, _, wx, ob := newTestWeChatEnv(t)
	wx.baseURLOverride = srv.URL
	ob.baseURLOverride = srv.URL
	s := &Server{sup: sp}

	// POST /api/super/integrations/wechat/onboard -> waiting + QR data URL
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/super/integrations/wechat/onboard", strings.NewReader(`{}`))
	s.superWeChatOnboardStart(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("start status=%d body=%s", rec.Code, rec.Body.String())
	}
	var startView WeChatOnboardView
	if err := json.Unmarshal(rec.Body.Bytes(), &startView); err != nil {
		t.Fatalf("decode start view: %v", err)
	}
	if startView.State != wechatOnboardStateWaiting || !strings.HasPrefix(startView.QRDataURL, "data:image/png;base64,") {
		t.Fatalf("unexpected start view: %+v", startView)
	}

	// GET /api/super/integrations/wechat/onboard -> still waiting
	rec2 := httptest.NewRecorder()
	s.superWeChatOnboardStatus(rec2, httptest.NewRequest(http.MethodGet, "/api/super/integrations/wechat/onboard", nil))
	if rec2.Code != http.StatusOK || !strings.Contains(rec2.Body.String(), `"waiting"`) {
		t.Fatalf("status=%d body=%s", rec2.Code, rec2.Body.String())
	}

	// DELETE /api/super/integrations/wechat/onboard -> idle
	rec3 := httptest.NewRecorder()
	s.superWeChatOnboardCancel(rec3, httptest.NewRequest(http.MethodDelete, "/api/super/integrations/wechat/onboard", nil))
	if rec3.Code != http.StatusOK || !strings.Contains(rec3.Body.String(), `"idle"`) {
		t.Fatalf("cancel status=%d body=%s", rec3.Code, rec3.Body.String())
	}
	if ob.Status().State != wechatOnboardStateIdle {
		t.Fatalf("expected idle after cancel, got %+v", ob.Status())
	}
}
