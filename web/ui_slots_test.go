package web

import (
	"testing"

	"github.com/lihuanyu0w0/collie/internal/nodetest"
)

func TestPluginDeclarativeUISlots(t *testing.T) {
	t.Parallel()
	if out, err := nodetest.RunFile(t, "", "testdata/ui-slots.cjs"); err != nil {
		t.Fatalf("declarative ui slots: %v\n%s", err, out)
	}
}
