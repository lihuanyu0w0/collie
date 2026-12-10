package collie

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestValidateWorkerBriefExternalChannelTags(t *testing.T) {
	t.Parallel()

	rejected := []struct {
		name string
		text string
	}{
		{"feishu full tag", feishuGroupFeedbackTag + "\n发送者：Alice\n反馈内容：按钮错位"},
		{"feishu short tag", "[群只读反馈] 按钮错位"},
		{"feishu fullwidth brackets", "【群只读反馈 · 测试群】按钮错位"},
		{"feishu reply directive", "[受控回群指引：私下用 collie reply 汇报结论]"},
		{"pal mail tag", "[狗友来信 · 来自 Alice(alice) · 话题 peer:alice:sync · 类型：协查 · 模式：只读协查]\n请查一下"},
		{"good pal mail tag", "[好狗友来信 · Bob] 核对配置"},
		{"friend collie legacy tag", "[好友边牧来信 · 来自 好友小助手(pal1)]\n同步一份清单"},
		{"friend collie fullwidth", "【好友边牧来信 · 小助手】同步清单"},
		{"gitforge advise tag", "[模式：只读调研建议 · 线程 github:org/repo#12]\n检查下 PR"},
		{"gitforge fallback advise tag", "[模式：无在线订阅 Agent，降级为只读调研建议 · 线程 github:org/repo#12]"},
		{"en pal mail", "[Pal mail · Alice] check build"},
		{"en pal mail lowercase colon", "[pal mail: Bob] check build"},
		{"en peer mail", "[Peer mail · bob] sync status"},
		{"en group feedback", "[Group feedback · #ops] button broken"},
		{"en group read-only feedback", "[Group read-only feedback · #ops] check layout"},
		{"en read-only group feedback", "[Read-only group feedback] check layout"},
		{"en feishu group feedback", "[Feishu group feedback · #ops] layout bug"},
		{"en mode read-only advise", "[Mode: read-only advise · github:org/repo#8] review diff"},
	}
	for _, tc := range rejected {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			err := validateWorkerBrief(tc.text)
			if err == nil {
				t.Fatalf("validateWorkerBrief(%q) = nil, want error", tc.text)
			}
			msg := err.Error()
			if !strings.Contains(msg, "external channel routing tag") || !strings.Contains(msg, "self-contained worker brief") {
				t.Fatalf("error not actionable enough: %q", msg)
			}
		})
	}

	allowed := []struct {
		name string
		text string
	}{
		{"normal task", "Fix pagination tests in internal/collie and report results."},
		{"inline backticked tags", "Intercept copied tags like `[群只读反馈…]`, `[狗友来信…]`, `[好友边牧来信…]`, and `[Pal mail · Alice]` in spawn/send."},
		{"double backticked tag", "Ensure `` `[群只读反馈 · 仅调研]` `` is ignored when quoted in code."},
		{"fenced code block", "Test example:\n```text\n[狗友来信 · Alice]\n[Group read-only feedback · #ops]\n```\nHandle cleanly."},
		{"markdown link", "Review [Group feedback](https://example.com/feedback) and [Pal mail](https://example.com/pal)."},
		{"ordinary brackets", "Continue [topic: 登录排查] and fix [BUG-123] in [collie]."},
		{"prose without brackets", "Investigate group feedback about button alignment and check pal mail sync."},
	}
	for _, tc := range allowed {
		t.Run("allow_"+tc.name, func(t *testing.T) {
			if err := validateWorkerBrief(tc.text); err != nil {
				t.Fatalf("validateWorkerBrief(%q) unexpected error: %v", tc.text, err)
			}
		})
	}
}

func TestSpawnAndSendExternalTagGuardCLIAndAPI(t *testing.T) {
	t.Parallel()

	// 1. CLI parseSpawn & parseSend reject copied routing tags, allow backticked meta-mentions.
	if _, err := parseSpawn([]string{"--name", "wk-a", "[群只读反馈 · 仅调研] 查下按钮错位"}, nil, true); err == nil {
		t.Fatalf("parseSpawn should reject copied Feishu routing tag")
	}
	if _, err := parseSpawn([]string{"--name", "wk-a", "[Pal mail · Alice] check CI"}, nil, true); err == nil {
		t.Fatalf("parseSpawn should reject copied English Pal mail tag")
	}
	if _, err := parseSpawn([]string{"--name", "wk-a", "Add validation for `[群只读反馈…]` and `[Pal mail · ...]`"}, nil, true); err != nil {
		t.Fatalf("parseSpawn should allow backticked tag references: %v", err)
	}

	if _, err := parseSend([]string{"wk-a", "[狗友来信 · 来自 Alice(alice)] 帮忙核对"}, nil, true); err == nil {
		t.Fatalf("parseSend should reject copied Pal mail tag")
	}
	if _, err := parseSend([]string{"wk-a", "[Group read-only feedback · #ops] fix typo"}, nil, true); err == nil {
		t.Fatalf("parseSend should reject copied English group feedback tag")
	}
	sendBody, err := parseSend([]string{"--thread", "chat:main", "wk-a", "-"}, strings.NewReader("Please re-run unit tests for `[狗友来信…]` guard."), false)
	if err != nil {
		t.Fatalf("parseSend valid stdin failed: %v", err)
	}
	if sendBody["to"] != "wk-a" || sendBody["thread"] != "chat:main" || !strings.Contains(sendBody["text"].(string), "re-run unit tests") {
		t.Fatalf("unexpected parseSend body: %+v", sendBody)
	}

	// 2. HTTP API /api/super/spawn & /api/super/send enforce the same guard.
	sp, _, call := newPendingTestEnv(t)
	sp.mu.Lock()
	sp.st.Workers["wk-live"] = &Worker{
		Name: "wk-live", Kind: "claude", Cwd: "/tmp", Thread: mainThread,
		Status: "idle", CreatedAt: time.Now(),
	}
	sp.mu.Unlock()

	postJSON := func(path string, payload map[string]any) (int, map[string]any) {
		rr := call(http.MethodPost, path, payload)
		var out map[string]any
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return rr.Code, out
	}

	if code, out := postJSON("/api/super/spawn", map[string]any{
		"name": "wk-bad",
		"task": "[好友边牧来信 · 来自 Alice] 查下这个报错",
	}); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "external channel routing tag") {
		t.Fatalf("POST /api/super/spawn with routing tag = (%d, %+v), want 400 with routing tag error", code, out)
	}
	sp.mu.Lock()
	_, spawned := sp.st.Workers["wk-bad"]
	sp.mu.Unlock()
	if spawned {
		t.Fatalf("rejected spawn must not register worker wk-bad")
	}

	if code, out := postJSON("/api/super/send", map[string]any{
		"to":   "wk-live",
		"text": "[Group feedback · #ops] check this",
	}); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "external channel routing tag") {
		t.Fatalf("POST /api/super/send with routing tag = (%d, %+v), want 400", code, out)
	}
	if code, _ := postJSON("/api/super/send", map[string]any{
		"to":   "wk-live",
		"text": "   ",
	}); code != http.StatusBadRequest {
		t.Fatalf("POST /api/super/send empty text = %d, want 400", code)
	}
	if code, out := postJSON("/api/super/send", map[string]any{
		"to":   "wk-live",
		"text": "Run go test ./internal/collie and report summary.",
	}); code != http.StatusAccepted || out["trigger"] == "" {
		t.Fatalf("POST /api/super/send clean message = (%d, %+v), want 202 with trigger", code, out)
	}
}

func TestReplyCheckOptMutualExclusionCLIAndAPI(t *testing.T) {
	t.Parallel()

	// 1. CLI parseReply rejects --check + --opt together.
	if _, err := parseReply([]string{"--check", "--opt", "已办好，继续", "请确认"}, nil, true); err == nil {
		t.Fatalf("parseReply with both --check and --opt must fail")
	} else if !strings.Contains(err.Error(), "--check") || !strings.Contains(err.Error(), "--opt") {
		t.Fatalf("parseReply mutual-exclusion error unclear: %v", err)
	}
	// --check alone and --opt alone remain valid.
	if b, err := parseReply([]string{"--check", "发给对方即可"}, nil, true); err != nil || b["check"] != true {
		t.Fatalf("parseReply --check alone failed: body=%+v err=%v", b, err)
	}
	if b, err := parseReply([]string{"--opt", "继续", "是否继续？"}, nil, true); err != nil || len(b["options"].([]string)) != 1 {
		t.Fatalf("parseReply --opt alone failed: body=%+v err=%v", b, err)
	}

	// 2. HTTP API POST /api/super/reply rejects check=true + non-empty options.
	sp, _, call := newPendingTestEnv(t)
	postReply := func(payload map[string]any) (int, map[string]any) {
		rr := call(http.MethodPost, "/api/super/reply", payload)
		var out map[string]any
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return rr.Code, out
	}

	if code, out := postReply(map[string]any{
		"text":    "请审批后继续",
		"check":   true,
		"options": []string{"已办好，继续"},
	}); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "--check") || !strings.Contains(out["error"].(string), "--opt") {
		t.Fatalf("POST /api/super/reply check+options = (%d, %+v), want 400", code, out)
	}
	sp.mu.Lock()
	entriesAfterReject := len(sp.st.Entries)
	sp.mu.Unlock()
	if entriesAfterReject != 0 {
		t.Fatalf("rejected reply must not persist entry, got %d", entriesAfterReject)
	}

	// Empty options slice with check=true is fine.
	if code, out := postReply(map[string]any{
		"text":    "线下处理完即可",
		"check":   true,
		"options": []string{},
	}); code != http.StatusOK || out["ok"] != true {
		t.Fatalf("POST /api/super/reply check with empty options = (%d, %+v), want 200", code, out)
	}

	// 3. Direct Go ReplyWithTopic defensive invariant: never persists both Check and Options.
	e, _ := sp.ReplyWithTopic(mainThread, "direct guard", "", []string{"继续"}, true, nil, SourceMeta{}, false, "")
	if e.Check || len(e.Options) != 1 {
		t.Fatalf("ReplyWithTopic defensive guard failed: check=%v opts=%v", e.Check, e.Options)
	}
}

func TestNormalizeTopicInputCLIAndAPI(t *testing.T) {
	t.Parallel()

	stripCases := []struct {
		in, want string
	}{
		{"2026-12-07 晨报", "晨报"},
		{"2026/12/07-每日巡检", "每日巡检"},
		{"2026.12.07 巡检", "巡检"},
		{"20261207 晨报", "晨报"},
		{"2026-W49 周报", "周报"},
		{"12-07 晨报", "晨报"},
		{"12/07 11:00 对账巡检", "对账巡检"},
		{"12月7日晨报", "晨报"},
		{"2026年12月07日 每日巡检", "每日巡检"},
		{"[2026-12-07 09:00] 每日巡检", "每日巡检"},
		{"(12-07) 早报", "早报"},
		{"【12月7日】晨报", "晨报"},
		{"09:00 晨报", "晨报"},
		{"Dec 7, 2026 - Daily Brief", "Daily Brief"},
		{"May 12th Release Check", "Release Check"},
		{"2026-12-25 14:30 发布巡检", "发布巡检"},
		{"11月28日 周报", "周报"},
		{"2026-W12 复盘", "复盘"},
	}
	for _, tc := range stripCases {
		got, warn, err := normalizeTopicInput(tc.in)
		if err != nil {
			t.Errorf("normalizeTopicInput(%q) unexpected err: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("normalizeTopicInput(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if warn == "" {
			t.Errorf("normalizeTopicInput(%q) expected date/time strip warning, got empty", tc.in)
		}
	}

	untouched := []string{
		"",
		"   \t\n ",
		"每日巡检",
		"v0.4.3 发版",
		"1.2 协议迁移",
		"2026 OKR 梳理",
		"2026120799 排查",
		"May we fix login",
		"PR #12-07",
		strings.Repeat("测", topicInputMaxRunes),
	}
	for _, raw := range untouched {
		got, warn, err := normalizeTopicInput(raw)
		if err != nil {
			t.Errorf("normalizeTopicInput(%q) unexpected err: %v", raw, err)
		}
		if warn != "" {
			t.Errorf("normalizeTopicInput(%q) unexpected warn: %q", raw, warn)
		}
		if strings.TrimSpace(raw) != "" && got != strings.TrimSpace(raw) {
			t.Errorf("normalizeTopicInput(%q) = %q, want untouched", raw, got)
		}
	}

	invalid := []struct {
		name string
		in   string
		sub  string
	}{
		{"date only iso", "2026-12-07", "only a date/time"},
		{"date and time only", "12-07 09:00", "only a date/time"},
		{"chinese date only", "12月7日", "only a date/time"},
		{"bracketed date only", "[2026-12-07]", "only a date/time"},
		{"too long cjk", strings.Repeat("长", topicInputMaxRunes+1), "too long"},
		{"too long ascii", strings.Repeat("a", topicInputMaxRunes+5), "too long"},
	}
	for _, tc := range invalid {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			if _, _, err := normalizeTopicInput(tc.in); err == nil || !strings.Contains(err.Error(), tc.sub) {
				t.Fatalf("normalizeTopicInput(%q) err = %v, want substring %q", tc.in, err, tc.sub)
			}
		})
	}

	// CLI parseReply / parseSpawn normalize date prefix and reject overlong / date-only topics.
	rb, warn, err := parseReplyWithWarn([]string{"--topic", "2026-12-07 晨报", "今日无异常"}, nil, true)
	if err != nil || rb["topic"] != "晨报" || warn == "" {
		t.Fatalf("parseReplyWithWarn date-prefix topic = (%+v, %q, %v), want topic=晨报 + warn", rb, warn, err)
	}
	if _, err := parseReply([]string{"--topic", strings.Repeat("字", topicInputMaxRunes+1), "hi"}, nil, true); err == nil {
		t.Fatalf("parseReply should reject overlong --topic")
	}
	sb, swarn, err := parseSpawnWithWarn([]string{"--topic", "12/07 11:00 对账巡检", "跑只读对账"}, nil, true)
	if err != nil || sb["topic"] != "对账巡检" || swarn == "" {
		t.Fatalf("parseSpawnWithWarn date-prefix topic = (%+v, %q, %v), want topic=对账巡检 + warn", sb, swarn, err)
	}
	if _, err := parseSpawn([]string{"--topic", "2026-12-07", "跑巡检"}, nil, true); err == nil {
		t.Fatalf("parseSpawn should reject date-only --topic")
	}

	// HTTP API /api/super/reply & /api/super/spawn normalize & validate topics.
	_, _, call := newPendingTestEnv(t)
	post := func(path string, payload map[string]any) (int, map[string]any) {
		rr := call(http.MethodPost, path, payload)
		var out map[string]any
		_ = json.Unmarshal(rr.Body.Bytes(), &out)
		return rr.Code, out
	}

	code, out := post("/api/super/reply", map[string]any{
		"text":  "今日巡检全部正常。",
		"topic": "2026-12-07 每日巡检",
	})
	if code != http.StatusOK || out["topic"] != "每日巡检" || !strings.Contains(out["warning"].(string), "stripped date/time prefix") {
		t.Fatalf("POST /api/super/reply normalized topic = (%d, %+v)", code, out)
	}
	if code, out = post("/api/super/reply", map[string]any{
		"text":  "hi",
		"topic": "2026-12-07",
	}); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "only a date/time") {
		t.Fatalf("POST /api/super/reply date-only topic = (%d, %+v), want 400", code, out)
	}
	if code, out = post("/api/super/spawn", map[string]any{
		"task":  "run checks",
		"topic": strings.Repeat("x", topicInputMaxRunes+3),
	}); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "too long") {
		t.Fatalf("POST /api/super/spawn overlong topic = (%d, %+v), want 400", code, out)
	}
}

func TestRouterDocSlimBudgetAndNoRepeatedConfirmWarnings(t *testing.T) {
	t.Parallel()
	sp, _, _ := newPendingTestEnv(t)
	sp.bin = "collie"
	if err := sp.writeRouterFiles(); err != nil {
		t.Fatalf("writeRouterFiles: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(sp.routerDir(), "ROUTER.md"))
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)

	// Rendered ROUTER.md must stay inside the compact <=9 KB budget.
	if len(b) < 6000 || len(b) > 9216 {
		t.Fatalf("ROUTER.md size = %d bytes, want in [6000, 9216] (~8–9 KB)", len(b))
	}
	// Outbound confirmation red line appears once cleanly (enforced in code by approval.go).
	if n := strings.Count(doc, "--confirm=TOKEN"); n != 1 {
		t.Fatalf("ROUTER.md should state --confirm=TOKEN once cleanly (not repeated), got %d occurrences", n)
	}
	// Hot-path CLIs + --help discoverability for low-frequency CLIs.
	for _, want := range []string{
		"`<cmd> --help`",
		"`reply ",
		"`spawn ",
		"`send ",
		"`show ID`",
		"`stop ",
		"timer add",
		"`feishu reply`",
		"`forge comment`",
		"`peer`",
	} {
		if !strings.Contains(doc, want) {
			t.Fatalf("ROUTER.md missing core CLI guidance %q", want)
		}
	}
}

func TestRouterDocDispatchSizingScopeDecouplingAndLightWorkContract(t *testing.T) {
	t.Parallel()
	sp, _, _ := newPendingTestEnv(t)
	sp.bin = "collie"
	if err := sp.writeRouterFiles(); err != nil {
		t.Fatalf("writeRouterFiles: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(sp.routerDir(), "ROUTER.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > 9216 {
		t.Fatalf("ROUTER.md exceeded 9216 byte budget: %d", len(b))
	}
	doc := string(b)

	spawnStart := strings.Index(doc, "- `spawn ")
	spawnEnd := strings.Index(doc, "\n- `send ")
	if spawnStart < 0 || spawnEnd <= spawnStart {
		t.Fatalf("ROUTER.md missing spawn guidance block:\n%s", doc)
	}
	spawnBlock := doc[spawnStart:spawnEnd]

	// 1. Pointer-first delta passing (with same-turn short human decisions/hard constraints
	//    and remote --machine facts inlined);
	// 2. Lead/executor split (3–5 sentences for single-point fixes/light checks, boundaries/decisions/gates
	//    for complex multi-file work, probe-first + main-run for long multi-stage jobs);
	// 3. Scope notes runtime default local-only footer & decouples downstream CI/deploy/release/external actions;
	// 4. Default model guards against unprompted costlier upgrades while allowing light/mechanical/single-step checks lightly.
	for _, want := range []string{
		"Pointer-first: pass path + item/section refs for on-disk reports/logs/plans/notes",
		"inline this turn's short human decisions/hard constraints (and needed facts for remote `--machine`)",
		"Lead/executor split: 3–5 sentences for single-point fixes/light checks (goal + files + verify cmd)",
		"complex multi-file = hard boundaries, settled decisions & acceptance gates (workers own line-level steps)",
		"long multi-stage = probe first, then main run",
		"spawn footer sets local-only default",
		"decouple code changes + local verification from CI/deploy/release/external actions",
		"run downstream steps separately when asked",
		"omit `--kind`/`--model`/`--effort` normally",
		"costlier switches/upgrades user-directed",
		"light/mechanical/single-step checks lightly",
		"lower `--effort` on default model",
	} {
		if !strings.Contains(spawnBlock, want) {
			t.Fatalf("ROUTER.md spawn block missing %q:\n%s", want, spawnBlock)
		}
	}

	// Keep spawn guidance strictly positive (no shouty prohibition stacking that leaks into worker briefs).
	spawnLower := strings.ToLower(spawnBlock)
	for _, neg := range []string{"never", "don't", "do not", "avoid", "forbid", "must not"} {
		if strings.Contains(spawnLower, neg) {
			t.Fatalf("ROUTER.md spawn block should stay strictly positive (found %q):\n%s", neg, spawnBlock)
		}
	}

	// Old one-size-fits-all boilerplate and shouty model-lock phrasing stay retired.
	for _, retired := range []string{
		"self-contained brief (prior context, goal, constraints, expected deliverable",
		"Strictly respect the human's default agent/model/effort",
		"NEVER override or upgrade",
	} {
		if strings.Contains(doc, retired) {
			t.Fatalf("ROUTER.md must not contain retired wording %q", retired)
		}
	}
}

func TestWorkerBriefDefaultScopeFooterPositiveAndPreserved(t *testing.T) {
	t.Parallel()

	// 1. Default scope sentence uses strictly positive framing (no prohibition stacking)
	//    and covers local delivery + explicit opt-in for push/deploy/external/summary files.
	scopeLower := strings.ToLower(workerBriefDefaultScopeNote)
	for _, neg := range []string{"never", "don't", "do not", "avoid", "forbid", "must not", "cannot", "prohibit"} {
		if strings.Contains(scopeLower, neg) {
			t.Fatalf("workerBriefDefaultScopeNote must stay positive (found %q): %s", neg, workerBriefDefaultScopeNote)
		}
	}
	for _, want := range []string{
		"Default scope:",
		"local edits and local verification",
		"git push",
		"production deploys/restarts",
		"external messages",
		"standalone summary files",
		"only when explicitly requested in the task above",
	} {
		if !strings.Contains(workerBriefDefaultScopeNote, want) {
			t.Fatalf("workerBriefDefaultScopeNote missing %q: %s", want, workerBriefDefaultScopeNote)
		}
	}

	// 2. Both standard workers and windows-codex workers carry the default scope footer
	//    while preserving existing heading, report command, and BLOCKED semantics.
	stdBrief := workerBrief("/usr/local/bin/collie", &Worker{
		Name:   "wk-scope-std",
		Kind:   "claude",
		Thread: mainThread,
		Task:   "Fix edge case in router parser and run go test ./internal/collie.",
	})
	for _, want := range []string{
		workerBriefFooterHeading + ` for worker "wk-scope-std" (thread ` + mainThread + `):`,
		workerBriefDefaultScopeNote,
		"`/usr/local/bin/collie report`",
		"BLOCKED:",
	} {
		if !strings.Contains(stdBrief, want) {
			t.Fatalf("standard workerBrief missing %q:\n%s", want, stdBrief)
		}
	}

	winBrief := workerBrief("/opt/collie", &Worker{
		Name:   "wk-scope-win",
		Kind:   windowsCodexKind,
		Thread: mainThread,
		Task:   "Inspect Windows build script.",
	})
	for _, want := range []string{
		workerBriefFooterHeading + ` for worker "wk-scope-win" (thread ` + mainThread + `):`,
		workerBriefDefaultScopeNote,
		"wsl.exe --distribution",
		"BLOCKED:",
	} {
		if !strings.Contains(winBrief, want) {
			t.Fatalf("windows-codex workerBrief missing %q:\n%s", want, winBrief)
		}
	}

	// 3. Oversized (>6000 runes) worker brief spills only the task head and keeps
	//    the full 4-line collaboration footer (including Default scope + report + BLOCKED).
	hugeTask := strings.Repeat("Detailed multi-file context line for spill verification. ", 160)
	hugeBrief := workerBrief("collie", &Worker{Name: "wk-scope-spill", Thread: mainThread, Task: hugeTask})
	if idx := workerBriefFooterIndex(hugeBrief); idx <= 0 {
		t.Fatalf("workerBriefFooterIndex failed to locate 4-line footer in raw brief")
	}
	trig := &Trigger{ID: "t48010", Source: "system", Thread: mainThread, From: routerName, Text: hugeBrief, At: time.Now()}
	delivered := formatDeliverPrompt("wk-scope-spill", false, "", 200, "collie", []*Trigger{trig})
	spillIdx := strings.Index(delivered, "[spilled; run `collie show t48010`]")
	scopeIdx := strings.Index(delivered, workerBriefDefaultScopeNote)
	blockedIdx := strings.Index(delivered, "BLOCKED:")
	if spillIdx < 0 || scopeIdx < 0 || blockedIdx < 0 || !(spillIdx < scopeIdx && scopeIdx < blockedIdx) {
		t.Fatalf("spilled brief must keep spill -> default scope -> BLOCKED order (spill=%d scope=%d blocked=%d)", spillIdx, scopeIdx, blockedIdx)
	}
}

func TestSpawnBriefLengthWarningLocalRemoteAndNonBlocking(t *testing.T) {
	t.Parallel()

	// 1. Pure threshold & rune-counting unit cases (local <=2000 vs remote --machine <=4000).
	if w := spawnBriefLengthWarning(strings.Repeat("a", spawnBriefWarnRunesLocal), false); w != "" {
		t.Fatalf("local brief at exact %d ASCII runes should not warn, got %q", spawnBriefWarnRunesLocal, w)
	}
	if w := spawnBriefLengthWarning("  \n"+strings.Repeat("汉", spawnBriefWarnRunesLocal)+"\n\t ", false); w != "" {
		t.Fatalf("local brief at exact %d CJK runes (with outer whitespace) should not warn, got %q", spawnBriefWarnRunesLocal, w)
	}
	if w := spawnBriefLengthWarning(strings.Repeat("汉", spawnBriefWarnRunesLocal+1), false); w == "" {
		t.Fatalf("local brief at %d CJK runes must return soft warning", spawnBriefWarnRunesLocal+1)
	} else {
		for _, want := range []string{"2001 characters", "≤2000", "file paths"} {
			if !strings.Contains(w, want) {
				t.Fatalf("local brief warning missing %q: %q", want, w)
			}
		}
	}
	mixedLocal := strings.Repeat("中a🚀", 667) // 667 * 3 = 2001 runes
	if utf8.RuneCountInString(mixedLocal) != spawnBriefWarnRunesLocal+1 {
		t.Fatalf("test fixture rune count = %d, want %d", utf8.RuneCountInString(mixedLocal), spawnBriefWarnRunesLocal+1)
	}
	if w := spawnBriefLengthWarning(mixedLocal, false); !strings.Contains(w, "2001 characters") {
		t.Fatalf("mixed CJK+ASCII+emoji local brief warning = %q, want 2001 characters", w)
	}

	// Remote --machine relaxes the threshold to 4,000 runes (compute/storage split).
	if w := spawnBriefLengthWarning(strings.Repeat("汉", 2500), true); w != "" {
		t.Fatalf("remote --machine brief at 2500 CJK runes must not warn, got %q", w)
	}
	if w := spawnBriefLengthWarning(strings.Repeat("x", spawnBriefWarnRunesRemote), true); w != "" {
		t.Fatalf("remote --machine brief at exact %d runes must not warn, got %q", spawnBriefWarnRunesRemote, w)
	}
	if w := spawnBriefLengthWarning(strings.Repeat("远", spawnBriefWarnRunesRemote+1), true); w == "" {
		t.Fatalf("remote --machine brief at %d CJK runes must return soft warning", spawnBriefWarnRunesRemote+1)
	} else {
		for _, want := range []string{"4001 characters", "≤4000", "--machine", "remote workers"} {
			if !strings.Contains(w, want) {
				t.Fatalf("remote brief warning missing %q: %q", want, w)
			}
		}
	}

	// 2. End-to-end POST /api/super/spawn + CLI writeResult formatting:
	//    non-blocking 202 for oversized local & remote briefs, with distinct thresholds.
	localMock := &livenessMockHerdr{}
	remoteMock := &livenessMockHerdr{}
	srv, sp := newLivenessTestEnv(t, localMock)
	spawnKind := "claude"
	if have := localAgents(srv.home, false); have != nil && !slices.Contains(have, spawnKind) {
		if len(have) > 0 {
			spawnKind = have[0]
		} else {
			sp.mu.Lock()
			sp.st.Settings.EngineOverrides = map[string]EngineLaunchOverride{
				"claude": {Command: "/bin/sh"},
			}
			sp.mu.Unlock()
		}
	}
	srv.herdr.mu.Lock()
	srv.herdr.remote["remote-box"] = &Machine{
		ID:     "remote-box",
		Name:   "remote-box",
		Home:   srv.home,
		Local:  false,
		Online: true,
		Agents: []string{"claude", "codex", spawnKind},
		conn:   remoteMock.conn(),
	}
	srv.herdr.lastListOK["remote-box"] = true
	srv.herdr.mu.Unlock()

	spawnAndDecode := func(payload map[string]any) (int, []byte, map[string]any) {
		t.Helper()
		rec := callSuperSpawn(t, srv, payload)
		raw := rec.Body.Bytes()
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal superSpawn response (%d): %v; body=%s", rec.Code, err, string(raw))
		}
		return rec.Code, raw, out
	}

	// 2a) Local brief at exact 2000 CJK runes -> 202 with NO warning.
	code, _, out := spawnAndDecode(map[string]any{
		"name": "wk-local-ok",
		"kind": spawnKind,
		"cwd":  srv.home,
		"task": strings.Repeat("测", spawnBriefWarnRunesLocal),
	})
	if code != http.StatusAccepted || out["worker"] != "wk-local-ok" {
		t.Fatalf("local 2000-rune spawn = (%d, %+v), want 202", code, out)
	}
	if w, exists := out["warning"]; exists && w != "" {
		t.Fatalf("local 2000-rune spawn must not warn, got %v", w)
	}

	// 2b) Local brief at 2001 CJK runes -> still succeeds (202, non-blocking) with warning in JSON & CLI output.
	code, raw, out := spawnAndDecode(map[string]any{
		"name":  "wk-local-long",
		"kind":  spawnKind,
		"cwd":   srv.home,
		"task":  strings.Repeat("测", spawnBriefWarnRunesLocal+1),
		"topic": "2026-12-11 瘦身巡检",
	})
	if code != http.StatusAccepted || out["worker"] != "wk-local-long" {
		t.Fatalf("local 2001-rune spawn must not be blocked: (%d, %+v)", code, out)
	}
	warnStr, _ := out["warning"].(string)
	for _, want := range []string{"stripped date/time prefix", "2001 characters", "≤2000", "file paths"} {
		if !strings.Contains(warnStr, want) {
			t.Fatalf("local long spawn warning missing %q: %q", want, warnStr)
		}
	}
	// Verify CLI writeResult prints the symmetric "warning: ..." header before the clean JSON payload.
	var cliOut bytes.Buffer
	writeResult(&cliOut, raw)
	cliLines := strings.Split(strings.TrimSpace(cliOut.String()), "\n")
	if len(cliLines) != 2 || !strings.HasPrefix(cliLines[0], "warning: ") || !strings.Contains(cliLines[0], "2001 characters") {
		t.Fatalf("CLI writeResult format mismatch:\n%s", cliOut.String())
	}
	if strings.Contains(cliLines[1], `"warning"`) || !strings.Contains(cliLines[1], `"wk-local-long"`) {
		t.Fatalf("CLI JSON line should omit top-level warning after printing it:\n%s", cliOut.String())
	}

	// 2c) Remote --machine brief at 2500 CJK runes -> 202 with NO warning (threshold relaxed to 4000).
	code, _, out = spawnAndDecode(map[string]any{
		"name":    "wk-remote-ok",
		"kind":    spawnKind,
		"machine": "remote-box",
		"cwd":     srv.home,
		"task":    strings.Repeat("远", 2500),
	})
	if code != http.StatusAccepted || out["worker"] != "wk-remote-ok" {
		t.Fatalf("remote 2500-rune spawn = (%d, %+v), want 202", code, out)
	}
	if w, exists := out["warning"]; exists && w != "" {
		t.Fatalf("remote 2500-rune spawn must not warn under 4000-rune remote threshold, got %v", w)
	}

	// 2d) Remote --machine brief at 4001 CJK runes -> still succeeds (202, non-blocking) with remote-tailored warning.
	code, _, out = spawnAndDecode(map[string]any{
		"name":    "wk-remote-long",
		"kind":    spawnKind,
		"machine": "remote-box",
		"cwd":     srv.home,
		"task":    strings.Repeat("远", spawnBriefWarnRunesRemote+1),
	})
	if code != http.StatusAccepted || out["worker"] != "wk-remote-long" {
		t.Fatalf("remote 4001-rune spawn must not be blocked: (%d, %+v)", code, out)
	}
	remWarn, _ := out["warning"].(string)
	for _, want := range []string{"4001 characters", "≤4000", "--machine", "remote workers"} {
		if !strings.Contains(remWarn, want) {
			t.Fatalf("remote 4001-rune spawn warning missing %q: %q", want, remWarn)
		}
	}
}
