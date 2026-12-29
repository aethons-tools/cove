package bookstest

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// Stores is a store that holds both models: the marks books.Store and the
// block model's books.TreeStore.
type Stores interface {
	books.Store
	books.TreeStore
}

// TreeFixture is a small project on the block model: two books (help, and
// architecture with the label arch/), three pages, one file, and two
// requests (COV-1 approved with a text and an insert edit, COV-2 applied).
// Node ids run up to n1z, base 36 for 71; two nav entries have ids n30 and
// n31. Each call gives a fresh copy.
func TreeFixture() ([]books.TreeBook, []tree.Page, []books.File, []books.TreeRequest) {
	bs := []books.TreeBook{
		{Folder: "help", Name: "help", Title: "Help", Nav: []books.NavEntry{
			{Page: "p1", Title: "Start"},
			{ID: "n30", Title: "Usage", Children: []books.NavEntry{{ID: "n31", Page: "p2"}}},
			{URL: "https://example.com", Title: "Elsewhere"},
		}},
		{Folder: "architecture", Name: "architecture", Title: "Architecture", Public: true,
			Nav: []books.NavEntry{{Page: "p3"}}},
	}
	ps := []tree.Page{
		{ID: "p1", Book: "help", Title: "Start",
			Doc: treeDoc(treeNode(tree.TypeHeading, "n1", map[string]any{"level": 1}, treeText("Start")),
				treeNode(tree.TypeParagraph, "n5", nil, treeText("Hello.")))},
		{ID: "p2", Book: "help", Title: "Run",
			Front: []tree.Field{{Key: "summary", Value: "How to run"}},
			Doc: treeDoc(treeNode(tree.TypeHeading, "n2", map[string]any{"level": 1}, treeText("Run")),
				treeNode(tree.TypeHeading, "n3", map[string]any{"level": 2, "number": "1.1"}, treeText("Steps")),
				treeNode(tree.TypeParagraph, "n6", nil, treeText("Go.")))},
		{ID: "p3", Book: "architecture", Title: "Architecture",
			Doc: treeDoc(treeNode(tree.TypeHeading, "n4", map[string]any{"level": 1}, treeText("Architecture")))},
	}
	fs := []books.File{{Path: "help/images/a.png", Data: []byte{0x89, 'P', 'N', 'G'}}}
	finding := books.Finding{Level: "warning", Code: "dead-link", Request: "COV-1", File: "", Page: "p1", Node: "n5", Message: "a link"}
	rs := []books.TreeRequest{
		{ID: "COV-1", Unit: "wrk_1", Title: "One", Changelog: "Changes one", Base: 1, State: books.Approved, Version: 1, Author: "user:ada",
			Edits: []tree.Edit{
				{Op: tree.OpText, Page: "p1", Node: "n5", Was: []*tree.Node{treeText("Hello.")}, Now: []*tree.Node{treeText("Hello, world.")}},
				{Op: tree.OpInsert, Page: "p1", Parent: "", After: "n5", Content: treeNode(tree.TypeParagraph, "n1z", nil, treeText("More."))},
			},
			Check:    &status.Request{Ready: true, Conflicts: []string{}, Stale: []status.Stale{}, BlockedBy: []string{}, NotAfter: []string{}, DeadLinks: []string{"a link"}},
			Findings: []books.Finding{finding}},
		{ID: "COV-2", Unit: "wrk_2", Title: "Two", Base: 1, State: books.Applied, Version: 1, Applied: time.Date(2026, 12, 1, 10, 0, 0, 123000, time.UTC)},
	}
	return bs, ps, fs, rs
}

func treeText(s string) *tree.Node { return &tree.Node{Type: tree.TypeText, Text: s} }

func treeDoc(kids ...*tree.Node) *tree.Node { return &tree.Node{Type: tree.TypeDoc, Content: kids} }

func treeNode(typ, id string, attrs map[string]any, kids ...*tree.Node) *tree.Node {
	a := map[string]any{"id": id}
	for k, v := range attrs {
		a[k] = v
	}
	return &tree.Node{Type: typ, Attrs: a, Content: kids}
}

// RunTree is the books.TreeStore contract: the stores newStore returns are
// each fresh and empty, and take a page's as-is text from AsIs.
func RunTree(t *testing.T, newStore func(t *testing.T) Stores) {
	ctx := context.Background()
	const prj = "prj_a"

	// marks is a store with fixture("c1") imported.
	marks := func(t *testing.T) Stores {
		t.Helper()
		s := newStore(t)
		replace(t, s, prj, fixture("c1"), true)
		return s
	}
	// switched is a marks store switched to TreeFixture, after change edits it.
	switched := func(t *testing.T, change func([]books.TreeRequest)) Stores {
		t.Helper()
		s := marks(t)
		bs, ps, fs, rs := TreeFixture()
		if change != nil {
			change(rs)
		}
		if err := s.SwitchToTree(ctx, prj, bs, ps, fs, rs, nil); err != nil {
			t.Fatalf("SwitchToTree: %v", err)
		}
		return s
	}
	created := func(t *testing.T) Stores {
		t.Helper()
		s := newStore(t)
		if err := s.CreateBookSet(ctx, prj); err != nil {
			t.Fatalf("CreateBookSet: %v", err)
		}
		return s
	}

	t.Run("tree reads on no project", func(t *testing.T) {
		s := newStore(t)
		for name, f := range map[string]func() error{
			"Model":        func() error { _, err := s.Model(ctx, prj); return err },
			"TreeBooks":    func() error { _, err := s.TreeBooks(ctx, prj); return err },
			"TreePages":    func() error { _, err := s.TreePages(ctx, prj, "help"); return err },
			"TreePage":     func() error { _, err := s.TreePage(ctx, prj, "p1"); return err },
			"AsIsRevision": func() error { _, err := s.AsIsRevision(ctx, prj); return err },
			"TreeRequests": func() error { _, err := s.TreeRequests(ctx, prj); return err },
			"TreeSpec":     func() error { _, err := s.TreeSpec(ctx, prj, "wrk_1"); return err },
			"TreeFindings": func() error { _, err := s.TreeFindings(ctx, prj); return err },
			"NextIDs":      func() error { _, err := s.NextIDs(ctx, prj, 1); return err },
		} {
			notFound(t, name, f)
		}
	})

	t.Run("an imported project is on marks", func(t *testing.T) {
		s := marks(t)
		if m, err := s.Model(ctx, prj); err != nil || m != books.ModelMarks {
			t.Errorf("Model = %q, %v; want marks", m, err)
		}
		for name, f := range map[string]func() error{
			"TreeBooks":    func() error { _, err := s.TreeBooks(ctx, prj); return err },
			"TreePages":    func() error { _, err := s.TreePages(ctx, prj, "help"); return err },
			"TreeRequests": func() error { _, err := s.TreeRequests(ctx, prj); return err },
			"PutBook":      func() error { return s.PutBook(ctx, prj, books.TreeBook{Folder: "help", Name: "help"}) },
			"NextIDs":      func() error { _, err := s.NextIDs(ctx, prj, 1); return err },
			"CreateTreeRequest": func() error {
				_, err := s.CreateTreeRequest(ctx, prj, books.TreeRequest{ID: "COV-9", Unit: "wrk_9"})
				return err
			},
			"SetTreeCheck": func() error { return s.SetTreeCheck(ctx, prj, nil, nil) },
			"ApplyTree":    func() error { _, err := s.ApplyTree(ctx, prj, "COV-1", nil, nil, nil); return err },
		} {
			wantErr(t, name, f(), books.ErrModel)
		}
	})

	t.Run("create a book set", func(t *testing.T) {
		s := newStore(t)
		if err := s.CreateBookSet(ctx, prj); err != nil {
			t.Fatal(err)
		}
		if m, err := s.Model(ctx, prj); err != nil || m != books.ModelTree {
			t.Errorf("Model = %q, %v; want tree", m, err)
		}
		if rev, err := s.AsIsRevision(ctx, prj); err != nil || rev != 0 {
			t.Errorf("AsIsRevision = %d, %v; want 0", rev, err)
		}
		// An empty list reads back as nil (same can't tell nil from empty).
		if bs, err := s.TreeBooks(ctx, prj); err != nil || bs != nil {
			t.Errorf("TreeBooks = %#v, %v; want nil", bs, err)
		}
		if c, err := s.Commit(ctx, prj); err != nil || c != "" {
			t.Errorf("Commit = %q, %v; want none", c, err)
		}
		wantErr(t, "a second CreateBookSet", s.CreateBookSet(ctx, prj), books.ErrExists)

		m := marks(t)
		wantErr(t, "CreateBookSet on an imported project", m.CreateBookSet(ctx, prj), books.ErrExists)
		if got, err := m.Model(ctx, prj); err != nil || got != books.ModelMarks {
			t.Errorf("Model = %q, %v; want marks", got, err)
		}
	})

	t.Run("put a book", func(t *testing.T) {
		s := created(t)
		help := books.TreeBook{Folder: "help", Name: "help", Title: "Help"}
		if err := s.PutBook(ctx, prj, help); err != nil {
			t.Fatal(err)
		}
		same(t, "TreeBooks", mustTreeBooks(t, s), []books.TreeBook{help})
		if ps, err := s.TreePages(ctx, prj, "help"); err != nil || ps != nil {
			t.Errorf("TreePages(help) = %#v, %v; want nil", ps, err)
		}
		if fs, err := s.TreeFiles(ctx, prj, "help"); err != nil || fs != nil {
			t.Errorf("TreeFiles(help) = %#v, %v; want nil", fs, err)
		}
		help.Title = "Help two"
		if err := s.PutBook(ctx, prj, help); err != nil {
			t.Fatal(err)
		}
		same(t, "TreeBooks after a replace", mustTreeBooks(t, s), []books.TreeBook{help})

		for name, b := range map[string]books.TreeBook{
			"a folder that isn't one name": {Folder: "a/b", Name: "x"},
			"no name":                      {Folder: "other"},
			"a nav naming a missing page":  {Folder: "other", Name: "x", Nav: []books.NavEntry{{Page: "p9"}}},
		} {
			wantErr(t, name, s.PutBook(ctx, prj, b), books.ErrInvalid)
		}
		same(t, "TreeBooks after the refusals", mustTreeBooks(t, s), []books.TreeBook{help})
	})

	t.Run("ids", func(t *testing.T) {
		s := created(t)
		for _, c := range []struct {
			n    int
			want []string
		}{{3, []string{"n1", "n2", "n3"}}, {1, []string{"n4"}}} {
			ids, err := s.NextIDs(ctx, prj, c.n)
			if err != nil || !slices.Equal(ids, c.want) {
				t.Errorf("NextIDs(%d) = %v, %v; want %v", c.n, ids, err, c.want)
			}
		}
		for _, n := range []int{0, 10001} {
			_, err := s.NextIDs(ctx, prj, n)
			wantErr(t, "NextIDs", err, books.ErrInvalid)
		}
	})

	t.Run("switch", func(t *testing.T) {
		s := marks(t)
		wantCommit, wantPages := "c1", mustPages(t, s, "help")
		bs, ps, fs, rs := TreeFixture()
		if err := s.SwitchToTree(ctx, prj, bs, ps, fs, rs, nil); err != nil {
			t.Fatal(err)
		}
		if m, err := s.Model(ctx, prj); err != nil || m != books.ModelTree {
			t.Errorf("Model = %q, %v; want tree", m, err)
		}
		if rev, err := s.AsIsRevision(ctx, prj); err != nil || rev != 1 {
			t.Errorf("AsIsRevision = %d, %v; want 1", rev, err)
		}
		same(t, "TreeBooks", mustTreeBooks(t, s), []books.TreeBook{bs[1], bs[0]})
		got, err := s.TreePages(ctx, prj, "help")
		if err != nil {
			t.Fatal(err)
		}
		same(t, "TreePages(help)", got, ps[:2])
		p3, err := s.TreePage(ctx, prj, "p3")
		if err != nil {
			t.Fatal(err)
		}
		same(t, "TreePage(p3)", p3, ps[2])
		files, err := s.TreeFiles(ctx, prj, "help")
		if err != nil {
			t.Fatal(err)
		}
		same(t, "TreeFiles(help)", files, []books.File{{Path: "images/a.png", Data: fs[0].Data}})
		reqs, err := s.TreeRequests(ctx, prj)
		if err != nil {
			t.Fatal(err)
		}
		same(t, "TreeRequests", reqs, rs)
		spec, err := s.TreeSpec(ctx, prj, "wrk_1")
		if err != nil {
			t.Fatal(err)
		}
		same(t, "TreeSpec(wrk_1)", spec, rs[0])
		fnd, err := s.TreeFindings(ctx, prj)
		if err != nil {
			t.Fatal(err)
		}
		same(t, "TreeFindings", fnd, rs[0].Findings)

		// The marks rows are the rollback: still there, and read-only.
		if c, err := s.Commit(ctx, prj); err != nil || c != wantCommit {
			t.Errorf("Commit = %q, %v; want %s", c, err, wantCommit)
		}
		same(t, "Pages(help)", mustPages(t, s, "help"), wantPages)
		wantErr(t, "Replace", func() error { _, err := s.Replace(ctx, prj, fixture("c2")); return err }(), books.ErrModel)
		// The map is shared by both models.
		m := mustMap(t, s)
		if _, err := s.SetMap(ctx, prj, []byte("title: Other\ndistricts: []\n"), m.Version); err != nil {
			t.Errorf("SetMap: %v; want it to stand", err)
		}
		wantErr(t, "a second SwitchToTree", s.SwitchToTree(ctx, prj, bs, ps, fs, rs, nil), books.ErrModel)
	})

	t.Run("ids after a switch", func(t *testing.T) {
		s := switched(t, nil)
		_, ps, _, rs := TreeFixture()
		ids, err := s.NextIDs(ctx, prj, 1)
		if err != nil || len(ids) != 1 {
			t.Fatalf("NextIDs = %v, %v; want one", ids, err)
		}
		top := books.MaxTreeID(ps, rs)
		if n, ok := books.ParseTreeID(ids[0]); !ok || n <= top || top != 71 {
			t.Errorf("NextIDs = %v (max id %d); want an id above 71", ids, top)
		}
	})

	t.Run("a bad switch changes nothing", func(t *testing.T) {
		for _, c := range []struct {
			name   string
			change func([]tree.Page, []books.TreeRequest) ([]tree.Page, []books.TreeRequest)
			want   error
		}{
			{"a page id twice", func(ps []tree.Page, rs []books.TreeRequest) ([]tree.Page, []books.TreeRequest) {
				dup := ps[0]
				dup.Doc = treeDoc()
				return append(ps, dup), rs
			}, books.ErrInvalid},
			{"two requests on one unit", func(ps []tree.Page, rs []books.TreeRequest) ([]tree.Page, []books.TreeRequest) {
				rs[1].Unit = rs[0].Unit
				return ps, rs
			}, books.ErrExists},
		} {
			t.Run(c.name, func(t *testing.T) {
				s := marks(t)
				bs, ps, fs, rs := TreeFixture()
				ps, rs = c.change(ps, rs)
				wantErr(t, "SwitchToTree", s.SwitchToTree(ctx, prj, bs, ps, fs, rs, nil), c.want)
				if m, err := s.Model(ctx, prj); err != nil || m != books.ModelMarks {
					t.Errorf("Model = %q, %v; want marks", m, err)
				}
				_, err := s.TreeBooks(ctx, prj)
				wantErr(t, "TreeBooks", err, books.ErrModel)
			})
		}
		s := newStore(t)
		bs, ps, fs, rs := TreeFixture()
		notFound(t, "SwitchToTree on no project", func() error { return s.SwitchToTree(ctx, prj, bs, ps, fs, rs, nil) })
	})

	t.Run("tree requests", func(t *testing.T) {
		s := created(t)
		want := books.TreeRequest{ID: "COV-5", Unit: "wrk_5", Title: "Five", Author: "user:ada", Applied: time.Unix(100, 0).UTC()}
		r, err := s.CreateTreeRequest(ctx, prj, want)
		if err != nil {
			t.Fatal(err)
		}
		if r.State != books.Draft || r.Version != 1 || r.Author != "user:ada" || r.Standing || !r.Applied.IsZero() || r.Check != nil || r.Findings != nil {
			t.Errorf("CreateTreeRequest = %+v; want a draft at v1 by user:ada", r)
		}
		_, err = s.CreateTreeRequest(ctx, prj, want)
		wantErr(t, "a duplicate id", err, books.ErrExists)
		_, err = s.CreateTreeRequest(ctx, prj, books.TreeRequest{ID: "COV-6", Unit: "wrk_5"})
		wantErr(t, "a second request on a unit", err, books.ErrExists)
		notFound(t, "TreeSpec of no unit", func() error { _, err := s.TreeSpec(ctx, prj, ""); return err })
		if got, err := s.TreeSpec(ctx, prj, "wrk_5"); err != nil || got.ID != "COV-5" {
			t.Errorf("TreeSpec = %+v, %v; want COV-5", got, err)
		}

		edits := []tree.Edit{{Op: tree.OpText, Page: "p1", Node: "n5", Was: []*tree.Node{treeText("a")}, Now: []*tree.Node{treeText("b")}}}
		r, err = s.UpdateTreeRequest(ctx, prj, "COV-5", 1, func(r *books.TreeRequest) error {
			r.Title, r.Edits = "Five, again", edits
			return nil
		})
		if err != nil || r.Version != 2 || r.Title != "Five, again" {
			t.Fatalf("UpdateTreeRequest = %+v, %v; want v2 and the new title", r, err)
		}
		same(t, "Edits", r.Edits, edits)
		_, err = s.UpdateTreeRequest(ctx, prj, "COV-5", 1, func(r *books.TreeRequest) error { r.Title = "stale"; return nil })
		wantErr(t, "an older version", err, books.ErrVersion)
		_, err = s.UpdateTreeRequest(ctx, prj, "COV-5", 2, func(r *books.TreeRequest) error { r.Title = "boom"; return errBoom })
		wantErr(t, "the edit's own error", err, errBoom)
		if got, err := s.TreeRequest(ctx, prj, "COV-5"); err != nil || got.Version != 2 || got.Title != "Five, again" {
			t.Errorf("TreeRequest = %+v, %v; want v2 unchanged", got, err)
		}

		// Changes to what the store owns are dropped.
		r, err = s.UpdateTreeRequest(ctx, prj, "COV-5", 2, func(r *books.TreeRequest) error {
			r.Title = "Five, thrice"
			r.ID, r.Unit, r.Version, r.Author, r.Standing, r.Applied = "COV-X", "wrk_x", 99, "user:eve", true, time.Unix(100, 0).UTC()
			r.Check = &status.Request{Ready: true}
			r.Findings = []books.Finding{{Level: "error", Request: "COV-5"}}
			return nil
		})
		if err != nil || r.Version != 3 || r.Title != "Five, thrice" || r.ID != "COV-5" || r.Unit != "wrk_5" || r.Author != "user:ada" || r.Standing || !r.Applied.IsZero() || r.Check != nil || r.Findings != nil {
			t.Errorf("UpdateTreeRequest = %+v, %v; want only the title changed, at v3", r, err)
		}

		r, err = s.UpdateTreeRequest(ctx, prj, "COV-5", 3, func(r *books.TreeRequest) error { r.State = books.Proposed; return nil })
		if err != nil || r.State != books.Proposed || r.Version != 4 {
			t.Errorf("an edit to Proposed = %+v, %v; want it to stand at v4", r, err)
		}
		_, err = s.UpdateTreeRequest(ctx, prj, "COV-5", 4, func(r *books.TreeRequest) error { r.State = books.Applied; return nil })
		wantErr(t, "an edit to Applied", err, books.ErrState)

		r, err = s.SetTreeRequestState(ctx, prj, "COV-5", books.Approved)
		if err != nil || r.State != books.Approved || r.Version != 4 {
			t.Errorf("SetTreeRequestState = %+v, %v; want Approved at v4", r, err)
		}
		for _, to := range []books.State{books.Draft, books.Applied} {
			_, err = s.SetTreeRequestState(ctx, prj, "COV-5", to)
			wantErr(t, "a move to "+string(to), err, books.ErrState)
		}

		sw := switched(t, nil)
		_, err = sw.UpdateTreeRequest(ctx, prj, "COV-2", 1, func(r *books.TreeRequest) error { r.Title = "late"; return nil })
		wantErr(t, "editing an applied request", err, books.ErrState)
	})

	t.Run("remove", func(t *testing.T) {
		s := switched(t, nil)
		if _, err := s.CreateTreeRequest(ctx, prj, books.TreeRequest{ID: "COV-8", Unit: "wrk_8"}); err != nil {
			t.Fatal(err)
		}
		r, err := s.SetTreeRequestState(ctx, prj, "COV-8", books.Removed)
		if err != nil || r.State != books.Removed {
			t.Errorf("SetTreeRequestState(Removed) = %+v, %v; want Removed", r, err)
		}
		_, err = s.SetTreeRequestState(ctx, prj, "COV-8", books.Removed)
		wantErr(t, "removing a removed request", err, books.ErrState)
		_, err = s.UpdateTreeRequest(ctx, prj, "COV-8", 1, func(r *books.TreeRequest) error { r.Title = "late"; return nil })
		wantErr(t, "editing a removed request", err, books.ErrState)
	})

	t.Run("apply", func(t *testing.T) {
		s := switched(t, nil)
		_, ps, _, _ := TreeFixture()
		draft, err := s.CreateTreeRequest(ctx, prj, books.TreeRequest{ID: "COV-9", Unit: "wrk_9"})
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.ApplyTree(ctx, prj, draft.ID, nil, nil, nil)
		wantErr(t, "ApplyTree on a draft", err, books.ErrState)
		if rev, _ := s.AsIsRevision(ctx, prj); rev != 1 {
			t.Errorf("AsIsRevision = %d after a refused landing; want 1", rev)
		}

		p1 := ps[0]
		p1.Doc = treeDoc(treeNode(tree.TypeHeading, "n1", map[string]any{"level": 1}, treeText("Start")),
			treeNode(tree.TypeParagraph, "n5", nil, treeText("Hello, world.")))
		img := books.File{Path: "help/images/b.png", Data: []byte{0x89, 'P', 'N', 'G', 'B'}}
		before := time.Now().Add(-time.Second)
		r, err := s.ApplyTree(ctx, prj, "COV-1", []tree.Page{p1}, []string{"p2"}, []books.File{img})
		if err != nil || r.State != books.Applied {
			t.Fatalf("ApplyTree = %+v, %v; want Applied", r, err)
		}
		if r.Applied.Before(before) || r.Applied.After(time.Now().Add(time.Second)) || r.Applied.Location() != time.UTC {
			t.Errorf("ApplyTree Applied = %v; want now, in UTC", r.Applied)
		}
		if got, err := s.TreeRequest(ctx, prj, "COV-1"); err != nil || !got.Applied.Equal(r.Applied) {
			t.Errorf("TreeRequest(COV-1) = %+v, %v; want Applied %v", got, err, r.Applied)
		}
		if rev, err := s.AsIsRevision(ctx, prj); err != nil || rev != 2 {
			t.Errorf("AsIsRevision = %d, %v; want 2", rev, err)
		}
		if got, err := s.TreePage(ctx, prj, "p1"); err != nil {
			t.Error(err)
		} else {
			same(t, "TreePage(p1)", got, p1)
		}
		notFound(t, "TreePage(p2)", func() error { _, err := s.TreePage(ctx, prj, "p2"); return err })
		files, err := s.TreeFiles(ctx, prj, "help")
		if err != nil || len(files) != 2 || files[0].Path != "images/a.png" || files[1].Path != "images/b.png" {
			t.Errorf("TreeFiles = %+v, %v; want a.png and b.png", files, err)
		}
		pagesAt(t, s, 1, ps)
		pagesAt(t, s, 2, []tree.Page{p1, ps[2]})
		for _, rev := range []int{0, 3} {
			notFound(t, "TreePagesAt", func() error { _, err := s.TreePagesAt(ctx, prj, rev); return err })
		}

		// A third landing changes only p3.
		p3 := ps[2]
		p3.Doc = treeDoc(treeNode(tree.TypeHeading, "n4", map[string]any{"level": 1}, treeText("Architecture two")))
		if _, err := s.CreateTreeRequest(ctx, prj, books.TreeRequest{ID: "COV-3", Unit: "wrk_3"}); err != nil {
			t.Fatal(err)
		}
		for _, to := range []books.State{books.Proposed, books.Approved} {
			if _, err := s.SetTreeRequestState(ctx, prj, "COV-3", to); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.ApplyTree(ctx, prj, "COV-3", []tree.Page{p3}, nil, nil); err != nil {
			t.Fatal(err)
		}
		pagesAt(t, s, 2, []tree.Page{p1, ps[2]})
		pagesAt(t, s, 3, []tree.Page{p1, p3})
		notFound(t, "TreePagesAt(4)", func() error { _, err := s.TreePagesAt(ctx, prj, 4); return err })
	})

	t.Run("apply a standing request", func(t *testing.T) {
		s := switched(t, func(rs []books.TreeRequest) { rs[0].Standing = true })
		_, ps, _, _ := TreeFixture()
		p3 := ps[2]
		p3.Doc = treeDoc(treeNode(tree.TypeHeading, "n4", map[string]any{"level": 1}, treeText("Architecture two")))
		for i, state := range []books.State{books.Approved, books.Building} {
			if i == 1 {
				if _, err := s.SetTreeRequestState(ctx, prj, "COV-1", state); err != nil {
					t.Fatal(err)
				}
			}
			r, err := s.ApplyTree(ctx, prj, "COV-1", []tree.Page{p3}, nil, nil)
			if err != nil || r.State != state || !r.Standing {
				t.Errorf("ApplyTree = %+v, %v; want it still %s and standing", r, err, state)
			}
			if rev, err := s.AsIsRevision(ctx, prj); err != nil || rev != i+2 {
				t.Errorf("AsIsRevision = %d, %v; want %d", rev, err, i+2)
			}
		}
		if got, err := s.TreePage(ctx, prj, "p3"); err != nil {
			t.Error(err)
		} else {
			same(t, "TreePage(p3)", got, p3)
		}
	})

	t.Run("check", func(t *testing.T) {
		s := switched(t, nil)
		ready := status.Request{Ready: true, Conflicts: []string{}, Stale: []status.Stale{}, BlockedBy: []string{}, NotAfter: []string{}, DeadLinks: []string{}}
		fnd := []books.Finding{
			{Level: "error", Code: "stale", Request: "COV-1", Page: "p1", Node: "n5", Message: "gone"},
			{Level: "warning", Code: "dead-link", Request: "COV-1", Page: "p1", Node: "n6", Message: "dead"},
			{Level: "info", Code: "x", Request: "COV-2", Page: "p3", Message: "note"},
		}
		if err := s.SetTreeCheck(ctx, prj, fnd, map[string]status.Request{"COV-1": ready}); err != nil {
			t.Fatal(err)
		}
		r, err := s.TreeRequest(ctx, prj, "COV-1")
		if err != nil {
			t.Fatal(err)
		}
		same(t, "COV-1's Check", r.Check, &ready)
		same(t, "COV-1's Findings", r.Findings, fnd[:2])
		if got, err := s.TreeFindings(ctx, prj); err != nil {
			t.Error(err)
		} else {
			same(t, "TreeFindings", got, fnd)
		}
		if err := s.SetTreeCheck(ctx, prj, fnd, map[string]status.Request{"COV-2": ready}); err != nil {
			t.Fatal(err)
		}
		if r, err := s.TreeRequest(ctx, prj, "COV-1"); err != nil || r.Check != nil {
			t.Errorf("COV-1's Check = %+v, %v; want none", r.Check, err)
		}
	})

	t.Run("view tree", func(t *testing.T) {
		s := created(t)
		help := books.TreeBook{Folder: "help", Name: "help"}
		err := s.ViewTree(ctx, prj, func(r books.TreeReader) error {
			done := make(chan error)
			go func() { done <- s.PutBook(ctx, prj, help) }()
			if err := <-done; err != nil {
				t.Errorf("PutBook: %v", err)
			}
			if bs, err := r.TreeBooks(ctx, prj); err != nil || len(bs) != 0 {
				t.Errorf("TreeBooks in the view = %+v, %v; want none", bs, err)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		same(t, "TreeBooks after the view", mustTreeBooks(t, s), []books.TreeBook{help})
	})
}

// same compares got and want by their JSON, so a store that keeps a value
// in memory and one that round trips it through a database compare alike.
func same(t *testing.T, what string, got, want any) {
	t.Helper()
	if !books.SameJSON(got, want) {
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(want)
		t.Errorf("%s = %s; want %s", what, g, w)
	}
}

func wantErr(t *testing.T, what string, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Errorf("%s: %v; want %v", what, err, want)
	}
}

func mustTreeBooks(t *testing.T, s books.TreeReader) []books.TreeBook {
	t.Helper()
	bs, err := s.TreeBooks(context.Background(), "prj_a")
	if err != nil {
		t.Fatal(err)
	}
	return bs
}

func mustPages(t *testing.T, s books.Reader, folder string) []books.File {
	t.Helper()
	ps, err := s.Pages(context.Background(), "prj_a", folder)
	if err != nil {
		t.Fatal(err)
	}
	return ps
}

// pagesAt checks TreePagesAt(revision) holds want's pages, whatever order
// each comes in.
func pagesAt(t *testing.T, s books.TreeReader, revision int, want []tree.Page) {
	t.Helper()
	got, err := s.TreePagesAt(context.Background(), "prj_a", revision)
	if err != nil {
		t.Errorf("TreePagesAt(%d): %v", revision, err)
		return
	}
	byID := func(a, b tree.Page) int { return strings.Compare(a.ID, b.ID) }
	got, want = slices.Clone(got), slices.Clone(want)
	slices.SortFunc(got, byID)
	slices.SortFunc(want, byID)
	same(t, "TreePagesAt", got, want)
}

// TreeFixtureAliases are TreeFixture's pages' aliases: the paths, without
// ".md", and labels their old Markdown files had.
func TreeFixtureAliases() []books.PageAlias {
	return []books.PageAlias{
		{Folder: "help", Path: "start", Label: "help/start.md", Page: "p1"},
		{Folder: "help", Path: "usage/run", Label: "help/usage/run.md", Page: "p2"},
		{Folder: "architecture", Path: "index", Label: "arch/index.md", Page: "p3"},
	}
}

// RunPageAliases checks a store's page aliases (books.md, "Pages without
// paths") on TreeFixture: SwitchToTree stores them, and the lookups find
// each page by its old path, without ".md", and its old label.
func RunPageAliases(t *testing.T, newStore func(t *testing.T) Stores) {
	ctx := context.Background()
	const prj = "prj_a"
	s := newStore(t)
	replace(t, s, prj, fixture("c1"), true)
	bs, ps, fs, rs := TreeFixture()
	if err := s.SwitchToTree(ctx, prj, bs, ps, fs, rs, TreeFixtureAliases()); err != nil {
		t.Fatalf("SwitchToTree: %v", err)
	}
	for _, c := range []struct{ folder, path, want string }{
		{"help", "start", "p1"}, {"help", "usage/run", "p2"}, {"architecture", "index", "p3"},
	} {
		id, err := s.PageAlias(ctx, prj, c.folder, c.path)
		if err != nil || id != c.want {
			t.Errorf("PageAlias(%s, %s) = %q, %v; want %s", c.folder, c.path, id, err, c.want)
		}
	}
	for _, c := range []struct{ folder, path string }{
		{"help", "start.md"}, {"help", "nope"}, {"architecture", "start"}, {"nope", "start"},
	} {
		if id, err := s.PageAlias(ctx, prj, c.folder, c.path); !errors.Is(err, books.ErrNotFound) {
			t.Errorf("PageAlias(%s, %s) = %q, %v; want ErrNotFound", c.folder, c.path, id, err)
		}
	}
	if id, err := s.PageAliasByLabel(ctx, prj, "arch/index.md"); err != nil || id != "p3" {
		t.Errorf("PageAliasByLabel(arch/index.md) = %q, %v; want p3", id, err)
	}
	if id, err := s.PageAliasByLabel(ctx, prj, "arch/nope.md"); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("PageAliasByLabel(arch/nope.md) = %q, %v; want ErrNotFound", id, err)
	}
	if id, err := s.PageAlias(ctx, "prj_b", "help", "start"); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("PageAlias in another project = %q, %v; want ErrNotFound", id, err)
	}
}
