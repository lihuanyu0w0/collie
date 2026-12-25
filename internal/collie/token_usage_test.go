package collie

import (
	"context"
	"database/sql"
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

func pbTestVarint(v uint64) []byte {
	var out []byte
	for {
		b := byte(v & 0x7f)
		v >>= 7
		if v == 0 {
			out = append(out, b)
			return out
		}
		out = append(out, b|0x80)
	}
}

func pbTestFieldVarint(num int, v uint64) []byte {
	out := pbTestVarint(uint64(num<<3 | 0))
	return append(out, pbTestVarint(v)...)
}

func pbTestFieldBytes(num int, data []byte) []byte {
	out := pbTestVarint(uint64(num<<3 | 2))
	out = append(out, pbTestVarint(uint64(len(data)))...)
	return append(out, data...)
}

func buildTestAgyStepMeta(unixSec int64) []byte {
	ts := pbTestFieldVarint(1, uint64(unixSec))
	return pbTestFieldBytes(1, ts)
}

func buildTestAgyGenMetaWithModel(inTok, outTok, cachedTok uint64, reqID, stepIdx, slug19, display21, kvEnum string) []byte {
	var f4 []byte
	if inTok > 0 {
		f4 = append(f4, pbTestFieldVarint(2, inTok)...)
	}
	if outTok > 0 {
		f4 = append(f4, pbTestFieldVarint(3, outTok)...)
	}
	if cachedTok > 0 {
		f4 = append(f4, pbTestFieldVarint(5, cachedTok)...)
	}
	if reqID != "" {
		f4 = append(f4, pbTestFieldBytes(7, []byte(reqID))...)
	}
	var f1 []byte
	f1 = append(f1, pbTestFieldBytes(4, f4)...)
	if slug19 != "" {
		f1 = append(f1, pbTestFieldBytes(19, []byte(slug19))...)
	}
	if display21 != "" {
		f1 = append(f1, pbTestFieldBytes(21, []byte(display21))...)
	}
	if stepIdx != "" {
		var kv []byte
		kv = append(kv, pbTestFieldBytes(1, []byte("last_step_index"))...)
		kv = append(kv, pbTestFieldBytes(2, []byte(stepIdx))...)
		f1 = append(f1, pbTestFieldBytes(20, kv)...)
	}
	if kvEnum != "" {
		var kv []byte
		kv = append(kv, pbTestFieldBytes(1, []byte("model_enum"))...)
		kv = append(kv, pbTestFieldBytes(2, []byte(kvEnum))...)
		f1 = append(f1, pbTestFieldBytes(20, kv)...)
	}
	return pbTestFieldBytes(1, f1)
}

func buildTestAgyGenMeta(inTok, outTok, cachedTok uint64, reqID string, stepIdx string) []byte {
	return buildTestAgyGenMetaWithModel(inTok, outTok, cachedTok, reqID, stepIdx, "", "", "")
}

func createTestAgyDB(t *testing.T, dbPath string, steps map[int]int64, gens [][]byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		t.Fatal(err)
	}
	conn, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Exec(`CREATE TABLE steps (idx INTEGER PRIMARY KEY, metadata BLOB); CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);`); err != nil {
		t.Fatal(err)
	}
	for idx, sec := range steps {
		if _, err := conn.Exec(`INSERT INTO steps(idx, metadata) VALUES(?, ?)`, idx, buildTestAgyStepMeta(sec)); err != nil {
			t.Fatal(err)
		}
	}
	for i, blob := range gens {
		if _, err := conn.Exec(`INSERT INTO gen_metadata(idx, data) VALUES(?, ?)`, i, blob); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTokenUsageCollectorMultiEngineDedupCacheAndRollover(t *testing.T) {
	home := t.TempDir()
	collieDir := filepath.Join(home, ".collie")
	cacheDir := filepath.Join(collieDir, "cache")
	claudeDir := filepath.Join(home, ".claude")
	codexDir := filepath.Join(home, ".codex")

	now := time.Date(2026, 12, 6, 15, 0, 0, 0, time.UTC)
	todayTS := now.Add(-1 * time.Hour)
	twoDaysAgoTS := now.AddDate(0, 0, -2)
	tenDaysAgoTS := now.AddDate(0, 0, -10)

	// 1. Claude Code JSONL: streaming duplicate message.id+requestId + oversized line + 2d ago + >7d old
	claudeProj := filepath.Join(claudeDir, "projects", "demo-proj")
	if err := os.MkdirAll(claudeProj, 0o755); err != nil {
		t.Fatal(err)
	}
	oversized := `{"type":"user","content":"` + strings.Repeat("x", tokenUsageMaxLineBytes+2048) + `"}`
	claudeLines := strings.Join([]string{
		// Streaming repeat 1 (partial output)
		`{"type":"assistant","timestamp":"` + todayTS.Format(time.RFC3339Nano) + `","requestId":"req-1","message":{"id":"msg-1","usage":{"input_tokens":1000,"cache_creation_input_tokens":200,"cache_read_input_tokens":300,"output_tokens":50}}}`,
		// Streaming repeat 2 (final larger output for same msg-1+req-1 -> must dedup, count 1600 not 3150)
		`{"type":"assistant","timestamp":"` + todayTS.Add(2*time.Second).Format(time.RFC3339Nano) + `","requestId":"req-1","message":{"id":"msg-1","usage":{"input_tokens":1000,"cache_creation_input_tokens":200,"cache_read_input_tokens":300,"output_tokens":100}}}`,
		// Oversized line must be skipped cleanly without aborting subsequent lines
		oversized,
		// 2 days ago turn: 500 + 250 = 750
		`{"type":"assistant","timestamp":"` + twoDaysAgoTS.Format(time.RFC3339Nano) + `","requestId":"req-2","message":{"id":"msg-2","usage":{"input_tokens":500,"output_tokens":250}}}`,
		// 10 days ago turn: must be excluded from 7d window
		`{"type":"assistant","timestamp":"` + tenDaysAgoTS.Format(time.RFC3339Nano) + `","requestId":"req-old","message":{"id":"msg-old","usage":{"input_tokens":99999,"output_tokens":1}}}`,
	}, "\n") + "\n"
	claudeFile := filepath.Join(claudeProj, "session-a.jsonl")
	if err := os.WriteFile(claudeFile, []byte(claudeLines), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(claudeFile, todayTS, todayTS)

	// 2. Codex rollout JSONL: cumulative total_token_usage with duplicate emission + multi-day
	codexSess := filepath.Join(codexDir, "sessions", "2026", "12", "06")
	if err := os.MkdirAll(codexSess, 0o755); err != nil {
		t.Fatal(err)
	}
	codexLines := strings.Join([]string{
		// Day -2: first cumulative total = 4000
		`{"timestamp":"` + twoDaysAgoTS.Format(time.RFC3339Nano) + `","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":4000},"last_token_usage":{"total_tokens":4000}}}}`,
		// Duplicate emission with same total 4000 -> delta 0
		`{"timestamp":"` + twoDaysAgoTS.Add(time.Second).Format(time.RFC3339Nano) + `","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":4000},"last_token_usage":{"total_tokens":4000}}}}`,
		// Today: total advances to 6500 -> delta 2500 attributed to today
		`{"timestamp":"` + todayTS.Format(time.RFC3339Nano) + `","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":6500},"last_token_usage":{"total_tokens":2500}}}}`,
	}, "\n") + "\n"
	codexFile := filepath.Join(codexSess, "rollout-2026-12-06T14-00-00-abc.jsonl")
	if err := os.WriteFile(codexFile, []byte(codexLines), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(codexFile, todayTS, todayTS)

	// 3. Antigravity DB (multi-day conversation with duplicate reqID in gen_metadata)
	agyDB := filepath.Join(home, ".gemini", "antigravity-cli", "conversations", "conv-1.db")
	createTestAgyDB(t, agyDB,
		map[int]int64{
			0: twoDaysAgoTS.Unix(),
			4: todayTS.Unix(),
		},
		[][]byte{
			// step 0 (2d ago): 1000 + 200 + 0 = 1200
			buildTestAgyGenMeta(1000, 200, 0, "agy-req-1", "0"),
			// duplicate reqID -> skipped
			buildTestAgyGenMeta(1000, 200, 0, "agy-req-1", "0"),
			// step 4 (today): 300 + 150 + 550 = 1000
			buildTestAgyGenMeta(300, 150, 550, "agy-req-2", "4"),
		},
	)
	_ = os.Chtimes(agyDB, todayTS, todayTS)

	// 4. Collie ACP/bridge JSONL (~/.collie/transcripts/custom/sess.jsonl)
	bridgeDir := filepath.Join(collieDir, "transcripts", "custom")
	if err := os.MkdirAll(bridgeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	bridgeLines := strings.Join([]string{
		`{"type":"usage","ts":` + strconvFormatInt64(todayTS.UnixMilli()) + `,"used":900,"input_tokens":800,"output_tokens":100}`,
		`{"type":"usage_update","timestamp":"` + twoDaysAgoTS.Format(time.RFC3339) + `","total_tokens":600}`,
	}, "\n") + "\n"
	bridgeFile := filepath.Join(bridgeDir, "sess-1.jsonl")
	if err := os.WriteFile(bridgeFile, []byte(bridgeLines), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(bridgeFile, todayTS, todayTS)

	curNow := now
	roots := tokenUsageRoots{
		home:            home,
		collieDir:       collieDir,
		cacheDir:        cacheDir,
		codexHome:       codexDir,
		claudeConfigDir: claudeDir,
	}
	col := newTokenUsageCollector(func() tokenUsageRoots { return roots }, func() time.Time { return curNow })

	got := col.Refresh(context.Background())
	if got == nil {
		t.Fatal("expected non-nil token usage summary")
	}
	// Expected today: claude 1600 + codex 2500 + agy 1000 + bridge 900 = 6000
	// Expected 2d ago: claude 750 + codex 4000 + agy 1200 + bridge 600 = 6550
	// Expected 7d total: 6000 + 6550 = 12550
	if got.TodayTokens != 6000 {
		t.Fatalf("TodayTokens = %d, want 6000", got.TodayTokens)
	}
	if got.WeekTokens != 12550 {
		t.Fatalf("WeekTokens = %d, want 12550", got.WeekTokens)
	}

	// Verify persisted disk cache has zero raw file paths (PII/path guardrail).
	diskBytes, err := os.ReadFile(filepath.Join(cacheDir, "token-usage.json"))
	if err != nil {
		t.Fatalf("expected persisted token-usage.json: %v", err)
	}
	diskStr := string(diskBytes)
	for _, forbidden := range []string{home, "session-a.jsonl", "rollout-", "conv-1.db", "sess-1.jsonl"} {
		if strings.Contains(diskStr, forbidden) {
			t.Fatalf("token-usage.json leaked raw path fragment %q", forbidden)
		}
	}

	// Restart recovery: a brand-new collector loads disk cache immediately (0ms).
	col2 := newTokenUsageCollector(func() tokenUsageRoots { return roots }, func() time.Time { return curNow })
	cached := col2.Cached(curNow)
	if cached == nil || cached.TodayTokens != 6000 || cached.WeekTokens != 12550 {
		t.Fatalf("cold restart Cached() = %+v, want today=6000 week=12550", cached)
	}

	// Midnight rollover: advancing 1 day drops yesterday from TodayTokens while preserving 7d total.
	nextDay := curNow.AddDate(0, 0, 1)
	rolled := col2.Cached(nextDay)
	if rolled == nil || rolled.TodayTokens != 0 || rolled.WeekTokens != 12550 {
		t.Fatalf("next-day Cached() = %+v, want today=0 week=12550", rolled)
	}

	// Incremental update: appending a new turn to bridge file updates totals without rescanning unchanged files.
	f, err := os.OpenFile(bridgeFile, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"type":"usage","ts":` + strconvFormatInt64(todayTS.Add(time.Minute).UnixMilli()) + `,"used":1000,"input_tokens":900,"output_tokens":100}` + "\n")
	_ = f.Close()
	_ = os.Chtimes(bridgeFile, todayTS.Add(time.Minute), todayTS.Add(time.Minute))

	updated := col.Refresh(context.Background())
	if updated == nil || updated.TodayTokens != 7000 || updated.WeekTokens != 13550 {
		t.Fatalf("after incremental append: got %+v, want today=7000 week=13550", updated)
	}
}

func strconvFormatInt64(v int64) string {
	return json.Number(strings.TrimSpace(string(mustMarshalJSON(v)))).String()
}

func mustMarshalJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func TestUsagePluginDiscoveryGenericAndSafe(t *testing.T) {
	home := t.TempDir()
	collieDir := filepath.Join(home, ".collie")
	pluginsDir := filepath.Join(collieDir, "plugins")

	writePlugin := func(id string, mf LocalPluginManifest, disabled bool) {
		t.Helper()
		dir := filepath.Join(pluginsDir, id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(mf)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "plugin.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
		if disabled {
			mb, _ := json.Marshal(LocalPluginMeta{Managed: true, Disabled: true})
			if err := os.WriteFile(filepath.Join(dir, ".meta.json"), mb, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}

	// 1. Empty plugins dir -> nil
	pm := newLocalPluginManager(collieDir, home, nil, nil, nil)
	if link := pm.DiscoverUsageLink(false, nil); link != nil {
		t.Fatalf("expected nil link with no plugins, got %+v", link)
	}

	// 2. Unrelated web-UI plugin -> nil (must never hijack footer)
	writePlugin("git-viewer", LocalPluginManifest{
		ID:          "git-viewer",
		Name:        "Git Viewer",
		Description: "Browse local git repositories and commits in a web UI.",
		Kind:        "service",
		Version:     "1.0.0",
		WebURL:      "http://127.0.0.1:8123/",
	}, false)
	pm.mu.Lock()
	pm.probeCache["git-viewer"] = cachedPluginProbe{at: time.Now(), state: "connected", enabled: true}
	pm.mu.Unlock()
	if link := pm.DiscoverUsageLink(false, nil); link != nil {
		t.Fatalf("unrelated web plugin must not match, got %+v", link)
	}

	// Names, descriptions and generic tags do not opt in to the quota footer.
	board := LocalPluginManifest{
		ID:          "usage-board",
		Name:        "Usage Board",
		Subtitle:    "Local token usage & leaderboard",
		Description: "用量统计 · Read-only local dashboard for daily token stats.",
		Kind:        "service",
		Version:     "1.0.0",
		Keywords:    []string{"analytics", "leaderboard"},
		WebURL:      "http://127.0.0.1:8234/",
	}
	writePlugin("usage-board", board, false)
	pm.mu.Lock()
	pm.probeCache["usage-board"] = cachedPluginProbe{at: time.Now(), state: "connected", enabled: true}
	pm.mu.Unlock()
	if link := pm.DiscoverUsageLink(false, nil); link != nil {
		t.Fatalf("usage plugin without footer opt-in must not match, got %+v", link)
	}

	board.Keywords = []string{"quota_footer"}
	writePlugin("usage-board", board, false)
	pm.mu.Lock()
	pm.probeCache["usage-board"] = cachedPluginProbe{at: time.Now(), state: "disabled", enabled: false}
	pm.mu.Unlock()
	if link := pm.DiscoverUsageLink(false, nil); link != nil {
		t.Fatalf("stopped service plugin must not return link, got %+v", link)
	}

	// 4. Same service plugin when running -> dynamically returns its own display name + proxy route
	pm.mu.Lock()
	pm.probeCache["usage-board"] = cachedPluginProbe{at: time.Now(), state: "connected", enabled: true}
	pm.mu.Unlock()
	link := pm.DiscoverUsageLink(false, nil)
	if link == nil || link.PluginID != "usage-board" || link.Name != "Usage Board" || link.URL != "/plugins/usage-board/" {
		t.Fatalf("unexpected declared usage link: %+v", link)
	}

	// A declared service retains priority over a declared provider.
	insights := LocalPluginManifest{
		ID:          "token-insights",
		Name:        "Token Insights",
		Description: "Personal analytics page.",
		Kind:        "provider",
		Version:     "1.0.0",
		Keywords:    []string{"quota-footer", "analytics"},
		WebURL:      "https://stats.example.com/overview",
	}
	writePlugin("token-insights", insights, false)
	link2 := pm.DiscoverUsageLink(false, nil)
	if link2 == nil || link2.PluginID != "usage-board" {
		t.Fatalf("declared service should win priority, got %+v", link2)
	}

	writePlugin("usage-board", board, true)
	link3 := pm.DiscoverUsageLink(false, nil)
	if link3 == nil || link3.PluginID != "token-insights" || link3.Name != "Token Insights" || link3.URL != "https://stats.example.com/overview" {
		t.Fatalf("expected declared HTTPS provider when service is disabled, got %+v", link3)
	}

	// 7. Non-loopback http:// URL must be rejected
	if href := quotaUsageLinkHref("bad-http", "http://example.com/stats"); href != "" {
		t.Fatalf("non-loopback http URL must be rejected, got %q", href)
	}
}

func TestQuotaAPITokenUsageOmittedWhenEmptyAndAggregatedMultiMachine(t *testing.T) {
	// 1. Empty transcripts & no plugins: token_usage and usage_link must be omitted from JSON
	emptyHome := t.TempDir()
	emptyDir := filepath.Join(emptyHome, ".collie")
	qmEmpty := newQuotaManager(emptyHome, emptyDir)
	qmEmpty.detect = func() []string { return nil }
	sEmpty := &Server{home: emptyHome, quotaDir: emptyDir, quota: qmEmpty}

	rec := httptest.NewRecorder()
	sEmpty.getQuota(rec, httptest.NewRequest(http.MethodGet, "/api/quota?sync=1", nil))
	if rec.Code != 200 {
		t.Fatalf("GET /api/quota status = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), `"token_usage"`) || strings.Contains(rec.Body.String(), `"usage_link"`) {
		t.Fatalf("empty data must omit token_usage and usage_link, got: %s", rec.Body.String())
	}

	// 2. Local transcripts + running usage plugin + remote node with token_usage -> aggregated cleanly
	home := t.TempDir()
	collieDir := filepath.Join(home, ".collie")
	now := time.Date(2026, 12, 6, 16, 0, 0, 0, time.UTC)

	bridgeDir := filepath.Join(collieDir, "transcripts", "acp")
	if err := os.MkdirAll(bridgeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	bFile := filepath.Join(bridgeDir, "s1.jsonl")
	bContent := `{"type":"usage","ts":` + strconvFormatInt64(now.Add(-10*time.Minute).UnixMilli()) + `,"used":500000}` + "\n" +
		`{"type":"usage","ts":` + strconvFormatInt64(now.AddDate(0, 0, -3).UnixMilli()) + `,"used":1500000}` + "\n"
	if err := os.WriteFile(bFile, []byte(bContent), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(bFile, now, now)

	// Install a generic usage plugin
	plgDir := filepath.Join(collieDir, "plugins", "local-stats")
	if err := os.MkdirAll(plgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	plgJSON, _ := json.Marshal(LocalPluginManifest{
		ID:          "local-stats",
		Name:        "Stats Deck",
		Description: "Local token usage stats.",
		Kind:        "service",
		Version:     "1.0.0",
		Keywords:    []string{"token-usage"},
		WebURL:      "http://127.0.0.1:9191/",
	})
	if err := os.WriteFile(filepath.Join(plgDir, "plugin.json"), plgJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	pm := newLocalPluginManager(collieDir, home, nil, nil, nil)
	pm.mu.Lock()
	pm.probeCache["local-stats"] = cachedPluginProbe{at: now, state: "connected", enabled: true}
	pm.mu.Unlock()

	qm := newQuotaManager(home, collieDir)
	qm.now = func() time.Time { return now }
	qm.detect = func() []string { return nil }
	qm.pluginMgr = pm

	// Single-machine sync fetch
	snap := qm.Get(context.Background(), true)
	if snap.TokenUsage == nil || snap.TokenUsage.TodayTokens != 500000 || snap.TokenUsage.WeekTokens != 2000000 {
		t.Fatalf("unexpected local TokenUsage: %+v", snap.TokenUsage)
	}
	if snap.UsageLink == nil || snap.UsageLink.Name != "Stats Deck" || snap.UsageLink.URL != "/plugins/local-stats/" {
		t.Fatalf("unexpected local UsageLink: %+v", snap.UsageLink)
	}

	// Non-blocking GET on warm cache must return immediately with cached values
	warm := qm.Get(context.Background(), false)
	if warm.TokenUsage == nil || warm.TokenUsage.TodayTokens != 500000 || warm.UsageLink == nil {
		t.Fatalf("warm Get() lost token_usage or usage_link: %+v", warm)
	}

	// Verify non-blocking cold Get returns immediately, populates asynchronously, and notifies subscribers.
	coldHome := t.TempDir()
	coldDir := filepath.Join(coldHome, ".collie")
	coldBridgeDir := filepath.Join(coldDir, "transcripts", "acp")
	if err := os.MkdirAll(coldBridgeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	coldFile := filepath.Join(coldBridgeDir, "cold.jsonl")
	if err := os.WriteFile(coldFile, []byte(`{"type":"usage","ts":`+strconvFormatInt64(now.Add(-5*time.Minute).UnixMilli())+`,"used":123456}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(coldFile, now, now)

	qmCold := newQuotaManager(coldHome, coldDir)
	qmCold.now = func() time.Time { return now }
	qmCold.detect = func() []string { return nil }
	// Seed a fresh quota snapshot so Get(false) takes the 0ms non-stale path and triggers async token scan.
	qmCold.mu.Lock()
	qmCold.loaded = true
	qmCold.fetchedAt = now
	qmCold.snapshot = QuotaSnapshot{UpdatedAt: now.UTC().Format(time.RFC3339), Agents: []AgentQuota{}}
	qmCold.mu.Unlock()

	subCh, unsub := qmCold.subscribe()
	defer unsub()

	start := time.Now()
	_ = qmCold.Get(context.Background(), false)
	if dur := time.Since(start); dur > 500*time.Millisecond {
		t.Fatalf("non-blocking Get took too long: %s", dur)
	}
	select {
	case <-subCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for async token usage notification")
	}
	cachedAfter, ok := qmCold.CachedSnapshot()
	if !ok || cachedAfter.TokenUsage == nil || cachedAfter.TokenUsage.TodayTokens != 123456 || cachedAfter.TokenUsage.WeekTokens != 123456 {
		t.Fatalf("CachedSnapshot after async scan = %+v (ok=%v), want today=123456 week=123456", cachedAfter.TokenUsage, ok)
	}

	// Verify remote node merge logic directly
	merged := mergeQuotaTokenUsage(
		snap.TokenUsage,
		&QuotaTokenUsage{TodayTokens: 300000, WeekTokens: 1000000},
	)
	if merged == nil || merged.TodayTokens != 800000 || merged.WeekTokens != 3000000 {
		t.Fatalf("merged multi-machine TokenUsage = %+v, want today=800000 week=3000000", merged)
	}
}

func TestTokenUsageByModelExtractionNormalizationAndConservation(t *testing.T) {
	// 1. Model name normalization & deduplication rules
	cases := []struct {
		in   string
		want string
	}{
		{"", tokenModelUnknown},
		{"   \t\n ", tokenModelUnknown},
		{"<synthetic>", tokenModelUnknown},
		{"unknown", tokenModelUnknown},
		{"Other", tokenModelUnknown},
		{"N/A", tokenModelUnknown},
		{"n/a", tokenModelUnknown},
		{"MODEL_PLACEHOLDER_M18", tokenModelUnknown},
		{"MODEL_CLAUDE_SONNET_4_5", "claude-sonnet-4-5"},
		{"claude-sonnet-4-5-20250929", "claude-sonnet-4-5"},
		{"anthropic/claude-sonnet-4-5[1m]", "claude-sonnet-4-5"},
		{"Claude Sonnet 4.5 (High)", "claude-sonnet-4-5"},
		{"claude-opus-4-6[context=1m,effort=high,fast=false]", "claude-opus-4-6"},
		{"claude-3.7-sonnet-20250219", "claude-3-7-sonnet"},
		{"claude-3-7-sonnet-latest", "claude-3-7-sonnet"},
		{"openai/gpt-5.4:high", "gpt-5.4"},
		{"GPT-5.4 (Medium)", "gpt-5.4"},
		{"gpt-4o-2024-08-06", "gpt-4o"},
		{"google/gemini-2.5-pro", "gemini-2.5-pro"},
		{"Gemini 2.5 Pro (High)", "gemini-2.5-pro"},
		{`["vendor","o4-mini"]`, "o4-mini"},
	}
	for _, tc := range cases {
		if got := normalizeTokenModelName(tc.in); got != tc.want {
			t.Fatalf("normalizeTokenModelName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// 2. Multi-engine per-model extraction across Claude, Codex, Antigravity, and Bridge
	home := t.TempDir()
	collieDir := filepath.Join(home, ".collie")
	cacheDir := filepath.Join(collieDir, "cache")
	claudeDir := filepath.Join(home, ".claude")
	codexDir := filepath.Join(home, ".codex")
	now := time.Date(2026, 12, 25, 14, 0, 0, 0, time.UTC)
	todayTS := now.Add(-30 * time.Minute)
	twoDaysAgoTS := now.AddDate(0, 0, -2)

	// Claude: dated snapshot + bracket variant normalize to claude-sonnet-4-5; missing model -> unknown
	claudeProj := filepath.Join(claudeDir, "projects", "p1")
	if err := os.MkdirAll(claudeProj, 0o755); err != nil {
		t.Fatal(err)
	}
	claudeFile := filepath.Join(claudeProj, "s.jsonl")
	claudeLines := strings.Join([]string{
		`{"type":"assistant","timestamp":"` + todayTS.Format(time.RFC3339) + `","requestId":"r1","message":{"id":"m1","model":"claude-sonnet-4-5-20250929","usage":{"input_tokens":1000,"output_tokens":200}}}`,
		`{"type":"assistant","timestamp":"` + todayTS.Add(time.Second).Format(time.RFC3339) + `","requestId":"r1","message":{"id":"m1","model":"claude-sonnet-4-5-20250929","usage":{"input_tokens":1000,"output_tokens":500}}}`,
		`{"type":"assistant","timestamp":"` + twoDaysAgoTS.Format(time.RFC3339) + `","requestId":"r2","message":{"id":"m2","model":"anthropic/claude-sonnet-4-5[1m]","usage":{"input_tokens":2000,"output_tokens":500}}}`,
		`{"type":"assistant","timestamp":"` + todayTS.Add(2*time.Second).Format(time.RFC3339) + `","requestId":"r3","message":{"id":"m3","usage":{"input_tokens":300,"output_tokens":100}}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(claudeFile, []byte(claudeLines), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(claudeFile, todayTS, todayTS)

	// Codex: turn_context switches mid-session from gpt-5.4 -> o4-mini
	codexSess := filepath.Join(codexDir, "sessions", "2026", "12", "25")
	if err := os.MkdirAll(codexSess, 0o755); err != nil {
		t.Fatal(err)
	}
	codexFile := filepath.Join(codexSess, "rollout-2026-12-25T10-00-00-xyz.jsonl")
	codexLines := strings.Join([]string{
		`{"type":"turn_context","timestamp":"` + twoDaysAgoTS.Format(time.RFC3339) + `","payload":{"model":"openai/gpt-5.4:high"}}`,
		`{"type":"event_msg","timestamp":"` + twoDaysAgoTS.Format(time.RFC3339) + `","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":3000},"last_token_usage":{"total_tokens":3000}}}}`,
		`{"type":"turn_context","timestamp":"` + todayTS.Format(time.RFC3339) + `","payload":{"model":"o4-mini"}}`,
		`{"type":"event_msg","timestamp":"` + todayTS.Format(time.RFC3339) + `","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":4200},"last_token_usage":{"total_tokens":1200}}}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(codexFile, []byte(codexLines), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(codexFile, todayTS, todayTS)

	// Antigravity: f1.19 canonical slug + f1.21 display fallback + placeholder fallback -> unknown
	agyDB := filepath.Join(home, ".gemini", "antigravity-cli", "conversations", "conv-models.db")
	createTestAgyDB(t, agyDB,
		map[int]int64{
			0: twoDaysAgoTS.Unix(),
			2: todayTS.Unix(),
		},
		[][]byte{
			// 2d ago: f1.19 = gemini-2.5-pro -> 2200
			buildTestAgyGenMetaWithModel(1500, 500, 200, "req-a1", "0", "gemini-2.5-pro", "Gemini 2.5 Pro (High)", "MODEL_PLACEHOLDER_M1"),
			// today: f1.19 absent, f1.21 = "Gemini 2.5 Pro (Medium)" -> collapses to gemini-2.5-pro -> 800
			buildTestAgyGenMetaWithModel(600, 200, 0, "req-a2", "2", "", "Gemini 2.5 Pro (Medium)", "MODEL_PLACEHOLDER_M1"),
			// today: only placeholder enum -> unknown -> 250
			buildTestAgyGenMetaWithModel(200, 50, 0, "req-a3", "2", "", "", "MODEL_PLACEHOLDER_M99"),
		},
	)
	_ = os.Chtimes(agyDB, todayTS, todayTS)

	// Bridge: one file with object model + session-level model carry-over, and
	// a separate legacy file with no model metadata (-> unknown).
	bridgeDir := filepath.Join(collieDir, "transcripts", "acp")
	if err := os.MkdirAll(bridgeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	bridgeFile := filepath.Join(bridgeDir, "b1.jsonl")
	bridgeLines := strings.Join([]string{
		`{"type":"usage","ts":` + strconvFormatInt64(todayTS.UnixMilli()) + `,"model":{"id":"claude-opus-4-6"},"used":600}`,
		`{"type":"usage","ts":` + strconvFormatInt64(todayTS.Add(time.Minute).UnixMilli()) + `,"used":300}`,
	}, "\n") + "\n"
	if err := os.WriteFile(bridgeFile, []byte(bridgeLines), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(bridgeFile, todayTS, todayTS)
	bridgeLegacyFile := filepath.Join(bridgeDir, "b2-nomodel.jsonl")
	if err := os.WriteFile(bridgeLegacyFile, []byte(`{"type":"usage","ts":`+strconvFormatInt64(twoDaysAgoTS.UnixMilli())+`,"used":350}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(bridgeLegacyFile, todayTS, todayTS)

	roots := tokenUsageRoots{
		home:            home,
		collieDir:       collieDir,
		cacheDir:        cacheDir,
		codexHome:       codexDir,
		claudeConfigDir: claudeDir,
	}
	col := newTokenUsageCollector(func() tokenUsageRoots { return roots }, func() time.Time { return now })
	got := col.Refresh(context.Background())
	if got == nil {
		t.Fatal("expected non-nil QuotaTokenUsage")
	}

	// Expected per-model totals:
	// claude-sonnet-4-5: today=1500, week=4000
	// gemini-2.5-pro:    today=800,  week=3000
	// gpt-5.4:           today=0,    week=3000
	// o4-mini:           today=1200, week=1200
	// unknown:           today=650 (400 claude + 250 agy), week=1000 (+350 bridge 2d ago)
	// claude-opus-4-6:   today=900,  week=900
	// Totals: today = 5050, week = 13100
	if got.TodayTokens != 5050 || got.WeekTokens != 13100 {
		t.Fatalf("totals = (today=%d, week=%d), want (5050, 13100)", got.TodayTokens, got.WeekTokens)
	}

	// Check descending order, uniqueness, non-empty keys, and exact conservation
	seen := map[string]bool{}
	var sumToday, sumWeek int64
	for i, m := range got.Models {
		if m.Model == "" {
			t.Fatalf("model[%d] has empty key", i)
		}
		if seen[m.Model] {
			t.Fatalf("duplicate model key %q", m.Model)
		}
		seen[m.Model] = true
		if m.TodayTokens < 0 || m.WeekTokens < 0 {
			t.Fatalf("negative tokens on %+v", m)
		}
		if i > 0 && got.Models[i-1].WeekTokens < m.WeekTokens {
			t.Fatalf("models not sorted descending by week_tokens: %+v", got.Models)
		}
		sumToday += m.TodayTokens
		sumWeek += m.WeekTokens
	}
	if sumToday != got.TodayTokens || sumWeek != got.WeekTokens {
		t.Fatalf("model conservation failed: sum=(%d,%d) vs totals=(%d,%d)", sumToday, sumWeek, got.TodayTokens, got.WeekTokens)
	}
	if got.Models[0].Model != "claude-sonnet-4-5" || got.Models[0].TodayTokens != 1500 || got.Models[0].WeekTokens != 4000 {
		t.Fatalf("top model = %+v, want claude-sonnet-4-5 (1500, 4000)", got.Models[0])
	}

	// 3. Top 5 + other folding conservation (6 models in week -> 5 + other; 5 models in today -> 5, no other)
	weekTop := aggregateTopTokenModels(got.Models, got.WeekTokens, "week", 5)
	if len(weekTop) != 6 || !weekTop[5].IsOther || weekTop[5].Tokens != 900 {
		t.Fatalf("weekTop = %+v, want 5 models + trailing other=900", weekTop)
	}
	var weekTopSum int64
	for _, b := range weekTop {
		weekTopSum += b.Tokens
	}
	if weekTopSum != got.WeekTokens {
		t.Fatalf("weekTop conservation failed: %d != %d", weekTopSum, got.WeekTokens)
	}

	todayTop := aggregateTopTokenModels(got.Models, got.TodayTokens, "today", 5)
	if len(todayTop) != 5 {
		t.Fatalf("todayTop len = %d, want 5 (no other row): %+v", len(todayTop), todayTop)
	}
	if todayTop[0].Model != "claude-sonnet-4-5" || todayTop[1].Model != "o4-mini" {
		t.Fatalf("todayTop independent ordering wrong: %+v", todayTop)
	}
	var todayTopSum int64
	for _, b := range todayTop {
		if b.IsOther {
			t.Fatalf("todayTop must not emit other bucket for <=5 models: %+v", todayTop)
		}
		todayTopSum += b.Tokens
	}
	if todayTopSum != got.TodayTokens {
		t.Fatalf("todayTop conservation failed: %d != %d", todayTopSum, got.TodayTokens)
	}
}

func TestTokenUsageTop5AndOtherConservationEdgeCases(t *testing.T) {
	// 8 models with different today vs 7d leaders
	models := []QuotaModelTokenUsage{
		{Model: "m1", TodayTokens: 100, WeekTokens: 8000},
		{Model: "m2", TodayTokens: 200, WeekTokens: 7000},
		{Model: "m3", TodayTokens: 300, WeekTokens: 6000},
		{Model: "m4", TodayTokens: 400, WeekTokens: 5000},
		{Model: "m5", TodayTokens: 500, WeekTokens: 4000},
		{Model: "m6", TodayTokens: 600, WeekTokens: 3000},
		{Model: "m7", TodayTokens: 9000, WeekTokens: 2000}, // #1 today, #7 in 7d
		{Model: "m8", TodayTokens: 50, WeekTokens: 1000},
	}
	todayBuckets := aggregateTopTokenModels(models, 11150, "today", 5)
	if len(todayBuckets) != 6 || todayBuckets[0].Model != "m7" || todayBuckets[0].Tokens != 9000 || !todayBuckets[5].IsOther || todayBuckets[5].Tokens != 350 {
		t.Fatalf("unexpected todayBuckets: %+v", todayBuckets)
	}
	weekBuckets := aggregateTopTokenModels(models, 36000, "week", 5)
	if len(weekBuckets) != 6 || weekBuckets[0].Model != "m1" || !weekBuckets[5].IsOther || weekBuckets[5].Tokens != 6000 {
		t.Fatalf("unexpected weekBuckets: %+v", weekBuckets)
	}
	var sumT, sumW int64
	for _, b := range todayBuckets {
		sumT += b.Tokens
	}
	for _, b := range weekBuckets {
		sumW += b.Tokens
	}
	if sumT != 11150 || sumW != 36000 {
		t.Fatalf("conservation failed: sumT=%d sumW=%d", sumT, sumW)
	}

	// Empty models list -> nil (never fabricates 100% unknown)
	if got := aggregateTopTokenModels(nil, 5000, "today", 5); got != nil {
		t.Fatalf("expected nil for empty models, got %+v", got)
	}

	// Multi-machine merge: one peer with models + one legacy peer without models -> residual attributed to unknown
	merged := mergeQuotaTokenUsage(
		&QuotaTokenUsage{
			TodayTokens: 1000,
			WeekTokens:  4000,
			Models: []QuotaModelTokenUsage{
				{Model: "claude-sonnet-4-5", TodayTokens: 1000, WeekTokens: 4000},
			},
		},
		&QuotaTokenUsage{
			TodayTokens: 500,
			WeekTokens:  2000,
		},
	)
	if merged == nil || merged.TodayTokens != 1500 || merged.WeekTokens != 6000 || len(merged.Models) != 2 {
		t.Fatalf("unexpected mixed-version merge: %+v", merged)
	}
	if merged.Models[1].Model != tokenModelUnknown || merged.Models[1].TodayTokens != 500 || merged.Models[1].WeekTokens != 2000 {
		t.Fatalf("expected legacy peer residual in unknown: %+v", merged.Models)
	}

	// Multi-machine merge where neither peer has models -> keeps Models nil
	legacyMerged := mergeQuotaTokenUsage(
		&QuotaTokenUsage{TodayTokens: 100, WeekTokens: 200},
		&QuotaTokenUsage{TodayTokens: 300, WeekTokens: 400},
	)
	if legacyMerged == nil || legacyMerged.TodayTokens != 400 || legacyMerged.WeekTokens != 600 || len(legacyMerged.Models) != 0 {
		t.Fatalf("expected nil Models for legacy-only merge, got %+v", legacyMerged)
	}
}

func TestTokenUsageLegacyDiskCacheCompatAndUpgrade(t *testing.T) {
	home := t.TempDir()
	collieDir := filepath.Join(home, ".collie")
	cacheDir := filepath.Join(collieDir, "cache")
	claudeProj := filepath.Join(home, ".claude", "projects", "demo")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(claudeProj, 0o755); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 25, 16, 0, 0, 0, time.UTC)
	todayTS := now.Add(-15 * time.Minute)
	todayKey := now.Format("2006-01-02")

	// Write a real Claude transcript file on disk
	claudeFile := filepath.Join(claudeProj, "legacy.jsonl")
	line := `{"type":"assistant","timestamp":"` + todayTS.Format(time.RFC3339) + `","requestId":"rq1","message":{"id":"mg1","model":"claude-sonnet-4-5-20250929","usage":{"input_tokens":1200,"output_tokens":300}}}` + "\n"
	if err := os.WriteFile(claudeFile, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(claudeFile, todayTS, todayTS)
	fi, err := os.Stat(claudeFile)
	if err != nil {
		t.Fatal(err)
	}

	// Write a legacy v1 cache/token-usage.json (days only, NO models field, fresh updated_at)
	legacyCache := map[string]any{
		"version":    1,
		"updated_at": now.Add(-10 * time.Second).UTC().Format(time.RFC3339),
		"files": map[string]any{
			tokenFileCacheKey("claude", claudeFile): map[string]any{
				"size": fi.Size(),
				"mod":  fi.ModTime().UnixNano(),
				"days": map[string]int64{todayKey: 1500},
			},
		},
	}
	raw, _ := json.Marshal(legacyCache)
	if err := os.WriteFile(filepath.Join(cacheDir, "token-usage.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	roots := tokenUsageRoots{
		home:            home,
		collieDir:       collieDir,
		cacheDir:        cacheDir,
		claudeConfigDir: filepath.Join(home, ".claude"),
	}
	col := newTokenUsageCollector(func() tokenUsageRoots { return roots }, func() time.Time { return now })

	// 1. Cold Cached() loads legacy v1 cache immediately at 0ms with exact totals & nil Models
	cold := col.Cached(now)
	if cold == nil || cold.TodayTokens != 1500 || cold.WeekTokens != 1500 || len(cold.Models) != 0 {
		t.Fatalf("legacy cold Cached() = %+v, want today=1500 week=1500 models=nil", cold)
	}

	// 2. GetNonBlocking detects legacy unmodeled entry even inside TTL, upgrades in background, and calls onUpdated
	updatedCh := make(chan struct{}, 1)
	imm := col.GetNonBlocking(now, func() {
		select {
		case updatedCh <- struct{}{}:
		default:
		}
	})
	if imm == nil || imm.TodayTokens != 1500 {
		t.Fatalf("immediate GetNonBlocking = %+v, want today=1500", imm)
	}
	select {
	case <-updatedCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for legacy cache model backfill notification")
	}
	after := col.Cached(now)
	if after == nil || after.TodayTokens != 1500 || len(after.Models) != 1 || after.Models[0].Model != "claude-sonnet-4-5" {
		t.Fatalf("upgraded Cached() = %+v, want 1 model claude-sonnet-4-5", after)
	}

	// 3. Synthetic disk cache containing models reloads cleanly at 0ms in a fresh collector
	colReload := newTokenUsageCollector(func() tokenUsageRoots { return roots }, func() time.Time { return now })
	reloaded := colReload.Cached(now)
	if reloaded == nil || reloaded.TodayTokens != 1500 || len(reloaded.Models) != 1 || reloaded.Models[0].Model != "claude-sonnet-4-5" {
		t.Fatalf("reloaded Cached() = %+v, want persisted model breakdown", reloaded)
	}

	// 4. Atomic disk write leaves zero orphan .tmp files in cacheDir
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("unexpected leftover temp file in cacheDir: %s", e.Name())
		}
	}
}

func TestTokenUsageConcurrencyTimeoutAndMalformedInputGuards(t *testing.T) {
	// 1. Malformed protobuf: non-UTF8 model bytes and uint64 overflow varints must never corrupt output
	var badF4 []byte
	badF4 = append(badF4, pbTestFieldVarint(2, ^uint64(0))...) // MaxUint64 -> ignored
	badF4 = append(badF4, pbTestFieldVarint(3, 1<<62)...)      // > MaxInt64/4 -> ignored
	badF4 = append(badF4, pbTestFieldVarint(5, 420)...)        // valid cached tokens
	var badF1 []byte
	badF1 = append(badF1, pbTestFieldBytes(4, badF4)...)
	badF1 = append(badF1, pbTestFieldBytes(19, []byte{0xff, 0xfe, 0xfd})...) // invalid UTF-8
	badF1 = append(badF1, pbTestFieldBytes(21, []byte("gpt-5.4"))...)        // valid UTF-8 fallback
	blob := pbTestFieldBytes(1, badF1)
	tok, _, _, model := parseAgyGenMetadataTokens(blob)
	if tok != 420 || model != "gpt-5.4" {
		t.Fatalf("parseAgyGenMetadataTokens(malformed) = (tok=%d, model=%q), want (420, gpt-5.4)", tok, model)
	}

	// 2. Cancelled scan must not poison cache with partial/zero entry and must preserve prior totals
	home := t.TempDir()
	collieDir := filepath.Join(home, ".collie")
	cacheDir := filepath.Join(collieDir, "cache")
	claudeProj := filepath.Join(home, ".claude", "projects", "demo")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(claudeProj, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 25, 16, 30, 0, 0, time.UTC)
	todayKey := now.Format("2006-01-02")
	claudeFile := filepath.Join(claudeProj, "race.jsonl")
	line := `{"type":"assistant","timestamp":"` + now.Add(-5*time.Minute).Format(time.RFC3339) + `","requestId":"r1","message":{"id":"m1","model":"gpt-5.4","usage":{"input_tokens":800,"output_tokens":200}}}` + "\n"
	if err := os.WriteFile(claudeFile, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(claudeFile, now, now)
	fi, err := os.Stat(claudeFile)
	if err != nil {
		t.Fatal(err)
	}
	legacy := map[string]any{
		"version":    1,
		"updated_at": now.Add(-10 * time.Second).UTC().Format(time.RFC3339),
		"files": map[string]any{
			tokenFileCacheKey("claude", claudeFile): map[string]any{
				"size": fi.Size(),
				"mod":  fi.ModTime().UnixNano(),
				"days": map[string]int64{todayKey: 1000},
			},
		},
	}
	raw, _ := json.Marshal(legacy)
	if err := os.WriteFile(filepath.Join(cacheDir, "token-usage.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	roots := tokenUsageRoots{
		home:            home,
		collieDir:       collieDir,
		cacheDir:        cacheDir,
		claudeConfigDir: filepath.Join(home, ".claude"),
	}
	col := newTokenUsageCollector(func() tokenUsageRoots { return roots }, func() time.Time { return now })

	// Pre-cancelled context should preserve legacy entry rather than caching empty models
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	fl := &tokenScanFlight{done: make(chan struct{})}
	col.mu.Lock()
	col.inFlight = fl
	col.mu.Unlock()
	col.executeScan(canceledCtx, fl)
	afterCancel := col.Cached(now)
	if afterCancel == nil || afterCancel.TodayTokens != 1000 || len(afterCancel.Models) != 0 {
		t.Fatalf("after canceled scan: got %+v, want preserved legacy today=1000 models=nil", afterCancel)
	}

	// Concurrent GetNonBlocking + Cached + Refresh under -race must stay consistent and backfill cleanly
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = col.GetNonBlocking(now, nil)
			_ = col.Cached(now)
		}()
	}
	wg.Wait()
	final := col.Refresh(context.Background())
	if final == nil || final.TodayTokens != 1000 || len(final.Models) != 1 || final.Models[0].Model != "gpt-5.4" {
		t.Fatalf("after concurrent backfill: got %+v, want today=1000 gpt-5.4", final)
	}
}

func TestWebQuotaTokenFooterContracts(t *testing.T) {
	requireNode(t)
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const htmlSrc = fs.readFileSync("web/index.html", "utf8");
const cssSrc = fs.readFileSync("web/quota.css", "utf8");
const jsSrc = fs.readFileSync("web/quota.js", "utf8");
const i18nSrc = fs.readFileSync("web/i18n.js", "utf8");
const demoHtmlSrc = fs.readFileSync("docs/demo/index.html", "utf8");
const demoCssSrc = fs.readFileSync("docs/demo/quota.css", "utf8");
const demoJsSrc = fs.readFileSync("docs/demo/quota.js", "utf8");
const demoI18nSrc = fs.readFileSync("docs/demo/i18n.js", "utf8");
const goTokSrc = fs.readFileSync("internal/collie/token_usage.go", "utf8");

// 1. Static HTML / CSS / Demo sync / Open-source cleanliness contracts
assert.ok(
  htmlSrc.includes('id="qp-usage-row"') &&
  htmlSrc.includes('id="qp-usage-toggle"') &&
  htmlSrc.includes('id="qp-usage-summary"') &&
  htmlSrc.includes('id="qp-usage-detail"') &&
  htmlSrc.includes('id="qp-usage-tabs"') &&
  htmlSrc.includes('id="qp-usage-models"') &&
  htmlSrc.includes('id="qp-usage-link"'),
  "web/index.html must include quota footer usage toggle, collapsible model detail & link"
);
assert.ok(
  demoHtmlSrc.includes('id="qp-usage-detail"') &&
  demoJsSrc.includes("buildTokenModelBreakdown") &&
  demoCssSrc.includes(".qp-usage-detail") &&
  demoI18nSrc.includes("quota.usageOtherModels"),
  "docs/demo must be synced with quota token model breakdown"
);

assert.ok(cssSrc.includes(".qp-usage-row") && cssSrc.includes(".qp-usage-toggle") && cssSrc.includes(".qp-usage-detail") && cssSrc.includes("font-variant-numeric: tabular-nums"), "quota.css must style usage footer row & breakdown with tabular-nums");
assert.ok(cssSrc.includes(".qp-usage-link:focus-visible") && cssSrc.includes(".qp-usage-toggle:focus-visible") && cssSrc.includes(".qp-usage-tab:focus-visible") && cssSrc.includes("min-block-size: 24px"), "usage controls must have :focus-visible ring and >=24px target size");
assert.ok(cssSrc.includes("@starting-style") && cssSrc.includes("translate3d(0, -4px, 0)") && cssSrc.includes("prefers-reduced-motion: reduce"), "breakdown disclosure must use pure GPU transition with reduced-motion guard");
assert.ok(cssSrc.includes("forced-colors: active") && cssSrc.includes("color: LinkText"), "usage link must support forced-colors mode");
assert.ok(cssSrc.includes("prefers-contrast: more"), "usage footer must reinforce contrast for prefers-contrast: more");
assert.ok(htmlSrc.includes('class="qp-usage-caret"') && htmlSrc.includes("<svg"), "disclosure caret must be monochrome inline SVG");

// Bilingual parity for all quota usage i18n keys
for (const k of [
  "quota.usageBoth", "quota.usageToday", "quota.usageWeek", "quota.usageLinkTitle",
  "quota.usageExpandHint", "quota.usageCollapseHint", "quota.usagePeriodAria",
  "quota.usagePeriodToday", "quota.usagePeriodWeek", "quota.usageTotalCompact",
  "quota.usageOtherModels", "quota.usageUnknownModel", "quota.usageNoModelData",
  "quota.usageEmptyToday", "quota.usageEmptyWeek",
]) {
  assert.strictEqual(i18nSrc.split('"' + k + '":').length - 1, 2, "i18n.js must define both zh and en for " + k);
}

// Open-source guardrail: no hardcoded loopback/private URLs in token footer sources
for (const [name, src] of [["token_usage.go", goTokSrc], ["web/quota.js", jsSrc], ["web/quota.css", cssSrc]]) {
  assert.ok(!/https?:\/\/(?:127\.0\.0\.1|localhost|10\.\d+\.\d+\.\d+|192\.168\.)/i.test(src), name + " must never hardcode local or private plugin URLs");
}

// 2. Runtime VM tests for web/quota.js
function makeClassList() {
  const set = new Set();
  return {
    add: (...cs) => cs.forEach((c) => c && set.add(c)),
    remove: (...cs) => cs.forEach((c) => set.delete(c)),
    toggle: (c, f) => { const on = f === undefined ? !set.has(c) : !!f; if (on) set.add(c); else set.delete(c); return on; },
    contains: (c) => set.has(c),
  };
}
function makeEl(id = "") {
  const listeners = new Map(), attrs = new Map(), styles = new Map();
  let popOpen = false;
  const el = {
    id, textContent: "", innerHTML: "", title: "", hidden: false, disabled: false,
    classList: makeClassList(),
    style: {
      setProperty(k, v) { styles.set(k, String(v)); },
      getPropertyValue(k) { return styles.get(k) || ""; },
      left: "", right: "", top: "", bottom: "",
    },
    addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
    dispatch(type, ev = {}) {
      const e = { type, target: el, stopPropagation() {}, preventDefault() {}, ...ev };
      for (const fn of [...(listeners.get(type) || [])]) fn(e);
    },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.get(k) ?? ""; },
    removeAttribute(k) { attrs.delete(k); },
    matches(sel) { return sel === ":popover-open" ? popOpen : false; },
    showPopover() { popOpen = true; el.dispatch("toggle", { newState: "open" }); },
    hidePopover() { popOpen = false; el.dispatch("toggle", { newState: "closed" }); },
    getBoundingClientRect() { return { left: 160, right: 192, top: 840, bottom: 872, width: 32, height: 32 }; },
    focus() {},
    contains() { return false; },
  };
  return el;
}

const els = new Map();
const getEl = (sel) => { if (!els.has(sel)) els.set(sel, makeEl(sel)); return els.get(sel); };
const doc = {
  querySelector: (sel) => getEl(sel),
  querySelectorAll: () => [],
  createElement: (t) => makeEl(t),
  body: { append() {} },
  addEventListener() {},
};
let lang = "zh";
const dict = {
  zh: {
    "quota.usageBoth": "今日 {today} · 7日 {week} tok",
    "quota.usageToday": "今日 {today} tok",
    "quota.usageWeek": "7日 {week} tok",
    "quota.usageLinkTitle": "打开 {name}",
    "quota.usageExpandHint": "展开按模型用量明细",
    "quota.usageCollapseHint": "收起按模型用量明细",
    "quota.usagePeriodToday": "今日",
    "quota.usagePeriodWeek": "7日",
    "quota.usageTotalCompact": "{tokens} tok",
    "quota.usageOtherModels": "其余",
    "quota.usageUnknownModel": "未知模型",
    "quota.usageNoModelData": "暂无按模型明细",
    "quota.usageEmptyToday": "今日暂无用量",
    "quota.usageEmptyWeek": "7日暂无用量",
  },
  en: {
    "quota.usageBoth": "Today {today} · 7d {week} tok",
    "quota.usageToday": "Today {today} tok",
    "quota.usageWeek": "7d {week} tok",
    "quota.usageLinkTitle": "Open {name}",
    "quota.usageExpandHint": "Show token usage by model",
    "quota.usageCollapseHint": "Hide token usage by model",
    "quota.usagePeriodToday": "Today",
    "quota.usagePeriodWeek": "7d",
    "quota.usageTotalCompact": "{tokens} tok",
    "quota.usageOtherModels": "Other",
    "quota.usageUnknownModel": "Unknown",
    "quota.usageNoModelData": "Model breakdown unavailable",
    "quota.usageEmptyToday": "No usage today",
    "quota.usageEmptyWeek": "No usage in 7d",
  },
};
const ctx = {
  console, Math, Date, JSON, Set, Map, Array, Object, Number, String, Boolean, URL, Promise,
  setInterval: () => 1, clearInterval() {}, setTimeout: () => 1, clearTimeout() {},
  CSS: { supports: () => true },
  matchMedia: () => ({ matches: false }),
  document: doc,
};
ctx.window = {
  innerWidth: 1440, innerHeight: 900,
  addEventListener() {},
  CollieI18n: {
    t(key, vars, fb) {
      const tpl = (dict[lang] && dict[lang][key]) || fb || key;
      return !vars ? tpl : tpl.replace(/\{([a-zA-Z0-9_]+)\}/g, (m, k) => (vars[k] !== undefined ? String(vars[k]) : m));
    },
  },
};
vm.createContext(ctx);
vm.runInContext(jsSrc, ctx);
const Q = ctx.window.__collieQuota;

// Compact formatter edge cases
assert.strictEqual(Q.formatCompactTokens(0), "");
assert.strictEqual(Q.formatCompactTokens(-100), "");
assert.strictEqual(Q.formatCompactTokens(420), "420");
assert.strictEqual(Q.formatCompactTokens(999.6), "1K");
assert.strictEqual(Q.formatCompactTokens(1000), "1K");
assert.strictEqual(Q.formatCompactTokens(12400), "12.4K");
assert.strictEqual(Q.formatCompactTokens(84000), "84K");
assert.strictEqual(Q.formatCompactTokens(999600), "1M");
assert.strictEqual(Q.formatCompactTokens(12400000), "12.4M");
assert.strictEqual(Q.formatCompactTokens(84000000), "84M");
assert.strictEqual(Q.formatCompactTokens(1250000000), "1.3B");

// Bilingual summary formatting & graceful zero omission
assert.strictEqual(Q.formatTokenUsageSummary({ today_tokens: 12400000, week_tokens: 84000000 }), "今日 12.4M · 7日 84M tok");
assert.strictEqual(Q.formatTokenUsageSummary({ today_tokens: 0, week_tokens: 84000000 }), "7日 84M tok");
assert.strictEqual(Q.formatTokenUsageSummary({ today_tokens: 12400000, week_tokens: 0 }), "今日 12.4M tok");
assert.strictEqual(Q.formatTokenUsageSummary({ today_tokens: 0, week_tokens: 0 }), "");
assert.strictEqual(Q.formatTokenUsageSummary(null), "");
lang = "en";
assert.strictEqual(Q.formatTokenUsageSummary({ today_tokens: 12400000, week_tokens: 84000000 }), "Today 12.4M · 7d 84M tok");
assert.strictEqual(Q.formatTokenUsageSummary({ today_tokens: 0, week_tokens: 84000000 }), "7d 84M tok");
lang = "zh";

// Usage link URL safety allowlist
assert.strictEqual(Q.isSafeUsageLinkURL("/plugins/my-stats/"), true);
assert.strictEqual(Q.isSafeUsageLinkURL("https://usage.example.com/"), true);
assert.strictEqual(Q.isSafeUsageLinkURL("http://example.com/"), false);
assert.strictEqual(Q.isSafeUsageLinkURL("javascript:alert(1)"), false);
assert.strictEqual(Q.isSafeUsageLinkURL("/plugins/../etc/"), false);

// DOM rendering across all 4 states
Q.init({ api: async () => ({ updated_at: "2026-12-06T10:00:00Z", agents: [] }), toast() {} });
const baseAgent = { kind: "codex", name: "Codex", plan: "Plus", status: "ok", pools: [{ group: "", windows: [{ id: "5h", label: "5 小时窗口", remaining_pct: 75 }] }] };

// State 1: no token_usage and no usage_link -> footer row completely hidden
Q.onEvent({ updated_at: "2026-12-06T10:00:00Z", agents: [baseAgent] });
Q.open(getEl("#nav-quota"));
assert.strictEqual(getEl("#qp-usage-row").hidden, true);
assert.strictEqual(getEl("#qp-usage-summary").hidden, true);
assert.strictEqual(getEl("#qp-usage-link").hidden, true);

// State 2: token_usage only (no plugin) -> summary visible, link hidden, zero tokens inside engine cards
Q.onEvent({
  updated_at: "2026-12-06T10:00:00Z",
  agents: [baseAgent],
  token_usage: { today_tokens: 12400000, week_tokens: 84000000 },
});
assert.strictEqual(getEl("#qp-usage-row").hidden, false);
assert.strictEqual(getEl("#qp-usage-summary").hidden, false);
assert.strictEqual(getEl("#qp-usage-summary").textContent, "今日 12.4M · 7日 84M tok");
assert.strictEqual(getEl("#qp-usage-link").hidden, true);
assert.ok(!getEl("#qp-body").innerHTML.includes("12.4M") && !getEl("#qp-body").innerHTML.includes("84M"), "engine cards must have ZERO token numbers");

// State 3: token_usage + valid plugin link -> both visible with dynamic plugin name
Q.onEvent({
  updated_at: "2026-12-06T10:00:00Z",
  agents: [baseAgent],
  token_usage: { today_tokens: 12400000, week_tokens: 84000000 },
  usage_link: { plugin_id: "stats-board", name: "My Usage Board", url: "/plugins/stats-board/" },
});
assert.strictEqual(getEl("#qp-usage-row").hidden, false);
assert.strictEqual(getEl("#qp-usage-link").hidden, false);
assert.strictEqual(getEl("#qp-usage-link").getAttribute("href"), "/plugins/stats-board/");
assert.strictEqual(getEl("#qp-usage-link-name").textContent, "My Usage Board");
assert.strictEqual(getEl("#qp-usage-link").title, "打开 My Usage Board");

// Language toggle immediately updates summary & link title
lang = "en";
Q.onLangChange();
assert.strictEqual(getEl("#qp-usage-summary").textContent, "Today 12.4M · 7d 84M tok");
assert.strictEqual(getEl("#qp-usage-link").title, "Open My Usage Board");
lang = "zh";
Q.onLangChange();

// State 4: unsafe plugin URL is rejected cleanly
Q.onEvent({
  updated_at: "2026-12-06T10:00:00Z",
  agents: [baseAgent],
  token_usage: { today_tokens: 0, week_tokens: 84000000 },
  usage_link: { plugin_id: "evil", name: "Bad", url: "javascript:alert(1)" },
});
assert.strictEqual(getEl("#qp-usage-row").hidden, false);
assert.strictEqual(getEl("#qp-usage-summary").textContent, "7日 84M tok");
assert.strictEqual(getEl("#qp-usage-link").hidden, true);

// State 5: multi-machine SSE local merge preserves remote machine token usage
Q.onEvent({
  updated_at: "2026-12-06T10:00:00Z",
  agents: [baseAgent],
  token_usage: { today_tokens: 10000000, week_tokens: 50000000 },
  machines: [
    { machine: "", name: "hub", local: true, online: true, agents: [baseAgent], token_usage: { today_tokens: 6000000, week_tokens: 30000000 } },
    { machine: "mac", name: "Mac", local: false, online: true, agents: [baseAgent], token_usage: { today_tokens: 4000000, week_tokens: 20000000 } },
  ],
});
assert.strictEqual(getEl("#qp-usage-summary").textContent, "今日 10M · 7日 50M tok");
// Local SSE update arrives (no machines field): local updates from 6M->8M, remote 4M preserved -> 12M!
Q.onEvent({
  updated_at: "2026-12-06T10:01:00Z",
  agents: [baseAgent],
  token_usage: { today_tokens: 8000000, week_tokens: 32000000 },
  usage_link: { plugin_id: "stats-board", name: "Stats Deck", url: "/plugins/stats-board/" },
});
assert.strictEqual(getEl("#qp-usage-summary").textContent, "今日 12M · 7日 52M tok");
assert.strictEqual(getEl("#qp-usage-link").hidden, false);
assert.strictEqual(getEl("#qp-usage-link-name").textContent, "Stats Deck");

// State 6: buildTokenModelBreakdown pure logic (Top 5 + other, conservation, 0 negative/NaN, <1% floor)
const bd7 = Q.buildTokenModelBreakdown({
  today_tokens: 10000,
  week_tokens: 100000,
  models: [
    { model: "claude-sonnet-4-5", today_tokens: 4000, week_tokens: 30000 },
    { model: "gpt-5.4", today_tokens: 2500, week_tokens: 25000 },
    { model: "gemini-2.5-pro", today_tokens: 1500, week_tokens: 15000 },
    { model: "claude-opus-4-6", today_tokens: 900, week_tokens: 12000 },
    { model: "o4-mini", today_tokens: 600, week_tokens: 8000 },
    { model: "claude-haiku-4-5", today_tokens: 470, week_tokens: 6000 },
    { model: "", today_tokens: 30, week_tokens: 4000 },
    { model: "bad-neg", today_tokens: -50, week_tokens: NaN },
  ],
}, "today", 5);
assert.strictEqual(bd7.hasModels, true);
assert.strictEqual(bd7.total, 10000);
assert.strictEqual(bd7.items.length, 6, "Top 5 + 其余");
assert.strictEqual(bd7.items[0].model, "claude-sonnet-4-5");
assert.strictEqual(bd7.items[0].pctText, "40%");
assert.strictEqual(bd7.items[5].isOther, true);
assert.strictEqual(bd7.items[5].tokens, 500);
assert.strictEqual(bd7.items[5].pctText, "5%");
assert.strictEqual(bd7.items.reduce((a, b) => a + b.tokens, 0), 10000, "today breakdown total conservation");
assert.strictEqual(Q.formatTokenSharePct(20, 10000), "<1%");
assert.strictEqual(Q.formatTokenSharePct(NaN, 10000), "0%");

// State 7: Interactive expand -> switch Today/7d -> keyboard switch -> collapse -> close reset
Q.onEvent({
  updated_at: "2026-12-06T10:02:00Z",
  agents: [baseAgent],
  token_usage: {
    today_tokens: 10000,
    week_tokens: 100000,
    models: [
      { model: "claude-sonnet-4-5", today_tokens: 4000, week_tokens: 20000 },
      { model: "gpt-5.4", today_tokens: 2500, week_tokens: 45000 },
      { model: "gemini-2.5-pro", today_tokens: 1500, week_tokens: 15000 },
      { model: "claude-opus-4-6", today_tokens: 900, week_tokens: 8000 },
      { model: "o4-mini", today_tokens: 600, week_tokens: 6000 },
      { model: "claude-haiku-4-5", today_tokens: 500, week_tokens: 6000 },
    ],
  },
});
// Default collapsed: zero bloat
assert.strictEqual(getEl("#qp-usage-detail").hidden, true);
assert.strictEqual(getEl("#qp-usage-toggle").getAttribute("aria-expanded"), "false");

// Click toggle -> expands in-place showing Today (claude-sonnet-4-5 #1, plus 其余)
getEl("#qp-usage-toggle").dispatch("click");
assert.strictEqual(getEl("#qp-usage-detail").hidden, false);
assert.strictEqual(getEl("#qp-usage-toggle").getAttribute("aria-expanded"), "true");
assert.strictEqual(getEl("#qp-usage-tab-today").getAttribute("aria-selected"), "true");
assert.strictEqual(getEl("#qp-usage-tab-week").getAttribute("aria-selected"), "false");
assert.strictEqual(getEl("#qp-usage-detail-total").textContent, "10K tok");
assert.ok(getEl("#qp-usage-models").innerHTML.indexOf("claude-sonnet-4-5") < getEl("#qp-usage-models").innerHTML.indexOf("gpt-5.4"), "Today must rank claude-sonnet-4-5 ahead of gpt-5.4");
assert.ok(getEl("#qp-usage-models").innerHTML.includes("其余"), "6 models must fold into 其余");

// Switch to 7d -> gpt-5.4 becomes #1
getEl("#qp-usage-tab-week").dispatch("click");
assert.strictEqual(getEl("#qp-usage-tab-today").getAttribute("aria-selected"), "false");
assert.strictEqual(getEl("#qp-usage-tab-week").getAttribute("aria-selected"), "true");
assert.strictEqual(getEl("#qp-usage-detail-total").textContent, "100K tok");
assert.ok(getEl("#qp-usage-models").innerHTML.indexOf("gpt-5.4") < getEl("#qp-usage-models").innerHTML.indexOf("claude-sonnet-4-5"), "7d must rank gpt-5.4 ahead of claude-sonnet-4-5");

// Keyboard ArrowLeft returns to Today
getEl("#qp-usage-tabs").dispatch("keydown", { key: "ArrowLeft" });
assert.strictEqual(getEl("#qp-usage-tab-today").getAttribute("aria-selected"), "true");

// Click toggle again -> collapses cleanly
getEl("#qp-usage-toggle").dispatch("click");
assert.strictEqual(getEl("#qp-usage-detail").hidden, true);
assert.strictEqual(getEl("#qp-usage-toggle").getAttribute("aria-expanded"), "false");

// Expand then close popover -> next open resets to collapsed
getEl("#qp-usage-toggle").dispatch("click");
assert.strictEqual(getEl("#qp-usage-detail").hidden, false);
Q.close();
assert.strictEqual(getEl("#qp-usage-detail").hidden, true);
assert.strictEqual(getEl("#qp-usage-toggle").getAttribute("aria-expanded"), "false");

// State 8: Fallback when no model data (legacy cache) -> never blank, never fabricates numbers
Q.open(getEl("#nav-quota"));
Q.onEvent({
  updated_at: "2026-12-06T10:03:00Z",
  agents: [baseAgent],
  token_usage: { today_tokens: 2000, week_tokens: 9000 },
});
getEl("#qp-usage-toggle").dispatch("click");
assert.strictEqual(getEl("#qp-usage-detail").hidden, false);
assert.ok(getEl("#qp-usage-models").innerHTML.includes("暂无按模型明细"), "legacy payload without models must render fallback copy");

// State 9: today=0 & week>0 auto-selects 7d on expand, and shows clean empty copy if switched to Today
Q.close();
Q.open(getEl("#nav-quota"));
Q.onEvent({
  updated_at: "2026-12-06T10:04:00Z",
  agents: [baseAgent],
  token_usage: {
    today_tokens: 0,
    week_tokens: 5000,
    models: [{ model: "gpt-5.4", today_tokens: 0, week_tokens: 5000 }],
  },
});
getEl("#qp-usage-toggle").dispatch("click");
assert.strictEqual(getEl("#qp-usage-tab-week").getAttribute("aria-selected"), "true");
assert.ok(getEl("#qp-usage-models").innerHTML.includes("gpt-5.4"));
getEl("#qp-usage-tab-today").dispatch("click");
assert.ok(getEl("#qp-usage-models").innerHTML.includes("今日暂无用量"));

// State 10: XSS & malformed model name defense ("N/A" -> unknown, HTML/quote chars escaped)
Q.close();
Q.open(getEl("#nav-quota"));
const xssModel = 'evil<img src=x onerror=alert(1)>"\'';
Q.onEvent({
  updated_at: "2026-12-06T10:05:00Z",
  agents: [baseAgent],
  token_usage: {
    today_tokens: 3000,
    week_tokens: 3000,
    models: [
      { model: xssModel, today_tokens: 2000, week_tokens: 2000 },
      { model: "N/A", today_tokens: 1000, week_tokens: 1000 },
    ],
  },
});
getEl("#qp-usage-toggle").dispatch("click");
const modelsHTML = getEl("#qp-usage-models").innerHTML;
assert.ok(!modelsHTML.includes("<img"), "model names must be HTML-escaped to prevent XSS");
assert.ok(modelsHTML.includes("&lt;img") && modelsHTML.includes("&quot;") && modelsHTML.includes("&#39;"), "escaped XSS characters expected");
assert.ok(modelsHTML.includes("未知模型"), "N/A model name must collapse to unknown");
`
	runNodeScript(t, script)
}
