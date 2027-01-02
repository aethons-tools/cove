package userui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/signal/signaltest"
)

// The books API (the architecture book's books.md, "The books API") over an
// in-memory books.Store.

// booksEnv is the user area with proj's books still on marks: the help book
// (a page) at commit c1, which a project that hasn't converted keeps
// read-only.
func booksEnv(t *testing.T) (*env, jam.Participant, http.Handler) {
	t.Helper()
	e, p := fixture()
	st := books.NewMem(anchors.StripMarks)
	proj, _ := e.st.GetProject("proj")
	set := books.Set{Commit: "c1",
		Books: []books.BookFiles{{
			Book:  books.Book{Name: "jam", Folder: "help", Label: "help/", Config: []byte("name: jam\ntitle: Jam manual\n")},
			Files: []books.File{{Path: "glossary.md", Data: []byte("# Glossary\n")}, {Path: "img/shot.png", Data: []byte{0x89, 'P', 'N', 'G'}}},
		}},
		Requests: []books.Request{{ID: "COV-9", Config: []byte("title: \"Say more\"\nchangelog: \"More\"\n")}},
	}
	if _, err := st.Replace(t.Context(), string(proj.ID), set); err != nil {
		t.Fatal(err)
	}
	e.Deps.Books, e.Deps.Trees = st, st
	return e, p, Handler(e.Deps, nil)
}

func booksGet(h http.Handler, p jam.Participant, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, asPrincipal(httptest.NewRequest("GET", "/app/user/api/projects/"+path, nil), p, false))
	return rec
}

// A project still on marks has no books to show: every route answers the
// "aren't on the block model yet" conflict.
func TestBooksRoutesOnMarks(t *testing.T) {
	_, p, h := booksEnv(t)
	for _, path := range []string{"proj/books", "proj/books/requests/COV-9", "proj/books/help/files/img/shot.png"} {
		rec := booksGet(h, p, path)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "aren't on the block model yet") {
			t.Errorf("GET %s = %d %s; want 409", path, rec.Code, rec.Body)
		}
	}
}

// A project with no books in Jam lists none, so the app says so, and has no
// request or file to read.
func TestBooksRoutesWithNoBooks(t *testing.T) {
	e, p, _ := booksEnv(t)
	empty := books.NewMem(anchors.StripMarks)
	e.Deps.Books, e.Deps.Trees = empty, empty
	h := Handler(e.Deps, nil)
	rec := booksGet(h, p, "proj/books")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET proj/books = %d %s; want 200", rec.Code, rec.Body)
	}
	var v TreeBooksView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if v.Books == nil || len(v.Books) != 0 || len(v.Pages) != 0 || len(v.Requests) != 0 {
		t.Errorf("books = %+v; want empty lists", v)
	}
	for _, path := range []string{"proj/books/requests/COV-9", "proj/books/help/files/img/shot.png", "proj/books/pages/p1"} {
		if rec := booksGet(h, p, path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d %s; want 404", path, rec.Code, rec.Body)
		}
	}
}

func TestBookFileHeaders(t *testing.T) {
	_, p, h, _ := treeBooksEnv(t)
	for _, tc := range []struct {
		path, typ, disp string
	}{
		{"img/shot.png", "image/png", `inline; filename=shot.png`},
		{"img/map.svg", "image/svg+xml", `attachment; filename=map.svg`},
		{"proto/app.html", "text/html; charset=utf-8", `attachment; filename=app.html`},
	} {
		rec := booksGet(h, p, "proj/books/help/files/"+tc.path)
		hd := rec.Header()
		if rec.Code != http.StatusOK || hd.Get("Content-Type") != tc.typ || hd.Get("Content-Disposition") != tc.disp ||
			hd.Get("X-Content-Type-Options") != "nosniff" || hd.Get("Content-Security-Policy") != "sandbox" {
			t.Errorf("%s = %d %v", tc.path, rec.Code, hd)
		}
	}
	rec := booksGet(h, p, "proj/books/help/files/img/shot.png")
	if rec.Body.String() != "\x89PNG" {
		t.Errorf("png body = %q", rec.Body)
	}
	if rec := booksGet(h, p, "proj/books/help/files/img/none.png"); rec.Code != http.StatusNotFound {
		t.Errorf("missing file = %d, want 404", rec.Code)
	}
}

// A viewer who isn't a member of the project, an unknown project, and
// books turned off are all 404 on every route.
func TestBooksAPINotAMember(t *testing.T) {
	e, p, h := booksEnv(t)
	routes := []string{"/books", "/books/help/files/img/shot.png", "/books/requests/COV-9"}
	stranger := p
	stranger.Projects = nil
	for _, r := range routes {
		if rec := booksGet(h, stranger, "proj"+r); rec.Code != http.StatusNotFound {
			t.Errorf("non-member %s = %d, want 404", r, rec.Code)
		}
		if rec := booksGet(h, p, "nope"+r); rec.Code != http.StatusNotFound {
			t.Errorf("unknown project %s = %d, want 404", r, rec.Code)
		}
	}
	e.Deps.Books = nil
	off := Handler(e.Deps, nil)
	for _, r := range routes {
		if rec := booksGet(off, p, "proj"+r); rec.Code != http.StatusNotFound {
			t.Errorf("books off %s = %d, want 404", r, rec.Code)
		}
	}
}

// A books signal reaches a member's stream as `books` with the project's
// name; a project the viewer isn't a member of sends nothing.
func TestEventsStreamsBooksToMembers(t *testing.T) {
	e, p := fixture()
	if err := e.st.CreateProject("other"); err != nil {
		t.Fatal(err)
	}
	proj, _ := e.st.GetProject("proj")
	other, _ := e.st.GetProject("other")
	bus := signaltest.Bus(t)
	srv := eventsServer(t, Handler(e.Deps, nil, WithSignals(bus)), p)
	req, _ := http.NewRequestWithContext(t.Context(), "GET", srv.URL+"/app/user/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines := sseLines(resp.Body)
	var buf strings.Builder
	sseRead(t, lines, &buf, "retry: 3000")
	booksSignal := func(project string) signal.Signal {
		return signal.Signal{V: signal.Version, ID: "books:" + project + ":c1", At: time.Now(), Source: signal.SourceBooks,
			Books: &signal.Books{Project: project, Commit: "c1"}}
	}
	unitSignal := func(id string, seq int64) signal.Signal {
		return signal.Signal{V: signal.Version, ID: id, At: time.Now(), Source: signal.SourceUnit,
			Unit: &signal.Unit{Unit: "wrk_1", Kind: "unit.reported", Seq: seq}}
	}
	bus.Publish(booksSignal(string(other.ID)))
	bus.Publish(unitSignal("u1", 1))
	sseRead(t, lines, &buf, "event: changed")
	// When both signals arrive in one burst, the stream writes books after
	// changed: read up to a second changed, so a leaked books is already in.
	bus.Publish(unitSignal("u2", 2))
	var more strings.Builder
	sseRead(t, lines, &more, "event: changed")
	buf.WriteString(more.String())
	if strings.Contains(buf.String(), "event: books") {
		t.Fatalf("another project's books reached the stream:\n%s", buf.String())
	}
	bus.Publish(booksSignal(string(proj.ID)))
	sseRead(t, lines, &buf, "event: books\ndata: proj\n\n")
}

// A burst across two member projects sends one named `books` for each, and a
// name that can't be one data line is sent as 1.
func TestEventsStreamsBooksPerProject(t *testing.T) {
	e, p := fixture()
	for _, name := range []string{"other", "two\nlines"} {
		if err := e.st.CreateProject(name); err != nil {
			t.Fatal(err)
		}
	}
	p.Projects = append(p.Projects, "other", "two\nlines")
	proj, _ := e.st.GetProject("proj")
	other, _ := e.st.GetProject("other")
	odd, _ := e.st.GetProject("two\nlines")
	bus := signaltest.Bus(t)
	srv := eventsServer(t, Handler(e.Deps, nil, WithSignals(bus)), p)
	req, _ := http.NewRequestWithContext(t.Context(), "GET", srv.URL+"/app/user/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines := sseLines(resp.Body)
	var buf strings.Builder
	sseRead(t, lines, &buf, "retry: 3000")
	for i, id := range []ident.ID{proj.ID, other.ID, odd.ID} {
		bus.Publish(signal.Signal{V: signal.Version, ID: fmt.Sprintf("books:%d", i), At: time.Now(), Source: signal.SourceBooks,
			Books: &signal.Books{Project: string(id), Commit: "c1"}})
	}
	for _, want := range []string{"event: books\ndata: proj\n\n", "event: books\ndata: other\n\n", "event: books\ndata: 1\n\n"} {
		sseRead(t, lines, &buf, want)
	}
}

// A burst sends one `books` per project however many changes it holds.
func TestBurstOfBooksCoalesces(t *testing.T) {
	more := make(chan signal.Signal, 2)
	more <- signal.Signal{V: signal.Version, ID: "k2", Source: signal.SourceBooks, Books: &signal.Books{Project: "prj_1"}}
	more <- signal.Signal{V: signal.Version, ID: "k3", Source: signal.SourceBooks, Books: &signal.Books{Project: "prj_2"}}
	b := burstOf(signal.Signal{V: signal.Version, ID: "k1", Source: signal.SourceBooks, Books: &signal.Books{Project: "prj_1"}}, more)
	if b.changed || !reflect.DeepEqual(b.books, []string{"prj_1", "prj_2"}) {
		t.Fatalf("burst = %+v", b)
	}
}

// booksWriteEnv is booksEnv with requests written through BookRequests:
// alice approves, bob is a member who doesn't, and unit PROJ-1 is the
// parent of the requests created.
func booksWriteEnv(t *testing.T) (e *env, alice, bob jam.Participant, h http.Handler) {
	t.Helper()
	e, alice, _ = booksEnv(t)
	if err := jam.AddPerson(e.st, "proj", jam.Human{Name: "bob", Identity: []jam.OIDCIdentity{{Issuer: "https://idp", Subject: "sub-bob"}}}); err != nil {
		t.Fatal(err)
	}
	bobID, _ := e.st.LookupName(ident.User, "bob")
	bob = jam.Participant{Issuer: "https://idp", Subject: "sub-bob", UserID: bobID, Projects: []string{"proj"}, Name: "bob"}
	if err := e.st.SetProjectBooks("proj", jam.ProjectBooks{Approvers: []ident.ID{alice.UserID}}); err != nil {
		t.Fatal(err)
	}
	proj, _ := e.st.GetProject("proj")
	units := jam.NewMemUnitStore(nil, nil)
	if _, err := units.CreateRef(t.Context(), proj.ID, &jam.UnitRef{Connection: "con_lin", Key: "PROJ-1"}, false); err != nil {
		t.Fatal(err)
	}
	e.Deps.BookRequests = &jam.BookRequests{Store: e.st, Books: e.Deps.Books, Trees: e.Deps.Trees, Units: units, Talk: e.Intercom}
	return e, alice, bob, Handler(e.Deps, nil)
}

func booksPost(h http.Handler, p jam.Participant, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/app/user/api/projects/"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec, asPrincipal(req, p, false))
	return rec
}

func booksRefused(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) BookRequestRefusal {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d %s; want %d", rec.Code, rec.Body, status)
	}
	var r BookRequestRefusal
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.Code != code || r.Error == "" {
		t.Errorf("refusal = %+v; want code %s and a reason", r, code)
	}
	return r
}

// A project still on marks refuses every write: its books are read-only
// until it converts.
func TestBookRequestWritesOnMarks(t *testing.T) {
	_, alice, _, h := booksWriteEnv(t)
	for _, c := range []struct{ path, body string }{
		{"proj/books/requests", `{"unit":"PROJ-1","title":"One","changelog":"x"}`},
		{"proj/books/requests/COV-9/edit", `{"version":1,"ops":[{"op":"fields","title":"x"}]}`},
		{"proj/books/requests/COV-9/propose", `{}`},
		{"proj/books/requests/COV-9/approve", `{"version":1}`},
		{"proj/books/requests/COV-9/apply", `{}`},
		{"proj/books/requests/COV-9/remove", `{}`},
	} {
		r := booksRefused(t, booksPost(h, alice, c.path, c.body), http.StatusConflict, "conflict")
		if !strings.Contains(r.Error, "aren't on the block model yet") {
			t.Errorf("POST %s: refusal = %q", c.path, r.Error)
		}
	}
}

// A project with no books in Jam refuses every write with the operator's
// jam books put-book.
func TestBookRequestWritesWithNoBooks(t *testing.T) {
	e, alice, _, _ := booksWriteEnv(t)
	empty := books.NewMem(anchors.StripMarks)
	e.Deps.BookRequests.Trees = empty
	e.Deps.Books, e.Deps.Trees = empty, empty
	h := Handler(e.Deps, nil)
	for _, c := range []struct{ path, body string }{
		{"proj/books/requests", `{"unit":"PROJ-1","title":"One","changelog":"x"}`},
		{"proj/books/requests/COV-9/propose", `{}`},
	} {
		r := booksRefused(t, booksPost(h, alice, c.path, c.body), http.StatusConflict, "conflict")
		if !strings.Contains(r.Error, "jam books put-book") {
			t.Errorf("POST %s: refusal = %q", c.path, r.Error)
		}
	}
}

func TestBookRequestWritesRefused(t *testing.T) {
	e, alice, _, h := booksWriteEnv(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, asPrincipal(httptest.NewRequest("POST", "/app/user/api/projects/proj/books/requests/COV-9/propose", strings.NewReader("{}")), alice, false))
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("a form post = %d; want 415", rec.Code)
	}
	booksRefused(t, booksPost(h, alice, "proj/books/requests/COV-9/merge", `{}`), http.StatusNotFound, "not_found")
	booksRefused(t, booksPost(h, alice, "other/books/requests", `{"unit":"PROJ-1","title":"x","changelog":"x"}`), http.StatusNotFound, "not_found")
	e.Deps.BookRequests = nil
	booksRefused(t, booksPost(Handler(e.Deps, nil), alice, "proj/books/requests/COV-9/propose", `{}`), http.StatusServiceUnavailable, "unavailable")
}
