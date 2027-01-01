package web

import (
	"os"
	"path/filepath"
	"testing"
)

// TestPerfP2TopicTheme1226Contracts verifies the two 12-25 P2 fixes:
//  1. clearPendingTopicSwitch skips redundant #super-thread lookups,
//     is-tf-pending removals, scrollTop writes, and setNbLoading DOM sweeps.
//  2. Theme-dirty unpark drains 1 row per idle tick and coalesces
//     is-theme-settle class removal onto a single requestAnimationFrame.
func TestPerfP2TopicTheme1226Contracts(t *testing.T) {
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

function extractFn(src, sig) {
  const start = src.indexOf(sig);
  if (start < 0) throw new Error("missing function: " + sig);
  const end = src.indexOf("\n  }", start);
  if (end < 0) throw new Error("unclosed function: " + sig);
  return src.slice(start, end + 4);
}

// 1. Static parity across web/app.js and docs/demo/app.js.
for (const [label, js] of [["web/app.js", appSrc], ["docs/demo/app.js", demoSrc]]) {
  assert.ok(js.includes("if (!sw) return;"), label + ": clearPendingTopicSwitch must early-return when idle");
  assert.ok(js.includes("if (hadSkel) box?.classList?.remove?.(\"is-tf-pending\");"), label + ": only removes is-tf-pending when skeleton existed");
  assert.ok(js.includes("box.parentElement.scrollTop !== sw.st"), label + ": skips redundant scrollTop write");
  assert.ok(js.includes("var _nbLoadingActive = false;"), label + ": tracks _nbLoadingActive in setNbLoading");
  assert.ok(js.includes("function queueThemeSettleClear(els)"), label + ": defines queueThemeSettleClear");
  assert.ok(js.includes("_parkedThemeDirty ? _parkedSuperRows.splice(0, 1) : _parkedSuperRows.splice(0, 3)"), label + ": drains 1 row per tick when theme is dirty");
}

// 2. Runtime VM test for clearPendingTopicSwitch + setNbLoading.
{
  let domQueries = 0;
  let classRemoves = 0;
  let scrollWrites = 0;
  let hostQueries = 0;
  let skelRemoved = 0;
  let clearedTimers = 0;
  let renderCalls = 0;

  const mkClassList = (initial = []) => {
    const set = new Set(initial);
    return {
      add: (c) => set.add(c),
      remove: (c) => {
        if (c === "is-tf-pending") classRemoves++;
        set.delete(c);
      },
      contains: (c) => set.has(c),
    };
  };

  let curScrollTop = 120;
  const parentEl = {
    get scrollTop() { return curScrollTop; },
    set scrollTop(v) { scrollWrites++; curScrollTop = v; },
  };
  const box = {
    classList: mkClassList(["is-tf-pending"]),
    parentElement: parentEl,
  };
  const itemA = {
    dataset: { thPick: "e1", thTopic: "Topic A" },
    classList: mkClassList(),
  };
  const thPopList = {
    querySelectorAll(sel) {
      hostQueries++;
      if (sel === ".th-pop-item.is-loading") return itemA.classList.contains("is-loading") ? [itemA] : [];
      if (sel === ".th-pop-item[data-th-pick]") return [itemA];
      return [];
    },
  };

  const sandbox = {
    pendingTopicSwitch: null,
    tdRootFetchTried: new Set(),
    tdOpenSeq: 1,
    view: "collie",
    thPopList,
    npOtherTopicsListEl: null,
    _nbLoadingActive: false,
    _nbTopicHosts: () => [thPopList],
    normalizeTopicKey: (s) => String(s || "").trim().toLowerCase(),
    $: (sel) => {
      if (sel === "#super-thread") { domQueries++; return box; }
      return null;
    },
    clearTimeout: () => { clearedTimers++; },
    renderSuper: () => { renderCalls++; },
  };
  vm.createContext(sandbox);
  vm.runInContext(
    [
      extractFn(nbSrc, "function setNbLoading("),
      extractFn(nbSrc, "function clearPendingTopicSwitch("),
    ].join("\n\n"),
    sandbox,
  );

  // 2a. Idle clearPendingTopicSwitch() does zero DOM work.
  sandbox.clearPendingTopicSwitch();
  assert.equal(domQueries, 0);
  assert.equal(classRemoves, 0);
  assert.equal(scrollWrites, 0);
  assert.equal(hostQueries, 0);

  // 2b. Empty setNbLoading() when inactive does zero queries.
  sandbox.setNbLoading();
  assert.equal(hostQueries, 0);

  // 2c. Pending switch without skelEl or saved scrollTop skips #super-thread entirely.
  sandbox.tdRootFetchTried.add("e1|e1");
  sandbox.pendingTopicSwitch = { softTimer: 7, triedKey: "e1|e1", skelEl: null, st: -1, dirty: false };
  sandbox.clearPendingTopicSwitch({ cancel: true });
  assert.equal(clearedTimers, 1);
  assert.equal(sandbox.tdRootFetchTried.size, 0);
  assert.equal(sandbox.tdOpenSeq, 2);
  assert.equal(domQueries, 0);
  assert.equal(classRemoves, 0);
  assert.equal(scrollWrites, 0);
  assert.equal(hostQueries, 0);

  // 2d. Active loading pill cleared once, then subsequent empty calls skip queries.
  sandbox.setNbLoading("e1", "Topic A");
  assert.equal(itemA.classList.contains("is-loading"), true);
  assert.equal(sandbox._nbLoadingActive, true);
  const qAfterAdd = hostQueries;
  sandbox.setNbLoading();
  assert.equal(itemA.classList.contains("is-loading"), false);
  assert.equal(sandbox._nbLoadingActive, false);
  assert.ok(hostQueries > qAfterAdd);
  const qAfterClear = hostQueries;
  sandbox.setNbLoading();
  assert.equal(hostQueries, qAfterClear, "second empty setNbLoading must not query DOM");

  // 2e. Skel present + unchanged scrollTop removes skel/class without writing scrollTop.
  sandbox.pendingTopicSwitch = {
    softTimer: 0,
    triedKey: "",
    skelEl: { remove: () => { skelRemoved++; } },
    st: 120,
    dirty: false,
  };
  sandbox.clearPendingTopicSwitch();
  assert.equal(skelRemoved, 1);
  assert.equal(classRemoves, 1);
  assert.equal(scrollWrites, 0);
  assert.equal(domQueries, 1);

  // 2f. Skel present + changed scrollTop restores scrollTop and resyncs when dirty.
  curScrollTop = 240;
  sandbox.pendingTopicSwitch = {
    softTimer: 0,
    triedKey: "",
    skelEl: { remove: () => { skelRemoved++; } },
    st: 120,
    dirty: true,
  };
  sandbox.clearPendingTopicSwitch({ resync: true });
  assert.equal(skelRemoved, 2);
  assert.equal(scrollWrites, 1);
  assert.equal(curScrollTop, 120);
  assert.equal(renderCalls, 1);
}

// 3. Runtime VM test for queueThemeSettleClear coalescing.
{
  const rafs = [];
  const mkRow = () => {
    const set = new Set(["is-theme-settle"]);
    return {
      classList: {
        remove: (c) => set.delete(c),
        contains: (c) => set.has(c),
      },
    };
  };
  const r1 = mkRow();
  const r2 = mkRow();
  const r3 = mkRow();

  const sandbox = {
    _themeSettleEls: [],
    _themeSettleRAF: 0,
    requestAnimationFrame: (cb) => { rafs.push(cb); return rafs.length; },
  };
  vm.createContext(sandbox);
  vm.runInContext(extractFn(dockSrc, "function queueThemeSettleClear("), sandbox);

  sandbox.queueThemeSettleClear([r1, r2]);
  sandbox.queueThemeSettleClear([r3]);
  assert.equal(rafs.length, 1, "multiple settle batches must share one rAF");
  assert.equal(r1.classList.contains("is-theme-settle"), true);
  rafs.shift()();
  assert.equal(r1.classList.contains("is-theme-settle"), false);
  assert.equal(r2.classList.contains("is-theme-settle"), false);
  assert.equal(r3.classList.contains("is-theme-settle"), false);
  assert.equal(sandbox._themeSettleRAF, 0);
  assert.equal(sandbox._themeSettleEls.length, 0);
}
`
	runNodeScript(t, script, appPath)
}
