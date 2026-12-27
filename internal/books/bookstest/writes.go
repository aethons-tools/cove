package bookstest

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
)

// runWrites is the contract of the write methods besides Replace.
func runWrites(t *testing.T, newStore func(t *testing.T) books.Store) {
	ctx := context.Background()
	const prj = "prj_a"

	// imported is a store holding fixture("c1").
	imported := func(t *testing.T) books.Store {
		s := newStore(t)
		replace(t, s, prj, fixture("c1"), true)
		return s
	}

	t.Run("an import's requests are approved at version 1", func(t *testing.T) {
		s := imported(t)
		rs, err := s.Requests(ctx, prj)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rs {
			if r.State != books.Approved || r.Version != 1 || r.Author != "" || len(r.Findings) != 0 {
				t.Errorf("Request(%s) = %+v; want approved, version 1, no author or findings", r.ID, r)
			}
		}
		if revs := revisions(t, s, prj, "help", "start.md"); revs[0].Request != "" {
			t.Errorf("an import's revision has request %q; want none", revs[0].Request)
		}
	})

	t.Run("an imported request is the spec of no unit", func(t *testing.T) {
		s := imported(t)
		notFound(t, "Spec of an imported request's unit", func() error { _, err := s.Spec(ctx, prj, "wrk_1"); return err })
		notFound(t, "Spec of no unit", func() error { _, err := s.Spec(ctx, prj, ""); return err })
	})

	t.Run("the map's version and YAML", func(t *testing.T) {
		s := imported(t)
		m := mustMap(t, s)
		if m.Version != 1 || string(m.YAML) != MapYAML {
			t.Errorf("Map = version %d, YAML %q; want 1 and the fixture's", m.Version, m.YAML)
		}
		replace(t, s, prj, fixture("c2"), false)
		if m := mustMap(t, s); m.Version != 1 {
			t.Errorf("Map's version after the same import = %d; want 1", m.Version)
		}
		set := fixture("c3")
		set.MapYAML = []byte("# a comment\n" + MapYAML)
		replace(t, s, prj, set, true)
		if m := mustMap(t, s); m.Version != 2 || string(m.YAML) != string(set.MapYAML) {
			t.Errorf("Map = version %d, YAML %q; want 2 and the new YAML", m.Version, m.YAML)
		}
		set = fixture("c4")
		set.Map, set.MapYAML = nil, nil
		replace(t, s, prj, set, true)
		notFound(t, "a dropped map", func() error { _, err := s.Map(ctx, prj); return err })
		if v, err := s.MapVersion(ctx, prj); err != nil || v != 3 {
			t.Errorf("MapVersion of a dropped map = %d (%v); want 3, the version it last had", v, err)
		}

		// SetMap is written against the version the map last had.
		const yml = "title: Other\ndistricts: []\n"
		if _, err := s.SetMap(ctx, prj, []byte(yml), 2); !errors.Is(err, books.ErrVersion) {
			t.Errorf("SetMap on version 2 = %v; want ErrVersion", err)
		}
		m, err := s.SetMap(ctx, prj, []byte(yml), 3)
		if err != nil {
			t.Fatal(err)
		}
		if m.Version != 4 || m.Map.Title != "Other" || string(m.YAML) != yml || m.Commit != "c4" {
			t.Errorf("SetMap = %+v; want version 4 of the new map", m)
		}
		if got := mustMap(t, s); !reflect.DeepEqual(got, m) {
			t.Errorf("Map = %+v; want %+v", got, m)
		}
		if _, err := s.SetMap(ctx, prj, []byte("districts: [\n"), 4); err == nil {
			t.Error("SetMap of a bad map succeeded")
		}
		if got := mustMap(t, s); got.Version != 4 {
			t.Errorf("Map's version after a bad map = %d; want 4", got.Version)
		}
		if v, err := s.MapVersion(ctx, prj); err != nil || v != 4 {
			t.Errorf("MapVersion = %d (%v); want 4", v, err)
		}
	})

	t.Run("writes need an import", func(t *testing.T) {
		s := newStore(t)
		notFound(t, "SetMap", func() error { _, err := s.SetMap(ctx, prj, []byte("title: x\ndistricts: []\n"), 0); return err })
		notFound(t, "MapVersion", func() error { _, err := s.MapVersion(ctx, prj); return err })
	})
}

var errBoom = errors.New("boom")

func mustRequest(t *testing.T) func(books.Request, error) books.Request {
	t.Helper()
	return func(r books.Request, err error) books.Request {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
}

func mustMap(t *testing.T, s books.Store) books.Map {
	t.Helper()
	m, err := s.Map(context.Background(), "prj_a")
	if err != nil {
		t.Fatal(err)
	}
	return m
}
