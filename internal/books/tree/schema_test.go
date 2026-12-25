package tree

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestNewNodeFillsDefaults(t *testing.T) {
	tests := []struct {
		typ   string
		attrs map[string]any
		want  map[string]any
	}{
		{TypeDoc, nil, nil},
		{TypeHeading, map[string]any{"id": "n1"}, map[string]any{"id": "n1", "level": 1}},
		{TypeHeading, map[string]any{"id": "n1", "level": 3}, map[string]any{"id": "n1", "level": 3}},
		{TypeParagraph, map[string]any{"id": "n1"}, map[string]any{"id": "n1"}},
		{TypeBlockquote, map[string]any{"id": "n1"}, map[string]any{"id": "n1"}},
		{TypeBulletList, map[string]any{"id": "n1"}, map[string]any{"id": "n1", "tight": true}},
		{TypeOrderedList, map[string]any{"id": "n1"}, map[string]any{"id": "n1", "start": 1, "tight": true}},
		{TypeListItem, map[string]any{"id": "n1"}, map[string]any{"id": "n1", "checked": nil}},
		{TypeTable, map[string]any{"id": "n1"}, map[string]any{"id": "n1"}},
		{TypeTableRow, map[string]any{"id": "n1"}, map[string]any{"id": "n1"}},
		{TypeTableHeader, map[string]any{"id": "n1"}, map[string]any{"id": "n1", "align": nil}},
		{TypeTableCell, map[string]any{"id": "n1"}, map[string]any{"id": "n1", "align": nil}},
		{TypeCodeBlock, map[string]any{"id": "n1"}, map[string]any{"id": "n1", "language": ""}},
		{TypeDiagram, map[string]any{"id": "n1"}, map[string]any{"id": "n1", "alt": ""}},
		{TypeImage, map[string]any{"id": "n1", "src": "a.png"}, map[string]any{"id": "n1", "src": "a.png", "alt": nil, "title": nil}},
		{TypeNote, map[string]any{"id": "n1"}, map[string]any{"id": "n1"}},
		{TypeInternal, map[string]any{"id": "n1"}, map[string]any{"id": "n1"}},
		{TypeDefinitionList, map[string]any{"id": "n1"}, map[string]any{"id": "n1"}},
		{TypeDefinitionTerm, map[string]any{"id": "n1"}, map[string]any{"id": "n1"}},
		{TypeDefinitionDescription, map[string]any{"id": "n1"}, map[string]any{"id": "n1"}},
		{TypeHorizontalRule, map[string]any{"id": "n1"}, map[string]any{"id": "n1"}},
		{TypeHTMLBlock, map[string]any{"id": "n1"}, map[string]any{"id": "n1", "raw": ""}},
		{TypeFootnoteDefinition, map[string]any{"id": "n1", "label": "1"}, map[string]any{"id": "n1", "label": "1"}},
		{TypeText, nil, nil},
		{TypeHardBreak, nil, nil},
		{TypeFootnoteRef, map[string]any{"label": "1"}, map[string]any{"label": "1"}},
		{TypeInlineHTML, nil, map[string]any{"raw": ""}},
		{TypeTitleLink, map[string]any{"href": "a.md"}, map[string]any{"href": "a.md", "title": nil, "fragment": nil}},
	}
	for _, tt := range tests {
		got := NewNode(tt.typ, tt.attrs)
		if got.Type != tt.typ || !reflect.DeepEqual(got.Attrs, tt.want) {
			t.Errorf("NewNode(%s, %v) attrs = %#v, want %#v", tt.typ, tt.attrs, got.Attrs, tt.want)
		}
	}
	item := NewNode(TypeListItem, map[string]any{"id": "n1"})
	if v, ok := item.Attrs["checked"]; !ok || v != nil {
		t.Errorf("list_item checked = %v, %v; want a nil value present", v, ok)
	}
}

func TestTextSortsMarks(t *testing.T) {
	n := Text("x", Mark{Type: MarkCode}, Mark{Type: MarkLink, Attrs: map[string]any{"href": "a"}}, Mark{Type: MarkStrong})
	var got []string
	for _, m := range n.Marks {
		got = append(got, m.Type)
	}
	if want := []string{"strong", "link", "code"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("marks = %v, want %v", got, want)
	}
	if n.Type != TypeText || n.Text != "x" {
		t.Fatalf("node = %+v", n)
	}
}

func p(id string, content ...*Node) *Node {
	return NewNode(TypeParagraph, map[string]any{"id": id}, content...)
}
func nd(typ, id string, content ...*Node) *Node {
	return NewNode(typ, map[string]any{"id": id}, content...)
}

func fullDoc() *Node {
	link := Mark{Type: MarkLink, Attrs: map[string]any{"href": "page:p1"}}
	return NewNode(TypeDoc, nil,
		NewNode(TypeHeading, map[string]any{"id": "n1", "level": 2}, Text("Title")),
		p("n2", Text("a", Mark{Type: MarkStrong}, Mark{Type: MarkCode}), NewNode(TypeHardBreak, nil),
			NewNode(TypeFootnoteRef, map[string]any{"label": "1"}), NewNode(TypeInlineHTML, map[string]any{"raw": "<b>"}),
			NewNode(TypeTitleLink, map[string]any{"href": "a.md"}), Text("b", link),
			Text("c", Mark{Type: MarkInternalPhrase}, Mark{Type: MarkDirective, Attrs: map[string]any{"name": "x"}}, Mark{Type: MarkEm}, Mark{Type: MarkStrike})),
		nd(TypeBlockquote, "n3", p("n4")),
		nd(TypeBulletList, "n5", nd(TypeListItem, "n6"), nd(TypeListItem, "n7", p("n8"))),
		nd(TypeOrderedList, "n9", nd(TypeListItem, "n10", p("n11"))),
		nd(TypeTable, "n12",
			nd(TypeTableRow, "n13", nd(TypeTableHeader, "n14", Text("h"))),
			nd(TypeTableRow, "n15", NewNode(TypeTableCell, map[string]any{"id": "n16", "align": "center"}, Text("c")))),
		NewNode(TypeCodeBlock, map[string]any{"id": "n17", "language": "go"}, Text("x := 1")),
		nd(TypeDiagram, "n18", Text("graph TD")),
		NewNode(TypeImage, map[string]any{"id": "n19", "src": "images/a.png"}),
		nd(TypeNote, "n1a", p("n1b")),
		nd(TypeInternal, "n1c", p("n1d")),
		nd(TypeDefinitionList, "n1e",
			nd(TypeDefinitionTerm, "n1f", Text("t")), nd(TypeDefinitionTerm, "n1g", Text("u")),
			nd(TypeDefinitionDescription, "n1h", p("n1i")), nd(TypeDefinitionTerm, "n1j", Text("v")),
			nd(TypeDefinitionDescription, "n1k", p("n1l"))),
		nd(TypeHorizontalRule, "n1m"),
		NewNode(TypeHTMLBlock, map[string]any{"id": "n1n", "raw": "<hr>"}),
		NewNode(TypeFootnoteDefinition, map[string]any{"id": "n1o", "label": "1"}, p("n1p")),
	)
}

func TestValidate(t *testing.T) {
	// with edits a valid tree; mut changes it.
	with := func(mut func(d *Node)) *Node { d := fullDoc(); mut(d); return d }
	tests := []struct {
		name string
		doc  *Node
		want []string
	}{
		{"valid, every type", fullDoc(), nil},
		{"empty doc", NewNode(TypeDoc, nil), nil},
		{"block without id", NewNode(TypeDoc, nil, NewNode(TypeParagraph, nil)), []string{"a paragraph has no id"}},
		{"duplicate id", NewNode(TypeDoc, nil, p("n1"), p("n1")), []string{"n1: the id is used twice"}},
		{"malformed id", NewNode(TypeDoc, nil, p("x1")), []string{`x1: the id "x1" doesn't match n[0-9a-z]+`}},
		{"doc with id", NewNode(TypeDoc, map[string]any{"id": "n1"}), []string{"a doc can't have an id"}},
		{"paragraph in table_row", NewNode(TypeDoc, nil, nd(TypeTable, "n1", nd(TypeTableRow, "n2", p("n3")))),
			[]string{"n2: a paragraph can't be in a table_row"}},
		{"mixed row", NewNode(TypeDoc, nil, nd(TypeTable, "n1", nd(TypeTableRow, "n2", nd(TypeTableHeader, "n3"), nd(TypeTableCell, "n4")))),
			[]string{"n2: the content of a table_row must be table_header* | table_cell*, not [table_header table_cell]"}},
		{"empty table", NewNode(TypeDoc, nil, nd(TypeTable, "n1")),
			[]string{"n1: the content of a table must be table_row+, not []"}},
		{"heading level 0", NewNode(TypeDoc, nil, NewNode(TypeHeading, map[string]any{"id": "n1", "level": 0})),
			[]string{"n1: a heading's level must be 1 to 6, not 0"}},
		{"heading level 7", NewNode(TypeDoc, nil, NewNode(TypeHeading, map[string]any{"id": "n1", "level": 7})),
			[]string{"n1: a heading's level must be 1 to 6, not 7"}},
		{"align middle", NewNode(TypeDoc, nil, nd(TypeTable, "n1", nd(TypeTableRow, "n2",
			NewNode(TypeTableCell, map[string]any{"id": "n3", "align": "middle"})))),
			[]string{"n3: align must be left, center, right or null, not middle"}},
		{"marked text in code_block", NewNode(TypeDoc, nil, nd(TypeCodeBlock, "n1", Text("x", Mark{Type: MarkStrong}))),
			[]string{"n1: text in a code_block can't have marks"}},
		{"unknown node type", NewNode(TypeDoc, nil, nd("sidebar", "n1")), []string{`unknown node type "sidebar"`}},
		{"unknown mark type", NewNode(TypeDoc, nil, p("n1", Text("x", Mark{Type: "wavy"}))), []string{`n1: unknown mark type "wavy"`}},
		{"empty text", NewNode(TypeDoc, nil, p("n1", Text(""))), []string{"n1: a text node is empty"}},
		{"definition_list starts with a description",
			NewNode(TypeDoc, nil, nd(TypeDefinitionList, "n1", nd(TypeDefinitionDescription, "n2", p("n3")), nd(TypeDefinitionTerm, "n4", Text("t")))),
			[]string{"n1: the content of a definition_list must be (definition_term+ definition_description+)+, not [definition_description definition_term]"}},
		{"list_item in doc", NewNode(TypeDoc, nil, nd(TypeListItem, "n1")), []string{"a list_item can't be in a doc"}},
		{"inline in doc", NewNode(TypeDoc, nil, Text("x")), []string{"a text can't be in a doc"}},
		{"marks out of order", NewNode(TypeDoc, nil, p("n1", &Node{Type: TypeText, Text: "x",
			Marks: []Mark{{Type: MarkCode}, {Type: MarkStrong}}})), []string{"n1: the mark strong is out of order or repeated"}},
		{"image without src", with(func(d *Node) { delete(d.Content[8].Attrs, "src") }), []string{`n19: an image needs the attr "src"`}},
		{"diagram alt with both quotes", NewNode(TypeDoc, nil, NewNode(TypeDiagram, map[string]any{"id": "n1", "alt": `It's "x"`}, Text("graph TD"))),
			[]string{`n1: a diagram's alt can't hold both " and ', the Books view reads it from alt="…" or alt='…'`}},
		{"diagram alt with leading space", NewNode(TypeDoc, nil, NewNode(TypeDiagram, map[string]any{"id": "n1", "alt": " Flow"}, Text("graph TD"))),
			[]string{"n1: a diagram's alt can't start or end with white space, the Books view trims it"}},
		{"diagram alt with trailing tab", NewNode(TypeDoc, nil, NewNode(TypeDiagram, map[string]any{"id": "n1", "alt": "Flow\t"}, Text("graph TD"))),
			[]string{"n1: a diagram's alt can't start or end with white space, the Books view trims it"}},
		{"diagram alt with a newline", NewNode(TypeDoc, nil, NewNode(TypeDiagram, map[string]any{"id": "n1", "alt": "a\nb"}, Text("graph TD"))),
			[]string{"n1: a diagram's alt can't hold a line break, it is written in the fence's info line"}},
		{"diagram alt with a carriage return", NewNode(TypeDoc, nil, NewNode(TypeDiagram, map[string]any{"id": "n1", "alt": "a\rb"}, Text("graph TD"))),
			[]string{"n1: a diagram's alt can't hold a line break, it is written in the fence's info line"}},
		{"diagram alt with a backtick", NewNode(TypeDoc, nil, NewNode(TypeDiagram, map[string]any{"id": "n1", "alt": "a `b` c"}, Text("graph TD"))),
			nil},
		{"root not doc", p("n1"), []string{"the root must be a doc"}},
		{"heading level 2.5", NewNode(TypeDoc, nil, NewNode(TypeHeading, map[string]any{"id": "n1", "level": 2.5})),
			[]string{"n1: a heading's level must be an integer, not 2.5"}},
		{"heading level 2.0 from JSON", NewNode(TypeDoc, nil, NewNode(TypeHeading, map[string]any{"id": "n1", "level": 2.0})), nil},
		{"heading level null", NewNode(TypeDoc, nil, NewNode(TypeHeading, map[string]any{"id": "n1", "level": nil})),
			[]string{"n1: a heading's level must be an integer, not <nil>"}},
		{"heading without a level", NewNode(TypeDoc, nil, &Node{Type: TypeHeading, Attrs: map[string]any{"id": "n1"}}),
			[]string{"n1: a heading's level must be 1 to 6, not <nil>"}},
		{"heading level a string", NewNode(TypeDoc, nil, NewNode(TypeHeading, map[string]any{"id": "n1", "level": "2"})),
			[]string{`n1: a heading's level must be an integer, not "2"`}},
		{"tight a string", NewNode(TypeDoc, nil, NewNode(TypeBulletList, map[string]any{"id": "n1", "tight": "yes"}, nd(TypeListItem, "n2"))),
			[]string{`n1: a bullet_list's tight must be true or false, not "yes"`}},
		{"tight null", NewNode(TypeDoc, nil, NewNode(TypeBulletList, map[string]any{"id": "n1", "tight": nil}, nd(TypeListItem, "n2"))),
			[]string{"n1: a bullet_list's tight must be true or false, not <nil>"}},
		{"checked a number", NewNode(TypeDoc, nil, nd(TypeBulletList, "n1", NewNode(TypeListItem, map[string]any{"id": "n2", "checked": 1}))),
			[]string{"n2: a list_item's checked must be true or false or null, not 1"}},
		{"checked true", NewNode(TypeDoc, nil, nd(TypeBulletList, "n1", NewNode(TypeListItem, map[string]any{"id": "n2", "checked": true}))), nil},
		{"start a string", NewNode(TypeDoc, nil, NewNode(TypeOrderedList, map[string]any{"id": "n1", "start": "3"}, nd(TypeListItem, "n2"))),
			[]string{`n1: an ordered_list's start must be an integer, not "3"`}},
		{"start 1.5", NewNode(TypeDoc, nil, NewNode(TypeOrderedList, map[string]any{"id": "n1", "start": 1.5}, nd(TypeListItem, "n2"))),
			[]string{"n1: an ordered_list's start must be an integer, not 1.5"}},
		{"unknown attr", NewNode(TypeDoc, nil, NewNode(TypeParagraph, map[string]any{"id": "n1", "colspan": 2})),
			[]string{`n1: a paragraph has an unknown attr "colspan"`}},
		{"unknown attr on an inline", NewNode(TypeDoc, nil, p("n1", NewNode(TypeHardBreak, map[string]any{"x": 1}))),
			[]string{`n1: a hard_break has an unknown attr "x"`}},
		{"title_link with an empty href", NewNode(TypeDoc, nil, p("n1", NewNode(TypeTitleLink, map[string]any{"href": ""}))),
			[]string{"n1: a title_link's href can't be empty"}},
		{"title_link href a number", NewNode(TypeDoc, nil, p("n1", NewNode(TypeTitleLink, map[string]any{"href": 3}))),
			[]string{"n1: a title_link's href must be a string, not 3"}},
		{"image title a number", NewNode(TypeDoc, nil, NewNode(TypeImage, map[string]any{"id": "n1", "src": "a.png", "title": 3})),
			[]string{"n1: an image's title must be a string or null, not 3"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, pr := range Validate(tt.doc) {
				if pr.Code != "schema" || pr.Level != "error" {
					t.Errorf("problem %+v: want code schema, level error", pr)
				}
				got = append(got, pr.Message)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("messages:\n got %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestValidateSurvivesJSON(t *testing.T) {
	b, err := json.Marshal(fullDoc())
	if err != nil {
		t.Fatal(err)
	}
	var back Node
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if got := Validate(&back); len(got) != 0 {
		t.Fatalf("a tree decoded from JSON: %v", got)
	}
}
