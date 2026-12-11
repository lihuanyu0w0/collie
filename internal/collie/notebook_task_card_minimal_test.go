package collie

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestWebNotebookTaskCardMinimalContracts verifies the minimalist task-card UX
// contracts across both web/ and docs/demo/:
//  1. Default-collapsed pure single-line task cards in compact, desktop
//     expanded, and drawer (narrow / touch / mobile) modes: zero second-line
//     task summary clutter (.th-task-summary removed), while non-task regular
//     topics keep their existing preview behavior untouched.
//  2. Trailing badge de-cluttering: .th-task-toggle houses only the tightly
//     paired progress ratio + monochrome SVG chevron; task rows with urgent
//     cue or progress omit visual .th-pop-date (retaining full local datetime
//     in title tooltip) so dates never sandwich between progress and chevron
//     or crowd out readable titles.
//  3. Restrained expanded hierarchy: box-free .th-task-toggle (transparent even
//     when aria-expanded="true", touch hover guarded behind @media (hover: hover)),
//     steps indented flush with title text start, monochrome hairline SVG doing
//     arrow (.np-phase-ico.is-doing, never colliding with topic unread dots),
//     softened subordinate step ink, and compact left-aligned footer actions.
//  4. Session memory, strict click-target separation (title enters conversation,
//     toggle expands steps), and footer deduplication (no redundant "续聊").
func TestWebNotebookTaskCardMinimalContracts(t *testing.T) {
	t.Parallel()
	requireNode(t)
	rootDir, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const rootDir = process.argv[1];
const bundle = require(path.resolve(rootDir, "scripts/web-bundle.cjs"));
const htmlSrc = fs.readFileSync(path.join(rootDir, "web", "index.html"), "utf8");
const demoHtmlSrc = fs.readFileSync(path.join(rootDir, "docs", "demo", "index.html"), "utf8");
const cssSrc = bundle.readWebAppCSS(rootDir);
const demoCssSrc = fs.readFileSync(path.join(rootDir, "docs", "demo", "app.css"), "utf8");
const appSrc = bundle.readWebAppJS(rootDir);
const demoAppSrc = fs.readFileSync(path.join(rootDir, "docs", "demo", "app.js"), "utf8");
const i18nSrc = fs.readFileSync(path.join(rootDir, "web", "i18n.js"), "utf8");

assert.ok(demoCssSrc.startsWith(cssSrc), "docs/demo/app.css must stay synced with web CSS bundle");

// ─── 0. Collapsed Polish & Pure-Text Slash Tab Contracts ───
for (const [label, html] of [["web/index.html", htmlSrc], ["docs/demo/index.html", demoHtmlSrc]]) {
  const pinsTab = (html.match(/<button[^>]*id="np-tab-pins"[\s\S]*?<\/button>/) || [""])[0];
  assert.ok(pinsTab.includes('data-i18n="notes.tabPins"') && pinsTab.includes('id="np-pins-cnt"'), label + ": #np-tab-pins keeps label + count");
  assert.equal(pinsTab.includes("<svg") || pinsTab.includes("np-tab-ico"), false, label + ": #np-tab-pins omits redundant bookmark SVG icon");
}

// ─── 1. Static CSS, JS & Redline Contracts ───
for (const [label, css] of [["web/app.css", cssSrc], ["docs/demo/app.css", demoCssSrc]]) {
  assert.equal(css.includes("np-tab-ico"), false, label + ": removes dead .np-tab-ico rules");
  assert.ok(css.includes(".th-pop-dot.np-task-compact-dot { display: none; }"), label + ": hides compact task dot by default (expanded/drawer)");
  assert.ok(
    css.includes(".notepane:not(.is-expanded) .th-pop-dot.np-task-compact-dot { display: block; }") &&
      css.includes(".notepane:not(.is-expanded) .th-pop-main > .np-task-ring,") &&
      css.includes(".notepane:not(.is-expanded) .th-task-toggle,") &&
      css.includes(".notepane:not(.is-expanded) .th-task-inline-trig,") &&
      css.includes(".notepane:not(.is-expanded) .th-pop-cue.is-stat,") &&
      css.includes(".notepane:not(.is-expanded) .th-tail > .th-task-chev,") &&
      css.includes(".notepane:not(.is-expanded) .th-tail > .th-pop-cue + .th-pop-date { display: none; }") &&
      css.includes(".notepane:not(.is-expanded) .th-row-wrap.has-task-toggle > .th-pop-item { padding-right: 6px; }"),
    label + ": collapsed .notepane:not(.is-expanded) swaps task ring for uniform dot and hides 2/3 + chevron + secondary date so status cues align flush right",
  );
  assert.equal(/:has\([^)]*:has\(/.test(css), false, label + ": forbids invalid nested :has() selectors");
  assert.ok(
    css.includes(".th-pop-title {\n  min-width: 0; flex: 0 1 auto;\n  font-size: 12px; font-weight: 400; line-height: 1.42; color: var(--fg);") &&
      css.includes(".th-pop-item.is-stuck .th-pop-title,\n.th-pop-item.is-pending-opt .th-pop-title,\n.th-pop-item.is-attn:not(.is-pending-check) .th-pop-title { font-weight: 500; }") &&
      css.includes(".np-item:is(.is-stuck, .is-attn) .np-item-title { font-weight: 500; }"),
    label + ": unifies regular (400) and urgent (500) title weights across Latin/CJK and topic/task rows",
  );
  assert.equal(css.includes("th-task-summary"), false, label + ": removes second-line .th-task-summary rules for pure 1-line collapsed tasks");
  assert.ok(css.includes("min-inline-size: 24px; min-block-size: 24px;"), label + ": .th-task-toggle preserves >=24px desktop target");
  assert.ok(
    css.includes(".th-task-toggle[aria-expanded=\"true\"],\n.th-card.is-open .th-task-toggle { background: transparent; color: var(--fg-2); }"),
    label + ": expanded .th-task-toggle stays box-free (transparent background, ink/chevron emphasis only)",
  );
  assert.ok(
    css.includes("@media (hover: hover) {\n  .th-row-wrap:hover { background: var(--bg-2); }") &&
      css.includes("@media (hover: hover) {\n  .th-task-toggle:hover { background: transparent; color: var(--fg); }\n}"),
    label + ": guards row/toggle hover behind @media (hover: hover) to prevent sticky touch gray boxes",
  );
  assert.ok(css.includes(".th-task-inline-trig {"), label + ": pairs inline progress + chevron cleanly on non-fused tasks");
  assert.ok(css.includes(".np-phase-ico.is-doing {") && !css.includes(".np-phase-dot.is-doing"), label + ": replaces solid doing dot with monochrome hairline SVG icon");
  assert.ok(css.includes(".np-phase.is-doing .np-phase-txt { color: var(--fg-2); font-weight: 450; }"), label + ": keeps expanded doing step text subordinate to topic titles");
  assert.ok(css.includes("padding: 2px 0 3px 17px;") && css.includes(".notepane .th-card .np-task-detail { padding-left: 19px; }"), label + ": indents expanded steps flush with title text start across desktop and drawer");
  assert.ok(
    css.includes("justify-content: flex-start; flex-wrap: nowrap; gap: 6px;") &&
      css.includes(".np-task-foot-btn.np-task-doc { flex: none; color: var(--fg-3); }") &&
      !css.includes(".np-task-foot-btn.np-task-doc { flex: none; margin-inline-start: auto;"),
    label + ": left-aligns task footer actions compactly beneath step text",
  );
}
for (const [label, src] of [["web/app.js", appSrc], ["docs/demo/app.js", demoAppSrc]]) {
  assert.equal(src.includes("notesCollapsedTasks"), false, label + ": removes inverted notesCollapsedTasks set in favor of single notesExpandedTasks source of truth");
  assert.equal(src.includes("pickTaskCollapsedSummary"), false, label + ": removes collapsed task summary picker");
  assert.equal(src.includes("th-task-summary"), false, label + ": never emits .th-task-summary markup");
}
const emojiRe = /[\u{1F300}-\u{1FAFF}\u{2600}-\u{26FF}\u{2700}-\u{27BF}]/u;
for (const rel of [
  "web/js/16-notebook.js",
  "web/js/16b-notebook-morph.js",
  "web/js/17-thread-drawer.js",
  "web/css/03-responsive-views-pickers.css",
  "web/css/05-notebook-sidecard.css",
]) {
  assert.equal(emojiRe.test(fs.readFileSync(path.join(rootDir, rel), "utf8")), false, rel + " must contain zero OS colored emoji");
}

// ─── 2. Runtime VM Verification (web/app.js + docs/demo/app.js) ───
async function runSuite(label, src) {
  const storage = new Map();
  let nowMs = Date.now();
  let coarseTouch = false;
  const openedWorkers = [];
  const openedFiles = [];
  const jumpedEntries = [];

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
  function makeEl(id = "", tagName = "DIV") {
    const listeners = new Map(), attrs = new Map(), styles = new Map();
    const el = {
      id, tagName, value: "", textContent: "", _innerHTML: "",
      hidden: false, disabled: false, checked: false, open: false, inert: false, tabIndex: 0,
      className: "", title: "", isConnected: true, offsetParent: {},
      scrollTop: 0, scrollHeight: 400, clientHeight: 400, offsetWidth: 256, offsetHeight: 40,
      dataset: {}, classList: makeClassList(), children: [], selectedOptions: [], options: [],
      _qs: {}, _qsa: {},
      style: {
        transform: "", opacity: "", transition: "", height: "", maxHeight: "", clipPath: "", width: "",
        setProperty(k, v) { styles.set(k, String(v)); },
        getPropertyValue(k) { return styles.get(k) || ""; },
        removeProperty(k) { styles.delete(k); },
      },
      get innerHTML() { return el._innerHTML; },
      set innerHTML(v) { el._innerHTML = String(v ?? ""); },
      addEventListener(t, fn) { if (!listeners.has(t)) listeners.set(t, []); listeners.get(t).push(fn); },
      removeEventListener() {},
      dispatch(t, ev = {}) {
        const e = { type: t, target: el, currentTarget: el, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, composedPath: () => [el], ...ev };
        for (const fn of [...(listeners.get(t) || [])]) fn(e);
        return e;
      },
      querySelector(sel) { if (el._qs[sel]) return el._qs[sel]; const c = makeEl(id + ":" + sel); el._qs[sel] = c; return c; },
      querySelectorAll(sel) { return el._qsa[sel] || []; },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      removeAttribute(k) { attrs.delete(k); },
      hasAttribute(k) { return attrs.has(k); },
      closest() { return null; }, contains: (n) => n === el, matches: () => false,
      append() {}, appendChild(c) { el.children.push(c); return c; }, remove() {}, after() {},
      focus() {}, blur() {}, click() {}, scrollTo() {}, scrollIntoView() {},
      showModal() { el.open = true; }, close() { el.open = false; },
      getBoundingClientRect() { return { top: 0, bottom: 40, left: 0, right: 256, width: 256, height: 40 }; },
    };
    for (const _k of ["parentNode", "parentElement"]) Object.defineProperty(el, _k, { value: null, writable: true, enumerable: false, configurable: true });
    return el;
  }

  const bySel = new Map();
  const getEl = (sel) => {
    if (!bySel.has(sel)) {
      const el = makeEl(sel.startsWith("#") ? sel.slice(1) : sel);
      el.parentElement = makeEl(sel + ":parent");
      bySel.set(sel, el);
    }
    return bySel.get(sel);
  };
  for (const [formSel, inputSel] of [["#super-composer", "#super-input"], ["#composer", "#input"], ["#x-composer", "#x-input"], ["#td-composer", "#td-input"], ["#wd-composer", "#wd-input"]]) {
    const f = getEl(formSel);
    f._qs["textarea"] = getEl(inputSel);
    f._qs[".send"] = makeEl(formSel + " .send");
    f._qs[".files"] = makeEl(formSel + " .files");
    f._qs[".attach"] = makeEl(formSel + " .attach");
    f._qs['input[type="file"]'] = makeEl(formSel + " input[type=file]");
  }
  getEl("#re-draft")._qs[".re-t"] = makeEl("#re-draft .re-t");
  getEl("#re-draft")._qs["button"] = makeEl("#re-draft button");
  for (const hid of ["#file-view", "#thread-drawer", "#worker-drawer", "#super-search", "#collie-menu"]) getEl(hid).hidden = true;
  getEl("#notes-pane").classList.add("is-hidden");

  const thListEl = getEl("#collie-threads-list");
  let liveCards = new Map();
  let thListSetCount = 0;
  Object.defineProperty(thListEl, "innerHTML", {
    get() { return thListEl._innerHTML; },
    set(v) {
      thListSetCount++;
      thListEl._innerHTML = String(v ?? "");
      liveCards = new Map();
      const re = /<div class="(th-card[^"]*)" role="listitem" data-np-task-card="([^"]+)" data-np-has-exp="([01])">/g;
      let m;
      while ((m = re.exec(thListEl._innerHTML)) !== null) {
        const [, clsStr, tid, hasExp] = m;
        const card = makeEl("card:" + tid);
        for (const c of clsStr.split(/\s+/)) card.classList.add(c);
        card.dataset.npTaskCard = tid;
        card.dataset.npHasExp = hasExp;
        const toggleBtn = makeEl("toggle:" + tid, "BUTTON");
        toggleBtn.classList.add("th-task-toggle");
        toggleBtn.setAttribute("aria-expanded", card.classList.contains("is-open") ? "true" : "false");
        const exp = makeEl("exp:" + tid);
        exp.inert = !card.classList.contains("is-open");
        exp.setAttribute("aria-hidden", card.classList.contains("is-open") ? "false" : "true");
        card._qs["[data-np-task-toggle]"] = toggleBtn;
        card._qs[".np-task-exp"] = exp;
        card._qs[".np-task-exp-inner"] = makeEl("exp-inner:" + tid);
        liveCards.set(tid, card);
      }
      thListEl._qsa["[data-np-task-card]"] = [...liveCards.values()];
    },
  });
  thListEl.querySelector = (sel) => {
    const cm = /data-np-task-card="([^"]+)"/.exec(sel || "");
    if (cm) return liveCards.get(cm[1].replace(/\\/g, "")) || null;
    return null;
  };
  thListEl.querySelectorAll = (sel) => (sel === "[data-np-task-card]" ? [...liveCards.values()] : []);

  const doc = {
    documentElement: makeEl("html"),
    body: makeEl("body"),
    hidden: false, activeElement: null, hasFocus: () => true,
    createElement: (tag) => makeEl(tag, tag.toUpperCase()),
    createDocumentFragment: () => makeEl("frag"),
    getElementById: (id) => getEl("#" + id),
    querySelector: (sel) => (sel === "dialog[open]" ? null : getEl(sel)),
    querySelectorAll: () => [],
    addEventListener() {}, removeEventListener() {},
  };

  const ctx = {
    console: { log() {}, info() {}, warn() {}, error() {} },
    Math, Date, JSON, Set, Map, WeakMap, RegExp, Error, TypeError, Promise, URL, URLSearchParams, Object, Array, Number, String, Boolean, Intl,
    setTimeout: () => 1, clearTimeout() {}, setInterval: () => 1, clearInterval() {}, queueMicrotask,
    requestAnimationFrame: (fn) => { fn(nowMs); return 1; }, cancelAnimationFrame() {},
    document: doc,
    location: { hash: "#/collie", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/collie", pathname: "/", search: "" },
    history: { state: null, pushState() {}, replaceState() {}, back() {} },
    navigator: { language: "zh-CN", languages: ["zh-CN"], platform: "MacIntel", clipboard: { writeText: async () => {} } },
    isSecureContext: true, innerWidth: 1440, innerHeight: 900,
    visualViewport: { height: 900, offsetTop: 0, addEventListener() {} },
    CSS: { escape: (s) => String(s).replace(/([^\w-])/g, "\\$1"), supports: () => true },
    HTMLDialogElement: { prototype: {} }, HTMLElement: Object, Element: Object, Node: Object,
    Blob, Uint8Array, TextEncoder, TextDecoder, atob, AbortController,
    crypto: { randomUUID: () => "nb-task-minimal-uuid" },
    performance: { now: () => nowMs },
    Event: class Event { constructor(t) { this.type = t; } },
    CustomEvent: class CustomEvent { constructor(t, d) { this.type = t; this.detail = d?.detail; } },
    ResizeObserver: class { observe() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
    EventSource: class { addEventListener() {} close() {} },
    Notification: class { static permission = "default"; static async requestPermission() { return "default"; } },
    localStorage: { getItem: (k) => (storage.has(k) ? storage.get(k) : null), setItem: (k, v) => storage.set(k, String(v)), removeItem: (k) => storage.delete(k) },
    matchMedia: (q) => ({
      get matches() {
        if (q === "(min-width: 1px)") return true;
        if (q.includes("prefers-reduced-motion: reduce")) return true;
        if (q.includes("hover: none") || q.includes("pointer: coarse")) return coarseTouch;
        if (q.includes("min-width: 1280px") && q.includes("hover: hover")) return ctx.innerWidth >= 1280 && !coarseTouch;
        if (q.includes("max-width: 760px")) return ctx.innerWidth <= 760;
        return false;
      },
      addEventListener() {},
    }),
    getComputedStyle: () => ({ getPropertyValue: () => "" }),
    getSelection: () => ({ isCollapsed: true, toString: () => "" }),
    addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
    fetch: async () => ({ ok: true, status: 200, headers: { get: () => "application/json" }, json: async () => ({ ok: true }), text: async () => '{"ok":true}' }),
  };
  ctx.window = ctx; ctx.globalThis = ctx;
  vm.createContext(ctx);
  vm.runInContext(i18nSrc, ctx, { filename: "web/i18n.js" });

  const marker = "  boot();\n})();";
  const hook = [
    "  openWorkerDrawer = (o) => { globalThis.__openedWorkers.push(o); };",
    "  openFile = (p, o) => { globalThis.__openedFiles.push({ path: p, returnTo: Boolean(o && o.returnTo) }); };",
    "  jumpToNotebookEntry = async (id, tone) => { globalThis.__jumpedEntries.push({ id, tone }); };",
    "  globalThis.__T = {",
    "    setView: (v) => { view = v; },",
    "    setState: (st) => { localState = Object.assign({ agents: [], shells: [], workspaces: [], panes: [], ok: true }, st); state = mergedState(); },",
    "    setSup: (s) => { sup = normSup(s); },",
    "    setNotebookData: (d) => { notebookData = d; },",
    "    setSidePaneOverlay: (v) => { sidePaneOverlay = v; },",
    "    syncNotebookVisibility, setNotesExpanded, switchNotebookTab, renderNotebook, renderCollieThreadsMenu, closeThreadDrawer,",
    "    getActiveThreadRoot: () => activeThreadRoot,",
    "    getNotesOpen: () => notesOpen,",
    "    isTaskOpen, isNotebookExpanded, isNotesDrawerMode,",
    "  };",
    "})();",
  ].join("\n");
  ctx.__openedWorkers = openedWorkers;
  ctx.__openedFiles = openedFiles;
  ctx.__jumpedEntries = jumpedEntries;
  vm.runInContext(src.replace(marker, hook), ctx, { filename: label });
  const T = ctx.__T;
  ctx.window.CollieI18n.setLang("zh");
  T.setView("collie");

  const isoAgo = (min) => new Date(nowMs - min * 60000).toISOString();
  const isoDaysAgo = (days) => new Date(nowMs - days * 86400000).toISOString();
  const entries = [
    { id: "e1", role: "user", text: "推进缓存层重构", at: isoDaysAgo(2), topic: "缓存层重构" },
    { id: "e2", role: "collie", text: "正在执行第 3 步索引切换", at: isoDaysAgo(2), re: { entry: "e1" }, topic: "缓存层重构" },
    { id: "e10", role: "user", text: "整理发布清单", at: isoAgo(40), topic: "发布清单归档" },
    { id: "e11", role: "collie", text: "全部步骤已完成", at: isoAgo(20), re: { entry: "e10" }, topic: "发布清单归档" },
    { id: "e20", role: "user", text: "执行全量迁移", at: isoAgo(18), topic: "全量数据迁移" },
    { id: "e21", role: "collie", text: "前 4 步已完成，正在做第 5 步校验", at: isoAgo(6), re: { entry: "e20" }, topic: "全量数据迁移" },
    { id: "e30", role: "collie", text: "请确认是否清理旧索引分片？", at: isoAgo(10), options: ["清理", "暂留"] },
    { id: "e40", role: "user", text: "普通非任务话题讨论一下日志采样率", at: isoDaysAgo(2), topic: "日志采样策略" },
    { id: "e41", role: "collie", text: "普通话题应保留正文摘要与跨天日期", at: isoDaysAgo(2), re: { entry: "e40" }, topic: "日志采样策略" },
  ];
  const workers = [
    { name: "wk-cache", label: "切换索引", status: "working", pane_id: "p1", topic: "缓存层重构", created_at: isoAgo(20) },
  ];
  const agents = [
    { pane_id: "p1", name: "wk-cache", status: "working", is_agent: true },
  ];
  const pending = [
    { id: "e30", at: isoAgo(10), summary: "请确认是否清理旧索引分片？", options: ["清理", "暂留"] },
  ];

  T.setState({ agents });
  T.setSup({ router: { status: "idle", alive: true }, entries, workers, pending, pinned: [] });
  T.setNotebookData({
    date: "2026-12-11",
    tasks: [
      {
        id: "tk-active",
        title: "缓存层重构",
        tone: "active",
        worker: "wk-cache",
        workers: [{ name: "wk-cache", label: "切换索引", status: "working" }],
        phases: [
          { text: "定义缓存键规范", status: "done" },
          { text: "灰度双写验证", status: "done" },
          { text: "切换主读索引", status: "doing" },
          { text: "清理旧快照", status: "todo" },
        ],
        progress_done: 2, progress_in_progress: 1, progress_total: 4,
        updated_at: isoDaysAgo(2),
        file_path: "~/.collie/router/memory/tasks/tk-active.md",
      },
      {
        id: "tk-solo-no-chat",
        title: "离线归档巡检",
        tone: "active",
        phases: [
          { text: "扫描冷存目录", status: "done" },
          { text: "校验压缩完整性", status: "doing" },
        ],
        progress_done: 1, progress_in_progress: 1, progress_total: 2,
        updated_at: isoDaysAgo(2),
        file_path: "~/.collie/router/memory/tasks/tk-solo-no-chat.md",
      },
      {
        id: "tk-done",
        title: "发布清单归档",
        tone: "idle",
        phases: [
          { text: "收集变更记录", status: "done" },
          { text: "核对回滚预案", status: "done" },
          { text: "归档发布报告", status: "done" },
        ],
        progress_done: 3, progress_in_progress: 0, progress_total: 3,
        file_path: "~/.collie/router/memory/tasks/tk-done.md",
      },
      {
        id: "tk-long",
        title: "全量数据迁移",
        tone: "active",
        note: "抽样校验第 5 批数据",
        phases: [
          { text: "步骤 1 建表", status: "done" },
          { text: "步骤 2 双写", status: "done" },
          { text: "步骤 3 历史回填", status: "done" },
          { text: "步骤 4 增量追平", status: "done" },
        ],
        progress_done: 4, progress_in_progress: 1, progress_total: 6,
        file_path: "~/.collie/router/memory/tasks/tk-long.md",
      },
      {
        id: "tk-entry-solo",
        title: "旧索引分片确认",
        tone: "attn",
        entry_id: "e30",
        phases: [
          { text: "扫描闲置分片", status: "done" },
          { text: "等待确认删除", status: "todo" },
        ],
        progress_done: 1, progress_in_progress: 0, progress_total: 2,
        file_path: "~/.collie/router/memory/tasks/tk-entry-solo.md",
      },
    ],
    plans: [], artifacts: [], timers: [],
  });

  const parseBtnAttrs = (html) => {
    const ds = {};
    for (const m of html.matchAll(/data-([a-z0-9-]+)="([^"]*)"/g)) {
      ds[m[1].replace(/-([a-z])/g, (_, c) => c.toUpperCase())] = m[2];
    }
    return ds;
  };
  const cardHtmlOf = (tid) => {
    const part = thListEl.innerHTML.split('<div class="th-card').slice(1).find((c) => c.includes('data-np-task-card="' + tid + '"')) || "";
    return part ? '<div class="th-card' + part : "";
  };
  const clickBtnFromCard = (tid, selectorRe, matchSel) => {
    const card = cardHtmlOf(tid);
    const btnHtml = (card.match(selectorRe) || [""])[0];
    assert.ok(btnHtml, label + ": expected button matching " + selectorRe + " in " + tid);
    const fake = makeEl("btn:" + tid, "BUTTON");
    fake.dataset = parseBtnAttrs(btnHtml);
    fake.closest = (sel) => (sel === matchSel ? fake : null);
    thListEl.dispatch("click", { target: fake });
  };

  T.syncNotebookVisibility({ immediate: true });
  T.renderNotebook();
  T.renderCollieThreadsMenu();

  // A) Desktop expanded mode: ALL task cards default collapsed & pure 1-line (ZERO .th-task-summary),
  //    regular non-task topics keep preview & cross-day date intact, and task tails never sandwich date between progress and chevron
  T.setNotesExpanded(true);
  assert.equal(T.isNotebookExpanded(), true);
  for (const tid of ["tk-active", "tk-done", "tk-long", "tk-entry-solo", "tk-solo-no-chat"]) {
    assert.equal(T.isTaskOpen(tid), false, label + ": desktop expanded keeps " + tid + " collapsed by default");
    const c = liveCards.get(tid);
    assert.equal(c.classList.contains("is-open"), false, label + ": " + tid + " has no .is-open by default");
    assert.equal(c._qs["[data-np-task-toggle]"].getAttribute("aria-expanded"), "false");
    assert.equal(c._qs[".np-task-exp"].inert, true);
    assert.equal(c._qs[".np-task-exp"].getAttribute("aria-hidden"), "true");
    const html = cardHtmlOf(tid);
    assert.equal(html.includes("th-task-summary"), false, label + ": " + tid + " emits zero 2nd-line .th-task-summary");
    assert.equal(html.includes("th-pop-preview"), false, label + ": " + tid + " stays strictly single-line when collapsed");
  }

  // - Regular non-task topic preserves preview & subtle cross-day date
  const plainTopicCard = thListEl.innerHTML.split('<div class="th-card').slice(1).find((c) => c.includes(">日志采样策略<")) || "";
  assert.ok(plainTopicCard.includes('class="th-pop-preview"') && plainTopicCard.includes("普通话题应保留正文摘要与跨天日期"), label + ": regular non-task topic retains preview line");
  assert.ok(plainTopicCard.includes('class="th-pop-date"'), label + ": regular cross-day topic retains subtle date");

  // - Trailing badge de-cluttering & zero date sandwiching:
  const activeCard = cardHtmlOf("tk-active");
  const activeMainBtn = (activeCard.match(/<button[^>]*class="th-pop-item[\s\S]*?<\/button>/) || [""])[0];
  const activeToggleBtn = (activeCard.match(/<button[^>]*class="th-task-toggle[\s\S]*?<\/button>/) || [""])[0];
  assert.ok(
    activeCard.includes('<span class="th-pop-dot np-task-compact-dot" aria-hidden="true"></span><svg class="np-ring np-task-ring"'),
    label + ": active task emits uniform compact dot alongside expanded progress ring",
  );
  assert.ok(
    cardHtmlOf("tk-done").includes('<span class="th-pop-dot np-task-compact-dot is-idle" aria-hidden="true"></span><svg class="np-ring np-task-ring is-idle"'),
    label + ": idle/done task emits matching hollow idle compact dot alongside idle progress ring",
  );
  assert.ok(
    cardHtmlOf("tk-entry-solo").includes('<span class="th-pop-dot np-task-compact-dot is-attn" aria-hidden="true"></span><svg class="np-ring np-task-ring is-attn"') &&
      cardHtmlOf("tk-entry-solo").includes("is-pending is-pending-opt"),
    label + ": decision-pending task emits matching attn compact dot + is-pending-opt title weight class alongside attn ring",
  );
  assert.equal(activeMainBtn.includes("定义缓存键规范"), false, label + ": collapsed main area never leaks completed historical phases");
  assert.equal(activeCard.includes('class="th-pop-date"'), false, label + ": cross-day task with progress omits visual .th-pop-date to reclaim title width");
  assert.ok(activeToggleBtn.includes(">2/4<") && activeToggleBtn.includes("th-task-chev") && !activeToggleBtn.includes("th-pop-date"), label + ": .th-task-toggle pairs only progress stat + chevron");

  // - Non-fused cross-day task with progress wraps progress + chevron in .th-task-inline-trig with zero date sandwiched
  const soloNoChatCard = cardHtmlOf("tk-solo-no-chat");
  assert.equal(soloNoChatCard.includes('class="th-pop-date"'), false, label + ": non-fused cross-day progress task omits visual date");
  assert.ok(soloNoChatCard.includes('<span class="th-task-inline-trig"><span class="th-pop-cue is-stat" aria-hidden="true">1/2</span><svg class="th-task-chev"'), label + ": non-fused task binds progress + chevron tightly with zero date sandwiched");

  // - Expanded doing step uses monochrome hairline SVG arrow instead of solid circle dot
  assert.ok(activeCard.includes('<svg class="np-phase-ico is-doing"'), label + ": doing phase uses monochrome hairline SVG arrow");
  assert.equal(activeCard.includes("np-phase-dot is-doing"), false, label + ": eliminates solid doing circle dot that collided with unread dots");

  // - Footer deduplication: zero redundant 续聊 / primary jump links; retains 详情 & 任务
  assert.equal(activeCard.includes("data-th-continue"), false, label + ": fused task omits redundant data-th-continue");
  assert.equal(activeCard.includes(">续聊<"), false, label + ": fused task omits redundant 续聊 label");
  assert.ok(activeCard.includes('data-np-task-worker="wk-cache"') && activeCard.includes('data-np-task-doc="~/.collie/router/memory/tasks/tk-active.md"'), label + ": fused task retains 详情 and 任务 actions");
  const entrySoloCard = cardHtmlOf("tk-entry-solo");
  assert.equal(entrySoloCard.includes("data-np-task-jump"), false, label + ": entry-linked standalone task omits redundant primary footer jump");
  assert.ok(entrySoloCard.includes('data-np-task-doc="~/.collie/router/memory/tasks/tk-entry-solo.md"'), label + ": entry-linked standalone task retains 任务 doc button");

  // B) Click target separation:
  // 1) Fused task title -> opens thread drawer e1 directly without toggling steps
  clickBtnFromCard("tk-active", /<button[^>]*class="th-pop-item[\s\S]*?<\/button>/, "[data-th-pick]");
  assert.equal(T.getActiveThreadRoot(), "e1", label + ": clicking fused task title opens thread drawer directly");
  assert.equal(T.isTaskOpen("tk-active"), false, label + ": clicking fused task title does not toggle steps");
  T.closeThreadDrawer({ immediate: true });

  // 2) Fused task right-side .th-task-toggle -> expands steps in-place without opening drawer or rebuilding DOM
  const setsBefore = thListSetCount;
  clickBtnFromCard("tk-active", /<button[^>]*class="th-task-toggle[\s\S]*?<\/button>/, "[data-np-task-toggle]");
  assert.equal(T.getActiveThreadRoot(), null, label + ": clicking toggle never opens thread drawer");
  assert.equal(T.isTaskOpen("tk-active"), true, label + ": clicking toggle opens steps");
  assert.equal(thListSetCount, setsBefore, label + ": toggling steps performs zero innerHTML rebuild");
  assert.equal(liveCards.get("tk-active").classList.contains("is-open"), true);
  assert.equal(liveCards.get("tk-active")._qs["[data-np-task-toggle]"].getAttribute("aria-expanded"), "true");
  assert.equal(liveCards.get("tk-active")._qs[".np-task-exp"].inert, false);

  // C) Session memory in expanded mode: survives renderNotebook, renderCollieThreadsMenu, tab switch, and thread drawer roundtrip
  T.renderNotebook({ forceTasksRender: true });
  T.renderCollieThreadsMenu();
  assert.equal(T.isTaskOpen("tk-active"), true, label + ": manually expanded card remembered across re-render");
  assert.equal(T.isTaskOpen("tk-done"), false, label + ": untouched completed card stays collapsed across re-render");
  T.switchNotebookTab("pins");
  T.switchNotebookTab("threads");
  assert.equal(T.isTaskOpen("tk-active"), true, label + ": manually expanded card remembered across tab switch");
  clickBtnFromCard("tk-done", /<button[^>]*class="th-pop-item[\s\S]*?<\/button>/, "[data-th-pick]");
  assert.equal(T.getActiveThreadRoot(), "e10", label + ": clicking completed task title opens thread drawer e10");
  T.closeThreadDrawer({ immediate: true });
  assert.equal(T.isTaskOpen("tk-active"), true, label + ": manually expanded card remembered after thread drawer roundtrip");

  // D) Desktop shrink resets open task cards back to compact; expanding from compact preserves any card opened in compact
  T.setNotesExpanded(false);
  assert.equal(T.isTaskOpen("tk-active"), false, label + ": desktop shrink collapses open task cards back to compact");
  clickBtnFromCard("tk-long", /<button[^>]*class="th-task-toggle[\s\S]*?<\/button>/, "[data-np-task-toggle]");
  assert.equal(T.isTaskOpen("tk-long"), true, label + ": compact single-card expand works");
  T.setNotesExpanded(true);
  assert.equal(T.isTaskOpen("tk-long"), true, label + ": compact->expanded preserves manually opened card");
  assert.equal(T.isTaskOpen("tk-active"), false, label + ": compact->expanded keeps other cards collapsed");
  T.setNotesExpanded(false);

  // E) Drawer / mobile mode (390px + touch): defaults collapsed, entry-linked standalone task title jumps straight to main chat, toggle stays in drawer, and open state persists across drawer reopen
  coarseTouch = true;
  ctx.innerWidth = 390;
  T.setSidePaneOverlay("threads");
  T.syncNotebookVisibility({ immediate: true });
  assert.equal(T.isNotesDrawerMode(), true);
  assert.equal(T.isNotebookExpanded(), true);
  for (const tid of ["tk-active", "tk-done", "tk-long", "tk-entry-solo"]) {
    assert.equal(T.isTaskOpen(tid), false, label + ": mobile drawer keeps " + tid + " collapsed by default");
  }

  // Tap toggle on tk-entry-solo -> expands in drawer without closing sheet or jumping
  clickBtnFromCard("tk-entry-solo", /<button[^>]*class="th-task-toggle[\s\S]*?<\/button>/, "[data-np-task-toggle]");
  assert.equal(T.isTaskOpen("tk-entry-solo"), true, label + ": mobile drawer toggle expands tk-entry-solo");
  assert.equal(T.getNotesOpen(), true, label + ": toggling steps keeps mobile drawer open");
  assert.equal(jumpedEntries.length, 0, label + ": toggling steps does not jump to main chat");

  // Close & reopen mobile drawer -> session remembers tk-entry-solo open state
  T.setSidePaneOverlay("");
  T.syncNotebookVisibility({ immediate: true });
  T.setSidePaneOverlay("threads");
  T.syncNotebookVisibility({ immediate: true });
  assert.equal(T.isTaskOpen("tk-entry-solo"), true, label + ": mobile drawer remembers manually expanded task in current session");

  // Tap title on tk-entry-solo -> closes mobile drawer & jumps directly to main-chat entry e30!
  clickBtnFromCard("tk-entry-solo", /<button[^>]*class="th-pop-item[\s\S]*?<\/button>/, "[data-th-pick]");
  assert.equal(T.getActiveThreadRoot(), null, label + ": entry-linked standalone task does not open empty thread drawer");
  assert.equal(T.getNotesOpen(), false, label + ": tapping entry-linked task title closes mobile drawer");
  assert.equal(jumpedEntries.length, 1, label + ": tapping entry-linked task title jumps directly to main-chat entry");
  assert.equal(jumpedEntries[0].id, "e30");
  assert.equal(jumpedEntries[0].tone, "attn");
}

(async () => {
  await runSuite("web/app.js", appSrc);
  await runSuite("docs/demo/app.js", demoAppSrc);
  console.log("OK_NOTEBOOK_TASK_CARD_MINIMAL_CONTRACTS");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`

	out, err := runNodeScript(t, script, rootDir)
	if err != nil {
		t.Fatalf("notebook task card minimal contract test failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}
	if !strings.Contains(string(out), "OK_NOTEBOOK_TASK_CARD_MINIMAL_CONTRACTS") {
		t.Fatalf("unexpected output: %s", string(out))
	}
}
