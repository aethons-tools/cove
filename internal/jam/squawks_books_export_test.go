package jam

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

type exportFixture struct {
	t     *testing.T
	books *books.Mem
	h     *BooksExport
	pid   string
}

const exportOld = "# Old\n\nGone soon.\n"

// newExportFixture is project app with books help (its copy in acme/app at
// docs/help), guide (its copy in acme/site), and notes (no copy), and
// requests: COV-1 inserts into help/a.md, guide/g.md, and notes/n.md, adds
// help/images/new.png, and removes help/old.md; COV-2 inserts into
// help/a.md elsewhere; COV-3 is proposed; COV-4 isn't ready; COV-5
// has no Check state.
func newExportFixture(t *testing.T) *exportFixture {
	t.Helper()
	files := map[string]string{
		"connections/gh.yml": "kind: connection\nversion: 1\nservice: github\ncred: gh-pat\n",
		"projects/app/project.yml": "kind: project\nversion: 1\nrepos:\n  - {repo: acme/app, connection: gh}\n  - {repo: acme/site, connection: gh}\n" +
			"books:\n  writers: [editor]\n  copies:\n    help: {repo: acme/app, path: docs/help}\n    guide: {repo: acme/site, path: guide}\n",
		"projects/app/roles/editor.yml": "kind: role\nversion: 1\n",
		"projects/app/roles/coder.yml":  "kind: role\nversion: 1\n",
	}
	st := NewMemStore()
	applyPlan(t, st, planOn(t, st, treeOf(t, files)))
	app, _ := st.GetProject("app")
	set := books.Set{
		Commit: c1,
		Books: []books.BookFiles{
			{Book: books.Book{Name: "help", Folder: "help", Config: []byte("name: help\ntitle: Help\n")}, Files: []books.File{
				{Path: "nav.md", Data: []byte("* [A](a.md)\n")},
				{Path: "a.md", Data: []byte("# A\n\n:::mf-ins{req=COV-1}\nFirst.\n:::\n\nMiddle.\n\n:::mf-ins{req=COV-2}\nSecond.\n:::\n")},
				{Path: "old.md", Data: []byte(exportOld)},
				{Path: "images/shot.png", Data: []byte("PNG")},
			}},
			{Book: books.Book{Name: "guide", Folder: "guide", Config: []byte("name: guide\ntitle: Guide\n")}, Files: []books.File{
				{Path: "g.md", Data: []byte("# G\n\n:::mf-ins{req=COV-1}\nGuided.\n:::\n")},
			}},
			{Book: books.Book{Name: "notes", Folder: "notes", Config: []byte("name: notes\ntitle: Notes\n")}, Files: []books.File{
				{Path: "n.md", Data: []byte("# N\n\n:::mf-ins{req=COV-1}\nNoted.\n:::\n")},
			}},
		},
		Requests: []books.Request{
			{ID: "COV-1", Config: []byte("title: One\nchangelog: C\nremoves:\n  help/old.md: " + anchors.RevisionID(exportOld) + "\n"),
				Files: []books.File{{Path: "help/images/new.png", Data: []byte("NEWPNG")}}},
			{ID: "COV-2", Config: []byte("title: Two\nchangelog: C\n")},
			{ID: "COV-3", Config: []byte("title: Three\n")},
			{ID: "COV-4", Config: []byte("title: Four\n")},
			{ID: "COV-5", Config: []byte("title: Five\n")},
		},
	}
	bs := books.NewMem(anchors.StripMarks)
	ctx, pid := context.Background(), string(app.ID)
	if _, err := bs.Replace(ctx, pid, set); err != nil {
		t.Fatal(err)
	}
	ready := status.Request{Ready: true}
	findings := []books.Finding{{Level: "decision", Code: "stale", File: "metafore/requests/COV-4/request.yml", Message: "slot 1 is stale", Request: "COV-4"}}
	if err := bs.SetCheck(ctx, pid, findings, map[string]status.Request{"COV-1": ready, "COV-2": ready, "COV-3": ready, "COV-4": {Stale: []status.Stale{{Page: "help/old.md"}}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := bs.SetRequestState(ctx, pid, "COV-3", books.Proposed); err != nil {
		t.Fatal(err)
	}
	return &exportFixture{t: t, books: bs, h: NewBooksExport(st, bs, nil), pid: pid}
}

func (f *exportFixture) get(role string, q url.Values) *httptest.ResponseRecorder {
	f.t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/squawks/books/export?"+q.Encode(), nil)
	w := httptest.NewRecorder()
	f.h.Handle(w, r, Instance{ActorID: "act_1", Project: "app", Role: role})
	return w
}

func (f *exportFixture) export(request string) BookExport {
	f.t.Helper()
	q := url.Values{"repo": {"acme/app"}}
	if request != "" {
		q.Set("request", request)
	}
	return decodeOK[BookExport](f.t, f.get("editor", q))
}

// apply lands request id in the store, as applying it on merge does.
func (f *exportFixture) apply(id string) {
	f.t.Helper()
	tree, err := (&BookReader{Store: f.books}).tree(context.Background(), f.pid)
	if err != nil {
		f.t.Fatal(err)
	}
	res, err := anchors.ApplyMarks(tree, id)
	if err != nil {
		f.t.Fatal(err)
	}
	var writes []books.Write
	for p, text := range res.Written {
		writes = append(writes, books.Write{Path: p, Data: []byte(text)})
	}
	for _, p := range res.Deleted {
		writes = append(writes, books.Write{Path: p, Remove: true})
	}
	if _, err := f.books.Apply(context.Background(), f.pid, id, writes, c2); err != nil {
		f.t.Fatal(err)
	}
}

func file(path, data string, rev int64) BookExportFile {
	return BookExportFile{Path: path, Data: []byte(data), Hash: books.FileHash([]byte(data)), Revision: rev}
}

// A request's export is the files it changes in the repo's copies, its
// as-is text applied, each at the revision applying it makes, and the
// pages it removes; its changes to books with no copy there are left out.
func TestBooksExportRequest(t *testing.T) {
	f := newExportFixture(t)
	got := f.export("COV-1")
	want := BookExport{Repo: "acme/app", Request: "COV-1", Copies: []BookExportCopy{{
		Book: "help", Path: "docs/help", Header: books.ManifestHeader("app", "help"),
		Files: []BookExportFile{
			file("a.md", "# A\n\nFirst.\n\nMiddle.\n", 2),
			file("images/new.png", "NEWPNG", 1),
		},
		Removed: []string{"old.md"},
	}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("export =\n%+v\nwant\n%+v", got, want)
	}
	// Exporting reads; it changes nothing.
	if rq, _ := f.books.Request(context.Background(), f.pid, "COV-1"); rq.State != books.Approved {
		t.Fatalf("COV-1 is %s after the export", rq.State)
	}
}

// A building request exports too.
func TestBooksExportBuilding(t *testing.T) {
	f := newExportFixture(t)
	if _, err := f.books.SetRequestState(context.Background(), f.pid, "COV-2", books.Building); err != nil {
		t.Fatal(err)
	}
	got := f.export("COV-2")
	if len(got.Copies) != 1 || !reflect.DeepEqual(got.Copies[0].Files, []BookExportFile{file("a.md", "# A\n\nMiddle.\n\nSecond.\n", 2)}) {
		t.Fatalf("export = %+v", got)
	}
}

// After another request that changes the same file lands, re-exporting
// exports from the store's text now, that request applied, at the revision
// after its.
func TestBooksExportRebased(t *testing.T) {
	f := newExportFixture(t)
	f.apply("COV-1")
	got := f.export("COV-2")
	want := []BookExportCopy{{
		Book: "help", Path: "docs/help", Header: books.ManifestHeader("app", "help"),
		Files: []BookExportFile{file("a.md", "# A\n\nFirst.\n\nMiddle.\n\nSecond.\n", 3)},
	}}
	if !reflect.DeepEqual(got.Copies, want) {
		t.Fatalf("copies =\n%+v\nwant\n%+v", got.Copies, want)
	}
}

// A request that changes nothing in the repo's copies exports no copy.
func TestBooksExportNothingInTheRepo(t *testing.T) {
	f := newExportFixture(t)
	f.apply("COV-1")
	q := url.Values{"repo": {"acme/site"}, "request": {"COV-2"}}
	if got := decodeOK[BookExport](t, f.get("editor", q)); len(got.Copies) != 0 {
		t.Fatalf("export = %+v, want no copies", got)
	}
}

// Without a request, each copy in the repo comes whole: book.yml, and every
// file's as-is text or bytes at its latest revision.
func TestBooksExportWhole(t *testing.T) {
	f := newExportFixture(t)
	f.apply("COV-1")
	got := f.export("")
	want := BookExport{Repo: "acme/app", Copies: []BookExportCopy{{
		Book: "help", Path: "docs/help", Header: books.ManifestHeader("app", "help"),
		Files: []BookExportFile{
			file("a.md", "# A\n\nFirst.\n\nMiddle.\n", 2),
			file("book.yml", "name: help\ntitle: Help\n", 1),
			file("images/new.png", "NEWPNG", 1),
			file("images/shot.png", "PNG", 1),
			file("nav.md", "* [A](a.md)\n", 1),
		},
	}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("export =\n%+v\nwant\n%+v", got, want)
	}
}

func TestBooksExportRefusals(t *testing.T) {
	for name, c := range map[string]struct {
		role     string
		q        url.Values
		code     int
		text     string
		findings int
	}{
		"role not a writer":   {"coder", url.Values{"repo": {"acme/app"}}, http.StatusForbidden, "books.writers", 0},
		"no repo":             {"editor", url.Values{}, http.StatusBadRequest, "repo is required", 0},
		"no copy in the repo": {"editor", url.Values{"repo": {"acme/other"}}, http.StatusNotFound, "no book of project app has a copy in acme/other", 0},
		"unknown request":     {"editor", url.Values{"repo": {"acme/app"}, "request": {"COV-9"}}, http.StatusNotFound, "unknown request COV-9", 0},
		"proposed":            {"editor", url.Values{"repo": {"acme/app"}, "request": {"COV-3"}}, http.StatusConflict, "request COV-3 is proposed", 0},
		"not ready":           {"editor", url.Values{"repo": {"acme/app"}, "request": {"COV-4"}}, http.StatusConflict, "request COV-4 isn't ready", 1},
		"no Check state":      {"editor", url.Values{"repo": {"acme/app"}, "request": {"COV-5"}}, http.StatusConflict, "request COV-5 has no Check state", 0},
	} {
		t.Run(name, func(t *testing.T) {
			f := newExportFixture(t)
			w := f.get(c.role, c.q)
			var res booksExportRefusal
			if w.Code != c.code || json.Unmarshal(w.Body.Bytes(), &res) != nil || !strings.Contains(res.Error, c.text) || len(res.Findings) != c.findings {
				t.Fatalf("export = %d %s, want %d with %q and %d findings", w.Code, w.Body, c.code, c.text, c.findings)
			}
		})
	}
}

// Check gave a request ready, but its text now isn't: Apply's refusal is
// the answer.
func TestBooksExportRefusesWhatApplyRefuses(t *testing.T) {
	f := newExportFixture(t)
	f.apply("COV-1")
	// COV-6 is after COV-2, still open, but Check said ready.
	ctx := context.Background()
	if _, err := f.books.CreateRequest(ctx, f.pid, books.Request{ID: "COV-6", Config: []byte("title: Six\nchangelog: C\nafter: [COV-2]\n")}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []books.State{books.Proposed, books.Approved} {
		if _, err := f.books.SetRequestState(ctx, f.pid, "COV-6", s); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.books.SetCheck(ctx, f.pid, nil, map[string]status.Request{"COV-6": {Ready: true}}); err != nil {
		t.Fatal(err)
	}
	w := f.get("editor", url.Values{"repo": {"acme/app"}, "request": {"COV-6"}})
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "still open") {
		t.Fatalf("export = %d %s, want 409 with Apply's refusal", w.Code, w.Body)
	}
}

// A request that removes a page and adds a new file at its path exports the
// new file, not a removal; when its as-is text is the old page's, nothing.
func TestBooksExportReplacedPage(t *testing.T) {
	f := newExportFixture(t)
	ctx := context.Background()
	replace := func(id, text string) {
		t.Helper()
		rq := books.Request{ID: id, Config: []byte("title: " + id + "\nchangelog: C\nremoves:\n  help/old.md: " + anchors.RevisionID(exportOld) + "\n"),
			Files: []books.File{{Path: "help/old.md", Data: []byte(text)}}}
		if _, err := f.books.CreateRequest(ctx, f.pid, rq); err != nil {
			t.Fatal(err)
		}
		for _, s := range []books.State{books.Proposed, books.Approved} {
			if _, err := f.books.SetRequestState(ctx, f.pid, id, s); err != nil {
				t.Fatal(err)
			}
		}
		if err := f.books.SetCheck(ctx, f.pid, nil, map[string]status.Request{id: {Ready: true}}); err != nil {
			t.Fatal(err)
		}
	}
	replace("COV-7", "# Old\n\nNew now.\n")
	want := []BookExportCopy{{
		Book: "help", Path: "docs/help", Header: books.ManifestHeader("app", "help"),
		Files: []BookExportFile{file("old.md", "# Old\n\nNew now.\n", 2)},
	}}
	if got := f.export("COV-7").Copies; !reflect.DeepEqual(got, want) {
		t.Fatalf("COV-7's copies = %+v, want %+v", got, want)
	}
	replace("COV-8", exportOld)
	if got := f.export("COV-8").Copies; len(got) != 0 {
		t.Fatalf("COV-8's copies = %+v, want none", got)
	}
}

func TestBooksExportOnlyGET(t *testing.T) {
	f := newExportFixture(t)
	w := httptest.NewRecorder()
	f.h.Handle(w, httptest.NewRequest(http.MethodPost, "/squawks/books/export", nil), Instance{Project: "app", Role: "editor"})
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST = %d", w.Code)
	}
}

// An item names its spec: its wrk_ id exports the spec, by the spec's id.
func TestBooksExportItem(t *testing.T) {
	f := newExportFixture(t)
	app, _ := f.h.store.GetProject("app")
	units := NewMemUnitStore(nil, nil)
	u, err := units.Create(context.Background(), app.ID, &UnitRef{Connection: "linear", Key: "COV-1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	f.h.Units = units
	if got, want := f.export(string(u.ID)), f.export("COV-1"); got.Request != "COV-1" || !reflect.DeepEqual(got, want) {
		t.Errorf("export of COV-1's wrk_ id =\n%+v\nwant\n%+v", got, want)
	}
}
