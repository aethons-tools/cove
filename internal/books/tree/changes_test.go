package tree

import (
	"strings"
	"testing"
)

func changesBase() Pages {
	return pagesOf(
		pg("p1", "status.md", doc(
			heading("n1", 1, "Status page"),
			heading("n2", 2, "Statuses"),
			table("n3", row("n4", header("n13", "State")), row("n14", cell("n15", "Done"))),
			ps("n5", "Old text here"),
			heading("n6", 2, "Zoom"),
			ps("n7", "Zoom text"),
			heading("n8", 2, "Setup"),
			codeBlock("n9", "sh", "x"),
			bullets("n10", item("n11", ps("n21", "First")), item("n12", ps("n22", "Second"))),
		)),
		pg("p2", "other.md", doc(heading("n30", 1, "Other"))),
	)
}

func chText(page, node, now string, base Pages) Edit {
	n, _, _, _ := locate(base[page], node)
	return Edit{Op: OpText, Page: page, Node: node, Was: n.Content, Now: []*Node{txt(now)}, Base: hashRuns(n.Content)}
}

func attrsEdit(base Pages, page, node string, attrs map[string]any) Edit {
	n, _, _, _ := locate(base[page], node)
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	return Edit{Op: OpAttrs, Page: page, Node: node, Attrs: attrs, Base: hashAttrs(n.Attrs, keys)}
}

func deleteEdit(base Pages, page, node string) Edit {
	n, _, _, _ := locate(base[page], node)
	return Edit{Op: OpDelete, Page: page, Node: node, Base: Hash(n)}
}

func TestChanges(t *testing.T) {
	b := changesBase()
	hashOfPage := PageHash(b["p1"])
	newDoc := doc(heading("n40", 1, "Telling agents what they need to know"), ps("n41", "Body"))
	longQuote := "alpha bravo charlie delta echo foxtrot golf hotel india juliet"
	tests := []struct {
		name  string
		edits []Edit
		want  []Change
	}{
		{"insert row", []Edit{{Op: OpInsert, Page: "p1", Parent: "n3", After: "n14", Content: row("n16", cell("n17", "Blocked"))}},
			[]Change{{"p1", "n16", "added", `added row "Blocked" to the table under Statuses`}}},
		{"delete paragraph", []Edit{deleteEdit(b, "p1", "n5")},
			[]Change{{"p1", "n5", "removed", `removed paragraph "Old text here" under Statuses`}}},
		{"text on paragraph", []Edit{chText("p1", "n7", "Zoom now", b)},
			[]Change{{"p1", "n7", "changed", `reworded a paragraph under Zoom`}}},
		{"text on heading", []Edit{chText("p1", "n2", "Status values", b)},
			[]Change{{"p1", "n2", "changed", `reworded heading "Status values"`}}},
		{"text on cell", []Edit{chText("p1", "n15", "Finished", b)},
			[]Change{{"p1", "n15", "changed", `reworded cell "Finished" in the table under Statuses`}}},
		{"text on code", []Edit{chText("p1", "n9", "y", b)},
			[]Change{{"p1", "n9", "changed", `changed a code block under Setup`}}},
		{"heading level", []Edit{attrsEdit(b, "p1", "n6", map[string]any{"level": 3})},
			[]Change{{"p1", "n6", "changed", `changed heading "Zoom" to level 3`}}},
		{"code language", []Edit{attrsEdit(b, "p1", "n9", map[string]any{"language": "go"})},
			[]Change{{"p1", "n9", "changed", `changed a code block under Setup: language go`}}},
		{"move item first", []Edit{{Op: OpMove, Page: "p1", Node: "n12", Parent: "n10"}},
			[]Change{{"p1", "n12", "moved", `moved item "Second" in the list under Setup`}}},
		{"move to another page", []Edit{{Op: OpMove, Page: "p2", Node: "n5", After: "n30"}},
			[]Change{{"p2", "n5", "moved", `moved paragraph "Old text here" to Other`}}},
		{"text in an item's paragraph", []Edit{chText("p1", "n21", "First!", b)},
			[]Change{{"p1", "n11", "changed", `reworded item "First!" in the list under Setup`}}},
		{"new page", []Edit{
			{Op: OpAddPage, Page: "p9", Book: "arch", Path: "new.md", Label: "arch/new", Content: newDoc},
			{Op: OpFront, Page: "p9", Field: "summary", Value: strp("S")},
			{Op: OpFront, Page: "p9", Field: "read_when", Value: strp("R")},
		}, []Change{{"p9", "", "new-page", `new page Telling agents what they need to know`}}},
		{"remove page", []Edit{{Op: OpRemovePage, Page: "p1", Base: hashOfPage}},
			[]Change{{"p1", "", "removed-page", `removed page Status page`}}},
		{"move page", []Edit{{Op: OpMovePage, Page: "p1", Path: "usage/new.md", Book: "arch"}},
			[]Change{{"p1", "", "renamed-page", `moved page to arch/usage/new.md`}}},
		{"move page keeps its book", []Edit{{Op: OpMovePage, Page: "p1", Path: "new.md"}},
			[]Change{{"p1", "", "renamed-page", `moved page to arch/new.md`}}},
		{"front set", []Edit{{Op: OpFront, Page: "p1", Field: "summary", Value: strp("New summary\nmore"), Base: ""}},
			[]Change{{"p1", "", "front", `set summary to New summary`}}},
		{"front removed", []Edit{{Op: OpFront, Page: "p1", Field: "read_when"}},
			[]Change{{"p1", "", "front", `removed read_when`}}},
		{"insert table with a text edit inside", []Edit{
			{Op: OpInsert, Page: "p1", After: "n5", Content: table("n50", row("n51", cell("n52", "Cat")))},
			{Op: OpText, Page: "p1", Node: "n52", Was: []*Node{txt("Cat")}, Now: []*Node{txt("Cats")}, Base: hashRuns([]*Node{txt("Cat")})},
			{Op: OpInsert, Page: "p1", Parent: "n50", After: "n51", Content: row("n53", cell("n54", "Dog"))},
		}, []Change{{"p1", "n50", "added", `added table "Cats" under Statuses`}}},
		{"attrs and text on one node", []Edit{
			attrsEdit(b, "p1", "n2", map[string]any{"level": 3}),
			chText("p1", "n2", "Status values", b),
		}, []Change{{"p1", "n2", "changed", `reworded heading "Status values"`}}},
		{"two inserts", []Edit{
			{Op: OpInsert, Page: "p1", After: "n5", Content: ps("n60", "Fresh")},
			{Op: OpInsert, Page: "p1", After: "n60", Content: ps("n61", "")},
		}, []Change{
			{"p1", "n60", "added", `added paragraph "Fresh" under Statuses`},
			{"p1", "n61", "added", `added a paragraph under Statuses`},
		}},
		{"order of first edit", []Edit{
			chText("p1", "n7", "a", b),
			deleteEdit(b, "p1", "n5"),
			attrsEdit(b, "p1", "n9", map[string]any{"language": "go"}),
			attrsEdit(b, "p1", "n9", map[string]any{"meta": "x"}),
		}, []Change{
			{"p1", "n7", "changed", `reworded a paragraph under Zoom`},
			{"p1", "n5", "removed", `removed paragraph "Old text here" under Statuses`},
			{"p1", "n9", "changed", `changed a code block under Setup: language go, meta x`},
		}},
		{"long quote", []Edit{{Op: OpInsert, Page: "p1", After: "n5", Content: ps("n62", longQuote)}},
			[]Change{{"p1", "n62", "added", `added paragraph "alpha bravo charlie delta echo foxtrot…" under Statuses`}}},
		{"delete row", []Edit{deleteEdit(b, "p1", "n14")},
			[]Change{{"p1", "n14", "removed", `removed row "Done" from the table under Statuses`}}},
		{"add file", []Edit{{Op: OpAddFile, Path: "x.png"}}, nil},
		{"quote with quotes", []Edit{{Op: OpInsert, Page: "p1", After: "n5", Content: ps("n63", `say "hi"`)}},
			[]Change{{"p1", "n63", "added", `added paragraph "say "hi"" under Statuses`}}},
		{"map attr", []Edit{attrsEdit(b, "p1", "n9", map[string]any{"meta": map[string]any{"a": 1}})},
			[]Change{{"p1", "n9", "changed", `changed a code block under Setup: meta {"a":1}`}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Changes(b, tt.edits)
			if len(got) != len(tt.want) {
				t.Fatalf("got %d changes %v, want %v", len(got), got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("change %d:\n got  %+v\n want %+v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestChangesDoesNotChangeItsInput(t *testing.T) {
	b := changesBase()
	want := pageJSON(t, b["p1"])
	Changes(b, []Edit{deleteEdit(b, "p1", "n5"), chText("p1", "n7", "q", b)})
	if got := pageJSON(t, b["p1"]); got != want {
		t.Errorf("base changed:\n got  %s\n want %s", got, want)
	}
}

func TestChangesOfStaleEdits(t *testing.T) {
	b := changesBase()
	tests := []struct {
		name string
		e    Edit
		want Change
	}{
		{"insert under a gone parent", Edit{Op: OpInsert, Page: "p1", Parent: "n99", Content: ps("n70", "Lost")},
			Change{"p1", "n70", "added", `added paragraph "Lost"`}},
		{"text on a gone node", Edit{Op: OpText, Page: "p1", Node: "n98", Was: []*Node{txt("a")}, Now: []*Node{txt("b")}},
			Change{"p1", "n98", "changed", `reworded a paragraph`}},
		{"delete of a gone node", Edit{Op: OpDelete, Page: "p1", Node: "n97", Base: "x"},
			Change{"p1", "n97", "removed", `removed a block`}},
		{"attrs on a gone heading", Edit{Op: OpAttrs, Page: "p1", Node: "n96", Attrs: map[string]any{"level": 3}, Base: "x"},
			Change{"p1", "n96", "changed", `changed a block: level 3`}},
		{"add-page with no doc", Edit{Op: OpAddPage, Page: "p9", Book: "arch", Path: "new.md"},
			Change{"p9", "", "new-page", `new page arch/new.md`}},
		{"add-page with no title", Edit{Op: OpAddPage, Page: "p9", Book: "arch", Path: "new.md", Content: doc(ps("n71", "Body"))},
			Change{"p9", "", "new-page", `new page arch/new.md`}},
		{"add-page with no path", Edit{Op: OpAddPage, Page: "p9"},
			Change{"p9", "", "new-page", `new page p9`}},
		{"add-page with nothing", Edit{Op: OpAddPage},
			Change{"", "", "new-page", `added a page`}},
		{"insert of a node with no type", Edit{Op: OpInsert, Page: "p1", After: "n5", Content: &Node{Attrs: map[string]any{"id": "n72"}}},
			Change{"p1", "n72", "added", `added a block`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Changes(b, []Edit{tt.e})
			if len(got) != 1 || got[0] != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
			if len(got) == 1 && strings.Contains(got[0].Line, " under ") {
				t.Errorf("line has under: %q", got[0].Line)
			}
		})
	}
}
