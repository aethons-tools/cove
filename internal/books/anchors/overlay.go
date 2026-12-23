package anchors

// overlay.go: what OverlayMarks (markoverlay.go) gives, the pages with the
// chosen requests applied in memory, in `after` order, so a reviewer sees a
// request rendered, as protophor's requests/overlay.js did.
//
// The marked text keeps what each request changed in view, as directives
// the book build's plugins/overlay.js renders:
//
//	::overlay{req=… kind=new} … ::overlay-end   blocks a request put in place
//	::overlay{req=… kind=old} … ::overlay-end   blocks a request removes
//	:overlay[…]{req=…}                         text a request put in a line
//
// They are leaf and text directives, so they nest in any container a page
// has, and a later request's marks in an earlier one's text stay marks.
// A request's front entries change the front matter unmarked, as no
// directive can sit in it.

import (
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Overlaid is a repository's pages with requests applied.
type Overlaid struct {
	// Pages holds the text applied, by its path under metafore/books/
	// (the new pages in, the removed pages out).
	Pages map[string]string
	// Marked holds the same text with the change marks.
	Marked map[string]string
	// Files holds the new files that aren't pages, by their path under
	// metafore/books/.
	Files map[string]string
	// Applied lists the requests applied, in the order applied.
	Applied []string
	// Left lists the requests left out, and why.
	Left []Left
	// Changes holds, for each request applied, the pages it changed, put
	// in and removed.
	Changes map[string]Changes
}

// Left is a request OverlayMarks left out. Reason is "unknown" (no such
// request), "broken" (its request.yml can't be read), "errors" (it has
// format errors), "conflict" (with the requests it is in conflict with),
// "not-after" (with the requests whose mf-ins hold its marks, not in
// its after), "after" (with the left-out requests in its after), or "cycle"
// (its after goes round).
type Left struct {
	Req    string   `json:"req"`
	Reason string   `json:"reason"`
	With   []string `json:"with,omitempty"`
}

// Changes is what a request applied changed: the pages (and nav files)
// whose text it changed, the new pages it put in, and the pages it removed,
// with their marked text when it removed them.
type Changes struct {
	Changed []string  `json:"changed"`
	Added   []string  `json:"added"`
	Removed []Removed `json:"removed"`
}

// Removed is a page a request removed, with its marked text.
type Removed struct {
	Page string `json:"page"`
	Text string `json:"text"`
}

// afterOrder returns ids in an order where each comes after the ones
// before(id) names among them, else by id; those it can't order, as their
// befores go round, are its cycle.
func afterOrder(ids []string, before func(string) []string) (sorted, cycle []string) {
	todo := append([]string(nil), ids...)
	sort.Strings(todo)
	sorted = []string{}
	for more := true; more; {
		more = false
		for i, id := range todo {
			waits := false
			for _, b := range before(id) {
				waits = waits || slices.Contains(todo, b)
			}
			if waits {
				continue
			}
			sorted = append(sorted, id)
			todo = slices.Delete(todo, i, i+1)
			more = true
			break
		}
	}
	return sorted, todo
}

var (
	reLead      = regexp.MustCompile(`^[\s\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}\v>*+\-0-9.)]*$`)
	reCloseLine = regexp.MustCompile(`^\n[ \t>]*:{3,}[ \t]*$`)
	reBareValue = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	reBlankRun  = regexp.MustCompile(`\r?\n(?:[ \t]*\r?\n)+`)
	reBlockLead = regexp.MustCompile(`^(?:[ ]{0,3}(?:>[ \t]?|(?:[-*+]|\d{1,9}[.)]|#{1,6})[ \t]+))*`)
)

// quote returns a directive's attribute value, quoted unless it needs not
// be.
func quote(v string) string {
	if reBareValue.MatchString(v) {
		return v
	}
	return `"` + strings.ReplaceAll(v, `"`, "&quot;") + `"`
}

// inlineSlotMarked returns an inline slot's text marked, in the page
// between before and after. A blank line ends the paragraph a text
// directive's label is in, so text that holds one is marked in parts: the
// text before its first blank line and after its last each as a text
// directive, and the blocks between as a block. A part whose marks don't
// come off again as unmark takes them, in the page and after the parts
// before it as written, is written unmarked; and so is the whole text
// when the parts marked together don't.
func inlineSlotMarked(before, text, after, attrs string) string {
	want := unmark(before + text + after)
	var b strings.Builder
	inline := func(s string) string {
		var m strings.Builder
		inlineMarked(&m, s, attrs)
		return m.String()
	}
	// part writes the text from done to end marked.
	done := 0
	part := func(end int, marked string) {
		if unmark(before+b.String()+marked+text[end:]+after) != want {
			marked = text[done:end]
		}
		b.WriteString(marked)
		done = end
	}
	blanks := reBlankRun.FindAllStringIndex(text, -1)
	if blanks == nil {
		part(len(text), inline(text))
		return b.String()
	}
	first, last := blanks[0], blanks[len(blanks)-1]
	part(first[0], inline(text[:first[0]]))
	if first[1] < last[0] {
		// The opening marker goes on the blank run's first line, before
		// its whitespace, where unmark leaves the line break after it; the
		// end marker goes after a blank line, which unmark cuts with it.
		sep, mid := text[first[0]:first[1]], text[first[1]:last[0]]
		eol := sep[:strings.IndexByte(sep, '\n')+1]
		part(last[0], eol+"::overlay{"+attrs+" kind=new}"+sep[len(eol):]+mid+eol+eol+"::overlay-end")
	} else {
		last = first
	}
	// The markers that open the last part's block stay outside its mark.
	rest := text[last[1]:]
	lead := reBlockLead.FindString(rest)
	part(len(text), text[last[0]:last[1]]+lead+inline(rest[len(lead):]))
	if unmark(before+b.String()+after) != want {
		return text
	}
	return b.String()
}

// inlineMarked writes text, put in a line by a request (attrs naming it),
// marked: as one :overlay[…]{attrs}, with label's escapes, or, when the
// brackets of a code span or bare URL can't be balanced in one label, as
// one around each stretch between the code spans and bare URLs that hold a
// bracket, which stay outside, unmarked.
func inlineMarked(b *strings.Builder, text, attrs string) {
	mark := func(s string) {
		if s == "" {
			return
		}
		b.WriteString(":overlay[")
		l, _ := label(s)
		b.WriteString(l)
		b.WriteString("]{" + attrs + "}")
	}
	if _, ok := label(text); ok {
		mark(text)
		return
	}
	at := 0
	for _, s := range rawSpans(text) {
		if !strings.ContainsAny(text[s.Start:s.End], "[]") {
			continue
		}
		mark(text[at:s.Start])
		b.WriteString(text[s.Start:s.End])
		at = s.End
	}
	mark(text[at:])
}

// label returns text fit for a directive's label, whose end is the first ]
// that no [ before it partners, counting every bracket that no backslash
// escapes, in a code span or bare URL too: a bracket with no partner, and a
// trailing backslash, written as a character reference (&#91; &#93; &#92;),
// which unmark turns back; false when a bracket with no partner is in a
// code span or bare URL, where an escape would show.
func label(text string) (string, bool) {
	spans := rawSpans(text)
	refs := map[int]bool{}
	type opener struct {
		i    int
		code bool
	}
	var open []opener
	for i, s := 0, 0; i < len(text); i++ {
		for s < len(spans) && spans[s].End <= i {
			s++
		}
		code := s < len(spans) && spans[s].Start <= i
		switch text[i] {
		case '\\':
			if i == len(text)-1 {
				refs[i] = true
			} else if strings.IndexByte(`[]\`, text[i+1]) >= 0 {
				i++
			}
		case '[':
			open = append(open, opener{i, code})
		case ']':
			switch {
			case len(open) > 0:
				open = open[:len(open)-1]
			case code:
				return "", false
			default:
				refs[i] = true
			}
		}
	}
	for _, o := range open {
		if o.code {
			return "", false
		}
		refs[o.i] = true
	}
	var b strings.Builder
	at := 0
	for _, i := range sortedInts(refs) {
		b.WriteString(text[at:i])
		b.WriteString("&#" + strconv.Itoa(int(text[i])) + ";")
		at = i + 1
	}
	b.WriteString(text[at:])
	return b.String(), true
}

// rawSpans returns the span of each code span in text, and of each bare GFM
// URL that nothing before it might hold, in order: a mark edge can go
// round such a URL without breaking a link, its destination, emphasis or
// an autolink it is in. What might hold it is an unclosed [, a ( after a ],
// a *, ~, a _ not between two letters or digits, or a < before a letter,
// /, ! or ?; rawSpans is cautious, and leaves the URL in the mark after
// any of those. Code spans and URLs are found in one pass, as micromark
// finds them: a backtick in a URL starts no code span. A URL's span takes
// the rest of its run and the spaces after it, so that a mark after it
// starts where remark-gfm's URL has ended; remark-gfm leaves a ] before
// whitespace out of the URL, but that ] reads the same either way.
func rawSpans(text string) []Span {
	var spans []Span
	depth, held := 0, false
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '\\':
			if i+1 < len(text) && isASCIIPunct(text[i+1]) {
				i++
			}
		case '`':
			n := 1
			for i+n < len(text) && text[i+n] == '`' {
				n++
			}
			if j := closingTicks(text, i+n, n); j >= 0 {
				spans = append(spans, Span{i, j + n})
				i = j + n - 1
			} else {
				i += n - 1
			}
		case '[':
			depth++
		case ']':
			depth = max(depth-1, 0)
		case '*', '~':
			held = true
		case '_':
			held = held || i == 0 || i+1 == len(text) || !isASCIIAlnum(text[i-1]) || !isASCIIAlnum(text[i+1])
		case '(':
			held = held || i > 0 && text[i-1] == ']'
		case '<':
			held = held || i+1 < len(text) && (isASCIIAlpha(text[i+1]) || strings.IndexByte("/!?", text[i+1]) >= 0)
		case 'h', 'w', 'H', 'W':
			if e := autolinkLiteral(text, i, 0); e > i {
				for e < len(text) && text[e] > ' ' && text[e] != '<' {
					e++
				}
				for e < len(text) && (text[e] == ' ' || text[e] == '\t') {
					e++
				}
				if depth == 0 && !held {
					spans = append(spans, Span{i, e})
				}
				i = e - 1
			}
		}
	}
	return spans
}

func isASCIIAlpha(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }

func isASCIIAlnum(c byte) bool { return isASCIIAlpha(c) || c >= '0' && c <= '9' }

var reMarkRef = regexp.MustCompile(`&#(9[123]);`)

// unmark returns marked text without its marks: the blocks marked removed
// go, and the text marked new stays, with the character references label
// writes (&#91; &#93; &#92;) turned back.
func unmark(text string) string {
	if !strings.Contains(text, ":overlay") {
		return text
	}
	type cut struct {
		from, to int
		put      string
	}
	var cuts []cut
	var refs []cut
	type opened struct {
		start, end int
		kind       string
	}
	var open []opened
	var visit func(n *node)
	visit = func(n *node) {
		for _, c := range n.children {
			switch {
			case c.kind == kindTextDirective && c.name == "overlay":
				if c.attrs["kind"] == "was" {
					cuts = append(cuts, cut{from: c.start, to: c.end})
					continue
				}
				if c.label == nil || c.label.end == c.label.start {
					cuts = append(cuts, cut{from: c.start, to: c.end})
				} else {
					cuts = append(cuts, cut{from: c.start, to: c.label.start}, cut{from: c.label.end, to: c.end})
					for _, m := range reMarkRef.FindAllStringSubmatchIndex(text[c.label.start:c.label.end], -1) {
						at := c.label.start + m[0]
						if inRaw(c.raw, at) {
							continue
						}
						n, _ := strconv.Atoi(text[c.label.start+m[2] : c.label.start+m[3]])
						refs = append(refs, cut{from: at, to: c.label.start + m[1], put: string(rune(n))})
					}
				}
			case c.kind == kindLeafDirective && c.name == "overlay":
				open = append(open, opened{c.start, c.end, c.attrs["kind"]})
			case c.kind == kindLeafDirective && c.name == "overlay-end":
				var o *opened
				if len(open) > 0 {
					o = &open[len(open)-1]
					open = open[:len(open)-1]
				}
				if o == nil {
					// No marker opened it: text, not a mark.
					break
				}
				if o.kind == "old" {
					cuts = append(cuts, cut{from: o.start, to: c.end})
					break
				}
				if o.kind == "was" {
					// The line break and prefix after the old text go too.
					to := c.end
					if rest := text[to:]; strings.HasPrefix(rest, "\n") {
						to += 1 + len(rest[1:]) - len(strings.TrimLeft(rest[1:], " \t>"))
					}
					cuts = append(cuts, cut{from: o.start, to: to})
					break
				}
				// The whitespace after the opening marker stays.
				cuts = append(cuts, cut{from: o.start, to: o.start + len(trimJSSpaceEnd(text[o.start:o.end]))})
				// The blank line place puts before the end marker goes with
				// it.
				line := strings.LastIndexByte(text[:c.start], '\n')
				from := c.start
				if line > 0 {
					blank := strings.LastIndexByte(text[:line], '\n')
					if strings.TrimSuffix(text[blank+1:line], "\r") == trimJSSpaceEnd(text[line+1:c.start]) {
						from = blank
						if blank > 0 && text[blank-1] == '\r' {
							from--
						}
					}
				}
				cuts = append(cuts, cut{from: from, to: c.end})
			}
			visit(c)
		}
	}
	visit(parse(text))
	cuts = append(cuts, refs...)
	slices.SortStableFunc(cuts, func(x, y cut) int { return x.from - y.from })
	var b strings.Builder
	at := 0
	for _, c := range cuts {
		if c.from > at {
			b.WriteString(text[at:c.from])
		}
		if c.from >= at {
			b.WriteString(c.put)
		}
		at = max(at, c.to)
	}
	if at < len(text) {
		b.WriteString(text[at:])
	}
	return b.String()
}

func inRaw(raw []span, at int) bool {
	for _, s := range raw {
		if at >= s.start && at < s.end {
			return true
		}
	}
	return false
}

func sortedInts(set map[int]bool) []int {
	out := make([]int, 0, len(set))
	for i := range set {
		out = append(out, i)
	}
	sort.Ints(out)
	return out
}
