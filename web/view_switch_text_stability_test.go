package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestViewSwitchTextJumpStabilityGuards verifies the CSS invariants that keep
// view/tab/topic switches free of vertical translate jolts and horizontal
// active-state font-weight text jumps across web/app.css and docs/demo/app.css.
func TestViewSwitchTextJumpStabilityGuards(t *testing.T) {
	t.Parallel()

	appCSS := string(AppCSS())
	demoCSSBytes, err := os.ReadFile(filepath.Join("..", "docs", "demo", "app.css"))
	if err != nil {
		t.Fatalf("read docs/demo/app.css: %v", err)
	}
	demoCSS := string(demoCSSBytes)

	for _, pair := range [][2]string{{"web/app.css", appCSS}, {"docs/demo/app.css", demoCSS}} {
		label, src := pair[0], pair[1]

		for _, want := range []string{
			// 1. Primary views and automation sub-panels use pure opacity settle (zero translate3d).
			":is(.view, .side).is-gm-in, #auto-body.is-gm-panel-in > * { animation: gm-swap .14s ease-out; }",
			// 2. Main <-> Topic thread switches use pure opacity settle without translate.
			"#super-thread:is(.is-tf-prep, .is-tf-enter, .is-tf-exit, .is-tf-swap) { will-change: opacity; }",
			"@keyframes tf-enter { from { opacity: .45; } to { opacity: 1; } }",
			"@keyframes tf-exit { from { opacity: .45; } to { opacity: 1; } }",
			"@keyframes tf-swap { from { opacity: .45; } to { opacity: 1; } }",
			// 3. Constant font-weight across inactive/active states on tabs, segments, topbar pills, peer tabs, notebook slash tabs.
			".tabs button { flex: none; border: 0; background: transparent; padding: 6px 12px; border-radius: 8px; color: var(--fg-2); font-size: 13px; font-weight: 500; white-space: nowrap; }",
			".tabs button.on { background: var(--st-tint-strong); color: var(--fg); }",
			".seg button { display: inline-flex; align-items: center; height: 26px; border: 0; background: transparent; padding: 0 11px; border-radius: 6px; font-size: 13px; font-weight: 500; color: var(--fg-2); white-space: nowrap; transition: background-color .12s ease, color .12s ease; }",
			".seg button.on { background: var(--st-tint-strong); color: var(--fg); box-shadow: none; }",
			"font: 500 12.5px/1 var(--sans);",
			".np-slash-tab[aria-selected=\"true\"] { color: var(--fg); }",
			".peer-tabs [role=\"tab\"][aria-selected=\"true\"] { color: var(--pm-fg, var(--fg)); }",
			// 4. Desktop & mobile #open-notes-btn stays anchored when topic actions appear/disappear.
			"#v-collie .d-head-acts > .tc-head-acts { order: -1; }",
			".tsb-more-btn { width: 32px; height: 32px; border-radius: 8px; }",
		} {
			if !strings.Contains(src, want) {
				t.Fatalf("%s missing view-switch text stability guard %q", label, want)
			}
		}

		for _, forbidden := range []string{
			".nav-item.active .name, .item.active .name { font-weight: 550; }",
			".tabs button.on { background: var(--st-tint-strong); color: var(--fg); font-weight: 550; }",
			".seg button.on { background: var(--st-tint-strong); color: var(--fg); font-weight: 550;",
			".np-slash-tab[aria-selected=\"true\"] { color: var(--fg); font-weight: 600; }",
			".peer-tabs [role=\"tab\"][aria-selected=\"true\"] { color: var(--pm-fg, var(--fg)); font-weight: 500; }",
		} {
			if strings.Contains(src, forbidden) {
				t.Fatalf("%s must not reintroduce active-state font-weight jump rule %q", label, forbidden)
			}
		}
	}
}
