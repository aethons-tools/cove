package tree

import (
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"
)

func TestAssignIDsFillsMissing(t *testing.T) {
	goal := pagesOf(pg("p1", "a.md", doc(ps("n1", "a"), para("", txt("b")), bullets("", item("", para("", txt("c")))))))
	AssignIDs(goal, Pages{}, &seqIDs{})
	d := goal["p1"].Doc
	if d.Content[0].ID() != "n1" {
		t.Errorf("existing id changed to %q", d.Content[0].ID())
	}
	want := []string{"n7ps", "n7pt", "n7pu", "n7pv"}
	got := []string{d.Content[1].ID(), d.Content[2].ID(), d.Content[2].Content[0].ID(), d.Content[2].Content[0].Content[0].ID()}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("fresh ids = %v, want %v", got, want)
	}
}

func TestAssignIDsDuplicateKeepsTheOneInPlace(t *testing.T) {
	base := pagesOf(pg("p1", "a.md", doc(ps("n1", "a"), ps("n2", "b"))))
	idsOf := func(g Pages, p string) []string {
		var out []string
		for _, c := range g[p].Doc.Content {
			out = append(out, c.ID())
		}
		return out
	}

	// A paste after the original: the second keeps nothing, Diff gives one insert.
	goal := pagesOf(pg("p1", "a.md", doc(ps("n1", "a"), ps("n2", "b"), ps("n2", "b"))))
	AssignIDs(goal, base, &seqIDs{})
	if got := idsOf(goal, "p1"); got[0] != "n1" || got[1] != "n2" || got[2] == "n2" || got[2] == "" {
		t.Errorf("paste after: ids = %v", got)
	}
	edits := Diff(base, goal)
	if len(edits) != 1 || edits[0].Op != OpInsert || edits[0].After != "n2" {
		t.Errorf("paste after: edits = %s", mustJSON(t, edits))
	}

	// The copy first: the last one is in place and keeps n2.
	goal = pagesOf(pg("p1", "a.md", doc(ps("n2", "b"), ps("n1", "a"), ps("n2", "b"))))
	AssignIDs(goal, base, &seqIDs{})
	if got := idsOf(goal, "p1"); got[0] == "n2" || got[0] == "" || got[1] != "n1" || got[2] != "n2" {
		t.Errorf("copy first: ids = %v", got)
	}
	edits = Diff(base, goal)
	if len(edits) != 1 || edits[0].Op != OpInsert || edits[0].After != "" {
		t.Errorf("copy first: edits = %s", mustJSON(t, edits))
	}

	// Across two pages: the one on base's page keeps it.
	base2 := pagesOf(pg("p1", "a.md", doc(ps("n1", "a"))), pg("p2", "b.md", doc(ps("n2", "b"))))
	goal = pagesOf(pg("p1", "a.md", doc(ps("n1", "a"), ps("n2", "b"))), pg("p2", "b.md", doc(ps("n2", "b"))))
	AssignIDs(goal, base2, &seqIDs{})
	if goal["p1"].Doc.Content[1].ID() == "n2" || goal["p2"].Doc.Content[0].ID() != "n2" {
		t.Errorf("two pages: p1 has %s, p2 has %s", goal["p1"].Doc.Content[1].ID(), goal["p2"].Doc.Content[0].ID())
	}

	// A pasted subtree is wholly new: its children don't keep their ids.
	base3 := pagesOf(pg("p1", "a.md", doc(table("n3", row("n4", cell("n5", "x"))))))
	goal = pagesOf(pg("p1", "a.md", doc(table("n3", row("n4", cell("n5", "x"))), table("n3", row("n4", cell("n5", "x"))))))
	AssignIDs(goal, base3, &seqIDs{})
	edits = Diff(base3, goal)
	if len(edits) != 1 || edits[0].Op != OpInsert || len(blockIDs(edits[0].Content)) != 3 {
		t.Errorf("pasted table: edits = %s", mustJSON(t, edits))
	}
}

// mutated returns a copy of base with f applied, titles refreshed.
func mutated(base Pages, f func(ps Pages)) Pages {
	g := clonePages(base)
	f(g)
	for _, p := range g {
		p.Title = titleOf(p.Doc)
	}
	return g
}

type diffCase struct {
	name       string
	base, goal Pages
	want       []Edit
}

func diffCases() []diffCase {
	one := func(n *Node) Pages { return pagesOf(pg("p1", "a.md", doc(n))) }
	tbl := func() Pages {
		return pagesOf(pg("p1", "a.md", doc(heading("n1", 1, "T"), table("n3", row("n4", cell("n5", "x")), row("n6", cell("n7", "y"))))))
	}
	two := func() Pages {
		return pagesOf(pg("p1", "a.md", doc(heading("n1", 1, "T"), ps("n2", "one"))), pg("p2", "two.md", doc(heading("n20", 1, "Two"))),
			pg("p3", "z.md", doc(ps("n30", "z")), Field{Key: "summary", Value: "old"}, Field{Key: "read_when", Value: "r"}))
	}
	runs := func(s string) []*Node { return []*Node{txt(s)} }
	bl := bullets("n1", item("n2", ps("n3", "a")), item("n4", ps("n5", "b")), item("n6", ps("n7", "c")))
	tableBase := tbl()
	return []diffCase{
		{"nothing", tbl(), tbl(), nil},
		{"add row", tbl(), mutated(tbl(), func(g Pages) {
			t := g["p1"].Doc.Content[1]
			t.Content = append(t.Content, nil)
			copy(t.Content[2:], t.Content[1:])
			t.Content[1] = row("n8", cell("n9", "new"))
		}), []Edit{{Op: OpInsert, Page: "p1", Parent: "n3", After: "n4", Content: row("n8", cell("n9", "new"))}}},
		{"directive with attrs", one(para("n1", kbdRuns(" now")...)), one(para("n1", kbdRuns(" here")...)),
			[]Edit{{Op: OpText, Page: "p1", Node: "n1", Was: kbdRuns(" now"), Now: kbdRuns(" here"), Base: hashRuns(kbdRuns(" now"))}}},
		{"page with a directive", two(), mutated(two(), func(g Pages) {
			g["p9"] = pg("p9", "b.md", doc(heading("n9", 1, "B"), para("n10", kbdRuns(" now")...)))
		}), []Edit{{Op: OpAddPage, Page: "p9", Book: "arch", Path: "b.md", Label: "arch/b", Content: doc(heading("n9", 1, "B"), para("n10", kbdRuns(" now")...))}}},
		{"one word", one(ps("n1", "one two three")), one(ps("n1", "one TWO three")),
			[]Edit{{Op: OpText, Page: "p1", Node: "n1", Was: runs("one two three"), Now: runs("one TWO three"), Base: hashRuns(runs("one two three"))}}},
		{"delete subtree", tbl(), mutated(tbl(), func(g Pages) { g["p1"].Doc.Content = g["p1"].Doc.Content[:1] }),
			[]Edit{{Op: OpDelete, Page: "p1", Node: "n3", Base: Hash(tableBase["p1"].Doc.Content[1])}}},
		{"move item", one(bl), one(bullets("n1", bl.Content[2], bl.Content[0], bl.Content[1])),
			[]Edit{{Op: OpMove, Page: "p1", Node: "n6", Parent: "n1"}}},
		{"move out of delete", pagesOf(pg("p1", "a.md", doc(heading("n1", 1, "T"), bullets("n2", item("n3", ps("n4", "a")))))),
			pagesOf(pg("p1", "a.md", doc(heading("n1", 1, "T"), ps("n4", "a")))),
			[]Edit{{Op: OpMove, Page: "p1", Node: "n4", After: "n1"},
				{Op: OpDelete, Page: "p1", Node: "n2", Base: Hash(bullets("n2", item("n3")))}}},
		{"wrap", pagesOf(pg("p1", "a.md", doc(heading("n1", 1, "T"), ps("n2", "x")))),
			pagesOf(pg("p1", "a.md", doc(heading("n1", 1, "T"), blockOf("n3", TypeBlockquote, nil, ps("n2", "x"))))),
			[]Edit{{Op: OpInsert, Page: "p1", After: "n1", Content: blockOf("n3", TypeBlockquote, nil)},
				{Op: OpMove, Page: "p1", Node: "n2", Parent: "n3"}}},
		{"new with new child", one(heading("n1", 1, "T")),
			pagesOf(pg("p1", "a.md", doc(heading("n1", 1, "T"), bullets("n2", item("n3", ps("n4", "a")))))),
			[]Edit{{Op: OpInsert, Page: "p1", After: "n1", Content: bullets("n2", item("n3", ps("n4", "a")))}}},
		{"attrs", one(heading("n1", 1, "A")), pagesOf(pg("p1", "a.md", doc(heading("n1", 2, "A")))),
			[]Edit{{Op: OpAttrs, Page: "p1", Node: "n1", Attrs: map[string]any{"level": 2}, Base: hashAttrs(map[string]any{"level": 1}, []string{"level"})}}},
		{"removed attr", one(bullets("n1", blockOf("n2", TypeListItem, map[string]any{"checked": true}, ps("n3", "a")))),
			one(bullets("n1", blockOf("n2", TypeListItem, nil, ps("n3", "a")))),
			[]Edit{{Op: OpAttrs, Page: "p1", Node: "n2", Attrs: map[string]any{"checked": nil}, Base: hashAttrs(map[string]any{"checked": true}, []string{"checked"})}}},
		{"removed code language", one(codeBlock("n1", "go", "x")), one(&Node{Type: TypeCodeBlock, Attrs: map[string]any{"id": "n1"}, Content: []*Node{txt("x")}}),
			[]Edit{{Op: OpAttrs, Page: "p1", Node: "n1", Attrs: map[string]any{"language": nil}, Base: hashAttrs(map[string]any{"language": "go"}, []string{"language"})}}},
		{"text and attrs", one(heading("n1", 2, "A")), one(heading("n1", 3, "B")),
			[]Edit{{Op: OpAttrs, Page: "p1", Node: "n1", Attrs: map[string]any{"level": 3}, Base: hashAttrs(map[string]any{"level": 2}, []string{"level"})},
				{Op: OpText, Page: "p1", Node: "n1", Was: runs("A"), Now: runs("B"), Base: hashRuns(runs("A"))}}},
		{"cross page", two(), mutated(two(), func(g Pages) {
			g["p1"].Doc.Content = g["p1"].Doc.Content[:1]
			g["p2"].Doc.Content = append(g["p2"].Doc.Content, ps("n2", "one"))
		}), []Edit{{Op: OpMove, Page: "p2", Node: "n2", After: "n20"}}},
		{"add page", two(), mutated(two(), func(g Pages) {
			g["p9"] = pg("p9", "b.md", doc(heading("n9", 1, "B")), Field{Key: "summary", Value: "S"}, Field{Key: "read_when", Value: "w"})
		}), []Edit{{Op: OpAddPage, Page: "p9", Book: "arch", Path: "b.md", Label: "arch/b", Content: doc(heading("n9", 1, "B"))},
			{Op: OpFront, Page: "p9", Field: "summary", Value: strp("S")}, {Op: OpFront, Page: "p9", Field: "read_when", Value: strp("w")}}},
		{"remove page", two(), mutated(two(), func(g Pages) { delete(g, "p2") }),
			[]Edit{{Op: OpRemovePage, Page: "p2", Base: PageHash(two()["p2"])}}},
		{"rename page", two(), mutated(two(), func(g Pages) { g["p2"].Path = "three.md" }),
			[]Edit{{Op: OpMovePage, Page: "p2", Book: "arch", Path: "three.md"}}},
		{"front", two(), mutated(two(), func(g Pages) {
			g["p3"].Front = []Field{{Key: "read_when", Value: "r2"}, {Key: "internal", Value: "true"}}
		}), []Edit{{Op: OpFront, Page: "p3", Field: "read_when", Value: strp("r2"), Base: hashText("r")},
			{Op: OpFront, Page: "p3", Field: "internal", Value: strp("true")},
			{Op: OpFront, Page: "p3", Field: "summary", Base: hashText("old")}}},
	}
}

func TestDiff(t *testing.T) {
	for _, c := range diffCases() {
		t.Run(c.name, func(t *testing.T) {
			got := Diff(c.base, c.goal)
			if g, w := mustJSON(t, got), mustJSON(t, c.want); g != w {
				t.Errorf("edits:\n got  %s\n want %s", g, w)
			}
		})
	}
}

func TestDiffApplyRoundTrip(t *testing.T) {
	for _, c := range diffCases() {
		t.Run(c.name, func(t *testing.T) {
			got, probs := Apply(c.base, Diff(c.base, c.goal))
			if len(probs) > 0 {
				t.Errorf("problems: %v", probs)
			}
			samePages(t, got, c.goal)
		})
	}
}

func TestDiffFrontOrderOnlyIsNothing(t *testing.T) {
	base := pagesOf(pg("p1", "a.md", doc(ps("n1", "a")), Field{Key: "a", Value: "1"}, Field{Key: "b", Value: "2"}))
	goal := mutated(base, func(g Pages) { g["p1"].Front[0], g["p1"].Front[1] = g["p1"].Front[1], g["p1"].Front[0] })
	if edits := Diff(base, goal); edits != nil {
		t.Errorf("edits = %s", mustJSON(t, edits))
	}
}

func TestDiffOneWordIsOneTextEdit(t *testing.T) {
	words := make([]string, 200)
	for i := range words {
		words[i] = fmt.Sprintf("w%d", i)
	}
	was := strings.Join(words, " ")
	words[100] = "CHANGED"
	base := pagesOf(pg("p1", "a.md", doc(ps("n1", was))))
	goal := pagesOf(pg("p1", "a.md", doc(ps("n1", strings.Join(words, " ")))))
	edits := Diff(base, goal)
	if len(edits) != 1 || edits[0].Op != OpText {
		t.Fatalf("edits = %s", mustJSON(t, edits))
	}
	changed := 0
	for _, s := range WordDiff(edits[0].Was, edits[0].Now) {
		if s.Op != "=" {
			changed++
		}
	}
	if changed != 2 {
		t.Errorf("word diff has %d changed segments, want 2", changed)
	}
}

func TestDiffLeavesArgumentsAlone(t *testing.T) {
	for _, c := range diffCases() {
		b, g := mustJSON(t, c.base), mustJSON(t, c.goal)
		Diff(c.base, c.goal)
		if mustJSON(t, c.base) != b || mustJSON(t, c.goal) != g {
			t.Errorf("%s: Diff changed its arguments", c.name)
		}
	}
}

func TestDiffOnCovesBooks(t *testing.T) {
	fsys := snapshotFS(t)
	counter := &Counter{}
	ran := map[string]int{}
	for _, rel := range bookPages(t, fsys, "metafore/books") {
		b, err := fs.ReadFile(fsys, "metafore/books/"+rel)
		if err != nil {
			t.Fatal(err)
		}
		book, rest, _ := strings.Cut(rel, "/")
		p, _ := FromMarkdown(book, rest, string(b), counter, nil)
		base := Pages{p.ID: p}
		if edits := Diff(base, clonePages(base)); edits != nil {
			t.Errorf("%s: Diff(p, p) = %s", rel, mustJSON(t, edits))
		}
		muts := []struct {
			name string
			do   func(doc *Node) bool
		}{
			{"delete third block", func(d *Node) bool {
				if len(d.Content) < 3 || (d.Content[2].Type == TypeHeading && d.Content[2].AttrInt("level") == 1) {
					return false
				}
				d.Content = append(d.Content[:2:2], d.Content[3:]...)
				return true
			}},
			{"reword first word", func(d *Node) bool {
				var hit bool
				var walk func(n *Node)
				walk = func(n *Node) {
					if hit {
						return
					}
					if n.Type == TypeParagraph && len(n.Content) > 0 && n.Content[0].Type == TypeText {
						n.Content[0].Text = "Reworded " + n.Content[0].Text
						hit = true
						return
					}
					for _, c := range n.Content {
						walk(c)
					}
				}
				walk(d)
				return hit
			}},
			{"add a row", func(d *Node) bool {
				var hit bool
				var walk func(n *Node)
				walk = func(n *Node) {
					if hit {
						return
					}
					if n.Type == TypeTable && len(n.Content) > 0 {
						r := cloneNode(n.Content[len(n.Content)-1])
						var strip func(*Node)
						strip = func(n *Node) {
							delete(n.Attrs, "id")
							for _, c := range n.Content {
								strip(c)
							}
						}
						strip(r)
						n.Content = append(n.Content, r)
						hit = true
						return
					}
					for _, c := range n.Content {
						walk(c)
					}
				}
				walk(d)
				return hit
			}},
			{"move last item first", func(d *Node) bool {
				var hit bool
				var walk func(n *Node)
				walk = func(n *Node) {
					if hit {
						return
					}
					if (n.Type == TypeBulletList || n.Type == TypeOrderedList) && len(n.Content) >= 2 {
						last := n.Content[len(n.Content)-1]
						n.Content = append([]*Node{last}, n.Content[:len(n.Content)-1]...)
						hit = true
						return
					}
					for _, c := range n.Content {
						walk(c)
					}
				}
				walk(d)
				return hit
			}},
		}
		for _, m := range muts {
			goal := clonePages(base)
			if !m.do(goal[p.ID].Doc) {
				continue
			}
			goal[p.ID].Title = titleOf(goal[p.ID].Doc)
			AssignIDs(goal, base, counter)
			edits := Diff(base, goal)
			if len(edits) != 1 {
				t.Errorf("%s: %s gives %d edits: %s", rel, m.name, len(edits), mustJSON(t, edits))
				continue
			}
			ran[m.name]++
			got, probs := Apply(base, edits)
			if len(probs) > 0 {
				t.Errorf("%s: %s: problems %v", rel, m.name, probs)
			}
			samePages(t, got, goal)
		}
	}
	for _, name := range []string{"delete third block", "reword first word", "add a row", "move last item first"} {
		if ran[name] == 0 {
			t.Errorf("mutation %q ran on no page", name)
		}
	}
}

func TestDiffRoundTripOntoRemovedPagePath(t *testing.T) {
	base := func() Pages {
		return pagesOf(pg("p1", "a.md", doc(ps("n1", "one"))), pg("p2", "b.md", doc(ps("n2", "two"))))
	}
	for _, c := range []struct {
		name string
		goal Pages
	}{
		{"delete and re-add at the same path", pagesOf(pg("p9", "a.md", doc(ps("n9", "new"), ps("n2", "two")), Field{Key: "summary", Value: "s"}), pg("p2", "b.md", doc(ps("n2", "two"))))},
		{"rename onto a removed page's path", pagesOf(pg("p2", "a.md", doc(ps("n2", "two"), ps("n3", "more")), Field{Key: "summary", Value: "s"}))},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := base()
			if g := c.goal["p2"]; g.Path == "a.md" {
				g.Label = "arch/b" // a move keeps the page's label
			}
			if c.name != "rename onto a removed page's path" {
				c.goal["p9"].Doc.Content = c.goal["p9"].Doc.Content[:1]
			}
			got, probs := Apply(b, Diff(b, c.goal))
			if len(probs) > 0 {
				t.Errorf("problems: %v", probs)
			}
			samePages(t, got, c.goal)
		})
	}
}

func TestAssignIDsTypeChangeIsANewBlock(t *testing.T) {
	for _, c := range []struct {
		name       string
		base, goal *Node
	}{
		{"paragraph to heading", ps("n2", "Setup steps"), heading("n2", 2, "Setup steps")},
		{"bullet to ordered list", bullets("n1", item("n2", ps("n3", "a"))),
			blockOf("n1", TypeOrderedList, map[string]any{"start": 1}, item("n2", ps("n3", "a")))},
	} {
		t.Run(c.name, func(t *testing.T) {
			base := pagesOf(pg("p1", "a.md", doc(c.base)))
			goal := pagesOf(pg("p1", "a.md", doc(c.goal)))
			AssignIDs(goal, base, &seqIDs{})
			top := goal["p1"].Doc.Content[0]
			if top.ID() == c.base.ID() {
				t.Errorf("the %s kept base's %s id %s", top.Type, c.base.Type, top.ID())
			}
			got, probs := Apply(base, Diff(base, goal))
			if len(probs) > 0 {
				t.Errorf("problems: %v", probs)
			}
			samePages(t, got, goal)
		})
	}
}

func TestAssignIDsReplacesMalformedIDs(t *testing.T) {
	base := pagesOf(pg("p1", "a.md", doc(ps("n1", "a"))))
	goal := pagesOf(pg("p1", "a.md", doc(ps("n1", "a"), ps("has space", "b"))))
	AssignIDs(goal, base, &seqIDs{})
	if id := goal["p1"].Doc.Content[1].ID(); !idRE.MatchString(id) {
		t.Fatalf("id = %q", id)
	}
	got, probs := Apply(base, Diff(base, goal))
	if len(probs) > 0 {
		t.Errorf("problems: %v", probs)
	}
	samePages(t, got, goal)
}

func TestDiffSwapsPagePaths(t *testing.T) {
	base := pagesOf(pg("p1", "a.md", doc(ps("n1", "one"))), pg("p2", "b.md", doc(ps("n2", "two"))))
	goal := mutated(base, func(g Pages) { g["p1"].Path, g["p2"].Path = "b.md", "a.md" })
	edits := Diff(base, goal)
	got, probs := Apply(base, edits)
	if len(probs) > 0 {
		t.Errorf("problems: %v", probs)
	}
	samePages(t, got, goal)
	for _, p := range []string{"p1", "p2", "p3"} {
		if q := goal[p]; q != nil && got[p].Path != q.Path {
			t.Errorf("%s at %s, want %s; edits %s", p, got[p].Path, q.Path, mustJSON(t, edits))
		}
	}
}

func TestDiffReversesManyBlocks(t *testing.T) {
	var blocks []*Node
	for i := range 600 {
		blocks = append(blocks, ps(fmt.Sprintf("n%d", i+1), fmt.Sprintf("b%d", i)))
	}
	base := pagesOf(pg("p1", "a.md", doc(blocks...)))
	rev := slices.Clone(blocks)
	slices.Reverse(rev)
	goal := pagesOf(pg("p1", "a.md", doc(rev...)), pg("p2", "b.md", doc(ps("n9999", "new"))))
	got, probs := Apply(base, Diff(base, goal))
	if len(probs) > 0 {
		t.Errorf("problems: %v", probs)
	}
	samePages(t, got, goal)
}
