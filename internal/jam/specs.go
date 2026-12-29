package jam

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/ticketkey"
)

// A work item's spec (the architecture book's specs.md): a
// request is the spec of the unit it is on (books.Request.Unit), the unit
// whose key is its id. The spec's approval gates the item and every item
// under it, and the first of them to start moves an approved spec to
// building (RequestBuilds).

// maxSpecDepth bounds the walk up a unit's parents, so a cycle of parents
// ends.
const maxSpecDepth = 64

// ItemUnit is project's unit that item names: its wrk_ id, its key or an
// alias (UnitStore.UnitByKey, as the work API resolves one), or its tracker
// key, in any case.
func ItemUnit(units UnitStore, project ident.ID, item string) (UnitState, bool) {
	item = strings.TrimSpace(item)
	if units == nil || item == "" {
		return UnitState{}, false
	}
	if id, err := ident.Parse(item); err == nil && id.Kind() == ident.WorkUnit {
		u, ok := units.Unit(id)
		return u, ok && u.Project == project
	}
	key, err := ticketkey.Canonical(item)
	if err != nil {
		key = strings.ToUpper(item) // a unit key's prefix is capitals
	}
	if u, ok := units.UnitByKey(key); ok && u.Project == project {
		return u, true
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

// SpecCache is a RequestReader that reads each spec once: one pass's
// specs by unit (Spec), and the requests by id that UnitSpec falls back to
// (Request), kept in memory for the pass, so a pass over many units that
// share parents (HoldingSpec) reads each from the store once.
// A read that fails isn't kept. Make one per pass: it doesn't see a change
// to a request made after it read it.
type SpecCache struct {
	reqs RequestReader

	mu    sync.Mutex
	specs map[[2]string]cachedRequest // by project and unit
	byID  map[[2]string]cachedRequest // by project and id
}

// cachedRequest is a read the store answered: the request, or
// books.ErrNotFound.
type cachedRequest struct {
	rq  books.Request
	err error
}

// NewSpecCache returns a SpecCache over reqs, for one pass.
func NewSpecCache(reqs RequestReader) *SpecCache {
	return &SpecCache{reqs: reqs, specs: map[[2]string]cachedRequest{}, byID: map[[2]string]cachedRequest{}}
}

func (c *SpecCache) Spec(ctx context.Context, project, unit string) (books.Request, error) {
	return c.read(c.specs, [2]string{project, unit}, func() (books.Request, error) { return c.reqs.Spec(ctx, project, unit) })
}

func (c *SpecCache) Request(ctx context.Context, project, id string) (books.Request, error) {
	return c.read(c.byID, [2]string{project, id}, func() (books.Request, error) { return c.reqs.Request(ctx, project, id) })
}

// read returns what in holds for key, or what get reads, which it keeps
// when the store answered.
func (c *SpecCache) read(in map[[2]string]cachedRequest, key [2]string, get func() (books.Request, error)) (books.Request, error) {
	c.mu.Lock()
	r, ok := in[key]
	c.mu.Unlock()
	if ok {
		return r.rq, r.err
	}
	rq, err := get()
	if err == nil || errors.Is(err, books.ErrNotFound) {
		c.mu.Lock()
		in[key] = cachedRequest{rq, err}
		c.mu.Unlock()
	}
	return rq, err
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
// that takes items (book_read): an item that names a unit of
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
