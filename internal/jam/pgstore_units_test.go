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
	"github.com/aethons-tools/cove/internal/tracker"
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
		return pgUnitsUnderTest{PgUnitStore: st, s: s}
	})
}

// pgUnitsUnderTest is a PgUnitStore under the conformance suite: a work log
// it records is a channel made in s.
type pgUnitsUnderTest struct {
	*PgUnitStore
	s *PostgresStore
}

func (p pgUnitsUnderTest) newLog(t *testing.T) ident.ID {
	t.Helper()
	proj, _ := p.s.GetProject("units")
	if proj.ID == "" {
		if err := p.s.CreateProject("units"); err != nil {
			t.Fatal(err)
		}
		proj, _ = p.s.GetProject("units")
	}
	key := string(ident.New(ident.Channel))
	ch, err := p.s.CreateChannel(Channel{ProjectID: proj.ID, Kind: SourceWork, Key: key, Label: key})
	if err != nil {
		t.Fatal(err)
	}
	return ch.ID
}

// Migration 0034 backfills a unit for each work_units row: unit.created
// with the ref from the work log's key, an issue.observed of its title and
// URL with the zero updated, then its workers, its reported state and its
// PRs in time order; the store projects their state when it opens. 0035
// then drops the work_units tables.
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
	// A session that is worker twice, and a worker whose start isn't known.
	again, err := s.CreateChannel(Channel{ProjectID: p.ID, Kind: SourceWork, Key: "con_x/ACME-2", Label: "ACME-2"})
	if err != nil {
		t.Fatal(err)
	}
	// Two logs of one key: the live one's unit keeps the ref.
	old, err := s.CreateChannel(Channel{ProjectID: p.ID, Kind: SourceWork, Key: "con_z/K-1", Label: "K-1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ArchiveChannel(old.ID); err != nil {
		t.Fatal(err)
	}
	live, err := s.CreateChannel(Channel{ProjectID: p.ID, Kind: SourceWork, Key: "con_z/K-1", Label: "K-1"})
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)
	h := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Hour) }
	pr := "https://github.com/acme/app/pull/7"
	// Run 0034 and 0035 again over work_units rows, as 0028 made the tables.
	steps := []struct {
		sql  string
		args []any
	}{
		{sql: `DROP TABLE unit_outbox, unit_aliases, unit_state, unit_events, units, adapter_cursors`},
		{sql: `DELETE FROM schema_migrations WHERE version IN (34, 35)`},
		{sql: `CREATE TABLE work_units (channel_id text PRIMARY KEY REFERENCES channels(id) ON DELETE CASCADE,
			title text NOT NULL DEFAULT '', url text NOT NULL DEFAULT '', state text NOT NULL DEFAULT '', state_at timestamptz)`},
		{sql: `CREATE TABLE work_unit_workers (channel_id text NOT NULL REFERENCES work_units(channel_id) ON DELETE CASCADE,
			ord integer NOT NULL, session_id text NOT NULL, label text NOT NULL, started_at timestamptz,
			stopped boolean NOT NULL DEFAULT false, stopped_at timestamptz, PRIMARY KEY (channel_id, ord))`},
		{sql: `CREATE TABLE work_unit_prs (channel_id text NOT NULL REFERENCES work_units(channel_id) ON DELETE CASCADE,
			ord integer NOT NULL, url text NOT NULL, number integer NOT NULL DEFAULT 0, title text NOT NULL DEFAULT '',
			state text NOT NULL, reported_at timestamptz NOT NULL, PRIMARY KEY (channel_id, ord))`},
		{`INSERT INTO work_units VALUES ($1, 'Fix it', 'https://linear.app/acme/issue/ACME-1', 'in-review', $2)`, []any{linear.ID, h(2)}},
		{`INSERT INTO work_unit_workers VALUES ($1, 0, 'ses_a', 'ay', $2, true, $3), ($1, 1, 'ses_b', 'bee', $3, false, NULL)`, []any{linear.ID, t0, h(1)}},
		{`INSERT INTO work_unit_prs VALUES ($1, 0, $2, 7, 'Fix it', 'merged', $3)`, []any{linear.ID, pr, h(2)}},
		{`INSERT INTO work_units (channel_id) VALUES ($1)`, []any{github.ID}},
		{`INSERT INTO work_unit_workers VALUES ($1, 0, 'ses_c', 'sea', NULL, false, NULL)`, []any{github.ID}},
		{`INSERT INTO work_units VALUES ($1, '', '', 'in-progress', $2)`, []any{again.ID, t0}},
		{`INSERT INTO work_unit_workers VALUES ($1, 0, 'ses_a', '', $2, true, NULL), ($1, 1, 'ses_e', '', NULL, true, $3), ($1, 2, 'ses_a', '', $3, false, NULL)`,
			[]any{again.ID, h(5), h(7)}},
		{`INSERT INTO work_units (channel_id, url) VALUES ($1, 'https://example.com/K-1'), ($2, 'https://example.com/K-1')`, []any{old.ID, live.ID}},
		{`INSERT INTO work_unit_workers VALUES ($1, 0, 'ses_f', '', $3, false, NULL), ($2, 0, 'ses_g', '', $3, false, NULL)`, []any{old.ID, live.ID, t0}},
	}
	for _, step := range steps {
		if _, err := s.Pool().Exec(ctx, step.sql, step.args...); err != nil {
			t.Fatalf("%s: %v", step.sql, err)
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
	wantWorkers := []UnitWorker{{Session: "ses_a", Label: "ay", Started: t0, Stopped: true, StoppedAt: h(1)}, {Session: "ses_b", Label: "bee", Started: h(1)}}
	if !reflect.DeepEqual(u.Workers, wantWorkers) {
		t.Errorf("workers =\n%+v\nwant\n%+v", u.Workers, wantWorkers)
	}
	wantPRs := []UnitPR{{URL: pr, Number: 7, Title: "Fix it", State: PRMerged, ReportedAt: h(2)}}
	if !reflect.DeepEqual(u.PRs, wantPRs) {
		t.Errorf("PRs =\n%+v\nwant\n%+v", u.PRs, wantPRs)
	}
	// 0035 dropped the old tables.
	var gone bool
	if err := m.Pool().QueryRow(ctx, `SELECT to_regclass('work_units') IS NULL AND to_regclass('work_unit_workers') IS NULL AND to_regclass('work_unit_prs') IS NULL`).Scan(&gone); err != nil || !gone {
		t.Errorf("work_units tables dropped = %v, %v", gone, err)
	}
	if got, ok := units.UnitByLog(linear.ID); !ok || got.ID != u.ID {
		t.Errorf("UnitByLog = %s, %v", got.ID, ok)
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
	if all := units.List(UnitFilter{Project: p.ID}); len(all) != 5 {
		t.Errorf("List = %d units, want 5", len(all))
	}

	// The session's last turn has the plain ids, so its live stop ends it.
	r, ok := units.UnitByRef("con_x", "ACME-2")
	if !ok {
		t.Fatal("no unit for con_x ACME-2")
	}
	ids = nil
	for _, ev := range units.Events(r.ID, 0, 0) {
		if ev.Kind == KindWorkerStarted || ev.Kind == KindWorkerStopped {
			ids = append(ids, ev.ID)
		}
	}
	if want := []string{"start:ses_a:0", "stop:ses_a:0", "start:ses_e", "stop:ses_e", "start:ses_a"}; !slices.Equal(ids, want) {
		t.Errorf("worker ids = %v, want %v", ids, want)
	}
	if w, ok := r.CurrentWorker(); !ok || w.Session != "ses_a" || len(r.Workers) != 3 {
		t.Errorf("workers = %+v", r.Workers)
	}
	stop := NewUnitEvent(UnitSourceJam, t0.Add(8*time.Hour), WorkerStoppedData{Session: "ses_a", Reason: ReleaseEnded})
	if r, err = units.Append(ctx, r.ID, stop); err != nil {
		t.Fatal(err)
	}
	if w, ok := r.CurrentWorker(); ok {
		t.Errorf("after ses_a's stop, current worker %+v", w)
	}

	// The archived log's unit is native, without the ref's URL.
	k, ok := units.UnitByRef("con_z", "K-1")
	if !ok || k.Log != live.ID {
		t.Fatalf("con_z K-1 = %+v, %v", k, ok)
	}
	var native ident.ID
	var url *string
	if err := m.Pool().QueryRow(ctx, `SELECT id, url FROM units WHERE log_channel_id = $1 AND key IS NULL`, old.ID).Scan(&native, &url); err != nil {
		t.Fatalf("archived log's unit: %v", err)
	}
	if url != nil {
		t.Errorf("native unit url = %q", *url)
	}

	// A deleted log's unit has none.
	if _, err := m.Pool().Exec(ctx, `DELETE FROM channels WHERE id = $1`, old.ID); err != nil {
		t.Fatal(err)
	}
	if n, ok := units.Unit(native); !ok || n.Log != "" {
		t.Errorf("after its log's deletion: log %q, %v", n.Log, ok)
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
	reopened, err := NewPgUnitStore(ctx, m.Pool(), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := reopened.Unit(u.ID); got.Status != UnitDone || got.Seq != 8 {
		t.Errorf("reopened: status %s, seq %d", got.Status, got.Seq)
	}
}

// The adapters' cursors: each connection's, with each of its scopes', kept
// across a restart; a scope the next save doesn't name keeps its own.
func TestPgAdapterCursors(t *testing.T) {
	s := openPgForUnits(t)
	ctx := context.Background()
	c := NewPgAdapterCursors(s.Pool())
	if got, err := c.Cursor(ctx, "con_lin"); err != nil || !reflect.DeepEqual(got, tracker.Cursor{}) {
		t.Fatalf("no cursor = %+v, %v", got, err)
	}
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	cur := tracker.Cursor{Updated: at, Scopes: map[string]time.Time{"ACME": at.Add(time.Minute), "OPS": at}}
	if err := c.SetCursor(ctx, "con_lin", cur); err != nil {
		t.Fatal(err)
	}
	if err := c.SetCursor(ctx, "con_gh", tracker.Cursor{Updated: at.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if got, err := NewPgAdapterCursors(s.Pool()).Cursor(ctx, "con_lin"); err != nil || !reflect.DeepEqual(got, cur) {
		t.Fatalf("read back = %+v, %v; want %+v", got, err, cur)
	}
	next := tracker.Cursor{Updated: at.Add(2 * time.Minute), Scopes: map[string]time.Time{"OPS": at.Add(2 * time.Minute)}}
	if err := c.SetCursor(ctx, "con_lin", next); err != nil {
		t.Fatal(err)
	}
	want := tracker.Cursor{Updated: at.Add(2 * time.Minute), Scopes: map[string]time.Time{"ACME": at.Add(time.Minute), "OPS": at.Add(2 * time.Minute)}}
	if got, _ := c.Cursor(ctx, "con_lin"); !reflect.DeepEqual(got, want) {
		t.Fatalf("after a save = %+v, want %+v", got, want)
	}
	if got, _ := c.Cursor(ctx, "con_gh"); !reflect.DeepEqual(got, tracker.Cursor{Updated: at.Add(time.Hour)}) {
		t.Fatalf("another connection's = %+v", got)
	}
}
