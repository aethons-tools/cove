package jam

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/signal/signaltest"
)

type mapFixture struct {
	t     *testing.T
	books *books.Mem
	h     *BooksMap
	sigs  <-chan signal.Signal
	pid   string
}

const (
	mapV1 = "title: App\ndistricts:\n  - {id: a, name: A, at: [0, 0], size: [1, 1], pages: [help/a]}\n"
	// mapV2 covers no page, so Check reports map-empty-district and
	// map-uncovered-page.
	mapV2 = "title: App # edited\ndistricts:\n  - {id: b, name: B, at: [0, 0], size: [2, 2], pages: [help/nothing]}\n"
)

// newMapFixture is project app, whose writers are editors, with book help
// (page a.md) and mapV1 at version 1.
func newMapFixture(t *testing.T) *mapFixture {
	t.Helper()
	files := map[string]string{
		"projects/app/project.yml":      "kind: project\nversion: 1\nbooks:\n  writers: [editor]\n",
		"projects/app/roles/editor.yml": "kind: role\nversion: 1\n",
		"projects/app/roles/coder.yml":  "kind: role\nversion: 1\n",
	}
	st := NewMemStore()
	applyPlan(t, st, planOn(t, st, treeOf(t, files)))
	app, _ := st.GetProject("app")
	set, findings, err := books.SetOf(books.Bundle{
		Commit: c1,
		Books: map[string]books.BundleDir{"help": {Files: map[string][]byte{
			"book.yml": []byte("name: help\ntitle: Help\nlabel: help/\n"),
			"nav.md":   []byte("* [A](a.md)\n"),
			"a.md":     []byte("# A\n\nOne.\n"),
		}}},
		Map: mapV1,
	})
	if err != nil || len(findings) > 0 {
		t.Fatal(err, findings)
	}
	bs := books.NewMem(anchors.StripMarks)
	if _, err := bs.Replace(context.Background(), string(app.ID), set); err != nil {
		t.Fatal(err)
	}
	bus := signaltest.Bus(t)
	sigs, cancel := bus.Subscribe(signal.Filter{Sources: []signal.Source{signal.SourceBooks}})
	t.Cleanup(cancel)
	return &mapFixture{t: t, books: bs, h: NewBooksMap(st, bs, bus, nil, nil), sigs: sigs, pid: string(app.ID)}
}

func (f *mapFixture) edit(role, yml string, version int) *httptest.ResponseRecorder {
	f.t.Helper()
	body, _ := json.Marshal(BookMapEdit{YAML: yml, Version: version})
	r := httptest.NewRequest(http.MethodPost, "/squawks/books/map", strings.NewReader(string(body)))
	w := httptest.NewRecorder()
	f.h.Handle(w, r, Instance{ActorID: "act_1", Project: "app", Role: role})
	return w
}

// expectRefusal checks the answer's code and error text, and that the
// map is still mapV1 at version 1, with no signal sent.
func (f *mapFixture) expectRefusal(w *httptest.ResponseRecorder, code int, text string) booksMapRefusal {
	f.t.Helper()
	var res booksMapRefusal
	if w.Code != code || json.Unmarshal(w.Body.Bytes(), &res) != nil || !strings.Contains(res.Error, text) {
		f.t.Fatalf("map_edit = %d %s, want %d with %q", w.Code, w.Body, code, text)
	}
	m, err := f.books.Map(context.Background(), f.pid)
	if err != nil || string(m.YAML) != mapV1 || m.Version != 1 {
		f.t.Fatalf("after a refusal, the map = %q at %d (%v); want mapV1 at 1", m.YAML, m.Version, err)
	}
	signaltest.None(f.t, f.sigs, 50*time.Millisecond)
	return res
}

// An edit that stands replaces the map as written, raises the version,
// runs Check, and sends a books signal; map_read then answers it.
func TestBooksMapEdit(t *testing.T) {
	f := newMapFixture(t)
	got := decodeOK[BookMapRead](t, f.edit("editor", mapV2, 1))
	if got.Version != 2 || got.YAML != mapV2 || got.Map.Title != "App" || len(got.Map.Districts) != 1 || got.Map.Districts[0].ID != "b" {
		t.Fatalf("map_edit = %+v", got)
	}
	ctx := context.Background()
	findings, err := f.books.Findings(ctx, f.pid)
	if err != nil {
		t.Fatal(err)
	}
	var codes []string
	for _, x := range findings {
		codes = append(codes, x.Code)
	}
	if strings.Join(codes, ",") != "map-uncovered-page,map-empty-district" && strings.Join(codes, ",") != "map-empty-district,map-uncovered-page" {
		t.Errorf("Check's findings = %+v; want the new map's empty district and uncovered page", findings)
	}
	s := signaltest.Recv(t, f.sigs)
	if s.Books == nil || s.Books.Project != f.pid || s.Books.Commit != c1 {
		t.Errorf("signal = %+v", s)
	}
	read := decodeOK[BookMapRead](t, func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		(&BookReader{Store: f.books}).ServeRead(w, httptest.NewRequest(http.MethodGet, "/squawks/books/map", nil), f.pid, "/map")
		return w
	}())
	if read.YAML != mapV2 || read.Version != 2 {
		t.Errorf("map_read after the edit = %q at %d", read.YAML, read.Version)
	}
	// The next edit is written against version 2.
	if got := decodeOK[BookMapRead](t, f.edit("editor", mapV1, 2)); got.Version != 3 {
		t.Errorf("a second edit = %+v; want version 3", got)
	}
}

// A 409 names the map's version now.
func TestBooksMapEditRefusesAnOlderVersion(t *testing.T) {
	f := newMapFixture(t)
	for _, v := range []int{0, 2} {
		res := f.expectRefusal(f.edit("editor", mapV2, v), http.StatusConflict, "read it again")
		if res.Version == nil || *res.Version != 1 || !strings.Contains(res.Error, "at version 1") {
			t.Errorf("version %d: refusal = %+v; want it to name version 1", v, res)
		}
	}
}

// Once a re-import drops the map, map_read's 404 and map_edit's 409 name the
// version it last had, which a new map is written against.
func TestBooksMapEditAfterTheMapIsDropped(t *testing.T) {
	f := newMapFixture(t)
	ctx := context.Background()
	set, err := books.StoredSet(ctx, f.books, f.pid)
	if err != nil {
		t.Fatal(err)
	}
	set.Map, set.MapYAML = nil, nil
	if _, err := f.books.Replace(ctx, f.pid, set); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	(&BookReader{Store: f.books}).ServeRead(w, httptest.NewRequest(http.MethodGet, "/squawks/books/map", nil), f.pid, "/map")
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "against version 2") {
		t.Fatalf("map_read with the map dropped = %d %s; want 404 naming version 2", w.Code, w.Body)
	}
	var res booksMapRefusal
	if w := f.edit("editor", mapV2, 1); w.Code != http.StatusConflict || json.Unmarshal(w.Body.Bytes(), &res) != nil || res.Version == nil || *res.Version != 2 {
		t.Fatalf("map_edit on version 1 = %d %s; want 409 with version 2", w.Code, w.Body)
	}
	if got := decodeOK[BookMapRead](t, f.edit("editor", mapV2, *res.Version)); got.Version != 3 || got.YAML != mapV2 {
		t.Fatalf("map_edit on version 2 = %+v; want version 3", got)
	}
}

// versionRace is a books store whose SetMap loses to a concurrent edit,
// though MapVersion reads the version the edit was written against.
type versionRace struct{ books.Store }

func (versionRace) SetMap(context.Context, string, []byte, int) (books.Map, error) {
	return books.Map{}, books.ErrVersion
}

func (versionRace) MapVersion(context.Context, string) (int, error) { return 1, nil }

// A 409 never says the map is at the version the edit was written against.
func TestBooksMapEditConflictNamesNoSameVersion(t *testing.T) {
	f := newMapFixture(t)
	f.h.books = versionRace{f.books}
	res := f.expectRefusal(f.edit("editor", mapV2, 1), http.StatusConflict, "the map has changed since version 1")
	if res.Version != nil {
		t.Fatalf("refusal names version %d", *res.Version)
	}
}

func TestBooksMapEditRefusesABadMap(t *testing.T) {
	f := newMapFixture(t)
	for _, yml := range []string{
		"districts: []\n", // no title
		"title: App\ndistricts:\n  - {id: a, name: A, at: [0, 0], size: [1, 1]}\nlinks:\n  - [a, nowhere]\n",
		"title: [\n",
	} {
		res := f.expectRefusal(f.edit("editor", yml, 1), http.StatusUnprocessableEntity, "isn't valid")
		if len(res.Findings) == 0 || res.Findings[0].Code != "bad-map" || res.Findings[0].File != books.MapFile {
			t.Errorf("%q: findings = %+v; want bad-map", yml, res.Findings)
		}
	}
}

func TestBooksMapEditRefusesANonWriter(t *testing.T) {
	f := newMapFixture(t)
	f.expectRefusal(f.edit("coder", mapV2, 1), http.StatusForbidden, "books.writers")
	w := httptest.NewRecorder()
	f.h.Handle(w, httptest.NewRequest(http.MethodPost, "/squawks/books/map", strings.NewReader("{}")), Instance{Project: "nope", Role: "editor"})
	if w.Code != http.StatusForbidden {
		t.Errorf("no project = %d %s; want 403", w.Code, w.Body)
	}
}

func TestBooksMapEditRefusesABadRequest(t *testing.T) {
	f := newMapFixture(t)
	w := httptest.NewRecorder()
	f.h.Handle(w, httptest.NewRequest(http.MethodPost, "/squawks/books/map", strings.NewReader("not json")), Instance{Project: "app", Role: "editor"})
	f.expectRefusal(w, http.StatusBadRequest, "invalid edit")
	w = httptest.NewRecorder()
	f.h.Handle(w, httptest.NewRequest(http.MethodPost, "/squawks/books/map", strings.NewReader(`{"yaml":"`+strings.Repeat("x", MaxBooksMapBytes)+`"}`)), Instance{Project: "app", Role: "editor"})
	f.expectRefusal(w, http.StatusRequestEntityTooLarge, "over")
	w = httptest.NewRecorder()
	f.h.Handle(w, httptest.NewRequest(http.MethodGet, "/squawks/books/map", nil), Instance{Project: "app", Role: "editor"})
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET = %d; want 405", w.Code)
	}
}

// A project with no books in Jam has no map to change, and the refusal names
// the operator's jam books put-book, not the retired import.
func TestBooksMapEditWithNoBooks(t *testing.T) {
	f := newMapFixture(t)
	f.h.books = books.NewMem(anchors.StripMarks)
	w := f.edit("editor", mapV2, 0)
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "jam books put-book") || strings.Contains(w.Body.String(), "import") {
		t.Fatalf("map_edit = %d %s; want 404", w.Code, w.Body)
	}
}
