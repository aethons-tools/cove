package bookstest

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
)

// runView is the contract of View.
func runView(t *testing.T, newStore func(t *testing.T) books.Store) {
	ctx := context.Background()
	const prj = "prj_a"

	t.Run("a view reads one moment", func(t *testing.T) {
		s := newStore(t)
		replace(t, s, prj, fixture("c1"), true)
		want, err := books.StoredSet(ctx, s, prj)
		if err != nil {
			t.Fatal(err)
		}
		// c2 drops a book and a request, changes a page, and has no map.
		two := fixture("c2")
		two.Books = two.Books[:1]
		two.Books[0].Files[2].Data = []byte("# Start\nHello, two.\n")
		two.Requests = two.Requests[:1]
		two.Map, two.MapYAML = nil, nil
		err = s.View(ctx, prj, func(r books.Reader) error {
			if c, err := r.Commit(ctx, prj); err != nil || c != "c1" {
				t.Errorf("Commit = %q, %v; want c1", c, err)
			}
			// A Replace lands between the view's reads.
			replace(t, s, prj, two, true)
			bs, err := r.Books(ctx, prj)
			if err != nil || len(bs) != 2 {
				t.Errorf("Books = %+v, %v; want c1's two", bs, err)
			}
			for _, b := range want.Books {
				fs, err := r.Files(ctx, prj, b.Folder)
				if err != nil || !reflect.DeepEqual(fs, b.Files) {
					t.Errorf("Files(%s) = %q, %v; want c1's %q", b.Folder, fs, err, b.Files)
				}
				ps, err := r.Pages(ctx, prj, b.Folder)
				if err != nil || len(ps) != len(b.Files) {
					t.Errorf("Pages(%s) = %q, %v; want c1's", b.Folder, ps, err)
				}
			}
			if f, err := r.File(ctx, prj, "help", "start.md"); err != nil || string(f.Data) != "# Start\n"+Anchor+"Hello.\n" {
				t.Errorf("File = %q, %v; want c1's", f.Data, err)
			}
			if revs, err := r.Revisions(ctx, prj, "help", "start.md"); err != nil || len(revs) != 1 {
				t.Errorf("Revisions = %+v, %v; want c1's one", revs, err)
			}
			if rs, err := r.Requests(ctx, prj); err != nil || len(rs) != 2 {
				t.Errorf("Requests = %+v, %v; want c1's two", rs, err)
			}
			if _, err := r.Request(ctx, prj, "COV-1"); err != nil {
				t.Errorf("Request(COV-1): %v; want c1's", err)
			}
			if m, err := r.Map(ctx, prj); err != nil || m.Commit != "c1" || m.Version != 1 {
				t.Errorf("Map = %+v, %v; want c1's", m, err)
			}
			if v, err := r.MapVersion(ctx, prj); err != nil || v != 1 {
				t.Errorf("MapVersion = %d, %v; want 1", v, err)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		got, err := books.StoredSet(ctx, s, prj)
		if err != nil || got.Commit != "c2" || len(got.Books) != 1 || len(got.Requests) != 1 || got.Map != nil {
			t.Errorf("after the view, StoredSet = %+v, %v; want c2's", got, err)
		}
	})

	t.Run("a view returns read's error", func(t *testing.T) {
		s := newStore(t)
		err := s.View(ctx, prj, func(r books.Reader) error {
			_, err := r.Commit(ctx, prj)
			return err
		})
		if !errors.Is(err, books.ErrNotFound) {
			t.Errorf("View of no Replace = %v; want ErrNotFound", err)
		}
		if _, err := books.StoredSet(ctx, s, prj); !errors.Is(err, books.ErrNotFound) {
			t.Errorf("StoredSet of no Replace = %v; want ErrNotFound", err)
		}
	})
}
