package web

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestPopoverAndSheetExitLayoutStability(t *testing.T) {
	t.Parallel()

	// ─── 1. Static CSS contracts across web/app.css, served FS, and docs/demo/app.css ───
	// When top-layer popovers/dialogs animate out with `transition: display ...; transition-behavior: allow-discrete`,
	// `display: flex` persists for the full exit duration while `:popover-open` / `[open]` stops matching immediately.
	// Any non-transitioned layout property (`flex-direction: column`, `overflow: hidden`) MUST live on the base
	// selector so the flex axis never snaps to `row` mid-fade.
	demoCSS, err := os.ReadFile(filepath.Join("..", "docs", "demo", "app.css"))
	if err != nil {
		t.Fatalf("read docs/demo/app.css: %v", err)
	}
	servedCSS, err := FS.ReadFile("app.css")
	if err != nil {
		t.Fatalf("FS.ReadFile(app.css): %v", err)
	}

	reChpBase := regexp.MustCompile(`(?s)\.chp-pop\s*\{[^}]*flex-direction:\s*column`)
	reChpClosed := regexp.MustCompile(`\.chp-pop\[popover\]:not\(:popover-open\):not\(\.chp-fallback-open\)\s*\{[^}]*pointer-events:\s*none`)
	reMobWkBase := regexp.MustCompile(`(?s)\.mob-wk-pop\[popover\]\s*\{[^}]*flex-direction:\s*column[^}]*pointer-events:\s*none`)
	reSheetBase := regexp.MustCompile(`dialog\.sheet\s*\{\s*flex-direction:\s*column;\s*overflow:\s*hidden;?\s*\}`)

	for _, tc := range []struct {
		label string
		css   string
	}{
		{"web", string(AppCSS())},
		{"served", string(servedCSS)},
		{"demo", string(demoCSS)},
	} {
		if !reChpBase.MatchString(tc.css) {
			t.Fatalf("%s CSS: .chp-pop base rule must declare flex-direction: column so allow-discrete exit never snaps to row", tc.label)
		}
		if !reChpClosed.MatchString(tc.css) {
			t.Fatalf("%s CSS: closed .chp-pop[popover] must disable pointer-events during exit fade", tc.label)
		}
		if !reMobWkBase.MatchString(tc.css) {
			t.Fatalf("%s CSS: .mob-wk-pop[popover] base rule must declare flex-direction: column and pointer-events: none", tc.label)
		}
		if !reSheetBase.MatchString(tc.css) {
			t.Fatalf("%s CSS: dialog.sheet base rule must declare flex-direction: column; overflow: hidden", tc.label)
		}
	}

	// ─── 2. JS VM contracts: defer visual teardown (.is-maint-open / .is-js-pos) until exit transition completes ───
	tmpDir := t.TempDir()
	rawPath := filepath.Join(tmpDir, "app.raw.js")
	if err := os.WriteFile(rawPath, AppJS(), 0o600); err != nil {
		t.Fatalf("write app.raw.js: %v", err)
	}
	servedBytes, err := FS.ReadFile("app.js")
	if err != nil {
		t.Fatalf("FS.ReadFile(app.js): %v", err)
	}
	servedPath := filepath.Join(tmpDir, "app.served.js")
	if err := os.WriteFile(servedPath, servedBytes, 0o600); err != nil {
		t.Fatalf("write app.served.js: %v", err)
	}
	demoPath := filepath.Join("..", "docs", "demo", "app.js")

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const i18nSrc = fs.readFileSync(path.join(process.cwd(), "i18n.js"), "utf8");

function runSuite(label, bundlePath) {
  const appSrc = fs.readFileSync(bundlePath, "utf8");
  const bySel = new Map();
  const timers = new Map();
  const rafs = [];
  let timerSeq = 1;
  let supportsOverlay = true;
  let popTransDur = "0.13s, 0.13s, 0.13s, 0.13s";

  function makeClassList() {
    const set = new Set();
    return {
      add(...cs) { for (const c of cs) if (c) set.add(c); },
      remove(...cs) { for (const c of cs) set.delete(c); },
      toggle(c, f) { const on = f === undefined ? !set.has(c) : !!f; if (on) set.add(c); else set.delete(c); return on; },
      contains(c) { return set.has(c); },
      toString() { return Array.from(set).join(" "); },
    };
  }

  function makeEl(id, tagName = "DIV") {
    const listeners = new Map();
    const attrs = new Map();
    const styles = new Map();
    const el = {
      id, tagName, value: "", textContent: "", innerHTML: "",
      hidden: false, disabled: false, checked: false, open: false, inert: false,
      className: "", title: "", scrollTop: 0, scrollHeight: 400, clientHeight: 200, clientWidth: 336,
      offsetWidth: 336, offsetHeight: 40, offsetParent: {}, isConnected: true,
      dataset: {}, classList: makeClassList(), children: [],
      _qs: {}, _qsa: {}, _popoverOpen: false,
      style: {
        position: "", top: "", left: "", right: "", bottom: "", width: "", minWidth: "", maxWidth: "", height: "", maxHeight: "", transformOrigin: "", transform: "", opacity: "",
        setProperty(k, v) { styles.set(k, String(v)); if (k === "max-height") this.maxHeight = String(v); },
        removeProperty(k) { styles.delete(k); if (k === "max-height") this.maxHeight = ""; },
        getPropertyValue(k) { return styles.get(k) || ""; },
      },
      addEventListener(type, fn, opts) {
        const key = (opts === true || opts?.capture) ? type + ":cap" : type;
        if (!listeners.has(key)) listeners.set(key, []);
        listeners.get(key).push(fn);
      },
      removeEventListener(type, fn, opts) {
        const key = (opts === true || opts?.capture) ? type + ":cap" : type;
        const arr = listeners.get(key);
        if (arr) listeners.set(key, arr.filter((f) => f !== fn));
      },
      dispatch(type, ev = {}, capture = false) {
        const key = capture ? type + ":cap" : type;
        const e = { type, target: ev.target || el, currentTarget: el, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, stopImmediatePropagation() {}, ...ev };
        for (const fn of (listeners.get(key) || []).slice()) fn(e);
        return e;
      },
      querySelector(sel) { if (!el._qs[sel]) el._qs[sel] = makeEl(id + ":" + sel); return el._qs[sel]; },
      querySelectorAll(sel) { return el._qsa[sel] || []; },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : ""; },
      removeAttribute(k) { attrs.delete(k); },
      hasAttribute(k) { return attrs.has(k); },
      closest() { return null; },
      contains(n) { return n === el; },
      append() {}, remove() {}, after() {}, click() {}, scrollIntoView() {}, focus() {},
      showPopover() { el._popoverOpen = true; },
      hidePopover() { el._popoverOpen = false; },
      matches(sel) { return sel === ":popover-open" ? el._popoverOpen : false; },
      getBoundingClientRect() { return { top: 56, bottom: 520, left: 16, right: 352, width: 336, height: 464 }; },
    };
    for (const k of ["parentNode", "parentElement"]) {
      Object.defineProperty(el, k, { value: null, writable: true, enumerable: false, configurable: true });
    }
    return el;
  }

  function getEl(sel) {
    if (!bySel.has(sel)) {
      const el = makeEl(sel);
      el.parentElement = makeEl(sel + ":parent");
      bySel.set(sel, el);
    }
    return bySel.get(sel);
  }

  const doc = {
    documentElement: makeEl("html"),
    body: makeEl("body"),
    hidden: false, title: "Collie", activeElement: null,
    hasFocus() { return true; },
    createElement(tag) { return makeEl(tag, tag.toUpperCase()); },
    getElementById(id) { return getEl("#" + id); },
    querySelector(sel) { return sel === "dialog[open]" ? null : getEl(sel); },
    querySelectorAll() { return []; },
    addEventListener() {}, removeEventListener() {},
  };

  const ctx = {
    console, document: doc, window: null, globalThis: null,
    location: { hash: "#/collie", search: "", pathname: "/", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/collie" },
    history: { state: {}, replaceState() {}, pushState() {}, back() {} },
    navigator: { userAgent: "NodeTest", platform: "Linux", language: "zh-CN", languages: ["zh-CN"] },
    localStorage: { getItem() { return null; }, setItem() {}, removeItem() {} },
    matchMedia() { return { matches: false, addEventListener() {}, addListener() {}, removeEventListener() {} }; },
    MutationObserver: class { observe() {} disconnect() {} },
    ResizeObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} disconnect() {} },
    EventSource: class { addEventListener() {} close() {} },
    Notification: class { static permission = "default"; static async requestPermission() { return "default"; } },
    isSecureContext: true, innerWidth: 1440, innerHeight: 900,
    CSS: {
      escape(s) { return String(s); },
      supports(p, v) {
        if (p === "overlay" && v === "auto") return supportsOverlay;
        return String(p).includes("position-area");
      },
    },
    URL, URLSearchParams, Blob, Uint8Array, TextEncoder, atob, AbortController,
    crypto: { randomUUID() { return "test-uuid"; } },
    performance: { now() { return 1000; } },
    requestAnimationFrame(fn) { rafs.push(fn); return rafs.length; },
    cancelAnimationFrame() {},
    setTimeout(fn, ms) { const id = timerSeq++; timers.set(id, { fn, ms }); return id; },
    clearTimeout(id) { timers.delete(id); },
    setInterval() { return 0; }, clearInterval() {},
    queueMicrotask,
    addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
    Event, CustomEvent,
    HTMLDialogElement: { prototype: {} },
    HTMLElement: { prototype: { popover: "", showPopover() {}, hidePopover() {} } },
    getComputedStyle(el) {
      return {
        transitionDuration: el === getEl("#collie-head-pop") ? popTransDur : "0s",
        getPropertyValue() { return ""; },
      };
    },
    getSelection() { return { isCollapsed: true, toString() { return ""; } }; },
    fetch: async () => ({ ok: true, status: 200, headers: { get: () => "" }, json: async () => ({ models: [], engines: [] }) }),
  };
  ctx.window = ctx;
  ctx.globalThis = ctx;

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

  vm.runInNewContext(i18nSrc, ctx, { filename: "i18n.js" });
  const tailIdx = appSrc.lastIndexOf("boot();");
  assert.ok(tailIdx > 0, label + ": expected boot()");
  const patched = appSrc.slice(0, tailIdx) + [
    "window.__T = {",
    "  open() { const p = $('#collie-head-pop'); p.showPopover(); p.dispatch('beforetoggle', { newState: 'open' }); p.dispatch('toggle', { newState: 'open' }); },",
    "  lightDismiss() { const p = $('#collie-head-pop'); p.hidePopover(); p.dispatch('beforetoggle', { newState: 'closed' }); p.dispatch('toggle', { newState: 'closed' }); },",
    "  closeCollieHeadPop() { closeCollieHeadPop(); },",
    "  state() { return { chpOpen, chpMaintOpen }; },",
    "};",
    "initCollieHeadPop();",
    "})();",
  ].join("\n");
  vm.runInNewContext(patched, ctx, { filename: bundlePath });

  const T = ctx.__T;
  const pop = getEl("#collie-head-pop");
  const btn = getEl("#collie-head-btn");

  // 1. With top-layer overlay exit transition active (Chromium): light-dismiss preserves visual classes/inline pos until transitionend
  T.open();
  const fakeDetails = makeEl("maint-fold", "DETAILS");
  fakeDetails.classList.add("chp-maint-fold");
  fakeDetails.open = true;
  pop.dispatch("toggle", { target: fakeDetails }, true);
  pop.classList.add("is-js-pos");
  pop.style.left = "12px";
  pop.style.maxHeight = "304px";
  assert.equal(pop.classList.contains("is-maint-open"), true, label + ": maint open before dismiss");

  T.lightDismiss();
  assert.equal(T.state().chpOpen, false, label + ": logical chpOpen false immediately");
  assert.equal(T.state().chpMaintOpen, false, label + ": logical chpMaintOpen false immediately");
  assert.equal(btn.getAttribute("aria-expanded"), "false", label + ": aria-expanded false immediately");
  assert.equal(pop.classList.contains("is-maint-open"), true, label + ": is-maint-open held during 130ms exit fade");
  assert.equal(pop.classList.contains("is-js-pos"), true, label + ": is-js-pos held during 130ms exit fade");
  assert.equal(pop.style.maxHeight, "304px", label + ": inline maxHeight held during 130ms exit fade");

  // Firing transitionend on display clears deferred visuals cleanly
  pop.dispatch("transitionend", { target: pop, propertyName: "display" });
  assert.equal(pop.classList.contains("is-maint-open"), false, label + ": transitionend clears is-maint-open");
  assert.equal(pop.classList.contains("is-js-pos"), false, label + ": transitionend clears is-js-pos");
  assert.equal(pop.style.maxHeight, "", label + ": transitionend clears inline maxHeight");

  // 2. Reopening mid-fade cancels pending cleanup and resets stale classes immediately
  T.open();
  pop.dispatch("toggle", { target: fakeDetails }, true);
  pop.classList.add("is-js-pos");
  pop.style.left = "12px";
  T.closeCollieHeadPop();
  assert.equal(pop.classList.contains("is-maint-open"), true, label + ": closeCollieHeadPop defers visual teardown while animating");
  T.open();
  assert.equal(pop.classList.contains("is-maint-open"), false, label + ": reopen mid-fade resets stale is-maint-open");
  assert.equal(pop.classList.contains("is-js-pos"), false, label + ": reopen mid-fade resets stale is-js-pos");

  // 3. Fallback when overlay transitions are unsupported (Safari/Firefox) or reduced motion (0s): synchronous cleanup
  supportsOverlay = false;
  pop.dispatch("toggle", { target: fakeDetails }, true);
  pop.classList.add("is-js-pos");
  pop.style.maxHeight = "304px";
  T.closeCollieHeadPop();
  assert.equal(pop.classList.contains("is-maint-open"), false, label + ": Safari/Firefox cleans is-maint-open synchronously");
  assert.equal(pop.classList.contains("is-js-pos"), false, label + ": Safari/Firefox cleans is-js-pos synchronously");
  assert.equal(pop.style.maxHeight, "", label + ": Safari/Firefox cleans maxHeight synchronously");

  supportsOverlay = true;
  popTransDur = "0s";
  T.open();
  pop.dispatch("toggle", { target: fakeDetails }, true);
  pop.classList.add("is-js-pos");
  T.lightDismiss();
  assert.equal(pop.classList.contains("is-maint-open"), false, label + ": reduced-motion cleans is-maint-open synchronously");
  assert.equal(pop.classList.contains("is-js-pos"), false, label + ": reduced-motion cleans is-js-pos synchronously");
}

runSuite("raw", process.argv[1]);
runSuite("served", process.argv[2]);
runSuite("demo", process.argv[3]);
console.log("OK: popover and sheet exit layout stability verified");
`

	out, err := runNodeScriptOutput(t, "", script, rawPath, servedPath, demoPath)
	if err != nil {
		t.Fatalf("popover exit layout test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "OK: popover and sheet exit layout stability verified") {
		t.Fatalf("unexpected test output:\n%s", string(out))
	}
}
