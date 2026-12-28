package tree

import (
	"reflect"
	"testing"
)

func cfBase() Pages {
	return pagesOf(
		pg("p1", "a.md", doc(
			heading("n1", 1, "Title"),
			ps("n2", "the red fox jumps"),
			table("n3", row("n4", cell("n5", "x"))),
			ps("n6", "para six"),
			codeBlock("n7", "go", "x"),
			ps("n9", "target"),
		), Field{Key: "summary", Value: "old"}),
		pg("p2", "b.md", doc(heading("n20", 1, "Two"))),
	)
}

func cfStr(s string) *string { return &s }

func cfText(node, was, now string) Edit {
	return textEdit("p1", node, []*Node{txt(was)}, []*Node{txt(now)})
}

func cfDelete(node string) Edit {
	n, _, _, _ := locate(cfBase()["p1"], node)
	return Edit{Op: OpDelete, Page: "p1", Node: node, Base: Hash(n)}
}

func cfAttrs(node, k string, v any) Edit {
	return Edit{Op: OpAttrs, Page: "p1", Node: node, Attrs: map[string]any{k: v}}
}

func cfLinkPara(id, href string) *Node {
	return para(id, txt("see "), txt("it", link(href)))
}

func TestCheckConflicts(t *testing.T) {
	tests := []struct {
		name string
		a, b []Edit
		want bool
	}{
		{"text, other words", []Edit{cfText("n2", "the red fox jumps", "A red fox jumps")}, []Edit{cfText("n2", "the red fox jumps", "the red fox runs")}, false},
		{"text, same words", []Edit{cfText("n2", "the red fox jumps", "the blue fox jumps")}, []Edit{cfText("n2", "the red fox jumps", "the green fox jumps")}, true},
		{"text, insertions at one place", []Edit{cfText("n2", "the red fox jumps", "the red big fox jumps")}, []Edit{cfText("n2", "the red fox jumps", "the red small fox jumps")}, true},
		{"delete vs text inside", []Edit{cfDelete("n3")}, []Edit{cfText("n5", "x", "y")}, true},
		{"delete vs insert under", []Edit{cfDelete("n3")}, []Edit{{Op: OpInsert, Page: "p1", Parent: "n3", After: "n4", Content: row("n40", cell("n41", "z"))}}, true},
		{"delete vs move into", []Edit{cfDelete("n3")}, []Edit{{Op: OpMove, Page: "p1", Node: "n6", Parent: "n3", After: "n4"}}, true},
		{"both delete one node", []Edit{cfDelete("n6")}, []Edit{cfDelete("n6")}, false},
		{"delete vs delete of a descendant", []Edit{cfDelete("n3")}, []Edit{cfDelete("n4")}, true},
		{"delete vs other node", []Edit{cfDelete("n3")}, []Edit{cfText("n6", "para six", "6")}, false},
		{"attrs, same key, other values", []Edit{cfAttrs("n7", "language", "go")}, []Edit{cfAttrs("n7", "language", "rust")}, true},
		{"attrs, same key, same value", []Edit{cfAttrs("n7", "language", "go")}, []Edit{cfAttrs("n7", "language", "go")}, false},
		{"attrs, other keys", []Edit{cfAttrs("n7", "language", "go")}, []Edit{cfAttrs("n7", "other", "x")}, false},
		{"move vs move, different place", []Edit{{Op: OpMove, Page: "p1", Node: "n6", After: "n1"}}, []Edit{{Op: OpMove, Page: "p1", Node: "n6", After: "n3"}}, true},
		{"move vs move, same place", []Edit{{Op: OpMove, Page: "p1", Node: "n6", After: "n1"}}, []Edit{{Op: OpMove, Page: "p1", Node: "n6", After: "n1"}}, false},
		{"inserts after the same sibling", []Edit{{Op: OpInsert, Page: "p1", Parent: "n3", After: "n4", Content: row("n40", cell("n41", "z"))}}, []Edit{{Op: OpInsert, Page: "p1", Parent: "n3", After: "n4", Content: row("n50", cell("n51", "w"))}}, false},
		{"front, same field, other values", []Edit{{Op: OpFront, Page: "p1", Field: "summary", Value: cfStr("a"), Base: hashText("old")}}, []Edit{{Op: OpFront, Page: "p1", Field: "summary", Value: cfStr("b"), Base: hashText("old")}}, true},
		{"front, same field, same value", []Edit{{Op: OpFront, Page: "p1", Field: "summary", Value: cfStr("a")}}, []Edit{{Op: OpFront, Page: "p1", Field: "summary", Value: cfStr("a")}}, false},
		{"remove page vs any edit on it", []Edit{{Op: OpRemovePage, Page: "p2", Base: PageHash(cfBase()["p2"])}}, []Edit{{Op: OpFront, Page: "p2", Field: "x", Value: cfStr("1")}}, true},
		{"remove page vs a move off it", []Edit{{Op: OpRemovePage, Page: "p1", Base: PageHash(cfBase()["p1"])}}, []Edit{{Op: OpMove, Page: "p2", Node: "n6", After: "n20"}}, true},
		{"remove page vs a stored move-page, which changes nothing", []Edit{{Op: OpRemovePage, Page: "p2", Base: PageHash(cfBase()["p2"])}}, []Edit{{Op: OpMovePage, Page: "p2", Book: "b", Path: "n.md"}}, false},
		{"remove page vs remove page", []Edit{{Op: OpRemovePage, Page: "p2"}}, []Edit{{Op: OpRemovePage, Page: "p2"}}, false},
		{"two add-pages stored at one path", []Edit{{Op: OpAddPage, Page: "p8", Book: "b", Path: "n.md", Content: doc()}}, []Edit{{Op: OpAddPage, Page: "p9", Book: "b", Path: "n.md", Content: doc()}}, true},
		{"add-pages, other paths", []Edit{{Op: OpAddPage, Page: "p8", Book: "b", Path: "n.md", Content: doc()}}, []Edit{{Op: OpAddPage, Page: "p9", Book: "b", Path: "m.md", Content: doc()}}, false},
		{"add-file, other data", []Edit{{Op: OpAddFile, Path: "f.png", Data: "AA=="}}, []Edit{{Op: OpAddFile, Path: "f.png", Data: "AQ=="}}, true},
		{"add-file, same data", []Edit{{Op: OpAddFile, Path: "f.png", Data: "AA=="}}, []Edit{{Op: OpAddFile, Path: "f.png", Data: "AA=="}}, false},
		{"removes a page a link targets", []Edit{{Op: OpRemovePage, Page: "p2", Base: PageHash(cfBase()["p2"])}}, []Edit{{Op: OpInsert, Page: "p1", After: "n9", Content: cfLinkPara("n60", "page:p2")}}, true},
		{"deletes a node a link targets", []Edit{cfDelete("n9")}, []Edit{{Op: OpInsert, Page: "p1", After: "n6", Content: cfLinkPara("n60", "page:p1#n9")}}, true},
		{"link to something else", []Edit{cfDelete("n9")}, []Edit{{Op: OpInsert, Page: "p1", After: "n6", Content: cfLinkPara("n60", "page:p1#n6")}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := cfBase()
			a := RequestEdits{ID: "A", Edits: tt.a}
			b := RequestEdits{ID: "B", Edits: tt.b}
			if got := len(conflicts(touches(a, base), touches(b, base))) > 0; got != tt.want {
				t.Errorf("conflicts = %v, want %v", got, tt.want)
			}
			_, st := Check(base, []RequestEdits{a, b})
			if got := len(st["A"].Conflicts) > 0; got != tt.want {
				t.Errorf("Check A.Conflicts = %v", st["A"].Conflicts)
			}
			if got := len(st["B"].Conflicts) > 0; got != tt.want {
				t.Errorf("Check B.Conflicts = %v", st["B"].Conflicts)
			}
			if tt.want {
				b.After = []string{"A"}
				_, st = Check(base, []RequestEdits{a, b})
				if len(st["A"].Conflicts) != 0 || len(st["B"].Conflicts) != 0 {
					t.Errorf("B after A still conflicts: %+v", st)
				}
			}
		})
	}
}

func TestCheckConflictProblems(t *testing.T) {
	base := cfBase()
	a := RequestEdits{ID: "A", Edits: []Edit{{Op: OpFront, Page: "p1", Field: "summary", Value: cfStr("a")}}}
	b := RequestEdits{ID: "B", Edits: []Edit{{Op: OpFront, Page: "p1", Field: "summary", Value: cfStr("b")}}}
	probs, st := Check(base, []RequestEdits{a, b})
	if !reflect.DeepEqual(st["A"].Conflicts, []string{"B"}) || !reflect.DeepEqual(st["B"].Conflicts, []string{"A"}) || st["A"].Ready {
		t.Fatalf("states: %+v", st)
	}
	p, ok := ckProblem(probs, "conflict", "A")
	if !ok || p.Level != "decision" || p.Field != "summary" || p.Page != "p1" ||
		p.Message != "A is in conflict with B: both set front field summary of p1, to different values" {
		t.Errorf("A's problem = %+v", p)
	}
	if _, ok := ckProblem(probs, "conflict", "B"); !ok {
		t.Errorf("no problem for B: %v", probs)
	}

	// A node clash names the node.
	a = RequestEdits{ID: "A", Edits: []Edit{cfDelete("n3")}}
	b = RequestEdits{ID: "B", Edits: []Edit{cfText("n5", "x", "y")}}
	probs, _ = Check(base, []RequestEdits{a, b})
	if p, ok := ckProblem(probs, "conflict", "B"); !ok || p.Node != "n5" || p.Page != "p1" {
		t.Errorf("B's problem = %+v", p)
	}
}

func TestCheckConflictsLeaveInputsAlone(t *testing.T) {
	base := cfBase()
	want := clonePages(base)
	a := RequestEdits{ID: "A", Edits: []Edit{cfDelete("n3")}}
	b := RequestEdits{ID: "B", Edits: []Edit{cfText("n5", "x", "y")}}
	Check(base, []RequestEdits{a, b})
	if !reflect.DeepEqual(base, want) {
		t.Errorf("Check changed base")
	}
}
