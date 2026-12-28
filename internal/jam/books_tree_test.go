package jam

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
)

// snapPage is a "help" page at path made from src, with ids from ctr.
func snapPage(t *testing.T, ctr *tree.Counter, path, src string) *tree.Page {
	t.Helper()
	pg, probs := tree.FromMarkdown("help", path, src, ctr, nil)
	if pg == nil || len(probs) > 0 {
		t.Fatalf("FromMarkdown %s: %v", path, probs)
	}
	pg.ID = ctr.Next()
	pg.Label = "help/" + strings.TrimSuffix(path, ".md")
	return pg
}

// snapOf is a snapshot of pages and open requests in one book "help" titled Help.
func snapOf(nav []books.NavEntry, pages []*tree.Page, reqs ...books.TreeRequest) TreeSnap {
	s := TreeSnap{
		Books:    []books.TreeBook{{Folder: "help", Name: "help", Title: "Help", Nav: nav}},
		AsIs:     tree.Pages{},
		Requests: map[string]books.TreeRequest{},
	}
	for _, p := range pages {
		s.AsIs[p.ID] = p
	}
	for _, q := range reqs {
		if q.State == "" {
			q.State = books.Draft
		}
		s.Requests[q.ID] = q
	}
	return s
}

func para(text string) *tree.Node {
	return tree.NewNode(tree.TypeParagraph, map[string]any{"id": "n900"}, tree.Text(text))
}

func TestTreeSnapOrder(t *testing.T) {
	s := snapOf(nil, nil,
		books.TreeRequest{ID: "A", After: []string{"B", "D"}},
		books.TreeRequest{ID: "B", After: []string{"C"}},
		books.TreeRequest{ID: "C"},
	)
	if got, want := s.Order([]string{"A"}), []string{"C", "B", "A"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Order([A]) = %v, want %v", got, want)
	}
	if got, want := s.Order([]string{"A", "C"}), []string{"C", "B", "A"}; !reflect.DeepEqual(got, want) {
		t.Errorf("each once: Order([A C]) = %v, want %v", got, want)
	}
	if got, want := s.AllOpen(), []string{"C", "B", "A"}; !reflect.DeepEqual(got, want) {
		t.Errorf("AllOpen = %v, want %v", got, want)
	}
	cyc := snapOf(nil, nil,
		books.TreeRequest{ID: "A", After: []string{"B"}},
		books.TreeRequest{ID: "B", After: []string{"A"}},
	)
	if got, want := cyc.Order([]string{"A"}), []string{"B", "A"}; !reflect.DeepEqual(got, want) {
		t.Errorf("cycle: Order([A]) = %v, want %v", got, want)
	}
}

func TestTreeSnapGoal(t *testing.T) {
	ctr := &tree.Counter{}
	start := snapPage(t, ctr, "start.md", "# Start\n\nHello.\n")
	first := start.Doc.Content[len(start.Doc.Content)-1].ID()
	ins := tree.Edit{Op: tree.OpInsert, Page: start.ID, After: first, Content: para("Fresh words.")}
	// A's edit is the diff from B's result to the same page with the paragraph reworded.
	withB, _ := tree.Apply(tree.Pages{start.ID: start}, []tree.Edit{ins})
	worded, _ := tree.Apply(withB, nil)
	last := worded[start.ID].Doc.Content
	last[len(last)-1].Content = []*tree.Node{tree.Text("Better words.")}
	reword := tree.Diff(withB, worded)
	if len(reword) != 1 {
		t.Fatalf("Diff = %+v", reword)
	}
	s := snapOf(nil, []*tree.Page{start},
		books.TreeRequest{ID: "B", Edits: []tree.Edit{ins}},
		books.TreeRequest{ID: "A", After: []string{"B"}, Edits: reword},
	)
	base, probs := s.Base("A")
	if len(probs) > 0 {
		t.Fatalf("Base problems: %v", probs)
	}
	if got := tree.PlainText(base[start.ID].Doc.Content[len(base[start.ID].Doc.Content)-1]); got != "Fresh words." {
		t.Errorf("Base(A) last block = %q, want B's paragraph", got)
	}
	b2, goal, probs := s.Goal("A")
	if len(probs) > 0 {
		t.Fatalf("Goal problems: %v", probs)
	}
	if !reflect.DeepEqual(b2, base) {
		t.Errorf("Goal's base differs from Base")
	}
	if got := tree.PlainText(goal[start.ID].Doc.Content[len(goal[start.ID].Doc.Content)-1]); got != "Better words." {
		t.Errorf("Goal(A) last block = %q, want A's words", got)
	}
	if tree.PlainText(s.AsIs[start.ID].Doc.Content[len(s.AsIs[start.ID].Doc.Content)-1]) == "Fresh words." {
		t.Error("AsIs was changed")
	}
	ch := s.Changes("A")
	if len(ch) != 1 || ch[0].Kind != tree.ChangeKindChanged || ch[0].Node != "n900" {
		t.Errorf("Changes(A) = %+v, want one changed line on n900", ch)
	}
	if s.Changes("nope") != nil {
		t.Error("Changes of an unknown id is not nil")
	}
}

func TestTreeSnapFindPage(t *testing.T) {
	ctr := &tree.Counter{}
	start := snapPage(t, ctr, "start.md", "# Start\n\nHello.\n")
	s := snapOf(nil, []*tree.Page{start})
	if p, ok := s.FindPage(s.AsIs, start.ID); !ok || p.ID != start.ID {
		t.Errorf("FindPage(%q) = %v, %v", start.ID, p, ok)
	}
	// A page's id is its only key: its stored path finds nothing.
	for _, ref := range []string{"help/start.md", "help/missing.md", "nothing"} {
		if p, ok := s.FindPage(s.AsIs, ref); ok {
			t.Errorf("FindPage(%q) found %v", ref, p)
		}
	}
	if got := PageName(start); got != start.ID+` "Start"` {
		t.Errorf("PageName = %q", got)
	}
}

// A page's route names it by id, then its title as a slug.
func TestBookPageRoute(t *testing.T) {
	for _, c := range []struct{ project, folder, id, title, want string }{
		{"jam", "help", "p7", "Signing in", "/app/user/p/jam/books/help/p7/signing-in"},
		{"my app", "a b", "p1a", "  Books: the view (v2)!  ", "/app/user/p/my%20app/books/a%20b/p1a/books-the-view-v2"},
		{"jam", "help", "p7", "Café — Ünïcode", "/app/user/p/jam/books/help/p7/caf-n-code"},
		{"jam", "help", "p7", "İstanbul", "/app/user/p/jam/books/help/p7/stanbul"},
		{"jam", "help", "p7", "", "/app/user/p/jam/books/help/p7"},
		{"jam", "help", "p7", "?!", "/app/user/p/jam/books/help/p7"},
	} {
		if got := BookPageRoute(c.project, c.folder, c.id, c.title); got != c.want {
			t.Errorf("BookPageRoute(%q, %q, %q, %q) = %q, want %q", c.project, c.folder, c.id, c.title, got, c.want)
		}
	}
}

func TestTreeSnapNavEdits(t *testing.T) {
	ctr := &tree.Counter{}
	start := snapPage(t, ctr, "start.md", "# Start\n\nHello.\n")
	nav := []books.NavEntry{{Page: start.ID, Title: "Start"}}
	newID := "p900"
	doc := tree.NewNode(tree.TypeDoc, nil,
		tree.NewNode(tree.TypeHeading, map[string]any{"id": "n901", "level": 1}, tree.Text("New")))
	add := tree.Edit{Op: tree.OpAddPage, Page: newID, Book: "help", Path: "new.md", Label: "help/new", Content: doc}
	newNav := []books.NavEntry{{Page: start.ID, Title: "Start"}, {Page: newID, Title: "New"}}
	navEdit := tree.Edit{Op: tree.OpNav, Book: "help", Nav: newNav, Base: books.NavHash(nav)}
	s := snapOf(nav, []*tree.Page{start},
		books.TreeRequest{ID: "A", Edits: []tree.Edit{add, navEdit}},
		books.TreeRequest{ID: "B", After: []string{"A"}},
	)
	for _, r := range s.Edits([]string{"A"}) {
		for _, e := range r.Edits {
			if e.Op == tree.OpNav {
				t.Errorf("Edits holds a nav edit: %+v", e)
			}
		}
	}
	if got := s.Edits([]string{"A"}); len(got) != 1 || len(got[0].Edits) != 1 {
		t.Errorf("Edits([A]) = %+v, want A's add-page only", got)
	}
	base, goal, probs := s.Goal("A")
	if len(probs) > 0 {
		t.Fatalf("problems: %v", probs)
	}
	if _, ok := goal[newID]; !ok {
		t.Error("Goal(A) lacks the new page")
	}
	if _, ok := base[newID]; ok {
		t.Error("Base(A) holds the new page")
	}
	ch := s.Changes("A")
	last := ch[len(ch)-1]
	if want := (tree.Change{Kind: "nav", Line: "changed the nav of Help: added New"}); last != want {
		t.Errorf("last change = %+v, want %+v", last, want)
	}
	if got := s.BaseNav("B", "help"); !reflect.DeepEqual(got, newNav) {
		t.Errorf("BaseNav(B) = %v, want A's nav", got)
	}
	if got := s.BaseNav("A", "help"); !reflect.DeepEqual(got, nav) {
		t.Errorf("BaseNav(A) = %v, want the stored nav", got)
	}
	// Removing an entry too.
	s.Requests["C"] = books.TreeRequest{ID: "C", After: []string{"A"}, Edits: []tree.Edit{{Op: tree.OpNav, Book: "help", Nav: []books.NavEntry{{Page: newID}}}}}
	if got := s.Changes("C"); got[len(got)-1].Line != "changed the nav of Help: removed Start" {
		t.Errorf("removal line = %q", got[len(got)-1].Line)
	}
}

func TestReadTree(t *testing.T) {
	f := newTreeFixture(t)
	ctx := context.Background()
	project := string(f.project.ID)
	if _, err := f.books.CreateTreeRequest(ctx, project, books.TreeRequest{ID: "COV-2", Title: "Two", Changelog: "x"}); err != nil {
		t.Fatal(err)
	}
	var s TreeSnap
	if err := f.books.ViewTree(ctx, project, func(r books.TreeReader) (err error) {
		s, err = ReadTree(ctx, r, project)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(s.Books) != 1 || s.Revision != 1 || len(s.AsIs) != 1 {
		t.Errorf("snap = %d books, revision %d, %d pages", len(s.Books), s.Revision, len(s.AsIs))
	}
	if _, ok := s.Requests["COV-2"]; !ok {
		t.Errorf("open request missing: %v", s.Requests)
	}
	if len(s.AsIs) != 1 {
		t.Error("start.md not found")
	}
}

// UnitPages names each id a page has by its book and title, in the ids'
// order, and keeps an id that names no page, as it does every id of a
// project with no books on the block model.
func TestUnitPages(t *testing.T) {
	f := newTreeFixture(t)
	ctx := context.Background()
	got, err := BookPages{Trees: f.books}.UnitPages(ctx, string(f.project.ID), []string{"pgone", treeStartID})
	want := []UnitPage{{ID: "pgone"}, {ID: treeStartID, Folder: "help", Title: "Start"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("pages = %+v (%v), want %+v", got, err, want)
	}
	if got[0].Named() || !got[1].Named() {
		t.Errorf("Named = %v, %v; want false, true", got[0].Named(), got[1].Named())
	}
	for name, trees := range map[string]books.TreeStore{"no book set": f.books, "no store": nil} {
		got, err := UnitPages(ctx, trees, "prj_none", []string{treeStartID})
		if err != nil || !reflect.DeepEqual(got, []UnitPage{{ID: treeStartID}}) {
			t.Errorf("%s: pages = %+v (%v), want %s by its id", name, got, err, treeStartID)
		}
	}
	marks := newReqFixture(t) // its books are on the marks model
	if got, err := UnitPages(ctx, marks.books, string(marks.project.ID), []string{"p1"}); err != nil || !reflect.DeepEqual(got, []UnitPage{{ID: "p1"}}) {
		t.Errorf("marks: pages = %+v (%v), want p1 by its id", got, err)
	}
}
