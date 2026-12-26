package collie

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type dualChannelTestHarness struct {
	sp  *Super
	mgr *IntegrationManager
	wx  *WeChatAdapter
	tg  *TelegramAdapter

	mu     sync.Mutex
	wxSent []string
	tgSent []string

	wxFailSend atomic.Bool
}

func newDualChannelTestHarness(t *testing.T) *dualChannelTestHarness {
	t.Helper()
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	t.Setenv("no_proxy", "127.0.0.1,localhost")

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
	st.Settings.AlwaysNotify = true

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

	h := &dualChannelTestHarness{sp: sp, mgr: mgr}

	const (
		wxBotToken = "wx-dual-token-12345"
		wxBotID    = "bot-dual@im.bot"
		wxUserID   = "owner-dual@im.wechat"
		wxCtxTok   = "ctx-dual-001"
		tgToken    = "123456789:AA_DUAL_CHANNEL_TEST_TOKEN"
		tgChatID   = "987654321"
	)

	wxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/ilink/bot/sendmessage":
			if h.wxFailSend.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`temporary error`))
				return
			}
			var req ilinkSendMessageReq
			_ = json.NewDecoder(r.Body).Decode(&req)
			var text string
			if len(req.Msg.ItemList) > 0 && req.Msg.ItemList[0].TextItem != nil {
				text = req.Msg.ItemList[0].TextItem.Text
			}
			h.mu.Lock()
			h.wxSent = append(h.wxSent, text)
			h.mu.Unlock()
			_, _ = w.Write([]byte(`{"ret":0}`))
		default:
			_, _ = w.Write([]byte(`{"ret":0}`))
		}
	}))
	t.Cleanup(wxSrv.Close)

	tgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		method := strings.TrimPrefix(r.URL.Path, "/bot"+tgToken+"/")
		switch method {
		case "sendMessage":
			raw, _ := io.ReadAll(r.Body)
			var body struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(raw, &body)
			h.mu.Lock()
			h.tgSent = append(h.tgSent, body.Text)
			h.mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":42}}`))
		default:
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		}
	}))
	t.Cleanup(tgSrv.Close)

	wx := newWeChatAdapter(sp, mgr)
	wx.baseURLOverride = wxSrv.URL
	wx.chunkSpacing = 0
	wx.retryBase = time.Millisecond
	wx.sleepFn = func(ctx context.Context, d time.Duration) error { return ctx.Err() }
	sp.wechat = wx
	mgr.Register(wx)
	h.wx = wx

	tg := newTelegramAdapter(sp, mgr)
	tg.apiBaseURL = tgSrv.URL
	tg.chunkSpacing = 0
	tg.retryBase = time.Millisecond
	tg.sleepFn = func(ctx context.Context, d time.Duration) error { return ctx.Err() }
	sp.telegram = tg
	mgr.Register(tg)
	h.tg = tg

	enabled := true
	if _, err := mgr.Save(wechatKind, SaveRequest{
		Enabled: &enabled,
		Config:  json.RawMessage(`{"ilink_bot_id":"` + wxBotID + `","ilink_user_id":"` + wxUserID + `","bidirectional":true}`),
		Secrets: map[string]string{"bot_token": wxBotToken, "context_token": wxCtxTok},
	}); err != nil {
		t.Fatalf("save wechat: %v", err)
	}
	wx.saveCursor(WeChatCursor{ContextUpdatedAt: time.Now().UTC().Format(time.RFC3339)})

	if _, err := mgr.Save(telegramKind, SaveRequest{
		Enabled: &enabled,
		Config:  json.RawMessage(`{"chat_id":"` + tgChatID + `","bidirectional":true}`),
		Secrets: map[string]string{"bot_token": tgToken},
	}); err != nil {
		t.Fatalf("save telegram: %v", err)
	}

	// Simulate both channels having active recent inbound timestamps so any stale
	// lastInboundAt leak between channels is exposed immediately.
	now := time.Now()
	wx.recordInboundTime(now)
	tg.recordInboundTime(now)

	return h
}

func (h *dualChannelTestHarness) resetSent() {
	h.mu.Lock()
	h.wxSent = nil
	h.tgSent = nil
	h.mu.Unlock()
}

func (h *dualChannelTestHarness) counts() (wxCount, tgCount int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.wxSent), len(h.tgSent)
}

func (h *dualChannelTestHarness) snapshotSent() (wxMsgs, tgMsgs []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.wxSent...), append([]string(nil), h.tgSent...)
}

func (h *dualChannelTestHarness) waitForCounts(t *testing.T, wantWX, wantTG int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		wxN, tgN := h.counts()
		if wxN >= wantWX && tgN >= wantTG {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Allow any stray concurrent goroutine to settle before flushing outbox.
	time.Sleep(40 * time.Millisecond)
}

func (h *dualChannelTestHarness) flushOutboxNow() {
	h.sp.mu.Lock()
	h.sp.notifyAt = time.Time{}
	h.sp.mu.Unlock()
	h.sp.sendNotifications()
}

func (h *dualChannelTestHarness) emitIMMessage(t *testing.T, kind, dedupKey, text string) (entryID, triggerID string) {
	t.Helper()
	sink := &managerSink{mgr: h.mgr, kind: kind}
	var gotEntry string
	if err := sink.EmitHuman(context.Background(), HumanEvent{
		Source:   kind,
		DedupKey: dedupKey,
		Thread:   mainThread,
		From:     kind,
		Text:     text,
		ChatID:   "chat-" + kind,
		ChatType: "p2p",
		OnEntry: func(id string) {
			gotEntry = id
		},
	}); err != nil {
		t.Fatalf("EmitHuman(%s): %v", kind, err)
	}
	if kind == wechatKind {
		h.wx.recordInboundTime(time.Now())
	} else if kind == telegramKind {
		h.tg.recordInboundTime(time.Now())
	}
	h.sp.mu.Lock()
	for i := len(h.sp.st.Triggers) - 1; i >= 0; i-- {
		tr := h.sp.st.Triggers[i]
		if tr != nil && tr.Source == "chat" && chatTriggerEntryID(tr) == gotEntry {
			triggerID = tr.ID
			break
		}
	}
	h.sp.mu.Unlock()
	if gotEntry == "" || triggerID == "" {
		t.Fatalf("missing entry/trigger for %s inbound: entry=%q trig=%q", kind, gotEntry, triggerID)
	}
	return gotEntry, triggerID
}

func TestChannelAffinityWeChatInboundNeverLeaksToTelegram(t *testing.T) {
	h := newDualChannelTestHarness(t)

	// 1. Explicit --re to WeChat entry -> WeChat ONLY, Telegram 0 calls (even after outbox flush).
	wxEntry1, wxTrig1 := h.emitIMMessage(t, wechatKind, "wx-1", "微信问题一")
	if rep, _ := h.sp.Reply(mainThread, "微信显式回复一", wxEntry1, nil); rep == nil {
		t.Fatal("Reply returned nil")
	}
	h.waitForCounts(t, 1, 0)
	h.flushOutboxNow()
	wxMsgs, tgMsgs := h.snapshotSent()
	if len(wxMsgs) != 1 || !strings.Contains(wxMsgs[0], "微信显式回复一") || len(tgMsgs) != 0 {
		t.Fatalf("explicit --re wechat leaked: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}

	// 2. Active same-turn unquoted reply (no --re) -> WeChat ONLY, Telegram 0 calls.
	h.resetSent()
	h.sp.mu.Lock()
	h.sp.routerTurnTriggers = []string{wxTrig1}
	h.sp.mu.Unlock()
	if rep, _ := h.sp.Reply(mainThread, "微信同轮无引用回复", "", nil); rep == nil {
		t.Fatal("Reply returned nil")
	}
	h.waitForCounts(t, 1, 0)
	h.flushOutboxNow()
	wxMsgs, tgMsgs = h.snapshotSent()
	if len(wxMsgs) != 1 || !strings.Contains(wxMsgs[0], "微信同轮无引用回复") || len(tgMsgs) != 0 {
		t.Fatalf("same-turn unquoted wechat leaked: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}

	// 3. Recent inbound fallback (empty routerTurnTriggers, no --re) -> WeChat ONLY, Telegram 0 calls.
	h.resetSent()
	h.sp.mu.Lock()
	h.sp.routerTurnTriggers = nil
	h.sp.mu.Unlock()
	if rep, _ := h.sp.Reply(mainThread, "微信最近入站无引用回复", "", nil); rep == nil {
		t.Fatal("Reply returned nil")
	}
	h.waitForCounts(t, 1, 0)
	h.flushOutboxNow()
	wxMsgs, tgMsgs = h.snapshotSent()
	if len(wxMsgs) != 1 || !strings.Contains(wxMsgs[0], "微信最近入站无引用回复") || len(tgMsgs) != 0 {
		t.Fatalf("recent-inbound wechat leaked: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}

	// 4. Instant send failure -> retry via outbox still goes ONLY to WeChat, Telegram 0 calls.
	h.resetSent()
	h.wxFailSend.Store(true)
	if rep, _ := h.sp.Reply(mainThread, "微信失败重试不串台", wxEntry1, nil); rep == nil {
		t.Fatal("Reply returned nil")
	}
	time.Sleep(100 * time.Millisecond)
	h.wxFailSend.Store(false)
	h.flushOutboxNow()
	wxMsgs, tgMsgs = h.snapshotSent()
	if len(wxMsgs) != 1 || !strings.Contains(wxMsgs[0], "微信失败重试不串台") || len(tgMsgs) != 0 {
		t.Fatalf("wechat fallback retry leaked: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}
}

func TestChannelAffinityTelegramInboundNeverLeaksToWeChat(t *testing.T) {
	h := newDualChannelTestHarness(t)

	// 1. Explicit --re to Telegram entry -> Telegram ONLY, WeChat 0 calls (even after outbox flush).
	tgEntry1, tgTrig1 := h.emitIMMessage(t, telegramKind, "tg-1", "电报问题一")
	if rep, _ := h.sp.Reply(mainThread, "电报显式回复一", tgEntry1, nil); rep == nil {
		t.Fatal("Reply returned nil")
	}
	h.waitForCounts(t, 0, 1)
	h.flushOutboxNow()
	wxMsgs, tgMsgs := h.snapshotSent()
	if len(tgMsgs) != 1 || !strings.Contains(tgMsgs[0], "电报显式回复一") || len(wxMsgs) != 0 {
		t.Fatalf("explicit --re telegram leaked: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}

	// 2. Explicit --re to Telegram trigger ID -> Telegram ONLY, WeChat 0 calls.
	h.resetSent()
	if rep, _ := h.sp.Reply(mainThread, "电报触发器回复", "#"+tgTrig1, nil); rep == nil {
		t.Fatal("Reply returned nil")
	}
	h.waitForCounts(t, 0, 1)
	h.flushOutboxNow()
	wxMsgs, tgMsgs = h.snapshotSent()
	if len(tgMsgs) != 1 || !strings.Contains(tgMsgs[0], "电报触发器回复") || len(wxMsgs) != 0 {
		t.Fatalf("trigger --re telegram leaked: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}

	// 3. Active same-turn unquoted reply -> Telegram ONLY, WeChat 0 calls.
	h.resetSent()
	h.sp.mu.Lock()
	h.sp.routerTurnTriggers = []string{tgTrig1}
	h.sp.mu.Unlock()
	if rep, _ := h.sp.Reply(mainThread, "电报同轮无引用回复", "", nil); rep == nil {
		t.Fatal("Reply returned nil")
	}
	h.waitForCounts(t, 0, 1)
	h.flushOutboxNow()
	wxMsgs, tgMsgs = h.snapshotSent()
	if len(tgMsgs) != 1 || !strings.Contains(tgMsgs[0], "电报同轮无引用回复") || len(wxMsgs) != 0 {
		t.Fatalf("same-turn unquoted telegram leaked: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}

	// 4. Recent inbound fallback (empty routerTurnTriggers, no --re) -> Telegram ONLY, WeChat 0 calls.
	h.resetSent()
	h.sp.mu.Lock()
	h.sp.routerTurnTriggers = nil
	h.sp.mu.Unlock()
	if rep, _ := h.sp.Reply(mainThread, "电报最近入站无引用回复", "", nil); rep == nil {
		t.Fatal("Reply returned nil")
	}
	h.waitForCounts(t, 0, 1)
	h.flushOutboxNow()
	wxMsgs, tgMsgs = h.snapshotSent()
	if len(tgMsgs) != 1 || !strings.Contains(tgMsgs[0], "电报最近入站无引用回复") || len(wxMsgs) != 0 {
		t.Fatalf("recent-inbound telegram leaked: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}
}

func TestChannelAffinityAsyncWorkerReportsFollowOriginChannel(t *testing.T) {
	h := newDualChannelTestHarness(t)

	// 1. WeChat initiates wx-job; later user chats on Telegram (fresher lastInbound!).
	// When wx-job completes, replies via --re #t_worker, --worker, single-worker turn,
	// and direct worker blocked/error events must ALL route strictly to WeChat (Telegram 0 calls).
	wxEntry, _ := h.emitIMMessage(t, wechatKind, "wx-origin-job", "帮我从微信跑个异步任务")
	now := time.Now()
	h.sp.mu.Lock()
	h.sp.st.Workers["wx-job"] = &Worker{
		ID:          "wk-wx-1",
		Name:        "wx-job",
		Thread:      mainThread,
		OriginEntry: wxEntry,
		Status:      workerStatusWorking,
		CreatedAt:   now,
	}
	h.sp.mu.Unlock()

	// Interleave a fresher Telegram message while wx-job is running.
	tgEntry, _ := h.emitIMMessage(t, telegramKind, "tg-interleave", "电报同时发了另一条消息")
	h.sp.mu.Lock()
	h.sp.st.Workers["tg-job"] = &Worker{
		ID:          "wk-tg-1",
		Name:        "tg-job",
		Thread:      mainThread,
		OriginEntry: tgEntry,
		Status:      workerStatusWorking,
		CreatedAt:   time.Now(),
	}
	// Simulate wx-job reporting done.
	wxWorkerTrig := h.sp.ingestLocked("worker", mainThread, "wx-job", "wx-job done", "", routerName, "wx-job", map[string]string{triggerMetaWorkerID: "wk-wx-1"})
	h.sp.mu.Unlock()

	// 1a. Explicit --re #<worker_trigger> -> WeChat ONLY.
	h.resetSent()
	if rep, _ := h.sp.Reply(mainThread, "wx-job 完工汇报（--re）", "#"+wxWorkerTrig.ID, nil); rep == nil {
		t.Fatal("Reply returned nil")
	}
	h.waitForCounts(t, 1, 0)
	h.flushOutboxNow()
	wxMsgs, tgMsgs := h.snapshotSent()
	if len(wxMsgs) != 1 || !strings.Contains(wxMsgs[0], "wx-job 完工汇报（--re）") || len(tgMsgs) != 0 {
		t.Fatalf("wx-job --re leaked: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}

	// 1b. Explicit --worker wx-job -> WeChat ONLY.
	h.resetSent()
	if rep, _ := h.sp.ReplyWithTopicWorker(mainThread, "wx-job 完工汇报（--worker）", "", "wx-job", nil, false, nil, SourceMeta{}, false, ""); rep == nil {
		t.Fatal("ReplyWithTopicWorker returned nil")
	}
	h.waitForCounts(t, 1, 0)
	h.flushOutboxNow()
	wxMsgs, tgMsgs = h.snapshotSent()
	if len(wxMsgs) != 1 || !strings.Contains(wxMsgs[0], "wx-job 完工汇报（--worker）") || len(tgMsgs) != 0 {
		t.Fatalf("wx-job --worker leaked: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}

	// 1c. Unquoted reply during single-worker active turn -> WeChat ONLY.
	h.resetSent()
	h.sp.mu.Lock()
	h.sp.routerTurnTriggers = []string{wxWorkerTrig.ID}
	h.sp.mu.Unlock()
	if rep, _ := h.sp.Reply(mainThread, "wx-job 完工汇报（单 worker 回合）", "", nil); rep == nil {
		t.Fatal("Reply returned nil")
	}
	h.waitForCounts(t, 1, 0)
	h.flushOutboxNow()
	wxMsgs, tgMsgs = h.snapshotSent()
	if len(wxMsgs) != 1 || !strings.Contains(wxMsgs[0], "wx-job 完工汇报（单 worker 回合）") || len(tgMsgs) != 0 {
		t.Fatalf("wx-job single-worker turn leaked: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}

	// 1d. Direct worker error/blocked event -> outbox delivers ONLY to WeChat.
	h.resetSent()
	h.sp.mu.Lock()
	h.sp.routerTurnTriggers = nil
	h.sp.addEntryLocked("event", mainThread, "wx-job 等你确认", "wx-job", "blocked")
	h.sp.mu.Unlock()
	h.flushOutboxNow()
	wxMsgs, tgMsgs = h.snapshotSent()
	if len(wxMsgs) != 1 || !strings.Contains(wxMsgs[0], "wx-job 等你确认") || len(tgMsgs) != 0 {
		t.Fatalf("wx-job blocked event leaked: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}

	// 2. Telegram-originated tg-job completes even after a newer WeChat message -> Telegram ONLY.
	_, _ = h.emitIMMessage(t, wechatKind, "wx-newer-than-tg-job", "微信发了更新的消息")
	h.sp.mu.Lock()
	tgWorkerTrig := h.sp.ingestLocked("worker", mainThread, "tg-job", "tg-job done", "", routerName, "tg-job", map[string]string{triggerMetaWorkerID: "wk-tg-1"})
	h.sp.routerTurnTriggers = []string{tgWorkerTrig.ID}
	h.sp.mu.Unlock()

	h.resetSent()
	if rep, _ := h.sp.Reply(mainThread, "tg-job 完工汇报", "", nil); rep == nil {
		t.Fatal("Reply returned nil")
	}
	h.waitForCounts(t, 0, 1)
	h.flushOutboxNow()
	wxMsgs, tgMsgs = h.snapshotSent()
	if len(tgMsgs) != 1 || !strings.Contains(tgMsgs[0], "tg-job 完工汇报") || len(wxMsgs) != 0 {
		t.Fatalf("tg-job single-worker turn leaked: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}

	// 3. Worker originated from a Telegram silent option pick on a proactive card -> Telegram ONLY.
	h.resetSent()
	h.sp.mu.Lock()
	h.sp.routerTurnTriggers = nil
	proactiveCard := h.sp.addEntryReplyLocked("collie", mainThread, "是否执行夜间清理？", routerName, "", nil, []string{"立即执行", "取消"}, false)
	h.sp.notifyBuf = nil
	h.sp.mu.Unlock()

	tgSink := &managerSink{mgr: h.mgr, kind: telegramKind}
	if err := tgSink.EmitHuman(context.Background(), HumanEvent{
		Source:    telegramKind,
		DedupKey:  "tg-pick-proactive-1",
		Thread:    mainThread,
		From:      telegramKind,
		Text:      "立即执行",
		ReEntryID: proactiveCard.ID,
		Pick:      true,
		ChatID:    "987654321",
		ChatType:  "p2p",
	}); err != nil {
		t.Fatalf("EmitHuman silent pick: %v", err)
	}
	h.sp.mu.Lock()
	h.sp.st.Workers["tg-pick-job"] = &Worker{
		ID:          "wk-tg-pick-1",
		Name:        "tg-pick-job",
		Thread:      mainThread,
		OriginEntry: proactiveCard.ID,
		Status:      workerStatusWorking,
		CreatedAt:   time.Now(),
	}
	pickWorkerTrig := h.sp.ingestLocked("worker", mainThread, "tg-pick-job", "cleanup done", "", routerName, "tg-pick-job", map[string]string{triggerMetaWorkerID: "wk-tg-pick-1"})
	h.sp.mu.Unlock()

	if rep, _ := h.sp.Reply(mainThread, "夜间清理已完成", "#"+pickWorkerTrig.ID, nil); rep == nil {
		t.Fatal("Reply returned nil")
	}
	h.waitForCounts(t, 0, 1)
	h.flushOutboxNow()
	wxMsgs, tgMsgs = h.snapshotSent()
	if len(tgMsgs) != 1 || !strings.Contains(tgMsgs[0], "夜间清理已完成") || len(wxMsgs) != 0 {
		t.Fatalf("telegram silent-pick worker report leaked: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}
}

func TestChannelAffinityWebUITimerAndProactiveStillFanOutToAllEnabledChannels(t *testing.T) {
	h := newDualChannelTestHarness(t)

	// Seed recent IM activity on WeChat first to prove Web UI / timer / proactive
	// notifications are NOT hijacked by stale IM lastInboundAt.
	_, _ = h.emitIMMessage(t, wechatKind, "wx-before-web", "先在微信打个招呼")
	h.resetSent()

	// 1. Web UI user message + Collie reply:
	//    - While Web UI is actively viewed (<75s, AlwaysNotify=false), neither IM channel hijacks it.
	//    - When AlwaysNotify=true (or away), BOTH WeChat and Telegram receive it via outbox fan-out.
	h.sp.Seen("https://collie.example.com")
	h.sp.mu.Lock()
	h.sp.st.Settings.AlwaysNotify = false
	webEntry := h.sp.addEntryLocked("user", mainThread, "网页端发起的问题", "", "")
	webTrig := h.sp.ingestLocked("chat", mainThread, "you", "网页端发起的问题", "", routerName, webEntry.ID)
	webTrig.Entry = webEntry.ID
	h.sp.routerTurnTriggers = []string{webTrig.ID}
	h.sp.mu.Unlock()

	if rep, _ := h.sp.Reply(mainThread, "网页端回复（活跃静默）", webEntry.ID, nil); rep == nil {
		t.Fatal("Reply returned nil")
	}
	time.Sleep(60 * time.Millisecond)
	h.flushOutboxNow()
	if wxN, tgN := h.counts(); wxN != 0 || tgN != 0 {
		t.Fatalf("active Web UI reply should respect Web-active silence without IM hijack: wx=%d tg=%d", wxN, tgN)
	}

	// Now enable AlwaysNotify (equivalent to away from Web UI) -> Web UI reply fans out to BOTH channels.
	h.sp.mu.Lock()
	h.sp.st.Settings.AlwaysNotify = true
	h.sp.routerTurnTriggers = []string{webTrig.ID}
	h.sp.mu.Unlock()
	if rep, _ := h.sp.Reply(mainThread, "网页端回复（双渠道广播）", "", nil); rep == nil {
		t.Fatal("Reply returned nil")
	}
	h.flushOutboxNow()
	wxMsgs, tgMsgs := h.snapshotSent()
	if len(wxMsgs) != 1 || len(tgMsgs) != 1 || !strings.Contains(wxMsgs[0], "网页端回复（双渠道广播）") || !strings.Contains(tgMsgs[0], "网页端回复（双渠道广播）") {
		t.Fatalf("expected Web UI reply to fan out to both WeChat and Telegram: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}

	// 2. Timer trigger reply (both explicit --re #t_timer and active timer turn) -> fans out to BOTH channels.
	h.resetSent()
	h.sp.mu.Lock()
	timerTrig := h.sp.ingestLocked("timer", mainThread, "timer", "每日晨间巡检", "", routerName, "tm-1")
	h.sp.routerTurnTriggers = []string{timerTrig.ID}
	h.sp.mu.Unlock()

	if rep, _ := h.sp.Reply(mainThread, "定时巡检报告：全部健康", "#"+timerTrig.ID, nil); rep == nil {
		t.Fatal("Reply returned nil")
	}
	h.flushOutboxNow()
	wxMsgs, tgMsgs = h.snapshotSent()
	if len(wxMsgs) != 1 || len(tgMsgs) != 1 || !strings.Contains(wxMsgs[0], "定时巡检报告：全部健康") || !strings.Contains(tgMsgs[0], "定时巡检报告：全部健康") {
		t.Fatalf("expected timer reply to fan out to both channels: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}

	// 3. Proactive notification without IM origin (queueNotifyLocked / notifyEventImmediate) -> fans out to BOTH channels.
	h.resetSent()
	h.sp.mu.Lock()
	h.sp.routerTurnTriggers = nil
	h.sp.queueNotifyLocked("event", "系统主动提醒：磁盘使用率 85%", "info", nil, false)
	h.sp.notifyBuf[len(h.sp.notifyBuf)-1].entryID = "e-proactive-1"
	h.sp.mu.Unlock()
	h.flushOutboxNow()
	wxMsgs, tgMsgs = h.snapshotSent()
	if len(wxMsgs) != 1 || len(tgMsgs) != 1 || !strings.Contains(wxMsgs[0], "磁盘使用率 85%") || !strings.Contains(tgMsgs[0], "磁盘使用率 85%") {
		t.Fatalf("expected proactive notice to fan out to both channels: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}

	// 4. Immediate proactive system event (notifyEventImmediate) -> fans out immediately to BOTH channels.
	h.resetSent()
	h.sp.notifyEventImmediate(mainThread, "收到新的好狗友申请", "peer:pal1", "info", "")
	h.waitForCounts(t, 1, 1)
	h.flushOutboxNow()
	wxMsgs, tgMsgs = h.snapshotSent()
	if len(wxMsgs) != 1 || len(tgMsgs) != 1 || !strings.Contains(wxMsgs[0], "好狗友申请") || !strings.Contains(tgMsgs[0], "好狗友申请") {
		t.Fatalf("expected notifyEventImmediate to fan out to both channels without duplicates: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}
}

func TestSyncHubMessagesToggleFilteringAndInboundBypass(t *testing.T) {
	h := newDualChannelTestHarness(t)

	// Verify defaults & SanitizeConfig exposure (backward-compatible default true).
	wxView, ok := h.mgr.View(wechatKind)
	if !ok || wxView.Config["sync_hub_messages"] != true {
		t.Fatalf("expected wechat default sync_hub_messages=true in view, got %+v", wxView.Config)
	}
	tgView, ok := h.mgr.View(telegramKind)
	if !ok || tgView.Config["sync_hub_messages"] != true {
		t.Fatalf("expected telegram default sync_hub_messages=true in view, got %+v", tgView.Config)
	}

	setSyncHub := func(wxSync, tgSync bool) {
		t.Helper()
		enabled := true
		wxRaw, _ := json.Marshal(map[string]any{
			"bidirectional":     true,
			"sync_hub_messages": wxSync,
			"ack_on_activate":   true,
		})
		if _, err := h.mgr.Save(wechatKind, SaveRequest{Enabled: &enabled, Config: wxRaw}); err != nil {
			t.Fatalf("save wechat sync_hub_messages=%v: %v", wxSync, err)
		}
		tgRaw, _ := json.Marshal(map[string]any{
			"chat_id":              "987654321",
			"bidirectional":        true,
			"sync_hub_messages":    tgSync,
			"disable_link_preview": true,
		})
		if _, err := h.mgr.Save(telegramKind, SaveRequest{Enabled: &enabled, Config: tgRaw}); err != nil {
			t.Fatalf("save telegram sync_hub_messages=%v: %v", tgSync, err)
		}
	}

	// 1. WeChat sync_hub_messages=false, Telegram sync_hub_messages=true:
	//    - Partial WeChat save omitting sync_hub_messages preserves false.
	setSyncHub(false, true)
	if _, err := h.mgr.Save(wechatKind, SaveRequest{Config: json.RawMessage(`{"ack_on_activate":false}`)}); err != nil {
		t.Fatalf("partial save wechat: %v", err)
	}
	if h.wx.SyncHubMessages() {
		t.Fatal("partial WeChat save must preserve sync_hub_messages=false")
	}

	//    - Hub messages (Web UI, timer, proactive notice, immediate event) go ONLY to Telegram (WeChat 0).
	h.resetSent()
	h.sp.mu.Lock()
	webEntry := h.sp.addEntryLocked("user", mainThread, "网页端消息A", "", "")
	webTrig := h.sp.ingestLocked("chat", mainThread, "you", "网页端消息A", "", routerName, webEntry.ID)
	webTrig.Entry = webEntry.ID
	h.sp.routerTurnTriggers = []string{webTrig.ID}
	h.sp.mu.Unlock()
	if rep, _ := h.sp.Reply(mainThread, "网页回复仅发开启同步的电报", webEntry.ID, nil); rep == nil {
		t.Fatal("Reply nil")
	}
	h.flushOutboxNow()

	h.sp.mu.Lock()
	timerTrig := h.sp.ingestLocked("timer", mainThread, "timer", "定时检查", "", routerName, "tm-sync-1")
	h.sp.routerTurnTriggers = []string{timerTrig.ID}
	h.sp.mu.Unlock()
	if rep, _ := h.sp.Reply(mainThread, "定时汇报仅发开启同步的电报", "#"+timerTrig.ID, nil); rep == nil {
		t.Fatal("Reply nil")
	}
	h.flushOutboxNow()

	h.sp.mu.Lock()
	h.sp.routerTurnTriggers = nil
	h.sp.queueNotifyLocked("event", "系统主动提醒A", "info", nil, false)
	h.sp.notifyBuf[len(h.sp.notifyBuf)-1].entryID = "e-sync-proactive-1"
	h.sp.mu.Unlock()
	h.flushOutboxNow()

	h.sp.notifyEventImmediate(mainThread, "主程序紧急通知A", "peer:pal-sync-1", "info", "")
	h.waitForCounts(t, 0, 4)
	h.flushOutboxNow()

	wxMsgs, tgMsgs := h.snapshotSent()
	if len(wxMsgs) != 0 || len(tgMsgs) != 4 {
		t.Fatalf("wx(sync=false)+tg(sync=true) hub filtering mismatch: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}

	//    - WeChat inbound message & WeChat-originated worker report STILL reply normally to WeChat!
	h.resetSent()
	wxEntry, wxTrig := h.emitIMMessage(t, wechatKind, "wx-when-hub-sync-off", "微信关了主程序同步后我还能正常对话吗")
	h.sp.mu.Lock()
	h.sp.routerTurnTriggers = []string{wxTrig}
	h.sp.mu.Unlock()
	if rep, _ := h.sp.Reply(mainThread, "当然可以，微信入站不受影响", "", nil); rep == nil {
		t.Fatal("Reply nil")
	}
	h.waitForCounts(t, 1, 0)
	h.flushOutboxNow()
	wxMsgs, tgMsgs = h.snapshotSent()
	if len(wxMsgs) != 1 || !strings.Contains(wxMsgs[0], "微信入站不受影响") || len(tgMsgs) != 0 {
		t.Fatalf("wechat inbound must still reply when wx sync_hub_messages=false: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}

	//    - WeChat-originated async worker report & failed-instant outbox retry STILL deliver to WeChat!
	h.resetSent()
	h.sp.mu.Lock()
	h.sp.st.Workers["wx-sync-off-job"] = &Worker{
		ID:          "wk-wx-sync-off",
		Name:        "wx-sync-off-job",
		Thread:      mainThread,
		OriginEntry: wxEntry,
		Status:      workerStatusWorking,
		CreatedAt:   time.Now(),
	}
	wxWTrig := h.sp.ingestLocked("worker", mainThread, "wx-sync-off-job", "done", "", routerName, "wx-sync-off-job", map[string]string{triggerMetaWorkerID: "wk-wx-sync-off"})
	h.sp.routerTurnTriggers = []string{wxWTrig.ID}
	h.sp.mu.Unlock()
	h.wxFailSend.Store(true)
	if rep, _ := h.sp.Reply(mainThread, "微信派生任务完工且经由补发通道送达", "#"+wxWTrig.ID, nil); rep == nil {
		t.Fatal("Reply nil")
	}
	time.Sleep(80 * time.Millisecond)
	h.wxFailSend.Store(false)
	h.flushOutboxNow()
	wxMsgs, tgMsgs = h.snapshotSent()
	if len(wxMsgs) != 1 || !strings.Contains(wxMsgs[0], "微信派生任务完工") || len(tgMsgs) != 0 {
		t.Fatalf("wechat worker retry must still deliver when wx sync_hub_messages=false: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}

	// 2. WeChat sync_hub_messages=true, Telegram sync_hub_messages=false:
	//    - Hub messages go ONLY to WeChat (Telegram 0).
	//    - Telegram inbound & Telegram-originated worker STILL reply normally to Telegram (WeChat 0).
	setSyncHub(true, false)
	h.resetSent()
	h.sp.mu.Lock()
	h.sp.routerTurnTriggers = []string{timerTrig.ID}
	h.sp.mu.Unlock()
	if rep, _ := h.sp.Reply(mainThread, "定时汇报仅发开启同步的微信", "#"+timerTrig.ID, nil); rep == nil {
		t.Fatal("Reply nil")
	}
	h.flushOutboxNow()
	h.sp.notifyEventImmediate(mainThread, "主程序紧急通知B", "peer:pal-sync-2", "info", "")
	h.waitForCounts(t, 2, 0)
	h.flushOutboxNow()
	wxMsgs, tgMsgs = h.snapshotSent()
	if len(wxMsgs) != 2 || len(tgMsgs) != 0 {
		t.Fatalf("wx(sync=true)+tg(sync=false) hub filtering mismatch: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}

	h.resetSent()
	tgEntry, tgTrig := h.emitIMMessage(t, telegramKind, "tg-when-hub-sync-off", "电报关了主程序同步后还能正常对话吗")
	h.sp.mu.Lock()
	h.sp.routerTurnTriggers = []string{tgTrig}
	h.sp.mu.Unlock()
	if rep, _ := h.sp.Reply(mainThread, "电报入站正常回复", "", nil); rep == nil {
		t.Fatal("Reply nil")
	}
	h.waitForCounts(t, 0, 1)
	h.flushOutboxNow()
	wxMsgs, tgMsgs = h.snapshotSent()
	if len(tgMsgs) != 1 || !strings.Contains(tgMsgs[0], "电报入站正常回复") || len(wxMsgs) != 0 {
		t.Fatalf("telegram inbound must still reply when tg sync_hub_messages=false: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}

	h.resetSent()
	h.sp.mu.Lock()
	h.sp.st.Workers["tg-sync-off-job"] = &Worker{
		ID:          "wk-tg-sync-off",
		Name:        "tg-sync-off-job",
		Thread:      mainThread,
		OriginEntry: tgEntry,
		Status:      workerStatusWorking,
		CreatedAt:   time.Now(),
	}
	tgWTrig := h.sp.ingestLocked("worker", mainThread, "tg-sync-off-job", "done", "", routerName, "tg-sync-off-job", map[string]string{triggerMetaWorkerID: "wk-tg-sync-off"})
	h.sp.routerTurnTriggers = []string{tgWTrig.ID}
	h.sp.mu.Unlock()
	if rep, _ := h.sp.Reply(mainThread, "电报派生任务完工正常回复", "#"+tgWTrig.ID, nil); rep == nil {
		t.Fatal("Reply nil")
	}
	h.waitForCounts(t, 0, 1)
	h.flushOutboxNow()
	wxMsgs, tgMsgs = h.snapshotSent()
	if len(tgMsgs) != 1 || !strings.Contains(tgMsgs[0], "电报派生任务完工正常回复") || len(wxMsgs) != 0 {
		t.Fatalf("telegram worker report must still reply when tg sync_hub_messages=false: wx=%+v tg=%+v", wxMsgs, tgMsgs)
	}

	// 3. Both sync_hub_messages=false:
	//    - Hub proactive / Web / timer -> 0 sends on both channels.
	//    - Direct IM chats still work on their own channel only.
	setSyncHub(false, false)
	h.resetSent()
	h.sp.mu.Lock()
	h.sp.routerTurnTriggers = []string{webTrig.ID}
	h.sp.mu.Unlock()
	if rep, _ := h.sp.Reply(mainThread, "双关时网页回复不推IM", webEntry.ID, nil); rep == nil {
		t.Fatal("Reply nil")
	}
	h.sp.mu.Lock()
	h.sp.routerTurnTriggers = nil
	h.sp.queueNotifyLocked("event", "双关时主动提醒不推IM", "info", nil, false)
	h.sp.notifyBuf[len(h.sp.notifyBuf)-1].entryID = "e-both-off-1"
	h.sp.mu.Unlock()
	h.sp.notifyEventImmediate(mainThread, "双关时紧急提醒不推IM", "peer:pal-sync-3", "info", "")
	time.Sleep(60 * time.Millisecond)
	h.flushOutboxNow()
	if wxN, tgN := h.counts(); wxN != 0 || tgN != 0 {
		t.Fatalf("expected 0 sends when both sync_hub_messages=false, got wx=%d tg=%d", wxN, tgN)
	}
}
