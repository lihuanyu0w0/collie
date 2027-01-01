package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMobileModelSwitchRegressions(t *testing.T) {
	t.Parallel()

	// 1) CSS guardrails across both web/app.css and docs/demo/app.css:
	//    - No unguarded :hover on touch-device model/engine sheet rows (prevents sticky double-highlight on iOS WebKit).
	//    - Secondary-page toast clears the 56px mobile header so < Back stays tappable right after switching model.
	webCSS := string(AppCSS())
	demoCSSBytes, err := os.ReadFile(filepath.Join("..", "docs", "demo", "app.css"))
	if err != nil {
		t.Fatalf("read docs/demo/app.css: %v", err)
	}
	for _, pair := range [][2]string{{"web/app.css", webCSS}, {"docs/demo/app.css", string(demoCSSBytes)}} {
		label, css := pair[0], pair[1]
		for _, want := range []string{
			`.chp-pop.is-sheet-inline .model-opt:is(:active, :focus-visible, [aria-checked="true"])`,
			`.chp-pop .model-opt:focus-visible,`,
			`.chp-pop .model-opt:hover { background: var(--bg-2); }`,
			`.chp-pop .eff-opt:hover { color: var(--fg); background: var(--st-tint); }`,
			`.chp-maint-btn:hover { background: var(--bg-2); color: var(--fg); }`,
			`.chp-eng-opt:hover { background: var(--bg-2); }`,
			`.chp-eng-opt.is-preview:hover { background: var(--attn-soft); }`,
			`.spp-item:hover {`,
			`.spp-manage:hover {`,
			`inset: calc(env(safe-area-inset-top, 0px) + 64px)`,
		} {
			if !strings.Contains(css, want) {
				t.Fatalf("%s missing mobile model-switch CSS rule %q", label, want)
			}
		}
		for _, unwanted := range []string{
			`.chp-pop.is-sheet-inline .model-opt:is(:hover, :focus-visible, [aria-checked="true"])`,
			`.mob-sub-eng-opt:is(:hover, :active, :focus-visible, .is-current)`,
			`.chp-maint-btn:is(:hover, :focus-visible)`,
			".chp-eng-opt:hover,\n.chp-eng-opt:focus-visible",
			".chp-eng-opt.is-preview:hover,\n.chp-eng-opt.is-preview:focus-visible",
			".spp-item:hover,\n.spp-item:focus-visible",
			".hsp-manage:hover,\n.hsp-manage:focus-visible,\n.spp-manage:hover,\n.spp-manage:focus-visible",
		} {
			if strings.Contains(css, unwanted) {
				t.Fatalf("%s must not apply unguarded touch-sticky :hover selector %q", label, unwanted)
			}
		}
	}

	// 2) Runtime VM checks across both web/app.js and docs/demo/app.js.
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
  const set = new Set();
  return {
    add(...cs) { for (const c of cs) if (c) set.add(c); },
    remove(...cs) { for (const c of cs) set.delete(c); },
    toggle(c, f) { const on = f === undefined ? !set.has(c) : !!f; if (on) set.add(c); else set.delete(c); return on; },
    contains(c) { return set.has(c); },
    toString() { return [...set].join(" "); },
  };
}

function makeEl(id, tag = "DIV", resolver = null) {
  const attrs = new Map();
  const listeners = new Map();
  const el = {
    id, tagName: tag, nodeType: 1, hidden: false, disabled: false,
    textContent: "", innerHTML: "", value: "", title: "", style: {
      _p: new Map(),
      setProperty(k, v) { this._p.set(k, String(v)); this[k] = String(v); },
      removeProperty(k) { this._p.delete(k); delete this[k]; },
      getPropertyValue(k) { return this._p.get(k) || ""; },
    },
    dataset: {}, classList: makeClassList(), children: [],
    scrollTop: 0, scrollHeight: 400, clientHeight: 400, offsetWidth: 320, offsetHeight: 420,
    isConnected: true,
    _clicks: 0,
    _rect: { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    removeEventListener(type, fn) {
      const arr = listeners.get(type);
      if (!arr) return;
      const i = arr.indexOf(fn);
      if (i >= 0) arr.splice(i, 1);
    },
    dispatch(type, ev = {}) {
      ev.type = type;
      ev.target = ev.target || el;
      ev.currentTarget = el;
      ev.preventDefault = ev.preventDefault || (() => { ev.defaultPrevented = true; });
      ev.stopPropagation = ev.stopPropagation || (() => {});
      for (const fn of [...(listeners.get(type) || [])]) fn(ev);
      return ev;
    },
    click() { el._clicks++; el.dispatch("click", { detail: 1 }); },
    focus() {},
    blur() {},
    closest() { return null; },
    contains(n) { return n === el; },
    querySelector(s) { return resolver ? resolver(s) : makeEl(String(s || "").replace(/^[#.]/, "")); },
    querySelectorAll() { return []; },
    getBoundingClientRect() { return el._rect; },
    getAnimations() { return []; },
    matches() { return false; },
    append(...kids) { el.children.push(...kids); },
    after() {},
  };
  return el;
}

function buildHarness(appPath) {
  const src = fs.readFileSync(appPath, "utf8");
  const idx = src.lastIndexOf(marker);
  assert.ok(idx > 0, "boot marker missing in " + appPath);
  const exposed = src.slice(0, idx) + [
    "  window.__TEST = {",
    "    onbOpenHeadPop,",
    "    chpPickModel,",
    "    chpChooseEngine,",
    "    chpCancelEnginePreview,",
    "    positionChpPopJS,",
    "    clipClampIfNeeded,",
    "    setMobileDrawerOpen,",
    "    pushMobSheetPage,",
    "    popMobSheetPage,",
    "    getMobDrawerOpen() { return mobDrawerOpen; },",
    "    getMobSheetStack() { return getMobSheetStack(); },",
    "    getChpState() { return { chpOpen, chpInlineOpen, chpEnginePreview, chpPreviewModel, chpModelSaving }; },",
    "    setChpOpen(v) { chpOpen = !!v; },",
    "    setSup(next) { sup = Object.assign(sup, next); },",
    "    setModels(kind, info) { modelInfoResolved[kind + '@'] = info; chpModelsKind = kind; chpModelsInfo = info; },",
    "    setEngines(list) { chpEngines = list; chpEnginesLoaded = true; },",
    "    setSettingsBase(s) { chpSyncSettingsBase(s, sup.router); },",
    "    setView(v) { view = v; },",
    "  };",
    "})();",
  ].join("\n");

  const bySel = new Map();
  const getEl = (sel) => {
    if (!bySel.has(sel)) bySel.set(sel, makeEl(sel.replace(/^[#.]/, ""), "DIV", (s) => getEl(s)));
    return bySel.get(sel);
  };
  for (const s of [
    "#app", ".side", ".main", "#side-full", "#v-collie", "#collie-head-btn", "#collie-head-pop",
    "#collie-head-dot", "#collie-head-human", "#collie-head-eng", "#collie-head-model", "#collie-head-effort",
    "#mob-drawer-btn", "#mob-sheet-head-btn", "#mob-sheet-back", "#mob-sheet-subtitle",
    "#mob-sheet-pane-root", "#mob-sheet-root-scroll", "#mob-sheet-ctrl", "#mob-sheet-ctrl-clip",
    "#mob-sheet-ctrl-inner", "#mob-sheet-sub2", "#mob-sheet-sub2-scroll",
    "#mob-sheet-name", "#mob-sheet-dot", "#mob-sheet-state", "#mob-sheet-eng", "#mob-sheet-model", "#mob-sheet-ctx",
    "#toasts", "#today-pane", "#super-input",
  ]) getEl(s);

  let vw = 390, vh = 844;
  const body = makeEl("body", "BODY");
  body.classList.add("show-main");
  const docListeners = new Map();
  const doc = {
    body,
    hidden: false,
    documentElement: { dataset: {}, clientWidth: 390, clientHeight: 844, style: makeEl("html").style },
    activeElement: body,
    querySelector(s) { return getEl(s); },
    querySelectorAll() { return []; },
    getElementById(id) { return getEl("#" + id); },
    createElement(tag) { return makeEl("", tag.toUpperCase(), (s) => getEl(s)); },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    removeEventListener() {},
  };

  const historyStack = [{ state: {}, url: "http://127.0.0.1/#/collie" }];
  let histIdx = 0;
  const fetchCalls = [];
  const storage = new Map();

  const win = {
    innerWidth: vw,
    innerHeight: vh,
    document: doc,
    location: { href: "http://127.0.0.1/#/collie", hash: "#/collie", origin: "http://127.0.0.1", pathname: "/", search: "" },
    history: {
      get state() { return historyStack[histIdx].state; },
      pushState(st, _t, u) { historyStack.splice(histIdx + 1); historyStack.push({ state: st, url: u }); histIdx = historyStack.length - 1; },
      replaceState(st, _t, u) { historyStack[histIdx] = { state: st, url: u }; },
      back() { if (histIdx > 0) histIdx--; },
      go(d) { histIdx = Math.max(0, Math.min(historyStack.length - 1, histIdx + d)); },
    },
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: (k) => storage.delete(k),
    },
    navigator: { language: "zh-CN", languages: ["zh-CN"], userAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15" },
    matchMedia(q) {
      return {
        get matches() {
          if (q.includes("max-width: 760px")) return vw <= 760;
          if (q.includes("max-width: 1000px")) return vw <= 1000;
          if (q.includes("max-width: 1279px")) return vw <= 1279;
          if (q.includes("min-width: 1px")) return true;
          if (q.includes("pointer: coarse") || q.includes("hover: none")) return vw <= 760;
          return false;
        },
        addEventListener() {},
        removeEventListener() {},
      };
    },
    CSS: { supports: () => true, escape: (s) => String(s) },
    HTMLElement: function HTMLElement() {},
    Event: class Event { constructor(t) { this.type = t; } },
    CustomEvent: class CustomEvent { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
    dispatchEvent() {},
    MutationObserver: class { observe() {} disconnect() {} },
    EventSource: class { close() {} },
    AbortController: globalThis.AbortController,
    AbortSignal: globalThis.AbortSignal,
    URL: globalThis.URL,
    URLSearchParams: globalThis.URLSearchParams,
    Intl: globalThis.Intl,
    performance: { now: () => Date.now() },
    requestAnimationFrame: (fn) => { fn(); return 1; },
    cancelAnimationFrame() {},
    setTimeout: (fn) => { return 1; },
    clearTimeout() {},
    setInterval: () => 1,
    clearInterval() {},
    addEventListener() {},
    removeEventListener() {},
    getComputedStyle: () => ({ transitionDuration: "0s" }),
    fetch: async (url, init = {}) => {
      fetchCalls.push({ url, method: (init.method || "GET").toUpperCase(), body: init.body || "" });
      const u = String(url);
      if (u.includes("/api/super/settings")) {
        const parsed = init.body ? JSON.parse(init.body) : null;
        const s = parsed?.settings || { router_kind: "claude", router_model: "claude-sonnet-4-6", router_effort: "" };
        return { ok: true, status: 200, headers: new Map([["content-type", "application/json"]]), text: async () => JSON.stringify({ settings: s }) };
      }
      if (u.includes("/api/super/engines")) {
        return { ok: true, status: 200, headers: new Map([["content-type", "application/json"]]), text: async () => JSON.stringify({ engines: [{ kind: "claude", label: "Claude Code", installed: true }, { kind: "codex", label: "Codex", installed: true }] }) };
      }
      if (u.includes("/api/models")) {
        return { ok: true, status: 200, headers: new Map([["content-type", "application/json"]]), text: async () => JSON.stringify({ default: "gpt-5.4", models: [{ id: "gpt-5.4", label: "GPT-5.4" }], efforts: ["low", "medium", "high"] }) };
      }
      return { ok: true, status: 200, headers: new Map([["content-type", "application/json"]]), text: async () => JSON.stringify({ router: { kind: "claude", model: "claude-sonnet-4-6", alive: true, status: "idle" } }) };
    },
  };
  win.HTMLElement.prototype.popover = null;
  win.window = win;
  win.self = win;
  win.globalThis = win;
  win.Window = function Window() {};

  const ctx = vm.createContext(win);
  vm.runInContext(i18nSrc, ctx, { filename: "i18n.js" });
  vm.runInContext(exposed, ctx, { filename: appPath });

  return {
    T: win.__TEST,
    getEl,
    fetchCalls,
    historyStack,
    getHistIdx() { return histIdx; },
    setViewport(w, h) {
      vw = w; vh = h;
      win.innerWidth = w; win.innerHeight = h;
      doc.documentElement.clientWidth = w; doc.documentElement.clientHeight = h;
    },
  };
}

async function runSuite(label, appPath) {
  const E = buildHarness(appPath);
  const { T, getEl, fetchCalls } = E;
  T.setView("collie");
  T.setSup({ router: { kind: "claude", model: "claude-sonnet-4-6", alive: true, status: "idle", context: 32, rotate_at: 75 } });
  T.setModels("claude", {
    default: "claude-sonnet-4-6",
    models: [
      { id: "claude-sonnet-4-6", label: "Claude Sonnet 4.6" },
      { id: "claude-opus-4-6", label: "Claude Opus 4.6" },
    ],
    efforts: ["low", "medium", "high"],
  });
  T.setEngines([{ kind: "claude", label: "Claude Code", installed: true }, { kind: "codex", label: "Codex", installed: true }]);
  T.setSettingsBase({ router_kind: "claude", router_model: "claude-sonnet-4-6", router_effort: "" });

  // Case 1: onbOpenHeadPop() on mobile (390px) opens native mobile Collie control sheet
  // and preserves the 1-history-frame-per-depth invariant: [base, root, root>collie].
  const headBtn = getEl("#collie-head-btn");
  headBtn._clicks = 0;
  headBtn._rect = { left: 0, top: 0, right: 0, bottom: 0, width: 0, height: 0 };
  const histBefore = E.historyStack.length;
  T.onbOpenHeadPop();
  assert.equal(headBtn._clicks, 0, label + ": mobile onbOpenHeadPop must not click display:none #collie-head-btn");
  assert.equal(T.getMobDrawerOpen(), true, label + ": mobile onbOpenHeadPop opens mobile secondary page");
  assert.equal(T.getMobSheetStack().join(">"), "root>collie", label + ": mobile onbOpenHeadPop opens directly on Collie model sheet");
  assert.equal(E.historyStack.length, histBefore + 2, label + ": mobile onbOpenHeadPop pushes 1 history frame per depth (root + collie)");
  assert.equal((E.historyStack[histBefore].state?.collieMobPage?.stack || []).join(">"), "root", label + ": frame 1 records root stack");
  assert.equal((E.historyStack[histBefore + 1].state?.collieMobPage?.stack || []).join(">"), "root>collie", label + ": frame 2 records root>collie stack");
  assert.equal(T.getChpState().chpInlineOpen, true, label + ": mobile onbOpenHeadPop activates inline Collie controller");
  assert.ok(getEl("#mob-sheet-ctrl-inner").innerHTML.includes('data-pick-model="claude-opus-4-6"'), label + ": mobile Collie sheet renders live model options");

  // Case 2: Picking a model inside #mob-sheet-ctrl posts POST /api/super/settings and checks the new model.
  fetchCalls.length = 0;
  await T.chpPickModel("claude-opus-4-6");
  const postCall = fetchCalls.find((c) => c.method === "POST" && c.url.includes("/api/super/settings"));
  assert.ok(postCall, label + ": chpPickModel sends POST /api/super/settings");
  assert.equal(JSON.parse(postCall.body).settings.router_model, "claude-opus-4-6", label + ": POST payload carries selected router_model");
  assert.ok(getEl("#mob-sheet-ctrl-inner").innerHTML.includes('aria-checked="true" tabindex="0" data-pick-model="claude-opus-4-6"'), label + ": chosen model marked aria-checked=true");

  // Case 3: Previewing another engine then backing out / closing mobile sheet resets chpEnginePreview so reopening never traps model taps.
  await T.chpChooseEngine("codex");
  assert.equal(T.getChpState().chpEnginePreview, "codex", label + ": enters cross-engine preview");
  assert.ok(getEl("#mob-sheet-ctrl-inner").innerHTML.includes('data-preview-model='), label + ": preview renders data-preview-model rows");
  T.setMobileDrawerOpen(false, { immediate: true });
  assert.equal(T.getChpState().chpEnginePreview, "", label + ": closing mobile sheet clears unconfirmed chpEnginePreview");
  T.setMobileDrawerOpen(true, { restoreStack: ["root", "collie"] });
  assert.equal(T.getChpState().chpEnginePreview, "", label + ": reopening mobile sheet stays out of stale preview mode");
  assert.ok(getEl("#mob-sheet-ctrl-inner").innerHTML.includes('data-pick-model="claude-opus-4-6"'), label + ": reopened sheet renders live data-pick-model rows");
  T.setMobileDrawerOpen(false, { immediate: true });

  // Case 4: Fallback desktop popover positioning on 440px (431-760px) or hidden 0x0 anchor uses safe JS coordinates below header.
  E.setViewport(440, 956);
  const pop = getEl("#collie-head-pop");
  T.setChpOpen(true);
  T.clipClampIfNeeded();
  assert.equal(pop.classList.contains("is-js-pos"), true, label + ": 440px fallback uses JS fixed positioning");
  assert.ok(parseInt(pop.style.top, 10) >= 60, label + ": 0x0 hidden anchor falls back below 56px topbar (got top=" + pop.style.top + ")");
  T.setChpOpen(false);

  // Case 5: Desktop (>760px) onbOpenHeadPop() still delegates to #collie-head-btn.click().
  E.setViewport(1280, 800);
  headBtn._clicks = 0;
  T.onbOpenHeadPop();
  assert.equal(headBtn._clicks, 1, label + ": desktop onbOpenHeadPop clicks #collie-head-btn");
}

(async () => {
  await runSuite("web/app.js", process.argv[1]);
  await runSuite("docs/demo/app.js", process.argv[2]);
  console.log("OK: mobile model-switch regressions verified");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`

	out, err := runNodeScript(t, "", script, appJSPath, demoJSPath)
	if err != nil {
		t.Fatalf("mobile model switch regression test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "OK: mobile model-switch regressions verified") {
		t.Fatalf("unexpected output:\n%s", string(out))
	}
}
