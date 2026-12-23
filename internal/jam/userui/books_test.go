package userui

import (
	"context"
	"encoding/json"
	"errors"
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
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/signal/signaltest"
)

// The books API (metafore/books/architecture/usage/jam/books.md#the-books-api)
// over an in-memory books.Store.

const (
	booksStart  = "---\nsummary: Start here.\n---\n# Signing in\n\nHello.\n\n:::mf-ins{req=COV-9}\nMore.\n:::\n"
	booksNav    = "* [Signing in](start/signing-in.md)\n* [Glossary](glossary.md)\n"
	booksReqYML = "title: \"Say more\"\nchangelog: \"More\"\n"
)

// booksEnv is the user area with proj's books imported at commit c1: the
// help book (two pages, two navs, a png, an svg, and an html prototype) and
// requests COV-9 (with a state, a mark in start/signing-in.md) and
// COV-10 (none).
func booksEnv(t *testing.T) (*env, jam.Participant, http.Handler) {
	t.Helper()
	e, p := fixture()
	st := books.NewMem(anchors.StripMarks)
	proj, _ := e.st.GetProject("proj")
	set := books.Set{Commit: "c1",
		Books: []books.BookFiles{{
			Book: books.Book{Name: "jam", Folder: "help", Label: "help/",
				Config: []byte("name: jam\ntitle: Jam manual\nnav: [nav.md, more/nav.md, gone/nav.md]\n")},
			Files: []books.File{
				{Path: "start/signing-in.md", Data: []byte(booksStart)},
				{Path: "glossary.md", Data: []byte("---\nid: terms\n---\n```\n# not a heading\n```\n# Glossary #\n")},
				{Path: "nav.md", Data: []byte(booksNav)},
				{Path: "more/nav.md", Data: []byte("* [Terms](../glossary.md)\n")},
				{Path: "img/shot.png", Data: []byte{0x89, 'P', 'N', 'G'}},
				{Path: "img/map.svg", Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)},
				{Path: "proto/app.html", Data: []byte("<script>alert(1)</script>")},
			},
		}},
		Requests: []books.Request{
			{ID: "COV-9", Config: []byte(booksReqYML), Check: &status.Request{Ready: true},
				Files: []books.File{{Path: "help/new.md", Data: []byte("# New\n")}, {Path: "help/img/new.png", Data: []byte("png")}}},
			{ID: "COV-10", Config: []byte("title: \"Other\"\nchangelog: \"x\"\n")},
		},
	}
	if _, err := st.Replace(t.Context(), string(proj.ID), set); err != nil {
		t.Fatal(err)
	}
	e.Deps.Books = st
	return e, p, Handler(e.Deps, nil)
}

func booksGet(h http.Handler, p jam.Participant, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, asPrincipal(httptest.NewRequest("GET", "/app/user/api/projects/"+path, nil), p, false))
	return rec
}

func TestBooksView(t *testing.T) {
	_, p, h := booksEnv(t)
	v := decodeAs[BooksView](t, booksGet(h, p, "proj/books"))
	want := BooksView{Project: "proj", Commit: "c1",
		Books: []BookEntry{{Folder: "help", Name: "jam", Title: "Jam manual", Label: "help/",
			// book.yml's order; gone/nav.md isn't in the book.
			Nav: []BookNav{{Path: "nav.md", Text: booksNav}, {Path: "more/nav.md", Text: "* [Terms](../glossary.md)\n"}},
			Pages: []BookPageEntry{
				{Path: "glossary.md", Label: "help/terms", Title: "Glossary"},
				{Path: "start/signing-in.md", Label: "help/start/signing-in", Title: "Signing in"},
			}}},
		Requests: []BookRequestEntry{
			{ID: "COV-10", Title: "Other"},
			{ID: "COV-9", Title: "Say more", State: &BookCheck{Ready: true, Conflicts: []string{}, Stale: []BookStale{},
				BlockedBy: []string{}, NotAfter: []string{}, DeadLinks: []string{}},
				Pages: []string{"help/start/signing-in.md"}},
		},
	}
	if !reflect.DeepEqual(v, want) {
		t.Errorf("view =\n%+v\nwant\n%+v", v, want)
	}
}

// removedHelp is a books store where a re-import removed the help book
// between Books and its pages, and whose Files fails: the Books view reads
// pages with Pages, not every file's bytes.
type removedHelp struct{ books.Store }

func (s removedHelp) Pages(ctx context.Context, project, folder string) ([]books.File, error) {
	if folder == "help" {
		return nil, books.ErrNotFound
	}
	return s.Store.Pages(ctx, project, folder)
}

func (removedHelp) Files(context.Context, string, string) ([]books.File, error) {
	return nil, errors.New("Files read every file's bytes")
}

// A book removed while the Books view reads it is left out, not a 500.
func TestBooksViewBookRemoved(t *testing.T) {
	e, p, _ := booksEnv(t)
	e.Deps.Books = removedHelp{e.Deps.Books}
	rec := booksGet(Handler(e.Deps, nil), p, "proj/books")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	v := decodeAs[BooksView](t, rec)
	if len(v.Books) != 0 || len(v.Requests) != 2 {
		t.Errorf("view = %+v; want no books and both requests", v)
	}
}

func TestBooksViewEmpty(t *testing.T) {
	e, p := fixture()
	e.Deps.Books = books.NewMem(anchors.StripMarks)
	rec := booksGet(Handler(e.Deps, nil), p, "proj/books")
	v := decodeAs[BooksView](t, rec)
	if v.Commit != "" || v.Books == nil || len(v.Books) != 0 || v.Requests == nil || len(v.Requests) != 0 {
		t.Errorf("view = %+v, want empty lists", v)
	}
}

func TestBookPage(t *testing.T) {
	_, p, h := booksEnv(t)
	for _, path := range []string{"proj/books/help/pages/start/signing-in.md", "proj/books/help/pages/start/signing-in"} {
		v := decodeAs[BookPage](t, booksGet(h, p, path))
		if v.Book != "help" || v.Path != "start/signing-in.md" || v.Label != "help/start/signing-in" || v.Title != "Signing in" {
			t.Errorf("%s: page = %+v", path, v)
		}
		if v.Text != booksStart || v.AsIs != anchors.StripMarks(booksStart) || strings.Contains(v.AsIs, "mf-ins") {
			t.Errorf("%s: text = %q, asIs = %q", path, v.Text, v.AsIs)
		}
		if len(v.Revisions) != 1 || v.Revisions[0].N != 1 || v.Revisions[0].Commit != "c1" || v.Revisions[0].At.IsZero() {
			t.Errorf("%s: revisions = %+v", path, v.Revisions)
		}
		if len(v.Requests) != 1 || v.Requests[0].ID != "COV-9" || v.Requests[0].Title != "Say more" || !v.Requests[0].State.Ready {
			t.Errorf("%s: requests = %+v, want COV-9 alone", path, v.Requests)
		}
	}
	v := decodeAs[BookPage](t, booksGet(h, p, "proj/books/help/pages/glossary"))
	if v.Requests == nil || len(v.Requests) != 0 || v.Title != "Glossary" {
		t.Errorf("glossary = %+v", v)
	}
	for _, path := range []string{
		"proj/books/help/pages/nowhere",
		"proj/books/help/pages/nav.md", // a nav isn't a page
		"proj/books/architecture/pages/glossary",
	} {
		if rec := booksGet(h, p, path); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", path, rec.Code)
		}
	}
}

func TestBookFileHeaders(t *testing.T) {
	_, p, h := booksEnv(t)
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

func TestBookRequest(t *testing.T) {
	_, p, h := booksEnv(t)
	v := decodeAs[BookRequest](t, booksGet(h, p, "proj/books/requests/COV-9"))
	want := BookRequest{ID: "COV-9", Title: "Say more", Config: booksReqYML,
		Files:     []BookRequestFile{{Path: "help/img/new.png"}, {Path: "help/new.md", Text: "# New\n"}},
		State:     &BookCheck{Ready: true, Conflicts: []string{}, Stale: []BookStale{}, BlockedBy: []string{}, NotAfter: []string{}, DeadLinks: []string{}},
		Lifecycle: "approved", Version: 1, Findings: []BookFinding{}, Moves: []string{}} // writing is off
	if !reflect.DeepEqual(v, want) {
		t.Errorf("request =\n%+v\nwant\n%+v", v, want)
	}
	if v := decodeAs[BookRequest](t, booksGet(h, p, "proj/books/requests/COV-10")); v.State != nil || v.Files == nil {
		t.Errorf("COV-10 = %+v, want no state and an empty list", v)
	}
	if rec := booksGet(h, p, "proj/books/requests/COV-404"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown request = %d, want 404", rec.Code)
	}
}

// A viewer who isn't a member of the project, an unknown project, and
// books turned off are all 404 on every route.
func TestBooksAPINotAMember(t *testing.T) {
	e, p, h := booksEnv(t)
	routes := []string{"/books", "/books/help/pages/glossary", "/books/help/files/img/shot.png", "/books/requests/COV-9"}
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

// A books signal reaches a member's stream as `books`; a project the viewer
// isn't a member of sends nothing.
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
	sseRead(t, lines, &buf, "event: books")
}

// A burst sends one `books` however many imports it holds.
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
	if _, err := units.Create(t.Context(), proj.ID, &jam.UnitRef{Connection: "con_lin", Key: "PROJ-1"}, false); err != nil {
		t.Fatal(err)
	}
	e.Deps.BookRequests = &jam.BookRequests{Store: e.st, Books: e.Deps.Books, Units: units, Talk: e.Intercom}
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

func TestBookRequestWrites(t *testing.T) {
	e, alice, bob, h := booksWriteEnv(t)
	got := decodeAs[BookRequest](t, booksPost(h, bob, "proj/books/requests", `{"unit":"PROJ-1","title":"One","changelog":"Says one"}`))
	if got.ID != "PROJ-1" || got.Lifecycle != "draft" || got.Version != 1 || got.Title != "One" {
		t.Fatalf("create = %+v", got)
	}
	// Each answer has the moves its viewer may make: bob, its author, may
	// edit, propose, and remove his draft; alice, a member and an approver,
	// may too.
	if !reflect.DeepEqual(got.Moves, []string{"edit", "propose", "remove"}) {
		t.Errorf("bob's moves on his draft = %v", got.Moves)
	}
	if m := decodeAs[BookRequest](t, booksGet(h, alice, "proj/books/requests/PROJ-1")).Moves; !reflect.DeepEqual(m, []string{"edit", "propose", "remove"}) {
		t.Errorf("alice's moves on bob's draft = %v", m)
	}
	if m := decodeAs[BookRequest](t, booksGet(h, bob, "proj/books/requests/COV-9")).Moves; !reflect.DeepEqual(m, []string{"edit"}) {
		t.Errorf("bob's moves on an approved request = %v; want edit alone", m)
	}
	if m := decodeAs[BookRequest](t, booksGet(h, alice, "proj/books/requests/COV-9")).Moves; !reflect.DeepEqual(m, []string{"edit", "apply", "remove"}) {
		t.Errorf("alice's moves on an approved request = %v", m)
	}
	booksRefused(t, booksPost(h, bob, "proj/books/requests", `{"unit":"PROJ-1","title":"Again","changelog":"x"}`), http.StatusConflict, "conflict")
	booksRefused(t, booksPost(h, bob, "proj/books/requests", `{"unit":"PROJ-9","title":"None","changelog":"x"}`), http.StatusNotFound, "not_found")

	// Editing is off until editing on marks lands (COV-971): PROJ-1's
	// change is written into the store as an edit wrote it.
	edit := `{"version":1,"ops":[{"op":"change","page":"help/glossary.md","find":"Glossary","text":"Terms"}]}`
	booksRefused(t, booksPost(h, bob, "proj/books/requests/PROJ-1/edit", edit), http.StatusServiceUnavailable, "unavailable")
	proj, _ := e.st.GetProject("proj")
	marked := "---\nid: terms\n---\n```\n# not a heading\n```\n# :mf-del[Glossary]{req=PROJ-1}:mf-ins[Terms]{req=PROJ-1} #\n"
	if _, err := e.Deps.Books.UpdateRequest(t.Context(), string(proj.ID), "PROJ-1", 1, func(re *books.RequestEdit) error {
		re.Pages = []books.File{{Path: "help/glossary.md", Data: []byte(marked)}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if r := booksRefused(t, booksPost(h, bob, "proj/books/requests/PROJ-1/edit", edit), http.StatusConflict, "conflict"); r.Version != 2 {
		t.Errorf("a stale edit's refusal = %+v; want version 2", r)
	}

	if got := decodeAs[BookRequest](t, booksPost(h, bob, "proj/books/requests/PROJ-1/propose", `{}`)); got.Lifecycle != "proposed" || !reflect.DeepEqual(got.Moves, []string{"edit"}) {
		t.Errorf("propose = %+v; want bob left with edit alone", got)
	}
	if m := decodeAs[BookRequest](t, booksGet(h, alice, "proj/books/requests/PROJ-1")).Moves; !reflect.DeepEqual(m, []string{"edit", "approve", "remove"}) {
		t.Errorf("alice's moves on a proposed request = %v", m)
	}
	booksRefused(t, booksPost(h, bob, "proj/books/requests/PROJ-1/approve", `{}`), http.StatusForbidden, "forbidden")
	booksRefused(t, booksPost(h, alice, "proj/books/requests/PROJ-1/approve", `{}`), http.StatusBadRequest, "bad_request")
	if r := booksRefused(t, booksPost(h, alice, "proj/books/requests/PROJ-1/approve", `{"version":1}`), http.StatusConflict, "conflict"); r.Version != 2 {
		t.Errorf("approving a version not read = %+v; want version 2", r)
	}
	if got := decodeAs[BookRequest](t, booksPost(h, alice, "proj/books/requests/PROJ-1/approve", `{"version":2}`)); got.Lifecycle != "approved" {
		t.Errorf("approve = %+v", got)
	}
	booksRefused(t, booksPost(h, bob, "proj/books/requests/PROJ-1/apply", `{}`), http.StatusForbidden, "forbidden")
	if got := decodeAs[BookRequest](t, booksPost(h, alice, "proj/books/requests/PROJ-1/apply", `{}`)); got.Lifecycle != "applied" {
		t.Errorf("apply = %+v", got)
	}
	page := decodeAs[BookPage](t, booksGet(h, alice, "proj/books/help/pages/glossary.md"))
	if !strings.Contains(page.AsIs, "# Terms #") || len(page.Revisions) != 2 {
		t.Errorf("glossary.md = %q, %d revisions; want PROJ-1 applied", page.AsIs, len(page.Revisions))
	}

	// Bob may remove only his own draft; alice, an approver, any open
	// request.
	booksRefused(t, booksPost(h, bob, "proj/books/requests/COV-10/remove", `{}`), http.StatusForbidden, "forbidden")
	if got := decodeAs[BookRequest](t, booksPost(h, alice, "proj/books/requests/COV-10/remove", `{}`)); got.Lifecycle != "removed" {
		t.Errorf("remove = %+v", got)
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
	booksRefused(t, booksPost(h, alice, "proj/books/requests/COV-9/propose", `{}`), http.StatusConflict, "conflict")
	e.Deps.BookRequests = nil
	booksRefused(t, booksPost(Handler(e.Deps, nil), alice, "proj/books/requests/COV-9/propose", `{}`), http.StatusServiceUnavailable, "unavailable")
}
