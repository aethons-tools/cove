package anchors

// marks.go: the marks model (books-requests.md, "Marks"), where a request's
// marks in a page hold all of its change, the text it removes (mf-del) and
// the text it adds (mf-ins), and a request has no slots and no hashes.
// Nothing in Jam reads it yet beside protophor's anchors; Convert writes it
// from protophor's format.

import (
	"fmt"
	"strings"
)

// MarkKind is what a mark holds: as-is text the request removes, or text
// it adds.
type MarkKind string

const (
	// Del holds as-is text that the request removes.
	Del MarkKind = "del"
	// Ins holds text that the request adds.
	Ins MarkKind = "ins"
)

// Mark is a request's mark found in a page: a container directive
// (`:::mf-del{req=…}` … `:::`) or a text directive (`:mf-ins[…]{req=…}`).
type Mark struct {
	Req  string
	Kind MarkKind
	Form Form
	// Start and End are the mark's offsets in the text.
	Start, End int
	// Inner is the span of the text the mark holds: nil when it holds
	// nothing.
	Inner *Span
	// Line is the 1-based line the mark starts on.
	Line int
	// Within lists the indexes, among the marks found with it, of the
	// marks that hold it.
	Within []int
}

var markKinds = map[string]MarkKind{"mf-del": Del, "mf-ins": Ins}

// FindMarks returns the marks in text in source order, and a bad-mark
// problem for each mf- directive that isn't a mark: one in a form the
// table doesn't list (a leaf directive, or a name other than mf-del and
// mf-ins), one without a req, a container with a label, and a container
// whose closing fence another container takes (it is left unclosed). Text
// in code is never a mark.
func FindMarks(text string) ([]Mark, []Problem) {
	var marks []Mark
	var problems []Problem
	starts := lineStarts(text)
	var visit func(n *node, within []int)
	visit = func(n *node, within []int) {
		for _, c := range n.children {
			inside := within
			if form, ok := directiveForms[c.kind]; ok && strings.HasPrefix(c.name, "mf-") {
				line := lineOf(starts, c.start)
				if m, why := toMark(c, form); why != "" {
					problems = append(problems, Problem{Level: "error", Code: "bad-mark", Line: line, Message: why})
				} else {
					m.Line = line
					m.Within = within
					marks = append(marks, m)
					inside = append(append([]int(nil), within...), len(marks)-1)
				}
			}
			visit(c, inside)
		}
	}
	visit(parse(text), []int{})
	return marks, problems
}

// toMark returns a directive's mark, or why it isn't one.
func toMark(n *node, form Form) (Mark, string) {
	kind, ok := markKinds[n.name]
	if !ok || form == Leaf {
		article := "a"
		if form == Inline {
			article = "an"
		}
		return Mark{}, fmt.Sprintf("%s can't be written as %s %s directive", n.name, article, form)
	}
	req := n.attrs["req"]
	if req == "" {
		return Mark{}, n.name + " needs a req"
	}
	m := Mark{Req: req, Kind: kind, Form: form, Start: n.start, End: n.end}
	switch form {
	case Container:
		var body []*node
		for _, c := range n.children {
			if c.isLabel {
				return Mark{}, n.name + " is a container, which takes no label"
			}
			body = append(body, c)
		}
		if !n.closed {
			return Mark{}, n.name + " has no closing fence of its own: one of a container inside it closes it, or none does"
		}
		if len(body) > 0 {
			m.Inner = &Span{body[0].start, body[len(body)-1].end}
		}
	case Inline:
		if n.label != nil && n.label.end > n.label.start {
			m.Inner = &Span{n.label.start, n.label.end}
		}
	}
	return m, ""
}
