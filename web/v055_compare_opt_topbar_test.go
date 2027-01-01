package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestV055CompareOptAndTopbarSubtraction verifies:
//  1. Frameless boxless compare bound to --opt: single compact surface, no top
//     border over top-left empty corner, level titles with Recommended eyebrow,
//     resting keycap micro-badge + hover ↵ cue, duplicate --opt pills hidden,
//     honest i18n pick hint (no fake 1-3 shortcut claim), direct column click
//     submits pick & settles cleanly to non-clickable selected state, and 390px
//     stacked responsive container query.
//  2. Standalone pure --opt retains v0.5.4 solid accent primary button styling
//     (with unused --opt-pri-* tokens removed).
//  3. Topbar subtraction: routine green dots removed from #collie-head-btn and
//     running topics (preserving amber attn micro-dot), zero truncation on
//     desktop .tc-pin-item, and real-time width-based fitTopbarTopics().
func TestV055CompareOptAndTopbarSubtraction(t *testing.T) {
	t.Parallel()

	appJS := string(AppJS())
	appCSS := string(AppCSS())
	cmpJSBytes, err := os.ReadFile("js/19b-compare-primitive.js")
	if err != nil {
		t.Fatalf("read web/js/19b-compare-primitive.js: %v", err)
	}
	i18nBytes, err := os.ReadFile("i18n.js")
	if err != nil {
		t.Fatalf("read web/i18n.js: %v", err)
	}
	i18nSrc := string(i18nBytes)
	demoCSSBytes, err := os.ReadFile(filepath.Join("..", "docs", "demo", "app.css"))
	if err != nil {
		t.Fatalf("read docs/demo/app.css: %v", err)
	}
	demoJSBytes, err := os.ReadFile(filepath.Join("..", "docs", "demo", "app.js"))
	if err != nil {
		t.Fatalf("read docs/demo/app.js: %v", err)
	}

	// 1. i18n contracts: honest pick hint without fake keyboard shortcut claims
	for _, want := range []string{
		`"md.comparePickHint": "点选任意列拍板"`,
		`"md.comparePickHint": "Click a column to choose"`,
		`"md.compareOptionSelectedAria": "方案 {n}：{name}（已选）"`,
		`"md.compareOptionSelectedAria": "Option {n}: {name} (Selected)"`,
	} {
		if !strings.Contains(i18nSrc, want) {
			t.Fatalf("web/i18n.js missing %q", want)
		}
	}
	if strings.Contains(i18nSrc, "1–3") || strings.Contains(i18nSrc, "1-3 直接") {
		t.Fatalf("web/i18n.js must not advertise unbound 1-3 keyboard shortcuts")
	}

	// 2. CSS contracts across web/app.css & docs/demo/app.css
	for _, pair := range [][2]string{{"web/app.css", appCSS}, {"docs/demo/app.css", string(demoCSSBytes)}} {
		label, src := pair[0], pair[1]
		for _, want := range []string{
			"--cmp-rule:",
			"--cmp-rec-wash:",
			"--cmp-col-hover:",
			"--cmp-col-sel:",
			"--cmp-key-bg:",
			"--cmp-key-border:",
			"grid-template-columns: fit-content(112px) repeat(var(--cmp-cols, 2), minmax(0, 1fr));",
			".md-cmp-col {\n  position: relative;\n  border-top: 1px solid var(--line);",
			".md-cmp-eyebrow {",
			".md-cmp-hit::after {",
			".md-cmp-hover-cue {",
			".md-compare.is-interactive:not(.is-settled) .md-cmp-col.is-clickable .md-cmp-key {",
			".md-cmp-col.is-selected .md-cmp-sel-check {",
			".decision-wrap.is-compare-bound",
			".decision-wrap.is-compare-bound .reply-opts-aux .reply-more-btn[data-toggle-inline] {\n  margin-inline-start: auto;\n}",
			"@container md-compare (max-width: 520px)",
			".reply-opt:first-child {\n  background: var(--accent); border-color: var(--accent); color: var(--on-accent); font-weight: 500;\n}",
			"background: var(--bg); color: var(--fg-2); font-size: 13px; line-height: 1.35;",
			".reply-opt:not(:first-child):hover { background: var(--bg-2); border-color: var(--fg-3); color: var(--fg); }",
			".reply-opt:first-child:not(:disabled):hover { opacity: .9; }",
			"#collie-head-btn .chp-dot-slot:has(> .dot.sm.online),",
			"#collie-head-btn .chp-dot-slot:has(> .dot.sm.running) { display: none; }",
			".tc-pin-item { flex: none; min-width: 0; max-width: none; }",
			".tc-pin-item[data-tc-fit-hide=\"1\"] { display: none; }",
			".tc-pin-dot.is-attn { background: var(--sem-warn-dot); }",
			".tc-pin-dot.is-running, .tc-pin-dot.is-idle, .tc-pin-dot[hidden] { display: none; }",
		} {
			if !strings.Contains(src, want) {
				t.Fatalf("%s missing required CSS contract %q", label, want)
			}
		}
		for _, banned := range []string{
			"--opt-pri-bg:",
			"--opt-pri-border:",
			"--opt-pri-shadow:",
			".cmp-opt-badge {",
			".tc-pin-item { flex: 0 1 auto; min-width: 88px; max-width: 144px; }",
			".tc-pin-dot.is-running { background: var(--sem-ok-dot); }",
			".decision-wrap.is-compare-bound .reply-opts-aux .reply-more-btn {\n  min-block-size: 26px;\n  padding: 0 8px;\n  border-color: transparent;\n  font-size: 12px;\n  margin-inline-start: auto;\n}",
		} {
			if strings.Contains(src, banned) {
				t.Fatalf("%s must not retain replaced legacy rule %q", label, banned)
			}
		}
	}
	if !strings.Contains(string(demoJSBytes), "fitTopbarTopics") || !strings.Contains(string(demoJSBytes), "resolveCompareOptState") {
		t.Fatalf("docs/demo/app.js out of sync (run sh scripts/demo.sh)")
	}

	// 3. Runtime verification in Node VM
	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

const appSrc = fs.readFileSync(process.argv[1], "utf8");
const i18nSrc = fs.readFileSync(process.argv[2], "utf8");
const cmpSrc = fs.readFileSync(process.argv[3], "utf8");

function extractFn(src, name) {
  const re = new RegExp("function\\s+" + name + "\\s*\\(");
  const m = re.exec(src);
  if (!m) throw new Error("missing function " + name);
  const start = m.index;
  let i = src.indexOf("{", start);
  let depth = 0;
  let str = 0;
  for (; i < src.length; i++) {
    const c = src[i];
    if (str) {
      if (c === "\\") { i++; continue; }
      if (c === str) str = 0;
      continue;
    }
    if (c === '"' || c === "'" || c === "` + "`" + `") { str = c; continue; }
    if (c === "{") depth++;
    else if (c === "}") {
      depth--;
      if (depth === 0) return src.slice(start, i + 1);
    }
  }
  throw new Error("unclosed function " + name);
}

// ── A. Compare render & state binding (active / settled / readonly) ──
{
  const sandbox = {
    window: {},
    localStorage: { getItem: () => null, setItem: () => {} },
    navigator: { language: "zh-CN" },
  };
  sandbox.globalThis = sandbox;
  vm.runInNewContext(i18nSrc, sandbox);
  const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));
  const tx = (k, fb, vars) => sandbox.CollieI18n.t(k, vars) || fb || k;
  const cmpBlockSrc = cmpSrc + "\n;({ parseCompareBlock, renderCompareBlock, countComparePlansMetaInText, countComparePlansInText })";
  const C = vm.runInNewContext(cmpBlockSrc, { esc, tx });

  const rawCmp = [
    "| | 增量双写灰度迁移 [推荐] :: 双写校验后切读 | 停机全量一次切换 :: 脚本一次导入 | 维持 JSON 分片 :: 短期缓解锁争用 |",
    "| --- | --- | --- | --- |",
    "| 切换耗时 | 零停机 [ok] :: 后台异步补齐 | 约 3 分钟只读 [warn] :: 重启暂停写入 | 即时生效 :: 仅按周拆分 |",
    "| 回滚风险 | 低 · 秒级切回 [ok] :: 保留快照 7 天 | 中 · 依赖备份 :: 不自动回写 | 极低 [ok] :: 现有读取兼容 |",
  ].join("\n");

  // 1) Active bound compare: clickable column buttons, Recommended eyebrow on all 3 cols, keycaps 1/2/3, hover cue ↵
  const activeHtml = C.renderCompareBlock(rawCmp, null, {
    entryId: "e42",
    options: ["增量双写灰度迁移", "停机全量一次切换", "维持 JSON 分片"],
    mode: "active",
    pickedIdx: 0,
    blockIdx: 1,
    lastBlockIdx: 1,
  });
  assert.ok(activeHtml.includes('class="md-compare is-compare-opt is-interactive"'), "active bound compare has interactive classes");
  assert.ok(activeHtml.includes('data-cmp-entry="e42"'), "active bound compare exposes data-cmp-entry");
  assert.equal((activeHtml.match(/class="md-cmp-hit"/g) || []).length, 3, "active bound compare renders 3 native column buttons");
  assert.equal((activeHtml.match(/class="md-cmp-eyebrow"/g) || []).length, 3, "all 3 columns share eyebrow track so titles sit level");
  assert.equal((activeHtml.match(/class="md-cmp-hover-cue"/g) || []).length, 3, "interactive columns include hover ↵ cue");
  assert.ok(activeHtml.includes('data-opt="停机全量一次切换" data-entry="e42" data-cmp-idx="2"'), "column 2 binds exact --opt payload");
  assert.equal(activeHtml.includes("md-cmp-sel-check"), false, "active compare does not show selected checkmark");

  // 2) Settled picked compare: column 2 selected with checkmark, 0 clickable buttons
  const settledHtml = C.renderCompareBlock(rawCmp, null, {
    entryId: "e42",
    options: ["增量双写灰度迁移", "停机全量一次切换", "维持 JSON 分片"],
    mode: "settled",
    pickedIdx: 2,
    blockIdx: 1,
    lastBlockIdx: 1,
  });
  assert.ok(settledHtml.includes('class="md-compare is-compare-opt is-settled has-picked"'), "settled picked compare marks settled + has-picked");
  assert.equal((settledHtml.match(/class="md-cmp-hit"/g) || []).length, 0, "settled compare must have zero clickable buttons");
  assert.equal((settledHtml.match(/is-selected/g) || []).length, 1, "settled compare highlights exactly one selected column");
  assert.equal((settledHtml.match(/class="md-cmp-sel-check"/g) || []).length, 1, "selected column renders checkmark icon");
  assert.equal(settledHtml.includes("md-cmp-hover-cue"), false, "settled compare omits hover cue");

  // 3) Standalone readonly compare (no --opt): no buttons, no interactive class
  const roHtml = C.renderCompareBlock(rawCmp, null, null);
  assert.ok(roHtml.includes('class="md-compare"'), "standalone compare uses clean readonly class");
  assert.equal(roHtml.includes("md-cmp-hit"), false, "standalone compare has no clickable buttons");

  // 4) Plan count meta helper
  const mdText = "先看对比：\n\n` + "```compare" + `\n" + rawCmp + "\n` + "```" + `\n";
  assert.deepEqual({ ...C.countComparePlansMetaInText(mdText) }, { plans: 3, blocks: 1 });
}

// ── B. Topbar subtraction fitTopbarTopics() dynamic width fitting ──
{
  function makeMockEl(cls, width, extra = {}) {
    const classes = new Set(String(cls || "").split(/\s+/).filter(Boolean));
    const el = {
      className: cls,
      hidden: false,
      dataset: { ...(extra.dataset || {}) },
      children: extra.children || [],
      style: {
        _map: new Map(),
        setProperty(k, v) { this._map.set(k, v); },
        removeProperty(k) { this._map.delete(k); },
      },
      classList: {
        contains: (c) => classes.has(c),
        add: (c) => classes.add(c),
        remove: (c) => classes.delete(c),
        toggle: (c, v) => (v ? classes.add(c) : classes.delete(c)),
      },
      getBoundingClientRect: () => {
        const l = typeof extra.left === "function" ? extra.left() : (extra.left ?? 0);
        const w = typeof width === "function" ? width() : width;
        return { left: l, right: l + w, width: w };
      },
      closest: extra.closest || (() => null),
      querySelector: extra.querySelector || (() => null),
    };
    return el;
  }

  let headW = 1140;
  let cssMaxW = 388; // 1440px with Notes open
  const leftPill = makeMockEl("hdr-btn", 82, { left: 20 });
  const rightActs = makeMockEl("d-head-acts", 92, { left: () => headW - 112 });
  const dHead = makeMockEl("d-head", () => headW, {
    left: 0,
    querySelector: (s) => (s === "#collie-head-btn" ? leftPill : s === ".d-head-acts" ? rightActs : null),
  });
  const tcMainBtn = makeMockEl("tc-seg-item tc-main-item is-selected", 56);
  const tcTodayBtn = makeMockEl("tc-seg-item tc-today-item", 56);
  const tcMainSep = makeMockEl("tc-sep", 1);
  const tcAnchorsEl = makeMockEl("tc-anchors", 120, { children: [tcMainBtn, tcTodayBtn, tcMainSep] });
  const p1 = makeMockEl("tc-seg-item tc-pin-item", 112);
  const p2 = makeMockEl("tc-seg-item tc-pin-item", 104);
  const p3 = makeMockEl("tc-seg-item tc-pin-item", 108);
  const p4 = makeMockEl("tc-seg-item tc-pin-item", 102);
  const tcRecentSep = makeMockEl("tc-sep tc-recent-sep", 1);
  const tcTrackEl = makeMockEl("tc-track", 300, { children: [p1, p2, p3, p4, tcRecentSep] });
  const tsbEl = makeMockEl("topic-crumb", 360, {
    left: () => headW / 2 - 140 - 180,
    closest: (s) => (s === ".d-head" ? dHead : null),
  });

  const fitSrc = [
    extractFn(appSrc, "_clearTopbarFitHides"),
    extractFn(appSrc, "_evalCssLenExpr"),
    extractFn(appSrc, "_resolveTopbarCssMaxW"),
    extractFn(appSrc, "fitTopbarTopics"),
    "({ _evalCssLenExpr, _resolveTopbarCssMaxW, fitTopbarTopics })",
  ].join("\n");
  let stoppedAnims = 0;
  const fakeAnimMap = new Map();
  let curMaxWidthExpr = cssMaxW + "px";
  const ctx = {
    tsbEl, tcTrackEl, tcAnchorsEl, tcMainSep, tcRecentSep,
    tsbRenameState: null, _tcDrag: null,
    _tcItemAnims: fakeAnimMap,
    _stopTcItemAnims: () => { stoppedAnims++; fakeAnimMap.clear(); },
    narrow: () => false,
    _syncTcTrackFade: () => {},
    getComputedStyle: () => ({ position: "absolute", maxWidth: curMaxWidthExpr }),
  };
  const { _evalCssLenExpr, _resolveTopbarCssMaxW, fitTopbarTopics } = vm.runInNewContext(fitSrc, ctx);

  // Case 1: Notes open at 1440px with realistic Chromium min(...) maxWidth string (parseFloat -> NaN!)
  curMaxWidthExpr = "min(100%, 780px, 384px)";
  assert.equal(_evalCssLenExpr(curMaxWidthExpr, 1140), 384, "_evalCssLenExpr resolves nested min(...) px/pct values");
  assert.equal(_resolveTopbarCssMaxW(tsbEl, 1140, { position: "relative", maxWidth: curMaxWidthExpr }), 384, "_resolveTopbarCssMaxW handles min(...) without NaN");
  // Simulate live FLIP transform active from previous pin -> must cancel before measuring
  fakeAnimMap.set(p1, { cancel() {} });
  const r1 = fitTopbarTopics();
  assert.equal(stoppedAnims, 1, "fitTopbarTopics must cancel active _tcItemAnims before reading layout");
  assert.deepEqual([p1.hidden, p2.hidden, p3.hidden, p4.hidden], [false, false, true, true], "Notes open fits exactly 2 complete topics");
  assert.equal(p3.dataset.tcFitHide, "1");
  assert.equal(tcMainSep.hidden, false);
  assert.equal(r1.changed, true);

  // Case 2: Notes closed at 1440px (avail ~708px) -> dynamically expands to all 4 full topics
  curMaxWidthExpr = "min(100%, 724px, 708px)";
  tsbEl.getBoundingClientRect = () => ({ left: headW / 2 - 280, right: headW / 2 + 280, width: 560 });
  fitTopbarTopics();
  assert.deepEqual([p1.hidden, p2.hidden, p3.hidden, p4.hidden], [false, false, false, false], "Notes closed expands to show all 4 full topics");
  assert.equal(p3.dataset.tcFitHide, undefined);

  // Case 3: Notes open again AND user selects previously-hidden 4th topic -> keeps selected p4 + p1 (prefix), hides p2 & p3, reports revealed=[p4]
  curMaxWidthExpr = "min(100%, 780px, 384px)";
  tsbEl.getBoundingClientRect = () => ({ left: headW / 2 - 140 - 180, right: headW / 2 - 140 + 180, width: 360 });
  p4.classList.add("is-selected");
  const r3 = fitTopbarTopics(new Set([p3, p4]));
  assert.deepEqual([p1.hidden, p2.hidden, p3.hidden, p4.hidden], [false, true, true, false], "selected 4th topic is prioritized alongside fitting prefix p1");
  assert.equal(r3.changed, true);
  assert.deepEqual([...r3.revealed], [p4], "fitTopbarTopics reports newly revealed selected pin");

  // Case 4: Overlong single selected topic under min(100%, 780px, 384px) where symW=438px > 384px -> must clamp to 384px budget, not 438px!
  const pLong = makeMockEl("tc-seg-item tc-pin-item is-selected", 320);
  p4.classList.remove("is-selected");
  tcTrackEl.children = [p1, pLong, tcRecentSep];
  tsbEl.getBoundingClientRect = () => ({ left: headW / 2 - 140 - 192, right: headW / 2 - 140 + 192, width: 384 });
  fitTopbarTopics();
  assert.equal(pLong.classList.contains("is-fit-single"), true, "overlong selected pin activates is-fit-single clamp against resolved 384px maxWidth");
  const singleMaxVal = parseInt(tsbEl.style._map.get("--tc-fit-single-max") || "0", 10);
  assert.ok(singleMaxVal > 0 && singleMaxVal <= 260, "singleMax must honor 384px resolved max-width (got " + singleMaxVal + "px)");

  // Case 5: tcRecentSep (9px) strictly budgeted inside real-DOM scrollWidth overflow guard
  const pPerm = makeMockEl("tc-seg-item tc-pin-item", 112);
  const pRec = makeMockEl("tc-seg-item tc-pin-item is-temp is-recent", 122);
  tcTrackEl.children = [pPerm, tcRecentSep, pRec];
  Object.defineProperty(tcTrackEl, "clientWidth", { configurable: true, get: () => 240 });
  Object.defineProperty(tcTrackEl, "scrollWidth", {
    configurable: true,
    get: () => {
      let sum = 0;
      if (!pPerm.hidden) sum += 112;
      if (!tcRecentSep.hidden) sum += 9;
      if (!pRec.hidden) sum += 122;
      return sum;
    },
  });
  curMaxWidthExpr = "min(100%, 780px, 600px)";
  fitTopbarTopics();
  assert.equal(pPerm.hidden, false, "permanent pin stays visible");
  assert.equal(pRec.hidden, true, "recent pin drops when adding 9px tcRecentSep pushes scrollWidth (243) > clientWidth (240)");
  assert.equal(tcRecentSep.hidden, true, "tcRecentSep hides cleanly after dropping recent pin");
  assert.ok(tcTrackEl.scrollWidth <= tcTrackEl.clientWidth, "final scrollWidth (" + tcTrackEl.scrollWidth + ") <= clientWidth (" + tcTrackEl.clientWidth + ")");

  // Case 6: Very tight space where 0 unselected pins fit -> hides all pins and hides #tc-main-sep
  delete tcTrackEl.clientWidth;
  delete tcTrackEl.scrollWidth;
  tcTrackEl.children = [p1, p2, p3, p4, tcRecentSep];
  curMaxWidthExpr = "190px";
  fitTopbarTopics();
  assert.deepEqual([p1.hidden, p2.hidden, p3.hidden, p4.hidden], [true, true, true, true], "tight width hides all pins cleanly");
  assert.equal(tcMainSep.hidden, true, "separator hides when 0 pins fit");
}

// ── C. External approval / peer-note / quota-switch compare exclusion guards ──
{
  const guardSrc = [
    cmpSrc,
    extractFn(appSrc, "hasExplicitExternalApproval"),
    extractFn(appSrc, "hasExternalApprovalContext"),
    extractFn(appSrc, "isCompareOptExcluded"),
    extractFn(appSrc, "resolveCompareOptState"),
    "({ isCompareOptExcluded, resolveCompareOptState })",
  ].join("\n");
  const G = vm.runInNewContext(guardSrc, {
    entryPendingNow: () => true,
    dismissedLocal: new Set(),
    pickedReplyOpts: new Set(),
    resolveDecisionInfo: () => null,
  });
  const cmpMd = "请确认：\n\n` + "```compare" + `\n| | 方案 A | 方案 B |\n| --- | --- | --- |\n| 风险 | 低 | 中 |\n` + "```" + `\n";
  const baseEntry = { id: "e10", role: "collie", text: cmpMd, options: ["方案 A", "方案 B"] };
  assert.equal(G.isCompareOptExcluded(baseEntry, [baseEntry]), false, "normal compare --opt entry is eligible");
  assert.equal(G.resolveCompareOptState(baseEntry, 0, [baseEntry])?.mode, "active", "normal compare --opt resolves active");

  const peerNoteEntry = { ...baseEntry, id: "e11", tone: "peer-note" };
  assert.equal(G.isCompareOptExcluded(peerNoteEntry, [peerNoteEntry]), true, "peer-note must be excluded from compare binding");
  assert.equal(G.resolveCompareOptState(peerNoteEntry, 0, [peerNoteEntry]), null, "peer-note must return null compareOpt");

  const quotaSwitchEntry = { ...baseEntry, id: "e12", tone: "quota-switch" };
  assert.equal(G.isCompareOptExcluded(quotaSwitchEntry, [quotaSwitchEntry]), true, "quota-switch must be excluded from compare binding");
  assert.equal(G.resolveCompareOptState(quotaSwitchEntry, 0, [quotaSwitchEntry]), null, "quota-switch must return null compareOpt");

  const directApprovalEntry = { ...baseEntry, id: "e13", approval_action: "forge_comment", approval_target: "PR#42" };
  assert.equal(G.isCompareOptExcluded(directApprovalEntry, [directApprovalEntry]), true, "direct external approval entry must be excluded");
  assert.equal(G.resolveCompareOptState(directApprovalEntry, 0, [directApprovalEntry]), null, "direct external approval must return null compareOpt");

  const refApprovalEntry = { ...baseEntry, id: "e14", re: { entry: "e13" } };
  assert.equal(G.isCompareOptExcluded(refApprovalEntry, [directApprovalEntry, refApprovalEntry]), true, "inherited external approval via e.re.entry must be excluded");
  assert.equal(G.resolveCompareOptState(refApprovalEntry, 1, [directApprovalEntry, refApprovalEntry]), null, "inherited external approval must return null compareOpt");
}

// ── D. Static order & routine green dot contracts ──
const syncBody = extractFn(appSrc, "syncTopbarPinnedDom");
const fitIdx = syncBody.indexOf("fitTopbarTopics(preFitHidden)");
const flipIdx = syncBody.indexOf("if (canFlip && (domMutated || anySepChanged || fitChanged))");
const glideIdx = syncBody.indexOf("_tcGlideThumb(");
assert.ok(fitIdx > 0 && flipIdx > fitIdx && glideIdx > fitIdx, "fitTopbarTopics must run BEFORE FLIP and _tcGlideThumb in syncTopbarPinnedDom");
assert.ok(appSrc.includes("const cmpPlans = isCompareOptExcluded(e, allEntries) ? 0 : countComparePlansInText(e.text);"), "replyOptsSig/Markup must use isCompareOptExcluded guard");
assert.ok(appSrc.includes('if (dotSlot) dotSlot.hidden = dotCls === "online" || dotCls === "running";'), "renderCollieHead hides .chp-dot-slot for routine online/running green dots");
assert.ok(appSrc.includes('hasDot = st === "attn"'), "topbar topic pins render status dot ONLY for attn state");
assert.ok(appSrc.includes('ev.target.closest(".md-cmp-hit[data-opt]")'), "handleQuickOptionClick handles direct compare column button clicks");
`

	appJSPath := filepath.Join(t.TempDir(), "app.js")
	if err := os.WriteFile(appJSPath, []byte(appJS), 0o600); err != nil {
		t.Fatalf("write temp app.js: %v", err)
	}
	i18nPath := filepath.Join(t.TempDir(), "i18n.js")
	if err := os.WriteFile(i18nPath, i18nBytes, 0o600); err != nil {
		t.Fatalf("write temp i18n.js: %v", err)
	}
	cmpJSPath := filepath.Join(t.TempDir(), "19b-compare-primitive.js")
	if err := os.WriteFile(cmpJSPath, cmpJSBytes, 0o600); err != nil {
		t.Fatalf("write temp 19b-compare-primitive.js: %v", err)
	}
	out, err := runNodeScript(t, "", script, appJSPath, i18nPath, cmpJSPath)
	if err != nil {
		t.Fatalf("v055 compare/opt/topbar runtime checks failed: %v\n%s", err, string(out))
	}
}
