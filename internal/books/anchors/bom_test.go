package anchors

import "testing"

const bom = "\ufeff"

// A page that starts with a byte-order mark has the front matter of the
// same page without it, at offsets that count the mark.
func TestFrontAfterABOM(t *testing.T) {
	fp := readFront(bom + "---\ntitle: T\n---\nText.\n")
	if f, ok := fp.field("title"); !ok || f.value != "T" || f.start != len(bom)+4 {
		t.Errorf("front matter %+v", fp)
	}
	if got, want := applyFront(bom+"Text.\n", []FrontEntry{{Field: "title", Text: ptr("T")}}), bom+"---\ntitle: T\n---\nText.\n"; got != want {
		t.Errorf("front matter added: %q, want %q", got, want)
	}
}
