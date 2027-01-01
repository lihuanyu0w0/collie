package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHistTopicReopenStaticContracts(t *testing.T) {
	css := string(AppCSS())
	wantCSS := "@media (min-width: 761px) and (hover: hover) and (pointer: fine) {\n  #v-collie .d-head-acts > .tc-head-acts { display: none; }\n}"
	if !strings.Contains(css, wantCSS) {
		t.Fatalf("desktop topbar topic actions CSS missing %q", wantCSS)
	}
	if strings.Contains(css, "is-topic-needs-acts") {
		t.Fatalf("desktop topbar topic actions CSS must not retain is-topic-needs-acts")
	}

	var jsBuf strings.Builder
	for _, f := range []string{
		"17a-notebook-threads.js",
		"17d-topic-switch-state-popovers.js",
		"17e-topbar-pinned-stage-ui.js",
		"17f-topic-paging-navigation.js",
		"17g-topic-pin-rename-wiring.js",
	} {
		part, err := os.ReadFile(filepath.Join("js", f))
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		jsBuf.Write(part)
	}
	js := jsBuf.String()
	for _, needle := range []string{
		"const rawThreads = pre ? (pre.threads || sup.threads || []) : (sup.threads || []);",
		"const isShortUnnamedSettled =",
		"const isActiveOpen = (r) => !r.isClosed && !r.isFromThreads && isActive(r);",
		"let shownInactive = inactiveRows.slice(0, baseInactiveCap + _nbHistExtra);",
		`data-th-hist-more`,
		"function _buildThCtxTarget(item)",
		`thPopList?.addEventListener("contextmenu"`,
		`thPopList?.addEventListener("keydown"`,
		"|| (sup?.threads || []).find((t) => t && ((tk && normalizeTopicKey(t.topic) === tk) || t.root_id === activeThreadRoot));",
	} {
		if !strings.Contains(js, needle) {
			t.Fatalf("17a-notebook-threads.js missing expected contract: %s", needle)
		}
	}
	for _, forbidden := range []string{"needsDesktopActs", "is-topic-needs-acts"} {
		if strings.Contains(js, forbidden) {
			t.Fatalf("17a-notebook-threads.js must not retain %s", forbidden)
		}
	}

	i18nRaw, err := os.ReadFile("i18n.js")
	if err != nil {
		t.Fatalf("read i18n.js: %v", err)
	}
	i18n := string(i18nRaw)
	if !strings.Contains(i18n, `"notes.showMoreHistory": "展开更多历史 ({n})"`) || !strings.Contains(i18n, `"notes.showMoreHistory": "Show more past ({n})"`) {
		t.Fatalf("i18n.js missing zh/en notes.showMoreHistory strings")
	}
}

func TestHistTopicThreadsMergeAndDesktopActsBehavior(t *testing.T) {
	var jsBuf strings.Builder
	for _, f := range []string{
		"17a-notebook-threads.js",
		"17d-topic-switch-state-popovers.js",
		"17e-topbar-pinned-stage-ui.js",
		"17f-topic-paging-navigation.js",
		"17g-topic-pin-rename-wiring.js",
	} {
		part, err := os.ReadFile(filepath.Join("js", f))
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		jsBuf.Write(part)
	}
	js := jsBuf.String()

	// Verify merge/dedup/short-unnamed filter/active-budget/pagination logic directly in node.
	start := strings.Index(js, "var _nbHistExtra = 0;")
	end := strings.Index(js, "function notebookTopicRowVisual(")
	if start < 0 || end <= start {
		t.Fatalf("could not slice collectNotebookTopicRows from 17a-notebook-threads.js")
	}
	fnSrc := js[start:end]

	script := `
const assert = require("node:assert/strict");
let activeThreadRoot = "", _topicFilterFallbackTopic = "", pendingSays = [], sup = { topics: [], threads: [], pending: [], workers: [], entries: [] };
let lastUnpinnedTopicRoot = "";
const cleanTopicText = (s) => String(s || "").trim();
const normalizeTopicKey = (s) => cleanTopicText(s).toLowerCase();
const isPendingChatDelete = () => false;
const activePending = () => [];
const pendingKindOf = () => "check";
const chatEntries = () => [];
const activeTodoIdSet = () => new Set();
const optimisticallyResolved = () => false;
const isHubDisconnected = () => false;
const serverPinnedTopicKeySet = () => new Set();
const getWorkerLookup = () => ({ byName: new Map() });
const getAgentByName = () => new Map();
const effectiveAgentStatus = () => "idle";
const workerStatus = () => "idle";
const wkCreatedMs = () => 0;
const validWaitingTimerTime = () => "";
const toValidTs = (v) => (v ? Date.parse(v) || 0 : 0);
const isTopicVisuallyUnread = () => false;
const isTopicRowPinned = (th, t, pinSet) => !!(t?.pinned || pinSet?.has(th?.topicKey));
const topicThread = (t) => ({
  rootId: t.root_id,
  topic: cleanTopicText(t.topic),
  topicKey: normalizeTopicKey(t.topic),
  title: t.title || t.topic || "",
  fullTitle: t.full_title || t.title || "",
  totalCount: Number(t.total_count) || 0,
  latest: { id: t.latest_id || t.root_id, at: t.latest_at || "" },
});
const topicCandidatePinKeys = (th) => (th.topicKey ? [th.topicKey] : []);
const computeEffectivePinnedTopicsRecords = () => [];
const extractPinnedTopicKeys = () => [];
const extractPinnedTopicDisplay = () => "";
const entryIdNum = (id) => Number(String(id || "").replace(/\D+/g, "")) || 0;

` + fnSrc + `

const now = Date.parse("2026-12-30T03:00:00Z");
sup.topics = [
  { root_id: "e100", topic: "Active Pin", title: "Active Pin", total_count: 4, pinned: true, latest_id: "e103", latest_at: "2026-12-30T02:55:00Z" },
  { root_id: "e90", topic: "Quiet InWindow", title: "Quiet InWindow", total_count: 3, latest_id: "e92", latest_at: "2026-12-29T20:00:00Z" },
];
sup.threads = [
  // Duplicate by root_id -> must dedup (keep sup.topics row)
  { root_id: "e90", topic: "Quiet InWindow", title: "Dup", total_count: 3, latest_id: "e92", latest_at: "2026-12-29T20:00:00Z" },
  // Off-window named topic (>24h) -> must appear in inactiveRows, NOT activeRows
  { root_id: "e50", topic: "Old Topic", title: "Old Topic", total_count: 5, latest_id: "e54", latest_at: "2026-12-20T01:00:00Z" },
  // Unpinned closed topic -> must appear in inactiveRows
  { root_id: "e60", topic: "Closed Unpinned", title: "Closed Unpinned", total_count: 4, closed: true, latest_id: "e63", latest_at: "2026-12-29T10:00:00Z" },
  // Settled 1-2 msg unnamed Q&A (72c445f7) -> must be filtered out
  { root_id: "e70", topic: "", title: "Hi", total_count: 2, latest_id: "e71", latest_at: "2026-12-29T12:00:00Z" },
  // Multi-turn unnamed thread -> must appear in inactiveRows
  { root_id: "e80", topic: "", title: "Deep dive", total_count: 4, latest_id: "e83", latest_at: "2026-12-28T12:00:00Z" },
  // Short unnamed thread WITH worker -> must appear in inactiveRows
  { root_id: "e85", topic: "", title: "With worker", total_count: 2, workers: ["w1"], latest_id: "e86", latest_at: "2026-12-27T12:00:00Z" },
];

const res = collectNotebookTopicRows(now);
assert.deepEqual(res.activeRows.map((r) => r.th.rootId), ["e100"], "activeRows must not be inflated by sup.threads");
const inactIds = res.inactiveRows.map((r) => r.th.rootId);
assert.ok(inactIds.includes("e90"), "in-window quiet topic kept");
assert.ok(inactIds.includes("e50"), "off-window named topic visible in history");
assert.ok(inactIds.includes("e60"), "unpinned closed topic visible in history");
assert.ok(inactIds.includes("e80"), "multi-turn unnamed thread visible in history");
assert.ok(inactIds.includes("e85"), "short unnamed thread with worker visible in history");
assert.ok(!inactIds.includes("e70"), "settled 1-2 msg unnamed Q&A must stay filtered (72c445f7)");
assert.equal(inactIds.filter((id) => id === "e90").length, 1, "duplicate root_id must be deduped");
assert.equal(res.inactiveRows.find((r) => r.th.rootId === "e60").isClosed, true, "closed flag preserved");

// Verify initial cap of 30 total and _nbHistExtra expansion.
sup.threads = [];
for (let i = 1; i <= 40; i++) {
  sup.threads.push({ root_id: "e" + (1000 + i), topic: "Hist " + i, title: "Hist " + i, total_count: 3, latest_id: "e" + (1000 + i), latest_at: "2026-12-10T00:00:00Z" });
}
const capped = collectNotebookTopicRows(now);
assert.equal(capped.inactiveRows.length, 41, "all 41 inactive rows collected");
assert.equal(capped.shownInactive.length, 29, "initial shownInactive respects 30-row budget minus 1 active row");
_nbHistExtra += 30;
const expanded = collectNotebookTopicRows(now);
assert.equal(expanded.shownInactive.length, 41, "_nbHistExtra expands hidden history rows");
console.log("OK");
`
	out, err := runNodeScriptOutput(t, "", script)
	if err != nil {
		t.Fatalf("node check failed: %v\n%s", err, out)
	}
	if strings.TrimSpace(string(out)) != "OK" {
		t.Fatalf("unexpected output: %q", string(out))
	}
}
