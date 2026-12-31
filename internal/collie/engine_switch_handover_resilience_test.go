package collie

import (
	"encoding/json"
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

		// Probe interval elapses (+35s) while screen is STILL unchanged -> read-only probe keeps circuit open (0 prompts!).
		now = now.Add(35 * time.Second)
		sp.tickRouter(ctx)
		if mock.promptCount() != 3 {
			t.Fatalf("unchanged frozen screen must NOT trigger prompt on passive probe, got prompts=%d", mock.promptCount())
		}

		// Terminal recovers: screen changes to a fresh clean idle screen and prompt now succeeds.
		hang.Store(false)
		mock.setStatusScreen("idle", "● Terminal cleared.\n────────────────────\n>\n────────────────────\n? for shortcuts")
		now = now.Add(35 * time.Second)
		sp.tickRouter(ctx)
		if mock.promptCount() != 4 || t4.Status != "delivered" {
			t.Fatalf("clean changed idle screen must half-open and deliver queued event: prompts=%d t4=%q", mock.promptCount(), t4.Status)
		}
		sp.mu.Lock()
		stillOpen := sp.isPaneDeliveryCircuitOpenLocked(mock.pane.paneID)
		sp.mu.Unlock()
		if stillOpen {
			t.Fatal("successful half-open delivery must close circuit breaker")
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
		if mock.promptCount() != 1 || tNext.Status != "queued" {
			t.Fatalf("must never concatenate new prompts into stuck composer: prompts=%d status=%q", mock.promptCount(), tNext.Status)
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
