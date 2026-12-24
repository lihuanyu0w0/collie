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
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func writeHookTestPlugin(t *testing.T, collieDir, id string, mf LocalPluginManifest) string {
	t.Helper()
	if mf.SchemaVersion == 0 {
		mf.SchemaVersion = 2
	}
	if mf.ID == "" {
		mf.ID = id
	}
	if mf.Name == "" {
		mf.Name = id
	}
	if mf.Description == "" {
		mf.Description = "Test hook plugin " + id
	}
	if mf.Kind == "" {
		mf.Kind = "service"
	}
	if mf.Version == "" {
		mf.Version = "1.0.0"
	}
	dir := filepath.Join(collieDir, "plugins", id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir plugin dir: %v", err)
	}
	raw, err := json.MarshalIndent(mf, "", "  ")
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), raw, 0o600); err != nil {
		t.Fatalf("write plugin.json: %v", err)
	}
	return dir
}

func TestValidatePluginHooks(t *testing.T) {
	valid := &LocalPluginHooks{
		RouterContext: &LocalPluginHookSpec{
			File:     "prompts/router.md",
			MaxBytes: 1024,
		},
		RoutineSignals: &LocalPluginHookSpec{
			Events:    []string{"morning_brief", "weekly_review", "stale_followup", "proactive_checkin"},
			Path:      "/hooks/routine-signals",
			TimeoutMS: 2500,
		},
		DreamPre: &LocalPluginHookSpec{
			Path:      "/hooks/dream-pre",
			TimeoutMS: 4000,
		},
		DreamPost: &LocalPluginHookSpec{
			Cmd:       []string{"${PLUGIN_DIR}/bin/post.sh"},
			TimeoutMS: 8000,
		},
	}
	if err := validatePluginHooks(valid); err != nil {
		t.Fatalf("expected valid hooks, got error: %v", err)
	}

	cases := []struct {
		name  string
		hooks *LocalPluginHooks
	}{
		{
			name: "missing transport",
			hooks: &LocalPluginHooks{
				RouterContext: &LocalPluginHookSpec{MaxBytes: 512},
			},
		},
		{
			name: "mutually exclusive transports",
			hooks: &LocalPluginHooks{
				RouterContext: &LocalPluginHookSpec{File: "a.md", Path: "/ctx"},
			},
		},
		{
			name: "file traversal rejected",
			hooks: &LocalPluginHooks{
				RouterContext: &LocalPluginHookSpec{File: "../escape.md"},
			},
		},
		{
			name: "absolute file path rejected",
			hooks: &LocalPluginHooks{
				DreamPre: &LocalPluginHookSpec{File: "/etc/passwd"},
			},
		},
		{
			name: "file not allowed on routine_signals",
			hooks: &LocalPluginHooks{
				RoutineSignals: &LocalPluginHookSpec{File: "sig.json", Events: []string{"morning_brief"}},
			},
		},
		{
			name: "file not allowed on dream_post",
			hooks: &LocalPluginHooks{
				DreamPost: &LocalPluginHookSpec{File: "post.json"},
			},
		},
		{
			name: "invalid http path",
			hooks: &LocalPluginHooks{
				DreamPre: &LocalPluginHookSpec{Path: "http://evil.example/hook"},
			},
		},
		{
			name: "shell metacharacters in cmd",
			hooks: &LocalPluginHooks{
				DreamPost: &LocalPluginHookSpec{Cmd: []string{"sh -c echo"}},
			},
		},
		{
			name: "timeout exceeds hook cap",
			hooks: &LocalPluginHooks{
				RouterContext: &LocalPluginHookSpec{Path: "/ctx", TimeoutMS: 5000},
			},
		},
		{
			name: "max_bytes exceeds router_context cap",
			hooks: &LocalPluginHooks{
				RouterContext: &LocalPluginHookSpec{File: "a.md", MaxBytes: 4096},
			},
		},
		{
			name: "max_bytes rejected on dream_pre",
			hooks: &LocalPluginHooks{
				DreamPre: &LocalPluginHookSpec{File: "a.md", MaxBytes: 1024},
			},
		},
		{
			name: "routine_signals missing events",
			hooks: &LocalPluginHooks{
				RoutineSignals: &LocalPluginHookSpec{Path: "/sig"},
			},
		},
		{
			name: "routine_signals unsupported event",
			hooks: &LocalPluginHooks{
				RoutineSignals: &LocalPluginHookSpec{Path: "/sig", Events: []string{"unknown_routine"}},
			},
		},
		{
			name: "events rejected on router_context",
			hooks: &LocalPluginHooks{
				RouterContext: &LocalPluginHookSpec{File: "a.md", Events: []string{"morning_brief"}},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := validatePluginHooks(tc.hooks); err == nil {
				t.Fatalf("expected validation error for %s, got nil", tc.name)
			}
		})
	}
}

func TestPluginHooksStrictValidateAndUpdateDiff(t *testing.T) {
	home := t.TempDir()
	collieDir := filepath.Join(home, ".collie")
	pluginDir := filepath.Join(home, "sample-hook-plugin")
	if err := os.MkdirAll(pluginDir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw := `{
		"schema_version": 2,
		"id": "sample-hook",
		"name": "Sample Hook",
		"description": "Strict unknown key test",
		"kind": "service",
		"version": "1.0.0",
		"permissions": { "access": "read_only" },
		"hooks": {
			"router_context": { "file": "ctx.md", "unknown_opt": true },
			"extra_hook": { "file": "x.md" }
		}
	}`
	if err := os.WriteFile(filepath.Join(pluginDir, "plugin.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	results, err := ValidatePluginDir(pluginDir, collieDir, home, true)
	if err != nil {
		t.Fatalf("ValidatePluginDir: %v", err)
	}
	if len(results) != 1 || results[0].Valid {
		t.Fatalf("expected strict validation to fail on unknown hook fields: %+v", results)
	}

	// Verify computePluginManifestDiff requires confirmation on hook add/modify.
	mgr := newLocalPluginManager(collieDir, home, nil, nil, nil)
	oldMF := &LocalPluginManifest{
		SchemaVersion: 2,
		ID:            "p1",
		Name:          "P1",
		Description:   "d",
		Kind:          "service",
		Version:       "1.0.0",
	}
	newMF := &LocalPluginManifest{
		SchemaVersion: 2,
		ID:            "p1",
		Name:          "P1",
		Description:   "d",
		Kind:          "service",
		Version:       "1.1.0",
		Hooks: &LocalPluginHooks{
			RouterContext: &LocalPluginHookSpec{File: "ctx.md"},
		},
	}
	diffAdd := mgr.computePluginManifestDiff(oldMF, newMF)
	if !diffAdd.HasChanges || !diffAdd.RequiresConfirmation {
		t.Fatalf("expected adding hook to require confirmation: %+v", diffAdd)
	}

	modMF := *newMF
	modMF.Hooks = &LocalPluginHooks{
		RouterContext: &LocalPluginHookSpec{File: "ctx2.md"},
	}
	diffMod := mgr.computePluginManifestDiff(newMF, &modMF)
	if !diffMod.HasChanges || !diffMod.RequiresConfirmation {
		t.Fatalf("expected modifying hook to require confirmation: %+v", diffMod)
	}

	diffRm := mgr.computePluginManifestDiff(newMF, oldMF)
	if !diffRm.HasChanges || diffRm.RequiresConfirmation {
		t.Fatalf("expected removing hook to record change without forcing confirmation: %+v", diffRm)
	}
}

func TestPluginHooksTruncationUTF8AndRedaction(t *testing.T) {
	secrets, err := openSecretStore(t.TempDir())
	if err != nil {
		t.Fatalf("openSecretStore: %v", err)
	}
	if err := secrets.Update("plugin:alpha", map[string]string{"MY_TOKEN": "super-secret-value-999"}); err != nil {
		t.Fatalf("secrets.Update: %v", err)
	}

	// Multi-byte UTF-8 truncation must stay valid UTF-8 and <= maxBytes.
	cjk := strings.Repeat("中文字段测试", 100) // 1800 bytes
	trimmed := truncateHookUTF8Bytes(cjk, 64)
	if !utf8.ValidString(trimmed) {
		t.Fatalf("truncated string is not valid UTF-8: %q", trimmed)
	}
	if len(trimmed) > 64 {
		t.Fatalf("truncated length %d exceeds 64 bytes", len(trimmed))
	}
	if !strings.HasSuffix(trimmed, localPluginHookTruncateSuffix) {
		t.Fatalf("expected truncation suffix, got %q", trimmed)
	}

	// Secret redaction must scrub SecretStore values, Bearer tokens, and KV secrets.
	raw := "key=super-secret-value-999 Authorization: Bearer abcdefgh12345678 api_key=my_api_key_98765 ghp-1234567890abcdef"
	clean := sanitizeHookText(secrets, raw, 512)
	for _, leaked := range []string{"super-secret-value-999", "abcdefgh12345678", "my_api_key_98765", "ghp-1234567890abcdef"} {
		if strings.Contains(clean, leaked) {
			t.Fatalf("expected secret %q to be redacted, got %q", leaked, clean)
		}
	}
}

func TestPluginHooksRouterContextBudgetsAndIsolation(t *testing.T) {
	home := t.TempDir()
	collieDir := filepath.Join(home, ".collie")

	// Fast HTTP plugin returning oversized (>2 KiB) text.
	fastSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/hooks/ctx" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("Fast plugin header\n" + strings.Repeat("中文内容", 600)))
	}))
	defer fastSrv.Close()

	// Slow HTTP plugin exceeding its 150ms timeout.
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
			_, _ = w.Write([]byte("too late"))
		case <-r.Context().Done():
		}
	}))
	defer slowSrv.Close()

	// Create 4 plugins to test global 6 KiB cap + slow timeout isolation.
	for _, id := range []string{"p1", "p2", "p3", "p4"} {
		dir := writeHookTestPlugin(t, collieDir, id, LocalPluginManifest{
			Hooks: &LocalPluginHooks{
				RouterContext: &LocalPluginHookSpec{
					File:     "ctx.md",
					MaxBytes: 2048,
				},
			},
		})
		if err := os.WriteFile(filepath.Join(dir, "ctx.md"), []byte(strings.Repeat(id+"-line ", 400)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeHookTestPlugin(t, collieDir, "p0-fast", LocalPluginManifest{
		WebURL: fastSrv.URL,
		Hooks: &LocalPluginHooks{
			RouterContext: &LocalPluginHookSpec{
				Path:      "/hooks/ctx",
				MaxBytes:  1024,
				TimeoutMS: 500,
			},
		},
	})
	writeHookTestPlugin(t, collieDir, "p5-slow", LocalPluginManifest{
		WebURL: slowSrv.URL,
		Hooks: &LocalPluginHooks{
			RouterContext: &LocalPluginHookSpec{
				Path:      "/hooks/slow",
				TimeoutMS: 150,
			},
		},
	})

	mgr := newLocalPluginManager(collieDir, home, nil, nil, nil)
	start := time.Now()
	out := mgr.CollectRouterContext(context.Background(), "en")
	elapsed := time.Since(start)

	if elapsed > 1200*time.Millisecond {
		t.Fatalf("slow plugin blocked CollectRouterContext: elapsed=%s", elapsed)
	}
	if !strings.Contains(out, "### p0-fast") || !strings.Contains(out, "Fast plugin header") {
		t.Fatalf("expected fast plugin output in router context:\n%s", out)
	}
	if strings.Contains(out, "too late") {
		t.Fatalf("timed-out plugin output must not appear:\n%s", out)
	}
	if len(out) > hookRouterContextGlobalMax {
		t.Fatalf("router_context exceeded global 6 KiB cap: %d bytes", len(out))
	}
	if !utf8.ValidString(out) {
		t.Fatalf("router_context output is not valid UTF-8")
	}
}

func TestPluginHooksCmdTimeoutKillsProcessGroup(t *testing.T) {
	home := t.TempDir()
	collieDir := filepath.Join(home, ".collie")

	dir := writeHookTestPlugin(t, collieDir, "hung-cmd", LocalPluginManifest{
		Hooks: &LocalPluginHooks{
			RouterContext: &LocalPluginHookSpec{
				Cmd:       []string{"${PLUGIN_DIR}/hang.sh"},
				TimeoutMS: 150,
			},
		},
	})
	script := "#!/bin/sh\nsleep 30 &\nsleep 30\n"
	scriptPath := filepath.Join(dir, "hang.sh")
	if err := os.WriteFile(scriptPath, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}

	mgr := newLocalPluginManager(collieDir, home, nil, nil, nil)
	start := time.Now()
	out := mgr.CollectRouterContext(context.Background(), "en")
	elapsed := time.Since(start)

	if out != "" {
		t.Fatalf("expected empty output from timed-out cmd hook, got %q", out)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("cmd hook with background grandchild hung past timeout: elapsed=%s", elapsed)
	}
}

func TestPluginHooksCircuitBreakerTripAndRecovery(t *testing.T) {
	home := t.TempDir()
	collieDir := filepath.Join(home, ".collie")

	var calls atomic.Int32
	var failMode atomic.Bool
	failMode.Store(true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if failMode.Load() {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"fired":true,"signals":["recovered signal"]}`))
	}))
	defer srv.Close()

	writeHookTestPlugin(t, collieDir, "flaky", LocalPluginManifest{
		WebURL: srv.URL,
		Hooks: &LocalPluginHooks{
			RoutineSignals: &LocalPluginHookSpec{
				Events:    []string{"morning_brief"},
				Path:      "/hooks/sig",
				TimeoutMS: 500,
			},
		},
	})

	var clockMu sync.Mutex
	curTime := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	mgr := newLocalPluginManager(collieDir, home, nil, nil, nil)
	mgr.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curTime
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		curTime = curTime.Add(d)
		clockMu.Unlock()
	}

	// 3 consecutive failures trip the circuit breaker.
	for i := 1; i <= 3; i++ {
		res := mgr.CollectRoutineSignals(context.Background(), routineMorningBrief, curTime, curTime.Add(-24*time.Hour))
		if res.Fired || len(res.Signals) != 0 {
			t.Fatalf("call %d: expected empty result on failure, got %+v", i, res)
		}
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("expected 3 HTTP calls before breaker opened, got %d", got)
	}

	// Verify hook status reports circuit open in plugin view and doctor.
	statuses := mgr.hookStatusesForPlugin("flaky", &LocalPluginHooks{
		RoutineSignals: &LocalPluginHookSpec{Events: []string{"morning_brief"}, Path: "/hooks/sig"},
	})
	if len(statuses) != 1 || statuses[0].State != "open" || statuses[0].ConsecutiveFailures != 3 {
		t.Fatalf("expected open circuit status, got %+v", statuses)
	}

	// During the 15-minute cooldown, calls must be skipped without hitting the server.
	advance(10 * time.Minute)
	res := mgr.CollectRoutineSignals(context.Background(), routineMorningBrief, curTime, curTime.Add(-24*time.Hour))
	if res.Fired || len(res.Signals) != 0 {
		t.Fatalf("expected skipped result during cooldown, got %+v", res)
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("expected server NOT to be called during cooldown, got %d calls", got)
	}

	// After 15 minutes total, half-open probe runs and recovers on success.
	failMode.Store(false)
	advance(6 * time.Minute)
	res = mgr.CollectRoutineSignals(context.Background(), routineMorningBrief, curTime, curTime.Add(-24*time.Hour))
	if !res.Fired || len(res.Signals) != 1 || res.Signals[0] != "recovered signal" {
		t.Fatalf("expected recovery after cooldown, got %+v", res)
	}
	if got := calls.Load(); got != 4 {
		t.Fatalf("expected 4th call after cooldown expiry, got %d", got)
	}
	statuses = mgr.hookStatusesForPlugin("flaky", &LocalPluginHooks{
		RoutineSignals: &LocalPluginHookSpec{Events: []string{"morning_brief"}, Path: "/hooks/sig"},
	})
	if len(statuses) != 1 || statuses[0].State != "ok" || statuses[0].ConsecutiveFailures != 0 {
		t.Fatalf("expected ok status after recovery, got %+v", statuses)
	}
}

func TestSuperRouterBriefDreamHookIntegration(t *testing.T) {
	srvHub, _, _ := newTestPluginServer(t)
	sp := srvHub.sup
	sp.bin = "collie"
	sp.mu.Lock()
	sp.st.Settings.WorkerCwd = "~"
	sp.mu.Unlock()

	// 1. Baseline ROUTER.md with zero hook plugins adds no Extensions section.
	if err := sp.writeRouterFiles(); err != nil {
		t.Fatalf("baseline writeRouterFiles: %v", err)
	}
	baseRouter, err := os.ReadFile(filepath.Join(sp.routerDir(), "ROUTER.md"))
	if err != nil {
		t.Fatalf("read baseline ROUTER.md: %v", err)
	}
	if len(baseRouter) == 0 {
		t.Fatalf("baseline ROUTER.md is empty")
	}
	if strings.Contains(string(baseRouter), "## Extensions") {
		t.Fatalf("baseline ROUTER.md must not include ## Extensions when no hook plugins exist")
	}

	// 2. Register a mock loopback plugin providing all 4 hooks + a static file dream_pre plugin.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/hooks/routine":
			var req RoutineSignalsHookRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"fired":   true,
				"signals": []string{"plugin signal for " + req.Routine},
			})
		case "/hooks/dream-pre":
			var req DreamPreHookRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.DreamExtDir != "" {
				_ = os.WriteFile(filepath.Join(req.DreamExtDir, "detail.md"), []byte("ext detail"), 0o600)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"input_markdown":  "Plugin dream input summary for " + req.Date,
				"prompt_appendix": "Inspect plugin state read-only.",
			})
		case "/hooks/dream-post":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"proposals": []map[string]any{
					{"text": "Proposal A from dream_post", "options": []string{"Proceed", "Skip"}},
					{"text": "Proposal B without explicit options"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	pDir := writeHookTestPlugin(t, sp.dir, "alpha-ext", LocalPluginManifest{
		WebURL: srv.URL,
		Hooks: &LocalPluginHooks{
			RouterContext: &LocalPluginHookSpec{
				File:     "router-ext.md",
				MaxBytes: 1024,
			},
			RoutineSignals: &LocalPluginHookSpec{
				Events:    []string{"morning_brief", "weekly_review", "stale_followup", "proactive_checkin"},
				Path:      "/hooks/routine",
				TimeoutMS: 2000,
			},
			DreamPre: &LocalPluginHookSpec{
				Path:      "/hooks/dream-pre",
				TimeoutMS: 3000,
			},
			DreamPost: &LocalPluginHookSpec{
				Path:      "/hooks/dream-post",
				TimeoutMS: 3000,
			},
		},
	})
	if err := os.WriteFile(filepath.Join(pDir, "router-ext.md"), []byte("Use `collie alpha` for alpha checks."), 0o600); err != nil {
		t.Fatal(err)
	}

	staticDir := writeHookTestPlugin(t, sp.dir, "beta-static", LocalPluginManifest{
		Hooks: &LocalPluginHooks{
			DreamPre: &LocalPluginHookSpec{
				File: "extra.md",
			},
		},
	})
	if err := os.WriteFile(filepath.Join(staticDir, "extra.md"), []byte("Static nightly checklist item."), 0o600); err != nil {
		t.Fatal(err)
	}

	// 3. Verify Router context injection.
	if err := sp.writeRouterFiles(); err != nil {
		t.Fatalf("writeRouterFiles with hook: %v", err)
	}
	extRouter, err := os.ReadFile(filepath.Join(sp.routerDir(), "ROUTER.md"))
	if err != nil {
		t.Fatalf("read extended ROUTER.md: %v", err)
	}
	if !strings.Contains(string(extRouter), "## Extensions") || !strings.Contains(string(extRouter), "Use `collie alpha` for alpha checks.") {
		t.Fatalf("expected router_context injection in ROUTER.md:\n%s", string(extRouter))
	}

	// 4. Verify Routine signals injection fires an otherwise quiet Morning Brief gate.
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.Local)
	sig := sp.evalMorningBriefGate(now, time.Time{})
	if !sig.Fired {
		t.Fatalf("expected morning brief gate to fire from plugin signal")
	}
	if !strings.Contains(strings.Join(sig.Summary, "\n"), "plugin signal for morning_brief") {
		t.Fatalf("expected plugin signal in morning brief summary: %+v", sig.Summary)
	}

	// 5. Verify Dream pre-hook input_markdown, prompt_appendix guardrail, and dream_ext_dir.
	preRes, err := sp.writeDreamInputWithHooks(context.Background(), now)
	if err != nil {
		t.Fatalf("writeDreamInputWithHooks: %v", err)
	}
	inputBytes, err := os.ReadFile(filepath.Join(sp.routerDir(), "dream", "input.md"))
	if err != nil {
		t.Fatalf("read dream/input.md: %v", err)
	}
	if !strings.Contains(string(inputBytes), "## Plugin extensions") || !strings.Contains(string(inputBytes), "Plugin dream input summary for 2026-12-24") {
		t.Fatalf("expected dream_pre input_markdown in dream/input.md:\n%s", string(inputBytes))
	}
	if preRes == nil || !strings.Contains(preRes.PromptAppendix, "Inspect plugin state read-only.") || !strings.Contains(preRes.PromptAppendix, "Static nightly checklist item.") {
		t.Fatalf("expected both HTTP and static file dream_pre prompt_appendix, got %+v", preRes)
	}
	fullPrompt := appendDreamPromptAppendix("base dream prompt", preRes.PromptAppendix)
	if !strings.Contains(fullPrompt, "Never send messages to the human, never spawn workers") {
		t.Fatalf("expected silent/read-only guardrail header in dream prompt:\n%s", fullPrompt)
	}
	if extFile, err := os.ReadFile(filepath.Join(sp.routerDir(), "dream", "ext", "alpha-ext", "detail.md")); err != nil || string(extFile) != "ext detail" {
		t.Fatalf("expected plugin dream_ext_dir file, got %q err=%v", string(extFile), err)
	}

	// 6. Verify Dream post-hook creates silent pending proposal cards without external notifications.
	sp.mu.Lock()
	sp.st.Settings.NotifyWebhook = "https://example.invalid/webhook"
	sp.notifyBuf = nil
	sp.mu.Unlock()

	created := sp.runDreamPostHooksSync(context.Background(), "2026-12-24", "/tmp/journal.md", "Dream summary")
	if created != 2 {
		t.Fatalf("expected 2 dream_post proposal cards, got %d", created)
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	if len(sp.notifyBuf) != 0 {
		t.Fatalf("dream_post proposals must stay silent and never queue external notifications, got %d", len(sp.notifyBuf))
	}
	var propEntries []*Entry
	for _, e := range sp.st.Entries {
		if e != nil && e.Ref == "plugin:alpha-ext" {
			propEntries = append(propEntries, e)
		}
	}
	if len(propEntries) != 2 {
		t.Fatalf("expected 2 proposal entries, got %d", len(propEntries))
	}
	if len(propEntries[0].Options) != 2 || propEntries[0].Options[0] != "Proceed" {
		t.Fatalf("unexpected options on proposal 0: %+v", propEntries[0].Options)
	}
	if len(propEntries[1].Options) < 2 {
		t.Fatalf("proposal without explicit options must default to confirmation options, got %+v", propEntries[1].Options)
	}
}

func TestPluginHooksDreamAndRoutineCaps(t *testing.T) {
	home := t.TempDir()
	collieDir := filepath.Join(home, ".collie")

	// Server returning >3 proposals (5 per plugin) and >8 signals (12 per plugin),
	// plus writing >256 KiB into dream_ext_dir.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/hooks/routine":
			sigs := make([]string, 12)
			for i := range sigs {
				sigs[i] = strings.Repeat("s", 180)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"fired":   true,
				"signals": sigs,
			})
		case "/hooks/dream-pre":
			var req DreamPreHookRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.DreamExtDir != "" {
				_ = os.WriteFile(filepath.Join(req.DreamExtDir, "a.bin"), make([]byte, 180*1024), 0o600)
				_ = os.WriteFile(filepath.Join(req.DreamExtDir, "b.bin"), make([]byte, 180*1024), 0o600)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"input_markdown":  strings.Repeat("input-line ", 1200),
				"prompt_appendix": strings.Repeat("appendix-line ", 300),
			})
		case "/hooks/dream-post":
			props := make([]map[string]any, 5)
			for i := range props {
				props[i] = map[string]any{
					"text":    "Proposal text " + strings.Repeat("x", 100),
					"options": []string{"Accept", "Ignore"},
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"proposals": props,
			})
		}
	}))
	defer srv.Close()

	for _, id := range []string{"cap-a", "cap-b", "cap-c"} {
		writeHookTestPlugin(t, collieDir, id, LocalPluginManifest{
			WebURL: srv.URL,
			Hooks: &LocalPluginHooks{
				RoutineSignals: &LocalPluginHookSpec{
					Events:    []string{"weekly_review"},
					Path:      "/hooks/routine",
					TimeoutMS: 2000,
				},
				DreamPre: &LocalPluginHookSpec{
					Path:      "/hooks/dream-pre",
					TimeoutMS: 2000,
				},
				DreamPost: &LocalPluginHookSpec{
					Path:      "/hooks/dream-post",
					TimeoutMS: 2000,
				},
			},
		})
	}

	mgr := newLocalPluginManager(collieDir, home, nil, nil, nil)
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)

	// Routine signals: per-plugin 1 KiB / 8 lines, global 4 KiB.
	rs := mgr.CollectRoutineSignals(context.Background(), routineWeeklyReview, now, now.Add(-7*24*time.Hour))
	if !rs.Fired || len(rs.Signals) == 0 {
		t.Fatalf("expected fired routine signals, got %+v", rs)
	}
	totalSigBytes := 0
	for _, s := range rs.Signals {
		totalSigBytes += len(s)
	}
	if totalSigBytes > hookRoutineSignalsGlobalMax {
		t.Fatalf("routine signals exceeded global 4 KiB cap: %d bytes", totalSigBytes)
	}

	// Dream pre: input_markdown <= 16 KiB, prompt_appendix <= 4 KiB, dream_ext_dir <= 256 KiB.
	extRoot := filepath.Join(t.TempDir(), "dream-ext")
	dp := mgr.CollectDreamPre(context.Background(), "2026-12-24", now.Add(-24*time.Hour), extRoot)
	if len(dp.InputMarkdown) > hookDreamPreInputGlobalMax {
		t.Fatalf("dream_pre input_markdown exceeded 16 KiB global cap: %d", len(dp.InputMarkdown))
	}
	if len(dp.PromptAppendix) > hookDreamPreAppendixGlobalMax {
		t.Fatalf("dream_pre prompt_appendix exceeded 4 KiB global cap: %d", len(dp.PromptAppendix))
	}
	var dirTotal int64
	_ = filepath.WalkDir(filepath.Join(extRoot, "cap-a"), func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if fi, serr := d.Info(); serr == nil {
				dirTotal += fi.Size()
			}
		}
		return nil
	})
	if dirTotal > hookDreamPreExtDirMaxBytes {
		t.Fatalf("dream_ext_dir exceeded 256 KiB quota: %d bytes", dirTotal)
	}

	// Dream post: max 3 per plugin, max 5 globally, <= 8 KiB global.
	post := mgr.CollectDreamPost(context.Background(), "2026-12-24", true, "/tmp/j.md", "journal")
	if len(post.Proposals) != hookDreamPostMaxProposalsGlobal {
		t.Fatalf("expected %d proposals globally (capped from 3*3), got %d", hookDreamPostMaxProposalsGlobal, len(post.Proposals))
	}
	perPlugin := map[string]int{}
	postBytes := 0
	for _, p := range post.Proposals {
		perPlugin[p.PluginID]++
		postBytes += proposalByteSize(p)
	}
	for id, cnt := range perPlugin {
		if cnt > hookDreamPostMaxProposalsPerPlugin {
			t.Fatalf("plugin %s exceeded per-plugin proposal cap: %d", id, cnt)
		}
	}
	if postBytes > hookDreamPostGlobalMax {
		t.Fatalf("dream_post proposals exceeded global 8 KiB cap: %d", postBytes)
	}
}
