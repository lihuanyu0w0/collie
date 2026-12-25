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

	tg := newTelegramAdapter(sp, mgr)
	tg.chunkSpacing = 0
	tg.retryBase = time.Millisecond
	tg.healthPeriod = time.Hour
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
	chunks := formatTelegramNoticeChunks(ns, "https://hub.example.com/collie?a=1&b=2", 600)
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
	}
	last := chunks[len(chunks)-1]
	if !strings.Contains(last.html, `href="https://hub.example.com/collie?a=1&amp;b=2"`) {
		t.Fatalf("last chunk missing escaped jump link: %s", last.html)
	}
	if !strings.Contains(last.html, "继续 &lt;deploy&gt;") {
		t.Fatalf("last chunk missing escaped options: %s", last.html)
	}

	// Non-http(s) links must be dropped.
	badChunks := formatTelegramNoticeChunks([]notice{{text: "hello"}}, "javascript:alert(1)", 600)
	if len(badChunks) != 1 || strings.Contains(badChunks[0].html, "javascript:") {
		t.Fatalf("unsafe link was not stripped: %+v", badChunks)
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
	if err := tg.sendMessageWithRetry(context.Background(), srv.Client(), token, parseTelegramConfig(cfg.Config), "<b>bad", "plain fallback"); err != nil {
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
	if err := tg.sendMessageWithRetry(context.Background(), srv.Client(), token, parseTelegramConfig(cfg.Config), "<b>ok</b>", "ok"); err != nil {
		t.Fatalf("expected 429 retry to succeed, got %v", err)
	}
	if sendAttempts.Load() != 2 {
		t.Fatalf("expected 2 attempts on 429 retry, got %d", sendAttempts.Load())
	}

	// 4. 502 retry succeeds on second attempt.
	sendAttempts.Store(0)
	mode.Store("retry_502_then_ok")
	if err := tg.sendMessageWithRetry(context.Background(), srv.Client(), token, parseTelegramConfig(cfg.Config), "<b>ok</b>", "ok"); err != nil {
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
