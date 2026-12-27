package jam

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/aethons-tools/cove/internal/signal"
)

// MaxBooksMapBytes caps map_edit's body: a map is a few KiB of YAML.
const MaxBooksMapBytes = 1 << 20

// BooksMap serves POST /squawks/books/map: map_edit, a session's change to
// its project's map (the architecture book's books-map.md, "Reading and
// changing it"). An edit replaces the whole map, written
// against the version map_read gave; one that stands raises the version,
// runs Check on the project's trees, and sends a books signal.
type BooksMap struct {
	store Store
	books books.Store
	// Trees is the block model's store; nil: no project is on it, so every edit is refused.
	Trees books.TreeStore
	bus   signal.Bus // nil: no books signal
	locks *BooksLocks
	log   *slog.Logger
}

// NewBooksMap returns map_edit's handler. bus, when set, takes a `books`
// signal for each edit that stands. locks is the projects' books locks,
// shared with the other writers of the books (nil: map_edit's own), so
// each edit's Check sees the set it stored.
func NewBooksMap(store Store, bs books.Store, bus signal.Bus, locks *BooksLocks, log *slog.Logger) *BooksMap {
	if log == nil {
		log = slog.Default()
	}
	if locks == nil {
		locks = &BooksLocks{}
	}
	return &BooksMap{store: store, books: bs, bus: bus, locks: locks, log: log}
}

// BookMapEdit is map_edit's body: the whole map's YAML, and the version
// map_read gave (0 for a project that has never had a map).
type BookMapEdit struct {
	YAML    string `json:"yaml"`
	Version int    `json:"version"`
}

// BookMapRead is the map as map_read answers it, and as an edit that stood
// leaves it: parsed, its YAML as written, and its version.
type BookMapRead struct {
	Map     status.Map `json:"map"`
	YAML    string     `json:"yaml"`
	Version int        `json:"version"`
}

// booksMapRefusal is a refused edit's answer, with the bad-map findings of
// a 422, or the map's version now with a 409.
type booksMapRefusal struct {
	Error    string          `json:"error"`
	Findings []books.Finding `json:"findings,omitempty"`
	Version  *int            `json:"version,omitempty"`
}

// Handle serves POST /squawks/books/map for inst's session.
func (b *BooksMap) Handle(w http.ResponseWriter, r *http.Request, inst Instance) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	refuse := func(code int, findings []books.Finding, format string, args ...any) {
		writeJSON(w, code, booksMapRefusal{Error: fmt.Sprintf(format, args...), Findings: findings})
	}
	p, ok := b.store.GetProject(orDefaultProject(inst.Project))
	if !ok || p.Status == StatusRemoved {
		refuse(http.StatusForbidden, nil, "no project %q", inst.Project)
		return
	}
	if !slices.Contains(p.Books.Writers, inst.Role) {
		refuse(http.StatusForbidden, nil, "role %s may not change project %s's map: its books.writers doesn't list it", inst.Role, p.Name)
		return
	}
	var edit BookMapEdit
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxBooksMapBytes)).Decode(&edit); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			refuse(http.StatusRequestEntityTooLarge, nil, "the map is over %d MiB", MaxBooksMapBytes>>20)
			return
		}
		refuse(http.StatusBadRequest, nil, "invalid edit: %v", err)
		return
	}
	yml := []byte(edit.YAML)
	if _, findings := books.ParseMap(yml); len(findings) > 0 {
		refuse(http.StatusUnprocessableEntity, findings, "the map isn't valid")
		return
	}

	ctx, project := r.Context(), string(p.ID)
	stored, err := b.save(ctx, project, yml, edit.Version)
	m := stored.m
	switch {
	case errors.Is(err, books.ErrVersion):
		// The version now, which a session can't read from map_read when
		// the project has no map (books-map.md, "Reading and changing it").
		// A concurrent edit can move it on again before it is read, even
		// back to edit.Version's number: then it names no version.
		now, verr := b.books.MapVersion(ctx, project)
		if verr != nil || now == edit.Version {
			refuse(http.StatusConflict, nil, "the map has changed since version %d: read it again with map_read and redo the change", edit.Version)
			return
		}
		writeJSON(w, http.StatusConflict, booksMapRefusal{Version: &now,
			Error: fmt.Sprintf("the map is at version %d, not %d: read it again with map_read and redo the change", now, edit.Version)})
		return
	case errors.Is(err, errNotTree):
		refuse(http.StatusConflict, nil, "%s", errNotTreeText)
		return
	case errors.Is(err, errLockWait):
		refuse(http.StatusServiceUnavailable, nil, "stopped %v", err)
		return
	case errors.Is(err, books.ErrNotFound):
		refuse(http.StatusNotFound, nil, "project %s has no books in Jam yet: an operator starts them with jam books put-book", p.Name)
		return
	case err != nil:
		b.log.Error("books map: storing failed", "project", p.Name, "error", err.Error())
		refuse(http.StatusInternalServerError, nil, "could not store the map")
		return
	}
	b.log.Info("books map changed", "project", p.Name, "session", inst.ActorID, "version", m.Version)
	if stored.checkErr != nil {
		b.log.Error("books map: checking failed", "project", p.Name, "version", m.Version, "error", stored.checkErr.Error())
		refuse(http.StatusInternalServerError, nil, "the map changed, to version %d, but storing its Check failed", m.Version)
		return
	}
	if b.bus != nil {
		b.bus.Publish(signal.Signal{V: signal.Version, ID: "books:" + project + ":map:" + strconv.Itoa(m.Version), At: time.Now(), Source: signal.SourceBooks,
			Books: &signal.Books{Project: project, Commit: m.Commit}})
	}
	writeJSON(w, http.StatusOK, BookMapRead{Map: m.Map, YAML: string(m.YAML), Version: m.Version})
}

// storedMap is a map edit that stood, and how its Check went (nil: stored).
type storedMap struct {
	m        books.Map
	checkErr error
}

// save stores yml as project's map, written against version, and runs
// Check on the project's trees after it, under the project's books lock.
// A project with no books in Jam is refused with books.ErrNotFound, and one
// still on marks with errNotTree, before anything is stored: a project that
// failed to convert stays read-only.
func (b *BooksMap) save(ctx context.Context, project string, yml []byte, version int) (storedMap, error) {
	unlock, err := b.locks.Lock(ctx, project)
	if err != nil {
		return storedMap{}, err
	}
	defer unlock()
	model, err := BooksModel(ctx, b.Trees, project)
	if err != nil {
		return storedMap{}, err
	}
	switch model {
	case ModelNone:
		return storedMap{}, books.ErrNotFound
	case books.ModelTree:
	default:
		return storedMap{}, errNotTree
	}
	m, err := b.books.SetMap(ctx, project, yml, version)
	if err != nil {
		return storedMap{}, err
	}
	return storedMap{m: m, checkErr: checkTreeIn(ctx, b.Trees, b.books, project)}, nil
}
