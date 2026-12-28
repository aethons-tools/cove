//go:build integration

package jam

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/bookstest"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/ident"
)

// TestPgBookStore runs the books.Store contract suite on Postgres.
func TestPgBookStore(t *testing.T) {
	s := openPgForUnits(t)
	bookstest.Run(t, func(t *testing.T) books.Store {
		if err := s.TruncateAllForTest(context.Background()); err != nil {
			t.Fatal(err)
		}
		return NewPgBookStore(s.Pool(), bookstest.AsIs)
	})
}

// The move from requests to specs (0042_specs.sql) puts each request on its
// parent unit: the unit of its project whose key, or, for a native unit,
// whose id, is the request's id, or whose ref held that key before. A unit
// takes one request, one naming it by its key over one by an alias, so the
// unique index on the units builds.
func TestPgSpecsMigration(t *testing.T) {
	ctx := context.Background()
	s := openPgForUnits(t)
	us, err := NewPgUnitStore(ctx, s.Pool(), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	const prj ident.ID = "prj_a"
	unit := func(project ident.ID, ref *UnitRef) UnitState {
		t.Helper()
		u, err := us.CreateRef(ctx, project, ref, false)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	keyed := unit(prj, &UnitRef{Connection: "con_lin", Key: "COV-1"})
	native := unit(prj, nil)
	unit("prj_b", &UnitRef{Connection: "con_lin", Key: "COV-2"})
	// ENG-5 was COV-3 before its issue moved team, and COV-4 before that;
	// ENG-6 was COV-7; ENG-8 was COV-9 and COV-10, and has no request of
	// its key, so the first of those by id takes it. ENG-11 was COV-a and
	// COV-B: by byte (COLLATE "C") COV-B is first, where a locale collation
	// would put COV-a first.
	moved := unit(prj, &UnitRef{Connection: "con_lin", Key: "ENG-5"})
	renamed := unit(prj, &UnitRef{Connection: "con_lin", Key: "ENG-6"})
	aliased := unit(prj, &UnitRef{Connection: "con_lin", Key: "ENG-8"})
	cased := unit(prj, &UnitRef{Connection: "con_lin", Key: "ENG-11"})
	for _, a := range []struct {
		key  string
		unit ident.ID
	}{{"COV-3", moved.ID}, {"COV-4", moved.ID}, {"COV-7", renamed.ID}, {"COV-9", aliased.ID}, {"COV-10", aliased.ID}, {"COV-a", cased.ID}, {"COV-B", cased.ID}} {
		if _, err := s.Pool().Exec(ctx, `INSERT INTO unit_aliases (connection, key, unit_id) VALUES ('con_lin', $1, $2)`, a.key, string(a.unit)); err != nil {
			t.Fatal(err)
		}
	}
	bs := NewPgBookStore(s.Pool(), bookstest.AsIs)
	set := books.Set{Commit: "c1"}
	for _, id := range []string{"COV-1", string(native.ID), "COV-2", "ENG-5", "COV-3", "COV-4", "COV-7", "COV-9", "COV-10", "COV-a", "COV-B"} {
		set.Requests = append(set.Requests, books.Request{ID: id, Config: []byte("title: x\n")})
	}
	if _, err := bs.Replace(ctx, string(prj), set); err != nil {
		t.Fatal(err)
	}
	// Run the migration as an upgrade does, on requests on no unit.
	sql, err := migrationFiles.ReadFile("migrations/0042_specs.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool().Exec(ctx, `ALTER TABLE book_requests DROP COLUMN unit_id`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool().Exec(ctx, string(sql)); err != nil {
		t.Fatalf("0042_specs.sql: %v", err)
	}
	for unit, want := range map[ident.ID]string{keyed.ID: "COV-1", native.ID: string(native.ID), moved.ID: "ENG-5", renamed.ID: "COV-7", aliased.ID: "COV-10", cased.ID: "COV-B"} {
		if rq, err := bs.Spec(ctx, string(prj), string(unit)); err != nil || rq.ID != want || rq.State != books.Approved {
			t.Errorf("Spec(%s) = %q %s, %v; want %s, approved", unit, rq.ID, rq.State, err, want)
		}
	}
	for _, id := range []string{"COV-2", "COV-3", "COV-4", "COV-9", "COV-a"} {
		if rq, err := bs.Request(ctx, string(prj), id); err != nil || rq.Unit != "" {
			t.Errorf("%s is on %q (%v); want none", id, rq.Unit, err)
		}
	}
}

// 0044_books_drop_copy_cursors.sql dropped book_sets.copy_cursors.
func TestPgBookSetsHaveNoCopyCursors(t *testing.T) {
	s := openPgForUnits(t)
	var tables, n int
	if err := s.Pool().QueryRow(context.Background(),
		`SELECT count(*) FROM information_schema.tables
		 WHERE table_schema = current_schema() AND table_name = 'book_sets'`).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables != 1 {
		t.Fatalf("no book_sets table in the current schema")
	}
	if err := s.Pool().QueryRow(context.Background(),
		`SELECT count(*) FROM information_schema.columns
		 WHERE table_schema = current_schema() AND table_name = 'book_sets' AND column_name = 'copy_cursors'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("book_sets has copy_cursors after the migrations")
	}
}

// 0048_books_internal_pages.sql marks each page in one of its book's
// internal_areas internal: true, as-is and at its revisions, then drops
// internal_areas.
func TestPgBooksInternalPagesMigration(t *testing.T) {
	ctx := context.Background()
	s := openPgForUnits(t)
	bs := NewPgBookStore(s.Pool(), bookstest.AsIs)
	const prj = "prj_a"
	page := func(id, path string, front ...tree.Field) tree.Page {
		return tree.Page{ID: id, Book: "help", Path: path, Label: "help/" + path, Title: id, Front: front,
			Doc: &tree.Node{Type: tree.TypeDoc, Content: []*tree.Node{{Type: tree.TypeHeading, Attrs: map[string]any{"id": "n" + id[1:], "level": 1},
				Content: []*tree.Node{{Type: tree.TypeText, Text: id}}}}}}
	}
	pages := []tree.Page{
		page("p1", "ops/run.md", tree.Field{Key: "summary", Value: "s"}),
		page("p2", "ops/deep/x.md", tree.Field{Key: "internal", Value: "false"}, tree.Field{Key: "summary", Value: "s"}),
		page("p3", "opsy.md"),
		page("p4", "start.md"),
		page("p5", "hr/a.md"),
		page("p6", "b.md", tree.Field{Key: "internal", Value: "no"}),
		page("p7", "c.md", tree.Field{Key: "internal", Value: "a<b&c>"}),
	}
	yes := "true"
	req := books.TreeRequest{ID: "COV-1", Title: "One", Base: 1, State: books.Approved, Version: 1, Edits: []tree.Edit{
		{Op: tree.OpAddPage, Page: "p9", Book: "help", Path: "ops/new.md", Content: page("p9", "ops/new.md").Doc},
		{Op: tree.OpMovePage, Page: "p6", Path: "hr/b.md"},
		{Op: tree.OpMovePage, Page: "p4", Path: "ops/start.md"},
		{Op: tree.OpMovePage, Page: "p1", Path: "ops/run2.md"},
		{Op: tree.OpMovePage, Page: "p3", Path: "opsy2.md"},
		{Op: tree.OpAddPage, Page: "p9", Book: "help", Path: "ops/new2.md", Content: page("p9", "ops/new.md").Doc},
	}}
	// COV-3 sets p3's internal itself, adds p10 and moves it under ops, and
	// moves p7, whose internal value Go's JSON escapes, under hr.
	own := books.TreeRequest{ID: "COV-3", Title: "Three", Base: 1, State: books.Proposed, Version: 1, Edits: []tree.Edit{
		{Op: tree.OpMovePage, Page: "p3", Path: "ops/opsy.md"},
		{Op: tree.OpFront, Page: "p3", Field: "internal", Value: &yes},
		{Op: tree.OpAddPage, Page: "p10", Book: "help", Path: "n.md", Content: page("p10", "n.md").Doc},
		{Op: tree.OpMovePage, Page: "p10", Path: "ops/n.md"},
		{Op: tree.OpMovePage, Page: "p7", Path: "hr/c.md"},
	}}
	closed := books.TreeRequest{ID: "COV-2", Title: "Two", Base: 1, State: books.Applied, Version: 1, Edits: []tree.Edit{
		{Op: tree.OpAddPage, Page: "p8", Book: "help", Path: "ops/old.md", Content: page("p8", "ops/old.md").Doc},
	}}
	bk := []books.TreeBook{{Folder: "help", Name: "help", Title: "Help", Public: true}}
	if _, err := bs.Replace(ctx, prj, books.Set{Commit: "c1"}); err != nil {
		t.Fatal(err)
	}
	if err := bs.SwitchToTree(ctx, prj, bk, pages, nil, []books.TreeRequest{req, own, closed}); err != nil {
		t.Fatal(err)
	}
	// Run the migration as an upgrade does, on a book with areas.
	sql, err := migrationFiles.ReadFile("migrations/0048_books_internal_pages.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool().Exec(ctx, `ALTER TABLE book_tree_books ADD COLUMN IF NOT EXISTS internal_areas jsonb NOT NULL DEFAULT '[]'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool().Exec(ctx, `UPDATE book_tree_books SET internal_areas = '["/ops/", "", "hr"]'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool().Exec(ctx, string(sql)); err != nil {
		t.Fatalf("0048_books_internal_pages.sql: %v", err)
	}
	want := map[string][]tree.Field{
		"p1": {{Key: "summary", Value: "s"}, {Key: "internal", Value: "true"}},
		"p2": {{Key: "internal", Value: "true"}, {Key: "summary", Value: "s"}},
		"p3": nil,
		"p4": nil,
		"p5": {{Key: "internal", Value: "true"}},
		"p6": {{Key: "internal", Value: "no"}},
		"p7": {{Key: "internal", Value: "a<b&c>"}},
	}
	check := func(what string, got []tree.Page) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: %d pages, want %d", what, len(got), len(want))
		}
		for _, p := range got {
			if !reflect.DeepEqual(p.Front, want[p.ID]) {
				t.Errorf("%s: %s front = %+v, want %+v", what, p.ID, p.Front, want[p.ID])
			}
		}
	}
	err = bs.ViewTree(ctx, prj, func(r books.TreeReader) error {
		got, err := r.TreePages(ctx, prj, "help")
		if err != nil {
			return err
		}
		check("as-is", got)
		rev, err := r.AsIsRevision(ctx, prj)
		if err != nil {
			return err
		}
		if got, err = r.TreePagesAt(ctx, prj, rev); err != nil {
			return err
		}
		check("at its revision", got)
		if b, err := r.TreeBooks(ctx, prj); err != nil || len(b) != 1 || !b[0].Public {
			t.Errorf("books = %+v, %v", b, err)
		}
		// COV-1 adds p9 under ops and moves p6 and p4 into areas: each gets
		// one front edit, p6's with the base Apply expects; p1 is internal
		// already, and p3 moves to no area. COV-2 is closed.
		front := func(id string) tree.Edit {
			return tree.Edit{Op: tree.OpFront, Page: id, Field: "internal", Value: &yes}
		}
		p6 := tree.FillBase(tree.Pages{"p6": &pages[5]}, front("p6"))
		if p6.Base == "" {
			t.Fatal("p6's front edit has no base")
		}
		p7 := tree.FillBase(tree.Pages{"p7": &pages[6]}, front("p7"))
		for _, c := range []struct {
			id   string
			want []tree.Edit
		}{
			{"COV-1", append(slices.Clone(req.Edits), front("p9"), p6, front("p4"))},
			{"COV-3", append(slices.Clone(own.Edits), front("p10"), p7)},
			{"COV-2", closed.Edits},
		} {
			got, err := r.TreeRequest(ctx, prj, c.id)
			if err != nil {
				return err
			}
			// As JSON: a reloaded attr number is a float64.
			if gj, wj := mustJSON(t, got.Edits), mustJSON(t, c.want); string(gj) != string(wj) {
				t.Errorf("%s edits = %s\nwant %s", c.id, gj, wj)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.Pool().QueryRow(ctx, `SELECT count(*) FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'book_tree_books' AND column_name = 'internal_areas'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("book_tree_books keeps internal_areas (%d, %v)", n, err)
	}
}

// Before 0048 Jam stored a book with no internal_areas, and a request with no
// edits, as JSON null (Go's nil slice), not []: the migration reads both as
// empty, and still marks another book's pages.
func TestPgBooksInternalPagesMigrationNullLists(t *testing.T) {
	ctx := context.Background()
	s := openPgForUnits(t)
	bs := NewPgBookStore(s.Pool(), bookstest.AsIs)
	const prj = "prj_a"
	page := func(id, book, path string) tree.Page {
		return tree.Page{ID: id, Book: book, Path: path, Label: book + "/" + path, Title: id,
			Doc: &tree.Node{Type: tree.TypeDoc, Content: []*tree.Node{{Type: tree.TypeHeading, Attrs: map[string]any{"id": "n" + id[1:], "level": 1},
				Content: []*tree.Node{{Type: tree.TypeText, Text: id}}}}}}
	}
	if _, err := bs.Replace(ctx, prj, books.Set{Commit: "c1"}); err != nil {
		t.Fatal(err)
	}
	if err := bs.SwitchToTree(ctx, prj,
		[]books.TreeBook{{Folder: "arch", Name: "arch", Title: "Arch"}, {Folder: "help", Name: "help", Title: "Help"}},
		[]tree.Page{page("p1", "arch", "ops/a.md"), page("p2", "help", "ops/b.md")}, nil,
		[]books.TreeRequest{
			{ID: "COV-1", Title: "One", Base: 1, State: books.Draft, Version: 1},
			{ID: "COV-2", Title: "Two", Base: 1, State: books.Draft, Version: 1, Edits: []tree.Edit{
				{Op: tree.OpAddPage, Page: "p9", Book: "help", Path: "ops/new.md", Content: page("p9", "help", "ops/new.md").Doc}}},
		}); err != nil {
		t.Fatal(err)
	}
	sql, err := migrationFiles.ReadFile("migrations/0048_books_internal_pages.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`ALTER TABLE book_tree_books ADD COLUMN internal_areas jsonb NOT NULL DEFAULT '[]'`,
		`UPDATE book_tree_books SET internal_areas = CASE folder WHEN 'help' THEN '["ops"]'::jsonb ELSE 'null' END`,
		`UPDATE book_tree_requests SET edits = 'null' WHERE id = 'COV-1'`,
		string(sql),
	} {
		if _, err := s.Pool().Exec(ctx, q); err != nil {
			t.Fatalf("%.60s: %v", q, err)
		}
	}
	err = bs.ViewTree(ctx, prj, func(r books.TreeReader) error {
		for book, want := range map[string]bool{"arch": false, "help": true} {
			got, err := r.TreePages(ctx, prj, book)
			if err != nil {
				return err
			}
			if len(got) != 1 || got[0].Internal() != want {
				t.Errorf("%s pages = %+v, want one with internal %v", book, got, want)
			}
		}
		for id, want := range map[string]int{"COV-1": 0, "COV-2": 2} {
			got, err := r.TreeRequest(ctx, prj, id)
			if err != nil {
				return err
			}
			if len(got.Edits) != want {
				t.Errorf("%s has %d edits, want %d", id, len(got.Edits), want)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// jsonbKinds is jsonb_typeof of each books list column, by table, row and column.
func jsonbKinds(t *testing.T, s *PostgresStore) map[string]string {
	t.Helper()
	rows, err := s.Pool().Query(context.Background(), `
		SELECT 'book ' || folder || ' nav', jsonb_typeof(nav) FROM book_tree_books
		UNION ALL SELECT 'request ' || id || ' after', jsonb_typeof(after) FROM book_tree_requests
		UNION ALL SELECT 'request ' || id || ' edits', jsonb_typeof(edits) FROM book_tree_requests`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]string{}
	for rows.Next() {
		var col, kind string
		if err := rows.Scan(&col, &kind); err != nil {
			t.Fatal(err)
		}
		got[col] = kind
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return got
}

// The store writes an empty list (a book's nav, a request's after and edits)
// as [], not JSON null, so SQL can read the column as an array; it still
// reads one back as nil.
func TestPgBooksEmptyListsAreArrays(t *testing.T) {
	ctx := context.Background()
	s := openPgForUnits(t)
	bs := NewPgBookStore(s.Pool(), bookstest.AsIs)
	const prj = "prj_a"
	if _, err := bs.Replace(ctx, prj, books.Set{Commit: "c1"}); err != nil {
		t.Fatal(err)
	}
	if err := bs.SwitchToTree(ctx, prj, []books.TreeBook{{Folder: "arch", Name: "arch", Title: "Arch"}}, nil, nil,
		[]books.TreeRequest{{ID: "COV-1", Title: "One", Base: 1, State: books.Draft, Version: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := bs.PutBook(ctx, prj, books.TreeBook{Folder: "help", Name: "help", Title: "Help"}); err != nil {
		t.Fatal(err)
	}
	if _, err := bs.CreateTreeRequest(ctx, prj, books.TreeRequest{ID: "COV-2", Title: "Two", Base: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := bs.CreateTreeRequest(ctx, prj, books.TreeRequest{ID: "COV-3", Title: "Three", Base: 1, After: []string{"COV-2"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := bs.UpdateTreeRequest(ctx, prj, "COV-3", 1, func(r *books.TreeRequest) error {
		r.After = nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got := jsonbKinds(t, s)
	if len(got) != 8 {
		t.Fatalf("columns = %v, want 2 books and 3 requests", got)
	}
	for col, kind := range got {
		if kind != "array" {
			t.Errorf("%s holds JSON %s, want array", col, kind)
		}
	}
	err := bs.ViewTree(ctx, prj, func(r books.TreeReader) error {
		bks, err := r.TreeBooks(ctx, prj)
		if err != nil {
			return err
		}
		for _, b := range bks {
			if b.Nav != nil {
				t.Errorf("book %s nav = %#v, want nil", b.Folder, b.Nav)
			}
		}
		reqs, err := r.TreeRequests(ctx, prj)
		if err != nil {
			return err
		}
		for _, q := range reqs {
			if q.After != nil || q.Edits != nil {
				t.Errorf("request %s after %#v, edits %#v, want nil", q.ID, q.After, q.Edits)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// 0052_books_lists_arrays.sql sets each books list column that holds JSON
// null, as Jam wrote an empty list before, to [], and leaves a list as it is.
func TestPgBooksListsArraysMigration(t *testing.T) {
	ctx := context.Background()
	s := openPgForUnits(t)
	bs := NewPgBookStore(s.Pool(), bookstest.AsIs)
	const prj = "prj_a"
	if _, err := bs.Replace(ctx, prj, books.Set{Commit: "c1"}); err != nil {
		t.Fatal(err)
	}
	if err := bs.SwitchToTree(ctx, prj, []books.TreeBook{{Folder: "arch", Name: "arch", Title: "Arch"}}, nil, nil,
		[]books.TreeRequest{
			{ID: "COV-1", Title: "One", Base: 1, State: books.Draft, Version: 1},
			{ID: "COV-2", Title: "Two", Base: 1, State: books.Draft, Version: 1, After: []string{"COV-1"}},
		}); err != nil {
		t.Fatal(err)
	}
	sql, err := migrationFiles.ReadFile("migrations/0052_books_lists_arrays.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`UPDATE book_tree_books SET nav = 'null'`,
		`UPDATE book_tree_requests SET edits = 'null'`,
		`UPDATE book_tree_requests SET after = 'null' WHERE id = 'COV-1'`,
		string(sql),
	} {
		if _, err := s.Pool().Exec(ctx, q); err != nil {
			t.Fatalf("%.60s: %v", q, err)
		}
	}
	rows, err := s.Pool().Query(ctx, `
		SELECT 'book ' || folder || ' nav', nav::text FROM book_tree_books
		UNION ALL SELECT 'request ' || id || ' after', after::text FROM book_tree_requests
		UNION ALL SELECT 'request ' || id || ' edits', edits::text FROM book_tree_requests`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	want := map[string]string{
		"book arch nav":       "[]",
		"request COV-1 after": "[]",
		"request COV-1 edits": "[]",
		"request COV-2 after": `["COV-1"]`,
		"request COV-2 edits": "[]",
	}
	got := map[string]string{}
	for rows.Next() {
		var col, v string
		if err := rows.Scan(&col, &v); err != nil {
			t.Fatal(err)
		}
		got[col] = v
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("after 0052: %v, want %v", got, want)
	}
}
