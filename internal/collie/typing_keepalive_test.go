package collie

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTelegramContinuousTypingKeepalive(t *testing.T) {
	t.Parallel()

	var (
		mu              sync.Mutex
		typingCalls     int
		sendMsgCalls    int
		callbackAnswers int
	)
	typingCh := make(chan struct{}, 32)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/bot123456:TESTTOKEN/sendChatAction":
			mu.Lock()
			typingCalls++
			mu.Unlock()
			select {
			case typingCh <- struct{}{}:
			default:
			}
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case "/bot123456:TESTTOKEN/sendMessage":
			mu.Lock()
			sendMsgCalls++
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":999}}`))
		case "/bot123456:TESTTOKEN/answerCallbackQuery":
			mu.Lock()
			callbackAnswers++
			mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		}
	}))
	defer srv.Close()

	sp, mgr, tg, _ := newTestTelegramEnv(t)
	tg.apiBaseURL = srv.URL
	tg.httpClient = srv.Client()
	tg.typingInterval = 25 * time.Millisecond
	tg.typingMaxTTL = 2 * time.Second
	tg.chunkSpacing = 0

	enabled := true
	if _, err := mgr.Save(telegramKind, SaveRequest{
		Enabled: &enabled,
		Config:  json.RawMessage(`{"chat_id":"10001","bidirectional":true}`),
		Secrets: map[string]string{"bot_token": "123456:TESTTOKEN"},
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	tc := TelegramConfig{ChatID: "10001", Bidirectional: true}

	// 1. Start typing: immediate send + periodic refresh (>=3 calls within 150ms).
	parentCtx, parentCancel := context.WithCancel(context.Background())
	defer parentCancel()
	tg.startTyping(parentCtx, srv.Client(), "123456:TESTTOKEN", tc)

	for i := 0; i < 3; i++ {
		select {
		case <-typingCh:
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for Telegram typing refresh #%d", i+1)
		}
	}

	// 2. Smooth reset on a second inbound message: replaces old session cleanly without leak.
	tg.startTyping(parentCtx, srv.Client(), "123456:TESTTOKEN", tc)
	select {
	case <-typingCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for Telegram typing after reset")
	}

	// 3. SendReply stops typing immediately.
	if _, err := tg.SendReply(context.Background(), &Entry{
		ID:             "e-tg-typing-1",
		Role:           "collie",
		Text:           "处理完成",
		telegramOrigin: true,
	}, ""); err != nil {
		t.Fatalf("SendReply: %v", err)
	}
	tg.typingWG.Wait()

	mu.Lock()
	countAfterReply := typingCalls
	mu.Unlock()
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	countLater := typingCalls
	mu.Unlock()
	if countLater != countAfterReply {
		t.Fatalf("expected Telegram typing to stop after SendReply: before=%d after=%d", countAfterReply, countLater)
	}

	// 4. NotifyRouterFailure stops typing immediately.
	tg.startTyping(parentCtx, srv.Client(), "123456:TESTTOKEN", tc)
	select {
	case <-typingCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for typing before NotifyRouterFailure")
	}
	if err := tg.NotifyRouterFailure(context.Background(), "e-tg-err-1", "router crashed"); err != nil {
		t.Fatalf("NotifyRouterFailure: %v", err)
	}
	tg.typingWG.Wait()

	// 5. Super.clearRouterActiveTurnLocked stops typing.
	tg.startTyping(parentCtx, srv.Client(), "123456:TESTTOKEN", tc)
	select {
	case <-typingCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for typing before clearRouterActiveTurnLocked")
	}
	sp.mu.Lock()
	sp.clearRouterActiveTurnLocked()
	sp.mu.Unlock()
	tg.typingWG.Wait()

	// 6. Max TTL cap stops typing automatically without goroutine leak.
	tg.typingMaxTTL = 70 * time.Millisecond
	tg.startTyping(parentCtx, srv.Client(), "123456:TESTTOKEN", tc)
	doneTTL := make(chan struct{})
	go func() {
		tg.typingWG.Wait()
		close(doneTTL)
	}()
	select {
	case <-doneTTL:
	case <-time.After(time.Second):
		t.Fatal("Telegram typing did not stop upon typingMaxTTL expiration")
	}

	// 7. Parent context cancel stops typing cleanly.
	tg.typingMaxTTL = 5 * time.Second
	cancelCtx, cancelFn := context.WithCancel(context.Background())
	tg.startTyping(cancelCtx, srv.Client(), "123456:TESTTOKEN", tc)
	select {
	case <-typingCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for typing before parent cancel")
	}
	cancelFn()
	doneCancel := make(chan struct{})
	go func() {
		tg.typingWG.Wait()
		close(doneCancel)
	}()
	select {
	case <-doneCancel:
	case <-time.After(time.Second):
		t.Fatal("Telegram typing did not stop upon parent ctx cancel")
	}

	// 8. Instant built-in slash command (/status) does not start typing keepalive.
	mu.Lock()
	beforeCmd := typingCalls
	mu.Unlock()
	handled := tg.tryHandleCommand(context.Background(), srv.Client(), "123456:TESTTOKEN", tc, "/status")
	if !handled {
		t.Fatal("expected /status to be handled as built-in instant command")
	}
	time.Sleep(60 * time.Millisecond)
	mu.Lock()
	afterCmd := typingCalls
	mu.Unlock()
	if afterCmd != beforeCmd {
		t.Fatalf("instant /status command should not trigger typing keepalive: before=%d after=%d", beforeCmd, afterCmd)
	}
}

func TestWeChatContinuousTypingKeepalive(t *testing.T) {
	t.Parallel()

	const (
		botToken = "wx-typing-token-001"
		botID    = "bot@im.bot"
		userID   = "owner@im.wechat"
		ctxTok   = "ctx-typing-001"
		ticket   = "ticket-typing-001"
	)

	var (
		mu       sync.Mutex
		statuses []int
	)
	onCh := make(chan struct{}, 32)
	offCh := make(chan struct{}, 8)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/ilink/bot/getconfig":
			_ = json.NewEncoder(w).Encode(ilinkGetConfigResp{Ret: 0, TypingTicket: ticket})
		case "/ilink/bot/sendtyping":
			var req ilinkSendTypingReq
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			statuses = append(statuses, req.Status)
			mu.Unlock()
			if req.Status == wechatTypingStatusOn {
				select {
				case onCh <- struct{}{}:
				default:
				}
			} else if req.Status == wechatTypingStatusOff {
				select {
				case offCh <- struct{}{}:
				default:
				}
			}
			_, _ = w.Write([]byte(`{"ret":0}`))
		case "/ilink/bot/sendmessage":
			_, _ = w.Write([]byte(`{"ret":0}`))
		default:
			_, _ = w.Write([]byte(`{"ret":0}`))
		}
	}))
	defer srv.Close()

	sp, mgr, wx, _ := newTestWeChatEnv(t)
	wx.baseURLOverride = srv.URL
	wx.typingInterval = 25 * time.Millisecond
	wx.typingMaxTTL = 2 * time.Second
	wx.chunkSpacing = 0

	enabled := true
	if _, err := mgr.Save(wechatKind, SaveRequest{
		Enabled: &enabled,
		Config:  json.RawMessage(`{"ilink_bot_id":"` + botID + `","ilink_user_id":"` + userID + `","bidirectional":true}`),
		Secrets: map[string]string{"bot_token": botToken, "context_token": ctxTok},
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	wx.saveCursor(WeChatCursor{ContextUpdatedAt: wx.now().UTC().Format(time.RFC3339)})

	// 1. Start typing: immediate status=1 + periodic refreshes.
	parentCtx, parentCancel := context.WithCancel(context.Background())
	defer parentCancel()
	wx.startTyping(parentCtx, srv.URL, botToken, userID, ctxTok)

	for i := 0; i < 3; i++ {
		select {
		case <-onCh:
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for WeChat typing status=1 #%d", i+1)
		}
	}

	// 2. Smooth reset on a second inbound message must NOT emit premature status=2.
	wx.startTyping(parentCtx, srv.URL, botToken, userID, ctxTok)
	select {
	case <-onCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for WeChat typing status=1 after reset")
	}
	time.Sleep(40 * time.Millisecond)
	mu.Lock()
	for _, s := range statuses {
		if s == wechatTypingStatusOff {
			mu.Unlock()
			t.Fatalf("smooth reset must not send premature status=2 cancel, got %+v", statuses)
		}
	}
	mu.Unlock()

	// 3. SendReply stops typing and sends status=2 cancel.
	if _, err := wx.SendReply(context.Background(), &Entry{
		ID:           "e-wx-typing-1",
		Role:         "collie",
		Text:         "微信回复完成",
		wechatOrigin: true,
	}, ""); err != nil {
		t.Fatalf("SendReply: %v", err)
	}
	wx.typingWG.Wait()
	select {
	case <-offCh:
	case <-time.After(time.Second):
		t.Fatal("expected WeChat sendtyping(status=2) after SendReply")
	}

	mu.Lock()
	countAfterReply := len(statuses)
	mu.Unlock()
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	countLater := len(statuses)
	mu.Unlock()
	if countLater != countAfterReply {
		t.Fatalf("expected WeChat typing to stay stopped after SendReply: before=%d after=%d", countAfterReply, countLater)
	}

	drainCh := func(ch chan struct{}) {
		for {
			select {
			case <-ch:
			default:
				return
			}
		}
	}

	// 4. Super.clearRouterActiveTurnLocked stops typing and sends status=2.
	drainCh(onCh)
	drainCh(offCh)
	wx.startTyping(parentCtx, srv.URL, botToken, userID, ctxTok)
	select {
	case <-onCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for WeChat typing before clearRouterActiveTurnLocked")
	}
	sp.mu.Lock()
	sp.clearRouterActiveTurnLocked()
	sp.mu.Unlock()
	wx.typingWG.Wait()
	select {
	case <-offCh:
	case <-time.After(time.Second):
		t.Fatal("expected WeChat status=2 after clearRouterActiveTurnLocked")
	}

	// 5. Max TTL cap stops typing and sends status=2 without goroutine leak.
	drainCh(onCh)
	drainCh(offCh)
	wx.typingMaxTTL = 70 * time.Millisecond
	wx.startTyping(parentCtx, srv.URL, botToken, userID, ctxTok)
	doneTTL := make(chan struct{})
	go func() {
		wx.typingWG.Wait()
		close(doneTTL)
	}()
	select {
	case <-doneTTL:
	case <-time.After(time.Second):
		t.Fatal("WeChat typing did not stop upon typingMaxTTL expiration")
	}
	select {
	case <-offCh:
	case <-time.After(time.Second):
		t.Fatal("expected WeChat status=2 upon typingMaxTTL expiration")
	}

	// 6. Parent context cancel stops typing, sends status=2, and drains goroutine.
	drainCh(onCh)
	drainCh(offCh)
	wx.typingMaxTTL = 5 * time.Second
	var cancelSent atomic.Bool
	cancelCtx, cancelFn := context.WithCancel(context.Background())
	wx.startTyping(cancelCtx, srv.URL, botToken, userID, ctxTok)
	select {
	case <-onCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for WeChat typing before parent cancel")
	}
	cancelFn()
	wx.typingWG.Wait()
	select {
	case <-offCh:
		cancelSent.Store(true)
	case <-time.After(time.Second):
	}
	if !cancelSent.Load() {
		t.Fatal("expected WeChat status=2 upon parent context cancel")
	}
}
