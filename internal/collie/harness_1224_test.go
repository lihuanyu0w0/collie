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
	"unicode/utf8"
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

	t.Run("timeless fallback and isCollieReportTool exclude help flag prefixes while preserving narrow-screen --done truncation", func(t *testing.T) {
		t.Parallel()
		t0 := time.Date(2026, 12, 24, 10, 10, 0, 0, time.UTC)

		for _, excluded := range []*Message{
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report -h"},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report -help"},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report --help"},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report -…"},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report -..."},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report --…"},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report --..."},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report --h…"},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report --he…"},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report --hel…"},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report -h…"},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report -he…"},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report -hel…"},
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
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report --done …"},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report --done ..."},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report --done…"},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report …"},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report ..."},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "collie report --worker=long-worker-name…"},
			{
				Kind: "tool", Name: "Bash", Category: "command",
				Input:  `collie report --help && collie report --done "Shipped"`,
				Output: "Usage of report:\n  -done\nok\n",
			},
			{
				Kind: "tool", Name: "Bash", Category: "command",
				Input:  `collie report --help && collie report --done "Shipped"`,
				Output: "Usage of report:\n  -done\nok\nCommand exited with code 0\n",
			},
		} {
			if !isCollieReportTool(included) {
				t.Fatalf("isCollieReportTool(%q, out=%q) = false, want true", included.Input, included.Output)
			}
		}

		// Narrow-screen TUI truncation must still be recognized by screenLineIsCollieReport
		// and inspectScreenPostReportTools (P1-4).
		for _, line := range []string{
			"⏺ Bash(collie report --done …)",
			"⏺ Bash(collie report --done ...)",
			"⏺ Bash(collie report --done…)",
			"⏺ Bash(collie report …)",
			"⏺ Bash(collie report --worker=long-name…)",
		} {
			if !screenLineIsCollieReport(line) {
				t.Fatalf("screenLineIsCollieReport(%q) = false, want true", line)
			}
		}
		for _, line := range []string{
			"⏺ Bash(collie report --help)",
			"⏺ Bash(collie report --…)",
			"⏺ Bash(collie report --he…)",
			"⏺ Bash(collie report -h…)",
		} {
			if screenLineIsCollieReport(line) {
				t.Fatalf("screenLineIsCollieReport(%q) = true, want false", line)
			}
		}
		narrowScreen := strings.Join([]string{
			"⏺ Bash(collie report --done …)",
			"  ok",
			"⏺ Edit(main.go)",
			"  updated",
		}, "\n")
		sawRep, hasAfter, _ := inspectScreenPostReportTools(narrowScreen)
		if !sawRep || !hasAfter {
			t.Fatalf("inspectScreenPostReportTools(narrow --done … + Edit) = (saw=%v, after=%v), want (true, true)", sawRep, hasAfter)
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

	t.Run("mixed StartedAt>0 and StartedAt==0 transcripts and running concurrent tools (P1-2, P2-2)", func(t *testing.T) {
		t.Parallel()
		t0 := time.Date(2026, 12, 24, 10, 15, 0, 0, time.UTC)
		turnAt := t0.Add(-time.Minute)

		// Post-report timeless Edit / ask / user after timestamped direct collie report must return true.
		for _, tc := range []struct {
			name string
			tail *Message
		}{
			{"timeless Edit after direct report", &Message{Kind: "tool", Name: "Edit", Category: "edit", Input: "late.go", StartedAt: 0}},
			{"timeless ask after direct report", &Message{Kind: "ask", Text: "Confirm?", StartedAt: 0}},
			{"timeless user after direct report", &Message{Kind: "user", Text: "next step", StartedAt: 0}},
		} {
			msgs := []*Message{
				{Kind: "user", Text: "work", StartedAt: turnAt.UnixMilli()},
				{Kind: "tool", Name: "Bash", Category: "command", Input: `collie report "phase 1"`, StartedAt: t0.Add(-100 * time.Millisecond).UnixMilli(), DurationMs: 80},
				tc.tail,
			}
			if !transcriptHasPostReportWork(msgs, t0, turnAt) {
				t.Errorf("%s: transcriptHasPostReportWork = false, want true", tc.name)
			}
		}

		// Post-report timeless Edit / ask / user after indirect report spanning reportMs must return true.
		for _, tc := range []struct {
			name string
			tail *Message
		}{
			{"timeless Edit after indirect report", &Message{Kind: "tool", Name: "Edit", Category: "edit", Input: "late.go", StartedAt: 0}},
			{"timeless ask after indirect report", &Message{Kind: "ask", Text: "Confirm?", StartedAt: 0}},
			{"timeless user after indirect report", &Message{Kind: "user", Text: "next step", StartedAt: 0}},
		} {
			msgs := []*Message{
				{Kind: "user", Text: "work", StartedAt: turnAt.UnixMilli()},
				{Kind: "tool", Name: "Bash", Category: "command", Input: "python3 /tmp/emit_report.py", StartedAt: t0.Add(-200 * time.Millisecond).UnixMilli(), DurationMs: 250},
				tc.tail,
			}
			if !transcriptHasPostReportWork(msgs, t0, turnAt) {
				t.Errorf("%s: transcriptHasPostReportWork = false, want true", tc.name)
			}
		}

		// Timeless plan tool or assistant after passedReport stays false, and timeless Edit BEFORE report stays false.
		safeMixed := []*Message{
			{Kind: "user", Text: "work", StartedAt: turnAt.UnixMilli()},
			{Kind: "tool", Name: "Edit", Category: "edit", Input: "early.go", StartedAt: 0},
			{Kind: "tool", Name: "Bash", Category: "command", Input: `collie report --done "shipped"`, StartedAt: t0.Add(-100 * time.Millisecond).UnixMilli(), DurationMs: 90},
			{Kind: "tool", Name: "update_steps", Category: "other", StartedAt: 0},
			{Kind: "assistant", Text: "Done.", StartedAt: 0},
		}
		if transcriptHasPostReportWork(safeMixed, t0, turnAt) {
			t.Fatalf("pre-report timeless Edit + post-report timeless plan/assistant must return false")
		}

		// Timestamped user + all-timeless tools still falls back positionally.
		userOnlyTS := []*Message{
			{Kind: "user", Text: "work", StartedAt: turnAt.UnixMilli()},
			{Kind: "tool", Name: "Bash", Category: "command", Input: `collie report "phase 1"`, StartedAt: 0},
			{Kind: "tool", Name: "Edit", Category: "edit", Input: "after.go", StartedAt: 0},
		}
		if !transcriptHasPostReportWork(userOnlyTS, t0, turnAt) {
			t.Fatalf("timestamped user + timeless collie report + timeless Edit must return true")
		}

		// P2-2: Concurrent non-report tool started before reportAt still running (Status=="running", DurationMs==0).
		runningTool := []*Message{
			{Kind: "user", Text: "work", StartedAt: turnAt.UnixMilli()},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "go test ./...", Status: "running", StartedAt: t0.Add(-4 * time.Second).UnixMilli(), DurationMs: 0},
			{Kind: "tool", Name: "Bash", Category: "command", Input: `collie report "tests running"`, Status: "done", StartedAt: t0.Add(-100 * time.Millisecond).UnixMilli(), DurationMs: 80},
		}
		if !transcriptHasPostReportWork(runningTool, t0, turnAt) {
			t.Fatalf("still-running concurrent non-report tool (Status=running, DurationMs=0) must return true")
		}
	})

	t.Run("positive clock skew on non-command tools, skewed direct report, multi-phase anchor, and indirect final script (P1-3)", func(t *testing.T) {
		t.Parallel()
		t0 := time.Date(2026, 12, 24, 10, 20, 0, 0, time.UTC)
		turnAt := t0.Add(-time.Minute)

		// 1) Pre-report Read/Edit with +400ms clock skew before indirect report must NOT false-trigger.
		skewedPreNonCmdIndirect := []*Message{
			{Kind: "user", Text: "check", StartedAt: turnAt.UnixMilli()},
			{Kind: "tool", Name: "Read", Category: "read", Input: "main.go", StartedAt: t0.Add(200 * time.Millisecond).UnixMilli(), DurationMs: 50},
			{Kind: "tool", Name: "Edit", Category: "edit", Input: "main.go", StartedAt: t0.Add(260 * time.Millisecond).UnixMilli(), DurationMs: 40},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "python3 /tmp/emit_report.py", StartedAt: t0.Add(350 * time.Millisecond).UnixMilli(), DurationMs: 100},
		}
		if transcriptHasPostReportWork(skewedPreNonCmdIndirect, t0, turnAt) {
			t.Fatalf("pre-report non-command tools with slight positive clock skew before indirect report must NOT false-trigger")
		}

		// 2) Pre-report Read/Edit with positive clock skew before direct collie report must NOT false-trigger.
		skewedPreNonCmdDirect := []*Message{
			{Kind: "user", Text: "check", StartedAt: turnAt.UnixMilli()},
			{Kind: "tool", Name: "Edit", Category: "edit", Input: "main.go", StartedAt: t0.Add(200 * time.Millisecond).UnixMilli(), DurationMs: 40},
			{Kind: "tool", Name: "Bash", Category: "command", Input: `collie report --done "done"`, StartedAt: t0.Add(300 * time.Millisecond).UnixMilli(), DurationMs: 80},
		}
		if transcriptHasPostReportWork(skewedPreNonCmdDirect, t0, turnAt) {
			t.Fatalf("pre-report Edit before positively-skewed direct collie report must NOT false-trigger")
		}

		// 3) Direct collie report with +100ms positive clock skew followed by Bash or Edit at +500ms MUST return true.
		for _, followUp := range []*Message{
			{Kind: "tool", Name: "Bash", Category: "command", Input: "go test ./...", StartedAt: t0.Add(500 * time.Millisecond).UnixMilli(), DurationMs: 200},
			{Kind: "tool", Name: "Edit", Category: "edit", Input: "b.go", StartedAt: t0.Add(500 * time.Millisecond).UnixMilli(), DurationMs: 120},
		} {
			msgs := []*Message{
				{Kind: "user", Text: "work", StartedAt: turnAt.UnixMilli()},
				{Kind: "tool", Name: "Bash", Category: "command", Input: `collie report "phase 1"`, StartedAt: t0.Add(100 * time.Millisecond).UnixMilli(), DurationMs: 100},
				followUp,
			}
			if !transcriptHasPostReportWork(msgs, t0, turnAt) {
				t.Fatalf("follow-up %s after positively-skewed direct collie report must return true", followUp.Name)
			}
		}

		// 4) Multiple direct collie report calls in one turn anchor on the latest call.
		multiDirect := []*Message{
			{Kind: "user", Text: "two phases", StartedAt: turnAt.UnixMilli()},
			{Kind: "tool", Name: "Bash", Category: "command", Input: `collie report "phase 1"`, StartedAt: t0.Add(-500 * time.Millisecond).UnixMilli(), DurationMs: 100},
			{Kind: "tool", Name: "Edit", Category: "edit", Input: "mid.go", StartedAt: t0.Add(100 * time.Millisecond).UnixMilli(), DurationMs: 80},
			{Kind: "tool", Name: "Bash", Category: "command", Input: `collie report --done "phase 2"`, StartedAt: t0.Add(300 * time.Millisecond).UnixMilli(), DurationMs: 90},
		}
		if transcriptHasPostReportWork(multiDirect, t0, turnAt) {
			t.Fatalf("multiple direct collie reports ending cleanly on latest report must return false")
		}

		// 5) Rapid phase-1 direct report (ended at t0 - 900ms) followed immediately by
		//    indirect closing script at t0 + 100ms must NOT false-trigger.
		rapidPhase1ThenIndirect := []*Message{
			{Kind: "user", Text: "rapid two-phase", StartedAt: turnAt.UnixMilli()},
			{Kind: "tool", Name: "Bash", Category: "command", Input: `collie report "phase 1"`, StartedAt: t0.Add(-1000 * time.Millisecond).UnixMilli(), DurationMs: 100},
			{Kind: "tool", Name: "Bash", Category: "command", Input: "python3 /tmp/emit_report.py", StartedAt: t0.Add(100 * time.Millisecond).UnixMilli(), DurationMs: 100},
		}
		if transcriptHasPostReportWork(rapidPhase1ThenIndirect, t0, turnAt) {
			t.Fatalf("rapid phase-1 direct report followed by final indirect script at reportMs must NOT false-trigger")
		}
		// Genuine later work after that final indirect script MUST still trigger.
		rapidThenWork := append(append([]*Message(nil), rapidPhase1ThenIndirect...),
			&Message{Kind: "tool", Name: "Edit", Category: "edit", Input: "extra.go", StartedAt: t0.Add(2200 * time.Millisecond).UnixMilli(), DurationMs: 80},
		)
		if !transcriptHasPostReportWork(rapidThenWork, t0, turnAt) {
			t.Fatalf("tool after final indirect script past skew window must return true")
		}
	})

	t.Run("report --done survives Hub restart with empty workerReportState (P2-1)", func(t *testing.T) {
		t.Parallel()
		_, sp, _ := newWorkerErrTestEnv(t, []workerErrMockPane{
			{name: "wk-rst-done", paneID: "w1:p1", wsID: "w1", kind: "claude", status: "idle", session: "sess-rst-1", screen: "> "},
			{name: "wk-rst-legacy", paneID: "w2:p1", wsID: "w2", kind: "claude", status: "idle", session: "sess-rst-2", screen: "> "},
		})
		sp.workerOneShotGrace = 40 * time.Millisecond
		t.Cleanup(sp.cancelAllWorkerOneShotRetires)

		now := time.Date(2026, 12, 24, 11, 30, 0, 0, time.UTC)
		sp.nowFn = func() time.Time { return now }

		sp.mu.Lock()
		wk := &Worker{
			Name: "wk-rst-done", Kind: "claude", Cwd: sp.dir, Thread: mainThread,
			PaneID: "w1:p1", WorkspaceID: "w1", Session: "sess-rst-1",
			Status: workerStatusWorking, OneShot: false, CreatedAt: now.Add(-time.Minute),
		}
		sp.installWorkerGenerationLocked(wk)
		wkLegacy := &Worker{
			Name: "wk-rst-legacy", Kind: "claude", Cwd: sp.dir, Thread: mainThread,
			PaneID: "w2:p1", WorkspaceID: "w2", Session: "sess-rst-2",
			Status: workerStatusWorking, OneShot: false, CreatedAt: now.Add(-time.Minute),
		}
		sp.installWorkerGenerationLocked(wkLegacy)
		sp.mu.Unlock()

		// Non-oneshot workers call `collie report --done` while working.
		if err := sp.reportWorkerWithOpts("wk-rst-done", "", "finished work", true); err != nil {
			t.Fatalf("report wk-rst-done: %v", err)
		}
		if err := sp.reportWorkerWithOpts("wk-rst-legacy", "", "legacy finished", true); err != nil {
			t.Fatalf("report wk-rst-legacy: %v", err)
		}

		// Simulate Hub restart: wipe in-memory workerReportState and retire timers.
		sp.cancelAllWorkerOneShotRetires()
		sp.mu.Lock()
		trDone := sp.st.Triggers[len(sp.st.Triggers)-2]
		trLegacy := sp.st.Triggers[len(sp.st.Triggers)-1]
		if !wk.ReportDoneAt.Equal(now) {
			sp.mu.Unlock()
			t.Fatalf("wk.ReportDoneAt = %v, want %v", wk.ReportDoneAt, now)
		}
		// Legacy case: zero ReportDoneAt, only persisted Trigger.Meta["report_done"]=="1" survives.
		wkLegacy.ReportDoneAt = time.Time{}
		sp.workerReportState = map[string]workerReportTrack{}

		if got := sp.resolveRouterReportOneShotStateLocked(trDone); got != "auto-hibernating" {
			sp.mu.Unlock()
			t.Fatalf("post-restart resolveRouterReportOneShotStateLocked(trDone) = %q, want auto-hibernating", got)
		}
		if got := sp.resolveRouterReportOneShotStateLocked(trLegacy); got != "auto-hibernating" {
			sp.mu.Unlock()
			t.Fatalf("post-restart legacy resolveRouterReportOneShotStateLocked(trLegacy) = %q, want auto-hibernating", got)
		}
		sp.mu.Unlock()

		// Settling after restart must arm auto-hibernation even for OneShot==false workers.
		sp.testSettleWorker(context.Background(), wk, false, workerStatusIdle, false)
		sp.testSettleWorker(context.Background(), wkLegacy, false, workerStatusIdle, false)
		sp.mu.Lock()
		armedDone := sp.workerOneShotRetireArmedLocked("wk-rst-done")
		armedLegacy := sp.workerOneShotRetireArmedLocked("wk-rst-legacy")
		sp.mu.Unlock()
		if !armedDone || !armedLegacy {
			t.Fatalf("post-restart settle retire armed = (%v, %v), want (true, true)", armedDone, armedLegacy)
		}

		// Subsequent non-done progress report clears ReportDoneAt and disables auto-hibernation.
		if err := sp.reportWorkerWithOpts("wk-rst-done", "", "reopened stage 2", false); err != nil {
			t.Fatalf("reopen report: %v", err)
		}
		sp.mu.Lock()
		sp.workerReportState = map[string]workerReportTrack{}
		reopenDone := sp.workerReportDoneActiveLocked(wk)
		reopenState := sp.resolveRouterReportOneShotStateLocked(trDone)
		sp.mu.Unlock()
		if reopenDone || reopenState != "" || !wk.ReportDoneAt.IsZero() {
			t.Fatalf("non-done follow-up must clear ReportDoneAt: active=%v state=%q ReportDoneAt=%v", reopenDone, reopenState, wk.ReportDoneAt)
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

		// 7) Remote standalone plugin inherits Settings.EngineDefaultEfforts (and obeys supports_effort=false),
		//    both on initial spawn AND on relaunchWorkerLossless (P1-5).
		var remoteBodyMu sync.Mutex
		var remoteLaunchPayloads []map[string]any
		var remoteHerdrMu sync.Mutex
		var remoteBridgeCmds []string
		remoteLastKind := "rem-acp"
		supTrue := true
		supFalse := false
		remoteMux := http.NewServeMux()
		remoteMux.HandleFunc("/api/agent-plugins", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, map[string]any{
				"plugins": []AgentPluginView{
					{
						ID: "rem-tui", Label: "Rem TUI", Protocol: "tui", Command: "rem-bin",
						DetectAs: "codex", Installed: true, Efforts: []string{"low", "high", "xhigh"},
						DefaultEffort: "high", SupportsEffort: &supTrue,
					},
					{
						ID: "rem-noeff", Label: "Rem NoEff", Protocol: "tui", Command: "rem-bin",
						Installed: true, DefaultEffort: "high", SupportsEffort: &supFalse,
					},
					{
						ID: "rem-acp", Label: "Rem ACP", Protocol: "acp", Command: "rem-acp-bin",
						Installed: true, Efforts: []string{"low", "medium", "high", "xhigh"},
						DefaultEffort: "medium", SupportsEffort: &supTrue,
					},
					{
						ID: "rem-acp-noeff", Label: "Rem ACP NoEff", Protocol: "acp", Command: "rem-acp-bin",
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
		remoteMux.HandleFunc("/api/panes/", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		})
		remoteTS := httptest.NewServer(remoteMux)
		defer remoteTS.Close()
		remoteURL, err := url.Parse(remoteTS.URL)
		if err != nil {
			t.Fatal(err)
		}
		remoteSock := filepath.Join(t.TempDir(), "remote-herdr.sock")
		startFakeHerdrSocket(t, remoteSock, func(method string, params map[string]any) (any, *HerdrError, bool) {
			switch method {
			case "workspace.create":
				return map[string]any{
					"workspace": map[string]any{"workspace_id": "rw-bridge"},
					"root_pane": map[string]any{"pane_id": "rw-bridge:p1"},
				}, nil, false
			case "pane.send_input":
				if txt, _ := params["text"].(string); txt != "" {
					remoteHerdrMu.Lock()
					remoteBridgeCmds = append(remoteBridgeCmds, txt)
					if strings.Contains(txt, "rem-acp-noeff") {
						remoteLastKind = "rem-acp-noeff"
					} else if strings.Contains(txt, "rem-acp") {
						remoteLastKind = "rem-acp"
					}
					remoteHerdrMu.Unlock()
				}
				return map[string]any{"ok": true}, nil, false
			case "agent.get":
				remoteHerdrMu.Lock()
				ak := remoteLastKind
				remoteHerdrMu.Unlock()
				return map[string]any{"agent": map[string]any{"agent": ak, "agent_status": "idle", "interactive_ready": true}}, nil, false
			case "agent.rename", "workspace.close":
				return map[string]any{"ok": true}, nil, false
			case "pane.read":
				return map[string]any{"read": map[string]any{"text": "> ", "revision": 1}}, nil, false
			}
			return map[string]any{"ok": true}, nil, false
		})
		sp.s.herdr.attach(&Machine{
			ID: "node-rem", Name: "node-rem", Home: "/tmp", Online: true,
			conn: newUnixHerdrConn(herdrDialConfig{Socket: remoteSock}),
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
			"rem-tui":       "xhigh",
			"rem-noeff":     "max",
			"rem-acp":       "xhigh",
			"rem-acp-noeff": "max",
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

		// P1-5: relaunchWorkerLossless on remote standalone TUI (with & without supports_effort) and remote ACP plugins.
		sp.mu.Lock()
		wkRemTUIRelaunch := &Worker{
			Name: "wk-rem-tui-rl", Kind: "rem-tui", Machine: "node-rem", Model: "m-rem-tui", Cwd: "/tmp", Thread: mainThread,
			PaneID: "w-old:p1@node-rem", WorkspaceID: "w-old@node-rem", Session: "sess-rem-tui",
			Status: workerStatusRetrying, CreatedAt: time.Now().Add(-time.Minute),
		}
		sp.installWorkerGenerationLocked(wkRemTUIRelaunch)
		refRemTUI := sp.workerRefLocked(wkRemTUIRelaunch)

		wkRemNoEffRelaunch := &Worker{
			Name: "wk-rem-noeff-rl", Kind: "rem-noeff", Machine: "node-rem", Model: "m-rem-noeff", Effort: "high", Cwd: "/tmp", Thread: mainThread,
			PaneID: "w-old2:p1@node-rem", WorkspaceID: "w-old2@node-rem", Session: "sess-rem-noeff",
			Status: workerStatusRetrying, CreatedAt: time.Now().Add(-time.Minute),
		}
		sp.installWorkerGenerationLocked(wkRemNoEffRelaunch)
		refRemNoEff := sp.workerRefLocked(wkRemNoEffRelaunch)

		wkRemACPRelaunch := &Worker{
			Name: "wk-rem-acp-rl", Kind: "rem-acp", Machine: "node-rem", Model: "m-rem-acp", Cwd: "/tmp", Thread: mainThread,
			PaneID: "w-old3:p1@node-rem", WorkspaceID: "w-old3@node-rem", Session: "sess-rem-acp",
			Status: workerStatusRetrying, CreatedAt: time.Now().Add(-time.Minute),
		}
		sp.installWorkerGenerationLocked(wkRemACPRelaunch)
		refRemACP := sp.workerRefLocked(wkRemACPRelaunch)

		wkRemACPNoEffRelaunch := &Worker{
			Name: "wk-rem-acp-noeff-rl", Kind: "rem-acp-noeff", Machine: "node-rem", Model: "m-rem-acp", Effort: "high", Cwd: "/tmp", Thread: mainThread,
			PaneID: "w-old4:p1@node-rem", WorkspaceID: "w-old4@node-rem", Session: "sess-rem-acp-noeff",
			Status: workerStatusRetrying, CreatedAt: time.Now().Add(-time.Minute),
		}
		sp.installWorkerGenerationLocked(wkRemACPNoEffRelaunch)
		refRemACPNoEff := sp.workerRefLocked(wkRemACPNoEffRelaunch)
		sp.mu.Unlock()

		newTUIRef, okTUI := sp.relaunchWorkerLossless(context.Background(), refRemTUI, "rem-tui", "sess-rem-tui", true)
		if !okTUI || newTUIRef.paneID != "w9:p1@node-rem" {
			t.Fatalf("relaunchWorkerLossless(rem-tui) = (%+v, %v), want w9:p1@node-rem", newTUIRef, okTUI)
		}
		if !sp.s.isCustomCommandPane("w9:p1@node-rem") {
			t.Fatalf("relaunchWorkerLossless(rem-tui) must mark custom command pane")
		}
		newNoEffRef, okNoEff := sp.relaunchWorkerLossless(context.Background(), refRemNoEff, "rem-noeff", "sess-rem-noeff", true)
		if !okNoEff || newNoEffRef.paneID != "w9:p1@node-rem" {
			t.Fatalf("relaunchWorkerLossless(rem-noeff) = (%+v, %v), want w9:p1@node-rem", newNoEffRef, okNoEff)
		}
		remoteBodyMu.Lock()
		if len(remoteLaunchPayloads) != 4 {
			remoteBodyMu.Unlock()
			t.Fatalf("expected 4 remote /api/agents payloads, got %d", len(remoteLaunchPayloads))
		}
		pTUI := remoteLaunchPayloads[2]
		pNoEff := remoteLaunchPayloads[3]
		remoteBodyMu.Unlock()
		if pTUI["model"] != "m-rem-tui" || pTUI["effort"] != "xhigh" || pTUI["bypass"] != true {
			t.Fatalf("remote TUI relaunch payload mismatch: %+v", pTUI)
		}
		if pNoEff["model"] != "m-rem-noeff" || pNoEff["effort"] != "" || pNoEff["bypass"] != true {
			t.Fatalf("remote TUI supports_effort=false relaunch leaked effort: %+v", pNoEff)
		}
		sp.mu.Lock()
		if wkRemTUIRelaunch.Run == nil || wkRemTUIRelaunch.Run[1] != "xhigh" || wkRemNoEffRelaunch.Run == nil || wkRemNoEffRelaunch.Run[1] != "" {
			sp.mu.Unlock()
			t.Fatalf("remote TUI relaunch Run mismatch: tui=%+v noeff=%+v", wkRemTUIRelaunch.Run, wkRemNoEffRelaunch.Run)
		}
		sp.mu.Unlock()

		newACPRef, okACP := sp.relaunchWorkerLossless(context.Background(), refRemACP, "rem-acp", "sess-rem-acp", true)
		if !okACP || newACPRef.paneID != "rw-bridge:p1@node-rem" {
			t.Fatalf("relaunchWorkerLossless(rem-acp) = (%+v, %v), want rw-bridge:p1@node-rem", newACPRef, okACP)
		}
		newACPNoEffRef, okACPNoEff := sp.relaunchWorkerLossless(context.Background(), refRemACPNoEff, "rem-acp-noeff", "sess-rem-acp-noeff", true)
		if !okACPNoEff || newACPNoEffRef.paneID != "rw-bridge:p1@node-rem" {
			t.Fatalf("relaunchWorkerLossless(rem-acp-noeff) = (%+v, %v), want rw-bridge:p1@node-rem", newACPNoEffRef, okACPNoEff)
		}
		remoteHerdrMu.Lock()
		gotBridgeCmds := slices.Clone(remoteBridgeCmds)
		remoteHerdrMu.Unlock()
		if len(gotBridgeCmds) != 2 {
			t.Fatalf("expected 2 remote ACP bridge launch commands, got %d: %v", len(gotBridgeCmds), gotBridgeCmds)
		}
		if !strings.Contains(gotBridgeCmds[0], "_bridge rem-acp") || !strings.Contains(gotBridgeCmds[0], "--resume sess-rem-acp") ||
			!strings.Contains(gotBridgeCmds[0], "--model m-rem-acp") || !strings.Contains(gotBridgeCmds[0], "--effort xhigh") ||
			!strings.Contains(gotBridgeCmds[0], " -y") {
			t.Fatalf("remote ACP relaunch bridge command missing flags: %s", gotBridgeCmds[0])
		}
		if !strings.Contains(gotBridgeCmds[1], "_bridge rem-acp-noeff") || strings.Contains(gotBridgeCmds[1], "--effort") {
			t.Fatalf("remote ACP supports_effort=false leaked --effort: %s", gotBridgeCmds[1])
		}
		sp.mu.Lock()
		if wkRemACPRelaunch.Run == nil || wkRemACPRelaunch.Run[1] != "xhigh" || wkRemACPNoEffRelaunch.Run == nil || wkRemACPNoEffRelaunch.Run[1] != "" {
			sp.mu.Unlock()
			t.Fatalf("remote ACP relaunch Run mismatch: acp=%+v noeff=%+v", wkRemACPRelaunch.Run, wkRemACPNoEffRelaunch.Run)
		}
		sp.mu.Unlock()

		// 8) P1-6: supports_effort=false plugin on s.sup==nil (remote node) AND with dynamic models_command
		//    must never leak DefaultEffort, Efforts, or per-model Efforts.
		fakeModelsCmd := filepath.Join(home, "fake-models-cmd")
		modelsScript := "#!/bin/sh\nprintf '{\"default\":\"m-dyn\",\"default_effort\":\"high\",\"efforts\":[\"low\",\"high\"],\"models\":[{\"id\":\"m-dyn\",\"efforts\":[\"low\",\"high\"]}]}'\n"
		if err := os.WriteFile(fakeModelsCmd, []byte(modelsScript), 0o755); err != nil {
			t.Fatal(err)
		}
		writeManifest("demo-noeff-dyn.json", map[string]any{
			"id":              "demo-noeff-dyn",
			"protocol":        "acp",
			"command":         fakeBin,
			"supports_effort": false,
			"default_effort":  "high",
			"models_command":  []string{fakeModelsCmd},
		})
		invalidateAgentPluginCatalogCache()

		nodeSrv := &Server{home: home, dataDir: dataDir, sup: nil}
		for _, kindID := range []string{"demo-noeff", "demo-noeff-dyn"} {
			nreq := httptest.NewRequest(http.MethodGet, "/api/models?kind="+kindID+"&refresh=1", nil)
			nrec := httptest.NewRecorder()
			nodeSrv.listModels(nrec, nreq)
			if nrec.Code != http.StatusOK {
				t.Fatalf("node listModels(%s) HTTP %d: %s", kindID, nrec.Code, nrec.Body.String())
			}
			var mi ModelInfo
			if err := json.Unmarshal(nrec.Body.Bytes(), &mi); err != nil {
				t.Fatal(err)
			}
			if mi.DefaultEffort != "" || len(mi.Efforts) != 0 {
				t.Fatalf("node (s.sup==nil) listModels(%s) leaked effort: default_effort=%q efforts=%v", kindID, mi.DefaultEffort, mi.Efforts)
			}
			for _, opt := range mi.Models {
				if len(opt.Efforts) != 0 {
					t.Fatalf("node listModels(%s) model %q leaked efforts: %v", kindID, opt.ID, opt.Efforts)
				}
			}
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

	t.Run("parseContextWindowSize handles decimals, negatives, overflow, and NaN/Inf cleanly (P2-7)", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			raw  string
			want int
		}{
			{"1.05M", 1050000},
			{"200K", 200000},
			{"1M", 1000000},
			{"1,048,576", 1048576},
			{"-200K", 0},
			{"-1M", 0},
			{"-100000", 0},
			{"0K", 0},
			{"500", 0},
			{"999999999999999999999M", 0},
			{"1000000000000", 0},
			{"1000M", 0},
			{"NaNM", 0},
			{"nanK", 0},
			{"InfM", 0},
			{"+InfK", 0},
			{"-InfM", 0},
			{"", 0},
			{"-", 0},
			{"K", 0},
			{"M", 0},
			{"abcK", 0},
		}
		for _, tc := range cases {
			if got := parseContextWindowSize(tc.raw); got != tc.want {
				t.Errorf("parseContextWindowSize(%q) = %d, want %d", tc.raw, got, tc.want)
			}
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

		// P2-4: uppercase, invalid punctuation, leading digits/hyphens, and multi-byte UTF-8 >32 bytes
		// must fold into valid UTF-8 matching ^[a-z][a-z0-9_-]{0,31}$.
		for _, raw := range []string{
			"123-UPPER_CASE Name! With Spaces And Symbols Exceeding 32 Bytes",
			"---___leading-dashes-and-underscores-over-32-bytes",
			strings.Repeat("中文任务名称", 8),
			"abc-" + strings.Repeat("字", 20) + "-tail",
		} {
			got := herdrAgentName(raw)
			if !utf8.ValidString(got) || len(got) > 32 || !herdrNameRe.MatchString(got) {
				t.Fatalf("herdrAgentName(%q) = %q (len=%d validUTF8=%v), violates Herdr regex", raw, got, len(got), utf8.ValidString(got))
			}
		}
	})

	t.Run("64-char worker survives h.named loss across tick, reconcile, display, stopWorker, ForgetName, and @machine call (P1-1, P2-4)", func(t *testing.T) {
		longName := "impl-collie-harness-evolution-64char-hnamed-recovery-verify-0001"
		folded := herdrAgentName(longName)
		if len(longName) != 64 || folded == longName || len(folded) > 32 {
			t.Fatalf("bad test setup: len=%d folded=%q", len(longName), folded)
		}

		var mu sync.Mutex
		closedWS := []string{}
		var remotePromptTarget string
		sp, herdr := newFakeHerdrSuper(t, func(method string, params map[string]any) (any, *HerdrError, bool) {
			mu.Lock()
			defer mu.Unlock()
			switch method {
			case "agent.list":
				return map[string]any{
					"agents": []map[string]any{
						{
							"pane_id":      "ws-cand:p1",
							"workspace_id": "ws-cand",
							"name":         folded,
							"agent":        "codex",
							"agent_status": "idle",
						},
					},
				}, nil, false
			case "workspace.close":
				if ws, _ := params["workspace_id"].(string); ws != "" {
					closedWS = append(closedWS, ws)
				}
				return map[string]any{"ok": true}, nil, false
			}
			return map[string]any{"ok": true}, nil, false
		})

		// Attach a fake remote machine to test Herdr.call splitting @machine before folding (P2-4).
		remoteSock := filepath.Join(t.TempDir(), "remote-call.sock")
		startFakeHerdrSocket(t, remoteSock, func(method string, params map[string]any) (any, *HerdrError, bool) {
			if method == "agent.prompt" {
				mu.Lock()
				remotePromptTarget, _ = params["target"].(string)
				mu.Unlock()
				return map[string]any{"ok": true}, nil, false
			}
			return map[string]any{"ok": true}, nil, false
		})
		herdr.attach(&Machine{
			ID: "node-m1", Name: "node-m1", Home: "/tmp", Online: true,
			conn: newUnixHerdrConn(herdrDialConfig{Socket: remoteSock}),
		})

		// P2-4: target "<64-char>@node-m1" splits @node-m1 before folding so it routes to node-m1 with folded name.
		if err := herdr.Call(context.Background(), "agent.prompt", map[string]any{"target": longName + "@node-m1", "text": "hi"}, nil); err != nil {
			t.Fatalf("Herdr.call(longName@node-m1): %v", err)
		}
		mu.Lock()
		gotRemoteTarget := remotePromptTarget
		mu.Unlock()
		if gotRemoteTarget != folded {
			t.Fatalf("Herdr.call(longName@node-m1) forwarded target=%q, want folded %q", gotRemoteTarget, folded)
		}

		// Populate h.names[folded] without h.named (simulating h.named cleared by transient empty pane.list).
		now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
		sp.nowFn = func() time.Time { return now }
		liveFolded := map[string]liveAgent{
			folded: {Name: folded, Pane: "ws-64:p1", Workspace: "ws-64", Kind: "codex", Status: workerStatusWorking, Session: "sess-64"},
		}
		byPaneFolded := map[string]liveAgent{
			"ws-64:p1": liveFolded[folded],
		}

		// 1) workerTickAgent matches folded name both by paneID and by live[folded] fallback.
		if ag, ok := workerTickAgent(longName, "ws-64:p1", liveFolded, byPaneFolded); !ok || ag.Pane != "ws-64:p1" {
			t.Fatalf("workerTickAgent(byPane folded) = (%+v, %v), want ws-64:p1", ag, ok)
		}
		if ag, ok := workerTickAgent(longName, "", liveFolded, map[string]liveAgent{}); !ok || ag.Pane != "ws-64:p1" {
			t.Fatalf("workerTickAgent(live[folded]) = (%+v, %v), want ws-64:p1", ag, ok)
		}

		// 2) workerMatchesLivePane matches folded name.
		wkActive := &Worker{
			Name: longName, Kind: "codex", Cwd: "/tmp", Thread: mainThread,
			PaneID: "ws-64:p1", WorkspaceID: "ws-64", Session: "sess-64",
			Status: workerStatusWorking, CreatedAt: now.Add(-time.Minute),
		}
		if !workerMatchesLivePane(wkActive, byPaneFolded["ws-64:p1"], now) {
			t.Fatalf("workerMatchesLivePane must match 32-char folded name when h.named is cleared")
		}

		// 3) reconcileWorkerTickLocked keeps active 64-char worker alive and self-heals h.named via rememberPanes.
		sp.mu.Lock()
		sp.installWorkerGenerationLocked(wkActive)
		plan := tickPlan{}
		liveCopy := map[string]liveAgent{folded: liveFolded[folded]}
		sp.reconcileWorkerTickLocked(wkActive, liveCopy, byPaneFolded, map[string]bool{"": true}, now, now, &plan)
		missed := sp.workerMissed[longName]
		sp.mu.Unlock()
		if missed != 0 || wkActive.Ended {
			t.Fatalf("active 64-char worker must stay alive with folded pane name: ended=%v missed=%d", wkActive.Ended, missed)
		}
		if len(plan.rememberPanes) != 1 || plan.rememberPanes[0].name != longName || plan.rememberPanes[0].paneID != "ws-64:p1" {
			t.Fatalf("reconcileWorkerTickLocked must queue rememberPanes to self-heal h.named: %+v", plan.rememberPanes)
		}
		sp.processBlockedWorkers(context.Background(), &plan, now)
		if got := herdr.Name("ws-64:p1"); got != longName {
			t.Fatalf("herdr.Name after self-heal = %q, want canonical %q", got, longName)
		}

		// 4) Ended 64-char worker restores when herdr returns folded name and self-heals h.named.
		herdr.ForgetPane("ws-64:p1")
		sp.mu.Lock()
		wkEnded := &Worker{
			Name: longName, Kind: "codex", Cwd: "/tmp", Thread: mainThread,
			PaneID: "ws-64:p1", WorkspaceID: "ws-64", Session: "sess-64",
			Status: workerStatusGone, Ended: true, EndedAt: now.Add(-10 * time.Second),
			CreatedAt: now.Add(-time.Minute),
		}
		sp.installWorkerGenerationLocked(wkEnded)
		restorePlan := tickPlan{herdrRecovered: true}
		restoreLive := map[string]liveAgent{folded: liveFolded[folded]}
		sp.reconcileWorkerTickLocked(wkEnded, restoreLive, byPaneFolded, map[string]bool{"": true}, now, now, &restorePlan)
		restoredEnded := wkEnded.Ended
		sp.mu.Unlock()
		if restoredEnded {
			t.Fatalf("ended 64-char worker failed to restore from folded pane name")
		}
		if len(restorePlan.rememberPanes) != 1 || restorePlan.rememberPanes[0].name != longName {
			t.Fatalf("ended worker restore must queue rememberPanes: %+v", restorePlan.rememberPanes)
		}
		sp.processBlockedWorkers(context.Background(), &restorePlan, now)
		if got := herdr.Name("ws-64:p1"); got != longName {
			t.Fatalf("herdr.Name after ended restore = %q, want canonical %q", got, longName)
		}

		// 5) ForgetName clears BOTH canonical and folded keys in h.names so paneOfName never returns stale pane.
		herdr.mu.Lock()
		herdr.names[longName] = "ws-stale:p1"
		herdr.names[folded] = "ws-stale:p1"
		herdr.mu.Unlock()
		herdr.ForgetName(longName)
		herdr.mu.RLock()
		_, hasCanon := herdr.names[longName]
		_, hasFolded := herdr.names[folded]
		herdr.mu.RUnlock()
		if hasCanon || hasFolded {
			t.Fatalf("ForgetName(%q) left stale h.names entries: canon=%v folded=%v", longName, hasCanon, hasFolded)
		}

		// 6) stopWorker closes name_taken candidate workspace even when wsOwner holds the 32-char folded name.
		herdr.ForgetPane("ws-cand:p1")
		sp.mu.Lock()
		wkStop := &Worker{
			Name: longName, Kind: "codex", Cwd: "/tmp", Thread: mainThread,
			Status:    workerStatusFailed,
			Note:      "agent_name_taken candidates: pane_id=ws-cand:p1 workspace_id=ws-cand",
			CreatedAt: now.Add(-time.Minute),
		}
		sp.installWorkerGenerationLocked(wkStop)
		sp.mu.Unlock()
		code, body := sp.s.stopWorker(context.Background(), longName, true)
		if code != http.StatusOK {
			t.Fatalf("stopWorker(64-char name_taken folded owner) HTTP %d: %+v", code, body)
		}
		mu.Lock()
		gotClosed := slices.Clone(closedWS)
		mu.Unlock()
		if !slices.Contains(gotClosed, "ws-cand") {
			t.Fatalf("stopWorker did not close name_taken candidate workspace owned by folded name: closed=%v", gotClosed)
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
