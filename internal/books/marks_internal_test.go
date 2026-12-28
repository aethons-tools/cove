package books

import (
	"reflect"
	"testing"

	"github.com/aethons-tools/cove/internal/books/tree"
)

// markInternal marks the pages under an area and adds a front edit to each
// open request that adds a page under one or moves a page there.
func TestMarkInternal(t *testing.T) {
	str := func(s string) *string { return &s }
	ts := TreeSet{
		Pages: []tree.Page{
			{ID: "p1", Book: "help", Path: "ops/a.md", Front: []tree.Field{{Key: "internal", Value: "false"}, {Key: "summary", Value: "s"}}},
			{ID: "p2", Book: "help", Path: "start.md", Front: []tree.Field{{Key: "internal", Value: "no"}}},
			{ID: "p3", Book: "help", Path: "b.md"},
			{ID: "p4", Book: "guide", Path: "ops/x.md"},
		},
		Requests: []TreeRequest{
			{ID: "COV-1", State: Approved, Edits: []tree.Edit{
				{Op: tree.OpAddPage, Page: "p9", Book: "help", Path: "ops/new.md"},
				{Op: tree.OpAddPage, Page: "p8", Book: "help", Path: "new.md"},
				{Op: tree.OpMovePage, Page: "p2", Path: "ops/start.md"},
				{Op: tree.OpMovePage, Page: "p3", Path: "ops/b.md"},
				{Op: tree.OpMovePage, Page: "p1", Path: "ops/c.md"},
			}},
			{ID: "COV-3", State: Proposed, Edits: []tree.Edit{
				{Op: tree.OpMovePage, Page: "p3", Path: "ops/b.md"},
				{Op: tree.OpFront, Page: "p3", Field: "internal", Value: str("true"), Base: ""},
				{Op: tree.OpAddPage, Page: "p10", Book: "help", Path: "n.md"},
				{Op: tree.OpMovePage, Page: "p10", Path: "ops/n.md"},
				{Op: tree.OpMovePage, Page: "p11", Path: "ops/z.md"},
			}},
			{ID: "COV-2", State: Applied, Edits: []tree.Edit{{Op: tree.OpAddPage, Page: "p7", Book: "help", Path: "ops/old.md"}}},
		},
	}
	markInternal(&ts, map[string][]string{"help": {"/ops/", ""}})

	wantFront := map[string][]tree.Field{
		"p1": {{Key: "internal", Value: "true"}, {Key: "summary", Value: "s"}},
		"p2": {{Key: "internal", Value: "no"}},
		"p3": nil,
		"p4": nil,
	}
	for _, p := range ts.Pages {
		if !reflect.DeepEqual(p.Front, wantFront[p.ID]) {
			t.Errorf("%s front = %+v, want %+v", p.ID, p.Front, wantFront[p.ID])
		}
	}
	noBase := tree.Edit{Op: tree.OpFront, Field: "internal", Value: str("true")}
	p9, p2, p3 := noBase, noBase, noBase
	p9.Page, p2.Page, p3.Page = "p9", "p2", "p3"
	p2 = tree.FillBase(tree.Pages{"p2": &ts.Pages[1]}, p2)
	if p2.Base == "" {
		t.Fatal("p2's front edit has no base")
	}
	got := ts.Requests[0].Edits[5:]
	if want := []tree.Edit{p9, p2, p3}; !reflect.DeepEqual(got, want) {
		t.Errorf("added edits = %+v\nwant %+v", got, want)
	}
	// COV-3 sets p3's internal itself; p10 is a page it adds, then moves
	// under ops; p11 is no page.
	p10 := noBase
	p10.Page = "p10"
	if got, want := ts.Requests[1].Edits[5:], []tree.Edit{p10}; !reflect.DeepEqual(got, want) {
		t.Errorf("COV-3's added edits = %+v\nwant %+v", got, want)
	}
	if len(ts.Requests[2].Edits) != 1 {
		t.Errorf("a closed request got edits: %+v", ts.Requests[2].Edits)
	}
}
