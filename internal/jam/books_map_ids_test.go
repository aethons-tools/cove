package jam

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
)

// At start, a project on trees whose map still names globs has them turned
// into its pages' ids, with their titles; a second start changes nothing.
func TestSwitchRemainingTurnsMapGlobsIntoIDs(t *testing.T) {
	f := newSwitchFixture(t, switchReq)
	ctx := context.Background()
	if _, err := f.sw.Switch(ctx, "acme", true); err != nil {
		t.Fatal(err)
	}
	id := string(f.project.ID)
	rev, _ := f.books.AsIsRevision(ctx, id)
	pages, _ := f.books.TreePagesAt(ctx, id, rev)
	if len(pages) != 1 {
		t.Fatalf("pages = %+v; want one", pages)
	}
	page := pages[0]
	aliases, err := f.books.PageAliases(ctx, id)
	if err != nil || len(aliases) != 1 || aliases[0].Page != page.ID {
		t.Fatalf("aliases = %+v, %v; want one for %s", aliases, err, page.ID)
	}
	yml := "title: T\ndistricts:\n  - id: a # first\n    name: A\n    at: [0, 0]\n    size: [1, 1]\n    pages: ['" + aliases[0].Label[:2] + "*', nowhere/*]\n" +
		"  - {id: b, name: B, at: [0, 0], size: [1, 1], pages: [n99]}\n"
	if _, err := f.books.SetMap(ctx, id, []byte(yml), 0); err != nil {
		t.Fatal(err)
	}
	if err := f.sw.SwitchRemaining(ctx); err != nil {
		t.Fatal(err)
	}
	m, err := f.books.Map(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m.Map.Districts[0].Pages, []string{page.ID}) || !reflect.DeepEqual(m.Map.Districts[1].Pages, []string{"n99"}) {
		t.Errorf("districts = %+v; want a on %s, b on n99", m.Map.Districts, page.ID)
	}
	if want := "      - " + page.ID + " # " + page.Title + "\n"; !strings.Contains(string(m.YAML), want) || !strings.Contains(string(m.YAML), "# first") {
		t.Errorf("yaml:\n%s\nwant the line %q and the comment kept", m.YAML, want)
	}
	if m.Version != 2 {
		t.Errorf("version = %d; want 2", m.Version)
	}
	fs, _ := f.books.TreeFindings(ctx, id)
	for _, x := range fs {
		if x.Code == "map-uncovered-page" {
			t.Errorf("Check didn't rerun: %+v", x)
		}
	}
	if err := f.sw.SwitchRemaining(ctx); err != nil {
		t.Fatal(err)
	}
	if again, _ := f.books.Map(ctx, id); again.Version != m.Version {
		t.Errorf("a second start changed the map: version %d", again.Version)
	}
}

// A switch to the block model turns the globs of a map the project already
// had into ids at once.
func TestSwitchTurnsMapGlobsIntoIDs(t *testing.T) {
	f := newSwitchFixture(t, switchReq)
	ctx := context.Background()
	id := string(f.project.ID)
	yml := "title: T\ndistricts:\n  - {id: a, name: A, at: [0, 0], size: [1, 1], pages: ['*', '*/*']}\n"
	if _, err := f.books.SetMap(ctx, id, []byte(yml), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.sw.Switch(ctx, "acme", true); err != nil {
		t.Fatal(err)
	}
	rev, _ := f.books.AsIsRevision(ctx, id)
	pages, _ := f.books.TreePagesAt(ctx, id, rev)
	m, err := f.books.Map(ctx, id)
	if err != nil || len(pages) != 1 {
		t.Fatalf("map = %+v, %v; pages = %+v", m, err, pages)
	}
	if got := m.Map.Districts[0].Pages; !reflect.DeepEqual(got, []string{pages[0].ID}) {
		t.Errorf("district a's pages = %v; want [%s]\n%s", got, pages[0].ID, m.YAML)
	}
}

// navOrder lists the pages in each book's nav, then those no nav lists.
func TestNavOrder(t *testing.T) {
	s := TreeSnap{
		Books: []books.TreeBook{
			{Folder: "a", Nav: []tree.NavEntry{{ID: "n1", Title: "H", Children: []tree.NavEntry{{ID: "n2", Page: "p3"}}}, {ID: "n3", Page: "p1"}}},
			{Folder: "b", Nav: []tree.NavEntry{{ID: "n4", Page: "p4"}, {ID: "n5", Page: "p9"}}},
		},
		AsIs: tree.Pages{"p1": {ID: "p1"}, "p2": {ID: "p2"}, "p3": {ID: "p3"}, "p4": {ID: "p4"}, "p0": {ID: "p0"}},
	}
	var got []string
	for _, p := range s.navOrder(map[string]string{"p1": "a/one"}) {
		got = append(got, p.ID+":"+p.Label)
	}
	if want := []string{"p3:", "p1:a/one", "p4:", "p0:", "p2:"}; !reflect.DeepEqual(got, want) {
		t.Errorf("navOrder = %v; want %v", got, want)
	}
}
