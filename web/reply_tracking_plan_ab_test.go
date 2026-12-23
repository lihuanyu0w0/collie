package web

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReplyTrackingPlanABFrontendContracts(t *testing.T) {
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

const appSrc = fs.readFileSync(process.argv[1], "utf8");
const cssSrc = fs.readFileSync(process.argv[2], "utf8");
const i18nSrc = fs.readFileSync(path.join(process.cwd(), "i18n.js"), "utf8");
const cacheSrc = fs.readFileSync(path.join(process.cwd(), "cache.js"), "utf8");

// ─── 1. CSS Contract: 5px monochrome .mrj-dot matching .th-pop-dot.is-unread ───
assert.ok(cssSrc.includes("#v-collie .mine-reply-row > .mine-reply-jump .mrj-dot {"), "CSS must define .mrj-dot");
assert.ok(cssSrc.includes("width: 5px;") && cssSrc.includes("height: 5px;"), ".mrj-dot must be 5px monochrome circle");
assert.ok(!appSrc.includes("_sessionReadEntryIds"), "app.js must remove legacy single-device _sessionReadEntryIds patch");
assert.ok(!appSrc.includes("collie.topicRead"), "app.js must remove legacy localStorage collie.topicRead patch");

// ─── 2. Minimal DOM harness for Plan A + Plan B end-to-end checks ───
function createEnv() {
  let fakeNow = Date.UTC(2026, 11, 23, 12, 0, 0);
  let timerSeq = 1;
  const timers = new Map();
  const readCalls = [];
  const docListeners = new Map();

  function escAttr(s) {
    return String(s ?? "").replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  }
  function parseAttrs(raw) {
    const out = {};
    const re = /([a-zA-Z0-9_:-]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+)))?/g;
    let m;
    while ((m = re.exec(raw)) !== null) out[m[1]] = m[2] ?? m[3] ?? m[4] ?? "";
    return out;
  }
  function makeClassList(el) {
    const set = new Set();
    const sync = () => { el._className = [...set].join(" "); };
    return {
      add(...cs) { for (const c of cs) if (c) set.add(c); sync(); },
      remove(...cs) { for (const c of cs) set.delete(c); sync(); },
      toggle(c, force) {
        const has = set.has(c);
        const next = force === undefined ? !has : !!force;
        if (next) set.add(c); else set.delete(c);
        sync();
        return next;
      },
      contains(c) { return set.has(c); },
      _setFromString(str) {
        set.clear();
        for (const p of String(str || "").split(/\s+/)) if (p) set.add(p);
        sync();
      },
    };
  }
  function matchesPart(el, part) {
    if (!el || el.nodeType !== 1) return false;
    let s = part.trim();
    if (!s) return false;
    const attrs = [];
    s = s.replace(/\[([^\]]+)\]/g, (_, inner) => {
      const eq = inner.indexOf("=");
      if (eq >= 0) attrs.push([inner.slice(0, eq).trim(), inner.slice(eq + 1).trim().replace(/^["']|["']$/g, "")]);
      else attrs.push([inner.trim(), null]);
      return "";
    });
    let tag = "", id = "";
    const classes = [];
    for (const tok of s.match(/([#.][a-zA-Z0-9_-]+|[a-zA-Z0-9_-]+)/g) || []) {
      if (tok[0] === "#") id = tok.slice(1);
      else if (tok[0] === ".") classes.push(tok.slice(1));
      else tag = tok.toUpperCase();
    }
    if (tag && el.tagName !== tag) return false;
    if (id && el.id !== id) return false;
    for (const c of classes) if (!el.classList.contains(c)) return false;
    for (const [k, v] of attrs) {
      const got = el.getAttribute(k);
      if (v === null) { if (got === null) return false; }
      else if (got !== v) return false;
    }
    return true;
  }
  function matchesSimple(el, sel) {
    for (const raw of String(sel || "").split(",")) {
      const chain = raw.trim().split(/\s+/).filter(Boolean);
      if (!chain.length) continue;
      if (!matchesPart(el, chain[chain.length - 1])) continue;
      let cur = el.parentElement, idx = chain.length - 2;
      while (idx >= 0 && cur) {
        if (matchesPart(cur, chain[idx])) idx--;
        cur = cur.parentElement;
      }
      if (idx < 0) return true;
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
  const VOID_TAGS = new Set(["IMG", "INPUT", "BR", "HR", "PATH", "CIRCLE", "ELLIPSE", "RECT", "LINE", "POLYLINE", "POLYGON", "SOURCE", "META", "LINK"]);
  function parseHtmlInto(parent, html) {
    for (const c of parent.children) { c.parentElement = null; c.parentNode = null; }
    parent.children = [];
    parent._textOnly = "";
    const str = String(html ?? "");
    if (!str.includes("<")) { parent._textOnly = str; return; }
    const stack = [parent];
    const re = /<!--[\s\S]*?-->|<\/([a-zA-Z0-9-]+)\s*>|<([a-zA-Z0-9-]+)([^>]*?)(\/?)>|([^<]+)/g;
    let m;
    while ((m = re.exec(str)) !== null) {
      const top = stack[stack.length - 1];
      if (m[0].startsWith("<!--")) continue;
      if (m[1]) {
        const closing = m[1].toUpperCase();
        for (let k = stack.length - 1; k >= 1; k--) {
          if (stack[k].tagName === closing) { stack.length = k; break; }
        }
      } else if (m[2]) {
        const tag = m[2].toUpperCase();
        const node = makeEl("", tag);
        for (const [k, v] of Object.entries(parseAttrs(m[3] || ""))) node.setAttribute(k, v);
        top.appendChild(node);
        if (!m[4] && !VOID_TAGS.has(tag)) stack.push(node);
      } else if (m[5]) {
        const txt = m[5].replace(/&lt;/g, "<").replace(/&gt;/g, ">").replace(/&quot;/g, '"').replace(/&#39;/g, "'").replace(/&amp;/g, "&");
        if (top.children.length === 0) top._textOnly += txt;
        else {
          const span = makeEl("", "#TEXT");
          span.nodeType = 3;
          span._textOnly = txt;
          top.appendChild(span);
        }
      }
    }
  }
  function makeEl(id = "", tagName = "DIV") {
    const attrs = new Map();
    const listeners = new Map();
    const el = {
      id, tagName, nodeType: 1, _className: "", _textOnly: "",
      value: "", hidden: false, disabled: false, checked: false, open: false, inert: false, tabIndex: 0,
      title: "", href: "", dataset: {}, children: [],
      scrollTop: 0, clientHeight: 600, scrollHeight: 2400, clientWidth: 720, offsetWidth: 720, offsetHeight: 80,
      style: { setProperty() {}, getPropertyValue: () => "", removeProperty() {} },
      get childNodes() { return el.children; },
      get childElementCount() { return el.children.length; },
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
        if (el.nodeType === 3) return el._textOnly || "";
        const tag = el.tagName.toLowerCase();
        const parts = [];
        if (el.id) parts.push('id="' + escAttr(el.id) + '"');
        if (el._className) parts.push('class="' + escAttr(el._className) + '"');
        for (const [k, v] of attrs.entries()) if (k !== "id" && k !== "class") parts.push(k + '="' + escAttr(v) + '"');
        for (const [dk, dv] of Object.entries(el.dataset)) {
          if (dv === undefined) continue;
          const ak = "data-" + dk.replace(/[A-Z]/g, (m) => "-" + m.toLowerCase());
          if (!attrs.has(ak)) parts.push(ak + '="' + escAttr(dv) + '"');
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
        if (child.tagName === "FRAGMENT") { for (const sub of [...child.children]) el.appendChild(sub); return child; }
        if (child.parentElement) child.parentElement.removeChild(child);
        child.parentElement = el; child.parentNode = el;
        el.children.push(child);
        return child;
      },
      insertBefore(child, ref) {
        if (!child) return child;
        if (child.tagName === "FRAGMENT") { for (const sub of [...child.children]) el.insertBefore(sub, ref); return child; }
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
        el.children[idx] = next;
        old.parentElement = null; old.parentNode = null;
        return old;
      },
      replaceChildren(...ns) {
        for (const c of el.children) { c.parentElement = null; c.parentNode = null; }
        el.children = [];
        for (const n of ns) if (n && typeof n === "object") el.appendChild(n);
      },
      remove() { if (el.parentElement) el.parentElement.removeChild(el); },
      append(...ns) { for (const n of ns) if (n && typeof n === "object") el.appendChild(n); },
      contains(t) { let cur = t; while (cur) { if (cur === el) return true; cur = cur.parentElement; } return false; },
      setAttribute(k, v) {
        const sv = String(v);
        if (k === "id") { el.id = sv; return; }
        if (k === "class") { el.className = sv; return; }
        if (k === "title") el.title = sv;
        attrs.set(k, sv);
        if (k.startsWith("data-")) el.dataset[k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase())] = sv;
      },
      getAttribute(k) {
        if (k === "id") return el.id || null;
        if (k === "class") return el._className || null;
        if (k === "title") return el.title || (attrs.has(k) ? attrs.get(k) : null);
        if (k.startsWith("data-")) {
          const dk = k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase());
          if (el.dataset[dk] !== undefined) return String(el.dataset[dk]);
        }
        return attrs.has(k) ? attrs.get(k) : null;
      },
      hasAttribute(k) { return el.getAttribute(k) !== null; },
      removeAttribute(k) {
        attrs.delete(k);
        if (k.startsWith("data-")) delete el.dataset[k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase())];
      },
      matches(sel) { return matchesSimple(el, sel); },
      closest(sel) { let cur = el; while (cur) { if (matchesSimple(cur, sel)) return cur; cur = cur.parentElement; } return null; },
      querySelector(sel) {
        if (sel.startsWith(":scope >")) {
          const sub = sel.split(",").map((p) => p.trim().replace(/^:scope\s*>\s*/, "")).join(", ");
          return el.children.find((c) => matchesSimple(c, sub)) || null;
        }
        return walk(el, (n) => matchesSimple(n, sel));
      },
      querySelectorAll(sel) {
        if (sel.startsWith(":scope >")) {
          const sub = sel.split(",").map((p) => p.trim().replace(/^:scope\s*>\s*/, "")).join(", ");
          return el.children.filter((c) => matchesSimple(c, sub));
        }
        return collect(el, (n) => matchesSimple(n, sel));
      },
      addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
      removeEventListener() {},
      dispatchEvent(ev) { for (const fn of [...(listeners.get(ev.type) || [])]) fn(ev); },
      getAnimations() { return []; },
      scrollTo(arg) { el.scrollTop = typeof arg === "object" ? Number(arg.top) : Number(arg); },
      getBoundingClientRect() {
        if (el.id === "super-scroller") return { top: 0, bottom: el.clientHeight, left: 0, right: el.clientWidth, width: el.clientWidth, height: el.clientHeight };
        const row = el.closest(".say, .mine");
        const rows = superThread.children || [];
        const idx = rows.indexOf(row);
        const top = (idx >= 0 ? idx * 140 : 0) - scroller.scrollTop;
        return { top, bottom: top + 90, left: 0, right: 600, width: 600, height: 90 };
      },
      focus() {}, blur() {}, scrollIntoView() {},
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
    if (!els.has(sel)) els.set(sel, makeEl(sel.startsWith("#") ? sel.slice(1) : sel, sel.includes("input") ? "TEXTAREA" : "DIV"));
    return els.get(sel);
  };
  const body = makeEl("body", "BODY");
  const htmlEl = makeEl("html", "HTML");
  htmlEl.appendChild(body);
  const vCollie = getEl("#v-collie");
  const scroller = makeEl("super-scroller", "DIV");
  const superThread = getEl("#super-thread");
  const superWorking = getEl("#super-working");
  superWorking.hidden = true;
  scroller.appendChild(superThread);
  scroller.appendChild(superWorking);
  vCollie.appendChild(scroller);
  body.appendChild(vCollie);
  for (const s of ["#app", "#login", "#super-composer", "#super-input", "#re-draft", "#file-view", "#super-jump", "#collie-threads-list", "#np-threads-cnt", "#open-notes-btn", "#open-notes-dot", "#collie-threads-dot", "#notes-pane"]) {
    const e = getEl(s);
    if (!e.parentElement) body.appendChild(e);
  }
  getEl("#re-draft").appendChild(makeEl("", "BUTTON"));
  getEl("#file-view").hidden = true;
  getEl("#login").hidden = true;
  getEl("#app").hidden = false;

  const ls = new Map([["collie.lang", JSON.stringify("zh")]]);
  const document = {
    head: makeEl("head", "HEAD"),
    hidden: false, visibilityState: "visible", documentElement: htmlEl, body,
    hasFocus: () => true, title: "Collie", activeElement: null,
    getElementById: (id) => getEl("#" + id),
    querySelector: (sel) => (sel.startsWith("#") && !sel.includes(" ") && !sel.includes("[") ? getEl(sel) : walk(htmlEl, (n) => matchesSimple(n, sel))),
    querySelectorAll: (sel) => collect(htmlEl, (n) => matchesSimple(n, sel)),
    createElement: (tag) => makeEl("", tag.toUpperCase()),
    createDocumentFragment: () => makeEl("", "FRAGMENT"),
    addEventListener(type, fn) { if (!docListeners.has(type)) docListeners.set(type, []); docListeners.get(type).push(fn); },
    removeEventListener() {},
  };

  function FakeDate(...args) {
    if (!(this instanceof FakeDate)) return new Date(fakeNow).toString();
    return args.length === 0 ? new Date(fakeNow) : new Date(...args);
  }
  FakeDate.now = () => fakeNow;
  FakeDate.parse = Date.parse;
  FakeDate.UTC = Date.UTC;
  FakeDate.prototype = Date.prototype;

  const ctx = {
    window: null, self: null, globalThis: null, document,
    innerWidth: 1440, innerHeight: 900, devicePixelRatio: 1, scrollTo() {},
    navigator: { userAgent: "Mozilla/5.0", language: "zh-CN", languages: ["zh-CN"] },
    location: { hash: "#/collie", origin: "http://127.0.0.1:7788", pathname: "/", search: "", hostname: "127.0.0.1" },
    history: { replaceState() {}, pushState() {} },
    localStorage: { getItem: (k) => (ls.has(k) ? ls.get(k) : null), setItem: (k, v) => ls.set(k, String(v)), removeItem: (k) => ls.delete(k) },
    sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
    Date: FakeDate, performance: { now: () => fakeNow },
    CSS: { escape: (s) => String(s), supports: () => true },
    URLSearchParams, URL, AbortController,
    Event: class { constructor(t) { this.type = t; } },
    CustomEvent: function(t, o) { this.type = t; this.detail = o?.detail; },
    HTMLElement: { prototype: {} }, HTMLDialogElement: { prototype: {} },
    ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
    MutationObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
    EventSource: Object.assign(function() { this.readyState = 1; this.addEventListener = () => {}; this.close = () => {}; }, { OPEN: 1, CLOSED: 2 }),
    matchMedia: () => ({ matches: false, addEventListener() {} }),
    getComputedStyle: () => ({ getPropertyValue: () => "" }),
    requestAnimationFrame: (fn) => { fn(fakeNow); return 1; },
    cancelAnimationFrame() {},
    setTimeout(fn, ms = 0) { const id = timerSeq++; timers.set(id, { fn, at: fakeNow + Math.max(0, Number(ms) || 0) }); return id; },
    clearTimeout(id) { timers.delete(id); },
    setInterval: () => 0, clearInterval() {},
    addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
    fetch: async (url, init = {}) => {
      let body = null;
      try { body = init.body ? JSON.parse(init.body) : null; } catch {}
      if (String(url) === "/api/chat/read") readCalls.push(body);
      const res = { ok: true, last_read_entry_id: body?.entry_id || "" };
      return { ok: true, status: 200, headers: { get: () => "application/json" }, json: async () => res, text: async () => JSON.stringify(res) };
    },
    console,
  };
  ctx.window = ctx; ctx.self = ctx; ctx.globalThis = ctx;
  vm.createContext(ctx);
  vm.runInContext(i18nSrc, ctx, { filename: "web/i18n.js" });
  vm.runInContext(cacheSrc, ctx, { filename: "web/cache.js" });

  const marker = "  boot();\n})();";
  const expose = [
    "  globalThis.__P = {",
    "    setView: (v) => { view = v; },",
    "    setBooted: (b) => { booted = !!b; liveSuperSynced = !!b; },",
    "    setState: (st) => { localState = Object.assign({ agents: [], shells: [], workspaces: [], panes: [], ok: true }, st); state = mergedState(); },",
    "    applyLiveSuper: (s, o) => applyLiveSuper(s, o),",
    "    renderSuper: (o) => renderSuper(o),",
    "    renderCollieThreadsMenu: () => renderCollieThreadsMenu(),",
    "    markTopicReadByEntryId: (id, es, o) => markTopicReadByEntryId(id, es, o),",
    "    openThreadDrawer: (r, f, a, o) => openThreadDrawer(r, f, a, o),",
    "    closeThreadDrawer: (o) => closeThreadDrawer(o),",
    "  };",
    "})();",
  ].join("\n");
  vm.runInContext(appSrc.replace(marker, expose), ctx, { filename: "app.js" });
  const advance = (ms) => {
    const target = fakeNow + ms;
    while (true) {
      let nid = null, nat = target + 1;
      for (const [id, t] of timers.entries()) if (t.at <= target && t.at < nat) { nat = t.at; nid = id; }
      if (nid === null) break;
      const t = timers.get(nid);
      timers.delete(nid);
      fakeNow = t.at;
      t.fn();
    }
    fakeNow = target;
  };
  return { ctx, P: ctx.__P, getEl, superThread, scroller, readCalls, ls, advance, iso: (offsetSec) => new Date(fakeNow + offsetSec * 1000).toISOString() };
}

// ─── 3. Plan A + Plan B Integrated Frontend Verification ───
{
  const E = createEnv();
  E.P.setView("collie");
  E.P.setBooted(true);

  const entries = [
    // Baseline read topic
    { id: "e1", role: "user", text: "早安", topic: "开场", at: E.iso(-600) },
    { id: "e2", role: "collie", text: "早安。", topic: "开场", re: { entry: "e1", who: "你", text: "早安" }, at: E.iso(-590) },

    // Topic A: transitional ack immediately after uA (gap=0), then interspersed messages, then dereferenced async final conclusion!
    { id: "e3", role: "user", text: "帮我排查首屏打包体积", topic: "打包体积排查", at: E.iso(-500) },
    { id: "e4", role: "collie", text: "收到，已派给 worker 核查。", topic: "打包体积排查", re: { entry: "e3", who: "你", text: "帮我排查首屏打包体积" }, at: E.iso(-495) },

    // Decision card whose .inplace-reply gets a transitional ack then a dereferenced final conclusion (with re.worker set!)
    { id: "e5", role: "collie", text: "是否同步合并连续 const？", topic: "打包优化拍板", options: ["合并", "暂缓"], pick: { state: "picked", text: "合并", at: E.iso(-480) }, at: E.iso(-485) },
    { id: "e6", role: "collie", text: "明白，已派出 worker 落实合并。", topic: "打包优化拍板", re: { entry: "e5", who: "你选择了", text: "「合并」" }, at: E.iso(-475) },

    // Topic B active chat at bottom (read by user reply / topic cursor)
    { id: "e7", role: "user", text: "顺便看下暗色对比度", topic: "暗色打磨", at: E.iso(-400) },
    { id: "e8", role: "collie", text: "暗色对比度正常。", topic: "暗色打磨", re: { entry: "e7", who: "你", text: "顺便看下暗色对比度" }, at: E.iso(-390) },
    { id: "e9", role: "user", text: "好，暗色这边先这样", topic: "暗色打磨", re: { entry: "e8", who: "Collie", text: "暗色对比度正常。" }, at: E.iso(-380) },

    // Running workers' topics (3 running workers to verify Topic A unread floats into top 3 above all running workers!)
    { id: "e10", role: "user", text: "跑长任务 1", topic: "后台压测1", at: E.iso(-350) },
    { id: "e11", role: "user", text: "跑长任务 2", topic: "后台压测2", at: E.iso(-340) },
    { id: "e12", role: "user", text: "跑长任务 3", topic: "后台压测3", at: E.iso(-330) },

    // Unread 2-msg stub (must still float above running workers in compact mode!)
    { id: "e13", role: "user", text: "版本号是多少？", topic: "版本短问", at: E.iso(-310) },
    { id: "e14", role: "collie", text: "当前是 v0.4.2。", topic: "版本短问", re: { entry: "e13", who: "你", text: "版本号是多少？" }, at: E.iso(-300) },

    // Late dereferenced async final conclusions (carrying worker provenance!)
    { id: "e15", role: "collie", text: "排查完成：首屏 5 文件 gzip 已压到 838.16 KiB。", topic: "打包体积排查", re: { entry: "e3", who: "你", text: "帮我排查首屏打包体积", worker: "wk-bundle", worker_id: "w_1" }, at: E.iso(-100) },
    { id: "e16", role: "collie", text: "合并落地完成：节省 3.05 KiB 且全量单测绿灯。", topic: "打包优化拍板", re: { entry: "e5", who: "你选择了", text: "「合并」", worker: "wk-opt", worker_id: "w_2" }, at: E.iso(-90) },
  ];

  E.P.setState({
    agents: [
      { pane_id: "p1", name: "wk-1", kind: "codex", status: "working", is_agent: true },
      { pane_id: "p2", name: "wk-2", kind: "codex", status: "working", is_agent: true },
      { pane_id: "p3", name: "wk-3", kind: "codex", status: "working", is_agent: true },
    ],
  });
  E.P.applyLiveSuper({
    router: { alive: true, status: "idle" },
    entries,
    last_read_entry_id: "e16", // main timeline divider already moved to bottom via Topic B chat!
    topic_read_floor: "e2",    // Plan A: floor stayed at e2!
    topic_read_cursors: { "暗色打磨": "e9", "e7": "e9", "打包优化拍板": "e6", "e5": "e6" },
    topics: [
      { root_id: "e1", latest_id: "e2", latest_role: "collie", latest_at: E.iso(-590), topic: "开场", total_count: 2, entry_ids: ["e1", "e2"], unread: false },
      { root_id: "e3", latest_id: "e15", latest_role: "collie", latest_at: E.iso(-100), topic: "打包体积排查", total_count: 3, entry_ids: ["e3", "e4", "e15"], unread: true },
      { root_id: "e5", latest_id: "e16", latest_role: "collie", latest_at: E.iso(-90), topic: "打包优化拍板", total_count: 3, entry_ids: ["e5", "e6", "e16"], unread: true },
      { root_id: "e7", latest_id: "e9", latest_role: "user", latest_at: E.iso(-380), topic: "暗色打磨", total_count: 3, entry_ids: ["e7", "e8", "e9"], unread: false },
      { root_id: "e10", latest_id: "e10", latest_role: "user", latest_at: E.iso(-350), topic: "后台压测1", total_count: 1, entry_ids: ["e10"], unread: false, active_workers: ["wk-1"] },
      { root_id: "e11", latest_id: "e11", latest_role: "user", latest_at: E.iso(-340), topic: "后台压测2", total_count: 1, entry_ids: ["e11"], unread: false, active_workers: ["wk-2"] },
      { root_id: "e12", latest_id: "e12", latest_role: "user", latest_at: E.iso(-330), topic: "后台压测3", total_count: 1, entry_ids: ["e12"], unread: false, active_workers: ["wk-3"] },
      { root_id: "e13", latest_id: "e14", latest_role: "collie", latest_at: E.iso(-300), topic: "版本短问", total_count: 2, entry_ids: ["e13", "e14"], unread: true },
    ],
    workers: [
      { name: "wk-1", kind: "codex", status: "working", pane_id: "p1", topic: "后台压测1", created_at: E.iso(-350) },
      { name: "wk-2", kind: "codex", status: "working", pane_id: "p2", topic: "后台压测2", created_at: E.iso(-340) },
      { name: "wk-3", kind: "codex", status: "working", pane_id: "p3", topic: "后台压测3", created_at: E.iso(-330) },
    ],
    pending: [],
    pinned: [],
  });
  E.P.renderCollieThreadsMenu();

  // A1) Notebook sort order: unread conclusions (e16, e15) > unread stub (e14) > 3 active workers (e10, e11, e12)!
  const rows = E.getEl("#collie-threads-list").querySelectorAll("button.th-pop-item");
  const order = rows.map((r) => r.getAttribute("data-th-pick"));
  const idxA = order.indexOf("e3");
  const idxDec = order.indexOf("e5");
  const idxStub = order.indexOf("e13");
  const idxW1 = order.indexOf("e10");
  assert.ok(idxA >= 0 && idxA < idxW1, "unread Topic A (e3) must float above running workers; order=" + JSON.stringify(order));
  assert.ok(idxDec >= 0 && idxDec < idxW1, "unread decision topic (e5) must float above running workers; order=" + JSON.stringify(order));
  assert.ok(idxStub >= 0 && idxStub < idxW1, "unread 2-msg stub (e13) must float above running workers; order=" + JSON.stringify(order));

  // B1) Cross-floor .mine-reply-jump unlocks from adjacent transitional ack e4 -> targets final conclusion e15, with 5px .mrj-dot while unread!
  const mineA = E.superThread.querySelector('.msg.user[data-id="e3"]').closest(".mine");
  const jumpA = mineA.querySelector("a.mine-reply-jump");
  assert.ok(jumpA, "uA (e3) must mount .mine-reply-jump despite adjacent transitional ack e4");
  assert.equal(jumpA.getAttribute("data-goto"), "e15", ".mine-reply-jump must point to latest final conclusion e15 (not transitional ack e4)");
  assert.equal(jumpA.classList.contains("is-unread"), true, "unread Topic A jump pill carries .is-unread");
  assert.ok(jumpA.querySelector(".mrj-dot"), "unread Topic A jump pill shows 5px monochrome .mrj-dot");

  // B2) Non-adjacent dereferenced async Collie reply e15 (preserving re.worker="wk-bundle") shows top 1-line light .re quote bar pointing to e3!
  const msgFinal = E.superThread.querySelector('.msg.assistant[data-id="e15"]');
  const reBar = msgFinal?.querySelector(".re[data-goto]");
  assert.ok(reBar, "non-adjacent dereferenced async Collie conclusion e15 must display top 1-line .re quote bar");
  assert.equal(reBar.getAttribute("data-goto"), "e3", "top 1-line .re quote bar must jump back to human prompt e3");
  assert.ok(reBar.textContent.includes("帮我排查首屏打包体积"), "top 1-line .re quote bar must show original human prompt text");

  // B3) Adjacent reply e4 right after e3 stays clean without redundant quote bar!
  const msgAdj = E.superThread.querySelector('.msg.assistant[data-id="e4"]');
  assert.equal(msgAdj?.querySelector('.re[data-goto="e3"]'), null, "adjacent reply e4 immediately after e3 must keep redundant quote bar hidden");

  // B4) Decision card e5 .inplace-reply updates from transitional ack e6 to late dereferenced final conclusion e16 (despite re.worker="wk-opt")!
  const decCard = E.superThread.querySelector('.msg.assistant[data-id="e5"]');
  const inPlaceReply = decCard?.querySelector("a.inplace-reply");
  assert.ok(inPlaceReply, "decision card e5 must render .inplace-reply");
  assert.equal(inPlaceReply.getAttribute("data-goto"), "e16", ".inplace-reply must update to final conclusion e16 (not freeze on transitional ack e6)");
  assert.ok(inPlaceReply.textContent.includes("节省 3.05 KiB"), ".inplace-reply must show final conclusion summary");

  // A2) Reading Topic A clears .mrj-dot in-place, POSTs scoped /api/chat/read without localStorage collie.topicRead, and sinks Topic A below active workers!
  E.readCalls.length = 0;
  E.P.openThreadDrawer("e3", "e15", "e15", { immediate: true });
  E.P.closeThreadDrawer({ immediate: true });
  E.P.renderSuper({ force: true });
  E.P.renderCollieThreadsMenu();

  const jumpAAfter = E.superThread.querySelector('.msg.user[data-id="e3"]').closest(".mine").querySelector("a.mine-reply-jump");
  assert.ok(jumpAAfter, ".mine-reply-jump stays available after reading");
  assert.equal(jumpAAfter.classList.contains("is-unread"), false, ".is-unread clears once Topic A is read");
  assert.equal(jumpAAfter.querySelector(".mrj-dot"), null, "5px .mrj-dot disappears once Topic A is read");
  assert.equal(E.ls.has("collie.topicRead"), false, "no legacy localStorage collie.topicRead written");
  assert.ok(E.readCalls.some((c) => c.entry_id === "e15" && Array.isArray(c.topic_keys) && c.topic_keys.includes("打包体积排查")), "scoped /api/chat/read POSTed for Topic A");

  const orderAfter = E.getEl("#collie-threads-list").querySelectorAll("button.th-pop-item").map((r) => r.getAttribute("data-th-pick"));
  assert.ok(orderAfter.indexOf("e3") > orderAfter.indexOf("e12"), "after reading, Topic A sinks below active workers; orderAfter=" + JSON.stringify(orderAfter));
}

console.log("PLAN_AB_FRONTEND_OK");
`

	out, err := runNodeScript(t, "", script, appJSPath, appCSSPath)
	if err != nil {
		t.Fatalf("Plan A+B frontend contracts failed: %v\n%s", err, string(out))
	}
	t.Log(string(out))
}
