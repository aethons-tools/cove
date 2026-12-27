// Package anchors reads and writes metafore's requests in Jam's format
// (books-requests.md): the marks in a page that hold the text a request
// removes and adds (FindMarks), a request's request.yml (MarkRequest),
// Check (Analyze), the as-is text (StripMarks), the pages with requests
// applied in memory (OverlayMarks), marked as the book build's overlay
// plugin renders them, applying and removing a request (ApplyMarks,
// RemoveMarks), and the editing engine (ApplyOps), which writes a
// request's marks from request_edit's ops (books-lifecycle.md, "Editing a
// request"). It works on text in memory; it stores nothing.
//
// Offsets are bytes in the UTF-8 text, where the book build's are UTF-16 code
// units. A page may start with a byte-order mark, which its first line
// starts after.
package anchors

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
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

var directiveForms = map[kind]Form{
	kindContainerDirective: Container,
	kindLeafDirective:      Leaf,
	kindTextDirective:      Inline,
}

// Place is where an anchor or problem is: a page, by its path
// (folder first), or a request's slot, whose text it is in.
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

// Hash returns the hash of text whose anchors are already stripped: sha256
// of the text with each run of whitespace collapsed to one space, and none
// at the ends, as `sha256:` and 64 hexadecimal digits.
func Hash(text string) string {
	sum := sha256.Sum256([]byte(collapseSpace(text)))
	return "sha256:" + hex.EncodeToString(sum[:])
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
