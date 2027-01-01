package web

import (
	"os"
	"path/filepath"
	"testing"
)

// TestTopicReOptOrthogonalWebRuntime verifies end-to-end frontend behavior for
// `topic` / `re` / `resolve_opt` decoupling on assembled web.AppJS():
//  1. Inline comment & selection-quote inline comment send resolve_opt:false, do NOT
//     collapse pickedReplyOpts or trigger optimisticallyResolved, and keep --opt pending.
//  2. Ordinary quote (mode:"quote") sends resolve_opt:false, does NOT collapse pickedReplyOpts,
//     and keeps --opt pending (both with and without sup.pending).
//  3. Direct send in topic view sends topic only with re:"", no reply_to, resolve_opt:false,
//     and does NOT settle the topic's open --opt card.
//  4. Explicit "补充一句" (desktop inline !is-comment AND mobile mode:"supplement") sends
//     resolve_opt:true and optimistically settles pickedReplyOpts; option/delegate pick stays pick:true.
//  5. Topic switches clear mismatched replyTo (A->B, A->Main, Main->unrelated) while preserving
//     matching topic quotes (Main quoting B -> entering B); topic view send topic is never hijacked.
//  6. Suggest pill is still cleared cleanly by direct topic reply, main reply, and quote reply.
//  7. Historical settled cards (e.pick / sup.dismissed) keep rendering settled receipts with zero regression.
func TestTopicReOptOrthogonalWebRuntime(t *testing.T) {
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

function makeClassList(initial = []) {
  const s = new Set(initial);
  return {
    add: (...cs) => cs.forEach((c) => c && s.add(c)),
    remove: (...cs) => cs.forEach((c) => s.delete(c)),
    toggle: (c, f) => { const on = f === undefined ? !s.has(c) : !!f; if (on) s.add(c); else s.delete(c); return on; },
    contains: (c) => s.has(c),
    toArray: () => [...s],
  };
}

function makeEl(id = "", tag = "DIV") {
  const listeners = new Map();
  const attrs = new Map();
  const el = {
    id, tagName: tag, hidden: false, value: "", textContent: "", title: "", disabled: false,
    className: "", dataset: {}, children: [], childNodes: [], parentNode: null, isConnected: true,
    scrollTop: 0, scrollHeight: 800, clientHeight: 600, offsetHeight: 40,
    style: { setProperty() {}, removeProperty() {}, getPropertyValue: () => "" },
    classList: makeClassList(),
    _files: [],
    _qs: Object.create(null),
    setAttribute(k, v) { attrs.set(k, String(v)); if (k === "class") this.className = String(v); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    appendChild(c) { if (c) { c.parentNode = this; this.children.push(c); this.childNodes.push(c); } return c; },
    append(...cs) { for (const c of cs) if (c && typeof c === "object") this.appendChild(c); },
    prepend(...cs) { for (const c of cs.reverse()) if (c && typeof c === "object") this.insertBefore(c, this.children[0] || null); },
    replaceChildren(...cs) { this.children.length = 0; this.childNodes.length = 0; this.append(...cs); },
    insertBefore(c, ref) {
      if (!c) return c;
      c.parentNode = this;
      const idx = this.children.indexOf(ref);
      if (idx >= 0) { this.children.splice(idx, 0, c); this.childNodes.splice(idx, 0, c); }
      else { this.children.push(c); this.childNodes.push(c); }
      return c;
    },
    removeChild(c) {
      const idx = this.children.indexOf(c);
      if (idx >= 0) { this.children.splice(idx, 1); this.childNodes.splice(idx, 1); c.parentNode = null; }
      return c;
    },
    remove() { if (this.parentNode) this.parentNode.removeChild(this); },
    after() {},
    get parentElement() { return this.parentNode; },
    get firstElementChild() { return this.children[0] || null; },
    addEventListener(t, fn) { if (!listeners.has(t)) listeners.set(t, []); listeners.get(t).push(fn); },
    removeEventListener(t, fn) { const a = listeners.get(t); if (a) { const i = a.indexOf(fn); if (i >= 0) a.splice(i, 1); } },
    dispatchEvent(ev) {
      const e = { defaultPrevented: false, preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, target: el, ...ev };
      for (const fn of (listeners.get(e.type) || []).slice()) fn(e);
      return e;
    },
    querySelector(sel) {
      if (this._queryMap) return this._queryMap.has(sel) ? this._queryMap.get(sel) : null;
      if (this._qs[sel]) return this._qs[sel];
      for (const c of this.children) {
        if (sel === ".re-who" && c.className === "re-who") return c;
        if (sel === ".re-t" && c.className === "re-t") return c;
        if (sel === ".re-topic" && c.className === "re-topic") return c;
        if (sel === "button" && c.tagName === "BUTTON") return c;
        if (sel.startsWith(":scope > .msg-suggest-row") && c.className === "msg-suggest-row") return c;
        if (sel.startsWith(":scope > .msg-acts") && c.className === "msg-acts") return c;
        const deep = c.querySelector?.(sel);
        if (deep) return deep;
      }
      if (sel.startsWith(":scope > .msg-suggest-row") || sel.startsWith(":scope > .msg-acts") || sel.startsWith(".msg.assistant")) {
        return null;
      }
      return (this._qs[sel] = makeEl(this.id + " " + sel));
    },
    querySelectorAll(sel) {
      if (sel === ".msg-suggest-row") {
        const out = [];
        const walk = (n) => {
          for (const c of n.children || []) {
            if (c.className === "msg-suggest-row") out.push(c);
            walk(c);
          }
        };
        walk(this);
        return out;
      }
      return [];
    },
    closest() { return null; },
    contains() { return false; },
    focus() {}, blur() {}, click() { this.dispatchEvent({ type: "click" }); }, setSelectionRange() {}, scrollIntoView() {}, showModal() { this.open = true; }, close() { this.open = false; },
    getBoundingClientRect: () => ({ top: 100, bottom: 140, left: 0, right: 400, width: 400, height: 40 }),
    getAnimations: () => [],
  };
  return el;
}

const els = new Map();
const getEl = (id, tag = "DIV") => {
  const k = id.replace(/^#/, "");
  if (!els.has(k)) {
    const el = makeEl(k, tag);
    el.parentNode = makeEl(k + ":parent", "DIV");
    els.set(k, el);
  }
  return els.get(k);
};

const superScroller = makeEl("super-scroller", "DIV");
const superThread = getEl("super-thread", "DIV");
superScroller.appendChild(superThread);
const superComposer = getEl("super-composer", "FORM");
const superInput = getEl("super-input", "TEXTAREA");
superComposer.appendChild(superInput);
superComposer._qs["textarea"] = superInput;
for (const [fId, iId] of [["composer", "input"], ["x-composer", "x-input"], ["td-composer", "td-input"]]) {
  getEl(fId, "FORM")._qs["textarea"] = getEl(iId, "TEXTAREA");
}
const reDraft = getEl("re-draft", "DIV");
reDraft.hidden = true;
const reWho = makeEl("", "SPAN"); reWho.className = "re-who";
const reT = makeEl("", "SPAN"); reT.className = "re-t";
const reTopic = makeEl("", "SPAN"); reTopic.className = "re-topic";
const reCloseBtn = makeEl("", "BUTTON");
reDraft.appendChild(reWho); reDraft.appendChild(reT); reDraft.appendChild(reTopic); reDraft.appendChild(reCloseBtn);
const superJump = getEl("super-jump", "BUTTON");
const superWorking = getEl("super-working", "DIV");
const pendingWrap = getEl("pending-wrap", "DIV");
const pendingList = getEl("pending-list", "DIV");
const citeSuggest = getEl("cite-suggest", "DIV"); citeSuggest.hidden = true;
getEl("super-search", "DIV").hidden = true;
getEl("collie-menu", "DIV").hidden = true;
getEl("thread-drawer", "DIV").hidden = true;
getEl("file-view", "DIV").hidden = true;
getEl("login", "DIV").hidden = true;
const vCollie = getEl("v-collie", "SECTION");
const topicCrumb = getEl("topic-crumb", "DIV");
const tcTrack = getEl("tc-track", "DIV");

const docListeners = new Map();
const doc = {
  documentElement: makeEl("html", "HTML"),
  body: makeEl("body", "BODY"),
  activeElement: null,
  hidden: false,
  visibilityState: "visible",
  title: "Collie",
  hasFocus: () => true,
  getElementById: (id) => getEl(id),
  querySelector: (sel) => {
    if (!sel || sel === "dialog[open]") return null;
    if (sel === "#re-draft button") return reCloseBtn;
    if (sel.startsWith("#")) {
      const m = sel.match(/^#([\w-]+)(?:\s+(.+))?$/);
      if (m) {
        const base = getEl(m[1]);
        return m[2] ? base.querySelector(m[2]) : base;
      }
    }
    return getEl(sel);
  },
  querySelectorAll: () => [],
  addEventListener(t, fn) { if (!docListeners.has(t)) docListeners.set(t, []); docListeners.get(t).push(fn); },
  removeEventListener() {},
  createElement: (tag) => makeEl("", String(tag || "DIV").toUpperCase()),
  createDocumentFragment: () => makeEl("", "#FRAG"),
};

let narrowMatch = false;
const sayCalls = [];
let saySeq = 100;
let holdSayPromise = null;
let releaseHeldSay = null;

const storage = new Map();
const ctx = {
  console,
  setTimeout: (fn, ms) => { const t = setTimeout(fn, ms); t.unref?.(); return t; },
  clearTimeout,
  setInterval: (fn, ms) => { const t = setInterval(fn, ms); t.unref?.(); return t; },
  clearInterval, queueMicrotask,
  Promise, Map, Set, WeakMap, URL, URLSearchParams, Date, Math, JSON, Array, Object, Number, String, Boolean, RegExp, Error,
  Blob, Uint8Array, TextEncoder, atob, AbortController,
  crypto: { randomUUID: () => "ortho-uuid-" + (++saySeq) },
  CSS: { escape: (s) => String(s), supports: () => false },
  HTMLDialogElement: { prototype: {} },
  ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
  EventSource: Object.assign(function() { this.readyState = 1; this.addEventListener = () => {}; this.close = () => {}; }, { OPEN: 1, CLOSED: 2 }),
  Notification: class { static permission = "default"; static async requestPermission() { return "default"; } },
  getComputedStyle: () => ({ getPropertyValue: () => "" }),
  getSelection: () => ({ isCollapsed: true, toString: () => "" }),
  isSecureContext: true, innerWidth: 1440, innerHeight: 900,
  visualViewport: { height: 900, offsetTop: 0, addEventListener() {} },
  performance: { now: () => Date.now() },
  requestAnimationFrame: (fn) => { fn(Date.now()); return 1; },
  cancelAnimationFrame: () => {},
  document: doc,
  navigator: { userAgent: "node", platform: "Linux", language: "zh-CN", languages: ["zh-CN"] },
  location: { hash: "#/collie", href: "http://127.0.0.1/#/collie", origin: "http://127.0.0.1", pathname: "/", search: "" },
  history: { replaceState() {}, pushState() {} },
  localStorage: {
    getItem: (k) => (storage.has(k) ? storage.get(k) : null),
    setItem: (k, v) => storage.set(k, String(v)),
    removeItem: (k) => storage.delete(k),
  },
  sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  matchMedia: () => ({ get matches() { return narrowMatch; }, addEventListener() {}, removeEventListener() {} }),
  addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
  Event: class { constructor(t) { this.type = t; } },
  CustomEvent: class { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
  fetch: async (url, init = {}) => {
    const u = String(url);
    const body = init.body ? JSON.parse(init.body) : null;
    if (u === "/api/super/say") {
      sayCalls.push(body);
      if (holdSayPromise) await holdSayPromise;
      const eid = "e" + (++saySeq);
      return { ok: true, status: 200, headers: { get: () => "" }, text: async () => JSON.stringify({ entry: eid, trigger: "t" + saySeq }) };
    }
    return { ok: true, status: 200, headers: { get: () => "" }, text: async () => JSON.stringify({}) };
  },
};
ctx.window = ctx;
ctx.globalThis = ctx;
ctx.self = ctx;

vm.createContext(ctx);
vm.runInContext(i18nSrc, ctx, { filename: "i18n.js" });
vm.runInContext(cacheSrc, ctx, { filename: "cache.js" });

const marker = "  boot();\n})();";
const hook = [
  "  globalThis.__T = {",
  "    setView: (v) => { view = v; },",
  "    setSup: (s) => { sup = normSup(s); if (typeof _topicInfoCache !== 'undefined') _topicInfoCache = null; },",
  "    getSup: () => sup,",
  "    setReply,",
  "    getReplyTo: () => replyTo,",
  "    getActiveTopicSendContext,",
  "    enterTopicFilter,",
  "    exitTopicFilter,",
  "    submitInlineDecision,",
  "    handleQuickOptionClick,",
  "    setInlineCommentQuote,",
  "    pickedReplyOpts,",
  "    pendingSays,",
  "    optimisticallyResolved,",
  "    entryPendingNow,",
  "    resolveDecisionInfo,",
  "    replyOptsMarkup,",
  "    syncComposerSuggest,",
  "    getSuggestItems: () => sg.items,",
  "    clearTransient: () => { dismissedLocal.clear(); pickedReplyOpts.clear(); inlineDecisionDrafts.clear(); pendingSays.length = 0; openInlineDecisionId = null; sg.sup.clear(); sg.items = []; sg.last = null; sg.pend = ''; sg.autoRe = ''; },",
  "  };",
  "})();",
].join("\n");
assert.ok(appSrc.includes(marker), "boot marker present");
vm.runInContext(appSrc.replace(marker, hook), ctx, { filename: "web/app.js" });
const T = ctx.__T;

const flush = () => new Promise((r) => setImmediate(r));
const nowIso = "2027-01-01T09:00:00Z";

function seedFixture() {
  T.clearTransient();
  T.setView("collie");
  T.exitTopicFilter({ rerender: false, skipHash: true, immediate: true });
  T.setReply(null);
  sayCalls.length = 0;
  narrowMatch = false;
  superInput.value = "";
  superThread._queryMap = new Map();
  const entries = [
    { id: "e10", role: "user", thread: "chat:main", topic: "Topic A", text: "启动话题 A", at: "2027-01-01T08:00:00Z" },
    { id: "e11", role: "collie", thread: "chat:main", topic: "Topic A", text: "A 的确认卡：选哪套方案？", at: "2027-01-01T08:01:00Z", re: { entry: "e10" }, options: ["方案 1", "方案 2"] },
    { id: "e20", role: "user", thread: "chat:main", topic: "Topic B", text: "启动话题 B", at: "2027-01-01T08:02:00Z" },
    { id: "e21", role: "collie", thread: "chat:main", topic: "Topic B", text: "B 的状态同步完成", at: "2027-01-01T08:03:00Z", re: { entry: "e20" }, suggest: "继续跑 B 的回归" },
    { id: "e30", role: "collie", thread: "chat:main", text: "主对话无话题汇报", at: "2027-01-01T08:04:00Z", suggest: "查看主对话日志" },
  ];
  T.setSup({
    chat_revision: 1,
    router: { alive: true, status: "idle" },
    entries,
    pending: [
      { id: "e11", at: "2027-01-01T08:01:00Z", summary: "A 的确认卡：选哪套方案？", topic: "Topic A", options: ["方案 1", "方案 2"], kind: "opt" },
    ],
    topics: [
      { root_id: "e10", latest_id: "e11", latest_role: "collie", latest_at: "2027-01-01T08:01:00Z", topic: "Topic A", title: "Topic A", total_count: 2, entry_ids: ["e10", "e11"] },
      { root_id: "e20", latest_id: "e21", latest_role: "collie", latest_at: "2027-01-01T08:03:00Z", topic: "Topic B", title: "Topic B", total_count: 2, entry_ids: ["e20", "e21"] },
    ],
    threads: [],
    pinned: [],
    workers: [],
  });
}

(async () => {
  // ── (1) Desktop inline comment & selection-quote inline comment do NOT replace opt ──
  seedFixture();
  holdSayPromise = new Promise((r) => { releaseHeldSay = r; });
  const cmtForm = makeEl("", "FORM");
  cmtForm.classList.add("reply-inline", "is-comment");
  superThread._queryMap.set('form.reply-inline.is-comment[data-inline-box="e11"]', cmtForm);
  const cmtP = T.submitInlineDecision("e11", "先评论问一下方案 1 的成本", { isComment: true });
  await flush();
  assert.equal(T.pickedReplyOpts.has("e11"), false, "(1) inline comment must NOT optimistically collapse pickedReplyOpts");
  assert.equal(T.optimisticallyResolved("e11", T.getSup().entries), false, "(1) in-flight inline comment must NOT hide pending card");
  releaseHeldSay();
  holdSayPromise = null;
  await cmtP;
  assert.equal(sayCalls.length, 1);
  assert.equal(sayCalls[0].re, "e11");
  assert.equal(sayCalls[0].resolve_opt, false, "(1) inline comment must send resolve_opt: false");
  assert.equal(T.pickedReplyOpts.has("e11"), false, "(1) inline comment leaves pickedReplyOpts empty after resolve");

  // Selection-quote inline comment (prevQuote set) also forces resolve_opt: false
  sayCalls.length = 0;
  superThread._queryMap.clear();
  T.setInlineCommentQuote("e11", "选哪套方案");
  await T.submitInlineDecision("e11", "划词评论追问");
  assert.equal(sayCalls.length, 1);
  assert.equal(sayCalls[0].quote_text, "选哪套方案");
  assert.equal(sayCalls[0].resolve_opt, false, "(1b) selection-quote inline comment must send resolve_opt: false");
  assert.equal(T.pickedReplyOpts.has("e11"), false, "(1b) selection-quote inline comment must NOT touch pickedReplyOpts");

  // ── (2) Ordinary quote (mode:"quote") does NOT replace opt ──
  seedFixture();
  T.setReply(T.getSup().entries[1], { mode: "quote", focus: false });
  superInput.value = "普通引用问个问题";
  holdSayPromise = new Promise((r) => { releaseHeldSay = r; });
  superComposer.dispatchEvent({ type: "submit" });
  await flush();
  assert.equal(T.pickedReplyOpts.has("e11"), false, "(2) ordinary quote must NOT set pickedReplyOpts");
  assert.equal(T.optimisticallyResolved("e11", T.getSup().entries), false, "(2) in-flight ordinary quote must NOT hide pending card");
  releaseHeldSay();
  holdSayPromise = null;
  await flush();
  assert.equal(sayCalls.length, 1);
  assert.equal(sayCalls[0].re, "e11");
  assert.equal(sayCalls[0].resolve_opt, false, "(2) ordinary quote must send resolve_opt: false");
  // Even after the ordinary quote lands in sup.entries, card without pick remains pending in both live and legacy views
  const entriesWithQuote = [...T.getSup().entries, { id: "e105", role: "user", thread: "chat:main", text: "普通引用问个问题", re: { entry: "e11" }, at: nowIso }];
  assert.equal(T.entryPendingNow(entriesWithQuote, 1, "e11"), true, "(2) --opt card must stay pending after ordinary quote");
  const optHtmlOpen = T.replyOptsMarkup(entriesWithQuote[1], 1, entriesWithQuote, new Set(["e11"]));
  assert.ok(optHtmlOpen.includes('data-opt="方案 1"') && !optHtmlOpen.includes("reply-receipt"), "(2) --opt buttons stay open after ordinary quote");

  // ── (3) Direct send in topic view sends topic only (no implicit re, no reply_to, resolve_opt:false) ──
  seedFixture();
  T.enterTopicFilter("e10", "", "e11", { defaultBottom: true, immediate: true });
  const topicCtx = T.getActiveTopicSendContext();
  assert.equal(topicCtx.topic, "Topic A");
  assert.equal(topicCtx.re, null, "(3) getActiveTopicSendContext must NOT implicitly set re");
  assert.equal(topicCtx.replyTo, "", "(3) getActiveTopicSendContext must NOT implicitly set replyTo");
  superInput.value = "在 Topic A 里顺手发一条普通消息";
  superComposer.dispatchEvent({ type: "submit" });
  await flush();
  await flush();
  assert.equal(sayCalls.length, 1);
  assert.equal(sayCalls[0].topic, "Topic A", "(3) direct topic send attaches active topic");
  assert.equal(sayCalls[0].re, "", "(3) direct topic send leaves re empty");
  assert.equal(sayCalls[0].reply_to, undefined, "(3) direct topic send omits reply_to");
  assert.equal(sayCalls[0].resolve_opt, false, "(3) direct topic send sets resolve_opt: false");
  assert.equal(T.pickedReplyOpts.has("e11"), false, "(3) direct topic send must NOT collapse topic's --opt card");

  // ── (4) Explicit "补充一句" (desktop inline !is-comment & mobile supplement) sends resolve_opt:true ──
  seedFixture();
  await T.submitInlineDecision("e11", "桌面补充一句自定义方案", { isComment: false });
  assert.equal(sayCalls.length, 1);
  assert.equal(sayCalls[0].re, "e11");
  assert.equal(sayCalls[0].resolve_opt, true, "(4a) desktop supplement must send resolve_opt: true");
  assert.equal(T.pickedReplyOpts.get("e11")?.state, "custom", "(4a) desktop supplement optimistically settles pickedReplyOpts");

  seedFixture();
  narrowMatch = true;
  T.setReply(T.getSup().entries[1], { mode: "supplement", focus: false });
  superInput.value = "移动端补充一句自定义方案";
  superComposer.dispatchEvent({ type: "submit" });
  await flush();
  await flush();
  assert.equal(sayCalls.length, 1);
  assert.equal(sayCalls[0].re, "e11");
  assert.equal(sayCalls[0].resolve_opt, true, "(4b) mobile supplement must send resolve_opt: true");
  assert.equal(T.pickedReplyOpts.get("e11")?.state, "custom", "(4b) mobile supplement optimistically settles pickedReplyOpts");

  // Option button click & delegate chip keep independent pick:true path unchanged
  seedFixture();
  const grp = makeEl("g-e11", "DIV"); grp.dataset.entry = "e11"; grp.querySelectorAll = () => [];
  const optBtn = makeEl("b-e11", "BUTTON"); optBtn.dataset.opt = "方案 1";
  optBtn.closest = (s) => (s === ".reply-opt[data-opt]" ? optBtn : s === ".reply-opts[data-entry]" ? grp : null);
  await T.handleQuickOptionClick({ target: optBtn, preventDefault() {} });
  assert.equal(sayCalls.length, 1);
  assert.equal(sayCalls[0].pick, true, "(4c) option click keeps pick: true path");
  assert.equal(sayCalls[0].resolve_opt, undefined, "(4c) pick path does not mutate into resolve_opt");

  // ── (5) Topic switch clears mismatched replyTo, preserves matching topic quote, never hijacks topic ──
  seedFixture();
  // Main quoting Topic B entry -> entering Topic B preserves replyTo
  T.setReply(T.getSup().entries[3], { mode: "quote", focus: false });
  assert.equal(T.getReplyTo()?.topic, "Topic B");
  T.enterTopicFilter("e20", "", "e21", { defaultBottom: true, immediate: true });
  assert.equal(T.getReplyTo()?.entry, "e21", "(5a) Main quoting B -> entering B must preserve replyTo");

  // Topic B -> Topic A clears replyTo
  T.enterTopicFilter("e10", "", "e11", { defaultBottom: true, immediate: true });
  assert.equal(T.getReplyTo(), null, "(5b) switching Topic B -> Topic A must clear mismatched replyTo");

  // Topic A quoting A -> exit to Main clears replyTo
  T.setReply(T.getSup().entries[1], { mode: "quote", focus: false });
  assert.equal(T.getReplyTo()?.topic, "Topic A");
  T.exitTopicFilter({ immediate: true });
  assert.equal(T.getReplyTo(), null, "(5c) exiting Topic A -> Main must clear replyTo");

  // Main quoting untitled message -> entering Topic B clears replyTo
  T.setReply(T.getSup().entries[4], { mode: "quote", focus: false });
  assert.equal(T.getReplyTo()?.entry, "e30");
  T.enterTopicFilter("e20", "", "e21", { defaultBottom: true, immediate: true });
  assert.equal(T.getReplyTo(), null, "(5d) Main quoting untitled -> entering Topic B must clear replyTo");

  // Main quoting Topic A -> entering Topic B clears replyTo
  T.exitTopicFilter({ immediate: true });
  T.setReply(T.getSup().entries[1], { mode: "quote", focus: false });
  T.enterTopicFilter("e20", "", "e21", { defaultBottom: true, immediate: true });
  assert.equal(T.getReplyTo(), null, "(5e) Main quoting Topic A -> entering Topic B must clear replyTo");

  // Defensive: even if replyTo is forced to a stale other topic inside Topic B, submit never hijacks topic
  T.setReply(T.getSup().entries[1], { mode: "quote", topic: "Topic A", focus: false });
  sayCalls.length = 0;
  superInput.value = "在 B 里发消息不能被旧引用劫持话题";
  superComposer.dispatchEvent({ type: "submit" });
  await flush();
  await flush();
  assert.equal(sayCalls.length, 1);
  assert.equal(sayCalls[0].topic, "Topic B", "(5f) topic view send must use active topic B, never hijacked by stale quote topic A");

  // ── (6) Suggest pill clearing zero regression (topic direct send, main send, ordinary quote) ──
  seedFixture();
  const msgE21 = makeEl("msg-e21", "DIV");
  const msgE30 = makeEl("msg-e30", "DIV");
  superThread._queryMap.set('.msg.assistant[data-id="e21"]', msgE21);
  superThread._queryMap.set('.msg.assistant[data-id="e30"]', msgE30);
  T.enterTopicFilter("e20", "", "e21", { defaultBottom: true, immediate: true });
  const topicBEntries = T.getSup().entries.filter((e) => e.topic === "Topic B");
  T.syncComposerSuggest({ entries: topicBEntries, knownEntries: T.getSup().entries, activeTopicTh: { hasNewer: false }, onbActiveNow: false });
  assert.equal(T.getSuggestItems().length, 1, "(6a) Topic B suggest present before reply");
  assert.equal(T.getSuggestItems()[0].entryId, "e21");

  // Direct topic reply (topic-only, no re) clears Topic B suggest
  const afterTopicReply = [...T.getSup().entries, { id: "e120", role: "user", thread: "chat:main", topic: "Topic B", text: "继续跑 B 的回归", at: nowIso }];
  T.syncComposerSuggest({ entries: afterTopicReply.filter((e) => e.topic === "Topic B"), knownEntries: afterTopicReply, activeTopicTh: { hasNewer: false }, onbActiveNow: false });
  assert.equal(T.getSuggestItems().length, 0, "(6b) direct topic reply without re clears Topic B suggest");

  // Main view untitled suggest cleared by plain user reply
  T.exitTopicFilter({ immediate: true });
  T.syncComposerSuggest({ entries: T.getSup().entries, knownEntries: T.getSup().entries, activeTopicTh: null, onbActiveNow: false });
  assert.ok(T.getSuggestItems().some((x) => x.entryId === "e30"), "(6c) Main suggest e30 visible before reply");
  const afterMainReply = [...T.getSup().entries, { id: "e121", role: "user", thread: "chat:main", text: "查看主对话日志", at: nowIso }];
  T.syncComposerSuggest({ entries: afterMainReply, knownEntries: afterMainReply, activeTopicTh: null, onbActiveNow: false });
  assert.equal(T.getSuggestItems().some((x) => x.entryId === "e30"), false, "(6d) Main reply clears untitled suggest e30");

  // Ordinary quote reply clears quoted entry's suggest
  const afterQuoteSuggest = [...T.getSup().entries, { id: "e122", role: "user", thread: "chat:main", text: "补充看下 B", re: { entry: "e21" }, at: nowIso }];
  T.syncComposerSuggest({ entries: afterQuoteSuggest, knownEntries: afterQuoteSuggest, activeTopicTh: null, onbActiveNow: false });
  assert.equal(T.getSuggestItems().some((x) => x.entryId === "e21"), false, "(6e) ordinary quote reply clears quoted suggest e21");

  // ── (7) Historical settled e.pick / sup.dismissed zero regression ──
  seedFixture();
  const settledEntries = [
    { id: "e40", role: "collie", thread: "chat:main", text: "历史已选", at: nowIso, options: ["A", "B"], pick: { state: "picked", text: "A", at: nowIso } },
    { id: "e41", role: "collie", thread: "chat:main", text: "历史自定义", at: nowIso, options: ["A", "B"], pick: { state: "custom", text: "按自定义走", at: nowIso } },
    { id: "e42", role: "collie", thread: "chat:main", text: "历史已划掉", at: nowIso, options: ["A", "B"] },
  ];
  T.setSup({ chat_revision: 2, router: { alive: true, status: "idle" }, entries: settledEntries, dismissed: { e42: true }, pending: [], topics: [], threads: [], pinned: [], workers: [] });
  assert.equal(T.entryPendingNow(settledEntries, 0, "e40"), false);
  assert.equal(T.entryPendingNow(settledEntries, 1, "e41"), false);
  assert.equal(T.entryPendingNow(settledEntries, 2, "e42"), false);
  assert.equal(T.resolveDecisionInfo(settledEntries[0], 0, settledEntries)?.state, "picked");
  assert.equal(T.resolveDecisionInfo(settledEntries[1], 1, settledEntries)?.state, "custom");
  assert.equal(T.resolveDecisionInfo(settledEntries[2], 2, settledEntries)?.state, "dismissed");

  console.log("ALL TOPIC/RE/RESOLVE_OPT WEB TESTS PASSED");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`

	out, err := runNodeScript(t, ".", script, appJSPath)
	if err != nil {
		t.Fatalf("topic/re/resolve_opt web runtime test failed: %v\n%s", err, string(out))
	}
}

// TestPrefsNotifyChannelsReadsBuiltinIntegrations verifies that Settings -> Notify
// ("飞书 / Webhook 通知渠道") reads enabled+configured non-error built-in IM channels
// (feishu / telegram / wechat) via cached or on-demand /api/super/integrations and
// includes them in computePrefsSig() alongside notify_lark & notify_webhook.
func TestPrefsNotifyChannelsReadsBuiltinIntegrations(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	appJSPath := filepath.Join(tmpDir, "app.js")
	panelsJSPath := filepath.Join(tmpDir, "app-panels.js")
	if err := os.WriteFile(appJSPath, AppJS(), 0o600); err != nil {
		t.Fatalf("write app.js: %v", err)
	}
	if err := os.WriteFile(panelsJSPath, AppPanelsJS(), 0o600); err != nil {
		t.Fatalf("write app-panels.js: %v", err)
	}

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const appSrc = fs.readFileSync(process.argv[1], "utf8");
const panelsSrc = fs.readFileSync(process.argv[2], "utf8");
const i18nSrc = fs.readFileSync(path.join(process.cwd(), "i18n.js"), "utf8");
const cacheSrc = fs.readFileSync(path.join(process.cwd(), "cache.js"), "utf8");

function makeEl(id = "", tag = "DIV") {
  const s = new Set();
  const attrs = new Map();
  const qs = Object.create(null);
  return {
    id, tagName: tag, hidden: false, value: "", innerHTML: "", textContent: "", title: "", disabled: false,
    dataset: {}, children: [], childNodes: [], parentNode: null, scrollTop: 0,
    style: { setProperty() {}, removeProperty() {}, getPropertyValue: () => "" },
    classList: {
      add: (...cs) => cs.forEach((c) => c && s.add(c)),
      remove: (...cs) => cs.forEach((c) => s.delete(c)),
      toggle: (c, f) => { const on = f === undefined ? !s.has(c) : !!f; if (on) s.add(c); else s.delete(c); return on; },
      contains: (c) => s.has(c),
    },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    appendChild(c) { if (c) { c.parentNode = this; this.children.push(c); } return c; },
    append(...cs) { for (const c of cs) if (c && typeof c === "object") this.appendChild(c); },
    prepend(...cs) { for (const c of cs.reverse()) if (c && typeof c === "object") { c.parentNode = this; this.children.unshift(c); } },
    insertBefore(c, ref) {
      if (!c) return c;
      c.parentNode = this;
      const idx = this.children.indexOf(ref);
      if (idx >= 0) this.children.splice(idx, 0, c);
      else this.children.push(c);
      return c;
    },
    removeChild(c) { const idx = this.children.indexOf(c); if (idx >= 0) { this.children.splice(idx, 1); c.parentNode = null; } return c; },
    replaceChildren(...cs) { this.children.length = 0; this.append(...cs); },
    after() {}, remove() {},
    addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
    querySelector(sel) { return qs[sel] || (qs[sel] = makeEl(this.id + " " + sel)); },
    querySelectorAll: () => [],
    closest: () => null, contains: () => false,
    focus() {}, blur() {}, scrollIntoView() {}, showModal() {}, close() {},
    getBoundingClientRect: () => ({ top: 0, bottom: 40, left: 0, right: 300, width: 300, height: 40 }),
    getAnimations: () => [],
  };
}

const els = new Map();
const getEl = (id, tag = "DIV") => {
  const k = id.replace(/^#/, "");
  if (!els.has(k)) {
    const el = makeEl(k, tag);
    el.parentNode = makeEl(k + ":parent", "DIV");
    els.set(k, el);
  }
  return els.get(k);
};
const prefsBody = getEl("prefs-body", "DIV");

const doc = {
  documentElement: makeEl("html", "HTML"),
  body: makeEl("body", "BODY"),
  hidden: false,
  visibilityState: "visible",
  title: "Collie",
  hasFocus: () => true,
  getElementById: (id) => getEl(id),
  querySelector: (sel) => {
    if (!sel || sel === "dialog[open]") return null;
    if (sel.startsWith("#")) return getEl(sel.slice(1).split(/\s+/)[0]);
    return getEl(sel);
  },
  querySelectorAll: () => [],
  addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
  createElement: (tag) => makeEl("", String(tag || "DIV").toUpperCase()),
  createDocumentFragment: () => makeEl("", "#FRAG"),
};

let intFetchCount = 0;
let nextSettingsResp = { settings: { notify_level: "quiet", notify_lark: false, notify_webhook: "" } };
let nextIntResp = {
  integrations: [
    { kind: "feishu", name: "飞书", enabled: true, configured: true, health: { state: "connected" } },
    { kind: "github", name: "GitHub", enabled: true, configured: true, health: { state: "connected" } },
  ],
  notify: { notify_lark: false, notify_webhook: "" },
  policy: {},
};

const storage = new Map();
const ctx = {
  console,
  setTimeout: (fn, ms) => { const t = setTimeout(fn, ms); t.unref?.(); return t; },
  clearTimeout,
  setInterval: (fn, ms) => { const t = setInterval(fn, ms); t.unref?.(); return t; },
  clearInterval, queueMicrotask,
  Promise, Map, Set, WeakMap, URL, URLSearchParams, Date, Math, JSON, Array, Object, Number, String, Boolean, RegExp, Error,
  Blob, Uint8Array, TextEncoder, atob, AbortController,
  crypto: { randomUUID: () => "ortho-uuid-" + (++saySeq) },
  CSS: { escape: (s) => String(s), supports: () => false },
  HTMLDialogElement: { prototype: {} },
  ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
  MutationObserver: class { observe() {} disconnect() {} },
  IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} },
  EventSource: Object.assign(function() { this.readyState = 1; this.addEventListener = () => {}; this.close = () => {}; }, { OPEN: 1, CLOSED: 2 }),
  Notification: class { static permission = "default"; static async requestPermission() { return "default"; } },
  getComputedStyle: () => ({ getPropertyValue: () => "" }),
  getSelection: () => ({ isCollapsed: true, toString: () => "" }),
  isSecureContext: true, innerWidth: 1440, innerHeight: 900,
  visualViewport: { height: 900, offsetTop: 0, addEventListener() {} },
  performance: { now: () => Date.now() },
  requestAnimationFrame: (fn) => { fn(Date.now()); return 1; },
  cancelAnimationFrame: () => {},
  document: doc,
  navigator: { userAgent: "node", platform: "Linux", language: "zh-CN", languages: ["zh-CN"] },
  location: { hash: "#/prefs", href: "http://127.0.0.1/#/prefs", origin: "http://127.0.0.1", pathname: "/", search: "" },
  history: { replaceState() {}, pushState() {} },
  localStorage: {
    getItem: (k) => (storage.has(k) ? storage.get(k) : null),
    setItem: (k, v) => storage.set(k, String(v)),
    removeItem: (k) => storage.delete(k),
  },
  sessionStorage: { getItem: () => null, setItem() {}, removeItem() {} },
  matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
  addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
  Event: class { constructor(t) { this.type = t; } },
  CustomEvent: class { constructor(t, o) { this.type = t; this.detail = o?.detail; } },
  fetch: async (url) => {
    const u = String(url);
    if (u.startsWith("/api/super/settings")) {
      return { ok: true, status: 200, headers: { get: () => "" }, text: async () => JSON.stringify(nextSettingsResp) };
    }
    if (u.startsWith("/api/super/integrations")) {
      intFetchCount++;
      return { ok: true, status: 200, headers: { get: () => "" }, text: async () => JSON.stringify(nextIntResp) };
    }
    if (u.startsWith("/api/super/agent-plugins")) {
      return { ok: true, status: 200, headers: { get: () => "" }, text: async () => JSON.stringify({ plugins: [] }) };
    }
    if (u.startsWith("/api/super/ui-prefs")) {
      return { ok: true, status: 200, headers: { get: () => "" }, text: async () => JSON.stringify({ ui_prefs: {} }) };
    }
    return { ok: true, status: 200, headers: { get: () => "" }, text: async () => JSON.stringify({}) };
  },
};
ctx.window = ctx;
ctx.globalThis = ctx;
ctx.self = ctx;

vm.createContext(ctx);
vm.runInContext(i18nSrc, ctx, { filename: "i18n.js" });
vm.runInContext(cacheSrc, ctx, { filename: "cache.js" });

const marker = "  boot();\n})();";
const hook = [
  "  globalThis.__P = {",
  "    setView: (v) => { view = v; },",
  "    setPrefsTab: (t) => { prefsTab = t; },",
  "    getAutoCache: () => autoCache,",
  "    setIntPayload: (d) => { intPayload = d; },",
  "    clearEtags: () => { apiEtags.clear(); },",
  "    mount: () => mountAppPanelsIfRegistered(),",
  "  };",
  "})();",
].join("\n");
assert.ok(appSrc.includes(marker));
vm.runInContext(appSrc.replace(marker, hook), ctx, { filename: "web/app.js" });
vm.runInContext(panelsSrc, ctx, { filename: "web/app-panels.js" });

const P = ctx.__P;
const panels = P.mount();
assert.ok(panels && typeof panels.openPrefs === "function", "app-panels must register openPrefs");

const flush = async () => {
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
};

(async () => {
  // (a) Cold cache: notify_lark=false & notify_webhook="", built-in Feishu connected -> openPrefs fetches & renders "已启用：飞书"
  P.setView("prefs");
  P.setPrefsTab("notify");
  P.getAutoCache().integrations = null;
  P.setIntPayload(null);
  intFetchCount = 0;
  panels.openPrefs();
  await flush();
  assert.equal(intFetchCount, 1, "(a) cold openPrefs must fetch /api/super/integrations once");
  assert.ok(prefsBody.innerHTML.includes("已启用：飞书"), "(a) connected built-in Feishu must show 已启用：飞书, got: " + prefsBody.innerHTML);
  assert.equal(prefsBody.innerHTML.includes("暂未配置外部推送渠道"), false, "(a) must NOT falsely show 暂未配置外部推送渠道");
  assert.equal(prefsBody.innerHTML.includes("GitHub"), false, "(a) non-IM integration GitHub must NOT appear in notify channels");

  // (b) Warm cache reuse: feishu + telegram + wechat + notify_lark + notify_webhook
  const sigBeforeMulti = panels.computePrefsSig();
  intFetchCount = 0;
  nextSettingsResp = { settings: { notify_level: "quiet", notify_lark: true, notify_webhook: "https://example.com/hook" } };
  const multiInt = {
    integrations: [
      { kind: "feishu", name: "飞书", enabled: true, configured: true, health: { state: "connected" } },
      { kind: "telegram", name: "Telegram", enabled: true, configured: true, health: { state: "connected" } },
      { kind: "wechat", name: "微信", enabled: true, configured: true, health: { state: "connecting" } },
      { kind: "github", name: "GitHub", enabled: true, configured: true, health: { state: "connected" } },
    ],
    policy: {},
  };
  P.setIntPayload(multiInt);
  P.getAutoCache().integrations = { intData: multiInt };
  P.getAutoCache().settings = { data: nextSettingsResp };
  const sigAfterMulti = panels.computePrefsSig();
  assert.notEqual(sigAfterMulti, sigBeforeMulti, "(b) computePrefsSig must change when active IM channels change");
  panels.openPrefs();
  await flush();
  assert.equal(intFetchCount, 0, "(b) warm cache must be reused without extra /api/super/integrations fetch");
  assert.ok(prefsBody.innerHTML.includes("已启用：飞书 · Telegram · 微信 · lark-cli · Webhook"), "(b) must list all active built-in IM + lark-cli + Webhook");

  // (c) Error / disabled / unconfigured built-in IM channels are excluded
  const badInt = {
    integrations: [
      { kind: "feishu", name: "飞书", enabled: true, configured: true, health: { state: "error", last_error: "auth failed" } },
      { kind: "telegram", name: "Telegram", enabled: false, configured: true, health: { state: "disabled" } },
      { kind: "wechat", name: "微信", enabled: true, configured: false, health: { state: "unconfigured" } },
    ],
    policy: {},
  };
  nextSettingsResp = { settings: { notify_level: "quiet", notify_lark: false, notify_webhook: "" } };
  P.setIntPayload(badInt);
  P.getAutoCache().integrations = { intData: badInt };
  P.getAutoCache().settings = { data: nextSettingsResp };
  const sigAfterBad = panels.computePrefsSig();
  assert.notEqual(sigAfterBad, sigAfterMulti, "(c) computePrefsSig must invalidate when Feishu transitions to error");
  panels.renderPrefs();
  assert.ok(prefsBody.innerHTML.includes("暂未配置外部推送渠道"), "(c) error/disabled/unconfigured channels must fall back to 暂未配置外部推送渠道");

  // (d) Policy disabled_integrations excludes disabled built-in channel
  const polInt = {
    integrations: [
      { kind: "feishu", name: "飞书", enabled: true, configured: true, health: { state: "connected" } },
    ],
    policy: { disabled_integrations: ["feishu"] },
  };
  P.setIntPayload(polInt);
  P.getAutoCache().integrations = { intData: polInt };
  panels.renderPrefs();
  assert.ok(prefsBody.innerHTML.includes("暂未配置外部推送渠道"), "(d) policy-disabled Feishu must not show as active");

  console.log("ALL PREFS NOTIFY CHANNEL TESTS PASSED");
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
`

	out, err := runNodeScript(t, ".", script, appJSPath, panelsJSPath)
	if err != nil {
		t.Fatalf("prefs notify channels test failed: %v\n%s", err, string(out))
	}
}
