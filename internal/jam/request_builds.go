package jam

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/signal"
)

// A spec's build is its item and the units under it
// (metafore/books/architecture/usage/jam/specs.md, "The approval gate"):
// the Requisitioner holds them while the spec is draft or proposed
// (HoldingSpec), and the first one to start moves an approved spec to
// building.

// RequestReader reads one of a project's requests, by its id or by the
// unit it is the spec of (books.Store).
type RequestReader interface {
	Request(ctx context.Context, project, id string) (books.Request, error)
	Spec(ctx context.Context, project, unit string) (books.Request, error)
}

// RequestMover reads and moves a project's requests (books.Store).
type RequestMover interface {
	RequestReader
	SetRequestState(ctx context.Context, project, id string, state books.State) (books.Request, error)
}

// ParentRequest is the spec of u's parent unit (UnitSpec), in the
// parent's project. ok is false when u has no parent, its parent unit isn't
// in units, or the parent has no spec.
func ParentRequest(ctx context.Context, units UnitStore, reqs RequestReader, u UnitState) (rq books.Request, ok bool, err error) {
	if u.Parent == "" {
		return books.Request{}, false, nil
	}
	parent, ok := units.Unit(u.Parent)
	if !ok {
		return books.Request{}, false, nil
	}
	return UnitSpec(ctx, reqs, parent)
}

// Unapproved reports whether a request holds up its build: it is draft or
// proposed.
func Unapproved(s books.State) bool { return s == books.Draft || s == books.Proposed }

// RequestBuilds moves a spec from approved to building when its item, or a
// unit under it, is in progress (or already in review).
type RequestBuilds struct {
	Units  UnitStore
	Books  RequestMover     // reads and moves the requests of the store a project's model names (ModelRequests); a marks store alone is right only when no project is on trees
	Trees  books.TreeReader // reads which projects are on the block model; nil: none is
	Locks  *BooksLocks      // the projects' books locks, shared with the books' other writers; nil: none taken (the caller holds the project's)
	Log    *slog.Logger     // nil: discarded
	Settle time.Duration    // how long a burst of unit signals gathers; 0: unitSignalSettle
}

// unitSignalSettle is how long a burst of unit signals gathers into one
// look at the units they name.
const unitSignalSettle = 200 * time.Millisecond

// Started moves each approved spec of u and of the units over it to
// building when u is in progress or in review, and reports whether it moved
// one. A spec another unit moved first is left as it is.
func (b *RequestBuilds) Started(ctx context.Context, u UnitState) (bool, error) {
	if u.Status != UnitInProgress && u.Status != UnitInReview {
		return false, nil
	}
	moved := false
	for _, a := range lineage(b.Units, u) {
		ok, err := b.build(ctx, a, u)
		if err != nil {
			return moved, err
		}
		moved = moved || ok
	}
	return moved, nil
}

// build moves item's spec to building, for u, a unit at or under item that
// started, when the spec is approved, and reports whether it moved it.
func (b *RequestBuilds) build(ctx context.Context, item, u UnitState) (bool, error) {
	if item.Project == "" {
		return false, nil
	}
	unlock, err := b.Locks.Lock(ctx, string(item.Project))
	if err != nil {
		return false, err
	}
	defer unlock()
	rq, ok, err := UnitSpec(ctx, b.Books, item)
	if err != nil || !ok || rq.State != books.Approved {
		return false, err
	}
	// On the block model, Check gates the move: an approved spec with an
	// error or a dead link, or one Jam hasn't checked, waits
	// (books-lifecycle.md, "The states").
	model, err := BooksModel(ctx, b.Trees, string(item.Project))
	if err != nil {
		return false, err
	}
	if model == books.ModelTree {
		switch {
		case rq.Check == nil:
			b.log().Info("books: spec not building: Jam hasn't checked it", "project", item.Project, "spec", rq.ID, "item", item.Key(), "unit", u.Key())
			return false, nil
		case rq.Check.Errors > 0:
			b.log().Info("books: spec not building: Check has errors", "project", item.Project, "spec", rq.ID, "item", item.Key(), "unit", u.Key())
			return false, nil
		case len(rq.Check.DeadLinks) > 0:
			b.log().Info("books: spec not building: it has dead links", "project", item.Project, "spec", rq.ID, "item", item.Key(), "unit", u.Key())
			return false, nil
		}
	}
	_, err = b.Books.SetRequestState(ctx, string(item.Project), rq.ID, books.Building)
	if errors.Is(err, books.ErrState) || errors.Is(err, books.ErrNotFound) {
		return false, nil // moved, or gone, meanwhile
	}
	if err != nil {
		return false, err
	}
	b.log().Info("books: spec building", "project", item.Project, "spec", rq.ID, "item", item.Key(), "unit", u.Key())
	return true, nil
}

// StartedUnder moves item's approved spec to building when item, or a
// unit under it in any project, is in progress or in review: approving
// item's spec sends no unit signal, so a unit that started while it was
// proposed moves it here.
func (b *RequestBuilds) StartedUnder(ctx context.Context, item UnitState) error {
	no := false
	for _, u := range b.Units.List(UnitFilter{Statuses: []UnitStatus{UnitInProgress, UnitInReview}, Reference: &no, Gone: &no}) {
		if !Under(b.Units, u, item.ID) {
			continue
		}
		if moved, err := b.build(ctx, item, u); err != nil || moved {
			return err
		}
	}
	return nil
}

// Follow looks at every unit in progress or in review, for a start Jam
// missed while it was down, and then at each unit a unit signal names,
// until ctx ends. It returns at once; the work runs in a goroutine.
func (b *RequestBuilds) Follow(ctx context.Context, bus signal.Bus) {
	ch, cancel := bus.Subscribe(signal.Filter{Sources: []signal.Source{signal.SourceUnit}})
	batches := signal.Coalesce(ch, cmp.Or(b.Settle, unitSignalSettle))
	go func() {
		defer func() {
			cancel()
			for range batches { // Coalesce closes it once ch closes
			}
		}()
		no := false
		for _, u := range b.Units.List(UnitFilter{Statuses: []UnitStatus{UnitInProgress, UnitInReview}, Reference: &no, Gone: &no}) {
			b.started(ctx, u)
		}
		for {
			select {
			case <-ctx.Done():
				return
			case batch, ok := <-batches:
				if !ok {
					return
				}
				seen := map[string]bool{}
				for _, s := range batch {
					if s.Unit == nil || seen[s.Unit.Unit] {
						continue
					}
					seen[s.Unit.Unit] = true
					if u, ok := b.Units.Unit(ident.ID(s.Unit.Unit)); ok {
						b.started(ctx, u)
					}
				}
			}
		}
	}()
}

// started is Started, logging a failure: the unit's next signal tries again.
func (b *RequestBuilds) started(ctx context.Context, u UnitState) {
	if _, err := b.Started(ctx, u); err != nil {
		b.log().Warn("books: moving a spec to building failed", "project", u.Project, "unit", u.Key(), "err", err.Error())
	}
}

func (b *RequestBuilds) log() *slog.Logger {
	if b.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return b.Log
}
