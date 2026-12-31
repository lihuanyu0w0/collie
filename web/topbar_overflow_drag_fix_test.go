package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTopbarOverflowWheelAndDragFixContracts(t *testing.T) {
	t.Parallel()

	css := string(AppCSS())
	js := string(AppJS())

	// 1. Conventional desktop flex shrink, opaque drag pill (incl. dark liquid-glass), & sleek inset ::after drop bar (no lollipop ::before).
	for _, want := range []string{
		".tc-pin-item { flex: 0 1 auto; min-width: 88px; max-width: 144px; }",
		"min-width: 88px;",
		".tc-pin-item.is-drag-shift {",
		".tc-pin-item.is-dragging,\n#v-collie .d-head > .topic-crumb .tc-seg-item.tc-pin-item.is-dragging {",
		"position: relative; z-index: 5; background: var(--bg-2); color: var(--fg); opacity: 1; pointer-events: none; transition: none;",
		"content: \"\"; position: absolute; pointer-events: none; z-index: 1;",
		"border-radius: 999px;\n  background: color-mix(in oklab, var(--fg) 76%, transparent);",
		":root[data-theme=\"dark\"] #v-collie .d-head > .topic-crumb .tc-seg-item.tc-pin-item.is-dragging {",
	} {
		if !strings.Contains(css, want) {
			t.Fatalf("AppCSS missing expected contract: %q", want)
		}
	}
	if strings.Contains(css, ".topic-crumb[data-drop]::after {\n  content: \"\"; position: fixed;") {
		t.Fatal("AppCSS must not use position: fixed for .topic-crumb[data-drop] pseudo-elements")
	}
	for _, banned := range []string{
		"position: fixed; pointer-events: none; z-index: var(--z-header-pop);",
		".topic-crumb[data-drop]::before",
		".tc-pin-item.is-dragging {\n  position: relative; z-index: 5; opacity: .88; pointer-events: none;\n}",
	} {
		if strings.Contains(css, banned) {
			t.Fatalf("AppCSS retained buggy drag rule: %q", banned)
		}
	}

	// 2. Runtime behavior check for wheel mapping, relative inset drop indicator coordinates, sibling parting, dx clamp, and SSE drag protection.
	script := `
const assert = require("node:assert/strict");
const fs = require("node:fs");
const js = fs.readFileSync(process.argv[1], "utf8");

// Wheel listener contract: extract exact listener block and execute against mock track.
const wheelMatch = js.match(/tcTrackEl\?\.addEventListener\?\.\("wheel",\s*(\(e\)\s*=>\s*\{[\s\S]*?\}),\s*(\{\s*passive:\s*false\s*\})\)/);
assert.ok(wheelMatch, "missing { passive: false } wheel listener on tcTrackEl");
const wheelFnBody = wheelMatch[1];
const makeTrack = (scrollWidth, clientWidth, scrollLeft = 0) => ({ scrollWidth, clientWidth, scrollLeft });
const runWheel = (track, ev, drag = null) => {
  const fn = new Function("tcTrackEl", "_tcDrag", "return (" + wheelFnBody + ");")(track, drag);
  fn(ev);
};

// Case A: overflowing vertical wheel maps to scrollLeft and prevents default.
{
  const tr = makeTrack(600, 400, 10);
  let prevented = false;
  runWheel(tr, { deltaY: 45, deltaX: 0, preventDefault() { prevented = true; } });
  assert.equal(tr.scrollLeft, 55);
  assert.equal(prevented, true);
}
// Case B: non-overflowing track lets vertical wheel pass through untouched.
{
  const tr = makeTrack(400, 400, 0);
  let prevented = false;
  runWheel(tr, { deltaY: 60, deltaX: 0, preventDefault() { prevented = true; } });
  assert.equal(tr.scrollLeft, 0);
  assert.equal(prevented, false);
}
// Case C: horizontal wheel is not hijacked.
{
  const tr = makeTrack(600, 400, 20);
  let prevented = false;
  runWheel(tr, { deltaY: 5, deltaX: 30, preventDefault() { prevented = true; } });
  assert.equal(tr.scrollLeft, 20);
  assert.equal(prevented, false);
}
// Case D: wheel scrolling is frozen while an active drag is in progress so slot rects stay valid.
{
  const tr = makeTrack(600, 400, 20);
  let prevented = false;
  runWheel(tr, { deltaY: 40, deltaX: 0, preventDefault() { prevented = true; } }, { started: true });
  assert.equal(tr.scrollLeft, 20);
  assert.equal(prevented, true);
}

// Relative inset drop indicator coordinates, sibling parting, clamp & self-heal checks.
assert.ok(js.includes("const minDx = Math.min(0, trackR.left - itemR.left);"), "pointermove must clamp minDx to track left edge");
assert.ok(js.includes("const maxDx = Math.max(0, trackR.right - itemR.right);"), "pointermove must clamp maxDx to track right edge");
assert.ok(js.includes("const ox = tsbR ? tsbR.left + (tsbEl.clientLeft || 0) : 0;"), "drop-x must subtract tsbEl left + clientLeft");
assert.ok(js.includes("const oy = tsbR ? tsbR.top + (tsbEl.clientTop || 0) : 0;"), "drop-y must subtract tsbEl top + clientTop");
assert.ok(js.includes("const dropH = Math.max(12, Math.min(18, Math.round(refR.height - 12)));"), "drop bar height must stay inset inside pill height");
assert.ok(js.includes("const dropY = Math.round(refR.top + (refR.height - dropH) / 2 - oy);"), "drop-y must vertically center bar inside pill");
assert.ok(js.includes('tsbEl?.style?.setProperty?.("--drop-x", \x60${Math.round(gx - ox)}px\x60);'), "--drop-x must be relative to tsbEl padding box");
assert.ok(js.includes('tsbEl?.style?.setProperty?.("--drop-y", \x60${dropY}px\x60);'), "--drop-y must use vertically centered inset coordinate");
assert.ok(js.includes("_tcSyncDragShifts(d, dropIdx);"), "pointermove must live-shift siblings to open target slot");
assert.ok(js.includes("if (typeof e.buttons === \"number\" && (e.buttons & 1) === 0) { _tcEndDrag(false); return; }"), "pointermove must self-heal if mouse button released outside window");
assert.ok(js.includes('document.addEventListener("visibilitychange", () => { if (document.hidden && _tcDrag) _tcEndDrag(false); });'), "visibilitychange must cancel active drag cleanly");

// SSE refresh drag protection checks.
assert.ok(js.includes('_tcDrag?.started && _tcDrag.item === btn ? " is-dragging" : ""'), "syncTopbarPinnedDom must preserve .is-dragging during SSE refresh");
assert.ok(js.includes("const draggingActive = !!_tcDrag?.started;"), "syncTopbarPinnedDom must guard DOM reorder/removal while dragging");
assert.ok(js.includes("if (!draggingActive) {\n      for (const ch of [...(tcTrackEl.children || [])]) {"), "syncTopbarPinnedDom must skip removing pins mid-drag");
assert.ok(js.includes("if (!draggingActive && (curPins.length !== nodes.length || curPins.some((c, i) => c !== nodes[i]))) {"), "syncTopbarPinnedDom must skip reordering pins mid-drag");
`
	jsPath := filepath.Join(t.TempDir(), "app.js")
	if err := os.WriteFile(jsPath, []byte(js), 0o600); err != nil {
		t.Fatalf("write app.js: %v", err)
	}
	out, err := runNodeScript(t, "", script, jsPath)
	if err != nil {
		t.Fatalf("node runtime checks failed: %v\n%s", err, string(out))
	}
}
