package jam

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
)

// PageHistory is the requests of reqs in state Applied with an edit on page
// (the architecture book's member tabs page, "Page details"): newest Applied
// first, then by id, last first (COV-10 before COV-9); one applied before
// Jam kept the time comes after those with one.
func PageHistory(reqs []books.TreeRequest, page string) []books.TreeRequest {
	var out []books.TreeRequest
	for _, q := range reqs {
		if q.State == books.Applied && slices.ContainsFunc(q.Edits, func(e tree.Edit) bool { return e.Page == page }) {
			out = append(out, q)
		}
	}
	slices.SortFunc(out, func(a, b books.TreeRequest) int {
		return cmp.Or(b.Applied.Compare(a.Applied), compareKeys(b.ID, a.ID))
	})
	return out
}

// compareKeys orders two ids as keys: by the number after the last "-"
// when what comes before it is the same, so COV-9 comes before COV-10;
// else as strings.
func compareKeys(a, b string) int {
	ai, bi := strings.LastIndex(a, "-"), strings.LastIndex(b, "-")
	if ai >= 0 && bi >= 0 && a[:ai] == b[:bi] {
		an, aerr := strconv.Atoi(a[ai+1:])
		bn, berr := strconv.Atoi(b[bi+1:])
		if aerr == nil && berr == nil {
			return cmp.Compare(an, bn)
		}
	}
	return cmp.Compare(a, b)
}
