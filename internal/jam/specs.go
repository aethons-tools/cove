package jam

import (
	"context"
	"errors"
	"strings"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/ident"
)

// A work item's spec (metafore/books/architecture/usage/jam/specs.md): a
// request is the spec of the unit it is on (books.Request.Unit), the unit
// whose key is its id. The spec's approval gates the item and every item
// under it, and the first of them to start moves an approved spec to
// building (RequestBuilds).

// maxSpecDepth bounds the walk up a unit's parents, so a cycle of parents
// ends.
const maxSpecDepth = 64

// ItemUnit is project's unit that item names: its tracker key, or its wrk_
// id.
func ItemUnit(units UnitStore, project ident.ID, item string) (UnitState, bool) {
	item = strings.TrimSpace(item)
	if units == nil || item == "" {
		return UnitState{}, false
	}
	if id, err := ident.Parse(item); err == nil && id.Kind() == ident.WorkUnit {
		u, ok := units.Unit(id)
		return u, ok && u.Project == project
	}
	for _, u := range units.List(UnitFilter{Project: project}) {
		if u.Ref != nil && strings.EqualFold(u.Ref.Key, item) {
			return u, true
		}
	}
	return UnitState{}, false
}

// UnitSpec is u's spec, in u's project: the request on u, or, for a request
// Jam hasn't placed on a unit (an imported one), the one whose id is u's key
// (RequestID). ok is false when u has no project or no spec.
func UnitSpec(ctx context.Context, reqs RequestReader, u UnitState) (rq books.Request, ok bool, err error) {
	if u.Project == "" {
		return books.Request{}, false, nil
	}
	project := string(u.Project)
	rq, err = reqs.Spec(ctx, project, string(u.ID))
	if errors.Is(err, books.ErrNotFound) {
		rq, err = reqs.Request(ctx, project, RequestID(u))
		if err == nil && rq.Unit != "" && rq.Unit != string(u.ID) {
			err = books.ErrNotFound // another unit's spec
		}
	}
	switch {
	case errors.Is(err, books.ErrNotFound):
		return books.Request{}, false, nil
	case err != nil:
		return books.Request{}, false, err
	}
	return rq, true, nil
}

// lineage is u and the units over it, u first then its parent, and so on,
// as far as units knows them, each once.
func lineage(units UnitStore, u UnitState) []UnitState {
	out := []UnitState{u}
	seen := map[ident.ID]bool{u.ID: true}
	for len(out) < maxSpecDepth {
		up := out[len(out)-1].Parent
		if up == "" || seen[up] {
			break
		}
		parent, ok := units.Unit(up)
		if !ok {
			break
		}
		seen[up] = true
		out = append(out, parent)
	}
	return out
}

// Under reports whether u is item, or under it: item is u or one of the
// units over it.
func Under(units UnitStore, u UnitState, item ident.ID) bool {
	for _, a := range lineage(units, u) {
		if a.ID == item {
			return true
		}
	}
	return false
}

// HoldingSpec is the spec that holds u: the first, from u up through the
// units over it, that is draft or proposed (specs.md, "The approval gate").
// ok is false when none holds it.
func HoldingSpec(ctx context.Context, units UnitStore, reqs RequestReader, u UnitState) (rq books.Request, ok bool, err error) {
	for _, a := range lineage(units, u) {
		rq, ok, err := UnitSpec(ctx, reqs, a)
		if err != nil {
			return books.Request{}, false, err
		}
		if ok && Unapproved(rq.State) {
			return rq, true, nil
		}
	}
	return books.Request{}, false, nil
}

// SpecIDs is the ids of the requests items name, in project, for a tool
// that takes items (book_read, book_export): an item that names a unit of
// project's with a spec, that spec's id; any other, as a request's id.
func SpecIDs(ctx context.Context, units UnitStore, reqs RequestReader, project ident.ID, items []string) ([]string, error) {
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = item
		u, ok := ItemUnit(units, project, item)
		if !ok {
			continue
		}
		rq, ok, err := UnitSpec(ctx, reqs, u)
		if err != nil {
			return nil, err
		}
		if ok {
			out[i] = rq.ID
		}
	}
	return out, nil
}
