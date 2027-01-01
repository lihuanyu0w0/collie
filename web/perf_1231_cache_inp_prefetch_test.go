package web

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPerf1231CacheINPPrefetch verifies P2 (topic-switch deferred offscreen
// materialization + desktop worker drawer Frame-0 mount & incremental hydration)
// and P3-a (inline data-URI favicon eliminating duplicate /icon.svg request +
// post-boot idle Today pre-warm without blocking first paint), plus the 1.20 MiB
// first-screen 5-file gzip budget.
func TestPerf1231CacheINPPrefetch(t *testing.T) {
	t.Parallel()

	// 1. First-screen 5-file gzip budget <= 1.20 MiB (both Best and Default wire).
	gzLen := func(b []byte, level int) int {
		var buf bytes.Buffer
		zw, err := gzip.NewWriterLevel(&buf, level)
		if err != nil {
			t.Fatalf("NewWriterLevel(%d): %v", level, err)
		}
		_, _ = zw.Write(b)
		_ = zw.Close()
		return buf.Len()
	}
	first5 := []string{"index.html", "app.css", "app.js", "icon.svg", "manifest.webmanifest"}
	var totalBest, totalDef int
	for _, name := range first5 {
		b, err := FS.ReadFile(name)
		if err != nil {
			t.Fatalf("FS.ReadFile(%s): %v", name, err)
		}
		totalBest += gzLen(b, gzip.BestCompression)
		totalDef += gzLen(b, gzip.DefaultCompression)
	}
	const budgetBytes = 12 * 1024 * 1024 / 10 // 1.20 MiB
	t.Logf("perf-1231 first-5 gzip: best=%.2f KiB wire=%.2f KiB (limit %.2f KiB)",
		float64(totalBest)/1024, float64(totalDef)/1024, float64(budgetBytes)/1024)
	if totalBest > budgetBytes || totalDef > budgetBytes {
		t.Fatalf("first-5 gzip exceeded 1.20 MiB: best=%.2f KiB wire=%.2f KiB",
			float64(totalBest)/1024, float64(totalDef)/1024)
	}

	// 2. P3-a favicon contract: inline data:image/svg+xml in index.html + docs/demo/index.html
	//    so Chromium never double-fetches /icon.svg as both Image and Other, while <img>
	//    tags still use versioned /icon.svg?v=<hash>.
	servedHTML, err := FS.ReadFile("index.html")
	if err != nil {
		t.Fatalf("FS.ReadFile(index.html): %v", err)
	}
	demoHTML, err := os.ReadFile(filepath.Join("..", "docs", "demo", "index.html"))
	if err != nil {
		t.Fatalf("read docs/demo/index.html: %v", err)
	}
	buildHash := AssetBuildHash(FS)
	if !strings.Contains(string(servedHTML), `<link rel="icon" href="data:image/svg+xml,`) {
		t.Fatalf("served index.html must inline favicon as data:image/svg+xml to prevent duplicate /icon.svg request")
	}
	if strings.Contains(string(servedHTML), `href="/icon.svg`) {
		t.Fatalf("served index.html must not keep <link rel=icon href=/icon.svg...>")
	}
	if !strings.Contains(string(servedHTML), `src="/icon.svg?v=`+buildHash+`"`) {
		t.Fatalf("served index.html must keep versioned src=\"/icon.svg?v=%s\" on <img> marks", buildHash)
	}
	if !strings.Contains(string(demoHTML), `<link rel="icon" href="data:image/svg+xml,`) {
		t.Fatalf("docs/demo/index.html must stay synced with inline data-URI favicon")
	}

	// 3. Runtime VM verification of P2 deferred offscreen topic-switch materialization
	//    and P3-a post-boot Today warm deferral.
	tmpDir := t.TempDir()
	appPath := filepath.Join(tmpDir, "app.js")
	workerPath := filepath.Join(tmpDir, "app-worker.js")
	if err := os.WriteFile(appPath, AppJS(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(workerPath, AppWorkerJS(), 0o600); err != nil {
		t.Fatal(err)
	}

	script := `
"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const appSrc = fs.readFileSync(process.argv[1], "utf8");
const workerSrc = fs.readFileSync(process.argv[2], "utf8");
const demoAppSrc = fs.readFileSync(path.join(process.cwd(), "..", "docs", "demo", "app.js"), "utf8");
const demoWorkerSrc = fs.readFileSync(path.join(process.cwd(), "..", "docs", "demo", "app-worker.js"), "utf8");

// Static parity across web/ and docs/demo/
for (const [label, js] of [["web/app.js", appSrc], ["docs/demo/app.js", demoAppSrc]]) {
  assert.ok(js.includes("function computeSuperSwitchVisibleWindow("), label + ": defines computeSuperSwitchVisibleWindow");
  assert.ok(js.includes("function materializeDeferredSuperRow("), label + ": defines materializeDeferredSuperRow");
  assert.ok(js.includes("function flushDeferredTodayWarmAfterBoot("), label + ": defines flushDeferredTodayWarmAfterBoot");
  assert.ok(js.includes("deferRichHydrate"), label + ": drawThread supports deferRichHydrate");
}
for (const [label, js] of [["web/app-worker.js", workerSrc], ["docs/demo/app-worker.js", demoWorkerSrc]]) {
  assert.ok(js.includes("_openingFrame0"), label + ": openWorkerDrawer defers Frame-0 cached mount");
  assert.ok(js.includes("_openMountRAF"), label + ": cancels pending openMountRAF on switch/close");
}

// Runtime test 1: patchSuperThread + deferOffscreenRange skips calling it.render() on offscreen rows
// and materializeDeferredSuperRow renders them lazily on unpark.
const motionSrc = fs.readFileSync("js/05c-collie-chat-motion.js", "utf8");
const dockSrc = fs.readFileSync("js/15a-drawer-layout-metrics.js", "utf8");
function extractFn(src, sig) {
  const start = src.indexOf(sig);
  if (start < 0) throw new Error("missing " + sig);
  const end = src.indexOf("\n  }", start);
  if (end < 0) throw new Error("unclosed " + sig);
  return src.slice(start, end + 4);
}
{
  const makeNode = (tag = "DIV") => {
    const cls = new Set();
    const children = [];
    const node = {
      tagName: tag,
      nodeType: 1,
      dataset: {},
      style: {},
      parentNode: null,
      children,
      get firstChild() { return children[0] || null; },
      get firstElementChild() { return children[0] || null; },
      get nextElementSibling() {
        if (!this.parentNode) return null;
        const idx = this.parentNode.children.indexOf(this);
        return idx >= 0 ? (this.parentNode.children[idx + 1] || null) : null;
      },
      get className() { return [...cls].join(" "); },
      set className(v) { cls.clear(); String(v || "").split(/\s+/).filter(Boolean).forEach((c) => cls.add(c)); },
      classList: {
        add(...cs) { cs.forEach((c) => c && cls.add(c)); },
        remove(...cs) { cs.forEach((c) => cls.delete(c)); },
        contains(c) { return cls.has(c); },
      },
      appendChild(ch) {
        if (ch._isFrag) {
          for (const c of [...ch.children]) this.appendChild(c);
          ch.children.length = 0;
          return ch;
        }
        if (ch.parentNode) ch.parentNode.removeChild(ch);
        ch.parentNode = this;
        children.push(ch);
        return ch;
      },
      insertBefore(ch, ref) {
        if (ch._isFrag) {
          for (const c of [...ch.children]) this.insertBefore(c, ref);
          ch.children.length = 0;
          return ch;
        }
        if (ch.parentNode) ch.parentNode.removeChild(ch);
        ch.parentNode = this;
        const idx = ref ? children.indexOf(ref) : -1;
        if (idx >= 0) children.splice(idx, 0, ch);
        else children.push(ch);
        return ch;
      },
      removeChild(ch) {
        const idx = children.indexOf(ch);
        if (idx >= 0) children.splice(idx, 1);
        ch.parentNode = null;
        return ch;
      },
      replaceChild(next, old) {
        const idx = children.indexOf(old);
        if (idx < 0) return old;
        old.parentNode = null;
        next.parentNode = this;
        children[idx] = next;
        return old;
      },
    };
    return node;
  };
  const renderCounts = new Map();
  const items = [];
  for (let i = 1; i <= 30; i++) {
    const id = "e" + i;
    items.push({
      key: id,
      entryId: id,
      role: i % 2 === 0 ? "collie" : "user",
      sig: "sig:" + id,
      render: () => {
        renderCounts.set(id, (renderCounts.get(id) || 0) + 1);
        return "<div class=\"say\" data-id=\"" + id + "\">rendered " + id + "</div>";
      },
    });
  }
  const sandbox = {
    performance: { now: () => 0 },
    Date,
    flashEntry: { id: "", until: 0 },
    promotedPendingKeys: new Map(),
    superAnimatedKeys: new Set(),
    markSuperAnimatedKey() {},
    disposeHtmlCardsIn() {},
    carryRichVisualState() {},
    supportsCvHiddenParking: () => true,
    _superPatchTpl: { innerHTML: "", content: { children: [] } },
    parseSuperNode: (html) => {
      const n = makeNode("DIV");
      n.className = "say";
      n._html = html;
      return n;
    },
    document: {
      createElement: (tag) => makeNode(tag.toUpperCase()),
      createDocumentFragment: () => ({ _isFrag: true, children: [], get firstChild() { return this.children[0] || null; }, appendChild(c) { this.children.push(c); return c; } }),
    },
  };
  vm.createContext(sandbox);
  vm.runInContext([
    extractFn(dockSrc, "function computeSuperSwitchVisibleWindow("),
    extractFn(motionSrc, "function stampSuperRowMeta("),
    extractFn(motionSrc, "function canDeferSuperItem("),
    extractFn(motionSrc, "function createDeferredSuperRow("),
    extractFn(motionSrc, "function materializeDeferredSuperRow("),
    extractFn(motionSrc, "function patchSuperThread("),
  ].join("\n\n"), sandbox);

  const box = makeNode("DIV");
  const sc = {};
  const range = sandbox.computeSuperSwitchVisibleWindow(items, sc, { forceBottom: true, atBottom: true });
  assert.ok(range && range.k0 > 0 && range.k1 === 29, "visible window isolates tail rows");
  sandbox.patchSuperThread(box, items, { deferOffscreenRange: range });

  assert.equal(box.children.length, 30, "all 30 rows mounted (placeholders + visible)");
  assert.equal(renderCounts.size, 30 - range.k0, "Frame 0 only invokes it.render() for visible window rows");
  assert.equal(renderCounts.has("e1"), false, "offscreen e1 skipped it.render() on Frame 0");
  assert.equal(renderCounts.has("e30"), true, "visible e30 rendered on Frame 0");
  assert.ok(box.children[0]._collieDeferredItem, "offscreen row holds deferred item descriptor");
  assert.equal(box.children[0].classList.contains("is-layout-parked"), true, "offscreen row starts parked");

  // Materialize offscreen row lazily on unpark
  const real0 = sandbox.materializeDeferredSuperRow(box, box.children[0]);
  assert.equal(renderCounts.get("e1"), 1, "materializeDeferredSuperRow renders offscreen row once");
  assert.equal(box.children[0], real0, "placeholder swapped in place with real node");
  assert.equal(box._collieNodes.get("e1"), real0, "nodeMap updated to real node");
  assert.equal(real0._collieDeferredItem, undefined, "materialized node clears deferred item");
}

// Runtime test 1b: R1 blind-review P0 + P1 + P2 regressions:
//   - P0: flushParkedSuperRows(true) must NOT blank _collieDeferredItem; discardDeferred removes from DOM & _collieNodes
//   - P1: parkOffscreenSuperRows toUnpark materializes deferred rows and hydrates rich + messageActions
//   - P2: focusTargetId centers visible window, tail maxN >= 14, active suggest rows excluded from defer/park
{
  const makeRectNode = (tag = "DIV") => {
    const cls = new Set();
    const children = [];
    const node = {
      tagName: tag,
      nodeType: 1,
      isConnected: true,
      dataset: {},
      style: {},
      parentNode: null,
      children,
      _rect: { top: -500, bottom: -400, height: 100 },
      getBoundingClientRect() { return this._rect; },
      querySelector() { return null; },
      remove() { if (this.parentNode) this.parentNode.removeChild(this); },
      get firstChild() { return children[0] || null; },
      get firstElementChild() { return children[0] || null; },
      get nextElementSibling() {
        if (!this.parentNode) return null;
        const idx = this.parentNode.children.indexOf(this);
        return idx >= 0 ? (this.parentNode.children[idx + 1] || null) : null;
      },
      get className() { return [...cls].join(" "); },
      set className(v) { cls.clear(); String(v || "").split(/\s+/).filter(Boolean).forEach((c) => cls.add(c)); },
      classList: {
        add(...cs) { cs.forEach((c) => c && cls.add(c)); },
        remove(...cs) { cs.forEach((c) => cls.delete(c)); },
        contains(c) { return cls.has(c); },
      },
      appendChild(ch) {
        if (ch._isFrag) {
          for (const c of [...ch.children]) this.appendChild(c);
          ch.children.length = 0;
          return ch;
        }
        if (ch.parentNode) ch.parentNode.removeChild(ch);
        ch.parentNode = this;
        ch.isConnected = true;
        children.push(ch);
        return ch;
      },
      insertBefore(ch, ref) {
        if (ch._isFrag) {
          for (const c of [...ch.children]) this.insertBefore(c, ref);
          ch.children.length = 0;
          return ch;
        }
        if (ch.parentNode) ch.parentNode.removeChild(ch);
        ch.parentNode = this;
        ch.isConnected = true;
        const idx = ref ? children.indexOf(ref) : -1;
        if (idx >= 0) children.splice(idx, 0, ch);
        else children.push(ch);
        return ch;
      },
      removeChild(ch) {
        const idx = children.indexOf(ch);
        if (idx >= 0) children.splice(idx, 1);
        ch.parentNode = null;
        ch.isConnected = false;
        return ch;
      },
      replaceChild(next, old) {
        const idx = children.indexOf(old);
        if (idx < 0) return old;
        old.parentNode = null;
        old.isConnected = false;
        next.parentNode = this;
        next.isConnected = true;
        children[idx] = next;
        return old;
      },
    };
    return node;
  };
  const box = makeRectNode("DIV");
  const sc = {
    clientHeight: 800, clientWidth: 720, scrollTop: 400, scrollHeight: 4000,
    getBoundingClientRect: () => ({ top: 0, bottom: 800, height: 800 }),
    addEventListener() {}, removeEventListener() {},
  };
  const hydratedCalls = [];
  const actionCalls = [];
  const sandbox = {
    view: "collie",
    todayViewActive: false,
    superSearchOpen: false,
    anchorWin: null,
    collieScrolling: false,
    collieTouchActive: false,
    collieSmoothScroll: false,
    programmaticScrollUntil: 0,
    innerHeight: 800,
    intModal: null,
    performance: { now: () => 0 },
    Date,
    flashEntry: { id: "", until: 0 },
    promotedPendingKeys: new Map(),
    superAnimatedKeys: new Set(),
    _parkedSuperRows: [],
    _parkedSuperScroller: null,
    _parkedSuperOnScroll: null,
    _parkedSuperTimer: 0,
    _parkedSuperGen: 0,
    _parkedThemeDirty: false,
    _parkedScrollKeep: false,
    _parkedAboveSettled: false,
    _parkedAtScrollTop: -1,
    _unparkTightBufOnce: false,
    _parkedHydrateFn: null,
    _defaultSuperRowHydrateFn: (nodes) => { hydratedCalls.push(...nodes); actionCalls.push(...nodes); },
    _inUnparkSuperRows: false,
    ScrollController: {
      smoothScrolling: false, readingPosition: { atBottom: true, scrollTop: 400 },
      isStickyBottom: () => true, snapToBottom() {}, writeTop() {}, rememberReadingPosition() {},
    },
    $: (sel) => (sel === "#super-thread" ? box : sel === "#v-collie" ? { hidden: false, classList: { contains: () => false } } : null),
    viewScroller: () => sc,
    isLayoutGliding: () => false,
    isCollieAutoScrollLocked: () => false,
    isCollieNearBottom: () => true,
    hasMountedHtmlCardIn: () => false,
    markProgrammaticScroll() {},
    cancelParkedSuperTimer() {},
    unbindParkedSuperScroll() { sandbox._parkedSuperScroller = null; },
    hydrateRichNodes: (_b, nodes) => hydratedCalls.push(...nodes),
    messageActions: { hydrate: (nodes) => actionCalls.push(...nodes) },
    markSuperAnimatedKey() {},
    disposeHtmlCardsIn() {},
    carryRichVisualState() {},
    supportsCvHiddenParking: () => true,
    _superPatchTpl: { innerHTML: "", content: { children: [] } },
    parseSuperNode: (html) => {
      const n = makeRectNode("DIV");
      n.className = "say";
      n._html = html;
      return n;
    },
    document: {
      createElement: (tag) => makeRectNode(tag.toUpperCase()),
      createDocumentFragment: () => ({ _isFrag: true, children: [], get firstChild() { return this.children[0] || null; }, appendChild(c) { this.children.push(c); return c; } }),
    },
    setTimeout: () => 1,
    clearTimeout() {},
  };
  vm.createContext(sandbox);
  vm.runInContext([
    extractFn(dockSrc, "function unparkSuperRowBatch("),
    extractFn(dockSrc, "function unparkNearViewportRows("),
    extractFn(dockSrc, "function flushParkedSuperRows("),
    extractFn(dockSrc, "function bindParkedSuperScroll("),
    extractFn(dockSrc, "function commitParkedList("),
    extractFn(dockSrc, "function computeSuperSwitchVisibleWindow("),
    extractFn(dockSrc, "function preParkSuperRowsForSwitch("),
    extractFn(dockSrc, "function parkOffscreenSuperRows("),
    extractFn(dockSrc, "function scheduleUnparkSuperRows("),
    extractFn(motionSrc, "function stampSuperRowMeta("),
    extractFn(motionSrc, "function canDeferSuperItem("),
    extractFn(motionSrc, "function createDeferredSuperRow("),
    extractFn(motionSrc, "function materializeDeferredSuperRow("),
    extractFn(motionSrc, "function patchSuperThread("),
  ].join("\n\n"), sandbox);

  // Build 26 short items including an active suggest item at index 2 (e3)
  const items = [];
  for (let i = 1; i <= 26; i++) {
    const id = "e" + i;
    const isSuggest = i === 3;
    items.push({
      key: id,
      entryId: id,
      role: isSuggest ? "collie" : "event",
      entry: isSuggest ? { id, suggest: "Proceed with next batch" } : null,
      sig: "sig:" + id,
      render: () => "<div class=\"say\" data-id=\"" + id + "\">body-" + id + "</div>",
    });
  }

  // P2: tail maxN >= 14 on short rows (26 * 40px -> budget 920px stops at maxN=14)
  const tailRange = sandbox.computeSuperSwitchVisibleWindow(items, sc, { forceBottom: true, atBottom: true });
  assert.ok(tailRange, "tail range computed");
  assert.equal(items.length - tailRange.k0, 14, "tail window keeps at least 14 short rows for 2912fbc1 suggest lookback");

  // P2: focusTargetId centers visible window around e5 instead of tail
  const focusRange = sandbox.computeSuperSwitchVisibleWindow(items, sc, { forceBottom: false, atBottom: true, opts: { focusTargetId: "e5" } });
  assert.ok(focusRange && focusRange.k0 <= 4 && focusRange.k1 >= 4 && focusRange.k1 < 25, "focusTargetId centers visible window around e5");

  // Mount with tailRange: e3 (active suggest) MUST NOT be deferred despite index < k0!
  sandbox.patchSuperThread(box, items, { deferOffscreenRange: tailRange });
  assert.equal(box.children[2]._collieDeferredItem, undefined, "active suggest item e3 must never be deferred");
  assert.equal(box.children[2]._collieHasSuggest, true, "active suggest item stamped _collieHasSuggest");
  assert.ok(box.children[0]._collieDeferredItem, "non-suggest offscreen e1 starts deferred");
  assert.equal(box.children[0].classList.contains("is-layout-parked"), true, "e1 starts parked");

  // P0 (leave-view path): flushParkedSuperRows(true) must NOT blank _collieDeferredItem or unpark deferred shells!
  sandbox.flushParkedSuperRows(true);
  assert.ok(box.children[0]._collieDeferredItem, "flushParkedSuperRows(true) preserves _collieDeferredItem");
  assert.equal(box.children[0].classList.contains("is-layout-parked"), true, "flushParkedSuperRows(true) keeps deferred row parked");
  assert.ok(sandbox._parkedSuperRows.includes(box.children[0]), "deferred row stays tracked for unparkNearViewportRows on view return");

  // P1: parkOffscreenSuperRows when deferred row e1 moves into viewport must materialize + hydrate it!
  box.children[0]._rect = { top: 100, bottom: 260, height: 160 };
  for (let i = 1; i < box.children.length; i++) {
    box.children[i]._rect = { top: 3000 + i * 100, bottom: 3080 + i * 100, height: 80 };
  }
  hydratedCalls.length = 0;
  actionCalls.length = 0;
  sandbox.parkOffscreenSuperRows(sc, { minRows: 10 });
  assert.equal(box.children[0]._collieDeferredItem, undefined, "parkOffscreenSuperRows toUnpark materializes deferred e1");
  assert.equal(box.children[0].classList.contains("is-layout-parked"), false, "e1 unparked after materialization");
  assert.ok(box.children[0]._html && box.children[0]._html.includes("body-e1"), "e1 holds real rendered body, not 0px empty shell");
  assert.ok(hydratedCalls.includes(box.children[0]), "e1 received rich hydration on toUnpark");
  assert.ok(actionCalls.includes(box.children[0]), "e1 received messageActions hydration on toUnpark");
  assert.equal(box.children[2].classList.contains("is-layout-parked"), false, "parkOffscreenSuperRows never parks active suggest row e3");

  // P0 (re-render discard path): discardDeferred removes remaining deferred placeholders (e.g. e7 outside padRows=4) from DOM & _collieNodes cleanly.
  assert.ok(box.children[6]._collieDeferredItem, "e7 (outside padRows) is still deferred");
  sandbox.flushParkedSuperRows({ skipScrollAdjust: true, discardDeferred: true });
  assert.equal(box._collieNodes.has("e7"), false, "discardDeferred removes deferred key from _collieNodes");
  // Re-patching with overlapping keys must re-render e7 cleanly (never blank reuse) and materialize any surviving deferred row!
  sandbox.patchSuperThread(box, items, {});
  const e7Node = box._collieNodes.get("e7");
  assert.ok(e7Node && e7Node._html && e7Node._html.includes("body-e7"), "re-patch after discardDeferred renders real e7 node");
  assert.equal(e7Node._collieDeferredItem, undefined, "re-patched e7 is fully materialized");
}

// Runtime test 1c: R1 blind-review P1 worker drawer backfill freeze + close restore/cancel checks
const wdSrc = fs.readFileSync("js/18d-worker-drawer-history-stream.js", "utf8") + "\n" + fs.readFileSync("js/18e-worker-drawer-lifecycle.js", "utf8");
{
  const drawCalls = [];
  const rafQ = [];
  const timerQ = [];
  const cancelled = { idle: 0, raf: 0, timer: 0 };
  const makeTurn = (parked) => {
    const cls = new Set(parked ? ["turn", "is-layout-parked"] : ["turn"]);
    return {
      style: { containIntrinsicBlockSize: parked ? "280px" : "" },
      classList: {
        add(c) { cls.add(c); },
        remove(c) { cls.delete(c); },
        contains(c) { return cls.has(c); },
      },
    };
  };
  const orphanTurn = makeTurn(true);
  const trackedTurn = makeTurn(true);
  const wdThreadEl = {
    _sig: "",
    children: [orphanTurn, trackedTurn, makeTurn(false)],
    querySelector: () => null,
    classList: { contains: () => false },
    innerHTML: "",
  };
  const wdDrawer = { _openingFrame0: true, _openMountRAF: 0, _openMountTimer: 0, _onDesktopGlideSettled: null };
  const sandbox = {
    __S: { _drawerGlideState: { drawerEl: wdDrawer, kind: "open" } },
    wdDrawer,
    wdThreadEl,
    wdLastStatusCtx: null,
    SKELETON: "<div class=\"thread-skel\"></div>",
    _wdParkedTurns: [trackedTurn],
    _wdUnparkTimer: 0,
    _wdUnparkIdleId: 7,
    _wdUnparkGen: 0,
    _wdUnparkScrollBound: null,
    isDesktopDrawerViewport: () => true,
    isWdSheetPrepping: () => false,
    isWdSlidePending: () => false,
    wdMobileTailGroups: () => 8,
    wdDesktopTailGroups: () => 2,
    drawThread: (_msgs, el, _empty, opts) => {
      el._chunking = true;
      drawCalls.push(opts);
    },
    requestAnimationFrame: (fn) => { rafQ.push(fn); return rafQ.length; },
    cancelAnimationFrame: () => { cancelled.raf++; },
    cancelIdleCallback: () => { cancelled.idle++; },
    setTimeout: (fn) => { timerQ.push(fn); return timerQ.length; },
    clearTimeout: () => { cancelled.timer++; },
  };
  vm.createContext(sandbox);
  vm.runInContext([
    extractFn(wdSrc, "function cancelWdTurnUnpark("),
    extractFn(wdSrc, "function cancelWdOpenMount("),
    extractFn(wdSrc, "function mountWdThread("),
  ].join("\n\n"), sandbox);

  // Start mountWdThread while desktop glide is open on Frame 0, then settle glide BEFORE Frame-1 callback runs.
  const msgs = Array.from({ length: 10 }, (_, i) => ({ id: "m" + i }));
  sandbox.mountWdThread(msgs, "empty", { cacheKey: "k1", rawSig: "s1" });
  assert.equal(drawCalls.length, 0, "Frame 0 deferred mount waits for post-paint");
  // If a newer live mount arrives before Frame 1 runs, it cancels the pending Frame-0 mount so stale cache never overwrites it.
  wdDrawer._openingFrame0 = false;
  sandbox.mountWdThread(msgs, "empty", { cacheKey: "k1-live", rawSig: "s-live" });
  assert.equal(drawCalls.length, 1, "live mount renders immediately once _openingFrame0 is false");
  assert.equal(cancelled.raf, 1, "live mount cancels pending Frame-0 rAF");
  assert.equal(wdDrawer._openMountRAF, 0, "pending Frame-0 rAF handle cleared");
  rafQ.length = 0;
  timerQ.length = 0;
  drawCalls.length = 0;
  wdDrawer._onDesktopGlideSettled = null;
  wdDrawer._openingFrame0 = true;
  sandbox.mountWdThread(msgs, "empty", { cacheKey: "k1", rawSig: "s1" });
  assert.equal(drawCalls.length, 0, "Frame 0 deferred mount waits for post-paint (second open)");
  sandbox.__S._drawerGlideState = null; // glide finished early!
  rafQ.shift()();
  timerQ.shift()();
  assert.equal(drawCalls.length, 1, "post-paint callback mounts thread");
  assert.equal(drawCalls[0].deferBackfill, false, "paintNow re-reads live _drawerGlideState so backfill never stalls when glide already ended");
  assert.equal(wdDrawer._onDesktopGlideSettled, null, "no dead _onDesktopGlideSettled handler registered after glide already ended");

  // cancelWdTurnUnpark({ restore: true }) restores BOTH tracked AND orphaned #wd-thread > .turn.is-layout-parked rows!
  sandbox.cancelWdTurnUnpark({ restore: true });
  assert.equal(trackedTurn.classList.contains("is-layout-parked"), false, "tracked parked turn restored on close");
  assert.equal(orphanTurn.classList.contains("is-layout-parked"), false, "orphaned parked turn restored on close");
  assert.equal(orphanTurn.style.containIntrinsicBlockSize, "", "containIntrinsicBlockSize cleared on restore");
  assert.equal(cancelled.idle, 1, "idle callback cancelled");

  // Static check: closeWorkerDrawer & focusEntryInTopicStage invariants present in both web/ and docs/demo/
  assert.ok(wdSrc.includes("cancelWdTurnUnpark({ restore: true })"), "closeWorkerDrawer restores parked turns on close");
  assert.ok(wdSrc.includes("cancelIdleCallback(wdThreadEl._chunkIdleId)"), "closeWorkerDrawer cancels _chunkIdleId");
  assert.ok(wdSrc.includes("cancelAnimationFrame(wdThreadEl._tailHydrateRAF)"), "closeWorkerDrawer cancels _tailHydrateRAF");
  assert.ok(wdSrc.includes("clearTimeout(wdThreadEl._tailHydrateTimer)"), "closeWorkerDrawer cancels _tailHydrateTimer");
  const nbSrc = fs.readFileSync("js/17f-topic-paging-navigation.js", "utf8");
  assert.ok(nbSrc.includes("focusTargetId: focusMsgId"), "commitTopicFilter forwards focusTargetId on explicit jump");
  assert.ok(nbSrc.includes("unparkNearViewportRows(sc)"), "focusEntryInTopicStage unparks surrounding viewport rows immediately after scrollIntoView");
}

// Runtime test 2: scheduleTodayRefresh defers during bootInFlight (desktop & mobile),
// flushes cleanly after boot into post-paint idle, and enterTodayView cancels deferred warm.
const todaySrc = fs.readFileSync("js/17b-today-view.js", "utf8");
{
  const loadCalls = [];
  const idleCbs = [];
  const rafCbs = [];
  const sandbox = {
    todayPaneEl: {},
    todayViewActive: false,
    todayViewDate: "",
    view: "collie",
    cachePreAuth: false,
    document: { hidden: false },
    bootInFlight: Promise.resolve(),
    _todayIdleWarmTimer: 0,
    _todayIdleWarmIdle: 0,
    _todayIdleWarmRAF: 0,
    _todayBootWarmDeferred: false,
    _todayMobFetchedAt: 0,
    _todayLastSig: "",
    _todayRefreshTimer: 0,
    Date,
    syncTodayMobBar() {},
    isServerTodayYMD: () => true,
    loadTodayView: (d, o) => loadCalls.push({ d, o }),
    requestAnimationFrame: (fn) => { rafCbs.push(fn); return rafCbs.length; },
    cancelAnimationFrame() {},
    requestIdleCallback: (fn) => { idleCbs.push(fn); return idleCbs.length; },
    cancelIdleCallback() {},
    setTimeout: (fn) => { fn(); return 1; },
    clearTimeout() {},
  };
  vm.createContext(sandbox);
  vm.runInContext([
    extractFn(todaySrc, "function clearTodayIdleWarm("),
    extractFn(todaySrc, "function scheduleTodayIdleWarm("),
    extractFn(todaySrc, "function flushDeferredTodayWarmAfterBoot("),
    extractFn(todaySrc, "function scheduleTodayRefresh("),
  ].join("\n\n"), sandbox);

  // During cold boot (bootInFlight truthy): 0 fetches, 0 idle callbacks armed yet.
  sandbox.scheduleTodayRefresh("boot-sig-1");
  assert.equal(loadCalls.length, 0, "cold boot must NOT fetch /api/super/today");
  assert.equal(idleCbs.length, 0, "cold boot must NOT arm idle warm before boot completes");
  assert.equal(sandbox._todayBootWarmDeferred, true, "cold boot records deferred warm flag");

  // After boot completes: flushDeferredTodayWarmAfterBoot waits for 2 rAFs (post-paint) -> idle callback.
  sandbox.bootInFlight = null;
  sandbox.flushDeferredTodayWarmAfterBoot();
  assert.equal(loadCalls.length, 0, "post-boot warm waits for paint frames first");
  assert.equal(rafCbs.length, 1, "first paint rAF queued");
  rafCbs.shift()();
  assert.equal(rafCbs.length, 1, "second post-paint rAF queued");
  rafCbs.shift()();
  assert.equal(idleCbs.length, 1, "idle callback queued after post-paint frames");
  assert.equal(loadCalls.length, 0, "still 0 fetches before idle fires");
  idleCbs.shift()();
  assert.equal(loadCalls.length, 1, "idle phase executes silent /api/super/today pre-warm once");
  assert.equal(loadCalls[0].o.silent, true);

  // If user enters Today manually before post-boot flush, clearTodayIdleWarm cancels deferred warm cleanly.
  sandbox._todayMobFetchedAt = 0;
  sandbox.bootInFlight = Promise.resolve();
  sandbox.scheduleTodayRefresh("boot-sig-2");
  assert.equal(sandbox._todayBootWarmDeferred, true);
  sandbox.clearTodayIdleWarm();
  assert.equal(sandbox._todayBootWarmDeferred, false, "entering Today cancels deferred warm flag");
}
console.log("ALL_PERF_1231_TESTS_OK");
`
	out, err := runNodeScript(t, ".", script, appPath, workerPath)
	if err != nil {
		t.Fatalf("node script failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "ALL_PERF_1231_TESTS_OK") {
		t.Fatalf("missing test completion sentinel:\n%s", out)
	}
}
