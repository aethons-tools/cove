package anchors

// strip.go: the anchors of protophor's format in a page, found and
// stripped. Only tests read them now, to turn the snapshot of cove's books
// in protophor's format (testdata/cove-metafore.tar.gz) into plain text.

import (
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
	return stripSpan(text, anchors, 0, len(text), "")
}

// stripSpan returns text from start to end with the anchors in it stripped
// (an anchor that isn't wholly in the span is kept), and mark put where each
// cut was.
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
