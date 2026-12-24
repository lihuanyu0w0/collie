package web

import (
	"os"
	"path/filepath"
	"testing"
)

// TestNotebookTopicFocusContractsAndRuntime verifies the topic-view two-zone
// Notebook layout (Upper: current topic card + active & recently finished
// workers + strictly matched topic artifacts + strictly matched topic timers;
// Divider + Lower: compact/foldable other topics + bottom goals with related
// goals hoisted first), main-view zero regression, cross-topic artifact/timer
// strict attribution guard (preventing mislabeling foreign artifacts as
// "本话题"), empty-section hiding without placeholder shells, and collapsed vs
// expanded state toggling against real DOM trees on both web/ and docs/demo/.
func TestNotebookTopicFocusContractsAndRuntime(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	appJSPath := filepath.Join(tmpDir, "app.js")
	appCSSPath := filepath.Join(tmpDir, "app.css")
	if err := os.WriteFile(appJSPath, AppJS(), 0o600); err != nil {
		t.Fatalf("write app.js: %v", err)
	}
	if err := os.WriteFile(appCSSPath, AppCSS(), 0o600); err != nil {
		t.Fatalf("write app.css: %v", err)
	}

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const webJS = fs.readFileSync(process.argv[1], "utf8");
const webCSS = fs.readFileSync(process.argv[2], "utf8");
const htmlSrc = fs.readFileSync(path.join(process.cwd(), "index.html"), "utf8");
const i18nSrc = fs.readFileSync(path.join(process.cwd(), "i18n.js"), "utf8");
const cacheSrc = fs.readFileSync(path.join(process.cwd(), "cache.js"), "utf8");
const demoJS = fs.readFileSync(path.join(process.cwd(), "..", "docs", "demo", "app.js"), "utf8");
const demoCSS = fs.readFileSync(path.join(process.cwd(), "..", "docs", "demo", "app.css"), "utf8");

// 1. HTML, CSS & i18n aesthetic + sync contracts
assert.ok(
  htmlSrc.indexOf('id="collie-threads-list"') < htmlSrc.indexOf('id="np-wb-files"') &&
  htmlSrc.indexOf('id="np-wb-files"') < htmlSrc.indexOf('id="np-wb-timers"') &&
  htmlSrc.indexOf('id="np-wb-timers"') < htmlSrc.indexOf('id="np-ref"') &&
  htmlSrc.indexOf('id="np-ref"') < htmlSrc.indexOf('id="np-sec-other-topics"') &&
  htmlSrc.indexOf('id="np-sec-other-topics"') < htmlSrc.indexOf('id="np-sec-plans"'),
  "web/index.html must maintain real DOM two-zone order: current topic -> topic files -> topic timers -> divider (#np-ref) -> other topics -> goals"
);
for (const [label, css] of [["web/app.css", webCSS], ["docs/demo/app.css", demoCSS]]) {
  assert.ok(css.includes(".th-card.is-topic-focused > .th-row-wrap.is-active::before"), label + ": focused topic uses subtle 2px left accent bar");
  assert.ok(css.includes(".th-wk-list::before"), label + ": expanded worker list uses 1px vertical guide rail");
  assert.ok(css.includes(".th-wk-sub.is-exp"), label + ": expanded worker row rule present");
  assert.ok(css.includes(".th-wk-dot.is-done") && css.includes(".th-wk-sub.is-exp.is-done"), label + ": recently finished worker uses calm hollow dot and subdued text");
  assert.ok(css.includes(".th-wk-toggle"), label + ": overflow worker toggle rule present");
  assert.ok(css.includes(".np-wb-sec") && css.includes(".np-other-topics-sec.is-other-open .np-fold"), label + ": upper workbench and lower other-topics fold rules present");
  assert.ok(css.includes(".np-cur-tag"), label + ": subtle current-topic inline tag rule present");
  assert.ok(css.includes(".np-file.is-cur::before, .np-timer-btn.is-cur::before"), label + ": matched artifacts and timers share 2px left bar");
  const wkListRule = (css.match(/\.th-wk-list\s*\{([^}]*)\}/) || [])[1] || "";
  assert.ok(wkListRule && !wkListRule.includes("border:") && !wkListRule.includes("box-shadow") && !wkListRule.includes("background"), label + ": .th-wk-list stays frameless with zero card box chrome");
  const curTagRule = (css.match(/\.np-cur-tag\s*\{([^}]*)\}/) || [])[1] || "";
  assert.ok(curTagRule && !curTagRule.includes("border") && !curTagRule.includes("background"), label + ": .np-cur-tag stays pure typographic label with zero badge box");
  assert.ok(css.includes(".notepane .th-wk-sub.is-exp") && css.includes("min-block-size: 30px"), label + ": narrow/mobile drawer enforces touch-friendly row height");
  assert.ok(css.includes(".notepane .th-wk-dot") || css.includes(".th-wk-dot, .th-wk-toggle"), label + ": prefers-reduced-motion covers worker dot and toggle");
}
for (const key of [
  "notes.expandMoreWorkers", "notes.collapseMoreWorkers", "notes.thisTopicTag",
  "notes.workerDoneCue", "notes.workerDoneAt", "notes.topicFiles", "notes.topicTimers",
  "notes.otherTopics", "notes.expandOtherTopics", "notes.collapseOtherTopics",
]) {
  assert.ok(i18nSrc.includes('"' + key + '"'), "web/i18n.js missing key " + key);
}
const emojiRe = /[\u{1F300}-\u{1FAFF}\u{2600}-\u{26FF}\u{2700}-\u{27BF}]/u;
for (const rel of ["js/16-notebook.js", "js/17a-notebook-threads.js", "css/03-responsive-views-pickers.css", "css/05-notebook-sidecard.css"]) {
  assert.equal(emojiRe.test(fs.readFileSync(path.join(process.cwd(), rel), "utf8")), false, rel + " must contain zero colored emoji");
}

function decodeEnt(s) {
  return String(s || "").replace(/&quot;/g, '"').replace(/&#39;/g, "'").replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&amp;/g, "&");
}

// Real lightweight DOM supporting full parent/child tree, HTML parsing, querySelector/All, closest, classList, dataset, inert, hidden.
function makeRealDOM() {
  const VOID_TAGS = new Set(["IMG", "INPUT", "BR", "HR", "META", "LINK", "PATH", "CIRCLE", "LINE", "RECT", "POLYLINE", "POLYGON"]);
  const byId = new Map();

  function parseAtom(sel) {
    const out = { tag: "", id: "", classes: [], attrs: [], notClasses: [] };
    let s = sel.trim();
    s = s.replace(/:not\(\.([a-zA-Z0-9_-]+)\)/g, (_, c) => { out.notClasses.push(c); return ""; });
    s = s.replace(/\[([a-zA-Z0-9_-]+)(?:=(?:"([^"]*)"|'([^']*)'|([^\]]*)))?\]/g, (_, k, v1, v2, v3) => {
      out.attrs.push([k, v1 !== undefined ? v1 : v2 !== undefined ? v2 : v3]);
      return "";
    });
    s = s.replace(/#([a-zA-Z0-9_-]+)/g, (_, id) => { out.id = id; return ""; });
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
  function matchSel(el, selector) {
    for (const raw of String(selector || "").split(",")) {
      const s = raw.trim();
      if (!s) continue;
      const parts = [];
      let buf = "", comb = "", i = 0;
      while (i < s.length) {
        const ch = s[i];
        if (ch === ">") {
          if (buf.trim()) parts.push({ comb, atom: parseAtom(buf.trim()) });
          buf = ""; comb = ">"; i++;
          while (i < s.length && s[i] === " ") i++;
        } else if (ch === " ") {
          while (i < s.length && s[i] === " ") i++;
          if (s[i] === ">") continue;
          if (buf.trim()) { parts.push({ comb, atom: parseAtom(buf.trim()) }); buf = ""; comb = " "; }
        } else { buf += ch; i++; }
      }
      if (buf.trim()) parts.push({ comb, atom: parseAtom(buf.trim()) });
      if (!parts.length) continue;
      let idx = parts.length - 1, cur = el, ok = matchAtom(cur, parts[idx].atom);
      while (ok && idx > 0) {
        const rel = parts[idx].comb, target = parts[idx - 1].atom;
        if (rel === ">") {
          cur = cur.parentNode;
          ok = !!(cur && matchAtom(cur, target));
        } else {
          let p = cur.parentNode, hit = null;
          while (p) { if (matchAtom(p, target)) { hit = p; break; } p = p.parentNode; }
          cur = hit; ok = !!hit;
        }
        idx--;
      }
      if (ok) return true;
    }
    return false;
  }

  class MiniText {
    constructor(data) { this.nodeType = 3; this._data = String(data || ""); this.parentNode = null; }
    get textContent() { return this._data; }
    set textContent(v) { this._data = String(v ?? ""); }
  }

  class MiniElement {
    constructor(tagName, id = "") {
      this.nodeType = 1;
      this.tagName = String(tagName || "DIV").toUpperCase();
      this.parentNode = null;
      this.childNodes = [];
      this._attrs = new Map();
      this._listeners = new Map();
      this._styles = new Map();
      this._classes = new Set();
      this.value = "";
      this.placeholder = "";
      this.checked = false;
      this.disabled = false;
      this.open = false;
      this.tabIndex = 0;
      this.scrollTop = 0;
      this.scrollHeight = 420;
      this.clientHeight = 420;
      this.clientWidth = 256;
      this.offsetWidth = 256;
      this.offsetHeight = 32;
      this.style = {
        transform: "", opacity: "", transition: "", height: "",
        setProperty: (k, v) => this._styles.set(k, String(v)),
        removeProperty: (k) => this._styles.delete(k),
        getPropertyValue: (k) => this._styles.get(k) || "",
      };
      const self = this;
      this.dataset = new Proxy({}, {
        get(_, prop) {
          const k = "data-" + String(prop).replace(/[A-Z]/g, (m) => "-" + m.toLowerCase());
          return self._attrs.has(k) ? self._attrs.get(k) : undefined;
        },
        set(_, prop, val) {
          const k = "data-" + String(prop).replace(/[A-Z]/g, (m) => "-" + m.toLowerCase());
          self.setAttribute(k, String(val));
          return true;
        },
        deleteProperty(_, prop) {
          const k = "data-" + String(prop).replace(/[A-Z]/g, (m) => "-" + m.toLowerCase());
          self.removeAttribute(k);
          return true;
        },
        has(_, prop) {
          const k = "data-" + String(prop).replace(/[A-Z]/g, (m) => "-" + m.toLowerCase());
          return self._attrs.has(k);
        },
      });
      this.classList = {
        add: (...cs) => { for (const c of cs) if (c) self._classes.add(c); self._syncClassAttr(); },
        remove: (...cs) => { for (const c of cs) if (c) self._classes.delete(c); self._syncClassAttr(); },
        toggle: (c, f) => { const on = f === undefined ? !self._classes.has(c) : !!f; if (on) self._classes.add(c); else self._classes.delete(c); self._syncClassAttr(); return on; },
        contains: (c) => self._classes.has(c),
        toString: () => [...self._classes].join(" "),
      };
      if (id) this.id = id;
    }
    _syncClassAttr() {
      const s = [...this._classes].join(" ");
      if (s) this._attrs.set("class", s); else this._attrs.delete("class");
    }
    get id() { return this._attrs.get("id") || ""; }
    set id(v) {
      const old = this._attrs.get("id");
      if (old && byId.get(old) === this) byId.delete(old);
      if (v) { this._attrs.set("id", String(v)); byId.set(String(v), this); }
      else this._attrs.delete("id");
    }
    get className() { return [...this._classes].join(" "); }
    set className(v) {
      this._classes.clear();
      for (const c of String(v || "").trim().split(/\s+/)) if (c) this._classes.add(c);
      this._syncClassAttr();
    }
    get hidden() { return this._attrs.has("hidden"); }
    set hidden(v) { if (v) this._attrs.set("hidden", ""); else this._attrs.delete("hidden"); }
    get inert() { return this._attrs.has("inert"); }
    set inert(v) { if (v) this._attrs.set("inert", ""); else this._attrs.delete("inert"); }
    get title() { return this._attrs.get("title") || ""; }
    set title(v) { if (v === "" || v == null) this._attrs.delete("title"); else this._attrs.set("title", String(v)); }
    get children() { return this.childNodes.filter((n) => n.nodeType === 1); }
    get parentElement() { return this.parentNode && this.parentNode.nodeType === 1 ? this.parentNode : null; }
    get isConnected() { let c = this; while (c) { if (c === doc.body || c === doc.documentElement) return true; c = c.parentNode; } return false; }
    get offsetParent() { return this.hidden ? null : {}; }
    get attributes() {
      const arr = [];
      for (const [name, value] of this._attrs) arr.push({ name, value });
      return arr;
    }
    setAttribute(k, v) {
      const key = String(k), val = String(v);
      if (key === "id") { this.id = val; return; }
      if (key === "class") { this.className = val; return; }
      this._attrs.set(key, val);
    }
    getAttribute(k) { return this._attrs.has(k) ? this._attrs.get(k) : null; }
    hasAttribute(k) { return this._attrs.has(k); }
    removeAttribute(k) {
      if (k === "id") { this.id = ""; return; }
      if (k === "class") { this.className = ""; return; }
      this._attrs.delete(k);
    }
    appendChild(child) {
      if (!child) return child;
      if (child.parentNode) child.parentNode.removeChild(child);
      child.parentNode = this;
      this.childNodes.push(child);
      return child;
    }
    insertBefore(child, ref) {
      if (!ref) return this.appendChild(child);
      if (child.parentNode) child.parentNode.removeChild(child);
      const idx = this.childNodes.indexOf(ref);
      child.parentNode = this;
      if (idx < 0) this.childNodes.push(child); else this.childNodes.splice(idx, 0, child);
      return child;
    }
    removeChild(child) {
      const idx = this.childNodes.indexOf(child);
      if (idx >= 0) this.childNodes.splice(idx, 1);
      if (child) child.parentNode = null;
      return child;
    }
    append(...nodes) { for (const n of nodes) this.appendChild(typeof n === "string" ? new MiniText(n) : n); }
    remove() { this.parentNode?.removeChild?.(this); }
    contains(n) { let c = n; while (c) { if (c === this) return true; c = c.parentNode; } return false; }
    matches(sel) { return matchSel(this, sel); }
    closest(sel) { let c = this; while (c && c.nodeType === 1) { if (matchSel(c, sel)) return c; c = c.parentNode; } return null; }
    querySelectorAll(sel) {
      const out = [];
      const walk = (n) => {
        for (const c of n.childNodes) {
          if (c.nodeType === 1) {
            if (matchSel(c, sel)) out.push(c);
            walk(c);
          }
        }
      };
      walk(this);
      return out;
    }
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
    isEqualNode(other) {
      if (!other || other.nodeType !== 1 || other.tagName !== this.tagName) return false;
      if (this._attrs.size !== other._attrs.size) return false;
      for (const [k, v] of this._attrs) if (other._attrs.get(k) !== v) return false;
      if (this.childNodes.length !== other.childNodes.length) return false;
      for (let i = 0; i < this.childNodes.length; i++) {
        const a = this.childNodes[i], b = other.childNodes[i];
        if (a.nodeType !== b.nodeType) return false;
        if (a.nodeType === 3) { if (a._data !== b._data) return false; }
        else if (!a.isEqualNode(b)) return false;
      }
      return true;
    }
    get textContent() { return this.childNodes.map((n) => n.textContent).join(""); }
    set textContent(v) {
      for (const c of this.childNodes) c.parentNode = null;
      this.childNodes = [];
      const s = String(v ?? "");
      if (s) this.appendChild(new MiniText(s));
    }
    get innerHTML() {
      const ser = (n) => {
        if (n.nodeType === 3) return n._data;
        const tag = n.tagName.toLowerCase();
        let attrs = "";
        for (const [k, v] of n._attrs) attrs += v === "" ? (" " + k) : (" " + k + '="' + String(v).replace(/"/g, "&quot;") + '"');
        if (VOID_TAGS.has(n.tagName)) return "<" + tag + attrs + ">";
        return "<" + tag + attrs + ">" + n.childNodes.map(ser).join("") + "</" + tag + ">";
      };
      return this.childNodes.map(ser).join("");
    }
    set innerHTML(html) {
      for (const c of this.childNodes) c.parentNode = null;
      this.childNodes = [];
      const s = String(html || "");
      if (!s) return;
      const stack = [this];
      const tagRe = /<\/?([a-zA-Z][a-zA-Z0-9-]*)((?:\s+[^<>]*?)?)(\/?)>/g;
      let lastIdx = 0, m;
      while ((m = tagRe.exec(s)) !== null) {
        if (m.index > lastIdx) stack[stack.length - 1].appendChild(new MiniText(decodeEnt(s.slice(lastIdx, m.index))));
        const full = m[0], tag = m[1].toUpperCase(), attrStr = m[2] || "", selfClose = m[3] === "/" || VOID_TAGS.has(tag);
        if (full.startsWith("</")) {
          for (let j = stack.length - 1; j >= 1; j--) { if (stack[j].tagName === tag) { stack.length = j; break; } }
        } else {
          const el = new MiniElement(tag);
          const aRe = /([a-zA-Z0-9_:-]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>` + "`" + `]+)))?/g;
          let am;
          while ((am = aRe.exec(attrStr)) !== null) {
            const val = am[2] !== undefined ? decodeEnt(am[2]) : am[3] !== undefined ? decodeEnt(am[3]) : am[4] !== undefined ? decodeEnt(am[4]) : "";
            el.setAttribute(am[1], val);
          }
          stack[stack.length - 1].appendChild(el);
          if (!selfClose) stack.push(el);
        }
        lastIdx = tagRe.lastIndex;
      }
      if (lastIdx < s.length) stack[stack.length - 1].appendChild(new MiniText(decodeEnt(s.slice(lastIdx))));
    }
    addEventListener(t, fn) { if (!this._listeners.has(t)) this._listeners.set(t, []); this._listeners.get(t).push(fn); }
    removeEventListener(t, fn) { const l = this._listeners.get(t); if (l) { const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); } }
    dispatchEvent(ev) {
      const e = { defaultPrevented: false, stopped: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() { this.stopped = true; }, target: this, currentTarget: this, ...ev };
      let cur = this;
      while (cur && !e.stopped) {
        e.currentTarget = cur;
        for (const fn of [...(cur._listeners?.get(e.type) || [])]) fn(e);
        cur = cur.parentNode;
      }
      return e;
    }
    focus() {} blur() {} select() {} scrollTo() {} scrollIntoView() {}
    getBoundingClientRect() { return { top: 0, left: 0, right: 256, bottom: 400, width: 256, height: 400 }; }
    getAnimations() { return []; }
  }

  const stubBySel = new Map();
  const doc = {
    documentElement: new MiniElement("HTML", "html"),
    body: new MiniElement("BODY", "body"),
    hidden: false, visibilityState: "visible", activeElement: null,
    createElement: (t) => new MiniElement(t),
    createTextNode: (t) => new MiniText(t),
    createDocumentFragment: () => new MiniElement("#FRAGMENT"),
    getElementById: (id) => {
      if (!byId.has(id)) byId.set(id, new MiniElement("DIV", id));
      return byId.get(id);
    },
    querySelector: (sel) => {
      if (sel === "dialog[open]" || String(sel || "").includes(":focus")) return null;
      const m = String(sel || "").match(/^#([a-zA-Z0-9_-]+)$/);
      if (m) {
        if (!byId.has(m[1])) byId.set(m[1], new MiniElement("DIV", m[1]));
        return byId.get(m[1]);
      }
      const hit = doc.body.querySelector(sel);
      if (hit) return hit;
      if (!stubBySel.has(sel)) stubBySel.set(sel, new MiniElement("DIV"));
      return stubBySel.get(sel);
    },
    querySelectorAll: (sel) => doc.body.querySelectorAll(sel),
    addEventListener() {}, removeEventListener() {},
  };
  doc.documentElement.appendChild(doc.body);

  const mk = (id, tag = "DIV", cls = "") => { const e = new MiniElement(tag, id); if (cls) e.className = cls; return e; };
  const appEl = mk("app"), vCollie = mk("v-collie", "SECTION");
  const collieTop = mk("", "HEADER", "collie-top");
  const superBody = mk("super-body", "DIV", "super-body");
  const superThread = mk("super-thread", "DIV");
  superBody.appendChild(superThread);

  // Build exact real nested notebook DOM matching web/index.html
  const notesPane = mk("notes-pane", "ASIDE", "notepane");
  const npHead = mk("np-head", "HEADER");
  const npDate = mk("np-date", "SPAN");
  const npExpBtn = mk("np-exp-btn", "BUTTON");
  npHead.append(npDate, npExpBtn);
  const npBody = mk("np-body", "DIV");

  const npSecTasks = mk("np-sec-tasks", "SECTION", "np-sec np-sec-primary");
  const npTabs = mk("np-tabs", "DIV");
  const npTabThreads = mk("np-tab-threads", "BUTTON"); npTabThreads.dataset.npTab = "threads";
  const npTabPins = mk("np-tab-pins", "BUTTON"); npTabPins.dataset.npTab = "pins";
  const npThreadsCnt = mk("np-threads-cnt", "SPAN");
  const npPinsCnt = mk("np-pins-cnt", "SPAN");
  const npThreadsMore = mk("np-threads-more", "BUTTON", "np-more-pill");
  const npPinsMore = mk("np-pins-more", "BUTTON", "np-more-pill");
  npTabs.append(npTabThreads, npTabPins, npThreadsCnt, npPinsCnt);
  const npPanelThreads = mk("np-panel-threads", "DIV", "np-sec-panel");
  const thPopList = mk("collie-threads-list", "DIV", "np-th-list th-pop-list");
  const npWbFiles = mk("np-wb-files", "SECTION", "np-wb-sec"); npWbFiles.hidden = true;
  const npWbFilesCount = mk("np-wb-files-count", "SPAN");
  const npWbFilesMore = mk("np-wb-files-more", "BUTTON", "np-more-pill np-wb-more"); npWbFilesMore.dataset.npWbMore = "files"; npWbFilesMore.hidden = true;
  const npWbFilesList = mk("np-wb-files-list", "UL", "np-list");
  npWbFiles.append(npWbFilesCount, npWbFilesMore, npWbFilesList);
  const npWbTimers = mk("np-wb-timers", "SECTION", "np-wb-sec"); npWbTimers.hidden = true;
  const npWbTimersCount = mk("np-wb-timers-count", "SPAN");
  const npWbTimersMore = mk("np-wb-timers-more", "BUTTON", "np-more-pill np-wb-more"); npWbTimersMore.dataset.npWbMore = "timers"; npWbTimersMore.hidden = true;
  const npWbTimersList = mk("np-wb-timers-list", "UL", "np-list");
  npWbTimers.append(npWbTimersCount, npWbTimersMore, npWbTimersList);
  npPanelThreads.append(thPopList, npWbFiles, npWbTimers);
  const npPanelPins = mk("np-panel-pins", "DIV", "np-sec-panel"); npPanelPins.hidden = true;
  const npPinsList = mk("np-pins-list", "DIV");
  npPanelPins.appendChild(npPinsList);
  npSecTasks.append(npTabs, npThreadsMore, npPinsMore, npPanelThreads, npPanelPins);

  const npRef = mk("np-ref", "DIV", "np-ref");
  const npSecOtherTopics = mk("np-sec-other-topics", "SECTION", "np-sec np-ref-sec np-other-topics-sec"); npSecOtherTopics.hidden = true;
  const npOtherToggle = mk("", "BUTTON", "np-sec-toggle"); npOtherToggle.setAttribute("data-np-other-topics-toggle", ""); npOtherToggle.setAttribute("aria-expanded", "true");
  const npOtherTopicsCount = mk("np-other-topics-count", "SPAN", "np-sec-count");
  npOtherToggle.appendChild(npOtherTopicsCount);
  const npOtherTopicsMore = mk("np-other-topics-more", "BUTTON", "np-other-more-btn"); npOtherTopicsMore.setAttribute("data-np-other-topics-more", ""); npOtherTopicsMore.hidden = true;
  const npBodyOtherTopics = mk("np-body-other-topics", "DIV", "np-sec-body");
  const npOtherTopicsList = mk("np-other-topics-list", "DIV", "np-th-list th-pop-list is-other-topics");
  npBodyOtherTopics.appendChild(npOtherTopicsList);
  npSecOtherTopics.append(npOtherToggle, npOtherTopicsMore, npBodyOtherTopics);

  const npSecPlans = mk("np-sec-plans", "SECTION", "np-sec np-ref-sec"); npSecPlans.hidden = true;
  const npPlansCount = mk("np-plans-count", "SPAN");
  const npPlansMore = mk("np-plans-more", "BUTTON", "np-more-pill"); npPlansMore.dataset.npRefMore = "plans";
  const npPlansList = mk("np-plans-list", "UL", "np-list");
  const npPlansTree = mk("np-plans-tree", "DIV"); npPlansTree.hidden = true;
  const npPlansGroups = mk("np-plans-groups", "DIV");
  const npPlansFoot = mk("np-plans-foot", "DIV");
  npPlansTree.append(npPlansGroups, npPlansFoot);
  npSecPlans.append(npPlansCount, npPlansMore, npPlansList, npPlansTree);

  const npSecFiles = mk("np-sec-files", "SECTION", "np-sec np-ref-sec");
  const npFilesCount = mk("np-files-count", "SPAN");
  const npFilesMore = mk("np-files-more", "BUTTON", "np-more-pill"); npFilesMore.dataset.npRefMore = "files";
  const npFilesList = mk("np-files-list", "UL", "np-list");
  npSecFiles.append(npFilesCount, npFilesMore, npFilesList);

  const npSecTimers = mk("np-sec-timers", "SECTION", "np-sec np-ref-sec");
  const npTimersCount = mk("np-timers-count", "SPAN");
  const npTimersMore = mk("np-timers-more", "BUTTON", "np-more-pill"); npTimersMore.dataset.npRefMore = "timers";
  const npTimersList = mk("np-timers-list", "UL", "np-list");
  npSecTimers.append(npTimersCount, npTimersMore, npTimersList);

  npRef.append(npSecOtherTopics, npSecPlans, npSecFiles, npSecTimers);
  npBody.append(npSecTasks, npRef);
  notesPane.append(npHead, npBody);
  vCollie.append(collieTop, superBody, notesPane);
  appEl.appendChild(vCollie);
  doc.body.appendChild(appEl);

  for (const id of [
    "sidebar", "main", "side-list", "super-empty", "super-pending", "super-composer", "super-input",
    "super-jump", "super-search", "super-search-in", "super-search-list", "toasts", "open-notes-btn",
    "open-notes-dot", "collie-threads-dot", "notes-scrim", "np-close", "np-handle",
    "topic-crumb", "tsb-mob-back", "tsb-pill", "tsb-title", "tsb-rename-form", "tsb-title-input", "tsb-rename-err",
    "tsb-more-btn", "tsb-more-menu", "tsb-more-list", "tsb-act-pin", "tsb-act-rename", "tsb-act-sep",
    "tsb-act-close", "tsb-exit-btn", "pending-wrap", "pending-bar", "pending-list", "worker-drawer", "file-view",
  ]) {
    if (!byId.has(id)) doc.body.appendChild(mk(id));
  }

  return {
    doc, notesPane, npBody, npSecTasks, npPanelThreads, thPopList,
    npWbFiles, npWbFilesList, npWbFilesCount, npWbFilesMore,
    npWbTimers, npWbTimersList, npWbTimersCount, npWbTimersMore,
    npRef, npSecOtherTopics, npOtherToggle, npOtherTopicsList, npOtherTopicsCount, npOtherTopicsMore,
    npSecPlans, npPlansList, npPlansTree, npPlansGroups,
    npSecFiles, npFilesList, npSecTimers, npTimersList,
  };
}

// 2. Real DOM runtime suite against both web/app.js and docs/demo/app.js
async function runRuntimeSuite(label, appSrc) {
  const dom = makeRealDOM();
  const storeMap = new Map();
  let mockWidth = 1440;
  const loc = { hash: "#/collie", pathname: "/", search: "", origin: "http://127.0.0.1:18080", href: "http://127.0.0.1:18080/#/collie" };
  const sandbox = {
    console, Math, Date, JSON, Set, Map, WeakMap, WeakSet, RegExp, Error, TypeError, Promise, Number, String, Boolean, Array, Object, Symbol,
    URL, URLSearchParams, encodeURIComponent, decodeURIComponent, parseInt, parseFloat, isNaN, isFinite, queueMicrotask,
    setTimeout: () => 1, clearTimeout: () => {}, setInterval: () => 1, clearInterval: () => {},
    requestAnimationFrame: (fn) => { fn(Date.now()); return 1; }, cancelAnimationFrame: () => {},
    performance: { now: () => Date.now() },
    CSS: { escape: (s) => String(s), supports: () => false },
    document: dom.doc, location: loc,
    history: { replaceState(_s, _t, u) { const i = String(u || "").indexOf("#"); loc.hash = i >= 0 ? String(u).slice(i) : ""; }, pushState() {} },
    navigator: { userAgent: "Mozilla/5.0", language: "zh-CN", languages: ["zh-CN"] },
    localStorage: { getItem: (k) => (storeMap.has(k) ? storeMap.get(k) : null), setItem: (k, v) => storeMap.set(k, String(v)), removeItem: (k) => storeMap.delete(k) },
    sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    matchMedia: (q) => ({ matches: q.includes("min-width: 1280px") ? mockWidth >= 1280 : (q.includes("hover: hover") || q.includes("pointer: fine")), addEventListener() {}, removeEventListener() {} }),
    ResizeObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    EventSource: class { addEventListener() {} close() {} },
    HTMLElement: class {},
    getComputedStyle: () => ({ getPropertyValue: () => "" }),
    Event: class { constructor(t) { this.type = t; } },
    CustomEvent: class { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
    addEventListener() {}, removeEventListener() {}, dispatchEvent: () => true,
    fetch: async () => ({ ok: true, status: 200, text: async () => JSON.stringify({ ok: true, agents: [], shells: [], machines: [], dirs: [], entries: [], topics: [], threads: [], workers: [] }) }),
  };
  Object.defineProperty(sandbox, "innerWidth", { get: () => mockWidth });
  Object.defineProperty(sandbox, "innerHeight", { get: () => 900 });
  sandbox.window = sandbox; sandbox.self = sandbox; sandbox.globalThis = sandbox;

  const ctx = vm.createContext(sandbox);
  vm.runInContext(i18nSrc, ctx);
  vm.runInContext(cacheSrc, ctx);

  const openedWorkers = [];
  const bootMarker = "  boot();\n})();";
  assert.ok(appSrc.includes(bootMarker), label + ": expected boot() tail");
  const hook = [
    "  openWorkerDrawer = (opts) => { globalThis.__openedWorkers.push(opts); };",
    "  globalThis.__T = {",
    "    getState: () => ({ activeThreadRoot, wkExpRoot: _nbWkExpRoot, notesExpanded, otherExp: _npOtherTopicsExpanded, otherFold: _npOtherTopicsFolded, sidePaneActiveMode }),",
    "    setup: ({ supData, stateData, nbData, detailTopic }) => {",
    "      booted = true; cachePreAuth = false; view = 'collie'; notesOpen = true; sidePaneActiveMode = 'threads';",
    "      localState = Object.assign({ agents: [], shells: [], workspaces: [], panes: [], ok: true }, stateData || {});",
    "      state = mergedState();",
    "      sup = normSup(supData);",
    "      _threadTopicDetail = detailTopic ? { revision: sup.chat_revision || 0, topic: detailTopic } : null;",
    "      notebookData = nbData; _nbLoadSettled = true;",
    "      _topicInfoCache = _topicRenderKeyCache = null;",
    "      invalidateCollieThreadsMenu();",
    "      _lastNotebookRenderKey = ''; _lastNpRefSig = ''; _lastNpExpandedSig = '';",
    "      renderNotebook({ noMorph: true });",
    "      renderCollieThreadsMenu();",
    "    },",
    "    enterTopicFilter, exitTopicFilter, renderCollieThreadsMenu, renderNotebook, setNotesExpanded, switchNotebookTab,",
    "  };",
    "})();",
  ].join("\n");
  sandbox.__openedWorkers = openedWorkers;
  vm.runInContext(appSrc.replace(bootMarker, hook), ctx, { filename: label });
  const T = sandbox.__T;
  sandbox.CollieI18n.setLang("zh");

  const now = Date.now();
  const minAgo = (m) => new Date(now - m * 60000).toISOString();
  const hrAgo = (h) => new Date(now - h * 3600000).toISOString();
  const minLater = (m) => new Date(now + m * 60000).toISOString();
  const waitRunA = minLater(25);
  const waitRunGlobal = minLater(10);

  const baseData = {
    stateData: {
      agents: [
        { pane_id: "p1", name: "wk-alpha-1", kind: "codex", status: "working", is_agent: true, created_at: minAgo(4), todo: { done: 1, step: 2, total: 5, current: "Run parser benchmark" } },
        { pane_id: "p2", name: "wk-alpha-2", kind: "codex", status: "blocked", is_agent: true, created_at: minAgo(9) },
        { pane_id: "p3", name: "wk-alpha-3", kind: "codex", status: "working", is_agent: true, created_at: minAgo(12) },
        { pane_id: "p4", name: "wk-alpha-4", kind: "codex", status: "working", is_agent: true, created_at: minAgo(2) },
        { pane_id: "p5", name: "wk-other-1", kind: "codex", status: "working", is_agent: true, created_at: minAgo(7) },
      ],
    },
    supData: {
      router: { status: "idle", alive: true },
      last_read_entry_id: "e1",
      pinned_topics: ["顶置规划"],
      waiting_timers: [{ topic: "渲染引擎压测", next_run: waitRunA }],
      workers: [
        { name: "wk-alpha-1", label: "索引构建压测", kind: "codex", status: "working", pane_id: "p1", topic: "渲染引擎压测", created_at: minAgo(4) },
        { name: "wk-alpha-2", label: "线上配置核对", kind: "codex", status: "blocked", pane_id: "p2", topic: "渲染引擎压测", created_at: minAgo(9) },
        { name: "wk-alpha-3", label: "内存泄漏采样", kind: "codex", status: "working", pane_id: "p3", topic: "渲染引擎压测", created_at: minAgo(12) },
        { name: "wk-alpha-4", label: "前端首屏对账", kind: "codex", status: "working", pane_id: "p4", topic: "渲染引擎压测", created_at: minAgo(2) },
        { name: "wk-alpha-done", label: "基线样本清洗", kind: "codex", status: "done", ended: true, topic: "渲染引擎压测", created_at: minAgo(45), report_at: minAgo(6) },
        { name: "wk-alpha-stale", label: "上周旧脚本", kind: "codex", status: "done", ended: true, topic: "渲染引擎压测", created_at: hrAgo(72), report_at: hrAgo(70) },
        { name: "wk-other-1", label: "顶置巡检任务", kind: "codex", status: "working", pane_id: "p5", topic: "顶置规划", created_at: minAgo(7) },
        { name: "wk-other-done", label: "隔壁已完工任务", kind: "codex", status: "done", ended: true, topic: "顶置规划", created_at: minAgo(30), report_at: minAgo(3) },
      ],
      pending: [
        { id: "e31", topic: "发版拍板", summary: "确认是否今晚发布", kind: "opt", at: minAgo(3) },
      ],
      entries: [
        { id: "e1", role: "user", text: "顶置规划开始", topic: "顶置规划", at: minAgo(20) },
        { id: "e2", role: "collie", text: "顶置规划进展", topic: "顶置规划", re: { entry: "e1" }, at: minAgo(15) },
        { id: "e10", role: "user", text: "跑渲染引擎压测", topic: "渲染引擎压测", at: minAgo(14) },
        { id: "e11", role: "collie", text: "已派出 4 路并发", topic: "渲染引擎压测", re: { entry: "e10" }, at: minAgo(10) },
        { id: "e20", role: "user", text: "简短备忘问题", topic: "短话题零任务", at: minAgo(8) },
        { id: "e21", role: "collie", text: "收到，记录完毕", topic: "短话题零任务", re: { entry: "e20" }, at: minAgo(6) },
        { id: "e30", role: "user", text: "请确认发版时间", topic: "发版拍板", at: minAgo(5) },
        { id: "e31", role: "collie", text: "请选择发布窗口", topic: "发版拍板", re: { entry: "e30" }, options: ["今晚", "明早"], at: minAgo(3) },
      ],
      topics: [
        { root_id: "e1", latest_id: "e2", latest_at: minAgo(15), topic: "顶置规划", title: "顶置规划", total_count: 2, entry_ids: ["e1", "e2"], pinned: true, workers: ["wk-other-1", "wk-other-done"], active_workers: ["wk-other-1"] },
        { root_id: "e30", latest_id: "e31", latest_at: minAgo(3), topic: "发版拍板", title: "发版拍板", total_count: 2, entry_ids: ["e30", "e31"], pending_ids: ["e31"], pending_kind: "opt", focus_id: "e31", preview: "请选择发布窗口" },
        {
          root_id: "e10", latest_id: "e11", latest_at: minAgo(10), topic: "渲染引擎压测", title: "渲染引擎压测",
          total_count: 2, entry_ids: ["e10", "e11"],
          workers: ["wk-alpha-1", "wk-alpha-2", "wk-alpha-3", "wk-alpha-4", "wk-alpha-done", "wk-alpha-stale"],
          active_workers: ["wk-alpha-1", "wk-alpha-2", "wk-alpha-3", "wk-alpha-4"],
          has_waiting_timer: true, waiting_timer_next_run: waitRunA,
          progress: { task_id: "t-render", done: 2, doing: 1, total: 4, current: "并发回归压测" },
        },
        { root_id: "e20", latest_id: "e21", latest_at: minAgo(6), latest_role: "collie", topic: "短话题零任务", title: "短话题零任务", total_count: 2, entry_ids: ["e20", "e21"], unread: true },
      ],
    },
    nbData: {
      date: "2026-12-24",
      tasks: [],
      plans: [
        { id: "p1", objective: "平台稳定性", title: "常规稳定性目标", status: "doing", state: "doing" },
        { id: "p2", objective: "渲染引擎压测达标", title: "完成渲染引擎压测首屏指标", status: "doing", state: "doing" },
        { id: "p3", objective: "日常运营", title: "周度复盘归档", status: "todo", state: "waiting" },
      ],
      okr: {
        exists: true,
        file_path: "~/okr.md",
        objectives: [
          { id: "o1", title: "平台稳定性", items: [{ id: "p1", objective: "平台稳定性", title: "常规稳定性目标", status: "doing", state: "doing" }] },
          { id: "o2", title: "渲染引擎压测达标", items: [{ id: "p2", objective: "渲染引擎压测达标", title: "完成渲染引擎压测首屏指标", status: "doing", state: "doing" }] },
        ],
      },
      artifacts: [
        { path: "~/reports/global-1.md", name: "global-1.md", title: "全局巡检报告", ext: "md", topic: "顶置规划", root_id: "e1", at: minAgo(1) },
        // Deliberately hostile cross-topic artifact carrying e10's root_id but a DIFFERENT topic name!
        { path: "~/reports/foreign-leaked.md", name: "foreign-leaked.md", title: "隔壁话题误挂报告", ext: "md", topic: "发版拍板", root_id: "e10", at: minAgo(2) },
        { path: "~/reports/bench-a.html", name: "bench-a.html", title: "渲染压测对比图", ext: "html", topic: "渲染引擎压测", root_id: "e10", at: minAgo(5) },
      ],
      timers: [
        { id: "tm-global", spec: "daily 09:00", text: "每日晨报汇总", next_run: waitRunGlobal },
        // Hostile timer with another topic's name whose timestamp coincides with waitRunA!
        { id: "tm-foreign-ts", spec: "in 25m", text: "隔壁话题定时", topic: "发版拍板", next_run: waitRunA },
        { id: "tm-topic-a", spec: "in 25m", text: "复查渲染压测结果", topic: "渲染引擎压测", next_run: waitRunA },
        { id: "tm-target-a", spec: "every 30m", text: "巡检索引构建 worker", next_run: minLater(30), target: "wk-alpha-1" },
      ],
    },
  };

  T.setup(baseData);

  // ── Case 1: Main chat zero regression ──
  assert.equal(dom.notesPane.classList.contains("is-topic-mode"), false, label + ": main chat must not enable .is-topic-mode");
  assert.equal(dom.thPopList.classList.contains("is-topic-focused"), false, label + ": main chat must not set .is-topic-focused");
  assert.equal(dom.npWbFiles.hidden, true, label + ": main chat hides upper topic workbench files");
  assert.equal(dom.npWbTimers.hidden, true, label + ": main chat hides upper topic workbench timers");
  assert.equal(dom.npSecOtherTopics.hidden, true, label + ": main chat hides lower other-topics section");
  assert.equal(dom.npSecFiles.hidden, false, label + ": main chat keeps global files section visible");
  assert.equal(dom.npSecTimers.hidden, false, label + ": main chat keeps global timers section visible");
  assert.equal(dom.npSecPlans.hidden, false, label + ": main chat keeps goals section visible");
  const mainPicks = dom.thPopList.querySelectorAll("[data-th-pick]").map((el) => el.dataset.thPick);
  assert.deepEqual(mainPicks, ["e1", "e30", "e20", "e10"], label + ": main chat preserves pinned > pending > unread > running order");
  assert.equal(dom.thPopList.querySelector(".th-wk-list"), null, label + ": main chat must not render expanded .th-wk-list");
  assert.ok(dom.thPopList.innerHTML.includes(">+3<"), label + ": main chat keeps compact +3 summary for 4-worker topic");
  const mainFilesOrder = dom.npFilesList.querySelectorAll("[data-np-file]").map((el) => el.dataset.npFile);
  assert.deepEqual(mainFilesOrder, ["~/reports/global-1.md", "~/reports/foreign-leaked.md", "~/reports/bench-a.html"], label + ": main chat keeps global artifact order");
  assert.equal(dom.npFilesList.querySelector(".np-cur-tag"), null, label + ": main chat shows zero current-topic tags");
  const mainGoalsOrder = dom.npPlansList.querySelectorAll("[data-np-plan]").map((el) => el.dataset.npPlan);
  assert.deepEqual(mainGoalsOrder, ["p1", "p2"], label + ": main chat preserves original goal order");

  // ── Case 2: Topic view (e10) two-zone layout + active & recently finished workers + strict artifact/timer isolation ──
  T.enterTopicFilter("e10", "", "e11", { defaultBottom: true, immediate: true });
  assert.equal(dom.notesPane.classList.contains("is-topic-mode"), true, label + ": entering topic enables .is-topic-mode");
  assert.equal(dom.thPopList.classList.contains("is-topic-focused"), true, label + ": entering topic sets .is-topic-focused");

  // Upper zone: ONLY focused topic card in #collie-threads-list
  const upperPicks = dom.thPopList.querySelectorAll("[data-th-pick]").map((el) => el.dataset.thPick);
  assert.deepEqual(upperPicks, ["e10"], label + ": upper #collie-threads-list renders ONLY current topic card");
  const wkBtns = dom.thPopList.querySelectorAll("[data-th-worker]");
  assert.deepEqual(
    wkBtns.map((el) => el.dataset.thWorker),
    ["wk-alpha-2", "wk-alpha-1", "wk-alpha-3", "wk-alpha-4", "wk-alpha-done"],
    label + ": expands ALL active workers (blocked first) + recently finished worker, excluding stale >24h & foreign workers"
  );
  const doneBtn = wkBtns.find((el) => el.dataset.thWorker === "wk-alpha-done");
  assert.ok(doneBtn.classList.contains("is-done") && doneBtn.querySelector(".th-wk-dot.is-done"), label + ": recently finished worker renders calm .is-done visual");
  assert.ok(doneBtn.textContent.includes("完工"), label + ": recently finished worker displays completion hint");
  assert.ok(dom.thPopList.textContent.includes("等你确认") && dom.thPopList.textContent.includes("2/5 · 4m"), label + ": active workers show blocked & step ratio hints");

  // Upper zone: strictly matched topic artifacts (foreign-leaked.md with root_id=e10 & topic=发版拍板 MUST be excluded!)
  assert.equal(dom.npWbFiles.hidden, false, label + ": upper topic artifacts section visible when current topic has artifacts");
  const wbFiles = dom.npWbFilesList.querySelectorAll("[data-np-file]").map((el) => el.dataset.npFile);
  assert.deepEqual(wbFiles, ["~/reports/bench-a.html"], label + ": upper topic artifacts strictly exclude cross-topic artifact even with colliding root_id");
  assert.equal(dom.npSecFiles.hidden, true, label + ": lower global files section hidden in topic workbench mode");

  // Upper zone: strictly matched topic timers (global timer & foreign-topic same-ts timer MUST be excluded!)
  assert.equal(dom.npWbTimers.hidden, false, label + ": upper topic timers section visible when current topic has timers");
  const wbTimers = dom.npWbTimersList.querySelectorAll("[data-np-timer]").map((el) => el.dataset.npTimer);
  assert.deepEqual(wbTimers, ["tm-topic-a", "tm-target-a"], label + ": upper topic timers exclude global and conflicting-topic timers");
  assert.equal(dom.npSecTimers.hidden, true, label + ": lower global timers section hidden in topic workbench mode");

  // Even on hidden global list (used when switching to Pins tab), foreign-leaked.md MUST NOT be marked .is-cur / 本话题!
  const leakedRow = dom.npFilesList.querySelector('[data-np-file="~/reports/foreign-leaked.md"]');
  assert.ok(leakedRow && !leakedRow.classList.contains("is-cur") && !leakedRow.innerHTML.includes("np-cur-tag"), label + ": cross-topic artifact with colliding root_id NEVER gets .is-cur or 本话题 tag");
  const matchedRow = dom.npFilesList.querySelector('[data-np-file="~/reports/bench-a.html"]');
  assert.ok(matchedRow && matchedRow.classList.contains("is-cur") && matchedRow.innerHTML.includes("本话题"), label + ": true current-topic artifact still gets .is-cur");

  // Lower zone (below #np-ref divider): Other topics ABOVE Goals; Goals hoists topic-related goal first!
  assert.equal(dom.npRef.hidden, false, label + ": lower global reference zone visible");
  assert.equal(dom.npSecOtherTopics.hidden, false, label + ": other topics section visible in lower zone");
  const lowerPicks = dom.npOtherTopicsList.querySelectorAll("[data-th-pick]").map((el) => el.dataset.thPick);
  assert.deepEqual(lowerPicks, ["e1", "e30", "e20"], label + ": other topics live in lower #np-other-topics-list in priority order");
  assert.equal(dom.npOtherTopicsList.querySelector(".th-wk-list"), null, label + ": other topics stay single-line compact");
  assert.ok(dom.npOtherTopicsList.textContent.includes("待拍板") && dom.npOtherTopicsList.textContent.includes("未读"), label + ": other topics preserve pending & unread cues");
  assert.equal(dom.npOtherTopicsMore.hidden, false, label + ": collapsed mode caps other topics at 2 and shows +1 pill");
  assert.equal(dom.npOtherTopicsMore.textContent, "+1", label + ": other-topics pill shows +1");

  const topicGoalsOrder = dom.npPlansList.querySelectorAll("[data-np-plan]").map((el) => el.dataset.npPlan);
  assert.equal(topicGoalsOrder[0], "p2", label + ": bottom goals hoists topic-related goal p2 ahead of unrelated goals");
  const okrGroupTitles = dom.npPlansGroups.querySelectorAll(".np-okr-obj-txt").map((el) => el.textContent);
  assert.equal(okrGroupTitles[0], "渲染引擎压测达标", label + ": expanded OKR tree hoists topic-related objective first");

  // ── Case 3: Click active & recently finished workers -> open Worker drawer without leaving topic; click other topic -> switches cleanly ──
  openedWorkers.length = 0;
  dom.thPopList.querySelector('[data-th-worker="wk-alpha-done"]').dispatchEvent({ type: "click" });
  assert.equal(openedWorkers.length, 1, label + ": clicking recently finished worker opens Worker drawer");
  assert.equal(openedWorkers[0].worker, "wk-alpha-done", label + ": opens exact recently finished worker");
  assert.equal(T.getState().activeThreadRoot, "e10", label + ": opening worker drawer keeps current topic active");

  // Clicking other topic in lower zone switches directly to e1!
  dom.npOtherTopicsList.querySelector('[data-th-pick="e1"]').dispatchEvent({ type: "click" });
  assert.equal(T.getState().activeThreadRoot, "e1", label + ": clicking other topic row in lower zone switches directly to e1");
  assert.deepEqual(dom.thPopList.querySelectorAll("[data-th-pick]").map((el) => el.dataset.thPick), ["e1"], label + ": upper workbench now hosts e1");
  assert.deepEqual(dom.thPopList.querySelectorAll("[data-th-worker]").map((el) => el.dataset.thWorker), ["wk-other-1", "wk-other-done"], label + ": e1 shows its own active & recently finished workers");
  assert.deepEqual(dom.npWbFilesList.querySelectorAll("[data-np-file]").map((el) => el.dataset.npFile), ["~/reports/global-1.md"], label + ": e1 workbench shows only e1 artifacts");
  assert.equal(dom.npWbTimers.hidden, true, label + ": e1 has no timers so upper timers section hides cleanly");

  // Clicking focused topic title row keeps existing toggle-off interaction
  dom.thPopList.querySelector('[data-th-pick="e1"]').dispatchEvent({ type: "click" });
  assert.equal(T.getState().activeThreadRoot, null, label + ": clicking focused topic card toggles back to main chat");

  // ── Case 4: Empty sections hide completely with zero placeholder shells ──
  T.enterTopicFilter("e20", "", "e21", { defaultBottom: true, immediate: true });
  assert.equal(dom.thPopList.querySelector(".th-wk-list"), null, label + ": 0-worker topic renders no worker placeholder");
  assert.equal(dom.npWbFiles.hidden, true, label + ": 0-artifact topic hides #np-wb-files completely");
  assert.equal(dom.npWbFilesList.innerHTML, "", label + ": 0-artifact topic leaves no empty placeholder inside #np-wb-files-list");
  assert.equal(dom.npWbTimers.hidden, true, label + ": 0-timer topic hides #np-wb-timers completely (no global timer leak)");
  assert.equal(dom.npWbTimersList.innerHTML, "", label + ": 0-timer topic leaves no empty placeholder inside #np-wb-timers-list");
  assert.equal(dom.npSecOtherTopics.hidden, false, label + ": lower zone still lists other topics");

  // Solo topic with 0 other topics and 0 goals hides #np-ref completely (no dangling divider)
  const soloData = JSON.parse(JSON.stringify(baseData));
  soloData.supData.topics = [soloData.supData.topics[3]];
  soloData.supData.pinned_topics = [];
  soloData.nbData.plans = [];
  soloData.nbData.okr = null;
  T.setup(soloData);
  T.enterTopicFilter("e20", "", "e21", { defaultBottom: true, immediate: true });
  assert.equal(dom.npSecOtherTopics.hidden, true, label + ": solo topic hides other topics");
  assert.equal(dom.npSecPlans.hidden, true, label + ": 0 goals hides plans");
  assert.equal(dom.npRef.hidden, true, label + ": hides #np-ref divider when lower zone is completely empty");

  // ── Case 5: Collapsed <-> Expanded toggling with 15+ other topics + fold/expand other topics ──
  const manyTopicsData = JSON.parse(JSON.stringify(baseData));
  for (let i = 1; i <= 15; i++) {
    const id = "e" + (100 + i);
    manyTopicsData.supData.topics.push({
      root_id: id, latest_id: id, latest_at: minAgo(10 + i),
      topic: "扩展话题 " + i, title: "扩展话题 " + i, total_count: 3, entry_ids: [id],
    });
  }
  manyTopicsData.nbData.artifacts.push(
    { path: "~/reports/bench-b.md", name: "bench-b.md", title: "压测日志 B", ext: "md", topic: "渲染引擎压测", root_id: "e10", at: minAgo(6) },
    { path: "~/reports/bench-c.md", name: "bench-c.md", title: "压测日志 C", ext: "md", topic: "渲染引擎压测", root_id: "e10", at: minAgo(7) },
    { path: "~/reports/bench-d.md", name: "bench-d.md", title: "压测日志 D", ext: "md", topic: "渲染引擎压测", root_id: "e10", at: minAgo(8) },
  );
  T.setup(manyTopicsData);
  T.enterTopicFilter("e10", "", "e11", { defaultBottom: true, immediate: true });

  // Collapsed state: upper artifacts compact 3 + "+1" pill; lower other topics compact 2 + "+16" pill (18 other total: e1, e20 + 15 added active + 1 inactive e30)
  assert.equal(dom.notesPane.classList.contains("is-expanded"), false, label + ": starts collapsed");
  assert.equal(dom.npWbFilesMore.hidden, false, label + ": >3 topic artifacts shows +1 pill in collapsed mode");
  assert.equal(dom.npWbFilesMore.textContent, "+1", label + ": workbench files more pill says +1");
  assert.equal(dom.npOtherTopicsMore.hidden, false, label + ": 18 other topics shows +16 pill in collapsed mode");
  assert.equal(dom.npOtherTopicsMore.textContent, "+16", label + ": collapsed other topics caps at 2 visible + 16 remaining");

  // Expand notebook: upper workbench stays at top & unfolds all 4 topic artifacts; lower other topics stays compact at 3 + "+15" pill (never floods upper workbench!)
  T.setNotesExpanded(true);
  assert.equal(dom.notesPane.classList.contains("is-expanded"), true, label + ": notebook expanded");
  assert.equal(dom.npWbFiles.classList.contains("is-wb-open"), true, label + ": expanded mode unfolds upper topic artifacts");
  assert.equal(dom.npWbFilesMore.hidden, true, label + ": expanded mode hides upper files +N pill");
  assert.equal(dom.npSecOtherTopics.classList.contains("is-other-open"), false, label + ": expanded mode keeps other topics compact by default");
  assert.equal(dom.npOtherTopicsMore.hidden, false, label + ": expanded mode keeps +15 pill on other topics");
  assert.equal(dom.npOtherTopicsMore.textContent, "+15", label + ": expanded mode shows 3 visible + 15 remaining other topics");

  // Click +15 on other topics -> expands inline; click fold toggle -> folds cleanly
  dom.npOtherTopicsMore.dispatchEvent({ type: "click" });
  assert.equal(dom.npSecOtherTopics.classList.contains("is-other-open"), true, label + ": clicking +15 opens full other-topics list");
  assert.equal(dom.npOtherTopicsMore.textContent, "收起", label + ": expanded other-topics pill flips to 收起");
  dom.npOtherToggle.dispatchEvent({ type: "click" });
  assert.equal(dom.npSecOtherTopics.classList.contains("is-folded"), true, label + ": clicking 其他话题 heading folds section");
  dom.npOtherToggle.dispatchEvent({ type: "click" });
  assert.equal(dom.npSecOtherTopics.classList.contains("is-folded"), false, label + ": clicking 其他话题 heading unfolds section");

  // Collapse notebook -> resets other-topics expanded state cleanly
  T.setNotesExpanded(false);
  assert.equal(dom.notesPane.classList.contains("is-expanded"), false, label + ": notebook collapsed back");
  assert.equal(dom.npSecOtherTopics.classList.contains("is-other-open"), false, label + ": collapsing notebook resets other-topics expand");
  assert.equal(dom.npOtherTopicsMore.textContent, "+16", label + ": returns to 2 visible + 16 remaining in collapsed mode");

  // Switching to Bookmarks tab in topic view yields topic mode cleanly; switching back restores it
  T.switchNotebookTab("pins");
  assert.equal(dom.notesPane.classList.contains("is-topic-mode"), false, label + ": Pins tab exits topic workbench mode cleanly");
  assert.equal(dom.npSecOtherTopics.hidden, true, label + ": Pins tab hides other topics");
  T.switchNotebookTab("threads");
  assert.equal(dom.notesPane.classList.contains("is-topic-mode"), true, label + ": switching back to Threads tab restores two-zone topic mode");

  // ── Case 6: >6 workers overflow toggle (zh & en) + historical root merge + detailArtifacts merge + clean exit ──
  const manyWorkers = Array.from({ length: 8 }, (_, i) => ({
    name: "wk-many-" + (i + 1), label: "并发分片任务 " + (i + 1), kind: "codex", status: "working", topic: "海量并发话题", created_at: minAgo(i + 1),
  }));
  const manyWkData = JSON.parse(JSON.stringify(baseData));
  manyWkData.supData.workers.push(...manyWorkers);
  manyWkData.supData.topics.push({
    root_id: "e50", latest_id: "e51", latest_at: minAgo(1), topic: "海量并发话题", title: "海量并发话题",
    total_count: 2, entry_ids: ["e50", "e51"],
    workers: manyWorkers.map((w) => w.name), active_workers: manyWorkers.map((w) => w.name),
  });
  manyWkData.supData.entries.push(
    { id: "e50", role: "user", text: "启动 8 路", topic: "海量并发话题", at: minAgo(2) },
    { id: "e51", role: "collie", text: "已启动 8 路", topic: "海量并发话题", re: { entry: "e50" }, at: minAgo(1) },
  );
  T.setup(manyWkData);
  T.enterTopicFilter("e50", "", "e51", { defaultBottom: true, immediate: true });
  assert.equal(dom.thPopList.querySelectorAll("[data-th-worker]").length, 5, label + ": >6 workers shows first 5 by default");
  const wkMore = dom.thPopList.querySelector('[data-th-wk-more="e50"]');
  assert.ok(wkMore && wkMore.textContent.includes("展开其余 3 个") && wkMore.getAttribute("aria-expanded") === "false", label + ": shows 展开其余 3 个 toggle");
  wkMore.dispatchEvent({ type: "click" });
  assert.equal(dom.thPopList.querySelectorAll("[data-th-worker]").length, 8, label + ": clicking toggle expands all 8 workers");
  assert.ok(dom.thPopList.querySelector('[data-th-wk-more="e50"]').textContent.includes("收起其余任务"), label + ": toggle flips to 收起其余任务");

  sandbox.CollieI18n.setLang("en");
  T.renderCollieThreadsMenu();
  assert.ok(dom.thPopList.textContent.includes("Show fewer"), label + ": English collapse toggle copy");
  dom.thPopList.querySelector('[data-th-wk-more="e50"]').dispatchEvent({ type: "click" });
  assert.ok(dom.thPopList.textContent.includes("Show 3 more"), label + ": English expand toggle copy");
  sandbox.CollieI18n.setLang("zh");

  // Exit topic view restores full main-chat state with zero leftover state
  T.exitTopicFilter({ immediate: true });
  assert.equal(T.getState().activeThreadRoot, null, label + ": exited topic filter");
  assert.equal(T.getState().wkExpRoot, "", label + ": overflow expand state cleared on exit");
  assert.equal(dom.notesPane.classList.contains("is-topic-mode"), false, label + ": .is-topic-mode removed on exit");
  assert.equal(dom.npWbFiles.hidden, true, label + ": upper workbench files hidden on exit");
  assert.equal(dom.npWbTimers.hidden, true, label + ": upper workbench timers hidden on exit");
  assert.equal(dom.npSecOtherTopics.hidden, true, label + ": lower other topics hidden on exit");
  assert.equal(dom.npSecFiles.hidden, false, label + ": global files restored on exit");
  assert.equal(dom.npSecTimers.hidden, false, label + ": global timers restored on exit");
  assert.equal(dom.thPopList.querySelector(".th-wk-list"), null, label + ": expanded worker list gone on exit");
  assert.ok(dom.thPopList.innerHTML.includes(">+3<"), label + ": main chat restores compact +N summary");

  // Historical canonical root_id + topic-scoped detailArtifacts merge
  T.setup({
    ...baseData,
    detailTopic: {
      root_id: "e1000", topic: "渲染引擎压测", title: "渲染引擎压测", latest_id: "e11", entry_ids: ["e1000", "e11"],
      artifacts: [
        { kind: "link", url: "https://example.com/docx/render-spec", name: "example.com", title: "渲染压测历史方案", ext: "doc", topic: "渲染引擎压测", root_id: "e1000", at: hrAgo(48) },
      ],
    },
  });
  T.enterTopicFilter("e1000", "", "e11", { defaultBottom: true, immediate: true, _loaded: true, fallbackTopic: "渲染引擎压测" });
  assert.deepEqual(dom.thPopList.querySelectorAll("[data-th-pick]").map((el) => el.dataset.thPick), ["e10"], label + ": historical canonical root matches live row without duplication");
  assert.deepEqual(
    dom.thPopList.querySelectorAll("[data-th-worker]").map((el) => el.dataset.thWorker),
    ["wk-alpha-2", "wk-alpha-1", "wk-alpha-3", "wk-alpha-4", "wk-alpha-done"],
    label + ": preserves active & recently done workers for historical-root topic"
  );
  assert.ok(dom.npWbFilesList.querySelector('[data-np-file="~/reports/bench-a.html"]'), label + ": includes recent notebook artifact for historical-root topic");
  assert.ok(dom.npWbFilesList.querySelector('[data-np-link="https://example.com/docx/render-spec"]'), label + ": merges historical topic-scoped detailArtifacts into upper workbench");

  // ── Case 7: Focusing an inactive topic never duplicates it in 其他话题 + one-click +N/+N 历史 expansion ──
  const mixData = JSON.parse(JSON.stringify(baseData));
  mixData.supData.topics.push(
    { root_id: "e70", latest_id: "e70", latest_at: hrAgo(30), topic: "历史答疑一", title: "历史答疑一", total_count: 2, entry_ids: ["e70"] },
    { root_id: "e71", latest_id: "e71", latest_at: hrAgo(31), topic: "历史答疑二", title: "历史答疑二", total_count: 2, entry_ids: ["e71"] },
    { root_id: "e72", latest_id: "e72", latest_at: hrAgo(32), topic: "历史答疑三", title: "历史答疑三", total_count: 2, entry_ids: ["e72"] },
  );
  mixData.supData.entries.push(
    { id: "e70", role: "user", text: "历史答疑一", topic: "历史答疑一", at: hrAgo(30) },
    { id: "e71", role: "user", text: "历史答疑二", topic: "历史答疑二", at: hrAgo(31) },
    { id: "e72", role: "user", text: "历史答疑三", topic: "历史答疑三", at: hrAgo(32) },
  );
  // Mark baseData's e30 active via pending so mixData has 3 active (e1, e10, e30) + 4 inactive (e20, e70, e71, e72) = 7 total
  mixData.supData.pending.push({ id: "e30", role: "collie", text: "空话题待确认", topic: "空话题备忘", options: ["好"], at: minAgo(1) });
  T.setup(mixData);
  // Focus e10 (active) in collapsed mode: 6 other topics (2 active + 4 history); collapsed shows 2 active + "+4 历史"
  T.enterTopicFilter("e10", "", "e11", { defaultBottom: true, immediate: true });
  assert.equal(dom.npOtherTopicsCount.textContent, "6", label + ": 2 other active + 4 history = 6");
  assert.equal(dom.npOtherTopicsMore.hidden, false, label + ": +4 历史 pill visible in collapsed mode");
  assert.equal(dom.npOtherTopicsMore.textContent, "+4 历史", label + ": collapsed shows 2 visible active + 4 hidden history");
  // Clicking "+4 历史" opens history list in ONE click (without requiring a second click on 历史话题 header)
  dom.npOtherTopicsMore.dispatchEvent({ type: "click" });
  assert.equal(dom.npSecOtherTopics.classList.contains("is-other-open"), true, label + ": clicking +4 历史 expands other topics");
  const inactSec = dom.npOtherTopicsList.querySelector(".np-th-sec-inactive");
  assert.ok(inactSec && inactSec.classList.contains("is-open"), label + ": clicking +4 历史 opens history sublist in one click");

  // Now focus an INACTIVE topic (e70): total other topics must be 6 (3 active + 3 remaining history), never 7, and e70 must not appear in 其他话题
  T.enterTopicFilter("e70", "", "e70", { defaultBottom: true, immediate: true });
  assert.equal(dom.thPopList.querySelectorAll("[data-th-pick]").map((el) => el.dataset.thPick).join(","), "e70", label + ": inactive focused topic rendered in upper zone");
  const otherPicksOnInactive = dom.npOtherTopicsList.querySelectorAll("[data-th-pick]").map((el) => el.dataset.thPick);
  assert.ok(!otherPicksOnInactive.includes("e70"), label + ": inactive focused topic excluded from 其他话题 list");
  assert.equal(dom.npOtherTopicsCount.textContent, "6", label + ": 其他话题 count excludes inactive focused topic (3 active + 3 history = 6)");
  assert.equal(dom.npOtherTopicsMore.textContent, "+4", label + ": collapsed shows 2 active + 4 remaining (1 active + 3 history = +4, 2+4=6)");
}

(async () => {
  await runRuntimeSuite("web/app.js", webJS);
  await runRuntimeSuite("docs/demo/app.js", demoJS);
  console.log("ALL_NOTEBOOK_TOPIC_FOCUS_CONTRACTS_OK");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`

	out, err := runNodeScript(t, ".", script, appJSPath, appCSSPath)
	if err != nil {
		t.Fatalf("notebook topic focus test failed: %v\n%s", err, out)
	}
}
