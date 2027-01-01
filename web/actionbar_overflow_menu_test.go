package web

import (
	"os"
	"path/filepath"
	"testing"
)

// TestActionBarFiveKeysAndOverflowMenu covers the streamlined 5-key + ···
// overflow message action bar (#t90440) and human-message reply follow-up
// (#t90442 / #t90450):
//   - Removal of bottom .focus-btn on both Collie and human messages (and ICON_TOPIC)
//   - Preservation of top topic/quote capsules (.re[data-open-thread]) for focusing
//   - Exact Collie 5-key + ··· order & optional button compatibility + 2-line ICON_COMMENT
//   - Exact human action bar order (timestamp · copy · pin · reply · ···)
//   - Clicking human message .re-btn opens quote-reply draft carrying the message's topic
//   - ··· overflow menu items (Collie: share + red delete; human: red delete only)
//   - Delete permission gating (demo / non-main thread / unsaved local id)
//   - Close & accessibility contracts (same-button toggle, outside pointerdown, Esc + focus restore, ArrowDown, scroll, deletion reconcile)
func TestActionBarFiveKeysAndOverflowMenu(t *testing.T) {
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
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const appSrc = fs.readFileSync(process.argv[1], "utf8");
const cssSrc = fs.readFileSync(process.argv[2], "utf8");
const htmlSrc = fs.readFileSync(path.join(process.cwd(), "index.html"), "utf8");
const i18nSrc = fs.readFileSync(path.join(process.cwd(), "i18n.js"), "utf8");
const cacheSrc = fs.readFileSync(path.join(process.cwd(), "cache.js"), "utf8");

// ─── 1. Static HTML / CSS / i18n / JS contracts ───
assert.equal(htmlSrc.includes('id="msg-more-menu"'), true, "index.html hosts single shared #msg-more-menu popover");
assert.equal(htmlSrc.includes('popover="auto" role="menu"'), true, "#msg-more-menu declares native popover=auto and role=menu");
assert.equal(i18nSrc.includes('"collie.reply": "回复"') && i18nSrc.includes('"collie.reply": "Reply"'), true, "i18n defines zh/en collie.reply label");
assert.equal(/\bICON_TOPIC\b/.test(appSrc), false, "unused ICON_TOPIC constant removed from app.js");
assert.equal(appSrc.includes("focusActBtn"), false, "retired focusActBtn removed from app.js");
assert.equal(appSrc.includes("M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"), true, "ICON_COMMENT uses clean integer-grid hollow speech bubble");
assert.equal(appSrc.includes("M8 8.4h8.5M8 12h5.5"), false, "ICON_COMMENT removes inner horizontal lines");
assert.equal(appSrc.includes('<polyline points="9 14 4 9 9 4"/><path d="M20 20v-7a4 4 0 0 0-4-4H4"/>'), true, "ICON_REPLY uses clean integer-grid bent reply arrow");
assert.equal(cssSrc.includes(".msg-acts button.focus-btn"), false, "retired .focus-btn CSS removed");
assert.equal(cssSrc.includes(".msg-acts button.msg-more-btn svg { fill: currentColor; stroke: none; }"), true, "··· trigger SVG renders crisp filled dots");
assert.equal(cssSrc.includes('.msg-acts button.msg-more-btn[aria-expanded="true"]'), true, "CSS styles expanded ··· trigger");
assert.equal(cssSrc.includes(".msg-acts.is-menu-open"), true, "CSS keeps action bar visible and elevated while overflow menu is open");
assert.equal(cssSrc.includes(".tsb-more-item.is-danger { color: var(--danger-fg); }"), true, "danger menu item uses --danger-fg");
assert.equal(cssSrc.includes(".tsb-more-item.is-danger:is(:hover, :focus-visible) { background: var(--danger-tint); color: var(--danger-fg); }"), true, "danger menu item hover/focus uses --danger-tint");

// ─── 2. Exact markup order, refined comment icon, compatibility & permission gating ───
{
  const extract = (startMarker, endMarker) => {
    const s = appSrc.indexOf(startMarker);
    assert.ok(s >= 0, "found " + startMarker);
    const e = appSrc.indexOf(endMarker, s);
    assert.ok(e > s, "found " + endMarker);
    return appSrc.slice(s, e);
  };
  const moreSrc = extract("function canDeleteChatEntry(", "function chatDeleteError(");
  const actsSrc = extract("const ICON_COMMENT =", "function copyTextSync(");
  const sandbox = {
    globalThis: {},
    esc: (v) => String(v ?? ""),
    tx: (k, fb) => ({
      "common.copy": "复制",
      "common.more": "更多",
      "collie.comment": "评论",
      "collie.reply": "回复",
      "collie.pin": "收藏",
      "collie.unpin": "取消收藏",
    }[k] || fb || k),
    sepTime: () => "15:20",
    ICON_COPY: "<svg class=\"ic-copy\"></svg>",
    ICON_COPY_OK: "<svg class=\"ic-ok\"></svg>",
    pinActBtn: (id, on) => "<button type=\"button\" class=\"pin-btn" + (on ? " on" : "") + "\" data-pin=\"" + id + "\"></button>",
    clapActBtn: (id, n) => "<button type=\"button\" class=\"clap-btn\" data-clap=\"" + id + "\" data-claps=\"" + n + "\"></button>",
    downvoteActBtn: (id) => "<button type=\"button\" class=\"downvote-btn\" data-downvote=\"" + id + "\"></button>",
    downvoteNoteBtn: (id, show) => "<button type=\"button\" class=\"dv-note-btn\" data-dv-note=\"" + id + "\"" + (show ? "" : " hidden") + "></button>",
    renderCopyOpenBtnHtml: (id) => "<button type=\"button\" class=\"copy-open-btn\" data-copy-open=\"" + id + "\"></button>",
    renderGroundingHintBtnHtml: (e) => "<button type=\"button\" class=\"grounding-btn\" data-grounding-verify=\"" + e.id + "\"></button>",
  };
  sandbox.globalThis = sandbox;
  const F = vm.runInNewContext(moreSrc + "\n" + actsSrc + "\n;({ canDeleteChatEntry, msgMoreActBtn, ICON_COMMENT, ICON_REPLY, msgActs, mineActs });", sandbox);

  assert.equal(F.ICON_COMMENT.includes("M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"), true, "comment icon uses clean integer-grid hollow speech bubble contour");
  assert.equal(F.ICON_COMMENT.includes("M8 8.4h8.5M8 12h5.5"), false, "comment icon removes inner horizontal text lines");
  assert.equal(F.ICON_REPLY.includes('<polyline points="9 14 4 9 9 4"/><path d="M20 20v-7a4 4 0 0 0-4-4H4"/>'), true, "reply icon uses clean integer-grid bent arrow");

  // 2a) Collie default 5-key + ··· order: clap · downvote [dv-note] | copy · pin · comment · ··· · timestamp
  const cHtml = F.msgActs({ id: "e10", role: "collie", text: "你好" }, 1765105200000, false, "e1", 0, null, false, false, false, null);
  assert.equal(cHtml.includes("ic-comment"), true, "Collie msgActs without inline comment support (cmt=null) still uses unified ICON_COMMENT bubble");
  assert.equal(cHtml.includes("ic-reply"), false, "Collie msgActs never renders bent ic-reply arrow");
  assert.equal(cHtml.includes('title="回复" aria-label="回复"'), true, "Collie msgActs without inline comment keeps 回复 label");
  assert.equal(/class="re-btn"[^>]*aria-expanded=/.test(cHtml), false, "Collie msgActs without inline comment omits aria-expanded on .re-btn");
  const cInlineHtml = F.msgActs({ id: "e10", role: "collie", text: "你好" }, 1765105200000, false, "e1", 0, null, false, false, false, { open: false, hasDraft: false });
  assert.equal(cInlineHtml.includes("ic-comment"), true, "Collie msgActs with inline comment support uses ICON_COMMENT");
  assert.equal(cInlineHtml.includes('title="评论" aria-label="评论"'), true, "Collie msgActs with inline comment uses 评论 label");
  sandbox.narrow = () => true;
  const cNarrowHtml = F.msgActs({ id: "e10", role: "collie", text: "你好" }, 1765105200000, false, "e1", 0, null, false, false, false, { open: false, hasDraft: false });
  assert.equal(cNarrowHtml.includes("ic-comment"), true, "Collie msgActs on mobile narrow viewport keeps unified ICON_COMMENT bubble");
  assert.equal(cNarrowHtml.includes("ic-reply"), false, "Collie msgActs on mobile narrow viewport never falls back to ic-reply arrow");
  assert.equal(cNarrowHtml.includes('title="回复" aria-label="回复"'), true, "Collie msgActs on mobile narrow viewport keeps 回复 label for composer quote flow");
  assert.equal(/class="re-btn"[^>]*aria-expanded=/.test(cNarrowHtml), false, "Collie msgActs on mobile narrow viewport omits aria-expanded on .re-btn");
  delete sandbox.narrow;
  assert.equal(cHtml.includes("focus-btn"), false, "Collie msgActs must NOT render .focus-btn");
  assert.equal(cHtml.includes("share-btn"), false, "Collie msgActs must NOT render inline .share-btn");
  assert.equal(cHtml.includes("delete-chat-btn"), false, "Collie msgActs must NOT render inline .delete-chat-btn");
  const cTokens = ['class="clap-btn"', 'class="downvote-btn"', 'class="dv-note-btn"', 'class="act-sep"', 'class="copy-btn"', 'class="pin-btn"', 'class="re-btn"', 'class="msg-more-btn"', 'class="t"'];
  let prevIdx = -1;
  for (const tok of cTokens) {
    const idx = cHtml.indexOf(tok);
    assert.ok(idx > prevIdx, "Collie action bar token in exact order: " + tok);
    prevIdx = idx;
  }

  // 2b) Collie compatibility with optional grounding / copy-open / dv-note / timestamp
  const cFull = F.msgActs({ id: "e11", role: "collie", text: "已查" }, 1765105200000, true, "e1", 2, { url: "https://example.com" }, true, true, true, null);
  assert.ok(cFull.indexOf("grounding-btn") < cFull.indexOf("copy-open-btn"), "grounding precedes copy-open");
  assert.ok(cFull.indexOf("copy-open-btn") < cFull.indexOf("clap-btn"), "copy-open precedes clap-btn");
  assert.ok(cFull.indexOf("downvote-btn") < cFull.indexOf("dv-note-btn") && cFull.indexOf("dv-note-btn") < cFull.indexOf("act-sep"), "dv-note stays between downvote and act-sep so it never pushes ···");
  assert.ok(cFull.indexOf("act-sep") < cFull.indexOf("copy-btn") && cFull.indexOf("re-btn") < cFull.indexOf("msg-more-btn"), "act-sep separates feedback group from tool group + ···");

  // 2c) Human message order: timestamp · copy · pin · reply · ···
  const uHtml = F.mineActs({ id: "e12", role: "user", text: "补一句" }, 1765105200000, false);
  assert.equal(uHtml.includes("focus-btn"), false, "human mineActs must NOT render .focus-btn");
  assert.equal(uHtml.includes("delete-chat-btn"), false, "human mineActs must NOT render inline .delete-chat-btn");
  assert.equal(uHtml.includes("share-btn"), false, "human mineActs must NOT render .share-btn");
  assert.equal(uHtml.includes('title="回复" aria-label="回复"'), true, "human reply button uses 回复 label");
  assert.equal(uHtml.includes("ic-reply"), true, "human reply button uses ICON_REPLY arrow");
  assert.equal(uHtml.includes('aria-expanded="false"'), true, "only ··· trigger carries aria-expanded=false on human row");
  const uTokens = ['class="t"', 'class="copy-btn"', 'class="pin-btn"', 'class="re-btn"', 'class="msg-more-btn"'];
  prevIdx = -1;
  for (const tok of uTokens) {
    const idx = uHtml.indexOf(tok);
    assert.ok(idx > prevIdx, "human action bar token in exact order: " + tok);
    prevIdx = idx;
  }

  // 2d) Permission gating: non-deletable human entries omit ···; Collie entries still render ··· (for share)
  assert.equal(F.mineActs({ id: "local-1", role: "user", text: "sending" }, 0, false).includes("msg-more-btn"), false, "unsaved local user entry omits ···");
  assert.equal(F.mineActs({ id: "e13", role: "user", thread: "peer:alice", text: "dm" }, 0, false).includes("msg-more-btn"), false, "non-main thread user entry omits ···");
  assert.equal(F.msgActs({ id: "e14", role: "collie", thread: "peer:alice", text: "dm" }, 0, false).includes("msg-more-btn"), true, "non-main Collie entry keeps ··· for share");
  sandbox.__collieDemo = true;
  assert.equal(F.canDeleteChatEntry({ id: "e12", role: "user" }), false, "demo mode disables chat deletion");
  assert.equal(F.mineActs({ id: "e12", role: "user", text: "demo" }, 0, false).includes("msg-more-btn"), false, "demo mode omits ··· on human messages");
  assert.equal(F.msgActs({ id: "e10", role: "collie", text: "demo" }, 0, false).includes("msg-more-btn"), true, "demo mode keeps ··· on Collie messages for share");
  sandbox.__collieDemo = false;
}

// ─── 3. Full runtime behavioral test in VM (top capsule focus, human reply, ··· menu open/act/close) ───
{
  const docListeners = [];
  const winListeners = [];
  const elById = new Map();
  let focusedEl = null;
  let shareOpenedIds = [];
  let deleteConfirmIds = [];
  let fetchCalls = [];
  let nowMs = 1_765_105_200_000;

  function decodeAttr(s) {
    return String(s || "").replace(/&quot;/g, '"').replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&amp;/g, "&");
  }
  function makeStyle() {
    const m = new Map();
    return new Proxy({
      setProperty(k, v) { m.set(k, String(v)); },
      removeProperty(k) { m.delete(k); },
      getPropertyValue(k) { return m.get(k) || ""; },
      _map: m,
    }, {
      get(t, p) { return p in t ? t[p] : (m.get(String(p)) || ""); },
      set(t, p, v) { m.set(String(p), String(v)); return true; },
    });
  }
  function makeEl(tag = "div", id = "") {
    const attrs = new Map();
    const listeners = [];
    const cls = new Set();
    let _popoverOpen = false;
    let _text = "";
    const el = {
      nodeType: 1,
      tagName: String(tag).toUpperCase(),
      id,
      hidden: false,
      disabled: false,
      value: "",
      parentNode: null,
      get parentElement() { return this.parentNode; },
      children: [],
      get childNodes() { return this.children; },
      get firstChild() { return this.children[0] || null; },
      get firstElementChild() { return this.children[0] || null; },
      get lastElementChild() { return this.children[this.children.length - 1] || null; },
      get nextElementSibling() {
        if (!this.parentNode) return null;
        const i = this.parentNode.children.indexOf(this);
        return i >= 0 ? (this.parentNode.children[i + 1] || null) : null;
      },
      get nextSibling() { return this.nextElementSibling; },
      get isConnected() { return this.parentNode !== null || this === doc.body || this.id === "msg-more-menu" || this.id === "super-thread"; },
      style: makeStyle(),
      dataset: new Proxy({}, {
        get(_, k) {
          const a = "data-" + String(k).replace(/[A-Z]/g, (c) => "-" + c.toLowerCase());
          return attrs.has(a) ? attrs.get(a) : undefined;
        },
        set(_, k, v) {
          const a = "data-" + String(k).replace(/[A-Z]/g, (c) => "-" + c.toLowerCase());
          attrs.set(a, String(v));
          return true;
        },
        deleteProperty(_, k) {
          const a = "data-" + String(k).replace(/[A-Z]/g, (c) => "-" + c.toLowerCase());
          attrs.delete(a);
          return true;
        },
      }),
      classList: {
        add(...cs) { for (const c of cs) if (c) cls.add(c); },
        remove(...cs) { for (const c of cs) cls.delete(c); },
        toggle(c, f) { const on = f === undefined ? !cls.has(c) : !!f; if (on) cls.add(c); else cls.delete(c); return on; },
        contains(c) { return cls.has(c); },
      },
      get className() { return [...cls].join(" "); },
      set className(v) { cls.clear(); for (const c of String(v || "").trim().split(/\s+/)) if (c) cls.add(c); },
      setAttribute(k, v) {
        if (k === "class") this.className = v;
        else if (k === "id") { this.id = String(v); if (v) elById.set(String(v), this); }
        else if (k === "hidden") this.hidden = true;
        else attrs.set(k, String(v));
      },
      getAttribute(k) {
        if (k === "class") return this.className;
        if (k === "id") return this.id;
        return attrs.has(k) ? attrs.get(k) : null;
      },
      hasAttribute(k) { return k === "hidden" ? this.hidden : attrs.has(k); },
      removeAttribute(k) { if (k === "hidden") this.hidden = false; else attrs.delete(k); },
      appendChild(c) {
        if (!c) return c;
        if (c.nodeType === 11) {
          for (const sub of c.children.slice()) this.appendChild(sub);
          c.children.length = 0;
          return c;
        }
        if (c.parentNode) c.parentNode.removeChild(c);
        c.parentNode = this;
        this.children.push(c);
        return c;
      },
      append(...cs) { for (const c of cs) if (c && typeof c === "object") this.appendChild(c); },
      insertBefore(c, ref) {
        if (!ref) return this.appendChild(c);
        if (c.parentNode) c.parentNode.removeChild(c);
        const i = this.children.indexOf(ref);
        c.parentNode = this;
        if (i < 0) this.children.push(c);
        else this.children.splice(i, 0, c);
        return c;
      },
      replaceChild(n, o) {
        const i = this.children.indexOf(o);
        if (i < 0) return o;
        if (n.parentNode) n.parentNode.removeChild(n);
        o.parentNode = null;
        n.parentNode = this;
        this.children[i] = n;
        return o;
      },
      removeChild(c) {
        const i = this.children.indexOf(c);
        if (i >= 0) { this.children.splice(i, 1); c.parentNode = null; }
        return c;
      },
      remove() { if (this.parentNode) this.parentNode.removeChild(this); },
      replaceChildren(...cs) { for (const c of this.children.slice()) c.parentNode = null; this.children.length = 0; this.append(...cs); },
      contains(t) { let cur = t; while (cur) { if (cur === this) return true; cur = cur.parentNode; } return false; },
      focus() { focusedEl = this; doc.activeElement = this; },
      blur() { if (focusedEl === this) { focusedEl = null; doc.activeElement = null; } },
      showPopover() {
        if (_popoverOpen) return;
        _popoverOpen = true;
        this.dispatchEvent({ type: "toggle", newState: "open", oldState: "closed", target: this });
      },
      hidePopover() {
        if (!_popoverOpen) return;
        _popoverOpen = false;
        this.dispatchEvent({ type: "toggle", newState: "closed", oldState: "open", target: this });
      },
      getBoundingClientRect() {
        if (this.classList.contains("msg-more-btn")) {
          const isMine = this.dataset.msgRole === "user";
          return isMine
            ? { left: 330, right: 358, top: 200, bottom: 224, width: 28, height: 24 }
            : { left: 160, right: 188, top: 200, bottom: 224, width: 28, height: 24 };
        }
        if (this.id === "msg-more-menu") return { left: 0, right: 156, top: 0, bottom: 84, width: 156, height: 84 };
        return { left: 0, right: 390, top: 0, bottom: 600, width: 390, height: 600 };
      },
      offsetWidth: 156,
      offsetHeight: 84,
      clientHeight: 600,
      scrollHeight: 600,
      scrollTop: 0,
      addEventListener(type, fn, opt) { listeners.push({ type, fn, capture: typeof opt === "boolean" ? opt : !!opt?.capture }); },
      removeEventListener(type, fn) {
        const i = listeners.findIndex((l) => l.type === type && l.fn === fn);
        if (i >= 0) listeners.splice(i, 1);
      },
      dispatchEvent(ev) {
        ev.target = ev.target || this;
        ev.preventDefault = ev.preventDefault || (() => { ev.defaultPrevented = true; });
        ev.stopPropagation = ev.stopPropagation || (() => { ev.cancelBubble = true; });
        for (const l of listeners.slice()) if (l.type === ev.type) l.fn.call(this, ev);
      },
      matches(sel) {
        if (sel === ":popover-open") return _popoverOpen;
        return sel.split(",").map((s) => s.trim()).some((part) => matchSimple(this, part));
      },
      closest(sel) {
        let cur = this;
        while (cur && cur.nodeType === 1) {
          if (cur.matches(sel)) return cur;
          cur = cur.parentNode;
        }
        return null;
      },
      querySelectorAll(sel) {
        const out = [];
        const walk = (n) => {
          for (const ch of n.children || []) {
            if (matchSelector(ch, sel, this)) out.push(ch);
            walk(ch);
          }
        };
        walk(this);
        return out;
      },
      querySelector(sel) { return this.querySelectorAll(sel)[0] || null; },
      get textContent() { return this.children.length ? this.children.map((c) => c.textContent).join("") : _text; },
      set textContent(v) { this.children.length = 0; _text = String(v ?? ""); },
      get innerHTML() { return this._rawHtml || ""; },
      set innerHTML(v) {
        this._rawHtml = String(v ?? "");
        parseHtmlInto(this, this._rawHtml);
      },
      requestSubmit() {
        this.dispatchEvent({ type: "submit", target: this });
      },
    };
    if (id) elById.set(id, el);
    return el;
  }
  function matchSimple(el, sel) {
    if (!el || el.nodeType !== 1) return false;
    let s = sel.trim();
    if (!s) return false;
    // Handle :not(...)
    const nots = [];
    s = s.replace(/:not\(([^)]+)\)/g, (_, inner) => { nots.push(inner.trim()); return ""; });
    for (const n of nots) if (matchSimple(el, n)) return false;
    // Strip :focus-visible / :scope
    if (s.includes(":focus-visible")) return false;
    s = s.replace(/:scope/g, "").trim();
    if (!s) return true;
    // Tag prefix
    const tagM = s.match(/^([a-zA-Z][a-zA-Z0-9-]*)/);
    if (tagM) {
      if (el.tagName !== tagM[1].toUpperCase()) return false;
      s = s.slice(tagM[0].length);
    }
    // #id
    for (const m of s.matchAll(/#([a-zA-Z0-9_-]+)/g)) if (el.id !== m[1]) return false;
    // .class
    for (const m of s.matchAll(/\.([a-zA-Z0-9_-]+)/g)) if (!el.classList.contains(m[1])) return false;
    // [attr] or [attr="val"]
    for (const m of s.matchAll(/\[([a-zA-Z0-9_-]+)(?:="([^"]*)")?\]/g)) {
      const k = m[1], v = m[2];
      if (v === undefined) {
        if (!el.hasAttribute(k)) return false;
      } else if (el.getAttribute(k) !== v) return false;
    }
    return true;
  }
  function matchSelector(el, sel, scopeRoot) {
    return sel.split(",").map((s) => s.trim()).some((chain) => {
      if (!chain) return false;
      if (chain.startsWith(":scope >")) {
        const rest = chain.slice(":scope >".length).trim();
        return el.parentNode === scopeRoot && matchSimple(el, rest);
      }
      const parts = chain.split(/\s+/).filter(Boolean);
      if (!matchSimple(el, parts[parts.length - 1])) return false;
      let cur = el.parentNode;
      for (let i = parts.length - 2; i >= 0; i--) {
        if (parts[i] === ">") continue;
        let hit = false;
        while (cur && cur.nodeType === 1) {
          if (matchSimple(cur, parts[i])) { hit = true; cur = cur.parentNode; break; }
          cur = cur.parentNode;
        }
        if (!hit) return false;
      }
      return true;
    });
  }
  function parseHtmlInto(parent, html) {
    parent.replaceChildren();
    const stack = [parent];
    const re = /(<\/?[a-zA-Z][a-zA-Z0-9-]*(?:[^>"']|"[^"]*"|'[^']*')*\/?>)|([^<]+)/g;
    let m;
    while ((m = re.exec(html))) {
      if (m[2] !== undefined) {
        const cur = stack[stack.length - 1];
        if (cur && cur.children.length === 0) cur.textContent = decodeAttr(m[2]);
        continue;
      }
      const hm = m[1].match(/^<(\/?)([a-zA-Z][a-zA-Z0-9-]*)([\s\S]*?)(\/?)>$/);
      if (!hm) continue;
      const closing = hm[1] === "/", tag = hm[2].toLowerCase(), attrStr = hm[3] || "", selfClose = hm[4] === "/" || ["hr", "br", "img", "input", "path", "circle", "rect"].includes(tag);
      if (closing) { if (stack.length > 1) stack.pop(); continue; }
      const node = makeEl(tag);
      for (const am of attrStr.matchAll(/([a-zA-Z0-9_:-]+)(?:="([^"]*)")?/g)) {
        node.setAttribute(am[1], am[2] === undefined ? "" : decodeAttr(am[2]));
      }
      stack[stack.length - 1].appendChild(node);
      if (!selfClose) stack.push(node);
    }
  }

  const doc = {
    body: makeEl("body"),
    documentElement: makeEl("html"),
    activeElement: null,
    hidden: false,
    visibilityState: "visible",
    createElement(tag) {
      if (tag === "template") {
        const frag = makeEl("div");
        return { content: frag, set innerHTML(h) { frag.innerHTML = h; }, get innerHTML() { return frag.innerHTML; } };
      }
      return makeEl(tag);
    },
    createDocumentFragment() {
      const f = makeEl("fragment");
      f.nodeType = 11;
      return f;
    },
    getElementById(id) { return elById.get(id) || makeEl("div", id); },
    querySelector(sel) {
      if (/^#[a-zA-Z0-9_-]+$/.test(sel)) {
        const id = sel.slice(1);
        return elById.get(id) || makeEl("div", id);
      }
      const hit = doc.body.querySelector(sel);
      if (hit) return hit;
      if (sel.startsWith("#")) return makeEl("div");
      return null;
    },
    querySelectorAll(sel) { return doc.body.querySelectorAll(sel); },
    addEventListener(type, fn, opt) { docListeners.push({ type, fn, capture: typeof opt === "boolean" ? opt : !!opt?.capture }); },
    removeEventListener(type, fn) {
      const i = docListeners.findIndex((l) => l.type === type && l.fn === fn);
      if (i >= 0) docListeners.splice(i, 1);
    },
  };
  function dispatchDoc(type, ev, opts = {}) {
    ev.type = type;
    ev.preventDefault = ev.preventDefault || (() => { ev.defaultPrevented = true; });
    ev.stopPropagation = ev.stopPropagation || (() => { ev.cancelBubble = true; });
    for (const l of docListeners.slice()) if (l.type === type && l.capture) l.fn(ev);
    if (!opts.skipTarget && ev.target) {
      let cur = ev.target;
      while (cur && cur.nodeType === 1 && !ev.cancelBubble) {
        cur.dispatchEvent(ev);
        cur = cur.parentNode;
      }
    }
    if (!ev.cancelBubble) for (const l of docListeners.slice()) if (l.type === type && !l.capture) l.fn(ev);
  }

  // Mount minimal Collie DOM tree
  const vCollie = makeEl("section", "v-collie");
  const scroller = makeEl("div", "super-scroller");
  scroller.className = "viewer chatbg";
  const superThread = makeEl("div", "super-thread");
  superThread.className = "thread";
  scroller.appendChild(superThread);
  const msgMoreMenu = makeEl("div", "msg-more-menu");
  msgMoreMenu.className = "tc-ctx-pop msg-more-pop";
  msgMoreMenu.setAttribute("popover", "auto");
  msgMoreMenu.setAttribute("role", "menu");
  const reDraft = makeEl("div", "re-draft");
  reDraft.hidden = true;
  const reTopic = makeEl("span"); reTopic.className = "re-topic"; reTopic.hidden = true;
  const reWho = makeEl("span"); reWho.className = "re-who";
  const reT = makeEl("span"); reT.className = "re-t";
  const reCancel = makeEl("button");
  reDraft.append(reTopic, reWho, reT, reCancel);
  const superComposer = makeEl("form", "super-composer");
  const superInput = makeEl("textarea", "super-input");
  superComposer.appendChild(superInput);
  const tsbEl = makeEl("div", "topic-stage-bar");
  const tcActiveEl = makeEl("div", "tc-active");
  const tsbPillEl = makeEl("div", "tsb-pill");
  const tsbTitleBtn = makeEl("button", "tsb-title-btn");
  tsbPillEl.appendChild(tsbTitleBtn);
  tcActiveEl.appendChild(tsbPillEl);
  tsbEl.appendChild(tcActiveEl);
  vCollie.append(tsbEl, scroller, reDraft, superComposer);
  doc.body.append(vCollie, msgMoreMenu);

  const storage = new Map();
  const win = {
    document: doc,
    location: { hash: "#/collie", origin: "http://127.0.0.1:7788", href: "http://127.0.0.1:7788/#/collie", pathname: "/", search: "" },
    history: { replaceState() {}, pushState() {}, state: null },
    navigator: { userAgent: "Mozilla/5.0", clipboard: { writeText: async () => {} } },
    innerWidth: 390,
    innerHeight: 844,
    visualViewport: { width: 390, height: 844, offsetTop: 0, addEventListener() {}, removeEventListener() {} },
    CSS: { escape: (s) => String(s), supports: () => false },
    matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
    localStorage: {
      getItem: (k) => (storage.has(k) ? storage.get(k) : null),
      setItem: (k, v) => storage.set(k, String(v)),
      removeItem: (k) => storage.delete(k),
    },
    sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    performance: { now: () => nowMs },
    Date: class FakeDate extends Date {
      static now() { return nowMs; }
    },
    setTimeout: (fn) => { return 1; },
    clearTimeout: () => {},
    setInterval: () => 1,
    clearInterval: () => {},
    requestAnimationFrame: (fn) => { fn(nowMs); return 1; },
    cancelAnimationFrame: () => {},
    EventSource: function () { return { close() {}, addEventListener() {} }; },
    MutationObserver: class { observe() {} disconnect() {} },
    ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
    IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
    Event: class { constructor(type) { this.type = type; } },
    CustomEvent: class { constructor(type, init = {}) { this.type = type; this.detail = init.detail; } },
    HTMLElement: class {},
    AbortController,
    URL,
    URLSearchParams,
    getComputedStyle: () => ({ getPropertyValue: () => "" }),
    fetch: async (url, init) => {
      const u = String(url);
      const body = init?.body ? JSON.parse(init.body) : null;
      fetchCalls.push({ url: u, body });
      const data = u.includes("/api/state")
        ? { agents: [], shells: [], machines: [] }
        : u.includes("/api/super/say")
          ? { ok: true, id: "e99" }
          : { ok: true, entries: [], workers: [], pending: [], pinned: [], router: { status: "idle", alive: true } };
      return { ok: true, status: 200, headers: new Map(), text: async () => JSON.stringify(data), json: async () => data };
    },
    addEventListener(type, fn, opt) { winListeners.push({ type, fn, capture: typeof opt === "boolean" ? opt : !!opt?.capture }); },
    removeEventListener() {},
    dispatchEvent(ev) { for (const l of winListeners.slice()) if (l.type === ev.type) l.fn(ev); },
    console,
  };
  win.window = win;
  win.globalThis = win;
  win.self = win;

  const ctx = vm.createContext(win);
  vm.runInContext(i18nSrc, ctx);
  vm.runInContext(cacheSrc, ctx);
  const probe = "\n  openShareCardForEntry = (id) => { globalThis.__shareOpened(id); };\n" +
    "  confirmChatDelete = (id) => { globalThis.__deleteConfirm(id); };\n" +
    "  globalThis.__T = {\n" +
    "    setSup: (s) => { sup = normSup(s); },\n" +
    "    setView: (v) => { view = v; },\n" +
    "    renderSuper,\n" +
    "    isMsgMoreOpen,\n" +
    "    openMsgMoreMenu,\n" +
    "    closeMsgMoreMenu,\n" +
    "    toggleMsgMoreMenu,\n" +
    "    getReplyTo: () => replyTo,\n" +
    "    setReply,\n" +
    "    getActiveThreadRoot: () => activeThreadRoot,\n" +
    "    closeThreadDrawer,\n" +
    "    reconcileChatDeletion,\n" +
    "    patchCollieActsInPlace,\n" +
    "    getSuperThread: () => superThread,\n" +
    "  };\n})();";
  const instrumented = appSrc.replace(/\}\)\(\);\s*$/, probe);
  ctx.__shareOpened = (id) => shareOpenedIds.push(id);
  ctx.__deleteConfirm = (id) => deleteConfirmIds.push(id);
  vm.runInContext(instrumented, ctx);

  const T = ctx.__T;
  T.setView("collie");
  T.setSup({
    chat_revision: 1,
    router: { status: "idle", alive: true },
    entries: [
      { id: "e1", role: "user", topic: "部署优化", text: "帮我检查一下今天的构建耗时间隔", at: "2026-12-24T08:00:00Z" },
      { id: "e2", role: "collie", topic: "部署优化", text: "已排查，主要耗时在静态检查阶段。", at: "2026-12-24T08:01:00Z", re: { entry: "e1", who: "你", text: "帮我检查一下今天的构建耗时间隔" } },
      { id: "e3", role: "user", topic: "其他事项", text: "顺手帮我看下周报", at: "2026-12-24T08:02:00Z" },
      { id: "e4", role: "collie", topic: "部署优化", text: "构建缓存开启后已缩短到 12 秒。", at: "2026-12-24T08:03:00Z", re: { entry: "e2", who: "Collie", text: "已排查，主要耗时在静态检查阶段。" } },
    ],
    workers: [],
    pending: [],
    pinned: [],
  });
  T.renderSuper({ force: true });

  // 3a) Zero .focus-btn anywhere in rendered #super-thread; top topic capsule .re[data-open-thread] still focuses topic
  assert.equal(superThread.querySelectorAll(".focus-btn").length, 0, "rendered feed contains zero .focus-btn buttons");
  // Verify live DOM order and patchCollieActsInPlace insertion anchors (copy-open before clap, pin before re-btn)
  const e2Acts = superThread.querySelector('.say .msg[data-id="e2"] .msg-acts');
  assert.ok(e2Acts, "e2 renders .msg-acts");
  const childKeys = (el) => el.children.map((c) => c.className.split(/\s+/)[0]);
  assert.deepEqual(childKeys(e2Acts), ["clap-btn", "downvote-btn", "dv-note-btn", "act-sep", "copy-btn", "pin-btn", "re-btn", "msg-more-btn", "t"], "rendered Collie action bar puts clap/downvote left of act-sep and tools + ··· right");
  const origPin = e2Acts.querySelector(".pin-btn");
  e2Acts.removeChild(origPin);
  assert.equal(T.patchCollieActsInPlace(e2Acts, {
    entryId: "e2", pinned: true, claps: 1, downvoted: false, dvNote: false,
    copyOpenUrl: "https://example.com/doc", copyOpenTarget: { url: "https://example.com/doc", label: "查看文档" },
  }), true, "patchCollieActsInPlace succeeds on updated Collie action bar");
  assert.deepEqual(childKeys(e2Acts), ["copy-open-btn", "clap-btn", "downvote-btn", "dv-note-btn", "act-sep", "copy-btn", "pin-btn", "re-btn", "msg-more-btn", "t"], "patchCollieActsInPlace inserts copy-open before clap-btn and re-inserts pin-btn between copy-btn and re-btn");
  assert.equal(T.patchCollieActsInPlace(e2Acts, { entryId: "e2", pinned: false, claps: 0, downvoted: false, dvNote: false }), true);
  assert.deepEqual(childKeys(e2Acts), ["clap-btn", "downvote-btn", "dv-note-btn", "act-sep", "copy-btn", "pin-btn", "re-btn", "msg-more-btn", "t"], "patchCollieActsInPlace removes optional copy-open cleanly");
  const topicCapsule = superThread.querySelector('button.re.is-topic-bar[data-open-thread]');
  assert.ok(topicCapsule, "top topic capsule .re.is-topic-bar[data-open-thread] is preserved");
  const expectedTopicRoot = topicCapsule.getAttribute("data-open-thread");
  assert.ok(expectedTopicRoot, "topic capsule carries target root id");
  dispatchDoc("click", { target: topicCapsule, button: 0, detail: 1 });
  assert.equal(T.getActiveThreadRoot(), expectedTopicRoot, "clicking top topic capsule still focuses its topic");
  T.closeThreadDrawer({ immediate: true });
  T.renderSuper({ force: true });

  // 3b) Clicking human message .re-btn opens quote-reply draft carrying user's topic & focuses #super-input
  const userReBtn = superThread.querySelector('.mine .msg-acts .re-btn[data-re="e1"]');
  assert.ok(userReBtn, "human message e1 renders .re-btn reply button");
  dispatchDoc("click", { target: userReBtn, button: 0, detail: 1 });
  assert.equal(reDraft.hidden, false, "clicking human message reply button reveals #re-draft");
  assert.equal(T.getReplyTo()?.entry, "e1", "replyTo points to human entry e1");
  assert.equal(T.getReplyTo()?.mode, "quote", "human message reply uses quote mode");
  assert.equal(T.getReplyTo()?.topic, "部署优化", "human message reply automatically carries its topic");
  assert.equal(reTopic.textContent, "部署优化", "#re-draft displays carried topic label");
  assert.equal(focusedEl, superInput, "clicking human message reply focuses #super-input");
  superInput.value = "再顺便确认下 cache key 命中率";
  superComposer.requestSubmit();
  const sayReq = fetchCalls.find((c) => c.url.includes("/api/super/say"));
  assert.ok(sayReq, "submitting follow-up sentence on human message posts /api/super/say");
  assert.equal(sayReq.body.re, "e1", "follow-up quotes human entry e1");
  assert.equal(sayReq.body.topic, "部署优化", "follow-up preserves topic 部署优化");

  // 3c) Clicking Collie ··· opens #msg-more-menu with share + separator + red delete; both actions work
  const collieMoreBtn = superThread.querySelector('.say .msg-acts .msg-more-btn[data-msg-more="e2"]');
  const collieActs = collieMoreBtn.closest(".msg-acts");
  assert.ok(collieMoreBtn && collieActs, "Collie e2 renders ··· trigger inside .msg-acts");
  dispatchDoc("click", { target: collieMoreBtn, button: 0, detail: 1 });
  assert.equal(T.isMsgMoreOpen(), true, "clicking Collie ··· opens #msg-more-menu");
  assert.equal(collieMoreBtn.getAttribute("aria-expanded"), "true", "trigger sets aria-expanded=true while open");
  assert.equal(collieActs.classList.contains("is-menu-open"), true, ".msg-acts adds .is-menu-open while open");
  const cShareItem = msgMoreMenu.querySelector('[data-msg-more-act="share"]');
  const cDelItem = msgMoreMenu.querySelector('[data-msg-more-act="delete"]');
  const cSep = msgMoreMenu.querySelector(".tsb-more-sep");
  assert.ok(cShareItem && cDelItem && cSep, "Collie ··· menu renders share + separator + delete");
  assert.equal(cDelItem.classList.contains("is-danger"), true, "delete menu item has .is-danger red styling");
  assert.equal(cDelItem.getAttribute("aria-haspopup"), "dialog", "delete menu item declares aria-haspopup=dialog");
  // Viewport clamp check on 390px mobile viewport
  const menuLeft = parseFloat(msgMoreMenu.style.getPropertyValue("left"));
  assert.ok(Number.isFinite(menuLeft) && menuLeft >= 8 && menuLeft + 156 <= 390 - 8, "overflow menu stays clamped inside 390px viewport, got left=" + menuLeft);

  // Trigger share from menu
  dispatchDoc("click", { target: cShareItem, button: 0, detail: 1 });
  assert.equal(T.isMsgMoreOpen(), false, "clicking share item closes menu");
  assert.deepEqual(shareOpenedIds, ["e2"], "clicking share item invokes openShareCardForEntry(e2)");

  // Re-open Collie menu & trigger delete
  dispatchDoc("click", { target: collieMoreBtn, button: 0, detail: 1 });
  dispatchDoc("click", { target: msgMoreMenu.querySelector('[data-msg-more-act="delete"]'), button: 0, detail: 1 });
  assert.equal(T.isMsgMoreOpen(), false, "clicking delete item closes menu");
  assert.deepEqual(deleteConfirmIds, ["e2"], "clicking delete item invokes confirmChatDelete(e2)");

  // 3d) Clicking human ··· opens menu with ONLY red delete (no share, no sep)
  const userMoreBtn = superThread.querySelector('.mine .msg-acts .msg-more-btn[data-msg-more="e1"]');
  assert.ok(userMoreBtn, "human e1 renders ··· trigger");
  dispatchDoc("click", { target: userMoreBtn, button: 0, detail: 1 });
  assert.equal(T.isMsgMoreOpen(), true, "clicking human ··· opens #msg-more-menu");
  assert.equal(msgMoreMenu.querySelector('[data-msg-more-act="share"]'), null, "human ··· menu must NOT include share item");
  assert.equal(msgMoreMenu.querySelector(".tsb-more-sep"), null, "human ··· menu omits separator when only delete exists");
  const uDelItem = msgMoreMenu.querySelector('[data-msg-more-act="delete"]');
  assert.ok(uDelItem && uDelItem.classList.contains("is-danger"), "human ··· menu renders red delete item");
  const uMenuLeft = parseFloat(msgMoreMenu.style.getPropertyValue("left"));
  assert.ok(Number.isFinite(uMenuLeft) && uMenuLeft >= 8 && uMenuLeft + 156 <= 390 - 8, "human overflow menu aligns end and stays clamped inside 390px viewport, got left=" + uMenuLeft);

  // 3e) Same-button toggle guard (capture pointerdown followed by click must stay closed, NOT reopen)
  dispatchDoc("pointerdown", { target: userMoreBtn, button: 0 }, { skipTarget: true });
  assert.equal(T.isMsgMoreOpen(), false, "capture pointerdown on same trigger closes open menu");
  dispatchDoc("click", { target: userMoreBtn, button: 0, detail: 1 });
  assert.equal(T.isMsgMoreOpen(), false, "subsequent click on same trigger does NOT bounce menu back open");

  // 3f) Outside pointerdown closes menu and cleans trigger state
  nowMs += 500;
  dispatchDoc("click", { target: collieMoreBtn, button: 0, detail: 1 });
  assert.equal(T.isMsgMoreOpen(), true, "re-opens Collie menu cleanly");
  dispatchDoc("pointerdown", { target: superThread, button: 0 }, { skipTarget: true });
  assert.equal(T.isMsgMoreOpen(), false, "outside pointerdown closes menu");
  assert.equal(collieMoreBtn.getAttribute("aria-expanded"), "false", "outside close resets aria-expanded=false");
  assert.equal(collieActs.classList.contains("is-menu-open"), false, "outside close removes .is-menu-open");

  // 3g) Keyboard ArrowDown opens & focuses first item; Esc closes & restores focus to trigger
  dispatchDoc("keydown", { key: "ArrowDown", target: collieMoreBtn }, { skipTarget: true });
  assert.equal(T.isMsgMoreOpen(), true, "ArrowDown on ··· button opens overflow menu");
  assert.equal(focusedEl, msgMoreMenu.querySelector(".tsb-more-item"), "ArrowDown focuses first menu item");
  dispatchDoc("keydown", { key: "Escape", target: focusedEl }, { skipTarget: true });
  assert.equal(T.isMsgMoreOpen(), false, "Escape closes overflow menu");
  assert.equal(focusedEl, collieMoreBtn, "Escape restores focus to trigger ··· button");

  // 3h) Demo mode hides delete inside Collie ··· menu (keeps share only)
  ctx.__collieDemo = true;
  dispatchDoc("click", { target: collieMoreBtn, button: 0, detail: 1 });
  assert.equal(T.isMsgMoreOpen(), true, "demo mode still opens Collie ··· menu");
  assert.ok(msgMoreMenu.querySelector('[data-msg-more-act="share"]'), "demo mode keeps share item on Collie");
  assert.equal(msgMoreMenu.querySelector('[data-msg-more-act="delete"]'), null, "demo mode hides delete item on Collie");
  assert.equal(msgMoreMenu.querySelector(".tsb-more-sep"), null, "demo mode omits divider when delete is hidden");
  ctx.__collieDemo = false;

  // 3i) reconcileChatDeletion closes open overflow menu
  assert.equal(T.isMsgMoreOpen(), true);
  T.reconcileChatDeletion({ chat_revision: 2, deleted_entries: ["e2"], entries: [] });
  assert.equal(T.isMsgMoreOpen(), false, "reconcileChatDeletion closes any open overflow menu");

  console.log("ALL_ACTIONBAR_OVERFLOW_MENU_TESTS_OK");
}
`

	out, err := runNodeScript(t, ".", script, appJSPath, appCSSPath)
	if err != nil {
		t.Fatalf("actionbar overflow menu test failed: %v\n%s", err, string(out))
	}
}
