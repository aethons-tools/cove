package jam

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/books/tree"
)

// bookFixture is a sqFixture whose project, with its writers set, keeps
// its books in the store: on the block model with a book help, or on marks,
// or with none.
type bookFixture struct {
	*sqFixture
	store *books.Mem
}

const (
	bookNoBooks = iota
	bookMarks
	bookTree
)

func newBookFixture(t *testing.T, kind int) *bookFixture {
	t.Helper()
	f := &bookFixture{sqFixture: newSqFixture(t), store: books.NewMem(anchors.StripMarks)}
	if err := f.sqFixture.store.SetProjectBooks("acme", ProjectBooks{Writers: []string{"impl"}}); err != nil {
		t.Fatal(err)
	}
	ctx, id := context.Background(), string(f.project.ID)
	if kind != bookNoBooks {
		if _, err := f.store.Replace(ctx, id, books.Set{Commit: "c1"}); err != nil {
			t.Fatal(err)
		}
	}
	switch kind {
	case bookTree:
		pg, probs := tree.FromMarkdown("help", "start.md", "# Start\n\nHi.\n", &tree.Counter{}, nil)
		if pg == nil || len(probs) > 0 {
			t.Fatalf("FromMarkdown: %v", probs)
		}
		bk := []books.TreeBook{{Folder: "help", Name: "help", Title: "Help", Label: "help/", Nav: []books.NavEntry{{Page: pg.ID, Title: "Start"}},
			InternalAreas: []string{"ops"}, Public: true}}
		if err := f.store.SwitchToTree(ctx, id, bk, []tree.Page{*pg}, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	locks := &BooksLocks{}
	f.h.SetBooks(&BooksRoutes{
		Read: &BookReader{Store: f.store, Trees: f.store, Log: slog.New(slog.DiscardHandler)},
		Book: &BooksBook{Store: f.sqFixture.store, Trees: f.store, Settings: &BookSettings{Trees: f.store, Locks: locks}},
	})
	return f
}

func (f *bookFixture) post(body string) (int, string) {
	rec := f.do(http.MethodPost, "/squawks/books/book", f.ticket, body)
	return rec.Code, rec.Body.String()
}

func (f *bookFixture) book(t *testing.T, folder string) (books.TreeBook, bool) {
	t.Helper()
	all, err := f.store.TreeBooks(context.Background(), string(f.project.ID))
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range all {
		if b.Folder == folder {
			return b, true
		}
	}
	return books.TreeBook{}, false
}

func TestBooksBookPut(t *testing.T) {
	f := newBookFixture(t, bookTree)
	code, body := f.post(`{"folder":"guide","name":"guide","title":"Guide"}`)
	var got books.TreeBook
	if code != 200 || json.Unmarshal([]byte(body), &got) != nil || got.Title != "Guide" {
		t.Fatalf("a writer's put = %d %s", code, body)
	}
	if code, body := f.post(`{"folder":"guide","label":"x"}`); code != 422 {
		t.Errorf("label x = %d %s, want 422", code, body)
	}
	if code, body := f.post(`{"folder":"other","name":"other"}`); code != 422 {
		t.Errorf("a new book with no title = %d %s, want 422", code, body)
	}
	if rec := f.do(http.MethodGet, "/squawks/books/book", f.ticket, ""); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET = %d, want 405", rec.Code)
	}
	if err := f.sqFixture.store.SetProjectBooks("acme", ProjectBooks{}); err != nil {
		t.Fatal(err)
	}
	if code, body := f.post(`{"folder":"guide","title":"X"}`); code != 403 || !strings.Contains(body, "books.writers") {
		t.Errorf("a role not in books.writers = %d %s, want 403 naming books.writers", code, body)
	}

	m := newBookFixture(t, bookMarks)
	if code, body := m.post(`{"folder":"guide","name":"g","title":"G"}`); code != 409 || !strings.Contains(body, errNotTreeText) {
		t.Errorf("a marks project = %d %s, want 409 errNotTreeText", code, body)
	}
	n := newBookFixture(t, bookNoBooks)
	if code, body := n.post(`{"folder":"guide","name":"g","title":"G"}`); code != 409 || !strings.Contains(body, "jam books put-book") {
		t.Errorf("no books = %d %s, want 409 naming jam books put-book", code, body)
	}
	if _, err := n.store.Model(context.Background(), string(n.project.ID)); err == nil {
		t.Errorf("after a refused put on a project with no books, Model is set")
	}
}

func TestBooksBookKeepsWhatItLeavesOut(t *testing.T) {
	f := newBookFixture(t, bookTree)
	before, _ := f.book(t, "help")
	if code, body := f.post(`{"folder":"help","title":"Help!"}`); code != 200 {
		t.Fatalf("put = %d %s", code, body)
	}
	after, _ := f.book(t, "help")
	if after.Title != "Help!" || after.Label != before.Label || len(after.Nav) != len(before.Nav) || len(after.InternalAreas) != 1 || !after.Public || after.Name != before.Name {
		t.Fatalf("book after = %+v, before %+v: only the title should change", after, before)
	}
}

func TestBooksBookPublicAndAreasAreOperators(t *testing.T) {
	f := newBookFixture(t, bookTree)
	for _, body := range []string{
		`{"folder":"guide","name":"guide","title":"Guide","public":true}`,
		`{"folder":"help","public":false}`,
		`{"folder":"help","public":true}`,
		`{"folder":"help","internalAreas":[]}`,
		`{"folder":"help","Public":false}`,
		`{"folder":"help","INTERNALAREAS":[]}`,
		`{"folder":"help","internalareas":[]}`,
	} {
		if code, out := f.post(body); code != 403 || !strings.Contains(out, "jam books put-book") {
			t.Errorf("%s = %d %s, want 403 naming jam books put-book", body, code, out)
		}
	}
	if _, ok := f.book(t, "guide"); ok {
		t.Error("a refused put stored a book")
	}
	if help, _ := f.book(t, "help"); !help.Public || len(help.InternalAreas) != 1 {
		t.Errorf("help = %+v, want public with its internal areas", help)
	}
}

func TestBooksBookNavIDs(t *testing.T) {
	f := newBookFixture(t, bookTree)
	help, _ := f.book(t, "help")
	start := help.Nav[0].Page
	body := `{"folder":"help","nav":[{"page":"` + start + `"},{"id":"n77","title":"Usage","children":[{"url":"https://x.test","title":"X"}]}]}`
	if code, out := f.post(body); code != 200 {
		t.Fatalf("put = %d %s", code, out)
	}
	got, _ := f.book(t, "help")
	if len(got.Nav) != 2 || got.Nav[1].ID != "n77" || len(got.Nav[1].Children) != 1 {
		t.Fatalf("nav = %+v; want the given id kept", got.Nav)
	}
	a, c := got.Nav[0].ID, got.Nav[1].Children[0].ID
	if !regexp.MustCompile(`^`+tree.IDPattern+`$`).MatchString(a) || !regexp.MustCompile(`^`+tree.IDPattern+`$`).MatchString(c) || a == c || a == "n77" || c == "n77" {
		t.Fatalf("nav = %+v; want fresh, distinct ids for the entries with none", got.Nav)
	}
	// A fresh id comes from the project's counter: no node or page uses it.
	pg, err := f.store.TreePage(context.Background(), string(f.project.ID), start)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{a, c} {
		if pg.ID == "p"+id[1:] || slices.Contains(nodeIDs(pg.Doc), id) {
			t.Errorf("nav id %s is already the page's or a node's", id)
		}
	}

	// A put keeping the ids keeps them; one giving two entries one id is refused.
	if code, out := f.post(`{"folder":"help","title":"Help!"}`); code != 200 {
		t.Fatalf("put = %d %s", code, out)
	}
	if again, _ := f.book(t, "help"); again.Nav[0].ID != a {
		t.Errorf("nav after a title put = %+v; want the ids kept", again.Nav)
	}
	dup := `{"folder":"help","nav":[{"id":"n77","page":"` + start + `"},{"id":"n77","title":"Usage"}]}`
	if code, out := f.post(dup); code != 422 || !strings.Contains(out, "n77") {
		t.Errorf("two entries with one id = %d %s, want 422 naming n77", code, out)
	}
	if code, out := f.post(`{"folder":"help","nav":[{"id":"x1","title":"Usage"}]}`); code != 422 {
		t.Errorf("an entry id that isn't an id = %d %s, want 422", code, out)
	}
	if after, _ := f.book(t, "help"); after.Nav[0].ID != a || len(after.Nav) != 2 {
		t.Errorf("a refused put changed the nav: %+v", after.Nav)
	}
}

// nodeIDs is the ids of n and every node under it.
func nodeIDs(n *tree.Node) []string {
	if n == nil {
		return nil
	}
	var out []string
	if id := n.ID(); id != "" {
		out = append(out, id)
	}
	for _, c := range n.Content {
		out = append(out, nodeIDs(c)...)
	}
	return out
}
