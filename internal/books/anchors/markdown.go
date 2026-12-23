package anchors

// markdown.go: a page's structure as the book build's parser sees it, as far
// as finding directives needs. The book build parses a page with remark
// (micromark), remark-gfm, remark-frontmatter, remark-directive and
// remark-definition-list (bookbuild/lib/tree.js). This is not a Markdown
// renderer: it finds the blocks, the code and raw HTML a directive can't be
// in, and every directive with its offsets, as those packages' syntax tree
// has them. The block parser follows CommonMark's reference algorithm
// (commonmark.js), with micromark's rules where they differ.

import (
	"html"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

type kind uint8

const (
	kindRoot kind = iota
	kindParagraph
	kindHeading
	kindCode
	kindHTML
	kindThematicBreak
	kindBlockquote
	kindList
	kindItem
	kindTable
	kindDefList
	kindDescription
	kindContainerDirective
	kindLeafDirective
	kindTextDirective
	kindYAML
	kindDefinition
)

// span is a range of byte offsets in a page.
type span struct{ start, end int }

// node is a block, or a text directive, with its offsets in the page.
type node struct {
	kind     kind
	parent   *node
	children []*node
	open     bool
	start    int
	end      int

	// lines holds a paragraph's, heading's, table's or code's lines.
	lines []span
	// from is where a paragraph's first line starts, indent and all.
	from int
	// lastLineEnd is the end of the last line the block owns.
	lastLineEnd int

	// A directive's name and attributes. A leaf or text directive's label
	// is its label's content (nil without a label); a container's label is
	// its first child, a paragraph with isLabel set.
	name    string
	attrs   map[string]string
	label   *span
	isLabel bool
	// raw lists the spans of a text directive's label that aren't text:
	// code, HTML, and the markup of the directives in it.
	raw []span

	// A fenced code block's or a container directive's fence and indent.
	fenceChar   byte
	fenceLen    int
	fenceIndent int
	fenced      bool
	closed      bool
	setext      bool
	// lazy says an indented code block started on a lazy line, which
	// micromark doesn't continue.
	lazy     bool
	htmlType int

	// A list item's marker.
	list listData

	// A definition description's state, after micromark's.
	size         int
	initialBlank bool
	further      *bool

	// blanks counts the blank lines since this container's last child.
	blanks int

	// def is a link reference definition's.
	def *definition
}

type listData struct {
	bullet       byte
	ordered      bool
	delim        byte
	markerOffset int
	padding      int
}

// parse returns the tree of a page.
func parse(src string) *node {
	p := &parser{src: src}
	p.doc = &node{kind: kindRoot, open: true, end: len(src)}
	p.tip = p.doc
	p.oldtip = p.doc
	at := p.frontMatter()
	for at <= len(src) {
		nl := strings.IndexByte(src[at:], '\n')
		next := len(src) + 1
		end := len(src)
		if nl >= 0 {
			end = at + nl
			next = end + 1
		}
		lineEnd := end
		if lineEnd > at && src[lineEnd-1] == '\r' {
			lineEnd--
		}
		p.incorporate(at, lineEnd)
		at = next
	}
	p.eof, p.eofAt = true, len(src)
	for p.tip != nil {
		p.finalize(p.tip)
	}
	splitDefinitions(p.doc, src)
	p.labels = map[string]int{}
	linkLabels(p.doc, 0, p.labels)
	group(p.doc)
	p.inlines(p.doc)
	return p.doc
}

type parser struct {
	src                  string
	doc, tip, oldtip     *node
	lastMatched          *node
	lineStart, lineEnd   int
	line                 string
	offset, column       int
	nextNonspace         int
	nextNonspaceColumn   int
	indent               int
	indented, blank      bool
	partiallyConsumedTab bool
	allClosed            bool
	// eof is set while the blocks still open at the end of a document are
	// closed: the page's, at eofAt, or a container directive's content, which
	// micromark parses as a document of its own.
	eof   bool
	eofAt int
	// newContainer is set while a new container (a quote, a list item or
	// a description) closes the blocks the line didn't continue; closed
	// holds the blocks it closed.
	newContainer bool
	closed       []*node
	// labels holds the page's link reference definitions' labels, for
	// image references.
	labels map[string]int
}

// frontMatter adds the page's YAML front matter, if it has any, and returns
// where the page's Markdown starts.
func (p *parser) frontMatter() int {
	isFence := func(line string) bool {
		return strings.TrimRight(line, " \t\r") == "---"
	}
	start := bomLen(p.src)
	first, rest, ok := strings.Cut(p.src[start:], "\n")
	if !ok || !isFence(first) {
		return start
	}
	at := start + len(first) + 1
	for {
		line, more, ok := strings.Cut(rest, "\n")
		if isFence(line) {
			end := at + len(strings.TrimRight(line, "\r"))
			p.doc.children = append(p.doc.children, &node{kind: kindYAML, parent: p.doc, start: start, end: end})
			if !ok {
				return len(p.src) + 1
			}
			return at + len(line) + 1
		}
		if !ok {
			return start
		}
		at += len(line) + 1
		rest = more
	}
}

// bomLen returns the length of the byte-order mark text starts with: a
// page's first line starts after it, and every offset still counts it.
func bomLen(text string) int {
	if strings.HasPrefix(text, "\ufeff") {
		return len("\ufeff")
	}
	return 0
}

func (p *parser) incorporate(start, end int) {
	p.lineStart, p.lineEnd = start, end
	p.line = p.src[start:end]
	p.offset, p.column = 0, 0
	p.blank = false
	p.partiallyConsumedTab = false
	p.oldtip = p.tip

	allMatched := true
	container := p.doc
	for {
		last := container.lastChild()
		if last == nil || !last.open {
			break
		}
		container = last
		p.findNextNonspace()
		switch p.continueBlock(container) {
		case 0:
		case 1:
			allMatched = false
		case 2:
			return
		}
		if !allMatched {
			container = container.parent
			break
		}
	}
	p.allClosed = container == p.oldtip
	p.lastMatched = container

	matchedLeaf := container.kind != kindParagraph && acceptsLines(container.kind)
	started := false
	from := p.offset
	for !matchedLeaf {
		from = p.offset
		p.findNextNonspace()
		res := 0
		for _, start := range blockStarts {
			if res = start(p, container); res != 0 {
				break
			}
		}
		if res == 0 {
			p.advanceNextNonspace()
			break
		}
		started = true
		container = p.tip
		if res == 2 {
			matchedLeaf = true
		}
	}

	if !p.allClosed && !p.blank && p.tip.kind == kindParagraph && p.lazyAllowed() {
		p.addLine()
		return
	}
	p.closeUnmatchedBlocks()
	if p.blank && !started {
		container.blanks++
	}
	switch {
	case acceptsLines(container.kind):
		p.addLine()
		if container.kind == kindHTML && container.htmlType >= 1 && container.htmlType <= 5 &&
			htmlBlockClose[container.htmlType].MatchString(p.line[p.offset:]) {
			p.finalize(container)
		}
	case container.kind == kindTable && !p.blank:
		p.addLine()
	case p.offset < len(p.line) && !p.blank:
		p.addChild(kindParagraph, p.offset).from = p.lineStart + from
		p.advanceNextNonspace()
		p.addLine()
	}
}

// lazyAllowed says whether a lazy line may continue the open paragraph: not
// when a container directive is among the blocks the line didn't continue,
// as a container directive is concrete.
func (p *parser) lazyAllowed() bool {
	for b := p.oldtip; b != nil && b != p.lastMatched; b = b.parent {
		if b.kind == kindContainerDirective {
			return false
		}
	}
	return true
}

func (n *node) lastChild() *node {
	if len(n.children) == 0 {
		return nil
	}
	return n.children[len(n.children)-1]
}

func acceptsLines(k kind) bool {
	return k == kindParagraph || k == kindCode || k == kindHTML
}

func canContain(parent, child kind) bool {
	switch parent {
	case kindRoot, kindBlockquote, kindItem, kindDescription, kindContainerDirective:
		return child != kindItem
	case kindList:
		return child == kindItem
	}
	return false
}

func (p *parser) findNextNonspace() {
	i, cols := p.offset, p.column
	for i < len(p.line) {
		c := p.line[i]
		if c == ' ' {
			i++
			cols++
		} else if c == '\t' {
			i++
			cols += 4 - cols%4
		} else {
			break
		}
	}
	p.blank = i == len(p.line)
	p.nextNonspace = i
	p.nextNonspaceColumn = cols
	p.indent = cols - p.column
	p.indented = p.indent >= 4
}

func (p *parser) advanceNextNonspace() {
	p.offset = p.nextNonspace
	p.column = p.nextNonspaceColumn
	p.partiallyConsumedTab = false
}

func (p *parser) advanceOffset(count int, columns bool) {
	for count > 0 && p.offset < len(p.line) {
		if p.line[p.offset] == '\t' {
			toTab := 4 - p.column%4
			if columns {
				p.partiallyConsumedTab = toTab > count
				adv := min(toTab, count)
				p.column += adv
				if !p.partiallyConsumedTab {
					p.offset++
				}
				count -= adv
			} else {
				p.partiallyConsumedTab = false
				p.column += toTab
				p.offset++
				count--
			}
		} else {
			p.partiallyConsumedTab = false
			p.offset++
			p.column++
			count--
		}
	}
}

func (p *parser) peek(i int) byte {
	if i < len(p.line) {
		return p.line[i]
	}
	return 0
}

func (p *parser) addLine() {
	p.tip.lines = append(p.tip.lines, span{p.lineStart + p.offset, p.lineEnd})
}

func (p *parser) addChild(k kind, offset int) *node {
	for !canContain(p.tip.kind, k) {
		p.finalize(p.tip)
	}
	n := &node{kind: k, parent: p.tip, open: true, start: p.lineStart + offset}
	p.tip.children = append(p.tip.children, n)
	p.tip.blanks = 0
	p.tip = n
	return n
}

func (p *parser) closeUnmatchedBlocks() {
	if p.allClosed {
		return
	}
	for p.oldtip != p.lastMatched {
		parent := p.oldtip.parent
		p.finalize(p.oldtip)
		p.oldtip = parent
	}
	p.allClosed = true
}

// finalize closes a block and works out where it ends.
func (p *parser) finalize(b *node) {
	b.open = false
	end := b.lastLineEnd
	if n := len(b.lines); n > 0 {
		end = max(end, b.lines[n-1].end)
	}
	switch b.kind {
	case kindCode:
		if !b.fenced {
			// An indented code block ends at its last indented line.
			end = b.lastLineEnd
		} else if !b.closed {
			end = p.unclosedEnd(end)
		}
	case kindContainerDirective:
		if !b.closed {
			end = p.unclosedEnd(end)
		}
	case kindHTML:
		for len(b.lines) > 1 && strings.TrimSpace(p.src[b.lines[len(b.lines)-1].start:b.lines[len(b.lines)-1].end]) == "" {
			b.lines = b.lines[:len(b.lines)-1]
		}
		end = b.lines[len(b.lines)-1].end
	case kindDescription:
		// A definition list runs to the start of the line that ends it.
		if p.eof {
			end = p.eofAt
		} else {
			end = p.lineStart
		}
	case kindItem:
		if len(b.children) > 0 {
			end = 0
		}
	}
	if last := b.lastChild(); last != nil && b.kind != kindDescription {
		end = max(end, last.end)
	}
	b.end = max(end, b.start)
	if p.newContainer {
		p.closed = append(p.closed, b)
	}
	if b == p.tip {
		p.tip = b.parent
	}
}

// unclosedEnd returns where a fenced code block or container directive
// that has no closing fence ends: at the end of its document, at the start
// of a line that starts a new container, or else at the end of its last
// line.
func (p *parser) unclosedEnd(end int) int {
	if p.eof {
		return p.eofAt
	}
	if p.newContainer {
		return p.lineStart
	}
	return end
}

// closeForContainer closes the blocks the line didn't continue, before a new
// container starts.
func (p *parser) closeForContainer() {
	p.newContainer = true
	p.closed = p.closed[:0]
	p.closeUnmatchedBlocks()
	p.newContainer = false
}

// endClosed moves the end of the list items a new item in their list closed
// that end at the line's start (as an unclosed fenced code block in them
// does) past the new item's prefix, as micromark has them.
func (p *parser) endClosed() {
	for _, b := range p.closed {
		if b.end == p.lineStart && b.kind == kindItem {
			b.end = p.lineStart + p.offset
		}
	}
	p.closed = p.closed[:0]
}

// continueBlock tries to continue block b on the current line: 0 when it
// does, 1 when it doesn't, 2 when the line is used up (a closing fence).
func (p *parser) continueBlock(b *node) int {
	switch b.kind {
	case kindBlockquote:
		if !p.indented && p.peek(p.nextNonspace) == '>' {
			p.advanceNextNonspace()
			p.advanceOffset(1, false)
			if c := p.peek(p.offset); c == ' ' || c == '\t' {
				p.advanceOffset(1, true)
			}
			b.lastLineEnd = p.lineEnd
			return 0
		}
		return 1
	case kindList:
		return 0
	case kindItem:
		if p.blank {
			if len(b.children) == 0 {
				return 1
			}
			p.advanceNextNonspace()
		} else if p.indent >= b.list.markerOffset+b.list.padding {
			p.advanceOffset(b.list.markerOffset+b.list.padding, true)
		} else {
			return 1
		}
		return 0
	case kindDescription:
		return p.continueDescription(b)
	case kindContainerDirective:
		if p.indent <= 3 {
			rest := p.line[p.nextNonspace:]
			n := 0
			for n < len(rest) && rest[n] == ':' {
				n++
			}
			if n >= b.fenceLen && strings.Trim(rest[n:], " \t") == "" {
				b.closed = true
				b.lastLineEnd = p.lineEnd
				eof, eofAt := p.eof, p.eofAt
				p.eof, p.eofAt = true, p.lineStart
				for p.tip != b {
					p.finalize(p.tip)
				}
				p.eof, p.eofAt = eof, eofAt
				p.finalize(b)
				return 2
			}
		}
		for i := 0; i < b.fenceIndent && (p.peek(p.offset) == ' ' || p.peek(p.offset) == '\t'); i++ {
			p.advanceOffset(1, true)
		}
		b.lastLineEnd = p.lineEnd
		return 0
	case kindCode:
		if b.fenced {
			rest := p.line[p.nextNonspace:]
			if p.indent <= 3 && len(rest) > 0 && rest[0] == b.fenceChar {
				n := 0
				for n < len(rest) && rest[n] == b.fenceChar {
					n++
				}
				if n >= b.fenceLen && strings.Trim(rest[n:], " \t") == "" {
					b.closed = true
					b.lastLineEnd = p.lineEnd
					p.finalize(b)
					return 2
				}
			}
			for i := b.fenceIndent; i > 0 && (p.peek(p.offset) == ' ' || p.peek(p.offset) == '\t'); i-- {
				p.advanceOffset(1, true)
			}
			b.lastLineEnd = p.lineEnd
			return 0
		}
		if b.lazy {
			return 1
		}
		if p.indent >= 4 {
			p.advanceOffset(4, true)
			b.lastLineEnd = p.lineEnd
		} else if p.blank {
			p.advanceNextNonspace()
		} else {
			return 1
		}
		return 0
	case kindHTML:
		if p.blank && (b.htmlType == 6 || b.htmlType == 7) {
			return 1
		}
		return 0
	case kindParagraph:
		if p.blank {
			return 1
		}
		return 0
	case kindTable:
		if p.blank {
			return 1
		}
		return 0
	}
	// Headings, thematic breaks and leaf directives are one line.
	return 1
}

// continueDescription is micromark-extension-definition-list's continuation
// of a description.
func (p *parser) continueDescription(b *node) int {
	if p.blank {
		if b.further == nil && b.initialBlank {
			t := true
			b.further = &t
		}
		return 0
	}
	cond := p.peek(p.offset) != ' ' && p.peek(p.offset) != '\t'
	if b.further != nil {
		cond = *b.further
	}
	b.further = nil
	b.initialBlank = false
	if cond || p.indent < b.size {
		return 1
	}
	p.advanceOffset(b.size, true)
	return 0
}

type blockStart func(p *parser, container *node) int

var blockStarts = []blockStart{
	startBlockquote,
	startATXHeading,
	startFencedCode,
	startHTMLBlock,
	startSetextHeading,
	startTable,
	startThematicBreak,
	startListItem,
	startDescription,
	startContainerDirective,
	startLeafDirective,
	startIndentedCode,
}

func startBlockquote(p *parser, _ *node) int {
	if p.indented || p.peek(p.nextNonspace) != '>' {
		return 0
	}
	p.advanceNextNonspace()
	p.advanceOffset(1, false)
	if c := p.peek(p.offset); c == ' ' || c == '\t' {
		p.advanceOffset(1, true)
	}
	p.closeForContainer()
	b := p.addChild(kindBlockquote, p.nextNonspace)
	b.lastLineEnd = p.lineEnd
	return 1
}

var (
	reATXHeading      = regexp.MustCompile(`^#{1,6}(?:[ \t]+|$)`)
	reATXClosing      = regexp.MustCompile(`(?:^|[ \t]+)#+[ \t]*$`)
	reCodeFence       = regexp.MustCompile("^(?:`{3,}|~{3,})")
	reSetextHeading   = regexp.MustCompile(`^(?:=+|-+)[ \t]*$`)
	reThematicBreak   = regexp.MustCompile(`^(?:(?:\*[ \t]*){3,}|(?:_[ \t]*){3,}|(?:-[ \t]*){3,})$`)
	reBulletMarker    = regexp.MustCompile(`^[*+-]`)
	reOrderedMarker   = regexp.MustCompile(`^(\d{1,9})([.)])`)
	reTableDelimiters = regexp.MustCompile(`^\|?[ \t]*:?-+:?[ \t]*(?:\|[ \t]*:?-+:?[ \t]*)*\|?[ \t]*$`)
)

func startATXHeading(p *parser, _ *node) int {
	rest := p.line[p.nextNonspace:]
	m := reATXHeading.FindString(rest)
	if p.indented || m == "" {
		return 0
	}
	p.advanceNextNonspace()
	p.closeUnmatchedBlocks()
	h := p.addChild(kindHeading, p.nextNonspace)
	content := strings.TrimRight(rest[len(m):], " \t")
	if loc := reATXClosing.FindStringIndex(content); loc != nil {
		content = content[:loc[0]]
	}
	from := p.lineStart + p.nextNonspace + len(m)
	h.lines = []span{{from, from + len(content)}}
	h.lastLineEnd = p.lineEnd
	p.advanceOffset(len(p.line)-p.offset, false)
	return 2
}

func startFencedCode(p *parser, _ *node) int {
	rest := p.line[p.nextNonspace:]
	m := reCodeFence.FindString(rest)
	if p.indented || m == "" || (m[0] == '`' && strings.Contains(rest[len(m):], "`")) {
		return 0
	}
	p.closeUnmatchedBlocks()
	c := p.addChild(kindCode, p.nextNonspace)
	c.fenced = true
	c.fenceChar = m[0]
	c.fenceLen = len(m)
	c.fenceIndent = p.indent
	c.lastLineEnd = p.lineEnd
	p.advanceNextNonspace()
	p.advanceOffset(len(p.line)-p.offset, false)
	return 2
}

const (
	htmlTagName     = `[A-Za-z][A-Za-z0-9-]*`
	htmlAttribute   = `(?:\s+[a-zA-Z_:][a-zA-Z0-9:._-]*(?:\s*=\s*(?:[^"'=<>` + "`" + `\x00-\x20]+|'[^']*'|"[^"]*"))?)`
	htmlOpenTag     = `<` + htmlTagName + htmlAttribute + `*\s*/?>`
	htmlCloseTag    = `</` + htmlTagName + `\s*>`
	htmlBlockNames6 = `address|article|aside|base|basefont|blockquote|body|caption|center|col|colgroup|dd|details|dialog|dir|div|dl|dt|fieldset|figcaption|figure|footer|form|frame|frameset|h[1-6]|head|header|hr|html|iframe|legend|li|link|main|menu|menuitem|nav|noframes|ol|optgroup|option|p|param|search|section|summary|table|tbody|td|tfoot|th|thead|title|tr|track|ul`
)

var htmlBlockOpen = []*regexp.Regexp{
	nil,
	regexp.MustCompile(`(?i)^<(?:script|pre|textarea|style)(?:\s|>|$)`),
	regexp.MustCompile(`^<!--`),
	regexp.MustCompile(`^<[?]`),
	regexp.MustCompile(`^<![A-Za-z]`),
	regexp.MustCompile(`^<!\[CDATA\[`),
	regexp.MustCompile(`(?i)^</?(?:` + htmlBlockNames6 + `)(?:\s|/?>|$)`),
	regexp.MustCompile(`(?i)^(?:` + htmlOpenTag + `|` + htmlCloseTag + `)\s*$`),
}

var htmlBlockClose = []*regexp.Regexp{
	nil,
	regexp.MustCompile(`(?i)</(?:script|pre|textarea|style)>`),
	regexp.MustCompile(`-->`),
	regexp.MustCompile(`\?>`),
	regexp.MustCompile(`>`),
	regexp.MustCompile(`\]\]>`),
}

func startHTMLBlock(p *parser, container *node) int {
	if p.indented || p.peek(p.nextNonspace) != '<' {
		return 0
	}
	rest := p.line[p.nextNonspace:]
	for t := 1; t <= 7; t++ {
		if !htmlBlockOpen[t].MatchString(rest) {
			continue
		}
		if t == 7 && (container.kind == kindParagraph || (!p.allClosed && !p.blank && p.tip.kind == kindParagraph)) {
			continue
		}
		p.closeUnmatchedBlocks()
		b := p.addChild(kindHTML, p.offset)
		b.htmlType = t
		return 2
	}
	return 0
}

func startSetextHeading(p *parser, container *node) int {
	if p.indented || container.kind != kindParagraph || !reSetextHeading.MatchString(p.line[p.nextNonspace:]) {
		return 0
	}
	// micromark has no setext heading whose text is all link reference
	// definitions: a `=` line starts a paragraph after them, and a `-`
	// line is a thematic break or goes on their paragraph.
	if s := lineStream(p.src, container.lines); definitionsOnly(s.v) {
		if p.line[p.nextNonspace] == '-' {
			return 0
		}
		from := p.lineStart + p.offset
		p.closeUnmatchedBlocks()
		p.finalize(container)
		p.advanceNextNonspace()
		p.addChild(kindParagraph, p.offset).from = from
		return 2
	}
	p.closeUnmatchedBlocks()
	container.kind = kindHeading
	container.setext = true
	container.lastLineEnd = p.lineEnd
	p.advanceOffset(len(p.line)-p.offset, false)
	return 2
}

// startTable turns a paragraph's last line into a table's head when the
// line is a delimiter row with as many cells, as micromark-extension-gfm-table
// does.
func startTable(p *parser, container *node) int {
	if p.indented || container.kind != kindParagraph {
		return 0
	}
	rest := p.line[p.nextNonspace:]
	if !reTableDelimiters.MatchString(rest) {
		return 0
	}
	// A `-` setext underline startSetextHeading refused (its text is all
	// definitions) is no table's delimiter row in micromark.
	if rest[0] == '-' && reSetextHeading.MatchString(rest) {
		return 0
	}
	head := container.lines[len(container.lines)-1]
	if len(tableCells(p.src, head)) != len(tableCells(p.src, span{p.lineStart + p.nextNonspace, p.lineEnd})) {
		return 0
	}
	p.closeUnmatchedBlocks()
	table := container
	if len(container.lines) > 1 {
		container.lines = container.lines[:len(container.lines)-1]
		p.finalize(container)
		table = p.addChild(kindTable, 0)
		table.start = head.start
	}
	table.kind = kindTable
	table.lines = []span{head, {p.lineStart + p.nextNonspace, p.lineEnd}}
	table.lastLineEnd = p.lineEnd
	p.advanceOffset(len(p.line)-p.offset, false)
	return 2
}

// tableCells returns the spans of a table row's cells, trimmed.
func tableCells(src string, row span) []span {
	s := src[row.start:row.end]
	from, to := 0, len(s)
	for from < to && (s[from] == ' ' || s[from] == '\t') {
		from++
	}
	for to > from && (s[to-1] == ' ' || s[to-1] == '\t') {
		to--
	}
	if from < to && s[from] == '|' {
		from++
	}
	if to > from && s[to-1] == '|' && (to-2 < from || s[to-2] != '\\') {
		to--
	}
	var cells []span
	start := from
	for i := from; i <= to; i++ {
		if i < to && s[i] == '\\' {
			i++
			continue
		}
		if i == to || s[i] == '|' {
			a, b := start, i
			for a < b && (s[a] == ' ' || s[a] == '\t') {
				a++
			}
			for b > a && (s[b-1] == ' ' || s[b-1] == '\t') {
				b--
			}
			cells = append(cells, span{row.start + a, row.start + b})
			start = i + 1
		}
	}
	return cells
}

func startThematicBreak(p *parser, _ *node) int {
	if p.indented || !reThematicBreak.MatchString(p.line[p.nextNonspace:]) {
		return 0
	}
	p.closeUnmatchedBlocks()
	b := p.addChild(kindThematicBreak, p.nextNonspace)
	b.lastLineEnd = p.lineEnd
	p.advanceOffset(len(p.line)-p.offset, false)
	return 2
}

func startListItem(p *parser, container *node) int {
	if p.indented && container.kind != kindList {
		return 0
	}
	data, ok := p.parseListMarker(container)
	if !ok {
		return 0
	}
	p.closeForContainer()
	if p.tip.kind != kindList || !listsMatch(p.tip.list, data) {
		l := p.addChild(kindList, p.nextNonspace)
		l.list = data
	} else {
		p.endClosed()
	}
	item := p.addChild(kindItem, p.nextNonspace)
	item.list = data
	item.lastLineEnd = p.lineEnd
	return 1
}

func listsMatch(a, b listData) bool {
	return a.ordered == b.ordered && a.delim == b.delim && a.bullet == b.bullet
}

// interrupting says whether a block starting on the line would interrupt
// the open paragraph, indented code or table, as micromark has it.
func (p *parser) interrupting(container *node) bool {
	if container.kind == kindParagraph || container.kind == kindTable {
		return true
	}
	return p.oldtip.parent == container && p.oldtip.kind == kindCode && !p.oldtip.fenced && p.oldtip.open
}

func (p *parser) parseListMarker(container *node) (listData, bool) {
	rest := p.line[p.nextNonspace:]
	data := listData{markerOffset: p.indent}
	if p.indent >= 4 {
		return data, false
	}
	var marker string
	if m := reBulletMarker.FindString(rest); m != "" {
		marker = m
		data.bullet = m[0]
	} else if m := reOrderedMarker.FindStringSubmatch(rest); m != nil && (!p.interrupting(container) || m[1] == "1") {
		marker = m[0]
		data.ordered = true
		data.delim = m[2][0]
	} else {
		return data, false
	}
	if c := p.peek(p.nextNonspace + len(marker)); c != 0 && c != ' ' && c != '\t' {
		return data, false
	}
	if p.interrupting(container) && strings.Trim(rest[len(marker):], " \t") == "" {
		return data, false
	}
	p.advanceNextNonspace()
	p.advanceOffset(len(marker), true)
	spacesStartCol, spacesStartOffset := p.column, p.offset
	for {
		p.advanceOffset(1, true)
		c := p.peek(p.offset)
		if p.column-spacesStartCol >= 5 || (c != ' ' && c != '\t') {
			break
		}
	}
	blankItem := p.offset >= len(p.line)
	spaces := p.column - spacesStartCol
	if spaces >= 5 || spaces < 1 || blankItem {
		data.padding = len(marker) + 1
		p.column, p.offset = spacesStartCol, spacesStartOffset
		if c := p.peek(p.offset); c == ' ' || c == '\t' {
			p.advanceOffset(1, true)
		}
	} else {
		data.padding = len(marker) + spaces
	}
	return data, true
}

// startDescription starts a definition description, `: …`, after its term
// (a paragraph or table at most one blank line before) or after another
// description, as micromark-extension-definition-list does.
func startDescription(p *parser, container *node) int {
	if p.indent > 3 || p.peek(p.nextNonspace) != ':' {
		return 0
	}
	// micromark-extension-definition-list doesn't look past a list item's
	// indent for the term, so a list item can't hold a definition list
	// (unless a container directive in it does).
	for b := container; b != nil && b.kind != kindContainerDirective; b = b.parent {
		if b.kind == kindItem {
			return 0
		}
	}
	after := p.nextNonspace + 1
	last := container.lastChild()
	term := false
	switch {
	case last != nil && last.kind == kindDescription && last.open:
	case container.kind == kindParagraph || container.kind == kindTable:
	case last != nil && !last.open && (last.kind == kindParagraph || last.kind == kindTable) && container.blanks <= 1:
	default:
		if term = !p.allClosed && p.tip.kind == kindParagraph && p.lazyAllowed(); !term {
			return 0
		}
	}
	spaces := 0
	for after+spaces < len(p.line) && p.line[after+spaces] == ' ' {
		spaces++
	}
	blank := strings.Trim(p.line[after:], " \t") == ""
	var size int
	switch {
	case blank:
		size = p.indent + 2
	case spaces >= 1 && spaces <= 4:
		size = p.indent + 1 + spaces
	case spaces > 4:
		size = p.indent + 2
	default:
		return 0
	}
	if term {
		// The term is in a container the line doesn't continue: micromark
		// closes it, finds no term after all, and the line is a paragraph.
		p.closeForContainer()
		return 0
	}
	p.closeForContainer()
	d := p.addChild(kindDescription, p.nextNonspace)
	d.size = size
	d.initialBlank = blank
	p.advanceNextNonspace()
	p.advanceOffset(1, false)
	if !blank {
		p.advanceOffset(min(spaces, size-p.indent-1), true)
	}
	d.start = p.lineStart + p.offset
	return 1
}

func startContainerDirective(p *parser, _ *node) int {
	rest := p.line[p.nextNonspace:]
	if p.indented || !strings.HasPrefix(rest, ":::") {
		return 0
	}
	d, ok := openingFence(p.src, p.lineStart+p.nextNonspace, p.lineEnd, true)
	if !ok {
		return 0
	}
	p.closeUnmatchedBlocks()
	c := p.addChild(kindContainerDirective, p.nextNonspace)
	c.name, c.attrs, c.fenceLen = d.name, d.attrs, d.colons
	c.fenceIndent = p.indent
	c.lastLineEnd = p.lineEnd
	if d.label != nil {
		c.children = append(c.children, &node{
			kind: kindParagraph, parent: c, isLabel: true,
			start: d.label.start - 1, end: d.label.end + 1,
			lines: []span{*d.label},
		})
	}
	p.advanceOffset(len(p.line)-p.offset, false)
	return 1
}

func startLeafDirective(p *parser, _ *node) int {
	rest := p.line[p.nextNonspace:]
	if p.indented || !strings.HasPrefix(rest, "::") {
		return 0
	}
	d, ok := openingFence(p.src, p.lineStart+p.nextNonspace, p.lineEnd, false)
	if !ok {
		return 0
	}
	p.closeUnmatchedBlocks()
	l := p.addChild(kindLeafDirective, p.nextNonspace)
	l.name, l.attrs, l.label = d.name, d.attrs, d.label
	l.lastLineEnd = p.lineEnd
	p.advanceOffset(len(p.line)-p.offset, false)
	return 2
}

func startIndentedCode(p *parser, _ *node) int {
	if !p.indented || p.tip.kind == kindParagraph || p.blank {
		return 0
	}
	from := p.offset
	p.advanceOffset(4, true)
	lazy := false
	for b := p.oldtip; !p.allClosed && b != nil && b != p.lastMatched; b = b.parent {
		lazy = lazy || b.kind == kindBlockquote || b.kind == kindItem || b.kind == kindDescription
	}
	p.closeUnmatchedBlocks()
	c := p.addChild(kindCode, from)
	c.lazy = lazy
	c.lastLineEnd = p.lineEnd
	return 2
}

// group gathers each run of terms and descriptions into a definition list,
// as the syntax tree has them, throughout the tree.
func group(n *node) {
	var out []*node
	for i := 0; i < len(n.children); i++ {
		c := n.children[i]
		group(c)
		if c.kind != kindDescription {
			out = append(out, c)
			continue
		}
		var list *node
		if k := len(out); k > 0 && out[k-1].kind == kindDefList {
			list = out[k-1]
		} else {
			list = &node{kind: kindDefList, parent: n, start: c.start}
			if k > 0 && (out[k-1].kind == kindParagraph || out[k-1].kind == kindTable) {
				term := out[k-1]
				// A term after a description joins its list.
				if k > 1 && out[k-2].kind == kindDefList {
					list = out[k-2]
					out = out[:k-1]
				} else {
					out[k-1] = list
					list.start = term.start
					if term.kind == kindParagraph {
						list.start = term.from
					}
				}
				list.children = append(list.children, term)
			} else {
				out = append(out, list)
			}
		}
		if k := len(list.children); k > 0 && list.children[k-1].kind == kindDescription {
			// A description runs to the next one's start.
			list.children[k-1].end = c.start
		}
		list.children = append(list.children, c)
		list.end = c.end
	}
	n.children = out
}

// splitDefinitions splits the link reference definitions at the start of
// each paragraph (or setext heading's text) off into blocks of their own, as
// micromark has them; a paragraph of only definitions goes.
func splitDefinitions(n *node, src string) {
	var out []*node
	for _, c := range n.children {
		splitDefinitions(c, src)
		if c.kind != kindParagraph && !(c.kind == kindHeading && c.setext) || c.isLabel || len(c.lines) == 0 {
			out = append(out, c)
			continue
		}
		s := lineStream(src, c.lines)
		found, rest := definitions(s.v, nil)
		if len(found) == 0 {
			out = append(out, c)
			continue
		}
		for _, d := range found {
			out = append(out, &node{kind: kindDefinition, parent: n, start: s.at(d.at.start), end: s.end(d.at.end), def: &d})
		}
		if strings.TrimSpace(s.v[rest:]) == "" {
			continue
		}
		at := s.at(rest)
		var lines []span
		for _, l := range c.lines {
			if l.end < at {
				continue
			}
			if len(lines) == 0 {
				c.from = l.start
				l.start = at
			}
			lines = append(lines, l)
		}
		c.lines = lines
		// micromark's heading still starts where its definitions do.
		if !c.setext {
			c.start = at
		}
		out = append(out, c)
	}
	n.children = out
}

// definitionsOnly says whether a paragraph's text v is all link reference
// definitions.
func definitionsOnly(v string) bool {
	found, rest := definitions(v, nil)
	return len(found) > 0 && strings.TrimSpace(v[rest:]) == ""
}

// linkLabels adds the labels of the link reference definitions under n to
// labels, each with the offset from which text sees it, as parseText has
// them.
func linkLabels(n *node, from int, labels map[string]int) {
	for _, c := range n.children {
		if c.kind == kindDefinition {
			if old, dup := labels[c.def.label]; !dup || from < old {
				labels[c.def.label] = from
			}
		}
		at := from
		if c.kind == kindContainerDirective {
			at = c.start
		}
		linkLabels(c, at, labels)
	}
}

// inlines finds the text directives in every block that holds text.
func (p *parser) inlines(n *node) {
	for _, c := range n.children {
		switch c.kind {
		case kindParagraph, kindHeading:
			if c.kind == kindParagraph && n.kind == kindItem && n.children[0] == c {
				p.taskItem(c)
			}
			c.children = append(c.children, p.scanLines(c.lines)...)
		case kindTable:
			for i, row := range c.lines {
				if i == 1 {
					continue
				}
				for _, cell := range tableCells(p.src, row) {
					c.children = append(c.children, p.scanLines([]span{cell})...)
				}
			}
		case kindLeafDirective:
			if c.label != nil {
				c.children = p.scanLines([]span{*c.label})
			}
		default:
			p.inlines(c)
		}
	}
}

var reTaskCheck = regexp.MustCompile(`^\[[ xX]\][ \t]+\S`)

// taskItem moves the start of a task list item's first paragraph past its
// check, `[ ]` or `[x]`, and the space after it, as remark-gfm does when
// text follows the check (not, say, emphasis).
func (p *parser) taskItem(para *node) {
	first := para.lines[0]
	line := p.src[first.start:first.end]
	if para.start != first.start || !reTaskCheck.MatchString(line) || strings.IndexByte("*_`[<!:~", line[4]) >= 0 {
		return
	}
	para.start += 4
}

// stream is a block's text as micromark tokenizes it: its lines without
// their container prefixes, joined by line endings, with each byte's offset
// in the page.
type stream struct {
	v   string
	pos []int
	raw []span
	// labels are the page's link labels, for scan's image references.
	labels map[string]int
}

func (p *parser) scanLines(lines []span) []*node {
	if len(lines) == 0 {
		return nil
	}
	var b strings.Builder
	var pos []int
	for i, l := range lines {
		if i > 0 {
			b.WriteByte('\n')
			pos = append(pos, lines[i-1].end)
		}
		b.WriteString(p.src[l.start:l.end])
		for o := l.start; o < l.end; o++ {
			pos = append(pos, o)
		}
	}
	pos = append(pos, lines[len(lines)-1].end)
	s := &stream{v: b.String(), pos: pos, labels: p.labels}
	return s.scan(0, len(s.v))
}

// at returns the page offset of v's byte i; end returns the page offset just
// after the span of v ending at i.
func (s *stream) at(i int) int { return s.pos[i] }
func (s *stream) end(i int) int {
	if i == 0 {
		return s.pos[0]
	}
	return s.pos[i-1] + 1
}

var (
	reAutolink = regexp.MustCompile(`^<[A-Za-z][A-Za-z0-9.+-]{1,31}:[^<>\x00-\x20]*>`)
	reEmail    = regexp.MustCompile(`^<[a-zA-Z0-9.!#$%&'*+/=?^_` + "`" + `{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*>`)
	reHTMLText = regexp.MustCompile(`^(?:` + htmlOpenTag + `|` + htmlCloseTag + `|<!-->|<!--->|<!--[\s\S]*?-->|<\?[\s\S]*?\?>|<![A-Za-z][^>]*>|<!\[CDATA\[[\s\S]*?\]\]>)`)
)

// opener is a link's or image's opening bracket in a stream.
type opener struct {
	at    int
	image bool
	// after says a bracket opened after it; found counts the directives
	// found before it.
	after bool
	found int
}

// scan returns the text directives in v[from:to], parsed as one stream of
// text, and notes the spans that aren't text in raw. An image's text is its
// alt, a string, so it has no directives.
func (s *stream) scan(from, to int) []*node {
	var out []*node
	escaped := false
	var open []opener
	push := func(at int, image bool) {
		if k := len(open); k > 0 {
			open[k-1].after = true
		}
		open = append(open, opener{at: at, image: image, found: len(out)})
	}
	for i := from; i < to; {
		c := s.v[i]
		switch c {
		case '!':
			if i+1 < to && s.v[i+1] == '[' {
				push(i, true)
				i += 2
				escaped = false
				continue
			}
		case '[':
			push(i, false)
		case ']':
			if k := len(open); k > 0 {
				o := open[k-1]
				open = open[:k-1]
				if e, ok := linkResource(s.v[:to], i+1); ok {
					s.raw = append(s.raw, span{s.at(i + 1), s.end(e)})
					if o.image {
						out = out[:o.found]
					}
					i = e
					escaped = false
					continue
				}
				if e, ok := s.imageReference(o, i, to); ok {
					out = out[:o.found]
					i = e
					escaped = false
					continue
				}
			}
		case 'h', 'w', 'H', 'W':
			if e := autolinkLiteral(s.v[:to], i, from); e > i {
				s.raw = append(s.raw, span{s.at(i), s.end(e)})
				i = e
				escaped = false
				continue
			}
		case '\\':
			if i+1 < to && isASCIIPunct(s.v[i+1]) {
				i += 2
				escaped = true
				continue
			}
		case '`':
			n := 1
			for i+n < to && s.v[i+n] == '`' {
				n++
			}
			if j := closingTicks(s.v[:to], i+n, n); j >= 0 {
				s.raw = append(s.raw, span{s.at(i), s.end(j + n)})
				i = j + n
			} else {
				i += n
			}
			escaped = false
			continue
		case '<':
			rest := s.v[i:to]
			m := reAutolink.FindString(rest)
			if m == "" {
				m = reEmail.FindString(rest)
			}
			if m == "" {
				m = reHTMLText.FindString(rest)
			}
			if m != "" {
				s.raw = append(s.raw, span{s.at(i), s.end(i + len(m))})
				i += len(m)
				escaped = false
				continue
			}
		case ':':
			if i == from || s.v[i-1] != ':' || escaped {
				if d, end := s.textDirective(i, to); d != nil {
					out = append(out, d)
					i = end
					escaped = false
					continue
				}
			}
		}
		escaped = false
		i++
	}
	return out
}

// imageReference returns the end of an image's reference, `[label]`, `[]`
// or none, after its text closes at v[i], when a definition the image sees
// matches it.
func (s *stream) imageReference(o opener, i, to int) (int, bool) {
	if !o.image {
		return 0, false
	}
	v := s.v[:to]
	n := linkLabel(v, i+1)
	label := ""
	switch {
	case n > 2:
		label = v[i+2 : i+n]
	case !o.after:
		label = v[o.at+2 : i]
	}
	if label == "" {
		return 0, false
	}
	if from, ok := s.labels[normalizeLabel(label)]; !ok || from > s.at(o.at) {
		return 0, false
	}
	return i + 1 + n, true
}

// linkResource returns the end of a link's resource, `(destination
// "title")`, starting at v[i], as CommonMark parses one.
func linkResource(v string, i int) (int, bool) {
	if i >= len(v) || v[i] != '(' {
		return 0, false
	}
	i = skipLinkSpace(v, i+1)
	if i < len(v) && v[i] == '<' {
		for i++; i < len(v) && v[i] != '>'; i++ {
			if v[i] == '\n' || v[i] == '<' {
				return 0, false
			}
			if v[i] == '\\' && i+1 < len(v) {
				i++
			}
		}
		if i >= len(v) {
			return 0, false
		}
		i++
	} else {
		depth := 0
		for ; i < len(v); i++ {
			c := v[i]
			if c <= ' ' {
				break
			}
			if c == '\\' && i+1 < len(v) && isASCIIPunct(v[i+1]) {
				i++
				continue
			}
			if c == '(' {
				depth++
				if depth > 32 {
					return 0, false
				}
			} else if c == ')' {
				if depth == 0 {
					break
				}
				depth--
			}
		}
	}
	j := skipLinkSpace(v, i)
	if j > i && j < len(v) && (v[j] == '"' || v[j] == '\'' || v[j] == '(') {
		closer := v[j]
		if closer == '(' {
			closer = ')'
		}
		for j++; j < len(v) && v[j] != closer; j++ {
			if v[j] == '\\' && j+1 < len(v) {
				j++
			}
		}
		if j >= len(v) {
			return 0, false
		}
		i = skipLinkSpace(v, j+1)
	} else {
		i = j
	}
	if i < len(v) && v[i] == ')' {
		return i + 1, true
	}
	return 0, false
}

func skipLinkSpace(v string, i int) int {
	for i < len(v) && (v[i] == ' ' || v[i] == '\t' || v[i] == '\n' || v[i] == '\r') {
		i++
	}
	return i
}

// autolinkLiteral returns the end of a GFM autolink literal (http://,
// https:// or www.) starting at v[i], or i.
func autolinkLiteral(v string, i, from int) int {
	if i > from {
		// micromark-extension-gfm-autolink-literal's previousProtocol and
		// previousWww.
		c := v[i-1]
		www := v[i] == 'w' || v[i] == 'W'
		if www && strings.IndexByte(" \t\n\r*_~([]", c) < 0 || !www && (c|0x20 >= 'a' && c|0x20 <= 'z') {
			return i
		}
	}
	rest := strings.ToLower(v[i:min(len(v), i+8)])
	if !strings.HasPrefix(rest, "http://") && !strings.HasPrefix(rest, "https://") && !strings.HasPrefix(rest, "www.") {
		return i
	}
	e := i
	for e < len(v) && v[e] > ' ' && v[e] != '<' {
		e++
	}
	for e > i && strings.IndexByte("?!.,:*_~)", v[e-1]) >= 0 {
		e--
	}
	return e
}

// closingTicks returns where a run of exactly n backticks starts in v at or
// after from, or -1.
func closingTicks(v string, from, n int) int {
	for i := from; i < len(v); {
		if v[i] != '`' {
			i++
			continue
		}
		m := 1
		for i+m < len(v) && v[i+m] == '`' {
			m++
		}
		if m == n {
			return i
		}
		i += m
	}
	return -1
}

func (s *stream) textDirective(i, to int) (*node, int) {
	j, ok := scanName(s.v[:to], i+1)
	if !ok || (j < to && s.v[j] == ':') {
		return nil, 0
	}
	d := &node{kind: kindTextDirective, name: s.v[i+1 : j], start: s.at(i)}
	var label *span
	if j < to && s.v[j] == '[' {
		if e, ok := scanLabel(s.v[:to], j, true); ok {
			label = &span{j + 1, e - 1}
			j = e
		}
	}
	if j < to && s.v[j] == '{' {
		if e, attrs, ok := scanAttributes(s.v[:to], j, true); ok {
			d.attrs = attrs
			j = e
		}
	}
	d.end = s.end(j)
	if label != nil {
		mark := len(s.raw)
		if label.end > label.start {
			d.label = &span{s.at(label.start), s.end(label.end)}
		} else {
			d.label = &span{s.at(label.start), s.at(label.start)}
		}
		d.children = s.scan(label.start, label.end)
		d.raw = append(d.raw, s.raw[mark:]...)
		s.raw = append(s.raw, span{d.start, d.label.start}, span{d.label.end, d.end})
	} else {
		s.raw = append(s.raw, span{d.start, d.end})
	}
	return d, j
}

// directive is a leaf or container directive's opening line.
type directive struct {
	name   string
	attrs  map[string]string
	label  *span
	colons int
}

// openingFence parses a leaf (`::`) or container (`:::`) directive's line,
// src[from:to], which must hold nothing else but whitespace.
func openingFence(src string, from, to int, container bool) (directive, bool) {
	line := src[:to]
	var d directive
	j := from
	for j < to && line[j] == ':' {
		j++
	}
	d.colons = j - from
	if container && d.colons < 3 || !container && d.colons != 2 {
		return d, false
	}
	e, ok := scanName(line, j)
	if !ok {
		return d, false
	}
	d.name = line[j:e]
	j = e
	if j < to && line[j] == '[' {
		if e, ok := scanLabel(line, j, false); ok {
			d.label = &span{j + 1, e - 1}
			j = e
		}
	}
	if j < to && line[j] == '{' {
		if e, attrs, ok := scanAttributes(line, j, false); ok {
			d.attrs = attrs
			j = e
		}
	}
	if strings.Trim(line[j:to], " \t") != "" {
		return d, false
	}
	return d, true
}

// scanName returns the end of a directive's name starting at v[i].
func scanName(v string, i int) (int, bool) {
	if i >= len(v) {
		return 0, false
	}
	r, n := utf8.DecodeRuneInString(v[i:])
	if r == '\n' || r == '\r' || isUnicodePunct(r) || isUnicodeSpace(r) {
		return 0, false
	}
	last := r
	i += n
	for i < len(v) {
		r, n = utf8.DecodeRuneInString(v[i:])
		if r == '\n' || r == '\r' || isUnicodeSpace(r) || (isUnicodePunct(r) && r != '-' && r != '_') {
			break
		}
		last = r
		i += n
	}
	if last == '-' || last == '_' {
		return 0, false
	}
	return i, true
}

// scanLabel returns the end (after `]`) of a directive's label starting at
// v[i] == '[': brackets balanced, as micromark-extension-directive's label.
func scanLabel(v string, i int, eol bool) (int, bool) {
	i++
	if i < len(v) && v[i] == ']' {
		return i + 1, true
	}
	balance := 0
	for i < len(v) {
		switch c := v[i]; c {
		case '[':
			balance++
			if balance > 32 {
				return 0, false
			}
		case ']':
			if balance == 0 {
				return i + 1, true
			}
			balance--
		case '\n', '\r':
			if !eol {
				return 0, false
			}
		case '\\':
			if i+1 < len(v) && (v[i+1] == '[' || v[i+1] == '\\' || v[i+1] == ']') {
				i++
			}
		}
		i++
	}
	return 0, false
}

// scanAttributes parses a directive's attributes starting at v[i] == '{',
// as micromark-extension-directive and mdast-util-directive do, and returns
// the end (after `}`) and the attributes.
func scanAttributes(v string, i int, eol bool) (int, map[string]string, bool) {
	type attr struct{ name, value string }
	var list []attr
	isSpace := func(c byte) bool { return c == ' ' || c == '\t' || (eol && (c == '\n' || c == '\r')) }
	isEOL := func(c byte) bool { return c == '\n' || c == '\r' }
	at := func(j int) (rune, int) {
		if j >= len(v) {
			return -1, 0
		}
		return utf8.DecodeRuneInString(v[j:])
	}
	j := i + 1
	for {
		for j < len(v) && isSpace(v[j]) {
			j++
		}
		r, n := at(j)
		switch {
		case r == '#' || r == '.':
			name := "id"
			if r == '.' {
				name = "class"
			}
			j++
			start := j
			if r, _ := at(j); r == -1 || strings.ContainsRune("\"#'.<=>`}", r) || r == ' ' || r == '\t' || r == '\n' || r == '\r' {
				return 0, nil, false
			}
			for {
				r, n := at(j)
				if r == -1 || strings.ContainsRune("\"'<=>`", r) {
					return 0, nil, false
				}
				if r == '#' || r == '.' || r == '}' || r == ' ' || r == '\t' || r == '\n' || r == '\r' {
					break
				}
				j += n
			}
			list = append(list, attr{name, decodeEntities(v[start:j])})
			continue
		case r == -1 || r == '\n' || r == '\r' || isUnicodeSpace(r) || (isUnicodePunct(r) && r != '-' && r != '_'):
			if r == '}' {
				end := j + 1
				out := map[string]string{}
				for _, a := range list {
					if a.name == "class" && out["class"] != "" {
						out["class"] += " " + a.value
					} else {
						out[a.name] = a.value
					}
				}
				return end, out, true
			}
			return 0, nil, false
		}
		// A name.
		start := j
		j += n
		for {
			r, n := at(j)
			if r == -1 || r == '\n' || r == '\r' || isUnicodeSpace(r) || (isUnicodePunct(r) && r != '-' && r != '.' && r != ':' && r != '_') {
				break
			}
			j += n
		}
		name := v[start:j]
		for j < len(v) && isSpace(v[j]) {
			j++
		}
		if j >= len(v) || v[j] != '=' {
			list = append(list, attr{name, ""})
			continue
		}
		j++
		for j < len(v) && isSpace(v[j]) {
			j++
		}
		if j >= len(v) || strings.IndexByte("<=>`}", v[j]) >= 0 || (!eol && isEOL(v[j])) {
			return 0, nil, false
		}
		if q := v[j]; q == '"' || q == '\'' {
			k := strings.IndexByte(v[j+1:], q)
			if k < 0 {
				return 0, nil, false
			}
			value := v[j+1 : j+1+k]
			if !eol && strings.ContainsAny(value, "\n\r") {
				return 0, nil, false
			}
			list = append(list, attr{name, decodeEntities(value)})
			j += k + 2
			if j < len(v) && v[j] != '}' && !isSpace(v[j]) {
				return 0, nil, false
			}
			continue
		}
		start = j
		for {
			if j >= len(v) || strings.IndexByte("\"'<=>`", v[j]) >= 0 {
				return 0, nil, false
			}
			if v[j] == '}' || v[j] == ' ' || v[j] == '\t' || isEOL(v[j]) {
				break
			}
			j++
		}
		list = append(list, attr{name, decodeEntities(v[start:j])})
	}
}

var reEntity = regexp.MustCompile(`&(?:#[0-9]{1,7}|#[xX][0-9a-fA-F]{1,6}|[A-Za-z][A-Za-z0-9]{1,31});`)

// decodeEntities decodes the character references in an attribute's value.
func decodeEntities(s string) string {
	if !strings.Contains(s, "&") {
		return s
	}
	return reEntity.ReplaceAllStringFunc(s, html.UnescapeString)
}

func isASCIIPunct(c byte) bool {
	return c >= '!' && c <= '/' || c >= ':' && c <= '@' || c >= '[' && c <= '`' || c >= '{' && c <= '~'
}

// isUnicodePunct is micromark's unicodePunctuation: P and S categories.
func isUnicodePunct(r rune) bool {
	if r < 0x80 {
		return r >= 0 && isASCIIPunct(byte(r))
	}
	return unicode.IsPunct(r) || unicode.IsSymbol(r)
}

// isUnicodeSpace is micromark's unicodeWhitespace: Zs, tab, line endings and
// form feed.
func isUnicodeSpace(r rune) bool {
	return r == '\t' || r == '\n' || r == '\r' || r == '\f' || unicode.Is(unicode.Zs, r)
}

// lineOf returns the 1-based line of offset in src.
func lineOf(starts []int, offset int) int {
	return sort.SearchInts(starts, offset+1)
}

// lineStarts returns where each line of src starts. A line ends at \n, \r\n
// or a lone \r, as micromark has it.
func lineStarts(src string) []int {
	starts := []int{0}
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' || src[i] == '\r' && (i+1 == len(src) || src[i+1] != '\n') {
			starts = append(starts, i+1)
		}
	}
	return starts
}
