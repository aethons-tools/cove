package jam

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
)

func booksAdminServer(t *testing.T, sw *BooksSwitch, set *BookSettings) *httptest.Server {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ts := httptest.NewServer(NewAdminHandler(sw.Store, nil, nil, LoopbackAuthenticator{}, func(string) bool { return false }, nil, log, nil,
		WithBooksAdmin(sw.Store, sw, set, nil)))
	t.Cleanup(ts.Close)
	return ts
}

func adminCall(t *testing.T, method, url string, body any, out any) int {
	t.Helper()
	buf, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, url, bytes.NewReader(buf))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if out != nil && resp.StatusCode < 500 {
		if err := json.Unmarshal(data, out); err != nil && resp.StatusCode < 300 {
			t.Fatalf("%s %s: body %q: %v", method, url, data, err)
		}
	}
	return resp.StatusCode
}

func TestAdminBooksSwitch(t *testing.T) {
	f := newSwitchFixture(t, switchReq)
	ts := booksAdminServer(t, f.sw, &BookSettings{Trees: f.books, Locks: f.locks})
	url := ts.URL + "/admin/books/acme/switch"
	var rep TreeSwitchReport
	if code := adminCall(t, "POST", url, map[string]bool{"apply": false}, &rep); code != 200 || rep.Switched || rep.Pages != 1 {
		t.Fatalf("dry run: %d %+v", code, rep)
	}
	if code := adminCall(t, "POST", url, map[string]bool{"apply": true}, &rep); code != 200 || !rep.Switched {
		t.Fatalf("apply: %d %+v", code, rep)
	}
	if code := adminCall(t, "POST", url, map[string]bool{"apply": true}, nil); code != 409 {
		t.Fatalf("again: %d, want 409", code)
	}
	if code := adminCall(t, "POST", ts.URL+"/admin/books/ghost/switch", map[string]bool{"apply": true}, nil); code != 404 {
		t.Fatalf("unknown project: %d, want 404", code)
	}
}

func TestAdminBooksSwitchProblems(t *testing.T) {
	f := newSwitchFixture(t, "title: [unclosed\n")
	ts := booksAdminServer(t, f.sw, &BookSettings{Trees: f.books, Locks: f.locks})
	var rep TreeSwitchReport
	if code := adminCall(t, "POST", ts.URL+"/admin/books/acme/switch", map[string]bool{"apply": true}, &rep); code != 409 {
		t.Fatalf("code %d, want 409", code)
	}
	found := false
	for _, p := range rep.Problems {
		found = found || p.Code == "bad-request"
	}
	if !found || rep.Switched {
		t.Fatalf("report %+v lists no bad-request", rep)
	}
}

func TestAdminPutBook(t *testing.T) {
	store := NewMemStore()
	if err := store.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	b := books.NewMem(anchors.StripMarks)
	locks := &BooksLocks{}
	sw := &BooksSwitch{Store: store, Books: b, Trees: b, Locks: locks}
	ts := booksAdminServer(t, sw, &BookSettings{Trees: b, Locks: locks})
	url := ts.URL + "/admin/books/acme/books/help"
	s := func(v string) *string { return &v }
	yes := true

	// A refused put on a project with no books leaves it with none.
	for _, bad := range []BookPut{{Name: s("help")}, {Name: s("help"), Title: s("Help"), Label: s("help")}} {
		if code := adminCall(t, "PUT", url, bad, nil); code != 422 {
			t.Fatalf("bad first put %+v: %d, want 422", bad, code)
		}
		if _, err := b.Model(t.Context(), mustProjectID(t, store)); !errors.Is(err, books.ErrNotFound) {
			t.Fatalf("after a refused put, Model err = %v, want ErrNotFound", err)
		}
	}

	var got books.TreeBook
	full := BookPut{Name: s("help"), Title: s("Help"), Label: s("help/"),
		Nav: &[]books.NavEntry{{Title: "Start", URL: "https://example.com/"}}}
	if code := adminCall(t, "PUT", url, full, &got); code != 200 || got.Title != "Help" {
		t.Fatalf("create: %d %+v", code, got)
	}
	if m, _ := b.Model(t.Context(), mustProjectID(t, store)); m != books.ModelTree {
		t.Fatalf("model %q, want tree", m)
	}
	if len(got.Nav) != 1 || got.Nav[0].ID == "" {
		t.Fatalf("a new book's nav = %+v; want its entry given an id", got.Nav)
	}
	navID := got.Nav[0].ID
	dup := BookPut{Nav: &[]books.NavEntry{{ID: navID, Title: "A"}, {ID: navID, Title: "B"}}}
	if code := adminCall(t, "PUT", url, dup, nil); code != 422 {
		t.Fatalf("two nav entries with one id: %d, want 422", code)
	}
	if code := adminCall(t, "PUT", url, BookPut{Nav: &[]books.NavEntry{{ID: "n500", Title: "A"}}}, nil); code != 422 {
		t.Fatalf("an id Jam didn't give: %d, want 422", code)
	}
	if code := adminCall(t, "PUT", url, BookPut{Public: &yes}, &got); code != 200 {
		t.Fatalf("public: %d", code)
	}
	if !got.Public || got.Name != "help" || got.Title != "Help" || got.Label != "help/" || len(got.Nav) != 1 || got.Nav[0].ID != navID {
		t.Fatalf("a public-only put changed other settings: %+v", got)
	}
	for _, body := range []map[string]any{{"internalAreas": []string{"ops"}}, {"INTERNALAREAS": []string{}}} {
		if code := adminCall(t, "PUT", url, body, nil); code != 400 {
			t.Errorf("%v = %d, want 400: internalAreas is gone", body, code)
		}
	}
	if code := adminCall(t, "PUT", ts.URL+"/admin/books/acme/books/new", BookPut{Name: s("new")}, nil); code != 422 {
		t.Fatalf("new book with no title: %d, want 422", code)
	}
	if code := adminCall(t, "PUT", url, BookPut{Label: s("x")}, nil); code != 422 {
		t.Fatalf("label x: %d, want 422", code)
	}

	f := newSwitchFixture(t, switchReq) // a project imported on marks
	ts2 := booksAdminServer(t, f.sw, &BookSettings{Trees: f.books, Locks: f.locks})
	req, _ := http.NewRequest("PUT", ts2.URL+"/admin/books/acme/books/help", strings.NewReader(`{"public":true}`))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 409 || !strings.Contains(string(data), errNotTreeText) {
		t.Fatalf("marks project: %d %q, want 409 %q", resp.StatusCode, data, errNotTreeText)
	}
}

func mustProjectID(t *testing.T, store Store) string {
	t.Helper()
	p, ok := store.GetProject("acme")
	if !ok {
		t.Fatal("no project acme")
	}
	return string(p.ID)
}

// reposStore is a Store whose projects have repos.
type reposStore struct {
	Store
	repos []ProjectRepo
}

func (s reposStore) GetProject(name string) (Project, bool) {
	p, ok := s.Store.GetProject(name)
	p.Repos = s.repos
	return p, ok
}

// publishAdmin is an admin server over the tree fixture, with help public, and its publisher's fake releases.
func publishAdmin(t *testing.T, auth OperatorAuthenticator) (*httptest.Server, *fakeReleases) {
	t.Helper()
	f := newTreeFixture(t)
	bk := f.treeBook()
	bk.Public = true
	if err := f.books.PutBook(t.Context(), string(f.project.ID), bk); err != nil {
		t.Fatal(err)
	}
	if err := f.books.PutBook(t.Context(), string(f.project.ID), books.TreeBook{Folder: "architecture", Name: "architecture", Title: "Architecture", Label: "arch/"}); err != nil {
		t.Fatal(err)
	}
	st := reposStore{Store: f.store, repos: []ProjectRepo{{Repo: "acme/docs", Connection: "c-read", Publish: "c-pub"}}}
	rel := &fakeReleases{}
	pub := &ManualPublisher{Store: st, Trees: f.books, Branch: rel}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ts := httptest.NewServer(NewAdminHandler(st, nil, nil, auth, func(string) bool { return false }, nil, log, nil,
		WithBooksAdmin(st, &BooksSwitch{Store: st, Books: f.books, Trees: f.books}, &BookSettings{Trees: f.books}, pub)))
	t.Cleanup(ts.Close)
	return ts, rel
}

func TestAdminPublishBook(t *testing.T) {
	ts, rel := publishAdmin(t, LoopbackAuthenticator{})
	var out struct {
		Asset string `json:"asset"`
		Pages int    `json:"pages"`
	}
	if code := adminCall(t, "POST", ts.URL+"/admin/books/acme/books/help/publish", struct{}{}, &out); code != 200 || out.Asset != "acme/docs books-export help.json" || out.Pages != 1 {
		t.Fatalf("publish: %d %+v", code, out)
	}
	if calls := rel.puts(); len(calls) != 1 || calls[0].Name != "help.json" {
		t.Fatalf("puts = %+v", calls)
	}
	if code := adminCall(t, "POST", ts.URL+"/admin/books/acme/books/architecture/publish", struct{}{}, nil); code != 409 {
		t.Errorf("a book that isn't public: %d, want 409", code)
	}
	if code := adminCall(t, "POST", ts.URL+"/admin/books/acme/books/nope/publish", struct{}{}, nil); code != 404 {
		t.Errorf("unknown book: %d, want 404", code)
	}
	if code := adminCall(t, "POST", ts.URL+"/admin/books/ghost/books/help/publish", struct{}{}, nil); code != 404 {
		t.Errorf("unknown project: %d, want 404", code)
	}
	rel.err = &GitHubError{Status: 403, Message: "Resource not accessible by personal access token"}
	req, _ := http.NewRequest("POST", ts.URL+"/admin/books/acme/books/help/publish", strings.NewReader("{}"))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 502 || !strings.Contains(string(body), "403") || !strings.Contains(string(body), "Resource not accessible") {
		t.Errorf("GitHub's 403: %d %q, want 502 with its message", resp.StatusCode, body)
	}

	denied, _ := publishAdmin(t, denyAll{})
	if code := adminCall(t, "POST", denied.URL+"/admin/books/acme/books/help/publish", struct{}{}, nil); code != 401 && code != 403 { // the admin gate answers 403
		t.Errorf("no operator credentials: %d, want 401", code)
	}
}

func TestAdminBookExport(t *testing.T) {
	ts, rel := publishAdmin(t, LoopbackAuthenticator{})
	var exp PublicBookExport
	if code := adminCall(t, "GET", ts.URL+"/admin/books/acme/books/architecture/export", nil, &exp); code != 200 || exp.Book.Folder != "architecture" || exp.Pages == nil {
		t.Fatalf("export: %d %+v", code, exp)
	}
	if code := adminCall(t, "GET", ts.URL+"/admin/books/acme/books/help/export", nil, &exp); code != 200 || len(exp.Pages) != 1 {
		t.Fatalf("export of help: %d %+v", code, exp)
	}
	if code := adminCall(t, "GET", ts.URL+"/admin/books/acme/books/nope/export", nil, nil); code != 404 {
		t.Errorf("unknown book: %d, want 404", code)
	}
	if n := len(rel.puts()); n != 0 {
		t.Errorf("an export put %d assets", n)
	}
	denied, _ := publishAdmin(t, denyAll{})
	if code := adminCall(t, "GET", denied.URL+"/admin/books/acme/books/help/export", nil, nil); code != 401 && code != 403 { // the admin gate answers 403
		t.Errorf("no operator credentials: %d, want 401", code)
	}
}
