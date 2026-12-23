// Package anchors reads and writes metafore's requests as protophor's
// request model does (bookbuild/requests/model.js, overlay.js, edit.js and
// apply.js, after the Requests page of protophor's architecture book): the
// anchors in a page or a slot's text, the text with them stripped, the hash
// rule, a request's request.yml, and a page with requests applied in memory
// (Overlay), marked as the book build's overlay plugin renders it; the
// writer, which places, drops and re-hashes anchors and writes a
// request.yml; Apply and Remove; and ApplyOps, the ops of Jam's request
// editing tools. It works on text in memory; it stores nothing.
//
// Beside it is the marks model (books-requests.md, "Marks"), which Jam
// reads and writes: FindMarks, MarkRequest with its request.yml, Check
// (AnalyzeMarks), the as-is text (StripMarks), OverlayMarks, ApplyMarks and
// RemoveMarks, and Convert, which turns books in protophor's format into it.
// Of protophor's model, Jam keeps only what Convert reads, and the editing
// engine (ApplyOps), until editing moves to marks (COV-971).
//
// Offsets are bytes in the UTF-8 text, where protophor's are UTF-16 code
// units. A page may start with a byte-order mark, which its first line
// starts after, and Overlay marks an inline slot whose text holds a blank
// line in parts; everything else is protophor's.
package anchors

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
)

// Kind is the change an anchor makes.
type Kind string

const (
	// Change replaces what the anchor encloses with its slot's text.
	Change Kind = "change"
	// Insert puts its slot's text where the anchor is.
	Insert Kind = "insert"
	// Delete removes what the anchor encloses.
	Delete Kind = "delete"
)

// Form is how an anchor is written: as a container directive (`:::`), a
// leaf directive (`::`) or a text directive (`:`).
type Form string

const (
	Container Form = "container"
	Leaf      Form = "leaf"
	Inline    Form = "inline"
)

// Span is a range of byte offsets in a text.
type Span struct{ Start, End int }

// Anchor is a request anchor found in a page or a slot's text.
type Anchor struct {
	Req  string
	ID   string
	Kind Kind
	Form Form
	// Start and End are the anchor's offsets in the text.
	Start, End int
	// Inner is the span of what the anchor encloses: nil for an insert, or
	// a change or delete that encloses nothing.
	Inner *Span
	// Line is the 1-based line the anchor starts on.
	Line int
	// Within lists the indexes, among the anchors found with it, of the
	// anchors that enclose it.
	Within []int
}

// Place is where an anchor or problem is: a page, by its path under
// metafore/books/, or a request's slot, whose text it is in.
type Place struct {
	Page string `json:"page,omitempty"`
	Req  string `json:"req,omitempty"`
	Slot string `json:"slot,omitempty"`
}

// Problem is a finding about a request or an anchor (metafore-requests.md,
// "The findings"): level "error" for what makes the format unreadable, and
// "decision" for what a person or agent settles.
type Problem struct {
	Level   string `json:"level"`
	Code    string `json:"code"`
	Req     string `json:"req,omitempty"`
	Slot    string `json:"slot,omitempty"`
	Field   string `json:"field,omitempty"`
	Place   *Place `json:"place,omitempty"`
	Line    int    `json:"line,omitempty"`
	Message string `json:"message"`
}

var directiveForms = map[kind]Form{
	kindContainerDirective: Container,
	kindLeafDirective:      Leaf,
	kindTextDirective:      Inline,
}

var anchorKinds = map[Form]map[string]Kind{
	Container: {"mf-change": Change, "mf-delete": Delete},
	Leaf:      {"mf-insert": Insert},
	Inline:    {"mf-change": Change, "mf-insert": Insert},
}

// FindAnchors returns the request anchors in text (a page, or a slot's
// text) in source order, and a bad-anchor problem for each mf- directive
// that isn't an anchor. Text in code is never an anchor.
func FindAnchors(text string) ([]Anchor, []Problem) {
	var anchors []Anchor
	var problems []Problem
	starts := lineStarts(text)
	var visit func(n *node, within []int)
	visit = func(n *node, within []int) {
		for _, c := range n.children {
			inside := within
			if form, ok := directiveForms[c.kind]; ok && strings.HasPrefix(c.name, "mf-") {
				line := lineOf(starts, c.start)
				if a, why := toAnchor(c, form); why != "" {
					problems = append(problems, Problem{Level: "error", Code: "bad-anchor", Line: line, Message: why})
				} else {
					a.Line = line
					a.Within = within
					anchors = append(anchors, a)
					inside = append(append([]int(nil), within...), len(anchors)-1)
				}
			}
			visit(c, inside)
		}
	}
	visit(parse(text), []int{})
	return anchors, problems
}

// toAnchor returns a directive's anchor, or why it isn't one.
func toAnchor(n *node, form Form) (Anchor, string) {
	kind, ok := anchorKinds[form][n.name]
	if !ok {
		article := "a"
		if form == Inline {
			article = "an"
		}
		return Anchor{}, fmt.Sprintf("%s can't be written as %s %s directive", n.name, article, form)
	}
	req, id := n.attrs["req"], n.attrs["id"]
	if req == "" || id == "" {
		return Anchor{}, n.name + " needs a req and an id"
	}
	a := Anchor{Req: req, ID: id, Kind: kind, Form: form, Start: n.start, End: n.end}
	if kind == Insert {
		return a, ""
	}
	switch form {
	case Container:
		var body []*node
		for _, c := range n.children {
			if !c.isLabel {
				body = append(body, c)
			}
		}
		if len(body) > 0 {
			a.Inner = &Span{body[0].start, body[len(body)-1].end}
		}
	case Inline:
		if n.label != nil && n.label.end > n.label.start {
			a.Inner = &Span{n.label.start, n.label.end}
		}
	}
	return a, ""
}

// Strip returns text with its anchors stripped: a change or delete keeps
// what it encloses, and an insert goes.
func Strip(text string) string {
	anchors, _ := FindAnchors(text)
	return StripSpan(text, anchors, 0, len(text))
}

// StripPage is Strip for a page written out whole, as book_export writes
// it: a line that stripping an anchor leaves blank goes, and so does a blank
// line it would leave next to another blank line or at either end of the
// page. Strip keeps those lines, so a page whose anchors stood between
// blocks would come out with runs of blank lines. It hashes as Strip does.
func StripPage(text string) string {
	const mark = cutMark
	if strings.Contains(text, mark) {
		return Strip(text)
	}
	anchors, _ := FindAnchors(text)
	return pageLines(stripSpan(text, anchors, 0, len(text), mark), mark)
}

// cutMark is what StripPage and StripMarksPage put where a cut was.
const cutMark = "\x00"

// pageLines returns stripped, a page's text with mark where each cut was,
// as StripPage writes it out: a line that a cut leaves blank goes, and so
// does a blank line it would leave next to another blank line or at either
// end of the page.
func pageLines(stripped, mark string) string {
	blank := func(line string) bool { return strings.Trim(line, " \t\r\n") == "" }
	var out []string
	gap := false // a line was dropped since the last line that isn't blank
	for _, line := range strings.SplitAfter(stripped, "\n") {
		cut := strings.Contains(line, mark)
		line = strings.ReplaceAll(line, mark, "")
		switch {
		case cut && blank(line):
			gap = true
			continue
		case gap && blank(line) && (len(out) == 0 || blank(out[len(out)-1])):
			continue
		case !blank(line):
			gap = false
		}
		out = append(out, line)
	}
	for gap && len(out) > 0 && blank(out[len(out)-1]) {
		out = out[:len(out)-1]
	}
	return strings.Join(out, "")
}

// StripSpan returns text from start to end with the anchors in it stripped.
// anchors are FindAnchors(text)'s; an anchor that isn't wholly in the span
// is kept.
func StripSpan(text string, anchors []Anchor, start, end int) string {
	return stripSpan(text, anchors, start, end, "")
}

// stripSpan is StripSpan, with mark put where each cut was.
func stripSpan(text string, anchors []Anchor, start, end int, mark string) string {
	type cut struct{ from, to int }
	var cuts []cut
	for _, a := range anchors {
		if a.Start < start || a.End > end {
			continue
		}
		if a.Inner != nil {
			cuts = append(cuts, cut{a.Start, a.Inner.Start}, cut{a.Inner.End, a.End})
		} else {
			cuts = append(cuts, cut{a.Start, a.End})
		}
	}
	slices.SortStableFunc(cuts, func(x, y cut) int { return x.from - y.from })
	var b strings.Builder
	at := start
	for _, c := range cuts {
		if c.from > at {
			b.WriteString(text[at:c.from])
		}
		if c.to > at {
			b.WriteString(mark)
		}
		at = max(at, c.to)
	}
	if at < end {
		b.WriteString(text[at:end])
	}
	return b.String()
}

// Hash returns the hash of text whose anchors are already stripped: sha256
// of the text with each run of whitespace collapsed to one space, and none
// at the ends, as `sha256:` and 64 hexadecimal digits.
func Hash(text string) string {
	sum := sha256.Sum256([]byte(collapseSpace(text)))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// EnclosedHash returns the hash of what anchor a (one of anchors, found in
// text) encloses, as a slot's `anchored` holds it.
func EnclosedHash(text string, anchors []Anchor, a Anchor) string {
	if a.Inner == nil {
		return Hash("")
	}
	return Hash(StripSpan(text, anchors, a.Inner.Start, a.Inner.End))
}

// PageHash returns the hash of a whole page, as `removes` holds it.
func PageHash(text string) string {
	return Hash(Strip(text))
}

// isJSSpace is JavaScript's \s: what String.prototype.trim and the hash's
// whitespace runs take as whitespace.
func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

func collapseSpace(text string) string {
	var b strings.Builder
	space := false
	for _, r := range text {
		if isJSSpace(r) {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	return b.String()
}

func trimJSSpace(s string) string { return strings.TrimFunc(s, isJSSpace) }

func trimJSSpaceEnd(s string) string { return strings.TrimRightFunc(s, isJSSpace) }
