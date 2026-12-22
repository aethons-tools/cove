package anchors

// inline.go: the inline nodes of a page's lines of text, as remark (mdast)
// has them, for the writer (edit.go): placeAnchor widens an inline anchor so
// it cuts no inline markup, and checks that a page reads as it did once the
// anchor it placed is taken out. The parser follows CommonMark's reference
// algorithm (commonmark.js's inlines.js), with GFM's strikethrough, autolink
// literals and footnote calls, and remark-directive's text directives.

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// inline is an inline node, with its offsets in the page.
type inline struct {
	kind       string
	start, end int
	// value is a text's, code's or HTML's value.
	value string
	// url and title are a link's or image's; ident and refType a
	// reference's.
	url, title     string
	ident, refType string
	// name and attrs are a text directive's.
	name  string
	attrs map[string]string
	// children are the node's, in order, once parsed.
	children []*inline

	// The tree while it is built: siblings and the parent's first and last
	// child.
	parent, prev, next, first, last *inline
}

// linkDef is a link reference definition: its link, and the offset from
// which text sees it. micromark parses a container directive's content
// when it gets to it, so text before the container doesn't see the
// definitions in it.
type linkDef struct {
	url, title string
	from       int
}

// defs are the link and footnote definitions of a page, by normalized
// label.
type defs struct {
	links map[string]linkDef
	feet  map[string]bool
}

type delim struct {
	cc                byte
	num, orig         int
	at                int // where the run's unused delimiters start in v
	node              *inline
	prev, next        *delim
	canOpen, canClose bool
}

type bracket struct {
	node                  *inline
	prev                  *bracket
	prevDelim             *delim
	start, index          int
	image, active, bAfter bool
}

type inlineParser struct {
	s        *stream
	defs     *defs
	i, to    int
	delims   *delim
	brackets *bracket
	// escaped is where the last backslash escape ends.
	escaped int
}

// parseInlines returns the inline nodes of s.v[from:to].
func parseInlines(s *stream, d *defs, from, to int) []*inline {
	p := &inlineParser{s: s, defs: d, i: from, to: to}
	root := &inline{kind: "root"}
	for p.i < p.to {
		p.parseOne(root)
	}
	p.processEmphasis(nil)
	finish(root)
	return root.children
}

func (n *inline) append(c *inline) {
	c.parent = n
	c.prev = n.last
	c.next = nil
	if n.last != nil {
		n.last.next = c
	} else {
		n.first = c
	}
	n.last = c
}

func (n *inline) unlink() {
	if n.prev != nil {
		n.prev.next = n.next
	} else if n.parent != nil {
		n.parent.first = n.next
	}
	if n.next != nil {
		n.next.prev = n.prev
	} else if n.parent != nil {
		n.parent.last = n.prev
	}
	n.parent, n.prev, n.next = nil, nil, nil
}

func (n *inline) insertAfter(c *inline) {
	c.unlink()
	c.next = n.next
	if c.next != nil {
		c.next.prev = c
	}
	c.prev = n
	n.next = c
	c.parent = n.parent
	if c.next == nil && c.parent != nil {
		c.parent.last = c
	}
}

// finish turns the built tree into children slices, merging adjacent text
// and dropping text the delimiters used up.
func finish(n *inline) {
	var kids []*inline
	for c := n.first; c != nil; c = c.next {
		kids = append(kids, c)
	}
	if n.first == nil {
		kids = n.children
	}
	var out []*inline
	for _, c := range kids {
		finish(c)
		if c.kind == "text" {
			if c.value == "" {
				continue
			}
			if k := len(out); k > 0 && out[k-1].kind == "text" {
				out[k-1].value += c.value
				out[k-1].end = c.end
				continue
			}
		}
		out = append(out, c)
	}
	n.children = out
	n.first, n.last, n.parent, n.prev, n.next = nil, nil, nil, nil, nil
}

func (p *inlineParser) text(parent *inline, value string, from, to int) *inline {
	t := &inline{kind: "text", value: value, start: p.s.at(from), end: p.s.end(to)}
	parent.append(t)
	return t
}

func (p *inlineParser) peek(i int) byte {
	if i < p.to {
		return p.s.v[i]
	}
	return 0
}

func (p *inlineParser) parseOne(parent *inline) {
	v := p.s.v
	c := v[p.i]
	ok := false
	switch c {
	case '\n':
		ok = p.newline(parent)
	case '\\':
		ok = p.backslash(parent)
	case '`':
		ok = p.backticks(parent)
	case '*', '_', '~':
		ok = p.delimiters(parent, c)
	case '[':
		p.openBracket(parent, p.i, false)
		p.i++
		ok = true
	case '!':
		if p.peek(p.i+1) == '[' {
			p.openBracket(parent, p.i, true)
			p.i += 2
			ok = true
		}
	case ']':
		ok = p.closeBracket(parent)
	case '<':
		ok = p.angle(parent)
	case '&':
		ok = p.entity(parent)
	case ':':
		ok = p.directive(parent)
	case 'h', 'w', 'H', 'W':
		ok = p.literal(parent)
	}
	if ok {
		return
	}
	if strings.IndexByte("\n\\`*_~[!]<&:", c) >= 0 || (strings.IndexByte("hwHW", c) >= 0) {
		_, n := utf8.DecodeRuneInString(v[p.i:p.to])
		p.text(parent, v[p.i:p.i+n], p.i, p.i+n)
		p.i += n
		return
	}
	j := p.i
	for j < p.to && strings.IndexByte("\n\\`*_~[!]<&:", v[j]) < 0 {
		if strings.IndexByte("hwHW", v[j]) >= 0 && autolinkLiteral(v[:p.to], j, 0) > j {
			break
		}
		j++
	}
	if j == p.i {
		j++
	}
	p.text(parent, v[p.i:j], p.i, j)
	p.i = j
}

// newline is a soft or hard line break; the spaces at the end of the line
// go, and so does the indentation of the next.
func (p *inlineParser) newline(parent *inline) bool {
	at := p.i
	p.i++
	hard := false
	eol := "\n"
	if t := parent.last; t != nil && t.kind == "text" {
		value := t.value
		if strings.HasSuffix(value, "\r") {
			value, eol = value[:len(value)-1], "\r\n"
		}
		trimmed := strings.TrimRight(value, " ")
		hard = len(value)-len(trimmed) >= 2
		t.value = trimmed
	}
	if hard {
		from := at - len(eol) + 1
		for from > 0 && p.s.v[from-1] == ' ' {
			from--
		}
		parent.last.end = p.s.end(from)
		parent.append(&inline{kind: "break", start: p.s.at(from), end: p.s.end(at + 1)})
	} else {
		p.text(parent, eol, at, at+1)
	}
	for p.i < p.to && (p.s.v[p.i] == ' ' || p.s.v[p.i] == '\t') {
		p.i++
	}
	return true
}

func (p *inlineParser) backslash(parent *inline) bool {
	at := p.i
	next := p.peek(at + 1)
	switch {
	case next == '\n':
		parent.append(&inline{kind: "break", start: p.s.at(at), end: p.s.end(at + 2)})
		p.i += 2
		for p.i < p.to && (p.s.v[p.i] == ' ' || p.s.v[p.i] == '\t') {
			p.i++
		}
	case next != 0 && isASCIIPunct(next):
		p.text(parent, string(next), at, at+2)
		p.i += 2
		p.escaped = p.i
	default:
		p.text(parent, "\\", at, at+1)
		p.i++
	}
	return true
}

func (p *inlineParser) backticks(parent *inline) bool {
	v := p.s.v[:p.to]
	n := 0
	for p.i+n < p.to && v[p.i+n] == '`' {
		n++
	}
	j := closingTicks(v, p.i+n, n)
	if j < 0 {
		p.text(parent, v[p.i:p.i+n], p.i, p.i+n)
		p.i += n
		return true
	}
	content := v[p.i+n : j]
	pad := func(c byte) bool { return c == ' ' || c == '\n' || c == '\r' }
	if len(content) > 2 && pad(content[0]) && pad(content[len(content)-1]) && strings.Trim(content, " \r\n") != "" {
		content = content[1 : len(content)-1]
	}
	parent.append(&inline{kind: "inlineCode", value: content, start: p.s.at(p.i), end: p.s.end(j + n)})
	p.i = j + n
	return true
}

// classify is micromark's classifyCharacter: 1 for whitespace (and the
// start or end of the text), 2 for punctuation, 0 otherwise.
func classify(r rune) int {
	switch {
	case r < 0 || isUnicodeSpace(r):
		return 1
	case isUnicodePunct(r):
		return 2
	}
	return 0
}

func (p *inlineParser) delimiters(parent *inline, c byte) bool {
	v := p.s.v
	from := p.i
	n := 0
	for p.i+n < p.to && v[p.i+n] == c {
		n++
	}
	before, after := rune(-1), rune(-1)
	if from > 0 {
		before, _ = utf8.DecodeLastRuneInString(v[:from])
	}
	if from+n < p.to {
		after, _ = utf8.DecodeRuneInString(v[from+n : p.to])
	}
	cb, ca := classify(before), classify(after)
	var canOpen, canClose bool
	if c == '~' {
		// micromark-extension-gfm-strikethrough's rules: other is 0 here
		// where micromark has it undefined.
		canOpen = n <= 2 && (ca == 0 || (ca == 2 && cb != 0))
		canClose = n <= 2 && (cb == 0 || (cb == 2 && ca != 0))
	} else {
		// micromark's attention: a marker next to the run counts as other.
		marker := func(r rune) bool { return r == '*' || r == '_' || r == '~' }
		open := ca == 0 || (ca == 2 && cb != 0) || marker(after)
		closes := cb == 0 || (cb == 2 && ca != 0) || marker(before)
		if c == '_' {
			canOpen = open && (cb != 0 || !closes)
			canClose = closes && (ca != 0 || !open)
		} else {
			canOpen, canClose = open, closes
		}
	}
	t := p.text(parent, v[from:from+n], from, from+n)
	p.i += n
	if !canOpen && !canClose {
		return true
	}
	d := &delim{cc: c, num: n, orig: n, at: from, node: t, prev: p.delims, canOpen: canOpen, canClose: canClose}
	if d.prev != nil {
		d.prev.next = d
	}
	p.delims = d
	return true
}

func (p *inlineParser) removeDelim(d *delim) {
	if d.prev != nil {
		d.prev.next = d.next
	}
	if d.next != nil {
		d.next.prev = d.prev
	} else {
		p.delims = d.prev
	}
}

// processEmphasis matches the delimiters above bottom, as micromark's
// attention does: each closer, first to last, takes the nearest opener that
// fits, by the delimiters left in both (CommonMark's rule of three on what
// is left), and the delimiters between them are text from then on. GFM's
// strikethrough matches only runs of equal length.
func (p *inlineParser) processEmphasis(bottom *delim) {
	closer := p.delims
	for closer != nil && closer.prev != bottom {
		closer = closer.prev
	}
	for closer != nil {
		if !closer.canClose {
			closer = closer.next
			continue
		}
		opener := closer.prev
		found := false
		for ; opener != nil && opener != bottom; opener = opener.prev {
			if opener.cc != closer.cc || !opener.canOpen {
				continue
			}
			if closer.cc == '~' {
				if opener.orig == closer.orig {
					found = true
					break
				}
				continue
			}
			if (opener.canClose || closer.canOpen) && closer.num%3 != 0 && (opener.num+closer.num)%3 == 0 {
				continue
			}
			found = true
			break
		}
		if !found {
			closer = closer.next
			continue
		}
		use := 1
		kind := "emphasis"
		switch {
		case closer.cc == '~':
			use, kind = closer.num, "delete"
		case closer.num >= 2 && opener.num >= 2:
			use, kind = 2, "strong"
		}
		oi, ci := opener.node, closer.node
		opener.num -= use
		closer.num -= use
		oi.value = oi.value[:len(oi.value)-use]
		ci.value = ci.value[:len(ci.value)-use]
		e := &inline{kind: kind, start: p.s.at(opener.at + opener.num), end: p.s.end(closer.at + use)}
		oi.end = p.s.end(opener.at + opener.num)
		closer.at += use
		ci.start = p.s.at(closer.at)
		for t := oi.next; t != nil && t != ci; {
			next := t.next
			t.unlink()
			e.append(t)
			t = next
		}
		oi.insertAfter(e)
		for d := closer.prev; d != nil && d != opener; {
			prev := d.prev
			p.removeDelim(d)
			d = prev
		}
		if opener.num == 0 {
			oi.unlink()
			p.removeDelim(opener)
		}
		if closer.num == 0 {
			ci.unlink()
			next := closer.next
			p.removeDelim(closer)
			closer = next
		}
	}
	for p.delims != nil && p.delims != bottom {
		p.removeDelim(p.delims)
	}
}

func (p *inlineParser) openBracket(parent *inline, at int, image bool) {
	n := 1
	if image {
		n = 2
	}
	t := p.text(parent, p.s.v[at:at+n], at, at+n)
	if p.brackets != nil {
		p.brackets.bAfter = true
	}
	p.brackets = &bracket{node: t, prev: p.brackets, prevDelim: p.delims, start: at, index: at + n, image: image, active: true}
}

func (p *inlineParser) closeBracket(parent *inline) bool {
	v := p.s.v[:p.to]
	at := p.i
	p.i++
	startpos := p.i
	opener := p.brackets
	if opener == nil {
		p.text(parent, "]", at, at+1)
		return true
	}
	if !opener.active {
		p.text(parent, "]", at, at+1)
		p.brackets = opener.prev
		return true
	}
	var url, title, ident, refType string
	matched := false
	kind := "link"
	if opener.image {
		kind = "image"
	}
	if p.peek(p.i) == '(' {
		if d, t, end, ok := linkInline(v, p.i); ok {
			url, title, matched = d, t, true
			p.i = end
		}
	}
	if !matched {
		before := p.i
		n := linkLabel(v, p.i)
		var label string
		switch {
		case n > 2:
			label = v[before+1 : before+n-1]
			refType = "full"
		case !opener.bAfter:
			label = v[opener.index:at]
			refType = "shortcut"
			if n == 2 {
				refType = "collapsed"
			}
		}
		if n == 0 {
			p.i = startpos
		} else {
			p.i = before + n
		}
		if label != "" {
			key := normalizeLabel(label)
			if def, ok := p.defs.links[key]; ok && def.from <= p.s.at(opener.start) && !(refType == "shortcut" && strings.HasPrefix(label, "^") && p.defs.feet[normalizeLabel(label[1:])]) {
				url, title, ident, matched = def.url, def.title, strings.ToLower(key), true
				kind += "Reference"
			} else if refType == "shortcut" && !opener.image && strings.HasPrefix(label, "^") && p.defs.feet[normalizeLabel(label[1:])] {
				ident, matched, kind = strings.ToLower(normalizeLabel(label[1:])), true, "footnoteReference"
			}
		}
		if !matched {
			p.i = startpos
		}
	}
	if !matched {
		p.brackets = opener.prev
		p.text(parent, "]", at, at+1)
		p.i = startpos
		return true
	}
	if kind != "linkReference" && kind != "imageReference" {
		refType = ""
	}
	node := &inline{kind: kind, url: url, title: title, ident: ident, refType: refType, start: p.s.at(opener.start), end: p.s.end(p.i)}
	for t := opener.node.next; t != nil; {
		next := t.next
		t.unlink()
		node.append(t)
		t = next
	}
	if kind == "footnoteReference" {
		node.first, node.last = nil, nil
	}
	parent.append(node)
	p.processEmphasis(opener.prevDelim)
	p.brackets = opener.prev
	opener.node.unlink()
	if !opener.image {
		for b := p.brackets; b != nil; b = b.prev {
			if !b.image {
				b.active = false
			}
		}
	}
	return true
}

// linkInline parses a link's resource, `(destination "title")`, at v[i].
func linkInline(v string, i int) (dest, title string, end int, ok bool) {
	j := skipLinkSpace(v, i+1)
	d, e, ok := linkDestination(v, j)
	if !ok {
		return "", "", 0, false
	}
	j = e
	k := skipLinkSpace(v, j)
	if k > j && k < len(v) {
		if t, e, ok := linkTitle(v, k); ok {
			title = t
			k = skipLinkSpace(v, e)
		}
	}
	if k < len(v) && v[k] == ')' {
		return d, title, k + 1, true
	}
	return "", "", 0, false
}

// linkDestination parses a link destination at v[i]: `<…>`, or text with
// balanced parentheses and no space; an empty one only before `)`.
func linkDestination(v string, i int) (string, int, bool) {
	if i < len(v) && v[i] == '<' {
		for j := i + 1; j < len(v); j++ {
			switch v[j] {
			case '\n', '<':
				return "", 0, false
			case '\\':
				j++
			case '>':
				return unescape(v[i+1 : j]), j + 1, true
			}
		}
		return "", 0, false
	}
	depth := 0
	j := i
	for ; j < len(v); j++ {
		c := v[j]
		if c <= ' ' {
			break
		}
		if c == '\\' && j+1 < len(v) && isASCIIPunct(v[j+1]) {
			j++
			continue
		}
		if c == '(' {
			depth++
			if depth > 32 {
				return "", 0, false
			}
		} else if c == ')' {
			if depth == 0 {
				break
			}
			depth--
		}
	}
	if depth != 0 || (j == i && (j >= len(v) || v[j] != ')')) {
		return "", 0, false
	}
	return unescape(v[i:j]), j, true
}

// linkTitle parses a link title at v[i]: in quotes or parentheses.
func linkTitle(v string, i int) (string, int, bool) {
	closer := v[i]
	switch closer {
	case '"', '\'':
	case '(':
		closer = ')'
	default:
		return "", 0, false
	}
	for j := i + 1; j < len(v); j++ {
		switch v[j] {
		case '\\':
			j++
		case closer:
			return unescape(v[i+1 : j]), j + 1, true
		case '(':
			if closer == ')' {
				return "", 0, false
			}
		}
	}
	return "", 0, false
}

// linkLabel returns the length of a link label, `[…]`, at v[i], or 0.
func linkLabel(v string, i int) int {
	if i >= len(v) || v[i] != '[' {
		return 0
	}
	for j := i + 1; j < len(v) && j-i <= 1000; j++ {
		switch v[j] {
		case '\\':
			j++
		case '[':
			return 0
		case ']':
			if strings.TrimFunc(v[i+1:j], isJSSpace) == "" && j > i+1 {
				return 0
			}
			return j - i + 1
		}
	}
	return 0
}

var reLabelSpace = regexp.MustCompile(`[ \t\r\n]+`)

// normalizeLabel is a link label as matched: case folded, its whitespace
// collapsed.
func normalizeLabel(s string) string {
	return strings.ToUpper(strings.ToLower(reLabelSpace.ReplaceAllString(strings.Trim(s, " \t\r\n"), " ")))
}

var reEscape = regexp.MustCompile(`\\[!-/:-@\[-` + "`" + `{-~]`)

// unescape decodes backslash escapes and character references.
func unescape(s string) string {
	s = reEscape.ReplaceAllStringFunc(s, func(m string) string { return m[1:] })
	return decodeEntities(s)
}

func (p *inlineParser) angle(parent *inline) bool {
	rest := p.s.v[p.i:p.to]
	if m := reAutolink.FindString(rest); m != "" {
		p.link(parent, m[1:len(m)-1], m[1:len(m)-1], len(m), 1)
		return true
	}
	if m := reEmail.FindString(rest); m != "" {
		p.link(parent, "mailto:"+m[1:len(m)-1], m[1:len(m)-1], len(m), 1)
		return true
	}
	if m := reHTMLText.FindString(rest); m != "" {
		parent.append(&inline{kind: "html", value: m, start: p.s.at(p.i), end: p.s.end(p.i + len(m))})
		p.i += len(m)
		return true
	}
	return false
}

// link adds an autolink of n bytes whose text is inside its first and last
// pad bytes.
func (p *inlineParser) link(parent *inline, url, text string, n, pad int) {
	l := &inline{kind: "link", url: url, start: p.s.at(p.i), end: p.s.end(p.i + n)}
	l.append(&inline{kind: "text", value: text, start: p.s.at(p.i + pad), end: p.s.end(p.i + n - pad)})
	parent.append(l)
	p.i += n
}

// literal is a GFM autolink literal: www., http:// or https://.
func (p *inlineParser) literal(parent *inline) bool {
	e := autolinkLiteral(p.s.v[:p.to], p.i, 0)
	if e <= p.i {
		return false
	}
	text := p.s.v[p.i:e]
	url := text
	if strings.HasPrefix(strings.ToLower(text), "www.") {
		url = "http://" + text
	}
	p.link(parent, url, text, e-p.i, 0)
	return true
}

func (p *inlineParser) entity(parent *inline) bool {
	m := reEntity.FindString(p.s.v[p.i:p.to])
	if m == "" {
		return false
	}
	decoded := decodeEntities(m)
	if decoded == m {
		return false
	}
	p.text(parent, decoded, p.i, p.i+len(m))
	p.i += len(m)
	return true
}

// directive is a text directive, `:name[label]{attributes}`, as
// micromark-extension-directive parses one.
func (p *inlineParser) directive(parent *inline) bool {
	v := p.s.v[:p.to]
	i := p.i
	if i > 0 && v[i-1] == ':' && p.escaped != i {
		return false
	}
	j, ok := scanName(v, i+1)
	if !ok || (j < len(v) && v[j] == ':') {
		return false
	}
	d := &inline{kind: "textDirective", name: v[i+1 : j], start: p.s.at(i)}
	var label *span
	if j < len(v) && v[j] == '[' {
		if e, ok := scanLabel(v, j, true); ok {
			label = &span{j + 1, e - 1}
			j = e
		}
	}
	if j < len(v) && v[j] == '{' {
		if e, attrs, ok := scanAttributes(v, j, true); ok {
			d.attrs = attrs
			j = e
		}
	}
	d.end = p.s.end(j)
	if label != nil {
		for _, c := range parseInlines(p.s, p.defs, label.start, label.end) {
			d.append(c)
		}
	}
	parent.append(d)
	p.i = j
	return true
}

// definition is a link reference definition read from a paragraph's
// text: its span in the stream, its normalized label, and its link.
type definition struct {
	at    span
	label string
	link  linkDef
}

// definitions reads the link reference definitions at the start of a
// paragraph's text, v, and returns them and where its text starts after
// them. A footnote definition's label goes in feet, when it isn't nil.
func definitions(v string, feet map[string]bool) ([]definition, int) {
	var found []definition
	at := 0
	for at < len(v) {
		n := linkLabel(v, at)
		if n == 0 || at+n >= len(v) || v[at+n] != ':' {
			break
		}
		label := v[at+1 : at+n-1]
		if strings.HasPrefix(label, "^") {
			if feet != nil {
				feet[normalizeLabel(label[1:])] = true
			}
			break
		}
		j := skipLinkSpace(v, at+n+1)
		dest, e, ok := linkDestination(v, j)
		if !ok || (e == j && v[j] != '<') {
			break
		}
		title := ""
		end := -1
		k := skipLinkSpace(v, e)
		if k > e && k < len(v) {
			if t, te, ok := linkTitle(v, k); ok && lineRestBlank(v, te) {
				title, end = t, te
			}
		}
		if end < 0 {
			if !lineRestBlank(v, e) {
				break
			}
			end = e
		}
		found = append(found, definition{at: span{at, end}, label: normalizeLabel(label), link: linkDef{url: dest, title: title}})
		at = end
		for at < len(v) && (v[at] == ' ' || v[at] == '\t' || v[at] == '\r') {
			at++
		}
		if at < len(v) && v[at] == '\n' {
			at++
		}
	}
	return found, at
}

func lineRestBlank(v string, i int) bool {
	for ; i < len(v) && v[i] != '\n'; i++ {
		if v[i] != ' ' && v[i] != '\t' && v[i] != '\r' {
			return false
		}
	}
	return true
}

// lineStream returns the stream of a text block's lines, each without its
// indentation.
func lineStream(src string, lines []span) *stream {
	var b strings.Builder
	var pos []int
	for i, l := range lines {
		start := l.start
		for start < l.end && (src[start] == ' ' || src[start] == '\t') {
			start++
		}
		if i > 0 {
			// The line ending is the page's, \n or \r\n.
			end := lines[i-1].end
			if end < len(src) && src[end] == '\r' {
				b.WriteByte('\r')
				pos = append(pos, end)
				end++
			}
			b.WriteByte('\n')
			pos = append(pos, end)
		}
		b.WriteString(src[start:l.end])
		for o := start; o < l.end; o++ {
			pos = append(pos, o)
		}
	}
	if len(lines) > 0 {
		pos = append(pos, lines[len(lines)-1].end)
	} else {
		pos = append(pos, 0)
	}
	return &stream{v: b.String(), pos: pos}
}

// cellStream returns the stream of a table cell, whose escaped pipes,
// `\|`, are pipes even in code, as GFM has them.
func cellStream(src string, cell span) *stream {
	var b strings.Builder
	var pos []int
	for o := cell.start; o < cell.end; o++ {
		if src[o] == '\\' && o+1 < cell.end && src[o+1] == '|' {
			continue
		}
		b.WriteByte(src[o])
		pos = append(pos, o)
	}
	return &stream{v: b.String(), pos: append(pos, cell.end)}
}

// textTree is a page's block tree with the inline nodes of its lines of
// text.
type textTree struct {
	root *node
	defs *defs
	// inlines holds each text block's inline nodes.
	inlines map[*node][]*inline
	// cells holds a table's rows of cells.
	cells map[*node][][][]*inline
}

// parseText parses a page, inline nodes and all.
func parseText(src string) *textTree {
	t := &textTree{root: parse(src), defs: &defs{links: map[string]linkDef{}, feet: map[string]bool{}},
		inlines: map[*node][]*inline{}, cells: map[*node][][][]*inline{}}
	type para struct {
		n *node
		s *stream
	}
	var paras []para
	var collect func(n *node)
	collect = func(n *node) {
		for _, c := range n.children {
			switch {
			case c.kind == kindDefinition:
				def := c.def.link
				for a := c.parent; a != nil; a = a.parent {
					if a.kind == kindContainerDirective {
						def.from = a.start
						break
					}
				}
				if old, dup := t.defs.links[c.def.label]; !dup || def.from < old.from {
					t.defs.links[c.def.label] = def
				}
			case c.kind == kindParagraph && !c.isLabel && len(c.lines) > 0:
				lines := c.lines
				if first := lines[0]; n.kind == kindItem && n.children[0] == c && reTaskCheck.MatchString(src[first.start:first.end]) {
					// A task list item's check, and the space after it,
					// aren't text.
					lines = append([]span{{first.start + 4, first.end}}, lines[1:]...)
				}
				s := lineStream(src, lines)
				definitions(s.v, t.defs.feet)
				paras = append(paras, para{c, s})
			}
			collect(c)
		}
	}
	collect(t.root)
	for _, p := range paras {
		to := len(strings.TrimRight(p.s.v, " \t"))
		t.inlines[p.n] = parseInlines(p.s, t.defs, 0, to)
	}
	var rest func(n *node)
	rest = func(n *node) {
		for _, c := range n.children {
			switch {
			case c.kind == kindParagraph && c.isLabel, c.kind == kindHeading:
				s := lineStream(src, c.lines)
				t.inlines[c] = parseInlines(s, t.defs, 0, len(strings.TrimRight(s.v, " \t")))
			case c.kind == kindLeafDirective && c.label != nil:
				s := lineStream(src, []span{*c.label})
				t.inlines[c] = parseInlines(s, t.defs, 0, len(s.v))
			case c.kind == kindTable:
				var rows [][][]*inline
				for i, row := range c.lines {
					if i == 1 || row.start == row.end {
						continue
					}
					var cells [][]*inline
					for _, cell := range tableCells(src, row) {
						s := cellStream(src, cell)
						cells = append(cells, parseInlines(s, t.defs, 0, len(s.v)))
					}
					rows = append(rows, cells)
				}
				t.cells[c] = rows
			}
			rest(c)
		}
	}
	rest(t.root)
	return t
}

// walkInlines calls fn on each inline node under nodes, depth first.
func walkInlines(nodes []*inline, fn func(*inline)) {
	for _, n := range nodes {
		fn(n)
		walkInlines(n.children, fn)
	}
}

// allInlines calls fn on every inline node in the page.
func (t *textTree) allInlines(fn func(*inline)) {
	for _, nodes := range t.inlines {
		walkInlines(nodes, fn)
	}
	for _, rows := range t.cells {
		for _, cells := range rows {
			for _, c := range cells {
				walkInlines(c, fn)
			}
		}
	}
}

// shape returns a page's tree as text, without offsets, with req's anchor
// for slot replaced by what it encloses (an insert goes) and adjacent text
// merged: two pages with one shape read alike. An empty req picks no anchor.
func shape(t *textTree, src, req, slot string) string {
	ours := func(name string, attrs map[string]string) bool {
		return req != "" && strings.HasPrefix(name, "mf-") && attrs["req"] == req && attrs["id"] == slot
	}
	var b strings.Builder
	var inl func(nodes []*inline)
	inl = func(nodes []*inline) {
		var flat []*inline
		var spread func(nodes []*inline)
		spread = func(nodes []*inline) {
			for _, n := range nodes {
				if n.kind == "textDirective" && ours(n.name, n.attrs) {
					if n.name != "mf-insert" {
						spread(n.children)
					}
					continue
				}
				if k := len(flat); n.kind == "text" && k > 0 && flat[k-1].kind == "text" {
					flat[k-1] = &inline{kind: "text", value: flat[k-1].value + n.value}
					continue
				}
				flat = append(flat, n)
			}
		}
		spread(nodes)
		b.WriteByte('[')
		for _, n := range flat {
			b.WriteString(n.kind)
			switch n.kind {
			case "text", "inlineCode", "html":
				b.WriteString(jsJSON(n.value))
			case "textDirective":
				b.WriteString(n.name + attrString(n.attrs))
			}
			if n.url != "" || n.title != "" || n.ident != "" {
				b.WriteString(jsJSON(n.url) + jsJSON(n.title) + jsJSON(n.ident) + n.refType)
			}
			if len(n.children) > 0 {
				inl(n.children)
			}
			b.WriteByte(',')
		}
		b.WriteByte(']')
	}
	lines := func(n *node) string {
		var parts []string
		for _, l := range n.lines {
			parts = append(parts, src[l.start:l.end])
		}
		return jsJSON(strings.Join(parts, "\n"))
	}
	var blocks func(nodes []*node)
	var one func(n *node)
	blocks = func(nodes []*node) {
		b.WriteByte('(')
		for _, n := range nodes {
			one(n)
		}
		b.WriteByte(')')
	}
	one = func(n *node) {
		{
			if (n.kind == kindContainerDirective || n.kind == kindLeafDirective) && ours(n.name, n.attrs) {
				for _, c := range n.children {
					if !c.isLabel {
						one(c)
					}
				}
				return
			}
			b.WriteString(strconv.Itoa(int(n.kind)))
			switch {
			case n.kind == kindDefinition:
				b.WriteString("def" + jsJSON(n.def.label+" "+n.def.link.url+" "+n.def.link.title))
			case n.kind == kindParagraph, n.kind == kindHeading, n.kind == kindLeafDirective:
				if n.isLabel {
					b.WriteString("label")
				}
				if n.kind == kindLeafDirective {
					b.WriteString(n.name + attrString(n.attrs))
				}
				inl(t.inlines[n])
			case n.kind == kindCode, n.kind == kindHTML:
				b.WriteString(lines(n))
			case n.kind == kindYAML:
				b.WriteString(jsJSON(src[n.start:n.end]))
			case n.kind == kindTable:
				for _, row := range t.cells[n] {
					b.WriteString("row")
					for _, cell := range row {
						inl(cell)
					}
				}
			default:
				if n.kind == kindContainerDirective {
					b.WriteString(n.name + attrString(n.attrs))
				}
				blocks(n.children)
			}
			b.WriteByte(';')
		}
	}
	blocks(t.root.children)
	return b.String()
}

func attrString(attrs map[string]string) string {
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteByte('{')
	for _, k := range keys {
		b.WriteString(jsJSON(k) + "=" + jsJSON(attrs[k]) + " ")
	}
	b.WriteByte('}')
	return b.String()
}
