package web

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreserveUnreadAcrossViewSwitchAndHiddenContainer(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	appJSPath := filepath.Join(tmpDir, "app.js")
	if err := os.WriteFile(appJSPath, AppJS(), 0o600); err != nil {
		t.Fatalf("write app.js: %v", err)
	}

	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const src = fs.readFileSync(process.argv[1], "utf8");

// 1) Route-leave from #v-collie cancels pending chat read and preserves unread return/marker state.
const leaveIdx = src.indexOf('if (next !== "collie") {');
assert.ok(leaveIdx >= 0, "must have next !== \"collie\" route-leave block");
const leaveBlock = src.slice(leaveIdx, leaveIdx + 1200);
assert.ok(leaveBlock.includes("clearScrollReadTimer();"), "route-leave must clear scroll read timer");
assert.ok(leaveBlock.includes("cancelPendingChatRead();"), "route-leave must cancel pending chat read");
assert.ok(!leaveBlock.includes("skippedUnreadReturn = null;"), "route-leave must not wipe skippedUnreadReturn");
assert.ok(!leaveBlock.includes('preservedUpdateUnreadMarkerId = "";'), "route-leave must not wipe preservedUpdateUnreadMarkerId");

// 2) isCollieNearBottom strictly returns false when container is missing or hidden (clientHeight <= 0).
const nearIdx = src.indexOf("function isCollieNearBottom(");
assert.ok(nearIdx >= 0, "must define isCollieNearBottom");
const nearBlock = src.slice(nearIdx, nearIdx + 220);
assert.ok(
  nearBlock.includes("if (!sc || sc.clientHeight <= 0) return false;"),
  "isCollieNearBottom must strictly return false when clientHeight <= 0"
);

// 3) Deferred commitChatRead timer guard strictly rejects hidden/missing container.
const commitIdx = src.indexOf("function commitChatRead(");
assert.ok(commitIdx >= 0, "must define commitChatRead");
const commitBlock = src.slice(commitIdx, commitIdx + 1800);
assert.ok(
  commitBlock.includes("const ok = !!sc && sc.clientHeight > 0 && ((sc.scrollHeight - sc.scrollTop - sc.clientHeight) <= AT_BOTTOM_PX"),
  "deferred commitChatRead must require sc.clientHeight > 0 and bottom/visible-tail position"
);

// 4) Returning to #v-collie preserves unread return/marker state instead of wiping unconditionally.
const retIdx = src.indexOf("const isRouteReturnWithUnread = prevView !== null && unreadNow.count > 0;");
assert.ok(retIdx >= 0, "route return must detect isRouteReturnWithUnread");
const retBlock = src.slice(retIdx, retIdx + 900);
assert.ok(retBlock.includes("if (!isRouteReturnWithUnread)"), "only non-unread/initial entry may wipe scrollByRoute/skippedUnreadReturn");
assert.ok(retBlock.includes("renderSuper({ force: needRebuild, unreadAnchor: true });"), "route return with unread must render with unreadAnchor");

// 5) applySuperUnreadAnchorScrollNow must not force-scroll to bottom and mark read when sepEl is missing and unread should dock.
const anchorFnIdx = src.indexOf("function applySuperUnreadAnchorScrollNow(");
assert.ok(anchorFnIdx >= 0, "must define applySuperUnreadAnchorScrollNow");
const anchorFnBlock = src.slice(anchorFnIdx, anchorFnIdx + 3600);
const deferIdx = anchorFnBlock.indexOf("const deferOneUnread = unreadNow.count > 0;");
assert.ok(deferIdx >= 0, "applySuperUnreadAnchorScrollNow must compute deferOneUnread");
const deferBlock = anchorFnBlock.slice(deferIdx, deferIdx + 360);
assert.ok(
  deferBlock.includes("if (shouldDockUnread(unreadNow) && !forceBottom)"),
  "unmatched sepEl with dockable unread and !forceBottom must guard against force bottom-stick + read"
);
assert.ok(deferBlock.includes("return;"), "guarded unmatched sepEl branch must return early");

// 6) Functional unit verification of the extracted guards in Node.
const vm = require("node:vm");
const sandbox = {
  AT_BOTTOM_PX: 48,
  viewScroller: (name) => sandbox._sc,
  _sc: { clientHeight: 0, scrollHeight: 1200, scrollTop: 0 },
};
vm.createContext(sandbox);
const nearFnEnd = src.indexOf("\n  }", nearIdx) + 4;
vm.runInContext(src.slice(nearIdx, nearFnEnd), sandbox);

assert.equal(sandbox.isCollieNearBottom(null), false, "null scroller must not be near bottom");
assert.equal(sandbox.isCollieNearBottom({ clientHeight: 0, scrollHeight: 500, scrollTop: 500 }), false, "hidden clientHeight=0 must not be near bottom");
assert.equal(sandbox.isCollieNearBottom({ clientHeight: -1, scrollHeight: 500, scrollTop: 500 }), false, "negative clientHeight must not be near bottom");
assert.equal(sandbox.isCollieNearBottom({ clientHeight: 600, scrollHeight: 1200, scrollTop: 200 }), false, "mid-scroll visible container must not be near bottom");
assert.equal(sandbox.isCollieNearBottom({ clientHeight: 600, scrollHeight: 1200, scrollTop: 560 }), true, "scrolled-to-bottom visible container must be near bottom");

// Exercise full deferred commitChatRead lifecycle:
//   (a) hidden clientHeight=0 -> does NOT send /api/chat/read
//   (b) route leave -> cancelPendingChatRead() prevents /api/chat/read
//   (c) visible & scrolled to bottom -> DOES send /api/chat/read
let timers = [];
let nextTimerId = 1;
const sentReads = [];
let cursor = "e10";
const readSandbox = {
  AT_BOTTOM_PX: 48,
  CHAT_READ_DEBOUNCE_MS: 450,
  hydratedFromCache: false,
  liveSuperSynced: true,
  readCursorId: cursor,
  serverReadCursorId: "e10",
  trSrvFl: "e10",
  pendingReadSyncId: "",
  pendingReadDeferCursor: false,
  pendingReadAllowVisibleTail: false,
  pendingReadTL: false,
  readSyncTimer: 0,
  updateReloadPassiveReadPaused: false,
  skippedUnreadReturn: null,
  thPopList: null,
  _sc: { clientHeight: 0, scrollHeight: 1200, scrollTop: 1200 },
  $: () => ({ parentElement: readSandbox._sc }),
  entryIdNum: (id) => { const m = /^e(\d+)$/.exec(String(id || "")); return m ? Number(m[1]) : 0; },
  applyPendingReadCursor: (id) => { readSandbox.readCursorId = id; },
  sendChatReadNow: (id, keepalive, opts) => { sentReads.push({ id, keepalive, opts }); readSandbox.serverReadCursorId = id; },
  isMainChatObscuredForRead: () => false,
  isUserRecentlyActive: () => true,
  isCollieInVisibleTailReadZone: () => false,
  updateSuperJump: () => {},
  renderSide: () => {},
  renderCollieThreadsMenu: () => {},
  setTimeout: (fn, ms) => { const id = nextTimerId++; timers.push({ id, fn, ms }); return id; },
  clearTimeout: (id) => { timers = timers.filter((t) => t.id !== id); },
};
vm.createContext(readSandbox);

const cancelIdx = src.indexOf("function cancelPendingChatRead()");
const cancelEnd = src.indexOf("\n  }", cancelIdx) + 4;
const commitEnd = src.indexOf("\n  }", commitIdx) + 4;
vm.runInContext(src.slice(cancelIdx, cancelEnd) + "\n" + src.slice(commitIdx, commitEnd), readSandbox);

// (a) Hidden container (clientHeight === 0): deferred read must NOT apply cursor or send.
readSandbox.commitChatRead("e12", { deferCursor: true, timelineOnly: true });
assert.equal(timers.length, 1, "deferred read should schedule timer");
const hiddenTimer = timers.shift();
hiddenTimer.fn();
assert.equal(sentReads.length, 0, "hidden clientHeight=0 must not send /api/chat/read");
assert.equal(readSandbox.readCursorId, "e10", "hidden clientHeight=0 must not advance readCursorId");

// (b) Leaving view calls cancelPendingChatRead(): timer is cleared and nothing is sent.
readSandbox._sc = { clientHeight: 600, scrollHeight: 1200, scrollTop: 600 };
readSandbox.commitChatRead("e12", { deferCursor: true, timelineOnly: true });
assert.equal(timers.length, 1, "deferred read should schedule timer");
readSandbox.cancelPendingChatRead();
assert.equal(timers.length, 0, "cancelPendingChatRead must clear pending timer");
assert.equal(sentReads.length, 0, "cancelled pending read must not send /api/chat/read");
assert.equal(readSandbox.readCursorId, "e10", "cancelled pending read must not advance readCursorId");

// (c) Returning and genuinely scrolling to bottom DOES send /api/chat/read.
readSandbox._sc = { clientHeight: 600, scrollHeight: 1200, scrollTop: 600 };
readSandbox.commitChatRead("e12", { deferCursor: true, timelineOnly: true });
assert.equal(timers.length, 1, "visible bottom read should schedule timer");
const bottomTimer = timers.shift();
bottomTimer.fn();
assert.equal(sentReads.length, 1, "visible scrolled-to-bottom must send /api/chat/read");
assert.equal(sentReads[0].id, "e12");
assert.equal(readSandbox.readCursorId, "e12");
`

	cmd := exec.Command("node", "-e", script, appJSPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node regression check failed: %v\n%s", err, strings.TrimSpace(string(out)))
	}
}
