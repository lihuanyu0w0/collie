package web

import (
	"os"
	"path/filepath"
	"testing"
)

// TestNotebookListAnimRealDOMContracts exercises the real recursive keyed morph,
// unified animation lifecycle, inert/aria-hidden sync, dot preservation,
// cross-container reuse, read/write separation, key uniqueness, and high-frequency
// SSE interruption contracts against both web/app.js and docs/demo/app.js without
// falling back to thPopList.innerHTML.
func TestNotebookListAnimRealDOMContracts(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	appJSPath := filepath.Join(tmpDir, "app.js")
	if err := os.WriteFile(appJSPath, AppJS(), 0o600); err != nil {
		t.Fatalf("write app.js: %v", err)
	}

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const webJS = fs.readFileSync(process.argv[1], "utf8");
const i18nSrc = fs.readFileSync(path.join(process.cwd(), "i18n.js"), "utf8");
const cacheSrc = fs.readFileSync(path.join(process.cwd(), "cache.js"), "utf8");
const demoJS = fs.readFileSync(path.join(process.cwd(), "..", "docs", "demo", "app.js"), "utf8");

function decodeEnt(s) {
  return String(s || "")
    .replace(/&quot;/g, '"')
    .replace(/&#39;/g, "'")
    .replace(/&lt;/g, "<")
    .replace(/&gt;/g, ">")
    .replace(/&amp;/g, "&");
}

function makeMiniDOM() {
  const VOID_TAGS = new Set(["IMG", "INPUT", "BR", "HR", "META", "LINK", "PATH", "CIRCLE", "LINE", "RECT", "POLYLINE", "POLYGON"]);
  const SVG_TAGS = new Set(["SVG", "PATH", "CIRCLE", "LINE", "RECT", "G", "POLYLINE", "POLYGON"]);
  const byId = new Map();
  let rwLog = null;
  let animLog = [];
  let moveBeforeCalls = [];
  let roCallbacks = [];

  function parseSelectorAtom(sel) {
    const out = { tag: "", id: "", classes: [], attrs: [], notClasses: [] };
    let s = sel.trim();
    const idm = s.match(/^#([a-zA-Z0-9_-]+)$/);
    if (idm) { out.id = idm[1]; return out; }
    // Handle :not(.cls)
    s = s.replace(/:not\(\.([a-zA-Z0-9_-]+)\)/g, (_, c) => { out.notClasses.push(c); return ""; });
    // Attributes [k] or [k="v"]
    s = s.replace(/\[([a-zA-Z0-9_-]+)(?:=(?:"([^"]*)"|'([^']*)'|([^\]]*)))?\]/g, (_, k, v1, v2, v3) => {
      const val = v1 !== undefined ? v1 : v2 !== undefined ? v2 : v3;
      out.attrs.push([k, val]);
      return "";
    });
    // IDs
    s = s.replace(/#([a-zA-Z0-9_-]+)/g, (_, id) => { out.id = id; return ""; });
    // Classes
    s = s.replace(/\.([a-zA-Z0-9_-]+)/g, (_, c) => { out.classes.push(c); return ""; });
    out.tag = s.trim().toUpperCase();
    return out;
  }

  function matchAtom(el, atom) {
    if (!el || el.nodeType !== 1) return false;
    if (atom.tag && atom.tag !== "*" && el.tagName !== atom.tag) return false;
    if (atom.id && el.id !== atom.id) return false;
    for (const c of atom.classes) if (!el.classList.contains(c)) return false;
    for (const c of atom.notClasses) if (el.classList.contains(c)) return false;
    for (const [k, v] of atom.attrs) {
      if (!el.hasAttribute(k)) return false;
      if (v !== undefined && el.getAttribute(k) !== v) return false;
    }
    return true;
  }

  function matchSingle(el, sel, scopeRoot) {
    const raw = sel.trim();
    if (!raw) return false;
    // Tokenize combinators: " > " or " "
    const parts = [];
    let buf = "", comb = "", i = 0;
    while (i < raw.length) {
      const ch = raw[i];
      if (ch === ">") {
        if (buf.trim()) parts.push({ comb, atom: parseSelectorAtom(buf.trim()) });
        buf = ""; comb = ">"; i++;
        while (i < raw.length && raw[i] === " ") i++;
      } else if (ch === " ") {
        while (i < raw.length && raw[i] === " ") i++;
        if (raw[i] === ">") continue;
        if (buf.trim()) { parts.push({ comb, atom: parseSelectorAtom(buf.trim()) }); buf = ""; comb = " "; }
      } else {
        buf += ch; i++;
      }
    }
    if (buf.trim()) parts.push({ comb, atom: parseSelectorAtom(buf.trim()) });
    if (!parts.length) return false;
    let idx = parts.length - 1;
    let cur = el;
    if (!matchAtom(cur, parts[idx].atom)) return false;
    while (idx > 0) {
      const rel = parts[idx].comb;
      const targetAtom = parts[idx - 1].atom;
      if (rel === ">") {
        cur = cur.parentNode;
        if (targetAtom.tag === ":SCOPE") {
          if (cur !== scopeRoot) return false;
        } else if (!cur || !matchAtom(cur, targetAtom)) return false;
      } else {
        let p = cur.parentNode, hit = null;
        while (p) {
          if (matchAtom(p, targetAtom)) { hit = p; break; }
          p = p.parentNode;
        }
        if (!hit) return false;
        cur = hit;
      }
      idx--;
    }
    return true;
  }

  function matchesSelector(el, selector, scopeRoot) {
    for (const part of String(selector || "").split(",")) {
      if (matchSingle(el, part, scopeRoot)) return true;
    }
    return false;
  }

  class MiniElement {
    constructor(tag = "DIV", id = "") {
      this.nodeType = 1;
      this.tagName = String(tag || "DIV").toUpperCase();
      this.namespaceURI = SVG_TAGS.has(this.tagName) ? "http://www.w3.org/2000/svg" : "http://www.w3.org/1999/xhtml";
      this._attrs = new Map();
      this._classes = new Set();
      this._styles = new Map();
      this._listeners = new Map();
      this._children = [];
      this._text = "";
      this._inert = false;
      this._rect = null;
      this.parentNode = null;
      this.hidden = false;
      this.disabled = false;
      this.open = false;
      this.tabIndex = 0;
      this.value = "";
      this.placeholder = "";
      this.checked = false;
      this.scrollTop = 0;
      this.scrollHeight = 320;
      this.clientHeight = 320;
      this.clientWidth = 260;
      this.offsetWidth = 260;
      this.offsetHeight = 32;
      this.offsetParent = {};
      this._onInnerHTMLSet = null;
      this._onDotDetach = null;
      const self = this;
      this.style = {
        transform: "", opacity: "", transition: "", height: "", width: "",
        setProperty(k, v) { self._styles.set(k, String(v)); },
        removeProperty(k) { self._styles.delete(k); },
        getPropertyValue(k) { return self._styles.get(k) || ""; },
      };
      this.dataset = new Proxy({}, {
        get(_, prop) {
          if (typeof prop !== "string") return undefined;
          const attr = "data-" + prop.replace(/[A-Z]/g, (m) => "-" + m.toLowerCase());
          return self._attrs.has(attr) ? self._attrs.get(attr) : undefined;
        },
        set(_, prop, val) {
          const attr = "data-" + String(prop).replace(/[A-Z]/g, (m) => "-" + m.toLowerCase());
          self.setAttribute(attr, String(val));
          return true;
        },
        deleteProperty(_, prop) {
          const attr = "data-" + String(prop).replace(/[A-Z]/g, (m) => "-" + m.toLowerCase());
          self.removeAttribute(attr);
          return true;
        },
        has(_, prop) {
          if (typeof prop !== "string") return false;
          const attr = "data-" + prop.replace(/[A-Z]/g, (m) => "-" + m.toLowerCase());
          return self._attrs.has(attr);
        },
      });
      this.classList = {
        add(...cs) { for (const c of cs) if (c) self._classes.add(c); self._syncClassAttr(); },
        remove(...cs) { for (const c of cs) self._classes.delete(c); self._syncClassAttr(); },
        toggle(c, force) {
          const on = force === undefined ? !self._classes.has(c) : !!force;
          if (on) self._classes.add(c); else self._classes.delete(c);
          self._syncClassAttr();
          return on;
        },
        contains(c) { return self._classes.has(c); },
        toString() { return [...self._classes].join(" "); },
      };
      if (id) this.setAttribute("id", id);
    }
    _syncClassAttr() {
      const s = [...this._classes].join(" ");
      if (s) this._attrs.set("class", s);
      else this._attrs.delete("class");
    }
    get id() { return this._attrs.get("id") || ""; }
    set id(v) { if (v) this.setAttribute("id", String(v)); else this.removeAttribute("id"); }
    get className() { return [...this._classes].join(" "); }
    set className(v) {
      this._classes.clear();
      for (const c of String(v || "").trim().split(/\s+/)) if (c) this._classes.add(c);
      this._syncClassAttr();
    }
    get inert() { return this._inert; }
    set inert(v) {
      this._inert = !!v;
      if (this._inert) this._attrs.set("inert", "");
      else this._attrs.delete("inert");
    }
    get attributes() {
      return [...this._attrs.entries()].map(([name, value]) => ({ name, value }));
    }
    setAttribute(k, v) {
      const key = String(k), val = String(v);
      this._attrs.set(key, val);
      if (key === "class") {
        this._classes.clear();
        for (const c of val.trim().split(/\s+/)) if (c) this._classes.add(c);
      } else if (key === "inert") {
        this._inert = true;
      } else if (key === "id") {
        byId.set(val, this);
      }
    }
    getAttribute(k) { return this._attrs.has(k) ? this._attrs.get(k) : null; }
    hasAttribute(k) { return this._attrs.has(k); }
    removeAttribute(k) {
      this._attrs.delete(k);
      if (k === "class") this._classes.clear();
      if (k === "inert") this._inert = false;
    }
    get children() { return this._children; }
    get childNodes() { return this._children; }
    get firstChild() { return this._children[0] || null; }
    get firstElementChild() { return this._children[0] || null; }
    get nextSibling() {
      if (!this.parentNode) return null;
      const i = this.parentNode._children.indexOf(this);
      return i >= 0 ? (this.parentNode._children[i + 1] || null) : null;
    }
    get nextElementSibling() { return this.nextSibling; }
    get parentElement() { return this.parentNode && this.parentNode.nodeType === 1 ? this.parentNode : null; }
    get isConnected() {
      let c = this;
      while (c) { if (c === doc.body || c === doc.documentElement) return true; c = c.parentNode; }
      return false;
    }
    get textContent() {
      if (!this._children.length) return this._text;
      return this._children.map((c) => c.textContent).join("");
    }
    set textContent(v) {
      this._children.length = 0;
      this._text = String(v ?? "");
    }
    get innerHTML() {
      const ser = (n) => {
        const tag = n.tagName.toLowerCase();
        const attrs = [...n._attrs.entries()].map(([k, v]) => (v === "" && k === "inert") ? " inert" : ` + "` ${k}=\"${v.replace(/\"/g, \"&quot;\")}\"`" + `).join("");
        if (!n._children.length && !n._text && VOID_TAGS.has(n.tagName)) return ` + "`<${tag}${attrs}/>`" + `;
        const inner = n._children.length ? n._children.map(ser).join("") : n._text;
        return ` + "`<${tag}${attrs}>${inner}</${tag}>`" + `;
      };
      return this._children.length ? this._children.map(ser).join("") : this._text;
    }
    set innerHTML(html) {
      if (this._onInnerHTMLSet) this._onInnerHTMLSet(html);
      this._children.length = 0;
      this._text = "";
      parseHTMLInto(String(html || ""), this);
    }
    append(...nodes) { for (const n of nodes) this.appendChild(n); }
    appendChild(node) { return this.insertBefore(node, null); }
    insertBefore(node, ref) {
      if (ref !== null && ref !== undefined && ref.parentNode !== this) {
        throw new Error("NotFoundError: ref is not a child of this node");
      }
      if (node.parentNode) {
        if (node._onDotDetach) node._onDotDetach("insertBefore");
        const oldIdx = node.parentNode._children.indexOf(node);
        if (oldIdx >= 0) node.parentNode._children.splice(oldIdx, 1);
      }
      node.parentNode = this;
      if (ref === null || ref === undefined) this._children.push(node);
      else {
        const idx = this._children.indexOf(ref);
        this._children.splice(idx, 0, node);
      }
      return node;
    }
    moveBefore(node, ref) {
      if (!node.isConnected || !this.isConnected) throw new Error("HierarchyRequestError: moveBefore requires connected nodes");
      if (ref !== null && ref !== undefined && ref.parentNode !== this) throw new Error("NotFoundError: ref is not a child of this node");
      moveBeforeCalls.push({ parent: this, node, ref: ref || null });
      const oldParent = node.parentNode;
      if (oldParent) {
        const oldIdx = oldParent._children.indexOf(node);
        if (oldIdx >= 0) oldParent._children.splice(oldIdx, 1);
      }
      node.parentNode = this;
      if (ref === null || ref === undefined) this._children.push(node);
      else {
        const idx = this._children.indexOf(ref);
        this._children.splice(idx, 0, node);
      }
    }
    removeChild(node) {
      if (node._onDotDetach) node._onDotDetach("removeChild");
      const i = this._children.indexOf(node);
      if (i >= 0) this._children.splice(i, 1);
      node.parentNode = null;
      return node;
    }
    remove() { if (this.parentNode) this.parentNode.removeChild(this); }
    replaceWith(next) {
      if (!this.parentNode) return;
      this.parentNode.insertBefore(next, this);
      this.parentNode.removeChild(this);
    }
    isEqualNode(other) {
      if (!other || other.nodeType !== 1 || this.tagName !== other.tagName) return false;
      if (this._attrs.size !== other._attrs.size) return false;
      for (const [k, v] of this._attrs) if (!other._attrs.has(k) || other._attrs.get(k) !== v) return false;
      if (this._children.length !== other._children.length) return false;
      if (!this._children.length) return this._text === other._text;
      for (let i = 0; i < this._children.length; i++) if (!this._children[i].isEqualNode(other._children[i])) return false;
      return true;
    }
    matches(sel) { return matchesSelector(this, sel, null); }
    closest(sel) { let c = this; while (c) { if (c.matches(sel)) return c; c = c.parentNode; } return null; }
    contains(n) { let c = n; while (c) { if (c === this) return true; c = c.parentNode; } return false; }
    querySelectorAll(sel) {
      const out = [];
      const walk = (node) => {
        for (const c of node._children) {
          if (matchesSelector(c, sel, this)) out.push(c);
          walk(c);
        }
      };
      walk(this);
      return out;
    }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
    addEventListener(t, fn) { if (!this._listeners.has(t)) this._listeners.set(t, []); this._listeners.get(t).push(fn); }
    removeEventListener(t, fn) { const l = this._listeners.get(t); if (l) { const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); } }
    dispatchEvent(ev) {
      const e = { defaultPrevented: false, stopped: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() { this.stopped = true; }, target: this, currentTarget: this, ...ev };
      for (const fn of [...(this._listeners.get(e.type) || [])]) fn(e);
      return e;
    }
    focus() { doc.activeElement = this; }
    blur() { if (doc.activeElement === this) doc.activeElement = null; }
    select() {}
    scrollTo() {}
    scrollIntoView() {}
    getBoundingClientRect() {
      if (rwLog) rwLog.push({ op: "R", el: this });
      if (typeof this._rect === "function") return this._rect(this);
      if (this._rect) return this._rect;
      return computeDefaultRect(this);
    }
    animate(keyframes, options) {
      if (rwLog) rwLog.push({ op: "W", el: this, keyframes, options });
      let resolveFin, rejectFin;
      const finished = new Promise((res, rej) => { resolveFin = res; rejectFin = rej; });
      finished.catch(() => {});
      const rec = {
        el: this, keyframes, options, cancelled: false, finishedState: false,
        onfinish: null, oncancel: null, finished,
        effect: { getComputedTiming: () => ({ progress: 0.5 }) },
        cancel() {
          if (this.cancelled || this.finishedState) return;
          this.cancelled = true;
          this.oncancel?.();
          rejectFin(new Error("AbortError"));
        },
        finish() {
          if (this.cancelled || this.finishedState) return;
          this.finishedState = true;
          this.onfinish?.();
          resolveFin(this);
        },
      };
      animLog.push(rec);
      return rec;
    }
    getAnimations() { return []; }
  }

  function parseHTMLInto(html, root) {
    const stack = [root];
    const tokenRe = /<(\/?)([a-zA-Z][a-zA-Z0-9-]*)([^>]*?)(\/?)>|([^<]+)/g;
    let m;
    while ((m = tokenRe.exec(html)) !== null) {
      const parent = stack[stack.length - 1];
      if (m[5] !== undefined) {
        const txt = decodeEnt(m[5]);
        if (txt && !parent._children.length) parent._text += txt;
        continue;
      }
      const isClose = m[1] === "/";
      const tag = m[2].toUpperCase();
      const rawAttrs = m[3] || "";
      const selfClose = m[4] === "/" || VOID_TAGS.has(tag);
      if (isClose) {
        for (let i = stack.length - 1; i > 0; i--) {
          if (stack[i].tagName === tag) { stack.length = i; break; }
        }
        continue;
      }
      const el = new MiniElement(tag);
      const attrRe = /([a-zA-Z0-9_:-]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+)))?/g;
      let am;
      while ((am = attrRe.exec(rawAttrs)) !== null) {
        const k = am[1];
        const v = am[2] !== undefined ? decodeEnt(am[2]) : am[3] !== undefined ? decodeEnt(am[3]) : am[4] !== undefined ? decodeEnt(am[4]) : "";
        el.setAttribute(k, v);
      }
      el.parentNode = parent;
      parent._children.push(el);
      if (!selfClose) stack.push(el);
    }
  }

  // Deterministic vertical geometry layout calculator for real FLIP rects!
  function computeDefaultRect(target) {
    const thList = byId.get("collie-threads-list");
    const npRef = byId.get("np-ref");
    const notesPane = byId.get("notes-pane");
    const exp = notesPane?.classList.contains("is-expanded");
    let y = 60;
    const rects = new Map();
    const layoutCard = (card) => {
      const top = y;
      let h = 30;
      const wkList = card.querySelector(".th-wk-list");
      if (wkList) {
        let wy = top + 30;
        for (const li of wkList.children) {
          rects.set(li, { top: wy, bottom: wy + 24, left: 1160, right: 1400, width: 240, height: 24 });
          wy += 25;
          h += 25;
        }
      } else if (card.querySelector(".th-wk-sub")) {
        h += 22;
      }
      rects.set(card, { top, bottom: top + h, left: 1160, right: 1400, width: 240, height: h });
      y += h + 2;
    };
    const layoutContainer = (container) => {
      for (const ch of container.children) {
        if (ch.classList.contains("th-card")) {
          layoutCard(ch);
        } else if (ch.classList.contains("np-th-calm-sep")) {
          rects.set(ch, { top: y, bottom: y + 1, left: 1160, right: 1400, width: 240, height: 1 });
          y += 13;
        } else if (ch.classList.contains("np-fold-more")) {
          if (!exp) {
            // Inside grid-template-rows: 0fr, inner cards still report non-zero height in real browsers!
            let hiddenY = y;
            for (const c of ch.querySelectorAll(".th-card")) {
              rects.set(c, { top: hiddenY, bottom: hiddenY + 30, left: 1160, right: 1400, width: 240, height: 30 });
              hiddenY += 32;
            }
            const sec = ch.querySelector(".np-th-sec-inactive");
            if (sec) rects.set(sec, { top: y, bottom: y + 26, left: 1160, right: 1400, width: 240, height: 26 });
            continue;
          }
          const sub = ch.querySelector(".np-fold-inner > .np-th-sublist");
          if (sub) { layoutContainer(sub); continue; }
          const sec = ch.querySelector(".np-th-sec-inactive");
          if (sec) {
            const secTop = y;
            y += 26;
            const inactSub = sec.querySelector(".np-th-inactive-body-inner > .np-th-sublist");
            if (sec.classList.contains("is-open") && inactSub) {
              layoutContainer(inactSub);
            } else if (inactSub) {
              let hy = y;
              for (const c of inactSub.querySelectorAll(".th-card")) {
                rects.set(c, { top: hy, bottom: hy + 30, left: 1160, right: 1400, width: 240, height: 30 });
                hy += 32;
              }
            }
            rects.set(sec, { top: secTop, bottom: y, left: 1160, right: 1400, width: 240, height: Math.max(26, y - secTop) });
            continue;
          }
          if (ch.querySelector(".np-th-search-more")) y += 28;
        } else if (ch.classList.contains("np-empty") || ch.classList.contains("np-skel-row")) {
          y += 26;
        }
      }
    };
    if (thList) layoutContainer(thList);
    if (npRef && !npRef.hidden) {
      rects.set(npRef, { top: y + 10, bottom: y + 150, left: 1160, right: 1400, width: 240, height: 140 });
      y += 150;
    }
    if (notesPane) {
      rects.set(notesPane, { top: 44, bottom: 44 + Math.max(180, y), left: 1140, right: 1420, width: 280, height: Math.max(180, y) });
    }
    return rects.get(target) || { top: 0, bottom: 20, left: 0, right: 240, width: 240, height: 20 };
  }

  const docSubBySel = new Map();
  const doc = {
    documentElement: new MiniElement("HTML", "html"),
    body: new MiniElement("BODY", "body"),
    hidden: false, visibilityState: "visible", activeElement: null,
    createElement: (t) => new MiniElement(t),
    createTextNode: (t) => ({ nodeType: 3, textContent: String(t || "") }),
    createDocumentFragment: () => new MiniElement("#FRAGMENT"),
    getElementById: (id) => getEl(id),
    querySelector(sel) {
      if (sel === "dialog[open]" || String(sel || "").includes(":focus")) return null;
      const m = String(sel || "").match(/^#([a-zA-Z0-9_-]+)$/);
      if (m) return getEl(m[1]);
      const hit = doc.body.querySelector(sel);
      if (hit) return hit;
      if (!docSubBySel.has(sel)) docSubBySel.set(sel, new MiniElement("DIV"));
      return docSubBySel.get(sel);
    },
    querySelectorAll: (sel) => doc.body.querySelectorAll(sel),
    addEventListener() {}, removeEventListener() {},
  };
  doc.documentElement.appendChild(doc.body);

  const getEl = (id, tag = "DIV") => {
    if (!byId.has(id)) { const el = new MiniElement(tag, id); byId.set(id, el); }
    return byId.get(id);
  };

  // Build real nested notebook DOM hierarchy matching web/index.html
  const appEl = getEl("app", "DIV");
  const vCollie = getEl("v-collie", "SECTION");
  const collieTop = new MiniElement("HEADER"); collieTop.className = "collie-top";
  const superBody = new MiniElement("DIV", "super-body"); superBody.className = "super-body";
  const superThread = getEl("super-thread", "DIV");
  superBody.appendChild(superThread);
  const notesPane = getEl("notes-pane", "ASIDE"); notesPane.className = "notepane";
  const npHead = getEl("np-head", "HEADER");
  const npBody = getEl("np-body", "DIV");
  const npSecTasks = getEl("np-sec-tasks", "SECTION");
  const npPanelThreads = getEl("np-panel-threads", "DIV");
  const thPopList = getEl("collie-threads-list", "DIV"); thPopList.className = "np-th-list th-pop-list";
  const npWbFiles = getEl("np-wb-files", "SECTION"); npWbFiles.hidden = true;
  const npWbFilesList = getEl("np-wb-files-list", "UL");
  npWbFiles.appendChild(npWbFilesList);
  const npWbTimers = getEl("np-wb-timers", "SECTION"); npWbTimers.hidden = true;
  const npWbTimersList = getEl("np-wb-timers-list", "UL");
  npWbTimers.appendChild(npWbTimersList);
  const npPanelPins = getEl("np-panel-pins", "DIV"); npPanelPins.hidden = true;
  const npPinsList = getEl("np-pins-list", "DIV");
  npPanelThreads.append(thPopList, npWbFiles, npWbTimers);
  npPanelPins.appendChild(npPinsList);
  npSecTasks.append(npPanelThreads, npPanelPins);
  const npRef = getEl("np-ref", "DIV");
  const npSecOtherTopics = getEl("np-sec-other-topics", "SECTION"); npSecOtherTopics.hidden = true;
  const npOtherTopicsList = getEl("np-other-topics-list", "DIV"); npOtherTopicsList.className = "np-th-list th-pop-list is-other-topics";
  npSecOtherTopics.appendChild(npOtherTopicsList);
  const npSecPlans = getEl("np-sec-plans", "SECTION");
  const npSecFiles = getEl("np-sec-files", "SECTION");
  const npSecTimers = getEl("np-sec-timers", "SECTION");
  const npPlansList = getEl("np-plans-list", "UL");
  const npPlansTree = getEl("np-plans-tree", "DIV");
  const npPlansGroups = getEl("np-plans-groups", "DIV");
  const npPlansFoot = getEl("np-plans-foot", "DIV");
  const npFilesList = getEl("np-files-list", "UL");
  const npTimersList = getEl("np-timers-list", "UL");
  npPlansTree.append(npPlansGroups, npPlansFoot);
  npSecPlans.append(npPlansList, npPlansTree);
  npSecFiles.append(npFilesList);
  npSecTimers.append(npTimersList);
  npRef.append(npSecOtherTopics, npSecPlans, npSecFiles, npSecTimers);
  npBody.append(npSecTasks, npRef);
  notesPane.append(npHead, npBody);
  vCollie.append(collieTop, superBody, notesPane);
  appEl.appendChild(vCollie);
  doc.body.appendChild(appEl);

  for (const id of [
    "sidebar", "main", "side-list", "super-empty", "super-pending", "super-composer", "super-input",
    "super-jump", "super-search", "super-search-in", "super-search-list", "toasts", "open-notes-btn",
    "open-notes-dot", "collie-threads-dot", "np-threads-cnt", "np-threads-more", "np-pins-cnt", "np-pins-more",
    "np-plans-count", "np-plans-more", "np-files-count", "np-files-more", "np-timers-count", "np-timers-more",
    "np-wb-files-count", "np-wb-files-more", "np-wb-timers-count", "np-wb-timers-more",
    "np-other-topics-count", "np-other-topics-more",
    "np-exp-btn", "np-date", "np-tabs", "np-tab-threads", "np-tab-pins",
    "topic-crumb", "tsb-mob-back", "tsb-pill", "tsb-title", "tsb-rename-form", "tsb-title-input", "tsb-rename-err",
    "tsb-more-btn", "tsb-more-menu", "tsb-more-list", "tsb-act-pin", "tsb-act-rename", "tsb-act-sep",
    "tsb-act-close", "tsb-exit-btn", "pending-wrap", "pending-bar", "pending-list", "worker-drawer", "file-view",
  ]) {
    const el = getEl(id);
    if (!el.parentNode) doc.body.appendChild(el);
  }

  return {
    doc, byId, getEl, notesPane, npBody, npRef, npSecOtherTopics, npOtherTopicsList, npSecPlans, npSecFiles, npSecTimers, thPopList,
    setRWLog: (arr) => { rwLog = arr; },
    clearAnims: () => { animLog.length = 0; },
    getAnims: () => animLog,
    clearMoveBefore: () => { moveBeforeCalls.length = 0; },
    getMoveBefore: () => moveBeforeCalls,
    registerRO: (cb) => roCallbacks.push(cb),
    fireAllRO: () => { for (const cb of roCallbacks) cb([]); },
  };
}

const flushMicrotasks = async () => { for (let i = 0; i < 6; i++) await Promise.resolve(); };

async function runSuite(label, appSrc) {
  const dom = makeMiniDOM();
  let innerHTMLSets = 0;
  dom.thPopList._onInnerHTMLSet = () => { innerHTMLSets++; };

  const storeMap = new Map();
  let scrollEdgeScheduled = 0;
  const loc = { hash: "#/collie", pathname: "/", search: "", origin: "http://127.0.0.1:18080", href: "http://127.0.0.1:18080/#/collie" };
  const sandbox = {
    console, Math, Date, JSON, Set, Map, WeakMap, WeakSet, RegExp, Error, TypeError, Promise, Number, String, Boolean, Array, Object, Symbol,
    URL, URLSearchParams, encodeURIComponent, decodeURIComponent, parseInt, parseFloat, isNaN, isFinite, queueMicrotask,
    setTimeout: () => 1, clearTimeout: () => {}, setInterval: () => 1, clearInterval: () => {},
    requestAnimationFrame: (fn) => { fn(Date.now()); return 1; }, cancelAnimationFrame: () => {},
    performance: { now: () => Date.now() },
    CSS: { escape: (s) => String(s), supports: () => false },
    document: dom.doc, location: loc,
    history: { replaceState() {}, pushState() {} },
    navigator: { userAgent: "Mozilla/5.0", language: "zh-CN", languages: ["zh-CN"] },
    localStorage: { getItem: (k) => (storeMap.has(k) ? storeMap.get(k) : null), setItem: (k, v) => storeMap.set(k, String(v)), removeItem: (k) => storeMap.delete(k) },
    sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    matchMedia: (q) => ({ matches: q.includes("min-width: 1280px") || q.includes("hover: hover") || q.includes("pointer: fine"), addEventListener() {}, removeEventListener() {} }),
    ResizeObserver: class { constructor(cb) { this._cb = cb; dom.registerRO(cb); } observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    EventSource: class { addEventListener() {} close() {} },
    HTMLElement: class {},
    getComputedStyle: () => ({ getPropertyValue: () => "" }),
    Event: class { constructor(t) { this.type = t; } },
    CustomEvent: class { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
    addEventListener() {}, removeEventListener() {}, dispatchEvent: () => true,
    fetch: async () => ({ ok: true, status: 200, text: async () => JSON.stringify({ ok: true, agents: [], shells: [], machines: [], dirs: [], entries: [], topics: [], threads: [], workers: [] }) }),
    innerWidth: 1440, innerHeight: 900,
  };
  sandbox.window = sandbox; sandbox.self = sandbox; sandbox.globalThis = sandbox;

  const ctx = vm.createContext(sandbox);
  vm.runInContext(i18nSrc, ctx);
  vm.runInContext(cacheSrc, ctx);

  const bootMarker = "  boot();\n})();";
  assert.ok(appSrc.includes(bootMarker), label + ": expected boot() tail");
  const hook = [
    "  const __origSchedEdge = scheduleNotebookScrollEdge;",
    "  scheduleNotebookScrollEdge = () => { globalThis.__onSchedEdge(); __origSchedEdge(); };",
    "  globalThis.__T = {",
    "    init(supData, stateData = {}, opts = {}) {",
    "      booted = true; cachePreAuth = false; view = 'collie'; notesOpen = opts.notesOpen ?? true;",
    "      notesExpanded = !!opts.expanded; threadsExpanded = !!opts.expanded;",
    "      inactiveThreadsOpen = !!opts.inactiveOpen;",
    "      notesPane._slideSettleAt = 0;",
    "      notebookData = { date: '2026-12-24', tasks: [], plans: [{ id: 'p1', title: 'Goal', status: 'doing' }], artifacts: [], timers: [] };",
    "      _nbLoadSettled = true;",
    "      localState = Object.assign({ agents: [], shells: [], workspaces: [], panes: [], ok: true }, stateData);",
    "      state = mergedState();",
    "      sup = normSup(supData);",
    "      _topicInfoCache = _topicRenderKeyCache = null;",
    "      invalidateCollieThreadsMenu();",
    "      syncNotebookExpanded();",
    "      renderCollieThreadsMenu();",
    "    },",
    "    pushSup(supData, stateData) {",
    "      if (stateData) { localState = Object.assign({ agents: [], shells: [], workspaces: [], panes: [], ok: true }, stateData); state = mergedState(); }",
    "      sup = normSup(supData);",
    "      _topicInfoCache = _topicRenderKeyCache = null;",
    "      renderCollieThreadsMenu();",
    "    },",
    "    setExpanded(v) { notesExpanded = threadsExpanded = !!v; syncNotebookExpanded(); },",
    "    setInactiveOpen(v) { inactiveThreadsOpen = !!v; invalidateCollieThreadsMenu(); },",
    "    setNotesOpen(v) { notesOpen = !!v; notesPane.classList.toggle('is-hidden', !v); },",
    "    setInOuterTrans(v) { _inNotebookTransition = !!v; },",
    "    enterTopic: (r, a) => enterTopicFilter(r, '', a || r, { defaultBottom: true, immediate: true }),",
    "    exitTopic: () => exitTopicFilter({ immediate: true }),",
    "    gmNotes: () => gmNotes(),",
    "    readScrollEdge: () => readNotebookScrollEdge(),",
    "    stopTrans: () => stopNotebookTransition(),",
    "    runTrans: (fn, opts) => runNotebookTransition(fn, opts),",
    "    nbKey: (el) => _nbKey(el),",
    "    fadeSize: () => _nbFadeAnims.size,",
    "    fadeFor: (el) => _nbFadeAnims.get(el) || null,",
    "    render: () => renderCollieThreadsMenu(),",
    "    invalidate: () => invalidateCollieThreadsMenu(),",
    "    setDemo: (v) => { globalThis.__collieDemo = !!v; },",
    "  };",
    "})();",
  ].join("\n");
  sandbox.__onSchedEdge = () => { scrollEdgeScheduled++; };
  vm.runInContext(appSrc.replace(bootMarker, hook), ctx, { filename: label });
  const T = sandbox.__T;
  sandbox.CollieI18n.setLang("zh");

  const now = Date.now();
  const ago = (m) => new Date(now - m * 60000).toISOString();
  const mkTopic = (id, topic, extra = {}) => ({
    root_id: id, latest_id: id + "1", latest_at: ago(extra.mins ?? 2), topic, title: topic,
    total_count: 4, entry_ids: [id, id + "1"], ...extra,
  });
  const mkSup = (topics, extra = {}) => ({
    router: { status: "idle", alive: true },
    last_read_entry_id: "e0",
    workers: extra.workers || [],
    pending: extra.pending || [],
    entries: topics.flatMap((t) => [
      { id: t.root_id, role: "user", text: t.title, topic: t.topic, at: t.latest_at },
      { id: t.latest_id, role: "collie", text: t.title + " reply", topic: t.topic, re: { entry: t.root_id }, at: t.latest_at },
    ]),
    topics,
    earlier: !!extra.earlier,
  });

  // ── 1. Initial render (3 active, 1 inactive closed) via real keyed morph (zero innerHTML fallback) ──
  const baseTopics = () => [
    mkTopic("e2", "Topic Two", { unread: true, latest_role: "collie", mins: 4 }),
    mkTopic("e1", "Topic One", { active_workers: ["wk-1"], workers: ["wk-1"], mins: 2 }),
    mkTopic("e3", "Topic Three", { active_workers: ["wk-3"], workers: ["wk-3"], mins: 5 }),
    mkTopic("e9", "Old History", { closed: true, mins: 90 }),
  ];
  const baseWorkers = () => [
    { name: "wk-1", label: "Worker 1", status: "working", topic: "Topic One", created_at: ago(2) },
    { name: "wk-3", label: "Worker 3", status: "working", topic: "Topic Three", created_at: ago(5) },
  ];
  T.init(mkSup(baseTopics(), { workers: baseWorkers() }), {}, { expanded: false, inactiveOpen: false });
  assert.equal(innerHTMLSets, 0, label + ": must NEVER fall back to thPopList.innerHTML");

  // ── 2. P0-2: .np-th-inactive-body inert / aria-hidden sync across state changes ──
  const inactBody = dom.thPopList.querySelector(".np-th-inactive-body");
  assert.ok(inactBody, label + ": inactive body rendered");
  assert.equal(inactBody.inert, true, label + ": closed inactive body starts inert=true");
  assert.equal(inactBody.getAttribute("aria-hidden"), "true", label + ": closed inactive body starts aria-hidden=true");

  T.setInactiveOpen(true);
  T.pushSup(mkSup([
    ...baseTopics().slice(0, 3),
    mkTopic("e9", "Old History Updated", { closed: true, mins: 90 }),
  ], { workers: baseWorkers() }));
  const inactBodyAfter = dom.thPopList.querySelector(".np-th-inactive-body");
  assert.equal(inactBodyAfter, inactBody, label + ": .np-th-inactive-body node preserved across morph");
  assert.equal(inactBodyAfter.inert, false, label + ": P0-2 open inactive body clears inert");
  assert.equal(inactBodyAfter.hasAttribute("inert"), false, label + ": P0-2 open inactive body removes inert attr");
  assert.equal(inactBodyAfter.getAttribute("aria-hidden"), null, label + ": P0-2 open inactive body clears aria-hidden");

  T.setInactiveOpen(false);
  T.pushSup(mkSup([
    ...baseTopics().slice(0, 3),
    mkTopic("e9", "Old History Again", { closed: true, mins: 90 }),
  ], { workers: baseWorkers() }));
  assert.equal(inactBodyAfter.inert, true, label + ": P0-2 re-closed inactive body restores inert=true");
  assert.equal(inactBodyAfter.getAttribute("aria-hidden"), "true", label + ": P0-2 re-closed inactive body restores aria-hidden=true");

  // ── 3. P1-3 Cross-container 3<->4 reuse + dot preservation + visibility filter + R/W separation + P1-2 #np-ref single FLIP ──
  const card3 = dom.thPopList.querySelectorAll(".th-card")[2];
  assert.equal(card3.querySelector("[data-th-pick]")?.getAttribute("data-th-pick"), "e3", label + ": card3 is e3 at index 2");
  const dot3 = card3.querySelector(".th-pop-dot");
  const subDot3 = card3.querySelector(".th-wk-sub .th-pop-dot");
  assert.ok(dot3 && subDot3, label + ": card3 has both title dot and worker sub dot");
  let dotDetaches = 0;
  dot3._onDotDetach = () => { dotDetaches++; };
  subDot3._onDotDetach = () => { dotDetaches++; };

  // Expand notebook so row 3->4 move into .np-fold-more is visible; keep inactive closed to verify visibility skip.
  T.setExpanded(true);
  dom.clearAnims();
  dom.clearMoveBefore();
  const rwTrace = [];
  dom.setRWLog(rwTrace);

  // Add e0 at top (pending) -> pushes e3 from direct child #2 into brand-new .np-fold-more!
  T.pushSup(mkSup([
    mkTopic("e0", "Urgent New Topic", { pending_ids: ["e01"], pending_kind: "opt", focus_id: "e01", mins: 1 }),
    ...baseTopics().slice(0, 3),
    mkTopic("e9", "Old History Again", { closed: true, mins: 90 }),
  ], {
    pending: [{ id: "e01", topic: "Urgent New Topic", kind: "opt", at: ago(1) }],
    workers: baseWorkers(),
  }));
  dom.setRWLog(null);

  // Verify card3 & its dots were reused across thPopList -> .np-fold-more via moveBefore!
  const foldMore = dom.thPopList.querySelector(".np-fold-more:not(.np-th-inactive-fold)");
  assert.ok(foldMore, label + ": .np-fold-more created for 4th active topic");
  const movedCard3 = foldMore.querySelector(".th-card");
  assert.equal(movedCard3, card3, label + ": P1-3 card e3 reused across thPopList -> .np-fold-more");
  assert.equal(movedCard3.querySelector(".th-pop-dot"), dot3, label + ": P1-3 .th-pop-dot preserved across 3->4 move");
  assert.equal(movedCard3.querySelector(".th-wk-sub .th-pop-dot"), subDot3, label + ": P1-3 worker .th-pop-dot preserved across 3->4 move");
  assert.equal(dotDetaches, 0, label + ": live dots were never detached");
  assert.ok(dom.getMoveBefore().some((c) => c.node === card3), label + ": moveBefore used to move card3 atomically");

  // Verify strict Read-Then-Write separation (zero W followed by R after Phase 2 morph)!
  const firstW = rwTrace.findIndex((x) => x.op === "W");
  const lastR = rwTrace.map((x) => x.op).lastIndexOf("R");
  assert.ok(firstW > 0, label + ": recorded reads and writes");
  assert.ok(lastR < firstW, label + ": P1-3 strict read/write separation (zero getBoundingClientRect after el.animate)");

  // Verify P1-2: #np-ref animated ONCE, inner ref sections NOT animated separately!
  const anims1 = [...dom.getAnims()];
  assert.equal(anims1.filter((a) => a.el === dom.npRef).length, 1, label + ": P1-2 #np-ref gets exactly 1 FLIP");
  assert.equal(anims1.filter((a) => a.el === dom.npSecPlans || a.el === dom.npSecFiles || a.el === dom.npSecTimers).length, 0, label + ": P1-2 inner ref sections not separately FLIPped");

  // Verify P1-3 visibility filtering: card inside closed .np-th-inactive-body NOT sampled or animated!
  const closedHistCard = dom.thPopList.querySelector(".np-th-inactive-body .th-card");
  assert.equal(rwTrace.some((x) => x.el === closedHistCard), false, label + ": P1-3 closed inactive card skipped from R/W");

  // Verify P1-2 enter delay 45ms + backwards fill on newly entered e0!
  const card0 = dom.thPopList.querySelectorAll(".th-card")[0];
  const fade0 = T.fadeFor(card0);
  assert.ok(fade0, label + ": P1-1 entered card e0 tracked in fade slot");
  assert.equal(fade0.options.delay, 45, label + ": P1-2 enter fade uses 45ms delay");
  assert.equal(fade0.options.fill, "backwards", label + ": P1-2 enter fade uses backwards fill");
  assert.equal(fade0.keyframes[0].opacity, 0, label + ": P1-1 fade slot animates opacity only");
  assert.equal(fade0.keyframes[0].transform, undefined, label + ": P1-1 fade slot does not mix transform");

  // ── 4. P0-1 Guards while thPopList._nbAnims active + P1-1 Promise.allSettled & pure-text preservation ──
  assert.ok(dom.thPopList._nbAnims && dom.thPopList._nbAnims.length > 0, label + ": _nbAnims active during FLIP");
  assert.equal(T.gmNotes(), null, label + ": P0-1 gmNotes() returns null while _nbAnims active");
  assert.equal(T.readScrollEdge(), null, label + ": P0-1 readNotebookScrollEdge() returns null while _nbAnims active");
  const edgeBeforeRO = scrollEdgeScheduled;
  dom.fireAllRO();
  assert.equal(scrollEdgeScheduled, edgeBeforeRO, label + ": P0-1 npScrollRO silenced while _nbAnims active");

  // Pure text refresh (same layoutSig) must PRESERVE in-flight FLIP & fade!
  T.pushSup(mkSup([
    mkTopic("e0", "Urgent New Topic (edited)", { pending_ids: ["e01"], pending_kind: "opt", focus_id: "e01", mins: 1 }),
    ...baseTopics().slice(0, 3),
    mkTopic("e9", "Old History Again", { closed: true, mins: 90 }),
  ], {
    pending: [{ id: "e01", topic: "Urgent New Topic (edited)", kind: "opt", at: ago(1) }],
    workers: baseWorkers(),
  }));
  assert.equal(anims1.some((a) => a.cancelled), false, label + ": P0-1 pure text update preserves in-flight FLIP");
  assert.equal(fade0.cancelled, false, label + ": P0-1 pure text update preserves in-flight fade");

  // P1-1 Promise.allSettled: finishing shorter slide (195ms) must NOT clear _nbAnims while 240ms FLIP is pending!
  const flipBatch1 = dom.thPopList._nbAnims;
  const shorter = flipBatch1.find((a) => a.options?.duration < 240);
  const longer = flipBatch1.filter((a) => a !== shorter);
  assert.ok(shorter && longer.length > 0, label + ": batch has both shorter enter slide and longer FLIP");
  shorter.finish();
  await flushMicrotasks();
  assert.equal(dom.thPopList._nbAnims, flipBatch1, label + ": P1-1 shorter animation finish must NOT prematurely clear _nbAnims");

  // High-frequency SSE interruption: SSE #2 arrives mid-flight while e0 fade0 is STILL running!
  dom.clearAnims();
  T.pushSup(mkSup([
    mkTopic("e00", "Second Burst Topic", { pending_ids: ["e001"], pending_kind: "opt", focus_id: "e001", mins: 0 }),
    mkTopic("e0", "Urgent New Topic (edited)", { pending_ids: ["e01"], pending_kind: "opt", focus_id: "e01", mins: 1 }),
    ...baseTopics().slice(0, 3),
    mkTopic("e9", "Old History Again", { closed: true, mins: 90 }),
  ], {
    pending: [
      { id: "e001", topic: "Second Burst Topic", kind: "opt", at: ago(0) },
      { id: "e01", topic: "Urgent New Topic (edited)", kind: "opt", at: ago(1) },
    ],
    workers: baseWorkers(),
  }));
  assert.equal(fade0.cancelled, false, label + ": P1-1 high-frequency SSE interrupt keeps unfinished opacity fade alive");
  assert.equal(longer.every((a) => a.cancelled), true, label + ": P1-1 previous FLIP animations cancelled on interrupt");
  assert.ok(dom.getAnims().some((a) => a.el === card0 && a.keyframes[0].transform), label + ": P1-1 interrupted card0 gets new transform FLIP");

  // Finish all anims in batch 2 -> _nbAnims clears cleanly and schedules scroll edge!
  const flipBatch2 = [...dom.thPopList._nbAnims];
  const edgeBeforeDone = scrollEdgeScheduled;
  for (const a of flipBatch2) a.finish();
  await flushMicrotasks();
  assert.equal(dom.thPopList._nbAnims, null, label + ": P1-1 allSettled clears _nbAnims when every anim finishes");
  assert.ok(scrollEdgeScheduled > edgeBeforeDone, label + ": P1-1 scroll edge rescheduled after settle");

  // P0-1: stopNotebookTransition() cancels both _nbAnims and _nbFadeAnims!
  // Trigger a new animation batch first
  T.pushSup(mkSup([
    mkTopic("e0", "Urgent New Topic (edited)", { pending_ids: ["e01"], pending_kind: "opt", focus_id: "e01", mins: 1 }),
    ...baseTopics().slice(0, 3),
    mkTopic("e9", "Old History Again", { closed: true, mins: 90 }),
  ], {
    pending: [{ id: "e01", topic: "Urgent New Topic (edited)", kind: "opt", at: ago(1) }],
    workers: baseWorkers(),
  }));
  assert.ok(dom.thPopList._nbAnims?.length > 0, label + ": FLIP active before stopNotebookTransition");
  const activeBeforeStop = [...dom.thPopList._nbAnims];
  T.stopTrans();
  assert.equal(dom.thPopList._nbAnims, null, label + ": P0-1 stopNotebookTransition clears _nbAnims");
  assert.equal(activeBeforeStop.every((a) => a.cancelled), true, label + ": P0-1 stopNotebookTransition cancels all FLIP anims");
  assert.equal(T.fadeSize(), 0, label + ": P0-1 stopNotebookTransition cancels and clears fade anims");

  // P0-1: emptying list cancels prevAnims even though canAnim=false!
  // Move e3 back from 4th to 3rd (cross-container 4->3 reuse!)
  T.pushSup(mkSup([
    ...baseTopics().slice(0, 3),
    mkTopic("e9", "Old History Again", { closed: true, mins: 90 }),
  ], { workers: baseWorkers() }));
  assert.equal(dom.thPopList.querySelectorAll(".th-card")[2], card3, label + ": P1-3 card3 reused back 4->3 into thPopList");
  const animsBeforeEmpty = [...(dom.thPopList._nbAnims || [])];
  assert.ok(animsBeforeEmpty.length > 0, label + ": FLIP active before empty list");
  T.pushSup(mkSup([], { earlier: true }));
  assert.equal(dom.thPopList._nbAnims, null, label + ": P0-1 emptying list clears _nbAnims despite canAnim=false");
  assert.equal(animsBeforeEmpty.every((a) => a.cancelled), true, label + ": P0-1 emptying list cancels prevAnims");

  // ── 5. P1-4 & P2-2 Key Uniqueness + main-view active/inactive FLIP & zero double-FLIP ──
  const soloFold = dom.thPopList.querySelector(".np-fold-more");
  assert.ok(soloFold, label + ": soloSearchHtml rendered when list empty & sup.earlier=true");
  assert.equal(T.nbKey(soloFold), "fold-search", label + ": P1-4 soloSearchHtml gets distinct key fold-search");

  // Main-view active + inactive (expanded + open): calm sep, fold-more, fold-inact, .np-th-sec-inactive FLIP + zero double-FLIP + cross active<->inactive reuse
  T.setInactiveOpen(true);
  T.pushSup(mkSup([
    mkTopic("e1", "Focused Active", { active_workers: ["wk-1", "wk-2"], workers: ["wk-1", "wk-2"], mins: 2 }),
    mkTopic("e2", "Urgent Row", { unread: true, latest_role: "collie", mins: 3 }),
    mkTopic("e3", "Calm Row", { mins: 4 }),
    mkTopic("e4", "Extra Calm", { mins: 5 }),
    mkTopic("e9", "Hist One", { closed: true, mins: 80 }),
    mkTopic("e10", "Hist Two", { closed: true, mins: 90 }),
  ], {
    workers: [
      { name: "wk-1", label: "W1", status: "working", topic: "Focused Active", created_at: ago(2) },
      { name: "wk-2", label: "W2", status: "working", topic: "Focused Active", created_at: ago(1) },
    ],
  }));
  const mainSeps = dom.thPopList.querySelectorAll(".np-th-calm-sep");
  assert.equal(mainSeps.length, 1, label + ": main view renders calm separator");
  assert.equal(mainSeps[0].getAttribute("data-sep"), "calm", label + ": P2-2 calm separator has data-sep=calm");
  assert.equal(T.nbKey(mainSeps[0]), "sep:calm", label + ": P2-2 unique key sep:calm");
  const extraFold = dom.thPopList.querySelector(".np-fold-more:not(.np-th-inactive-fold)");
  const inactFold = dom.thPopList.querySelector(".np-th-inactive-fold");
  assert.equal(T.nbKey(extraFold), "fold-more", label + ": P1-4 extraActive fold key is fold-more");
  assert.equal(T.nbKey(inactFold), "fold-inact", label + ": P1-4 inactive fold key is fold-inact");
  const secInact = dom.thPopList.querySelector(".np-th-sec-inactive");
  const histCard1 = secInact.querySelectorAll(".th-card")[0];
  const histCard2 = secInact.querySelectorAll(".th-card")[1];
  const origHistCard = histCard1;
  const origHistDot = origHistCard.querySelector(".th-pop-dot");
  dom.clearAnims();
  // Add a new active topic -> shifts .np-th-sec-inactive down without double-FLIP on its children
  T.pushSup(mkSup([
    mkTopic("e1", "Focused Active", { active_workers: ["wk-1", "wk-2"], workers: ["wk-1", "wk-2"], mins: 2 }),
    mkTopic("e2", "Urgent Row", { unread: true, latest_role: "collie", mins: 3 }),
    mkTopic("e2b", "Second Urgent", { unread: true, latest_role: "collie", mins: 2 }),
    mkTopic("e3", "Calm Row", { mins: 4 }),
    mkTopic("e4", "Extra Calm", { mins: 5 }),
    mkTopic("e9", "Hist One", { closed: true, mins: 80 }),
    mkTopic("e10", "Hist Two", { closed: true, mins: 90 }),
  ], {
    workers: [
      { name: "wk-1", label: "W1", status: "working", topic: "Focused Active", created_at: ago(2) },
      { name: "wk-2", label: "W2", status: "working", topic: "Focused Active", created_at: ago(1) },
    ],
  }));
  const inactAnims = [...dom.getAnims()];
  assert.ok(inactAnims.some((a) => a.el === secInact && a.keyframes[0].transform), label + ": open .np-th-sec-inactive receives FLIP");
  assert.equal(inactAnims.some((a) => a.el === histCard1 || a.el === histCard2), false, label + ": P1-3 child .th-card inside open .np-th-sec-inactive gets ZERO double FLIP");

  // ── 7. P1-3 Cross active <-> inactive card pool reuse ──
  T.stopTrans();
  T.pushSup(mkSup([
    mkTopic("e1", "Focused Active", { active_workers: ["wk-1", "wk-2"], workers: ["wk-1", "wk-2"], mins: 2 }),
    mkTopic("e9", "Hist One Revived", { unread: true, latest_role: "collie", mins: 0 }),
    mkTopic("e2", "Urgent Row", { unread: true, latest_role: "collie", mins: 3 }),
    mkTopic("e3", "Calm Row", { mins: 4 }),
    mkTopic("e4", "Extra Calm", { mins: 5 }),
    mkTopic("e10", "Hist Two", { closed: true, mins: 90 }),
  ], {
    workers: [
      { name: "wk-1", label: "W1", status: "working", topic: "Focused Active", created_at: ago(2) },
      { name: "wk-2", label: "W2", status: "working", topic: "Focused Active", created_at: ago(1) },
    ],
  }));
  const revivedCard = [...dom.thPopList.children].find((c) => c.classList.contains("th-card") && c.querySelector("[data-th-pick]")?.getAttribute("data-th-pick") === "e9");
  assert.equal(revivedCard, origHistCard, label + ": P1-3 inactive card e9 reused into active list");
  assert.equal(revivedCard.querySelector(".th-pop-dot"), origHistDot, label + ": P1-3 .th-pop-dot preserved across inactive -> active move");

  // ── 6. P1-2 Topic-mode two-zone split + Focused .th-wk-list > li FLIP & .th-wk-dot preservation ──
  T.stopTrans();
  T.enterTopic("e1", "e11");
  assert.equal(dom.thPopList.querySelectorAll(".th-card").length, 1, label + ": topic mode keeps ONLY focused topic card in upper thPopList");
  assert.ok(dom.npOtherTopicsList.querySelectorAll(".th-card").length >= 4, label + ": topic mode moves remaining active & history topics into lower npOtherTopicsList");
  const otherSeps = dom.npOtherTopicsList.querySelectorAll(".np-th-calm-sep");
  assert.equal(otherSeps.length, 1, label + ": lower other-topics list keeps calm separator");
  assert.equal(otherSeps[0].getAttribute("data-sep"), "calm", label + ": lower calm separator has data-sep=calm");
  const wkList = dom.thPopList.querySelector(".th-wk-list");
  const wkLi1 = wkList.children[0], wkLi2 = wkList.children[1];
  const wkDot1 = wkLi1.querySelector(".th-wk-dot");
  let wkDotDetaches = 0;
  wkDot1._onDotDetach = () => { wkDotDetaches++; };
  dom.clearAnims();

  // Add a blocked worker wk-0 -> sorts to index 0, shifting wkLi1 & wkLi2 down!
  T.pushSup(mkSup([
    mkTopic("e1", "Focused Active", { active_workers: ["wk-1", "wk-2", "wk-0"], workers: ["wk-1", "wk-2", "wk-0"], mins: 2 }),
    mkTopic("e9", "Hist One Revived", { unread: true, latest_role: "collie", mins: 0 }),
    mkTopic("e2", "Urgent Row", { unread: true, latest_role: "collie", mins: 3 }),
    mkTopic("e3", "Calm Row", { mins: 4 }),
    mkTopic("e4", "Extra Calm", { mins: 5 }),
    mkTopic("e10", "Hist Two", { closed: true, mins: 90 }),
  ], {
    workers: [
      { name: "wk-0", label: "W0 Blocked", status: "blocked", topic: "Focused Active", created_at: ago(1) },
      { name: "wk-1", label: "W1", status: "working", topic: "Focused Active", created_at: ago(2) },
      { name: "wk-2", label: "W2", status: "working", topic: "Focused Active", created_at: ago(1) },
    ],
  }));
  const wkAnims = [...dom.getAnims()];
  assert.equal(wkDotDetaches, 0, label + ": focused .th-wk-dot preserved without detaching");
  assert.ok(wkAnims.some((a) => a.el === wkLi1 && a.keyframes[0].transform), label + ": P1-2 focused .th-wk-list > li sibling receives FLIP");
  assert.ok(wkAnims.some((a) => a.el === wkLi2 && a.keyframes[0].transform), label + ": P1-2 second focused worker li receives FLIP");

  // ── 8. P2-1 layoutSig precision: collapsed 7->8 normal workers must NOT false-trigger FLIP; toggle li FLIPs on worker change ──
  T.stopTrans();
  const mkWks = (n) => Array.from({ length: n }, (_, i) => ({
    name: "wk-f-" + (i + 1), label: "Worker " + (i + 1), status: "working", topic: "Focused Active", created_at: ago(i + 1),
  }));
  const wks7 = mkWks(7);
  T.pushSup(mkSup([
    mkTopic("e1", "Focused Active", { active_workers: wks7.map((w) => w.name), workers: wks7.map((w) => w.name), mins: 2 }),
    mkTopic("e2", "Urgent Row", { unread: true, latest_role: "collie", mins: 3 }),
  ], { workers: wks7 }));
  T.stopTrans();
  dom.clearAnims();
  const wks8 = mkWks(8);
  T.pushSup(mkSup([
    mkTopic("e1", "Focused Active", { active_workers: wks8.map((w) => w.name), workers: wks8.map((w) => w.name), mins: 2 }),
    mkTopic("e2", "Urgent Row", { unread: true, latest_role: "collie", mins: 3 }),
  ], { workers: wks8 }));
  assert.equal(dom.getAnims().length, 0, label + ": P2-1 collapsed 7->8 focused workers does NOT false-trigger FLIP");

  // Expand worker list (all 8 + toggle li), then drop 1 worker -> .th-wk-toggle li shifts up and gets FLIP!
  const toggleBtn = dom.thPopList.querySelector("[data-th-wk-more]");
  assert.ok(toggleBtn, label + ": .th-wk-toggle button rendered for 8 workers");
  dom.thPopList.dispatchEvent({ type: "click", target: toggleBtn });
  T.stopTrans();
  const toggleLi = dom.thPopList.querySelector("[data-th-wk-more]")?.parentElement;
  assert.ok(toggleLi && toggleLi.tagName === "LI", label + ": expanded .th-wk-toggle li present");
  dom.clearAnims();
  T.pushSup(mkSup([
    mkTopic("e1", "Focused Active", { active_workers: wks7.map((w) => w.name), workers: wks7.map((w) => w.name), mins: 2 }),
    mkTopic("e2", "Urgent Row", { unread: true, latest_role: "collie", mins: 3 }),
  ], { workers: wks7 }));
  assert.ok(dom.getAnims().some((a) => a.el === toggleLi && a.keyframes[0].transform), label + ": P1-2 .th-wk-toggle li receives FLIP when worker count shrinks");

  // P0-1: concurrent runNotebookTransition cancels in-flight _nbAnims BEFORE mutateFn runs!
  assert.ok(dom.thPopList._nbAnims?.length > 0, label + ": list FLIP active before runNotebookTransition");
  const inflightBeforeTrans = [...dom.thPopList._nbAnims];
  let animsInsideMutate = "unset";
  T.runTrans(() => { animsInsideMutate = dom.thPopList._nbAnims; }, { isCollapse: true });
  assert.equal(animsInsideMutate, null, label + ": P0-1 runNotebookTransition cancels _nbAnims before mutateFn measures height");
  assert.equal(inflightBeforeTrans.every((a) => a.cancelled), true, label + ": P0-1 runNotebookTransition cancelled all in-flight list FLIPs");
  T.stopTrans();

  // P0-1: hiding pane cancels active _nbAnims even when canAnim=false!
  T.pushSup(mkSup([
    mkTopic("e1", "Focused Active", { active_workers: wks8.map((w) => w.name), workers: wks8.map((w) => w.name), mins: 2 }),
    mkTopic("e2", "Urgent Row", { unread: true, latest_role: "collie", mins: 3 }),
  ], { workers: wks8 }));
  const animsBeforeHide = [...(dom.thPopList._nbAnims || [])];
  assert.ok(animsBeforeHide.length > 0, label + ": list FLIP active before hiding pane");
  T.setNotesOpen(false);
  T.pushSup(mkSup([
    mkTopic("e1", "Focused Active Hidden", { active_workers: wks8.map((w) => w.name), workers: wks8.map((w) => w.name), mins: 2 }),
    mkTopic("e2", "Urgent Row", { unread: true, latest_role: "collie", mins: 3 }),
  ], { workers: wks8 }));
  assert.equal(dom.thPopList._nbAnims, null, label + ": P0-1 hidden pane clears _nbAnims despite canAnim=false");
  assert.equal(animsBeforeHide.every((a) => a.cancelled), true, label + ": P0-1 hidden pane cancels prevAnims");
  T.setNotesOpen(true);

  // ── 9. P2-3 unified title-adjacent pin & trailing rename DOM order ──
  T.exitTopic();
  T.stopTrans();
  T.setDemo(true);
  T.invalidate();
  T.pushSup(mkSup([mkTopic("e1", "Rename Order Test", { unread: true, mins: 1 })]));
  const wrapBefore = dom.thPopList.querySelector(".th-row-wrap");
  assert.ok(wrapBefore.querySelector(".th-title-box .th-pin-btn") && !wrapBefore.querySelector(".th-rename-btn"), label + ": demo mode renders single title-adjacent pin without rename");
  assert.ok(!wrapBefore.querySelector(".th-pin-mark"), label + ": removes legacy static .th-pin-mark");
  T.setDemo(false);
  T.invalidate();
  T.pushSup(mkSup([mkTopic("e1", "Rename Order Test", { unread: true, mins: 1 })]));
  const titleKids = [...wrapBefore.querySelector(".th-title-box").children].map((c) => c.className.split(" ")[0]);
  assert.deepEqual(titleKids, ["th-pop-item", "th-pin-btn"], label + ": .th-title-box keeps single interactive .th-pin-btn directly beside .th-pop-item");
  assert.ok(wrapBefore.querySelector(".th-end .th-rename-btn"), label + ": .th-rename-btn lives cleanly inside trailing .th-end");

  assert.equal(innerHTMLSets, 0, label + ": entire suite completed with ZERO innerHTML fallbacks");
}

(async () => {
  await runSuite("web/app.js", webJS);
  await runSuite("docs/demo/app.js", demoJS);
  console.log("ALL_NOTEBOOK_LIST_ANIM_REAL_DOM_OK");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`

	out, err := runNodeScript(t, ".", script, appJSPath)
	if err != nil {
		t.Fatalf("notebook list anim real-DOM test failed: %v\n%s", err, out)
	}
}
