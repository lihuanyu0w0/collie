package collie

import (
	"testing"
)

func TestSidebarWorkerEngineMeta(t *testing.T) {
	requireNode(t)

	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert/strict");
const _wb = require("./scripts/web-bundle.cjs");
const appSrc = _wb.readWebAppJS();
const i18nSrc = fs.readFileSync("web/i18n.js", "utf8");

function makeClassList() {
  const s = new Set();
  return {
    add(...cs) { cs.forEach((c) => c && s.add(c)); },
    remove(...cs) { cs.forEach((c) => s.delete(c)); },
    toggle(c, f) { const on = f === undefined ? !s.has(c) : !!f; if (on) s.add(c); else s.delete(c); return on; },
    contains(c) { return s.has(c); },
    toString() { return [...s].join(" "); },
  };
}
function makeEl(id = "") {
  return {
    id, tagName: "DIV", nodeType: 1, hidden: false, open: true, className: "", innerHTML: "", textContent: "",
    title: "", href: "", dataset: {}, children: [], classList: makeClassList(),
    style: { setProperty() {}, getPropertyValue() { return ""; }, removeProperty() {} },
    addEventListener() {}, removeEventListener() {},
    querySelector() { return makeEl(); }, querySelectorAll() { return []; },
    getBoundingClientRect() { return { top: 0, left: 0, right: 200, bottom: 32, width: 200, height: 32 }; },
    getAttribute() { return ""; }, setAttribute() {}, removeAttribute() {},
  };
}
const sandbox = {
  window: { addEventListener() {}, removeEventListener() {}, location: { hash: "#/collie", search: "", pathname: "/" }, innerWidth: 1440, innerHeight: 900, matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }), localStorage: { getItem: () => null, setItem() {}, removeItem() {} } },
  document: { documentElement: makeEl("html"), body: makeEl("body"), getElementById: (id) => makeEl(id), querySelector: () => makeEl(), querySelectorAll: () => [], createElement: () => makeEl(), addEventListener() {}, removeEventListener() {}, visibilityState: "visible" },
  localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  location: { hash: "#/collie", search: "", pathname: "/" },
  history: { replaceState() {}, pushState() {} },
  navigator: { userAgent: "Mozilla/5.0", language: "zh-CN", languages: ["zh-CN"] },
  matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
  requestAnimationFrame: (fn) => setTimeout(fn, 0),
  cancelAnimationFrame: (id) => clearTimeout(id),
  setTimeout, clearTimeout, setInterval: () => 0, clearInterval() {},
  console, Date, Math, JSON, RegExp, Object, Array, String, Number, Boolean, Map, Set, Proxy, Error, URL, URLSearchParams, encodeURIComponent, decodeURIComponent, isFinite, isNaN, parseInt, parseFloat,
  performance: { now: () => Date.now() },
  fetch: async () => ({ ok: true, status: 200, json: async () => ({}), text: async () => "" }),
  EventSource: class { addEventListener() {} close() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  ResizeObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} disconnect() {} },
};
sandbox.globalThis = sandbox;
sandbox.window.document = sandbox.document;
vm.createContext(sandbox);
vm.runInContext(i18nSrc, sandbox);

// Expose helpers cleanly inside the IIFE before running tests
const patched = appSrc.replace(
  /function computeSideEngMode\(/,
  "window.__WEM = { computeSideEngMode, sideEngShort, itemSpec, resolveCompactModelAndEffort };\nfunction computeSideEngMode("
);
assert.notEqual(patched, appSrc, "must locate computeSideEngMode");
vm.runInContext(patched, sandbox);

const { computeSideEngMode, sideEngShort, itemSpec, resolveCompactModelAndEffort } = sandbox.window.__WEM;
const nowIso = new Date().toISOString();

// 1. Single engine + single model matching router -> completely hidden
const single = computeSideEngMode([
  { pane_id: "%1", name: "worker-1", is_agent: true, kind: "claude", model: "claude-sonnet-4-6" },
  { pane_id: "%2", name: "worker-2", is_agent: true, kind: "claude", model: "claude-sonnet-4-6" },
], { kind: "claude", model: "claude-sonnet-4-6" });
assert.deepEqual(single, { show: false, showE: false, showM: false }, "single engine/model must hide meta");

// 2. Alias equivalence (agy vs antigravity) and empty vs default model -> hidden
const aliasSame = computeSideEngMode([
  { pane_id: "%1", name: "worker-1", is_agent: true, kind: "agy", model: "" },
  { pane_id: "%2", name: "worker-2", is_agent: true, kind: "antigravity", model: "default" },
], { kind: "agy", model: "" });
assert.deepEqual(aliasSame, { show: false, showE: false, showM: false }, "agy/antigravity alias & default must stay hidden");

// 3. Single engine, multiple models -> showM only (no redundant engine prefix)
const multiModel = computeSideEngMode([
  { pane_id: "%1", name: "worker-1", is_agent: true, kind: "claude", model: "claude-sonnet-4-6" },
  { pane_id: "%2", name: "worker-2", is_agent: true, kind: "claude", model: "claude-opus-4-6" },
], { kind: "claude", model: "claude-sonnet-4-6" });
assert.deepEqual(multiModel, { show: true, showE: false, showM: true }, "multi-model same engine must show model only");
assert.equal(sideEngShort("claude", "Sonnet 4.6", multiModel), "Sonnet 4.6");
assert.equal(sideEngShort("claude", "Opus 4.6", multiModel), "Opus 4.6");

// 4. Multiple engines & models -> showE + showM with clean short labels
const multiEng = computeSideEngMode([
  { pane_id: "%1", name: "worker-1", is_agent: true, kind: "claude", model: "claude-sonnet-4-6" },
  { pane_id: "%2", name: "worker-2", is_agent: true, kind: "codex", model: "" },
  { pane_id: "%3", name: "worker-3", is_agent: true, kind: "agy", model: "gemini-neon-high" },
], { kind: "claude", model: "claude-sonnet-4-6" });
assert.deepEqual(multiEng, { show: true, showE: true, showM: true }, "mixed fleet must show engine and model");
assert.equal(sideEngShort("claude", resolveCompactModelAndEffort({ kind: "claude", model: "anthropic/claude-sonnet-4-6-20260501", allowCatalogDefault: false }).modelName, multiEng), "Claude · Sonnet 4.6");
assert.equal(sideEngShort("codex", resolveCompactModelAndEffort({ kind: "codex", model: "", allowCatalogDefault: false }).modelName, multiEng), "Codex");
assert.equal(sideEngShort("codex", resolveCompactModelAndEffort({ kind: "codex", model: "gpt-5.3-codex", allowCatalogDefault: false }).modelName, multiEng), "Codex · GPT-5.3");
assert.equal(sideEngShort("agy", resolveCompactModelAndEffort({ kind: "agy", model: "gemini-neon-high", allowCatalogDefault: false }).modelName, multiEng), "Antigravity · Neon");

// 5. Single worker differing from router engine -> showE
const diffRouter = computeSideEngMode([
  { pane_id: "%1", name: "worker-1", is_agent: true, kind: "agy", model: "" },
], { kind: "claude", model: "" });
assert.deepEqual(diffRouter, { show: true, showE: true, showM: false }, "worker differing from router must show engine");
assert.equal(sideEngShort("agy", "", diffRouter), "Antigravity");

// 6. itemSpec integration: slim hidden when single, second-line light-gray when multi, title untouched
const w = { pane_id: "%1", name: "worker-1", is_agent: true, kind: "agy", model: "gemini-neon-high", status: "working", topic: "Fix sidebar overflow", cwd: "/repo", updated: nowIso };
const specHidden = itemSpec(w, new Map(), [], { engMode: single });
assert.equal(specHidden.patch.hasSub, false, "single engine live row stays slim");
assert.ok(!specHidden.html.includes("side-eng"), "single engine live row has no side-eng");

const specShown = itemSpec(w, new Map(), [], { engMode: multiEng });
assert.equal(specShown.patch.hasSub, true, "multi engine live row reveals second line");
assert.ok(specShown.patch.subHtml.includes("Antigravity · Neon"), "sub line must show cleaned short label");
assert.ok(!specShown.patch.label.includes("Antigravity"), "title row must remain clean without engine prefix");

// 7. Truncation order: short progress ratio / status cue BEFORE engine/model BEFORE free progress text
const wTodo = {
  pane_id: "%2", name: "worker-2", is_agent: true, kind: "agy", model: "gemini-neon-high",
  status: "working", topic: "Check light dark contrast", cwd: "/repo", updated: nowIso,
  todo: { step: 2, total: 4, current: "校验移动端 390px" },
};
const todoSpec = itemSpec(wTodo, new Map(), [], { engMode: multiEng });
assert.equal(todoSpec.patch.subText, "2/4 · Antigravity · Neon · 校验移动端 390px", "todo row must put engine/model between ratio and free text");
const iRatio = todoSpec.patch.subHtml.indexOf("2/4");
const iEng = todoSpec.patch.subHtml.indexOf("Antigravity · Neon");
const iCur = todoSpec.patch.subHtml.indexOf("校验移动端 390px");
assert.ok(iRatio >= 0 && iEng > iRatio && iCur > iEng, "subHtml must order ratio < engine/model < current text");

// 8. Recent row with summary text puts engine/model before free summary text
const wRecent = {
  pane_id: "%3", name: "worker-3", is_agent: true, kind: "claude", model: "claude-sonnet-4-6",
  status: "error", topic: "Refactor routing", cwd: "/repo", updated: nowIso,
};
const recentSpec = itemSpec(wRecent, new Map(), [], { inRecent: true, engMode: multiEng });
assert.ok(recentSpec.patch.subHtml.includes("Claude · Sonnet 4.6"), "recent error row must show engine/model");

console.log("PASS TestSidebarWorkerEngineMeta");
`
	runNodeScript(t, script)
}
