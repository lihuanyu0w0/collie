package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPlanACrossTopicReadDoesNotSwallowOtherTopics(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	now := time.Now()
	sp := &Super{
		db:   db,
		dir:  dir,
		st:   defaultState(dir),
		subs: map[chan struct{}]bool{},
	}
	sp.st.LastReadEntryID = "e2"
	sp.st.Seq = 6
	sp.st.Entries = []*Entry{
		{ID: "e1", Role: "user", Thread: mainThread, Text: "早安", Topic: "开场", At: now.Add(-30 * time.Minute)},
		{ID: "e2", Role: "collie", Thread: mainThread, Text: "早安，随时安排。", Topic: "开场", Re: &Quote{Entry: "e1", Who: "你", Text: "早安"}, At: now.Add(-29 * time.Minute)},
		// Topic A: finished unread conclusion (e4 > e2)
		{ID: "e3", Role: "user", Thread: mainThread, Text: "帮我查一下打包体积", Topic: "打包体积排查", At: now.Add(-20 * time.Minute)},
		{ID: "e4", Role: "collie", Thread: mainThread, Text: "查完了，首屏控制在 838 KiB。", Topic: "打包体积排查", Re: &Quote{Entry: "e3", Who: "你", Text: "帮我查一下打包体积"}, At: now.Add(-15 * time.Minute)},
		// Topic B: concurrent chat with a decision card (e6 > e2)
		{ID: "e5", Role: "user", Thread: mainThread, Text: "整理发布说明", Topic: "发布说明", At: now.Add(-10 * time.Minute)},
		{ID: "e6", Role: "collie", Thread: mainThread, Text: "按精简版还是完整版？", Topic: "发布说明", Options: []string{"精简版", "完整版"}, Re: &Quote{Entry: "e5", Who: "你", Text: "整理发布说明"}, At: now.Add(-8 * time.Minute)},
	}
	sp.dirty = true
	sp.flush()

	srv := &Server{sup: sp}
	topicUnread := func(wantTitle string) bool {
		t.Helper()
		view := srv.superStateWithLive(nil)
		for _, tp := range view.Topics {
			if tp.Topic == wantTitle {
				return tp.Unread
			}
		}
		t.Fatalf("topic %q not found in superStateWithLive().Topics: %+v", wantTitle, view.Topics)
		return false
	}

	// Initially both Topic A and Topic B are unread relative to baseline e2.
	if !topicUnread("打包体积排查") || !topicUnread("发布说明") {
		t.Fatalf("initial unread mismatch: A=%v B=%v, want both true", topicUnread("打包体积排查"), topicUnread("发布说明"))
	}

	// 1) Chatting in Topic B + advancing timeline-only divider to e7 must NOT swallow Topic A unread.
	sp.mu.Lock()
	e7 := sp.addEntryLocked("user", mainThread, "先用精简版吧", "", "")
	e7.Topic = "发布说明"
	e7.Re = &Quote{Entry: "e6", Who: "Collie", Text: "按精简版还是完整版？"}
	sp.advanceTopicReadForEntryLocked(e7, e7.ID, false)
	sp.mu.Unlock()
	sp.flush()

	reqTL := httptest.NewRequest(http.MethodPost, "/api/chat/read", bytes.NewBufferString(fmt.Sprintf(`{"entry_id":%q,"timeline_only":true}`, e7.ID)))
	recTL := httptest.NewRecorder()
	srv.superMarkRead(recTL, reqTL)
	if recTL.Code != http.StatusOK {
		t.Fatalf("timeline_only POST /api/chat/read status=%d body=%s", recTL.Code, recTL.Body.String())
	}
	if sp.LastReadEntryID() != e7.ID {
		t.Fatalf("LastReadEntryID = %q, want %q", sp.LastReadEntryID(), e7.ID)
	}
	if topicUnread("发布说明") {
		t.Fatal("Topic B should be read after replying in Topic B")
	}
	if !topicUnread("打包体积排查") {
		t.Fatal("Topic A unread was swallowed by chatting in Topic B + timeline_only divider advance!")
	}

	// 2) Feishu/channel reply in Topic B (MarkTopicReadForEntry with advanceGlobal=true) must still keep Topic A unread.
	sp.mu.Lock()
	e8 := sp.addEntryLocked("collie", mainThread, "好的，已按精简版整理。", "", "")
	e8.Topic = "发布说明"
	e8.Re = &Quote{Entry: e7.ID, Who: "你", Text: e7.Text}
	e9 := sp.addEntryLocked("user", mainThread, "飞书收到，谢谢", "", "")
	e9.Topic = "发布说明"
	e9.Re = &Quote{Entry: e8.ID, Who: "Collie", Text: e8.Text}
	sp.mu.Unlock()
	if _, err := sp.MarkTopicReadForEntry(e9.ID, true); err != nil {
		t.Fatalf("MarkTopicReadForEntry(%s): %v", e9.ID, err)
	}
	if sp.LastReadEntryID() != e9.ID {
		t.Fatalf("LastReadEntryID after Feishu Topic B reply = %q, want %q", sp.LastReadEntryID(), e9.ID)
	}
	if topicUnread("发布说明") {
		t.Fatal("Topic B should be read after Feishu reply")
	}
	if !topicUnread("打包体积排查") {
		t.Fatal("Topic A unread was swallowed by Feishu reply in Topic B!")
	}

	// 3) Scoped POST /api/chat/read for Topic A clears Topic A, changes ETag rev, and persists.
	revBefore := srv.computeSuperStateRev(false, "", [16]byte{}, true, "idle", now)
	reqA := httptest.NewRequest(http.MethodPost, "/api/chat/read", bytes.NewBufferString(`{"entry_id":"e4","topic_keys":["打包体积排查","e3"]}`))
	recA := httptest.NewRecorder()
	srv.superMarkRead(recA, reqA)
	if recA.Code != http.StatusOK {
		t.Fatalf("scoped POST /api/chat/read status=%d body=%s", recA.Code, recA.Body.String())
	}
	var respA struct {
		OK               bool              `json:"ok"`
		LastReadEntryID  string            `json:"last_read_entry_id"`
		TopicReadFloor   string            `json:"topic_read_floor"`
		TopicReadCursors map[string]string `json:"topic_read_cursors"`
		Changed          bool              `json:"changed"`
	}
	if err := json.Unmarshal(recA.Body.Bytes(), &respA); err != nil {
		t.Fatalf("decode respA: %v", err)
	}
	if !respA.OK || !respA.Changed || respA.TopicReadFloor != "e2" || respA.TopicReadCursors["打包体积排查"] != "e4" {
		t.Fatalf("unexpected scoped /api/chat/read response: %+v", respA)
	}
	if topicUnread("打包体积排查") {
		t.Fatal("Topic A must be read after scoped POST /api/chat/read")
	}
	revAfter := srv.computeSuperStateRev(false, "", [16]byte{}, true, "idle", now)
	if revAfter == revBefore {
		t.Fatalf("superStateRev did not change after scoped topic read: %+v", revAfter)
	}

	// 4) New reply in Topic A re-lights Topic A; legacy global POST /api/chat/read (no topic_keys) clears everything and prunes superseded cursors.
	sp.mu.Lock()
	e10 := sp.addEntryLocked("collie", mainThread, "补充：再降了 2 KiB。", "", "")
	e10.Topic = "打包体积排查"
	e10.Re = &Quote{Entry: "e4", Who: "Collie", Text: "查完了"}
	sp.mu.Unlock()
	if !topicUnread("打包体积排查") {
		t.Fatal("new Collie message e10 in Topic A must make Topic A unread again")
	}
	reqGlobal := httptest.NewRequest(http.MethodPost, "/api/chat/read", bytes.NewBufferString(fmt.Sprintf(`{"entry_id":%q}`, e10.ID)))
	recGlobal := httptest.NewRecorder()
	srv.superMarkRead(recGlobal, reqGlobal)
	if recGlobal.Code != http.StatusOK {
		t.Fatalf("legacy global POST /api/chat/read status=%d body=%s", recGlobal.Code, recGlobal.Body.String())
	}
	if topicUnread("打包体积排查") {
		t.Fatal("legacy global POST /api/chat/read must clear Topic A unread")
	}
	viewAfterGlobal := srv.superStateWithLive(nil)
	if viewAfterGlobal.TopicReadFloor != e10.ID || len(viewAfterGlobal.TopicReadCursors) != 0 {
		t.Fatalf("global mark-all must advance TopicReadFloor=%q and prune superseded cursors, got floor=%q cursors=%v", e10.ID, viewAfterGlobal.TopicReadFloor, viewAfterGlobal.TopicReadCursors)
	}
}

func TestPlanATopicReadCursorsPersistenceUpgradeAndPruning(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "herd.db")
	db, err := openDB(dbPath)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	sp := &Super{
		db:   db,
		dir:  dir,
		st:   defaultState(dir),
		subs: map[chan struct{}]bool{},
	}
	// Legacy DB state: last_read_entry_id set, no topic_read_floor / topic_read_cursors yet.
	sp.st.LastReadEntryID = "e5"
	sp.st.Entries = []*Entry{
		{ID: "e1", Role: "user", Thread: mainThread, Text: "10 天前旧消息", Topic: "过期老话题", At: now.Add(-10 * 24 * time.Hour)},
		{ID: "e2", Role: "collie", Thread: mainThread, Text: "10 天前结论", Topic: "过期老话题", Re: &Quote{Entry: "e1"}, At: now.Add(-10*24*time.Hour + time.Minute)},
		{ID: "e5", Role: "collie", Thread: mainThread, Text: "历史基线", Topic: "基线", At: now.Add(-2 * 24 * time.Hour)},
		{ID: "e10", Role: "user", Thread: mainThread, Text: "近期话题 A", Topic: "近期话题A", At: now.Add(-2 * time.Hour)},
		{ID: "e11", Role: "collie", Thread: mainThread, Text: "近期结论 A", Topic: "近期话题A", Re: &Quote{Entry: "e10"}, At: now.Add(-1 * time.Hour)},
		{ID: "e12", Role: "user", Thread: mainThread, Text: "归档测试", Topic: "将归档话题", At: now.Add(-30 * time.Minute)},
		{ID: "e13", Role: "collie", Thread: mainThread, Text: "归档前结论", Topic: "将归档话题", Re: &Quote{Entry: "e12"}, At: now.Add(-20 * time.Minute)},
	}
	sp.dirty = true
	sp.flush()
	// Simulate pre-upgrade SQLite kv (no topic_read_floor / topic_read_cursors rows).
	_, _ = db.Exec(`DELETE FROM kv WHERE k IN ('topic_read_floor', 'topic_read_cursors')`)

	// 1) Upgrade migration: loadState initializes TopicReadFloor from LastReadEntryID when absent.
	reloaded, err := loadState(db, dir)
	if err != nil {
		t.Fatalf("loadState upgrade: %v", err)
	}
	if reloaded.TopicReadFloor != "e5" {
		t.Fatalf("upgraded TopicReadFloor = %q, want e5", reloaded.TopicReadFloor)
	}

	// 2) Persist scoped cursors + verify reload preserves both TopicReadFloor and TopicReadCursors.
	if _, err := sp.MarkChatReadWithOptions(MarkChatReadOpts{
		EntryID:   "e11",
		TopicKeys: []string{"近期话题A", "e10"},
	}); err != nil {
		t.Fatalf("MarkChatReadWithOptions(A): %v", err)
	}
	if _, err := sp.MarkChatReadWithOptions(MarkChatReadOpts{
		EntryID:   "e13",
		TopicKeys: []string{"将归档话题", "e12"},
	}); err != nil {
		t.Fatalf("MarkChatReadWithOptions(archive): %v", err)
	}
	reloaded2, err := loadState(db, dir)
	if err != nil {
		t.Fatalf("loadState after scoped write: %v", err)
	}
	if reloaded2.TopicReadFloor != "e5" || reloaded2.TopicReadCursors["近期话题a"] != "e11" || reloaded2.TopicReadCursors["将归档话题"] != "e13" {
		t.Fatalf("reloaded cursors mismatch: floor=%q cursors=%v", reloaded2.TopicReadFloor, reloaded2.TopicReadCursors)
	}

	// 3) Archive pruning: closing topic removes its key from TopicReadCursors.
	if _, err := sp.SetTopicClosed(context.Background(), "将归档话题", true); err != nil {
		t.Fatalf("SetTopicClosed: %v", err)
	}
	sp.mu.Lock()
	_, stillHasArchived := sp.st.TopicReadCursors["将归档话题"]
	stillHasActive := sp.st.TopicReadCursors["近期话题a"]
	sp.mu.Unlock()
	if stillHasArchived || stillHasActive != "e11" {
		t.Fatalf("archive pruning failed: hasArchived=%v active=%q", stillHasArchived, stillHasActive)
	}

	// 4) 7-day pruning + <=200 cap pruning.
	big := make(map[string]string, 260)
	big["old-10d"] = "e2" // older than 7-day min entry e5
	for i := 1; i <= 250; i++ {
		big[fmt.Sprintf("topic-%03d", i)] = fmt.Sprintf("e%d", 100+i)
	}
	pruned := pruneTopicReadCursorsMap(big, map[string]string{"topic-250": now.Format(time.RFC3339)}, "e5", 5)
	if len(pruned) != maxTopicReadCursors {
		t.Fatalf("pruned len = %d, want %d", len(pruned), maxTopicReadCursors)
	}
	if _, ok := pruned["old-10d"]; ok {
		t.Fatal("entry older than 7d minRecentNum must be pruned")
	}
	if _, ok := pruned["topic-250"]; ok {
		t.Fatal("archived topic must be pruned")
	}
	if pruned["topic-249"] != "e349" {
		t.Fatalf("newest non-archived topic-249 must be retained, got %q", pruned["topic-249"])
	}
	if _, ok := pruned["topic-001"]; ok {
		t.Fatal("oldest topic-001 beyond 200 cap must be evicted")
	}

	_ = db.Close()
}

func TestPlanBWorkerReportDerefOriginAndProvenance(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "herd.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	now := time.Now()
	sp := &Super{
		db:   db,
		dir:  dir,
		st:   defaultState(dir),
		subs: map[chan struct{}]bool{},
	}
	// Seed human prompt e1 + picked decision card e2.
	sp.st.Entries = []*Entry{
		{ID: "e1", Role: "user", Thread: mainThread, Text: "帮我排查首页渲染卡顿", Topic: "性能优化", At: now.Add(-10 * time.Minute)},
		{
			ID: "e2", Role: "collie", Thread: mainThread, Text: "按方案 A+B 一起落地吗？", Topic: "方案拍板",
			Options: []string{"按方案 A+B 一起改", "只做方案 A"},
			Pick:    &DecisionPick{State: "picked", Text: "按方案 A+B 一起改", At: now.Add(-8 * time.Minute)},
			At:      now.Add(-9 * time.Minute),
		},
	}

	wHuman := &Worker{Name: "wk-perf", Kind: "codex", Thread: mainThread, OriginEntry: "e1", Topic: "性能优化"}
	sp.installWorkerGenerationLocked(wHuman)
	wPick := &Worker{Name: "wk-pick", Kind: "codex", Thread: mainThread, OriginEntry: "e2", Topic: "方案拍板"}
	sp.installWorkerGenerationLocked(wPick)
	wCron := &Worker{Name: "wk-cron", Kind: "codex", Thread: mainThread, Topic: "定时巡检"}
	sp.installWorkerGenerationLocked(wCron)

	if err := sp.Report("wk-perf", "排查完毕，重排耗时从 42ms 降到 3ms"); err != nil {
		t.Fatalf("Report(wk-perf): %v", err)
	}
	trigHuman := sp.st.Triggers[len(sp.st.Triggers)-1]

	if err := sp.Report("wk-pick", "方案 A+B 已落地并全部单测通过"); err != nil {
		t.Fatalf("Report(wk-pick): %v", err)
	}
	trigPick := sp.st.Triggers[len(sp.st.Triggers)-1]

	if err := sp.Report("wk-cron", "每日定时巡检 100% 通过"); err != nil {
		t.Fatalf("Report(wk-cron): %v", err)
	}
	trigCron := sp.st.Triggers[len(sp.st.Triggers)-1]

	entryIdx := func() map[string]int {
		m := make(map[string]int, len(sp.st.Entries))
		for i, e := range sp.st.Entries {
			m[e.ID] = i
		}
		return m
	}

	// 1) Human-origin worker report dereferences to e1 while preserving Worker/WorkerID provenance.
	reply1, warn1 := sp.Reply(mainThread, "首页渲染卡顿已修好，重排降到 3ms。", trigHuman.ID, nil)
	if warn1 != "" || reply1.Re == nil {
		t.Fatalf("Reply(trigHuman) = (%+v, %q), want clean deref quote", reply1.Re, warn1)
	}
	if reply1.Re.Entry != "e1" || reply1.Re.Who != "你" || reply1.Re.Worker != "wk-perf" || reply1.Re.WorkerID != wHuman.ID {
		t.Fatalf("reply1.Re = %+v, want Entry=e1 Who=你 Worker=wk-perf WorkerID=%s", reply1.Re, wHuman.ID)
	}
	if collieReplyTargetsNonChat(reply1, entryIdx(), sp.st.Entries) {
		t.Fatal("dereferenced human-origin reply must NOT be classified as non-chat")
	}

	// 2) Picked-decision-card worker report dereferences to e2 ("你选择了") while preserving Worker/WorkerID provenance.
	reply2, warn2 := sp.Reply(mainThread, "已按拍板落地方案 A+B，单测全绿。", trigPick.ID, nil)
	if warn2 != "" || reply2.Re == nil {
		t.Fatalf("Reply(trigPick) = (%+v, %q), want clean deref quote", reply2.Re, warn2)
	}
	if reply2.Re.Entry != "e2" || reply2.Re.Who != "你选择了" || !strings.Contains(reply2.Re.Text, "按方案 A+B 一起改") || reply2.Re.Worker != "wk-pick" || reply2.Re.WorkerID != wPick.ID {
		t.Fatalf("reply2.Re = %+v, want Entry=e2 Who=你选择了 Worker=wk-pick WorkerID=%s", reply2.Re, wPick.ID)
	}
	if collieReplyTargetsNonChat(reply2, entryIdx(), sp.st.Entries) {
		t.Fatal("dereferenced picked-decision reply must NOT be classified as non-chat")
	}

	// 3) Cron/routine worker without OriginEntry keeps worker provenance & summary with Entry="" (no dangling hidden-entry link) and zero warning.
	reply3, warn3 := sp.Reply(mainThread, "每日定时巡检全部通过。", trigCron.ID, nil)
	if warn3 != "" || reply3.Re == nil {
		t.Fatalf("Reply(trigCron) = (%+v, %q), want provenance quote without warning", reply3.Re, warn3)
	}
	if reply3.Re.Entry != "" || reply3.Re.Worker != "wk-cron" || reply3.Re.WorkerID != wCron.ID || !strings.Contains(reply3.Re.Text, "每日定时巡检 100% 通过") {
		t.Fatalf("reply3.Re = %+v, want Entry=\"\" Worker=wk-cron WorkerID=%s summary", reply3.Re, wCron.ID)
	}
}
