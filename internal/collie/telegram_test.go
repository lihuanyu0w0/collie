package collie

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newTestTelegramEnv(t *testing.T) (*Super, *IntegrationManager, *TelegramAdapter, string) {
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
	st, err := loadState(db, dir)
	if err != nil {
		t.Fatalf("loadState: %v", err)
	}
	st.Settings.NotifyLevel = "normal"
	sp := &Super{
		db:      db,
		dir:     dir,
		st:      st,
		secrets: sec,
	}
	mgr := newIntegrationManager(sp, db, sec)
	mgr.backoffSchedule = []time.Duration{5 * time.Millisecond}
	mgr.backoffJitter = 0
	sp.integrations = mgr

	tg := newTelegramAdapter(sp, mgr)
	tg.chunkSpacing = 0
	tg.retryBase = time.Millisecond
	tg.healthPeriod = time.Hour
	tg.pollTimeoutSec = 0
	tg.pollIdleDelay = 5 * time.Millisecond
	tg.sleepFn = func(ctx context.Context, d time.Duration) error { return ctx.Err() }
	sp.telegram = tg
	mgr.Register(tg)
	return sp, mgr, tg, dir
}

func TestTelegramValidateSaveAndSecretIsolation(t *testing.T) {
	_, mgr, tg, _ := newTestTelegramEnv(t)

	// Invalid chat_id and proxy schemes must be rejected.
	if _, err := tg.ValidateSave(json.RawMessage(`{"chat_id":"not valid chat"}`)); err == nil {
		t.Fatal("expected invalid chat_id error")
	}
	if _, err := tg.ValidateSave(json.RawMessage(`{"chat_id":"12345","proxy_url":"ftp://127.0.0.1:21"}`)); err == nil {
		t.Fatal("expected invalid proxy scheme error")
	}
	if _, err := tg.ValidateSave(json.RawMessage(`{"chat_id":"12345","proxy_url":"http://alice:secret@127.0.0.1:7890"}`)); err == nil {
		t.Fatal("expected embedded proxy credentials in non-sensitive config to be rejected")
	}

	// Valid save stores token & authenticated proxy strictly in 0600 secrets.json.
	enabled := true
	rawToken := "987654321:AAFakeSecretTokenValueForTest12345"
	rawProxySecret := "socks5://alice:supersecretpass@127.0.0.1:1080"
	view, err := mgr.Save(telegramKind, SaveRequest{
		Enabled: &enabled,
		Config: json.RawMessage(`{
			"chat_id": "-1001234567890",
			"message_thread_id": 42,
			"proxy_url": "socks5://127.0.0.1:1080",
			"disable_notification": true,
			"disable_link_preview": true
		}`),
		Secrets: map[string]string{
			"bot_token": rawToken,
			"proxy_url": rawProxySecret,
		},
	})
	if err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	if !view.Configured || !view.SecretSet || !view.Enabled {
		t.Fatalf("unexpected view flags: %+v", view)
	}
	viewJSON, _ := json.Marshal(view)
	if strings.Contains(string(viewJSON), rawToken) || strings.Contains(string(viewJSON), "supersecretpass") {
		t.Fatalf("secrets leaked into IntegrationView: %s", string(viewJSON))
	}

	// SQLite row must not contain bot_token or proxy password.
	recs, err := loadIntegrations(mgr.db)
	if err != nil {
		t.Fatalf("loadIntegrations: %v", err)
	}
	cfgStr := string(recs[telegramKind].Config)
	if strings.Contains(cfgStr, rawToken) || strings.Contains(cfgStr, "supersecretpass") {
		t.Fatalf("secrets leaked into SQLite config: %s", cfgStr)
	}

	// secrets.json must have strict 0600 permissions.
	fi, err := os.Stat(mgr.secrets.Path())
	if err != nil {
		t.Fatalf("stat secrets.json: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("secrets.json mode = %o, want 0600", fi.Mode().Perm())
	}

	// Clearing proxy_url in config disables proxying even if proxy_url secret remains.
	tc := parseTelegramConfig(json.RawMessage(`{"chat_id":"-1001234567890","proxy_url":""}`))
	if got, err := tg.effectiveProxyURL(tc, map[string]string{"proxy_url": rawProxySecret}); err != nil || got != "" {
		t.Fatalf("expected empty proxy when config proxy_url cleared, got %q err=%v", got, err)
	}
	// Matching host resolves to authenticated secret proxy.
	tcMatch := parseTelegramConfig(json.RawMessage(`{"chat_id":"-1001234567890","proxy_url":"socks5://127.0.0.1:1080"}`))
	if got, err := tg.effectiveProxyURL(tcMatch, map[string]string{"proxy_url": rawProxySecret}); err != nil || got != rawProxySecret {
		t.Fatalf("expected secret proxy for matching host, got %q err=%v", got, err)
	}
}

func TestTelegramFormattingEscapingAndChunking(t *testing.T) {
	longBody := strings.Repeat("安全测试 <script>&\"quote\"</script> 段落内容。\n\n", 180)
	ns := []notice{
		{
			entryID:     "e1",
			tone:        "blocked",
			topic:       "release<v2>",
			workerLabel: "deploy & check",
			re:          &Quote{Who: "you", Text: "检查 <prod> 状态"},
			text:        longBody,
			options:     []string{"继续 <deploy>", "先暂停 & 回滚"},
		},
	}
	chunks := formatTelegramNoticeChunks(ns, 600)
	if len(chunks) < 2 {
		t.Fatalf("expected multi-chunk split, got %d chunk(s)", len(chunks))
	}
	for i, ch := range chunks {
		if strings.Contains(ch.html, "<script>") {
			t.Fatalf("chunk %d contains unescaped <script>: %s", i, ch.html)
		}
		if !strings.Contains(ch.html, "&lt;script&gt;") && i < len(chunks)-1 {
			t.Fatalf("chunk %d expected escaped HTML entities: %s", i, ch.html)
		}
		if !strings.HasPrefix(ch.plain, "(") {
			t.Fatalf("chunk %d missing (i/N) header: %q", i, ch.plain[:min(20, len(ch.plain))])
		}
		for _, forbidden := range []string{"↩", "Collie：", "Collie ·", "打开 Collie"} {
			if strings.Contains(ch.plain, forbidden) || strings.Contains(ch.html, forbidden) {
				t.Fatalf("chunk %d must stay minimalist and omit %q: %s", i, forbidden, ch.plain)
			}
		}
	}
	last := chunks[len(chunks)-1]
	if !strings.Contains(last.html, "1. 继续 &lt;deploy&gt;") || !strings.Contains(last.html, "回复序号") {
		t.Fatalf("last chunk missing escaped options: %s", last.html)
	}

	// Short plain reply must contain strictly the reply body only.
	plain := formatTelegramEntryChunks(&Entry{
		ID:   "e-short",
		Role: "collie",
		Text: "在的，收到啦！有什么我可以帮你的？",
		Re:   &Quote{Who: "你", Text: "哈哈"},
	}, telegramMaxMessageRunes)
	if len(plain) != 1 || plain[0].plain != "在的，收到啦！有什么我可以帮你的？" || plain[0].html != "在的，收到啦！有什么我可以帮你的？" {
		t.Fatalf("expected pure reply text only, got %+v", plain)
	}
}

func TestTelegramMockAPITestFallbackRetryAndAuthFailure(t *testing.T) {
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	t.Setenv("no_proxy", "127.0.0.1,localhost")

	const token = "111222333:AA_MOCK_TELEGRAM_TOKEN_XYZ"
	var (
		mu             sync.Mutex
		sendBodies     []map[string]any
		sendAttempts   atomic.Int32
		mode           atomic.Value
	)
	mode.Store("ok")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/bot"+token+"/") {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"ok":false,"error_code":401,"description":"Unauthorized"}`))
			return
		}
		method := strings.TrimPrefix(r.URL.Path, "/bot"+token+"/")
		switch method {
		case "getMe":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"result":{"id":42,"is_bot":true,"first_name":"Collie Bot","username":"collie_notify_bot"}}`))
		case "sendMessage":
			n := sendAttempts.Add(1)
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			mu.Lock()
			sendBodies = append(sendBodies, body)
			mu.Unlock()

			curMode := mode.Load().(string)
			switch curMode {
			case "html_fallback":
				if body["parse_mode"] == "HTML" {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: can't parse entities"}`))
					return
				}
			case "retry_429_then_ok":
				if n == 1 {
					w.WriteHeader(http.StatusTooManyRequests)
					_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":1}}`))
					return
				}
			case "retry_502_then_ok":
				if n == 1 {
					w.WriteHeader(http.StatusBadGateway)
					_, _ = w.Write([]byte(`bad gateway`))
					return
				}
			case "chat_not_found":
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":101}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	_, mgr, tg, _ := newTestTelegramEnv(t)
	tg.apiBaseURL = srv.URL

	cfg := IntegrationConfig{
		Kind:    telegramKind,
		Enabled: true,
		Config:  json.RawMessage(`{"chat_id":"-100999888","message_thread_id":77,"disable_notification":true,"disable_link_preview":true}`),
		Secrets: map[string]string{"bot_token": token},
	}

	// 1. Happy path Test().
	res := tg.Test(context.Background(), cfg)
	if !res.OK || !strings.Contains(res.Message, "@collie_notify_bot") {
		t.Fatalf("expected Test OK with bot username, got %+v", res)
	}
	mu.Lock()
	if len(sendBodies) != 1 || sendBodies[0]["chat_id"] != "-100999888" || int64(sendBodies[0]["message_thread_id"].(float64)) != 77 {
		mu.Unlock()
		t.Fatalf("unexpected sendMessage payload: %+v", sendBodies)
	}
	mu.Unlock()

	// 2. HTML parse error falls back to plain text automatically.
	sendBodies = nil
	sendAttempts.Store(0)
	mode.Store("html_fallback")
	if _, err := tg.sendMessageWithRetry(context.Background(), srv.Client(), token, parseTelegramConfig(cfg.Config), "<b>bad", "plain fallback"); err != nil {
		t.Fatalf("expected HTML fallback to succeed, got %v", err)
	}
	mu.Lock()
	if len(sendBodies) != 2 || sendBodies[0]["parse_mode"] != "HTML" || sendBodies[1]["parse_mode"] != nil || sendBodies[1]["text"] != "plain fallback" {
		mu.Unlock()
		t.Fatalf("unexpected fallback sequence: %+v", sendBodies)
	}
	mu.Unlock()

	// 3. 429 retry_after succeeds on second attempt.
	sendAttempts.Store(0)
	mode.Store("retry_429_then_ok")
	if _, err := tg.sendMessageWithRetry(context.Background(), srv.Client(), token, parseTelegramConfig(cfg.Config), "<b>ok</b>", "ok"); err != nil {
		t.Fatalf("expected 429 retry to succeed, got %v", err)
	}
	if sendAttempts.Load() != 2 {
		t.Fatalf("expected 2 attempts on 429 retry, got %d", sendAttempts.Load())
	}

	// 4. 502 retry succeeds on second attempt.
	sendAttempts.Store(0)
	mode.Store("retry_502_then_ok")
	if _, err := tg.sendMessageWithRetry(context.Background(), srv.Client(), token, parseTelegramConfig(cfg.Config), "<b>ok</b>", "ok"); err != nil {
		t.Fatalf("expected 502 retry to succeed, got %v", err)
	}
	if sendAttempts.Load() != 2 {
		t.Fatalf("expected 2 attempts on 502 retry, got %d", sendAttempts.Load())
	}

	// 5. Chat not found gives actionable hint and does NOT leak bot token.
	mode.Store("chat_not_found")
	badChatRes := tg.Test(context.Background(), cfg)
	if badChatRes.OK || !strings.Contains(badChatRes.Message, "/start") || strings.Contains(badChatRes.Message, token) {
		t.Fatalf("unexpected chat_not_found TestResult: %+v", badChatRes)
	}

	// 6. Invalid Bot Token triggers ErrAuthFailed in Run and redacts secret.
	badCfg := cfg
	badCfg.Secrets = map[string]string{"bot_token": "wrong:token_should_not_leak"}
	err := tg.Run(context.Background(), badCfg, &managerSink{mgr: mgr, kind: telegramKind})
	if !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("expected ErrAuthFailed on 401, got %v", err)
	}
	if strings.Contains(err.Error(), "wrong:token_should_not_leak") {
		t.Fatalf("token leaked in ErrAuthFailed: %v", err)
	}
}

func TestTelegramSuperOutboxPolicyAndDedup(t *testing.T) {
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	t.Setenv("no_proxy", "127.0.0.1,localhost")

	const token = "555666777:AA_OUTBOX_TEST_TOKEN"
	var (
		mu   sync.Mutex
		sent []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/getMe") {
			_, _ = w.Write([]byte(`{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"Collie","username":"collie_bot"}}`))
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		sent = append(sent, body.Text)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":9}}`))
	}))
	defer srv.Close()

	sp, mgr, tg, _ := newTestTelegramEnv(t)
	tg.apiBaseURL = srv.URL

	enabled := true
	if _, err := mgr.Save(telegramKind, SaveRequest{
		Enabled: &enabled,
		Config:  json.RawMessage(`{"chat_id":"123456"}`),
		Secrets: map[string]string{"bot_token": token},
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// 1. Web-active (<75s) with AlwaysNotify=false suppresses notification.
	sp.Seen("https://collie.example.com")
	sp.mu.Lock()
	sp.queueNotifyWithOriginLocked("collie", "web-active-suppressed", "", nil, false, false)
	sp.notifyBuf[len(sp.notifyBuf)-1].entryID = "e-suppressed"
	sp.mu.Unlock()
	sp.sendNotifications()
	mu.Lock()
	if len(sent) != 0 {
		mu.Unlock()
		t.Fatalf("expected 0 sends while Web active & AlwaysNotify=false, got %d", len(sent))
	}
	mu.Unlock()

	// 2. AlwaysNotify=true delivers even while Web active, and dedups duplicate entryID.
	sp.mu.Lock()
	sp.st.Settings.AlwaysNotify = true
	sp.notifyAt = time.Time{}
	sp.queueNotifyWithOriginLocked("collie", "decision-ready", "", nil, false, false, "批准", "取消")
	sp.notifyBuf[len(sp.notifyBuf)-1].entryID = "e-dup-1"
	sp.queueNotifyWithOriginLocked("collie", "decision-ready", "", nil, false, false, "批准", "取消")
	sp.notifyBuf[len(sp.notifyBuf)-1].entryID = "e-dup-1"
	sp.mu.Unlock()
	sp.sendNotifications()

	// Queue the exact same entryID again in a later batch -> must be deduplicated.
	sp.mu.Lock()
	sp.notifyAt = time.Time{}
	sp.queueNotifyWithOriginLocked("collie", "decision-ready", "", nil, false, false, "批准", "取消")
	sp.notifyBuf[len(sp.notifyBuf)-1].entryID = "e-dup-1"
	sp.mu.Unlock()
	sp.sendNotifications()

	mu.Lock()
	if len(sent) != 1 || !strings.Contains(sent[0], "decision-ready") || !strings.Contains(sent[0], "批准") {
		mu.Unlock()
		t.Fatalf("expected exactly 1 deduplicated send containing decision-ready, got %+v", sent)
	}
	mu.Unlock()

	// 3. NotifyLevel="quiet" suppresses plain collie reply, but delivers event errors and check/opt prompts.
	sp.mu.Lock()
	sp.st.Settings.NotifyLevel = "quiet"
	sp.notifyAt = time.Time{}
	if ok := sp.queueNotifyWithOriginLocked("collie", "plain-quiet-drop", "", nil, false, false); ok {
		sp.mu.Unlock()
		t.Fatal("quiet mode should skip plain collie reply")
	}
	if ok := sp.queueNotifyWithOriginLocked("event", "urgent-error", "error", nil, false, false); !ok {
		sp.mu.Unlock()
		t.Fatal("quiet mode must still queue event error alerts")
	}
	sp.notifyBuf[len(sp.notifyBuf)-1].entryID = "e-quiet-err"
	sp.mu.Unlock()
	sp.sendNotifications()

	mu.Lock()
	if len(sent) != 2 || !strings.Contains(sent[1], "urgent-error") {
		mu.Unlock()
		t.Fatalf("expected urgent-error to be sent in quiet mode, got %+v", sent)
	}
	mu.Unlock()
}

func TestTelegramBidirectionalInboundWhitelistOffsetOptionPickAndTyping(t *testing.T) {
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	t.Setenv("no_proxy", "127.0.0.1,localhost")

	const token = "777888999:AA_BIDIR_TELEGRAM_TOKEN"
	var (
		mu          sync.Mutex
		pollSeq     atomic.Int32
		seenOffsets []int64
		chatActions []map[string]any
		sentBodies  []map[string]any
	)
	typingCh := make(chan struct{}, 1)
	runCtx, cancelRun := context.WithCancel(context.Background())
	defer cancelRun()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		method := strings.TrimPrefix(r.URL.Path, "/bot"+token+"/")
		switch method {
		case "getMe":
			_, _ = w.Write([]byte(`{"ok":true,"result":{"id":999,"is_bot":true,"first_name":"Collie","username":"collie_bidir_bot"}}`))
		case "getUpdates":
			var req struct {
				Offset int64 `json:"offset"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			seenOffsets = append(seenOffsets, req.Offset)
			mu.Unlock()
			switch pollSeq.Add(1) {
			case 1:
				// Stranger chat, wrong topic thread, bot echo, valid topic message, and duplicate message.
				_, _ = w.Write([]byte(`{"ok":true,"result":[
					{"update_id":100,"message":{"message_id":1,"message_thread_id":77,"from":{"id":11,"is_bot":false},"chat":{"id":-100111,"type":"supergroup"},"text":"stranger chat"}},
					{"update_id":101,"message":{"message_id":2,"message_thread_id":88,"from":{"id":12,"is_bot":false},"chat":{"id":-100999888,"type":"supergroup"},"text":"wrong topic"}},
					{"update_id":102,"message":{"message_id":3,"message_thread_id":77,"from":{"id":999,"is_bot":true},"chat":{"id":-100999888,"type":"supergroup"},"text":"bot echo"}},
					{"update_id":103,"message":{"message_id":4,"message_thread_id":77,"from":{"id":12,"is_bot":false},"chat":{"id":-100999888,"type":"supergroup"},"text":"帮我看看服务器负载"}},
					{"update_id":104,"message":{"message_id":4,"message_thread_id":77,"from":{"id":12,"is_bot":false},"chat":{"id":-100999888,"type":"supergroup"},"text":"帮我看看服务器负载"}}
				]}`))
			default:
				select {
				case <-typingCh:
				case <-time.After(time.Second):
				}
				cancelRun()
				_, _ = w.Write([]byte(`{"ok":true,"result":[]}`))
			}
		case "sendChatAction":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			chatActions = append(chatActions, body)
			mu.Unlock()
			select {
			case typingCh <- struct{}{}:
			default:
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case "sendMessage":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			sentBodies = append(sentBodies, body)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":555}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	sp, mgr, tg, _ := newTestTelegramEnv(t)
	tg.apiBaseURL = srv.URL

	enabled := true
	if _, err := mgr.Save(telegramKind, SaveRequest{
		Enabled: &enabled,
		Config:  json.RawMessage(`{"chat_id":"-100999888","message_thread_id":77,"bidirectional":true}`),
		Secrets: map[string]string{"bot_token": token},
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	sink := &managerSink{mgr: mgr, kind: telegramKind}
	if err := tg.Run(runCtx, mgr.ConfigSnapshot(telegramKind), sink); err != nil {
		t.Fatalf("Run batch 1: %v", err)
	}

	// Verify offset advanced to 105 and persisted in SQLite cursor.
	mu.Lock()
	offsets := append([]int64(nil), seenOffsets...)
	actions := append([]map[string]any(nil), chatActions...)
	mu.Unlock()
	if len(offsets) < 2 || offsets[0] != 0 || offsets[1] != 105 {
		t.Fatalf("expected offset progression [0, 105, ...], got %+v", offsets)
	}
	if cur := parseTelegramCursor(mgr.Cursor(telegramKind)); cur.NextUpdateID != 105 {
		t.Fatalf("expected persisted cursor next_update_id=105, got %+v", cur)
	}
	if len(actions) == 0 || actions[0]["action"] != "typing" || actions[0]["chat_id"] != "-100999888" {
		t.Fatalf("expected sendChatAction(typing), got %+v", actions)
	}

	// Verify only the single allowed message entered chat:main.
	sp.mu.Lock()
	var userEntries []*Entry
	for _, e := range sp.st.Entries {
		if e.Role == "user" {
			userEntries = append(userEntries, e)
		}
	}
	sp.mu.Unlock()
	if len(userEntries) != 1 || userEntries[0].Channel != telegramKind || userEntries[0].Text != "帮我看看服务器负载" {
		t.Fatalf("expected 1 allowed Telegram user entry, got %+v", userEntries)
	}

	// Collie replies with options while Web UI is active (<75s, AlwaysNotify=false).
	// Bidirectional Telegram must deliver immediately in minimalist format without duplicating in SendNotices.
	sp.Seen("https://collie.example.com")
	sp.mu.Lock()
	sp.st.Settings.AlwaysNotify = false
	sp.mu.Unlock()

	replyEntry, _ := sp.Reply(mainThread, "当前负载 0.42，运行稳定 <ok>。", userEntries[0].ID, []string{"重启服务", "保持现状"})
	if replyEntry == nil {
		t.Fatal("sp.Reply returned nil")
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(sentBodies)
		mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	mu.Lock()
	if len(sentBodies) != 1 {
		mu.Unlock()
		t.Fatalf("expected 1 instant Telegram reply, got %d", len(sentBodies))
	}
	gotText, _ := sentBodies[0]["text"].(string)
	mu.Unlock()
	if !strings.Contains(gotText, "当前负载 0.42，运行稳定 &lt;ok&gt;。") || !strings.Contains(gotText, "1. 重启服务") || !strings.Contains(gotText, "2. 保持现状") {
		t.Fatalf("unexpected minimalist Telegram reply: %q", gotText)
	}
	for _, forbidden := range []string{"↩", "Collie：", "Collie ·", "打开 Collie", "https://collie.example.com"} {
		if strings.Contains(gotText, forbidden) {
			t.Fatalf("Telegram reply must not include %q, got %q", forbidden, gotText)
		}
	}

	// Subsequent outbox tick must not double-send replyEntry.
	sp.mu.Lock()
	sp.st.Settings.AlwaysNotify = true
	sp.notifyAt = time.Time{}
	sp.mu.Unlock()
	sp.sendNotifications()
	mu.Lock()
	if len(sentBodies) != 1 {
		mu.Unlock()
		t.Fatalf("expected zero duplicate sends in sendNotifications, got %d", len(sentBodies))
	}
	mu.Unlock()

	// User replies "2" in Telegram -> directly picks option 2 ("保持现状") on replyEntry!
	pickCtx, cancelPick := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelPick()
	var pickPolls atomic.Int32
	pickSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		method := strings.TrimPrefix(r.URL.Path, "/bot"+token+"/")
		switch method {
		case "getMe":
			_, _ = w.Write([]byte(`{"ok":true,"result":{"id":999,"is_bot":true,"first_name":"Collie","username":"collie_bidir_bot"}}`))
		case "getUpdates":
			if pickPolls.Add(1) == 1 {
				_, _ = w.Write([]byte(`{"ok":true,"result":[{"update_id":105,"message":{"message_id":5,"message_thread_id":77,"from":{"id":12,"is_bot":false},"chat":{"id":-100999888,"type":"supergroup"},"text":"2"}}]}`))
			} else {
				cancelPick()
				_, _ = w.Write([]byte(`{"ok":true,"result":[]}`))
			}
		default:
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		}
	}))
	defer pickSrv.Close()
	tg.apiBaseURL = pickSrv.URL
	_ = tg.Run(pickCtx, mgr.ConfigSnapshot(telegramKind), sink)

	sp.mu.Lock()
	pickedEntry := sp.findEntryLocked(replyEntry.ID)
	var pickState, pickText string
	if pickedEntry != nil && pickedEntry.Pick != nil {
		pickState = pickedEntry.Pick.State
		pickText = pickedEntry.Pick.Text
	}
	pendingAfter := sp.pendingLocked(time.Now())
	sp.mu.Unlock()
	if pickState != "picked" || pickText != "保持现状" || len(pendingAfter) != 0 {
		t.Fatalf("expected Telegram reply '2' to pick '保持现状' and clear pending, got state=%q text=%q pending=%+v", pickState, pickText, pendingAfter)
	}

	// Verify 409 Conflict returns clear diagnostic.
	conflictSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/getMe") {
			_, _ = w.Write([]byte(`{"ok":true,"result":{"id":999,"is_bot":true,"first_name":"Collie","username":"collie_bidir_bot"}}`))
			return
		}
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":409,"description":"Conflict: terminated by other getUpdates request"}`))
	}))
	defer conflictSrv.Close()
	tg.apiBaseURL = conflictSrv.URL
	if err := tg.Run(context.Background(), mgr.ConfigSnapshot(telegramKind), sink); err == nil || !strings.Contains(err.Error(), "409") {
		t.Fatalf("expected 409 conflict diagnostic, got %v", err)
	}
}
