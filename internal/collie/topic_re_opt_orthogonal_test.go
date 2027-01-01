package collie

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"testing/fstest"
	"time"
)

// TestTopicReResolveOptOrthogonalProtocol verifies that `topic`, `re`, and
// `resolve_opt` are strictly orthogonal on POST /api/super/say and read-time
// pending/timer evaluation:
//  1. Inline comment (`re` + `in_place: true` + `resolve_opt: false`) keeps --opt pending,
//     preserves linked timers, and emits zero external SyncResolved.
//  2. Ordinary quote (`re` + `resolve_opt: false` / omitted) keeps --opt and --check pending
//     with zero SyncResolved and survives SQLite reload.
//  3. Direct topic send (`topic` only, no `re`, `resolve_opt: false`) attributes Entry & Trigger
//     to the topic cleanly without touching open --opt cards in that topic.
//  4. Explicit card supplement (`re` + `resolve_opt: true`) settles --opt/--check to Pick.State="custom",
//     marks Dismissed, removes from pending, cancels linked timers, and fires external SyncResolved once.
//  5. Historical/already-settled cards (`Pick` or `Dismissed`) remain excluded from pending across reload.
func TestTopicReResolveOptOrthogonalProtocol(t *testing.T) {
	t.Parallel()
	sp, db, call := newPendingTestEnv(t)

	// Wire fake outbound adapter to assert SyncResolved fires ONLY on explicit resolve_opt / pick.
	sec, err := openSecretStore(sp.dir)
	if err != nil {
		t.Fatalf("openSecretStore: %v", err)
	}
	mgr := newIntegrationManager(sp, db, sec)
	adapter := &fakeSyncResolvedAdapter{kind: feishuKind, ch: make(chan fakeSyncResolvedCall, 8)}
	mgr.Register(adapter)
	sp.mu.Lock()
	sp.integrations = mgr
	sp.mu.Unlock()

	// Seed an open --opt card and an open --check card in topic "Release Plan",
	// plus a linked reminder timer on optCard and external message receipts.
	optCard, _ := sp.ReplyWithTopic(
		mainThread,
		"发版窗口已就绪，选哪个灰度方案？",
		"",
		[]string{"10% 灰度", "直接全量"},
		false,
		nil,
		SourceMeta{},
		false,
		"Release Plan",
	)
	checkCard, _ := sp.ReplyWithTopic(
		mainThread,
		"请确认回滚脚本已同步到最新分支。",
		"",
		nil,
		true,
		nil,
		SourceMeta{},
		false,
		"Release Plan",
	)
	futureAt := time.Now().Add(2 * time.Hour)
	sp.mu.Lock()
	sp.st.Timers = append(sp.st.Timers, &Timer{
		ID:      "tm-opt-remind",
		Thread:  mainThread,
		For:     optCard.ID,
		Text:    "提醒确认灰度方案",
		Enabled: true,
		NextRun: futureAt,
	})
	sp.mu.Unlock()
	for idx, id := range []string{optCard.ID, checkCard.ID} {
		if err := saveIntegrationMessage(db, IntegrationMessage{
			EntryID:    id,
			Kind:       feishuKind,
			ChatID:     "oc_ortho",
			ExternalID: "om_ortho_" + string(rune('a'+idx)),
			CreatedAt:  time.Now().Unix(),
		}); err != nil {
			t.Fatalf("saveIntegrationMessage(%s): %v", id, err)
		}
	}

	assertNoSyncResolved := func(step string) {
		t.Helper()
		select {
		case got := <-adapter.ch:
			t.Fatalf("%s: unexpected external SyncResolved fired: %+v", step, got)
		case <-time.After(60 * time.Millisecond):
		}
	}

	// 1) Inline comment on --opt (`in_place: true, resolve_opt: false`) must NOT settle --opt.
	recComment := call(http.MethodPost, "/api/super/say", map[string]any{
		"text":          "先帮我看下 10% 灰度的耗时预估",
		"re":            optCard.ID,
		"in_place":      true,
		"resolve_opt":   false,
		"client_msg_id": "ortho-comment-1",
	})
	if recComment.Code != http.StatusOK {
		t.Fatalf("inline comment status=%d body=%s", recComment.Code, recComment.Body.String())
	}
	assertNoSyncResolved("inline comment")
	if got := pendingIDs(t, call); !slices.Equal(got, []string{optCard.ID, checkCard.ID}) {
		t.Fatalf("pending after inline comment = %v, want [%s %s]", got, optCard.ID, checkCard.ID)
	}
	sp.mu.Lock()
	if optCard.Pick != nil || sp.st.Dismissed[optCard.ID] {
		sp.mu.Unlock()
		t.Fatalf("inline comment must leave optCard open: Pick=%+v dismissed=%v", optCard.Pick, sp.st.Dismissed[optCard.ID])
	}
	if anchor := sp.liveAnchorLocked(optCard.ID); anchor != optCard.ID {
		sp.mu.Unlock()
		t.Fatalf("liveAnchorLocked(%s) after comment = %q, want %q", optCard.ID, anchor, optCard.ID)
	}
	if !sp.st.Timers[0].Enabled {
		sp.mu.Unlock()
		t.Fatal("linked reminder timer must stay enabled after inline comment")
	}
	sp.mu.Unlock()

	// 2) Ordinary quote on --opt (resolve_opt omitted) and --check (resolve_opt: false)
	//    must keep both cards open in pending and survive SQLite reload.
	recQuoteOpt := call(http.MethodPost, "/api/super/say", map[string]any{
		"text":          "引用问一句：这个窗口会锁写吗？",
		"re":            optCard.ID,
		"client_msg_id": "ortho-quote-opt",
	})
	if recQuoteOpt.Code != http.StatusOK {
		t.Fatalf("ordinary quote on opt status=%d body=%s", recQuoteOpt.Code, recQuoteOpt.Body.String())
	}
	recQuoteChk := call(http.MethodPost, "/api/super/say", map[string]any{
		"text":          "我稍后检查一下脚本提交记录",
		"re":            checkCard.ID,
		"resolve_opt":   false,
		"client_msg_id": "ortho-quote-chk",
	})
	if recQuoteChk.Code != http.StatusOK {
		t.Fatalf("ordinary quote on check status=%d body=%s", recQuoteChk.Code, recQuoteChk.Body.String())
	}
	assertNoSyncResolved("ordinary quotes")
	if got := pendingIDs(t, call); !slices.Equal(got, []string{optCard.ID, checkCard.ID}) {
		t.Fatalf("pending after ordinary quotes = %v, want [%s %s]", got, optCard.ID, checkCard.ID)
	}

	// 3) Direct send in topic view (`topic` only, no `re`, `resolve_opt: false`):
	//    creates user entry & trigger with topic="Release Plan" and Re=nil, leaving optCard open.
	recTopicDirect := call(http.MethodPost, "/api/super/say", map[string]any{
		"text":          "顺便把今天的变更说明也整理一下",
		"re":            "",
		"topic":         "Release Plan",
		"resolve_opt":   false,
		"client_msg_id": "ortho-topic-direct",
	})
	if recTopicDirect.Code != http.StatusOK {
		t.Fatalf("direct topic say status=%d body=%s", recTopicDirect.Code, recTopicDirect.Body.String())
	}
	var directOut struct {
		Entry   string `json:"entry"`
		Trigger string `json:"trigger"`
	}
	if err := json.Unmarshal(recTopicDirect.Body.Bytes(), &directOut); err != nil {
		t.Fatalf("decode direct topic resp: %v", err)
	}
	assertNoSyncResolved("direct topic send")
	sp.mu.Lock()
	directEnt := sp.findEntryLocked(directOut.Entry)
	var directTrig *Trigger
	for _, tr := range sp.st.Triggers {
		if tr.ID == directOut.Trigger {
			directTrig = tr
			break
		}
	}
	sp.mu.Unlock()
	if directEnt == nil || directEnt.Re != nil || directEnt.Topic != "Release Plan" {
		t.Fatalf("direct topic entry = %+v, want Re=nil Topic=\"Release Plan\"", directEnt)
	}
	if directTrig == nil || directTrig.Topic != "Release Plan" {
		t.Fatalf("direct topic trigger = %+v, want Topic=\"Release Plan\"", directTrig)
	}
	if got := pendingIDs(t, call); !slices.Equal(got, []string{optCard.ID, checkCard.ID}) {
		t.Fatalf("pending after direct topic send = %v, want [%s %s]", got, optCard.ID, checkCard.ID)
	}

	// Verify SQLite reload preserves both cards in reloaded.PendingIDs, kv.pending_ids, and snap.Pending
	// despite preceding non-resolving quotes/comments.
	sp.flush()
	reloaded1, err := loadState(db, sp.dir)
	if err != nil {
		t.Fatalf("loadState after non-resolving replies: %v", err)
	}
	if !slices.Contains(reloaded1.PendingIDs, optCard.ID) || !slices.Contains(reloaded1.PendingIDs, checkCard.ID) {
		t.Fatalf("reloaded1.PendingIDs = %v, want to contain both %s and %s", reloaded1.PendingIDs, optCard.ID, checkCard.ID)
	}
	var kvPendingRaw1 string
	if err := db.QueryRow(`SELECT v FROM kv WHERE k = 'pending_ids'`).Scan(&kvPendingRaw1); err != nil {
		t.Fatalf("read kv.pending_ids after reload1: %v", err)
	}
	var kvPending1 []string
	if err := json.Unmarshal([]byte(kvPendingRaw1), &kvPending1); err != nil {
		t.Fatalf("decode kv.pending_ids %q: %v", kvPendingRaw1, err)
	}
	if !slices.Contains(kvPending1, optCard.ID) || !slices.Contains(kvPending1, checkCard.ID) {
		t.Fatalf("kv.pending_ids after reload1 = %v, want to contain both %s and %s", kvPending1, optCard.ID, checkCard.ID)
	}
	srvReload1 := &Server{token: "test-tok", home: sp.dir, web: fstest.MapFS{}}
	spReload1 := &Super{s: srvReload1, db: db, dir: sp.dir, st: reloaded1, subs: map[chan struct{}]bool{}}
	srvReload1.sup = spReload1
	snap1 := srvReload1.superState(t.Context())
	var reloadPending1 []string
	for _, p := range snap1.Pending {
		reloadPending1 = append(reloadPending1, p.ID)
	}
	if !slices.Equal(reloadPending1, []string{optCard.ID, checkCard.ID}) {
		t.Fatalf("reloaded pending before resolve_opt = %v, want [%s %s]", reloadPending1, optCard.ID, checkCard.ID)
	}

	// 4) Explicit card supplement (`resolve_opt: true`) settles optCard as custom,
	//    cancels linked timer, fires SyncResolved once, and persists across reload.
	recSupplement := call(http.MethodPost, "/api/super/say", map[string]any{
		"text":          "按 5% 先灰度半小时，无异常再全量",
		"re":            optCard.ID,
		"in_place":      true,
		"resolve_opt":   true,
		"client_msg_id": "ortho-supplement-1",
	})
	if recSupplement.Code != http.StatusOK {
		t.Fatalf("supplement say status=%d body=%s", recSupplement.Code, recSupplement.Body.String())
	}
	select {
	case got := <-adapter.ch:
		if got.receipt.ExternalID != "om_ortho_a" {
			t.Fatalf("SyncResolved receipt = %q, want om_ortho_a", got.receipt.ExternalID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SyncResolved after resolve_opt=true supplement")
	}
	if got := pendingIDs(t, call); !slices.Equal(got, []string{checkCard.ID}) {
		t.Fatalf("pending after supplement = %v, want [%s]", got, checkCard.ID)
	}
	sp.mu.Lock()
	optAfter := sp.findEntryLocked(optCard.ID)
	optDismissed := sp.st.Dismissed[optCard.ID]
	tmEnabled := sp.st.Timers[0].Enabled
	sp.mu.Unlock()
	if optAfter == nil || optAfter.Pick == nil || optAfter.Pick.State != "custom" || !optAfter.Pick.InPlace || optAfter.Pick.Text != "按 5% 先灰度半小时，无异常再全量" {
		t.Fatalf("optCard after supplement = %+v, want Pick.State=custom InPlace=true", optAfter)
	}
	if !optDismissed {
		t.Fatal("optCard must be recorded in Dismissed after supplement")
	}
	if tmEnabled {
		t.Fatal("linked reminder timer must be canceled after supplement settles card")
	}

	// 5) Historical / already-settled cards stay excluded from pending after SQLite reload.
	sp.flush()
	reloaded2, err := loadState(db, sp.dir)
	if err != nil {
		t.Fatalf("loadState after supplement: %v", err)
	}
	srvReload2 := &Server{token: "test-tok", home: sp.dir, web: fstest.MapFS{}}
	spReload2 := &Super{s: srvReload2, db: db, dir: sp.dir, st: reloaded2, subs: map[chan struct{}]bool{}}
	srvReload2.sup = spReload2
	snap2 := srvReload2.superState(t.Context())
	var reloadPending2 []string
	for _, p := range snap2.Pending {
		reloadPending2 = append(reloadPending2, p.ID)
	}
	if !slices.Equal(reloadPending2, []string{checkCard.ID}) {
		t.Fatalf("reloaded pending after supplement = %v, want [%s]", reloadPending2, checkCard.ID)
	}
}

// TestColdWindowReloadPreservesPlainQuotedPendingCards verifies that when open
// --opt and --check cards receive ordinary quotes/comments (resolve_opt=false
// or omitted, directly or along a reply chain) and subsequently roll beyond the
// 600-entry in-memory window, restarting from SQLite preserves them in both
// reloaded.PendingIDs and kv.pending_ids, while still pruning cards durably
// settled via Pick / resolve_opt / Dismiss / Supersedes or aged >24h (--opt).
func TestColdWindowReloadPreservesPlainQuotedPendingCards(t *testing.T) {
	t.Parallel()
	sp, db, call := newPendingTestEnv(t)

	readKVPending := func() []string {
		t.Helper()
		var raw string
		if err := db.QueryRow(`SELECT v FROM kv WHERE k = 'pending_ids'`).Scan(&raw); err != nil {
			t.Fatalf("SELECT kv.pending_ids: %v", err)
		}
		var ids []string
		if err := json.Unmarshal([]byte(raw), &ids); err != nil {
			t.Fatalf("unmarshal kv.pending_ids %q: %v", raw, err)
		}
		return ids
	}

	now := time.Now()
	optQuoted, _ := sp.ReplyWithTopic(mainThread, "冷窗普通引用拍板卡：是否切流量？", "", []string{"切 10%", "先不动"}, false, nil, SourceMeta{}, false, "灰度切换")
	optChainQuoted, _ := sp.ReplyWithTopic(mainThread, "冷窗回复链普通追问拍板卡：保留旧索引吗？", "", []string{"保留", "清理"}, false, nil, SourceMeta{}, false, "索引治理")
	optChainFollow, _ := sp.ReplyWithTopic(mainThread, "补充说明：清理前会做冷备。", optChainQuoted.ID, nil, false, nil, SourceMeta{}, false, "索引治理")
	checkQuoted, _ := sp.ReplyWithTopic(mainThread, "冷窗普通引用待办卡：确认审批流。", "", nil, true, nil, SourceMeta{}, false, "审批核对")
	coldCheckQuoted, _ := sp.ReplyWithTopic(mainThread, "超 24h 冷窗普通引用待办卡：核对归档权限。", "", nil, true, nil, SourceMeta{}, false, "归档权限")

	// Cards that MUST be pruned on reload because they are durably closed or expired.
	optPicked, _ := sp.Reply(mainThread, "已点击按钮的拍板卡", "", []string{"确认", "取消"})
	optResolved, _ := sp.Reply(mainThread, "已显式 resolve_opt 的拍板卡", "", []string{"方案A", "方案B"})
	checkDismissed, _ := sp.Reply(mainThread, "已划掉的待办卡", "", nil, true)
	optSuperseded, _ := sp.ReplyWithTopic(mainThread, "已被新卡替代的旧拍板卡", "", []string{"旧一", "旧二"}, false, nil, SourceMeta{}, false, "替代测试")
	optSupersededBy, _, _, err := sp.postReplyWithGroundingAndSupersedes(
		mainThread, "最新替代拍板卡", "", "", []string{"新一", "新二"}, false, nil, SourceMeta{}, false, "替代测试",
		[]string{optSuperseded.ID}, nil, approvalScope{},
	)
	if err != nil {
		t.Fatalf("postReplyWithGroundingAndSupersedes: %v", err)
	}
	optExpired, _ := sp.Reply(mainThread, "超过 24h 的过期拍板卡", "", []string{"执行", "放弃"})

	// Non-resolving ordinary quotes / inline comments MUST leave all 4 open cards pending.
	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{"inline comment on opt", map[string]any{"text": "先确认回滚耗时", "re": optQuoted.ID, "in_place": true, "resolve_opt": false}},
		{"ordinary quote on opt", map[string]any{"text": "顺便看下延迟曲线", "re": optQuoted.ID}},
		{"reply-chain ordinary quote on opt", map[string]any{"text": "冷备放哪个目录？", "re": optChainFollow.ID, "resolve_opt": false}},
		{"ordinary quote on hot check", map[string]any{"text": "大概下午三点看", "re": checkQuoted.ID, "resolve_opt": false}},
		{"ordinary quote on cold check", map[string]any{"text": "权限列表发我一份", "re": coldCheckQuoted.ID, "resolve_opt": false}},
	} {
		if rec := call(http.MethodPost, "/api/super/say", tc.body); rec.Code != http.StatusOK {
			t.Fatalf("%s status=%d body=%s", tc.name, rec.Code, rec.Body.String())
		}
	}

	// Durably close picked / resolve_opt / dismissed cards.
	if rec := call(http.MethodPost, "/api/super/say", map[string]any{"text": "确认", "re": optPicked.ID, "pick": true}); rec.Code != http.StatusOK {
		t.Fatalf("pick optPicked status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodPost, "/api/super/say", map[string]any{"text": "改走方案C", "re": optResolved.ID, "resolve_opt": true}); rec.Code != http.StatusOK {
		t.Fatalf("resolve optResolved status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodPost, "/api/super/dismiss", map[string]any{"id": checkDismissed.ID}); rec.Code != http.StatusOK {
		t.Fatalf("dismiss checkDismissed status=%d body=%s", rec.Code, rec.Body.String())
	}

	sp.mu.Lock()
	optQuoted.At = now.Add(-6 * time.Hour)
	optChainQuoted.At = now.Add(-5 * time.Hour)
	checkQuoted.At = now.Add(-4 * time.Hour)
	coldCheckQuoted.At = now.Add(-36 * time.Hour)
	optExpired.At = now.Add(-26 * time.Hour)
	// Re-inject closed/expired IDs to verify loadState still prunes truly settled/expired cards.
	for _, dirtyID := range []string{optPicked.ID, optResolved.ID, checkDismissed.ID, optSuperseded.ID, optExpired.ID} {
		sp.trackPendingLocked(dirtyID)
	}
	sp.changedLocked()
	sp.mu.Unlock()

	// Push 650 newer entries so every card above rolls strictly outside the 600-entry memory window.
	for i := 0; i < 650; i++ {
		sp.mu.Lock()
		sp.addEntryLocked("event", mainThread, fmt.Sprintf("cold-window-filler-%d", i), "w", "done")
		sp.mu.Unlock()
	}
	sp.flush()

	// Simulate Hub restart from SQLite.
	reloaded, err := loadState(db, sp.dir)
	if err != nil {
		t.Fatalf("loadState: %v", err)
	}
	inWindow := map[string]bool{}
	for _, e := range reloaded.Entries {
		if e != nil {
			inWindow[e.ID] = true
		}
	}
	for _, id := range []string{
		optQuoted.ID, optChainQuoted.ID, checkQuoted.ID, coldCheckQuoted.ID, optSupersededBy.ID,
		optPicked.ID, optResolved.ID, checkDismissed.ID, optSuperseded.ID, optExpired.ID,
	} {
		if inWindow[id] {
			t.Fatalf("expected %s to be outside the 600-entry memory window after reload", id)
		}
	}

	wantOpen := []string{optQuoted.ID, optChainQuoted.ID, checkQuoted.ID, coldCheckQuoted.ID, optSupersededBy.ID}
	wantClosed := []string{optPicked.ID, optResolved.ID, checkDismissed.ID, optSuperseded.ID, optExpired.ID}

	for _, id := range wantOpen {
		if !slices.Contains(reloaded.PendingIDs, id) {
			t.Fatalf("reloaded.PendingIDs = %v, missing cold open card %s", reloaded.PendingIDs, id)
		}
	}
	for _, id := range wantClosed {
		if slices.Contains(reloaded.PendingIDs, id) {
			t.Fatalf("reloaded.PendingIDs = %v, must prune closed/expired card %s", reloaded.PendingIDs, id)
		}
	}

	kvAfterReload := readKVPending()
	if !slices.Equal(kvAfterReload, reloaded.PendingIDs) {
		t.Fatalf("kv.pending_ids = %v, want exact match with reloaded.PendingIDs = %v", kvAfterReload, reloaded.PendingIDs)
	}

	// Verify API snapshot surfaces hot cold-window cards in Pending and >24h cold --check in Todos.
	srv2 := &Server{token: "test-tok", home: sp.dir, web: fstest.MapFS{}}
	sp2 := &Super{s: srv2, db: db, dir: sp.dir, st: reloaded, subs: map[chan struct{}]bool{}}
	srv2.sup = sp2
	snap := srv2.superState(t.Context())
	var gotPending, gotTodos []string
	for _, p := range snap.Pending {
		gotPending = append(gotPending, p.ID)
	}
	for _, td := range snap.Todos {
		gotTodos = append(gotTodos, td.ID)
	}
	for _, id := range []string{optQuoted.ID, optChainQuoted.ID, checkQuoted.ID, optSupersededBy.ID} {
		if !slices.Contains(gotPending, id) {
			t.Fatalf("snap.Pending = %v, missing cold open card %s", gotPending, id)
		}
	}
	if !slices.Contains(gotTodos, coldCheckQuoted.ID) {
		t.Fatalf("snap.Todos = %v, missing >24h cold --check card %s", gotTodos, coldCheckQuoted.ID)
	}
	for _, id := range wantClosed {
		if slices.Contains(gotPending, id) || slices.Contains(gotTodos, id) {
			t.Fatalf("closed/expired card %s leaked into Pending=%v or Todos=%v", id, gotPending, gotTodos)
		}
	}

	// Second reload must be idempotent.
	reloadedAgain, err := loadState(db, sp.dir)
	if err != nil {
		t.Fatalf("second loadState: %v", err)
	}
	if !slices.Equal(reloadedAgain.PendingIDs, reloaded.PendingIDs) {
		t.Fatalf("second reload PendingIDs = %v, want %v", reloadedAgain.PendingIDs, reloaded.PendingIDs)
	}

	// Bootstrap path (kv.pending_ids absent) must also preserve <24h plain-quoted cold cards
	// and never resurrect durably settled or expired cards.
	if _, err := db.Exec(`DELETE FROM kv WHERE k = 'pending_ids'`); err != nil {
		t.Fatalf("delete kv.pending_ids: %v", err)
	}
	reloadedBoot, err := loadState(db, sp.dir)
	if err != nil {
		t.Fatalf("bootstrap loadState: %v", err)
	}
	for _, id := range []string{optQuoted.ID, optChainQuoted.ID, checkQuoted.ID, optSupersededBy.ID} {
		if !slices.Contains(reloadedBoot.PendingIDs, id) {
			t.Fatalf("bootstrap PendingIDs = %v, missing <24h cold open card %s", reloadedBoot.PendingIDs, id)
		}
	}
	for _, id := range wantClosed {
		if slices.Contains(reloadedBoot.PendingIDs, id) {
			t.Fatalf("bootstrap PendingIDs = %v, must exclude closed/expired card %s", reloadedBoot.PendingIDs, id)
		}
	}
	kvBoot := readKVPending()
	if !slices.Equal(kvBoot, reloadedBoot.PendingIDs) {
		t.Fatalf("bootstrap kv.pending_ids = %v, want %v", kvBoot, reloadedBoot.PendingIDs)
	}
}
