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

// A request's build is the units under its parent unit
// (metafore/books/architecture/usage/jam/books-lifecycle.md, "The states"):
// the Requisitioner holds them while the request is draft or proposed, and
// the first one to start moves an approved request to building.

// RequestReader reads one of a project's requests (books.Store).
type RequestReader interface {
	Request(ctx context.Context, project, id string) (books.Request, error)
}

// RequestMover reads and moves a project's requests (books.Store).
type RequestMover interface {
	RequestReader
	SetRequestState(ctx context.Context, project, id string, state books.State) (books.Request, error)
}

// ParentRequest is the request whose parent unit is u's parent unit, by
// the parent's key (UnitState.Key), in the parent's project. ok is false
// when u has no parent, its parent unit isn't in units, or the parent has no
// request.
func ParentRequest(ctx context.Context, units UnitStore, reqs RequestReader, u UnitState) (rq books.Request, ok bool, err error) {
	rq, _, ok, err = parentRequest(ctx, units, reqs, u)
	return rq, ok, err
}

// parentRequest is ParentRequest, with the project the request is in.
func parentRequest(ctx context.Context, units UnitStore, reqs RequestReader, u UnitState) (rq books.Request, project ident.ID, ok bool, err error) {
	if u.Parent == "" {
		return books.Request{}, "", false, nil
	}
	parent, ok := units.Unit(u.Parent)
	if !ok || parent.Project == "" {
		return books.Request{}, "", false, nil
	}
	rq, err = reqs.Request(ctx, string(parent.Project), parent.Key())
	switch {
	case errors.Is(err, books.ErrNotFound):
		return books.Request{}, "", false, nil
	case err != nil:
		return books.Request{}, "", false, err
	}
	return rq, parent.Project, true, nil
}

// Unapproved reports whether a request holds up its build: it is draft or
// proposed.
func Unapproved(s books.State) bool { return s == books.Draft || s == books.Proposed }

// RequestBuilds moves a request from approved to building when a unit under
// its parent unit is in progress (or already in review).
type RequestBuilds struct {
	Units  UnitStore
	Books  RequestMover
	Locks  *BooksLocks   // the projects' books locks, shared with the books' other writers; nil: none taken (the caller holds the project's)
	Log    *slog.Logger  // nil: discarded
	Settle time.Duration // how long a burst of unit signals gathers; 0: unitSignalSettle
}

// unitSignalSettle is how long a burst of unit signals gathers into one
// look at the units they name.
const unitSignalSettle = 200 * time.Millisecond

// Started moves the request of u's parent unit to building when u is in
// progress or in review and the request is approved, and reports whether
// it moved it. A request another unit moved first is left as it is.
func (b *RequestBuilds) Started(ctx context.Context, u UnitState) (bool, error) {
	if u.Status != UnitInProgress && u.Status != UnitInReview {
		return false, nil
	}
	if u.Parent == "" {
		return false, nil
	}
	if parent, ok := b.Units.Unit(u.Parent); ok && parent.Project != "" {
		unlock, err := b.Locks.Lock(ctx, string(parent.Project))
		if err != nil {
			return false, err
		}
		defer unlock()
	}
	rq, project, ok, err := parentRequest(ctx, b.Units, b.Books, u)
	if err != nil || !ok || rq.State != books.Approved {
		return false, err
	}
	_, err = b.Books.SetRequestState(ctx, string(project), rq.ID, books.Building)
	if errors.Is(err, books.ErrState) || errors.Is(err, books.ErrNotFound) {
		return false, nil // moved, or gone, meanwhile
	}
	if err != nil {
		return false, err
	}
	b.log().Info("books: request building", "project", project, "request", rq.ID, "unit", u.Key())
	return true, nil
}

// StartedUnder is Started for each unit under parent that is in progress
// or in review, in any project: approving parent's request sends no unit
// signal, so a unit that started while it was proposed moves it here.
func (b *RequestBuilds) StartedUnder(ctx context.Context, parent UnitState) error {
	no := false
	for _, u := range b.Units.List(UnitFilter{Statuses: []UnitStatus{UnitInProgress, UnitInReview}, Reference: &no, Gone: &no}) {
		if u.Parent != parent.ID {
			continue
		}
		if moved, err := b.Started(ctx, u); err != nil || moved {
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
		b.log().Warn("books: moving a request to building failed", "project", u.Project, "unit", u.Key(), "err", err.Error())
	}
}

func (b *RequestBuilds) log() *slog.Logger {
	if b.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return b.Log
}
