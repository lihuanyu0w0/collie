package web

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReportWorkerShortcutInMainChatAndEndedDrawerFallback(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	appJSPath := filepath.Join(tmpDir, "app.js")
	if err := os.WriteFile(appJSPath, AppJS(), 0o600); err != nil {
		t.Fatalf("write app.js: %v", err)
	}
	appCSSPath := filepath.Join(tmpDir, "app.css")
	if err := os.WriteFile(appCSSPath, AppCSS(), 0o600); err != nil {
		t.Fatalf("write app.css: %v", err)
	}
	workerJSPath := filepath.Join(tmpDir, "app-worker.js")
	if err := os.WriteFile(workerJSPath, AppWorkerJS(), 0o600); err != nil {
		t.Fatalf("write app-worker.js: %v", err)
	}

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const appSrc = fs.readFileSync(process.argv[1], "utf8");
const appCss = fs.readFileSync(process.argv[2], "utf8");
const workerSrc = fs.readFileSync(process.argv[3], "utf8");
const i18nSrc = fs.readFileSync(path.join(process.cwd(), "i18n.js"), "utf8");
const cacheSrc = fs.readFileSync(path.join(process.cwd(), "cache.js"), "utf8");

// Static CSS contract checks: frameless monochrome shortcut, dark/light tokens, reduced-motion, mobile touch target.
assert.ok(appCss.includes(".msg-report-workers") && appCss.includes(".msg-report-worker"), "CSS defines .msg-report-workers and .msg-report-worker");
assert.ok(/\.msg-report-worker\s*\{[^}]*border:\s*0;[^}]*background:\s*transparent;[^}]*box-shadow:\s*none;/m.test(appCss), "source worker shortcut is frameless");
assert.ok(appCss.includes("a.msg-report-worker:focus-visible"), "explicit focus-visible indicator defined");
assert.ok(appCss.includes(".msg-report-workers + :is(.decision-wrap, .reply-opts)"), "spacing above decision options defined");
assert.ok(/\.msg-report-worker\s+\.mrw-ico\s*\{[^}]*width:\s*12px;[^}]*height:\s*12px;[^}]*stroke-width:\s*1\.65;[^}]*stroke-linecap:\s*round;[^}]*stroke-linejoin:\s*round;/m.test(appCss), "frameless 12px thin checkmark icon uses round caps and theme tokens");
assert.ok(appSrc.includes('<svg class="mrw-ico" viewBox="0 0 16 16" aria-hidden="true"><path d="M3.5 8.5l3 3 6-6.5"/></svg>'), "report worker shortcut uses open frameless checkmark path");
assert.equal(appSrc.includes('<rect x="3" y="2.25" width="10" height="11.5"'), false, "boxed document icon removed from report worker shortcut");

// Verify renderWdEndedFallback resets scrollTop to 0 when rendering full original report.
assert.ok(workerSrc.includes('if (typeof wdThreadEl._restore !== "number") wdThreadEl.scrollTop = 0;'), "ended worker fallback resets scrollTop to top of full report");

function makeClassList(el) {
  const set = new Set();
  const sync = () => { el._className = [...set].join(" "); };
  return {
    _setFromString(s) { set.clear(); for (const c of String(s || "").trim().split(/\s+/)) if (c) set.add(c); sync(); },
    add: (...cs) => { for (const c of cs) if (c) set.add(c); sync(); },
    remove: (...cs) => { for (const c of cs) if (c) set.delete(c); sync(); },
    toggle: (c, f) => { const on = f === undefined ? !set.has(c) : !!f; if (on) set.add(c); else set.delete(c); sync(); return on; },
    contains: (c) => set.has(c),
    [Symbol.iterator]: () => set.values(),
    toString: () => [...set].join(" "),
  };
}
function decodeAttr(s) {
  return String(s || "").replace(/&quot;/g, '"').replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&amp;/g, "&");
}
function makeEl(tagName, id = "") {
  const attrs = new Map();
  const listeners = new Map();
  const el = {
    tagName: String(tagName || "DIV").toUpperCase(),
    id,
    _className: "",
    _innerHTML: "",
    _textOnly: "",
    children: [],
    parentNode: null,
    hidden: false,
    style: { setProperty() {}, removeProperty() {} },
    dataset: {},
    setAttribute(k, v) {
      const val = String(v);
      attrs.set(k, val);
      if (k === "id") el.id = val;
      if (k === "class") el.classList._setFromString(val);
      if (k.startsWith("data-")) {
        const camel = k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
        el.dataset[camel] = val;
      }
    },
    getAttribute(k) {
      if (k === "class") return el._className;
      if (k === "id") return el.id;
      return attrs.has(k) ? attrs.get(k) : null;
    },
    hasAttribute(k) { return attrs.has(k) || (k === "class" && !!el._className) || (k === "id" && !!el.id); },
    removeAttribute(k) {
      attrs.delete(k);
      if (k.startsWith("data-")) {
        const camel = k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
        delete el.dataset[camel];
      }
    },
    addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
    removeEventListener(type, fn) { const arr = listeners.get(type); if (arr) listeners.set(type, arr.filter((x) => x !== fn)); },
    dispatchEvent(ev) {
      ev.target = ev.target || el;
      for (const fn of (listeners.get(ev.type) || [])) fn(ev);
    },
    appendChild(child) {
      if (!child) return child;
      if (child.tagName === "#FRAGMENT") {
        for (const c of [...child.children]) el.appendChild(c);
        child.children = [];
        return child;
      }
      if (child.parentNode && child.parentNode !== el) child.parentNode.removeChild(child);
      child.parentNode = el;
      el.children.push(child);
      return child;
    },
    append(...nodes) { for (const n of nodes) if (n && typeof n === "object") el.appendChild(n); },
    prepend(...nodes) { for (let i = nodes.length - 1; i >= 0; i--) if (nodes[i] && typeof nodes[i] === "object") el.insertBefore(nodes[i], el.firstChild); },
    focus() {},
    blur() {},
    scrollIntoView() {},
    insertBefore(child, ref) {
      if (!child) return child;
      if (child.tagName === "#FRAGMENT") {
        for (const c of [...child.children]) el.insertBefore(c, ref);
        child.children = [];
        return child;
      }
      if (child.parentNode) child.parentNode.removeChild(child);
      const idx = ref ? el.children.indexOf(ref) : -1;
      child.parentNode = el;
      if (idx >= 0) el.children.splice(idx, 0, child);
      else el.children.push(child);
      return child;
    },
    removeChild(child) {
      const idx = el.children.indexOf(child);
      if (idx >= 0) el.children.splice(idx, 1);
      child.parentNode = null;
      return child;
    },
    replaceChild(next, prev) {
      const idx = el.children.indexOf(prev);
      if (idx >= 0) {
        if (next.parentNode) next.parentNode.removeChild(next);
        next.parentNode = el;
        el.children[idx] = next;
        prev.parentNode = null;
      }
      return prev;
    },
    remove() { if (el.parentNode) el.parentNode.removeChild(el); },
    get firstChild() { return el.children[0] || null; },
    get firstElementChild() { return el.children[0] || null; },
    get lastChild() { return el.children[el.children.length - 1] || null; },
    get childElementCount() { return el.children.length; },
    get nextSibling() {
      if (!el.parentNode) return null;
      const idx = el.parentNode.children.indexOf(el);
      return idx >= 0 ? (el.parentNode.children[idx + 1] || null) : null;
    },
    get parentElement() { return el.parentNode; },
    get className() { return el._className; },
    set className(v) { el.classList._setFromString(v); },
    get innerHTML() { return el._innerHTML; },
    set innerHTML(v) { el._innerHTML = String(v || ""); parseHtmlInto(el, el._innerHTML); },
    get textContent() {
      if (el.children.length === 0) return el._textOnly || "";
      return el.children.map((c) => c.textContent).join("");
    },
    set textContent(v) { el.children = []; el._textOnly = String(v || ""); el._innerHTML = el._textOnly; },
    matches(sel) { return matchSelector(el, sel); },
    closest(sel) {
      let cur = el;
      while (cur) {
        if (matchSelector(cur, sel)) return cur;
        cur = cur.parentNode;
      }
      return null;
    },
    querySelector(sel) { return el.querySelectorAll(sel)[0] || null; },
    querySelectorAll(sel) {
      const parts = splitTopLevelCommas(sel);
      const out = [];
      const seen = new Set();
      for (const p of parts) {
        const scoped = p.trim().startsWith(":scope >");
        if (scoped) {
          const rest = p.trim().slice(":scope >".length).trim();
          for (const ch of el.children) {
            if (matchSelector(ch, rest) && !seen.has(ch)) { seen.add(ch); out.push(ch); }
          }
          continue;
        }
        const walk = (node) => {
          for (const ch of node.children) {
            if (matchSelector(ch, p.trim()) && !seen.has(ch)) { seen.add(ch); out.push(ch); }
            walk(ch);
          }
        };
        walk(el);
      }
      return out;
    },
    contains(other) {
      let cur = other;
      while (cur) { if (cur === el) return true; cur = cur.parentNode; }
      return false;
    },
    getBoundingClientRect() { return { top: 0, left: 0, right: 200, bottom: 24, width: 200, height: 24 }; },
  };
  el.classList = makeClassList(el);
  return el;
}
function splitTopLevelCommas(s) {
  const out = [];
  let cur = "", depth = 0, sq = 0;
  for (const ch of String(s || "")) {
    if (ch === "(") depth++;
    else if (ch === ")") depth = Math.max(0, depth - 1);
    else if (ch === "[") sq++;
    else if (ch === "]") sq = Math.max(0, sq - 1);
    if (ch === "," && depth === 0 && sq === 0) { out.push(cur); cur = ""; }
    else cur += ch;
  }
  if (cur.trim()) out.push(cur);
  return out;
}
function matchSimple(el, part) {
  if (!el || !part) return false;
  let rest = part.trim();
  if (!rest || rest === "*") return true;
  const tagM = rest.match(/^([a-zA-Z][a-zA-Z0-9-]*)/);
  if (tagM) {
    if (el.tagName !== tagM[1].toUpperCase()) return false;
    rest = rest.slice(tagM[0].length);
  }
  while (rest) {
    if (rest[0] === ".") {
      const m = rest.match(/^\.([a-zA-Z0-9_-]+)/);
      if (!m || !el.classList.contains(m[1])) return false;
      rest = rest.slice(m[0].length);
    } else if (rest[0] === "#") {
      const m = rest.match(/^#([a-zA-Z0-9_-]+)/);
      if (!m || el.id !== m[1]) return false;
      rest = rest.slice(m[0].length);
    } else if (rest[0] === "[") {
      const end = rest.indexOf("]");
      if (end < 0) return false;
      const body = rest.slice(1, end);
      rest = rest.slice(end + 1);
      const eq = body.indexOf("=");
      if (eq < 0) {
        if (!el.hasAttribute(body)) return false;
      } else {
        const op = body[eq - 1] === "^" ? "^=" : "=";
        const k = op === "^=" ? body.slice(0, eq - 1) : body.slice(0, eq);
        const v = body.slice(eq + 1).replace(/^["']|["']$/g, "");
        const got = el.getAttribute(k) || "";
        if (op === "^=" ? !got.startsWith(v) : got !== v) return false;
      }
    } else {
      return false;
    }
  }
  return true;
}
function matchSelector(el, sel) {
  const parts = splitTopLevelCommas(sel);
  return parts.some((p) => {
    const tokens = p.trim().split(/\s+/);
    if (!tokens.length) return false;
    if (!matchSimple(el, tokens[tokens.length - 1])) return false;
    let cur = el.parentNode;
    for (let i = tokens.length - 2; i >= 0; i--) {
      const tok = tokens[i];
      if (tok === ">") {
        const prev = tokens[--i];
        if (!cur || !matchSimple(cur, prev)) return false;
        cur = cur.parentNode;
        continue;
      }
      while (cur && !matchSimple(cur, tok)) cur = cur.parentNode;
      if (!cur) return false;
      cur = cur.parentNode;
    }
    return true;
  });
}
function parseHtmlInto(parent, html) {
  parent.children = [];
  parent._textOnly = "";
  const src = String(html || "");
  const tokRe = /(<\/?[a-zA-Z][a-zA-Z0-9-]*(?:[^>"']|"[^"]*"|'[^']*')*\/?>)|([^<]+)/g;
  const stack = [parent];
  let m;
  while ((m = tokRe.exec(src))) {
    if (m[2] !== undefined) {
      const cur = stack[stack.length - 1];
      if (cur && cur.children.length === 0) cur._textOnly = (cur._textOnly || "") + decodeAttr(m[2]);
      continue;
    }
    const full = m[1];
    const hm = full.match(/^<(\/?)([a-zA-Z][a-zA-Z0-9-]*)([\s\S]*?)(\/?)>$/);
    if (!hm) continue;
    const isClose = hm[1] === "/";
    const tag = hm[2].toUpperCase();
    const attrStr = hm[3] || "";
    const isSelfClose = hm[4] === "/" || tag === "IMG" || tag === "INPUT" || tag === "BR" || tag === "HR" || tag === "PATH" || tag === "RECT" || tag === "CIRCLE";
    if (isClose) { if (stack.length > 1) stack.pop(); continue; }
    const child = makeEl(tag);
    const attrRe = /([a-zA-Z_:][a-zA-Z0-9_.:-]*)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+)))?/g;
    let am;
    while ((am = attrRe.exec(attrStr))) {
      child.setAttribute(am[1], decodeAttr(am[2] ?? am[3] ?? am[4] ?? ""));
    }
    const top = stack[stack.length - 1];
    top.appendChild(child);
    if (!isSelfClose) stack.push(child);
  }
}

const byId = new Map();
const getEl = (id) => {
  const clean = String(id || "").replace(/^#/, "");
  if (!byId.has(clean)) byId.set(clean, makeEl("DIV", clean));
  return byId.get(clean);
};
const superThread = getEl("super-thread");
const vCollie = getEl("v-collie");
const collieViewer = makeEl("DIV");
collieViewer.className = "viewer chatbg";
collieViewer.clientHeight = 760;
collieViewer.scrollHeight = 1200;
collieViewer.scrollTop = 0;
collieViewer.appendChild(superThread);
vCollie.appendChild(collieViewer);
const appRoot = getEl("app");
appRoot.appendChild(vCollie);
const openedCalls = [];

const sandbox = {
  console, Math, Date, JSON, RegExp, Map, Set, WeakMap, WeakSet, Array, Object, String, Number, Boolean, Promise, Error, TypeError, URL, URLSearchParams,
  encodeURIComponent, decodeURIComponent, parseInt, parseFloat, isFinite, isNaN,
  setTimeout: () => 1, clearTimeout() {}, setInterval: () => 1, clearInterval() {},
  requestAnimationFrame: (fn) => { fn(0); return 1; }, cancelAnimationFrame() {},
  queueMicrotask: (fn) => fn(),
  performance: { now: () => 1000 },
  innerWidth: 1440, innerHeight: 900,
  location: { href: "http://127.0.0.1:7788/", origin: "http://127.0.0.1:7788", pathname: "/", search: "", hash: "" },
  history: { replaceState() {}, pushState() {}, state: null },
  navigator: { userAgent: "test", language: "zh-CN", clipboard: { writeText: async () => {} } },
  localStorage: { _m: new Map(), getItem(k) { return this._m.has(k) ? this._m.get(k) : null; }, setItem(k, v) { this._m.set(k, String(v)); }, removeItem(k) { this._m.delete(k); } },
  sessionStorage: { _m: new Map(), getItem(k) { return this._m.has(k) ? this._m.get(k) : null; }, setItem(k, v) { this._m.set(k, String(v)); }, removeItem(k) { this._m.delete(k); } },
  matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
  ResizeObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  HTMLElement: class {},
  Node: { ELEMENT_NODE: 1, TEXT_NODE: 3 },
  CSS: { escape: (s) => String(s || ""), supports: () => false },
  getComputedStyle: () => ({ getPropertyValue: () => "" }),
  requestIdleCallback: (fn) => { fn({ didTimeout: false, timeRemaining: () => 50 }); return 1; },
  cancelIdleCallback() {},
  EventSource: class { addEventListener() {} close() {} },
  fetch: async () => ({ ok: true, status: 200, headers: { get: () => "application/json" }, json: async () => ({ ok: true }), text: async () => "{}" }),
  Event: class { constructor(type) { this.type = type; } },
  CustomEvent: class { constructor(type, opts) { this.type = type; this.detail = opts?.detail; } },
  dispatchEvent() {},
  addEventListener() {}, removeEventListener() {},
  document: {
    hidden: false,
    documentElement: makeEl("HTML"),
    body: makeEl("BODY"),
    activeElement: null,
    getElementById: (id) => getEl(id),
    querySelector: (sel) => sel.startsWith("#") ? getEl(sel.slice(1)) : superThread.querySelector(sel),
    querySelectorAll: (sel) => superThread.querySelectorAll(sel),
    createElement(tag) {
      const el = makeEl(tag);
      if (String(tag).toLowerCase() === "template") {
        el.content = makeEl("#FRAGMENT");
        Object.defineProperty(el, "innerHTML", {
          get() { return el._innerHTML; },
          set(v) { el._innerHTML = String(v || ""); parseHtmlInto(el.content, el._innerHTML); },
        });
      }
      return el;
    },
    createDocumentFragment() { return makeEl("#FRAGMENT"); },
    Event: class { constructor(type) { this.type = type; } },
  CustomEvent: class { constructor(type, opts) { this.type = type; this.detail = opts?.detail; } },
  dispatchEvent() {},
  addEventListener() {}, removeEventListener() {},
  },
  __openedCalls: openedCalls,
};
sandbox.window = sandbox;
sandbox.globalThis = sandbox;
sandbox.self = sandbox;

const ctx = vm.createContext(sandbox);
vm.runInContext(i18nSrc, ctx);
vm.runInContext(cacheSrc, ctx);

const hookIdx = appSrc.lastIndexOf("})();");
assert.ok(hookIdx > 0, "app.js IIFE closing found");
const instrumented = appSrc.slice(0, hookIdx) + [
  "  const __origOpenWorkerDrawer = openWorkerDrawer;",
  "  openWorkerDrawer = function(opts) {",
  "    globalThis.__openedCalls.push(opts);",
  "    return __origOpenWorkerDrawer(opts);",
  "  };",
  "  globalThis.__T = {",
  '    setSup: (s) => { sup = { router: { alive: true, status: "idle" }, entries: [], workers: [], ended_worker_index: [], pending: [], topics: [], ...s }; },',
  "    setState: (s) => { state = { ok: true, agents: [], shells: [], machines: [], ...s }; },",
  "    setView: (v) => { view = v; },",
  "    setLang: (l) => { window.CollieI18n?.setLang?.(l); },",
  "    renderSuper: (o) => renderSuper(o),",
  '    openWorkerFromLink: (a, ev) => openWorkerFromLink(a, ev, ""),',
  "  };",
  "})();",
].join("\n");
vm.runInContext(instrumented, ctx);

const T = sandbox.__T;
T.setView("collie");
T.setLang("zh");
T.setState({ agents: [] });

// Scenario 1: Single worker report (ended/hibernated), multi-worker summary, legacy re.worker fallback, and plain message.
T.setSup({
  workers: [
    { name: "wk-perf", label: "接口压测", kind: "codex", status: "done", ended: true, last_report: "## 原版报告\n\n| 指标 | 值 |\n|---|---|\n| P99 | 28ms |" },
    { name: "wk-notes", label: "发布说明", kind: "claude", status: "done", ended: true, last_report: "CHANGELOG 已完成" },
  ],
  ended_worker_index: [
    { name: "wk-legacy", label: "历史巡检", kind: "codex", status: "done", ended_at: 1766440600 },
  ],
  entries: [
    { id: "e1", role: "user", text: "帮忙跑下压测和发布说明", at: "2026-12-30T04:00:00Z" },
    {
      id: "e2", role: "collie", text: "接口压测已跑完，P99 降到 28ms。", at: "2026-12-30T04:02:00Z",
      re: { entry: "e1", worker: "wk-perf", who: "你", text: "帮忙跑下压测和发布说明" },
      report_workers: [{ name: "wk-perf", worker_id: "w_1", label: "接口压测" }],
    },
    {
      id: "e3", role: "collie", text: "两路结果汇总完成，可以直接发版。", at: "2026-12-30T04:03:00Z",
      report_workers: [
        { name: "wk-perf", label: "接口压测" },
        { name: "wk-notes", label: "发布说明" },
      ],
      options: ["直接发版", "先观望"],
    },
    {
      id: "e4", role: "collie", text: "旧数据兼容：只带 re.worker 没有 report_workers。", at: "2026-12-30T04:04:00Z",
      re: { entry: "e1", worker: "wk-legacy", who: "你", text: "帮忙跑下压测和发布说明" },
    },
    {
      id: "e5", role: "collie", text: "普通主对话回复，不涉及任何 worker。", at: "2026-12-30T04:05:00Z",
    },
  ],
});
T.renderSuper({ force: true });

// Check e2 (single worker shortcut: icon + label + chevron only, no "原版回复" visible text)
const msg2 = superThread.querySelector('.msg.assistant[data-id="e2"]');
assert.ok(msg2, "e2 rendered");
const rw2 = msg2.querySelectorAll(".msg-report-workers > a.msg-report-worker");
assert.equal(rw2.length, 1, "e2 has 1 source worker shortcut");
assert.equal(rw2[0].dataset.openWorker, "wk-perf");
assert.equal(rw2[0].getAttribute("href"), "#/w/wk-perf");
assert.equal(rw2[0].querySelector(".mrw-label").textContent, "接口压测");
assert.equal(rw2[0].querySelector(".mrw-hint"), null, "single shortcut omits verbose hint text");
assert.equal(rw2[0].textContent.trim(), "接口压测", "visible text is strictly the worker label");
assert.equal(rw2[0].getAttribute("aria-label"), "查看 接口压测 的原版回复", "aria-label keeps semantic description");

// Check e3 (multi-worker summary: side-by-side icons + labels without leading kicker, above decision options)
const msg3 = superThread.querySelector('.msg.assistant[data-id="e3"]');
const rwWrap3 = msg3.querySelector(".msg-report-workers");
assert.ok(rwWrap3, "e3 renders multi-worker container");
assert.equal(rwWrap3.querySelector(".mrw-kicker"), null, "multi-worker container omits leading kicker text");
const rw3 = rwWrap3.querySelectorAll("a.msg-report-worker");
assert.equal(rw3.length, 2, "e3 has 2 source worker shortcuts");
assert.equal(rw3[0].dataset.openWorker, "wk-perf");
assert.equal(rw3[1].dataset.openWorker, "wk-notes");
const kids3 = msg3.children;
const idxRw3 = kids3.findIndex((c) => c.classList.contains("msg-report-workers"));
const idxDec3 = kids3.findIndex((c) => c.classList.contains("decision-wrap") || c.classList.contains("reply-opts"));
const idxActs3 = kids3.findIndex((c) => c.classList.contains("msg-acts"));
assert.ok(idxRw3 > 0 && idxDec3 > idxRw3 && idxActs3 > idxDec3, "DOM order: prose -> .msg-report-workers -> decision -> .msg-acts");

// Check e4 (frontend consumes canonical report_workers only; legacy re.worker normalization happens on backend)
const msg4 = superThread.querySelector('.msg.assistant[data-id="e4"]');
assert.equal(msg4.querySelector(".msg-report-workers"), null, "frontend consumes canonical report_workers only (no dual-field fallback)");

// Check e5 (non-worker reply has zero extra elements)
const msg5 = superThread.querySelector('.msg.assistant[data-id="e5"]');
assert.equal(msg5.querySelector(".msg-report-workers"), null, "plain reply has zero .msg-report-workers elements");

// Check clicking shortcut opens worker drawer with anchorEntryId
let prevented = false;
const okClick = T.openWorkerFromLink(rw2[0], { button: 0, preventDefault() { prevented = true; } });
assert.equal(okClick, true, "openWorkerFromLink handles .msg-report-worker");
assert.equal(prevented, true, "link click prevents default hash navigation");
assert.equal(openedCalls.length, 1);
assert.equal(openedCalls[0].worker, "wk-perf");
assert.equal(openedCalls[0].anchorEntryId, "e2");

// Check in-place incremental patch preserves prose <p> node when worker label updates
const pBefore = msg2.querySelector("p");
T.setSup({
  workers: [
    { name: "wk-perf", label: "压测终版", kind: "codex", status: "done", ended: true },
    { name: "wk-notes", label: "发布说明", kind: "claude", status: "done", ended: true },
  ],
  entries: [
    { id: "e1", role: "user", text: "帮忙跑下压测和发布说明", at: "2026-12-30T04:00:00Z" },
    {
      id: "e2", role: "collie", text: "接口压测已跑完，P99 降到 28ms。", at: "2026-12-30T04:02:00Z",
      re: { entry: "e1", worker: "wk-perf", who: "你", text: "帮忙跑下压测和发布说明" },
      report_workers: [{ name: "wk-perf", worker_id: "w_1", label: "接口压测" }],
    },
  ],
});
T.renderSuper();
const msg2After = superThread.querySelector('.msg.assistant[data-id="e2"]');
assert.equal(msg2After.querySelector("p"), pBefore, "in-place report worker patch does not rebuild prose <p>");
assert.equal(msg2After.querySelector(".msg-report-worker .mrw-label").textContent, "压测终版");

// Check English i18n: visible label stays bare worker name while aria-label/title localize cleanly
T.setLang("en");
T.renderSuper({ force: true });
const enLink = superThread.querySelector('.msg.assistant[data-id="e2"] a.msg-report-worker');
assert.equal(enLink.textContent.trim(), "压测终版");
assert.equal(enLink.getAttribute("aria-label"), "Open original reply from 压测终版");

// Scenario 2: Live worker states on .msg-report-worker (never hardcode checkmark for non-done states).
T.setLang("zh");
T.setSup({
  workers: [
    { name: "wk-run", label: "构建检查", kind: "codex", status: "working", ended: false },
    { name: "wk-retry", label: "依赖拉取", kind: "codex", status: "retrying", ended: false },
    { name: "wk-blk", label: "发版确认", kind: "claude", status: "blocked", ended: false },
    { name: "wk-err", label: "单测执行", kind: "codex", status: "error", ended: false },
    { name: "wk-stop", label: "旧任务", kind: "codex", status: "done", ended: true, stopped: true },
    { name: "wk-done", label: "报告汇总", kind: "claude", status: "done", ended: true },
  ],
  entries: [
    {
      id: "s1", role: "collie", text: "各助手当前状态如下。", at: "2026-12-30T05:00:00Z",
      report_workers: [
        { name: "wk-run", label: "构建检查" },
        { name: "wk-retry", label: "依赖拉取" },
        { name: "wk-blk", label: "发版确认" },
        { name: "wk-err", label: "单测执行" },
        { name: "wk-stop", label: "旧任务" },
        { name: "wk-done", label: "报告汇总" },
      ],
    },
  ],
});
T.renderSuper({ force: true });
const s1 = superThread.querySelector('.msg.assistant[data-id="s1"]');
assert.ok(s1, "s1 rendered");
const pS1 = s1.querySelector("p");

const rwRun = s1.querySelector('a.msg-report-worker[data-open-worker="wk-run"]');
assert.ok(rwRun.classList.contains("state-running"), "working maps to state-running");
assert.equal(rwRun.querySelector(".mrw-ico"), null, "working MUST NOT draw static checkmark");
assert.ok(rwRun.querySelector(".wk-ind .dl-spin"), "working renders spinner indicator");
assert.equal(rwRun.querySelector(".dl-state").textContent, "进行中");

const rwRetry = s1.querySelector('a.msg-report-worker[data-open-worker="wk-retry"]');
assert.ok(rwRetry.classList.contains("state-retrying"), "retrying maps to state-retrying");
assert.equal(rwRetry.querySelector(".mrw-ico"), null, "retrying MUST NOT draw static checkmark");
assert.ok(rwRetry.querySelector(".wk-ind .dl-spin.is-attn"), "retrying renders attention spinner");
assert.equal(rwRetry.querySelector(".dl-state").textContent, "重试中");

const rwBlk = s1.querySelector('a.msg-report-worker[data-open-worker="wk-blk"]');
assert.ok(rwBlk.classList.contains("state-blocked"), "blocked maps to state-blocked");
assert.equal(rwBlk.querySelector(".mrw-ico"), null, "blocked MUST NOT draw static checkmark");
assert.ok(rwBlk.querySelector(".wk-ind .dl-dot.is-attn"), "blocked renders attention dot");
assert.equal(rwBlk.querySelector(".dl-state").textContent, "待查看");

const rwErr = s1.querySelector('a.msg-report-worker[data-open-worker="wk-err"]');
assert.ok(rwErr.classList.contains("state-error"), "error maps to state-error");
assert.equal(rwErr.querySelector(".mrw-ico"), null, "error MUST NOT draw static checkmark");
assert.ok(rwErr.querySelector(".wk-ind .dl-dot.is-danger"), "error renders danger dot");
assert.equal(rwErr.querySelector(".dl-state").textContent, "出错");

const rwStop = s1.querySelector('a.msg-report-worker[data-open-worker="wk-stop"]');
assert.ok(rwStop.classList.contains("state-stopped"), "stopped maps to state-stopped");
assert.equal(rwStop.querySelector(".mrw-ico"), null, "stopped MUST NOT draw static checkmark");
assert.ok(rwStop.querySelector(".wk-ind .dl-dot.is-stopped"), "stopped renders stopped dot");
assert.equal(rwStop.querySelector(".dl-state").textContent, "已中止");

const rwDone = s1.querySelector('a.msg-report-worker[data-open-worker="wk-done"]');
assert.equal(rwDone.classList.contains("state-running"), false, "done has no active state class");
assert.ok(rwDone.querySelector("svg.mrw-ico"), "done draws static checkmark");
assert.equal(rwDone.querySelector(".dl-state"), null, "done stays bare icon+label+chev");

// Scenario 3: SSE transition working -> done updates in-place without rebuilding prose <p>.
T.setSup({
  workers: [
    { name: "wk-run", label: "构建检查", kind: "codex", status: "done", ended: true },
    { name: "wk-retry", label: "依赖拉取", kind: "codex", status: "retrying", ended: false },
    { name: "wk-blk", label: "发版确认", kind: "claude", status: "blocked", ended: false },
    { name: "wk-err", label: "单测执行", kind: "codex", status: "error", ended: false },
    { name: "wk-stop", label: "旧任务", kind: "codex", status: "done", ended: true, stopped: true },
    { name: "wk-done", label: "报告汇总", kind: "claude", status: "done", ended: true },
  ],
  entries: [
    {
      id: "s1", role: "collie", text: "各助手当前状态如下。", at: "2026-12-30T05:00:00Z",
      report_workers: [
        { name: "wk-run", label: "构建检查" },
        { name: "wk-retry", label: "依赖拉取" },
        { name: "wk-blk", label: "发版确认" },
        { name: "wk-err", label: "单测执行" },
        { name: "wk-stop", label: "旧任务" },
        { name: "wk-done", label: "报告汇总" },
      ],
    },
  ],
});
T.renderSuper();
const s1After = superThread.querySelector('.msg.assistant[data-id="s1"]');
assert.equal(s1After.querySelector("p"), pS1, "SSE working->done patch preserves prose <p>");
const rwRunAfter = s1After.querySelector('a.msg-report-worker[data-open-worker="wk-run"]');
assert.ok(rwRunAfter.querySelector("svg.mrw-ico"), "working->done swaps spinner to checkmark");
assert.equal(rwRunAfter.querySelector(".dl-spin"), null, "working->done removes spinner");
assert.equal(rwRunAfter.querySelector(".dl-state"), null, "working->done removes inline state label");

// Scenario 4: Cross-topic adjacent spawn dispatch row dedup.
// Spawn event is on topic A, immediately following Collie reply is on topic B and references both wk-cross and wk-other.
// wk-cross should be deduplicated (dispatch row right above already represents it), while wk-other stays visible.
// After an intervening user message, referencing wk-cross again still renders normally.
T.setSup({
  workers: [
    { name: "wk-cross", label: "前端修复", kind: "codex", status: "working", ended: false, topic: "前端修复" },
    { name: "wk-other", label: "后台巡检", kind: "claude", status: "done", ended: true, topic: "日常巡检" },
  ],
  entries: [
    { id: "uA", role: "user", text: "帮忙修一下按钮状态", at: "2026-12-30T06:00:00Z", topic: "前端修复" },
    { id: "spA", role: "event", tone: "spawn", ref: "wk-cross", text: "派出 wk-cross", at: "2026-12-30T06:00:10Z", topic: "前端修复" },
    {
      id: "cB", role: "collie", text: "已切独立 worktree 推进，顺便附上巡检结果。", at: "2026-12-30T06:00:20Z", topic: "进度同步",
      report_workers: [
        { name: "wk-cross", label: "前端修复" },
        { name: "wk-other", label: "后台巡检" },
      ],
    },
    { id: "u2", role: "user", text: "进度怎么样？", at: "2026-12-30T06:01:00Z", topic: "进度同步" },
    {
      id: "cLater", role: "collie", text: "前端修复还在跑。", at: "2026-12-30T06:01:10Z", topic: "进度同步",
      report_workers: [{ name: "wk-cross", label: "前端修复" }],
    },
  ],
});
T.renderSuper({ force: true });
const spEl = superThread.querySelector('.event.is-dispatch[data-id="spA"]');
const cB = superThread.querySelector('.msg.assistant[data-id="cB"]');
assert.ok(spEl, "cross-topic spawn event row remains visible");
assert.ok(cB, "cB rendered");
assert.equal(cB.querySelector('a.msg-report-worker[data-open-worker="wk-cross"]'), null, "cross-topic adjacent spawn dedups duplicate report_worker row");
assert.ok(cB.querySelector('a.msg-report-worker[data-open-worker="wk-other"]'), "non-duplicate report_worker in same reply still renders");
const cLater = superThread.querySelector('.msg.assistant[data-id="cLater"]');
const cLaterCross = cLater.querySelector('a.msg-report-worker[data-open-worker="wk-cross"]');
assert.ok(cLaterCross, "non-adjacent reference after intervening messages still renders");
assert.ok(cLaterCross.querySelector(".wk-ind .dl-spin"), "non-adjacent live worker still shows live spinner");
assert.equal(cLaterCross.querySelector(".mrw-ico"), null, "non-adjacent live worker does not show checkmark");

console.log("OK: trimmed source worker report shortcuts verified (live states, SSE working->done patch, cross-topic adjacent dedup, single/multi, canonical report_workers only, plain-zero, click-to-drawer, in-place patch, ZH+EN)");
`

	out, err := runNodeScript(t, ".", script, appJSPath, appCSSPath, workerJSPath)
	if err != nil {
		t.Fatalf("report worker link test failed: %v\n%s", err, string(out))
	}
	t.Logf("%s", string(out))
}
