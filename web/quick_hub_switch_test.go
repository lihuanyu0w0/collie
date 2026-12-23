package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQuickHubSwitcherContractsAndRuntime(t *testing.T) {
	t.Parallel()

	indexBytes, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	sideCSSBytes, err := os.ReadFile(filepath.Join("css", "07-header-onboarding-sidebar.css"))
	if err != nil {
		t.Fatalf("read web/css/07-header-onboarding-sidebar.css: %v", err)
	}
	devCSSBytes, err := os.ReadFile(filepath.Join("css", "03-responsive-views-pickers.css"))
	if err != nil {
		t.Fatalf("read web/css/03-responsive-views-pickers.css: %v", err)
	}
	i18nBytes, err := os.ReadFile("i18n.js")
	if err != nil {
		t.Fatalf("read web/i18n.js: %v", err)
	}
	demoHTMLBytes, err := os.ReadFile(filepath.Join("..", "docs", "demo", "index.html"))
	if err != nil {
		t.Fatalf("read docs/demo/index.html: %v", err)
	}
	demoCSSBytes, err := os.ReadFile(filepath.Join("..", "docs", "demo", "app.css"))
	if err != nil {
		t.Fatalf("read docs/demo/app.css: %v", err)
	}

	indexHTML := string(indexBytes)
	sideCSS := string(sideCSSBytes)
	devCSS := string(devCSSBytes)
	i18nJS := string(i18nBytes)

	// 1. Static placement (.side-head right + narrow rail + native popover), zero chat/notebook injection, and demo sync.
	sideHeadStart := strings.Index(indexHTML, `<header class="side-head">`)
	sideHeadEnd := strings.Index(indexHTML[sideHeadStart:], `</header>`)
	if sideHeadStart < 0 || sideHeadEnd < 0 {
		t.Fatal("web/index.html missing .side-head")
	}
	sideHeadHTML := indexHTML[sideHeadStart : sideHeadStart+sideHeadEnd]
	if !strings.Contains(sideHeadHTML, `id="hub-switch-btn"`) || !strings.Contains(sideHeadHTML, `hidden>`) {
		t.Fatalf(".side-head must mount hidden #hub-switch-btn: %s", sideHeadHTML)
	}
	srTopStart := strings.Index(indexHTML, `<div class="sr-top">`)
	srTopEnd := strings.Index(indexHTML[srTopStart:], `</div>`)
	if srTopStart < 0 || srTopEnd < 0 || !strings.Contains(indexHTML[srTopStart:srTopStart+srTopEnd], `id="rail-hub-btn"`) {
		t.Fatal("web/index.html .side-rail .sr-top must mount hidden #rail-hub-btn")
	}
	if !strings.Contains(indexHTML, `<div id="hub-switch-pop" class="hub-switch-pop" popover="auto" role="dialog"`) {
		t.Fatal("web/index.html missing native popover #hub-switch-pop")
	}
	for _, id := range []string{`id="hub-switch-btn"`, `id="rail-hub-btn"`, `id="hub-switch-pop"`} {
		if !strings.Contains(string(demoHTMLBytes), id) {
			t.Errorf("docs/demo/index.html out of sync: missing %s", id)
		}
	}

	// Zero injection into #v-collie or #notebook.
	for _, secID := range []string{`<section class="view" id="v-collie"`, `<aside class="notebook"`} {
		if idx := strings.Index(indexHTML, secID); idx >= 0 {
			end := strings.Index(indexHTML[idx+1:], secID[:2]+"/")
			if end > 0 {
				seg := indexHTML[idx : idx+1+end]
				if strings.Contains(seg, "hub-switch") || strings.Contains(seg, "hub-trig") {
					t.Errorf("%s must not inject hub switcher markup", secID)
				}
			}
		}
	}

	// Visual iron rules: shared 1px hairline border, zero shadow, pure GPU opacity fade without transform.
	popIdx := strings.Index(sideCSS, "#hub-switch-pop,\n#side-plugins-pop {")
	if popIdx < 0 {
		t.Fatal("07-header-onboarding-sidebar.css missing shared #hub-switch-pop, #side-plugins-pop rule")
	}
	popEnd := strings.Index(sideCSS[popIdx:], "}")
	popRule := sideCSS[popIdx : popIdx+popEnd+1]
	for _, want := range []string{
		"display: none;",
		"inset: auto;",
		"border: 1px solid var(--line-2);",
		"box-shadow: none;",
		"background: var(--bg);",
		"z-index: var(--z-popover-fallback);",
		"opacity: 0;",
		"transition-property: opacity, display, overlay;",
		"transition-behavior: allow-discrete;",
	} {
		if !strings.Contains(popRule, want) {
			t.Errorf("#hub-switch-pop shared shell rule missing %q:\n%s", want, popRule)
		}
	}
	if strings.Contains(popRule, "transform") {
		t.Errorf("#hub-switch-pop must use pure opacity fade without transform:\n%s", popRule)
	}
	for _, want := range []string{
		".hub-trig[hidden], .sr-hub-btn[hidden] { display: none; }",
		".hub-trig:hover, .hub-trig[aria-expanded=\"true\"], .hub-trig:focus-visible { background: var(--st-tint); color: var(--fg); border-color: transparent; }",
		".sr-hub-btn { border: 1px solid transparent; background: transparent; color: var(--fg-2); }",
		".sr-hub-btn:hover, .sr-hub-btn[aria-expanded=\"true\"], .sr-hub-btn:focus-visible { background: var(--st-tint); color: var(--fg); border-color: transparent; }",
		"#hub-switch-pop:is(:popover-open, .\\:popover-open)",
		"#hub-switch-pop::backdrop",
	} {
		if !strings.Contains(sideCSS, want) {
			t.Errorf("07-header-onboarding-sidebar.css missing %q", want)
		}
		if !strings.Contains(string(demoCSSBytes), want) {
			t.Errorf("docs/demo/app.css out of sync (missing %q)", want)
		}
	}
	trigIdx := strings.Index(sideCSS, "\n.hub-trig {")
	if trigIdx < 0 {
		t.Fatal("07-header-onboarding-sidebar.css missing base .hub-trig rule")
	}
	trigEnd := strings.Index(sideCSS[trigIdx:], "}")
	trigRule := sideCSS[trigIdx : trigIdx+trigEnd+1]
	for _, want := range []string{"border: 1px solid transparent;", "background: transparent;"} {
		if !strings.Contains(trigRule, want) {
			t.Errorf(".hub-trig default rule must stay borderless & transparent (missing %q):\n%s", want, trigRule)
		}
	}
	for _, want := range []string{".dev-hub-open", ".dev-hub-ext", ".hub-add-mutual"} {
		if !strings.Contains(devCSS, want) {
			t.Errorf("03-responsive-views-pickers.css missing %q", want)
		}
		if !strings.Contains(string(demoCSSBytes), want) {
			t.Errorf("docs/demo/app.css out of sync (missing %q)", want)
		}
	}

	// Anti-TDZ & slim hygiene: hoisted functions present, removed stale cache/comment absent.
	appJSStr := string(AppJS())
	panelsJSStr := string(AppPanelsJS())
	for _, hoisted := range []string{
		"function parseSafeHubUrl(",
		"function currentHubBaseUrl(",
		"function captureReturnHubFromURL(",
		"function effectiveSwitchHubs(",
		"function currentHubDisplayName(",
		"function formatHubPwaShortName(",
		"function renderHubSwitcher(",
		"function openHubSwitchPop(",
		"function closeHubSwitchPop(",
		"function resetHubSwitchState(",
		"async function switchToHub(",
		"function handleHubSwitchClick(",
	} {
		if !strings.Contains(appJSStr, hoisted) {
			t.Errorf("web/app.js must declare %q as hoisted function to prevent TDZ", hoisted)
		}
	}
	for _, hoisted := range []string{
		"function localHubCandidatesForPeer(",
		"function resolveLocalHubUrlForPeer(",
		"async function registerLocalHubOnPeer(",
	} {
		if !strings.Contains(panelsJSStr, hoisted) {
			t.Errorf("web/app-panels.js must declare %q as hoisted function", hoisted)
		}
	}
	allJSStr := appJSStr + "\n" + panelsJSStr
	for _, forbidden := range []string{
		"HUB_PAIRED_ORIGINS_KEY",
		"hubPairedOrigins",
		"shouldMintHubPairCode",
		"Plan A: pure frontend",
	} {
		if strings.Contains(allJSStr, forbidden) {
			t.Errorf("web app bundles must not contain removed artifact %q", forbidden)
		}
	}

	// Bilingual i18n parity check (each key once in D.zh and once in D.en).
	for _, k := range []string{
		"hub.switchAria",
		"hub.switchTitle",
		"hub.switchBtnTitle",
		"hub.count",
		"hub.open",
		"hub.openAria",
		"hub.openNewTabAria",
		"hub.returnTag",
		"hub.returnAria",
		"hub.manage",
		"hub.invalidUrl",
		"hub.pairFallback",
		"hub.noTokenFallback",
		"hub.popupBlocked",
		"dev.addHubMutual",
		"dev.addedHubMutualOk",
		"dev.addedHubMutualNoUrl",
		"dev.addedHubMutualMixed",
		"dev.addedHubMutualOldPeer",
		"dev.addedHubMutualFailed",
	} {
		if n := strings.Count(i18nJS, `"`+k+`":`); n != 2 {
			t.Errorf("i18n key %s must appear once in D.zh and once in D.en, got %d", k, n)
		}
	}

	// 2. Runtime Node VM behavioral tests against assembled web/app.js.
	tmpDir := t.TempDir()
	appJSPath := filepath.Join(tmpDir, "app.js")
	panelsJSPath := filepath.Join(tmpDir, "app-panels.js")
	if err := os.WriteFile(appJSPath, AppJS(), 0o600); err != nil {
		t.Fatalf("write app.js: %v", err)
	}
	if err := os.WriteFile(panelsJSPath, AppPanelsJS(), 0o600); err != nil {
		t.Fatalf("write app-panels.js: %v", err)
	}

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const appSrc = fs.readFileSync(process.argv[1], "utf8");
const panelsSrc = fs.readFileSync(process.argv[2], "utf8");
const i18nSrc = fs.readFileSync(path.join(process.cwd(), "i18n.js"), "utf8");
const marker = "  boot();\n})();";
assert.equal(appSrc.includes(marker), true, "app.js keeps boot marker");

function makeClassList() {
  const s = new Set();
  return {
    add: (...xs) => xs.forEach((x) => x && s.add(x)),
    remove: (...xs) => xs.forEach((x) => s.delete(x)),
    toggle: (x, f) => {
      const on = f === undefined ? !s.has(x) : !!f;
      if (on) s.add(x); else s.delete(x);
      return on;
    },
    contains: (x) => s.has(x),
    toString: () => [...s].join(" "),
  };
}

let focusedId = "";
let docActive = null;

function makeEl(id, tag = "div") {
  const attrs = new Map();
  const listeners = new Map();
  const cl = makeClassList();
  let _html = "";
  let _text = "";
  let _hidden = id === "hub-switch-btn" || id === "rail-hub-btn";
  let _popOpen = false;
  let _rect = { left: 120, right: 268, top: 14, bottom: 42, width: 148, height: 28 };
  const el = {
    id,
    tagName: tag.toUpperCase(),
    nodeType: 1,
    isConnected: true,
    dataset: {},
    style: {},
    value: "",
    checked: false,
    disabled: false,
    title: "",
    clientHeight: 0,
    scrollHeight: 0,
    scrollTop: 0,
    children: [],
    get className() { return cl.toString(); },
    set className(v) {
      for (const cur of cl.toString().split(/\s+/).filter(Boolean)) cl.remove(cur);
      for (const nxt of String(v || "").split(/\s+/).filter(Boolean)) cl.add(nxt);
    },
    classList: cl,
    get hidden() { return _hidden; },
    set hidden(v) { _hidden = !!v; },
    get innerHTML() { return _html; },
    set innerHTML(v) { _html = String(v ?? ""); },
    get textContent() { return _text; },
    set textContent(v) { _text = String(v ?? ""); },
    setAttribute(k, v) { attrs.set(String(k), String(v)); },
    getAttribute(k) { return attrs.has(String(k)) ? attrs.get(String(k)) : null; },
    removeAttribute(k) { attrs.delete(String(k)); },
    hasAttribute(k) { return attrs.has(String(k)); },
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
      const res = [];
      for (const fn of [...(listeners.get(type) || [])]) res.push(fn(ev));
      return Promise.all(res);
    },
    showPopover() {
      _popOpen = true;
      cl.add(":popover-open");
      el.dispatch("toggle", { newState: "open", oldState: "closed" });
    },
    hidePopover() {
      _popOpen = false;
      cl.remove(":popover-open");
      el.dispatch("toggle", { newState: "closed", oldState: "open" });
    },
    matches(sel) {
      if (sel === ":popover-open") return _popOpen;
      return false;
    },
    contains(other) { return other === el; },
    closest(sel) {
      if (el._closest && el._closest[sel]) return el._closest[sel];
      if (sel === "button" && el.tagName === "BUTTON") return el;
      return null;
    },
    focus() { focusedId = el.id || el.tagName; docActive = el; },
    blur() { if (docActive === el) docActive = null; },
    getBoundingClientRect() { return _rect; },
    _setRect(r) { _rect = r; },
    querySelector(sel) {
      if (el._qs && Object.prototype.hasOwnProperty.call(el._qs, sel)) return el._qs[sel];
      if (!el._qs) el._qs = {};
      el._qs[sel] = makeEl("", "div");
      return el._qs[sel];
    },
    querySelectorAll(sel) {
      if (el._qsa && Object.prototype.hasOwnProperty.call(el._qsa, sel)) return el._qsa[sel];
      return [];
    },
    append() {}, remove() {},
  };
  Object.defineProperty(el, Symbol.for("nodejs.util.inspect.custom"), { value: () => "<DomNode #" + (id || tag) + ">" });
  return el;
}

const elMap = new Map();
const getEl = (sel) => {
  const key = String(sel || "").replace(/^#/, "");
  if (!elMap.has(key)) elMap.set(key, makeEl(key, key.endsWith("-btn") ? "button" : "div"));
  return elMap.get(key);
};
const appleTitleMeta = makeEl("meta-apple-title", "meta");
appleTitleMeta.setAttribute("content", "Collie");
getEl("#super-thread").parentElement = getEl("#v-collie-viewer");

const docListeners = new Map();
const winListeners = new Map();
const storage = new Map();
const sessStorage = new Map();
const replaceStateLog = [];
const eventSourceLog = [];
const toasts = [];
const navHistory = [];
const openedTabs = [];
const fetchLog = [];
let standaloneMode = false;
let narrowMode = false;
let blockPopup = false;
let remoteHubsResp = [];
let mockStateMachine = { id: "", name: "raw-box", alias: "云端开发机", local: true, online: true };
let pairNewDeferred = null;
let pairNewBehavior = { ok: true, status: 200, body: { code: "PAIR7788" } };
let registerBehavior = { ok: true, status: 200, body: { ok: true, existed: false, hub: { key: "ha1", name: "cloud-devbox", url: "https://devbox.example.com" } } };
let localPairRedeemBehavior = { ok: true, status: 200, body: { ok: true, id: "dev_peer_1", token: "tok-local-for-b" } };

const locObj = {
  origin: "https://devbox.example.com",
  host: "devbox.example.com",
  hostname: "devbox.example.com",
  protocol: "https:",
  pathname: "/",
  search: "",
  hash: "#/collie",
  href: "https://devbox.example.com/#/collie",
  assign(u) { navHistory.push({ kind: "assign", url: String(u) }); },
  replace(u) { navHistory.push({ kind: "replace", url: String(u) }); },
  reload() {},
};
function setLocUrl(raw) {
  const u = new URL(raw);
  locObj.origin = u.origin;
  locObj.host = u.host;
  locObj.hostname = u.hostname;
  locObj.protocol = u.protocol;
  locObj.pathname = u.pathname;
  locObj.search = u.search;
  locObj.hash = u.hash;
  locObj.href = u.href;
}

const doc = {
  documentElement: makeEl("html", "html"),
  body: makeEl("body", "body"),
  title: "Collie",
  hidden: false,
  visibilityState: "visible",
  get activeElement() { return docActive; },
  set activeElement(v) { docActive = v; },
  getElementById: (id) => getEl(id),
  querySelector: (sel) => {
    if (sel === 'meta[name="apple-mobile-web-app-title"]') return appleTitleMeta;
    if (sel === "dialog[open]") return null;
    return getEl(sel);
  },
  querySelectorAll: () => [],
  createElement: (tag) => makeEl("", tag),
  addEventListener(type, fn) {
    if (!docListeners.has(type)) docListeners.set(type, []);
    docListeners.get(type).push(fn);
  },
  removeEventListener() {},
};
doc.documentElement.lang = "zh-CN";
doc.documentElement.dataset.lang = "zh";
doc.documentElement.style.setProperty = () => {};

const i18nCtx = {
  navigator: { language: "zh-CN", languages: ["zh-CN"] },
  localStorage: {
    getItem: (k) => (storage.has(k) ? storage.get(k) : null),
    setItem: (k, v) => storage.set(k, String(v)),
    removeItem: (k) => storage.delete(k),
  },
  document: doc,
  addEventListener() {}, dispatchEvent() {},
  console, Math, Date, JSON, Set, Map, RegExp, Object, Array, String, Number, Boolean, Error,
  Intl: { DateTimeFormat: function () { return { resolvedOptions: () => ({ locale: "zh-CN" }) }; } },
};
i18nCtx.window = i18nCtx; i18nCtx.globalThis = i18nCtx;
vm.runInNewContext(i18nSrc, i18nCtx, { filename: "web/i18n.js" });

function FakeHTMLElement() {}
FakeHTMLElement.prototype.popover = null;

const ctx = {
  console, Math, Date, JSON, Set, Map, RegExp, Object, Array, String, Number, Boolean, Error, Promise, Proxy,
  URL, URLSearchParams, encodeURIComponent, decodeURIComponent, queueMicrotask, AbortController, DOMException,
  setTimeout: () => 1, clearTimeout() {}, setInterval: () => 1, clearInterval() {},
  requestAnimationFrame: (fn) => { fn(Date.now()); return 1; }, cancelAnimationFrame() {},
  performance: { now: () => Date.now() },
  navigator: {
    userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 Safari/605.1.15",
    language: "zh-CN", languages: ["zh-CN"],
    get standalone() { return standaloneMode; },
  },
  innerWidth: 1440, innerHeight: 900,
  HTMLElement: FakeHTMLElement,
  HTMLDialogElement: { prototype: {} },
  CSS: { escape: (s) => String(s), supports: () => true },
  Event: class Event { constructor(t) { this.type = t; } },
  CustomEvent: class CustomEvent { constructor(t, d) { this.type = t; this.detail = d?.detail; } },
  EventSource: class {
    constructor(u) { this.url = String(u); this.readyState = 1; eventSourceLog.push(this.url); }
    addEventListener() {}
    close() { this.readyState = 2; }
  },
  ResizeObserver: class { observe() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} disconnect() {} },
  Notification: class { static permission = "default"; static async requestPermission() { return "default"; } },
  location: locObj,
  history: {
    state: null,
    replaceState(st, title, url) {
      replaceStateLog.push(String(url));
      try { if (url !== undefined && url !== "") setLocUrl(new URL(String(url), locObj.href).toString()); } catch {}
    },
    pushState() {},
    back() {},
  },
  document: doc,
  CollieI18n: i18nCtx.CollieI18n,
  localStorage: {
    getItem: (k) => (storage.has(k) ? storage.get(k) : null),
    setItem: (k, v) => storage.set(k, String(v)),
    removeItem: (k) => storage.delete(k),
  },
  sessionStorage: {
    getItem: (k) => (sessStorage.has(k) ? sessStorage.get(k) : null),
    setItem: (k, v) => sessStorage.set(k, String(v)),
    removeItem: (k) => sessStorage.delete(k),
  },
  matchMedia: (q) => ({
    matches: (String(q).includes("max-width: 760px") && narrowMode) || (String(q).includes("display-mode: standalone") && standaloneMode),
    addEventListener() {},
  }),
  getComputedStyle: () => ({ getPropertyValue: () => "" }),
  addEventListener(type, fn) {
    if (!winListeners.has(type)) winListeners.set(type, []);
    winListeners.get(type).push(fn);
  },
  removeEventListener() {},
  dispatchEvent(ev) {
    for (const fn of winListeners.get(ev?.type) || []) fn(ev);
  },
  open(url, target, features) {
    const rec = {
      url: String(url),
      target: String(target || ""),
      features: String(features || ""),
      opener: ctx,
      closed: false,
      navs: [],
      fetchCountAtOpen: fetchLog.length,
    };
    rec.location = {
      replace(u) { rec.navs.push({ kind: "replace", url: String(u) }); },
      assign(u) { rec.navs.push({ kind: "assign", url: String(u) }); },
      set href(u) { rec.navs.push({ kind: "href", url: String(u) }); },
    };
    openedTabs.push(rec);
    if (blockPopup) return null;
    if (String(features || "").includes("noopener")) return null;
    return rec;
  },
  fetch: async (url, init = {}) => {
    const u = String(url);
    const method = String(init.method || "GET").toUpperCase();
    const headers = init.headers || {};
    const body = init.body ? JSON.parse(init.body) : null;
    fetchLog.push({ url: u, method, headers, credentials: init.credentials || "", body });

    if (u.endsWith("/api/pair/new") && u.startsWith("http")) {
      if (pairNewDeferred) await pairNewDeferred;
      if (pairNewBehavior.throwErr) throw new Error(pairNewBehavior.throwErr);
      return {
        ok: pairNewBehavior.ok,
        status: pairNewBehavior.status,
        headers: { get: () => "application/json" },
        json: async () => pairNewBehavior.body,
        text: async () => JSON.stringify(pairNewBehavior.body),
      };
    }
    if (u === "/api/pair/new") {
      const b = { code: "LOCAL999", expires: new Date(Date.now() + 600000).toISOString(), kind: "browser" };
      return { ok: true, status: 200, headers: { get: () => "application/json" }, json: async () => b, text: async () => JSON.stringify(b) };
    }
    if (u === "/api/pair") {
      return {
        ok: localPairRedeemBehavior.ok,
        status: localPairRedeemBehavior.status,
        headers: { get: () => "application/json" },
        json: async () => localPairRedeemBehavior.body,
        text: async () => JSON.stringify(localPairRedeemBehavior.body),
      };
    }
    if (u.endsWith("/api/hubs/register")) {
      if (registerBehavior.throwErr) throw new Error(registerBehavior.throwErr);
      return {
        ok: registerBehavior.ok,
        status: registerBehavior.status,
        headers: { get: () => "application/json" },
        json: async () => registerBehavior.body,
        text: async () => JSON.stringify(registerBehavior.body),
      };
    }
    if (u === "/api/session") {
      return { ok: true, status: 200, headers: { get: () => "application/json" }, json: async () => ({ ok: true }), text: async () => '{"ok":true}' };
    }
    if (u === "/api/super") {
      const b = { router: { status: "asleep" }, entries: [], workers: [], queued: 0 };
      return { ok: true, status: 200, headers: { get: () => "application/json" }, json: async () => b, text: async () => JSON.stringify(b) };
    }
    if (u === "/api/state") {
      const b = { ok: true, machines: [mockStateMachine], agents: [], shells: [] };
      return { ok: true, status: 200, headers: { get: () => "application/json" }, json: async () => b, text: async () => JSON.stringify(b) };
    }
    if (u === "/api/hubs") {
      const b = { hubs: remoteHubsResp };
      return { ok: true, status: 200, headers: { get: () => "application/json" }, json: async () => b, text: async () => JSON.stringify(b) };
    }
    if (u === "/api/devices") {
      const b = { hub: { name: "devbox", version: "0.4.17", herdr: true, agents: [] }, devices: [], addresses: [locObj.origin] };
      return { ok: true, status: 200, headers: { get: () => "application/json" }, json: async () => b, text: async () => JSON.stringify(b) };
    }
    if (u.startsWith("/api/devices/") && u.endsWith("/delete")) {
      return { ok: true, status: 200, headers: { get: () => "application/json" }, json: async () => ({ ok: true }), text: async () => '{"ok":true}' };
    }
    return { ok: true, status: 200, headers: { get: () => "application/json" }, json: async () => ({ ok: true }), text: async () => '{"ok":true}' };
  },
};
ctx.window = ctx; ctx.globalThis = ctx;

const hook = [
  '  const __origToast = toast; toast = (m, k) => { globalThis.__toasts.push({ msg: String(m || ""), kind: String(k || "") }); return __origToast(m, k); };',
  '  globalThis.__hubTest = {',
  '    getHubs: () => hubs,',
  '    setHubs: (list) => { hubs = list; },',
  '    setBooted: (v) => { booted = !!v; cachePreAuth = false; },',
  '    setView: (v) => { view = v; },',
  '    setLocalMachines: (ms) => { localState = { ...localState, ok: true, machines: ms }; },',
  '    setRemoteOnline: (k, online) => { remote.set(k, { online }); },',
  '    getRemote: (k) => remote.get(k),',
  '    setDevAddr: (a) => { devAddr = a; },',
  '    setDevPayload: (p) => { devPayload = p; },',
  '    mountAppPanelsIfRegistered,',
  '    parseSafeHubUrl, currentHubBaseUrl, currentHubDisplayName, formatHubPwaShortName,',
  '    readReturnHub, writeReturnHub, clearReturnHub, captureReturnHubFromURL, appendFromHubParams, effectiveSwitchHubs,',
  '    renderHubSwitcher, openHubSwitchPop, closeHubSwitchPop, resetHubSwitchState, isHubSwitchPopOpen,',
  '    switchToHub, handleHubSwitchClick, connectHub, loadHubs, resumeStream, boot,',
  '  };',
  '})();',
].join("\n");

ctx.__toasts = toasts;
vm.runInNewContext(appSrc.replace(marker, hook), ctx, { filename: "web/app.js" });
vm.runInNewContext(
  panelsSrc.replace(
    "  return __panelsExport;\n};",
    "  Object.assign(globalThis.__hubTest, { localHubCandidatesForPeer, resolveLocalHubUrlForPeer, registerLocalHubOnPeer, openDevices });\n  return __panelsExport;\n};"
  ),
  ctx,
  { filename: "web/app-panels.js" }
);
const T = ctx.__hubTest;
T.mountAppPanelsIfRegistered();

(async () => {
  // ── 1. URL safety validation ──────────────────────────────────────────────
  assert.equal(T.parseSafeHubUrl("https://devbox.example.com/"), "https://devbox.example.com");
  assert.equal(T.parseSafeHubUrl("http://192.168.1.20:7788/sub/?pair=LEAK#frag"), "http://192.168.1.20:7788/sub");
  assert.equal(T.parseSafeHubUrl("http://[::1]:7788"), "http://[::1]:7788");
  assert.equal(T.parseSafeHubUrl("javascript:alert(1)"), "");
  assert.equal(T.parseSafeHubUrl("data:text/html,<script>1</script>"), "");
  assert.equal(T.parseSafeHubUrl("vbscript:msgbox(1)"), "");
  assert.equal(T.parseSafeHubUrl("file:///etc/passwd"), "");
  assert.equal(T.parseSafeHubUrl("https://user:pass@example.com"), "");
  assert.equal(T.parseSafeHubUrl("//evil.example.com"), "");

  // ── 2. Single Hub: 0 presence, triggers stay hidden ───────────────────────
  const btn = getEl("#hub-switch-btn");
  const railBtn = getEl("#rail-hub-btn");
  const pop = getEl("#hub-switch-pop");
  T.setLocalMachines([{ id: "", name: "raw-box", alias: "", local: true, online: true }]);
  T.setHubs([]);
  T.renderHubSwitcher();
  assert.equal(btn.hidden, true, "single hub keeps #hub-switch-btn hidden");
  assert.equal(railBtn.hidden, true, "single hub keeps #rail-hub-btn hidden");
  assert.equal(appleTitleMeta.getAttribute("content"), "Collie", "unaliased hub keeps apple-mobile-web-app-title=Collie");
  T.openHubSwitchPop(btn);
  assert.equal(T.isHubSwitchPopOpen(), false, "popover must not open with 0 other hubs");

  // ── 3. Multi Hub: pill + rail icon visible, alias preference, XSS escaping ─
  T.setLocalMachines([{ id: "", name: "raw-box", alias: "云端开发机", local: true, online: true }]);
  T.setHubs([
    { key: "h1", name: "home-mini", url: "https://home.example.com", token: "tok-home" },
    { key: "h2", name: "gpu<script>1</script>", url: "https://gpu.example.com:7788", token: "tok-gpu" },
    { key: "h3", name: "evil-hub", url: "javascript:alert(1)", token: "tok-evil" },
  ]);
  T.setRemoteOnline("h1", true);
  T.setRemoteOnline("h2", false);
  T.renderHubSwitcher();

  assert.equal(btn.hidden, false, "multi hub reveals #hub-switch-btn");
  assert.equal(railBtn.hidden, false, "multi hub reveals #rail-hub-btn");
  assert.equal(getEl("#hub-switch-lbl").textContent, "云端开发机", "pill prefers local hub alias");
  assert.equal(appleTitleMeta.getAttribute("content"), "Collie · 云端开发机", "aliased hub syncs apple-mobile-web-app-title");

  // Click #hub-switch-btn opens Popover and renders all hubs with XSS escaping & unsafe-URL blocking.
  await btn.dispatch("click", { detail: 1, stopPropagation() {} });
  assert.equal(T.isHubSwitchPopOpen(), true, "clicking #hub-switch-btn opens #hub-switch-pop");
  assert.equal(btn.getAttribute("aria-expanded"), "true", "trigger aria-expanded=true when open");
  assert.equal(pop.innerHTML.includes("云端开发机"), true, "popover lists current hub");
  assert.equal(pop.innerHTML.includes('aria-current="true"'), true, "current hub row marks aria-current=true");
  assert.equal(pop.innerHTML.includes('class="hsp-chk"'), true, "current hub row renders checkmark");
  const curRowMatch = pop.innerHTML.match(/<li class="hsp-item is-cur">[\s\S]*?<\/li>/);
  assert.equal(!!curRowMatch, true, "popover renders .hsp-item.is-cur row");
  assert.equal(curRowMatch[0].includes("hsp-tag"), false, "current hub row omits redundant bordered tag next to checkmark");
  assert.equal(pop.innerHTML.includes("home-mini"), true, "popover lists online remote hub");
  assert.equal(pop.innerHTML.includes('<span class="hsp-tag">离线</span>'), true, "offline remote hub still shows status tag");
  assert.equal(pop.innerHTML.includes('<span class="hsp-tag">链接无效</span>'), true, "invalid URL hub still shows status tag");
  assert.equal(pop.innerHTML.includes("gpu&lt;script&gt;1&lt;/script&gt;"), true, "popover strictly escapes HTML in hub names");
  assert.equal(pop.innerHTML.includes("<script>"), false, "no raw script tag in popover HTML");
  assert.equal(pop.innerHTML.includes("javascript:"), false, "unsafe javascript: URL never enters popover markup or href");
  assert.equal(pop.innerHTML.includes('data-hub-switch="h3"'), false, "unsafe hub row is never clickable");
  assert.equal(pop.innerHTML.includes('id="hsp-manage-link" href="#/devices"'), true, "popover renders Manage Hubs footer link");

  // Live SSE online status flip updates open popover in place.
  T.setRemoteOnline("h2", true);
  T.renderHubSwitcher();
  assert.equal(pop.innerHTML.includes('data-hub-switch="h2"'), true, "open popover stays rendered after online update");

  // Second click on #hub-switch-btn toggles closed via pointerdown guard.
  await btn.dispatch("pointerdown", { isPrimary: true, pointerType: "mouse", button: 0 });
  await btn.dispatch("click", { detail: 1, stopPropagation() {} });
  assert.equal(T.isHubSwitchPopOpen(), false, "second click closes #hub-switch-pop");
  assert.equal(btn.getAttribute("aria-expanded"), "false", "aria-expanded resets to false");

  // Narrow rail trigger opens Popover and Escape closes + restores focus.
  railBtn._setRect({ left: 10, right: 44, top: 52, bottom: 86, width: 34, height: 34 });
  await railBtn.dispatch("click", { detail: 0, stopPropagation() {} });
  assert.equal(T.isHubSwitchPopOpen(), true, "clicking #rail-hub-btn opens #hub-switch-pop");
  assert.equal(railBtn.getAttribute("aria-expanded"), "true");
  focusedId = "";
  await pop.dispatch("keydown", { key: "Escape", preventDefault() {}, stopPropagation() {} });
  assert.equal(T.isHubSwitchPopOpen(), false, "Escape closes popover");
  assert.equal(focusedId, "rail-hub-btn", "Escape restores focus to narrow rail trigger");

  // Keyboard navigation (ArrowDown / Home / End) moves focus across items.
  await btn.dispatch("click", { detail: 1, stopPropagation() {} });
  const k1 = makeEl("item-1", "button");
  const k2 = makeEl("item-2", "a");
  const k3 = makeEl("hsp-manage-link", "a");
  pop._qsa = { ".hsp-row:not([disabled]), .hsp-ext, #hsp-manage-link": [k1, k2, k3] };
  docActive = k1;
  await pop.dispatch("keydown", { key: "ArrowDown", preventDefault() {}, stopPropagation() {} });
  assert.equal(focusedId, "item-2", "ArrowDown moves focus to next item");
  await pop.dispatch("keydown", { key: "End", preventDefault() {}, stopPropagation() {} });
  assert.equal(focusedId, "hsp-manage-link", "End moves focus to last item");
  await pop.dispatch("keydown", { key: "Home", preventDefault() {}, stopPropagation() {} });
  assert.equal(focusedId, "item-1", "Home moves focus to first item");
  T.closeHubSwitchPop();

  // ── 4. On-demand passwordless switch: ALWAYS mints fresh ?pair= across origins ─
  const expectedFromQS = "from_hub=https%3A%2F%2Fdevbox.example.com&from_name=%E4%BA%91%E7%AB%AF%E5%BC%80%E5%8F%91%E6%9C%BA";
  navHistory.length = 0;
  fetchLog.length = 0;
  toasts.length = 0;
  const hubHome = { key: "h1", name: "home-mini", url: "https://home.example.com", token: "tok-home" };
  const rFirst = await T.switchToHub(hubHome, { newTab: false });
  assert.equal(rFirst.ok, true);
  assert.equal(rFirst.mode, "pair", "first cross-hub visit mints pair code");
  assert.equal(fetchLog.length, 1);
  assert.equal(fetchLog[0].url, "https://home.example.com/api/pair/new");
  assert.equal(fetchLog[0].headers.Authorization, "Bearer tok-home");
  assert.equal(fetchLog[0].credentials, "omit");
  assert.equal(navHistory[0].url, "https://home.example.com/?pair=PAIR7788&" + expectedFromQS, "same-tab switch attaches safe from_hub and from_name");
  assert.equal(storage.has("hubPairedOrigins"), false, "must never persist fake hubPairedOrigins auth cache");

  // Second visit on desktop ALSO mints fresh one-time ?pair= (never gets stuck after cleared cookies / incognito / revoked token).
  navHistory.length = 0;
  fetchLog.length = 0;
  const rSecond = await T.switchToHub(hubHome, { newTab: false });
  assert.equal(rSecond.mode, "pair", "subsequent cross-hub visits always mint fresh pair code");
  assert.equal(fetchLog.length, 1);
  assert.equal(navHistory[0].url, "https://home.example.com/?pair=PAIR7788&" + expectedFromQS);

  // Same-origin switch navigates directly without calling /api/pair/new or appending from_hub.
  navHistory.length = 0;
  fetchLog.length = 0;
  const rSame = await T.switchToHub({ key: "h0", name: "self", url: "https://devbox.example.com", token: "tok-self" }, { newTab: false });
  assert.equal(rSame.mode, "direct", "same-origin switch skips /api/pair/new");
  assert.equal(fetchLog.length, 0);
  assert.equal(navHistory[0].url, "https://devbox.example.com");

  // Same-origin different subpath is NOT treated as same hub: mints pair code & attaches subpath from_hub.
  setLocUrl("https://gw.example.com/hub-a/#/collie");
  navHistory.length = 0;
  fetchLog.length = 0;
  const rSubPeer = await T.switchToHub({ key: "hsub", name: "Hub B", url: "https://gw.example.com/hub-b", token: "tok-b" }, { newTab: false });
  assert.equal(rSubPeer.mode, "pair", "same-origin different subpath must still mint pair code");
  assert.equal(fetchLog.length, 1);
  assert.equal(fetchLog[0].url, "https://gw.example.com/hub-b/api/pair/new");
  assert.equal(navHistory[0].url, "https://gw.example.com/hub-b/?pair=PAIR7788&from_hub=https%3A%2F%2Fgw.example.com%2Fhub-a&from_name=%E4%BA%91%E7%AB%AF%E5%BC%80%E5%8F%91%E6%9C%BA");
  navHistory.length = 0;
  fetchLog.length = 0;
  const rSubSelf = await T.switchToHub({ key: "hself", name: "Hub A", url: "https://gw.example.com/hub-a/", token: "tok-a" }, { newTab: false });
  assert.equal(rSubSelf.mode, "direct", "same-origin same subpath skips /api/pair/new");
  assert.equal(fetchLog.length, 0);
  assert.equal(navHistory[0].url, "https://gw.example.com/hub-a");
  setLocUrl("https://devbox.example.com/#/collie");

  // ── 5. New tab Safari/WebKit sync window.open("about:blank", "_blank") ───
  openedTabs.length = 0;
  fetchLog.length = 0;
  const rTab = await T.switchToHub(hubHome, { newTab: true });
  assert.equal(rTab.mode, "pair-newtab");
  assert.equal(openedTabs.length, 1);
  assert.equal(openedTabs[0].url, "about:blank", "synchronously reserves about:blank tab");
  assert.equal(openedTabs[0].fetchCountAtOpen, 0, "window.open MUST run before async fetch");
  assert.equal(openedTabs[0].opener, null, "severs win.opener = null before cross-origin navigation");
  assert.equal(openedTabs[0].navs[0].url, "https://home.example.com/?pair=PAIR7788", "new-tab switch does not attach from_hub");

  // Popup blocked fallback degrades smoothly to current tab with toast and preserves from_hub.
  blockPopup = true;
  navHistory.length = 0;
  toasts.length = 0;
  const rBlocked = await T.switchToHub(hubHome, { newTab: true });
  assert.equal(rBlocked.mode, "popup-blocked-fallback");
  assert.equal(navHistory[0].url, "https://home.example.com/?pair=PAIR7788&" + expectedFromQS);
  assert.equal(toasts.some((t) => t.kind === "attn"), true, "popup-blocked fallback emits warning toast");
  blockPopup = false;

  // ── 6. Pair failure & missing token smooth fallback ──────────────────────
  pairNewBehavior = { ok: false, status: 401, body: { error: "unauthorized" } };
  navHistory.length = 0;
  toasts.length = 0;
  const rFail = await T.switchToHub(hubHome, { newTab: false });
  assert.equal(rFail.mode, "fallback", "401 pair failure degrades smoothly to direct h.url");
  assert.equal(navHistory[0].url, "https://home.example.com/?" + expectedFromQS);
  assert.equal(toasts.some((t) => t.msg.includes("home-mini") && t.kind === "attn"), true);
  pairNewBehavior = { ok: true, status: 200, body: { code: "PAIR7788" } };

  navHistory.length = 0;
  toasts.length = 0;
  const rNoTok = await T.switchToHub({ key: "h4", name: "plain-hub", url: "https://plain.example.com", token: "" }, { newTab: false });
  assert.equal(rNoTok.mode, "no-token-fallback");
  assert.equal(navHistory[0].url, "https://plain.example.com/?" + expectedFromQS);
  assert.equal(toasts.some((t) => t.msg.includes("plain-hub") && t.kind === "attn"), true);

  // HTTPS -> HTTP skips doomed mixed-content fetch (0 console errors) and smoothly falls back with from_hub.
  fetchLog.length = 0;
  navHistory.length = 0;
  const rMixed = await T.switchToHub({ key: "h5", name: "lan-hub", url: "http://192.168.1.20:7788", token: "tok-lan" }, { newTab: false });
  assert.equal(rMixed.mode, "fallback");
  assert.equal(fetchLog.length, 0, "https page must not issue mixed-content fetch to http hub");
  assert.equal(navHistory[0].url, "http://192.168.1.20:7788/?" + expectedFromQS);

  // ── 7. Bidirectional local URL resolution & registerLocalHubOnPeer ───────
  // Loopback-only local hub cannot auto-register onto a remote HTTPS/HTTP peer.
  assert.equal(T.resolveLocalHubUrlForPeer("https://remote.example.com", ["http://127.0.0.1:7788"]).reason, "no-url");
  // HTTP-only local hub cannot auto-register onto an HTTPS peer.
  assert.equal(T.resolveLocalHubUrlForPeer("https://remote.example.com", ["http://192.168.1.10:7788"]).reason, "mixed-proto");
  // Non-loopback HTTPS local hub resolves cleanly for HTTPS peer.
  assert.equal(T.resolveLocalHubUrlForPeer("https://remote.example.com", ["http://127.0.0.1:7788", "https://devbox.example.com"]).url, "https://devbox.example.com");
  // Loopback peer allows loopback local hub (dual local hubs).
  assert.equal(T.resolveLocalHubUrlForPeer("http://127.0.0.1:18002", ["http://127.0.0.1:18001"]).url, "http://127.0.0.1:18001");

  // Non-loopback current page base URL (origin + subpath) takes priority over server NIC list.
  setLocUrl("http://100.88.1.2:7788/#/collie");
  T.setDevAddr("http://10.0.0.5:7788");
  T.setDevPayload({ addresses: ["http://10.0.0.5:7788", "http://100.88.1.2:7788"] });
  assert.equal(
    T.resolveLocalHubUrlForPeer("http://192.168.1.20:7788", ["http://10.0.0.5:7788", "http://100.88.1.2:7788"]).url,
    "http://100.88.1.2:7788",
    "resolveLocalHubUrlForPeer prioritizes active non-loopback page URL over earlier server NIC"
  );
  assert.equal(
    T.resolveLocalHubUrlForPeer("http://192.168.1.20:7788", T.localHubCandidatesForPeer()).url,
    "http://100.88.1.2:7788",
    "localHubCandidatesForPeer places active non-loopback page URL first"
  );

  // Subpath reverse-proxy page URL takes priority even when server addresses only report plain HTTP/root.
  setLocUrl("https://gw.example.com/hub-a/#/collie");
  T.setDevAddr("http://10.0.0.5:7788");
  T.setDevPayload({ addresses: ["http://10.0.0.5:7788"] });
  assert.equal(
    T.resolveLocalHubUrlForPeer("https://gw.example.com/hub-b", T.localHubCandidatesForPeer()).url,
    "https://gw.example.com/hub-a",
    "subpath page base URL beats server HTTP NIC when registering on HTTPS sibling subpath peer"
  );

  // Loopback page URL falls back to non-loopback server address for remote peer.
  setLocUrl("http://127.0.0.1:7788/#/collie");
  T.setDevAddr("http://192.168.1.10:7788");
  T.setDevPayload({ addresses: ["http://192.168.1.10:7788"] });
  assert.equal(
    T.resolveLocalHubUrlForPeer("http://192.168.1.20:7788", T.localHubCandidatesForPeer()).url,
    "http://192.168.1.10:7788",
    "loopback page URL falls back to non-loopback server address for remote peer"
  );
  setLocUrl("https://devbox.example.com/#/collie");

  // Happy path bidirectional register: mints local browser token named "Hub · <peerName>" using same-origin credentials + POSTs /api/hubs/register.
  fetchLog.length = 0;
  const mutOk = await T.registerLocalHubOnPeer("https://home.example.com", "tok-for-b", "home.example.com", {
    candidates: ["https://devbox.example.com"],
    localName: "云端开发机",
    peerName: "家里 Mac",
  });
  assert.equal(mutOk.ok, true);
  assert.equal(fetchLog.some((f) => f.url === "/api/pair" && f.credentials === "same-origin" && f.body.name === "Hub · 家里 Mac"), true, "mints local credential with same-origin credentials for gateway cookies");
  assert.equal(fetchLog.some((f) => f.url === "https://home.example.com/api/hubs/register" && f.headers.Authorization === "Bearer tok-for-b" && f.credentials === "omit" && f.body.url === "https://devbox.example.com" && f.body.token === "tok-local-for-b"), true);

  // Without peerName, credential name falls back to "Hub · <host>".
  fetchLog.length = 0;
  const mutHost = await T.registerLocalHubOnPeer("https://home.example.com", "tok-for-b", "home.example.com", {
    candidates: ["https://devbox.example.com"],
    localName: "云端开发机",
  });
  assert.equal(mutHost.ok, true);
  assert.equal(fetchLog.some((f) => f.url === "/api/pair" && f.credentials === "same-origin" && f.body.name === "Hub · home.example.com"), true, "falls back to Hub · <host> when peerName omitted");

  // Old peer returning 404 degrades with "old-peer" AND cleans up minted local device credential.
  fetchLog.length = 0;
  registerBehavior = { ok: false, status: 404, body: {} };
  const mutOld = await T.registerLocalHubOnPeer("https://home.example.com", "tok-for-b", "home.example.com", {
    candidates: ["https://devbox.example.com"],
    localName: "云端开发机",
  });
  assert.equal(mutOld.ok, false);
  assert.equal(mutOld.reason, "old-peer");
  assert.equal(fetchLog.some((f) => f.url === "/api/devices/dev_peer_1/delete"), true, "failed reverse registration cleans up unused local browser credential");

  // Network error degrades with "failed" AND cleans up minted local device credential.
  fetchLog.length = 0;
  registerBehavior = { throwErr: "ECONNREFUSED" };
  const mutNet = await T.registerLocalHubOnPeer("https://home.example.com", "tok-for-b", "home.example.com", {
    candidates: ["https://devbox.example.com"],
    localName: "云端开发机",
  });
  assert.equal(mutNet.ok, false);
  assert.equal(mutNet.reason, "failed");
  assert.equal(fetchLog.some((f) => f.url === "/api/devices/dev_peer_1/delete"), true);

  // ── 8. Cut 1: captureReturnHubFromURL safety, sessionStorage fallback, empty-hubs visibility, switch-back cleanup ─
  // 8a. Reject malicious / invalid / query-smuggling / self from_hub values and strip URL params via replaceState.
  const badFromCases = [
    "javascript:alert(1)",
    "data:text/html,<script>1</script>",
    "//evil.example.com",
    "https://user:pass@evil.example.com",
    "https://evil.example.com/?pair=STEAL",
    "https://evil.example.com/#frag",
    "https://devbox.example.com/",
  ];
  for (const bad of badFromCases) {
    sessStorage.clear();
    replaceStateLog.length = 0;
    setLocUrl("https://devbox.example.com/?pair=KEEP123&from_hub=" + encodeURIComponent(bad) + "&from_name=Bad#/collie");
    assert.equal(T.captureReturnHubFromURL(), null, "must reject unsafe/self from_hub: " + bad);
    assert.equal(sessStorage.has("collie.returnHub"), false, "unsafe/self from_hub must not persist to sessionStorage: " + bad);
    assert.equal(locObj.search, "?pair=KEEP123", "replaceState must strip from_hub/from_name while preserving ?pair=");
    assert.equal(locObj.hash, "#/collie", "replaceState must preserve hash");
  }

  // 8b. Valid HTTP from_hub on HTTPS page with XSS characters in from_name: stripped, persisted, visible even when hubs=[].
  sessStorage.clear();
  setLocUrl("https://devbox.example.com/?pair=OK99&from_hub=" + encodeURIComponent("http://192.168.1.20:7788/") + "&from_name=" + encodeURIComponent("家里<img src=x onerror=alert(1)>") + "#/collie");
  const captured = T.captureReturnHubFromURL();
  assert.equal(captured?.url, "http://192.168.1.20:7788");
  assert.equal(locObj.search, "?pair=OK99", "valid from_hub/from_name stripped immediately from address bar");
  assert.equal(sessStorage.has("collie.returnHub"), true, "valid returnHub persisted to sessionStorage");

  T.setHubs([]);
  T.renderHubSwitcher();
  assert.equal(btn.hidden, false, "empty server hubs must NOT hide #hub-switch-btn when valid returnHub exists");
  assert.equal(railBtn.hidden, false, "empty server hubs must NOT hide #rail-hub-btn when valid returnHub exists");

  T.openHubSwitchPop(btn);
  assert.equal(T.isHubSwitchPopOpen(), true, "popover opens with 0 server hubs when valid returnHub exists");
  assert.equal(pop.innerHTML.includes('data-hub-switch="__return__"'), true, "popover renders returnHub row");
  assert.equal(pop.innerHTML.includes('href="http://192.168.1.20:7788"'), true, "returnHub row links to source hub");
  assert.equal(pop.innerHTML.includes("家里&lt;img src=x onerror=alert(1)&gt;"), true, "returnHub name is strictly HTML-escaped");
  assert.equal(pop.innerHTML.includes("<img"), false, "no raw HTML injection from from_name");
  assert.equal(pop.innerHTML.includes('<span class="hsp-tag">原 Hub</span>'), true, "returnHub displays Previous Hub tag");
  assert.equal(pop.innerHTML.includes('<span class="hsp-tag">离线</span>'), false, "returnHub is not mislabeled as offline");

  // 8c. Dedup: if server hubs already contains the same normalized URL, do not render duplicate __return__ row.
  T.setHubs([{ key: "h_lan", name: "Home LAN", url: "http://192.168.1.20:7788/", token: "tok-lan" }]);
  T.renderHubSwitcher();
  assert.equal(pop.innerHTML.includes('data-hub-switch="__return__"'), false, "must dedup returnHub when already in server hubs");
  assert.equal(pop.innerHTML.includes('data-hub-switch="h_lan"'), true);

  // 8d. Clicking returnHub in newTab keeps sessionStorage; clicking in same tab navigates cleanly without noTokenFallback toast & clears sessionStorage.
  T.setHubs([]);
  T.renderHubSwitcher();
  openedTabs.length = 0;
  navHistory.length = 0;
  toasts.length = 0;
  const fakeReturnExtLink = { dataset: { hubSwitch: "__return__", hubNewtab: "1" }, getAttribute: () => "_blank" };
  const rRetTab = await T.handleHubSwitchClick({ preventDefault() {} }, fakeReturnExtLink);
  assert.equal(rRetTab.mode, "return-native");
  assert.equal(sessStorage.has("collie.returnHub"), true, "new-tab return keeps sessionStorage on current tab");

  navHistory.length = 0;
  toasts.length = 0;
  const fakeReturnLink = { dataset: { hubSwitch: "__return__" }, getAttribute: () => null };
  const rRetCur = await T.handleHubSwitchClick({ preventDefault() {} }, fakeReturnLink);
  assert.equal(rRetCur.ok, true);
  assert.equal(rRetCur.mode, "return");
  assert.equal(navHistory[0].url, "http://192.168.1.20:7788", "returning to original hub navigates directly without attaching from_hub");
  assert.equal(toasts.length, 0, "returning to original hub must not show no-token warning toast");
  assert.equal(sessStorage.has("collie.returnHub"), false, "returning in same tab clears collie.returnHub");
  T.renderHubSwitcher();
  assert.equal(btn.hidden, true, "after clearing returnHub with hubs=[], #hub-switch-btn hides again");
  assert.equal(railBtn.hidden, true, "after clearing returnHub with hubs=[], #rail-hub-btn hides again");

  // ── 9. Cut 2: connectHub short-circuits mixed-content HTTP SSE on HTTPS page ─
  setLocUrl("https://devbox.example.com/#/collie");
  eventSourceLog.length = 0;
  T.connectHub({ key: "h_http_mix", name: "LAN HTTP", url: "http://192.168.1.20:7788", token: "tok-lan" });
  assert.equal(eventSourceLog.length, 0, "HTTPS page must not create EventSource for HTTP remote hub");
  assert.equal(T.getRemote("h_http_mix")?.online, false, "skipped mixed-content HTTP remote hub stays offline without error");
  assert.equal(T.getRemote("h_http_mix")?.es || null, null);

  // ── 10. Cut 3: pageshow refreshes hubs even when hubs.length === 0, and openDevices triggers loadHubs ─
  T.setHubs([]);
  T.setBooted(true);
  getEl("#login").hidden = true;
  remoteHubsResp = [{ key: "h_back", name: "Origin Hub", url: "https://origin.example.com", token: "tok-orig" }];
  fetchLog.length = 0;
  T.resumeStream("pageshow", { force: true });
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(fetchLog.some((f) => f.url === "/api/hubs"), true, "pageshow must call loadHubs() even when hubs was empty");
  assert.equal(T.getHubs().length, 1, "pageshow refresh populates newly registered hub");
  assert.equal(btn.hidden, false, "pageshow refresh reveals #hub-switch-btn");

  T.setHubs([]);
  T.setView("devices");
  remoteHubsResp = [{ key: "h_dev", name: "Peer Hub", url: "https://peer.example.com", token: "tok-peer" }];
  fetchLog.length = 0;
  T.openDevices();
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(fetchLog.some((f) => f.url === "/api/hubs"), true, "openDevices() triggers loadHubs() to keep hub list fresh");
  assert.equal(T.getHubs().some((h) => h.key === "h_dev"), true, "openDevices() refreshes hubs state");

  // English i18n check for Popover (including returnHub tag).
  registerBehavior = { ok: true, status: 200, body: { ok: true } };
  T.setHubs([{ key: "h3", name: "evil-hub", url: "javascript:alert(1)", token: "tok-evil" }]);
  T.writeReturnHub("https://prev.example.com", "Prev Hub");
  i18nCtx.CollieI18n.setLang("en");
  T.renderHubSwitcher();
  T.openHubSwitchPop(btn);
  assert.equal(pop.innerHTML.includes("Switch Hub"), true, "English popover title");
  assert.equal(pop.innerHTML.includes("Manage Hubs"), true, "English popover Manage Hubs link");
  assert.equal(pop.innerHTML.includes('<span class="hsp-tag">Previous</span>'), true, "English popover shows Previous tag on returnHub row");
  assert.equal(pop.innerHTML.includes('<span class="hsp-tag">Current</span>'), false, "English popover omits redundant Current tag on active row");
  assert.equal(pop.innerHTML.includes('<span class="hsp-tag">Invalid URL</span>'), true, "English popover keeps Invalid URL status tag");
  T.closeHubSwitchPop();

  // ── 11. Follow-up: Cross-origin Back / bfcache pageshow & popstate recovery + boot() pair cleanup ─
  // 11a. On Hub A, simulate an in-flight switchToHub + open popover + pending pointerdown guard interrupted by pagehide/bfcache restore.
  sessStorage.clear();
  setLocUrl("https://devbox.example.com/#/collie");
  T.setLocalMachines([{ id: "", name: "raw-box", alias: "云端开发机", local: true, online: true }]);
  T.setHubs([hubHome]);
  T.setRemoteOnline("h1", true);
  i18nCtx.CollieI18n.setLang("zh");
  T.renderHubSwitcher();

  // Start first switch with deferred /api/pair/new so it stays in-flight across pagehide/pageshow.
  let resolveDeferredPairNew;
  pairNewDeferred = new Promise((r) => { resolveDeferredPairNew = r; });
  navHistory.length = 0;
  fetchLog.length = 0;
  toasts.length = 0;
  const staleSwitchP = T.switchToHub(hubHome, { newTab: false });
  // While in-flight, duplicate click is guarded.
  const dupWhileBusy = await T.switchToHub(hubHome, { newTab: false });
  assert.equal(dupWhileBusy.ok, false);
  assert.equal(dupWhileBusy.reason, "in-flight");

  // Also simulate stale open popover & pending-close pointerdown frozen into bfcache.
  T.openHubSwitchPop(btn);
  await btn.dispatch("pointerdown", { isPrimary: true, pointerType: "mouse", button: 0 });
  assert.equal(T.isHubSwitchPopOpen(), true);
  assert.equal(btn.getAttribute("aria-expanded"), "true");

  // Dispatch pagehide + bfcache pageshow (persisted=true) as browser returns to Hub A via Back.
  ctx.dispatchEvent({ type: "pagehide", persisted: true });
  assert.equal(T.isHubSwitchPopOpen(), false, "pagehide closes quick-switch popover");
  assert.equal(btn.getAttribute("aria-expanded"), "false", "pagehide resets trigger aria-expanded");

  remoteHubsResp = [hubHome];
  fetchLog.length = 0;
  ctx.dispatchEvent({ type: "pageshow", persisted: true });
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(T.isHubSwitchPopOpen(), false, "bfcache pageshow keeps popover cleanly closed");
  assert.equal(btn.hidden, false, "bfcache pageshow keeps #hub-switch-btn visible");
  assert.equal(btn.disabled, false, "bfcache pageshow keeps #hub-switch-btn enabled");
  assert.equal(btn.getAttribute("aria-expanded"), "false");

  // Resolve the stale pre-bfcache /api/pair/new fetch: MUST abort silently (no ghost redirect, no toast).
  pairNewDeferred = null;
  resolveDeferredPairNew();
  const staleRes = await staleSwitchP;
  assert.equal(staleRes.ok, false);
  assert.equal(staleRes.reason, "aborted", "pre-bfcache in-flight switchToHub must abort after pageshow restore");
  assert.equal(navHistory.length, 0, "aborted pre-bfcache switch must not ghost-redirect Hub A");
  assert.equal(toasts.length, 0, "aborted pre-bfcache switch must not emit stale toast");

  // Second switch attempt after returning to Hub A via browser Back MUST open popover and mint a fresh ?pair= redirect!
  await btn.dispatch("click", { detail: 1, stopPropagation() {} });
  assert.equal(T.isHubSwitchPopOpen(), true, "clicking #hub-switch-btn after bfcache Back opens popover immediately");
  assert.equal(btn.getAttribute("aria-expanded"), "true");
  navHistory.length = 0;
  fetchLog.length = 0;
  const secondLink = { dataset: { hubSwitch: "h1" }, getAttribute: () => null };
  const secondSwitch = await T.handleHubSwitchClick({ preventDefault() {} }, secondLink);
  assert.equal(secondSwitch.ok, true, "second switchToHub after bfcache Back succeeds");
  assert.equal(secondSwitch.mode, "pair", "second switch mints fresh one-time pair code");
  assert.equal(fetchLog.some((f) => f.url === "https://home.example.com/api/pair/new"), true);
  assert.equal(navHistory[0].url, "https://home.example.com/?pair=PAIR7788&" + expectedFromQS);

  // 11b. popstate on Hub A resets open popover + pending pointerdown so next click opens cleanly.
  T.openHubSwitchPop(btn);
  await btn.dispatch("pointerdown", { isPrimary: true, pointerType: "mouse", button: 0 });
  assert.equal(T.isHubSwitchPopOpen(), true);
  ctx.dispatchEvent({ type: "popstate" });
  assert.equal(T.isHubSwitchPopOpen(), false, "popstate closes quick-switch popover");
  assert.equal(btn.getAttribute("aria-expanded"), "false");
  await btn.dispatch("click", { detail: 1, stopPropagation() {} });
  assert.equal(T.isHubSwitchPopOpen(), true, "click after popstate opens popover cleanly without stale pending-close");
  T.closeHubSwitchPop();

  // 11c. boot() pair-param cleanup scrubs ?pair= & ?from_hub= immediately via replaceState BEFORE awaiting /api/pair,
  // preserving unrelated params (e.g. ?native=1) and hash so Back/Forward never replays a consumed one-time pair code.
  sessStorage.clear();
  replaceStateLog.length = 0;
  fetchLog.length = 0;
  let searchAtPairFetch = null;
  const origFetch = ctx.fetch;
  ctx.fetch = async (url, init = {}) => {
    if (String(url) === "/api/pair") searchAtPairFetch = locObj.search;
    return origFetch(url, init);
  };
  setLocUrl("https://home.example.com/?pair=PAIR7788&from_hub=" + encodeURIComponent("https://devbox.example.com") + "&from_name=" + encodeURIComponent("HubA") + "&native=1#/collie");
  mockStateMachine = { id: "", name: "hub-b", local: true, online: true };
  remoteHubsResp = [];
  await T.boot();
  ctx.fetch = origFetch;
  assert.equal(searchAtPairFetch, "?native=1", "boot() must strip ?pair= and ?from_hub= via replaceState BEFORE awaiting /api/pair");
  assert.equal(locObj.search, "?native=1", "final URL keeps unrelated query params and has zero pair/from_hub leftovers");
  assert.equal(sessStorage.has("collie.returnHub"), true, "boot() preserves returnHub across immediate pair-param cleanup");
  assert.equal(JSON.parse(sessStorage.get("collie.returnHub")).url, "https://devbox.example.com");
  assert.equal(btn.hidden, false, "Hub B boot() with hubs=[] + returnHub reveals #hub-switch-btn");

  console.log("ALL_QUICK_HUB_SWITCH_TESTS_OK");
})().catch((err) => { console.error(err); process.exit(1); });
`
	out, err := runNodeScript(t, "", script, appJSPath, panelsJSPath)
	if err != nil {
		t.Fatalf("quick hub switch runtime test failed: %v\n%s", err, string(out))
	}
	if !strings.Contains(string(out), "ALL_QUICK_HUB_SWITCH_TESTS_OK") {
		t.Fatalf("unexpected output:\n%s", string(out))
	}
}
