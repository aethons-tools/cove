//go:build integration

package jam

import (
	"context"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/bookstest"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/ident"
)

// 0055_books_applied_at.sql, run as an upgrade does: an applied request
// takes the time its unit first became done, by any event that sets the
// status, and one whose unit never did, one on no unit, and an open one
// keep none.
func TestPgBooksAppliedAtMigration(t *testing.T) {
	ctx := context.Background()
	s := openPgForUnits(t)
	if err := s.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	p, _ := s.GetProject("acme")
	units, err := NewPgUnitStore(ctx, s.Pool(), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	units.KeyPrefixes(func(ident.ID) (string, bool) { return "ACME", true })
	at := func(h int) time.Time { return time.Date(2026, 12, 1, h, 0, 0, 0, time.UTC) }
	unit := func(evs ...UnitEvent) UnitState {
		t.Helper()
		u, err := units.Create(ctx, p.ID, UnitFields{Title: "a unit"}, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range evs {
			if u, err = units.Append(ctx, u.ID, ev); err != nil {
				t.Fatal(err)
			}
		}
		return u
	}
	moved := func(h int, st UnitStatus) UnitEvent {
		return NewUnitEvent(UnitSourceJam, at(h), StatusMovedData{Status: st})
	}
	twice := unit(moved(1, UnitDone), moved(2, UnitTodo), moved(3, UnitDone), moved(4, UnitCanceled)) // first done at 1
	reported := unit(moved(1, UnitInProgress), NewUnitEvent(UnitSourceJam, at(2), UnitReportedData{State: ReportDone}))
	never := unit(moved(1, UnitTodo))
	open := unit(moved(1, UnitDone))
	tracked, err := units.CreateRef(ctx, p.ID, &UnitRef{Connection: "con_lin", Key: "LIN-1", Issue: "iss-1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range []struct {
		h  int
		st UnitStatus
	}{{1, UnitTodo}, {5, UnitDone}} {
		if _, err := units.Append(ctx, tracked.ID, NewUnitEvent("con_lin", at(o.h), IssueObservedData{Updated: at(o.h), Title: ptrTo("tracked"), Status: ptrTo(o.st)})); err != nil {
			t.Fatal(err)
		}
	}

	bs := NewPgBookStore(s.Pool(), bookstest.AsIs)
	prj := string(p.ID)
	if _, err := bs.Replace(ctx, prj, books.Set{Commit: "c1"}); err != nil {
		t.Fatal(err)
	}
	pg := tree.Page{ID: "p1", Book: "help", Title: "Start", Doc: &tree.Node{Type: tree.TypeDoc}}
	bk := []books.TreeBook{{Folder: "help", Name: "help", Title: "Help", Nav: []books.NavEntry{{Page: "p1"}}}}
	reqs := []books.TreeRequest{
		{ID: "COV-1", Unit: string(twice.ID), Title: "One", Base: 1, State: books.Applied, Version: 1},
		{ID: "COV-2", Unit: string(never.ID), Title: "Two", Base: 1, State: books.Applied, Version: 1},
		{ID: "COV-3", Title: "Three", Base: 1, State: books.Applied, Version: 1},
		{ID: "COV-4", Unit: string(open.ID), Title: "Four", Base: 1, State: books.Approved, Version: 1},
		{ID: "COV-5", Unit: string(reported.ID), Title: "Five", Base: 1, State: books.Applied, Version: 1},
		{ID: "COV-6", Unit: string(tracked.ID), Title: "Six", Base: 1, State: books.Applied, Version: 1},
	}
	if err := bs.SwitchToTree(ctx, prj, bk, []tree.Page{pg}, nil, reqs, nil); err != nil {
		t.Fatal(err)
	}
	sql, err := migrationFiles.ReadFile("migrations/0055_books_applied_at.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`ALTER TABLE book_tree_requests DROP COLUMN applied_at`, string(sql)} {
		if _, err := s.Pool().Exec(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	got, err := bs.TreeRequests(ctx, prj)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]time.Time{"COV-1": at(1), "COV-5": at(2), "COV-6": at(5)}
	for _, r := range got {
		if !r.Applied.Equal(want[r.ID]) {
			t.Errorf("%s applied = %v; want %v", r.ID, r.Applied, want[r.ID])
		}
	}
}
