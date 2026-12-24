package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSidebarWorkingSlimAndTopicLinkage(t *testing.T) {
	t.Parallel()

	// 1) Static CSS & docs/demo parity contracts.
	webCSS := string(AppCSS())
	demoCSSBytes, err := os.ReadFile(filepath.Join("..", "docs", "demo", "app.css"))
	if err != nil {
		t.Fatalf("read docs/demo/app.css: %v", err)
	}
	demoCSS := string(demoCSSBytes)
	for _, pair := range [][2]string{{"web/app.css", webCSS}, {"docs/demo/app.css", demoCSS}} {
		label, css := pair[0], pair[1]
		for _, want := range []string{
			"#live-list .item.is-slim { align-items: center; min-height: 32px; padding-block: 5px; }",
			"#live-list .item .item-age { font-family: var(--mono); }",
			"#live-list .item.is-topic-match:not(.is-blocked, .is-error)",
			"color-mix(in oklab, var(--topic-dot, var(--topic-dot-0)) var(--topic-pill-mix, 7.5%), transparent)",
			"width: 2px; border-radius: 999px; background: var(--topic-dot, var(--topic-dot-0));",
			"#live-list.has-topic-focus .item:not(.is-topic-match) { opacity: .58; }",
			"#live-list.has-topic-focus .item:not(.is-topic-match):is(:hover, :focus-visible, .active) { opacity: 1; }",
			"#live-list .more-row::after",
			"#live-list .item.is-slim { min-height: 40px; padding-block: 7px; }",
			"#live-list .item.is-topic-match:not(.is-blocked, .is-error)::before { background: Highlight; }",
		} {
			if !strings.Contains(css, want) {
				t.Fatalf("%s missing required CSS contract %q", label, want)
			}
		}
	}

	// 2) Runtime VM behavioral contracts across web/app.js and docs/demo/app.js.
	tmpDir := t.TempDir()
	appJSPath := filepath.Join(tmpDir, "app.js")
	if err := os.WriteFile(appJSPath, AppJS(), 0o600); err != nil {
		t.Fatalf("write app.js: %v", err)
	}
	demoJSPath := filepath.Join("..", "docs", "demo", "app.js")

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const i18nSrc = fs.readFileSync(path.join(process.cwd(), "i18n.js"), "utf8");
const marker = "  boot();\n})();";

function makeClassList() {
  const set = new Set();
  return {
    add(...cs) { for (const c of cs) if (c) set.add(c); },
    remove(...cs) { for (const c of cs) set.delete(c); },
    toggle(c, f) { const on = f === undefined ? !set.has(c) : !!f; if (on) set.add(c); else set.delete(c); return on; },
    contains(c) { return set.has(c); },
    toString() { return Array.from(set).join(" "); },
  };
}

function makeEl(id, tagName = "DIV") {
  const listeners = new Map();
  const attrs = new Map();
  const styleProps = new Map();
  let _className = "";
  const cl = makeClassList();
  const el = {
    id, tagName, value: "", textContent: "", innerHTML: "",
    hidden: false, open: true, disabled: false, title: "",
    dataset: {}, classList: cl, children: [],
    scrollTop: 0, scrollHeight: 400, clientHeight: 400, clientWidth: 320,
    offsetWidth: 320, offsetHeight: 40, offsetParent: {}, isConnected: true,
    _qs: {}, _qsa: {}, _styleProps: styleProps,
    style: {
      setProperty(k, v) { styleProps.set(k, String(v)); },
      getPropertyValue(k) { return styleProps.get(k) || ""; },
      removeProperty(k) { styleProps.delete(k); },
    },
    get className() { return _className || cl.toString(); },
    set className(v) {
      _className = String(v || "");
      for (const c of cl.toString().split(/\s+/)) if (c) cl.remove(c);
      for (const c of _className.split(/\s+/)) if (c) cl.add(c);
    },
    addEventListener(type, fn) { if (!listeners.has(type)) listeners.set(type, []); listeners.get(type).push(fn); },
    removeEventListener(type, fn) { const l = listeners.get(type); if (!l) return; const i = l.indexOf(fn); if (i >= 0) l.splice(i, 1); },
    dispatch(type, ev = {}) {
      const e = { type, target: el, currentTarget: el, defaultPrevented: false,
        preventDefault() { this.defaultPrevented = true; }, stopPropagation() {}, composedPath() { return [el]; }, ...ev };
      for (const fn of (listeners.get(type) || []).slice()) fn(e);
      return e;
    },
    querySelector(sel) {
      if (Object.prototype.hasOwnProperty.call(el._qs, sel)) return el._qs[sel];
      const c = makeEl(id + ":" + sel); el._qs[sel] = c; return c;
    },
    querySelectorAll(sel) { return el._qsa[sel] || []; },
    setAttribute(k, v) { attrs.set(k, String(v)); },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : ""; },
    removeAttribute(k) { attrs.delete(k); },
    hasAttribute(k) { return attrs.has(k); },
    closest() { return null; },
    contains() { return false; },
    matches() { return false; },
    append() {}, remove() {}, after() {}, focus() {}, click() {}, scrollIntoView() {},
    getBoundingClientRect() { return { top: 0, bottom: 32, left: 0, right: 260, width: 260, height: 32 }; },
  };
  return el;
}

function runSuite(label, srcPath) {
  const appSrc = fs.readFileSync(srcPath, "utf8");
  assert.ok(appSrc.includes(marker), label + ": missing boot tail marker");

  const storage = new Map();
  const bySel = new Map();
  const getEl = (sel) => {
    if (!bySel.has(sel)) {
      const el = makeEl(sel);
      el.parentElement = makeEl(sel + ":parent");
      bySel.set(sel, el);
    }
    return bySel.get(sel);
  };
  const doc = {
    documentElement: makeEl("html", "HTML"),
    body: makeEl("body", "BODY"),
    hidden: false, hasFocus() { return true; },
    createElement(tag) { return makeEl(tag, tag.toUpperCase()); },
    getElementById(id) { return getEl("#" + id); },
    querySelector(sel) { return sel === "dialog[open]" ? null : getEl(sel); },
    querySelectorAll() { return []; },
    addEventListener() {}, removeEventListener() {},
  };
  const ctx = {
    console, document: doc, window: null, globalThis: null,
    location: { hash: "#/collie", search: "", pathname: "/", origin: "http://127.0.0.1:18080", href: "http://127.0.0.1:18080/#/collie" },
    history: { state: {}, replaceState() {}, pushState() {}, back() {} },
    navigator: { userAgent: "NodeTest", platform: "Linux", language: "zh-CN", languages: ["zh-CN", "zh"] },
    localStorage: {
      getItem(k) { return storage.has(k) ? storage.get(k) : null; },
      setItem(k, v) { storage.set(k, String(v)); },
      removeItem(k) { storage.delete(k); },
    },
    matchMedia() { return { matches: false, addEventListener() {}, addListener() {}, removeEventListener() {} }; },
    MutationObserver: class { observe() {} disconnect() {} },
    ResizeObserver: class { observe() {} disconnect() {} },
    IntersectionObserver: class { observe() {} disconnect() {} },
    EventSource: class { addEventListener() {} close() {} },
    Notification: class { static permission = "default"; },
    isSecureContext: true, innerWidth: 1440, innerHeight: 900,
    CSS: { escape(s) { return String(s); }, supports() { return true; } },
    URL, URLSearchParams, Blob, Uint8Array, TextEncoder, atob, AbortController,
    crypto: { randomUUID() { return "slim-test-uuid"; } },
    performance: { now() { return 1000; } },
    requestAnimationFrame(fn) { try { fn(1000); } catch {} return 0; },
    cancelAnimationFrame() {},
    setTimeout() { return 0; }, clearTimeout() {},
    setInterval() { return 0; }, clearInterval() {},
    queueMicrotask,
    addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
    Event, CustomEvent,
    HTMLDialogElement: { prototype: {} },
    getComputedStyle() { return { getPropertyValue() { return ""; } }; },
    getSelection() { return { isCollapsed: true, toString() { return ""; } }; },
    fetch: async () => ({ ok: true, status: 200, headers: { get() { return ""; } }, json: async () => ({ ok: true }) }),
  };
  ctx.window = ctx;
  ctx.globalThis = ctx;

  vm.runInNewContext(i18nSrc, ctx, { filename: "web/i18n.js" });
  const expose = [
    "  globalThis.__slim = {",
    "    setState: (s) => { state = s; },",
    "    setSup: (s) => { sup = normSup(s); },",
    "    setExt: (e) => { ext = e || []; },",
    "    setHist: (h) => { hist = h || []; },",
    "    setView: (v) => { view = v; },",
    "    renderSide, renderSessions, itemSpec, patchSidebarItemInPlace,",
    "    enterTopicFilter, exitTopicFilter, syncSideActive, getActiveTopicStageMeta,",
    "  };",
    "})();",
  ].join("\n");
  vm.runInNewContext(appSrc.replace(marker, expose), ctx, { filename: label });
  const T = ctx.__slim;
  const I = ctx.CollieI18n;

  const baseNow = Date.now();
  const agoMin = (m) => new Date(baseNow - m * 60000).toISOString();
  const oneMachine = [{ id: "", name: "workstation", local: true, online: true }];

  const hrefIds = (html) => [...String(html || "").matchAll(/href="#\/[pxh]\/([^"]+)"/g)].map((m) => decodeURIComponent(m[1]));
  const rowOf = (html, pane) => {
    const enc = encodeURIComponent(pane);
    const re = new RegExp("<li[^>]*>(?:(?!</li>)[\\s\\S])*" + enc + "(?:(?!</li>)[\\s\\S])*</li>");
    return String(html || "").match(re)?.[0] || "";
  };
  const rowClasses = (row) => ((String(row || "").match(/<a class="([^"]*)"/) || [])[1] || "").split(/\s+/).filter(Boolean);

  // Build 11 concurrent sessions:
  // - 1 blocked (pinned top, amber 2nd line)
  // - 2 with structured progress (todo object & progress string -> 2nd line)
  // - 1 queued waiting for concurrency slot (backend note format -> 2nd line)
  // - 2 belonging to Topic Alpha: one near top (w-topic-head at index 1) and one in the tail beyond cap 8 (w-topic-tail at index 9)
  // - 1 belonging to Topic Beta (w-beta at index 3)
  // - remaining healthy plain running sessions (single-line .is-slim)
  const agents = [
    { pane_id: "p-blk:1", name: "wk-blocked", label: "上线配置复核", kind: "claude", status: "blocked", is_agent: true, cwd: "/tmp/app", created_at: agoMin(25) },
    { pane_id: "p-01:1", name: "wk-prog-1", label: "索引基准测试", kind: "codex", status: "working", is_agent: true, cwd: "/tmp/app", created_at: agoMin(1), todo: { done: 1, total: 4, step: 2, current: "校验慢查询" } },
    { pane_id: "p-02:1", name: "wk-alpha-head", label: "暗色主题对比度", kind: "claude", status: "working", is_agent: true, cwd: "/tmp/web", created_at: agoMin(2), topic: "前端体验优化" },
    { pane_id: "p-03:1", name: "wk-prog-2", label: "打包体积回归", kind: "codex", status: "working", is_agent: true, cwd: "/tmp/web", created_at: agoMin(3), todo: { done: 2, total: 3, step: 3, current: "核对 gzip 上限" } },
    { pane_id: "p-04:1", name: "wk-beta-1", label: "日志轮转排查", kind: "codex", status: "working", is_agent: true, cwd: "/tmp/srv", created_at: agoMin(4), topic: "服务端稳定性" },
    { pane_id: "p-05:1", name: "wk-queue", label: "候槽构建任务", kind: "codex", status: "starting", is_agent: true, cwd: "/tmp/app", created_at: agoMin(5) },
    { pane_id: "p-06:1", name: "wk-plain-1", label: "文档示例校对", kind: "claude", status: "working", is_agent: true, cwd: "/tmp/docs", created_at: agoMin(6) },
    { pane_id: "p-07:1", name: "wk-plain-2", label: "静态规则巡检", kind: "codex", status: "working", is_agent: true, cwd: "/tmp/app", created_at: agoMin(7) },
    { pane_id: "p-08:1", name: "wk-plain-3", label: "依赖版本清理", kind: "claude", status: "working", is_agent: true, cwd: "/tmp/app", created_at: agoMin(8) },
    { pane_id: "p-09:1", name: "wk-plain-4", label: "缓存命中分析", kind: "codex", status: "working", is_agent: true, cwd: "/tmp/app", created_at: agoMin(9) },
    { pane_id: "p-10:1", name: "wk-alpha-tail", label: "移动端抽屉适配", kind: "claude", status: "working", is_agent: true, cwd: "/tmp/web", created_at: agoMin(10), topic: "前端体验优化" },
  ];
  const workers = agents.map((a) => ({
    name: a.name, label: a.label, pane_id: a.pane_id, kind: a.kind, status: a.status,
    ended: false, created_at: a.created_at, topic: a.topic || "",
    task: "目标：验证 " + a.label + " 的完整任务描述与回归细节",
    note: a.name === "wk-queue" ? "waiting for codex slot (limit 2)" : "",
  }));
  const entries = [
    { id: "e100", role: "user", text: "推进前端体验优化", topic: "前端体验优化", at: agoMin(40) },
    { id: "e101", role: "collie", text: "好的，已派发相关子任务。", topic: "前端体验优化", re: { entry: "e100", topic: "前端体验优化" }, at: agoMin(39) },
    { id: "e200", role: "user", text: "检查服务端稳定性", topic: "服务端稳定性", at: agoMin(35) },
    { id: "e201", role: "collie", text: "正在排查日志轮转。", topic: "服务端稳定性", re: { entry: "e200", topic: "服务端稳定性" }, at: agoMin(34) },
  ];
  const topics = [
    { root_id: "e100", latest_id: "e101", latest_at: agoMin(39), topic: "前端体验优化", title: "前端体验优化", total_count: 2, workers: ["wk-alpha-head", "wk-alpha-tail"] },
    { root_id: "e200", latest_id: "e201", latest_at: agoMin(34), topic: "服务端稳定性", title: "服务端稳定性", total_count: 2, workers: ["wk-beta-1"] },
  ];

  T.setState({ ok: true, agents, shells: [{ pane_id: "sh:1", name: "sh-1", is_agent: false, cwd: "/tmp/app", workspace_label: "app" }], machines: oneMachine });
  T.setSup({ router: { status: "idle", alive: true }, entries, workers, topics, pending: [], pinned: [] });
  T.setExt([]);
  T.setHist([]);
  T.setView("collie");
  T.renderSide();

  const liveEl = getEl("#live-list");

  // ── A) Main timeline: blocked pinned top, first 8 healthy visible, 2 tail folded, compact 1-line vs 3 signal 2nd lines ──
  const mainHtml = liveEl.innerHTML;
  assert.equal(liveEl.classList.contains("has-topic-focus"), false, label + ": main timeline has no topic focus class");
  assert.equal(liveEl._styleProps.get("--topic-dot") || "", "", label + ": main timeline has no --topic-dot");
  assert.deepEqual(
    hrefIds(mainHtml),
    ["p-blk:1", "p-01:1", "p-02:1", "p-03:1", "p-04:1", "p-05:1", "p-06:1", "p-07:1", "p-08:1"],
    label + ": main timeline pins blocked top + shows first 8 healthy in stable order",
  );
  assert.ok(mainHtml.includes('data-act="live-more"') && mainHtml.includes('aria-expanded="false"') && mainHtml.includes("展开其余 2 个"),
    label + ": >8 healthy collapses 2 tail items into gentle fold button");

  // Signal 1 (blocked): 2-line with sub-attn
  const blkRow = rowOf(mainHtml, "p-blk:1");
  assert.ok(rowClasses(blkRow).includes("is-blocked") && !rowClasses(blkRow).includes("is-slim"), label + ": blocked row expands 2nd line");
  assert.ok(blkRow.includes('class="sub-attn"') && blkRow.includes("等你确认"), label + ": blocked row carries amber cue");

  // Signal 2 (structured todo progress): 2-line with is-todo
  const progRow = rowOf(mainHtml, "p-01:1");
  assert.ok(!rowClasses(progRow).includes("is-slim") && progRow.includes('class="sub item-sum is-todo"') && progRow.includes("第2/4步"),
    label + ": structured progress row expands compact 2nd line");

  // Signal 3 (queued waiting slot): 2-line with is-queue, calm non-amber cue
  const queueRow = rowOf(mainHtml, "p-05:1");
  assert.ok(!rowClasses(queueRow).includes("is-slim") && queueRow.includes('class="sub item-sum is-queue"') && queueRow.includes("排队候槽 · Codex 上限 2"),
    label + ": slot-waiting worker expands calm queue 2nd line: " + queueRow);
  assert.ok(!queueRow.includes("sub-attn") && !rowClasses(queueRow).includes("is-blocked"), label + ": queued row never steals amber blocked alert");

  // Healthy plain running rows: mixed claude/codex fleet shows quiet borderless engine short name on line 2 (no status/progress noise).
  for (const pid of ["p-02:1", "p-04:1", "p-06:1", "p-07:1", "p-08:1"]) {
    const r = rowOf(mainHtml, pid);
    assert.ok(r.includes('class="side-eng"'), label + ": mixed-engine healthy row " + pid + " shows quiet engine short name");
    assert.equal(r.includes("sub-attn") || r.includes("is-todo") || r.includes("is-queue"), false, label + ": healthy row " + pid + " keeps calm styling");
    assert.ok(r.includes('class="item-age"'), label + ": healthy row " + pid + " keeps monospace elapsed duration");
    assert.ok(r.includes("目标：验证"), label + ": healthy row " + pid + " preserves full task description in hover title");
  }
  // Single-engine fleet stays compact single-line (.is-slim, 0 .sub lines).
  const singleSpec = T.itemSpec(agents[2], new Map(), [], { engMode: { show: false, showE: false, showM: false } });
  assert.ok(singleSpec.patch.itemCls.includes("is-slim") && !singleSpec.patch.hasSub, label + ": single-engine healthy row stays is-slim");

  // Shells list stays untouched (still renders cwd subtitle, not is-slim)
  assert.ok(getEl("#shells").innerHTML.includes('class="sub"') && !getEl("#shells").innerHTML.includes("is-slim"),
    label + ": shells group remains untouched");

  // ── B) Enter Topic Alpha: 2px topic bar linkage, tail topic worker revealed without reordering, fold count shrinks 2 -> 1 ──
  T.enterTopicFilter("e100", "", "e101", { defaultBottom: true, fallbackTopic: "前端体验优化", immediate: true });
  const alphaMeta = T.getActiveTopicStageMeta();
  const alphaHtml = liveEl.innerHTML;
  assert.equal(liveEl.classList.contains("has-topic-focus"), true, label + ": entering topic enables has-topic-focus on #live-list");
  assert.equal(liveEl._styleProps.get("--topic-dot"), "var(--topic-dot-" + alphaMeta.tone + ")", label + ": #live-list --topic-dot matches active topic tone");
  assert.deepEqual(
    hrefIds(alphaHtml),
    ["p-blk:1", "p-01:1", "p-02:1", "p-03:1", "p-04:1", "p-05:1", "p-06:1", "p-07:1", "p-08:1", "p-10:1"],
    label + ": entering topic reveals tail topic worker p-10:1 while keeping exact relative order (zero jumping)",
  );
  assert.ok(alphaHtml.includes("展开其余 1 个"), label + ": fold button updates remaining count from 2 to 1 after surfacing tail topic worker");
  assert.ok(rowClasses(rowOf(alphaHtml, "p-02:1")).includes("is-topic-match"), label + ": head worker of active topic gets is-topic-match");
  assert.ok(rowClasses(rowOf(alphaHtml, "p-10:1")).includes("is-topic-match"), label + ": tail worker of active topic gets is-topic-match");
  assert.equal(rowClasses(rowOf(alphaHtml, "p-04:1")).includes("is-topic-match"), false, label + ": other-topic worker omits is-topic-match (dimmed via CSS)");
  assert.equal(rowClasses(rowOf(alphaHtml, "p-06:1")).includes("is-topic-match"), false, label + ": unrelated worker omits is-topic-match");

  // ── C) Switch to Topic Beta: relative order of head rows never jumps, topic match shifts cleanly ──
  T.enterTopicFilter("e200", "", "e201", { defaultBottom: true, fallbackTopic: "服务端稳定性", immediate: true });
  const betaHtml = liveEl.innerHTML;
  assert.deepEqual(
    hrefIds(betaHtml),
    ["p-blk:1", "p-01:1", "p-02:1", "p-03:1", "p-04:1", "p-05:1", "p-06:1", "p-07:1", "p-08:1"],
    label + ": switching to Topic Beta keeps exact order and refolds p-10:1",
  );
  assert.ok(rowClasses(rowOf(betaHtml, "p-04:1")).includes("is-topic-match"), label + ": Topic Beta worker gets is-topic-match");
  assert.equal(rowClasses(rowOf(betaHtml, "p-02:1")).includes("is-topic-match"), false, label + ": former Topic Alpha worker loses is-topic-match");

  // ── D) Expand & collapse tail via live-more button ──
  const clickMore = () => liveEl.dispatch("click", {
    target: { closest: (sel) => (sel === "[data-act=live-more]" ? {} : null) },
    button: 0,
  });
  clickMore();
  assert.equal(hrefIds(liveEl.innerHTML).length, 11, label + ": expanding fold reveals all 11 sessions");
  assert.ok(liveEl.innerHTML.includes('aria-expanded="true"') && liveEl.innerHTML.includes(">收起<"), label + ": expanded fold shows collapse button");
  clickMore();
  assert.equal(hrefIds(liveEl.innerHTML).length, 9, label + ": collapsing fold restores 1 blocked + 8 healthy");

  // ── E) Exit topic back to main timeline: restores full opacity & clears topic bar ──
  T.exitTopicFilter({ immediate: true });
  assert.equal(liveEl.classList.contains("has-topic-focus"), false, label + ": exiting topic removes has-topic-focus");
  assert.equal(liveEl._styleProps.get("--topic-dot") || "", "", label + ": exiting topic clears --topic-dot");
  assert.equal(liveEl.innerHTML.includes("is-topic-match"), false, label + ": exiting topic clears all is-topic-match classes");

  // ── F) In-place patching toggles is-topic-match on slim row without node replacement ──
  const li = makeEl("li", "LI");
  const aEl = makeEl("a", "A");
  aEl.className = "item is-slim has-age is-running";
  const nameEl = makeEl("name", "DIV");
  const nmEl = makeEl("nm", "SPAN");
  const ageEl = makeEl("age", "SPAN");
  nameEl._qs[".nm"] = nmEl;
  nameEl._qs[".item-st-badge"] = null;
  nameEl._qs[".item-age"] = ageEl;
  aEl._qs[".glyph"] = makeEl("glyph", "SPAN");
  aEl._qs[".name"] = nameEl;
  aEl._qs[".sub"] = null;
  aEl._qs[".dot"] = makeEl("dot", "SPAN");
  li._qs["a.item"] = aEl;
  const specMatched = T.itemSpec(agents[2], new Map(), entries, { topicMatch: true });
  assert.equal(T.patchSidebarItemInPlace(li, specMatched), true, label + ": toggling is-topic-match on slim row patches in place");
  assert.equal(aEl.classList.contains("is-topic-match"), true, label + ": in-place patch adds is-topic-match");
  const specPlain = T.itemSpec(agents[2], new Map(), entries, { topicMatch: false });
  assert.equal(T.patchSidebarItemInPlace(li, specPlain), true, label + ": clearing is-topic-match on slim row patches in place");
  assert.equal(aEl.classList.contains("is-topic-match"), false, label + ": in-place patch removes is-topic-match");

  // ── G) <= 8 healthy rows omit fold button completely; EN i18n queue cue parity ──
  T.setState({ ok: true, agents: agents.slice(0, 9), shells: [], machines: oneMachine }); // 1 blocked + 8 healthy
  T.renderSide();
  assert.equal(liveEl.innerHTML.includes('data-act="live-more"'), false, label + ": 8 healthy rows (+1 blocked) never show fold button");
  I.setLang("en", { notify: false, persist: false });
  T.renderSide();
  assert.ok(rowOf(liveEl.innerHTML, "p-05:1").includes("Queued for slot · Codex limit 2"), label + ": EN queue slot cue matches locale");
  const enPlainQueue = T.itemSpec({ pane_id: "p-q:1", name: "wk-q2", label: "Queued job", kind: "claude", status: "queued", is_agent: true, cwd: "/tmp/app", created_at: agoMin(1) }, new Map(), []);
  assert.ok(enPlainQueue.html.includes("is-queue") && enPlainQueue.html.includes("Queued for slot"), label + ": status=queued renders EN plain queue cue");
}

runSuite("web/app.js", process.argv[1]);
runSuite("docs/demo/app.js", process.argv[2]);
console.log("SIDEBAR_WORKING_SLIM_ALL_OK");
`

	out, err := runNodeScript(t, "", script, appJSPath, demoJSPath)
	if err != nil {
		t.Fatalf("sidebar working slim test failed: %v\n%s", err, string(out))
	}
}
