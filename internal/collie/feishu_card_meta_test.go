package collie

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	larkcallback "github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
)

func TestFeishuCardTaskMetaDefaultOffVerbatim(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 5, 1, 10, 12, 0, 0, time.UTC)
	sp := &Super{
		st: &State{
			Entries: []*Entry{
				{ID: "e1", Role: "user", Thread: mainThread, Text: "Please refactor OAuth", At: now.Add(-12 * time.Minute), Topic: "OAuth Refactor"},
				{ID: "e2", Role: "collie", Thread: mainThread, Text: "Choose rollout strategy", At: now, Topic: "OAuth Refactor", Options: []string{"Canary", "Full"}},
			},
			Workers: map[string]*Worker{
				"w1": {Name: "w1", Kind: "claude", Topic: "OAuth Refactor", CreatedAt: now.Add(-10 * time.Minute), OriginEntry: "e1"},
			},
		},
		routerUsage: ctxUsage{Used: 95000, Window: 200000},
	}
	fa := newFeishuAdapter(sp, nil)
	defaultCfg := defaultFeishuConfig()
	if defaultCfg.CardTaskMeta {
		t.Fatal("defaultFeishuConfig().CardTaskMeta must be false")
	}

	cases := []struct {
		name     string
		entry    Entry
		resolved string
		wantHdr  string
	}{
		{
			name:    "normal",
			entry:   Entry{ID: "e_norm", Role: "collie", Thread: mainThread, Text: "All checks passed", At: now, Topic: "OAuth Refactor"},
			wantHdr: "Collie",
		},
		{
			name:    "needs_action_options",
			entry:   Entry{ID: "e2", Role: "collie", Thread: mainThread, Text: "Choose rollout strategy", At: now, Topic: "OAuth Refactor", Options: []string{"Canary", "Full"}},
			wantHdr: "Collie · 需要你",
		},
		{
			name:    "needs_action_check",
			entry:   Entry{ID: "e_chk", Role: "collie", Thread: mainThread, Text: "Please review PR", At: now, Topic: "OAuth Refactor", Check: true},
			wantHdr: "Collie · 需要你",
		},
		{
			name:    "error",
			entry:   Entry{ID: "e_err", Role: "collie", Thread: mainThread, Text: "Build failed", At: now, Topic: "OAuth Refactor", Tone: "error"},
			wantHdr: "Collie · 出错了",
		},
		{
			name:     "resolved",
			entry:    Entry{ID: "e2", Role: "collie", Thread: mainThread, Text: "Choose rollout strategy", At: now, Topic: "OAuth Refactor", Options: []string{"Canary"}},
			resolved: "已选择：Canary",
			wantHdr:  "Collie · 已处理",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			meta := fa.resolveCardTaskMeta(&tc.entry, defaultCfg)
			if meta != nil {
				t.Fatalf("resolveCardTaskMeta with CardTaskMeta=false returned %+v, want nil", meta)
			}
			got, err := marshalCardJSON(buildFeishuEntryCardWithOptions(&tc.entry, "http://127.0.0.1:7788/#/collie", tc.resolved, "ou_owner_1", meta))
			if err != nil {
				t.Fatal(err)
			}
			baseline, err := marshalCardJSON(buildFeishuEntryCardWithMention(&tc.entry, "http://127.0.0.1:7788/#/collie", tc.resolved, "ou_owner_1"))
			if err != nil {
				t.Fatal(err)
			}
			if got != baseline {
				t.Fatalf("default-off card JSON diverged from baseline:\ngot:  %s\nwant: %s", got, baseline)
			}
			var doc struct {
				Header struct {
					Title struct {
						Content string `json:"content"`
					} `json:"title"`
				} `json:"header"`
				Body struct {
					Elements []map[string]any `json:"elements"`
				} `json:"body"`
			}
			if err := json.Unmarshal([]byte(got), &doc); err != nil {
				t.Fatal(err)
			}
			if doc.Header.Title.Content != tc.wantHdr {
				t.Fatalf("header title = %q, want %q", doc.Header.Title.Content, tc.wantHdr)
			}
			last := doc.Body.Elements[len(doc.Body.Elements)-1]
			if last["content"] != larkFooterMarkdown {
				t.Fatalf("footer = %q, want verbatim default %q", last["content"], larkFooterMarkdown)
			}
		})
	}

	// Notices card with nil meta matches baseline byte-for-byte.
	ns := []notice{{text: "Done", entryID: "e_norm"}}
	if got, want := buildFeishuNoticesCardWithMeta(ns, "http://127.0.0.1:7788/#/collie", "ou_owner_1", nil), buildFeishuNoticesCard(ns, "http://127.0.0.1:7788/#/collie", "ou_owner_1"); got != want {
		t.Fatalf("notices default-off diverged:\ngot:  %s\nwant: %s", got, want)
	}
}

func TestFeishuCardTaskMetaConfigRoundtripAndLegacyCompat(t *testing.T) {
	t.Parallel()

	// Legacy config JSON lacking card_task_meta deserializes safely to false.
	legacy := parseFeishuConfig(json.RawMessage(`{"region":"cn","app_id":"cli_legacy","allow_open_ids":["ou_1"],"group_mention_only":true,"instant_chat_sync":true}`))
	if legacy.CardTaskMeta {
		t.Fatalf("legacy config must default CardTaskMeta=false, got true")
	}
	if empty := parseFeishuConfig(nil); empty.CardTaskMeta {
		t.Fatalf("empty config must default CardTaskMeta=false")
	}
	if nullCfg := parseFeishuConfig(json.RawMessage(`null`)); nullCfg.CardTaskMeta {
		t.Fatalf("null config must default CardTaskMeta=false")
	}

	// Explicit true / false parsing.
	onCfg := parseFeishuConfig(json.RawMessage(`{"app_id":"cli_on","card_task_meta":true}`))
	if !onCfg.CardTaskMeta {
		t.Fatalf("expected CardTaskMeta=true")
	}
	offCfg := parseFeishuConfig(json.RawMessage(`{"app_id":"cli_off","card_task_meta":false}`))
	if offCfg.CardTaskMeta {
		t.Fatalf("expected CardTaskMeta=false")
	}

	// ValidateSave + SanitizeConfig roundtrip.
	fa := newFeishuAdapter(nil, nil)
	norm, err := fa.ValidateSave(json.RawMessage(`{"region":"intl","app_id":"cli_rt","allow_open_id":"ou_1","card_task_meta":true}`))
	if err != nil {
		t.Fatalf("ValidateSave: %v", err)
	}
	san := fa.SanitizeConfig(IntegrationConfig{Config: norm})
	if v, ok := san["card_task_meta"].(bool); !ok || !v {
		t.Fatalf("SanitizeConfig card_task_meta = %#v, want true", san["card_task_meta"])
	}

	// Full HTTP API + SQLite persistence roundtrip.
	home := t.TempDir()
	s := &Server{home: home, token: "tok-meta-test"}
	sp, err := newSuper(s, home)
	if err != nil {
		t.Fatalf("newSuper: %v", err)
	}
	t.Cleanup(func() { sp.db.Close() })
	s.sup = sp

	mux := http.NewServeMux()
	s.superRoutes(mux)

	payload := map[string]any{
		"enabled": false,
		"config": map[string]any{
			"region":             "cn",
			"app_id":             "cli_persist_1",
			"allow_open_id":      "ou_persist_1",
			"group_mention_only": true,
			"instant_chat_sync":  true,
			"card_task_meta":     true,
		},
	}
	body, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, "/api/super/integrations/feishu", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer tok-meta-test")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST save status=%d body=%s", rec.Code, rec.Body.String())
	}

	reqGet := httptest.NewRequest(http.MethodGet, "/api/super/integrations", nil)
	reqGet.Header.Set("Authorization", "Bearer tok-meta-test")
	recGet := httptest.NewRecorder()
	mux.ServeHTTP(recGet, reqGet)
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET integrations status=%d body=%s", recGet.Code, recGet.Body.String())
	}
	var views struct {
		Integrations []IntegrationView `json:"integrations"`
	}
	if err := json.Unmarshal(recGet.Body.Bytes(), &views); err != nil {
		t.Fatalf("unmarshal GET integrations: %v", err)
	}
	var fsView *IntegrationView
	for i := range views.Integrations {
		if views.Integrations[i].Kind == feishuKind {
			fsView = &views.Integrations[i]
			break
		}
	}
	if fsView == nil {
		t.Fatal("feishu integration view missing")
	}
	if v, ok := fsView.Config["card_task_meta"].(bool); !ok || !v {
		t.Fatalf("GET integration card_task_meta = %#v, want true", fsView.Config["card_task_meta"])
	}

	// Re-applying credentials via feishuOnboarder preserves card_task_meta=true.
	ob := newFeishuOnboarder(sp, sp.integrations)
	if err := ob.applyCredentials("cli_swapped_2", "sec_dummy_2", "cn", "ou_owner_2"); err != nil {
		t.Fatalf("applyCredentials: %v", err)
	}
	afterSwap := parseFeishuConfig(sp.integrations.ConfigSnapshot(feishuKind).Config)
	if !afterSwap.CardTaskMeta {
		t.Fatal("applyCredentials must preserve CardTaskMeta=true across bot swap")
	}
}

func TestFeishuCardTaskMetaHeaderTitlesAndFallback(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name         string
		entry        Entry
		resolved     string
		meta         *feishuCardTaskMeta
		wantTitle    string
		wantTemplate string
	}{
		{
			name:         "normal_with_topic",
			entry:        Entry{ID: "e1", Text: "Done"},
			meta:         &feishuCardTaskMeta{Topic: "OAuth Login Refactor"},
			wantTitle:    "OAuth Login Refactor",
			wantTemplate: "default",
		},
		{
			name:         "options_with_topic",
			entry:        Entry{ID: "e2", Text: "Pick one", Options: []string{"A", "B"}},
			meta:         &feishuCardTaskMeta{Topic: "发布检查"},
			wantTitle:    "发布检查 · 需要你",
			wantTemplate: "orange",
		},
		{
			name:         "check_with_topic",
			entry:        Entry{ID: "e3", Text: "Confirm deployment", Check: true},
			meta:         &feishuCardTaskMeta{Topic: "发布检查"},
			wantTitle:    "发布检查 · 需要你",
			wantTemplate: "orange",
		},
		{
			name:         "blocked_with_topic",
			entry:        Entry{ID: "e4", Text: "Waiting approval", Tone: "blocked"},
			meta:         &feishuCardTaskMeta{Topic: "权限审批"},
			wantTitle:    "权限审批 · 需要你",
			wantTemplate: "orange",
		},
		{
			name:         "error_with_topic",
			entry:        Entry{ID: "e5", Text: "Tests failed", Tone: "error"},
			meta:         &feishuCardTaskMeta{Topic: "CI 排查"},
			wantTitle:    "CI 排查 · 出错了",
			wantTemplate: "red",
		},
		{
			name:         "resolved_with_topic",
			entry:        Entry{ID: "e6", Text: "Pick one", Options: []string{"A"}},
			resolved:     "已选择：A",
			meta:         &feishuCardTaskMeta{Topic: "发布检查"},
			wantTitle:    "发布检查 · 已处理",
			wantTemplate: "grey",
		},
		{
			name:         "empty_topic_falls_back_to_default_normal",
			entry:        Entry{ID: "e7", Text: "Done"},
			meta:         &feishuCardTaskMeta{Duration: 2 * time.Minute},
			wantTitle:    "Collie",
			wantTemplate: "default",
		},
		{
			name:         "empty_topic_falls_back_to_default_needs_action",
			entry:        Entry{ID: "e8", Text: "Pick one", Options: []string{"A"}},
			meta:         &feishuCardTaskMeta{Duration: 2 * time.Minute},
			wantTitle:    "Collie · 需要你",
			wantTemplate: "orange",
		},
		{
			name:         "empty_topic_falls_back_to_default_error",
			entry:        Entry{ID: "e9", Text: "Failed", Tone: "error"},
			meta:         &feishuCardTaskMeta{Duration: 2 * time.Minute},
			wantTitle:    "Collie · 出错了",
			wantTemplate: "red",
		},
		{
			name:         "empty_topic_falls_back_to_default_resolved",
			entry:        Entry{ID: "e10", Text: "Pick one", Options: []string{"A"}},
			resolved:     "已处理",
			meta:         &feishuCardTaskMeta{Duration: 2 * time.Minute},
			wantTitle:    "Collie · 已处理",
			wantTemplate: "grey",
		},
		{
			name:         "long_topic_clipped_cleanly_preserving_status",
			entry:        Entry{ID: "e11", Text: "Confirm?", Check: true},
			meta:         &feishuCardTaskMeta{Topic: strings.Repeat("甲", 55)},
			wantTitle:    strings.Repeat("甲", feishuHeaderTopicMaxRunes) + "… · 需要你",
			wantTemplate: "orange",
		},
		{
			name:         "topic_sanitizes_control_chars_and_bare_ipv6",
			entry:        Entry{ID: "e12", Text: "Ready"},
			meta:         &feishuCardTaskMeta{Topic: "同步节点（http://[2001:db8::1]:8443）\n状态检查"},
			wantTitle:    "同步节点 状态检查",
			wantTemplate: "default",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			card := buildFeishuEntryCardWithOptions(&tc.entry, "", tc.resolved, "", tc.meta)
			hdr := card["header"].(map[string]any)
			title := hdr["title"].(map[string]string)["content"]
			tmpl := hdr["template"].(string)
			if title != tc.wantTitle {
				t.Fatalf("header title = %q, want %q", title, tc.wantTitle)
			}
			if tmpl != tc.wantTemplate {
				t.Fatalf("header template = %q, want %q", tmpl, tc.wantTemplate)
			}
		})
	}
}

func TestFeishuCardTaskMetaFooterAndFormatting(t *testing.T) {
	t.Parallel()

	// Duration formatting.
	durCases := []struct {
		in   time.Duration
		want string
	}{
		{-5 * time.Second, ""},
		{0, ""},
		{999 * time.Millisecond, ""},
		{1 * time.Second, "1s"},
		{45 * time.Second, "45s"},
		{60 * time.Second, "1m"},
		{12*time.Minute + 35*time.Second, "12m"},
		{59*time.Minute + 59*time.Second, "59m"},
		{time.Hour, "1h"},
		{time.Hour + 20*time.Minute, "1h20m"},
		{24 * time.Hour, "1d"},
		{51 * time.Hour, "2d3h"},
	}
	for _, tc := range durCases {
		if got := formatFeishuDuration(tc.in); got != tc.want {
			t.Errorf("formatFeishuDuration(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Token formatting.
	tokCases := []struct {
		in   int
		want string
	}{
		{-10, ""},
		{0, ""},
		{850, "850"},
		{1000, "1k"},
		{1500, "1.5k"},
		{18240, "18.2k"},
		{99940, "99.9k"},
		{99950, "100k"},
		{125400, "125k"},
		{999600, "1M"},
		{1240000, "1.2M"},
		{12400000, "12M"},
	}
	for _, tc := range tokCases {
		if got := formatFeishuTokens(tc.in); got != tc.want {
			t.Errorf("formatFeishuTokens(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Footer combinations: full, partial, and all-missing fallback.
	footerCases := []struct {
		name        string
		meta        *feishuCardTaskMeta
		wantContent string
	}{
		{
			name:        "all_three",
			meta:        &feishuCardTaskMeta{Duration: 12 * time.Minute, Turns: 4, Tokens: 18240},
			wantContent: "<font color='grey'>耗时 12m · 4 轮 · 18.2k tokens</font>",
		},
		{
			name:        "duration_and_turns_no_tokens",
			meta:        &feishuCardTaskMeta{Duration: 12 * time.Minute, Turns: 4},
			wantContent: "<font color='grey'>耗时 12m · 4 轮</font>",
		},
		{
			name:        "duration_and_tokens_no_turns",
			meta:        &feishuCardTaskMeta{Duration: 3 * time.Minute, Tokens: 18240},
			wantContent: "<font color='grey'>耗时 3m · 18.2k tokens</font>",
		},
		{
			name:        "turns_and_tokens_no_duration",
			meta:        &feishuCardTaskMeta{Turns: 4, Tokens: 18240},
			wantContent: "<font color='grey'>4 轮 · 18.2k tokens</font>",
		},
		{
			name:        "duration_only",
			meta:        &feishuCardTaskMeta{Duration: 45 * time.Second},
			wantContent: "<font color='grey'>耗时 45s</font>",
		},
		{
			name:        "turns_only",
			meta:        &feishuCardTaskMeta{Turns: 2},
			wantContent: "<font color='grey'>2 轮</font>",
		},
		{
			name:        "tokens_only",
			meta:        &feishuCardTaskMeta{Tokens: 850},
			wantContent: "<font color='grey'>850 tokens</font>",
		},
		{
			name:        "all_missing_falls_back_to_default_footer",
			meta:        &feishuCardTaskMeta{Topic: "Only Topic"},
			wantContent: larkFooterMarkdown,
		},
	}

	for _, tc := range footerCases {
		t.Run(tc.name, func(t *testing.T) {
			card := buildFeishuEntryCardWithOptions(&Entry{ID: "e_f", Text: "Summary"}, "", "", "", tc.meta)
			body := card["body"].(map[string]any)
			els := body["elements"].([]any)
			if len(els) < 3 {
				t.Fatalf("unexpected element count %d", len(els))
			}
			hr := els[len(els)-2].(map[string]any)
			foot := els[len(els)-1].(map[string]any)
			if hr["tag"] != "hr" {
				t.Fatalf("second-to-last element tag = %v, want hr", hr["tag"])
			}
			if foot["tag"] != "markdown" || foot["text_size"] != "notation" {
				t.Fatalf("footer element metadata mismatch: %+v", foot)
			}
			if foot["content"] != tc.wantContent {
				t.Fatalf("footer content = %q, want %q", foot["content"], tc.wantContent)
			}
		})
	}
}

func TestSessionTokenUsageFormats(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	// 1) Claude: sums across turns, deduplicates streaming records by message.id,
	//    skips sidechain subagent lines.
	cl := filepath.Join(dir, "claude.jsonl")
	clData := strings.Join([]string{
		`{"type":"user","message":{"content":"start"}}`,
		`{"type":"assistant","message":{"id":"msg_1","usage":{"input_tokens":100,"cache_read_input_tokens":1000,"cache_creation_input_tokens":0,"output_tokens":50}}}`,
		`{"type":"assistant","message":{"id":"msg_1","usage":{"input_tokens":100,"cache_read_input_tokens":1000,"cache_creation_input_tokens":0,"output_tokens":200}}}`,
		`{"type":"assistant","isSidechain":true,"message":{"id":"msg_side","usage":{"input_tokens":50000,"output_tokens":500}}}`,
		`{"type":"assistant","message":{"id":"msg_2","usage":{"input_tokens":500,"cache_read_input_tokens":4000,"cache_creation_input_tokens":100,"output_tokens":300}}}`,
		`{"type":"assistant","message":{"usage":{"input_tokens":200,"output_tokens":50}}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(cl, []byte(clData), 0o600); err != nil {
		t.Fatal(err)
	}
	// msg_1 max = 1300, msg_2 = 4900, anon = 250 -> total = 6450
	if got := sessionTokenUsage(cl, "claude"); got != 6450 {
		t.Fatalf("claude sessionTokenUsage = %d, want 6450", got)
	}

	// Growing file invalidates stat cache and updates count.
	f, err := os.OpenFile(cl, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"type":"assistant","message":{"id":"msg_3","usage":{"input_tokens":1000,"output_tokens":250}}}` + "\n")
	f.Close()
	if got := sessionTokenUsage(cl, "claude"); got != 7700 {
		t.Fatalf("claude updated sessionTokenUsage = %d, want 7700", got)
	}

	// 2) Codex: prefers cumulative total_token_usage.total_tokens.
	cxCum := filepath.Join(dir, "codex-cum.jsonl")
	cxCumData := strings.Join([]string{
		`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":15000},"last_token_usage":{"total_tokens":15000}}}}`,
		`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":42500},"last_token_usage":{"total_tokens":18000}}}}`,
	}, "\n") + "\n"
	_ = os.WriteFile(cxCum, []byte(cxCumData), 0o600)
	if got := sessionTokenUsage(cxCum, "codex"); got != 42500 {
		t.Fatalf("codex cumulative sessionTokenUsage = %d, want 42500", got)
	}

	// 3) Codex fallback when total_token_usage is absent.
	cxLast := filepath.Join(dir, "codex-last.jsonl")
	_ = os.WriteFile(cxLast, []byte(`{"type":"event_msg","payload":{"type":"token_count","info":{"last_token_usage":{"total_tokens":21619},"model_context_window":475000}}}`+"\n"), 0o600)
	if got := sessionTokenUsage(cxLast, "codex"); got != 21619 {
		t.Fatalf("codex fallback sessionTokenUsage = %d, want 21619", got)
	}

	// 4) ACP / bridge transcript uses latest reported snapshot without double-counting.
	cur := filepath.Join(dir, "cursor.jsonl")
	_ = os.WriteFile(cur, []byte(`{"type":"usage","used":12000,"size":200000}
{"type":"usage","used":18200,"size":200000}
`), 0o600)
	if got := sessionTokenUsage(cur, "cursor"); got != 18200 {
		t.Fatalf("cursor sessionTokenUsage = %d, want 18200", got)
	}

	// 5) Plain transcript without usage & missing file stay 0.
	plain := filepath.Join(dir, "plain.jsonl")
	_ = os.WriteFile(plain, []byte(`{"type":"user","text":"hello"}`+"\n"), 0o600)
	if got := sessionTokenUsage(plain, "claude"); got != 0 {
		t.Fatalf("plain transcript = %d, want 0", got)
	}
	if got := sessionTokenUsage(filepath.Join(dir, "missing.jsonl"), "claude"); got != 0 {
		t.Fatalf("missing transcript = %d, want 0", got)
	}
}

func TestFeishuCardTaskMetaEndToEndLifecycle(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	// Create a Claude worker transcript under ~/.claude/projects/demo/sess_w1.jsonl.
	claudeDir := filepath.Join(home, ".claude", "projects", "demo")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	workerTr := filepath.Join(claudeDir, "sess_w1.jsonl")
	trContent := strings.Join([]string{
		`{"type":"assistant","message":{"id":"m1","usage":{"input_tokens":2000,"cache_read_input_tokens":6000,"output_tokens":200}}}`,
		`{"type":"assistant","message":{"id":"m2","usage":{"input_tokens":1500,"cache_read_input_tokens":8000,"output_tokens":500}}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(workerTr, []byte(trContent), 0o600); err != nil {
		t.Fatal(err)
	}

	// Mock Feishu OpenAPI server to capture outbound cards and PATCH updates.
	var (
		mu        sync.Mutex
		sentCards []string
		patched   []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/auth/v3/tenant_access_token"):
			_, _ = io.WriteString(w, `{"code":0,"msg":"ok","tenant_access_token":"t-test","expire":7200}`)
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/im/v1/messages"):
			raw, _ := io.ReadAll(r.Body)
			var req struct {
				Content string `json:"content"`
			}
			_ = json.Unmarshal(raw, &req)
			mu.Lock()
			sentCards = append(sentCards, req.Content)
			id := "om_card_" + string(rune('0'+len(sentCards)))
			mu.Unlock()
			_, _ = io.WriteString(w, `{"code":0,"msg":"ok","data":{"message_id":"`+id+`"}}`)
		case r.Method == http.MethodPatch && strings.Contains(r.URL.Path, "/im/v1/messages/"):
			raw, _ := io.ReadAll(r.Body)
			var req struct {
				Content string `json:"content"`
			}
			_ = json.Unmarshal(raw, &req)
			mu.Lock()
			patched = append(patched, req.Content)
			mu.Unlock()
			_, _ = io.WriteString(w, `{"code":0,"msg":"ok"}`)
		default:
			_, _ = io.WriteString(w, `{"code":0,"msg":"ok"}`)
		}
	}))
	defer srv.Close()

	s := &Server{home: home, token: "tok-e2e"}
	sp, err := newSuper(s, home)
	if err != nil {
		t.Fatalf("newSuper: %v", err)
	}
	t.Cleanup(func() { sp.db.Close() })
	s.sup = sp

	now := time.Date(2026, 5, 1, 12, 12, 0, 0, time.UTC)
	sp.mu.Lock()
	sp.st.Entries = []*Entry{
		{ID: "e1", Role: "user", Thread: mainThread, Text: "Fix OAuth refresh", At: now.Add(-12 * time.Minute), Topic: "OAuth Token Refresh"},
		{ID: "e2", Role: "collie", Thread: mainThread, Text: "Spawned worker to investigate", At: now.Add(-9 * time.Minute), Topic: "OAuth Token Refresh", Re: &Quote{Entry: "e1", Who: "你", Text: "Fix OAuth refresh"}},
		{ID: "e3", Role: "user", Thread: mainThread, Text: "Any findings?", At: now.Add(-4 * time.Minute), Re: &Quote{Entry: "e2", Who: "Collie", Text: "Spawned worker"}},
		{ID: "e4", Role: "collie", Thread: mainThread, Text: "Root cause found. Apply fix?", At: now, Options: []string{"Apply now", "Wait"}, Re: &Quote{Entry: "e3", Worker: "auth-worker", Who: "你", Text: "Any findings?"}},
	}
	sp.st.Workers = map[string]*Worker{
		"auth-worker": {
			Name:        "auth-worker",
			Kind:        "claude",
			Topic:       "OAuth Token Refresh",
			OriginEntry: "e1",
			Session:     "sess_w1",
			CreatedAt:   now.Add(-11 * time.Minute),
		},
	}
	sp.routerUsage = ctxUsage{Used: 150000, Window: 200000}
	sp.mu.Unlock()

	cfgJSON, _ := json.Marshal(FeishuConfig{
		Region:           "cn",
		AppID:            "cli_e2e_app",
		AllowOpenIDs:     []string{"ou_owner_e2e"},
		GroupMentionOnly: true,
		InstantChatSync:  true,
		CardTaskMeta:     true,
	})
	enabled := false
	if _, err := sp.integrations.Save(feishuKind, SaveRequest{
		Enabled: &enabled,
		Config:  cfgJSON,
		Secrets: map[string]string{"app_id": "cli_e2e_app", "app_secret": "sec_e2e_secret"},
	}); err != nil {
		t.Fatalf("save feishu config: %v", err)
	}
	fa := sp.feishu
	fa.baseURLOverride = srv.URL
	fa.httpClient = srv.Client()
	fa.mu.Lock()
	fa.activeCfg = parseFeishuConfig(cfgJSON)
	fa.mu.Unlock()

	// 1) SendReply emits custom topic header ("OAuth Token Refresh · 需要你")
	//    and task metadata footer ("耗时 12m · 2 轮 · 18.2k tokens").
	receipt, err := fa.SendReply(context.Background(), sp.st.Entries[3], "http://127.0.0.1:7788/#/collie")
	if err != nil {
		t.Fatalf("SendReply: %v", err)
	}
	if err := saveIntegrationMessage(sp.integrations.db, IntegrationMessage{
		EntryID:    "e4",
		Kind:       feishuKind,
		ChatID:     receipt.ChatID,
		ExternalID: receipt.ExternalID,
		CreatedAt:  time.Now().Unix(),
	}); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	firstCard := sentCards[0]
	mu.Unlock()
	checkCardHeaderAndFooter(t, firstCard, "OAuth Token Refresh · 需要你", "orange", "<font color='grey'>耗时 12m · 2 轮 · 18.2k tokens</font>")

	// 2) SyncResolved patches the card in place preserving custom topic + footer.
	if err := fa.SyncResolved(context.Background(), receipt, "已在网页端处理"); err != nil {
		t.Fatalf("SyncResolved: %v", err)
	}
	mu.Lock()
	patchedCard := patched[0]
	mu.Unlock()
	checkCardHeaderAndFooter(t, patchedCard, "OAuth Token Refresh · 已处理", "grey", "<font color='grey'>耗时 12m · 2 轮 · 18.2k tokens</font>")

	// 3) handleCardAction (ack on another entry) returns resolved card with custom topic + footer.
	sp.mu.Lock()
	sp.st.Entries = append(sp.st.Entries, &Entry{
		ID:     "e5",
		Role:   "collie",
		Thread: mainThread,
		Text:   "Please confirm checklist",
		At:     now.Add(2 * time.Minute),
		Check:  true,
		Re:     &Quote{Entry: "e4", Who: "Collie", Text: "Root cause found"},
	})
	sp.mu.Unlock()
	cbResp, err := fa.handleCardAction(context.Background(), &larkcallback.CardActionTriggerEvent{
		Event: &larkcallback.CardActionTriggerRequest{
			Operator: &larkcallback.Operator{OpenID: "ou_owner_e2e"},
			Action: &larkcallback.CallBackAction{
				Value: map[string]any{"action": "ack", "entry_id": "e5"},
			},
		},
	}, nil)
	if err != nil {
		t.Fatalf("handleCardAction: %v", err)
	}
	cbRaw, err := marshalCardJSON(cbResp.Card.Data.(map[string]any))
	if err != nil {
		t.Fatal(err)
	}
	checkCardHeaderAndFooter(t, cbRaw, "OAuth Token Refresh · 已处理", "grey", "<font color='grey'>耗时 14m · 3 轮 · 18.2k tokens</font>")

	// 4) Pure Router conversation without workers: shows topic, duration & turns,
	//    and strictly omits tokens (must NOT leak sp.routerUsage = 150k).
	sp.mu.Lock()
	sp.st.Entries = append(sp.st.Entries,
		&Entry{ID: "p1", Role: "user", Thread: mainThread, Text: "Summarize notes", At: now.Add(-3 * time.Minute), Topic: "Weekly Notes"},
		&Entry{ID: "p2", Role: "collie", Thread: mainThread, Text: "Here is the summary", At: now, Topic: "Weekly Notes", Re: &Quote{Entry: "p1"}},
	)
	sp.mu.Unlock()
	pureMeta := fa.resolveCardTaskMeta(sp.st.Entries[len(sp.st.Entries)-1], parseFeishuConfig(cfgJSON))
	if pureMeta.Topic != "Weekly Notes" || pureMeta.Duration != 3*time.Minute || pureMeta.Turns != 1 || pureMeta.Tokens != 0 {
		t.Fatalf("pure router meta = %+v, want topic=Weekly Notes dur=3m turns=1 tokens=0", pureMeta)
	}
	if got := formatFeishuTaskMetaFooter(pureMeta); got != "耗时 3m · 1 轮" {
		t.Fatalf("pure router footer = %q, want %q", got, "耗时 3m · 1 轮")
	}

	// 5) Remote-machine worker: contributes duration/topic, omits tokens cleanly.
	sp.mu.Lock()
	sp.st.Workers["remote-w"] = &Worker{
		Name:        "remote-w",
		Kind:        "claude",
		Machine:     "node-remote-1",
		Topic:       "Remote Build",
		Session:     "sess_w1", // even with matching session name, Machine != "" must skip local disk lookup
		CreatedAt:   now.Add(-5 * time.Minute),
		OriginEntry: "r1",
	}
	sp.st.Entries = append(sp.st.Entries,
		&Entry{ID: "r1", Role: "user", Thread: mainThread, Text: "Build on remote", At: now.Add(-6 * time.Minute)},
		&Entry{ID: "r2", Role: "collie", Thread: mainThread, Text: "Remote build passed", At: now, Re: &Quote{Entry: "r1", Worker: "remote-w"}},
	)
	sp.mu.Unlock()
	remMeta := fa.resolveCardTaskMeta(sp.st.Entries[len(sp.st.Entries)-1], parseFeishuConfig(cfgJSON))
	if remMeta.Topic != "Remote Build" || remMeta.Duration != 6*time.Minute || remMeta.Turns != 1 || remMeta.Tokens != 0 {
		t.Fatalf("remote worker meta = %+v, want topic=Remote Build dur=6m turns=1 tokens=0", remMeta)
	}

	// 6) Standalone reply using routerAskedAt: shows elapsed turn duration, omits turns/tokens, falls back to default header.
	sp.mu.Lock()
	sp.routerAskedAt = now.Add(-42 * time.Second)
	sp.mu.Unlock()
	standalone := &Entry{ID: "s1", Role: "collie", Thread: mainThread, Text: "Quick answer", At: now}
	stMeta := fa.resolveCardTaskMeta(standalone, parseFeishuConfig(cfgJSON))
	if stMeta.Topic != "" || stMeta.Duration != 42*time.Second || stMeta.Turns != 0 || stMeta.Tokens != 0 {
		t.Fatalf("standalone meta = %+v, want topic='' dur=42s turns=0 tokens=0", stMeta)
	}
	stCard, _ := marshalCardJSON(buildFeishuEntryCardWithOptions(standalone, "", "", "", stMeta))
	checkCardHeaderAndFooter(t, stCard, "Collie", "default", "<font color='grey'>耗时 42s</font>")

	// 7) Single-entry SendNotices applies task meta; multi-notice batch keeps standard batch header/footer.
	if err := fa.SendNotices(context.Background(), []notice{{text: "Here is the summary", entryID: "p2"}}, "http://127.0.0.1:7788/#/collie"); err != nil {
		t.Fatalf("SendNotices single: %v", err)
	}
	if err := fa.SendNotices(context.Background(), []notice{
		{text: "Here is the summary", entryID: "p2"},
		{text: "Another update", entryID: "s1"},
	}, "http://127.0.0.1:7788/#/collie"); err != nil {
		t.Fatalf("SendNotices multi: %v", err)
	}
	mu.Lock()
	singleNoticeCard := sentCards[len(sentCards)-2]
	multiNoticeCard := sentCards[len(sentCards)-1]
	mu.Unlock()
	checkCardHeaderAndFooter(t, singleNoticeCard, "Weekly Notes", "default", "<font color='grey'>耗时 3m · 1 轮</font>")
	checkCardHeaderAndFooter(t, multiNoticeCard, "Collie", "default", larkFooterMarkdown)
}

func checkCardHeaderAndFooter(t *testing.T, raw, wantTitle, wantTemplate, wantFooter string) {
	t.Helper()
	var doc struct {
		Header struct {
			Title struct {
				Content string `json:"content"`
			} `json:"title"`
			Template string `json:"template"`
		} `json:"header"`
		Body struct {
			Elements []map[string]any `json:"elements"`
		} `json:"body"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatalf("unmarshal card: %v\n%s", err, raw)
	}
	if doc.Header.Title.Content != wantTitle {
		t.Fatalf("header title = %q, want %q\ncard: %s", doc.Header.Title.Content, wantTitle, raw)
	}
	if doc.Header.Template != wantTemplate {
		t.Fatalf("header template = %q, want %q", doc.Header.Template, wantTemplate)
	}
	if len(doc.Body.Elements) == 0 {
		t.Fatalf("empty body elements")
	}
	last := doc.Body.Elements[len(doc.Body.Elements)-1]
	if last["content"] != wantFooter {
		t.Fatalf("footer = %q, want %q", last["content"], wantFooter)
	}
}

func TestFeishuQuoteStripsTaskMetaFooter(t *testing.T) {
	t.Parallel()
	card := buildFeishuEntryCardWithOptions(
		&Entry{ID: "e_q", Text: "Deploy completed smoothly."},
		"",
		"",
		"",
		&feishuCardTaskMeta{Topic: "Release v1", Duration: 12 * time.Minute, Turns: 4, Tokens: 18240},
	)
	raw, err := marshalCardJSON(card)
	if err != nil {
		t.Fatal(err)
	}
	text, _ := parseFeishuInteractiveContent(raw)
	if !strings.Contains(text, "Deploy completed smoothly.") {
		t.Fatalf("expected body text preserved, got: %q", text)
	}
	if strings.Contains(text, "18.2k tokens") || strings.Contains(text, "耗时 12m") {
		t.Fatalf("task metadata footer leaked into quoted card text: %q", text)
	}

	// Downgraded Feishu card quote form (no <font> wrapper).
	downgraded := `{"title":"Release v1","elements":[[{"tag":"text","text":"Deploy completed smoothly."}],[{"tag":"text","text":"耗时 12m · 4 轮 · 18.2k tokens"}]]}`
	dText, _ := parseFeishuInteractiveContent(downgraded)
	if strings.Contains(dText, "耗时 12m") {
		t.Fatalf("downgraded task metadata footer leaked into quoted text: %q", dText)
	}

	// Ordinary body text like "4 轮" must NOT be falsely stripped as a footer.
	if isFeishuTaskMetaFooterLine("4 轮") {
		t.Fatal("plain '4 轮' must not be misclassified as a footer line")
	}
	if !isFeishuTaskMetaFooterLine("<font color='grey'>4 轮</font>") {
		t.Fatal("grey-wrapped '4 轮' footer must be recognized")
	}
}

func TestFeishuCardTaskMetaWebUIContract(t *testing.T) {
	t.Parallel()
	appRaw, err := os.ReadFile(filepath.Join("..", "..", "web", "app.js"))
	if err != nil {
		t.Fatal(err)
	}
	appSrc := string(appRaw)
	for _, needle := range []string{
		`card_task_meta: cfg.card_task_meta === true`,
		`id="fs-card-meta-sw"`,
		`card_task_meta: !!d.card_task_meta`,
		`$("#fs-card-meta-sw")?.addEventListener`,
		`card_task_meta: false`,
		`tx("fs.cardTaskMetaTitle"`,
		`tx("fs.cardTaskMetaDesc"`,
	} {
		if !strings.Contains(appSrc, needle) {
			t.Errorf("web/app.js missing expected contract snippet: %s", needle)
		}
	}

	i18nRaw, err := os.ReadFile(filepath.Join("..", "..", "web", "i18n.js"))
	if err != nil {
		t.Fatal(err)
	}
	i18nSrc := string(i18nRaw)
	for _, key := range []string{`"fs.cardTaskMetaTitle":`, `"fs.cardTaskMetaDesc":`} {
		if strings.Count(i18nSrc, key) != 2 {
			t.Errorf("web/i18n.js expected 2 entries (zh+en) for %s, found %d", key, strings.Count(i18nSrc, key))
		}
	}
}
