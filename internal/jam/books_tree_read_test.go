package jam

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/books/tree"
)

// treeGet serves GET /squawks/books{rest} through reader.
func treeGet(t *testing.T, reader *BookReader, project, rest string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	route, _, _ := strings.Cut(rest, "?")
	if !reader.ServeRead(rec, httptest.NewRequest(http.MethodGet, "/squawks/books"+rest, nil), project, route) {
		t.Fatalf("GET %s isn't a reading route", rest)
	}
	return rec
}

func treeReader(f *reqFixture) *BookReader {
	return &BookReader{Store: f.books, Trees: f.books, Units: f.units, Log: slog.New(slog.DiscardHandler)}
}

// reword is a request A, on unit ACME-7, rewording start's last paragraph.
func (f *reqFixture) rewordRequest(id string, extra ...tree.Edit) books.TreeRequest {
	f.t.Helper()
	start := f.treePage("start.md")
	pages := tree.Pages{start.ID: &start}
	goal, _ := tree.Apply(pages, nil)
	doc := goal[start.ID].Doc
	doc.Content[len(doc.Content)-1].Content = []*tree.Node{tree.Text("Sign in with your key first.")}
	edits := append(tree.Diff(pages, goal), extra...)
	q, err := f.books.CreateTreeRequest(context.Background(), string(f.project.ID), books.TreeRequest{
		ID: id, Unit: string(f.unit.ID), Title: "Reword", Changelog: "Rewords sign-in", Edits: edits, Base: 1,
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return q
}

func TestTreeBookPages(t *testing.T) {
	f := newTreeFixture(t)
	start := f.treePage("start.md")
	got := decodeOK[BookPagesView](t, treeGet(t, treeReader(f), string(f.project.ID), "/pages"))
	want := BookPagesView{Books: []BookPagesBook{{Name: "help", Folder: "help", Pages: []BookPageRef{
		{ID: start.ID, Title: "Start"},
	}}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("book_pages = %+v; want %+v", got, want)
	}
	if !strings.HasPrefix(start.ID, "p") {
		t.Errorf("page id = %q", start.ID)
	}
	if rec := treeGet(t, treeReader(f), string(f.project.ID), "/pages?book=nope"); rec.Code != http.StatusNotFound {
		t.Errorf("an unknown book = %d; want 404", rec.Code)
	}
}

// book_pages lists a book's pages in its nav's order, headings' children
// included, then the pages no nav entry lists, by title.
func TestTreeBookPagesNavOrder(t *testing.T) {
	store := books.NewMem(anchors.StripMarks)
	set := books.Set{Commit: c1, Books: []books.BookFiles{{Book: books.Book{Name: "help", Folder: "help", Config: []byte("name: help\n")}, Files: []books.File{{Path: "x.md", Data: []byte("# X\n")}}}}}
	if _, err := store.Replace(context.Background(), "prj_x", set); err != nil {
		t.Fatal(err)
	}
	ctr := &tree.Counter{}
	var pages []tree.Page
	for _, title := range []string{"Zed", "Alpha", "Beta", "Aardvark"} {
		pg, _ := tree.FromMarkdown("help", strings.ToLower(title)+".md", "# "+title+"\n", ctr, nil)
		pages = append(pages, *pg)
	}
	zed, alpha, beta, aardvark := pages[0], pages[1], pages[2], pages[3]
	nav := []books.NavEntry{{Title: "Guides", Children: []books.NavEntry{{Page: alpha.ID}}}, {Page: zed.ID}, {Page: alpha.ID}}
	bk := []books.TreeBook{{Folder: "help", Name: "help", Title: "Help", Nav: nav}}
	if err := store.SwitchToTree(context.Background(), "prj_x", bk, pages, nil, nil); err != nil {
		t.Fatal(err)
	}
	r := &BookReader{Store: store, Trees: store, Log: slog.New(slog.DiscardHandler)}
	got := decodeOK[BookPagesView](t, treeGet(t, r, "prj_x", "/pages?book=help"))
	want := BookPagesView{Books: []BookPagesBook{{Name: "help", Folder: "help", Pages: []BookPageRef{
		{ID: alpha.ID, Title: "Alpha"}, {ID: zed.ID, Title: "Zed"}, {ID: aardvark.ID, Title: "Aardvark"}, {ID: beta.ID, Title: "Beta"},
	}}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("book_pages = %+v; want %+v", got, want)
	}
}

func TestTreeBookRead(t *testing.T) {
	f := newTreeFixture(t)
	r, project := treeReader(f), string(f.project.ID)
	start := f.treePage("start.md")
	h, hello, sign := f.nodeOf("start.md", "Start"), f.nodeOf("start.md", "Hello."), f.nodeOf("start.md", "Sign in first.")

	got := decodeOK[TreePageText](t, treeGet(t, r, project, "/pages/"+start.ID))
	if got.Text != "# Start\n\nHello.\n\nSign in first.\n" || got.ID != start.ID || got.Title != "Start" {
		t.Errorf("as is = %+v", got)
	}
	withIDs := "# Start {#" + h + "}\n\nHello. {#" + hello + "}\n\nSign in first. {#" + sign + "}\n"
	if got := decodeOK[TreePageText](t, treeGet(t, r, project, "/pages/"+start.ID+"?ids=1")); got.Text != withIDs {
		t.Errorf("ids = %q; want %q", got.Text, withIDs)
	}
	// A page is named by its id only: its old path finds nothing.
	if rec := treeGet(t, r, project, "/pages/help/start.md"); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "give its page id") {
		t.Errorf("by path = %d %s; want 404 asking for its id", rec.Code, rec.Body)
	}

	f.rewordRequest("A")
	for _, req := range []string{"A", "ACME-7"} {
		got := decodeOK[TreePageText](t, treeGet(t, r, project, "/pages/"+start.ID+"?requests="+req))
		if !reflect.DeepEqual(got.Applied, []string{"A"}) {
			t.Errorf("requests=%s: applied %v; want [A]", req, got.Applied)
		}
		if got.Text == "# Start\n\nHello.\n\nSign in first.\n" || !strings.Contains(got.Text, "with your key") {
			t.Errorf("requests=%s: text carries no change marks: %q", req, got.Text)
		}
	}
	if got := decodeOK[TreePageText](t, treeGet(t, r, project, "/pages/"+start.ID+"?requests=all")); !reflect.DeepEqual(got.Applied, []string{"A"}) {
		t.Errorf("all: applied %v", got.Applied)
	}
	rec := treeGet(t, r, project, "/pages/"+start.ID+"?requests=NOPE")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "unknown request NOPE") {
		t.Errorf("unknown request = %d %s", rec.Code, rec.Body)
	}
	if rec := treeGet(t, r, project, "/pages/p999"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown page = %d", rec.Code)
	}
}

func TestTreeBookReadListAndTable(t *testing.T) {
	store := books.NewMem(anchors.StripMarks)
	set := books.Set{Commit: c1, Books: []books.BookFiles{{Book: books.Book{Name: "help", Folder: "help", Config: []byte("name: help\n")}, Files: []books.File{{Path: "x.md", Data: []byte("# X\n")}}}}}
	if _, err := store.Replace(context.Background(), "prj_x", set); err != nil {
		t.Fatal(err)
	}
	ctr := &tree.Counter{}
	pg, probs := tree.FromMarkdown("help", "lists.md", "# Lists\n\n* Item.\n\n| A | B |\n| - | - |\n| one | two |\n", ctr, nil)
	if pg == nil || len(probs) > 0 {
		t.Fatalf("FromMarkdown: %v", probs)
	}
	pg.Label = "help/lists"
	bk := []books.TreeBook{{Folder: "help", Name: "help", Title: "Help"}}
	if err := store.SwitchToTree(context.Background(), "prj_x", bk, []tree.Page{*pg}, nil, nil); err != nil {
		t.Fatal(err)
	}
	r := &BookReader{Store: store, Trees: store, Log: slog.New(slog.DiscardHandler)}
	got := decodeOK[TreePageText](t, treeGet(t, r, "prj_x", "/pages/"+pg.ID+"?ids=1"))
	tag := `\{#n[0-9a-z]+\}`
	for name, re := range map[string]string{
		"list item tag leads":   `(?m)^\* ` + tag + ` Item\. ` + tag + `$`,
		"list comment":          `(?m)^<!-- ` + tag + ` -->\n\* `,
		"table comment":         `(?m)^<!-- ` + tag + ` -->\n\|`,
		"row tag in first cell": `(?m)^\| ` + tag + ` one `,
	} {
		if !regexp.MustCompile(re).MatchString(got.Text) {
			t.Errorf("%s: no match for %s in\n%s", name, re, got.Text)
		}
	}
}

func TestTreeRequestRead(t *testing.T) {
	f := newTreeFixture(t)
	start := f.treePage("start.md")
	f.rewordRequest("A", tree.Edit{Op: tree.OpAddFile, Book: "help", Path: "a.png", Data: "AAAA"})
	got := decodeOK[TreeRequestRead](t, treeGet(t, treeReader(f), string(f.project.ID), "/requests/A"))
	if got.ID != "A" || got.Title != "Reword" || got.Lifecycle != books.Draft || got.Version != 1 || got.Base != 1 {
		t.Errorf("request = %+v", got)
	}
	if len(got.Changes) != 1 || got.Changes[0].Kind != "changed" || got.Changes[0].Page != start.ID {
		t.Errorf("changes = %+v; want one changed line on start", got.Changes)
	}
	if !reflect.DeepEqual(got.Pages, []BookPageRef{{ID: start.ID, Title: "Start"}}) {
		t.Errorf("pages = %v", got.Pages)
	}
	var sawFile bool
	for _, e := range got.Edits {
		if e.Op == tree.OpAddFile {
			sawFile = true
			if e.Data != "" {
				t.Errorf("add-file Data = %q; want left out", e.Data)
			}
		}
	}
	if !sawFile {
		t.Errorf("edits = %+v; want the add-file", got.Edits)
	}
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(treeGet(t, treeReader(f), string(f.project.ID), "/requests/A").Body.Bytes(), &raw)
	for _, k := range []string{"after", "findings", "changes", "pages", "edits", "state"} {
		if string(raw[k]) == "" {
			t.Errorf("%s missing", k)
		}
	}
	if rec := treeGet(t, treeReader(f), string(f.project.ID), "/requests/NOPE"); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "unknown request NOPE") {
		t.Errorf("unknown = %d %s", rec.Code, rec.Body)
	}
}

func TestTreeSpecRead(t *testing.T) {
	f := newTreeFixture(t)
	get := func(item string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		if !f.w.Serve(rec, httptest.NewRequest(http.MethodGet, "/squawks/books/specs/"+item, nil), f.ticket, f.project, "/specs/"+item) {
			t.Fatal("Serve didn't take the spec route")
		}
		return rec
	}
	if rec := get("ACME-7"); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "has no spec: its first spec_edit makes one") {
		t.Errorf("no spec = %d %s", rec.Code, rec.Body)
	}
	f.rewordRequest("A")
	got := decodeOK[TreeRequestRead](t, get("ACME-7"))
	if got.ID != "A" || len(got.Changes) != 1 {
		t.Errorf("spec = %+v", got)
	}
}
