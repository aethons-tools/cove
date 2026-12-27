package anchors

import (
	"regexp"
	"sort"
	"strings"
)

// Where a repository keeps its books and requests.
const (
	BooksDir    = "metafore/books"
	RequestsDir = "metafore/requests"
)

// reFence finds the colons that open or close a container directive on a
// line, after its block quote markers, indentation and list item markers.
var reFence = regexp.MustCompile(`(?m)^[ \t>]*(?:(?:[-*+]|\d{1,9}[.)])[ \t]+)*(:{3,})`)

// longestFence returns the number of colons in the longest container
// directive fence in text; 2 when it has none, so that one more is the
// least a fence takes.
func longestFence(text string) int {
	n := 2
	for _, m := range reFence.FindAllStringSubmatch(text, -1) {
		n = max(n, len(m[1]))
	}
	return n
}

// goesRound reports whether id is among the ids before(id) leads to.
func goesRound(id string, before func(string) []string) bool {
	seen := map[string]bool{}
	todo := append([]string(nil), before(id)...)
	for len(todo) > 0 {
		b := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if b == id {
			return true
		}
		if seen[b] {
			continue
		}
		seen[b] = true
		todo = append(todo, before(b)...)
	}
	return false
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// colonsAt returns the number of colons at text's offset at.
func colonsAt(text string, at int) int {
	return len(text[at:]) - len(strings.TrimLeft(text[at:], ":"))
}

func fenceOf(n int) string { return strings.Repeat(":", max(n, 3)) }
