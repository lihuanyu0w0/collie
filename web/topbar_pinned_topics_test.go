package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTopbarPinnedTopicsContractsAndRuntime verifies the topbar pinned-topic
// quick-switch bar: single source of truth from Notebook pins, frameless bare
// items with 3px status dots in main view (no "All" button/divider), single
// active light-gray capsule with always-visible x, temporary rightmost capsule
// for unpinned topics, 4-item desktop cap & 3-tier responsive degradation
// (>1000px / 761-1000px / <=760px + coarse touch), input-focus Esc guard,
// light desktop contextmenu unpin, and docs/demo sync.
func TestTopbarPinnedTopicsContractsAndRuntime(t *testing.T) {
	t.Parallel()

	appJS := string(AppJS())
	appCSS := string(AppCSS())
	htmlBytes, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	htmlSrc := string(htmlBytes)
	i18nBytes, err := os.ReadFile("i18n.js")
	if err != nil {
		t.Fatalf("read web/i18n.js: %v", err)
	}
	i18nSrc := string(i18nBytes)

	demoDir := filepath.Join("..", "docs", "demo")
	demoHTMLBytes, err := os.ReadFile(filepath.Join(demoDir, "index.html"))
	if err != nil {
		t.Fatalf("read docs/demo/index.html: %v", err)
	}
	demoCSSBytes, err := os.ReadFile(filepath.Join(demoDir, "app.css"))
	if err != nil {
		t.Fatalf("read docs/demo/app.css: %v", err)
	}
	demoJSBytes, err := os.ReadFile(filepath.Join(demoDir, "app.js"))
	if err != nil {
		t.Fatalf("read docs/demo/app.js: %v", err)
	}

	// 1. Static HTML & i18n contracts (single DOM, unified far-left < back, direct capsule pin, slim 2-item menu, no x, no "All")
	for _, pair := range [][2]string{{"web/index.html", htmlSrc}, {"docs/demo/index.html", string(demoHTMLBytes)}} {
		label, src := pair[0], pair[1]
		for _, want := range []string{
			`id="tsb-mob-back"`,
			`<span class="tc-active" id="tc-active" hidden>`,
			`id="tsb-pin-btn"`,
			`id="tc-ctx-menu"`,
			`id="tc-ctx-pin"`,
			`id="tc-ctx-rename"`,
		} {
			if !strings.Contains(src, want) {
				t.Fatalf("%s missing required topbar pinned-topic markup %q", label, want)
			}
		}
		// Ensure single DOM: only one #topic-crumb, no redundant "全部" button, no ambiguous x button, no pin item inside ··· menu.
		if strings.Count(src, `id="topic-crumb"`) != 1 {
			t.Fatalf("%s must contain exactly one #topic-crumb (zero duplicate DOM)", label)
		}
		for _, forbidden := range []string{`id="tc-all-btn"`, `class="tc-all-btn"`, `id="tsb-exit-btn"`, `id="tsb-act-pin"`} {
			if strings.Contains(src, forbidden) {
				t.Fatalf("%s must not contain removed/forbidden markup %q", label, forbidden)
			}
		}
	}
	for _, want := range []string{`"topic.pinnedStripAria": "已固定话题"`, `"topic.pinnedStripAria": "Pinned topics"`} {
		if !strings.Contains(i18nSrc, want) {
			t.Fatalf("web/i18n.js missing %q", want)
		}
	}

	// 2. Static CSS contracts: 3px status dots, 1px zero-shadow neutral capsule, 3-tier responsive + iPad/iOS touch + safe-area
	for _, pair := range [][2]string{{"web/app.css", appCSS}, {"docs/demo/app.css", string(demoCSSBytes)}} {
		label, src := pair[0], pair[1]
		for _, want := range []string{
			"env(safe-area-inset-right, 0px)",
			".tc-pin-item {",
			"background: transparent;",
			"touch-action: manipulation;",
			".tc-pin-dot {",
			"width: 3px; height: 3px;",
			".tc-pin-dot.is-running { width: 5px; height: 5px; background: var(--sem-ok-dot); }",
			".tc-pin-dot.is-attn { width: 5px; height: 5px; background: var(--sem-warn-dot); }",
			".tc-pin-dot.is-idle { width: 3px; height: 3px;",
			".tc-active {",
			"border: 1px solid var(--line);",
			"background: var(--st-tint);",
			".tsb-pin-btn.is-pinned .tc-pin-head {",
			"html.tc-dragging",
			".topic-crumb[data-drop]::after",
			".tc-ctx-pop[popover] {",
			"@container collie-top (inline-size <= 840px)",
			".tc-pin-item.is-wide-only { display: none; }",
			"@container collie-top (inline-size < 580px)",
			"@media (max-width: 1000px)",
			"@media (max-width: 760px)",
			".topic-crumb:not(.is-active) { display: none; }",
			"@media (pointer: coarse)",
			".tc-pin-item { min-block-size: 36px;",
			".tc-active { min-block-size: 36px;",
			"@media (max-width: 760px) and (pointer: coarse)",
		} {
			if !strings.Contains(src, want) {
				t.Fatalf("%s missing required topbar pinned-topics CSS rule %q", label, want)
			}
		}
	}
	if !strings.Contains(string(demoJSBytes), "collectTopbarPinnedTopics") {
		t.Fatalf("docs/demo/app.js must be synced with web/js/17a-notebook-threads.js (run sh scripts/demo.sh)")
	}

	// 3. Real-structure DOM runtime VM suite
	tmpDir := t.TempDir()
	appJSPath := filepath.Join(tmpDir, "app.js")
	if err := os.WriteFile(appJSPath, []byte(appJS), 0o600); err != nil {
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
  const listeners = new Map();
  const subBySel = new Map();
  const styleProps = new Map();
  let popOpen = false;
  const el = {
    id, tagName: tag, hidden: false, _className: "", _html: "", textContent: "", value: "",
    title: "", placeholder: "", checked: false, disabled: false, open: false, inert: false, tabIndex: 0,
    isContentEditable: false,
    scrollTop: 0, scrollHeight: 1600, clientHeight: 600, clientWidth: 680, offsetWidth: 160, offsetHeight: 44,
    isConnected: true, dataset: {}, attrs: {}, children: [],
    style: {
      setProperty(k, v) { styleProps.set(k, String(v)); },
      removeProperty(k) { styleProps.delete(k); },
      getPropertyValue(k) { return styleProps.get(k) || ""; },
      _map: styleProps,
    },
    setAttribute(k, v) {
      this.attrs[k] = String(v);
      if (k === "class") this.classList._setFromString(v);
      if (k.startsWith("data-")) {
        const dk = k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
        this.dataset[dk] = String(v);
      }
    },
    getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; },
    hasAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k); },
    removeAttribute(k) { delete this.attrs[k]; },
    addEventListener(t, fn) {
      if (!listeners.has(t)) listeners.set(t, []);
      listeners.get(t).push(fn);
    },
    removeEventListener(t, fn) {
      const l = listeners.get(t);
      if (!l) return;
      const i = l.indexOf(fn);
      if (i >= 0) l.splice(i, 1);
    },
    dispatchEvent(ev) {
      const e = { defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, target: this, currentTarget: this, ...ev };
      let cur = this;
      while (cur) {
        e.currentTarget = cur;
        for (const fn of [...(cur._listeners?.get(e.type) || [])]) fn(e);
        if (ev.bubbles === false) break;
        cur = cur.parentNode || null;
      }
      return e;
    },
    _listeners: listeners,
    showPopover() {
      if (popOpen) return;
      popOpen = true;
      this.dispatchEvent({ type: "toggle", newState: "open", oldState: "closed", bubbles: false });
    },
    hidePopover() {
      if (!popOpen) return;
      popOpen = false;
      this.dispatchEvent({ type: "toggle", newState: "closed", oldState: "open", bubbles: false });
    },
    matches(sel) {
      if (sel === ":popover-open") return popOpen;
      if (sel === ".is-open") return this.classList.contains("is-open");
      if (sel === ".tc-pin-item") return this.classList.contains("tc-pin-item");
      if (sel === ".tc-pin-item, #tc-active") return this.classList.contains("tc-pin-item") || this.id === "tc-active";
      if (sel === ".tc-acts, .tsb-rename-form, .tsb-more-pop") return this.classList.contains("tc-acts") || this.classList.contains("tsb-rename-form") || this.classList.contains("tsb-more-pop");
      if (sel === "#tsb-pill") return this.id === "tsb-pill";
      if (sel === ".tsb-more-item[data-tsb-act]") return this.classList.contains("tsb-more-item") && !!this.dataset.tsbAct;
      if (sel === ".tsb-more-item:not([hidden]):not(:disabled)") return this.classList.contains("tsb-more-item") && !this.hidden && !this.disabled;
      if (sel.startsWith(".") && this.classList.contains(sel.slice(1))) return true;
      if (sel.startsWith("#") && this.id === sel.slice(1)) return true;
      return false;
    },
    closest(sel) {
      let cur = this;
      while (cur) {
        if (cur.matches && cur.matches(sel)) return cur;
        cur = cur.parentNode || null;
      }
      return null;
    },
    contains(node) {
      if (!node) return false;
      if (node === this) return true;
      for (const c of this.children) if (c.contains && c.contains(node)) return true;
      return false;
    },
    append(...cs) { for (const c of cs) this.appendChild(c); },
    appendChild(c) {
      if (c && typeof c === "object") {
        if (c.parentNode) c.parentNode.removeChild(c);
        c.parentNode = this;
        this.children.push(c);
      }
      return c;
    },
    removeChild(c) { const i = this.children.indexOf(c); if (i >= 0) this.children.splice(i, 1); if (c) c.parentNode = null; return c; },
    insertBefore(c, ref) {
      if (!c || typeof c !== "object") return c;
      if (c.parentNode) c.parentNode.removeChild(c);
      c.parentNode = this;
      const idx = ref ? this.children.indexOf(ref) : -1;
      if (idx >= 0) this.children.splice(idx, 0, c);
      else this.children.push(c);
      return c;
    },
    remove() { this.parentNode?.removeChild?.(this); },
    focus() { doc.activeElement = this; }, blur() {}, select() {},
    scrollTo(opts) { if (opts && typeof opts.top === "number") this.scrollTop = opts.top; },
    scrollIntoView() {},
    querySelector(sel) {
      const hit = this.querySelectorAll(sel)[0];
      if (hit) return hit;
      const m = String(sel || "").match(/^#([a-zA-Z0-9_-]+)$/);
      if (m) return getEl(m[1]);
      if (this.id === "super-thread" || this.id === "topic-crumb" || this.id === "tsb-more-list") return null;
      if (!subBySel.has(sel)) subBySel.set(sel, makeEl("", "DIV"));
      return subBySel.get(sel);
    },
    querySelectorAll(sel) {
      const out = [];
      const walk = (n) => {
        for (const c of n.children || []) {
          if (c.matches && c.matches(sel)) out.push(c);
          walk(c);
        }
      };
      walk(this);
      return out;
    },
    getBoundingClientRect() {
      if (this._rect) return this._rect;
      if (this.parentNode && this.parentNode.id === "topic-crumb") {
        const idx = this.parentNode.children.indexOf(this);
        const left = 500 + Math.max(0, idx) * 110;
        return { top: 16, left, right: left + 100, bottom: 44, width: 100, height: 28 };
      }
      return { top: 0, left: 0, right: this.clientWidth, bottom: this.clientHeight, width: this.clientWidth, height: this.clientHeight };
    },
    setPointerCapture() {},
    releasePointerCapture() {},
    hasPointerCapture() { return false; },
    getAnimations() { return []; },
    get parentElement() { return this.parentNode || null; },
  };
  Object.defineProperty(el, "parentNode", { value: null, writable: true, enumerable: false, configurable: true });
  el.classList = makeClassList(el);
  Object.defineProperty(el, "className", {
    get() { return this._className; },
    set(v) { this.classList._setFromString(v); },
  });
  Object.defineProperty(el, "innerHTML", {
    get() { return this._html; },
    set(v) { this._html = String(v || ""); },
  });
  return el;
}

const byId = new Map();
const getEl = (id, tag = "DIV") => {
  if (!byId.has(id)) byId.set(id, makeEl(id, tag));
  return byId.get(id);
};

// Build exact #v-collie .d-head -> [#tsb-mob-back, #topic-crumb -> [#tc-active]] + #tc-ctx-menu tree matching web/index.html
const appEl = getEl("app");
const vCollie = getEl("v-collie", "SECTION");
const superBody = makeEl("super-body", "DIV");
superBody.className = "super-body";
const superThread = getEl("super-thread", "DIV");
superBody.appendChild(superThread);
vCollie.appendChild(superBody);

const collieTop = makeEl("collie-top", "DIV");
collieTop.className = "collie-top";
const tsbMobBack = getEl("tsb-mob-back", "BUTTON");
tsbMobBack.hidden = true;
const topicCrumb = getEl("topic-crumb", "DIV");
topicCrumb.hidden = true;
const tcActive = getEl("tc-active", "SPAN");
tcActive.className = "tc-active";
tcActive.hidden = true;
const tsbPill = getEl("tsb-pill", "SPAN");
tsbPill.className = "tsb-pill";
const tsbDot = makeEl("", "SPAN");
tsbDot.className = "tsb-dot";
const tsbTitle = getEl("tsb-title", "BUTTON");
tsbPill.append(tsbDot, tsbTitle);
const tsbRenameForm = getEl("tsb-rename-form", "FORM");
tsbRenameForm.hidden = true;
const tsbTitleInput = getEl("tsb-title-input", "INPUT");
tsbRenameForm.appendChild(tsbTitleInput);
const tsbRenameErr = getEl("tsb-rename-err", "DIV");
tsbRenameErr.hidden = true;
const tcActs = makeEl("", "SPAN");
tcActs.className = "tc-acts";
const tsbPinBtn = getEl("tsb-pin-btn", "BUTTON");
const tsbMoreBtn = getEl("tsb-more-btn", "BUTTON");
const tsbMoreMenu = getEl("tsb-more-menu", "DIV");
const tsbMoreList = getEl("tsb-more-list", "DIV");
const tsbActRename = getEl("tsb-act-rename", "BUTTON");
tsbActRename.className = "tsb-more-item";
tsbActRename.dataset.tsbAct = "rename";
const tsbActSep = getEl("tsb-act-sep", "HR");
const tsbActClose = getEl("tsb-act-close", "BUTTON");
tsbActClose.className = "tsb-more-item";
tsbActClose.dataset.tsbAct = "close";
tsbMoreList.append(tsbActRename, tsbActSep, tsbActClose);
tsbMoreMenu.appendChild(tsbMoreList);
tcActs.append(tsbPinBtn, tsbMoreBtn, tsbMoreMenu);
tcActive.append(tsbPill, tsbRenameForm, tcActs);
topicCrumb.append(tcActive);

const tcCtxMenu = getEl("tc-ctx-menu", "DIV");
tcCtxMenu.className = "tsb-more-pop tc-ctx-pop";
const tcCtxList = getEl("tc-ctx-list", "DIV");
tcCtxList.className = "tsb-more-list";
const tcCtxPin = getEl("tc-ctx-pin", "BUTTON");
tcCtxPin.className = "tsb-more-item";
const tcCtxRename = getEl("tc-ctx-rename", "BUTTON");
tcCtxRename.className = "tsb-more-item";
tcCtxList.append(tcCtxPin, tcCtxRename);
tcCtxMenu.appendChild(tcCtxList);
collieTop.append(tsbMobBack, topicCrumb, tcCtxMenu, tsbRenameErr);
vCollie.appendChild(collieTop);

const superInput = getEl("super-input", "TEXTAREA");
const notesPane = getEl("notes-pane", "ASIDE");
const thPopList = getEl("collie-threads-list", "DIV");
notesPane.appendChild(thPopList);
vCollie.appendChild(notesPane);
const fileView = getEl("file-view", "ASIDE");
fileView.hidden = true;
appEl.append(vCollie, getEl("worker-drawer", "ASIDE"), fileView, getEl("nav-collie", "A"), getEl("rail-collie", "A"), getEl("pending-wrap", "DIV"));

for (const id of [
  "sidebar", "main", "side-list", "super-empty", "super-pending", "super-composer",
  "super-re", "super-re-who", "super-re-txt", "super-re-x", "super-files",
  "super-jump", "super-search", "super-search-in", "super-search-list",
  "pending-bar", "pending-list", "super-send",
  "wd-title", "wd-sub", "wd-status", "wd-body", "wd-thread-btn", "wd-close",
  "toasts", "open-notes-btn", "open-notes-dot", "np-threads-cnt", "np-threads-more",
  "np-threads-sec", "np-notes-sec", "np-docs-sec",
]) getEl(id);

const docListeners = new Map();
const docSubBySel = new Map();
const doc = {
  documentElement: makeEl("html", "HTML"),
  body: makeEl("body", "BODY"),
  hidden: false,
  visibilityState: "visible",
  activeElement: null,
  createElement(tag) { return makeEl("", String(tag || "DIV").toUpperCase()); },
  createTextNode(t) { return { nodeType: 3, textContent: String(t || "") }; },
  createDocumentFragment() { return makeEl("", "#FRAGMENT"); },
  getElementById(id) { return getEl(id); },
  querySelector(sel) {
    if (sel === "#v-collie .super-body" || sel === ".super-body") return superBody;
    if (sel === "#v-collie .collie-top" || sel === ".collie-top") return collieTop;
    if (sel === "dialog[open]") return null;
    if (sel.includes(":focus") || sel.includes(".flash") || sel.includes("[data-id=")) return null;
    const m = String(sel || "").match(/^#([a-zA-Z0-9_-]+)$/);
    if (m) return getEl(m[1]);
    if (!docSubBySel.has(sel)) docSubBySel.set(sel, makeEl("", "DIV"));
    return docSubBySel.get(sel);
  },
  querySelectorAll(sel) {
    if (sel === '[popover="auto"]:popover-open') {
      return [tsbMoreMenu, tcCtxMenu].filter((m) => m.matches(":popover-open"));
    }
    if (sel.includes(".view")) return [vCollie];
    return [];
  },
  addEventListener(t, fn) {
    if (!docListeners.has(t)) docListeners.set(t, []);
    docListeners.get(t).push(fn);
  },
  removeEventListener(t, fn) {
    const l = docListeners.get(t);
    if (!l) return;
    const i = l.indexOf(fn);
    if (i >= 0) l.splice(i, 1);
  },
  dispatchEvent(ev) {
    const e = { defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, target: doc.body, ...ev };
    for (const fn of [...(docListeners.get(e.type) || [])]) fn(e);
    return e;
  },
};

const apiCalls = [];
let mockCoarseTouchOnly = false;
const storeMap = new Map();
const loc = { hash: "#/collie", pathname: "/", search: "", origin: "http://127.0.0.1:17799", href: "http://127.0.0.1:17799/#/collie" };
let serverPins = [];
const sandbox = {
  console, Math, Date, JSON, Set, Map, WeakMap, WeakSet, RegExp, Error, TypeError, Promise, Number, String, Boolean, Array, Object, Symbol,
  URL, URLSearchParams, encodeURIComponent, decodeURIComponent, parseInt, parseFloat, isNaN, isFinite,
  queueMicrotask,
  setTimeout: () => 1, clearTimeout: () => {},
  setInterval: () => 1, clearInterval: () => {},
  requestAnimationFrame: (fn) => { fn(Date.now()); return 1; }, cancelAnimationFrame: () => {},
  performance: { now: () => Date.now() },
  CSS: { escape: (s) => String(s), supports: () => false },
  document: doc,
  location: loc,
  history: {
    replaceState(_st, _t, url) { const i = String(url || "").indexOf("#"); loc.hash = i >= 0 ? String(url).slice(i) : ""; },
    pushState(_st, _t, url) { const i = String(url || "").indexOf("#"); loc.hash = i >= 0 ? String(url).slice(i) : ""; },
  },
  navigator: { userAgent: "Mozilla/5.0", language: "zh-CN", languages: ["zh-CN"], clipboard: { writeText: async () => {} } },
  localStorage: {
    getItem: (k) => (storeMap.has(k) ? storeMap.get(k) : null),
    setItem: (k, v) => { storeMap.set(k, String(v)); },
    removeItem: (k) => { storeMap.delete(k); },
  },
  sessionStorage: { getItem: () => null, setItem: () => {}, removeItem: () => {} },
  matchMedia: (q) => ({
    matches: q.includes("(hover: none) and (pointer: coarse)") ? mockCoarseTouchOnly : false,
    addEventListener: () => {}, removeEventListener: () => {},
  }),
  ResizeObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  EventSource: class { addEventListener() {} close() {} },
  HTMLElement: class {},
  getComputedStyle: () => ({ getPropertyValue: () => "", paddingLeft: "0", paddingRight: "0" }),
  Event: class { constructor(type, init = {}) { this.type = type; Object.assign(this, init); } },
  CustomEvent: class { constructor(type, init = {}) { this.type = type; this.detail = init?.detail; } },
  dispatchEvent: () => true, addEventListener() {}, removeEventListener() {},
  innerWidth: 1440, innerHeight: 900,
  fetch: async (url, init = {}) => {
    const u = String(url || "");
    const body = init.body ? JSON.parse(init.body) : null;
    apiCalls.push({ url: u, method: init.method || (body ? "POST" : "GET"), body });
    if (u === "/api/super/topics/pin") {
      if (Array.isArray(body?.order) && !body.topic) {
        const next = [];
        for (const t of body.order) if (serverPins.includes(t) && !next.includes(t)) next.push(t);
        for (const t of serverPins) if (!next.includes(t)) next.push(t);
        serverPins = next;
      } else if (body.pinned) serverPins = [body.topic, ...serverPins.filter((x) => x !== body.topic)];
      else serverPins = serverPins.filter((x) => x !== body.topic);
      return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true, pinned_topics: serverPins }) };
    }
    if (u === "/api/super/topics/close") {
      return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true, topic: body.topic, closed: !!body.closed }) };
    }
    return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true, entries: [], topics: [], threads: [], agents: [], shells: [], machines: [], dirs: [], workers: [] }) };
  },
};
sandbox.window = sandbox;
sandbox.self = sandbox;
sandbox.globalThis = sandbox;

const ctx = vm.createContext(sandbox);
vm.runInContext(i18nSrc, ctx);
vm.runInContext(cacheSrc, ctx);

const tailIdx = appSrc.lastIndexOf("})();");
assert.ok(tailIdx > 0, "app.js must end with IIFE");
const hookCode = [
  "  globalThis.__T = {",
  "    getState: () => ({ activeThreadRoot, isTcCtxOpen: isTcCtxOpen() }),",
  "    setMainData: (data) => {",
  "      booted = true; cachePreAuth = false; view = 'collie';",
  "      sup.chat_revision = data.chat_revision || 1;",
  "      sup.entries = data.entries || [];",
  "      sup.topics = data.topics || [];",
  "      sup.threads = data.threads || [];",
  "      sup.workers = data.workers || [];",
  "      sup.pending = data.pending || [];",
  "      reconcileNotebookPinnedTopics(data.pinned_topics || [], { skipRender: true });",
  "      _topicInfoCache = _topicRenderKeyCache = null; _tsbUiSig = '';",
  "      syncTopicStageUI();",
  "    },",
  "    enterTopicFilter, exitTopicFilter, syncTopicStageUI, toggleTopicPin, toggleTopicClosed, renderCollieThreadsMenu,",
  "  };",
  "})();",
].join("\n");
vm.runInContext(appSrc.slice(0, tailIdx) + hookCode, ctx);
const T = sandbox.__T;

const bareBtns = () => topicCrumb.children.filter((c) => c.classList.contains("tc-pin-item"));
const visibleOrder = () => topicCrumb.children
  .filter((c) => c.classList.contains("tc-pin-item") || (c.id === "tc-active" && !c.hidden))
  .map((c) => c.id === "tc-active" ? ("[ACTIVE:" + tsbTitle.textContent + "]") : c.children[1].textContent);

(async () => {
  await new Promise((r) => setImmediate(r));

  const baseEntries = [
    { id: "e10", role: "user", text: "推进发版流水线", topic: "发版规划", at: "2026-12-24T01:00:00Z" },
    { id: "e11", role: "collie", text: "正在执行构建", topic: "发版规划", re: { entry: "e10" }, at: "2026-12-24T01:01:00Z" },
    { id: "e20", role: "user", text: "顶栏设计评审", topic: "设计评审", at: "2026-12-24T01:02:00Z" },
    { id: "e21", role: "collie", text: "请拍板方案", topic: "设计评审", re: { entry: "e20" }, options: ["A", "B"], at: "2026-12-24T01:03:00Z" },
    { id: "e30", role: "user", text: "整理用户文档", topic: "文档整理", at: "2026-12-24T01:04:00Z" },
    { id: "e31", role: "collie", text: "文档已归档", topic: "文档整理", re: { entry: "e30" }, at: "2026-12-24T01:05:00Z" },
    { id: "e40", role: "user", text: "临时排查线上日志", topic: "线上排障", at: "2026-12-24T01:06:00Z" },
    { id: "e41", role: "collie", text: "已定位原因", topic: "线上排障", re: { entry: "e40" }, at: "2026-12-24T01:07:00Z" },
    { id: "e50", role: "user", text: "第四个固定话题", topic: "性能压测", at: "2026-12-24T01:08:00Z" },
    { id: "e60", role: "user", text: "第五个固定话题", topic: "安全审计", at: "2026-12-24T01:09:00Z" },
    { id: "e70", role: "user", text: "第六个固定话题", topic: "成本优化", at: "2026-12-24T01:10:00Z" },
  ];
  const baseTopics = [
    { root_id: "e10", topic: "发版规划", title: "发版规划", latest_id: "e11", latest_at: "2026-12-24T01:01:00Z", total_count: 2, entry_ids: ["e10", "e11"], active_workers: ["wk-build"] },
    { root_id: "e20", topic: "设计评审", title: "设计评审", latest_id: "e21", latest_at: "2026-12-24T01:03:00Z", total_count: 2, entry_ids: ["e20", "e21"], pending_kind: "opt", pending_ids: ["e21"], focus_id: "e21" },
    { root_id: "e30", topic: "文档整理", title: "文档整理", latest_id: "e31", latest_at: "2026-12-24T01:05:00Z", total_count: 2, entry_ids: ["e30", "e31"] },
    { root_id: "e40", topic: "线上排障", title: "线上排障", latest_id: "e41", latest_at: "2026-12-24T01:07:00Z", total_count: 2, entry_ids: ["e40", "e41"] },
    { root_id: "e50", topic: "性能压测", title: "性能压测", latest_id: "e50", latest_at: "2026-12-24T01:08:00Z", total_count: 1, entry_ids: ["e50"] },
    { root_id: "e60", topic: "安全审计", title: "安全审计", latest_id: "e60", latest_at: "2026-12-24T01:09:00Z", total_count: 1, entry_ids: ["e60"] },
    { root_id: "e70", topic: "成本优化", title: "成本优化", latest_id: "e70", latest_at: "2026-12-24T01:10:00Z", total_count: 1, entry_ids: ["e70"] },
  ];
  const baseWorkers = [{ name: "wk-build", label: "构建助手", status: "working", topic: "发版规划" }];
  const basePending = [{ id: "e21", topic: "设计评审", summary: "拍板方案", kind: "opt", at: "2026-12-24T01:03:00Z" }];

  // 1. 0 pinned topics + main view -> completely blank topbar
  serverPins = [];
  T.setMainData({ entries: baseEntries, topics: baseTopics, workers: baseWorkers, pending: basePending, pinned_topics: [] });
  assert.equal(topicCrumb.hidden, true, "0 pinned topics in main view must keep #topic-crumb hidden");
  assert.equal(tcActive.hidden, true, "#tc-active must be hidden in main view");
  assert.equal(bareBtns().length, 0, "0 pinned topics must render 0 bare items");

  // 2. Main view with 3 pinned topics (running + pending + idle) -> bare items only, NO capsule, NO x, NO All button
  serverPins = ["发版规划", "设计评审", "文档整理"];
  T.setMainData({ entries: baseEntries, topics: baseTopics, workers: baseWorkers, pending: basePending, pinned_topics: serverPins });
  assert.equal(topicCrumb.hidden, false, "pinned topics in main view must reveal #topic-crumb");
  assert.equal(topicCrumb.classList.contains("has-pins"), true);
  assert.equal(topicCrumb.classList.contains("is-active"), false);
  assert.equal(tcActive.hidden, true, "main view must NOT show active capsule or x");
  assert.deepEqual(visibleOrder(), ["发版规划", "设计评审", "文档整理"], "main view must preserve exact pin order with no 'All' button");
  const dots = bareBtns().map((b) => b.children[0].className);
  assert.equal(dots[0], "tc-pin-dot is-running", "running worker topic must get green/cyan running dot");
  assert.equal(dots[1], "tc-pin-dot is-attn", "pending decision topic must get amber attn dot");
  assert.equal(dots[2], "tc-pin-dot is-idle", "quiet topic must get muted gray idle dot");

  // 3. Clicking pinned topic #2 lights up ONLY #2 in-place as active capsule with x
  bareBtns()[1].dispatchEvent({ type: "click" });
  assert.equal(T.getState().activeThreadRoot, "e20", "clicking bare pinned item must enter topic filter");
  assert.equal(topicCrumb.classList.contains("is-active"), true);
  assert.equal(tcActive.hidden, false, "selected topic must show #tc-active capsule");
  assert.equal(tcActive.dataset.tsbStatus, "attn", "active capsule dot must reflect pending status");
  assert.equal(tcActive.classList.contains("is-temp"), false, "pinned active topic is not temporary");
  assert.deepEqual(visibleOrder(), ["发版规划", "[ACTIVE:设计评审]", "文档整理"], "active pinned item must illuminate IN PLACE with zero duplicate DOM");

  // 4. Esc while focused in #super-input must NOT exit; Esc outside input MUST exit
  doc.activeElement = superInput;
  const escInInput = doc.dispatchEvent({ type: "keydown", key: "Escape" });
  assert.equal(escInInput.defaultPrevented, false, "Esc while focused inside textarea must NOT exit topic filter");
  assert.equal(T.getState().activeThreadRoot, "e20");

  doc.activeElement = doc.body;
  const escOutside = doc.dispatchEvent({ type: "keydown", key: "Escape" });
  assert.equal(escOutside.defaultPrevented, true, "Esc outside input must exit topic filter");
  assert.equal(T.getState().activeThreadRoot, null);
  assert.equal(tcActive.hidden, true);
  assert.deepEqual(visibleOrder(), ["发版规划", "设计评审", "文档整理"], "exiting via Esc restores bare pinned strip");

  // 5. Unified far-left < (#tsb-mob-back) & clicking active title (#tsb-title) exit back to main view + direct capsule pin button
  bareBtns()[0].dispatchEvent({ type: "click" });
  assert.equal(T.getState().activeThreadRoot, "e10");
  assert.equal(tsbMobBack.hidden, false, "unified far-left < back button must appear when topic is active");
  assert.equal(tsbPinBtn.hidden, false, "direct pin button must appear inside active capsule");
  assert.equal(tsbPinBtn.classList.contains("is-pinned"), true, "pinned active topic must highlight #tsb-pin-btn");
  assert.equal(tsbPinBtn.getAttribute("aria-pressed"), "true");
  assert.equal(tcActive.dataset.tsbStatus, "running");
  assert.deepEqual(visibleOrder(), ["[ACTIVE:发版规划]", "设计评审", "文档整理"]);
  tsbMobBack.dispatchEvent({ type: "click" });
  assert.equal(T.getState().activeThreadRoot, null, "clicking far-left < back must exit to main view");
  assert.equal(tsbMobBack.hidden, true, "far-left < back must hide in main view");
  assert.equal(tcActive.hidden, true);
  assert.deepEqual(visibleOrder(), ["发版规划", "设计评审", "文档整理"]);

  // Clicking active capsule title also returns to main view
  bareBtns()[0].dispatchEvent({ type: "click" });
  assert.equal(T.getState().activeThreadRoot, "e10");
  tsbTitle.dispatchEvent({ type: "click" });
  assert.equal(T.getState().activeThreadRoot, null, "clicking active capsule title must return to main view");

  // 6. Unpinned topic selected -> temporary capsule with hollow outline pin at rightmost end; one-click pin promotes & unpin reverts; disappears on exit
  T.enterTopicFilter("e40", "", "e41", { defaultBottom: true, fallbackTopic: "线上排障" });
  assert.equal(T.getState().activeThreadRoot, "e40");
  assert.equal(tcActive.hidden, false);
  assert.equal(tcActive.classList.contains("is-temp"), true, "unpinned active topic must carry .is-temp");
  assert.equal(tsbPinBtn.classList.contains("is-pinned"), false, "unpinned topic capsule pin must start hollow");
  assert.equal(tsbPinBtn.getAttribute("aria-pressed"), "false");
  assert.deepEqual(visibleOrder(), ["发版规划", "设计评审", "文档整理", "[ACTIVE:线上排障]"], "unpinned topic must appear temporarily at rightmost end");
  assert.equal(bareBtns()[2].classList.contains("is-wide-only"), true, "3rd bare item alongside active capsule must be marked .is-wide-only for 1024px iPad landscape");
  // One-click pin inside active capsule
  apiCalls.length = 0;
  tsbPinBtn.dispatchEvent({ type: "click" });
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  assert.equal(tsbPinBtn.classList.contains("is-pinned"), true, "one-click capsule pin must immediately highlight solid");
  assert.equal(tsbPinBtn.getAttribute("aria-pressed"), "true");
  assert.ok(apiCalls.some((c) => c.url === "/api/super/topics/pin" && c.body?.topic === "线上排障" && c.body?.pinned === true));
  // One-click unpin right back
  tsbPinBtn.dispatchEvent({ type: "click" });
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  assert.equal(tsbPinBtn.classList.contains("is-pinned"), false, "second click on capsule pin must immediately unpin");
  tsbMobBack.dispatchEvent({ type: "click" });
  assert.equal(T.getState().activeThreadRoot, null);
  assert.equal(tcActive.hidden, true);
  assert.deepEqual(visibleOrder(), ["发版规划", "设计评审", "文档整理"], "temporary unpinned capsule must vanish immediately on exit");

  // 7. Capacity cap (>4 pinned topics): max 4 shown in topbar; 4th marked .is-wide-only for iPad landscape
  serverPins = ["发版规划", "设计评审", "文档整理", "性能压测", "安全审计", "成本优化"];
  T.setMainData({ entries: baseEntries, topics: baseTopics, workers: baseWorkers, pending: basePending, pinned_topics: serverPins });
  assert.deepEqual(visibleOrder(), ["发版规划", "设计评审", "文档整理", "性能压测"], "desktop topbar must cap pinned strip to at most 4 items");
  assert.equal(bareBtns()[2].classList.contains("is-wide-only"), false, "3rd bare item stays visible on iPad landscape main view");
  assert.equal(bareBtns()[3].classList.contains("is-wide-only"), true, "4th bare item gets .is-wide-only so iPad landscape caps cleanly to 3");

  // Selecting 5th pinned topic (outside top-4) shows it cleanly at rightmost end without breaking
  T.enterTopicFilter("e60", "", "e60", { defaultBottom: true, fallbackTopic: "安全审计" });
  assert.deepEqual(visibleOrder(), ["发版规划", "设计评审", "文档整理", "性能压测", "[ACTIVE:安全审计]"]);
  tsbMobBack.dispatchEvent({ type: "click" });

  // 7b. Native pointer drag-to-reorder on desktop mouse (persists via POST /api/super/topics/pin {order}, Escape cancels, touch ignored)
  apiCalls.length = 0;
  // Touch pointer must NEVER initiate drag
  const touchTarget = bareBtns()[2];
  touchTarget.dispatchEvent({ type: "pointerdown", button: 0, pointerType: "touch", pointerId: 9, clientX: 740, clientY: 30 });
  doc.dispatchEvent({ type: "pointermove", pointerType: "touch", pointerId: 9, clientX: 510, clientY: 30 });
  assert.equal(doc.documentElement.classList.contains("tc-dragging"), false, "touch drag must NOT activate desktop topbar drag-to-reorder");
  // Mouse drag below threshold (<6px) must NOT drag
  const dragItem = bareBtns()[2]; // "文档整理" at idx 2 (left=720, mid=770)
  dragItem.dispatchEvent({ type: "pointerdown", button: 0, pointerType: "mouse", pointerId: 1, clientX: 750, clientY: 30 });
  doc.dispatchEvent({ type: "pointermove", pointerType: "mouse", pointerId: 1, clientX: 753, clientY: 30 });
  assert.equal(doc.documentElement.classList.contains("tc-dragging"), false, "sub-threshold pointer move (<6px) must NOT start drag");
  // Cross threshold -> enters drag & shows drop marker; Escape cancels cleanly
  doc.dispatchEvent({ type: "pointermove", pointerType: "mouse", pointerId: 1, clientX: 520, clientY: 30 });
  assert.equal(doc.documentElement.classList.contains("tc-dragging"), true, "mouse drag >=6px must set tc-dragging on root");
  assert.equal(topicCrumb.getAttribute("data-drop"), "1", "dragging over earlier slot must show drop marker");
  doc.dispatchEvent({ type: "keydown", key: "Escape" });
  assert.equal(doc.documentElement.classList.contains("tc-dragging"), false, "Escape must cancel drag cleanly");
  assert.equal(topicCrumb.hasAttribute("data-drop"), false, "Escape cancel must remove drop marker");
  assert.deepEqual(visibleOrder(), ["发版规划", "设计评审", "文档整理", "性能压测"], "cancelled drag must leave order unchanged");

  // Full drag commit: move "文档整理" (idx 2) before "发版规划" (idx 0)
  bareBtns()[2].dispatchEvent({ type: "pointerdown", button: 0, pointerType: "mouse", pointerId: 2, clientX: 750, clientY: 30 });
  doc.dispatchEvent({ type: "pointermove", pointerType: "mouse", pointerId: 2, clientX: 510, clientY: 30 });
  assert.equal(topicCrumb.getAttribute("data-drop"), "1");
  doc.dispatchEvent({ type: "pointerup", button: 0, pointerType: "mouse", pointerId: 2, clientX: 510, clientY: 30 });
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  assert.equal(doc.documentElement.classList.contains("tc-dragging"), false);
  assert.deepEqual(visibleOrder(), ["文档整理", "发版规划", "设计评审", "性能压测"], "committed pointer drag must reorder pinned topics");
  const reorderCall = apiCalls.find((c) => c.url === "/api/super/topics/pin" && Array.isArray(c.body?.order));
  assert.ok(reorderCall && reorderCall.body.order[0] === "文档整理", "committed pointer drag must persist order via POST /api/super/topics/pin");
  // Trailing click right after drag must be suppressed (never accidentally enters topic)
  bareBtns()[0].dispatchEvent({ type: "click" });
  assert.equal(T.getState().activeThreadRoot, null, "trailing click immediately after pointer drag must be suppressed");

  // 8. Light desktop right-click menu (unpin + rename; skipped on touch-only devices)
  apiCalls.length = 0;
  mockCoarseTouchOnly = true;
  bareBtns()[0].dispatchEvent({ type: "contextmenu", clientX: 600, clientY: 32 });
  assert.equal(T.getState().isTcCtxOpen, false, "touch-only device must not open desktop right-click menu");

  mockCoarseTouchOnly = false;
  bareBtns()[0].dispatchEvent({ type: "contextmenu", clientX: 600, clientY: 32 });
  assert.equal(T.getState().isTcCtxOpen, true, "desktop right-click on bare pinned item opens light context menu");
  assert.equal(tcCtxPin.textContent, "取消置顶话题");
  assert.equal(tcCtxRename.hidden, false, "desktop right-click menu must expose rename option");
  assert.equal(tcCtxRename.textContent, "重命名话题");
  // Esc closes context menu first
  doc.dispatchEvent({ type: "keydown", key: "Escape" });
  assert.equal(T.getState().isTcCtxOpen, false, "Esc must close right-click menu cleanly");

  bareBtns()[0].dispatchEvent({ type: "contextmenu", clientX: 600, clientY: 32 });
  tcCtxPin.dispatchEvent({ type: "click" });
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  assert.ok(apiCalls.some((c) => c.url === "/api/super/topics/pin" && c.body?.topic === "文档整理" && c.body?.pinned === false), "context menu unpin must hit /api/super/topics/pin");
  assert.ok(!visibleOrder().includes("文档整理"), "unpinned topic must leave topbar immediately");

  // 9. Closing a pinned topic removes it from topbar strip (single source of truth with Notebook)
  await T.toggleTopicClosed("设计评审", true);
  assert.ok(!visibleOrder().includes("设计评审"), "closed topic must leave topbar pinned strip");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`
	out, err := runNodeScript(t, ".", script, appJSPath)
	if err != nil {
		t.Fatalf("topbar pinned topics runtime test failed: %v\n%s", err, string(out))
	}
}
