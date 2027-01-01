package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTopbarRecentSlotContractsAndRuntime verifies the "4 pinned + 1 recent"
// persistent topbar unpinned topic slot across static contracts, SWR cache
// preservation, localStorage persistence/restoration, strict human-only
// updates (immune to background SSE noise), auto-clear on pin/close/delete,
// subtle divider/visual cues, more/context menus, and drag-reorder isolation.
func TestTopbarRecentSlotContractsAndRuntime(t *testing.T) {
	t.Parallel()

	appJS := string(AppJS())
	appCSS := string(AppCSS())
	htmlBytes, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	i18nBytes, err := os.ReadFile("i18n.js")
	if err != nil {
		t.Fatalf("read web/i18n.js: %v", err)
	}
	cacheBytes, err := os.ReadFile("cache.js")
	if err != nil {
		t.Fatalf("read web/cache.js: %v", err)
	}

	demoDir := filepath.Join("..", "docs", "demo")
	demoHTML, err := os.ReadFile(filepath.Join(demoDir, "index.html"))
	if err != nil {
		t.Fatalf("read docs/demo/index.html: %v", err)
	}
	demoCSS, err := os.ReadFile(filepath.Join(demoDir, "app.css"))
	if err != nil {
		t.Fatalf("read docs/demo/app.css: %v", err)
	}
	demoJS, err := os.ReadFile(filepath.Join(demoDir, "app.js"))
	if err != nil {
		t.Fatalf("read docs/demo/app.js: %v", err)
	}
	demoCache, err := os.ReadFile(filepath.Join(demoDir, "cache.js"))
	if err != nil {
		t.Fatalf("read docs/demo/cache.js: %v", err)
	}

	// 1. Static HTML, CSS token, i18n, and demo sync contracts.
	for _, pair := range [][2]string{{"web/index.html", string(htmlBytes)}, {"docs/demo/index.html", string(demoHTML)}} {
		label, src := pair[0], pair[1]
		mainSepIdx := strings.Index(src, `id="tc-main-sep"`)
		recentSepIdx := strings.Index(src, `id="tc-recent-sep"`)
		if mainSepIdx < 0 || recentSepIdx <= mainSepIdx {
			t.Fatalf("%s must include #tc-recent-sep after #tc-main-sep inside #tc-track", label)
		}
		if !strings.Contains(src, `class="tc-sep tc-recent-sep" id="tc-recent-sep" aria-hidden="true" hidden`) {
			t.Fatalf("%s #tc-recent-sep must start hidden and aria-hidden", label)
		}
	}
	for _, pair := range [][2]string{{"web/app.css", appCSS}, {"docs/demo/app.css", string(demoCSS)}} {
		label, src := pair[0], pair[1]
		for _, want := range []string{
			"--tc-recent-sep-bg:",
			".tc-sep.tc-recent-sep {",
			".tc-pin-item.is-recent {",
			".tc-pin-item.is-recent.is-selected {",
			".tc-recent-ico {",
		} {
			if !strings.Contains(src, want) {
				t.Fatalf("%s missing recent-slot CSS contract %q", label, want)
			}
		}
		for _, banned := range []string{
			"--tc-recent-border:",
			"--tc-recent-border-hover:",
			"border: 1px dashed var(--tc-recent-border);",
			"border: 1px dashed var(--tc-recent-border-hover);",
			".tc-pin-item.is-recent { border: 1px dashed ButtonBorder; }",
		} {
			if strings.Contains(src, banned) {
				t.Fatalf("%s must not retain dashed recent-slot border %q", label, banned)
			}
		}
	}
	for _, want := range []string{
		`"topic.recentSlotTitle": "最近打开 · {title}"`,
		`"topic.recentSlotHint": "最近打开的未置顶话题"`,
		`"topic.recentSlotTitle": "Recent · {title}"`,
		`"topic.recentSlotHint": "Recently opened unpinned topic"`,
	} {
		if !strings.Contains(string(i18nBytes), want) {
			t.Fatalf("web/i18n.js missing %q", want)
		}
	}
	for _, pair := range [][2]string{{"web/cache.js", string(cacheBytes)}, {"docs/demo/cache.js", string(demoCache)}} {
		if !strings.Contains(pair[1], "collie.lastUnpinnedTopicRoot") || !strings.Contains(pair[1], "readLastUnpinnedTopicRoot") {
			t.Fatalf("%s missing SWR preservation for lastUnpinnedTopicRoot", pair[0])
		}
	}
	if !strings.Contains(string(demoJS), "resolveRecentUnpinnedTopicItem") {
		t.Fatalf("docs/demo/app.js out of sync with web/js/17a-notebook-threads.js (run sh scripts/demo.sh)")
	}

	tmpDir := t.TempDir()
	appPath := filepath.Join(tmpDir, "app.js")
	cachePath := filepath.Join(tmpDir, "cache.js")
	if err := os.WriteFile(appPath, []byte(appJS), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cachePath, cacheBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. SWR cache.js preservation test (unpinned recent topic past index 30 survives compactPayload & writeNow/read).
	cacheScript := `
const fs = require("node:fs");
const vm = require("node:vm");
const assert = require("node:assert/strict");

const cacheSrc = fs.readFileSync(process.argv[1], "utf8");
const lsMap = new Map([["collie.lastUnpinnedTopicRoot", "e99"]]);
const storage = {
  getItem: (k) => (lsMap.has(k) ? lsMap.get(k) : null),
  setItem: (k, v) => lsMap.set(k, String(v)),
  removeItem: (k) => lsMap.delete(k),
  get length() { return lsMap.size; },
  key: (i) => [...lsMap.keys()][i] ?? null,
};
const win = {
  location: { pathname: "/", origin: "http://127.0.0.1:7788" },
  navigator: {},
  document: { querySelector: () => null, getElementById: () => null, createElement: () => ({}) },
  localStorage: storage,
  sessionStorage: storage,
  setTimeout: () => 1, clearTimeout() {},
  Date, Map, Set, Array, Object, String, Number, Boolean, JSON, Math, RegExp, Promise, Error, Symbol, console,
};
win.window = win; win.self = win; win.globalThis = win;
const ctx = vm.createContext(win);
vm.runInContext(cacheSrc, ctx);

const topics = [];
for (let i = 1; i <= 35; i++) {
  topics.push({
    root_id: "e" + i,
    latest_id: "e" + i,
    total_count: 1,
    topic: "open-" + i,
    title: "Open " + i,
    pinned: i === 1,
    closed: false,
  });
}
topics.push({
  root_id: "e99",
  latest_id: "e104",
  total_count: 5,
  topic: "incident-tail",
  title: "Incident Tail",
  pinned: false,
  closed: false,
});
topics.push({
  root_id: "e99",
  latest_id: "e104",
  total_count: 5,
  topic: "incident-tail",
  title: "Incident Tail Dup",
  pinned: false,
  closed: false,
});

const compacted = win.__collieCache.compactPayload(
  { router: { alive: true, status: "idle" }, entries: [], pending: [], pinned: [], workers: [], topics, pinned_topics: ["open-1"] },
  {},
  {}
);
const list = compacted?.sup?.topics || [];
assert.equal(list.length, 31, "first 30 topics + 1 deduplicated unpinned recent topic past index 30");
const tail = list.find((item) => item.root_id === "e99");
assert.ok(tail, "lastUnpinnedTopicRoot past index 30 must survive SWR compactPayload");
assert.equal(tail.topic, "incident-tail");
assert.equal(tail.pinned, false);
assert.equal(tail.closed, false);

// Full writeNow -> read roundtrip preserves the tail recent topic.
const wr = win.__collieCache.writeNow(
  { sup: { router: { alive: true, status: "idle" }, entries: [], pending: [], pinned: [], workers: [], topics, pinned_topics: ["open-1"] }, state: { ok: true, agents: [], shells: [], machines: [] } },
  { origin: "http://127.0.0.1:7788", token: "t1", storage }
);
assert.equal(wr.ok, true);
const snap = win.__collieCache.read({ origin: "http://127.0.0.1:7788", token: "t1", storage });
assert.ok(snap?.sup?.topics?.some((item) => item.root_id === "e99"), "SWR read snapshot must still contain lastUnpinnedTopicRoot");

// Throwing localStorage must degrade gracefully without throwing.
const badStorage = { getItem() { throw new Error("SecurityError"); } };
const safeCompacted = win.__collieCache.compactPayload(
  { router: { alive: true, status: "idle" }, entries: [], pending: [], pinned: [], workers: [], topics },
  {},
  { storage: badStorage }
);
assert.equal((safeCompacted?.sup?.topics || []).length, 30, "throwing storage falls back cleanly to 30-topic cap");

// Topic-key preservation via collie.lastUnpinnedTopicMeta survives even when stored root_id differs from sup.topics root_id.
const metaMap = new Map([
  ["collie.lastUnpinnedTopicRoot", "e10"],
  ["collie.lastUnpinnedTopicMeta", JSON.stringify({ rootId: "e10", topic: "incident-tail", title: "Incident Tail" })],
]);
const metaStorage = {
  getItem: (k) => (metaMap.has(k) ? metaMap.get(k) : null),
  setItem: (k, v) => metaMap.set(k, String(v)),
  removeItem: (k) => metaMap.delete(k),
  get length() { return metaMap.size; },
  key: (i) => [...metaMap.keys()][i] ?? null,
};
const metaCompacted = win.__collieCache.compactPayload(
  { router: { alive: true, status: "idle" }, entries: [], pending: [], pinned: [], workers: [], topics, pinned_topics: ["open-1"] },
  {},
  { storage: metaStorage }
);
assert.ok((metaCompacted?.sup?.topics || []).some((item) => item.root_id === "e99" && item.topic === "incident-tail"), "lastUnpinnedTopicMeta topic key preserves tail topic across root_id mismatch");
`
	if out, err := runNodeScript(t, "", cacheScript, cachePath); err != nil {
		t.Fatalf("cache.js recent-slot SWR preservation test failed: %v\n%s", err, string(out))
	}

	// 3. Full DOM & state-machine runtime VM test covering all transitions.
	runtimeScript := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const appSrc = fs.readFileSync(process.argv[1], "utf8");
const i18nSrc = fs.readFileSync(path.join(process.cwd(), "i18n.js"), "utf8");
const cacheSrc = fs.readFileSync(path.join(process.cwd(), "cache.js"), "utf8");

function makeHarness(initialLS = {}) {
  const lsMap = new Map(Object.entries(initialLS));
  const localStorage = {
    getItem: (k) => (lsMap.has(k) ? lsMap.get(k) : null),
    setItem: (k, v) => lsMap.set(k, String(v)),
    removeItem: (k) => lsMap.delete(k),
    get length() { return lsMap.size; },
    key: (i) => [...lsMap.keys()][i] ?? null,
  };

  function makeClassList(el) {
    const set = new Set();
    const sync = () => { el._className = [...set].join(" "); };
    return {
      _setFromString(s) { set.clear(); for (const c of String(s || "").trim().split(/\s+/)) if (c) set.add(c); sync(); },
      add: (...cs) => { for (const c of cs) if (c) set.add(c); sync(); },
      remove: (...cs) => { for (const c of cs) if (c) set.delete(c); sync(); },
      toggle: (c, f) => { const on = f === undefined ? !set.has(c) : !!f; if (on) set.add(c); else set.delete(c); sync(); return on; },
      contains: (c) => set.has(c),
      toString: () => [...set].join(" "),
    };
  }

  const docListeners = new Map();
  const byId = new Map();
  function makeEl(id = "", tag = "DIV") {
    const listeners = new Map();
    const subBySel = new Map();
    const styleProps = new Map();
    let popOpen = false;
    const el = {
      id, tagName: tag, hidden: false, _className: "", _html: "", textContent: "", value: "",
      title: "", placeholder: "", disabled: false, tabIndex: 0, isContentEditable: false,
      scrollTop: 0, scrollLeft: 0, scrollHeight: 1200, scrollWidth: 420, clientHeight: 600, clientWidth: 760,
      offsetLeft: 0, offsetWidth: 84, offsetHeight: 28,
      isConnected: true, parentNode: null, dataset: {}, attrs: {}, children: [],
      style: {
        setProperty(k, v) { styleProps.set(k, String(v)); },
        removeProperty(k) { styleProps.delete(k); },
        getPropertyValue(k) { return styleProps.get(k) || ""; },
      },
      setAttribute(k, v) {
        this.attrs[k] = String(v);
        if (k === "class") this.classList._setFromString(v);
        if (k.startsWith("data-")) {
          const dk = k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
          this.dataset[dk] = String(v);
        }
      },
      getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k) ? this.attrs[k] : null; },
      hasAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attrs, k); },
      removeAttribute(k) { delete this.attrs[k]; },
      addEventListener(t, fn) { if (!listeners.has(t)) listeners.set(t, []); listeners.get(t).push(fn); },
      removeEventListener(t, fn) { const l = listeners.get(t); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
      dispatchEvent(ev) {
        const e = { defaultPrevented: false, propagationStopped: false, bubbles: ev?.bubbles !== false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() { this.propagationStopped = true; }, target: this, currentTarget: this, ...ev };
        let cur = this;
        while (cur) {
          e.currentTarget = cur;
          for (const fn of [...(cur._listeners?.get(e.type) || [])]) fn(e);
          if (!e.bubbles || e.propagationStopped) break;
          cur = cur.parentNode;
        }
        if (e.bubbles && !e.propagationStopped) {
          for (const fn of [...(docListeners.get(e.type) || [])]) fn(e);
        }
        return e;
      },
      _listeners: listeners,
      append(...cs) { for (const c of cs) this.appendChild(c); },
      appendChild(c) {
        if (c && typeof c === "object") {
          if (c.parentNode) c.parentNode.removeChild(c);
          c.parentNode = this;
          this.children.push(c);
        }
        return c;
      },
      removeChild(c) {
        const i = this.children.indexOf(c);
        if (i >= 0) this.children.splice(i, 1);
        if (c) c.parentNode = null;
        return c;
      },
      insertBefore(c, ref) {
        if (!c || typeof c !== "object") return c;
        if (c.parentNode) c.parentNode.removeChild(c);
        c.parentNode = this;
        const idx = ref ? this.children.indexOf(ref) : -1;
        if (idx >= 0) this.children.splice(idx, 0, c);
        else this.children.push(c);
        return c;
      },
      remove() { this.parentNode?.removeChild?.(this); },
      replaceChildren(...cs) { this.children.length = 0; for (const c of cs) this.appendChild(c); },
      focus() { doc.activeElement = this; },
      blur() { if (doc.activeElement === this) doc.activeElement = doc.body; },
      select() {},
      scrollIntoView() {},
      showPopover() { popOpen = true; },
      hidePopover() { popOpen = false; },
      animate() { return { finished: Promise.resolve(), cancel() {}, finish() {} }; },
      getAnimations() { return []; },
      getBoundingClientRect() {
        if (this.parentNode?.id === "tc-track") {
          const vis = this.parentNode.children.filter((c) => !c.hidden && (c.classList.contains("tc-seg-item") || c.classList.contains("tc-sep")));
          const idx = vis.indexOf(this);
          let left = 360;
          for (let i = 0; i < idx; i++) left += (vis[i].classList.contains("tc-sep") ? 9 : 88) + 3;
          const w = this.classList.contains("tc-sep") ? 9 : 88;
          return { top: 14, bottom: 42, left, right: left + w, width: this.hidden ? 0 : w, height: this.hidden ? 0 : 28 };
        }
        return { top: 0, bottom: 600, left: 0, right: 760, width: 760, height: 600 };
      },
      matches(sel) {
        if (sel === ":popover-open") return popOpen;
        return String(sel || "").split(",").some((part) => {
          const p = part.trim();
          if (p.startsWith("#")) return this.id === p.slice(1);
          if (p.startsWith(".")) return p.slice(1).split(".").every((c) => this.classList.contains(c.split("[")[0]));
          return false;
        });
      },
      closest(sel) {
        let cur = this;
        while (cur) {
          if (cur.matches?.(sel)) return cur;
          cur = cur.parentNode;
        }
        return null;
      },
      contains(n) { let cur = n; while (cur) { if (cur === this) return true; cur = cur.parentNode; } return false; },
      querySelector(sel) {
        const hit = this.querySelectorAll(sel)[0];
        if (hit) return hit;
        const m = String(sel || "").match(/^#([a-zA-Z0-9_-]+)$/);
        if (m) return getEl(m[1]);
        if (this.id === "super-thread" || this.id === "topic-crumb" || this.id === "tc-track" || this.id === "tsb-more-list" || this.classList.contains("tc-seg-item") || this.classList.contains("tc-pin-lbl")) return null;
        if (!subBySel.has(sel)) subBySel.set(sel, makeEl("", "DIV"));
        return subBySel.get(sel);
      },
      querySelectorAll(sel) {
        const out = [];
        const walk = (n) => {
          for (const c of (n.children || [])) {
            if (c.matches?.(sel)) out.push(c);
            walk(c);
          }
        };
        walk(this);
        return out;
      },
    };
    el.classList = makeClassList(el);
    Object.defineProperty(el, "className", {
      get: () => el._className,
      set: (v) => el.classList._setFromString(v),
    });
    Object.defineProperty(el, "innerHTML", {
      get: () => el._html,
      set: (v) => { el._html = String(v ?? ""); },
    });
    Object.defineProperty(el, "nextSibling", {
      get: () => {
        if (!el.parentNode) return null;
        const i = el.parentNode.children.indexOf(el);
        return i >= 0 ? (el.parentNode.children[i + 1] || null) : null;
      },
    });
    Object.defineProperty(el, "parentElement", { get: () => el.parentNode });
    return el;
  }

  function getEl(id, tag = "DIV") {
    if (!byId.has(id)) byId.set(id, makeEl(id, tag));
    return byId.get(id);
  }

  const vCollie = getEl("v-collie");
  const topicCrumb = getEl("topic-crumb");
  topicCrumb.className = "topic-crumb";
  topicCrumb.hidden = true;
  const tcTrack = getEl("tc-track");
  tcTrack.className = "tc-track";
  const tcThumb = getEl("tc-thumb", "SPAN");
  tcThumb.className = "tc-thumb"; tcThumb.hidden = true;
  const tcMainBtn = getEl("tc-main-btn", "BUTTON");
  tcMainBtn.className = "tc-seg-item tc-main-item is-selected";
  const tcMainLbl = makeEl("", "SPAN"); tcMainLbl.className = "tc-pin-lbl";
  const tcMainTxt = makeEl("", "SPAN"); tcMainTxt.className = "tc-pin-txt"; tcMainTxt.textContent = "主对话";
  tcMainLbl.appendChild(tcMainTxt); tcMainBtn.appendChild(tcMainLbl);
  const tcTodayBtn = getEl("tc-today-btn", "BUTTON");
  tcTodayBtn.className = "tc-seg-item tc-today-item";
  const tcTodayLbl = makeEl("", "SPAN"); tcTodayLbl.className = "tc-pin-lbl";
  const tcTodayTxt = makeEl("", "SPAN"); tcTodayTxt.className = "tc-pin-txt"; tcTodayTxt.textContent = "今日";
  tcTodayLbl.appendChild(tcTodayTxt); tcTodayBtn.appendChild(tcTodayLbl);
  const tcMainSep = getEl("tc-main-sep", "SPAN");
  tcMainSep.className = "tc-sep";
  const tcRecentSep = getEl("tc-recent-sep", "SPAN");
  tcRecentSep.className = "tc-sep tc-recent-sep";
  tcRecentSep.hidden = true;
  tcTrack.append(tcThumb, tcMainBtn, tcTodayBtn, tcMainSep, tcRecentSep);

  const tsbRenameForm = getEl("tsb-rename-form", "FORM"); tsbRenameForm.className = "tsb-rename-form"; tsbRenameForm.hidden = true;
  const tsbTitleInput = getEl("tsb-title-input", "INPUT"); tsbTitleInput.className = "tsb-title-input";
  tsbRenameForm.appendChild(tsbTitleInput);
  topicCrumb.append(tcTrack, tsbRenameForm);

  const tsbMoreBtn = getEl("tsb-more-btn", "BUTTON"); tsbMoreBtn.hidden = true;
  const tcHeadActs = getEl("tc-head-acts", "SPAN"); tcHeadActs.hidden = true; tcHeadActs.appendChild(tsbMoreBtn);
  const tsbMoreMenu = getEl("tsb-more-menu");
  const tsbMoreList = getEl("tsb-more-list");
  const tsbActPin = getEl("tsb-act-pin", "BUTTON"); tsbActPin.className = "tsb-more-item"; tsbActPin.dataset.tsbAct = "pin";
  const tsbActRename = getEl("tsb-act-rename", "BUTTON"); tsbActRename.className = "tsb-more-item"; tsbActRename.dataset.tsbAct = "rename";
  const tsbActSep = getEl("tsb-act-sep", "HR");
  const tsbActClose = getEl("tsb-act-close", "BUTTON"); tsbActClose.className = "tsb-more-item"; tsbActClose.dataset.tsbAct = "close";
  tsbMoreList.append(tsbActPin, tsbActRename, tsbActSep, tsbActClose);
  tsbMoreMenu.appendChild(tsbMoreList);

  const tcCtxMenu = getEl("tc-ctx-menu");
  const tcCtxList = getEl("tc-ctx-list");
  const tcCtxPin = getEl("tc-ctx-pin", "BUTTON"); tcCtxPin.className = "tsb-more-item";
  const tcCtxRename = getEl("tc-ctx-rename", "BUTTON"); tcCtxRename.className = "tsb-more-item";
  const tcCtxSep = getEl("tc-ctx-sep", "HR");
  const tcCtxClose = getEl("tc-ctx-close", "BUTTON"); tcCtxClose.className = "tsb-more-item";
  tcCtxList.append(tcCtxPin, tcCtxRename, tcCtxSep, tcCtxClose);
  tcCtxMenu.appendChild(tcCtxList);

  const superBody = makeEl("super-body");
  const superThread = getEl("super-thread");
  superBody.appendChild(superThread);
  const superInput = getEl("super-input", "TEXTAREA");
  const thPopList = getEl("th-pop-list");
  const todayPane = getEl("today-pane"); todayPane.hidden = true;
  vCollie.append(topicCrumb, tcHeadActs, superBody, superInput, todayPane);

  const doc = {
    body: makeEl("body", "BODY"),
    documentElement: makeEl("html", "HTML"),
    activeElement: null,
    visibilityState: "visible",
    hidden: false,
    getElementById: (id) => byId.get(id) || null,
    querySelector: (sel) => {
      if (!sel) return null;
      const m = String(sel).match(/^#([a-zA-Z0-9_-]+)$/);
      if (m) return getEl(m[1]);
      if (sel.startsWith("#")) return byId.get(sel.slice(1).split(/[\s.]/)[0]) || makeEl("");
      return makeEl("");
    },
    querySelectorAll: () => [],
    createElement: (tag) => makeEl("", String(tag || "DIV").toUpperCase()),
    addEventListener: (t, fn) => { if (!docListeners.has(t)) docListeners.set(t, []); docListeners.get(t).push(fn); },
    removeEventListener: () => {},
    dispatchEvent(ev) {
      const e = { defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, target: doc.body, ...ev };
      for (const fn of [...(docListeners.get(e.type) || [])]) fn(e);
      return e;
    },
  };
  doc.activeElement = doc.body;

  const apiCalls = [];
  let serverPins = [];
  let sayFailNext = false;
  let saySeq = 500;
  let nextOrganizeBody = null;
  let topicViewHandler = null;
  let nowPerf = 1000;

  const win = {
    document: doc,
    location: { hash: "#/collie", origin: "http://127.0.0.1:7788", pathname: "/", search: "" },
    history: {
      replaceState(_st, _t, url) { const i = String(url || "").indexOf("#"); if (i >= 0) win.location.hash = String(url).slice(i); },
      pushState(_st, _t, url) { const i = String(url || "").indexOf("#"); if (i >= 0) win.location.hash = String(url).slice(i); },
    },
    navigator: { userAgent: "Mozilla/5.0", clipboard: { writeText: async () => {} } },
    localStorage,
    sessionStorage: localStorage,
    innerWidth: 1440, innerHeight: 900, devicePixelRatio: 2,
    matchMedia: (q) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }),
    getComputedStyle: () => ({ getPropertyValue: () => "", scrollPaddingTop: "0px" }),
    requestAnimationFrame: (fn) => { fn(nowPerf); return 1; },
    cancelAnimationFrame() {},
    setTimeout: () => 1,
    clearTimeout() {},
    setInterval: () => 1,
    clearInterval() {},
    addEventListener() {},
    removeEventListener() {},
    dispatchEvent() {},
    Event: class { constructor(t) { this.type = t; } },
    CustomEvent: class { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
    performance: { now: () => (nowPerf += 10) },
    ResizeObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    EventSource: class { close() {} addEventListener() {} },
    CSS: { escape: (s) => String(s), supports: () => true },
    fetch: async (url, init = {}) => {
      const body = init.body ? JSON.parse(init.body) : null;
      apiCalls.push({ url: String(url), method: init.method || "GET", body });
      if (String(url).includes("/api/super/topics/pin")) {
        if (Array.isArray(body?.order)) {
          serverPins = body.order.slice();
        } else if (body?.topic) {
          serverPins = serverPins.filter((x) => x !== body.topic);
          if (body.pinned) serverPins.push(body.topic);
        }
        return { ok: true, status: 200, headers: { get: () => "" }, text: async () => JSON.stringify({ pinned_topics: serverPins.slice() }) };
      }
      if (String(url).includes("/api/super/topics/close")) {
        return { ok: true, status: 200, headers: { get: () => "" }, text: async () => JSON.stringify({ ok: true }) };
      }
      if (String(url).includes("/api/super/topics/organize")) {
        const resp = nextOrganizeBody || { from: body?.from || "", to: body?.to || "", root_id: body?.thread_root || "" };
        nextOrganizeBody = null;
        return { ok: true, status: 200, headers: { get: () => "" }, text: async () => JSON.stringify(resp) };
      }
      if (String(url).includes("/api/super/say")) {
        if (sayFailNext) {
          sayFailNext = false;
          return { ok: false, status: 500, headers: { get: () => "" }, text: async () => JSON.stringify({ error: "send failed" }) };
        }
        return { ok: true, status: 200, headers: { get: () => "" }, text: async () => JSON.stringify({ entry: "e" + (++saySeq) }) };
      }
      if (String(url).includes("/api/super/topics/view")) {
        if (typeof topicViewHandler === "function") {
          const r = topicViewHandler(String(url));
          if (r) {
            return {
              ok: r.status ? (r.status >= 200 && r.status < 300) : true,
              status: r.status || 200,
              headers: { get: () => "" },
              text: async () => JSON.stringify(r.body ?? r),
            };
          }
        }
        return { ok: false, status: 404, headers: { get: () => "" }, text: async () => JSON.stringify({ error: "not found" }) };
      }
      if (String(url).includes("/api/super/today")) {
        return { ok: true, status: 200, headers: { get: () => "" }, text: async () => JSON.stringify({ date: "2026-12-29", needs_you: [], in_progress: [], done: [] }) };
      }
      return { ok: true, status: 200, headers: { get: () => "" }, text: async () => "{}" };
    },
    Date, URL, URLSearchParams, Map, Set, WeakMap, WeakSet, Promise, Error, RegExp, JSON, Math, Number, String, Boolean, Array, Object, Symbol, Intl, console,
  };
  win.window = win; win.self = win; win.globalThis = win;

  const ctx = vm.createContext(win);
  vm.runInContext(i18nSrc, ctx);
  win.CollieI18n.setLang("zh", { persist: false, notify: false });
  vm.runInContext(cacheSrc, ctx);

  const injected = appSrc.replace(
    /\n\}\)\(\);\s*$/,
    "\n  globalThis.__T = {\n" +
    "    setData(data, flags = {}) {\n" +
    "      view = 'collie';\n" +
    "      if ('booted' in flags) booted = flags.booted; else booted = true;\n" +
    "      if ('cachePreAuth' in flags) cachePreAuth = flags.cachePreAuth; else cachePreAuth = false;\n" +
    "      if ('hydratedFromCache' in flags) hydratedFromCache = flags.hydratedFromCache; else hydratedFromCache = false;\n" +
    "      if ('liveSuperSynced' in flags) liveSuperSynced = flags.liveSuperSynced; else liveSuperSynced = true;\n" +
    "      sup.chat_revision = data.chat_revision ?? 1;\n" +
    "      sup.entries = data.entries || [];\n" +
    "      sup.topics = data.topics || [];\n" +
    "      sup.threads = data.threads || [];\n" +
    "      sup.workers = data.workers || [];\n" +
    "      sup.pending = data.pending || [];\n" +
    "      if (Array.isArray(data.pinned_topics)) { serverHasPinnedTopics = true; sup.pinned_topics = data.pinned_topics.slice(); pinnedTopicsLocal.clear(); }\n" +
    "      _topicInfoCache = _topicRenderKeyCache = null; _tsbUiSig = '';\n" +
    "      syncTopicStageUI();\n" +
    "    },\n" +
    "    pushSSE(patch) {\n" +
    "      sup.chat_revision = (sup.chat_revision || 1) + 1;\n" +
    "      if (patch.entries) sup.entries = patch.entries;\n" +
    "      if (patch.topics) sup.topics = patch.topics;\n" +
    "      if (patch.workers) sup.workers = patch.workers;\n" +
    "      if (patch.pending) sup.pending = patch.pending;\n" +
    "      if (Array.isArray(patch.pinned_topics)) reconcileNotebookPinnedTopics(patch.pinned_topics.slice(), { skipRender: true });\n" +
    "      _topicInfoCache = _topicRenderKeyCache = null; _tsbUiSig = '';\n" +
    "      renderCollieThreadsMenu();\n" +
    "      syncTopicStageUI();\n" +
    "    },\n" +
    "    reconcileDel: (nextSnap) => { reconcileChatDeletion(nextSnap); _tsbUiSig = ''; syncTopicStageUI(); },\n" +
    "    enter: (root, topic) => enterTopicFilter(root, '', root, { immediate: true, _loaded: true, defaultBottom: true, ...(topic ? { fallbackTopic: topic } : {}) }),\n" +
    "    enterRaw: (root, focus = '', anchor = '', opts = {}) => enterTopicFilter(root, focus, anchor, opts),\n" +
    "    togglePin: (pinKey, rootId = '', topic = '', title = '') => toggleTopicPin(pinKey, rootId, topic, title),\n" +
    "    clearLRU: () => clearTopicSliceLRU(),\n" +
    "    migrateRoot: (from, to, topic = '') => migrateLastUnpinnedTopicRoot(from, to, topic),\n" +
    "    probeTarget: (targetId, curTh, curKey) => probeTargetInActiveTopicServer(targetId, curTh, curKey),\n" +
    "    exit: () => exitTopicFilter({ immediate: true }),\n" +
    "    enterToday: () => enterTodayView('', { immediate: true, skipHash: true }),\n" +
    "    exitToday: () => exitTodayView({ immediate: true, skipHash: true }),\n" +
    "    send: (text, re, opts) => sendSuper(text, re || null, false, 'cid-' + Math.random(), opts || {}),\n" +
    "    submitRename: (ctx, to) => submitTopicRename('stage', ctx, to),\n" +
    "    sync: () => syncTopicStageUI(),\n" +
    "    state: () => ({ activeRoot: activeThreadRoot, todayActive: !!todayViewActive, recentRoot: getLastUnpinnedTopicRoot(), recentMeta: getLastUnpinnedTopicMeta() }),\n" +
    "  };\n})();\n"
  );
  vm.runInContext(injected, ctx);

  const pinBtns = () => tcTrack.children.filter((c) => c.classList?.contains?.("tc-pin-item"));
  const segBtns = () => tcTrack.children.filter((c) => c.classList?.contains?.("tc-seg-item"));
  const segText = (el) => el.querySelector(".tc-pin-txt")?.textContent || "";
  const visibleOrder = () => segBtns().map((c) => (c.classList.contains("is-selected") ? "*" : "") + segText(c));
  const flush = async () => { for (let i = 0; i < 6; i++) await new Promise((r) => setImmediate(r)); };

  return {
    T: win.__T, doc, win, lsMap, apiCalls,
    tcTrack, tcMainBtn, tcTodayBtn, tcMainSep, tcRecentSep, topicCrumb,
    tsbMoreMenu, tsbActPin, tsbActClose, tcCtxMenu, tcCtxPin, tcCtxClose,
    pinBtns, segBtns, segText, visibleOrder, flush,
    setServerPins: (p) => { serverPins = p.slice(); },
    setSayFailNext: (v) => { sayFailNext = !!v; },
    setNextOrganize: (b) => { nextOrganizeBody = b; },
    setTopicViewHandler: (fn) => { topicViewHandler = fn; },
    advancePerf: (ms) => { nowPerf += ms; },
  };
}

(async () => {
  const mkTopics = (specs) => specs.map(([id, topic, extra = {}]) => ({
    root_id: id, latest_id: id, total_count: 1, topic, title: topic,
    latest_at: "2026-12-29T10:00:00Z", entry_ids: [id], closed: false, ...extra,
  }));
  const mkEntries = (specs) => specs.map(([id, topic]) => ({
    id, role: "user", thread: "chat:main", text: "msg " + id, topic, at: "2026-12-29T10:00:00Z",
  }));

  const specs = [
    ["e10", "发版规划", { pinned: true }],
    ["e20", "设计评审", { pinned: true }],
    ["e30", "文档整理", { pinned: true }],
    ["e40", "性能压测", { pinned: true }],
    ["e50", "线上排障", { pinned: false }],
    ["e60", "依赖升级", { pinned: false }],
    ["e70", "安全审计", { pinned: true }],
  ];
  const baseEntries = mkEntries(specs);
  const baseTopics = mkTopics(specs);

  // ── 1. Quota 4 pinned + 1 recent: enter unpinned -> switch back to Main / Today / Pinned retains recent slot ──
  {
    const H = makeHarness();
    const pins4 = ["发版规划", "设计评审", "文档整理", "性能压测"];
    H.setServerPins(pins4);
    H.T.setData({ entries: baseEntries, topics: baseTopics, pinned_topics: pins4 });
    assert.deepEqual(H.visibleOrder(), ["*主对话", "今日", "发版规划", "设计评审", "文档整理", "性能压测"]);
    assert.equal(H.tcRecentSep.hidden, true, "no recent slot -> recent divider stays hidden");

    // Human enters unpinned open named topic e50 ("线上排障")
    H.T.enter("e50", "线上排障");
    assert.equal(H.T.state().recentRoot, "e50");
    assert.equal(H.lsMap.get("collie.lastUnpinnedTopicRoot"), "e50", "persists lastUnpinnedTopicRoot to localStorage");
    assert.deepEqual(H.visibleOrder(), ["主对话", "今日", "发版规划", "设计评审", "文档整理", "性能压测", "*线上排障"], "4 pinned + 1 recent active");
    assert.equal(H.tcRecentSep.hidden, false, "divider between pinned group and recent slot must be visible");
    assert.equal(H.tcRecentSep.nextSibling, H.pinBtns()[4], "divider must sit directly before recent pill");
    assert.equal(H.pinBtns()[4].classList.contains("is-recent"), true);
    assert.ok(H.pinBtns()[4].querySelector(".tc-recent-ico"), "recent pill renders subtle clock icon");
    assert.equal(H.pinBtns()[4].getAttribute("aria-description"), "最近打开的未置顶话题");

    // Switch back to Main (全部): recent slot stays persistent!
    H.tcMainBtn.dispatchEvent({ type: "click" });
    assert.equal(H.T.state().activeRoot, null);
    assert.deepEqual(H.visibleOrder(), ["*主对话", "今日", "发版规划", "设计评审", "文档整理", "性能压测", "线上排障"], "switching to Main retains recent slot");
    assert.equal(H.tcRecentSep.hidden, false, "divider stays visible on Main");
    assert.equal(H.pinBtns()[4].classList.contains("is-recent"), true);

    // Switch to Today (今日): recent slot stays persistent!
    H.T.enterToday();
    assert.equal(H.T.state().todayActive, true);
    assert.deepEqual(H.visibleOrder(), ["主对话", "*今日", "发版规划", "设计评审", "文档整理", "性能压测", "线上排障"], "switching to Today retains recent slot");
    H.T.exitToday();

    // Switch to Pinned topic P2 ("设计评审"): recent slot stays persistent & clickable to jump back!
    H.pinBtns()[1].dispatchEvent({ type: "click" });
    assert.equal(H.T.state().activeRoot, "e20");
    assert.deepEqual(H.visibleOrder(), ["主对话", "今日", "发版规划", "*设计评审", "文档整理", "性能压测", "线上排障"], "switching to pinned topic retains recent slot");
    assert.equal(H.T.state().recentRoot, "e50", "entering pinned topic must NOT overwrite recent slot");

    // Click recent slot -> jumps directly back into e50!
    H.pinBtns()[4].dispatchEvent({ type: "click" });
    assert.equal(H.T.state().activeRoot, "e50", "clicking recent slot jumps straight back");
    assert.deepEqual(H.visibleOrder(), ["主对话", "今日", "发版规划", "设计评审", "文档整理", "性能压测", "*线上排障"]);

    // Enter a DIFFERENT unpinned topic e60 -> replaces e50 (NEVER 2 unpinned pills!)
    H.T.enter("e60", "依赖升级");
    assert.equal(H.T.state().recentRoot, "e60");
    assert.equal(H.pinBtns().filter((b) => b.classList.contains("is-temp")).length, 1, "at most 1 unpinned pill in topbar");
    assert.deepEqual(H.visibleOrder(), ["主对话", "今日", "发版规划", "设计评审", "文档整理", "性能压测", "*依赖升级"]);

    // 5th overflow pinned topic e70 ("安全审计"): uses the right-hand recent slot BOTH while active AND after switching back to Main/top-4 pins!
    const pins5 = [...pins4, "安全审计"];
    H.setServerPins(pins5);
    H.T.pushSSE({ pinned_topics: pins5 });
    H.T.enter("e70", "安全审计");
    assert.equal(H.T.state().recentRoot, "e70", "entering 5th pinned topic records it in the recent slot");
    assert.equal(H.pinBtns().length, 5, "4 pinned + 1 active overflow pill (never 6 pills / no recent+temp coexistence)");
    assert.deepEqual(H.visibleOrder(), ["主对话", "今日", "发版规划", "设计评审", "文档整理", "性能压测", "*安全审计"]);
    assert.equal(H.pinBtns()[4].classList.contains("is-recent"), true, "5th overflow pinned topic reuses right-hand recent/temp slot while active");
    assert.equal(H.pinBtns()[4].classList.contains("is-selected"), true, "5th overflow pinned topic is highlighted as selected");
    assert.equal(H.pinBtns()[4].querySelector(".tc-recent-ico"), null, "5th overflow pinned topic omits unpinned clock icon");
    assert.equal(H.pinBtns()[4].getAttribute("aria-description"), null, "5th overflow pinned topic does not claim to be unpinned");
    assert.equal(H.tcRecentSep.hidden, false, "5th overflow pinned topic shows hairline divider after permanent 4 pins");
    // Right-click #tc-ctx-menu on active 5th overflow pinned topic recognizes pinned state and shows Unpin.
    H.pinBtns()[4].dispatchEvent({ type: "contextmenu", clientX: 640, clientY: 28 });
    assert.equal(H.tcCtxPin.textContent, "取消置顶话题", "context menu on 5th overflow pinned topic shows unpin action");
    // Returning to Main keeps the 5th overflow pinned topic retained in the recent slot!
    H.tcMainBtn.dispatchEvent({ type: "click" });
    assert.equal(H.T.state().recentRoot, "e70", "5th overflow pinned topic stays in recentRoot after switching to Main");
    assert.deepEqual(H.visibleOrder(), ["*主对话", "今日", "发版规划", "设计评审", "文档整理", "性能压测", "安全审计"], "returning to Main retains 5th overflow pinned topic in recent slot");
    assert.equal(H.tcRecentSep.hidden, false);
    assert.equal(H.pinBtns()[4].classList.contains("is-recent"), true);
    // Right-click #tc-ctx-menu on inactive retained 5th overflow pinned topic still recognizes pinned state!
    H.pinBtns()[4].dispatchEvent({ type: "contextmenu", clientX: 640, clientY: 28 });
    assert.equal(H.tcCtxPin.textContent, "取消置顶话题", "context menu on retained 5th overflow pinned topic still shows unpin action");
    // Entering top-4 pinned topic e10 also retains e70 in recent slot!
    H.T.enter("e10", "发版规划");
    assert.deepEqual(H.visibleOrder(), ["主对话", "今日", "*发版规划", "设计评审", "文档整理", "性能压测", "安全审计"], "switching to a top-4 pin retains 5th overflow pinned topic in recent slot");
    // Re-enter e60 to continue background SSE / drag-and-drop checks on an unpinned recent topic.
    H.T.enter("e60", "依赖升级");
    H.tcMainBtn.dispatchEvent({ type: "click" });

    // ── 2. Background SSE noise NEVER overwrites recent slot ──
    const noisyTopics = [
      ...baseTopics,
      { root_id: "e80", latest_id: "e81", total_count: 3, topic: "告警通知", title: "告警通知", unread: true, latest_at: "2026-12-29T10:05:00Z" },
      { root_id: "e82", latest_id: "e83", total_count: 2, topic: "后台Worker回报", title: "后台Worker回报", active_workers: ["w-bench"], latest_at: "2026-12-29T10:06:00Z" },
      { root_id: "e84", latest_id: "e85", total_count: 2, topic: "定时巡检触发", title: "定时巡检触发", has_waiting_timer: true, waiting_timer_next_run: "2026-12-29T11:00:00Z", latest_at: "2026-12-29T10:07:00Z" },
    ];
    H.T.pushSSE({ topics: noisyTopics, workers: [{ name: "w-bench", status: "working", topic: "后台Worker回报" }] });
    assert.equal(H.T.state().recentRoot, "e60", "background SSE new message/worker/timer in other unpinned topics MUST NOT hijack recent slot");
    assert.deepEqual(H.visibleOrder(), ["*主对话", "今日", "发版规划", "设计评审", "文档整理", "性能压测", "依赖升级"]);

    // Live status update on the recent slot topic keeps clock icon and omits routine green running dot
    H.T.pushSSE({ topics: noisyTopics.map((t) => (t.root_id === "e60" ? { ...t, router_busy: true } : t)) });
    assert.equal(H.pinBtns()[4].dataset.tcStatus, "running", "recent slot preserves running status metadata");
    assert.equal(H.pinBtns()[4].querySelector(".tc-pin-dot"), null, "recent slot omits routine green running dot in topbar");
    assert.ok(H.pinBtns()[4].querySelector(".tc-recent-ico"), "status update keeps recent clock icon");

    // ── 3. Drag-and-drop strictly excludes recent slot; pinned drag stays before divider & recent slot ──
    const r0 = H.pinBtns()[0].getBoundingClientRect();
    const r2 = H.pinBtns()[2].getBoundingClientRect();
    const r3 = H.pinBtns()[3].getBoundingClientRect();
    const rRecent = H.pinBtns()[4].getBoundingClientRect();

    // Drag attempt starting on recent slot -> ignored!
    H.pinBtns()[4].dispatchEvent({ type: "pointerdown", button: 0, pointerType: "mouse", pointerId: 31, clientX: rRecent.left + 20, clientY: 28 });
    H.doc.dispatchEvent({ type: "pointermove", pointerType: "mouse", pointerId: 31, clientX: r0.left + 10, clientY: 28 });
    assert.equal(H.doc.documentElement.classList.contains("tc-dragging"), false, "recent slot must NOT be draggable");

    // Drag pinned #2 ("文档整理") before pinned #0 ("发版规划") -> reorders pinned only; divider + recent stay rightmost
    H.pinBtns()[2].dispatchEvent({ type: "pointerdown", button: 0, pointerType: "mouse", pointerId: 32, clientX: r2.left + 20, clientY: 28 });
    H.doc.dispatchEvent({ type: "pointermove", pointerType: "mouse", pointerId: 32, clientX: r0.left + 10, clientY: 28 });
    assert.equal(H.doc.documentElement.classList.contains("tc-dragging"), true);
    H.doc.dispatchEvent({ type: "pointerup", button: 0, pointerType: "mouse", pointerId: 32, clientX: r0.left + 10, clientY: 28 });
    await H.flush();
    assert.deepEqual(H.visibleOrder(), ["*主对话", "今日", "文档整理", "发版规划", "设计评审", "性能压测", "依赖升级"]);
    assert.equal(H.tcRecentSep.nextSibling, H.pinBtns()[4], "recent divider stays immediately before recent slot after drag");

    // Drag pinned #0 ("文档整理") to the right end of pinned group -> lands BEFORE divider & recent slot
    const rFirst = H.pinBtns()[0].getBoundingClientRect();
    H.pinBtns()[0].dispatchEvent({ type: "pointerdown", button: 0, pointerType: "mouse", pointerId: 33, clientX: rFirst.left + 20, clientY: 28 });
    H.doc.dispatchEvent({ type: "pointermove", pointerType: "mouse", pointerId: 33, clientX: r3.right + 40, clientY: 28 });
    H.doc.dispatchEvent({ type: "pointerup", button: 0, pointerType: "mouse", pointerId: 33, clientX: r3.right + 40, clientY: 28 });
    await H.flush();
    assert.deepEqual(H.visibleOrder(), ["*主对话", "今日", "发版规划", "设计评审", "性能压测", "文档整理", "依赖升级"]);
    assert.equal(H.tcRecentSep.nextSibling, H.pinBtns()[4], "dragging pinned item to tail never crosses past recent divider");

    // Advance past 260ms post-drag click guard before clicking topbar buttons
    H.advancePerf(400);

    // ── 4. Human send inside unpinned topic updates recent slot; rollback on failure ──
    H.T.enter("e50", "线上排障");
    assert.equal(H.T.state().recentRoot, "e50");
    H.tcMainBtn.dispatchEvent({ type: "click" });
    assert.equal(H.T.state().activeRoot, null);
    // Send in Main with no topic -> preserves e50
    await H.T.send("主对话随手聊一句", null, {});
    assert.equal(H.T.state().recentRoot, "e50", "plain Main send must NOT disturb recent slot");
    // Send targeting unpinned topic e60 ("依赖升级") -> updates to e60; failure rolls back to e50
    H.setSayFailNext(true);
    let failed = false;
    try { await H.T.send("测试回滚", null, { topic: "依赖升级" }); } catch { failed = true; }
    assert.equal(failed, true);
    assert.equal(H.T.state().recentRoot, "e50", "failed send must roll back recent slot to e50");
    // Successful send targeting e60 -> sets recentRoot = e60!
    await H.T.send("升级到 latest", null, { topic: "依赖升级" });
    assert.equal(H.T.state().recentRoot, "e60", "human send in unpinned topic updates recent slot");

    // ── 5. Auto-clear on Pin (via ··· menu), Close (via ··· menu), Delete, and Rename ──
    // 5a) Rename recent topic keeps it in recent slot (including root migration)
    H.T.enter("e60", "依赖升级");
    H.setNextOrganize({ from: "依赖升级", to: "依赖大升级", root_id: "e60" });
    const renOk = await H.T.submitRename({ rootId: "e60", fromTopic: "依赖升级" }, "依赖大升级");
    assert.equal(renOk, true);
    assert.equal(H.T.state().recentRoot, "e60");
    assert.equal(H.segText(H.pinBtns()[4]), "依赖大升级");

    // 5b) Pin via ··· menu -> promotes & clears recent slot + localStorage + hides divider
    H.tsbMoreMenu.dispatchEvent({ type: "click", target: H.tsbActPin });
    await H.flush();
    assert.equal(H.T.state().recentRoot, "", "pinning recent topic via ··· menu clears recent slot");
    assert.equal(H.lsMap.has("collie.lastUnpinnedTopicRoot"), false, "pinning clears localStorage key");
    assert.equal(H.tcRecentSep.hidden, false, "active 5th overflow pinned topic keeps recent divider while selected");
    assert.equal(H.pinBtns()[4].querySelector(".tc-recent-ico"), null, "active 5th overflow pinned topic removes unpinned clock icon");

    // 5c) Close via ··· menu -> clears recent slot + localStorage + hides after exit (no placeholder)
    H.T.enter("e50", "线上排障");
    assert.equal(H.T.state().recentRoot, "e50");
    H.tsbMoreMenu.dispatchEvent({ type: "click", target: H.tsbActClose });
    await H.flush();
    assert.equal(H.T.state().recentRoot, "", "closing recent topic via ··· menu clears recent slot");
    assert.equal(H.lsMap.has("collie.lastUnpinnedTopicRoot"), false);
    assert.equal(H.tcRecentSep.hidden, true);
    H.tcMainBtn.dispatchEvent({ type: "click" });
    assert.equal(H.pinBtns().some((b) => b.dataset.tcRoot === "e50"), false, "closed topic leaves no placeholder in topbar");

    // 5d) Delete via reconcileChatDeletion & disappearing from live topics -> auto-clears recent slot
    H.T.pushSSE({ topics: baseTopics });
    H.T.enter("e50", "线上排障");
    H.tcMainBtn.dispatchEvent({ type: "click" });
    assert.equal(H.T.state().recentRoot, "e50");
    H.T.reconcileDel({
      chat_revision: 99,
      deleted_entries: ["e50"],
      entries: baseEntries.filter((e) => e.id !== "e50"),
      topics: baseTopics.filter((t) => t.root_id !== "e50"),
      threads: [],
    });
    assert.equal(H.T.state().recentRoot, "", "deleting recent topic root via reconcileChatDeletion auto-clears recent slot");
    assert.equal(H.lsMap.has("collie.lastUnpinnedTopicRoot"), false);
    assert.equal(H.tcRecentSep.hidden, true);

    // Also verify disappearing from live sup.topics without deleted_entries auto-clears recent slot
    H.T.pushSSE({ topics: baseTopics });
    H.T.enter("e50", "线上排障");
    H.tcMainBtn.dispatchEvent({ type: "click" });
    assert.equal(H.T.state().recentRoot, "e50");
    H.T.pushSSE({ topics: baseTopics.filter((t) => t.root_id !== "e50") });
    assert.equal(H.T.state().recentRoot, "", "topic disappearing from live sup.topics auto-clears recent slot");
    assert.equal(H.lsMap.has("collie.lastUnpinnedTopicRoot"), false);
    assert.equal(H.tcRecentSep.hidden, true);

    // 5e) Entering unnamed thread or closed topic MUST NOT overwrite saved recent slot
    const withClosedAndUntitled = [
      ...baseTopics,
      { root_id: "e91", latest_id: "e91", total_count: 1, topic: "", title: "无标题消息", latest_at: "2026-12-29T10:10:00Z", entry_ids: ["e91"], closed: false },
      { root_id: "e92", latest_id: "e92", total_count: 1, topic: "已归档旧事", title: "已归档旧事", latest_at: "2026-12-29T10:11:00Z", entry_ids: ["e92"], closed: true },
    ];
    const entriesWithExtra = [
      ...baseEntries,
      { id: "e91", role: "user", thread: "chat:main", text: "无标题消息", at: "2026-12-29T10:10:00Z" },
      { id: "e92", role: "user", thread: "chat:main", text: "已归档", topic: "已归档旧事", at: "2026-12-29T10:11:00Z" },
    ];
    H.T.pushSSE({ entries: entriesWithExtra, topics: withClosedAndUntitled });
    H.T.enter("e50", "线上排障");
    assert.equal(H.T.state().recentRoot, "e50");
    H.T.enter("e91", "");
    assert.equal(H.T.state().recentRoot, "e50", "entering unnamed thread must NOT overwrite recent slot");
    H.T.enter("e92", "已归档旧事");
    assert.equal(H.T.state().recentRoot, "e50", "entering closed topic must NOT overwrite recent slot");
    H.tcMainBtn.dispatchEvent({ type: "click" });
    assert.equal(H.pinBtns()[4].dataset.tcRoot, "e50", "saved open unpinned topic restores cleanly on Main");

    // 5f) Right-click context menu on unselected recent slot can close & auto-clear without entering
    H.pinBtns()[4].dispatchEvent({ type: "contextmenu", clientX: 920, clientY: 28 });
    assert.equal(H.tcCtxClose.textContent, "结束话题");
    H.tcCtxClose.dispatchEvent({ type: "click" });
    await H.flush();
    assert.equal(H.T.state().activeRoot, null);
    assert.equal(H.T.state().recentRoot, "", "right-click closing inactive recent slot clears it immediately");
    assert.equal(H.tcRecentSep.hidden, true);
  }

  // ── 6. 0-pin layout: recent slot appears without duplicate divider ──
  {
    const H = makeHarness();
    const zeroPinTopics = mkTopics([["e50", "线上排障", { pinned: false }]]);
    H.T.setData({ entries: mkEntries([["e50", "线上排障"]]), topics: zeroPinTopics, pinned_topics: [] });
    H.T.enter("e50", "线上排障");
    H.tcMainBtn.dispatchEvent({ type: "click" });
    assert.deepEqual(H.visibleOrder(), ["*主对话", "今日", "线上排障"]);
    assert.equal(H.tcMainSep.hidden, false, "main divider separates Main/Today from recent slot");
    assert.equal(H.tcRecentSep.hidden, true, "0 pinned topics must NOT show second divider");
  }

  // ── 7. Refresh SWR & localStorage restoration (cold boot guard -> SWR paint -> live reconcile) ──
  {
    const H = makeHarness({ "collie.lastUnpinnedTopicRoot": "e50" });
    // Before boot/data arrives: syncTopicStageUI MUST NOT wipe persisted localStorage!
    H.T.setData({ chat_revision: 0, entries: [], topics: [], pinned_topics: [] }, { booted: false, cachePreAuth: true, hydratedFromCache: false, liveSuperSynced: false });
    assert.equal(H.lsMap.get("collie.lastUnpinnedTopicRoot"), "e50", "pre-auth cold boot must NOT erase localStorage");

    // SWR cached paint (hydratedFromCache=true, liveSuperSynced=false) restores pinned + recent immediately!
    const swrPins = ["发版规划", "设计评审"];
    H.T.setData(
      { chat_revision: 1, entries: baseEntries, topics: baseTopics, pinned_topics: swrPins },
      { booted: true, cachePreAuth: false, hydratedFromCache: true, liveSuperSynced: false }
    );
    assert.deepEqual(H.visibleOrder(), ["*主对话", "今日", "发版规划", "设计评审", "线上排障"], "SWR cached paint restores persisted recent slot immediately");
    assert.equal(H.tcRecentSep.hidden, false);

    // Live reconcile confirms e50 is still open -> keeps it!
    H.T.setData(
      { chat_revision: 2, entries: baseEntries, topics: baseTopics, pinned_topics: swrPins },
      { booted: true, cachePreAuth: false, hydratedFromCache: false, liveSuperSynced: true }
    );
    assert.deepEqual(H.visibleOrder(), ["*主对话", "今日", "发版规划", "设计评审", "线上排障"]);

    // Live reconcile discovers e50 was closed remotely while offline -> auto-clears!
    H.T.setData(
      { chat_revision: 3, entries: baseEntries, topics: baseTopics.map((t) => (t.root_id === "e50" ? { ...t, closed: true } : t)), pinned_topics: swrPins },
      { booted: true, cachePreAuth: false, hydratedFromCache: false, liveSuperSynced: true }
    );
    assert.equal(H.T.state().recentRoot, "");
    assert.equal(H.lsMap.has("collie.lastUnpinnedTopicRoot"), false);
    assert.equal(H.lsMap.has("collie.lastUnpinnedTopicMeta"), false);
    assert.deepEqual(H.visibleOrder(), ["*主对话", "今日", "发版规划", "设计评审"]);
    assert.equal(H.tcRecentSep.hidden, true);
  }

  // ── 8. Bug 1 + Round-trip click regression: cross-window historical root_id != sup.topics root_id ──
  {
    const H = makeHarness();
    await H.flush();
    const pins4 = ["发版规划", "设计评审", "文档整理", "性能压测"];
    H.setServerPins(pins4);
    const crossTopics = [
      ...baseTopics.slice(0, 4),
      {
        root_id: "e500",
        latest_id: "e505",
        focus_id: "e505",
        total_count: 6,
        topic: "跨天同步",
        title: "跨天同步",
        latest_at: "2026-12-29T11:00:00Z",
        entry_ids: ["e500", "e505"],
        pending_kind: "opt",
        pending_ids: ["e505"],
        closed: false,
      },
    ];
    const crossEntries = [
      ...baseEntries.slice(0, 4),
      { id: "e505", role: "collie", thread: "chat:main", text: "请拍板跨天同步方案", topic: "跨天同步", options: ["继续", "暂停"], at: "2026-12-29T11:00:00Z" },
    ];
    H.setTopicViewHandler((u) => {
      if (u.includes("entry=e505") || u.includes("entry=e500") || u.includes("entry=e120") || u.includes("topic=" + encodeURIComponent("跨天同步"))) {
        return {
          status: 200,
          body: {
            topic: {
              root_id: "e120",
              latest_id: "e505",
              focus_id: "e505",
              total_count: 18,
              topic: "跨天同步",
              title: "跨天同步",
              entry_ids: ["e120", "e500", "e505"],
              has_older: false,
              has_newer: false,
              closed: false,
            },
            entries: [
              { id: "e120", role: "user", thread: "chat:main", text: "历史首条", topic: "跨天同步", at: "2026-12-28T10:00:00Z" },
              { id: "e500", role: "user", thread: "chat:main", text: "热窗首条", topic: "跨天同步", at: "2026-12-29T10:00:00Z" },
              { id: "e505", role: "collie", thread: "chat:main", text: "请拍板跨天同步方案", topic: "跨天同步", options: ["继续", "暂停"], at: "2026-12-29T11:00:00Z" },
            ],
            has_older: false,
            has_newer: false,
          },
        };
      }
      return null;
    });
    H.T.setData({
      chat_revision: 5,
      entries: crossEntries,
      topics: crossTopics,
      pending: [{ id: "e505", topic: "跨天同步", kind: "opt", summary: "请拍板跨天同步方案" }],
      pinned_topics: pins4,
    });

    // 8a) Enter via cold-fetch (simulating message card badge / notebook click) when topics/view returns older root_id e120 vs sup.topics root_id e500.
    H.T.enterRaw("e500", "e505", "e505", { defaultBottom: true });
    await H.flush();
    assert.equal(H.T.state().activeRoot, "e120", "active view adopts full-history root e120");
    assert.equal(H.T.state().recentRoot, "e500", "recent slot aligns to live sup.topics root e500 instead of self-pruning");
    assert.equal(H.lsMap.get("collie.lastUnpinnedTopicRoot"), "e500");
    assert.equal(H.tcRecentSep.hidden, false, "recent divider MUST be visible on frame 1 of entering cross-day topic");
    assert.deepEqual(H.visibleOrder(), ["主对话", "今日", "发版规划", "设计评审", "文档整理", "性能压测", "*跨天同步"]);
    const activeRecentNode = H.pinBtns()[4];
    assert.equal(activeRecentNode.classList.contains("is-recent"), true, "cross-day unpinned topic carries .is-recent");
    assert.ok(activeRecentNode.querySelector(".tc-recent-ico"), "cross-day unpinned topic renders clock icon");
    assert.equal(activeRecentNode.querySelector(".tc-pin-dot")?.className, "tc-pin-dot is-attn", "active pending dot stays visible");

    // 8b) Switch back to Main -> recent pill stays mounted (same DOM node, separator + clock intact).
    H.tcMainBtn.dispatchEvent({ type: "click" });
    assert.equal(H.T.state().activeRoot, null);
    assert.equal(H.T.state().recentRoot, "e500");
    assert.equal(H.tcRecentSep.hidden, false);
    assert.deepEqual(H.visibleOrder(), ["*主对话", "今日", "发版规划", "设计评审", "文档整理", "性能压测", "跨天同步"]);
    assert.equal(H.pinBtns()[4], activeRecentNode, "exiting to Main reuses the exact same recent pill DOM node");
    assert.ok(H.pinBtns()[4].querySelector(".tc-recent-ico"));

    // 8c) Click the ALREADY-RECENT topbar pill itself (LRU-hit path) -> re-enters & stays recent -> switch back to Main -> STILL retained!
    H.pinBtns()[4].dispatchEvent({ type: "click" });
    await H.flush();
    assert.equal(H.T.state().activeRoot, "e120", "clicking recent pill re-enters topic via LRU");
    assert.equal(H.T.state().recentRoot, "e500");
    assert.equal(H.tcRecentSep.hidden, false);
    assert.equal(H.pinBtns()[4].classList.contains("is-recent"), true);
    assert.ok(H.pinBtns()[4].querySelector(".tc-recent-ico"));
    H.tcMainBtn.dispatchEvent({ type: "click" });
    assert.equal(H.T.state().activeRoot, null);
    assert.equal(H.T.state().recentRoot, "e500", "switching from clicked recent pill back to Main must keep recent slot");
    assert.deepEqual(H.visibleOrder(), ["*主对话", "今日", "发版规划", "设计评审", "文档整理", "性能压测", "跨天同步"]);

    // 8d) Clear LRU and click the ALREADY-RECENT topbar pill again (forced cold-fetch path) -> then switch to a Pinned topic -> STILL retained!
    H.T.clearLRU();
    H.pinBtns()[4].dispatchEvent({ type: "click" });
    await H.flush();
    assert.equal(H.T.state().activeRoot, "e120", "forced cold-fetch from topbar recent pill re-enters cleanly");
    assert.equal(H.T.state().recentRoot, "e500");
    assert.equal(H.tcRecentSep.hidden, false);
    H.pinBtns()[0].dispatchEvent({ type: "click" });
    await H.flush();
    assert.equal(H.T.state().activeRoot, "e10", "switched to pinned topic 发版规划");
    assert.equal(H.T.state().recentRoot, "e500", "switching from recent pill to pinned pill must keep recent slot");
    assert.equal(H.tcRecentSep.hidden, false);
    assert.deepEqual(H.visibleOrder(), ["主对话", "今日", "*发版规划", "设计评审", "文档整理", "性能压测", "跨天同步"]);

    // 8e) Pre-existing stale historical root_id in localStorage heals to live sup.topics root_id via meta topicKey instead of pruning.
    const H2 = makeHarness({
      "collie.lastUnpinnedTopicRoot": "e120",
      "collie.lastUnpinnedTopicMeta": JSON.stringify({ rootId: "e120", topic: "跨天同步", title: "跨天同步", latestId: "e505", offWindow: false }),
    });
    H2.setServerPins(pins4);
    H2.T.setData({ chat_revision: 5, entries: crossEntries, topics: crossTopics, pinned_topics: pins4 });
    assert.equal(H2.T.state().recentRoot, "e500", "stale historical root_id auto-heals to live sup.topics root_id");
    assert.equal(H2.lsMap.get("collie.lastUnpinnedTopicRoot"), "e500");
    assert.deepEqual(H2.visibleOrder(), ["*主对话", "今日", "发版规划", "设计评审", "文档整理", "性能压测", "跨天同步"]);
  }

  // ── 9. Bug 2 regression: off-window (>24h / >200-entry) historical unpinned topic persists across exit & reload ──
  {
    const H = makeHarness();
    await H.flush();
    const pins2 = ["发版规划", "设计评审"];
    H.setServerPins(pins2);
    let return404 = false;
    H.setTopicViewHandler((u) => {
      if (u.includes("e12") || u.includes(encodeURIComponent("历史归档专项"))) {
        if (return404) return { status: 404, body: { error: "topic not found" } };
        return {
          status: 200,
          body: {
            topic: {
              root_id: "e12",
              latest_id: "e15",
              focus_id: "e15",
              total_count: 4,
              topic: "历史归档专项",
              title: "历史归档专项",
              entry_ids: ["e12", "e15"],
              has_older: false,
              has_newer: false,
              closed: false,
            },
            entries: [
              { id: "e12", role: "user", thread: "chat:main", text: "三天前的专项", topic: "历史归档专项", at: "2026-12-26T08:00:00Z" },
              { id: "e15", role: "collie", thread: "chat:main", text: "专项记录完成", topic: "历史归档专项", at: "2026-12-26T09:00:00Z" },
            ],
            has_older: false,
            has_newer: false,
          },
        };
      }
      return null;
    });
    // sup.topics does NOT contain e12 ("历史归档专项")
    H.T.setData({ chat_revision: 8, entries: baseEntries.slice(0, 2), topics: baseTopics.slice(0, 2), pinned_topics: pins2 });

    H.T.enterRaw("e12", "e15", "e15", { defaultBottom: true, fallbackTopic: "历史归档专项" });
    await H.flush();
    assert.equal(H.T.state().activeRoot, "e12");
    assert.equal(H.T.state().recentRoot, "e12");
    assert.equal(H.T.state().recentMeta?.offWindow, true, "off-window topic keeps offWindow=true even while active det is injected");
    assert.equal(H.tcRecentSep.hidden, false);
    assert.ok(H.pinBtns()[2].querySelector(".tc-recent-ico"));

    // Exit to Main: det is cleared and sup.topics still lacks e12, yet recent pill MUST persist via lightweight metadata!
    H.tcMainBtn.dispatchEvent({ type: "click" });
    assert.equal(H.T.state().activeRoot, null);
    assert.equal(H.T.state().recentRoot, "e12", "off-window historical topic survives exit to Main under canPruneRecent=true");
    assert.equal(H.tcRecentSep.hidden, false);
    assert.deepEqual(H.visibleOrder(), ["*主对话", "今日", "发版规划", "设计评审", "历史归档专项"]);

    // Click the off-window recent pill -> re-enters -> switch to pinned topic -> STILL persists!
    H.T.clearLRU();
    H.pinBtns()[2].dispatchEvent({ type: "click" });
    await H.flush();
    assert.equal(H.T.state().activeRoot, "e12", "clicking off-window recent pill reopens via /api/super/topics/view");
    H.pinBtns()[0].dispatchEvent({ type: "click" });
    await H.flush();
    assert.equal(H.T.state().activeRoot, "e10");
    assert.equal(H.T.state().recentRoot, "e12", "switching from off-window recent topic to pinned topic retains recent pill");
    assert.deepEqual(H.visibleOrder(), ["主对话", "今日", "*发版规划", "设计评审", "历史归档专项"]);

    // Closing the off-window topic clears BOTH root and metadata cleanly.
    H.pinBtns()[2].dispatchEvent({ type: "contextmenu", clientX: 760, clientY: 28 });
    H.tcCtxClose.dispatchEvent({ type: "click" });
    await H.flush();
    assert.equal(H.T.state().recentRoot, "", "closing off-window recent topic clears recent slot via metadata topic match");
    assert.equal(H.lsMap.has("collie.lastUnpinnedTopicRoot"), false);
    assert.equal(H.lsMap.has("collie.lastUnpinnedTopicMeta"), false);

    // Reopen and verify 404 on a remotely deleted off-window recent topic auto-clears the stale pill.
    H.T.enterRaw("e12", "e15", "e15", { defaultBottom: true, fallbackTopic: "历史归档专项" });
    await H.flush();
    H.tcMainBtn.dispatchEvent({ type: "click" });
    assert.equal(H.T.state().recentRoot, "e12");
    H.T.clearLRU();
    return404 = true;
    H.pinBtns()[2].dispatchEvent({ type: "click" });
    await H.flush();
    assert.equal(H.T.state().recentRoot, "", "404 on reopening deleted off-window recent topic clears stale pill");
    assert.equal(H.lsMap.has("collie.lastUnpinnedTopicMeta"), false);
  }

  // ── 10. Bug 3 regression: ensureTopicSliceLoaded cold backfill (immediate without fallbackTopic) & root migration ──
  {
    const H = makeHarness();
    await H.flush();
    const pins2 = ["发版规划", "设计评审"];
    H.setServerPins(pins2);
    H.setTopicViewHandler((u) => {
      if (u.includes("entry=e88")) {
        return {
          status: 200,
          body: {
            topic: {
              root_id: "e80",
              latest_id: "e88",
              focus_id: "e88",
              total_count: 3,
              topic: "冷拉回填专项",
              title: "冷拉回填专项",
              entry_ids: ["e80", "e88"],
              has_older: false,
              has_newer: false,
              closed: false,
            },
            entries: [
              { id: "e80", role: "user", thread: "chat:main", text: "冷拉起点", topic: "冷拉回填专项", at: "2026-12-28T08:00:00Z" },
              { id: "e88", role: "collie", thread: "chat:main", text: "冷拉回复", topic: "冷拉回填专项", at: "2026-12-28T08:05:00Z" },
            ],
            has_older: false,
            has_newer: false,
          },
        };
      }
      if (u.includes("entry=e75")) {
        return {
          status: 200,
          body: {
            topic: {
              root_id: "e75",
              latest_id: "e88",
              focus_id: "e75",
              total_count: 4,
              topic: "冷拉回填专项",
              title: "冷拉回填专项",
              entry_ids: ["e75", "e80", "e88"],
              has_older: false,
              has_newer: false,
              closed: false,
            },
            entries: [
              { id: "e75", role: "user", thread: "chat:main", text: "更早祖先", topic: "冷拉回填专项", at: "2026-12-28T07:00:00Z" },
              { id: "e80", role: "user", thread: "chat:main", text: "冷拉起点", topic: "冷拉回填专项", at: "2026-12-28T08:00:00Z" },
              { id: "e88", role: "collie", thread: "chat:main", text: "冷拉回复", topic: "冷拉回填专项", at: "2026-12-28T08:05:00Z" },
            ],
            has_older: false,
            has_newer: false,
          },
        };
      }
      return null;
    });
    H.T.setData({ chat_revision: 12, entries: baseEntries.slice(0, 2), topics: baseTopics.slice(0, 2), pinned_topics: pins2 });

    // Immediate entry without fallbackTopic (e.g. sidebar / URL hash) -> commitTopicFilter has empty topic -> ensureTopicSliceLoaded backfills recent slot!
    H.T.enterRaw("e88", "", "e88", { immediate: true, defaultBottom: true });
    await H.flush();
    assert.equal(H.T.state().activeRoot, "e80", "ensureTopicSliceLoaded migrates activeThreadRoot to fetched root e80");
    assert.equal(H.T.state().recentRoot, "e80", "ensureTopicSliceLoaded backfills lastUnpinnedTopicRoot once fetched topic arrives");
    assert.equal(H.tcRecentSep.hidden, false);
    assert.equal(H.pinBtns()[2].classList.contains("is-recent"), true);
    assert.ok(H.pinBtns()[2].querySelector(".tc-recent-ico"));

    // Probing an older ancestor inside the active topic migrates activeThreadRoot AND lastUnpinnedTopicRoot cleanly.
    const probeRes = await H.T.probeTarget("e75", { rootId: "e80", topic: "冷拉回填专项", entryIDs: ["e80", "e88"] }, "冷拉回填专项");
    assert.equal(probeRes.status, "switched");
    assert.equal(H.T.state().activeRoot, "e75");
    assert.equal(H.T.state().recentRoot, "e75", "probeTargetInActiveTopicServer migrates lastUnpinnedTopicRoot to e75");
    assert.equal(H.T.state().recentMeta?.rootId, "e75");

    // Exit back to Main -> migrated off-window recent topic stays visible in topbar!
    H.tcMainBtn.dispatchEvent({ type: "click" });
    assert.equal(H.T.state().activeRoot, null);
    assert.equal(H.T.state().recentRoot, "e75");
    assert.deepEqual(H.visibleOrder(), ["*主对话", "今日", "发版规划", "设计评审", "冷拉回填专项"]);
  }

  // ── 11. Unpinning active pinned topic moves it into right-hand staging slot; unpinning inactive topic drops it ──
  {
    const H = makeHarness();
    await H.flush();
    const pins4 = ["发版规划", "设计评审", "性能优化", "安全审计"];
    H.setServerPins(pins4);
    H.T.setData({ chat_revision: 20, entries: baseEntries, topics: baseTopics, pinned_topics: pins4 });

    // Enter pinned topic "设计评审" (e20) and unpin it while active -> drops into right-hand staging slot & stays selected!
    H.T.enter("e20", "设计评审");
    assert.equal(H.T.state().activeRoot, "e20");
    await H.T.togglePin("设计评审", "e20", "设计评审", "设计评审");
    await H.flush();
    assert.equal(H.T.state().activeRoot, "e20", "active topic remains open after unpinning");
    assert.equal(H.T.state().recentRoot, "e20", "unpinned active topic is saved into recent staging slot");
    const lastAfterActiveUnpin = H.pinBtns()[H.pinBtns().length - 1];
    assert.equal(lastAfterActiveUnpin.dataset.tcRoot, "e20");
    assert.equal(lastAfterActiveUnpin.classList.contains("is-recent"), true, "unpinned active topic renders in staging slot");
    assert.equal(lastAfterActiveUnpin.classList.contains("is-selected"), true, "unpinned active topic keeps active highlight");
    assert.equal(H.tcRecentSep.hidden, false, "staging divider visible before unpinned active topic");
    assert.deepEqual(H.visibleOrder(), ["主对话", "今日", "发版规划", "性能优化", "安全审计", "*设计评审"]);

    // Switching back to Main keeps the unpinned topic in the staging slot; switching to another unpinned topic replaces it naturally.
    H.tcMainBtn.dispatchEvent({ type: "click" });
    assert.equal(H.T.state().activeRoot, null);
    assert.equal(H.T.state().recentRoot, "e20");
    assert.deepEqual(H.visibleOrder(), ["*主对话", "今日", "发版规划", "性能优化", "安全审计", "设计评审"]);

    H.T.enter("e50", "线上排障");
    assert.equal(H.T.state().recentRoot, "e50", "visiting another unpinned topic naturally replaces staging slot");
    assert.deepEqual(H.visibleOrder(), ["主对话", "今日", "发版规划", "性能优化", "安全审计", "*线上排障"]);

    // Unpinning a NON-active pinned topic ("性能优化" e30 while viewing "线上排障" e50) removes it directly without touching staging slot.
    await H.T.togglePin("性能优化", "e30", "性能优化", "性能优化");
    await H.flush();
    assert.equal(H.T.state().recentRoot, "e50", "unpinning non-active topic must NOT overwrite staging slot");
    assert.deepEqual(H.visibleOrder(), ["主对话", "今日", "发版规划", "安全审计", "*线上排障"]);

    // Unpinning an overflow topic sitting in the staging slot while viewing Main removes it cleanly from the topbar.
    const pins5 = ["发版规划", "安全审计", "线上排障", "性能优化", "设计评审"];
    H.setServerPins(pins5);
    H.T.setData({ chat_revision: 21, entries: baseEntries, topics: baseTopics, pinned_topics: pins5 });
    H.T.enter("e20", "设计评审");
    H.tcMainBtn.dispatchEvent({ type: "click" });
    assert.equal(H.T.state().recentRoot, "e20", "5th pinned topic sits in staging slot while on Main");
    await H.T.togglePin("设计评审", "e20", "设计评审", "设计评审");
    await H.flush();
    assert.equal(H.T.state().recentRoot, "", "unpinning inactive overflow topic clears it from staging slot");
    assert.deepEqual(H.visibleOrder(), ["*主对话", "今日", "发版规划", "安全审计", "线上排障", "性能优化"]);
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`
	if out, err := runNodeScript(t, ".", runtimeScript, appPath); err != nil {
		t.Fatalf("topbar recent slot runtime test failed: %v\n%s", err, string(out))
	}
}
