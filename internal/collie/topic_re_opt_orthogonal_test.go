package collie

import (
	"encoding/json"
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

	// Verify SQLite reload preserves both cards as open pending despite preceding quotes/comments.
	sp.flush()
	reloaded1, err := loadState(db, sp.dir)
	if err != nil {
		t.Fatalf("loadState after non-resolving replies: %v", err)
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
