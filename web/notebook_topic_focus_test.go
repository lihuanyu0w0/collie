package web

import (
	"os"
	"path/filepath"
	"testing"
)

// TestNotebookTopicFocusContractsAndRuntime verifies Plan 1 (Topic-view
// Notebook current-topic hoist & in-place active worker expansion + quiet
// compact remaining topics + lower-zone artifact/timer linkage + zero residual
// state on exit) across both web/ and docs/demo/ bundles.
func TestNotebookTopicFocusContractsAndRuntime(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	appJSPath := filepath.Join(tmpDir, "app.js")
	appCSSPath := filepath.Join(tmpDir, "app.css")
	if err := os.WriteFile(appJSPath, AppJS(), 0o600); err != nil {
		t.Fatalf("write app.js: %v", err)
	}
	if err := os.WriteFile(appCSSPath, AppCSS(), 0o600); err != nil {
		t.Fatalf("write app.css: %v", err)
	}

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const webJS = fs.readFileSync(process.argv[1], "utf8");
const webCSS = fs.readFileSync(process.argv[2], "utf8");
const i18nSrc = fs.readFileSync(path.join(process.cwd(), "i18n.js"), "utf8");
const cacheSrc = fs.readFileSync(path.join(process.cwd(), "cache.js"), "utf8");
const demoJS = fs.readFileSync(path.join(process.cwd(), "..", "docs", "demo", "app.js"), "utf8");
const demoCSS = fs.readFileSync(path.join(process.cwd(), "..", "docs", "demo", "app.css"), "utf8");

// 1. CSS & i18n frameless 1px aesthetic + sync contracts
for (const [label, css] of [["web/app.css", webCSS], ["docs/demo/app.css", demoCSS]]) {
  assert.ok(css.includes(".th-card.is-topic-focused > .th-row-wrap.is-active::before"), label + ": focused topic uses subtle 2px left accent bar");
  assert.ok(css.includes(".th-wk-list::before"), label + ": expanded worker list uses 1px vertical guide rail");
  assert.ok(css.includes(".th-wk-sub.is-exp"), label + ": expanded worker row rule present");
  assert.ok(css.includes(".th-wk-toggle"), label + ": overflow worker toggle rule present");
  assert.ok(css.includes(".np-cur-tag"), label + ": subtle current-topic inline tag rule present");
  assert.ok(css.includes(".np-file.is-cur::before, .np-timer-btn.is-cur::before"), label + ": matched artifacts and timers share 2px left bar");
  const wkListRule = (css.match(/\.th-wk-list\s*\{([^}]*)\}/) || [])[1] || "";
  assert.ok(wkListRule && !wkListRule.includes("border:") && !wkListRule.includes("box-shadow") && !wkListRule.includes("background"), label + ": .th-wk-list stays frameless with zero card box chrome");
  const curTagRule = (css.match(/\.np-cur-tag\s*\{([^}]*)\}/) || [])[1] || "";
  assert.ok(curTagRule && !curTagRule.includes("border") && !curTagRule.includes("background"), label + ": .np-cur-tag stays pure typographic label with zero badge box");
  assert.ok(css.includes(".notepane .th-wk-sub.is-exp") && css.includes("min-block-size: 30px"), label + ": narrow/mobile drawer enforces touch-friendly row height");
  assert.ok(css.includes(".notepane .th-wk-dot") || css.includes(".th-wk-dot, .th-wk-toggle"), label + ": prefers-reduced-motion covers worker dot and toggle");
}
for (const key of ["notes.expandMoreWorkers", "notes.collapseMoreWorkers", "notes.thisTopicTag"]) {
  assert.ok(i18nSrc.includes('"' + key + '"'), "web/i18n.js missing key " + key);
}
const emojiRe = /[\u{1F300}-\u{1FAFF}\u{2600}-\u{26FF}\u{2700}-\u{27BF}]/u;
for (const rel of ["js/16-notebook.js", "js/17a-notebook-threads.js", "css/03-responsive-views-pickers.css", "css/05-notebook-sidecard.css"]) {
  assert.equal(emojiRe.test(fs.readFileSync(path.join(process.cwd(), rel), "utf8")), false, rel + " must contain zero colored emoji");
}

// 2. Runtime VM suite against both web/app.js and docs/demo/app.js
async function runRuntimeSuite(label, appSrc) {
  function makeClassList(el) {
    const set = new Set();
    const sync = () => { el._className = [...set].join(" "); };
    return {
      _setFromString(s) { set.clear(); for (const c of String(s || "").trim().split(/\s+/)) if (c) set.add(c); sync(); },
      add: (...cs) => { for (const c of cs) if (c) set.add(c); sync(); },
      remove: (...cs) => { for (const c of cs) if (c) set.delete(c); sync(); },
      toggle: (c, f) => { const on = f === undefined ? !set.has(c) : !!f; if (on) set.add(c); else set.delete(c); sync(); return on; },
      contains: (c) => set.has(c),
      toString: () => [...set].join(" "),
    };
  }
  function makeEl(id = "", tag = "DIV") {
    const listeners = new Map(), attrs = new Map(), styles = new Map(), subBySel = new Map();
    const el = {
      id, tagName: tag, hidden: false, _className: "", _html: "", textContent: "", value: "",
      placeholder: "", checked: false, disabled: false, open: false, inert: false, tabIndex: 0,
      scrollTop: 0, scrollHeight: 420, clientHeight: 420, clientWidth: 256, offsetWidth: 256, offsetHeight: 40,
      isConnected: true, offsetParent: {}, dataset: {}, children: [],
      style: {
        transform: "", opacity: "", transition: "", height: "",
        setProperty(k, v) { styles.set(k, String(v)); },
        removeProperty(k) { styles.delete(k); },
        getPropertyValue(k) { return styles.get(k) || ""; },
      },
      setAttribute(k, v) {
        attrs.set(k, String(v));
        if (k === "class") el.classList._setFromString(v);
        if (k.startsWith("data-")) el.dataset[k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase())] = String(v);
      },
      getAttribute: (k) => (attrs.has(k) ? attrs.get(k) : null),
      hasAttribute: (k) => attrs.has(k),
      removeAttribute: (k) => attrs.delete(k),
      addEventListener(t, fn) { if (!listeners.has(t)) listeners.set(t, []); listeners.get(t).push(fn); },
      removeEventListener(t, fn) { const l = listeners.get(t); if (l) { const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); } },
      dispatchEvent(ev) {
        const e = { defaultPrevented: false, stopped: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() { this.stopped = true; }, target: this, currentTarget: this, ...ev };
        for (const fn of [...(listeners.get(e.type) || [])]) fn(e);
        return e;
      },
      matches(sel) {
        for (const part of String(sel || "").split(",").map((s) => s.trim()).filter(Boolean)) {
          if (part === "[data-th-worker]" && Object.prototype.hasOwnProperty.call(this.dataset, "thWorker")) return true;
          if (part === "[data-th-wk-more]" && Object.prototype.hasOwnProperty.call(this.dataset, "thWkMore")) return true;
          if (part === "[data-th-pick]" && Object.prototype.hasOwnProperty.call(this.dataset, "thPick")) return true;
          if (part.startsWith(".") && this.classList.contains(part.slice(1))) return true;
        }
        return false;
      },
      closest(sel) { let c = this; while (c) { if (c.matches?.(sel)) return c; c = c.parentNode || null; } return null; },
      contains(n) { if (!n) return false; if (n === this) return true; return this.children.some((c) => c.contains?.(n)); },
      append(...cs) { for (const c of cs) this.appendChild(c); },
      appendChild(c) { if (c && typeof c === "object") { c.parentNode = this; this.children.push(c); } return c; },
      removeChild(c) { const i = this.children.indexOf(c); if (i >= 0) this.children.splice(i, 1); if (c) c.parentNode = null; return c; },
      remove() { this.parentNode?.removeChild?.(this); },
      focus() {}, blur() {}, select() {}, scrollTo() {}, scrollIntoView() {},
      querySelector(sel) {
        const m = String(sel || "").match(/^#([a-zA-Z0-9_-]+)$/);
        if (m) return getEl(m[1]);
        if (sel === ".super-body" || sel === "#v-collie .super-body") return superBody;
        if (!subBySel.has(sel)) subBySel.set(sel, makeEl("", "DIV"));
        return subBySel.get(sel);
      },
      querySelectorAll: () => [],
      getBoundingClientRect: () => ({ top: 0, left: 0, right: 256, bottom: 400, width: 256, height: 400 }),
      getAnimations: () => [],
      get parentElement() { return this.parentNode || null; },
    };
    Object.defineProperty(el, "parentNode", { value: null, writable: true, enumerable: false, configurable: true });
    el.classList = makeClassList(el);
    Object.defineProperty(el, "className", { get: () => el._className, set: (v) => el.classList._setFromString(v) });
    Object.defineProperty(el, "innerHTML", { get: () => el._html, set: (v) => { el._html = String(v || ""); } });
    return el;
  }

  const byId = new Map();
  const getEl = (id, tag = "DIV") => { if (!byId.has(id)) byId.set(id, makeEl(id, tag)); return byId.get(id); };
  const appEl = getEl("app"), vCollie = getEl("v-collie", "SECTION");
  const superBody = makeEl("super-body", "DIV"); superBody.className = "super-body";
  const superThread = getEl("super-thread", "DIV"); superBody.appendChild(superThread); vCollie.appendChild(superBody);
  const notesPane = getEl("notes-pane", "ASIDE");
  const thPopList = getEl("collie-threads-list", "DIV");
  const filesList = getEl("np-files-list", "UL");
  const timersList = getEl("np-timers-list", "UL");
  notesPane.append(thPopList, filesList, timersList);
  vCollie.appendChild(notesPane);
  appEl.appendChild(vCollie);

  for (const id of [
    "sidebar", "main", "side-list", "super-empty", "super-pending", "super-composer", "super-input",
    "super-jump", "super-search", "super-search-in", "super-search-list", "toasts", "open-notes-btn",
    "open-notes-dot", "collie-threads-dot", "np-threads-cnt", "np-threads-more", "np-pins-cnt", "np-pins-more",
    "np-body", "np-ref", "np-sec-tasks", "np-sec-plans", "np-sec-files", "np-sec-timers",
    "np-plans-count", "np-plans-more", "np-plans-list", "np-plans-tree", "np-plans-groups", "np-plans-foot",
    "np-files-count", "np-files-more", "np-timers-count", "np-timers-more", "np-exp-btn", "np-date", "np-head",
    "np-tabs", "np-tab-threads", "np-tab-pins", "np-panel-threads", "np-panel-pins", "np-pins-list",
    "topic-crumb", "tsb-mob-back", "tsb-title", "tsb-rename-form", "tsb-title-input", "tsb-rename-err",
    "tsb-more-btn", "tsb-more-menu", "tsb-more-list", "tsb-act-pin", "tsb-act-rename", "tsb-act-sep",
    "tsb-act-close", "tsb-exit-btn", "pending-wrap", "pending-bar", "pending-list", "worker-drawer", "file-view",
  ]) getEl(id);

  const docSubBySel = new Map();
  const doc = {
    documentElement: makeEl("html", "HTML"), body: makeEl("body", "BODY"),
    hidden: false, visibilityState: "visible", activeElement: null,
    createElement: (t) => makeEl("", String(t || "DIV").toUpperCase()),
    createTextNode: (t) => ({ nodeType: 3, textContent: String(t || "") }),
    createDocumentFragment: () => makeEl("", "#FRAGMENT"),
    getElementById: (id) => getEl(id),
    querySelector(sel) {
      if (sel === "#v-collie .super-body" || sel === ".super-body") return superBody;
      if (sel === "dialog[open]" || String(sel || "").includes(":focus")) return null;
      const m = String(sel || "").match(/^#([a-zA-Z0-9_-]+)$/);
      if (m) return getEl(m[1]);
      if (!docSubBySel.has(sel)) docSubBySel.set(sel, makeEl("", "DIV"));
      return docSubBySel.get(sel);
    },
    querySelectorAll: () => [],
    addEventListener() {}, removeEventListener() {},
  };

  const storeMap = new Map();
  let mockWidth = 1440;
  const loc = { hash: "#/collie", pathname: "/", search: "", origin: "http://127.0.0.1:18080", href: "http://127.0.0.1:18080/#/collie" };
  const sandbox = {
    console, Math, Date, JSON, Set, Map, WeakMap, WeakSet, RegExp, Error, TypeError, Promise, Number, String, Boolean, Array, Object, Symbol,
    URL, URLSearchParams, encodeURIComponent, decodeURIComponent, parseInt, parseFloat, isNaN, isFinite, queueMicrotask,
    setTimeout: () => 1, clearTimeout: () => {}, setInterval: () => 1, clearInterval: () => {},
    requestAnimationFrame: (fn) => { fn(Date.now()); return 1; }, cancelAnimationFrame: () => {},
    performance: { now: () => Date.now() },
    CSS: { escape: (s) => String(s), supports: () => false },
    document: doc, location: loc,
    history: { replaceState(_s, _t, u) { const i = String(u || "").indexOf("#"); loc.hash = i >= 0 ? String(u).slice(i) : ""; }, pushState() {} },
    navigator: { userAgent: "Mozilla/5.0", language: "zh-CN", languages: ["zh-CN"] },
    localStorage: { getItem: (k) => (storeMap.has(k) ? storeMap.get(k) : null), setItem: (k, v) => storeMap.set(k, String(v)), removeItem: (k) => storeMap.delete(k) },
    sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    matchMedia: (q) => ({ matches: q.includes("min-width: 1280px") ? mockWidth >= 1280 : (q.includes("hover: hover") || q.includes("pointer: fine")), addEventListener() {}, removeEventListener() {} }),
    ResizeObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    EventSource: class { addEventListener() {} close() {} },
    HTMLElement: class {},
    getComputedStyle: () => ({ getPropertyValue: () => "" }),
    Event: class { constructor(t) { this.type = t; } },
    CustomEvent: class { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
    addEventListener() {}, removeEventListener() {}, dispatchEvent: () => true,
    fetch: async () => ({ ok: true, status: 200, text: async () => JSON.stringify({ ok: true, agents: [], shells: [], machines: [], dirs: [], entries: [], topics: [], threads: [], workers: [] }) }),
  };
  Object.defineProperty(sandbox, "innerWidth", { get: () => mockWidth });
  Object.defineProperty(sandbox, "innerHeight", { get: () => 900 });
  sandbox.window = sandbox; sandbox.self = sandbox; sandbox.globalThis = sandbox;

  const ctx = vm.createContext(sandbox);
  vm.runInContext(i18nSrc, ctx);
  vm.runInContext(cacheSrc, ctx);

  const openedWorkers = [];
  const bootMarker = "  boot();\n})();";
  assert.ok(appSrc.includes(bootMarker), label + ": expected boot() tail");
  const hook = [
    "  openWorkerDrawer = (opts) => { globalThis.__openedWorkers.push(opts); };",
    "  globalThis.__T = {",
    "    getState: () => ({ activeThreadRoot, wkExpRoot: _nbWkExpRoot }),",
    "    setup: ({ supData, stateData, nbData }) => {",
    "      booted = true; cachePreAuth = false; view = 'collie'; notesOpen = true;",
    "      localState = Object.assign({ agents: [], shells: [], workspaces: [], panes: [], ok: true }, stateData || {});",
    "      state = mergedState();",
    "      sup = normSup(supData);",
    "      notebookData = nbData; _nbLoadSettled = true;",
    "      _topicInfoCache = _topicRenderKeyCache = null;",
    "      invalidateCollieThreadsMenu();",
    "      _lastNotebookRenderKey = '';",
    "      renderNotebook({ noMorph: true });",
    "      renderCollieThreadsMenu();",
    "    },",
    "    enterTopicFilter, exitTopicFilter, renderCollieThreadsMenu, renderNotebook,",
    "  };",
    "})();",
  ].join("\n");
  sandbox.__openedWorkers = openedWorkers;
  vm.runInContext(appSrc.replace(bootMarker, hook), ctx, { filename: label });
  const T = sandbox.__T;
  sandbox.CollieI18n.setLang("zh");

  const now = Date.now();
  const minAgo = (m) => new Date(now - m * 60000).toISOString();
  const minLater = (m) => new Date(now + m * 60000).toISOString();
  const waitRunA = minLater(25);
  const waitRunGlobal = minLater(10);

  const baseData = {
    stateData: {
      agents: [
        { pane_id: "p1", name: "wk-alpha-1", kind: "codex", status: "working", is_agent: true, created_at: minAgo(4), todo: { done: 1, step: 2, total: 5, current: "Run parser benchmark" } },
        { pane_id: "p2", name: "wk-alpha-2", kind: "codex", status: "blocked", is_agent: true, created_at: minAgo(9) },
        { pane_id: "p3", name: "wk-alpha-3", kind: "codex", status: "working", is_agent: true, created_at: minAgo(12) },
        { pane_id: "p4", name: "wk-alpha-4", kind: "codex", status: "working", is_agent: true, created_at: minAgo(2) },
        { pane_id: "p5", name: "wk-other-1", kind: "codex", status: "working", is_agent: true, created_at: minAgo(7) },
      ],
    },
    supData: {
      router: { status: "idle", alive: true },
      last_read_entry_id: "e1",
      pinned_topics: ["顶置规划"],
      waiting_timers: [{ topic: "渲染引擎压测", next_run: waitRunA }],
      workers: [
        { name: "wk-alpha-1", label: "索引构建压测", kind: "codex", status: "working", pane_id: "p1", topic: "渲染引擎压测", created_at: minAgo(4) },
        { name: "wk-alpha-2", label: "线上配置核对", kind: "codex", status: "blocked", pane_id: "p2", topic: "渲染引擎压测", created_at: minAgo(9) },
        { name: "wk-alpha-3", label: "内存泄漏采样", kind: "codex", status: "working", pane_id: "p3", topic: "渲染引擎压测", created_at: minAgo(12) },
        { name: "wk-alpha-4", label: "前端首屏对账", kind: "codex", status: "working", pane_id: "p4", topic: "渲染引擎压测", created_at: minAgo(2) },
        { name: "wk-other-1", label: "顶置巡检任务", kind: "codex", status: "working", pane_id: "p5", topic: "顶置规划", created_at: minAgo(7) },
      ],
      pending: [
        { id: "e31", topic: "发版拍板", summary: "确认是否今晚发布", kind: "opt", at: minAgo(3) },
      ],
      entries: [
        { id: "e1", role: "user", text: "顶置规划开始", topic: "顶置规划", at: minAgo(20) },
        { id: "e2", role: "collie", text: "顶置规划进展", topic: "顶置规划", re: { entry: "e1" }, at: minAgo(15) },
        { id: "e10", role: "user", text: "跑渲染引擎压测", topic: "渲染引擎压测", at: minAgo(14) },
        { id: "e11", role: "collie", text: "已派出 4 路并发", topic: "渲染引擎压测", re: { entry: "e10" }, at: minAgo(10) },
        { id: "e20", role: "user", text: "简短备忘问题", topic: "短话题零任务", at: minAgo(8) },
        { id: "e21", role: "collie", text: "收到，记录完毕", topic: "短话题零任务", re: { entry: "e20" }, at: minAgo(6) },
        { id: "e30", role: "user", text: "请确认发版时间", topic: "发版拍板", at: minAgo(5) },
        { id: "e31", role: "collie", text: "请选择发布窗口", topic: "发版拍板", re: { entry: "e30" }, options: ["今晚", "明早"], at: minAgo(3) },
      ],
      topics: [
        { root_id: "e1", latest_id: "e2", latest_at: minAgo(15), topic: "顶置规划", title: "顶置规划", total_count: 2, entry_ids: ["e1", "e2"], pinned: true, workers: ["wk-other-1"], active_workers: ["wk-other-1"] },
        { root_id: "e30", latest_id: "e31", latest_at: minAgo(3), topic: "发版拍板", title: "发版拍板", total_count: 2, entry_ids: ["e30", "e31"], pending_ids: ["e31"], pending_kind: "opt", focus_id: "e31", preview: "请选择发布窗口" },
        { root_id: "e10", latest_id: "e11", latest_at: minAgo(10), topic: "渲染引擎压测", title: "渲染引擎压测", total_count: 2, entry_ids: ["e10", "e11"], workers: ["wk-alpha-1", "wk-alpha-2", "wk-alpha-3", "wk-alpha-4"], active_workers: ["wk-alpha-1", "wk-alpha-2", "wk-alpha-3", "wk-alpha-4"], has_waiting_timer: true, waiting_timer_next_run: waitRunA, progress: { task_id: "t-render", done: 2, doing: 1, total: 4, current: "并发回归压测" } },
        { root_id: "e20", latest_id: "e21", latest_at: minAgo(6), latest_role: "collie", topic: "短话题零任务", title: "短话题零任务", total_count: 2, entry_ids: ["e20", "e21"], unread: true },
      ],
    },
    nbData: {
      date: "2026-12-24",
      tasks: [],
      plans: [{ id: "p1", title: "稳定性目标", status: "doing", state: "doing" }],
      artifacts: [
        { path: "~/reports/global-1.md", name: "global-1.md", title: "全局巡检报告", ext: "md", topic: "顶置规划", root_id: "e1", at: minAgo(1) },
        { path: "~/reports/global-2.md", name: "global-2.md", title: "发版清单", ext: "md", topic: "发版拍板", root_id: "e30", at: minAgo(2) },
        { path: "~/reports/bench-a.html", name: "bench-a.html", title: "渲染压测对比图", ext: "html", topic: "渲染引擎压测", root_id: "e10", at: minAgo(5) },
      ],
      timers: [
        { id: "tm-global", spec: "daily 09:00", text: "每日晨报汇总", next_run: waitRunGlobal },
        { id: "tm-topic-a", spec: "in 25m", text: "复查渲染压测结果", next_run: waitRunA },
        { id: "tm-target-a", spec: "every 30m", text: "巡检索引构建 worker", next_run: minLater(30), target: "wk-alpha-1" },
      ],
    },
  };

  T.setup(baseData);

  // ── Case 1: Main chat keeps original global overview ──
  assert.equal(thPopList.classList.contains("is-topic-focused"), false, label + ": main chat must not set .is-topic-focused");
  const mainHtml = thPopList.innerHTML;
  const mainPicks = [...mainHtml.matchAll(/data-th-pick="([^"]+)"/g)].map((m) => m[1]);
  assert.deepEqual(mainPicks, ["e1", "e30", "e20", "e10"], label + ": main chat preserves pinned > pending > unread > running order");
  assert.ok(!mainHtml.includes('class="th-wk-list"'), label + ": main chat must not render expanded .th-wk-list");
  assert.ok(mainHtml.includes('>+3<'), label + ": main chat keeps compact +3 summary for 4-worker topic");
  const mainFilesOrder = [...filesList.innerHTML.matchAll(/data-np-file="([^"]+)"/g)].map((m) => m[1]);
  assert.deepEqual(mainFilesOrder, ["~/reports/global-1.md", "~/reports/global-2.md", "~/reports/bench-a.html"], label + ": main chat keeps global artifact order");
  assert.ok(!filesList.innerHTML.includes("np-cur-tag") && !timersList.innerHTML.includes("np-cur-tag"), label + ": main chat shows zero current-topic tags");
  const mainTimersOrder = [...timersList.innerHTML.matchAll(/data-np-timer="([^"]+)"/g)].map((m) => m[1]);
  assert.deepEqual(mainTimersOrder, ["tm-global", "tm-topic-a", "tm-target-a"], label + ": main chat keeps global timer order");

  // ── Case 2: Enter 4-worker topic (e10) -> hoisted to #1, expands ALL 4 workers, blocked first, hints visible ──
  T.enterTopicFilter("e10", "", "e11", { defaultBottom: true, immediate: true });
  assert.equal(thPopList.classList.contains("is-topic-focused"), true, label + ": entering topic sets .is-topic-focused");
  const fHtml = thPopList.innerHTML;
  const fPicks = [...fHtml.matchAll(/data-th-pick="([^"]+)"/g)].map((m) => m[1]);
  assert.equal(fPicks[0], "e10", label + ": active topic e10 hoisted to first position ahead of pinned e1 & pending e30");
  assert.deepEqual(fPicks, ["e10", "e1", "e30", "e20"], label + ": remaining topics stay in original priority order below focused topic");
  assert.ok(fHtml.includes('class="th-card is-topic-focused'), label + ": focused card carries .is-topic-focused");
  assert.ok(fHtml.includes('<ul class="th-wk-list" role="list">'), label + ": focused topic renders semantic expanded .th-wk-list");
  const expandedWorkers = [...fHtml.matchAll(/data-th-worker="([^"]+)"/g)].map((m) => m[1]);
  assert.deepEqual(expandedWorkers, ["wk-alpha-2", "wk-alpha-1", "wk-alpha-3", "wk-alpha-4"], label + ": expands ALL 4 workers with blocked worker first and excludes unfocused topic worker wk-other-1");
  assert.ok(!fHtml.includes('data-th-wk-more='), label + ": <= 6 workers must NOT show overflow toggle");
  assert.ok(fHtml.includes("等你确认") && fHtml.includes("2/5 · 4m") && fHtml.includes("12m"), label + ": expanded worker rows show blocked status, step ratio, and elapsed hints");

  // Remaining topics below stay compact with 待拍板 / 未读 clearly visible
  const afterFocusedIdx = fHtml.indexOf('class="np-th-calm-sep"');
  assert.ok(afterFocusedIdx > 0, label + ": 1px divider separates focused topic from remaining topics");
  const restHtml = fHtml.slice(afterFocusedIdx);
  assert.ok(restHtml.includes("待拍板") && restHtml.includes("未读"), label + ": remaining topics preserve 待拍板 and 未读 cues");
  assert.ok(!restHtml.includes("th-wk-sub") && !restHtml.includes("th-wk-list"), label + ": remaining topics stay single-line compact without worker sub-rows");

  // Lower-zone light linkage: e10 artifacts & timers hoist to top with .is-cur + 本话题
  const fFilesOrder = [...filesList.innerHTML.matchAll(/data-np-file="([^"]+)"/g)].map((m) => m[1]);
  assert.equal(fFilesOrder[0], "~/reports/bench-a.html", label + ": current-topic artifact hoists to top of Recent artifacts");
  assert.ok(filesList.innerHTML.includes('class="np-file is-cur" data-np-file="~/reports/bench-a.html"') && filesList.innerHTML.includes('<span class="np-cur-tag">本话题</span>'), label + ": matched artifact gets .is-cur and subtle 本话题 tag");
  const fTimersOrder = [...timersList.innerHTML.matchAll(/data-np-timer="([^"]+)"/g)].map((m) => m[1]);
  assert.deepEqual(fTimersOrder.slice(0, 2), ["tm-topic-a", "tm-target-a"], label + ": waiting_timer and topic-worker target timers hoist to top of Timers");
  assert.ok(timersList.innerHTML.includes('class="np-timer np-timer-btn is-cur" data-np-timer="tm-topic-a"') && timersList.innerHTML.includes('class="np-timer np-timer-btn is-cur" data-np-timer="tm-target-a"'), label + ": matched timers get .is-cur");

  // ── Case 3: Click expanded worker row -> opens read-only Worker drawer, does NOT exit topic ──
  openedWorkers.length = 0;
  const wkBtn = makeEl("", "BUTTON");
  wkBtn.dataset.thWorker = "wk-alpha-3";
  wkBtn.dataset.npTitle = "渲染引擎压测";
  thPopList.appendChild(wkBtn);
  const wkEv = thPopList.dispatchEvent({ type: "click", target: wkBtn });
  assert.equal(wkEv.defaultPrevented, true, label + ": clicking expanded worker calls preventDefault");
  assert.equal(wkEv.stopped, true, label + ": clicking expanded worker stops propagation");
  assert.equal(openedWorkers.length, 1, label + ": clicking expanded worker opens read-only Worker drawer");
  assert.equal(openedWorkers[0].worker, "wk-alpha-3", label + ": opens exact clicked worker");
  assert.equal(T.getState().activeThreadRoot, "e10", label + ": opening worker drawer keeps current topic active");

  // Clicking another remaining topic row switches directly: new topic hoists & expands, old topic folds back
  const pickOther = makeEl("", "BUTTON");
  pickOther.dataset.thPick = "e1";
  pickOther.dataset.thTopic = "顶置规划";
  pickOther.dataset.thLatest = "e2";
  thPopList.appendChild(pickOther);
  thPopList.dispatchEvent({ type: "click", target: pickOther });
  assert.equal(T.getState().activeThreadRoot, "e1", label + ": clicking remaining topic row switches directly to e1");
  const switchedPicks = [...thPopList.innerHTML.matchAll(/data-th-pick="([^"]+)"/g)].map((m) => m[1]);
  assert.equal(switchedPicks[0], "e1", label + ": newly selected topic e1 sits at top");
  assert.deepEqual([...thPopList.innerHTML.matchAll(/data-th-worker="([^"]+)"/g)].map((m) => m[1]), ["wk-other-1"], label + ": e1 expands its own worker while e10 folds back");
  // Clicking focused topic title row keeps existing toggle-off interaction
  thPopList.dispatchEvent({ type: "click", target: pickOther });
  assert.equal(T.getState().activeThreadRoot, null, label + ": clicking active topic title row keeps existing toggle-off exit");

  // ── Case 4: Switch to 0-worker short topic (e20) -> hoists e20, zero empty placeholder, global fallback for lower zone ──
  T.enterTopicFilter("e20", "", "e21", { defaultBottom: true, immediate: true });
  const shortHtml = thPopList.innerHTML;
  const shortPicks = [...shortHtml.matchAll(/data-th-pick="([^"]+)"/g)].map((m) => m[1]);
  assert.equal(shortPicks[0], "e20", label + ": switching topic hoists e20 to top");
  assert.ok(!shortHtml.includes("th-wk-list") && !shortHtml.includes("th-wk-sub"), label + ": 0-worker focused topic renders zero worker list or empty placeholder");
  const shortFilesOrder = [...filesList.innerHTML.matchAll(/data-np-file="([^"]+)"/g)].map((m) => m[1]);
  assert.deepEqual(shortFilesOrder, ["~/reports/global-1.md", "~/reports/global-2.md", "~/reports/bench-a.html"], label + ": topic with 0 artifacts smoothly keeps global fallback order");
  assert.ok(!filesList.innerHTML.includes("is-cur") && !timersList.innerHTML.includes("is-cur"), label + ": topic with 0 matched artifacts/timers clears all .is-cur marks");

  // ── Case 5: > 6 concurrent workers graceful collapse (show 5 + 展开其余 N 个 -> toggle all -> reset on exit) ──
  const manyWorkers = Array.from({ length: 8 }, (_, i) => ({
    name: "wk-many-" + (i + 1), label: "并发分片任务 " + (i + 1), kind: "codex", status: "working", topic: "海量并发话题", created_at: minAgo(i + 1),
  }));
  const manyData = JSON.parse(JSON.stringify(baseData));
  manyData.supData.workers.push(...manyWorkers);
  manyData.supData.topics.push({
    root_id: "e50", latest_id: "e51", latest_at: minAgo(1), topic: "海量并发话题", title: "海量并发话题",
    total_count: 2, entry_ids: ["e50", "e51"],
    workers: manyWorkers.map((w) => w.name), active_workers: manyWorkers.map((w) => w.name),
  });
  manyData.supData.entries.push(
    { id: "e50", role: "user", text: "启动 8 路", topic: "海量并发话题", at: minAgo(2) },
    { id: "e51", role: "collie", text: "已启动 8 路", topic: "海量并发话题", re: { entry: "e50" }, at: minAgo(1) },
  );
  T.setup(manyData);
  T.enterTopicFilter("e50", "", "e51", { defaultBottom: true, immediate: true });
  const collapsed8 = thPopList.innerHTML;
  assert.equal([...collapsed8.matchAll(/data-th-worker="/g)].length, 5, label + ": >6 workers shows first 5 by default");
  assert.ok(collapsed8.includes('data-th-wk-more="e50"') && collapsed8.includes("展开其余 3 个") && collapsed8.includes('aria-expanded="false"'), label + ": shows 展开其余 3 个 toggle");

  const moreBtn = makeEl("", "BUTTON");
  moreBtn.dataset.thWkMore = "e50";
  thPopList.appendChild(moreBtn);
  thPopList.dispatchEvent({ type: "click", target: moreBtn });
  const expanded8 = thPopList.innerHTML;
  assert.equal([...expanded8.matchAll(/data-th-worker="/g)].length, 8, label + ": clicking toggle expands all 8 workers");
  assert.ok(expanded8.includes("收起其余任务") && expanded8.includes('aria-expanded="true"'), label + ": toggle flips to 收起其余任务");

  // English i18n copy check
  sandbox.CollieI18n.setLang("en");
  T.renderCollieThreadsMenu();
  assert.ok(thPopList.innerHTML.includes("Show fewer"), label + ": English collapse toggle copy");
  thPopList.dispatchEvent({ type: "click", target: moreBtn });
  assert.ok(thPopList.innerHTML.includes("Show 3 more"), label + ": English expand toggle copy");
  sandbox.CollieI18n.setLang("zh");

  // ── Case 6: Exit topic view restores full main-chat state with zero leftover state ──
  T.exitTopicFilter({ immediate: true });
  assert.equal(T.getState().activeThreadRoot, null, label + ": exited topic filter");
  assert.equal(T.getState().wkExpRoot, "", label + ": overflow expand state cleared on exit");
  assert.equal(thPopList.classList.contains("is-topic-focused"), false, label + ": .is-topic-focused removed on exit");
  assert.ok(!thPopList.innerHTML.includes('class="th-wk-list"'), label + ": expanded worker list gone on exit");
  assert.ok(thPopList.innerHTML.includes(">+3<"), label + ": main chat restores compact +N summary");
  const exitFilesOrder = [...filesList.innerHTML.matchAll(/data-np-file="([^"]+)"/g)].map((m) => m[1]);
  assert.deepEqual(exitFilesOrder, ["~/reports/global-1.md", "~/reports/global-2.md", "~/reports/bench-a.html"], label + ": exit restores global artifact order");
  assert.ok(!filesList.innerHTML.includes("is-cur") && !timersList.innerHTML.includes("is-cur"), label + ": exit clears all .is-cur marks");

  // ── Case 7: Historical canonical root_id differs from recent sup.topics root_id -> keeps live workers & avoids duplicate card ──
  T.setup(baseData);
  T.enterTopicFilter("e1000", "", "e11", { defaultBottom: true, immediate: true, fallbackTopic: "渲染引擎压测" });
  const histHtml = thPopList.innerHTML;
  const histPicks = [...histHtml.matchAll(/data-th-pick="([^"]+)"/g)].map((m) => m[1]);
  assert.equal(histPicks[0], "e10", label + ": historical canonical root_id matches live sup.topics row by topicKey");
  assert.equal(histPicks.filter((id) => id === "e10" || id === "e1000").length, 1, label + ": must not duplicate topic card when canonical root differs");
  assert.deepEqual([...histHtml.matchAll(/data-th-worker="([^"]+)"/g)].map((m) => m[1]), ["wk-alpha-2", "wk-alpha-1", "wk-alpha-3", "wk-alpha-4"], label + ": preserves & expands all 4 live workers for historical-root topic");
  const toggleHist = makeEl("", "BUTTON");
  toggleHist.dataset.thPick = "e10";
  toggleHist.dataset.thTopic = "渲染引擎压测";
  thPopList.appendChild(toggleHist);
  thPopList.dispatchEvent({ type: "click", target: toggleHist });
  assert.equal(T.getState().activeThreadRoot, null, label + ": clicking focused topic card with recent root_id toggles off historical-root topic");
}

(async () => {
  await runRuntimeSuite("web/app.js", webJS);
  await runRuntimeSuite("docs/demo/app.js", demoJS);
  console.log("ALL_NOTEBOOK_TOPIC_FOCUS_CONTRACTS_OK");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`

	out, err := runNodeScript(t, ".", script, appJSPath, appCSSPath)
	if err != nil {
		t.Fatalf("notebook topic focus test failed: %v\n%s", err, out)
	}
}
