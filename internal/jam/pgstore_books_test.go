//go:build integration

package jam

import (
	"context"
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
}

// 0044_books_drop_copy_cursors.sql dropped book_sets.copy_cursors.
func TestPgBookSetsHaveNoCopyCursors(t *testing.T) {
	s := openPgForUnits(t)
	var n int
	if err := s.Pool().QueryRow(context.Background(),
		`SELECT count(*) FROM information_schema.columns
		 WHERE table_schema = current_schema() AND table_name = 'book_sets' AND column_name = 'copy_cursors'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("book_sets has copy_cursors after the migrations")
	}
}
