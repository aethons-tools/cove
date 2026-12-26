package uiassets

import (
	"testing"
	"testing/fstest"
)

// ManualBook reads book.json, the name scripts/manual.sh writes
// (manual.test.sh pins the script's side).
func TestManualBookReadsTheExportName(t *testing.T) {
	old := manual
	t.Cleanup(func() { manual = old })
	manual = fstest.MapFS{"book.json": {Data: []byte(`{"pages":[{"id":"p1"}]}`)}}
	if b, ok := ManualBook(); !ok || string(b) != `{"pages":[{"id":"p1"}]}` {
		t.Fatalf("ManualBook() = %q, %v", b, ok)
	}
	if !ManualBuilt() {
		t.Error("ManualBuilt() = false with book.json")
	}
	manual = fstest.MapFS{"index.html": {Data: []byte("<html>")}}
	if ManualBuilt() {
		t.Error("ManualBuilt() = true with only index.html")
	}
}
