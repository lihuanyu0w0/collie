package web

import (
	"os/exec"
	"strings"
	"testing"
)

func TestPreviewStripInlineStatusBadges(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available")
	}

	appJS := AppJS()
	panelsJS := AppPanelsJS()

	script := `
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");

const appSrc = fs.readFileSync(0, "utf8");
const sep = "\n/*__PANELS_SPLIT__*/\n";
const splitIdx = appSrc.indexOf(sep);
assert.ok(splitIdx > 0, "expected bundle split marker");
const mainSrc = appSrc.slice(0, splitIdx);
const panelsSrc = appSrc.slice(splitIdx + sep.length);

const noop = () => {};
function makeEl() {
  const el = {
    style: { setProperty: noop, removeProperty: noop, getPropertyValue: () => "" },
    classList: { add: noop, remove: noop, toggle: noop, contains: () => false },
    dataset: {},
    hidden: false,
    children: [],
    value: "",
    textContent: "",
    innerHTML: "",
    setAttribute: noop,
    getAttribute: () => null,
    hasAttribute: () => false,
    removeAttribute: noop,
    appendChild: noop,
    removeChild: noop,
    append: noop,
    prepend: noop,
    remove: noop,
    replaceWith: noop,
    insertAdjacentHTML: noop,
    contains: () => false,
    focus: noop,
    blur: noop,
    click: noop,
    addEventListener: noop,
    removeEventListener: noop,
    dispatchEvent: noop,
    querySelector: () => makeEl(),
    querySelectorAll: () => [],
    closest: () => null,
    getBoundingClientRect: () => ({ top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0 }),
  };
  return el;
}

const ctx = {
  console, setTimeout: () => 0, clearTimeout: noop, setInterval: () => 0, clearInterval: noop,
  requestAnimationFrame: () => 0,
  cancelAnimationFrame: noop,
  queueMicrotask,
  URL, URLSearchParams, TextEncoder, TextDecoder, Intl, Event,
  HTMLDialogElement: { prototype: {} },
  getComputedStyle: () => ({ getPropertyValue: () => "" }),
  addEventListener: noop,
  removeEventListener: noop,
  dispatchEvent: noop,
  innerWidth: 1440,
  innerHeight: 900,
  performance: { now: () => 0 },
  document: {
    hidden: false,
    visibilityState: "visible",
    body: makeEl(),
    documentElement: makeEl(),
    head: makeEl(),
    activeElement: makeEl(),
    getElementById: () => makeEl(),
    querySelector: () => makeEl(),
    querySelectorAll: () => [],
    createElement: makeEl,
    createDocumentFragment: makeEl,
    createTextNode: (t) => ({ nodeType: 3, textContent: t, nodeValue: String(t || "") }),
    addEventListener: noop,
    removeEventListener: noop,
    hasFocus: () => true,
  },
  location: { href: "http://127.0.0.1/", origin: "http://127.0.0.1", pathname: "/", search: "", hash: "" },
  navigator: { userAgent: "node-test", clipboard: { writeText: async () => {} } },
  history: { pushState: noop, replaceState: noop },
  localStorage: { getItem: () => null, setItem: noop, removeItem: noop },
  sessionStorage: { getItem: () => null, setItem: noop, removeItem: noop },
  matchMedia: () => ({ matches: false, addEventListener: noop, removeEventListener: noop, addListener: noop, removeListener: noop }),
  ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
  IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  EventSource: class { addEventListener() {} close() {} },
  CSS: { escape: (s) => String(s) },
  customElements: { define: noop, get: () => undefined },
  fetch: async () => ({ ok: true, status: 200, json: async () => ({}), text: async () => "" }),
};
ctx.window = ctx;
ctx.globalThis = ctx;

const marker = "  boot();\n})();";
assert.ok(mainSrc.includes(marker), "expected boot() tail in web/app.js");
const instrumentedMain = mainSrc.replace(
  marker,
  "  globalThis.__t = { stripInlineStatusBadges, stripThreadMarkdownLine, firstCleanThreadLine, inPlaceReplySummaryText, plainLine, citeEntrySummary, collieNotifySummary, sanitizeCiteLabel, panelsHostFn: () => buildAppPanelsHost().fn };\n})();"
);
vm.runInNewContext(instrumentedMain, ctx, { filename: "web/app.js" });
const t = ctx.__t;

// 1. Direct stripInlineStatusBadges coverage
assert.equal(t.stripInlineStatusBadges("[!ok:已通过]"), "已通过");
assert.equal(t.stripInlineStatusBadges("[!warn:待观察]"), "待观察");
assert.equal(t.stripInlineStatusBadges("[!danger:已拦截]"), "已拦截");
assert.equal(t.stripInlineStatusBadges("[!info:v1.2 · 已上线]"), "v1.2 · 已上线");
assert.equal(t.stripInlineStatusBadges("[!OK:Pass] [!Warn:Check] [!DANGER:Fail] [!Info:Note]"), "Pass Check Fail Note");
assert.equal(t.stripInlineStatusBadges("[!ok:  含空格 / 标点：a, b!  ]"), "含空格 / 标点：a, b!");
assert.equal(t.stripInlineStatusBadges("[!ok:]"), "");
assert.equal(t.stripInlineStatusBadges("[!warn:   ]"), "");
assert.equal(t.stripInlineStatusBadges("[!ok:未闭合"), "[!ok:未闭合");
assert.equal(t.stripInlineStatusBadges("![!ok:not badge]"), "![!ok:not badge]");
assert.equal(t.stripInlineStatusBadges("[!unknown:keep]"), "[!unknown:keep]");

// 2. Reply preview path (↳ Collie ...): exact bug scenario + mixed markdown
const repro = "**已记入永久规则：之后一律禁用旧引擎！** [!ok:已落永久禁用规则]";
assert.equal(
  t.inPlaceReplySummaryText({ role: "collie", text: repro }),
  "已记入永久规则：之后一律禁用旧引擎！ 已落永久禁用规则"
);
const mixed = "**完成发布** [!ok:v0.5.4] 查看 [发布说明](https://example.com/rel) 引用 [上轮结论](#e42) [!warn:观察 24h] [!ok:]";
for (const [name, fn] of [
  ["inPlaceReplySummaryText", (s) => t.inPlaceReplySummaryText({ role: "collie", text: s })],
  ["firstCleanThreadLine", t.firstCleanThreadLine],
  ["stripThreadMarkdownLine", t.stripThreadMarkdownLine],
  ["plainLine", t.plainLine],
  ["citeEntrySummary", t.citeEntrySummary],
  ["collieNotifySummary", t.collieNotifySummary],
  ["sanitizeCiteLabel", t.sanitizeCiteLabel],
]) {
  const out = fn(mixed);
  assert.ok(!out.includes("[!"), name + " leaked raw badge marker: " + out);
  assert.ok(!out.includes("!ok:"), name + " leaked badge prefix: " + out);
  assert.ok(!out.includes("!warn:"), name + " leaked warn prefix: " + out);
  assert.equal(out, out.trim(), name + " left leading/trailing whitespace: " + JSON.stringify(out));
  assert.ok(!/  +/.test(out), name + " left collapsed whitespace gap: " + JSON.stringify(out));
}

// 3. Empty badge & unclosed bracket edge cases on plainLine & reply summary
assert.equal(t.plainLine("前缀 [!ok:] 后缀"), "前缀 后缀");
assert.equal(t.plainLine("  [!info:   ]  "), "");
assert.equal(t.plainLine("保留 [!ok:未闭合"), "保留 [!ok:未闭合");
assert.equal(t.inPlaceReplySummaryText({ role: "collie", text: "前缀 [!danger:  ] 后缀" }), "前缀 后缀");
assert.equal(t.collieNotifySummary("结果 [!OK:已落盘] · [!INFO:耗时 2s]"), "结果 已落盘 · 耗时 2s");
assert.equal(t.sanitizeCiteLabel("结论 [!ok:已验收]"), "结论 已验收");

// 4. Lazy panels bundle (search snippets & timeline reply snippets)
const panelsMarker = "  return __panelsExport;\n};";
assert.ok(panelsSrc.includes(panelsMarker), "expected __panelsExport tail in web/app-panels.js");
const instrumentedPanels = panelsSrc.replace(
  panelsMarker,
  "  return { __panelsExport, cleanSearchHitSnippet, cleanSearchReplyInline };\n};"
);
vm.runInNewContext(instrumentedPanels, ctx, { filename: "web/app-panels.js" });
assert.equal(typeof ctx.__collieRegisterPanels, "function", "expected __collieRegisterPanels");
const host = { fn: t.panelsHostFn(), s: {} };
assert.equal(typeof host.fn.stripInlineStatusBadges, "function", "expected stripInlineStatusBadges bridged to panels");
const p = ctx.__collieRegisterPanels(host);
assert.equal(p.cleanSearchHitSnippet("规则更新 [!ok:已生效] [!warn:待核对] [!ok:]"), "规则更新 已生效 待核对");
assert.equal(p.cleanSearchReplyInline("**完成** [!danger:失败] [详情](https://example.com)"), "完成 失败 详情");
assert.equal(p.cleanSearchHitSnippet("保留 [!ok:未闭合"), "保留 [!ok:未闭合");
`

	cmd := exec.Command(node, "-e", script)
	cmd.Stdin = strings.NewReader(string(appJS) + "\n/*__PANELS_SPLIT__*/\n" + string(panelsJS))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node assertion failed: %v\n%s", err, string(out))
	}
}
