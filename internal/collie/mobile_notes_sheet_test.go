package collie

import (
	"path/filepath"
	"testing"
)

func TestWebMobileNotesBottomSheetAlignment(t *testing.T) {
	t.Parallel()
	requireNode(t)
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("assert");

const htmlSrc = fs.readFileSync("web/index.html", "utf8");
const cssSrc = require("./scripts/web-bundle.cjs").readWebAppCSS();
const appSrc = require("./scripts/web-bundle.cjs").readWebAppJS();
const demoHtmlSrc = fs.readFileSync("docs/demo/index.html", "utf8");
const demoCssSrc = fs.readFileSync("docs/demo/app.css", "utf8");
const demoAppSrc = fs.readFileSync("docs/demo/app.js", "utf8");

// ─── 1. Static HTML / CSS / JS Contracts ───
// 1a) Redundant mobile left "<" back arrow (.np-back / #np-back) is completely removed
for (const [name, src] of [
  ["web/index.html", htmlSrc],
  ["web/app.css", cssSrc],
  ["web/app.js", appSrc],
  ["docs/demo/index.html", demoHtmlSrc],
  ["docs/demo/app.css", demoCssSrc],
  ["docs/demo/app.js", demoAppSrc],
]) {
  assert.ok(!src.includes("np-back"), name + " must not contain redundant np-back arrow");
}

// 1b) Non-wide & mobile (<= 760px) notebook uses unified top-right dropdown card (no bottom sheet / handle / scrim)
const dropNotesIdx = cssSrc.indexOf("/* Non-wide desktop & touch (< 1280px, hover: none, pointer: coarse): unified top-right dropdown");
assert.ok(dropNotesIdx > 0, "unified top-right dropdown section for .notepane must exist");
const dropNotesCss = cssSrc.slice(dropNotesIdx, cssSrc.indexOf("@media (prefers-reduced-motion: reduce)", dropNotesIdx));

assert.ok(
  dropNotesCss.includes("width: min(380px, calc(100vw - 24px));") &&
    dropNotesCss.includes("border-radius: 16px;") &&
    dropNotesCss.includes("transform-origin: top right;"),
  "non-wide #notes-pane.notepane must render as unified top-right dropdown card"
);
assert.ok(!dropNotesCss.includes("var(--vh) * 0.80"), "legacy 0.80vh cap must be removed");
assert.ok(
  dropNotesCss.includes(".notes-scrim {\n    display: none !important;") &&
    dropNotesCss.includes("#notes-pane.notepane .np-handle { display: none; }"),
  "unified dropdown hides legacy .notes-scrim and mobile bottom-sheet .np-handle"
);
assert.ok(
  dropNotesCss.includes("/* Mobile (<= 760px): symmetric 12px horizontal margins matching top-left Collie dropdown */") &&
    dropNotesCss.includes("left: max(12px, env(safe-area-inset-left, 0px));") &&
    dropNotesCss.includes("right: max(12px, env(safe-area-inset-right, 0px));"),
  "mobile <=760px dropdown keeps symmetric 12px horizontal margins"
);
assert.ok(dropNotesCss.includes(".notepane .np-title { font-size: 14.5px; }"), "mobile .np-title must match .sd-title 14.5px");
assert.ok(
  dropNotesCss.includes(".notepane .np-act-btn { min-inline-size: 30px; min-block-size: 30px; width: 30px; height: 30px;") &&
    dropNotesCss.includes(".notepane .np-act-btn svg { width: 16px; height: 16px; stroke-width: 1.7; }"),
  "mobile .np-act-btn close button must match .sd-act-btn dimensions and icon stroke"
);

// Scroll containment on scrim, card, and body (zero background scroll bleed-through)
assert.ok(
  /\.notes-scrim\s*\{[\s\S]*?overflow:\s*hidden;\s*overscroll-behavior:\s*contain;\s*touch-action:\s*none;/.test(cssSrc),
  ".notes-scrim must trap background scroll chaining"
);
assert.ok(
  /\.notepane\s*\{[\s\S]*?overflow:\s*hidden;\s*overscroll-behavior:\s*contain;/.test(cssSrc) &&
    dropNotesCss.includes("overscroll-behavior: contain;"),
  ".notepane must set overscroll-behavior: contain"
);
assert.ok(/\.np-body\s*\{[\s\S]*?overscroll-behavior:\s*contain;/.test(cssSrc), ".np-body must contain scroll chaining");

// Desktop floating card rules remain intact (zero regression)
assert.ok(
  /\.notepane\s*\{[\s\S]*?border-radius:\s*14px;/.test(cssSrc) &&
    /\.np-head\s*\{[\s\S]*?height:\s*38px;[\s\S]*?padding:\s*5px 8px 1px 14px;/.test(cssSrc),
  "desktop floating card header rules must remain intact"
);

// Shared mobile drag helper remains clean without binding legacy bottom-sheet drag to #notes-pane
assert.ok(
  appSrc.includes('button:not(.sd-handle):not(.np-handle):not(.mob-sheet-handle), a') &&
    !appSrc.includes('bindDrawerSheetDrag(\n    notesPane,'),
  "app.js must not bind bottom-sheet drag to unified dropdown #notes-pane"
);

// Demo synced
assert.ok(demoCssSrc.includes("width: min(380px, calc(100vw - 24px));"), "docs/demo/app.css must be synced");
assert.ok(!demoAppSrc.includes("bindDrawerSheetDrag(\n    notesPane,"), "docs/demo/app.js must be synced");

// ─── 2. Runtime VM Tests: Mobile Drag/Tap/Close + Tablet & Desktop Zero Regression ───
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
let nowMs = 1000;
function makeEl(id = "", tagName = "DIV") {
  const listeners = new Map(), attrs = new Map(), styles = new Map();
  const el = {
    id, tagName, value: "", textContent: "", innerHTML: "",
    hidden: false, disabled: false, checked: false, open: false, inert: false, tabIndex: 0,
    className: "", title: "", href: "",
    style: {
      transform: "", opacity: "", transition: "",
      setProperty(k, v) { styles.set(k, String(v)); },
      getPropertyValue(k) { return styles.get(k) || ""; },
      removeProperty(k) { styles.delete(k); },
    },
    dataset: {}, classList: makeClassList(), children: [], selectedOptions: [], options: [],
    scrollTop: 0, scrollHeight: 800, clientHeight: 600, scrollWidth: 390, clientWidth: 390,
    offsetWidth: 390, offsetHeight: 776, offsetLeft: 0, offsetParent: {}, isConnected: true,
    _qs: {}, _qsa: {}, _blurCount: 0, _focusCount: 0, _captured: [],
    addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
    removeEventListener(type, fn) { const l = listeners.get(type); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
    dispatch(type, ev = {}) {
      const e = {
        type, target: el, currentTarget: el, defaultPrevented: false,
        preventDefault() { this.defaultPrevented = true; },
        stopPropagation() {},
        composedPath: () => [el],
        ...ev,
      };
      for (const fn of [...(listeners.get(type) || [])]) fn(e);
      return e;
    },
    setPointerCapture(pid) { el._captured.push(pid); },
    querySelector(sel) { if (el._qs[sel]) return el._qs[sel]; const c = makeEl(id + ":" + sel); el._qs[sel] = c; return c; },
    querySelectorAll(sel) { return el._qsa[sel] || []; },
    setAttribute(k, v) { attrs.set(k, String(v)); if (k === "class") el.className = String(v); },
    getAttribute(k) { return attrs.get(k) ?? ""; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    closest() { return null; },
    contains(node) { return node === el || el.children.includes(node); },
    append() {}, appendChild(c) { c.parentNode = el; el.children.push(c); return c; },
    remove() {}, after() {},
    focus() { el._focusCount++; doc.activeElement = el; },
    blur() { el._blurCount++; if (doc.activeElement === el) doc.activeElement = doc.body; },
    click() {}, scrollIntoView() {},
    showModal() { el.open = true; }, close() { el.open = false; },
    getBoundingClientRect() { return { top: 0, bottom: 776, left: 0, right: 390, width: 390, height: 776 }; },
  };
  for (const _k of ["parentNode", "parentElement"]) Object.defineProperty(el, _k, Object.prototype.hasOwnProperty.call(el, _k) ? { enumerable: false } : { value: null, writable: true, enumerable: false, configurable: true });
  Object.defineProperty(el, Symbol.for("nodejs.util.inspect.custom"), { value: () => "<DomNode " + (el.tagName || "") + (el.id ? "#" + el.id : "") + ">", enumerable: false, configurable: true });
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
for (const [formSel, inputSel] of [
  ["#super-composer", "#super-input"],
  ["#composer", "#input"],
  ["#x-composer", "#x-input"],
  ["#td-composer", "#td-input"],
  ["#wd-composer", "#wd-input"],
]) {
  const f = getEl(formSel);
  f._qs["textarea"] = getEl(inputSel);
  f._qs[".send"] = makeEl(formSel + " .send");
  f._qs[".files"] = makeEl(formSel + " .files");
  f._qs[".attach"] = makeEl(formSel + " .attach");
  f._qs['input[type="file"]'] = makeEl(formSel + " input[type=file]");
}
getEl("#re-draft")._qs[".re-t"] = makeEl("#re-draft .re-t");
getEl("#re-draft")._qs["button"] = makeEl("#re-draft button");
getEl("#super-search").hidden = true;
getEl("#collie-menu").hidden = true;
getEl("#file-view").hidden = true;
getEl("#thread-drawer").hidden = true;
getEl("#worker-drawer").hidden = true;
getEl("#worker-scrim").hidden = true;

// Wire #notes-pane child relationships and closest() behavior
const notesPane = getEl("#notes-pane");
const notesScrim = getEl("#notes-scrim");
const npHandle = getEl("#np-handle");
const npHead = getEl("#np-head");
const npTitle = getEl("#np-title");
const npClose = getEl("#np-close");
notesPane.classList.add("is-hidden");
notesPane.contains = (n) => [notesPane, npHandle, npHead, npTitle, npClose].includes(n);
npHandle.closest = (sel) => (sel.includes("#np-handle") ? npHandle : null);
npTitle.closest = () => null;
npClose.closest = (sel) => (sel.includes("button:not(.sd-handle):not(.np-handle)") || sel.includes("#np-close") ? npClose : null);

const docListeners = new Map();
const storage = new Map();
const doc = {
  documentElement: makeEl("html"),
  body: makeEl("body"),
  activeElement: null,
  hidden: false,
  hasFocus: () => true,
  createElement: (tag) => makeEl(tag, tag.toUpperCase()),
  createDocumentFragment: () => makeEl("frag", "FRAGMENT"),
  getElementById: (id) => getEl("#" + id),
  querySelector: (sel) => (sel === "dialog[open]" ? null : getEl(sel)),
  querySelectorAll: () => [],
  addEventListener(type, fn) { if (!docListeners.has(type)) docListeners.set(type, []); docListeners.get(type).push(fn); },
  removeEventListener() {},
};
doc.activeElement = doc.body;

const ctx = {
  console, Math, Date, JSON, Set, Map, RegExp, Error, Promise, URL, URLSearchParams, Object, Array, Number, String, Boolean,
  setTimeout: () => 1, clearTimeout() {}, setInterval: () => 1, clearInterval() {}, queueMicrotask,
  requestAnimationFrame: (fn) => { fn(nowMs); return 1; },
  cancelAnimationFrame() {},
  document: doc,
  location: { hash: "#/collie", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/collie", pathname: "/", search: "" },
  history: { state: null, pushState() {}, replaceState(s, _, url) { if (typeof url === "string" && url.startsWith("#")) ctx.location.hash = url; }, back() {} },
  navigator: { platform: "iPhone", clipboard: { writeText: async () => {} } },
  isSecureContext: true, innerWidth: 390, innerHeight: 844,
  CSS: { escape: (s) => String(s), supports: () => true },
  HTMLDialogElement: { prototype: {} },
  Blob, Uint8Array, TextEncoder, TextDecoder, atob, AbortController,
  crypto: { randomUUID: () => "mobile-notes-uuid" },
  performance: { now: () => nowMs },
  Event: class Event { constructor(t) { this.type = t; } },
  CustomEvent: class CustomEvent { constructor(t, d) { this.type = t; this.detail = d?.detail; } },
  ResizeObserver: class { observe() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} disconnect() {} },
  EventSource: class { addEventListener() {} close() {} },
  Notification: class { static permission = "default"; static async requestPermission() { return "default"; } },
  localStorage: { getItem: (k) => (storage.has(k) ? storage.get(k) : null), setItem: (k, v) => storage.set(k, String(v)), removeItem: (k) => storage.delete(k) },
  matchMedia: (q) => ({
    matches: (q.includes("max-width: 760px") && ctx.innerWidth <= 760)
      || (q.includes("max-width: 1180px") && ctx.innerWidth <= 1180),
    addEventListener() {},
  }),
  getComputedStyle: (el) => ({ getPropertyValue: (k) => el?.style?.getPropertyValue?.(k) || "" }),
  getSelection: () => ({ isCollapsed: true, toString: () => "" }),
  addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
  fetch: async () => ({ ok: true, status: 200, json: async () => ({ ok: true, date: "2026-11-28", tasks: [], artifacts: [], timers: [] }) }),
};
ctx.window = ctx;
ctx.globalThis = ctx;

const marker = "  boot();\n})();";
const instrumented = appSrc.replace(
  marker,
  "  globalThis.__test = { getNotesOpen: () => notesOpen, setSidePaneOverlay: (v) => { sidePaneOverlay = v; }, setSidePanePref: (v) => { sidePanePref = v; }, route, syncNotebookVisibility };\n})();"
);
vm.runInNewContext(instrumented, ctx, { filename: "web/app.js" });
const T = ctx.__test;

function openMobileNotes() {
  ctx.innerWidth = 390; ctx.innerHeight = 844;
  ctx.location.hash = "#/collie";
  T.route();
  getEl("#open-notes-btn").dispatch("click");
  assert.equal(T.getNotesOpen(), true, "mobile notes sheet opens");
  assert.equal(getEl("#v-collie").classList.contains("has-notes"), true);
  assert.equal(notesPane.classList.contains("is-hidden"), false);
  assert.equal(notesPane.getAttribute("aria-hidden"), "false");
  assert.equal(notesPane.inert, false);
}

// 2a) Mobile dropdown opens cleanly, ignores legacy bottom-sheet drag, and blurs focused close button on close
openMobileNotes();
nowMs = 2000;
npHead.dispatch("pointerdown", { target: npTitle, pointerId: 1, pointerType: "touch", clientX: 120, clientY: 110 });
npHead.dispatch("pointermove", { target: npTitle, pointerId: 1, pointerType: "touch", clientX: 120, clientY: 260 });
assert.equal(notesPane.classList.contains("is-dragging"), false, "mobile dropdown card never enters bottom-sheet drag");
assert.equal(notesPane.style.transform, "", "zero inline drag transform on mobile dropdown #notes-pane");
npHead.dispatch("pointerup", { target: npTitle, pointerId: 1, pointerType: "touch", clientX: 120, clientY: 260 });
assert.equal(T.getNotesOpen(), true, "pointer gesture on header does not unexpectedly dismiss dropdown");

npClose.focus();
const blursBefore = npClose._blurCount;
npClose.dispatch("click");
assert.equal(T.getNotesOpen(), false, "clicking #np-close dismisses mobile notes dropdown");
assert.equal(getEl("#v-collie").classList.contains("has-notes"), false);
assert.equal(notesPane.classList.contains("is-hidden"), true);
assert.equal(notesPane.getAttribute("aria-hidden"), "true");
assert.equal(notesPane.inert, true);
assert.equal(npClose._blurCount, blursBefore + 1, "closing notes dropdown blurs focused descendant before aria-hidden");

// 2b) Toggling #open-notes-btn opens and closes mobile notes dropdown cleanly
openMobileNotes();
getEl("#open-notes-btn").dispatch("click");
assert.equal(T.getNotesOpen(), false, "tapping #open-notes-btn toggles mobile notes dropdown closed");

// 2f) Tablet (768x1024) & Desktop (1440x900): drag helper is completely inactive (zero transform jitter)
for (const [w, h, openViaBtn] of [[768, 1024, true], [1440, 900, false]]) {
  ctx.innerWidth = w; ctx.innerHeight = h;
  T.setSidePanePref("notes");
  T.route();
  if (openViaBtn) {
    T.setSidePaneOverlay("notes");
    T.syncNotebookVisibility({ immediate: true });
  } else {
    T.syncNotebookVisibility({ immediate: true });
  }
  assert.equal(T.getNotesOpen(), true, "notes open at " + w + "x" + h);
  notesPane.style.transform = "";
  nowMs += 500;
  npHead.dispatch("pointerdown", { target: npTitle, pointerId: 10 + w, pointerType: "mouse", button: 0, clientX: 200, clientY: 100 });
  npHead.dispatch("pointermove", { target: npTitle, pointerId: 10 + w, pointerType: "mouse", button: 0, clientX: 200, clientY: 300 });
  assert.equal(notesPane.classList.contains("is-dragging"), false, "no bottom-sheet drag at width=" + w);
  assert.equal(notesPane.style.transform, "", "zero inline transform on #notes-pane at width=" + w);
  npHead.dispatch("pointerup", { target: npTitle, pointerId: 10 + w, pointerType: "mouse", button: 0, clientX: 200, clientY: 300 });
  assert.equal(T.getNotesOpen(), true, "notes remain open after pointer gesture at width=" + w);
}

console.log("ALL_MOBILE_NOTES_SHEET_TESTS_OK");
`
	out, err := runNodeTest(t, filepath.Join("..", ".."), script)
	if err != nil {
		t.Fatalf("mobile notes bottom sheet test failed: %v\n%s", err, out)
	}
}
