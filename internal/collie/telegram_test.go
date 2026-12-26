package collie

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func setupTelegramTestEnv(t *testing.T, handler http.HandlerFunc) (*Super, *IntegrationManager, *TelegramAdapter, *httptest.Server) {
	t.Helper()
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	t.Setenv("no_proxy", "127.0.0.1,localhost")

	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "collie.db"))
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
	st.Settings.AlwaysNotify = true

	sp := &Super{dir: dir, db: db, st: st, secrets: sec}
	mgr := newIntegrationManager(sp, db, sec)
	sp.integrations = mgr

	tg := newTelegramAdapter(sp, mgr)
	tg.apiBaseURL = srv.URL
	tg.chunkSpacing = 0
	tg.retryBase = time.Millisecond
	tg.pollTimeoutSec = 0
	tg.pollIdleDelay = 5 * time.Millisecond
	tg.sleepFn = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	sp.telegram = tg
	mgr.Register(tg)
	return sp, mgr, tg, srv
}

func TestTelegramConfigDefaultsAndAllowedUserIDsValidation(t *testing.T) {
	// sync_hub_messages must default to false everywhere.
	def := defaultTelegramConfig()
	if def.SyncHubMessages {
		t.Fatalf("defaultTelegramConfig().SyncHubMessages = true, want false")
	}
	if !def.Bidirectional {
		t.Fatalf("defaultTelegramConfig().Bidirectional = false, want true")
	}
	parsedNil := parseTelegramConfig(nil)
	if parsedNil.SyncHubMessages {
		t.Fatalf("parseTelegramConfig(nil).SyncHubMessages = true, want false")
	}
	var nilAdapter *TelegramAdapter
	if nilAdapter.SyncHubMessages() {
		t.Fatalf("(*TelegramAdapter)(nil).SyncHubMessages() = true, want false")
	}

	tg := newTelegramAdapter(nil, nil)

	// Bidirectional with chat_id but empty allowed_user_ids must be rejected.
	if _, err := tg.ValidateSave(json.RawMessage(`{"chat_id":"-100123456","bidirectional":true}`)); err == nil {
		t.Fatal("ValidateSave accepted bidirectional config without allowed_user_ids")
	}

	// Non-positive or invalid allowed_user_ids must be rejected.
	for _, bad := range []string{
		`{"chat_id":"123","allowed_user_ids":[0]}`,
		`{"chat_id":"123","allowed_user_ids":[-42]}`,
		`{"chat_id":"123","allowed_user_ids":["not-a-number"]}`,
		`{"chat_id":"123","allowed_user_ids":"123,abc"}`,
	} {
		if _, err := tg.ValidateSave(json.RawMessage(bad)); err == nil {
			t.Fatalf("ValidateSave unexpectedly accepted %s", bad)
		}
	}

	// Valid comma-separated or array allowed_user_ids normalize & deduplicate cleanly.
	out, err := tg.ValidateSave(json.RawMessage(`{"chat_id":"-100123456","allowed_user_ids":"111, 222, 111"}`))
	if err != nil {
		t.Fatalf("ValidateSave valid string allowlist: %v", err)
	}
	got := parseTelegramConfig(out)
	if len(got.AllowedUserIDs) != 2 || got.AllowedUserIDs[0] != 111 || got.AllowedUserIDs[1] != 222 {
		t.Fatalf("normalized AllowedUserIDs = %v, want [111 222]", got.AllowedUserIDs)
	}
	if got.SyncHubMessages {
		t.Fatalf("SyncHubMessages = true when omitted, want false")
	}

	// Clearing config (empty chat_id) is allowed even with empty allowed_user_ids.
	if _, err := tg.ValidateSave(json.RawMessage(`{"chat_id":"","allowed_user_ids":[],"bidirectional":true}`)); err != nil {
		t.Fatalf("ValidateSave empty reset failed: %v", err)
	}

	// One-way notify mode does not require allowed_user_ids.
	if _, err := tg.ValidateSave(json.RawMessage(`{"chat_id":"-100123456","bidirectional":false}`)); err != nil {
		t.Fatalf("ValidateSave one-way notify failed: %v", err)
	}

	// IsConfigured enforces allowed_user_ids in bidirectional mode.
	cfgNoAllow := IntegrationConfig{
		Kind:    telegramKind,
		Config:  json.RawMessage(`{"chat_id":"-100123456","bidirectional":true}`),
		Secrets: map[string]string{"bot_token": "123:ABC"},
	}
	if tg.IsConfigured(cfgNoAllow) {
		t.Fatal("IsConfigured returned true for bidirectional config without allowed_user_ids")
	}
	cfgWithAllow := IntegrationConfig{
		Kind:    telegramKind,
		Config:  json.RawMessage(`{"chat_id":"-100123456","allowed_user_ids":[777],"bidirectional":true}`),
		Secrets: map[string]string{"bot_token": "123:ABC"},
	}
	if !tg.IsConfigured(cfgWithAllow) {
		t.Fatal("IsConfigured returned false for valid bidirectional config with allowed_user_ids")
	}
	cfgOneWay := IntegrationConfig{
		Kind:    telegramKind,
		Config:  json.RawMessage(`{"chat_id":"-100123456","bidirectional":false}`),
		Secrets: map[string]string{"bot_token": "123:ABC"},
	}
	if !tg.IsConfigured(cfgOneWay) {
		t.Fatal("IsConfigured returned false for valid one-way config")
	}

	// Run refuses to start bidirectional polling without allowed_user_ids.
	err = tg.Run(context.Background(), cfgNoAllow, nil)
	if !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("Run without allowed_user_ids err = %v, want ErrAuthFailed", err)
	}
}

func TestTelegramGroupChatSenderAllowlistAndNoPairCommand(t *testing.T) {
	const (
		token       = "123456:TEST_SECURITY_TOKEN"
		groupChatID = int64(-10099887766)
		ownerID     = int64(50001)
		intruderID  = int64(99999)
	)

	var (
		mu             sync.Mutex
		servedOnce     bool
		setCmdCalled   bool
		delHookCalled  bool
		sentMessages   []string
		answeredCBs    []map[string]any
		clearedMarkups int
	)

	sp, mgr, tg, _ := setupTelegramTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		method := strings.TrimPrefix(r.URL.Path, "/bot"+token+"/")
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		switch method {
		case "getMe":
			_, _ = w.Write([]byte(`{"ok":true,"result":{"id":4242,"is_bot":true,"first_name":"Collie","username":"collie_test_bot"}}`))
		case "deleteWebhook":
			delHookCalled = true
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case "setMyCommands":
			setCmdCalled = true
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case "getUpdates":
			if servedOnce {
				_, _ = w.Write([]byte(`{"ok":true,"result":[]}`))
				return
			}
			servedOnce = true
			updates := []telegramUpdate{
				// 1. Intruder in the configured group chat tries /pair -> MUST BE REJECTED.
				{
					UpdateID: 101,
					Message: &telegramMessage{
						MessageID: 1,
						Chat:      telegramChat{ID: groupChatID, Type: "supergroup"},
						From:      &telegramUser{ID: intruderID, Username: "intruder"},
						Text:      "/pair",
					},
				},
				// 2. Intruder in the configured group chat sends normal prompt -> MUST BE REJECTED.
				{
					UpdateID: 102,
					Message: &telegramMessage{
						MessageID: 2,
						Chat:      telegramChat{ID: groupChatID, Type: "supergroup"},
						From:      &telegramUser{ID: intruderID, Username: "intruder"},
						Text:      "delete everything",
					},
				},
				// 3. Anonymous admin (From == nil) in the configured group chat -> MUST BE REJECTED.
				{
					UpdateID: 103,
					Message: &telegramMessage{
						MessageID: 3,
						Chat:      telegramChat{ID: groupChatID, Type: "supergroup"},
						From:      nil,
						Text:      "anonymous command",
					},
				},
				// 4. Intruder taps inline option button in the configured group chat -> MUST BE REJECTED without clearing buttons.
				{
					UpdateID: 104,
					CallbackQuery: &telegramCallbackQuery{
						ID:   "cb-intruder",
						From: &telegramUser{ID: intruderID, Username: "intruder"},
						Message: &telegramMessage{
							MessageID: 55,
							Chat:      telegramChat{ID: groupChatID, Type: "supergroup"},
						},
						Data: "opt:e_opt_1:1",
					},
				},
				// 5. Owner sends "/pair" -> /pair command is removed, so it is NOT intercepted to mint any pairing code; flows as normal text.
				{
					UpdateID: 105,
					Message: &telegramMessage{
						MessageID: 4,
						Chat:      telegramChat{ID: groupChatID, Type: "supergroup"},
						From:      &telegramUser{ID: ownerID, Username: "owner"},
						Text:      "/pair",
					},
				},
				// 6. Owner sends normal chat message -> ACCEPTED.
				{
					UpdateID: 106,
					Message: &telegramMessage{
						MessageID: 5,
						Chat:      telegramChat{ID: groupChatID, Type: "supergroup"},
						From:      &telegramUser{ID: ownerID, Username: "owner"},
						Text:      "owner legitimate message",
					},
				},
				// 7. Owner taps inline option button -> ACCEPTED and buttons cleared.
				{
					UpdateID: 107,
					CallbackQuery: &telegramCallbackQuery{
						ID:   "cb-owner",
						From: &telegramUser{ID: ownerID, Username: "owner"},
						Message: &telegramMessage{
							MessageID: 55,
							Chat:      telegramChat{ID: groupChatID, Type: "supergroup"},
						},
						Data: "opt:e_opt_1:1",
					},
				},
			}
			b, _ := json.Marshal(map[string]any{"ok": true, "result": updates})
			_, _ = w.Write(b)
		case "sendMessage":
			sentMessages = append(sentMessages, string(raw))
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":900}}`))
		case "answerCallbackQuery":
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			answeredCBs = append(answeredCBs, m)
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case "editMessageReplyMarkup":
			clearedMarkups++
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		}
	})

	// Seed an open decision card for callback testing.
	sp.mu.Lock()
	sp.st.Entries = append(sp.st.Entries, &Entry{
		ID:      "e_opt_1",
		Role:    "collie",
		Thread:  mainThread,
		Text:    "Deploy now?",
		Options: []string{"Ship it", "Hold"},
		At:      time.Now(),
	})
	sp.mu.Unlock()

	cfgBytes, _ := json.Marshal(TelegramConfig{
		ChatID:         strconv.FormatInt(groupChatID, 10),
		AllowedUserIDs: []int64{ownerID},
		Bidirectional:  true,
	})
	enabled := true
	if _, err := mgr.Save(telegramKind, SaveRequest{
		Enabled: &enabled,
		Config:  cfgBytes,
		Secrets: map[string]string{"bot_token": token},
	}); err != nil {
		t.Fatalf("save telegram config: %v", err)
	}

	sink := &recordingEventSink{}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if len(sink.humanEvents()) >= 3 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()

	if err := tg.Run(ctx, mgr.ConfigSnapshot(telegramKind), sink); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	evs := sink.humanEvents()
	if len(evs) != 3 {
		t.Fatalf("emitted human events = %d (%+v), want 3 (owner /pair text, owner message, owner callback)", len(evs), evs)
	}
	if evs[0].Text != "/pair" || evs[1].Text != "owner legitimate message" || !evs[2].Pick || evs[2].ReEntryID != "e_opt_1" || evs[2].Text != "Ship it" {
		t.Fatalf("unexpected emitted events: %+v", evs)
	}
	for _, ev := range evs {
		if strings.Contains(ev.Text, "delete everything") || strings.Contains(ev.Text, "anonymous") {
			t.Fatalf("unauthorized sender leaked into EventSink: %+v", ev)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if !delHookCalled {
		t.Fatal("expected deleteWebhook to be called before polling")
	}
	if setCmdCalled {
		t.Fatal("setMyCommands must not be called (legacy Chinese slash menu removed)")
	}
	if len(sentMessages) != 0 {
		t.Fatalf("expected 0 direct bot replies (no /pair code generated), got %v", sentMessages)
	}
	if clearedMarkups != 1 {
		t.Fatalf("editMessageReplyMarkup calls = %d, want 1 (only after owner's tap, never intruder's)", clearedMarkups)
	}
	if len(answeredCBs) != 2 {
		t.Fatalf("answerCallbackQuery calls = %d, want 2 (1 unauthorized + 1 owner)", len(answeredCBs))
	}
	if answeredCBs[0]["callback_query_id"] != "cb-intruder" || answeredCBs[0]["text"] != "Unauthorized" {
		t.Fatalf("intruder callback response = %+v, want Unauthorized", answeredCBs[0])
	}
}

func TestTelegramSharedHTTPClientPoolReuse(t *testing.T) {
	tg := newTelegramAdapter(nil, nil)

	c1, err := tg.getHTTPClient("", false)
	if err != nil {
		t.Fatalf("getHTTPClient #1: %v", err)
	}
	c2, err := tg.getHTTPClient("", false)
	if err != nil {
		t.Fatalf("getHTTPClient #2: %v", err)
	}
	p1, err := tg.getHTTPClient("", true)
	if err != nil {
		t.Fatalf("getHTTPClient poll #1: %v", err)
	}
	if c1 != c2 {
		t.Fatal("repeated getHTTPClient calls did not reuse the same *http.Client instance")
	}
	if c1.Transport != p1.Transport {
		t.Fatal("API client and poll client did not share the same *http.Transport connection pool")
	}

	// Switching proxy URL rotates to a new pooled transport and reuses it consistently.
	cProxy1, err := tg.getHTTPClient("http://127.0.0.1:7890", false)
	if err != nil {
		t.Fatalf("getHTTPClient proxy #1: %v", err)
	}
	cProxy2, err := tg.getHTTPClient("http://127.0.0.1:7890", false)
	if err != nil {
		t.Fatalf("getHTTPClient proxy #2: %v", err)
	}
	if cProxy1 == c1 || cProxy1.Transport == c1.Transport {
		t.Fatal("changing proxy URL must allocate a new transport pool")
	}
	if cProxy1 != cProxy2 {
		t.Fatal("repeated proxy getHTTPClient calls did not reuse the proxy *http.Client pool")
	}
}

func TestTelegramTypingKeepaliveAndRetryAndSecretScrubbing(t *testing.T) {
	const token = "987654:SUPER_SECRET_TG_TOKEN"
	var typingCount atomic.Int32
	var sendAttempts atomic.Int32

	_, mgr, tg, _ := setupTelegramTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		method := strings.TrimPrefix(r.URL.Path, "/bot"+token+"/")
		switch method {
		case "sendChatAction":
			typingCount.Add(1)
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case "sendMessage":
			n := sendAttempts.Add(1)
			if n == 1 {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":1}}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":777}}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		}
	})

	cfgBytes, _ := json.Marshal(TelegramConfig{
		ChatID:         "123456789",
		AllowedUserIDs: []int64{123456789},
		Bidirectional:  true,
	})
	enabled := true
	if _, err := mgr.Save(telegramKind, SaveRequest{
		Enabled: &enabled,
		Config:  cfgBytes,
		Secrets: map[string]string{"bot_token": token},
	}); err != nil {
		t.Fatalf("save: %v", err)
	}

	tg.typingInterval = 20 * time.Millisecond
	tg.typingMaxTTL = 2 * time.Second
	client, err := tg.getHTTPClient("", false)
	if err != nil {
		t.Fatalf("getHTTPClient: %v", err)
	}
	tg.startTyping(context.Background(), client, token, parseTelegramConfig(cfgBytes))

	deadline := time.Now().Add(500 * time.Millisecond)
	for typingCount.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if typingCount.Load() < 2 {
		t.Fatalf("typingCount = %d, want >= 2 refreshes", typingCount.Load())
	}

	// SendReply stops typing and retries transient 429 cleanly.
	rcpt, err := tg.SendReply(context.Background(), &Entry{
		ID:           "e_tg_1",
		Role:         "collie",
		Text:         "All checks passed.",
		replyChannel: telegramKind,
	}, "")
	if err != nil {
		t.Fatalf("SendReply: %v", err)
	}
	if rcpt.ExternalID != "777" {
		t.Fatalf("ExternalID = %q, want 777", rcpt.ExternalID)
	}
	if sendAttempts.Load() != 2 {
		t.Fatalf("sendAttempts = %d, want 2 (1 retry after 429)", sendAttempts.Load())
	}
	tg.typingWG.Wait()

	// Secret scrubbing removes raw bot token and proxy userinfo.
	scrubbed := scrubTelegramSecrets("Post https://api.telegram.org/bot"+token+"/sendMessage via http://alice:pw@127.0.0.1:7890", token)
	if strings.Contains(scrubbed, token) || strings.Contains(scrubbed, "alice:pw") {
		t.Fatalf("scrubTelegramSecrets leaked credentials: %s", scrubbed)
	}
}

func TestTelegramSyncHubMessagesOffByDefaultIsolatesHubNotices(t *testing.T) {
	const token = "111222:SYNC_HUB_TOKEN"
	var mu sync.Mutex
	var sent []string

	_, mgr, tg, _ := setupTelegramTestEnv(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/sendMessage") {
			raw, _ := io.ReadAll(r.Body)
			mu.Lock()
			sent = append(sent, string(raw))
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":10}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	})

	// Omit sync_hub_messages in config JSON -> defaults to false.
	enabled := true
	if _, err := mgr.Save(telegramKind, SaveRequest{
		Enabled: &enabled,
		Config:  json.RawMessage(`{"chat_id":"10001","allowed_user_ids":[10001],"bidirectional":true}`),
		Secrets: map[string]string{"bot_token": token},
	}); err != nil {
		t.Fatalf("save: %v", err)
	}
	if tg.SyncHubMessages() {
		t.Fatal("SyncHubMessages() = true when omitted, want false")
	}

	// SendNotices with 1 unpinned Hub notice + 1 Telegram-pinned notice -> only Telegram-pinned delivered.
	mgr.SendNotices(context.Background(), []notice{
		{entryID: "e_web", text: "hub-web-only"},
		{entryID: "e_tg", text: "telegram-pinned-only", targetChannel: telegramKind},
	}, "")

	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 1 || !strings.Contains(sent[0], "telegram-pinned-only") || strings.Contains(sent[0], "hub-web-only") {
		t.Fatalf("sent notices = %v, want only telegram-pinned-only", sent)
	}
}

type recordingEventSink struct {
	mu     sync.Mutex
	humans []HumanEvent
	health IntegrationHealth
}

func (r *recordingEventSink) EmitHuman(_ context.Context, ev HumanEvent) error {
	r.mu.Lock()
	r.humans = append(r.humans, ev)
	r.mu.Unlock()
	return nil
}

func (r *recordingEventSink) EmitEvent(_ context.Context, _ ExternalEvent) (bool, error) {
	return true, nil
}

func (r *recordingEventSink) ReportHealth(state HealthState, detail string) {
	r.mu.Lock()
	r.health = IntegrationHealth{State: state, Detail: detail}
	r.mu.Unlock()
}

func (r *recordingEventSink) humanEvents() []HumanEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]HumanEvent(nil), r.humans...)
}
