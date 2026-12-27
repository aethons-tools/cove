package anchors

// markapply.go: the marks model's as-is text (StripMarks), which the
// conversion to the block model reads (the architecture book's books-tree.md).

import (
	"slices"
	"strconv"
	"strings"
)

// StripMarks returns text as-is: each mf-ins goes with what it holds, and
// each mf-del keeps what it holds, its markup cut. The line break and
// indentation between a change's mf-del and its mf-ins go with the mf-ins,
// so a change's as-is text is what its mf-del holds, in its place.
func StripMarks(text string) string { return stripMarks(text, "") }

// stripMarks is StripMarks, with mark put where each cut was.
func stripMarks(text, mark string) string {
	marks, _ := FindMarks(text)
	type cut struct{ from, to int }
	var cuts []cut
	for i, m := range marks {
		switch {
		case m.Kind == Ins:
			from := m.Start
			if d := changeDel(text, marks, i); d >= 0 {
				from = marks[d].End
			}
			cuts = append(cuts, cut{from, m.End})
		case m.Inner == nil:
			cuts = append(cuts, cut{m.Start, m.End})
		default:
			cuts = append(cuts, cut{m.Start, m.Inner.Start}, cut{m.Inner.End, m.End})
		}
	}
	slices.SortStableFunc(cuts, func(x, y cut) int { return x.from - y.from })
	var b strings.Builder
	at := 0
	for _, c := range cuts {
		if c.from > at {
			b.WriteString(text[at:c.from])
		}
		if c.to > at {
			b.WriteString(mark)
		}
		at = max(at, c.to)
	}
	if at < len(text) {
		b.WriteString(text[at:])
	}
	return b.String()
}

// changeDel returns the index of the mf-del that makes a change with the
// mf-ins marks[i]: one of the same request and form, in the same marks,
// right before it, with nothing between them but, for a container, line
// breaks, indentation and block quote markers. It is -1 when marks[i] has
// none.
func changeDel(text string, marks []Mark, i int) int {
	m := marks[i]
	if m.Kind != Ins {
		return -1
	}
	d := -1
	for j := i - 1; j >= 0; j-- {
		if marks[j].End <= m.Start && (d < 0 || marks[j].End > marks[d].End) {
			d = j
		}
	}
	if d < 0 {
		return -1
	}
	del := marks[d]
	if del.Kind != Del || del.Req != m.Req || del.Form != m.Form || !slices.Equal(del.Within, m.Within) {
		return -1
	}
	gap := text[del.End:m.Start]
	if m.Form == Inline && gap != "" || strings.Trim(gap, " \t\r\n>") != "" {
		return -1
	}
	return d
}

// pairedIns returns the index of the mf-ins that makes a change with the
// mf-del marks[d], or -1.
func pairedIns(text string, marks []Mark, d int) int {
	for i := d + 1; i < len(marks); i++ {
		if marks[i].Start >= marks[d].End {
			if changeDel(text, marks, i) == d {
				return i
			}
			return -1
		}
	}
	return -1
}

// ownParent returns the index of the innermost mark of marks[i]'s request
// that holds it, or -1.
func ownParent(marks []Mark, i int) int {
	w := marks[i].Within
	for k := len(w) - 1; k >= 0; k-- {
		if marks[w[k]].Req == marks[i].Req {
			return w[k]
		}
	}
	return -1
}

// settleEdits returns the edits that settle request id's marks in text
// whose innermost mark of id around them is marks[parent] (-1: none). A
// change, an mf-del and the mf-ins right after it, is settled as one: the
// text kept takes the place of both.
func settleEdits(text string, marks []Mark, id string, apply bool, parent int) []edit {
	var edits []edit
	paired := map[int]bool{}
	for i, m := range marks {
		if m.Req != id || paired[i] || ownParent(marks, i) != parent {
			continue
		}
		start, end, kept := m.Start, m.End, -1
		if (m.Kind == Ins) == apply {
			kept = i
		}
		if m.Kind == Del {
			if k := pairedIns(text, marks, i); k >= 0 {
				paired[k] = true
				end = marks[k].End
				if apply {
					kept = k
				}
			}
		}
		put := ""
		if kept >= 0 {
			put = markContent(text, marks, kept, id, apply)
		}
		switch {
		case m.Form != Inline:
			edits = append(edits, blockEdit(text, start, end, put, true))
		case put == "" && m.Kind == Ins:
			edits = append(edits, blockEdit(text, start, end, "", false))
		default:
			edits = append(edits, edit{start, end, put})
		}
	}
	return edits
}

// markContent returns the text that marks[i] holds, with the marks of id
// in it settled: a container's lines without the indentation and block
// quote markers of its line, and an mf-ins's text without the character
// references that make a bracket fit in a text directive's label.
func markContent(text string, marks []Mark, i int, id string, apply bool) string {
	m := marks[i]
	if m.Inner == nil {
		return ""
	}
	inner := spliceSpan(text, m.Inner.Start, m.Inner.End, settleEdits(text, marks, id, apply, i))
	if m.Form == Inline {
		if m.Kind == Ins {
			inner = unlabel(inner)
		}
		return inner
	}
	pad := markPad(text[lineStart(text, m.Start):m.Start])
	lines := strings.Split(strings.ReplaceAll(inner, "\r\n", "\n"), "\n")
	for k, l := range lines {
		switch {
		case k == 0:
		case strings.HasPrefix(l, pad):
			lines[k] = l[len(pad):]
		case strings.TrimRightFunc(l, isJSSpace) == trimJSSpaceEnd(pad):
			lines[k] = ""
		}
	}
	return strings.Join(lines, "\n")
}

// markPad returns the indentation and block quote markers that a block
// mark's lines after its first carry, from the text before it on its line
// (a list item's marker counts as indentation); "" when other text is
// there.
func markPad(lead string) string {
	if !reLead.MatchString(lead) {
		return ""
	}
	return strings.Map(func(r rune) rune {
		if r == '>' || isJSSpace(r) {
			return r
		}
		return ' '
	}, lead)
}

// unlabel returns a text directive's label as the text it holds: the
// character references label writes for a bracket or backslash (&#91; &#93;
// &#92;) turned back, but in code, a bare URL, and the labels of the marks
// in it.
func unlabel(s string) string {
	if !strings.Contains(s, "&#") {
		return s
	}
	var skip []Span
	skip = append(skip, rawSpans(s)...)
	marks, _ := FindMarks(s)
	for _, m := range marks {
		skip = append(skip, Span{m.Start, m.End})
	}
	var b strings.Builder
	at := 0
	for _, r := range reMarkRef.FindAllStringSubmatchIndex(s, -1) {
		if slices.ContainsFunc(skip, func(x Span) bool { return r[0] >= x.Start && r[0] < x.End }) {
			continue
		}
		n, _ := strconv.Atoi(s[r[2]:r[3]])
		b.WriteString(s[at:r[0]])
		b.WriteRune(rune(n))
		at = r[1]
	}
	b.WriteString(s[at:])
	return b.String()
}

// spliceSpan returns text from start to end with edits made, each cut to
// the span.
func spliceSpan(text string, start, end int, edits []edit) string {
	shifted := make([]edit, 0, len(edits))
	for _, e := range edits {
		from, to := max(e.from, start), min(e.to, end)
		if from > to {
			continue
		}
		shifted = append(shifted, edit{from - start, to - start, e.put})
	}
	return splice(text[start:end], shifted)
}

// markFrontPages returns the pages r's front entries change, in the order
// first named, each with its entries.
func markFrontPages(r *MarkRequest) ([]string, map[string][]FrontEntry) {
	var pages []string
	by := map[string][]FrontEntry{}
	for _, f := range r.Front {
		if _, ok := by[f.Page]; !ok {
			pages = append(pages, f.Page)
		}
		by[f.Page] = append(by[f.Page], FrontEntry{Page: f.Page, Field: f.Field, Text: f.Text})
	}
	return pages, by
}
