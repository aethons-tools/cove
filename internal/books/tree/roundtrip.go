package tree

// roundtrip.go: NormalizeMarkdown and RoundTrip check that a page's Markdown
// converts to a tree and back without loss (books-tree.md, "Converting and the
// round trip").

import (
	"encoding/json"
	"fmt"
	"html"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/aethons-tools/cove/internal/books/anchors"
)

// edit replaces src[start:end] with repl.
type edit struct {
	start, end int
	repl       string
}

func applyEdits(src string, edits []edit) string {
	sort.SliceStable(edits, func(i, j int) bool { return edits[i].start < edits[j].start })
	var b strings.Builder
	at := 0
	for _, e := range edits {
		if e.start < at {
			continue // overlaps an earlier edit
		}
		b.WriteString(src[at:e.start])
		b.WriteString(e.repl)
		at = e.end
	}
	b.WriteString(src[at:])
	return b.String()
}

var (
	reBullet    = regexp.MustCompile(`^[*+-][ \t]*`)
	reOrdered   = regexp.MustCompile(`^[0-9]+[.)][ \t]*`)
	reTaskBox   = regexp.MustCompile(`^\[[xX ]\]`)
	reEscape    = regexp.MustCompile("\\\\([!-/:-@\\[-`{-~])")
	reColonLead = regexp.MustCompile(`^:{3,}`)
)

// NormalizeMarkdown applies the ten rules of the round trip's closed list to
// src, a page at pagePath (books-tree.md, "Converting and the round trip"):
//
//  1. emphasis, strong and delete delimiters are dropped
//  2. list markers become "* " or "N. " and task boxes "[x]"
//  3. table lines lose their padding and delimiter rows their spelling
//  4. a link to the page's own file name becomes a bare "#fragment"
//  5. a BOM and CRLF line endings go
//  6. backslash escapes and character references are resolved
//  7. container fences of three or more colons become three
//  8. each line is trimmed of outer white space
//  9. blank lines go
//  10. a code span's backtick run becomes the shortest one that is valid
func NormalizeMarkdown(pagePath, src string) string {
	// Rule 5, first so that offsets are those the parser reads.
	src = strings.TrimPrefix(src, "\uFEFF")
	src = strings.ReplaceAll(src, "\r\n", "\n")

	// Rules 1 to 3: structural, at offsets from the parser.
	syn := anchors.ParseSyntax(src)
	var point []edit
	var tables []tableEdit
	var inline func(in []*anchors.InlineNode)
	inline = func(in []*anchors.InlineNode) {
		for _, n := range in {
			if n.Start >= 0 && n.End <= len(src) && n.End > n.Start {
				switch n.Kind {
				case "inlineCode":
					if e, ok := codeSpanEdit(src, n); ok {
						point = append(point, e)
					}
				case "emphasis":
					point = append(point, edit{n.Start, n.Start + 1, ""}, edit{n.End - 1, n.End, ""})
				case "strong":
					point = append(point, edit{n.Start, n.Start + 2, ""}, edit{n.End - 2, n.End, ""})
				case "delete":
					s := n.Start
					for s < n.End && src[s] == '~' {
						s++
					}
					e := n.End
					for e > s && src[e-1] == '~' {
						e--
					}
					point = append(point, edit{n.Start, s, ""}, edit{e, n.End, ""})
				}
			}
			inline(n.Children)
		}
	}
	var walk func(bs []*anchors.Block)
	walk = func(bs []*anchors.Block) {
		for _, b := range bs {
			inline(b.Inlines)
			inline(b.DirLabel)
			for _, row := range b.Rows {
				for _, cell := range row {
					inline(cell)
				}
			}
			switch b.Kind {
			case "listItem":
				point = append(point, listMarkerEdits(src, b)...)
			case "table":
				tables = append(tables, tableEdits(src, b)...)
			}
			walk(b.Children)
		}
	}
	walk(syn.Blocks)

	var edits []edit
	for _, t := range tables {
		var cells []string
		for _, c := range t.cells {
			var inner []edit
			for _, e := range point {
				if e.start >= c.span.Start && e.end <= c.span.End {
					inner = append(inner, edit{e.start - c.span.Start, e.end - c.span.Start, e.repl})
				}
			}
			text := strings.TrimSpace(applyEdits(src[c.span.Start:c.span.End], inner))
			if c.delim {
				text = c.align
			}
			cells = append(cells, text)
		}
		edits = append(edits, edit{t.start, t.end, "| " + strings.Join(cells, " | ") + " |"})
	}
	for _, e := range point {
		inside := false
		for _, t := range tables {
			if e.start >= t.start && e.end <= t.end {
				inside = true
				break
			}
		}
		if !inside {
			edits = append(edits, e)
		}
	}
	src = applyEdits(src, edits)

	// Rule 4.
	src = strings.ReplaceAll(src, "]("+path.Base(pagePath)+"#", "](#")

	// Rule 6.
	lines := strings.Split(src, "\n")
	for i, l := range lines {
		l = strings.TrimSuffix(l, "\\")
		l = reEscape.ReplaceAllString(l, "$1")
		lines[i] = html.UnescapeString(l)
	}
	// Rules 7 to 9.
	out := lines[:0]
	for _, l := range lines {
		l = strings.TrimSpace(l)
		l = reColonLead.ReplaceAllString(l, ":::")
		l = strings.TrimSpace(l)
		if l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// codeSpanEdit rewrites an inline code span n to the shortest valid delimiter
// run (rule 10), with the padding that run needs.
func codeSpanEdit(src string, n *anchors.InlineNode) (edit, bool) {
	span := src[n.Start:n.End]
	k := 0
	for k < len(span) && span[k] == '`' {
		k++
	}
	if k == 0 || len(span) < 2*k || strings.Count(span[len(span)-k:], "`") != k {
		return edit{}, false
	}
	value := span[k : len(span)-k]
	if len(value) >= 2 && value[0] == ' ' && value[len(value)-1] == ' ' && strings.TrimSpace(value) != "" {
		value = value[1 : len(value)-1]
	}
	repl := spanOf(value)
	if repl == span {
		return edit{}, false
	}
	return edit{n.Start, n.End, repl}, true
}

// listMarkerEdits rewrites a list item's marker (rule 2).
func listMarkerEdits(src string, b *anchors.Block) []edit {
	if b.Start < 0 || b.Start >= len(src) {
		return nil
	}
	rest := src[b.Start:]
	var edits []edit
	var m string
	if m = reBullet.FindString(rest); m != "" {
		edits = append(edits, edit{b.Start, b.Start + len(m), "* "})
	} else if m = reOrdered.FindString(rest); m != "" {
		digits := strings.TrimRight(strings.TrimRight(m, " \t"), ".)")
		edits = append(edits, edit{b.Start, b.Start + len(m), digits + ". "})
	} else {
		return nil
	}
	if b.Checked != nil {
		after := b.Start + len(m)
		if box := reTaskBox.FindString(src[after:]); box != "" && box != "[ ]" {
			edits = append(edits, edit{after, after + len(box), "[x]"})
		}
	}
	return edits
}

type tableCell struct {
	span  anchors.Span
	delim bool
	align string
}

// tableEdit is one table line, from its first pipe to its last (rule 3).
type tableEdit struct {
	start, end int
	cells      []tableCell
}

func tableEdits(src string, b *anchors.Block) []tableEdit {
	var out []tableEdit
	for li, line := range b.Cells {
		if len(line) == 0 {
			continue
		}
		start := line[0].Start
		s := start
		for s > 0 && (src[s-1] == ' ' || src[s-1] == '\t') {
			s--
		}
		if s > 0 && src[s-1] == '|' {
			start = s - 1
		}
		end := line[len(line)-1].End
		for end < len(src) && (src[end] == ' ' || src[end] == '\t') {
			end++
		}
		if end < len(src) && src[end] == '|' {
			end++
		} else {
			end = line[len(line)-1].End
		}
		t := tableEdit{start: start, end: end}
		for ci, sp := range line {
			c := tableCell{span: sp}
			if li == 1 {
				c.delim = true
				c.align = "---"
				if ci < len(b.Align) {
					switch b.Align[ci] {
					case "left":
						c.align = ":--"
					case "right":
						c.align = "--:"
					case "center":
						c.align = ":-:"
					}
				}
			}
			t.cells = append(t.cells, c)
		}
		out = append(out, t)
	}
	return out
}

// recorder counts the ids FromMarkdown asks for.
type recorder struct{ n int }

func (r *recorder) Next() string { r.n++; return fmt.Sprintf("n%d", r.n) }

// replayer gives back p's ids in pre-order, the page id first, then fresh ones.
type replayer struct {
	ids   []string
	fresh Counter
}

func (r *replayer) Next() string {
	if len(r.ids) > 0 {
		id := r.ids[0]
		r.ids = r.ids[1:]
		return id
	}
	return r.fresh.Next()
}

func preorderIDs(n *Node, out *[]string) {
	if n == nil {
		return
	}
	if id := n.ID(); id != "" {
		*out = append(*out, id)
	}
	for _, c := range n.Content {
		preorderIDs(c, out)
	}
}

// view is the part of a page the round trip compares.
func view(p *Page) string {
	b, err := json.Marshal(struct {
		Doc   *Node   `json:"doc"`
		Front []Field `json:"front"`
		Title string  `json:"title"`
	}{p.Doc, p.Front, p.Title})
	if err != nil {
		return err.Error()
	}
	return string(b)
}

// RoundTrip checks that p, converted from src, writes back to the same text
// and reads back as the same tree. It reports at most one problem for each of
// three checks: round-trip-text (a decision), round-trip-ids and
// round-trip-tree (errors) (books-tree.md, "Converting and the round trip").
// o.FilePath is src's file's path in its book, when src is a file of a
// project's old Markdown books.
func RoundTrip(src string, p *Page, links LinkResolver, o MarkdownOptions) []Problem {
	var out []Problem
	report := func(level, code, format string, args ...any) {
		out = append(out, Problem{Level: level, Code: code, Page: p.ID, Message: fmt.Sprintf(format, args...)})
	}
	want := view(p)

	plain := o
	plain.IDs = false
	untagged := ToMarkdown(p, plain)

	// 1. Text.
	got, orig := NormalizeMarkdown(o.FilePath, untagged), NormalizeMarkdown(o.FilePath, src)
	if got != orig {
		gl, ol := strings.Split(got, "\n"), strings.Split(orig, "\n")
		i := 0
		for i < len(gl) && i < len(ol) && gl[i] == ol[i] {
			i++
		}
		var g, w string
		if i < len(gl) {
			g = gl[i]
		}
		if i < len(ol) {
			w = ol[i]
		}
		report("decision", "round-trip-text", "line %d of the normalised text reads %q; the page has %q", i+1, g, w)
	}

	// 2. Ids.
	tagged := o
	tagged.IDs = true
	rec := &recorder{}
	q, _ := fromMarkdown(p.Book, o.FilePath, ToMarkdown(p, tagged), rec, nil, o.FilePath != "")
	q.ID = p.ID
	resolveLinks(q, o.FilePath, links)
	switch {
	case rec.n > 1:
		report("error", "round-trip-ids", "reading the tagged text allocated %d ids besides the page's", rec.n-1)
	case view(q) != want:
		report("error", "round-trip-ids", "the tagged text reads back as a different tree: %s", firstDiff(want, view(q)))
	}

	// 3. Tree.
	rep := &replayer{}
	if len(p.ID) > 0 {
		rep.ids = append(rep.ids, "n"+p.ID[1:])
	} else {
		rep.ids = append(rep.ids, rep.fresh.Next())
	}
	if p.Doc != nil {
		preorderIDs(p.Doc, &rep.ids)
	}
	rep.fresh.N = 1 << 40
	q, _ = fromMarkdown(p.Book, o.FilePath, untagged, rep, nil, o.FilePath != "")
	q.ID = p.ID
	resolveLinks(q, o.FilePath, links)
	if v := view(q); v != want {
		report("error", "round-trip-tree", "the untagged text reads back as a different tree: %s", firstDiff(want, v))
	}
	return out
}

// firstDiff names where two JSON texts first differ.
func firstDiff(a, b string) string {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	lo := i - 20
	if lo < 0 {
		lo = 0
	}
	cut := func(s string) string {
		hi := i + 40
		if hi > len(s) {
			hi = len(s)
		}
		if lo > len(s) {
			return ""
		}
		return s[lo:hi]
	}
	return fmt.Sprintf("at byte %d, want ...%s..., got ...%s...", i, cut(a), cut(b))
}
