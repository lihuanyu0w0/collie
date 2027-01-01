package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPerfP1TopicToday1229ContractsAndRuntime verifies the 12-29 P1 topic-switch
// and mobile Today<->Main fluency fixes across both web/app.js and docs/demo/app.js:
//  1. clearPendingTopicSwitch({ skipScrollRestore: true }) removes .tf-skel with
//     0 scrollTop reads/writes and returns the pre-skeleton departSnap (_hadSkel);
//  2. hasNonEmptySelection() guards sel.toString() behind !sel.isCollapsed, and
//     the document click timestamp toggle short-circuits before selection checks;
//  3. preParkSuperRowsForSwitch pre-parks offscreen rows on Frame 0 without any
//     layout reads, flushParkedSuperRows(true) skips hydrating doomed rows,
//     unparkSuperRowBatch lazily hydrates & passes sc._colliePreW, and
//     parkOffscreenSuperRows({ reuseIfParked: true }) avoids rescanning on rapid toggles;
//  4. computeMobileDrawerState & collectTodayNeedsItems lazily construct
//     buildCollieSessionFilter() only when a live blocked external session exists;
//  5. syncNotebookVisibility blurs activeElement inside #notes-pane before class writes.
func TestPerfP1TopicToday1229ContractsAndRuntime(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	appPath := filepath.Join(tmpDir, "app.js")
	if err := os.WriteFile(appPath, AppJS(), 0o600); err != nil {
		t.Fatalf("write app.js: %v", err)
	}

	script := `
"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

const appSrc = fs.readFileSync(process.argv[1], "utf8");
const demoSrc = fs.readFileSync(path.join(process.cwd(), "..", "docs", "demo", "app.js"), "utf8");
const nbSrc = fs.readFileSync("js/17d-topic-switch-state-popovers.js", "utf8");
const dockSrc = fs.readFileSync("js/15a-drawer-layout-metrics.js", "utf8");
const filesSrc = fs.readFileSync("js/14c-thumbs-gallery-acts.js", "utf8");
const mobTopSrc = fs.readFileSync("js/02c-mobile-topbar-anim.js", "utf8");
const todaySrc = fs.readFileSync("js/17b-today-view.js", "utf8");
const notesSrc = fs.readFileSync("js/16-notebook.js", "utf8");

function extractFn(src, sig) {
  const start = src.indexOf(sig);
  if (start < 0) throw new Error("missing function: " + sig);
  const end = src.indexOf("\n  }", start);
  if (end < 0) throw new Error("unclosed function: " + sig);
  return src.slice(start, end + 4);
}

// 1. Static parity across web/app.js and docs/demo/app.js.
for (const [label, js] of [["web/app.js", appSrc], ["docs/demo/app.js", demoSrc]]) {
  assert.ok(js.includes("function hasNonEmptySelection()"), label + ": defines hasNonEmptySelection()");
  assert.ok(js.includes("function preParkSuperRowsForSwitch(box, sc, ctx, hydrateFn)"), label + ": defines preParkSuperRowsForSwitch()");
  assert.ok(js.includes("const departSnap = clearPendingTopicSwitch({ skipScrollRestore: true });"), label + ": passes skipScrollRestore & departSnap on staged topic commit");
  assert.ok(js.includes("reuseIfParked: true"), label + ": reuses parked rows on rapid Today<->Chat toggles");
  assert.ok(js.includes("if (!skipScrollAdjust && !el._collieRichHydrated)"), label + ": skips hydrating doomed parked rows during flushParkedSuperRows(true)");
  assert.ok(js.includes("sc._colliePreW = scWPre;"), label + ": passes pre-read sc._colliePreW into syncVisibleRichLayoutInSuperThread");
  assert.ok(js.includes("skipLayoutReads: skipTopbarReads"), label + ": propagates skipTopbarReads into syncTopbarPinnedDom");
  assert.ok(js.includes("(isProg || now < programmaticScrollUntil) && !superJumpScrollSawUser"), label + ": fast-paths programmatic scroll in superJump handler");
}

// Static ordering check in 16-notebook.js: blur happens before col.classList / notesPane.hidden writes.
{
  const fn = extractFn(notesSrc, "function syncNotebookVisibility(");
  const blurIdx = fn.indexOf("ae.blur()");
  const notesBtnBlurIdx = fn.indexOf("notesBtn.blur()");
  const classIdx = fn.indexOf('col.classList.toggle("has-notes"');
  assert.ok(blurIdx > 0 && notesBtnBlurIdx > 0 && classIdx > blurIdx && classIdx > notesBtnBlurIdx, "syncNotebookVisibility must blur activeElement & notesBtn before mutating col classes");
}

// Static ordering check in 14-files-lightbox.js: click listener checks hover:none & target before hasNonEmptySelection().
{
  const mark = 'if (!matchMedia("(hover: none)").matches) return;';
  const idx = filesSrc.indexOf(mark);
  assert.ok(idx > 0, "14-files-lightbox.js missing hover:none check in click listener");
  const slice = filesSrc.slice(idx, idx + 1200);
  const msgIdx = slice.indexOf('e.target.closest("#v-collie .msg[data-time]');
  const fastExitIdx = slice.indexOf("if (!m && !_msgShowTimeOpen) return;");
  const selIdx = slice.indexOf("if (hasNonEmptySelection()) return;");
  assert.ok(msgIdx > 0 && fastExitIdx > msgIdx && selIdx > fastExitIdx, "click timestamp handler must short-circuit hover:none & target before selection check");
}

// 2. Runtime VM test: clearPendingTopicSwitch({ skipScrollRestore: true }) skips scrollTop read/write & returns departSnap.
{
  let stReads = 0, stWrites = 0, skelRemoved = 0;
  let curSt = 50;
  const clsSet = new Set(["is-tf-pending"]);
  const box = {
    classList: { remove: (c) => clsSet.delete(c), contains: (c) => clsSet.has(c) },
    parentElement: {
      get scrollTop() { stReads++; return curSt; },
      set scrollTop(v) { stWrites++; curSt = v; },
    },
  };
  const sandbox = {
    pendingTopicSwitch: {
      seq: 7, rootId: "e10", fallbackTopic: "T1", prevRoot: null,
      softTimer: 1, hardTimer: 2,
      skelEl: { remove() { skelRemoved++; } },
      st: 420,
      snap: { atBottom: false, scrollTop: 420, anchorId: "e99" },
      dirty: false, triedKey: "",
    },
    tdRootFetchTried: new Set(),
    tdOpenSeq: 7,
    view: "collie",
    _nbLoadingActive: false,
    _nbTopicHosts: () => [],
    $: (sel) => (sel === "#super-thread" ? box : null),
    clearTimeout: () => {},
    renderSuper: () => {},
  };
  vm.createContext(sandbox);
  vm.runInContext(
    [extractFn(nbSrc, "function setNbLoading("), extractFn(nbSrc, "function clearPendingTopicSwitch(")].join("\n\n"),
    sandbox,
  );
  const depart = sandbox.clearPendingTopicSwitch({ skipScrollRestore: true });
  assert.equal(skelRemoved, 1, "skeleton removed");
  assert.equal(clsSet.has("is-tf-pending"), false, "is-tf-pending removed");
  assert.equal(stReads, 0, "skipScrollRestore must perform 0 scrollTop reads");
  assert.equal(stWrites, 0, "skipScrollRestore must perform 0 scrollTop writes");
  assert.deepEqual(
    { atBottom: depart.atBottom, scrollTop: depart.scrollTop, anchorId: depart.anchorId, _hadSkel: depart._hadSkel },
    { atBottom: false, scrollTop: 420, anchorId: "e99", _hadSkel: true },
    "returns pre-skeleton departSnap tagged with _hadSkel: true",
  );

  // Abort path (without skipScrollRestore) still restores sw.st when scrollTop differs.
  clsSet.add("is-tf-pending");
  sandbox.pendingTopicSwitch = {
    seq: 8, rootId: "e11", fallbackTopic: "T2", prevRoot: null,
    softTimer: 0, hardTimer: 0, skelEl: { remove() {} }, st: 300, snap: null, dirty: false, triedKey: "",
  };
  sandbox.clearPendingTopicSwitch();
  assert.equal(stWrites, 1, "abort path restores sw.st when scrollTop diverged");
  assert.equal(curSt, 300, "abort path restored exact scrollTop");
}

// 3. Runtime VM test: hasNonEmptySelection() never calls sel.toString() when collapsed.
{
  let toStringCalls = 0;
  let fakeSel = { isCollapsed: true, rangeCount: 1, toString() { toStringCalls++; return "x"; } };
  const sandbox = { window: { getSelection: () => fakeSel } };
  vm.createContext(sandbox);
  vm.runInContext(extractFn(filesSrc, "function hasNonEmptySelection("), sandbox);
  assert.equal(sandbox.hasNonEmptySelection(), false, "collapsed selection returns false");
  assert.equal(toStringCalls, 0, "collapsed selection must make 0 sel.toString() calls");
  fakeSel = { isCollapsed: false, rangeCount: 0, toString() { toStringCalls++; return "x"; } };
  assert.equal(sandbox.hasNonEmptySelection(), false, "empty rangeCount returns false");
  assert.equal(toStringCalls, 0, "rangeCount=0 must make 0 sel.toString() calls");
  fakeSel = { isCollapsed: false, rangeCount: 1, toString() { toStringCalls++; return "  hello "; } };
  assert.equal(sandbox.hasNonEmptySelection(), true, "non-empty selection returns true");
  assert.equal(toStringCalls, 1, "non-collapsed selection calls toString() once");
}

// 4. Runtime VM test: preParkSuperRowsForSwitch (0 layout reads), flushParkedSuperRows(true) (0 hydrate),
//    unparkSuperRowBatch (lazy hydrate + pre-read sc._colliePreW), and parkOffscreenSuperRows reuseIfParked.
{
  let layoutReadCount = 0;
  let hydrateCalls = [];
  let actionHydrateCalls = [];
  let syncRichCalls = [];
  let scheduledDelays = [];
  let scrollTopVal = 640;

  function mkRow(id, kind) {
    const cls = new Set([kind]);
    return {
      _collieEntryId: id,
      _collieKey: id,
      _collieSig: "sig:" + id,
      _collieRichHydrated: true,
      _collieRichHydratedSig: "sig:" + id,
      _collieRichSyncW: 0,
      isConnected: true,
      style: { containIntrinsicBlockSize: "" },
      classList: {
        add(...cs) { for (const c of cs) cls.add(c); },
        remove(...cs) { for (const c of cs) cls.delete(c); },
        contains(c) { return cls.has(c); },
      },
      getBoundingClientRect() { layoutReadCount++; return { top: 0, bottom: 200, height: 200 }; },
      get offsetHeight() { layoutReadCount++; return 200; },
    };
  }

  const rows = [];
  for (let i = 1; i <= 20; i++) rows.push(mkRow("e" + i, i % 3 === 0 ? "mine" : "say"));
  const superThread = { children: rows };
  const sc = {
    get clientWidth() { return 1200; },
    get clientHeight() { return 800; },
    get scrollHeight() { return 4000; },
    get scrollTop() { return scrollTopVal; },
    set scrollTop(v) { scrollTopVal = v; },
    getBoundingClientRect() { layoutReadCount++; return { top: 0, bottom: 800, height: 800 }; },
    addEventListener() {},
    removeEventListener() {},
  };

  const sandbox = {
    view: "collie",
    todayViewActive: false,
    superSearchOpen: false,
    anchorWin: null,
    intModal: { open: false },
    collieScrolling: false,
    collieTouchActive: false,
    programmaticScrollUntil: 0,
    CSS: { supports: () => true, escape: (s) => String(s) },
    Document: function FakeDoc() {},
    document: {},
    performance: { now: () => 1000 },
    isIOSWebKit: () => false,
    isLayoutGliding: () => false,
    hasMountedHtmlCardIn: () => false,
    markProgrammaticScroll: () => {},
    isCollieNearBottom: () => true,
    viewScroller: () => sc,
    $: (sel) => (sel === "#super-thread" ? superThread : sel === "#v-collie" ? { hidden: false, classList: { contains: () => false } } : null),
    ScrollController: {
      readingPosition: { atBottom: true, scrollTop: 640 },
      isStickyBottom: () => true,
      snapToBottom: () => {},
      writeTop: () => {},
      rememberReadingPosition: () => {},
    },
    hydrateRichNodes: (_host, nodes) => hydrateCalls.push(nodes.map((n) => n._collieEntryId)),
    messageActions: { hydrate: (nodes) => actionHydrateCalls.push(nodes.map((n) => n._collieEntryId)) },
    syncVisibleRichLayoutInSuperThread: (_host, scArg, _all, nodes) => syncRichCalls.push({ preW: scArg._colliePreW, ids: nodes.map((n) => n._collieEntryId) }),
    flushSuperJumpAfterThemeOrUnpark: () => {},
    setTimeout: () => 1,
    clearTimeout: () => {},
  };

  vm.createContext(sandbox);
  vm.runInContext(
    [
      "let _parkedSuperRows = [], _parkedSuperTimer = 0, _parkedSuperGen = 0, _parkedSuperScroller = null, _parkedSuperOnScroll = null;",
      "var _parkedAtScrollTop = -1, _unparkTightBufOnce = false, _parkedHydrateFn = null;",
      "let _inUnparkSuperRows = false, _parkedScrollKeep = false, _parkedThemeDirty = false, _parkedAboveSettled = false;",
      "function cancelParkedSuperTimer() { _parkedSuperTimer = 0; }",
      "function unbindParkedSuperScroll() { _parkedSuperScroller = null; _parkedSuperOnScroll = null; }",
      "function queueThemeSettleClear() {}",
      "function scheduleUnparkSuperRows(_sc, opts) { scheduledDelays.push(opts?.delayMs ?? -1); }",
      extractFn(dockSrc, "function supportsCvHiddenParking("),
      extractFn(dockSrc, "function bindParkedSuperScroll("),
      extractFn(dockSrc, "function commitParkedList("),
      extractFn(dockSrc, "function unparkSuperRowBatch("),
      extractFn(dockSrc, "function flushParkedSuperRows("),
      extractFn(dockSrc, "function preParkSuperRowsForSwitch("),
      extractFn(dockSrc, "function parkOffscreenSuperRows("),
      "function _getParkedState() { return { count: _parkedSuperRows.length, tight: _unparkTightBufOnce, atSt: _parkedAtScrollTop }; }",
    ].join("\n\n"),
    Object.assign(sandbox, { scheduledDelays }),
  );

  // 4a. Bottom-landing switch pre-parks head rows with 0 layout reads.
  const hydrateCb = (nodes) => { sandbox.hydrateRichNodes(superThread, nodes); sandbox.messageActions.hydrate(nodes); };
  const didPark = sandbox.preParkSuperRowsForSwitch(superThread, sc, { forceBottom: true, atBottom: true }, hydrateCb);
  assert.equal(didPark, true, "preParkSuperRowsForSwitch parks offscreen head rows");
  assert.equal(layoutReadCount, 0, "preParkSuperRowsForSwitch must perform 0 layout reads");
  assert.equal(rows[0].classList.contains("is-layout-parked"), true, "head row parked");
  assert.equal(rows[0]._collieRichHydrated, false, "parked head row marked for deferred hydration");
  assert.equal(rows[19].classList.contains("is-layout-parked"), false, "tail row stays unparked on Frame 0");
  assert.equal(rows[19]._collieRichHydrated, true, "tail row stays hydrated on Frame 0");
  assert.equal(scheduledDelays[0], 450, "deferred unpark scheduled with 450ms delay");

  // 4b. Unparking a batch lazily hydrates unhydrated rows & passes sc._colliePreW=1200.
  sandbox.unparkSuperRowBatch(sc, [rows[0], rows[1]], false);
  assert.equal(rows[0]._collieRichHydrated, true, "unparked row hydrated");
  assert.equal(JSON.stringify(hydrateCalls), JSON.stringify([["e1", "e2"]]), "hydrateRichNodes called once for newly unparked rows");
  assert.equal(JSON.stringify(actionHydrateCalls), JSON.stringify([["e1", "e2"]]), "messageActions.hydrate called once for newly unparked rows");
  assert.equal(syncRichCalls.length, 1, "syncVisibleRichLayoutInSuperThread invoked");
  assert.equal(syncRichCalls[0].preW, 1200, "sc._colliePreW passed to syncVisibleRichLayoutInSuperThread");
  assert.equal(sc._colliePreW, 0, "sc._colliePreW cleared after unparkSuperRowBatch");

  // 4c. flushParkedSuperRows(true) skips hydrating doomed rows.
  hydrateCalls.length = 0;
  actionHydrateCalls.length = 0;
  sandbox.flushParkedSuperRows(true);
  assert.equal(hydrateCalls.length, 0, "flushParkedSuperRows(true) must NOT hydrate doomed rows");
  assert.equal(actionHydrateCalls.length, 0, "flushParkedSuperRows(true) must NOT hydrate actions on doomed rows");
  assert.equal(rows.some((r) => r.classList.contains("is-layout-parked")), false, "all rows unparked after flush");

  // 4d. Anchor-restore switch keeps anchor row unparked while parking rows far away.
  for (const r of rows) r._collieRichHydrated = true;
  layoutReadCount = 0;
  const didAnchorPark = sandbox.preParkSuperRowsForSwitch(superThread, sc, {
    forceBottom: false, atBottom: false, holdRestore: { atBottom: false, anchorId: "e10" },
  }, hydrateCb);
  assert.equal(didAnchorPark, true, "anchor restore pre-parks offscreen rows");
  assert.equal(layoutReadCount, 0, "anchor restore pre-park performs 0 layout reads");
  assert.equal(rows[9].classList.contains("is-layout-parked"), false, "anchor row e10 stays unparked");
  assert.equal(rows[0].classList.contains("is-layout-parked"), true, "distant top row e1 parked");
  assert.equal(rows[19].classList.contains("is-layout-parked"), true, "distant bottom row e20 parked");

  // 4e. reuseIfParked fast path avoids rescanning getBoundingClientRect when scrollTop unchanged.
  sandbox._parkedAtScrollTop = 640;
  layoutReadCount = 0;
  const reused = sandbox.parkOffscreenSuperRows(sc, { minRows: 12, tightBuf: true, keepDuringScroll: true, reuseIfParked: true });
  assert.equal(reused, true, "reuseIfParked succeeds when parked rows exist at same scrollTop");
  assert.equal(layoutReadCount, 0, "reuseIfParked performs 0 getBoundingClientRect calls");
}

// 5. Runtime VM test: lazy buildCollieSessionFilter() in computeMobileDrawerState & collectTodayNeedsItems.
{
  let filterBuilds = 0;
  const extSessions = Array.from({ length: 40 }, (_, i) => ({ id: "x" + i, live: true, status: "working" }));
  const sandbox = {
    state: { agents: [] },
    ext: extSessions,
    getExtSessions: () => extSessions,
    countLiveBusyTasks: () => 0,
    sup: { entries: [], topics: [], pending: [] },
    busyReplyOpts: new Set(),
    _todayNeedsBatchDepth: 0,
    _todayNeedsBatchVal: null,
    _todayData: null,
    isCollieOwned: () => false,
    effectiveAgentStatus: () => "working",
    isAgentPendingAskVisible: () => false,
    pqAsksMap: () => new Map(),
    blockedAskPendingItems: () => [],
    activePending: () => [],
    chatEntries: () => [],
    buildCollieSessionFilter: () => { filterBuilds++; return { isCollieExternal: () => false }; },
    extName: (e) => e.id,
    engineDisplayName: () => "eng",
    tilde: (s) => s,
    toValidTs: () => 0,
    tx: (_k, d) => d || "",
    activeTopicCountForNav: () => 0,
    unifiedPendingCount: () => 0,
  };
  vm.createContext(sandbox);
  vm.runInContext(
    [
      extractFn(mobTopSrc, "function computeMobileDrawerState("),
      extractFn(todaySrc, "function collectTodayNeedsItems("),
    ].join("\n\n"),
    sandbox,
  );
  sandbox.computeMobileDrawerState();
  sandbox.collectTodayNeedsItems();
  assert.equal(filterBuilds, 0, "0 buildCollieSessionFilter() calls when no live external session is blocked");

  extSessions.push({ id: "xb1", live: true, status: "blocked", kind: "codex" });
  const dr = sandbox.computeMobileDrawerState();
  const needs = sandbox.collectTodayNeedsItems();
  assert.equal(filterBuilds, 2, "buildCollieSessionFilter() invoked lazily when a live blocked external session exists");
  assert.equal(dr.dotKind, "warn", "blocked stray external session sets warn dotKind");
  assert.equal(needs.length, 1, "blocked stray external session surfaced in Today needs");
}

console.log("ALL_PERF_P1_TOPIC_TODAY_1229_TESTS_OK");
`

	out, err := runNodeScript(t, ".", script, appPath)
	if err != nil {
		t.Fatalf("node script failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "ALL_PERF_P1_TOPIC_TODAY_1229_TESTS_OK") {
		t.Fatalf("missing test completion sentinel:\n%s", out)
	}
}
