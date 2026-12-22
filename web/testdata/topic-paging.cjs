"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const vm = require("node:vm");

function runInPlaceTopicPagingTests() {
  const requests = [];
  let reply;
  let renderCount = 0;
  let fakeNow = 10000;
  const ctx = vm.createContext({
    $: () => null,
    $$: () => [],
    document: {
      addEventListener() {},
      querySelector: () => null,
      querySelectorAll: () => [],
      activeElement: null,
      hidden: false,
    },
    window: {},
    location: { hash: "#/collie" },
    replaceHash() {},
    store: { get: (_, d) => d, set() {}, del() {} },
    thPopList: null,
    esc: String,
    curLang: () => "en",
    entryKey: e => e.id,
    entryIdNum: id => Number(String(id || "").replace(/^e/, "")) || 0,
    sup: {},
    view: "collie",
    older: [],
    pendingSays: [],
    activeThreadRoot: "e1",
    activeThreadAnchor: "e10",
    activeWorkerKey: "",
    tdRootFetchTried: new Set(),
    identityProfile: { rev: 0 },
    superSearchOpen: false,
    pickOpen: false,
    dirCtx: null,
    chpOpen: false,
    sideOverlayOpen: false,
    openInlineDecisionId: null,
    notesOpen: false,
    pinnedTopicsLocal: new Map(),
    serverHasPinnedTopics: false,
    _topicPinAppliedSeq: 0,
    _topicPinSeq: 0,
    _topicPinSettledSeq: new Map(),
    clearTimeout,
    setTimeout,
    queueMicrotask,
    performance: { now: () => fakeNow },
    renderSuper: () => { renderCount++; },
    renderCollieThreadsMenu: () => {},
    invalidateCollieThreadsMenu: () => {},
    invalidateEntryCaches: () => {},
    syncActiveThreadMarks: () => {},
    allKnownEntries: () => [...(ctx.sup?.entries || []), ...vm.runInContext("tdEntries", ctx)],
    pendingChatDeleteSig: () => "",
    isPendingChatDelete: () => false,
    cleanTopicText: (s) => String(s || "").trim(),
    normalizeTopicKey: (s) => String(s || "").trim().toLowerCase(),
    normalizePinnedTopicKey: (s) => String(s || "").trim().toLowerCase(),
    topicCandidatePinKeys: (th) => [String(th?.topic || "").trim().toLowerCase()].filter(Boolean),
    isTopicRowPinned: () => false,
    syncPinnedTopicsFallbackFromState: () => {},
    viewScroller: () => ({ scrollTop: 0, scrollHeight: 1000, clientHeight: 600 }),
    captureColliePos: () => ({ atBottom: true, scrollTop: 0 }),
    api: url => { requests.push(url); return reply(); },
  });
  for (const file of ["i18n.js", "js/04c-collie-chat-threads.js", "js/04d-collie-chat-paging.js", "js/17a-notebook-threads.js"]) {
    vm.runInContext(fs.readFileSync(path.join(__dirname, "..", file), "utf8"), ctx, { filename: file });
  }
  ctx.CollieI18n.setLang("en");
  ctx.tx = (key, fallback, vars) => ctx.CollieI18n.t(key, vars, fallback);

  const messages = ids => ids.map(id => ({ id, role: "collie", topic: "Sketches", text: id }));
  function page(ids, older, newer, latest = "e30", total = 5) {
    return {
      topic: {
        root_id: "e1",
        latest_id: latest,
        latest_role: "collie",
        latest_at: "2026-12-17T08:00:00Z",
        entry_ids: ids,
        topic: "Sketches",
        total_count: total,
      },
      entries: messages(ids),
      has_older: older,
      has_newer: newer,
    };
  }
  const thread = () => ctx.computeReplyThreads(vm.runInContext("tdEntries", ctx)).allThreads.get("e1");
  const loaded = () => Array.from(thread().list, e => e.id);
  const pageItems = () => ctx.getTopicSlicePageItems();

  return (async () => {
    // 1. Initial slice fetch populates tdEntries without polluting older[]
    reply = () => page(["e9", "e10", "e20"], true, true);
    await ctx.fetchThreadTopic("entry", "e10", () => true);
    assert.deepEqual(loaded(), ["e9", "e10", "e20"]);
    assert.equal(ctx.older.length, 0, "cold topic slice must never pollute main older[] array");
    assert.equal(pageItems().before, null, "idle paged state renders zero manual buttons");
    assert.equal(pageItems().after, null, "idle paged state renders zero manual buttons");

    // 2. Live snapshot tail overlap marks has_newer cleanly without dropping slice
    ctx.sup = {
      topics: [{ ...page(["e20", "e30", "e40"], false, false, "e40").topic, root_id: "e20" }],
      entries: messages(["e20", "e30", "e40"]),
    };
    ctx.syncThreadTopicTail();
    ctx.syncThreadTopicTail();
    assert.deepEqual(loaded(), ["e9", "e10", "e20"]);
    assert.ok(thread().hasNewer);

    // 3. Before page load dedupes concurrent requests and renders frameless loading status
    let resume;
    reply = () => new Promise(resolve => { resume = resolve; });
    const pending = ctx.loadThreadPage("before");
    await ctx.loadThreadPage("before");
    assert.equal(requests.length, 2);
    assert.match(requests.at(-1), /entry=e10&before=e9$/);
    const loadingBefore = pageItems().before?.render() || "";
    assert.match(loadingBefore, /class="topic-slice-status is-loading"/);
    assert.match(loadingBefore, /Loading earlier messages…/);
    assert.doesNotMatch(loadingBefore, /<button|\bbtn\b/);
    resume(page(["e9", "e1"], false, true));
    await pending;
    assert.deepEqual(loaded(), ["e1", "e9", "e10", "e20"]);
    assert.equal(thread().hasOlder, false);
    assert.equal(thread().hasNewer, true);
    assert.equal(pageItems().before, null);

    // 4. Error renders frameless retry button and blocks auto-retry loop until manual retry
    reply = () => { throw new Error("offline"); };
    await ctx.loadThreadPage("after");
    const errAfter = pageItems().after?.render() || "";
    assert.match(errAfter, /class="topic-slice-status is-error is-after"/);
    assert.match(errAfter, /class="topic-slice-retry" data-topic-page="after"/);
    assert.match(errAfter, /Retry/);
    assert.doesNotMatch(errAfter, /\bbtn\b/);
    const autoSkipped = await ctx.loadThreadPage("after", { auto: true });
    assert.equal(autoSkipped, false, "auto-trigger refuses to loop while direction is in error state");

    // 5. Manual retry clears error and finishes newer tail
    reply = () => page(["e30"], true, false);
    await ctx.loadThreadPage("after");
    assert.match(requests.at(-1), /entry=e10&after=e20$/);
    assert.ok(thread().hasNewer, "stale page cannot erase pending tail");
    reply = () => page(["e40"], true, false, "e40", 6);
    await ctx.loadThreadPage("after");
    assert.equal(thread().hasOlder, false);
    assert.equal(thread().hasNewer, false);
    assert.equal(pageItems().after, null);

    // 6. Live tail merges new entries seamlessly when has_newer === false
    ctx.sup.earlier = true;
    ctx.sup.topics = [page(["e40", "e41"], false, false, "e41").topic];
    ctx.sup.entries = messages(["e40", "e41"]);
    ctx.syncThreadTopicTail();
    assert.deepEqual(loaded(), ["e1", "e9", "e10", "e20", "e30", "e40", "e41"]);
    assert.ok(renderCount > 0, "paging triggers in-place #super-thread rerenders");

    // 7. Auto-paging cooldown & scroll-edge trigger
    reply = () => page(["e2", "e3"], true, false, "e41", 10);
    await ctx.fetchThreadTopic("entry", "e3", () => true);
    fakeNow += 1000;
    let triggered = ctx.maybeAutoLoadTopicPage({ direction: "before", st: 40, ch: 600, sh: 2000 });
    assert.equal(triggered, true, "near-top scroll triggers auto before load");
  })();
}

function runStaticGuardTests() {
  const rootDir = path.join(__dirname, "..", "..");
  const topicJs = fs.readFileSync(path.join(rootDir, "web/js/17a-notebook-threads.js"), "utf8");
  const convCss = fs.readFileSync(path.join(rootDir, "web/css/01-conversation-composer.css"), "utf8");
  const drawerCss = fs.readFileSync(path.join(rootDir, "web/css/02-drawers-files-lightbox.css"), "utf8");
  const i18nJs = fs.readFileSync(path.join(rootDir, "web/i18n.js"), "utf8");
  const demoCss = fs.readFileSync(path.join(rootDir, "docs/demo/app.css"), "utf8");
  const demoJs = fs.readFileSync(path.join(rootDir, "docs/demo/app.js"), "utf8");

  assert.equal(fs.existsSync(path.join(rootDir, "web/js/17-thread-drawer.js")), false, "17-thread-drawer.js must be deleted");
  assert.equal(fs.existsSync(path.join(rootDir, "docs/demo/app-thread.js")), false, "docs/demo/app-thread.js must be deleted");
  assert.equal(drawerCss.includes(".td-page {"), false, "legacy .td-page rule must be removed");
  assert.equal(drawerCss.includes("#thread-drawer"), false, "legacy #thread-drawer CSS must be removed");
  assert.ok(convCss.includes(".topic-slice-status {"), "frameless .topic-slice-status rule must exist");
  assert.ok(convCss.includes(".topic-slice-retry {"), "frameless .topic-slice-retry rule must exist");
  assert.equal(demoCss.includes("#thread-drawer"), false, "docs/demo/app.css must be synced");
  assert.equal(demoJs.includes("app-thread.js"), false, "docs/demo/app.js must not reference app-thread.js");

  for (const key of ["drawer.threadLoadingEarlier", "drawer.threadLoadingLater"]) {
    assert.equal(i18nJs.split(`"${key}":`).length - 1, 2, `${key} must be defined in both ZH and EN`);
  }

  const forbidden = /\b(bytedance|bytecloud|bytetree|dorado|lark-cli|smart-fabric|worksys)\b/i;
  for (const [label, src] of [
    ["17a-notebook-threads.js", topicJs],
    ["01-conversation-composer.css", convCss],
    ["topic-paging.cjs", fs.readFileSync(__filename, "utf8").replace(/const forbidden = .*;/, "")],
  ]) {
    assert.equal(forbidden.test(src), false, `${label} must contain zero intranet terms`);
  }
}

async function run() {
  await runInPlaceTopicPagingTests();
  runStaticGuardTests();
}
run().catch(err => { console.error(err); process.exitCode = 1; });
