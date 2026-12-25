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

func TestTelegramCommandParsing(t *testing.T) {
	cases := []struct {
		text     string
		selfBot  string
		wantCmd  string
		wantArgs string
		wantOK   bool
	}{
		{"/status", "collie_bot", "status", "", true},
		{"  /STATUS@collie_bot  ", "collie_bot", "status", "", true},
		{"/stop@COLLIE_BOT worker-a", "collie_bot", "stop", "worker-a", true},
		{"/stop worker-b  ", "collie_bot", "stop", "worker-b", true},
		{"/start@collie_bot welcome", "collie_bot", "start", "welcome", true},
		{"/status@other_bot", "collie_bot", "", "", false},
		{"/status@any_bot", "", "status", "", true},
		{"status", "collie_bot", "", "", false},
		{"/", "collie_bot", "", "", false},
		{"/bad-cmd", "collie_bot", "", "", false},
	}
	for _, tc := range cases {
		cmd, args, ok := parseTelegramCommand(tc.text, tc.selfBot)
		if ok != tc.wantOK || cmd != tc.wantCmd || args != tc.wantArgs {
			t.Errorf("parseTelegramCommand(%q, %q) = (%q, %q, %v), want (%q, %q, %v)",
				tc.text, tc.selfBot, cmd, args, ok, tc.wantCmd, tc.wantArgs, tc.wantOK)
		}
	}
}

func TestTelegramBidirectionalStartupWebhookAndCommands(t *testing.T) {
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	t.Setenv("no_proxy", "127.0.0.1,localhost")

	const token = "555666777:AA_STARTUP_MENU_TOKEN"
	var (
		mu             sync.Mutex
		callOrder      []string
		deleteWHBody   map[string]any
		setCommandsReq struct {
			Commands []telegramBotCommand `json:"commands"`
		}
	)
	runCtx, cancelRun := context.WithCancel(context.Background())
	defer cancelRun()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		method := strings.TrimPrefix(r.URL.Path, "/bot"+token+"/")
		mu.Lock()
		callOrder = append(callOrder, method)
		mu.Unlock()
		switch method {
		case "getMe":
			_, _ = w.Write([]byte(`{"ok":true,"result":{"id":777,"is_bot":true,"first_name":"Collie","username":"collie_menu_bot"}}`))
		case "deleteWebhook":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			deleteWHBody = body
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case "setMyCommands":
			var body struct {
				Commands []telegramBotCommand `json:"commands"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			setCommandsReq = body
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case "getUpdates":
			cancelRun()
			_, _ = w.Write([]byte(`{"ok":true,"result":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	_, mgr, tg, _ := newTestTelegramEnv(t)
	tg.apiBaseURL = srv.URL

	enabled := true
	if _, err := mgr.Save(telegramKind, SaveRequest{
		Enabled: &enabled,
		Config:  json.RawMessage(`{"chat_id":"123456","bidirectional":true}`),
		Secrets: map[string]string{"bot_token": token},
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	sink := &managerSink{mgr: mgr, kind: telegramKind}
	if err := tg.Run(runCtx, mgr.ConfigSnapshot(telegramKind), sink); err != nil {
		t.Fatalf("Run: %v", err)
	}

	mu.Lock()
	order := append([]string(nil), callOrder...)
	whBody := deleteWHBody
	cmds := append([]telegramBotCommand(nil), setCommandsReq.Commands...)
	mu.Unlock()

	if len(order) < 4 || order[0] != "getMe" || order[1] != "deleteWebhook" || order[2] != "setMyCommands" || order[3] != "getUpdates" {
		t.Fatalf("unexpected startup call order: %+v", order)
	}
	dropVal, exists := whBody["drop_pending_updates"]
	if !exists || dropVal != false {
		t.Fatalf("expected deleteWebhook drop_pending_updates=false, got %+v", whBody)
	}
	wantCmds := []string{"status", "pending", "topics", "quota", "pair", "restart", "stop", "help"}
	if len(cmds) != len(wantCmds) {
		t.Fatalf("expected %d menu commands, got %d (%+v)", len(wantCmds), len(cmds), cmds)
	}
	for i, name := range wantCmds {
		if cmds[i].Command != name || strings.TrimSpace(cmds[i].Description) == "" {
			t.Fatalf("command[%d] = %+v, want %q with non-empty Chinese description", i, cmds[i], name)
		}
	}

	// Verify one-way notify mode does not call deleteWebhook/setMyCommands/getUpdates.
	mu.Lock()
	callOrder = nil
	mu.Unlock()
	oneWayCtx, cancelOneWay := context.WithCancel(context.Background())
	if _, err := mgr.Save(telegramKind, SaveRequest{
		Enabled: &enabled,
		Config:  json.RawMessage(`{"chat_id":"123456","bidirectional":false}`),
		Secrets: map[string]string{"bot_token": token},
	}); err != nil {
		t.Fatalf("Save one-way: %v", err)
	}
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancelOneWay()
	}()
	if err := tg.Run(oneWayCtx, mgr.ConfigSnapshot(telegramKind), sink); err != nil {
		t.Fatalf("Run one-way: %v", err)
	}
	mu.Lock()
	oneWayOrder := append([]string(nil), callOrder...)
	mu.Unlock()
	if len(oneWayOrder) != 1 || oneWayOrder[0] != "getMe" {
		t.Fatalf("one-way mode should only call getMe, got %+v", oneWayOrder)
	}
}

func TestTelegramBuiltinCommandsEndToEnd(t *testing.T) {
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	t.Setenv("no_proxy", "127.0.0.1,localhost")

	const (
		token       = "888999000:AA_BUILTIN_COMMANDS_TOKEN"
		masterToken = "MASTER_PERMANENT_SECRET_TOKEN_NEVER_EXPOSE"
	)

	sp, mgr, tg, _ := newTestTelegramEnv(t)
	now := time.Date(2026, 12, 25, 22, 0, 0, 0, time.Local)
	tg.nowFn = func() time.Time { return now }

	// Attach minimal Server with Auth, Herdr machines, and public URLs for /status & /pair.
	auth := newAuth(sp.db, masterToken)
	auth.now = func() time.Time { return now }
	h := &Herdr{
		local:   &Machine{ID: "", Name: "devbox", Local: true, Online: true},
		remote:  map[string]*Machine{"nas": {ID: "nas", Name: "home-nas", Online: true}, "off": {ID: "off", Name: "offline-box", Online: false}},
		aliases: map[string]string{"nas": "NAS节点"},
	}
	sp.s = &Server{
		sup:        sp,
		auths:      auth,
		herdr:      h,
		publicURLs: []string{"https://collie.example.net"},
		port:       7788,
	}

	// Populate state: Router settings (with exhausted quota error), workers, timers, pending cards, topics.
	sp.mu.Lock()
	sp.st.Settings.RouterKind = "claude"
	sp.st.Settings.RouterModel = "claude-opus-4-6"
	sp.routerErr = &RouterErrorView{Code: "quota", Reason: "当前模型额度已用尽"}
	sp.st.Workers["build-api"] = &Worker{
		Name:      "build-api",
		Label:     "修复登录接口",
		Status:    workerStatusWorking,
		Machine:   "nas",
		Topic:     "登录鉴权",
		CreatedAt: now.Add(-15 * time.Minute),
	}
	sp.st.Workers["done-old"] = &Worker{
		Name:      "done-old",
		Status:    workerStatusGone,
		Ended:     true,
		EndedAt:   now.Add(-time.Hour),
		CreatedAt: now.Add(-2 * time.Hour),
	}
	sp.st.Timers = append(sp.st.Timers,
		&Timer{
			ID:      "tm1",
			Enabled: true,
			Text:    "巡检服务健康度",
			NextRun: now.Add(30 * time.Minute),
		},
		&Timer{
			ID:      "tm2",
			Enabled: false,
			Text:    "已停用任务",
		},
	)
	sp.st.PinnedTopics = []string{"登录鉴权"}
	sp.st.Entries = append(sp.st.Entries,
		&Entry{
			ID:      "e1",
			Role:    "collie",
			Thread:  mainThread,
			Topic:   "上线审批",
			Text:    "是否立即发布灰度版本？",
			Options: []string{"发布灰度", "暂缓"},
			At:      now.Add(-5 * time.Minute),
		},
		&Entry{
			ID:     "e2",
			Role:   "collie",
			Thread: mainThread,
			Topic:  "登录鉴权",
			Text:   "请确认新证书已同步到边缘节点。",
			Check:  true,
			At:     now.Add(-20 * time.Minute),
		},
	)
	sp.mu.Unlock()

	resetStr := now.Add(2 * time.Hour).Format(time.RFC3339)
	tg.quotaFn = func(ctx context.Context) QuotaSnapshot {
		return QuotaSnapshot{
			Agents: []AgentQuota{
				{
					Kind:   "claude",
					Name:   "Claude",
					Plan:   "Max",
					Status: "ok",
					Pools: []QuotaPool{
						{
							Group: "5h",
							Windows: []QuotaWindow{
								{ID: "session", Label: "5小时窗口", RemainingPct: 0, Over: true, ResetsAt: &resetStr},
							},
						},
					},
				},
				{
					Kind:   "codex",
					Name:   "Codex",
					Plan:   "Pro",
					Status: "ok",
					Pools: []QuotaPool{
						{
							Windows: []QuotaWindow{
								{ID: "primary", Label: "5小时窗口", RemainingPct: 82},
							},
						},
					},
				},
			},
			TokenUsage: &QuotaTokenUsage{TodayTokens: 125000, WeekTokens: 980000},
		}
	}

	var (
		restarted   atomic.Int32
		stoppedList []string
		stopMu      sync.Mutex
	)
	tg.restartRouterFn = func(ctx context.Context) error {
		restarted.Add(1)
		return nil
	}
	tg.stopWorkerFn = func(ctx context.Context, name string) (int, map[string]any) {
		stopMu.Lock()
		stoppedList = append(stoppedList, name)
		stopMu.Unlock()
		return http.StatusOK, map[string]any{"ok": true}
	}

	inboundTexts := []string{
		"/start",
		"/help@collie_cmd_bot",
		"/status@collie_cmd_bot",
		"/pending",
		"/topics",
		"/quota",
		"/pair",
		"/restart@collie_cmd_bot",
		"/stop",
		"/stop no-such-worker",
		"/stop done-old",
		"/stop@collie_cmd_bot build-api",
		"/status@other_bot_ignored",
		"/unknown_slash hello",
	}

	var (
		mu       sync.Mutex
		sentMsgs []string
		pollSeq  atomic.Int32
	)
	runCtx, cancelRun := context.WithCancel(context.Background())
	defer cancelRun()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		method := strings.TrimPrefix(r.URL.Path, "/bot"+token+"/")
		switch method {
		case "getMe":
			_, _ = w.Write([]byte(`{"ok":true,"result":{"id":888,"is_bot":true,"first_name":"Collie","username":"collie_cmd_bot"}}`))
		case "deleteWebhook", "setMyCommands", "sendChatAction":
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case "getUpdates":
			if pollSeq.Add(1) == 1 {
				updates := make([]telegramUpdate, 0, len(inboundTexts))
				for i, txt := range inboundTexts {
					updates = append(updates, telegramUpdate{
						UpdateID: int64(200 + i),
						Message: &telegramMessage{
							MessageID: int64(300 + i),
							From:      &telegramUser{ID: 42, IsBot: false},
							Chat:      telegramChat{ID: 123456, Type: "private"},
							Text:      txt,
						},
					})
				}
				b, _ := json.Marshal(map[string]any{"ok": true, "result": updates})
				_, _ = w.Write(b)
				return
			}
			cancelRun()
			_, _ = w.Write([]byte(`{"ok":true,"result":[]}`))
		case "sendMessage":
			var body struct {
				Text string `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			sentMsgs = append(sentMsgs, body.Text)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":901}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	tg.apiBaseURL = srv.URL

	enabled := true
	if _, err := mgr.Save(telegramKind, SaveRequest{
		Enabled: &enabled,
		Config:  json.RawMessage(`{"chat_id":"123456","bidirectional":true}`),
		Secrets: map[string]string{"bot_token": token},
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	sink := &managerSink{mgr: mgr, kind: telegramKind}
	if err := tg.Run(runCtx, mgr.ConfigSnapshot(telegramKind), sink); err != nil {
		t.Fatalf("Run: %v", err)
	}

	mu.Lock()
	replies := append([]string(nil), sentMsgs...)
	mu.Unlock()

	// 12 built-in commands replied locally; the last 2 (/status@other_bot_ignored and /unknown_slash) passed through.
	if len(replies) != 12 {
		t.Fatalf("expected 12 local command replies, got %d:\n%s", len(replies), strings.Join(replies, "\n---\n"))
	}

	// 0: /start
	if !strings.Contains(replies[0], "Collie") || !strings.Contains(replies[0], "/status") || !strings.Contains(replies[0], "/help") {
		t.Errorf("/start reply unexpected: %q", replies[0])
	}
	// 1: /help@collie_cmd_bot
	for _, cmd := range []string{"/status", "/pending", "/topics", "/quota", "/pair", "/restart", "/stop", "/help"} {
		if !strings.Contains(replies[1], cmd) {
			t.Errorf("/help missing %s: %q", cmd, replies[1])
		}
	}
	// 2: /status@collie_cmd_bot
	for _, want := range []string{"2/3", "devbox（本机）", "NAS节点", "build-api", "活跃定时任务：1", "待处理项：2"} {
		if !strings.Contains(replies[2], want) {
			t.Errorf("/status missing %q: %q", want, replies[2])
		}
	}
	if strings.Contains(replies[2], "done-old") {
		t.Errorf("/status should not list ended worker done-old: %q", replies[2])
	}
	// 3: /pending
	for _, want := range []string{"待处理项（2）", "上线审批", "1. 发布灰度", "2. 暂缓", "[待确认]", "登录鉴权"} {
		if !strings.Contains(replies[3], want) {
			t.Errorf("/pending missing %q: %q", want, replies[3])
		}
	}
	// 4: /topics
	for _, want := range []string{"上线审批", "登录鉴权", "[置顶]"} {
		if !strings.Contains(replies[4], want) {
			t.Errorf("/topics missing %q: %q", want, replies[4])
		}
	}
	// 5: /quota (works even when Router is in quota-exhausted error state!)
	for _, want := range []string{"claude-opus-4-6", "当前模型额度已用尽", "Claude", "剩余 0%", "[已用尽]", "Codex", "剩余 82%", "125.0K"} {
		if !strings.Contains(replies[5], want) {
			t.Errorf("/quota missing %q: %q", want, replies[5])
		}
	}
	// 6: /pair (10-minute code + link, NEVER exposes permanent master token)
	pairReply := replies[6]
	if strings.Contains(pairReply, masterToken) {
		t.Fatalf("/pair leaked permanent master token: %q", pairReply)
	}
	if !strings.Contains(pairReply, "10 分钟内有效") || !strings.Contains(pairReply, "https://collie.example.net/?pair=") {
		t.Errorf("/pair reply missing expected code/link: %q", pairReply)
	}
	// Extract generated code and verify it redeems via Hub Auth.
	idx := strings.Index(pairReply, "?pair=")
	if idx < 0 {
		t.Fatalf("/pair reply missing ?pair= query: %q", pairReply)
	}
	codePart := pairReply[idx+len("?pair="):]
	if nl := strings.IndexAny(codePart, "\n \t<"); nl >= 0 {
		codePart = codePart[:nl]
	}
	if dev, devTok, err := auth.redeem(codePart, "browser", "My Phone", "iOS"); err != nil || dev == nil || devTok == "" {
		t.Fatalf("generated /pair code %q failed to redeem: dev=%+v err=%v", codePart, dev, err)
	}
	// 7: /restart@collie_cmd_bot
	if restarted.Load() != 1 || !strings.Contains(replies[7], "重启") && !strings.Contains(replies[7], "拉起新会话") {
		t.Errorf("/restart failed: count=%d reply=%q", restarted.Load(), replies[7])
	}
	// 8: /stop (list running without killing)
	if !strings.Contains(replies[8], "build-api") || !strings.Contains(replies[8], "/stop &lt;任务名&gt;") {
		t.Errorf("/stop (no args) unexpected: %q", replies[8])
	}
	// 9: /stop no-such-worker
	if !strings.Contains(replies[9], "未找到") || !strings.Contains(replies[9], "build-api") {
		t.Errorf("/stop unknown unexpected: %q", replies[9])
	}
	// 10: /stop done-old
	if !strings.Contains(replies[10], "已结束或已停止") {
		t.Errorf("/stop ended worker unexpected: %q", replies[10])
	}
	// 11: /stop@collie_cmd_bot build-api
	stopMu.Lock()
	gotStopped := append([]string(nil), stoppedList...)
	stopMu.Unlock()
	if len(gotStopped) != 1 || gotStopped[0] != "build-api" || !strings.Contains(replies[11], "已停止任务：build-api") {
		t.Errorf("/stop exact match unexpected: stopped=%+v reply=%q", gotStopped, replies[11])
	}

	// Verify built-in commands never entered chat:main; only the 2 non-built-in messages did.
	sp.mu.Lock()
	var userTexts []string
	for _, e := range sp.st.Entries {
		if e.Role == "user" {
			userTexts = append(userTexts, e.Text)
		}
	}
	sp.mu.Unlock()
	if len(userTexts) != 2 || userTexts[0] != "/status@other_bot_ignored" || userTexts[1] != "/unknown_slash hello" {
		t.Fatalf("expected only non-built-in messages to enter chat:main, got %+v", userTexts)
	}
}

func TestTelegramRouterFailureFallbackAndDedup(t *testing.T) {
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	t.Setenv("no_proxy", "127.0.0.1,localhost")

	const token = "333444555:AA_ROUTER_FAILURE_FALLBACK_TOKEN"
	var (
		mu       sync.Mutex
		sentMsgs []string
	)
	sentCh := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		method := strings.TrimPrefix(r.URL.Path, "/bot"+token+"/")
		switch method {
		case "sendMessage":
			var body struct {
				Text string `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			sentMsgs = append(sentMsgs, body.Text)
			mu.Unlock()
			sentCh <- body.Text
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":777}}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		}
	}))
	defer srv.Close()

	sp, mgr, tg, dir := newTestTelegramEnv(t)
	tg.apiBaseURL = srv.URL

	enabled := true
	if _, err := mgr.Save(telegramKind, SaveRequest{
		Enabled: &enabled,
		Config:  json.RawMessage(`{"chat_id":"123456","bidirectional":true}`),
		Secrets: map[string]string{"bot_token": token},
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Wire fake Herdr RPC server so routerSettled can exercise both error-exhaustion and pane-crash paths.
	var readMode atomic.Value
	readMode.Store("api_error")
	sock := filepath.Join(dir, "herdr.sock")
	startFakeHerdrSocket(t, sock, func(method string, params map[string]any) (any, *HerdrError, bool) {
		switch method {
		case "pane.read":
			switch readMode.Load().(string) {
			case "api_error":
				return map[string]any{"read": map[string]any{
					"text": "Reply with `collie reply`.\nAPI Error: 500 Internal Server Error\n\n❯ ",
				}}, nil, false
			case "not_found":
				return nil, &HerdrError{Code: "not_found", Message: "pane not found"}, false
			}
		}
		return map[string]any{}, nil, false
	})
	sp.s = &Server{sup: sp, herdr: newHerdr(sock, "hub", dir), home: dir}

	// 1. Telegram inbound message -> Router retries exhausted -> immediate fallback notice with /restart.
	sink := &managerSink{mgr: mgr, kind: telegramKind}
	if err := sink.EmitHuman(context.Background(), HumanEvent{
		Source:   telegramKind,
		DedupKey: "tg-fail-1",
		Thread:   mainThread,
		From:     telegramKind,
		Text:     "帮我跑一下回归测试",
		ChatID:   "123456",
		ChatType: "p2p",
	}); err != nil {
		t.Fatalf("EmitHuman: %v", err)
	}

	sp.mu.Lock()
	var tgTrigID string
	for _, tr := range sp.st.Triggers {
		if tr.Channel == telegramKind {
			tr.Status = "delivered"
			tgTrigID = tr.ID
		}
	}
	if tgTrigID == "" {
		sp.mu.Unlock()
		t.Fatal("expected telegram trigger in state")
	}
	sp.routerAskedAt = time.Now().Add(-10 * time.Second)
	sp.routerAskedChat = true
	sp.routerTurnTriggers = []string{tgTrigID}
	sp.routerRetries = 10 // already exhausted retry budget
	sp.routerRetryWaits = []time.Duration{time.Millisecond}
	sp.mu.Unlock()

	sp.routerSettled(context.Background(), "pane-1")

	select {
	case msg := <-sentCh:
		if !strings.Contains(msg, "/restart") || !strings.Contains(msg, "Collie 异常") {
			t.Fatalf("unexpected router error fallback message: %q", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Telegram router error fallback notice")
	}

	// Subsequent outbox tick must NOT double-send the same error entry.
	sp.mu.Lock()
	sp.st.Settings.AlwaysNotify = true
	sp.notifyAt = time.Time{}
	sp.mu.Unlock()
	sp.sendNotifications()
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	afterOutbox := len(sentMsgs)
	mu.Unlock()
	if afterOutbox != 1 {
		t.Fatalf("expected zero duplicate outbox send for router error, got %d total sends", afterOutbox)
	}

	// 2. Fresh Telegram inbound resets throttle; Router pane crash (not_found) triggers fallback hint.
	tg.recordInboundTime(time.Now())
	readMode.Store("not_found")
	if err := sink.EmitHuman(context.Background(), HumanEvent{
		Source:   telegramKind,
		DedupKey: "tg-fail-2",
		Thread:   mainThread,
		From:     telegramKind,
		Text:     "再查一下状态",
		ChatID:   "123456",
		ChatType: "p2p",
	}); err != nil {
		t.Fatalf("EmitHuman 2: %v", err)
	}
	sp.mu.Lock()
	var tgTrigID2 string
	for _, tr := range sp.st.Triggers {
		if tr.Channel == telegramKind && tr.ID != tgTrigID {
			tr.Status = "delivered"
			tgTrigID2 = tr.ID
		}
	}
	sp.routerAskedAt = time.Now().Add(-10 * time.Second)
	sp.routerAskedChat = true
	sp.routerTurnTriggers = []string{tgTrigID2}
	sp.mu.Unlock()

	sp.routerSettled(context.Background(), "pane-1")

	select {
	case msg := <-sentCh:
		if !strings.Contains(msg, "/restart") || !strings.Contains(msg, "异常中断") {
			t.Fatalf("unexpected crash fallback message: %q", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Telegram router crash fallback notice")
	}

	// 3. Pure Web-originated turn crash must NOT fire Telegram fallback notice.
	sp.mu.Lock()
	webEntry := sp.addEntryLocked("user", mainThread, "web message", "", "")
	webTrig := sp.ingestLocked("chat", mainThread, "you", "web message", "", routerName, webEntry.ID)
	webTrig.Entry = webEntry.ID
	webTrig.Status = "delivered"
	sp.routerAskedAt = time.Now().Add(-10 * time.Second)
	sp.routerAskedChat = true
	sp.routerTurnTriggers = []string{webTrig.ID}
	sp.mu.Unlock()

	sp.routerSettled(context.Background(), "pane-1")
	select {
	case unexpected := <-sentCh:
		t.Fatalf("web-only turn failure must not trigger Telegram fallback alert, got: %q", unexpected)
	case <-time.After(150 * time.Millisecond):
	}
}
