package books_test

import (
	"errors"
	"reflect"
	"regexp"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

func TestParseTreeID(t *testing.T) {
	for _, c := range []struct {
		id   string
		want int64
		ok   bool
	}{
		{"n1", 1, true}, {"p10", 36, true}, {"nz", 35, true},
		{"", 0, false}, {"n", 0, false}, {"x1", 0, false}, {"n-1", 0, false}, {"nA", 0, false}, {"n+1", 0, false},
	} {
		got, ok := books.ParseTreeID(c.id)
		if got != c.want || ok != c.ok {
			t.Errorf("ParseTreeID(%q) = %d, %v; want %d, %v", c.id, got, ok, c.want, c.ok)
		}
	}
}

func para(id, text string) *tree.Node {
	return &tree.Node{Type: "paragraph", Attrs: map[string]any{"id": id}, Content: []*tree.Node{{Type: "text", Text: text}}}
}

func TestMaxTreeID(t *testing.T) {
	pages := []tree.Page{{ID: "p1", Doc: &tree.Node{Type: "doc", Content: []*tree.Node{para("n2", "a")}}}}
	if got := books.MaxTreeID(pages, nil); got != 2 {
		t.Fatalf("pages only = %d; want 2", got)
	}
	reqs := []books.TreeRequest{{ID: "COV-1", Edits: []tree.Edit{
		{Op: tree.OpInsert, Page: "p1", Parent: "n3", After: "n4", Content: &tree.Node{Type: "list", Content: []*tree.Node{para("n1z", "x")}}},
		{Op: tree.OpText, Node: "n5", Was: []*tree.Node{{Type: "text", Text: "a"}}, Now: []*tree.Node{{Type: "text", Text: "b"}}},
	}}}
	if got := books.MaxTreeID(pages, reqs); got != 71 {
		t.Fatalf("with an insert's content = %d; want 71", got)
	}
	reqs = []books.TreeRequest{{ID: "COV-1", Edits: []tree.Edit{
		{Op: tree.OpText, Node: "n5", Was: []*tree.Node{{Type: "text", Attrs: map[string]any{"id": "n20"}}}, Now: []*tree.Node{{Type: "text", Attrs: map[string]any{"id": "n21"}}}},
		{Op: tree.OpMove, Node: "n3", Parent: "n22", After: "n23"},
	}}}
	if got := books.MaxTreeID(pages, reqs); got != 75 {
		t.Fatalf("was, now, parent, after = %d; want 75", got)
	}
	if got := books.MaxTreeID([]tree.Page{{ID: "p9"}}, nil); got != 9 {
		t.Fatalf("page id = %d; want 9", got)
	}
}

func treeFixture() ([]books.TreeBook, []tree.Page, []books.File, []books.TreeRequest) {
	bs := []books.TreeBook{
		{Folder: "help", Name: "help", Title: "Help", Label: "help/", Nav: []books.NavEntry{{Page: "p1", Title: "Start", Children: []books.NavEntry{{URL: "https://x"}}}}},
		{Folder: "arch", Name: "arch", Title: "Arch"},
	}
	ps := []tree.Page{
		{ID: "p1", Book: "help", Path: "start.md", Doc: &tree.Node{Type: "doc", Content: []*tree.Node{para("n2", "a")}}},
		{ID: "p3", Book: "arch", Path: "start.md", Doc: &tree.Node{Type: "doc", Content: []*tree.Node{para("n4", "b")}}},
	}
	fs := []books.File{{Path: "help/img/a.png", Data: []byte("x")}}
	rs := []books.TreeRequest{{ID: "COV-1", Unit: "COV-1"}, {ID: "COV-2", Unit: "COV-2"}}
	return bs, ps, fs, rs
}

func TestValidateTree(t *testing.T) {
	if err := books.ValidateTree(treeFixture()); err != nil {
		t.Fatalf("clean fixture: %v", err)
	}
	for name, mut := range map[string]func(bs *[]books.TreeBook, ps *[]tree.Page, fs *[]books.File, rs *[]books.TreeRequest){
		"book folder with /": func(bs *[]books.TreeBook, _ *[]tree.Page, _ *[]books.File, _ *[]books.TreeRequest) {
			(*bs)[0].Folder = "a/b"
		},
		"book with no name": func(bs *[]books.TreeBook, _ *[]tree.Page, _ *[]books.File, _ *[]books.TreeRequest) {
			(*bs)[0].Name = ""
		},
		"label not a prefix": func(bs *[]books.TreeBook, _ *[]tree.Page, _ *[]books.File, _ *[]books.TreeRequest) {
			(*bs)[0].Label = "x"
		},
		"folder twice": func(bs *[]books.TreeBook, _ *[]tree.Page, _ *[]books.File, _ *[]books.TreeRequest) {
			(*bs)[1].Folder = "help"
		},
		"page id twice": func(_ *[]books.TreeBook, ps *[]tree.Page, _ *[]books.File, _ *[]books.TreeRequest) {
			(*ps)[1].ID = "p1"
		},
		"page in no book": func(_ *[]books.TreeBook, ps *[]tree.Page, _ *[]books.File, _ *[]books.TreeRequest) {
			(*ps)[1].Book = "nope"
		},
		"two pages at one path": func(_ *[]books.TreeBook, ps *[]tree.Page, _ *[]books.File, _ *[]books.TreeRequest) {
			(*ps)[1].Book, (*ps)[1].Path = "help", "start.md"
		},
		"node id twice across pages": func(_ *[]books.TreeBook, ps *[]tree.Page, _ *[]books.File, _ *[]books.TreeRequest) {
			(*ps)[1].Doc.Content[0] = para("n2", "b")
		},
		"page id not p": func(_ *[]books.TreeBook, ps *[]tree.Page, _ *[]books.File, _ *[]books.TreeRequest) {
			(*ps)[1].ID = "n3"
		},
		"nav names a page of another book": func(bs *[]books.TreeBook, _ *[]tree.Page, _ *[]books.File, _ *[]books.TreeRequest) {
			(*bs)[1].Nav = []books.NavEntry{{Page: "p1"}}
		},
		"nav names no page": func(bs *[]books.TreeBook, _ *[]tree.Page, _ *[]books.File, _ *[]books.TreeRequest) {
			(*bs)[1].Nav = []books.NavEntry{{Page: "p99"}}
		},
		"two nav entries with one id": func(bs *[]books.TreeBook, _ *[]tree.Page, _ *[]books.File, _ *[]books.TreeRequest) {
			(*bs)[0].Nav = []books.NavEntry{{ID: "n90", Title: "A"}, {ID: "n90", Title: "B"}}
		},
		"file path not folder/path": func(_ *[]books.TreeBook, _ *[]tree.Page, fs *[]books.File, _ *[]books.TreeRequest) {
			(*fs)[0].Path = "img/a.png"
		},
		"file in a folder that isn't a book": func(_ *[]books.TreeBook, _ *[]tree.Page, fs *[]books.File, _ *[]books.TreeRequest) {
			(*fs)[0].Path = "nope/a.png"
		},
		"request id twice": func(_ *[]books.TreeBook, _ *[]tree.Page, _ *[]books.File, rs *[]books.TreeRequest) {
			(*rs)[1].ID = "COV-1"
		},
	} {
		t.Run(name, func(t *testing.T) {
			bs, ps, fs, rs := treeFixture()
			mut(&bs, &ps, &fs, &rs)
			if err := books.ValidateTree(bs, ps, fs, rs); !errors.Is(err, books.ErrInvalid) {
				t.Fatalf("err = %v; want ErrInvalid", err)
			}
		})
	}
	t.Run("two requests on one unit", func(t *testing.T) {
		bs, ps, fs, rs := treeFixture()
		rs[1].Unit = "COV-1"
		if err := books.ValidateTree(bs, ps, fs, rs); !errors.Is(err, books.ErrExists) {
			t.Fatalf("err = %v; want ErrExists", err)
		}
	})
}

func TestFindingsFromProblems(t *testing.T) {
	got := books.FindingsFromProblems([]tree.Problem{{Level: "decision", Code: "stale", Page: "p1", Node: "n4", Request: "COV-1", Message: "m"}})
	want := []books.Finding{{Level: "decision", Code: "stale", Request: "COV-1", Page: "p1", Node: "n4", Message: "m"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v; want %+v", got, want)
	}
	if got := books.FindingsFromProblems(nil); got != nil {
		t.Fatalf("nil problems = %#v; want nil", got)
	}
}

func TestNavHash(t *testing.T) {
	if a, b := books.NavHash(nil), books.NavHash([]books.NavEntry{}); a != b {
		t.Fatalf("nil %s and empty %s differ", a, b)
	}
	x, y := books.NavEntry{Page: "p1"}, books.NavEntry{Page: "p2"}
	h := books.NavHash([]books.NavEntry{x, y})
	if h == books.NavHash([]books.NavEntry{y, x}) {
		t.Fatal("reordering didn't change the hash")
	}
	if !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(h) {
		t.Fatalf("hash %q isn't 16 lowercase hex digits", h)
	}
	// Entry ids are Jam's: giving them changes no nav.
	ided := []books.NavEntry{{ID: "n1", Page: "p1"}, {ID: "n2", Page: "p2", Children: []books.NavEntry{{ID: "n3", Title: "t"}}}}
	plain := []books.NavEntry{{Page: "p1"}, {Page: "p2", Children: []books.NavEntry{{Title: "t"}}}}
	if books.NavHash(ided) != books.NavHash(plain) {
		t.Fatal("entry ids changed the hash")
	}
	if ided[0].ID != "n1" || ided[1].Children[0].ID != "n3" {
		t.Fatalf("NavHash changed its input: %+v", ided)
	}
}

func TestStatusFromState(t *testing.T) {
	got := books.StatusFromState(tree.State{Ready: true, Conflicts: []string{"COV-2"}, Stale: []tree.Problem{{Page: "p1", Node: "n4"}, {Page: "p1", Field: "summary"}},
		DeadLinks: []tree.Problem{{Message: "x.md"}}})
	want := status.Request{Ready: true, Conflicts: []string{"COV-2"},
		Stale:     []status.Stale{{Page: "p1", Node: "n4"}, {Page: "p1", Field: "summary"}},
		BlockedBy: []string{}, NotAfter: []string{}, DeadLinks: []string{"x.md"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v; want %+v", got, want)
	}
	got = books.StatusFromState(tree.State{})
	want = status.Request{Conflicts: []string{}, Stale: []status.Stale{}, BlockedBy: []string{}, NotAfter: []string{}, DeadLinks: []string{}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("empty: got %+v; want %+v", got, want)
	}
}
