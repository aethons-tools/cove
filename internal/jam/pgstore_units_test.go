//go:build integration

package jam

import (
	"context"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
)

// openPgForUnits opens the Postgres store at JAM_TEST_POSTGRES_DSN, emptied
// (skips without one).
func openPgForUnits(t *testing.T) *PostgresStore {
	t.Helper()
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the Postgres store integration tests")
	}
	s, err := NewPostgresStore(context.Background(), dsn, nil)
	if err != nil {
		t.Fatalf("NewPostgresStore: %v", err)
	}
	t.Cleanup(s.Close)
	if err := s.TruncateAllForTest(context.Background()); err != nil {
		t.Fatalf("TruncateAllForTest: %v", err)
	}
	return s
}

// TestPgUnitStore runs the UnitStore conformance suite on Postgres.
func TestPgUnitStore(t *testing.T) {
	s := openPgForUnits(t)
	testUnitStore(t, func(pub UnitPublisher) unitStoreUnderTest {
		if err := s.TruncateAllForTest(context.Background()); err != nil {
			t.Fatal(err)
		}
		st, err := NewPgUnitStore(context.Background(), s.Pool(), pub, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return st
	})
}

// Migration 0034 backfills a unit for each work_units row: unit.created
// with the ref from the work log's key, an issue.observed of its title and
// URL with the zero updated, then its workers, its reported state and its
// PRs in time order; the store projects their state when it opens.
func TestPgUnitsBackfill(t *testing.T) {
	s := openPgForUnits(t)
	ctx := context.Background()
	if err := s.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	p, _ := s.GetProject("acme")
	linear, err := s.CreateChannel(Channel{ProjectID: p.ID, Kind: SourceWork, Key: "con_x/ACME-1", Label: "ACME-1"})
	if err != nil {
		t.Fatal(err)
	}
	github, err := s.CreateChannel(Channel{ProjectID: p.ID, Kind: SourceWork, Key: "con_y/acme/app#12", Label: "acme/app#12"})
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)
	pr := "https://github.com/acme/app/pull/7"
	for _, step := range []error{
		s.StartUnitWorker(linear.ID, UnitWorker{Session: "ses_a", Label: "ay", Started: t0}, UnitIssue{Title: "Fix it", URL: "https://linear.app/acme/issue/ACME-1"}),
		s.StartUnitWorker(linear.ID, UnitWorker{Session: "ses_b", Label: "bee", Started: t0.Add(time.Hour)}, UnitIssue{}),
		s.ReportUnit(linear.ID, ReportInReview, pr, t0.Add(2*time.Hour)),
		s.SetUnitPR(linear.ID, pr, PRStatus{Title: "Fix it", State: PRMerged}),
		s.StartUnitWorker(github.ID, UnitWorker{Session: "ses_c", Label: "sea"}, UnitIssue{}),
	} {
		if step != nil {
			t.Fatal(step)
		}
	}
	// Run 0034 again over these rows.
	for _, stmt := range []string{
		`DROP TABLE unit_outbox, unit_aliases, unit_state, unit_events, units, adapter_cursors`,
		`DELETE FROM schema_migrations WHERE version = 34`,
	} {
		if _, err := s.Pool().Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	m, err := NewPostgresStore(ctx, os.Getenv("JAM_TEST_POSTGRES_DSN"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	units, err := NewPgUnitStore(ctx, m.Pool(), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	u, ok := units.UnitByRef("con_x", "ACME-1")
	if !ok {
		t.Fatal("no unit for con_x ACME-1")
	}
	if _, err := ident.Parse(string(u.ID)); err != nil || u.ID.Kind() != ident.WorkUnit {
		t.Errorf("unit id %q: %v", u.ID, err)
	}
	if u.Project != p.ID || u.Log != linear.ID || *u.Ref != (UnitRef{Connection: "con_x", Key: "ACME-1", URL: "https://linear.app/acme/issue/ACME-1"}) {
		t.Errorf("identity = project %s, log %s, ref %+v", u.Project, u.Log, *u.Ref)
	}
	if u.Title != "Fix it" || u.URL != "https://linear.app/acme/issue/ACME-1" || !u.Updated.IsZero() {
		t.Errorf("issue = %q %q, updated %v", u.Title, u.URL, u.Updated)
	}
	if u.Status != UnitInReview || u.Reported == nil || *u.Reported != (UnitReport{State: ReportInReview, At: t0.Add(2 * time.Hour)}) {
		t.Errorf("status %s, reported %+v", u.Status, u.Reported)
	}
	want, _ := m.WorkUnit(linear.ID)
	if !reflect.DeepEqual(u.Workers, want.Workers) {
		t.Errorf("workers =\n%+v\nwant\n%+v", u.Workers, want.Workers)
	}
	if !reflect.DeepEqual(u.PRs, want.PRs) {
		t.Errorf("PRs =\n%+v\nwant\n%+v", u.PRs, want.PRs)
	}
	evs := units.Events(u.ID, 0, 0)
	var kinds []UnitEventKind
	var ids []string
	for i, ev := range evs {
		if ev.Seq != int64(i+1) || ev.Source != UnitSourceJam || (i > 0 && ev.At.Before(evs[i-1].At)) {
			t.Errorf("event %d = %+v", i, ev)
		}
		kinds = append(kinds, ev.Kind)
		ids = append(ids, ev.ID)
	}
	wantKinds := []UnitEventKind{KindUnitCreated, KindIssueObserved, KindWorkerStarted, KindWorkerStopped, KindWorkerStarted, KindUnitReported, KindPRObserved}
	if !slices.Equal(kinds, wantKinds) {
		t.Fatalf("kinds = %v, want %v", kinds, wantKinds)
	}
	if _, err := ident.Parse("wrk_" + ids[0]); err != nil {
		t.Errorf("unit.created id %q: %v", ids[0], err)
	}
	if got := ids[1:5]; !slices.Equal(got, []string{"con_x:ACME-1:0001-01-01T00:00:00Z", "start:ses_a", "stop:ses_a", "start:ses_b"}) {
		t.Errorf("ids = %v", got)
	}
	if ids[6] != "pr:acme/app#7:merged" {
		t.Errorf("pr.observed id = %q", ids[6])
	}

	g, ok := units.UnitByRef("con_y", "acme/app#12")
	if !ok {
		t.Fatal("no unit for con_y acme/app#12")
	}
	if w, ok := g.CurrentWorker(); !ok || w.Session != "ses_c" || w.Label != "sea" || g.Status != UnitBacklog || g.Log != github.ID {
		t.Errorf("unit = %+v", g)
	}
	if all := units.List(UnitFilter{Project: p.ID}); len(all) != 2 {
		t.Errorf("List = %d units, want 2", len(all))
	}

	// The adapter's first read sets the issue id, and it isn't out of date.
	obs := NewUnitEvent("con_x", t0, IssueObservedData{Updated: t0, Issue: ptrTo("uuid-1"), Status: ptrTo(UnitDone)})
	if _, err := units.Append(ctx, u.ID, obs); err != nil {
		t.Fatal(err)
	}
	if got, ok := units.UnitByIssue("con_x", "uuid-1"); !ok || got.ID != u.ID || got.Status != UnitDone {
		t.Errorf("after the first read: %+v, %v", got, ok)
	}
	// Reopening projects nothing again.
	again, err := NewPgUnitStore(ctx, m.Pool(), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := again.Unit(u.ID); got.Status != UnitDone || got.Seq != 8 {
		t.Errorf("reopened: status %s, seq %d", got.Status, got.Seq)
	}
}
