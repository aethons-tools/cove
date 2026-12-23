package anchors

// edit.go: what the editing engine (ops.go, diff.go) reads a page's text
// with: the line of text a span is in and its inline markup, and the
// refusal it, ApplyMarks and RemoveMarks return.

import (
	"fmt"
	"regexp"
	"strings"
)

// Refusal is the error ApplyOps, ApplyMarks and RemoveMarks return when
// the format or a request's state doesn't allow what was asked: Reasons
// says why, one entry per reason.
type Refusal struct {
	Command string
	ID      string
	Reasons []string
}

func (e *Refusal) Error() string {
	return fmt.Sprintf("%s %s: refused: %s", e.Command, e.ID, strings.Join(e.Reasons, "; "))
}

func refusal(command, id string, reasons ...string) *Refusal {
	return &Refusal{Command: command, ID: id, Reasons: reasons}
}

// isTextBlock says whether n is a block whose children are a line of text,
// where an anchor takes the inline form: a paragraph (or a definition
// term) or a heading.
func isTextBlock(t *textTree, n *node) bool {
	return (n.kind == kindParagraph || n.kind == kindHeading) && len(t.inlines[n]) > 0
}

// walkNodes calls fn on every block under n, parents first.
func walkNodes(n *node, fn func(*node)) {
	for _, c := range n.children {
		fn(c)
		walkNodes(c, fn)
	}
}

// textBlock returns the deepest line of text (a paragraph, heading or
// term) whose text holds the span from start to end, or nil.
func textBlock(t *textTree, start, end int) *node {
	var found *node
	walkNodes(t.root, func(n *node) {
		if !isTextBlock(t, n) {
			return
		}
		kids := t.inlines[n]
		if kids[0].start <= start && end <= kids[len(kids)-1].end {
			found = n
		}
	})
	return found
}

// widen returns the span from start to end in a line of text, widened until
// it cuts no inline node but text.
func widen(nodes []*inline, start, end int) Span {
	span := Span{start, end}
	for changed := true; changed; {
		changed = false
		walkInlines(nodes, func(n *inline) {
			if n.kind == "text" {
				return
			}
			if (n.start < span.Start && span.Start < n.end) || (n.start < span.End && span.End < n.end) {
				span.Start = min(span.Start, n.start)
				span.End = max(span.End, n.end)
				changed = true
			}
		})
	}
	return span
}

var (
	reBlankEnd   = regexp.MustCompile(`(^|\n)[ \t]*\r?\n$`)
	reBlankStart = regexp.MustCompile(`^[ \t]*\r?\n`)
)

// lineStart returns the offset of the start of the line at offset at; the
// first line starts after a byte-order mark.
func lineStart(text string, at int) int {
	if i := strings.LastIndexByte(text[:at], '\n'); i >= 0 {
		return i + 1
	}
	return min(at, bomLen(text))
}

// lineEnd returns the end of the line at offset at, before its \n or \r\n.
func lineEnd(text string, at int) int {
	i := strings.IndexByte(text[at:], '\n')
	if i < 0 {
		return len(text)
	}
	i += at
	if i > 0 && text[i-1] == '\r' {
		return i - 1
	}
	return i
}

// newline returns the line ending text uses: \r\n if it has one, else \n.
func newline(text string) string {
	if strings.Contains(text, "\r\n") {
		return "\r\n"
	}
	return "\n"
}
