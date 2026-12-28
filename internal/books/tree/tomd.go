package tree

// tomd.go: ToMarkdown writes a page in cove's house style, with optional
// {#id} tags (books-tree.md, "The Markdown form").

import (
	"path"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MarkdownOptions tunes ToMarkdown (books-tree.md, "The Markdown form").
type MarkdownOptions struct {
	// IDs writes a {#id} tag on every block, in the place FromMarkdown reads it.
	IDs bool
	// Links returns the relative path, with #slug, that reaches a page or one
	// of its nodes, for converting a project's old Markdown books
	// (RelativeLinks). A page: href it can't resolve is written as it is. When
	// Links is nil, a link to a heading on the page is #slug and any other
	// page: href is written as it is.
	Links func(pageID, nodeID string) (string, bool)
	// Marks renders the page's changes as text, from the overlay's page of the
	// same id (books-edits.md, "Marking a goal tree"). Nil renders the plain
	// goal: old blocks and del runs left out, ins runs as plain text.
	Marks *Overlay
	// FilePath is the page's file's path in its book, for converting a
	// project's old Markdown books: an image's src and a link's file path are
	// written relative to it, as such a file reads them (FromMarkdownFile).
	// When it is "", they are written from the book's root, as stored.
	FilePath string
}

// ToMarkdown writes p as Markdown in cove's house style (books-tree.md,
// "The Markdown form"). Text is escaped only where it would otherwise parse as
// markup or as an id tag, so FromMarkdown reads back the same tree.
func ToMarkdown(p *Page, o MarkdownOptions) string {
	var pageMark string
	if o.Marks != nil {
		if q := o.Marks.Pages[p.ID]; q != nil {
			p = q
		}
		pageMark = pageMarkOf(p)
	} else if hasOverlay(p.Doc) {
		var gone bool
		if p, gone = plainGoal(p); gone {
			return ""
		}
	}
	w := &writer{p: p, o: o}
	var out []string
	if len(p.Front) > 0 {
		out = w.front()
	}
	var body []string
	if p.Doc != nil {
		body = w.blocks(p.Doc.Content, false, "")
	}
	// A leading rule would read back as front matter.
	if len(p.Front) == 0 && len(body) > 0 && body[0] == "---" {
		body[0] = "***"
	}
	if len(out) > 0 && len(body) > 0 {
		out = append(out, "")
	}
	out = append(out, body...)
	if pageMark != "" {
		out = append([]string{pageMark}, out...)
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, "\n") + "\n"
}

type writer struct {
	p     *Page
	o     MarkdownOptions
	slugs map[string]string // p's heading slugs by node id, once a link needs them
}

var mapLike = regexp.MustCompile(`^[^\s:]+:( |$)`)

func (w *writer) front() []string {
	out := []string{"---"}
	indent := func(v string) []string {
		var ls []string
		for _, l := range strings.Split(v, "\n") {
			if l != "" {
				l = "  " + l
			}
			ls = append(ls, l)
		}
		return ls
	}
	for _, f := range w.p.Front {
		first, _, _ := strings.Cut(f.Value, "\n")
		switch {
		case f.Value == "":
			out = append(out, f.Key+":")
		case strings.HasPrefix(f.Value, "- ") || mapLike.MatchString(first):
			out = append(out, f.Key+":")
			out = append(out, indent(f.Value)...)
		default:
			ls := indent(f.Value)
			ls[0] = f.Key + ": " + strings.TrimPrefix(ls[0], "  ")
			out = append(out, ls...)
		}
	}
	return append(out, "---")
}

// ---- blocks ----

func boolAttr(n *Node, key string, def bool) bool {
	if b, ok := n.Attr(key).(bool); ok {
		return b
	}
	return def
}

func startOf(n *Node) int {
	if n.Attr("start") == nil {
		return 1
	}
	return n.AttrInt("start")
}

// commentTagged are the blocks whose id goes in a tag comment before them.
func commentTagged(typ string) bool {
	switch typ {
	case TypeBulletList, TypeOrderedList, TypeTable, TypeDefinitionList, TypeHorizontalRule, TypeHTMLBlock:
		return true
	}
	return false
}

// interrupts reports whether n's first line can end a paragraph above it.
func (w *writer) interrupts(n *Node) bool {
	if w.o.IDs && n.ID() != "" && commentTagged(n.Type) {
		return true
	}
	switch n.Type {
	case TypeBulletList, TypeCodeBlock, TypeDiagram, TypeBlockquote, TypeHeading, TypeNote, TypeInternal:
		return true
	case TypeOrderedList:
		return startOf(n) == 1
	case TypeHTMLBlock:
		return htmlInterrupts(n.AttrString("raw"))
	}
	return false
}

// htmlBlockTags are the tag names that start a CommonMark HTML block of type 6.
var htmlBlockTags = map[string]bool{}

func init() {
	for _, t := range strings.Fields(`address article aside base basefont blockquote body caption center col
		colgroup dd details dialog dir div dl dt fieldset figcaption figure footer form frame frameset
		h1 h2 h3 h4 h5 h6 head header hr html iframe legend li link main menu menuitem nav noframes ol
		optgroup option p param search section summary table tbody td tfoot th thead title tr track ul`) {
		htmlBlockTags[t] = true
	}
}

// htmlInterrupts reports whether raw starts a CommonMark HTML block of type 1
// to 6, the types that can interrupt a paragraph.
func htmlInterrupts(raw string) bool {
	low := strings.ToLower(raw)
	for _, p := range []string{"<!--", "<?", "<![cdata["} {
		if strings.HasPrefix(low, p) {
			return true
		}
	}
	if len(low) > 2 && low[1] == '!' && low[2] >= 'a' && low[2] <= 'z' {
		return low[0] == '<'
	}
	if !strings.HasPrefix(low, "<") {
		return false
	}
	name := strings.TrimPrefix(low[1:], "/")
	end := 0
	for end < len(name) && (name[end] >= 'a' && name[end] <= 'z' || name[end] >= '0' && name[end] <= '9') {
		end++
	}
	rest := name[end:]
	tag := name[:end]
	ends := func(cs ...string) bool {
		if rest == "" || rest[0] == ' ' || rest[0] == '\t' || rest[0] == '\n' || rest[0] == '>' {
			return true
		}
		for _, c := range cs {
			if strings.HasPrefix(rest, c) {
				return true
			}
		}
		return false
	}
	switch {
	case !strings.HasPrefix(low, "</") && (tag == "script" || tag == "pre" || tag == "style" || tag == "textarea"):
		return ends()
	case htmlBlockTags[tag]:
		return ends("/>")
	}
	return false
}

// endsOpen reports whether n ends in something a following line could continue:
// a paragraph (or a table or HTML block), possibly inside a container, by lazy continuation.
func endsOpen(n *Node) bool {
	last := func(kids []*Node) bool { return len(kids) > 0 && endsOpen(kids[len(kids)-1]) }
	switch n.Type {
	case TypeParagraph, TypeImage, TypeTable, TypeHTMLBlock, TypeDefinitionList, TypeFootnoteDefinition:
		return true
	case TypeBlockquote, TypeBulletList, TypeOrderedList, TypeListItem, TypeDefinitionDescription:
		return last(n.Content)
	}
	return false
}

func paraLike(n *Node) bool { return n.Type == TypeParagraph || n.Type == TypeImage }

// blocks writes siblings. In a tight list there is no blank line between them
// unless the next one would be read as part of the previous paragraph. lead is
// the container's own tag, written right after its marker.
func (w *writer) blocks(kids []*Node, tight bool, lead string) []string {
	var out []string
	if lead != "" && (len(kids) == 0 || !paraLike(kids[0]) || w.wrapKind(kids[0]) != "") {
		out = append(out, lead)
		if len(kids) > 0 && (!tight || !w.interrupts(kids[0])) {
			out = append(out, "")
		}
		lead = ""
	}
	run := 0 // lists of the same type directly before this one
	for i, k := range kids {
		l := ""
		if i == 0 {
			l = lead
		}
		if i > 0 {
			if kids[i-1].Type == k.Type && (k.Type == TypeBulletList || k.Type == TypeOrderedList) {
				run++
			} else {
				run = 0
			}
			if !tight || w.wrapKind(kids[i-1]) != "" || w.wrapKind(k) != "" || (endsOpen(kids[i-1]) && !w.interrupts(k)) {
				out = append(out, "")
			}
		}
		out = append(out, w.wrap(k, w.block(k, run%2 == 1, l))...)
	}
	return out
}

func (w *writer) tag(n *Node) string {
	if id := n.ID(); w.o.IDs && id != "" {
		return "{#" + id + "}"
	}
	return ""
}

func joinSp(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	}
	return a + " " + b
}

// prefix puts first before the first line and rest before the others; an empty line gets no trailing space.
func prefix(lines []string, first, rest string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		p := rest
		if i == 0 {
			p = first
		}
		if l == "" {
			out[i] = strings.TrimRight(p, " ")
		} else {
			out[i] = p + l
		}
	}
	if len(out) == 0 {
		out = []string{strings.TrimRight(first, " ")}
	}
	return out
}

func (w *writer) block(n *Node, alt bool, lead string) []string {
	var lines []string
	switch n.Type {
	case TypeHeading:
		lines = []string{w.heading(n)}
	case TypeParagraph:
		return w.paragraph(n, lead)
	case TypeImage:
		return strings.Split(joinSp(lead, joinSp(w.image(n), w.tag(n))), "\n")
	case TypeBlockquote:
		return prefix(w.blocks(n.Content, false, w.tag(n)), "> ", "> ")
	case TypeBulletList, TypeOrderedList:
		lines = w.list(n, alt)
	case TypeTable:
		lines = w.table(n)
	case TypeCodeBlock, TypeDiagram:
		return w.code(n)
	case TypeNote, TypeInternal:
		return w.container(n)
	case TypeDefinitionList:
		lines = w.defList(n)
	case TypeHorizontalRule:
		lines = []string{"---"}
	case TypeHTMLBlock:
		lines = strings.Split(n.AttrString("raw"), "\n")
	case TypeFootnoteDefinition:
		return prefix(w.blocks(n.Content, false, w.tag(n)), "[^"+n.AttrString("label")+"]: ", "    ")
	default:
		return nil
	}
	if w.o.IDs && n.ID() != "" && commentTagged(n.Type) {
		lines = append([]string{"<!-- {#" + n.ID() + "} -->"}, lines...)
	}
	return lines
}

var trailingHashes = regexp.MustCompile(`(^|[ \t])(#+)$`)

func (w *writer) heading(n *Node) string {
	t := w.inline(n.Content, inlineCtx{single: true})
	if m := trailingHashes.FindStringSubmatchIndex(t); m != nil {
		t = t[:m[4]] + `\` + t[m[4]:] // a closing run of # would be dropped
	}
	level := min(max(n.AttrInt("level"), 1), 6)
	return strings.TrimRight(joinSp(strings.Repeat("#", level), joinSp(t, w.tag(n))), " ")
}

func (w *writer) paragraph(n *Node, lead string) []string {
	t := w.inline(n.Content, inlineCtx{lineStart: true})
	return strings.Split(joinSp(lead, joinSp(t, w.tag(n))), "\n")
}

func (w *writer) list(n *Node, alt bool) []string {
	tight := boolAttr(n, "tight", true)
	ordered := n.Type == TypeOrderedList
	var out []string
	for i, it := range n.Content {
		marker := "*"
		if alt {
			marker = "-"
		}
		if ordered {
			d := "."
			if alt {
				d = ")"
			}
			marker = strconv.Itoa(startOf(n)+i) + d
		}
		box := ""
		if c, ok := it.Attr("checked").(bool); ok {
			box = "[ ] "
			if c {
				box = "[x] "
			}
		}
		body := w.blocks(it.Content, tight, joinSp(w.comment(it), w.tag(it)))
		var lines []string
		if len(body) == 0 {
			lines = []string{strings.TrimRight(marker+" "+box, " ")}
		} else {
			lines = prefix(body, marker+" ", strings.Repeat(" ", len(marker)+1))
			if box != "" {
				lines[0] = marker + " " + box + body[0]
			}
		}
		if i > 0 && !tight {
			out = append(out, "")
		}
		out = append(out, lines...)
	}
	return out
}

func (w *writer) table(n *Node) []string {
	var out []string
	for ri, row := range n.Content {
		var cells, delim []string
		for ci, c := range row.Content {
			t := w.inline(c.Content, inlineCtx{single: true, cell: true})
			if ci == 0 {
				// The row's mark goes in its first cell, after its tag, so
				// the row still reads back as a row.
				t = joinSp(joinSp(w.tag(row), w.comment(row)), t)
			}
			cells = append(cells, joinSp(t, w.tag(c)))
			if ri == 0 {
				switch c.Attr("align") {
				case "left":
					delim = append(delim, ":--")
				case "right":
					delim = append(delim, "--:")
				case "center":
					delim = append(delim, ":-:")
				default:
					delim = append(delim, "---")
				}
			}
		}
		out = append(out, "| "+strings.Join(cells, " | ")+" |")
		if ri == 0 {
			out = append(out, "| "+strings.Join(delim, " | ")+" |")
		}
	}
	return out
}

func (w *writer) code(n *Node) []string {
	var body strings.Builder
	for _, c := range n.Content {
		body.WriteString(c.Text)
	}
	lines := strings.Split(body.String(), "\n")
	if body.Len() == 0 {
		lines = nil
	}
	info := n.AttrString("language")
	if n.Type == TypeDiagram {
		info = "mermaid"
		if alt := n.AttrString("alt"); alt != "" {
			info += " " + altInfo(alt)
		}
	}
	// A backtick fence's info can't hold a backtick; a tilde fence's can.
	ch := byte('`')
	if strings.IndexByte(info, '`') >= 0 {
		ch = '~'
	}
	fence := 3
	for _, l := range lines {
		fence = max(fence, fenceRun(l, ch)+1)
	}
	f := strings.Repeat(string(ch), fence)
	out := []string{strings.TrimRight(f+fenceInfo(info, w.tag(n)), " ")}
	out = append(out, lines...)
	return append(out, f)
}

// altInfo writes a diagram's alt as the Books view's diagrams.ts altOf reads
// it: alt="…", or alt='…' when the alt holds a ". Validate reports an alt
// with both quotes, outer white space or a line break. The fence
// info's backslash escapes and character references are decoded before the
// alt is read, so a \ before ASCII punctuation (the closing quote too) and an
// & that starts a reference are written \\ and \&.
func altInfo(alt string) string {
	q := byte('"')
	if strings.IndexByte(alt, '"') >= 0 {
		q = '\''
	}
	var sb strings.Builder
	sb.WriteString("alt=")
	sb.WriteByte(q)
	for i := 0; i < len(alt); i++ {
		switch {
		case alt[i] == '\\' && (i+1 == len(alt) || strings.IndexByte(asciiPunct, alt[i+1]) >= 0):
			sb.WriteByte('\\')
		case alt[i] == '&' && infoRef.MatchString(alt[i:]):
			sb.WriteByte('\\')
		}
		sb.WriteByte(alt[i])
	}
	sb.WriteByte(q)
	return sb.String()
}

// fenceInfo is the text after a code fence: the info string, then the tag.
func fenceInfo(info, tag string) string {
	if info == "" && tag != "" {
		return " " + tag
	}
	return joinSp(info, tag)
}

// fenceRun is the run of ch that starts l after up to 3 spaces of indent: a
// fence line may be indented that far and still close a fence.
func fenceRun(l string, ch byte) int {
	i := 0
	for i < 3 && i < len(l) && l[i] == ' ' {
		i++
	}
	run := 0
	for i+run < len(l) && l[i+run] == ch {
		run++
	}
	return run
}

// colonRun is the longest run of colons at the start of a line of s, after up
// to 3 spaces of indent.
func colonRun(s string) int {
	longest := 0
	for _, l := range strings.Split(s, "\n") {
		longest = max(longest, fenceRun(l, ':'))
	}
	return longest
}

// fenceNeed is the shortest colon fence a container around n's content needs:
// longer than any container inside it, and than any line of code or HTML that
// starts with colons.
func fenceNeed(n *Node) int {
	need := 0
	switch n.Type {
	case TypeCodeBlock, TypeDiagram:
		for _, c := range n.Content {
			need = max(need, colonRun(c.Text)+1)
		}
	case TypeHTMLBlock:
		need = colonRun(n.AttrString("raw")) + 1
	}
	for _, c := range n.Content {
		k := fenceNeed(c)
		if c.Type == TypeNote || c.Type == TypeInternal {
			k = max(3, k) + 1
		}
		need = max(need, k)
	}
	return need
}

func (w *writer) container(n *Node) []string {
	inner := w.blocks(n.Content, false, "")
	colons := strings.Repeat(":", max(3, fenceNeed(n), colonLines(inner)+1))
	open := colons + n.Type
	if w.o.IDs && n.ID() != "" {
		open += "{#" + n.ID() + "}"
	}
	out := []string{open}
	out = append(out, inner...)
	return append(out, colons)
}

func (w *writer) defList(n *Node) []string {
	var out []string
	for i, k := range n.Content {
		switch k.Type {
		case TypeDefinitionTerm:
			// a term line right under a description would continue its paragraph
			if i > 0 && endsOpen(n.Content[i-1]) {
				out = append(out, "")
			}
			t := w.inline(k.Content, inlineCtx{lineStart: true})
			out = append(out, strings.Split(joinSp(w.comment(k), joinSp(t, w.tag(k))), "\n")...)
		case TypeDefinitionDescription:
			out = append(out, prefix(w.blocks(k.Content, false, joinSp(w.comment(k), w.tag(k))), ": ", "  ")...)
		}
	}
	return out
}

// image writes an image node's own text, without its tag.
func (w *writer) image(n *Node) string {
	alt, _ := n.Attr("alt").(string)
	title, _ := n.Attr("title").(string)
	src := n.AttrString("src")
	if w.o.FilePath != "" && src != "" && !scheme.MatchString(src) && !strings.HasPrefix(src, "/") && !strings.HasPrefix(src, "#") {
		src = relPath(path.Dir(w.o.FilePath), src)
	}
	return "![" + escapeAlt(alt) + "](" + dest(src) + titleText(title) + ")"
}

// relPath is the path to target (under the book) from the directory dir.
func relPath(dir, target string) string {
	var from []string
	if dir != "." && dir != "" {
		from = strings.Split(dir, "/")
	}
	to := strings.Split(target, "/")
	i := 0
	for i < len(from) && i < len(to)-1 && from[i] == to[i] {
		i++
	}
	return strings.Repeat("../", len(from)-i) + strings.Join(to[i:], "/")
}

func escapeAlt(s string) string {
	var b strings.Builder
	for i, r := range s {
		switch r {
		case '\\', '[', ']', '`', '*', '_', '<', '~':
			b.WriteByte('\\')
		case '&':
			if charRef.MatchString(s[i:]) {
				b.WriteByte('\\')
			}
		case '\n':
			r = ' '
		}
		b.WriteRune(r)
	}
	return b.String()
}

func titleText(title string) string {
	if title == "" {
		return ""
	}
	var b strings.Builder
	for i, r := range title {
		switch {
		case r == '\\' || r == '"':
			b.WriteByte('\\')
		case r == '&' && charRef.MatchString(title[i:]):
			b.WriteString("&amp;") // anchors decodes references after escapes: \& won't do
			continue
		}
		b.WriteRune(r)
	}
	return ` "` + b.String() + `"`
}

var charRef = regexp.MustCompile(`^&(#[0-9]{1,7}|#[xX][0-9a-fA-F]{1,6}|[A-Za-z][A-Za-z0-9]*);`)

// dest writes a link destination.
func dest(h string) string {
	depth, bad := 0, false
	for _, r := range h {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
			bad = bad || depth < 0
		}
	}
	angle := h == "" || bad || depth != 0 || strings.ContainsAny(h, " \t\n<>")
	var b strings.Builder
	for i, r := range h {
		switch {
		case r == '\\' && (i+1 < len(h) && isPunct(rune(h[i+1])) || angle):
			b.WriteByte('\\')
		case r == '&' && charRef.MatchString(h[i:]):
			b.WriteString("&amp;") // anchors decodes references after escapes: \& won't do
			continue
		case angle && (r == '<' || r == '>'):
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	if angle {
		return "<" + b.String() + ">"
	}
	return b.String()
}

// ---- inline ----

type inlineCtx struct {
	lineStart bool // the text starts a line of its block
	single    bool // one line only: newlines become spaces (headings, cells)
	cell      bool // a table cell: | is escaped
}

func isPunct(r rune) bool {
	return r < 128 && strings.ContainsRune("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", r)
}

func isAlnum(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func hasMark(ms []Mark, m Mark) bool {
	for _, x := range ms {
		if reflect.DeepEqual(x, m) {
			return true
		}
	}
	return false
}

func withoutMark(ms []Mark, typ string) []Mark {
	var out []Mark
	for _, m := range ms {
		if m.Type != typ {
			out = append(out, m)
		}
	}
	return out
}

// writeRank is the order inline opens marks that cover the same runs,
// outermost first. It is markRank with the link moved outside strong, em and
// strike: their delimiters must touch the text to open and close next to a
// letter or digit, as in [**a**](u)b, which **[a](u)**b can't write.
var writeRank = map[string]int{
	MarkInternalPhrase: 0, MarkDirective: 1, MarkLink: 2, MarkStrong: 3, MarkEm: 4,
	MarkStrike: 5, MarkCode: 6,
}

type openMark struct {
	m     Mark
	close string
	end   int // the run it closes before
}

// inline writes inline nodes. Marks open and close as the runs need: a mark
// that a later run still carries is reopened, longest runs outermost.
func (w *writer) inline(nodes []*Node, c inlineCtx) string {
	n := len(nodes)
	eff := make([][]Mark, n) // the marks that write delimiters
	code := make([]bool, n)
	bare := make([]bool, n)
	for i, nd := range nodes {
		if nd.Type != TypeText {
			continue
		}
		ms := nd.Marks
		if hasType(ms, MarkCode) {
			code[i] = true
			ms = withoutMark(ms, MarkCode)
		}
		eff[i] = ms
	}
	for i, nd := range nodes {
		if nd.Type != TypeText || code[i] || len(eff[i]) != 1 || eff[i][0].Type != MarkLink {
			continue
		}
		l := eff[i][0]
		same := func(j int) bool { return j >= 0 && j < n && nodes[j].Type == TypeText && hasMark(eff[j], l) }
		if same(i-1) || same(i+1) {
			continue
		}
		if t, _ := l.Attrs["title"].(string); t == "" && w.bareURL(l, nd.Text) {
			bare[i] = true
			eff[i] = nil
		}
	}
	var b strings.Builder
	var stack []openMark
	runLen := func(m Mark, i int) int {
		k := 0
		for j := i; j < n && hasMark(eff[j], m); j++ {
			k++
		}
		return k
	}
	// linkTiled reports whether m is strong, em or strike and its run from i
	// is whole links: every run carries a link, and the last link ends with it.
	// It then opens inside each link, as in [*a*](u)[*b*](v)c, since
	// *[a](u)[b](v)*c can't close before the c.
	linkTiled := func(m Mark, i int) bool {
		if m.Type != MarkStrong && m.Type != MarkEm && m.Type != MarkStrike {
			return false
		}
		end := i + runLen(m, i)
		var last Mark
		for j := i; j < end; j++ {
			k := slices.IndexFunc(eff[j], func(x Mark) bool { return x.Type == MarkLink })
			if k < 0 {
				return false
			}
			last = eff[j][k]
		}
		return end == n || !hasMark(eff[end], last)
	}
	isFlank := func(m Mark) bool { return m.Type == MarkStrong || m.Type == MarkEm || m.Type == MarkStrike }
	// span is how many runs from i the mark m, opening at i, covers before it
	// closes; others are the marks opening with it. A strong, em or strike
	// that would hold a link whole and open just before its [ after a letter
	// or digit, or close just after its ) before one, ends at the link's
	// boundary instead, as in x[*a*](u)*y*: CommonMark reads neither x*[ nor
	// )*y as a delimiter. The link then goes outside, and m reopens after it.
	span := func(m Mark, i int, others []Mark) int {
		k := runLen(m, i)
		if !isFlank(m) || linkTiled(m, i) {
			return k
		}
		var prev rune
		if s := b.String(); s != "" {
			prev, _ = utf8.DecodeLastRuneInString(s)
		}
		if isAlnum(prev) {
			for _, l := range others {
				if l.Type == MarkLink {
					k = min(k, runLen(l, i))
				}
			}
		}
		e := i + k
		if e == n || nodes[e].Type != TypeText || code[e] {
			return k
		}
		if next, _ := utf8.DecodeRuneInString(nodes[e].Text); !isAlnum(next) {
			return k
		}
		li := slices.IndexFunc(eff[e-1], func(x Mark) bool { return x.Type == MarkLink })
		if li < 0 || hasMark(eff[e], eff[e-1][li]) {
			return k
		}
		start := e - 1
		for start > i && hasMark(eff[start-1], eff[e-1][li]) {
			start--
		}
		if start > i {
			k = start - i
		}
		return k
	}
	for i, nd := range nodes {
		want := eff[i]
		cut := len(stack)
		for j, o := range stack {
			if !hasMark(want, o.m) || o.end == i {
				cut = j
				break
			}
		}
		var again []Mark
		for j := len(stack) - 1; j >= cut; j-- {
			b.WriteString(stack[j].close)
			if hasMark(want, stack[j].m) {
				again = append([]Mark{stack[j].m}, again...)
			}
		}
		stack = stack[:cut]
		toOpen := again
		for _, m := range want {
			onStack := false
			for _, o := range stack {
				onStack = onStack || reflect.DeepEqual(o.m, m)
			}
			if !onStack && !hasMark(again, m) {
				toOpen = append(toOpen, m)
			}
		}
		type opening struct {
			m Mark
			k int // runs covered
		}
		opens := make([]opening, len(toOpen))
		for j, m := range toOpen {
			opens[j] = opening{m, span(m, i, toOpen)}
		}
		sort.SliceStable(opens, func(a, z int) bool {
			ma, mz := opens[a].m, opens[z].m
			if ma.Type == MarkLink && linkTiled(mz, i) {
				return true
			}
			if mz.Type == MarkLink && linkTiled(ma, i) {
				return false
			}
			la, lz := opens[a].k, opens[z].k
			if la != lz {
				return la > lz
			}
			return writeRank[ma.Type] < writeRank[mz.Type]
		})
		for _, o := range opens {
			open, closer := w.delims(o.m, nodes, code, i, o.k, b.String())
			closer = cellPipes(closer, c)
			b.WriteString(open)
			stack = append(stack, openMark{o.m, closer, i + o.k})
		}
		more := i < n-1
		switch {
		case nd.Type != TypeText:
			b.WriteString(cellPipes(w.other(nd, c), c))
		case code[i]:
			b.WriteString(codeSpan(nd.Text, c))
		case bare[i]:
			b.WriteString(cellPipes(nd.Text, c))
		default:
			s := b.String()
			var prev rune
			if s != "" {
				prev, _ = utf8.DecodeLastRuneInString(s)
			}
			start := (s == "" && c.lineStart) || prev == '\n'
			b.WriteString(escapeText(nd.Text, prev, more, start, c))
		}
	}
	for j := len(stack) - 1; j >= 0; j-- {
		b.WriteString(stack[j].close)
	}
	return b.String()
}

// cellPipes escapes the | in syntax written inside a table cell (inline HTML,
// link targets and titles, directive attrs): GFM splits the row at a bare |
// before it reads the inlines, and turns \| back into |.
func cellPipes(s string, c inlineCtx) string {
	if !c.cell {
		return s
	}
	return strings.ReplaceAll(s, "|", `\|`)
}

func hasType(ms []Mark, typ string) bool {
	for _, m := range ms {
		if m.Type == typ {
			return true
		}
	}
	return false
}

// bareURL reports whether a link with the text text can be written as the bare
// URL, which GFM autolinks back into the same link.
func (w *writer) bareURL(l Mark, text string) bool {
	h, _ := l.Attrs["href"].(string)
	if !strings.HasPrefix(h, "http://") && !strings.HasPrefix(h, "https://") || h != text {
		return false
	}
	if f, _ := l.Attrs["fragment"].(string); f != "" {
		return false
	}
	return !strings.ContainsAny(text, " \t\n<>") && !strings.ContainsRune("?!.,:*_~'\")", rune(text[len(text)-1]))
}

// delims returns the opening and closing delimiters of m, opened at run i and
// carried by the next count runs; soFar is what has been written.
func (w *writer) delims(m Mark, nodes []*Node, code []bool, i, count int, soFar string) (string, string) {
	switch m.Type {
	case MarkStrong:
		return "**", "**"
	case MarkStrike:
		return "~~", "~~"
	case MarkInternalPhrase:
		return ":internal[", "]"
	case MarkIns, MarkDel:
		req, _ := m.Attrs[AttrReq].(string)
		return ":mf-" + m.Type + "[", "]" + reqAttr(req)
	case MarkDirective:
		name, _ := m.Attrs["name"].(string)
		return ":" + name + "[", "]" + directiveAttrs(m.Attrs["attrs"])
	case MarkLink:
		href := w.href(m.Attrs)
		title, _ := m.Attrs["title"].(string)
		return "[", "](" + dest(href) + titleText(title) + ")"
	case MarkEm:
		var before, after rune
		if soFar != "" {
			before, _ = utf8.DecodeLastRuneInString(soFar)
		}
		// What follows the closing delimiter may be another mark's closer, but
		// the mark can't be told from here, so any letter or digit counts.
		if j := i + count; j < len(nodes) {
			if nx := nodes[j]; nx.Type == TypeText && !code[j] {
				after, _ = utf8.DecodeRuneInString(nx.Text)
			}
		}
		if isAlnum(before) || isAlnum(after) {
			return "*", "*"
		}
		return "_", "_"
	}
	return "", ""
}

func directiveAttrs(v any) string {
	m, _ := v.(map[string]any)
	if len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		val, _ := m[k].(string)
		parts = append(parts, k+`="`+attrValue(val)+`"`)
	}
	return "{" + strings.Join(parts, " ") + "}"
}

// attrValue writes a directive attribute value in double quotes. The value's
// character references are decoded, but not its backslash escapes, so a " and
// an & that starts a reference are written as references.
func attrValue(v string) string {
	var b strings.Builder
	for i, r := range v {
		switch {
		case r == '"':
			b.WriteString("&quot;")
		case r == '&' && charRef.MatchString(v[i:]):
			b.WriteString("&amp;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// href is the target written for a link's attrs.
func (w *writer) href(attrs map[string]any) string {
	h, _ := attrs["href"].(string)
	frag, _ := attrs["fragment"].(string)
	rest, ok := strings.CutPrefix(h, "page:")
	if !ok {
		if p, q, file := fileHref(h); file && w.o.FilePath != "" && !leavesRoot(p) {
			return relPath(path.Dir(w.o.FilePath), path.Clean(p)) + q
		}
		return h
	}
	id, node, _ := strings.Cut(rest, "#")
	if w.o.Links != nil {
		if rel, ok := w.o.Links(id, node); ok {
			if frag != "" && !strings.Contains(rel, "#") {
				rel += "#" + frag
			}
			return rel
		}
	} else if id == w.p.ID && node != "" {
		if w.slugs == nil {
			w.slugs = HeadingSlugs(w.p)
		}
		if slug, ok := w.slugs[node]; ok {
			return "#" + slug
		}
	}
	if frag != "" && node == "" {
		return h + "#" + pageFragment(frag)
	}
	return h
}

// pageFragment writes a fragment after page:<id>#, where FromMarkdown's
// pageHref reads a node id as the link's node and decodes anything else back
// into the fragment: its % is written %25, and the n of a fragment shaped like
// a node id (notes, n4) is written %6E.
func pageFragment(frag string) string {
	frag = strings.ReplaceAll(frag, "%", "%25")
	if idPattern.MatchString(frag) {
		frag = "%6E" + frag[1:]
	}
	return frag
}

// other writes an inline node that isn't text.
func (w *writer) other(nd *Node, c inlineCtx) string {
	switch nd.Type {
	case TypeHardBreak:
		if c.single {
			return " "
		}
		return "\\\n"
	case TypeFootnoteRef:
		return "[^" + nd.AttrString("label") + "]"
	case TypeInlineHTML:
		return nd.AttrString("raw")
	case TypeTitleLink:
		title, _ := nd.Attr("title").(string)
		return "[](" + dest(w.href(nd.Attrs)) + titleText(title) + ")"
	}
	return ""
}

func codeSpan(s string, c inlineCtx) string {
	if c.single {
		s = strings.ReplaceAll(s, "\n", " ")
	}
	if c.cell {
		s = strings.ReplaceAll(s, "|", `\|`)
	}
	return spanOf(s)
}

// spanOf writes value as an inline code span with the shortest backtick run
// CommonMark accepts: the smallest n >= 1 such that value holds no run of
// exactly n backticks, padded with a space each side when value starts or ends
// with a backtick or is space-padded and not all spaces.
func spanOf(value string) string {
	runs := map[int]bool{}
	run := 0
	for _, r := range value + "x" {
		if r == '`' {
			run++
			continue
		}
		if run > 0 {
			runs[run] = true
		}
		run = 0
	}
	n := 1
	for runs[n] {
		n++
	}
	f := strings.Repeat("`", n)
	if strings.HasPrefix(value, "`") || strings.HasSuffix(value, "`") ||
		(strings.HasPrefix(value, " ") && strings.HasSuffix(value, " ") && strings.TrimSpace(value) != "") {
		value = " " + value + " "
	}
	return f + value + f
}

var (
	tagShaped   = regexp.MustCompile(`^\{#` + IDPattern + `\}`)
	directiveAt = regexp.MustCompile(`^:[A-Za-z][A-Za-z0-9_-]*[\[{]`)
	atxStart    = regexp.MustCompile(`^#{1,6}([ \t]|$)`)
	// delimRow is a line GFM reads as a table's delimiter row: cells of
	// dashes, with optional colons, split by | (needed unless a colon is there).
	delimRow = regexp.MustCompile(`^(\|[ \t]*)?:?-+:?[ \t]*(\|[ \t]*:?-+:?[ \t]*)*\|?[ \t]*$`)
)

// escapeText escapes s where it would otherwise parse as markup or as an id
// tag. prev is the rune written before it, more tells whether anything follows
// it in the block, and lineStart whether it begins a line.
func escapeText(s string, prev rune, more, lineStart bool, c inlineCtx) string {
	if c.single {
		s = strings.ReplaceAll(s, "\n", " ")
	}
	var b strings.Builder
	rs := []rune(s)
	lineBegin := 0 // the rune index where the current line began
	if !lineStart {
		lineBegin = -1
	}
	for i, r := range rs {
		p := prev
		if i > 0 {
			p = rs[i-1]
		}
		var nx rune
		switch {
		case i+1 < len(rs):
			nx = rs[i+1]
		case more:
			nx = '*' // something follows; it may be punctuation
		}
		atLine := lineBegin == i
		rest := string(rs[i:])
		restLine, _, _ := strings.Cut(rest, "\n")
		esc := false
		switch r {
		case '\\':
			esc = isPunct(nx) || nx == '\n'
		case '`', '*', '~', '[', ']':
			esc = true
		case '!':
			esc = nx == '['
			if i+1 == len(rs) && more {
				esc = true
			}
		case '_':
			esc = !(isAlnum(p) && isAlnum(nx))
		case '<':
			esc = unicode.IsLetter(nx) && nx < 128 || nx == '/' || nx == '!' || nx == '?'
		case '&':
			esc = charRef.MatchString(rest)
		case ':':
			esc = directiveAt.MatchString(rest) || (atLine && (nx == ':' || nx == ' ' || nx == '\t')) || urlColon(rs, i)
		case '{':
			esc = tagShaped.MatchString(rest)
		case '|':
			esc = c.cell
		case '#':
			esc = atLine && atxStart.MatchString(restLine)
		case '>':
			esc = atLine
		case '+':
			esc = atLine && (nx == ' ' || nx == '\t' || nx == '\n' || nx == 0)
		case '-':
			esc = atLine && (nx == ' ' || nx == '\t' || nx == '\n' || nx == 0 || allOf(restLine, '-'))
		case '=':
			esc = atLine && allOf(restLine, '=')
		case '.', ')':
			esc = numberedStart(rs, lineBegin, i) && (nx == ' ' || nx == '\t' || nx == '\n' || nx == 0)
			if r == '.' && !esc {
				esc = wwwDot(rs, i)
			}
		}
		if atLine && !esc && delimRow.MatchString(restLine) {
			esc = true // a table's delimiter row, under a header row in the line above
		}
		if esc {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
		if r == '\n' {
			lineBegin = i + 1
		}
	}
	return b.String()
}

// allOf reports whether s (trailing blanks aside) is one or more of ch.
func allOf(s string, ch byte) bool {
	s = strings.TrimRight(s, " \t")
	return s != "" && strings.Trim(s, string(ch)) == ""
}

// numberedStart reports whether rs[lineBegin:i] is 1 to 9 digits.
func numberedStart(rs []rune, lineBegin, i int) bool {
	if lineBegin < 0 || i-lineBegin < 1 || i-lineBegin > 9 {
		return false
	}
	for _, r := range rs[lineBegin:i] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// urlColon reports whether the colon at rs[i] is the one of http:// or https://.
func urlColon(rs []rune, i int) bool {
	if i+2 >= len(rs) || rs[i+1] != '/' || rs[i+2] != '/' {
		return false
	}
	pre := strings.ToLower(string(rs[max(0, i-5):i]))
	return strings.HasSuffix(pre, "http") || strings.HasSuffix(pre, "https")
}

// wwwDot reports whether the dot at rs[i] ends a "www".
func wwwDot(rs []rune, i int) bool {
	if i < 3 || strings.ToLower(string(rs[i-3:i])) != "www" {
		return false
	}
	return i == 3 || !isAlnum(rs[i-4])
}

// ---- marks ----

// reqAttr is the directive attribute naming a request: {req=R1}.
func reqAttr(req string) string {
	for _, r := range req {
		if !(r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' || r == '.')) {
			return `{req="` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(req) + `"}`
		}
	}
	return "{req=" + req + "}"
}

// hasOverlay reports whether n or a descendant carries overlay attrs or
// ins/del marks.
func hasOverlay(n *Node) bool {
	if n == nil {
		return false
	}
	if n.Attr(AttrChange) != nil || hasType(n.Marks, MarkIns) || hasType(n.Marks, MarkDel) {
		return true
	}
	for _, c := range n.Content {
		if hasOverlay(c) {
			return true
		}
	}
	return false
}

// plainGoal returns a copy of p as its goal: old blocks and del runs gone,
// ins marks dropped. gone is true when the page itself is removed.
func plainGoal(p *Page) (q *Page, gone bool) {
	if p.Doc.Attr(AttrChange) == ChangeOld {
		return p, true
	}
	q = clonePages(Pages{p.ID: p})[p.ID]
	var strip func(n *Node)
	strip = func(n *Node) {
		kept := n.Content[:0]
		for _, c := range n.Content {
			if c.Attr(AttrChange) == ChangeOld || hasType(c.Marks, MarkDel) {
				continue
			}
			c.Marks = withoutMark(c.Marks, MarkIns)
			strip(c)
			kept = append(kept, c)
		}
		n.Content = kept
	}
	strip(q.Doc)
	return q, false
}

// pageMarkOf is the comment that opens a new or removed page.
func pageMarkOf(p *Page) string {
	req, _ := p.Doc.Attr(AttrReq).(string)
	switch p.Doc.Attr(AttrChange) {
	case ChangeNew:
		return "<!-- mf-ins-page req=" + req + " -->"
	case ChangeOld:
		return "<!-- mf-del-page req=" + req + " -->"
	}
	return ""
}

// markKind is the suffix of the mf- mark that shows n's change: ins, del,
// move or attrs; "" for a node with no change to show. A changed node whose
// own text carries its request's ins or del runs shows those runs instead.
// A changed raw block is "replace": its old form whole, then its new.
func (w *writer) markKind(n *Node) string {
	if w.o.Marks == nil {
		return ""
	}
	req, _ := n.Attr(AttrReq).(string)
	switch n.Attr(AttrChange) {
	case ChangeNew:
		return MarkIns
	case ChangeOld:
		return MarkDel
	case ChangeMoved:
		return "move"
	case ChangeChanged:
		if rawBlock(n) {
			return markReplace
		}
		for _, c := range n.Content {
			for _, m := range c.Marks {
				if r, _ := m.Attrs[AttrReq].(string); (m.Type == MarkIns || m.Type == MarkDel) && r == req {
					return ""
				}
			}
		}
		return "attrs"
	}
	return ""
}

// unwrappable are the nodes a ::: container can't wrap inside their parent.
func unwrappable(typ string) bool {
	switch typ {
	case TypeTableRow, TypeListItem, TypeDefinitionTerm, TypeDefinitionDescription:
		return true
	}
	return false
}

// wrapKind is markKind for a block that a container wraps.
func (w *writer) wrapKind(n *Node) string {
	if unwrappable(n.Type) {
		return ""
	}
	return w.markKind(n)
}

// comment is the comment form of a mark, for the nodes a container can't wrap.
func (w *writer) comment(n *Node) string {
	if !unwrappable(n.Type) {
		return ""
	}
	k := w.markKind(n)
	if k == "" {
		return ""
	}
	req, _ := n.Attr(AttrReq).(string)
	return "<!-- mf-" + k + " req=" + req + " -->"
}

// colonLines is the longest colon fence that starts a line of lines.
func colonLines(lines []string) int {
	longest := 0
	for _, l := range lines {
		longest = max(longest, fenceRun(l, ':'))
	}
	return longest
}

// markReplace is markKind's kind for a changed raw block.
const markReplace = "replace"

// wrap puts the lines of block n in its mf- container, when it has a change.
// A raw block is written plain, without its ins and del runs; a changed one
// is its old form in mf-del, then its new form in mf-ins. A raw block that
// more than one request changed (or added, then changed) shows each
// request's change under its id (rawChain).
func (w *writer) wrap(n *Node, lines []string) []string {
	k := w.wrapKind(n)
	if k == "" {
		return lines
	}
	req, _ := n.Attr(AttrReq).(string)
	if rawBlock(n) {
		if steps := rawSteps(n); len(steps) > 1 && (k == markReplace || k == MarkIns) {
			return w.rawChain(n, steps, k == markReplace)
		}
		lines = w.block(rawSide(n, false), false, "")
		if k == markReplace {
			old := wrapLines(MarkDel, req, w.block(rawSide(n, true), false, ""))
			return append(append(old, ""), wrapLines(MarkIns, req, lines)...)
		}
	}
	return wrapLines(k, req, lines)
}

// wrapLines puts lines in an mf-k container for req.
func wrapLines(k, req string, lines []string) []string {
	colons := strings.Repeat(":", max(3, colonLines(lines)+1))
	out := append([]string{colons + "mf-" + k + reqAttr(req)}, lines...)
	return append(out, colons)
}

// rawChain writes raw block n, which the requests of steps changed in turn:
// its old form in mf-del for the first request (when changed, not added),
// each state between in mf-ins for the request that made it inside mf-del
// for the one that replaced it, then its new form in mf-ins for the last.
func (w *writer) rawChain(n *Node, steps []rawStep, changed bool) []string {
	var out []string
	add := func(lines []string) {
		if len(out) > 0 {
			out = append(out, "")
		}
		out = append(out, lines...)
	}
	if changed {
		add(wrapLines(MarkDel, steps[0].req, w.block(rawState(n, steps, 0), false, "")))
	}
	last := len(steps) - 1
	for i := 1; i <= last; i++ {
		add(wrapLines(MarkDel, steps[i].req, wrapLines(MarkIns, steps[i-1].req, w.block(rawState(n, steps, i), false, ""))))
	}
	add(wrapLines(MarkIns, steps[last].req, w.block(rawState(n, steps, last+1), false, "")))
	return out
}

// rawState is raw block n as it was after its first i steps (0: before
// any), without overlay attrs or marks. Only its last state has its id.
func rawState(n *Node, steps []rawStep, i int) *Node {
	at := map[string]int{} // a step's request: its number, from 1
	for j, s := range steps {
		if _, ok := at[s.req]; !ok {
			at[s.req] = j + 1
		}
	}
	attrs := n.Attrs
	if was, ok := n.Attr(AttrWas).(map[string]any); ok && i == 0 {
		attrs = was
	} else if i > 0 {
		attrs = steps[i-1].attrs
	}
	c := &Node{Type: n.Type, Attrs: map[string]any{}}
	for k, v := range attrs {
		if k != "id" && !overlayAttr(k) {
			c.Attrs[k] = v
		}
	}
	if i == len(steps) {
		if id := n.ID(); id != "" {
			c.Attrs["id"] = id
		}
	}
	for _, t := range n.Content {
		ins, del := 0, len(steps)+1 // the step that added and took out the run
		for _, m := range t.Marks {
			r, _ := m.Attrs[AttrReq].(string)
			switch m.Type {
			case MarkIns:
				ins = at[r]
			case MarkDel:
				del = at[r]
			}
		}
		if ins <= i && del > i {
			c.Content = append(c.Content, &Node{Type: t.Type, Text: t.Text})
		}
	}
	return c
}

// rawSide is raw block n as it was (old) or is now, without overlay attrs
// or marks: the old side has n's attrs before its change and no id, and
// leaves out ins runs; the new side leaves out del runs.
func rawSide(n *Node, old bool) *Node {
	c := &Node{Type: n.Type, Attrs: map[string]any{}}
	attrs := n.Attrs
	if was, ok := n.Attr(AttrWas).(map[string]any); ok && old {
		attrs = was
	}
	for k, v := range attrs {
		switch {
		case overlayAttr(k):
		case k == "id":
			if !old {
				c.Attrs[k] = v
			}
		default:
			c.Attrs[k] = v
		}
	}
	for _, t := range n.Content {
		if old && hasType(t.Marks, MarkIns) || !old && hasType(t.Marks, MarkDel) {
			continue
		}
		c.Content = append(c.Content, &Node{Type: t.Type, Text: t.Text})
	}
	return c
}

// leavesRoot reports whether relative path p climbs out of the directory it
// is read from: a stored file path with a leading .. was kept as written.
func leavesRoot(p string) bool {
	p = path.Clean(p)
	return p == ".." || strings.HasPrefix(p, "../")
}
