package jam

import (
	"cmp"
	"slices"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
)

// PageHistory is the requests of reqs in state Applied with an edit on page
// (the architecture book's member tabs page, "Page details"): newest Applied
// first, then by id, last first; one applied before Jam kept the time comes
// after those with one.
func PageHistory(reqs []books.TreeRequest, page string) []books.TreeRequest {
	var out []books.TreeRequest
	for _, q := range reqs {
		if q.State == books.Applied && slices.ContainsFunc(q.Edits, func(e tree.Edit) bool { return e.Page == page }) {
			out = append(out, q)
		}
	}
	slices.SortFunc(out, func(a, b books.TreeRequest) int {
		return cmp.Or(b.Applied.Compare(a.Applied), cmp.Compare(b.ID, a.ID))
	})
	return out
}
