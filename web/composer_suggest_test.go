package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestComposerSuggestContractsAndViewportUX(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..")

	// 1. Static HTML/CSS/i18n parity across web/ and docs/demo/.
	webHTML, err := rawFS.ReadFile("index.html")
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	demoHTML, err := os.ReadFile(filepath.Join(root, "docs", "demo", "index.html"))
	if err != nil {
		t.Fatalf("read docs/demo/index.html: %v", err)
	}
	for _, want := range []string{
		`class="cbox-field" id="super-input-wrap"`,
		`class="suggest-overlay" id="super-suggest" hidden`,
		`id="super-suggest-text"`,
		`id="super-suggest-fill"`,
		`class="sg-kbd"`,
		`class="sg-ico"`,
	} {
		if !strings.Contains(string(webHTML), want) {
			t.Fatalf("web/index.html missing %q", want)
		}
		if !strings.Contains(string(demoHTML), want) {
			t.Fatalf("docs/demo/index.html out of sync: missing %q", want)
		}
	}

	webCSS := string(AppCSS())
	demoCSSBytes, err := os.ReadFile(filepath.Join(root, "docs", "demo", "app.css"))
	if err != nil {
		t.Fatalf("read docs/demo/app.css: %v", err)
	}
	for _, pair := range []struct {
		label string
		src   string
	}{
		{"web/app.css", webCSS},
		{"docs/demo/app.css", string(demoCSSBytes)},
	} {
		for _, want := range []string{
			".cbox-field.has-suggest > textarea::placeholder { color: transparent; }",
			".suggest-overlay {",
			"inset: 0 0 auto 0;",
			"align-items: center;",
			"z-index: 1;",
			".suggest-overlay[hidden] { display: none; }",
			"height: 18px; padding: 0 5px;",
			".suggest-overlay .sg-act::after { content: \"\"; position: absolute; inset: -6px -4px -4px -8px; }",
			".app.is-kb-open #super-composer .cbox > .cbox-field > .suggest-overlay",
		} {
			if !strings.Contains(pair.src, want) {
				t.Fatalf("%s missing CSS contract %q", pair.label, want)
			}
		}
	}

	// 2. Runtime Node VM behavioral verification against BOTH web/app.js and docs/demo/app.js.
	script := `
const fs = require("fs");
const vm = require("vm");
const assert = require("node:assert/strict");
const path = require("path");
const { readWebAppJS } = require(path.resolve("scripts/web-bundle.cjs"));

const webJS = readWebAppJS(process.cwd());
const demoJS = fs.readFileSync(path.resolve("docs/demo/app.js"), "utf8");

function makeClassList() {
  const set = new Set();
  return {
    add: (...cs) => cs.forEach((c) => c && set.add(c)),
    remove: (...cs) => cs.forEach((c) => set.delete(c)),
    toggle: (c, f) => {
      const on = f === undefined ? !set.has(c) : !!f;
      if (on) set.add(c); else set.delete(c);
      return on;
    },
    contains: (c) => set.has(c),
    toString: () => [...set].join(" "),
  };
}

function makeEl(id = "", tagName = "DIV") {
  const listeners = new Map();
  const attrs = new Map();
  const styles = new Map();
  const el = {
    id, tagName, value: "", textContent: "", innerHTML: "",
    hidden: false, disabled: false, checked: false, open: false, className: "", title: "",
    selectionStart: 0, selectionEnd: 0,
    _files: [],
    style: {
      setProperty(k, v) { styles.set(k, String(v)); },
      getPropertyValue(k) { return styles.get(k) || ""; },
      removeProperty(k) { styles.delete(k); },
    },
    dataset: {},
    classList: makeClassList(),
    children: [],
    selectedOptions: [],
    options: [],
    scrollTop: 0, scrollHeight: 600, clientHeight: 600,
    scrollWidth: 400, clientWidth: 400, offsetWidth: 400, offsetHeight: 80,
    offsetParent: {}, isConnected: true,
    _qs: {}, _qsa: {},
    _rect: { top: 0, bottom: 600, left: 0, right: 400, width: 400, height: 600 },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, []);
      listeners.get(type).push(fn);
    },
    removeEventListener(type, fn) {
      const l = listeners.get(type);
      if (!l) return;
      const i = l.indexOf(fn);
      if (i >= 0) l.splice(i, 1);
    },
    dispatch(type, ev = {}) {
      const e = {
        type, target: el, currentTarget: el, defaultPrevented: false,
        preventDefault() { this.defaultPrevented = true; },
        stopPropagation() {},
        stopImmediatePropagation() {},
        composedPath: () => [el],
        ...ev,
      };
      for (const fn of [...(listeners.get(type) || [])]) fn(e);
      return e;
    },
    requestSubmit() { return el.dispatch("submit"); },
    querySelector(sel) {
      if (el._qs[sel]) return el._qs[sel];
      const c = makeEl(id + ":" + sel);
      el._qs[sel] = c;
      return c;
    },
    querySelectorAll(sel) { return el._qsa[sel] || []; },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.get(k) ?? ""; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    setSelectionRange(s, e) { el.selectionStart = s; el.selectionEnd = e; },
    closest() { return null; },
    contains() { return false; },
    append() {}, replaceChildren() {}, remove() {}, after() {},
    focus() { el._ownerDoc && (el._ownerDoc.activeElement = el); },
    blur() { if (el._ownerDoc && el._ownerDoc.activeElement === el) el._ownerDoc.activeElement = null; },
    click() { el.dispatch("click"); },
    scrollIntoView() {},
    showModal() { el.open = true; },
    close() { el.open = false; },
    getBoundingClientRect() { return el._rect; },
  };
  Object.defineProperty(el, "parentElement", { value: null, writable: true, enumerable: false, configurable: true });
  Object.defineProperty(el, "parentNode", { value: null, writable: true, enumerable: false, configurable: true });
  return el;
}

async function runSuite(label, appSrc) {
  const bySel = new Map();
  const docListeners = new Map();
  const storage = new Map();
  const doc = {
    documentElement: makeEl("html", "HTML"),
    body: makeEl("body", "BODY"),
    hidden: false,
    visibilityState: "visible",
    activeElement: null,
    hasFocus: () => true,
    createElement: (tag) => { const e = makeEl(tag, tag.toUpperCase()); e._ownerDoc = doc; return e; },
    createDocumentFragment: () => makeEl("frag", "FRAGMENT"),
    getElementById: (id) => getEl("#" + id),
    querySelector: (sel) => {
      if (sel === "dialog[open]") return null;
      if (sel === "#re-draft button") return reCloseBtn;
      return getEl(sel);
    },
    querySelectorAll: (sel) => (sel === ".menu" ? [getEl("#collie-menu")] : []),
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    removeEventListener() {},
  };

  function getEl(sel) {
    if (!bySel.has(sel)) {
      const el = makeEl(sel.startsWith("#") ? sel.slice(1) : sel);
      el._ownerDoc = doc;
      el.parentElement = makeEl(sel + ":parent");
      el.parentElement._ownerDoc = doc;
      bySel.set(sel, el);
    }
    return bySel.get(sel);
  }

  for (const [formSel, inputSel] of [
    ["#super-composer", "#super-input"],
    ["#composer", "#input"],
    ["#x-composer", "#x-input"],
    ["#td-composer", "#td-input"],
  ]) {
    const f = getEl(formSel);
    f._qs["textarea"] = getEl(inputSel);
    f._qs[".send"] = formSel === "#td-composer" ? getEl("#td-send") : makeEl(formSel + " .send", "BUTTON");
    f._qs[".files"] = makeEl(formSel + " .files");
    f._qs[".attach"] = makeEl(formSel + " .attach", "BUTTON");
    f._qs['input[type="file"]'] = makeEl(formSel + " input[type=file]", "INPUT");
  }

  const reDraft = getEl("#re-draft");
  reDraft.hidden = true;
  const reWho = makeEl("#re-draft .re-who", "SPAN");
  const reTopic = makeEl("#re-draft .re-topic", "SPAN");
  const reT = makeEl("#re-draft .re-t", "SPAN");
  const reCloseBtn = makeEl("#re-draft button", "BUTTON");
  reDraft._qs[".re-who"] = reWho;
  reDraft._qs[".re-topic"] = reTopic;
  reDraft._qs[".re-t"] = reT;
  reDraft._qs["button"] = reCloseBtn;

  const sgOverlay = getEl("#super-suggest");
  sgOverlay.hidden = true;
  getEl("#cite-suggest").hidden = true;
  getEl("#super-working").hidden = true;
  getEl("#pending-wrap").hidden = true;
  getEl("#super-search").hidden = true;
  getEl("#collie-menu").hidden = true;
  getEl("#thread-drawer").hidden = true;
  getEl("#file-view").hidden = true;
  getEl("#login").hidden = true;
  getEl("#app").hidden = false;

  const scroller = getEl("#super-thread").parentElement;
  scroller.clientHeight = 600;
  scroller.scrollHeight = 600;
  scroller.scrollTop = 0;
  scroller._rect = { top: 0, bottom: 600, left: 0, right: 800, width: 800, height: 600 };

  let snapData = {
    entries: [],
    pending: [],
    router: { status: "idle", alive: true },
    topics: [],
    threads: [],
  };
  let sayCount = 0;

  const ctx = {
    console, Map, Set, Date, Math, RegExp, JSON, Array, Object, Number, String, Boolean, Promise, URL, URLSearchParams, Error, TypeError,
    setTimeout: (fn) => 1,
    clearTimeout: () => {},
    setInterval: () => 1,
    clearInterval: () => {},
    requestAnimationFrame: (fn) => { fn(16); return 1; },
    cancelAnimationFrame: () => {},
    queueMicrotask,
    performance: { now: () => 5000 },
    navigator: { userAgent: "Mozilla/5.0", language: "zh-CN", maxTouchPoints: 0, clipboard: { writeText: async () => {} } },
    location: { hash: "#/collie", href: "http://127.0.0.1:7788/#/collie", origin: "http://127.0.0.1:7788", pathname: "/", search: "", protocol: "http:", host: "127.0.0.1:7788" },
    history: { state: { collieIdx: 0 }, replaceState() {}, pushState() {}, back() {} },
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: (k) => storage.delete(k),
    },
    sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
    getComputedStyle: () => ({ getPropertyValue: () => "", paddingTop: "0", paddingBottom: "0", lineHeight: "20" }),
    ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
    IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} takeRecords() { return []; } },
    HTMLDialogElement: { prototype: { closedBy: "any" } },
    AbortController: globalThis.AbortController,
    Intl,
    EventSource: class { close() {} addEventListener() {} },
    Event: class { constructor(t) { this.type = t; } },
    CustomEvent: class { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
    CSS: { escape: (s) => String(s) },
    innerWidth: 1440, innerHeight: 900,
    addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
    document: doc,
    fetch: async (url) => {
      const u = String(url);
      if (u.includes("/api/state")) return { ok: true, status: 200, json: async () => ({ agents: [], history: [] }), text: async () => '{"agents":[],"history":[]}' };
      if (u.includes("/api/super/say")) { sayCount++; return { ok: true, status: 200, json: async () => ({ ok: true }), text: async () => '{"ok":true}' }; }
      if (u.includes("/api/super")) return { ok: true, status: 200, json: async () => snapData, text: async () => JSON.stringify(snapData) };
      return { ok: true, status: 200, json: async () => ({ agents: [], history: [], hubs: [] }), text: async () => '{"agents":[],"history":[],"hubs":[]}' };
    },
    CollieI18n: {
      lang: () => "zh",
      getLang: () => "zh",
      locale: () => "zh-CN",
      tx: (k, fb) => fb || k,
      t: (k, fb) => fb || k,
      apply() {},
    },
  };
  ctx.window = ctx;
  ctx.self = ctx;
  ctx.globalThis = ctx;

  // Expose internal hooks for deterministic assertions without altering runtime behavior.
  const instrumented = appSrc.replace(
    /\}\)\(\);\s*$/,
    "  window.__sgTest = {" +
      " setSup: (next) => { sup = { ...sup, ...next }; }," +
      " setView: (v) => { view = v; }," +
      " setActiveThread: (r) => { activeThreadRoot = r; }," +
      " setReply: (e, o) => setReply(e, o)," +
      " getReply: () => replyTo," +
      " sync: (c) => syncComposerSuggest(c)," +
      " resolve: (c) => resolveActiveSuggest(c)," +
      " accept: () => acceptComposerSuggest()," +
      " renderSuper: (o) => renderSuper(o)," +
      " };\n})();\n",
  );

  vm.createContext(ctx);
  vm.runInContext(instrumented, ctx);
  const T = ctx.__sgTest;
  assert.ok(T, label + ": test hook mounted");

  const inp = getEl("#super-input");
  const wrap = getEl("#super-input-wrap");
  const sgText = getEl("#super-suggest-text");
  const sgBtn = getEl("#super-suggest-fill");
  const thread = getEl("#super-thread");

  const mkNode = (id, top, bottom) => {
    const n = makeEl("msg-" + id);
    n.dataset.id = id;
    n.setAttribute("data-id", id);
    n._rect = { top, bottom, left: 0, right: 600, width: 600, height: bottom - top };
    return n;
  };

  T.setView("collie");

  // ── Case 1: Tail suggest displays, Tab fills without sending or adding quote bar ──
  const e1 = { id: "e1", role: "user", text: "Run unit tests", at: "2026-12-25T10:00:00Z" };
  const e2 = { id: "e2", role: "collie", text: "All 42 unit tests passed.", topic: "Tests", suggest: "顺便看下覆盖率", at: "2026-12-25T10:00:05Z" };
  T.setSup({ entries: [e1, e2], pending: [], router: { status: "idle" } });
  T.sync({ entries: [e1, e2], knownEntries: [e1, e2], busy: false, onbActiveNow: false, nearBottom: true });

  assert.equal(sgOverlay.hidden, false, label + ": overlay visible on tail suggest");
  assert.equal(wrap.classList.contains("has-suggest"), true, label + ": .has-suggest class set");
  assert.equal(sgText.textContent, "顺便看下覆盖率", label + ": ghost text matches");
  assert.ok(inp.getAttribute("aria-description").includes("顺便看下覆盖率"), label + ": aria-description set");

  // IME composing must NOT intercept Tab.
  const imeTab = inp.dispatch("keydown", { key: "Tab", isComposing: true });
  assert.equal(imeTab.defaultPrevented, false, label + ": IME Tab must not be intercepted");
  assert.equal(inp.value, "", label + ": input unchanged during IME");

  // Shift+Tab must NOT be intercepted (WCAG 2.1.2).
  const shiftTab = inp.dispatch("keydown", { key: "Tab", shiftKey: true });
  assert.equal(shiftTab.defaultPrevented, false, label + ": Shift+Tab must preserve native focus traversal");

  // Plain Tab fills tail suggest, no send, no quote bar.
  const tabEv = inp.dispatch("keydown", { key: "Tab" });
  assert.equal(tabEv.defaultPrevented, true, label + ": Tab prevented default");
  assert.equal(inp.value, "顺便看下覆盖率", label + ": Tab filled suggest text");
  assert.equal(sayCount, 0, label + ": Tab must NOT auto-send");
  assert.equal(T.getReply(), null, label + ": tail suggest must NOT attach redundant quote bar");
  assert.equal(reDraft.hidden, true, label + ": #re-draft stays hidden for tail suggest");
  assert.equal(sgOverlay.hidden, true, label + ": overlay hides after accept");

  // Second Tab does NOT trap focus.
  const tab2 = inp.dispatch("keydown", { key: "Tab" });
  assert.equal(tab2.defaultPrevented, false, label + ": second Tab must not trap focus");

  // Deleting all text must NOT flash suppressed e2 suggest back.
  inp.value = "";
  inp.dispatch("input");
  assert.equal(sgOverlay.hidden, true, label + ": suppressed entry must not flash back after clearing input");

  // ── Case 2: Empty-box ArrowRight & Escape ──
  const e3 = { id: "e3", role: "collie", text: "Benchmarks ready.", topic: "Perf", suggest: "把热点函数列出来", at: "2026-12-25T10:01:00Z" };
  T.setSup({ entries: [e1, e2, e3], pending: [] });
  T.sync({ entries: [e1, e2, e3], knownEntries: [e1, e2, e3], nearBottom: true });
  assert.equal(sgOverlay.hidden, false, label + ": new entry e3 activates suggest");

  const escEv = inp.dispatch("keydown", { key: "Escape" });
  assert.equal(escEv.defaultPrevented, true, label + ": Escape handled");
  assert.equal(sgOverlay.hidden, true, label + ": Escape hides & suppresses e3");

  const e4 = { id: "e4", role: "collie", text: "Preview server built.", topic: "UI", suggest: "截一张移动端预览图", at: "2026-12-25T10:02:00Z" };
  T.setSup({ entries: [e1, e2, e3, e4], pending: [] });
  T.sync({ entries: [e1, e2, e3, e4], knownEntries: [e1, e2, e3, e4], nearBottom: true });
  inp.selectionStart = 0; inp.selectionEnd = 0;
  const arEv = inp.dispatch("keydown", { key: "ArrowRight" });
  assert.equal(arEv.defaultPrevented, true, label + ": empty-box ArrowRight accepted");
  assert.equal(inp.value, "截一张移动端预览图", label + ": ArrowRight filled e4 suggest");
  inp.value = "";
  inp.dispatch("input");

  // ── Case 3: Type 1 char then backspace must NOT flash back ──
  const e5 = { id: "e5", role: "collie", text: "Schema migrated.", topic: "DB", suggest: "验证下回滚脚本", at: "2026-12-25T10:03:00Z" };
  T.setSup({ entries: [e1, e2, e3, e4, e5], pending: [] });
  T.sync({ entries: [e1, e2, e3, e4, e5], knownEntries: [e1, e2, e3, e4, e5], nearBottom: true });
  assert.equal(sgOverlay.hidden, false, label + ": e5 suggest active");
  inp.value = "x";
  inp.dispatch("input");
  assert.equal(sgOverlay.hidden, true, label + ": typing hides suggest");
  inp.value = "";
  inp.dispatch("input");
  assert.equal(sgOverlay.hidden, true, label + ": backspacing to empty must NOT flash back");

  // ── Case 4: Viewport-following (read which message, show which suggest) + Auto-quote on non-tail accept ──
  const m1 = { id: "e10", role: "user", text: "Check pipeline", at: "2026-12-25T10:10:00Z" };
  const m2 = { id: "e11", role: "collie", text: "Lint passed cleanly.", topic: "Lint", suggest: "顺便跑一下类型检查", at: "2026-12-25T10:11:00Z" };
  const m3 = { id: "e12", role: "collie", text: "Build succeeded (1.2s).", topic: "Build", suggest: "看下产物体积变化", at: "2026-12-25T10:12:00Z" };
  const m4 = { id: "e13", role: "collie", text: "Deploy to staging?", topic: "Deploy", options: ["Deploy", "Hold"], suggest: "Should be blocked", at: "2026-12-25T10:13:00Z" };
  const m5 = { id: "e14", role: "collie", text: "Noted.", topic: "Misc", at: "2026-12-25T10:14:00Z" };
  const m6 = { id: "e15", role: "collie", text: "Docs regenerated.", topic: "Docs", suggest: "检查新增章节目录", at: "2026-12-25T10:15:00Z" };
  const feed = [m1, m2, m3, m4, m5, m6];
  T.setSup({ entries: feed, pending: [] });

  // Scroller is 600px tall (top=0, bottom=600 -> lower main reading focal line focusY = round(600 * 0.74) = 444 when scrollTop >= 150).
  scroller.scrollHeight = 1600;
  scroller.clientHeight = 600;

  // Position A: Scrolled so m2 sits in the lower main reading zone spanning focusY=444 (top=340, bottom=520).
  scroller.scrollTop = 300;
  thread._qsa[".msg[data-id], .event[data-id]"] = [
    mkNode("e10", 160, 320),
    mkNode("e11", 340, 520),
    mkNode("e12", 540, 740),
    mkNode("e13", 760, 940),
    mkNode("e14", 960, 1080),
    mkNode("e15", 1100, 1260),
  ];
  T.sync({ entries: feed, knownEntries: feed, nearBottom: false });
  assert.equal(sgOverlay.hidden, false, label + ": scrolled to e11 in lower reading zone shows e11 suggest");
  assert.equal(sgText.textContent, "顺便跑一下类型检查", label + ": viewport target is e11");

  // Position B: Scroll down so m3 spans focusY=444 while m2 sits near the upper half.
  scroller.scrollTop = 360;
  thread._qsa[".msg[data-id], .event[data-id]"] = [
    mkNode("e10", -40, 120),
    mkNode("e11", 140, 320),
    mkNode("e12", 340, 540),
    mkNode("e13", 560, 740),
    mkNode("e14", 760, 880),
    mkNode("e15", 900, 1060),
  ];
  T.sync({ entries: feed, knownEntries: feed, nearBottom: false });
  assert.equal(sgText.textContent, "看下产物体积变化", label + ": viewport target smoothly switches to e12 near composer");

  // Position C: m4 (--opt card) rests in the lower main reading zone (spanning focusY=444) while m2 & m3 (with suggest) sit above it -> MUST HIDE!
  scroller.scrollTop = 520;
  thread._qsa[".msg[data-id], .event[data-id]"] = [
    mkNode("e10", -240, -80),
    mkNode("e11", -40, 140),
    mkNode("e12", 160, 360),
    mkNode("e13", 380, 560),
    mkNode("e14", 580, 700),
    mkNode("e15", 720, 880),
  ];
  T.sync({ entries: feed, knownEntries: feed, nearBottom: false });
  assert.equal(sgOverlay.hidden, true, label + ": lower-zone --opt message e13 must hide suggest even when upper messages have suggest");

  // Position D: Scroll down so m5 (plain without suggest) spans focusY=444 -> stays hidden.
  scroller.scrollTop = 700;
  thread._qsa[".msg[data-id], .event[data-id]"] = [
    mkNode("e10", -420, -260),
    mkNode("e11", -240, -60),
    mkNode("e12", -40, 160),
    mkNode("e13", 180, 360),
    mkNode("e14", 380, 500),
    mkNode("e15", 520, 680),
  ];
  T.sync({ entries: feed, knownEntries: feed, nearBottom: false });
  assert.equal(sgOverlay.hidden, true, label + ": viewport on non-suggest message e14 stays hidden");

  // Position D2: Mid-top ramp (scrollTop=75 -> t=0.5, focusY=240) smoothly interpolates upward so upper message e11 becomes selectable as user approaches top.
  scroller.scrollTop = 75;
  thread._qsa[".msg[data-id], .event[data-id]"] = [
    mkNode("e10", -40, 120),
    mkNode("e11", 140, 320),
    mkNode("e12", 340, 520),
    mkNode("e13", 540, 700),
  ];
  T.sync({ entries: feed, knownEntries: feed, nearBottom: false });
  assert.equal(sgOverlay.hidden, false, label + ": near-top smooth ramp selects e11");
  assert.equal(sgText.textContent, "顺便跑一下类型检查", label + ": near-top ramp target is e11");

  // Position E: Scroll all the way to the top (scrollTop=0 -> focusY eases to top=36px) so top-most m2 is reachable,
  // and press Tab -> MUST auto-attach setReply(e11)!
  scroller.scrollTop = 0;
  thread._qsa[".msg[data-id], .event[data-id]"] = [
    mkNode("e11", 20, 200),
    mkNode("e12", 220, 420),
    mkNode("e13", 440, 620),
    mkNode("e14", 640, 760),
    mkNode("e15", 780, 940),
  ];
  T.sync({ entries: feed, knownEntries: feed, nearBottom: false });
  assert.equal(sgText.textContent, "顺便跑一下类型检查", label + ": top-most scrollTop=0 eases anchor to e11");
  const vpTab = inp.dispatch("keydown", { key: "Tab" });
  assert.equal(vpTab.defaultPrevented, true, label + ": Tab accepts viewport non-tail suggest");
  assert.equal(inp.value, "顺便跑一下类型检查", label + ": input filled with e11 suggest");
  const rep = T.getReply();
  assert.ok(rep && rep.entry === "e11", label + ": accepting non-tail suggest MUST auto-attach setReply(e11), got " + JSON.stringify(rep));
  assert.equal(reDraft.hidden, false, label + ": #re-draft visible after non-tail suggest accept");

  // Clean up composer & quote and scroll back to bottom for Case 5.
  T.setReply(null);
  inp.value = "";
  inp.dispatch("input");
  scroller.scrollTop = scroller.scrollHeight - scroller.clientHeight;

  // ── Case 5: Same-topic pending --opt blocks suggest; unrelated-topic pending --opt does NOT block ──
  const tA1 = { id: "e20", role: "collie", text: "Topic A report", topic: "TopicA", suggest: "继续看 TopicA 详情", at: "2026-12-25T10:20:00Z" };
  const tB1 = { id: "e21", role: "collie", text: "Topic B decision?", topic: "TopicB", options: ["Yes", "No"], at: "2026-12-25T10:21:00Z" };
  // Unrelated topic B pending opt should NOT suppress Topic A's suggest in main chat.
  T.setSup({ entries: [tB1, tA1], pending: [{ id: "e21", kind: "opt", topic: "TopicB", options: ["Yes", "No"] }] });
  T.sync({ entries: [tB1, tA1], knownEntries: [tB1, tA1], nearBottom: true });
  assert.equal(sgOverlay.hidden, false, label + ": unrelated-topic pending opt must not block TopicA suggest");
  assert.equal(sgText.textContent, "继续看 TopicA 详情", label + ": TopicA suggest shown");

  // Open #pending-wrap must hide suggest.
  getEl("#pending-wrap").classList.add("open");
  T.sync();
  assert.equal(sgOverlay.hidden, true, label + ": open #pending-wrap hides suggest");
  getEl("#pending-wrap").classList.remove("open");
  T.sync();
  assert.equal(sgOverlay.hidden, false, label + ": closing #pending-wrap restores suggest");

  // Same-topic pending opt MUST hide suggest.
  const tAOpt = { id: "e19", role: "collie", text: "Topic A choice?", topic: "TopicA", options: ["Go", "Wait"], at: "2026-12-25T10:19:00Z" };
  T.setSup({ entries: [tAOpt, tA1], pending: [{ id: "e19", kind: "opt", topic: "TopicA", options: ["Go", "Wait"] }] });
  T.sync({ entries: [tAOpt, tA1], knownEntries: [tAOpt, tA1], nearBottom: true });
  assert.equal(sgOverlay.hidden, true, label + ": same-topic pending opt must block suggest");

  // ── Case 6: Topic view isolation & click-button fill ──
  const topA = { id: "e30", role: "collie", text: "Topic A done", topic: "Alpha", suggest: "导出 Alpha 摘要", at: "2026-12-25T10:30:00Z" };
  const topB = { id: "e31", role: "collie", text: "Topic B arrived", topic: "Beta", suggest: "Beta 追问", at: "2026-12-25T10:31:00Z" };
  T.setSup({ entries: [topA, topB], pending: [] });
  T.setActiveThread("e30");
  // In Topic A view, filtered entries contain only topA.
  T.sync({ entries: [topA], knownEntries: [topA, topB], activeTopicTh: { hasNewer: false }, nearBottom: true });
  assert.equal(sgOverlay.hidden, false, label + ": Topic A view shows Topic A suggest");
  assert.equal(sgText.textContent, "导出 Alpha 摘要", label + ": Topic B never leaks into Topic A view");

  // Click #super-suggest-fill fills without sending and without extra quote bar (tail of Topic A).
  sgBtn.click();
  assert.equal(inp.value, "导出 Alpha 摘要", label + ": clicking fill button fills input");
  assert.equal(T.getReply(), null, label + ": tail of topic does not add redundant quote bar");
  assert.equal(sayCount, 0, label + ": clicking fill button does not send");

  // ── Case 7: Busy router / files / compositionstart hide suggest ──
  inp.value = "";
  inp.dispatch("input");
  const e40 = { id: "e40", role: "collie", text: "Done", topic: "Alpha", suggest: "下一步验证", at: "2026-12-25T10:40:00Z" };
  T.setSup({ entries: [topA, e40], pending: [] });
  T.sync({ entries: [topA, e40], knownEntries: [topA, e40], busy: true, nearBottom: true });
  assert.equal(sgOverlay.hidden, true, label + ": busy router hides suggest");
  T.sync({ entries: [topA, e40], knownEntries: [topA, e40], busy: false, nearBottom: true });
  assert.equal(sgOverlay.hidden, false, label + ": idle router shows suggest");

  getEl("#super-composer")._files = [{ name: "a.png", path: "/tmp/a.png" }];
  T.sync();
  assert.equal(sgOverlay.hidden, true, label + ": attached files hide suggest");
  getEl("#super-composer")._files = [];
  T.sync();
  assert.equal(sgOverlay.hidden, false, label + ": removing files restores suggest");

  getEl("#cite-suggest").hidden = false;
  T.sync();
  assert.equal(sgOverlay.hidden, true, label + ": open #cite-suggest hides suggest");
  getEl("#cite-suggest").hidden = true;
  T.sync();
  assert.equal(sgOverlay.hidden, false, label + ": closing #cite-suggest restores suggest");

  inp.dispatch("compositionstart");
  assert.equal(sgOverlay.hidden, true, label + ": compositionstart hides and suppresses suggest");
  inp.dispatch("compositionend");
  assert.equal(sgOverlay.hidden, true, label + ": compositionend does not flash suppressed suggest back");
}

(async () => {
  await runSuite("web/app.js", webJS);
  await runSuite("docs/demo/app.js", demoJS);
  console.log("ALL_SUGGEST_VM_TESTS_PASSED");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`
	if out, err := runNodeScript(t, root, script); err != nil {
		t.Fatalf("composer suggest VM test failed: %v\n%s", err, string(out))
	}
}
