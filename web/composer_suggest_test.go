package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestComposerSuggestContractsAndInlineUX(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..")

	// 1. Static HTML / CSS / share-card parity across web/ and docs/demo/.
	webHTML, err := rawFS.ReadFile("index.html")
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	demoHTML, err := os.ReadFile(filepath.Join(root, "docs", "demo", "index.html"))
	if err != nil {
		t.Fatalf("read docs/demo/index.html: %v", err)
	}
	for _, pair := range []struct {
		label string
		src   string
	}{
		{"web/index.html", string(webHTML)},
		{"docs/demo/index.html", string(demoHTML)},
	} {
		if !strings.Contains(pair.src, `class="cbox-field" id="super-input-wrap"`) {
			t.Fatalf("%s missing #super-input-wrap container", pair.label)
		}
		for _, obsolete := range []string{`id="super-suggest"`, `id="super-suggest-text"`, `id="super-suggest-fill"`, `class="suggest-overlay"`} {
			if strings.Contains(pair.src, obsolete) {
				t.Fatalf("%s still contains removed composer ghost overlay %q", pair.label, obsolete)
			}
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
		for _, obsolete := range []string{".suggest-overlay", ".cbox-field.has-suggest"} {
			if strings.Contains(pair.src, obsolete) {
				t.Fatalf("%s still contains removed CSS rule %q", pair.label, obsolete)
			}
		}
		for _, want := range []string{
			"--sg-fg:",
			".msg.assistant > :has(+ .msg-suggest-row) { margin-bottom: 0; }",
			".msg-suggest-row { display: flex; align-items: center; margin-top: 11px;",
			".msg-suggest {",
			"border: 0; border-radius: 6px; background: transparent; box-shadow: none;",
			"font: 400 13px/1.45 var(--sans);",
			"stroke-width: 1.65;",
			".msg-suggest .ms-text { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }",
			".msg-suggest .ms-kbd {",
			".msg-suggest.is-picked { opacity: .37; }",
			"@media (hover: hover) {",
			".msg-suggest:hover { color: var(--fg); background: var(--tc-hover-bg); }",
			".msg-suggest-row { margin-top: 10px; }",
			".msg-suggest { font-size: 13.5px; line-height: 1.45;",
			".msg-suggest::after { content: \"\"; position: absolute; inset: -10px -8px; }",
			".msg-suggest .ms-kbd { display: none; }",
		} {
			if !strings.Contains(pair.src, want) {
				t.Fatalf("%s missing CSS contract %q", pair.label, want)
			}
		}
	}

	webShare, err := rawFS.ReadFile("share-card.js")
	if err != nil {
		t.Fatalf("read web/share-card.js: %v", err)
	}
	demoShare, err := os.ReadFile(filepath.Join(root, "docs", "demo", "share-card.js"))
	if err != nil {
		t.Fatalf("read docs/demo/share-card.js: %v", err)
	}
	for _, pair := range []struct {
		label string
		src   string
	}{
		{"web/share-card.js", string(webShare)},
		{"docs/demo/share-card.js", string(demoShare)},
	} {
		if !strings.Contains(pair.src, `".msg-suggest-row"`) {
			t.Fatalf("%s missing .msg-suggest-row strip selector", pair.label)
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

function makeClassList(owner) {
  const set = new Set();
  const syncFromStr = (s) => {
    set.clear();
    for (const c of String(s || "").trim().split(/\s+/)) if (c) set.add(c);
  };
  return {
    _sync: syncFromStr,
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
  const children = [];
  let cls = "";
  const el = {
    id, tagName, value: "", textContent: "", innerHTML: "",
    hidden: false, disabled: false, checked: false, open: false, title: "",
    selectionStart: 0, selectionEnd: 0,
    _files: [],
    style: {
      setProperty(k, v) { styles.set(k, String(v)); },
      getPropertyValue(k) { return styles.get(k) || ""; },
      removeProperty(k) { styles.delete(k); },
    },
    dataset: {},
    children,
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
      const target = ev.target || el;
      const e = {
        type, target, currentTarget: el, defaultPrevented: false,
        preventDefault() { this.defaultPrevented = true; },
        stopPropagation() {},
        stopImmediatePropagation() {},
        composedPath: () => [target, el],
        ...ev,
      };
      for (const fn of [...(listeners.get(type) || [])]) fn(e);
      return e;
    },
    requestSubmit() { return el.dispatch("submit"); },
    appendChild(child) {
      if (child.parentNode && child.parentNode !== el) child.parentNode.removeChild(child);
      const old = children.indexOf(child);
      if (old >= 0) children.splice(old, 1);
      children.push(child);
      child.parentNode = el;
      child.parentElement = el;
      return child;
    },
    insertBefore(child, ref) {
      if (!ref) return el.appendChild(child);
      if (child.parentNode && child.parentNode !== el) child.parentNode.removeChild(child);
      const old = children.indexOf(child);
      if (old >= 0) children.splice(old, 1);
      const idx = children.indexOf(ref);
      if (idx < 0) children.push(child);
      else children.splice(idx, 0, child);
      child.parentNode = el;
      child.parentElement = el;
      return child;
    },
    removeChild(child) {
      const idx = children.indexOf(child);
      if (idx >= 0) children.splice(idx, 1);
      child.parentNode = null;
      child.parentElement = null;
      return child;
    },
    remove() { if (el.parentNode) el.parentNode.removeChild(el); },
    matches(sel) {
      for (const raw of String(sel || "").split(",")) {
        const s = raw.trim();
        if (!s) continue;
        const idMatch = /^\.msg(?:\.assistant)?\[data-id="([^"]+)"\]$/.exec(s);
        if (idMatch) {
          if (el.classList.contains("msg") && (!s.includes(".assistant") || el.classList.contains("assistant")) && el.dataset.id === idMatch[1]) return true;
          continue;
        }
        if (s.startsWith("#")) {
          if (el.id === s.slice(1)) return true;
          continue;
        }
        if (s.startsWith(".")) {
          const classes = s.split(".").filter(Boolean);
          if (classes.length && classes.every((c) => el.classList.contains(c))) return true;
          continue;
        }
        if (s === "a[href]") { if (el.tagName === "A" && el.hasAttribute("href")) return true; continue; }
        if (s === "[tabindex]") { if (el.hasAttribute("tabindex")) return true; continue; }
        if (/^[a-z]+$/i.test(s) && el.tagName === s.toUpperCase()) return true;
      }
      return false;
    },
    querySelector(sel) {
      if (el._qs[sel]) return el._qs[sel];
      if (sel.startsWith(":scope > ")) {
        const sub = sel.slice(9).trim();
        return children.find((c) => c.matches(sub)) || null;
      }
      const stack = [...children];
      while (stack.length) {
        const cur = stack.shift();
        if (cur.matches(sel)) return cur;
        if (cur.children?.length) stack.push(...cur.children);
      }
      if (sel.startsWith(".msg.assistant[data-id=") || sel === ".msg-suggest-row" || sel === ".msg-acts" || sel === ".msg-suggest") return null;
      const c = makeEl(id + ":" + sel);
      el._qs[sel] = c;
      return c;
    },
    querySelectorAll(sel) {
      if (el._qsa[sel]) return el._qsa[sel];
      const out = [];
      const walk = (node) => {
        for (const c of node.children || []) {
          if (c.matches(sel)) out.push(c);
          walk(c);
        }
      };
      walk(el);
      return out;
    },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.get(k) ?? ""; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    setSelectionRange(s, e) { el.selectionStart = s; el.selectionEnd = e; },
    closest(sel) {
      let cur = el;
      while (cur) {
        if (cur.matches?.(sel)) return cur;
        cur = cur.parentNode;
      }
      return null;
    },
    contains(n) {
      let cur = n;
      while (cur) { if (cur === el) return true; cur = cur.parentNode; }
      return false;
    },
    append(...ns) { ns.forEach((n) => el.appendChild(n)); },
    replaceChildren(...ns) { children.length = 0; ns.forEach((n) => el.appendChild(n)); },
    after() {},
    focus() { el._ownerDoc && (el._ownerDoc.activeElement = el); },
    blur() { if (el._ownerDoc && el._ownerDoc.activeElement === el) el._ownerDoc.activeElement = null; },
    click() {
      let cur = el;
      while (cur) {
        cur.dispatch("click", { target: el });
        cur = cur.parentNode;
      }
    },
    scrollIntoView() {},
    showModal() { el.open = true; },
    close() { el.open = false; },
    getBoundingClientRect() { return el._rect; },
  };
  el.classList = makeClassList(el);
  Object.defineProperty(el, "className", {
    get: () => el.classList.toString(),
    set: (v) => { cls = String(v || ""); el.classList._sync(cls); },
    enumerable: true, configurable: true,
  });
  Object.defineProperty(el, "firstElementChild", {
    get: () => children[0] || null,
    enumerable: true, configurable: true,
  });
  Object.defineProperty(el, "parentElement", { value: null, writable: true, enumerable: false, configurable: true });
  Object.defineProperty(el, "parentNode", { value: null, writable: true, enumerable: false, configurable: true });
  return el;
}

async function runSuite(label, appSrc) {
  const bySel = new Map();
  const docListeners = new Map();
  const storage = new Map();
  let openDialog = null;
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
      if (sel === "dialog[open]") return openDialog;
      if (sel === "#re-draft button") return reCloseBtn;
      return getEl(sel);
    },
    querySelectorAll: (sel) => (sel === ".menu" ? [getEl("#collie-menu")] : []),
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    dispatch(type, ev = {}) {
      const target = ev.target || doc.activeElement || doc.body;
      const e = {
        type, target, currentTarget: doc, defaultPrevented: false,
        preventDefault() { this.defaultPrevented = true; },
        stopPropagation() {},
        stopImmediatePropagation() {},
        composedPath: () => [target, doc],
        ...ev,
      };
      for (const fn of [...(docListeners.get(type) || [])]) fn(e);
      return e;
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

  let snapData = {
    entries: [{ id: "e0", role: "user", text: "Hello", at: "2026-12-25T09:59:00Z" }],
    pending: [],
    router: { status: "idle", alive: true },
    topics: [],
    threads: [],
  };
  let sayCount = 0;
  let failNextSay = false;
  const flushMicrotasks = async () => { for (let i = 0; i < 40; i++) await Promise.resolve(); };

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
      if (u.includes("/api/super/say")) {
        if (failNextSay) {
          failNextSay = false;
          return { ok: false, status: 500, json: async () => ({ error: "boom" }), text: async () => '{"error":"boom"}' };
        }
        sayCount++;
        return { ok: true, status: 200, json: async () => ({ ok: true }), text: async () => '{"ok":true}' };
      }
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

  const instrumented = appSrc.replace(
    /\}\)\(\);\s*$/,
    "  window.__sgTest = {" +
      " setSup: (next) => { sup = { ...sup, ...next }; }," +
      " setView: (v) => { view = v; }," +
      " setActiveThread: (r) => { activeThreadRoot = r; }," +
      " setReply: (e, o) => setReply(e, o)," +
      " getReply: () => replyTo," +
      " sync: (c) => syncComposerSuggest(c)," +
      " items: () => sg.items," +
      " tabTarget: () => resolveTabSuggest()," +
      " accept: (id) => acceptComposerSuggest(id)," +
      " pushPendingSay: (m) => { pendingSays.push(m); }," +
      " clearPendingSays: () => { pendingSays.length = 0; }," +
      " clearSup: () => { sg.sup.clear(); sg.pend = ''; }," +
      " settleIdle: () => { clearSuperLocalSend(); $('#super-working').hidden = true; }," +
      " };\n})();\n",
  );

  vm.createContext(ctx);
  vm.runInContext(instrumented, ctx);
  await flushMicrotasks();
  const T = ctx.__sgTest;
  assert.ok(T, label + ": test hook mounted");
  const origSetSup = T.setSup;
  T.setSup = (next) => { snapData = { ...snapData, ...next }; origSetSup(next); };

  const inp = getEl("#super-input");
  const form = getEl("#super-composer");
  const thread = getEl("#super-thread");

  function mountCollieDOM(entries) {
    thread.replaceChildren();
    const map = new Map();
    for (const e of entries) {
      if (e.role !== "collie" || !e.id) continue;
      const say = makeEl("say-" + e.id, "DIV");
      say.className = "say";
      const msg = makeEl("msg-" + e.id, "DIV");
      msg.className = "msg assistant";
      msg.dataset.id = e.id;
      const body = makeEl("body-" + e.id, "P");
      body.textContent = e.text;
      const acts = makeEl("acts-" + e.id, "DIV");
      acts.className = "msg-acts";
      msg.appendChild(body);
      msg.appendChild(acts);
      say.appendChild(msg);
      thread.appendChild(say);
      map.set(e.id, { say, msg, acts });
    }
    return map;
  }

  const sgRowOf = (msgEl) => msgEl.querySelector(":scope > .msg-suggest-row");
  const sgBtnOf = (msgEl) => sgRowOf(msgEl)?.firstElementChild || null;

  T.setView("collie");

  // ── Case 1: Mockup layout (replied hidden, unreplied visible, latest gets Tab), Tab adopt + zero-CLS receded + clear restore + send consume ──
  const e101 = { id: "e101", role: "collie", text: "Bench done.", topic: "Cache", suggest: "补进 README", at: "2026-12-25T10:00:00Z" };
  const u101 = { id: "u101", role: "user", topic: "Cache", text: "Nice, update README.", at: "2026-12-25T10:00:10Z" };
  const e102 = { id: "e102", role: "collie", text: "Linux CI failed.", topic: "CI", suggest: "看看构建日志报错", at: "2026-12-25T10:01:00Z" };
  const e103 = { id: "e103", role: "collie", text: "Inline suggest ready.", topic: "UX", suggest: "先出个视觉草图对比看看", at: "2026-12-25T10:02:00Z" };
  const feed1 = [e101, u101, e102, e103];
  const dom1 = mountCollieDOM(feed1);
  T.setSup({ entries: feed1, pending: [], router: { status: "idle" } });
  T.sync({ entries: feed1, knownEntries: feed1, onbActiveNow: false });

  assert.equal(sgRowOf(dom1.get("e101").msg), null, label + ": already-replied e101 hides suggest");
  const btn102 = sgBtnOf(dom1.get("e102").msg);
  const btn103 = sgBtnOf(dom1.get("e103").msg);
  assert.ok(btn102, label + ": unreplied e102 mounts inline suggest");
  assert.ok(btn103, label + ": latest unreplied e103 mounts inline suggest");
  assert.equal(dom1.get("e102").msg.children[1], sgRowOf(dom1.get("e102").msg), label + ": .msg-suggest-row inserted before .msg-acts");
  assert.equal(dom1.get("e102").msg.children[2], dom1.get("e102").acts, label + ": .msg-acts stays immediately after .msg-suggest-row");
  assert.equal(btn102.classList.contains("is-latest"), false, label + ": non-latest e102 omits .is-latest");
  assert.equal(btn102.innerHTML.includes("ms-kbd"), false, label + ": non-latest e102 omits Tab micro-badge");
  assert.equal(btn103.classList.contains("is-latest"), true, label + ": latest e103 has .is-latest");
  assert.equal(btn103.innerHTML.includes('<kbd class="ms-kbd" aria-hidden="true">Tab</kbd>'), true, label + ": latest e103 renders Tab micro-badge");
  assert.ok(inp.getAttribute("aria-description").includes("先出个视觉草图对比看看"), label + ": composer aria-description tracks latest suggest");

  // IME Tab & Shift+Tab must NOT be intercepted.
  assert.equal(inp.dispatch("keydown", { key: "Tab", isComposing: true }).defaultPrevented, false, label + ": IME Tab ignored");
  assert.equal(inp.dispatch("keydown", { key: "Tab", shiftKey: true }).defaultPrevented, false, label + ": Shift+Tab ignored");

  // Plain Tab adopts latest tail e103: fills without sending, no quote bar, keeps row mounted with .is-picked (zero CLS).
  const tabEv = inp.dispatch("keydown", { key: "Tab" });
  assert.equal(tabEv.defaultPrevented, true, label + ": Tab accepts latest suggest");
  assert.equal(inp.value, "先出个视觉草图对比看看", label + ": Tab fills composer");
  assert.equal(sayCount, 0, label + ": Tab never auto-sends");
  assert.equal(T.getReply(), null, label + ": tail suggest does not attach redundant quote bar");
  assert.equal(reDraft.hidden, true, label + ": #re-draft stays hidden for tail");
  assert.ok(sgRowOf(dom1.get("e103").msg), label + ": picked row stays in DOM (zero CLS)");
  assert.equal(sgBtnOf(dom1.get("e103").msg).classList.contains("is-picked"), true, label + ": picked button dims via .is-picked");
  assert.equal(sgBtnOf(dom1.get("e103").msg).innerHTML.includes("ms-kbd"), false, label + ": Tab badge hides once input is non-empty");
  assert.equal(sgBtnOf(dom1.get("e102").msg).classList.contains("is-picked"), false, label + ": other suggest unaffected");
  // Second Tab must not trap focus.
  assert.equal(inp.dispatch("keydown", { key: "Tab" }).defaultPrevented, false, label + ": second Tab never traps focus");

  // Clearing input restores full visibility without CLS and re-arms Tab.
  inp.value = "";
  inp.dispatch("input");
  assert.equal(sgBtnOf(dom1.get("e103").msg).classList.contains("is-picked"), false, label + ": clearing input restores e103 suggest opacity");
  assert.equal(sgBtnOf(dom1.get("e103").msg).innerHTML.includes("ms-kbd"), true, label + ": clearing input restores Tab badge");
  assert.ok(inp.getAttribute("aria-description").includes("先出个视觉草图对比看看"), label + ": aria-description restored on empty");

  // ── Case 2: Clicking non-tail e102 auto-attaches #re-draft, never sends, switching click to tail clears quote, failed-send rolls back ──
  btn102.click();
  assert.equal(inp.value, "看看构建日志报错", label + ": clicking e102 fills composer");
  assert.equal(sayCount, 0, label + ": clicking never auto-sends");
  assert.equal(T.getReply()?.entry, "e102", label + ": non-tail click auto-attaches setReply(e102)");
  assert.equal(reDraft.hidden, false, label + ": #re-draft visible for non-tail e102");
  assert.equal(sgBtnOf(dom1.get("e102").msg).classList.contains("is-picked"), true, label + ": e102 marked .is-picked");
  assert.equal(sgBtnOf(dom1.get("e103").msg).classList.contains("is-picked"), false, label + ": e103 not picked");

  // Switching click directly to tail e103 clears stale quote and swaps .is-picked.
  btn103.click();
  assert.equal(inp.value, "先出个视觉草图对比看看", label + ": clicking e103 replaces composer text");
  assert.equal(T.getReply(), null, label + ": clicking tail e103 clears non-tail quote bar");
  assert.equal(reDraft.hidden, true, label + ": #re-draft hidden again for tail");
  assert.equal(sgBtnOf(dom1.get("e103").msg).classList.contains("is-picked"), true, label + ": e103 now .is-picked");
  assert.equal(sgBtnOf(dom1.get("e102").msg).classList.contains("is-picked"), false, label + ": e102 no longer .is-picked");

  // Failed send rolls back suppression so e103 stays restorable on clear.
  failNextSay = true;
  form.requestSubmit();
  await flushMicrotasks();
  assert.equal(sayCount, 0, label + ": failed submit did not send");
  assert.equal(inp.value, "先出个视觉草图对比看看", label + ": failed submit restored draft");
  assert.equal(sgBtnOf(dom1.get("e103").msg)?.classList.contains("is-picked"), true, label + ": failed send restores .is-picked");
  inp.value = "";
  inp.dispatch("input");
  assert.equal(sgBtnOf(dom1.get("e103").msg)?.classList.contains("is-picked"), false, label + ": clearing after failed send restores e103");

  // Real submit on e103 consumes & hides e103 while keeping unreplied e102 visible (and promotes e102 to latest Tab!).
  sgBtnOf(dom1.get("e103").msg).click();
  form.requestSubmit();
  await flushMicrotasks();
  assert.equal(sayCount, 1, label + ": real submit sent e103");
  assert.equal(sgRowOf(dom1.get("e103").msg), null, label + ": consumed e103 suggest hidden after send");
  const promoted102 = sgBtnOf(dom1.get("e102").msg);
  assert.ok(promoted102, label + ": unrelated unreplied e102 remains visible after replying to e103");
  assert.equal(promoted102.classList.contains("is-latest"), true, label + ": e102 promoted to latest unreplied");
  assert.equal(promoted102.innerHTML.includes("ms-kbd"), true, label + ": promoted e102 shows Tab badge");
  T.settleIdle();
  T.clearPendingSays();

  // ── Case 3: Router busy does NOT hide unreplied suggests; replying to one topic leaves other topic's suggest active ──
  T.clearSup();
  const b1 = { id: "b1", role: "collie", text: "Topic A ready.", topic: "Alpha", suggest: "导出 Alpha 报表", at: "2026-12-25T10:10:00Z" };
  const b2 = { id: "b2", role: "collie", text: "Topic B ready.", topic: "Beta", suggest: "复跑 Beta 回归", at: "2026-12-25T10:11:00Z" };
  const dom3 = mountCollieDOM([b1, b2]);
  getEl("#super-working").hidden = false;
  T.setSup({ entries: [b1, b2], pending: [], router: { status: "working", alive: true } });
  T.sync({ entries: [b1, b2], knownEntries: [b1, b2], onbActiveNow: false });
  assert.ok(sgBtnOf(dom3.get("b1").msg), label + ": busy router must NOT hide unreplied b1 suggest");
  assert.ok(sgBtnOf(dom3.get("b2").msg), label + ": busy router must NOT hide unreplied b2 suggest");

  // Optimistic untopic/unquoted user message after explicit-topic b2 MUST NOT hide b2 or b1.
  const optU = { id: "", _localId: "_p1", role: "user", text: "随便问一句别的", at: "2026-12-25T10:11:05Z" };
  T.pushPendingSay(optU);
  T.sync({ entries: [b1, b2, optU], knownEntries: [b1, b2, optU], onbActiveNow: false });
  assert.ok(sgBtnOf(dom3.get("b2").msg), label + ": untopic unquoted user msg must NOT hide explicit-topic b2 suggest");
  assert.ok(sgBtnOf(dom3.get("b1").msg), label + ": different-topic unreplied b1 survives busy + untopic msg");
  assert.equal(sgBtnOf(dom3.get("b2").msg).classList.contains("is-latest"), true, label + ": b2 stays latest unreplied");
  T.clearPendingSays();

  // Explicit-topic b2 followed by same-topic user reply hides b2 while keeping b1 visible & Tab-acceptable (auto-quoting b1 since b1 is non-tail!).
  const optBeta = { id: "", _localId: "_p2", role: "user", topic: "Beta", text: "好，复跑 Beta", at: "2026-12-25T10:11:06Z" };
  T.pushPendingSay(optBeta);
  T.sync({ entries: [b1, b2, optBeta], knownEntries: [b1, b2, optBeta], onbActiveNow: false });
  assert.equal(sgRowOf(dom3.get("b2").msg), null, label + ": same-topic reply hides b2");
  assert.ok(sgBtnOf(dom3.get("b1").msg), label + ": different-topic unreplied b1 survives busy + reply to Beta");
  assert.equal(sgBtnOf(dom3.get("b1").msg).classList.contains("is-latest"), true, label + ": b1 becomes latest unreplied");
  const b1Tab = inp.dispatch("keydown", { key: "Tab" });
  assert.equal(b1Tab.defaultPrevented, true, label + ": Tab accepts b1 while router is busy");
  assert.equal(inp.value, "导出 Alpha 报表", label + ": Tab fills b1 text");
  assert.equal(T.getReply()?.entry, "b1", label + ": Tab on non-tail b1 auto-attaches #re-draft");
  inp.value = "";
  inp.dispatch("input");
  T.setReply(null);
  T.clearPendingSays();

  // Topicless collie suggest followed by untopic/unquoted user msg MUST hide immediately.
  const tl1 = { id: "tl1", role: "collie", text: "Topicless reply.", suggest: "无话题建议", at: "2026-12-25T10:11:07Z" };
  const tlU = { id: "", _localId: "_ptl", role: "user", text: "继续聊", at: "2026-12-25T10:11:08Z" };
  const dom3tl = mountCollieDOM([tl1, tlU]);
  T.setSup({ entries: [tl1], pending: [] });
  T.sync({ entries: [tl1], knownEntries: [tl1], onbActiveNow: false });
  assert.ok(sgBtnOf(dom3tl.get("tl1").msg), label + ": topicless tl1 mounts suggest before reply");
  T.pushPendingSay(tlU);
  T.sync({ entries: [tl1, tlU], knownEntries: [tl1, tlU], onbActiveNow: false });
  assert.equal(sgRowOf(dom3tl.get("tl1").msg), null, label + ": untopic unquoted user msg hides topicless tl1 suggest");
  T.clearPendingSays();
  // Re-mount b1/b2 DOM before in-place check below.
  const dom3b = mountCollieDOM([b1, b2]);
  T.setSup({ entries: [b1, b2], pending: [] });
  T.sync({ entries: [b1, b2], knownEntries: [b1, b2], onbActiveNow: false });

  // In-place user comment on b1 hides b1 immediately.
  const inPlaceU = { id: "u_ip", role: "user", in_place: true, re: { entry: "b1" }, text: "评论一下", at: "2026-12-25T10:11:10Z" };
  T.sync({ entries: [b1, b2], knownEntries: [b1, b2, inPlaceU], onbActiveNow: false });
  assert.equal(sgRowOf(dom3b.get("b1").msg), null, label + ": in-place reply hides b1 suggest");
  assert.ok(sgBtnOf(dom3b.get("b2").msg), label + ": b2 unaffected by in-place comment on b1");
  getEl("#super-working").hidden = true;

  // ── Case 4: Main chat recent-12 message window cap + same-topic dedup ──
  T.clearSup();
  const w0 = { id: "w0", role: "collie", text: "Old 13th", topic: "T0", suggest: "太老不显示", at: "2026-12-25T10:19:00Z" };
  const w1 = { id: "w1", role: "collie", text: "In window 12", topic: "T1", suggest: "窗口内第 12 条", at: "2026-12-25T10:20:00Z" };
  const wMid = [];
  for (let n = 1; n <= 7; n++) {
    wMid.push({ id: "wm" + n, role: "collie", text: "Other " + n, topic: "Other" + n, at: "2026-12-25T10:20:0" + n + "Z" });
  }
  const w3 = { id: "w3", role: "collie", text: "Same topic old", topic: "T3", suggest: "同话题旧建议", at: "2026-12-25T10:22:00Z" };
  const w4 = { id: "w4", role: "collie", text: "Same topic new", topic: "T3", suggest: "同话题新建议", at: "2026-12-25T10:23:00Z" };
  const w5 = { id: "w5", role: "collie", text: "Plain no suggest", topic: "T5", at: "2026-12-25T10:24:00Z" };
  const w6 = { id: "w6", role: "collie", text: "Latest msg", topic: "T6", suggest: "最新一条建议", at: "2026-12-25T10:25:00Z" };
  const feed4 = [w0, w1, ...wMid, w3, w4, w5, w6];
  const dom4 = mountCollieDOM(feed4);
  T.setSup({ entries: feed4, pending: [] });
  T.sync({ entries: feed4, knownEntries: feed4, onbActiveNow: false });
  assert.equal(sgRowOf(dom4.get("w0").msg), null, label + ": 13th-from-end w0 is outside recent-12 window");
  assert.ok(sgBtnOf(dom4.get("w1").msg), label + ": unreplied topic w1 survives 10 intervening msgs inside recent-12 window");
  assert.equal(sgRowOf(dom4.get("w3").msg), null, label + ": older same-topic w3 superseded by w4");
  assert.ok(sgBtnOf(dom4.get("w4").msg), label + ": newer same-topic w4 visible");
  assert.equal(sgRowOf(dom4.get("w5").msg), null, label + ": plain message w5 without suggest has no row");
  assert.equal(sgBtnOf(dom4.get("w6").msg)?.classList.contains("is-latest"), true, label + ": w6 is latest with Tab");

  // ── Case 5: --opt / --check blocking, replyTo Tab conflict guard, Esc suppression ──
  T.clearSup();
  const pOptOther = { id: "p1", role: "collie", text: "Deploy?", topic: "Other", options: ["Go", "Hold"], suggest: "Blocked self", at: "2026-12-25T10:30:00Z" };
  const pClean = { id: "p2", role: "collie", text: "Tests ok.", topic: "Clean", suggest: "看覆盖率", at: "2026-12-25T10:31:00Z" };
  const dom5 = mountCollieDOM([pOptOther, pClean]);
  T.setSup({ entries: [pOptOther, pClean], pending: [{ id: "p1", kind: "opt", topic: "Other", options: ["Go", "Hold"] }] });
  T.sync({ entries: [pOptOther, pClean], knownEntries: [pOptOther, pClean], onbActiveNow: false });
  assert.equal(sgRowOf(dom5.get("p1").msg), null, label + ": --opt message never shows suggest");
  assert.ok(sgBtnOf(dom5.get("p2").msg), label + ": unrelated-topic pending --opt does not block Clean suggest");

  // Same-topic pending --opt / --check MUST block suggest.
  const pSameChk = { id: "p0", role: "collie", text: "Confirm checklist", topic: "Clean", check: true, at: "2026-12-25T10:29:00Z" };
  T.setSup({ entries: [pSameChk, pClean], pending: [{ id: "p0", kind: "check", topic: "Clean" }] });
  T.sync({ entries: [pSameChk, pClean], knownEntries: [pSameChk, pClean], onbActiveNow: false });
  assert.equal(sgRowOf(dom5.get("p2").msg), null, label + ": same-topic pending --check blocks Clean suggest");

  // Restore Clean without pending -> test replyTo Tab conflict + Esc suppression.
  T.setSup({ entries: [pClean], pending: [] });
  T.sync({ entries: [pClean], knownEntries: [pClean], onbActiveNow: false });
  assert.ok(sgBtnOf(dom5.get("p2").msg), label + ": p2 suggest restored when pending cleared");
  T.setReply(pClean, { mode: "quote", focus: false });
  assert.equal(inp.dispatch("keydown", { key: "Tab" }).defaultPrevented, false, label + ": manual replyTo conflict disables Tab intercept");
  assert.ok(sgBtnOf(dom5.get("p2").msg), label + ": inline suggest remains visible even when replyTo disables Tab");
  assert.equal(sgBtnOf(dom5.get("p2").msg).innerHTML.includes("ms-kbd"), false, label + ": Tab badge hides when replyTo disables Tab");
  T.setReply(null);
  assert.equal(sgBtnOf(dom5.get("p2").msg).innerHTML.includes("ms-kbd"), true, label + ": Tab badge restores when replyTo cleared");

  // Open #cite-suggest / #pending-wrap / attached files block Tab AND hide Tab badge without unmounting inline row.
  getEl("#cite-suggest").hidden = false;
  T.sync({ ui: 1 });
  assert.equal(T.tabTarget(), null, label + ": open #cite-suggest disables Tab target");
  assert.equal(sgBtnOf(dom5.get("p2").msg).innerHTML.includes("ms-kbd"), false, label + ": open #cite-suggest hides Tab badge");
  getEl("#cite-suggest").hidden = true;
  getEl("#pending-wrap").classList.add("open");
  T.sync({ ui: 1 });
  assert.equal(T.tabTarget(), null, label + ": open #pending-wrap disables Tab target");
  assert.equal(sgBtnOf(dom5.get("p2").msg).innerHTML.includes("ms-kbd"), false, label + ": open #pending-wrap hides Tab badge");
  getEl("#pending-wrap").classList.remove("open");
  form._files = [{ name: "a.png" }];
  T.sync({ ui: 1 });
  assert.equal(T.tabTarget(), null, label + ": attached files disable Tab target");
  assert.equal(sgBtnOf(dom5.get("p2").msg).innerHTML.includes("ms-kbd"), false, label + ": attached files hide Tab badge");
  form._files = [];
  T.sync({ ui: 1 });
  assert.equal(sgBtnOf(dom5.get("p2").msg).innerHTML.includes("ms-kbd"), true, label + ": clearing blockers restores Tab badge");

  // Esc permanently suppresses latest suggest and removes its inline row.
  const escEv = inp.dispatch("keydown", { key: "Escape" });
  assert.equal(escEv.defaultPrevented, true, label + ": Escape handled");
  assert.equal(sgRowOf(dom5.get("p2").msg), null, label + ": Escape removes inline suggest row");
  T.sync({ entries: [pClean], knownEntries: [pClean], onbActiveNow: false });
  assert.equal(sgRowOf(dom5.get("p2").msg), null, label + ": Esc-suppressed p2 stays hidden after re-sync");

  // ── Case 6: Topic single view shows ONLY latest unreplied message of that topic ──
  T.clearSup();
  const t1 = { id: "t1", role: "collie", text: "Alpha step 1", topic: "Alpha", suggest: "旧步骤建议", at: "2026-12-25T10:40:00Z" };
  const t2 = { id: "t2", role: "collie", text: "Alpha step 2", topic: "Alpha", suggest: "导出 Alpha 摘要", at: "2026-12-25T10:41:00Z" };
  const tB = { id: "tB", role: "collie", text: "Beta unrelated", topic: "Beta", suggest: "Beta 追问", at: "2026-12-25T10:42:00Z" };
  const dom6 = mountCollieDOM([t1, t2]);
  T.setSup({ entries: [t1, t2, tB], pending: [] });
  T.setActiveThread("t1");
  T.sync({ entries: [t1, t2], knownEntries: [t1, t2, tB], activeTopicTh: { hasNewer: false }, onbActiveNow: false });
  assert.equal(sgRowOf(dom6.get("t1").msg), null, label + ": topic view omits older unreplied message t1");
  assert.ok(sgBtnOf(dom6.get("t2").msg), label + ": topic view shows only latest unreplied t2");
  assert.equal(sgBtnOf(dom6.get("t2").msg).classList.contains("is-latest"), true, label + ": t2 marked latest");
  sgBtnOf(dom6.get("t2").msg).click();
  assert.equal(inp.value, "导出 Alpha 摘要", label + ": clicking topic tail fills input");
  assert.equal(T.getReply(), null, label + ": topic tail click does not attach redundant quote");
  inp.value = "";
  inp.dispatch("input");
  assert.equal(sgBtnOf(dom6.get("t2").msg).classList.contains("is-picked"), false, label + ": clearing topic draft restores opacity");

  // Topic view: global Tab when focus is on body or topic switcher pill (.tc-pin-item) fills & focuses composer at end.
  doc.activeElement = doc.body;
  const topicBodyTab = doc.dispatch("keydown", { key: "Tab", target: doc.body });
  assert.equal(topicBodyTab.defaultPrevented, true, label + ": topic view body Tab accepts t2 suggest");
  assert.equal(inp.value, "导出 Alpha 摘要", label + ": topic view body Tab fills composer");
  assert.equal(doc.activeElement, inp, label + ": topic view body Tab focuses #super-input");
  assert.equal(inp.selectionStart, inp.value.length, label + ": topic view body Tab moves caret to end");
  assert.equal(T.getReply(), null, label + ": topic view tail Tab does not attach quote bar");
  assert.equal(sgBtnOf(dom6.get("t2").msg).innerHTML.includes("ms-kbd"), false, label + ": topic Tab hides badge after fill");
  inp.value = "";
  inp.dispatch("input");

  const tsb = getEl("#topic-crumb");
  const pinBtn = makeEl("pin-alpha", "BUTTON");
  pinBtn.className = "tc-pin-item is-selected";
  tsb.appendChild(pinBtn);
  doc.activeElement = pinBtn;
  const topicPillTab = doc.dispatch("keydown", { key: "Tab", target: pinBtn });
  assert.equal(topicPillTab.defaultPrevented, true, label + ": topic bar pill Tab accepts t2 suggest");
  assert.equal(inp.value, "导出 Alpha 摘要", label + ": topic bar pill Tab fills composer");
  assert.equal(doc.activeElement, inp, label + ": topic bar pill Tab focuses #super-input");
  inp.value = "";
  inp.dispatch("input");

  // User replies at tail of topic -> topic view hides suggest.
  const uT = { id: "uT", role: "user", text: "收到", topic: "Alpha", at: "2026-12-25T10:43:00Z" };
  T.sync({ entries: [t1, t2, uT], knownEntries: [t1, t2, tB, uT], activeTopicTh: { hasNewer: false }, onbActiveNow: false });
  assert.equal(sgRowOf(dom6.get("t2").msg), null, label + ": replied topic tail hides suggest");
  T.setActiveThread("");

  // ── Case 7: Main view global Tab (body/thread/pill) vs form controls/modals/unmounted DOM parity ──
  T.clearSup();
  const g1 = { id: "g1", role: "collie", text: "Task A update.", topic: "GA", suggest: "按 R8 口径继续", at: "2026-12-25T10:50:00Z" };
  const g2 = { id: "g2", role: "collie", text: "Task B update.", topic: "GB", suggest: "合并并回归", at: "2026-12-25T10:51:00Z" };
  const dom7 = mountCollieDOM([g1, g2]);
  T.setSup({ entries: [g1, g2], pending: [] });
  T.sync({ entries: [g1, g2], knownEntries: [g1, g2], onbActiveNow: false });

  // Focus inside message text in #super-thread -> global Tab accepts latest g2.
  const msgPara = dom7.get("g2").msg.children[0];
  doc.activeElement = msgPara;
  const msgTab = doc.dispatch("keydown", { key: "Tab", target: msgPara });
  assert.equal(msgTab.defaultPrevented, true, label + ": message stream Tab accepts latest g2");
  assert.equal(inp.value, "合并并回归", label + ": message stream Tab fills g2");
  assert.equal(doc.activeElement, inp, label + ": message stream Tab focuses #super-input");
  inp.value = "";
  inp.dispatch("input");

  // Shift+Tab never intercepted globally.
  doc.activeElement = doc.body;
  assert.equal(doc.dispatch("keydown", { key: "Tab", shiftKey: true, target: doc.body }).defaultPrevented, false, label + ": Shift+Tab ignored on body");

  // Other form controls / drawers / open dialog / search NEVER intercepted.
  const otherInp = makeEl("other-inp", "INPUT");
  doc.activeElement = otherInp;
  assert.equal(doc.dispatch("keydown", { key: "Tab", target: otherInp }).defaultPrevented, false, label + ": Tab in other input ignored");
  const ceDiv = makeEl("ce-div", "DIV");
  ceDiv.isContentEditable = true;
  doc.activeElement = ceDiv;
  assert.equal(doc.dispatch("keydown", { key: "Tab", target: ceDiv }).defaultPrevented, false, label + ": Tab in contenteditable ignored");
  const wdBox = getEl("#worker-drawer");
  const wdBtn = makeEl("wd-btn", "BUTTON");
  wdBox.appendChild(wdBtn);
  doc.activeElement = wdBtn;
  assert.equal(doc.dispatch("keydown", { key: "Tab", target: wdBtn }).defaultPrevented, false, label + ": Tab inside #worker-drawer ignored");
  const compBtn = makeEl("comp-attach", "BUTTON");
  form.appendChild(compBtn);
  doc.activeElement = compBtn;
  assert.equal(doc.dispatch("keydown", { key: "Tab", target: compBtn }).defaultPrevented, false, label + ": Tab on composer button ignored");

  openDialog = makeEl("dlg", "DIALOG");
  doc.activeElement = doc.body;
  assert.equal(doc.dispatch("keydown", { key: "Tab", target: doc.body }).defaultPrevented, false, label + ": Tab blocked while dialog[open]");
  openDialog = null;

  getEl("#super-search").hidden = false;
  assert.equal(doc.dispatch("keydown", { key: "Tab", target: doc.body }).defaultPrevented, false, label + ": Tab blocked while #super-search visible");
  getEl("#super-search").hidden = true;

  // Unmounted tail entry must not steal Tab badge from visible mounted entry.
  const dom7partial = mountCollieDOM([g1]);
  T.sync({ entries: [g1, g2], knownEntries: [g1, g2], onbActiveNow: false });
  assert.equal(T.tabTarget()?.entryId, "g1", label + ": unmounted g2 promotes mounted g1 to Tab target");
  assert.equal(sgBtnOf(dom7partial.get("g1").msg)?.innerHTML.includes("ms-kbd"), true, label + ": visible g1 gets Tab badge when g2 unmounted");

  // ── Case 8: 3-hop reply chain (settled opt <- in-place user <- new collie --suggest while busy) must NOT be killed by earlier user reply ──
  T.clearSup();
  const c0 = { id: "e96702", role: "collie", text: "Stage 1 done.", topic: "Mobile", options: ["Ship", "Hold"], pick: { state: "custom", text: "给个有 tab 的试试", in_place: true }, at: "2026-12-25T14:11:09Z" };
  const u1 = { id: "e96710", role: "user", topic: "Mobile", in_place: true, re: { entry: "e96702" }, text: "给个有 tab 的试试", at: "2026-12-25T14:12:30Z" };
  const u2 = { id: "e96712", role: "user", text: "按 tab 截图", at: "2026-12-25T14:12:40Z" };
  const c3 = { id: "e96716", role: "collie", topic: "Mobile", re: { entry: "e96710" }, text: "这条带了输入预测。", suggest: "生效了，Tab 直接上屏", at: "2026-12-25T14:13:03Z" };
  const dom8 = mountCollieDOM([c0, c3]);
  getEl("#super-working").hidden = false;
  T.setSup({ entries: [c0, u1, u2, c3], pending: [], router: { status: "working", alive: true } });
  T.sync({ entries: [c0, u1, u2, c3], knownEntries: [c0, u1, u2, c3], onbActiveNow: false });
  const btnC3 = sgBtnOf(dom8.get("e96716").msg);
  assert.ok(btnC3, label + ": 3-hop reply chain c3 must mount suggest even though earlier u1 replied to ancestor c0");
  assert.equal(btnC3.innerHTML.includes("ms-kbd"), true, label + ": c3 renders Tab badge while router is working");
  assert.equal(T.tabTarget()?.entryId, "e96716", label + ": c3 is active Tab target");

  // Even if knownEntries order places older u1 after c3, entryIdNum causality guard keeps c3 visible.
  T.sync({ entries: [c0, u1, u2, c3], knownEntries: [c0, u2, c3, u1], onbActiveNow: false });
  assert.ok(sgBtnOf(dom8.get("e96716").msg), label + ": out-of-order older u1 cannot suppress newer c3 suggest");

  // Pressing Tab from .viewer (tabindex=-1) fills c3 and focuses #super-input.
  scroller.className = "viewer chatbg";
  scroller.setAttribute("tabindex", "-1");
  doc.activeElement = scroller;
  const vTab = doc.dispatch("keydown", { key: "Tab", target: scroller });
  assert.equal(vTab.defaultPrevented, true, label + ": .viewer Tab accepts c3 suggest");
  assert.equal(inp.value, "生效了，Tab 直接上屏", label + ": .viewer Tab fills c3 text");
  assert.equal(doc.activeElement, inp, label + ": .viewer Tab focuses #super-input");
  inp.value = "";
  inp.dispatch("input");

  // A subsequent user reply AFTER c3 MUST still hide c3 suggest.
  const u4 = { id: "e96719", role: "user", topic: "Mobile", text: "收到生效了", at: "2026-12-25T14:13:32Z" };
  T.sync({ entries: [c0, u1, u2, c3, u4], knownEntries: [c0, u1, u2, c3, u4], onbActiveNow: false });
  assert.equal(sgRowOf(dom8.get("e96716").msg), null, label + ": later same-topic u4 still hides c3 suggest");
  getEl("#super-working").hidden = true;

  // ── Case 9: When NO suggest is active, Tab from .viewer / body focuses #super-input instead of jumping to top history ──
  assert.equal(T.tabTarget(), null, label + ": no active suggest in Case 9");
  doc.activeElement = scroller;
  const noSgViewerTab = doc.dispatch("keydown", { key: "Tab", target: scroller });
  assert.equal(noSgViewerTab.defaultPrevented, true, label + ": no-suggest Tab on .viewer intercepted to avoid top-history scroll jump");
  assert.equal(doc.activeElement, inp, label + ": no-suggest Tab on .viewer focuses #super-input");

  // Second Tab from #super-input is NOT intercepted (zero focus trap).
  assert.equal(doc.dispatch("keydown", { key: "Tab", target: inp }).defaultPrevented, false, label + ": no-suggest Tab on #super-input does not trap focus");

  // No-suggest Tab on #topic-crumb button is NOT hijacked.
  doc.activeElement = pinBtn;
  assert.equal(doc.dispatch("keydown", { key: "Tab", target: pinBtn }).defaultPrevented, false, label + ": no-suggest Tab on topbar pill stays native");

  // ── Case 10: Viewport-visible Tab gate (scroll out disables blind-fill & hides [Tab], scroll back restores) ──
  T.clearSup();
  const v1 = { id: "v1", role: "collie", text: "Older note.", topic: "Old", suggest: "旧建议", at: "2026-12-25T14:20:00Z" };
  const v2 = { id: "v2", role: "collie", text: "Tail note.", topic: "Tail", suggest: "屏内按 Tab 上屏", at: "2026-12-25T14:21:00Z" };
  const dom10 = mountCollieDOM([v1, v2]);
  scroller._rect = { top: 0, bottom: 600, left: 0, right: 400, width: 400, height: 600 };
  T.setSup({ entries: [v1, v2], pending: [] });
  T.sync({ entries: [v1, v2], knownEntries: [v1, v2], onbActiveNow: false });
  const btnV2 = sgBtnOf(dom10.get("v2").msg);
  assert.ok(btnV2, label + ": v2 mounts suggest");

  // In viewport -> [Tab] badge visible & Tab fills.
  btnV2._rect = { top: 520, bottom: 544, left: 20, right: 260, width: 240, height: 24 };
  scroller.dispatch("scroll");
  assert.equal(T.tabTarget()?.entryId, "v2", label + ": visible v2 is active Tab target");
  assert.equal(btnV2.innerHTML.includes("ms-kbd"), true, label + ": visible v2 renders Tab badge");
  doc.activeElement = scroller;
  assert.equal(doc.dispatch("keydown", { key: "Tab", target: scroller }).defaultPrevented, true, label + ": visible v2 accepts Tab");
  assert.equal(inp.value, "屏内按 Tab 上屏", label + ": visible v2 fills composer");
  inp.value = "";
  inp.dispatch("input");

  // Scrolled below viewport (user scrolled up to read history) -> [Tab] badge hides & Tab does NOT blind-fill, focuses #super-input empty.
  btnV2._rect = { top: 640, bottom: 664, left: 20, right: 260, width: 240, height: 24 };
  scroller.dispatch("scroll");
  assert.equal(T.tabTarget(), null, label + ": offscreen-below v2 is NOT Tab target");
  assert.equal(btnV2.innerHTML.includes("ms-kbd"), false, label + ": offscreen-below v2 hides Tab badge");
  assert.equal(inp.getAttribute("aria-description"), "", label + ": offscreen-below v2 clears composer aria-description");
  doc.activeElement = scroller;
  const offTab = doc.dispatch("keydown", { key: "Tab", target: scroller });
  assert.equal(offTab.defaultPrevented, true, label + ": offscreen Tab falls back to canvas focus");
  assert.equal(inp.value, "", label + ": offscreen Tab MUST NOT blind-fill");
  assert.equal(doc.activeElement, inp, label + ": offscreen Tab focuses #super-input");
  // Tab inside empty #super-input when suggest is offscreen also must NOT blind-fill.
  assert.equal(inp.dispatch("keydown", { key: "Tab" }).defaultPrevented, false, label + ": offscreen Tab inside #super-input does not blind-fill");

  // Scrolled above viewport -> also blocked.
  btnV2._rect = { top: -60, bottom: -36, left: 20, right: 260, width: 240, height: 24 };
  scroller.dispatch("scroll");
  assert.equal(T.tabTarget(), null, label + ": offscreen-above v2 is NOT Tab target");
  assert.equal(btnV2.innerHTML.includes("ms-kbd"), false, label + ": offscreen-above v2 hides Tab badge");

  // Parked offscreen row (.is-layout-parked) -> blocked even with zero rect.
  dom10.get("v2").say.classList.add("is-layout-parked");
  btnV2._rect = { top: 0, bottom: 0, left: 0, right: 0, width: 0, height: 0 };
  scroller.dispatch("scroll");
  assert.equal(T.tabTarget(), null, label + ": parked offscreen v2 is NOT Tab target");
  dom10.get("v2").say.classList.remove("is-layout-parked");

  // Fake-DOM zero-rect fallback (not parked) still allows Tab so unit mocks do not break.
  scroller.dispatch("scroll");
  assert.equal(T.tabTarget()?.entryId, "v2", label + ": non-parked zero-rect fallback keeps v2 eligible");

  // Scrolled back into viewport -> [Tab] badge restores & Tab fills again.
  btnV2._rect = { top: 480, bottom: 504, left: 20, right: 260, width: 240, height: 24 };
  scroller.dispatch("scroll");
  assert.equal(T.tabTarget()?.entryId, "v2", label + ": scrolled-back v2 restores Tab target");
  assert.equal(btnV2.innerHTML.includes("ms-kbd"), true, label + ": scrolled-back v2 restores Tab badge");
  doc.activeElement = scroller;
  const backTab = doc.dispatch("keydown", { key: "Tab", target: scroller });
  assert.equal(backTab.defaultPrevented, true, label + ": scrolled-back v2 accepts Tab");
  assert.equal(inp.value, "屏内按 Tab 上屏", label + ": scrolled-back v2 fills composer again");
  inp.value = "";
  inp.dispatch("input");
}

(async () => {
  await runSuite("web/app.js", webJS);
  await runSuite("docs/demo/app.js", demoJS);
  console.log("ALL_INLINE_SUGGEST_VM_TESTS_PASSED");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`
	if out, err := runNodeScript(t, root, script); err != nil {
		t.Fatalf("inline message suggest VM test failed: %v\n%s", err, string(out))
	}
}
