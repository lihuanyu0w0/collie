package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTopbarPinAnimationStability verifies the end-to-end fixes that eliminate
// topbar right-click pin/unpin animation twitching:
//  1. Optimistic topic pin order matches backend tail-append (no prepend->append reversal).
//  2. Minimal-move DOM reconciliation performs 0 mutations when order is unchanged
//     and never detaches/reinserts stationary pills on API/SSE confirmation.
//  3. 4-pin cap avoids eviction/re-creation twitch and reports accurate right-click
//     pinned state on the 5th overflow active pill; unpinning at cap smoothly promotes 5th.
//  4. Compositor-only FLIP animates surviving pills + Main anchor + divider with
//     .tc-track.is-flipping overflow guard (and respects prefers-reduced-motion).
//  5. Unpinning the last pin defers child removal while #topic-crumb's hide fade runs
//     (and cleans up immediately when getAnimations() is empty / reduced motion).
//  6. Rapid toggle serialization, #tc-ctx-menu closePin release on reopen, and
//     non-destructive _refreshPinsUI keeping Notebook DOM/FLIP intact on API settle.
func TestTopbarPinAnimationStability(t *testing.T) {
	t.Parallel()

	appJS := string(AppJS())
	appCSS := string(AppCSS())
	demoDir := filepath.Join("..", "docs", "demo")
	demoCSSBytes, err := os.ReadFile(filepath.Join(demoDir, "app.css"))
	if err != nil {
		t.Fatalf("read docs/demo/app.css: %v", err)
	}
	demoJSBytes, err := os.ReadFile(filepath.Join(demoDir, "app.js"))
	if err != nil {
		t.Fatalf("read docs/demo/app.js: %v", err)
	}

	const flipCSSRule = ".tc-track.is-flipping {\n  overflow: visible;\n  mask: none;\n  -webkit-mask-image: none;\n  animation: none;\n}"
	for _, pair := range [][2]string{{"web/app.css", appCSS}, {"docs/demo/app.css", string(demoCSSBytes)}} {
		if !strings.Contains(pair[1], flipCSSRule) {
			t.Fatalf("%s missing .tc-track.is-flipping overflow guard (run sh scripts/demo.sh)", pair[0])
		}
	}
	if !strings.Contains(string(demoJSBytes), "_stopTcItemAnims") {
		t.Fatalf("docs/demo/app.js out of sync with web/js/17a-notebook-threads.js (run sh scripts/demo.sh)")
	}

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

function makeDeferred() {
  let resolve, reject;
  const promise = new Promise((res, rej) => { resolve = res; reject = rej; });
  return { promise, resolve, reject };
}

function makeFakeAnim(el, keyframes, opts) {
  let done = false;
  let resolveFin;
  const finished = new Promise((r) => { resolveFin = r; });
  const a = {
    el, keyframes, opts, playState: "running", canceled: false, finished,
    onfinish: null, oncancel: null,
    finish() {
      if (done) return;
      done = true;
      this.playState = "finished";
      this.onfinish?.();
      resolveFin(this);
    },
    cancel() {
      if (done) return;
      done = true;
      this.canceled = true;
      this.playState = "idle";
      this.oncancel?.();
      resolveFin(this);
    },
  };
  return a;
}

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

let trackMutations = [];
let startedAnims = [];
let mockReducedMotion = false;
let nextHideAnim = null;

function makeEl(id = "", tag = "DIV") {
  const listeners = new Map();
  const subBySel = new Map();
  const styleProps = new Map();
  let popOpen = false;
  const el = {
    id, tagName: tag, hidden: false, _className: "", _html: "", textContent: "", value: "",
    title: "", placeholder: "", checked: false, disabled: false, open: false, inert: false, tabIndex: 0,
    isContentEditable: false,
    scrollTop: 0, scrollLeft: 0, scrollHeight: 1600, scrollWidth: 320, clientHeight: 600, clientWidth: 680, offsetWidth: 80, offsetHeight: 26, offsetLeft: 0,
    isConnected: true, dataset: {}, attrs: {}, children: [], _runningAnims: [],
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
    addEventListener(t, fn) { if (!listeners.has(t)) listeners.set(t, []); listeners.get(t).push(fn); },
    removeEventListener(t, fn) { const l = listeners.get(t); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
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
      if (sel === ":hover") return false;
      if (sel === ".is-open") return this.classList.contains("is-open");
      if (sel === ".tc-seg-item.is-selected") return this.classList.contains("tc-seg-item") && this.classList.contains("is-selected");
      if (sel === ".tc-main-item") return this.classList.contains("tc-main-item");
      if (sel === ".tc-pin-item") return this.classList.contains("tc-pin-item");
      if (sel === ".tc-pin-dot") return this.classList.contains("tc-pin-dot");
      if (sel === ".tc-pin-lbl") return this.classList.contains("tc-pin-lbl");
      if (sel === ".tc-pin-txt") return this.classList.contains("tc-pin-txt");
      if (sel === ".tsb-rename-form") return this.classList.contains("tsb-rename-form");
      if (sel === ".tsb-more-item[data-tsb-act]") return this.classList.contains("tsb-more-item") && !!this.dataset.tsbAct;
      if (sel === ".tsb-more-item:not([hidden]):not(:disabled)") return this.classList.contains("tsb-more-item") && !this.hidden && !this.disabled;
      if (sel.startsWith(".") && this.classList.contains(sel.slice(1))) return true;
      if (sel.startsWith("#") && this.id === sel.slice(1)) return true;
      return false;
    },
    closest(sel) { let cur = this; while (cur) { if (cur.matches?.(sel)) return cur; cur = cur.parentNode || null; } return null; },
    contains(node) { if (!node) return false; if (node === this) return true; for (const c of this.children) if (c.contains?.(node)) return true; return false; },
    append(...cs) { for (const c of cs) this.appendChild(c); },
    appendChild(c) {
      if (c && typeof c === "object") {
        if (c.parentNode) c.parentNode.removeChild(c);
        c.parentNode = this;
        this.children.push(c);
        if (this.id === "tc-track") trackMutations.push({ op: "append", key: c.dataset?.tcKey || c.id });
      }
      return c;
    },
    removeChild(c) {
      const i = this.children.indexOf(c);
      if (i >= 0) this.children.splice(i, 1);
      if (c) c.parentNode = null;
      if (this.id === "tc-track" && c) trackMutations.push({ op: "remove", key: c.dataset?.tcKey || c.id });
      return c;
    },
    insertBefore(c, ref) {
      if (!c || typeof c !== "object") return c;
      if (c.parentNode) c.parentNode.removeChild(c);
      c.parentNode = this;
      const idx = ref ? this.children.indexOf(ref) : -1;
      if (idx >= 0) this.children.splice(idx, 0, c);
      else this.children.push(c);
      if (this.id === "tc-track") trackMutations.push({ op: "insert", key: c.dataset?.tcKey || c.id });
      return c;
    },
    remove() { this.parentNode?.removeChild?.(this); },
    focus() { doc.activeElement = this; }, blur() {}, select() {},
    scrollTo(opts) { if (opts && typeof opts.top === "number") this.scrollTop = opts.top; },
    scrollIntoView() {},
    animate(keyframes, opts) {
      const a = makeFakeAnim(this, keyframes, opts);
      this._runningAnims.push(a);
      startedAnims.push(a);
      return a;
    },
    getAnimations() {
      if (this.id === "topic-crumb" && this.hidden && nextHideAnim) {
        const a = nextHideAnim;
        nextHideAnim = null;
        return [a];
      }
      return this._runningAnims.filter((a) => a.playState === "running");
    },
    querySelector(sel) {
      const hit = this.querySelectorAll(sel)[0];
      if (hit) return hit;
      const m = String(sel || "").match(/^#([a-zA-Z0-9_-]+)$/);
      if (m) return getEl(m[1]);
      if (this.id === "super-thread" || this.id === "topic-crumb" || this.id === "tc-track" || this.id === "tsb-more-list" || this.classList.contains("tc-seg-item") || this.classList.contains("tc-pin-lbl")) return null;
      if (!subBySel.has(sel)) subBySel.set(sel, makeEl("", "DIV"));
      return subBySel.get(sel);
    },
    querySelectorAll(sel) {
      const out = [];
      const walk = (n) => { for (const c of n.children || []) { if (c.matches?.(sel)) out.push(c); walk(c); } };
      walk(this);
      return out;
    },
    getBoundingClientRect() {
      if (this._rect) return this._rect;
      if (this.parentNode && this.parentNode.id === "tc-track") {
        // Simulate centered 3-column layout: total width depends on visible items
        const vis = this.parentNode.children.filter((c) => !c.hidden && (c.classList.contains("tc-seg-item") || c.id === "tc-main-sep"));
        const widths = vis.map((c) => (c.id === "tc-main-sep" ? 9 : 84));
        const total = widths.reduce((a, b) => a + b, 0);
        const startX = 720 - total / 2;
        const idx = vis.indexOf(this);
        if (idx < 0) return { top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0 };
        let x = startX;
        for (let i = 0; i < idx; i++) x += widths[i];
        const w = widths[idx];
        return { top: 17, left: x, right: x + w, bottom: 43, width: w, height: 26 };
      }
      return { top: 0, left: 0, right: this.clientWidth, bottom: this.clientHeight, width: this.clientWidth, height: this.clientHeight };
    },
    setPointerCapture() {}, releasePointerCapture() {}, hasPointerCapture() { return false; },
    get firstChild() { return this.children[0] || null; },
    get firstElementChild() { return this.children[0] || null; },
    get parentElement() { return this.parentNode || null; },
  };
  Object.defineProperty(el, "parentNode", { value: null, writable: true, enumerable: false, configurable: true });
  el.classList = makeClassList(el);
  Object.defineProperty(el, "className", { get() { return this._className; }, set(v) { this.classList._setFromString(v); } });
  Object.defineProperty(el, "innerHTML", { get() { return this._html; }, set(v) { this._html = String(v || ""); } });
  return el;
}

const byId = new Map();
const getEl = (id, tag = "DIV") => { if (!byId.has(id)) byId.set(id, makeEl(id, tag)); return byId.get(id); };

const appEl = getEl("app");
const vCollie = getEl("v-collie", "SECTION");
const superBody = makeEl("super-body", "DIV");
superBody.className = "super-body";
superBody.appendChild(getEl("super-thread", "DIV"));
vCollie.appendChild(superBody);

const collieTop = makeEl("collie-top", "DIV");
collieTop.className = "collie-top";
const tsbMobBack = getEl("tsb-mob-back", "BUTTON");
tsbMobBack.hidden = true;
const topicCrumb = getEl("topic-crumb", "DIV");
topicCrumb.hidden = true;
const tcTrack = getEl("tc-track", "DIV");
tcTrack.className = "tc-track";
const tcThumb = getEl("tc-thumb", "SPAN");
tcThumb.className = "tc-thumb";
tcThumb.hidden = true;
const tcMainBtn = getEl("tc-main-btn", "BUTTON");
tcMainBtn.className = "tc-seg-item tc-main-item is-selected";
tcMainBtn.dataset.tcMain = "1";
const tcMainLbl = makeEl("", "SPAN");
tcMainLbl.className = "tc-pin-lbl";
tcMainLbl.setAttribute("data-lbl", "主对话");
const tcMainTxt = makeEl("", "SPAN");
tcMainTxt.className = "tc-pin-txt";
tcMainTxt.textContent = "主对话";
tcMainLbl.appendChild(tcMainTxt);
tcMainBtn.appendChild(tcMainLbl);
const tcMainSep = getEl("tc-main-sep", "SPAN");
tcMainSep.className = "tc-sep";
tcTrack.append(tcThumb, tcMainBtn, tcMainSep);

const tsbRenameForm = getEl("tsb-rename-form", "FORM");
tsbRenameForm.hidden = true;
tsbRenameForm.appendChild(getEl("tsb-title-input", "INPUT"));
const tsbRenameErr = getEl("tsb-rename-err", "DIV");
tsbRenameErr.hidden = true;
topicCrumb.append(tcTrack, tsbRenameForm);

const tcHeadActs = getEl("tc-head-acts", "SPAN");
tcHeadActs.className = "tc-head-acts";
tcHeadActs.hidden = true;
const tsbMoreBtn = getEl("tsb-more-btn", "BUTTON");
const tsbMoreMenu = getEl("tsb-more-menu", "DIV");
const tsbMoreList = getEl("tsb-more-list", "DIV");
const tsbActPin = getEl("tsb-act-pin", "BUTTON");
tsbActPin.className = "tsb-more-item"; tsbActPin.dataset.tsbAct = "pin";
const tsbActRename = getEl("tsb-act-rename", "BUTTON");
tsbActRename.className = "tsb-more-item"; tsbActRename.dataset.tsbAct = "rename";
const tsbActSep = getEl("tsb-act-sep", "HR");
const tsbActClose = getEl("tsb-act-close", "BUTTON");
tsbActClose.className = "tsb-more-item"; tsbActClose.dataset.tsbAct = "close";
tsbMoreList.append(tsbActPin, tsbActRename, tsbActSep, tsbActClose);
tsbMoreMenu.appendChild(tsbMoreList);
tcHeadActs.append(tsbMoreBtn, tsbMoreMenu);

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
collieTop.append(tsbMobBack, topicCrumb, tcHeadActs, tcCtxMenu, tsbRenameErr);
vCollie.appendChild(collieTop);

const notesPane = getEl("notes-pane", "ASIDE");
const thPopList = getEl("collie-threads-list", "DIV");
notesPane.appendChild(thPopList);
vCollie.appendChild(notesPane);
const fileView = getEl("file-view", "ASIDE");
fileView.hidden = true;
appEl.append(vCollie, getEl("worker-drawer", "ASIDE"), fileView, getEl("nav-collie", "A"), getEl("rail-collie", "A"), getEl("pending-wrap", "DIV"));

for (const id of [
  "sidebar", "main", "side-list", "super-empty", "super-pending", "super-composer", "super-input",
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
  hidden: false, visibilityState: "visible", activeElement: null,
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
    if (sel === '[popover="auto"]:popover-open') return [tsbMoreMenu, tcCtxMenu].filter((m) => m.matches(":popover-open"));
    if (sel.includes(".view")) return [vCollie];
    return [];
  },
  addEventListener(t, fn) { if (!docListeners.has(t)) docListeners.set(t, []); docListeners.get(t).push(fn); },
  removeEventListener(t, fn) { const l = docListeners.get(t); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
  dispatchEvent(ev) {
    const e = { defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, target: doc.body, ...ev };
    for (const fn of [...(docListeners.get(e.type) || [])]) fn(e);
    return e;
  },
};

const storeMap = new Map();
const loc = { hash: "#/collie", pathname: "/", search: "", origin: "http://127.0.0.1:17799", href: "http://127.0.0.1:17799/#/collie" };
let serverPins = [];
let pinGate = null;
const timers = new Map();
let nextTimerId = 1;

const sandbox = {
  console, Math, Date, JSON, Set, Map, WeakMap, WeakSet, RegExp, Error, TypeError, Promise, Number, String, Boolean, Array, Object, Symbol,
  URL, URLSearchParams, encodeURIComponent, decodeURIComponent, parseInt, parseFloat, isNaN, isFinite, queueMicrotask,
  setTimeout: (fn, ms) => { const id = nextTimerId++; timers.set(id, { fn, ms }); return id; },
  clearTimeout: (id) => { timers.delete(id); },
  setInterval: () => 1, clearInterval: () => {},
  requestAnimationFrame: (fn) => { fn(Date.now()); return 1; }, cancelAnimationFrame: () => {},
  performance: { now: () => Date.now() },
  CSS: { escape: (s) => String(s), supports: () => false },
  document: doc, location: loc,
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
    matches: q.includes("prefers-reduced-motion: reduce") ? mockReducedMotion : false,
    addEventListener: () => {}, removeEventListener: () => {},
  }),
  ResizeObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  EventSource: class { addEventListener() {} close() {} },
  HTMLElement: class {},
  getComputedStyle: () => ({ getPropertyValue: () => "", transitionDuration: "0s", paddingLeft: "0", paddingRight: "0" }),
  Event: class { constructor(type, init = {}) { this.type = type; Object.assign(this, init); } },
  CustomEvent: class { constructor(type, init = {}) { this.type = type; this.detail = init?.detail; } },
  dispatchEvent: () => true, addEventListener() {}, removeEventListener() {},
  innerWidth: 1440, innerHeight: 900,
  fetch: async (url, init = {}) => {
    const u = String(url || "");
    const body = init.body ? JSON.parse(init.body) : null;
    if (u === "/api/super/topics/pin") {
      if (pinGate) {
        const g = pinGate;
        pinGate = null;
        await g.promise;
      }
      // Exact Go backend PinTopic semantics: append to tail!
      if (body.pinned) {
        if (!serverPins.includes(body.topic)) serverPins = [...serverPins, body.topic];
      } else {
        serverPins = serverPins.filter((x) => x !== body.topic);
      }
      return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true, topic: body.topic, pinned: !!body.pinned, pinned_topics: [...serverPins] }) };
    }
    return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true, entries: [], topics: [], threads: [], agents: [], shells: [], machines: [], dirs: [], workers: [] }) };
  },
};
sandbox.window = sandbox; sandbox.self = sandbox; sandbox.globalThis = sandbox;

const ctx = vm.createContext(sandbox);
vm.runInContext(i18nSrc, ctx);
vm.runInContext(cacheSrc, ctx);
const tailIdx = appSrc.lastIndexOf("})();");
const hookCode = [
  "  globalThis.__T = {",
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
  "    pushSSE: (pins) => {",
  "      reconcileNotebookPinnedTopics(pins.slice());",
  "    },",
  "    getThPopSig: () => thPopSig,",
  "    enterTopicFilter, exitTopicFilter, syncTopicStageUI, toggleTopicPin, renderCollieThreadsMenu,",
  "  };",
  "})();",
].join("\n");
vm.runInContext(appSrc.slice(0, tailIdx) + hookCode, ctx);
const T = sandbox.__T;

const pinBtns = () => tcTrack.children.filter((c) => c.classList.contains("tc-pin-item"));
const segBtns = () => tcTrack.children.filter((c) => c.classList.contains("tc-seg-item"));
const segText = (el) => el.querySelector(".tc-pin-txt")?.textContent || "";
const visibleOrder = () => segBtns().map((c) => (c.classList.contains("is-selected") ? "*" : "") + segText(c));
const flush = async () => { for (let i = 0; i < 6; i++) await new Promise((r) => setImmediate(r)); };

(async () => {
  await flush();

  const entries = [
    { id: "e10", role: "user", text: "t1", topic: "发版规划", at: "2026-12-24T01:00:00Z" },
    { id: "e20", role: "user", text: "t2", topic: "设计评审", at: "2026-12-24T01:01:00Z" },
    { id: "e30", role: "user", text: "t3", topic: "文档整理", at: "2026-12-24T01:02:00Z" },
    { id: "e40", role: "user", text: "t4", topic: "线上排障", at: "2026-12-24T01:03:00Z" },
    { id: "e50", role: "user", text: "t5", topic: "性能压测", at: "2026-12-24T01:04:00Z" },
    { id: "e60", role: "user", text: "t6", topic: "安全审计", at: "2026-12-24T01:05:00Z" },
  ];
  const topics = entries.map((e) => ({ root_id: e.id, topic: e.topic, title: e.topic, latest_id: e.id, latest_at: e.at, total_count: 1, entry_ids: [e.id] }));

  // 1. 3 pins + active unpinned temp topic -> right-click Pin must append optimistically (0 order flip, 0 DOM mutations across optimistic + SSE + HTTP settle)
  serverPins = ["发版规划", "设计评审", "文档整理"];
  T.setMainData({ entries, topics, pinned_topics: serverPins });
  T.enterTopicFilter("e40", "", "e40", { defaultBottom: true, fallbackTopic: "线上排障" });
  assert.deepEqual(visibleOrder(), ["主对话", "发版规划", "设计评审", "文档整理", "*线上排障"]);

  const d1 = makeDeferred();
  pinGate = d1;
  trackMutations = [];
  startedAnims = [];
  pinBtns().at(-1).dispatchEvent({ type: "contextmenu", clientX: 860, clientY: 30 });
  assert.equal(tcCtxPin.textContent, "置顶话题");
  tcCtxPin.dispatchEvent({ type: "click" });
  assert.deepEqual(visibleOrder(), ["主对话", "发版规划", "设计评审", "文档整理", "*线上排障"], "optimistic pin must append to tail, never jump to slot 0");
  assert.equal(pinBtns().at(-1).classList.contains("is-temp"), false, "pinned active topic loses is-temp in-place");
  assert.equal(trackMutations.length, 0, "in-place pin promotion must perform 0 DOM mutations");

  // Simulate SSE arriving before HTTP response & then HTTP response settling
  T.pushSSE(["发版规划", "设计评审", "文档整理", "线上排障"]);
  assert.equal(trackMutations.length, 0, "SSE matching optimistic pin must perform 0 DOM mutations");
  d1.resolve();
  await flush();
  assert.deepEqual(visibleOrder(), ["主对话", "发版规划", "设计评审", "文档整理", "*线上排障"], "settled order matches optimistic order identically");
  assert.equal(trackMutations.length, 0, "HTTP confirmation matching optimistic pin must perform 0 DOM mutations");

  // 2. 4-pin cap + active unpinned temp topic -> right-click Pin causes 0 eviction, 0 DOM mutation, and 2nd right-click shows '取消置顶话题'
  T.exitTopicFilter({ immediate: true });
  serverPins = ["发版规划", "设计评审", "文档整理", "性能压测"];
  T.setMainData({ entries, topics, pinned_topics: serverPins });
  T.enterTopicFilter("e40", "", "e40", { defaultBottom: true, fallbackTopic: "线上排障" });
  assert.deepEqual(visibleOrder(), ["主对话", "发版规划", "设计评审", "文档整理", "性能压测", "*线上排障"]);

  const d2 = makeDeferred();
  pinGate = d2;
  trackMutations = [];
  const capNodeBefore = pinBtns()[3];
  pinBtns().at(-1).dispatchEvent({ type: "contextmenu", clientX: 900, clientY: 30 });
  assert.equal(tcCtxPin.textContent, "置顶话题");
  tcCtxPin.dispatchEvent({ type: "click" });
  assert.deepEqual(visibleOrder(), ["主对话", "发版规划", "设计评审", "文档整理", "性能压测", "*线上排障"], "4-cap optimistic pin must NOT evict 4th pin or jump to slot 0");
  assert.equal(pinBtns()[3], capNodeBefore, "4th pinned pill DOM node must NOT be destroyed/recreated");
  assert.equal(trackMutations.length, 0, "4-cap optimistic pin must perform 0 DOM mutations");
  d2.resolve();
  await flush();
  assert.equal(trackMutations.length, 0, "4-cap settled pin must perform 0 DOM mutations");

  // Right-clicking the 5th overflow pinned pill must truthfully offer Unpin
  pinBtns().at(-1).dispatchEvent({ type: "contextmenu", clientX: 900, clientY: 30 });
  assert.equal(tcCtxPin.textContent, "取消置顶话题", "5th pinned overflow active pill must show Unpin in context menu");
  tcCtxPin.dispatchEvent({ type: "click" });
  await flush();
  assert.equal(trackMutations.length, 0, "unpinning 5th overflow active pill keeps visible strip stable with 0 mutations");

  // 3. 5 pins at 4-cap -> unpinning 2nd promotes 5th cleanly with minimal DOM mutations (1 remove + 1 append) + FLIP + 0 cancel on settle
  T.exitTopicFilter({ immediate: true });
  serverPins = ["发版规划", "设计评审", "文档整理", "性能压测", "安全审计"];
  T.setMainData({ entries, topics, pinned_topics: serverPins });
  assert.deepEqual(visibleOrder(), ["*主对话", "发版规划", "设计评审", "文档整理", "性能压测"]);
  const stayNodes = [pinBtns()[0], pinBtns()[2], pinBtns()[3]];

  const d3 = makeDeferred();
  pinGate = d3;
  trackMutations = [];
  startedAnims = [];
  pinBtns()[1].dispatchEvent({ type: "contextmenu", clientX: 660, clientY: 30 });
  tcCtxPin.dispatchEvent({ type: "click" });
  assert.deepEqual(visibleOrder(), ["*主对话", "发版规划", "文档整理", "性能压测", "安全审计"], "unpinning 2nd promotes 5th into 4th slot immediately");
  assert.equal(pinBtns()[0], stayNodes[0]);
  assert.equal(pinBtns()[1], stayNodes[1]);
  assert.equal(pinBtns()[2], stayNodes[2]);
  assert.equal(trackMutations.length, 2, "must only remove unpinned pill and append promoted pill (no re-inserting stationary pills)");
  assert.ok(startedAnims.length >= 2, "must start compositor FLIP + entry animations");
  assert.equal(tcTrack.classList.contains("is-flipping"), true, "non-overflowing track enables .is-flipping guard during FLIP");

  // HTTP settle must NOT mutate DOM or cancel running FLIP animations!
  d3.resolve();
  await flush();
  assert.equal(trackMutations.length, 2, "HTTP settle must perform 0 additional DOM mutations");
  assert.equal(startedAnims.some((a) => a.canceled), false, "HTTP settle must NOT cancel running FLIP animations");
  for (const a of startedAnims) a.finish();
  await flush();
  assert.equal(tcTrack.classList.contains("is-flipping"), false, ".is-flipping must clear once FLIP finishes");

  // 4. Unpinning middle pin in Main view animates Main anchor + divider + surviving pins monotonically
  serverPins = ["发版规划", "设计评审", "文档整理"];
  T.setMainData({ entries, topics, pinned_topics: serverPins });
  trackMutations = [];
  startedAnims = [];
  pinBtns()[1].dispatchEvent({ type: "contextmenu", clientX: 700, clientY: 30 });
  tcCtxPin.dispatchEvent({ type: "click" });
  await flush();
  assert.equal(trackMutations.length, 1, "unpinning middle pin must execute exactly 1 DOM removal");
  assert.ok(startedAnims.some((a) => a.el === tcMainBtn), "Main anchor must participate in centered FLIP glide");
  assert.ok(startedAnims.some((a) => a.el === tcMainSep), "divider must participate in centered FLIP glide");
  for (const a of startedAnims) a.finish();
  await flush();

  // 5. Unpinning last pin in Main view defers child removal during #topic-crumb hide fade (0px jump), then cleans up on finish
  serverPins = ["发版规划"];
  T.setMainData({ entries, topics, pinned_topics: serverPins });
  assert.equal(topicCrumb.hidden, false);
  const hideAnim = makeFakeAnim(topicCrumb, [{ opacity: 1 }, { opacity: 0 }], { duration: 130 });
  nextHideAnim = hideAnim;
  trackMutations = [];
  pinBtns()[0].dispatchEvent({ type: "contextmenu", clientX: 720, clientY: 30 });
  tcCtxPin.dispatchEvent({ type: "click" });
  assert.equal(topicCrumb.hidden, true, "#topic-crumb marks hidden to start CSS fade-out");
  assert.equal(pinBtns().length, 1, "last pill stays mounted during active hide fade so #topic-crumb does not shrink/jump");
  assert.equal(trackMutations.length, 0, "0 DOM mutations while hide fade is running");
  hideAnim.finish();
  await flush();
  assert.equal(pinBtns().length, 0, "departed pill is cleaned up cleanly once hide fade completes");

  // Reduced motion: last pin unpin cleans up immediately without waiting
  mockReducedMotion = true;
  serverPins = ["发版规划"];
  T.setMainData({ entries, topics, pinned_topics: serverPins });
  startedAnims = [];
  pinBtns()[0].dispatchEvent({ type: "contextmenu", clientX: 720, clientY: 30 });
  tcCtxPin.dispatchEvent({ type: "click" });
  assert.equal(topicCrumb.hidden, true);
  assert.equal(pinBtns().length, 0, "reduced motion removes last pill immediately");
  assert.equal(startedAnims.length, 0, "reduced motion starts 0 FLIP animations");
  await flush();
  mockReducedMotion = false;

  // 6. Rapid reopen of #tc-ctx-menu releases stale closePin so menu never teleports back to previous coords
  serverPins = ["发版规划", "设计评审", "文档整理"];
  T.setMainData({ entries, topics, pinned_topics: serverPins });
  pinBtns()[0].dispatchEvent({ type: "contextmenu", clientX: 600, clientY: 30 });
  assert.equal(tcCtxMenu.style.getPropertyValue("left"), "600px");
  // Simulate pending closePin from previous dismiss and immediately reopen at new X
  tcCtxMenu._closePin = { prev: { left: "600px", top: "30px" }, timer: 999, onEnd: null };
  pinBtns()[2].dispatchEvent({ type: "contextmenu", clientX: 820, clientY: 30 });
  assert.equal(tcCtxMenu._closePin, null, "reopening #tc-ctx-menu must release any lingering closePin");
  assert.equal(tcCtxMenu.style.getPropertyValue("left"), "820px", "reopened menu keeps new coordinates");

  // 7. Rapid same-topic Unpin -> Pin mid-flight converges smoothly without order reversal
  T.enterTopicFilter("e10", "", "e10", { defaultBottom: true, fallbackTopic: "发版规划" });
  assert.deepEqual(visibleOrder(), ["主对话", "*发版规划", "设计评审", "文档整理"]);
  const d7 = makeDeferred();
  pinGate = d7;
  // Unpin active 发版规划 -> moves to temp tail and dispatches in-flight request on d7
  pinBtns()[0].dispatchEvent({ type: "contextmenu", clientX: 640, clientY: 30 });
  tcCtxPin.dispatchEvent({ type: "click" });
  await Promise.resolve();
  await Promise.resolve();
  assert.deepEqual(visibleOrder(), ["主对话", "设计评审", "文档整理", "*发版规划"]);
  // Immediately re-pin while first unpin is still in-flight -> stays at tail (no jump to slot 0!)
  trackMutations = [];
  pinBtns().at(-1).dispatchEvent({ type: "contextmenu", clientX: 800, clientY: 30 });
  assert.equal(tcCtxPin.textContent, "置顶话题");
  tcCtxPin.dispatchEvent({ type: "click" });
  assert.deepEqual(visibleOrder(), ["主对话", "设计评审", "文档整理", "*发版规划"], "rapid re-pin keeps topic calmly at tail");
  assert.equal(trackMutations.length, 0, "rapid re-pin at tail performs 0 DOM mutations");
  d7.resolve();
  await flush();
  assert.deepEqual(visibleOrder(), ["主对话", "设计评审", "文档整理", "*发版规划"], "settled rapid toggle matches optimistic order");
  assert.equal(trackMutations.length, 0, "settled rapid toggle performs 0 extra DOM mutations");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`
	out, err := runNodeScript(t, ".", script, appJSPath)
	if err != nil {
		t.Fatalf("topbar pin animation stability test failed: %v\n%s", err, string(out))
	}
}
