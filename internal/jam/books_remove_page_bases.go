package jam

import (
	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
)

// removePageBases moves the bases of s's open requests' remove-page edits,
// written while pages had paths (tree.PathPageHash), to the page's PageHash,
// as the pages need once (books.md, "Pages without paths"), and answers the
// requests it changed, in after order. paths is each page's old path by id.
// An edit moves only when its base is the hash of the page it removes, as
// the request's base and its earlier edits give the page, with the page's
// old path: so an edit that was good stays good, and a stale one stays
// stale. It changes s's requests.
func removePageBases(s TreeSnap, paths map[string]string) []books.TreeRequest {
	var out []books.TreeRequest
	for _, id := range s.Order(s.AllOpen()) {
		q := s.Requests[id]
		pages, _ := s.Base(id) // the requests in its after are moved already
		changed := false
		for i := range q.Edits {
			e := &q.Edits[i]
			if e.Op == tree.OpRemovePage {
				if p := pages[e.Page]; p != nil && e.Base == tree.PathPageHash(p, paths[e.Page]) {
					e.Base, changed = tree.PageHash(p), true
				}
			}
			pages, _ = tree.Apply(pages, []tree.Edit{*e})
		}
		if changed {
			s.Requests[id] = q
			out = append(out, q)
		}
	}
	return out
}
