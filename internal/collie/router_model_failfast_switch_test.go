package collie

import (
	"context"
	"database/sql"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestModelConfigErrorFailFastRouterAndWorker(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	modelErrLines := []struct {
		name string
		line string
	}{
		{
			name: "agy full executor construct error",
			line: "failed to construct executor: plan model not specified; you must specify a valid model",
		},
		{
			name: "prefixed agy executor construct error",
			line: "⚠ Error: failed to construct executor: plan model not specified; you must specify a valid model",
		},
		{
			name: "agent executor error wrapper beats quick transient",
			line: "agent executor error: failed to construct executor: plan model not specified; you must specify a valid model",
		},
		{
			name: "bare executor error prefix with model not specified",
			line: "executor error: model not specified",
		},
		{
			name: "plan model not specified standalone",
			line: "plan model not specified",
		},
		{
			name: "model not specified standalone",
			line: "model not specified",
		},
		{
			name: "you must specify a valid model standalone",
			line: "you must specify a valid model",
		},
		{
			name: "invalid model selection",
			line: "invalid model selection",
		},
		{
			name: "prefixed invalid model selection",
			line: "⚠ Error: invalid model selection: foo-v9",
		},
		{
			name: "failed to construct executor with cannot resolve model",
			line: "failed to construct executor: cannot resolve model bar",
		},
		{
			name: "failed to construct executor with versioned unsupported model",
			line: `failed to construct executor: model "gpt-5.4" is unsupported`,
		},
		{
			name: "failed to construct executor with model required",
			line: "failed to construct executor: model is required",
		},
	}

	for _, tc := range modelErrLines {
		tc := tc
		t.Run("router_classify/"+tc.name, func(t *testing.T) {
			t.Parallel()

			screen := "Reply with `collie reply`.\n" + tc.line + "\n❯ \n"
			gotErr := routerScreenError(screen)
			if gotErr == "" {
				t.Fatalf("routerScreenError missed %q", tc.line)
			}
			if cls := classifyRouterTurnError(gotErr); cls != routerErrPermanent {
				t.Fatalf("classifyRouterTurnError(%q) = %v, want routerErrPermanent", gotErr, cls)
			}
			if !routerModelErrRe.MatchString(gotErr) {
				t.Fatalf("routerModelErrRe did not match %q", gotErr)
			}
			if isQuotaExhaustedError(gotErr) {
				t.Fatalf("model config error %q must not classify as quota exhausted", gotErr)
			}
			if code := classifyRouterErrorCode(gotErr); code == "quota" {
				t.Fatalf("classifyRouterErrorCode(%q) = %q, must not be quota", gotErr, code)
			}
			notice := formatRouterErrorNotice(gotErr, routerErrPermanent, 0)
			if !strings.Contains(notice, "模型不可用") {
				t.Fatalf("formatRouterErrorNotice(%q) = %q, want model-unavailable notice", gotErr, notice)
			}
		})

		t.Run("worker_classify/"+tc.name, func(t *testing.T) {
			t.Parallel()

			if !workerQuotaRe.MatchString(tc.line) {
				t.Fatalf("workerQuotaRe did not match %q", tc.line)
			}
			sumErr := workerSummaryError(tc.line)
			if sumErr == "" {
				t.Fatalf("workerSummaryError missed %q", tc.line)
			}
			stopErr := agentStopLine("Working...\n"+tc.line+"\n❯ \n", "")
			if stopErr == "" {
				t.Fatalf("agentStopLine missed %q", tc.line)
			}
			cls := classifyWorkerAPIError(sumErr)
			if cls.Message == "" || cls.Retryable {
				t.Fatalf("classifyWorkerAPIError(%q) = %+v, want non-empty non-retryable", sumErr, cls)
			}
		})
	}

	t.Run("worker_prose_not_false_positive", func(t *testing.T) {
		t.Parallel()
		prose := "● I investigated the failed to construct executor: plan model not specified issue and patched the config."
		if got := workerSummaryError(prose); got != "" {
			t.Fatalf("workerSummaryError falsely matched prose: %q", got)
		}
	})

	t.Run("failed_to_construct_executor_negatives_preserve_5xx_network_auth", func(t *testing.T) {
		t.Parallel()

		// 503 mentioning model must stay server-transient (retryable), never permanent model error.
		err503 := "failed to construct executor: 503 Service Unavailable from model gateway"
		if got := classifyRouterTurnError(err503); got != routerErrServerTransient {
			t.Fatalf("classifyRouterTurnError(%q) = %v, want routerErrServerTransient", err503, got)
		}
		if routerModelErrRe.MatchString(err503) {
			t.Fatalf("routerModelErrRe falsely matched 503 error: %q", err503)
		}
		if cls := classifyWorkerAPIError(err503); !cls.Retryable {
			t.Fatalf("classifyWorkerAPIError(%q) = %+v, want Retryable=true", err503, cls)
		}

		// Network error mentioning model must stay server-transient & network-retryable.
		errNet := "failed to construct executor: dial tcp 10.0.0.1:443: connection refused while fetching model catalog"
		if got := classifyRouterTurnError(errNet); got != routerErrServerTransient {
			t.Fatalf("classifyRouterTurnError(%q) = %v, want routerErrServerTransient", errNet, got)
		}
		if routerModelErrRe.MatchString(errNet) {
			t.Fatalf("routerModelErrRe falsely matched network error: %q", errNet)
		}
		if cls := classifyWorkerAPIError(errNet); !cls.Retryable || !cls.Network {
			t.Fatalf("classifyWorkerAPIError(%q) = %+v, want Retryable=true Network=true", errNet, cls)
		}

		// 401 mentioning model must remain an auth error (not misreported as model-unavailable).
		err401 := "failed to construct executor: 401 Unauthorized when loading model metadata"
		if got := classifyRouterTurnError(err401); got != routerErrPermanent {
			t.Fatalf("classifyRouterTurnError(%q) = %v, want routerErrPermanent", err401, got)
		}
		if routerModelErrRe.MatchString(err401) {
			t.Fatalf("routerModelErrRe falsely matched 401 error: %q", err401)
		}
		if code := classifyRouterErrorCode(err401); code != "auth" {
			t.Fatalf("classifyRouterErrorCode(%q) = %q, want auth", err401, code)
		}
		notice401 := formatRouterErrorNotice(err401, routerErrPermanent, 0)
		if !strings.Contains(notice401, "登录态或鉴权失效") || strings.Contains(notice401, "模型不可用") {
			t.Fatalf("401 notice = %q, want auth notice (not model unavailable)", notice401)
		}

		// Auth-required phrase mentioning model must not match model-required.
		errAuthReq := "failed to construct executor: model api authentication required"
		if routerModelErrRe.MatchString(errAuthReq) {
			t.Fatalf("routerModelErrRe falsely matched auth-required error: %q", errAuthReq)
		}
		if code := classifyRouterErrorCode(errAuthReq); code != "auth" {
			t.Fatalf("classifyRouterErrorCode(%q) = %q, want auth", errAuthReq, code)
		}
	})

	for _, tc := range []struct {
		name       string
		screenLine string
		wantDetail string
	}{
		{
			name:       "plan model not specified",
			screenLine: "failed to construct executor: plan model not specified; you must specify a valid model",
			wantDetail: "plan model not specified",
		},
		{
			name:       "invalid model selection",
			screenLine: "⚠ Error: invalid model selection",
			wantDetail: "invalid model selection",
		},
	} {
		tc := tc
		t.Run("router_settled_failfast/"+tc.name, func(t *testing.T) {
			t.Parallel()
			screen := "Reply with `collie reply`.\n" + tc.screenLine + "\n❯ \n"
			_, sp, mock, _ := newQuotaFallbackTestEnv(t, screen)
			t.Cleanup(sp.cancelRouterRetry)

			sp.mu.Lock()
			sp.routerAskedAt = time.Now().Add(-10 * time.Second)
			sp.routerAskedChat = true
			sp.mu.Unlock()

			sp.routerSettled(ctx, "w1:p1")

			sp.mu.Lock()
			retries := sp.routerRetries
			retrying := sp.routerRetrying
			rErr := sp.routerErr
			entries := append([]*Entry(nil), sp.st.Entries...)
			sp.mu.Unlock()

			if retries != 0 || retrying || mock.promptCount() != 0 {
				t.Fatalf("expected immediate fail-fast without retries: retries=%d retrying=%v prompts=%d", retries, retrying, mock.promptCount())
			}
			if rErr == nil || rErr.Retries != 0 || rErr.Code == "quota" || !strings.Contains(strings.ToLower(rErr.Detail), tc.wantDetail) {
				t.Fatalf("routerErr = %+v, want non-nil retries=0 non-quota containing %q", rErr, tc.wantDetail)
			}
			if len(entries) != 1 || entries[0].Tone != "error" || !strings.Contains(entries[0].Text, "模型不可用") {
				t.Fatalf("unexpected router error entries: %+v", entries)
			}
		})
	}
}

type modelSwitchMockHerdr struct {
	mu            sync.Mutex
	routerAlive   bool
	routerStatus  string
	routerKind    string
	routerSession string
	promptTexts   []string
	closedWS      []string
	createCalls   int
}

func newModelSwitchMockHerdr(t *testing.T, initialKind, initialStatus, initialSession string) (string, *modelSwitchMockHerdr) {
	t.Helper()
	dir := t.TempDir()
	sockPath := filepath.Join(dir, "herdr.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	m := &modelSwitchMockHerdr{
		routerAlive:   true,
		routerStatus:  initialStatus,
		routerKind:    initialKind,
		routerSession: initialSession,
	}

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
						m.mu.Lock()
						alive, st, rk, sess := m.routerAlive, m.routerStatus, m.routerKind, m.routerSession
						m.mu.Unlock()
						var agents []map[string]any
						if alive {
							a := map[string]any{
								"pane_id":      "w1:p1",
								"name":         routerName,
								"agent":        rk,
								"agent_status": st,
								"ready":        true,
							}
							if sess != "" {
								a["agent_session"] = map[string]any{"kind": "id", "value": sess}
							}
							agents = append(agents, a)
						}
						_ = enc.Encode(map[string]any{"id": req.ID, "ok": true, "result": map[string]any{"agents": agents}})
					case "agent.prompt":
						text, _ := req.Params["text"].(string)
						m.mu.Lock()
						m.promptTexts = append(m.promptTexts, text)
						m.mu.Unlock()
						_ = enc.Encode(map[string]any{"id": req.ID, "ok": true, "result": map[string]any{}})
					case "pane.get":
						_ = enc.Encode(map[string]any{
							"id": req.ID, "ok": true,
							"result": map[string]any{"pane": map[string]any{"pane_id": "w1:p1", "workspace_id": "ws-router-1"}},
						})
					case "workspace.list":
						m.mu.Lock()
						alive := m.routerAlive
						m.mu.Unlock()
						var wss []map[string]any
						if alive {
							wss = []map[string]any{{"workspace_id": "ws-router-1", "label": routerLabel}}
						}
						_ = enc.Encode(map[string]any{
							"id": req.ID, "ok": true,
							"result": map[string]any{"workspaces": wss},
						})
					case "workspace.close":
						wsID, _ := req.Params["workspace_id"].(string)
						m.mu.Lock()
						m.closedWS = append(m.closedWS, wsID)
						m.mu.Unlock()
						_ = enc.Encode(map[string]any{"id": req.ID, "ok": true, "result": map[string]any{}})
					case "workspace.create":
						m.mu.Lock()
						m.createCalls++
						m.mu.Unlock()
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

	return sockPath, m
}

func (m *modelSwitchMockHerdr) snapshot() (closed int, prompts int, creates int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.closedWS), len(m.promptTexts), m.createCalls
}

func TestSameEngineModelSwitchRestartOnFaultAndRetryVsHealthyIdle(t *testing.T) {
	t.Parallel()

	t.Run("settings PATCH on faulted router immediately restarts without handover prompt", func(t *testing.T) {
		t.Parallel()
		sock, mock := newModelSwitchMockHerdr(t, "agy", "idle", "sess-bad-model")
		srv, sp := newHandoverTestSuper(t)
		srv.herdr = newHerdr(sock, "test-hub", t.TempDir())
		srv.engineLookup = engineTestLookup("agy", "claude")

		sp.mu.Lock()
		sp.st.Settings.RouterKind = "antigravity"
		sp.st.Settings.RouterModel = "broken-model"
		sp.routerLaunch = &routerLaunchConfig{Kind: "agy", Model: "broken-model"}
		sp.routerErr = classifyRouterError("antigravity", "failed to construct executor: plan model not specified; you must specify a valid model", 0)
		sp.mu.Unlock()

		rec := engineSwitchRequest(t, srv, http.MethodPatch, "/api/super/settings", `{"router_model":"gemini-3-pro"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH settings status = %d body=%s", rec.Code, rec.Body.String())
		}
		waitRouterLaunchDone(t, sp)

		closed, prompts, creates := mock.snapshot()
		if closed == 0 || creates == 0 {
			t.Fatalf("faulted same-engine model PATCH must trigger RestartRouter: closed=%d creates=%d", closed, creates)
		}
		if prompts != 0 {
			t.Fatalf("faulted same-engine model PATCH must not send handover prompt to broken pane, got %d", prompts)
		}
		sp.mu.Lock()
		gotModel := sp.st.Settings.RouterModel
		gotLaunch := sp.routerLaunchLocked()
		overlap := sp.routerOverlappedClosings
		sp.mu.Unlock()
		if gotModel != "gemini-3-pro" || gotLaunch == nil || gotLaunch.Model != "gemini-3-pro" || overlap != 0 {
			t.Fatalf("expected restarted launch config gemini-3-pro & overlap=0, got model=%q launch=%+v overlap=%d", gotModel, gotLaunch, overlap)
		}
	})

	t.Run("settings POST while retrying cancels retry and immediately restarts", func(t *testing.T) {
		t.Parallel()
		sock, mock := newModelSwitchMockHerdr(t, "agy", "idle", "sess-retrying")
		srv, sp := newHandoverTestSuper(t)
		srv.herdr = newHerdr(sock, "test-hub", t.TempDir())
		srv.engineLookup = engineTestLookup("agy", "claude")
		t.Cleanup(sp.cancelRouterRetry)

		sp.mu.Lock()
		sp.st.Settings.RouterKind = "antigravity"
		sp.st.Settings.RouterModel = "broken-model"
		sp.routerLaunch = &routerLaunchConfig{Kind: "agy", Model: "broken-model"}
		sp.routerRetries = 1
		sp.scheduleRouterRetryLocked(time.Hour, true)
		sp.mu.Unlock()

		rec := engineSwitchRequest(t, srv, http.MethodPost, "/api/super/settings", `{"settings":{"router_kind":"antigravity","router_model":"gemini-3-flash"}}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST settings status = %d body=%s", rec.Code, rec.Body.String())
		}
		waitRouterLaunchDone(t, sp)

		closed, prompts, creates := mock.snapshot()
		if closed == 0 || creates == 0 {
			t.Fatalf("retrying same-engine model POST must trigger RestartRouter: closed=%d creates=%d", closed, creates)
		}
		if prompts != 0 {
			t.Fatalf("retrying same-engine model POST must not prompt broken pane, got %d", prompts)
		}
		sp.mu.Lock()
		retrying := sp.routerRetrying
		retries := sp.routerRetries
		sp.mu.Unlock()
		if retrying || retries != 0 {
			t.Fatalf("retry state not cleared: retrying=%v retries=%d", retrying, retries)
		}
	})

	t.Run("engine switch API same-engine model change restarts on fault, retry, and down pane", func(t *testing.T) {
		t.Parallel()
		sock, mock := newModelSwitchMockHerdr(t, "agy", "idle", "sess-bad")
		srv, sp := newHandoverTestSuper(t)
		srv.herdr = newHerdr(sock, "test-hub", t.TempDir())
		srv.engineLookup = engineTestLookup("agy", "claude")
		t.Cleanup(sp.cancelRouterRetry)

		// 1) Permanent model error (code=unknown) -> direct restart (202 mode=restart).
		sp.mu.Lock()
		sp.st.Settings.RouterKind = "antigravity"
		sp.st.Settings.RouterModel = "bad-a"
		sp.routerErr = classifyRouterError("antigravity", "failed to construct executor: plan model not specified; you must specify a valid model", 0)
		sp.mu.Unlock()

		rec := engineSwitchRequest(t, srv, http.MethodPost, "/api/super/router/engine",
			`{"kind":"antigravity","model":"gemini-3-pro","confirm":true}`)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("faulted same-engine switch = %d %s, want 202", rec.Code, rec.Body.String())
		}
		body := decodeEngineBody(t, rec)
		if body["mode"] != "restart" || body["switched"] != true {
			t.Fatalf("faulted same-engine switch body = %#v, want mode=restart switched=true", body)
		}
		waitRouterLaunchDone(t, sp)
		closed1, prompts1, creates1 := mock.snapshot()
		if closed1 == 0 || creates1 == 0 || prompts1 != 0 {
			t.Fatalf("faulted same-engine switch side effects: closed=%d creates=%d prompts=%d", closed1, creates1, prompts1)
		}

		// 2) Retrying state (preflight=ErrHandoverRouterBusy) without force -> bypasses busy queue & restarts.
		sp.mu.Lock()
		sp.routerErr = nil
		sp.routerRetries = 1
		sp.scheduleRouterRetryLocked(time.Hour, true)
		sp.mu.Unlock()

		rec = engineSwitchRequest(t, srv, http.MethodPost, "/api/super/router/engine",
			`{"kind":"antigravity","model":"gemini-3-flash","confirm":true}`)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("retrying same-engine switch = %d %s, want 202", rec.Code, rec.Body.String())
		}
		body = decodeEngineBody(t, rec)
		if body["mode"] != "restart" || body["switched"] != true {
			t.Fatalf("retrying same-engine switch body = %#v, want mode=restart switched=true", body)
		}
		waitRouterLaunchDone(t, sp)
		closed2, prompts2, creates2 := mock.snapshot()
		if closed2 <= closed1 || creates2 <= creates1 || prompts2 != 0 {
			t.Fatalf("retrying same-engine switch side effects: closed=%d->%d creates=%d->%d prompts=%d", closed1, closed2, creates1, creates2, prompts2)
		}
		sp.mu.Lock()
		if sp.st.Settings.RouterModel != "gemini-3-flash" || sp.routerRetrying || sp.routerRetries != 0 {
			sp.mu.Unlock()
			t.Fatalf("retrying same-engine switch left dirty state: model=%q retrying=%v retries=%d", sp.st.Settings.RouterModel, sp.routerRetrying, sp.routerRetries)
		}
		sp.mu.Unlock()

		// 3) No live router session (router down with live herdr) -> direct restart.
		mock.mu.Lock()
		mock.routerAlive = false
		mock.mu.Unlock()
		sp.mu.Lock()
		sp.routerErr = nil
		sp.mu.Unlock()

		rec = engineSwitchRequest(t, srv, http.MethodPost, "/api/super/router/engine",
			`{"kind":"antigravity","model":"gemini-3-pro","confirm":true}`)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("down same-engine switch = %d %s, want 202", rec.Code, rec.Body.String())
		}
		body = decodeEngineBody(t, rec)
		if body["mode"] != "restart" || body["switched"] != true {
			t.Fatalf("down same-engine switch body = %#v, want mode=restart switched=true", body)
		}
		waitRouterLaunchDone(t, sp)
		_, prompts3, creates3 := mock.snapshot()
		if creates3 <= creates2 || prompts3 != 0 {
			t.Fatalf("down same-engine switch must launch fresh router: creates=%d->%d prompts=%d", creates2, creates3, prompts3)
		}
		waitRouterFilesSettled(t, sp.dir)
	})

	t.Run("checkHandoverAt pending config restarts directly on fault, retry, or dead pane", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name   string
			status string
			setup  func(sp *Super)
		}{
			{
				name:   "permanent model error with active session and queued trigger",
				status: "idle",
				setup: func(sp *Super) {
					sp.routerErr = classifyRouterError("antigravity", "invalid model selection", 0)
				},
			},
			{
				name:   "retrying router with active session",
				status: "idle",
				setup: func(sp *Super) {
					sp.routerRetries = 1
					sp.scheduleRouterRetryLocked(time.Hour, true)
				},
			},
			{
				name:   "dead pane status error",
				status: "error",
				setup:  func(sp *Super) {},
			},
		} {
			tc := tc
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				sock, mock := newModelSwitchMockHerdr(t, "agy", tc.status, "sess-broken")
				srv, sp := newHandoverTestSuper(t)
				srv.herdr = newHerdr(sock, "test-hub", t.TempDir())
				t.Cleanup(sp.cancelRouterRetry)

				sp.mu.Lock()
				sp.st.Settings.RouterKind = "antigravity"
				sp.st.Settings.RouterModel = "gemini-3-pro"
				sp.routerLaunch = &routerLaunchConfig{Kind: "agy", Model: "bad-model"}
				tc.setup(sp)
				sp.mu.Unlock()

				live := map[string]liveAgent{
					routerName: {Pane: "w1:p1", Kind: "agy", Status: tc.status, Session: "sess-broken"},
				}
				sp.checkHandoverAt(context.Background(), live, true, time.Now())
				waitRouterLaunchDone(t, sp)

				closed, prompts, creates := mock.snapshot()
				if closed == 0 || creates == 0 {
					t.Fatalf("%s: expected direct RestartRouter, got closed=%d creates=%d", tc.name, closed, creates)
				}
				if prompts != 0 {
					t.Fatalf("%s: must not send handover prompt to broken pane, got %d", tc.name, prompts)
				}
				sp.mu.Lock()
				h := sp.handover
				overlap := sp.routerOverlappedClosings
				sp.mu.Unlock()
				if h != nil || overlap != 0 {
					t.Fatalf("%s: expected nil handover and overlap=0, got h=%+v overlap=%d", tc.name, h, overlap)
				}
			})
		}
	})

	t.Run("healthy live session keeps idle seamless handover semantics across settings and engine switch", func(t *testing.T) {
		t.Parallel()
		sock, mock := newModelSwitchMockHerdr(t, "claude", "working", "sess-healthy")
		srv, sp := newHandoverTestSuper(t)
		srv.herdr = newHerdr(sock, "test-hub", t.TempDir())
		srv.engineLookup = engineTestLookup("claude", "codex")
		sp.routerWakeCh = make(chan struct{}, 1)

		sp.mu.Lock()
		sp.st.Settings.RouterKind = "claude"
		sp.st.Settings.RouterModel = "claude-sonnet-4-5"
		sp.routerLaunch = &routerLaunchConfig{Kind: "claude", Model: "claude-sonnet-4-5"}
		sp.mu.Unlock()

		// 1) PATCH settings on healthy router: stays pending, no immediate RestartRouter.
		rec := engineSwitchRequest(t, srv, http.MethodPatch, "/api/super/settings", `{"router_model":"claude-opus-4-6"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("healthy PATCH settings = %d %s", rec.Code, rec.Body.String())
		}
		closed, prompts, creates := mock.snapshot()
		if closed != 0 || creates != 0 || prompts != 0 {
			t.Fatalf("healthy PATCH must not restart or prompt immediately: closed=%d creates=%d prompts=%d", closed, creates, prompts)
		}
		sp.mu.Lock()
		pending := sp.routerPendingLocked("claude", sp.effectiveRouterSettingsLocked())
		sp.mu.Unlock()
		if !pending {
			t.Fatal("healthy PATCH must keep router pending until safe idle window")
		}

		// 2) While healthy router is working, checkHandoverAt must not interrupt.
		now := time.Now()
		liveWorking := map[string]liveAgent{
			routerName: {Pane: "w1:p1", Kind: "claude", Status: "working", Session: "sess-healthy"},
		}
		sp.checkHandoverAt(context.Background(), liveWorking, false, now)
		sp.mu.Lock()
		if sp.handover != nil {
			sp.mu.Unlock()
			t.Fatal("healthy working router must not start handover mid-turn")
		}
		sp.mu.Unlock()

		// 3) Same-engine POST /api/super/router/engine on healthy idle router returns 200 mode=model without restart.
		mock.mu.Lock()
		mock.routerStatus = "idle"
		mock.mu.Unlock()
		rec = engineSwitchRequest(t, srv, http.MethodPost, "/api/super/router/engine",
			`{"kind":"claude","model":"claude-haiku-4-5","confirm":true}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("healthy same-engine switch = %d %s, want 200", rec.Code, rec.Body.String())
		}
		body := decodeEngineBody(t, rec)
		if body["mode"] != "model" || body["switched"] != false {
			t.Fatalf("healthy same-engine switch body = %#v, want mode=model switched=false", body)
		}
		closed, prompts, creates = mock.snapshot()
		if closed != 0 || creates != 0 || prompts != 0 {
			t.Fatalf("healthy same-engine switch must not restart directly: closed=%d creates=%d prompts=%d", closed, creates, prompts)
		}

		// 4) Once safely idle, checkHandoverAt performs seamless memory handover (not direct restart).
		liveIdle := map[string]liveAgent{
			routerName: {Pane: "w1:p1", Kind: "claude", Status: "idle", Session: "sess-healthy"},
		}
		sp.checkHandoverAt(context.Background(), liveIdle, false, now)
		closed, prompts, creates = mock.snapshot()
		if closed != 0 || creates != 0 {
			t.Fatalf("healthy idle pending switch must hand over instead of direct restart: closed=%d creates=%d", closed, creates)
		}
		if prompts != 1 {
			t.Fatalf("healthy idle pending switch expected 1 handover prompt, got %d", prompts)
		}
		sp.mu.Lock()
		h := sp.handover
		sp.mu.Unlock()
		if h == nil || h.session != "sess-healthy" {
			t.Fatalf("expected active handover for sess-healthy, got %+v", h)
		}
		waitRouterFilesSettled(t, sp.dir)
	})
}

func TestModelSwitchRestartTOCTOUAndOverlapBarrierRace(t *testing.T) {
	t.Parallel()

	t.Run("writeSettings holds overlap barrier across SQLite flush so concurrent checkHandoverAt cannot race", func(t *testing.T) {
		t.Parallel()
		sock, mock := newModelSwitchMockHerdr(t, "agy", "idle", "sess-bad")
		srv, sp, h := newMemoryTestServer(t)
		srv.herdr = newHerdr(sock, "test-hub", t.TempDir())
		srv.engineLookup = engineTestLookup("agy", "claude")

		sp.mu.Lock()
		sp.st.Settings.RouterKind = "antigravity"
		sp.st.Settings.RouterModel = "bad-model"
		sp.routerLaunch = &routerLaunchConfig{Kind: "agy", Model: "bad-model"}
		sp.routerErr = classifyRouterError("antigravity", "failed to construct executor: plan model not specified", 0)
		sp.mu.Unlock()

		enteredFlush := make(chan struct{})
		releaseFlush := make(chan struct{})
		var once sync.Once
		sp.flushSaveFn = func(db *sql.DB, snap *State, deleted []string, cache *flushCache) (map[string]string, error) {
			once.Do(func() {
				close(enteredFlush)
				<-releaseFlush
			})
			return saveStateCachedWithSearchDelta(db, snap, deleted, cache)
		}

		patchDone := make(chan int, 1)
		go func() {
			rec := settingsRequest(h, srv.token, http.MethodPatch, "/api/super/settings", `{"router_model":"gemini-3-pro"}`)
			patchDone <- rec.Code
		}()

		select {
		case <-enteredFlush:
		case <-time.After(5 * time.Second):
			t.Fatal("PATCH settings did not reach flushErr")
		}

		// During unlocked flush I/O, barrier must block concurrent checkHandoverAt from issuing handover prompts.
		sp.mu.Lock()
		overlapMid := sp.routerOverlappedClosings
		retryAfterMid := sp.pendingHandoverRetryAfter
		sp.mu.Unlock()
		if overlapMid <= 0 || retryAfterMid.IsZero() {
			close(releaseFlush)
			t.Fatalf("expected active barrier during flush: overlap=%d retryAfter=%v", overlapMid, retryAfterMid)
		}

		liveIdle := map[string]liveAgent{
			routerName: {Pane: "w1:p1", Kind: "agy", Status: "idle", Session: "sess-bad"},
		}
		var wg sync.WaitGroup
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				sp.checkHandoverAt(context.Background(), liveIdle, false, time.Now())
			}()
		}
		wg.Wait()

		_, promptsMid, _ := mock.snapshot()
		sp.mu.Lock()
		hMid := sp.handover
		sp.mu.Unlock()
		if promptsMid != 0 || hMid != nil {
			close(releaseFlush)
			t.Fatalf("checkHandoverAt raced writeSettings during flush: prompts=%d handover=%+v", promptsMid, hMid)
		}

		close(releaseFlush)
		if code := <-patchDone; code != http.StatusOK {
			t.Fatalf("PATCH status = %d, want 200", code)
		}
		waitRouterLaunchDone(t, sp)

		closed, prompts, creates := mock.snapshot()
		sp.mu.Lock()
		hAfter := sp.handover
		overlapAfter := sp.routerOverlappedClosings
		sp.mu.Unlock()
		if closed == 0 || creates == 0 || prompts != 0 || hAfter != nil || overlapAfter != 0 {
			t.Fatalf("post-flush restart state wrong: closed=%d creates=%d prompts=%d handover=%+v overlap=%d",
				closed, creates, prompts, hAfter, overlapAfter)
		}
	})

	t.Run("superSwitchRouterEngine concurrent with checkHandoverAt never leaks handover or barrier", func(t *testing.T) {
		t.Parallel()
		sock, mock := newModelSwitchMockHerdr(t, "agy", "idle", "sess-bad")
		srv, sp := newHandoverTestSuper(t)
		srv.herdr = newHerdr(sock, "test-hub", t.TempDir())
		srv.engineLookup = engineTestLookup("agy", "claude")

		sp.mu.Lock()
		sp.st.Settings.RouterKind = "antigravity"
		sp.st.Settings.RouterModel = "bad-model"
		sp.routerLaunch = &routerLaunchConfig{Kind: "agy", Model: "bad-model"}
		sp.routerErr = classifyRouterError("antigravity", "invalid model selection", 0)
		sp.mu.Unlock()

		liveIdle := map[string]liveAgent{
			routerName: {Pane: "w1:p1", Kind: "agy", Status: "idle", Session: "sess-bad"},
		}
		stopCheck := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stopCheck:
					return
				default:
					sp.checkHandoverAt(context.Background(), liveIdle, false, time.Now())
				}
			}
		}()

		rec := engineSwitchRequest(t, srv, http.MethodPost, "/api/super/router/engine",
			`{"kind":"antigravity","model":"gemini-3-pro","confirm":true}`)
		close(stopCheck)
		wg.Wait()
		if rec.Code != http.StatusAccepted {
			t.Fatalf("concurrent engine switch status = %d %s, want 202", rec.Code, rec.Body.String())
		}
		waitRouterLaunchDone(t, sp)

		closed, prompts, creates := mock.snapshot()
		sp.mu.Lock()
		h := sp.handover
		overlap := sp.routerOverlappedClosings
		sp.mu.Unlock()
		if closed == 0 || creates == 0 || prompts != 0 || h != nil || overlap != 0 {
			t.Fatalf("concurrent engine switch raced checkHandoverAt: closed=%d creates=%d prompts=%d h=%+v overlap=%d",
				closed, creates, prompts, h, overlap)
		}
		waitRouterFilesSettled(t, sp.dir)
	})

	t.Run("active overlapped launch barrier is respected by writeSettings, engine switch, and checkHandoverAt", func(t *testing.T) {
		t.Parallel()
		sock, mock := newModelSwitchMockHerdr(t, "agy", "idle", "sess-bad")
		srv, sp := newHandoverTestSuper(t)
		srv.herdr = newHerdr(sock, "test-hub", t.TempDir())
		srv.engineLookup = engineTestLookup("agy", "claude")

		sp.mu.Lock()
		sp.st.Settings.RouterKind = "antigravity"
		sp.st.Settings.RouterModel = "bad-model"
		sp.routerLaunch = &routerLaunchConfig{Kind: "agy", Model: "bad-model"}
		sp.routerErr = classifyRouterError("antigravity", "invalid model selection", 0)
		sp.routerOverlappedClosings = 1
		sp.mu.Unlock()

		// 1) writeSettings must not call RestartRouter while overlapped close/launch is active.
		rec := engineSwitchRequest(t, srv, http.MethodPatch, "/api/super/settings", `{"router_model":"gemini-3-pro"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH under overlap = %d %s", rec.Code, rec.Body.String())
		}

		// 2) superSwitchRouterEngine without force must not kill an in-flight overlapped launch.
		sp.mu.Lock()
		sp.routerErr = classifyRouterError("antigravity", "invalid model selection", 0)
		sp.mu.Unlock()
		rec = engineSwitchRequest(t, srv, http.MethodPost, "/api/super/router/engine",
			`{"kind":"claude","model":"claude-sonnet-4-5","confirm":true}`)
		if rec.Code != http.StatusAccepted || decodeEngineBody(t, rec)["mode"] != "queued" {
			t.Fatalf("engine switch under overlap = %d %s, want 202 queued", rec.Code, rec.Body.String())
		}

		// 3) checkHandoverAt must not call RestartRouter while overlapped close/launch is active.
		liveIdle := map[string]liveAgent{
			routerName: {Pane: "w1:p1", Kind: "agy", Status: "idle", Session: "sess-bad"},
		}
		sp.checkHandoverAt(context.Background(), liveIdle, false, time.Now())

		closed, prompts, creates := mock.snapshot()
		if closed != 0 || creates != 0 || prompts != 0 {
			t.Fatalf("active overlap barrier was violated: closed=%d creates=%d prompts=%d", closed, creates, prompts)
		}
		sp.mu.Lock()
		sp.routerOverlappedClosings = 0
		sp.mu.Unlock()
	})
}

func TestLaunchFailedLiveSessionCompatibilityAcrossAllThreePaths(t *testing.T) {
	t.Parallel()

	t.Run("stale launch_failed on live idle session preserves handover across settings, engine switch, and checkHandoverAt", func(t *testing.T) {
		t.Parallel()
		sock, mock := newModelSwitchMockHerdr(t, "agy", "idle", "sess-live")
		srv, sp := newHandoverTestSuper(t)
		srv.herdr = newHerdr(sock, "test-hub", t.TempDir())
		srv.engineLookup = engineTestLookup("agy", "claude")
		sp.routerWakeCh = make(chan struct{}, 1)

		// 1) writeSettings sees live idle pane -> must NOT kill live session.
		sp.mu.Lock()
		sp.st.Settings.RouterKind = "antigravity"
		sp.st.Settings.RouterModel = "old-model"
		sp.routerLaunch = &routerLaunchConfig{Kind: "agy", Model: "old-model"}
		sp.routerErr = classifyRouterError("antigravity", "Collie 启动失败：test stub", 0)
		sp.mu.Unlock()

		rec := engineSwitchRequest(t, srv, http.MethodPatch, "/api/super/settings", `{"router_model":"gemini-3-pro"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH with stale launch_failed = %d %s", rec.Code, rec.Body.String())
		}
		closed, prompts, creates := mock.snapshot()
		if closed != 0 || creates != 0 || prompts != 0 {
			t.Fatalf("stale launch_failed PATCH killed live session: closed=%d creates=%d prompts=%d", closed, creates, prompts)
		}

		// 2) superSwitchRouterEngine same-engine sees live idle pane -> 200 mode=model without restart.
		sp.mu.Lock()
		sp.routerErr = classifyRouterError("antigravity", "Collie 启动失败：test stub", 0)
		sp.mu.Unlock()
		rec = engineSwitchRequest(t, srv, http.MethodPost, "/api/super/router/engine",
			`{"kind":"antigravity","model":"gemini-3-flash","confirm":true}`)
		if rec.Code != http.StatusOK || decodeEngineBody(t, rec)["mode"] != "model" {
			t.Fatalf("stale launch_failed same-engine switch = %d %s, want 200 mode=model", rec.Code, rec.Body.String())
		}
		closed, prompts, creates = mock.snapshot()
		if closed != 0 || creates != 0 || prompts != 0 {
			t.Fatalf("stale launch_failed engine switch killed live session: closed=%d creates=%d prompts=%d", closed, creates, prompts)
		}

		// 3) checkHandoverAt with pending + stale launch_failed on live idle pane -> seamless handover, not direct restart.
		sp.mu.Lock()
		sp.routerErr = classifyRouterError("antigravity", "Collie 启动失败：test stub", 0)
		sp.mu.Unlock()
		liveIdle := map[string]liveAgent{
			routerName: {Pane: "w1:p1", Kind: "agy", Status: "idle", Session: "sess-live"},
		}
		sp.checkHandoverAt(context.Background(), liveIdle, false, time.Now())
		closed, prompts, creates = mock.snapshot()
		sp.mu.Lock()
		h := sp.handover
		sp.mu.Unlock()
		if closed != 0 || creates != 0 || prompts != 1 || h == nil {
			t.Fatalf("stale launch_failed checkHandoverAt should hand over, got closed=%d creates=%d prompts=%d h=%+v", closed, creates, prompts, h)
		}
		waitRouterFilesSettled(t, sp.dir)
	})

	t.Run("real launch_failed with no live pane restarts on settings PATCH and engine switch", func(t *testing.T) {
		t.Parallel()
		sock, mock := newModelSwitchMockHerdr(t, "agy", "idle", "")
		mock.mu.Lock()
		mock.routerAlive = false
		mock.mu.Unlock()

		srv, sp := newHandoverTestSuper(t)
		srv.herdr = newHerdr(sock, "test-hub", t.TempDir())
		srv.engineLookup = engineTestLookup("agy", "claude")

		sp.mu.Lock()
		sp.st.Settings.RouterKind = "antigravity"
		sp.st.Settings.RouterModel = "bad-model"
		sp.routerErr = classifyRouterError("antigravity", "Collie 启动失败：exit status 1", 0)
		sp.mu.Unlock()

		rec := engineSwitchRequest(t, srv, http.MethodPatch, "/api/super/settings", `{"router_model":"gemini-3-pro"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("down launch_failed PATCH = %d %s", rec.Code, rec.Body.String())
		}
		waitRouterLaunchDone(t, sp)
		_, _, creates1 := mock.snapshot()
		if creates1 == 0 {
			t.Fatal("real launch_failed with no live pane must trigger RestartRouter on settings PATCH")
		}

		sp.mu.Lock()
		sp.routerErr = classifyRouterError("antigravity", "Collie 启动失败：exit status 1", 0)
		sp.mu.Unlock()
		rec = engineSwitchRequest(t, srv, http.MethodPost, "/api/super/router/engine",
			`{"kind":"antigravity","model":"gemini-3-flash","confirm":true}`)
		if rec.Code != http.StatusAccepted || decodeEngineBody(t, rec)["mode"] != "restart" {
			t.Fatalf("down launch_failed engine switch = %d %s, want 202 mode=restart", rec.Code, rec.Body.String())
		}
		waitRouterLaunchDone(t, sp)
		_, _, creates2 := mock.snapshot()
		if creates2 <= creates1 {
			t.Fatalf("down launch_failed engine switch must restart router: creates %d->%d", creates1, creates2)
		}
		waitRouterFilesSettled(t, sp.dir)
	})
}

func TestMaybeExecutePendingEngineSwitchFaultRetryAndQuotaArchive(t *testing.T) {
	t.Parallel()

	t.Run("drains queued cross-engine switch during routerRetrying backoff without waiting", func(t *testing.T) {
		t.Parallel()
		sock, mock := newModelSwitchMockHerdr(t, "agy", "idle", "sess-retrying")
		srv, sp := newHandoverTestSuper(t)
		srv.herdr = newHerdr(sock, "test-hub", t.TempDir())
		srv.engineLookup = engineTestLookup("agy", "claude", "codex")
		t.Cleanup(sp.cancelRouterRetry)

		sp.mu.Lock()
		sp.st.Settings.RouterKind = "antigravity"
		sp.st.Settings.RouterModel = "bad-model"
		sp.routerRetries = 1
		sp.scheduleRouterRetryLocked(time.Hour, true)
		sp.pendingEngineSwitch = &pendingEngineSwitch{
			Kind:     "codex",
			Label:    "Codex",
			Model:    "gpt-5.4",
			QueuedAt: time.Now(),
			Seq:      1,
		}
		sp.mu.Unlock()

		liveIdle := map[string]liveAgent{
			routerName: {Pane: "w1:p1", Kind: "agy", Status: "idle", Session: "sess-retrying"},
		}
		if !sp.maybeExecutePendingEngineSwitch(context.Background(), liveIdle, time.Now()) {
			t.Fatal("maybeExecutePendingEngineSwitch must drain queued switch while routerRetrying=true")
		}
		waitRouterLaunchDone(t, sp)

		closed, prompts, creates := mock.snapshot()
		if closed == 0 || creates == 0 || prompts != 0 {
			t.Fatalf("queued retry-state drain expected direct restart: closed=%d creates=%d prompts=%d", closed, creates, prompts)
		}
		sp.mu.Lock()
		gotKind := sp.st.Settings.RouterKind
		gotModel := sp.st.Settings.RouterModel
		retrying := sp.routerRetrying
		ps := sp.pendingEngineSwitch
		sp.mu.Unlock()
		if gotKind != "codex" || gotModel != "gpt-5.4" || retrying || ps != nil {
			t.Fatalf("post-drain state wrong: kind=%q model=%q retrying=%v pending=%+v", gotKind, gotModel, retrying, ps)
		}
		waitRouterFilesSettled(t, sp.dir)
	})

	t.Run("same-engine queued drain on quota error archives old session and restarts", func(t *testing.T) {
		t.Parallel()
		sid := "agy-queued-quota-1"
		sock, mock := newModelSwitchMockHerdr(t, "agy", "idle", sid)
		srv, sp := newHandoverTestSuper(t)
		srv.herdr = newHerdr(sock, "test-hub", t.TempDir())
		srv.engineLookup = engineTestLookup("agy", "claude")

		writeAgyTestTranscript(t, srv.home, sid, []map[string]any{
			{"type": "USER_INPUT", "content": "[collie] 1 new event\n\n#t1 · chat:main · chat · from you\n  帮我总结一下当前进度\n"},
			{"type": "PLANNER_RESPONSE", "content": "已完成接口排查并待切换模型继续执行。"},
		})

		sp.mu.Lock()
		sp.st.Settings.RouterKind = "antigravity"
		sp.st.Settings.RouterModel = "old-agy-model"
		sp.routerErr = classifyRouterError("antigravity", "usage limit reached", 0)
		sp.pendingEngineSwitch = &pendingEngineSwitch{
			Kind:     "antigravity",
			Label:    "Antigravity",
			Model:    "gemini-3-pro",
			QueuedAt: time.Now(),
			Seq:      1,
		}
		sp.mu.Unlock()

		liveIdle := map[string]liveAgent{
			routerName: {Pane: "w1:p1", Kind: "agy", Status: "idle", Session: sid},
		}
		if !sp.maybeExecutePendingEngineSwitch(context.Background(), liveIdle, time.Now()) {
			t.Fatal("same-engine queued drain on quota error returned false")
		}
		waitRouterLaunchDone(t, sp)

		closed, prompts, creates := mock.snapshot()
		if closed == 0 || creates == 0 || prompts != 0 {
			t.Fatalf("same-engine quota drain expected direct restart: closed=%d creates=%d prompts=%d", closed, creates, prompts)
		}
		start := sp.sessionStart()
		if !strings.Contains(start, coldSwitchTailStartMarker) || !strings.Contains(start, "已完成接口排查并待切换模型继续执行") {
			t.Fatalf("same-engine quota drain missed old session archival in sessionStart:\n%s", start)
		}
		waitRouterFilesSettled(t, sp.dir)
	})
}

func TestActiveRetryTurnNotInterruptedByResidualRouterRetries(t *testing.T) {
	t.Parallel()

	t.Run("in-flight retry turn (routerRetries>0, !routerRetrying, routerAskedAt!=0) is never killed", func(t *testing.T) {
		t.Parallel()
		sock, mock := newModelSwitchMockHerdr(t, "agy", "working", "sess-active-retry")
		srv, sp := newHandoverTestSuper(t)
		srv.herdr = newHerdr(sock, "test-hub", t.TempDir())
		srv.engineLookup = engineTestLookup("agy", "claude", "codex")

		sp.mu.Lock()
		sp.st.Settings.RouterKind = "antigravity"
		sp.st.Settings.RouterModel = "model-a"
		sp.routerLaunch = &routerLaunchConfig{Kind: "agy", Model: "model-a"}
		sp.routerRetries = 1
		sp.routerRetrying = false
		sp.routerAskedAt = time.Now()
		inFault := sp.routerInFaultOrRetryLocked()
		sp.mu.Unlock()
		if inFault {
			t.Fatal("active retry turn (routerAskedAt != 0, !routerRetrying) must not classify as faulted")
		}

		// 1) PATCH settings must keep pending without calling RestartRouter.
		rec := engineSwitchRequest(t, srv, http.MethodPatch, "/api/super/settings", `{"router_model":"model-b"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("PATCH during active retry turn = %d %s", rec.Code, rec.Body.String())
		}
		closed, prompts, creates := mock.snapshot()
		if closed != 0 || creates != 0 || prompts != 0 {
			t.Fatalf("PATCH during active retry turn must not kill turn: closed=%d creates=%d prompts=%d", closed, creates, prompts)
		}

		// 2) POST /api/super/router/engine without force must queue rather than killing the live turn.
		sp.mu.Lock()
		sp.routerRetries = 1
		sp.routerRetrying = false
		sp.routerAskedAt = time.Now()
		sp.mu.Unlock()
		rec = engineSwitchRequest(t, srv, http.MethodPost, "/api/super/router/engine",
			`{"kind":"codex","model":"gpt-5.4","confirm":true}`)
		if rec.Code != http.StatusAccepted || decodeEngineBody(t, rec)["mode"] != "queued" {
			t.Fatalf("engine switch during active retry turn = %d %s, want 202 queued", rec.Code, rec.Body.String())
		}
		sp.cancelPendingEngineSwitch()

		// 3) checkHandoverAt with pending config + active retry turn must not interrupt.
		liveWorking := map[string]liveAgent{
			routerName: {Pane: "w1:p1", Kind: "agy", Status: "working", Session: "sess-active-retry"},
		}
		sp.checkHandoverAt(context.Background(), liveWorking, false, time.Now())

		// 4) Even with routerErr set, checkHandoverAt must not kill a non-dead, non-retrying in-flight delivery/turn.
		sp.mu.Lock()
		sp.routerErr = classifyRouterError("antigravity", "invalid model selection", 0)
		sp.routerDelivering = map[string]bool{"t-in-flight": true}
		sp.mu.Unlock()
		liveIdle := map[string]liveAgent{
			routerName: {Pane: "w1:p1", Kind: "agy", Status: "idle", Session: "sess-active-retry"},
		}
		sp.checkHandoverAt(context.Background(), liveIdle, false, time.Now())

		closed, prompts, creates = mock.snapshot()
		if closed != 0 || creates != 0 || prompts != 0 {
			t.Fatalf("active retry/in-flight turn was interrupted: closed=%d creates=%d prompts=%d", closed, creates, prompts)
		}
	})

	t.Run("recordRouterDeliveryLocked resets routerRetries when a fresh human turn takes over during backoff", func(t *testing.T) {
		t.Parallel()
		_, sp := newHandoverTestSuper(t)
		t.Cleanup(sp.cancelRouterRetry)

		sp.mu.Lock()
		sp.routerRetries = 2
		sp.scheduleRouterRetryLocked(time.Hour, true)
		trig := sp.ingestLocked("chat", mainThread, "you", "继续排查", "", "", "e-human-1")
		sp.recordRouterDeliveryLocked(
			[]*Trigger{trig},
			&routerDeliveryAttempt{
				At:       time.Now(),
				Triggers: []string{trig.ID},
				PaneID:   "w1:p1",
				Session:  "sess-1",
				NewTurn:  true,
			},
			sp.messageHistoryLocked(),
		)
		retries := sp.routerRetries
		retrying := sp.routerRetrying
		asked := sp.routerAskedAt
		inFault := sp.routerInFaultOrRetryLocked()
		sp.mu.Unlock()

		if retries != 0 || retrying || asked.IsZero() || inFault {
			t.Fatalf("after fresh human delivery: retries=%d retrying=%v askedZero=%v inFault=%v, want 0/false/false/false",
				retries, retrying, asked.IsZero(), inFault)
		}
	})
}
