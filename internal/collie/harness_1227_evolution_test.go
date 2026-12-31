package collie

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

func TestHarness1227OneShotUnifiedGraceMemGuardAndPostReportCleanup(t *testing.T) {
	resetHistoryForTest(t)

	if defaultWorkerOneShotGrace != 5*time.Minute {
		t.Fatalf("defaultWorkerOneShotGrace = %v, want 5m (300s)", defaultWorkerOneShotGrace)
	}

	newEnv := func(t *testing.T, grace time.Duration) (*Server, *Super, *gcMockNode) {
		t.Helper()
		local := &gcMockNode{}
		srv, sp := newWorkerGCTestEnv(t, local, nil)
		sp.workerOneShotGrace = grace
		stopDrainTimingsMu.Lock()
		stopDrainTimingsOverride[sp] = stopDrainTimings{
			freshWindow: 90 * time.Second,
			maxWait:     200 * time.Millisecond,
			poll:        10 * time.Millisecond,
			idleSettle:  15 * time.Millisecond,
			escSettle:   10 * time.Millisecond,
		}
		stopDrainTimingsMu.Unlock()
		t.Cleanup(func() {
			sp.cancelAllWorkerOneShotRetires()
			stopDrainTimingsMu.Lock()
			delete(stopDrainTimingsOverride, sp)
			stopDrainTimingsMu.Unlock()
		})
		return srv, sp, local
	}

	waitCond := func(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			if cond() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for: %s", desc)
	}

	t.Run("done oneshot releases engine concurrency slot while keeping warm grace window", func(t *testing.T) {
		_, sp, local := newEnv(t, time.Hour)
		t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
		sp.nowFn = func() time.Time { return t0 }

		local.mu.Lock()
		local.panes = append(local.panes, gcMockPane{
			name: "wk-slot-os", paneID: "ws-slot:p1", wsID: "ws-slot", kind: "claude",
			status: "idle", sess: "sess-slot-os", screen: "❯ ",
		})
		local.mu.Unlock()

		sp.mu.Lock()
		sp.st.Settings.EngineMaxConcurrent = map[string]int{"claude": 1}
		w := &Worker{
			Name: "wk-slot-os", Kind: "claude", Cwd: sp.dir, Thread: mainThread,
			PaneID: "ws-slot:p1", WorkspaceID: "ws-slot", Session: "sess-slot-os",
			CreatedBy: routerName, CreatedAt: t0.Add(-time.Minute),
			Status: workerStatusWorking, OneShot: true,
		}
		sp.installWorkerGenerationLocked(w)
		sp.workerTurnAt[w.Name] = t0.Add(-30 * time.Second)
		if got := sp.activeEngineWorkersLocked("claude", ""); got != 1 {
			sp.mu.Unlock()
			t.Fatalf("working oneshot activeEngineWorkersLocked = %d, want 1", got)
		}
		sp.mu.Unlock()

		if err := sp.reportWorkerWithOpts(w.Name, w.PaneID, "done cleanly", true); err != nil {
			t.Fatalf("reportWorkerWithOpts: %v", err)
		}
		sp.testSettleWorker(context.Background(), w, false, workerStatusIdle, false)

		sp.mu.Lock()
		activeSlots := sp.activeEngineWorkersLocked("claude", "")
		armed := sp.workerOneShotRetireArmedLocked(w.Name)
		status := w.Status
		ended := w.Ended
		sp.mu.Unlock()
		if status != workerStatusDone || ended || !armed || activeSlots != 0 {
			t.Fatalf("done oneshot in warm window: status=%q ended=%v armed=%v activeSlots=%d (want done/false/true/0)",
				status, ended, armed, activeSlots)
		}
	})

	t.Run("mem_guard emergency GC immediately skips warm grace for reported oneshot while keeping regular idle worker", func(t *testing.T) {
		_, sp, local := newEnv(t, 2*time.Minute)
		t0 := time.Date(2026, 12, 27, 10, 5, 0, 0, time.UTC)
		curNow := t0
		sp.nowFn = func() time.Time { return curNow }

		local.mu.Lock()
		local.panes = append(local.panes,
			gcMockPane{name: "wk-os-warm", paneID: "w1:p1", wsID: "w1", kind: "claude", status: "idle", sess: "sess-os-warm", screen: "❯ "},
			gcMockPane{name: "wk-regular-warm", paneID: "w2:p1", wsID: "w2", kind: "claude", status: "idle", sess: "sess-reg-warm", screen: "❯ "},
		)
		local.mu.Unlock()

		idleAt := t0
		sp.mu.Lock()
		wkOS := &Worker{
			Name: "wk-os-warm", Kind: "claude", Cwd: sp.dir, Thread: mainThread,
			PaneID: "w1:p1", WorkspaceID: "w1", Session: "sess-os-warm",
			CreatedBy: routerName, CreatedAt: t0.Add(-5 * time.Minute),
			Status: workerStatusDone, IdleSince: &idleAt,
			OneShot: true, ReportAt: t0, LastReport: "finished cleanly",
		}
		sp.installWorkerGenerationLocked(wkOS)
		sp.scheduleWorkerOneShotRetireLocked(wkOS, t0)

		wkReg := &Worker{
			Name: "wk-regular-warm", Kind: "claude", Cwd: sp.dir, Thread: mainThread,
			PaneID: "w2:p1", WorkspaceID: "w2", Session: "sess-reg-warm",
			CreatedBy: routerName, CreatedAt: t0.Add(-5 * time.Minute),
			Status: workerStatusIdle, IdleSince: &idleAt,
			OneShot: false,
		}
		sp.installWorkerGenerationLocked(wkReg)
		if !sp.workerOneShotRetireArmedLocked("wk-os-warm") {
			sp.mu.Unlock()
			t.Fatal("expected wk-os-warm to have armed grace timer before mem_guard sweep")
		}
		sp.mu.Unlock()

		// Only 5s elapsed (well under 2m memWarnIdleLimit and 120s oneshot grace).
		curNow = t0.Add(5 * time.Second)
		live := map[string]liveAgent{
			"wk-os-warm":      {Pane: "w1:p1", Status: "idle", Session: "sess-os-warm"},
			"wk-regular-warm": {Pane: "w2:p1", Status: "idle", Session: "sess-reg-warm"},
		}
		closed := sp.runEmergencyWorkerGCSweep(context.Background(), live, map[string]bool{"": true}, "", memWarnIdleLimit, "宿主机内存告警，紧急无损休眠", curNow)
		if closed != 1 {
			t.Fatalf("emergency GC closed = %d, want 1 (only reported oneshot)", closed)
		}

		sp.mu.Lock()
		osEnded, osSess, osArmed := wkOS.Ended, wkOS.Session, sp.workerOneShotRetireArmedLocked("wk-os-warm")
		regEnded := wkReg.Ended
		sp.mu.Unlock()
		if !osEnded || osSess != "sess-os-warm" || osArmed {
			t.Fatalf("wk-os-warm after mem_guard emergency GC: ended=%v sess=%q armed=%v (want true/sess-os-warm/false)",
				osEnded, osSess, osArmed)
		}
		if regEnded {
			t.Fatal("regular non-oneshot worker idle only 5s must NOT be reaped under Warning (2m limit)")
		}
	})

	t.Run("settling oneshot skips long grace immediately when host is already under mem_guard warning", func(t *testing.T) {
		_, sp, local := newEnv(t, time.Hour)
		t0 := time.Date(2026, 12, 27, 10, 10, 0, 0, time.UTC)
		sp.nowFn = func() time.Time { return t0 }

		// Mark hub machine as Warning (non-stale).
		sp.memGuard.mu.Lock()
		st := sp.memGuard.entryLocked("")
		st.valid = true
		st.level = memLevelWarning
		st.fetchedAt = t0
		sp.memGuard.mu.Unlock()

		local.mu.Lock()
		local.panes = append(local.panes, gcMockPane{
			name: "wk-mem-now", paneID: "ws-mem:p1", wsID: "ws-mem", kind: "claude",
			status: "idle", sess: "sess-mem-now", screen: "❯ ",
		})
		local.mu.Unlock()

		sp.mu.Lock()
		w := &Worker{
			Name: "wk-mem-now", Kind: "claude", Cwd: sp.dir, Thread: mainThread,
			PaneID: "ws-mem:p1", WorkspaceID: "ws-mem", Session: "sess-mem-now",
			CreatedBy: routerName, CreatedAt: t0.Add(-time.Minute),
			Status: workerStatusWorking, OneShot: true,
		}
		sp.installWorkerGenerationLocked(w)
		sp.workerTurnAt[w.Name] = t0.Add(-30 * time.Second)
		sp.mu.Unlock()

		if err := sp.reportWorkerWithOpts(w.Name, w.PaneID, "done under pressure", true); err != nil {
			t.Fatalf("reportWorkerWithOpts: %v", err)
		}
		// Despite 1h grace configured, mem_guard Warning must skip grace and hibernate immediately.
		sp.testSettleWorker(context.Background(), w, false, workerStatusIdle, false)

		waitCond(t, 2*time.Second, "wk-mem-now skipped 1h grace under mem_guard Warning", func() bool {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			cur := sp.st.Workers["wk-mem-now"]
			return cur != nil && cur.Ended && !cur.Hibernating && cur.Session == "sess-mem-now"
		})
	})

	t.Run("post-report cleanup command (txPostReportWorked) resets idle timer and auto-hibernates once steady-state idle", func(t *testing.T) {
		_, sp, local := newEnv(t, 60*time.Millisecond)
		t0 := time.Date(2026, 12, 27, 10, 20, 0, 0, time.UTC)
		var clkMu sync.Mutex
		curNow := t0
		sp.nowFn = func() time.Time { clkMu.Lock(); defer clkMu.Unlock(); return curNow }

		sess := "sess-post-cleanup"
		ws := "ws-post-clean"
		pid := ws + ":p1"
		local.mu.Lock()
		local.panes = append(local.panes, gcMockPane{
			name: "wk-post-clean", paneID: pid, wsID: ws, kind: "doubao",
			status: "idle", sess: sess, screen: "❯ ",
		})
		local.mu.Unlock()

		// Non-oneshot worker submits `collie report --done`, then runs a trailing
		// cleanup command (`rm -f /tmp/scratch`) after reportAt (txPostReportWorked=true).
		writeACPTestTranscript(t, sp, "doubao", sess, pid, []map[string]any{
			{"type": "user", "text": "do task and clean up"},
			{"type": "tool", "id": "tc-rep", "title": "Bash", "kind": "command", "input": `collie report --done "All done"`, "output": `{"ok":true}`, "status": "done"},
			{"type": "tool", "id": "tc-rm", "title": "Bash", "kind": "command", "input": "rm -f /tmp/scratch", "output": "", "status": "done"},
			{"type": "assistant", "text": "Cleanup complete."},
		})

		sp.mu.Lock()
		w := &Worker{
			Name: "wk-post-clean", Kind: "doubao", Cwd: sp.dir, Thread: mainThread,
			PaneID: pid, WorkspaceID: ws, Session: sess,
			CreatedBy: routerName, CreatedAt: t0.Add(-2 * time.Minute),
			Status: workerStatusWorking, OneShot: false,
		}
		sp.installWorkerGenerationLocked(w)
		sp.workerTurnAt[w.Name] = t0.Add(-time.Minute)
		sp.mu.Unlock()

		if err := sp.reportWorkerWithOpts(w.Name, pid, "All done", true); err != nil {
			t.Fatalf("reportWorkerWithOpts: %v", err)
		}

		// Settle after trailing cleanup command finishes -> steady-state idle.
		clkMu.Lock()
		curNow = t0.Add(15 * time.Second)
		clkMu.Unlock()
		sp.testSettleWorker(context.Background(), w, false, workerStatusIdle, false)

		sp.mu.Lock()
		turnTrigs := 0
		for _, tr := range sp.st.Triggers {
			if strings.Contains(tr.Text, "finished a turn") {
				turnTrigs++
			}
		}
		armedAfterPostWork := sp.workerOneShotRetireArmedLocked(w.Name)
		idleSince := w.IdleSince
		sp.mu.Unlock()

		// Post-report work must still notify Router AND arm a fresh idle retire timer (never permanent zombie leak).
		if turnTrigs != 1 {
			t.Fatalf("expected 1 post-report finished-a-turn trigger, got %d", turnTrigs)
		}
		if !armedAfterPostWork {
			t.Fatal("txPostReportWorked after report --done must re-arm idle auto-hibernation once settled, not permanently leak")
		}
		if idleSince == nil || !idleSince.Equal(t0.Add(15*time.Second)) {
			t.Fatalf("IdleSince = %v, want %v (post-cleanup settle time)", idleSince, t0.Add(15*time.Second))
		}

		waitCond(t, 3*time.Second, "wk-post-clean auto-hibernated after post-report cleanup settled", func() bool {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			cur := sp.st.Workers["wk-post-clean"]
			return cur != nil && cur.Ended && !cur.Hibernating && cur.Status == workerStatusDone && cur.Session == sess
		})
	})

	t.Run("post-report work entering waiting cancels early retire then re-arms once background clears", func(t *testing.T) {
		const (
			bgScreen    = "❯ \n  1 background task running\n"
			quietScreen = "❯ \n"
		)
		_, sp, local := newEnv(t, 50*time.Millisecond)
		t0 := time.Date(2026, 12, 27, 10, 30, 0, 0, time.UTC)
		var clkMu sync.Mutex
		curNow := t0
		sp.nowFn = func() time.Time { clkMu.Lock(); defer clkMu.Unlock(); return curNow }

		sess := "sess-post-bg"
		ws := "ws-post-bg"
		pid := ws + ":p1"
		local.mu.Lock()
		local.panes = append(local.panes, gcMockPane{
			name: "wk-post-bg", paneID: pid, wsID: ws, kind: "doubao",
			status: "idle", sess: sess, screen: bgScreen,
		})
		local.mu.Unlock()

		writeACPTestTranscript(t, sp, "doubao", sess, pid, []map[string]any{
			{"type": "user", "text": "report then flush"},
			{"type": "tool", "id": "tc-rep", "title": "Bash", "kind": "command", "input": `collie report --done "Reported"`, "output": `{"ok":true}`, "status": "done"},
			{"type": "tool", "id": "tc-bg", "title": "Bash", "kind": "command", "input": "cleanup.sh &", "output": "started", "status": "done"},
			{"type": "assistant", "text": "Waiting for background cleanup."},
		})

		sp.mu.Lock()
		w := &Worker{
			Name: "wk-post-bg", Kind: "doubao", Cwd: sp.dir, Thread: mainThread,
			PaneID: pid, WorkspaceID: ws, Session: sess,
			CreatedBy: routerName, CreatedAt: t0.Add(-2 * time.Minute),
			Status: workerStatusWorking, OneShot: false,
		}
		sp.installWorkerGenerationLocked(w)
		sp.workerTurnAt[w.Name] = t0.Add(-time.Minute)
		sp.mu.Unlock()

		if err := sp.reportWorkerWithOpts(w.Name, pid, "Reported", true); err != nil {
			t.Fatalf("reportWorkerWithOpts: %v", err)
		}

		// Step 1: Settles with active background work + txPostReportWorked -> waiting, NOT armed yet.
		sp.testSettleWorker(context.Background(), w, false, workerStatusIdle, false)
		sp.mu.Lock()
		st1, armed1 := w.Status, sp.workerOneShotRetireArmedLocked(w.Name)
		sp.mu.Unlock()
		if st1 != workerStatusWaiting || armed1 {
			t.Fatalf("during post-report bg work: status=%q armed=%v, want waiting/false", st1, armed1)
		}

		// Step 2: Background clears; confirmation beat + settle -> steady-state idle, re-arms and auto-hibernates!
		local.mu.Lock()
		local.panes[0].screen = quietScreen
		local.mu.Unlock()
		sp.testSettleWorker(context.Background(), w, false, workerStatusIdle, false)
		clkMu.Lock()
		curNow = t0.Add(defaultWorkerWaitingConfirmDelay + time.Second)
		clkMu.Unlock()
		sp.testSettleWorker(context.Background(), w, false, workerStatusIdle, false)

		waitCond(t, 3*time.Second, "wk-post-bg auto-hibernated after post-report bg work cleared", func() bool {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			cur := sp.st.Workers["wk-post-bg"]
			return cur != nil && cur.Ended && !cur.Hibernating && cur.Status == workerStatusDone && cur.Session == sess
		})
	})

	t.Run("workerBrief concisely hints report --done for oneshot workers without extra scaffolding", func(t *testing.T) {
		regular := workerBrief("/opt/bin/collie", &Worker{Name: "wk-reg", Thread: mainThread, Task: "audit code", OneShot: false})
		oneshot := workerBrief("/opt/bin/collie", &Worker{Name: "wk-os", Thread: mainThread, Task: "audit code", OneShot: true})
		winOS := workerBrief("/opt/bin/collie", &Worker{Kind: windowsCodexKind, Name: "wk-win", Thread: mainThread, Task: "audit code", OneShot: true})

		if !strings.Contains(regular, "`/opt/bin/collie report`") || strings.Contains(regular, "report --done") {
			t.Fatalf("non-oneshot workerBrief unexpectedly changed:\n%s", regular)
		}
		if !strings.Contains(oneshot, "`/opt/bin/collie report --done`") {
			t.Fatalf("oneshot workerBrief missing concise report --done hint:\n%s", oneshot)
		}
		if strings.Count(oneshot, "\n") != strings.Count(regular, "\n") {
			t.Fatalf("oneshot workerBrief must not add extra scaffolding lines (regular=%d oneshot=%d)",
				strings.Count(regular, "\n"), strings.Count(oneshot, "\n"))
		}
		if !strings.HasSuffix(strings.TrimSpace(oneshot), "prefixed with BLOCKED: and your suggested option.") {
			t.Fatalf("oneshot workerBrief altered BLOCKED footer contract:\n%s", oneshot)
		}
		if !strings.Contains(winOS, "report --done --worker 'wk-win'") {
			t.Fatalf("windows codex oneshot workerBrief missing report --done:\n%s", winOS)
		}
	})

	t.Run("P1-2 collie send follow-up into Turn 2 prevents emergency and routine GC from reaping on stale Turn-1 report", func(t *testing.T) {
		_, sp, local := newEnv(t, 2*time.Minute)
		t0 := time.Date(2026, 12, 27, 10, 40, 0, 0, time.UTC)
		curNow := t0
		sp.nowFn = func() time.Time { return curNow }

		local.mu.Lock()
		local.panes = append(local.panes,
			gcMockPane{name: "wk-turn2", paneID: "w8:p1", wsID: "w8", kind: "claude", status: "idle", sess: "sess-turn2", screen: "❯ "},
			gcMockPane{name: "wk-unsettled", paneID: "w9:p1", wsID: "w9", kind: "claude", status: "idle", sess: "sess-unsettled", screen: "❯ "},
		)
		local.mu.Unlock()

		idleAt := t0
		sp.mu.Lock()
		sp.gc.startedAt = t0.Add(-10 * time.Minute)
		wkT2 := &Worker{
			Name: "wk-turn2", Kind: "claude", Cwd: sp.dir, Thread: mainThread,
			PaneID: "w8:p1", WorkspaceID: "w8", Session: "sess-turn2",
			CreatedBy: routerName, CreatedAt: t0.Add(-5 * time.Minute),
			Status: workerStatusDone, IdleSince: &idleAt,
			OneShot: true, ReportAt: t0, ReportDoneAt: t0, LastReport: "turn 1 done",
		}
		sp.installWorkerGenerationLocked(wkT2)
		// Router sends follow-up into Turn 2 at t0+10s; Turn 2 finishes without a new report and idles at t0+20s.
		if !sp.transitionWorkerPromptLocked(wkT2, workerTransitionPromptDelivered, t0.Add(10*time.Second)) {
			sp.mu.Unlock()
			t.Fatal("transitionWorkerPromptLocked failed")
		}
		idleT2 := t0.Add(20 * time.Second)
		wkT2.Status = workerStatusIdle
		wkT2.IdleSince = &idleT2

		// Un-settled workerReportState with post-report work must also veto emergency GC.
		wkUnsettled := &Worker{
			Name: "wk-unsettled", Kind: "claude", Cwd: sp.dir, Thread: mainThread,
			PaneID: "w9:p1", WorkspaceID: "w9", Session: "sess-unsettled",
			CreatedBy: routerName, CreatedAt: t0.Add(-5 * time.Minute),
			Status: workerStatusIdle, IdleSince: &idleAt,
			OneShot: true, ReportAt: t0, ReportDoneAt: t0, LastReport: "reported",
		}
		sp.installWorkerGenerationLocked(wkUnsettled)
		sp.initWorkerRetryMapsLocked()
		sp.workerReportState[wkUnsettled.Name] = workerReportTrack{
			reportAt:        t0,
			paneID:          "w9:p1",
			lifecycleWorked: true,
		}
		sp.mu.Unlock()

		live := map[string]liveAgent{
			"wk-turn2":     {Pane: "w8:p1", Status: "idle", Session: "sess-turn2"},
			"wk-unsettled": {Pane: "w9:p1", Status: "idle", Session: "sess-unsettled"},
		}
		answered := map[string]bool{"": true}

		// 1) mem_guard Warning & Critical 5s after Turn 2 settled MUST NOT kill wk-turn2 or wk-unsettled at 0s grace.
		curNow = idleT2.Add(5 * time.Second)
		if closed := sp.runEmergencyWorkerGCSweep(context.Background(), live, answered, "", memWarnIdleLimit, "warning", curNow); closed != 0 {
			t.Fatalf("mem_guard Warning emergency GC reaped %d worker(s), want 0 (Turn-2 and un-settled must survive)", closed)
		}
		if closed := sp.runEmergencyWorkerGCSweep(context.Background(), live, answered, "", memCritIdleLimit, "critical", curNow); closed != 0 {
			t.Fatalf("mem_guard Critical emergency GC reaped %d worker(s), want 0 (Turn-2 and un-settled must survive)", closed)
		}

		// 2) Routine GC 3m after Turn 2 settled (>120s oneshot window, <120m regular idle) MUST NOT reap via oneshot_idle.
		curNow = idleT2.Add(3 * time.Minute)
		if closed := sp.runWorkerGCSweep(context.Background(), live, answered, curNow); closed != 0 {
			t.Fatalf("routine GC reaped %d worker(s) on stale Turn-1 report, want 0", closed)
		}
		sp.mu.Lock()
		if wkT2.Ended || wkUnsettled.Ended {
			sp.mu.Unlock()
			t.Fatalf("workers must remain alive: wkT2.Ended=%v wkUnsettled.Ended=%v", wkT2.Ended, wkUnsettled.Ended)
		}
		sp.mu.Unlock()
	})

	t.Run("P1-3 in-flight retire superseded by skipGrace+reset waits for gc.closing cleanup instead of double-aborting", func(t *testing.T) {
		_, sp, local := newEnv(t, time.Hour)
		t0 := time.Date(2026, 12, 27, 10, 50, 0, 0, time.UTC)
		var clkMu sync.Mutex
		curNow := t0
		sp.nowFn = func() time.Time { clkMu.Lock(); defer clkMu.Unlock(); return curNow }

		// Part A: Deterministic slow-unwind overlap — simulated canceled in-flight
		// retire holds sp.gc.closing[name] and sp.workerOneShotDone[name] for 70ms
		// after cancel1() is invoked while a grace=0 re-schedule fires immediately
		// on a non-router-managed (CreatedBy="cli") oneshot worker.
		local.mu.Lock()
		local.panes = append(local.panes,
			gcMockPane{name: "wk-race-det", paneID: "w10:p1", wsID: "w10", kind: "claude", status: "idle", sess: "sess-race-det", screen: "❯ "},
			gcMockPane{name: "wk-race-e2e", paneID: "w11:p1", wsID: "w11", kind: "claude", status: "working", sess: "sess-race-e2e", screen: "working..."},
		)
		local.mu.Unlock()

		sp.mu.Lock()
		wkDet := &Worker{
			Name: "wk-race-det", Kind: "claude", Cwd: sp.dir, Thread: mainThread,
			PaneID: "w10:p1", WorkspaceID: "w10", Session: "sess-race-det",
			CreatedBy: "cli", CreatedAt: t0.Add(-time.Minute),
			Status: workerStatusDone, OneShot: true,
			ReportAt: t0, ReportDoneAt: t0, LastReport: "report 1",
		}
		sp.installWorkerGenerationLocked(wkDet)
		if sp.gc.closing == nil {
			sp.gc.closing, sp.gc.closingPane = map[string]*Worker{}, map[string]*Worker{}
		}
		sp.gc.closing[wkDet.Name], sp.gc.closingPane[wkDet.PaneID] = wkDet, wkDet
		sp.workerOneShotGen = map[string]uint64{wkDet.Name: 1}
		sp.workerOneShotTimers = map[string]*time.Timer{}
		prevDone := make(chan struct{})
		prevCanceled := make(chan struct{})
		sp.workerOneShotDone = map[string]chan struct{}{wkDet.Name: prevDone}
		sp.workerOneShotCancels = map[string]context.CancelFunc{
			wkDet.Name: func() {
				select {
				case <-prevCanceled:
				default:
					close(prevCanceled)
				}
			},
		}
		sp.workerOneShotReportAt = map[string]time.Time{wkDet.Name: t0}
		sp.workerOneShotRef = map[string]workerRef{wkDet.Name: sp.workerRefLocked(wkDet)}

		// Old in-flight goroutine unwinds 70ms AFTER cancel1() fires.
		go func() {
			<-prevCanceled
			time.Sleep(70 * time.Millisecond)
			sp.mu.Lock()
			delete(sp.gc.closing, wkDet.Name)
			delete(sp.gc.closingPane, wkDet.PaneID)
			if sp.workerOneShotDone[wkDet.Name] == prevDone {
				delete(sp.workerOneShotDone, wkDet.Name)
			}
			sp.mu.Unlock()
			close(prevDone)
		}()

		// Supersede with reset=true, skipGrace=true (grace=0) and newer reportAt.
		t2 := t0.Add(2 * time.Second)
		wkDet.ReportAt = t2
		wkDet.ReportDoneAt = t2
		sp.scheduleWorkerOneShotRetireWithOptsLocked(wkDet, t2, true, true)
		sp.mu.Unlock()

		waitCond(t, 3*time.Second, "wk-race-det hibernated after waiting for canceled in-flight retire cleanup", func() bool {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			cur := sp.st.Workers["wk-race-det"]
			return cur != nil && cur.Ended && !cur.Hibernating && cur.Session == "sess-race-det" && sp.gc.closing["wk-race-det"] == nil
		})

		// Part B: Real in-flight runWorkerOneShotRetire blocked in waitForPostReportDrain
		// superseded by newer reportAt + reset=true + skipGrace=true.
		stopDrainTimingsMu.Lock()
		stopDrainTimingsOverride[sp] = stopDrainTimings{
			freshWindow: 90 * time.Second,
			maxWait:     2 * time.Second,
			poll:        15 * time.Millisecond,
			idleSettle:  20 * time.Millisecond,
			escSettle:   10 * time.Millisecond,
		}
		stopDrainTimingsMu.Unlock()

		sp.mu.Lock()
		wkE2E := &Worker{
			Name: "wk-race-e2e", Kind: "claude", Cwd: sp.dir, Thread: mainThread,
			PaneID: "w11:p1", WorkspaceID: "w11", Session: "sess-race-e2e",
			CreatedBy: "cli", CreatedAt: t0.Add(-time.Minute),
			Status: workerStatusDone, OneShot: true,
			ReportAt: t0, ReportDoneAt: t0, LastReport: "report 1",
		}
		sp.installWorkerGenerationLocked(wkE2E)
		sp.scheduleWorkerOneShotRetireWithOptsLocked(wkE2E, t0, false, true)
		sp.mu.Unlock()

		// Wait until Goroutine #1 is genuinely in-flight holding gc.closing & workerOneShotDone.
		waitCond(t, 2*time.Second, "wk-race-e2e first retire goroutine in-flight", func() bool {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			return sp.gc.closing["wk-race-e2e"] != nil && sp.workerOneShotDone["wk-race-e2e"] != nil
		})

		// Pane becomes idle and a superseded reportAt + skipGrace=true arrives.
		local.mu.Lock()
		for i := range local.panes {
			if local.panes[i].name == "wk-race-e2e" {
				local.panes[i].status = "idle"
				local.panes[i].screen = "❯ "
			}
		}
		local.mu.Unlock()

		t3 := t0.Add(5 * time.Second)
		sp.mu.Lock()
		wkE2E.ReportAt = t3
		wkE2E.ReportDoneAt = t3
		sp.scheduleWorkerOneShotRetireWithOptsLocked(wkE2E, t3, true, true)
		sp.mu.Unlock()

		waitCond(t, 3*time.Second, "wk-race-e2e hibernated cleanly without double-abort", func() bool {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			cur := sp.st.Workers["wk-race-e2e"]
			return cur != nil && cur.Ended && !cur.Hibernating && cur.Session == "sess-race-e2e"
		})
	})
}

func TestHarness1227Handoff8KiBSafetyCeiling(t *testing.T) {
	t.Parallel()

	if handoffMaxBytes != 8<<10 {
		t.Fatalf("handoffMaxBytes = %d, want %d (8 KiB)", handoffMaxBytes, 8<<10)
	}

	sp, _, _ := newPendingTestEnv(t)
	sp.ensureMemory()
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	sp.nowFn = func() time.Time { return now }

	// 1) A ~6 KiB handoff (exceeding old 4 KiB cap, below new 8 KiB safety ceiling)
	// passes through completely untrimmed and is consumed single-shot within 2h TTL.
	var mid strings.Builder
	mid.WriteString("## Decided\n")
	for i := 1; i <= 15; i++ {
		fmt.Fprintf(&mid, "- Confirmed decision %02d: keep single-node SQLite layout and deterministic verification checks.\n", i)
	}
	mid.WriteString("\n## Open\n")
	for i := 1; i <= 10; i++ {
		fmt.Fprintf(&mid, "- Open item %02d: verify edge-case coverage across cold resume and idle rotation paths.\n", i)
	}
	mid.WriteString("\n## Active\n")
	for i := 1; i <= 35; i++ {
		fmt.Fprintf(&mid, "- Active check %02d: reviewing module_%02d/handler.go and waiting for final test verification.\n", i, i)
	}
	midRaw := mid.String()
	if len(midRaw) <= 4<<10 || len(midRaw) >= 7500 {
		t.Fatalf("mid fixture len = %d, want 4097..7499", len(midRaw))
	}

	handoffPath := filepath.Join(sp.memDir(), handoffRelPath)
	if err := os.WriteFile(handoffPath, []byte(midRaw), 0o600); err != nil {
		t.Fatal(err)
	}
	written := sp.finalizeHandoffFile(&handover{session: "sess-8k-mid"}, now)
	if written <= 4<<10 || written > handoffMaxBytes {
		t.Fatalf("6 KiB handoff finalized size = %d, want (4 KiB, 8 KiB]", written)
	}

	sp.mu.Lock()
	sp.lastHandoverSession = "sess-8k-mid"
	sp.mu.Unlock()
	start := sp.sessionStart()
	if strings.Contains(start, "… (trimmed)") {
		t.Fatalf("6 KiB handoff should not be trimmed under 8 KiB ceiling:\n%s", start)
	}
	if !strings.Contains(start, "Active check 35") || !strings.Contains(start, "Confirmed decision 15") {
		t.Fatalf("6 KiB handoff lost tail content:\n%s", start)
	}

	// Single-shot consumption removes/invalidates handoff after Turn-1 pickup.
	sp.consumeHandoffFile()
	if got := sp.readValidatedHandoff(sp.memDir(), "sess-8k-mid", now.Add(time.Minute)); got != "" {
		t.Fatalf("consumed handoff must not re-inject, got: %q", got)
	}

	// 2) Oversized >10 KiB handoff enforces 8 KiB ceiling with Decided > Open > Active priority.
	var big strings.Builder
	big.WriteString("## Decided\n- Hard rule: never reset consumer offsets.\n\n## Open\n- Watch rotation window at 02:00 UTC.\n\n## Active\n")
	for i := 1; i <= 110; i++ {
		fmt.Fprintf(&big, "- Routine worker item %03d: scanning shard_%03d/index.go and reporting progress.\n", i, i)
	}
	if len(big.String()) <= handoffMaxBytes {
		t.Fatalf("big fixture size=%d must exceed 8 KiB", len(big.String()))
	}
	if err := os.WriteFile(handoffPath, []byte(big.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	writtenBig := sp.finalizeHandoffFile(&handover{session: "sess-8k-big"}, now)
	if writtenBig <= 0 || writtenBig > handoffMaxBytes {
		t.Fatalf("oversized handoff size=%d, want 1..%d", writtenBig, handoffMaxBytes)
	}
	rawBig, err := os.ReadFile(handoffPath)
	if err != nil {
		t.Fatal(err)
	}
	_, _, bodyBig := parseHandoffFile(rawBig)
	for _, want := range []string{"## Decided", "never reset consumer offsets", "## Open", "02:00 UTC", "## Active", "Routine worker item 001", "… (trimmed)"} {
		if !strings.Contains(bodyBig, want) {
			t.Fatalf("8 KiB priority trim dropped %q:\n%s", want, bodyBig)
		}
	}
	if strings.Contains(bodyBig, "Routine worker item 110") {
		t.Fatalf("expected trailing Active items trimmed first:\n%s", bodyBig)
	}
	// 2h TTL expiry still enforced.
	if got := sp.readValidatedHandoff(sp.memDir(), "sess-8k-big", now.Add(handoffMaxAge+time.Minute)); got != "" {
		t.Fatalf("expired handoff (>2h TTL) must return empty, got: %q", got)
	}
}

func TestHarness1227PayloadTooLarge413AndEncryptedReasoningFastFail(t *testing.T) {
	t.Parallel()

	t.Run("413 payload too large and request_too_large classify as 0-retry non-retryable without false-positiving (413 ms)", func(t *testing.T) {
		cases := []string{
			"API Error: 413 Payload Too Large",
			`API Error: 413 {"type":"error","error":{"type":"request_too_large","message":"Request exceeds the maximum size"}}`,
			"unexpected status 413 Payload Too Large",
			"stream error: unexpected status 413 Payload Too Large",
			"HTTP 413 Request Entity Too Large",
			"Request failed (413)",
			"Error: request_too_large: input exceeds upstream payload limit",
			"Error: payload too large",
		}
		for _, msg := range cases {
			if !isWorkerPayloadTooLargeError(msg) {
				t.Errorf("isWorkerPayloadTooLargeError(%q) = false, want true", msg)
			}
			cls := classifyWorkerAPIError(msg)
			if cls.Message == "" || cls.Retryable {
				t.Errorf("classifyWorkerAPIError(%q) = %+v, want non-empty Retryable=false", msg, cls)
			}
			if got := workerSummaryError(msg); got == "" {
				t.Errorf("workerSummaryError(%q) = empty, want detected error", msg)
			}
		}

		// P1-1(a): Retryable 5xx/429 messages containing "(413 ms)" or "(413 bytes)"
		// must NOT be misclassified as non-retryable HTTP 413.
		for _, retryable := range []struct {
			msg       string
			rateLimit bool
		}{
			{"API Error: 503 Service Unavailable (413 ms)", false},
			{"API Error: 429 Too Many Requests (413 ms)", true},
			{"upstream stream error (413 bytes received)", false},
		} {
			if isWorkerPayloadTooLargeError(retryable.msg) {
				t.Errorf("isWorkerPayloadTooLargeError(%q) = true, want false", retryable.msg)
			}
			cls := classifyWorkerAPIError(retryable.msg)
			if !cls.Retryable || cls.RateLimit != retryable.rateLimit {
				t.Errorf("classifyWorkerAPIError(%q) = %+v, want Retryable=true RateLimit=%v", retryable.msg, cls, retryable.rateLimit)
			}
		}
	})

	t.Run("encrypted reasoning errors classify as 0-retry non-retryable and prose/recovery bullets stay clean", func(t *testing.T) {
		errCases := []string{
			"API Error: 400 The encrypted reasoning content could not be decrypted",
			"unexpected status 400 Bad Request: encrypted reasoning item could not be verified",
			"stream error: invalid encrypted reasoning payload",
			"stream error: encrypted content verification error",
			"stream error: encrypted content decryption failed",
			"API Error: 400 encrypted_reasoning_content mismatched across accounts",
			"Error: corrupted encrypted content block",
			"Error: The encrypted content for item rs_123 could not be verified across accounts",
			"Error: failed to decrypt encrypted reasoning",
			"The encrypted content for item rs_99 could not be verified",
		}
		for _, msg := range errCases {
			if !isWorkerEncryptedReasoningError(msg) {
				t.Errorf("isWorkerEncryptedReasoningError(%q) = false, want true", msg)
			}
			cls := classifyWorkerAPIError(msg)
			if cls.Message == "" || cls.Retryable {
				t.Errorf("classifyWorkerAPIError(%q) = %+v, want non-empty Retryable=false", msg, cls)
			}
			if got := workerSummaryError(msg); got == "" {
				t.Errorf("workerSummaryError(%q) = empty, want detected error", msg)
			}
		}

		// P1-1(b): Normal assistant prose (including sentence-initial "Encrypted reasoning ...")
		// must NOT trigger isWorkerEncryptedReasoningError or workerSummaryError.
		for _, prose := range []string{
			"We added fast-fail handling for 413 payload too large responses and updated the unit tests.",
			"Investigated the encrypted reasoning session mismatch and documented a fresh-session recovery guide.",
			"Encrypted reasoning is opaque to clients and stays inside the provider boundary.",
			"The encrypted content field is preserved across turns.",
		} {
			if got := workerSummaryError(prose); got != "" {
				t.Errorf("workerSummaryError(benign prose %q) = %q, want empty", prose, got)
			}
		}
		for _, bareProse := range []string{
			"Encrypted reasoning is opaque to clients.",
			"The encrypted content field is preserved across turns.",
		} {
			if isWorkerEncryptedReasoningError(bareProse) {
				t.Errorf("isWorkerEncryptedReasoningError(%q) = true, want false", bareProse)
			}
		}

		// P1-1(b): Recovery-bullet anchor (worker_error.go L1306) must recognize a
		// normal assistant bullet starting with "Encrypted reasoning ..." and NOT
		// let an earlier turn's 503 error leak through.
		recoveredScreen := "API Error: 503 Service Unavailable\n⏺ Encrypted reasoning is now handled cleanly and all tests pass.\n"
		if got := workerSummaryError(recoveredScreen); got != "" {
			t.Errorf("recovery bullet mentioning encrypted reasoning broke anchor and leaked prior error: %q", got)
		}
	})

	t.Run("handleWorkerAPIErrorLocked fast-fails with 0 retries and content_blocked-style hints", func(t *testing.T) {
		_, sp, _ := newWorkerErrTestEnv(t, nil)
		sp.workerRetryWaits = []time.Duration{5 * time.Millisecond, 10 * time.Millisecond}

		runCase := func(name, kind, errLine string) *Trigger {
			t.Helper()
			w := &Worker{
				Name: name, Kind: kind, Cwd: sp.dir, Thread: mainThread,
				PaneID: "ws-" + name + ":p1", WorkspaceID: "ws-" + name,
				CreatedBy: routerName, CreatedAt: time.Now(), Status: workerStatusWorking,
			}
			sp.mu.Lock()
			sp.installWorkerGenerationLocked(w)
			beforeLen := len(sp.st.Triggers)
			info := classifyWorkerAPIError(errLine)
			if info.Retryable {
				sp.mu.Unlock()
				t.Fatalf("%s: expected Retryable=false for %q", name, errLine)
			}
			if !sp.handleWorkerAPIErrorLocked(w, info, errLine) {
				sp.mu.Unlock()
				t.Fatalf("%s: handleWorkerAPIErrorLocked returned false", name)
			}
			status, retries := w.Status, w.RetryCount
			hasTimer := sp.workerRetryTimers[name] != nil
			var trig *Trigger
			if len(sp.st.Triggers) > beforeLen {
				trig = sp.st.Triggers[len(sp.st.Triggers)-1]
			}
			sp.mu.Unlock()

			if status != workerStatusError || retries != 0 || hasTimer {
				t.Fatalf("%s: status=%q retries=%d hasTimer=%v, want error/0/false", name, status, retries, hasTimer)
			}
			if trig == nil {
				t.Fatalf("%s: expected error trigger emitted to Router", name)
			}
			return trig
		}

		trig413 := runCase("wk-413", "claude", `API Error: 413 {"type":"error","error":{"type":"request_too_large","message":"Request exceeds maximum size"}}`)
		for _, want := range []string{
			"request payload too large (413)",
			"non-retryable",
			"Do NOT retry the same oversized payload",
			"trim/split the input or spawn a fresh worker session",
		} {
			if !strings.Contains(trig413.Text, want) {
				t.Fatalf("413 trigger missing %q:\n%s", want, trig413.Text)
			}
		}

		trigEnc := runCase("wk-enc", "codex", "unexpected status 400 Bad Request: The encrypted reasoning content could not be verified")
		for _, want := range []string{
			"encrypted reasoning / session tainted",
			"non-retryable",
			"Do NOT retry or --resume this session",
			"spawn a fresh worker session",
		} {
			if !strings.Contains(trigEnc.Text, want) {
				t.Fatalf("encrypted reasoning trigger missing %q:\n%s", want, trigEnc.Text)
			}
		}
	})
}

func TestHarness1227ShowNonWorkerSourceFullSymmetry(t *testing.T) {
	t.Parallel()

	t.Run("CLI parseShowTargets maps non-worker bare --source full to full view while keeping worker semantics", func(t *testing.T) {
		cases := []struct {
			args []string
			want []string
		}{
			{[]string{"e42", "--source", "full"}, []string{"/api/super/show/e42"}},
			{[]string{"--source", "full", "#e42"}, []string{"/api/super/show/%23e42"}},
			{[]string{"t99", "--source", "full"}, []string{"/api/super/show/t99"}},
			{[]string{"m7", "--source", "full"}, []string{"/api/super/show/m7"}},
			{[]string{"builtin:dream", "--source", "full"}, []string{"/api/super/show/builtin:dream"}},
			{[]string{"chat:main", "--source", "full"}, []string{"/api/super/show/chat:main"}},
			{[]string{"e42", "--source", "FULL"}, []string{"/api/super/show/e42"}},
			{[]string{"e42", "--context", "2", "--source", "full"}, []string{"/api/super/show/e42?context=2"}},
			// Worker targets MUST keep existing --source full terminal screen semantics
			// (normalizeShowScreenSource maps "full" -> "recent_unwrapped").
			{[]string{"wk-1", "--source", "full"}, []string{"/api/super/show/wk-1?screen=1&source=recent_unwrapped"}},
			// Mixed batch: non-worker gets full object view, worker gets screen full.
			{[]string{"e42", "wk-1", "--source", "full"}, []string{"/api/super/show/e42", "/api/super/show/wk-1?screen=1&source=recent_unwrapped"}},
			// Explicit screen flags or other sources stay in screen mode.
			{[]string{"e42", "--screen", "--source", "full"}, []string{"/api/super/show/e42?screen=1&source=recent_unwrapped"}},
			{[]string{"e42", "--with-screen", "--source", "full"}, []string{"/api/super/show/e42?fold=1&source=recent_unwrapped&with_screen=1"}},
			{[]string{"e42", "--lines", "40", "--source", "full"}, []string{"/api/super/show/e42?lines=40&screen=1&source=recent_unwrapped"}},
			{[]string{"e42", "--source", "visible"}, []string{"/api/super/show/e42?screen=1&source=visible"}},
		}
		for _, tc := range cases {
			reqs, err := parseShowTargets(tc.args, nil)
			if err != nil {
				t.Fatalf("parseShowTargets(%v) error: %v", tc.args, err)
			}
			if len(reqs) != len(tc.want) {
				t.Fatalf("parseShowTargets(%v) len=%d, want %d", tc.args, len(reqs), len(tc.want))
			}
			for i := range reqs {
				if reqs[i].Path != tc.want[i] {
					t.Fatalf("parseShowTargets(%v)[%d] = %q, want %q", tc.args, i, reqs[i].Path, tc.want[i])
				}
			}
		}

		// Worker target with --context + --source full still rejects conflicting flags.
		if _, err := parseShowTargets([]string{"wk-1", "--context", "2", "--source", "full"}, nil); err == nil {
			t.Fatal("expected error combining --context with worker --source full")
		}
	})

	t.Run("end-to-end runShowCLI returns full entry/trigger/timer for --source full and screen for worker", func(t *testing.T) {
		localSock, localCalls := startMockPaneReadSocket(t, "show-sym", "FULL WORKER SCREEN OUTPUT")
		root := t.TempDir()
		db, err := openDB(filepath.Join(root, "herd.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		st, err := loadState(db, root)
		if err != nil {
			t.Fatal(err)
		}
		srv := &Server{
			herdr: newHerdr(localSock, "hub-box", root),
			token: "tok-show-sym",
			home:  root,
			web:   fstest.MapFS{"index.html": {Data: []byte("ok")}, "app.js": {Data: []byte("")}, "app.css": {Data: []byte("")}},
		}
		sp := &Super{s: srv, db: db, dir: root, st: st, subs: map[chan struct{}]bool{}}
		srv.sup = sp

		now := time.Date(2026, 12, 27, 14, 0, 0, 0, time.UTC)
		sp.mu.Lock()
		sp.threadLocked(mainThread)
		entry := sp.addEntryLocked("user", mainThread, "Full body of entry e1 for symmetry check", "", "")
		entry.At = now
		trig := &Trigger{
			ID: sp.st.nextID("t"), Source: "worker", Thread: mainThread, From: "wk-live",
			Text: "Full trigger payload t1", At: now, Status: "delivered", Action: "respond",
		}
		sp.st.Triggers = append(sp.st.Triggers, trig)
		tm := &Timer{
			ID: "m1", Spec: "every 1h", Text: "Hourly check timer body", Thread: mainThread,
			Enabled: true, NextRun: now.Add(time.Hour),
		}
		sp.st.Timers = append(sp.st.Timers, tm)
		sp.st.Workers["wk-live"] = &Worker{
			Name: "wk-live", Kind: "claude", Cwd: root, Status: workerStatusWorking,
			PaneID: "w1:p1", Thread: mainThread, CreatedAt: now,
			Task: "Line 1 summary\n" + strings.Repeat("Detailed step line for fold check.\n", 25) + "TAIL_MARKER_UNFOLDED",
		}
		sp.mu.Unlock()

		handler := srv.Routes()
		call := func(method, path string, _ any) ([]byte, error) {
			req := httptest.NewRequest(method, path, nil)
			req.Header.Set("Authorization", "Bearer tok-show-sym")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			b, _ := io.ReadAll(rec.Result().Body)
			if rec.Code != http.StatusOK {
				return nil, fmt.Errorf("HTTP %d: %s", rec.Code, strings.TrimSpace(string(b)))
			}
			return b, nil
		}

		for _, tc := range []struct {
			id   string
			want string
		}{
			{entry.ID, "Full body of entry e1 for symmetry check"},
			{trig.ID, "Full trigger payload t1"},
			{tm.ID, "Hourly check timer body"},
		} {
			var outFull, outSrc bytes.Buffer
			if err := runShowCLI([]string{tc.id, "--full"}, call, &outFull, io.Discard); err != nil {
				t.Fatalf("runShowCLI(%s --full): %v", tc.id, err)
			}
			if err := runShowCLI([]string{tc.id, "--source", "full"}, call, &outSrc, io.Discard); err != nil {
				t.Fatalf("runShowCLI(%s --source full): %v", tc.id, err)
			}
			if outSrc.String() != outFull.String() || !strings.Contains(outSrc.String(), tc.want) {
				t.Fatalf("%s: --source full output mismatch:\ngot:\n%s\nwant:\n%s", tc.id, outSrc.String(), outFull.String())
			}
		}

		// Server-side direct ?fold=1&source=full on non-worker still renders full view.
		reqDirect := httptest.NewRequest(http.MethodGet, "/api/super/show/"+entry.ID+"?fold=1&source=full", nil)
		reqDirect.Header.Set("Authorization", "Bearer tok-show-sym")
		recDirect := httptest.NewRecorder()
		handler.ServeHTTP(recDirect, reqDirect)
		if recDirect.Code != http.StatusOK || !strings.Contains(recDirect.Body.String(), "Full body of entry e1") {
			t.Fatalf("direct GET ?fold=1&source=full = %d %s", recDirect.Code, recDirect.Body.String())
		}

		// P2: Direct ?with_screen=1&fold=1&source=full on a worker MUST keep the
		// task folded (source=full applies to the screen read, not task unfolding),
		// while explicit &full=1 unfolds the task.
		reqWithScreenFold := httptest.NewRequest(http.MethodGet, "/api/super/show/wk-live?with_screen=1&fold=1&source=full", nil)
		reqWithScreenFold.Header.Set("Authorization", "Bearer tok-show-sym")
		recWithScreenFold := httptest.NewRecorder()
		handler.ServeHTTP(recWithScreenFold, reqWithScreenFold)
		if recWithScreenFold.Code != http.StatusOK {
			t.Fatalf("GET with_screen=1&fold=1&source=full = %d %s", recWithScreenFold.Code, recWithScreenFold.Body.String())
		}
		if strings.Contains(recWithScreenFold.Body.String(), "TAIL_MARKER_UNFOLDED") || !strings.Contains(recWithScreenFold.Body.String(), "FULL WORKER SCREEN OUTPUT") {
			t.Fatalf("with_screen=1&fold=1&source=full must keep task folded while showing screen:\n%s", recWithScreenFold.Body.String())
		}

		// Worker --source full still hits pane.read with source=recent_unwrapped.
		var wkOut bytes.Buffer
		if err := runShowCLI([]string{"wk-live", "--source", "full"}, call, &wkOut, io.Discard); err != nil {
			t.Fatalf("runShowCLI(wk-live --source full): %v", err)
		}
		if !strings.Contains(wkOut.String(), "FULL WORKER SCREEN OUTPUT") {
			t.Fatalf("worker --source full output = %q", wkOut.String())
		}
		calls := localCalls()
		if len(calls) != 2 || calls[0].Source != "recent_unwrapped" || calls[1].PaneID != "w1:p1" || calls[1].Source != "recent_unwrapped" {
			t.Fatalf("worker --source full pane.read calls = %+v, want 2 calls with source=recent_unwrapped", calls)
		}
	})
}
