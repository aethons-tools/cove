package tree

import (
	"slices"
	"testing"
)

func rbOld() Pages {
	return pagesOf(
		pg("p1", "a.md", doc(
			heading("n1", 1, "A"),
			ps("n2", "a b c d"),
			table("n3", row("n4", header("n5", "x")), row("n6", cell("n7", "y"))),
			codeBlock("n8", "", "x"),
			heading("n9", 2, "Sub"),
		), Field{Key: "summary", Value: "old"}),
		pg("p2", "two.md", doc(heading("n20", 1, "Two"))),
		pg("p3", "three.md", doc(heading("n30", 1, "Three"))),
	)
}

func rbText(id string, was, now string) Edit {
	w, n := []*Node{txt(was)}, []*Node{txt(now)}
	return Edit{Op: OpText, Page: "p1", Node: id, Was: w, Now: n, Base: hashRuns(w)}
}

func rbRows() Pages {
	return pagesOf(pg("p1", "a.md", doc(heading("n1", 1, "A"),
		table("n3", row("n4", header("n5", "x")), row("n6", cell("n7", "r1")), row("n8", cell("n9", "r2")), row("n10", cell("n11", "r3"))))))
}

func rbInsert(id, after string) Edit {
	return Edit{Op: OpInsert, Page: "p1", Parent: "n3", After: after, Content: row(id, cell(id+"c", "new"))}
}

func TestRebase(t *testing.T) {
	old := rbOld()
	n3, n8 := old["p1"].Doc.Content[2], old["p1"].Doc.Content[3]
	n9 := old["p1"].Doc.Content[4]
	// change returns old with f applied to p1.
	change := func(f func(p1, p2 *Page)) Pages {
		w := rbOld()
		f(w["p1"], w["p2"])
		return w
	}
	same := change(func(p1, p2 *Page) { p2.Doc.Content[0].Content = []*Node{txt("Zwei")} })
	attrsEdit := func(node string, base *Node, k string, v any) Edit {
		return Edit{Op: OpAttrs, Page: "p1", Node: node, Attrs: map[string]any{k: v}, Base: hashAttrs(base.Attrs, []string{k})}
	}
	tests := []struct {
		name      string
		edits     []Edit
		new       Pages
		want      func() []Edit
		wantStale []string
	}{
		{"untouched", []Edit{rbText("n2", "a b c d", "A b c d")}, same,
			func() []Edit { return []Edit{rbText("n2", "a b c d", "A b c d")} }, nil},
		{"text, other words", []Edit{rbText("n2", "a b c d", "A b c d")},
			change(func(p1, _ *Page) { p1.Doc.Content[1].Content = []*Node{txt("a b c D")} }),
			func() []Edit { return []Edit{rbText("n2", "a b c D", "A b c D")} }, nil},
		{"text, same words", []Edit{rbText("n2", "a b c d", "a B c d")},
			change(func(p1, _ *Page) { p1.Doc.Content[1].Content = []*Node{txt("a X c d")} }),
			func() []Edit { return []Edit{rbText("n2", "a b c d", "a B c d")} }, []string{"n2"}},
		{"text, already there", []Edit{rbText("n2", "a b c d", "A b c d")},
			change(func(p1, _ *Page) { p1.Doc.Content[1].Content = []*Node{txt("A b c d")} }),
			func() []Edit { return nil }, nil},
		{"text, attrs moved", []Edit{rbText("n1", "A", "AA")},
			change(func(p1, _ *Page) { p1.Doc.Content[0].Attrs["level"] = 3 }),
			func() []Edit { return []Edit{rbText("n1", "A", "AA")} }, nil},
		{"text, node gone", []Edit{rbText("n2", "a b c d", "A b c d")},
			change(func(p1, _ *Page) { p1.Doc.Content = slices.Delete(p1.Doc.Content, 1, 2) }),
			func() []Edit { return []Edit{rbText("n2", "a b c d", "A b c d")} }, []string{"n2"}},
		{"delete, subtree changed", []Edit{{Op: OpDelete, Page: "p1", Node: "n3", Base: Hash(n3)}},
			change(func(p1, _ *Page) { p1.Doc.Content[2].Content[1].Content[0].Content = []*Node{txt("z")} }),
			func() []Edit { return []Edit{{Op: OpDelete, Page: "p1", Node: "n3", Base: Hash(n3)}} }, []string{"n3"}},
		{"delete, already gone", []Edit{{Op: OpDelete, Page: "p1", Node: "n3", Base: Hash(n3)}},
			change(func(p1, _ *Page) { p1.Doc.Content = slices.Delete(p1.Doc.Content, 2, 3) }),
			func() []Edit { return nil }, nil},
		{"delete, moved to another page", []Edit{{Op: OpDelete, Page: "p1", Node: "n8", Base: Hash(n8)}},
			change(func(p1, p2 *Page) {
				p2.Doc.Content = append(p2.Doc.Content, p1.Doc.Content[3])
				p1.Doc.Content = slices.Delete(p1.Doc.Content, 3, 4)
			}),
			func() []Edit { return []Edit{{Op: OpDelete, Page: "p1", Node: "n8", Base: Hash(n8)}} }, []string{"n8"}},
		{"attrs, other key", []Edit{attrsEdit("n8", n8, "language", "go")},
			change(func(p1, _ *Page) { p1.Doc.Content[3].Content = []*Node{txt("y")} }),
			func() []Edit { return []Edit{attrsEdit("n8", n8, "language", "go")} }, nil},
		{"attrs, same key", []Edit{attrsEdit("n9", n9, "level", 2)},
			change(func(p1, _ *Page) { p1.Doc.Content[4].Attrs["level"] = 3 }),
			func() []Edit { return []Edit{attrsEdit("n9", n9, "level", 2)} }, []string{"n9"}},
		{"attrs, already there", []Edit{attrsEdit("n9", n9, "level", 4)},
			change(func(p1, _ *Page) { p1.Doc.Content[4].Attrs["level"] = 4 }),
			func() []Edit { return nil }, nil},
		{"insert, parent gone", []Edit{rbInsert("n40", "n4")},
			change(func(p1, _ *Page) { p1.Doc.Content = slices.Delete(p1.Doc.Content, 2, 3) }),
			func() []Edit { return []Edit{rbInsert("n40", "n4")} }, []string{""}},
		{"front, field changed", []Edit{{Op: OpFront, Page: "p1", Field: "summary", Value: strp("mine"), Base: hashText("old")}},
			change(func(p1, _ *Page) { p1.Front[0].Value = "theirs" }),
			func() []Edit {
				return []Edit{{Op: OpFront, Page: "p1", Field: "summary", Value: strp("mine"), Base: hashText("old")}}
			}, []string{""}},
		{"front, already the value", []Edit{{Op: OpFront, Page: "p1", Field: "summary", Value: strp("mine"), Base: hashText("old")}},
			change(func(p1, _ *Page) { p1.Front[0].Value = "mine" }),
			func() []Edit { return nil }, nil},
		{"remove page, changed", []Edit{{Op: OpRemovePage, Page: "p2", Base: PageHash(old["p2"])}},
			change(func(_, p2 *Page) { p2.Doc.Content[0].Content = []*Node{txt("Zwei")} }),
			func() []Edit { return []Edit{{Op: OpRemovePage, Page: "p2", Base: PageHash(old["p2"])}} }, []string{""}},
		{"remove page, already gone", []Edit{{Op: OpRemovePage, Page: "p2", Base: PageHash(old["p2"])}},
			func() Pages { w := rbOld(); delete(w, "p2"); return w }(),
			func() []Edit { return nil }, nil},
		{"move page, path taken", []Edit{{Op: OpMovePage, Page: "p2", Path: "new.md"}},
			func() Pages { w := rbOld(); w["p3"].Path = "new.md"; return w }(),
			func() []Edit { return []Edit{{Op: OpMovePage, Page: "p2", Path: "new.md"}} }, []string{""}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, probs := Rebase(tc.edits, old, tc.new)
			want := tc.want()
			if gj, wj := mustJSON(t, got), mustJSON(t, want); gj != wj {
				t.Errorf("edits:\n got  %s\n want %s", gj, wj)
			}
			var stales []string
			for _, p := range probs {
				if p.Code != "stale" || p.Request != "" {
					t.Errorf("problem = %+v, want a stale one with no request", p)
				}
				stales = append(stales, p.Node)
			}
			if !slices.Equal(stales, tc.wantStale) {
				t.Errorf("stale nodes = %v, want %v", stales, tc.wantStale)
			}
		})
	}
}

func TestRebaseInsertAfterAGoneSibling(t *testing.T) {
	old := rbRows()
	del := func(ids ...string) Pages {
		w := rbRows()
		tb := w["p1"].Doc.Content[1]
		tb.Content = slices.DeleteFunc(tb.Content, func(n *Node) bool { return slices.Contains(ids, n.ID()) })
		return w
	}
	for _, tc := range []struct {
		name  string
		new   Pages
		after string
	}{
		{"r2 gone", del("n8"), "n6"},
		{"r1 and r2 gone", del("n6", "n8"), "n4"},
		{"all gone", del("n4", "n6", "n8"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, id := range []string{"n40", "n41"} { // two requests' inserts after r2
				got, probs := Rebase([]Edit{rbInsert(id, "n8")}, old, tc.new)
				if len(probs) != 0 {
					t.Fatalf("problems: %+v", probs)
				}
				if want := []Edit{rbInsert(id, tc.after)}; mustJSON(t, got) != mustJSON(t, want) {
					t.Errorf("got %s, want %s", mustJSON(t, got), mustJSON(t, want))
				}
			}
		})
	}
	// A move follows the same rule.
	mv := Edit{Op: OpMove, Page: "p1", Node: "n10", Parent: "n3", After: "n8"}
	got, probs := Rebase([]Edit{mv}, old, del("n8"))
	if want := mv; len(probs) != 0 || len(got) != 1 || got[0].After != "n6" {
		t.Errorf("move: got %+v %+v, want after n6 (%+v)", got, probs, want)
	}
}

func TestRebaseChains(t *testing.T) {
	old := rbRows()
	edits := []Edit{rbInsert("n40", "n8"), rbInsert("n41", "n40")}
	w := rbRows()
	tb := w["p1"].Doc.Content[1]
	tb.Content = slices.DeleteFunc(tb.Content, func(n *Node) bool { return n.ID() == "n8" })
	got, probs := Rebase(edits, old, w)
	if len(probs) != 0 {
		t.Fatalf("problems: %+v", probs)
	}
	want := []Edit{rbInsert("n40", "n6"), rbInsert("n41", "n40")}
	if mustJSON(t, got) != mustJSON(t, want) {
		t.Errorf("got %s\nwant %s", mustJSON(t, got), mustJSON(t, want))
	}
	if res, probs := Apply(w, got); len(probs) != 0 {
		t.Errorf("rebased edits don't apply: %+v", probs)
	} else if ids := blockIDs(res["p1"].Doc.Content[1]); !slices.Contains(ids, "n41") {
		t.Errorf("n41 missing: %v", ids)
	}
}

func TestRebaseLeavesInputsAlone(t *testing.T) {
	old := rbOld()
	nw := rbOld()
	nw["p1"].Doc.Content[1].Content = []*Node{txt("a b c D")}
	edits := []Edit{rbText("n2", "a b c d", "A b c d"), rbInsert("n40", "n4"),
		{Op: OpFront, Page: "p1", Field: "summary", Value: strp("v"), Base: hashText("old")}}
	snap := func() string { return mustJSON(t, []any{old, nw, edits}) }
	before := snap()
	got, _ := Rebase(edits, old, nw)
	if after := snap(); after != before {
		t.Errorf("inputs changed:\n before %s\n after  %s", before, after)
	}
	// Changing the result must not change the inputs either.
	got[0].Now[0].Text = "zzz"
	got[1].Content.Content[0].Content[0].Text = "zzz"
	*got[2].Value = "zzz"
	if after := snap(); after != before {
		t.Errorf("result shares memory with inputs")
	}
}

func TestRebaseMergedTextSharesNoMarks(t *testing.T) {
	old := rbOld()
	nw := rbOld()
	nw["p1"].Doc.Content[1].Content = []*Node{txt("A b c d")}
	was := []*Node{txt("a b c d")}
	now := []*Node{txt("a b c "), txt("d", link("https://x"))}
	edits := []Edit{{Op: OpText, Page: "p1", Node: "n2", Was: was, Now: now, Base: hashRuns(was)}}
	got, probs := Rebase(edits, old, nw)
	if len(probs) > 0 || len(got) != 1 {
		t.Fatalf("got %v, problems %v", got, probs)
	}
	last := got[0].Now[len(got[0].Now)-1]
	if PlainText(&Node{Type: TypeParagraph, Content: got[0].Now}) != "A b c d" || len(last.Marks) != 1 {
		t.Fatalf("now = %s", mustJSON(t, got[0].Now))
	}
	last.Marks[0].Attrs["href"] = "https://changed"
	if h := edits[0].Now[1].Marks[0].Attrs["href"]; h != "https://x" {
		t.Errorf("Rebase shares mark attrs with its input: href = %v", h)
	}
}
