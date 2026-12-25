package tree

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

func strp(s string) *string { return &s }

func applyBase() Pages {
	return pagesOf(
		pg("p1", "a.md", doc(
			heading("n1", 1, "A"),
			ps("n2", "one two"),
			table("n3", row("n4", header("n5", "x"))),
			para("n6", txt("See "), titleLink("page:p1"), txt(" now")),
		), Field{Key: "summary", Value: "old"}, Field{Key: "read_when", Value: "r"}),
		pg("p2", "two.md", doc(heading("n20", 1, "Two"))),
	)
}

func hardBreak() *Node { return NewNode(TypeHardBreak, nil) }

// kbd is a directive mark as FromMarkdown builds it for :kbd[...]{key=c}:
// its attrs hold a nested map.
func kbd() Mark {
	return Mark{Type: MarkDirective, Attrs: map[string]any{"name": "kbd", "attrs": map[string]any{"key": "c"}}}
}

func kbdRuns(last string) []*Node { return []*Node{txt("Say "), txt("Ctrl", kbd()), txt(last)} }

// applyCases is every edit TestApply and TestApplyLeavesBaseAlone use, by name.
func applyCases() []struct {
	name  string
	edits []Edit
	want  func() Pages
} {
	b := applyBase()
	n1, n2 := b["p1"].Doc.Content[0], b["p1"].Doc.Content[1]
	linkRuns := func(last string) []*Node { return []*Node{txt("See "), titleLink("page:p1"), txt(last)} }
	// mod returns the base with f applied to p1's doc.
	mod := func(f func(p1, p2 *Page)) func() Pages {
		return func() Pages {
			w := applyBase()
			f(w["p1"], w["p2"])
			return w
		}
	}
	setDoc := func(p *Page, blocks ...*Node) { p.Doc = doc(blocks...) }
	return []struct {
		name  string
		edits []Edit
		want  func() Pages
	}{
		{"insert row", []Edit{{Op: OpInsert, Page: "p1", Parent: "n3", After: "n4", Content: row("n7", cell("n8", "y"))}},
			mod(func(p1, _ *Page) {
				p1.Doc.Content[2].Content = append(p1.Doc.Content[2].Content, row("n7", cell("n8", "y")))
			})},
		{"text in cell", []Edit{{Op: OpText, Page: "p1", Node: "n5", Was: []*Node{txt("x")}, Now: []*Node{txt("y")}, Base: hashRuns([]*Node{txt("x")})}},
			mod(func(p1, _ *Page) { p1.Doc.Content[2].Content[0].Content[0].Content = []*Node{txt("y")} })},
		{"title link", []Edit{{Op: OpText, Page: "p1", Node: "n6", Was: linkRuns(" now"), Now: linkRuns(" here"), Base: hashRuns(linkRuns(" now"))}},
			mod(func(p1, _ *Page) { p1.Doc.Content[3].Content = linkRuns(" here") })},
		{"insert first", []Edit{{Op: OpInsert, Page: "p1", Content: ps("n7", "zero")}},
			mod(func(p1, _ *Page) { p1.Doc.Content = append([]*Node{ps("n7", "zero")}, p1.Doc.Content...) })},
		{"delete", []Edit{{Op: OpDelete, Page: "p1", Node: "n2", Base: Hash(n2)}},
			mod(func(p1, _ *Page) { setDoc(p1, p1.Doc.Content[0], p1.Doc.Content[2], p1.Doc.Content[3]) })},
		{"move", []Edit{{Op: OpMove, Page: "p1", Node: "n2", After: "n3"}},
			mod(func(p1, _ *Page) { c := p1.Doc.Content; setDoc(p1, c[0], c[2], c[1], c[3]) })},
		{"move to page", []Edit{{Op: OpMove, Page: "p2", Node: "n2"}},
			mod(func(p1, p2 *Page) {
				c := p1.Doc.Content
				setDoc(p2, c[1], p2.Doc.Content[0])
				setDoc(p1, c[0], c[2], c[3])
			})},
		{"text", []Edit{{Op: OpText, Page: "p1", Node: "n2", Was: []*Node{txt("one two")}, Now: []*Node{txt("one three")}, Base: hashRuns([]*Node{txt("one two")})}},
			mod(func(p1, _ *Page) { p1.Doc.Content[1].Content = []*Node{txt("one three")} })},
		{"attrs", []Edit{{Op: OpAttrs, Page: "p1", Node: "n1", Attrs: map[string]any{"level": 2}, Base: hashAttrs(n1.Attrs, []string{"level"})}},
			mod(func(p1, _ *Page) { p1.Doc.Content[0].Attrs["level"] = 2; p1.Title = "" })},
		{"front set", []Edit{{Op: OpFront, Page: "p1", Field: "internal", Value: strp("true")}},
			mod(func(p1, _ *Page) { p1.Front = append(p1.Front, Field{Key: "internal", Value: "true"}) })},
		{"front change", []Edit{{Op: OpFront, Page: "p1", Field: "summary", Value: strp("S"), Base: hashText("old")}},
			mod(func(p1, _ *Page) { p1.Front[0].Value = "S" })},
		{"front delete", []Edit{{Op: OpFront, Page: "p1", Field: "summary", Base: hashText("old")}},
			mod(func(p1, _ *Page) { p1.Front = p1.Front[1:] })},
		{"add page", []Edit{{Op: OpAddPage, Page: "p9", Book: "arch", Path: "b.md", Label: "arch/b", Content: doc(heading("n9", 1, "B"))}},
			func() Pages { w := applyBase(); w["p9"] = pg("p9", "b.md", doc(heading("n9", 1, "B"))); return w }},
		{"remove page", []Edit{{Op: OpRemovePage, Page: "p1", Base: PageHash(b["p1"])}},
			func() Pages { w := applyBase(); delete(w, "p1"); return w }},
		{"move page", []Edit{{Op: OpMovePage, Page: "p1", Book: "arch", Path: "c/a.md"}},
			mod(func(p1, _ *Page) { p1.Path = "c/a.md" })},
		{"title follows", []Edit{{Op: OpText, Page: "p1", Node: "n1", Was: n1.Content, Now: []*Node{txt("AA")}, Base: hashRuns(n1.Content)}},
			mod(func(p1, _ *Page) { p1.Doc.Content[0].Content = []*Node{txt("AA")}; p1.Title = "AA" })},
		{"title follows hard break", []Edit{{Op: OpText, Page: "p1", Node: "n1", Was: n1.Content, Now: []*Node{txt("A"), hardBreak(), txt("B")}, Base: hashRuns(n1.Content)}},
			mod(func(p1, _ *Page) {
				p1.Doc.Content[0].Content = []*Node{txt("A"), hardBreak(), txt("B")}
				p1.Title = "AB"
			})},
		{"title follows delete", []Edit{{Op: OpDelete, Page: "p1", Node: "n1", Base: Hash(n1)}},
			mod(func(p1, _ *Page) { p1.Doc.Content = p1.Doc.Content[1:]; p1.Title = "" })},
		{"add-file", []Edit{{Op: OpAddFile, Path: "f.png", Data: "AAAA"}}, applyBase},
		{"text with a directive's attrs", []Edit{{Op: OpText, Page: "p1", Node: "n2", Was: n2.Content, Now: kbdRuns(" now"), Base: hashRuns(n2.Content)}},
			mod(func(p1, _ *Page) { p1.Doc.Content[1].Content = kbdRuns(" now") })},
		{"insert a directive's attrs", []Edit{{Op: OpInsert, Page: "p1", Content: para("n7", kbdRuns(" now")...)}},
			mod(func(p1, _ *Page) { p1.Doc.Content = append([]*Node{para("n7", kbdRuns(" now")...)}, p1.Doc.Content...) })},
	}
}

func TestApply(t *testing.T) {
	for _, c := range applyCases() {
		t.Run(c.name, func(t *testing.T) {
			got, probs := Apply(applyBase(), c.edits)
			if len(probs) != 0 {
				t.Fatalf("problems: %+v", probs)
			}
			samePages(t, got, c.want())
		})
	}
}

func TestApplyStale(t *testing.T) {
	b := applyBase()
	n2 := b["p1"].Doc.Content[1]
	runs := func(s string) []*Node { return []*Node{txt(s)} }
	taken := Edit{Op: OpAddPage, Page: "p9", Book: "arch", Path: "two.md", Content: doc(heading("n9", 1, "B"))}
	cases := []struct {
		name string
		e    Edit
		node string
	}{
		{"text was differs", Edit{Op: OpText, Page: "p1", Node: "n2", Was: runs("other"), Now: runs("x"), Base: hashRuns(runs("other"))}, "n2"},
		{"text base differs", Edit{Op: OpText, Page: "p1", Node: "n2", Was: runs("one two"), Now: runs("x"), Base: "zz"}, "n2"},
		{"delete base", Edit{Op: OpDelete, Page: "p1", Node: "n2", Base: "zz"}, "n2"},
		{"delete gone", Edit{Op: OpDelete, Page: "p1", Node: "n99", Base: Hash(n2)}, "n99"},
		{"attrs changed", Edit{Op: OpAttrs, Page: "p1", Node: "n1", Attrs: map[string]any{"level": 2}, Base: hashAttrs(map[string]any{"level": 3}, []string{"level"})}, "n1"},
		{"insert parent gone", Edit{Op: OpInsert, Page: "p1", Parent: "n99", Content: ps("n7", "x")}, ""},
		{"insert after gone", Edit{Op: OpInsert, Page: "p1", After: "n99", Content: ps("n7", "x")}, ""},
		{"move gone", Edit{Op: OpMove, Page: "p1", Node: "n99"}, "n99"},
		{"move parent gone", Edit{Op: OpMove, Page: "p1", Node: "n2", Parent: "n99"}, "n2"},
		{"remove page changed", Edit{Op: OpRemovePage, Page: "p1", Base: "zz"}, ""},
		{"front changed", Edit{Op: OpFront, Page: "p1", Field: "summary", Value: strp("S"), Base: hashText("else")}, ""},
		{"front appeared", Edit{Op: OpFront, Page: "p1", Field: "summary", Value: strp("S")}, ""},
		{"add page taken", taken, ""},
		{"move page taken", Edit{Op: OpMovePage, Page: "p1", Book: "arch", Path: "two.md"}, ""},
		{"page gone", Edit{Op: OpText, Page: "p99", Node: "n2", Was: runs("a"), Now: runs("b"), Base: hashRuns(runs("a"))}, "n2"},
		{"front on gone page", Edit{Op: OpFront, Page: "p99", Field: "x", Value: strp("1")}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			after := Edit{Op: OpText, Page: "p1", Node: "n5", Was: runs("x"), Now: runs("y"), Base: hashRuns(runs("x"))}
			got, probs := Apply(applyBase(), []Edit{c.e, after})
			if len(probs) != 1 {
				t.Fatalf("problems = %+v", probs)
			}
			p := probs[0]
			if p.Level != "decision" || p.Code != "stale" || p.Page != c.e.Page || p.Node != c.node || p.Field != c.e.Field {
				t.Errorf("problem = %+v", p)
			}
			if n, _, _, ok := locate(got["p1"], "n5"); !ok || n.Content[0].Text != "y" {
				t.Errorf("later edit did not apply")
			}
		})
	}
}

func TestApplyMessages(t *testing.T) {
	_, probs := Apply(applyBase(), []Edit{
		{Op: OpDelete, Page: "p1", Node: "n99"},
		{Op: OpMovePage, Page: "p1", Book: "arch", Path: "two.md"},
	})
	want := []string{"delete of n99 no longer applies: the node is gone", "move-page of p1 no longer applies: arch/two.md is taken"}
	for i, w := range want {
		if probs[i].Message != w {
			t.Errorf("message %d = %q, want %q", i, probs[i].Message, w)
		}
	}
}

func TestApplyMalformedEdits(t *testing.T) {
	runs := func(s string) []*Node { return []*Node{txt(s)} }
	cases := []struct {
		name string
		e    Edit
	}{
		{"unknown op", Edit{Op: "frob", Page: "p1"}},
		{"insert nil content", Edit{Op: OpInsert, Page: "p1"}},
		{"insert reused id", Edit{Op: OpInsert, Page: "p1", Content: ps("n2", "x")}},
		{"insert no id", Edit{Op: OpInsert, Page: "p1", Content: ps("", "x")}},
		{"insert nested no id", Edit{Op: OpInsert, Page: "p1", Content: bullets("n7", item("", ps("n8", "x")))}},
		{"insert duplicate within", Edit{Op: OpInsert, Page: "p1", Content: bullets("n7", item("n7"))}},
		{"insert inline", Edit{Op: OpInsert, Page: "p1", Content: txt("x")}},
		{"insert bad attr", Edit{Op: OpInsert, Page: "p1", Content: blockOf("n7", TypeParagraph, map[string]any{"x": []any{make(chan int)}})}},
		{"insert bad nested attr", Edit{Op: OpInsert, Page: "p1", Content: blockOf("n7", TypeParagraph, map[string]any{"x": map[string]any{"y": make(chan int)}})}},
		{"insert NaN attr", Edit{Op: OpInsert, Page: "p1", Content: blockOf("n7", TypeParagraph, map[string]any{"x": math.NaN()})}},
		{"insert null child", Edit{Op: OpInsert, Page: "p1", Content: blockOf("n7", TypeBlockquote, nil, nil)}},
		{"add-page null child", Edit{Op: OpAddPage, Page: "p9", Book: "arch", Path: "b.md", Content: doc(heading("n9", 1, "B"), nil)}},
		{"text null run", Edit{Op: OpText, Page: "p1", Node: "n2", Was: runs("one two"), Now: []*Node{nil}, Base: hashRuns(runs("one two"))}},
		{"text paragraph in now", Edit{Op: OpText, Page: "p1", Node: "n2", Was: runs("one two"), Now: []*Node{ps("n7", "x")}, Base: hashRuns(runs("one two"))}},
		{"text non-textblock", Edit{Op: OpText, Page: "p1", Node: "n3", Was: nil, Now: runs("x"), Base: hashRuns(nil)}},
		{"attrs id", Edit{Op: OpAttrs, Page: "p1", Node: "n1", Attrs: map[string]any{"id": "n99"}}},
		{"attrs non-scalar", Edit{Op: OpAttrs, Page: "p1", Node: "n1", Attrs: map[string]any{"level": make(chan int)}}},
		{"move under descendant", Edit{Op: OpMove, Page: "p1", Node: "n3", Parent: "n5"}},
		{"move under itself", Edit{Op: OpMove, Page: "p1", Node: "n3", Parent: "n3"}},
		{"add-page not doc", Edit{Op: OpAddPage, Page: "p9", Book: "arch", Path: "b.md", Content: ps("n9", "x")}},
		{"front no field", Edit{Op: OpFront, Page: "p1", Value: strp("x")}},
		{"add-page only a null child", Edit{Op: OpAddPage, Page: "p9", Book: "arch", Path: "x.md", Content: doc(nil)}},
		{"insert empty type", Edit{Op: OpInsert, Page: "p1", Content: &Node{}}},
		{"insert empty type with id", Edit{Op: OpInsert, Page: "p1", Content: &Node{Attrs: map[string]any{"id": "n70"}}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			base := applyBase()
			before := pagesJSON(t, base)
			got, probs := Apply(base, []Edit{c.e})
			if len(probs) != 1 || probs[0].Level != "error" || probs[0].Code != "bad-edit" {
				t.Fatalf("problems = %+v", probs)
			}
			if pagesJSON(t, got) != before {
				t.Errorf("a refused edit changed the pages")
			}
			Changes(base, []Edit{c.e}) // a line from the edit's own data, and no panic
		})
	}
}

func pagesJSON(t *testing.T, ps Pages) string {
	t.Helper()
	b, err := json.Marshal(ps)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestApplyLeavesBaseAlone(t *testing.T) {
	base := applyBase()
	before := pagesJSON(t, base)
	var all []Edit
	for _, c := range applyCases() {
		all = append(all, c.edits...)
	}
	Apply(base, all)
	if got := pagesJSON(t, base); got != before {
		t.Errorf("Apply changed base")
	}
	// Inserted content is copied, not shared with the edit.
	e := Edit{Op: OpInsert, Page: "p1", Content: ps("n7", "zero")}
	got, _ := Apply(base, []Edit{e})
	got["p1"].Doc.Content[0].Content[0].Text = "changed"
	if e.Content.Content[0].Text != "zero" {
		t.Errorf("Apply shares the edit's content")
	}
	// So are a directive's nested attrs.
	e = Edit{Op: OpInsert, Page: "p1", Content: para("n7", kbdRuns(" now")...)}
	got, _ = Apply(base, []Edit{e})
	got["p1"].Doc.Content[0].Content[1].Marks[0].Attrs["attrs"].(map[string]any)["key"] = "changed"
	if k := e.Content.Content[1].Marks[0].Attrs["attrs"].(map[string]any)["key"]; k != "c" {
		t.Errorf("Apply shares a directive's attrs with the edit: key = %v", k)
	}
}

func TestApplyNullChildMessage(t *testing.T) {
	_, probs := Apply(applyBase(), []Edit{{Op: OpInsert, Page: "p1", Content: blockOf("n7", TypeBlockquote, nil, nil)}})
	if len(probs) != 1 || !strings.Contains(probs[0].Message, "null") {
		t.Errorf("problems = %+v", probs)
	}
}

func TestApplyRemovedAttrDeletesKey(t *testing.T) {
	base := pagesOf(pg("p1", "a.md", doc(codeBlock("n1", "go", "x"))))
	got, probs := Apply(base, []Edit{{Op: OpAttrs, Page: "p1", Node: "n1", Attrs: map[string]any{"language": nil},
		Base: hashAttrs(map[string]any{"language": "go"}, []string{"language"})}})
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	if _, ok := got["p1"].Doc.Content[0].Attrs["language"]; ok {
		t.Errorf("attrs = %v", got["p1"].Doc.Content[0].Attrs)
	}
}

// TestApplyKeepsItsIndex runs edits that each lean on where an earlier one
// left a node, so a stale index would refuse or misplace them.
func TestApplyKeepsItsIndex(t *testing.T) {
	b := applyBase()
	moved := ps("n2", "one two")
	edits := []Edit{
		{Op: OpMove, Page: "p2", Node: "n2", After: "n20"},                                                              // n2 to p2
		{Op: OpText, Page: "p2", Node: "n2", Was: moved.Content, Now: []*Node{txt("x")}, Base: hashRuns(moved.Content)}, // found on p2
		{Op: OpInsert, Page: "p2", After: "n2", Content: ps("n30", "after")},                                            // after n2, on p2
		{Op: OpMove, Page: "p1", Node: "n30", After: "n1"},                                                              // and back to p1
		{Op: OpDelete, Page: "p2", Node: "n2", Base: Hash(ps("n2", "x"))},                                               // n2 is free again
		{Op: OpInsert, Page: "p1", After: "n30", Content: ps("n2", "again")},                                            // so it can be reused
		{Op: OpInsert, Page: "p1", Parent: "n3", After: "n4", Content: row("n7", cell("n8", "y"))},
		{Op: OpDelete, Page: "p1", Node: "n3", Base: Hash(table("n3", row("n4", header("n5", "x")), row("n7", cell("n8", "y"))))},
		{Op: OpRemovePage, Page: "p2", Base: PageHash(&Page{ID: "p2", Book: "arch", Path: "two.md", Title: "Two", Doc: doc(heading("n20", 1, "Two"))})},
		{Op: OpAddPage, Page: "p3", Book: "arch", Path: "three.md", Label: "arch/three", Content: doc(heading("n20", 1, "Three"), ps("n4", "reused"))},
	}
	got, probs := Apply(b, edits)
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	want := pagesOf(
		pg("p1", "a.md", doc(heading("n1", 1, "A"), ps("n30", "after"), ps("n2", "again"),
			para("n6", txt("See "), titleLink("page:p1"), txt(" now"))),
			Field{Key: "summary", Value: "old"}, Field{Key: "read_when", Value: "r"}),
		pg("p3", "three.md", doc(heading("n20", 1, "Three"), ps("n4", "reused"))),
	)
	for id, p := range want {
		if pageJSON(t, got[id]) != pageJSON(t, p) {
			t.Errorf("%s:\n got  %s\n want %s", id, pageJSON(t, got[id]), pageJSON(t, p))
		}
	}
	if len(got) != len(want) {
		t.Errorf("got pages %v", sortedPageIDs(got))
	}
}
