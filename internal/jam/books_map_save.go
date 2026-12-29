package jam

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/signal"
)

// MapSaver is the one save of a project's map, which map_edit
// (POST /squawks/books/map) and the Jam app's map editor
// (PUT /app/user/api/projects/{project}/map) share (the architecture book's
// books-map.md, "Reading and changing it"). Who may save is each caller's
// own check.
type MapSaver struct {
	Books books.Store
	// Trees is the block model's store; nil: no project is on it, so every save is refused.
	Trees books.TreeStore
	Bus   signal.Bus // nil: no books signal
	// Locks is the projects' books locks, shared with the other writers of
	// the books, so each save's Check sees the set it stored (nil: locks nothing).
	Locks *BooksLocks
	Log   *slog.Logger
}

// MapRefusal is a refused save: its HTTP status, why, the bad-map findings
// of a 422, and, for a 409 on a stale version, the map's version now when
// it is known. Err is the cause callers tell apart with errors.Is:
// books.ErrVersion, errNotTree, books.ErrNotFound, or errLockWait; nil for
// the others.
type MapRefusal struct {
	Status   int
	Msg      string
	Findings []books.Finding
	Version  *int
	Err      error
}

func (e *MapRefusal) Error() string { return e.Msg }
func (e *MapRefusal) Unwrap() error { return e.Err }

// SaveMap replaces p's map with yml, written against version: it refuses
// a map with a bad-map finding (422), a stale version (409, with the
// version now), a project with no books (404) or not on the block model
// (409); stores it under the project's books lock; runs Check; and sends a
// books signal. Every error it returns is a *MapRefusal. A map that stored
// but whose Check failed is a 500 that names the new version, and sends no
// signal.
func (s *MapSaver) SaveMap(ctx context.Context, p Project, yml []byte, version int) (books.Map, error) {
	if _, findings := books.ParseMap(yml); len(findings) > 0 {
		return books.Map{}, &MapRefusal{Status: http.StatusUnprocessableEntity, Msg: "the map isn't valid", Findings: findings}
	}
	project := string(p.ID)
	m, checkErr, err := s.store(ctx, project, yml, version)
	switch {
	case errors.Is(err, books.ErrVersion):
		// The version now, which a caller can't read with the map when the
		// project has no map. A concurrent save can move it on again before
		// it is read, even back to version's number: then it names no version.
		now, verr := s.Books.MapVersion(ctx, project)
		if verr != nil || now == version {
			return books.Map{}, &MapRefusal{Status: http.StatusConflict, Err: err, Msg: fmt.Sprintf("the map has changed since version %d", version)}
		}
		return books.Map{}, &MapRefusal{Status: http.StatusConflict, Err: err, Version: &now, Msg: fmt.Sprintf("the map is at version %d, not %d", now, version)}
	case errors.Is(err, errNotTree):
		return books.Map{}, &MapRefusal{Status: http.StatusConflict, Err: err, Msg: errNotTreeText}
	case errors.Is(err, errLockWait):
		return books.Map{}, &MapRefusal{Status: http.StatusServiceUnavailable, Err: err, Msg: fmt.Sprintf("stopped %v", err)}
	case errors.Is(err, books.ErrNotFound):
		return books.Map{}, &MapRefusal{Status: http.StatusNotFound, Err: err, Msg: fmt.Sprintf("project %s has no books in Jam yet: an operator starts them with jam books put-book", p.Name)}
	case err != nil:
		s.log().Error("books map: storing failed", "project", p.Name, "error", err.Error())
		return books.Map{}, &MapRefusal{Status: http.StatusInternalServerError, Msg: "could not store the map"}
	}
	if checkErr != nil {
		s.log().Error("books map: checking failed", "project", p.Name, "version", m.Version, "error", checkErr.Error())
		return m, &MapRefusal{Status: http.StatusInternalServerError, Msg: fmt.Sprintf("the map changed, to version %d, but storing its Check failed", m.Version)}
	}
	if s.Bus != nil {
		s.Bus.Publish(signal.Signal{V: signal.Version, ID: "books:" + project + ":map:" + strconv.Itoa(m.Version), At: time.Now(), Source: signal.SourceBooks,
			Books: &signal.Books{Project: project, Commit: m.Commit}})
	}
	return m, nil
}

// store stores yml as project's map, written against version, and runs
// Check on the project's trees after it, under the project's books lock;
// checkErr is how that Check went. A project with no books in Jam is
// refused with books.ErrNotFound, and one still on marks with errNotTree,
// before anything is stored: a project that failed to convert stays
// read-only.
func (s *MapSaver) store(ctx context.Context, project string, yml []byte, version int) (m books.Map, checkErr, err error) {
	unlock, err := s.Locks.Lock(ctx, project)
	if err != nil {
		return books.Map{}, nil, err
	}
	defer unlock()
	model, err := BooksModel(ctx, s.Trees, project)
	if err != nil {
		return books.Map{}, nil, err
	}
	switch model {
	case ModelNone:
		return books.Map{}, nil, books.ErrNotFound
	case books.ModelTree:
	default:
		return books.Map{}, nil, errNotTree
	}
	if m, err = s.Books.SetMap(ctx, project, yml, version); err != nil {
		return books.Map{}, nil, err
	}
	return m, checkTreeIn(ctx, s.Trees, s.Books, project), nil
}

func (s *MapSaver) log() *slog.Logger {
	if s.Log == nil {
		return slog.Default()
	}
	return s.Log
}
