package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNarrowDropdownNotebookAndTopbarSymmetry(t *testing.T) {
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
const webHTML = fs.readFileSync(path.join(process.cwd(), "index.html"), "utf8");
const demoJS = fs.readFileSync(path.join(process.cwd(), "..", "docs", "demo", "app.js"), "utf8");
const demoCSS = fs.readFileSync(path.join(process.cwd(), "..", "docs", "demo", "app.css"), "utf8");
const demoHTML = fs.readFileSync(path.join(process.cwd(), "..", "docs", "demo", "index.html"), "utf8");
const i18nSrc = fs.readFileSync(path.join(process.cwd(), "i18n.js"), "utf8");

// 1. HTML contracts: zero chevron on #collie-head-btn and untouched #open-notes-btn across web/ and docs/demo/
for (const [label, html] of [["web/index.html", webHTML], ["docs/demo/index.html", demoHTML]]) {
  assert.equal(html.includes('class="hdr-chev"'), false, label + ": #collie-head-btn must not render a dropdown chevron");
  const nbBtnStart = html.indexOf('id="open-notes-btn"');
  assert.ok(nbBtnStart >= 0, label + ": missing #open-notes-btn");
  const nbBtnEnd = html.indexOf("</button>", nbBtnStart);
  const nbBtnHTML = html.slice(nbBtnStart, nbBtnEnd);
  assert.equal(nbBtnHTML.includes("<svg"), false, label + ": #open-notes-btn must not add a caret/arrow SVG");
  assert.ok(nbBtnHTML.includes("<span>小本本</span>"), label + ": #open-notes-btn keeps original copy");
}

// 2. CSS contracts across both web/app.css and docs/demo/app.css
for (const [label, css] of [["web/app.css", webCSS], ["docs/demo/app.css", demoCSS]]) {
  const dropComment = "/* Non-wide desktop & touch (< 1280px, hover: none, pointer: coarse): unified top-right dropdown floating card anchored below #open-notes-btn */";
  const dropIdx = css.indexOf(dropComment);
  assert.ok(dropIdx >= 0, label + ": missing unified non-wide dropdown notebook CSS block");
  const dropEnd = css.indexOf("@media (prefers-reduced-motion: reduce)", dropIdx);
  assert.ok(dropEnd > dropIdx, label + ": dropdown notebook CSS block must precede reduced-motion override");
  const dropBlock = css.slice(dropIdx, dropEnd);

  for (const needle of [
    "@media (max-width: 1279px), (hover: none), (pointer: coarse)",
    ".notes-scrim {",
    "display: none !important;",
    "position: fixed;",
    "top: var(--np-drop-top,",
    "right: var(--np-drop-right,",
    "width: min(380px, calc(100vw - 24px));",
    "72dvh,",
    "560px,",
    "var(--kb-inset, 0px)",
    "border-radius: 16px;",
    "border: 1px solid var(--pin-list-line);",
    "background: var(--pin-list-bg);",
    "box-shadow: var(--pin-list-shadow);",
    "transform-origin: top right;",
    "@media (max-width: 760px)",
    "left: max(12px, env(safe-area-inset-left, 0px));",
    "right: max(12px, env(safe-area-inset-right, 0px));",
  ]) {
    assert.ok(dropBlock.includes(needle), label + ": dropdown block missing " + needle);
  }
  const pureDropOnly = dropBlock.slice(0, dropBlock.indexOf("@media (max-width: 760px) and (prefers-color-scheme: dark)"));
  assert.equal(/#[0-9a-f]{3,8}\b|rgba?\(/i.test(pureDropOnly), false, label + ": dropdown block must use theme tokens only (no hardcoded colors)");

  // Old 761-1000px push-rail dock, mobile bottom sheet & >1000px right-sliding drawer must be completely removed
  assert.equal(css.includes("--notes-mid-w:"), false, label + ": obsolete mid-width push-rail variable must be removed");
  assert.equal(css.includes("/* Mobile (<= 760px): unified rounded bottom sheet aligned with .filepane / .workerpane */"), false, label + ": obsolete mobile bottom sheet block must be removed");
  assert.equal(css.includes(".hdr-chev"), false, label + ": obsolete #collie-head-btn .hdr-chev CSS must be removed");
  assert.equal(css.includes("@media (min-width: 1001px) and (max-width: 1279px), (min-width: 1001px) and (hover: none), (min-width: 1001px) and (pointer: coarse)"), false, label + ": obsolete >1000px right-sliding drawer glass/kb block must be removed");

  // Top-left Collie capsule symmetric padding & hidden .chp-sub on >=761px
  assert.ok(css.includes("padding: 0 13px;"), label + ": desktop #collie-head-btn uses symmetric 13px horizontal padding");

  // Thick frosted glass aligned with .chp-pop on all non-wide viewports, and wide desktop rule preserved
  assert.ok(css.includes("/* Non-wide desktop & touch (< 1280px, hover: none, pointer: coarse): top-right dropdown floating card aligned with .chp-pop thick frosted glass */"), label + ": liquid-glass non-wide frosted dropdown block present");
  assert.ok(css.includes("@media (min-width: 1280px) and (hover: hover) and (pointer: fine)"), label + ": wide desktop notes media block preserved");
}

// 3. Runtime VM tests across both web/app.js and docs/demo/app.js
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
      title: "", tabIndex: 0, parentElement: null, parentNode: null,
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
        const e = { type, target: el, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, stopImmediatePropagation() {}, ...ev };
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
      closest(sel) {
        const parts = String(sel || "").split(",").map((s) => s.trim());
        let cur = el;
        while (cur) {
          for (const p of parts) {
            if (p.startsWith("#") && cur.id === p.slice(1)) return cur;
            if (p.startsWith(".") && cur.classList?.contains(p.slice(1))) return cur;
          }
          cur = cur.parentElement || cur.parentNode;
        }
        return null;
      },
      contains(node) {
        let cur = node;
        while (cur) {
          if (cur === el) return true;
          cur = cur.parentElement || cur.parentNode;
        }
        return false;
      },
      append(...nodes) { for (const n of nodes) if (n) { n.parentElement = n.parentNode = el; el.children.push(n); } },
      appendChild(n) { if (n) { n.parentElement = n.parentNode = el; el.children.push(n); } return n; },
      removeChild(n) { const i = el.children.indexOf(n); if (i >= 0) el.children.splice(i, 1); return n; },
      insertBefore(n) { if (n) { n.parentElement = n.parentNode = el; el.children.push(n); } return n; },
      after() {},
      click() { el.dispatch("click"); },
      scrollIntoView() {},
      matches() { return false; },
      remove() {},
      focus() { doc.activeElement = el; },
      blur() { if (doc.activeElement === el) doc.activeElement = null; },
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
  makeEl("side-scrim", "DIV", ["side-scrim"]);
  const colEl = makeEl("v-collie", "SECTION", ["view"]);
  const collieTopEl = makeEl("collie-top", "DIV", ["collie-top"]);
  bySel.set("#v-collie .collie-top", collieTopEl);
  const viewerEl = makeEl("collie-viewer", "DIV", ["viewer", "chatbg"]);
  bySel.set("#v-collie .viewer.chatbg", viewerEl);
  const superThreadEl = makeEl("super-thread", "DIV", ["thread"]);
  superThreadEl.parentElement = viewerEl;
  makeEl("super-working", "DIV", ["working-row"]);
  makeEl("super-composer", "DIV", ["composer"]);
  const notesPane = makeEl("notes-pane", "ASIDE", ["notepane", "is-hidden"]);
  notesPane.inert = true;
  notesPane.setAttribute("aria-hidden", "true");
  makeEl("notes-scrim", "DIV", ["notes-scrim"]);
  const headActsEl = makeEl("d-head-acts", "DIV", ["d-head-acts"]);
  headActsEl.getBoundingClientRect = () => ({ left: vpW - 104, top: 10, right: vpW - 14, bottom: 48, width: 90, height: 38 });
  const openNotesBtn = makeEl("open-notes-btn", "BUTTON", ["head-text-btn", "notes-head-btn"]);
  openNotesBtn.parentElement = headActsEl;
  openNotesBtn.getBoundingClientRect = () => ({ left: vpW - 86, top: 12, right: vpW - 16, bottom: 48, width: 70, height: 36 });
  const chpBtn = makeEl("collie-head-btn", "BUTTON", ["hdr-btn"]);
  const chpPop = makeEl("collie-head-pop", "DIV", ["chp-pop"]);
  let chpNativeOpen = false;
  chpPop.matches = (sel) => sel === ":popover-open" && chpNativeOpen;
  chpPop.showPopover = () => {
    chpNativeOpen = true;
    chpPop.dispatch("beforetoggle", { newState: "open" });
    chpPop.dispatch("toggle", { newState: "open" });
  };
  chpPop.hidePopover = () => {
    chpNativeOpen = false;
    chpPop.dispatch("beforetoggle", { newState: "closed" });
    chpPop.dispatch("toggle", { newState: "closed" });
  };
  const npCloseBtn = makeEl("np-close", "BUTTON", ["icon-btn", "np-act-btn"]);
  makeEl("np-exp-btn", "BUTTON", ["icon-btn", "np-act-btn"]);
  makeEl("np-head", "HEADER", ["np-head"]);
  makeEl("np-body", "DIV", ["np-body"]);
  makeEl("np-ref", "DIV", ["np-ref"]);
  makeEl("np-tabs", "DIV", ["np-slash-tabs"]);
  makeEl("np-tab-threads", "BUTTON", ["np-slash-tab", "on"]);
  makeEl("np-tab-pins", "BUTTON", ["np-slash-tab"]);
  makeEl("np-sec-tasks", "SECTION", ["np-sec"]);
  makeEl("np-panel-threads", "DIV", ["np-sec-panel"]);
  makeEl("np-panel-pins", "DIV", ["np-sec-panel"]);
  makeEl("np-pins-list", "DIV", ["np-pins-list"]);
  makeEl("collie-threads-list", "DIV", ["np-th-list"]);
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
    dispatch(type, ev = {}) {
      const e = { type, target: body, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, stopImmediatePropagation() {}, ...ev };
      for (const fn of [...(docListeners.get(type) || [])]) fn(e);
      return e;
    },
  };

  const sandbox = {
    console, Math, Date, JSON, Set, Map, WeakMap, WeakSet, Array, Object, Number, String, Boolean, RegExp, Error, Promise, Symbol, URL, URLSearchParams,
    parseInt, parseFloat, isNaN, isFinite, encodeURIComponent, decodeURIComponent,
    performance: { now: () => 1000 },
    setTimeout: () => 1,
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
    HTMLElement: class { showPopover() {} hidePopover() {} },
    Node: { ELEMENT_NODE: 1, TEXT_NODE: 3 },
    getSelection: () => ({ isCollapsed: true }),
    __collieDemo: true,
  };
  sandbox.window = sandbox;
  sandbox.self = sandbox;
  sandbox.globalThis = sandbox;

  const hook =
    "  globalThis.__DROPDOWN_NB_TEST = {\n" +
    "    refreshViewportSnap, isWideNotesViewport, isDropdownNotesViewport, currentNotesLayoutMode, closeNotesDropdownIfOpen,\n" +
    "    syncNotebookVisibility, syncSideOverlayMode, setSideOverlayOpen, DrawerShell,\n" +
    "    initCollieHeadPop, isCollieHeadPopOpen, closeCollieHeadPop,\n" +
    "    setView: (v) => { view = v; },\n" +
    "    getState: () => ({ notesOpen, sideOverlayOpen, sidePaneOverlay, sideCollapsed, chpOpen: isCollieHeadPopOpen() }),\n" +
    "  };\n";
  const idx = src.lastIndexOf("})();");
  assert.ok(idx > 0, label + ": expected IIFE footer");
  const patched = src.slice(0, idx) + "\n" + hook + src.slice(idx);

  vm.createContext(sandbox);
  vm.runInContext(i18nSrc, sandbox);
  vm.runInContext(patched, sandbox);

  const T = sandbox.__DROPDOWN_NB_TEST;
  assert.ok(T, label + ": test hook missing");
  T.setView("collie");
  T.initCollieHeadPop();

  function setViewport(w, h, isCoarse) {
    vpW = w; vpH = h; coarse = isCoarse;
    T.refreshViewportSnap();
    T.syncSideOverlayMode();
    for (const fn of winListeners.get("resize") || []) fn();
  }

  // Case A: Unified non-wide viewports (1366px coarse iPad, 1150px narrow desktop, 960px, 820px, 390px mobile)
  for (const [w, h, isCoarse, desc] of [
    [1366, 1024, true, "1366px iPad Pro coarse"],
    [1150, 800, false, "1150px narrow desktop"],
    [820, 1080, false, "820px desktop half-screen"],
    [820, 1080, true, "820px iPad coarse"],
    [960, 1080, false, "960px desktop half-screen"],
    [390, 844, true, "390px mobile"],
  ]) {
    setViewport(w, h, isCoarse);
    T.syncNotebookVisibility({ immediate: true });
    assert.equal(T.isWideNotesViewport(), false, label + " " + desc + ": wideNotes=false");
    assert.equal(T.isDropdownNotesViewport(), true, label + " " + desc + ": dropdownNotes=true");
    assert.equal(T.currentNotesLayoutMode(), "dropdown", label + " " + desc + ": layoutMode=dropdown (never drawer)");
    assert.equal(T.getState().notesOpen, false, label + " " + desc + ": collapsed by default");
    assert.equal(notesPane.classList.contains("is-hidden"), true, label + " " + desc + ": starts hidden");

    // Open via #open-notes-btn -> anchored below button, button stays visible (.on, not .is-card-open), non-modal
    openNotesBtn.dispatch("click");
    assert.equal(T.getState().notesOpen, true, label + " " + desc + ": click opens dropdown");
    assert.equal(notesPane.classList.contains("is-hidden"), false, label + " " + desc + ": visible");
    assert.equal(notesPane.getAttribute("role"), null, label + " " + desc + ": non-modal dropdown has no dialog role");
    assert.equal(notesPane.getAttribute("aria-modal"), null, label + " " + desc + ": non-modal dropdown has no aria-modal");
    assert.equal(openNotesBtn.classList.contains("on"), true, label + " " + desc + ": trigger gets .on");
    assert.equal(openNotesBtn.classList.contains("is-card-open"), false, label + " " + desc + ": trigger stays visible (no .is-card-open)");
    assert.equal(openNotesBtn.getAttribute("aria-expanded"), "true", label + " " + desc + ": aria-expanded=true");
    assert.equal(notesPane.style.getPropertyValue("--np-drop-top"), "56px", label + " " + desc + ": anchored 8px below trigger");
    if (w > 760) {
      assert.equal(notesPane.style.getPropertyValue("--np-drop-right"), "16px", label + " " + desc + ": mid-width right-aligned to trigger");
    } else {
      assert.equal(notesPane.style.getPropertyValue("--np-drop-right"), "", label + " " + desc + ": mobile defers to symmetric 12px CSS insets");
    }

    // Re-clicking #open-notes-btn toggles closed
    openNotesBtn.dispatch("click");
    assert.equal(T.getState().notesOpen, false, label + " " + desc + ": second click closes dropdown");
    assert.equal(openNotesBtn.getAttribute("aria-expanded"), "false", label + " " + desc + ": aria-expanded=false");

    // Re-open -> topbar mutual exclusion with #collie-head-pop (both directions)
    openNotesBtn.dispatch("click");
    assert.equal(T.getState().notesOpen, true, label + " " + desc + ": reopened");
    chpPop.showPopover();
    assert.equal(T.getState().chpOpen, true, label + " " + desc + ": top-left Collie dropdown opened");
    assert.equal(T.getState().notesOpen, false, label + " " + desc + ": opening Collie dropdown auto-closes notebook dropdown");

    openNotesBtn.dispatch("click");
    assert.equal(T.getState().notesOpen, true, label + " " + desc + ": opening notebook dropdown succeeds");
    assert.equal(T.getState().chpOpen, false, label + " " + desc + ": opening notebook dropdown auto-closes Collie dropdown");

    // Mid-width left sidebar is NOT forcibly collapsed when notebook opens
    if (w > 760 && w <= 1000) {
      T.setSideOverlayOpen(true, { immediate: true });
      assert.equal(T.getState().sideOverlayOpen, true, label + " " + desc + ": left sidebar expanded");
      assert.equal(T.getState().notesOpen, true, label + " " + desc + ": expanding sidebar does not forcibly close dropdown");
      openNotesBtn.dispatch("click"); // close
      openNotesBtn.dispatch("click"); // reopen while sidebar is open
      assert.equal(T.getState().sideOverlayOpen, true, label + " " + desc + ": opening notebook does not forcibly collapse sidebar");
      T.setSideOverlayOpen(false, { immediate: true });
    }

    // Outside click dismisses dropdown (without losing custom input draft mounted inside #notes-pane)
    const draftInput = makeEl("", "INPUT");
    draftInput.value = "my unsaved draft";
    notesPane.appendChild(draftInput);
    doc.dispatch("pointerdown", { target: superThreadEl });
    doc.dispatch("click", { target: superThreadEl });
    assert.equal(T.getState().notesOpen, false, label + " " + desc + ": clicking outside closes dropdown");
    openNotesBtn.dispatch("click");
    assert.equal(draftInput.value, "my unsaved draft", label + " " + desc + ": draft survives collapse and reopen");

    // Escape closes dropdown and restores focus to #open-notes-btn
    doc.dispatch("keydown", { key: "Escape" });
    assert.equal(T.getState().notesOpen, false, label + " " + desc + ": Escape closes dropdown");
    assert.equal(doc.activeElement, openNotesBtn, label + " " + desc + ": Escape restores focus to trigger");
  }

  // Case B: Wide desktop 1440px preserves persistent floating glass notebook and clears dropdown pos vars
  setViewport(1440, 900, false);
  assert.equal(T.isWideNotesViewport(), true, label + " 1440px: wideNotes=true");
  assert.equal(T.isDropdownNotesViewport(), false, label + " 1440px: dropdownNotes=false");
  assert.equal(T.currentNotesLayoutMode(), "wide", label + " 1440px: layoutMode=wide");
  assert.equal(T.getState().notesOpen, true, label + " 1440px: wide desktop opens notebook per pref");
  assert.equal(openNotesBtn.classList.contains("is-card-open"), true, label + " 1440px: wide desktop still hides trigger with .is-card-open");
  assert.equal(notesPane.style.getPropertyValue("--np-drop-top"), "", label + " 1440px: clears --np-drop-top");
  assert.equal(notesPane.style.getPropertyValue("--np-drop-right"), "", label + " 1440px: clears --np-drop-right");
}

runRuntimeSuite("web/app.js", webJS);
runRuntimeSuite("docs/demo/app.js", demoJS);
console.log("ALL_NARROW_DROPDOWN_NOTEBOOK_OK");
`

	out, err := runNodeScript(t, ".", script, appJSPath, appCSSPath)
	if err != nil {
		t.Fatalf("narrow dropdown notebook test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "ALL_NARROW_DROPDOWN_NOTEBOOK_OK") {
		t.Fatalf("unexpected output:\n%s", string(out))
	}
}
