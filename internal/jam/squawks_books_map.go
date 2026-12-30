package jam

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"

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
// runs Check on the project's trees, and sends a books signal: the save
// is MapSaver.SaveMap, which the Jam app's map editor shares.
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
	m, err := b.Saver().SaveMap(r.Context(), p, []byte(edit.YAML), edit.Version)
	if m.Version > 0 {
		// Stored, even when its Check failed after.
		b.log.Info("books map changed", "project", p.Name, "session", inst.ActorID, "version", m.Version)
	}
	if mr, ok := errors.AsType[*MapRefusal](err); ok {
		res := booksMapRefusal{Error: mr.Msg, Findings: mr.Findings, Version: mr.Version}
		if errors.Is(err, books.ErrVersion) {
			res.Error += ": read it again with map_read and redo the change"
		}
		writeJSON(w, mr.Status, res)
		return
	}
	writeJSON(w, http.StatusOK, BookMapRead{Map: m.Map, YAML: string(m.YAML), Version: m.Version})
}

// Saver is the save b's edits go through, over b's stores, bus, and locks.
func (b *BooksMap) Saver() *MapSaver {
	return &MapSaver{Books: b.books, Trees: b.Trees, Bus: b.bus, Locks: b.locks, Log: b.log}
}
