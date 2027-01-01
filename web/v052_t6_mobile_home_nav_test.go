package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestV052Track6MobileHomeNavContractsAndRuntime(t *testing.T) {
	t.Parallel()

	// 1) Modular health: every Track 6 CSS/JS file strictly <800 lines & zero hand-minified blobs.
	for _, rel := range []string{
		"js/02b-mobile-home.js",
		"js/02c-mobile-topbar-anim.js",
		"js/02d-mobile-nav-router.js",
		"js/02e-mobile-edge-swipe.js",
		"css/01d-mobile-nav.css",
		"css/01e-mobile-drawer.css",
	} {
		raw, err := rawFS.ReadFile(rel)
		if err != nil {
			t.Fatalf("read web/%s: %v", rel, err)
		}
		lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
		if len(lines) >= 800 {
			t.Fatalf("web/%s has %d lines, must stay strictly <800 lines", rel, len(lines))
		}
		for i, ln := range lines {
			if len(ln) > 900 {
				t.Fatalf("web/%s:%d length=%d looks hand-minified; keep readable source lines", rel, i+1, len(ln))
			}
		}
	}

	// 2) Hard architectural boundaries:
	//    - Zero HTMLDialogElement.prototype patching across web/app.js & docs/demo/app.js.
	//    - Zero root :has() or desktop .brand-toggle rules in mobile CSS modules.
	//    - Monotonic CSS fallback order in 01d-mobile-nav.css: Base -> @supports glass -> reduced-transparency -> forced-colors LAST.
	//    - Approved removals (6-A no Scrub, 6-C no #mob-drawer-brand, zero multi-stack unwind timers).
	mobNavCSSBytes, err := rawFS.ReadFile("css/01d-mobile-nav.css")
	if err != nil {
		t.Fatalf("read web/css/01d-mobile-nav.css: %v", err)
	}
	mobNavCSS := string(mobNavCSSBytes)
	mobDrawerCSSBytes, err := rawFS.ReadFile("css/01e-mobile-drawer.css")
	if err != nil {
		t.Fatalf("read web/css/01e-mobile-drawer.css: %v", err)
	}
	mobDrawerCSS := string(mobDrawerCSSBytes)

	for _, pair := range [][2]string{{"01d-mobile-nav.css", mobNavCSS}, {"01e-mobile-drawer.css", mobDrawerCSS}} {
		label, css := pair[0], pair[1]
		for _, forbidden := range []string{
			".brand-toggle",
			"body:has(",
			".app:has(",
			"#v-collie:has(",
			"mob-drawer-brand",
			"is-scrubbing",
			"mob-sheet-handle",
			"mob-drawer-scrim",
			"mob-drawer-close",
			"mob-drawer-pushing",
			"is-mn-spring-back",
		} {
			if strings.Contains(css, forbidden) {
				t.Fatalf("%s must not contain forbidden selector/class %q", label, forbidden)
			}
		}
	}
	for _, forbidden := range []string{".side.is-drag-dismissing", ".side.is-sheet-spring", "@media (max-height: 560px)"} {
		if strings.Contains(mobDrawerCSS, forbidden) {
			t.Fatalf("01e-mobile-drawer.css must not contain dead/duplicated selector %q", forbidden)
		}
	}
	if !strings.Contains(mobDrawerCSS, "#app:is(.is-kb-open, .is-short-vp) ~ #super-search") {
		t.Fatalf("01e-mobile-drawer.css must merge mobile #super-search compact rules via #app:is(.is-kb-open, .is-short-vp)")
	}
	if !strings.Contains(mobDrawerCSS, "#app #v-collie > .viewer.chatbg.is-mn-layer-over") {
		t.Fatalf("01e-mobile-drawer.css must elevate .viewer.chatbg.is-mn-layer-over above #today-pane during paired/swipe transitions")
	}
	respCSSBytes, err := rawFS.ReadFile("css/03c-sidebar-cards-threads-pop.css")
	if err != nil {
		t.Fatalf("read web/css/03c-sidebar-cards-threads-pop.css: %v", err)
	}
	if !strings.Contains(string(respCSSBytes), ".th-head-dot.today-head-dot.is-warn") {
		t.Fatalf("03c-sidebar-cards-threads-pop.css must define desktop .th-head-dot.today-head-dot.is-warn warning color")
	}
	intJSBytes, err := rawFS.ReadFile("js/07b-integrations.js")
	if err != nil {
		t.Fatalf("read web/js/07b-integrations.js: %v", err)
	}
	intJS := string(intJSBytes)
	closeIdx := strings.Index(intJS, `intModal.addEventListener("close",`)
	closeEnd := closeIdx + 3000
	if closeEnd > len(intJS) {
		closeEnd = len(intJS)
	}
	if closeIdx < 0 || !strings.Contains(intJS[closeIdx:closeEnd], "syncMobileNavHistoryDepth()") {
		t.Fatalf("07b-integrations.js native #int-modal close listener must call syncMobileNavHistoryDepth()")
	}
	quotaJSBytes, err := rawFS.ReadFile("quota.js")
	if err != nil {
		t.Fatalf("read web/quota.js: %v", err)
	}
	if !strings.Contains(string(quotaJSBytes), "hostOnOpenChange") || !strings.Contains(string(quotaJSBytes), "notifyOpenChange(") {
		t.Fatalf("web/quota.js must bridge open/close notifications to MobileOverlayRouter")
	}
	idxGlass := strings.Index(mobNavCSS, "@supports ((backdrop-filter: blur(1px)) or (-webkit-backdrop-filter: blur(1px)))")
	idxRT := strings.Index(mobNavCSS, "@media (prefers-reduced-transparency: reduce)")
	idxFC := strings.Index(mobNavCSS, "@media (forced-colors: active)")
	if idxGlass < 0 || idxRT <= idxGlass || idxFC <= idxRT {
		t.Fatalf("01d-mobile-nav.css must keep monotonic fallback order glass(%d) < reduced-transparency(%d) < forced-colors(%d)", idxGlass, idxRT, idxFC)
	}
	if !strings.Contains(mobNavCSS, "var(--glass-bg,") || !strings.Contains(mobNavCSS, "var(--glass-rim,") {
		t.Fatalf("01d-mobile-nav.css must consume --glass-* tokens with native fallbacks")
	}

	appJS := string(AppJS())
	demoJSBytes, err := os.ReadFile(filepath.Join("..", "docs", "demo", "app.js"))
	if err != nil {
		t.Fatalf("read docs/demo/app.js: %v", err)
	}
	for _, pair := range [][2]string{{"web/app.js", appJS}, {"docs/demo/app.js", string(demoJSBytes)}} {
		label, src := pair[0], pair[1]
		for _, forbidden := range []string{
			"HTMLDialogElement.prototype",
			"_mobNavHistCount",
			"_mobIgnoreHash",
			"mob-drawer-brand",
			"is-scrubbing",
			"consumeMobileNavHashChange",
			"mob-drawer-pushing",
		} {
			if strings.Contains(src, forbidden) {
				t.Fatalf("%s must not contain forbidden pattern %q", label, forbidden)
			}
		}
	}

	// 3) Runtime VM verification across web/app.js and docs/demo/app.js.
	tmpDir := t.TempDir()
	appJSPath := filepath.Join(tmpDir, "app.js")
	if err := os.WriteFile(appJSPath, AppJS(), 0o600); err != nil {
		t.Fatalf("write app.js: %v", err)
	}
	demoJSPath := filepath.Join("..", "docs", "demo", "app.js")

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const i18nSrc = fs.readFileSync(path.join(process.cwd(), "i18n.js"), "utf8");
const marker = "  boot();\n})();";

function makeClassList() {
  const s = new Set();
  return {
    add(...cs) { for (const c of cs) if (c) s.add(c); },
    remove(...cs) { for (const c of cs) s.delete(c); },
    toggle(c, f) { const on = f === undefined ? !s.has(c) : !!f; if (on) s.add(c); else s.delete(c); return on; },
    contains(c) { return s.has(c); },
  };
}

function makeStyle() {
  const props = new Map();
  return {
    transform: "", opacity: "", left: "", width: "", top: "", bottom: "", height: "", maxHeight: "",
    transformOrigin: "", transition: "", willChange: "",
    setProperty(k, v) { props.set(k, String(v)); },
    removeProperty(k) { props.delete(k); },
    getPropertyValue(k) { return props.get(k) || ""; },
  };
}

function makeEl(id, tagName = "DIV") {
  const attrs = new Map();
  const listeners = new Map();
  const el = {
    id, tagName, nodeType: 1, hidden: false, inert: false, disabled: false, isConnected: true,
    className: "", textContent: "", innerHTML: "", value: "", title: "", tabIndex: 0,
    scrollTop: 0, scrollHeight: 1600, clientHeight: 600, clientWidth: 390, scrollWidth: 390,
    offsetWidth: 56, offsetLeft: 0, offsetHeight: 40,
    dataset: {}, classList: makeClassList(), style: makeStyle(),
    parentElement: null, children: [],
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    _qs: Object.create(null),
    querySelector(s) {
      const key = String(s || "");
      if (key in el._qs) return el._qs[key];
      const sub = makeEl(key.replace(/^[#.]/, ""));
      sub.parentElement = el;
      el._qs[key] = sub;
      return sub;
    },
    querySelectorAll() { return []; },
    closest() { return null; },
    contains(n) { return n === el; },
    appendChild(c) { if (c) { c.parentElement = el; el.children.push(c); } return c; },
    append(...cs) { for (const c of cs) el.appendChild(c); },
    removeChild(c) { const i = el.children.indexOf(c); if (i >= 0) el.children.splice(i, 1); return c; },
    remove() {},
    focus() {}, blur() {},
    getBoundingClientRect() { return { top: 0, left: 0, right: el.clientWidth, bottom: el.clientHeight, width: el.clientWidth, height: el.clientHeight }; },
    addEventListener(t, fn) { if (!listeners.has(t)) listeners.set(t, []); listeners.get(t).push(fn); },
    removeEventListener(t, fn) { const l = listeners.get(t); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
    dispatch(t, ev = {}) {
      const e = { type: t, target: el, defaultPrevented: false, cancelable: true, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, stopImmediatePropagation() {}, ...ev };
      for (const fn of (listeners.get(t) || []).slice()) fn(e);
      return e;
    },
  };
  return el;
}

function bootEnv(srcPath) {
  const els = new Map();
  const getEl = (sel) => {
    if (!els.has(sel)) els.set(sel, makeEl(sel.replace(/^[#.]/, "")));
    return els.get(sel);
  };
  for (const s of [
    "#app", ".app", ".side", ".main", "#side-full", "#v-collie", "#v-auto", "#v-devices", "#v-prefs", "#v-ext", "#v-file", "#detail",
    "#super-thread", "#super-input", "#super-composer", "#super-jump", "#pending-wrap", "#pending-bar", "#pending-list",
    "#mob-drawer-btn", "#mob-drawer-dot", "#mob-drawer-cnt", "#mob-collie-ico", "#mob-dog-ring-wrap", "#mob-dog-ring-fill",
    "#mob-home-seg", "#mob-seg-thumb", "#mob-seg-today", "#mob-seg-chat", "#mob-seg-today-dot", "#mob-seg-chat-dot",
    "#mob-sheet-head-btn", "#mob-sheet-back", "#mob-sheet-subtitle", "#mob-sheet-stage", "#mob-sheet-pane-root",
    "#mob-sheet-root-scroll", "#mob-sheet-ctrl", "#mob-sheet-ctrl-clip", "#mob-sheet-ctrl-inner",
    "#mob-sheet-sub2", "#mob-sheet-sub2-scroll", "#mob-sheet-av", "#mob-sheet-name", "#mob-sheet-dot",
    "#mob-sheet-state", "#mob-sheet-model", "#mob-sheet-ctx",
    "#open-notes-btn", "#super-search-btn", "#super-search", "#notes-pane", "#notes-scrim", "#toasts",
    "#today-pane", "#td-body", "#td-date-title", "#td-date-sub", "#td-unread-bar", "#td-unread-filter", "#td-mark-all-read",
    "#td-today-btn", "#td-prev-btn", "#td-next-btn", "#td-sec-needs", "#td-cnt-needs", "#td-list-needs",
    "#td-sec-recent", "#td-cnt-recent", "#td-list-recent", "#td-recent-attn-filter", "#td-more-recent", "#td-collapse-recent",
    "#td-sec-done", "#td-cnt-done", "#td-list-done", "#td-more-done", "#td-collapse-done",
    "#td-sec-timers", "#td-cnt-timers", "#td-list-timers", "#td-more-timers", "#td-collapse-timers",
    "#td-empty", "#td-quiet", "#td-quiet-btn", "#td-quiet-list", "#td-paw-foot", "#td-ask-summary-btn", "#td-ask-summary-lbl",
    "#topic-crumb", "#tc-track", "#tsb-mob-back", "#open-today-btn", "#open-today-dot", "#live-list", "#recent-list", "#shell-list",
    "#live-group", "#recent-group", "#shell-group", "#nav-collie", "#nav-auto", "#nav-devices", "#nav-prefs", "#nav-quota", "#nav-peers",
    "#int-modal", "#login", "#file-view", "#worker-drawer",
  ]) getEl(s);

  getEl("#app").hidden = false;
  getEl("#login").hidden = true;
  getEl("#super-search").hidden = true;
  getEl("#file-view").hidden = true;
  getEl("#worker-drawer").hidden = true;
  getEl("#today-pane").hidden = true;
  getEl("#today-pane").parentElement = getEl("#v-collie");
  const viewer = makeEl("collie-viewer");
  getEl("#super-thread").parentElement = viewer;
  getEl("#v-collie").querySelector = (s) => (s === ".viewer.chatbg" ? viewer : null);
  getEl("#v-collie > .viewer.chatbg");
  els.set("#v-collie > .viewer.chatbg", viewer);

  const intModal = getEl("#int-modal");
  intModal.tagName = "DIALOG";
  intModal.open = false;
  intModal.showModal = () => { intModal.open = true; };
  intModal.close = () => { intModal.open = false; };

  let fakeNow = 5000;
  const winListeners = new Map();
  const docListeners = new Map();
  const fetchCalls = [];
  const storage = new Map();
  let curSelText = "";

  const doc = {
    hidden: false,
    body: makeEl("body", "BODY"),
    head: makeEl("head", "HEAD"),
    documentElement: makeEl("html", "HTML"),
    activeElement: null,
    createElement(tag) { return makeEl("", String(tag || "DIV").toUpperCase()); },
    createDocumentFragment() { return makeEl("", "FRAGMENT"); },
    getElementById(id) { return getEl("#" + id); },
    querySelector(sel) {
      if (sel === "dialog[open]") return intModal.open ? intModal : null;
      return getEl(sel);
    },
    querySelectorAll() { return []; },
    addEventListener(t, fn) { if (!docListeners.has(t)) docListeners.set(t, []); docListeners.get(t).push(fn); },
    removeEventListener(t, fn) { const l = docListeners.get(t); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
    dispatch(t, ev = {}) {
      const e = { type: t, defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, stopImmediatePropagation() {}, ...ev };
      for (const fn of (docListeners.get(t) || []).slice()) fn(e);
      return e;
    },
  };
  doc.activeElement = doc.body;

  const histStack = [{ state: { collieIdx: 0 }, hash: "#/collie?view=today" }];
  let histIdx = 0;

  const ctx = {
    console, document: doc, window: null, globalThis: null,
    location: {
      _hash: "#/collie?view=today",
      get hash() { return this._hash; },
      set hash(v) {
        const next = String(v || "");
        if (next === this._hash) return;
        this._hash = next;
        histStack.splice(histIdx + 1);
        histStack.push({ state: null, hash: next });
        histIdx = histStack.length - 1;
        for (const fn of (winListeners.get("hashchange") || []).slice()) fn({ type: "hashchange" });
      },
      search: "", pathname: "/", origin: "http://127.0.0.1:18080",
      get href() { return "http://127.0.0.1:18080/" + this._hash; },
    },
    history: {
      get length() { return histStack.length; },
      get state() { return histStack[histIdx]?.state || null; },
      replaceState(st, _t, url) {
        const h = typeof url === "string" && url.includes("#") ? url.slice(url.indexOf("#")) : histStack[histIdx].hash;
        histStack[histIdx] = { state: st || null, hash: h };
        ctx.location._hash = h;
      },
      pushState(st, _t, url) {
        const h = typeof url === "string" && url.includes("#") ? url.slice(url.indexOf("#")) : ctx.location._hash;
        histStack.splice(histIdx + 1);
        histStack.push({ state: st || null, hash: h });
        histIdx = histStack.length - 1;
        ctx.location._hash = h;
      },
      back() {
        if (histIdx <= 0) return;
        const prevHash = ctx.location._hash;
        histIdx--;
        const nextHash = histStack[histIdx].hash || "";
        ctx.location._hash = nextHash;
        for (const fn of (winListeners.get("popstate") || []).slice()) fn({ type: "popstate", state: histStack[histIdx].state });
        if (prevHash !== nextHash) {
          for (const fn of (winListeners.get("hashchange") || []).slice()) fn({ type: "hashchange" });
        }
      },
      go(delta) {
        const d = Number(delta) || 0;
        if (d === 0) return;
        const target = Math.max(0, Math.min(histStack.length - 1, histIdx + d));
        if (target === histIdx) return;
        const prevHash = ctx.location._hash;
        histIdx = target;
        const nextHash = histStack[histIdx].hash || "";
        ctx.location._hash = nextHash;
        for (const fn of (winListeners.get("popstate") || []).slice()) fn({ type: "popstate", state: histStack[histIdx].state });
        if (prevHash !== nextHash) {
          for (const fn of (winListeners.get("hashchange") || []).slice()) fn({ type: "hashchange" });
        }
      },
    },
    navigator: { userAgent: "MobileSafari", platform: "iPhone", language: "zh-CN", languages: ["zh-CN", "zh"] },
    localStorage: {
      getItem(k) { return storage.has(k) ? storage.get(k) : null; },
      setItem(k, v) { storage.set(k, String(v)); },
      removeItem(k) { storage.delete(k); },
    },
    matchMedia(q) {
      const s = String(q || "");
      const mMax = /\(max-width:\s*(\d+)px\)/.exec(s);
      const mMin = /\(min-width:\s*(\d+)px\)/.exec(s);
      return {
        get matches() {
          if (mMax) return 390 <= Number(mMax[1]);
          if (mMin) return 390 >= Number(mMin[1]);
          if (s.includes("pointer: coarse")) return true;
          return false;
        },
        addEventListener() {}, addListener() {}, removeEventListener() {},
      };
    },
    MutationObserver: class { observe() {} disconnect() {} },
    ResizeObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} disconnect() {} },
    EventSource: class { addEventListener() {} close() {} },
    Notification: class { static permission = "default"; },
    isSecureContext: true, innerWidth: 390, innerHeight: 844,
    CSS: { escape(s) { return String(s); }, supports() { return true; } },
    URL, URLSearchParams, Blob, Uint8Array, TextEncoder, atob, AbortController,
    crypto: { randomUUID() { return "t6-uuid"; } },
    performance: { now() { return fakeNow; } },
    requestAnimationFrame(fn) { fn(fakeNow); return 0; },
    cancelAnimationFrame() {},
    setTimeout() { return 0; }, clearTimeout() {},
    setInterval() { return 0; }, clearInterval() {},
    queueMicrotask,
    addEventListener(t, fn) { if (!winListeners.has(t)) winListeners.set(t, []); winListeners.get(t).push(fn); },
    removeEventListener(t, fn) { const l = winListeners.get(t); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
    dispatchEvent() {},
    Event, CustomEvent,
    getComputedStyle(el) { return { overflowX: el?.dataset?.overflowX || "visible", getPropertyValue() { return ""; } }; },
    getSelection() { return { isCollapsed: !curSelText, toString() { return curSelText; } }; },
    fetch: async (url, init = {}) => {
      const body = init?.body ? JSON.parse(init.body) : null;
      fetchCalls.push({ url: String(url), body });
      if (String(url).includes("/api/chat/read")) {
        return { ok: true, status: 200, headers: { get() { return "application/json"; } }, json: async () => ({ ok: true }) };
      }
      if (String(url).includes("/api/super/today")) {
        return { ok: true, status: 200, headers: { get() { return ""; } }, json: async () => ({ date: "2026-12-29", is_today: true, recent: [], done: [], remaining_timers: [], quiet: [], stats: {} }) };
      }
      return { ok: true, status: 200, headers: { get() { return "application/json"; } }, json: async () => ({ ok: true }) };
    },
  };
  ctx.window = ctx;
  ctx.globalThis = ctx;

  vm.runInNewContext(i18nSrc, ctx, { filename: "web/i18n.js" });
  const expose = [
    "  globalThis.__t6 = {",
    "    setState: (s) => { state = s; },",
    "    setSup: (s) => { sup = normSup(s); },",
    "    setBooted: (b) => { booted = !!b; },",
    "    setView: (v) => { view = v; },",
    "    getView: () => view,",
    "    getMobDrawerOpen: () => mobDrawerOpen,",
    "    getMobSheetStack: () => getMobSheetStack(),",
    "    getTodayActive: () => todayViewActive,",
    "    getSideDirty: () => sideDirtyWhileClosed,",
    "    isMobileDrawerClosed: () => isMobileDrawerClosed(),",
    "    route: () => route(),",
    "    goBack: () => goBack(),",
    "    syncMobileHomeTopbar: (a) => syncMobileHomeTopbar(a),",
    "    setMobileDrawerOpen: (o, opts) => setMobileDrawerOpen(o, opts),",
    "    pushMobSheetPage: (p, opts) => pushMobSheetPage(p, opts),",
    "    navigateFromMobileDrawer: (h) => navigateFromMobileDrawer(h),",
    "    syncMobileNavHistoryDepth: () => syncMobileNavHistoryDepth(),",
    "    dismissMobileDrawerForce: () => dismissMobileDrawerForce(),",
    "    popTopMobileOverlay: () => popTopMobileOverlay(),",
    "    renderTodayView: (d) => renderTodayView(d),",
    "    markTodayAllRead: () => markTodayAllRead(),",
    "    flushLiveSide: () => { liveUpdateMask |= LIVE_SIDE; flushLiveUpdates(); },",
    "    wireMobViewEdgeSwipe: () => wireMobViewEdgeSwipe(),",
    "    saveMobileLastRoute: (h) => saveMobileLastRoute(h),",
    "    getMobLast: () => store.get('mobLast', ''),",
    "    setMobLast: (v) => store.set('mobLast', v),",
    "    resolveMobileColdLandingHash: () => resolveMobileColdLandingHash(),",
    "    drawerReturnMeta: (e) => drawerReturnMeta(e),",
    "    pushDrawerReturn: (e) => pushDrawerReturn(e),",
    "    popDrawerReturnStack: (o) => popDrawerReturnStack(o),",
    "    shouldHandleDrawerPopFirst: () => shouldHandleDrawerPopFirst(),",
    "    saveMobileDrawerScroll: () => saveMobileDrawerScroll(),",
    "    closeMobSheetCtrl: (o) => closeMobSheetCtrl(o),",
    "    playMobNavPairAnim: (s) => playMobNavPairAnim(s),",
    "    cancelAllMobNavAnims: (o) => cancelAllMobNavAnims(o),",
    "    queueMobileRouteAnim: (k, x) => queueMobileRouteAnim(k, x),",
    "    consumeMobileRouteAnim: (p, n) => consumeMobileRouteAnim(p, n),",
    "    clearMobileRouteViewAnim: () => clearMobileRouteViewAnim(),",
    "    enterTodayView: (d, o) => enterTodayView(d, o),",
    "    exitTodayView: (o) => exitTodayView(o),",
    "  };",
  ].join("\n");
  const appSrc = fs.readFileSync(srcPath, "utf8");
  const idx = appSrc.lastIndexOf(marker);
  assert.ok(idx >= 0, "boot marker missing");
  vm.runInNewContext(appSrc.slice(0, idx) + "\n" + expose + "\n})();", ctx, { filename: srcPath });

  return {
    T: ctx.__t6,
    ctx, doc, getEl, intModal, fetchCalls,
    setNow: (n) => { fakeNow = n; },
    setSelection: (txt) => { curSelText = txt; },
    histDepth: () => histStack.length,
    histIdx: () => histIdx,
  };
}

async function runAll() {
  for (const [label, srcPath] of [["web/app.js", process.argv[1]], ["docs/demo/app.js", process.argv[2]]]) {
    const E = bootEnv(srcPath);
    E.T.setState({ ok: true, agents: [], shells: [], machines: [{ id: "m1", name: "local", local: true }] });
    E.T.setSup({
      router: { status: "idle", alive: true, context: 20 },
      entries: [{ id: "e1", role: "collie", text: "Hello", at: new Date().toISOString() }],
      topics: [{ root_id: "e1", latest_id: "e1", latest_at: new Date().toISOString(), topic: "Demo" }],
      workers: [], pending: [], todos: [], pinned: [],
    });
    E.T.setView(undefined);
    E.T.setBooted(false);
    E.T.route();
    E.T.setBooted(true);

    // 1) 3-Island Topbar: abnormal-only dots + .has-cnt class (no :has())
    assert.equal(E.T.getTodayActive(), true, label + ": starts on Today");
    assert.equal(E.getEl("#mob-drawer-btn").classList.contains("has-cnt"), false, label + ": 0 running tasks omits .has-cnt");
    assert.equal(E.getEl("#mob-seg-today-dot").hidden, true, label + ": quiet Today hides today dot (abnormal-only)");
    assert.equal(E.getEl("#mob-seg-chat-dot").hidden, true, label + ": healthy router hides chat dot on Today");
    assert.equal(E.getEl("#open-notes-btn").hidden, false, label + ": 3-island topbar keeps #open-notes-btn visible on Today");

    E.T.setState({ ok: true, agents: [{ pane_id: "p1", name: "w1", status: "working", is_agent: true }], shells: [], machines: [{ id: "m1", name: "local", local: true }] });
    E.T.syncMobileHomeTopbar({ router: { status: "blocked", alive: true, context: 20 } });
    assert.equal(E.getEl("#mob-drawer-btn").classList.contains("has-cnt"), true, label + ": running task adds .has-cnt");
    assert.equal(E.getEl("#mob-seg-chat-dot").hidden, false, label + ": blocked router surfaces abnormal chat dot");
    assert.equal(E.getEl("#mob-seg-chat-dot").className.includes("is-warn"), true, label + ": abnormal chat dot uses is-warn");

    // 2) Single history return stack (6-B): Today -> Dog Page (scroll=240) -> #/auto -> Back returns to Dog Page at scroll=240 (hashchange safe!)
    E.getEl("#mob-drawer-btn").dispatch("click", { detail: 1 });
    assert.equal(E.T.getMobDrawerOpen(), true, label + ": Dog Page opens");
    E.getEl("#mob-sheet-root-scroll").scrollTop = 240;
    E.T.navigateFromMobileDrawer("#/auto");
    assert.equal(E.T.getMobDrawerOpen(), false, label + ": navigating to #/auto hides Dog Page");
    assert.equal(E.T.getView(), "auto", label + ": #/auto view active");
    assert.equal(E.ctx.location.hash, "#/auto");

    // Back from #/auto fires BOTH popstate AND hashchange -> Dog Page must reopen at scrollTop=240 and NOT slam shut on hashchange!
    E.T.goBack();
    assert.equal(E.T.getView(), "collie", label + ": Back from #/auto restores collie underneath");
    assert.equal(E.T.getMobDrawerOpen(), true, label + ": 6-B Back from #/auto returns directly to Dog Page");
    assert.equal(E.getEl("#mob-sheet-root-scroll").scrollTop, 240, label + ": 6-B Dog Page preserves scrollTop=240");

    // 3) Deep subpage return: Dog Page -> collie -> maint -> #/prefs -> Back -> maint -> Back -> collie -> Back -> root -> Back -> closed
    E.T.pushMobSheetPage("collie");
    E.T.pushMobSheetPage("maint");
    E.T.navigateFromMobileDrawer("#/prefs");
    assert.equal(E.T.getView(), "prefs");
    assert.equal(E.T.getMobDrawerOpen(), false);
    E.T.goBack();
    assert.equal(E.T.getMobDrawerOpen(), true, label + ": Back from #/prefs reopens Dog Page");
    assert.equal(E.T.getMobSheetStack().join(">"), "root>collie>maint", label + ": Back from #/prefs restores exact maint subpage stack");
    E.T.popTopMobileOverlay();
    assert.equal(E.T.getMobSheetStack().join(">"), "root>collie");
    E.T.popTopMobileOverlay();
    assert.equal(E.T.getMobSheetStack().join(">"), "root");

    // 4) Peers modal stays mounted over Dog Page; closing via x then tapping Back closes Dog Page in ONE tap!
    E.intModal.showModal();
    E.T.syncMobileNavHistoryDepth();
    assert.equal(E.T.getMobDrawerOpen(), true, label + ": Peers modal keeps Dog Page mounted underneath");
    // System back closes Peers modal while keeping Dog Page open
    E.ctx.history.back();
    assert.equal(E.intModal.open, false, label + ": Back closes Peers modal");
    assert.equal(E.T.getMobDrawerOpen(), true, label + ": Back from Peers keeps Dog Page open");
    // Reopen Peers, close synchronously via x, then tap Back -> Dog Page closes in 1 tap (zero duplicate back)
    E.intModal.showModal();
    E.T.syncMobileNavHistoryDepth();
    E.intModal.close();
    E.T.syncMobileNavHistoryDepth();
    assert.equal(E.T.getMobDrawerOpen(), true, label + ": closing Peers via x keeps Dog Page open");
    E.T.popTopMobileOverlay();
    assert.equal(E.T.getMobDrawerOpen(), false, label + ": single Back after x-closing Peers closes Dog Page cleanly");
    E.getEl(".side").dispatch("transitionend", { propertyName: "transform" });

    // 5) Background SSE sidebar skip while Dog Page is closed
    assert.equal(E.T.isMobileDrawerClosed(), true, label + ": closed Dog Page detected");
    E.T.flushLiveSide();
    assert.equal(E.T.getSideDirty(), true, label + ": background LIVE_SIDE marks sideDirtyWhileClosed instead of reflowing");
    E.getEl("#mob-drawer-btn").dispatch("click", { detail: 1 });
    assert.equal(E.T.getSideDirty(), false, label + ": opening Dog Page flushes dirty sidebar state");

    // 6) Secondary view right-swipe Back guards (0..20px bezel, horizontal scroller, selection, valid >=22px swipe)
    E.T.navigateFromMobileDrawer("#/devices");
    assert.equal(E.T.getView(), "devices");
    const mainEl = E.getEl(".main");
    // 6a) 0..20px system bezel ignored
    E.setNow(6000);
    mainEl.dispatch("touchstart", { target: mainEl, touches: [{ clientX: 10, clientY: 300 }] });
    mainEl.dispatch("touchmove", { target: mainEl, touches: [{ clientX: 200, clientY: 302 }] });
    mainEl.dispatch("touchend", { target: mainEl, touches: [] });
    assert.equal(E.T.getView(), "devices", label + ": 10px system bezel swipe must not trigger Back");
    // 6b) Horizontal scrollable ancestor (<pre> with scrollWidth > clientWidth) ignored
    const hPre = makeEl("code-pre", "PRE");
    hPre.scrollWidth = 900; hPre.clientWidth = 340; hPre.dataset.overflowX = "auto";
    hPre.parentElement = mainEl;
    E.setNow(6200);
    mainEl.dispatch("touchstart", { target: hPre, touches: [{ clientX: 40, clientY: 300 }] });
    mainEl.dispatch("touchmove", { target: hPre, touches: [{ clientX: 220, clientY: 302 }] });
    mainEl.dispatch("touchend", { target: hPre, touches: [] });
    assert.equal(E.T.getView(), "devices", label + ": horizontal scrollable <pre> must not trigger Back swipe");
    // 6c) Active text selection ignored
    E.setSelection("selected snippet");
    E.setNow(6400);
    mainEl.dispatch("touchstart", { target: mainEl, touches: [{ clientX: 40, clientY: 300 }] });
    mainEl.dispatch("touchmove", { target: mainEl, touches: [{ clientX: 220, clientY: 302 }] });
    mainEl.dispatch("touchend", { target: mainEl, touches: [] });
    E.setSelection("");
    assert.equal(E.T.getView(), "devices", label + ": active text selection must not trigger Back swipe");
    // 6d) Valid >=22px right-swipe returns to Dog Page via goBack()
    E.setNow(6600);
    mainEl.dispatch("touchstart", { target: mainEl, touches: [{ clientX: 30, clientY: 300 }] });
    E.setNow(6620);
    mainEl.dispatch("touchmove", { target: mainEl, touches: [{ clientX: 210, clientY: 302 }] });
    E.setNow(6635);
    mainEl.dispatch("touchend", { target: mainEl, touches: [] });
    assert.equal(E.T.getView(), "collie", label + ": valid right-swipe on #/devices navigates back");
    assert.equal(E.T.getMobDrawerOpen(), true, label + ": valid right-swipe on #/devices returns to Dog Page");
    E.T.dismissMobileDrawerForce();
    assert.equal(E.T.getMobDrawerOpen(), false);

    // 7) Today Unread Filter & Scoped Mark-All-Read
    const payload = {
      date: "2026-12-29", is_today: true, prev_date: "2026-12-28", next_date: "",
      recent: [
        { root_id: "e10", latest_id: "e11", topic: "Topic A", title: "Topic A", summary: "New reply", status: "unread", unread: true, time: "10:00" },
        { root_id: "e12", latest_id: "e13", topic: "Topic B", title: "Topic B", summary: "Read reply", status: "active", unread: false, time: "09:00" },
      ],
      done: [
        { root_id: "e14", latest_id: "e15", topic: "Topic C", title: "Topic C", summary: "Delivered", status: "done", unread: true, time: "08:30" },
      ],
      remaining_timers: [], quiet: [],
      stats: { recent_count: 2, done_count: 1, remaining_timer_count: 0 },
    };
    E.T.renderTodayView(payload);
    assert.equal(E.getEl("#td-unread-bar").hidden, false, label + ": Today unread bar visible when unread items exist");
    assert.equal(E.getEl("#td-unread-filter").getAttribute("aria-pressed"), "false");
    const filterHit = { dataset: { tdFilterUnread: "1" } };
    E.getEl("#today-pane").dispatch("click", { target: { closest: (s) => (s === "[data-td-filter-unread]" ? filterHit : null) } });
    assert.equal(E.getEl("#td-unread-filter").getAttribute("aria-pressed"), "true", label + ": unread filter toggles on");
    assert.equal(E.getEl("#td-list-recent").innerHTML.includes("Topic A"), true, label + ": unread filter keeps unread Topic A");
    assert.equal(E.getEl("#td-list-recent").innerHTML.includes("Topic B"), false, label + ": unread filter hides read Topic B");
    const ok = await E.T.markTodayAllRead();
    assert.equal(ok, true, label + ": scoped markTodayAllRead succeeds");
    const readCall = E.fetchCalls.find((c) => c.url.includes("/api/chat/read"));
    assert.ok(readCall && Array.isArray(readCall.body?.topic_keys) && readCall.body.topic_keys.length >= 2, label + ": scoped mark-all-read posts topic_keys");
    assert.equal(E.getEl("#td-unread-bar").hidden, true, label + ": mark-all-read hides #td-unread-bar once 0 unread");

    // 8) Mobile cold launch normalization: topic routes collapse to #/collie in mobLast, while today/deep links stay intact
    E.T.saveMobileLastRoute("#/collie?topic=e1");
    assert.equal(E.T.getMobLast(), "#/collie", label + ": saveMobileLastRoute normalizes #/collie?topic=... -> #/collie");
    E.T.saveMobileLastRoute("#/collie?view=today");
    assert.equal(E.T.getMobLast(), "#/collie?view=today", label + ": saveMobileLastRoute preserves #/collie?view=today");
    E.T.setMobLast("#/collie?topic=legacy_root");
    assert.equal(E.T.resolveMobileColdLandingHash(), "#/collie", label + ": resolveMobileColdLandingHash normalizes legacy topic mobLast -> #/collie");

    // 9) B1: Dog Page -> Worker Drawer return label ("导航"), scrollTop preservation, and no double history.back() race
    assert.equal(E.T.drawerReturnMeta({ kind: "mob-drawer" }).label, "导航", label + ": B1 drawerReturnMeta(mob-drawer) returns 导航");
    E.getEl("#mob-drawer-btn").dispatch("click", { detail: 1 });
    assert.equal(E.T.getMobDrawerOpen(), true, label + ": B1 Dog Page open");
    E.getEl("#mob-sheet-root-scroll").scrollTop = 260;
    const savedBeforeWk = E.T.saveMobileDrawerScroll();
    assert.equal(savedBeforeWk, 260, label + ": B1 captures Dog Page scrollTop=260 before Worker");
    E.T.pushDrawerReturn({ kind: "mob-drawer", scrollTop: savedBeforeWk });
    // Simulate scroll reset while Worker is open, then click Worker in-UI back button (popDrawerReturnStack)
    E.getEl("#mob-sheet-root-scroll").scrollTop = 0;
    E.T.popDrawerReturnStack();
    assert.equal(E.T.getMobDrawerOpen(), true, label + ": B1 popDrawerReturnStack keeps Dog Page open (no double history.back)");
    assert.equal(E.getEl("#mob-sheet-root-scroll").scrollTop, 260, label + ": B1 restores Dog Page scrollTop=260");

    // 10) B2a: Page 2 (maint) action calling closeMobSheetCtrl({ immediate: true }) unwinds history back to [1] root
    E.T.pushMobSheetPage("collie");
    E.T.pushMobSheetPage("maint");
    assert.equal(E.T.getMobSheetStack().join(">"), "root>collie>maint");
    E.T.closeMobSheetCtrl({ immediate: true });
    assert.equal(E.T.getMobSheetStack().join(">"), "root", label + ": B2a closeMobSheetCtrl resets stack to root");
    assert.equal(E.ctx.history.state?.collieMobPage?.stack?.join(">"), "root", label + ": B2a history aligned to root frame");
    E.T.popTopMobileOverlay();
    assert.equal(E.T.getMobDrawerOpen(), false, label + ": B2a next < closes Dog Page cleanly instead of pushing Page 1");
    E.getEl(".side").dispatch("transitionend", { propertyName: "transform" });

    // 11) B2b & B2c: #quota-popover & native #int-modal close event stay synced with MobileOverlayRouter
    E.getEl("#mob-drawer-btn").dispatch("click", { detail: 1 });
    assert.equal(E.T.getMobDrawerOpen(), true);
    const quotaPop = E.getEl("#quota-popover");
    quotaPop.matches = (sel) => sel === ":popover-open" && quotaPop.classList.contains(":popover-open");
    quotaPop.hidePopover = () => { quotaPop.classList.remove(":popover-open"); };
    quotaPop.classList.add(":popover-open");
    quotaPop.dispatch("toggle", { newState: "open" });
    assert.equal(E.ctx.history.state?.collieMobPage?.modal, "quota", label + ": B2b opening #quota-popover pushes quota frame");
    E.ctx.history.back();
    assert.equal(quotaPop.classList.contains(":popover-open"), false, label + ": B2b Back closes #quota-popover first");
    assert.equal(E.T.getMobDrawerOpen(), true, label + ": B2b Dog Page stays mounted underneath after closing #quota-popover");
    // Reopen quota, close via scrim/toggle, then single Back closes Dog Page
    quotaPop.classList.add(":popover-open");
    quotaPop.dispatch("toggle", { newState: "open" });
    quotaPop.classList.remove(":popover-open");
    quotaPop.dispatch("toggle", { newState: "closed" });
    E.ctx.history.back();
    assert.equal(E.T.getMobDrawerOpen(), false, label + ": B2b closing #quota-popover via scrim deduplicates cleanly on next Back");
    E.getEl(".side").dispatch("transitionend", { propertyName: "transform" });

    // 12) B3: Today -> Topic Paired Push uses outScrollTop=0 (ignores main chat sc.scrollTop) & elevates .viewer.chatbg;
    //     Topic -> Today Paired Pop sets #v-collie.is-today-switching & cleans up cleanly.
    const sc = E.getEl("#v-collie > .viewer.chatbg");
    sc.scrollTop = 1400;
    const tp = E.getEl("#today-pane");
    const box = E.getEl("#super-thread");
    const startedPush = E.T.playMobNavPairAnim({ inEl: box, inKind: "push", outEl: tp, outKind: "push-out", sc, outScrollTop: 0, scH: 700 });
    assert.equal(startedPush, true, label + ": B3 paired push starts");
    assert.equal(tp.style.getPropertyValue("--mn-top"), "0px", label + ": B3 paired push prefers outScrollTop=0 over main chat sc.scrollTop");
    assert.equal(sc.classList.contains("is-mn-layer-over"), true, label + ": B3 paired push elevates .viewer.chatbg above #today-pane.is-mn-out");
    E.T.cancelAllMobNavAnims();
    assert.equal(sc.classList.contains("is-mn-layer-over"), false, label + ": B3 cancelAllMobNavAnims clears .is-mn-layer-over");

    E.T.exitTodayView({ immediate: true, skipHash: true, rerender: false });
    E.T.enterTodayView("", { fromTopicReturn: true, navKind: "pop", skipHash: true });
    assert.equal(E.getEl("#v-collie").classList.contains("is-today-switching"), false, label + ": B3 tap Topic->Today switches instantaneously without .is-today-switching");
    E.T.exitTodayView({ immediate: true, skipHash: true, rerender: false });
    E.T.enterTodayView("", { fromTopicReturn: true, navKind: "pop", skipHash: true, swipeFrom: { x: 120, vw: 390, dur: 160 } });
    assert.equal(E.getEl("#v-collie").classList.contains("is-today-switching"), true, label + ": B3 edge-swipe Topic->Today paired pop adds .is-today-switching");
    assert.equal(sc.classList.contains("is-mn-layer-over"), true, label + ": B3 edge-swipe Topic->Today paired pop elevates .viewer.chatbg above #today-pane.is-mn-under");
    E.T.cancelAllMobNavAnims();
    assert.equal(E.getEl("#v-collie").classList.contains("is-today-switching"), false, label + ": B3 paired pop cleanup clears .is-today-switching");

    // 13) B4: Interrupting a secondary-view pop animation restores prevEl.hidden = true (no stuck stale view)
    const vAuto = E.getEl("#v-auto");
    vAuto.hidden = true;
    E.T.setView("collie");
    E.T.queueMobileRouteAnim("pop", { toMobDrawer: true });
    const startedRoutePop = E.T.consumeMobileRouteAnim("auto", "collie");
    assert.equal(startedRoutePop, true, label + ": B4 route pop animation starts");
    assert.equal(vAuto.hidden, false, label + ": B4 exiting #v-auto temporarily unhidden during pop");
    E.T.clearMobileRouteViewAnim();
    assert.equal(vAuto.hidden, true, label + ": B4 interrupting pop restores #v-auto.hidden = true");
  }
  console.log("OK: v0.5.2 Track 6 mobile home/nav contracts & runtime passed");
}

runAll().catch((err) => { console.error(err); process.exit(1); });
`

	out, err := runNodeScript(t, "", script, appJSPath, demoJSPath)
	if err != nil {
		t.Fatalf("Track 6 runtime test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "OK: v0.5.2 Track 6 mobile home/nav contracts & runtime passed") {
		t.Fatalf("unexpected output:\n%s", string(out))
	}
}
