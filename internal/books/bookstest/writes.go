package bookstest

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/metafore/status"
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
		// An import puts a moved request back.
		mustRequest(t)(s.SetRequestState(ctx, prj, "COV-1", books.Building))
		replace(t, s, prj, fixture("c2"), true)
		if r := mustRequest(t)(s.Request(ctx, prj, "COV-1")); r.State != books.Approved {
			t.Errorf("COV-1 after an import = %s; want approved", r.State)
		}
	})

	t.Run("a request is the spec of its unit", func(t *testing.T) {
		s := imported(t)
		notFound(t, "Spec of an imported request's unit", func() error { _, err := s.Spec(ctx, prj, "wrk_1"); return err })
		notFound(t, "Spec of no unit", func() error { _, err := s.Spec(ctx, prj, ""); return err })
		r := mustRequest(t)(s.CreateRequest(ctx, prj, books.Request{ID: "COV-3", Unit: "wrk_3", Config: []byte("title: x\n")}))
		if r.Unit != "wrk_3" {
			t.Errorf("CreateRequest's Unit = %q; want wrk_3", r.Unit)
		}
		if got := mustRequest(t)(s.Spec(ctx, prj, "wrk_3")); got.ID != "COV-3" || got.Unit != "wrk_3" || got.State != books.Draft {
			t.Errorf("Spec(wrk_3) = %+v; want COV-3, a draft", got)
		}
		if _, err := s.CreateRequest(ctx, prj, books.Request{ID: "COV-4", Unit: "wrk_3", Config: []byte("title: x\n")}); !errors.Is(err, books.ErrExists) {
			t.Errorf("a second spec on wrk_3 = %v; want ErrExists", err)
		}
		mustRequest(t)(s.SetRequestState(ctx, prj, "COV-3", books.Proposed))
		if got := mustRequest(t)(s.Spec(ctx, prj, "wrk_3")); got.State != books.Proposed || got.Version != 1 {
			t.Errorf("Spec(wrk_3) after a move = %s, version %d; want proposed, version 1", got.State, got.Version)
		}
		// An import keeps each request it holds on its unit.
		set := fixture("c2")
		set.Requests = append(set.Requests, books.Request{ID: "COV-3", Config: []byte("title: x\n")})
		replace(t, s, prj, set, true)
		if got := mustRequest(t)(s.Spec(ctx, prj, "wrk_3")); got.ID != "COV-3" || got.State != books.Approved {
			t.Errorf("Spec(wrk_3) after an import = %+v; want COV-3, approved", got)
		}
		replace(t, s, prj, set, false)
		var got books.Request
		if err := s.View(ctx, prj, func(r books.Reader) error {
			var err error
			got, err = r.Spec(ctx, prj, "wrk_3")
			return err
		}); err != nil || got.ID != "COV-3" {
			t.Errorf("a View's Spec(wrk_3) = %q, %v; want COV-3", got.ID, err)
		}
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
		notFound(t, "CreateRequest", func() error {
			_, err := s.CreateRequest(ctx, prj, books.Request{ID: "COV-3", Config: []byte("title: x\n")})
			return err
		})
		notFound(t, "SetMap", func() error { _, err := s.SetMap(ctx, prj, []byte("title: x\ndistricts: []\n"), 0); return err })
		notFound(t, "MapVersion", func() error { _, err := s.MapVersion(ctx, prj); return err })
		notFound(t, "SetCheck", func() error { return s.SetCheck(ctx, prj, nil, nil) })
		notFound(t, "CopyCursor", func() error { _, err := s.CopyCursor(ctx, prj, "help"); return err })
		notFound(t, "SetCopyCursor", func() error { return s.SetCopyCursor(ctx, prj, "help", "c1") })
		s = imported(t)
		notFound(t, "UpdateRequest", func() error {
			_, err := s.UpdateRequest(ctx, prj, "COV-9", 1, func(*books.RequestEdit) error { return nil })
			return err
		})
		notFound(t, "SetRequestState", func() error { _, err := s.SetRequestState(ctx, prj, "COV-9", books.Proposed); return err })
		notFound(t, "Apply", func() error { _, err := s.Apply(ctx, prj, "COV-9", nil, ""); return err })
		notFound(t, "Remove", func() error { _, err := s.Remove(ctx, prj, "COV-9", nil, nil); return err })
	})

	t.Run("create a request", func(t *testing.T) {
		s := imported(t)
		in := books.Request{ID: "COV-3", Config: []byte("title: Three\n"), Author: "session:j.editor",
			Files: []books.File{{Path: "help/three.md", Data: []byte("# Three\n")}},
			State: books.Applied, Version: 7}
		r, err := s.CreateRequest(ctx, prj, in)
		if err != nil {
			t.Fatal(err)
		}
		want := books.Request{ID: "COV-3", Config: in.Config, Files: in.Files, State: books.Draft, Version: 1, Author: "session:j.editor"}
		if !books.SameRequest(r, want) || r.Check != nil {
			t.Errorf("CreateRequest = %+v; want %+v", r, want)
		}
		if got := mustRequest(t)(s.Request(ctx, prj, "COV-3")); !books.SameRequest(got, want) {
			t.Errorf("Request = %+v; want %+v", got, want)
		}
		if _, err := s.CreateRequest(ctx, prj, books.Request{ID: "COV-1"}); !errors.Is(err, books.ErrExists) {
			t.Errorf("CreateRequest(COV-1) = %v; want ErrExists", err)
		}
		for _, id := range []string{"", "a/b", ".", "..", `a\b`} {
			if _, err := s.CreateRequest(ctx, prj, books.Request{ID: id}); err == nil {
				t.Errorf("CreateRequest of id %q succeeded", id)
			}
		}
		for _, path := range []string{"../x.md", "help/../../x.md", "/x.md", "help//x.md", "./x.md"} {
			bad := books.Request{ID: "COV-4", Files: []books.File{{Path: path, Data: []byte("x")}}}
			if _, err := s.CreateRequest(ctx, prj, bad); err == nil {
				t.Errorf("CreateRequest with file %q succeeded", path)
			}
		}
		notFound(t, "a refused request", func() error { _, err := s.Request(ctx, prj, "COV-4"); return err })
	})

	t.Run("update a request", func(t *testing.T) {
		s := imported(t)
		page := []byte("# Start\n" + Anchor + Anchor + "Hello.\n")
		r, err := s.UpdateRequest(ctx, prj, "COV-1", 1, func(e *books.RequestEdit) error {
			if text, err := e.Read("help/start.md"); err != nil || string(text) != "# Start\n"+Anchor+"Hello.\n" {
				t.Errorf("Read(help/start.md) = %q, %v", text, err)
			}
			if _, err := e.Read("help/none.md"); !errors.Is(err, books.ErrNotFound) {
				t.Errorf("Read(help/none.md) = %v; want ErrNotFound", err)
			}
			e.Config = []byte("title: One, edited\n")
			e.Files = append(e.Files, books.File{Path: "help/one.md", Data: []byte("# One\n")})
			e.State = books.Proposed
			e.Pages = []books.File{{Path: "help/start.md", Data: page}}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if r.Version != 2 || r.State != books.Proposed || string(r.Config) != "title: One, edited\n" || len(r.Files) != 1 {
			t.Errorf("UpdateRequest = %+v; want version 2, proposed, the new fields", r)
		}
		if got := mustRequest(t)(s.Request(ctx, prj, "COV-1")); !books.SameRequest(got, r) {
			t.Errorf("Request = %+v; want %+v", got, r)
		}
		if f, _ := s.File(ctx, prj, "help", "start.md"); string(f.Data) != string(page) {
			t.Errorf("start.md = %q; want %q", f.Data, page)
		}
		if revs := revisions(t, s, prj, "help", "start.md"); len(revs) != 1 {
			t.Errorf("an anchor-only page write made a revision: %+v", revs)
		}

		// Each refusal changes nothing.
		for name, c := range map[string]struct {
			version int
			edit    func(*books.RequestEdit) error
			want    error
		}{
			"an older version":        {1, func(*books.RequestEdit) error { return nil }, books.ErrVersion},
			"the edit's error":        {2, func(*books.RequestEdit) error { return errBoom }, errBoom},
			"a move not listed":       {2, func(e *books.RequestEdit) error { e.State = books.Building; return nil }, books.ErrState},
			"a move to a final state": {2, func(e *books.RequestEdit) error { e.State = books.Removed; return nil }, books.ErrState},
			"a file outside the request": {2, func(e *books.RequestEdit) error {
				e.Files = []books.File{{Path: "../COV-2/request.yml", Data: []byte("x")}}
				return nil
			}, nil},
			"a page outside the books": {2, func(e *books.RequestEdit) error {
				e.Pages = []books.File{{Path: "help/../../evil.md", Data: []byte("x")}}
				return nil
			}, nil},
			"a book's book.yml": {2, func(e *books.RequestEdit) error {
				e.Pages = []books.File{{Path: "help/book.yml", Data: []byte("name: x\n")}}
				return nil
			}, nil},
			"an as-is change": {2, func(e *books.RequestEdit) error {
				e.Pages = []books.File{{Path: "help/start.md", Data: []byte("# Start\nBye.\n")}}
				return nil
			}, books.ErrAsIs},
			"a page it doesn't have": {2, func(e *books.RequestEdit) error {
				e.Pages = []books.File{{Path: "help/none.md", Data: []byte("x")}}
				return nil
			}, books.ErrNotFound},
		} {
			t.Run(name, func(t *testing.T) {
				_, err := s.UpdateRequest(ctx, prj, "COV-1", c.version, func(e *books.RequestEdit) error {
					e.Config = []byte("title: changed\n")
					return c.edit(e)
				})
				// A nil want is any error.
				if err == nil || c.want != nil && !errors.Is(err, c.want) {
					t.Errorf("UpdateRequest = %v; want %v", err, c.want)
				}
				if got := mustRequest(t)(s.Request(ctx, prj, "COV-1")); !books.SameRequest(got, r) {
					t.Errorf("Request = %+v; want it unchanged", got)
				}
				if f, _ := s.File(ctx, prj, "help", "start.md"); string(f.Data) != string(page) {
					t.Errorf("start.md = %q; want it unchanged", f.Data)
				}
			})
		}

		// Another request's request.yml, written with the edit.
		r, err = s.UpdateRequest(ctx, prj, "COV-1", 2, func(e *books.RequestEdit) error {
			if o, err := e.ReadRequest("COV-2"); err != nil || o.Version != 1 || o.State != books.Approved {
				t.Errorf("ReadRequest(COV-2) = %+v, %v; want it at version 1", o, err)
			}
			if _, err := e.ReadRequest("COV-9"); !errors.Is(err, books.ErrNotFound) {
				t.Errorf("ReadRequest(COV-9) = %v; want ErrNotFound", err)
			}
			e.Requests = []books.RequestConfig{{ID: "COV-2", Config: []byte("title: Two, edited\n")}}
			return nil
		})
		if err != nil || r.Version != 3 {
			t.Fatalf("UpdateRequest writing COV-2 = %+v, %v; want version 3", r, err)
		}
		if o := mustRequest(t)(s.Request(ctx, prj, "COV-2")); o.Version != 2 || string(o.Config) != "title: Two, edited\n" {
			t.Errorf("COV-2 = version %d, %q; want version 2 and its new request.yml", o.Version, o.Config)
		}
		for name, others := range map[string][]books.RequestConfig{
			"itself":          {{ID: "COV-1", Config: []byte("title: x\n")}},
			"one it lacks":    {{ID: "COV-9", Config: []byte("title: x\n")}},
			"one given twice": {{ID: "COV-2", Config: []byte("title: x\n")}, {ID: "COV-2", Config: []byte("title: y\n")}},
		} {
			if _, err := s.UpdateRequest(ctx, prj, "COV-1", 3, func(e *books.RequestEdit) error { e.Requests = others; return nil }); err == nil {
				t.Errorf("UpdateRequest writing %s succeeded", name)
			}
		}
		if o := mustRequest(t)(s.Request(ctx, prj, "COV-2")); o.Version != 2 {
			t.Errorf("COV-2 after refused writes = version %d; want 2", o.Version)
		}

		// A request that isn't open takes no edit, nor is it written as another.
		mustRequest(t)(s.Remove(ctx, prj, "COV-2", nil, nil))
		if _, err := s.UpdateRequest(ctx, prj, "COV-1", 3, func(e *books.RequestEdit) error {
			e.Requests = []books.RequestConfig{{ID: "COV-2", Config: []byte("title: x\n")}}
			return nil
		}); !errors.Is(err, books.ErrState) {
			t.Errorf("UpdateRequest writing a removed request = %v; want ErrState", err)
		}
		if _, err := s.UpdateRequest(ctx, prj, "COV-2", 1, func(*books.RequestEdit) error { return nil }); !errors.Is(err, books.ErrState) {
			t.Errorf("UpdateRequest of a removed request = %v; want ErrState", err)
		}
	})

	t.Run("move a request", func(t *testing.T) {
		s := imported(t)
		mustRequest(t)(s.CreateRequest(ctx, prj, books.Request{ID: "COV-3", Config: []byte("title: x\n")}))
		for _, step := range []struct {
			to books.State
			ok bool
		}{
			{books.Approved, false}, {books.Proposed, true}, {books.Draft, false}, {books.Approved, true},
			{books.Building, true}, {books.Proposed, false},
			// Only Apply and Remove make a request final.
			{books.Applied, false}, {books.Removed, false},
		} {
			r, err := s.SetRequestState(ctx, prj, "COV-3", step.to)
			switch {
			case step.ok && (err != nil || r.State != step.to):
				t.Errorf("SetRequestState(%s) = %+v, %v; want it moved", step.to, r, err)
			case !step.ok && !errors.Is(err, books.ErrState):
				t.Errorf("SetRequestState(%s) = %v; want ErrState", step.to, err)
			}
		}
		if r := mustRequest(t)(s.Request(ctx, prj, "COV-3")); r.State != books.Building || r.Version != 1 {
			t.Errorf("Request = %+v; want building, version 1", r)
		}
	})

	t.Run("apply a request", func(t *testing.T) {
		s := imported(t)
		writes := []books.Write{
			{Path: "help/start.md", Data: []byte("# Start\nHello, world.\n")},
			{Path: "help/nav.md", Data: []byte("- [Start](start.md)\n" + Anchor)},
			{Path: "help/new.md", Data: []byte("# New\n")},
			{Path: "help/img/a.png", Remove: true},
		}

		// Refusals change nothing.
		mustRequest(t)(s.CreateRequest(ctx, prj, books.Request{ID: "COV-3", Config: []byte("title: x\n")}))
		if _, err := s.Apply(ctx, prj, "COV-3", writes, "m1"); !errors.Is(err, books.ErrState) {
			t.Errorf("Apply of a draft = %v; want ErrState", err)
		}
		bad := append([]books.Write{{Path: "manual/x.md", Data: []byte("x")}}, writes...)
		if _, err := s.Apply(ctx, prj, "COV-2", bad, "m1"); !errors.Is(err, books.ErrNotFound) {
			t.Errorf("Apply into a book it doesn't have = %v; want ErrNotFound", err)
		}
		for _, path := range []string{"start.md", "help/book.yml", "help/../evil.md", "help/./x.md", "help//x.md", "../x.md", "/help/x.md"} {
			if _, err := s.Apply(ctx, prj, "COV-2", []books.Write{{Path: path, Data: []byte("x")}}, "m1"); err == nil {
				t.Errorf("Apply of %q succeeded", path)
			}
		}
		if fs, _ := s.Files(ctx, prj, "help"); len(fs) != 4 {
			t.Errorf("help's files after refusals = %+v; want the four imported", fs)
		}
		if r := mustRequest(t)(s.Request(ctx, prj, "COV-2")); r.State != books.Approved {
			t.Errorf("COV-2 after refusals = %s; want approved", r.State)
		}
		if revs := revisions(t, s, prj, "help", "start.md"); len(revs) != 1 {
			t.Errorf("start.md's revisions after refusals = %+v; want one", revs)
		}

		r, err := s.Apply(ctx, prj, "COV-2", writes, "m1")
		if err != nil {
			t.Fatal(err)
		}
		if r.State != books.Applied {
			t.Errorf("Apply = %+v; want applied", r)
		}
		revs := revisions(t, s, prj, "help", "start.md")
		if len(revs) != 2 || revs[1].N != 2 || revs[1].Request != "COV-2" || revs[1].Commit != "m1" || revs[1].At.IsZero() || string(revs[1].Data) != "# Start\nHello, world.\n" {
			t.Errorf("start.md's revisions = %+v; want a second, by COV-2 at m1", revs)
		}
		if revs := revisions(t, s, prj, "help", "nav.md"); len(revs) != 1 {
			t.Errorf("nav.md's revisions = %+v; an anchor makes none", revs)
		}
		if f, _ := s.File(ctx, prj, "help", "nav.md"); string(f.Data) != string(writes[1].Data) {
			t.Errorf("nav.md = %q; want the written text", f.Data)
		}
		if revs := revisions(t, s, prj, "help", "new.md"); len(revs) != 1 || revs[0].Request != "COV-2" || revs[0].Commit != "m1" {
			t.Errorf("new.md's revisions = %+v; want its first, by COV-2", revs)
		}
		notFound(t, "a removed file", func() error { _, err := s.File(ctx, prj, "help", "img/a.png"); return err })
		notFound(t, "a removed file's revisions", func() error { _, err := s.Revisions(ctx, prj, "help", "img/a.png"); return err })
		if _, err := s.Apply(ctx, prj, "COV-2", nil, "m2"); !errors.Is(err, books.ErrState) {
			t.Errorf("Apply again = %v; want ErrState", err)
		}

		// Apply with nothing merged records no commit.
		mustRequest(t)(s.SetRequestState(ctx, prj, "COV-1", books.Building))
		if _, err := s.Apply(ctx, prj, "COV-1", []books.Write{{Path: "help/new.md", Data: []byte("# New, again\n")}}, ""); err != nil {
			t.Fatal(err)
		}
		if revs := revisions(t, s, prj, "help", "new.md"); len(revs) != 2 || revs[1].Request != "COV-1" || revs[1].Commit != "" {
			t.Errorf("new.md's revisions = %+v; want a second, by COV-1 with no commit", revs)
		}
	})

	t.Run("remove a request", func(t *testing.T) {
		s := imported(t)
		stripped := []books.File{{Path: "help/start.md", Data: []byte("# Start\nHello.\n")}}
		if _, err := s.Remove(ctx, prj, "COV-1", []books.File{{Path: "help/start.md", Data: []byte("# Gone\n")}}, nil); !errors.Is(err, books.ErrAsIs) {
			t.Errorf("Remove with an as-is change = %v; want ErrAsIs", err)
		}
		if _, err := s.Remove(ctx, prj, "COV-1", []books.File{{Path: "help/book.yml", Data: []byte("name: x\n")}}, nil); err == nil {
			t.Error("Remove writing help/book.yml succeeded")
		}
		if r := mustRequest(t)(s.Request(ctx, prj, "COV-1")); r.State != books.Approved {
			t.Errorf("COV-1 after a refused Remove = %s; want approved", r.State)
		}
		r, err := s.Remove(ctx, prj, "COV-1", stripped, nil)
		if err != nil || r.State != books.Removed {
			t.Fatalf("Remove = %+v, %v; want removed", r, err)
		}
		if f, _ := s.File(ctx, prj, "help", "start.md"); string(f.Data) != string(stripped[0].Data) {
			t.Errorf("start.md = %q; want its anchors stripped", f.Data)
		}
		if revs := revisions(t, s, prj, "help", "start.md"); len(revs) != 1 {
			t.Errorf("Remove made a revision: %+v", revs)
		}
		if _, err := s.Remove(ctx, prj, "COV-1", nil, nil); !errors.Is(err, books.ErrState) {
			t.Errorf("Remove again = %v; want ErrState", err)
		}
		// Remove writes the other requests its anchors were in.
		mustRequest(t)(s.CreateRequest(ctx, prj, books.Request{ID: "COV-3", Config: []byte("title: Three\n")}))
		if _, err := s.Remove(ctx, prj, "COV-3", nil, []books.RequestConfig{{ID: "COV-1", Config: []byte("title: x\n")}}); !errors.Is(err, books.ErrState) {
			t.Errorf("Remove writing a removed request = %v; want ErrState", err)
		}
		if _, err := s.Remove(ctx, prj, "COV-3", nil, []books.RequestConfig{{ID: "COV-2", Config: []byte("title: Two, stripped\n")}}); err != nil {
			t.Fatal(err)
		}
		if o := mustRequest(t)(s.Request(ctx, prj, "COV-2")); o.Version != 2 || string(o.Config) != "title: Two, stripped\n" {
			t.Errorf("COV-2 = version %d, %q; want version 2 and its new request.yml", o.Version, o.Config)
		}
		if _, err := s.Remove(ctx, prj, "COV-1", nil, nil); !errors.Is(err, books.ErrState) {
			t.Errorf("Remove again = %v; want ErrState", err)
		}
		// The record stays for its history.
		if rs, _ := s.Requests(ctx, prj); len(rs) != 3 {
			t.Errorf("Requests = %+v; want all three", rs)
		}
	})

	t.Run("convert", func(t *testing.T) {
		s := imported(t)
		mustRequest(t)(s.SetRequestState(ctx, prj, "COV-1", books.Proposed))
		page := []books.File{{Path: "help/start.md", Data: []byte("# Start\n" + Anchor + Anchor + "Hello.\n")}}
		two := books.Request{ID: "COV-2", Config: []byte("title: Two, converted\n"), Files: []books.File{{Path: "help/new.md", Data: []byte("# New, converted\n")}}}
		states := map[string]status.Request{"COV-1": {Ready: true}}
		if err := s.Convert(ctx, prj, []books.File{{Path: "help/gone.md", Data: []byte("# Gone\n")}}, nil, nil, nil); !errors.Is(err, books.ErrNotFound) {
			t.Errorf("Convert of a page it doesn't have = %v; want ErrNotFound", err)
		}
		if err := s.Convert(ctx, prj, nil, []books.Request{{ID: "COV-9", Config: []byte("title: x\n")}}, nil, nil); !errors.Is(err, books.ErrNotFound) {
			t.Errorf("Convert of a request it doesn't have = %v; want ErrNotFound", err)
		}
		if err := s.Convert(ctx, prj, page, []books.Request{two}, []books.Finding{{Level: "decision", Code: "stale", Request: "COV-2"}}, states); err != nil {
			t.Fatal(err)
		}
		if f, _ := s.File(ctx, prj, "help", "start.md"); string(f.Data) != string(page[0].Data) {
			t.Errorf("start.md = %q; want %q", f.Data, page[0].Data)
		}
		if revs := revisions(t, s, prj, "help", "start.md"); len(revs) != 1 {
			t.Errorf("Convert made a revision: %+v", revs)
		}
		got := mustRequest(t)(s.Request(ctx, prj, "COV-2"))
		if string(got.Config) != "title: Two, converted\n" || len(got.Files) != 1 || string(got.Files[0].Data) != "# New, converted\n" ||
			got.State != books.Approved || got.Version != 1 || got.Check != nil || len(got.Findings) != 1 {
			t.Errorf("COV-2 = %+v; want its new request.yml and files, as it was otherwise, with the new Check", got)
		}
		if one := mustRequest(t)(s.Request(ctx, prj, "COV-1")); one.State != books.Proposed || one.Version != 1 || one.Check == nil || !one.Check.Ready {
			t.Errorf("COV-1 = %+v; want proposed at version 1, ready", one)
		}
		// A page may change its as-is text only by the conversion's escapes,
		// and gets a revision for them, with no request.
		if err := s.Convert(ctx, prj, []books.File{{Path: "help/start.md", Data: []byte("# Gone\n")}}, nil, nil, states); !errors.Is(err, books.ErrAsIs) {
			t.Errorf("Convert with an as-is change = %v; want ErrAsIs", err)
		}
		escaped := "# Start\nHello \\:mf-ins[x]{req=X-1}.\n"
		s2 := newStore(t)
		set := fixture("c1")
		set.Books[0].Files[2].Data = []byte("# Start\nHello :mf-ins[x]{req=X-1}.\n")
		replace(t, s2, prj, set, true)
		if err := s2.Convert(ctx, prj, []books.File{{Path: "help/start.md", Data: []byte(escaped)}}, nil, nil, nil); err != nil {
			t.Fatal(err)
		}
		if revs := revisions(t, s2, prj, "help", "start.md"); len(revs) != 2 || revs[1].Request != "" || string(revs[1].Data) != escaped {
			t.Errorf("revisions = %+v; want a second, with no request", revs)
		}
	})

	t.Run("copy cursors", func(t *testing.T) {
		s := imported(t)
		if got, err := s.CopyCursor(ctx, prj, "help acme/app docs/help"); err != nil || got != "" {
			t.Fatalf("CopyCursor = %q, %v; want none", got, err)
		}
		for _, c := range []string{"c1", "c2"} {
			if err := s.SetCopyCursor(ctx, prj, "help acme/app docs/help", c); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.SetCopyCursor(ctx, prj, "guide", "c9"); err != nil {
			t.Fatal(err)
		}
		// An import leaves the cursors alone.
		replace(t, s, prj, fixture("c3"), false)
		if got, err := s.CopyCursor(ctx, prj, "help acme/app docs/help"); err != nil || got != "c2" {
			t.Errorf("CopyCursor = %q, %v; want c2", got, err)
		}
		if got, _ := s.CopyCursor(ctx, prj, "guide"); got != "c9" {
			t.Errorf("CopyCursor(guide) = %q; want c9", got)
		}
	})

	t.Run("set the Check result", func(t *testing.T) {
		s := imported(t)
		findings := []books.Finding{
			{Level: "error", Code: "stale", Request: "COV-1", File: "metafore/requests/COV-1/request.yml", Line: 3, Message: "stale"},
			{Level: "info", Code: "map-uncovered-page", File: books.MapFile, Line: 1, Message: "uncovered"},
		}
		states := map[string]status.Request{"COV-1": {BlockedBy: []string{"COV-9"}}, "COV-404": {Ready: true}}
		if err := s.SetCheck(ctx, prj, findings, states); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Findings(ctx, prj); err != nil || !reflect.DeepEqual(got, findings) {
			t.Errorf("Findings = %+v, %v; want %+v", got, err, findings)
		}
		r1 := mustRequest(t)(s.Request(ctx, prj, "COV-1"))
		if r1.Check == nil || !reflect.DeepEqual(r1.Check.BlockedBy, []string{"COV-9"}) || !reflect.DeepEqual(r1.Findings, findings[:1]) {
			t.Errorf("COV-1 = %+v; want its state and its finding", r1)
		}
		rs, _ := s.Requests(ctx, prj)
		if len(rs) != 2 || !reflect.DeepEqual(rs[0].Findings, findings[:1]) || rs[1].Check != nil || len(rs[1].Findings) != 0 {
			t.Errorf("Requests = %+v; want COV-1's finding, and COV-2 with no state", rs)
		}
		// An import leaves the findings alone.
		set := fixture("c2")
		set.Requests[1].Check = r1.Check
		replace(t, s, prj, set, true)
		if got, _ := s.Findings(ctx, prj); !reflect.DeepEqual(got, findings) {
			t.Errorf("Findings after an import = %+v; want them kept", got)
		}
		if err := s.SetCheck(ctx, prj, nil, nil); err != nil {
			t.Fatal(err)
		}
		if got, _ := s.Findings(ctx, prj); len(got) != 0 {
			t.Errorf("Findings = %+v; want none", got)
		}
		if r := mustRequest(t)(s.Request(ctx, prj, "COV-1")); r.Check != nil || len(r.Findings) != 0 {
			t.Errorf("COV-1 = %+v; want no state or findings", r)
		}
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
