package tree

// frommd.go: FromMarkdown maps anchors.ParseSyntax's view of a page to the
// node tree (books-tree.md, "The schema" and "The Markdown form").

import (
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"github.com/aethons-tools/cove/internal/books/anchors"
)

// FromMarkdown converts a page's Markdown to a Page (books-tree.md, "The
// Markdown form"). The page takes its id first, then its blocks take theirs in
// document pre-order. Label is left empty. A construct the schema can't hold
// becomes an html_block holding its source, with an unsupported-markdown
// error. With links non-nil, relative links are resolved as ResolveLinks does;
// with nil, they stay as written.
func FromMarkdown(book, path, src string, ids IDs, links LinkResolver) (*Page, []Problem) {
	src = strings.TrimPrefix(src, "\uFEFF")
	src = strings.ReplaceAll(src, "\r\n", "\n")
	syn := anchors.ParseSyntax(src)
	c := &converter{book: book, path: path, src: src, ids: ids, used: map[string]bool{}}
	p := &Page{ID: "p" + ids.Next()[1:], Book: book, Path: path}
	c.page = p
	for _, f := range syn.Front {
		p.Front = append(p.Front, Field{Key: f.Name, Value: f.Value})
	}
	p.Doc = &Node{Type: TypeDoc, Content: c.blocks(syn.Blocks)}
	for i := 0; i < syn.Defs; i++ {
		c.problem(nil, "info", "link-definition", "a link reference definition was inlined into its links and dropped")
	}
	for _, n := range p.Doc.Content {
		if n.Type == TypeHeading && n.AttrInt("level") == 1 {
			p.Title = strings.TrimSpace(HeadingText(n))
			break
		}
	}
	c.assign(p.Doc, true)
	for _, d := range c.pending {
		if d.node != nil {
			d.p.Node = d.node.ID()
		}
		c.problems = append(c.problems, d.p)
	}
	if links != nil {
		c.problems = append(c.problems, ResolveLinks(p, links)...)
	}
	return p, c.problems
}

type pendingProblem struct {
	node *Node
	p    Problem
}

type converter struct {
	book, path, src string
	ids             IDs
	page            *Page
	used            map[string]bool
	pending         []pendingProblem
	problems        []Problem
}

// problem records a problem on n; its node id is filled in once ids are assigned.
func (c *converter) problem(n *Node, level, code, format string, args ...any) {
	c.pending = append(c.pending, pendingProblem{n, Problem{Level: level, Code: code, Page: c.page.ID, Message: fmt.Sprintf(format, args...)}})
}

// assign gives every node that needs an id one, in document pre-order.
func (c *converter) assign(n *Node, root bool) {
	if s, ok := schema[n.Type]; ok && !s.noID && !root && n.ID() == "" {
		id := c.ids.Next()
		for c.used[id] {
			id = c.ids.Next()
		}
		c.used[id] = true
		if n.Attrs == nil {
			n.Attrs = map[string]any{}
		}
		n.Attrs["id"] = id
	}
	for _, k := range n.Content {
		c.assign(k, false)
	}
}

func (c *converter) blocks(in []*anchors.Block) []*Node {
	var out []*Node
	for _, b := range in {
		out = append(out, c.block(b))
	}
	return out
}

// raw is a block's source.
func (c *converter) raw(b *anchors.Block) string { return c.src[b.Start:b.End] }

// unsupported makes b an html_block holding its source.
func (c *converter) unsupported(b *anchors.Block, why string) *Node {
	n := NewNode(TypeHTMLBlock, map[string]any{"raw": c.raw(b)})
	c.problem(n, "error", "unsupported-markdown", "%s", why)
	return n
}

// withBody gives a container that needs one block an empty paragraph.
func withBody(n *Node) *Node {
	if len(n.Content) == 0 {
		n.Content = []*Node{NewNode(TypeParagraph, nil)}
	}
	return n
}

var infoAlt = regexp.MustCompile(`\balt="([^"]*)"`)

func (c *converter) block(b *anchors.Block) *Node {
	switch b.Kind {
	case "heading":
		content, ok := c.inlines(b.Inlines)
		if !ok {
			return c.unsupported(b, "a heading can only hold text, links and the like, not an image")
		}
		return NewNode(TypeHeading, map[string]any{"level": b.Level}, content...)
	case "paragraph":
		if n, ok := c.image(b); ok {
			return n
		}
		content, ok := c.inlines(b.Inlines)
		if !ok {
			return c.unsupported(b, "an image mixed with other inline content, or a directive with attributes and no label, isn't supported")
		}
		return NewNode(TypeParagraph, nil, content...)
	case "blockquote":
		return withBody(NewNode(TypeBlockquote, nil, c.blocks(b.Children)...))
	case "list":
		typ, attrs := TypeBulletList, map[string]any{"tight": b.Tight}
		if b.Ordered {
			typ, attrs = TypeOrderedList, map[string]any{"tight": b.Tight, "start": b.ListStart}
		}
		return NewNode(typ, attrs, c.blocks(b.Children)...)
	case "listItem":
		var checked any
		if b.Checked != nil {
			checked = *b.Checked
		}
		return NewNode(TypeListItem, map[string]any{"checked": checked}, c.blocks(b.Children)...)
	case "table":
		return c.table(b)
	case "code":
		return c.code(b)
	case "html":
		return NewNode(TypeHTMLBlock, map[string]any{"raw": b.Text})
	case "thematicBreak":
		return NewNode(TypeHorizontalRule, nil)
	case "defList":
		return c.defList(b)
	case "footnoteDefinition":
		content, ok := c.inlines(b.Inlines)
		if !ok {
			return c.unsupported(b, "a footnote can only hold text, not an image")
		}
		return NewNode(TypeFootnoteDefinition, map[string]any{"label": b.Label}, NewNode(TypeParagraph, nil, content...))
	case "containerDirective":
		return c.container(b)
	case "leafDirective":
		return c.unsupported(b, "a leaf directive isn't supported")
	}
	return c.unsupported(b, fmt.Sprintf("a %s isn't supported here", b.Kind))
}

func (c *converter) container(b *anchors.Block) *Node {
	typ := ""
	switch b.Name {
	case "note":
		typ = TypeNote
	case "internal":
		typ = TypeInternal
	default:
		return c.unsupported(b, fmt.Sprintf("the container directive %q isn't supported", b.Name))
	}
	if b.HasLabel {
		return c.unsupported(b, "a container directive with a label isn't supported")
	}
	id := ""
	for k, v := range b.Attrs {
		if k != "id" || !idPattern.MatchString(v) {
			return c.unsupported(b, "a container directive can only have an id attribute of the form n12")
		}
		id = v
	}
	n := withBody(NewNode(typ, nil, c.blocks(b.Children)...))
	if id != "" {
		if c.used[id] {
			c.problem(n, "error", "duplicate-id", "the id %s is already used on this page", id)
		} else {
			c.used[id] = true
			n.Attrs = map[string]any{"id": id}
		}
	}
	return n
}

func (c *converter) defList(b *anchors.Block) *Node {
	var kids []*Node
	var kinds []string
	for _, k := range b.Children {
		switch k.Kind {
		case "defListTerm":
			content, ok := c.inlines(k.Inlines)
			if !ok {
				return c.unsupported(b, "a definition term can only hold text, not an image")
			}
			kids = append(kids, NewNode(TypeDefinitionTerm, nil, content...))
			kinds = append(kinds, TypeDefinitionTerm)
		case "defListDescription":
			kids = append(kids, withBody(NewNode(TypeDefinitionDescription, nil, c.blocks(k.Children)...)))
			kinds = append(kinds, TypeDefinitionDescription)
		default:
			return c.unsupported(b, fmt.Sprintf("a %s as a definition term isn't supported", k.Kind))
		}
	}
	if !definitionShape(kinds) {
		return c.unsupported(b, "a definition list must start with a term and end with a description")
	}
	return NewNode(TypeDefinitionList, nil, kids...)
}

var scheme = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

// image reads a paragraph that holds only one image. ok is false for any other paragraph.
func (c *converter) image(b *anchors.Block) (*Node, bool) {
	if len(b.Inlines) != 1 || b.Inlines[0].Kind != "image" {
		return nil, false
	}
	im := b.Inlines[0]
	src := im.URL
	if !scheme.MatchString(src) && !strings.HasPrefix(src, "/") && !strings.HasPrefix(src, "#") && src != "" {
		target, ok := anchors.ResolveLink(c.book+"/"+c.path, src)
		rest, in := strings.CutPrefix(target, c.book+"/")
		if !ok || !in {
			return c.unsupported(b, fmt.Sprintf("the image %q leaves its book", src)), true
		}
		src = rest
	}
	var alt, title any
	if im.Value != "" {
		alt = im.Value
	}
	if im.Title != "" {
		title = im.Title
	}
	return NewNode(TypeImage, map[string]any{"src": src, "alt": alt, "title": title}), true
}

func (c *converter) code(b *anchors.Block) *Node {
	fields := strings.Fields(b.Info)
	lang := ""
	if len(fields) > 0 {
		lang = fields[0]
	}
	var content []*Node
	if b.Text != "" {
		content = []*Node{Text(b.Text)}
	}
	if lang == "mermaid" {
		alt := ""
		if m := infoAlt.FindStringSubmatch(b.Info); m != nil {
			alt = m[1]
		}
		return NewNode(TypeDiagram, map[string]any{"alt": alt}, content...)
	}
	return NewNode(TypeCodeBlock, map[string]any{"language": lang}, content...)
}

func (c *converter) table(b *anchors.Block) *Node {
	if len(b.Rows) == 0 {
		return c.unsupported(b, "a table without rows isn't supported")
	}
	width := len(b.Rows[0])
	tbl := NewNode(TypeTable, nil)
	padded := false
	for i, row := range b.Rows {
		if len(row) > width {
			return c.unsupported(b, "a table row with more cells than its header isn't supported")
		}
		typ := TypeTableCell
		if i == 0 {
			typ = TypeTableHeader
		}
		r := NewNode(TypeTableRow, nil)
		for j := 0; j < width; j++ {
			var align any
			if j < len(b.Align) && b.Align[j] != "" {
				align = b.Align[j]
			}
			var content []*Node
			if j < len(row) {
				var ok bool
				if content, ok = c.inlines(row[j]); !ok {
					return c.unsupported(b, "a table cell can only hold text, not an image")
				}
			} else {
				padded = true
			}
			r.Content = append(r.Content, NewNode(typ, map[string]any{"align": align}, content...))
		}
		tbl.Content = append(tbl.Content, r)
	}
	if padded {
		c.problem(tbl, "info", "table-cells", "a short row was padded with empty cells")
	}
	return tbl
}

// run is a text run and the marks it carries.
type inlineBuilder struct {
	c      *converter
	out    []*Node
	failed bool
}

// inlines flattens inline nodes to text runs carrying their ancestors' marks.
// ok is false when they hold something the schema can't (an image).
func (c *converter) inlines(in []*anchors.InlineNode) ([]*Node, bool) {
	ib := &inlineBuilder{c: c}
	ib.walk(in, nil)
	return ib.out, !ib.failed
}

func (ib *inlineBuilder) text(s string, marks []Mark) {
	if s == "" {
		return
	}
	if len(marks) > 0 {
		marks = append([]Mark(nil), marks...)
		SortMarks(marks)
	}
	if n := len(ib.out); n > 0 {
		if last := ib.out[n-1]; last.Type == TypeText && marksEqual(last.Marks, marks) {
			last.Text += s
			return
		}
	}
	t := &Node{Type: TypeText, Text: s}
	if len(marks) > 0 {
		t.Marks = marks
	}
	ib.out = append(ib.out, t)
}

func marksEqual(a, b []Mark) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !reflect.DeepEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

func (ib *inlineBuilder) walk(in []*anchors.InlineNode, marks []Mark) {
	with := func(m Mark) []Mark { return append(marks[:len(marks):len(marks)], m) }
	for _, n := range in {
		switch n.Kind {
		case "text":
			ib.text(n.Value, marks)
		case "inlineCode":
			ib.text(n.Value, with(Mark{Type: MarkCode}))
		case "break":
			ib.out = append(ib.out, NewNode(TypeHardBreak, nil))
		case "html":
			ib.out = append(ib.out, NewNode(TypeInlineHTML, map[string]any{"raw": n.Value}))
		case "emphasis":
			ib.walk(n.Children, with(Mark{Type: MarkEm}))
		case "strong":
			ib.walk(n.Children, with(Mark{Type: MarkStrong}))
		case "delete":
			ib.walk(n.Children, with(Mark{Type: MarkStrike}))
		case "link":
			var title any
			if n.Title != "" {
				title = n.Title
			}
			attrs := map[string]any{"href": n.URL, "title": title, "fragment": nil}
			if len(n.Children) == 0 {
				ib.out = append(ib.out, NewNode(TypeTitleLink, attrs))
				break
			}
			ib.walk(n.Children, with(Mark{Type: MarkLink, Attrs: attrs}))
		case "footnoteReference":
			ib.out = append(ib.out, NewNode(TypeFootnoteRef, map[string]any{"label": n.Label}))
		case "textDirective":
			if !n.HasLabel && len(n.Attrs) == 0 {
				ib.text(ib.c.src[n.Start:n.End], marks)
				break
			}
			if !n.HasLabel {
				ib.failed = true
				break
			}
			if n.Name == "internal" && len(n.Attrs) == 0 {
				ib.walk(n.Children, with(Mark{Type: MarkInternalPhrase}))
				break
			}
			var attrs any
			if len(n.Attrs) > 0 {
				m := map[string]any{}
				for k, v := range n.Attrs {
					m[k] = v
				}
				attrs = m
			}
			ib.walk(n.Children, with(Mark{Type: MarkDirective, Attrs: map[string]any{"name": n.Name, "attrs": attrs}}))
		default: // image, or a kind the schema doesn't know
			ib.failed = true
		}
	}
}
