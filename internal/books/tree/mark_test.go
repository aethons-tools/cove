package tree

import (
	"encoding/json"
	"testing"
)

func mkBase() Pages {
	return pagesOf(pg("p1", "a.md", doc(
		heading("n1", 1, "Title"),
		ps("n2", "the red fox"),
		table("n3", row("n4", cell("n40", "x"))),
		ps("n5", "gone"),
	)))
}

func textEdit(page, node string, was, now []*Node) Edit {
	return Edit{Op: OpText, Page: page, Node: node, Was: was, Now: now, Base: hashRuns(was)}
}

func reqMark(typ, req string) Mark {
	return Mark{Type: typ, Attrs: map[string]any{AttrReq: req}}
}

func TestGoal(t *testing.T) {
	base := mkBase()
	a := RequestEdits{ID: "A", Edits: []Edit{{Op: OpInsert, Page: "p1", After: "n5", Content: ps("n7", "new")}}}
	b := RequestEdits{ID: "B", After: []string{"A"}, Edits: []Edit{textEdit("p1", "n7", []*Node{txt("new")}, []*Node{txt("newer")})}}
	c := RequestEdits{ID: "C", Edits: []Edit{textEdit("p1", "n2", []*Node{txt("the red fox")}, []*Node{txt("C")})}}
	reqs := []RequestEdits{a, b, c}

	g, probs := Goal(base, reqs, "B")
	if len(probs) != 0 {
		t.Fatalf("problems: %v", probs)
	}
	n7, _, _, ok := locate(g["p1"], "n7")
	if !ok || PlainText(n7) != "newer" {
		t.Errorf("B's goal n7 = %v", n7)
	}
	if n2, _, _, _ := locate(g["p1"], "n2"); PlainText(n2) != "the red fox" {
		t.Errorf("C applied in B's goal: %q", PlainText(n2))
	}

	g, _ = Goal(base, reqs, "A")
	n7, _, _, _ = locate(g["p1"], "n7")
	if PlainText(n7) != "new" {
		t.Errorf("A's goal n7 = %q", PlainText(n7))
	}

	// B's edit is stale when A isn't in its closure.
	b2 := b
	b2.After = nil
	_, probs = Goal(base, []RequestEdits{a, b2}, "B")
	if len(probs) != 1 || probs[0].Request != "B" || probs[0].Code != "stale" {
		t.Errorf("stale problems: %v", probs)
	}

	// An after cycle: only A's own edits.
	a3 := RequestEdits{ID: "A", After: []string{"B"}, Edits: []Edit{textEdit("p1", "n2", []*Node{txt("the red fox")}, []*Node{txt("A")})}}
	b3 := RequestEdits{ID: "B", After: []string{"A"}, Edits: []Edit{textEdit("p1", "n5", []*Node{txt("gone")}, []*Node{txt("B")})}}
	g, probs = Goal(base, []RequestEdits{a3, b3}, "A")
	n2, _, _, _ := locate(g["p1"], "n2")
	n5, _, _, _ := locate(g["p1"], "n5")
	if len(probs) != 0 || PlainText(n2) != "A" || PlainText(n5) != "gone" {
		t.Errorf("cycle: %v %q %q", probs, PlainText(n2), PlainText(n5))
	}
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMarkPages(t *testing.T) {
	ch := func(change string) map[string]any { return map[string]any{AttrChange: change, AttrReq: "R1"} }
	newRow := withAttrs(row("n8", cell("n80", "y")), ch(ChangeNew))
	tests := []struct {
		name  string
		edits []Edit
		want  *Node
	}{
		{"insert", []Edit{{Op: OpInsert, Page: "p1", Parent: "n3", After: "n4", Content: row("n8", cell("n80", "y"))}},
			doc(heading("n1", 1, "Title"), ps("n2", "the red fox"), table("n3", row("n4", cell("n40", "x")), newRow), ps("n5", "gone"))},
		{"delete", []Edit{{Op: OpDelete, Page: "p1", Node: "n5", Base: Hash(mkBase()["p1"].Doc.Content[3])}},
			doc(heading("n1", 1, "Title"), ps("n2", "the red fox"), table("n3", row("n4", cell("n40", "x"))), withAttrs(ps("n5", "gone"), ch(ChangeOld)))},
		{"move", []Edit{{Op: OpMove, Page: "p1", Node: "n2", After: "n5"}},
			doc(heading("n1", 1, "Title"), table("n3", row("n4", cell("n40", "x"))), ps("n5", "gone"), withAttrs(ps("n2", "the red fox"), ch(ChangeMoved)))},
		{"text", []Edit{textEdit("p1", "n2", []*Node{txt("the red fox")}, []*Node{txt("the blue fox")})},
			doc(heading("n1", 1, "Title"), withAttrs(para("n2", txt("the "), txt("red", reqMark(MarkDel, "R1")), txt("blue", reqMark(MarkIns, "R1")), txt(" fox")), ch(ChangeChanged)),
				table("n3", row("n4", cell("n40", "x"))), ps("n5", "gone"))},
		{"attrs", []Edit{{Op: OpAttrs, Page: "p1", Node: "n1", Attrs: map[string]any{"level": 2}, Base: hashAttrs(mkBase()["p1"].Doc.Content[0].Attrs, []string{"level"})}},
			doc(withAttrs(heading("n1", 2, "Title"), ch(ChangeChanged)), ps("n2", "the red fox"), table("n3", row("n4", cell("n40", "x"))), ps("n5", "gone"))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ov := MarkPages(mkBase(), []RequestEdits{{ID: "R1", Edits: tt.edits}})
			if len(ov.Problems) != 0 {
				t.Fatalf("problems: %v", ov.Problems)
			}
			if got, want := jsonOf(t, ov.Pages["p1"].Doc), jsonOf(t, tt.want); got != want {
				t.Errorf("\n got  %s\n want %s", got, want)
			}
			ids := blockIDs(ov.Pages["p1"].Doc)
			seen := map[string]bool{}
			for _, id := range ids {
				if seen[id] {
					t.Errorf("id %s twice", id)
				}
				seen[id] = true
			}
		})
	}

	t.Run("add page", func(t *testing.T) {
		add := Edit{Op: OpAddPage, Page: "p2", Book: "arch", Path: "b.md", Content: doc(heading("n9", 1, "B"))}
		ov := MarkPages(mkBase(), []RequestEdits{{ID: "R1", Edits: []Edit{add}}})
		if p := ov.Pages["p2"]; p == nil || p.Doc.Attr(AttrChange) != ChangeNew || p.Doc.Attr(AttrReq) != "R1" {
			t.Errorf("added page: %v", p)
		}
	})
	t.Run("remove page", func(t *testing.T) {
		rm := Edit{Op: OpRemovePage, Page: "p1", Base: PageHash(mkBase()["p1"])}
		ov := MarkPages(mkBase(), []RequestEdits{{ID: "R1", Edits: []Edit{rm}}})
		if p := ov.Pages["p1"]; p == nil || p.Doc.Attr(AttrChange) != ChangeOld || len(p.Doc.Content) != 4 {
			t.Errorf("removed page: %v", p)
		}
	})
}

func withAttrs(n *Node, attrs map[string]any) *Node {
	for k, v := range attrs {
		n.Attrs[k] = v
	}
	return n
}

func TestMarkPagesTwoRequestsOnOneParagraph(t *testing.T) {
	r1 := RequestEdits{ID: "R1", Edits: []Edit{textEdit("p1", "n2", []*Node{txt("the red fox")}, []*Node{txt("the blue fox")})}}
	r2 := RequestEdits{ID: "R2", After: []string{"R1"}, Edits: []Edit{textEdit("p1", "n2", []*Node{txt("the blue fox")}, []*Node{txt("the blue cat")})}}
	ov := MarkPages(mkBase(), []RequestEdits{r1, r2})
	if len(ov.Problems) != 0 {
		t.Fatal(ov.Problems)
	}
	n2, _, _, _ := locate(ov.Pages["p1"], "n2")
	want := []*Node{txt("the "), txt("red", reqMark(MarkDel, "R1")), txt("blue", reqMark(MarkIns, "R1")), txt(" "),
		txt("fox", reqMark(MarkDel, "R2")), txt("cat", reqMark(MarkIns, "R2"))}
	if got, w := jsonOf(t, n2.Content), jsonOf(t, want); got != w {
		t.Errorf("\n got  %s\n want %s", got, w)
	}
	if n2.Attr(AttrChange) != ChangeChanged || n2.Attr(AttrReq) != "R1" {
		t.Errorf("attrs %v: the first request marks it", n2.Attrs)
	}

	// R2 deletes what R1 inserted.
	r2 = RequestEdits{ID: "R2", After: []string{"R1"}, Edits: []Edit{textEdit("p1", "n2", []*Node{txt("the blue fox")}, []*Node{txt("the fox")})}}
	ov = MarkPages(mkBase(), []RequestEdits{r1, r2})
	n2, _, _, _ = locate(ov.Pages["p1"], "n2")
	want = []*Node{txt("the "), txt("red", reqMark(MarkDel, "R1")), txt("blue", reqMark(MarkIns, "R1"), reqMark(MarkDel, "R2")),
		txt(" ", reqMark(MarkDel, "R2")), txt("fox")}
	if got, w := jsonOf(t, n2.Content), jsonOf(t, want); got != w {
		t.Errorf("\n got  %s\n want %s", got, w)
	}
}

func TestMarkPagesSkipsStale(t *testing.T) {
	bad := textEdit("p1", "n2", []*Node{txt("other")}, []*Node{txt("x")})
	ov := MarkPages(mkBase(), []RequestEdits{{ID: "R1", Edits: []Edit{bad}}})
	if len(ov.Problems) != 1 || ov.Problems[0].Code != "stale" || ov.Problems[0].Request != "R1" {
		t.Errorf("problems: %v", ov.Problems)
	}
	samePages(t, ov.Pages, mkBase())
}

func TestMarkPagesLeavesBaseAlone(t *testing.T) {
	base := mkBase()
	before := jsonOf(t, base)
	edits := []RequestEdits{{ID: "R1", Edits: []Edit{
		textEdit("p1", "n2", []*Node{txt("the red fox")}, []*Node{txt("the blue fox")}),
		{Op: OpInsert, Page: "p1", Parent: "n3", Content: row("n8", cell("n80", "y"))},
		{Op: OpMove, Page: "p1", Node: "n5"},
	}}}
	MarkPages(base, edits)
	Goal(base, edits, "R1")
	if after := jsonOf(t, base); after != before {
		t.Errorf("base changed")
	}
}
