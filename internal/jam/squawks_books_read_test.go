package jam

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// overlayFixture is protophor's overlay fixture: one book, architecture,
// and requests where COV-1002 is after COV-1000 and COV-1004 after
// COV-1001, COV-1000 removes old.md, and COV-1003 adds new-page.md.
const overlayFixture = "../../third_party/protophor/bookbuild/test/fixture-requests-overlay"

// fixtureSet reads a fixture's metafore/ into a books.Set, as an import
// carries it, converted to marks, as an import converts it.
func fixtureSet(t *testing.T, dir string) books.Set {
	t.Helper()
	fsys := os.DirFS(dir)
	walk := func(root string) []books.File {
		var out []books.File
		err := fs.WalkDir(fsys, root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := fs.ReadFile(fsys, p)
			out = append(out, books.File{Path: strings.TrimPrefix(p, root+"/"), Data: data})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	set := books.Set{Commit: "c1"}
	set.Books = append(set.Books, books.BookFiles{
		Book:  books.Book{Name: "architecture", Folder: "architecture", Label: "arch/"},
		Files: walk(path.Join(anchors.BooksDir, "architecture")),
	})
	dirs, err := fs.ReadDir(fsys, anchors.RequestsDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range dirs {
		rq := books.Request{ID: d.Name()}
		for _, f := range walk(path.Join(anchors.RequestsDir, d.Name())) {
			if f.Path == anchors.RequestYML {
				rq.Config = f.Data
			} else {
				rq.Files = append(rq.Files, f)
			}
		}
		set.Requests = append(set.Requests, rq)
	}
	converted, _ := books.ConvertSet(set)
	return converted
}

type booksReadFixture struct {
	t     *testing.T
	store *books.Mem
	b     *BookReader
}

func newBooksReadFixture(t *testing.T) *booksReadFixture {
	store := books.NewMem(anchors.StripMarks)
	set := fixtureSet(t, overlayFixture)
	set.Map = &status.Map{Title: "Cove", Districts: []status.District{{ID: "jam", Name: "Jam"}}}
	set.MapYAML = []byte(readMapYAML)
	if _, err := store.Replace(context.Background(), "prj_a", set); err != nil {
		t.Fatal(err)
	}
	findings, states := books.Check(set)
	if err := store.SetCheck(context.Background(), "prj_a", findings, states); err != nil {
		t.Fatal(err)
	}
	return &booksReadFixture{t: t, store: store, b: &BookReader{Store: store, Log: slog.New(slog.DiscardHandler)}}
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

func TestBookPages(t *testing.T) {
	f := newBooksReadFixture(t)
	got := decodeOK[BookPagesView](t, f.get("/pages"))
	want := BookPagesView{Books: []BookPagesBook{{
		Name: "architecture", Folder: "architecture", Label: "arch/",
		Pages: []BookPageRef{
			{Path: "architecture/guide.md", Label: "arch/guide", Title: "Guide"},
			{Path: "architecture/old.md", Label: "arch/old", Title: "Old"},
			{Path: "architecture/plan.md", Label: "arch/plan", Title: "Plan"},
		},
	}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("book_pages = %+v; want %+v", got, want)
	}
	if one := decodeOK[BookPagesView](t, f.get("/pages?book=architecture")); !reflect.DeepEqual(one, want) {
		t.Errorf("book_pages(architecture) = %+v", one)
	}
	if rec := f.get("/pages?book=help"); rec.Code != http.StatusNotFound {
		t.Errorf("an unknown book = %d; want 404", rec.Code)
	}
	if none := decodeOK[BookPagesView](t, f.serve(http.MethodGet, "prj_other", "/pages")); len(none.Books) != 0 {
		t.Errorf("another project's books = %+v; want none", none)
	}
}

// book_pages leaves out what protophor's catalog doesn't count as a page:
// the nav files book.yml's nav names, and the files in its exclude folders.
func TestBookPagesCatalogPages(t *testing.T) {
	store := books.NewMem(anchors.StripMarks)
	cfg := []byte("name: help\ntitle: Help\nnav: [guide.md]\nexclude: [drafts/]\n")
	set := books.Set{Commit: "c1", Books: []books.BookFiles{{
		Book: books.Book{Name: "help", Folder: "help", Config: cfg},
		Files: []books.File{
			{Path: "book.yml", Data: cfg},
			{Path: "drafts/x.md", Data: []byte("# X\n")},
			{Path: "guide.md", Data: []byte("* [Start](start.md)\n")},
			{Path: "start.md", Data: []byte("# Start\n")},
		},
	}}}
	if _, err := store.Replace(context.Background(), "prj_a", set); err != nil {
		t.Fatal(err)
	}
	f := &booksReadFixture{t: t, store: store, b: &BookReader{Store: store, Log: slog.New(slog.DiscardHandler)}}
	got := decodeOK[BookPagesView](t, f.get("/pages"))
	want := []BookPageRef{{Path: "help/start.md", Label: "start", Title: "Start"}}
	if len(got.Books) != 1 || !reflect.DeepEqual(got.Books[0].Pages, want) {
		t.Errorf("book_pages = %+v; want pages %+v", got, want)
	}
}

func TestBookReadAsIs(t *testing.T) {
	f := newBooksReadFixture(t)
	got := decodeOK[BookPageText](t, f.get("/pages/architecture/plan.md"))
	raw, err := os.ReadFile(overlayFixture + "/metafore/books/architecture/plan.md")
	if err != nil {
		t.Fatal(err)
	}
	if got.Page != "architecture/plan.md" || got.Text != anchors.Strip(string(raw)) || strings.Contains(got.Text, ":mf-") {
		t.Errorf("as-is = %+v", got)
	}
	if got.Applied != nil || got.Left != nil {
		t.Errorf("as-is applied %v, left %v; want none", got.Applied, got.Left)
	}
}

func TestBookReadAppliesRequestsAfterFirst(t *testing.T) {
	f := newBooksReadFixture(t)
	// COV-1002 is written against COV-1000's text: asking for it applies
	// COV-1000 first.
	got := decodeOK[BookPageText](t, f.get("/pages/architecture/plan.md?requests=COV-1002"))
	if !slices.Equal(got.Applied, []string{"COV-1000", "COV-1002"}) {
		t.Errorf("applied = %v; want [COV-1000 COV-1002]", got.Applied)
	}
	if !strings.Contains(got.Text, "check prompt caching from two different strategies") {
		t.Errorf("text = %q; want COV-1002's slot in COV-1000's", got.Text)
	}
	if strings.Contains(got.Text, "COV-1000") || strings.Contains(got.Text, "COV-1002") {
		t.Errorf("text still holds an applied request's anchors: %q", got.Text)
	}

	// A new page is there with its request applied, and a removed one isn't.
	added := decodeOK[BookPageText](t, f.get("/pages/architecture/new-page.md?requests=COV-1003"))
	if !slices.Equal(added.Applied, []string{"COV-1003"}) || added.Text == "" {
		t.Errorf("new page = %+v", added)
	}
	if rec := f.get("/pages/architecture/old.md?requests=COV-1000"); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "removed") {
		t.Errorf("a removed page = %d %s; want 404, removed", rec.Code, rec.Body)
	}

	all := decodeOK[BookPageText](t, f.get("/pages/architecture/plan.md?requests=all"))
	// COV-1001 conflicts with COV-1000, and so does COV-1004, whose mark is
	// in COV-1001's text, inside COV-1000's mf-del.
	wantLeft := []anchors.Left{{Req: "COV-1001", Reason: "conflict", With: []string{"COV-1000"}}, {Req: "COV-1004", Reason: "conflict", With: []string{"COV-1000"}}}
	if !slices.Equal(all.Applied, []string{"COV-1000", "COV-1002", "COV-1003", "fixes"}) || !reflect.DeepEqual(all.Left, wantLeft) {
		t.Errorf("all applied = %v, left = %v", all.Applied, all.Left)
	}
}

func TestBookReadUnknown(t *testing.T) {
	f := newBooksReadFixture(t)
	for _, rest := range []string{
		"/pages/architecture/missing.md",
		"/pages/help/guide.md",
		"/pages/architecture/book.yml",
		"/pages/guide.md",
		"/pages/architecture/new-page.md", // only with COV-1003 applied
		"/pages/architecture/missing.md?requests=COV-1000",
		"/pages/architecture/plan.md?requests=COV-1000,COV-9",
		"/requests/COV-9",
	} {
		if rec := f.get(rest); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d %s; want 404", rest, rec.Code, rec.Body)
		}
	}
	if rec := f.get("/pages/architecture/plan.md?requests=COV-9"); !strings.Contains(rec.Body.String(), "unknown request COV-9") {
		t.Errorf("an unknown request = %s", rec.Body)
	}
}

func TestRequestRead(t *testing.T) {
	f := newBooksReadFixture(t)
	got := decodeOK[BookRequestRead](t, f.get("/requests/COV-1004"))
	if got.ID != "COV-1004" || !strings.Contains(got.RequestYML, "after:\n  - COV-1001\n") || len(got.Files) != 0 {
		t.Errorf("request_read(COV-1004) = %+v", got)
	}
	if got.Lifecycle != books.Approved || got.Version != 1 {
		t.Errorf("lifecycle = %q, version %d; want an import's approved, at 1", got.Lifecycle, got.Version)
	}
	if got.State == nil || !slices.Equal(got.State.BlockedBy, []string{"COV-1001"}) || got.State.Ready {
		t.Errorf("state = %+v; want blocked by COV-1001", got.State)
	}
	withFile := decodeOK[BookRequestRead](t, f.get("/requests/COV-1003"))
	// COV-1003's stale slot converted with the text its anchor enclosed.
	if !slices.Equal(withFile.Files, []string{"architecture/new-page.md"}) || withFile.State == nil || !withFile.State.Ready {
		t.Errorf("request_read(COV-1003) = %+v", withFile)
	}

}

const readMapYAML = "title: Cove # the map\ndistricts:\n  - {id: jam, name: Jam, at: [0, 0], size: [1, 1]}\n"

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
	set := books.Set{Commit: "c1", Requests: []books.Request{
		{ID: "targets", Config: []byte("title: T\n")}, {ID: "commit", Config: []byte("title: C\n")}, {ID: "uploads", Config: []byte("title: U\n")},
	}}
	if _, err := store.Replace(context.Background(), string(f.project.ID), set); err != nil {
		t.Fatal(err)
	}
	f.h.SetBooks(&BooksRoutes{
		Read:     &BookReader{Store: store, Log: slog.New(slog.DiscardHandler)},
		Map:      NewBooksMap(f.store, store, nil, nil, nil),
		Requests: &BookRequestWrites{Requests: &BookRequests{Store: f.store, Books: store}},
		Book:     &BooksBook{Store: f.store, Trees: store, Settings: &BookSettings{Trees: store, Locks: &BooksLocks{}}},
	})
	for _, id := range []string{"targets", "commit", "uploads"} {
		rec := f.do(http.MethodGet, "/squawks/books/requests/"+id, f.ticket, "")
		var got BookRequestRead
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

// pagesOnly is a books store whose Files fails, in a View too: a reading
// route that lists or overlays pages reads them with Pages, never every
// file's bytes.
type pagesOnly struct{ books.Store }

func (pagesOnly) Files(context.Context, string, string) ([]books.File, error) {
	return nil, errors.New("Files read every file's bytes")
}

func (p pagesOnly) View(ctx context.Context, project string, read func(books.Reader) error) error {
	return p.Store.View(ctx, project, func(r books.Reader) error { return read(pagesOnlyReader{r}) })
}

type pagesOnlyReader struct{ books.Reader }

func (pagesOnlyReader) Files(context.Context, string, string) ([]books.File, error) {
	return nil, errors.New("Files read every file's bytes")
}

// importMidRead is a books store where next is imported just after the
// first read of the books' list, on the store or in a View.
type importMidRead struct {
	books.Store
	next books.Set
	once sync.Once
}

func (s *importMidRead) Books(ctx context.Context, project string) ([]books.Book, error) {
	bs, err := s.Store.Books(ctx, project)
	s.importNext(ctx, project)
	return bs, err
}

func (s *importMidRead) View(ctx context.Context, project string, read func(books.Reader) error) error {
	return s.Store.View(ctx, project, func(r books.Reader) error { return read(importMidReadReader{r, s}) })
}

func (s *importMidRead) importNext(ctx context.Context, project string) {
	s.once.Do(func() {
		if _, err := s.Store.Replace(ctx, project, s.next); err != nil {
			panic(err)
		}
	})
}

type importMidReadReader struct {
	books.Reader
	s *importMidRead
}

func (r importMidReadReader) Books(ctx context.Context, project string) ([]books.Book, error) {
	bs, err := r.Reader.Books(ctx, project)
	r.s.importNext(ctx, project)
	return bs, err
}

// A read that an import lands in the middle of reads the books as they
// were before it: an import that drops a book gives no 404.
func TestBookReadSeesOneImport(t *testing.T) {
	next := books.Set{Commit: "c2", Books: []books.BookFiles{{
		Book:  books.Book{Name: "help", Folder: "help"},
		Files: []books.File{{Path: "a.md", Data: []byte("# A\n")}},
	}}}
	for _, route := range []string{"/pages", "/pages/architecture/plan.md?requests=all"} {
		f := newBooksReadFixture(t)
		want := f.get(route).Body.String()
		f.b.Store = &importMidRead{Store: f.store, next: next}
		if rec := f.get(route); rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Errorf("GET %s with an import midway = %d %s; want the books before it, %s", route, rec.Code, rec.Body, want)
		}
		if c, _ := f.store.Commit(context.Background(), "prj_a"); c != "c2" {
			t.Errorf("GET %s: commit = %q; want the import, c2, landed", route, c)
		}
	}
}

func TestBookReadReadsOnlyPages(t *testing.T) {
	f := newBooksReadFixture(t)
	want := decodeOK[BookPagesView](t, f.get("/pages"))
	wantText := decodeOK[BookPageText](t, f.get("/pages/architecture/plan.md?requests=all"))
	f.b.Store = pagesOnly{f.store}
	if got := decodeOK[BookPagesView](t, f.get("/pages")); !reflect.DeepEqual(got, want) {
		t.Errorf("book_pages = %+v; want %+v", got, want)
	}
	if got := decodeOK[BookPageText](t, f.get("/pages/architecture/plan.md?requests=all")); !reflect.DeepEqual(got, wantText) {
		t.Errorf("book_read = %+v; want %+v", got, wantText)
	}
}
