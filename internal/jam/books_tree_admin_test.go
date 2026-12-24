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
		WithBooksAdmin(sw.Store, sw, set)))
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
	full := BookPut{Name: s("help"), Title: s("Help"), Label: s("help/"), InternalAreas: &[]string{"ops"},
		Nav: &[]books.NavEntry{{Title: "Start", URL: "https://example.com/"}}}
	if code := adminCall(t, "PUT", url, full, &got); code != 200 || got.Title != "Help" {
		t.Fatalf("create: %d %+v", code, got)
	}
	if m, _ := b.Model(t.Context(), mustProjectID(t, store)); m != books.ModelTree {
		t.Fatalf("model %q, want tree", m)
	}
	if code := adminCall(t, "PUT", url, BookPut{Public: &yes}, &got); code != 200 {
		t.Fatalf("public: %d", code)
	}
	if !got.Public || got.Name != "help" || got.Title != "Help" || got.Label != "help/" || len(got.Nav) != 1 || len(got.InternalAreas) != 1 {
		t.Fatalf("a public-only put changed other settings: %+v", got)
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
