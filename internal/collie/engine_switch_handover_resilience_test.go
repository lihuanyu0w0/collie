package collie

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestScreenClassifiersAgyReadinessAndUnsentPaste(t *testing.T) {
	t.Parallel()

	const divider = "────────────────────────────────────────────────────────────────"

	cases := []struct {
		name            string
		screen          string
		wantAgyReady    bool
		wantBooting     bool
		wantUnsentPaste bool
	}{
		{
			name:            "empty PTY during initial startup",
			screen:          "",
			wantAgyReady:    false,
			wantBooting:     false,
			wantUnsentPaste: false,
		},
		{
			name:            "bare shell before agy enters TUI",
			screen:          "user@dev:~/router$ agy --model gemini-4-neon-high --dangerously-skip-permissions\nuser@dev:~/router$ ",
			wantAgyReady:    false,
			wantBooting:     true,
			wantUnsentPaste: false,
		},
		{
			name:            "Antigravity banner and loading line before composer mounts",
			screen:          "Antigravity CLI 1.6.7\nLoading conversations...\n",
			wantAgyReady:    false,
			wantBooting:     true,
			wantUnsentPaste: false,
		},
		{
			name:            "Antigravity banner only without prompt or footer",
			screen:          "  Antigravity CLI 1.6.7\n  Gemini Neon · high\n",
			wantAgyReady:    false,
			wantBooting:     true,
			wantUnsentPaste: false,
		},
		{
			name: "ready Antigravity TUI with empty composer and footer",
			screen: strings.Join([]string{
				"Antigravity CLI 1.6.7",
				divider,
				">",
				divider,
				"? for shortcuts        auto · Gemini Neon · high",
			}, "\n"),
			wantAgyReady:    true,
			wantBooting:     false,
			wantUnsentPaste: false,
		},
		{
			name: "ready Antigravity TUI with placeholder prompt",
			screen: strings.Join([]string{
				divider,
				"> Type your message or @path/to/file",
				divider,
				"? for shortcuts        auto · Gemini Neon · high",
			}, "\n"),
			wantAgyReady:    true,
			wantBooting:     false,
			wantUnsentPaste: false,
		},
		{
			name: "frozen composer holding unsubmitted multiline paste (+ N more lines)",
			screen: strings.Join([]string{
				"Antigravity CLI 1.6.7",
				divider,
				"> + 283 more lines ... + 71 more lines",
				divider,
				"? for shortcuts        auto · Gemini Neon · high",
			}, "\n"),
			wantAgyReady:    false,
			wantBooting:     false,
			wantUnsentPaste: true,
		},
		{
			name: "frozen composer holding bracketed pasted content marker",
			screen: strings.Join([]string{
				divider,
				"❯ [Pasted content +120 lines]",
				divider,
				"? for shortcuts",
			}, "\n"),
			wantAgyReady:    false,
			wantBooting:     false,
			wantUnsentPaste: true,
		},
		{
			name: "scrollback prose mentioning + 12 more lines above empty composer is clean",
			screen: strings.Join([]string{
				"● Summarized diff (+ 12 more lines collapsed in git output).",
				divider,
				">",
				divider,
				"? for shortcuts        auto · Gemini Neon · high",
			}, "\n"),
			wantAgyReady:    true,
			wantBooting:     false,
			wantUnsentPaste: false,
		},
		{
			name: "Antigravity login screen is not ready",
			screen: strings.Join([]string{
				"Welcome to the Antigravity CLI. You are currently not signed in.",
				"Select login method:",
				"> 1. Google OAuth",
			}, "\n"),
			wantAgyReady:    false,
			wantBooting:     false,
			wantUnsentPaste: false,
		},
		{
			name: "actively working Antigravity screen is not idle-ready",
			screen: strings.Join([]string{
				"⣻ Loading tool output...",
				divider,
				"> Auto mode: edits & safe commands auto-approved (shift+tab to cycle)",
				divider,
				"esc to cancel        auto · Gemini Neon · high",
			}, "\n"),
			wantAgyReady:    false,
			wantBooting:     false,
			wantUnsentPaste: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := screenLooksAgyReady(tc.screen); got != tc.wantAgyReady {
				t.Fatalf("screenLooksAgyReady() = %v, want %v\nscreen:\n%s", got, tc.wantAgyReady, tc.screen)
			}
			if got := screenLooksTUIBooting(tc.screen); got != tc.wantBooting {
				t.Fatalf("screenLooksTUIBooting() = %v, want %v\nscreen:\n%s", got, tc.wantBooting, tc.screen)
			}
			if got := screenHasUnsentPasteBanner(tc.screen); got != tc.wantUnsentPaste {
				t.Fatalf("screenHasUnsentPasteBanner() = %v, want %v\nscreen:\n%s", got, tc.wantUnsentPaste, tc.screen)
			}
		})
	}

	// Unsent multiline paste in composer is also recognized by screenHasUnsentPrompt.
	stuck := "Antigravity CLI 1.6.7\n────\n> + 283 more lines ... + 71 more lines\n────\n? for shortcuts"
	if !screenHasUnsentPrompt(stuck, "[collie] Session start.\n...") {
		t.Fatal("screenHasUnsentPrompt must detect Antigravity collapsed multiline paste in composer")
	}
}

func TestAgyStartupReadinessGateBlocksPrematureDeliveryUntilComposerSettles(t *testing.T) {
	ctx := t.Context()

	t.Run("router agy waits past blank, shell, and loading screens then settles before Turn-1 delivery", func(t *testing.T) {
		_, sp, mock, _ := newRouterAckTestEnv(t, "agy", "idle", "", false)
		sp.st.Settings.AskPermissions = true
		now := time.Date(2027, 1, 1, 3, 3, 18, 0, time.UTC)
		sp.nowFn = func() time.Time { return now }
		sp.paneStartupSettleDelay = 1500 * time.Millisecond
		sp.paneStartupMaxWait = 45 * time.Second

		// Simulate ensureRouterLaunch arming the slow-init startup gate for w1/r1:p1
		// while herdr prematurely reports agent_status=idle + interactive_ready=true.
		sp.mu.Lock()
		sp.routerFresh = true
		sp.armPaneStartupGateLocked(mock.pane.paneID, "agy", now)
		sp.mu.Unlock()

		trig := sp.Ingest("chat", mainThread, "you", "first message right after switch", "", routerName, "")
		if trig == nil {
			t.Fatal("expected trigger")
		}

		// Phase 1: blank PTY (03:03:19) -> blocked.
		now = now.Add(1 * time.Second)
		sp.tickRouter(ctx)
		if mock.promptCount() != 0 || trig.Status != "queued" {
			t.Fatalf("blank PTY must block premature delivery: prompts=%d status=%q", mock.promptCount(), trig.Status)
		}

		// Phase 2: bare shell before agy enters TUI (03:03:22) -> blocked.
		mock.setStatusScreen("idle", "user@dev:~/router$ agy --model gemini-4-neon-high\nuser@dev:~/router$ ")
		now = now.Add(3 * time.Second)
		sp.tickRouter(ctx)
		if mock.promptCount() != 0 || trig.Status != "queued" {
			t.Fatalf("bare shell screen must block delivery: prompts=%d status=%q", mock.promptCount(), trig.Status)
		}

		// Phase 3: banner + loading conversations (03:03:32, 14s in) -> blocked.
		mock.setStatusScreen("idle", "Antigravity CLI 1.6.7\nLoading conversations...\n")
		now = now.Add(10 * time.Second)
		sp.tickRouter(ctx)
		if mock.promptCount() != 0 || trig.Status != "queued" {
			t.Fatalf("loading screen must block delivery: prompts=%d status=%q", mock.promptCount(), trig.Status)
		}

		// Phase 4: TUI finishes init and renders composer (03:03:35) -> first ready observation arms 1.5s settle grace.
		readyScreen := "Antigravity CLI 1.6.7\n────────────────────\n>\n────────────────────\n? for shortcuts   auto · Gemini Neon · high"
		mock.setStatusScreen("idle", readyScreen)
		now = now.Add(3 * time.Second)
		sp.tickRouter(ctx)
		if mock.promptCount() != 0 || trig.Status != "queued" {
			t.Fatalf("first ready frame after booting must wait settle grace: prompts=%d status=%q", mock.promptCount(), trig.Status)
		}

		// Phase 5: still inside settle grace (+1.0s < 1.5s) -> still waiting.
		now = now.Add(1 * time.Second)
		sp.tickRouter(ctx)
		if mock.promptCount() != 0 || trig.Status != "queued" {
			t.Fatalf("mid-settle tick must still wait: prompts=%d status=%q", mock.promptCount(), trig.Status)
		}

		// Phase 6: settle grace elapsed (+0.6s -> 1.6s total) -> delivers Turn-1 cleanly once and clears gate!
		now = now.Add(600 * time.Millisecond)
		sp.tickRouter(ctx)
		if mock.promptCount() != 1 || trig.Status != "delivered" {
			t.Fatalf("settled agy composer must deliver cleanly: prompts=%d status=%q", mock.promptCount(), trig.Status)
		}
		if sp.hasPaneStartupGate(mock.pane.paneID) {
			t.Fatal("startup gate must be cleared after ready delivery")
		}
	})

	t.Run("worker agy startup gate delays initial brief until TUI composer settles", func(t *testing.T) {
		_, sp, mock, _ := newRouterAckTestEnv(t, "agy", "idle", "", false)
		sp.st.Settings.AskPermissions = true
		now := time.Date(2027, 1, 1, 3, 5, 0, 0, time.UTC)
		sp.nowFn = func() time.Time { return now }
		sp.paneStartupSettleDelay = 1 * time.Second
		sp.paneStartupMaxWait = 30 * time.Second

		mock.mu.Lock()
		mock.pane.name = "wk-agy-boot"
		mock.pane.paneID = "w2:p1"
		mock.pane.wsID = "w2"
		mock.pane.screen = "Antigravity CLI 1.6.7\nInitializing...\n"
		mock.mu.Unlock()

		sp.mu.Lock()
		w := &Worker{
			Name:        "wk-agy-boot",
			Kind:        "agy",
			Status:      workerStatusIdle,
			Thread:      mainThread,
			PaneID:      "w2:p1",
			WorkspaceID: "w2",
			CreatedAt:   now,
		}
		sp.st.Workers[w.Name] = w
		sp.armPaneStartupGateLocked("w2:p1", "agy", now)
		brief := sp.ingestLocked("system", mainThread, routerName, "worker brief", "", w.Name, w.Name)
		ref := sp.workerRefLocked(w)
		sp.mu.Unlock()

		la := liveAgent{Name: w.Name, Pane: "w2:p1", Kind: "agy", Status: "idle", Ready: true}
		sp.dispatchWorkerTick(ctx, ctx, w.Name, []*Trigger{brief}, ref, la, true)
		if mock.promptCount() != 0 || brief.Status != "queued" {
			t.Fatalf("booting worker must not receive brief early: prompts=%d status=%q", mock.promptCount(), brief.Status)
		}

		mock.setStatusScreen("idle", "────\n>\n────\n? for shortcuts")
		now = now.Add(2 * time.Second)
		sp.dispatchWorkerTick(ctx, ctx, w.Name, []*Trigger{brief}, ref, la, true)
		if mock.promptCount() != 0 {
			t.Fatalf("first ready worker frame must wait settle grace, got prompts=%d", mock.promptCount())
		}

		now = now.Add(1100 * time.Millisecond)
		sp.dispatchWorkerTick(ctx, ctx, w.Name, []*Trigger{brief}, ref, la, true)
		if mock.promptCount() != 1 || brief.Status != "delivered" {
			t.Fatalf("settled worker must deliver brief cleanly: prompts=%d status=%q", mock.promptCount(), brief.Status)
		}
	})
}

func TestEngineSwitchColdFallbackWhenOldEngineTimesOutOrCircuitOpen(t *testing.T) {
	t.Parallel()

	newMockSwitchEnv := func(t *testing.T, routerStatus string, hangPrompt bool) (*Server, *Super, *atomic.Int32, *sync.Mutex, *[]string, func(bool), func(string)) {
		t.Helper()
		dir := t.TempDir()
		sockPath := filepath.Join(dir, "herdr.sock")
		ln, err := net.Listen("unix", sockPath)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })

		var (
			mu       sync.Mutex
			status   = routerStatus
			hang     = hangPrompt
			closedWS []string
			prompts  atomic.Int32
		)
		stopCh := make(chan struct{})
		t.Cleanup(func() { close(stopCh) })

		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go func(conn net.Conn) {
					defer conn.Close()
					dec := json.NewDecoder(conn)
					enc := json.NewEncoder(conn)
					for {
						var req struct {
							ID     string         `json:"id"`
							Method string         `json:"method"`
							Params map[string]any `json:"params"`
						}
						if err := dec.Decode(&req); err != nil {
							return
						}
						switch req.Method {
						case "agent.list":
							mu.Lock()
							st := status
							mu.Unlock()
							agents := []map[string]any{{
								"pane_id":           "wARF:p1",
								"workspace_id":      "wARF",
								"name":              routerName,
								"agent":             "agy",
								"agent_status":      st,
								"interactive_ready": true,
								"agent_session":     map[string]any{"kind": "id", "value": "agy-stuck-sess"},
							}}
							_ = enc.Encode(map[string]any{"id": req.ID, "ok": true, "result": map[string]any{"agents": agents}})
						case "pane.read":
							_ = enc.Encode(map[string]any{
								"id": req.ID, "ok": true,
								"result": map[string]any{"read": map[string]any{"text": ">\n? for shortcuts", "revision": 1}},
							})
						case "agent.prompt":
							prompts.Add(1)
							mu.Lock()
							shouldHang := hang
							mu.Unlock()
							if shouldHang {
								// Simulate frozen target pane: never reply until client deadline closes socket.
								select {
								case <-stopCh:
								case <-time.After(30 * time.Second):
								}
								return
							}
							_ = enc.Encode(map[string]any{"id": req.ID, "ok": true, "result": map[string]any{}})
						case "pane.get":
							_ = enc.Encode(map[string]any{
								"id": req.ID, "ok": true,
								"result": map[string]any{"pane": map[string]any{"pane_id": "wARF:p1", "workspace_id": "wARF"}},
							})
						case "workspace.list":
							_ = enc.Encode(map[string]any{
								"id": req.ID, "ok": true,
								"result": map[string]any{"workspaces": []map[string]any{{"workspace_id": "wARF", "label": routerLabel}}},
							})
						case "workspace.close":
							wsID, _ := req.Params["workspace_id"].(string)
							mu.Lock()
							closedWS = append(closedWS, wsID)
							mu.Unlock()
							_ = enc.Encode(map[string]any{"id": req.ID, "ok": true, "result": map[string]any{}})
						case "workspace.create":
							_ = enc.Encode(map[string]any{
								"id": req.ID, "ok": false,
								"error": map[string]any{"code": "test_stop", "message": "test stub"},
							})
						default:
							_ = enc.Encode(map[string]any{"id": req.ID, "ok": true, "result": map[string]any{}})
						}
					}
				}(c)
			}
		}()

		srv, sp := newHandoverTestSuper(t)
		srv.herdr = newHerdr(sockPath, "test-hub", dir)
		srv.engineLookup = engineTestLookup("agy", "claude", "codex")
		sp.st.Settings.RouterKind = "antigravity"
		sp.st.Settings.RouterModel = "gemini-4-neon-high"
		sp.handoverPromptTimeout = 80 * time.Millisecond
		sp.st.Entries = append(sp.st.Entries, &Entry{
			ID: "e1", Role: "user", Thread: mainThread, Text: "keep this in messages.md", At: time.Now().Add(-time.Minute),
		})
		setHang := func(v bool) {
			mu.Lock()
			hang = v
			mu.Unlock()
		}
		setStatus := func(v string) {
			mu.Lock()
			status = v
			mu.Unlock()
		}
		return srv, sp, &prompts, &mu, &closedWS, setHang, setStatus
	}

	t.Run("direct UI engine switch falls back to cold switch when old engine handover prompt times out", func(t *testing.T) {
		t.Parallel()
		srv, sp, prompts, mu, closedWS, _, _ := newMockSwitchEnv(t, "idle", true)

		start := time.Now()
		rec := engineSwitchRequest(t, srv, http.MethodPost, "/api/super/router/engine",
			`{"kind":"claude","model":"claude-sonnet-4-5","confirm":true}`)
		elapsed := time.Since(start)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("switch status = %d, want 202 (must not deadlock with 502): %s", rec.Code, rec.Body.String())
		}
		if elapsed > 5*time.Second {
			t.Fatalf("cold fallback took too long (%s), expected bounded handoverPromptTimeout", elapsed)
		}
		body := decodeEngineBody(t, rec)
		if body["ok"] != true || body["switched"] != true || body["mode"] != "restart" || body["handover_skipped"] != true || body["kind"] != "claude" {
			t.Fatalf("unexpected cold fallback response: %#v", body)
		}
		waitRouterLaunchDone(t, sp)

		sp.mu.Lock()
		gotKind := sp.st.Settings.RouterKind
		gotModel := sp.st.Settings.RouterModel
		hasHandover := sp.handover != nil
		prevUnflushed := sp.routerPrevUnflushed
		sp.mu.Unlock()
		if gotKind != "claude" || gotModel != "claude-sonnet-4-5" {
			t.Fatalf("settings not switched: kind=%q model=%q", gotKind, gotModel)
		}
		if hasHandover {
			t.Fatal("cold fallback must not leave sp.handover active")
		}
		if prompts.Load() != 1 {
			t.Fatalf("expected exactly 1 bounded handover prompt attempt, got %d", prompts.Load())
		}
		mu.Lock()
		closed := append([]string(nil), (*closedWS)...)
		mu.Unlock()
		if len(closed) == 0 || closed[0] != "wARF" {
			t.Fatalf("expected frozen old workspace wARF closed, got %v", closed)
		}
		if prevUnflushed == nil || prevUnflushed.Session != "agy-stuck-sess" {
			t.Fatalf("expected cold-switch session archive pointer, got %+v", prevUnflushed)
		}
		if b, err := os.ReadFile(filepath.Join(sp.memDir(), "messages.md")); err != nil || !strings.Contains(string(b), "keep this in messages.md") {
			t.Fatalf("expected memory/messages.md refreshed on disk before cold switch, err=%v body=%q", err, string(b))
		}
		waitRouterFilesSettled(t, sp.dir)
	})

	t.Run("switch when delivery circuit is already open cold-switches immediately with zero handover prompts", func(t *testing.T) {
		t.Parallel()
		srv, sp, prompts, mu, closedWS, _, _ := newMockSwitchEnv(t, "idle", true)

		sp.mu.Lock()
		sp.routerWorkingPane = "wARF:p1"
		sp.paneDeliveryBackoff = map[string]*panePromptBackoff{
			"wARF:p1": {
				paneID:              "wARF:p1",
				consecutiveTimeouts: 3,
				circuitOpen:         true,
				circuitOpenedAt:     time.Now().Add(-time.Minute),
			},
		}
		sp.mu.Unlock()

		rec := engineSwitchRequest(t, srv, http.MethodPost, "/api/super/router/engine",
			`{"kind":"claude","model":"claude-opus-4-6","confirm":true}`)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("circuit-open switch status = %d, want 202: %s", rec.Code, rec.Body.String())
		}
		body := decodeEngineBody(t, rec)
		if body["mode"] != "restart" || body["handover_skipped"] != true || body["kind"] != "claude" {
			t.Fatalf("unexpected circuit-open switch body: %#v", body)
		}
		waitRouterLaunchDone(t, sp)
		if prompts.Load() != 0 {
			t.Fatalf("circuit-open switch must skip hanging handover prompt, got %d prompts", prompts.Load())
		}
		mu.Lock()
		closedCount := len(*closedWS)
		mu.Unlock()
		if closedCount == 0 {
			t.Fatal("expected old workspace closed on circuit-open switch")
		}
		sp.mu.Lock()
		stillOpen := sp.isPaneDeliveryCircuitOpenLocked("wARF:p1")
		sp.mu.Unlock()
		if stillOpen {
			t.Fatal("engine switch must clear old pane delivery circuit breaker")
		}
		waitRouterFilesSettled(t, sp.dir)
	})

	t.Run("force:true on idle-but-frozen pane skips handover prompt immediately", func(t *testing.T) {
		t.Parallel()
		srv, sp, prompts, mu, closedWS, _, _ := newMockSwitchEnv(t, "idle", true)

		rec := engineSwitchRequest(t, srv, http.MethodPost, "/api/super/router/engine",
			`{"kind":"claude","confirm":true,"force":true}`)
		if rec.Code != http.StatusAccepted || decodeEngineBody(t, rec)["mode"] != "restart" {
			t.Fatalf("force idle switch = %d %s, want 202 restart", rec.Code, rec.Body.String())
		}
		waitRouterLaunchDone(t, sp)
		if prompts.Load() != 0 {
			t.Fatalf("force:true must skip handover prompt even when pane reports idle, got %d prompts", prompts.Load())
		}
		mu.Lock()
		closedCount := len(*closedWS)
		mu.Unlock()
		if closedCount == 0 {
			t.Fatal("force:true must close old frozen workspace")
		}
		waitRouterFilesSettled(t, sp.dir)
	})

	t.Run("queued switch auto-drains via cold switch when old pane times out on handover", func(t *testing.T) {
		t.Parallel()
		srv, sp, prompts, mu, closedWS, _, setStatus := newMockSwitchEnv(t, "working", true)

		// Enqueue switch while working.
		rec := engineSwitchRequest(t, srv, http.MethodPost, "/api/super/router/engine",
			`{"kind":"claude","model":"claude-sonnet-4-5","confirm":true}`)
		if rec.Code != http.StatusAccepted || decodeEngineBody(t, rec)["mode"] != "queued" {
			t.Fatalf("queue switch = %d %s, want 202 queued", rec.Code, rec.Body.String())
		}

		// Router flips to idle, then handover prompt hangs and times out -> must cold-switch!
		setStatus("idle")
		liveIdle, _ := sp.liveAgents(t.Context())
		sp.checkHandoverAt(t.Context(), liveIdle, false, time.Now())
		waitRouterLaunchDone(t, sp)

		sp.mu.Lock()
		gotKind := sp.st.Settings.RouterKind
		gotPending := sp.pendingEngineSwitch
		sp.mu.Unlock()
		if gotKind != "claude" || gotPending != nil {
			t.Fatalf("queued switch must cold-fallback on handover timeout: kind=%q pending=%+v", gotKind, gotPending)
		}
		if prompts.Load() != 1 {
			t.Fatalf("expected 1 timed-out handover attempt before cold switch, got %d", prompts.Load())
		}
		mu.Lock()
		closedCount := len(*closedWS)
		mu.Unlock()
		if closedCount == 0 {
			t.Fatal("queued cold fallback must close old frozen workspace")
		}
		waitRouterFilesSettled(t, sp.dir)
	})

	t.Run("superRestartRouter(handover=true) and RestorePrimaryRouter cold-fallback on handover timeout", func(t *testing.T) {
		t.Parallel()
		srv, sp, _, mu, closedWS, _, _ := newMockSwitchEnv(t, "idle", true)

		rec := engineSwitchRequest(t, srv, http.MethodPost, "/api/super/router/restart", `{"handover":true}`)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("restart(handover=true) status = %d, want 202: %s", rec.Code, rec.Body.String())
		}
		body := decodeEngineBody(t, rec)
		if body["mode"] != "restart" || body["handover_skipped"] != true {
			t.Fatalf("restart(handover=true) cold fallback body = %#v", body)
		}
		waitRouterLaunchDone(t, sp)
		mu.Lock()
		closedAfterRestart := len(*closedWS)
		mu.Unlock()
		if closedAfterRestart == 0 {
			t.Fatal("restart cold fallback must close old workspace")
		}

		// Now verify RestorePrimaryRouter also cold-falls back cleanly.
		sp.mu.Lock()
		sp.st.Settings.RouterKind = "claude"
		sp.st.Settings.RouterModel = "claude-opus-4-6"
		sp.setRouterFallbackLocked(&routerFallbackState{
			Active:   true,
			FromKind: "claude",
			ToKind:   "antigravity",
			ToModel:  "gemini-4-neon-high",
		})
		sp.mu.Unlock()
		kind, model, mode, err := sp.RestorePrimaryRouter(t.Context())
		if err != nil {
			t.Fatalf("RestorePrimaryRouter: %v", err)
		}
		if kind != "claude" || model != "claude-opus-4-6" || mode != "restart" {
			t.Fatalf("RestorePrimaryRouter = (%q, %q, %q), want (claude, claude-opus-4-6, restart)", kind, model, mode)
		}
		waitRouterLaunchDone(t, sp)
		waitRouterFilesSettled(t, sp.dir)
	})
}

func TestDeliveryTimeoutExponentialBackoffCircuitBreakerAndRecovery(t *testing.T) {
	ctx := t.Context()

	t.Run("consecutive i/o timeouts back off exponentially, open circuit, and recover via read-only probe", func(t *testing.T) {
		_, sp, mock, _ := newRouterAckTestEnv(t, "agy", "idle", ">\n? for shortcuts", false)
		sp.st.Settings.AskPermissions = true
		now := time.Date(2027, 1, 1, 3, 3, 30, 0, time.UTC)
		sp.nowFn = func() time.Time { return now }
		sp.deliveryPromptTimeout = 40 * time.Millisecond
		sp.deliveryTimeoutBackoffs = []time.Duration{5 * time.Second, 15 * time.Second, 60 * time.Second}
		sp.deliveryCircuitThreshold = 3
		sp.deliveryCircuitProbeInterval = 30 * time.Second

		var hang atomic.Bool
		hang.Store(true)
		mock.onPrompt = func(_ int, _, _ string) {
			if hang.Load() {
				time.Sleep(120 * time.Millisecond) // exceeds 40ms deliveryPromptTimeout -> deadline/i/o timeout
			}
		}

		// Timeout #1 at t=0 -> 5s backoff.
		sp.Ingest("worker", mainThread, "wk1", "event 1", "", routerName, "")
		sp.tickRouter(ctx)
		if mock.promptCount() != 1 {
			t.Fatalf("after 1st timeout prompts = %d, want 1", mock.promptCount())
		}

		// At t+1.5s: recoverRouterDelivery reconciles the interrupted delivery, then new event arrives.
		// Backoff (5s) MUST prevent immediate re-sending on t+1.5s and t+3s!
		now = now.Add(1500 * time.Millisecond)
		t2 := sp.Ingest("worker", mainThread, "wk2", "event 2 during backoff", "", routerName, "")
		sp.tickRouter(ctx)
		now = now.Add(1500 * time.Millisecond)
		sp.tickRouter(ctx)
		if mock.promptCount() != 1 {
			t.Fatalf("backoff must suppress 1.5s retries, got prompts=%d", mock.promptCount())
		}
		if t2.Status != "queued" {
			t.Fatalf("trigger arriving during backoff must remain queued, got %q", t2.Status)
		}

		// Timeout #2 at t+5.5s -> 15s backoff (nextRetryAt = t+20.5s).
		now = now.Add(2500 * time.Millisecond)
		sp.tickRouter(ctx)
		if mock.promptCount() != 2 {
			t.Fatalf("after 2nd timeout prompts = %d, want 2", mock.promptCount())
		}

		// Reconcile at t+7s, add event 3; ticks at t+7s, t+12s, t+18s must all stay suppressed!
		now = now.Add(1500 * time.Millisecond)
		t3 := sp.Ingest("worker", mainThread, "wk3", "event 3 during 15s backoff", "", routerName, "")
		for i := 0; i < 4; i++ {
			sp.tickRouter(ctx)
			now = now.Add(3 * time.Second)
		}
		if mock.promptCount() != 2 || t3.Status != "queued" {
			t.Fatalf("15s backoff must hold retries: prompts=%d t3=%q", mock.promptCount(), t3.Status)
		}

		// Timeout #3 at t+22s -> opens circuit breaker + emits deduplicated error alert in chat:main!
		now = now.Add(3 * time.Second)
		sp.tickRouter(ctx)
		if mock.promptCount() != 3 {
			t.Fatalf("after 3rd timeout prompts = %d, want 3", mock.promptCount())
		}
		sp.mu.Lock()
		circuitOpen := sp.isPaneDeliveryCircuitOpenLocked(mock.pane.paneID)
		unresponsive := sp.routerDeliveryUnresponsiveLocked()
		faultOrRetry := sp.routerInFaultOrRetryLocked()
		alertCount := 0
		for _, e := range sp.st.Entries {
			if e.Role == "event" && e.Tone == "error" && strings.Contains(e.Text, "连续投递超时") {
				alertCount++
			}
		}
		sp.mu.Unlock()
		if !circuitOpen || !unresponsive || !faultOrRetry {
			t.Fatalf("expected circuit open after 3 timeouts: open=%v unresponsive=%v fault=%v", circuitOpen, unresponsive, faultOrRetry)
		}
		if alertCount != 1 {
			t.Fatalf("expected 1 circuit-open error notice in chat:main, got %d", alertCount)
		}

		// New event arrives while circuit is open: 10 ticks over 20s must send ZERO prompts!
		now = now.Add(1500 * time.Millisecond)
		sp.tickRouter(ctx) // clears interruptedDelivery from timeout #3
		t4 := sp.Ingest("chat", mainThread, "you", "event while circuit open", "", routerName, "")
		for i := 0; i < 10; i++ {
			now = now.Add(2 * time.Second)
			sp.tickRouter(ctx)
		}
		if mock.promptCount() != 3 || t4.Status != "queued" {
			t.Fatalf("open circuit must suppress all prompt retries: prompts=%d t4=%q", mock.promptCount(), t4.Status)
		}

		// Clean-idle circuit allows a bounded timed half-open probe once the
		// probe interval elapses (even if the clean idle screen did not mutate).
		// While the pane is still hung, the probe times out, re-opens the
		// circuit with doubled probe backoff (60s), and does NOT spam alerts.
		now = now.Add(35 * time.Second)
		sp.tickRouter(ctx)
		if mock.promptCount() != 4 {
			t.Fatalf("clean idle screen must allow timed half-open probe after probeInterval, got prompts=%d", mock.promptCount())
		}
		now = now.Add(1500 * time.Millisecond)
		sp.tickRouter(ctx) // clears interruptedDelivery from failed half-open probe
		// Inside the doubled 60s backoff (at +35s), zero prompts must be sent.
		now = now.Add(35 * time.Second)
		sp.tickRouter(ctx)
		if mock.promptCount() != 4 {
			t.Fatalf("failed half-open probe must double probe backoff to 60s, got prompts=%d", mock.promptCount())
		}

		// Terminal recovers WITHOUT changing the clean idle screen text at all:
		// once the 60s probe backoff elapses, a fresh queued trigger half-opens
		// the circuit on the unchanged clean idle screen and delivers cleanly.
		hang.Store(false)
		t5 := sp.Ingest("chat", mainThread, "you", "fresh message after recovery", "", routerName, "")
		now = now.Add(30 * time.Second)
		sp.tickRouter(ctx)
		if mock.promptCount() != 5 || t5.Status != "delivered" {
			t.Fatalf("clean unchanged idle screen must recover on timed half-open probe: prompts=%d t5=%q", mock.promptCount(), t5.Status)
		}
		sp.mu.Lock()
		stillOpen := sp.isPaneDeliveryCircuitOpenLocked(mock.pane.paneID)
		alertCountAfter := 0
		for _, e := range sp.st.Entries {
			if e.Role == "event" && e.Tone == "error" && strings.Contains(e.Text, "连续投递超时") {
				alertCountAfter++
			}
		}
		sp.mu.Unlock()
		if stillOpen {
			t.Fatal("successful half-open delivery must close circuit breaker")
		}
		if alertCountAfter != 1 {
			t.Fatalf("expected deduplicated single circuit-open alert, got %d", alertCountAfter)
		}
	})

	t.Run("timeout leaving stuck multiline paste in composer trips circuit immediately and prevents concatenation", func(t *testing.T) {
		_, sp, mock, _ := newRouterAckTestEnv(t, "agy", "idle", ">\n? for shortcuts", false)
		sp.st.Settings.AskPermissions = true
		now := time.Date(2027, 1, 1, 3, 3, 22, 0, time.UTC)
		sp.nowFn = func() time.Time { return now }
		sp.deliveryPromptTimeout = 40 * time.Millisecond
		sp.deliveryCircuitThreshold = 3

		mock.onPrompt = func(_ int, _, _ string) {
			// Simulate paste landing in composer unsubmitted and hanging agy.
			mock.setStatusScreen("idle", "Antigravity CLI 1.6.7\n────\n> + 283 more lines ... + 71 more lines\n────\n? for shortcuts")
			time.Sleep(120 * time.Millisecond)
		}

		sp.Ingest("worker", mainThread, "wk1", "initial batch", "", routerName, "")
		sp.tickRouter(ctx)
		if mock.promptCount() != 1 {
			t.Fatalf("expected 1 timed-out prompt, got %d", mock.promptCount())
		}

		sp.mu.Lock()
		openImmediately := sp.isPaneDeliveryCircuitOpenLocked(mock.pane.paneID)
		sp.mu.Unlock()
		if !openImmediately {
			t.Fatal("timeout leaving '> + 283 more lines' stuck in composer must open circuit immediately on 1st timeout")
		}

		// Subsequent events arriving every 1.5s MUST NEVER concatenate into the stuck composer!
		now = now.Add(1500 * time.Millisecond)
		sp.tickRouter(ctx) // recoverRouterDelivery
		tNext := sp.Ingest("worker", mainThread, "wk2", "do not splice into stuck cursor", "", routerName, "")
		for i := 0; i < 6; i++ {
			now = now.Add(1500 * time.Millisecond)
			sp.tickRouter(ctx)
		}
		// Even after probeInterval elapses (+35s), stuck paste MUST stay closed with zero prompts.
		now = now.Add(35 * time.Second)
		sp.tickRouter(ctx)
		if mock.promptCount() != 1 || tNext.Status != "queued" {
			t.Fatalf("must never concatenate new prompts into stuck composer: prompts=%d status=%q", mock.promptCount(), tNext.Status)
		}

		// Once the stuck paste clears and screen changes to clean idle (even with a
		// background shell footer), the circuit half-opens and delivers cleanly.
		mock.onPrompt = nil
		mock.setStatusScreen("idle", "● Cleared.\n────\n>\n────\n1 shell · ? for shortcuts")
		now = now.Add(35 * time.Second)
		sp.tickRouter(ctx)
		if mock.promptCount() != 2 || tNext.Status != "delivered" {
			t.Fatalf("cleared stuck paste with bg footer must half-open and deliver: prompts=%d status=%q", mock.promptCount(), tNext.Status)
		}
	})

	t.Run("repeated synchronous agent_not_ready backs off and clears immediately on state change", func(t *testing.T) {
		_, sp, mock, _ := newRouterAckTestEnv(t, "agy", "idle", ">\n? for shortcuts", false)
		sp.st.Settings.AskPermissions = true
		now := time.Date(2027, 1, 1, 3, 5, 0, 0, time.UTC)
		sp.nowFn = func() time.Time { return now }
		sp.deliveryRejectBackoffs = []time.Duration{5 * time.Second, 10 * time.Second}
		mock.promptErr = &HerdrError{Code: "agent_not_ready", Message: "not ready"}

		trig := sp.Ingest("worker", mainThread, "wk1", "hello", "", routerName, "")

		// Attempt 1 & 2 run immediately (allowing single transient reject); 2nd reject arms 5s backoff.
		sp.tickRouter(ctx)
		now = now.Add(1500 * time.Millisecond)
		sp.tickRouter(ctx)
		if mock.promptCount() != 2 {
			t.Fatalf("expected 2 attempts before reject backoff engages, got %d", mock.promptCount())
		}

		// Next two 1.5s ticks stay suppressed by the 5s reject backoff (0 extra RPCs!).
		now = now.Add(1500 * time.Millisecond)
		sp.tickRouter(ctx)
		now = now.Add(1500 * time.Millisecond)
		sp.tickRouter(ctx)
		if mock.promptCount() != 2 {
			t.Fatalf("reject backoff must suppress 1.5s storm, got prompts=%d", mock.promptCount())
		}

		// Pane transitions status ("done") and clears error -> backoff resets IMMEDIATELY without waiting remaining time!
		mock.mu.Lock()
		mock.pane.status = "done"
		mock.promptErr = nil
		mock.mu.Unlock()
		now = now.Add(500 * time.Millisecond)
		sp.tickRouter(ctx)
		if mock.promptCount() != 3 || trig.Status != "delivered" {
			t.Fatalf("state transition must clear reject backoff immediately: prompts=%d status=%q", mock.promptCount(), trig.Status)
		}
	})

	t.Run("concurrent tickRouter, engine switch, and superState are race-free under timeout storm", func(t *testing.T) {
		srv, sp, mock, _ := newRouterAckTestEnv(t, "agy", "idle", ">\n? for shortcuts", false)
		srv.token = "handover-test-tok"
		srv.engineLookup = engineTestLookup("agy", "claude")
		sp.st.Settings.RouterKind = "antigravity"
		sp.st.Settings.AskPermissions = true
		sp.deliveryPromptTimeout = 30 * time.Millisecond
		sp.handoverPromptTimeout = 30 * time.Millisecond
		sp.deliveryCircuitThreshold = 2

		mock.onPrompt = func(_ int, _, _ string) {
			time.Sleep(80 * time.Millisecond)
		}
		sp.Ingest("worker", mainThread, "wk-race", "concurrent event", "", routerName, "")

		var wg sync.WaitGroup
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				sp.tickRouter(ctx)
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = srv.superState(ctx)
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			time.Sleep(15 * time.Millisecond)
			rec := engineSwitchRequest(t, srv, http.MethodPost, "/api/super/router/engine",
				`{"kind":"claude","model":"claude-sonnet-4-5","confirm":true}`)
			if rec.Code != http.StatusAccepted {
				t.Errorf("concurrent engine switch status = %d body=%s, want 202", rec.Code, rec.Body.String())
			}
		}()
		wg.Wait()
		// If the concurrent switch landed while a delivery RPC was mid-flight,
		// it was cleanly queued; one follow-up tick drains it via cold fallback.
		sp.tickRouter(ctx)
		waitRouterLaunchDone(t, sp)
		sp.mu.Lock()
		finalKind := sp.st.Settings.RouterKind
		sp.mu.Unlock()
		if finalKind != "claude" {
			t.Fatalf("concurrent switch did not land on claude, got %q", finalKind)
		}
		waitRouterFilesSettled(t, sp.dir)
	})
}

func TestSwallowedEnterSelfHealAndStuckPasteCircuitRequeueP01(t *testing.T) {
	ctx := t.Context()

	t.Run("swallowed Enter on claude, codex, and agy still reaches supplemental Enter and confirms via transcript", func(t *testing.T) {
		engines := []struct {
			kind   string
			screen string
		}{
			{"claude", "────\n❯ [Pasted text +120 lines]\n────\n? for shortcuts"},
			{"codex", "────\n› [Pasted content +80 lines]\n────\n? for shortcuts"},
			{"agy", "Antigravity CLI 1.6.7\n────\n> + 283 more lines\n────\n? for shortcuts"},
		}
		for _, tc := range engines {
			t.Run(tc.kind, func(t *testing.T) {
				_, sp, mock, _ := newRouterAckTestEnv(t, tc.kind, "idle", tc.screen, false)
				sp.st.Settings.AskPermissions = true
				now := time.Date(2027, 1, 1, 4, 0, 0, 0, time.UTC)
				sp.nowFn = func() time.Time { return now }
				sp.routerAckDelay = 5 * time.Second

				trig := sp.Ingest("chat", mainThread, "you", "multiline prompt", "", routerName, "")
				trig.Status = "delivered"
				sp.mu.Lock()
				sp.routerAskedAt = now
				sp.routerTurnTriggers = []string{trig.ID}
				sp.routerPendingAck = []pendingRouterDelivery{{
					Seq:         1,
					DeliveredAt: now.Add(-6 * time.Second),
					PaneID:      mock.pane.paneID,
					Kind:        tc.kind,
					Prompt:      "multiline prompt\nline 2\nline 3",
					TriggerIDs:  []string{trig.ID},
				}}
				sp.mu.Unlock()

				live, _ := sp.liveAgents(ctx)
				if acted := sp.verifyRouterPendingAck(ctx, live, false, now); !acted {
					t.Fatalf("%s: verifyRouterPendingAck must not be blocked by unsent paste banner", tc.kind)
				}
				if mock.enterCount() != 1 {
					t.Fatalf("%s: expected 1 supplemental Enter, got %d", tc.kind, mock.enterCount())
				}
				sp.mu.Lock()
				if len(sp.routerPendingAck) != 1 || !sp.routerPendingAck[0].EnterSent {
					sp.mu.Unlock()
					t.Fatalf("%s: expected EnterSent=true on pending ACK, got %+v", tc.kind, sp.routerPendingAck)
				}
				if sp.isPaneDeliveryCircuitOpenLocked(mock.pane.paneID) {
					sp.mu.Unlock()
					t.Fatalf("%s: supplemental Enter must not prematurely open circuit", tc.kind)
				}
				sp.mu.Unlock()

				// Terminal accepts the Enter and flips to working -> ACK clears cleanly.
				mock.setStatusScreen("working", "⠋ Working...")
				live2, _ := sp.liveAgents(ctx)
				sp.verifyRouterPendingAck(ctx, live2, false, now.Add(time.Second))
				sp.mu.Lock()
				rem := len(sp.routerPendingAck)
				sp.mu.Unlock()
				if rem != 0 {
					t.Fatalf("%s: expected routerPendingAck cleared after working confirmation, got %d", tc.kind, rem)
				}
			})
		}
	})

	t.Run("stuck paste after Enter opens circuit, clears routerPendingAck, requeues chat trigger losslessly, and unblocks queued switch", func(t *testing.T) {
		srv, sp, mock, _ := newRouterAckTestEnv(t, "agy", "idle", "Antigravity CLI 1.6.7\n────\n> + 283 more lines\n────\n? for shortcuts", false)
		srv.engineLookup = engineTestLookup("agy", "claude")
		sp.st.Settings.RouterKind = "antigravity"
		sp.st.Settings.AskPermissions = true
		now := time.Date(2027, 1, 1, 4, 1, 0, 0, time.UTC)
		sp.nowFn = func() time.Time { return now }
		sp.routerAckDelay = 5 * time.Second

		chatTrig := sp.Ingest("chat", mainThread, "you", "important human message", "", routerName, "")
		chatTrig.Status = "delivered"
		sp.mu.Lock()
		sp.routerAskedAt = now.Add(-12 * time.Second)
		sp.routerTurnTriggers = []string{chatTrig.ID}
		sp.routerPendingAck = []pendingRouterDelivery{{
			Seq:         1,
			DeliveredAt: now.Add(-6 * time.Second),
			PaneID:      mock.pane.paneID,
			Kind:        "agy",
			Prompt:      "important human message\nmore lines",
			TriggerIDs:  []string{chatTrig.ID},
			EnterSent:   true,
		}}
		sp.pendingEngineSwitch = &pendingEngineSwitch{Kind: "claude", Model: "claude-sonnet-4-5", Label: "Claude"}
		sp.mu.Unlock()

		live, _ := sp.liveAgents(ctx)
		if acted := sp.verifyRouterPendingAck(ctx, live, false, now); !acted {
			t.Fatal("verifyRouterPendingAck must trip circuit and requeue stuck paste after EnterSent")
		}

		sp.mu.Lock()
		ackLen := len(sp.routerPendingAck)
		circuitOpen := sp.isPaneDeliveryCircuitOpenLocked(mock.pane.paneID)
		askedZero := sp.routerAskedAt.IsZero()
		turnTrigs := len(sp.routerTurnTriggers)
		trigStatus := chatTrig.Status
		alerts := 0
		for _, e := range sp.st.Entries {
			if e.Role == "event" && e.Tone == "error" && strings.Contains(e.Text, "连续投递超时") {
				alerts++
			}
		}
		sp.mu.Unlock()

		if ackLen != 0 {
			t.Fatalf("stuck-paste circuit-open must remove due from routerPendingAck, got len=%d", ackLen)
		}
		if !circuitOpen {
			t.Fatal("expected delivery circuit open after stuck paste persisted post-Enter")
		}
		if trigStatus != "queued" {
			t.Fatalf("non-worker-error chat trigger must be requeued losslessly, got status=%q", trigStatus)
		}
		if !askedZero || turnTrigs != 0 {
			t.Fatalf("active turn state must clear when sole pending ACK requeues: askedZero=%v turnTrigs=%d", askedZero, turnTrigs)
		}
		if alerts != 1 {
			t.Fatalf("expected 1 circuit-open alert in chat:main, got %d", alerts)
		}
		if mock.promptCount() != 0 {
			t.Fatalf("must not re-paste into stuck composer, got %d prompts", mock.promptCount())
		}

		// Queued engine switch MUST drain immediately via cold switch (not deadlocked by routerPendingAck).
		sp.checkHandoverAt(ctx, live, false, now.Add(time.Second))
		waitRouterLaunchDone(t, sp)
		sp.mu.Lock()
		finalKind := sp.st.Settings.RouterKind
		pendingLeft := sp.pendingEngineSwitch
		sp.mu.Unlock()
		if finalKind != "claude" || pendingLeft != nil {
			t.Fatalf("queued switch must drain after stuck-paste requeue: kind=%q pending=%+v", finalKind, pendingLeft)
		}
		waitRouterFilesSettled(t, sp.dir)
	})
}

func TestDeliveryCircuitCleanIdleBgRecoveryAndWorkerAlertP02(t *testing.T) {
	ctx := t.Context()

	t.Run("clean idle pane with background shell/subagent footer recovers on timed half-open probe", func(t *testing.T) {
		_, sp, mock, _ := newRouterAckTestEnv(t, "claude", "idle", "❯\n1 shell · ↓ to manage\n? for shortcuts", false)
		sp.st.Settings.AskPermissions = true
		now := time.Date(2027, 1, 1, 4, 5, 0, 0, time.UTC)
		sp.nowFn = func() time.Time { return now }
		sp.deliveryCircuitProbeInterval = 30 * time.Second

		// Seed an open clean-idle circuit (3 transient timeouts, no stuck paste).
		sp.mu.Lock()
		sp.paneDeliveryBackoff = map[string]*panePromptBackoff{
			mock.pane.paneID: {
				paneID:              mock.pane.paneID,
				consecutiveTimeouts: 3,
				circuitOpen:         true,
				circuitStuckPaste:   false,
				circuitOpenedAt:     now.Add(-40 * time.Second),
				circuitScreenHash:   progressHash("❯\n1 shell · ↓ to manage\n? for shortcuts"),
				nextRetryAt:         now.Add(-5 * time.Second),
			},
		}
		sp.mu.Unlock()

		trig := sp.Ingest("chat", mainThread, "you", "message while bg shell alive", "", routerName, "")
		sp.tickRouter(ctx)
		if mock.promptCount() != 1 || trig.Status != "delivered" {
			t.Fatalf("clean idle screen with bg task must half-open and deliver: prompts=%d status=%q", mock.promptCount(), trig.Status)
		}
		sp.mu.Lock()
		stillOpen := sp.isPaneDeliveryCircuitOpenLocked(mock.pane.paneID)
		sp.mu.Unlock()
		if stillOpen {
			t.Fatal("successful half-open delivery with bg task must close circuit")
		}
	})

	t.Run("worker circuit-open updates worker LastError and triggers router without polluting main chat", func(t *testing.T) {
		_, sp := newHandoverTestSuper(t)
		db, err := openDB(filepath.Join(sp.dir, "herd.db"))
		if err != nil {
			t.Fatalf("openDB: %v", err)
		}
		defer db.Close()
		sp.db = db
		now := time.Date(2027, 1, 1, 4, 10, 0, 0, time.UTC)
		sp.nowFn = func() time.Time { return now }
		sp.deliveryCircuitThreshold = 3
		w := &Worker{
			ID:        "w_stuck_1",
			Name:      "wk-stuck",
			Kind:      "agy",
			Thread:    "chat:main",
			PaneID:    "w9:p1",
			Status:    workerStatusIdle,
			CreatedAt: now.Add(-5 * time.Minute),
		}
		sp.st.Workers["wk-stuck"] = w

		// 1) Live worker circuit-open: 0 main-chat error cards, 1 deduplicated router trigger,
		//    worker transitions to error with LastError populated for the worker drawer.
		sp.mu.Lock()
		st := &panePromptBackoff{paneID: "w9:p1", consecutiveTimeouts: 3}
		sp.paneDeliveryBackoff = map[string]*panePromptBackoff{"w9:p1": st}
		sp.openPaneDeliveryCircuitLocked("wk-stuck", "w9:p1", st, ">\n? for shortcuts", false, "i/o timeout", now)
		// Second open within dedup window must NOT spam duplicate triggers.
		sp.openPaneDeliveryCircuitLocked("wk-stuck", "w9:p1", st, ">\n? for shortcuts", false, "i/o timeout", now.Add(time.Minute))

		workerErrEvents := 0
		for _, e := range sp.st.Entries {
			if e.Role == "event" && e.Ref == "wk-stuck" && e.Tone == "error" {
				workerErrEvents++
			}
		}
		workerErrTrigs := 0
		for _, tr := range sp.st.Triggers {
			if tr.Source == "worker" && tr.From == "wk-stuck" && tr.Meta[triggerMetaKind] == workerTriggerError &&
				strings.Contains(tr.Text, "timed out on prompt delivery") {
				workerErrTrigs++
			}
		}
		gotStatus, gotLastErr := w.Status, w.LastError
		sp.mu.Unlock()

		if workerErrEvents != 0 {
			t.Fatalf("worker circuit-open must NOT write tone=error entry into main chat, got %d", workerErrEvents)
		}
		if workerErrTrigs != 1 {
			t.Fatalf("expected 1 deduplicated worker error trigger for router, got %d", workerErrTrigs)
		}
		if gotStatus != workerStatusError {
			t.Fatalf("worker status = %q, want %q", gotStatus, workerStatusError)
		}
		if !strings.Contains(gotLastErr, "投递超时") || !strings.Contains(gotLastErr, "i/o timeout") {
			t.Fatalf("worker LastError = %q, want delivery timeout reason + detail", gotLastErr)
		}

		// 2) LastError persists across stop transition and SQLite flush/reload.
		sp.mu.Lock()
		stop := sp.beginWorkerStopLocked(w, now.Add(2*time.Minute))
		if stop == nil {
			sp.mu.Unlock()
			t.Fatal("beginWorkerStopLocked returned nil")
		}
		if !sp.completeWorkerStopLocked(stop, w.Session, nil, now.Add(2*time.Minute+time.Second)) {
			sp.mu.Unlock()
			t.Fatal("completeWorkerStopLocked returned false")
		}
		delete(sp.workerStops, w.Name)
		sp.changedLocked()
		sp.mu.Unlock()
		sp.flush()

		reloaded, err := loadState(sp.db, sp.dir)
		if err != nil {
			t.Fatalf("loadState after stop: %v", err)
		}
		rw := reloaded.Workers["wk-stuck"]
		if rw == nil || !rw.Stopped || !rw.Ended {
			t.Fatalf("reloaded stopped worker = %+v", rw)
		}
		if rw.LastError != gotLastErr {
			t.Fatalf("reloaded stopped worker LastError = %q, want %q", rw.LastError, gotLastErr)
		}

		// 3) Stopped/ended worker circuit-open emits neither main-chat entry nor router trigger.
		sp.mu.Lock()
		stStopped := &panePromptBackoff{paneID: "w9:p1", consecutiveTimeouts: 3}
		sp.openPaneDeliveryCircuitLocked("wk-stuck", "w9:p1", stStopped, ">\n? for shortcuts", false, "late timeout", now.Add(30*time.Minute))
		afterTrigs := 0
		for _, tr := range sp.st.Triggers {
			if tr.Source == "worker" && tr.From == "wk-stuck" {
				afterTrigs++
			}
		}
		sp.mu.Unlock()
		if afterTrigs != 1 {
			t.Fatalf("stopped worker must not emit new error trigger, got total=%d", afterTrigs)
		}

		// 4) Router circuit-open STILL writes a deduplicated tone=error entry into main chat.
		sp.mu.Lock()
		rSt := &panePromptBackoff{paneID: "w0:p0", consecutiveTimeouts: 3}
		sp.openPaneDeliveryCircuitLocked(routerName, "w0:p0", rSt, ">\n? for shortcuts", false, "i/o timeout", now)
		sp.openPaneDeliveryCircuitLocked(routerName, "w0:p0", rSt, ">\n? for shortcuts", false, "i/o timeout", now.Add(time.Minute))
		routerErrEvents := 0
		for _, e := range sp.st.Entries {
			if e.Role == "event" && e.Ref == routerName && e.Tone == "error" && strings.Contains(e.Text, "连续投递超时") {
				routerErrEvents++
			}
		}
		sp.mu.Unlock()
		if routerErrEvents != 1 {
			t.Fatalf("router circuit-open must keep 1 deduplicated main-chat error entry, got %d", routerErrEvents)
		}
	})
}

func TestColdSwitchAndRestoreUnresponsiveBypassAndTransactionalP11(t *testing.T) {
	ctx := t.Context()

	t.Run("circuit-broken router with working+interrupted+pendingAck bypasses 409 on restart, restore, direct switch, and queued switch", func(t *testing.T) {
		seedWedgedRouter := func(sp *Super, paneID string, now time.Time) {
			sp.mu.Lock()
			sp.routerWorkingPane = paneID
			sp.routerTurnPane = paneID
			sp.routerAskedAt = now.Add(-20 * time.Second)
			sp.routerInterruptedDelivery = &routerDeliveryAttempt{At: now.Add(-10 * time.Second), PaneID: paneID}
			sp.routerPendingAck = []pendingRouterDelivery{{Seq: 1, DeliveredAt: now.Add(-10 * time.Second), PaneID: paneID, Prompt: "hi"}}
			sp.paneDeliveryBackoff = map[string]*panePromptBackoff{
				paneID: {
					paneID:              paneID,
					consecutiveTimeouts: 3,
					circuitOpen:         true,
					circuitOpenedAt:     now.Add(-10 * time.Second),
				},
			}
			sp.mu.Unlock()
		}

		// 1) superRestartRouter(handover=true) bypasses 409 ErrHandoverRouterBusy.
		srv1, sp1, mock1, _ := newRouterAckTestEnv(t, "agy", "working", "⠋ Working...", false)
		srv1.token = "handover-test-tok"
		now := time.Date(2027, 1, 1, 4, 15, 0, 0, time.UTC)
		sp1.nowFn = func() time.Time { return now }
		seedWedgedRouter(sp1, mock1.pane.paneID, now)
		rec := engineSwitchRequest(t, srv1, http.MethodPost, "/api/super/router/restart", `{"handover":true}`)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("superRestartRouter(handover=true) on wedged working pane = %d %s, want 202", rec.Code, rec.Body.String())
		}
		if body := decodeEngineBody(t, rec); body["mode"] != "restart" || body["handover_skipped"] != true {
			t.Fatalf("unexpected restart body: %#v", body)
		}
		waitRouterLaunchDone(t, sp1)
		waitRouterFilesSettled(t, sp1.dir)

		// 2) RestorePrimaryRouter bypasses 409 ErrHandoverRouterBusy and clears fallback.
		srv2, sp2, mock2, _ := newRouterAckTestEnv(t, "agy", "working", "⠋ Working...", false)
		srv2.engineLookup = engineTestLookup("agy", "claude")
		sp2.nowFn = func() time.Time { return now }
		sp2.st.Settings.RouterKind = "claude"
		sp2.st.Settings.RouterModel = "claude-opus-4-6"
		sp2.mu.Lock()
		sp2.setRouterFallbackLocked(&routerFallbackState{Active: true, FromKind: "claude", ToKind: "antigravity", ToModel: "gemini-4-neon-high"})
		sp2.mu.Unlock()
		seedWedgedRouter(sp2, mock2.pane.paneID, now)
		kind, model, mode, err := sp2.RestorePrimaryRouter(ctx)
		if err != nil || kind != "claude" || model != "claude-opus-4-6" || mode != "restart" {
			t.Fatalf("RestorePrimaryRouter on wedged working pane = (%q,%q,%q,%v), want (claude,claude-opus-4-6,restart,nil)", kind, model, mode, err)
		}
		waitRouterLaunchDone(t, sp2)
		waitRouterFilesSettled(t, sp2.dir)

		// 3) superSwitchRouterEngine (force=false) bypasses queue and cold-switches immediately.
		srv3, sp3, mock3, _ := newRouterAckTestEnv(t, "agy", "working", "⠋ Working...", false)
		srv3.token = "handover-test-tok"
		srv3.engineLookup = engineTestLookup("agy", "claude")
		sp3.nowFn = func() time.Time { return now }
		sp3.st.Settings.RouterKind = "antigravity"
		seedWedgedRouter(sp3, mock3.pane.paneID, now)
		rec3 := engineSwitchRequest(t, srv3, http.MethodPost, "/api/super/router/engine", `{"kind":"claude","model":"claude-sonnet-4-5","confirm":true}`)
		if rec3.Code != http.StatusAccepted {
			t.Fatalf("switch on wedged working pane = %d %s, want 202", rec3.Code, rec3.Body.String())
		}
		if body := decodeEngineBody(t, rec3); body["mode"] != "restart" || body["handover_skipped"] != true || body["switched"] != true {
			t.Fatalf("switch on wedged working pane must cold-switch immediately, got %#v", body)
		}
		waitRouterLaunchDone(t, sp3)
		waitRouterFilesSettled(t, sp3.dir)

		// 4) maybeExecutePendingEngineSwitch bypasses stale routerPendingAck / routerInterruptedDelivery when unresponsive.
		srv4, sp4, mock4, _ := newRouterAckTestEnv(t, "agy", "working", "⠋ Working...", false)
		srv4.engineLookup = engineTestLookup("agy", "claude")
		sp4.nowFn = func() time.Time { return now }
		sp4.st.Settings.RouterKind = "antigravity"
		seedWedgedRouter(sp4, mock4.pane.paneID, now)
		sp4.mu.Lock()
		sp4.pendingEngineSwitch = &pendingEngineSwitch{Kind: "claude", Model: "claude-sonnet-4-5", Label: "Claude"}
		sp4.mu.Unlock()
		live4, _ := sp4.liveAgents(ctx)
		if !sp4.maybeExecutePendingEngineSwitch(ctx, live4, now) {
			t.Fatal("maybeExecutePendingEngineSwitch must drain when pane is unresponsive despite pendingAck/interruptedDelivery")
		}
		waitRouterLaunchDone(t, sp4)
		sp4.mu.Lock()
		gotKind4 := sp4.st.Settings.RouterKind
		sp4.mu.Unlock()
		if gotKind4 != "claude" {
			t.Fatalf("queued switch on wedged pane landed on %q, want claude", gotKind4)
		}
		waitRouterFilesSettled(t, sp4.dir)
	})

	t.Run("RestorePrimaryRouter preserves routerFallback when healthy RequestHandover races with ErrHandoverRouterBusy", func(t *testing.T) {
		srv, sp, mock, _ := newRouterAckTestEnv(t, "agy", "idle", ">\n? for shortcuts", false)
		srv.engineLookup = engineTestLookup("agy", "claude")
		sp.st.Settings.AskPermissions = true
		sp.st.Settings.RouterKind = "claude"
		sp.st.Settings.RouterModel = "claude-opus-4-6"
		sp.mu.Lock()
		sp.setRouterFallbackLocked(&routerFallbackState{Active: true, FromKind: "claude", ToKind: "antigravity", ToModel: "gemini-4-neon-high"})
		sp.mu.Unlock()

		// Simulate a concurrent turn starting right as RequestHandover attempts agent.prompt.
		mock.promptErr = &HerdrError{Code: "agent_blocked", Message: "agent is busy"}
		_, _, _, err := sp.RestorePrimaryRouter(ctx)
		if !errors.Is(err, ErrHandoverRouterBusy) {
			t.Fatalf("expected ErrHandoverRouterBusy, got %v", err)
		}
		sp.mu.Lock()
		fb := sp.routerFallbackLocked()
		sp.mu.Unlock()
		if fb == nil || !fb.Active || fb.ToKind != "antigravity" {
			t.Fatalf("RestorePrimaryRouter must keep routerFallback intact on ErrHandoverRouterBusy, got %+v", fb)
		}
	})

	t.Run("sendHandoverPrompt classifies stuck paste, bare shell, booting TUI, auth wall, and reject backoff as unresponsive instead of looping busy", func(t *testing.T) {
		cases := []struct {
			name       string
			screen     string
			ready      bool
			seedReject bool
			armStartup bool
		}{
			{"stuck paste in composer", "Antigravity CLI 1.6.7\n────\n> + 283 more lines\n────\n? for shortcuts", true, false, false},
			{"bare shell prompt", "user@dev:~/router$ ", true, false, false},
			{"booting TUI", "Antigravity CLI 1.6.7\nLoading conversations...", true, false, false},
			{"agy startup gate active", "Antigravity CLI 1.6.7\nLoading...", true, false, true},
			{"CLI auth wall", "Welcome to the Antigravity CLI. You are currently not signed in.\n> 1. Google OAuth", true, false, false},
			{"repeated idle reject backoff", ">\n? for shortcuts", true, true, false},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				srv, sp, mock, _ := newRouterAckTestEnv(t, "agy", "idle", tc.screen, false)
				srv.engineLookup = engineTestLookup("agy", "claude")
				sp.st.Settings.RouterKind = "antigravity"
				sp.st.Settings.AskPermissions = true
				now := time.Date(2027, 1, 1, 4, 20, 0, 0, time.UTC)
				sp.nowFn = func() time.Time { return now }
				if tc.armStartup {
					sp.mu.Lock()
					sp.armPaneStartupGateLocked(mock.pane.paneID, "agy", now)
					sp.mu.Unlock()
				}
				if tc.seedReject {
					sp.mu.Lock()
					sp.paneDeliveryBackoff = map[string]*panePromptBackoff{
						mock.pane.paneID: {
							paneID:             mock.pane.paneID,
							consecutiveRejects: 2,
							rejectStatus:       "idle",
							rejectReady:        tc.ready,
							nextRetryAt:        now.Add(10 * time.Second),
						},
					}
					sp.mu.Unlock()
				}

				// 1) RequestHandover returns ErrHandoverPromptFailed + ErrHandoverPaneUnresponsive (NOT ErrHandoverRouterBusy).
				_, err := sp.RequestHandover(ctx)
				if !errors.Is(err, ErrHandoverPromptFailed) || !errors.Is(err, ErrHandoverPaneUnresponsive) {
					t.Fatalf("%s: RequestHandover err = %v, want ErrHandoverPromptFailed+ErrHandoverPaneUnresponsive", tc.name, err)
				}
				if errors.Is(err, ErrHandoverRouterBusy) {
					t.Fatalf("%s: must not classify wedged pane as ErrHandoverRouterBusy", tc.name)
				}

				// 2) Queued switch drains ONCE via cold switch (zero re-queue loop!).
				sp.mu.Lock()
				sp.pendingEngineSwitch = &pendingEngineSwitch{Kind: "claude", Model: "claude-sonnet-4-5", Label: "Claude"}
				sp.mu.Unlock()
				live, _ := sp.liveAgents(ctx)
				sp.maybeExecutePendingEngineSwitch(ctx, live, now)
				waitRouterLaunchDone(t, sp)
				sp.mu.Lock()
				gotKind := sp.st.Settings.RouterKind
				stillQueued := sp.pendingEngineSwitch != nil
				sp.mu.Unlock()
				if gotKind != "claude" || stillQueued {
					t.Fatalf("%s: queued switch must cold-fallback instead of looping: kind=%q stillQueued=%v", tc.name, gotKind, stillQueued)
				}
				waitRouterFilesSettled(t, sp.dir)
			})
		}
	})
}

func TestWorkingStateAndNarrowTerminalDeliveryNoFalsePositiveP12(t *testing.T) {
	ctx := t.Context()

	t.Run("working-state tool output or diff mentioning pasted content or blockquote + N more lines never blocks mid-turn delivery", func(t *testing.T) {
		screens := []string{
			"● Running git diff...\n+ [Pasted content +45 lines]\n⠋ Working (esc to interrupt)",
			"● Quoted output:\n> quoted markdown line\n+ 42 more lines\nAll checks done.",
			"● Diff output:\n> some diff line\n[pasted text #1]\nStill streaming...",
		}
		for i, scr := range screens {
			if screenHasUnsentPasteBanner(scr) {
				t.Fatalf("case %d: screenHasUnsentPasteBanner falsely matched non-composer output:\n%s", i, scr)
			}
			_, sp, mock, _ := newRouterAckTestEnv(t, "claude", "working", scr, false)
			sp.st.Settings.AskPermissions = true
			live, _ := sp.liveAgents(ctx)
			a := live[routerName]
			if !sp.agentReadyForDelivery(ctx, routerName, a, false) {
				t.Fatalf("case %d: working agent must remain ready for mid-turn delivery", i)
			}
			sp.Ingest("chat", mainThread, "you", "mid-turn steer", "", routerName, "")
			sp.tickRouter(ctx)
			if mock.promptCount() != 1 {
				t.Fatalf("case %d: mid-turn delivery blocked unexpectedly (prompts=%d)", i, mock.promptCount())
			}
		}
	})

	t.Run("narrow terminal and custom detect_as TUI mentioning command not found are not falsely blocked, while real bare shell is blocked", func(t *testing.T) {
		narrowScreen := "● Checked PATH:\nzsh: foo: command not found\n❯"
		if screenLooksLikeBareShell(narrowScreen) {
			t.Fatalf("narrow terminal with bare agent prompt '❯' must NOT match screenLooksLikeBareShell")
		}
		customTUIScreen := "Result: bash: foobar: command not found\ncustom-agent»"
		if screenHasStrictBareShellPrompt(customTUIScreen) {
			t.Fatalf("custom detect_as TUI prose mentioning 'command not found' must NOT match screenHasStrictBareShellPrompt")
		}
		realShellScreen := "bash: claude: command not found\nuser@dev:~/router$ "
		if !screenLooksLikeBareShell(realShellScreen) || !screenHasStrictBareShellPrompt(realShellScreen) {
			t.Fatalf("real bare shell prompt must match both bare-shell classifiers")
		}

		// Ready native / detect_as agent with narrow or custom TUI screen delivers normally.
		for _, tc := range []struct {
			name   string
			screen string
			want   bool
		}{
			{"narrow terminal with bare prompt", narrowScreen, true},
			{"custom detect_as TUI ready=true", customTUIScreen, true},
			{"real bare shell crash", realShellScreen, false},
		} {
			_, sp, _, _ := newRouterAckTestEnv(t, "claude", "idle", tc.screen, false)
			sp.st.Settings.AskPermissions = true
			live, _ := sp.liveAgents(ctx)
			if got := sp.agentReadyForDelivery(ctx, routerName, live[routerName], false); got != tc.want {
				t.Fatalf("%s: agentReadyForDelivery = %v, want %v", tc.name, got, tc.want)
			}
		}
	})
}

func TestStateCleanupAndArchiveBeforeKindMutationP2(t *testing.T) {
	ctx := t.Context()

	t.Run("resetRouterForRestartLocked clears backoff and startup gates for routerTurnPane, routerWorkingPane, and lastRouterPane", func(t *testing.T) {
		_, sp := newHandoverTestSuper(t)
		now := time.Date(2027, 1, 1, 4, 25, 0, 0, time.UTC)
		sp.mu.Lock()
		sp.routerTurnPane = "w1:p1"
		sp.routerWorkingPane = "w2:p1"
		sp.liveMu.Lock()
		sp.lastRouterPane = "w3:p1"
		sp.liveMu.Unlock()
		sp.paneDeliveryBackoff = map[string]*panePromptBackoff{
			"w1:p1": {paneID: "w1:p1", circuitOpen: true},
			"w2:p1": {paneID: "w2:p1", circuitOpen: true},
			"w3:p1": {paneID: "w3:p1", circuitOpen: true},
			"w9:p9": {paneID: "w9:p9", circuitOpen: true}, // unrelated worker pane must stay
		}
		sp.paneStartupGates = map[string]*paneStartupGate{
			"w1:p1": {kind: "agy", launchedAt: now},
			"w2:p1": {kind: "agy", launchedAt: now},
			"w3:p1": {kind: "agy", launchedAt: now},
			"w9:p9": {kind: "agy", launchedAt: now},
		}
		sp.resetRouterForRestartLocked()
		for _, p := range []string{"w1:p1", "w2:p1", "w3:p1"} {
			if _, ok := sp.paneDeliveryBackoff[p]; ok {
				sp.mu.Unlock()
				t.Fatalf("paneDeliveryBackoff leaked router pane %s", p)
			}
			if _, ok := sp.paneStartupGates[p]; ok {
				sp.mu.Unlock()
				t.Fatalf("paneStartupGates leaked router pane %s", p)
			}
		}
		if _, ok := sp.paneDeliveryBackoff["w9:p9"]; !ok {
			sp.mu.Unlock()
			t.Fatal("resetRouterForRestartLocked must not clear unrelated worker pane backoff")
		}
		if _, ok := sp.paneStartupGates["w9:p9"]; !ok {
			sp.mu.Unlock()
			t.Fatal("resetRouterForRestartLocked must not clear unrelated worker pane startup gate")
		}
		sp.mu.Unlock()
	})

	t.Run("worker rebind, hibernate, end, and failed-binding cleanup purge paneStartupGates and paneDeliveryBackoff", func(t *testing.T) {
		_, sp := newHandoverTestSuper(t)
		now := time.Date(2027, 1, 1, 4, 26, 0, 0, time.UTC)
		sp.nowFn = func() time.Time { return now }

		w := &Worker{Name: "wk-clean", Kind: "agy", Status: workerStatusIdle, PaneID: "w1:p1", WorkspaceID: "ws1"}
		sp.mu.Lock()
		sp.st.Workers[w.Name] = w
		sp.paneDeliveryBackoff = map[string]*panePromptBackoff{
			"w1:p1": {paneID: "w1:p1", circuitOpen: true},
			"w2:p1": {paneID: "w2:p1", circuitOpen: true},
			"w3:p1": {paneID: "w3:p1", circuitOpen: true},
		}
		sp.paneStartupGates = map[string]*paneStartupGate{
			"w1:p1": {kind: "agy", launchedAt: now},
			"w2:p1": {kind: "agy", launchedAt: now},
			"w3:p1": {kind: "agy", launchedAt: now},
		}

		// 1) bindWorkerLocked rebinds w1:p1 -> w2:p1: old w1:p1 must be purged.
		sp.bindWorkerLocked(w, "w2:p1", "ws2", "")
		if _, ok := sp.paneDeliveryBackoff["w1:p1"]; ok {
			sp.mu.Unlock()
			t.Fatal("bindWorkerLocked leaked old pane in paneDeliveryBackoff")
		}
		if _, ok := sp.paneStartupGates["w1:p1"]; ok {
			sp.mu.Unlock()
			t.Fatal("bindWorkerLocked leaked old pane in paneStartupGates")
		}

		// 2) Transition to GC-hibernated (Ended=true, Status=idle, PaneID cleared) purges w2:p1.
		w.Hibernating = true
		hib := *w
		hib.Ended = true
		hib.EndedAt = now
		hib.Hibernating = false
		hib.PaneID = ""
		hib.WorkspaceID = ""
		if !sp.commitWorkerTransitionLocked(w, hib, workerStatusIdle, workerTransitionGCHibernated) {
			sp.mu.Unlock()
			t.Fatal("expected valid transition to GC-hibernated")
		}
		if _, ok := sp.paneDeliveryBackoff["w2:p1"]; ok {
			sp.mu.Unlock()
			t.Fatal("hibernate transition leaked paneDeliveryBackoff")
		}
		if _, ok := sp.paneStartupGates["w2:p1"]; ok {
			sp.mu.Unlock()
			t.Fatal("hibernate transition leaked paneStartupGates")
		}

		// 3) Ended worker cleanup (pane missing -> gone) purges w3:p1.
		w2 := &Worker{Name: "wk-end", Kind: "agy", Status: workerStatusIdle, PaneID: "w3:p1", WorkspaceID: "ws3"}
		sp.st.Workers[w2.Name] = w2
		ended := *w2
		ended.Ended = true
		ended.EndedAt = now
		ended.PaneID = ""
		ended.WorkspaceID = ""
		if !sp.commitWorkerTransitionLocked(w2, ended, workerStatusGone, workerTransitionPaneMissing) {
			sp.mu.Unlock()
			t.Fatal("expected valid transition to gone")
		}
		if _, ok := sp.paneDeliveryBackoff["w3:p1"]; ok {
			sp.mu.Unlock()
			t.Fatal("done transition leaked paneDeliveryBackoff")
		}
		if _, ok := sp.paneStartupGates["w3:p1"]; ok {
			sp.mu.Unlock()
			t.Fatal("done transition leaked paneStartupGates")
		}
		sp.mu.Unlock()
	})

	t.Run("force:true switch, checkHandoverAt faultOrRetry direct restart, and RestorePrimaryRouter archive under outgoing engine kind before mutating RouterKind", func(t *testing.T) {
		now := time.Date(2027, 1, 1, 4, 30, 0, 0, time.UTC)

		// 1) force:true switch when live pane omits agent kind (must fall back to OLD RouterKind="agy", NOT new "claude").
		srv1, sp1, mock1, _ := newRouterAckTestEnv(t, "", "working", "", false)
		srv1.token = "handover-test-tok"
		srv1.engineLookup = engineTestLookup("agy", "claude")
		sp1.nowFn = func() time.Time { return now }
		sp1.st.Settings.RouterKind = "antigravity"
		sp1.mu.Lock()
		sp1.routerTurnSession = "agy-force-sess"
		sp1.routerTurnPane = mock1.pane.paneID
		sp1.mu.Unlock()
		rec1 := engineSwitchRequest(t, srv1, http.MethodPost, "/api/super/router/engine",
			`{"kind":"claude","model":"claude-sonnet-4-5","confirm":true,"force":true}`)
		if rec1.Code != http.StatusAccepted {
			t.Fatalf("force switch = %d %s, want 202", rec1.Code, rec1.Body.String())
		}
		waitRouterLaunchDone(t, sp1)
		sp1.mu.Lock()
		prev1 := sp1.routerPrevUnflushed
		sp1.mu.Unlock()
		if prev1 == nil || prev1.Kind != "agy" || prev1.Session != "agy-force-sess" {
			t.Fatalf("force:true switch must archive under outgoing kind 'agy', got %+v", prev1)
		}
		waitRouterFilesSettled(t, sp1.dir)

		// 2) checkHandoverAt faultOrRetry direct restart archives session before RestartRouter.
		_, sp2, mock2, _ := newRouterAckTestEnv(t, "agy", "idle", ">\n? for shortcuts", false)
		sp2.nowFn = func() time.Time { return now }
		sp2.st.Settings.RouterKind = "antigravity"
		sp2.st.Settings.RouterModel = "gemini-4-neon-high"
		sp2.setRouterLaunch(routerLaunchConfig{Kind: "antigravity", Model: "old-model"})
		sp2.mu.Lock()
		sp2.routerErr = &RouterErrorView{Code: "quota", Reason: "rate limit"}
		sp2.routerTurnSession = "agy-fault-sess"
		sp2.routerTurnPane = mock2.pane.paneID
		sp2.mu.Unlock()
		live2, _ := sp2.liveAgents(ctx)
		sp2.checkHandoverAt(ctx, live2, false, now)
		waitRouterLaunchDone(t, sp2)
		sp2.mu.Lock()
		prev2 := sp2.routerPrevUnflushed
		sp2.mu.Unlock()
		if prev2 == nil || prev2.Kind != "agy" || prev2.Session != "agy-fault-sess" {
			t.Fatalf("checkHandoverAt faultOrRetry direct restart must archive before RestartRouter, got %+v", prev2)
		}
		waitRouterFilesSettled(t, sp2.dir)

		// 3) RestorePrimaryRouter cold restart archives under outgoing fallback kind ("agy"), NOT restored primary ("claude").
		srv3, sp3, mock3, _ := newRouterAckTestEnv(t, "", "idle", ">\n? for shortcuts", false)
		srv3.engineLookup = engineTestLookup("agy", "claude")
		sp3.nowFn = func() time.Time { return now }
		sp3.st.Settings.RouterKind = "claude"
		sp3.st.Settings.RouterModel = "claude-opus-4-6"
		sp3.mu.Lock()
		sp3.setRouterFallbackLocked(&routerFallbackState{Active: true, FromKind: "claude", ToKind: "antigravity", ToModel: "gemini-4-neon-high"})
		sp3.routerTurnSession = "agy-fb-sess"
		sp3.routerTurnPane = mock3.pane.paneID
		sp3.paneDeliveryBackoff = map[string]*panePromptBackoff{
			mock3.pane.paneID: {paneID: mock3.pane.paneID, consecutiveTimeouts: 3, circuitOpen: true, circuitOpenedAt: now},
		}
		sp3.mu.Unlock()
		_, _, mode3, err3 := sp3.RestorePrimaryRouter(ctx)
		if err3 != nil || mode3 != "restart" {
			t.Fatalf("RestorePrimaryRouter = (%q, %v), want (restart, nil)", mode3, err3)
		}
		waitRouterLaunchDone(t, sp3)
		sp3.mu.Lock()
		prev3 := sp3.routerPrevUnflushed
		sp3.mu.Unlock()
		if prev3 == nil || prev3.Kind != "agy" || prev3.Session != "agy-fb-sess" {
			t.Fatalf("RestorePrimaryRouter cold restart must archive under outgoing fallback kind 'agy', got %+v", prev3)
		}
		waitRouterFilesSettled(t, sp3.dir)
	})
}

func TestStartupFooterBootDetectionAndNoFalsePositive(t *testing.T) {
	const divider = "────────────────────────────────────────────────────────────────"

	cases := []struct {
		name              string
		screen            string
		wantStartupFooter bool
		wantBooting       bool
		wantIdle          bool
		wantCodexReady    bool
		wantAgyReady      bool
	}{
		{
			name: "bottom bar Waiting for startup with esc cancel above prompt box",
			screen: strings.Join([]string{
				divider,
				">",
				divider,
				"Waiting for startup  · esc cancel",
			}, "\n"),
			wantStartupFooter: true,
			wantBooting:       true,
			wantIdle:          false,
			wantCodexReady:    false,
			wantAgyReady:      false,
		},
		{
			name: "lowercase waiting for startup with esc to cancel",
			screen: strings.Join([]string{
				"CLI v1.0",
				"waiting for startup · esc to cancel",
			}, "\n"),
			wantStartupFooter: true,
			wantBooting:       true,
			wantIdle:          false,
			wantCodexReady:    false,
			wantAgyReady:      false,
		},
		{
			name: "spinner prefix Waiting for startup footer",
			screen: strings.Join([]string{
				divider,
				"❯",
				divider,
				"⠋ Waiting for startup  · esc cancel",
			}, "\n"),
			wantStartupFooter: true,
			wantBooting:       true,
			wantIdle:          false,
			wantCodexReady:    false,
			wantAgyReady:      false,
		},
		{
			name: "standalone Waiting for startup with ellipsis in footer",
			screen: strings.Join([]string{
				divider,
				"Waiting for startup...",
			}, "\n"),
			wantStartupFooter: true,
			wantBooting:       true,
			wantIdle:          false,
			wantCodexReady:    false,
			wantAgyReady:      false,
		},
		{
			name: "two-line footer with Waiting for startup above status line",
			screen: strings.Join([]string{
				divider,
				">",
				divider,
				"Waiting for startup  · esc cancel",
				"auto · default-model",
			}, "\n"),
			wantStartupFooter: true,
			wantBooting:       true,
			wantIdle:          false,
			wantCodexReady:    false,
			wantAgyReady:      false,
		},
		{
			name: "body prose mentioning waiting for startup above live prompt and footer",
			screen: strings.Join([]string{
				"The subprocess was waiting for startup before accepting commands.",
				"Everything is ready now.",
				divider,
				">",
				divider,
				"? for shortcuts        auto · default-model",
			}, "\n"),
			wantStartupFooter: false,
			wantBooting:       false,
			wantIdle:          true,
			wantCodexReady:    true,
			wantAgyReady:      true,
		},
		{
			name: "literal footer text quoted in scrollback above active prompt",
			screen: strings.Join([]string{
				"Waiting for startup  · esc cancel",
				"That line disappeared once initialization completed.",
				divider,
				">",
				divider,
				"? for shortcuts        auto · default-model",
			}, "\n"),
			wantStartupFooter: false,
			wantBooting:       false,
			wantIdle:          true,
			wantCodexReady:    true,
			wantAgyReady:      true,
		},
		{
			name: "literal footer text above bare prompt without footer",
			screen: strings.Join([]string{
				"Waiting for startup  · esc cancel",
				"❯",
			}, "\n"),
			wantStartupFooter: false,
			wantBooting:       false,
			wantIdle:          true,
			wantCodexReady:    true,
			wantAgyReady:      true,
		},
		{
			name: "assistant bullet mentioning Waiting for startup at bottom",
			screen: strings.Join([]string{
				"● Waiting for startup  · esc cancel",
			}, "\n"),
			wantStartupFooter: false,
			wantBooting:       false,
			wantIdle:          false,
			wantCodexReady:    false,
			wantAgyReady:      false,
		},
		{
			name: "prompt or blockquote mentioning Waiting for startup above footer",
			screen: strings.Join([]string{
				divider,
				"> Waiting for startup  · esc cancel",
				divider,
				"? for shortcuts        auto · default-model",
			}, "\n"),
			wantStartupFooter: false,
			wantBooting:       false,
			wantIdle:          true,
			wantCodexReady:    true,
			wantAgyReady:      true,
		},
		{
			name:              "prose sentence containing waiting for startup at bottom without prompt",
			screen:            "The worker is waiting for startup before accepting tasks.",
			wantStartupFooter: false,
			wantBooting:       false,
			wantIdle:          false,
			wantCodexReady:    false,
			wantAgyReady:      false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := screenHasStartupFooter(tc.screen); got != tc.wantStartupFooter {
				t.Fatalf("screenHasStartupFooter() = %v, want %v\nscreen:\n%s", got, tc.wantStartupFooter, tc.screen)
			}
			if got := screenLooksTUIBooting(tc.screen); got != tc.wantBooting {
				t.Fatalf("screenLooksTUIBooting() = %v, want %v\nscreen:\n%s", got, tc.wantBooting, tc.screen)
			}
			if got := screenHasIdlePromptIgnoringBg(tc.screen); got != tc.wantIdle {
				t.Fatalf("screenHasIdlePromptIgnoringBg() = %v, want %v\nscreen:\n%s", got, tc.wantIdle, tc.screen)
			}
			if got := screenLooksCodexReady(tc.screen); got != tc.wantCodexReady {
				t.Fatalf("screenLooksCodexReady() = %v, want %v\nscreen:\n%s", got, tc.wantCodexReady, tc.screen)
			}
			if got := screenLooksAgyReady(tc.screen); got != tc.wantAgyReady {
				t.Fatalf("screenLooksAgyReady() = %v, want %v\nscreen:\n%s", got, tc.wantAgyReady, tc.screen)
			}
		})
	}

	t.Run("delivery waits while Waiting for startup footer is visible even if Ready is true", func(t *testing.T) {
		ctx := t.Context()
		_, sp, mock, _ := newRouterAckTestEnv(t, "claude", "idle", "", false)
		sp.st.Settings.AskPermissions = true
		now := time.Date(2027, 1, 2, 0, 50, 0, 0, time.UTC)
		sp.nowFn = func() time.Time { return now }

		bootScreen := strings.Join([]string{
			divider,
			">",
			divider,
			"Waiting for startup  · esc cancel",
		}, "\n")
		mock.mu.Lock()
		mock.pane.name = "wk-startup-footer"
		mock.pane.paneID = "w3:p1"
		mock.pane.wsID = "w3"
		mock.pane.screen = bootScreen
		mock.mu.Unlock()

		sp.mu.Lock()
		w := &Worker{
			Name:        "wk-startup-footer",
			Kind:        "claude",
			Status:      workerStatusIdle,
			Thread:      mainThread,
			PaneID:      "w3:p1",
			WorkspaceID: "w3",
			CreatedAt:   now,
		}
		sp.st.Workers[w.Name] = w
		brief := sp.ingestLocked("system", mainThread, routerName, "long initial brief", "", w.Name, w.Name)
		ref := sp.workerRefLocked(w)
		sp.mu.Unlock()

		la := liveAgent{Name: w.Name, Pane: "w3:p1", Kind: "claude", Status: "idle", Ready: true}
		sp.dispatchWorkerTick(ctx, ctx, w.Name, []*Trigger{brief}, ref, la, true)
		if mock.promptCount() != 0 || brief.Status != "queued" {
			t.Fatalf("cold-starting footer must defer delivery: prompts=%d status=%q", mock.promptCount(), brief.Status)
		}

		readyWithProseScreen := strings.Join([]string{
			"Earlier log: Waiting for startup  · esc cancel",
			divider,
			">",
			divider,
			"? for shortcuts        auto · default-model",
		}, "\n")
		mock.setStatusScreen("idle", readyWithProseScreen)
		now = now.Add(2 * time.Second)
		sp.dispatchWorkerTick(ctx, ctx, w.Name, []*Trigger{brief}, ref, la, true)
		if mock.promptCount() != 1 || brief.Status != "delivered" {
			t.Fatalf("ready screen with quoted prose must deliver cleanly: prompts=%d status=%q", mock.promptCount(), brief.Status)
		}
	})
}
