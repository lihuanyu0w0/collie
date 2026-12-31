package collie

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestGitHubProviderConditionalPollAnd304(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var notifReqs int
	var gotIfNoneMatch, gotIfModSince string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gh_tok_test_123456" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
			return
		}
		w.Header().Set("X-RateLimit-Remaining", "4991")
		w.Header().Set("X-RateLimit-Limit", "5000")

		switch r.URL.Path {
		case "/user":
			_, _ = w.Write([]byte(`{"login":"octodev"}`))
		case "/user/repos":
			_, _ = w.Write([]byte(`[{"full_name":"octodev/collie"}]`))
		case "/notifications":
			mu.Lock()
			notifReqs++
			n := notifReqs
			gotIfNoneMatch = r.Header.Get("If-None-Match")
			gotIfModSince = r.Header.Get("If-Modified-Since")
			mu.Unlock()

			w.Header().Set("X-Poll-Interval", "90")
			w.Header().Set("ETag", `"notif-etag-1"`)
			w.Header().Set("Last-Modified", "Wed, 25 Nov 2026 12:00:00 GMT")
			if n >= 2 && r.Header.Get("If-None-Match") == `"notif-etag-1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			_, _ = w.Write([]byte(`[
				{
					"id": "notif-901",
					"reason": "review_requested",
					"updated_at": "2026-11-25T12:01:00Z",
					"repository": {"full_name": "octodev/collie"},
					"subject": {
						"title": "Add gitforge engine",
						"url": "https://api.github.com/repos/octodev/collie/pulls/214",
						"type": "PullRequest"
					}
				}
			]`))
		case "/repos/octodev/collie/events":
			w.Header().Set("ETag", `"evt-etag-1"`)
			if r.Header.Get("If-None-Match") == `"evt-etag-1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			_, _ = w.Write([]byte(`[
				{
					"id": "evt-777",
					"type": "IssueCommentEvent",
					"created_at": "2026-11-25T12:02:00Z",
					"actor": {"login": "reviewer1", "type": "User"},
					"payload": {
						"action": "created",
						"issue": {"number": 88, "title": "Need ETag caching", "html_url": "https://github.com/octodev/collie/issues/88"},
						"comment": {"body": "Looks good!", "html_url": "https://github.com/octodev/collie/issues/88#issuecomment-1"}
					}
				}
			]`))
		case "/repos/octodev/collie/actions/runs":
			w.Header().Set("ETag", `"ci-etag-1"`)
			if r.Header.Get("If-None-Match") == `"ci-etag-1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			_, _ = w.Write([]byte(`{
				"workflow_runs": [
					{
						"id": 55501,
						"run_attempt": 1,
						"name": "Go Test",
						"head_branch": "main",
						"conclusion": "failure",
						"html_url": "https://github.com/octodev/collie/actions/runs/55501",
						"updated_at": "2026-11-25T12:03:00Z",
						"pull_requests": [{"number": 214}]
					},
					{
						"id": 55502,
						"run_attempt": 1,
						"name": "Lint",
						"head_branch": "main",
						"conclusion": "success",
						"html_url": "https://github.com/octodev/collie/actions/runs/55502",
						"updated_at": "2026-11-25T12:03:30Z"
					}
				]
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	prov := newGitHubProvider()
	prov.baseURL = srv.URL
	prov.httpClient = srv.Client()
	prov.ghTokenFn = func(ctx context.Context) (string, error) { return "gh_tok_test_123456", nil }

	cfg := ForgeConfig{
		AuthMode:      "gh",
		WatchMentions: true,
		Repos:         []string{"octodev/collie"},
		Events:        map[string]bool{"pr": true, "issue": true, "ci": true},
		HandleMode:    forgeModeAdvise,
	}

	id, err := prov.Probe(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if id.User != "octodev" || len(id.Repos) != 1 || id.Repos[0] != "octodev/collie" {
		t.Fatalf("unexpected identity: %+v", id)
	}

	// First Poll: receives 200 OK with notification, repo event, and workflow runs, plus X-Poll-Interval 90s.
	items1, cur1, interval1, err := prov.Poll(context.Background(), cfg, ForgeCursor{})
	if err != nil {
		t.Fatalf("Poll #1: %v", err)
	}
	if interval1 != 90*time.Second {
		t.Fatalf("X-Poll-Interval = %v, want 90s", interval1)
	}
	if cur1.ETag != `"notif-etag-1"` || cur1.LastModified != "Wed, 25 Nov 2026 12:00:00 GMT" {
		t.Fatalf("unexpected cursor after poll #1: %+v", cur1)
	}
	if len(items1) != 4 {
		t.Fatalf("expected 4 raw items (1 notif + 1 event + 2 runs), got %d: %+v", len(items1), items1)
	}
	if items1[0].DedupKey != "gh:notif:notif-901:2026-11-25T12:01:00Z" || items1[0].Number != 214 {
		t.Fatalf("unexpected notification item: %+v", items1[0])
	}

	// Second Poll with cursor: must send If-None-Match & If-Modified-Since and get 304 -> 0 items!
	items2, _, interval2, err := prov.Poll(context.Background(), cfg, cur1)
	if err != nil {
		t.Fatalf("Poll #2: %v", err)
	}
	if len(items2) != 0 {
		t.Fatalf("expected 0 items on 304 Not Modified, got %d", len(items2))
	}
	if interval2 != 90*time.Second {
		t.Fatalf("expected X-Poll-Interval preserved on 304, got %v", interval2)
	}
	mu.Lock()
	inm, ims := gotIfNoneMatch, gotIfModSince
	mu.Unlock()
	if inm != `"notif-etag-1"` || ims != "Wed, 25 Nov 2026 12:00:00 GMT" {
		t.Fatalf("conditional headers missing: If-None-Match=%q If-Modified-Since=%q", inm, ims)
	}
}

func TestGitHubProviderPATSecretStore0600AndAuthCircuitBreak(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
	}))
	defer srv.Close()

	prov := newGitHubProvider()
	prov.baseURL = srv.URL
	prov.httpClient = srv.Client()

	_, mgr, _, _ := newTestForgeEnv(t, prov)

	secretPAT := "github_pat_super_secret_token_987654"
	enabled := true
	view, err := mgr.Save("github", SaveRequest{
		Enabled: &enabled,
		Config:  json.RawMessage(`{"auth_mode":"pat","watch_mentions":true,"configured":true}`),
		Secrets: map[string]string{"pat": secretPAT},
	})
	if err != nil {
		t.Fatalf("Save github PAT: %v", err)
	}
	if !view.SecretSet {
		t.Fatalf("expected secret_set=true after saving PAT")
	}

	// Verify secrets.json permission is strictly 0600 and API view never leaks PAT.
	fi, err := os.Stat(mgr.secrets.Path())
	if err != nil {
		t.Fatalf("stat secrets.json: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("secrets.json perm = %04o, want 0600", fi.Mode().Perm())
	}
	rawView, _ := json.Marshal(mgr.ListViews())
	if strings.Contains(string(rawView), secretPAT) {
		t.Fatalf("ListViews leaked PAT!")
	}

	// Probe with invalid PAT must return ErrAuthFailed so Manager circuit-breaks.
	_, err = prov.Probe(context.Background(), ForgeConfig{
		AuthMode: "pat",
		Secrets:  map[string]string{"pat": secretPAT},
	})
	if !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("expected ErrAuthFailed on HTTP 401, got %v", err)
	}

	// Start manager and assert it immediately transitions to HealthError without leaking PAT.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr.Start(ctx)
	defer mgr.Stop(time.Second)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		h := mgr.Health("github")
		if h.State == HealthError {
			if strings.Contains(h.LastError, secretPAT) {
				t.Fatalf("health error leaked PAT: %q", h.LastError)
			}
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("expected github to circuit-break into HealthError, got %+v", mgr.Health("github"))
}

func TestGitHubGHTokenErrorClassification(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		parentErr    error
		cmdErr       error
		runErr       error
		stderr       string
		stdout       string
		wantAuthFail bool
		wantDeadline bool
		wantCanceled bool
	}{
		{
			name:         "cmd_context_deadline_exceeded",
			cmdErr:       context.DeadlineExceeded,
			runErr:       errors.New("signal: killed"),
			wantAuthFail: false,
			wantDeadline: true,
		},
		{
			name:         "macos_keychain_interaction_not_allowed",
			runErr:       errors.New("exit status 1"),
			stderr:       "failed to get token from keyring: security: SecKeychainSearchCopyNext: User interaction is not allowed. (-25308)",
			wantAuthFail: false,
		},
		{
			name:         "macos_keychain_locked",
			runErr:       errors.New("exit status 1"),
			stderr:       "error accessing keychain: keychain is locked",
			wantAuthFail: false,
		},
		{
			name:         "keyring_timeout",
			runErr:       errors.New("exit status 1"),
			stderr:       "timeout while trying to get secret from keyring",
			wantAuthFail: false,
		},
		{
			name:         "keychain_locked_with_fallback_no_token",
			runErr:       errors.New("exit status 1"),
			stderr:       "security: User interaction is not allowed\nno oauth token found for github.com",
			wantAuthFail: false,
		},
		{
			name:         "linux_dbus_unavailable",
			runErr:       errors.New("exit status 1"),
			stderr:       "Cannot autolaunch D-Bus without X11 $DISPLAY",
			wantAuthFail: false,
		},
		{
			name:         "genuine_no_oauth_token",
			runErr:       errors.New("exit status 1"),
			stderr:       "no oauth token found for github.com\n",
			wantAuthFail: true,
		},
		{
			name:         "genuine_not_logged_in",
			runErr:       errors.New("exit status 1"),
			stderr:       "You are not logged into any GitHub hosts. To log in, run: gh auth login",
			wantAuthFail: true,
		},
		{
			name:         "genuine_item_not_found_in_keychain",
			runErr:       errors.New("exit status 1"),
			stderr:       "The specified item could not be found in the keychain.",
			wantAuthFail: true,
		},
		{
			name:         "wrong_gh_binary",
			runErr:       errors.New("exit status 2"),
			stderr:       "unknown command \"auth\"",
			wantAuthFail: true,
		},
		{
			name:         "missing_gh_binary",
			runErr:       exec.ErrNotFound,
			wantAuthFail: true,
		},
		{
			name:         "parent_context_canceled",
			parentErr:    context.Canceled,
			cmdErr:       context.Canceled,
			runErr:       errors.New("signal: killed"),
			wantAuthFail: false,
			wantCanceled: true,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := classifyGHTokenError(tc.parentErr, tc.cmdErr, tc.runErr, tc.stderr, tc.stdout, 8*time.Second)
			if err == nil {
				t.Fatal("expected non-nil error")
			}
			if got := errors.Is(err, ErrAuthFailed); got != tc.wantAuthFail {
				t.Fatalf("errors.Is(err, ErrAuthFailed) = %v, want %v (err=%v)", got, tc.wantAuthFail, err)
			}
			if tc.wantDeadline && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("expected context.DeadlineExceeded, got %v", err)
			}
			if tc.wantCanceled && !errors.Is(err, context.Canceled) {
				t.Fatalf("expected context.Canceled, got %v", err)
			}
		})
	}

	if runtime.GOOS == "windows" {
		return
	}

	t.Run("execGHToken_real_scripts", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()

		slowBin := filepath.Join(dir, "gh-slow")
		writeTestExecutable(t, slowBin, "#!/bin/sh\nsleep 5\necho gho_never_reached_123456\n")
		_, err := execGHToken(context.Background(), slowBin, 150*time.Millisecond)
		if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrAuthFailed) {
			t.Fatalf("slow gh script error = %v, want DeadlineExceeded and NOT ErrAuthFailed", err)
		}

		lockedBin := filepath.Join(dir, "gh-locked")
		writeTestExecutable(t, lockedBin, "#!/bin/sh\necho 'security: User interaction is not allowed.' >&2\nexit 1\n")
		_, err = execGHToken(context.Background(), lockedBin, 10*time.Second)
		if err == nil || errors.Is(err, ErrAuthFailed) {
			t.Fatalf("keychain-locked gh script error = %v, want non-nil transient error (NOT ErrAuthFailed)", err)
		}

		unauthBin := filepath.Join(dir, "gh-unauth")
		writeTestExecutable(t, unauthBin, "#!/bin/sh\necho 'no oauth token found for github.com' >&2\nexit 1\n")
		_, err = execGHToken(context.Background(), unauthBin, 10*time.Second)
		if !errors.Is(err, ErrAuthFailed) {
			t.Fatalf("unauthenticated gh script error = %v, want ErrAuthFailed", err)
		}

		okBin := filepath.Join(dir, "gh-ok")
		writeTestExecutable(t, okBin, "#!/bin/sh\necho 'gho_valid_test_token_123456'\n")
		tok, err := execGHToken(context.Background(), okBin, 10*time.Second)
		if err != nil || tok != "gho_valid_test_token_123456" {
			t.Fatalf("valid gh script = (%q, %v), want token", tok, err)
		}
	})
}

func TestGitHubGHTransientTimeoutRetriesInsteadOfCircuitBreak(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gh_tok_recovered_123456" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
			return
		}
		switch r.URL.Path {
		case "/user":
			_, _ = w.Write([]byte(`{"login":"octodev"}`))
		case "/user/repos":
			_, _ = w.Write([]byte(`[{"full_name":"octodev/collie"}]`))
		case "/notifications":
			_, _ = w.Write([]byte(`[]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	var attempts atomic.Int32
	prov := newGitHubProvider()
	prov.baseURL = srv.URL
	prov.httpClient = srv.Client()
	prov.ghTokenFn = func(ctx context.Context) (string, error) {
		switch attempts.Add(1) {
		case 1:
			return "", classifyGHTokenError(nil, context.DeadlineExceeded, errors.New("killed"), "", "", 8*time.Second)
		case 2:
			return "", classifyGHTokenError(nil, nil, errors.New("exit status 1"), "security: User interaction is not allowed.", "", 8*time.Second)
		default:
			return "gh_tok_recovered_123456", nil
		}
	}

	_, mgr, _, _ := newTestForgeEnv(t, prov)
	mgr.backoffSchedule = []time.Duration{20 * time.Millisecond, 40 * time.Millisecond}
	mgr.backoffJitter = 0

	enabled := true
	if _, err := mgr.Save("github", SaveRequest{
		Enabled: &enabled,
		Config:  json.RawMessage(`{"auth_mode":"gh","watch_mentions":true,"configured":true}`),
	}); err != nil {
		t.Fatalf("Save github gh mode: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr.Start(ctx)
	defer mgr.Stop(time.Second)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		h := mgr.Health("github")
		if h.State == HealthError {
			t.Fatalf("transient gh timeout/keychain lock falsely circuit-broke into HealthError: %+v", h)
		}
		if h.State == HealthConnected {
			if !strings.Contains(h.Detail, "octodev") {
				t.Fatalf("unexpected connected detail: %+v", h)
			}
			if attempts.Load() < 3 {
				t.Fatalf("expected >=3 token attempts before connecting, got %d", attempts.Load())
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for github to recover via transient backoff, health=%+v attempts=%d", mgr.Health("github"), attempts.Load())
}

func TestGitHubGHAuthCircuitBreakHalfOpenAutoRecovery(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gh_tok_relogin_987654" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
			return
		}
		switch r.URL.Path {
		case "/user":
			_, _ = w.Write([]byte(`{"login":"octodev"}`))
		case "/user/repos":
			_, _ = w.Write([]byte(`[{"full_name":"octodev/collie"}]`))
		case "/notifications":
			_, _ = w.Write([]byte(`[]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	var attempts atomic.Int32
	prov := newGitHubProvider()
	prov.baseURL = srv.URL
	prov.httpClient = srv.Client()
	prov.ghTokenFn = func(ctx context.Context) (string, error) {
		n := attempts.Add(1)
		if n <= 2 {
			return "", classifyGHTokenError(nil, nil, errors.New("exit status 1"), "no oauth token found for github.com", "", 8*time.Second)
		}
		return "gh_tok_relogin_987654", nil
	}

	_, mgr, adapter, _ := newTestForgeEnv(t, prov)
	mgr.authHalfOpenInterval = 40 * time.Millisecond

	// Verify half-open eligibility: gh/cli -> true, pat -> false.
	if !adapter.SupportsAuthHalfOpen(IntegrationConfig{Config: json.RawMessage(`{"auth_mode":"gh"}`)}) {
		t.Fatal("expected SupportsAuthHalfOpen=true for gh auth mode")
	}
	if adapter.SupportsAuthHalfOpen(IntegrationConfig{Config: json.RawMessage(`{"auth_mode":"pat"}`)}) {
		t.Fatal("expected SupportsAuthHalfOpen=false for static pat auth mode")
	}
	cliAdapter := newGitForgeAdapter(nil, nil, &CLIProvider{spec: CLIProviderSpec{Kind: "cli-test", Name: "CLI"}})
	if !cliAdapter.SupportsAuthHalfOpen(IntegrationConfig{Config: json.RawMessage(`{}`)}) {
		t.Fatal("expected SupportsAuthHalfOpen=true for CLIProvider default cli auth mode")
	}

	enabled := true
	if _, err := mgr.Save("github", SaveRequest{
		Enabled: &enabled,
		Config:  json.RawMessage(`{"auth_mode":"gh","watch_mentions":true,"configured":true}`),
	}); err != nil {
		t.Fatalf("Save github gh mode: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr.Start(ctx)
	defer mgr.Stop(time.Second)

	// 1) Must first enter HealthError when gh is genuinely logged out.
	seenError := false
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		h := mgr.Health("github")
		if h.State == HealthError {
			seenError = true
		}
		if seenError && h.State == HealthConnected {
			if h.LastError != "" || h.LastOKAt == nil || !strings.Contains(h.Detail, "octodev") {
				t.Fatalf("unexpected recovered health: %+v", h)
			}
			if got := attempts.Load(); got < 3 {
				t.Fatalf("expected >=3 attempts (initial + failed half-open + recovered half-open), got %d", got)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected HealthError -> half-open HealthConnected recovery (seenError=%v, health=%+v, attempts=%d)", seenError, mgr.Health("github"), attempts.Load())
}

func TestExtractGitHubIssueCommentID(t *testing.T) {
	t.Parallel()
	cases := []struct {
		url  string
		want string
	}{
		{"https://api.github.com/repos/octodev/collie/issues/comments/2847391042", "2847391042"},
		{"https://gh.example.com/api/v3/repos/octodev/collie/issues/comments/99?foo=1", "99"},
		{"https://github.com/octodev/collie/pull/42#issuecomment-2847391042", "2847391042"},
		{"https://github.com/octodev/collie/issues/42#issuecomment-12345?x=1", "12345"},
		{"https://api.github.com/repos/octodev/collie/pulls/comments/2847391042", ""},
		{"https://api.github.com/repos/octodev/collie/pulls/42", ""},
		{"https://api.github.com/repos/octodev/collie/issues/42", ""},
		{"https://api.github.com/repos/octodev/collie/issues/comments/2847391042/reactions", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := extractGitHubIssueCommentID(tc.url); got != tc.want {
			t.Errorf("extractGitHubIssueCommentID(%q) = %q, want %q", tc.url, got, tc.want)
		}
	}
}

func TestForgeSelfCommentTrackerTTLAndRingBound(t *testing.T) {
	t.Parallel()
	base := time.Date(2026, 12, 31, 4, 0, 0, 0, time.UTC)
	tr := newForgeSelfCommentTracker(10*time.Minute, 3)

	// Invalid/empty keys must never be stored.
	tr.Record("github", "octodev/collie", 42, "", base, base)
	tr.Record("github", "octodev/collie", 0, "100", base, base)
	if tr.MatchDirect("github", "octodev/collie", 42, "", base) {
		t.Fatal("empty comment_id must never match")
	}

	// Ring eviction keeps newest 3 entries; case-insensitive repo matches.
	tr.Record("github", "OctoDev/Collie", 42, "101", base, base)
	tr.Record("github", "octodev/collie", 42, "102", base.Add(time.Second), base.Add(time.Second))
	tr.Record("github", "octodev/collie", 42, "103", base.Add(2*time.Second), base.Add(2*time.Second))
	tr.Record("github", "octodev/collie", 42, "104", base.Add(3*time.Second), base.Add(3*time.Second))

	if tr.MatchDirect("github", "octodev/collie", 42, "101", base.Add(4*time.Second)) {
		t.Fatal("oldest comment 101 should have been evicted from bounded ring")
	}
	if !tr.MatchDirect("github", "octodev/collie", 42, "102", base.Add(4*time.Second)) ||
		!tr.MatchDirect("github", "OCTODEV/COLLIE", 42, "104", base.Add(4*time.Second)) {
		t.Fatal("retained comments 102 and 104 should match case-insensitively")
	}

	// Zero notifAt MUST fail-open (never swallow).
	if tr.MatchNotification("github", "octodev/collie", 42, "104", "comment", time.Time{}, base.Add(time.Minute), true) {
		t.Fatal("zero notifAt must fail-open and never be swallowed")
	}

	// Non-comment reasons, out-of-window skew (> +3s or < -1s), and other comment_ids MUST NOT match.
	if tr.MatchNotification("github", "octodev/collie", 42, "104", "review_requested", base.Add(4*time.Second), base.Add(time.Minute), true) {
		t.Fatal("review_requested notification must never be swallowed")
	}
	if tr.MatchNotification("github", "octodev/collie", 42, "104", "state_change", base.Add(4*time.Second), base.Add(time.Minute), true) {
		t.Fatal("state_change notification must never be swallowed")
	}
	if tr.MatchNotification("github", "octodev/collie", 42, "104", "comment", base.Add(7*time.Second), base.Add(time.Minute), true) {
		t.Fatal("notification >3s after comment created_at must never be swallowed")
	}
	if tr.MatchNotification("github", "octodev/collie", 42, "104", "comment", base.Add(1*time.Second), base.Add(time.Minute), true) {
		t.Fatal("notification >1s before comment created_at must never be swallowed")
	}
	if tr.MatchNotification("github", "octodev/collie", 42, "105", "comment", base.Add(4*time.Second), base.Add(time.Minute), true) {
		t.Fatal("different comment_id must never be swallowed")
	}

	// Read-only peek (consume=false) matches within tight skew without locking NotifAbsorbedAt.
	if !tr.MatchNotification("github", "octodev/collie", 42, "104", "comment", base.Add(4*time.Second), base.Add(time.Minute), false) {
		t.Fatal("peek within skew should match")
	}
	// Live consume locks onto exact updated_at (base+4s):
	//   - exact same updated_at still matches (idempotent for unchanged snapshot),
	//   - any subsequent update on the same comment_id even +1s later (base+5s, still inside +3s!) MUST pass through.
	if !tr.MatchNotification("github", "octodev/collie", 42, "104", "comment", base.Add(4*time.Second), base.Add(time.Minute), true) {
		t.Fatal("first live notification within tight skew should be absorbed")
	}
	if !tr.MatchNotification("github", "octodev/collie", 42, "104", "comment", base.Add(4*time.Second), base.Add(time.Minute), true) {
		t.Fatal("exact same (comment_id, updated_at) snapshot should still match")
	}
	if tr.MatchNotification("github", "octodev/collie", 42, "104", "comment", base.Add(5*time.Second), base.Add(time.Minute), true) {
		t.Fatal("second notification with different updated_at on same comment_id must NOT be swallowed")
	}
	// Concurrent race smoke test across Record, MatchDirect, and MatchNotification.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			cid := fmt.Sprintf("conc-%d", i%3)
			for j := 0; j < 20; j++ {
				ts := base.Add(time.Duration(j) * time.Second)
				tr.Record("github", "octodev/collie", 42, cid, ts, ts)
				_ = tr.MatchDirect("github", "octodev/collie", 42, cid, ts.Add(time.Second))
				_ = tr.MatchNotification("github", "octodev/collie", 42, cid, "comment", ts.Add(time.Second), ts.Add(2*time.Second), j%2 == 0)
			}
		}()
	}
	wg.Wait()

	// TTL expiry drops entry.
	tr.Record("github", "octodev/collie", 42, "104", base.Add(3*time.Second), base.Add(3*time.Second))
	afterTTL := base.Add(11 * time.Minute)
	if tr.MatchDirect("github", "octodev/collie", 42, "104", afterTTL) {
		t.Fatal("expired comment should not match after TTL")
	}
}

func TestGitHubSelfCommentEchoPollerAbsorbsOwnAndKeepsOthers(t *testing.T) {
	t.Parallel()
	base := time.Date(2026, 12, 31, 4, 0, 0, 0, time.UTC)
	var curNow atomic.Int64
	curNow.Store(base.UnixNano())

	var phase atomic.Int32 // 0=prime, 1=self-echo, 2=others-follow-up
	var pollStageSeen atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user":
			_, _ = w.Write([]byte(`{"login":"octodev"}`))
		case "/user/repos":
			_, _ = w.Write([]byte(`[{"full_name":"octodev/collie"}]`))
		case "/repos/octodev/collie/issues/42/comments":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(fmt.Sprintf(`{
				"id": 9001001,
				"html_url": "https://github.com/octodev/collie/pull/42#issuecomment-9001001",
				"created_at": %q,
				"updated_at": %q
			}`, base.Add(10*time.Second).Format(time.RFC3339), base.Add(10*time.Second).Format(time.RFC3339))))
		case "/notifications":
			w.Header().Set("X-Poll-Interval", "1")
			p := phase.Load()
			switch p {
			case 0:
				_, _ = w.Write([]byte(`[]`))
			case 1:
				pollStageSeen.Store(1)
				// Real GitHub self-echo: /notifications has NO author field, reason="comment",
				// latest_comment_url points to our exact comment 9001001, updated_at is +1s after created_at.
				_, _ = w.Write([]byte(fmt.Sprintf(`[
					{
						"id": "notif-42",
						"reason": "comment",
						"updated_at": %q,
						"repository": {"full_name": "octodev/collie"},
						"subject": {
							"title": "Harden approval checks",
							"url": "https://api.github.com/repos/octodev/collie/pulls/42",
							"latest_comment_url": "https://api.github.com/repos/octodev/collie/issues/comments/9001001",
							"type": "PullRequest"
						}
					}
				]`, base.Add(11*time.Second).Format(time.RFC3339))))
			case 2:
				pollStageSeen.Store(2)
				// Follow-up events from others MUST NEVER be swallowed:
				// 1) New comment 9001002 posted even in the exact same second (+11s)
				// 2) review_requested even while latest_comment_url still references 9001001
				// 3) Second update (+12s, just +1s after absorbed +11s and still inside 3s window!)
				//    with same comment_id 9001001 (e.g. PR close/merge or comment-less review)
				// 4) Notification with missing/zero updated_at (must fail-open)
				_, _ = w.Write([]byte(fmt.Sprintf(`[
					{
						"id": "notif-42-newcomment",
						"reason": "comment",
						"updated_at": %q,
						"repository": {"full_name": "octodev/collie"},
						"subject": {
							"title": "Harden approval checks",
							"url": "https://api.github.com/repos/octodev/collie/pulls/42",
							"latest_comment_url": "https://api.github.com/repos/octodev/collie/issues/comments/9001002",
							"type": "PullRequest"
						}
					},
					{
						"id": "notif-42-review",
						"reason": "review_requested",
						"updated_at": %q,
						"repository": {"full_name": "octodev/collie"},
						"subject": {
							"title": "Harden approval checks",
							"url": "https://api.github.com/repos/octodev/collie/pulls/42",
							"latest_comment_url": "https://api.github.com/repos/octodev/collie/issues/comments/9001001",
							"type": "PullRequest"
						}
					},
					{
						"id": "notif-42-second-update",
						"reason": "comment",
						"updated_at": %q,
						"repository": {"full_name": "octodev/collie"},
						"subject": {
							"title": "Harden approval checks",
							"url": "https://api.github.com/repos/octodev/collie/pulls/42",
							"latest_comment_url": "https://api.github.com/repos/octodev/collie/issues/comments/9001001",
							"type": "PullRequest"
						}
					},
					{
						"id": "notif-42-zero-time",
						"reason": "comment",
						"updated_at": "",
						"repository": {"full_name": "octodev/collie"},
						"subject": {
							"title": "Harden approval checks",
							"url": "https://api.github.com/repos/octodev/collie/pulls/42",
							"latest_comment_url": "https://api.github.com/repos/octodev/collie/issues/comments/9001001",
							"type": "PullRequest"
						}
					}
				]`,
					base.Add(11*time.Second).Format(time.RFC3339),
					base.Add(12*time.Second).Format(time.RFC3339),
					base.Add(12*time.Second).Format(time.RFC3339),
				)))
			}
		case "/repos/octodev/collie/events":
			p := phase.Load()
			switch p {
			case 1:
				// Repo IssueCommentEvent echoing comment 9001001 under a non-self actor
				// (verifies comment_id echo filter works independently of selfUser).
				_, _ = w.Write([]byte(fmt.Sprintf(`[
					{
						"id": "evt-echo-9001001",
						"type": "IssueCommentEvent",
						"created_at": %q,
						"actor": {"login": "relay-account", "type": "User"},
						"payload": {
							"action": "created",
							"issue": {"number": 42, "title": "Harden approval checks", "pull_request": {}, "html_url": "https://github.com/octodev/collie/pull/42"},
							"comment": {"id": 9001001, "body": "Thanks for the review!", "html_url": "https://github.com/octodev/collie/pull/42#issuecomment-9001001"}
						}
					}
				]`, base.Add(10*time.Second).Format(time.RFC3339))))
			case 2:
				// New commit push (PullRequestEvent synchronize) right after our comment MUST pass through!
				_, _ = w.Write([]byte(fmt.Sprintf(`[
					{
						"id": "evt-commit-sync-42",
						"type": "PullRequestEvent",
						"created_at": %q,
						"actor": {"login": "contributor1", "type": "User"},
						"payload": {
							"action": "synchronize",
							"pull_request": {"number": 42, "title": "Harden approval checks", "html_url": "https://github.com/octodev/collie/pull/42"}
						}
					}
				]`, base.Add(12*time.Second).Format(time.RFC3339))))
			default:
				_, _ = w.Write([]byte(`[]`))
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	prov := newGitHubProvider()
	prov.baseURL = srv.URL
	prov.httpClient = srv.Client()
	prov.ghTokenFn = func(ctx context.Context) (string, error) { return "gh_tok_echo_test_123456", nil }

	sp, mgr, adapter, _ := newTestForgeEnv(t, prov)
	mgr.nowFn = func() time.Time { return time.Unix(0, curNow.Load()).UTC() }
	adapter.nowFn = nil // share mgr.nowFn

	enabled := true
	if _, err := mgr.Save("github", SaveRequest{
		Enabled: &enabled,
		Config:  json.RawMessage(`{"auth_mode":"gh","watch_mentions":true,"repos":["octodev/collie"],"events":{"pr":true,"issue":true,"ci":false},"handle_mode":"advise","configured":true}`),
	}); err != nil {
		t.Fatalf("Save github: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr.Start(ctx)
	defer mgr.Stop(time.Second)

	waitUntil(t, 3*time.Second, "github primed and connected", func() bool {
		return mgr.Health("github").State == HealthConnected && parseForgeCursor(mgr.Cursor("github")).Initialized
	})

	// Post our own confirmed comment at base+10s.
	curNow.Store(base.Add(10 * time.Second).UnixNano())
	res, err := adapter.PostComment(ctx, ForgeCommentTarget{Repo: "octodev/collie", Number: 42}, "Thanks for the review!")
	if err != nil {
		t.Fatalf("PostComment: %v", err)
	}
	if res.CommentID != "9001001" || !res.CreatedAt.Equal(base.Add(10*time.Second)) {
		t.Fatalf("unexpected PostComment result: %+v", res)
	}

	// Advance clock by 60s and serve the self-comment echo poll (phase 1).
	curNow.Store(base.Add(70 * time.Second).UnixNano())
	phase.Store(1)
	waitUntil(t, 3*time.Second, "phase 1 self-echo poll observed", func() bool {
		if pollStageSeen.Load() < 1 {
			return false
		}
		var n int
		_ = sp.db.QueryRow(`SELECT COUNT(*) FROM integration_dedup WHERE source = 'github' AND dedup_key LIKE 'gh:notif:notif-42:%'`).Scan(&n)
		return n == 1
	})
	// Give poll loop a brief tick to settle any emissions; there MUST be 0 triggers.
	time.Sleep(40 * time.Millisecond)
	sp.mu.Lock()
	gotPhase1 := len(sp.st.Triggers)
	sp.mu.Unlock()
	if gotPhase1 != 0 {
		t.Fatalf("expected 0 triggers after self-comment echo poll, got %d", gotPhase1)
	}

	// Read-only SamplePull must also hide the self-comment echo without writing extra dedup rows.
	var dedupBefore int
	_ = sp.db.QueryRow(`SELECT COUNT(*) FROM integration_dedup`).Scan(&dedupBefore)
	samples, err := adapter.SamplePull(ctx, mgr.ConfigSnapshot("github"), 5)
	if err != nil {
		t.Fatalf("SamplePull: %v", err)
	}
	if len(samples) != 0 {
		t.Fatalf("expected SamplePull to filter self-comment echo, got %+v", samples)
	}
	var dedupAfter int
	_ = sp.db.QueryRow(`SELECT COUNT(*) FROM integration_dedup`).Scan(&dedupAfter)
	if dedupAfter != dedupBefore {
		t.Fatalf("SamplePull mutated integration_dedup: before=%d after=%d", dedupBefore, dedupAfter)
	}

	// Switch to phase 2: other users' new comment, review_requested, second update on same
	// comment_id (+1s later!), zero-time notification, and new commit push MUST ALL be delivered.
	curNow.Store(base.Add(130 * time.Second).UnixNano())
	phase.Store(2)
	waitUntil(t, 3*time.Second, "phase 2 genuine events delivered", func() bool {
		sp.mu.Lock()
		n := len(sp.st.Triggers)
		sp.mu.Unlock()
		return n >= 5
	})

	sp.mu.Lock()
	keys := make(map[string]bool, len(sp.st.Triggers))
	for _, tr := range sp.st.Triggers {
		keys[tr.Key] = true
	}
	sp.mu.Unlock()

	for _, wantKey := range []string{
		"gh:notif:notif-42-newcomment:" + base.Add(11*time.Second).Format(time.RFC3339),
		"gh:notif:notif-42-review:" + base.Add(12*time.Second).Format(time.RFC3339),
		"gh:notif:notif-42-second-update:" + base.Add(12*time.Second).Format(time.RFC3339),
		"gh:notif:notif-42-zero-time:",
		"gh:evt:evt-commit-sync-42",
	} {
		if !keys[wantKey] {
			t.Fatalf("expected genuine trigger %q to pass through, got keys=%v", wantKey, keys)
		}
	}
}

func TestGitHubSelfCommentEchoWebhookAndCrossRouterPaneForgeComment(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC().Truncate(time.Second)

	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/octodev/collie/issues/42/comments":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(fmt.Sprintf(`{
				"id": 9002001,
				"html_url": "https://github.com/octodev/collie/pull/42#issuecomment-9002001",
				"created_at": %q
			}`, now.Format(time.RFC3339))))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ghSrv.Close()

	hub := newTestPeerHub(t, "gh-webhook-echo")
	prov := newGitHubProvider()
	prov.baseURL = ghSrv.URL
	prov.httpClient = ghSrv.Client()
	prov.ghTokenFn = func(ctx context.Context) (string, error) { return "gh_tok_webhook_test_123", nil }
	hub.sup.integrations.Register(newGitForgeAdapter(hub.sup, hub.sup.integrations, prov))
	enabled := false
	if _, err := hub.sup.integrations.Save("github", SaveRequest{
		Enabled: &enabled,
		Config:  json.RawMessage(`{"auth_mode":"gh","watch_mentions":true,"configured":true}`),
	}); err != nil {
		t.Fatalf("Save github: %v", err)
	}

	// End-to-end Fix 1 + Fix 2: old router pane wA6F:p1 drafts forge_comment card,
	// router switches to wA7B:p1, human approves, new router pane posts comment via HTTP API.
	hub.sup.mu.Lock()
	hub.sup.recordCanonicalRouterLaunchLocked("wA6F:p1", "claude", "sess-old", now)
	hub.sup.st.Workers["wk-1"] = &Worker{
		ID: "w1", Name: "wk-1", Kind: "codex", Thread: mainThread,
		PaneID: "wB1C:p2", Session: "sess-wk", Status: workerStatusWorking,
	}
	hub.sup.mu.Unlock()

	entryID, _ := createReplyApprovalCard(t, hub, map[string]any{
		"text":            "Post PR #42 comment?",
		"pane":            "wA6F:p1",
		"options":         []string{"Post", "Cancel"},
		"approval_action": approvalActionForgeComment,
		"approval_target": "github:octodev/collie#42",
	})
	actRec := activateReplyApprovalCard(t, hub, entryID, "Post")

	hub.sup.mu.Lock()
	hub.sup.recordCanonicalRouterLaunchLocked("wA7B:p1", "codex", "sess-new", now.Add(time.Second))
	hub.sup.mu.Unlock()

	// Worker pane trying to post with router's token is rejected (403) and does not burn token.
	if r, b := doOwnerReqWithHeaders(t, hub, "POST", "/api/super/integrations/github/comment", map[string]any{
		"thread":  "github:octodev/collie#42",
		"body":    "Ship it!",
		"confirm": actRec.Token,
	}, map[string]string{headerColliePaneID: "wB1C:p2"}); r.StatusCode != http.StatusForbidden {
		t.Fatalf("worker pane forge comment expected 403, got %d %s", r.StatusCode, b)
	}

	// Paired remote machine spoofing bare active router pane wA7B:p1 on forge comment MUST be rejected (403).
	const remoteMachineTok = "tok-gh-forge-remote-machine"
	remoteMachineHash := hashToken(remoteMachineTok)
	hub.srv.auths.mu.Lock()
	hub.srv.auths.devices[remoteMachineHash] = &Device{
		ID: "dev-gh-remote", Name: "remote-cli", Kind: "machine", Hash: remoteMachineHash,
	}
	hub.srv.auths.mu.Unlock()
	if rawBody, err := json.Marshal(map[string]any{
		"thread":  "github:octodev/collie#42",
		"body":    "Ship it!",
		"confirm": actRec.Token,
	}); err == nil {
		req, _ := http.NewRequest(http.MethodPost, hub.http.URL+"/api/super/integrations/github/comment", strings.NewReader(string(rawBody)))
		req.Header.Set("Authorization", "Bearer "+remoteMachineTok)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(headerColliePaneID, "wA7B:p1")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("remote machine forge comment req: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("remote machine spoofing router pane on forge comment expected 403, got %d", resp.StatusCode)
		}
	}

	// New active router pane wA7B:p1 posts successfully and records self-comment 9002001.
	rPost, bPost := doOwnerReqWithHeaders(t, hub, "POST", "/api/super/integrations/github/comment", map[string]any{
		"thread":  "github:octodev/collie#42",
		"body":    "Ship it!",
		"confirm": actRec.Token,
	}, map[string]string{headerColliePaneID: "wA7B:p1"})
	if rPost.StatusCode != http.StatusOK || !strings.Contains(string(bPost), `"comment_id":"9002001"`) {
		t.Fatalf("active new router pane forge comment expected 200 with comment_id 9002001, got %d %s", rPost.StatusCode, bPost)
	}

	sendWebhook := func(event, delivery string, payload map[string]any) (*http.Response, []byte) {
		t.Helper()
		return doOwnerReqWithHeaders(t, hub, "POST", "/hooks/github", payload, map[string]string{
			"X-GitHub-Event":    event,
			"X-GitHub-Delivery": delivery,
		})
	}

	// 1) Webhook echoing our exact created comment 9002001 -> silently absorbed, 0 triggers added.
	hub.sup.mu.Lock()
	baseTrigs := len(hub.sup.st.Triggers)
	hub.sup.mu.Unlock()

	rEcho, bEcho := sendWebhook("issue_comment", "deliv-echo-1", map[string]any{
		"action":     "created",
		"repository": map[string]any{"full_name": "octodev/collie"},
		"issue":      map[string]any{"number": 42, "title": "PR 42"},
		"comment":    map[string]any{"id": 9002001, "body": "Ship it!", "html_url": "https://github.com/octodev/collie/pull/42#issuecomment-9002001"},
		"sender":     map[string]any{"login": "octodev"},
	})
	if rEcho.StatusCode != http.StatusAccepted || !strings.Contains(string(bEcho), `"ignored":"self_comment_echo"`) {
		t.Fatalf("self-comment webhook expected 202 ignored=self_comment_echo, got %d %s", rEcho.StatusCode, bEcho)
	}
	hub.sup.mu.Lock()
	afterEchoTrigs := len(hub.sup.st.Triggers)
	hub.sup.mu.Unlock()
	if afterEchoTrigs != baseTrigs {
		t.Fatalf("self-comment webhook must not ingest trigger: before=%d after=%d", baseTrigs, afterEchoTrigs)
	}

	// 2) Someone else's new comment 9002002 right after -> MUST be ingested!
	if r, b := sendWebhook("issue_comment", "deliv-other-2", map[string]any{
		"action":     "created",
		"repository": map[string]any{"full_name": "octodev/collie"},
		"issue":      map[string]any{"number": 42, "title": "PR 42"},
		"comment":    map[string]any{"id": 9002002, "body": "One more tweak", "html_url": "https://github.com/octodev/collie/pull/42#issuecomment-9002002"},
		"sender":     map[string]any{"login": "reviewer2"},
	}); r.StatusCode != http.StatusAccepted || strings.Contains(string(b), `"ignored"`) || !strings.Contains(string(b), `"trigger"`) {
		t.Fatalf("other comment webhook expected trigger ingestion, got %d %s", r.StatusCode, b)
	}

	// 3) Edit action on 9002001 -> NOT swallowed (only action=created is self-echo).
	if r, b := sendWebhook("issue_comment", "deliv-edit-3", map[string]any{
		"action":     "edited",
		"repository": map[string]any{"full_name": "octodev/collie"},
		"issue":      map[string]any{"number": 42, "title": "PR 42"},
		"comment":    map[string]any{"id": 9002001, "body": "Edited", "html_url": "https://github.com/octodev/collie/pull/42#issuecomment-9002001"},
		"sender":     map[string]any{"login": "maintainer"},
	}); r.StatusCode != http.StatusAccepted || strings.Contains(string(b), `"ignored"`) || !strings.Contains(string(b), `"trigger"`) {
		t.Fatalf("edited comment webhook expected trigger ingestion, got %d %s", r.StatusCode, b)
	}

	// 4) New commit push (pull_request synchronize) right after -> MUST be ingested!
	if r, b := sendWebhook("pull_request", "deliv-sync-4", map[string]any{
		"action":       "synchronize",
		"repository":   map[string]any{"full_name": "octodev/collie"},
		"pull_request": map[string]any{"number": 42, "title": "PR 42", "html_url": "https://github.com/octodev/collie/pull/42"},
		"sender":       map[string]any{"login": "contributor1"},
	}); r.StatusCode != http.StatusAccepted || strings.Contains(string(b), `"ignored"`) || !strings.Contains(string(b), `"trigger"`) {
		t.Fatalf("pull_request synchronize webhook expected trigger ingestion, got %d %s", r.StatusCode, b)
	}

	// 5) Same comment_id on a different PR #43 -> MUST NOT be swallowed!
	if r, b := sendWebhook("issue_comment", "deliv-otherpr-5", map[string]any{
		"action":     "created",
		"repository": map[string]any{"full_name": "octodev/collie"},
		"issue":      map[string]any{"number": 43, "title": "PR 43"},
		"comment":    map[string]any{"id": 9002001, "body": "Different PR", "html_url": "https://github.com/octodev/collie/pull/43#issuecomment-9002001"},
		"sender":     map[string]any{"login": "reviewer2"},
	}); r.StatusCode != http.StatusAccepted || strings.Contains(string(b), `"ignored"`) || !strings.Contains(string(b), `"trigger"`) {
		t.Fatalf("different PR webhook expected trigger ingestion, got %d %s", r.StatusCode, b)
	}
}
