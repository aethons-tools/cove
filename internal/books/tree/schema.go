package tree

import (
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
)

// Node types: Type plus the type name in CamelCase (books-tree.md, "The schema").
const (
	TypeDoc                   = "doc"
	TypeHeading               = "heading"
	TypeParagraph             = "paragraph"
	TypeBlockquote            = "blockquote"
	TypeBulletList            = "bullet_list"
	TypeOrderedList           = "ordered_list"
	TypeListItem              = "list_item"
	TypeTable                 = "table"
	TypeTableRow              = "table_row"
	TypeTableHeader           = "table_header"
	TypeTableCell             = "table_cell"
	TypeCodeBlock             = "code_block"
	TypeDiagram               = "diagram"
	TypeImage                 = "image"
	TypeNote                  = "note"
	TypeInternal              = "internal"
	TypeDefinitionList        = "definition_list"
	TypeDefinitionTerm        = "definition_term"
	TypeDefinitionDescription = "definition_description"
	TypeHorizontalRule        = "horizontal_rule"
	TypeHTMLBlock             = "html_block"
	TypeFootnoteDefinition    = "footnote_definition"
	TypeText                  = "text"
	TypeHardBreak             = "hard_break"
	TypeFootnoteRef           = "footnote_ref"
	TypeInlineHTML            = "inline_html"
	TypeTitleLink             = "title_link"
)

// Mark types: Mark plus the mark name in CamelCase (books-tree.md, "The schema").
const (
	MarkInternalPhrase = "internal_phrase"
	MarkDirective      = "directive"
	MarkStrong         = "strong"
	MarkEm             = "em"
	MarkStrike         = "strike"
	MarkLink           = "link"
	MarkCode           = "code"
)

// markRank is the nesting order of marks, outermost first.
var markRank = map[string]int{
	MarkInternalPhrase: 0, MarkDirective: 1, MarkStrong: 2, MarkEm: 3,
	MarkStrike: 4, MarkLink: 5, MarkCode: 6,
}

// spec describes one node type (books-tree.md, "The schema").
type spec struct {
	kids     []string            // the child types the content expression allows
	min      int                 // the fewest children (1 for "+")
	shape    func([]string) bool // extra order rules over the child types; nil for none
	attrs    map[string]any      // every attr but id, with its default; a nil default allows null
	required []string            // attrs that must be present with a non-nil value
	noID     bool                // has no id attr (doc and the inline nodes)
	contents string              // the content expression, for messages
}

var blockTypes = []string{
	TypeHeading, TypeParagraph, TypeBlockquote, TypeBulletList, TypeOrderedList,
	TypeTable, TypeCodeBlock, TypeDiagram, TypeImage, TypeNote, TypeInternal,
	TypeDefinitionList, TypeHorizontalRule, TypeHTMLBlock, TypeFootnoteDefinition,
}

var inlineTypes = []string{TypeText, TypeHardBreak, TypeFootnoteRef, TypeInlineHTML, TypeTitleLink}

// rowShape is table_header* | table_cell*: one kind throughout.
func rowShape(kids []string) bool {
	for _, k := range kids {
		if k != kids[0] {
			return false
		}
	}
	return true
}

// definitionShape is (definition_term+ definition_description+)+.
func definitionShape(kids []string) bool {
	return len(kids) > 0 && kids[0] == TypeDefinitionTerm && kids[len(kids)-1] == TypeDefinitionDescription
}

var schema = map[string]spec{
	TypeDoc:        {kids: blockTypes, noID: true, contents: "block*"},
	TypeHeading:    {kids: inlineTypes, attrs: map[string]any{"level": 1}, contents: "inline*"},
	TypeParagraph:  {kids: inlineTypes, contents: "inline*"},
	TypeBlockquote: {kids: blockTypes, min: 1, contents: "block+"},
	TypeBulletList: {kids: []string{TypeListItem}, min: 1, attrs: map[string]any{"tight": true}, contents: "list_item+"},
	TypeOrderedList: {kids: []string{TypeListItem}, min: 1,
		attrs: map[string]any{"start": 1, "tight": true}, contents: "list_item+"},
	TypeListItem:    {kids: blockTypes, attrs: map[string]any{"checked": nil}, contents: "block*"},
	TypeTable:       {kids: []string{TypeTableRow}, min: 1, contents: "table_row+"},
	TypeTableRow:    {kids: []string{TypeTableHeader, TypeTableCell}, shape: rowShape, contents: "table_header* | table_cell*"},
	TypeTableHeader: {kids: inlineTypes, attrs: map[string]any{"align": nil}, contents: "inline*"},
	TypeTableCell:   {kids: inlineTypes, attrs: map[string]any{"align": nil}, contents: "inline*"},
	TypeCodeBlock:   {kids: []string{TypeText}, attrs: map[string]any{"language": ""}, contents: "text*"},
	TypeDiagram:     {kids: []string{TypeText}, attrs: map[string]any{"alt": ""}, contents: "text*"},
	TypeImage: {contents: "nothing",
		attrs: map[string]any{"src": "", "alt": nil, "title": nil}, required: []string{"src"}},
	TypeNote:                  {kids: blockTypes, min: 1, contents: "block+"},
	TypeInternal:              {kids: blockTypes, min: 1, contents: "block+"},
	TypeDefinitionList:        {kids: []string{TypeDefinitionTerm, TypeDefinitionDescription}, min: 1, shape: definitionShape, contents: "(definition_term+ definition_description+)+"},
	TypeDefinitionTerm:        {kids: inlineTypes, contents: "inline*"},
	TypeDefinitionDescription: {kids: blockTypes, min: 1, contents: "block+"},
	TypeHorizontalRule:        {contents: "nothing"},
	TypeHTMLBlock:             {attrs: map[string]any{"raw": ""}, contents: "nothing"},
	TypeFootnoteDefinition: {kids: blockTypes, min: 1,
		attrs: map[string]any{"label": ""}, required: []string{"label"}, contents: "block+"},
	TypeText:        {noID: true, contents: "nothing"},
	TypeHardBreak:   {noID: true, contents: "nothing"},
	TypeFootnoteRef: {noID: true, attrs: map[string]any{"label": ""}, required: []string{"label"}, contents: "nothing"},
	TypeInlineHTML:  {noID: true, attrs: map[string]any{"raw": ""}, contents: "nothing"},
	TypeTitleLink: {noID: true, contents: "nothing",
		attrs: map[string]any{"href": "", "title": nil, "fragment": nil}, required: []string{"href"}},
}

// NewNode returns a node of type typ with every default attr filled in and
// attrs laid over them. It allocates no id (books-tree.md, "The schema").
func NewNode(typ string, attrs map[string]any, content ...*Node) *Node {
	n := &Node{Type: typ, Content: content}
	if s, ok := schema[typ]; ok {
		for k, v := range s.attrs {
			if n.Attrs == nil {
				n.Attrs = map[string]any{}
			}
			n.Attrs[k] = v
		}
	}
	for k, v := range attrs {
		if n.Attrs == nil {
			n.Attrs = map[string]any{}
		}
		n.Attrs[k] = v
	}
	return n
}

// Text returns a text node whose marks are sorted by rank.
func Text(s string, marks ...Mark) *Node {
	n := &Node{Type: TypeText, Text: s}
	if len(marks) > 0 {
		n.Marks = slices.Clone(marks)
		SortMarks(n.Marks)
	}
	return n
}

// SortMarks sorts marks into nesting order, outermost first. Unknown marks go last.
func SortMarks(marks []Mark) {
	rank := func(m Mark) int {
		if r, ok := markRank[m.Type]; ok {
			return r
		}
		return len(markRank)
	}
	slices.SortStableFunc(marks, func(a, b Mark) int { return rank(a) - rank(b) })
}

var idPattern = regexp.MustCompile(`^` + IDPattern + `$`)

var alignments = []any{nil, "left", "center", "right"}

// Validate reports every way doc breaks the schema (books-tree.md, "The schema").
func Validate(doc *Node) []Problem {
	v := &validator{seen: map[string]bool{}}
	if doc == nil || doc.Type != TypeDoc {
		v.add("", "the root must be a doc")
		return v.out
	}
	v.node(doc, "")
	return v.out
}

type validator struct {
	seen map[string]bool
	out  []Problem
}

func (v *validator) add(id, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if id != "" {
		msg = id + ": " + msg
	}
	v.out = append(v.out, Problem{Level: "error", Code: "schema", Node: id, Message: msg})
}

func article(typ string) string {
	if strings.ContainsRune("aeiou", rune(typ[0])) {
		return "an " + typ
	}
	return "a " + typ
}

// node checks n and its subtree; near is the id of the closest ancestor with one.
func (v *validator) node(n *Node, near string) {
	if n == nil {
		v.add(near, "a content entry is nil")
		return
	}
	s, ok := schema[n.Type]
	if !ok {
		v.add(near, "unknown node type %q", n.Type)
		return
	}
	at := near
	switch id := n.ID(); {
	case s.noID:
		if n.Attr("id") != nil {
			v.add(near, "%s can't have an id", article(n.Type))
		}
	case id == "":
		v.add(near, "%s has no id", article(n.Type))
	case !idPattern.MatchString(id):
		at = id
		v.add(at, "the id %q doesn't match n[0-9a-z]+", id)
	case v.seen[id]:
		at = id
		v.add(at, "the id is used twice")
	default:
		v.seen[id] = true
		at = id
	}
	v.attrs(n, s, at)
	if n.Type == TypeText {
		v.text(n, at)
	} else if n.Text != "" || len(n.Marks) > 0 {
		v.add(at, "%s can't hold text or marks", article(n.Type))
	}
	v.content(n, s, at)
	for _, c := range n.Content {
		v.node(c, at)
	}
}

// content checks n's children against its content expression.
func (v *validator) content(n *Node, s spec, at string) {
	bad := false
	kinds := make([]string, len(n.Content))
	for i, c := range n.Content {
		if c == nil {
			continue // reported when the child is visited
		}
		kinds[i] = c.Type
		if _, known := schema[c.Type]; !known {
			continue // reported as an unknown type when visited
		}
		if !slices.Contains(s.kids, c.Type) {
			v.add(at, "%s can't be in %s", article(c.Type), article(n.Type))
			bad = true
		} else if (n.Type == TypeCodeBlock || n.Type == TypeDiagram) && len(c.Marks) > 0 {
			v.add(at, "text in %s can't have marks", article(n.Type))
		}
	}
	if bad {
		return
	}
	if len(kinds) < s.min || (s.shape != nil && !s.shape(kinds)) {
		v.add(at, "the content of %s must be %s, not [%s]", article(n.Type), s.contents, strings.Join(kinds, " "))
	}
}

// attrKinds is the type of each attr's non-null values: "int", "bool" or
// "string". align has its own check.
var attrKinds = map[string]string{
	"level": "int", "start": "int", "tight": "bool", "checked": "bool",
	"language": "string", "alt": "string", "src": "string", "title": "string",
	"raw": "string", "label": "string", "href": "string", "fragment": "string",
}

var kindNames = map[string]string{"int": "an integer", "bool": "true or false", "string": "a string"}

// hasKind reports whether val is of kind; an int may come as int, int64 or
// a whole float64 (what JSON decoding produces).
func hasKind(val any, kind string) bool {
	switch x := val.(type) {
	case int, int64:
		return kind == "int"
	case float64:
		return kind == "int" && x == math.Trunc(x)
	case bool:
		return kind == "bool"
	case string:
		return kind == "string"
	}
	return false
}

func (v *validator) attrs(n *Node, s spec, at string) {
	for _, k := range s.required {
		if n.Attr(k) == nil {
			v.add(at, "%s needs the attr %q", article(n.Type), k)
		}
	}
	typed := map[string]bool{} // attrs whose value has the right type
	for _, k := range slices.Sorted(maps.Keys(n.Attrs)) {
		def, known := s.attrs[k]
		if k == "id" {
			continue // checked with the id
		}
		if !known {
			v.add(at, "%s has an unknown attr %q", article(n.Type), k)
			continue
		}
		kind, val := attrKinds[k], n.Attrs[k]
		if kind == "" || (val == nil && (def == nil || slices.Contains(s.required, k))) {
			continue
		}
		if !hasKind(val, kind) {
			want := kindNames[kind]
			if def == nil {
				want += " or null"
			}
			v.add(at, "%s's %s must be %s, not %#v", article(n.Type), k, want, val)
			continue
		}
		typed[k] = true
	}
	switch n.Type {
	case TypeHeading:
		if _, set := n.Attrs["level"]; typed["level"] || !set {
			if l := n.AttrInt("level"); l < 1 || l > 6 {
				v.add(at, "a heading's level must be 1 to 6, not %v", n.Attr("level"))
			}
		}
	case TypeOrderedList:
		if n.AttrInt("start") < 0 {
			v.add(at, "an ordered_list's start can't be negative")
		}
	case TypeTitleLink:
		if typed["href"] && n.AttrString("href") == "" {
			v.add(at, "a title_link's href can't be empty")
		}
	case TypeDiagram:
		for _, msg := range altProblems(n.AttrString("alt")) {
			v.add(at, "%s", msg)
		}
	case TypeTableHeader, TypeTableCell:
		if !slices.Contains(alignments, n.Attr("align")) {
			v.add(at, "align must be left, center, right or null, not %v", n.Attr("align"))
		}
	}
}

func (v *validator) text(n *Node, at string) {
	if n.Text == "" {
		v.add(at, "a text node is empty")
	}
	if len(n.Content) > 0 {
		v.add(at, "a text node can't have content")
	}
	for i, m := range n.Marks {
		r, ok := markRank[m.Type]
		if !ok {
			v.add(at, "unknown mark type %q", m.Type)
			continue
		}
		if i > 0 {
			if pr, ok := markRank[n.Marks[i-1].Type]; ok && pr >= r {
				v.add(at, "the mark %s is out of order or repeated", m.Type)
			}
		}
		switch m.Type {
		case MarkLink:
			if s, _ := m.Attrs["href"].(string); s == "" {
				v.add(at, "a link mark needs an href")
			}
		case MarkDirective:
			if s, _ := m.Attrs["name"].(string); s == "" {
				v.add(at, "a directive mark needs a name")
			}
		}
	}
}

// altProblems says why ToMarkdown can't write alt as a diagram's alt, if it
// can't. Validate and FromMarkdown both use it.
func altProblems(alt string) []string {
	var out []string
	if strings.Contains(alt, `"`) && strings.Contains(alt, "'") {
		out = append(out, `a diagram's alt can't hold both " and ', the Books view reads it from alt="…" or alt='…'`)
	}
	if strings.TrimSpace(alt) != alt {
		out = append(out, "a diagram's alt can't start or end with white space, the Books view trims it")
	}
	if strings.ContainsAny(alt, "\n\r") {
		out = append(out, "a diagram's alt can't hold a line break, it is written in the fence's info line")
	}
	return out
}
