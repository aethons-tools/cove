package jam

import (
	"net/http"
)

// The spec tools' moves (the architecture book's specs.md, "The spec
// tools"): each names a work item, by its tracker key or its wrk_ id, and
// makes the move of the request that is the item's spec
// (books_tree_requests.go).

// itemUnit is project p's unit that item names, a 404 when it names none.
func (s *BookRequests) itemUnit(p Project, item string) (UnitState, error) {
	u, ok := s.unit(p, item)
	if !ok {
		return UnitState{}, refuseRequest(http.StatusNotFound, "item %q isn't one of project %s's", item, p.Name)
	}
	return u, nil
}
