package tree

import (
	"strings"
	"testing"
)

func dlBase(linker ...*Node) Pages {
	blocks := append([]*Node{heading("n30", 1, "Linker")}, linker...)
	return pagesOf(
		pg("p1", "a.md", doc(heading("n1", 1, "One"), ps("n2", "text"), heading("n9", 2, "Target"))),
		pg("p2", "b.md", doc(heading("n20", 1, "Two"), ps("n21", "more"))),
		pg("p3", "c.md", doc(blocks...)),
	)
}

func linkPara(id, href string) *Node { return para(id, txt("see "), txt("it", link(href))) }
func titlePara(id, href string) *Node {
	return para(id, txt("see "), titleLink(href))
}

func dlInsert(content *Node) Edit {
	return Edit{Op: OpInsert, Page: "p1", After: "n2", Content: content}
}

func TestCheckDeadLinks(t *testing.T) {
	removeP2 := func(base Pages) Edit { return Edit{Op: OpRemovePage, Page: "p2", Base: PageHash(base["p2"])} }
	delN9 := func(base Pages) Edit {
		n, _, _, _ := locate(base["p1"], "n9")
		return Edit{Op: OpDelete, Page: "p1", Node: "n9", Base: Hash(n)}
	}
	addPg := func(content *Node) Edit {
		return Edit{Op: OpAddPage, Page: "p8", Book: "arch", Path: "new.md", Content: content}
	}
	tests := []struct {
		name  string
		base  Pages
		edits func(Pages) []Edit
		page  string // the linking page of the one dead link, "" for none
		node  string
	}{
		{"insert to gone page", dlBase(), func(Pages) []Edit { return []Edit{dlInsert(linkPara("n40", "page:p404"))} }, "p1", "n40"},
		{"insert to gone node", dlBase(), func(Pages) []Edit { return []Edit{dlInsert(linkPara("n40", "page:p1#n404"))} }, "p1", "n40"},
		{"insert to live node", dlBase(), func(Pages) []Edit { return []Edit{dlInsert(linkPara("n40", "page:p1#n2"))} }, "", ""},
		{"insert to live page", dlBase(), func(Pages) []Edit { return []Edit{dlInsert(linkPara("n40", "page:p2"))} }, "", ""},
		{"insert .md path", dlBase(), func(Pages) []Edit { return []Edit{dlInsert(linkPara("n40", "b.md#two"))} }, "p1", "n40"},
		{"title_link .md path", dlBase(), func(Pages) []Edit { return []Edit{dlInsert(titlePara("n40", "b.md"))} }, "p1", "n40"},
		{"as-is .md path not this request's", dlBase(linkPara("n31", "b.md")), func(Pages) []Edit { return []Edit{dlInsert(ps("n40", "x"))} }, "", ""},
		{"insert .md path with a query", dlBase(), func(Pages) []Edit { return []Edit{dlInsert(linkPara("n40", "b.md?raw"))} }, "p1", "n40"},
		{"as-is .md path with a removed node's id", dlBase(linkPara("n31", "b.md#n9")), func(b Pages) []Edit { return []Edit{delN9(b)} }, "", ""},
		{"re-inserted .md path the request deletes", dlBase(linkPara("n31", "b.md")), func(b Pages) []Edit {
			n, _, _, _ := locate(b["p3"], "n31")
			return []Edit{{Op: OpDelete, Page: "p3", Node: "n31", Base: Hash(n)}, dlInsert(linkPara("n40", "b.md"))}
		}, "", ""},
		{"insert file link", dlBase(), func(Pages) []Edit { return []Edit{dlInsert(linkPara("n40", "files/x.pdf"))} }, "", ""},
		{"insert url", dlBase(), func(Pages) []Edit { return []Edit{dlInsert(linkPara("n40", "https://example.com/x"))} }, "", ""},
		{"text edit adds dead link", dlBase(ps("n31", "old")), func(Pages) []Edit {
			return []Edit{{Op: OpText, Page: "p3", Node: "n31", Was: []*Node{txt("old")}, Now: []*Node{txt("old"), txt("x", link("page:p404"))}, Base: hashRuns([]*Node{txt("old")})}}
		}, "p3", "n31"},
		{"link already in was", dlBase(linkPara("n31", "page:p404")), func(Pages) []Edit {
			was := []*Node{txt("see "), txt("it", link("page:p404"))}
			return []Edit{{Op: OpText, Page: "p3", Node: "n31", Was: was, Now: []*Node{txt("see "), txt("them", link("page:p404"))}, Base: hashRuns(was)}}
		}, "", ""},
		{"remove page linked from as-is", dlBase(linkPara("n31", "page:p2")), func(b Pages) []Edit { return []Edit{removeP2(b)} }, "p3", "n31"},
		{"remove page linked by title_link", dlBase(titlePara("n31", "page:p2")), func(b Pages) []Edit { return []Edit{removeP2(b)} }, "p3", "n31"},
		{"delete heading linked from as-is", dlBase(linkPara("n31", "page:p1#n9")), func(b Pages) []Edit { return []Edit{delN9(b)} }, "p3", "n31"},
		{"move linked heading to another page", dlBase(linkPara("n31", "page:p1#n9")), func(Pages) []Edit {
			return []Edit{{Op: OpMove, Page: "p2", Node: "n9", After: "n21"}}
		}, "p3", "n31"},
		{"move linked heading within its page", dlBase(linkPara("n31", "page:p1#n9")), func(Pages) []Edit {
			return []Edit{{Op: OpMove, Page: "p1", Node: "n9", After: "n1"}}
		}, "", ""},
		{"as-is dead link not this request's", dlBase(linkPara("n31", "page:p404")), func(Pages) []Edit { return []Edit{dlInsert(ps("n40", "x"))} }, "", ""},
		{"title_link inserted dead", dlBase(), func(Pages) []Edit { return []Edit{dlInsert(titlePara("n40", "page:p404"))} }, "p1", "n40"},
		{"title_link inserted live", dlBase(), func(Pages) []Edit { return []Edit{dlInsert(titlePara("n40", "page:p2"))} }, "", ""},
		{"new page links to gone page", dlBase(), func(Pages) []Edit {
			return []Edit{addPg(doc(heading("n50", 1, "New"), linkPara("n51", "page:p404")))}
		}, "p8", "n51"},
		{"new page links to page the request adds", dlBase(), func(Pages) []Edit {
			return []Edit{
				addPg(doc(heading("n50", 1, "New"), linkPara("n51", "page:p9#n61"))),
				{Op: OpAddPage, Page: "p9", Book: "arch", Path: "other.md", Content: doc(heading("n60", 1, "Other"), ps("n61", "x"))},
			}
		}, "", ""},
	}
	for _, c := range tests {
		t.Run(c.name, func(t *testing.T) {
			probs, st := Check(c.base, []RequestEdits{{ID: "A", Edits: c.edits(c.base)}})
			var dead []Problem
			for _, p := range probs {
				if p.Code == "dead-link" {
					dead = append(dead, p)
				}
			}
			if c.page == "" {
				if len(probs) != 0 || !st["A"].Ready {
					t.Fatalf("problems %v, state %+v", probs, st["A"])
				}
				return
			}
			if len(dead) != 1 || len(probs) != 1 {
				t.Fatalf("problems %v", probs)
			}
			p := dead[0]
			if p.Level != "decision" || p.Request != "A" || p.Page != c.page || p.Node != c.node {
				t.Errorf("problem %+v", p)
			}
			if len(st["A"].DeadLinks) != 1 || st["A"].Ready {
				t.Errorf("state %+v", st["A"])
			}
		})
	}

	t.Run("an .md path names no page", func(t *testing.T) {
		probs, _ := Check(dlBase(), []RequestEdits{{ID: "A", Edits: []Edit{dlInsert(linkPara("n40", "b.md"))}}})
		if len(probs) != 1 || !strings.Contains(probs[0].Message, "page:<id>") {
			t.Errorf("problems %v", probs)
		}
	})

	t.Run("message names the linking page", func(t *testing.T) {
		base := dlBase(linkPara("n31", "page:p2"))
		probs, _ := Check(base, []RequestEdits{{ID: "A", Edits: []Edit{removeP2(base)}}})
		if len(probs) != 1 || !strings.Contains(probs[0].Message, "Linker") {
			t.Errorf("problems %v", probs)
		}
	})
}

func TestCheckNoAlt(t *testing.T) {
	base := pagesOf(pg("p1", "a.md", doc(heading("n1", 1, "One"), image("n5", "a.png", "ok"), diagram("n6", "ok", "graph TD"),
		image("n7", "b.png", ""), diagram("n8", "", "graph TD"))))
	ins := func(n *Node) []Edit { return []Edit{{Op: OpInsert, Page: "p1", After: "n1", Content: n}} }
	tests := []struct {
		name  string
		edits []Edit
		node  string // "" for none
	}{
		{"image blank", ins(image("n9", "x.png", "")), "n9"},
		{"image spaces", ins(image("n9", "x.png", "  ")), "n9"},
		{"diagram blank", ins(diagram("n9", "", "graph TD")), "n9"},
		{"image with alt", ins(image("n9", "x.png", "A picture")), ""},
		{"diagram with alt", ins(diagram("n9", "Flow", "graph TD")), ""},
		{"add-page image", []Edit{{Op: OpAddPage, Page: "p8", Book: "arch", Path: "n.md", Content: doc(heading("n50", 1, "N"), image("n51", "x.png", ""))}}, "n51"},
		{"inside a list", ins(bullets("n9", item("n10", image("n11", "x.png", "")))), "n11"},
		{"attrs blank alt on image", []Edit{attrsEdit(base, "p1", "n5", map[string]any{"alt": ""})}, "n5"},
		{"attrs blank alt on diagram", []Edit{attrsEdit(base, "p1", "n6", map[string]any{"alt": " "})}, "n6"},
		{"attrs real alt", []Edit{attrsEdit(base, "p1", "n7", map[string]any{"alt": "now"})}, ""},
		{"attrs other key on blank image", []Edit{attrsEdit(base, "p1", "n7", map[string]any{"src": "c.png"})}, ""},
	}
	for _, c := range tests {
		t.Run(c.name, func(t *testing.T) {
			probs, st := Check(base, []RequestEdits{{ID: "A", Edits: c.edits}})
			if c.node == "" {
				if len(probs) != 0 {
					t.Fatalf("problems %v", probs)
				}
				return
			}
			if len(probs) != 1 || probs[0].Code != "no-alt" || probs[0].Level != "error" || probs[0].Node != c.node || probs[0].Request != "A" {
				t.Fatalf("problems %v", probs)
			}
			if st["A"].Errors != 1 || st["A"].Ready {
				t.Errorf("state %+v", st["A"])
			}
		})
	}
}

func TestValidFront(t *testing.T) {
	ok := []Field{{"summary", "One line"}, {"owns", "- a\n- b"}, {"internal", "true"}, {"x", ""}, {"normative", "false"}, {"a.b-c_1", "v"}}
	for _, f := range ok {
		if err := ValidFront(f); err != nil {
			t.Errorf("%+v: %v", f, err)
		}
	}
	bad := []Field{{"", "v"}, {"has space", "v"}, {"k:", "v"}, {"summary", "a: b: c"}, {"summary", "[unclosed"},
		{"summary", "a\n---\nb"}, {"internal", "yes please"}, {"normative", "1"}}
	for _, f := range bad {
		if err := ValidFront(f); err == nil {
			t.Errorf("%+v: no error", f)
		}
	}
}

func TestCheckBadFront(t *testing.T) {
	v := func(s string) *string { return &s }
	base := ckBase()
	probs, st := Check(base, []RequestEdits{{ID: "A", Edits: []Edit{{Op: OpFront, Page: "p1", Field: "summary", Value: v("[unclosed")}}}})
	if len(probs) != 1 || probs[0].Code != "bad-front" || probs[0].Level != "error" || probs[0].Field != "summary" ||
		probs[0].Page != "p1" || probs[0].Request != "A" || st["A"].Errors != 1 || st["A"].Ready {
		t.Errorf("problems %v, state %+v", probs, st["A"])
	}
	probs, st = Check(base, []RequestEdits{{ID: "A", Edits: []Edit{
		{Op: OpFront, Page: "p1", Field: "summary", Value: nil},
		{Op: OpFront, Page: "p1", Field: "owns", Value: v("- a")},
	}}})
	if len(probs) != 0 || !st["A"].Ready {
		t.Errorf("valid: %v %+v", probs, st["A"])
	}
}
