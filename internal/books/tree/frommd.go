package tree

// frommd.go: FromMarkdown maps anchors.ParseSyntax's view of a page to the
// node tree (books-tree.md, "The schema" and "The Markdown form").

import (
	"fmt"
	"html"
	"net/url"
	"reflect"
	"regexp"
	"strings"

	"github.com/aethons-tools/cove/internal/books/anchors"
)

// FromMarkdown converts a page's Markdown to a Page (books-tree.md, "The
// Markdown form"). The page takes its id first, then its blocks take theirs in
// document pre-order. A construct the schema can't hold
// becomes an html_block holding its source, with an unsupported-markdown
// error. An image's relative src is a file's path from the book's root. With
// links non-nil, links are resolved as ResolveLinks does; with nil, they stay
// as written. Self links resolve against the id the page takes here, so a
// caller that then sets p.ID must pass nil links and call ResolveLinks
// afterwards.
func FromMarkdown(book, src string, ids IDs, links LinkResolver) (*Page, []Problem) {
	return fromMarkdown(book, "", src, ids, links, false)
}

// FromMarkdownFile is FromMarkdown for a file of a project's old Markdown
// books, at path in book: an image's relative src and a link's relative file
// path are read from the file's directory and stored from the book's root
// (books-tree.md, "Links"). Its .md links stay as written, for
// ResolveFileLinks. The page has no path: path goes no further.
func FromMarkdownFile(book, path, src string, ids IDs) (*Page, []Problem) {
	return fromMarkdown(book, path, src, ids, nil, true)
}

func fromMarkdown(book, path, src string, ids IDs, links LinkResolver, fileRelative bool) (*Page, []Problem) {
	src = strings.TrimPrefix(src, "\uFEFF")
	src = strings.ReplaceAll(src, "\r\n", "\n")
	syn := anchors.ParseSyntax(src)
	c := &converter{book: book, path: path, src: src, ids: ids, fileRelative: fileRelative, used: map[string]bool{}}
	pid := ids.Next() // "" when ids failed: the caller checks its error
	if pid != "" {
		pid = "p" + pid[1:]
	}
	p := &Page{ID: pid, Book: book}
	c.page = p
	for _, f := range syn.Front {
		p.Front = append(p.Front, Field{Key: f.Name, Value: f.Value})
	}
	p.Doc = &Node{Type: TypeDoc, Content: c.blocks(syn.Blocks, nil)}
	for i := 0; i < syn.Defs; i++ {
		c.problem(nil, "info", "link-definition", "a link reference definition was inlined into its links and dropped")
	}
	for _, n := range p.Doc.Content {
		if n.Type == TypeHeading && n.AttrInt("level") == 1 {
			p.Title = strings.TrimSpace(HeadingText(n))
			break
		}
	}
	c.register(p.Doc, true)
	c.assign(p.Doc, true)
	var owners map[*Node]string
	for _, d := range c.pending {
		if d.node != nil && !schema[d.node.Type].noID {
			d.p.Node = d.node.ID()
		} else if d.node != nil { // an inline: its block's id, if it is still in the tree
			if owners == nil {
				owners = inlineOwners(p.Doc)
			}
			id, ok := owners[d.node]
			if !ok {
				continue
			}
			d.p.Node = id
		}
		c.problems = append(c.problems, d.p)
	}
	if links != nil {
		c.problems = append(c.problems, resolveLinks(p, c.from(), links)...)
	}
	return p, c.problems
}

// inlineOwners maps each inline node under doc to the id of its closest block
// ancestor with one.
func inlineOwners(doc *Node) map[*Node]string {
	out := map[*Node]string{}
	var walk func(n *Node, id string)
	walk = func(n *Node, id string) {
		if own := n.ID(); own != "" {
			id = own
		}
		if schema[n.Type].noID {
			out[n] = id
		}
		for _, c := range n.Content {
			walk(c, id)
		}
	}
	walk(doc, "")
	return out
}

type pendingProblem struct {
	node *Node
	p    Problem
}

type converter struct {
	book, path, src string
	ids             IDs
	fileRelative    bool // relative images and file links are read from path's directory, not the book's root
	page            *Page
	used            map[string]bool
	pending         []pendingProblem
	problems        []Problem
}

// problem records a problem on n; its node id is filled in once ids are assigned.
func (c *converter) problem(n *Node, level, code, format string, args ...any) {
	c.pending = append(c.pending, pendingProblem{n, Problem{Level: level, Code: code, Page: c.page.ID, Message: fmt.Sprintf(format, args...)}})
}

// register walks the tree in document pre-order and keeps the first use of
// each tagged id. A later block with the same id loses it, and gets a fresh one
// in assign, plus a duplicate-id error (books-tree.md, "The Markdown form").
func (c *converter) register(n *Node, root bool) {
	if id := n.ID(); id != "" && !root {
		if c.used[id] {
			delete(n.Attrs, "id")
			c.problem(n, "error", "duplicate-id", "the id %s is already used on this page", id)
		} else {
			c.used[id] = true
		}
	}
	for _, k := range n.Content {
		c.register(k, false)
	}
}

// assign gives every node that needs an id one, in document pre-order.
func (c *converter) assign(n *Node, root bool) {
	if s, ok := schema[n.Type]; ok && !s.noID && !root && n.ID() == "" {
		id := c.ids.Next()
		for id != "" && c.used[id] { // "" when ids failed: the caller checks its error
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

// blocks converts siblings. A tag comment tags the next sibling that has no tag
// of its own, and is dropped. With lead non-nil, the first block may be a
// paragraph that starts with the container's own tag, which is stored in *lead.
func (c *converter) blocks(in []*anchors.Block, lead *string) []*Node {
	var out []*Node
	pending := ""
	for i, b := range in {
		if b.Kind == "html" {
			if m := tagComment.FindStringSubmatch(strings.TrimSpace(b.Text)); m != nil {
				pending = m[1]
				continue
			}
		}
		var n *Node
		if i == 0 && lead != nil && b.Kind == "paragraph" {
			n = c.leadParagraph(b, lead)
		} else {
			n = c.block(b)
		}
		if n == nil {
			continue
		}
		if pending != "" && n.ID() == "" {
			setID(n, pending)
		}
		pending = ""
		out = append(out, n)
	}
	return out
}

// IDPattern is what a node id looks like (books-tree.md, "The Markdown form").
const IDPattern = "n[0-9a-z]+"

const tagSrc = `\{#(` + IDPattern + `)\}`

var (
	trailingTag = regexp.MustCompile(`(?:^|[ \t])` + tagSrc + `$`)
	leadingTag  = regexp.MustCompile(`^` + tagSrc + `(?:[ \t\n]|$)`)
	tagComment  = regexp.MustCompile(`^<!--\s*` + tagSrc + `\s*-->$`)
	tagWord     = regexp.MustCompile(`^` + tagSrc + `$`)
	imageTag    = regexp.MustCompile(`^[ \t]+` + tagSrc + `$`)
)

func setID(n *Node, id string) {
	if id == "" {
		return
	}
	if n.Attrs == nil {
		n.Attrs = map[string]any{}
	}
	n.Attrs["id"] = id
}

// takeTrailing removes a tag at the end of the last unmarked text run. inls are
// the anchors inlines content was built from: the tag must be written as is,
// not escaped or a character reference.
func (c *converter) takeTrailing(inls []*anchors.InlineNode, content []*Node) ([]*Node, string) {
	if len(content) == 0 || len(inls) == 0 {
		return content, ""
	}
	last := content[len(content)-1]
	if last.Type != TypeText || len(last.Marks) > 0 {
		return content, ""
	}
	m := trailingTag.FindStringSubmatchIndex(last.Text)
	if m == nil {
		return content, ""
	}
	id := last.Text[m[2]:m[3]]
	ln := inls[len(inls)-1]
	if ln.Kind != "text" || ln.End > len(c.src) {
		return content, ""
	}
	raw := c.src[ln.Start:ln.End]
	rest, ok := strings.CutSuffix(raw, "{#"+id+"}")
	if !ok || (rest != "" && rest[len(rest)-1] != ' ' && rest[len(rest)-1] != '\t') {
		return content, ""
	}
	text := strings.TrimRight(last.Text[:m[0]], " \t")
	out := content[: len(content)-1 : len(content)-1]
	if text != "" {
		t := *last
		t.Text = text
		out = append(out, &t)
	}
	return out, id
}

// takeLeading removes a tag at the start of the first unmarked text run.
func (c *converter) takeLeading(inls []*anchors.InlineNode, content []*Node) ([]*Node, string) {
	if len(content) == 0 || len(inls) == 0 {
		return content, ""
	}
	first := content[0]
	if first.Type != TypeText || len(first.Marks) > 0 {
		return content, ""
	}
	m := leadingTag.FindStringSubmatchIndex(first.Text)
	if m == nil {
		return content, ""
	}
	id := first.Text[m[2]:m[3]]
	tag := "{#" + id + "}"
	if len(first.Text) == len(tag) && len(content) > 1 {
		return content, ""
	}
	fi := inls[0]
	if fi.Kind != "text" || fi.Start > len(c.src) || !strings.HasPrefix(c.src[fi.Start:], tag) {
		return content, ""
	}
	text := strings.TrimLeft(first.Text[len(tag):], " \t\n")
	out := append([]*Node(nil), content[1:]...)
	if text != "" {
		t := *first
		t.Text = text
		out = append([]*Node{&t}, out...)
	}
	return out, id
}

// leadParagraph converts a container's first paragraph, which may start with
// the container's tag. A paragraph that held only that tag is dropped (nil).
func (c *converter) leadParagraph(b *anchors.Block, lead *string) *Node {
	if n, ok := c.image(b); ok {
		return n
	}
	if len(b.Inlines) > 1 && b.Inlines[0].Kind == "text" {
		t := b.Inlines[0]
		m := leadingTag.FindStringSubmatch(t.Value)
		if m != nil && strings.TrimSpace(t.Value) == "{#"+m[1]+"}" && strings.HasPrefix(c.src[t.Start:], "{#"+m[1]+"}") {
			if n, ok := c.imageOf(b, b.Inlines[1:]); ok {
				*lead = m[1]
				return n
			}
		}
	}
	content, ok := c.inlines(b.Inlines)
	if !ok {
		return c.unsupported(b, "an image mixed with other inline content, or a directive with attributes and no label, isn't supported")
	}
	content, *lead = c.takeLeading(b.Inlines, content)
	if *lead != "" && len(content) == 0 {
		return nil
	}
	content, id := c.takeTrailing(b.Inlines, content)
	n := NewNode(TypeParagraph, nil, content...)
	setID(n, id)
	return n
}

// tagged builds a node of inline content that carries a trailing tag.
func (c *converter) tagged(typ string, attrs map[string]any, inls []*anchors.InlineNode, content []*Node) *Node {
	content, id := c.takeTrailing(inls, content)
	n := NewNode(typ, attrs, content...)
	setID(n, id)
	return n
}

// withLead builds a node whose first paragraph may carry its tag.
func (c *converter) withLead(n *Node, kids []*anchors.Block) *Node {
	var lead string
	n.Content = c.blocks(kids, &lead)
	setID(n, lead)
	return n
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

// infoAlt reads a mermaid fence's alt="…" or alt='…', as the Books view's
// diagrams.ts altOf does: an alt holds the other kind of quote, never its
// own, and a non-space character after the closing quote means it was cut.
var infoAlt = regexp.MustCompile(`(?:^|\s)alt=(?:"([^"]*)"|'([^']*)')(\S?)`)

// asciiPunct is the ASCII punctuation a backslash escapes in CommonMark.
const asciiPunct = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"

var infoRef = regexp.MustCompile(`^&(?:#[0-9]{1,7}|#[xX][0-9a-fA-F]{1,6}|[A-Za-z][A-Za-z0-9]{1,31});`)

// decodeInfo reads a fence's info string as micromark does: a backslash
// escape of ASCII punctuation, or a character reference, at each position.
func decodeInfo(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); {
		switch {
		case s[i] == '\\' && i+1 < len(s) && strings.IndexByte(asciiPunct, s[i+1]) >= 0:
			sb.WriteByte(s[i+1])
			i += 2
		case s[i] == '&':
			if m := infoRef.FindString(s[i:]); m != "" {
				sb.WriteString(html.UnescapeString(m))
				i += len(m)
				break
			}
			sb.WriteByte('&')
			i++
		default:
			sb.WriteByte(s[i])
			i++
		}
	}
	return sb.String()
}

func (c *converter) block(b *anchors.Block) *Node {
	switch b.Kind {
	case "heading":
		content, ok := c.inlines(b.Inlines)
		if !ok {
			return c.unsupported(b, "a heading can only hold text, links and the like, not an image")
		}
		content = oneLine(content)
		return c.tagged(TypeHeading, map[string]any{"level": b.Level}, b.Inlines, content)
	case "paragraph":
		if n, ok := c.image(b); ok {
			return n
		}
		content, ok := c.inlines(b.Inlines)
		if !ok {
			return c.unsupported(b, "an image mixed with other inline content, or a directive with attributes and no label, isn't supported")
		}
		return c.tagged(TypeParagraph, nil, b.Inlines, content)
	case "blockquote":
		return withBody(c.withLead(NewNode(TypeBlockquote, nil), b.Children))
	case "list":
		typ, attrs := TypeBulletList, map[string]any{"tight": b.Tight}
		if b.Ordered {
			typ, attrs = TypeOrderedList, map[string]any{"tight": b.Tight, "start": b.ListStart}
		}
		return NewNode(typ, attrs, c.blocks(b.Children, nil)...)
	case "listItem":
		var checked any
		if b.Checked != nil {
			checked = *b.Checked
		}
		return c.withLead(NewNode(TypeListItem, map[string]any{"checked": checked}), b.Children)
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
		content, lead := c.takeLeading(b.Inlines, content)
		n := NewNode(TypeFootnoteDefinition, map[string]any{"label": b.Label}, c.tagged(TypeParagraph, nil, b.Inlines, content))
		setID(n, lead)
		return n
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
	n := withBody(NewNode(typ, nil, c.blocks(b.Children, nil)...))
	setID(n, id)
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
			kids = append(kids, c.tagged(TypeDefinitionTerm, nil, k.Inlines, content))
			kinds = append(kinds, TypeDefinitionTerm)
		case "defListDescription":
			kids = append(kids, withBody(c.withLead(NewNode(TypeDefinitionDescription, nil), k.Children)))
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
	return c.imageOf(b, b.Inlines)
}

// imageOf is image over inls, a paragraph's inlines after any leading tag.
func (c *converter) imageOf(b *anchors.Block, inls []*anchors.InlineNode) (*Node, bool) {
	if len(inls) == 0 || len(inls) > 2 || inls[0].Kind != "image" {
		return nil, false
	}
	tag := ""
	if len(inls) == 2 {
		t := inls[1]
		m := imageTag.FindStringSubmatch(t.Value)
		if t.Kind != "text" || m == nil || !strings.HasSuffix(c.src[t.Start:t.End], "{#"+m[1]+"}") || strings.HasSuffix(c.src[t.Start:t.End], `\{#`+m[1]+"}") {
			return nil, false
		}
		tag = m[1]
	}
	im := inls[0]
	src := im.URL
	if !scheme.MatchString(src) && !strings.HasPrefix(src, "/") && !strings.HasPrefix(src, "#") && src != "" {
		target, ok := anchors.ResolveLink(c.from(), src)
		if !ok {
			return c.unsupported(b, fmt.Sprintf("the image %q leaves its book", src)), true
		}
		src = target
	}
	var alt, title any
	if im.Value != "" {
		alt = im.Value
	}
	if im.Title != "" {
		title = im.Title
	}
	n := NewNode(TypeImage, map[string]any{"src": src, "alt": alt, "title": title})
	setID(n, tag)
	return n, true
}

func (c *converter) code(b *anchors.Block) *Node {
	fields := strings.Fields(b.Info)
	info := b.Info
	id := ""
	if n := len(fields); n > 0 {
		if m := tagWord.FindStringSubmatch(fields[n-1]); m != nil {
			id = m[1]
			info = strings.TrimSuffix(strings.TrimSpace(info), fields[n-1])
			fields = fields[:n-1]
		}
	}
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
		dec := decodeInfo(info)
		if m := infoAlt.FindStringSubmatch(dec); m != nil {
			if m[3] != "" {
				n := c.unsupported(b, "a mermaid fence's alt can't hold its own quote: put a \" inside alt='…', or a ' inside alt=\"…\"")
				setID(n, id)
				return n
			}
			alt = strings.TrimSpace(m[1] + m[2])
			dec = strings.Replace(dec, m[0], " ", 1)
			if probs := altProblems(alt); len(probs) > 0 {
				n := c.unsupported(b, strings.Join(probs, "; "))
				setID(n, id)
				return n
			}
		}
		n := NewNode(TypeDiagram, map[string]any{"alt": alt}, content...)
		setID(n, id)
		if rest := strings.Fields(dec); len(rest) > 1 {
			c.problem(n, "info", "code-info-dropped", "the words after the language in a code fence's info were dropped: %s", strings.Join(rest[1:], " "))
		}
		return n
	}
	n := NewNode(TypeCodeBlock, map[string]any{"language": lang}, content...)
	setID(n, id)
	if len(fields) > 1 {
		c.problem(n, "info", "code-info-dropped", "the words after the language in a code fence's info were dropped: %s", strings.Join(fields[1:], " "))
	}
	return n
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
			var cellInls []*anchors.InlineNode
			if j < len(row) {
				var ok bool
				if content, ok = c.inlines(row[j]); !ok {
					return c.unsupported(b, "a table cell can only hold text, not an image")
				}
				cellInls = row[j]
			} else {
				padded = true
			}
			if j == 0 {
				var lead string
				content, lead = c.takeLeading(cellInls, content)
				setID(r, lead)
			}
			r.Content = append(r.Content, c.tagged(typ, map[string]any{"align": align}, cellInls, content))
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
	bare   []bareInline // non-text inlines written inside marks
	linked int          // text written under a link mark
	texts  int          // text written at all
}

// inlines flattens inline nodes to text runs carrying their ancestors' marks.
// ok is false when they hold something the schema can't (an image).
// A non-text inline inside a mark gives an inline-marks info problem:
// the schema puts marks on text only, so ToMarkdown writes it outside them.
func (c *converter) inlines(in []*anchors.InlineNode) ([]*Node, bool) {
	ib := &inlineBuilder{c: c}
	ib.walk(in, nil)
	said := map[string]bool{} // one problem per kind of inline and marks
	for _, b := range ib.bare {
		if ib.failed {
			break
		}
		names := make([]string, len(b.marks))
		for i, m := range b.marks {
			names[i] = article(m.Type)
		}
		msg := fmt.Sprintf("%s inside %s keeps none of its marks: marks sit on text only, so it is written outside them",
			article(b.node.Type), strings.Join(names, " and "))
		if !said[msg] {
			said[msg] = true
			c.problem(b.node, "info", "inline-marks", "%s", msg)
		}
	}
	return ib.out, !ib.failed
}

// bareInline is a non-text inline and the marks around it that it can't carry.
type bareInline struct {
	node  *Node
	marks []Mark
}

// inline writes a non-text inline, which carries no marks.
func (ib *inlineBuilder) inline(n *Node, marks []Mark) {
	if len(marks) > 0 {
		marks = append([]Mark(nil), marks...)
		SortMarks(marks)
		ib.bare = append(ib.bare, bareInline{n, marks})
	}
	ib.out = append(ib.out, n)
}

func (ib *inlineBuilder) text(s string, marks []Mark) {
	if s == "" {
		return
	}
	ib.texts++
	for _, m := range marks {
		if m.Type == MarkLink {
			ib.linked++
		}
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
	with := func(m Mark) []Mark {
		for _, have := range marks {
			if have.Type != m.Type {
				continue
			}
			switch m.Type {
			case MarkEm, MarkStrong, MarkStrike, MarkInternalPhrase:
				return marks // repeated: the schema holds one
			case MarkDirective, MarkLink:
				ib.failed = true
			}
		}
		return append(marks[:len(marks):len(marks)], m)
	}
	for _, n := range in {
		switch n.Kind {
		case "text":
			ib.text(n.Value, marks)
		case "inlineCode":
			ib.text(n.Value, with(Mark{Type: MarkCode}))
		case "break":
			ib.inline(NewNode(TypeHardBreak, nil), marks)
		case "html":
			ib.inline(NewNode(TypeInlineHTML, map[string]any{"raw": n.Value}), marks)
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
			href, frag := pageHref(n.URL)
			href, leaves := ib.c.fileLink(href)
			attrs := map[string]any{"href": href, "title": title, "fragment": frag}
			left := func(at *Node) {
				if leaves {
					ib.c.problem(at, "info", "dead-link", "the link %q leaves its book", href)
				}
			}
			if len(n.Children) == 0 && n.URL == "" {
				ib.text(ib.c.src[n.Start:n.End], marks) // a title link needs an href: keep []() as written
				break
			}
			if len(n.Children) == 0 {
				tl := NewNode(TypeTitleLink, attrs)
				ib.inline(tl, marks)
				left(tl)
				break
			}
			if n.URL == "" {
				ib.failed = true
				break
			}
			before := ib.linked
			ib.walk(n.Children, with(Mark{Type: MarkLink, Attrs: attrs}))
			if ib.linked == before {
				ib.failed = true // marks sit on text only: the link would vanish
				break
			}
			left(ib.out[len(ib.out)-1])
		case "footnoteReference":
			ib.inline(NewNode(TypeFootnoteRef, map[string]any{"label": n.Label}), marks)
		case "textDirective":
			if !n.HasLabel && len(n.Attrs) == 0 {
				ib.text(ib.c.src[n.Start:n.End], marks)
				break
			}
			if !n.HasLabel || len(n.Children) == 0 {
				ib.failed = true
				break
			}
			before := ib.texts
			if n.Name == "internal" && len(n.Attrs) == 0 {
				ib.walk(n.Children, with(Mark{Type: MarkInternalPhrase}))
				if ib.texts == before {
					ib.failed = true
				}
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
			if ib.texts == before {
				ib.failed = true // marks sit on text only: the directive would vanish
			}
		default: // image, or a kind the schema doesn't know
			ib.failed = true
		}
	}
}

// from is the path a relative image or file link is read from: the file's
// for FromMarkdownFile, the book's root otherwise.
func (c *converter) from() string {
	if c.fileRelative {
		return c.path
	}
	return ""
}

// fileLink is the href stored for a link written href: a relative file path
// read from the file's directory is rebased to the book's root for
// FromMarkdownFile (FileHrefFromRoot), and any other href is kept as written.
// A file path that leaves the book is kept as written, and leaves says so.
func (c *converter) fileLink(href string) (stored string, leaves bool) {
	stored, leaves = FileHrefFromRoot(c.from(), href)
	if !c.fileRelative {
		return href, leaves
	}
	return stored, leaves
}

// pageHref splits a page: href whose fragment isn't a node id into the page
// link and its fragment, percent-decoded, as ResolveLinks keeps a fragment
// that matches no heading; ToMarkdown's pageFragment writes it so. Any other
// href is kept, with a nil fragment.
func pageHref(u string) (string, any) {
	rest, ok := strings.CutPrefix(u, "page:")
	if !ok {
		return u, nil
	}
	id, frag, ok := strings.Cut(rest, "#")
	if !ok || frag == "" || idPattern.MatchString(frag) {
		return u, nil
	}
	if d, err := url.PathUnescape(frag); err == nil {
		frag = d
	}
	return "page:" + id, frag
}

// oneLine folds the soft and hard line breaks of a setext heading, which may
// run over lines, to spaces: ToMarkdown writes one ATX line.
func oneLine(content []*Node) []*Node {
	var out []*Node
	for _, n := range content {
		if n.Type == TypeHardBreak {
			n = &Node{Type: TypeText, Text: " "}
		}
		if n.Type == TypeText {
			n.Text = strings.ReplaceAll(n.Text, "\n", " ")
			if k := len(out); k > 0 && out[k-1].Type == TypeText && marksEqual(out[k-1].Marks, n.Marks) {
				out[k-1].Text += n.Text
				continue
			}
		}
		out = append(out, n)
	}
	return out
}
