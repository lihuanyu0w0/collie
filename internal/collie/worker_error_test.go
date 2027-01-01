package collie

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type workerErrMockPane struct {
	name    string
	paneID  string
	wsID    string
	kind    string
	status  string
	cwd     string
	screen  string
	session string
}

type workerErrSentKey struct {
	paneID string
	key    string
}

type workerErrMockHerdr struct {
	mu       sync.Mutex
	panes    []workerErrMockPane
	prompts  []struct{ target, text string }
	onPrompt func(target, text string)
	closedWS []string
	sentKeys []workerErrSentKey
}

func (m *workerErrMockHerdr) conn() *herdrConn {
	return &herdrConn{
		dial: func(ctx context.Context) (net.Conn, error) {
			c1, c2 := net.Pipe()
			go func() {
				defer c2.Close()
				line, err := bufio.NewReader(c2).ReadBytes('\n')
				if err != nil {
					return
				}
				var req struct {
					ID     string         `json:"id"`
					Method string         `json:"method"`
					Params map[string]any `json:"params"`
				}
				_ = json.Unmarshal(line, &req)
				res, herr := m.handle(req.Method, req.Params)
				env := map[string]any{"id": req.ID}
				if herr != nil {
					if he, ok := herr.(*HerdrError); ok {
						env["error"] = he
					} else {
						return
					}
				} else {
					env["result"] = res
				}
				b, _ := json.Marshal(env)
				_, _ = c2.Write(append(b, '\n'))
			}()
			return c1, nil
		},
	}
}

func (m *workerErrMockHerdr) handle(method string, params map[string]any) (any, error) {
	m.mu.Lock()
	switch method {
	case "workspace.list":
		wss := make([]map[string]any, 0, len(m.panes))
		for i, p := range m.panes {
			wss = append(wss, map[string]any{"workspace_id": p.wsID, "label": p.name, "number": i + 1})
		}
		m.mu.Unlock()
		return map[string]any{"workspaces": wss}, nil
	case "agent.list":
		as := make([]map[string]any, 0, len(m.panes))
		for _, p := range m.panes {
			entry := map[string]any{
				"name":              p.name,
				"pane_id":           p.paneID,
				"workspace_id":      p.wsID,
				"agent":             p.kind,
				"agent_status":      p.status,
				"cwd":               p.cwd,
				"interactive_ready": true,
			}
			if p.session != "" {
				entry["agent_session"] = map[string]any{"kind": "id", "value": p.session}
			}
			as = append(as, entry)
		}
		m.mu.Unlock()
		return map[string]any{"agents": as}, nil
	case "pane.list":
		ps := make([]map[string]any, 0, len(m.panes))
		for _, p := range m.panes {
			ps = append(ps, map[string]any{
				"pane_id":      p.paneID,
				"workspace_id": p.wsID,
				"agent":        p.kind,
				"agent_status": p.status,
				"cwd":          p.cwd,
			})
		}
		m.mu.Unlock()
		return map[string]any{"panes": ps}, nil
	case "agent.get":
		target, _ := params["target"].(string)
		for _, p := range m.panes {
			if p.name == target || p.paneID == target {
				res := map[string]any{
					"agent": map[string]any{
						"agent":        p.kind,
						"agent_status": p.status,
						"cwd":          p.cwd,
					},
				}
				m.mu.Unlock()
				return res, nil
			}
		}
		m.mu.Unlock()
		return nil, &HerdrError{Code: "not_found", Message: "agent not found"}
	case "pane.read":
		pid, _ := params["pane_id"].(string)
		for _, p := range m.panes {
			if p.paneID == pid {
				txt := p.screen
				m.mu.Unlock()
				return map[string]any{"read": map[string]any{"text": txt, "revision": 1}}, nil
			}
		}
		m.mu.Unlock()
		return nil, &HerdrError{Code: "pane_not_found", Message: "pane not found"}
	case "agent.prompt":
		target, _ := params["target"].(string)
		text, _ := params["text"].(string)
		m.prompts = append(m.prompts, struct{ target, text string }{target: target, text: text})
		cb := m.onPrompt
		m.mu.Unlock()
		if cb != nil {
			cb(target, text)
		}
		return map[string]any{"ok": true}, nil
	case "pane.send_keys":
		pid, _ := params["pane_id"].(string)
		switch keys := params["keys"].(type) {
		case []any:
			for _, k := range keys {
				if s, ok := k.(string); ok {
					m.sentKeys = append(m.sentKeys, workerErrSentKey{paneID: pid, key: s})
				}
			}
		case []string:
			for _, k := range keys {
				m.sentKeys = append(m.sentKeys, workerErrSentKey{paneID: pid, key: k})
			}
		case string:
			m.sentKeys = append(m.sentKeys, workerErrSentKey{paneID: pid, key: keys})
		}
		m.mu.Unlock()
		return map[string]any{"ok": true}, nil
	case "workspace.close":
		ws, _ := params["workspace_id"].(string)
		m.closedWS = append(m.closedWS, ws)
		m.mu.Unlock()
		return map[string]any{"ok": true}, nil
	default:
		m.mu.Unlock()
		return map[string]any{"ok": true}, nil
	}
}

func (m *workerErrMockHerdr) setPane(name, status, screen string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.panes {
		if m.panes[i].name == name {
			m.panes[i].status = status
			m.panes[i].screen = screen
			return
		}
	}
}

func (m *workerErrMockHerdr) promptCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.prompts)
}

func (m *workerErrMockHerdr) lastPrompt() (string, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.prompts) == 0 {
		return "", ""
	}
	p := m.prompts[len(m.prompts)-1]
	return p.target, p.text
}

func (m *workerErrMockHerdr) closedWorkspaces() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.closedWS...)
}

func (m *workerErrMockHerdr) sentKeyLog() []workerErrSentKey {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]workerErrSentKey(nil), m.sentKeys...)
}

// Worker fixtures drive ticks without scheduling work from the wall clock.
func disableRoutinesForTest(settings *Settings) {
	settings.MorningBrief = nil
	settings.WeeklyReview = nil
	settings.StaleFollow = nil
	settings.ProactiveCheckin = nil
}

func newWorkerErrTestEnv(t *testing.T, panes []workerErrMockPane) (*Server, *Super, *workerErrMockHerdr) {
	t.Helper()
	home := t.TempDir()
	db, err := openDB(filepath.Join(home, "herd.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	mock := &workerErrMockHerdr{panes: panes}
	h := newHerdr(filepath.Join(home, "unused.sock"), "test-host", home)
	h.local.conn = mock.conn()
	s := &Server{herdr: h, home: home}
	st := defaultState(home)
	st.Settings.WorkerIdleGCMinutes = -1
	st.Settings.StallMinutes = 0
	disableRoutinesForTest(&st.Settings)
	sp := &Super{
		s:    s,
		db:   db,
		dir:  home,
		st:   st,
		subs: map[chan struct{}]bool{},
		routerRuntime: routerRuntime{
			routerLaunching: true, // keep router triggers queued without spawning a real router binary
		},
		deliveryQueue: deliveryQueue{
			routerDebounceDisabled: true, // unit tests in this fixture drive synchronous tick() steps directly
			sayDedup:               map[string]sayReceipt{},
		},
		workerRuntime: workerRuntime{
			lastScreen:                map[string]screenMark{},
			transcripts:               map[string]*transcript{},
			noAgent:                   map[string]time.Time{},
			workerRetryWaits:          []time.Duration{25 * time.Millisecond, 40 * time.Millisecond},
			workerRateLimitRetryWaits: []time.Duration{30 * time.Millisecond, 45 * time.Millisecond, 60 * time.Millisecond},
			workerFastSettleDelay:     20 * time.Millisecond,
		},
	}
	s.sup = sp
	t.Cleanup(func() {
		sp.waitMemorySnapshots(context.Background())
		sp.cancelAllWorkerRetries()
		history.Lock()
		kept := make([]*Ended, 0, len(history.list))
		for _, e := range history.list {
			if e != nil && strings.HasPrefix(e.Cwd, home) {
				continue
			}
			kept = append(kept, e)
		}
		history.list = kept
		history.Unlock()
	})
	return s, sp, mock
}

func waitUntil(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestWorkerAPIErrorDetectionAndClassification(t *testing.T) {
	t.Parallel()

	retryableCases := []struct {
		name    string
		summary string
		screen  string
	}{
		{"claude 502 screen", "Checking files", "⏺ Checking files\n⎿  API Error: 502 {\"error\":{\"message\":\"Bad Gateway\"}}\n❯ "},
		{"summary 502", "API Error: 502 Bad Gateway", ""},
		{"summary 503", "⚠ API Error: 503 Service Unavailable", ""},
		{"summary 504", "API Error: 504 Gateway Timeout", ""},
		{"summary 429", "■ stream error: unexpected status 429 Too Many Requests", ""},
		{"upstream stream error", "⚠ upstream stream error: unexpected EOF", ""},
		{"overloaded", "⎿  API Error: 529 overloaded", ""},
		{"rate limit", "Error: rate limit exceeded, please retry later", ""},
		{"service unavailable", "Error: service unavailable", ""},
		{"connection reset", "⚠ Error: connection reset by peer", ""},
	}
	for _, tc := range retryableCases {
		t.Run("retryable/"+tc.name, func(t *testing.T) {
			msg := workerSummaryError(tc.summary)
			if msg == "" {
				msg = agentStopLine(tc.screen, tc.summary)
			}
			if msg == "" {
				t.Fatalf("expected API error match for summary=%q screen=%q", tc.summary, tc.screen)
			}
			cls := classifyWorkerAPIError(msg)
			if cls.Message == "" || !cls.Retryable {
				t.Fatalf("classifyWorkerAPIError(%q) = %+v, want retryable=true", msg, cls)
			}
		})
	}

	nonRetryableCases := []struct {
		name    string
		summary string
		screen  string
	}{
		{"401 unauthorized", "API Error: 401 Unauthorized", ""},
		{"403 forbidden", "API Error: 403 Forbidden", ""},
		{"invalid model", "Error: invalid model \"unknown-v9\"", ""},
		{"model not found", "⚠ Error: Model not found: provider/missing", ""},
		{"failed precondition", "⚠ FAILED_PRECONDITION: request precondition not met", ""},
		{"invalid api key", "⚠ Warning: The provided API key is invalid.", ""},
		{"usage limit screen", "Working on task", "⏺ Working on task\n  ⎿  You've hit your usage limit · resets 5am\n> "},
		{"credit balance", "⚠ Credit balance is too low", ""},
		{"claude login time limit summary", "Login reached its time limit · Please run /login", ""},
		{"claude login time limit only", "Login reached its time limit", ""},
		{"claude login time limit bullet summary", "⏺ Login reached its time limit · Please run /login", ""},
		{"claude login time limit screen", "", "⏺ Login reached its time limit · Please run /login\n❯ "},
		{"claude login time limit subline screen", "Reading config", "⏺ Reading config\n  ⎿  Login reached its time limit · Please run /login\n❯ "},
		{"claude slash login summary", "Please run /login", ""},
		{"claude not logged in slash login", "Not logged in · Please run /login", ""},
		{"claude oauth expired slash login", "OAuth token has expired · Please run /login", ""},
		{"run slash login to authenticate", "Run /login to authenticate", ""},
		{"zh login timeout", "登录超时，请重新登录", ""},
	}
	for _, tc := range nonRetryableCases {
		t.Run("non-retryable/"+tc.name, func(t *testing.T) {
			msg := workerSummaryError(tc.summary)
			if msg == "" {
				msg = agentStopLine(tc.screen, tc.summary)
			}
			if msg == "" {
				t.Fatalf("expected API error match for summary=%q screen=%q", tc.summary, tc.screen)
			}
			cls := classifyWorkerAPIError(msg)
			if cls.Message == "" || cls.Retryable {
				t.Fatalf("classifyWorkerAPIError(%q) = %+v, want retryable=false", msg, cls)
			}
		})
	}

	falsePositiveCases := []struct {
		name    string
		summary string
		screen  string
	}{
		{"prose mentioning 502", "我修复了 API Error: 502 被误标成已完成的问题，单测全部通过。", "⏺ 我修复了 API Error: 502 被误标成已完成的问题，单测全部通过。\n❯ "},
		{"prose mentioning rate limit", "加了 rate limit 中间件，测试通过", "⏺ 加了 rate limit 中间件，测试通过\n> "},
		{"prose mentioning 401/403", "Fixed 401/403 auth handling and added unit tests.", "⏺ Fixed 401/403 auth handling and added unit tests.\n❯ "},
		{"tool ENOENT then clean reply", "改好了", "  ⎿  Error: ENOENT no such file\n⏺ 改好了\n> "},
		{"old 502 before retry prompt then clean reply", "全部测试已通过。", "⎿  API Error: 502 Bad Gateway\n❯ " + workerRetryPrompt + "\n⏺ 全部测试已通过。\n❯ "},
		{
			"codex tool JSON error with third-party API error",
			"",
			"• Ran cli-tool query --dry-run\n  └ {\"status\":\"error\",\"data\":null,\"error\":{\"message\":\"Remote API error: missing cluster or queue name\"}}\n› ",
		},
		{
			"orphaned codex tree JSON error line",
			"  └ {\"status\":\"error\",\"data\":null,\"error\":{\"message\":\"Remote API error: missing cluster or queue name\"}}",
			"  └ {\"status\":\"error\",\"data\":null,\"error\":{\"message\":\"Remote API error: missing cluster or queue name\"}}\n› ",
		},
		{
			"orphaned codex tree JSON with 401 unauthorized",
			"",
			"  └ {\"status\":\"error\",\"code\":401,\"error\":\"401 Unauthorized\"}\n› ",
		},
		{
			"codex multiline pipe tool output with rate limit and 502",
			"",
			"• Ran curl -sS https://api.example.com/v1/jobs\n  │ HTTP/1.1 502 Bad Gateway\n  │ \"error\": \"rate limit exceeded\"\n  └ exit code 1\n› ",
		},
		{
			"claude bash tool JSON error output",
			"",
			"⏺ Bash(cli-tool query --dry-run)\n  ⎿  {\"status\":\"error\",\"data\":null,\"error\":{\"message\":\"Service API error: 500\"}}\n❯ ",
		},
		{
			"claude bash tool plain HTTP error output",
			"",
			"⏺ Bash(curl -i https://api.example.com/v1/jobs)\n  ⎿  API Error: 502 Bad Gateway\n❯ ",
		},
		{
			"bare JSON tool stdout without tree prefix",
			"{\"status\":\"error\",\"data\":null,\"error\":{\"message\":\"Service API error: missing parameter\"}}",
			"{\"status\":\"error\",\"data\":null,\"error\":{\"message\":\"Service API error: missing parameter\"}}\n› ",
		},
		{
			"claude sub-line curl error without agent prefix",
			"",
			"  ⎿  curl: (22) The requested URL returned error: 502 Bad Gateway\n❯ ",
		},
		{
			"prose mentioning login time limit and /login",
			"Fixed handling for \"Login reached its time limit · Please run /login\" and added unit tests.",
			"⏺ Fixed handling for \"Login reached its time limit · Please run /login\" and added unit tests.\n❯ ",
		},
		{
			"zh prose mentioning /login and login timeout",
			"已修复 Claude 遇到 /login 或 Login reached its time limit 时误判为已完成的问题，单测全部通过。",
			"⏺ 已修复 Claude 遇到 /login 或 Login reached its time limit 时误判为已完成的问题，单测全部通过。\n❯ ",
		},
		{
			"claude bash tool output containing /login test fixture",
			"",
			"⏺ Bash(go test ./...)\n  ⎿  Login reached its time limit · Please run /login\n❯ ",
		},
	}
	for _, tc := range falsePositiveCases {
		t.Run("non-error/"+tc.name, func(t *testing.T) {
			if got := workerSummaryError(tc.summary); got != "" {
				t.Fatalf("workerSummaryError(%q) = %q, want empty", tc.summary, got)
			}
			if got := agentStopLine(tc.screen, tc.summary); got != "" {
				t.Fatalf("agentStopLine(%q, %q) = %q, want empty", tc.screen, tc.summary, got)
			}
		})
	}

	// Genuine model API errors appearing AFTER a tool call must still be caught.
	afterToolCases := []struct {
		name      string
		screen    string
		retryable bool
	}{
		{
			"claude 502 after tool output",
			"⏺ Bash(echo ok)\n  ⎿  ok\n  ⎿  API Error: 502 Bad Gateway\n❯ ",
			true,
		},
		{
			"codex 429 stream error after tool JSON error",
			"• Ran cli-tool\n  └ {\"status\":\"error\",\"data\":null,\"error\":{\"message\":\"Remote API error: missing queue\"}}\n■ stream error: unexpected status 429 Too Many Requests\n› ",
			true,
		},
		{
			"codex 401 after tool output",
			"• Ran cli-tool\n  └ {\"ok\":true}\nAPI Error: 401 Unauthorized\n› ",
			false,
		},
	}
	for _, tc := range afterToolCases {
		t.Run("after-tool/"+tc.name, func(t *testing.T) {
			msg := agentStopLine(tc.screen, "")
			if msg == "" {
				t.Fatalf("agentStopLine(%q) = empty, want model API error", tc.screen)
			}
			cls := classifyWorkerAPIError(msg)
			if cls.Retryable != tc.retryable {
				t.Fatalf("classifyWorkerAPIError(%q).Retryable = %v, want %v", msg, cls.Retryable, tc.retryable)
			}
		})
	}
}

func TestWorkerAutoRetryRecoversAfterTwoRetries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
		{name: "wk-recover", paneID: "w1:p1", wsID: "w1", kind: "claude", status: "working", cwd: "/tmp", screen: "Working..."},
	})
	sp.st.Workers["wk-recover"] = &Worker{
		Name: "wk-recover", Kind: "claude", Cwd: "/tmp", Task: "fix parser",
		Thread: mainThread, PaneID: "w1:p1", WorkspaceID: "w1",
		CreatedBy: routerName, CreatedAt: time.Now().Add(-time.Minute), Status: "working",
	}

	// Turn 1 hits transient 502 -> enters retrying (attempt 1/2), never "done", 0 router triggers.
	mock.setPane("wk-recover", "done", "⏺ Reading file\n⎿  API Error: 502 Bad Gateway\n❯ ")
	sp.tick(ctx)

	sp.mu.Lock()
	w := sp.st.Workers["wk-recover"]
	if w.Status != "retrying" || w.RetryCount != 1 || !strings.Contains(w.LastError, "502") {
		t.Fatalf("after 1st 502: status=%q retry=%d last_error=%q", w.Status, w.RetryCount, w.LastError)
	}
	if len(sp.st.Triggers) != 0 {
		t.Fatalf("expected 0 router triggers during retry backoff, got %d", len(sp.st.Triggers))
	}
	sp.mu.Unlock()

	// Subsequent ticks while herdr still reports "done" must preserve "retrying" and /api/state must overlay it.
	sp.tick(ctx)
	st := s.state(ctx)
	if len(st.Agents) != 1 || st.Agents[0].Status != "retrying" || !strings.Contains(st.Agents[0].LastError, "502") {
		t.Fatalf("/api/state during retry = %+v, want status=retrying with 502 last_error", st.Agents)
	}

	// Wait for retry #1 prompt.
	waitUntil(t, 2*time.Second, "retry #1 prompt", func() bool { return mock.promptCount() == 1 })
	tgt, promptTxt := mock.lastPrompt()
	if (tgt != "wk-recover" && tgt != "w1:p1") || !strings.Contains(promptTxt, workerRetryMark) {
		t.Fatalf("retry #1 prompt = (%q, %q)", tgt, promptTxt)
	}

	// Retry #1 starts working, then hits transient 429 -> enters retrying (attempt 2/2).
	mock.setPane("wk-recover", "working", "❯ "+workerRetryPrompt+"\nThinking...")
	sp.tick(ctx)
	sp.mu.Lock()
	if w.Status != "working" || w.RetryCount != 1 {
		t.Fatalf("during retry #1 work: status=%q retry=%d, want working/1", w.Status, w.RetryCount)
	}
	sp.mu.Unlock()

	mock.setPane("wk-recover", "idle", "❯ "+workerRetryPrompt+"\n■ stream error: unexpected status 429 Too Many Requests\n❯ ")
	sp.tick(ctx)
	sp.mu.Lock()
	if w.Status != "retrying" || w.RetryCount != 2 || !strings.Contains(w.LastError, "429") {
		t.Fatalf("after 2nd transient error: status=%q retry=%d last_error=%q", w.Status, w.RetryCount, w.LastError)
	}
	if len(sp.st.Triggers) != 0 {
		t.Fatalf("expected 0 router triggers before retry #2 completes, got %d", len(sp.st.Triggers))
	}
	sp.mu.Unlock()

	// Wait for retry #2 prompt, then succeed cleanly with non-error output.
	waitUntil(t, 2*time.Second, "retry #2 prompt", func() bool { return mock.promptCount() == 2 })
	mock.setPane("wk-recover", "working", "❯ "+workerRetryPrompt+"\nRunning tests...")
	sp.tick(ctx)
	mock.setPane("wk-recover", "done", "■ stream error: unexpected status 429 Too Many Requests\n❯ "+workerRetryPrompt+"\n⏺ All 14 unit tests passed.\n❯ ")
	sp.tick(ctx)

	sp.mu.Lock()
	defer sp.mu.Unlock()
	if w.Status != "done" || w.RetryCount != 0 || w.LastError != "" {
		t.Fatalf("after recovery: status=%q retry=%d last_error=%q, want done/0/empty", w.Status, w.RetryCount, w.LastError)
	}
	if len(sp.st.Triggers) != 1 || !strings.Contains(sp.st.Triggers[0].Text, "finished a turn") {
		t.Fatalf("expected 1 normal turn-finished trigger, got %+v", sp.st.Triggers)
	}
	for _, e := range sp.st.Entries {
		if e.Tone == "error" {
			t.Fatalf("unexpected error timeline entry after recovery: %+v", e)
		}
	}
}

func TestWorkerAutoRetryExhaustedMarksErrorAndNotifiesRouter(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
		{name: "wk-exhaust", paneID: "w2:p1", wsID: "w2", kind: "codex", status: "working", cwd: "/tmp", screen: "Working..."},
	})
	sp.st.Workers["wk-exhaust"] = &Worker{
		Name: "wk-exhaust", Kind: "codex", Cwd: "/tmp", Task: "run audit",
		Thread: mainThread, PaneID: "w2:p1", WorkspaceID: "w2",
		CreatedBy: routerName, CreatedAt: time.Now().Add(-time.Minute), Status: "working",
	}

	// Failure #0 (502) -> retry #1.
	mock.setPane("wk-exhaust", "done", "■ stream error: unexpected status 502 Bad Gateway\n❯ ")
	sp.tick(ctx)
	waitUntil(t, 2*time.Second, "retry #1", func() bool { return mock.promptCount() == 1 })

	// Retry #1 works and fails (503) -> retry #2.
	mock.setPane("wk-exhaust", "working", "❯ "+workerRetryPrompt+"\n...")
	sp.tick(ctx)
	mock.setPane("wk-exhaust", "done", "❯ "+workerRetryPrompt+"\nAPI Error: 503 Service Unavailable\n❯ ")
	sp.tick(ctx)
	waitUntil(t, 2*time.Second, "retry #2", func() bool { return mock.promptCount() == 2 })

	// Retry #2 works and fails (504) -> exhausted, must become explicit "error" and notify router.
	mock.setPane("wk-exhaust", "working", "❯ "+workerRetryPrompt+"\n...")
	sp.tick(ctx)
	mock.setPane("wk-exhaust", "done", "❯ "+workerRetryPrompt+"\nAPI Error: 504 Gateway Timeout\n❯ ")
	sp.tick(ctx)

	// Wait a bit longer than another backoff interval to ensure NO 3rd retry is scheduled.
	time.Sleep(80 * time.Millisecond)
	if got := mock.promptCount(); got != 2 {
		t.Fatalf("expected exactly 2 retries (no loop), got %d", got)
	}

	// Repeated ticks with herdr reporting "done" or "idle" must NEVER clear "error".
	sp.tick(ctx)
	mock.setPane("wk-exhaust", "idle", "❯ "+workerRetryPrompt+"\nAPI Error: 504 Gateway Timeout\n❯ ")
	sp.tick(ctx)

	sp.mu.Lock()
	w := sp.st.Workers["wk-exhaust"]
	if w.Status != "error" || w.RetryCount != 2 || !strings.Contains(w.LastError, "504") {
		t.Fatalf("after exhaustion: status=%q retry=%d last_error=%q", w.Status, w.RetryCount, w.LastError)
	}
	if len(sp.st.Triggers) != 1 {
		t.Fatalf("expected 1 router error trigger, got %d: %+v", len(sp.st.Triggers), sp.st.Triggers)
	}
	trigText := sp.st.Triggers[0].Text
	if !strings.Contains(trigText, "stopped on an error") || !strings.Contains(trigText, "504") || !strings.Contains(trigText, "after 2 automatic retries") {
		t.Fatalf("unexpected router trigger text: %q", trigText)
	}
	for _, e := range sp.st.Entries {
		if e.Tone == "error" && e.Ref == "wk-exhaust" {
			t.Fatalf("worker API error must not inject raw error red card into chat:main entries, got: %+v", e)
		}
	}
	if len(sp.notifyBuf) != 0 {
		t.Fatalf("worker API error must not push raw error card to outbox notifyBuf, got: %+v", sp.notifyBuf)
	}
	sp.mu.Unlock()

	// Both /api/state and /api/super must surface status="error" and last_error.
	st := s.state(ctx)
	if len(st.Agents) != 1 || st.Agents[0].Status != "error" || !strings.Contains(st.Agents[0].LastError, "504") {
		t.Fatalf("/api/state = %+v, want error with 504", st.Agents)
	}
	sv := s.superState(ctx)
	if len(sv.Workers) != 1 || sv.Workers[0].Status != "error" || !strings.Contains(sv.Workers[0].LastError, "504") {
		t.Fatalf("/api/super workers = %+v, want error with 504", sv.Workers)
	}
}

func TestWorkerNonRetryableErrorMarksErrorImmediatelyWithoutRetry(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		screen    string
		want      string
		isCLIAuth bool
	}{
		{"401 unauthorized", "⎿  API Error: 401 Unauthorized\n❯ ", "401", false},
		{"403 forbidden", "⎿  API Error: 403 Forbidden\n❯ ", "403", false},
		{"invalid model", "⚠ Error: invalid model \"nonexistent-v9\"\n❯ ", "invalid model", false},
		{"failed precondition", "⚠ FAILED_PRECONDITION: request precondition not met\n❯ ", "FAILED_PRECONDITION", false},
		{"claude login time limit with /login", "Login reached its time limit · Please run /login\n❯ ", "Login reached its time limit", true},
		{"claude login time limit standalone", "Login reached its time limit\n❯ ", "Login reached its time limit", true},
		{"claude slash login prompt", "Not logged in · Please run /login\n❯ ", "/login", true},
		{"claude bare slash login", "Please run /login\n❯ ", "/login", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			s, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
				{name: "wk-perm", paneID: "w3:p1", wsID: "w3", kind: "claude", status: "working", cwd: "/tmp", screen: "Working..."},
			})
			sp.st.Workers["wk-perm"] = &Worker{
				Name: "wk-perm", Kind: "claude", Cwd: "/tmp", Task: "check api",
				Thread: mainThread, PaneID: "w3:p1", WorkspaceID: "w3",
				CreatedBy: routerName, CreatedAt: time.Now().Add(-time.Minute), Status: "working",
			}

			mock.setPane("wk-perm", "done", tc.screen)
			sp.tick(ctx)
			time.Sleep(60 * time.Millisecond)

			if got := mock.promptCount(); got != 0 {
				t.Fatalf("non-retryable error %q triggered %d retries, want 0", tc.name, got)
			}
			sp.mu.Lock()
			w := sp.st.Workers["wk-perm"]
			status, retryCnt, lastErr := w.Status, w.RetryCount, w.LastError
			trigs := append([]*Trigger(nil), sp.st.Triggers...)
			sp.mu.Unlock()
			if status != "error" || retryCnt != 0 || !strings.Contains(lastErr, tc.want) {
				t.Fatalf("worker state = (status=%q retry=%d last_error=%q), want error/0/%q", status, retryCnt, lastErr, tc.want)
			}
			if len(trigs) != 1 {
				t.Fatalf("expected 1 immediate router trigger, got %+v", trigs)
			}
			if tc.isCLIAuth {
				if !strings.Contains(trigs[0].Text, "rule=") || !strings.Contains(trigs[0].Text, "kind=claude") || !strings.Contains(trigs[0].Text, "claude auth login") {
					t.Fatalf("CLI auth trigger must use sanitized rule/kind summary: %q", trigs[0].Text)
				}
				if strings.Contains(trigs[0].Text, tc.want) {
					t.Fatalf("CLI auth trigger must not echo raw login banner %q: %q", tc.want, trigs[0].Text)
				}
			} else if !strings.Contains(trigs[0].Text, tc.want) {
				t.Fatalf("expected immediate router trigger containing %q, got %+v", tc.want, trigs)
			}

			st := s.state(ctx)
			if len(st.Agents) != 1 || st.Agents[0].Status != "error" {
				t.Fatalf("/api/state = %+v, want status=error", st.Agents)
			}
		})
	}
}

func TestWorkerNormalReportRemainsDone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
		{name: "wk-ok", paneID: "w4:p1", wsID: "w4", kind: "claude", status: "working", cwd: "/tmp", screen: "Working..."},
	})
	sp.st.Workers["wk-ok"] = &Worker{
		Name: "wk-ok", Kind: "claude", Cwd: "/tmp", Task: "fix 502 retry handling",
		Thread: mainThread, PaneID: "w4:p1", WorkspaceID: "w4",
		CreatedBy: routerName, CreatedAt: time.Now().Add(-time.Minute), Status: "working",
	}

	// Worker calls `collie report` cleanly, then settles to "done" even though
	// its screen discusses 502/429 test output inside a tool block before its
	// closing reply.
	if err := sp.Report("wk-ok", "Fixed 502 and 429 retry handling; all tests passed."); err != nil {
		t.Fatalf("Report: %v", err)
	}
	mock.setPane("wk-ok", "done", strings.Join([]string{
		"⏺ Bash(go test ./...)",
		"  ⎿ PASS TestWorker502",
		"    API Error: 502 mock",
		"● Fixed 502 and 429 retry handling; all tests passed.",
		"❯ ",
	}, "\n"))
	sp.tick(ctx)

	sp.mu.Lock()
	w := sp.st.Workers["wk-ok"]
	wStatus, wRetry, wErr := w.Status, w.RetryCount, w.LastError
	var errEntries []*Entry
	for _, e := range sp.st.Entries {
		if e.Tone == "error" {
			errEntries = append(errEntries, e)
		}
	}
	sp.mu.Unlock()
	if wStatus != "done" || wErr != "" || wRetry != 0 {
		t.Fatalf("reported worker = (status=%q retry=%d last_error=%q), want done/0/empty", wStatus, wRetry, wErr)
	}
	if len(errEntries) > 0 {
		t.Fatalf("unexpected error entry after normal report: %+v", errEntries)
	}

	if mock.promptCount() != 0 {
		t.Fatalf("reported worker triggered %d retries, want 0", mock.promptCount())
	}
	st := s.state(ctx)
	if len(st.Agents) != 1 || st.Agents[0].Status != "done" {
		t.Fatalf("/api/state = %+v, want status=done", st.Agents)
	}
}

func TestWorkerToolJSONErrorDoesNotMarkWorkerFailedOrEmitMainChatCard(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
		{name: "wk-codex-tool", paneID: "w5:p1", wsID: "w5", kind: "codex", status: "working", cwd: "/tmp", screen: "Working..."},
	})
	sp.st.Workers["wk-codex-tool"] = &Worker{
		Name: "wk-codex-tool", Kind: "codex", Cwd: "/tmp", Task: "dry-run sql query",
		Thread: mainThread, PaneID: "w5:p1", WorkspaceID: "w5",
		CreatedBy: routerName, CreatedAt: time.Now().Add(-time.Minute), Status: "working",
	}

	// Codex prints a tool JSON error containing "API error" during autonomous debugging,
	// then settles to done. Must NOT flip status to error or emit any chat:main error card.
	mock.setPane("wk-codex-tool", "done", strings.Join([]string{
		"• Ran sql-cli query --dry-run",
		`  └ {"status":"error","data":null,"error":{"message":"Remote API error: missing cluster or queue name"}}`,
		"› ",
	}, "\n"))
	sp.tick(ctx)

	sp.mu.Lock()
	w := sp.st.Workers["wk-codex-tool"]
	if w.Status != "done" || w.LastError != "" || w.RetryCount != 0 {
		t.Fatalf("worker after tool JSON error = (status=%q retry=%d last_error=%q), want done/0/empty", w.Status, w.RetryCount, w.LastError)
	}
	for _, e := range sp.st.Entries {
		if e.Tone == "error" {
			t.Fatalf("unexpected error entry in chat:main after tool JSON error: %+v", e)
		}
	}
	if len(sp.st.Triggers) != 1 || !strings.Contains(sp.st.Triggers[0].Text, "finished a turn") {
		t.Fatalf("expected normal turn-finished trigger, got %+v", sp.st.Triggers)
	}
	sp.mu.Unlock()

	if mock.promptCount() != 0 {
		t.Fatalf("tool JSON error triggered %d retries, want 0", mock.promptCount())
	}
	st := s.state(ctx)
	if len(st.Agents) != 1 || st.Agents[0].Status != "done" || st.Agents[0].LastError != "" {
		t.Fatalf("/api/state = %+v, want done with empty last_error", st.Agents)
	}
}

func TestWorkerErrorMainChatSuppressionAndLegacyFilter(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
		{name: "wk-dead", paneID: "w6:p1", wsID: "w6", kind: "codex", status: "idle", cwd: "/tmp", screen: "Error: binary missing\n$ "},
	})
	w := &Worker{
		Name: "wk-dead", Kind: "codex", Cwd: "/tmp", Task: "run task",
		Thread: mainThread, PaneID: "w6:p1", WorkspaceID: "w6",
		CreatedBy: routerName, CreatedAt: time.Now().Add(-time.Minute), Status: "failed", Ended: true,
	}
	sp.st.Workers["wk-dead"] = w
	_ = mock

	sp.workerDead(ctx, sp.testWorkerObservation(w).workerRef)

	sp.mu.Lock()
	if !strings.Contains(w.LastError, "Error: binary missing") {
		t.Fatalf("workerDead LastError = %q, want captured death reason", w.LastError)
	}
	if len(sp.st.Triggers) != 1 || !strings.Contains(sp.st.Triggers[0].Text, "worker wk-dead failed:") {
		t.Fatalf("workerDead triggers = %+v, want router failure trigger", sp.st.Triggers)
	}
	for _, e := range sp.st.Entries {
		if e.Tone == "error" && e.Ref == "wk-dead" {
			t.Fatalf("workerDead must not inject raw error card into chat:main: %+v", e)
		}
	}
	sp.mu.Unlock()

	// Structured main-chat error boundary: ALL single-worker tone="error" events
	// (modern with WorkerID and legacy DB rows without WorkerID, regardless of text)
	// must be hidden from main chat & search, while Router/Hub/system, Forge CI,
	// and Peer error alerts MUST stay visible (0 false positives).
	hiddenCases := []*Entry{
		{ID: "e1", Role: "event", Thread: mainThread, Ref: "wk-1", Tone: "error", Text: `wk-1 出错了：└ {"status":"error"}`},
		{ID: "e2", Role: "event", Thread: mainThread, Ref: "wk-1", Tone: "error", Text: "wk-1 出错了（已自动重试 2 次）：API Error: 502 Bad Gateway"},
		{ID: "e3", Role: "event", Thread: mainThread, Ref: "wk-1", Tone: "error", Text: "wk-1 的 codex 没有跑起来（或已退出），任务没发出去：Error: missing"},
		{ID: "e3b", Role: "event", Thread: mainThread, Ref: "wk-stuck", Tone: "error", Text: "Worker wk-stuck 终端连续投递超时（可能已卡死），已暂停向该终端继续发送消息以免拼串；可以检查终端或重启该 Worker"},
		{ID: "e3c", Role: "event", Thread: mainThread, Ref: "wk-stuck", WorkerID: "w_42", Tone: "error", Text: "Worker wk-stuck encountered an arbitrary future transport failure"},
		{ID: "e3d", Role: "event", Thread: mainThread, Ref: "audit_2", Tone: "error", Text: "Any English or custom worker error message"},
	}
	for _, e := range hiddenCases {
		if !isWorkerErrorEvent(e) {
			t.Fatalf("isWorkerErrorEvent(%+v) = false, want true", e)
		}
		if isVisibleTimelineEvent(e) {
			t.Fatalf("isVisibleTimelineEvent(%q) = true, want false", e.Text)
		}
		if !isHiddenMainEntry(e) {
			t.Fatalf("isHiddenMainEntry(%q) = false, want true", e.Text)
		}
	}
	visibleCases := []*Entry{
		// Router / Hub / System
		{ID: "e4", Role: "event", Thread: mainThread, Ref: routerName, Tone: "error", Text: "Collie 出错了：API Error: 401 Unauthorized"},
		{ID: "e4b", Role: "event", Thread: mainThread, Ref: routerName, Tone: "error", Text: "Collie 终端连续投递超时（可能已卡死），已暂停继续向该终端发送消息以免拼串"},
		{ID: "e4c", Role: "event", Thread: mainThread, Ref: "collie-next-1735700000", Tone: "error", Text: "Router handover engine failed"},
		{ID: "e4d", Role: "event", Thread: mainThread, Ref: dreamName, Tone: "error", Text: "Dream maintenance failed"},
		{ID: "e5", Role: "event", Thread: mainThread, Ref: "", Tone: "error", Text: "这次整理记忆没有完成，Collie 先醒过来了"},
		{ID: "e5b", Role: "event", Thread: mainThread, Ref: memGuardRef, Tone: "error", Text: "主机内存告急：可用内存低于安全阈值"},
		{ID: "e5c", Role: "event", Thread: mainThread, Ref: "h:hist_9", Tone: "error", Text: "Session history warning"},
		// External CI / Forge (gitforge.go:1132 Ref=it.URL)
		{ID: "e6", Role: "event", Thread: mainThread, Ref: "https://github.com/org/repo/actions/runs/98765", Tone: "error", Text: "[GitHub · CI] org/repo: build failed https://github.com/org/repo/actions/runs/98765"},
		{ID: "e6b", Role: "event", Thread: mainThread, Ref: "https://gitlab.example.com/group/app/-/pipelines/42", Tone: "error", Text: "[GitLab · CI] group/app: pipeline failed"},
		{ID: "e6c", Role: "event", Thread: mainThread, Ref: "github:org/repo#12", Tone: "error", Text: "[GitHub · CI] org/repo#12 failed"},
		// Peer alerts
		{ID: "e7", Role: "event", Thread: mainThread, Ref: "peer:p_alice", Tone: "error", Text: "Alice 连接鉴权失败"},
		{ID: "e7b", Role: "event", Thread: mainThread, Ref: "peer:p_alice:topic_1", Tone: "error", Text: "Alice 协查投递失败"},
		{ID: "e7c", Role: "event", Thread: mainThread, Ref: "peer-req:req_1", Tone: "error", Text: "好狗友申请异常"},
		{ID: "e7d", Role: "event", Thread: mainThread, Ref: "peer-bc:bc_1", Tone: "error", Text: "狗友圈广播失败"},
		{ID: "e7e", Role: "event", Thread: mainThread, Ref: "peers:migrate", Tone: "error", Text: "换址同步部分失败"},
		// Non-error worker timeline rows remain visible
		{ID: "e8", Role: "event", Thread: mainThread, Ref: "wk-1", WorkerID: "w_1", Tone: "spawn", Text: "派出 wk-1（codex）：检查单测"},
	}
	for _, e := range visibleCases {
		if isWorkerErrorEvent(e) {
			t.Fatalf("isWorkerErrorEvent(%+v) = true, want false", e)
		}
		if !isVisibleTimelineEvent(e) {
			t.Fatalf("isVisibleTimelineEvent(%+v) = false, want true", e)
		}
		if isHiddenMainEntry(e) {
			t.Fatalf("isHiddenMainEntry(%+v) = true, want false", e)
		}
	}
	for _, nonWorkerRef := range []string{
		"", routerName, dreamName, "collie-next-1", memGuardRef, "h:1",
		"https://github.com/org/repo/actions/runs/1", "github:org/repo#1",
		"peer:p1", "peer-req:r1", "peer-bc:b1", "peers:migrate",
	} {
		if isWorkerEntryRef(nonWorkerRef) {
			t.Fatalf("isWorkerEntryRef(%q) = true, want false", nonWorkerRef)
		}
	}
}

func TestWorkerLoginTimeoutNeverMarksDoneAndAlertsRouter(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		screen    string
		wantSub   string
		wantHint  string
		wantLogin string
	}{
		{
			name:      "claude login reached time limit and /login",
			screen:    "Login reached its time limit · Please run /login\n❯ ",
			wantSub:   "Login reached its time limit",
			wantHint:  "claude auth login",
			wantLogin: "/login",
		},
		{
			name:      "claude bullet login time limit",
			screen:    "⏺ Login reached its time limit · Please run /login\n❯ ",
			wantSub:   "Login reached its time limit",
			wantHint:  "claude auth login",
			wantLogin: "/login",
		},
		{
			name:      "claude not logged in /login",
			screen:    "Not logged in · Please run /login\n❯ ",
			wantSub:   "Not logged in",
			wantHint:  "claude auth login",
			wantLogin: "/login",
		},
		{
			name:      "claude bare /login",
			screen:    "Please run /login\n❯ ",
			wantSub:   "Please run /login",
			wantHint:  "claude auth login",
			wantLogin: "/login",
		},
		{
			name:      "claude login time limit standalone",
			screen:    "Login reached its time limit\n❯ ",
			wantSub:   "Login reached its time limit",
			wantHint:  "claude auth login",
			wantLogin: "/login",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			s, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
				{name: "wk-login", paneID: "w7:p1", wsID: "w7", kind: "claude", status: "working", cwd: "/tmp", screen: "Working..."},
			})
			sp.st.Workers["wk-login"] = &Worker{
				Name: "wk-login", Kind: "claude", Cwd: "/tmp", Task: "update config",
				Thread: mainThread, PaneID: "w7:p1", WorkspaceID: "w7",
				CreatedBy: routerName, CreatedAt: time.Now().Add(-time.Minute), Status: "working",
			}

			// Herdr reports "done" after Claude hits login timeout and drops back to prompt.
			mock.setPane("wk-login", "done", tc.screen)
			sp.tick(ctx)
			// Second tick while herdr still reports "done" must keep error sticky.
			sp.tick(ctx)

			if got := mock.promptCount(); got != 0 {
				t.Fatalf("login failure must not auto-retry, got %d prompts", got)
			}

			sp.mu.Lock()
			w := sp.st.Workers["wk-login"]
			if w.Status != "error" || w.RetryCount != 0 || !strings.Contains(w.LastError, tc.wantSub) {
				sp.mu.Unlock()
				t.Fatalf("worker state = (status=%q retry=%d last_error=%q), want error/0 containing %q", w.Status, w.RetryCount, w.LastError, tc.wantSub)
			}
			for _, e := range sp.st.Entries {
				if e.Tone == "done" && e.Ref == "wk-login" {
					sp.mu.Unlock()
					t.Fatalf("login-failed worker must NOT emit done timeline entry: %+v", e)
				}
			}
			if len(sp.st.Triggers) != 1 {
				sp.mu.Unlock()
				t.Fatalf("expected 1 router alert trigger, got %d: %+v", len(sp.st.Triggers), sp.st.Triggers)
			}
			trig := sp.st.Triggers[0].Text
			sp.mu.Unlock()

			if !strings.Contains(trig, "stopped on an underlying CLI auth gate") || !strings.Contains(trig, "rule=") || !strings.Contains(trig, "kind=claude") || !strings.Contains(trig, tc.wantHint) {
				t.Fatalf("router trigger missing sanitized login alert details: %q", trig)
			}
			if strings.Contains(trig, tc.wantSub) {
				t.Fatalf("router trigger must not leak raw login banner %q: %q", tc.wantSub, trig)
			}
			if wall, ok := detectCLIAuthWall(trig); ok {
				t.Fatalf("sanitized router trigger must never self-trigger detectCLIAuthWall: %+v", wall)
			}
			if strings.Contains(trig, "finished a turn") {
				t.Fatalf("router trigger must not report normal turn completion: %q", trig)
			}

			// Both /api/state and /api/super must surface status="error", never "done".
			st := s.state(ctx)
			if len(st.Agents) != 1 || st.Agents[0].Status != "error" || !strings.Contains(st.Agents[0].LastError, tc.wantSub) {
				t.Fatalf("/api/state = %+v, want status=error with %q", st.Agents, tc.wantSub)
			}
			sv := s.superState(ctx)
			if len(sv.Workers) != 1 || sv.Workers[0].Status != "error" || !strings.Contains(sv.Workers[0].LastError, tc.wantSub) {
				t.Fatalf("/api/super workers = %+v, want status=error with %q", sv.Workers, tc.wantSub)
			}
		})
	}
}

func TestWorkerDeadAndPendingAckCaptureLoginTimeout(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("workerDead records login timeout as LastError", func(t *testing.T) {
		t.Parallel()
		_, sp, _ := newWorkerErrTestEnv(t, []workerErrMockPane{
			{name: "wk-dead-login", paneID: "w8:p1", wsID: "w8", kind: "claude", status: "idle", cwd: "/tmp", screen: "Login reached its time limit · Please run /login\n$ "},
		})
		w := &Worker{
			Name: "wk-dead-login", Kind: "claude", Cwd: "/tmp", Task: "run check",
			Thread: mainThread, PaneID: "w8:p1", WorkspaceID: "w8",
			CreatedBy: routerName, CreatedAt: time.Now().Add(-time.Minute), Status: "failed", Ended: true,
		}
		sp.st.Workers["wk-dead-login"] = w
		sp.workerDead(ctx, sp.testWorkerObservation(w).workerRef)

		sp.mu.Lock()
		defer sp.mu.Unlock()
		if !strings.Contains(w.LastError, "Login reached its time limit") {
			t.Fatalf("workerDead LastError = %q, want login timeout reason", w.LastError)
		}
		if len(sp.st.Triggers) != 1 || !strings.Contains(sp.st.Triggers[0].Text, "Login reached its time limit") {
			t.Fatalf("workerDead triggers = %+v, want login timeout detail", sp.st.Triggers)
		}
	})

	t.Run("verifyWorkerPendingAck fails immediately on login timeout instead of retrying prompt", func(t *testing.T) {
		t.Parallel()
		_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
			{name: "wk-ack-login", paneID: "w9:p1", wsID: "w9", kind: "claude", status: "idle", cwd: "/tmp", screen: "Login reached its time limit · Please run /login\n❯ "},
		})
		w := &Worker{
			Name: "wk-ack-login", Kind: "claude", Cwd: "/tmp", Task: "update settings",
			Thread: mainThread, PaneID: "w9:p1", WorkspaceID: "w9",
			CreatedBy: routerName, CreatedAt: time.Now().Add(-time.Minute), Status: "idle",
		}
		sp.st.Workers["wk-ack-login"] = w
		sp.workerPendingAck = map[string]pendingWorkerDelivery{
			"wk-ack-login": {
				deliveredAt: time.Now().Add(-10 * time.Second),
				prompt:      "update settings",
				paneID:      "w9:p1",
			},
		}

		sp.verifyWorkerPendingAck(ctx, sp.testWorkerObservation(w), sp.workerPendingAck["wk-ack-login"], liveAgent{
			Name: "wk-ack-login", Pane: "w9:p1", Kind: "claude", Status: "idle", Ready: true,
		})

		if got := mock.promptCount(); got != 0 {
			t.Fatalf("pendingAck must not re-deliver prompt into login wall, got %d prompts", got)
		}
		sp.mu.Lock()
		defer sp.mu.Unlock()
		if w.Status != "error" || !w.Ended || !strings.Contains(w.LastError, "claude auth login") {
			t.Fatalf("worker state after login wall pendingAck = (status=%q ended=%v last_error=%q)", w.Status, w.Ended, w.LastError)
		}
		if len(sp.st.Triggers) != 1 || !strings.Contains(sp.st.Triggers[0].Text, "rule=login_timeout") || !strings.Contains(sp.st.Triggers[0].Text, "kind=claude") || !strings.Contains(sp.st.Triggers[0].Text, "claude auth login") {
			t.Fatalf("expected sanitized CLI auth alert trigger, got %+v", sp.st.Triggers)
		}
		if strings.Contains(sp.st.Triggers[0].Text, "Login reached its time limit") {
			t.Fatalf("CLI auth trigger must not leak raw login banner: %q", sp.st.Triggers[0].Text)
		}
	})
}

func TestWorkerRegionRestricted400UnifiedRetryAndFallback(t *testing.T) {
	t.Parallel()

	if len(workerRetryWait) != 3 ||
		workerRetryWait[0] != 5*time.Second ||
		workerRetryWait[1] != 15*time.Second ||
		workerRetryWait[2] != 45*time.Second {
		t.Fatalf("workerRetryWait = %v, want [5s 15s 45s]", workerRetryWait)
	}

	clsRegion := classifyWorkerAPIError(`API Error: 400 {"error":{"code":400,"message":"User location is not supported for the API use.","status":"FAILED_PRECONDITION"}}`)
	if !clsRegion.Retryable || clsRegion.RateLimit {
		t.Fatalf("region 400 classification = %+v, want Retryable=true RateLimit=false", clsRegion)
	}
	clsOtherPrecond := classifyWorkerAPIError("FAILED_PRECONDITION: request precondition not met")
	if clsOtherPrecond.Retryable {
		t.Fatalf("generic FAILED_PRECONDITION classification = %+v, want Retryable=false", clsOtherPrecond)
	}

	t.Run("silent self-heal on first retry", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
			{name: "wk-reg-ok", paneID: "w10:p1", wsID: "w10", kind: "agy", status: "working", cwd: "/tmp", screen: "Working..."},
		})
		sp.workerRetryWaits = []time.Duration{25 * time.Millisecond, 25 * time.Millisecond, 25 * time.Millisecond}
		sp.st.Workers["wk-reg-ok"] = &Worker{
			Name: "wk-reg-ok", Kind: "antigravity", Cwd: "/tmp", Task: "run task",
			Thread: mainThread, PaneID: "w10:p1", WorkspaceID: "w10",
			CreatedBy: routerName, CreatedAt: time.Now().Add(-time.Minute), Status: "working",
		}

		mock.setPane("wk-reg-ok", "done", "⚠ FAILED_PRECONDITION: User location is not supported for the API use.\n❯ ")
		sp.tick(ctx)

		sp.mu.Lock()
		w := sp.st.Workers["wk-reg-ok"]
		st1, rc1, trig1 := w.Status, w.RetryCount, len(sp.st.Triggers)
		sp.mu.Unlock()
		if st1 != "retrying" || rc1 != 1 || trig1 != 0 {
			t.Fatalf("after 1st region 400: status=%q retry=%d triggers=%d, want retrying/1/0", st1, rc1, trig1)
		}

		waitUntil(t, 2*time.Second, "region retry prompt", func() bool { return mock.promptCount() == 1 })
		mock.setPane("wk-reg-ok", "working", "❯ "+workerRetryPrompt+"\nThinking...")
		sp.tick(ctx)
		mock.setPane("wk-reg-ok", "done", "❯ "+workerRetryPrompt+"\n⏺ Done cleanly.\n❯ ")
		sp.tick(ctx)

		sp.mu.Lock()
		st2, rc2, le2 := w.Status, w.RetryCount, w.LastError
		sp.mu.Unlock()
		if st2 != "done" || rc2 != 0 || le2 != "" {
			t.Fatalf("after silent region self-heal: status=%q retry=%d last_error=%q, want done/0/empty", st2, rc2, le2)
		}
	})

	t.Run("fails cleanly after unified retries are exhausted", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
			{name: "wk-reg-fail", paneID: "w11:p1", wsID: "w11", kind: "agy", status: "working", cwd: "/tmp", screen: "Working..."},
		})
		sp.workerRetryWaits = []time.Duration{25 * time.Millisecond, 25 * time.Millisecond, 25 * time.Millisecond}
		sp.st.Workers["wk-reg-fail"] = &Worker{
			Name: "wk-reg-fail", Kind: "antigravity", Cwd: "/tmp", Task: "run task",
			Thread: mainThread, PaneID: "w11:p1", WorkspaceID: "w11",
			CreatedBy: routerName, CreatedAt: time.Now().Add(-time.Minute), Status: "working",
		}

		regionLine := `API Error: 400 {"error":{"code":400,"message":"User location is not supported for the API use.","status":"FAILED_PRECONDITION"}}`
		mock.setPane("wk-reg-fail", "done", regionLine+"\n❯ ")
		sp.tick(ctx)

		for attempt := 1; attempt <= 3; attempt++ {
			sp.mu.Lock()
			w := sp.st.Workers["wk-reg-fail"]
			st, rc, nTrigs := w.Status, w.RetryCount, len(sp.st.Triggers)
			sp.mu.Unlock()
			if st != "retrying" || rc != attempt || nTrigs != 0 {
				t.Fatalf("after region 400 attempt %d: status=%q retry=%d triggers=%d, want retrying/%d/0", attempt, st, rc, nTrigs, attempt)
			}
			wantPrompts := attempt
			waitUntil(t, 2*time.Second, "region retry prompt", func() bool { return mock.promptCount() == wantPrompts })

			mock.setPane("wk-reg-fail", "working", "❯ "+workerRetryPrompt+"\n...")
			sp.tick(ctx)
			mock.setPane("wk-reg-fail", "done", "❯ "+workerRetryPrompt+"\n"+regionLine+"\n❯ ")
			sp.tick(ctx)
		}

		time.Sleep(60 * time.Millisecond)
		if got := mock.promptCount(); got != 3 {
			t.Fatalf("region 400 must retry at most 3 times, got %d prompts", got)
		}
		sp.mu.Lock()
		w := sp.st.Workers["wk-reg-fail"]
		st, rc := w.Status, w.RetryCount
		trigs := append([]*Trigger(nil), sp.st.Triggers...)
		sp.mu.Unlock()
		if st != "error" || rc != 3 {
			t.Fatalf("after exhausted region retry: status=%q retry=%d, want error/3", st, rc)
		}
		if len(trigs) != 1 || !strings.Contains(trigs[0].Text, "region-restricted") || !strings.Contains(trigs[0].Text, "after 3 automatic retries") {
			t.Fatalf("expected region-restricted router trigger, got %+v", trigs)
		}
	})
}

func TestWorkerRateLimit429LongBackoffAndExhaustion(t *testing.T) {
	t.Parallel()

	if len(workerRateLimitRetryWait) != 3 ||
		workerRateLimitRetryWait[0] != 30*time.Second ||
		workerRateLimitRetryWait[1] != 60*time.Second ||
		workerRateLimitRetryWait[2] != 120*time.Second {
		t.Fatalf("workerRateLimitRetryWait = %v, want [30s 60s 120s]", workerRateLimitRetryWait)
	}

	// 1. Classification matrix: 429 / RPM rate-limit variants (including exceeded retry limit)
	//    route into long rate-limit backoff; 5xx exceeded retry limit stays normal retryable;
	//    non-429/5xx or quota-exhausted variants remain non-retryable.
	classCases := []struct {
		name      string
		msg       string
		retryable bool
		rateLimit bool
	}{
		{"codex exceeded retry limit 429", "exceeded retry limit, last status: 429 Too Many Requests", true, true},
		{"codex exceeded retry limit bare 429", "exceeded retry limit, last status: 429", true, true},
		{"exceeded retry limit RateLimitExceeded", "exceeded retry limit: RateLimitExceeded", true, true},
		{"exceeded retry limit EndpointRPMExceeded", "exceeded retry limit: EndpointRPMExceeded", true, true},
		{"standalone EndpointRPMExceeded", "EndpointRPMExceeded: requests per minute limit exceeded", true, true},
		{"standalone RateLimitExceeded", "RateLimitExceeded: too many requests in current window", true, true},
		{"stream 429", "stream error: unexpected status 429 Too Many Requests", true, true},
		{"exceeded retry limit 503", "exceeded retry limit, last status: 503 Service Unavailable", true, false},
		{"exceeded retry limit 502", "exceeded retry limit, last status: 502 Bad Gateway", true, false},
		{"exceeded retry limit 400", "exceeded retry limit, last status: 400 Bad Request", false, false},
		{"exceeded retry limit 401", "exceeded retry limit, last status: 401 Unauthorized", false, false},
		{"exceeded retry limit 403", "exceeded retry limit, last status: 403 Forbidden", false, false},
		{"exceeded retry limit 404", "exceeded retry limit, last status: 404 Not Found", false, false},
		{"exceeded retry limit 422", "exceeded retry limit, last status: 422 Unprocessable Entity", false, false},
		{"bare exceeded retry limit", "exceeded retry limit", false, false},
		{"429 insufficient_quota stays permanent", "exceeded retry limit, last status: 429 insufficient_quota", false, false},
		{"429 usage limit stays permanent", "API Error: 429 You've hit your usage limit · resets 5am", false, false},
	}
	for _, tc := range classCases {
		t.Run("classify/"+tc.name, func(t *testing.T) {
			if got := workerSummaryError(tc.msg); got == "" {
				t.Fatalf("workerSummaryError(%q) = empty, want match", tc.msg)
			}
			cls := classifyWorkerAPIError(tc.msg)
			if cls.Retryable != tc.retryable || cls.RateLimit != tc.rateLimit {
				t.Fatalf("classifyWorkerAPIError(%q) = %+v, want retryable=%v rateLimit=%v", tc.msg, cls, tc.retryable, tc.rateLimit)
			}
		})
	}

	// 2. End-to-end recovery on retry #2 preserving context via workerRetryPrompt.
	t.Run("recovers on 429 exceeded retry limit backoff", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
			{name: "wk-429-ok", paneID: "w12:p1", wsID: "w12", kind: "codex", status: "working", cwd: "/tmp", screen: "Working..."},
		})
		sp.st.Workers["wk-429-ok"] = &Worker{
			Name: "wk-429-ok", Kind: "codex", Cwd: "/tmp", Task: "refactor parser",
			Thread: mainThread, PaneID: "w12:p1", WorkspaceID: "w12",
			CreatedBy: routerName, CreatedAt: time.Now().Add(-time.Minute), Status: "working",
		}

		// Turn 1 hits Codex 429 retry limit -> schedules retry #1/3.
		mock.setPane("wk-429-ok", "done", "• Checking code\n■ exceeded retry limit, last status: 429 Too Many Requests\n› ")
		sp.tick(ctx)
		sp.mu.Lock()
		w := sp.st.Workers["wk-429-ok"]
		if w.Status != "retrying" || w.RetryCount != 1 || !strings.Contains(w.LastError, "429") || len(sp.st.Triggers) != 0 {
			sp.mu.Unlock()
			t.Fatalf("after 1st 429: status=%q retry=%d last_error=%q triggers=%d", w.Status, w.RetryCount, w.LastError, len(sp.st.Triggers))
		}
		sp.mu.Unlock()

		waitUntil(t, 2*time.Second, "429 retry #1 prompt", func() bool { return mock.promptCount() == 1 })
		_, prompt1 := mock.lastPrompt()
		if !strings.Contains(prompt1, workerRetryMark) {
			t.Fatalf("retry #1 prompt missing retry anchor: %q", prompt1)
		}

		// Retry #1 hits EndpointRPMExceeded -> schedules retry #2/3.
		mock.setPane("wk-429-ok", "working", "› "+workerRetryPrompt+"\nThinking...")
		sp.tick(ctx)
		mock.setPane("wk-429-ok", "done", "› "+workerRetryPrompt+"\n■ exceeded retry limit: EndpointRPMExceeded\n› ")
		sp.tick(ctx)
		sp.mu.Lock()
		if w.Status != "retrying" || w.RetryCount != 2 || len(sp.st.Triggers) != 0 {
			sp.mu.Unlock()
			t.Fatalf("after 2nd 429: status=%q retry=%d triggers=%d", w.Status, w.RetryCount, len(sp.st.Triggers))
		}
		sp.mu.Unlock()

		// Retry #2 succeeds cleanly.
		waitUntil(t, 2*time.Second, "429 retry #2 prompt", func() bool { return mock.promptCount() == 2 })
		mock.setPane("wk-429-ok", "working", "› "+workerRetryPrompt+"\nFinishing...")
		sp.tick(ctx)
		mock.setPane("wk-429-ok", "done", "› "+workerRetryPrompt+"\n• Refactor complete and all tests pass.\n› ")
		sp.tick(ctx)

		sp.mu.Lock()
		defer sp.mu.Unlock()
		if w.Status != "done" || w.RetryCount != 0 || w.LastError != "" {
			t.Fatalf("after 429 recovery: status=%q retry=%d last_error=%q, want done/0/empty", w.Status, w.RetryCount, w.LastError)
		}
		if len(sp.st.Triggers) != 1 || !strings.Contains(sp.st.Triggers[0].Text, "finished a turn") {
			t.Fatalf("expected 1 normal turn-finished trigger, got %+v", sp.st.Triggers)
		}
	})

	// 3. End-to-end exhaustion after 3 rate-limit retries -> terminal error + router handoff trigger.
	t.Run("exhausts 3 rate-limit retries then notifies router", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
			{name: "wk-429-fail", paneID: "w13:p1", wsID: "w13", kind: "codex", status: "working", cwd: "/tmp", screen: "Working..."},
		})
		sp.st.Workers["wk-429-fail"] = &Worker{
			Name: "wk-429-fail", Kind: "codex", Cwd: "/tmp", Task: "audit repo",
			Thread: mainThread, PaneID: "w13:p1", WorkspaceID: "w13",
			CreatedBy: routerName, CreatedAt: time.Now().Add(-time.Minute), Status: "working",
		}

		errBanner := "■ exceeded retry limit, last status: 429 Too Many Requests"
		mock.setPane("wk-429-fail", "done", errBanner+"\n› ")
		sp.tick(ctx)
		for attempt := 1; attempt <= 3; attempt++ {
			want := attempt
			waitUntil(t, 2*time.Second, "429 retry prompt", func() bool { return mock.promptCount() == want })
			mock.setPane("wk-429-fail", "working", "› "+workerRetryPrompt+"\n...")
			sp.tick(ctx)
			mock.setPane("wk-429-fail", "done", "› "+workerRetryPrompt+"\n"+errBanner+"\n› ")
			sp.tick(ctx)
		}

		time.Sleep(100 * time.Millisecond)
		if got := mock.promptCount(); got != 3 {
			t.Fatalf("expected exactly 3 rate-limit retries, got %d", got)
		}
		sp.mu.Lock()
		w := sp.st.Workers["wk-429-fail"]
		st, rc, le := w.Status, w.RetryCount, w.LastError
		trigs := append([]*Trigger(nil), sp.st.Triggers...)
		sp.mu.Unlock()
		if st != "error" || rc != 3 || !strings.Contains(le, "429") {
			t.Fatalf("after 429 exhaustion: status=%q retry=%d last_error=%q, want error/3/429", st, rc, le)
		}
		if len(trigs) != 1 || !strings.Contains(trigs[0].Text, "after 3 automatic retries") || !strings.Contains(trigs[0].Text, "429") {
			t.Fatalf("expected router handoff trigger after 3 retries, got %+v", trigs)
		}
	})

	// 4. Orphaned retrying worker restored across hub restart honors 3-step rate-limit schedule.
	t.Run("orphaned retrying at attempt 3 resumes rate-limit backoff", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
			{name: "wk-429-orphan", paneID: "w14:p1", wsID: "w14", kind: "codex", status: "idle", cwd: "/tmp", screen: "■ exceeded retry limit, last status: 429 Too Many Requests\n› "},
		})
		sp.st.Workers["wk-429-orphan"] = &Worker{
			Name: "wk-429-orphan", Kind: "codex", Cwd: "/tmp", Task: "resume task",
			Thread: mainThread, PaneID: "w14:p1", WorkspaceID: "w14",
			CreatedBy: routerName, CreatedAt: time.Now().Add(-time.Minute),
			Status: "retrying", RetryCount: 3, LastError: "exceeded retry limit, last status: 429 Too Many Requests",
		}
		sp.tick(ctx)
		waitUntil(t, 2*time.Second, "orphaned 429 retry #3 prompt", func() bool { return mock.promptCount() == 1 })
		sp.mu.Lock()
		st, rc := sp.st.Workers["wk-429-orphan"].Status, sp.st.Workers["wk-429-orphan"].RetryCount
		sp.mu.Unlock()
		if st != "retrying" || rc != 3 {
			t.Fatalf("orphaned 429 worker = (%q, %d), want retrying/3", st, rc)
		}
	})
}

func TestWorkerHardQuota429Classification(t *testing.T) {
	t.Parallel()

	// Hard quota exhaustion: providers (e.g. quota-limited gateways) wrap the
	// exhausted-quota message in an HTTP 429. Retrying is guaranteed to fail,
	// so classification must stay terminal instead of entering backoff.
	hardCases := []string{
		"API Error: 429 已达到 模型套餐 用量上限",
		"⚠ insufficient_quota",
		"⚠ quota exceeded",
		"⚠ usage limit",
		"⚠ Individual quota reached",
		"用量已达上限",
		"配额已满",
		"用量已用尽",
	}
	for _, msg := range hardCases {
		if !isQuotaExhaustedError(msg) {
			t.Errorf("isQuotaExhaustedError(%q) = false, want true", msg)
		}
		if cls := classifyWorkerAPIError(msg); cls.Retryable || cls.RateLimit {
			t.Errorf("classifyWorkerAPIError(%q) = %+v, want terminal non-retryable", msg, cls)
		}
	}

	// Transient RPM/TPM bursts keep the existing long-backoff retry path.
	transientCases := []struct {
		msg           string
		wantRateLimit bool
	}{
		{"API Error: 429 Too Many Requests", true},
		{"Rate limit exceeded, try again in 30s", true},
		{"429 requests per minute, try again in 5s", false},
	}
	for _, tc := range transientCases {
		if isQuotaExhaustedError(tc.msg) {
			t.Errorf("isQuotaExhaustedError(%q) = true, want false for a transient rate burst", tc.msg)
		}
		cls := classifyWorkerAPIError(tc.msg)
		if !cls.Retryable || cls.RateLimit != tc.wantRateLimit {
			t.Errorf("classifyWorkerAPIError(%q) = %+v, want retryable=true rateLimit=%v", tc.msg, cls, tc.wantRateLimit)
		}
	}

	// Prose that merely approaches, negates, or asks about the limit must not
	// be read as exhaustion.
	nearMisses := []string{
		"⚠ 用量已接近上限",
		"未达到用量上限",
		"没有超过用量上限",
		"已接近用量上限",
		"查询 模型套餐 用量上限",
		"查看当前用量上限",
		"Gemini weekly limit at 67% remaining",
		"Gemini weekly limit at 67%",
		"Gemini 5-hour limit has 80% left",
		"We are approaching the usage limit for this plan",
		"No usage limit reached yet",
		"Haven't hit your daily limit",
		"Usage limit is not reached",
		"Credit balance is $50 remaining",
	}
	for _, nearMiss := range nearMisses {
		if isQuotaExhaustedError(nearMiss) {
			t.Fatalf("isQuotaExhaustedError(%q) = true, want false", nearMiss)
		}
		if hardQuotaLineMatches(nearMiss) {
			t.Fatalf("hardQuotaLineMatches(%q) = true, want false", nearMiss)
		}
	}
	// Affirmative phrasing still classifies as exhaustion.
	for _, hard := range []string{"已达到 模型套餐 用量上限", "用量已达上限", "用量上限已达到", "已超出用量上限"} {
		if !isQuotaExhaustedError(hard) {
			t.Fatalf("isQuotaExhaustedError(%q) = false, want true", hard)
		}
	}

	// Reset hints survive into the router-facing trigger.
	trigger := formatWorkerHardQuotaTrigger("wk-q", "claude", "API Error: 429 quota exceeded, resets in 4h 12m")
	for _, want := range []string{"hard quota-exhausted", "(resets 4h 12m)", "Switch engine", "kind=claude"} {
		if !strings.Contains(trigger, want) {
			t.Fatalf("formatWorkerHardQuotaTrigger missing %q:\n%s", want, trigger)
		}
	}
}

func TestDetectWorkerHardQuotaScreen(t *testing.T) {
	t.Parallel()

	positive := []struct {
		name     string
		screen   string
		wantLine string
	}{
		{
			name:     "model plan zh while retrying",
			screen:   "⎿ API Error: 429 已达到 模型套餐 用量上限\nRetrying… attempt 2/10",
			wantLine: "API Error: 429 已达到 模型套餐 用量上限",
		},
		{
			name:     "insufficient_quota json while retrying",
			screen:   "■ API Error: 429 {\"error\":{\"code\":\"insufficient_quota\",\"message\":\"You exceeded your current quota\"}}\nRetrying after a temporary model interruption… (attempt 3/10)",
			wantLine: "API Error: 429 {\"error\":{\"code\":\"insufficient_quota\",\"message\":\"You exceeded your current quota\"}}",
		},
		{
			name:     "zh request failed quota while retrying",
			screen:   "请求失败: 配额已用完\n正在重试 (attempt 2 of 10)",
			wantLine: "请求失败: 配额已用完",
		},
	}
	for _, tc := range positive {
		msg, ok := detectWorkerHardQuotaScreen(tc.screen, "")
		if !ok || msg != tc.wantLine {
			t.Errorf("%s: detectWorkerHardQuotaScreen() = (%q, %v), want (%q, true)", tc.name, msg, ok, tc.wantLine)
		}
	}

	negative := []struct {
		name   string
		screen string
		task   string
	}{
		{
			name:   "quota banner without an in-progress retry loop",
			screen: "⎿ API Error: 429 已达到 模型套餐 用量上限",
		},
		{
			name:   "transient rpm burst in the same window",
			screen: "API Error: 429 usage limit\n429 requests per minute, try again in 5s\nRetrying… attempt 2/10",
		},
		{
			name:   "prose about an approaching limit",
			screen: "We are approaching the usage limit for this plan\nRetrying… attempt 2/10",
		},
		{
			name:   "near-miss zh limit prose",
			screen: "API Error: 429 用量已接近上限\nRetrying… attempt 2/10",
		},
		{
			name:   "negated zh limit prose",
			screen: "API Error: 429 未达到用量上限\nRetrying… attempt 2/10",
		},
		{
			name: "code diff mentioning retry and usage limit does not kill a live worker",
			screen: "diff --git a/internal/collie/worker_error.go b/internal/collie/worker_error.go\n" +
				"- // retry: usage limit handling\n" +
				"+ if retry && usageLimit {\n" +
				"+ \treturn \"usage limit reached\"\n" +
				"+ }\n" +
				"Retrying… attempt 2/10",
		},
		{
			name: "detector source snippet mentioning retry and usage limit",
			screen: "internal/collie/worker_error.go:199: workerCLIRetryLoopRe = regexp.MustCompile(`(?i)(?:\\bretry(?:ing)?\\b|usage limit)`)\n" +
				"Retrying… attempt 2/10",
		},
		{
			name: "worker task brief echoed with usage limit wording",
			screen: "❯ Investigate why the CLI reports usage limit and add a retry banner test under internal/collie.\n" +
				"Retrying… attempt 2/10",
			task: "Investigate why the CLI reports usage limit and add a retry banner test under internal/collie.",
		},
	}
	for _, tc := range negative {
		if msg, ok := detectWorkerHardQuotaScreen(tc.screen, tc.task); ok {
			t.Errorf("%s: detectWorkerHardQuotaScreen() = (%q, true), want no detection", tc.name, msg)
		}
	}
}

func TestWatchdogAbortsHardQuota429(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const screen = "⎿ API Error: 429 已达到 模型套餐 用量上限\nRetrying… attempt 2/10"

	_, sp, mock := newWorkerErrTestEnv(t, []workerErrMockPane{
		{name: "wk-quota", paneID: "w1:p1", wsID: "w1", kind: "claude", status: "working", cwd: "/tmp", screen: screen},
	})
	sp.st.Workers["wk-quota"] = &Worker{
		Name: "wk-quota", Kind: "claude", Cwd: "/tmp", Task: "fix the importer",
		Thread: mainThread, PaneID: "w1:p1", WorkspaceID: "w1",
		CreatedBy: routerName, CreatedAt: time.Now().Add(-time.Minute), Status: "working",
	}
	live := map[string]liveAgent{
		"wk-quota": {Name: "wk-quota", Pane: "w1:p1", Kind: "claude", Status: "working"},
	}

	// First pass only arms the re-scan confirmation window; nothing is aborted.
	t0 := time.Now()
	sp.watchdogAt(ctx, live, false, false, t0)
	sp.mu.Lock()
	w := sp.st.Workers["wk-quota"]
	status, ended, lastErr := w.Status, w.Ended, w.LastError
	sp.mu.Unlock()
	if status != "working" || ended || lastErr != "" {
		t.Fatalf("first watchdog pass must only arm confirmation, got status=%q ended=%v err=%q", status, ended, lastErr)
	}

	// Second pass past the 2.5s window aborts the futile CLI retry loop.
	sp.watchdogAt(ctx, live, false, false, t0.Add(3*time.Second))

	sp.mu.Lock()
	status, ended, lastErr, note := w.Status, w.Ended, w.LastError, w.Note
	trigs := append([]*Trigger(nil), sp.st.Triggers...)
	sp.mu.Unlock()

	if !ended || status != "error" {
		t.Fatalf("worker after hard-quota abort = status=%q ended=%v, want error/true", status, ended)
	}
	for _, want := range []string{"额度已耗尽", "模型套餐 用量上限"} {
		if !strings.Contains(lastErr, want) {
			t.Fatalf("LastError = %q, want it to carry %q", lastErr, want)
		}
	}
	if note != lastErr {
		t.Fatalf("Note = %q, want it to mirror LastError %q", note, lastErr)
	}
	if len(trigs) != 1 {
		t.Fatalf("triggers = %d, want exactly 1 router hand-off trigger", len(trigs))
	}
	trig := trigs[0]
	if trig.Source != "worker" || trig.From != "wk-quota" || trig.Ref != "wk-quota" {
		t.Fatalf("trigger source/from/ref = %q/%q/%q, want worker/wk-quota/wk-quota", trig.Source, trig.From, trig.Ref)
	}
	for _, want := range []string{"hard quota-exhausted", "Switch engine", "kind=claude", "模型套餐 用量上限"} {
		if !strings.Contains(trig.Text, want) {
			t.Fatalf("trigger text missing %q:\n%s", want, trig.Text)
		}
	}
	// The pane is interrupted and torn down so the CLI's retries stop at once.
	if got := mock.sentKeyLog(); len(got) != 1 || got[0].paneID != "w1:p1" || got[0].key != "esc" {
		t.Fatalf("sent keys = %+v, want exactly one esc to w1:p1", got)
	}
	if got := mock.closedWorkspaces(); len(got) != 1 || got[0] != "w1" {
		t.Fatalf("closed workspaces = %v, want exactly [w1]", got)
	}
}

func TestWorkerErrorFrontendContract(t *testing.T) {
	t.Parallel()
	requireNode(t)
	root := filepath.Join("..", "..")
	for _, pair := range [][2]string{
		{"web/app.js", "docs/demo/app.js"},
		{"web/app.css", "docs/demo/app.css"},
		{"web/i18n.js", "docs/demo/i18n.js"},
	} {
		if _, err := os.Stat(filepath.Join(root, pair[1])); err != nil {
			t.Fatalf("%s missing: %v", pair[1], err)
		}
	}

	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const i18nSrc = fs.readFileSync("web/i18n.js", "utf8");
const appSrc = require("./scripts/web-bundle.cjs").readWebAppJS();
const cssSrc = require("./scripts/web-bundle.cjs").readWebAppCSS();
const demoCssSrc = fs.readFileSync("docs/demo/app.css", "utf8");

// 1. Bilingual status copy & event localization contracts
for (const lang of ["zh", "en"]) {
  const storage = new Map([["collie.lang", lang]]);
  const win = {
    navigator: { language: lang === "zh" ? "zh-CN" : "en-US", languages: [lang] },
    localStorage: { getItem: (k) => storage.get(k) ?? null, setItem: (k, v) => storage.set(k, String(v)), removeItem: (k) => storage.delete(k) },
    document: { documentElement: { lang: "", dataset: {}, setAttribute() {}, getAttribute() { return null; } }, querySelectorAll: () => [], querySelector: () => null, getElementById: () => null },
    addEventListener() {}, dispatchEvent() {}, console, Math, Date, JSON, Set, Map, RegExp, Object, Array, String, Number, Boolean, Error,
  };
  win.window = win;
  win.globalThis = win;
  vm.runInNewContext(i18nSrc, win, { filename: "web/i18n.js" });
  const I = win.CollieI18n;
  if (lang === "zh") {
    assert.equal(I.t("st.error"), "出错");
    assert.equal(I.t("st.retrying"), "重试中");
    assert.equal(I.t("st.done"), "已完成");
    assert.equal(I.t("side.errInterruptedSub"), "已中断，点开查看");
    assert.equal(I.t("worker.errorToast", { title: "w1" }), "w1 已出错");
  } else {
    assert.equal(I.t("st.error"), "Error");
    assert.equal(I.t("st.retrying"), "Retrying");
    assert.equal(I.t("st.done"), "Done");
    assert.equal(I.t("side.errInterruptedSub"), "Interrupted · click to view");
    assert.equal(I.t("worker.errorToast", { title: "w1" }), "w1 errored");
    assert.equal(
      I.localizeEventText("wk-1 出错了（已自动重试 2 次）：API Error: 502 Bad Gateway", "en"),
      "wk-1 errored (after 2 auto-retries): API Error: 502 Bad Gateway",
    );
  }
}

// 2. CSS distinct visual rules: calm auto-retrying in sidebar, prominent terminal error in 工作中 (calmed in 散养的), amber retrying inside drawer
for (const token of [
  ".dot.error {",
  ".dot.retrying {",
  ".status.error {",
  ".status.retrying {",
  ".sr-dot.error {",
  ".item.is-error { background: var(--danger-soft); }",
  ".side.is-plan-a .item.is-error {",
  ".side.is-plan-a #recent-list .item.is-error {",
  ".item .name .item-st-badge.is-error {",
  ".wd-err-banner.is-retrying {",
  ".wd-err-banner.is-error {",
  'a.worker-link[data-worker-status="error"]',
]) {
  assert.ok(cssSrc.includes(token), "web/app.css missing " + token);
  assert.ok(demoCssSrc.includes(token), "docs/demo/app.css out of sync for " + token);
}
for (const [name, css] of [["web/app.css", cssSrc], ["docs/demo/app.css", demoCssSrc]]) {
  assert.ok(!/\.item\.is-retrying\s*\{/.test(css), name + " must not style .item.is-retrying with amber wash");
  assert.ok(!/\.item \.name \.item-st-badge\.is-retrying\s*\{/.test(css), name + " must not style .item-st-badge.is-retrying");
  assert.ok(!/\.sr-agent\.is-retrying\s*\{/.test(css), name + " must not style .sr-agent.is-retrying with amber wash");
  const errRowRule = css.match(/\.side\.is-plan-a \.item\.is-error\s*\{([^}]*)\}/);
  assert.ok(errRowRule && errRowRule[1].includes("var(--danger-soft)"), name + " active .item.is-error must highlight terminal failures");
  const errBadgeRule = css.match(/\.item \.name \.item-st-badge\.is-error\s*\{([^}]*)\}/);
  assert.ok(errBadgeRule && errBadgeRule[1].includes("var(--danger)"), name + " .item-st-badge.is-error must use danger accent");
  const retiredErrRule = css.match(/\.side\.is-plan-a #recent-list \.item\.is-error\s*\{([^}]*)\}/);
  assert.ok(retiredErrRule && retiredErrRule[1].includes("background: transparent"), name + " retired #recent-list .item.is-error must stay neutral");
}

// 3. Frontend status precedence: never let raw "done"/"idle" agent status hide worker "error"/"retrying"
assert.ok(appSrc.includes("function resolveEffectiveWorkerStatus("), "resolveEffectiveWorkerStatus helper required");
assert.ok(appSrc.includes("function effectiveAgentStatus("), "effectiveAgentStatus helper required");
assert.ok(appSrc.includes('error: "出错", retrying: "重试中"'), "STATUS_ZH must define error & retrying");

const fnMatch = appSrc.match(/const isErrorLikeStatus[\s\S]*?function resolveEffectiveWorkerStatus\(w, liveAgent\)\s*\{[\s\S]*?\n  \}/);
assert.ok(fnMatch, "resolveEffectiveWorkerStatus body found");
const resolver = vm.runInNewContext("(function(){\n" + fnMatch[0] + "\nreturn resolveEffectiveWorkerStatus;\n})()");
assert.equal(resolver({ status: "error", ended: false }, { status: "done" }), "error");
assert.equal(resolver({ status: "error", ended: false }, { status: "idle" }), "error");
assert.equal(resolver({ status: "retrying", ended: false }, { status: "done" }), "retrying");
assert.equal(resolver({ status: "error", ended: false }, { status: "working" }), "working");
assert.equal(resolver({ status: "done", ended: false }, { status: "done" }), "done");
assert.equal(resolver({ status: "error", ended: true }, null), "error");

// 4. Main-chat de-noising: structured worker error boundary replaces WORKER_ERR_CHATTER.
//    Single-worker tone="error" events (modern with worker_id and legacy DB rows) are hidden
//    and excluded from unread counts, while Router/Hub/system, Forge CI, and Peer alerts stay visible.
assert.equal(appSrc.includes("WORKER_ERR_CHATTER"), false, "fragile WORKER_ERR_CHATTER regex blacklist must be removed from web/app.js");
const chatterMatch = appSrc.match(/const CHATTER =[\s\S]*?const isSubstantiveUnread = \(e\) => \{[\s\S]*?\n  \};/);
assert.ok(chatterMatch, "CHATTER / isHiddenSuperEntry / isSubstantiveUnread block found");
const mainFilters = vm.runInNewContext("(function(){\nconst ROUTER = 'collie';\n" + chatterMatch[0] + "\nreturn { workerChatter, isWorkerEventRef, isWorkerErrorEvent, isHiddenSuperEntry, isSubstantiveUnread };\n})()");
const workerErrEvs = [
  { id: "e101", role: "event", ref: "wk-1", tone: "error", text: 'wk-1 出错了： └ {"status":"error","data":null}' },
  { id: "e102", role: "event", ref: "wk-1", tone: "error", text: "wk-1 出错了（已自动重试 2 次）：API Error: 502 Bad Gateway" },
  { id: "e103", role: "event", ref: "wk-1", tone: "error", text: "wk-1 的 codex 没有跑起来（或已退出），任务没发出去：Error: missing" },
  { id: "e103b", role: "event", ref: "wk-stuck", tone: "error", text: "Worker wk-stuck 终端连续投递超时（可能已卡死），已暂停向该终端继续发送消息以免拼串；可以检查终端或重启该 Worker" },
  { id: "e103c", role: "event", ref: "wk-stuck", worker_id: "w_42", tone: "error", text: "Any future or English worker error text" },
];
for (const ev of workerErrEvs) {
  assert.equal(mainFilters.isWorkerErrorEvent(ev), true, "must classify as single-worker error: " + ev.id);
  assert.equal(mainFilters.isHiddenSuperEntry(ev), true, "must hide worker error card: " + ev.text);
  assert.equal(mainFilters.isSubstantiveUnread(ev), false, "hidden worker error card must not bump unread: " + ev.text);
}
for (const ev of [
  // Router / Hub / System
  { id: "e104", role: "event", ref: "collie", tone: "error", text: "Collie 出错了：API Error: 401 Unauthorized" },
  { id: "e104b", role: "event", ref: "collie", tone: "error", text: "Collie 终端连续投递超时（可能已卡死）" },
  { id: "e104c", role: "event", ref: "collie-next-1735700000", tone: "error", text: "Router handover failed" },
  { id: "e104d", role: "event", ref: "collie-dream", tone: "error", text: "Dream failed" },
  { id: "e105", role: "event", ref: "", tone: "error", text: "这次整理记忆没有完成，Collie 先醒过来了" },
  { id: "e105b", role: "event", ref: "mem-guard", tone: "error", text: "主机内存告急" },
  { id: "e105c", role: "event", ref: "h:hist_9", tone: "error", text: "History error" },
  // Forge / CI
  { id: "e106", role: "event", ref: "https://github.com/org/repo/actions/runs/98765", tone: "error", text: "[GitHub · CI] org/repo: build failed" },
  { id: "e106b", role: "event", ref: "https://gitlab.example.com/group/app/-/pipelines/42", tone: "error", text: "[GitLab · CI] group/app: pipeline failed" },
  { id: "e106c", role: "event", ref: "github:org/repo#12", tone: "error", text: "[GitHub · CI] org/repo#12 failed" },
  // Peer
  { id: "e107", role: "event", ref: "peer:p_alice", tone: "error", text: "Alice 连接鉴权失败" },
  { id: "e107b", role: "event", ref: "peer:p_alice:topic_1", tone: "error", text: "Alice 协查投递失败" },
  { id: "e107c", role: "event", ref: "peer-req:req_1", tone: "error", text: "好狗友申请异常" },
  { id: "e107d", role: "event", ref: "peer-bc:bc_1", tone: "error", text: "狗友圈广播失败" },
  { id: "e107e", role: "event", ref: "peers:migrate", tone: "error", text: "换址同步部分失败" },
]) {
  assert.equal(mainFilters.isWorkerErrorEvent(ev), false, "must NOT misclassify non-worker error: " + ev.id);
  assert.equal(mainFilters.isHiddenSuperEntry(ev), false, "must keep non-worker error visible: " + ev.id);
  assert.equal(mainFilters.isSubstantiveUnread(ev), true, "non-worker error remains substantive unread: " + ev.id);
}
assert.equal(
  mainFilters.isHiddenSuperEntry({ id: "e108", role: "event", ref: "wk-1", worker_id: "w_1", tone: "spawn", text: "派出 wk-1（codex）：检查单测" }),
  false,
  "worker spawn dispatch bar stays visible"
);

// 5. Worker drawer & detail header status dot halo clipping protection + monochrome top banner
for (const [name, css] of [["web/app.css", cssSrc], ["docs/demo/app.css", demoCssSrc]]) {
  assert.ok(css.includes(".wd-meta { overflow: visible; }"), name + " must allow unclipped status dot halo in .wd-meta");
  assert.ok(css.includes("#detail .d-meta { overflow: visible; }"), name + " must allow unclipped status dot halo in #detail .d-meta");
  assert.ok(css.includes(".wd-meta > #wd-status > .dot.error"), name + " must reserve inline margin for .wd-meta halo dot");
  assert.ok(css.includes("@supports (overflow-clip-margin: 6px)"), name + " must progressively enhance overflow-clip-margin");
  const rpb = css.match(/\.router-pending-bar \{\n([\s\S]*?)\n\}/);
  assert.ok(rpb, name + " .router-pending-bar base block present");
  assert.ok(rpb[1].includes("background: var(--bg);"), name + " .router-pending-bar must use neutral main background");
  assert.ok(rpb[1].includes("border-bottom: 1px solid var(--line);"), name + " .router-pending-bar must use 1px neutral bottom hairline");
  assert.ok(!rpb[1].includes("attn-soft") && !rpb[1].includes("--attn"), name + " .router-pending-bar base block must not use amber wash or amber border");
  const rpBtn = css.match(/\.router-pending-bar \.rp-btn \{\n([\s\S]*?)\n\}/);
  assert.ok(rpBtn, name + " .router-pending-bar .rp-btn block present");
  assert.ok(rpBtn[1].includes("border: 1px solid var(--line-2);") && rpBtn[1].includes("color: var(--fg);"), name + " .router-pending-bar .rp-btn must be monochrome");
  assert.ok(!rpBtn[1].includes("--attn"), name + " .router-pending-bar .rp-btn must not use amber border or text");
  const rpDot = css.match(/\.router-pending-bar \.dot\.blocked \{\n([\s\S]*?)\n\}/);
  assert.ok(rpDot && rpDot[1].includes("width: 6px; height: 6px;") && rpDot[1].includes("box-shadow: none;"), name + " .router-pending-bar .dot.blocked must be 6px with no heavy halo");
}
`
	out, err := runNodeTest(t, root, script)
	if err != nil {
		t.Fatalf("frontend contract failed: %v\n%s", err, string(out))
	}
}

func TestWorkerErrorTimeBudgetNotMisclassifiedAsQuota(t *testing.T) {
	t.Parallel()

	timeBudgetCases := []string{
		"time budget exhausted",
		"Error: time budget exhausted",
		"API Error: request time budget exhausted",
		"deadline budget exhausted",
		"Error: deadline budget exceeded",
		"timeout budget exhausted",
		"Error: timeout budget limit reached",
		"request time budget",
		"Error: request time budget exceeded",
		"Error: request time budget limit reached",
		"Error: request time budget: exhausted",
		"time budget: limit reached",
		"Error: request time budget: limit exceeded",
		"time budget limit: reached",
		"time budget (30s): limit reached",
		"time budget：limit reached",
		"Error: exceeded the request time budget",
		"Error: exceeded your time budget",
		"Error: out of time budget",
		"rpc error: code = DeadlineExceeded desc = request_time_budget_exhausted",
		"Error: time_budget_exhausted",
		"Error: wall-clock time budget exhausted",
		"Error: execution time budget depleted",
		"Error: retry time budget exhausted",
		"请求失败：时间预算已耗尽",
		"超时预算耗尽",
		"执行时间预算超限",
	}
	for _, msg := range timeBudgetCases {
		if isHardBudgetOr402Error(msg) {
			t.Errorf("isHardBudgetOr402Error(%q) = true, want false", msg)
		}
		if hardQuotaLineMatches(msg) {
			t.Errorf("hardQuotaLineMatches(%q) = true, want false", msg)
		}
		if isQuotaExhaustedError(msg) {
			t.Errorf("isQuotaExhaustedError(%q) = true, want false", msg)
		}
		if exhausted, _ := classifyRouterQuotaError(msg); exhausted {
			t.Errorf("classifyRouterQuotaError(%q) exhausted=true, want false", msg)
		}
		if kind := classifyEngineFailureKind(msg); kind == engineFailQuota {
			t.Errorf("classifyEngineFailureKind(%q) = %q, must not be quota", msg, kind)
		}
		if code := classifyRouterErrorCode(msg); code == "quota" {
			t.Errorf("classifyRouterErrorCode(%q) = %q, must not be quota", msg, code)
		}
		if cls := classifyRouterTurnError(msg); cls == routerErrPermanent {
			t.Errorf("classifyRouterTurnError(%q) = routerErrPermanent, want transient", msg)
		}
		if isDreamNonRetryableError(msg, false) {
			t.Errorf("isDreamNonRetryableError(%q) = true, want false", msg)
		}
		if todayKind, _ := todayFriendlyError(msg); todayKind == "quota" {
			t.Errorf("todayFriendlyError(%q) = quota, must not be quota", msg)
		}
	}

	// Explicit error-framed time-budget timeouts should be caught as retryable
	// timeout failures (not quota, not permanent), while plain prose stays quiet.
	for _, raw := range []string{
		"Error: time budget exhausted",
		"⚠ Error: request time budget exhausted",
		"Error: deadline budget exhausted",
		"Error: timeout budget exhausted",
		"Error: time budget: limit reached",
		"Error: request time budget: limit exceeded",
	} {
		werr := classifyWorkerAPIError(raw)
		if !werr.Retryable || werr.Kind == engineFailQuota {
			t.Errorf("classifyWorkerAPIError(%q) = %+v, want retryable non-quota", raw, werr)
		}
		if got := workerSummaryError(raw); got == "" {
			t.Errorf("workerSummaryError(%q) = empty, want retryable timeout detection", raw)
		}
		if todayKind, _ := todayFriendlyError(raw); todayKind != "timeout" {
			t.Errorf("todayFriendlyError(%q) = %q, want timeout", raw, todayKind)
		}
		if code := classifyRouterErrorCode(raw); code != "network" {
			t.Errorf("classifyRouterErrorCode(%q) = %q, want network", raw, code)
		}
	}
	if got := workerSummaryError("Increased the time budget exhausted threshold for slow probes."); got != "" {
		t.Errorf("workerSummaryError false-positive on prose: %q", got)
	}
	if isTimeBudgetTimeoutError("The request time budget is 30s.") {
		t.Error("isTimeBudgetTimeoutError false-positive on non-exhausted prose")
	}

	// looksLikeTodayRawError must anchor bare time-budget errors to line start
	// so ordinary mid-line prose is never rewritten by todayFriendlyErrorStrict.
	for _, raw := range []string{
		"time budget exhausted",
		"⚠ request time budget: limit reached",
		"[error] deadline budget exhausted",
		"时间预算已耗尽",
	} {
		if !looksLikeTodayRawError(raw) {
			t.Errorf("looksLikeTodayRawError(%q) = false, want true", raw)
		}
		if kind, _ := todayFriendlyErrorStrict(raw); kind != "timeout" {
			t.Errorf("todayFriendlyErrorStrict(%q) = %q, want timeout", raw, kind)
		}
	}
	for _, prose := range []string{
		"Our retry middleware handles time budget exhausted gracefully.",
		"When request time budget exhausted occurs, retry later.",
		"该服务遇到时间预算已耗尽时会自动降级。",
	} {
		if looksLikeTodayRawError(prose) {
			t.Errorf("looksLikeTodayRawError(%q) = true, must stay false for mid-line prose", prose)
		}
		if kind, _ := todayFriendlyErrorStrict(prose); kind != "" {
			t.Errorf("todayFriendlyErrorStrict(%q) = %q, want empty for prose", prose, kind)
		}
	}

	// Real billing / quota budget exhaustion and HTTP 402 must remain detected.
	billingCases := []string{
		`API Error: 402 {"type":"error","error":{"type":"budget_error","message":"Budget exhausted"}}`,
		"API Error: 402 Payment Required",
		"API Error: 402 Payment Required; time budget exhausted",
		"Error: Budget exhausted",
		"Your monthly budget has been exhausted",
		"Error: billing budget exhausted",
		"Error: spending budget exceeded",
		"Error: api budget depleted",
		"Error: budget_exceeded",
		"out of budget; please top up billing",
		"insufficient_budget",
		"Error: time budget exhausted; monthly budget exhausted",
		"当前预算已耗尽，请切换模型",
		"请求失败：预算不足",
	}
	for _, msg := range billingCases {
		if !isHardBudgetOr402Error(msg) {
			t.Errorf("isHardBudgetOr402Error(%q) = false, want true", msg)
		}
		if !isQuotaExhaustedError(msg) {
			t.Errorf("isQuotaExhaustedError(%q) = false, want true", msg)
		}
		if exhausted, _ := classifyRouterQuotaError(msg); !exhausted {
			t.Errorf("classifyRouterQuotaError(%q) exhausted=false, want true", msg)
		}
		if code := classifyRouterErrorCode(msg); code != "quota" {
			t.Errorf("classifyRouterErrorCode(%q) = %q, want quota", msg, code)
		}
		if cls := classifyRouterTurnError(msg); cls != routerErrPermanent {
			t.Errorf("classifyRouterTurnError(%q) = %v, want routerErrPermanent", msg, cls)
		}
		if werr := classifyWorkerAPIError(msg); werr.Retryable || werr.Kind != engineFailQuota {
			t.Errorf("classifyWorkerAPIError(%q) = %+v, want non-retryable quota", msg, werr)
		}
	}
}
