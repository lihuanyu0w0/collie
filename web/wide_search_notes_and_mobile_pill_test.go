package web

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestWideSearchKeepsNotesAndMobilePillShrink guards two regressions caught in
// 3-device verification:
//  1. Wide desktop (1440x900): opening/closing Search via #side-search-btn,
//     #rail-search-btn, or Ctrl+K/Cmd+K must keep #notes-pane continuously open
//     without hiding it or triggering a secondary slide-in on Escape, while
//     still hiding #notes-pane for top-right Collie menu and on narrow screens.
//  2. Mobile (<=760px): opening #notes-pane opens the unified top-right dropdown
//     anchored beneath #open-notes-btn, keeping #open-notes-btn visible & active
//     (.on, without .is-card-open) so tapping it again toggles closed, and
//     dismisses cleanly when Search opens.
func TestWideSearchKeepsNotesAndMobilePillShrink(t *testing.T) {
	t.Parallel()

	nbRaw, err := rawFS.ReadFile("js/16-notebook.js")
	if err != nil {
		t.Fatalf("read web/js/16-notebook.js: %v", err)
	}
	nbSrc := string(nbRaw)
	const wantBlockedExpr = "const blockedByPopover = wideNotes ? !!collieMenuOpen : hasTopRightOverlay();"
	if !strings.Contains(nbSrc, wantBlockedExpr) {
		t.Fatalf("web/js/16-notebook.js missing %q", wantBlockedExpr)
	}

	mobRaw, err := rawFS.ReadFile("css/01d-mobile-nav.css")
	if err != nil {
		t.Fatalf("read web/css/01d-mobile-nav.css: %v", err)
	}
	mobCSS := string(mobRaw)
	for _, want := range []string{
		"min-width: 40px;",
		"justify-content: center;",
		"clip-path: inset(-6px 0);",
		"#v-collie:is(.is-mob-home-bar, .is-topic-filtered) #open-notes-btn,",
	} {
		if !strings.Contains(mobCSS, want) {
			t.Fatalf("web/css/01d-mobile-nav.css missing required mobile right-pill rule %q", want)
		}
	}
	if strings.Contains(mobCSS, "#open-notes-btn.is-card-open") {
		t.Fatalf("web/css/01d-mobile-nav.css must not collapse #open-notes-btn with .is-card-open on <=760px dropdown mode")
	}
	if strings.Contains(mobCSS, "width 160ms") || strings.Contains(mobCSS, "padding 160ms") {
		t.Fatalf("web/css/01d-mobile-nav.css must not transition width/padding inside frosted mobile right pill")
	}

	demoJS, err := os.ReadFile(filepath.Join("..", "docs", "demo", "app.js"))
	if err != nil {
		t.Fatalf("read docs/demo/app.js: %v", err)
	}
	if !strings.Contains(string(demoJS), wantBlockedExpr) {
		t.Fatalf("docs/demo/app.js is out of sync; run sh scripts/demo.sh")
	}
	demoCSS, err := os.ReadFile(filepath.Join("..", "docs", "demo", "app.css"))
	if err != nil {
		t.Fatalf("read docs/demo/app.css: %v", err)
	}
	if strings.Contains(string(demoCSS), ".d-head > .d-head-acts:has(> #open-notes-btn.is-card-open)") {
		t.Fatalf("docs/demo/app.css is out of sync; run sh scripts/demo.sh")
	}

	tmpDir := t.TempDir()
	appPath := filepath.Join(tmpDir, "app.js")
	if err := os.WriteFile(appPath, AppJS(), 0o600); err != nil {
		t.Fatal(err)
	}

	script := `
const fs = require("node:fs");
const vm = require("node:vm");
const assert = require("node:assert/strict");

const appSrc = fs.readFileSync(process.argv[1], "utf8");

function makeClassList(initial = [], onToggle = null) {
  const s = new Set(initial);
  return {
    add: (...xs) => xs.forEach((x) => {
      if (!x) return;
      const had = s.has(x);
      s.add(x);
      if (!had && onToggle) onToggle(x, true);
    }),
    remove: (...xs) => xs.forEach((x) => {
      if (!x) return;
      const had = s.has(x);
      s.delete(x);
      if (had && onToggle) onToggle(x, false);
    }),
    toggle: (x, f) => {
      const had = s.has(x);
      const next = f === undefined ? !had : !!f;
      if (next) s.add(x); else s.delete(x);
      if (had !== next && onToggle) onToggle(x, next);
      return next;
    },
    contains: (x) => s.has(x),
  };
}

const els = new Map();
let activeEl = null;
let notesHiddenFlips = 0;

function makeEl(id, tag = "DIV", onClassToggle = null) {
  const listeners = new Map();
  const attrs = new Map();
  const el = {
    id, tagName: tag, nodeType: 1, hidden: false, disabled: false, inert: false,
    value: "", title: "", textContent: "", innerHTML: "", tabIndex: 0,
    offsetWidth: 0, offsetHeight: 0, clientWidth: 0, clientHeight: 0, scrollHeight: 0, scrollTop: 0,
    style: { setProperty() {}, removeProperty() {} },
    dataset: {},
    classList: makeClassList([], onClassToggle),
    parentElement: null,
    children: [],
    addEventListener(t, fn) { if (!listeners.has(t)) listeners.set(t, []); listeners.get(t).push(fn); },
    removeEventListener() {},
    dispatch(t, ev = {}) {
      const e = { type: t, target: el, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, ...ev };
      for (const fn of (listeners.get(t) || [])) fn(e);
      return e;
    },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    hasAttribute(k) { return attrs.has(k); },
    removeAttribute(k) { attrs.delete(k); },
    focus() { activeEl = el; },
    blur() { if (activeEl === el) activeEl = null; },
    select() {},
    contains(t) { return t === el; },
    closest(sel) {
      if (id && sel && sel.includes("#" + id)) return el;
      return null;
    },
    querySelector(sel) {
      if (sel && sel.startsWith("#")) return doc.querySelector(sel);
      return null;
    },
    querySelectorAll: () => [],
    appendChild(c) { if (c && typeof c === "object") c.parentElement = el; el.children.push(c); return c; },
    append(...xs) { xs.forEach((c) => el.appendChild(c)); },
    prepend(...xs) { xs.forEach((c) => el.appendChild(c)); },
    remove() {},
    scrollIntoView() {},
    getBoundingClientRect: () => ({ top: 0, left: 0, right: 100, bottom: 40, width: 100, height: 40 }),
  };
  if (id) els.set("#" + id, el);
  return el;
}

const appEl = makeEl("app");
const vCollie = makeEl("v-collie");
const notesPane = makeEl("notes-pane", "ASIDE", (cls) => {
  if (cls === "is-hidden") notesHiddenFlips++;
});
notesPane.classList.add("is-hidden");
notesHiddenFlips = 0;
const notesScrim = makeEl("notes-scrim");
const openNotesBtn = makeEl("open-notes-btn", "BUTTON");
const sideFull = makeEl("side-full");
const superSearchBtn = makeEl("super-search-btn", "BUTTON");
const superSearchKbd = makeEl("super-search-kbd", "KBD");
const sideSearchBtn = makeEl("side-search-btn", "BUTTON");
sideSearchBtn.parentElement = sideFull;
const sideSearchKbd = makeEl("side-search-kbd", "KBD");
const railSearchBtn = makeEl("rail-search-btn", "BUTTON");
const superSearch = makeEl("super-search");
superSearch.hidden = true;
const superSearchCard = makeEl("super-search-card");
const superSearchInput = makeEl("super-search-input", "INPUT");
const superSearchClear = makeEl("super-search-clear", "BUTTON");
const superSearchClose = makeEl("super-search-close", "BUTTON");
const superSearchMeta = makeEl("super-search-meta");
const superSearchPanel = makeEl("super-search-panel");
superSearchPanel.hidden = true;
const superSearchHead = makeEl("super-search-head");
const superSearchList = makeEl("super-search-list");
const superSearchHint = makeEl("super-search-hint");
const superSearchScopes = makeEl("super-search-scopes");
const superInput = makeEl("super-input", "TEXTAREA");
const loginEl = makeEl("login");
loginEl.hidden = true;
const fileView = makeEl("file-view");
fileView.hidden = true;
const wdDrawer = makeEl("worker-drawer");
wdDrawer.hidden = true;

const docListeners = new Map();
const doc = {
  hidden: false,
  visibilityState: "visible",
  get activeElement() { return activeEl; },
  documentElement: makeEl("html", "HTML"),
  body: makeEl("body", "BODY"),
  querySelector: (sel) => {
    if (!sel || sel === "dialog[open]") return null;
    if (els.has(sel)) return els.get(sel);
    const id = sel.startsWith("#") ? sel.slice(1) : sel;
    const el = makeEl(id);
    els.set(sel, el);
    return el;
  },
  querySelectorAll: () => [],
  getElementById: (id) => els.get("#" + id) || null,
  createElement: (tag) => makeEl("", String(tag || "DIV").toUpperCase()),
  createDocumentFragment: () => makeEl("", "#FRAG"),
  addEventListener(t, fn) { if (!docListeners.has(t)) docListeners.set(t, []); docListeners.get(t).push(fn); },
  removeEventListener() {},
  dispatch(t, ev = {}) {
    const e = { type: t, target: doc.body, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, ...ev };
    for (const fn of (docListeners.get(t) || [])) fn(e);
    return e;
  },
};

let isCoarse = false;
const loc = { hash: "#/collie", pathname: "/", search: "", href: "http://127.0.0.1/#/collie", origin: "http://127.0.0.1" };
const ctx = vm.createContext({
  window: null, self: null, globalThis: null,
  document: doc,
  location: loc,
  navigator: { platform: "Linux x86_64", userAgent: "Mozilla/5.0 (X11; Linux x86_64)", language: "zh-CN", languages: ["zh-CN"] },
  innerWidth: 1440, innerHeight: 900,
  matchMedia: (q) => ({
    matches: q.includes("min-width: 1px")
      ? true
      : q.includes("max-width: 760px")
        ? ctx.innerWidth <= 760
        : q.includes("max-width: 1000px")
          ? ctx.innerWidth <= 1000
          : q.includes("max-width: 1279px")
            ? ctx.innerWidth <= 1279
            : (q.includes("pointer: coarse") || q.includes("hover: none"))
              ? isCoarse
              : q.includes("pointer: fine")
                ? !isCoarse
                : false,
    addEventListener() {},
  }),
  getComputedStyle: () => ({ display: "flex", visibility: "visible", getPropertyValue: () => "" }),
  localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  history: { state: null, pushState() {}, replaceState() {} },
  fetch: async () => ({ ok: true, status: 200, headers: { get: () => "application/json" }, json: async () => ({ results: [], total: 0, has_more: false }) }),
  AbortController, URL, URLSearchParams, Map, Set, Date, Math, JSON, Promise, RegExp, Number, String, Array, Object, Error,
  performance: { now: () => 5000 },
  setTimeout: () => 1, clearTimeout() {}, setInterval: () => 1, clearInterval() {},
  requestAnimationFrame: (cb) => { cb(5000); return 1; }, cancelAnimationFrame() {},
  addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
  Event: class { constructor(t) { this.type = t; } },
  Node: { ELEMENT_NODE: 1 },
  CSS: { escape: (s) => String(s), supports: () => false },
  getSelection: () => null,
  requestIdleCallback: (cb) => { cb({ didTimeout: false, timeRemaining: () => 50 }); return 1; },
  cancelIdleCallback() {},
  ResizeObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  CustomEvent: class { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
  console,
});
ctx.window = ctx; ctx.self = ctx; ctx.globalThis = ctx;

const marker = "  boot();\n})();";
const idx = appSrc.lastIndexOf(marker);
assert.ok(idx >= 0, "boot marker present");
const injected = appSrc.slice(0, idx) + "\n" +
  "  globalThis.__T = {\n" +
  "    setBooted: (v) => { booted = !!v; },\n" +
  "    setView: (v) => { view = v; },\n" +
  "    setSidePanePref: (v) => { sidePanePref = v; },\n" +
  "    setSidePaneOverlay: (v) => { sidePaneOverlay = v; },\n" +
  "    setCollieMenuOpen: (v) => { collieMenuOpen = !!v; },\n" +
  "    syncNotes: (opts) => syncNotebookVisibility(opts),\n" +
  "    isNotesOpen: () => notesOpen,\n" +
  "    isWideNotes: () => isWideNotesViewport(),\n" +
  "    getSearchOpen: () => isSuperSearchOpen(),\n" +
  "  };\n})();";
vm.runInContext(injected, ctx, { filename: "web/app.js" });

const T = ctx.__T;
T.setBooted(true);
T.setView("collie");
T.setSidePanePref("threads");
T.syncNotes({ immediate: true });

assert.equal(T.isWideNotes(), true, "1440x900 fine pointer must be wideNotes");
assert.equal(T.isNotesOpen(), true, "desktop #notes-pane starts open");
assert.equal(notesPane.classList.contains("is-hidden"), false, "desktop #notes-pane is visible");
assert.equal(vCollie.classList.contains("has-notes"), true, "#v-collie has .has-notes");

// Reset flip counter & settle timestamp before exercising all 3 search triggers.
notesHiddenFlips = 0;
notesPane._slideSettleAt = 0;

// 1. #side-search-btn -> open & Escape -> close: #notes-pane must stay open without toggling or sliding.
sideSearchBtn.dispatch("click");
assert.equal(T.getSearchOpen(), true, "#side-search-btn opens search");
assert.equal(T.isNotesOpen(), true, "#notes-pane stays open when #side-search-btn opens search");
assert.equal(notesPane.classList.contains("is-hidden"), false, "#notes-pane stays visible during search");
assert.equal(notesPane.getAttribute("aria-hidden"), "false");
assert.equal(vCollie.classList.contains("has-notes"), true);

doc.dispatch("keydown", { key: "Escape" });
assert.equal(T.getSearchOpen(), false, "Escape closes search");
assert.equal(T.isNotesOpen(), true, "#notes-pane remains open after Escape");
assert.equal(notesPane.classList.contains("is-hidden"), false);
assert.equal(notesHiddenFlips, 0, "opening/closing search via #side-search-btn must NEVER flip #notes-pane .is-hidden");
assert.equal(notesPane._slideSettleAt, 0, "closing search must NOT trigger secondary #notes-pane slide-in");

// 2. #rail-search-btn -> open & click again -> close: zero #notes-pane flips.
railSearchBtn.dispatch("click");
assert.equal(T.getSearchOpen(), true, "#rail-search-btn opens search");
assert.equal(T.isNotesOpen(), true, "#notes-pane stays open with #rail-search-btn");
assert.equal(notesPane.classList.contains("is-hidden"), false);
railSearchBtn.dispatch("click");
assert.equal(T.getSearchOpen(), false, "#rail-search-btn toggles search closed");
assert.equal(notesHiddenFlips, 0, "#rail-search-btn open/close must never hide #notes-pane");
assert.equal(notesPane._slideSettleAt, 0);

// 3. Ctrl+K -> open & Escape -> close: zero #notes-pane flips or slide-in.
doc.dispatch("keydown", { key: "k", ctrlKey: true, metaKey: false, altKey: false, shiftKey: false });
assert.equal(T.getSearchOpen(), true, "Ctrl+K opens search");
assert.equal(T.isNotesOpen(), true, "#notes-pane stays open on Ctrl+K");
assert.equal(notesPane.classList.contains("is-hidden"), false);
doc.dispatch("keydown", { key: "Escape" });
assert.equal(T.getSearchOpen(), false, "Escape closes Ctrl+K search");
assert.equal(T.isNotesOpen(), true);
assert.equal(notesHiddenFlips, 0, "Ctrl+K + Escape must never flip #notes-pane .is-hidden");
assert.equal(notesPane._slideSettleAt, 0, "Ctrl+K + Escape must not trigger secondary slide-in");

// 4. Contrast: wide desktop top-right Collie menu STILL blocks #notes-pane.
T.setCollieMenuOpen(true);
T.syncNotes();
assert.equal(T.isNotesOpen(), false, "top-right collieMenuOpen still yields wide #notes-pane");
assert.equal(notesPane.classList.contains("is-hidden"), true);
T.setCollieMenuOpen(false);
T.syncNotes();
assert.equal(T.isNotesOpen(), true, "closing collieMenuOpen restores wide #notes-pane");
assert.equal(notesPane.classList.contains("is-hidden"), false);

// 5. Contrast: narrow mobile viewport (390x844) keeps #open-notes-btn visible (.on, not .is-card-open) for dropdown toggle and dismisses #notes-pane when Search opens.
ctx.innerWidth = 390;
ctx.innerHeight = 844;
isCoarse = true;
T.setSidePaneOverlay("threads");
T.syncNotes({ immediate: true });
assert.equal(T.isWideNotes(), false, "390x844 coarse pointer is narrow dropdown mode");
assert.equal(T.isNotesOpen(), true, "mobile #notes-pane opens via dropdown overlay");
assert.equal(openNotesBtn.classList.contains("on"), true, "#open-notes-btn gets .on when dropdown opens on mobile");
assert.equal(openNotesBtn.classList.contains("is-card-open"), false, "#open-notes-btn stays visible (no .is-card-open) on mobile dropdown");
superSearchBtn.dispatch("click");
assert.equal(T.getSearchOpen(), true, "mobile #super-search-btn opens search");
assert.equal(T.isNotesOpen(), false, "mobile search still dismisses #notes-pane dropdown");
assert.equal(notesPane.classList.contains("is-hidden"), true);
assert.equal(openNotesBtn.classList.contains("on"), false, "#open-notes-btn clears .on when dropdown closes");
assert.equal(openNotesBtn.classList.contains("is-card-open"), false, "#open-notes-btn keeps .is-card-open clear");

console.log("WIDE_SEARCH_NOTES_AND_MOBILE_PILL_OK");
`
	if out, err := runNodeScript(t, "", script, appPath); err != nil {
		t.Fatalf("wide search + notes VM test failed: %v\n%s", err, string(out))
	}
}

func TestUltrawideNotesCenteringFormula(t *testing.T) {
	t.Parallel()

	notesRaw, err := rawFS.ReadFile("css/05-notebook-sidecard.css")
	if err != nil {
		t.Fatalf("read web/css/05-notebook-sidecard.css: %v", err)
	}
	notesCSS := string(notesRaw)
	const wantCap = "calc((var(--notes-w) + var(--notes-right)) / 2)"
	if !strings.Contains(notesCSS, wantCap) {
		t.Fatalf("web/css/05-notebook-sidecard.css missing ultrawide centering cap %q", wantCap)
	}
	if strings.Contains(notesCSS, "--notes-shift-abs: min(\n      calc(var(--notes-reserve) / 2),") {
		t.Fatalf("web/css/05-notebook-sidecard.css must not cap --notes-shift-abs at --notes-reserve / 2")
	}

	// Verify exact centering math across 1280..1920px desktop mouse viewports.
	clamp := func(lo, v, hi float64) float64 {
		return math.Max(lo, math.Min(v, hi))
	}
	const notesW = 256.0
	const notesGap = 24.0
	const notesReserve = notesW + notesGap
	for _, vw := range []float64{1280, 1440, 1600, 1888, 1920} {
		col := clamp(780, 480+0.208333*vw, 880)
		refSide := clamp(268, 108+0.16*vw, 300)
		refCanvas := vw - refSide
		refFree := (refCanvas - col) / 2
		refShift := math.Min(notesReserve/2, math.Max(0, refFree-20))
		refRightSpace := refFree + refShift
		notesRight := math.Max(16, math.Min(refRightSpace-notesW-16, (refRightSpace-notesW)*0.45))
		notesSafeRight := notesW + notesRight + 20

		for _, sideW := range []float64{refSide, 54} {
			canvas := vw - sideW
			free := (canvas - col) / 2
			shiftAbs := math.Min((notesW+notesRight)/2, math.Max(0, free-20))
			shift := math.Round(-shiftAbs)
			padL := math.Max(20, (canvas-col)/2)
			padR := math.Max(20, math.Max((canvas-col)/2, notesSafeRight-shiftAbs))
			chatLeft := sideW + padL + shift
			chatRight := vw - padR + shift
			notesLeft := vw - notesRight - notesW
			availCenter := (sideW + notesLeft) / 2
			chatCenter := (chatLeft + chatRight) / 2
			if dev := math.Abs(chatCenter - availCenter); dev > 0.51 {
				t.Errorf("vw=%.0f sideW=%.0f: centering dev=%.2fpx > 0.5px (chatCenter=%.2f availCenter=%.2f)", vw, sideW, dev, chatCenter, availCenter)
			}
			if gap := notesLeft - chatRight; gap < 19.4 {
				t.Errorf("vw=%.0f sideW=%.0f: overlap/tight gap=%.2fpx (chatRight=%.2f notesLeft=%.2f)", vw, sideW, gap, chatRight, notesLeft)
			}
		}
	}
}
