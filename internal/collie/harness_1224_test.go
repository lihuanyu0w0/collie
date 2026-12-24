package collie

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestHarness1224PostReportTimestampTruthAndOneShotSemantics(t *testing.T) {
	t.Parallel()

	t.Run("timestamped transcript uses reportAt as single truth and ignores stale probes", func(t *testing.T) {
		t.Parallel()
		t0 := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
		turnAt := t0.Add(-3 * time.Minute)

		// Reproduce 21-135s old `--help` / truncated `--…` probes followed by an
		// indirect closing script invocation right before reportAt.
		msgs := []*Message{
			{Kind: "user", Text: "run audit and report", StartedAt: turnAt.UnixMilli()},
			{
				Kind: "tool", Name: "Bash", Category: "command",
				Input:      "collie report --…",
				StartedAt:  t0.Add(-135 * time.Second).UnixMilli(),
				DurationMs: 250,
			},
			{
				Kind: "tool", Name: "Bash", Category: "command",
				Input:      "collie report --help",
				Output:     "Usage of report:\n  -done\n    \tsignal completion\n",
				StartedAt:  t0.Add(-45 * time.Second).UnixMilli(),
				DurationMs: 120,
			},
			{
				Kind: "tool", Name: "Bash", Category: "command",
				Input:      "collie report -h",
				StartedAt:  t0.Add(-21 * time.Second).UnixMilli(),
				DurationMs: 90,
			},
			{
				Kind: "tool", Name: "Bash", Category: "command",
				Input:      "python3 /tmp/emit_report.py",
				StartedAt:  t0.Add(-375 * time.Millisecond).UnixMilli(),
				DurationMs: 323, // ends at reportAt - 52ms
			},
			{
				Kind: "tool", Name: "update_steps", Category: "other",
				Input:      `{"steps":[{"title":"Done","status":"done"}]}`,
				StartedAt:  t0.Add(2 * time.Second).UnixMilli(),
				DurationMs: 20,
			},
			{Kind: "assistant", Text: "Completed and reported.", StartedAt: t0.Add(3 * time.Second).UnixMilli()},
		}
		if transcriptHasPostReportWork(msgs, t0, turnAt) {
			t.Fatalf("stale --help / --… probes before indirect closing report must NOT trigger post-report work")
		}

		// Earlier genuine mid-turn report followed by work and a final indirect closing report.
		twoPhase := []*Message{
			{Kind: "user", Text: "two-phase job", StartedAt: turnAt.UnixMilli()},
			{
				Kind: "tool", Name: "Bash", Category: "command",
				Input:      `collie report "phase 1 done"`,
				StartedAt:  t0.Add(-60 * time.Second).UnixMilli(),
				DurationMs: 150,
			},
			{
				Kind: "tool", Name: "Edit", Category: "edit",
				Input:      "main.go",
				StartedAt:  t0.Add(-30 * time.Second).UnixMilli(),
				DurationMs: 200,
			},
			{
				Kind: "tool", Name: "Bash", Category: "command",
				Input:      "bash /tmp/final_report.sh",
				StartedAt:  t0.Add(-200 * time.Millisecond).UnixMilli(),
				DurationMs: 180,
			},
			{Kind: "assistant", Text: "Done.", StartedAt: t0.Add(2 * time.Second).UnixMilli()},
		}
		if transcriptHasPostReportWork(twoPhase, t0, turnAt) {
			t.Fatalf("earlier phase-1 report + final indirect closing report must NOT trigger post-report work")
		}

		// Minor positive clock skew on the indirect report command itself stays false.
		skewedReport := []*Message{
			{Kind: "user", Text: "quick check", StartedAt: turnAt.UnixMilli()},
			{
				Kind: "tool", Name: "Bash", Category: "command",
				Input:      "git status",
				StartedAt:  t0.Add(-1000 * time.Millisecond).UnixMilli(),
				DurationMs: 200,
			},
			{
				Kind: "tool", Name: "Bash", Category: "command",
				Input:      "python3 /tmp/emit_report.py",
				StartedAt:  t0.Add(400 * time.Millisecond).UnixMilli(),
				DurationMs: 100,
			},
		}
		if transcriptHasPostReportWork(skewedReport, t0, turnAt) {
			t.Fatalf("minor positive clock skew on report command itself must NOT false-trigger")
		}
	})

	t.Run("timestamped transcript detects every genuine post-report work pattern", func(t *testing.T) {
		t.Parallel()
		t0 := time.Date(2026, 12, 24, 10, 5, 0, 0, time.UTC)
		turnAt := t0.Add(-time.Minute)

		cases := []struct {
			name string
			msgs []*Message
		}{
			{
				name: "new Write tool at reportAt + 4.5s",
				msgs: []*Message{
					{Kind: "user", Text: "work", StartedAt: turnAt.UnixMilli()},
					{Kind: "tool", Name: "Bash", Category: "command", Input: "python3 /tmp/rep.py", StartedAt: t0.Add(-200 * time.Millisecond).UnixMilli(), DurationMs: 150},
					{Kind: "tool", Name: "Write", Category: "edit", Input: "out.txt", StartedAt: t0.Add(4500 * time.Millisecond).UnixMilli(), DurationMs: 100},
				},
			},
			{
				name: "long tool started before reportAt extending past postReportLongToolMs",
				msgs: []*Message{
					{Kind: "user", Text: "work", StartedAt: turnAt.UnixMilli()},
					{Kind: "tool", Name: "Bash", Category: "command", Input: "cat /tmp/script.sh | sh", StartedAt: t0.Add(-3 * time.Second).UnixMilli(), DurationMs: (15 * time.Second).Milliseconds()},
				},
			},
			{
				name: "sibling parallel tool started earlier and still running >5s after reportAt",
				msgs: []*Message{
					{Kind: "user", Text: "work", StartedAt: turnAt.UnixMilli()},
					{Kind: "tool", Name: "Bash", Category: "command", Input: "go test ./...", StartedAt: t0.Add(-8 * time.Second).UnixMilli(), DurationMs: (20 * time.Second).Milliseconds()},
					{Kind: "tool", Name: "Bash", Category: "command", Input: `collie report "tests running"`, StartedAt: t0.Add(-100 * time.Millisecond).UnixMilli(), DurationMs: 80},
				},
			},
			{
				name: "fast post-report Edit tool at reportAt + 500ms",
				msgs: []*Message{
					{Kind: "user", Text: "work", StartedAt: turnAt.UnixMilli()},
					{Kind: "tool", Name: "Bash", Category: "command", Input: `collie report "phase 1"`, StartedAt: t0.UnixMilli(), DurationMs: 100},
					{Kind: "tool", Name: "Edit", Category: "edit", Input: "a.go", StartedAt: t0.Add(500 * time.Millisecond).UnixMilli(), DurationMs: 200},
				},
			},
			{
				name: "fast post-report Bash command after collie report at reportAt",
				msgs: []*Message{
					{Kind: "user", Text: "work", StartedAt: turnAt.UnixMilli()},
					{Kind: "tool", Name: "Bash", Category: "command", Input: `collie report "phase 1"`, StartedAt: t0.UnixMilli(), DurationMs: 100},
					{Kind: "tool", Name: "Bash", Category: "command", Input: "go test ./...", StartedAt: t0.Add(500 * time.Millisecond).UnixMilli(), DurationMs: 300},
				},
			},
			{
				name: "post-report interactive ask at reportAt + 3s",
				msgs: []*Message{
					{Kind: "user", Text: "work", StartedAt: turnAt.UnixMilli()},
					{Kind: "tool", Name: "Bash", Category: "command", Input: `collie report "ready"`, StartedAt: t0.Add(-100 * time.Millisecond).UnixMilli(), DurationMs: 80},
					{Kind: "ask", Text: "Proceed?", StartedAt: t0.Add(3 * time.Second).UnixMilli()},
				},
			},
			{
				name: "new user turn at reportAt + 2.5s",
				msgs: []*Message{
					{Kind: "user", Text: "first", StartedAt: turnAt.UnixMilli()},
					{Kind: "tool", Name: "Bash", Category: "command", Input: `collie report "done"`, StartedAt: t0.Add(-100 * time.Millisecond).UnixMilli(), DurationMs: 80},
					{Kind: "user", Text: "follow-up", StartedAt: t0.Add(2500 * time.Millisecond).UnixMilli()},
				},
			},
		}
		for _, tc := range cases {
			if !transcriptHasPostReportWork(tc.msgs, t0, turnAt) {
				t.Errorf("%s: transcriptHasPostReportWork = false, want true", tc.name)
			}
		}
	})

	t.Run("timeless fallback and isCollieReportTool exclude truncated ellipsis and standalone help output", func(t *testing.T) {
		t.Parallel()
		t0 := time.Date(2026, 12, 24, 10, 10, 0, 0, time.UTC)

		for _, excluded := range []*Message{
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report --…"},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report --..."},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report --he…"},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report -…"},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report …"},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report --done --…"},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report --worker wk-1 --…"},
			{
				Kind: "tool", Name: "Bash", Category: "command",
				Input:  `collie report --done "status"`,
				Output: "Usage of report:\n  -done\n    \tsignal completion\n  -worker string\n",
			},
		} {
			if isCollieReportTool(excluded) {
				t.Fatalf("isCollieReportTool(%q, out=%q) = true, want false", excluded.Input, excluded.Output)
			}
		}

		for _, included := range []*Message{
			{Kind: "tool", Name: "Bash", Category: "command", Input: `collie report --done "All done…"`},
			{Kind: "tool", Name: "Bash", Category: "command", Input: `collie report --done "Fixed --help output..."`},
			{
				Kind: "tool", Name: "Bash", Category: "command",
				Input:  `collie report --help && collie report --done "Shipped"`,
				Output: "Usage of report:\n  -done\nok\n",
			},
		} {
			if !isCollieReportTool(included) {
				t.Fatalf("isCollieReportTool(%q) = false, want true", included.Input)
			}
		}

		// Timeless (StartedAt == 0) transcript with truncated probe + Edit + real report -> false.
		timelessClosing := []*Message{
			{Kind: "user", Text: "do job"},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report --…"},
			{Kind: "tool", Name: "Edit", Category: "edit", Input: "x.go"},
			{Kind: "tool", Name: "Bash", Category: "command", Input: `collie report --done "All done"`},
			{Kind: "tool", Name: "update_steps", Category: "other"},
			{Kind: "assistant", Text: "Done."},
		}
		if transcriptHasPostReportWork(timelessClosing, t0, time.Time{}) {
			t.Fatalf("timeless closing transcript must return false")
		}

		// Timeless transcript with only truncated probe + Edit (no real report) -> false.
		timelessProbeOnly := []*Message{
			{Kind: "user", Text: "do job"},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report --…"},
			{Kind: "tool", Name: "Edit", Category: "edit", Input: "x.go"},
		}
		if transcriptHasPostReportWork(timelessProbeOnly, t0, time.Time{}) {
			t.Fatalf("timeless transcript with only truncated --… probe must NOT match probe as report")
		}

		// Timeless transcript with real report followed by Edit -> true.
		timelessPostWork := []*Message{
			{Kind: "user", Text: "do job"},
			{Kind: "tool", Name: "Bash", Category: "command", Input: `collie report "phase 1"`},
			{Kind: "tool", Name: "Edit", Category: "edit", Input: "y.go"},
		}
		if !transcriptHasPostReportWork(timelessPostWork, t0, time.Time{}) {
			t.Fatalf("timeless transcript with Edit after real collie report must return true")
		}
	})

	t.Run("oneshot intermediate report does not pre-tag or early-retire while --done and settled weak models still hibernate", func(t *testing.T) {
		t.Parallel()
		_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
			{name: "wk-mid", paneID: "w1:p1", wsID: "w1", kind: "claude", status: "idle", session: "sess-mid", screen: "> "},
			{name: "wk-weak", paneID: "w2:p1", wsID: "w2", kind: "claude", status: "idle", session: "sess-weak", screen: "> "},
			{name: "wk-done-idle", paneID: "w3:p1", wsID: "w3", kind: "claude", status: "idle", session: "sess-done-idle", screen: "> "},
		})
		sp.workerOneShotGrace = 40 * time.Millisecond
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
		_ = mock

		now := time.Date(2026, 12, 24, 11, 0, 0, 0, time.UTC)
		sp.nowFn = func() time.Time { return now }

		sp.mu.Lock()
		wkMid := &Worker{
			Name: "wk-mid", Kind: "claude", Cwd: sp.dir, Thread: mainThread,
			PaneID: "w1:p1", WorkspaceID: "w1", Session: "sess-mid",
			Status: workerStatusIdle, OneShot: true, CreatedAt: now.Add(-time.Minute),
		}
		sp.installWorkerGenerationLocked(wkMid)
		wkWeak := &Worker{
			Name: "wk-weak", Kind: "claude", Cwd: sp.dir, Thread: mainThread,
			PaneID: "w2:p1", WorkspaceID: "w2", Session: "sess-weak",
			Status: workerStatusWorking, OneShot: true, CreatedAt: now.Add(-time.Minute),
		}
		sp.installWorkerGenerationLocked(wkWeak)
		wkDoneIdle := &Worker{
			Name: "wk-done-idle", Kind: "claude", Cwd: sp.dir, Thread: mainThread,
			PaneID: "w3:p1", WorkspaceID: "w3", Session: "sess-done-idle",
			Status: workerStatusIdle, OneShot: true, CreatedAt: now.Add(-time.Minute),
		}
		sp.installWorkerGenerationLocked(wkDoneIdle)
		sp.mu.Unlock()

		// 1) Even at idle boundary, w.OneShot && !done must NOT immediately arm retire or tag auto-hibernating.
		if err := sp.reportWorkerWithOpts("wk-mid", "", "stage 1 progress", false); err != nil {
			t.Fatalf("report wk-mid: %v", err)
		}
		sp.mu.Lock()
		trMid := sp.st.Triggers[len(sp.st.Triggers)-1]
		midState := sp.resolveRouterReportOneShotStateLocked(trMid)
		midArmed := sp.workerOneShotRetireArmedLocked("wk-mid")
		midDoneMeta := trMid.Meta[triggerMetaReportDone]
		sp.mu.Unlock()
		if midState != "" || midArmed || midDoneMeta != "" || trMid.Meta[triggerMetaOneShotState] != "" {
			t.Fatalf("wk-mid without --done must not pre-tag/arm: state=%q armed=%v meta=%v", midState, midArmed, trMid.Meta)
		}
		time.Sleep(120 * time.Millisecond)
		sp.mu.Lock()
		if wkMid.Ended || wkMid.Hibernating {
			sp.mu.Unlock()
			t.Fatalf("wk-mid must stay alive when not settled after non-done report: %+v", wkMid)
		}
		sp.mu.Unlock()

		// 2) Weak model forgets --done while working: not tagged yet, but once workerSettled
		// confirms clean closing settle, retire IS armed and tagged auto-hibernating -> hibernated.
		if err := sp.reportWorkerWithOpts("wk-weak", "", "final summary without --done", false); err != nil {
			t.Fatalf("report wk-weak: %v", err)
		}
		sp.mu.Lock()
		trWeak := sp.st.Triggers[len(sp.st.Triggers)-1]
		if got := sp.resolveRouterReportOneShotStateLocked(trWeak); got != "" {
			sp.mu.Unlock()
			t.Fatalf("wk-weak before settle state = %q, want empty", got)
		}
		sp.mu.Unlock()

		sp.testSettleWorker(context.Background(), wkWeak, false, workerStatusIdle, false)
		sp.mu.Lock()
		armedAfterSettle := sp.workerOneShotRetireArmedLocked("wk-weak")
		stateAfterSettle := sp.resolveRouterReportOneShotStateLocked(trWeak)
		sp.mu.Unlock()
		if !armedAfterSettle || stateAfterSettle != "auto-hibernating" {
			t.Fatalf("wk-weak after clean settle: armed=%v state=%q, want true/auto-hibernating", armedAfterSettle, stateAfterSettle)
		}

		// 3) Explicit --done while already idle arms immediately and records report_done=1.
		if err := sp.reportWorkerWithOpts("wk-done-idle", "", "all complete", true); err != nil {
			t.Fatalf("report wk-done-idle --done: %v", err)
		}
		sp.mu.Lock()
		trDone := sp.st.Triggers[len(sp.st.Triggers)-1]
		doneState := sp.resolveRouterReportOneShotStateLocked(trDone)
		doneArmed := sp.workerOneShotRetireArmedLocked("wk-done-idle")
		doneMeta := trDone.Meta[triggerMetaReportDone]
		sp.mu.Unlock()
		if doneMeta != "1" || doneState != "auto-hibernating" || !doneArmed {
			t.Fatalf("wk-done-idle --done: doneMeta=%q state=%q armed=%v, want 1/auto-hibernating/true", doneMeta, doneState, doneArmed)
		}

		// 4) Subsequent non-done progress report cancels stale retire timer cleanly.
		if err := sp.reportWorkerWithOpts("wk-done-idle", "", "reopened phase 2", false); err != nil {
			t.Fatalf("report wk-done-idle follow-up: %v", err)
		}
		sp.mu.Lock()
		trReopen := sp.st.Triggers[len(sp.st.Triggers)-1]
		reopenArmed := sp.workerOneShotRetireArmedLocked("wk-done-idle")
		reopenState := sp.resolveRouterReportOneShotStateLocked(trReopen)
		sp.mu.Unlock()
		if reopenArmed || reopenState != "" {
			t.Fatalf("non-done follow-up report must cancel prior retire: armed=%v state=%q", reopenArmed, reopenState)
		}
	})
}

func TestHarness1224PluginDefaultEffortsAndPiContextWindow(t *testing.T) {
	t.Run("resolvePluginEffort enforces explicit > EngineDefaultEfforts > manifestDefault and supports_effort=false", func(t *testing.T) {
		t.Parallel()
		cfg := map[string]string{"custom-acp": "xhigh", "no-eff": "max"}

		if got := resolvePluginEffort("custom-acp", "m1", "low", true, "medium", cfg); got != "low" {
			t.Fatalf("explicit effort = %q, want low", got)
		}
		if got := resolvePluginEffort("custom-acp", "m1", "", true, "medium", cfg); got != "xhigh" {
			t.Fatalf("configured EngineDefaultEfforts = %q, want xhigh", got)
		}
		if got := resolvePluginEffort("custom-acp", "m1", "default", true, "medium", cfg); got != "xhigh" {
			t.Fatalf("explicit default -> configured EngineDefaultEfforts = %q, want xhigh", got)
		}
		if got := resolvePluginEffort("custom-acp", "m1", "", true, "medium", nil); got != "medium" {
			t.Fatalf("manifest fallback = %q, want medium", got)
		}
		if got := resolvePluginEffort("custom-acp", "m1", "", true, "", nil); got != "" {
			t.Fatalf("no defaults = %q, want empty", got)
		}
		if got := resolvePluginEffort("no-eff", "m1", "high", false, "medium", cfg); got != "" {
			t.Fatalf("supports_effort=false with explicit/configured/manifest = %q, want empty", got)
		}
	})

	t.Run("standalone plugins inherit EngineDefaultEfforts across router args, display state, /api/models, worker spawn and relaunch", func(t *testing.T) {
		home := t.TempDir()
		dataDir := filepath.Join(home, ".collie")
		agentsDir := filepath.Join(dataDir, "agents")
		if err := os.MkdirAll(agentsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		fakeBin := filepath.Join(home, "fake-plugin-cli")
		if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		writeManifest := func(filename string, spec map[string]any) {
			t.Helper()
			b, err := json.Marshal(spec)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(agentsDir, filename), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		writeManifest("demo-acp.json", map[string]any{
			"id":             "demo-acp",
			"protocol":       "acp",
			"command":        fakeBin,
			"efforts":        []string{"low", "medium", "high", "xhigh"},
			"default_effort": "medium",
		})
		writeManifest("demo-tui.json", map[string]any{
			"id":             "demo-tui",
			"protocol":       "tui",
			"command":        fakeBin,
			"detect_as":      "none",
			"effort_flag":    "--think",
			"effort_env":     "DEMO_TUI_EFFORT",
			"efforts":        []string{"low", "high", "xhigh"},
			"default_effort": "high",
		})
		writeManifest("demo-noeff.json", map[string]any{
			"id":              "demo-noeff",
			"protocol":        "acp",
			"command":         fakeBin,
			"supports_effort": false,
			"default_effort":  "high",
		})
		invalidateAgentPluginCatalogCache()
		t.Cleanup(invalidateAgentPluginCatalogCache)

		var mu sync.Mutex
		var sentCmdLines []string
		lastAgentKind := "demo-acp"
		sp, _ := newFakeHerdrSuper(t, func(method string, params map[string]any) (any, *HerdrError, bool) {
			switch method {
			case "workspace.create":
				return map[string]any{
					"workspace": map[string]any{"workspace_id": "ws-plug"},
					"root_pane": map[string]any{"pane_id": "ws-plug:p1"},
				}, nil, false
			case "pane.send_input":
				if txt, _ := params["text"].(string); txt != "" {
					mu.Lock()
					sentCmdLines = append(sentCmdLines, txt)
					for _, k := range []string{"demo-acp", "demo-noeff", "demo-tui"} {
						if strings.Contains(txt, k) {
							lastAgentKind = k
							break
						}
					}
					mu.Unlock()
				}
				return map[string]any{"ok": true}, nil, false
			case "agent.get":
				mu.Lock()
				ak := lastAgentKind
				mu.Unlock()
				return map[string]any{"agent": map[string]any{"agent": ak, "agent_status": "idle", "interactive_ready": true}}, nil, false
			case "agent.rename", "workspace.close":
				return map[string]any{"ok": true}, nil, false
			case "pane.read":
				return map[string]any{"read": map[string]any{"text": "> ", "revision": 1}}, nil, false
			}
			return map[string]any{"ok": true}, nil, false
		})
		sp.dir = dataDir
		sp.s.home = home
		sp.s.dataDir = dataDir
		sp.s.customCommandReadyTimeout = 2 * time.Second
		sp.s.customCommandPollInterval = 10 * time.Millisecond

		// 1) Router args & display state consistency for ACP plugin:
		//    EngineDefaultEfforts overrides manifest default ("medium" -> "xhigh").
		sp.mu.Lock()
		sp.st.Settings.RouterKind = "demo-acp"
		sp.st.Settings.RouterModel = "m-pro"
		sp.st.Settings.RouterEffort = ""
		sp.st.Settings.EngineDefaultEfforts = map[string]string{
			"demo-acp":   "xhigh",
			"demo-tui":   "xhigh",
			"demo-noeff": "max",
		}
		argsACP := sp.routerArgsLocked()
		launchACP := sp.routerLaunchConfigFor(sp.st.Settings)
		sp.mu.Unlock()
		if !slices.Contains(argsACP, "--effort") || !slices.Contains(argsACP, "xhigh") {
			t.Fatalf("routerArgsLocked(demo-acp) = %v, want --effort xhigh", argsACP)
		}
		if launchACP.Effort != "xhigh" {
			t.Fatalf("routerLaunchConfigFor(demo-acp).Effort = %q, want xhigh", launchACP.Effort)
		}
		viewAsleep := sp.s.superStateWithLive(nil)
		if viewAsleep.Router.Effort != "xhigh" {
			t.Fatalf("asleep Router.Effort = %q, want xhigh (must match launch args)", viewAsleep.Router.Effort)
		}
		sp.mu.Lock()
		sp.setRouterLaunch(launchACP)
		sp.setRouterRun([2]string{"m-pro", "xhigh"})
		if sp.routerPendingLocked("demo-acp", sp.st.Settings) {
			sp.mu.Unlock()
			t.Fatalf("routerPendingLocked must be false when launched effort matches resolved EngineDefaultEfforts")
		}
		// Changing EngineDefaultEfforts must flip routerPendingLocked to true.
		sp.st.Settings.EngineDefaultEfforts["demo-acp"] = "low"
		if !sp.routerPendingLocked("demo-acp", sp.st.Settings) {
			sp.mu.Unlock()
			t.Fatalf("routerPendingLocked must be true after EngineDefaultEfforts change")
		}
		// Explicit RouterEffort ("medium") beats EngineDefaultEfforts ("low").
		sp.st.Settings.RouterEffort = "medium"
		argsExplicit := sp.routerArgsLocked()
		launchExplicit := sp.routerLaunchConfigFor(sp.st.Settings)
		sp.mu.Unlock()
		if !slices.Contains(argsExplicit, "medium") || launchExplicit.Effort != "medium" {
			t.Fatalf("explicit RouterEffort must beat EngineDefaultEfforts: args=%v launch=%+v", argsExplicit, launchExplicit)
		}

		// 2) Manifest default fallback when EngineDefaultEfforts has no entry.
		sp.mu.Lock()
		sp.st.Settings.RouterEffort = ""
		sp.st.Settings.EngineDefaultEfforts = nil
		argsManifest := sp.routerArgsLocked()
		launchManifest := sp.routerLaunchConfigFor(sp.st.Settings)
		sp.mu.Unlock()
		if !slices.Contains(argsManifest, "medium") || launchManifest.Effort != "medium" {
			t.Fatalf("manifest default fallback mismatch: args=%v launch=%+v", argsManifest, launchManifest)
		}

		// 3) supports_effort=false plugin strictly suppresses effort in router args, display state, and /api/models.
		sp.mu.Lock()
		sp.st.Settings.RouterKind = "demo-noeff"
		sp.st.Settings.RouterEffort = "high"
		sp.st.Settings.EngineDefaultEfforts = map[string]string{"demo-noeff": "max"}
		argsNoEff := sp.routerArgsLocked()
		launchNoEff := sp.routerLaunchConfigFor(sp.st.Settings)
		sp.mu.Unlock()
		if slices.Contains(argsNoEff, "--effort") || launchNoEff.Effort != "" {
			t.Fatalf("supports_effort=false leaked effort: args=%v launch=%+v", argsNoEff, launchNoEff)
		}
		if viewNoEff := sp.s.superStateWithLive(nil); viewNoEff.Router.Effort != "" {
			t.Fatalf("supports_effort=false Router.Effort = %q, want empty", viewNoEff.Router.Effort)
		}
		req := httptest.NewRequest(http.MethodGet, "/api/models?kind=demo-noeff&refresh=1", nil)
		rec := httptest.NewRecorder()
		sp.s.listModels(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("/api/models?kind=demo-noeff HTTP %d: %s", rec.Code, rec.Body.String())
		}
		var noEffInfo ModelInfo
		if err := json.Unmarshal(rec.Body.Bytes(), &noEffInfo); err != nil {
			t.Fatal(err)
		}
		if noEffInfo.DefaultEffort != "" {
			t.Fatalf("/api/models?kind=demo-noeff DefaultEffort = %q, want empty", noEffInfo.DefaultEffort)
		}

		// 4) Worker spawn on standalone TUI plugin inherits EngineDefaultEfforts into w.Run, flags, and effort_env;
		//    explicit --effort overrides; supports_effort=false stays empty.
		sp.mu.Lock()
		sp.st.Settings.EngineDefaultEfforts = map[string]string{
			"demo-tui":   "xhigh",
			"demo-noeff": "max",
		}
		sp.mu.Unlock()

		wTUI, startedTUI, err := sp.spawnWithOptions("demo-tui", home, "run task", mainThread, "wk-tui-def", "", routerName, "", "", "", false, "", "", "", spawnOpts{})
		if err != nil {
			t.Fatalf("spawn demo-tui: %v", err)
		}
		if err := <-startedTUI; err != nil {
			t.Fatalf("demo-tui started err: %v", err)
		}
		if wTUI.Run == nil || wTUI.Run[1] != "xhigh" {
			t.Fatalf("demo-tui w.Run = %+v, want effort xhigh", wTUI.Run)
		}
		mu.Lock()
		cmdLineTUI := sentCmdLines[len(sentCmdLines)-1]
		mu.Unlock()
		if !strings.Contains(cmdLineTUI, "DEMO_TUI_EFFORT=xhigh") || !strings.Contains(cmdLineTUI, "--think xhigh") {
			t.Fatalf("demo-tui launch command missing inherited effort flag/env: %s", cmdLineTUI)
		}

		wExplicit, startedExp, err := sp.spawnWithOptions("demo-tui", home, "run light", mainThread, "wk-tui-low", "", routerName, "", "", "low", false, "", "", "", spawnOpts{})
		if err != nil {
			t.Fatalf("spawn demo-tui explicit: %v", err)
		}
		if err := <-startedExp; err != nil {
			t.Fatalf("demo-tui explicit started err: %v", err)
		}
		if wExplicit.Run == nil || wExplicit.Run[1] != "low" {
			t.Fatalf("demo-tui explicit w.Run = %+v, want effort low", wExplicit.Run)
		}

		wNoEff, startedNoEff, err := sp.spawnWithOptions("demo-noeff", home, "run", mainThread, "wk-noeff", "", routerName, "", "", "high", false, "", "", "", spawnOpts{})
		if err != nil {
			t.Fatalf("spawn demo-noeff: %v", err)
		}
		if err := <-startedNoEff; err != nil {
			t.Fatalf("demo-noeff started err: %v", err)
		}
		if wNoEff.Run == nil || wNoEff.Run[1] != "" {
			t.Fatalf("demo-noeff w.Run = %+v, want empty effort", wNoEff.Run)
		}
		mu.Lock()
		cmdLineNoEff := sentCmdLines[len(sentCmdLines)-1]
		mu.Unlock()
		if strings.Contains(cmdLineNoEff, "--effort") {
			t.Fatalf("demo-noeff must not pass --effort: %s", cmdLineNoEff)
		}

		// 5) relaunchWorkerLossless on standalone ACP plugin inherits EngineDefaultEfforts.
		sp.mu.Lock()
		sp.st.Settings.EngineDefaultEfforts = map[string]string{"demo-acp": "xhigh"}
		wkRelaunch := &Worker{
			Name: "wk-acp-relaunch", Kind: "demo-acp", Cwd: home, Thread: mainThread,
			PaneID: "ws-old:p1", WorkspaceID: "ws-old", Session: "sess-acp-1",
			Status: workerStatusRetrying, CreatedAt: time.Now().Add(-time.Minute),
		}
		sp.installWorkerGenerationLocked(wkRelaunch)
		ref := sp.workerRefLocked(wkRelaunch)
		sp.mu.Unlock()

		newRef, ok := sp.relaunchWorkerLossless(context.Background(), ref, "demo-acp", "sess-acp-1", true)
		if !ok || newRef.paneID != "ws-plug:p1" {
			t.Fatalf("relaunchWorkerLossless(demo-acp) = (%+v, %v), want pane ws-plug:p1", newRef, ok)
		}
		mu.Lock()
		relaunchCmd := sentCmdLines[len(sentCmdLines)-1]
		mu.Unlock()
		if !strings.Contains(relaunchCmd, "--effort xhigh") {
			t.Fatalf("relaunchWorkerLossless(demo-acp) command missing inherited --effort xhigh: %s", relaunchCmd)
		}
		sp.mu.Lock()
		if wkRelaunch.Run == nil || wkRelaunch.Run[1] != "xhigh" {
			sp.mu.Unlock()
			t.Fatalf("relaunchWorkerLossless did not update wk.Run effort: %+v", wkRelaunch.Run)
		}
		sp.mu.Unlock()
		if run, ok := sp.s.herdr.Run("ws-plug:p1"); !ok || run[1] != "xhigh" {
			t.Fatalf("herdr.Run after relaunch = (%+v, %v), want effort xhigh", run, ok)
		}

		// 6) startRouterProcess on standalone TUI plugin propagates EngineDefaultEfforts
		//    into both effort_flag and effort_env consistently with routerLaunchConfigFor.
		sp.mu.Lock()
		sp.st.Settings.RouterKind = "demo-tui"
		sp.st.Settings.RouterModel = ""
		sp.st.Settings.RouterEffort = ""
		sp.st.Settings.EngineDefaultEfforts = map[string]string{"demo-tui": "xhigh"}
		effTUI := sp.effectiveRouterSettingsLocked()
		tuiRouterArgs := sp.routerArgsLocked()
		tuiRouterEff := sp.resolveEffortForEngine(effTUI.RouterKind, effTUI.RouterModel, effTUI.RouterEffort, effTUI.EngineDefaultEfforts)
		sp.mu.Unlock()
		if tuiRouterEff != "xhigh" || !slices.Contains(tuiRouterArgs, "--think") || !slices.Contains(tuiRouterArgs, "xhigh") {
			t.Fatalf("TUI router effort/args mismatch: eff=%q args=%v", tuiRouterEff, tuiRouterArgs)
		}
		if _, _, err := sp.startRouterProcess(context.Background(), "demo-tui", effTUI, tuiRouterEff, tuiRouterArgs); err != nil {
			t.Fatalf("startRouterProcess(demo-tui): %v", err)
		}
		mu.Lock()
		routerTUICmd := sentCmdLines[len(sentCmdLines)-1]
		mu.Unlock()
		if !strings.Contains(routerTUICmd, "DEMO_TUI_EFFORT=xhigh") || !strings.Contains(routerTUICmd, "--think xhigh") {
			t.Fatalf("TUI router launch missing inherited effort env/flag: %s", routerTUICmd)
		}

		// 7) Remote standalone plugin inherits Settings.EngineDefaultEfforts (and obeys supports_effort=false).
		var remoteBodyMu sync.Mutex
		var remoteLaunchPayloads []map[string]any
		supTrue := true
		supFalse := false
		remoteMux := http.NewServeMux()
		remoteMux.HandleFunc("/api/agent-plugins", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, map[string]any{
				"plugins": []AgentPluginView{
					{
						ID: "rem-tui", Label: "Rem TUI", Protocol: "tui", Command: "rem-bin",
						Installed: true, Efforts: []string{"low", "high", "xhigh"},
						DefaultEffort: "high", SupportsEffort: &supTrue,
					},
					{
						ID: "rem-noeff", Label: "Rem NoEff", Protocol: "tui", Command: "rem-bin",
						Installed: true, DefaultEffort: "high", SupportsEffort: &supFalse,
					},
				},
			})
		})
		remoteMux.HandleFunc("/api/agents", func(w http.ResponseWriter, r *http.Request) {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			remoteBodyMu.Lock()
			remoteLaunchPayloads = append(remoteLaunchPayloads, body)
			remoteBodyMu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"pane_id": "w9:p1", "workspace_id": "w9"})
		})
		remoteTS := httptest.NewServer(remoteMux)
		defer remoteTS.Close()
		remoteURL, err := url.Parse(remoteTS.URL)
		if err != nil {
			t.Fatal(err)
		}
		sp.s.herdr.attach(&Machine{
			ID: "node-rem", Name: "node-rem", Home: "/tmp", Online: true,
			client: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				cp := req.Clone(req.Context())
				cp.URL.Scheme = remoteURL.Scheme
				cp.URL.Host = remoteURL.Host
				cp.Host = remoteURL.Host
				return remoteTS.Client().Transport.RoundTrip(cp)
			})},
		})
		sp.mu.Lock()
		sp.st.Settings.EngineDefaultEfforts = map[string]string{
			"rem-tui":   "xhigh",
			"rem-noeff": "max",
		}
		sp.mu.Unlock()

		wRem, startedRem, err := sp.spawnWithOptions("rem-tui", "/tmp", "remote task", mainThread, "wk-rem-tui", "", routerName, "node-rem", "", "", false, "", "", "", spawnOpts{})
		if err != nil {
			t.Fatalf("spawn remote rem-tui: %v", err)
		}
		if err := <-startedRem; err != nil {
			t.Fatalf("remote rem-tui started err: %v", err)
		}
		if wRem.Run == nil || wRem.Run[1] != "xhigh" {
			t.Fatalf("remote rem-tui w.Run = %+v, want effort xhigh", wRem.Run)
		}
		wRemNoEff, startedRemNoEff, err := sp.spawnWithOptions("rem-noeff", "/tmp", "remote noeff", mainThread, "wk-rem-noeff", "", routerName, "node-rem", "", "high", false, "", "", "", spawnOpts{})
		if err != nil {
			t.Fatalf("spawn remote rem-noeff: %v", err)
		}
		if err := <-startedRemNoEff; err != nil {
			t.Fatalf("remote rem-noeff started err: %v", err)
		}
		if wRemNoEff.Run == nil || wRemNoEff.Run[1] != "" {
			t.Fatalf("remote rem-noeff w.Run = %+v, want empty effort", wRemNoEff.Run)
		}
		remoteBodyMu.Lock()
		gotRemPayloads := slices.Clone(remoteLaunchPayloads)
		remoteBodyMu.Unlock()
		if len(gotRemPayloads) != 2 || gotRemPayloads[0]["effort"] != "xhigh" || gotRemPayloads[1]["effort"] != "" {
			t.Fatalf("remote launch payloads effort mismatch: %+v", gotRemPayloads)
		}
	})

	t.Run("parsePiModels populates ContextWindow while preserving Note", func(t *testing.T) {
		raw := "provider   model              context    max-out  thinking  images\n" +
			"anthropic  claude-sonnet-4-5  200K       64K      yes       yes\n" +
			"google     gemini-pro         1M         64K      yes       yes\n" +
			"openai     gpt-long           1.5m       32K      yes       no\n" +
			"google     gemini-exact       1048576    64K      yes       yes\n" +
			"openai     gpt-comma          1,048,576  32K      no        no\n" +
			"local      tiny-model         500        128      no        no\n" +
			"local      unknown-ctx        -          4K       no        no\n"
		models := parsePiModels(raw)
		if len(models) != 7 {
			t.Fatalf("got %d models, want 7: %+v", len(models), models)
		}
		want := []struct {
			id   string
			note string
			ctx  int
		}{
			{"anthropic/claude-sonnet-4-5", "anthropic · 200K", 200000},
			{"google/gemini-pro", "google · 1M", 1000000},
			{"openai/gpt-long", "openai · 1.5m", 1500000},
			{"google/gemini-exact", "google · 1048576", 1048576},
			{"openai/gpt-comma", "openai · 1,048,576", 1048576},
			{"local/tiny-model", "local · 500", 0},
			{"local/unknown-ctx", "local", 0},
		}
		for i, w := range want {
			if models[i].ID != w.id || models[i].Note != w.note || models[i].ContextWindow != w.ctx {
				t.Errorf("models[%d] = {ID:%q Note:%q ContextWindow:%d}, want %+v",
					i, models[i].ID, models[i].Note, models[i].ContextWindow, w)
			}
		}

		// Verify piModels propagates default model's ContextWindow into ModelInfo.ContextWindow.
		dir := t.TempDir()
		piDir := filepath.Join(dir, ".pi", "agent")
		if err := os.MkdirAll(piDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(piDir, "settings.json"), []byte(`{"defaultProvider":"google","defaultModel":"gemini-pro","defaultThinkingLevel":"high"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PI_CODING_AGENT_DIR", piDir)
		fakePi := filepath.Join(dir, "pi")
		script := "#!/bin/sh\nprintf 'provider   model       context  max-out  thinking  images\\ngoogle     gemini-pro  1M       64K      yes       yes\\n'\n"
		if err := os.WriteFile(fakePi, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		prevPi, hadPrevPi := binCache.Load("pi")
		binCache.Store("pi", fakePi)
		defer func() {
			if hadPrevPi {
				binCache.Store("pi", prevPi)
			} else {
				binCache.Delete("pi")
			}
		}()
		srv := &Server{home: dir}
		info := &ModelInfo{Kind: "pi", Efforts: allEfforts}
		srv.piModels(context.Background(), info)
		if info.ContextWindow != 1000000 || len(info.Models) != 1 || info.Models[0].ContextWindow != 1000000 {
			t.Fatalf("piModels ContextWindow = %d models=%+v, want 1000000", info.ContextWindow, info.Models)
		}
	})
}

func TestHarness1224HerdrNameFoldingAndFastFail(t *testing.T) {
	herdrNameRe := regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

	t.Run("herdrAgentName preserves <=32 chars and deterministically folds 33-64 char names", func(t *testing.T) {
		for _, short := range []string{"a", "collie", "worker-1", strings.Repeat("a", 32)} {
			if got := herdrAgentName(short); got != short {
				t.Fatalf("herdrAgentName(%q) = %q, want unchanged", short, got)
			}
		}

		long33 := "impl-collie-harness-evolution-122"
		long36 := "impl-collie-harness-evolution-1224-a"
		long64 := "impl-" + strings.Repeat("a", 59)
		hyphenAt23 := "abcdefghijklmnopqrstuv-extra-long-worker-name"
		underAt23 := "abcdefghijklmnopqrstuv_extra-long-worker-name"

		for _, name := range []string{long33, long36, long64, hyphenAt23, underAt23} {
			got := herdrAgentName(name)
			if len(got) > 32 || !herdrNameRe.MatchString(got) {
				t.Fatalf("herdrAgentName(%q) = %q (len=%d), violates Herdr 32-char regex", name, got, len(got))
			}
			if strings.Contains(got, "--") {
				t.Fatalf("herdrAgentName(%q) = %q, unexpected double hyphen", name, got)
			}
			if again := herdrAgentName(name); again != got {
				t.Fatalf("herdrAgentName not deterministic: %q vs %q", got, again)
			}
			if idem := herdrAgentName(got); idem != got {
				t.Fatalf("herdrAgentName not idempotent: %q -> %q", got, idem)
			}
		}

		// Two 45-char names sharing the first 35 chars must fold to distinct Herdr names.
		sharedA := "impl-collie-harness-evolution-audit-worker-aa"
		sharedB := "impl-collie-harness-evolution-audit-worker-bb"
		if herdrAgentName(sharedA) == herdrAgentName(sharedB) {
			t.Fatalf("collision on distinct long names: %q", herdrAgentName(sharedA))
		}
	})

	t.Run("64-char worker name works end-to-end across start, list, get, prompt, read, name_taken, and restart recovery", func(t *testing.T) {
		longName := "impl-collie-harness-evolution-64char-worker-end-to-end-test-0001"
		if len(longName) != 64 || !nameRe.MatchString(longName) {
			t.Fatalf("test setup error: len=%d", len(longName))
		}
		folded := herdrAgentName(longName)
		if len(folded) > 32 {
			t.Fatalf("folded name %q exceeds 32 chars", folded)
		}

		var mu sync.Mutex
		startedName := ""
		promptedTarget := ""
		renamedNames := []string{}
		closedWS := []string{}
		paneAlive := true
		var sp *Super

		sp, _ = newFakeHerdrSuper(t, func(method string, params map[string]any) (any, *HerdrError, bool) {
			mu.Lock()
			defer mu.Unlock()
			switch method {
			case "workspace.create":
				return map[string]any{
					"workspace": map[string]any{"workspace_id": "ws-64"},
					"root_pane": map[string]any{"pane_id": "ws-64:p1"},
				}, nil, false
			case "agent.start":
				nm, _ := params["name"].(string)
				if len(nm) > 32 {
					return nil, &HerdrError{Code: "invalid_agent_name", Message: "name must be 1-32 characters"}, false
				}
				startedName = nm
				return map[string]any{"ok": true}, nil, false
			case "agent.rename":
				nm, _ := params["name"].(string)
				if len(nm) > 32 {
					return nil, &HerdrError{Code: "invalid_agent_name", Message: "name must be 1-32 characters"}, false
				}
				renamedNames = append(renamedNames, nm)
				return map[string]any{"ok": true}, nil, false
			case "agent.list":
				if !paneAlive {
					return map[string]any{"agents": []any{}}, nil, false
				}
				return map[string]any{
					"agents": []map[string]any{
						{
							"pane_id":      "ws-64:p1",
							"workspace_id": "ws-64",
							"name":         folded,
							"agent":        "codex",
							"agent_status": "idle",
							"cwd":          "/tmp",
						},
					},
				}, nil, false
			case "agent.get":
				return map[string]any{
					"agent": map[string]any{
						"pane_id":      "ws-64:p1",
						"workspace_id": "ws-64",
						"name":         folded,
						"agent":        "codex",
						"agent_status": "idle",
						"cwd":          "/tmp",
					},
				}, nil, false
			case "pane.list":
				if !paneAlive {
					return map[string]any{"panes": []any{}}, nil, false
				}
				return map[string]any{
					"panes": []map[string]any{
						{
							"pane_id":      "ws-64:p1",
							"workspace_id": "ws-64",
							"agent":        "codex",
							"agent_status": "idle",
						},
					},
				}, nil, false
			case "workspace.list":
				return map[string]any{
					"workspaces": []map[string]any{
						{"workspace_id": "ws-64", "label": longName},
					},
				}, nil, false
			case "agent.prompt":
				promptedTarget, _ = params["target"].(string)
				return map[string]any{"ok": true}, nil, false
			case "pane.read":
				return map[string]any{"read": map[string]any{"text": "All ready\n› ", "revision": 2}}, nil, false
			case "workspace.close":
				ws, _ := params["workspace_id"].(string)
				closedWS = append(closedWS, ws)
				paneAlive = false
				return map[string]any{"ok": true}, nil, false
			}
			return map[string]any{"ok": true}, nil, false
		})
		// Install fake codex binary so agentMissing passes deterministically.
		binDir := t.TempDir()
		fakeCodex := filepath.Join(binDir, "codex")
		if err := os.WriteFile(fakeCodex, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		prev, hadPrev := binCache.Load("codex")
		binCache.Store("codex", fakeCodex)
		t.Cleanup(func() {
			if hadPrev {
				binCache.Store("codex", prev)
			} else {
				binCache.Delete("codex")
			}
		})

		ctx := context.Background()
		paneID, wsID, err := sp.s.startAgent(ctx, "", "codex", longName, t.TempDir(), longName, nil)
		if err != nil {
			t.Fatalf("startAgent(64-char name) failed: %v", err)
		}
		if paneID != "ws-64:p1" || wsID != "ws-64" {
			t.Fatalf("unexpected pane/ws: %q / %q", paneID, wsID)
		}
		mu.Lock()
		gotStarted := startedName
		mu.Unlock()
		if gotStarted != folded {
			t.Fatalf("agent.start received name=%q, want folded %q", gotStarted, folded)
		}

		// listAgents seamlessly restores 64-char canonical name.
		agents, err := sp.s.herdr.Agents(ctx)
		if err != nil || len(agents) != 1 || deref(agents[0].Name) != longName {
			t.Fatalf("Agents() = (%+v, %v), want canonical 64-char name %q", agents, err, longName)
		}

		// agent.get seamlessly restores 64-char canonical name.
		var agInfo struct {
			Agent struct {
				Name *string `json:"name"`
			} `json:"agent"`
		}
		if err := sp.s.herdr.Call(ctx, "agent.get", map[string]any{"target": paneID}, &agInfo); err != nil {
			t.Fatalf("agent.get: %v", err)
		}
		if deref(agInfo.Agent.Name) != longName {
			t.Fatalf("agent.get name = %q, want canonical %q", deref(agInfo.Agent.Name), longName)
		}

		// Prompt by canonical 64-char name routes cleanly to paneID.
		if err := sp.s.herdr.Prompt(ctx, longName, "ping"); err != nil {
			t.Fatalf("Prompt(%q): %v", longName, err)
		}
		mu.Lock()
		gotTarget := promptedTarget
		mu.Unlock()
		if gotTarget != "ws-64:p1" {
			t.Fatalf("agent.prompt target = %q, want ws-64:p1", gotTarget)
		}

		// Read screen cleanly.
		rr, err := sp.s.herdr.Read(ctx, paneID, "detection", "text", 0)
		if err != nil || !strings.Contains(rr.Text, "All ready") {
			t.Fatalf("Read(%s) = (%q, %v)", paneID, rr.Text, err)
		}

		// resolveAgentNameTaken matches folded name even if h.named was cleared (cold restart).
		sp.s.herdr.ForgetPane(paneID)
		rebindPane, rebindWS, rebound, _ := sp.s.resolveAgentNameTaken(
			ctx, "", "codex", longName, "/tmp", "ws-new:p1", "ws-new",
			startAgentAnchor{paneID: paneID, wsID: wsID},
			&HerdrError{Code: "agent_name_taken", Message: "name taken"},
		)
		if !rebound || rebindPane != paneID || rebindWS != wsID {
			t.Fatalf("resolveAgentNameTaken on folded name = (%q,%q,%v), want (%q,%q,true)", rebindPane, rebindWS, rebound, paneID, wsID)
		}

		// recoverStartingWorkersBatch recovers a starting 64-char worker even with empty h.named
		// and passes the folded <=32-char name to agent.rename while remembering canonical 64-char name.
		sp.s.herdr.ForgetPane(paneID)
		sp.mu.Lock()
		wkRec := &Worker{
			Name: longName, Kind: "codex", Cwd: "/tmp", Thread: mainThread,
			Status: workerStatusStarting, CreatedAt: time.Now().Add(-time.Minute),
		}
		sp.installWorkerGenerationLocked(wkRec)
		sp.mu.Unlock()
		sp.recoverStartingWorkers(ctx)

		sp.mu.Lock()
		recPane, recWS := wkRec.PaneID, wkRec.WorkspaceID
		sp.mu.Unlock()
		if recPane != paneID || recWS != wsID {
			t.Fatalf("recoverStartingWorkers failed to recover 64-char worker: pane=%q ws=%q", recPane, recWS)
		}
		if got := sp.s.herdr.Name(paneID); got != longName {
			t.Fatalf("herdr.Name after recovery = %q, want canonical %q", got, longName)
		}
		mu.Lock()
		gotRenames := append([]string(nil), renamedNames...)
		mu.Unlock()
		if len(gotRenames) == 0 || gotRenames[len(gotRenames)-1] != folded {
			t.Fatalf("agent.rename during recovery = %v, want folded %q", gotRenames, folded)
		}

		// Stop / close workspace works cleanly.
		if err := sp.s.herdr.Call(ctx, "workspace.close", map[string]any{"workspace_id": wsID}, nil); err != nil {
			t.Fatalf("workspace.close: %v", err)
		}
		mu.Lock()
		gotClosed := append([]string(nil), closedWS...)
		mu.Unlock()
		if !slices.Contains(gotClosed, wsID) {
			t.Fatalf("workspace.close not recorded: %v", gotClosed)
		}
	})

	t.Run("startLoop fails fast on deterministic argument/config errors without burning 10s retry window", func(t *testing.T) {
		binDir := t.TempDir()
		fakeCodex := filepath.Join(binDir, "codex")
		if err := os.WriteFile(fakeCodex, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		prev, hadPrev := binCache.Load("codex")
		binCache.Store("codex", fakeCodex)
		t.Cleanup(func() {
			if hadPrev {
				binCache.Store("codex", prev)
			} else {
				binCache.Delete("codex")
			}
		})

		for _, errCode := range []string{"invalid_agent_name", "unsupported_agent_kind", "invalid_agent_argument"} {
			var calls atomic.Int32
			sp, _ := newFakeHerdrSuper(t, func(method string, params map[string]any) (any, *HerdrError, bool) {
				switch method {
				case "workspace.create":
					return map[string]any{
						"workspace": map[string]any{"workspace_id": "ws-ff"},
						"root_pane": map[string]any{"pane_id": "ws-ff:p1"},
					}, nil, false
				case "agent.start":
					calls.Add(1)
					return nil, &HerdrError{Code: errCode, Message: "deterministic error: " + errCode}, false
				case "pane.read":
					return map[string]any{"read": map[string]any{"text": "$ ", "revision": 1}}, nil, false
				}
				return map[string]any{"ok": true}, nil, false
			})
			sp.s.startRetryInterval = 200 * time.Millisecond

			start := time.Now()
			_, _, err := sp.s.startAgent(context.Background(), "", "codex", "wk-ff", t.TempDir(), "wk-ff", nil)
			elapsed := time.Since(start)
			var he *HerdrError
			if !errors.As(err, &he) || he.Code != errCode {
				t.Fatalf("code=%s: err = %v, want HerdrError(%s)", errCode, err, errCode)
			}
			if got := calls.Load(); got != 1 {
				t.Fatalf("code=%s: agent.start called %d times, want 1 (fast fail)", errCode, got)
			}
			if elapsed > 2*time.Second {
				t.Fatalf("code=%s: fast fail took %v, expected < 2s", errCode, elapsed)
			}
		}

		// Control: transient shell_not_ready still retries and succeeds on attempt 2.
		var transientCalls atomic.Int32
		sp, _ := newFakeHerdrSuper(t, func(method string, params map[string]any) (any, *HerdrError, bool) {
			switch method {
			case "workspace.create":
				return map[string]any{
					"workspace": map[string]any{"workspace_id": "ws-tr"},
					"root_pane": map[string]any{"pane_id": "ws-tr:p1"},
				}, nil, false
			case "agent.start":
				if transientCalls.Add(1) == 1 {
					return nil, &HerdrError{Code: "shell_not_ready", Message: "shell initializing"}, false
				}
				return map[string]any{"ok": true}, nil, false
			case "pane.read":
				return map[string]any{"read": map[string]any{"text": "$ ", "revision": 1}}, nil, false
			}
			return map[string]any{"ok": true}, nil, false
		})
		sp.s.startRetryInterval = 15 * time.Millisecond
		if _, _, err := sp.s.startAgent(context.Background(), "", "codex", "wk-tr", t.TempDir(), "wk-tr", nil); err != nil {
			t.Fatalf("transient shell_not_ready should retry and succeed, got: %v", err)
		}
		if got := transientCalls.Load(); got != 2 {
			t.Fatalf("transient shell_not_ready calls = %d, want 2", got)
		}
	})
}
