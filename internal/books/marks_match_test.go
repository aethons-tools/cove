package books

import (
	"testing"

	"github.com/aethons-tools/cove/internal/books/tree"
)

// matched parses base and goal (ids from {} and {N:1000}) and runs matchIDs
// on their docs.
func matched(t *testing.T, base, goal string) (b, g *tree.Page, relabel map[string]string) {
	t.Helper()
	b, _ = tree.FromMarkdown("help", "a.md", base, &tree.Counter{}, nil)
	g, _ = tree.FromMarkdown("help", "a.md", goal, &tree.Counter{N: 1000}, nil)
	relabel = map[string]string{}
	matchIDs(b.Doc, g.Doc, relabel)
	return b, g, relabel
}

// idsOf lists the ids of n's subtree in preorder.
func idsOf(n *tree.Node) []string {
	var out []string
	var walk func(n *tree.Node)
	walk = func(n *tree.Node) {
		if id := n.ID(); id != "" {
			out = append(out, id)
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(n)
	return out
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestMatchIDsSameTextKeepsEveryID(t *testing.T) {
	text := "# T\n\nOne.\n\n* a\n* b\n\n| x | y |\n| - | - |\n| 1 | 2 |\n"
	b, g, _ := matched(t, text, text)
	if got, want := idsOf(g.Doc), idsOf(b.Doc); !sameStrings(got, want) || len(want) == 0 {
		t.Errorf("goal ids %v, want %v", got, want)
	}
}

func TestMatchIDsAddedRow(t *testing.T) {
	b, g, _ := matched(t,
		"| x | y |\n| - | - |\n| 1 | 2 |\n",
		"| x | y |\n| - | - |\n| 1 | 2 |\n| 3 | 4 |\n")
	bt, gt := b.Doc.Content[0], g.Doc.Content[0]
	if gt.ID() != bt.ID() {
		t.Fatalf("table id %s, want %s", gt.ID(), bt.ID())
	}
	if len(gt.Content) != 3 || len(bt.Content) != 2 {
		t.Fatalf("rows: goal %d base %d", len(gt.Content), len(bt.Content))
	}
	for i := 0; i < 2; i++ {
		if !sameStrings(idsOf(gt.Content[i]), idsOf(bt.Content[i])) {
			t.Errorf("row %d ids %v, want %v", i, idsOf(gt.Content[i]), idsOf(bt.Content[i]))
		}
	}
	for _, id := range idsOf(gt.Content[2]) {
		if n, _ := ParseTreeID(id); n <= 1000 {
			t.Errorf("new row kept a base-range id %s", id)
		}
	}
}

func TestMatchIDsRewordedParagraph(t *testing.T) {
	b, g, relabel := matched(t, "The quick brown fox jumps.\n", "The quick red fox jumps.\n")
	if g.Doc.Content[0].ID() != b.Doc.Content[0].ID() {
		t.Errorf("paragraph id %s, want %s", g.Doc.Content[0].ID(), b.Doc.Content[0].ID())
	}
	if len(relabel) != 1 {
		t.Errorf("relabel = %v", relabel)
	}
}

func TestMatchIDsUnrelatedParagraph(t *testing.T) {
	b, g, relabel := matched(t, "The quick brown fox jumps over.\n", "Something else entirely here now.\n")
	if g.Doc.Content[0].ID() == b.Doc.Content[0].ID() {
		t.Errorf("unrelated paragraph took the base id")
	}
	if n, _ := ParseTreeID(g.Doc.Content[0].ID()); n <= 1000 {
		t.Errorf("goal id %s lost", g.Doc.Content[0].ID())
	}
	if len(relabel) != 0 {
		t.Errorf("relabel = %v", relabel)
	}
}

func TestMatchIDsListItemInserted(t *testing.T) {
	b, g, _ := matched(t, "* one\n* two\n* three\n", "* one\n* two\n* new item\n* three\n")
	bl, gl := b.Doc.Content[0], g.Doc.Content[0]
	if gl.ID() != bl.ID() || len(gl.Content) != 4 {
		t.Fatalf("list id %s want %s, items %d", gl.ID(), bl.ID(), len(gl.Content))
	}
	for gi, bi := range map[int]int{0: 0, 1: 1, 3: 2} {
		if !sameStrings(idsOf(gl.Content[gi]), idsOf(bl.Content[bi])) {
			t.Errorf("item %d ids %v, want %v", gi, idsOf(gl.Content[gi]), idsOf(bl.Content[bi]))
		}
	}
	if n, _ := ParseTreeID(gl.Content[2].ID()); n <= 1000 {
		t.Errorf("new item has id %s", gl.Content[2].ID())
	}
}

func TestMatchIDsRelabelMap(t *testing.T) {
	b, g, relabel := matched(t, "# T\n\nThe quick brown fox jumps.\n\nKept.\n", "# T\n\nThe quick red fox jumps.\n\nKept.\n\nBrand new thing.\n")
	// Heading and Kept match exactly, the first paragraph by words; the new one is no match.
	if len(relabel) != 3 {
		t.Fatalf("relabel = %v", relabel)
	}
	newest := g.Doc.Content[3].ID()
	if _, ok := relabel[newest]; ok {
		t.Errorf("the new paragraph %s is relabelled", newest)
	}
	for i := 0; i < 3; i++ {
		if got := relabel[g.Doc.Content[i].ID()]; got != "" && got != b.Doc.Content[i].ID() {
			t.Errorf("relabel[%d] = %s", i, got)
		}
	}
}
