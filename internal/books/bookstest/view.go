package bookstest

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// runView is the contract of View and ReplaceChecked.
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
			// An import lands between the view's reads.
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
			t.Errorf("View of no import = %v; want ErrNotFound", err)
		}
		if _, err := books.StoredSet(ctx, s, prj); !errors.Is(err, books.ErrNotFound) {
			t.Errorf("StoredSet of no import = %v; want ErrNotFound", err)
		}
	})

	t.Run("ReplaceChecked is Replace, then SetCheck", func(t *testing.T) {
		findings := []books.Finding{{Level: "warning", Code: "stale", Request: "COV-1", File: "help/start.md", Line: 2, Message: "stale"}}
		states := map[string]status.Request{"COV-1": {Ready: true}}
		// held is what s holds, as JSON.
		held := func(s books.Store) string {
			t.Helper()
			set, err := books.StoredSet(ctx, s, prj)
			if err != nil {
				t.Fatal(err)
			}
			fs, err := s.Findings(ctx, prj)
			if err != nil {
				t.Fatal(err)
			}
			j, err := json.Marshal([]any{set, fs})
			if err != nil {
				t.Fatal(err)
			}
			return string(j)
		}
		// set's requests carry the states, as an import's do.
		set := fixture("c1")
		for i, r := range set.Requests {
			set.Requests[i].Check = nil
			if st, ok := states[r.ID]; ok {
				set.Requests[i].Check = &st
			}
		}
		two := newStore(t)
		replace(t, two, prj, set, true)
		if err := two.SetCheck(ctx, prj, findings, states); err != nil {
			t.Fatal(err)
		}
		want := held(two)
		one := newStore(t)
		changed, err := one.ReplaceChecked(ctx, prj, set, findings, states)
		if err != nil || !changed {
			t.Fatalf("ReplaceChecked = %v, %v; want a change", changed, err)
		}
		if got := held(one); got != want {
			t.Errorf("ReplaceChecked holds %s; Replace and SetCheck hold %s", got, want)
		}
		if changed, err := one.ReplaceChecked(ctx, prj, set, nil, states); err != nil || changed {
			t.Errorf("ReplaceChecked of the same set = %v, %v; want no change", changed, err)
		}
		if fs, _ := one.Findings(ctx, prj); len(fs) != 0 {
			t.Errorf("Findings = %+v; want the last Check's, none", fs)
		}
		bad := fixture("c2")
		bad.Commit = ""
		if _, err := one.ReplaceChecked(ctx, prj, bad, findings, states); err == nil {
			t.Error("ReplaceChecked of a bad set succeeded; want an error")
		}
		if c, _ := one.Commit(ctx, prj); c != "c1" {
			t.Errorf("after a bad set, Commit = %q; want c1", c)
		}
	})
}
