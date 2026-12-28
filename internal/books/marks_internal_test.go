package books

import (
	"reflect"
	"testing"

	"github.com/aethons-tools/cove/internal/books/tree"
)

// markInternal marks the pages whose files are under an area and adds a
// front edit to each open request that adds a page under one.
func TestMarkInternal(t *testing.T) {
	str := func(s string) *string { return &s }
	ts := TreeSet{
		Pages: []tree.Page{
			{ID: "p1", Book: "help", Front: []tree.Field{{Key: "internal", Value: "false"}, {Key: "summary", Value: "s"}}},
			{ID: "p2", Book: "help", Front: []tree.Field{{Key: "internal", Value: "no"}}},
			{ID: "p3", Book: "help"},
			{ID: "p4", Book: "guide"},
		},
		Requests: []TreeRequest{
			{ID: "COV-1", State: Approved, Edits: []tree.Edit{
				{Op: tree.OpAddPage, Page: "p9", Book: "help"},
				{Op: tree.OpAddPage, Page: "p8", Book: "help"},
			}},
			{ID: "COV-3", State: Proposed, Edits: []tree.Edit{
				{Op: tree.OpAddPage, Page: "p10", Book: "help"},
				{Op: tree.OpFront, Page: "p10", Field: "internal", Value: str("false")},
				{Op: tree.OpAddPage, Page: "p11", Book: "help"},
			}},
			{ID: "COV-2", State: Applied, Edits: []tree.Edit{{Op: tree.OpAddPage, Page: "p7", Book: "help"}}},
		},
	}
	paths := tree.PagePaths{"p1": "ops/a.md", "p2": "start.md", "p3": "b.md", "p4": "ops/x.md",
		"p9": "ops/new.md", "p8": "new.md", "p10": "ops/n.md", "p11": "ops/z.md", "p7": "ops/old.md"}
	markInternal(&ts, map[string][]string{"help": {"/ops/", ""}}, paths)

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
	front := func(page string) tree.Edit {
		return tree.Edit{Op: tree.OpFront, Page: page, Field: "internal", Value: str("true")}
	}
	if got, want := ts.Requests[0].Edits[2:], []tree.Edit{front("p9")}; !reflect.DeepEqual(got, want) {
		t.Errorf("added edits = %+v\nwant %+v", got, want)
	}
	// COV-3 sets p10's internal itself.
	if got, want := ts.Requests[1].Edits[3:], []tree.Edit{front("p11")}; !reflect.DeepEqual(got, want) {
		t.Errorf("COV-3's added edits = %+v\nwant %+v", got, want)
	}
	if len(ts.Requests[2].Edits) != 1 {
		t.Errorf("a closed request got edits: %+v", ts.Requests[2].Edits)
	}
}
