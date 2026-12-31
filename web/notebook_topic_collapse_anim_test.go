package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNotebookTopicCollapseAnimContractsAndRuntime guards all three root causes
// behind broken Notebook collapse/expand animations in topic view (and settled
// main view / narrow desktop):
//  1. syncNotebookVisibility must apply .is-collie-gliding + .is-notes-shifting
//     via syncCollieLeftShift immediately after toggling .has-notes — BEFORE any
//     synchronous layout read (applyColliePos / syncToastTopOffset) — and skip
//     redundant scroll-anchor reflows when !wasNotesLeft && !notesLeft.
//  2. Tablet / narrow-desktop (@media max-width: 1279px) .notepane open/close
//     transitions must carry content-visibility allow-discrete so content never
//     blanks out at frame 0 while the drawer slides off-screen.
//  3. runNotebookTransition must keep maxHeight >= max(fromH, toH) during WAAPI
//     height collapse (preventing 760px -> 560px frame-0 cliff clamp) and run
//     ancestor-deduplicated section FLIP when scrollTop is at 0 even if
//     resetScrollTop is requested.
func TestNotebookTopicCollapseAnimContractsAndRuntime(t *testing.T) {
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
const demoJS = fs.readFileSync(path.join(process.cwd(), "..", "docs", "demo", "app.js"), "utf8");
const demoCSS = fs.readFileSync(path.join(process.cwd(), "..", "docs", "demo", "app.css"), "utf8");

// 1. CSS contracts on both web/app.css and docs/demo/app.css
for (const [label, css] of [["web/app.css", webCSS], ["docs/demo/app.css", demoCSS]]) {
  assert.ok(
    css.includes("#v-collie.is-collie-gliding .topic-crumb { will-change: transform; }"),
    label + ": #v-collie.is-collie-gliding must promote .topic-crumb alongside thread/working/composer"
  );
  const narrowStart = css.indexOf("/* Non-wide desktop & touch (< 1280px, hover: none, pointer: coarse): unified top-right dropdown floating card anchored below #open-notes-btn */");
  const mobileStart = css.indexOf("@media (max-width: 760px)", narrowStart);
  assert.ok(narrowStart >= 0 && mobileStart > narrowStart, label + ": narrow <=1279px dropdown media block must exist before mobile <=760px");
  const narrowBlock = css.slice(narrowStart, mobileStart);
  assert.ok(
    narrowBlock.includes("content-visibility 0ms allow-discrete;"),
    label + ": <=1279px open dropdown .notepane transition must include content-visibility allow-discrete"
  );
  assert.ok(
    narrowBlock.includes("content-visibility 0ms linear 130ms allow-discrete;"),
    label + ": <=1279px closing dropdown .notepane.is-hidden must delay content-visibility hidden until dismiss completes"
  );
}

// 2. Runtime verification against both web/app.js and docs/demo/app.js
function runRuntimeSuite(label, src) {
  const byId = new Map();
  let layoutReads = [];
  let mutationLog = [];

  function mkClassList(owner) {
    const s = new Set();
    return {
      add(...cs) {
        for (const c of cs) {
          if (!c) continue;
          s.add(c);
          mutationLog.push({ id: owner.id, op: "add", c, hasNotes: s.has("has-notes"), shifting: s.has("is-notes-shifting") });
        }
      },
      remove(...cs) {
        for (const c of cs) {
          s.delete(c);
          mutationLog.push({ id: owner.id, op: "remove", c, hasNotes: s.has("has-notes"), shifting: s.has("is-notes-shifting") });
        }
      },
      toggle(c, force) {
        const next = force === undefined ? !s.has(c) : !!force;
        if (next) s.add(c);
        else s.delete(c);
        mutationLog.push({ id: owner.id, op: "toggle", c, next, hasNotes: s.has("has-notes"), shifting: s.has("is-notes-shifting") });
        return next;
      },
      contains(c) { return s.has(c); },
      [Symbol.iterator]() { return s[Symbol.iterator](); },
    };
  }

  function mkStyle() {
    const m = new Map();
    return {
      transform: "",
      height: "",
      opacity: "",
      width: "",
      setProperty(k, v) { m.set(k, String(v)); },
      getPropertyValue(k) { return m.get(k) || ""; },
      removeProperty(k) { m.delete(k); },
    };
  }

  const animCalls = [];
  function mkEl(id, extra = {}) {
    const attrs = new Map();
    const listeners = new Map();
    const el = {
      id,
      hidden: false,
      inert: false,
      tabIndex: 0,
      textContent: "",
      innerHTML: "",
      scrollTop: 0,
      children: [],
      dataset: {},
      isConnected: true,
      style: mkStyle(),
      _rect: { top: 0, left: 0, width: 256, height: 320, bottom: 320, right: 256 },
      getBoundingClientRect() { return { ...this._rect }; },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      hasAttribute(k) { return attrs.has(k); },
      removeAttribute(k) { attrs.delete(k); },
      addEventListener(ev, fn) { (listeners.get(ev) || listeners.set(ev, []).get(ev)).push(fn); },
      removeEventListener(ev, fn) {
        const arr = listeners.get(ev);
        if (arr) { const i = arr.indexOf(fn); if (i >= 0) arr.splice(i, 1); }
      },
      dispatchEvent(ev) { for (const fn of [...(listeners.get(ev.type) || [])]) fn(ev); },
      append(...nodes) { for (const n of nodes) if (n && typeof n === "object") this.children.push(n); },
      appendChild(n) { if (n && typeof n === "object") this.children.push(n); return n; },
      insertBefore(n) { if (n && typeof n === "object") this.children.push(n); return n; },
      removeChild(n) { const i = this.children.indexOf(n); if (i >= 0) this.children.splice(i, 1); return n; },
      replaceChildren(...nodes) { this.children = nodes.filter((n) => n && typeof n === "object"); },
      remove() {},
      matches() { return false; },
      _qsCache: new Map(),
      querySelector(sel) {
        if (!sel) return null;
        if (this._qsCache.has(sel)) return this._qsCache.get(sel);
        const sub = mkEl("");
        this._qsCache.set(sel, sub);
        return sub;
      },
      querySelectorAll() { return []; },
      closest() { return null; },
      contains(node) { return this === node || this.children.some((c) => c === node || c.contains?.(node)); },
      focus() {},
      blur() {},
      animate(keyframes, options) {
        const rec = { el: this, id: this.id, keyframes, options, cancelled: false, onfinish: null, oncancel: null };
        rec.cancel = () => { rec.cancelled = true; };
        rec.effect = { getComputedTiming: () => ({ progress: 0 }) };
        // Simulate real browser: starting translate3d(0, dy, 0) immediately shifts live getBoundingClientRect().top of self & descendants!
        const m = /^translate3d\(0,\s*([-\d.]+)px,\s*0\)$/.exec(keyframes?.[0]?.transform || "");
        if (m) {
          const dy = parseFloat(m[1]);
          const shiftTree = (node) => {
            if (node?._rect) { node._rect = { ...node._rect, top: node._rect.top + dy, bottom: node._rect.bottom + dy }; }
            for (const ch of node?.children || []) shiftTree(ch);
          };
          shiftTree(this);
        }
        animCalls.push(rec);
        return rec;
      },
      ...extra,
    };
    el.classList = mkClassList(el);
    if (id) byId.set(id, el);
    return el;
  }

  const appEl = mkEl("app");
  const colEl = mkEl("v-collie");
  const notesPane = mkEl("notes-pane");
  const npBody = mkEl("np-body");
  const npRef = mkEl("np-ref");
  const npOther = mkEl("np-sec-other-topics");
  const npPlans = mkEl("np-sec-plans");
  const npFiles = mkEl("np-sec-files");
  const npTimers = mkEl("np-sec-timers");
  const npWbFiles = mkEl("np-wb-files");
  const npWbTimers = mkEl("np-wb-timers");
  npRef.children = [npOther, npPlans, npFiles, npTimers];
  const superThread = mkEl("super-thread");
  const superWorking = mkEl("super-working");
  const superComposer = mkEl("super-composer");
  const topicCrumb = mkEl("topic-crumb");
  const openNotesBtn = mkEl("open-notes-btn");
  const toastHost = mkEl("toasts");
  toastHost.children = [mkEl("toast-1")];
  const collieTop = mkEl("collie-top-el");
  Object.defineProperty(collieTop, "offsetHeight", {
    get() {
      layoutReads.push({ src: "collieTop.offsetHeight", hasNotes: colEl.classList.contains("has-notes"), shifting: colEl.classList.contains("is-notes-shifting") });
      return 60;
    },
  });
  const scroller = mkEl("collie-scroller");
  Object.defineProperty(scroller, "clientHeight", {
    get() {
      layoutReads.push({ src: "scroller.clientHeight", hasNotes: colEl.classList.contains("has-notes"), shifting: colEl.classList.contains("is-notes-shifting") });
      return 800;
    },
  });
  Object.defineProperty(scroller, "scrollHeight", {
    get() {
      layoutReads.push({ src: "scroller.scrollHeight", hasNotes: colEl.classList.contains("has-notes"), shifting: colEl.classList.contains("is-notes-shifting") });
      return 2400;
    },
  });
  colEl.querySelector = (sel) => {
    if (sel === ".viewer.chatbg") return scroller;
    if (sel === ".collie-top") return collieTop;
    return null;
  };
  const fvPane = mkEl("file-view"); fvPane.hidden = true;
  const wdDrawer = mkEl("worker-drawer"); wdDrawer.hidden = true;
  const tdDrawer = mkEl("thread-drawer"); tdDrawer.hidden = true;

  // Extract syncCollieLeftShift, syncNotebookVisibility, and runNotebookTransition context directly from full bundle.
  const storage = new Map([["sidePane", "threads"]]);
  const rafQ = [];
  const docQsCache = new Map();
  const doc = {
    documentElement: mkEl("html"),
    body: mkEl("body"),
    activeElement: null,
    visibilityState: "visible",
    hidden: false,
    querySelector(sel) {
      if (!sel || sel === "dialog[open]" || sel.includes(":popover-open") || sel.includes(".is-open") || sel.includes(".open")) return null;
      if (sel === "#v-collie .viewer.chatbg") return scroller;
      if (sel === "#v-collie .collie-top") return collieTop;
      const m = /^#([a-zA-Z0-9_-]+)$/.exec(sel);
      if (m) return byId.get(m[1]) || mkEl(m[1]);
      if (docQsCache.has(sel)) return docQsCache.get(sel);
      const stub = mkEl("");
      docQsCache.set(sel, stub);
      return stub;
    },
    querySelectorAll() { return []; },
    getElementById(id) { return byId.get(id) || mkEl(id); },
    createElement(tag) { return mkEl(""); },
    createDocumentFragment() { return mkEl(""); },
    createTextNode(t) { return { textContent: String(t || "") }; },
    addEventListener() {},
    removeEventListener() {},
    dispatchEvent() {},
  };

  const timers = new Map();
  let nextTid = 1;
  const ctx = {
    console,
    Math, Date, JSON, Set, Map, Array, Object, String, Number, Boolean, RegExp, Error, Promise,
    performance: { now: () => 5000 },
    innerWidth: 1920,
    innerHeight: 1080,
    devicePixelRatio: 1,
    location: { hash: "#/collie", pathname: "/", search: "", href: "http://127.0.0.1/#/collie" },
    history: { replaceState() {}, pushState() {}, state: null },
    navigator: { userAgent: "Mozilla/5.0", language: "zh-CN", languages: ["zh-CN"], clipboard: { writeText: async () => {} } },
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: (k) => storage.delete(k),
    },
    sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    matchMedia: (q) => ({
      matches: q.includes("min-width: 1280px") || q.includes("hover: hover") || q.includes("pointer: fine") || q.includes("no-preference"),
      media: q,
      addEventListener() {},
      removeEventListener() {},
    }),
    requestAnimationFrame: (fn) => { rafQ.push(fn); return rafQ.length; },
    cancelAnimationFrame: () => {},
    setTimeout: (fn) => { const id = nextTid++; timers.set(id, fn); return id; },
    clearTimeout: (id) => { timers.delete(id); },
    setInterval: () => 1,
    clearInterval: () => {},
    addEventListener() {},
    removeEventListener() {},
    dispatchEvent() {},
    getComputedStyle: () => ({ getPropertyValue: () => "" }),
    CSS: { escape: (s) => String(s), supports: () => true },
    document: doc,
    fetch: async () => ({ ok: true, status: 200, json: async () => ({}), text: async () => "" }),
    HTMLDialogElement: class {},
    Event: class { constructor(t) { this.type = t; } },
    CustomEvent: class { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
    EventSource: function () { this.close = () => {}; this.addEventListener = () => {}; },
    MutationObserver: function () { this.observe = () => {}; this.disconnect = () => {}; },
    ResizeObserver: function () { this.observe = () => {}; this.disconnect = () => {}; },
    IntersectionObserver: function () { this.observe = () => {}; this.disconnect = () => {}; },
    I18N: { t: (k, f) => f || k, lang: () => "zh-CN", apply: () => {} },
    COLLIE_CACHE: { get: async () => null, set: async () => {}, del: async () => {}, clear: async () => {} },
  };
  ctx.window = ctx;
  ctx.self = ctx;
  ctx.globalThis = ctx;

  const marker = "  boot();\n})();";
  const lastIdx = src.lastIndexOf(marker);
  assert.ok(lastIdx > 0, label + ": bundle boot marker not found");
  const expose = [
    "  globalThis.__TEST = {",
    "    setView: (v) => { view = v; },",
    "    setBooted: (v) => { booted = !!v; },",
    "    setActiveTopic: (r) => { activeThreadRoot = r; },",
    "    setSidePanePref: (p) => { sidePanePref = p; },",
    "    setCollieInitialAnchor: (v) => { collieInitialAnchor = v; },",
    "    syncNotebookVisibility: (o) => syncNotebookVisibility(o),",
    "    runNotebookTransition: (fn, o) => runNotebookTransition(fn, o),",
    "    stopNotebookTransition: () => stopNotebookTransition(),",
    "    setNotesOpen: (v) => { notesOpen = v; },",
    "  };",
    "})();",
  ].join("\n");
  vm.createContext(ctx);
  vm.runInContext(src.slice(0, lastIdx) + expose + src.slice(lastIdx + marker.length), ctx, { filename: label });

  const T = ctx.__TEST;
  T.setBooted(true);
  T.setView("collie");
  T.setActiveTopic("e101");
  T.setCollieInitialAnchor(null);
  T.setSidePanePref("threads");
  T.syncNotebookVisibility({ immediate: true });
  assert.equal(colEl.classList.contains("has-notes"), true, label + ": baseline topic view opens notes");

  // Case A: Hide notes in Topic View (with active toast & settled collieInitialAnchor=null)
  // -> must apply .is-notes-shifting BEFORE ANY layout read, and skip redundant scroller layout reads!
  layoutReads = [];
  mutationLog = [];
  T.setSidePanePref("none");
  T.syncNotebookVisibility();
  assert.equal(colEl.classList.contains("has-notes"), false, label + ": hide clears has-notes");
  assert.equal(colEl.classList.contains("is-notes-shifting"), true, label + ": hide enables is-notes-shifting");
  assert.equal(colEl.classList.contains("is-collie-gliding"), true, label + ": hide enables is-collie-gliding");
  assert.equal(
    layoutReads.filter((r) => r.src.startsWith("scroller.")).length,
    0,
    label + ": right-slot hide must not trigger redundant scroller layout flush"
  );
  for (const r of layoutReads) {
    assert.equal(
      r.shifting,
      true,
      label + ": any layout read (" + r.src + ") after has-notes toggle must observe is-notes-shifting=true"
    );
  }

  // Case B: Show notes back in Topic View -> same invariant!
  layoutReads = [];
  mutationLog = [];
  T.setSidePanePref("threads");
  T.syncNotebookVisibility();
  assert.equal(colEl.classList.contains("has-notes"), true, label + ": show restores has-notes");
  assert.equal(colEl.classList.contains("is-notes-shifting"), true, label + ": show enables is-notes-shifting");
  assert.equal(
    layoutReads.filter((r) => r.src.startsWith("scroller.")).length,
    0,
    label + ": right-slot show must not trigger redundant scroller layout flush"
  );
  for (const r of layoutReads) {
    assert.equal(
      r.shifting,
      true,
      label + ": show layout read (" + r.src + ") must observe is-notes-shifting=true"
    );
  }

  // Case C: runNotebookTransition shrinking from 760px -> 438px (above 560px compact cap) with scrollTop=0 & resetScrollTop=true
  // -> card WAAPI animation carries maxHeight >= 760.0px, and #np-ref + #np-sec-plans receive ancestor-deduplicated FLIP!
  T.stopNotebookTransition();
  T.setNotesOpen(true);
  notesPane.classList.remove("is-hidden");
  colEl.classList.remove("no-notes-anim");
  npRef.hidden = npOther.hidden = npPlans.hidden = false;
  npBody.scrollTop = 0;
  notesPane._rect = { top: 99, left: 1550, width: 256, height: 760, bottom: 859, right: 1806 };
  npRef._rect = { top: 457, left: 1550, width: 256, height: 300, bottom: 757, right: 1806 };
  npOther._rect = { top: 468, left: 1550, width: 256, height: 90, bottom: 558, right: 1806 };
  npPlans._rect = { top: 568, left: 1550, width: 256, height: 180, bottom: 748, right: 1806 };
  animCalls.length = 0;
  T.runNotebookTransition(() => {
    notesPane._rect = { top: 99, left: 1550, width: 256, height: 438.6, bottom: 537.6, right: 1806 };
    // #np-ref moves up by 176px, #np-other shrinks by 29px so #np-plans moves up by 205px (176 + 29)
    npRef._rect = { top: 281, left: 1550, width: 256, height: 150, bottom: 431, right: 1806 };
    npOther._rect = { top: 292, left: 1550, width: 256, height: 61, bottom: 353, right: 1806 };
    npPlans._rect = { top: 363, left: 1550, width: 256, height: 60, bottom: 423, right: 1806 };
  }, { isCollapse: true, resetScrollTop: true });

  const cardAnim = animCalls.find((a) => a.el === notesPane);
  assert.equal(cardAnim, undefined, label + ": collapse must NOT run layout-reflow height WAAPI animation on frosted #notes-pane");

  // Case C2: Expanding (438.6px -> 760px) uses pure GPU clipPath reveal (zero height layout reflow)
  T.stopNotebookTransition();
  notesPane._rect = { top: 99, left: 1550, width: 256, height: 438.6, bottom: 537.6, right: 1806 };
  animCalls.length = 0;
  T.runNotebookTransition(() => {
    notesPane._rect = { top: 99, left: 1550, width: 256, height: 760, bottom: 859, right: 1806 };
  }, { isCollapse: false });
  const expAnim = animCalls.find((a) => a.el === notesPane);
  assert.ok(expAnim, label + ": expand runs GPU clipPath reveal on #notes-pane");
  assert.equal(expAnim.keyframes[0].height, undefined, label + ": expand must NOT animate height");
  assert.ok(String(expAnim.keyframes[0].clipPath || "").startsWith("inset(0 0 "), label + ": expand uses inset clipPath");
  assert.equal(expAnim.keyframes[1].clipPath, "inset(0 0 0px 0 round 18px)", label + ": expand reveals full rounded card");

  // Re-run Case C collapse section FLIP check
  T.stopNotebookTransition();
  notesPane._rect = { top: 99, left: 1550, width: 256, height: 760, bottom: 859, right: 1806 };
  npRef._rect = { top: 457, left: 1550, width: 256, height: 300, bottom: 757, right: 1806 };
  npOther._rect = { top: 468, left: 1550, width: 256, height: 90, bottom: 558, right: 1806 };
  npPlans._rect = { top: 568, left: 1550, width: 256, height: 180, bottom: 748, right: 1806 };
  animCalls.length = 0;
  T.runNotebookTransition(() => {
    notesPane._rect = { top: 99, left: 1550, width: 256, height: 438.6, bottom: 537.6, right: 1806 };
    npRef._rect = { top: 281, left: 1550, width: 256, height: 150, bottom: 431, right: 1806 };
    npOther._rect = { top: 292, left: 1550, width: 256, height: 61, bottom: 353, right: 1806 };
    npPlans._rect = { top: 363, left: 1550, width: 256, height: 60, bottom: 423, right: 1806 };
  }, { isCollapse: true, resetScrollTop: true });

  const refAnim = animCalls.find((a) => a.el === npRef);
  const otherAnim = animCalls.find((a) => a.el === npOther);
  const plansAnim = animCalls.find((a) => a.el === npPlans);
  assert.ok(refAnim, label + ": #np-ref must FLIP when scrollTop=0 despite resetScrollTop=true");
  assert.equal(refAnim.keyframes[0].transform, "translate3d(0, 176.0px, 0)", label + ": #np-ref FLIP dy=176.0px");
  assert.equal(otherAnim, undefined, label + ": #np-sec-other-topics must NOT double-FLIP when dy equals parent #np-ref dy");
  assert.ok(plansAnim, label + ": #np-sec-plans must receive residual FLIP beyond #np-ref");
  assert.equal(plansAnim.keyframes[0].transform, "translate3d(0, 29.0px, 0)", label + ": #np-sec-plans FLIP subtracts parent #np-ref dy (205 - 176 = 29.0px)");

  // Case D: When scrollTop > 1 and resetScrollTop=true, section FLIP must still be skipped cleanly
  T.stopNotebookTransition();
  npBody.scrollTop = 120;
  notesPane._rect = { top: 99, left: 1550, width: 256, height: 620, bottom: 719, right: 1806 };
  npRef._rect = { top: 300, left: 1550, width: 256, height: 200, bottom: 500, right: 1806 };
  animCalls.length = 0;
  T.runNotebookTransition(() => {
    notesPane._rect = { top: 99, left: 1550, width: 256, height: 340, bottom: 439, right: 1806 };
    npRef._rect = { top: 230, left: 1550, width: 256, height: 100, bottom: 330, right: 1806 };
  }, { isCollapse: true, resetScrollTop: true });
  assert.equal(animCalls.find((a) => a.el === npRef), undefined, label + ": scrolled body with resetScrollTop=true must skip section FLIP");
  assert.equal(npBody.scrollTop, 0, label + ": resetScrollTop resets scrollTop to 0");
}

runRuntimeSuite("web/app.js", webJS);
runRuntimeSuite("docs/demo/app.js", demoJS);
console.log("ALL_NOTEBOOK_TOPIC_COLLAPSE_ANIM_OK");
`

	out, err := runNodeScript(t, ".", script, appJSPath, appCSSPath)
	if err != nil {
		t.Fatalf("notebook topic collapse anim regression test failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "ALL_NOTEBOOK_TOPIC_COLLAPSE_ANIM_OK") {
		t.Fatalf("expected completion marker, got:\n%s", out)
	}
}
