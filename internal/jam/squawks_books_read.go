package jam

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/aethons-tools/cove/internal/books"
)

// The reading tools' routes (the architecture book's books.md, "The reading
// tools"): a session reads its project's books, requests, and map from
// Jam's store. Every route is a GET; nothing here writes.
//
//	GET /squawks/books/pages[?book=]                 book_pages
//	GET /squawks/books/pages/{path}[?requests=]      book_read (requests: request ids or items)
//	GET /squawks/books/requests/{id}                 request_read
//	GET /squawks/books/map                           map_read
//
// map_edit's POST /squawks/books/map is BooksMap's.

// BookReader serves the reading tools' routes from a books.Store.
type BookReader struct {
	Store books.Store
	Trees books.TreeStore // the block model's store; nil: every project is on marks
	Units UnitStore       // finds the unit an item names, for book_read's specs; nil: each is a request's id
	Log   *slog.Logger
}

// BookPagesView is GET /squawks/books/pages: each book and its pages.
type BookPagesView struct {
	Books []BookPagesBook `json:"books"`
}

// BookPagesBook is one book and its pages (not its nav.md files, images,
// or attachments).
type BookPagesBook struct {
	Name   string        `json:"name"`
	Folder string        `json:"folder"`
	Label  string        `json:"label"`
	Pages  []BookPageRef `json:"pages"`
}

// BookPageRef is one page: its path (folder and file, what book_read takes), its label, and its title.
type BookPageRef struct {
	ID    string `json:"id,omitempty"` // the page's id, on the block model
	Path  string `json:"path"`
	Label string `json:"label"`
	Title string `json:"title"`
}

// ServeRead serves /squawks/books{rest} for project's session, and reports
// whether rest is one of the reading routes; the caller routes any other
// on.
func (b *BookReader) ServeRead(w http.ResponseWriter, r *http.Request, project, rest string) bool {
	_, isPage := strings.CutPrefix(rest, "/pages/")
	id, isRequest := strings.CutPrefix(rest, "/requests/")
	isRequest = isRequest && !strings.Contains(id, "/") // …/{id}/edit and the like are the editing tools'
	if rest != "/pages" && rest != "/map" && !isPage && !isRequest {
		return false
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return true
	}
	if b == nil || b.Store == nil {
		http.Error(w, "books aren't kept on this jam", http.StatusServiceUnavailable)
		return true
	}
	ctx := r.Context()
	if rest == "/map" {
		b.readMap(ctx, w, project)
		return true
	}
	if b.Trees == nil {
		http.Error(w, "books aren't kept on this jam", http.StatusServiceUnavailable)
		return true
	}
	model, err := BooksModel(ctx, b.Trees, project)
	if err != nil {
		b.failed(w, err, "no books")
		return true
	}
	switch model {
	case books.ModelTree:
		b.serveTree(ctx, w, r, project, rest)
	case ModelNone:
		b.serveNone(w, r, rest)
	default:
		http.Error(w, errNotTreeText, http.StatusConflict)
	}
	return true
}

// serveNone serves the reading routes over a project with no books in Jam:
// /pages lists no books, and a page, a book or a request is unknown.
func (b *BookReader) serveNone(w http.ResponseWriter, r *http.Request, rest string) {
	switch book := r.URL.Query().Get("book"); {
	case rest == "/pages" && book == "":
		writeJSON(w, http.StatusOK, BookPagesView{Books: []BookPagesBook{}})
	case rest == "/pages":
		http.Error(w, "unknown book "+book, http.StatusNotFound)
	case strings.HasPrefix(rest, "/requests/"):
		http.Error(w, "unknown request "+strings.TrimPrefix(rest, "/requests/"), http.StatusNotFound)
	default:
		http.Error(w, "no books", http.StatusNotFound)
	}
}

// failed answers a store error: 404 with notFound for books.ErrNotFound,
// else 500.
func (b *BookReader) failed(w http.ResponseWriter, err error, notFound string) {
	if errors.Is(err, books.ErrNotFound) {
		http.Error(w, notFound, http.StatusNotFound)
		return
	}
	b.Log.Error("books: reading the store failed", "error", err.Error())
	http.Error(w, "reading the books failed", http.StatusInternalServerError)
}

// readMap answers the map, its YAML as written, and its version. With no
// map, its 404 names the version map_edit writes one against.
func (b *BookReader) readMap(ctx context.Context, w http.ResponseWriter, project string) {
	var m books.Map
	v, verr := 0, books.ErrNotFound // the version with no map, when verr is nil
	err := b.Store.View(ctx, project, func(r books.Reader) error {
		var err error
		if m, err = r.Map(ctx, project); errors.Is(err, books.ErrNotFound) {
			v, verr = r.MapVersion(ctx, project)
		}
		return err
	})
	if errors.Is(err, books.ErrNotFound) && verr == nil {
		http.Error(w, fmt.Sprintf("the project has no map; map_edit writes one against version %d", v), http.StatusNotFound)
		return
	}
	if err != nil {
		b.failed(w, err, "the project has no map")
		return
	}
	writeJSON(w, http.StatusOK, BookMapRead{Map: m.Map, YAML: string(m.YAML), Version: m.Version})
}
