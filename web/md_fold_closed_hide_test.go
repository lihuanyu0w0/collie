package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDetailsMdFoldClosedStrictlyHidden(t *testing.T) {
	cssPath := filepath.Join("css", "06d-gfm-tables-callouts-visuals.css")
	raw, err := os.ReadFile(cssPath)
	if err != nil {
		t.Fatalf("read %s: %v", cssPath, err)
	}
	css := string(raw)

	const childRule = "details.md-fold:not([open]) > :not(summary)"
	idx := strings.Index(css, childRule)
	if idx < 0 {
		t.Fatalf("missing %q rule in %s", childRule, cssPath)
	}
	block := css[idx:]
	if end := strings.IndexByte(block, '}'); end >= 0 {
		block = block[:end+1]
	}
	if !strings.Contains(block, "display: none") {
		t.Fatalf("%q must set display: none, got: %s", childRule, block)
	}

	const pseudoRule = "details.md-fold:not([open])::details-content"
	pidx := strings.Index(css, pseudoRule)
	if pidx < 0 {
		t.Fatalf("missing %q rule in %s", pseudoRule, cssPath)
	}
	pblock := css[pidx:]
	if end := strings.IndexByte(pblock, '}'); end >= 0 {
		pblock = pblock[:end+1]
	}
	for _, want := range []string{"display: none", "block-size: 0", "overflow: clip"} {
		if !strings.Contains(pblock, want) {
			t.Fatalf("%q must contain %q, got: %s", pseudoRule, want, pblock)
		}
	}

	if !strings.Contains(css, "details.md-fold[open] > .md-fold-body") {
		t.Fatalf("expected open-state md-fold body rule to remain intact in %s", cssPath)
	}
}
