package collie

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lihuanyu0w0/collie/web"
)

func TestWebTopicLanesEmbeddedAndCSSContracts(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"index.html", "app.css", "app.js", "i18n.js"} {
		embedded, err := fs.ReadFile(web.FS, name)
		if err != nil {
			t.Fatalf("web/%s must be embedded in web.FS: %v", name, err)
		}
		if name == "i18n.js" {
			demoCopy, derr := os.ReadFile(filepath.Join("..", "..", "docs", "demo", name))
			if derr != nil {
				t.Fatalf("docs/demo/%s missing: %v", name, derr)
			}
			if !bytes.Equal(embedded, demoCopy) {
				t.Fatalf("docs/demo/%s out of sync with web/%s", name, name)
			}
		}
		if name == "index.html" && !strings.Contains(string(embedded), `id="topic-switcher"`) {
			t.Fatalf("web/index.html missing #topic-switcher")
		}
		if name == "app.css" {
			css := string(embedded)
			for _, token := range []string{
				"--lane-working:",
				"--lane-0-bg:", "--lane-1-bg:", "--lane-2-bg:", "--lane-3-bg:",
				"--lane-4-bg:", "--lane-5-bg:", "--lane-6-bg:", "--lane-7-bg:",
				".topic-switcher", ".ts-chip.is-attention", ".ts-chip.is-working", ".lane-run-chip",
			} {
				if !strings.Contains(css, token) {
					t.Errorf("web/app.css missing required topic-lane token/selector %q", token)
				}
			}
			// Verify dark theme defines the 8 lane hues in both media query and explicit [data-theme="dark"].
			if strings.Count(css, "--lane-0-bg:") < 3 {
				t.Errorf("expected --lane-0-bg defined in light, prefers-color-scheme:dark, and [data-theme=\"dark\"] (got %d)", strings.Count(css, "--lane-0-bg:"))
			}
		}
	}
}

func TestWebTopicLanesPureHelpers(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const appSrc = fs.readFileSync("web/app.js", "utf8");
const m = appSrc.match(/@@TOPIC_LANES_START@@([\s\S]*?)@@TOPIC_LANES_END@@/);
assert.ok(m, "TOPIC_LANES marker block must exist in web/app.js");

const sandbox = {};
vm.createContext(sandbox);
vm.runInContext(
  m[1] + "\n;this.__tl = { TOPIC_LANE_PALETTE_SIZE, topicLaneHash, classifyTopicLaneState, computeTopicRunPositions };",
  sandbox
);
const TL = sandbox.__tl;

// 1) Stable hash determinism & range
assert.strictEqual(TL.TOPIC_LANE_PALETTE_SIZE, 8);
assert.strictEqual(TL.topicLaneHash("t:release-v1.4"), TL.topicLaneHash("t:release-v1.4"));
assert.strictEqual(TL.topicLaneHash("t:Release-V1.4"), TL.topicLaneHash("t:release-v1.4"));
const buckets = new Set();
for (const k of ["t:orders-api", "t:release-notes", "t:mobile-lcp", "t:db-migration", "t:auth-audit", "t:ci-flaky", "t:docs-sync", "t:search-ux", "t:billing-fix", "t:cache-ttl"]) {
  const idx = TL.topicLaneHash(k);
  assert.ok(Number.isInteger(idx) && idx >= 0 && idx < 8, "hash out of bounds: " + idx);
  buckets.add(idx);
}
assert.ok(buckets.size >= 4, "hash should distribute across multiple palette slots");

// 2) 3-state classification & strict priority (attention > working > idle)
const now = Date.now();
const iso = (minAgo) => new Date(now - minAgo * 60000).toISOString();

// opt beats working & blocked
assert.deepEqual(
  TL.classifyTopicLaneState({
    pendingKind: "opt",
    workers: [{ status: "working", ended: false }, { status: "blocked", ended: false }],
    entries: [{ id: "e1", role: "collie", at: iso(1) }],
  }),
  { state: "attention", reason: "opt", tier: 0 }
);

// check beats working
assert.deepEqual(
  TL.classifyTopicLaneState({
    pendingKind: "check",
    workers: [{ status: "working", ended: false }],
    entries: [{ id: "e2", role: "collie", at: iso(1) }],
  }),
  { state: "attention", reason: "check", tier: 0 }
);

// blocked worker -> attention/blocked
assert.deepEqual(
  TL.classifyTopicLaneState({
    pendingKind: "",
    workers: [{ status: "blocked", ended: false }],
    entries: [{ id: "e3", role: "collie", at: iso(2) }],
  }),
  { state: "attention", reason: "blocked", tier: 0 }
);

// live error worker -> attention/error
assert.deepEqual(
  TL.classifyTopicLaneState({
    pendingKind: "",
    workers: [{ status: "error", ended: false }],
    entries: [{ id: "e4", role: "collie", at: iso(2) }],
  }),
  { state: "attention", reason: "error", tier: 0 }
);

// ended failed worker after user turn -> attention/error; cleared once user replies later
assert.deepEqual(
  TL.classifyTopicLaneState({
    pendingKind: "",
    workers: [{ status: "failed", ended: true, lastActive: now - 30000 }],
    entries: [{ id: "e5", role: "user", at: iso(5) }],
  }),
  { state: "attention", reason: "error", tier: 0 }
);
assert.deepEqual(
  TL.classifyTopicLaneState({
    pendingKind: "",
    workers: [{ status: "failed", ended: true, lastActive: now - 300000 }],
    entries: [{ id: "e6", role: "user", at: iso(1) }],
  }),
  { state: "idle", reason: "", tier: 2 }
);

// completed live worker + Collie completion report -> attention/handoff
assert.deepEqual(
  TL.classifyTopicLaneState({
    pendingKind: "",
    workers: [{ status: "done", ended: false }],
    entries: [
      { id: "e10", role: "user", at: iso(4) },
      { id: "e11", role: "collie", at: iso(1) },
    ],
  }),
  { state: "attention", reason: "handoff", tier: 0 }
);

// active working worker alongside a done worker keeps group in working (not premature handoff)
assert.deepEqual(
  TL.classifyTopicLaneState({
    pendingKind: "",
    workers: [{ status: "done", ended: false }, { status: "working", ended: false }],
    entries: [
      { id: "e12", role: "user", at: iso(4) },
      { id: "e13", role: "collie", at: iso(1) },
    ],
  }),
  { state: "working", reason: "working", tier: 1 }
);

// retrying worker -> working/retrying
assert.deepEqual(
  TL.classifyTopicLaneState({
    pendingKind: "",
    workers: [{ status: "retrying", ended: false }],
    entries: [{ id: "e14", role: "user", at: iso(1) }],
  }),
  { state: "working", reason: "retrying", tier: 1 }
);

// optimistic pending user message or router busy on latest user turn -> working/dispatching
assert.deepEqual(
  TL.classifyTopicLaneState({
    pendingKind: "",
    workers: [],
    entries: [{ id: "", _localId: "_p1", role: "user", pending: true, at: iso(0) }],
  }),
  { state: "working", reason: "dispatching", tier: 1 }
);
assert.deepEqual(
  TL.classifyTopicLaneState({
    pendingKind: "",
    workers: [],
    entries: [{ id: "e20", role: "user", at: iso(0) }],
    routerBusy: true,
    latestChatUserKey: "e20",
  }),
  { state: "working", reason: "dispatching", tier: 1 }
);

// settled conversation -> idle
assert.deepEqual(
  TL.classifyTopicLaneState({
    pendingKind: "",
    workers: [{ status: "gone", ended: true, lastActive: now - 600000 }],
    entries: [
      { id: "e21", role: "user", at: iso(10) },
      { id: "e22", role: "collie", at: iso(9) },
    ],
    readCursorNum: 25,
  }),
  { state: "idle", reason: "", tier: 2 }
);

// 3) Contiguous run calculation with cross-topic & >10m gap breaks
const seq = [
  { id: "m1", role: "user", at: iso(30) },
  { id: "m2", role: "collie", at: iso(29) },
  { id: "m3", role: "user", at: iso(28) },
  { id: "m4", role: "collie", at: iso(27) },
  { id: "m5", role: "user", at: iso(5) }, // >10m gap -> breaks run even if same topic
];
const grpOf = { m1: "A", m2: "A", m3: "B", m4: "A", m5: "A" };
const runs = TL.computeTopicRunPositions(seq, (m) => grpOf[m.id]);
assert.strictEqual(runs.get("m1"), "start");
assert.strictEqual(runs.get("m2"), "end");
assert.strictEqual(runs.get("m3"), "solo");
assert.strictEqual(runs.get("m4"), "solo");
assert.strictEqual(runs.get("m5"), "solo");

console.log("OK: pure topic lane helpers passed");
`
	cmd := exec.Command("node", "-e", script)
	cmd.Dir = filepath.Join("..", "..")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("pure topic lane helpers failed: %v\n%s", err, string(out))
	}
}

func TestWebTopicLanesSwitcherAndComposerJS(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const i18nSrc = fs.readFileSync("web/i18n.js", "utf8");
const appSrc = fs.readFileSync("web/app.js", "utf8");

function makeClassList() {
  const set = new Set();
  return {
    add: (...cs) => cs.forEach((c) => c && set.add(c)),
    remove: (...cs) => cs.forEach((c) => set.delete(c)),
    toggle: (c, f) => { const on = f === undefined ? !set.has(c) : !!f; if (on) set.add(c); else set.delete(c); return on; },
    contains: (c) => set.has(c),
    toString: () => [...set].join(" "),
  };
}

function makeEl(id = "") {
  const listeners = new Map(), attrs = new Map(), styles = new Map();
  const el = {
    id, tagName: "DIV", value: "", textContent: "", innerHTML: "", placeholder: "告诉 Collie 你要做什么…",
    hidden: id === "#topic-switcher" || id === "#pending-wrap" || id === "#pending-list" || id === "#re-draft" || id === "#super-working",
    disabled: false, checked: false, open: false, inert: false, tabIndex: 0,
    className: "", title: "", dataset: {}, classList: makeClassList(), children: [],
    scrollTop: 0, scrollHeight: 800, clientHeight: 600, scrollWidth: 400, clientWidth: 400,
    offsetWidth: 160, offsetHeight: 32, offsetParent: {}, isConnected: true,
    _qs: {}, _qsa: {},
    style: {
      setProperty(k, v) { styles.set(k, String(v)); },
      getPropertyValue(k) { return styles.get(k) || ""; },
      removeProperty(k) { styles.delete(k); },
    },
    addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
    removeEventListener() {},
    dispatch(type, ev = {}) {
      const e = { type, target: el, currentTarget: el, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, composedPath: () => [el], ...ev };
      for (const fn of [...(listeners.get(type) || [])]) fn(e);
      return e;
    },
    requestSubmit() { return el.dispatch("submit"); },
    querySelector(sel) { if (el._qs[sel]) return el._qs[sel]; if (sel.startsWith("#")) return getEl(sel); const c = makeEl(id + ":" + sel); el._qs[sel] = c; return c; },
    querySelectorAll(sel) { return el._qsa[sel] || []; },
    setAttribute(k, v) { attrs.set(k, String(v)); if (k === "title") el.title = String(v); },
    getAttribute(k) { return attrs.get(k) ?? ""; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    closest() { return null; }, contains() { return false; },
    append() {}, appendChild(c) { el.children.push(c); return c; }, remove() {}, after() {},
    focus() {}, click() {}, scrollIntoView() {}, showModal() { el.open = true; }, close() { el.open = false; },
    getBoundingClientRect() { return { top: 0, bottom: 32, left: 0, right: 160, width: 160, height: 32 }; },
  };
  return el;
}

const bySel = new Map();
function getEl(sel) {
  if (!bySel.has(sel)) {
    const el = makeEl(sel);
    el.parentElement = makeEl(sel + ":parent");
    bySel.set(sel, el);
  }
  return bySel.get(sel);
}
for (const [formSel, inputSel] of [["#super-composer", "#super-input"], ["#composer", "#input"], ["#x-composer", "#x-input"], ["#td-composer", "#td-input"]]) {
  const f = getEl(formSel);
  f._qs["textarea"] = getEl(inputSel);
  f._qs[".send"] = makeEl(formSel + " .send");
  f._qs[".files"] = makeEl(formSel + " .files");
  f._qs[".attach"] = makeEl(formSel + " .attach");
  f._qs['input[type="file"]'] = makeEl(formSel + " input[type=file]");
}
getEl("#re-draft")._qs[".re-t"] = makeEl("#re-draft .re-t");
getEl("#re-draft")._qs["button"] = makeEl("#re-draft button");

const storage = new Map();
const docListeners = new Map();
const winListeners = new Map();
const docEl = makeEl("html");
const doc = {
  documentElement: docEl,
  body: makeEl("body"),
  title: "Collie",
  activeElement: null,
  hidden: false,
  hasFocus: () => true,
  createElement: (tag) => makeEl(tag),
  getElementById: (id) => getEl("#" + id),
  querySelector: (sel) => (sel === "dialog[open]" ? null : getEl(sel)),
  querySelectorAll: () => [],
  addEventListener(type, fn) { if (!docListeners.has(type)) docListeners.set(type, []); docListeners.get(type).push(fn); },
  removeEventListener() {},
};

const apiCalls = [];
const ctx = {
  console, Math, Date, JSON, Set, Map, RegExp, Error, Promise, URL, URLSearchParams, Object, Array, Number, String, Boolean, Proxy,
  setTimeout: () => 1, clearTimeout() {}, setInterval: () => 1, clearInterval() {}, queueMicrotask,
  requestAnimationFrame: (fn) => { fn(Date.now()); return 1; }, cancelAnimationFrame() {},
  document: doc,
  location: { hash: "#/collie", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/collie", pathname: "/", search: "" },
  history: { state: null, pushState() {}, replaceState() {}, back() {} },
  navigator: { language: "zh-CN", languages: ["zh-CN"], platform: "MacIntel", userAgent: "Mozilla/5.0", maxTouchPoints: 0, clipboard: { writeText: async () => {}, readText: async () => "" } },
  isSecureContext: true, innerWidth: 1440, innerHeight: 900,
  visualViewport: { height: 900, offsetTop: 0, addEventListener() {} },
  CSS: { escape: (s) => String(s), supports: () => true },
  HTMLDialogElement: { prototype: { closedBy: "any" } },
  HTMLElement: { prototype: {} },
  Blob, Uint8Array, TextEncoder, TextDecoder, atob, AbortController,
  crypto: { randomUUID: () => "tl-test-uuid" },
  performance: { now: () => 1000 },
  Event: class Event { constructor(t) { this.type = t; } },
  CustomEvent: class CustomEvent { constructor(t, d) { this.type = t; this.detail = d?.detail; } },
  ResizeObserver: class { observe() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} disconnect() {} },
  EventSource: class { addEventListener() {} close() {} },
  Notification: class { static permission = "default"; static async requestPermission() { return "default"; } },
  localStorage: { getItem: (k) => (storage.has(k) ? storage.get(k) : null), setItem: (k, v) => storage.set(k, String(v)), removeItem: (k) => storage.delete(k) },
  matchMedia: () => ({ matches: false, addEventListener() {} }),
  getComputedStyle: () => ({ getPropertyValue: () => "" }),
  getSelection: () => ({ isCollapsed: true, toString: () => "" }),
  addEventListener(type, fn) { if (!winListeners.has(type)) winListeners.set(type, []); winListeners.get(type).push(fn); },
  removeEventListener() {},
  dispatchEvent(ev) { for (const fn of [...(winListeners.get(ev.type) || [])]) fn(ev); },
  fetch: async (url, init) => {
    const body = init?.body ? JSON.parse(init.body) : null;
    apiCalls.push({ url: String(url), body });
    const obj = { ok: true, entry: "e999" };
    return { ok: true, status: 200, text: async () => JSON.stringify(obj), json: async () => obj };
  },
};
ctx.window = ctx;
ctx.globalThis = ctx;

vm.runInNewContext(i18nSrc, ctx, { filename: "web/i18n.js" });
const marker = "  boot();\n})();";
const instrumented = appSrc.replace(
  marker,
  "  globalThis.__tlTest = { renderSuper, renderPrefs, setActiveTopicLane, getActiveTopicLane: () => activeTopicLaneKey, getLaneModel: () => lastTopicLaneModel, jumpToEntry, setSup: (s) => { sup = normSup(s); }, setAgents: (a) => { state.agents = a; }, setView: (v) => { view = v; }, setTopicLanesPref: (on) => { store.set('topicLanes', !!on); if (!on) { activeTopicLaneKey = ''; syncTopicComposerPlaceholder(null); } topicSwitcherSig = ''; } };\n})();"
);
vm.runInNewContext(instrumented, ctx, { filename: "web/app.js" });
const T = ctx.__tlTest;

const now = Date.now();
const ts = (m) => new Date(now - m * 60000).toISOString();

(async () => {
  T.setView("collie");

  // 1) Single-topic restraint: 1 topic keeps #topic-switcher hidden and messages untinted
  T.setSup({
    router: { status: "idle", alive: true },
    entries: [
      { id: "e1", role: "user", text: "帮我检查构建状态", topic: "构建检查", at: ts(10) },
      { id: "e2", role: "collie", text: "全部通过，没有异常。", topic: "构建检查", re: { entry: "e1", who: "你", text: "帮我检查构建状态" }, at: ts(9) },
    ],
    workers: [],
  });
  T.renderSuper({ force: true });
  assert.strictEqual(getEl("#topic-switcher").hidden, true, "single-topic conversation keeps switcher hidden");
  assert.ok(!getEl("#super-thread").innerHTML.includes("data-topic-lane="), "single-topic conversation stays untinted");

  // 2) Multi-topic concurrency: 3 topics spanning all 3 states (attention > working > idle)
  const multiEntries = [
    // Idle topic (settled 2-turn conversation)
    { id: "e10", role: "user", text: "把移动端首屏图片改成懒加载", topic: "移动端首屏优化", at: ts(18) },
    { id: "e11", role: "collie", text: "已经改好并合入，首屏体积减少了 28%。", topic: "移动端首屏优化", re: { entry: "e10", who: "你", text: "把移动端首屏图片改成懒加载" }, at: ts(17) },
    // Working topic (active worker)
    { id: "e20", role: "user", text: "排查分页单测偶发失败的问题", topic: "分页单测排查", at: ts(12) },
    { id: "e21", role: "collie", text: "已派出 fix-pagination 复现并定位。", topic: "分页单测排查", re: { entry: "e20", who: "你", text: "排查分页单测偶发失败的问题" }, at: ts(11.5) },
    { id: "e22", role: "event", tone: "spawn", ref: "fix-pagination", text: "派出 fix-pagination（codex）", at: ts(11) },
    // Attention topic (--opt decision needed)
    { id: "e30", role: "user", text: "准备 v1.4 发布说明", topic: "v1.4 发布说明", at: ts(8) },
    { id: "e31", role: "collie", text: "发布说明已写好，要现在开 PR 吗？", topic: "v1.4 发布说明", re: { entry: "e30", who: "你", text: "准备 v1.4 发布说明" }, options: ["直接开 PR", "先看一眼"], at: ts(7) },
  ];
  T.setSup({
    router: { status: "idle", alive: true },
    entries: multiEntries,
    pending: [{ id: "e31", summary: "发布说明已写好，要现在开 PR 吗？", options: ["直接开 PR", "先看一眼"] }],
    workers: [
      { name: "fix-pagination", status: "working", ended: false, topic: "分页单测排查", origin_entry: "e20", created_at: ts(11) },
    ],
  });
  T.renderSuper({ force: true });

  const sw = getEl("#topic-switcher");
  const track = getEl("#topic-switcher-track");
  assert.strictEqual(sw.hidden, false, "multi-topic conversation reveals #topic-switcher");

  const model = T.getLaneModel();
  assert.strictEqual(model.groups.length, 3, "expected 3 context groups");
  assert.strictEqual(model.groups[0].title, "v1.4 发布说明", "Tier 0 attention group sorted first");
  assert.strictEqual(model.groups[0].state, "attention");
  assert.strictEqual(model.groups[0].reason, "opt");
  assert.strictEqual(model.groups[1].title, "分页单测排查", "Tier 1 working group sorted second");
  assert.strictEqual(model.groups[1].state, "working");
  assert.strictEqual(model.groups[2].title, "移动端首屏优化", "Tier 2 idle group sorted third");
  assert.strictEqual(model.groups[2].state, "idle");

  assert.ok(track.innerHTML.includes('class="ts-chip is-all is-active"'), "All chip starts active");
  assert.ok(track.innerHTML.includes('class="ts-chip is-attention"') && track.innerHTML.includes("待拍板"), "attention chip carries strong state badge");
  assert.ok(track.innerHTML.includes('class="ts-chip is-working"') && track.innerHTML.includes("执行中"), "working chip carries executing badge");

  const fullHtml = getEl("#super-thread").innerHTML;
  assert.ok(fullHtml.includes('data-topic-attn-card="1"'), "attention message card carries strong highlight marker");
  assert.ok(fullHtml.includes('data-topic-working-card="1"'), "working message card carries live working marker");
  assert.ok(fullHtml.includes('class="lane-run-chip is-attention"'), "attention run header chip rendered");
  assert.ok(fullHtml.includes('class="lane-run-chip is-working"'), "working run header chip rendered");

  // 3) One-click filter to working topic ("分页单测排查")
  const workKey = model.groups[1].key;
  T.setActiveTopicLane(workKey);
  assert.strictEqual(T.getActiveTopicLane(), workKey);
  const filteredHtml = getEl("#super-thread").innerHTML;
  assert.ok(filteredHtml.includes('data-id="e20"') && filteredHtml.includes('data-id="e21"') && filteredHtml.includes('data-id="e22"'), "focused group keeps its messages and linked worker event");
  assert.ok(!filteredHtml.includes('data-id="e10"') && !filteredHtml.includes('data-id="e31"'), "unrelated topics are filtered out");
  assert.ok(getEl("#super-input").placeholder.includes("分页单测排查"), "composer placeholder reflects focused group");
  assert.ok(track.innerHTML.includes('class="ts-attn-pill" aria-hidden="true">1</span>'), "All chip surfaces attention count while another group is focused");

  // 4) Seamless context continuation: submitting composer while focused attaches group's latest reply target
  getEl("#super-input").value = "顺便跑一下压测";
  getEl("#super-composer").requestSubmit();
  await new Promise((r) => setTimeout(r, 15));
  const sayCall = apiCalls.find((c) => c.url === "/api/super/say");
  assert.ok(sayCall, "composer submit sent /api/super/say");
  assert.strictEqual(sayCall.body.re, "e21", "follow-up automatically binds to focused group's latest persisted entry");
  assert.ok(!sayCall.body.in_place, "lane follow-up sends as normal stream reply (not hidden in_place)");

  // 5) Clicking same group chip again toggles back to All
  T.setActiveTopicLane(workKey);
  assert.strictEqual(T.getActiveTopicLane(), "", "clicking active chip toggles back to All");
  assert.strictEqual(getEl("#super-input").placeholder, "告诉 Collie 你要做什么…", "placeholder restores to default");
  assert.ok(getEl("#super-thread").innerHTML.includes('data-id="e31"'), "All view restores full timeline");

  // 6) jumpToEntry automatically clears conflicting lane filter
  T.setActiveTopicLane(workKey);
  await T.jumpToEntry("e31");
  assert.strictEqual(T.getActiveTopicLane(), "", "jumpToEntry clears conflicting lane filter");

  // 7) Live bilingual switch updates switcher & prefs
  ctx.CollieI18n.setLang("en");
  T.renderSuper({ force: true });
  assert.ok(track.innerHTML.includes(">All<") && track.innerHTML.includes("Decision") && track.innerHTML.includes("Running"), "switcher updates immediately in English");
  T.renderPrefs();
  assert.ok(getEl("#prefs-body").innerHTML.includes("Topic context lanes"), "prefs exposes English topic lanes toggle");
  ctx.CollieI18n.setLang("zh");

  // 8) Preference toggle off cleanly disables switcher and lane tinting
  T.setTopicLanesPref(false);
  T.renderSuper({ force: true });
  assert.strictEqual(getEl("#topic-switcher").hidden, true, "disabling topicLanes hides switcher");
  assert.ok(!getEl("#super-thread").innerHTML.includes("data-topic-lane="), "disabling topicLanes removes lane attributes");

  console.log("OK: topic lanes switcher & composer integration tests passed");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`
	cmd := exec.Command("node", "-e", script)
	cmd.Dir = filepath.Join("..", "..")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("topic lanes switcher JS test failed: %v\n%s", err, string(out))
	}
}
