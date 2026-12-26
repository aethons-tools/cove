package tree

import (
	"encoding/json"
	"strings"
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

func TestToMarkdownMarks(t *testing.T) {
	base := mkBase()
	one := func(e ...Edit) *Overlay { return MarkPages(base, []RequestEdits{{ID: "R1", Edits: e}}) }
	render := func(ov *Overlay, ids bool) string {
		return ToMarkdown(ov.Pages["p1"], MarkdownOptions{IDs: ids, Marks: ov})
	}
	tests := []struct {
		name string
		ov   *Overlay
		ids  bool
		want string
	}{
		{"new block", one(Edit{Op: OpInsert, Page: "p1", After: "n5", Content: ps("n7", "fresh")}), false,
			"# Title\n\nthe red fox\n\n| x |\n| --- |\n\ngone\n\n:::mf-ins{req=R1}\nfresh\n:::\n"},
		{"old block", one(Edit{Op: OpDelete, Page: "p1", Node: "n5", Base: Hash(base["p1"].Doc.Content[3])}), false,
			"# Title\n\nthe red fox\n\n| x |\n| --- |\n\n:::mf-del{req=R1}\ngone\n:::\n"},
		{"moved block", one(Edit{Op: OpMove, Page: "p1", Node: "n2", After: "n5"}), false,
			"# Title\n\n| x |\n| --- |\n\ngone\n\n:::mf-move{req=R1}\nthe red fox\n:::\n"},
		{"attrs only", one(Edit{Op: OpAttrs, Page: "p1", Node: "n1", Attrs: map[string]any{"level": 2},
			Base: hashAttrs(base["p1"].Doc.Content[0].Attrs, []string{"level"})}), false,
			":::mf-attrs{req=R1}\n## Title\n:::\n\nthe red fox\n\n| x |\n| --- |\n\ngone\n"},
		{"inline", one(textEdit("p1", "n2", []*Node{txt("the red fox")}, []*Node{txt("the blue fox")})), false,
			"# Title\n\nthe :mf-del[red]{req=R1}:mf-ins[blue]{req=R1} fox\n\n| x |\n| --- |\n\ngone\n"},
		{"table row", one(Edit{Op: OpInsert, Page: "p1", Parent: "n3", After: "n4", Content: row("n8", cell("n80", "y"))}), false,
			"# Title\n\nthe red fox\n\n| x |\n| --- |\n| <!-- mf-ins req=R1 --> y |\n\ngone\n"},
		{"table row with ids", one(Edit{Op: OpInsert, Page: "p1", Parent: "n3", After: "n4", Content: row("n8", cell("n80", "y"))}), true,
			"# Title {#n1}\n\nthe red fox {#n2}\n\n<!-- {#n3} -->\n| {#n4} x {#n40} |\n| --- |\n| {#n8} <!-- mf-ins req=R1 --> y {#n80} |\n\ngone {#n5}\n"},
		{"new block with ids", one(Edit{Op: OpInsert, Page: "p1", After: "n5", Content: ps("n7", "fresh")}), true,
			"# Title {#n1}\n\nthe red fox {#n2}\n\n<!-- {#n3} -->\n| {#n4} x {#n40} |\n| --- |\n\ngone {#n5}\n\n:::mf-ins{req=R1}\nfresh {#n7}\n:::\n"},
		{"inline with ids", one(textEdit("p1", "n2", []*Node{txt("the red fox")}, []*Node{txt("the blue fox")})), true,
			"# Title {#n1}\n\nthe :mf-del[red]{req=R1}:mf-ins[blue]{req=R1} fox {#n2}\n\n<!-- {#n3} -->\n| {#n4} x {#n40} |\n| --- |\n\ngone {#n5}\n"},
		{"new page", MarkPages(base, []RequestEdits{{ID: "R1", Edits: []Edit{
			{Op: OpAddPage, Page: "p2", Book: "arch", Path: "b.md", Content: doc(heading("n9", 1, "B"))}}}}), false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.name == "new page" {
				got := ToMarkdown(tt.ov.Pages["p2"], MarkdownOptions{Marks: tt.ov})
				if want := "<!-- mf-ins-page req=R1 -->\n# B\n"; got != want {
					t.Errorf("\n got  %q\n want %q", got, want)
				}
				return
			}
			if got := render(tt.ov, tt.ids); got != tt.want {
				t.Errorf("\n got  %q\n want %q", got, tt.want)
			}
		})
	}

	t.Run("removed page", func(t *testing.T) {
		ov := one(Edit{Op: OpRemovePage, Page: "p1", Base: PageHash(base["p1"])})
		got := render(ov, false)
		if want := "<!-- mf-del-page req=R1 -->\n# Title\n\nthe red fox\n\n| x |\n| --- |\n\ngone\n"; got != want {
			t.Errorf("\n got  %q\n want %q", got, want)
		}
	})

	t.Run("wrapped blocks nest", func(t *testing.T) {
		note := blockOf("n7", TypeNote, nil, ps("n8", "inside"))
		ov := one(Edit{Op: OpInsert, Page: "p1", After: "n5", Content: note})
		got := render(ov, false)
		if want := "::::mf-ins{req=R1}\n:::note\ninside\n:::\n::::\n"; !strings.HasSuffix(got, want) {
			t.Errorf("got %q", got)
		}
	})

	t.Run("without marks it is the plain goal", func(t *testing.T) {
		del := Edit{Op: OpDelete, Page: "p1", Node: "n5", Base: Hash(base["p1"].Doc.Content[3])}
		edits := []Edit{
			textEdit("p1", "n2", []*Node{txt("the red fox")}, []*Node{txt("the blue fox")}),
			{Op: OpInsert, Page: "p1", Parent: "n3", After: "n4", Content: row("n8", cell("n80", "y"))},
			{Op: OpInsert, Page: "p1", After: "n5", Content: ps("n7", "fresh")},
			{Op: OpAttrs, Page: "p1", Node: "n1", Attrs: map[string]any{"level": 2}, Base: hashAttrs(base["p1"].Doc.Content[0].Attrs, []string{"level"})},
			del,
		}
		ov := one(edits...)
		goal, probs := Goal(base, []RequestEdits{{ID: "R1", Edits: edits}}, "R1")
		if len(probs) != 0 {
			t.Fatal(probs)
		}
		for _, ids := range []bool{false, true} {
			got := ToMarkdown(ov.Pages["p1"], MarkdownOptions{IDs: ids})
			if want := ToMarkdown(goal["p1"], MarkdownOptions{IDs: ids}); got != want {
				t.Errorf("ids=%v\n got  %q\n want %q", ids, got, want)
			}
		}
		// the overlay page itself is left as it was
		if !strings.Contains(ToMarkdown(ov.Pages["p1"], MarkdownOptions{Marks: ov}), "mf-del") {
			t.Errorf("marks lost")
		}
	})
}

func TestToMarkdownMarksListItem(t *testing.T) {
	base := pagesOf(pg("p1", "a.md", doc(bullets("n2", item("n3", ps("n4", "a"))))))
	ov := MarkPages(base, []RequestEdits{{ID: "R1", Edits: []Edit{
		{Op: OpInsert, Page: "p1", Parent: "n2", After: "n3", Content: item("n5", ps("n6", "b"))}}}})
	want := "* a\n* <!-- mf-ins req=R1 --> b\n"
	if got := ToMarkdown(ov.Pages["p1"], MarkdownOptions{Marks: ov}); got != want {
		t.Errorf("\n got  %q\n want %q", got, want)
	}
	if got, w := ToMarkdown(ov.Pages["p1"], MarkdownOptions{}), "* a\n* b\n"; got != w {
		t.Errorf("plain: %q", got)
	}
}

func TestToMarkdownMarkedRowReparsesAsOneTable(t *testing.T) {
	base := mkBase()
	ov := MarkPages(base, []RequestEdits{{ID: "R1", Edits: []Edit{
		{Op: OpInsert, Page: "p1", Parent: "n3", After: "n4", Content: row("n8", cell("n80", "y"))},
		{Op: OpInsert, Page: "p1", Parent: "n3", After: "n8", Content: row("n9", cell("n90", "z"))},
		{Op: OpDelete, Page: "p1", Node: "n4", Base: Hash(base["p1"].Doc.Content[2].Content[0])},
	}}})
	for _, ids := range []bool{false, true} {
		md := ToMarkdown(ov.Pages["p1"], MarkdownOptions{IDs: ids, Marks: ov})
		p, _ := FromMarkdown("arch", "a.md", md, &Counter{N: 1000}, nil)
		var tables, rows int
		for _, n := range p.Doc.Content {
			if n.Type == TypeTable {
				tables++
				rows += len(n.Content)
			}
		}
		if tables != 1 || rows != 3 || len(p.Doc.Content) != 4 {
			t.Errorf("ids=%v: %d tables, %d rows, %d blocks from\n%s", ids, tables, rows, len(p.Doc.Content), md)
		}
	}
}

func TestToMarkdownMarksRawBlocks(t *testing.T) {
	render := func(base Pages, e Edit) string {
		ov := MarkPages(base, []RequestEdits{{ID: "R1", Edits: []Edit{e}}})
		if len(ov.Problems) > 0 {
			t.Fatal(ov.Problems)
		}
		return ToMarkdown(ov.Pages["p1"], MarkdownOptions{Marks: ov})
	}
	one := func(n *Node) Pages { return pagesOf(pg("p1", "a.md", doc(n))) }
	html := func(raw string) *Node { return blockOf("n1", TypeHTMLBlock, map[string]any{"raw": raw}) }
	tests := []struct {
		name string
		base Pages
		e    Edit
		want string
	}{
		{"code text", one(codeBlock("n1", "sh", "rm -rf build")),
			textEdit("p1", "n1", []*Node{txt("rm -rf build")}, []*Node{txt("rm -rf dist")}),
			":::mf-del{req=R1}\n```sh\nrm -rf build\n```\n:::\n\n:::mf-ins{req=R1}\n```sh\nrm -rf dist\n```\n:::\n"},
		{"diagram text", one(diagram("n1", "flow", "A-->B")),
			textEdit("p1", "n1", []*Node{txt("A-->B")}, []*Node{txt("A-->C")}),
			":::mf-del{req=R1}\n```mermaid alt=\"flow\"\nA-->B\n```\n:::\n\n:::mf-ins{req=R1}\n```mermaid alt=\"flow\"\nA-->C\n```\n:::\n"},
		{"code language", one(codeBlock("n1", "sh", "ls")),
			Edit{Op: OpAttrs, Page: "p1", Node: "n1", Attrs: map[string]any{"language": "bash"}, Base: hashAttrs(map[string]any{"language": "sh"}, []string{"language"})},
			":::mf-del{req=R1}\n```sh\nls\n```\n:::\n\n:::mf-ins{req=R1}\n```bash\nls\n```\n:::\n"},
		{"html raw", one(html("<div>a</div>")),
			Edit{Op: OpAttrs, Page: "p1", Node: "n1", Attrs: map[string]any{"raw": "<div>b</div>"}, Base: hashAttrs(map[string]any{"raw": "<div>a</div>"}, []string{"raw"})},
			":::mf-del{req=R1}\n<div>a</div>\n:::\n\n:::mf-ins{req=R1}\n<div>b</div>\n:::\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := render(tt.base, tt.e); got != tt.want {
				t.Errorf("\n got  %q\n want %q", got, tt.want)
			}
		})
	}

	t.Run("each request's change to a raw block keeps its request", func(t *testing.T) {
		code := func(lang, text string) string { return "```" + lang + "\n" + text + "\n```\n" }
		ins := Edit{Op: OpInsert, Page: "p1", Content: codeBlock("n2", "sh", "make")}
		tests := []struct {
			name string
			base Pages
			r1   Edit
			r2   Edit
			want string
		}{
			{"text twice", one(codeBlock("n1", "sh", "rm -rf build")),
				textEdit("p1", "n1", []*Node{txt("rm -rf build")}, []*Node{txt("rm -rf dist")}),
				textEdit("p1", "n1", []*Node{txt("rm -rf dist")}, []*Node{txt("rm -rf out")}),
				":::mf-del{req=R1}\n" + code("sh", "rm -rf build") + ":::\n\n" +
					"::::mf-del{req=R2}\n:::mf-ins{req=R1}\n" + code("sh", "rm -rf dist") + ":::\n::::\n\n" +
					":::mf-ins{req=R2}\n" + code("sh", "rm -rf out") + ":::\n"},
			{"text, then language", one(codeBlock("n1", "sh", "ls")),
				textEdit("p1", "n1", []*Node{txt("ls")}, []*Node{txt("ls -l")}),
				Edit{Op: OpAttrs, Page: "p1", Node: "n1", Attrs: map[string]any{"language": "bash"}, Base: hashAttrs(map[string]any{"language": "sh"}, []string{"language"})},
				":::mf-del{req=R1}\n" + code("sh", "ls") + ":::\n\n" +
					"::::mf-del{req=R2}\n:::mf-ins{req=R1}\n" + code("sh", "ls -l") + ":::\n::::\n\n" +
					":::mf-ins{req=R2}\n" + code("bash", "ls -l") + ":::\n"},
			{"added, then changed", one(codeBlock("n1", "sh", "ls")),
				ins,
				textEdit("p1", "n2", []*Node{txt("make")}, []*Node{txt("make test")}),
				"::::mf-del{req=R2}\n:::mf-ins{req=R1}\n" + code("sh", "make") + ":::\n::::\n\n" +
					":::mf-ins{req=R2}\n" + code("sh", "make test") + ":::\n\n" + code("sh", "ls")},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				ov := MarkPages(tt.base, []RequestEdits{{ID: "R1", Edits: []Edit{tt.r1}}, {ID: "R2", Edits: []Edit{tt.r2}}})
				if len(ov.Problems) > 0 {
					t.Fatal(ov.Problems)
				}
				if got := ToMarkdown(ov.Pages["p1"], MarkdownOptions{Marks: ov}); got != tt.want {
					t.Errorf("\n got  %q\n want %q", got, tt.want)
				}
			})
		}
	})

	t.Run("a changed then deleted code block shows its last text", func(t *testing.T) {
		base := one(codeBlock("n1", "sh", "rm -rf build"))
		ov := MarkPages(base, []RequestEdits{
			{ID: "R1", Edits: []Edit{textEdit("p1", "n1", []*Node{txt("rm -rf build")}, []*Node{txt("rm -rf dist")})}},
			{ID: "R2", Edits: []Edit{{Op: OpDelete, Page: "p1", Node: "n1", Base: Hash(codeBlock("n1", "sh", "rm -rf dist"))}}},
		})
		if len(ov.Problems) > 0 {
			t.Fatal(ov.Problems)
		}
		want := ":::mf-del{req=R2}\n```sh\nrm -rf dist\n```\n:::\n"
		if got := ToMarkdown(ov.Pages["p1"], MarkdownOptions{Marks: ov}); got != want {
			t.Errorf("\n got  %q\n want %q", got, want)
		}
	})
}
