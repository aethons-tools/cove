//go:build integration

package jam

import (
	"context"
	"errors"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/bookstest"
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

// ReplaceChecked stores an import and its Check in one transaction: a
// Check that fails to save leaves the import unstored.
func TestPgBookStoreReplaceCheckedIsOneStep(t *testing.T) {
	ctx := context.Background()
	s := openPgForUnits(t)
	if err := s.TruncateAllForTest(ctx); err != nil {
		t.Fatal(err)
	}
	bs := NewPgBookStore(s.Pool(), bookstest.AsIs)
	set := func(commit, text string) books.Set {
		return books.Set{Commit: commit, Books: []books.BookFiles{{
			Book:  books.Book{Name: "help", Folder: "help"},
			Files: []books.File{{Path: "a.md", Data: []byte(text)}},
		}}}
	}
	const prj = "prj_a"
	if _, err := bs.ReplaceChecked(ctx, prj, set("c1", "# One\n"), nil, nil); err != nil {
		t.Fatal(err)
	}
	// The Check's save fails when its findings say so.
	for _, q := range []string{
		`CREATE OR REPLACE FUNCTION books_test_fail_check() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.findings::text LIKE '%fail the save%' THEN RAISE EXCEPTION 'the Check failed to save'; END IF;
			RETURN NEW;
		END $$`,
		`DROP TRIGGER IF EXISTS books_test_fail_check ON book_sets`,
		`CREATE TRIGGER books_test_fail_check BEFORE UPDATE OF findings ON book_sets FOR EACH ROW EXECUTE FUNCTION books_test_fail_check()`,
	} {
		if _, err := s.Pool().Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = s.Pool().Exec(ctx, `DROP TRIGGER IF EXISTS books_test_fail_check ON book_sets`)
		_, _ = s.Pool().Exec(ctx, `DROP FUNCTION IF EXISTS books_test_fail_check()`)
	})
	fail := []books.Finding{{Level: "info", File: "help/a.md", Message: "fail the save"}}
	if _, err := bs.ReplaceChecked(ctx, prj, set("c2", "# Two\n"), fail, nil); err == nil {
		t.Fatal("ReplaceChecked with a Check that fails to save succeeded")
	}
	if c, _ := bs.Commit(ctx, prj); c != "c1" {
		t.Errorf("Commit = %q; want c1", c)
	}
	if f, _ := bs.File(ctx, prj, "help", "a.md"); string(f.Data) != "# One\n" {
		t.Errorf("a.md = %q; want c1's", f.Data)
	}
	// The retry is a change.
	changed, err := bs.ReplaceChecked(ctx, prj, set("c2", "# Two\n"), nil, nil)
	if err != nil || !changed {
		t.Errorf("retry = %v, %v; want a change", changed, err)
	}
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
		u, err := us.Create(ctx, project, ref, false)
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
	// A second spec on a unit is refused.
	if _, err := bs.CreateRequest(ctx, string(prj), books.Request{ID: "ENG-9", Unit: string(moved.ID), Config: []byte("title: x\n")}); !errors.Is(err, books.ErrExists) {
		t.Errorf("a second spec on ENG-5 = %v; want ErrExists", err)
	}
}
