package tree

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"
)

// Change is one line of a request's change list (books-edits.md, "The change list").
type Change struct {
	Page string `json:"page"`
	Node string `json:"node,omitempty"`
	Kind string `json:"kind"` // added | removed | changed | moved | new-page | removed-page | renamed-page | front | nav (phase 4; Page "")
	Line string `json:"line"` // one line, e.g. `added row "Blocked" to the table under Statuses`
}

// Change kinds.
const (
	ChangeKindAdded       = "added"
	ChangeKindRemoved     = "removed"
	ChangeKindChanged     = "changed"
	ChangeKindMoved       = "moved"
	ChangeKindNewPage     = "new-page"
	ChangeKindRemovedPage = "removed-page"
	ChangeKindRenamedPage = "renamed-page"
	ChangeKindFront       = "front"
)

// maxQuote is the longest quote, in runes.
const maxQuote = 40

// Changes summarises edits against base as one line per node, page or front
// field (books-edits.md, "The change list"). Edits on one node are one line
// (added, then removed, then moved, then changed); edits on or under a node an
// insert adds fold into that insert's line; every edit on a page an add-page
// adds folds into its new-page line. Lines come in the order of each group's
// first edit. Changes never changes base or edits, and an edit that doesn't
// apply still gets a line, written from its own data.
func Changes(base Pages, edits []Edit) []Change {
	goal, _ := Apply(base, edits)
	addedPages, removedPages := map[string]bool{}, map[string]bool{}
	for _, e := range edits {
		switch e.Op {
		case OpAddPage:
			addedPages[e.Page] = true
		case OpRemovePage:
			removedPages[e.Page] = true
		}
	}
	// insTop maps every id an insert adds to the id of the top node of its line.
	insTop := map[string]string{}
	for _, e := range edits {
		if e.Op != OpInsert || e.Content == nil {
			continue
		}
		top := e.Content.ID()
		if t, ok := insTop[e.Parent]; ok {
			top = t
		}
		for _, id := range blockIDs(e.Content) {
			insTop[id] = top
		}
	}

	var groups []*changeGroup
	byKey := map[string]*changeGroup{}
	add := func(key string, g changeGroup, e Edit) {
		cg := byKey[key]
		if cg == nil {
			g.key = key
			cg = &g
			byKey[key] = cg
			groups = append(groups, cg)
		}
		cg.edits = append(cg.edits, e)
	}
	for _, e := range edits {
		switch {
		case e.Op == OpAddFile:
		case e.Op == OpAddPage || addedPages[e.Page]:
			add("page:"+e.Page, changeGroup{page: e.Page, kind: ChangeKindNewPage}, e)
		case removedPages[e.Page]:
			add("rmpage:"+e.Page, changeGroup{page: e.Page, kind: ChangeKindRemovedPage}, e)
		case e.Op == OpMovePage:
			add("rename:"+e.Page, changeGroup{page: e.Page, kind: ChangeKindRenamedPage}, e)
		case e.Op == OpFront:
			add("front:"+e.Page+":"+e.Field, changeGroup{page: e.Page, kind: ChangeKindFront}, e)
		case e.Op == OpInsert || e.Op == OpDelete || e.Op == OpMove || e.Op == OpText || e.Op == OpAttrs:
			id := groupNode(base, goal, insTop, e)
			add("node:"+id, changeGroup{page: e.Page, node: id}, e)
		}
	}

	out := make([]Change, 0, len(groups))
	for _, g := range groups {
		out = append(out, g.change(base, goal))
	}
	return out
}

// changeGroup is the edits that make one line.
type changeGroup struct {
	key   string
	page  string
	node  string // node lines: the id the line is about
	kind  string // page and front lines; node lines work theirs out
	edits []Edit
}

// groupNode is the id of the node e's line is about: an insert's top node, a
// node under one an insert adds, or the edited node; a paragraph that is the
// first child of an item or description stands for that parent when its text
// or attributes change.
func groupNode(base, goal Pages, insTop map[string]string, e Edit) string {
	id := e.Node
	if e.Op == OpInsert && e.Content != nil {
		id = e.Content.ID()
	}
	if top, ok := insTop[id]; ok {
		return top
	}
	if e.Op == OpInsert || e.Op == OpMove {
		if top, ok := insTop[e.Parent]; ok {
			return top
		}
	}
	if e.Op == OpText || e.Op == OpAttrs {
		if f := find(goal, base, e.Page, id); f.node != nil && f.node.Type == TypeParagraph && f.index == 0 &&
			(f.parent.Type == TypeListItem || f.parent.Type == TypeDefinitionDescription) {
			return f.parent.ID()
		}
	}
	return id
}

// found is where find saw a node.
type found struct {
	node, parent *Node
	index        int
	ancestors    []*Node // the doc down to parent
	under        string  // text of the nearest heading before node ("" when none or the page title)
	page         *Page
}

// find looks for node id in the pages of first, then second, trying page
// pageID of each before the others.
func find(first, second Pages, pageID, id string) found {
	for _, ps := range []Pages{first, second} {
		pids := append([]string{pageID}, sortedPageIDs(ps)...)
		for _, pid := range pids {
			if p := ps[pid]; p != nil {
				if f, ok := findIn(p, id); ok {
					return f
				}
			}
		}
	}
	return found{}
}

// findIn locates node id in p, noting the heading it sits under.
func findIn(p *Page, id string) (found, bool) {
	if p == nil || p.Doc == nil || id == "" {
		return found{}, false
	}
	var last, h1 *Node // nearest heading so far; the page's first level-1 heading
	var path []*Node
	var res found
	var walk func(par *Node) bool
	walk = func(par *Node) bool {
		path = append(path, par)
		defer func() { path = path[:len(path)-1] }()
		for i, c := range par.Content {
			if c.ID() == id {
				res = found{node: c, parent: par, index: i, ancestors: slices.Clone(path), page: p}
				if last != nil && last != h1 {
					res.under = PlainText(last)
				}
				return true
			}
			if c.Type == TypeHeading {
				last = c
				if h1 == nil && c.AttrInt("level") == 1 {
					h1 = c
				}
			}
			if walk(c) {
				return true
			}
		}
		return false
	}
	if !walk(p.Doc) {
		return found{}, false
	}
	return res, true
}

// change writes the group's line.
func (g *changeGroup) change(base, goal Pages) Change {
	switch g.kind {
	case ChangeKindNewPage:
		line := "added a page"
		if t := g.newPageTitle(goal); t != "" {
			line = "new page " + t
		}
		return Change{Page: g.page, Kind: g.kind, Line: line}
	case ChangeKindRemovedPage:
		title := g.page
		if p := base[g.page]; p != nil {
			title = pageName(p.Title, p.Book, p.Path, g.page)
		}
		return Change{Page: g.page, Kind: g.kind, Line: "removed page " + title}
	case ChangeKindRenamedPage:
		e := g.edits[len(g.edits)-1]
		book := e.Book
		if p := base[g.page]; book == "" && p != nil {
			book = p.Book
		}
		path := e.Path
		if book != "" {
			path = book + "/" + path
		}
		return Change{Page: g.page, Kind: g.kind, Line: "moved page to " + path}
	case ChangeKindFront:
		e := g.edits[len(g.edits)-1]
		if e.Value == nil {
			return Change{Page: g.page, Kind: g.kind, Line: "removed " + e.Field}
		}
		first, _, _ := strings.Cut(strings.TrimSpace(*e.Value), "\n")
		if first = cutQuote(first); first == "" {
			first = "an empty value"
		}
		return Change{Page: g.page, Kind: g.kind, Line: "set " + e.Field + " to " + first}
	}
	return g.nodeChange(base, goal)
}

// newPageTitle is the title of the page an add-page adds, after its edits;
// for a page with no title, or an add-page that doesn't apply, its path,
// else its id, else "".
func (g *changeGroup) newPageTitle(goal Pages) string {
	if p := goal[g.page]; p != nil {
		return pageName(p.Title, p.Book, p.Path, g.page)
	}
	for _, e := range g.edits {
		if e.Op == OpAddPage {
			return pageName(titleOf(e.Content), e.Book, e.Path, g.page)
		}
	}
	return g.page
}

// pageName is title, else book/path (or path), else the page's id.
func pageName(title, book, path, id string) string {
	switch {
	case title != "":
		return title
	case path != "" && book != "":
		return book + "/" + path
	case path != "":
		return path
	}
	return id
}

// nodeChange writes the line of a node group.
func (g *changeGroup) nodeChange(base, goal Pages) Change {
	var ins, del, mv, text *Edit
	attrs := map[string]any{}
	for i := range g.edits {
		e := &g.edits[i]
		switch e.Op {
		case OpInsert:
			if ins == nil || (e.Content != nil && e.Content.ID() == g.node) {
				ins = e
			}
		case OpDelete:
			if del == nil {
				del = e
			}
		case OpMove:
			if mv == nil {
				mv = e
			}
		case OpText:
			if text == nil {
				text = e
			}
		case OpAttrs:
			for k, v := range e.Attrs {
				attrs[k] = v
			}
		}
	}
	var kind, verb string
	var prim *Edit
	switch {
	case ins != nil:
		kind, verb, prim = ChangeKindAdded, "added", ins
	case del != nil:
		kind, verb, prim = ChangeKindRemoved, "removed", del
	case mv != nil:
		kind, verb, prim = ChangeKindMoved, "moved", mv
	case text != nil:
		kind, verb, prim = ChangeKindChanged, "reworded", text
	default:
		kind, verb, prim = ChangeKindChanged, "changed", &g.edits[0]
	}
	c := Change{Page: prim.Page, Node: g.node, Kind: kind}

	// Where the node is: the goal, or the base for a removed node.
	first, second := goal, base
	if kind == ChangeKindRemoved {
		first, second = base, goal
	}
	f := find(first, second, prim.Page, g.node)
	n := f.node
	if n == nil && ins != nil {
		n = ins.Content
	}
	var noun string
	switch {
	case n != nil:
		noun = nounOf(n.Type)
	case prim.Op == OpText:
		noun = "paragraph"
	default:
		noun = "block"
	}
	if kind == ChangeKindChanged && prim.Op == OpText && slices.Contains([]string{"code block", "diagram", "HTML block"}, noun) {
		verb = "changed"
	}

	// Shape.
	quote := ""
	textOnly := kind == ChangeKindChanged && text != nil
	if n != nil && !(textOnly && slices.Contains([]string{"paragraph", "description"}, noun)) &&
		!slices.Contains([]string{"code block", "diagram", "HTML block"}, noun) {
		quote = quoteOf(n)
	}
	var b strings.Builder
	b.WriteString(verb + " ")
	if quote != "" {
		fmt.Fprintf(&b, "%s \"%s\"", noun, quote)
	} else {
		b.WriteString(aOrAn(noun) + " " + noun)
	}

	// Container.
	if cont, ok := containerOf(noun); ok && f.node != nil {
		for i := len(f.ancestors) - 1; i >= 0; i-- {
			if kindOfContainer(f.ancestors[i].Type) == cont {
				prep := "in"
				switch kind {
				case ChangeKindAdded:
					prep = "to"
				case ChangeKindRemoved:
					prep = "from"
				}
				fmt.Fprintf(&b, " %s the %s", prep, cont)
				break
			}
		}
	}

	// Under, or the page a move goes to.
	toPage := ""
	if kind == ChangeKindMoved {
		if src, ok := findNode(base, g.node); ok && src != prim.Page {
			if p := goal[prim.Page]; p != nil {
				toPage = p.Title
			}
		}
	}
	switch {
	case toPage != "":
		b.WriteString(" to " + toPage)
	case f.under != "" && noun != "heading":
		b.WriteString(" under " + f.under)
	}

	// Attrs suffix.
	if kind == ChangeKindChanged && text == nil && len(attrs) > 0 {
		b.WriteString(attrsSuffix(noun, attrs))
	}
	c.Line = b.String()
	return c
}

// attrsSuffix is " to level N" for a heading's level and ": key value, ..." otherwise.
func attrsSuffix(noun string, attrs map[string]any) string {
	if noun == "heading" && len(attrs) == 1 {
		if v, ok := attrs["level"]; ok {
			return fmt.Sprintf(" to level %v", v)
		}
	}
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		v := "none"
		switch a := attrs[k].(type) {
		case nil:
		case map[string]any, []any:
			j, _ := json.Marshal(a) // attrs are JSON values; a map's keys sort
			v = cutQuote(string(j))
		default:
			v = cutQuote(fmt.Sprint(a))
		}
		parts[i] = k + " " + v
	}
	return ": " + strings.Join(parts, ", ")
}

// nounOf is the word for a node type in a change line.
func nounOf(typ string) string {
	switch typ {
	case TypeHeading:
		return "heading"
	case TypeParagraph:
		return "paragraph"
	case TypeBulletList, TypeOrderedList:
		return "list"
	case TypeListItem:
		return "item"
	case TypeTable:
		return "table"
	case TypeTableRow:
		return "row"
	case TypeTableCell, TypeTableHeader:
		return "cell"
	case TypeCodeBlock:
		return "code block"
	case TypeDiagram:
		return "diagram"
	case TypeImage:
		return "image"
	case TypeNote:
		return "note"
	case TypeInternal:
		return "team-only block"
	case TypeBlockquote:
		return "quote"
	case TypeDefinitionList:
		return "definition list"
	case TypeDefinitionTerm:
		return "term"
	case TypeDefinitionDescription:
		return "description"
	case TypeHorizontalRule:
		return "rule"
	case TypeHTMLBlock:
		return "HTML block"
	case TypeFootnoteDefinition:
		return "footnote"
	case "":
		return "block"
	}
	return strings.ReplaceAll(typ, "_", " ")
}

// aOrAn is "a" or "an" for noun.
func aOrAn(noun string) string {
	if noun == "" {
		return "a"
	}
	if strings.HasPrefix(noun, "HTML") || strings.ContainsRune("aeiou", rune(noun[0])) {
		return "an"
	}
	return "a"
}

// containerOf is the kind of container a noun sits in, for nouns that name a part.
func containerOf(noun string) (string, bool) {
	switch noun {
	case "row", "cell":
		return "table", true
	case "item":
		return "list", true
	case "term", "description":
		return "definition list", true
	}
	return "", false
}

// kindOfContainer is the container kind a node type is, or "".
func kindOfContainer(typ string) string {
	switch typ {
	case TypeTable:
		return "table"
	case TypeBulletList, TypeOrderedList:
		return "list"
	case TypeDefinitionList:
		return "definition list"
	}
	return ""
}

// quoteOf is the quote for n: its first non-empty textblock's text (an
// image's alt), cut short.
func quoteOf(n *Node) string {
	var first func(*Node) string
	first = func(n *Node) string {
		if n == nil {
			return ""
		}
		if n.Type == TypeImage || textblock(n) {
			return strings.Join(strings.FieldsFunc(PlainText(n), unicode.IsSpace), " ")
		}
		for _, c := range n.Content {
			if s := first(c); s != "" {
				return s
			}
		}
		return ""
	}
	return cutQuote(first(n))
}

// cutQuote cuts s to at most maxQuote runes at the last space and adds "…".
func cutQuote(s string) string {
	s = strings.Join(strings.FieldsFunc(s, unicode.IsSpace), " ")
	r := []rune(s)
	if len(r) <= maxQuote {
		return s
	}
	cut := maxQuote
	for i := maxQuote; i > 0; i-- {
		if r[i] == ' ' {
			cut = i
			break
		}
	}
	return strings.TrimRight(string(r[:cut]), " ") + "…"
}
