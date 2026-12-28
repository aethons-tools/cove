package tree

import (
	"encoding/base64"
	"reflect"
	"strings"
	"testing"
)

func ckBase() Pages {
	return pagesOf(pg("p1", "a.md", doc(
		heading("n1", 1, "Title"),
		ps("n2", "the red fox"),
		ps("n3", "other"),
	)))
}

func ckText(node, was, now string) Edit {
	return textEdit("p1", node, []*Node{txt(was)}, []*Node{txt(now)})
}

func ckProblem(probs []Problem, code, req string) (Problem, bool) {
	for _, p := range probs {
		if p.Code == code && p.Request == req {
			return p, true
		}
	}
	return Problem{}, false
}

func TestCheckClean(t *testing.T) {
	reqs := []RequestEdits{
		{ID: "A", Edits: []Edit{ckText("n2", "the red fox", "A")}},
		{ID: "B", Edits: []Edit{ckText("n3", "other", "B")}},
	}
	probs, states := Check(ckBase(), reqs)
	if len(probs) != 0 {
		t.Fatalf("problems: %v", probs)
	}
	want := State{Ready: true, Conflicts: []string{}, Stale: []Problem{}, BlockedBy: []string{}, NotAfter: []string{}, DeadLinks: []Problem{}}
	for _, id := range []string{"A", "B"} {
		if !reflect.DeepEqual(states[id], want) {
			t.Errorf("state %s = %+v, want %+v", id, states[id], want)
		}
	}
}

// A request stored with a move-page, from before a page's place was its
// nav, stays ready: Apply skips the move-page, the reword beside it on the
// same page applies, and the change list has no line for it.
func TestCheckStoredMovePage(t *testing.T) {
	edits := []Edit{ckText("n2", "the red fox", "the blue fox"), {Op: OpMovePage, Page: "p1", Book: "arch", Path: "guides/a.md"}}
	probs, states := Check(ckBase(), []RequestEdits{{ID: "A", Edits: edits}})
	if len(probs) != 0 || !states["A"].Ready {
		t.Fatalf("problems %v, state %+v; want none and ready", probs, states["A"])
	}
	got, aprobs := Apply(ckBase(), edits)
	if len(aprobs) != 0 || got["p1"].Path != "a.md" || got["p1"].Doc.Content[1].Content[0].Text != "the blue fox" {
		t.Errorf("Apply = %+v, %v; want the reword, the path kept", got["p1"], aprobs)
	}
	if cs := Changes(ckBase(), edits); len(cs) != 1 || cs[0].Node != "n2" {
		t.Errorf("Changes = %+v; want the reword's line only", cs)
	}
}

func TestCheckAfter(t *testing.T) {
	a := RequestEdits{ID: "A", Edits: []Edit{ckText("n2", "the red fox", "A")}}
	b := RequestEdits{ID: "B", After: []string{"A"}, Edits: []Edit{ckText("n3", "other", "B")}}
	probs, st := Check(ckBase(), []RequestEdits{a, b})
	if len(probs) != 0 {
		t.Errorf("problems: %v", probs)
	}
	if !reflect.DeepEqual(st["B"].BlockedBy, []string{"A"}) || st["B"].Ready || !st["A"].Ready {
		t.Errorf("states: %+v", st)
	}

	b2 := b
	b2.After = []string{"X"}
	probs, st = Check(ckBase(), []RequestEdits{a, b2})
	if len(probs) != 0 || !st["B"].Ready || len(st["B"].BlockedBy) != 0 {
		t.Errorf("closed after: %v %+v", probs, st["B"])
	}

	a3 := RequestEdits{ID: "A", After: []string{"B"}, Edits: a.Edits}
	probs, st = Check(ckBase(), []RequestEdits{a3, b})
	if len(probs) != 2 {
		t.Fatalf("cycle problems: %v", probs)
	}
	for _, id := range []string{"A", "B"} {
		p, ok := ckProblem(probs, "after-cycle", id)
		if !ok || p.Level != "decision" || st[id].Ready {
			t.Errorf("%s: %v %+v", id, p, st[id])
		}
	}
}

func TestCheckStaleAndNotAfter(t *testing.T) {
	// A Was that isn't n2's runs.
	a := RequestEdits{ID: "A", Edits: []Edit{ckText("n2", "something else", "x")}}
	probs, st := Check(ckBase(), []RequestEdits{a})
	p, ok := ckProblem(probs, "stale", "A")
	if !ok || p.Level != "decision" || p.Page != "p1" || p.Node != "n2" || len(st["A"].Stale) != 1 || st["A"].Ready {
		t.Errorf("stale: %v %+v", probs, st["A"])
	}

	ins := RequestEdits{ID: "A", Edits: []Edit{{Op: OpInsert, Page: "p1", After: "n3", Content: ps("n7", "new")}}}
	b := RequestEdits{ID: "B", Edits: []Edit{ckText("n7", "new", "newer")}}
	probs, st = Check(ckBase(), []RequestEdits{ins, b})
	p, ok = ckProblem(probs, "not-after", "B")
	if !ok || p.Level != "decision" || p.Node != "n7" || !reflect.DeepEqual(st["B"].NotAfter, []string{"A"}) || len(st["B"].Stale) != 0 || st["B"].Ready {
		t.Errorf("not-after: %v %+v", probs, st["B"])
	}
	if _, bad := ckProblem(probs, "stale", "B"); bad {
		t.Errorf("not-after is also stale: %v", probs)
	}

	b.After = []string{"A"}
	probs, st = Check(ckBase(), []RequestEdits{ins, b})
	if len(probs) != 0 || len(st["B"].NotAfter) != 0 || len(st["B"].Stale) != 0 || !reflect.DeepEqual(st["B"].BlockedBy, []string{"A"}) {
		t.Errorf("with after: %v %+v", probs, st["B"])
	}
}

func TestCheckBadEdits(t *testing.T) {
	big := base64.StdEncoding.EncodeToString(make([]byte, MaxFileSize+1))
	one := "x"
	newDoc := doc(heading("n20", 1, "T"))
	cases := []struct {
		name string
		edit Edit
	}{
		{"unknown op", Edit{Op: "zap", Page: "p1"}},
		{"now holds a block", Edit{Op: OpText, Page: "p1", Node: "n2", Was: []*Node{txt("the red fox")}, Now: []*Node{ps("n9", "x")}, Base: hashRuns([]*Node{txt("the red fox")})}},
		{"insert reuses id", Edit{Op: OpInsert, Page: "p1", Content: ps("n2", "dup")}},
		{"add-file bad base64", Edit{Op: OpAddFile, Path: "a.png", Data: "!!not base64!!"}},
		{"add-file too big", Edit{Op: OpAddFile, Path: "a.png", Data: big}},
		{"attrs no keys", Edit{Op: OpAttrs, Page: "p1", Node: "n1"}},
		{"front no field", Edit{Op: OpFront, Page: "p1", Value: &one}},
		{"add-page no .md", Edit{Op: OpAddPage, Page: "p9", Book: "arch", Path: "new.txt", Content: newDoc}},
		{"text null run", Edit{Op: OpText, Page: "p1", Node: "n2", Was: []*Node{txt("the red fox")}, Now: []*Node{nil}, Base: hashRuns([]*Node{txt("the red fox")})}},
		{"insert null child", Edit{Op: OpInsert, Page: "p1", Content: blockOf("n9", TypeBlockquote, nil, nil)}},
		{"add-page null child", Edit{Op: OpAddPage, Page: "p9", Book: "arch", Path: "new.md", Content: doc(heading("n20", 1, "T"), nil)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			probs, st := Check(ckBase(), []RequestEdits{{ID: "A", Edits: []Edit{c.edit}}})
			p, ok := ckProblem(probs, "bad-edit", "A")
			if !ok || p.Level != "error" || len(probs) != 1 {
				t.Errorf("problems: %v", probs)
			}
			if st["A"].Errors != 1 || st["A"].Ready {
				t.Errorf("state: %+v", st["A"])
			}
		})
	}

	t.Run("same new id in two requests", func(t *testing.T) {
		mk := func(id string) RequestEdits {
			return RequestEdits{ID: id, Edits: []Edit{{Op: OpInsert, Page: "p1", After: "n3", Content: ps("n7", id)}}}
		}
		probs, st := Check(ckBase(), []RequestEdits{mk("A"), mk("B")})
		for _, id := range []string{"A", "B"} {
			if _, ok := ckProblem(probs, "bad-edit", id); !ok || st[id].Errors != 1 || st[id].Ready {
				t.Errorf("%s: %v %+v", id, probs, st[id])
			}
		}
		if len(probs) != 2 {
			t.Errorf("problems: %v", probs)
		}
	})
}

// An edit is checked on the goal its request is written on: one that leans
// on what a request it is after does is not malformed.
func TestCheckBadEditsOnTheAfterGoal(t *testing.T) {
	base := pagesOf(pg("p1", "a.md", doc(
		heading("n1", 1, "Title"),
		blockOf("n3", TypeBlockquote, nil, blockOf("n5", TypeBlockquote, nil, ps("n6", "x"))),
		ps("n7", "seven"),
	)))
	n7 := base["p1"].Doc.Content[2]
	cases := []struct {
		name string
		a, b Edit
	}{
		{"move under a node moved out", Edit{Op: OpMove, Page: "p1", Node: "n5", After: "n1"}, Edit{Op: OpMove, Page: "p1", Node: "n3", Parent: "n5", After: "n6"}},
		{"reuse a deleted id", Edit{Op: OpDelete, Page: "p1", Node: "n7", Base: Hash(n7)}, Edit{Op: OpInsert, Page: "p1", After: "n1", Content: ps("n7", "new")}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			probs, st := Check(base, []RequestEdits{
				{ID: "A", Edits: []Edit{c.a}},
				{ID: "B", After: []string{"A"}, Edits: []Edit{c.b}},
			})
			if len(probs) != 0 || st["B"].Errors != 0 {
				t.Errorf("problems: %v; B: %+v", probs, st["B"])
			}
		})
	}
}

func TestCheckProblemsSorted(t *testing.T) {
	reqs := []RequestEdits{
		{ID: "B", Edits: []Edit{ckText("n3", "wrong", "x"), ckText("n2", "wrong", "x")}},
		{ID: "A", Edits: []Edit{ckText("n3", "wrong", "x"), {Op: "zap"}}},
	}
	probs, _ := Check(ckBase(), reqs)
	if len(probs) != 4 {
		t.Fatalf("problems: %v", probs)
	}
	key := func(p Problem) string { return strings.Join([]string{p.Request, p.Page, p.Node, p.Code}, "\x00") }
	for i := 1; i < len(probs); i++ {
		if key(probs[i-1]) > key(probs[i]) {
			t.Errorf("unsorted at %d: %v", i, probs)
		}
	}
}
