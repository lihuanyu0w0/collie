package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTodayUnreadUIContractsAndRuntime verifies Today page unread parity across
// all card kinds (done, running, attn, pending needs), warm-orange token-only
// visual hierarchy, top "Unread N" filter pill + "Mark all read" bar (zh/en),
// and unread-first folding with buried-unread disclosure counts.
func TestTodayUnreadUIContractsAndRuntime(t *testing.T) {
	t.Parallel()

	rawHTML, err := rawFS.ReadFile("index.html")
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	i18nBytes, err := rawFS.ReadFile("i18n.js")
	if err != nil {
		t.Fatalf("read web/i18n.js: %v", err)
	}
	demoDir := filepath.Join("..", "docs", "demo")
	demoHTMLBytes, err := os.ReadFile(filepath.Join(demoDir, "index.html"))
	if err != nil {
		t.Fatalf("read docs/demo/index.html: %v", err)
	}
	demoCSSBytes, err := os.ReadFile(filepath.Join(demoDir, "app.css"))
	if err != nil {
		t.Fatalf("read docs/demo/app.css: %v", err)
	}

	// 1. Static HTML, i18n & CSS token contracts across web/ and docs/demo/.
	for _, pair := range [][2]string{{"web/index.html", string(rawHTML)}, {"docs/demo/index.html", string(demoHTMLBytes)}} {
		label, src := pair[0], pair[1]
		for _, want := range []string{
			`id="td-unread-bar"`,
			`id="td-unread-filter"`,
			`data-td-filter-unread="1"`,
			`id="td-mark-all-read"`,
			`data-td-mark-all-read="1"`,
		} {
			if !strings.Contains(src, want) {
				t.Fatalf("%s missing Today unread UI markup %q", label, want)
			}
		}
	}

	i18nSrc := string(i18nBytes)
	for _, want := range []string{
		`"today.filterUnread": "未读 {n}"`,
		`"today.markAllRead": "全部标已读"`,
		`"today.markAllReadFailed": "标记已读失败，请重试"`,
		`"today.showMoreUnread": "展开其余 {n} 项（含 {u} 条未读）"`,
		`"today.showMoreStepUnread": "再看 10 项（还有 {n} 项 · 含 {u} 条未读）"`,
		`"today.filterUnread": "Unread {n}"`,
		`"today.markAllRead": "Mark all read"`,
		`"today.markAllReadFailed": "Could not mark as read — try again"`,
		`"today.showMoreUnread": "Show {n} more ({u} unread)"`,
		`"today.showMoreStepUnread": "Show 10 more ({n} left · {u} unread)"`,
	} {
		if !strings.Contains(i18nSrc, want) {
			t.Fatalf("web/i18n.js missing Today unread key %q", want)
		}
	}

	webCSS := string(AppCSS())
	for _, pair := range [][2]string{{"web/app.css", webCSS}, {"docs/demo/app.css", string(demoCSSBytes)}} {
		label, css := pair[0], pair[1]
		for _, want := range []string{
			"--td-unread-dot: var(--sem-step-active);",
			"--td-unread-bg: color-mix(in oklab, var(--attn)",
			"--td-unread-card-bg: color-mix(in oklab, var(--attn)",
			".td-unread-bar {",
			".td-mark-read-btn {",
			".td-mark-read-btn:disabled {",
			".td-filter-pill.is-unread-filter {",
			".td-unread-dot {",
			".td-stream-item.is-unread .td-title {",
			".td-stream-item.is-read .td-title {",
			".td-done-card.is-unread {",
			".td-done-card.is-read .td-card-title {",
			".td-need-card.is-unread {",
			".td-more-btn.has-unread {",
			".td-mark-read-btn, .td-ask-btn",
		} {
			if !strings.Contains(css, want) {
				t.Fatalf("%s missing Today unread CSS rule %q", label, want)
			}
		}
	}

	// 2. Runtime verification in Node VM against assembled app.js.
	tmpDir := t.TempDir()
	appJSPath := filepath.Join(tmpDir, "app.js")
	if err := os.WriteFile(appJSPath, AppJS(), 0o600); err != nil {
		t.Fatalf("write app.js: %v", err)
	}

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const appSrc = fs.readFileSync(process.argv[1], "utf8");
const i18nSrc = fs.readFileSync(path.join(process.cwd(), "i18n.js"), "utf8");
const cacheSrc = fs.readFileSync(path.join(process.cwd(), "cache.js"), "utf8");

class ClassList {
  constructor(el) { this.el = el; this._set = new Set(); }
  _sync(v) { this._set = new Set(String(v || "").split(/\s+/).filter(Boolean)); }
  add(...ns) { for (const n of ns) if (n) this._set.add(n); }
  remove(...ns) { for (const n of ns) this._set.delete(n); }
  contains(n) { return this._set.has(n); }
  toggle(n, f) {
    if (f === undefined) { if (this._set.has(n)) { this._set.delete(n); return false; } this._set.add(n); return true; }
    if (f) this._set.add(n); else this._set.delete(n);
    return !!f;
  }
  toString() { return [...this._set].join(" "); }
}

class El {
  constructor(id, tag = "DIV") {
    this.id = id || "";
    this.tagName = String(tag || "DIV").toUpperCase();
    this.classList = new ClassList(this);
    this.dataset = {};
    this.attributes = {};
    this.listeners = new Map();
    this.children = [];
    this.parentElement = null;
    this.parentNode = null;
    this.hidden = false;
    this.disabled = false;
    this.value = "";
    this._html = "";
    this._text = "";
    this.scrollTop = 0;
    this.scrollHeight = 1200;
    this.clientHeight = 844;
    this.clientWidth = 390;
    this.style = {
      setProperty() {},
      removeProperty() {},
      getPropertyValue() { return ""; },
    };
  }
  get className() { return this.classList.toString(); }
  set className(v) { this.classList._sync(v); }
  get innerHTML() { return this._html; }
  set innerHTML(v) { this._html = String(v || ""); }
  get textContent() { return this._text; }
  set textContent(v) { this._text = String(v || ""); }
  get firstElementChild() { return this.children[0] || null; }
  get lastElementChild() { return this.children[this.children.length - 1] || null; }
  contains(node) {
    if (!node) return false;
    if (node === this) return true;
    for (const c of this.children) if (c.contains && c.contains(node)) return true;
    return false;
  }
  append(...cs) { for (const c of cs) this.appendChild(c); }
  appendChild(c) {
    if (c && typeof c === "object") {
      if (c.parentElement) c.parentElement.removeChild(c);
      c.parentElement = this; c.parentNode = this;
      this.children.push(c);
    }
    return c;
  }
  removeChild(c) {
    const i = this.children.indexOf(c);
    if (i >= 0) this.children.splice(i, 1);
    if (c) { c.parentElement = null; c.parentNode = null; }
    return c;
  }
  insertBefore(c, ref) {
    if (!c || typeof c !== "object") return c;
    if (c.parentElement) c.parentElement.removeChild(c);
    c.parentElement = this; c.parentNode = this;
    const i = ref ? this.children.indexOf(ref) : -1;
    if (i >= 0) this.children.splice(i, 0, c);
    else this.children.push(c);
    return c;
  }
  remove() { this.parentElement?.removeChild?.(this); }
  scrollTo() {}
  scrollIntoView() {}
  getAnimations() { return []; }
  getBoundingClientRect() { return { top: 0, left: 0, right: this.clientWidth, bottom: this.clientHeight, width: this.clientWidth, height: this.clientHeight }; }
  setAttribute(k, v) {
    this.attributes[k] = String(v);
    if (k === "class") this.className = v;
    if (k.startsWith("data-")) {
      const camel = k.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
      this.dataset[camel] = String(v);
    }
  }
  getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attributes, k) ? this.attributes[k] : null; }
  removeAttribute(k) { delete this.attributes[k]; }
  addEventListener(t, fn) { if (!this.listeners.has(t)) this.listeners.set(t, []); this.listeners.get(t).push(fn); }
  removeEventListener(t, fn) {
    const arr = this.listeners.get(t);
    if (!arr) return;
    const i = arr.indexOf(fn);
    if (i >= 0) arr.splice(i, 1);
  }
  matches(sel) {
    if (sel.startsWith("#")) return this.id === sel.slice(1);
    if (sel.startsWith(".")) return this.classList.contains(sel.slice(1));
    if (sel.startsWith("[") && sel.endsWith("]")) {
      const attr = sel.slice(1, -1).split("=")[0];
      return this.getAttribute(attr) !== null;
    }
    return false;
  }
  closest(sel) {
    let cur = this;
    while (cur) {
      if (cur.matches && cur.matches(sel)) return cur;
      cur = cur.parentElement;
    }
    return null;
  }
  dispatchEvent(ev) {
    const e = ev || {};
    if (!e.target) e.target = this;
    e.preventDefault = e.preventDefault || (() => {});
    e.stopPropagation = e.stopPropagation || (() => {});
    let cur = this;
    while (cur) {
      for (const fn of [...(cur.listeners.get(e.type) || [])]) fn.call(cur, e);
      cur = e.bubbles === false ? null : cur.parentElement;
    }
    return true;
  }
  querySelector(sel) {
    const m = String(sel || "").match(/^#([a-zA-Z0-9_-]+)$/);
    if (m) return getEl(m[1]);
    for (const c of this.children) {
      if (c.matches?.(sel)) return c;
      const hit = c.querySelector?.(sel);
      if (hit) return hit;
    }
    return null;
  }
  querySelectorAll() { return []; }
  focus() { doc.activeElement = this; }
  blur() {}
  select() {}
}

const byId = new Map();
function getEl(id, tag = "DIV") {
  if (!byId.has(id)) byId.set(id, new El(id, tag));
  return byId.get(id);
}

const appEl = getEl("app");
const vCollie = getEl("v-collie");
const viewerEl = new El("collie-viewer", "DIV");
viewerEl.classList.add("viewer", "chatbg");
vCollie.appendChild(viewerEl);
const superThread = getEl("super-thread");
const superWorking = getEl("super-working");
const superInput = getEl("super-input", "TEXTAREA");
const superJump = getEl("super-jump", "BUTTON");
viewerEl.appendChild(superThread);
viewerEl.appendChild(superWorking);

const todayPane = getEl("today-pane", "SECTION");
const tdBody = getEl("td-body", "DIV");
const tdEyebrow = getEl("td-eyebrow", "P");
const tdDateTitle = getEl("td-date-title", "H2");
const tdDateSub = getEl("td-date-sub", "P");
const tdUnreadBar = getEl("td-unread-bar", "DIV");
const tdUnreadFilter = getEl("td-unread-filter", "BUTTON");
tdUnreadFilter.setAttribute("data-td-filter-unread", "1");
const tdMarkAllRead = getEl("td-mark-all-read", "BUTTON");
tdMarkAllRead.setAttribute("data-td-mark-all-read", "1");
tdUnreadBar.appendChild(tdUnreadFilter);
tdUnreadBar.appendChild(tdMarkAllRead);
const tdTodayBtn = getEl("td-today-btn", "BUTTON");
const tdPrevBtn = getEl("td-prev-btn", "BUTTON");
const tdNextBtn = getEl("td-next-btn", "BUTTON");
const tdSecNeeds = getEl("td-sec-needs", "SECTION");
const tdCntNeeds = getEl("td-cnt-needs", "SPAN");
const tdListNeeds = getEl("td-list-needs", "DIV");
const tdSecRecent = getEl("td-sec-recent", "SECTION");
const tdCntRecent = getEl("td-cnt-recent", "SPAN");
const tdRecentAttnFilter = getEl("td-recent-attn-filter", "BUTTON");
tdRecentAttnFilter.setAttribute("data-td-filter-attn", "1");
const tdListRecent = getEl("td-list-recent", "OL");
const tdMoreRecent = getEl("td-more-recent", "BUTTON");
tdMoreRecent.setAttribute("data-td-toggle-sec", "recent");
const tdCollapseRecent = getEl("td-collapse-recent", "BUTTON");
tdCollapseRecent.setAttribute("data-td-collapse-sec", "recent");
const tdSecDone = getEl("td-sec-done", "SECTION");
const tdCntDone = getEl("td-cnt-done", "SPAN");
const tdListDone = getEl("td-list-done", "DIV");
const tdMoreDone = getEl("td-more-done", "BUTTON");
tdMoreDone.setAttribute("data-td-toggle-sec", "done");
const tdCollapseDone = getEl("td-collapse-done", "BUTTON");
tdCollapseDone.setAttribute("data-td-collapse-sec", "done");
const tdSecTimers = getEl("td-sec-timers", "SECTION");
const tdCntTimers = getEl("td-cnt-timers", "SPAN");
const tdListTimers = getEl("td-list-timers", "OL");
const tdMoreTimers = getEl("td-more-timers", "BUTTON");
tdMoreTimers.setAttribute("data-td-toggle-sec", "timers");
const tdCollapseTimers = getEl("td-collapse-timers", "BUTTON");
tdCollapseTimers.setAttribute("data-td-collapse-sec", "timers");
const tdEmpty = getEl("td-empty", "DIV");
const tdQuiet = getEl("td-quiet", "DIV");
const tdQuietBtn = getEl("td-quiet-btn", "BUTTON");
const tdQuietList = getEl("td-quiet-list", "UL");
const tdQuietMoreRow = getEl("td-quiet-more-row", "DIV");
const tdQuietMore = getEl("td-quiet-more", "BUTTON");
const tdQuietCollapse = getEl("td-quiet-collapse", "BUTTON");
const tdPawFoot = getEl("td-paw-foot", "FOOTER");
const tdAskSummaryBtn = getEl("td-ask-summary-btn", "BUTTON");
const tdAskSummaryLbl = getEl("td-ask-summary-lbl", "SPAN");

for (const child of [
  tdEyebrow, tdDateTitle, tdDateSub, tdUnreadBar, tdTodayBtn, tdPrevBtn, tdNextBtn, tdBody,
  tdSecNeeds, tdSecRecent, tdSecDone, tdSecTimers, tdEmpty, tdQuiet, tdPawFoot, tdAskSummaryBtn,
]) {
  todayPane.appendChild(child);
}
tdSecNeeds.appendChild(tdListNeeds);
tdSecRecent.appendChild(tdRecentAttnFilter);
tdSecRecent.appendChild(tdListRecent);
tdSecRecent.appendChild(tdMoreRecent);
tdSecRecent.appendChild(tdCollapseRecent);
tdSecDone.appendChild(tdListDone);
tdSecDone.appendChild(tdMoreDone);
tdSecDone.appendChild(tdCollapseDone);
tdSecTimers.appendChild(tdListTimers);
tdSecTimers.appendChild(tdMoreTimers);
tdSecTimers.appendChild(tdCollapseTimers);
viewerEl.appendChild(todayPane);

const docListeners = new Map();
const docSubBySel = new Map();
const doc = {
  hidden: false,
  visibilityState: "visible",
  activeElement: null,
  hasFocus() { return !this.hidden; },
  body: new El("body", "BODY"),
  documentElement: new El("html", "HTML"),
  createElement: (tag) => new El("", tag),
  createTextNode: (t) => ({ nodeType: 3, textContent: String(t || "") }),
  createDocumentFragment: () => new El("", "FRAG"),
  getElementById: (id) => getEl(id),
  querySelector(sel) {
    if (sel === "#v-collie > .viewer" || sel === "#v-collie > .viewer.chatbg" || sel === "#v-collie .viewer.chatbg") return viewerEl;
    if (sel === "dialog[open]") return null;
    if (sel.includes(":focus") || sel.includes(".flash") || sel.includes("[data-id=")) return null;
    const m = String(sel || "").match(/^#([a-zA-Z0-9_-]+)$/);
    if (m) return getEl(m[1]);
    if (!docSubBySel.has(sel)) docSubBySel.set(sel, new El("", "DIV"));
    return docSubBySel.get(sel);
  },
  querySelectorAll() { return []; },
  addEventListener(t, fn) { if (!docListeners.has(t)) docListeners.set(t, []); docListeners.get(t).push(fn); },
  removeEventListener() {},
};

const apiPosts = [];
const topicViewFetches = [];
let topicViewResponder = null;
let chatReadFailMode = "";
const lsMap = new Map();
const winListeners = new Map();
const loc = { hash: "#/collie", pathname: "/", search: "", origin: "http://127.0.0.1:17799", href: "http://127.0.0.1:17799/#/collie" };
const sandbox = {
  console,
  setTimeout: (fn, ms) => { const t = setTimeout(fn, ms); t.unref?.(); return t; },
  clearTimeout, setInterval: () => 1, clearInterval() {},
  requestAnimationFrame: (fn) => { fn(0); return 1; }, cancelAnimationFrame() {},
  URL, URLSearchParams, Intl, Date, Math, JSON, Map, Set, Array, Object, Promise, Error, RegExp, Number, String, Boolean,
  document: doc, location: loc,
  history: { state: {}, replaceState(_s, _t, u) { const i = String(u).indexOf("#"); if (i >= 0) loc.hash = String(u).slice(i); }, pushState() {} },
  navigator: { userAgent: "Mozilla/5.0 (iPhone)" },
  localStorage: {
    getItem: (k) => (lsMap.has(k) ? lsMap.get(k) : null),
    setItem: (k, v) => { lsMap.set(String(k), String(v)); },
    removeItem: (k) => { lsMap.delete(String(k)); },
  },
  sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  matchMedia: (q) => ({
    matches: String(q || "").includes("760px") ? sandbox.innerWidth <= 760 : false,
    addEventListener() {}, removeEventListener() {},
  }),
  ResizeObserver: class { observe() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} disconnect() {} },
  EventSource: class { close() {} },
  HTMLElement: class {},
  CSS: { supports: () => false, escape: (s) => String(s) },
  innerWidth: 390,
  innerHeight: 844,
  performance: { now: () => Date.now() },
  Event: class { constructor(t) { this.type = t; } },
  CustomEvent: class { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
  addEventListener(t, fn) { if (!winListeners.has(t)) winListeners.set(t, []); winListeners.get(t).push(fn); },
  removeEventListener() {},
  dispatchEvent(ev) { for (const fn of [...(winListeners.get(ev.type) || [])]) fn(ev); return true; },
  fetch: async (url, opts) => {
    const u = String(url);
    if (opts && opts.method === "POST") {
      apiPosts.push({ url: u, body: opts.body ? JSON.parse(opts.body) : null });
    }
    if (u === "/api/chat/read") {
      if (chatReadFailMode === "network") {
        throw new Error("network offline");
      }
      if (chatReadFailMode === "http500") {
        return {
          ok: false, status: 500,
          headers: { get: () => "application/json" },
          text: async () => JSON.stringify({ error: "temporary outage" }),
          json: async () => ({ error: "temporary outage" }),
        };
      }
      const b = opts?.body ? JSON.parse(opts.body) : {};
      const cursors = {};
      for (const k of Array.isArray(b.topic_keys) ? b.topic_keys : []) cursors[k] = b.entry_id || "";
      const scoped = Array.isArray(b.topic_keys) && b.topic_keys.length > 0 && !b.advance_global && !b.timeline_only;
      const resp = {
        ok: true,
        last_read_entry_id: scoped ? "e50" : (b.entry_id || ""),
        topic_read_floor: scoped ? "e50" : (b.entry_id || ""),
        ...(Object.keys(cursors).length ? { topic_read_cursors: cursors } : {}),
        changed: true,
      };
      return {
        ok: true, status: 200,
        headers: { get: () => "application/json" },
        text: async () => JSON.stringify(resp),
        json: async () => resp,
      };
    }
    if (u.startsWith("/api/super/topics/view")) {
      topicViewFetches.push(u);
      const q = new URL("http://localhost" + u).searchParams;
      const ent = q.get("entry") || "";
      const resp = topicViewResponder ? topicViewResponder(ent, q) : {
        topic: { root_id: ent || "e200", latest_id: ent || "e200", latest_role: "collie", total_count: 1, entry_ids: [ent || "e200"], topic: "" },
        entries: [{ id: ent || "e200", role: "collie", text: "Fetched reply", at: "2026-12-27T02:20:00.000Z" }],
        has_older: false,
        has_newer: false,
      };
      return {
        ok: true, status: 200,
        headers: { get: () => "application/json" },
        text: async () => JSON.stringify(resp),
        json: async () => resp,
      };
    }
    if (u.includes("/ask")) {
      const resp = { asking: true, question: "Allow shell command?", choices: ["Allow", "Deny"] };
      return {
        ok: true, status: 200,
        headers: { get: () => "application/json" },
        text: async () => JSON.stringify(resp),
        json: async () => resp,
      };
    }
    return {
      ok: true, status: 200,
      headers: { get: () => "application/json" },
      text: async () => "{}",
      json: async () => ({}),
    };
  },
};
sandbox.window = sandbox;
sandbox.globalThis = sandbox;
sandbox.self = sandbox;

const marker = "boot();";
const idx = appSrc.lastIndexOf(marker);
assert.ok(idx > 0, "boot() marker not found");
const hookSrc = [
  "window.__TU = {",
  "  init(opts = {}) {",
  "    view = 'collie';",
  "    cachePreAuth = false;",
  "    hydratedFromCache = !!opts.hydratedFromCache;",
  "    liveSuperSynced = opts.liveSuperSynced !== undefined ? !!opts.liveSuperSynced : true;",
  "    todayViewActive = true;",
  "    todayViewDate = '';",
  "    _todayServerTodayYMD = opts.date || '2026-12-27';",
  "    readCursorId = opts.readCursorId || 'e10';",
  "    serverReadCursorId = opts.readCursorId || 'e10';",
  "    sessionUnreadMarkerId = opts.sessionUnreadMarkerId || '';",
  "    trFl = ''; trSrvFl = ''; trCur = Object.create(null); trSrv = Object.create(null);",
  "    state.agents = opts.agents || [];",
  "    ext = opts.ext || [];",
  "    sup.entries = opts.entries || [];",
  "    sup.topics = opts.topics || [];",
  "    sup.threads = opts.threads || [];",
  "    sup.pending = opts.pending || [];",
  "    activeThreadRoot = null;",
  "    tdEntries = [];",
  "    _threadTopicDetail = null;",
  "    tdRootFetchTried.clear();",
  "    _topicInfoCache = null;",
  "    _todayRenderedSig = '';",
  "    _todayNeedsSig = '';",
  "    _todayData = null;",
  "    _todayMarkAllBusy = false;",
  "  },",
  "  renderTodayView,",
  "  exitTodayView,",
  "  renderTodayDoneCard,",
  "  renderTodayRecentRow,",
  "  renderTodayNeedCard,",
  "  resolveTodayRecentView,",
  "  resolveTodayDoneView,",
  "  markTodayAllRead,",
  "  markTopicRead,",
  "  enterTopicFilter,",
  "  isTopicUnread,",
  "  isTodayItemUnread,",
  "  isTodayNeedEntryUnread,",
  "  todayRenderSig,",
  "  todayItemFp,",
  "  getState: () => ({",
  "    unreadOnly: _todayUnreadOnly,",
  "    attnOnly: _todayRecentAttnOnly,",
  "    markAllBusy: _todayMarkAllBusy,",
  "    activeThreadRoot,",
  "    topicReadGen: _topicReadGen,",
  "    readCursorId,",
  "    serverReadCursorId,",
  "    sessionUnreadMarkerId,",
  "    trFl,",
  "    trCur: { ...trCur },",
  "    trSrv: { ...trSrv },",
  "    todayData: _todayData,",
  "    renderedSig: _todayRenderedSig,",
  "  }),",
  "};",
].join("\n");

vm.runInNewContext(i18nSrc, sandbox, { filename: "i18n.js" });
vm.runInNewContext(cacheSrc, sandbox, { filename: "cache.js" });
vm.runInNewContext(appSrc.slice(0, idx) + hookSrc + appSrc.slice(idx + marker.length), sandbox, { filename: "app.js" });

const U = sandbox.__TU;

const extractDataKeys = (html) => {
  const out = [];
  const re = /data-td-key="([^"]+)"/g;
  let m;
  while ((m = re.exec(String(html || ""))) !== null) out.push(m[1]);
  return out;
};

(async () => {
  sandbox.CollieI18n.setLang("zh");

  const mkPayload = (recent, done, timers = [], quiet = []) => ({
    date: "2026-12-27",
    is_today: true,
    prev_date: "2026-12-26",
    recent,
    done,
    remaining_timers: timers,
    quiet,
    stats: {
      recent_count: recent.length,
      done_count: done.length,
      remaining_timer_count: timers.length,
      quiet_count: quiet.length,
      wrapped_up: done.length > 0 && recent.length === 0,
    },
  });

  // ── 1. Full-card unread parity: attn, running, done, and mobile pending needs ──
  const nowIso = "2026-12-27T02:15:00.000Z";
  U.init({
    readCursorId: "e50",
    sessionUnreadMarkerId: "e95",
    hydratedFromCache: true,
    liveSuperSynced: false,
    agents: [
      { name: "stray-agent", pane_id: "p-stray-1", status: "blocked", cwd: "/tmp/work", updated: nowIso },
    ],
    entries: [
      { id: "e50", role: "collie", text: "Older update", topic: "Old Topic", at: "2026-12-26T20:00:00.000Z" },
      { id: "e94", role: "user", text: "Yesterday thread", topic: "Yesterday Thread", at: "2026-12-26T22:00:00.000Z" },
      { id: "e95", role: "collie", text: "Non-today unread reply in main chat", topic: "Yesterday Thread", re: { entry: "e94" }, at: "2026-12-26T22:05:00.000Z" },
      { id: "e100", role: "user", text: "Check rollout plan", topic: "Rollout Gate", at: "2026-12-27T02:10:00.000Z" },
      { id: "e101", role: "collie", text: "Ready to promote staging build?", topic: "Rollout Gate", re: { entry: "e100" }, at: nowIso, options: ["Approve", "Hold"] },
      { id: "e120", role: "collie", text: "Bench report archived.", topic: "Bench Report", at: nowIso },
      { id: "e125", role: "collie", text: "Fresh main chat message outside Today", at: nowIso },
    ],
    topics: [
      { root_id: "e94", topic: "Yesterday Thread", latest_id: "e95", unread: true },
      { root_id: "e100", topic: "Rollout Gate", latest_id: "e101", unread: true },
    ],
    pending: [
      { id: "e101", topic: "Rollout Gate", summary: "Confirm staging rollout", at: nowIso, options: ["Approve", "Hold"] },
    ],
  });

  const doneUnreadHtml = U.renderTodayDoneCard({
    root_id: "e120", latest_id: "e120", topic: "Bench Report", title: "Bench Report",
    time: "10:15", summary: "Latency report ready.", status: "done", unread: true,
  });
  assert.ok(doneUnreadHtml.includes("td-done-card td-row is-done is-unread"), "renderTodayDoneCard applies .is-unread when item.unread===true");
  assert.ok(doneUnreadHtml.includes("td-unread-dot"), "unread done card renders warm-orange unread dot");

  const doneReadHtml = U.renderTodayDoneCard({
    root_id: "e110", latest_id: "e110", topic: "Archive Sync", title: "Archive Sync",
    time: "09:30", summary: "Synced cleanly.", status: "done", unread: false,
  });
  assert.ok(doneReadHtml.includes("td-done-card td-row is-done is-read"), "read done card carries .is-read");
  assert.ok(!doneReadHtml.includes("is-unread") && !doneReadHtml.includes("td-unread-dot"), "read done card omits .is-unread and dot");

  const attnUnreadHtml = U.renderTodayRecentRow({
    root_id: "e100", latest_id: "e101", topic: "Rollout Gate", title: "Rollout Gate",
    time: "10:15", summary: "Awaiting confirmation.", status: "attn", unread: true,
  });
  assert.ok(attnUnreadHtml.includes('class="td-stream-item is-attn is-unread"'), "attn status must NOT swallow item.unread");
  assert.ok(attnUnreadHtml.includes("td-unread-dot") && attnUnreadHtml.includes("td-st-tag is-attn"), "unread attn row keeps both unread dot and attn tag");

  const runningUnreadHtml = U.renderTodayRecentRow({
    root_id: "e102", latest_id: "e103", topic: "Cache Warmup", title: "Cache Warmup",
    time: "10:12", summary: "Replaying read traffic.", status: "running", unread: true,
  });
  assert.ok(runningUnreadHtml.includes('class="td-stream-item is-running is-unread"'), "running status must NOT swallow item.unread");
  assert.ok(runningUnreadHtml.includes("td-unread-dot") && runningUnreadHtml.includes("td-st-tag is-running"), "unread running row keeps both unread dot and running tag");

  const attnReadHtml = U.renderTodayRecentRow({
    root_id: "e90", latest_id: "e91", topic: "Reviewed Blocker", title: "Reviewed Blocker",
    time: "09:40", summary: "Already seen.", status: "attn", unread: false,
  });
  assert.ok(attnReadHtml.includes('class="td-stream-item is-attn is-read"'), "read attn row carries .is-read without .is-unread");
  assert.ok(!attnReadHtml.includes("td-unread-dot"), "read attn row omits unread dot");

  // Needs cards without boolean unread (stray-pane / stray-ext / ask) must NOT receive .is-read dimming.
  const strayNeedHtml = U.renderTodayNeedCard({ id: "stray-p:p1", kind: "stray-pane", paneId: "p1", title: "Local Shell", tag: "散养 · 等你确认", summary: "~/repo" });
  const extNeedHtml = U.renderTodayNeedCard({ id: "stray-x:x1", kind: "stray-ext", extId: "x1", title: "CLI Session", tag: "散养 · 等你确认", summary: "codex" });
  const askNeedHtml = U.renderTodayNeedCard({ id: "ask:p2", kind: "ask", paneId: "p2", title: "Terminal Approval", tag: "终端审批", summary: "Run migrations?" });
  for (const [label, html] of [["stray-pane", strayNeedHtml], ["stray-ext", extNeedHtml], ["ask", askNeedHtml]]) {
    assert.ok(!html.includes("is-read") && !html.includes("is-unread") && !html.includes("td-unread-dot"), label + " without boolean unread must NOT be dimmed with .is-read");
  }
  const pendingReadNeedHtml = U.renderTodayNeedCard({ id: "e99", kind: "pending-jump", entryId: "e99", title: "Seen Decision", summary: "Already read", unread: false });
  assert.ok(pendingReadNeedHtml.includes("td-need-card is-jump is-read") && !pendingReadNeedHtml.includes("td-unread-dot"), "pending card with explicit unread:false carries .is-read");
  const pendingUnreadNeedHtml = U.renderTodayNeedCard({ id: "e101", kind: "pending-jump", entryId: "e101", title: "Fresh Decision", summary: "Unread", unread: true });
  assert.ok(pendingUnreadNeedHtml.includes("td-need-card is-jump is-unread") && pendingUnreadNeedHtml.includes("td-unread-dot"), "pending card with explicit unread:true carries .is-unread and dot");

  // Live fingerprint detects unread flip even when status stays "attn" or "done".
  assert.notEqual(
    U.todayItemFp("recent", { root_id: "e100", status: "attn", unread: true, title: "X" }),
    U.todayItemFp("recent", { root_id: "e100", status: "attn", unread: false, title: "X" }),
    "recent fingerprint must distinguish unread flip under status=attn",
  );
  assert.notEqual(
    U.todayItemFp("done", { root_id: "e120", status: "done", unread: true, title: "Y" }),
    U.todayItemFp("done", { root_id: "e120", status: "done", unread: false, title: "Y" }),
    "done fingerprint must distinguish unread flip",
  );

  // ── 2. Top "未读 N" filter pill + "全部标已读" + zh/en i18n ──
  const mixedPayload = mkPayload(
    [
      { root_id: "e100", latest_id: "e101", topic: "Rollout Gate", title: "Rollout Gate", time: "10:15", summary: "Confirm staging rollout", status: "attn", unread: true },
      { root_id: "e102", latest_id: "e103", topic: "Cache Warmup", title: "Cache Warmup", time: "10:12", summary: "Worker running checks", status: "running", unread: true },
      { root_id: "e80", latest_id: "e81", topic: "CI Lint Cleanup", title: "CI Lint Cleanup", time: "09:50", summary: "All lint rules green.", status: "active", unread: false },
    ],
    [
      { root_id: "e120", latest_id: "e120", topic: "Bench Report", title: "Bench Report", time: "10:10", summary: "Latency report archived.", status: "done", unread: true },
      { root_id: "e70", latest_id: "e71", topic: "Docs Refresh", title: "Docs Refresh", time: "09:00", summary: "Updated guides.", status: "done", unread: false },
    ],
    [{ id: "tm1", time: "18:00", next_run: "2026-12-27T10:00:00Z", title: "Evening check", spec: "at 18:00" }],
    [{ id: "q1", kind: "custom", title: "Drift patrol", time: "08:00", status: "silent", reason_kind: "silent_run" }],
  );

  U.renderTodayView(mixedPayload);
  assert.equal(tdUnreadBar.hidden, false, "unread bar shows when unread > 0");
  assert.equal(tdUnreadFilter.hidden, false, "unread filter pill shows when unread > 0");
  assert.equal(tdUnreadFilter.getAttribute("aria-pressed"), "false");
  assert.ok(tdUnreadFilter.innerHTML.includes("未读 3"), "zh unread pill displays exact total unread count (2 recent + 1 done = 3)");
  assert.equal(tdMarkAllRead.hidden, false, "mark-all-read button shows alongside unread pill");
  assert.equal(tdMarkAllRead.textContent, "全部标已读", "zh mark-all-read button localized");
  assert.equal(tdSecNeeds.hidden, false, "mobile needs section shows pending decision");
  assert.ok(tdListNeeds.innerHTML.includes("td-need-card is-inline is-unread") && tdListNeeds.innerHTML.includes("td-unread-dot"), "unread mobile pending need card carries .is-unread and unread dot");
  assert.ok(tdListNeeds.innerHTML.includes('class="td-need-card is-stray"'), "blocked stray agent need card in live list must NOT carry .is-read");

  // Switch to English -> pill & mark-all-read localize immediately.
  sandbox.CollieI18n.setLang("en");
  sandbox.dispatchEvent({ type: "collie:lang" });
  assert.ok(tdUnreadFilter.innerHTML.includes("Unread 3"), "en unread pill displays Unread 3");
  assert.equal(tdMarkAllRead.textContent, "Mark all read", "en mark-all-read button displays Mark all read");
  sandbox.CollieI18n.setLang("zh");
  sandbox.dispatchEvent({ type: "collie:lang" });

  // Toggle "未读 3" ON -> shows ONLY unread items across recent + done, hides non-unread sections.
  tdUnreadFilter.dispatchEvent({ type: "click" });
  assert.equal(U.getState().unreadOnly, true);
  assert.equal(tdUnreadFilter.getAttribute("aria-pressed"), "true");
  assert.deepEqual(extractDataKeys(tdListRecent.innerHTML), ["e100", "e102"], "unread filter keeps only unread recent items");
  assert.deepEqual(extractDataKeys(tdListDone.innerHTML), ["e120"], "unread filter keeps only unread done cards");
  assert.equal(tdCntRecent.textContent, "02", "recent counter reflects filtered unread count");
  assert.equal(tdCntDone.textContent, "01", "done counter reflects filtered unread count");
  assert.equal(tdSecTimers.hidden, true, "timers hide during unread-only filter");
  assert.equal(tdQuiet.hidden, true, "quiet patrol hides during unread-only filter");
  assert.equal(tdSecNeeds.hidden, true, "mobile needs zone hides during unread-only filter to avoid duplicate rows");

  // Clicking "只看等我" while unread-only is active switches cleanly (mutually exclusive).
  tdRecentAttnFilter.dispatchEvent({ type: "click" });
  assert.equal(U.getState().unreadOnly, false, "enabling Needs-you filter clears unread-only filter");
  assert.equal(U.getState().attnOnly, true);
  tdRecentAttnFilter.dispatchEvent({ type: "click" });
  assert.equal(U.getState().attnOnly, false);

  // Toggle "未读 3" ON then OFF restores full Today view.
  tdUnreadFilter.dispatchEvent({ type: "click" });
  assert.equal(U.getState().unreadOnly, true);
  tdUnreadFilter.dispatchEvent({ type: "click" });
  assert.equal(U.getState().unreadOnly, false);
  assert.equal(tdUnreadFilter.getAttribute("aria-pressed"), "false");
  assert.deepEqual(extractDataKeys(tdListRecent.innerHTML), ["e100", "e102", "e80"]);
  assert.deepEqual(extractDataKeys(tdListDone.innerHTML), ["e120", "e70"]);
  assert.equal(tdSecTimers.hidden, false, "timers restore after clearing unread filter");
  assert.equal(tdQuiet.hidden, false, "quiet patrol restores after clearing unread filter");
  assert.equal(tdSecNeeds.hidden, false, "mobile needs restores after clearing unread filter");

  // ── 3. Scoped "全部标已读": offline/500 failure must NOT advance watermarks & stays retryable;
  //       on success sends explicit topic_keys (works even when !liveSuperSynced) and NEVER touches main readCursorId/sessionUnreadMarkerId ──
  const flushAsync = async () => {
    for (let i = 0; i < 6; i++) await new Promise((r) => setImmediate(r));
  };

  // 3a. Network failure while unread filter is active -> zero local mutation, button re-enabled, retryable!
  apiPosts.length = 0;
  chatReadFailMode = "network";
  tdUnreadFilter.dispatchEvent({ type: "click" });
  assert.equal(U.getState().unreadOnly, true);
  tdMarkAllRead.dispatchEvent({ type: "click" });
  await flushAsync();
  assert.equal(apiPosts.length, 1, "failed offline attempt still dispatches POST /api/chat/read");
  assert.equal(U.getState().markAllBusy, false, "busy flag resets after network failure");
  assert.equal(tdMarkAllRead.disabled, false, "mark-all-read button re-enables for retry after failure");
  assert.equal(tdMarkAllRead.getAttribute("aria-busy"), null, "aria-busy clears after failure");
  assert.equal(U.getState().unreadOnly, true, "failed mark-all-read keeps active unread filter intact");
  assert.equal(tdUnreadBar.hidden, false, "failed mark-all-read keeps unread bar visible");
  assert.equal(U.getState().readCursorId, "e50", "failed mark-all-read leaves readCursorId untouched");
  assert.equal(U.getState().sessionUnreadMarkerId, "e95", "failed mark-all-read leaves sessionUnreadMarkerId untouched");
  assert.equal(Object.keys(U.getState().trCur).length, 0, "failed mark-all-read must NOT advance local trCur");
  assert.equal(Object.keys(U.getState().trSrv).length, 0, "failed mark-all-read must NOT advance local trSrv");
  assert.ok(tdListRecent.innerHTML.includes("is-unread") && tdListDone.innerHTML.includes("is-unread"), "items remain unread after failed attempt");

  // 3b. HTTP 500 failure also refuses to advance watermarks or deadlock.
  chatReadFailMode = "http500";
  tdMarkAllRead.dispatchEvent({ type: "click" });
  await flushAsync();
  assert.equal(apiPosts.length, 2, "second retry after network failure is NOT deadlocked");
  assert.equal(Object.keys(U.getState().trCur).length, 0, "HTTP 500 must NOT advance local trCur");
  assert.equal(tdUnreadBar.hidden, false, "HTTP 500 keeps unread bar visible for retry");

  // 3c. Recovery -> retry succeeds even with hydratedFromCache=true & liveSuperSynced=false,
  //     sends explicit topic_keys ONLY for Today's unread topics, and preserves Main chat unread anchor & non-Today topic!
  chatReadFailMode = "";
  tdMarkAllRead.dispatchEvent({ type: "click" });
  await flushAsync();

  assert.equal(apiPosts.length, 3, "retry after network recovery dispatches fresh POST /api/chat/read");
  const okPost = apiPosts[2];
  assert.equal(okPost.url, "/api/chat/read");
  assert.equal(okPost.body?.entry_id, "e120", "scoped mark-all-read sends max Today unread entry_id e120");
  assert.ok(Array.isArray(okPost.body?.topic_keys) && okPost.body.topic_keys.length > 0, "must send explicit non-empty topic_keys");
  assert.ok(!okPost.body?.advance_global && !okPost.body?.timeline_only, "must NOT set advance_global or timeline_only");
  for (const wantKey of ["rollout gate", "e100", "cache warmup", "e102", "bench report", "e120"]) {
    assert.ok(okPost.body.topic_keys.includes(wantKey), "topic_keys must include Today unread key: " + wantKey);
  }
  for (const forbidKey of ["yesterday thread", "e94", "e95", "e125", "ci lint cleanup", "e80", "docs refresh", "e70"]) {
    assert.ok(!okPost.body.topic_keys.includes(forbidKey), "topic_keys must NOT include non-Today or already-read key: " + forbidKey);
  }

  // Main chat global watermark & unread anchor MUST remain completely untouched!
  const stAfter = U.getState();
  assert.equal(stAfter.readCursorId, "e50", "Today mark-all-read MUST NOT advance main chat readCursorId");
  assert.equal(stAfter.serverReadCursorId, "e50", "Today mark-all-read MUST NOT advance serverReadCursorId");
  assert.equal(stAfter.sessionUnreadMarkerId, "e95", "Today mark-all-read MUST NOT clear main chat sessionUnreadMarkerId");
  assert.equal(stAfter.trFl, "e50", "topic floor stays frozen at e50 (never jumps to e120)");
  assert.equal(stAfter.trCur["rollout gate"], "e120", "Today unread topic Rollout Gate cursor converges to e120");
  assert.equal(stAfter.trCur["yesterday thread"], undefined, "non-Today topic Yesterday Thread cursor stays untouched");
  assert.equal(
    U.isTopicUnread(
      { rootId: "e94", topic: "Yesterday Thread", latest: { id: "e95", role: "collie" } },
      { root_id: "e94", topic: "Yesterday Thread", latest_id: "e95", unread: true },
    ),
    true,
    "non-Today topic Yesterday Thread MUST remain unread after Today mark-all-read",
  );
  assert.equal(
    U.isTopicUnread(
      { rootId: "e100", topic: "Rollout Gate", latest: { id: "e101", role: "collie" } },
      { root_id: "e100", topic: "Rollout Gate", latest_id: "e101", unread: true },
    ),
    false,
    "Today topic Rollout Gate becomes read after confirmed scoped mark-all-read",
  );

  // Today UI settles cleanly into quiet all-read state while keeping stray need card undimmed!
  assert.equal(stAfter.unreadOnly, false, "confirmed mark-all-read resets unread filter");
  assert.equal(tdUnreadBar.hidden, true, "unread bar hides cleanly once unread drops to 0");
  assert.equal(tdUnreadFilter.hidden, true, "unread filter pill hides when unread === 0");
  assert.equal(tdUnreadFilter.innerHTML, "", "unread filter pill clears innerHTML when hidden");
  assert.equal(tdMarkAllRead.hidden, true, "mark-all-read button hides when unread === 0");
  assert.ok(!tdListRecent.innerHTML.includes("is-unread") && !tdListRecent.innerHTML.includes("td-unread-dot"), "all recent rows become read with no unread dots");
  assert.ok(!tdListDone.innerHTML.includes("is-unread") && !tdListDone.innerHTML.includes("td-unread-dot"), "all done cards become read with no unread dots");
  assert.ok(tdListNeeds.innerHTML.includes("td-need-card is-inline is-read"), "Collie pending decision card switches to .is-read once topic cursor advances");
  assert.ok(tdListNeeds.innerHTML.includes('class="td-need-card is-stray"'), "stray blocked card still has NO .is-read class after Today mark-all-read");
  assert.equal(tdSecTimers.hidden, false, "full Today sections restored cleanly after mark-all-read");

  // ── 4. Mobile cap=3 / cap=2 fold unread-first priority & buried-unread expand hint ──
  sandbox.innerWidth = 390;
  sandbox.innerHeight = 844;
  U.init({ readCursorId: "e10" });

  // 4a. Unread items originally at positions 4 & 5 float to front while preserving time-descending within each group.
  const foldPayloadA = mkPayload(
    [
      { root_id: "r1", latest_id: "r1", title: "Read 15:00", time: "15:00", summary: "s1", status: "active", unread: false },
      { root_id: "r2", latest_id: "r2", title: "Read 14:50", time: "14:50", summary: "s2", status: "active", unread: false },
      { root_id: "r3", latest_id: "r3", title: "Read 14:40", time: "14:40", summary: "s3", status: "active", unread: false },
      { root_id: "u1", latest_id: "u1", title: "Unread 14:30", time: "14:30", summary: "s4", status: "attn", unread: true },
      { root_id: "u2", latest_id: "u2", title: "Unread 14:10", time: "14:10", summary: "s5", status: "running", unread: true },
    ],
    [
      { root_id: "d1", latest_id: "d1", title: "Done Read 1", time: "13:00", summary: "ds1", status: "done", unread: false },
      { root_id: "d2", latest_id: "d2", title: "Done Read 2", time: "12:30", summary: "ds2", status: "done", unread: false },
      { root_id: "du1", latest_id: "du1", title: "Done Unread 1", time: "12:00", summary: "ds3", status: "done", unread: true },
      { root_id: "du2", latest_id: "du2", title: "Done Unread 2", time: "11:30", summary: "ds4", status: "done", unread: true },
    ],
  );
  U.renderTodayView(foldPayloadA);
  assert.deepEqual(extractDataKeys(tdListRecent.innerHTML), ["u1", "u2", "r1"], "mobile cap=3 floats unread recent items (u1, u2) ahead of read items in time order");
  assert.equal(tdMoreRecent.hidden, false);
  assert.ok(tdMoreRecent.innerHTML.includes("展开其余 2 项") && !tdMoreRecent.innerHTML.includes("未读"), "0 unread in fold uses plain expand copy");
  assert.equal(tdMoreRecent.classList.contains("has-unread"), false);

  assert.deepEqual(extractDataKeys(tdListDone.innerHTML), ["du1", "du2"], "mobile cap=2 floats unread done cards (du1, du2) to front");
  assert.ok(tdMoreDone.innerHTML.includes("展开其余 2 项") && !tdMoreDone.innerHTML.includes("未读"));

  // Expanding recent reveals the remaining read items in reverse-chronological order without duplicates.
  tdMoreRecent.dispatchEvent({ type: "click" });
  assert.deepEqual(extractDataKeys(tdListRecent.innerHTML), ["u1", "u2", "r1", "r2", "r3"], "expanding folded recent preserves unread-first then time-descending read order");
  tdMoreRecent.dispatchEvent({ type: "click" }); // collapse back to 3

  // 4b. More unread items than cap -> folded tail explicitly advertises "含 N 条未读" (zh & en).
  const foldPayloadB = mkPayload(
    [
      { root_id: "rb1", latest_id: "rb1", title: "Read Top", time: "15:20", summary: "x", status: "active", unread: false },
      { root_id: "ub1", latest_id: "ub1", title: "U1", time: "15:10", summary: "x", status: "unread", unread: true },
      { root_id: "ub2", latest_id: "ub2", title: "U2", time: "15:00", summary: "x", status: "attn", unread: true },
      { root_id: "ub3", latest_id: "ub3", title: "U3", time: "14:50", summary: "x", status: "running", unread: true },
      { root_id: "ub4", latest_id: "ub4", title: "U4", time: "14:40", summary: "x", status: "unread", unread: true },
      { root_id: "ub5", latest_id: "ub5", title: "U5", time: "14:30", summary: "x", status: "unread", unread: true },
    ],
    [
      { root_id: "dr1", latest_id: "dr1", title: "Done Read", time: "14:00", summary: "x", status: "done", unread: false },
      { root_id: "du1", latest_id: "du1", title: "Done U1", time: "13:50", summary: "x", status: "done", unread: true },
      { root_id: "du2", latest_id: "du2", title: "Done U2", time: "13:40", summary: "x", status: "done", unread: true },
      { root_id: "du3", latest_id: "du3", title: "Done U3", time: "13:30", summary: "x", status: "done", unread: true },
    ],
  );
  U.renderTodayView(foldPayloadB);
  assert.deepEqual(extractDataKeys(tdListRecent.innerHTML), ["ub1", "ub2", "ub3"], "top 3 visible are newest 3 unread items");
  assert.ok(tdMoreRecent.innerHTML.includes("展开其余 3 项（含 2 条未读）"), "folded recent expand label calls out 2 buried unread items in zh");
  assert.equal(tdMoreRecent.classList.contains("has-unread"), true, "recent expand button gets .has-unread emphasis");

  assert.deepEqual(extractDataKeys(tdListDone.innerHTML), ["du1", "du2"], "top 2 visible done cards are newest 2 unread cards");
  assert.ok(tdMoreDone.innerHTML.includes("展开其余 2 项（含 1 条未读）"), "folded done expand label calls out 1 buried unread item in zh");
  assert.equal(tdMoreDone.classList.contains("has-unread"), true, "done expand button gets .has-unread emphasis");

  // English localization of buried-unread expand labels.
  sandbox.CollieI18n.setLang("en");
  sandbox.dispatchEvent({ type: "collie:lang" });
  assert.ok(tdMoreRecent.innerHTML.includes("Show 3 more (2 unread)"), "en folded recent expand label calls out 2 unread");
  assert.ok(tdMoreDone.innerHTML.includes("Show 2 more (1 unread)"), "en folded done expand label calls out 1 unread");
  sandbox.CollieI18n.setLang("zh");

  // 4c. Large folded section (> 10 remaining with buried unreads) updates accurately across +10 steps.
  const manyRecent = Array.from({ length: 16 }, (_, i) => ({
    root_id: "m" + i,
    latest_id: "m" + i,
    title: "Item " + i,
    time: "14:" + String(59 - i).padStart(2, "0"),
    summary: "Summary " + i,
    status: i < 2 ? "active" : "unread",
    unread: i >= 2, // 14 unread, 2 read
  }));
  U.renderTodayView(mkPayload(manyRecent, []));
  assert.deepEqual(extractDataKeys(tdListRecent.innerHTML), ["m2", "m3", "m4"], "first 3 visible are newest unreads m2..m4");
  assert.ok(tdMoreRecent.innerHTML.includes("再看 10 项（还有 13 项 · 含 11 条未读）"), "stepped expand label reports 11 buried unread items");
  tdMoreRecent.dispatchEvent({ type: "click" }); // +10 -> 13 visible (m2..m14), 3 remaining (m15 unread, m0, m1 read)
  assert.equal(extractDataKeys(tdListRecent.innerHTML).length, 13);
  assert.ok(tdMoreRecent.innerHTML.includes("展开其余 3 项（含 1 条未读）"), "after +10 step, remaining buried unread count drops to 1");
  tdMoreRecent.dispatchEvent({ type: "click" }); // expand all 16
  assert.equal(extractDataKeys(tdListRecent.innerHTML).length, 16);
  assert.equal(tdMoreRecent.classList.contains("has-unread"), false, "expanded full list clears .has-unread on collapse label");

  // ── 5. Local read-cursor convergence on Today view, multi-hop need-card unread,
  //       localOnly stub cold-fetch, and immediate-mode cold fetch markTopicRead ──
  apiPosts.length = 0;
  topicViewFetches.length = 0;
  U.init({
    readCursorId: "e100",
    entries: [
      { id: "e100", role: "user", text: "Baseline", at: "2026-12-27T01:00:00.000Z" },
      { id: "e210", role: "collie", text: "Untagged peer reply", at: "2026-12-27T02:30:00.000Z" },
      { id: "e220", role: "user", text: "Multi-hop root", at: "2026-12-27T02:31:00.000Z" },
      { id: "e221", role: "collie", text: "Hop 1", re: { entry: "e220" }, at: "2026-12-27T02:32:00.000Z" },
      { id: "e222", role: "user", text: "Hop 2", re: { entry: "e221" }, at: "2026-12-27T02:33:00.000Z" },
      { id: "e223", role: "collie", text: "Hop 3 pending", re: { entry: "e222" }, at: "2026-12-27T02:34:00.000Z", options: ["Yes", "No"] },
      // Simulate an older entry present in memory as a 1-msg localOnly stub whose real thread root is e240.
      { id: "e241", role: "collie", text: "Untagged second turn in older window", re: { entry: "e240" }, at: "2026-12-27T02:35:00.000Z" },
    ],
    topics: [],
    pending: [],
  });
  const staleUntaggedPayload = mkPayload([
    { root_id: "e210", latest_id: "e210", topic: "", title: "Peer notice", time: "10:30", summary: "Untagged peer reply", status: "unread", unread: true },
  ], []);
  U.renderTodayView(staleUntaggedPayload);
  assert.equal(tdUnreadBar.hidden, false, "untagged item initially renders unread bar");
  assert.ok(tdUnreadFilter.innerHTML.includes("未读 1"), "untagged item initially counted as 未读 1");
  const sigBeforeRead = U.todayRenderSig(staleUntaggedPayload);

  // Marking the untagged row read via markTopicRead immediately clears unread even on the stale payload (zero flash/bounce).
  U.markTopicRead({ rootId: "e210", topic: "", totalCount: 1, latest: { id: "e210", role: "collie" }, list: [{ id: "e210", role: "collie" }] });
  await flushAsync();
  assert.equal(U.isTodayItemUnread(staleUntaggedPayload.recent[0]), false, "locally advanced trCur['e210'] immediately clears isTodayItemUnread on stale payload");
  assert.notEqual(U.todayRenderSig(staleUntaggedPayload), sigBeforeRead, "todayRenderSig must change when _topicReadGen bumps");
  U.renderTodayView(staleUntaggedPayload);
  assert.equal(tdUnreadBar.hidden, true, "re-rendering stale payload after local markTopicRead hides unread bar without bounce");
  assert.ok(!tdListRecent.innerHTML.includes("is-unread") && !tdListRecent.innerHTML.includes("td-unread-dot"), "stale payload row renders read with no orange dot or 未读 tag");

  // Multi-hop untagged pending need card clears unread when its root cursor (e220) covers e223.
  const byIdMulti = new Map([
    ["e220", { id: "e220", role: "user", text: "Multi-hop root" }],
    ["e221", { id: "e221", role: "collie", re: { entry: "e220" } }],
    ["e222", { id: "e222", role: "user", re: { entry: "e221" } }],
    ["e223", { id: "e223", role: "collie", re: { entry: "e222" } }],
  ]);
  assert.equal(U.isTodayNeedEntryUnread("e223", "", byIdMulti), true, "multi-hop untagged need card starts unread");
  U.markTopicRead({ rootId: "e220", topic: "", totalCount: 4, latest: { id: "e223", role: "collie" }, list: [{ id: "e223", role: "collie" }] });
  assert.equal(U.isTodayNeedEntryUnread("e223", "", byIdMulti), false, "multi-hop untagged need card becomes read once root cursor e220 reaches e223");

  // Opening a Today untagged row (rootId=e240, latestId=e241) when only e241 is in memory as a localOnly stub
  // must NOT skip cold fetch: it fetches /api/super/topics/view?entry=e241 and marks canonical root e240 read.
  topicViewResponder = (ent) => {
    if (ent === "e241") {
      return {
        topic: { root_id: "e240", latest_id: "e241", latest_role: "collie", total_count: 2, entry_ids: ["e240", "e241"], topic: "" },
        entries: [
          { id: "e240", role: "user", text: "Question", at: "2026-12-27T02:34:00.000Z" },
          { id: "e241", role: "collie", text: "Untagged second turn in older window", re: { entry: "e240" }, at: "2026-12-27T02:35:00.000Z" },
        ],
        has_older: false,
        has_newer: false,
      };
    }
    if (ent === "e261") {
      return {
        topic: { root_id: "e260", latest_id: "e261", latest_role: "collie", total_count: 2, entry_ids: ["e260", "e261"], topic: "Cold Mobile Topic" },
        entries: [
          { id: "e260", role: "user", text: "Cold start", topic: "Cold Mobile Topic", at: "2026-12-27T02:36:00.000Z" },
          { id: "e261", role: "collie", text: "Cold reply", topic: "Cold Mobile Topic", re: { entry: "e260" }, at: "2026-12-27T02:37:00.000Z" },
        ],
        has_older: false,
        has_newer: false,
      };
    }
    return null;
  };
  apiPosts.length = 0;
  topicViewFetches.length = 0;
  U.enterTopicFilter("e240", "e241", "e241", { fallbackTopic: "" });
  await flushAsync();
  assert.ok(topicViewFetches.some((u) => u.includes("entry=e241")), "localOnly stub with mismatched rootId must trigger cold fetch");
  assert.equal(U.getState().activeThreadRoot, "e240", "staged cold fetch commits canonical root e240");
  assert.equal(U.getState().trCur["e240"], "e241", "markTopicRead advances canonical root cursor e240 -> e241");
  assert.ok(apiPosts.some((p) => p.url === "/api/chat/read" && p.body?.entry_id === "e241" && p.body?.topic_keys?.includes("e240")), "POST /api/chat/read sends canonical root key e240");

  // Immediate cold open (mobile notebook path) must still call markTopicRead once ensureTopicSliceLoaded returns!
  apiPosts.length = 0;
  topicViewFetches.length = 0;
  U.enterTopicFilter("e260", "", "e261", { defaultBottom: true, fallbackTopic: "Cold Mobile Topic", immediate: true });
  await flushAsync();
  assert.ok(topicViewFetches.some((u) => u.includes("entry=e261")), "immediate cold open triggers ensureTopicSliceLoaded");
  assert.equal(U.getState().trCur["cold mobile topic"], "e261", "ensureTopicSliceLoaded marks fetched cold topic read");
  assert.equal(U.getState().trCur["e260"], "e261", "ensureTopicSliceLoaded marks fetched cold root read");
  assert.ok(apiPosts.some((p) => p.url === "/api/chat/read" && p.body?.entry_id === "e261" && p.body?.topic_keys?.includes("cold mobile topic")), "immediate cold open dispatches POST /api/chat/read once slice arrives");

  U.exitTodayView({ immediate: true });
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`
	if out, err := runNodeScript(t, ".", script, appJSPath); err != nil {
		t.Fatalf("Today unread UI runtime test failed: %v\n%s", err, string(out))
	}
}
