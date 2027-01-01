package collie

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestComparePrimitiveAndOptLinkage(t *testing.T) {
	t.Parallel()
	requireNode(t)
	root := filepath.Join("..", "..")
	jsTest := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const root = process.argv[1];
const appSrc = require(path.resolve(root, "scripts/web-bundle.cjs")).readWebAppJS(root);
const cssSrc = require(path.resolve(root, "scripts/web-bundle.cjs")).readWebAppCSS(root);
const cmpCss = fs.readFileSync(path.join(root, "web/css/06b-compare-primitive.css"), "utf8");
const demoAppSrc = fs.readFileSync(path.join(root, "docs/demo/app.js"), "utf8");
const demoCssSrc = fs.readFileSync(path.join(root, "docs/demo/app.css"), "utf8");

// ─── 1. Static CSS, Frameless Paper Aesthetic & Demo Sync Contracts ───
{
  assert.ok(cmpCss.includes(".md-compare {") && cmpCss.includes("border: 0;") && cmpCss.includes("background: transparent;") && cmpCss.includes("box-shadow: none;"), "compare block must stay frameless with zero box shadow");
  assert.ok(!cmpCss.includes(".prim-shell") && !cmpCss.includes(".prim-head") && !cmpCss.includes(".mini-seg"), "compare CSS must drop prototype outer shell, top title header bar, and 2/3-col toggle pills");
  assert.ok(cmpCss.includes("grid-template-rows: subgrid;") && cmpCss.includes("@supports not (grid-template-rows: subgrid)"), "compare desktop grid must use subgrid with graceful fallback");
  assert.ok(cmpCss.includes("container: md-compare / inline-size;") && cmpCss.includes("@container md-compare (max-width: 540px)") && cmpCss.includes("@supports not (container-type: inline-size)"), "compare narrow layout must fold to vertical cards via container query plus media-query fallback");
  assert.ok(cmpCss.includes("var(--sem-info-dot)") && cmpCss.includes("var(--sem-ok-dot)") && cmpCss.includes("var(--sem-warn-dot)"), "compare plan tones must strictly reuse existing Collie semantic tokens");
  assert.ok(cmpCss.includes(':root[data-theme="dark"]') && cmpCss.includes("@media (prefers-color-scheme: dark)") && cmpCss.includes("@media (forced-colors: active)") && cmpCss.includes("@media (prefers-reduced-motion: reduce)"), "compare CSS must support system dark, explicit dark, forced-colors, and reduced motion");
  assert.ok(cmpCss.includes(".reply-opt[data-cmp-idx]") && cmpCss.includes(".decision-wrap.is-receded .reply-opt[data-cmp-idx]:first-child .cmp-opt-dot"), "opt linkage styles must strictly scope to [data-cmp-idx] and adapt receded primary buttons");
  assert.ok(cssSrc.includes(".rv-card, .md-metrics, .md-steps, .md-compare,"), "entry blur animation must skip .md-compare");
  assert.ok(demoCssSrc.includes(".md-compare {") && demoCssSrc.includes(".reply-opt[data-cmp-idx]"), "docs/demo/app.css must be synced with compare styles");
  assert.ok(demoAppSrc.includes("renderCompareBlock") && demoAppSrc.includes("countComparePlansInText"), "docs/demo/app.js must be synced with compare module");
}

// ─── 2. Minimal DOM Harness for Parsing, XSS, --opt Markup & Bidirectional Hover ───
function makeEl(tag = "div") {
  const attrs = new Map();
  const classSet = new Set();
  const el = {
    tagName: String(tag).toUpperCase(),
    localName: String(tag).toLowerCase(),
    nodeType: 1,
    hidden: false,
    children: [],
    parentNode: null,
    parentElement: null,
    dataset: {},
    style: { setProperty() {}, removeProperty() {} },
    get className() { return [...classSet].join(" "); },
    set className(v) {
      classSet.clear();
      for (const c of String(v || "").trim().split(/\s+/).filter(Boolean)) classSet.add(c);
    },
    classList: {
      add(...cs) { for (const c of cs) if (c) classSet.add(c); },
      remove(...cs) { for (const c of cs) classSet.delete(c); },
      toggle(c, force) {
        if (force === undefined) { if (classSet.has(c)) { classSet.delete(c); return false; } classSet.add(c); return true; }
        if (force) { classSet.add(c); return true; }
        classSet.delete(c); return false;
      },
      contains(c) { return classSet.has(c); },
    },
    setAttribute(k, v) {
      const val = String(v);
      attrs.set(k, val);
      if (k.startsWith("data-")) {
        const dk = k.slice(5).replace(/-([a-z])/g, (_, ch) => ch.toUpperCase());
        this.dataset[dk] = val;
      }
      if (k === "class") this.className = val;
    },
    getAttribute(k) { return attrs.has(k) ? attrs.get(k) : null; },
    hasAttribute(k) { return attrs.has(k); },
    addEventListener() {},
    removeEventListener() {},
    appendChild(child) {
      child.parentNode = this;
      child.parentElement = this;
      this.children.push(child);
      return child;
    },
    contains(other) {
      let cur = other;
      while (cur) { if (cur === this) return true; cur = cur.parentNode; }
      return false;
    },
    closest(sel) {
      let cur = this;
      while (cur) {
        if (matchesSelectorList(cur, sel)) return cur;
        cur = cur.parentElement;
      }
      return null;
    },
    querySelector(sel) { return this.querySelectorAll(sel)[0] || null; },
    querySelectorAll(sel) {
      const out = [];
      const walk = (n) => {
        for (const c of n.children || []) {
          if (matchesSelectorList(c, sel)) out.push(c);
          walk(c);
        }
      };
      walk(this);
      return out;
    },
    getBoundingClientRect: () => ({ top: 0, bottom: 100, left: 0, right: 600, width: 600, height: 100 }),
    focus() {},
    scrollIntoView() {},
    options: [],
    selectedOptions: [],
  };
  return el;
}

function matchesAtom(el, atom) {
  let s = atom.trim();
  const tagM = s.match(/^([a-z][a-z0-9-]*)/i);
  if (tagM) {
    if (el.tagName.toUpperCase() !== tagM[1].toUpperCase()) return false;
    s = s.slice(tagM[1].length);
  }
  for (const m of s.matchAll(/\.([a-zA-Z0-9_-]+)/g)) {
    if (!el.classList.contains(m[1])) return false;
  }
  for (const m of s.matchAll(/\[([^=\]]+)(?:="([^"]*)")?\]/g)) {
    const k = m[1], want = m[2];
    const dk = k.startsWith("data-") ? k.slice(5).replace(/-([a-z])/g, (_, c) => c.toUpperCase()) : "";
    const has = el.hasAttribute(k) || (dk && el.dataset[dk] !== undefined);
    if (!has) return false;
    if (want !== undefined) {
      const got = el.getAttribute(k) ?? (dk ? el.dataset[dk] : null);
      if (String(got) !== want) return false;
    }
  }
  return true;
}

function matchesSelectorList(el, list) {
  if (!el || el.nodeType !== 1 || !list) return false;
  for (const rawSel of String(list).split(",")) {
    const sel = rawSel.trim();
    if (!sel) continue;
    const parts = sel.split(/\s+/);
    if (!matchesAtom(el, parts[parts.length - 1])) continue;
    if (parts.length === 1) return true;
    let p = el.parentElement;
    let ok = true;
    for (let k = parts.length - 2; k >= 0; k--) {
      while (p && !matchesAtom(p, parts[k])) p = p.parentElement;
      if (!p) { ok = false; break; }
      p = p.parentElement;
    }
    if (ok) return true;
  }
  return false;
}

const docListeners = new Map();
const doc = {
  documentElement: makeEl("html"),
  body: makeEl("body"),
  hidden: false,
  createElement: (t) => makeEl(t),
  getElementById: () => makeEl("div"),
  querySelector: () => makeEl("div"),
  querySelectorAll: () => [],
  addEventListener(ev, fn) {
    if (!docListeners.has(ev)) docListeners.set(ev, []);
    docListeners.get(ev).push(fn);
  },
  dispatch(ev, payload) {
    for (const fn of docListeners.get(ev) || []) fn(payload);
  },
  hasFocus: () => false,
};

const noop = () => {};
const ctx = {
  console: { log: noop, info: noop, warn: noop, error: noop },
  document: doc,
  window: null,
  location: { hash: "", search: "", pathname: "/", origin: "http://127.0.0.1", hostname: "127.0.0.1" },
  history: { state: {}, replaceState: noop, back: noop },
  navigator: { userAgent: "NodeTest" },
  localStorage: { getItem: () => null, setItem: noop },
  matchMedia: () => ({ matches: false, addEventListener: noop }),
  MutationObserver: class { observe() {} },
  EventSource: class { addEventListener() {} close() {} },
  CSS: { escape: (s) => String(s) },
  URL,
  URLSearchParams,
  performance: { now: () => 0 },
  requestAnimationFrame: () => 0,
  setTimeout: () => 0,
  clearTimeout: noop,
  setInterval: () => 0,
  clearInterval: noop,
  addEventListener: noop,
  removeEventListener: noop,
  dispatchEvent: noop,
  Event,
  HTMLDialogElement: { prototype: {} },
  getComputedStyle: () => ({ getPropertyValue: () => "" }),
  fetch: () => Promise.reject(new Error("no network")),
  innerWidth: 1440,
  innerHeight: 900,
};
ctx.window = ctx;
ctx.globalThis = ctx;

const marker = "  boot();\n})();";
assert.ok(appSrc.includes(marker), "expected boot() tail in web/app.js");
const instrumented = appSrc.replace(
  marker,
  "  globalThis.__cmp = { mdRender, parseCompareBlock, renderCompareBlock, countComparePlansInText, replyOptsMarkup, replyOptsSig, setCompareLinkedHover, isRichSpecialFenceInfo };\n})();"
);
vm.runInNewContext(instrumented, ctx, { filename: "web/app.js" });
const C = ctx.__cmp;
const bt = "\x60";
const bt3 = bt.repeat(3);
const bt4 = bt.repeat(4);

// ─── 3. Valid 2-Column & 3-Column Parsing & Rendering ───
{
  const src2 = [
    bt3 + "compare",
    "维度 | 方案 A · 内存 LRU* :: 轻量零依赖 | 方案 B · SQLite WAL :: 多进程一致",
    "冷启动耗时 | < 12 ms :: 无磁盘锁竞争 | ~ 48 ms :: 需校验 WAL 摘要",
    "多进程并发 | 单进程最优 | 原生 ACID [ok]",
    "依赖体积 | +0 KB :: 纯标准库 | +1.4 MB :: 静态驱动",
    "回滚复杂度 | 极低 [ok] | 中等 [warn] :: 需清理 .db-wal",
    bt3,
  ].join("\n");
  const html = C.mdRender(src2);
  assert.ok(html.includes('class="md-compare"') && html.includes('data-cols="2"') && html.includes('--cmp-cols:2;--cmp-rows:5'), "2-col compare emits grid tracks: " + html);
  assert.ok(html.includes('class="md-cmp-col is-rec"') && html.includes('data-cmp-idx="1"') && html.includes('data-cmp-idx="2"'), "recommended plan 1 and plan 2 render cleanly");
  assert.ok(html.includes('<span class="md-cmp-num" aria-hidden="true">1</span>') && html.includes('<span class="md-cmp-rec">推荐</span>'), "numbered badge and subtle recommended tag render");
  assert.ok(html.includes('<div class="md-cmp-sub">轻量零依赖</div>') && html.includes('<span class="md-cmp-note">无磁盘锁竞争</span>'), "subtitles and cell notes render");
  assert.ok(html.includes('class="md-cmp-val is-num">&lt; 12 ms</span>') && html.includes('class="md-cmp-val is-num">+1.4 MB</span>'), "numeric cells get tabular-nums class");
  assert.ok(html.includes('class="md-cmp-cell" data-tone="ok"') && html.includes('class="md-cmp-cell" data-tone="warn"'), "cell semantic tones apply cleanly");
  assert.ok(!html.includes("[ok]") && !html.includes("[warn]"), "tone shorthand tokens never leak into cell text");
  assert.ok(!html.includes("prim-shell") && !html.includes("prim-head"), "no heavy shell wrapper in output");

  // 3-column with markdown separator row, outer pipes, [rec] marker, omitted dim header, escaped pipe, C++ :: preservation, and tilde fence
  const src3 = [
    "~~~compare",
    "| 方案 A [rec] :: 读多写少 | 方案 B :: 强一致 | 方案 C :: 多机共享 |",
    "| --- | --- | --- |",
    "| 冷启动 | < 12 ms | ~ 48 ms | 120 ms :: 网络建连 |",
    "| 数据结构 | " + bt + "std::map" + bt + " :: C++ " + bt + "a\\|b" + bt + " | B+Tree | Redis Hash |",
    "| 风险等级 | 低 [!ok:零依赖] | 中 [warn] | 高 [danger] |",
    "~~~",
  ].join("\n");
  const html3 = C.mdRender(src3);
  assert.ok(html3.includes('data-cols="3"') && html3.includes('--cmp-cols:3;--cmp-rows:4'), "3-col tilde compare renders with 3 plans and skips separator row: " + html3);
  assert.ok(html3.includes('data-cmp-idx="1"') && html3.includes('data-cmp-idx="2"') && html3.includes('data-cmp-idx="3"'), "all 3 numbered columns emit data-cmp-idx");
  assert.ok(html3.includes("<code>std::map</code>") && html3.includes("<code>a|b</code>"), "C++ double-colon and escaped pipe preserved inside inline code: " + html3);
  assert.ok(html3.includes('class="md-status is-ok"') && html3.includes('data-tone="danger"'), "both inline [!ok:...] micro-badge and [danger] cell tone work");
}

// ─── 4. Strict Degradation to Native Code Block (Never Half-Baked) ───
{
  const cases = [
    ["1-col only", bt3 + "compare\n维度 | 仅一列\n延迟 | 10 ms\n" + bt3],
    ["4-col overflow", bt3 + "compare\n维度 | A | B | C | D\n延迟 | 1 | 2 | 3 | 4\n" + bt3],
    ["ragged row mismatch", bt3 + "compare\n维度 | A | B\n延迟 | 10 ms | 20 ms\n坏行 | 只有两列\n" + bt3],
    ["missing pipes in body", bt3 + "compare\n维度 | A | B\nnot a pipe line\n" + bt3],
    ["header only without body", bt3 + "compare\n维度 | A | B\n" + bt3],
    ["empty plan name", bt3 + "compare\n维度 | * | B\n延迟 | 1 | 2\n" + bt3],
    ["empty dim label", bt3 + "compare\n维度 | A | B\n | 1 | 2\n" + bt3],
    ["empty cell value", bt3 + "compare\n维度 | A | B\n延迟 | 1 | \n" + bt3],
  ];
  for (const [name, md] of cases) {
    const html = C.mdRender(md);
    assert.ok(!html.includes('class="md-compare"'), name + ": must NOT render half-baked compare:\n" + html);
    assert.ok(/class="md-code(?:\s|")/.test(html), name + ": must cleanly fall back to native .md-code block:\n" + html);
    assert.equal(C.countComparePlansInText(md), 0, name + ": degraded compare must report 0 linked plans");
  }

  // Inline 4-backtick literal fence & nested 4-backtick markdown fence must never render or trigger --opt count
  const inlineLit = "说明：" + bt4 + " " + bt3 + "compare " + bt4 + " 支持 2–3 列。";
  assert.ok(!C.mdRender(inlineLit).includes("md-compare"), "inline literal fence must stay code");
  assert.equal(C.countComparePlansInText(inlineLit), 0, "inline literal fence must report 0 linked plans");

  const nestedMd = [bt4 + "markdown", bt3 + "compare", "维度 | A | B", "延迟 | 1ms | 2ms", bt3, bt4].join("\n");
  assert.ok(!C.mdRender(nestedMd).includes("md-compare"), "nested compare inside markdown fence must stay literal");
  assert.equal(C.countComparePlansInText(nestedMd), 0, "nested compare inside markdown fence must report 0 linked plans");

  // Streaming open fence & untrustedBasic degrade safely
  assert.equal(C.isRichSpecialFenceInfo("compare"), true, "compare registered as rich special fence for streaming freeze");
  const untrusted = C.mdRender(bt3 + "compare\n维度 | A | B\n延迟 | 1ms | 2ms\n" + bt3, { untrustedBasic: true });
  assert.ok(!untrusted.includes("md-compare") && untrusted.includes("<pre>"), "untrustedBasic must not render rich compare");
}

// ─── 5. Strict XSS Neutralization ───
{
  const xss = [
    bt3 + "compare",
    '维度 <img src=x onerror=alert(1)> | <script>alert(2)</script>* :: <svg onload=alert(3)> | 方案 B " onclick="alert(4)',
    '<a href="javascript:alert(5)">延迟</a> | [click](javascript:alert(6)) :: <iframe src=x> | <b onmouseover=alert(7)>ok</b> [ok]',
    bt3,
  ].join("\n");
  const html = C.mdRender(xss);
  assert.ok(html.includes('class="md-compare"'), "sanitized compare still renders");
  assert.ok(!/<script\b|<img\b|<svg\b|<iframe\b/i.test(html), "raw dangerous tags escaped: " + html);
  assert.ok(!/<[^>]*\bon(?:error|load|click|mouseover)\s*=/i.test(html), "zero inline event handlers: " + html);
  assert.ok(!/href\s*=\s*"javascript:/i.test(html), "javascript: URI neutralized: " + html);
}

// ─── 6. --opt Numbered Color Linkage & Bidirectional Hover Isolation ───
{
  const cmpText2 = [
    "已整理两个候选方案：",
    "",
    bt3 + "compare",
    "维度 | 方案 A · 内存 LRU* | 方案 B · SQLite WAL",
    "冷启动 | < 12 ms | ~ 48 ms",
    bt3,
  ].join("\n");
  const eWithCmp = { id: "e_cmp_1", role: "collie", text: cmpText2, options: ["采用方案 A", "采用方案 B", "暂缓拍板"] };
  const htmlLinked = C.replyOptsMarkup(eWithCmp, 0, [eWithCmp], new Set(["e_cmp_1"]));
  assert.ok(htmlLinked.includes('data-opt="采用方案 A" data-cmp-idx="1"><span class="cmp-opt-badge" aria-hidden="true"><span class="cmp-opt-dot"></span><span class="cmp-opt-num">1</span></span><span class="reply-opt-txt">采用方案 A</span>'), "1st opt gets plan-1 dot+num badge: " + htmlLinked);
  assert.ok(htmlLinked.includes('data-opt="采用方案 B" data-cmp-idx="2"><span class="cmp-opt-badge" aria-hidden="true"><span class="cmp-opt-dot"></span><span class="cmp-opt-num">2</span></span><span class="reply-opt-txt">采用方案 B</span>'), "2nd opt gets plan-2 dot+num badge: " + htmlLinked);
  assert.ok(htmlLinked.includes('data-opt="暂缓拍板"><span class="reply-opt-txt">暂缓拍板</span>'), "3rd extra opt beyond 2-col compare remains clean neutral button: " + htmlLinked);
  const sigLinked = C.replyOptsSig(eWithCmp, 0, [eWithCmp], new Set(["e_cmp_1"]));
  assert.ok(sigLinked.endsWith("|cmp:2"), "replyOptsSig tracks linked plan count: " + sigLinked);

  // Ordinary message without compare keeps exact original --opt markup and signature
  const ePlain = { id: "e_plain_1", role: "collie", text: "确认直接合入吗？", options: ["直接合入", "先看一眼"] };
  const htmlPlain = C.replyOptsMarkup(ePlain, 0, [ePlain], new Set(["e_plain_1"]));
  assert.ok(!htmlPlain.includes("data-cmp-idx") && !htmlPlain.includes("cmp-opt-badge"), "ordinary --opt message must stay completely untouched: " + htmlPlain);
  const sigPlain = C.replyOptsSig(ePlain, 0, [ePlain], new Set(["e_plain_1"]));
  assert.ok(!sigPlain.includes("|cmp:"), "ordinary --opt sig must not include |cmp:");

  // Broken compare block + --opt does not attach stray dots
  const eBroken = { id: "e_bad_1", role: "collie", text: bt3 + "compare\nA | B | C | D | E\n1 | 2 | 3 | 4 | 5\n" + bt3, options: ["选 1", "选 2"] };
  const htmlBroken = C.replyOptsMarkup(eBroken, 0, [eBroken], new Set(["e_bad_1"]));
  assert.ok(!htmlBroken.includes("data-cmp-idx") && !htmlBroken.includes("cmp-opt-badge"), "degraded compare must not badge --opt buttons");

  // Bidirectional hover & focus isolation across two sibling messages
  function buildMsgFixture(id) {
    const msg = makeEl("div");
    msg.className = "msg assistant";
    msg.setAttribute("data-id", id);
    const cmp = makeEl("div");
    cmp.className = "md-compare";
    const col1 = makeEl("div"); col1.className = "md-cmp-col"; col1.setAttribute("data-cmp-idx", "1");
    const col2 = makeEl("div"); col2.className = "md-cmp-col"; col2.setAttribute("data-cmp-idx", "2");
    cmp.appendChild(col1); cmp.appendChild(col2);
    const wrap = makeEl("div"); wrap.className = "decision-wrap";
    const opt1 = makeEl("button"); opt1.className = "reply-opt"; opt1.setAttribute("data-cmp-idx", "1");
    const opt2 = makeEl("button"); opt2.className = "reply-opt"; opt2.setAttribute("data-cmp-idx", "2");
    wrap.appendChild(opt1); wrap.appendChild(opt2);
    msg.appendChild(cmp); msg.appendChild(wrap);
    return { msg, col1, col2, opt1, opt2 };
  }
  const m1 = buildMsgFixture("m1");
  const m2 = buildMsgFixture("m2");

  // Hovering col2 in m1 highlights col2 + opt2 in m1 ONLY (m2 untouched)
  doc.dispatch("pointerover", { pointerType: "mouse", target: m1.col2 });
  assert.equal(m1.col2.classList.contains("is-linked-hover"), true, "m1 col2 active on hover");
  assert.equal(m1.opt2.classList.contains("is-linked-hover"), true, "m1 opt2 linked-active on col2 hover");
  assert.equal(m1.col1.classList.contains("is-linked-hover"), false, "m1 col1 remains inactive");
  assert.equal(m2.col2.classList.contains("is-linked-hover"), false, "m2 isolated from m1 hover");
  assert.equal(m2.opt2.classList.contains("is-linked-hover"), false, "m2 opt2 isolated from m1 hover");

  // Moving pointer out clears m1 highlight
  doc.dispatch("pointerout", { pointerType: "mouse", target: m1.col2, relatedTarget: null });
  assert.equal(m1.col2.classList.contains("is-linked-hover"), false, "m1 col2 clears on pointerout");
  assert.equal(m1.opt2.classList.contains("is-linked-hover"), false, "m1 opt2 clears on pointerout");

  // Focusing opt1 in m2 highlights both opt1 and col1 in m2
  doc.dispatch("focusin", { target: m2.opt1 });
  assert.equal(m2.opt1.classList.contains("is-linked-hover"), true, "m2 opt1 active on focusin");
  assert.equal(m2.col1.classList.contains("is-linked-hover"), true, "m2 col1 linked-active on opt1 focusin");
  assert.equal(m1.col1.classList.contains("is-linked-hover"), false, "m1 unaffected by m2 focus");

  // Click clears linked hover cleanly
  doc.dispatch("click", { target: m2.opt1 });
  assert.equal(m2.opt1.classList.contains("is-linked-hover"), false, "click clears opt1 hover");
  assert.equal(m2.col1.classList.contains("is-linked-hover"), false, "click clears col1 hover");

  // Touch pointerover does not trigger sticky hover
  doc.dispatch("pointerover", { pointerType: "touch", target: m1.col1 });
  assert.equal(m1.col1.classList.contains("is-linked-hover"), false, "touch pointerover must not leave sticky hover");
}
`
	runNodeTest(t, jsTest, root)
}

func TestCompareReplyHelpAndPlainTextDegradation(t *testing.T) {
	t.Parallel()

	// 1. collie reply --help holds full compare syntax; routerDoc keeps only a minimal inline skeleton
	if !strings.Contains(replyUsageText, "compare (") {
		t.Fatalf("replyUsageText must document compare syntax concisely:\n%s", replyUsageText)
	}
	const wantCompareSkeleton = "`compare` (`Dim|A*[::Sub]|B`, 2-3 `--opt` trade-offs)"
	if !strings.Contains(routerDoc, wantCompareSkeleton) {
		t.Fatalf("router system prompt must include minimal compare skeleton %q", wantCompareSkeleton)
	}
	for _, verbose := range []string{"Plan1*[::Sub]|Plan2[|Plan3]", "Dim|Val[::Note]", "links 1-3 --opt"} {
		if strings.Contains(routerDoc, verbose) {
			t.Fatalf("router system prompt must keep full compare reference %q in reply --help", verbose)
		}
	}

	// 2. Feishu card sanitizer degrades ```compare cleanly into structured bullets
	feishuIn := "候选对照：\n```compare\n维度 | 方案 A* :: 轻量零依赖 | 方案 B :: 强一致\n冷启动 | < 12 ms | ~ 48 ms\n```"
	sanitized := sanitizeFeishuCardText(feishuIn)
	if strings.Contains(sanitized, "```compare") {
		t.Fatalf("sanitizeFeishuCardText leaked raw compare fence: %q", sanitized)
	}
	for _, want := range []string{"1. 方案 A", "推荐", "冷启动：< 12 ms", "2. 方案 B", "冷启动：~ 48 ms"} {
		if !strings.Contains(sanitized, want) {
			t.Fatalf("sanitizeFeishuCardText missing %q in:\n%s", want, sanitized)
		}
	}

	// 3. Cmd+K search reply snippet summarizes ```compare cleanly as "A vs B"
	snippet := cleanSearchReplySnippet(&Entry{
		Role: "collie",
		Text: "```compare\n维度 | 内存 LRU* :: 轻量 | SQLite WAL :: 强一致\n冷启动 | 12 ms | 48 ms\n```",
	})
	if snippet != "内存 LRU vs SQLite WAL" {
		t.Fatalf("cleanSearchReplySnippet(compare) = %q, want %q", snippet, "内存 LRU vs SQLite WAL")
	}
}
