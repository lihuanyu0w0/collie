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
