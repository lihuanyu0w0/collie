package collie

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHarness1231ACPToolCallIDReentryAndExtendedWatchdogThresholds(t *testing.T) {
	t.Parallel()

	t.Run("acpLine resets status, artifacts, and timing on reused tool_call_id reentry and stays running across statusless updates", func(t *testing.T) {
		t.Parallel()
		tr := newTranscript("", "acp")
		lines := []string{
			`{"type":"user","text":"run multi-step job","ts":1000}`,
			`{"type":"tool","id":"call-shared","title":"remote_step","kind":"execute","status":"in_progress","input":"{\"command\":\"echo step1 && echo detail\",\"description\":\"step 1\"}","ts":2000}`,
			`{"type":"tool","id":"call-shared","title":"remote_step","kind":"execute","status":"completed","output":"phase 1 ok","diff":"--- a/file.go\n+++ b/file.go\n@@ -1 +1 @@\n-old\n+new\n","ts":3000}`,
		}
		for _, line := range lines {
			tr.acpLine([]byte(line))
		}
		msgs := tr.view()
		var toolMsg *Message
		for _, m := range msgs {
			if m != nil && m.Kind == "tool" {
				toolMsg = m
			}
		}
		if toolMsg == nil {
			t.Fatalf("expected tool message in parsed transcript, got %+v", msgs)
		}
		if toolMsg.Status != "done" || toolMsg.Output == "" || toolMsg.Diff == "" || toolMsg.DiffStat == nil || toolMsg.DurationMs != 1000 {
			t.Fatalf("pre-reentry state unexpected: status=%q out=%q diff=%q stat=%+v dur=%d",
				toolMsg.Status, toolMsg.Output, toolMsg.Diff, toolMsg.DiffStat, toolMsg.DurationMs)
		}
		// Seed Detail to verify reentry clears it alongside Output/Diff/DiffStat.
		toolMsg.Detail = "prior command detail"

		// Reenter with same tool_call_id -> must clear prior artifacts and reset timing.
		tr.acpLine([]byte(`{"type":"tool","id":"call-shared","title":"remote_step","kind":"execute","status":"in_progress","ts":4000}`))
		if toolMsg.Status != "running" || toolMsg.Error ||
			toolMsg.Output != "" || toolMsg.Diff != "" || toolMsg.DiffStat != nil || toolMsg.Detail != "" ||
			toolMsg.StartedAt != 4000 || toolMsg.DurationMs != 0 {
			t.Fatalf("reentered tool_call_id not cleanly reset: %+v", toolMsg)
		}
		if !workerTranscriptHasActiveTool(tr.view()) || !tr.hasRunningToolInCurrentTurn() {
			t.Fatalf("active tool detection = (%v, %v) after reentry, want (true, true)",
				workerTranscriptHasActiveTool(tr.view()), tr.hasRunningToolInCurrentTurn())
		}

		// Subsequent update without status field must keep Status="running" (never flip to "done" via stale Output)
		// and compute DurationMs relative to the new StartedAt.
		tr.acpLine([]byte(`{"type":"tool","id":"call-shared","title":"remote_step (phase 2)","kind":"execute","ts":4650}`))
		if toolMsg.Status != "running" || toolMsg.Error || toolMsg.StartedAt != 4000 || toolMsg.DurationMs != 650 {
			t.Fatalf("statusless update after reentry corrupted state: status=%q error=%v start=%d dur=%d",
				toolMsg.Status, toolMsg.Error, toolMsg.StartedAt, toolMsg.DurationMs)
		}
		if !workerTranscriptHasActiveTool(tr.view()) || !tr.hasRunningToolInCurrentTurn() {
			t.Fatalf("active tool detection lost after statusless update")
		}

		// Error -> pending resets error/artifacts/timing; error -> completed clears m.Error.
		tr.acpLine([]byte(`{"type":"tool","id":"call-shared","title":"remote_step","kind":"execute","status":"failed","error":true,"output":"boom","ts":5000}`))
		if toolMsg.Status != "error" || !toolMsg.Error {
			t.Fatalf("expected error state before reentry, got status=%q error=%v", toolMsg.Status, toolMsg.Error)
		}
		tr.acpLine([]byte(`{"type":"tool","id":"call-shared","title":"remote_step","kind":"execute","status":"pending","ts":6000}`))
		if toolMsg.Status != "running" || toolMsg.Error || toolMsg.Output != "" || toolMsg.StartedAt != 6000 || toolMsg.DurationMs != 0 {
			t.Fatalf("reentered after error not cleanly reset: %+v", toolMsg)
		}
		if !workerTranscriptHasActiveTool(tr.view()) {
			t.Fatalf("workerTranscriptHasActiveTool = false after error -> pending reentry, want true")
		}

		tr.acpLine([]byte(`{"type":"tool","id":"call-shared","title":"remote_step","kind":"execute","status":"failed","error":true,"ts":6200}`))
		tr.acpLine([]byte(`{"type":"tool","id":"call-shared","title":"remote_step","kind":"execute","status":"completed","output":"recovered","ts":6500}`))
		if toolMsg.Status != "done" || toolMsg.Error {
			t.Fatalf("completed after error should clear Error flag: status=%q error=%v", toolMsg.Status, toolMsg.Error)
		}
	})

	t.Run("acpLine isolates reused tool_call_id across user turns without mutating prior turn", func(t *testing.T) {
		t.Parallel()
		tr := newTranscript("", "acp")
		lines := []string{
			`{"type":"user","text":"turn 1 task","ts":1000}`,
			`{"type":"tool","id":"call-fixed","title":"step_one","kind":"execute","status":"in_progress","ts":1100}`,
			`{"type":"tool","id":"call-fixed","title":"step_one","kind":"execute","status":"completed","output":"turn 1 output","ts":1500}`,
			`{"type":"assistant","text":"turn 1 finished","ts":1600}`,
			`{"type":"turn_end","ts":1700}`,
			`{"type":"user","text":"turn 2 task","ts":2000}`,
			`{"type":"tool","id":"call-fixed","title":"step_two","kind":"execute","status":"in_progress","ts":2100}`,
		}
		for _, line := range lines {
			tr.acpLine([]byte(line))
		}
		msgs := tr.view()
		var tools []*Message
		for _, m := range msgs {
			if m != nil && m.Kind == "tool" {
				tools = append(tools, m)
			}
		}
		if len(tools) != 2 {
			t.Fatalf("expected 2 isolated tool messages across 2 turns, got %d (%+v)", len(tools), tools)
		}
		if tools[0].Name != "step_one" || tools[0].Status != "done" || tools[0].Output != "turn 1 output" || tools[0].StartedAt != 1100 || tools[0].DurationMs != 400 {
			t.Fatalf("turn 1 tool was mutated by turn 2 reuse: %+v", tools[0])
		}
		if tools[1].Name != "step_two" || tools[1].Status != "running" || tools[1].Output != "" || tools[1].StartedAt != 2100 || tools[1].DurationMs != 0 {
			t.Fatalf("turn 2 tool unexpected: %+v", tools[1])
		}
		if !workerTranscriptHasActiveTool(msgs) || !tr.hasRunningToolInCurrentTurn() {
			t.Fatalf("active tool detection after cross-turn reuse = (%v, %v), want (true, true)",
				workerTranscriptHasActiveTool(msgs), tr.hasRunningToolInCurrentTurn())
		}
	})

	t.Run("reused tool_call_id reentry preserves ACP 5x 60m active tool grace in watchdog", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		t0 := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
		var clkMu sync.Mutex
		curNow := t0
		setNow := func(ts time.Time) { clkMu.Lock(); curNow = ts; clkMu.Unlock() }

		sp, _ := newFakeHerdrSuper(t, func(method string, params map[string]any) (any, *HerdrError, bool) {
			if method == "pane.read" {
				return map[string]any{"read": map[string]any{"text": "● remote_step\n  ✓ remote_step\n"}}, nil, false
			}
			return map[string]any{"ok": true}, nil, false
		})
		sp.dir = t.TempDir()
		sp.s.home = sp.dir
		sp.nowFn = func() time.Time { clkMu.Lock(); defer clkMu.Unlock(); return curNow }
		sp.st.Settings.StallMinutes = 12
		sp.watchdogLocalWorkFn = func(context.Context, string, string) bool { return false }

		sess := "sess-acp-reentry"
		writeACPTestTranscript(t, sp, "doubao", sess, "w-re:p1", []map[string]any{
			{"type": "user", "text": "execute pipeline"},
			{"type": "tool", "id": "fixed-id", "title": "remote_step", "kind": "execute", "status": "in_progress"},
			{"type": "tool", "id": "fixed-id", "title": "remote_step", "kind": "execute", "status": "completed", "output": "ok"},
			{"type": "tool", "id": "fixed-id", "title": "remote_step", "kind": "execute", "status": "in_progress"},
		})

		sp.mu.Lock()
		sp.st.Workers["wk-reentry"] = &Worker{
			Name: "wk-reentry", Kind: "doubao", Cwd: sp.dir, Thread: mainThread,
			PaneID: "w-re:p1", WorkspaceID: "w-re", Session: sess,
			CreatedBy: routerName, CreatedAt: t0, Status: workerStatusWorking,
		}
		sp.initWorkerRetryMapsLocked()
		sp.workerTurnAt["wk-reentry"] = t0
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

		live := map[string]liveAgent{"wk-reentry": {Name: "wk-reentry", Pane: "w-re:p1", Kind: "doubao", Status: "working", Session: sess}}
		sp.watchdogAt(ctx, live, false, false, t0)
		for _, mins := range []int{12, 30, 55} {
			ts := t0.Add(time.Duration(mins) * time.Minute)
			setNow(ts)
			sp.watchdogAt(ctx, live, false, false, ts)
			if got := len(countWD()); got != 0 {
				t.Fatalf("unexpected watchdog alert at +%dm for reentered ACP tool (count=%d)", mins, got)
			}
		}
		ts60 := t0.Add(60 * time.Minute)
		setNow(ts60)
		sp.watchdogAt(ctx, live, false, false, ts60)
		wds := countWD()
		if len(wds) != 1 || !strings.Contains(wds[0].Text, "active ACP tool call") {
			t.Fatalf("expected 60m deadlock alert mentioning active ACP tool call, got %+v", wds)
		}
	})

	t.Run("xhigh/max and ACP workers use 2.5x 30m->60m quiet threshold while normal native TUIs keep 12m and fast error checks stay immediate", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		t0 := time.Date(2026, 12, 31, 11, 0, 0, 0, time.UTC)

		// Pure threshold helper checks.
		base := 12 * time.Minute
		if got := workerWatchdogThresholdFor(base, 0, false); got != 12*time.Minute {
			t.Fatalf("standard alert 0 = %v, want 12m", got)
		}
		if got := workerWatchdogThresholdFor(base, 1, false); got != 30*time.Minute {
			t.Fatalf("standard alert 1 = %v, want 30m", got)
		}
		if got := workerWatchdogThresholdFor(base, 0, true); got != 30*time.Minute {
			t.Fatalf("extended alert 0 = %v, want 30m", got)
		}
		if got := workerWatchdogThresholdFor(base, 1, true); got != 60*time.Minute {
			t.Fatalf("extended alert 1 = %v, want 60m", got)
		}
		if got := workerWatchdogThresholdFor(base, 2, true); got != 60*time.Minute {
			t.Fatalf("extended alert 2 = %v, want 60m", got)
		}

		// Extended quiet detection across Effort, Run, baked model names, and standalone ACP plugins.
		tmpDir := t.TempDir()
		agentsDir := filepath.Join(tmpDir, "agents")
		if err := os.MkdirAll(agentsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(agentsDir, "plug-acp.json"), []byte(`{"id":"plug-acp","label":"Plug ACP","protocol":"acp","command":"echo"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(agentsDir, "plug-tui.json"), []byte(`{"id":"plug-tui","label":"Plug TUI","protocol":"tui","command":"echo"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		srv := &Server{sup: &Super{dir: tmpDir}}

		runXHigh := [2]string{"gpt-5.4", "xhigh"}
		runHigh := [2]string{"gpt-5.4", "high"}
		cases := []struct {
			name string
			wk   *Worker
			want bool
		}{
			{"codex explicit xhigh", &Worker{Kind: "codex", Effort: "xhigh"}, true},
			{"claude explicit max", &Worker{Kind: "claude", Effort: "max"}, true},
			{"codex Run xhigh", &Worker{Kind: "codex", Run: &runXHigh}, true},
			{"agy baked -xhigh model", &Worker{Kind: "agy", Model: "gemini-4-neon-xhigh"}, true},
			{"native TUI baked :max model", &Worker{Kind: "claude", Model: "provider/model:max"}, true},
			{"acp bridge default effort", &Worker{Kind: "doubao", Effort: "high"}, true},
			{"standalone ACP plugin", &Worker{Kind: "plug-acp", Effort: "medium"}, true},
			{"codex standard high", &Worker{Kind: "codex", Run: &runHigh}, false},
			{"claude standard medium", &Worker{Kind: "claude", Effort: "medium"}, false},
			{"agy standard medium model", &Worker{Kind: "agy", Model: "gemini-4-neon-medium"}, false},
			{"standalone TUI plugin normal", &Worker{Kind: "plug-tui", Effort: "high"}, false},
		}
		for _, tc := range cases {
			if got := workerWatchdogUsesExtendedQuiet(srv, tc.wk, ""); got != tc.want {
				t.Errorf("%s: workerWatchdogUsesExtendedQuiet = %v, want %v", tc.name, got, tc.want)
			}
		}

		// End-to-end watchdog timing: xhigh codex silent 12m (0 alerts) -> 30m (1 alert) -> 89m (still 1) -> 90m (2 alerts);
		// normal high codex still alerts at 12m.
		runWatchdogScenario := func(t *testing.T, wk *Worker, screen string) (*Super, func(time.Time), func() []*Trigger, map[string]liveAgent) {
			t.Helper()
			var clkMu sync.Mutex
			curNow := t0
			setNow := func(ts time.Time) { clkMu.Lock(); curNow = ts; clkMu.Unlock() }
			sp, _ := newFakeHerdrSuper(t, func(method string, params map[string]any) (any, *HerdrError, bool) {
				if method == "pane.read" {
					return map[string]any{"read": map[string]any{"text": screen}}, nil, false
				}
				return map[string]any{"ok": true}, nil, false
			})
			sp.nowFn = func() time.Time { clkMu.Lock(); defer clkMu.Unlock(); return curNow }
			sp.st.Settings.StallMinutes = 12
			sp.watchdogLocalWorkFn = func(context.Context, string, string) bool { return false }
			sp.mu.Lock()
			sp.installWorkerGenerationLocked(wk)
			sp.initWorkerRetryMapsLocked()
			sp.workerTurnAt[wk.Name] = t0
			sp.mu.Unlock()
			live := map[string]liveAgent{wk.Name: {Name: wk.Name, Pane: wk.PaneID, Kind: wk.Kind, Status: "working"}}
			getWD := func() []*Trigger {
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
			return sp, setNow, getWD, live
		}

		spXHigh, setNowX, getWDX, liveX := runWatchdogScenario(t, &Worker{
			Name: "wk-xhigh", Kind: "codex", Effort: "xhigh", Cwd: t.TempDir(), Thread: mainThread,
			PaneID: "w-xh:p1", WorkspaceID: "w-xh", CreatedBy: routerName, CreatedAt: t0, Status: workerStatusWorking,
		}, "Thinking deeply...\n")
		spXHigh.watchdogAt(ctx, liveX, false, false, t0)
		for _, mins := range []int{12, 29} {
			ts := t0.Add(time.Duration(mins) * time.Minute)
			setNowX(ts)
			spXHigh.watchdogAt(ctx, liveX, false, false, ts)
			if got := len(getWDX()); got != 0 {
				t.Fatalf("xhigh worker false alert at +%dm (got %d)", mins, got)
			}
		}
		ts30 := t0.Add(30 * time.Minute)
		setNowX(ts30)
		spXHigh.watchdogAt(ctx, liveX, false, false, ts30)
		if got := len(getWDX()); got != 1 {
			t.Fatalf("xhigh worker expected 1 alert at +30m, got %d", got)
		}
		ts89 := t0.Add(89 * time.Minute)
		setNowX(ts89)
		spXHigh.watchdogAt(ctx, liveX, false, false, ts89)
		if got := len(getWDX()); got != 1 {
			t.Fatalf("xhigh worker unexpected repeat alert at +89m (59m after first), got %d", got)
		}
		ts90 := t0.Add(90 * time.Minute)
		setNowX(ts90)
		spXHigh.watchdogAt(ctx, liveX, false, false, ts90)
		if got := len(getWDX()); got != 2 {
			t.Fatalf("xhigh worker expected 2nd alert at +90m (60m after first), got %d", got)
		}

		// Standard native TUI (high) keeps 12m baseline unchanged.
		spStd, setNowStd, getWDStd, liveStd := runWatchdogScenario(t, &Worker{
			Name: "wk-std", Kind: "codex", Effort: "high", Cwd: t.TempDir(), Thread: mainThread,
			PaneID: "w-std:p1", WorkspaceID: "w-std", CreatedBy: routerName, CreatedAt: t0, Status: workerStatusWorking,
		}, "Working...\n")
		spStd.watchdogAt(ctx, liveStd, false, false, t0)
		ts12 := t0.Add(12 * time.Minute)
		setNowStd(ts12)
		spStd.watchdogAt(ctx, liveStd, false, false, ts12)
		if got := len(getWDStd()); got != 1 {
			t.Fatalf("standard native TUI expected 12m alert, got %d", got)
		}

		// Fast stale-working API error check MUST still fire within seconds on xhigh worker (not delayed to 30m).
		spErr, setNowErr, _, liveErr := runWatchdogScenario(t, &Worker{
			Name: "wk-xhigh-err", Kind: "claude", Effort: "max", Cwd: t.TempDir(), Thread: mainThread,
			PaneID: "w-xe:p1", WorkspaceID: "w-xe", CreatedBy: routerName, CreatedAt: t0, Status: workerStatusWorking,
		}, "API Error: 400 InputTextSensitiveContentDetected: The request failed because the content may contain sensitive information.\n❯ \n")
		spErr.watchdogAt(ctx, liveErr, false, false, t0)
		tsFast := t0.Add(6 * time.Second)
		setNowErr(tsFast)
		spErr.watchdogAt(ctx, liveErr, false, false, tsFast)
		spErr.mu.Lock()
		errStatus := spErr.st.Workers["wk-xhigh-err"].Status
		lastErr := spErr.st.Workers["wk-xhigh-err"].LastError
		spErr.mu.Unlock()
		if errStatus != workerStatusError || !strings.Contains(lastErr, "InputTextSensitiveContentDetected") {
			t.Fatalf("fast stale API error check delayed or missed on max-effort worker: status=%q lastErr=%q", errStatus, lastErr)
		}
	})
}

func TestHarness1231OneShotWarmGrace5mAndMemGuardSkipGrace(t *testing.T) {
	resetHistoryForTest(t)

	if defaultWorkerOneShotGrace != 5*time.Minute {
		t.Fatalf("defaultWorkerOneShotGrace = %v, want 5m", defaultWorkerOneShotGrace)
	}

	local := &gcMockNode{}
	_, sp := newWorkerGCTestEnv(t, local, nil)
	t.Cleanup(func() { sp.cancelAllWorkerOneShotRetires() })

	t0 := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	curNow := t0
	sp.nowFn = func() time.Time { return curNow }

	local.mu.Lock()
	local.panes = append(local.panes,
		gcMockPane{name: "wk-os-5m", paneID: "w5m:p1", wsID: "w5m", kind: "claude", status: "idle", sess: "sess-os-5m", screen: "❯ "},
	)
	local.mu.Unlock()

	idleAt := t0
	sp.mu.Lock()
	sp.gc.startedAt = t0.Add(-15 * time.Minute)
	sp.st.Settings.WorkerIdleGCMinutes = 120
	sp.st.Settings.EngineMaxConcurrent = map[string]int{"claude": 1}
	w := &Worker{
		Name: "wk-os-5m", Kind: "claude", Cwd: sp.dir, Thread: mainThread,
		PaneID: "w5m:p1", WorkspaceID: "w5m", Session: "sess-os-5m",
		CreatedBy: routerName, CreatedAt: t0.Add(-2 * time.Minute),
		Status: workerStatusDone, IdleSince: &idleAt,
		OneShot: true, ReportAt: t0, ReportDoneAt: t0, LastReport: "completed",
	}
	sp.installWorkerGenerationLocked(w)
	activeSlots := sp.activeEngineWorkersLocked("claude", "")
	sp.mu.Unlock()
	if activeSlots != 0 {
		t.Fatalf("done oneshot worker must release engine concurrency slot immediately, got %d", activeSlots)
	}

	live := map[string]liveAgent{"wk-os-5m": {Pane: "w5m:p1", Status: "idle", Session: "sess-os-5m"}}
	answered := map[string]bool{"": true}

	// At +3m (past old 2m, inside new 5m warm grace): stays warm under normal memory.
	curNow = t0.Add(3 * time.Minute)
	if closed := sp.runWorkerGCSweep(context.Background(), live, answered, curNow); closed != 0 {
		t.Fatalf("routine GC hibernated oneshot worker at +3m (inside 5m grace): closed=%d", closed)
	}

	// Under mem_guard emergency pressure, skipGrace=true still hibernates immediately (even at +3m < 5m).
	if closed := sp.runEmergencyWorkerGCSweep(context.Background(), live, answered, "", memWarnIdleLimit, "warning", curNow); closed != 1 {
		t.Fatalf("mem_guard emergency GC closed=%d, want 1 (immediate 0s skipGrace)", closed)
	}
	sp.mu.Lock()
	hibernated := w.Ended && w.Session == "sess-os-5m"
	sp.mu.Unlock()
	if !hibernated {
		t.Fatalf("expected lossless hibernation under mem_guard, got ended=%v session=%q", w.Ended, w.Session)
	}
}

func TestHarness1231ACPSerialTurnHintQueueStalledDedupAndSensitiveRefusal(t *testing.T) {
	t.Parallel()

	t.Run("superSend attaches serial_turn and explicit steering hint only for working ACP workers when queued", func(t *testing.T) {
		t.Parallel()
		const wantHint = "ACP engine is single-turn serial; queued until turn ends (use send --interrupt to steer now)"

		sp, _ := newFakeHerdrSuper(t, func(method string, params map[string]any) (any, *HerdrError, bool) {
			switch method {
			case "agent.get":
				paneID, _ := params["target"].(string)
				switch paneID {
				case "w-acp-busy:p1":
					return map[string]any{"agent": map[string]any{"pane_id": paneID, "agent": "doubao", "agent_status": "working"}}, nil, false
				case "w-plug-busy:p1":
					return map[string]any{"agent": map[string]any{"pane_id": paneID, "agent": "plug-acp", "agent_status": "working"}}, nil, false
				case "w-acp-idle:p1":
					return map[string]any{"agent": map[string]any{"pane_id": paneID, "agent": "doubao", "agent_status": "idle"}}, nil, false
				case "w-tui-busy:p1":
					return map[string]any{"agent": map[string]any{"pane_id": paneID, "agent": "codex", "agent_status": "working"}}, nil, false
				}
			case "pane.send_keys", "agent.prompt":
				return map[string]any{"ok": true}, nil, false
			}
			return map[string]any{"ok": true}, nil, false
		})
		sp.dir = t.TempDir()
		agentsDir := filepath.Join(sp.dir, "agents")
		if err := os.MkdirAll(agentsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(agentsDir, "plug-acp.json"), []byte(`{"id":"plug-acp","label":"Plug ACP","protocol":"acp","command":"echo"}`), 0o600); err != nil {
			t.Fatal(err)
		}

		now := sp.now()
		sp.mu.Lock()
		for _, w := range []*Worker{
			{Name: "acp-busy", Kind: "doubao", PaneID: "w-acp-busy:p1", WorkspaceID: "w-acp-busy", Thread: mainThread, Status: workerStatusWorking, CreatedAt: now},
			{Name: "plug-busy", Kind: "plug-acp", PaneID: "w-plug-busy:p1", WorkspaceID: "w-plug-busy", Thread: mainThread, Status: workerStatusWorking, CreatedAt: now},
			{Name: "acp-idle", Kind: "doubao", PaneID: "w-acp-idle:p1", WorkspaceID: "w-acp-idle", Thread: mainThread, Status: workerStatusIdle, CreatedAt: now},
			{Name: "tui-busy", Kind: "codex", PaneID: "w-tui-busy:p1", WorkspaceID: "w-tui-busy", Thread: mainThread, Status: workerStatusWorking, CreatedAt: now},
		} {
			sp.installWorkerGenerationLocked(w)
		}
		sp.mu.Unlock()

		postSend := func(payload string) (int, map[string]any) {
			req := httptest.NewRequest(http.MethodPost, "/api/super/send", strings.NewReader(payload))
			rec := httptest.NewRecorder()
			sp.s.superSend(rec, req)
			var m map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
				t.Fatalf("decode superSend(%s): %v (%s)", payload, err, rec.Body.String())
			}
			return rec.Code, m
		}

		// 1) Working ACP bridge with default if_busy=warn -> serial_turn=true + serial_turn_hint + busy_warning includes hint.
		code, resp := postSend(`{"to":"acp-busy","text":"pivot approach"}`)
		if code != http.StatusAccepted || resp["serial_turn"] != true || resp["serial_turn_hint"] != wantHint {
			t.Fatalf("acp-busy warn: code=%d resp=%+v", code, resp)
		}
		if bw, _ := resp["busy_warning"].(string); !strings.Contains(bw, wantHint) {
			t.Fatalf("acp-busy busy_warning missing serial hint: %q", bw)
		}

		// 2) Working standalone ACP plugin with if_busy=queue -> serial_turn=true + serial_turn_hint, no busy_warning.
		code, resp = postSend(`{"to":"plug-busy","text":"queued note","if_busy":"queue"}`)
		if code != http.StatusAccepted || resp["serial_turn"] != true || resp["serial_turn_hint"] != wantHint {
			t.Fatalf("plug-busy queue: code=%d resp=%+v", code, resp)
		}
		if _, hasWarn := resp["busy_warning"]; hasWarn {
			t.Fatalf("if_busy=queue must not emit busy_warning, got %+v", resp)
		}

		// 3) Working ACP with if_busy=fail -> 409, not queued, must NOT claim queued serial_turn.
		code, resp = postSend(`{"to":"acp-busy","text":"reject if busy","if_busy":"fail"}`)
		if code != http.StatusConflict {
			t.Fatalf("acp-busy fail: code=%d, want 409", code)
		}
		if _, hasSerial := resp["serial_turn"]; hasSerial {
			t.Fatalf("if_busy=fail must not set serial_turn, got %+v", resp)
		}

		// 4) Idle ACP worker -> no serial_turn.
		code, resp = postSend(`{"to":"acp-idle","text":"fresh task"}`)
		if code != http.StatusAccepted {
			t.Fatalf("acp-idle: code=%d, want 202", code)
		}
		if _, hasSerial := resp["serial_turn"]; hasSerial {
			t.Fatalf("idle ACP worker must not set serial_turn, got %+v", resp)
		}

		// 5) Working native TUI (codex) -> no serial_turn.
		code, resp = postSend(`{"to":"tui-busy","text":"follow up"}`)
		if code != http.StatusAccepted {
			t.Fatalf("tui-busy: code=%d, want 202", code)
		}
		if _, hasSerial := resp["serial_turn"]; hasSerial {
			t.Fatalf("native TUI worker must not set serial_turn, got %+v", resp)
		}
	})

	t.Run("queue_stalled dedup persists via Trigger.Meta across hub restarts and stays read-only on non-scan", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		baseNow := time.Date(2026, 12, 31, 13, 0, 0, 0, time.UTC)

		openHub := func(now time.Time) *Super {
			srv := &Server{home: dir}
			sp, err := newSuper(srv, dir)
			if err != nil {
				t.Fatalf("newSuper: %v", err)
			}
			t.Cleanup(func() {
				sp.closeReadDB()
				if sp.db != nil {
					_ = sp.db.Close()
				}
			})
			srv.sup = sp
			cur := now
			sp.nowFn = func() time.Time { return cur }
			sp.mu.Lock()
			disableRoutinesForTest(&sp.st.Settings)
			sp.mu.Unlock()
			return sp
		}

		countStalled := func(sp *Super) []*Trigger {
			sp.mu.Lock()
			defer sp.mu.Unlock()
			var out []*Trigger
			for _, tr := range sp.st.Triggers {
				if tr != nil && tr.Meta[triggerMetaKind] == workerTriggerQueueStalled {
					out = append(out, tr)
				}
			}
			return out
		}

		// Hub incarnation 1: enqueue message for working worker, verify read-only scan=false does not mutate Meta,
		// then scan past 3m to fire exactly 1 queue_stalled alert and flush to SQLite.
		sp1 := openHub(baseNow)
		sp1.mu.Lock()
		sp1.installWorkerGenerationLocked(&Worker{
			Name: "wk-serial", Kind: "doubao", Thread: mainThread, Status: workerStatusWorking, CreatedAt: baseNow,
		})
		sp1.mu.Unlock()
		queued := sp1.Ingest("router", mainThread, routerName, "please pivot", "", "wk-serial", "")
		sp1.flush()

		tAfter4m := baseNow.Add(4 * time.Minute)
		sp1.nowFn = func() time.Time { return tAfter4m }
		sp1.mu.Lock()
		_ = sp1.queueTimeoutsLocked(false)
		hasMetaBeforeScan := triggerQueueStalledNotified(queued, "wk-serial")
		sp1.mu.Unlock()
		if hasMetaBeforeScan {
			t.Fatal("read-only queueTimeoutsLocked(false) must not mutate Trigger.Meta")
		}

		sp1.scanQueueTimeouts()
		if got := len(countStalled(sp1)); got != 1 {
			t.Fatalf("incarnation 1 expected 1 queue_stalled alert, got %d", got)
		}
		sp1.mu.Lock()
		if !triggerQueueStalledNotified(queued, "wk-serial") {
			sp1.mu.Unlock()
			t.Fatalf("queued trigger missing persisted queue_stalled_notified meta: %+v", queued.Meta)
		}
		sp1.mu.Unlock()
		sp1.flush()
		sp1.closeReadDB()
		_ = sp1.db.Close()
		sp1.db = nil

		// Hub incarnation 2 (fresh in-memory queueStalledNotified map after hot-restart):
		// rescanning past 6m must NOT emit a duplicate queue_stalled alert.
		sp2 := openHub(baseNow.Add(6 * time.Minute))
		sp2.scanQueueTimeouts()
		sp2.scanQueueTimeouts()
		if got := len(countStalled(sp2)); got != 1 {
			t.Fatalf("after restart expected still 1 queue_stalled alert (deduped via Trigger.Meta), got %d", got)
		}
	})

	t.Run("sensitive content refusal pattern matches upstream codes and banners without false-triggering prose", func(t *testing.T) {
		t.Parallel()
		positive := []string{
			"InputTextSensitiveContentDetected: The request failed because the content may contain sensitive information.",
			"OutputTextSensitiveContentDetected: The response failed because the content may contain sensitive information.",
			`API Error: 400 {"error":{"code":"InputTextSensitiveContentDetected","message":"The request failed because the content may contain sensitive information."}}`,
			"API Error: 400 The request failed because the content may contain sensitive information.",
			"Error: request failed because content may contain sensitive information.",
			"The request failed because the input text may contain sensitive information.",
			"The response failed because output text may contain sensitive information.",
			"The request failed because the input image may contain sensitive information.",
		}
		for _, msg := range positive {
			cls := classifyWorkerAPIError(msg)
			if cls.Retryable || !cls.ContentBlocked || cls.Kind != engineFailRefusal {
				t.Errorf("classifyWorkerAPIError(%q) = %+v, want Retryable=false ContentBlocked=true Kind=%q", msg, cls, engineFailRefusal)
			}
			if got := classifyEngineFailureKind(msg); got != engineFailRefusal {
				t.Errorf("classifyEngineFailureKind(%q) = %q, want %q", msg, got, engineFailRefusal)
			}
		}

		unprefixedBanners := []string{
			"InputTextSensitiveContentDetected: The request failed because the content may contain sensitive information.",
			"The request failed because the content may contain sensitive information.",
			"The request failed because the input text may contain sensitive information.",
			"The response failed because output text may contain sensitive information.",
			"The request failed because the input image may contain sensitive information.",
		}
		for _, banner := range append([]string{
			"⚠ InputTextSensitiveContentDetected: The request failed because the content may contain sensitive information.",
			"API Error: 400 InputTextSensitiveContentDetected: The request failed because the content may contain sensitive information.",
		}, unprefixedBanners...) {
			if !isContentBlockErrorBanner(banner) {
				t.Errorf("isContentBlockErrorBanner(%q) = false, want true", banner)
			}
		}

		// End-to-end capture of unprefixed sensitive-content refusal banners across
		// workerSummaryError, agentStopLine, and detectWorkerStaleAPIErrorWithLines.
		sp, _, _ := newPendingTestEnv(t)
		w := &Worker{Name: "wk-refuse", Kind: "doubao", Thread: mainThread, Status: workerStatusWorking, CreatedAt: sp.now()}
		sp.mu.Lock()
		sp.installWorkerGenerationLocked(w)
		sp.mu.Unlock()

		for _, banner := range unprefixedBanners {
			if got := workerSummaryError(banner); got == "" {
				t.Errorf("workerSummaryError(%q) = empty, want captured refusal banner", banner)
			}
			screen := banner + "\n❯ \n"
			if got := agentStopLine(screen, banner); got == "" {
				t.Errorf("agentStopLine(screen, banner) = empty for %q, want captured refusal banner", banner)
			}
			if got := agentStopLine("⏺ "+banner+"\n❯ \n", ""); got == "" {
				t.Errorf("agentStopLine(bulleted screen, empty) = empty for %q, want captured refusal banner", banner)
			}
			info, ok := sp.detectWorkerStaleAPIErrorWithLines(context.Background(), w, screen, "", nil)
			if !ok || info.Kind != engineFailRefusal || info.Retryable || !info.ContentBlocked {
				t.Errorf("detectWorkerStaleAPIErrorWithLines(%q) = (%+v, %v), want ok=true refusal non-retryable ContentBlocked=true", banner, info, ok)
			}
		}

		// Ordinary prose must NOT false-trigger classification, banner detection, or stale API detection.
		for _, benign := range []string{
			"Note: this file's content may contain sensitive information, so do not commit it.",
			"Note: the input text may contain sensitive information, so mask tokens before logging.",
			"Warning: output text may contain sensitive information in debug mode.",
			"Warning: logs may contain sensitive information and should be redacted.",
			"Ensure exported content does not contain sensitive information.",
		} {
			if isWorkerContentBlockedError(benign) {
				t.Errorf("isWorkerContentBlockedError(%q) = true, want false", benign)
			}
			if isContentBlockErrorBanner(benign) {
				t.Errorf("isContentBlockErrorBanner(%q) = true, want false", benign)
			}
			if got := workerSummaryError(benign); got != "" {
				t.Errorf("workerSummaryError(%q) = %q, want empty", benign, got)
			}
			if got := agentStopLine("⏺ "+benign+"\n❯ \n", benign); got != "" {
				t.Errorf("agentStopLine(%q) = %q, want empty", benign, got)
			}
			if info, ok := sp.detectWorkerStaleAPIErrorWithLines(context.Background(), w, benign+"\n❯ \n", "", nil); ok {
				t.Errorf("detectWorkerStaleAPIErrorWithLines(%q) = (%+v, true), want false", benign, info)
			}
		}

		// Narrative assistant prose referencing the error code must not trigger banner/summary/stop/stale false alarms.
		prose := "I added unit tests covering InputTextSensitiveContentDetected and input text may contain sensitive information refusals."
		if isContentBlockErrorBanner(prose) {
			t.Errorf("isContentBlockErrorBanner(prose) = true, want false")
		}
		if got := workerSummaryError(prose); got != "" {
			t.Errorf("workerSummaryError(prose) = %q, want empty", got)
		}
		if got := agentStopLine("⏺ "+prose+"\n❯ ", prose); got != "" {
			t.Errorf("agentStopLine(prose) = %q, want empty", got)
		}
		if info, ok := sp.detectWorkerStaleAPIErrorWithLines(context.Background(), w, prose+"\n❯ \n", "", nil); ok {
			t.Errorf("detectWorkerStaleAPIErrorWithLines(prose) = (%+v, true), want false", info)
		}

		// failWorkerAPIErrorLocked emits tainted-session refusal guidance + failure_class=refusal metadata.
		sp.mu.Lock()
		ok := sp.failWorkerAPIErrorLocked(w, "InputTextSensitiveContentDetected: The request failed because the input text may contain sensitive information.", "⚠ InputTextSensitiveContentDetected", 0)
		var lastTrig *Trigger
		if len(sp.st.Triggers) > 0 {
			lastTrig = sp.st.Triggers[len(sp.st.Triggers)-1]
		}
		sp.mu.Unlock()
		if !ok || lastTrig == nil {
			t.Fatalf("failWorkerAPIErrorLocked failed: ok=%v trig=%v", ok, lastTrig)
		}
		if lastTrig.Meta["failure_class"] != engineFailRefusal || !strings.Contains(lastTrig.Text, "upstream content/safety block") {
			t.Fatalf("unexpected refusal trigger: meta=%+v text=%q", lastTrig.Meta, lastTrig.Text)
		}
	})
}
