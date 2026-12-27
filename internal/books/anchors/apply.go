package anchors

// apply.go: the edits that settling a mark makes to a page's text, as
// the book build's request apply made them: a block's lines go with it, and
// a blank line keeps blocks apart where it was.

import (
	"regexp"
	"slices"
	"sort"
	"strings"
)

// edit replaces text's span from..to with put.
type edit struct {
	from, to int
	put      string
}

var (
	reQuoteLead       = regexp.MustCompile(`^[ \t>]*$`)
	reQuoteLeadPrefix = regexp.MustCompile(`^[ \t>]*`)
	reIndentLead      = regexp.MustCompile(`^[ \t]*`)
	reEndBlank        = regexp.MustCompile(`^[ \t]*\r?$`)
	reItemLead        = regexp.MustCompile(`^([-*+]|\d{1,9}[.)])[ \t]+$`)
	reListItem        = regexp.MustCompile(`^([-*+]|\d{1,9}[.)])([ \t]|$)`)
	reInterrupts      = regexp.MustCompile(`^([-*+]|1[.)])[ \t]+\S`)
)

// blockEdit returns the edit that puts blocks, put, in place of the span
// start..end of text, or cuts the span when put is empty. When the span is
// alone on its lines, the lines go with it, and, unless apart is false, a
// blank line goes in wherever the lines on either side would otherwise run
// together into one paragraph.
func blockEdit(text string, start, end int, put string, apart bool) edit {
	from := lineStart(text, start)
	to := lineEndNL(text, end)
	lead := text[from:start]
	pad := strings.Map(func(r rune) rune {
		if r == '>' || isJSSpace(r) {
			return r
		}
		return ' '
	}, lead)
	eol := eolOf(text)
	if !alone(text, start, end, put == "") {
		return edit{start, end, indentLines(put, pad, eol)}
	}
	// A blank line keeps the markers of pad, up to its last >.
	blank := eol
	if i := strings.LastIndexByte(pad, '>'); i >= 0 {
		blank = pad[:i+1] + eol
	}
	var above, below *string
	if from > bomLen(text) {
		l := lineText(text, lineStart(text, from-1))
		above = &l
	}
	if to < len(text) {
		l := lineText(text, to+1)
		below = &l
	}
	next := to
	if to < len(text) {
		next = to + 1
	}
	listed := itemAbove(text, from)
	if put == "" {
		gap := ""
		if apart && above != nil && below != nil && runTogether(*above, *below, listed) {
			gap = blank
		}
		return edit{from, next, gap}
	}
	lines := strings.Split(put, "\n")
	withPut := text[:from] + put + "\n"
	var b strings.Builder
	if above != nil && runTogether(*above, lines[0], listed) {
		b.WriteString(blank)
	}
	b.WriteString(lead + indentLines(put, pad, eol))
	if next > to {
		b.WriteString(eol)
	}
	if below != nil && runTogether(lines[len(lines)-1], *below, itemAbove(withPut, len(withPut))) {
		b.WriteString(blank)
	}
	return edit{from, next, b.String()}
}

// alone says whether nothing but indentation and block quote markers shares
// the lines of text's span start..end; with item, a list item's marker may
// too, when what the span cuts is all the item holds: no line below is
// indented into the item, to its column.
func alone(text string, start, end int, item bool) bool {
	lead := text[lineStart(text, start):start]
	if !reEndBlank.MatchString(text[end:lineEndNL(text, end)]) {
		return false
	}
	if reQuoteLead.MatchString(lead) {
		return true
	}
	if !item || !reItemLead.MatchString(strings.TrimLeft(lead, " \t>")) {
		return false
	}
	for s := lineEndNL(text, end) + 1; s < len(text); s = lineEndNL(text, s) + 1 {
		l := lineText(text, s)
		if strings.TrimLeft(l, " \t>") == "" {
			continue
		}
		indent := reIndentLead.FindString(l)
		if strings.Contains(lead, ">") {
			indent = reQuoteLeadPrefix.FindString(l)
		}
		return column(indent) < column(lead)
	}
	return true
}

// column returns the column that s, from the start of a line, ends at,
// with tabs expanded to stops of 4, as CommonMark takes them.
func column(s string) int {
	c := 0
	for _, r := range s {
		if r == '\t' {
			c += 4 - c%4
		} else {
			c++
		}
	}
	return c
}

// itemAbove says whether the paragraph that ends just before offset at in
// text is in a list item: one of its lines starts one.
func itemAbove(text string, at int) bool {
	for s := at; s > bomLen(text); {
		s = lineStart(text, s-1)
		l := strings.TrimLeft(lineText(text, s), " \t>")
		if l == "" {
			return false
		}
		if reListItem.MatchString(l) {
			return true
		}
	}
	return false
}

// runTogether says whether line below, put right after line above, would
// join it in one paragraph: both hold text, and below doesn't start a list
// item, which a blank line between would make loose. A list item
// interrupts a paragraph only when it isn't empty and, if it's ordered,
// starts at 1; any item follows a paragraph in another (listed).
func runTogether(above, below string, listed bool) bool {
	x, y := strings.TrimLeft(above, " \t>"), strings.TrimLeft(below, " \t>")
	if x == "" || y == "" {
		return false
	}
	if listed && reListItem.MatchString(y) {
		return false
	}
	return !reInterrupts.MatchString(y)
}

// lineEndNL returns the offset of the newline that ends at's line, or
// text's length on its last line.
func lineEndNL(text string, at int) int {
	if i := strings.IndexByte(text[at:], '\n'); i >= 0 {
		return at + i
	}
	return len(text)
}

// lineText returns the line that starts at from, without its line ending.
func lineText(text string, from int) string {
	return strings.TrimSuffix(text[from:lineEndNL(text, from)], "\r")
}

// eolOf returns text's line ending, which the text put in it takes.
func eolOf(text string) string {
	if strings.Contains(text, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

// indentLines puts prefix before each of text's lines but the first,
// trimmed on a blank line, and ends each line with eol.
func indentLines(text, prefix, eol string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		switch {
		case i == 0:
		case l != "":
			lines[i] = prefix + l
		default:
			lines[i] = trimJSSpaceEnd(prefix)
		}
	}
	return strings.Join(lines, eol)
}

// splice makes edits to text. Cuts (edits that put no text but a blank
// line) may overlap, as when a mark is nested in another of its request,
// and an overlapping cut's blank line is dropped; edits that put text may
// not, and the later one of those is dropped.
func splice(text string, edits []edit) string {
	sorted := slices.Clone(edits)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].from != sorted[j].from {
			return sorted[i].from < sorted[j].from
		}
		return sorted[i].to < sorted[j].to
	})
	var b strings.Builder
	at := 0
	for _, e := range sorted {
		put := e.put
		if e.from < at {
			put = ""
		}
		if e.from > at {
			b.WriteString(text[at:e.from])
		}
		b.WriteString(put)
		at = max(at, e.to)
	}
	return b.String() + text[at:]
}

// lineStart returns the offset of the start of the line at offset at; the
// first line starts after a byte-order mark.
func lineStart(text string, at int) int {
	if i := strings.LastIndexByte(text[:at], '\n'); i >= 0 {
		return i + 1
	}
	return min(at, bomLen(text))
}
