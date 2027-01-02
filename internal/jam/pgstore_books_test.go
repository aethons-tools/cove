//go:build integration

package jam

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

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

// A project MoveRemovePageBases can't move (here: one still on marks, with
// old paths left) fails as a *RemovePageBasesError naming it, which
// removePageBasesFailures finds.
func TestPgMoveRemovePageBasesFailingProject(t *testing.T) {
	ctx := context.Background()
	s := openPgForUnits(t)
	bs := NewPgBookStore(s.Pool(), bookstest.AsIs)
	const prj = "prj_marks"
	if _, err := bs.Replace(ctx, prj, books.Set{Commit: "c1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Pool().Exec(ctx, `INSERT INTO book_page_old_paths (project_id, page_id, path) VALUES ($1, 'p1', 'start')`, prj); err != nil {
		t.Fatal(err)
	}
	moved, err := bs.MoveRemovePageBases(ctx)
	var re *RemovePageBasesError
	if len(moved) != 0 || !errors.As(err, &re) || re.Project != prj || !errors.Is(err, books.ErrModel) {
		t.Fatalf("MoveRemovePageBases = %v, %v; want a RemovePageBasesError for %s", moved, err, prj)
	}
	if got := removePageBasesFailures(err); len(got) != 1 || got[0].Project != prj {
		t.Errorf("removePageBasesFailures = %+v; want %s", got, prj)
	}
}

// 0053_books_pages_without_paths.sql, run as an upgrade does on a project
// with open requests: the pages, revisions and books lose their paths and
// labels, which stay in book_page_aliases; an open request's move-page edits
// go and its add-page edits lose theirs, while a closed request keeps its
// edits; and MoveRemovePageBases then moves a good remove-page base to the
// hash without the path, leaving a stale one stale.
func TestPgPagesWithoutPathsMigration(t *testing.T) {
	ctx := context.Background()
	s := openPgForUnits(t)
	bs := NewPgBookStore(s.Pool(), bookstest.AsIs)
	const prj = "prj_a"
	page := func(id, text string) tree.Page {
		return tree.Page{ID: id, Book: "help", Title: text,
			Doc: &tree.Node{Type: tree.TypeDoc, Content: []*tree.Node{{Type: tree.TypeHeading, Attrs: map[string]any{"id": "n" + id[1:], "level": 1},
				Content: []*tree.Node{{Type: tree.TypeText, Text: text}}}}}}
	}
	pages := []tree.Page{page("p1", "Start"), page("p2", "Other")}
	bk := []books.TreeBook{{Folder: "help", Name: "help", Title: "Help", Nav: []books.NavEntry{{Page: "p1"}, {Page: "p2"}}}}
	reqs := []books.TreeRequest{
		{ID: "COV-1", Unit: "COV-1", Title: "One", Base: 1, State: books.Approved, Version: 1},
		{ID: "COV-2", Unit: "COV-2", Title: "Two", Base: 1, State: books.Applied, Version: 1},
		{ID: "COV-3", Unit: "COV-3", Title: "Three", Base: 1, State: books.Draft, Version: 1},
	}
	if _, err := bs.Replace(ctx, prj, books.Set{Commit: "c1"}); err != nil {
		t.Fatal(err)
	}
	if err := bs.SwitchToTree(ctx, prj, bk, pages, nil, reqs, nil); err != nil {
		t.Fatal(err)
	}
	sql, err := migrationFiles.ReadFile("migrations/0053_books_pages_without_paths.sql")
	if err != nil {
		t.Fatal(err)
	}
	// The tables as they were before it, with paths, labels and the edits
	// that named them.
	added := mustJSON(t, page("p9", "New").Doc)
	good := tree.PathPageHash(&pages[1], "guides/other.md")
	before := []string{
		`ALTER TABLE book_sets ADD COLUMN page_relative_file_links boolean NOT NULL DEFAULT false`,
		`ALTER TABLE book_tree_books ADD COLUMN label text NOT NULL DEFAULT ''`,
		`ALTER TABLE book_tree_pages ADD COLUMN path text NOT NULL DEFAULT '', ADD COLUMN label text NOT NULL DEFAULT ''`,
		`DROP TABLE book_page_old_paths`,
		`UPDATE book_tree_books SET label = 'help/'`,
		`UPDATE book_tree_pages SET path = CASE page_id WHEN 'p1' THEN 'start.md' ELSE 'guides/other.md' END,
			label = CASE page_id WHEN 'p1' THEN 'help/start' ELSE 'help/guides/other' END`,
		`ALTER TABLE book_tree_pages ADD CONSTRAINT book_tree_pages_project_id_folder_path_key UNIQUE (project_id, folder, path)`,
		`UPDATE book_tree_page_revisions r SET page = r.page || jsonb_build_object('path', p.path, 'label', p.label)
			FROM book_tree_pages p WHERE p.project_id = r.project_id AND p.page_id = r.page_id`,
		`UPDATE book_tree_requests SET edits = jsonb_build_array(
			jsonb_build_object('op', 'move-page', 'page', 'p1', 'path', 'guides/start.md'),
			jsonb_build_object('op', 'add-page', 'page', 'p9', 'book', 'help', 'path', 'p9.md', 'label', 'help/p9', 'content', '` + string(added) + `'::jsonb),
			jsonb_build_object('op', 'remove-page', 'page', 'p2', 'base', '` + good + `')) WHERE id = 'COV-1'`,
		`UPDATE book_tree_requests SET edits = '[{"op": "move-page", "page": "p2", "path": "old.md"}]' WHERE id = 'COV-2'`,
		`UPDATE book_tree_requests SET edits = '[{"op": "remove-page", "page": "p2", "base": "0123456789abcdef"}]' WHERE id = 'COV-3'`,
	}
	run := func(tx pgx.Tx, stmts ...string) {
		t.Helper()
		for _, q := range stmts {
			if _, err := tx.Exec(ctx, q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
	}

	// A project still marked page_relative_file_links stops it, and
	// nothing changes.
	tx, err := s.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run(tx, before...)
	run(tx, `UPDATE book_sets SET page_relative_file_links = true`)
	_, err = tx.Exec(ctx, string(sql))
	if err == nil || !strings.Contains(err.Error(), "page-relative file links") || !strings.Contains(err.Error(), "COV-1080") {
		t.Errorf("with page-relative file links: %v; want it refused, naming COV-1080", err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	tx, err = s.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run(tx, before...)
	run(tx, string(sql))
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct{ table, column string }{
		{"book_tree_pages", "path"}, {"book_tree_pages", "label"}, {"book_tree_books", "label"}, {"book_sets", "page_relative_file_links"},
	} {
		var n int
		if err := s.Pool().QueryRow(ctx, `SELECT count(*) FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = $1 AND column_name = $2`, c.table, c.column).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s keeps %s (%d, %v)", c.table, c.column, n, err)
		}
	}
	var n int
	if err := s.Pool().QueryRow(ctx, `SELECT count(*) FROM book_tree_page_revisions WHERE page ? 'path' OR page ? 'label'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d revisions keep a path or label (%v)", n, err)
	}
	aliases, err := bs.PageAliases(ctx, prj)
	want := []books.PageAlias{
		{Folder: "help", Path: "start", Label: "help/start", Page: "p1"},
		{Folder: "help", Path: "guides/other", Label: "help/guides/other", Page: "p2"},
		{Folder: "help", Path: "p9", Label: "help/p9", Page: "p9"},
	}
	if err != nil || !reflect.DeepEqual(aliases, want) {
		t.Errorf("aliases = %+v, %v\nwant %+v", aliases, err, want)
	}
	edits := func(id string) string {
		t.Helper()
		var j []byte
		if err := s.Pool().QueryRow(ctx, `SELECT edits FROM book_tree_requests WHERE project_id = $1 AND id = $2`, prj, id).Scan(&j); err != nil {
			t.Fatal(err)
		}
		var v any
		if err := json.Unmarshal(j, &v); err != nil {
			t.Fatal(err)
		}
		return string(mustJSON(t, v))
	}
	norm := func(js string) string {
		t.Helper()
		var v any
		if err := json.Unmarshal([]byte(js), &v); err != nil {
			t.Fatal(err)
		}
		return string(mustJSON(t, v))
	}
	cov1 := func(base string) string {
		return norm(`[{"op": "add-page", "page": "p9", "book": "help", "content": ` + string(added) + `}, {"op": "remove-page", "page": "p2", "base": "` + base + `"}]`)
	}
	if got := edits("COV-1"); got != cov1(good) {
		t.Errorf("COV-1 edits = %s\nwant %s", got, cov1(good))
	}
	if got, want := edits("COV-2"), norm(`[{"op": "move-page", "page": "p2", "path": "old.md"}]`); got != want {
		t.Errorf("closed COV-2 edits = %s; want them as they were", got)
	}

	moved, err := bs.MoveRemovePageBases(ctx)
	if err != nil || !slices.Equal(moved, []string{prj}) {
		t.Fatalf("MoveRemovePageBases = %v, %v; want [%s]", moved, err, prj)
	}
	if got, want := edits("COV-1"), cov1(tree.PageHash(&pages[1])); got != want {
		t.Errorf("COV-1 edits after the move = %s\nwant %s", got, want)
	}
	if got, want := edits("COV-3"), norm(`[{"op": "remove-page", "page": "p2", "base": "0123456789abcdef"}]`); got != want {
		t.Errorf("COV-3's stale base moved: %s", got)
	}
	if moved, err := bs.MoveRemovePageBases(ctx); err != nil || len(moved) != 0 {
		t.Errorf("a second MoveRemovePageBases = %v, %v; want nothing", moved, err)
	}
	err = bs.ViewTree(ctx, prj, func(r books.TreeReader) error {
		snap, err := ReadTree(ctx, r, prj)
		if err != nil {
			return err
		}
		if _, goal, probs := snap.Goal("COV-1"); len(probs) > 0 || goal["p2"] != nil || goal["p9"] == nil {
			t.Errorf("COV-1's goal: p2 %v, p9 %v, problems %+v; want p2 removed and p9 added", goal["p2"] != nil, goal["p9"] != nil, probs)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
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
	page := func(id, book string) tree.Page {
		return tree.Page{ID: id, Book: book, Title: id,
			Doc: &tree.Node{Type: tree.TypeDoc, Content: []*tree.Node{{Type: tree.TypeHeading, Attrs: map[string]any{"id": "n" + id[1:], "level": 1},
				Content: []*tree.Node{{Type: tree.TypeText, Text: id}}}}}}
	}
	if _, err := bs.Replace(ctx, prj, books.Set{Commit: "c1"}); err != nil {
		t.Fatal(err)
	}
	if err := bs.SwitchToTree(ctx, prj,
		[]books.TreeBook{{Folder: "arch", Name: "arch", Title: "Arch"}, {Folder: "help", Name: "help", Title: "Help"}},
		[]tree.Page{page("p1", "arch"), page("p2", "help")}, nil,
		[]books.TreeRequest{
			{ID: "COV-1", Title: "One", Base: 1, State: books.Draft, Version: 1},
			{ID: "COV-2", Title: "Two", Base: 1, State: books.Draft, Version: 1, Edits: []tree.Edit{
				{Op: tree.OpAddPage, Page: "p9", Book: "help", Path: "ops/new.md", Content: page("p9", "help").Doc}}},
		}, nil); err != nil {
		t.Fatal(err)
	}
	sql, err := migrationFiles.ReadFile("migrations/0048_books_internal_pages.sql")
	if err != nil {
		t.Fatal(err)
	}
	// The pages had paths then (0053 drops them): put them back for 0048
	// to read, and take them out again after.
	t.Cleanup(func() {
		if _, err := s.Pool().Exec(ctx, `ALTER TABLE book_tree_pages DROP COLUMN IF EXISTS path`); err != nil {
			t.Error(err)
		}
	})
	for _, q := range []string{
		`ALTER TABLE book_tree_pages ADD COLUMN path text NOT NULL DEFAULT ''`,
		`UPDATE book_tree_pages SET path = CASE page_id WHEN 'p1' THEN 'ops/a.md' ELSE 'ops/b.md' END`,
		`ALTER TABLE book_tree_books ADD COLUMN internal_areas jsonb NOT NULL DEFAULT '[]'`,
		`UPDATE book_tree_books SET internal_areas = CASE folder WHEN 'help' THEN '["ops"]'::jsonb ELSE 'null' END`,
		`UPDATE book_tree_requests SET edits = 'null' WHERE id = 'COV-1'`,
		string(sql),
		`ALTER TABLE book_tree_pages DROP COLUMN path`,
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
		UNION ALL SELECT 'request ' || id || ' edits', jsonb_typeof(edits) FROM book_tree_requests
		UNION ALL SELECT 'page ' || page_id || ' front', jsonb_typeof(front) FROM book_tree_pages
		UNION ALL SELECT 'set ' || project_id || ' tree_findings', jsonb_typeof(tree_findings) FROM book_sets`)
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

// The store writes an empty list (a book's nav, a request's after and edits,
// a page's front matter, the tree findings) as [], not JSON null, so SQL can
// read the column as an array; it still reads one back as nil.
func TestPgBooksEmptyListsAreArrays(t *testing.T) {
	ctx := context.Background()
	s := openPgForUnits(t)
	bs := NewPgBookStore(s.Pool(), bookstest.AsIs)
	const prj = "prj_a"
	if _, err := bs.Replace(ctx, prj, books.Set{Commit: "c1"}); err != nil {
		t.Fatal(err)
	}
	p1 := tree.Page{ID: "p1", Book: "arch", Title: "p1",
		Doc: &tree.Node{Type: tree.TypeDoc, Content: []*tree.Node{{Type: tree.TypeHeading, Attrs: map[string]any{"id": "n1", "level": 1},
			Content: []*tree.Node{{Type: tree.TypeText, Text: "p1"}}}}}}
	if err := bs.SwitchToTree(ctx, prj, []books.TreeBook{{Folder: "arch", Name: "arch", Title: "Arch"}}, []tree.Page{p1}, nil,
		[]books.TreeRequest{{ID: "COV-1", Title: "One", Base: 1, State: books.Draft, Version: 1}}, nil); err != nil {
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
	if err := bs.SetTreeCheck(ctx, prj, nil, nil); err != nil {
		t.Fatal(err)
	}
	got := jsonbKinds(t, s)
	if len(got) != 10 {
		t.Fatalf("columns = %v, want 2 books, 3 requests, a page and the set", got)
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
		return checkEmptyFrontAndFindings(ctx, t, r, prj)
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
		}, nil); err != nil {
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

// checkEmptyFrontAndFindings checks that r reads the project's arch page p1
// with no front matter and the project with no tree findings, each as nil.
func checkEmptyFrontAndFindings(ctx context.Context, t *testing.T, r books.TreeReader, prj string) error {
	t.Helper()
	pages, err := r.TreePages(ctx, prj, "arch")
	if err != nil {
		return err
	}
	if len(pages) != 1 || pages[0].Front != nil {
		t.Errorf("arch pages = %+v, want p1 with nil front", pages)
	}
	findings, err := r.TreeFindings(ctx, prj)
	if err != nil {
		return err
	}
	if findings != nil {
		t.Errorf("tree findings = %#v, want nil", findings)
	}
	return nil
}

// 0058_books_json_nulls.sql sets a page's front matter and the tree findings
// that hold JSON null, as Jam wrote empty ones before, to [], and leaves a
// list as it is; the store reads them as it did before.
func TestPgBooksJSONNullsMigration(t *testing.T) {
	ctx := context.Background()
	s := openPgForUnits(t)
	bs := NewPgBookStore(s.Pool(), bookstest.AsIs)
	page := func(id string, front []tree.Field) tree.Page {
		return tree.Page{ID: id, Book: "arch", Title: id, Front: front,
			Doc: &tree.Node{Type: tree.TypeDoc, Content: []*tree.Node{{Type: tree.TypeHeading, Attrs: map[string]any{"id": "n" + id[1:], "level": 1},
				Content: []*tree.Node{{Type: tree.TypeText, Text: id}}}}}}
	}
	for _, prj := range []string{"prj_a", "prj_b"} {
		if _, err := bs.Replace(ctx, prj, books.Set{Commit: "c1"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := bs.SwitchToTree(ctx, "prj_a", []books.TreeBook{{Folder: "arch", Name: "arch", Title: "Arch"}},
		[]tree.Page{page("p1", nil)}, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := bs.SwitchToTree(ctx, "prj_b", []books.TreeBook{{Folder: "arch", Name: "arch", Title: "Arch"}},
		[]tree.Page{page("p2", []tree.Field{{Key: "internal", Value: "true"}})}, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := bs.SetTreeCheck(ctx, "prj_b", []books.Finding{{Level: "error", File: "map.yml", Message: "m"}}, nil); err != nil {
		t.Fatal(err)
	}
	sql, err := migrationFiles.ReadFile("migrations/0058_books_json_nulls.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`UPDATE book_tree_pages SET front = 'null' WHERE project_id = 'prj_a'`,
		`UPDATE book_sets SET tree_findings = 'null' WHERE project_id = 'prj_a'`,
		string(sql),
	} {
		if _, err := s.Pool().Exec(ctx, q); err != nil {
			t.Fatalf("%.60s: %v", q, err)
		}
	}
	rows, err := s.Pool().Query(ctx, `
		SELECT 'page ' || page_id || ' front', front::text FROM book_tree_pages
		UNION ALL SELECT 'set ' || project_id || ' tree_findings', tree_findings::text FROM book_sets`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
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
	for col, want := range map[string]string{
		"page p1 front":           "[]",
		"set prj_a tree_findings": "[]",
		"page p2 front":           `[{"key": "internal", "value": "true"}]`,
		"set prj_b tree_findings": `[{"file": "map.yml", "line": 0, "level": "error", "message": "m"}]`,
	} {
		if v, ok := got[col]; !ok {
			t.Errorf("after 0058 %s is missing", col)
		} else if v != want {
			t.Errorf("after 0058 %s = %s, want %s", col, v, want)
		}
	}
	if err := bs.ViewTree(ctx, "prj_a", func(r books.TreeReader) error {
		return checkEmptyFrontAndFindings(ctx, t, r, "prj_a")
	}); err != nil {
		t.Fatal(err)
	}
}
