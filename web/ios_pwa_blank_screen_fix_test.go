package web

import (
	"os"
	"path/filepath"
	"testing"
)

// TestIOSPWABlankScreenThreePartFix verifies the three-part root-cause fix for
// iOS Safari Standalone PWA blank screen on background/resume:
//  1. Boot watchdog lifecycle (5s script-load -> 15s mount extend, cancelled only
//     when #app/#login/#boot-offline becomes visible), 12s /api/super & /api/state
//     timeouts in boot() and silentRevalidateOnResume(), boot() single-flight lock,
//     top-level try/catch without swallowing /api/super errors, global error /
//     unhandledrejection fallback strictly gated on #app && #login both hidden,
//     and !booted resume recovery via visibilitychange / pageshow / focus.
//  2. setVH() visH <= 0 early-return guard plus zero-height self-heal in
//     forceResetStuckViewport() and touchend.
//  3. iOS WebKit content-visibility exclusions: supportsCvHiddenParking()
//     returns false on iOS WebKit, plus @supports (-webkit-touch-callout: none)
//     overrides in 01-conversation-composer.css and 03-responsive-views-pickers.css,
//     while preserving forbidden-touch invariants (.app translate3d, manifest
//     start_url, apple-mobile-web-app-capable).
func TestIOSPWABlankScreenThreePartFix(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	appJSPath := filepath.Join(tmpDir, "app.js")
	if err := os.WriteFile(appJSPath, AppJS(), 0o600); err != nil {
		t.Fatalf("write app.js: %v", err)
	}
	appCSSPath := filepath.Join(tmpDir, "app.css")
	if err := os.WriteFile(appCSSPath, AppCSS(), 0o600); err != nil {
		t.Fatalf("write app.css: %v", err)
	}

	script := `
"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const appSrc = fs.readFileSync(process.argv[1], "utf8");
const cssSrc = fs.readFileSync(process.argv[2], "utf8");
const htmlSrc = fs.readFileSync(path.join(process.cwd(), "index.html"), "utf8");
const manifestSrc = fs.readFileSync(path.join(process.cwd(), "manifest.webmanifest"), "utf8");
const i18nSrc = fs.readFileSync(path.join(process.cwd(), "i18n.js"), "utf8");
const cacheSrc = fs.readFileSync(path.join(process.cwd(), "cache.js"), "utf8");
const demoAppSrc = fs.readFileSync(path.join(process.cwd(), "..", "docs", "demo", "app.js"), "utf8");
const demoCssSrc = fs.readFileSync(path.join(process.cwd(), "..", "docs", "demo", "app.css"), "utf8");
const demoHtmlSrc = fs.readFileSync(path.join(process.cwd(), "..", "docs", "demo", "index.html"), "utf8");

// ── A. Static CSS, HTML, manifest, and docs/demo parity checks ──
for (const [label, css] of [["web/app.css", cssSrc], ["docs/demo/app.css", demoCssSrc]]) {
  assert.ok(
    css.includes("@supports (content-visibility: hidden) {\n  #super-thread > .is-layout-parked {\n    content-visibility: hidden;\n  }\n}"),
    label + ": preserves base #super-thread > .is-layout-parked rule"
  );
  assert.ok(
    css.includes("@supports (-webkit-touch-callout: none) {\n  #super-thread > .is-layout-parked {\n    content-visibility: visible;\n  }\n}"),
    label + ": overrides #super-thread > .is-layout-parked on iOS WebKit"
  );
  assert.match(
    css,
    /@supports \(-webkit-touch-callout: none\) \{\s*\.mem-done-blist > \.mem-fold,\s*\.mem-done-blist > \.mem-task-row,\s*\.mem-defer-card > \.mem-fold:not\(\[open\]\),\s*\.tm-ended-list > \.tm-row \{\s*content-visibility: visible;/,
    label + ": overrides archived list content-visibility: auto on iOS WebKit"
  );
  // Forbidden-touch invariant: .app narrow touch translate3d must stay intact.
  assert.ok(
    css.includes("@media (max-width: 760px) and (pointer: coarse) {\n  .app { position: fixed; top: 0; left: 0; right: 0; transform: translate3d(0, var(--vtop, 0px), 0); }"),
    label + ": preserves mobile keyboard translate3d compositing"
  );
}
for (const [label, html] of [["web/index.html", htmlSrc], ["docs/demo/index.html", demoHtmlSrc]]) {
  assert.ok(html.includes('<meta name="apple-mobile-web-app-capable" content="yes">'), label + ": preserves apple-mobile-web-app-capable");
  assert.ok(html.includes("TIMEOUT_MS = 5000") && html.includes("MOUNT_TIMEOUT_MS = 15000"), label + ": watchdog uses 5s load + 15s mount timeout");
  assert.ok(html.includes('rootVisible("boot-offline")'), label + ": watchdog treats #boot-offline as visible root");
}
assert.equal(JSON.parse(manifestSrc).start_url, "/", "manifest start_url stays '/'");
assert.ok(demoAppSrc.includes("window.__collieBootWatchdog?.extend?.(15000)"), "docs/demo/app.js synced with deferred watchdog");
assert.ok(demoAppSrc.includes("!isIOSWebKit()"), "docs/demo/app.js synced with iOS WebKit parking exclusion");

// ── B. Real inline index.html watchdog behavior (5s load -> 15s extend -> cancel removes DOM) ──
{
  const wdMatch = htmlSrc.match(/<script>\s*(\(function \(\) \{\s*"use strict";\s*var TIMEOUT_MS = 5000;[\s\S]*?\}\)\(\);)\s*<\/script>/);
  assert.ok(wdMatch, "found inline watchdog script in web/index.html");
  let now = 0, seq = 1;
  const timers = new Map();
  const byId = new Map();
  const makeNode = (id = "", hidden = false) => {
    const classes = new Set();
    const n = {
      id,
      parentNode: null,
      children: [],
      _hidden: hidden,
      get hidden() { return this._hidden; },
      set hidden(v) { this._hidden = !!v; },
      hasAttribute: (k) => (k === "hidden" ? n._hidden : false),
      setAttribute() {},
      classList: { add: (c) => classes.add(c), contains: (c) => classes.has(c) },
      querySelector: () => ({ addEventListener() {} }),
      appendChild(c) { c.parentNode = n; n.children.push(c); if (c.id) byId.set(c.id, c); return c; },
      removeChild(c) { n.children = n.children.filter((x) => x !== c); c.parentNode = null; if (c.id) byId.delete(c.id); return c; },
    };
    if (id) byId.set(id, n);
    return n;
  };
  const body = makeNode("body", false);
  makeNode("app", true);
  makeNode("login", true);
  const wCtx = {
    navigator: { language: "zh-CN", languages: ["zh-CN"] },
    location: { reload() {}, href: "https://hub.example.com/" },
    document: {
      documentElement: { dataset: { lang: "zh" } },
      body,
      getElementById: (id) => byId.get(id) || null,
      createElement: () => makeNode("", false),
    },
    getComputedStyle: () => ({ display: "block" }),
    setTimeout: (fn, ms) => { const id = seq++; timers.set(id, { id, fn, due: now + ms }); return id; },
    clearTimeout: (id) => { timers.delete(id); },
  };
  wCtx.window = wCtx;
  vm.runInNewContext(wdMatch[1], wCtx, { filename: "web/index.html#watchdog" });
  const advance = (ms) => {
    const target = now + ms;
    while (true) {
      let next = null;
      for (const t of timers.values()) {
        if (t.due <= target && (!next || t.due < next.due)) next = t;
      }
      if (!next) break;
      timers.delete(next.id);
      now = next.due;
      next.fn();
    }
    now = target;
  };

  // Extending at t=1000ms defers watchdog past 5000ms up to t=16000ms
  advance(1000);
  wCtx.__collieBootWatchdog.extend(15000);
  advance(5000); // t=6000ms
  assert.equal(byId.has("boot-watchdog"), false, "extended watchdog must not fire at 5s");
  advance(10000); // t=16000ms
  assert.equal(byId.has("boot-watchdog"), true, "extended watchdog fires after 15s if roots still hidden");

  // cancel() cleans up an already-shown #boot-watchdog node
  wCtx.__collieBootWatchdog.cancel();
  assert.equal(byId.has("boot-watchdog"), false, "cancel() removes #boot-watchdog if already shown");

  // fire() is a no-op when #boot-offline is visible
  makeNode("boot-offline", false);
  wCtx.__collieBootWatchdog.fire();
  assert.equal(byId.has("boot-watchdog"), false, "fire() skips when #boot-offline is visible");
}

function mkJSON(status, body, extraHeaders = {}) {
  const hdrs = new Map([["content-type", "application/json"]]);
  for (const [k, v] of Object.entries(extraHeaders)) hdrs.set(k.toLowerCase(), v);
  return {
    ok: status >= 200 && status < 300,
    status,
    statusText: status === 200 ? "OK" : "ERR",
    headers: { get: (k) => (hdrs.has(String(k).toLowerCase()) ? hdrs.get(String(k).toLowerCase()) : null) },
    text: async () => JSON.stringify(body),
    json: async () => body,
    clone() { return mkJSON(status, body, extraHeaders); },
  };
}

function createHarness(opts = {}) {
  const storage = new Map();
  const sessStorage = new Map();
  const elements = new Map();
  const docListeners = new Map();
  const winListeners = new Map();
  const timers = new Map();
  const wdLog = [];
  const reloadCalls = [];
  let timerSeq = 1;
  let nowMs = 1796200000000;
  let docHidden = !!opts.hidden;
  let fetchHandler = async (u) => defaultAppAPI(u);

  function defaultAppAPI(u) {
    if (u === "/api/session") return mkJSON(200, { ok: true });
    if (u === "/api/super") return mkJSON(200, { router: { status: "idle" }, entries: [], workers: [], pending: [], pinned: [] });
    if (u === "/api/state") return mkJSON(200, { ok: true, agents: [], shells: [], machines: [] });
    if (u === "/api/hubs") return mkJSON(200, { hubs: [] });
    if (u === "/api/external" || u === "/api/history") return mkJSON(200, { sessions: [] });
    return mkJSON(200, { ok: true });
  }

  function makeEl(id, tag = "DIV") {
    const attrs = new Map(), listeners = new Map(), classes = new Set(), styles = new Map();
    let _height = "";
    const el = {
      id, tagName: tag, localName: tag.toLowerCase(), nodeType: 1,
      hidden: id === "#login" || id === "#app" || id === "#login-tip",
      value: "", textContent: "", innerHTML: "", disabled: false, open: false,
      className: "", title: "", scrollTop: 0, scrollHeight: 400, clientHeight: 400,
      offsetParent: {}, isConnected: true, parentNode: null, parentElement: null,
      dataset: {}, children: [],
      style: {
        containIntrinsicBlockSize: "",
        get height() { return _height; },
        set height(v) { _height = String(v); },
        setProperty(k, v) { styles.set(k, String(v)); },
        getPropertyValue(k) { return styles.get(k) || ""; },
        removeProperty(k) { styles.delete(k); },
      },
      classList: {
        add: (...cs) => cs.forEach((c) => classes.add(c)),
        remove: (...cs) => cs.forEach((c) => classes.delete(c)),
        toggle: (c, f) => (f === undefined ? (classes.has(c) ? (classes.delete(c), false) : (classes.add(c), true)) : (f ? classes.add(c) : classes.delete(c), !!f)),
        contains: (c) => classes.has(c),
      },
      setAttribute(k, v) { attrs.set(k, String(v)); },
      getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
      removeAttribute(k) { attrs.delete(k); },
      hasAttribute(k) { return attrs.has(k); },
      addEventListener(type, fn) { (listeners.get(type) || listeners.set(type, []).get(type)).push(fn); },
      removeEventListener(type, fn) {
        const arr = listeners.get(type);
        if (!arr) return;
        const idx = arr.indexOf(fn);
        if (idx >= 0) arr.splice(idx, 1);
      },
      querySelector(sel) {
        if (sel.startsWith("#")) return getEl(sel);
        return getEl(id + ":" + sel);
      },
      querySelectorAll: () => [],
      append(...nodes) {
        for (const n of nodes) {
          if (!n) continue;
          n.parentNode = el; n.parentElement = el;
          el.children.push(n);
          if (n.id) elements.set("#" + n.id, n);
        }
      },
      appendChild(n) { el.append(n); return n; },
      removeChild(n) { el.children = el.children.filter((c) => c !== n); return n; },
      replaceChildren(...nodes) { el.children = []; el.append(...nodes); },
      remove() {
        if (el.id) elements.delete("#" + el.id);
        if (!el.parentNode) return;
        el.parentNode.children = el.parentNode.children.filter((c) => c !== el);
        el.parentNode = null; el.parentElement = null;
      },
      focus() {}, blur() {},
      click() { for (const fn of [...(listeners.get("click") || [])]) fn({ preventDefault() {}, stopPropagation() {} }); },
      scrollIntoView() {},
      getBoundingClientRect: () => ({ top: 0, bottom: 40, left: 0, right: 390, width: 390, height: 40 }),
      closest: () => null,
      contains: (o) => o === el,
    };
    return el;
  }
  function getEl(sel) {
    if (!elements.has(sel)) {
      const el = makeEl(sel);
      el.parentElement = makeEl(sel + ":parent");
      elements.set(sel, el);
    }
    return elements.get(sel);
  }
  const toastsEl = getEl("#toasts");
  toastsEl.id = "toasts";

  class FakeDate extends Date {
    constructor(...args) { if (args.length === 0) super(nowMs); else super(...args); }
    static now() { return nowMs; }
  }
  const doc = {
    get hidden() { return docHidden; },
    documentElement: makeEl("html", "HTML"),
    body: makeEl("body", "BODY"),
    activeElement: null,
    querySelector: (s) => (s === "dialog[open]" ? null : getEl(s)),
    querySelectorAll: () => [],
    getElementById: (id) => (elements.has("#" + id) ? elements.get("#" + id) : null),
    createElement: (tag) => makeEl("", tag.toUpperCase()),
    addEventListener(type, fn) { (docListeners.get(type) || docListeners.set(type, []).get(type)).push(fn); },
    removeEventListener() {},
    hasFocus: () => !docHidden,
    dispatchDoc(type, ev = {}) { for (const fn of [...(docListeners.get(type) || [])]) fn({ type, ...ev }); },
  };
  doc.body.append(toastsEl);
  doc.activeElement = doc.body;

  const initW = opts.width ?? 390;
  const initH = opts.height ?? 844;
  const fakeVV = { width: initW, height: initH, offsetTop: 0, scale: 1, addEventListener() {} };
  const FakeAbortSignal = { prototype: AbortSignal.prototype };
  const ua = opts.userAgent || "Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148";
  const platform = opts.platform || "iPhone";
  const maxTouchPoints = opts.maxTouchPoints ?? 5;

  const ctx = {
    console, Math, JSON, Set, Map, WeakMap, WeakSet, RegExp, Error, TypeError, SyntaxError, Promise,
    Date: FakeDate, URL, URLSearchParams, Object, Array, Number, String, Boolean, Blob, Uint8Array,
    TextEncoder, TextDecoder, atob, btoa, AbortController, AbortSignal: FakeAbortSignal, DOMException,
    encodeURIComponent, decodeURIComponent,
    setTimeout: (fn, ms = 0) => {
      const id = timerSeq++;
      timers.set(id, { id, fn, ms: Number(ms) || 0, due: nowMs + (Number(ms) || 0) });
      return id;
    },
    clearTimeout: (id) => { timers.delete(id); },
    setInterval: () => 0, clearInterval() {},
    queueMicrotask,
    requestAnimationFrame: (fn) => { fn(nowMs); return 1; },
    cancelAnimationFrame() {},
    document: doc,
    location: {
      hash: "#/collie", origin: "https://hub.example.com", host: "hub.example.com", hostname: "hub.example.com",
      protocol: "https:", href: "https://hub.example.com/#/collie", pathname: "/", search: "",
      reload() { reloadCalls.push(nowMs); },
    },
    history: { state: null, pushState() {}, replaceState() {}, back() {} },
    navigator: {
      platform, userAgent: ua, maxTouchPoints,
      standalone: opts.standalone !== false,
      language: "zh-CN", languages: ["zh-CN"], onLine: true,
    },
    isSecureContext: true, innerWidth: initW, innerHeight: initH, scrollY: 0, scrollX: 0,
    visualViewport: fakeVV,
    CSS: { escape: (s) => String(s), supports: () => true },
    HTMLDialogElement: { prototype: {} }, HTMLElement: { prototype: {} },
    crypto: { randomUUID: () => "blank-fix-uuid" },
    performance: { now: () => nowMs },
    Event: class Event { constructor(t) { this.type = t; } },
    CustomEvent: class CustomEvent { constructor(t, d) { this.type = t; this.detail = d && d.detail; } },
    ResizeObserver: class { observe() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
    EventSource: class { constructor() { this.readyState = 1; } addEventListener() {} close() { this.readyState = 2; } },
    Notification: class { static permission = "default"; static async requestPermission() { return "default"; } },
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: (k) => storage.delete(k),
      get length() { return storage.size; },
      key: (i) => [...storage.keys()][i] ?? null,
    },
    sessionStorage: {
      getItem: (k) => (sessStorage.has(k) ? sessStorage.get(k) : null),
      setItem: (k, v) => sessStorage.set(k, String(v)),
      removeItem: (k) => sessStorage.delete(k),
    },
    matchMedia: (q) => ({
      matches: (String(q).includes("max-width: 760px") && ctx.innerWidth <= 760)
        || (String(q).includes("max-width: 1000px") && ctx.innerWidth <= 1000)
        || (String(q).includes("pointer: coarse") && maxTouchPoints > 0)
        || (String(q).includes("hover: none") && maxTouchPoints > 0)
        || (String(q).includes("display-mode: standalone") && !!ctx.navigator.standalone),
      addEventListener() {}, removeEventListener() {},
    }),
    getComputedStyle: () => ({ getPropertyValue: () => "" }),
    getSelection: () => ({ isCollapsed: true, toString: () => "" }),
    addEventListener(type, fn) { (winListeners.get(type) || winListeners.set(type, []).get(type)).push(fn); },
    removeEventListener() {},
    dispatchEvent(ev) { for (const fn of [...(winListeners.get(ev.type) || [])]) fn(ev); },
    fetch: (url, init) => fetchHandler(String(url), init || {}),
    __collieBootWatchdog: {
      extend(ms) { wdLog.push("extend:" + ms); },
      cancel() { wdLog.push("cancel"); },
      fire() { wdLog.push("fire"); },
    },
  };
  ctx.window = ctx; ctx.globalThis = ctx;
  ctx.URL.createObjectURL = () => "blob:mock";
  ctx.URL.revokeObjectURL = () => {};

  vm.runInNewContext(i18nSrc, ctx, { filename: "web/i18n.js" });
  vm.runInNewContext(cacheSrc, ctx, { filename: "web/cache.js" });

  let src = appSrc;
  if (opts.patchApp) src = opts.patchApp(src);
  const marker = "  boot();\n})();";
  const expose = [
    "  globalThis.__T = {",
    "    boot, showLogin, silentRevalidateOnResume, setVH, forceResetStuckViewport,",
    "    supportsCvHiddenParking, isIOSWebKit, parkOffscreenSuperRows, authBackup,",
    "    getState: () => ({ booted, liveSuperSynced, offlineBootPending, bootInFlight: !!bootInFlight, resumeRevalidateInFlight: !!resumeRevalidateInFlight, lastVH, lastVHNum, lastKI, lastKT }),",
    "    setBooted: (v) => { booted = !!v; },",
    "    setLiveSuperSynced: (v) => { liveSuperSynced = !!v; },",
    "    setLastVHZero: () => { lastVH = '0px'; lastVHNum = 0; },",
    "  };",
    "})();",
  ].join("\n");
  assert.ok(src.includes(marker), "boot marker present");
  vm.runInNewContext(src.replace(marker, expose), ctx, { filename: "web/app.js" });

  async function flushMicrotasks(rounds = 8) {
    for (let i = 0; i < rounds; i++) await new Promise((r) => setImmediate(r));
  }
  async function advanceMs(ms) {
    const target = nowMs + ms;
    while (true) {
      await flushMicrotasks();
      let next = null;
      for (const t of timers.values()) {
        if (t.due <= target && (!next || t.due < next.due || (t.due === next.due && t.id < next.id))) next = t;
      }
      if (!next) break;
      timers.delete(next.id);
      nowMs = Math.max(nowMs, next.due);
      await next.fn();
    }
    nowMs = target;
    await flushMicrotasks();
  }

  return {
    ctx, T: ctx.__T, getEl, wdLog, reloadCalls, fakeVV, defaultAppAPI,
    setHidden(v) { docHidden = !!v; },
    dispatchDoc: (t, e) => doc.dispatchDoc(t, e),
    dispatchWin: (t, e = {}) => { for (const fn of [...(winListeners.get(t) || [])]) fn({ type: t, ...e }); },
    setFetch(fn) { fetchHandler = fn; },
    advanceMs, flushMicrotasks,
  };
}

(async () => {
  // ── 1. Deferred watchdog cancel: app.js calls extend(15000) on load and only cancels when #app/#login/#boot-offline becomes visible ──
  {
    const h = createHarness();
    assert.deepEqual(h.wdLog, ["extend:15000"], "app.js extends watchdog on execution without premature cancel");
    await h.T.boot();
    assert.equal(h.getEl("#app").hidden, false);
    assert.deepEqual(h.wdLog, ["extend:15000", "cancel"], "watchdog cancelled only after #app becomes visible");

    const hLogin = createHarness();
    assert.deepEqual(hLogin.wdLog, ["extend:15000"]);
    hLogin.T.showLogin();
    assert.equal(hLogin.getEl("#login").hidden, false);
    assert.deepEqual(hLogin.wdLog, ["extend:15000", "cancel"], "watchdog cancelled when #login becomes visible");
  }

  // ── 2. boot() /api/super 12s timeout (not swallowed!) + single-flight lock + recovery ──
  {
    const h = createHarness();
    let sessionCalls = 0, superCalls = 0, superUp = false;
    let sawSuperSignal = false, sawStateSignal = false;
    h.setFetch((u, init) => {
      if (u === "/api/session") { sessionCalls++; return Promise.resolve(mkJSON(200, { ok: true })); }
      if (u === "/api/super" && !superUp) {
        superCalls++;
        sawSuperSignal = !!init.signal;
        return new Promise((_res, rej) => {
          init.signal.addEventListener("abort", () => rej(init.signal.reason || new DOMException("Timed out", "TimeoutError")), { once: true });
        });
      }
      if (u === "/api/state" && !superUp) {
        sawStateSignal = !!init.signal;
        return new Promise((_res, rej) => {
          init.signal.addEventListener("abort", () => rej(init.signal.reason || new DOMException("Timed out", "TimeoutError")), { once: true });
        });
      }
      return Promise.resolve(h.defaultAppAPI(u));
    });

    // Fire 3 concurrent boot() calls -> deduplicated via bootInFlight single-flight lock
    const p1 = h.T.boot();
    const p2 = h.T.boot();
    const p3 = h.T.boot();
    await h.flushMicrotasks();
    assert.equal(sessionCalls, 1, "boot() single-flight lock deduplicates concurrent calls");
    assert.equal(superCalls, 1);
    assert.equal(sawSuperSignal, true, "boot() passes timeout AbortSignal to /api/super");
    assert.equal(sawStateSignal, true, "boot() passes timeout AbortSignal to /api/state");
    assert.equal(h.T.getState().bootInFlight, true);
    assert.deepEqual(h.wdLog, ["extend:15000"], "watchdog stays armed while /api/super is still pending");

    // At 11.9s still waiting; at 12.0s /api/super aborts -> enters #boot-offline instead of mounting fake empty #app!
    await h.advanceMs(11900);
    assert.equal(h.T.getState().bootInFlight, true);
    await h.advanceMs(100);
    await Promise.all([p1, p2, p3]);
    assert.equal(h.T.getState().bootInFlight, false, "bootInFlight released after timeout");
    assert.equal(h.T.getState().booted, false, "timed-out /api/super must NOT mark booted=true");
    assert.equal(h.T.getState().offlineBootPending, true, "timed-out /api/super enters offlineBootPending");
    assert.equal(h.getEl("#app").hidden, true, "timed-out /api/super must NOT unhide empty #app");
    assert.equal(h.getEl("#boot-offline").hidden, false, "timed-out /api/super surfaces #boot-offline recovery UI");
    assert.deepEqual(h.wdLog, ["extend:15000", "cancel"], "showing #boot-offline cancels watchdog");

    // Once /api/super recovers, scheduled retry boots cleanly into #app
    superUp = true;
    await h.advanceMs(2500);
    assert.equal(h.getEl("#app").hidden, false, "scheduled retry recovers cleanly into #app");
    assert.equal(h.T.getState().booted, true);
  }

  // ── 3. silentRevalidateOnResume() 12s timeout releases resumeRevalidateInFlight lock ──
  {
    const h = createHarness();
    await h.T.boot();
    let sawSupSig = false, sawStSig = false;
    h.setFetch((u, init) => {
      if (u === "/api/super" || u === "/api/state") {
        if (u === "/api/super") sawSupSig = !!init.signal;
        if (u === "/api/state") sawStSig = !!init.signal;
        return new Promise((_res, rej) => {
          init.signal.addEventListener("abort", () => rej(init.signal.reason || new DOMException("Timed out", "TimeoutError")), { once: true });
        });
      }
      return Promise.resolve(h.defaultAppAPI(u));
    });
    const revP = h.T.silentRevalidateOnResume("visible");
    await h.flushMicrotasks();
    assert.equal(sawSupSig, true, "silentRevalidateOnResume passes timeout AbortSignal to /api/super");
    assert.equal(sawStSig, true, "silentRevalidateOnResume passes timeout AbortSignal to /api/state");
    assert.equal(h.T.getState().resumeRevalidateInFlight, true);
    await h.advanceMs(12000);
    await revP;
    assert.equal(h.T.getState().resumeRevalidateInFlight, false, "12s timeout releases resumeRevalidateInFlight single-flight lock");
  }

  // ── 4. boot() top-level try/catch handles normSup()/route()/applyLiveSuper() throws cleanly ──
  {
    // 4a. route() throws on cold start -> re-hides #app and surfaces #boot-offline with reload CTA
    const hRouteErr = createHarness({
      patchApp: (s) => s.replace("function route() {", "function route() { if (!globalThis.__allowRoute) throw new Error('route exploded');"),
    });
    await hRouteErr.T.boot();
    assert.equal(hRouteErr.T.getState().booted, false);
    assert.equal(hRouteErr.getEl("#app").hidden, true, "route() throw re-hides half-mounted #app");
    assert.equal(hRouteErr.getEl("#boot-offline").hidden, false, "route() throw surfaces #boot-offline recovery UI");
    assert.equal(hRouteErr.getEl("#boot-offline-retry").textContent, "立即刷新");
    assert.deepEqual(hRouteErr.wdLog, ["extend:15000", "cancel"]);

    // 4b. normSup() throws on corrupt cached snapshot -> clears corrupt cache and surfaces #boot-offline
    const hNormErr = createHarness({
      patchApp: (s) => s.replace("function normSup(", "function normSup(...a) { if (a[1]?.hydrating) throw new Error('bad cache'); return _origNormSup(...a); }\n  function _origNormSup("),
    });
    hNormErr.T.authBackup.set("tok-bad-cache");
    hNormErr.ctx.__collieCache.writeNow(
      { sup: { entries: [{ id: "e1" }] }, state: { ok: true } },
      { origin: "https://hub.example.com", token: "tok-bad-cache" }
    );
    await hNormErr.T.boot();
    assert.equal(hNormErr.getEl("#app").hidden, true, "normSup() throw keeps #app hidden");
    assert.equal(hNormErr.getEl("#boot-offline").hidden, false, "normSup() throw surfaces #boot-offline");
    assert.equal(hNormErr.ctx.__collieCache.read({ origin: "https://hub.example.com", token: "tok-bad-cache" }), null, "corrupt cache snapshot cleared");

    // 4c. applyLiveSuper() throws on cold start -> caught by boot() top-level try/catch and surfaces #boot-offline
    const hApplyErr = createHarness({
      patchApp: (s) => s.replace("function applyLiveSuper(", "function applyLiveSuper() { throw new Error('applyLiveSuper exploded'); }\n  function _origApplyLiveSuper("),
    });
    await hApplyErr.T.boot();
    assert.equal(hApplyErr.T.getState().booted, false);
    assert.equal(hApplyErr.getEl("#app").hidden, true, "applyLiveSuper() throw keeps #app hidden");
    assert.equal(hApplyErr.getEl("#boot-offline").hidden, false, "applyLiveSuper() throw surfaces #boot-offline recovery UI");
    assert.equal(hApplyErr.getEl("#boot-offline-retry").textContent, "立即刷新");
  }

  // ── 5. Global error & unhandledrejection fallback: strictly gated on #app && #login both hidden ──
  {
    // 5a. Both #app and #login hidden -> error surfaces clickable recovery UI
    const hErr = createHarness();
    assert.equal(hErr.getEl("#app").hidden, true);
    assert.equal(hErr.getEl("#login").hidden, true);
    hErr.dispatchWin("error", { target: hErr.ctx, error: new Error("startup crash"), message: "startup crash" });
    assert.equal(hErr.getEl("#boot-offline").hidden, false, "window error while both roots hidden shows recovery UI");
    assert.equal(hErr.getEl("#boot-offline-retry").textContent, "立即刷新");
    hErr.getEl("#boot-offline-retry").click();
    assert.equal(hErr.reloadCalls.length, 1, "clicking recovery CTA triggers reload");

    // 5b. Both #app and #login hidden -> unhandledrejection surfaces clickable recovery UI
    const hRej = createHarness();
    hRej.dispatchWin("unhandledrejection", { reason: new Error("async boot crash") });
    assert.equal(hRej.getEl("#boot-offline").hidden, false, "unhandledrejection while both roots hidden shows recovery UI");

    // 5c. #app visible -> error and unhandledrejection MUST NOT cover normal visible UI
    const hVisApp = createHarness();
    await hVisApp.T.boot();
    assert.equal(hVisApp.getEl("#app").hidden, false);
    hVisApp.dispatchWin("error", { target: hVisApp.ctx, error: new Error("non-fatal runtime err") });
    hVisApp.dispatchWin("unhandledrejection", { reason: new Error("non-fatal async err") });
    assert.equal(hVisApp.ctx.document.getElementById("boot-offline"), null, "visible #app must NEVER be covered by boot fallback");
    assert.equal(hVisApp.wdLog.includes("fire"), false, "visible #app must NEVER fire boot watchdog");

    // 5d. #login visible -> error and unhandledrejection MUST NOT cover login UI
    const hVisLogin = createHarness();
    hVisLogin.T.showLogin();
    assert.equal(hVisLogin.getEl("#login").hidden, false);
    hVisLogin.dispatchWin("error", { target: hVisLogin.ctx, error: new Error("login err") });
    hVisLogin.dispatchWin("unhandledrejection", { reason: new Error("login rej") });
    assert.equal(hVisLogin.ctx.document.getElementById("boot-offline"), null, "visible #login must NEVER be covered by boot fallback");
    assert.equal(hVisLogin.wdLog.includes("fire"), false, "visible #login must NEVER fire boot watchdog");
  }

  // ── 6. !booted && #app.hidden resume recovery via visibilitychange / pageshow / focus (even if offlineBootPending=false) ──
  {
    for (const trigger of ["visibilitychange", "pageshow", "focus"]) {
      const h = createHarness();
      assert.equal(h.T.getState().booted, false);
      assert.equal(h.T.getState().offlineBootPending, false);
      assert.equal(h.getEl("#app").hidden, true);
      assert.equal(h.getEl("#login").hidden, true);
      if (trigger === "visibilitychange") {
        h.setHidden(false);
        h.dispatchDoc("visibilitychange");
      } else if (trigger === "pageshow") {
        h.dispatchWin("pageshow", { persisted: true });
      } else {
        h.dispatchWin("focus");
      }
      await h.advanceMs(100);
      assert.equal(h.getEl("#app").hidden, false, trigger + " relaunches boot() when !booted && #app.hidden");
      assert.equal(h.T.getState().booted, true, trigger + " completes boot");
    }
  }

  // ── 7. setVH() visH <= 0 early-return guard + forceResetStuckViewport()/touchend zero-height self-heal ──
  {
    const h = createHarness({ width: 390, height: 844 });
    h.T.setVH();
    assert.equal(h.getEl("#app").style.height, "844px");
    assert.equal(h.T.getState().lastVH, "844px");

    // 7a. Transient visualViewport.height === 0 while innerHeight === 844 -> must NOT write "0px"
    h.fakeVV.height = 0;
    h.T.setVH();
    assert.equal(h.getEl("#app").style.height, "844px", "vv.height=0 must not overwrite #app height to 0px");
    assert.equal(h.T.getState().lastVH, "844px", "vv.height=0 must not corrupt lastVH");

    // 7b. Transient visualViewport.height === 0 AND innerHeight === 0 -> must NOT write "0px"
    h.ctx.innerHeight = 0;
    h.T.setVH();
    assert.equal(h.getEl("#app").style.height, "844px", "both vv.height=0 and innerHeight=0 must not write 0px");
    assert.equal(h.T.getState().lastVHNum, 844);

    // 7c. If #app.style.height was externally forced to "0px", forceResetStuckViewport() & touchend heal it
    h.ctx.innerHeight = 844;
    h.fakeVV.height = 844;
    h.getEl("#app").style.height = "0px";
    h.T.setLastVHZero();
    assert.equal(h.T.forceResetStuckViewport(), true, "forceResetStuckViewport() detects and heals 0px height");
    assert.equal(h.getEl("#app").style.height, "844px", "forceResetStuckViewport() restores 844px");

    h.getEl("#app").style.height = "0px";
    h.T.setLastVHZero();
    h.dispatchDoc("touchend");
    assert.equal(h.getEl("#app").style.height, "844px", "touchend self-heal restores 0px height to 844px");

    // 7d. Wide screen (iPad) transient visualViewport.height === 0 must not fabricate bogus keyboard inset
    const hPad = createHarness({ width: 1024, height: 768, platform: "MacIntel", userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15" });
    hPad.T.setVH();
    assert.equal(hPad.T.getState().lastKI, 0);
    hPad.fakeVV.height = 0;
    hPad.T.setVH();
    assert.equal(hPad.T.getState().lastKI, 0, "wide screen vv.height=0 must not fabricate keyboard inset");
  }

  // ── 8. supportsCvHiddenParking() excludes iOS WebKit (iPhone + iPadOS) while preserving desktop ──
  {
    const hPhone = createHarness({ platform: "iPhone", userAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15" });
    assert.equal(hPhone.T.isIOSWebKit(), true);
    assert.equal(hPhone.T.supportsCvHiddenParking(), false, "iPhone WebKit disables content-visibility:hidden row parking");
    assert.equal(hPhone.T.parkOffscreenSuperRows({ clientHeight: 800, getBoundingClientRect: () => ({ top: 0, bottom: 800 }) }), false);

    const hIpad = createHarness({ width: 1024, height: 768, platform: "MacIntel", maxTouchPoints: 5, userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15" });
    assert.equal(hIpad.T.isIOSWebKit(), true);
    assert.equal(hIpad.T.supportsCvHiddenParking(), false, "iPadOS WebKit disables content-visibility:hidden row parking");

    const hDesk = createHarness({ width: 1440, height: 900, platform: "MacIntel", maxTouchPoints: 0, userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Chrome/134.0.0.0 Safari/537.36" });
    assert.equal(hDesk.T.isIOSWebKit(), false);
    assert.equal(hDesk.T.supportsCvHiddenParking(), true, "desktop browser retains content-visibility:hidden row parking");
  }

  console.log("OK: iOS PWA blank-screen three-part fix tests passed");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`

	out, err := runNodeScript(t, ".", script, appJSPath, appCSSPath)
	if err != nil {
		t.Fatalf("iOS PWA blank-screen three-part fix node tests failed: %v\n%s", err, out)
	}
}
