//go:build integration

package allocpg

import (
	"context"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/aethons-tools/cove/internal/allocator"
)

// ephemeral builds an ephemeral acme/worker grant request for id.
func ephemeral(id string) allocator.Request {
	return allocator.Request{Project: "acme", Role: "worker", ReservationID: id, Kind: allocator.SessionEphemeral}
}

// row is the projection the events test helper returns.
type row struct {
	revision      int64
	kind          string
	reservationID string
}

// events reads a stream ordered by revision (test-only helper).
func (s *Store) events(ctx context.Context, streamID string) ([]row, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT stream_revision, kind, reservation_id FROM alloc_events
		 WHERE stream_id = $1 ORDER BY stream_revision`, streamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.revision, &r.kind, &r.reservationID); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// newTestStore opens a pool from JAM_TEST_POSTGRES_DSN (skipping when unset),
// applies migrations via New, and truncates alloc_events for a clean case.
func newTestStore(t *testing.T) *Store {
	t.Helper()
	dsn := os.Getenv("JAM_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set JAM_TEST_POSTGRES_DSN to run the allocpg event-store integration tests")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(pool.Close)
	s, err := New(context.Background(), pool, nil)
	if err != nil {
		t.Fatalf("allocpg.New: %v", err)
	}
	if _, err := pool.Exec(context.Background(), `TRUNCATE alloc_events`); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	return s
}

// New applies migrations; the table exists and Record appends sequential revisions.
func TestAllocpg_RecordAppendsSequentialRevisions(t *testing.T) {
	st := newTestStore(t)
	ev := allocator.Event{Category: "acme", Project: "acme", Role: "worker", Kind: allocator.KindReservationGranted, ReservationID: "cove-AET-1"}
	for i := 0; i < 3; i++ {
		if err := st.Record(context.Background(), ev); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := st.events(context.Background(), "acme/worker")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0].revision != 1 || rows[2].revision != 3 {
		t.Fatalf("revisions not 1..3: %+v", rows)
	}
	if rows[0].kind != string(allocator.KindReservationGranted) || rows[0].reservationID != "cove-AET-1" {
		t.Fatalf("unexpected first row: %+v", rows[0])
	}
}

// The UNIQUE(stream_id, stream_revision) gate rejects a duplicate revision — the
// OCC primitive. A raw duplicate INSERT must fail with a unique violation.
func TestAllocpg_DuplicateRevisionRejected(t *testing.T) {
	st := newTestStore(t)
	ins := func(rev int64) error {
		_, err := st.pool.Exec(context.Background(),
			`INSERT INTO alloc_events (category, stream_id, stream_revision, kind) VALUES ($1,$2,$3,$4)`,
			"acme", "acme/worker", rev, "reservation_granted")
		return err
	}
	if err := ins(1); err != nil {
		t.Fatal(err)
	}
	if err := ins(1); !isUniqueViolation(err) {
		t.Fatalf("expected unique violation on duplicate revision, got %v", err)
	}
}

// Outstanding folds a (project, role) stream to granted − released — the ledger
// count the Slice-4 cutover will make authoritative.
func TestAllocpg_OutstandingCountsGrantsMinusReleases(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	grant := allocator.Event{Category: "acme", Project: "acme", Role: "worker", Kind: allocator.KindReservationGranted}
	rel := allocator.Event{Category: "acme", Project: "acme", Role: "worker", Kind: allocator.KindReservationReleased}
	for i := 0; i < 3; i++ {
		if err := st.Record(ctx, grant); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Record(ctx, rel); err != nil {
		t.Fatal(err)
	}
	got, err := st.Outstanding(ctx, "acme", "worker")
	if err != nil {
		t.Fatal(err)
	}
	if got != 2 { // 3 granted − 1 released
		t.Fatalf("Outstanding = %d, want 2", got)
	}
}

// Grant is the atomic OCC admission gate: it appends a ReservationGranted iff
// Outstanding < budget. With budget 2 the first two grant and the third is denied;
// releasing one frees a slot so the next grant succeeds again.
func TestAllocpg_GrantHonorsBudget(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	for i, want := range []bool{true, true, false} {
		got, err := st.Grant(ctx, ephemeral("cove-"+strconv.Itoa(i)), allocator.Caps{Kind: 2})
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("grant %d = %v, want %v", i, got, want)
		}
	}
	// release one → a slot frees → next grant succeeds
	if err := st.Record(ctx, allocator.Event{Category: "acme", Project: "acme", Role: "worker", Kind: allocator.KindReservationReleased}); err != nil {
		t.Fatal(err)
	}
	got, err := st.Grant(ctx, ephemeral("cove-after-release"), allocator.Caps{Kind: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !got {
		t.Fatal("expected grant after a release freed a slot")
	}
}

// idset projects a reservation slice to a presence set keyed by reservation id.
func idset(rs []allocator.Reservation) map[string]bool {
	m := make(map[string]bool, len(rs))
	for _, r := range rs {
		m[r.ReservationID] = true
	}
	return m
}

// OutstandingReservations returns the net-outstanding reservations (granted −
// released > 0 per reservation id) whose latest grant predates the cutoff.
// Reservation ids recur across dispatch cycles, so this must be a net count, not a
// "has no released row" test: a reservation released then re-granted is outstanding
// again. A future cutoff qualifies every age.
func TestAllocpg_OutstandingReservations_NetCountAndAge(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	g := func(id string) {
		if _, err := st.Grant(ctx, ephemeral(id), allocator.Caps{Kind: 100}); err != nil {
			t.Fatal(err)
		}
	}
	rel := func(id string) {
		if err := st.Record(ctx, allocator.Event{Category: "acme", Project: "acme", Role: "worker", Kind: allocator.KindReservationReleased, ReservationID: id}); err != nil {
			t.Fatal(err)
		}
	}
	g("a")
	g("b")
	g("c")
	rel("b")                                                               // a,c outstanding; b released
	rel("c")                                                               // c released ...
	g("c")                                                                 // ... then re-granted ⇒ outstanding again (net 1)
	got, err := st.OutstandingReservations(ctx, time.Now().Add(time.Hour)) // future cutoff ⇒ all ages qualify
	if err != nil {
		t.Fatal(err)
	}
	ids := idset(got)
	if !ids["a"] || !ids["c"] || ids["b"] || len(got) != 2 {
		t.Fatalf("outstanding = %v, want {a,c}", got)
	}
	for _, r := range got {
		if r.Project != "acme" || r.Role != "worker" {
			t.Fatalf("unexpected (project,role): %+v", r)
		}
	}
}

// A grace-window cutoff in the past excludes reservations whose latest grant is
// newer than the cutoff — the in-flight-raise guard.
func TestAllocpg_OutstandingReservations_GraceWindowExcludesRecent(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	if _, err := st.Grant(ctx, ephemeral("fresh"), allocator.Caps{Kind: 100}); err != nil {
		t.Fatal(err)
	}
	got, err := st.OutstandingReservations(ctx, time.Now().Add(-time.Hour)) // cutoff an hour ago
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("fresh grant should be inside the grace window, got %v", got)
	}
}

// A granted reservation lands as a ReservationGranted event at head+1 carrying the
// reservation id — so the append is on the same stream Outstanding folds.
func TestAllocpg_GrantAppendsGrantedEvent(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	got, err := st.Grant(ctx, ephemeral("cove-AET-7"), allocator.Caps{Kind: 3})
	if err != nil || !got {
		t.Fatalf("Grant = %v, %v; want true, nil", got, err)
	}
	rows, err := st.events(ctx, "acme/worker")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].revision != 1 ||
		rows[0].kind != string(allocator.KindReservationGranted) || rows[0].reservationID != "cove-AET-7" {
		t.Fatalf("unexpected rows after grant: %+v", rows)
	}
}

// Existing rows (and a Record that names no session kind) are ephemeral — the
// 0002 migration's column default — so today's counts are unchanged.
func TestAllocpg_DefaultsToEphemeral(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	if err := st.Record(ctx, allocator.Event{Category: "acme", Project: "acme", Role: "worker", Kind: allocator.KindReservationGranted, ReservationID: "r"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.pool.Exec(ctx,
		`INSERT INTO alloc_events (category, stream_id, stream_revision, kind, reservation_id) VALUES ('acme','acme/worker',2,'reservation_granted','raw')`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := st.pool.QueryRow(ctx, `SELECT COUNT(*) FROM alloc_events WHERE session_kind = 'ephemeral'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("ephemeral rows = %d, want 2", n)
	}
}

// A cap applies to its own kind only: personal grants do not consume ephemeral
// capacity.
func TestAllocpg_Grant_CapsPerSessionKind(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	req := func(id string, k allocator.SessionKind) allocator.Request {
		return allocator.Request{Project: "acme", Role: "worker", ReservationID: id, Kind: k, Owner: "brent"}
	}
	for _, id := range []string{"p1", "p2"} {
		if ok, err := st.Grant(ctx, req(id, allocator.SessionPersonal), allocator.Caps{Kind: 5}); err != nil || !ok {
			t.Fatalf("personal %s: %v,%v", id, ok, err)
		}
	}
	if ok, err := st.Grant(ctx, req("e1", allocator.SessionEphemeral), allocator.Caps{Kind: 1}); err != nil || !ok {
		t.Fatalf("e1 should grant (personals don't count): %v,%v", ok, err)
	}
	if ok, err := st.Grant(ctx, req("e2", allocator.SessionEphemeral), allocator.Caps{Kind: 1}); err != nil || ok {
		t.Fatalf("e2 should be denied: ephemeral cap 1 reached: %v,%v", ok, err)
	}
	// ... while the personal kind still has its own headroom.
	if ok, err := st.Grant(ctx, req("p3", allocator.SessionPersonal), allocator.Caps{Kind: 3}); err != nil || !ok {
		t.Fatalf("p3 should grant (2 personal < 3): %v,%v", ok, err)
	}
}

// A release inherits the kind of the reservation's latest grant, so per-kind
// counts net correctly without release callers knowing the kind.
func TestAllocpg_Release_InheritsSessionKind(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	r := allocator.Request{Project: "acme", Role: "worker", ReservationID: "p1", Kind: allocator.SessionPersonal, Owner: "brent"}
	if ok, err := st.Grant(ctx, r, allocator.Caps{Kind: 1}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := st.Record(ctx, allocator.Event{Category: "acme", Project: "acme", Role: "worker", Kind: allocator.KindReservationReleased, ReservationID: "p1"}); err != nil {
		t.Fatal(err)
	}
	var kind, owner string
	if err := st.pool.QueryRow(ctx,
		`SELECT session_kind, session_owner FROM alloc_events WHERE kind = $1 AND reservation_id = 'p1'`,
		string(allocator.KindReservationReleased)).Scan(&kind, &owner); err != nil {
		t.Fatal(err)
	}
	if kind != string(allocator.SessionPersonal) || owner != "brent" {
		t.Fatalf("release recorded kind=%q owner=%q, want personal/brent", kind, owner)
	}
	if ok, err := st.Grant(ctx, allocator.Request{Project: "acme", Role: "worker", ReservationID: "p2", Kind: allocator.SessionPersonal}, allocator.Caps{Kind: 1}); err != nil || !ok {
		t.Fatalf("p2 should grant once p1's personal slot is released: %v,%v", ok, err)
	}
}

// OutstandingReservations reports each reservation's session kind, name, and
// owner from its latest grant.
func TestAllocpg_OutstandingReservations_ReportsSessionFields(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	if ok, err := st.Grant(ctx, allocator.Request{Project: "acme", Role: "worker", ReservationID: "p1", Kind: allocator.SessionPersonal, Owner: "brent"}, allocator.Caps{Kind: 1}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if ok, err := st.Grant(ctx, allocator.Request{Project: "acme", Role: "worker", ReservationID: "s1", Kind: allocator.SessionStanding, Name: "triage"}, allocator.Caps{Kind: 1}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if ok, err := st.Grant(ctx, ephemeral("e1"), allocator.Caps{Kind: 1}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	got, err := st.OutstandingReservations(ctx, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]allocator.Reservation{}
	for _, r := range got {
		by[r.ReservationID] = r
	}
	if r := by["p1"]; r.SessionKind != allocator.SessionPersonal || r.Owner != "brent" {
		t.Fatalf("p1 = %+v, want personal owned by brent", r)
	}
	if r := by["s1"]; r.SessionKind != allocator.SessionStanding || r.Name != "triage" {
		t.Fatalf("s1 = %+v, want standing named triage", r)
	}
	if r := by["e1"]; r.SessionKind != allocator.SessionEphemeral || r.Project != "acme" || r.Role != "worker" {
		t.Fatalf("e1 = %+v, want ephemeral acme/worker", r)
	}
}

// personal builds a personal acme/worker grant request for id owned by owner.
func personal(id, owner string) allocator.Request {
	return allocator.Request{Project: "acme", Role: "worker", ReservationID: id, Kind: allocator.SessionPersonal, Owner: owner}
}

// The pool cap (Caps.Kind) bounds personal sessions across all owners.
func TestAllocpg_Grant_PersonalPoolCapAcrossOwners(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	caps := allocator.Caps{Kind: 2, Owner: 5}
	if ok, err := st.Grant(ctx, personal("pa", "alice"), caps); err != nil || !ok {
		t.Fatalf("alice: %v,%v", ok, err)
	}
	if ok, err := st.Grant(ctx, personal("pb", "bob"), caps); err != nil || !ok {
		t.Fatalf("bob: %v,%v", ok, err)
	}
	if ok, err := st.Grant(ctx, personal("pc", "carol"), caps); err != nil || ok {
		t.Fatalf("carol should be denied: pool cap 2 reached: %v,%v", ok, err)
	}
}

// The owner cap (Caps.Owner) bounds one owner's personal sessions without
// blocking another owner; a release frees the owner's slot (the release
// inherits the owner from the grant).
func TestAllocpg_Grant_PersonalOwnerCap(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	caps := allocator.Caps{Kind: 10, Owner: 1}
	if ok, err := st.Grant(ctx, personal("a1", "alice"), caps); err != nil || !ok {
		t.Fatalf("alice #1: %v,%v", ok, err)
	}
	if ok, err := st.Grant(ctx, personal("a2", "alice"), caps); err != nil || ok {
		t.Fatalf("alice #2 should be denied: owner cap 1 reached: %v,%v", ok, err)
	}
	if ok, err := st.Grant(ctx, personal("b1", "bob"), caps); err != nil || !ok {
		t.Fatalf("bob should be granted (his own owner count is 0): %v,%v", ok, err)
	}
	if err := st.Record(ctx, allocator.Event{Category: "acme", Project: "acme", Role: "worker", Kind: allocator.KindReservationReleased, ReservationID: "a1"}); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.Grant(ctx, personal("a2", "alice"), caps); err != nil || !ok {
		t.Fatalf("alice #2 should grant once a1 is released: %v,%v", ok, err)
	}
}

// Caps.Owner == 0 means no per-owner cap: only the pool cap applies.
func TestAllocpg_Grant_ZeroOwnerCapIsPoolOnly(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	for _, id := range []string{"a1", "a2", "a3"} {
		if ok, err := st.Grant(ctx, personal(id, "alice"), allocator.Caps{Kind: 3}); err != nil || !ok {
			t.Fatalf("%s: %v,%v", id, ok, err)
		}
	}
	if ok, err := st.Grant(ctx, personal("a4", "alice"), allocator.Caps{Kind: 3}); err != nil || ok {
		t.Fatalf("a4 should be denied by the pool cap: %v,%v", ok, err)
	}
}

// RewriteRefs re-keys events recorded by project and owner name to ids, so
// the outstanding count carries over; running it again changes nothing.
func TestAllocpg_RewriteRefs(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	for _, ev := range []allocator.Event{
		{Category: "acme", Project: "acme", Role: "worker", Kind: allocator.KindReservationGranted, ReservationID: "r1"},
		{Category: "acme", Project: "acme", Role: "worker", Kind: allocator.KindReservationGranted, ReservationID: "r2", SessionKind: allocator.SessionPersonal, Owner: "alice"},
		{Category: "acme-two", Project: "acme-two", Role: "worker", Kind: allocator.KindReservationGranted, ReservationID: "r3"},
	} {
		if err := st.Record(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	projects := map[string]string{"acme": "prj_a", "acme-two": "prj_b"}
	owners := map[string]string{"alice": "usr_a"}
	n, err := st.RewriteRefs(ctx, projects, owners, nil)
	if err != nil || n != 4 {
		t.Fatalf("RewriteRefs = %d, %v; want 4 rows (3 projects + 1 owner)", n, err)
	}
	if got, _ := st.Outstanding(ctx, "prj_a", "worker"); got != 2 {
		t.Fatalf("prj_a outstanding = %d, want 2", got)
	}
	if got, _ := st.Outstanding(ctx, "prj_b", "worker"); got != 1 {
		t.Fatalf("prj_b outstanding = %d (acme's rewrite must not touch acme-two)", got)
	}
	rs, err := st.OutstandingReservations(ctx, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		if r.ReservationID == "r2" && (r.Project != "prj_a" || r.Owner != "usr_a" || r.Role != "worker") {
			t.Fatalf("r2 = %+v", r)
		}
	}
	if n, err := st.RewriteRefs(ctx, projects, owners, nil); err != nil || n != 0 {
		t.Fatalf("again = %d, %v", n, err)
	}
}

// A stream split between a project's name and its id (a grant keyed before
// the project existed) merges cleanly: moved revisions go above the id
// stream's head, and the counts add up.
func TestAllocpg_RewriteRefsMergesSplitStream(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	for _, ev := range []allocator.Event{
		{Category: "default", Project: "default", Role: "w", Kind: allocator.KindReservationGranted, ReservationID: "r1"},
		{Category: "prj_d", Project: "prj_d", Role: "w", Kind: allocator.KindReservationGranted, ReservationID: "r2"},
		{Category: "prj_d", Project: "prj_d", Role: "w", Kind: allocator.KindReservationReleased, ReservationID: "r1"},
	} {
		if err := st.Record(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.RewriteRefs(ctx, map[string]string{"default": "prj_d"}, nil, nil); err != nil {
		t.Fatalf("merging a split stream: %v", err)
	}
	if got, _ := st.Outstanding(ctx, "prj_d", "w"); got != 1 {
		t.Fatalf("outstanding = %d, want 1 (r2)", got)
	}
}

// Personal reservations are re-keyed by reservation to their session's owner
// id, whatever name the ledger recorded.
func TestAllocpg_RewriteRefsOwnersByReservation(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	if err := st.Record(ctx, allocator.Event{Category: "p", Project: "p", Role: "w", Kind: allocator.KindReservationGranted,
		ReservationID: "r1", SessionKind: allocator.SessionPersonal, Owner: "alice-old"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RewriteRefs(ctx, nil, nil, map[string]string{"r1": "usr_a"}); err != nil {
		t.Fatal(err)
	}
	rs, _ := st.OutstandingReservations(ctx, time.Now().Add(time.Hour))
	if len(rs) != 1 || rs[0].Owner != "usr_a" {
		t.Fatalf("reservations = %+v", rs)
	}
}

// ephemeralIn builds an ephemeral <project>/worker grant request for id.
func ephemeralIn(project, id string) allocator.Request {
	return allocator.Request{Project: project, Role: "worker", ReservationID: id, Kind: allocator.SessionEphemeral}
}

// The Jam-wide cap (Caps.Global) spans every stream: two projects with room
// under their own caps are denied once it is reached, a freed slot goes to
// whichever asks first, standing reservations don't count, and the count
// holds across a restart (a new Store over the same database).
func TestAllocpg_Grant_JamWideCapAcrossProjects(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	caps := allocator.Caps{Kind: 5, Global: 3}
	grant := func(s *Store, project, id string) bool {
		t.Helper()
		ok, err := s.Grant(ctx, ephemeralIn(project, id), caps)
		if err != nil {
			t.Fatalf("grant %s/%s: %v", project, id, err)
		}
		return ok
	}
	standing := allocator.Request{Project: "acme", Role: "worker", ReservationID: "s1", Kind: allocator.SessionStanding, Name: "bot"}
	if ok, err := st.Grant(ctx, standing, allocator.Caps{Kind: 1}); err != nil || !ok {
		t.Fatalf("standing grant = %v, %v", ok, err)
	}
	for _, g := range [][2]string{{"acme", "a1"}, {"beta", "b1"}, {"acme", "a2"}} {
		if !grant(st, g[0], g[1]) {
			t.Fatalf("%s/%s denied under the Jam-wide cap", g[0], g[1])
		}
	}
	if grant(st, "beta", "b2") || grant(st, "acme", "a3") {
		t.Fatal("granted past the Jam-wide cap")
	}
	if err := st.Record(ctx, allocator.Event{Category: "beta", Project: "beta", Role: "worker", Kind: allocator.KindReservationReleased, ReservationID: "b1"}); err != nil {
		t.Fatal(err)
	}
	if !grant(st, "beta", "b3") {
		t.Fatal("the freed slot was not granted to the first asker")
	}
	if grant(st, "acme", "a4") {
		t.Fatal("granted past the Jam-wide cap after the slot was taken")
	}
	restarted, err := New(ctx, st.pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	if grant(restarted, "acme", "a5") {
		t.Fatal("the Jam-wide cap did not hold across a restart")
	}
	if n, err := restarted.OutstandingOfKind(ctx, allocator.SessionEphemeral); err != nil || n != 3 {
		t.Fatalf("OutstandingOfKind = %d, %v; want 3", n, err)
	}
	// Unset (Global 0): only the project's own cap binds.
	if ok, err := st.Grant(ctx, ephemeralIn("acme", "a6"), allocator.Caps{Kind: 5}); err != nil || !ok {
		t.Fatalf("grant with no Jam-wide cap = %v, %v", ok, err)
	}
}

// Concurrent grants from several stores (separate pools, like several
// Requisitioners) across projects never exceed the Jam-wide cap.
func TestAllocpg_Grant_JamWideCapConcurrent(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	other, err := pgxpool.New(ctx, os.Getenv("JAM_TEST_POSTGRES_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.Close)
	st2, err := New(ctx, other, nil)
	if err != nil {
		t.Fatal(err)
	}
	stores := []*Store{st, st2}
	projects := []string{"acme", "beta", "gamma", "delta"}
	var granted atomic.Int32
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := stores[i%2].Grant(ctx, ephemeralIn(projects[i%4], "c"+strconv.Itoa(i)), allocator.Caps{Kind: 100, Global: 5})
			if err != nil {
				t.Error(err)
			}
			if ok {
				granted.Add(1)
			}
		}()
	}
	wg.Wait()
	if n := granted.Load(); n != 5 {
		t.Fatalf("granted %d, want exactly the cap of 5", n)
	}
	if n, err := st.OutstandingOfKind(ctx, allocator.SessionEphemeral); err != nil || n != 5 {
		t.Fatalf("OutstandingOfKind = %d, %v; want 5", n, err)
	}
}
