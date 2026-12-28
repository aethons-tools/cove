package jam

import (
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
)

// A remove-page written while pages had paths moves to PageHash when its base
// was good, as its request's base and earlier edits give the page; a stale
// one stays stale.
func TestRemovePageBases(t *testing.T) {
	ctr := &tree.Counter{}
	p1 := snapPage(t, ctr, "start.md", "# Start\n\nHello.\n")
	p2 := snapPage(t, ctr, "other.md", "# Other\n\nOne.\n")
	paths := map[string]string{p1.ID: "start.md", p2.ID: "guides/other.md"}
	one := p2.Doc.Content[1]
	reword := tree.FillBase(tree.Pages{p2.ID: p2}, tree.Edit{Op: tree.OpText, Page: p2.ID, Node: one.ID(), Now: []*tree.Node{tree.Text("Two.")}})
	reworded, _ := tree.Apply(tree.Pages{p2.ID: p2}, []tree.Edit{reword})
	remove := func(id, base string) tree.Edit { return tree.Edit{Op: tree.OpRemovePage, Page: id, Base: base} }
	s := snapOf(nil, []*tree.Page{p1, p2},
		books.TreeRequest{ID: "A", Edits: []tree.Edit{remove(p1.ID, tree.PathPageHash(p1, "start.md"))}},
		books.TreeRequest{ID: "B", Edits: []tree.Edit{remove(p1.ID, tree.PathPageHash(p1, "elsewhere.md"))}},
		books.TreeRequest{ID: "C", After: []string{"D"}, Edits: []tree.Edit{remove(p2.ID, tree.PathPageHash(reworded[p2.ID], "guides/other.md"))}},
		books.TreeRequest{ID: "D", Edits: []tree.Edit{reword}},
		books.TreeRequest{ID: "E", Edits: []tree.Edit{reword, remove(p2.ID, tree.PathPageHash(reworded[p2.ID], "guides/other.md"))}},
	)
	got := map[string]bool{}
	for _, q := range removePageBases(s, paths) {
		got[q.ID] = true
	}
	if len(got) != 3 || !got["A"] || !got["C"] || !got["E"] {
		t.Errorf("changed %v; want A, C and E", got)
	}
	for id, want := range map[string]string{
		"A": tree.PageHash(p1),
		"B": tree.PathPageHash(p1, "elsewhere.md"),
		"C": tree.PageHash(reworded[p2.ID]),
		"E": tree.PageHash(reworded[p2.ID]),
	} {
		edits := s.Requests[id].Edits
		if e := edits[len(edits)-1]; e.Base != want {
			t.Errorf("%s's remove-page base = %s; want %s", id, e.Base, want)
		}
	}
	if _, goal, probs := s.Goal("C"); len(probs) > 0 || goal[p2.ID] != nil {
		t.Errorf("C's goal keeps %s, problems %+v", p2.ID, probs)
	}
}
