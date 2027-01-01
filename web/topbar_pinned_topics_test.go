package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTopbarPinnedTopicsContractsAndRuntime verifies the centered 3-column
// trayless soft-pill topbar topic switcher: transparent frameless outer
// container, isomorphic Main + pinned/temp borderless zero-shadow full pills
// (border-radius: 999px, bold-width reservation for 0.0px shift), zero
// embedded icons inside #topic-crumb, zero standalone topbar pin button,
// right-side #tc-head-acts holding only ··· menu (pin/unpin, rename, close)
// beside search, active-only 5px dots (idle omits dot completely), subtle
// 1px x 12px divider between Main and topics, blank main topbar with 0 pins
// ([Main | Current] when active), wide auto-hidden < back vs mobile/narrow
// preserved <, horizontal scroll edge-fade, desktop pointer drag-to-reorder &
// right-click protection on Main, and docs/demo sync.
func TestTopbarPinnedTopicsContractsAndRuntime(t *testing.T) {
	t.Parallel()

	appJS := string(AppJS())
	appCSS := string(AppCSS())
	htmlBytes, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatalf("read web/index.html: %v", err)
	}
	htmlSrc := string(htmlBytes)
	i18nBytes, err := os.ReadFile("i18n.js")
	if err != nil {
		t.Fatalf("read web/i18n.js: %v", err)
	}
	i18nSrc := string(i18nBytes)

	demoDir := filepath.Join("..", "docs", "demo")
	demoHTMLBytes, err := os.ReadFile(filepath.Join(demoDir, "index.html"))
	if err != nil {
		t.Fatalf("read docs/demo/index.html: %v", err)
	}
	demoCSSBytes, err := os.ReadFile(filepath.Join(demoDir, "app.css"))
	if err != nil {
		t.Fatalf("read docs/demo/app.css: %v", err)
	}
	demoJSBytes, err := os.ReadFile(filepath.Join(demoDir, "app.js"))
	if err != nil {
		t.Fatalf("read docs/demo/app.js: %v", err)
	}

	// 1. Static HTML & i18n contracts (single DOM, centered soft-pill track, zero embedded actions inside #topic-crumb, no standalone topbar pin button, right-side #tc-head-acts ··· menu before search)
	for _, pair := range [][2]string{{"web/index.html", htmlSrc}, {"docs/demo/index.html", string(demoHTMLBytes)}} {
		label, src := pair[0], pair[1]
		for _, want := range []string{
			`id="tsb-mob-back"`,
			`id="topic-crumb"`,
			`id="tc-track"`,
			`id="tc-thumb"`,
			`id="tc-main-btn"`,
			`id="tc-today-btn"`,
			`id="tc-main-sep"`,
			`id="tc-head-acts"`,
			`id="tsb-more-btn"`,
			`id="tsb-more-menu"`,
			`id="tsb-act-pin"`,
			`id="tsb-act-rename"`,
			`id="tsb-act-close"`,
			`id="tc-ctx-menu"`,
			`id="tc-ctx-pin"`,
			`id="tc-ctx-rename"`,
			`id="tc-ctx-sep"`,
			`id="tc-ctx-close"`,
			`data-tc-ctx-act="close"`,
		} {
			if !strings.Contains(src, want) {
				t.Fatalf("%s missing required soft-pill topbar markup %q", label, want)
			}
		}
		if strings.Count(src, `id="topic-crumb"`) != 1 {
			t.Fatalf("%s must contain exactly one #topic-crumb (zero duplicate DOM)", label)
		}
		for _, forbidden := range []string{`id="tsb-pin-btn"`, `class="icon-btn tsb-pin-btn"`, `id="tc-all-btn"`, `class="tc-all-btn"`, `id="tsb-exit-btn"`, `id="tc-active"`, `id="tsb-pill"`, `id="tsb-title"`} {
			if strings.Contains(src, forbidden) {
				t.Fatalf("%s must not contain removed/forbidden markup %q", label, forbidden)
			}
		}
		// Ensure #topic-crumb itself NEVER contains ··· or pin controls (only ··· lives in .d-head-acts before #super-search-btn)
		crumbIdx := strings.Index(src, `id="topic-crumb"`)
		actsIdx := strings.Index(src, `class="d-head-acts"`)
		if crumbIdx < 0 || actsIdx <= crumbIdx {
			t.Fatalf("%s must place .d-head-acts after #topic-crumb", label)
		}
		crumbSlice := src[crumbIdx:actsIdx]
		for _, noEmbed := range []string{`id="tsb-pin-btn"`, `id="tsb-more-btn"`, `id="tsb-more-menu"`} {
			if strings.Contains(crumbSlice, noEmbed) {
				t.Fatalf("%s must NOT embed %q inside #topic-crumb (must stay outside switcher to guarantee 0px shift)", label, noEmbed)
			}
		}
	}
	for _, want := range []string{
		`"topic.pinnedStripAria": "已固定话题"`,
		`"topic.pinnedStripAria": "Pinned topics"`,
		`"topic.mainAnchor": "主对话"`,
		`"topic.mainAnchor": "Main"`,
	} {
		if !strings.Contains(i18nSrc, want) {
			t.Fatalf("web/i18n.js missing %q", want)
		}
	}

	// 2. Static CSS contracts: 3-column centered grid, trayless transparent outer container, isomorphic borderless zero-shadow
	//    999px soft pill, bold reservation, subtle 1px x 12px divider, active-only 5px dots, horizontal scroll edge-fade,
	//    wide auto-hidden <, dark tokens, reduced motion, and zero tray/border/topbar-pin regressions
	for _, pair := range [][2]string{{"web/app.css", appCSS}, {"docs/demo/app.css", string(demoCSSBytes)}} {
		label, src := pair[0], pair[1]
		for _, want := range []string{
			"--tc-pill-bg:",
			"--tc-hover-bg:",
			"--tc-sep-bg:",
			"grid-template-columns: minmax(max-content, 1fr) minmax(0, auto) minmax(max-content, 1fr);",
			"grid-area: 1 / 2;",
			"justify-self: center;",
			"@container collie-top (inline-size >= 540px)",
			".topic-crumb {",
			"padding: 0;",
			"background: transparent;",
			".tc-track {",
			"overflow-x: auto;",
			"scroll-padding-inline: var(--fade-size);",
			"animation-timeline: scroll(self inline);",
			".tc-thumb {",
			".tc-seg-item {",
			"border: none;",
			"border-radius: 999px;",
			"box-shadow: none;",
			"touch-action: manipulation;",
			".tc-seg-item.is-selected {",
			"background: var(--tc-pill-bg);",
			"font-weight: 600;",
			".tc-pin-lbl::after {",
			"content: attr(data-lbl);",
			".tc-sep {",
			"width: 1px;",
			"height: 12px;",
			".tc-pin-dot {",
			"width: 5px;",
			"height: 5px;",
			".tc-pin-dot.is-attn { background: var(--sem-warn-dot); }",
			".tc-pin-dot.is-running, .tc-pin-dot.is-idle, .tc-pin-dot[hidden] { display: none; }",
			".tc-head-acts {",
			"#v-collie .d-head-acts > .tc-head-acts { order: -1; }",
			"@media (min-width: 761px) and (hover: hover) and (pointer: fine)",
			"#v-collie .d-head-acts > .tc-head-acts { display: none; }",
			"--fade-size: 16px;",
			"padding-inline-end: 4px;",
			".tsb-more-btn {",
			"html.tc-dragging",
			".topic-crumb[data-drop]::after",
			".tc-ctx-pop[popover] {",
			"@container collie-top (inline-size < 540px)",
			"@media (max-width: 760px)",
			".topic-crumb:not(.is-active) { display: none; }",
			"@media (pointer: coarse)",
			"@media (prefers-reduced-motion: reduce)",
			"@media (forced-colors: active)",
		} {
			if !strings.Contains(src, want) {
				t.Fatalf("%s missing required soft-pill topbar CSS rule %q", label, want)
			}
		}
		for _, forbidden := range []string{
			"--tc-tray-bg",
			"--tc-thumb-line",
			".tsb-pin-btn",
			"@media (min-width: 761px) and (hover: none) and (pointer: coarse)",
			"is-topic-needs-acts",
		} {
			if strings.Contains(src, forbidden) {
				t.Fatalf("%s must NOT retain removed tray/border/topbar-pin CSS token %q", label, forbidden)
			}
		}
	}
	if !strings.Contains(string(demoJSBytes), "collectTopbarPinnedTopics") {
		t.Fatalf("docs/demo/app.js must be synced with web/js/17a-notebook-threads.js (run sh scripts/demo.sh)")
	}

	// 3. Real-structure DOM runtime VM suite
	tmpDir := t.TempDir()
	appJSPath := filepath.Join(tmpDir, "app.js")
	if err := os.WriteFile(appJSPath, []byte(appJS), 0o600); err != nil {
		t.Fatalf("write app.js: %v", err)
	}

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const appSrc = fs.readFileSync(process.argv[1], "utf8");
const i18nSrc = fs.readFileSync(path.join(process.cwd(), "i18n.js"), "utf8");
const cacheSrc = fs.readFileSync(path.join(process.cwd(), "cache.js"), "utf8");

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

function makeEl(id = "", tag = "DIV") {
  const listeners = new Map();
  const subBySel = new Map();
  const styleProps = new Map();
  let popOpen = false;
  const el = {
    id, tagName: tag, hidden: false, _className: "", _html: "", textContent: "", value: "",
    title: "", placeholder: "", checked: false, disabled: false, open: false, inert: false, tabIndex: 0,
    isContentEditable: false,
    scrollTop: 0, scrollLeft: 0, scrollHeight: 1600, scrollWidth: 320, clientHeight: 600, clientWidth: 680, offsetWidth: 80, offsetHeight: 26, offsetLeft: 0,
    isConnected: true, dataset: {}, attrs: {}, children: [],
    style: {
      setProperty(k, v) { styleProps.set(k, String(v)); },
      removeProperty(k) { styleProps.delete(k); },
      getPropertyValue(k) { return styleProps.get(k) || ""; },
      _map: styleProps,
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
    addEventListener(t, fn) {
      if (!listeners.has(t)) listeners.set(t, []);
      listeners.get(t).push(fn);
    },
    removeEventListener(t, fn) {
      const l = listeners.get(t);
      if (!l) return;
      const i = l.indexOf(fn);
      if (i >= 0) l.splice(i, 1);
    },
    dispatchEvent(ev) {
      const e = { defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, target: this, currentTarget: this, ...ev };
      let cur = this;
      while (cur) {
        e.currentTarget = cur;
        for (const fn of [...(cur._listeners?.get(e.type) || [])]) fn(e);
        if (ev.bubbles === false) break;
        cur = cur.parentNode || null;
      }
      return e;
    },
    _listeners: listeners,
    showPopover() {
      if (popOpen) return;
      popOpen = true;
      this.dispatchEvent({ type: "toggle", newState: "open", oldState: "closed", bubbles: false });
    },
    hidePopover() {
      if (!popOpen) return;
      popOpen = false;
      this.dispatchEvent({ type: "toggle", newState: "closed", oldState: "open", bubbles: false });
    },
    matches(sel) {
      if (sel === ":popover-open") return popOpen;
      if (sel === ".is-open") return this.classList.contains("is-open");
      if (sel === ".tc-seg-item.is-selected") return this.classList.contains("tc-seg-item") && this.classList.contains("is-selected");
      if (sel === ".tc-main-item") return this.classList.contains("tc-main-item");
      if (sel === ".tc-pin-item") return this.classList.contains("tc-pin-item");
      if (sel === ".tc-pin-dot") return this.classList.contains("tc-pin-dot");
      if (sel === ".tc-pin-lbl") return this.classList.contains("tc-pin-lbl");
      if (sel === ".tc-pin-txt") return this.classList.contains("tc-pin-txt");
      if (sel === ".tsb-rename-form") return this.classList.contains("tsb-rename-form");
      if (sel === ".tsb-more-item[data-tsb-act]") return this.classList.contains("tsb-more-item") && !!this.dataset.tsbAct;
      if (sel === ".tsb-more-item:not([hidden]):not(:disabled)") return this.classList.contains("tsb-more-item") && !this.hidden && !this.disabled;
      if (sel.startsWith(".") && this.classList.contains(sel.slice(1))) return true;
      if (sel.startsWith("#") && this.id === sel.slice(1)) return true;
      return false;
    },
    closest(sel) {
      let cur = this;
      while (cur) {
        if (cur.matches && cur.matches(sel)) return cur;
        cur = cur.parentNode || null;
      }
      return null;
    },
    contains(node) {
      if (!node) return false;
      if (node === this) return true;
      for (const c of this.children) if (c.contains && c.contains(node)) return true;
      return false;
    },
    append(...cs) { for (const c of cs) this.appendChild(c); },
    get firstElementChild() { return this.children[0] || null; },
    appendChild(c) {
      if (c && typeof c === "object") {
        if (c.parentNode) c.parentNode.removeChild(c);
        c.parentNode = this;
        this.children.push(c);
      }
      return c;
    },
    removeChild(c) { const i = this.children.indexOf(c); if (i >= 0) this.children.splice(i, 1); if (c) c.parentNode = null; return c; },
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
    focus() { doc.activeElement = this; }, blur() {}, select() {},
    scrollTo(opts) { if (opts && typeof opts.top === "number") this.scrollTop = opts.top; },
    scrollIntoView() {},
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
        for (const c of n.children || []) {
          if (c.matches && c.matches(sel)) out.push(c);
          walk(c);
        }
      };
      walk(this);
      return out;
    },
    getBoundingClientRect() {
      if (this._rect) return this._rect;
      if (this.parentNode && this.parentNode.id === "tc-track") {
        const segs = this.parentNode.children.filter((c) => c.classList.contains("tc-seg-item"));
        const idx = segs.indexOf(this);
        const left = 500 + Math.max(0, idx) * 100;
        return { top: 17, left, right: left + 92, bottom: 43, width: 92, height: 26 };
      }
      return { top: 0, left: 0, right: this.clientWidth, bottom: this.clientHeight, width: this.clientWidth, height: this.clientHeight };
    },
    setPointerCapture() {},
    releasePointerCapture() {},
    hasPointerCapture() { return false; },
    getAnimations() { return []; },
    get parentElement() { return this.parentNode || null; },
  };
  Object.defineProperty(el, "parentNode", { value: null, writable: true, enumerable: false, configurable: true });
  el.classList = makeClassList(el);
  Object.defineProperty(el, "className", {
    get() { return this._className; },
    set(v) { this.classList._setFromString(v); },
  });
  Object.defineProperty(el, "innerHTML", {
    get() { return this._html; },
    set(v) { this._html = String(v || ""); },
  });
  return el;
}

const byId = new Map();
const getEl = (id, tag = "DIV") => {
  if (!byId.has(id)) byId.set(id, makeEl(id, tag));
  return byId.get(id);
};

// Build exact #v-collie .d-head segmented switcher + right-side #tc-head-acts tree matching web/index.html
const appEl = getEl("app");
const vCollie = getEl("v-collie", "SECTION");
const superBody = makeEl("super-body", "DIV");
superBody.className = "super-body";
const superThread = getEl("super-thread", "DIV");
superBody.appendChild(superThread);
vCollie.appendChild(superBody);

const collieTop = makeEl("collie-top", "DIV");
collieTop.className = "collie-top";
const tsbMobBack = getEl("tsb-mob-back", "BUTTON");
tsbMobBack.hidden = true;
const topicCrumb = getEl("topic-crumb", "DIV");
topicCrumb.hidden = true;
const tcTrack = getEl("tc-track", "DIV");
tcTrack.className = "tc-track";
const tcThumb = getEl("tc-thumb", "SPAN");
tcThumb.className = "tc-thumb";
tcThumb.hidden = true;
const tcMainBtn = getEl("tc-main-btn", "BUTTON");
tcMainBtn.className = "tc-seg-item tc-main-item is-selected";
tcMainBtn.dataset.tcMain = "1";
const tcMainLbl = makeEl("", "SPAN");
tcMainLbl.className = "tc-pin-lbl";
tcMainLbl.setAttribute("data-lbl", "主对话");
const tcMainTxt = makeEl("", "SPAN");
tcMainTxt.className = "tc-pin-txt";
tcMainTxt.textContent = "主对话";
tcMainLbl.appendChild(tcMainTxt);
tcMainBtn.appendChild(tcMainLbl);
const tcTodayBtn = getEl("tc-today-btn", "BUTTON");
tcTodayBtn.className = "tc-seg-item tc-today-item";
tcTodayBtn.dataset.tcToday = "1";
const tcTodayLbl = makeEl("", "SPAN");
tcTodayLbl.className = "tc-pin-lbl";
tcTodayLbl.setAttribute("data-lbl", "今日");
const tcTodayTxt = makeEl("", "SPAN");
tcTodayTxt.className = "tc-pin-txt";
tcTodayTxt.textContent = "今日";
tcTodayLbl.appendChild(tcTodayTxt);
tcTodayBtn.appendChild(tcTodayLbl);
const tcMainSep = getEl("tc-main-sep", "SPAN");
tcMainSep.className = "tc-sep";
tcTrack.append(tcThumb, tcMainBtn, tcTodayBtn, tcMainSep);

const tsbRenameForm = getEl("tsb-rename-form", "FORM");
tsbRenameForm.hidden = true;
const tsbTitleInput = getEl("tsb-title-input", "INPUT");
tsbRenameForm.appendChild(tsbTitleInput);
const tsbRenameErr = getEl("tsb-rename-err", "DIV");
tsbRenameErr.hidden = true;
topicCrumb.append(tcTrack, tsbRenameForm);

const tcHeadActs = getEl("tc-head-acts", "SPAN");
tcHeadActs.className = "tc-head-acts";
tcHeadActs.hidden = true;
const tsbMoreBtn = getEl("tsb-more-btn", "BUTTON");
const tsbMoreMenu = getEl("tsb-more-menu", "DIV");
const tsbMoreList = getEl("tsb-more-list", "DIV");
const tsbActPin = getEl("tsb-act-pin", "BUTTON");
tsbActPin.className = "tsb-more-item";
tsbActPin.dataset.tsbAct = "pin";
const tsbActRename = getEl("tsb-act-rename", "BUTTON");
tsbActRename.className = "tsb-more-item";
tsbActRename.dataset.tsbAct = "rename";
const tsbActSep = getEl("tsb-act-sep", "HR");
const tsbActClose = getEl("tsb-act-close", "BUTTON");
tsbActClose.className = "tsb-more-item";
tsbActClose.dataset.tsbAct = "close";
tsbMoreList.append(tsbActPin, tsbActRename, tsbActSep, tsbActClose);
tsbMoreMenu.appendChild(tsbMoreList);
tcHeadActs.append(tsbMoreBtn, tsbMoreMenu);

const tcCtxMenu = getEl("tc-ctx-menu", "DIV");
tcCtxMenu.className = "tsb-more-pop tc-ctx-pop";
const tcCtxList = getEl("tc-ctx-list", "DIV");
tcCtxList.className = "tsb-more-list";
const tcCtxPin = getEl("tc-ctx-pin", "BUTTON");
tcCtxPin.className = "tsb-more-item";
const tcCtxRename = getEl("tc-ctx-rename", "BUTTON");
tcCtxRename.className = "tsb-more-item";
const tcCtxSep = getEl("tc-ctx-sep", "HR");
tcCtxSep.className = "tsb-more-sep";
const tcCtxClose = getEl("tc-ctx-close", "BUTTON");
tcCtxClose.className = "tsb-more-item";
tcCtxClose.dataset.tcCtxAct = "close";
tcCtxList.append(tcCtxPin, tcCtxRename, tcCtxSep, tcCtxClose);
tcCtxMenu.appendChild(tcCtxList);
collieTop.append(tsbMobBack, topicCrumb, tcHeadActs, tcCtxMenu, tsbRenameErr);
vCollie.appendChild(collieTop);

const superInput = getEl("super-input", "TEXTAREA");
const notesPane = getEl("notes-pane", "ASIDE");
const thPopList = getEl("collie-threads-list", "DIV");
notesPane.appendChild(thPopList);
vCollie.appendChild(notesPane);
const fileView = getEl("file-view", "ASIDE");
fileView.hidden = true;
appEl.append(vCollie, getEl("worker-drawer", "ASIDE"), fileView, getEl("nav-collie", "A"), getEl("rail-collie", "A"), getEl("pending-wrap", "DIV"));

for (const id of [
  "sidebar", "main", "side-list", "super-empty", "super-pending", "super-composer",
  "super-re", "super-re-who", "super-re-txt", "super-re-x", "super-files",
  "super-jump", "super-search", "super-search-in", "super-search-list",
  "pending-bar", "pending-list", "super-send",
  "wd-title", "wd-sub", "wd-status", "wd-body", "wd-thread-btn", "wd-close",
  "toasts", "open-notes-btn", "open-notes-dot", "np-threads-cnt", "np-threads-more",
  "np-threads-sec", "np-notes-sec", "np-docs-sec",
]) getEl(id);

const docListeners = new Map();
const docSubBySel = new Map();
const doc = {
  documentElement: makeEl("html", "HTML"),
  body: makeEl("body", "BODY"),
  hidden: false,
  visibilityState: "visible",
  activeElement: null,
  createElement(tag) { return makeEl("", String(tag || "DIV").toUpperCase()); },
  createTextNode(t) { return { nodeType: 3, textContent: String(t || "") }; },
  createDocumentFragment() { return makeEl("", "#FRAGMENT"); },
  getElementById(id) { return getEl(id); },
  querySelector(sel) {
    if (sel === "#v-collie .super-body" || sel === ".super-body") return superBody;
    if (sel === "#v-collie .collie-top" || sel === ".collie-top") return collieTop;
    if (sel === "dialog[open]") return null;
    if (sel.includes(":focus") || sel.includes(".flash") || sel.includes("[data-id=")) return null;
    const m = String(sel || "").match(/^#([a-zA-Z0-9_-]+)$/);
    if (m) return getEl(m[1]);
    if (!docSubBySel.has(sel)) docSubBySel.set(sel, makeEl("", "DIV"));
    return docSubBySel.get(sel);
  },
  querySelectorAll(sel) {
    if (sel === '[popover="auto"]:popover-open') {
      return [tsbMoreMenu, tcCtxMenu].filter((m) => m.matches(":popover-open"));
    }
    if (sel.includes(".view")) return [vCollie];
    return [];
  },
  addEventListener(t, fn) {
    if (!docListeners.has(t)) docListeners.set(t, []);
    docListeners.get(t).push(fn);
  },
  removeEventListener(t, fn) {
    const l = docListeners.get(t);
    if (!l) return;
    const i = l.indexOf(fn);
    if (i >= 0) l.splice(i, 1);
  },
  dispatchEvent(ev) {
    const e = { defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, target: doc.body, ...ev };
    for (const fn of [...(docListeners.get(e.type) || [])]) fn(e);
    return e;
  },
};

const apiCalls = [];
let mockCoarseTouchOnly = false;
const storeMap = new Map();
const loc = { hash: "#/collie", pathname: "/", search: "", origin: "http://127.0.0.1:17799", href: "http://127.0.0.1:17799/#/collie" };
let serverPins = [];
const sandbox = {
  console, Math, Date, JSON, Set, Map, WeakMap, WeakSet, RegExp, Error, TypeError, Promise, Number, String, Boolean, Array, Object, Symbol,
  URL, URLSearchParams, encodeURIComponent, decodeURIComponent, parseInt, parseFloat, isNaN, isFinite,
  queueMicrotask,
  setTimeout: () => 1, clearTimeout: () => {},
  setInterval: () => 1, clearInterval: () => {},
  requestAnimationFrame: (fn) => { fn(Date.now()); return 1; }, cancelAnimationFrame: () => {},
  performance: { now: () => Date.now() },
  CSS: { escape: (s) => String(s), supports: () => false },
  document: doc,
  location: loc,
  history: {
    replaceState(_st, _t, url) { const i = String(url || "").indexOf("#"); loc.hash = i >= 0 ? String(url).slice(i) : ""; },
    pushState(_st, _t, url) { const i = String(url || "").indexOf("#"); loc.hash = i >= 0 ? String(url).slice(i) : ""; },
  },
  navigator: { userAgent: "Mozilla/5.0", language: "zh-CN", languages: ["zh-CN"], clipboard: { writeText: async () => {} } },
  localStorage: {
    getItem: (k) => (storeMap.has(k) ? storeMap.get(k) : null),
    setItem: (k, v) => { storeMap.set(k, String(v)); },
    removeItem: (k) => { storeMap.delete(k); },
  },
  sessionStorage: { getItem: () => null, setItem: () => {}, removeItem: () => {} },
  matchMedia: (q) => ({
    matches: q.includes("(hover: none) and (pointer: coarse)") ? mockCoarseTouchOnly : false,
    addEventListener: () => {}, removeEventListener: () => {},
  }),
  ResizeObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  EventSource: class { addEventListener() {} close() {} },
  HTMLElement: class {},
  getComputedStyle: () => ({ getPropertyValue: () => "", paddingLeft: "0", paddingRight: "0" }),
  Event: class { constructor(type, init = {}) { this.type = type; Object.assign(this, init); } },
  CustomEvent: class { constructor(type, init = {}) { this.type = type; this.detail = init?.detail; } },
  dispatchEvent: () => true, addEventListener() {}, removeEventListener() {},
  innerWidth: 1440, innerHeight: 900,
  fetch: async (url, init = {}) => {
    const u = String(url || "");
    const body = init.body ? JSON.parse(init.body) : null;
    apiCalls.push({ url: u, method: init.method || (body ? "POST" : "GET"), body });
    if (u === "/api/super/topics/pin") {
      if (Array.isArray(body?.order) && !body.topic) {
        const next = [];
        for (const t of body.order) if (serverPins.includes(t) && !next.includes(t)) next.push(t);
        for (const t of serverPins) if (!next.includes(t)) next.push(t);
        serverPins = next;
      } else if (body.pinned) {
        if (!serverPins.includes(body.topic)) serverPins = [...serverPins, body.topic];
      } else serverPins = serverPins.filter((x) => x !== body.topic);
      return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true, pinned_topics: serverPins }) };
    }
    if (u === "/api/super/topics/close") {
      return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true, topic: body.topic, closed: !!body.closed }) };
    }
    return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true, entries: [], topics: [], threads: [], agents: [], shells: [], machines: [], dirs: [], workers: [] }) };
  },
};
sandbox.window = sandbox;
sandbox.self = sandbox;
sandbox.globalThis = sandbox;

const ctx = vm.createContext(sandbox);
vm.runInContext(i18nSrc, ctx);
vm.runInContext(cacheSrc, ctx);

const tailIdx = appSrc.lastIndexOf("})();");
assert.ok(tailIdx > 0, "app.js must end with IIFE");
const hookCode = [
  "  globalThis.__T = {",
  "    getState: () => ({ activeThreadRoot, isTcCtxOpen: isTcCtxOpen(), isTsbMoreOpen: isTsbMoreOpen() }),",
  "    setMainData: (data) => {",
  "      booted = true; cachePreAuth = false; view = 'collie';",
  "      sup.chat_revision = data.chat_revision || 1;",
  "      sup.entries = data.entries || [];",
  "      sup.topics = data.topics || [];",
  "      sup.threads = data.threads || [];",
  "      sup.workers = data.workers || [];",
  "      sup.pending = data.pending || [];",
  "      reconcileNotebookPinnedTopics(data.pinned_topics || [], { skipRender: true });",
  "      _topicInfoCache = _topicRenderKeyCache = null; _tsbUiSig = '';",
  "      syncTopicStageUI();",
  "    },",
  "    setGates: (onb, preAuth) => {",
  "      const inp = $('#super-input');",
  "      if (onb) inp.dataset.onbGated = '1';",
  "      else delete inp.dataset.onbGated;",
  "      cachePreAuth = !!preAuth;",
  "      _tsbUiSig = '';",
  "      syncTopicStageUI();",
  "    },",
  "    enterTopicFilter, exitTopicFilter, syncTopicStageUI, toggleTopicPin, toggleTopicClosed, renderCollieThreadsMenu,",
  "  };",
  "})();",
].join("\n");
vm.runInContext(appSrc.slice(0, tailIdx) + hookCode, ctx);
const T = sandbox.__T;

const pinBtns = () => tcTrack.children.filter((c) => c.classList.contains("tc-pin-item"));
const segBtns = () => tcTrack.children.filter((c) => c.classList.contains("tc-seg-item"));
const segText = (el) => el.querySelector(".tc-pin-txt")?.textContent || "";
const visibleOrder = () => segBtns().map((c) => (c.classList.contains("is-selected") ? "*" : "") + segText(c));

(async () => {
  await new Promise((r) => setImmediate(r));

  const baseEntries = [
    { id: "e10", role: "user", text: "推进发版流水线", topic: "发版规划", at: "2026-12-24T01:00:00Z" },
    { id: "e11", role: "collie", text: "正在执行构建", topic: "发版规划", re: { entry: "e10" }, at: "2026-12-24T01:01:00Z" },
    { id: "e20", role: "user", text: "顶栏设计评审", topic: "设计评审", at: "2026-12-24T01:02:00Z" },
    { id: "e21", role: "collie", text: "请拍板方案", topic: "设计评审", re: { entry: "e20" }, options: ["A", "B"], at: "2026-12-24T01:03:00Z" },
    { id: "e30", role: "user", text: "整理用户文档", topic: "文档整理", at: "2026-12-24T01:04:00Z" },
    { id: "e31", role: "collie", text: "文档已归档", topic: "文档整理", re: { entry: "e30" }, at: "2026-12-24T01:05:00Z" },
    { id: "e40", role: "user", text: "临时排查线上日志", topic: "线上排障", at: "2026-12-24T01:06:00Z" },
    { id: "e41", role: "collie", text: "已定位原因", topic: "线上排障", re: { entry: "e40" }, at: "2026-12-24T01:07:00Z" },
    { id: "e50", role: "user", text: "第四个固定话题", topic: "性能压测", at: "2026-12-24T01:08:00Z" },
    { id: "e60", role: "user", text: "第五个固定话题", topic: "安全审计", at: "2026-12-24T01:09:00Z" },
    { id: "e70", role: "user", text: "第六个固定话题", topic: "成本优化", at: "2026-12-24T01:10:00Z" },
  ];
  const baseTopics = [
    { root_id: "e10", topic: "发版规划", title: "发版规划", latest_id: "e11", latest_at: "2026-12-24T01:01:00Z", total_count: 2, entry_ids: ["e10", "e11"], active_workers: ["wk-build"] },
    { root_id: "e20", topic: "设计评审", title: "设计评审", latest_id: "e21", latest_at: "2026-12-24T01:03:00Z", total_count: 2, entry_ids: ["e20", "e21"], pending_kind: "opt", pending_ids: ["e21"], focus_id: "e21" },
    { root_id: "e30", topic: "文档整理", title: "文档整理", latest_id: "e31", latest_at: "2026-12-24T01:05:00Z", total_count: 2, entry_ids: ["e30", "e31"] },
    { root_id: "e40", topic: "线上排障", title: "线上排障", latest_id: "e41", latest_at: "2026-12-24T01:07:00Z", total_count: 2, entry_ids: ["e40", "e41"] },
    { root_id: "e50", topic: "性能压测", title: "性能压测", latest_id: "e50", latest_at: "2026-12-24T01:08:00Z", total_count: 1, entry_ids: ["e50"] },
    { root_id: "e60", topic: "安全审计", title: "安全审计", latest_id: "e60", latest_at: "2026-12-24T01:09:00Z", total_count: 1, entry_ids: ["e60"] },
    { root_id: "e70", topic: "成本优化", title: "成本优化", latest_id: "e70", latest_at: "2026-12-24T01:10:00Z", total_count: 1, entry_ids: ["e70"] },
  ];
  const baseWorkers = [{ name: "wk-build", label: "构建助手", status: "working", topic: "发版规划" }];
  const basePending = [{ id: "e21", topic: "设计评审", summary: "拍板方案", kind: "opt", at: "2026-12-24T01:03:00Z" }];

  // 1. 0 pinned topics with real #tc-today-btn mounted: shows [ *主对话, 今日 ] with separator hidden;
  //    onboarding gate & pre-auth gate must hide #topic-crumb completely!
  serverPins = [];
  T.setMainData({ entries: baseEntries, topics: baseTopics, workers: baseWorkers, pending: basePending, pinned_topics: [] });
  assert.equal(topicCrumb.hidden, false, "0 pinned topics with #tc-today-btn mounted shows [主对话, 今日]");
  assert.deepEqual(visibleOrder(), ["*主对话", "今日"], "0-pin main view must show [*主对话, 今日]");
  assert.equal(tcMainSep.hidden, true, "0 pinned topics hides divider after 今日");
  assert.equal(tcHeadActs.hidden, true, "right-side #tc-head-acts must stay hidden in main view");
  assert.equal(pinBtns().length, 0, "0 pinned topics must render 0 topic buttons");

  T.setGates(true, false);
  assert.equal(topicCrumb.hidden, true, "onbGated=1 must hide #topic-crumb even when #tc-today-btn is mounted");
  T.setGates(false, true);
  assert.equal(topicCrumb.hidden, true, "cachePreAuth=true must hide #topic-crumb even when #tc-today-btn is mounted");
  T.setGates(false, false);
  assert.equal(topicCrumb.hidden, false, "clearing onboarding & pre-auth gates restores #topic-crumb");

  T.enterTopicFilter("e40", "", "e41", { defaultBottom: true, fallbackTopic: "线上排障" });
  assert.equal(topicCrumb.hidden, false, "entering topic with 0 pins must reveal compact [ Main, Today | Current ] switcher");
  assert.deepEqual(visibleOrder(), ["主对话", "今日", "*线上排障"], "0-pin topic view must show [主对话, 今日 | 当前话题] cleanly");
  assert.equal(tcMainSep.hidden, false, "subtle 1px x 12px divider stays visible between anchors and current topic");
  assert.equal(tcHeadActs.hidden, false, "right-side #tc-head-acts must show when topic is active");
  tcMainBtn.dispatchEvent({ type: "click" });
  assert.equal(T.getState().activeThreadRoot, null, "clicking 主对话 returns to main view");
  assert.equal(topicCrumb.hidden, false, "exiting back to 0-pin main view keeps [主对话, 今日 | 最近] visible");
  assert.deepEqual(visibleOrder(), ["*主对话", "今日", "线上排障"], "0-pin main view retains last unpinned open topic in recent slot");
  assert.equal(pinBtns()[0].classList.contains("is-recent"), true, "retained recent pill carries .is-recent");
  assert.equal(tcMainSep.hidden, false, "divider stays visible when recent slot is present");
  // Closing the recent topic clears the recent slot & hides the 0-pin divider
  await T.toggleTopicClosed("线上排障", true);
  assert.deepEqual(visibleOrder(), ["*主对话", "今日"], "closing recent topic clears recent slot cleanly");
  assert.equal(tcMainSep.hidden, true, "0-pin main view with no recent slot hides topic divider");
  await T.toggleTopicClosed("线上排障", false);

  // 2. Main view with 3 pinned topics (running + pending + idle): Main selected, subtle divider visible, idle has ZERO dot
  serverPins = ["发版规划", "设计评审", "文档整理"];
  T.setMainData({ entries: baseEntries, topics: baseTopics, workers: baseWorkers, pending: basePending, pinned_topics: serverPins });
  assert.equal(topicCrumb.hidden, false, "pinned topics in main view must reveal #topic-crumb");
  assert.equal(tcHeadActs.hidden, true, "right-side topic actions must stay hidden in main view");
  assert.deepEqual(visibleOrder(), ["*主对话", "今日", "发版规划", "设计评审", "文档整理"], "main view must show 主对话 selected + 今日 + pinned topics in exact order");
  assert.equal(tcMainBtn.getAttribute("aria-pressed"), "true");
  assert.equal(tcMainSep.hidden, false, "subtle 1px x 12px divider exists between anchors and pinned topics");
  assert.equal(tcMainSep.classList.contains("is-muted"), false, "trayless soft-pill divider stays calmly visible without flickering");

  // Attention-only dots: attn (amber), running & idle omit dot completely (0px footprint)
  const dot0 = pinBtns()[0].querySelector(".tc-pin-dot");
  const dot1 = pinBtns()[1].querySelector(".tc-pin-dot");
  const dot2 = pinBtns()[2].querySelector(".tc-pin-dot");
  assert.equal(dot0, null, "running worker topic must omit routine green dot in topbar");
  assert.equal(pinBtns()[0].dataset.tcStatus, "running", "running worker topic preserves data-tc-status metadata");
  assert.equal(dot1?.className, "tc-pin-dot is-attn", "pending decision topic must show 5px attn dot");
  assert.equal(dot2, null, "idle topic must omit status dot completely (0px footprint)");

  // Bold-width reservation data-lbl must match text on Main, Today & every pinned pill for 0.0px shift
  for (const btn of segBtns()) {
    assert.equal(btn.querySelector(".tc-pin-lbl")?.getAttribute("data-lbl"), segText(btn), "every pill must reserve bold width via data-lbl");
  }

  // Language switch updates Main & Today anchor text & bold-width data-lbl
  sandbox.CollieI18n.setLang("en");
  T.syncTopicStageUI();
  assert.equal(segText(tcMainBtn), "Main");
  assert.equal(tcMainLbl.getAttribute("data-lbl"), "Main");
  assert.equal(segText(tcTodayBtn), "Today");
  assert.equal(tcTodayLbl.getAttribute("data-lbl"), "Today");
  sandbox.CollieI18n.setLang("zh");
  T.syncTopicStageUI();
  assert.equal(segText(tcMainBtn), "主对话");
  assert.equal(tcMainLbl.getAttribute("data-lbl"), "主对话");
  assert.equal(segText(tcTodayBtn), "今日");
  assert.equal(tcTodayLbl.getAttribute("data-lbl"), "今日");

  // 3. Clicking pinned topic #2 selects it in-place with ZERO child-count change (no embedded icons) and reveals only ··· menu trigger on right
  const beforeKidsCounts = segBtns().map((b) => b.children.length);
  pinBtns()[1].dispatchEvent({ type: "click" });
  assert.equal(T.getState().activeThreadRoot, "e20", "clicking pinned item must enter topic filter");
  assert.deepEqual(visibleOrder(), ["主对话", "今日", "发版规划", "*设计评审", "文档整理"], "selected topic highlights in-place symmetrically");
  assert.deepEqual(segBtns().map((b) => b.children.length), beforeKidsCounts, "selecting a topic must NEVER insert icons or alter child structure inside switcher");
  assert.equal(tcMainSep.hidden, false, "divider remains cleanly visible between anchors and topics");
  assert.equal(tcHeadActs.hidden, false, "right-side #tc-head-acts must appear when topic is active");
  assert.equal(tsbMoreBtn.hidden, false, "right-side ··· menu trigger must appear");
  assert.equal(tsbActPin.hidden, false, "··· menu must include pin/unpin action");
  assert.equal(tsbActPin.textContent, "取消置顶话题");
  assert.equal(tsbActRename.textContent, "重命名话题");
  assert.equal(tsbActClose.textContent, "结束话题");

  // Clicking 1st topic keeps divider calmly visible without routine green dot
  pinBtns()[0].dispatchEvent({ type: "click" });
  assert.equal(T.getState().activeThreadRoot, "e10");
  assert.equal(tcMainSep.hidden, false, "divider stays visible when 1st topic is selected");
  assert.equal(pinBtns()[0].querySelector(".tc-pin-dot"), null, "active running topic omits routine green dot in topbar");
  assert.equal(pinBtns()[0].dataset.tcStatus, "running", "active running topic keeps running status metadata");

  // Clicking already-selected topic stays calmly on that topic
  pinBtns()[0].dispatchEvent({ type: "click" });
  assert.equal(T.getState().activeThreadRoot, "e10", "clicking already-selected pill keeps topic active");

  // 4. Esc while focused in #super-input must NOT exit; Esc outside input MUST exit
  doc.activeElement = superInput;
  const escInInput = doc.dispatchEvent({ type: "keydown", key: "Escape" });
  assert.equal(escInInput.defaultPrevented, false, "Esc while focused inside textarea must NOT exit topic filter");
  assert.equal(T.getState().activeThreadRoot, "e10");

  doc.activeElement = doc.body;
  const escOutside = doc.dispatchEvent({ type: "keydown", key: "Escape" });
  assert.equal(escOutside.defaultPrevented, true, "Esc outside input must exit topic filter");
  assert.equal(T.getState().activeThreadRoot, null);
  assert.equal(tcHeadActs.hidden, true, "exiting topic hides right-side #tc-head-acts");
  assert.deepEqual(visibleOrder(), ["*主对话", "今日", "发版规划", "设计评审", "文档整理"]);

  // 5. Far-left < back (#tsb-mob-back) exit
  pinBtns()[0].dispatchEvent({ type: "click" });
  assert.equal(T.getState().activeThreadRoot, "e10");
  assert.equal(tsbMobBack.hidden, false, "#tsb-mob-back stays unhidden in DOM for mobile/narrow fallback (hidden on wide desktop via CSS)");
  tsbMobBack.dispatchEvent({ type: "click" });
  assert.equal(T.getState().activeThreadRoot, null, "clicking #tsb-mob-back must exit to main view");
  assert.equal(tsbMobBack.hidden, true);

  // 6. Unpinned topic selected -> temporary isomorphic pill at rightmost end; ··· menu pin promotes & unpins cleanly; disappears on exit
  T.enterTopicFilter("e40", "", "e41", { defaultBottom: true, fallbackTopic: "线上排障" });
  assert.equal(T.getState().activeThreadRoot, "e40");
  assert.deepEqual(visibleOrder(), ["主对话", "今日", "发版规划", "设计评审", "文档整理", "*线上排障"], "unpinned topic must appear temporarily at rightmost end");
  assert.equal(pinBtns().at(-1).classList.contains("is-temp"), true, "unpinned active pill carries .is-temp");
  assert.equal(tsbActPin.textContent, "置顶话题");

  // Pin via right-side ··· menu item (#tsb-act-pin)
  apiCalls.length = 0;
  tsbMoreMenu.dispatchEvent({ type: "click", target: tsbActPin });
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  assert.equal(tsbActPin.textContent, "取消置顶话题", "··· menu pin action must flip label to unpin");
  assert.ok(apiCalls.some((c) => c.url === "/api/super/topics/pin" && c.body?.topic === "线上排障" && c.body?.pinned === true));

  // Unpin via right-side ··· menu item (#tsb-act-pin)
  apiCalls.length = 0;
  tsbMoreMenu.dispatchEvent({ type: "click", target: tsbActPin });
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  assert.equal(tsbActPin.textContent, "置顶话题", "··· menu unpin action must flip label back to pin");
  assert.ok(apiCalls.some((c) => c.url === "/api/super/topics/pin" && c.body?.topic === "线上排障" && c.body?.pinned === false));
  tcMainBtn.dispatchEvent({ type: "click" });
  assert.equal(T.getState().activeThreadRoot, null);
  assert.deepEqual(visibleOrder(), ["*主对话", "今日", "发版规划", "设计评审", "文档整理", "线上排障"], "active topic unpinned in-place remains in right-hand staging slot after exit");
  assert.equal(pinBtns().at(-1).classList.contains("is-recent"), true, "retained unpinned active topic carries .is-recent in staging slot");

  // 7. Capacity cap (>4 pinned topics): max 4 shown in topbar (+ retained staging slot); selecting 5th pinned topic replaces staging slot cleanly
  serverPins = ["发版规划", "设计评审", "文档整理", "性能压测", "安全审计", "成本优化"];
  T.setMainData({ entries: baseEntries, topics: baseTopics, workers: baseWorkers, pending: basePending, pinned_topics: serverPins });
  assert.deepEqual(visibleOrder(), ["*主对话", "今日", "发版规划", "设计评审", "文档整理", "性能压测", "线上排障"], "desktop topbar must cap pinned strip to at most 4 items plus staging slot");

  T.enterTopicFilter("e60", "", "e60", { defaultBottom: true, fallbackTopic: "安全审计" });
  assert.deepEqual(visibleOrder(), ["主对话", "今日", "发版规划", "设计评审", "文档整理", "性能压测", "*安全审计"]);
  tcMainBtn.dispatchEvent({ type: "click" });
  assert.deepEqual(visibleOrder(), ["*主对话", "今日", "发版规划", "设计评审", "文档整理", "性能压测", "安全审计"], "5th overflow pinned topic must stay retained in the recent slot after returning to Main");

  // 8. Pointer drag-to-reorder & Main/Today anchor protection (NEVER draggable, NEVER right-clickable, stay at indices 0 & 1)
  apiCalls.length = 0;
  const mainRect = tcMainBtn.getBoundingClientRect();
  tcMainBtn.dispatchEvent({ type: "pointerdown", button: 0, pointerType: "mouse", pointerId: 10, clientX: mainRect.left + 20, clientY: 30 });
  doc.dispatchEvent({ type: "pointermove", pointerType: "mouse", pointerId: 10, clientX: mainRect.left + 160, clientY: 30 });
  assert.equal(doc.documentElement.classList.contains("tc-dragging"), false, "Main anchor must NEVER be draggable");
  tcMainBtn.dispatchEvent({ type: "contextmenu", clientX: mainRect.left + 20, clientY: 30 });
  assert.equal(T.getState().isTcCtxOpen, false, "right-clicking Main anchor must NEVER open topic context menu");
  const todayRect = tcTodayBtn.getBoundingClientRect();
  tcTodayBtn.dispatchEvent({ type: "pointerdown", button: 0, pointerType: "mouse", pointerId: 11, clientX: todayRect.left + 20, clientY: 30 });
  doc.dispatchEvent({ type: "pointermove", pointerType: "mouse", pointerId: 11, clientX: todayRect.left + 160, clientY: 30 });
  assert.equal(doc.documentElement.classList.contains("tc-dragging"), false, "Today anchor must NEVER be draggable");
  tcTodayBtn.dispatchEvent({ type: "contextmenu", clientX: todayRect.left + 20, clientY: 30 });
  assert.equal(T.getState().isTcCtxOpen, false, "right-clicking Today anchor must NEVER open topic context menu");

  // Touch pointer must NEVER initiate drag
  const r0 = pinBtns()[0].getBoundingClientRect(), r2 = pinBtns()[2].getBoundingClientRect();
  pinBtns()[2].dispatchEvent({ type: "pointerdown", button: 0, pointerType: "touch", pointerId: 9, clientX: r2.left + 20, clientY: 30 });
  doc.dispatchEvent({ type: "pointermove", pointerType: "touch", pointerId: 9, clientX: r0.left + 10, clientY: 30 });
  assert.equal(doc.documentElement.classList.contains("tc-dragging"), false, "touch drag must NOT activate desktop topbar drag-to-reorder");

  // Sub-threshold mouse move (<6px) must NOT start drag
  pinBtns()[2].dispatchEvent({ type: "pointerdown", button: 0, pointerType: "mouse", pointerId: 1, clientX: r2.left + 30, clientY: 30 });
  doc.dispatchEvent({ type: "pointermove", pointerType: "mouse", pointerId: 1, clientX: r2.left + 33, clientY: 30 });
  assert.equal(doc.documentElement.classList.contains("tc-dragging"), false, "sub-threshold pointer move (<6px) must NOT start drag");

  // Cross threshold -> enters drag, shifts siblings cleanly & shows inset drop marker; Escape cancels cleanly
  doc.dispatchEvent({ type: "pointermove", pointerType: "mouse", pointerId: 1, clientX: r0.left + 10, clientY: 30 });
  assert.equal(doc.documentElement.classList.contains("tc-dragging"), true, "mouse drag >=6px must set tc-dragging on root");
  assert.equal(topicCrumb.getAttribute("data-drop"), "1", "dragging over earlier slot must show drop marker");
  assert.equal(pinBtns()[0].classList.contains("is-drag-shift"), true, "intervening sibling must live-shift during drag");
  assert.ok(String(pinBtns()[0].style.translate || "").includes("px"), "shifted sibling must apply horizontal GPU translate");
  const dropH = parseInt(topicCrumb.style.getPropertyValue("--drop-h") || "0", 10);
  assert.ok(dropH >= 12 && dropH <= 18, "drop bar height (" + dropH + "px) must stay inset within pill height");
  doc.dispatchEvent({ type: "keydown", key: "Escape" });
  assert.equal(doc.documentElement.classList.contains("tc-dragging"), false, "Escape must cancel drag cleanly");
  assert.equal(topicCrumb.hasAttribute("data-drop"), false);
  assert.equal(pinBtns()[0].classList.contains("is-drag-shift"), false, "Escape must clear sibling shift class");
  assert.equal(pinBtns()[0].style.translate || "", "", "Escape must clear sibling translate");
  assert.deepEqual(visibleOrder(), ["*主对话", "今日", "发版规划", "设计评审", "文档整理", "性能压测", "安全审计"]);

  // Self-heal if primary mouse button was released outside window (buttons === 0 on pointermove)
  pinBtns()[2].dispatchEvent({ type: "pointerdown", button: 0, pointerType: "mouse", pointerId: 12, clientX: r2.left + 30, clientY: 30 });
  doc.dispatchEvent({ type: "pointermove", pointerType: "mouse", pointerId: 12, buttons: 1, clientX: r0.left + 10, clientY: 30 });
  assert.equal(topicCrumb.getAttribute("data-drop"), "1");
  doc.dispatchEvent({ type: "pointermove", pointerType: "mouse", pointerId: 12, buttons: 0, clientX: r0.left + 14, clientY: 30 });
  assert.equal(doc.documentElement.classList.contains("tc-dragging"), false, "buttons=0 must self-heal stuck drag");
  assert.equal(topicCrumb.hasAttribute("data-drop"), false, "buttons=0 must clear data-drop");
  assert.equal(pinBtns()[0].classList.contains("is-drag-shift"), false, "buttons=0 must clear sibling shift");

  // Full drag commit: move "文档整理" (idx 2) before "发版规划" (idx 0) — Main & Today anchors remain leftmost
  pinBtns()[2].dispatchEvent({ type: "pointerdown", button: 0, pointerType: "mouse", pointerId: 2, clientX: r2.left + 30, clientY: 30 });
  doc.dispatchEvent({ type: "pointermove", pointerType: "mouse", pointerId: 2, clientX: r0.left + 10, clientY: 30 });
  assert.equal(topicCrumb.getAttribute("data-drop"), "1");
  doc.dispatchEvent({ type: "pointerup", button: 0, pointerType: "mouse", pointerId: 2, clientX: r0.left + 10, clientY: 30 });
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  assert.equal(doc.documentElement.classList.contains("tc-dragging"), false);
  assert.equal(segBtns()[0], tcMainBtn, "Main anchor must stay at index 0 after drag reorder");
  assert.equal(segBtns()[1], tcTodayBtn, "Today anchor must stay at index 1 after drag reorder");
  assert.deepEqual(visibleOrder(), ["*主对话", "今日", "文档整理", "发版规划", "设计评审", "性能压测", "安全审计"], "committed pointer drag must reorder pinned topics while keeping retained 5th pin in recent slot");
  const reorderCall = apiCalls.find((c) => c.url === "/api/super/topics/pin" && Array.isArray(c.body?.order));
  assert.ok(reorderCall && reorderCall.body.order[0] === "文档整理", "committed pointer drag must persist order via POST /api/super/topics/pin");
  // Trailing click right after drag must be suppressed
  pinBtns()[0].dispatchEvent({ type: "click" });
  assert.equal(T.getState().activeThreadRoot, null, "trailing click immediately after pointer drag must be suppressed");

  // 9. Desktop right-click menu on pinned topics (unpin + rename + close; skipped on touch-only devices)
  apiCalls.length = 0;
  mockCoarseTouchOnly = true;
  pinBtns()[0].dispatchEvent({ type: "contextmenu", clientX: 600, clientY: 32 });
  assert.equal(T.getState().isTcCtxOpen, false, "touch-only device must not open desktop right-click menu");

  mockCoarseTouchOnly = false;
  pinBtns()[0].dispatchEvent({ type: "contextmenu", clientX: 600, clientY: 32 });
  assert.equal(T.getState().isTcCtxOpen, true, "desktop right-click on pinned item opens light context menu");
  assert.equal(tcCtxPin.textContent, "取消置顶话题");
  assert.equal(tcCtxRename.hidden, false);
  assert.equal(tcCtxRename.textContent, "重命名话题");
  assert.equal(tcCtxSep.hidden, false, "desktop right-click menu must show separator before close action");
  assert.equal(tcCtxClose.hidden, false, "desktop right-click menu must include close topic action");
  assert.equal(tcCtxClose.textContent, "结束话题");
  doc.dispatchEvent({ type: "keydown", key: "Escape" });
  assert.equal(T.getState().isTcCtxOpen, false, "Esc must close right-click menu cleanly");

  // Right-click close acts on the clicked topic even when inactive
  pinBtns()[1].dispatchEvent({ type: "contextmenu", clientX: 640, clientY: 32 });
  assert.equal(T.getState().activeThreadRoot, null, "closing inactive topic via right-click must not switch active view");
  tcCtxClose.dispatchEvent({ type: "click" });
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  assert.ok(apiCalls.some((c) => c.url === "/api/super/topics/close" && c.body?.topic === "发版规划" && c.body?.closed === true), "right-click close must target the clicked inactive topic");
  assert.ok(!visibleOrder().includes("发版规划"), "closed topic via right-click must leave topbar switcher");

  // Right-click unpin acts on the clicked topic
  pinBtns()[0].dispatchEvent({ type: "contextmenu", clientX: 600, clientY: 32 });
  tcCtxPin.dispatchEvent({ type: "click" });
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  assert.ok(apiCalls.some((c) => c.url === "/api/super/topics/pin" && c.body?.topic === "文档整理" && c.body?.pinned === false));
  assert.ok(!visibleOrder().includes("文档整理"), "unpinned topic must leave topbar immediately");

  // 10. Right-click close on the currently active topic closes that exact topic smoothly
  T.enterTopicFilter("e20", "", "e20", { defaultBottom: true, fallbackTopic: "设计评审" });
  const activePin = pinBtns().find((b) => b.dataset?.tcTopic === "设计评审");
  assert.ok(activePin, "active pinned topic must be present");
  activePin.dispatchEvent({ type: "contextmenu", clientX: 620, clientY: 32 });
  assert.equal(tcCtxClose.hidden, false);
  assert.equal(tcCtxClose.textContent, "结束话题");
  tcCtxClose.dispatchEvent({ type: "click" });
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  assert.ok(apiCalls.some((c) => c.url === "/api/super/topics/close" && c.body?.topic === "设计评审" && c.body?.closed === true), "right-click close on active topic must close it");
  // Closed active topic flips label to reopen and completes reopen round-trip
  activePin.dispatchEvent({ type: "contextmenu", clientX: 620, clientY: 32 });
  assert.equal(tcCtxClose.textContent, "重新打开话题", "right-click menu on closed active topic must flip to reopen label");
  tcCtxClose.dispatchEvent({ type: "click" });
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  assert.ok(apiCalls.some((c) => c.url === "/api/super/topics/close" && c.body?.topic === "设计评审" && c.body?.closed === false), "clicking reopen in right-click menu must reopen the topic");
  activePin.dispatchEvent({ type: "contextmenu", clientX: 620, clientY: 32 });
  assert.equal(tcCtxClose.textContent, "结束话题", "reopened topic must flip back to close label");
  doc.dispatchEvent({ type: "keydown", key: "Escape" });

  // 11. Keyboard trigger (Shift+F10 / ContextMenu / selected ArrowDown) anchors to opener rect (not 16px, 56px)
  const apRect = activePin.getBoundingClientRect();
  for (const evInit of [
    { type: "keydown", key: "F10", shiftKey: true },
    { type: "keydown", key: "ContextMenu" },
    { type: "keydown", key: "ArrowDown" },
  ]) {
    tcCtxMenu.style.removeProperty("left");
    tcCtxMenu.style.removeProperty("top");
    activePin.dispatchEvent(evInit);
    assert.equal(T.getState().isTcCtxOpen, true, "keyboard trigger must open topic context menu: " + evInit.key);
    assert.equal(tcCtxMenu.style.getPropertyValue("left"), Math.round(Math.max(8, Math.min(apRect.left, 1440 - 140 - 8))) + "px", "keyboard menu must anchor horizontally to opener rect");
    assert.equal(tcCtxMenu.style.getPropertyValue("top"), Math.round(Math.max(8, Math.min(apRect.bottom + 6, 900 - 112 - 8))) + "px", "keyboard menu must anchor vertically below opener rect");
    doc.dispatchEvent({ type: "keydown", key: "Escape" });
    assert.equal(T.getState().isTcCtxOpen, false);
  }

  // 12. __collieDemo hides rename/sep/close while keeping pin action
  sandbox.__collieDemo = true;
  activePin.dispatchEvent({ type: "contextmenu", clientX: 620, clientY: 32 });
  assert.equal(T.getState().isTcCtxOpen, true);
  assert.equal(tcCtxPin.hidden, false, "demo mode must keep pin item");
  assert.equal(tcCtxRename.hidden, true, "demo mode must hide rename item");
  assert.equal(tcCtxSep.hidden, true, "demo mode must hide close separator");
  assert.equal(tcCtxClose.hidden, true, "demo mode must hide close item");
  doc.dispatchEvent({ type: "keydown", key: "Escape" });
  delete sandbox.__collieDemo;

  // 13. Untitled active topic allows right-click naming (only nameTitle visible & focused)
  tcMainBtn.dispatchEvent({ type: "click" });
  const untitledEntries = [...baseEntries, { id: "e99", role: "user", text: "无标题草稿", at: "2026-12-24T02:00:00Z" }];
  T.setMainData({ entries: untitledEntries, topics: baseTopics, workers: baseWorkers, pending: basePending, pinned_topics: ["设计评审", "性能压测"] });
  T.enterTopicFilter("e99", "", "e99", { defaultBottom: true });
  const untitledBtn = pinBtns().find((b) => b.dataset?.tcRoot === "e99");
  assert.ok(untitledBtn, "untitled active topic must render temporary topbar pill");
  untitledBtn.dispatchEvent({ type: "contextmenu", clientX: 660, clientY: 32 });
  assert.equal(T.getState().isTcCtxOpen, true, "right-clicking untitled active topic must open context menu");
  assert.equal(tcCtxPin.hidden, true, "untitled topic menu must hide pin item");
  assert.equal(tcCtxSep.hidden, true, "untitled topic menu must hide separator");
  assert.equal(tcCtxClose.hidden, true, "untitled topic menu must hide close item");
  assert.equal(tcCtxRename.hidden, false, "untitled topic menu must show naming item");
  assert.equal(tcCtxRename.textContent, "命名此话题");
  assert.equal(doc.activeElement, tcCtxRename, "untitled topic menu must focus first visible item");
  doc.dispatchEvent({ type: "keydown", key: "Escape" });

  // Return to Main & verify closed topic stays out
  tcMainBtn.dispatchEvent({ type: "click" });
  await T.toggleTopicClosed("设计评审", true);
  assert.ok(!visibleOrder().includes("设计评审"), "closed topic must leave topbar switcher");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`
	out, err := runNodeScript(t, ".", script, appJSPath)
	if err != nil {
		t.Fatalf("topbar pinned topics runtime test failed: %v\n%s", err, string(out))
	}
}
