package jam

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

type booksReadFixture struct {
	t     *testing.T
	store *books.Mem
	b     *BookReader
}

const readMapYAML = "title: Cove # the map\ndistricts:\n  - {id: jam, name: Jam, at: [0, 0], size: [1, 1]}\n"

// newBooksReadFixture is project prj_a with a marks set: a book, and a map.
// Its reader has trees on, but the project isn't on them.
func newBooksReadFixture(t *testing.T) *booksReadFixture {
	store := books.NewMem(anchors.StripMarks)
	set := books.Set{Commit: "c1", Books: []books.BookFiles{{
		Book:  books.Book{Name: "architecture", Folder: "architecture", Label: "arch/"},
		Files: []books.File{{Path: "guide.md", Data: []byte("# Guide\n")}},
	}}}
	set.Map = &status.Map{Title: "Cove", Districts: []status.District{{ID: "jam", Name: "Jam"}}}
	set.MapYAML = []byte(readMapYAML)
	if _, err := store.Replace(context.Background(), "prj_a", set); err != nil {
		t.Fatal(err)
	}
	return &booksReadFixture{t: t, store: store, b: &BookReader{Store: store, Trees: store, Log: slog.New(slog.DiscardHandler)}}
}

// get serves GET /squawks/books{rest} for project prj_a.
func (f *booksReadFixture) get(rest string) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.serve(http.MethodGet, "prj_a", rest)
}

func (f *booksReadFixture) serve(method, project, rest string) *httptest.ResponseRecorder {
	f.t.Helper()
	req := httptest.NewRequest(method, "/squawks/books"+rest, nil)
	route, _, _ := strings.Cut(rest, "?")
	rec := httptest.NewRecorder()
	if !f.b.ServeRead(rec, req, project, route) {
		f.t.Fatalf("%s %s isn't a reading route", method, rest)
	}
	return rec
}

func decodeOK[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s; want 200", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// A project still on marks has no books to read: every route but the map's
// answers the "aren't on the block model yet" refusal.
func TestBookReadRefusedOnMarks(t *testing.T) {
	f := newBooksReadFixture(t)
	for _, rest := range []string{"/pages", "/pages?book=architecture", "/pages/architecture/guide.md", "/pages/architecture/guide.md?requests=all", "/requests/COV-1"} {
		if rec := f.get(rest); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), errNotTreeText) {
			t.Errorf("GET %s = %d %s; want 409 %q", rest, rec.Code, rec.Body, errNotTreeText)
		}
	}
	f.b.Trees = nil // a Jam with no block model store
	if rec := f.get("/pages"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("GET /pages with no trees = %d %s; want 503", rec.Code, rec.Body)
	}
}

// A project with no books in Jam lists no books, and has no page, book or
// request to read.
func TestBookReadWithNoBooks(t *testing.T) {
	f := newBooksReadFixture(t)
	if got := decodeOK[BookPagesView](t, f.serve(http.MethodGet, "prj_other", "/pages")); len(got.Books) != 0 || got.Books == nil {
		t.Errorf("book_pages = %+v; want an empty list", got)
	}
	for _, rest := range []string{"/pages?book=architecture", "/pages/architecture/guide.md", "/requests/COV-1"} {
		if rec := f.serve(http.MethodGet, "prj_other", rest); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d %s; want 404", rest, rec.Code, rec.Body)
		}
	}
}

// map_read answers the map parsed, its YAML as written, and its version.
func TestMapRead(t *testing.T) {
	f := newBooksReadFixture(t)
	got := decodeOK[BookMapRead](t, f.get("/map"))
	if got.Map.Title != "Cove" || len(got.Map.Districts) != 1 || got.Map.Districts[0].ID != "jam" {
		t.Errorf("map_read = %+v", got)
	}
	if got.YAML != readMapYAML || got.Version != 1 {
		t.Errorf("map_read's yaml and version = %q, %d; want the YAML as written, at 1", got.YAML, got.Version)
	}
	if rec := f.serve(http.MethodGet, "prj_other", "/map"); rec.Code != http.StatusNotFound {
		t.Errorf("no map = %d; want 404", rec.Code)
	}
}

func TestBookReaderRoutes(t *testing.T) {
	f := newBooksReadFixture(t)
	if rec := f.serve(http.MethodPost, "prj_a", "/map"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /map = %d; want 405", rec.Code)
	}
	for _, rest := range []string{"/import", "", "/pagesx"} {
		req := httptest.NewRequest(http.MethodPost, "/squawks/books"+rest, nil)
		if f.b.ServeRead(httptest.NewRecorder(), req, "prj_a", rest) {
			t.Errorf("%q served as a reading route", rest)
		}
	}
	rec := httptest.NewRecorder()
	(&BookReader{}).ServeRead(rec, httptest.NewRequest(http.MethodGet, "/squawks/books/map", nil), "prj_a", "/map")
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("no store = %d; want 503", rec.Code)
	}
}

// /squawks routes the books' paths ahead of its suffix routes, so a request
// or page named targets, commit, or uploads reaches the books, and a
// session reads its own project's records.
func TestSquawksRoutesBooks(t *testing.T) {
	f := newSqFixture(t)
	store := books.NewMem(anchors.StripMarks)
	pg, probs := tree.FromMarkdown("help", "a.md", "# A\n", &tree.Counter{}, nil)
	if pg == nil || len(probs) > 0 {
		t.Fatal(probs)
	}
	pg.Label = "help/a"
	bk := []books.TreeBook{{Folder: "help", Name: "help", Title: "Help", Label: "help/", Nav: []books.NavEntry{{Page: pg.ID, Title: "A"}}}}
	var reqs []books.TreeRequest
	for _, id := range []string{"targets", "commit", "uploads"} {
		reqs = append(reqs, books.TreeRequest{ID: id, Title: id, Changelog: id, State: books.Approved, Version: 1})
	}
	if _, err := store.Replace(context.Background(), string(f.project.ID), books.Set{Commit: "c1"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SwitchToTree(context.Background(), string(f.project.ID), bk, []tree.Page{*pg}, nil, reqs); err != nil {
		t.Fatal(err)
	}
	f.h.SetBooks(&BooksRoutes{
		Read:     &BookReader{Store: store, Trees: store, Log: slog.New(slog.DiscardHandler)},
		Map:      NewBooksMap(f.store, store, nil, nil, nil),
		Requests: &BookRequestWrites{Requests: &BookRequests{Store: f.store, Books: store, Trees: store}},
		Book:     &BooksBook{Store: f.store, Trees: store, Settings: &BookSettings{Trees: store, Locks: &BooksLocks{}}},
	})
	for _, id := range []string{"targets", "commit", "uploads"} {
		rec := f.do(http.MethodGet, "/squawks/books/requests/"+id, f.ticket, "")
		var got TreeRequestRead
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.ID != id {
			t.Fatalf("request_read(%s) = %d %s", id, rec.Code, rec.Body)
		}
	}
	if rec := f.do(http.MethodGet, "/squawks/books/pages/help/commit", f.ticket, ""); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "unknown page") {
		t.Fatalf("book_read(help/commit) = %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(http.MethodGet, "/squawks/books/map", f.ticket, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("map_read with no map = %d %s", rec.Code, rec.Body)
	}
	// The writing routes: impl isn't one of acme's writers.
	for _, c := range []struct{ method, path, tool string }{
		{http.MethodPost, "/squawks/books/map", "map_edit"},
		{http.MethodPost, "/squawks/books/book", "book_put"},
		{http.MethodPost, "/squawks/books/requests", "request_create"},
		{http.MethodPost, "/squawks/books/requests/commit/edit", "request_edit"},
		{http.MethodPost, "/squawks/books/requests/commit/propose", "request_propose"},
		{http.MethodPost, "/squawks/books/requests/commit/remove", "request_remove"},
	} {
		if rec := f.do(c.method, c.path, f.ticket, `{"version":1}`); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "books.writers") {
			t.Fatalf("%s = %d %s", c.tool, rec.Code, rec.Body)
		}
	}
	if rec := f.do(http.MethodGet, "/squawks/books/nope", f.ticket, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("an unknown books route = %d %s", rec.Code, rec.Body)
	}
	if CoveHandlerFor("/squawks/books/requests/commit") != CoveSquawks {
		t.Fatal("/squawks/books/ isn't a cove path")
	}
}

// Without books, the books' routes answer 503 and never reach messaging.
func TestSquawksBooksOff(t *testing.T) {
	f := newSqFixture(t)
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/squawks/books/map"}, {http.MethodPost, "/squawks/books/map"}, {http.MethodPost, "/squawks/books/requests"},
	} {
		if rec := f.do(c.method, c.path, f.ticket, "{}"); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s %s = %d %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
}

// book_export and book_import are gone with the git copy: their routes are
// unknown books routes.
func TestSquawksBooksExportImportGone(t *testing.T) {
	f := newSqFixture(t)
	f.h.SetBooks(&BooksRoutes{Read: &BookReader{Store: books.NewMem(anchors.StripMarks), Log: slog.New(slog.DiscardHandler)}})
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/squawks/books/export"}, {http.MethodPost, "/squawks/books/import"},
	} {
		if rec := f.do(c.method, c.path, f.ticket, "{}"); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d, want 404", c.method, c.path, rec.Code)
		}
	}
}
