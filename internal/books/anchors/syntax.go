package anchors

// syntax.go: the parser's view of a page for internal/books/tree
// (books-tree.md, "The Markdown form"). ParseSyntax walks parseText's tree once
// and returns it with the gaps filled from the source: heading levels, fence
// info strings, list numbers and tightness, table alignment, resolved
// references. The view is read-only, and its offsets are the page's.

import (
	"sort"
	"strconv"
	"strings"
)

// Syntax is a page as the parser sees it.
type Syntax struct {
	// Front holds the front matter's fields in order; nil without front matter.
	Front []FrontField
	// Blocks are the top-level blocks, front matter and link reference
	// definitions left out.
	Blocks []*Block
	// Defs is how many link reference definitions the page had.
	Defs int
}

// FrontField is a front matter field: its name, and its value as YAML.
type FrontField struct{ Name, Value string }

// Block is a block of a page.
type Block struct {
	// Kind is paragraph, heading, code, html, thematicBreak, blockquote,
	// list, listItem, table, defList, defListTerm, defListDescription,
	// containerDirective, leafDirective or footnoteDefinition.
	Kind       string
	Start, End int
	Children   []*Block
	// Inlines are a paragraph's, heading's, defListTerm's or
	// footnoteDefinition's (the text after "[^label]:" and its spaces).
	Inlines []*InlineNode
	// Label is a footnoteDefinition's label as written, without "[^" and "]".
	Label string
	// Level is a heading's, 1 to 6 (a setext heading's = is 1, - is 2).
	Level int
	// Fenced says a code block is fenced.
	Fenced bool
	// Info is a fenced code block's info string, trimmed; "" for indented code.
	Info string
	// Text is a code block's content lines joined by "\n" (fences left
	// out), or an html block's lines as written, joined by "\n".
	Text string
	// Ordered says a list is ordered.
	Ordered bool
	// ListStart is a list's first item's number, 1 for bullets.
	ListStart int
	// Tight says a list has no blank line between two items, nor between
	// two children of an item.
	Tight bool
	// Checked is a listItem's task box: [x] or [X] true, [ ] false.
	Checked *bool
	// Name and Attrs are a directive's; DirLabel is a container
	// directive's label paragraph (removed from Children) or a leaf
	// directive's label.
	Name     string
	Attrs    map[string]string
	DirLabel []*InlineNode
	HasLabel bool
	// Align is a table's per-column alignment: "", "left", "center" or
	// "right".
	Align []string
	// Rows are a table's rows of cells, the header first, the delimiter row
	// and empty rows left out.
	Rows [][][]*InlineNode
	// Cells are each line's raw cell spans, the delimiter row included at
	// index 1.
	Cells [][]Span

	// itemLoose says a listItem has a blank line between two children.
	itemLoose bool
}

// InlineNode is an inline node of a page. (It is not named Inline, which is
// a Form.)
type InlineNode struct {
	// Kind is text, break, inlineCode, html, emphasis, strong, delete,
	// link, image, footnoteReference or textDirective.
	Kind       string
	Start, End int
	// Value is a text's (unescaped, "\n" for a soft break), inlineCode's
	// or html's value; an image's alt text.
	Value string
	// URL and Title are a link's or image's, with a reference resolved
	// through the page's definitions.
	URL, Title string
	// Label is a footnoteReference's label as written.
	Label string
	// Name and Attrs are a textDirective's; HasLabel says it was written
	// with [...].
	Name     string
	Attrs    map[string]string
	HasLabel bool
	Children []*InlineNode
}

// ParseSyntax returns the parser's view of a page.
func ParseSyntax(src string) *Syntax {
	t := parseText(src)
	b := &syntaxBuilder{src: src, t: t}
	b.starts = []int{0}
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' {
			b.starts = append(b.starts, i+1)
		}
	}
	s := &Syntax{}
	if fp := readFront(src); fp.ok {
		s.Front = []FrontField{}
		for _, f := range fp.fields {
			s.Front = append(s.Front, FrontField{Name: f.name, Value: f.value})
		}
	}
	s.Blocks = b.blocks(t.root)
	s.Defs = b.defs
	return s
}

type syntaxBuilder struct {
	src    string
	t      *textTree
	starts []int
	defs   int
}

func (b *syntaxBuilder) lineOf(off int) int {
	return sort.Search(len(b.starts), func(i int) bool { return b.starts[i] > off }) - 1
}

// blocks converts n's children.
func (b *syntaxBuilder) blocks(n *node) []*Block {
	var out []*Block
	for _, c := range n.children {
		switch c.kind {
		case kindYAML, kindTextDirective:
			continue
		case kindDefinition:
			b.defs++
			continue
		}
		out = append(out, b.block(c, n.kind == kindDefList))
	}
	return out
}

// block converts c; term says it is a definition list's child, so a
// paragraph is a term.
func (b *syntaxBuilder) block(c *node, term bool) *Block {
	blk := &Block{Start: c.start, End: c.end}
	switch c.kind {
	case kindParagraph:
		blk.Kind = "paragraph"
		blk.Inlines = b.inlines(b.t.inlines[c])
		b.task(c, blk)
		if term {
			blk.Kind = "defListTerm"
		} else {
			b.footnote(blk)
		}
	case kindHeading:
		blk.Kind = "heading"
		blk.Level = b.level(c)
		blk.Inlines = b.inlines(b.t.inlines[c])
	case kindCode:
		blk.Kind = "code"
		blk.Fenced = c.fenced
		blk.Text = b.code(c)
		if c.fenced {
			blk.Info = b.info(c)
		}
	case kindHTML:
		blk.Kind = "html"
		blk.Text = b.lines(c.lines)
	case kindThematicBreak:
		blk.Kind = "thematicBreak"
	case kindBlockquote:
		blk.Kind = "blockquote"
		blk.Children = b.blocks(c)
	case kindList:
		blk.Kind = "list"
		blk.Children = b.blocks(c)
		blk.Ordered = c.list.ordered
		blk.ListStart = 1
		if blk.Ordered && len(c.children) > 0 {
			rest := b.src[c.children[0].start:]
			n := 0
			for n < len(rest) && rest[n] >= '0' && rest[n] <= '9' {
				n++
			}
			if v, err := strconv.Atoi(rest[:n]); err == nil {
				blk.ListStart = v
			}
		}
		blk.Tight = b.tight(blk)
	case kindItem:
		blk.Kind = "listItem"
		blk.Children = b.blocks(c)
		if len(blk.Children) > 0 {
			blk.Checked = blk.Children[0].Checked
			blk.Children[0].Checked = nil
		}
	case kindTable:
		blk.Kind = "table"
		b.table(c, blk)
	case kindDefList:
		blk.Kind = "defList"
		blk.Children = b.blocks(c)
	case kindDescription:
		blk.Kind = "defListDescription"
		blk.Children = b.blocks(c)
	case kindContainerDirective:
		blk.Kind = "containerDirective"
		blk.Name, blk.Attrs = c.name, c.attrs
		kids := c.children
		if len(kids) > 0 && kids[0].kind == kindParagraph && kids[0].isLabel {
			blk.HasLabel = true
			blk.DirLabel = b.inlines(b.t.inlines[kids[0]])
			kids = kids[1:]
		}
		blk.Children = b.blocks(&node{children: kids})
	case kindLeafDirective:
		blk.Kind = "leafDirective"
		blk.Name, blk.Attrs = c.name, c.attrs
		if c.label != nil {
			blk.HasLabel = true
			blk.DirLabel = b.inlines(b.t.inlines[c])
		}
	}
	b.tightChildren(c, blk)
	return blk
}

// tightChildren sets itemLoose on an item with a blank line between two of
// its children.
func (b *syntaxBuilder) tightChildren(c *node, blk *Block) {
	if c.kind != kindItem {
		return
	}
	kids := blk.Children
	for i := 1; i < len(kids); i++ {
		if b.lineOf(kids[i].Start)-b.lineOf(kids[i-1].End) > 1 {
			blk.itemLoose = true
		}
	}
}

// tight says a list's items have no blank line between them, nor between
// the children of an item.
func (b *syntaxBuilder) tight(list *Block) bool {
	items := list.Children
	for i, it := range items {
		if it.itemLoose {
			return false
		}
		if i > 0 && b.lineOf(it.Start)-b.lineOf(items[i-1].End) > 1 {
			return false
		}
	}
	return true
}

// task reads a task box off the paragraph that starts a list item.
func (b *syntaxBuilder) task(c *node, blk *Block) {
	if c.parent.kind != kindItem || c.parent.children[0] != c || len(c.lines) == 0 {
		return
	}
	first := c.lines[0]
	line := b.src[first.start:first.end]
	if !reTaskCheck.MatchString(line) {
		return
	}
	checked := line[1] != ' '
	blk.Checked = &checked
}

// footnote turns a paragraph that starts "[^label]:" into a footnote
// definition.
func (b *syntaxBuilder) footnote(blk *Block) {
	if len(blk.Inlines) == 0 {
		return
	}
	ref := blk.Inlines[0]
	if ref.Kind != "footnoteReference" || ref.End >= len(b.src) || b.src[ref.End] != ':' {
		return
	}
	blk.Kind = "footnoteDefinition"
	blk.Label = ref.Label
	rest := blk.Inlines[1:]
	if len(rest) > 0 && rest[0].Kind == "text" && strings.HasPrefix(rest[0].Value, ":") {
		t := *rest[0]
		n := 1
		for n < len(t.Value) && (t.Value[n] == ' ' || t.Value[n] == '\t') {
			n++
		}
		t.Value = t.Value[n:]
		t.Start += n
		if t.Value == "" {
			rest = rest[1:]
		} else {
			rest = append([]*InlineNode{&t}, rest[1:]...)
		}
	}
	blk.Inlines = rest
}

// level returns a heading's level.
func (b *syntaxBuilder) level(c *node) int {
	if !c.setext {
		n := 0
		for c.start+n < len(b.src) && b.src[c.start+n] == '#' {
			n++
		}
		return min(max(n, 1), 6)
	}
	line := strings.TrimRight(b.src[:c.end], " \t\r")
	if strings.HasSuffix(line, "=") {
		return 1
	}
	return 2
}

// info returns a fenced code block's info string.
func (b *syntaxBuilder) info(c *node) string {
	line := b.src[c.start:]
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	line = strings.TrimLeft(line, string(c.fenceChar))
	return strings.TrimSpace(line)
}

// lines joins the text of lines with "\n".
func (b *syntaxBuilder) lines(lines []span) string {
	parts := make([]string, len(lines))
	for i, l := range lines {
		parts[i] = b.src[l.start:l.end]
	}
	return strings.Join(parts, "\n")
}

// code returns a code block's content.
func (b *syntaxBuilder) code(c *node) string {
	lines := c.lines
	if c.fenced {
		// The first line is the opening fence's.
		lines = lines[min(1, len(lines)):]
	} else {
		for len(lines) > 0 && strings.TrimSpace(b.src[lines[len(lines)-1].start:lines[len(lines)-1].end]) == "" {
			lines = lines[:len(lines)-1]
		}
	}
	return b.lines(lines)
}

// table fills a table block.
func (b *syntaxBuilder) table(c *node, blk *Block) {
	for _, row := range b.t.cells[c] {
		cells := make([][]*InlineNode, len(row))
		for j, cell := range row {
			cells[j] = b.inlines(cell)
		}
		blk.Rows = append(blk.Rows, cells)
	}
	for i, row := range c.lines {
		if row.start == row.end {
			continue
		}
		cells := tableCells(b.src, row)
		spans := make([]Span, len(cells))
		for j, cell := range cells {
			spans[j] = Span{cell.start, cell.end}
		}
		blk.Cells = append(blk.Cells, spans)
		if i != 1 {
			continue
		}
		for _, cell := range cells {
			text := b.src[cell.start:cell.end]
			left, right := strings.HasPrefix(text, ":"), strings.HasSuffix(text, ":")
			align := ""
			switch {
			case left && right:
				align = "center"
			case left:
				align = "left"
			case right:
				align = "right"
			}
			blk.Align = append(blk.Align, align)
		}
	}
}

// inlines converts inline nodes.
func (b *syntaxBuilder) inlines(in []*inline) []*InlineNode {
	if len(in) == 0 {
		return nil
	}
	out := make([]*InlineNode, len(in))
	for i, n := range in {
		out[i] = b.inline(n)
	}
	return out
}

func (b *syntaxBuilder) inline(n *inline) *InlineNode {
	out := &InlineNode{Start: n.start, End: n.end}
	switch n.kind {
	case "text", "inlineCode", "html":
		out.Kind = n.kind
		out.Value = strings.ReplaceAll(n.value, "\r\n", "\n")
	case "break", "emphasis", "strong", "delete":
		out.Kind = n.kind
		out.Children = b.inlines(n.children)
	case "link", "linkReference":
		out.Kind = "link"
		out.URL, out.Title = n.url, n.title
		out.Children = b.inlines(n.children)
	case "image", "imageReference":
		out.Kind = "image"
		out.URL, out.Title = n.url, n.title
		out.Value = altText(n.children)
	case "footnoteReference":
		out.Kind = n.kind
		if n.end-n.start >= 3 {
			out.Label = b.src[n.start+2 : n.end-1]
		}
	case "textDirective":
		out.Kind = n.kind
		out.Name, out.Attrs = n.name, n.attrs
		at := n.start + 1 + len(n.name)
		out.HasLabel = at < len(b.src) && b.src[at] == '['
		out.Children = b.inlines(n.children)
	default:
		out.Kind = n.kind
	}
	return out
}

// altText returns the text of an image's description.
func altText(in []*inline) string {
	var sb strings.Builder
	walkInlines(in, func(n *inline) {
		if n.kind == "text" || n.kind == "inlineCode" {
			sb.WriteString(strings.ReplaceAll(n.value, "\r\n", "\n"))
		}
	})
	return sb.String()
}
