package web

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNotebookProgressAndArtifactsContracts(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	appJSPath := filepath.Join(tmpDir, "app.js")
	panelsJSPath := filepath.Join(tmpDir, "app-panels.js")
	workerJSPath := filepath.Join(tmpDir, "app-worker.js")
	viewerJSPath := filepath.Join(tmpDir, "app-viewer.js")
	appCSSPath := filepath.Join(tmpDir, "app.css")
	if err := os.WriteFile(appJSPath, AppJS(), 0o600); err != nil {
		t.Fatalf("write app.js: %v", err)
	}
	if err := os.WriteFile(panelsJSPath, AppPanelsJS(), 0o600); err != nil {
		t.Fatalf("write app-panels.js: %v", err)
	}
	if err := os.WriteFile(workerJSPath, AppWorkerJS(), 0o600); err != nil {
		t.Fatalf("write app-worker.js: %v", err)
	}
	if err := os.WriteFile(viewerJSPath, AppViewerJS(), 0o600); err != nil {
		t.Fatalf("write app-viewer.js: %v", err)
	}
	if err := os.WriteFile(appCSSPath, AppCSS(), 0o600); err != nil {
		t.Fatalf("write app.css: %v", err)
	}

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const appSrc = fs.readFileSync(process.argv[1], "utf8");
const panelsSrc = fs.readFileSync(process.argv[2], "utf8");
const cssSrc = fs.readFileSync(process.argv[3], "utf8");
const workerSrc = fs.readFileSync(process.argv[4], "utf8");
const viewerSrc = fs.readFileSync(process.argv[5], "utf8");
const htmlSrc = fs.readFileSync(path.join(process.cwd(), "index.html"), "utf8");
const i18nSrc = fs.readFileSync(path.join(process.cwd(), "i18n.js"), "utf8");
const demoJSSrc = fs.readFileSync(path.join(process.cwd(), "..", "docs", "demo", "app.js"), "utf8");
const demoViewerSrc = fs.readFileSync(path.join(process.cwd(), "..", "docs", "demo", "app-viewer.js"), "utf8");
const demoCSSSrc = fs.readFileSync(path.join(process.cwd(), "..", "docs", "demo", "app.css"), "utf8");

// ── 1) HTML / CSS / Demo / i18n structural contracts ──────────────────────
assert.ok(htmlSrc.includes('id="topic-crumb"'), "index.html must include #topic-crumb");
assert.ok(!htmlSrc.includes('id="topic-stage-bar"') && !htmlSrc.includes('id="composer-topic-anchor"'), "index.html must not include retired #topic-stage-bar or #composer-topic-anchor");
assert.ok(htmlSrc.includes('data-i18n="notes.todayFiles">近期产物<'), "notebook artifacts title updated to 近期产物");

// P0-3 compact mode must NOT hide .np-task-ring!
assert.ok(
  !/\.notepane:not\(\.is-expanded\)\s+\.th-pop-main\s*>\s*\.np-task-ring/.test(cssSrc),
  "compact notebook CSS must not hide .np-task-ring"
);
assert.ok(cssSrc.includes(".mem-done-steps"), "app.css must include .mem-done-steps rules");
assert.ok(cssSrc.includes(".np-file.is-cur::before"), "app.css must include current-topic left bar highlight for .np-file.is-cur");
assert.ok(demoCSSSrc.includes(".topic-crumb") && !demoCSSSrc.includes(".topic-stage-bar") && !demoCSSSrc.includes(".composer-topic-anchor"), "docs/demo/app.css must be synced");
assert.ok((demoJSSrc.includes("findSmartProgressAnchor") || demoViewerSrc.includes("findSmartProgressAnchor")) && demoJSSrc.includes("enterTopicFilter"), "docs/demo JS bundles must be synced");
for (const key of [
  "mem.foldedDoneSteps",
  "topic.exitFilterAria",
  "topic.closeAction",
]) {
  assert.ok(i18nSrc.includes('"' + key + '"'), "i18n.js missing key " + key);
}

// ── 2) P0-1 source contracts: worker linked topic uses tail + fetchThreadTopic uses &tail=1 ──
assert.ok(
  workerSrc.includes("defaultBottom: true") && !workerSrc.includes('openThreadDrawer(rootId, "", rootId, { preserveReturnStack: true })'),
  "worker drawer linked thread return must pass defaultBottom and latest anchor instead of rootId"
);
assert.ok(
  appSrc.includes('fetchOpts?.tail ? "&tail=1" : ""'),
  "fetchThreadTopic must pass &tail=1 for tail-anchored page opens"
);

// ── 3) P0-2 behavioral tests: findSmartProgressAnchor + isProgressMarkdownPath ──
function extractFn(src, name) {
  const re = new RegExp("\\n( {2,4})function " + name + "\\(");
  const m = re.exec(src);
  assert.ok(m, "function not found: " + name);
  const indent = m[1];
  const start = m.index + 1;
  const endMarker = "\n" + indent + "}";
  const end = src.indexOf(endMarker, start);
  assert.ok(end > start, "unclosed function: " + name);
  return src.slice(start, end + endMarker.length);
}

const p02Ctx = vm.createContext({
  String, RegExp, Number, Math, Array, Object,
});
vm.runInContext(
  extractFn(viewerSrc, "normalizeMdAnchorText") + "\n" +
  extractFn(viewerSrc, "stripMdLineForAnchor") + "\n" +
  extractFn(viewerSrc, "isProgressMarkdownPath") + "\n" +
  extractFn(viewerSrc, "findSmartProgressAnchor"),
  p02Ctx
);

assert.equal(p02Ctx.isProgressMarkdownPath("~/.collie/router/memory/okr.md"), true);
assert.equal(p02Ctx.isProgressMarkdownPath("~/.collie/router/memory/tasks/release-v2.md"), true);
assert.equal(p02Ctx.isProgressMarkdownPath("~/.collie/router/memory/tasks/index.md"), false);
assert.equal(p02Ctx.isProgressMarkdownPath("~/docs/DESIGN.md"), false);

const sampleTaskDoc = [
  "# 示例任务",
  "- [x] 步骤 1",
  "- [x] 步骤 2",
  "- [x] 步骤 3",
  "- [x] 步骤 4",
  "- [x] 步骤 5",
  "- [~] 跑临时库演练",
  "- [ ] 灰度切换",
  "- [ ] 清理收尾",
].join("\n");
const doingAnchor = p02Ctx.findSmartProgressAnchor(sampleTaskDoc);
assert.equal(doingAnchor.line, 7, "must target first [~] line (7)");
assert.equal(doingAnchor.title, "跑临时库演练");

const todoOnlyDoc = "# OKR\n- [x] 已完成 A\n- [ ] 待办 B\n- [ ] 待办 C\n";
const todoAnchor = p02Ctx.findSmartProgressAnchor(todoOnlyDoc);
assert.equal(todoAnchor.line, 3, "must target first [ ] when no [~] exists");
assert.equal(todoAnchor.title, "待办 b");

const doneOnlyDoc = "# OKR Done\n- [x] 已完成 A\n- [x] 已完成 B\n";
assert.equal(p02Ctx.findSmartProgressAnchor(doneOnlyDoc), null, "all-done doc stays at top");
assert.equal(p02Ctx.findSmartProgressAnchor("# 普通文档\n正文段落\n"), null, "plain doc stays at top");

// ── 4) P0-2 Memory page leading [x] folding behavioral test ──
const memCtx = vm.createContext({
  String, RegExp, Array, Object,
  esc: (s) => String(s || "").replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" }[c])),
  tx: (_k, fb, vars) => String(fb || "").replace(/\{(\w+)\}/g, (_, k) => (vars && vars[k] !== undefined ? String(vars[k]) : "")),
  md: (s) => "<md>" + s + "</md>",
  stripLeadingMemHeading: (s) => s,
});
vm.runInContext(
  'const MEM_TASK_FILE_RE = /^tasks\\/(?!index\\.md$)[^/]+\\.md$/i;\n' +
  'const MEM_CHK_DONE_RE = /^[-*+•]\\s+` + "`" + `?\\[[xX]\\]` + "`" + `?\\s+/;\n' +
  'const MEM_CHK_OPEN_RE = /^[-*+•]\\s+` + "`" + `?\\[[ ~/]\\]` + "`" + `?\\s+/;\n' +
  extractFn(panelsSrc, "renderMemoryFileBodyHtml"),
  memCtx
);

const foldedTaskHtml = memCtx.renderMemoryFileBodyHtml("tasks/demo.md", sampleTaskDoc, false, false);
assert.ok(foldedTaskHtml.includes('<details class="mem-done-steps"><summary>已完成 5 项</summary>'), "tasks/*.md must fold 5 leading [x] items into native <details>: " + foldedTaskHtml);
assert.ok(foldedTaskHtml.includes("- [~] 跑临时库演练"), "in-progress item must remain outside fold");
const plainNoteHtml = memCtx.renderMemoryFileBodyHtml("notes/spec.md", sampleTaskDoc, false, false);
assert.ok(!plainNoteHtml.includes("mem-done-steps"), "regular notes/*.md must not be folded");
const searchTaskHtml = memCtx.renderMemoryFileBodyHtml("tasks/demo.md", sampleTaskDoc, false, true);
assert.ok(!searchTaskHtml.includes("mem-done-steps"), "searching mode must not hide matches inside fold");

console.log("ALL_NOTEBOOK_PROGRESS_ARTIFACTS_CONTRACTS_OK");
`

	out, err := runNodeScript(t, ".", script, appJSPath, panelsJSPath, appCSSPath, workerJSPath, viewerJSPath)
	if err != nil {
		t.Fatalf("node contract test failed: %v\n%s", err, out)
	}
}
