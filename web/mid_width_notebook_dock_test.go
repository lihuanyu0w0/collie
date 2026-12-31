package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMidWidthNotebookDockAndSidebarCoordination(t *testing.T) {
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
const i18nSrc = fs.readFileSync(path.join(process.cwd(), "i18n.js"), "utf8");

// 1. CSS contracts across both web/app.css and docs/demo/app.css
for (const [label, css] of [["web/app.css", webCSS], ["docs/demo/app.css", demoCSS]]) {
  const dockComment = "/* Mid-width / half-screen & iPad (761-1000px): unmasked right-docked 1px hairline rail pushing main conversation */";
  const dockIdx = css.indexOf(dockComment);
  assert.ok(dockIdx >= 0, label + ": missing mid-width notebook dock CSS block");
  const dockEnd = css.indexOf("@media (prefers-reduced-motion: reduce)", dockIdx);
  assert.ok(dockEnd > dockIdx, label + ": mid-width notebook dock CSS block must precede reduced-motion override");
  const dockBlock = css.slice(dockIdx, dockEnd);

  for (const needle of [
    "@media (min-width: 761px) and (max-width: 1000px)",
    "--notes-mid-w: clamp(272px, calc(196px + 10vw), 296px);",
    "grid-template-columns: minmax(0, 1fr) 0px;",
    "#v-collie.has-notes {",
    "grid-template-columns: minmax(0, 1fr) var(--notes-mid-w);",
    ".notes-scrim {",
    "display: none !important;",
    "grid-column: 2 / 3;",
    "grid-row: 1 / 4;",
    "position: relative;",
    "border-radius: 0;",
    "border-left: 1px solid var(--line);",
    "background: var(--bg);",
    "box-shadow: none;",
    "backdrop-filter: none;",
    "-webkit-backdrop-filter: none;",
  ]) {
    assert.ok(dockBlock.includes(needle), label + ": mid-width dock block missing " + needle);
  }
  assert.equal(/#[0-9a-f]{3,8}\b|rgba?\(/i.test(dockBlock), false, label + ": mid-width dock block must use theme tokens only (no hardcoded colors)");

  // Liquid glass floating rounded overlay must be narrowed to >=1001px (never hijack 761-1000px)
  assert.equal(
    css.includes("@media (min-width: 761px) and (max-width: 1279px), (min-width: 761px) and (hover: none), (min-width: 761px) and (pointer: coarse)"),
    false,
    label + ": liquid-glass floating frosted sheet must not apply to 761-1000px"
  );
  assert.ok(
    css.includes("@media (min-width: 1001px) and (max-width: 1279px), (min-width: 1001px) and (hover: none), (min-width: 1001px) and (pointer: coarse)"),
    label + ": liquid-glass floating frosted sheet must stay intact for >=1001px narrow/touch viewports"
  );
  assert.ok(
    css.includes("border-left-color: var(--glass-side-edge);"),
    label + ": mid-width dock aligns hairline border token with desktop side-drawer"
  );
  // Wide desktop & mobile <=760px rules remain intact
  assert.ok(css.includes("@media (min-width: 1280px) and (hover: hover) and (pointer: fine)"), label + ": wide desktop notes media block preserved");
  assert.ok(css.includes("/* Mobile (<= 760px): unified rounded bottom sheet aligned with .filepane / .workerpane */"), label + ": mobile <=760px bottom sheet preserved");
}

// 2. Runtime VM tests across both web/app.js and docs/demo/app.js
function runRuntimeSuite(label, src) {
  let vpW = 820;
  let vpH = 1080;
  let coarse = false;
  const storage = new Map();
  const bySel = new Map();
  const docListeners = new Map();
  const winListeners = new Map();
  const mqlListeners = [];

  function makeClassList(initial = []) {
    const s = new Set(initial);
    return {
      add(...cs) { for (const c of cs) if (c) s.add(c); },
      remove(...cs) { for (const c of cs) s.delete(c); },
      toggle(c, f) { const on = f === undefined ? !s.has(c) : !!f; if (on) s.add(c); else s.delete(c); return on; },
      contains(c) { return s.has(c); },
      [Symbol.iterator]() { return s[Symbol.iterator](); },
    };
  }

  function makeEl(id, tagName = "DIV", classes = []) {
    const attrs = new Map();
    const listeners = new Map();
    const props = new Map();
    const el = {
      id, tagName, value: "", textContent: "", innerHTML: "",
      hidden: false, disabled: false, checked: false, open: false, inert: false,
      title: "", tabIndex: 0,
      scrollTop: 0, scrollHeight: 800, clientHeight: 600, clientWidth: 760, offsetWidth: 760, offsetHeight: 60,
      dataset: {},
      classList: makeClassList(classes),
      children: [],
      style: {
        transform: "", opacity: "", width: "", height: "", marginLeft: "", clipPath: "",
        setProperty(k, v) { props.set(k, String(v)); },
        getPropertyValue(k) { return props.get(k) || ""; },
        removeProperty(k) { props.delete(k); },
      },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      hasAttribute(k) { return attrs.has(k); },
      removeAttribute(k) { attrs.delete(k); },
      addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
      removeEventListener(type, fn) { const a = listeners.get(type); if (a) { const i = a.indexOf(fn); if (i >= 0) a.splice(i, 1); } },
      dispatch(type, ev = {}) {
        const e = { type, target: el, preventDefault() {}, stopPropagation() {}, stopImmediatePropagation() {}, ...ev };
        for (const fn of [...(listeners.get(type) || [])]) fn(e);
        return e;
      },
      _qs: Object.create(null),
      querySelector(sel) {
        if (sel === "dialog[open]") return null;
        if (bySel.has(sel)) return bySel.get(sel);
        if (!el._qs[sel]) el._qs[sel] = makeEl("", "DIV");
        return el._qs[sel];
      },
      querySelectorAll() { return []; },
      closest() { return null; },
      contains(node) { return node === el; },
      append(...nodes) { for (const n of nodes) if (n) el.children.push(n); },
      appendChild(n) { if (n) el.children.push(n); return n; },
      removeChild(n) { const i = el.children.indexOf(n); if (i >= 0) el.children.splice(i, 1); return n; },
      insertBefore(n) { if (n) el.children.push(n); return n; },
      after() {},
      click() { el.dispatch("click"); },
      scrollIntoView() {},
      matches() { return false; },
      remove() {},
      focus() {},
      blur() {},
      getBoundingClientRect() { return { left: 0, top: 0, right: el.clientWidth, bottom: el.clientHeight, width: el.clientWidth, height: el.clientHeight }; },
    };
    if (id) bySel.set("#" + id, el);
    return el;
  }

  const appEl = makeEl("app", "DIV", ["app"]);
  const sideEl = makeEl("side", "ASIDE", ["side"]);
  bySel.set(".side", sideEl);
  const sideFullEl = makeEl("side-full", "DIV", ["side-full"]);
  bySel.set(".side .side-full", sideFullEl);
  const sideScrimEl = makeEl("side-scrim", "DIV", ["side-scrim"]);
  const colEl = makeEl("v-collie", "SECTION", ["view"]);
  const collieTopEl = makeEl("collie-top", "DIV", ["collie-top"]);
  bySel.set("#v-collie .collie-top", collieTopEl);
  const viewerEl = makeEl("collie-viewer", "DIV", ["viewer", "chatbg"]);
  bySel.set("#v-collie .viewer.chatbg", viewerEl);
  const superThreadEl = makeEl("super-thread", "DIV", ["thread"]);
  superThreadEl.parentElement = viewerEl;
  const superWorkingEl = makeEl("super-working", "DIV", ["working-row"]);
  const superCompEl = makeEl("super-composer", "DIV", ["composer"]);
  const notesPane = makeEl("notes-pane", "ASIDE", ["notepane", "is-hidden"]);
  notesPane.inert = true;
  notesPane.setAttribute("aria-hidden", "true");
  const notesScrim = makeEl("notes-scrim", "DIV", ["notes-scrim"]);
  const openNotesBtn = makeEl("open-notes-btn", "BUTTON", ["head-text-btn", "notes-head-btn"]);
  const npCloseBtn = makeEl("np-close", "BUTTON", ["icon-btn", "np-act-btn"]);
  const npExpBtn = makeEl("np-exp-btn", "BUTTON", ["icon-btn", "np-act-btn"]);
  const npHeadEl = makeEl("np-head", "HEADER", ["np-head"]);
  const npBodyEl = makeEl("np-body", "DIV", ["np-body"]);
  const npRefEl = makeEl("np-ref", "DIV", ["np-ref"]);
  const npTabsEl = makeEl("np-tabs", "DIV", ["np-slash-tabs"]);
  const npTabThreads = makeEl("np-tab-threads", "BUTTON", ["np-slash-tab", "on"]);
  const npTabPins = makeEl("np-tab-pins", "BUTTON", ["np-slash-tab"]);
  const npSecTasks = makeEl("np-sec-tasks", "SECTION", ["np-sec"]);
  const npPanelThreads = makeEl("np-panel-threads", "DIV", ["np-sec-panel"]);
  const npPanelPins = makeEl("np-panel-pins", "DIV", ["np-sec-panel"]);
  const npPinsList = makeEl("np-pins-list", "DIV", ["np-pins-list"]);
  const thPopList = makeEl("collie-threads-list", "DIV", ["np-th-list"]);
  const filePane = makeEl("file-view", "ASIDE", ["filepane", "side-drawer"]);
  filePane.hidden = true;
  const fileScrim = makeEl("file-scrim", "DIV", ["file-scrim"]);
  fileScrim.hidden = true;
  const wdDrawer = makeEl("worker-drawer", "ASIDE", ["workerpane", "side-drawer"]);
  wdDrawer.hidden = true;
  const wdScrim = makeEl("worker-scrim", "DIV", ["worker-scrim"]);
  wdScrim.hidden = true;
  for (const id of [
    "side-toggle-btn", "side-collapse-btn", "side-expand-btn",
    "np-handle", "np-date", "np-threads-more", "np-pins-more",
    "np-sec-todos", "np-todos-list", "np-todos-more",
    "np-sec-plans", "np-plans-count", "np-plans-more", "np-plans-list", "np-plans-tree", "np-plans-groups", "np-plans-foot",
    "np-wb-files", "np-wb-files-list", "np-wb-files-count", "np-wb-files-more",
    "np-wb-timers", "np-wb-timers-list", "np-wb-timers-count", "np-wb-timers-more",
    "np-sec-files", "np-sec-timers", "np-files-list", "np-timers-list", "np-files-more", "np-timers-more",
    "today-pane", "toasts", "login", "super-input",
  ]) {
    makeEl(id);
  }

  function matchQuery(q) {
    const s = String(q || "");
    if (s === "(min-width: 1px)") return true;
    if (s === "(max-width: 760px)") return vpW <= 760;
    if (s === "(max-width: 1000px)") return vpW <= 1000;
    if (s === "(max-width: 1279px)") return vpW <= 1279;
    if (s === "(hover: none)") return coarse;
    if (s === "(pointer: coarse)") return coarse;
    if (s === "(any-pointer: coarse)") return coarse;
    if (s === "(prefers-reduced-motion: reduce)") return false;
    if (s.includes("min-width: 1280px")) return vpW >= 1280 && !coarse;
    if (s.includes("min-width: 1281px")) return vpW >= 1281 && !coarse;
    return false;
  }

  const body = {
    classList: makeClassList(),
    dataset: {},
    style: { setProperty() {}, removeProperty() {} },
    append() {},
    appendChild() {},
    removeChild() {},
    contains: () => false,
  };
  const doc = {
    hidden: false,
    activeElement: null,
    body,
    documentElement: {
      dataset: { lang: "zh" },
      lang: "zh-CN",
      classList: makeClassList(),
      style: { setProperty() {}, removeProperty() {} },
    },
    hasFocus: () => true,
    querySelector(sel) {
      if (sel === "dialog[open]") return null;
      if (!bySel.has(sel)) {
        const el = makeEl(sel.startsWith("#") ? sel.slice(1) : "", "DIV");
        bySel.set(sel, el);
      }
      return bySel.get(sel);
    },
    querySelectorAll() { return []; },
    getElementById(id) { return doc.querySelector("#" + id); },
    createElement(tag) { return makeEl("", tag.toUpperCase()); },
    createDocumentFragment() { return makeEl("", "#fragment"); },
    createTextNode(t) { return { textContent: String(t ?? "") }; },
    addEventListener(type, fn) { if (!docListeners.has(type)) docListeners.set(type, []); docListeners.get(type).push(fn); },
    removeEventListener(type, fn) { const a = docListeners.get(type); if (a) { const i = a.indexOf(fn); if (i >= 0) a.splice(i, 1); } },
  };

  const sandbox = {
    console, Math, Date, JSON, Set, Map, WeakMap, WeakSet, Array, Object, Number, String, Boolean, RegExp, Error, Promise, Symbol, URL, URLSearchParams,
    parseInt, parseFloat, isNaN, isFinite, encodeURIComponent, decodeURIComponent,
    performance: { now: () => 1000 },
    setTimeout: (fn) => 1,
    clearTimeout() {},
    setInterval: () => 1,
    clearInterval() {},
    requestAnimationFrame: (fn) => { fn(1016); return 1; },
    cancelAnimationFrame() {},
    navigator: { language: "zh-CN", languages: ["zh-CN"], userAgent: "Mozilla/5.0", maxTouchPoints: 0 },
    location: { hash: "#/collie", pathname: "/", search: "", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/collie" },
    history: { state: null, pushState() {}, replaceState() {}, back() {} },
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: (k) => storage.delete(k),
    },
    sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    document: doc,
    get innerWidth() { return vpW; },
    get innerHeight() { return vpH; },
    matchMedia(q) {
      const mql = {
        media: q,
        get matches() { return matchQuery(q); },
        addEventListener(type, fn) { if (type === "change") mqlListeners.push(fn); },
        removeEventListener() {},
      };
      return mql;
    },
    addEventListener(type, fn) { if (!winListeners.has(type)) winListeners.set(type, []); winListeners.get(type).push(fn); },
    removeEventListener() {},
    dispatchEvent() { return true; },
    getComputedStyle: () => ({ getPropertyValue: () => "" }),
    fetch: () => new Promise(() => {}),
    CSS: { escape: (s) => String(s), supports: () => false },
    MutationObserver: class { observe() {} disconnect() {} takeRecords() { return []; } },
    ResizeObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} disconnect() {} },
    EventSource: class { close() {} addEventListener() {} },
    AbortController: class { constructor() { this.signal = { aborted: false, addEventListener() {}, removeEventListener() {} }; } abort() { this.signal.aborted = true; } },
    Event: class { constructor(type) { this.type = type; } },
    CustomEvent: class { constructor(type, init) { this.type = type; this.detail = init?.detail; } },
    HTMLElement: class {},
    Node: { ELEMENT_NODE: 1, TEXT_NODE: 3 },
    getSelection: () => ({ isCollapsed: true }),
    __collieDemo: true,
  };
  sandbox.window = sandbox;
  sandbox.self = sandbox;
  sandbox.globalThis = sandbox;

  const hook =
    "  globalThis.__MID_DOCK_TEST = {\n" +
    "    refreshViewportSnap, isWideNotesViewport, isMidDockNotesViewport, isDockedNotesViewport,\n" +
    "    syncNotebookVisibility, syncSideOverlayMode, setSideOverlayOpen, DrawerShell,\n" +
    "    setView: (v) => { view = v; },\n" +
    "    getState: () => ({ notesOpen, sideOverlayOpen, sidePaneOverlay, sideCollapsed }),\n" +
    "  };\n";
  const idx = src.lastIndexOf("})();");
  assert.ok(idx > 0, label + ": expected IIFE footer");
  const patched = src.slice(0, idx) + "\n" + hook + src.slice(idx);

  vm.createContext(sandbox);
  vm.runInContext(i18nSrc, sandbox);
  vm.runInContext(patched, sandbox);

  const T = sandbox.__MID_DOCK_TEST;
  assert.ok(T, label + ": test hook missing");
  T.setView("collie");

  function setViewport(w, h, isCoarse) {
    vpW = w; vpH = h; coarse = isCoarse;
    T.refreshViewportSnap();
    T.syncSideOverlayMode();
    for (const fn of winListeners.get("resize") || []) fn();
  }

  // Case A: Mid-width 820px (desktop half-screen & iPad) defaults to closed
  for (const [w, isCoarse, desc] of [[820, false, "820px desktop half-screen"], [820, true, "820px iPad coarse"], [960, false, "960px desktop half-screen"]]) {
    setViewport(w, 1080, isCoarse);
    T.syncNotebookVisibility({ immediate: true });
    assert.equal(T.isWideNotesViewport(), false, label + " " + desc + ": wideNotes=false");
    assert.equal(T.isMidDockNotesViewport(), true, label + " " + desc + ": midDockNotes=true");
    assert.equal(T.isDockedNotesViewport(), true, label + " " + desc + ": dockedNotes=true");
    assert.equal(T.getState().notesOpen, false, label + " " + desc + ": notebook stays collapsed by default");
    assert.equal(notesPane.classList.contains("is-hidden"), true, label + " " + desc + ": #notes-pane starts .is-hidden");
    assert.equal(colEl.classList.contains("has-notes"), false, label + " " + desc + ": #v-collie starts without .has-notes");

    // Expand via topbar button -> unmasked right-docked rail, non-modal, main chat stays unblocked
    openNotesBtn.dispatch("click");
    assert.equal(T.getState().notesOpen, true, label + " " + desc + ": click opens notebook");
    assert.equal(notesPane.classList.contains("is-hidden"), false, label + " " + desc + ": #notes-pane visible");
    assert.equal(colEl.classList.contains("has-notes"), true, label + " " + desc + ": #v-collie gets .has-notes for grid push");
    assert.equal(notesPane.getAttribute("role"), null, label + " " + desc + ": docked rail has no modal dialog role");
    assert.equal(notesPane.getAttribute("aria-modal"), null, label + " " + desc + ": docked rail has no aria-modal");
    assert.equal(T.DrawerShell.isMainOverlayBlocked(), false, label + " " + desc + ": main conversation is not overlay-blocked");

    // Left sidebar coordination (Direction 2): opening left sidebar while notebook is docked closes notebook smoothly
    T.DrawerShell.toggleSidebar();
    assert.equal(T.getState().sideOverlayOpen, true, label + " " + desc + ": manual sidebar expand opens overlay");
    assert.equal(appEl.classList.contains("side-overlay-open"), true, label + " " + desc + ": #app has .side-overlay-open");
    assert.equal(T.getState().notesOpen, false, label + " " + desc + ": expanding left sidebar closes docked notebook to prevent squish");
    assert.equal(colEl.classList.contains("has-notes"), false, label + " " + desc + ": #v-collie drops .has-notes");

    // Left sidebar coordination (Direction 1): opening notebook while left sidebar is expanded auto-collapses left sidebar back to icon rail
    openNotesBtn.dispatch("click");
    assert.equal(T.getState().notesOpen, true, label + " " + desc + ": notebook reopens docked");
    assert.equal(colEl.classList.contains("has-notes"), true, label + " " + desc + ": #v-collie regains .has-notes");
    assert.equal(T.getState().sideOverlayOpen, false, label + " " + desc + ": opening notebook auto-collapses left sidebar to icon rail");
    assert.equal(appEl.classList.contains("side-overlay-open"), false, label + " " + desc + ": #app drops .side-overlay-open");

    // Close via #np-close
    npCloseBtn.dispatch("click");
    assert.equal(T.getState().notesOpen, false, label + " " + desc + ": close button collapses notebook");
    assert.equal(colEl.classList.contains("has-notes"), false, label + " " + desc + ": close removes .has-notes");
  }

  // Case B: Mobile 390px keeps modal bottom sheet semantics
  setViewport(390, 844, true);
  T.syncNotebookVisibility({ immediate: true });
  assert.equal(T.isMidDockNotesViewport(), false, label + " 390px: midDockNotes=false");
  assert.equal(T.isDockedNotesViewport(), false, label + " 390px: dockedNotes=false");
  openNotesBtn.dispatch("click");
  assert.equal(T.getState().notesOpen, true, label + " 390px: opens bottom sheet");
  assert.equal(notesPane.getAttribute("role"), "dialog", label + " 390px: mobile sheet keeps role=dialog");
  assert.equal(notesPane.getAttribute("aria-modal"), "true", label + " 390px: mobile sheet keeps aria-modal=true");
  assert.equal(T.DrawerShell.isMainOverlayBlocked(), true, label + " 390px: mobile sheet blocks underlying main");

  // Crossing 390px -> 820px switches seamlessly from modal sheet to unmasked mid-dock
  setViewport(820, 1080, false);
  assert.equal(T.getState().notesOpen, true, label + " 390->820: open notebook survives crossing");
  assert.equal(notesPane.getAttribute("role"), null, label + " 390->820: drops dialog role on dock");
  assert.equal(notesPane.getAttribute("aria-modal"), null, label + " 390->820: drops aria-modal on dock");
  assert.equal(T.DrawerShell.isMainOverlayBlocked(), false, label + " 390->820: unblocks main conversation");

  // Case C: Wide desktop 1440px keeps wide floating card behavior
  setViewport(1440, 900, false);
  assert.equal(T.isWideNotesViewport(), true, label + " 1440px: wideNotes=true");
  assert.equal(T.isMidDockNotesViewport(), false, label + " 1440px: midDockNotes=false");
  assert.equal(T.getState().notesOpen, true, label + " 1440px: wide desktop opens notebook per pref");
  assert.equal(colEl.classList.contains("has-notes"), true, label + " 1440px: #v-collie has .has-notes");
}

runRuntimeSuite("web/app.js", webJS);
runRuntimeSuite("docs/demo/app.js", demoJS);
console.log("ALL_MID_WIDTH_NOTEBOOK_DOCK_OK");
`

	out, err := runNodeScript(t, ".", script, appJSPath, appCSSPath)
	if err != nil {
		t.Fatalf("mid-width notebook dock test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "ALL_MID_WIDTH_NOTEBOOK_DOCK_OK") {
		t.Fatalf("unexpected output:\n%s", string(out))
	}
}
