package tree

import "testing"

func TestFillBase(t *testing.T) {
	pages := applyBase()
	n2 := pages["p1"].Doc.Content[1]
	table3 := pages["p1"].Doc.Content[2]
	tests := []struct {
		name string
		e    Edit
	}{
		{"text with Was", Edit{Op: OpText, Page: "p1", Node: "n2", Was: n2.Content, Now: []*Node{txt("one three")}}},
		{"text without Was", Edit{Op: OpText, Page: "p1", Node: "n2", Now: []*Node{txt("one three")}}},
		{"attrs", Edit{Op: OpAttrs, Page: "p1", Node: "n1", Attrs: map[string]any{"level": 2}}},
		{"delete", Edit{Op: OpDelete, Page: "p1", Node: table3.ID()}},
		{"front old", Edit{Op: OpFront, Page: "p1", Field: "summary", Value: strp("new")}},
		{"front new", Edit{Op: OpFront, Page: "p1", Field: "tags", Value: strp("x")}},
		{"front delete", Edit{Op: OpFront, Page: "p1", Field: "read_when"}},
		{"remove-page", Edit{Op: OpRemovePage, Page: "p2"}},
		{"insert", Edit{Op: OpInsert, Page: "p1", After: "n2", Content: ps("n40", "new")}},
		{"move", Edit{Op: OpMove, Page: "p1", Node: "n6", After: "n1"}},
		{"move-page", Edit{Op: OpMovePage, Page: "p2", Path: "moved.md"}},
		{"add-page", Edit{Op: OpAddPage, Page: "p9", Book: "help", Path: "n.md", Content: doc(heading("n50", 1, "N"))}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			filled := FillBase(pages, tc.e)
			if _, probs := Apply(pages, []Edit{filled}); len(probs) > 0 {
				t.Errorf("Apply(FillBase(e)) = %+v", probs)
			}
			switch tc.e.Op {
			case OpInsert, OpMove, OpAddPage, OpMovePage:
				if filled.Base != "" {
					t.Errorf("Base = %q, want empty", filled.Base)
				}
			case OpFront:
				if tc.name == "front new" && filled.Base != "" {
					t.Errorf("a field the page lacks has Base %q", filled.Base)
				}
			default:
				if filled.Base == "" {
					t.Error("Base not set")
				}
			}
		})
	}

	t.Run("text sets Was", func(t *testing.T) {
		filled := FillBase(pages, Edit{Op: OpText, Page: "p1", Node: "n2", Now: []*Node{txt("x")}})
		if len(filled.Was) != 1 || filled.Was[0].Text != "one two" {
			t.Errorf("Was = %+v", filled.Was)
		}
	})
	t.Run("a set Base is kept", func(t *testing.T) {
		e := Edit{Op: OpDelete, Page: "p1", Node: "n2", Base: "feedfacefeedface"}
		if got := FillBase(pages, e); got.Base != e.Base {
			t.Errorf("Base = %q", got.Base)
		}
		if _, probs := Apply(pages, []Edit{FillBase(pages, e)}); len(probs) != 1 || probs[0].Code != "stale" {
			t.Errorf("a wrong Base should stay stale: %+v", probs)
		}
	})
	t.Run("a missing target leaves Base empty", func(t *testing.T) {
		for _, e := range []Edit{
			{Op: OpDelete, Page: "p1", Node: "n999"},
			{Op: OpText, Page: "p1", Node: "n999", Now: []*Node{txt("x")}},
			{Op: OpAttrs, Page: "p1", Node: "n999", Attrs: map[string]any{"a": 1}},
			{Op: OpRemovePage, Page: "nope"},
			{Op: OpFront, Page: "nope", Field: "summary"},
		} {
			if got := FillBase(pages, e); got.Base != "" {
				t.Errorf("%s: Base = %q", e.Op, got.Base)
			}
		}
	})
	t.Run("pages and the edit are left alone", func(t *testing.T) {
		before := pagesJSON(t, pages)
		e := Edit{Op: OpText, Page: "p1", Node: "n2", Now: []*Node{txt("x")}}
		FillBase(pages, e)
		if pagesJSON(t, pages) != before || e.Was != nil {
			t.Error("FillBase changed its arguments")
		}
	})
}
