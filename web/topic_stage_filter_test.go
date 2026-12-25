package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTopicStageFilterContractsAndRuntime verifies the v0.5.0 flagship
// in-place topic stage filter that replaces the retired right-hand topic
// drawer (#thread-drawer / /app-thread.js), including the three aesthetic
// tightenings, Notebook zero-displacement, 3-column Worker coexistence,
// single-composer attribution, cold slice isolation, Esc priority order,
// hash sync, and local plugin data-thread-root compatibility.
func TestTopicStageFilterContractsAndRuntime(t *testing.T) {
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

	// 1. Retired /app-thread.js, #thread-drawer, #topic-stage-bar & #composer-topic-anchor must be completely gone.
	if _, err := FS.ReadFile("app-thread.js"); err == nil {
		t.Fatalf("embedded web.FS must not serve retired app-thread.js")
	}
	if _, err := os.Stat(filepath.Join(demoDir, "app-thread.js")); err == nil {
		t.Fatalf("docs/demo/app-thread.js must be deleted")
	}
	for _, pair := range [][2]string{
		{"web/index.html", htmlSrc},
		{"docs/demo/index.html", string(demoHTMLBytes)},
		{"web/app.js", appJS},
		{"docs/demo/app.js", string(demoJSBytes)},
		{"web/app.css", appCSS},
		{"docs/demo/app.css", string(demoCSSBytes)},
	} {
		label, src := pair[0], pair[1]
		for _, forbidden := range []string{
			"app-thread.js",
			`id="thread-drawer"`,
			`id="thread-scrim"`,
			"#thread-drawer",
			"#thread-scrim",
			"has-thread",
			"td-topic-switch-pop",
			`id="topic-stage-bar"`,
			`id="composer-topic-anchor"`,
			".topic-stage-bar",
			".composer-topic-anchor",
			"tsb-exit-kbd",
			"tc-slash",
		} {
			if strings.Contains(src, forbidden) {
				t.Fatalf("%s must not retain retired token %q", label, forbidden)
			}
		}
	}

	// 2. Aesthetic & Motion Contracts: concise placeholder, zero-chrome header breadcrumb, container queries,
	//    GPU-only #super-thread transitions (non-zero opacity, individual translate, no .viewer.chatbg transform),
	//    and prefers-reduced-motion guard.
	for _, pair := range [][2]string{
		{"web/index.html", htmlSrc},
		{"web/i18n.js", i18nSrc},
		{"web/app.js", appJS},
	} {
		label, src := pair[0], pair[1]
		for _, banned := range []string{
			"发送将自动归入此话题",
			"当前话题：",
			"Auto-assigned to this topic",
			"Current topic:",
			"在「{topic}」里说",
			`Message in "{topic}"`,
		} {
			if strings.Contains(src, banned) {
				t.Fatalf("%s must not contain instructional/repetitive copy %q", label, banned)
			}
		}
	}
	for _, want := range []string{`"topic.inputPh": "在此话题里说…"`, `"topic.inputPh": "Message this topic…"`} {
		if !strings.Contains(i18nSrc, want) {
			t.Fatalf("web/i18n.js missing concise topic placeholder %q", want)
		}
	}
	for _, pair := range [][2]string{{"web/app.css", appCSS}, {"docs/demo/app.css", string(demoCSSBytes)}} {
		label, src := pair[0], pair[1]
		for _, want := range []string{
			"grid-template-columns: minmax(max-content, 1fr) minmax(0, auto) minmax(max-content, 1fr);",
			".topic-crumb {",
			"--tc-s:",
			"transform: translateX(var(--tc-s));",
			".tc-seg-item {",
			"border: none;",
			"border-radius: 999px;",
			".tc-seg-item.is-selected {",
			"box-shadow: none;",
			".tc-pin-lbl::after {",
			".tc-sep {",
			".tc-head-acts {",
			".app #v-collie.has-notes.notes-left .topic-crumb",
			"#super-thread.is-tf-pending { pointer-events: none; }",
			"#super-thread.is-tf-pending > :not(.tf-skel) { display: none; }",
			".tf-skel { margin-top: 0; gap: 38px; }",
			".tf-skel-g { display: grid; gap: 14px; }",
			".tf-skel-g:nth-child(2) { opacity: .72; }",
			".tf-skel-g:nth-child(3) { opacity: .44; }",
			".tf-skel .sk { height: 13px; border-radius: 6.5px; opacity: .66; animation: none; }",
			".tf-skel .sk { animation: wd-sk-breathe 1.6s ease-in-out infinite; }",
			"#super-thread:is(.is-tf-prep, .is-tf-enter, .is-tf-exit, .is-tf-swap) { will-change: opacity, translate; }",
			"#super-thread.is-tf-prep { transition: none; opacity: .22; translate: 0 7px 0; }",
			"#super-thread:is(.is-tf-enter, .is-tf-exit, .is-tf-swap) { animation: tf-enter 180ms cubic-bezier(.22, .61, .36, 1) both; }",
			"#super-thread.is-tf-exit { animation-name: tf-exit; }",
			"#super-thread.is-tf-swap { animation-name: tf-swap; }",
			"@keyframes tf-enter { from { opacity: .18; translate: 0 10px 0; } to { opacity: 1; translate: 0 0 0; } }",
			"@keyframes tf-exit { from { opacity: .22; translate: 0 -6px 0; } to { opacity: 1; translate: 0 0 0; } }",
			"@keyframes tf-swap { from { opacity: .22; translate: 0 7px 0; } to { opacity: 1; translate: 0 0 0; } }",
			"transition: opacity 90ms ease-out 0ms",
			"transition: opacity 150ms var(--ease-out-expo) 65ms",
			".nav-collie.active.is-topic-sub",
			"@media (prefers-reduced-motion: no-preference)",
			"@media (prefers-reduced-motion: reduce)",
		} {
			if !strings.Contains(src, want) {
				t.Fatalf("%s missing centered segmented topic-crumb/motion rule %q", label, want)
			}
		}
		for _, forbidden := range []string{
			"#v-collie.is-topic-filtered > .collie-top::after",
			"#v-collie.is-topic-filtered #super-thread { padding-top:",
			"#v-collie.is-topic-filtered #collie-head-human { display: none; }",
			"#v-collie.is-topic-filtered #collie-head-btn .chp-sub { display: none; }",
			"right: var(--tc-rx);",
			".tc-active {",
			"--tc-tray-bg",
			".tsb-pin-btn",
			"translate: 8px 0 0",
			"translate: 6px 0 0",
			"translate: -7px 0 0",
			"#super-thread.is-tf-prep[data-tf=",
			"#super-thread.is-tf-pending { opacity: .68;",
			"rv-skel-sweep",
		} {
			if forbidden == "rv-skel-sweep" {
				if idx := strings.Index(src, ".tf-skel"); idx >= 0 {
					tail := src[idx:]
					if strings.Contains(tail, "rv-skel-sweep") {
						t.Fatalf("%s .tf-skel must not use bright shimmer sweep animation", label)
					}
				}
				continue
			}
			if strings.Contains(src, forbidden) {
				t.Fatalf("%s must not alter header fade, thread padding-top, left Collie title, or retain legacy right-aligned/active-capsule/horizontal-shift rule (%q)", label, forbidden)
			}
		}
		for _, kf := range []struct{ name, want string }{
			{"@keyframes tf-enter", "translate: 0 10px 0"},
			{"@keyframes tf-exit", "translate: 0 -6px 0"},
			{"@keyframes tf-swap", "translate: 0 7px 0"},
		} {
			idx := strings.Index(src, kf.name)
			if idx < 0 {
				t.Fatalf("%s missing %s", label, kf.name)
			}
			lineEnd := strings.IndexByte(src[idx:], '\n')
			line := src[idx:]
			if lineEnd > 0 {
				line = src[idx : idx+lineEnd]
			}
			if strings.Contains(line, "translateX") || !strings.Contains(line, kf.want) {
				t.Fatalf("%s %s must use vertical-only %s (zero horizontal translateX), got: %s", label, kf.name, kf.want, line)
			}
		}
	}

	// 3. Centered soft-pill topic switcher lives as a direct sibling after .chp-title inside #v-collie's single <header class="d-head">,
	//    while topic overflow menu (#tc-head-acts: ··· only, no standalone pin button) lives on the right in .d-head-acts before #super-search-btn.
	collieTopIdx := strings.Index(htmlSrc, `<div class="collie-top">`)
	if collieTopIdx < 0 {
		t.Fatalf("web/index.html missing .collie-top")
	}
	headEnd := strings.Index(htmlSrc[collieTopIdx:], "</header>")
	if headEnd < 0 {
		t.Fatalf("web/index.html .collie-top missing closing </header>")
	}
	dHeadMarkup := htmlSrc[collieTopIdx : collieTopIdx+headEnd]
	crumbStart := strings.Index(dHeadMarkup, `id="topic-crumb"`)
	if crumbStart < 0 {
		t.Fatalf("web/index.html must embed #topic-crumb inside #v-collie .d-head")
	}
	chpLegacyIdx := strings.Index(dHeadMarkup, `class="d-meta chp-legacy"`)
	if chpLegacyIdx < 0 || crumbStart < chpLegacyIdx {
		t.Fatalf("#topic-crumb must live outside .chp-title as a direct sibling in #v-collie .d-head")
	}
	headActsIdx := strings.Index(dHeadMarkup, `class="d-head-acts"`)
	if headActsIdx < 0 || headActsIdx < crumbStart {
		t.Fatalf(".d-head-acts must follow #topic-crumb inside #v-collie .d-head")
	}
	crumbMarkup := dHeadMarkup[crumbStart:headActsIdx]
	actsMarkup := dHeadMarkup[headActsIdx:]
	for _, banned := range []string{"终端已展开", "td-workers", "tsb-worker", "worker-chip", "tsb-exit-kbd", `data-i18n="common.back"`, "tc-slash", `id="tsb-pin-btn"`, `id="tsb-more-btn"`, `id="tc-active"`, `id="tsb-pill"`} {
		if strings.Contains(crumbMarkup, banned) {
			t.Fatalf("#topic-crumb must not contain banned/embedded-action token %q", banned)
		}
	}

	// 4. Unified far-left < back lives before #topic-crumb; #topic-crumb holds #tc-track + #tc-main-btn + #tc-main-sep + #tsb-rename-form;
	//    right-side #tc-head-acts holds only #tsb-more-btn (full 3-item #tsb-more-menu: pin, rename, close) right before #super-search-btn, with NO standalone #tsb-pin-btn.
	if !strings.Contains(dHeadMarkup[:crumbStart], `id="tsb-mob-back"`) {
		t.Fatalf("#v-collie .d-head must place unified #tsb-mob-back before #topic-crumb")
	}
	for _, required := range []string{
		`id="tc-track"`,
		`id="tc-thumb"`,
		`id="tc-main-btn"`,
		`id="tc-main-sep"`,
		`id="tsb-rename-form"`,
		`id="tsb-title-input"`,
	} {
		if !strings.Contains(crumbMarkup, required) {
			t.Fatalf("#topic-crumb missing expected markup %q", required)
		}
	}
	for _, required := range []string{
		`id="tc-head-acts"`,
		`id="tsb-more-btn"`,
	} {
		if !strings.Contains(actsMarkup, required) {
			t.Fatalf(".d-head-acts missing expected right-side topic action markup %q", required)
		}
	}
	if strings.Contains(actsMarkup, `id="tsb-pin-btn"`) {
		t.Fatalf(".d-head-acts must NOT render standalone #tsb-pin-btn (pin/unpin lives in ··· menu)")
	}
	collieTopTail := htmlSrc[collieTopIdx+headEnd : collieTopIdx+headEnd+1200]
	for _, required := range []string{
		`id="tsb-more-menu"`,
		`popover="auto"`,
		`data-tsb-act="pin"`,
		`data-tsb-act="rename"`,
		`data-tsb-act="close"`,
	} {
		if !strings.Contains(collieTopTail, required) {
			t.Fatalf(".collie-top missing expected top-layer #tsb-more-menu markup %q", required)
		}
	}
	if strings.Index(actsMarkup, `id="tc-head-acts"`) > strings.Index(actsMarkup, `id="super-search-btn"`) {
		t.Fatalf("#tc-head-acts must appear immediately before #super-search-btn inside .d-head-acts")
	}
	if strings.Contains(dHeadMarkup, `id="tsb-exit-btn"`) {
		t.Fatalf(".d-head must not retain removed id=\"tsb-exit-btn\"")
	}

	// 5. Runtime VM regression suite.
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
    placeholder: "", checked: false, disabled: false, open: false, inert: false, tabIndex: 0,
    scrollTop: 0, scrollHeight: 1600, clientHeight: 600, clientWidth: 680, offsetWidth: 680, offsetHeight: 48,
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
      this.dispatchEvent({ type: "toggle", newState: "open", oldState: "closed" });
    },
    hidePopover() {
      if (!popOpen) return;
      popOpen = false;
      this.dispatchEvent({ type: "toggle", newState: "closed", oldState: "open" });
    },
    matches(sel) {
      if (sel === ":popover-open") return popOpen;
      if (sel === ".is-open") return this.classList.contains("is-open");
      if (sel === ".tc-seg-item.is-selected") return this.classList.contains("tc-seg-item") && this.classList.contains("is-selected");
      if (sel === ".tc-main-item") return this.classList.contains("tc-main-item");
      if (sel === ".tc-pin-item") return this.classList.contains("tc-pin-item");
      if (sel === ".tc-pin-lbl") return this.classList.contains("tc-pin-lbl");
      if (sel === ".tc-pin-txt") return this.classList.contains("tc-pin-txt");
      if (sel === ".tsb-more-item[data-tsb-act]") return this.classList.contains("tsb-more-item") && !!this.dataset.tsbAct;
      if (sel === ".tsb-more-item:not([hidden]):not(:disabled)") return this.classList.contains("tsb-more-item") && !this.hidden && !this.disabled;
      if (sel === "[data-topic-page]") return !!this.dataset.topicPage;
      if (sel === "[data-th-pick]") return Object.prototype.hasOwnProperty.call(this.dataset, "thPick");
      if (sel === "#nav-collie, #rail-collie, .brand-name") return this.id === "nav-collie" || this.id === "rail-collie" || this.classList.contains("brand-name");
      if (sel.startsWith(".") && this.classList.contains(sel.slice(1))) return true;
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
    prepend(c) { if (c && typeof c === "object") { c.parentNode = this; this.children.unshift(c); } },
    appendChild(c) { if (c && typeof c === "object") { c.parentNode = this; this.children.push(c); } return c; },
    removeChild(c) { const i = this.children.indexOf(c); if (i >= 0) this.children.splice(i, 1); if (c) c.parentNode = null; return c; },
    insertBefore(c, ref) {
      if (!c || typeof c !== "object") return c;
      c.parentNode = this;
      const idx = ref ? this.children.indexOf(ref) : -1;
      if (idx >= 0) this.children.splice(idx, 0, c);
      else this.children.push(c);
      return c;
    },
    remove() { this.parentNode?.removeChild?.(this); },
    replaceWith() {}, replaceChildren() { this.children = []; },
    focus() { doc.activeElement = this; }, blur() {}, select() {},
    scrollTo(opts) { if (opts && typeof opts.top === "number") this.scrollTop = opts.top; },
    scrollIntoView() {},
    querySelector(sel) {
      const hit = this.querySelectorAll(sel)[0];
      if (hit) return hit;
      const m = String(sel || "").match(/^#([a-zA-Z0-9_-]+)$/);
      if (m) return getEl(m[1]);
      if (sel === ".super-body" || sel === "#v-collie .super-body") return superBody;
      if (this.id === "super-thread" || this.id === "topic-crumb" || this.id === "tc-track" || this.id === "tsb-more-list") return null;
      if (!subBySel.has(sel)) subBySel.set(sel, makeEl("", "DIV"));
      return subBySel.get(sel);
    },
    querySelectorAll(sel) {
      if (!sel || !String(sel).trim()) throw new SyntaxError("Failed to execute 'querySelectorAll' on 'Element': The provided selector is empty.");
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
    getBoundingClientRect() { return { top: 0, left: 0, right: this.clientWidth, bottom: this.clientHeight, width: this.clientWidth, height: this.clientHeight }; },
    getAnimations() { return []; },
    get parentElement() { return this.parentNode || null; },
  };
  Object.defineProperty(el, "parentNode", { value: null, writable: true, enumerable: false, configurable: true });
  Object.defineProperty(el, Symbol.for("nodejs.util.inspect.custom"), { value: () => "<DomNode " + el.tagName + (el.id ? "#" + el.id : "") + ">", enumerable: false });
  el.classList = makeClassList(el);
  Object.defineProperty(el, "className", {
    get() { return this._className; },
    set(v) { this.classList._setFromString(v); },
  });
  Object.defineProperty(el, "innerHTML", {
    get() { return this._html; },
    set(v) { this._html = String(v || ""); },
  });
  Object.defineProperty(el, "firstElementChild", { get() { return this.children[0] || null; } });
  Object.defineProperty(el, "firstChild", { get() { return this.children[0] || null; } });
  Object.defineProperty(el, "lastElementChild", { get() { return this.children[this.children.length - 1] || null; } });
  return el;
}

const byId = new Map();
const getEl = (id, tag = "DIV") => {
  if (!byId.has(id)) byId.set(id, makeEl(id, tag));
  return byId.get(id);
};

// Build core DOM structure
const appEl = getEl("app");
const vCollie = getEl("v-collie", "SECTION");
const superBody = makeEl("super-body", "DIV");
superBody.className = "super-body";
superBody.clientHeight = 600;
superBody.scrollHeight = 1600;
superBody.scrollTop = 420;
const superThread = getEl("super-thread", "DIV");
superBody.appendChild(superThread);
vCollie.appendChild(superBody);

const collieTop = makeEl("collie-top", "DIV");
collieTop.className = "collie-top";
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
const tcMainTxt = makeEl("", "SPAN");
tcMainTxt.className = "tc-pin-txt";
tcMainTxt.textContent = "主对话";
tcMainLbl.appendChild(tcMainTxt);
tcMainBtn.appendChild(tcMainLbl);
const tcMainSep = getEl("tc-main-sep", "SPAN");
tcMainSep.className = "tc-sep is-muted";
tcTrack.append(tcThumb, tcMainBtn, tcMainSep);
const tsbMobBack = getEl("tsb-mob-back", "BUTTON");
const tsbRenameForm = getEl("tsb-rename-form", "FORM");
tsbRenameForm.hidden = true;
const tsbTitleInput = getEl("tsb-title-input", "INPUT");
tsbRenameForm.appendChild(tsbTitleInput);
const tsbRenameErr = getEl("tsb-rename-err", "DIV");
tsbRenameErr.hidden = true;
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
const tsbActSep = getEl("tsb-act-sep", "DIV");
const tsbActClose = getEl("tsb-act-close", "BUTTON");
tsbActClose.className = "tsb-more-item";
tsbActClose.dataset.tsbAct = "close";
tsbMoreList.append(tsbActPin, tsbActRename, tsbActSep, tsbActClose);
tsbMoreMenu.appendChild(tsbMoreList);
tcHeadActs.append(tsbMoreBtn, tsbMoreMenu);
topicCrumb.append(tcTrack, tsbRenameForm);
collieTop.append(tsbMobBack, topicCrumb, tcHeadActs, tsbRenameErr);
vCollie.appendChild(collieTop);
const activeSegTitle = () => tcTrack.querySelector(".tc-seg-item.is-selected")?.querySelector(".tc-pin-txt")?.textContent || "";

const pendingWrap = getEl("pending-wrap", "DIV");
pendingWrap.hidden = true;
const pendingBar = getEl("pending-bar", "DIV");
const pendingList = getEl("pending-list", "DIV");
pendingList.hidden = true;
pendingWrap.append(pendingList, pendingBar);
const superInput = getEl("super-input", "TEXTAREA");
const superSend = getEl("super-send", "BUTTON");
const notesPane = getEl("notes-pane", "ASIDE");
const thPopList = getEl("collie-threads-list", "DIV");
notesPane.appendChild(thPopList);
vCollie.appendChild(notesPane);
const workerDrawer = getEl("worker-drawer", "ASIDE");
const fileView = getEl("file-view", "ASIDE");
fileView.hidden = true;
const navCollie = getEl("nav-collie", "A");
const railCollie = getEl("rail-collie", "A");
const brandName = makeEl("brand-name", "A");
brandName.className = "brand-name";
appEl.append(vCollie, workerDrawer, fileView, navCollie, railCollie, brandName, pendingWrap);

// Extra DOM nodes referenced on boot
for (const id of [
  "sidebar", "main", "side-list", "super-empty", "super-pending", "super-composer",
  "super-re", "super-re-who", "super-re-txt", "super-re-x", "super-files",
  "super-jump", "super-search", "super-search-in", "super-search-list",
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
    if (sel === ".brand-name") return brandName;
    if (sel === "dialog[open]") return null;
    if (sel.includes(":focus") || sel.includes(".flash") || sel.includes("[data-id=")) return null;
    const m = String(sel || "").match(/^#([a-zA-Z0-9_-]+)$/);
    if (m) return getEl(m[1]);
    if (!docSubBySel.has(sel)) docSubBySel.set(sel, makeEl("", "DIV"));
    return docSubBySel.get(sel);
  },
  querySelectorAll(sel) {
    if (sel === '[popover="auto"]:popover-open') return tsbMoreMenu.matches(":popover-open") ? [tsbMoreMenu] : [];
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
let nextOrganizeResponse = null;
let nextCloseError = null;
let mockWidth = 1440;
const pendingTimers = [];
let mockReducedMotion = false;
let historyPushCalls = 0;
let coldViewGate = null;

const winListeners = new Map();
const storeMap = new Map();
const loc = { hash: "#/collie", pathname: "/", search: "", origin: "http://127.0.0.1:17799", href: "http://127.0.0.1:17799/#/collie" };
const sandbox = {
  console, Math, Date, JSON, Set, Map, WeakMap, WeakSet, RegExp, Error, TypeError, Promise, Number, String, Boolean, Array, Object, Symbol,
  URL, URLSearchParams, encodeURIComponent, decodeURIComponent, parseInt, parseFloat, isNaN, isFinite,
  queueMicrotask,
  setTimeout: (fn, ms) => { const entry = { fn, ms: Number(ms) || 0, active: true }; pendingTimers.push(entry); return entry; },
  clearTimeout: (entry) => { if (entry && typeof entry === "object") entry.active = false; },
  setInterval: () => 1,
  clearInterval: () => {},
  requestAnimationFrame: (fn) => { fn(performance.now()); return 1; },
  cancelAnimationFrame: () => {},
  performance: { now: () => Date.now() },
  CSS: { escape: (s) => String(s), supports: () => false },
  document: doc,
  location: loc,
  history: {
    replaceState(_st, _t, url) {
      const idx = String(url || "").indexOf("#");
      loc.hash = idx >= 0 ? String(url).slice(idx) : "";
    },
    pushState(_st, _t, url) {
      historyPushCalls++;
      const idx = String(url || "").indexOf("#");
      loc.hash = idx >= 0 ? String(url).slice(idx) : "";
    },
  },
  navigator: { userAgent: "Mozilla/5.0", language: "zh-CN", languages: ["zh-CN"], clipboard: { writeText: async () => {} } },
  localStorage: {
    getItem: (k) => (storeMap.has(k) ? storeMap.get(k) : null),
    setItem: (k, v) => { storeMap.set(k, String(v)); },
    removeItem: (k) => { storeMap.delete(k); },
  },
  sessionStorage: { getItem: () => null, setItem: () => {}, removeItem: () => {} },
  matchMedia: (q) => ({
    matches: q.includes("max-width: 760px") ? mockWidth <= 760 : (q.includes("prefers-reduced-motion: reduce") ? mockReducedMotion : false),
    addEventListener: () => {},
    removeEventListener: () => {},
  }),
  ResizeObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  EventSource: class { addEventListener() {} close() {} },
  HTMLElement: class {},
  getComputedStyle: () => ({ getPropertyValue: () => "", paddingLeft: "0", paddingRight: "0" }),
  Event: class { constructor(type, init = {}) { this.type = type; Object.assign(this, init); } },
  CustomEvent: class { constructor(type, init = {}) { this.type = type; this.detail = init?.detail; } },
  dispatchEvent: (ev) => { for (const fn of [...(winListeners.get(ev?.type) || [])]) fn(ev); return true; },
  addEventListener(t, fn) {
    if (!winListeners.has(t)) winListeners.set(t, []);
    winListeners.get(t).push(fn);
  },
  removeEventListener() {},
  fetch: async (url, init = {}) => {
    const u = String(url || "");
    const body = init.body ? JSON.parse(init.body) : null;
    apiCalls.push({ url: u, method: init.method || (body ? "POST" : "GET"), body });

    if (u.startsWith("/api/super/topics/view")) {
      if (coldViewGate) {
        const g = coldViewGate;
        coldViewGate = null;
        await g;
      }
      if (u.includes("entry=e500") || u.includes("entry=e544")) {
        const longIds = [];
        const longEntries = [];
        const parents = {};
        for (let i = 0; i < 45; i++) {
          const id = "e" + (500 + i);
          longIds.push(id);
          if (i > 0) parents[id] = "e" + (500 + i - 1);
          longEntries.push({
            id,
            role: i % 2 === 0 ? "user" : "collie",
            text: "长话题消息 #" + i,
            topic: "超长对话话题",
            at: "2026-12-23T01:" + String(i).padStart(2, "0") + ":00Z",
          });
        }
        return {
          ok: true, status: 200,
          text: async () => JSON.stringify({
            topic: {
              root_id: "e500",
              topic: "超长对话话题",
              title: "超长对话话题",
              latest_id: "e544",
              latest_at: "2026-12-23T01:44:00Z",
              total_count: 45,
              entry_ids: longIds,
              parent_ids: parents,
            },
            entries: longEntries,
            has_older: false,
            has_newer: false,
          }),
        };
      }
      return {
        ok: true, status: 200,
        text: async () => JSON.stringify({
          topic: {
            root_id: "e5",
            topic: "冷启动历史话题",
            title: "冷启动历史话题",
            latest_id: "e6",
            latest_at: "2026-12-23T01:05:00Z",
            total_count: 2,
            entry_ids: ["e5", "e6"],
            parent_ids: { e6: "e5" },
          },
          entries: [
            { id: "e5", role: "user", text: "冷话题首条消息", topic: "冷启动历史话题", at: "2026-12-23T01:00:00Z" },
            { id: "e6", role: "collie", text: "冷话题回复内容", topic: "冷启动历史话题", re: { entry: "e5" }, at: "2026-12-23T01:05:00Z" },
          ],
          has_older: false,
          has_newer: false,
        }),
      };
    }
    if (u === "/api/super/topics/pin") {
      const nextPins = body?.pinned ? [body.topic] : [];
      return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true, pinned_topics: nextPins }) };
    }
    if (u === "/api/super/topics/organize") {
      if (nextOrganizeResponse) {
        const r = nextOrganizeResponse;
        nextOrganizeResponse = null;
        return r;
      }
      return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true, to: body.to, root_id: "e10" }) };
    }
    if (u === "/api/super/topics/close") {
      if (nextCloseError) {
        const r = nextCloseError;
        nextCloseError = null;
        return r;
      }
      return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true, topic: body.topic, closed: !!body.closed }) };
    }
    if (u === "/api/super/say") {
      return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true, id: "e99" }) };
    }
    if (u === "/api/super/seen" || u === "/api/chat/read") {
      return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true }) };
    }
    if (u.startsWith("/api/super") && !u.includes("/topics/") && !u.includes("/say") && mockSuperPayload) {
      return { ok: true, status: 200, text: async () => JSON.stringify(mockSuperPayload) };
    }
    return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true, entries: [], topics: [], threads: [], agents: [], shells: [], machines: [], dirs: [], workers: [] }) };
  },
};
Object.defineProperty(sandbox, "innerWidth", { get: () => mockWidth });
Object.defineProperty(sandbox, "innerHeight", { get: () => 900 });
sandbox.window = sandbox;
sandbox.self = sandbox;
sandbox.globalThis = sandbox;

const ctx = vm.createContext(sandbox);
vm.runInContext(i18nSrc, ctx);
vm.runInContext(cacheSrc, ctx);

// Expose internal hooks for direct verification right before the closing IIFE brace.
const tailIdx = appSrc.lastIndexOf("})();");
assert.ok(tailIdx > 0, "app.js must end with IIFE");
let mockSuperPayload = null;
const hookCode = [
  "  globalThis.__T = {",
  "    getState: () => ({",
  "      view, activeThreadRoot, activeThreadAnchor, notesOpen, activeWorkerKey, booted, tdLoadingRoot,",
  "      pendingTopicSwitch, topicHiddenHead: _topicHiddenHead, lruSize: _topicSliceLRU.size,",
  "      savedMainPos: _topicFilterSavedMainPos, olderLen: older.length, tdEntriesLen: tdEntries.length,",
  "      supEarlier: sup.earlier, tsbRenameState, topicMergePending, hash: location.hash,",
  "      forceBottomActive: ScrollController.isForceBottomActive(),",
  "      stickyBottom: ScrollController.isStickyBottom(),",
  "    }),",
  "    setMachines: (ms) => { state.machines = ms || []; },",
  "    fileTries: (prefer, p) => fileTries(prefer, p),",
  "    seedParkedRow: (el) => { _parkedSuperRows = [el]; _parkedThemeDirty = true; },",
  "    themeSwitchUnpark: (sc) => _themeSwitchUnparkFn && _themeSwitchUnparkFn(sc),",
  "    ScrollController, maybeAutoLoadTopicPage, clearTopicSliceLRU,",
  "    setMainData: (data) => {",
  "      booted = true;",
  "      cachePreAuth = false;",
  "      view = 'collie';",
  "      sup.chat_revision = data.chat_revision || 1;",
  "      sup.entries = data.entries || [];",
  "      sup.topics = data.topics || [];",
  "      sup.threads = data.threads || [];",
  "      sup.workers = data.workers || [];",
  "      sup.pending = data.pending || [];",
  "      sup.pinned_topics = data.pinned_topics || [];",
  "      sup.earlier = !!data.earlier;",
  "      older = data.older || [];",
  "      _topicInfoCache = _topicRenderKeyCache = null;",
  "      notesOpen = true;",
  "      $('#v-collie').classList.add('has-notes');",
  "      if (typeof syncSideActive === 'function') syncSideActive();",
  "    },",
  "    setWorkerOpen: (open) => {",
  "      activeWorkerKey = open ? 'wk-release' : '';",
  "      $('#app').classList.toggle('has-worker', !!open);",
  "      $('#app').classList.toggle('has-drawer', !!open);",
  "      if (typeof syncNotebookPlacement === 'function') syncNotebookPlacement();",
  "    },",
  "    enterTopicFilter, exitTopicFilter, openTopicByTitle, getActiveTopicSendContext, syncTopicStageUI,",
  "    toggleTopicPin, toggleTopicClosed, startStageTitleRename, submitTopicRename,",
  "    openTsbMoreMenu, closeTsbMoreMenu, isTsbMoreOpen, renderSuper, renderPendingBar, unifiedPendingCount, route, sendSuper,",
  "    setCollieParked, gmIn, cancelTfAnim,",
  "  };",
  "})();",
].join("\n");
const instrumented = appSrc.slice(0, tailIdx) + hookCode;

vm.runInContext(instrumented, ctx);
const T = sandbox.__T;
assert.ok(T, "test hooks must be exposed");

(async () => {
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  const initData = {
    chat_revision: 7,
    earlier: true,
    older: [{ id: "e1", role: "user", text: "历史主总流条目", at: "2026-12-22T10:00:00Z" }],
    entries: [
      { id: "e10", role: "user", text: "准备 v0.5.0 发布清单", topic: "发版规划", at: "2026-12-23T02:00:00Z" },
      { id: "e11", role: "collie", text: "已整理 3 项发版检查点", topic: "发版规划", re: { entry: "e10" }, options: ["直接发版", "先灰度"], at: "2026-12-23T02:01:00Z" },
      { id: "e12", role: "user", text: "确认首条清单没有遗漏", topic: "发版规划", re: { entry: "e10", text: "准备 v0.5.0 发布清单" }, at: "2026-12-23T02:01:30Z" },
      { id: "e13", role: "collie", text: "已复核首条清单全部就绪", topic: "发版规划", re: { entry: "e10", text: "准备 v0.5.0 发布清单" }, at: "2026-12-23T02:01:45Z" },
      { id: "e20", role: "user", text: "另一个独立话题消息", topic: "设计评审", at: "2026-12-23T02:02:00Z" },
      { id: "e21", role: "collie", text: "请拍板设计方案", topic: "设计评审", re: { entry: "e20" }, options: ["方案A", "方案B"], at: "2026-12-23T02:02:30Z" },
      { id: "e30", role: "user", text: "安静的第三话题", topic: "文档整理", at: "2026-12-23T02:03:00Z" },
    ],
    pending: [
      { id: "e11", topic: "发版规划", summary: "确认发版策略", kind: "opt", at: "2026-12-23T02:01:00Z" },
      { id: "e21", topic: "设计评审", summary: "拍板设计方案", kind: "opt", at: "2026-12-23T02:02:30Z" },
    ],
    topics: [
      { root_id: "e10", topic: "发版规划", title: "发版规划", latest_id: "e13", latest_at: "2026-12-23T02:01:45Z", total_count: 4, entry_ids: ["e10", "e11", "e12", "e13"], parent_ids: { e11: "e10", e12: "e10", e13: "e10" }, workers: ["wk-release"] },
      { root_id: "e20", topic: "设计评审", title: "设计评审", latest_id: "e21", latest_at: "2026-12-23T02:02:30Z", total_count: 2, entry_ids: ["e20", "e21"], parent_ids: { e21: "e20" } },
      { root_id: "e30", topic: "文档整理", title: "文档整理", latest_id: "e30", latest_at: "2026-12-23T02:03:00Z", total_count: 1, entry_ids: ["e30"] },
    ],
    workers: [{ name: "wk-release", label: "发布助手", status: "working", topic: "发版规划" }],
  };
  mockSuperPayload = initData;
  T.setMainData(initData);
  T.renderPendingBar({ skipJump: true });
  assert.equal(pendingWrap.hidden, false, "main stream must show #pending-wrap when pending items exist");
  assert.equal(T.unifiedPendingCount(), 2, "global unified pending count must be 2");

  // ── A. Enter topic filter: single header .topic-crumb, GPU enter class, Notebook right, pending scoped ──
  superBody.scrollTop = 420;
  T.enterTopicFilter("e10", "", "e13", { defaultBottom: true });
  let st = T.getState();
  assert.equal(st.activeThreadRoot, "e10", "activeThreadRoot must switch to e10");
  assert.equal(st.hash, "#/collie?topic=e10", "hash must sync to #/collie?topic=e10");
  assert.ok(vCollie.classList.contains("is-topic-filtered"), "#v-collie must have is-topic-filtered class");
  assert.ok(navCollie.classList.contains("is-topic-sub"), "#nav-collie must carry subtle return hint .is-topic-sub");
  assert.ok(railCollie.classList.contains("is-topic-sub"), "#rail-collie must carry .is-topic-sub");
  assert.ok(superThread.classList.contains("is-tf-enter"), "entering topic filter must animate #super-thread with .is-tf-enter");
  assert.ok(!vCollie.classList.contains("notes-left"), "Notebook must remain on right (no notes-left) when no right drawer is open");
  assert.ok(!appEl.classList.contains("has-drawer"), "#app must not set has-drawer for topic filter");
  assert.ok(!appEl.classList.contains("side-collapsed"), "sidebar must not auto-collapse for topic filter alone");
  assert.equal(topicCrumb.hidden, false, "#topic-crumb must be visible");
  assert.equal(activeSegTitle(), "发版规划", "active segmented tab must show topic title");
  assert.equal(tcHeadActs.hidden, false, "right-side #tc-head-acts must appear when topic is active");
  assert.equal(superInput.placeholder, "在此话题里说…", "placeholder must stay concise without repeating topic title");
  // Topic-scoped #pending-bar: only e11 (发版规划) shown, NOT e21 (设计评审)
  assert.equal(pendingWrap.hidden, false, "#pending-wrap must show current topic pending item");
  assert.ok(pendingBar.innerHTML.includes("发版规划") && !pendingBar.innerHTML.includes("设计评审"), "#pending-bar must filter out cross-topic pending items");
  assert.ok(!pendingBar.innerHTML.includes("pending-more"), "single pending item in active topic must NOT show expand count for other topics");
  assert.equal(T.unifiedPendingCount(), 2, "global pending count for sidebar/notebook red dots must remain unfiltered (2)");
  sandbox.CollieI18n.setLang("en");
  T.syncTopicStageUI();
  assert.equal(superInput.placeholder, "Message this topic…", "English placeholder must be concise without repeating topic title");
  sandbox.CollieI18n.setLang("zh");
  T.syncTopicStageUI();
  assert.equal(superInput.placeholder, "在此话题里说…", "Chinese placeholder must restore after lang toggle");
  assert.ok(st.savedMainPos && st.savedMainPos.scrollTop === 420, "main stream scroll position must be snapshotted before filtering");
  assert.ok(superThread.innerHTML.includes("准备 v0.5.0 发布清单"), "filtered #super-thread must render topic entry e10");
  assert.ok(superThread.innerHTML.includes("已整理 3 项发版检查点"), "filtered #super-thread must render topic entry e11");
  assert.ok(!superThread.innerHTML.includes("另一个独立话题消息"), "filtered #super-thread must exclude other topic e20");
  assert.ok(superThread.innerHTML.includes('data-thread-root="e10"'), "filtered #super-thread must preserve data-thread-root for local plugin message_actions");
  assert.ok(!superThread.innerHTML.includes('<span class="re-topic">发版规划</span>'), "same-topic quotes inside topic filter must omit redundant leading topic name");
  assert.ok(superThread.innerHTML.includes('<span class="re-snip">准备 v0.5.0 发布清单</span><span class="re-tail"'), "same-topic quotes inside topic filter must keep excerpt and jump arrow");

  // ── A2. Topic A <-> Topic B swap & pending-bar empty topic hiding ──
  T.enterTopicFilter("e30", "", "e30", { defaultBottom: true });
  assert.equal(T.getState().activeThreadRoot, "e30");
  assert.ok(superThread.classList.contains("is-tf-swap"), "switching topic A -> B must animate #super-thread with .is-tf-swap");
  assert.equal(activeSegTitle(), "文档整理", "switching topic A -> B must select the new segmented tab");
  assert.equal(pendingWrap.hidden, true, "topic with zero pending items must completely hide #pending-wrap");
  assert.equal(T.unifiedPendingCount(), 2, "global pending count stays 2 even when active topic has 0 pending");

  // ── A3. Four-channel frictionless exit ──
  // Channel 1: Notebook second-click toggle on active topic row
  const activeNbRow = makeEl("", "BUTTON");
  activeNbRow.dataset.thPick = "e30";
  activeNbRow.dataset.thTopic = "文档整理";
  thPopList.appendChild(activeNbRow);
  thPopList.dispatchEvent({ type: "click", target: activeNbRow });
  assert.equal(T.getState().activeThreadRoot, null, "Channel 1: second-clicking active Notebook topic row must toggle off topic filter");
  assert.ok(superThread.classList.contains("is-tf-exit"), "exiting topic filter must animate #super-thread with .is-tf-exit");
  assert.equal(topicCrumb.hidden, true, "#topic-crumb must hide on exit");
  assert.equal(navCollie.classList.contains("is-topic-sub"), false, "#nav-collie must clear .is-topic-sub on exit");
  assert.equal(pendingWrap.hidden, false, "exiting to main stream must restore #pending-wrap");

  // Channel 2: Sidebar #nav-collie / #rail-collie / .brand-name click exits without pushing history
  T.enterTopicFilter("e20", "", "e21", { defaultBottom: true });
  assert.equal(T.getState().activeThreadRoot, "e20");
  const pushBefore = historyPushCalls;
  const navEv = navCollie.dispatchEvent({ type: "click" });
  assert.equal(navEv.defaultPrevented, true, "Channel 2: clicking #nav-collie in topic filter must preventDefault()");
  assert.equal(T.getState().activeThreadRoot, null, "Channel 2: clicking #nav-collie must exit topic filter");
  assert.equal(historyPushCalls, pushBefore, "Channel 2: exiting via #nav-collie must not pollute browser history stack");

  T.enterTopicFilter("e20", "", "e21", { defaultBottom: true });
  const railEv = railCollie.dispatchEvent({ type: "click" });
  assert.equal(railEv.defaultPrevented, true, "Channel 2b: clicking #rail-collie must preventDefault()");
  assert.equal(T.getState().activeThreadRoot, null, "Channel 2b: clicking #rail-collie must exit topic filter");

  T.enterTopicFilter("e20", "", "e21", { defaultBottom: true });
  const brandEv = brandName.dispatchEvent({ type: "click" });
  assert.equal(brandEv.defaultPrevented, true, "Channel 2c: clicking .brand-name must preventDefault()");
  assert.equal(T.getState().activeThreadRoot, null, "Channel 2c: clicking .brand-name must exit topic filter");

  // Channel 3: Unified far-left < back (#tsb-mob-back) and clicking Main segment (#tc-main-btn)
  T.enterTopicFilter("e10", "", "e13", { defaultBottom: true });
  assert.equal(tsbMobBack.hidden, false, "Channel 3a: #tsb-mob-back must unhide when topic filter is active");
  tcMainBtn.dispatchEvent({ type: "click" });
  assert.equal(T.getState().activeThreadRoot, null, "Channel 3a: clicking #tc-main-btn must exit topic filter");
  T.enterTopicFilter("e10", "", "e13", { defaultBottom: true });
  tsbMobBack.dispatchEvent({ type: "click" });
  assert.equal(T.getState().activeThreadRoot, null, "Channel 3b: clicking #tsb-mob-back must exit topic filter");
  assert.equal(tsbMobBack.hidden, true, "Channel 3b: #tsb-mob-back must hide cleanly in main view");

  // Re-enter e10 with scrollTop=420 for sections B, C, D
  superBody.scrollTop = 420;
  T.enterTopicFilter("e10", "", "e13", { defaultBottom: true });

  // ── B. Single composer auto-attribution to active topic ──
  const sendCtx = T.getActiveTopicSendContext();
  assert.equal(sendCtx.rootId, "e10");
  assert.equal(sendCtx.topic, "发版规划");
  assert.equal(sendCtx.replyTo, "e13");
  apiCalls.length = 0;
  superInput.value = "补充一条回归验证";
  getEl("super-composer").dispatchEvent({ type: "submit" });
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  const sayCall = apiCalls.find((c) => c.url === "/api/super/say");
  assert.ok(sayCall, "submitting #super-composer must POST /api/super/say");
  assert.equal(sayCall.body.re, "e13", "message sent in topic filter must auto-attach re of active topic");
  assert.equal(sayCall.body.reply_to, "e13", "message sent in topic filter must auto-attach reply_to of active topic");
  assert.equal(sayCall.body.topic, "发版规划", "message sent in topic filter must auto-attach active topic");

  // ── C. Tightening 3: ··· menu pin toggle, Inline Rename + 409 Merge, Close/Reopen + 409 active_work ──
  apiCalls.length = 0;
  assert.equal(tsbActPin.textContent, "置顶话题", "unpinned active topic must offer 置顶话题 inside ··· menu");
  tsbMoreMenu.dispatchEvent({ type: "click", target: tsbActPin });
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  const pinCall = apiCalls.find((c) => c.url === "/api/super/topics/pin");
  assert.ok(pinCall && pinCall.body.pinned === true, "··· menu pin action must POST /api/super/topics/pin");
  assert.equal(tsbActPin.textContent, "取消置顶话题", "··· menu pin action must flip label to unpin");

  // Inline rename hitting 409 merge_conflict -> inline merge bar -> confirm merge
  T.startStageTitleRename();
  assert.equal(tcTrack.hidden, true, "#tc-track must hide while inline rename form is open");
  assert.equal(tsbRenameForm.hidden, false, "#tsb-rename-form must open inline");
  nextOrganizeResponse = {
    ok: false, status: 409,
    text: async () => JSON.stringify({ error: "merge conflict", code: "merge_conflict", merge_target: "设计评审" }),
  };
  apiCalls.length = 0;
  const okConflict = await T.submitTopicRename("stage", { rootId: "e10", fromTopic: "发版规划" }, "设计评审");
  assert.equal(okConflict, false, "409 merge_conflict must pause for confirmation");
  assert.equal(apiCalls[0].body.reject_merge, true, "first rename attempt must send reject_merge: true");
  assert.ok(T.getState().topicMergePending, "409 merge_conflict must render inline merge confirmation bar");

  // Esc while merge bar is open dismisses merge bar ONLY, keeping topic filter active
  const escMerge = doc.dispatchEvent({ type: "keydown", key: "Escape" });
  assert.equal(escMerge.defaultPrevented, true, "Esc must dismiss active merge bar");
  assert.equal(T.getState().topicMergePending, null, "merge bar must be dismissed");
  assert.equal(T.getState().activeThreadRoot, "e10", "topic filter must remain active after dismissing merge bar");

  // Actual clean rename
  apiCalls.length = 0;
  const okRename = await T.submitTopicRename("stage", { rootId: "e10", fromTopic: "发版规划" }, "v0.5.0 发版");
  assert.equal(okRename, true, "clean rename must succeed");
  assert.equal(activeSegTitle(), "v0.5.0 发版", "active segmented tab must update to renamed topic");

  // Close topic blocked by 409 active_work, then succeed on retry
  nextCloseError = {
    ok: false, status: 409,
    text: async () => JSON.stringify({ error: "active work", code: "active_work" }),
  };
  const closeBlocked = await T.toggleTopicClosed("v0.5.0 发版", true);
  assert.equal(closeBlocked, false, "409 active_work must keep topic open");
  assert.equal(tsbActClose.textContent, "结束话题", "close menu item must stay 结束话题 after 409");

  const closeOk = await T.toggleTopicClosed("v0.5.0 发版", true);
  assert.equal(closeOk, true, "close topic must succeed when idle");
  assert.equal(tsbActClose.textContent, "重新打开话题", "menu item must flip to reopen after closing");

  // ── D. Esc priority chain: menu -> Worker drawer -> topic filter ──
  T.openTsbMoreMenu();
  assert.equal(T.isTsbMoreOpen(), true, "#tsb-more-menu must open");
  doc.dispatchEvent({ type: "keydown", key: "Escape" });
  assert.equal(T.isTsbMoreOpen(), false, "1st Esc must close #tsb-more-menu");
  assert.equal(T.getState().activeThreadRoot, "e10", "topic filter must stay open after closing menu");

  // Open Worker drawer -> 3-column coexistence, Esc must NOT exit topic filter while Worker is open
  T.setWorkerOpen(true);
  assert.equal(T.getState().activeThreadRoot, "e10", "opening Worker drawer must keep center topic filter active");
  const escWhileWorker = doc.dispatchEvent({ type: "keydown", key: "Escape" });
  assert.equal(escWhileWorker.defaultPrevented, false, "topic-filter Esc handler must yield while Worker drawer is open");
  assert.equal(T.getState().activeThreadRoot, "e10", "topic filter must stay open until Worker drawer closes first");

  // Close Worker drawer -> next Esc exits topic filter & restores main stream
  T.setWorkerOpen(false);
  const escExit = doc.dispatchEvent({ type: "keydown", key: "Escape" });
  assert.equal(escExit.defaultPrevented, true, "Esc with no overlay/drawer must exit topic filter");
  st = T.getState();
  assert.equal(st.activeThreadRoot, null, "activeThreadRoot must clear on exit");
  assert.equal(st.hash, "#/collie", "hash must return to #/collie");
  assert.equal(topicCrumb.hidden, true, "#topic-crumb must hide on exit");
  assert.equal(superInput.placeholder, "告诉 Collie 你要做什么…", "placeholder must restore to default");
  assert.equal(superBody.scrollTop, 420, "main stream scrollTop must restore to snapshotted 420px");
  assert.ok(superThread.innerHTML.includes('<span class="re-topic">v0.5.0 发版</span><span class="re-snip">准备 v0.5.0 发布清单</span>'), "exiting topic filter back to main stream must restore leading topic name on quote tags");

  // ── E. Atomic pendingTopicSwitch (<150ms zero skeleton flash, >150ms minimalist 3-bar skeleton, race cancel, 8-topic LRU, 20-row tail window) ──
  // E0: Fast cold fetch (<150ms): resolves before 150ms timer fires -> ZERO skeleton ever mounted, cancels timer, commits with 180ms enter animation
  {
    let releaseFast = null;
    coldViewGate = new Promise((r) => { releaseFast = r; });
    pendingTimers.length = 0;
    apiCalls.length = 0;
    superThread.classList.remove("is-tf-enter", "is-tf-exit", "is-tf-swap", "is-tf-pending");
    T.enterTopicFilter("e5", "", "e6", { defaultBottom: true, fallbackTopic: "冷启动历史话题" });
    const fast150 = pendingTimers.find((t) => t.active && t.ms === 150);
    assert.ok(fast150, "cold topic fetch must arm 150ms skeleton delay timer");
    assert.equal(superThread.classList.contains("is-tf-pending"), false, "within 150ms window, must NOT add .is-tf-pending");
    assert.equal(superThread.querySelector(".tf-skel"), null, "within 150ms window, must NOT mount skeleton");
    releaseFast();
    await new Promise((r) => setImmediate(r));
    await new Promise((r) => setImmediate(r));
    assert.equal(fast150.active, false, "fast cold arrival (<150ms) must cancel 150ms skeleton timer");
    assert.equal(superThread.classList.contains("is-tf-pending"), false, "fast cold arrival must never enter .is-tf-pending");
    assert.equal(superThread.querySelector(".tf-skel"), null, "fast cold arrival must leave zero skeleton");
    assert.equal(T.getState().activeThreadRoot, "e5", "fast cold arrival must commit activeThreadRoot");
    assert.equal(superThread.classList.contains("is-tf-enter"), true, "fast cold arrival must play .is-tf-enter");
    T.exitTopicFilter({ immediate: true });
    T.clearTopicSliceLRU();
  }

  // E1: Slow cold fetch (>150ms): keeps activeThreadRoot untouched, SSE renders keep old view before 150ms, mounts 3-bar .thread-skel.tf-skel at 150ms, preserves scrollTop across clamping, commits atomically on resolve
  superBody.scrollTop = 420;
  let releaseCold = null;
  coldViewGate = new Promise((r) => { releaseCold = r; });
  pendingTimers.length = 0;
  apiCalls.length = 0;
  superThread.classList.remove("is-tf-enter", "is-tf-exit", "is-tf-swap", "is-tf-pending");
  T.enterTopicFilter("e5", "", "e6", { defaultBottom: true, fallbackTopic: "冷启动历史话题" });
  assert.equal(T.getState().activeThreadRoot, null, "atomic switch must NOT mutate activeThreadRoot before cold slice arrives");
  assert.equal(topicCrumb.hidden, true, "atomic switch must NOT reveal #topic-crumb before cold slice arrives");
  assert.equal(T.getState().tdLoadingRoot, false, "atomic switch must NOT flash blank loading state");
  assert.equal(superThread.classList.contains("is-tf-enter"), false, "within 150ms pending window, must NOT play premature enter transition");
  assert.equal(superThread.classList.contains("is-tf-pending"), false, "within 150ms pending window, must NOT show skeleton yet");
  assert.equal(superThread.querySelector(".tf-skel"), null, "within 150ms pending window, must NOT mount .tf-skel");
  // Simulate mid-flight SSE renderSuper before 150ms: must preserve old main stream content cleanly
  T.renderSuper({ force: true });
  assert.ok(superThread.innerHTML.includes("准备 v0.5.0 发布清单"), "SSE render during <150ms pendingTopicSwitch must keep previous view intact");
  const soft150 = pendingTimers.find((t) => t.active && t.ms === 150);
  assert.ok(soft150, "cold topic fetch must arm 150ms skeleton timer");
  soft150.fn();
  assert.equal(superThread.classList.contains("is-tf-pending"), true, "after 150ms pending timeout, must apply .is-tf-pending");
  const skelNode = superThread.querySelector(".tf-skel");
  assert.ok(skelNode && skelNode.classList.contains("thread-skel"), "after 150ms pending timeout, must mount .thread-skel.tf-skel inside #super-thread");
  assert.equal(skelNode.children.length, 3, "skeleton must render 3 alternating conversation turn groups");
  assert.deepEqual(
    skelNode.children.map((g) => g.children.map((b) => b.style.getPropertyValue("width"))),
    [["28%", "86%", "72%", "54%"], ["38%", "80%", "48%"], ["22%", "68%", "36%"]],
    "skeleton groups must match staggered 3-turn widths",
  );
  assert.equal(skelNode.children.every((g) => g.classList.contains("tf-skel-g") && g.children[0].classList.contains("user")), true, "each skeleton group must start with right-aligned user pill");
  assert.equal(skelNode.getAttribute("role"), "status", "skeleton must expose role=status");
  assert.equal(skelNode.getAttribute("aria-busy"), "true", "skeleton must expose aria-busy=true");
  assert.equal(T.getState().activeThreadRoot, null, "after 150ms pending timeout, activeThreadRoot must still remain unchanged");
  assert.equal(superThread.classList.contains("is-tf-enter"), false, "pending skeleton must NOT prematurely consume .is-tf-enter");
  // Simulate scroll clamping while old rows are display:none and mid-flight SSE renderSuper: skeleton must stay undisturbed
  superBody.scrollTop = 0;
  T.renderSuper({ force: true });
  assert.equal(superThread.querySelector(".tf-skel"), skelNode, "SSE render while skeleton is visible must NOT clobber .tf-skel");
  releaseCold();
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  assert.equal(superThread.classList.contains("is-tf-pending"), false, "arrival must clear .is-tf-pending immediately");
  assert.equal(superThread.querySelector(".tf-skel"), null, "arrival must unmount .tf-skel cleanly with zero residue");
  assert.equal(T.getState().activeThreadRoot, "e5", "arrival must atomically commit activeThreadRoot");
  assert.equal(T.getState().savedMainPos?.scrollTop, 420, "arrival must restore pre-skeleton scrollTop before snapshotting departure scroll position");
  assert.equal(topicCrumb.hidden, false, "arrival must atomically reveal #topic-crumb in same frame");
  assert.equal(superThread.classList.contains("is-tf-enter"), true, "atomic arrival must play single .is-tf-enter transition");
  assert.ok(pendingTimers.some((t) => t.active && t.ms === 220), "atomic arrival must arm 220ms (180 + 40) cleanup timer");
  assert.ok(superThread.innerHTML.includes("冷话题回复内容"), "cold slice must render cleanly on atomic commit");
  assert.equal(apiCalls.filter((c) => c.url.startsWith("/api/super/topics/view")).length, 1, "first cold open must fetch once");

  // E1b: Exit & revisit hits 8-topic frontend LRU cache with 0 network latency & 0 skeleton
  T.exitTopicFilter();
  assert.equal(T.getState().tdEntriesLen, 0, "exiting topic filter must clear active tdEntries buffer");
  assert.ok(T.getState().lruSize >= 1, "exiting loaded cold topic must keep it in frontend LRU cache");
  apiCalls.length = 0;
  superThread.classList.remove("is-tf-enter", "is-tf-pending");
  T.enterTopicFilter("e5", "", "e6", { defaultBottom: true, fallbackTopic: "冷启动历史话题" });
  assert.equal(T.getState().activeThreadRoot, "e5", "LRU cache hit must commit synchronously with 0ms delay");
  assert.equal(superThread.querySelector(".tf-skel"), null, "LRU cache hit must never mount skeleton");
  assert.equal(apiCalls.filter((c) => c.url.startsWith("/api/super/topics/view")).length, 0, "LRU cache hit must issue 0 network fetches");
  assert.ok(superThread.innerHTML.includes("冷话题回复内容"), "LRU cache hit must render cached slice immediately");
  T.exitTopicFilter();

  // E1c: Race cancellation mid-skeleton: switching to another topic or parking Collie leaves ZERO residual skeleton and ignores stale resolution
  {
    T.clearTopicSliceLRU();
    superBody.scrollTop = 310;
    let releaseStale = null;
    coldViewGate = new Promise((r) => { releaseStale = r; });
    pendingTimers.length = 0;
    T.enterTopicFilter("e5", "", "e6", { defaultBottom: true, fallbackTopic: "冷启动历史话题" });
    const stale150 = pendingTimers.find((t) => t.active && t.ms === 150);
    assert.ok(stale150, "race test: must arm 150ms skeleton timer");
    stale150.fn();
    assert.ok(superThread.querySelector(".tf-skel"), "race test: skeleton mounted past 150ms");
    superBody.scrollTop = 0;
    // User rapidly switches to cached topic e10 while e5 cold fetch is still in flight
    T.enterTopicFilter("e10", "", "e13", { defaultBottom: true });
    assert.equal(superThread.classList.contains("is-tf-pending"), false, "race switch must immediately clear .is-tf-pending");
    assert.equal(superThread.querySelector(".tf-skel"), null, "race switch must immediately remove .tf-skel");
    assert.equal(T.getState().activeThreadRoot, "e10", "race switch must commit new target e10");
    assert.equal(T.getState().savedMainPos?.scrollTop, 310, "race switch must restore pre-skeleton scrollTop before saving departure pos");
    // Late stale e5 response resolves: must be dropped with zero hijack and zero skeleton
    releaseStale();
    await new Promise((r) => setImmediate(r));
    await new Promise((r) => setImmediate(r));
    assert.equal(T.getState().activeThreadRoot, "e10", "stale cold response must NOT hijack active topic e10");
    assert.equal(superThread.querySelector(".tf-skel"), null, "stale cold response must leave zero skeleton");
    assert.equal(superThread.classList.contains("is-tf-pending"), false, "stale cold response must keep .is-tf-pending cleared");
    T.exitTopicFilter({ immediate: true });

    // Parking Collie view while skeleton is visible cancels in-flight switch and removes skeleton cleanly
    T.clearTopicSliceLRU();
    let releaseParked = null;
    coldViewGate = new Promise((r) => { releaseParked = r; });
    pendingTimers.length = 0;
    T.enterTopicFilter("e5", "", "e6", { defaultBottom: true, fallbackTopic: "冷启动历史话题" });
    const park150 = pendingTimers.find((t) => t.active && t.ms === 150);
    park150.fn();
    assert.ok(superThread.querySelector(".tf-skel"), "park test: skeleton mounted");
    T.setCollieParked(true);
    assert.equal(superThread.classList.contains("is-tf-pending"), false, "setCollieParked(true) must clear .is-tf-pending");
    assert.equal(superThread.querySelector(".tf-skel"), null, "setCollieParked(true) must remove .tf-skel");
    releaseParked();
    await new Promise((r) => setImmediate(r));
    await new Promise((r) => setImmediate(r));
    assert.equal(T.getState().activeThreadRoot, null, "park-canceled cold fetch must NOT commit after parking");
    assert.equal(superThread.querySelector(".tf-skel"), null, "park-canceled cold fetch must leave zero skeleton");
    T.setCollieParked(false);
  }

  // E2: Reduced-motion guard skips GPU transition classes completely (enter, swap, exit)
  mockReducedMotion = true;
  superThread.classList.remove("is-tf-enter", "is-tf-exit", "is-tf-swap");
  T.enterTopicFilter("e10", "", "e13", { defaultBottom: true });
  assert.equal(superThread.classList.contains("is-tf-enter"), false, "prefers-reduced-motion: reduce must skip .is-tf-enter");
  T.enterTopicFilter("e20", "", "e21", { defaultBottom: true });
  assert.equal(superThread.classList.contains("is-tf-swap"), false, "prefers-reduced-motion: reduce must skip .is-tf-swap");
  T.exitTopicFilter();
  assert.equal(superThread.classList.contains("is-tf-exit"), false, "prefers-reduced-motion: reduce must skip .is-tf-exit");
  mockReducedMotion = false;

  // E3: Cold topic openTopicByTitle isolation (clear LRU first to exercise cold path)
  T.clearTopicSliceLRU();
  apiCalls.length = 0;
  await T.openTopicByTitle("冷启动历史话题");
  st = T.getState();
  assert.equal(st.activeThreadRoot, "e5", "cold topic must open by fetched root_id e5");
  assert.equal(st.olderLen, 1, "cold topic slice must NOT mutate main stream older[]");
  assert.equal(st.supEarlier, true, "cold topic slice must NOT clobber sup.earlier");
  assert.ok(superThread.innerHTML.includes("冷话题回复内容"), "cold topic slice entries must render in #super-thread");
  assert.ok(apiCalls.some((c) => c.url.startsWith("/api/super/topics/view?topic=")), "cold topic must fetch /api/super/topics/view");
  T.exitTopicFilter();

  // E4: Long topic (45 messages) mounts only tail 20 rows on first frame, then prepends 20 on scroll-up from memory slice
  apiCalls.length = 0;
  T.enterTopicFilter("e500", "", "e544", { defaultBottom: true, fallbackTopic: "超长对话话题" });
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  assert.equal(T.getState().activeThreadRoot, "e500", "long topic must commit atomically");
  assert.equal(T.getState().topicHiddenHead, 25, "45-message long topic must initially defer first 25 entries and mount tail 20");
  assert.ok(superThread.innerHTML.includes("长话题消息 #44"), "tail 20 mount must include newest message #44");
  assert.ok(superThread.innerHTML.includes("长话题消息 #25"), "tail 20 mount must include boundary message #25");
  assert.ok(!superThread.innerHTML.includes("长话题消息 #0"), "tail 20 mount must defer oldest message #0 in memory");
  const viewsBeforeReveal = apiCalls.filter((c) => c.url.startsWith("/api/super/topics/view")).length;
  const revealed = T.maybeAutoLoadTopicPage({ direction: "before", st: 0, sh: 1600, ch: 600, ignoreCooldown: true });
  assert.equal(revealed, true, "scrolling to top must reveal deferred memory slice");
  assert.equal(T.getState().topicHiddenHead, 5, "first upward reveal must step hidden head from 25 down to 5");
  assert.ok(superThread.innerHTML.includes("长话题消息 #5"), "first upward reveal must mount message #5");
  assert.ok(!superThread.innerHTML.includes("is-earlier-entering"), "silent in-memory reveal must not fade prepended rows from opacity 0");
  assert.equal(apiCalls.filter((c) => c.url.startsWith("/api/super/topics/view")).length, viewsBeforeReveal, "revealing memory slice must make 0 extra network requests");
  T.exitTopicFilter();

  // E5: Non-programmatic scroll away from bottom & PageUp clear 4000ms forceBottomUntil
  T.ScrollController.armBottomStick({ forceMs: 4000 });
  assert.equal(T.getState().forceBottomActive, true, "forceBottom must be armed");
  superBody.scrollTop = 200;
  superBody.dispatchEvent({ type: "scroll" });
  assert.equal(T.getState().forceBottomActive, false, "non-programmatic scroll away from bottom must clear 4000ms forceBottomUntil");
  assert.equal(T.getState().stickyBottom, false, "non-programmatic scroll away from bottom must clear stickyBottom");
  T.ScrollController.armBottomStick({ forceMs: 4000 });
  doc.dispatchEvent({ type: "keydown", key: "PageUp" });
  assert.equal(T.getState().forceBottomActive, false, "PageUp key must release 4000ms forceBottomUntil");

  // E6: P2 fileTries routes paths matching online remote machine home prefix before local hub
  T.setMachines([
    { id: "hub-box", local: true, online: true, home: "/home/dev" },
    { id: "laptop", local: false, online: true, home: "/Users/alice" },
    { id: "offline-box", local: false, online: false, home: "/Users/bob" },
  ]);
  const remoteTries = T.fileTries(null, "/Users/alice/work/script.py");
  assert.equal(remoteTries[0], "laptop", "path under online remote machine home must try remote machine first");
  assert.ok(remoteTries.includes(""), "local hub remains as fallback after matched remote machine");
  const localTries = T.fileTries(null, "/home/dev/work/app.go");
  assert.equal(localTries[0], "", "path under local hub home must try local hub first");
  const offlineTries = T.fileTries(null, "/Users/bob/work/old.py");
  assert.equal(offlineTries[0], "", "offline machine home must not hijack routing");
  const explicitTries = T.fileTries("laptop", "/home/dev/work/app.go");
  assert.equal(explicitTries[0], "laptop", "explicit preferMachine override must still win");

  // E7: P2 theme switch unpark debounces by 400ms across rapid toggles
  pendingTimers.length = 0;
  const dummyRow = makeEl("", "DIV");
  dummyRow.classList.add("is-layout-parked");
  T.seedParkedRow(dummyRow);
  T.themeSwitchUnpark(superBody);
  const debounce1 = pendingTimers.find((t) => t.active && t.ms === 400);
  assert.ok(debounce1, "themeSwitchUnpark must arm 400ms debounce timer");
  T.themeSwitchUnpark(superBody);
  assert.equal(debounce1.active, false, "rapid second theme switch must cancel previous 400ms unpark timer");
  const debounce2 = pendingTimers.filter((t) => t.active && t.ms === 400);
  assert.equal(debounce2.length, 1, "rapid second theme switch must keep exactly one fresh 400ms debounce timer");

  // Clicking bare #/collie route exits topic filter cleanly
  T.enterTopicFilter("e10", "", "e13", { defaultBottom: true });
  loc.hash = "#/collie";
  T.route();
  assert.equal(T.getState().activeThreadRoot, null, "routing to bare #/collie must exit topic filter");
  assert.equal(T.getState().tdEntriesLen, 0, "exiting topic filter must clear cold tdEntries buffer");

  // ── E8. Real async rAF queue: Frame-0 sync on first/different transition, double-rAF replay on consecutive is-tf-swap & zero .is-tf-prep lockup ──
  {
    const prevRAF = sandbox.requestAnimationFrame;
    const prevCAF = sandbox.cancelAnimationFrame;
    let rafSeq = 0;
    const rafQueue = new Map();
    const canceledRafs = [];
    sandbox.requestAnimationFrame = (fn) => {
      const id = ++rafSeq;
      rafQueue.set(id, fn);
      return id;
    };
    sandbox.cancelAnimationFrame = (id) => {
      if (rafQueue.delete(id)) canceledRafs.push(id);
    };
    const flushOneFrame = () => {
      const batch = [...rafQueue.entries()];
      rafQueue.clear();
      for (const [, fn] of batch) fn(performance.now());
      return batch.length;
    };

    const gmProbe = makeEl("div", "gm-replay-probe");
    try {
      T.cancelTfAnim(superThread);
      T.gmIn(gmProbe, "");
      pendingTimers.length = 0;
      rafQueue.clear();

      // 1) Main -> e10 (!hadSame): Frame-0 synchronous .is-tf-enter without .is-tf-prep
      T.enterTopicFilter("e10", "", "e13", { defaultBottom: true });
      assert.equal(superThread.classList.contains("is-tf-enter"), true, "async rAF: first enter must add .is-tf-enter synchronously on Frame 0");
      assert.equal(superThread.classList.contains("is-tf-prep"), false, "async rAF: first enter must not enter .is-tf-prep");

      // 2) e10 -> e20 (is-tf-enter -> is-tf-swap, !hadSame): Frame-0 synchronous .is-tf-swap & gmIn first add
      T.enterTopicFilter("e20", "", "e21", { defaultBottom: true });
      T.gmIn(gmProbe, "is-gm-in", 1, 180);
      assert.equal(superThread.classList.contains("is-tf-enter"), false, "async rAF: switching to swap must clear .is-tf-enter");
      assert.equal(superThread.classList.contains("is-tf-swap"), true, "async rAF: first swap must add .is-tf-swap synchronously on Frame 0");
      assert.equal(superThread.classList.contains("is-tf-prep"), false, "async rAF: first swap must not enter .is-tf-prep");
      assert.equal(gmProbe.classList.contains("is-gm-in"), true, "async rAF: first gmIn must add .is-gm-in synchronously on Frame 0");

      // 3) Consecutive e20 -> e30 (is-tf-swap -> is-tf-swap, hadSame): .is-tf-prep + double rAF crosses Frame 0 Style Recalc then replays
      rafQueue.clear();
      pendingTimers.length = 0;
      T.enterTopicFilter("e30", "", "e30", { defaultBottom: true });
      T.gmIn(gmProbe, "is-gm-in", 1, 180);
      assert.equal(superThread.classList.contains("is-tf-swap"), false, "consecutive is-tf-swap Frame 0 must unload previous .is-tf-swap");
      assert.equal(superThread.classList.contains("is-tf-prep"), true, "consecutive is-tf-swap Frame 0 must stage .is-tf-prep");
      assert.equal(superThread.dataset.tf, "is-tf-swap", "consecutive is-tf-swap Frame 0 must set data-tf=is-tf-swap");
      assert.equal(gmProbe.classList.contains("is-gm-in"), false, "consecutive gmIn same-class replay Frame 0 must unload previous .is-gm-in");

      // Hop 1 (end of Frame 0 before Style Recalc): must stay in .is-tf-prep and queue Hop 2
      assert.ok(flushOneFrame() > 0, "consecutive is-tf-swap must queue Hop 1 rAF");
      assert.equal(superThread.classList.contains("is-tf-prep"), true, "after Hop 1 rAF, #super-thread must remain in .is-tf-prep across Style Recalc");
      assert.equal(superThread.dataset.tf, "is-tf-swap", "after Hop 1 rAF, data-tf must remain is-tf-swap");
      assert.equal(superThread.classList.contains("is-tf-swap"), false, "after Hop 1 rAF, .is-tf-swap must not re-add in the same frame");
      assert.equal(gmProbe.classList.contains("is-gm-in"), false, "after Hop 1 rAF, gmIn same-class replay must wait for Hop 2 across Style Recalc");

      // Hop 2 (Frame 1): unmounts .is-tf-prep, truly replays .is-tf-swap, arms dur+40 cleanup timer
      assert.ok(flushOneFrame() > 0, "consecutive is-tf-swap must queue Hop 2 rAF");
      assert.equal(superThread.classList.contains("is-tf-prep"), false, "after Hop 2 rAF, #super-thread must exit .is-tf-prep cleanly");
      assert.equal(superThread.dataset.tf, undefined, "after Hop 2 rAF, data-tf must be deleted");
      assert.equal(superThread.classList.contains("is-tf-swap"), true, "after Hop 2 rAF, #super-thread must replay .is-tf-swap");
      assert.equal(gmProbe.classList.contains("is-gm-in"), true, "after Hop 2 rAF, gmIn same-class replay must replay .is-gm-in");
      const swapClean = pendingTimers.find((t) => t.active && t.ms === 220);
      assert.ok(swapClean, "playTfAnim cleanup buffer must be dur + 40 (180 + 40 = 220ms)");

      // 4) Rapid interruption between Hop 1 and Hop 2 cancels Hop 2 rAF cleanly and still replays without getting stuck in .is-tf-prep
      rafQueue.clear();
      canceledRafs.length = 0;
      T.enterTopicFilter("e10", "", "e13", { defaultBottom: true });
      assert.equal(superThread.classList.contains("is-tf-prep"), true, "rapid switch #1 enters .is-tf-prep");
      flushOneFrame(); // Hop 1 -> queues Hop 2
      assert.equal(superThread.classList.contains("is-tf-prep"), true, "rapid switch #1 still in .is-tf-prep after Hop 1");
      T.enterTopicFilter("e20", "", "e21", { defaultBottom: true }); // interrupts before Hop 2
      assert.ok(canceledRafs.length > 0, "interrupting between Hop 1 and Hop 2 must cancel pending Hop 2 rAF");
      assert.equal(superThread.classList.contains("is-tf-prep"), true, "interrupted consecutive swap stays safely in .is-tf-prep");
      flushOneFrame(); // new Hop 1
      assert.equal(superThread.classList.contains("is-tf-prep"), true, "new Hop 1 holds .is-tf-prep across Style Recalc");
      assert.equal(superThread.classList.contains("is-tf-swap"), false, "new Hop 1 does not prematurely add .is-tf-swap");
      flushOneFrame(); // new Hop 2
      assert.equal(superThread.classList.contains("is-tf-prep"), false, "new Hop 2 clears .is-tf-prep without sticking");
      assert.equal(superThread.dataset.tf, undefined, "new Hop 2 deletes data-tf");
      assert.equal(superThread.classList.contains("is-tf-swap"), true, "new Hop 2 replays .is-tf-swap cleanly");

      // 5) setCollieParked(true) mid-double-rAF cancels pending rAF & clears .is-tf-prep immediately
      rafQueue.clear();
      canceledRafs.length = 0;
      T.enterTopicFilter("e30", "", "e30", { defaultBottom: true });
      assert.equal(superThread.classList.contains("is-tf-prep"), true, "pre-park consecutive swap enters .is-tf-prep");
      flushOneFrame(); // Hop 1 -> Hop 2 pending
      T.setCollieParked(true);
      assert.equal(superThread.classList.contains("is-tf-prep"), false, "setCollieParked(true) must immediately clear .is-tf-prep");
      assert.equal(superThread.classList.contains("is-tf-swap"), false, "setCollieParked(true) must immediately clear .is-tf-swap");
      assert.equal(superThread.dataset.tf, undefined, "setCollieParked(true) must immediately delete data-tf");
      assert.ok(canceledRafs.length > 0, "setCollieParked(true) must cancel pending Hop 2 rAF");
      flushOneFrame();
      flushOneFrame();
      assert.equal(superThread.classList.contains("is-tf-prep"), false, "stale rAF after setCollieParked(true) must never restore .is-tf-prep");
      assert.equal(superThread.classList.contains("is-tf-swap"), false, "stale rAF after setCollieParked(true) must never restore .is-tf-swap");
      T.setCollieParked(false);

      // 6) gmLive() flipping false between Hop 1 and Hop 2 cleans up .is-tf-prep instead of sticking
      T.enterTopicFilter("e10", "", "e13", { defaultBottom: true });
      assert.equal(superThread.classList.contains("is-tf-swap"), true, "post-unpark fresh swap starts synchronously");
      rafQueue.clear();
      T.enterTopicFilter("e20", "", "e21", { defaultBottom: true });
      T.gmIn(gmProbe, "is-gm-in", 1, 180);
      assert.equal(superThread.classList.contains("is-tf-prep"), true, "consecutive swap stages .is-tf-prep");
      flushOneFrame(); // Hop 1 -> Hop 2 queued
      mockReducedMotion = true;
      flushOneFrame(); // Hop 2 re-checks gmLive()
      assert.equal(superThread.classList.contains("is-tf-prep"), false, "reduced motion before Hop 2 must clear .is-tf-prep cleanly");
      assert.equal(superThread.dataset.tf, undefined, "reduced motion before Hop 2 must delete data-tf");
      assert.equal(superThread.classList.contains("is-tf-swap"), false, "reduced motion before Hop 2 must not add .is-tf-swap");
      assert.equal(gmProbe.classList.contains("is-gm-in"), false, "reduced motion before Hop 2 must prevent gmIn from adding .is-gm-in");
      mockReducedMotion = false;

      // 7) Cleanup timer (dur + 40 = 220ms) removes .is-tf-swap cleanly
      pendingTimers.length = 0;
      T.enterTopicFilter("e30", "", "e30", { defaultBottom: true });
      assert.equal(superThread.classList.contains("is-tf-swap"), true, "fresh swap after reduced-motion recovery starts synchronously");
      const finalClean = pendingTimers.find((t) => t.active && t.ms === 220);
      assert.ok(finalClean, "fresh swap must arm 220ms (dur + 40) cleanup timer");
      finalClean.fn();
      assert.equal(superThread.classList.contains("is-tf-swap"), false, "cleanup timer must clear .is-tf-swap");
      T.exitTopicFilter({ immediate: true });
    } finally {
      sandbox.requestAnimationFrame = prevRAF;
      sandbox.cancelAnimationFrame = prevCAF;
    }
  }
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`
	out, err := runNodeScript(t, ".", script, appJSPath)
	if err != nil {
		t.Fatalf("topic stage filter runtime test failed: %v\n%s", err, string(out))
	}
}
