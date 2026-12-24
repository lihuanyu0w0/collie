package web

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTopicQuoteClickJumpAndPerViewScrollMemory(t *testing.T) {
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

const appSrc = fs.readFileSync(process.argv[1], "utf8");
const i18nSrc = fs.readFileSync(path.join(process.cwd(), "i18n.js"), "utf8");
const cacheSrc = fs.readFileSync(path.join(process.cwd(), "cache.js"), "utf8");

function createEnv(opts = {}) {
  let fakeNow = Date.parse("2026-12-24T04:00:00.000Z");
  let timerSeq = 1;
  let rafSeq = 1;
  const timers = new Map();
  let rafQueue = [];
  const docListeners = new Map();
  const apiCalls = [];
  const topicResponses = new Map(Object.entries(opts.topicResponses || {}));
  const rowHeight = opts.rowHeight || 180;
  const viewportH = opts.viewportH || 600;

  function escAttr(s) {
    return String(s || "").replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  }
  function decodeAttr(s) {
    return String(s || "").replace(/&quot;/g, '"').replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&amp;/g, "&");
  }
  function makeClassList(el) {
    const set = new Set();
    const sync = () => { el._className = [...set].join(" "); };
    return {
      _setFromString(s) { set.clear(); for (const c of String(s || "").trim().split(/\s+/)) if (c) set.add(c); sync(); },
      add: (...cs) => { for (const c of cs) if (c) set.add(c); sync(); },
      remove: (...cs) => { for (const c of cs) if (c) set.delete(c); sync(); },
      toggle: (c, f) => { const on = f === undefined ? !set.has(c) : !!f; if (on) set.add(c); else set.delete(c); sync(); return on; },
      contains: (c) => set.has(c),
      [Symbol.iterator]: () => set.values(),
      toString: () => [...set].join(" "),
    };
  }
  function parseHtmlInto(parent, html) {
    parent.children = [];
    parent._textOnly = "";
    const src = String(html || "");
    const tokRe = /(<\/?[a-zA-Z][a-zA-Z0-9-]*(?:[^>"']|"[^"]*"|'[^']*')*\/?>)|([^<]+)/g;
    const stack = [parent];
    let m;
    while ((m = tokRe.exec(src))) {
      if (m[2] !== undefined) {
        const cur = stack[stack.length - 1];
        if (cur && cur.children.length === 0) cur._textOnly = (cur._textOnly || "") + m[2];
        continue;
      }
      const full = m[1];
      const hm = full.match(/^<(\/?)([a-zA-Z][a-zA-Z0-9-]*)([\s\S]*?)(\/?)>$/);
      if (!hm) continue;
      const isClose = hm[1] === "/";
      const tag = hm[2].toUpperCase();
      const attrStr = hm[3] || "";
      const isSelfClose = hm[4] === "/" || tag === "IMG" || tag === "INPUT" || tag === "BR" || tag === "HR" || tag === "PATH" || tag === "ELLIPSE" || tag === "CIRCLE";
      if (isClose) {
        if (stack.length > 1) stack.pop();
        continue;
      }
      const node = makeEl("", tag);
      const attrRe = /([a-zA-Z0-9:-]+)(?:="([^"]*)")?/g;
      let am;
      while ((am = attrRe.exec(attrStr))) {
        const k = am[1];
        const v = am[2] !== undefined ? decodeAttr(am[2]) : "";
        node.setAttribute(k, v);
        if (k === "disabled") node.disabled = true;
      }
      stack[stack.length - 1].appendChild(node);
      if (!isSelfClose) stack.push(node);
    }
  }
  function matchesSimple(node, sel) {
    if (!node || !sel) return false;
    for (const rawPart of sel.split(",")) {
      const part = rawPart.trim();
      if (!part) continue;
      if (part.includes(":hover") || part.includes(":focus-visible") || part.includes(":popover-open")) continue;
      if (part.includes(">")) {
        const parts = part.split(">").map((s) => s.trim()).filter(Boolean);
        if (parts.length === 2) {
          if (matchesSimple(node, parts[1]) && node.parentElement && matchesSimple(node.parentElement, parts[0])) return true;
          continue;
        }
      }
      if (part.includes(" ")) {
        const tokens = part.split(/\s+/).filter(Boolean);
        if (!matchesSimple(node, tokens[tokens.length - 1])) continue;
        let cur = node.parentElement, ti = tokens.length - 2;
        while (cur && ti >= 0) { if (matchesSimple(cur, tokens[ti])) ti--; cur = cur.parentElement; }
        if (ti < 0) return true;
        continue;
      }
      let ok = true, rest = part;
      const attrs = [];
      rest = rest.replace(/\[([^\]]+)\]/g, (_, inner) => { attrs.push(inner); return ""; });
      const idM = rest.match(/#([a-zA-Z0-9_-]+)/);
      if (idM) { if (node.id !== idM[1]) ok = false; rest = rest.replace(idM[0], ""); }
      const clss = rest.match(/\.[a-zA-Z0-9_-]+/g) || [];
      for (const cm of clss) { if (!node.classList?.contains(cm.slice(1))) ok = false; rest = rest.replace(cm, ""); }
      if (rest && rest !== "*" && node.tagName !== rest.toUpperCase()) ok = false;
      for (const am of attrs) {
        const eq = am.indexOf("=");
        if (eq >= 0) {
          const k = am.slice(0, eq).trim();
          const v = am.slice(eq + 1).trim().replace(/^["']|["']$/g, "");
          if (node.getAttribute(k) !== v) ok = false;
        } else if (!node.hasAttribute(am.trim())) ok = false;
      }
      if (ok) return true;
    }
    return false;
  }
  function walk(root, pred) {
    for (const ch of root.children || []) {
      if (pred(ch)) return ch;
      const hit = walk(ch, pred);
      if (hit) return hit;
    }
    return null;
  }
  function collect(root, pred, out = []) {
    for (const ch of root.children || []) {
      if (pred(ch)) out.push(ch);
      collect(ch, pred, out);
    }
    return out;
  }

  let superThread = null;
  let scroller = null;

  function rowOffsetTop(el) {
    if (!superThread) return 0;
    let cur = el;
    while (cur && cur.parentElement && cur.parentElement !== superThread) cur = cur.parentElement;
    if (!cur || cur.parentElement !== superThread) return 0;
    let y = 0;
    for (const ch of superThread.children) {
      if (ch === cur) return y;
      y += ch.hidden ? 0 : rowHeight;
    }
    return y;
  }

  function makeEl(id = "", tagName = "DIV") {
    const listeners = new Map(), attrs = new Map(), styles = new Map();
    let _scrollTop = 0;
    const el = {
      id, tagName, nodeType: 1, _className: "", _textOnly: "",
      value: "", hidden: false, disabled: false, checked: false, open: false, inert: false, tabIndex: 0,
      title: "", href: "",
      dataset: {}, children: [],
      clientHeight: viewportH, scrollWidth: 680, clientWidth: 680, offsetWidth: 680,
      style: {
        transform: "", opacity: "", transition: "", overflowAnchor: "", willChange: "", width: "", height: "",
        setProperty(k, v) { styles.set(k, String(v)); },
        getPropertyValue(k) { return styles.get(k) || ""; },
        removeProperty(k) { styles.delete(k); },
      },
      get scrollTop() { return _scrollTop; },
      set scrollTop(v) {
        const maxT = Math.max(0, el.scrollHeight - el.clientHeight);
        _scrollTop = Math.max(0, Math.min(maxT, Number(v) || 0));
      },
      get childNodes() { return el.children; },
      get childElementCount() { return el.children.length; },
      get offsetHeight() { return el.parentElement === superThread ? rowHeight : 40; },
      get scrollHeight() {
        if (el === scroller && superThread) {
          const visRows = superThread.children.filter((c) => !c.hidden).length;
          return Math.max(el.clientHeight, visRows * rowHeight);
        }
        return Math.max(el.clientHeight, (el.children.length || 1) * rowHeight);
      },
      get isConnected() { return true; },
      get firstElementChild() { return el.children[0] || null; },
      get firstChild() { return el.children[0] || null; },
      get lastElementChild() { return el.children[el.children.length - 1] || null; },
      get nextElementSibling() {
        const p = el.parentElement;
        if (!p) return null;
        const idx = p.children.indexOf(el);
        return idx >= 0 ? (p.children[idx + 1] || null) : null;
      },
      get previousElementSibling() {
        const p = el.parentElement;
        if (!p) return null;
        const idx = p.children.indexOf(el);
        return idx > 0 ? p.children[idx - 1] : null;
      },
      get className() { return el._className; },
      set className(v) { el.classList._setFromString(v); },
      get textContent() {
        if (el.children.length) return el.children.map((c) => c.textContent).join("");
        return el._textOnly || "";
      },
      set textContent(v) { el.children = []; el._textOnly = String(v ?? ""); },
      get innerHTML() {
        if (el.children.length) return el.children.map((c) => c.outerHTML).join("");
        return el._textOnly || "";
      },
      set innerHTML(v) { parseHtmlInto(el, v); },
      get outerHTML() {
        const tag = el.tagName.toLowerCase();
        const parts = [];
        if (el.id) parts.push('id="' + escAttr(el.id) + '"');
        if (el._className) parts.push('class="' + escAttr(el._className) + '"');
        for (const [k, v] of attrs.entries()) {
          if (k === "id" || k === "class") continue;
          parts.push(k + '="' + escAttr(v) + '"');
        }
        return (parts.length ? "<" + tag + " " + parts.join(" ") + ">" : "<" + tag + ">") + el.innerHTML + "</" + tag + ">";
      },
      get content() {
        if (el.tagName === "TEMPLATE") return { children: el.children, childNodes: el.children, get firstElementChild() { return el.children[0] || null; } };
        return el._metaContent || "";
      },
      set content(v) { el._metaContent = String(v ?? ""); },
      appendChild(child) {
        if (!child) return child;
        if (child.tagName === "FRAGMENT") {
          for (const sub of [...child.children]) el.appendChild(sub);
          return child;
        }
        if (child.parentElement) child.parentElement.removeChild(child);
        child.parentElement = el; child.parentNode = el;
        el.children.push(child);
        return child;
      },
      append(...cs) { for (const c of cs) el.appendChild(c); },
      insertBefore(child, ref) {
        if (!child) return child;
        if (child.tagName === "FRAGMENT") {
          for (const sub of [...child.children]) el.insertBefore(sub, ref);
          return child;
        }
        if (child.parentElement) child.parentElement.removeChild(child);
        child.parentElement = el; child.parentNode = el;
        const idx = ref ? el.children.indexOf(ref) : -1;
        if (idx >= 0) el.children.splice(idx, 0, child);
        else el.children.push(child);
        return child;
      },
      removeChild(child) {
        const idx = el.children.indexOf(child);
        if (idx >= 0) { el.children.splice(idx, 1); child.parentElement = null; child.parentNode = null; }
        return child;
      },
      replaceChild(next, old) {
        const idx = el.children.indexOf(old);
        if (idx < 0) return old;
        if (next.parentElement) next.parentElement.removeChild(next);
        next.parentElement = el; next.parentNode = el;
        old.parentElement = null; old.parentNode = null;
        el.children[idx] = next;
        return old;
      },
      remove() { el.parentElement?.removeChild(el); },
      replaceChildren(...cs) { for (const c of [...el.children]) el.removeChild(c); for (const c of cs) el.appendChild(c); },
      setAttribute(k, v) {
        const sv = String(v ?? "");
        attrs.set(k, sv);
        if (k === "id") el.id = sv;
        else if (k === "class") el.classList._setFromString(sv);
        else if (k === "title") el.title = sv;
        else if (k === "href") el.href = sv;
        else if (k.startsWith("data-")) {
          const dk = k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
          el.dataset[dk] = sv;
        }
      },
      getAttribute(k) {
        if (k === "id") return el.id || null;
        if (k === "class") return el._className || null;
        if (k.startsWith("data-")) {
          const dk = k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
          if (Object.prototype.hasOwnProperty.call(el.dataset, dk)) return String(el.dataset[dk]);
        }
        return attrs.has(k) ? attrs.get(k) : null;
      },
      hasAttribute(k) { return el.getAttribute(k) !== null; },
      removeAttribute(k) {
        attrs.delete(k);
        if (k.startsWith("data-")) {
          const dk = k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
          delete el.dataset[dk];
        }
      },
      matches(sel) { return matchesSimple(el, sel); },
      closest(sel) {
        let cur = el;
        while (cur) { if (matchesSimple(cur, sel)) return cur; cur = cur.parentElement; }
        return null;
      },
      contains(other) {
        let cur = other;
        while (cur) { if (cur === el) return true; cur = cur.parentElement; }
        return false;
      },
      querySelector(sel) { return walk(el, (n) => matchesSimple(n, sel)); },
      querySelectorAll(sel) { return collect(el, (n) => matchesSimple(n, sel)); },
      addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
      removeEventListener(type, fn) { const l = listeners.get(type); if (l) listeners.set(type, l.filter((x) => x !== fn)); },
      dispatchEvent(ev) {
        const e = { defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, target: el, currentTarget: el, ...ev };
        for (const fn of [...(listeners.get(e.type) || [])]) fn(e);
        return e;
      },
      getBoundingClientRect() {
        if (el === scroller) return { top: 0, bottom: viewportH, left: 0, right: 680, width: 680, height: viewportH };
        if (superThread && superThread.contains(el) && el !== superThread) {
          const y = rowOffsetTop(el) - scroller.scrollTop;
          return { top: y, bottom: y + rowHeight, left: 0, right: 680, width: 680, height: rowHeight };
        }
        return { top: 0, bottom: 40, left: 0, right: 680, width: 680, height: 40 };
      },
      getAnimations() { return []; },
      scrollTo(o) {
        if (o && typeof o === "object" && typeof o.top === "number") el.scrollTop = o.top;
      },
      scrollIntoView(o) {
        if (scroller && superThread && superThread.contains(el)) {
          const y = rowOffsetTop(el);
          scroller.scrollTop = Math.max(0, y - Math.round((viewportH - rowHeight) / 2));
        }
      },
      focus() {}, blur() {}, select() {},
      showModal() { el.open = true; }, close() { el.open = false; },
    };
    el.classList = makeClassList(el);
    Object.defineProperties(el, {
      parentNode: { value: null, writable: true, enumerable: false, configurable: true },
      parentElement: { value: null, writable: true, enumerable: false, configurable: true },
    });
    return el;
  }

  const els = new Map();
  const getEl = (sel) => {
    if (!els.has(sel)) {
      const id = sel.startsWith("#") ? sel.slice(1) : sel;
      const tag = sel.includes("input") ? "TEXTAREA" : "DIV";
      els.set(sel, makeEl(id, tag));
    }
    return els.get(sel);
  };
  const body = makeEl("body", "BODY");
  const htmlEl = makeEl("html", "HTML");
  htmlEl.appendChild(body);
  const vCollie = getEl("#v-collie");
  scroller = makeEl("super-scroller", "DIV");
  scroller.className = "super-body";
  superThread = getEl("#super-thread");
  const superWorking = getEl("#super-working");
  superWorking.hidden = true;
  scroller.appendChild(superThread);
  scroller.appendChild(superWorking);
  vCollie.appendChild(scroller);
  body.appendChild(vCollie);

  const topicCrumb = getEl("#topic-crumb");
  topicCrumb.hidden = true;
  const tsbPill = getEl("#tsb-pill");
  const tsbTitle = getEl("#tsb-title");
  tsbPill.appendChild(tsbTitle);
  topicCrumb.append(getEl("#tsb-mob-back"), tsbPill, getEl("#tsb-rename-form"), getEl("#tsb-more-btn"), getEl("#tsb-more-menu"), getEl("#tsb-exit-btn"));
  vCollie.appendChild(topicCrumb);

  for (const s of [
    "#app", "#login", "#super-composer", "#super-input", "#router-kind", "#router-status",
    "#router-queue", "#router-ctx", "#re-draft", "#crew", "#file-view", "#super-jump",
    "#np-threads-cnt", "#collie-threads-list", "#pending-wrap", "#pending-bar", "#pending-list",
    "#notes-pane", "#nav-collie", "#rail-collie",
  ]) {
    const e = getEl(s);
    if (!e.parentElement) body.appendChild(e);
  }
  getEl("#re-draft").appendChild(makeEl("", "BUTTON"));
  getEl("#file-view").hidden = true;
  getEl("#login").hidden = true;
  getEl("#app").hidden = false;

  const ls = new Map([["collie.lang", JSON.stringify("zh")]]);
  const storage = {
    getItem(k) { return ls.has(k) ? ls.get(k) : null; },
    setItem(k, v) { ls.set(k, String(v)); },
    removeItem(k) { ls.delete(k); },
  };
  const document = {
    head: makeEl("head", "HEAD"),
    hidden: false, visibilityState: "visible", documentElement: htmlEl, body,
    title: "Collie", activeElement: null,
    getElementById(id) { return getEl("#" + id); },
    querySelector(sel) {
      if (sel.startsWith("#") && !sel.includes(" ") && !sel.includes("[") && !sel.includes(",")) return getEl(sel);
      if (sel === "#re-draft button") return getEl("#re-draft").firstElementChild;
      return walk(htmlEl, (n) => matchesSimple(n, sel));
    },
    querySelectorAll(sel) { return collect(htmlEl, (n) => matchesSimple(n, sel)); },
    createElement(tag) { return makeEl("", tag.toUpperCase()); },
    createDocumentFragment() { return makeEl("", "FRAGMENT"); },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, []);
      docListeners.get(type).push(fn);
    },
    removeEventListener() {},
  };

  function FakeDate(...args) {
    if (!(this instanceof FakeDate)) return new Date(fakeNow).toString();
    if (args.length === 0) return new Date(fakeNow);
    return new Date(...args);
  }
  FakeDate.now = () => fakeNow;
  FakeDate.parse = Date.parse;
  FakeDate.UTC = Date.UTC;
  FakeDate.prototype = Date.prototype;

  const ctx = {
    window: null, self: null, globalThis: null, document,
    innerWidth: 1280, innerHeight: 800, devicePixelRatio: 1, scrollTo() {},
    navigator: { userAgent: "Mozilla/5.0", language: "zh-CN", languages: ["zh-CN"] },
    location: { hash: "#/collie", origin: "http://127.0.0.1:7788", pathname: "/", search: "", hostname: "127.0.0.1", reload() {} },
    history: { replaceState() {}, pushState() {} },
    localStorage: storage, sessionStorage: storage,
    Date: FakeDate,
    performance: { now: () => fakeNow },
    CSS: { escape: (s) => String(s), supports: () => true },
    URLSearchParams, URL, AbortController,
    Event: class { constructor(t) { this.type = t; } },
    CustomEvent: function(t, o) { this.type = t; this.detail = o?.detail; },
    HTMLElement: { prototype: {} }, HTMLDialogElement: { prototype: {} },
    ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
    EventSource: Object.assign(function() { this.readyState = 1; this.addEventListener = () => {}; this.close = () => {}; }, { OPEN: 1, CLOSED: 2 }),
    matchMedia: (q) => ({ matches: q === "(prefers-reduced-motion: reduce)" ? true : false, addEventListener() {} }),
    getComputedStyle: () => ({ getPropertyValue: () => "" }),
    requestAnimationFrame(fn) { const id = rafSeq++; rafQueue.push({ id, fn }); return id; },
    cancelAnimationFrame(id) { rafQueue = rafQueue.filter((r) => r.id !== id); },
    setTimeout(fn, ms = 0) { const id = timerSeq++; timers.set(id, { fn, at: fakeNow + Math.max(0, Number(ms) || 0) }); return id; },
    clearTimeout(id) { timers.delete(id); },
    setInterval(fn, ms = 1000) { return timerSeq++; },
    clearInterval() {},
    fetch: async (url, init = {}) => {
      let body = null;
      try { body = init.body ? JSON.parse(init.body) : null; } catch {}
      apiCalls.push({ url, method: init.method || (init.body ? "POST" : "GET"), body });
      const mkResp = (obj, status = 200) => {
        const raw = JSON.stringify(obj);
        return {
          ok: status >= 200 && status < 300, status,
          headers: { get: (k) => (String(k || "").toLowerCase() === "content-type" ? "application/json" : null) },
          json: async () => obj, text: async () => raw,
        };
      };
      if (String(url).startsWith("/api/super/topics/view")) {
        const u = new URL(url, "http://localhost");
        const entry = u.searchParams.get("entry") || "";
        const topic = u.searchParams.get("topic") || "";
        const hit = topicResponses.get(entry) || topicResponses.get("topic:" + topic);
        if (hit) return mkResp(hit);
        return mkResp({ error: "not found" }, 404);
      }
      return mkResp({ ok: true });
    },
    confirm: () => true,
    console,
  };
  ctx.window = ctx; ctx.self = ctx; ctx.globalThis = ctx;
  ctx.window.addEventListener = () => {};
  ctx.window.removeEventListener = () => {};
  ctx.window.dispatchEvent = () => {};

  vm.createContext(ctx);
  vm.runInContext(i18nSrc, ctx, { filename: "web/i18n.js" });
  vm.runInContext(cacheSrc, ctx, { filename: "web/cache.js" });
  const marker = "  boot();\n})();";
  const expose = [
    "  globalThis.__T = {",
    "    setView: (v) => { view = v; },",
    "    getActiveThread: () => activeThreadRoot,",
    "    getTopicHiddenHead: () => _topicHiddenHead,",
    "    getActiveJump: () => activeJump ? { seq: activeJump.seq, sourceId: activeJump.sourceId, targetId: activeJump.targetId, phase: activeJump.phase } : null,",
    "    getJumpReturnOrigin: () => jumpReturnOrigin ? { ...jumpReturnOrigin } : null,",
    "    getSavedMainPos: () => _topicFilterSavedMainPos ? { ..._topicFilterSavedMainPos } : null,",
    "    getSavedTopicPos: (r, t) => getSavedTopicScrollPos(r, t),",
    "    applyLiveSuper: (s, o) => applyLiveSuper(s, o),",
    "    renderSuper: (o) => renderSuper(o),",
    "    enterTopicFilter: (...a) => enterTopicFilter(...a),",
    "    exitTopicFilter: (...a) => exitTopicFilter(...a),",
    "    openThreadDrawer: (...a) => openThreadDrawer(...a),",
    "    jumpToEntry: (...a) => jumpToEntry(...a),",
    "    captureCollieAnchor: () => captureCollieAnchor(viewScroller('collie')),",
    "  };",
    "})();",
  ].join("\n");
  assert.ok(appSrc.includes(marker), "failed to locate final boot() marker");
  vm.runInContext(appSrc.replace(marker, expose), ctx, { filename: "app.js" });

  function flushRAF() {
    for (let guard = 0; guard < 12 && rafQueue.length; guard++) {
      const q = rafQueue;
      rafQueue = [];
      for (const item of q) item.fn(fakeNow);
    }
  }
  async function flushMicrotasks(rounds = 8) {
    for (let i = 0; i < rounds; i++) await Promise.resolve();
  }
  function advanceTime(ms) {
    fakeNow += ms;
    for (const [id, t] of [...timers.entries()]) {
      if (t.at <= fakeNow) {
        timers.delete(id);
        t.fn();
      }
    }
  }
  function clickOnElement(target) {
    const ev = {
      type: "click",
      target,
      button: 0,
      detail: 1,
      metaKey: false,
      ctrlKey: false,
      shiftKey: false,
      altKey: false,
      defaultPrevented: false,
      propagationStopped: false,
      preventDefault() { this.defaultPrevented = true; },
      stopPropagation() { this.propagationStopped = true; },
    };
    let cur = target;
    while (cur && !ev.propagationStopped) {
      cur.dispatchEvent(ev);
      cur = cur.parentElement;
    }
    if (!ev.propagationStopped) {
      for (const fn of [...(docListeners.get("click") || [])]) fn(ev);
    }
    return ev;
  }

  ctx.__T.setView("collie");
  return { ctx, T: ctx.__T, getEl, scroller, superThread, apiCalls, flushRAF, flushMicrotasks, advanceTime, clickOnElement };
}

function topicRow(title, ids, latest, parentIds, extra = {}) {
  return {
    root_id: ids[0],
    latest_id: latest.id,
    latest_at: latest.at,
    latest_role: latest.role,
    title,
    topic: title,
    total_count: ids.length,
    entry_ids: ids,
    parent_ids: parentIds,
    ...extra,
  };
}

function isoAt(min) {
  return new Date(Date.parse("2026-12-24T03:00:00.000Z") + min * 60000).toISOString();
}

(async () => {
  // ─── Case 1: Same-topic single-line quote bar click stays inside topic, scrolls & flashes target (not self) ───
  {
    const E = createEnv();
    const entries = [];
    const parentIds = {};
    for (let i = 0; i < 12; i++) {
      const id = "e" + (10 + i);
      const isUser = i % 2 === 0;
      const re = i === 11
        ? { entry: "e12", who: "你", text: "请判断这些 minhash 选优是否一定要改" }
        : (i > 0 ? { entry: "e" + (9 + i), who: isUser ? "Collie" : "你", text: "消息 " + (i - 1) } : undefined);
      entries.push({
        id,
        role: isUser ? "user" : "collie",
        topic: "书签",
        text: i === 2 ? "请判断这些 minhash 选优是否一定要改" : ("书签话题第 " + i + " 条消息"),
        ...(re ? { re } : {}),
        at: isoAt(i),
      });
      if (re) parentIds[id] = re.entry;
    }
    const ids = entries.map((x) => x.id);
    E.T.applyLiveSuper({
      chat_revision: 1,
      router: { alive: true, status: "idle" },
      entries,
      topics: [topicRow("书签", ids, entries.at(-1), parentIds)],
      workers: [], pending: [], pinned: [],
    });
    E.flushRAF();

    // First verify in Main Chat clicking button.re still opens the topic as before.
    const mainQuoteBtn = E.superThread.querySelector('.say button.re[data-focus-msg="e21"][data-goto="e12"]');
    assert.ok(mainQuoteBtn, "main chat renders button.re with data-open-thread, data-focus-msg=e21, data-goto=e12");
    E.clickOnElement(mainQuoteBtn);
    E.flushRAF();
    assert.equal(E.T.getActiveThread(), "e10", "clicking button.re in main chat enters topic e10");

    // Scroll to bottom inside topic e10 and click the single-line quote bar on e21 pointing to e12.
    E.scroller.scrollTop = E.scroller.scrollHeight;
    E.advanceTime(500);
    const topicQuoteBtn = E.superThread.querySelector('.say button.re[data-focus-msg="e21"][data-goto="e12"]');
    assert.ok(topicQuoteBtn, "topic view renders single-line quote button.re with data-goto=e12");
    assert.equal(topicQuoteBtn.innerHTML.includes("re-topic"), false, "same-topic quote hides redundant topic title");
    const stBefore = E.scroller.scrollTop;

    const ev = E.clickOnElement(topicQuoteBtn);
    await E.flushMicrotasks();
    E.flushRAF();
    await E.flushMicrotasks();
    E.flushRAF();

    assert.equal(ev.defaultPrevented, true, "clicking quote bar prevents default");
    assert.equal(E.T.getActiveThread(), "e10", "clicking same-topic quote bar MUST stay inside topic e10");
    assert.equal(E.scroller.scrollTop < stBefore, true, "clicking earlier quote bar scrolls upward to target e12");
    const targetE12 = E.superThread.querySelector('.msg[data-id="e12"]');
    const selfE21 = E.superThread.querySelector('.msg[data-id="e21"]');
    assert.ok(targetE12 && targetE12.classList.contains("flash"), "quoted target e12 receives flash highlight");
    assert.equal(selfE21.classList.contains("flash"), false, "origin Collie message e21 must NOT be hijacked/flashed");
    const retOrig = E.T.getJumpReturnOrigin();
    assert.ok(retOrig && retOrig.entryId === "e21", "jumpReturnOrigin records origin e21 for return");
  }

  // ─── Case 2: Long topic (46 msgs, tail-20 mounted): clicking quote to deferred head stays in topic & reveals head ───
  {
    const E = createEnv();
    const entries = [];
    const parentIds = {};
    for (let i = 0; i < 46; i++) {
      const id = "e" + (500 + i);
      const isUser = i % 2 === 0;
      const re = i === 45
        ? { entry: "e504", who: "你", text: "早期需求约定 #4" }
        : (i > 0 ? { entry: "e" + (499 + i), who: isUser ? "Collie" : "你", text: "长话题 #" + (i - 1) } : undefined);
      entries.push({
        id,
        role: isUser ? "user" : "collie",
        topic: "超长话题",
        text: i === 4 ? "早期需求约定 #4" : ("长话题内容 #" + i),
        ...(re ? { re } : {}),
        at: isoAt(i),
      });
      if (re) parentIds[id] = re.entry;
    }
    const ids = entries.map((x) => x.id);
    E.T.applyLiveSuper({
      chat_revision: 2,
      router: { alive: true, status: "idle" },
      entries,
      topics: [topicRow("超长话题", ids, entries.at(-1), parentIds)],
      workers: [], pending: [], pinned: [],
    });
    E.flushRAF();

    E.T.enterTopicFilter("e500", "", "e545", { defaultBottom: true });
    E.flushRAF();
    assert.equal(E.T.getActiveThread(), "e500", "entered long topic e500");
    assert.equal(E.T.getTopicHiddenHead(), 26, "tail-20 mount defers first 26 entries");
    assert.equal(Boolean(E.superThread.querySelector('.msg[data-id="e504"]')), false, "e504 is initially deferred in memory");

    const quoteToHead = E.superThread.querySelector('.say button.re[data-focus-msg="e545"][data-goto="e504"]');
    assert.ok(quoteToHead, "tail reply e545 renders quote pointing to deferred e504");
    E.apiCalls.length = 0;
    E.clickOnElement(quoteToHead);
    await E.flushMicrotasks();
    E.flushRAF();
    await E.flushMicrotasks();
    E.flushRAF();

    assert.equal(E.T.getActiveThread(), "e500", "clicking quote to deferred-head target MUST stay inside topic e500 (zero exitTopicFilter)");
    assert.equal(E.T.getTopicHiddenHead(), 0, "_topicHiddenHead expands to mount e504");
    assert.equal(E.apiCalls.filter((c) => c.url.startsWith("/api/super/topics/view")).length, 0, "revealing in-memory deferred target requires 0 topic view network requests");
    const targetE504 = E.superThread.querySelector('.msg[data-id="e504"]');
    assert.ok(targetE504 && targetE504.classList.contains("flash"), "deferred-head target e504 is mounted and flashed");
    const retOrig = E.T.getJumpReturnOrigin();
    assert.ok(retOrig && retOrig.entryId === "e545" && retOrig.dir === "down", "jumpReturnOrigin points down to e545 after prepend");
  }

  // ─── Case 3: Server-paged topic (has_older=true): clicking quote loads centered topic page without exiting topic ───
  {
    const olderPageEntries = [
      { id: "e100", role: "user", topic: "分页长话题", text: "远古根消息", at: isoAt(0) },
      { id: "e102", role: "user", topic: "分页长话题", text: "远古关键提问", re: { entry: "e100", who: "你", text: "远古根消息" }, at: isoAt(1) },
      { id: "e103", role: "collie", topic: "分页长话题", text: "远古回复", re: { entry: "e102", who: "你", text: "远古关键提问" }, at: isoAt(2) },
    ];
    const tailPageEntries = [
      { id: "e180", role: "user", topic: "分页长话题", text: "最新追问", at: isoAt(80) },
      { id: "e181", role: "collie", topic: "分页长话题", text: "引用远古关键提问回答", re: { entry: "e102", who: "你", text: "远古关键提问" }, at: isoAt(81) },
    ];
    const E = createEnv({
      topicResponses: {
        e181: {
          topic: topicRow("分页长话题", ["e180", "e181"], tailPageEntries[1], { e181: "e102" }, { root_id: "e100", total_count: 82 }),
          entries: tailPageEntries,
          has_older: true,
          has_newer: false,
        },
        e102: {
          topic: topicRow("分页长话题", ["e100", "e102", "e103"], olderPageEntries[2], { e102: "e100", e103: "e102" }, { root_id: "e100", latest_id: "e181", total_count: 82 }),
          entries: olderPageEntries,
          has_older: false,
          has_newer: true,
        },
      },
    });
    E.T.applyLiveSuper({
      chat_revision: 3,
      earlier: true,
      router: { alive: true, status: "idle" },
      entries: tailPageEntries,
      topics: [topicRow("分页长话题", ["e180", "e181"], tailPageEntries[1], { e181: "e102" }, { root_id: "e100", total_count: 82 })],
      workers: [], pending: [], pinned: [],
    });
    E.flushRAF();

    E.T.enterTopicFilter("e100", "", "e181", { defaultBottom: true, fallbackTopic: "分页长话题" });
    await E.flushMicrotasks();
    E.flushRAF();
    assert.equal(E.T.getActiveThread(), "e100", "entered paged topic e100");

    const quoteOlder = E.superThread.querySelector('.say button.re[data-focus-msg="e181"][data-goto="e102"]');
    assert.ok(quoteOlder, "tail entry e181 renders quote pointing to older server page entry e102");
    E.clickOnElement(quoteOlder);
    await E.flushMicrotasks();
    E.flushRAF();
    await E.flushMicrotasks();
    E.flushRAF();

    assert.equal(E.T.getActiveThread(), "e100", "clicking server-paged same-topic quote stays inside topic e100");
    assert.ok(E.apiCalls.some((c) => c.url.includes("/api/super/topics/view?entry=e102")), "fetches centered topic slice for e102");
    const targetE102 = E.superThread.querySelector('.msg[data-id="e102"]');
    assert.ok(targetE102 && targetE102.classList.contains("flash"), "older server-paged entry e102 renders and flashes in-place");
    const retOrig = E.T.getJumpReturnOrigin();
    assert.ok(retOrig && retOrig.entryId === "e181" && retOrig.fromTopicWindow === true, "records fromTopicWindow for returning to tail page");
  }

  // ─── Case 4: Same-topic timer quote (no data-goto) is a clean no-op; cross-topic quote switches directly to target topic; untagged parent included ───
  {
    const E = createEnv();
    const uUntagged = { id: "e300", role: "user", text: "未带 topic 标签的父提问", at: isoAt(0) };
    const cTopicA = { id: "e301", role: "collie", topic: "话题甲", text: "话题甲的回复", re: { entry: "e300", who: "你", text: uUntagged.text }, at: isoAt(1) };
    const cTimerA = { id: "e302", role: "collie", topic: "话题甲", text: "定时巡检摘要", re: { who: "定时巡检", text: "每日巡检" }, at: isoAt(2) };
    const uTopicB = { id: "e400", role: "user", topic: "话题乙", text: "话题乙根消息", at: isoAt(3) };
    const cTopicB = { id: "e401", role: "collie", topic: "话题乙", text: "话题乙回复", re: { entry: "e400", who: "你", text: uTopicB.text }, at: isoAt(4) };
    const cCross = { id: "e303", role: "collie", topic: "话题甲", text: "引用话题乙结论", re: { entry: "e400", who: "你", text: uTopicB.text }, at: isoAt(5) };

    // Deliberately omit untagged uUntagged from topic A entry_ids to verify resolveFilteredSuperEntries rescues it.
    E.T.applyLiveSuper({
      chat_revision: 4,
      router: { alive: true, status: "idle" },
      entries: [uUntagged, cTopicA, cTimerA, uTopicB, cTopicB, cCross],
      topics: [
        topicRow("话题甲", ["e301", "e302", "e303"], cCross, { e301: "e300", e303: "e400" }),
        topicRow("话题乙", ["e400", "e401"], cTopicB, { e401: "e400" }),
      ],
      workers: [], pending: [], pinned: [],
    });
    E.flushRAF();

    E.T.enterTopicFilter("e301", "", "e303", { defaultBottom: true });
    E.flushRAF();
    assert.ok(E.superThread.querySelector('.msg[data-id="e300"]'), "untagged in_reply_to parent e300 is included in topic A filtered stream");

    // Clicking timer quote inside same active topic must be a no-op (no jump/re-entry).
    E.scroller.scrollTop = 120;
    const timerBtn = E.superThread.querySelector('.say button.re.is-timer-quote[data-focus-msg="e302"]');
    assert.ok(timerBtn, "timer quote button renders in topic A");
    E.clickOnElement(timerBtn);
    await E.flushMicrotasks();
    E.flushRAF();
    assert.equal(E.T.getActiveThread(), "e301", "clicking same-topic timer quote keeps topic A active");
    assert.equal(E.scroller.scrollTop, 120, "clicking same-topic timer quote does not jump scrollTop");

    // Clicking cross-topic quote pointing to Topic B (e400) switches directly to Topic B focused on e400 (does not dump to Main).
    const crossBtn = E.superThread.querySelector('.say button.re[data-focus-msg="e303"][data-goto="e400"]');
    assert.ok(crossBtn, "cross-topic quote button renders with data-goto=e400");
    E.clickOnElement(crossBtn);
    await E.flushMicrotasks();
    E.flushRAF();
    assert.equal(E.T.getActiveThread(), "e400", "clicking cross-topic quote switches cleanly to target topic B (e400) instead of exiting to main");
    assert.ok(E.superThread.querySelector('.msg[data-id="e400"]')?.classList.contains("flash"), "cross-topic target e400 flashes in Topic B");
    const savedA = E.T.getSavedTopicPos("e301", "话题甲");
    assert.ok(savedA && savedA.snap && savedA.snap.scrollTop === 120, "leaving Topic A via cross-topic quote saves Topic A scroll position");
  }

  // ─── Case 5: Per-view independent reading scroll position memory (Main <-> Topic A <-> Topic B) + bottom arrivals + explicit jump priority ───
  {
    const E = createEnv({ rowHeight: 180, viewportH: 600 });
    const entries = [];
    const topicAIds = [];
    const topicAParents = {};
    const topicBIds = [];
    const topicBParents = {};
    let seq = 1;
    for (let i = 0; i < 16; i++) {
      const idA = "e" + (seq++);
      entries.push({
        id: idA, role: i % 2 === 0 ? "user" : "collie", topic: "话题Alpha",
        text: "Alpha 消息 #" + i,
        ...(topicAIds.length ? { re: { entry: topicAIds.at(-1), who: "对方", text: "prev" } } : {}),
        at: isoAt(seq),
      });
      if (topicAIds.length) topicAParents[idA] = topicAIds.at(-1);
      topicAIds.push(idA);

      const idB = "e" + (seq++);
      entries.push({
        id: idB, role: i % 2 === 0 ? "user" : "collie", topic: "话题Beta",
        text: "Beta 消息 #" + i,
        ...(topicBIds.length ? { re: { entry: topicBIds.at(-1), who: "对方", text: "prev" } } : {}),
        at: isoAt(seq),
      });
      if (topicBIds.length) topicBParents[idB] = topicBIds.at(-1);
      topicBIds.push(idB);
    }

    const buildPayload = (rev, extra = []) => {
      const all = entries.concat(extra);
      const aIds = topicAIds.concat(extra.filter((x) => x.topic === "话题Alpha").map((x) => x.id));
      const bIds = topicBIds.concat(extra.filter((x) => x.topic === "话题Beta").map((x) => x.id));
      const aLatest = all.findLast((x) => x.topic === "话题Alpha");
      const bLatest = all.findLast((x) => x.topic === "话题Beta");
      return {
        chat_revision: rev,
        router: { alive: true, status: "idle" },
        entries: all,
        topics: [
          topicRow("话题Alpha", aIds, aLatest, topicAParents),
          topicRow("话题Beta", bIds, bLatest, topicBParents),
        ],
        workers: [], pending: [], pinned: [],
      };
    };

    E.T.applyLiveSuper(buildPayload(10));
    E.flushRAF();

    // 1) Main chat: scroll up to middle (~row 10, exact pixel offset).
    E.scroller.scrollTop = 1835;
    E.scroller.dispatchEvent({ type: "scroll" });
    E.flushRAF();
    const mainAncBefore = E.T.captureCollieAnchor();
    assert.ok(mainAncBefore && mainAncBefore.anchorId, "main chat captures visible top anchor");
    const mainTopBefore = E.scroller.scrollTop;

    // 2) Switch Main -> Topic Alpha: first visit starts at bottom.
    E.T.enterTopicFilter(topicAIds[0], "", topicAIds.at(-1), { defaultBottom: true, fallbackTopic: "话题Alpha" });
    E.flushRAF();
    assert.equal(E.T.getActiveThread(), topicAIds[0], "entered Topic Alpha");
    const alphaMax1 = Math.max(0, E.scroller.scrollHeight - E.scroller.clientHeight);
    assert.ok(Math.abs(E.scroller.scrollTop - alphaMax1) <= 2, "first entry to Topic Alpha pins to bottom");

    // 3) Scroll up in Topic Alpha to middle (~row 5).
    E.scroller.scrollTop = 925;
    E.scroller.dispatchEvent({ type: "scroll" });
    E.flushRAF();
    const alphaAncBefore = E.T.captureCollieAnchor();
    assert.ok(alphaAncBefore && alphaAncBefore.anchorId, "Topic Alpha captures visible top anchor");
    const alphaTopBefore = E.scroller.scrollTop;

    // 4) Switch Topic Alpha -> Topic Beta (first visit -> bottom).
    E.T.enterTopicFilter(topicBIds[0], "", topicBIds.at(-1), { defaultBottom: true, fallbackTopic: "话题Beta" });
    E.flushRAF();
    assert.equal(E.T.getActiveThread(), topicBIds[0], "entered Topic Beta");
    const betaMax1 = Math.max(0, E.scroller.scrollHeight - E.scroller.clientHeight);
    assert.ok(Math.abs(E.scroller.scrollTop - betaMax1) <= 2, "first entry to Topic Beta pins to bottom");

    // 5) New messages arrive at the bottom of BOTH Topic Alpha and Main while user is in Topic Beta!
    const newAlpha = { id: "e90", role: "collie", topic: "话题Alpha", text: "离线新到达 Alpha", re: { entry: topicAIds.at(-1), who: "对方", text: "prev" }, at: isoAt(90) };
    const newBeta = { id: "e91", role: "collie", topic: "话题Beta", text: "离线新到达 Beta", re: { entry: topicBIds.at(-1), who: "对方", text: "prev" }, at: isoAt(91) };
    E.T.applyLiveSuper(buildPayload(11, [newAlpha, newBeta]));
    E.flushRAF();

    // 6) Switch Topic Beta -> Topic Alpha: MUST restore exact Alpha mid-history anchor despite new bottom message!
    E.T.enterTopicFilter(topicAIds[0], "", "e90", { defaultBottom: true, fallbackTopic: "话题Alpha" });
    E.flushRAF();
    assert.equal(E.T.getActiveThread(), topicAIds[0], "returned to Topic Alpha");
    const alphaAncAfter = E.T.captureCollieAnchor();
    assert.equal(alphaAncAfter.anchorId, alphaAncBefore.anchorId, "Topic Alpha restores exact anchored message ID");
    assert.ok(Math.abs(alphaAncAfter.anchorOffset - alphaAncBefore.anchorOffset) <= 1, "Topic Alpha restores exact pixel offset");
    assert.ok(Math.abs(E.scroller.scrollTop - alphaTopBefore) <= 1, "Topic Alpha scrollTop unaffected by new bottom arrival");

    // 7) Switch Topic Alpha -> Main: MUST restore exact Main mid-history anchor despite new bottom messages!
    E.T.exitTopicFilter();
    E.flushRAF();
    assert.equal(E.T.getActiveThread(), null, "returned to Main chat");
    const mainAncAfter = E.T.captureCollieAnchor();
    assert.equal(mainAncAfter.anchorId, mainAncBefore.anchorId, "Main chat restores exact anchored message ID");
    assert.ok(Math.abs(mainAncAfter.anchorOffset - mainAncBefore.anchorOffset) <= 1, "Main chat restores exact pixel offset");
    assert.ok(Math.abs(E.scroller.scrollTop - mainTopBefore) <= 1, "Main chat scrollTop unaffected by new bottom arrivals");

    // 8) Explicit jump target beats saved mid-history position for Topic Alpha!
    E.T.openThreadDrawer(topicAIds[0], "e90", "e90");
    E.flushRAF();
    assert.equal(E.T.getActiveThread(), topicAIds[0], "explicit target entered Topic Alpha");
    assert.ok(E.superThread.querySelector('.msg[data-id="e90"]')?.classList.contains("flash"), "explicit target e90 wins over saved mid-history position");

    // 9) Scroll both Main and Topic Alpha to bottom -> switching back & forth keeps both pinned at latest bottom!
    E.scroller.scrollTop = E.scroller.scrollHeight;
    E.scroller.dispatchEvent({ type: "scroll" });
    E.flushRAF();
    E.T.exitTopicFilter();
    E.flushRAF();
    E.scroller.scrollTop = E.scroller.scrollHeight;
    E.scroller.dispatchEvent({ type: "scroll" });
    E.flushRAF();

    // Arrive one more message in Alpha & Main while switching back and forth.
    E.T.enterTopicFilter(topicAIds[0], "", "e90", { defaultBottom: true, fallbackTopic: "话题Alpha" });
    E.flushRAF();
    const alphaBotMax = Math.max(0, E.scroller.scrollHeight - E.scroller.clientHeight);
    assert.ok(Math.abs(E.scroller.scrollTop - alphaBotMax) <= 2, "Topic Alpha left at bottom returns pinned at bottom");

    const newAlpha2 = { id: "e92", role: "collie", topic: "话题Alpha", text: "最新到达 Alpha #2", re: { entry: "e90", who: "Collie", text: "prev" }, at: isoAt(92) };
    E.T.applyLiveSuper(buildPayload(12, [newAlpha, newBeta, newAlpha2]));
    E.flushRAF();

    E.T.exitTopicFilter();
    E.flushRAF();
    const mainBotMax = Math.max(0, E.scroller.scrollHeight - E.scroller.clientHeight);
    assert.ok(Math.abs(E.scroller.scrollTop - mainBotMax) <= 2, "Main left at bottom returns pinned at latest bottom after new message");

    // 10) Returning to Topic Beta (which was left at bottom) stays pinned at Beta's latest bottom too.
    E.T.enterTopicFilter(topicBIds[0], "", "e91", { defaultBottom: true, fallbackTopic: "话题Beta" });
    E.flushRAF();
    const betaBotMax = Math.max(0, E.scroller.scrollHeight - E.scroller.clientHeight);
    assert.ok(Math.abs(E.scroller.scrollTop - betaBotMax) <= 2, "Topic Beta left at bottom returns pinned at latest bottom");
  }

  console.log("ALL_TOPIC_QUOTE_JUMP_AND_SCROLL_MEMORY_TESTS_OK");
})().catch((err) => { console.error(err); process.exit(1); });
`

	out, err := runNodeScript(t, "", script, appJSPath)
	if err != nil {
		t.Fatalf("topic quote jump & scroll memory test failed: %v\n%s", err, string(out))
	}
	t.Log(string(out))
}
