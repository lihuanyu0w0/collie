package collie

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestACPTurnEndSettlesRunningToolsAndNarrowsReportTrack(t *testing.T) {
	t.Parallel()

	t.Run("non-error turn_end and result settle running tools in current turn only while error turn_end leaves them running", func(t *testing.T) {
		t.Parallel()
		tr := newTranscript("", "acp")
		// Turn 1 ends with error -> its running tool MUST remain running and isolated from Turn 2.
		for _, line := range []string{
			`{"type":"user","text":"turn 1","ts":1000}`,
			`{"type":"tool","id":"t1-err","title":"fetch_doc","kind":"read","status":"in_progress","ts":1200}`,
			`{"type":"turn_end","status":"error","error":true,"ts":1500}`,
		} {
			tr.acpLine([]byte(line))
		}
		if tr.turnEndClean {
			t.Fatalf("error turn_end must keep turnEndClean=false")
		}
		t1Msgs := tr.view()
		if len(t1Msgs) < 2 || t1Msgs[1].Status != "running" {
			t.Fatalf("turn 1 tool after error turn_end = %+v, want Status=running", t1Msgs)
		}

		// Turn 2 has a lingering running tool, a completed tool, and a clock-skewed running tool;
		// while still in progress, Status stays running for watchdog ACP 5x grace.
		for _, line := range []string{
			`{"type":"user","text":"turn 2","ts":2000}`,
			`{"type":"tool","id":"t2-a","title":"read_file","kind":"read","status":"in_progress","ts":2100}`,
			`{"type":"tool","id":"t2-b","title":"edit_file","kind":"edit","status":"in_progress","ts":2400}`,
			`{"type":"tool","id":"t2-b","title":"edit_file","kind":"edit","status":"completed","output":"ok","ts":2600}`,
			`{"type":"tool","id":"t2-skew","title":"status_check","kind":"execute","status":"in_progress","ts":5000}`,
		} {
			tr.acpLine([]byte(line))
		}
		if !tr.hasRunningToolInCurrentTurn() || !workerTranscriptHasActiveTool(tr.view()) {
			t.Fatalf("active turn before turn_end must keep running tools intact for ACP watchdog grace")
		}

		// Clean turn_end settles Turn 2 running tools to done with DurationMs=max(0, e.TS-StartedAt)
		// without touching Turn 1's error-aborted tool.
		changed := tr.acpLine([]byte(`{"type":"turn_end","status":"done","ts":4100}`))
		if !changed {
			t.Fatalf("turn_end settling running tools must report changed=true")
		}
		if !tr.turnEndClean || tr.hasRunningToolInCurrentTurn() {
			t.Fatalf("clean turn_end should mark turnEndClean=true and leave no running tools: clean=%v running=%v",
				tr.turnEndClean, tr.hasRunningToolInCurrentTurn())
		}
		var tools []*Message
		for _, m := range tr.view() {
			if m != nil && m.Kind == "tool" {
				tools = append(tools, m)
			}
		}
		if len(tools) != 4 {
			t.Fatalf("expected 4 tool messages, got %d", len(tools))
		}
		if tools[0].Status != "running" {
			t.Fatalf("turn 1 tool must stay isolated as running, got %+v", tools[0])
		}
		if tools[1].Status != "done" || tools[1].DurationMs != 2000 || !tools[1].settledAtTurnEnd {
			t.Fatalf("turn 2 lingering tool not settled properly: %+v", tools[1])
		}
		if tools[2].Status != "done" || tools[2].DurationMs != 200 || tools[2].settledAtTurnEnd {
			t.Fatalf("turn 2 already-completed tool should remain unchanged: %+v", tools[2])
		}
		if tools[3].Status != "done" || tools[3].DurationMs != 0 || !tools[3].settledAtTurnEnd {
			t.Fatalf("turn 2 clock-skewed tool should clamp DurationMs to 0: %+v", tools[3])
		}

		// Turn 3 with non-error "result" event also converges running tools.
		tr.acpLine([]byte(`{"type":"user","text":"turn 3","ts":6000}`))
		tr.acpLine([]byte(`{"type":"tool","id":"t3-a","title":"run_check","kind":"execute","status":"in_progress","ts":6200}`))
		if !tr.acpLine([]byte(`{"type":"result","status":"end_turn","ts":7700}`)) {
			t.Fatalf("non-error result event should settle running tool and return changed=true")
		}
		msgs := tr.view()
		lastTool := msgs[len(msgs)-1]
		if lastTool.Status != "done" || lastTool.DurationMs != 1500 || !tr.turnEndClean {
			t.Fatalf("result event tool settlement unexpected: tool=%+v turnEndClean=%v", lastTool, tr.turnEndClean)
		}
	})

	t.Run("active ACP turn without turn_end preserves watchdog 5x 60m grace with zero false alerts", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		t0 := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
		var clkMu sync.Mutex
		curNow := t0
		setNow := func(ts time.Time) { clkMu.Lock(); curNow = ts; clkMu.Unlock() }

		sp, _ := newFakeHerdrSuper(t, func(method string, params map[string]any) (any, *HerdrError, bool) {
			if method == "pane.read" {
				return map[string]any{"read": map[string]any{"text": "● long_remote_job\n"}}, nil, false
			}
			return map[string]any{"ok": true}, nil, false
		})
		sp.dir = t.TempDir()
		sp.s.home = sp.dir
		sp.nowFn = func() time.Time { clkMu.Lock(); defer clkMu.Unlock(); return curNow }
		sp.st.Settings.StallMinutes = 12
		sp.watchdogLocalWorkFn = func(context.Context, string, string) bool { return false }

		sess := "sess-acp-active-5x"
		writeACPTestTranscript(t, sp, "doubao", sess, "w-acp5x:p1", []map[string]any{
			{"type": "user", "text": "run long task", "ts": t0.UnixMilli()},
			{"type": "tool", "id": "job-1", "title": "long_remote_job", "kind": "execute", "status": "in_progress", "ts": t0.Add(time.Second).UnixMilli()},
		})
		sp.mu.Lock()
		sp.st.Workers["wk-acp5x"] = &Worker{
			Name: "wk-acp5x", Kind: "doubao", Cwd: sp.dir, Thread: mainThread,
			PaneID: "w-acp5x:p1", WorkspaceID: "w-acp5x", Session: sess,
			CreatedBy: routerName, CreatedAt: t0, Status: workerStatusWorking,
		}
		sp.initWorkerRetryMapsLocked()
		sp.workerTurnAt["wk-acp5x"] = t0
		sp.mu.Unlock()

		countWD := func() []*Trigger {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			var out []*Trigger
			for _, tr := range sp.st.Triggers {
				if tr != nil && tr.From == "watchdog" {
					out = append(out, tr)
				}
			}
			return out
		}
		live := map[string]liveAgent{"wk-acp5x": {Name: "wk-acp5x", Pane: "w-acp5x:p1", Kind: "doubao", Status: "working", Session: sess}}
		sp.watchdogAt(ctx, live, false, false, t0)
		for _, mins := range []int{12, 30, 55} {
			ts := t0.Add(time.Duration(mins) * time.Minute)
			setNow(ts)
			sp.watchdogAt(ctx, live, false, false, ts)
			if got := len(countWD()); got != 0 {
				t.Fatalf("unexpected watchdog alert at +%dm during active ACP tool (count=%d)", mins, got)
			}
		}
		ts60 := t0.Add(60 * time.Minute)
		setNow(ts60)
		sp.watchdogAt(ctx, live, false, false, ts60)
		if wds := countWD(); len(wds) != 1 || !strings.Contains(wds[0].Text, "active ACP tool call") {
			t.Fatalf("expected 60m active ACP tool deadlock alert, got %+v", wds)
		}
	})

	t.Run("transcriptHasPostReportWork ignores pre-report ACP shadows while waking on real post-report tools", func(t *testing.T) {
		t.Parallel()
		t0 := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
		turnAt := t0.Add(-time.Minute)

		// 1) Stale pre-report running tool (>5s before report) must NOT trigger.
		oldShadow := []*Message{
			{Kind: "user", Text: "work", StartedAt: turnAt.UnixMilli()},
			{Kind: "tool", Name: "Read", Category: "read", Input: "a.go", Status: "running", StartedAt: t0.Add(-20 * time.Second).UnixMilli(), DurationMs: 0},
			{Kind: "tool", Name: "Bash", Category: "command", Input: `collie report --done "ok"`, Status: "done", StartedAt: t0.Add(-100 * time.Millisecond).UnixMilli(), DurationMs: 80},
		}
		if transcriptHasPostReportWork(oldShadow, t0, turnAt) {
			t.Fatalf("stale pre-report running shadow (>5s before report) must return false")
		}

		// 2) Pre-report running tool within 5s that ALREADY has a subsequent completed tool before report must NOT trigger.
		shadowWithSuccessor := []*Message{
			{Kind: "user", Text: "work", StartedAt: turnAt.UnixMilli()},
			{Kind: "tool", Name: "Read", Category: "read", Input: "a.go", Status: "running", StartedAt: t0.Add(-4 * time.Second).UnixMilli(), DurationMs: 0},
			{Kind: "tool", Name: "Edit", Category: "edit", Input: "a.go", Status: "done", StartedAt: t0.Add(-2 * time.Second).UnixMilli(), DurationMs: 300},
			{Kind: "tool", Name: "Bash", Category: "command", Input: `collie report --done "ok"`, Status: "done", StartedAt: t0.Add(-100 * time.Millisecond).UnixMilli(), DurationMs: 80},
		}
		if transcriptHasPostReportWork(shadowWithSuccessor, t0, turnAt) {
			t.Fatalf("pre-report running shadow followed by completed tool before report must return false")
		}

		// 3) Same pattern with indirect wrapper report script must NOT trigger.
		shadowIndirect := []*Message{
			{Kind: "user", Text: "work", StartedAt: turnAt.UnixMilli()},
			{Kind: "tool", Name: "Read", Category: "read", Input: "a.go", Status: "running", StartedAt: t0.Add(-4 * time.Second).UnixMilli(), DurationMs: 0},
			{Kind: "tool", Name: "Edit", Category: "edit", Input: "a.go", Status: "done", StartedAt: t0.Add(-2 * time.Second).UnixMilli(), DurationMs: 250},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "python3 /tmp/emit_report.py", Status: "done", StartedAt: t0.UnixMilli(), DurationMs: 90},
		}
		if transcriptHasPostReportWork(shadowIndirect, t0, turnAt) {
			t.Fatalf("pre-report running shadow before indirect report script must return false")
		}

		// 4) Concurrent running tool within 5s window WITHOUT intervening completed tool and !turnEnded MUST still trigger;
		//    once turnEnded=true, it no longer triggers.
		concurrentRunning := []*Message{
			{Kind: "user", Text: "work", StartedAt: turnAt.UnixMilli()},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "go test ./...", Status: "running", StartedAt: t0.Add(-4 * time.Second).UnixMilli(), DurationMs: 0},
			{Kind: "tool", Name: "Bash", Category: "command", Input: `collie report "tests running"`, Status: "done", StartedAt: t0.Add(-100 * time.Millisecond).UnixMilli(), DurationMs: 80},
		}
		if !transcriptHasPostReportWorkWithTurnState(concurrentRunning, t0, turnAt, false) {
			t.Fatalf("concurrent running tool before report (!turnEnded) must return true")
		}
		if transcriptHasPostReportWorkWithTurnState(concurrentRunning, t0, turnAt, true) {
			t.Fatalf("concurrent running tool once turnEnded=true must return false")
		}

		// 5) ACP turn_end backfilling DurationMs on a pre-report shadow (even when closing prose took >5s) must NOT trigger postReportLongToolMs.
		tr := newTranscript("", "acp")
		for _, line := range []string{
			fmt.Sprintf(`{"type":"user","text":"fix bug","ts":%d}`, turnAt.UnixMilli()),
			fmt.Sprintf(`{"type":"tool","id":"early","title":"Read","kind":"read","status":"in_progress","ts":%d}`, t0.Add(-20*time.Second).UnixMilli()),
			fmt.Sprintf(`{"type":"tool","id":"rep","title":"Bash","kind":"execute","input":"collie report --done \"shipped\"","status":"completed","ts":%d}`, t0.Add(-100*time.Millisecond).UnixMilli()),
			fmt.Sprintf(`{"type":"assistant","text":"All checks passed.","ts":%d}`, t0.Add(8*time.Second).UnixMilli()),
			fmt.Sprintf(`{"type":"turn_end","status":"done","ts":%d}`, t0.Add(9*time.Second).UnixMilli()),
		} {
			tr.acpLine([]byte(line))
		}
		if transcriptHasPostReportWorkWithTurnState(tr.view(), t0, turnAt, tr.turnEndClean) {
			t.Fatalf("ACP turn_end settled pre-report shadow with >5s closing prose must NOT false-trigger")
		}

		// 5b) ACP collie report itself missing a completed update with >5s closing prose before turn_end
		//     must NOT false-trigger via synthetic DurationMs on directReportIdx.
		trRepUnclosed := newTranscript("", "acp")
		for _, line := range []string{
			fmt.Sprintf(`{"type":"user","text":"ship fix","ts":%d}`, turnAt.UnixMilli()),
			fmt.Sprintf(`{"type":"tool","id":"rep-only","title":"Bash","kind":"execute","input":"collie report --done \"shipped\"","status":"in_progress","ts":%d}`, t0.Add(-100*time.Millisecond).UnixMilli()),
			fmt.Sprintf(`{"type":"assistant","text":"Long closing summary.","ts":%d}`, t0.Add(8*time.Second).UnixMilli()),
			fmt.Sprintf(`{"type":"turn_end","status":"done","ts":%d}`, t0.Add(9*time.Second).UnixMilli()),
		} {
			trRepUnclosed.acpLine([]byte(line))
		}
		if transcriptHasPostReportWorkWithTurnState(trRepUnclosed.view(), t0, turnAt, trRepUnclosed.turnEndClean) {
			t.Fatalf("ACP unclosed collie report settled at turn_end (+9s) must NOT false-trigger via synthetic DurationMs")
		}

		// 5c) ACP unclosed collie report at t0 followed by a real sequential Bash tool at t0+800ms
		//     (within 1500ms skew) then turn_end at t0+6s MUST still wake (synthetic DurationMs on
		//     reportTool must not mask the post-report tool in isToolStrictlyAfterDirectReport).
		trRepThenBash := newTranscript("", "acp")
		for _, line := range []string{
			fmt.Sprintf(`{"type":"user","text":"phase 1 then verify","ts":%d}`, turnAt.UnixMilli()),
			fmt.Sprintf(`{"type":"tool","id":"rep-unclosed","title":"Bash","kind":"execute","input":"collie report --done \"phase 1\"","status":"in_progress","ts":%d}`, t0.UnixMilli()),
			fmt.Sprintf(`{"type":"tool","id":"bash-after","title":"Bash","kind":"execute","input":"go test ./...","status":"completed","output":"ok","ts":%d}`, t0.Add(800*time.Millisecond).UnixMilli()),
			fmt.Sprintf(`{"type":"turn_end","status":"done","ts":%d}`, t0.Add(6*time.Second).UnixMilli()),
		} {
			trRepThenBash.acpLine([]byte(line))
		}
		if !transcriptHasPostReportWorkWithTurnState(trRepThenBash.view(), t0, turnAt, trRepThenBash.turnEndClean) {
			t.Fatalf("real post-report Bash tool after ACP unclosed collie report MUST still trigger even after turn_end")
		}

		// 6) Genuine tool started AFTER collie report MUST ALWAYS wake (both before and after turn_end).
		trPost := newTranscript("", "acp")
		for _, line := range []string{
			fmt.Sprintf(`{"type":"user","text":"phase 1 then 2","ts":%d}`, turnAt.UnixMilli()),
			fmt.Sprintf(`{"type":"tool","id":"rep","title":"Bash","kind":"execute","input":"collie report --done \"phase 1\"","status":"completed","ts":%d}`, t0.UnixMilli()),
			fmt.Sprintf(`{"type":"tool","id":"after","title":"Edit","kind":"edit","input":"main.go","status":"in_progress","ts":%d}`, t0.Add(2*time.Second).UnixMilli()),
		} {
			trPost.acpLine([]byte(line))
		}
		if !transcriptHasPostReportWorkWithTurnState(trPost.view(), t0, turnAt, trPost.turnEndClean) {
			t.Fatalf("genuine post-report running tool must return true before turn_end")
		}
		trPost.acpLine([]byte(fmt.Sprintf(`{"type":"turn_end","status":"done","ts":%d}`, t0.Add(3*time.Second).UnixMilli())))
		if !transcriptHasPostReportWorkWithTurnState(trPost.view(), t0, turnAt, trPost.turnEndClean) {
			t.Fatalf("genuine post-report tool must still return true after turn_end")
		}
	})

	t.Run("end-to-end workerSettled suppresses duplicate wake for ACP pre-report shadow and wakes on real post-report tool", func(t *testing.T) {
		t.Parallel()
		t0 := time.Date(2027, 1, 1, 12, 30, 0, 0, time.UTC)
		turnAt := t0.Add(-30 * time.Second)

		_, sp, _ := newWorkerErrTestEnv(t, []workerErrMockPane{
			{name: "wk-acp-clean", paneID: "w1:p1", wsID: "w1", kind: "doubao", status: "idle", session: "sess-acp-clean", screen: "❯ "},
			{name: "wk-acp-post", paneID: "w2:p1", wsID: "w2", kind: "doubao", status: "idle", session: "sess-acp-post", screen: "❯ "},
		})
		t.Cleanup(sp.cancelAllWorkerOneShotRetires)
		sp.nowFn = func() time.Time { return t0.Add(10 * time.Second) }

		// Worker 1: early running shadow + completed edit + report --done + clean turn_end -> must settle quietly.
		writeACPTestTranscript(t, sp, "doubao", "sess-acp-clean", "w1:p1", []map[string]any{
			{"type": "user", "text": "audit module", "ts": turnAt.UnixMilli()},
			{"type": "tool", "id": "shadow-1", "title": "Read", "kind": "read", "status": "in_progress", "ts": t0.Add(-15 * time.Second).UnixMilli()},
			{"type": "tool", "id": "ed-1", "title": "Edit", "kind": "edit", "status": "completed", "output": "edited", "ts": t0.Add(-5 * time.Second).UnixMilli()},
			{"type": "tool", "id": "rep-1", "title": "Bash", "kind": "execute", "input": `collie report --done "audit ok"`, "status": "completed", "output": "reported", "ts": t0.Add(-100 * time.Millisecond).UnixMilli()},
			{"type": "assistant", "text": "Audit complete.", "ts": t0.Add(7 * time.Second).UnixMilli()},
			{"type": "turn_end", "status": "done", "ts": t0.Add(8 * time.Second).UnixMilli()},
		})
		sp.mu.Lock()
		w1 := &Worker{
			Name: "wk-acp-clean", Kind: "doubao", Cwd: sp.dir, Thread: mainThread,
			PaneID: "w1:p1", WorkspaceID: "w1", Session: "sess-acp-clean",
			CreatedBy: routerName, CreatedAt: turnAt, Status: workerStatusWorking,
			ReportAt: t0, ReportDoneAt: t0, LastReport: "audit ok",
		}
		sp.st.Workers[w1.Name] = w1
		sp.initWorkerRetryMapsLocked()
		sp.workerReportState = map[string]workerReportTrack{
			w1.Name: {reportAt: t0, turnAt: turnAt, paneID: w1.PaneID, oneShotDone: true},
		}
		sp.workerTurnAt[w1.Name] = turnAt
		obs1 := sp.observeWorkerLocked(w1)
		sp.mu.Unlock()

		sp.workerSettled(context.Background(), tickFinishedWorker{worker: obs1, settledStatus: workerStatusIdle})
		sp.mu.Lock()
		if w1.Status != workerStatusDone {
			sp.mu.Unlock()
			t.Fatalf("wk-acp-clean status = %q, want done", w1.Status)
		}
		for _, tr := range sp.st.Triggers {
			if tr != nil && tr.From == w1.Name {
				sp.mu.Unlock()
				t.Fatalf("wk-acp-clean must NOT emit duplicate turn-end wake, got %+v", tr)
			}
		}
		sp.mu.Unlock()

		// Worker 2: report --done followed by real post-report Edit tool -> MUST still wake Router.
		writeACPTestTranscript(t, sp, "doubao", "sess-acp-post", "w2:p1", []map[string]any{
			{"type": "user", "text": "two phases", "ts": turnAt.UnixMilli()},
			{"type": "tool", "id": "rep-2", "title": "Bash", "kind": "execute", "input": `collie report --done "phase 1"`, "status": "completed", "ts": t0.UnixMilli()},
			{"type": "tool", "id": "edit-after", "title": "Edit", "kind": "edit", "input": "extra.go", "status": "in_progress", "ts": t0.Add(2 * time.Second).UnixMilli()},
			{"type": "turn_end", "status": "done", "ts": t0.Add(3 * time.Second).UnixMilli()},
		})
		sp.mu.Lock()
		w2 := &Worker{
			Name: "wk-acp-post", Kind: "doubao", Cwd: sp.dir, Thread: mainThread,
			PaneID: "w2:p1", WorkspaceID: "w2", Session: "sess-acp-post",
			CreatedBy: routerName, CreatedAt: turnAt, Status: workerStatusWorking,
			ReportAt: t0, ReportDoneAt: t0, LastReport: "phase 1",
		}
		sp.st.Workers[w2.Name] = w2
		sp.workerTurnAt[w2.Name] = turnAt
		sp.workerReportState[w2.Name] = workerReportTrack{reportAt: t0, turnAt: turnAt, paneID: w2.PaneID, oneShotDone: true}
		obs2 := sp.observeWorkerLocked(w2)
		sp.mu.Unlock()

		sp.workerSettled(context.Background(), tickFinishedWorker{worker: obs2, settledStatus: workerStatusIdle})
		sp.mu.Lock()
		woke := false
		for _, tr := range sp.st.Triggers {
			if tr != nil && tr.From == w2.Name && tr.Meta[triggerMetaKind] == workerTriggerTurn {
				woke = true
			}
		}
		sp.mu.Unlock()
		if !woke {
			t.Fatalf("wk-acp-post with genuine post-report tool MUST wake router")
		}
	})
}

func TestWorkerErrorBareBudgetRegexAndCleanLocalTranscriptTrust(t *testing.T) {
	t.Parallel()

	t.Run("bare wrapped budget exhausted continuations are rejected while anchored 402 and quota errors still fail fast", func(t *testing.T) {
		t.Parallel()

		benignWrappedLines := []string{
			"budget exhausted 停止。",
			"budget exhausted.",
			"budget exceeded 导致中断。",
			"monthly budget exhausted 停止。",
			"out of budget 情况说明。",
			"已核查上一个 worker 并非因为 HTTP 402 或\nbudget exhausted 停止。",
		}
		for _, s := range benignWrappedLines {
			first := firstLine(s)
			if workerSummaryLeadRe.MatchString(first) {
				t.Errorf("workerSummaryLeadRe(%q) = true, want false", first)
			}
			if got := workerSummaryError(s); got != "" {
				t.Errorf("workerSummaryError(%q) = %q, want empty", s, got)
			}
			if got := agentStopLine(s+"\n❯ \n", ""); got != "" {
				t.Errorf("agentStopLine(%q) = %q, want empty", s, got)
			}
			if got := deathReason(s); got != "" {
				t.Errorf("deathReason(%q) = %q, want empty", s, got)
			}
		}

		realQuotaErrors := []string{
			`API Error: 402 {"type":"error","error":{"type":"budget_error","message":"Budget exhausted"}}`,
			"API Error: 402 Payment Required",
			"unexpected status 402 Payment Required",
			"HTTP 402 Payment Required",
			"402 Payment Required",
			"Error: budget exhausted",
			"⚠ budget exhausted",
			"■ budget exhausted",
			"Your monthly budget has been exhausted",
			"Your budget has been exhausted",
			"Exceeded your monthly budget",
		}
		for _, msg := range realQuotaErrors {
			gotSum := workerSummaryError(msg)
			if gotSum == "" {
				t.Errorf("workerSummaryError(%q) = empty, want match", msg)
				continue
			}
			info := classifyWorkerAPIError(gotSum)
			if info.Retryable || info.Kind != engineFailQuota {
				t.Errorf("classifyWorkerAPIError(%q) = %+v, want non-retryable quota", msg, info)
			}
			if gotStop := agentStopLine(msg+"\n❯ \n", ""); gotStop == "" {
				t.Errorf("agentStopLine(%q) = empty, want match", msg)
			}
		}
	})

	t.Run("clean local structured transcript after report --done is trusted over wrapped PTY prose while real 402 still fast-fails", func(t *testing.T) {
		t.Parallel()
		t0 := time.Date(2027, 1, 1, 13, 0, 0, 0, time.UTC)
		turnAt := t0.Add(-30 * time.Second)

		// Wrapped PTY screen where BOTH "HTTP 402 或" and "budget exhausted 停止。" landed at column 0.
		wrappedProseScreen := strings.Join([]string{
			"⏺ 已核查上一个 worker 并非因为",
			"HTTP 402 或",
			"budget exhausted 停止。",
			"❯ ",
		}, "\n")
		real402Screen := strings.Join([]string{
			"⎿  API Error: 402 Payment Required",
			"❯ ",
		}, "\n")

		projDir := t.TempDir()
		_, sp, _ := newWorkerErrTestEnv(t, []workerErrMockPane{
			{name: "wk-clean-tx", paneID: "w1:p1", wsID: "w1", kind: "claude", status: "idle", session: "11111111-1111-1111-1111-111111111111", cwd: projDir, screen: wrappedProseScreen},
			{name: "wk-no-tx-402", paneID: "w2:p1", wsID: "w2", kind: "claude", status: "idle", session: "", cwd: projDir, screen: real402Screen},
			{name: "wk-turn2-402", paneID: "w3:p1", wsID: "w3", kind: "claude", status: "idle", session: "22222222-2222-2222-2222-222222222222", cwd: projDir, screen: real402Screen},
			{name: "wk-err-tx-402", paneID: "w4:p1", wsID: "w4", kind: "claude", status: "idle", session: "33333333-3333-3333-3333-333333333333", cwd: projDir, screen: "❯ \n"},
		})
		t.Cleanup(sp.cancelAllWorkerOneShotRetires)
		sp.nowFn = func() time.Time { return t0.Add(2 * time.Second) }

		// 1) Local Claude transcript with clean assistant reply (last.Error==false) after report --done.
		writeClaudeSessionJSONL(t, sp.s.home, projDir, "11111111-1111-1111-1111-111111111111", []string{
			fmt.Sprintf(`{"type":"user","cwd":%q,"timestamp":%q,"message":{"content":"check previous stop cause"}}`, projDir, turnAt.Format(time.RFC3339)),
			fmt.Sprintf(`{"type":"assistant","cwd":%q,"timestamp":%q,"message":{"id":"m-clean","stop_reason":"end_turn","content":[{"type":"text","text":"已核查上一个 worker 并非因为 HTTP 402 或 budget exhausted 停止。"}]}}`, projDir, t0.Format(time.RFC3339)),
		})
		sp.mu.Lock()
		wClean := &Worker{
			Name: "wk-clean-tx", Kind: "claude", Cwd: projDir, Thread: mainThread,
			PaneID: "w1:p1", WorkspaceID: "w1", Session: "11111111-1111-1111-1111-111111111111",
			CreatedBy: routerName, CreatedAt: turnAt, Status: workerStatusWorking,
			ReportAt: t0, ReportDoneAt: t0, LastReport: "verified clean",
		}
		sp.st.Workers[wClean.Name] = wClean
		sp.initWorkerRetryMapsLocked()
		sp.workerReportState = map[string]workerReportTrack{
			wClean.Name: {reportAt: t0, turnAt: turnAt, paneID: wClean.PaneID, oneShotDone: true},
		}
		sp.workerTurnAt[wClean.Name] = turnAt
		obsClean := sp.observeWorkerLocked(wClean)
		sp.mu.Unlock()

		// Stale-working detector must trust clean local transcript over wrapped PTY prose.
		if info, ok := sp.detectWorkerStaleAPIError(context.Background(), wClean, wrappedProseScreen, "Claude Code"); ok {
			t.Fatalf("detectWorkerStaleAPIError falsely flagged clean local transcript: %+v", info)
		}
		// workerSettled must settle cleanly to done (never status=error).
		sp.workerSettled(context.Background(), tickFinishedWorker{worker: obsClean, settledStatus: workerStatusIdle})
		sp.mu.Lock()
		if wClean.Status != workerStatusDone || wClean.LastError != "" {
			st, le := wClean.Status, wClean.LastError
			sp.mu.Unlock()
			t.Fatalf("wk-clean-tx after settle = (status=%q err=%q), want done and empty error", st, le)
		}
		sp.mu.Unlock()

		// 2) Zero regression: worker with NO transcript hitting real PTY 402 still fast-fails with 0 retries.
		sp.mu.Lock()
		wNoTx := &Worker{
			Name: "wk-no-tx-402", Kind: "claude", Cwd: projDir, Thread: mainThread,
			PaneID: "w2:p1", WorkspaceID: "w2", CreatedBy: routerName, CreatedAt: turnAt,
			Status: workerStatusWorking,
		}
		sp.st.Workers[wNoTx.Name] = wNoTx
		sp.workerTurnAt[wNoTx.Name] = turnAt
		obsNoTx := sp.observeWorkerLocked(wNoTx)
		sp.mu.Unlock()

		if info, ok := sp.detectWorkerStaleAPIError(context.Background(), wNoTx, real402Screen, "Claude Code"); !ok || info.Retryable || info.Kind != engineFailQuota {
			t.Fatalf("no-transcript real 402 stale check = (%+v, %v), want non-retryable quota", info, ok)
		}
		sp.workerSettled(context.Background(), tickFinishedWorker{worker: obsNoTx, settledStatus: workerStatusIdle})
		sp.mu.Lock()
		if wNoTx.Status != workerStatusError || wNoTx.RetryCount != 0 {
			st, rc := wNoTx.Status, wNoTx.RetryCount
			sp.mu.Unlock()
			t.Fatalf("no-transcript real 402 settle = (status=%q retries=%d), want error with 0 retries", st, rc)
		}
		sp.mu.Unlock()

		// 3) Zero regression: clean Turn 1 followed by Turn 2 user turn that crashes on PTY 402 still fast-fails.
		writeClaudeSessionJSONL(t, sp.s.home, projDir, "22222222-2222-2222-2222-222222222222", []string{
			fmt.Sprintf(`{"type":"user","cwd":%q,"timestamp":%q,"message":{"content":"turn 1"}}`, projDir, turnAt.Add(-time.Minute).Format(time.RFC3339)),
			fmt.Sprintf(`{"type":"assistant","cwd":%q,"timestamp":%q,"message":{"id":"m-t1","stop_reason":"end_turn","content":[{"type":"text","text":"Turn 1 done."}]}}`, projDir, turnAt.Add(-30*time.Second).Format(time.RFC3339)),
			fmt.Sprintf(`{"type":"user","cwd":%q,"timestamp":%q,"message":{"content":"turn 2"}}`, projDir, turnAt.Format(time.RFC3339)),
		})
		sp.mu.Lock()
		wTurn2 := &Worker{
			Name: "wk-turn2-402", Kind: "claude", Cwd: projDir, Thread: mainThread,
			PaneID: "w3:p1", WorkspaceID: "w3", Session: "22222222-2222-2222-2222-222222222222",
			CreatedBy: routerName, CreatedAt: turnAt.Add(-time.Minute), Status: workerStatusWorking,
		}
		sp.st.Workers[wTurn2.Name] = wTurn2
		sp.workerTurnAt[wTurn2.Name] = turnAt
		obsTurn2 := sp.observeWorkerLocked(wTurn2)
		sp.mu.Unlock()

		if info, ok := sp.detectWorkerStaleAPIError(context.Background(), wTurn2, real402Screen, "Claude Code"); !ok || info.Retryable || info.Kind != engineFailQuota {
			t.Fatalf("turn 2 real 402 stale check = (%+v, %v), want non-retryable quota", info, ok)
		}
		sp.workerSettled(context.Background(), tickFinishedWorker{worker: obsTurn2, settledStatus: workerStatusIdle})
		sp.mu.Lock()
		if wTurn2.Status != workerStatusError || wTurn2.RetryCount != 0 {
			st, rc := wTurn2.Status, wTurn2.RetryCount
			sp.mu.Unlock()
			t.Fatalf("turn 2 real 402 settle = (status=%q retries=%d), want error with 0 retries", st, rc)
		}
		sp.mu.Unlock()

		// 4) Zero regression: structured transcript error (isApiErrorMessage:true) fast-fails even on plain idle screen.
		writeClaudeSessionJSONL(t, sp.s.home, projDir, "33333333-3333-3333-3333-333333333333", []string{
			fmt.Sprintf(`{"type":"user","cwd":%q,"timestamp":%q,"message":{"content":"work"}}`, projDir, turnAt.Format(time.RFC3339)),
			fmt.Sprintf(`{"type":"assistant","isApiErrorMessage":true,"cwd":%q,"timestamp":%q,"message":{"id":"m-err","content":[{"type":"text","text":"API Error: 402 Budget exhausted"}]}}`, projDir, t0.Format(time.RFC3339)),
		})
		sp.mu.Lock()
		wErrTx := &Worker{
			Name: "wk-err-tx-402", Kind: "claude", Cwd: projDir, Thread: mainThread,
			PaneID: "w4:p1", WorkspaceID: "w4", Session: "33333333-3333-3333-3333-333333333333",
			CreatedBy: routerName, CreatedAt: turnAt, Status: workerStatusWorking,
		}
		sp.st.Workers[wErrTx.Name] = wErrTx
		sp.workerTurnAt[wErrTx.Name] = turnAt
		sp.mu.Unlock()

		if info, ok := sp.detectWorkerStaleAPIError(context.Background(), wErrTx, "❯ \n", "Claude Code"); !ok || info.Retryable || info.Kind != engineFailQuota {
			t.Fatalf("structured isApiErrorMessage=true 402 = (%+v, %v), want non-retryable quota", info, ok)
		}
	})

	t.Run("workerTranscriptTailIsClean enforces turnEnded, user anchor, StartedAt>0, baseline proof, and cleanTurn never swallows explicit PTY 402/banner/AuthWall", func(t *testing.T) {
		t.Parallel()
		t0 := time.Date(2027, 1, 1, 14, 0, 0, 0, time.UTC)
		turnAt := t0.Add(-20 * time.Second)
		retryAt := t0.Add(-10 * time.Second)
		emptyBase := workerTurnBaseline{}
		authOpts := cliAuthDetectOptions{}

		// 1) No user line -> must return false even when turnEnded=true.
		orphanMsgs := []*Message{
			{Kind: "assistant", Text: "Done.", StartedAt: t0.UnixMilli()},
		}
		if ok, _ := workerTranscriptTailIsClean(orphanMsgs, emptyBase, turnAt, time.Time{}, t0, true, false, true, authOpts); ok {
			t.Fatalf("transcript without user line must NOT be treated as clean")
		}

		// 2) Unclosed turn (!turnEnded) -> must return false.
		validMsgs := []*Message{
			{Kind: "user", Text: "check", StartedAt: turnAt.UnixMilli()},
			{Kind: "assistant", Text: "All good.", StartedAt: t0.UnixMilli()},
		}
		if ok, _ := workerTranscriptTailIsClean(validMsgs, emptyBase, turnAt, time.Time{}, t0, true, false, false, authOpts); ok {
			t.Fatalf("unclosed turn (!turnEnded) must NOT be treated as clean")
		}

		// 3) Cursor timeless transcript (StartedAt==0) must NOT bypass turnAt, retrySentAt, or !base.active().
		cursorMsgs := []*Message{
			{Kind: "user", Text: "check", StartedAt: 0},
			{Kind: "assistant", Text: "All good.", StartedAt: 0},
		}
		if ok, _ := workerTranscriptTailIsClean(cursorMsgs, emptyBase, turnAt, time.Time{}, t0, true, false, true, authOpts); ok {
			t.Fatalf("Cursor StartedAt==0 with non-zero turnAt must fail closed")
		}
		if ok, _ := workerTranscriptTailIsClean(cursorMsgs, emptyBase, time.Time{}, retryAt, t0, true, false, true, authOpts); ok {
			t.Fatalf("Cursor StartedAt==0 with non-zero retrySentAt must fail closed")
		}
		if ok, _ := workerTranscriptTailIsClean(cursorMsgs, emptyBase, time.Time{}, time.Time{}, time.Time{}, false, false, true, authOpts); ok {
			t.Fatalf("Cursor StartedAt==0 with inactive baseline must fail closed")
		}

		// 4) !base.active() without turnAt or reportDone anchor must NOT blindly return true.
		if ok, _ := workerTranscriptTailIsClean(validMsgs, emptyBase, time.Time{}, time.Time{}, time.Time{}, false, false, true, authOpts); ok {
			t.Fatalf("!base.active() without turnAt/reportDone proof must NOT return true")
		}

		// 5) reportDone branch when base.active() && !fresh must NOT trust an old turn's tail.
		staleBase := workerTurnBaseline{
			deliveredAt:     t0.Add(-5 * time.Second),
			lastAssistantAt: t0.Add(-2 * time.Minute).UnixMilli(),
			msgCount:        2,
		}
		oldTailMsgs := []*Message{
			{Kind: "user", Text: "old turn", StartedAt: t0.Add(-3 * time.Minute).UnixMilli()},
			{Kind: "assistant", Text: "old reply", StartedAt: t0.Add(-2 * time.Minute).UnixMilli()},
		}
		if ok, _ := workerTranscriptTailIsClean(oldTailMsgs, staleBase, t0.Add(-5*time.Second), time.Time{}, t0, true, false, true, authOpts); ok {
			t.Fatalf("reportDone with stale Turn 1 tail (!fresh) must NOT be treated as clean")
		}
		// Genuine waiting-beat reply absorbed into base at t0+500ms DOES pass.
		waitingBeatBase := workerTurnBaseline{
			deliveredAt:     turnAt,
			lastAssistantAt: t0.Add(500 * time.Millisecond).UnixMilli(),
			msgCount:        2,
		}
		waitingBeatMsgs := []*Message{
			{Kind: "user", Text: "current turn", StartedAt: turnAt.UnixMilli()},
			{Kind: "assistant", Text: "current reply", StartedAt: t0.Add(500 * time.Millisecond).UnixMilli()},
		}
		if ok, _ := workerTranscriptTailIsClean(waitingBeatMsgs, waitingBeatBase, turnAt, time.Time{}, t0, true, false, true, authOpts); !ok {
			t.Fatalf("genuine waiting-beat reply tied to reportAt must pass clean check")
		}

		// 6) Critical P0: Even when cleanTurn==true, explicit PTY 402, ⚠/■ error banners,
		//    and CLI AuthWall MUST NEVER be skipped in detectWorkerStaleAPIError or workerSettled!
		projDir := t.TempDir()
		explicitCases := []struct {
			name      string
			worker    string
			pane      string
			ws        string
			sid       string
			screen    string
			wantQuota bool
		}{
			{
				name:      "explicit claude 402 banner under cleanTurn",
				worker:    "wk-c-402",
				pane:      "wc1:p1",
				ws:        "wc1",
				sid:       "44444444-4444-4444-4444-444444444441",
				screen:    "⏺ Checked previous task.\n⎿  API Error: 402 Payment Required\n❯ \n",
				wantQuota: true,
			},
			{
				name:      "explicit warning 402 banner under cleanTurn",
				worker:    "wk-c-warn",
				pane:      "wc2:p1",
				ws:        "wc2",
				sid:       "44444444-4444-4444-4444-444444444442",
				screen:    "⏺ Checked previous task.\n⚠ API Error: 402 Budget exhausted\n❯ \n",
				wantQuota: true,
			},
			{
				name:      "explicit codex square 402 banner under cleanTurn",
				worker:    "wk-c-sq",
				pane:      "wc3:p1",
				ws:        "wc3",
				sid:       "44444444-4444-4444-4444-444444444443",
				screen:    "⏺ Checked previous task.\n■ 402 Payment Required\n❯ \n",
				wantQuota: true,
			},
			{
				name:      "explicit CLI AuthWall under cleanTurn",
				worker:    "wk-c-auth",
				pane:      "wc4:p1",
				ws:        "wc4",
				sid:       "44444444-4444-4444-4444-444444444444",
				screen:    "Select login method:\n❯ 1. Claude account with subscription\n  2. Anthropic Console account\n",
				wantQuota: false,
			},
		}
		panes := make([]workerErrMockPane, 0, len(explicitCases))
		for _, tc := range explicitCases {
			panes = append(panes, workerErrMockPane{
				name: tc.worker, paneID: tc.pane, wsID: tc.ws, kind: "claude",
				status: "idle", session: tc.sid, cwd: projDir, screen: tc.screen,
			})
		}
		_, sp, _ := newWorkerErrTestEnv(t, panes)
		t.Cleanup(sp.cancelAllWorkerOneShotRetires)
		sp.nowFn = func() time.Time { return t0.Add(2 * time.Second) }

		for _, tc := range explicitCases {
			writeClaudeSessionJSONL(t, sp.s.home, projDir, tc.sid, []string{
				fmt.Sprintf(`{"type":"user","cwd":%q,"timestamp":%q,"message":{"content":"do check"}}`, projDir, turnAt.Format(time.RFC3339)),
				fmt.Sprintf(`{"type":"assistant","cwd":%q,"timestamp":%q,"message":{"id":"m-ok","stop_reason":"end_turn","content":[{"type":"text","text":"Checked previous task."}]}}`, projDir, t0.Format(time.RFC3339)),
			})
			sp.mu.Lock()
			w := &Worker{
				Name: tc.worker, Kind: "claude", Cwd: projDir, Thread: mainThread,
				PaneID: tc.pane, WorkspaceID: tc.ws, Session: tc.sid,
				CreatedBy: routerName, CreatedAt: turnAt, Status: workerStatusWorking,
				ReportAt: t0, ReportDoneAt: t0, LastReport: "done",
			}
			sp.st.Workers[w.Name] = w
			sp.initWorkerRetryMapsLocked()
			if sp.workerReportState == nil {
				sp.workerReportState = map[string]workerReportTrack{}
			}
			sp.workerReportState[w.Name] = workerReportTrack{reportAt: t0, turnAt: turnAt, paneID: w.PaneID, oneShotDone: true}
			sp.workerTurnAt[w.Name] = turnAt
			obs := sp.observeWorkerLocked(w)
			sp.mu.Unlock()

			// Sanity check: confirm cleanTurn is indeed true for this worker's transcript.
			_, _, cleanTurn, _ := sp.inspectLocalWorkerTranscriptError(w, false)
			if !cleanTurn {
				t.Fatalf("%s: expected cleanTurn=true in test setup", tc.name)
			}

			// 1) Stale-working check MUST still detect the explicit PTY error / AuthWall.
			if tc.wantQuota {
				info, ok := sp.detectWorkerStaleAPIError(context.Background(), w, tc.screen, "Claude Code")
				if !ok || info.Retryable || info.Kind != engineFailQuota {
					t.Fatalf("%s: detectWorkerStaleAPIError = (%+v, %v), want non-retryable quota", tc.name, info, ok)
				}
			} else {
				info, ok := sp.detectWorkerStaleAPIError(context.Background(), w, tc.screen, "Claude Code")
				if !ok || info.Retryable {
					t.Fatalf("%s: detectWorkerStaleAPIError = (%+v, %v), want non-retryable AuthWall", tc.name, info, ok)
				}
			}

			// 2) workerSettled MUST still catch the explicit PTY error / AuthWall (never swallow it).
			sp.workerSettled(context.Background(), tickFinishedWorker{worker: obs, settledStatus: workerStatusIdle})
			sp.mu.Lock()
			st, rc := w.Status, w.RetryCount
			sp.mu.Unlock()
			if st != workerStatusError || rc != 0 {
				t.Fatalf("%s: workerSettled = (status=%q retries=%d), want error with 0 retries", tc.name, st, rc)
			}
		}
	})
}

func TestApprovalForgeCommentMultiTargetPerItemRedemption(t *testing.T) {
	t.Parallel()

	t.Run("CLI and API validate explicit forge_comment multi-targets fail-closed with zero wildcards", func(t *testing.T) {
		t.Parallel()

		// Repeated --approval-target normalizes and deduplicates.
		body, err := parseReply([]string{
			"--opt", "Post comments", "--opt", "Cancel",
			"--approval-action", "forge_comment",
			"--approval-target", "github:Org/App.git#1",
			"--approval-target", "myforge:Group/Sub/Repo!2",
			"--approval-target", "github:org/app#1",
			"Approve batch review comments?",
		}, nil, true)
		if err != nil {
			t.Fatalf("parseReply repeated forge_comment targets failed: %v", err)
		}
		if got := body["approval_target"]; got != "github:org/app#1;myforge:group/sub/repo#2" {
			t.Fatalf("normalized repeated approval_target = %q, want canonical deduped list", got)
		}

		// Semicolon-separated --approval-target normalizes cleanly.
		bodySemi, err := parseReply([]string{
			"--opt", "Post comments", "--opt", "Cancel",
			"--approval-action", "forge_comment",
			"--approval-target", "github:org/app#10 ; github:org/app#11",
			"Approve batch review comments?",
		}, nil, true)
		if err != nil {
			t.Fatalf("parseReply semicolon forge_comment targets failed: %v", err)
		}
		if got := bodySemi["approval_target"]; got != "github:org/app#10;github:org/app#11" {
			t.Fatalf("normalized semicolon approval_target = %q", got)
		}

		// Fail-closed rejection cases: wildcards, empty segments, malformed threads, and non-forge multi-target.
		badCLIArgs := [][]string{
			{"--opt", "Post", "--opt", "Cancel", "--approval-action", "forge_comment", "--approval-target", "github:org/app#*", "body"},
			{"--opt", "Post", "--opt", "Cancel", "--approval-action", "forge_comment", "--approval-target", "*", "body"},
			{"--opt", "Post", "--opt", "Cancel", "--approval-action", "forge_comment", "--approval-target", "github:org/app#1;github:org/app#*", "body"},
			{"--opt", "Post", "--opt", "Cancel", "--approval-action", "forge_comment", "--approval-target", "github:org/app#1;bad-target", "body"},
			{"--opt", "Post", "--opt", "Cancel", "--approval-action", "forge_comment", "--approval-target", "github:org/app#1;", "body"},
			{"--opt", "Post", "--opt", "Cancel", "--approval-action", "forge_comment", "--approval-target", ";github:org/app#1", "body"},
			{"--opt", "Post", "--opt", "Cancel", "--approval-action", "forge_comment", "--approval-target", "github:org/app#1;github:org/app#0", "body"},
			{"--opt", "Post", "--opt", "Cancel", "--approval-action", "forge_comment", "--approval-target", "github:org/app#1", "--approval-target", "", "body"},
			{"--opt", "Post", "--opt", "Cancel", "--approval-action", "forge_comment", "--approval-target", "", "body"},
			{"--opt", "Post", "--opt", "Cancel", "--approval-action", "forge_comment", "--approval-target", "   ", "body"},
			{"--opt", "Send", "--opt", "Cancel", "--approval-action", "peer_send", "--approval-target", "", "body"},
			{"--opt", "Send", "--opt", "Cancel", "--approval-action", "peer_send", "--approval-target", "peer-a", "--approval-target", "peer-b", "body"},
		}
		for _, args := range badCLIArgs {
			if _, err := parseReply(args, nil, true); err == nil {
				t.Errorf("parseReply(%v) succeeded, want fail-closed error", args)
			}
		}

		// Server-side normalizeApprovalScopeWithTargets also rejects every illegal/empty case fail-closed.
		if _, err := normalizeApprovalScopeWithTargets(approvalActionForgeComment, "github:org/app#1;github:org/*#2", nil, "", nil, []string{"Post", "Cancel"}); err == nil {
			t.Fatalf("normalizeApprovalScopeWithTargets accepted wildcard in multi-target")
		}
		if _, err := normalizeApprovalScopeWithTargets(approvalActionForgeComment, "github:org/app#1", []string{"invalid"}, "", nil, []string{"Post", "Cancel"}); err == nil {
			t.Fatalf("normalizeApprovalScopeWithTargets accepted invalid extra target")
		}
		if _, err := normalizeApprovalScopeWithTargets(approvalActionForgeComment, "", []string{""}, "", nil, []string{"Post", "Cancel"}); err == nil {
			t.Fatalf("normalizeApprovalScopeWithTargets accepted single empty extra target for forge_comment")
		}
		if _, err := normalizeApprovalScopeWithTargets(approvalActionForgeComment, "   ", nil, "", nil, []string{"Post", "Cancel"}); err == nil {
			t.Fatalf("normalizeApprovalScopeWithTargets accepted whitespace-only approval_target for forge_comment")
		}
		if _, err := normalizeApprovalScopeWithTargets(approvalActionPeerSend, "", []string{""}, "", nil, []string{"Send", "Cancel"}); err == nil {
			t.Fatalf("normalizeApprovalScopeWithTargets accepted single empty extra target for peer_send")
		}
		if _, err := normalizeApprovalScopeWithTargets(approvalActionPeerSend, "peer-a", []string{"peer-b"}, "", nil, []string{"Send", "Cancel"}); err == nil {
			t.Fatalf("normalizeApprovalScopeWithTargets accepted multiple targets for peer_send")
		}
	})

	t.Run("end-to-end multi-target per-item redemption, rollback, concurrency, reload persistence, and expiry", func(t *testing.T) {
		t.Parallel()
		hub := newTestPeerHub(t, "forge-multi")

		var (
			mu        sync.Mutex
			failNums  = map[int]bool{}
			blockNum  = 0
			enterCh   chan struct{}
			releaseCh chan struct{}
			posted    = map[int][]string{}
		)
		prov := &stubForgeCommenter{
			stubForgeProvider: stubForgeProvider{name: "mockforge"},
			onComment: func(target ForgeCommentTarget, body string) (ForgeCommentResult, error) {
				mu.Lock()
				shouldBlock := blockNum == target.Number
				ech, rch := enterCh, releaseCh
				shouldFail := failNums[target.Number]
				mu.Unlock()
				if shouldBlock && ech != nil {
					select {
					case ech <- struct{}{}:
					default:
					}
					if rch != nil {
						<-rch
					}
				}
				if shouldFail {
					return ForgeCommentResult{}, errors.New("upstream 502 temporary outage")
				}
				mu.Lock()
				posted[target.Number] = append(posted[target.Number], body)
				mu.Unlock()
				return ForgeCommentResult{Provider: "mockforge", Repo: target.Repo, Number: target.Number, CommentID: fmt.Sprintf("c-%d", target.Number)}, nil
			},
		}
		hub.sup.integrations.Register(newGitForgeAdapter(hub.sup, hub.sup.integrations, prov))
		en := true
		if _, err := hub.sup.integrations.Save("mockforge", SaveRequest{
			Enabled: &en,
			Config:  json.RawMessage(`{"handle_mode":"advise"}`),
		}); err != nil {
			t.Fatalf("enable mockforge: %v", err)
		}

		// Create a 3-target forge_comment approval card via approval_targets (without payload_sha256 so each PR has its own body).
		entryID, _ := createReplyApprovalCard(t, hub, map[string]any{
			"text":             "Approve posting review comments to #1, #2, #3?",
			"options":          []string{"Post all 3", "Cancel"},
			"approval_action":  approvalActionForgeComment,
			"approval_targets": []string{"mockforge:Org/App#1", "mockforge:org/app!2", "mockforge:org/app#3"},
		})
		actRec := activateReplyApprovalCard(t, hub, entryID, "Post all 3")
		if actRec.Target != "mockforge:org/app#1;mockforge:org/app#2;mockforge:org/app#3" {
			t.Fatalf("stored canonical target = %q", actRec.Target)
		}

		// 1) Target outside allowlist (#99) rejected fail-closed without burning token.
		if r, b := hub.doOwner(http.MethodPost, "/api/super/integrations/mockforge/comment", map[string]any{
			"thread":  "mockforge:org/app#99",
			"body":    "unauthorized PR",
			"confirm": actRec.Token,
		}); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"approval_target_mismatch"`) {
			t.Fatalf("out-of-set target expected 403 approval_target_mismatch, got %d %s", r.StatusCode, b)
		}

		// 2) Redeem #1 -> 200 OK; token stays active with used_targets=["mockforge:org/app#1"].
		if r, b := hub.doOwner(http.MethodPost, "/api/super/integrations/mockforge/comment", map[string]any{
			"thread":  "mockforge:org/app#1",
			"body":    "Review for PR #1",
			"confirm": actRec.Token,
		}); r.StatusCode != http.StatusOK {
			t.Fatalf("PR #1 comment expected 200, got %d %s", r.StatusCode, b)
		}
		if rec, _ := hub.sup.approvalStatusForEntry(entryID); rec.Status != approvalStatusActive || !slices.Equal(rec.UsedTargets, []string{"mockforge:org/app#1"}) {
			t.Fatalf("after #1: status=%q used_targets=%v", rec.Status, rec.UsedTargets)
		}

		// 3) Replay #1 immediately AND after simulated SQLite cache reload -> rejected with 403 approval_used.
		if r, b := hub.doOwner(http.MethodPost, "/api/super/integrations/mockforge/comment", map[string]any{
			"thread":  "mockforge:org/app#1",
			"body":    "duplicate PR #1",
			"confirm": actRec.Token,
		}); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"approval_used"`) {
			t.Fatalf("replay #1 expected 403 approval_used, got %d %s", r.StatusCode, b)
		}
		hub.sup.mu.Lock()
		hub.sup.approvalTokens = nil
		hub.sup.approvalLoaded = false
		hub.sup.mu.Unlock()
		if r, b := hub.doOwner(http.MethodPost, "/api/super/integrations/mockforge/comment", map[string]any{
			"thread":  "mockforge:org/app#1",
			"body":    "duplicate PR #1 after reload",
			"confirm": actRec.Token,
		}); r.StatusCode != http.StatusForbidden || !strings.Contains(string(b), `"code":"approval_used"`) {
			t.Fatalf("replay #1 after SQLite reload expected 403 approval_used, got %d %s", r.StatusCode, b)
		}

		// 4) Concurrent duplicate #2 gets 409 approval_in_flight, while distinct #3 succeeds concurrently,
		//    and #2 failing rolls back via Release() so #2 can retry and finalize token to status=used.
		mu.Lock()
		failNums[2] = true
		blockNum = 2
		enterCh = make(chan struct{}, 1)
		releaseCh = make(chan struct{})
		mu.Unlock()

		type httpRes struct {
			code int
			body string
		}
		res2Ch := make(chan httpRes, 1)
		go func() {
			r, b := hub.doOwner(http.MethodPost, "/api/super/integrations/mockforge/comment", map[string]any{
				"thread":  "mockforge:org/app!2",
				"body":    "PR #2 attempt 1",
				"confirm": actRec.Token,
			})
			res2Ch <- httpRes{code: r.StatusCode, body: string(b)}
		}()
		<-enterCh

		// Concurrent duplicate #2 MUST be rejected 409 approval_in_flight.
		if rDup, bDup := hub.doOwner(http.MethodPost, "/api/super/integrations/mockforge/comment", map[string]any{
			"thread":  "mockforge:org/app#2",
			"body":    "PR #2 concurrent dup",
			"confirm": actRec.Token,
		}); rDup.StatusCode != http.StatusConflict || !strings.Contains(string(bDup), `"code":"approval_in_flight"`) {
			t.Fatalf("concurrent duplicate #2 expected 409 approval_in_flight, got %d %s", rDup.StatusCode, bDup)
		}

		// Concurrent distinct #3 MUST succeed while #2 is in-flight.
		if r3, b3 := hub.doOwner(http.MethodPost, "/api/super/integrations/mockforge/comment", map[string]any{
			"thread":  "mockforge:org/app#3",
			"body":    "Review for PR #3",
			"confirm": actRec.Token,
		}); r3.StatusCode != http.StatusOK {
			t.Fatalf("concurrent distinct #3 expected 200, got %d %s", r3.StatusCode, b3)
		}

		// Release #2 to fail -> rolls back lease cleanly; token returns to active with [#1, #3] used.
		close(releaseCh)
		res2 := <-res2Ch
		if res2.code == http.StatusOK {
			t.Fatalf("expected #2 attempt 1 to fail, got 200 %s", res2.body)
		}
		if rec, _ := hub.sup.approvalStatusForEntry(entryID); rec.Status != approvalStatusActive || len(rec.UsedTargets) != 2 {
			t.Fatalf("after #2 rollback: status=%q used_targets=%v", rec.Status, rec.UsedTargets)
		}

		// Retry #2 after outage clears -> succeeds and transitions token to status=used!
		mu.Lock()
		failNums[2] = false
		blockNum = 0
		enterCh = nil
		releaseCh = nil
		mu.Unlock()
		if r2ok, b2ok := hub.doOwner(http.MethodPost, "/api/super/integrations/mockforge/comment", map[string]any{
			"thread":  "mockforge:org/app#2",
			"body":    "Review for PR #2",
			"confirm": actRec.Token,
		}); r2ok.StatusCode != http.StatusOK {
			t.Fatalf("PR #2 retry expected 200, got %d %s", r2ok.StatusCode, b2ok)
		}
		if rec, _ := hub.sup.approvalStatusForEntry(entryID); rec.Status != approvalStatusUsed || len(rec.UsedTargets) != 3 {
			t.Fatalf("after all 3 targets redeemed: status=%q used_targets=%v", rec.Status, rec.UsedTargets)
		}
		var dbStatus, dbUsedTargets string
		if err := hub.sup.db.QueryRow(`SELECT status, used_targets FROM approval_tokens WHERE token = ?`, actRec.Token).Scan(&dbStatus, &dbUsedTargets); err != nil {
			t.Fatalf("query approval_tokens: %v", err)
		}
		if dbStatus != approvalStatusUsed || !strings.Contains(dbUsedTargets, "mockforge:org/app#1") || !strings.Contains(dbUsedTargets, "mockforge:org/app#2") || !strings.Contains(dbUsedTargets, "mockforge:org/app#3") {
			t.Fatalf("SQLite row unexpected: status=%q used_targets=%q", dbStatus, dbUsedTargets)
		}

		// Any further call after full redemption is rejected with 403 approval_used.
		if rDone, bDone := hub.doOwner(http.MethodPost, "/api/super/integrations/mockforge/comment", map[string]any{
			"thread":  "mockforge:org/app#3",
			"body":    "post-exhaustion replay",
			"confirm": actRec.Token,
		}); rDone.StatusCode != http.StatusForbidden || !strings.Contains(string(bDone), `"code":"approval_used"`) {
			t.Fatalf("post-exhaustion replay expected 403 approval_used, got %d %s", rDone.StatusCode, bDone)
		}

		// 5) Partial redemption followed by expiration transitions status to used and rejects remaining targets.
		entryExp, _ := createReplyApprovalCard(t, hub, map[string]any{
			"text":            "Approve #10 and #11?",
			"options":         []string{"Post", "Cancel"},
			"approval_action": approvalActionForgeComment,
			"approval_target": "mockforge:org/app#10;mockforge:org/app#11",
		})
		expRec := activateReplyApprovalCard(t, hub, entryExp, "Post")
		if r10, b10 := hub.doOwner(http.MethodPost, "/api/super/integrations/mockforge/comment", map[string]any{
			"thread":  "mockforge:org/app#10",
			"body":    "PR #10 note",
			"confirm": expRec.Token,
		}); r10.StatusCode != http.StatusOK {
			t.Fatalf("PR #10 expected 200, got %d %s", r10.StatusCode, b10)
		}
		hub.sup.mu.Lock()
		hub.sup.nowFn = func() time.Time { return time.Now().Add(4 * time.Hour) }
		hub.sup.mu.Unlock()
		defer func() {
			hub.sup.mu.Lock()
			hub.sup.nowFn = nil
			hub.sup.mu.Unlock()
		}()
		if r11, b11 := hub.doOwner(http.MethodPost, "/api/super/integrations/mockforge/comment", map[string]any{
			"thread":  "mockforge:org/app#11",
			"body":    "PR #11 expired",
			"confirm": expRec.Token,
		}); r11.StatusCode != http.StatusForbidden || !strings.Contains(string(b11), `"code":"approval_expired"`) {
			t.Fatalf("expired remaining target #11 expected 403 approval_expired, got %d %s", r11.StatusCode, b11)
		}
		if rec, _ := hub.sup.approvalStatusForEntry(entryExp); rec.Status != approvalStatusUsed {
			t.Fatalf("expired partially-used token should settle to status=used, got %+v", rec)
		}

		mu.Lock()
		defer mu.Unlock()
		if len(posted[1]) != 1 || len(posted[2]) != 1 || len(posted[3]) != 1 || len(posted[10]) != 1 || len(posted[11]) != 0 || len(posted[99]) != 0 {
			t.Fatalf("unexpected posted comment counts: %+v", posted)
		}
	})

	t.Run("old SQLite database without used_targets migrates cleanly and preserves legacy single-target rows", func(t *testing.T) {
		t.Parallel()
		dbPath := filepath.Join(t.TempDir(), "legacy-approvals.db")
		db, err := sql.Open("sqlite", dbPath)
		if err != nil {
			t.Fatalf("open sqlite: %v", err)
		}
		defer db.Close()

		// Create a pre-migration approval_tokens table lacking used_targets.
		_, err = db.Exec(`
			CREATE TABLE approval_tokens (
				token            TEXT PRIMARY KEY,
				entry_id         TEXT NOT NULL,
				thread           TEXT NOT NULL DEFAULT '',
				action           TEXT NOT NULL DEFAULT '',
				target           TEXT NOT NULL DEFAULT '',
				payload_sha256   TEXT NOT NULL DEFAULT '',
				session_id       TEXT NOT NULL DEFAULT '',
				pane_id          TEXT NOT NULL DEFAULT '',
				explicit_session INTEGER NOT NULL DEFAULT 0,
				options_json     TEXT NOT NULL DEFAULT '[]',
				approve_opts     TEXT NOT NULL DEFAULT '[]',
				status           TEXT NOT NULL,
				picked_option    TEXT NOT NULL DEFAULT '',
				trigger_id       TEXT NOT NULL DEFAULT '',
				created_at       INTEGER NOT NULL,
				activated_at     INTEGER NOT NULL DEFAULT 0,
				expires_at       INTEGER NOT NULL,
				used_at          INTEGER NOT NULL DEFAULT 0,
				used_action      TEXT NOT NULL DEFAULT '',
				used_target      TEXT NOT NULL DEFAULT ''
			)
		`)
		if err != nil {
			t.Fatalf("create legacy approval_tokens: %v", err)
		}
		now := time.Now().Unix()
		_, err = db.Exec(`
			INSERT INTO approval_tokens(token, entry_id, thread, action, target, status, created_at, activated_at, expires_at)
			VALUES('apv_legacy_single', 'e1', 'chat:main', 'forge_comment', 'github:octo/app#5', 'active', ?, ?, ?)
		`, now-60, now-30, now+3600)
		if err != nil {
			t.Fatalf("insert legacy row: %v", err)
		}
		if err := db.Close(); err != nil {
			t.Fatalf("close legacy db: %v", err)
		}
		migratedDB, err := openDB(dbPath)
		if err != nil {
			t.Fatalf("openDB on legacy db failed: %v", err)
		}
		defer migratedDB.Close()
		if err := migrateDB(migratedDB); err != nil {
			t.Fatalf("idempotent migrateDB failed: %v", err)
		}
		hasCol, err := tableHasColumn(migratedDB, "approval_tokens", "used_targets")
		if err != nil || !hasCol {
			t.Fatalf("expected used_targets column after migration, hasCol=%v err=%v", hasCol, err)
		}
		hasInFlightCol, err := tableHasColumn(migratedDB, "approval_tokens", "in_flight_targets")
		if err != nil || !hasInFlightCol {
			t.Fatalf("expected in_flight_targets column after migration, hasCol=%v err=%v", hasInFlightCol, err)
		}
		rec := loadApprovalTokenByToken(migratedDB, "apv_legacy_single")
		if rec == nil || rec.Target != "github:octo/app#5" || rec.Status != approvalStatusActive || len(rec.UsedTargets) != 0 || len(rec.InFlightTargets) != 0 {
			t.Fatalf("loaded legacy token unexpected: %+v", rec)
		}
	})

	t.Run("non-last multi-target lease persists in_flight_targets in SQLite across reload/restart and strict single-target forge_comment normalizes case and bang", func(t *testing.T) {
		t.Parallel()
		hub := newTestPeerHub(t, "forge-inflight-persist")

		// Reject empty approval_targets:[""] at HTTP /api/super/reply fail-closed.
		if r, b := hub.doOwner(http.MethodPost, "/api/super/reply", map[string]any{
			"text":             "Empty target array",
			"options":          []string{"Post", "Cancel"},
			"approval_action":  approvalActionForgeComment,
			"approval_targets": []string{""},
		}); r.StatusCode != http.StatusBadRequest {
			t.Fatalf("POST /api/super/reply with approval_targets:[\"\"] expected 400, got %d %s", r.StatusCode, b)
		}

		// 1) Multi-target 3-PR card: acquiring lease on #1 (hasRemainingIdle==true, status stays active)
		//    MUST persist in_flight_targets in SQLite so a crash/restart before Commit blocks replay of #1.
		entryMulti, _ := createReplyApprovalCard(t, hub, map[string]any{
			"text":             "Approve #1, #2, #3?",
			"options":          []string{"Post all", "Cancel"},
			"approval_action":  approvalActionForgeComment,
			"approval_targets": []string{"mockforge:org/app#1", "mockforge:org/app#2", "mockforge:org/app#3"},
		})
		multiRec := activateReplyApprovalCard(t, hub, entryMulti, "Post all")

		lease1, err := hub.sup.acquireApprovalLease(multiRec.Token, approvalActionForgeComment, "mockforge:org/app#1")
		if err != nil {
			t.Fatalf("acquireApprovalLease(#1) failed: %v", err)
		}
		// Verify SQLite persists status='active' AND in_flight_targets=["mockforge:org/app#1"].
		var dbStatus, dbInFlight string
		if err := hub.sup.db.QueryRow(`SELECT status, in_flight_targets FROM approval_tokens WHERE token = ?`, multiRec.Token).Scan(&dbStatus, &dbInFlight); err != nil {
			t.Fatalf("read db after #1 lease: %v", err)
		}
		if dbStatus != approvalStatusActive || !strings.Contains(dbInFlight, "mockforge:org/app#1") {
			t.Fatalf("expected DB status=active with persisted in_flight_targets=#1, got status=%q in_flight=%q", dbStatus, dbInFlight)
		}

		// Simulate crash/restart BEFORE Commit by dropping all in-memory approval cache on a fresh reload.
		hub.sup.mu.Lock()
		hub.sup.approvalTokens = nil
		hub.sup.approvalLoaded = false
		hub.sup.mu.Unlock()

		// Replaying #1 after reload MUST fail closed with 409 approval_in_flight / in_flight!
		if err := hub.sup.validateApprovalToken(multiRec.Token, approvalActionForgeComment, "mockforge:org/app#1"); approvalHTTPStatus(err) != http.StatusConflict || approvalErrCode(err) != "approval_in_flight" {
			t.Fatalf("validate #1 after reload expected 409 approval_in_flight, got (%d, %q, %v)", approvalHTTPStatus(err), approvalErrCode(err), err)
		}
		if _, err := hub.sup.acquireApprovalLease(multiRec.Token, approvalActionForgeComment, "mockforge:org/app#1"); approvalHTTPStatus(err) != http.StatusConflict || approvalErrCode(err) != "approval_in_flight" {
			t.Fatalf("re-acquire #1 after reload expected 409 approval_in_flight, got (%d, %q, %v)", approvalHTTPStatus(err), approvalErrCode(err), err)
		}
		if r, b := hub.doOwner(http.MethodPost, "/api/super/approvals/consume", map[string]any{
			"token":  multiRec.Token,
			"action": approvalActionForgeComment,
			"target": "mockforge:org/app#1",
		}); r.StatusCode != http.StatusConflict || !strings.Contains(string(b), `"code":"in_flight"`) {
			t.Fatalf("strict consume #1 after reload expected 409 in_flight, got %d %s", r.StatusCode, b)
		}

		// Unstarted sibling #2 remains usable concurrently after reload.
		lease2, err := hub.sup.acquireApprovalLease(multiRec.Token, approvalActionForgeComment, "mockforge:org/app#2")
		if err != nil {
			t.Fatalf("acquireApprovalLease(#2) after reload failed: %v", err)
		}
		if err := lease2.Commit(); err != nil {
			t.Fatalf("lease2.Commit failed: %v", err)
		}
		// Release #1 clears only #1 from DB in_flight_targets while preserving #2 in used_targets.
		if err := lease1.Release(); err != nil {
			t.Fatalf("lease1.Release failed: %v", err)
		}
		if err := hub.sup.db.QueryRow(`SELECT status, in_flight_targets FROM approval_tokens WHERE token = ?`, multiRec.Token).Scan(&dbStatus, &dbInFlight); err != nil {
			t.Fatalf("read db after #1 release: %v", err)
		}
		if dbStatus != approvalStatusActive || dbInFlight != "[]" {
			t.Fatalf("after #1 release expected active + empty in_flight_targets, got status=%q in_flight=%q", dbStatus, dbInFlight)
		}

		// 2) Single-target forge_comment strict consume normalizes repo case, .git suffix, and '!' vs '#'.
		entrySingle, _ := createReplyApprovalCard(t, hub, map[string]any{
			"text":            "Approve single MR !18?",
			"options":         []string{"Post", "Cancel"},
			"approval_action": approvalActionForgeComment,
			"approval_target": "myforge:Team/Repo!18",
		})
		singleRec := activateReplyApprovalCard(t, hub, entrySingle, "Post")
		if singleRec.Target != "myforge:team/repo#18" {
			t.Fatalf("singleRec.Target = %q, want myforge:team/repo#18", singleRec.Target)
		}
		// Wrong number must still fail with target_mismatch.
		if rBad, bBad := hub.doOwner(http.MethodPost, "/api/super/approvals/consume", map[string]any{
			"token":  singleRec.Token,
			"action": approvalActionForgeComment,
			"target": "myforge:Team/Repo!99",
		}); rBad.StatusCode != http.StatusForbidden || !strings.Contains(string(bBad), `"code":"target_mismatch"`) {
			t.Fatalf("strict consume wrong MR expected 403 target_mismatch, got %d %s", rBad.StatusCode, bBad)
		}
		// Matching MR with uppercase repo, .git suffix, and '!' MUST succeed!
		if rOK, bOK := hub.doOwner(http.MethodPost, "/api/super/approvals/consume", map[string]any{
			"token":  singleRec.Token,
			"action": approvalActionForgeComment,
			"target": "myforge:TEAM/REPO.git!18",
		}); rOK.StatusCode != http.StatusOK {
			t.Fatalf("strict consume single-target with case/.git/! expected 200, got %d %s", rOK.StatusCode, bOK)
		}
		// Replay after consume must return 409 already_used.
		if rRep, bRep := hub.doOwner(http.MethodPost, "/api/super/approvals/consume", map[string]any{
			"token":  singleRec.Token,
			"action": approvalActionForgeComment,
			"target": "myforge:team/repo#18",
		}); rRep.StatusCode != http.StatusConflict || !strings.Contains(string(bRep), `"code":"already_used"`) {
			t.Fatalf("strict consume replay expected 409 already_used, got %d %s", rRep.StatusCode, bRep)
		}
	})
}

func TestRouterScreenAnchoredQuotaAndHealthyPoolMatch(t *testing.T) {
	now := time.Now()
	healthy92Snap := QuotaSnapshot{
		UpdatedAt: now.UTC().Format(time.RFC3339),
		Agents: []AgentQuota{
			{
				Kind:      "agy",
				Status:    "ok",
				UpdatedAt: now.UTC().Format(time.RFC3339),
				Pools: []QuotaPool{
					{Group: "Gemini", Models: []string{"gemini-4-neon-medium"}, Windows: []QuotaWindow{{ID: "5h", RemainingPct: 92}}},
					{Group: "Claude / GPT", Models: []string{"claude-opus-4-6-thinking"}, Windows: []QuotaWindow{{ID: "5h", RemainingPct: 88}}},
				},
			},
		},
	}

	t.Run("router prose paraphrasing sub-worker 402 or quota exhaustion stays clean and never bypasses healthy quota pool", func(t *testing.T) {
		proseLines := []string{
			"本轮已完成汇总：子助手 worker-a 遇到 HTTP 402 Payment Required / budget exhausted 已暂停，其余任务正常。",
			"● 本轮已完成汇总：子助手 worker-a 触发额度已满（API Error: 402 budget exhausted），已等待人工确认。",
			"Worker beta stopped after hitting usage limit reached and quota exceeded on its account.",
			"budget exhausted 停止。",
			"⚠ Warning: worker-a previously hit budget exhausted and was paused.",
			"⚠ Warning: 预算未达到上限，仅常规提醒。",
			"已复核：worker-a 报告 usage limit reached for gemini-4-neon-medium，主路由自身无异常。",
			"本轮总结：子助手汇报 Claude AI usage limit reached / Claude 5-hour limit reached / Gemini weekly limit reached / Your quota has been reached，主路由正常。",
			"● 已核查：子助手反馈 Your quota has been reached，主路由配额健康。",
			"Gemini weekly limit at 67% remaining.",
			"Your quota has not been reached yet.",
		}
		for _, line := range proseLines {
			if isAgentErrLine(line) {
				t.Errorf("isAgentErrLine(%q) = true, want false for narrative prose", line)
			}
			if routerTranscriptAssistantLooksError(line) {
				t.Errorf("routerTranscriptAssistantLooksError(%q) = true, want false for narrative prose", line)
			}
			if isAnchoredHardBudgetOr402Error(line) {
				t.Errorf("isAnchoredHardBudgetOr402Error(%q) = true, want false for unanchored prose", line)
			}
			if quotaErrorMatchesActivePool(healthy92Snap, true, "antigravity", "gemini-4-neon-medium", line, now) {
				t.Errorf("quotaErrorMatchesActivePool(92%% healthy, %q) = true, must NOT short-circuit past healthy snapshot", line)
			}
		}

		// PTY screen fallback (even without local transcript) must NOT false-positive on
		// multi-paragraph closing prose or wrapped bare "budget exhausted" continuation lines.
		ptyProse := "❯ [collie] 1 new event\n" +
			"  #t501 · chat:main · worker_done · from worker-a\n" +
			"  worker-a reported failure\n\n" +
			"● 已完成本轮调度，汇总进展如下：\n" +
			"  1. worker-a 在执行期间因 HTTP 402 Payment Required / budget exhausted 暂停；\n" +
			"  2. 主路由自身状态健康，无需切换模型。\n\n" +
			"补充说明：子助手报错原因为上游账户配额不足（402 Payment Required），触发\n" +
			"budget exhausted 停止。\n" +
			"❯ \n"
		if got := routerScreenError(ptyProse); got != "" {
			t.Fatalf("routerScreenError falsely matched router closing prose: %q", got)
		}

		// End-to-end routerSettled with local structured Antigravity transcript + healthy 92% snapshot:
		// router closing reply summarizing sub-worker 402/quota failure must keep turnClean=true,
		// skip PTY fallback (even if PTY screen shows stale noise), and produce 0 retries, 0 errors,
		// and 0 quota-switch cards.
		srv, sp, mock, _ := newQuotaFallbackTestEnv(t, "API Error: 402 Payment Required\n❯ \n")
		t.Cleanup(sp.cancelRouterRetry)
		seedTestQuotaSnapshot(srv, sp.dir, healthy92Snap, now)

		const pane = "w1:p1"
		sess := "agy-router-prose-clean-1"
		mock.mu.Lock()
		mock.panes[0].session = sess
		mock.mu.Unlock()
		writeAgyTestTranscript(t, srv.home, sess, []map[string]any{
			{"type": "USER_INPUT", "content": "<USER_REQUEST>\n[collie] 1 new event\n\n#t501 · chat:main · worker_done · from worker-a\n  worker-a failed\n</USER_REQUEST>"},
			{"type": "PLANNER_RESPONSE", "content": "已完成本轮调度：子助手 worker-a 遇到 HTTP 402 / budget exhausted（额度已满）已暂停，其余子助手正常，主路由无需切换。"},
		})

		sp.mu.Lock()
		sp.st.Settings.RouterKind = "antigravity"
		sp.st.Settings.RouterModel = "gemini-4-neon-medium"
		sp.setRouterLaunch(routerLaunchOf(sp.st.Settings))
		sp.st.Triggers = []*Trigger{{ID: "t501", Source: "worker_done", Thread: mainThread, Status: "delivered"}}
		sp.routerAskedAt = now.Add(-10 * time.Second)
		sp.routerTurnPane = pane
		sp.routerTurnSession = sess
		sp.routerTurnTriggers = []string{"t501"}
		sp.routerTurnPreUserCnt = 0
		sp.mu.Unlock()

		clean, refusalErr, apiErr := sp.inspectRouterLocalTranscriptTurn("antigravity", sess, pane, sp.routerDir(), 0, []string{"t501"}, now.Add(-10*time.Second))
		if !clean || refusalErr != "" || apiErr != "" {
			t.Fatalf("inspectRouterLocalTranscriptTurn expected clean=true on paraphrased 402 prose, got clean=%v refusal=%q apiErr=%q", clean, refusalErr, apiErr)
		}

		sp.routerSettled(context.Background(), pane)

		sp.mu.Lock()
		retries := sp.routerRetries
		retrying := sp.routerRetrying
		rErr := sp.routerErr
		fb := sp.routerFallbackLocked()
		entries := len(sp.st.Entries)
		handled := !sp.routerHandledTriggers["t501"].IsZero()
		sp.mu.Unlock()

		if retries != 0 || retrying || rErr != nil || entries != 0 || !handled || (fb != nil && (fb.Active || len(fb.ExhaustedKeys) > 0)) {
			t.Fatalf("routerSettled falsely triggered fallback/retry on clean closing prose: retries=%d retrying=%v err=%+v fb=%+v entries=%d handled=%v",
				retries, retrying, rErr, fb, entries, handled)
		}

		// End-to-end routerSettled WITHOUT local transcript (PTY fallback path) on ptyProse:
		// must also stay completely silent with 0 retries, 0 errors, and 0 quota-switch cards.
		srvPTY, spPTY, _, _ := newQuotaFallbackTestEnv(t, ptyProse)
		t.Cleanup(spPTY.cancelRouterRetry)
		seedTestQuotaSnapshot(srvPTY, spPTY.dir, healthy92Snap, now)
		spPTY.mu.Lock()
		spPTY.st.Settings.RouterKind = "antigravity"
		spPTY.st.Settings.RouterModel = "gemini-4-neon-medium"
		spPTY.setRouterLaunch(routerLaunchOf(spPTY.st.Settings))
		spPTY.routerAskedAt = now.Add(-10 * time.Second)
		spPTY.mu.Unlock()
		spPTY.routerSettled(context.Background(), pane)
		spPTY.mu.Lock()
		if spPTY.routerRetries != 0 || spPTY.routerRetrying || spPTY.routerErr != nil || len(spPTY.st.Entries) != 0 {
			t.Fatalf("routerSettled PTY fallback falsely triggered on closing prose: retries=%d retrying=%v err=%+v entries=%d",
				spPTY.routerRetries, spPTY.routerRetrying, spPTY.routerErr, len(spPTY.st.Entries))
		}
		spPTY.mu.Unlock()
	})

	t.Run("real explicit router 402, warning banner, anchored quota banner, and CLI AuthWall still trigger fallback accurately", func(t *testing.T) {
		explicit402Cases := []string{
			`API Error: 402 {"type":"error","error":{"type":"budget_error","message":"Budget exhausted"}}`,
			"⎿  API Error: 402 Payment Required",
			"⚠ API Error: 402 Your account budget has been exhausted",
			"⚠ Warning: (code 402)",
			"⚠ Warning: 预算已耗尽",
			"■ 402 Payment Required",
			"Your monthly budget has been exhausted",
			`{"error":{"code":402,"type":"budget_error","message":"Budget exhausted"}}`,
		}
		for _, line := range explicit402Cases {
			if !isAnchoredHardBudgetOr402Error(line) {
				t.Errorf("isAnchoredHardBudgetOr402Error(%q) = false, want true", line)
			}
			if !quotaErrorMatchesActivePool(healthy92Snap, true, "antigravity", "gemini-4-neon-medium", line, now) {
				t.Errorf("quotaErrorMatchesActivePool(92%% healthy, %q) = false, explicit 402 must still trigger", line)
			}
		}

		explicitErrLines := []string{
			"API Error: 402 Payment Required",
			"⚠ API Error: 402 Your account budget has been exhausted",
			"⚠ Warning: (code 402)",
			"⚠ Warning: 预算已耗尽",
			"■ 402 Payment Required",
			"Gemini quota reached. Resets in 2h.",
			"Claude usage limit reached",
			"Claude AI usage limit reached. Resets at 14:00 UTC.",
			"Claude 5-hour limit reached",
			"Gemini weekly limit reached",
			"Your quota has been reached",
			"You have reached your Google AI Ultra quota limit for Gemini 3.1 Pro.",
			"Select login method:",
		}
		for _, line := range explicitErrLines {
			if !isAgentErrLine(line) {
				t.Errorf("isAgentErrLine(%q) = false, want true for explicit router error", line)
			}
			if !routerTranscriptAssistantLooksError(line) {
				t.Errorf("routerTranscriptAssistantLooksError(%q) = false, want true for explicit router error", line)
			}
			scr := "reply with collie reply if needed.\n" + line + "\n❯ \n"
			if line != "Select login method:" {
				if got := routerScreenError(scr); got == "" {
					t.Errorf("routerScreenError missed explicit line %q", line)
				}
			}
		}

		// End-to-end routerSettled: explicit 402 with ⚠ prefix still triggers quota-switch card
		// with 0 retries even against a healthy 92% cached quota snapshot.
		for _, tc := range []struct {
			name     string
			errLine  string
			wantCode string
			wantCard bool
		}{
			{
				name:     "explicit warn 402 triggers quota-switch card",
				errLine:  "⚠ API Error: 402 Your account budget has been exhausted",
				wantCode: "quota",
				wantCard: true,
			},
			{
				name:     "explicit warn (code 402) triggers quota-switch card",
				errLine:  "⚠ Warning: (code 402)",
				wantCode: "quota",
				wantCard: true,
			},
			{
				name:     "explicit warn Chinese budget exhausted triggers quota-switch card",
				errLine:  "⚠ Warning: 预算已耗尽",
				wantCode: "quota",
				wantCard: true,
			},
			{
				name:     "explicit Gemini weekly limit reached triggers quota-switch card",
				errLine:  "Gemini weekly limit reached",
				wantCode: "quota",
				wantCard: true,
			},
			{
				name:     "explicit block 402 triggers quota-switch card",
				errLine:  "■ 402 Payment Required",
				wantCode: "quota",
				wantCard: true,
			},
			{
				name:     "explicit CLI AuthWall triggers auth error",
				errLine:  "Select login method:\n❯ 1. Claude account with subscription\n  2. Anthropic Console account",
				wantCode: "auth",
				wantCard: false,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				screen := "reply with collie reply if needed.\n" + tc.errLine + "\n❯ \n"
				srv, sp, _, _ := newQuotaFallbackTestEnv(t, screen)
				t.Cleanup(sp.cancelRouterRetry)
				seedTestQuotaSnapshot(srv, sp.dir, healthy92Snap, now)

				sp.mu.Lock()
				sp.st.Settings.RouterKind = "antigravity"
				sp.st.Settings.RouterModel = "gemini-4-neon-medium"
				sp.setRouterLaunch(routerLaunchOf(sp.st.Settings))
				sp.routerAskedAt = now.Add(-10 * time.Second)
				sp.mu.Unlock()

				sp.routerSettled(context.Background(), "w1:p1")

				sp.mu.Lock()
				rErr := sp.routerErr
				retries := sp.routerRetries
				hasQuotaCard := false
				for _, e := range sp.st.Entries {
					if e.Role == "collie" && e.Tone == "quota-switch" {
						hasQuotaCard = true
					}
				}
				sp.mu.Unlock()

				if retries != 0 {
					t.Fatalf("expected 0 retries for %s, got %d", tc.name, retries)
				}
				if rErr == nil || rErr.Code != tc.wantCode {
					t.Fatalf("expected routerErr.Code=%q, got %+v", tc.wantCode, rErr)
				}
				if tc.wantCard && !hasQuotaCard {
					t.Fatalf("expected quota-switch card for %s", tc.name)
				}
			})
		}
	})
}
