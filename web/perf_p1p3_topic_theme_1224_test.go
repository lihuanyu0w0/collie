package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPerfP1P3TopicSwitchAndThemeContracts verifies both P1 (deferred rAF
// visible rich-layout sync with stale cancellation + strict read-then-write
// batching) and P3 (superJumpScrollRAF skip/settle during theme switching &
// unparking + desktop #notes-pane foldable content-visibility: auto) across
// both modular web/ bundles and built docs/demo/.
func TestPerfP1P3TopicSwitchAndThemeContracts(t *testing.T) {
	t.Parallel()

	webCSS := string(AppCSS())
	demoCSSBytes, err := os.ReadFile(filepath.Join("..", "docs", "demo", "app.css"))
	if err != nil {
		t.Fatalf("read docs/demo/app.css: %v", err)
	}
	demoCSS := string(demoCSSBytes)

	// 1. P3 CSS contracts: desktop-only #notes-pane foldable content-visibility + contain-intrinsic-size + fallback + @starting-style.
	for _, pair := range []struct {
		label string
		src   string
	}{
		{"web/app.css", webCSS},
		{"docs/demo/app.css", demoCSS},
	} {
		wideIdx := strings.Index(pair.src, "@media (min-width: 1280px) and (hover: hover) and (pointer: fine)")
		mobIdx := strings.Index(pair.src, "@media (max-width: 1279px), (hover: none), (pointer: coarse)")
		if wideIdx < 0 || mobIdx <= wideIdx {
			t.Fatalf("%s missing expected desktop/mobile notebook media blocks", pair.label)
		}
		desktopSlice := pair.src[wideIdx:mobIdx]
		mobileSlice := pair.src[mobIdx:]

		for _, needle := range []string{
			"@supports (content-visibility: auto) and (not (-webkit-touch-callout: none))",
			".notepane .np-fold,",
			".notepane .np-th-inactive-body {",
			"content-visibility: hidden;",
			"content-visibility: auto;",
			"contain-intrinsic-size: auto none auto 20px;",
			"contain-intrinsic-size: auto none auto 120px;",
			"contain-intrinsic-size: auto none auto 30px;",
			"contain-intrinsic-size: auto none auto 96px;",
			".notepane .np-ref-sec:not(.is-folded) > .np-sec-body {",
			"@supports not (content-visibility: auto)",
			"contain: layout style paint;",
		} {
			if !strings.Contains(desktopSlice, needle) {
				t.Fatalf("%s desktop #notes-pane block missing P3 CSS rule %q", pair.label, needle)
			}
		}
		// Ensure mobile/narrow sheet block does NOT add content-visibility: auto to fold slots.
		if strings.Contains(mobileSlice, "contain-intrinsic-size: auto none auto 120px;") {
			t.Fatalf("%s mobile #notes-pane block must remain untouched by desktop fold content-visibility rule", pair.label)
		}
		// Ensure @starting-style covers opening fold inner fade-in from content-visibility: hidden.
		for _, needle := range []string{
			".np-adhoc-row.is-open > .np-adhoc-body > .np-adhoc-body-inner,",
			".np-th-sec-inactive.is-open .np-th-inactive-body-inner {",
		} {
			if !strings.Contains(pair.src, needle) {
				t.Fatalf("%s missing @starting-style open fold reveal rule %q", pair.label, needle)
			}
		}
	}

	// 2. Runtime Node VM checks against both web/app.js and docs/demo/app.js.
	tmpDir := t.TempDir()
	webJSPath := filepath.Join(tmpDir, "web-app.js")
	if err := os.WriteFile(webJSPath, AppJS(), 0o600); err != nil {
		t.Fatalf("write web-app.js: %v", err)
	}
	demoJSPath := filepath.Join("..", "docs", "demo", "app.js")
	i18nPath := filepath.Join("i18n.js")
	cachePath := filepath.Join("cache.js")

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

const webSrc = fs.readFileSync(process.argv[1], "utf8");
const demoSrc = fs.readFileSync(process.argv[2], "utf8");
const i18nSrc = fs.readFileSync(process.argv[3], "utf8");
const cacheSrc = fs.readFileSync(process.argv[4], "utf8");

function bootRuntime(label, appSrc) {
  const idxEnd = appSrc.lastIndexOf("})();");
  assert.ok(idxEnd > 0, label + ": missing IIFE closing");
  const bootNeedle = "  boot();\n";
  const bootPos = appSrc.lastIndexOf(bootNeedle, idxEnd);
  assert.ok(bootPos > 0, label + ": missing boot() call");

  const expose = [
    "  globalThis.__T = {",
    "    setView: (v) => { view = v; },",
    "    setBooted: (v) => { booted = !!v; cachePreAuth = false; },",
    "    setSup: (s) => { sup = { ...sup, ...s }; _topicInfoCache = _topicRenderKeyCache = null; },",
    "    setActiveThreadRoot: (r) => { activeThreadRoot = r; },",
    "    getSuperDomGen: () => superDomGen,",
    "    setInUnpark: (v) => { _inUnparkSuperRows = !!v; },",
    "    getInUnpark: () => _inUnparkSuperRows,",
    "    flushSuperJumpAfterThemeOrUnpark: () => flushSuperJumpAfterThemeOrUnpark && flushSuperJumpAfterThemeOrUnpark(),",
    "    cancelSuperRichLayoutSync,",
    "    scheduleVisibleRichLayoutInSuperThread,",
    "    syncVisibleRichLayoutInSuperThread,",
    "    syncCodeHeightFolds,",
    "    applyLook, store,",
    "    renderSuper, commitTopicFilter, exitTopicFilter, setCollieParked,",
    "    computeReplyThreads, allKnownEntries,",
    "    estimateGalleryWidth, isMobileViewportForNudge,",
    "    hookSyncRich: (fn) => { const orig = syncVisibleRichLayoutInSuperThread; syncVisibleRichLayoutInSuperThread = fn; return orig; },",
    "    hookUpdateJump: (fn) => { const orig = updateSuperJump; updateSuperJump = fn; return orig; },",
    "    hookScheduleSuperRAF: (fn) => { const orig = ScrollController.scheduleSuperRAF.bind(ScrollController); ScrollController.scheduleSuperRAF = fn; return orig; },",
    "  };",
  ].join("\n");
  const injected = appSrc.slice(0, bootPos) + expose + "\n" + appSrc.slice(idxEnd);

  let fakeNow = 1000;
  let rafSeq = 0;
  const rafQueue = new Map();
  const cancelledRAFs = [];
  const byId = new Map();
  let scrollerClientHeightReads = 0;
  let scrollerScrollHeightReads = 0;

  function makeClassList(initial = []) {
    const s = new Set(initial);
    return {
      add(...cs) { cs.forEach((c) => c && s.add(c)); },
      remove(...cs) { cs.forEach((c) => s.delete(c)); },
      toggle(c, f) { const on = f === undefined ? !s.has(c) : !!f; if (on) s.add(c); else s.delete(c); return on; },
      contains(c) { return s.has(c); },
    };
  }
  function makeEl(id = "", tag = "DIV") {
    const attrs = new Map();
    const listeners = new Map();
    const sub = new Map();
    let _ch = 700, _sh = 2400, _cw = 900, _st = 1200;
    const el = {
      id, tagName: tag.toUpperCase(), nodeType: 1, hidden: false, isConnected: true,
      textContent: "", value: "", innerHTML: "", children: [], dataset: {},
      style: { setProperty() {}, removeProperty() {}, getPropertyValue: () => "" },
      classList: makeClassList(),
      get scrollTop() { return _st; },
      set scrollTop(v) { _st = v; },
      get clientHeight() { if (id === "collie-scroller") scrollerClientHeightReads++; return _ch; },
      set clientHeight(v) { _ch = v; },
      get scrollHeight() { if (id === "collie-scroller") scrollerScrollHeightReads++; return _sh; },
      set scrollHeight(v) { _sh = v; },
      get clientWidth() { return _cw; },
      set clientWidth(v) { _cw = v; },
      get offsetHeight() { return _ch; },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      removeAttribute(k) { attrs.delete(k); },
      hasAttribute(k) { return attrs.has(k); },
      addEventListener(t, fn) { if (!listeners.has(t)) listeners.set(t, []); listeners.get(t).push(fn); },
      removeEventListener() {},
      dispatch(t, ev = {}) { for (const fn of (listeners.get(t) || [])) fn({ target: el, preventDefault() {}, ...ev }); },
      querySelector(s) {
        if (s && s.startsWith("#") && !s.includes(" ")) return getEl(s.slice(1));
        if (!sub.has(s)) sub.set(s, makeEl(s));
        return sub.get(s);
      },
      querySelectorAll: () => [],
      closest: () => null, contains: () => false,
      appendChild(c) { c.parentNode = el; el.children.push(c); return c; },
      insertBefore(c) { c.parentNode = el; el.children.push(c); return c; },
      replaceChildren() { el.children = []; },
      append(...cs) { cs.forEach((c) => el.appendChild(c)); },
      focus() {}, blur() {}, click() {}, remove() { el.isConnected = false; },
      getBoundingClientRect: () => ({ top: 60, left: 0, width: _cw, height: _ch, right: _cw, bottom: 60 + _ch }),
    };
    return el;
  }
  const getEl = (id) => {
    const k = String(id || "").replace(/^#/, "");
    if (!byId.has(k)) byId.set(k, makeEl(k));
    return byId.get(k);
  };
  const scroller = getEl("collie-scroller");
  const superThread = getEl("super-thread");
  superThread.parentElement = scroller;
  const superWorking = getEl("super-working");
  superWorking.hidden = true;
  const rootEl = getEl("html");

  const storage = new Map();
  let innerWidthReads = 0;
  const ctx = {
    console, Math, Date, JSON, RegExp, Array, Object, String, Number, Boolean, Set, Map, WeakMap, WeakSet, Promise, Error,
    URL, URLSearchParams, encodeURIComponent, decodeURIComponent, parseInt, parseFloat, isNaN, isFinite,
    setTimeout: () => 1, clearTimeout() {},
    setInterval: () => 1, clearInterval() {},
    requestAnimationFrame(fn) { const id = ++rafSeq; rafQueue.set(id, fn); return id; },
    cancelAnimationFrame(id) { cancelledRAFs.push(id); rafQueue.delete(id); },
    queueMicrotask: (fn) => Promise.resolve().then(fn),
    performance: { now: () => fakeNow },
    innerHeight: 900, devicePixelRatio: 2,
    navigator: { clipboard: { writeText: async () => {} }, userAgent: "Mozilla/5.0" },
    location: { protocol: "http:", host: "127.0.0.1:7788", origin: "http://127.0.0.1:7788", pathname: "/", search: "", hash: "#/collie" },
    history: { replaceState() {}, pushState() {} },
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: (k) => storage.delete(k),
    },
    sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
    addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
    CSS: { escape: (s) => s, supports: () => true },
    HTMLDialogElement: { prototype: { closedBy: "any" } },
    HTMLElement: class {}, Element: class {}, Node: class {},
    Event: class { constructor(t) { this.type = t; } },
    CustomEvent: class { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
    EventSource: class { addEventListener() {} close() {} },
    fetch: async () => ({ ok: true, status: 200, headers: { get: () => "application/json" }, text: async () => "{}", json: async () => ({}) }),
    ResizeObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    document: {
      hidden: false, visibilityState: "visible", activeElement: null, hasFocus: () => true,
      head: getEl("head"), body: getEl("body"), documentElement: rootEl, title: "Collie",
      addEventListener() {}, removeEventListener() {},
      querySelector(sel) {
        if (sel && sel.startsWith("#") && !sel.includes(" ")) return getEl(sel.slice(1));
        return makeEl(sel);
      },
      querySelectorAll: () => [],
      getElementById: (id) => getEl(id),
      createElement: (tag) => makeEl("", tag),
      createTextNode: (s) => ({ textContent: s }),
      createDocumentFragment: () => makeEl(),
    },
  };
  Object.defineProperty(ctx, "innerWidth", {
    get() { innerWidthReads++; return 1440; },
    configurable: true,
  });
  ctx.window = ctx;
  ctx.globalThis = ctx;
  ctx.self = ctx;

  vm.createContext(ctx);
  vm.runInContext(i18nSrc, ctx, { filename: "web/i18n.js" });
  vm.runInContext(cacheSrc, ctx, { filename: "web/cache.js" });
  vm.runInContext(injected, ctx, { filename: label + "/app.js" });

  const flushOneRAF = () => {
    const entries = [...rafQueue.entries()];
    rafQueue.clear();
    for (const [, fn] of entries) fn(fakeNow);
  };

    return {
      T: ctx.__T, scroller, superThread, rootEl, rafQueue, cancelledRAFs, flushOneRAF,
      advanceNow: (ms) => { fakeNow += ms; },
      getScrollerReads: () => ({ ch: scrollerClientHeightReads, sh: scrollerScrollHeightReads }),
      resetScrollerReads: () => { scrollerClientHeightReads = 0; scrollerScrollHeightReads = 0; },
    };
}

function testBundle(label, appSrc) {
  const env = bootRuntime(label, appSrc);
  const { T, scroller, superThread, rootEl } = env;
  T.setBooted(true);
  T.setView("collie");

  // --- P1-A: Deferred rAF rich layout sync + stale cancellation + superRAF ordering ---
  {
    const order = [];
    const richCalls = [];
    const origRich = T.hookSyncRich((box, sc, preferTail, onlyNodes) => {
      order.push("richSync");
      richCalls.push({ box, sc, preferTail, onlyNodes, root: T.getSuperDomGen() });
    });
    const origSuperRAF = T.hookScheduleSuperRAF((cb) => {
      return origSuperRAF(() => {
        order.push("superRAF");
        cb();
      });
    });

    const entries = [
      { id: "e1", role: "user", text: "Topic A Q1", topic: "Topic A", at: "2026-12-24T10:00:00Z" },
      { id: "e2", role: "collie", text: "Topic A A1", topic: "Topic A", re: { entry: "e1" }, at: "2026-12-24T10:01:00Z" },
      { id: "e3", role: "user", text: "Topic B Q1", topic: "Topic B", at: "2026-12-24T10:02:00Z" },
      { id: "e4", role: "collie", text: "Topic B A1", topic: "Topic B", re: { entry: "e3" }, at: "2026-12-24T10:03:00Z" },
    ];
    T.setSup({
      chat_revision: 10,
      entries,
      topics: [
        { root_id: "e1", latest_id: "e2", latest_role: "collie", topic: "Topic A", title: "Topic A", total_count: 2, entry_ids: ["e1", "e2"] },
        { root_id: "e3", latest_id: "e4", latest_role: "collie", topic: "Topic B", title: "Topic B", total_count: 2, entry_ids: ["e3", "e4"] },
      ],
    });
    const info = T.computeReplyThreads(T.allKnownEntries());

    // Enter Topic A -> must NOT call syncVisibleRichLayoutInSuperThread synchronously!
    env.cancelledRAFs.length = 0;
    T.commitTopicFilter("e1", "", "e2", { defaultBottom: true }, info, null);
    assert.equal(richCalls.length, 0, label + ": P1 topic switch must defer syncVisibleRichLayoutInSuperThread to next rAF");

    // Rapid switch to Topic B BEFORE rAF fires -> must cancel Topic A's stale rAF!
    const prevCancelled = env.cancelledRAFs.length;
    T.commitTopicFilter("e3", "", "e4", { defaultBottom: true }, info, "e1");
    assert.equal(richCalls.length, 0, label + ": P1 second rapid topic switch still defers rich sync");
    assert.ok(env.cancelledRAFs.length > prevCancelled, label + ": P1 switching away must cancel previous rich-layout rAF");

    // Flush rAF -> executes ONCE for Topic B, and AFTER superRAF!
    env.flushOneRAF();
    assert.equal(richCalls.length, 1, label + ": P1 flushing rAF runs rich sync exactly once for latest topic");
    const superIdx = order.indexOf("superRAF");
    const richIdx = order.indexOf("richSync");
    assert.ok(superIdx >= 0 && richIdx > superIdx, label + ": P1 superRAF must run before deferred richSync to avoid same-frame read-after-write");

    // Schedule another deferred rich sync, then leave via setCollieParked(true) -> must cancel without executing!
    richCalls.length = 0;
    T.commitTopicFilter("e1", "", "e2", { defaultBottom: true }, info, "e3");
    assert.equal(richCalls.length, 0);
    T.setCollieParked(true);
    env.flushOneRAF();
    assert.equal(richCalls.length, 0, label + ": P1 setCollieParked(true) must cancel pending rich-layout rAF");

    T.setCollieParked(false);
    T.hookSyncRich(origRich);
    T.hookScheduleSuperRAF(origSuperRAF);
  }

  // --- P1-B: Strict 2-phase batch read-then-write in syncCodeHeightFolds & syncVisibleRichLayoutInSuperThread ---
  {
    const ops = [];
    const makeTrackedClassList = (tag) => {
      const s = new Set();
      return {
        add(...cs) { ops.push("W:" + tag); cs.forEach((c) => c && s.add(c)); },
        remove(...cs) { ops.push("W:" + tag); cs.forEach((c) => s.delete(c)); },
        toggle(c, f) { ops.push("W:" + tag); const on = f === undefined ? !s.has(c) : !!f; if (on) s.add(c); else s.delete(c); return on; },
        contains(c) { return s.has(c); },
      };
    };
    const makeTrackedCodeBlock = (h) => {
      const attrs = new Map([["data-code-block", ""]]);
      const body = {
        get scrollHeight() { ops.push("R:code"); return h; },
        get clientWidth() { ops.push("R:code"); return 360; },
      };
      const surface = {
        appendChild() { ops.push("W:code"); },
      };
      const block = {
        nodeType: 1, isConnected: true, dataset: {},
        classList: makeTrackedClassList("code"),
        hasAttribute: (k) => attrs.has(k),
        getAttribute: (k) => attrs.get(k) ?? null,
        setAttribute: (k, v) => { ops.push("W:code"); attrs.set(k, String(v)); },
        removeAttribute: (k) => { ops.push("W:code"); attrs.delete(k); },
        querySelector: (sel) => sel === ".md-code-body" ? body : sel === ".md-code-surface" ? surface : null,
        closest: () => null,
      };
      return block;
    };
    const b1 = makeTrackedCodeBlock(520);
    const b2 = makeTrackedCodeBlock(480);
    const b3 = makeTrackedCodeBlock(120);
    const b4 = makeTrackedCodeBlock(610);
    T.syncCodeHeightFolds([b1, b2, b3, b4], { skipScrollPin: true });
    const lastRead = ops.findLastIndex((x) => x.startsWith("R:"));
    const firstWrite = ops.findIndex((x) => x.startsWith("W:"));
    assert.ok(lastRead >= 0 && firstWrite > lastRead, label + ": P1 syncCodeHeightFolds must batch ALL geometric reads before ANY style/class write (ops=" + ops.join(",") + ")");
    assert.equal(b1.classList.contains("is-height-fold"), true, label + ": tall block 1 folded");
    assert.equal(b3.classList.contains("is-height-fold"), false, label + ": short block 3 not folded");

    // Combined code blocks + galleries inside syncVisibleRichLayoutInSuperThread: ALL code+gallery reads before ALL writes!
    ops.length = 0;
    const cbA = makeTrackedCodeBlock(540);
    const cbB = makeTrackedCodeBlock(490);
    const makeTrackedGal = (w) => {
      const makeTile = (ar) => ({
        dataset: { img: "p-" + ar },
        style: { setProperty() { ops.push("W:gal"); } },
        classList: makeTrackedClassList("gal"),
        hasAttribute: () => false,
        removeAttribute: () => { ops.push("W:gal"); },
        setAttribute: () => { ops.push("W:gal"); },
        querySelector: () => ({ naturalWidth: 320, naturalHeight: 200 }),
      });
      const tiles = [makeTile(1), makeTile(2)];
      const gal = {
        nodeType: 1, isConnected: true, hidden: false,
        dataset: { justified: "1", galKind: "file", galW: "0", galLayout: "" },
        classList: makeTrackedClassList("gal"),
        children: [],
        get clientWidth() { ops.push("R:gal"); return w; },
        closest: () => null,
        querySelector: () => null,
        querySelectorAll: (sel) => sel === ".gal-tile" ? tiles : [],
        appendChild() { ops.push("W:gal"); },
        insertBefore() { ops.push("W:gal"); },
      };
      return gal;
    };
    const gal1 = makeTrackedGal(680);
    const gal2 = makeTrackedGal(680);
    const fakeRow = {
      nodeType: 1, isConnected: true,
      querySelectorAll(sel) {
        if (sel === "[data-code-block]") return [cbA, cbB];
        if (sel === '[data-justified="1"]') return [gal1, gal2];
        return [];
      },
    };
    const fakeBox = { children: [fakeRow] };
    const fakeSc = { clientHeight: 700 };
    T.syncVisibleRichLayoutInSuperThread(fakeBox, fakeSc, true, null);
    const lastReadAll = ops.findLastIndex((x) => x.startsWith("R:"));
    const firstWriteAll = ops.findIndex((x) => x.startsWith("W:"));
    assert.ok(lastReadAll >= 0 && firstWriteAll > lastReadAll, label + ": P1 syncVisibleRichLayoutInSuperThread must batch ALL code+gallery reads before ANY writes (ops=" + ops.join(",") + ")");
  }

  // --- P3-A: superJumpScrollRAF skips during is-theme-switching and _inUnparkSuperRows, then settles once ---
  {
    const jumpCalls = [];
    const origJump = T.hookUpdateJump((o) => { jumpCalls.push(o || {}); });
    T.setView("collie");

    // 1) During is-theme-switching: scroll events perform ZERO layout reads and ZERO updateSuperJump writes.
    rootEl.classList.add("is-theme-switching");
    env.resetScrollerReads();
    scroller.dispatch("scroll");
    scroller.dispatch("scroll");
    env.flushOneRAF();
    assert.equal(env.getScrollerReads().sh, 0, label + ": P3 scroll during is-theme-switching must skip scrollHeight reads");
    assert.equal(jumpCalls.length, 0, label + ": P3 scroll during is-theme-switching must skip updateSuperJump");

    // Leaving is-theme-switching + calling settlement aligns #super-jump once via rAF.
    rootEl.classList.remove("is-theme-switching");
    T.flushSuperJumpAfterThemeOrUnpark();
    assert.equal(jumpCalls.length, 0, label + ": P3 settlement schedules cleanly on rAF");
    env.flushOneRAF();
    assert.equal(jumpCalls.length, 1, label + ": P3 single settlement aligns #super-jump once after theme switch");
    assert.equal(jumpCalls[0].dist, scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight, label + ": P3 settled dist matches scroller geometry");

    // 2) Pre-scheduled superJumpScrollRAF whose rAF runs while _inUnparkSuperRows === true must skip & settle cleanly once unpark finishes.
    env.advanceNow(5000);
    scroller.scrollTop = 400;
    jumpCalls.length = 0;
    env.resetScrollerReads();
    scroller.dispatch("scroll"); // schedules superJumpScrollRAF while idle
    assert.ok(env.rafQueue.size > 0, label + ": P3 user scroll must schedule superJumpScrollRAF");
    T.setInUnpark(true);
    env.resetScrollerReads();
    env.flushOneRAF(); // rAF callback sees _inUnparkSuperRows === true -> skips!
    assert.equal(env.getScrollerReads().sh, 0, label + ": P3 superJumpScrollRAF run() during _inUnparkSuperRows must skip scrollHeight read");
    assert.equal(jumpCalls.length, 0, label + ": P3 superJumpScrollRAF run() during _inUnparkSuperRows must skip updateSuperJump");

    T.setInUnpark(false);
    T.flushSuperJumpAfterThemeOrUnpark();
    env.flushOneRAF();
    assert.equal(jumpCalls.length, 1, label + ": P3 single settlement aligns #super-jump once after unpark completes");
    assert.equal(jumpCalls[0].dist, scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight, label + ": P3 unpark settled dist matches scroller geometry");

    T.hookUpdateJump(origJump);
  }

  // --- P3-B: static contract for tightBuf + bounded idle unpark chunk <= 3 ---
  assert.ok(appSrc.includes("tightBuf: true"), label + ": P3 theme-switch parking uses tightBuf");
  assert.ok(appSrc.includes("_parkedSuperRows.splice(0, 3)"), label + ": P3 idle unpark batch size capped at 3");
}

testBundle("web/app.js", webSrc);
testBundle("docs/demo/app.js", demoSrc);
console.log("ALL_PERF_P1P3_1224_TESTS_OK");
`

	out, err := runNodeScript(t, "", script, webJSPath, demoJSPath, i18nPath, cachePath)
	if err != nil {
		t.Fatalf("P1/P3 regression test failed: %v\n%s", err, string(out))
	}
	t.Log(string(out))
}
