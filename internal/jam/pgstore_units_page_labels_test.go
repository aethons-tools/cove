//go:build integration

package jam

import (
	"context"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books/bookstest"
	"github.com/aethons-tools/cove/internal/ident"
)

// Migration 0049 turns the page: labels of each unit of Jam's own into its
// pages by book_page_aliases, with a unit.edited the state is projected
// from again: a label that names no page stays, a unit with none that
// names a page is left alone, and so is a unit its tracker still backs.
func TestPgUnitsPageLabelsMigration(t *testing.T) {
	s := openPgForUnits(t)
	ctx := context.Background()
	if err := s.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	p, _ := s.GetProject("acme")
	if err := NewPgBookStore(s.Pool(), bookstest.AsIs).CreateBookSet(ctx, string(p.ID)); err != nil {
		t.Fatal(err)
	}
	// Two pages had the label arch/books: the first id by byte wins.
	if _, err := s.Pool().Exec(ctx, `INSERT INTO book_page_aliases (project_id, folder, path, label, page_id) VALUES
		($1, 'help', 'start', 'help/start', 'p6r'), ($1, 'architecture', 'books', 'arch/books', 'p1w9'),
		($1, 'architecture', 'old/books', 'arch/books', 'p1w7')`, p.ID); err != nil {
		t.Fatal(err)
	}
	units, err := NewPgUnitStore(ctx, s.Pool(), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	units.KeyPrefixes(func(ident.ID) (string, bool) { return "ACME", true })
	create := func(f UnitFields) UnitState {
		t.Helper()
		f.Title = "a unit"
		u, err := units.Create(ctx, p.ID, f, "")
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	tracked := func(key string, labels ...string) UnitState {
		t.Helper()
		u, err := units.CreateRef(ctx, p.ID, &UnitRef{Connection: "con_lin", Key: key, Issue: "iss-" + key}, false)
		if err != nil {
			t.Fatal(err)
		}
		st, err := units.Append(ctx, u.ID, NewUnitEvent("con_lin", at, IssueObservedData{Updated: at, Title: ptrTo("tracked"), Status: ptrTo(UnitTodo), Labels: &labels}))
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	mixed := create(UnitFields{Labels: []string{"bug", "page:help/start", "page:gone", "page:arch/books"}, Pages: []string{"p1w7", "p9"}})
	only := create(UnitFields{Labels: []string{"page:help/start"}})
	none := create(UnitFields{Labels: []string{"page:gone", "idea"}})
	backed := tracked("LIN-1", "page:help/start")
	cut := tracked("LIN-2", "x", "page:arch/books")
	if cut, err = units.Append(ctx, cut.ID, NewUnitEvent(UnitSourceJam, at, CutoverOf(cut, LabelPrefixes{}, nil, nil, p.ID))); err != nil || !cut.Own() {
		t.Fatalf("cutover: own %v, %v", cut.Own(), err)
	}

	// Run the migration as an upgrade does.
	if _, err := s.Pool().Exec(ctx, `DELETE FROM schema_migrations WHERE version = 49`); err != nil {
		t.Fatal(err)
	}
	m, err := NewPostgresStore(ctx, os.Getenv("JAM_TEST_POSTGRES_DSN"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	after, err := NewPgUnitStore(ctx, m.Pool(), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name          string
		was           UnitState
		labels, pages []string
	}{
		{"mixed", mixed, []string{"bug", "page:gone"}, []string{"p1w7", "p9", "p6r"}},
		{"only", only, nil, []string{"p6r"}},
		{"cut", cut, []string{"x"}, []string{"p1w7"}},
	} {
		got, ok := after.Unit(c.was.ID)
		if !ok {
			t.Fatalf("%s: gone", c.name)
		}
		if !slices.Equal(got.Labels, c.labels) || !slices.Equal(got.Pages, c.pages) || got.Seq != c.was.Seq+1 {
			t.Errorf("%s: labels %q, pages %q, seq %d; want %q, %q, %d", c.name, got.Labels, got.Pages, got.Seq, c.labels, c.pages, c.was.Seq+1)
		}
		evs := after.Events(c.was.ID, c.was.Seq, 0)
		if len(evs) != 1 || evs[0].Kind != KindUnitEdited || evs[0].ID != "page-labels" || evs[0].Source != UnitSourceJam {
			t.Fatalf("%s: events after the migration %+v; want one unit.edited, page-labels", c.name, evs)
		}
		if again := ProjectUnit(after.Events(c.was.ID, 0, 0), nil); !slices.Equal(again.Labels, got.Labels) || !slices.Equal(again.Pages, got.Pages) {
			t.Errorf("%s: its events project labels %q, pages %q; the state has %q, %q", c.name, again.Labels, again.Pages, got.Labels, got.Pages)
		}
		if got.Status != c.was.Status || got.UnitKey != c.was.UnitKey || got.Title != c.was.Title {
			t.Errorf("%s: status %q, key %q, title %q; want them kept", c.name, got.Status, got.UnitKey, got.Title)
		}
	}
	for name, was := range map[string]UnitState{"none": none, "backed": backed} {
		if got, _ := after.Unit(was.ID); got.Seq != was.Seq || !reflect.DeepEqual(got.Labels, was.Labels) || len(got.Pages) != 0 {
			t.Errorf("%s: seq %d, labels %q, pages %q; want it left alone (seq %d, %q)", name, got.Seq, got.Labels, got.Pages, was.Seq, was.Labels)
		}
	}
}
