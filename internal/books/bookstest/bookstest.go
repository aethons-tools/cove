// Package bookstest is the books.Store contract suite: the in-memory store
// (books.Mem) and the one on Postgres (jam.PgBookStore, under the
// integration build tag) both run it.
package bookstest

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// Anchor is what the suite's AsIs strips from a page: a stand-in for a
// request anchor.
const Anchor = "{{anchor}}"

// AsIs strips every Anchor from a page.
func AsIs(page string) string { return strings.ReplaceAll(page, Anchor, "") }

// Run runs the contract on the stores newStore returns: each a fresh,
// empty store that takes a page's as-is text from AsIs.
func Run(t *testing.T, newStore func(t *testing.T) books.Store) {
	ctx := context.Background()
	const prj = "prj_a"

	t.Run("empty", func(t *testing.T) {
		s := newStore(t)
		if bs, err := s.Books(ctx, prj); err != nil || len(bs) != 0 {
			t.Errorf("Books = %v, %v; want none", bs, err)
		}
		if rs, err := s.Requests(ctx, prj); err != nil || len(rs) != 0 {
			t.Errorf("Requests = %v, %v; want none", rs, err)
		}
		notFound(t, "Commit", func() error { _, err := s.Commit(ctx, prj); return err })
		notFound(t, "Map", func() error { _, err := s.Map(ctx, prj); return err })
		notFound(t, "Files", func() error { _, err := s.Files(ctx, prj, "help"); return err })
		notFound(t, "File", func() error { _, err := s.File(ctx, prj, "help", "a.md"); return err })
		notFound(t, "Revisions", func() error { _, err := s.Revisions(ctx, prj, "help", "a.md"); return err })
		notFound(t, "Request", func() error { _, err := s.Request(ctx, prj, "COV-1"); return err })
	})

	t.Run("replace and read", func(t *testing.T) {
		s := newStore(t)
		set := fixture("c1")
		replace(t, s, prj, set, true)

		if c, err := s.Commit(ctx, prj); err != nil || c != "c1" {
			t.Errorf("Commit = %q, %v; want c1", c, err)
		}
		bs, err := s.Books(ctx, prj)
		if err != nil {
			t.Fatal(err)
		}
		if want := []books.Book{set.Books[1].Book, set.Books[0].Book}; !reflect.DeepEqual(bs, want) {
			t.Errorf("Books = %+v; want %+v", bs, want)
		}
		fs, err := s.Files(ctx, prj, "help")
		if err != nil {
			t.Fatal(err)
		}
		wantFiles := []books.File{
			{Path: "img/a.png", Data: []byte{0x89, 'P', 'N', 'G'}},
			{Path: "nav.md", Data: []byte("- [Start](start.md)\n")},
			{Path: "start.md", Data: []byte("# Start\n" + Anchor + "Hello.\n")},
		}
		if !reflect.DeepEqual(fs, wantFiles) {
			t.Errorf("Files = %q; want %q", fs, wantFiles)
		}
		f, err := s.File(ctx, prj, "help", "start.md")
		if err != nil || !reflect.DeepEqual(f, wantFiles[2]) {
			t.Errorf("File = %q, %v; want %q", f, err, wantFiles[2])
		}
		notFound(t, "File of another book", func() error { _, err := s.File(ctx, prj, "architecture", "start.md"); return err })

		// A page's revision is its as-is text; an image's is its bytes.
		revs := revisions(t, s, prj, "help", "start.md")
		if len(revs) != 1 || revs[0].N != 1 || revs[0].Commit != "c1" || revs[0].At.IsZero() || string(revs[0].Data) != "# Start\nHello.\n" {
			t.Errorf("Revisions(start.md) = %+v; want one of the as-is text at c1", revs)
		}
		if revs := revisions(t, s, prj, "help", "img/a.png"); len(revs) != 1 || !reflect.DeepEqual(revs[0].Data, wantFiles[0].Data) {
			t.Errorf("Revisions(img/a.png) = %+v; want one of its bytes", revs)
		}

		rs, err := s.Requests(ctx, prj)
		if err != nil {
			t.Fatal(err)
		}
		if len(rs) != 2 || rs[0].ID != "COV-1" || rs[1].ID != "COV-2" {
			t.Fatalf("Requests = %+v; want COV-1 and COV-2", rs)
		}
		if !books.SameRequest(rs[0], books.Imported(set.Requests[1])) || !books.SameRequest(rs[1], books.Imported(set.Requests[0])) {
			t.Errorf("Requests = %+v; want %+v", rs, set.Requests)
		}
		if rs[0].Check != nil {
			t.Errorf("COV-1's state = %+v; want none", rs[0].Check)
		}
		r, err := s.Request(ctx, prj, "COV-2")
		if err != nil {
			t.Fatal(err)
		}
		if r.Check == nil || r.Check.Ready || !reflect.DeepEqual(r.Check.Conflicts, []string{"COV-1"}) || len(r.Files) != 2 || r.Files[0].Path != "architecture/new.md" {
			t.Errorf("Request(COV-2) = %+v", r)
		}

		m, err := s.Map(ctx, prj)
		if err != nil {
			t.Fatal(err)
		}
		if m.Commit != "c1" || !books.SameJSON(m.Map, *set.Map) {
			t.Errorf("Map = %+v; want %+v at c1", m, *set.Map)
		}

		// Another project's records are its own.
		if bs, _ := s.Books(ctx, "prj_b"); len(bs) != 0 {
			t.Errorf("prj_b's Books = %+v; want none", bs)
		}
	})

	t.Run("the same tree again changes nothing", func(t *testing.T) {
		s := newStore(t)
		replace(t, s, prj, fixture("c1"), true)
		replace(t, s, prj, fixture("c2"), false)
		if c, _ := s.Commit(ctx, prj); c != "c2" {
			t.Errorf("Commit = %q; want c2", c)
		}
		if m, _ := s.Map(ctx, prj); m.Commit != "c2" {
			t.Errorf("Map's commit = %q; want c2", m.Commit)
		}
		if revs := revisions(t, s, prj, "help", "start.md"); len(revs) != 1 || revs[0].Commit != "c1" {
			t.Errorf("Revisions = %+v; want only c1's", revs)
		}
	})

	t.Run("an anchor makes no revision", func(t *testing.T) {
		s := newStore(t)
		replace(t, s, prj, fixture("c1"), true)
		set := fixture("c2")
		set.Books[0].Files[2].Data = []byte("# Start\nHello.\n" + Anchor)
		replace(t, s, prj, set, true)
		if f, _ := s.File(ctx, prj, "help", "start.md"); string(f.Data) != "# Start\nHello.\n"+Anchor {
			t.Errorf("File = %q; want the new text", f.Data)
		}
		if revs := revisions(t, s, prj, "help", "start.md"); len(revs) != 1 {
			t.Errorf("Revisions = %+v; want one", revs)
		}
	})

	t.Run("a change makes a revision", func(t *testing.T) {
		s := newStore(t)
		replace(t, s, prj, fixture("c1"), true)
		set := fixture("c2")
		set.Books[0].Files[2].Data = []byte("# Start\nHello, world.\n")
		set.Books[0].Files[0].Data = []byte{0x89, 'P', 'N', 'G', 0}
		replace(t, s, prj, set, true)
		revs := revisions(t, s, prj, "help", "start.md")
		if len(revs) != 2 || revs[0].Commit != "c1" || revs[1].N != 2 || revs[1].Commit != "c2" || string(revs[1].Data) != "# Start\nHello, world.\n" {
			t.Errorf("Revisions(start.md) = %+v; want c1's then c2's", revs)
		}
		if revs := revisions(t, s, prj, "help", "img/a.png"); len(revs) != 2 {
			t.Errorf("Revisions(img/a.png) = %+v; want two", revs)
		}
		if revs := revisions(t, s, prj, "help", "nav.md"); len(revs) != 1 {
			t.Errorf("Revisions(nav.md) = %+v; want one", revs)
		}
	})

	t.Run("each record change counts", func(t *testing.T) {
		for name, edit := range map[string]func(*books.Set){
			"book.yml":      func(s *books.Set) { s.Books[0].Config = []byte("name: jam\ntitle: Manual\n") },
			"label":         func(s *books.Set) { s.Books[1].Label = "a/" },
			"request.yml":   func(s *books.Set) { s.Requests[0].Config = []byte("title: Other\n") },
			"request file":  func(s *books.Set) { s.Requests[0].Files[0].Data = []byte("# New, changed\n") },
			"request state": func(s *books.Set) { s.Requests[0].Check = &status.Request{Ready: true} },
			"state dropped": func(s *books.Set) { s.Requests[0].Check = nil },
			"state given":   func(s *books.Set) { s.Requests[1].Check = &status.Request{Ready: true} },
			"map":           func(s *books.Set) { s.Map.Title = "Other" },
			"map dropped":   func(s *books.Set) { s.Map = nil },
		} {
			t.Run(name, func(t *testing.T) {
				s := newStore(t)
				replace(t, s, prj, fixture("c1"), true)
				set := fixture("c2")
				edit(&set)
				replace(t, s, prj, set, true)
				replace(t, s, prj, set, false)
			})
		}
	})

	t.Run("what the set doesn't hold is gone", func(t *testing.T) {
		s := newStore(t)
		replace(t, s, prj, fixture("c1"), true)
		set := fixture("c2")
		set.Books = set.Books[:1]
		set.Books[0].Files = set.Books[0].Files[1:]
		set.Requests = set.Requests[1:]
		set.Map = nil
		replace(t, s, prj, set, true)
		if bs, _ := s.Books(ctx, prj); len(bs) != 1 || bs[0].Folder != "help" {
			t.Errorf("Books = %+v; want help", bs)
		}
		notFound(t, "Files of a dropped book", func() error { _, err := s.Files(ctx, prj, "architecture"); return err })
		notFound(t, "a dropped file", func() error { _, err := s.File(ctx, prj, "help", "img/a.png"); return err })
		notFound(t, "a dropped file's revisions", func() error { _, err := s.Revisions(ctx, prj, "help", "img/a.png"); return err })
		notFound(t, "a dropped request", func() error { _, err := s.Request(ctx, prj, "COV-2"); return err })
		notFound(t, "a dropped map", func() error { _, err := s.Map(ctx, prj); return err })

		// A file dropped and brought back starts its revisions again.
		replace(t, s, prj, fixture("c3"), true)
		if revs := revisions(t, s, prj, "help", "img/a.png"); len(revs) != 1 || revs[0].Commit != "c3" {
			t.Errorf("Revisions = %+v; want c3's", revs)
		}
		if revs := revisions(t, s, prj, "help", "start.md"); len(revs) != 1 || revs[0].Commit != "c1" {
			t.Errorf("Revisions(start.md) = %+v; want c1's", revs)
		}

		// An empty set leaves the project nothing but its commit.
		replace(t, s, prj, books.Set{Commit: "c4"}, true)
		if bs, _ := s.Books(ctx, prj); len(bs) != 0 {
			t.Errorf("Books = %+v; want none", bs)
		}
		if rs, _ := s.Requests(ctx, prj); len(rs) != 0 {
			t.Errorf("Requests = %+v; want none", rs)
		}
		if c, _ := s.Commit(ctx, prj); c != "c4" {
			t.Errorf("Commit = %q; want c4", c)
		}
	})

	runWrites(t, newStore)

	t.Run("a bad set changes nothing", func(t *testing.T) {
		for name, edit := range map[string]func(*books.Set){
			"no commit":       func(s *books.Set) { s.Commit = "" },
			"folder twice":    func(s *books.Set) { s.Books[1].Folder = "help" },
			"no folder":       func(s *books.Set) { s.Books[1].Folder = "" },
			"no name":         func(s *books.Set) { s.Books[1].Name = "" },
			"path twice":      func(s *books.Set) { s.Books[0].Files[1].Path = "start.md" },
			"no path":         func(s *books.Set) { s.Books[0].Files[1].Path = "" },
			"request twice":   func(s *books.Set) { s.Requests[1].ID = "COV-2" },
			"no request id":   func(s *books.Set) { s.Requests[1].ID = "" },
			"request no path": func(s *books.Set) { s.Requests[0].Files[0].Path = "" },
		} {
			t.Run(name, func(t *testing.T) {
				s := newStore(t)
				replace(t, s, prj, fixture("c1"), true)
				set := fixture("c2")
				set.Map = nil
				edit(&set)
				if _, err := s.Replace(ctx, prj, set); err == nil {
					t.Fatal("Replace succeeded; want an error")
				}
				if c, _ := s.Commit(ctx, prj); c != "c1" {
					t.Errorf("Commit = %q; want c1", c)
				}
				if _, err := s.Map(ctx, prj); err != nil {
					t.Errorf("Map: %v; want c1's", err)
				}
			})
		}
	})
}

// fixture is a set of two books, two requests, and a map, at commit.
func fixture(commit string) books.Set {
	return books.Set{
		Commit: commit,
		Books: []books.BookFiles{
			{
				Book: books.Book{Name: "jam", Folder: "help", Config: []byte("name: jam\n")},
				Files: []books.File{
					{Path: "img/a.png", Data: []byte{0x89, 'P', 'N', 'G'}},
					{Path: "nav.md", Data: []byte("- [Start](start.md)\n")},
					{Path: "start.md", Data: []byte("# Start\n" + Anchor + "Hello.\n")},
				},
			},
			{
				Book:  books.Book{Name: "architecture", Folder: "architecture", Config: []byte("name: architecture\nlabel: arch/\n"), Label: "arch/"},
				Files: []books.File{{Path: "OVERVIEW.md", Data: []byte("# Overview\n")}},
			},
		},
		Requests: []books.Request{
			{
				ID:     "COV-2",
				Config: []byte("title: Two\nafter: [COV-1]\n"),
				Files: []books.File{
					{Path: "help/new.md", Data: []byte("# New\n")},
					{Path: "architecture/new.md", Data: []byte("# New arch\n")},
				},
				Check: &status.Request{Conflicts: []string{"COV-1"}, Stale: []status.Stale{{Page: "help/start.md", Anchored: "sha256:a", Actual: "sha256:b"}}, Errors: 1},
			},
			{ID: "COV-1", Config: []byte("title: One\n")},
		},
		MapYAML: []byte(MapYAML),
		Map: &status.Map{
			Title:     "Cove",
			Districts: []status.District{{ID: "jam", Name: "Jam", At: []float64{0, 0}, Size: []float64{2, 3}, Height: 1, Teams: []string{"COV"}, Pages: []string{"arch/usage/jam/*"}}},
			Links:     [][]string{{"jam", "studio"}},
		},
	}
}

// MapYAML is the fixture's map as written, a comment and all.
const MapYAML = "title: Cove # the map\ndistricts:\n  - {id: jam, name: Jam, at: [0, 0], size: [2, 3], teams: [COV], pages: [arch/usage/jam/*]}\nlinks:\n  - [jam, studio]\n"

// Anchor is the suite's anchor; Anchor names it in the fixture.
var _ = Anchor

func replace(t *testing.T, s books.Store, project string, set books.Set, wantChanged bool) {
	t.Helper()
	changed, err := s.Replace(context.Background(), project, set)
	if err != nil {
		t.Fatalf("Replace: %v", err)
	}
	if changed != wantChanged {
		t.Errorf("Replace changed = %v; want %v", changed, wantChanged)
	}
}

func revisions(t *testing.T, s books.Store, project, folder, path string) []books.Revision {
	t.Helper()
	revs, err := s.Revisions(context.Background(), project, folder, path)
	if err != nil {
		t.Fatalf("Revisions(%s/%s): %v", folder, path, err)
	}
	return revs
}

func notFound(t *testing.T, what string, f func() error) {
	t.Helper()
	if err := f(); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("%s: %v; want books.ErrNotFound", what, err)
	}
}
