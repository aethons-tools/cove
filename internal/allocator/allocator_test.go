package allocator

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeCounter struct {
	n         int
	ephemeral int
	live      map[string]bool
}

func (f fakeCounter) LiveCount(project, role string) int { return f.n }

func (f fakeCounter) LiveEphemeral() int { return f.ephemeral }

func (f fakeCounter) IsLive(actorID string) bool { return f.live[actorID] }

// fakeLedger stands in for *allocpg.Store: it records the request and cap Grant
// was called with (returning a configured result) and the events routed through
// Record, and serves a fixed outstanding set to the reconcile sweep.
type fakeLedger struct {
	grantResult bool
	grantCap    int
	grantCaps   Caps
	grantReq    Request
	grantCalls  int
	records     []Event
	outstanding []Reservation
	outErr      error
	ofKind      int
}

func (f *fakeLedger) OutstandingOfKind(_ context.Context, kind SessionKind) (int, error) {
	if kind != SessionEphemeral {
		return 0, errors.New("want the ephemeral count")
	}
	return f.ofKind, nil
}

func (f *fakeLedger) Grant(_ context.Context, req Request, caps Caps) (bool, error) {
	f.grantCalls++
	f.grantReq = req
	f.grantCaps = caps
	f.grantCap = caps.Kind
	return f.grantResult, nil
}

func (f *fakeLedger) Record(_ context.Context, ev Event) error {
	f.records = append(f.records, ev)
	return nil
}

func (f *fakeLedger) OutstandingReservations(_ context.Context, _ time.Time) ([]Reservation, error) {
	return f.outstanding, f.outErr
}

// With a ledger, Grant is the authoritative OCC admission: it delegates to
// ledger.Grant with the configured budget and returns its result.
func TestGrant_LedgerPath(t *testing.T) {
	fl := &fakeLedger{grantResult: true}
	a := New(fakeCounter{n: 99}, StaticPolicy{{Project: "acme", Role: "worker"}: {MaxEphemeral: 3}}, fl)
	got, err := a.Grant(context.Background(), Request{Project: "acme", Role: "worker", ReservationID: "cove-1"})
	if err != nil || !got {
		t.Fatalf("got %v, %v; want true, nil", got, err)
	}
	if fl.grantCap != 3 {
		t.Fatalf("cap passed = %d, want 3", fl.grantCap)
	}
	if fl.grantReq.Kind != SessionEphemeral || fl.grantReq.ReservationID != "cove-1" {
		t.Fatalf("an empty kind must default to ephemeral; ledger saw %+v", fl.grantReq)
	}
}

// Without a ledger (file-store dev), Grant falls back to the registry live count
// vs budget — the Slice-1 global behavior.
func TestGrant_RegistryFallback_NilLedger(t *testing.T) {
	pol := StaticPolicy{{Project: "acme", Role: "worker"}: {MaxEphemeral: 3}}
	a := New(fakeCounter{n: 2}, pol, nil)
	got, err := a.Grant(context.Background(), Request{Project: "acme", Role: "worker", ReservationID: "cove-1", Kind: SessionEphemeral})
	if err != nil || !got {
		t.Fatalf("expected grant (2<3), got %v, %v", got, err)
	}
	a2 := New(fakeCounter{n: 3}, pol, nil)
	if got, _ := a2.Grant(context.Background(), Request{Project: "acme", Role: "worker", ReservationID: "c", Kind: SessionEphemeral}); got {
		t.Fatal("expected deny (3>=3)")
	}
}

// Grant fails closed when no policy is configured for the (project, role) — or the
// policy sets no ephemeral cap — on both the ledger and the fallback path.
func TestGrant_NoPolicy_FailsClosed(t *testing.T) {
	req := Request{Project: "acme", Role: "worker", ReservationID: "c", Kind: SessionEphemeral}
	for name, pol := range map[string]StaticPolicy{
		"no policy":      {},
		"zero ephemeral": {{Project: "acme", Role: "worker"}: {}},
	} {
		fl := &fakeLedger{grantResult: true}
		a := New(fakeCounter{n: 0}, pol, fl)
		if got, _ := a.Grant(context.Background(), req); got {
			t.Fatalf("%s: expected deny (fail closed)", name)
		}
		if fl.grantCalls != 0 {
			t.Fatalf("%s: ledger.Grant must not be called without a policy, calls = %d", name, fl.grantCalls)
		}
		a2 := New(fakeCounter{n: 0}, pol, nil)
		if got, _ := a2.Grant(context.Background(), req); got {
			t.Fatalf("%s: expected deny (fail closed, nil ledger)", name)
		}
	}
}

// The ephemeral cap is the policy's MaxEphemeral, passed to the ledger with the
// full request.
func TestGrant_Ephemeral_UsesMaxEphemeral(t *testing.T) {
	fl := &fakeLedger{grantResult: true}
	a := New(fakeCounter{}, StaticPolicy{{Project: "acme", Role: "worker"}: {MaxEphemeral: 3}}, fl)
	ok, err := a.Grant(context.Background(), Request{Project: "acme", Role: "worker", ReservationID: "cove-1", Kind: SessionEphemeral})
	if err != nil || !ok {
		t.Fatalf("got %v,%v", ok, err)
	}
	if fl.grantCaps != (Caps{Kind: 3}) || fl.grantReq.Kind != SessionEphemeral {
		t.Fatalf("ledger saw caps=%+v req=%+v", fl.grantCaps, fl.grantReq)
	}
}

// A personal request passes both the pool cap (MaxPersonal) and the per-owner
// cap (MaxPersonalPerOwner) to the ledger, which enforces them atomically.
func TestGrant_Personal_PassesPoolAndOwnerCaps(t *testing.T) {
	fl := &fakeLedger{grantResult: true}
	a := New(fakeCounter{}, StaticPolicy{{Project: "acme", Role: "worker"}: {MaxPersonal: 2, MaxPersonalPerOwner: 1}}, fl)
	req := Request{Project: "acme", Role: "worker", ReservationID: "personal-alice-1", Kind: SessionPersonal, Owner: "alice"}
	ok, err := a.Grant(context.Background(), req)
	if err != nil || !ok {
		t.Fatalf("got %v,%v; want granted", ok, err)
	}
	if fl.grantCaps != (Caps{Kind: 2, Owner: 1}) {
		t.Fatalf("caps = %+v, want {Kind:2 Owner:1}", fl.grantCaps)
	}
	if fl.grantReq != req {
		t.Fatalf("ledger saw %+v, want %+v", fl.grantReq, req)
	}
}

// A personal request needs an owner.
func TestGrant_Personal_RequiresOwner(t *testing.T) {
	fl := &fakeLedger{grantResult: true}
	a := New(fakeCounter{}, StaticPolicy{{Project: "acme", Role: "worker"}: {MaxPersonal: 2}}, fl)
	ok, err := a.Grant(context.Background(), Request{Project: "acme", Role: "worker", ReservationID: "p", Kind: SessionPersonal})
	if ok || err == nil {
		t.Fatalf("got %v,%v; want an error for a personal request with no owner", ok, err)
	}
	if fl.grantCalls != 0 {
		t.Fatalf("an ownerless request must not reach the ledger, calls = %d", fl.grantCalls)
	}
}

// Personal sessions need the ledger: with none (file-store dev) the request
// fails with ErrNeedsLedger rather than falling back to the registry count.
func TestGrant_Personal_NilLedger_ErrNeedsLedger(t *testing.T) {
	a := New(fakeCounter{}, StaticPolicy{{Project: "acme", Role: "worker"}: {MaxPersonal: 2}}, nil)
	ok, err := a.Grant(context.Background(), Request{Project: "acme", Role: "worker", ReservationID: "p", Kind: SessionPersonal, Owner: "alice"})
	if ok || !errors.Is(err, ErrNeedsLedger) {
		t.Fatalf("got %v,%v; want ErrNeedsLedger", ok, err)
	}
}

// No personal pool cap (or no policy at all) fails closed without touching the
// ledger.
func TestGrant_Personal_NoCap_FailsClosed(t *testing.T) {
	for name, pol := range map[string]StaticPolicy{
		"no policy":     {},
		"zero personal": {{Project: "acme", Role: "worker"}: {MaxEphemeral: 5, MaxPersonalPerOwner: 1}},
	} {
		fl := &fakeLedger{grantResult: true}
		a := New(fakeCounter{}, pol, fl)
		ok, err := a.Grant(context.Background(), Request{Project: "acme", Role: "worker", ReservationID: "p", Kind: SessionPersonal, Owner: "alice"})
		if ok || err != nil {
			t.Fatalf("%s: got %v,%v; want denied (false, nil)", name, ok, err)
		}
		if fl.grantCalls != 0 {
			t.Fatalf("%s: ledger.Grant must not be called, calls = %d", name, fl.grantCalls)
		}
	}
}

// An unknown kind fails closed with ErrUnsupportedKind and never reaches the
// ledger.
func TestGrant_UnsupportedKind_FailsClosed(t *testing.T) {
	fl := &fakeLedger{grantResult: true}
	a := New(fakeCounter{}, StaticPolicy{{Project: "acme", Role: "worker"}: {MaxEphemeral: 3}}, fl)
	for _, k := range []SessionKind{"bogus"} {
		ok, err := a.Grant(context.Background(), Request{Project: "acme", Role: "worker", ReservationID: "x", Kind: k})
		if ok || !errors.Is(err, ErrUnsupportedKind) {
			t.Fatalf("kind %s: got %v,%v", k, ok, err)
		}
	}
	if fl.grantCalls != 0 {
		t.Fatalf("unsupported kinds must not reach the ledger, calls = %d", fl.grantCalls)
	}
}

// The sweep releases leaked ephemeral (an empty kind is legacy ⇒ ephemeral) and
// standing reservations — a standing cove's teardown releases, and the standing
// reconciler grants right before it raises, so an old one with no live cove was
// leaked by a crash in between. Personal reservations own their lifecycle.
func TestSweep_SkipsPersonal(t *testing.T) {
	fl := &fakeLedger{outstanding: []Reservation{
		{Project: "acme", Role: "worker", ReservationID: "e", SessionKind: SessionEphemeral},
		{Project: "acme", Role: "worker", ReservationID: "legacy"},
		{Project: "acme", Role: "worker", ReservationID: "s", SessionKind: SessionStanding, Name: "triage"},
		{Project: "acme", Role: "worker", ReservationID: "p", SessionKind: SessionPersonal, Owner: "brent"},
	}}
	a := New(fakeCounter{live: map[string]bool{}}, StaticPolicy{}, fl) // nothing live
	n, err := a.Sweep(context.Background(), time.Minute)
	var ids []string
	for _, r := range fl.records {
		ids = append(ids, r.ReservationID)
	}
	if err != nil || n != 3 || strings.Join(ids, ",") != "e,legacy,s" {
		t.Fatalf("swept %d (%v), released %v — want e, legacy and s (not the personal p)", n, err, ids)
	}
}

// RecordRelease routes through the ledger's Record when present.
func TestRecordRelease_AppendsEvent(t *testing.T) {
	fl := &fakeLedger{}
	a := New(fakeCounter{}, StaticPolicy{{Project: "acme", Role: "worker"}: {MaxEphemeral: 3}}, fl)
	if err := a.RecordRelease(context.Background(), "acme", "worker", "cove-AET-1"); err != nil {
		t.Fatal(err)
	}
	if len(fl.records) != 1 || fl.records[0].Kind != KindReservationReleased || fl.records[0].ReservationID != "cove-AET-1" {
		t.Fatalf("unexpected: %+v", fl.records)
	}
	if got := fl.records[0]; got.Project != "acme" || got.Role != "worker" || got.Category != "acme" {
		t.Fatalf("unexpected event: %+v", got)
	}
}

// RecordRelease is a no-op with no ledger (file-store dev).
func TestRecordRelease_NilLedger_NoOp(t *testing.T) {
	a := New(fakeCounter{}, StaticPolicy{}, nil)
	if err := a.RecordRelease(context.Background(), "acme", "worker", "x"); err != nil {
		t.Fatalf("nil ledger should no-op, got %v", err)
	}
}

// Sweep releases only outstanding reservations whose actor has no live instance;
// a reservation backed by a real (live) session is left alone.
func TestSweep_ReleasesOnlyDanglingReservations(t *testing.T) {
	fl := &fakeLedger{outstanding: []Reservation{
		{Project: "acme", Role: "worker", ReservationID: "live-1"},
		{Project: "acme", Role: "worker", ReservationID: "dangling-1"},
	}}
	fc := fakeCounter{live: map[string]bool{"live-1": true}} // dangling-1 not live
	a := New(fc, StaticPolicy{}, fl)
	n, err := a.Sweep(context.Background(), 5*time.Minute)
	if err != nil || n != 1 {
		t.Fatalf("swept %d,%v want 1", n, err)
	}
	if len(fl.records) != 1 || fl.records[0].ReservationID != "dangling-1" || fl.records[0].Kind != KindReservationReleased {
		t.Fatalf("unexpected sweep releases: %+v", fl.records)
	}
	if got := fl.records[0]; got.Project != "acme" || got.Role != "worker" || got.Category != "acme" {
		t.Fatalf("release keyed wrong: %+v", got)
	}
}

// Sweep applies the grace window via the injected clock: its cutoff is now−grace,
// which it passes to the ledger's OutstandingReservations.
func TestSweep_PassesGraceCutoff(t *testing.T) {
	fl := &fakeLedger{}
	a := New(fakeCounter{}, StaticPolicy{}, fl)
	fixed := time.Date(2026, 9, 26, 12, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return fixed }
	var gotCutoff time.Time
	fl2 := &recordingLedger{fakeLedger: fl, seen: &gotCutoff}
	a.ledger = fl2
	if _, err := a.Sweep(context.Background(), 5*time.Minute); err != nil {
		t.Fatal(err)
	}
	if want := fixed.Add(-5 * time.Minute); !gotCutoff.Equal(want) {
		t.Fatalf("cutoff = %v, want %v", gotCutoff, want)
	}
}

// recordingLedger captures the cutoff passed to OutstandingReservations.
type recordingLedger struct {
	*fakeLedger
	seen *time.Time
}

func (r *recordingLedger) OutstandingReservations(ctx context.Context, olderThan time.Time) ([]Reservation, error) {
	*r.seen = olderThan
	return r.fakeLedger.OutstandingReservations(ctx, olderThan)
}

// No ledger (file-store dev) ⇒ Sweep is a no-op: 0 swept, nothing recorded.
func TestSweep_NilLedger_NoOp(t *testing.T) {
	a := New(fakeCounter{}, StaticPolicy{}, nil)
	if n, err := a.Sweep(context.Background(), time.Minute); err != nil || n != 0 {
		t.Fatalf("nil ledger sweep = %d,%v", n, err)
	}
}

// A declared standing name is granted by the ledger, capped at the number of
// declared names (so no other kind can take a dead name's slot).
func TestGrant_Standing_DeclaredName_CapIsNameCount(t *testing.T) {
	fl := &fakeLedger{grantResult: true}
	a := New(fakeCounter{}, StaticPolicy{{Project: "acme", Role: "reviewer"}: {StandingNames: []string{"alice-bot", "bob-bot", "carol-bot"}}}, fl)
	req := Request{Project: "acme", Role: "reviewer", ReservationID: "standing-acme-reviewer-bob-bot", Kind: SessionStanding, Name: "bob-bot"}
	ok, err := a.Grant(context.Background(), req)
	if err != nil || !ok {
		t.Fatalf("got %v,%v; want granted", ok, err)
	}
	if fl.grantCaps != (Caps{Kind: 3}) || fl.grantReq != req {
		t.Fatalf("ledger saw caps=%+v req=%+v; want Kind 3 and %+v", fl.grantCaps, fl.grantReq, req)
	}
	fl.grantResult = false
	if ok, err := a.Grant(context.Background(), req); ok || err != nil {
		t.Fatalf("ledger denial: got %v,%v; want false,nil", ok, err)
	}
}

// An undeclared name (or a role with no policy / no declarations) is denied
// without touching the ledger.
func TestGrant_Standing_UndeclaredDenied(t *testing.T) {
	for name, pol := range map[string]StaticPolicy{
		"no policy":       {},
		"no declarations": {{Project: "acme", Role: "reviewer"}: {MaxEphemeral: 5}},
		"other names":     {{Project: "acme", Role: "reviewer"}: {StandingNames: []string{"alice-bot"}}},
	} {
		for _, ledger := range []Ledger{&fakeLedger{grantResult: true}, nil} {
			a := New(fakeCounter{}, pol, ledger)
			ok, err := a.Grant(context.Background(), Request{Project: "acme", Role: "reviewer", ReservationID: "s", Kind: SessionStanding, Name: "bob-bot"})
			if ok || err != nil {
				t.Fatalf("%s (ledger %v): got %v,%v; want false,nil", name, ledger != nil, ok, err)
			}
			if fl, _ := ledger.(*fakeLedger); fl != nil && fl.grantCalls != 0 {
				t.Fatalf("%s: undeclared name reached the ledger", name)
			}
		}
	}
}

// Without a ledger (file-store dev) a declared name is admitted by the
// declaration alone: the per-name actor id keeps it to one cove.
func TestGrant_Standing_NilLedger_Granted(t *testing.T) {
	a := New(fakeCounter{n: 1000}, StaticPolicy{{Project: "acme", Role: "reviewer"}: {StandingNames: []string{"alice-bot"}}}, nil)
	ok, err := a.Grant(context.Background(), Request{Project: "acme", Role: "reviewer", ReservationID: "s", Kind: SessionStanding, Name: "alice-bot"})
	if err != nil || !ok {
		t.Fatalf("got %v,%v; want granted", ok, err)
	}
}

// liveCounter is a registry whose live ephemeral instances change under the
// test: LiveEphemeral counts them, IsLive reports one. Per-role counts stay 0
// so only the Jam-wide cap binds.
type liveCounter struct {
	mu   sync.Mutex
	live map[string]bool
}

func (c *liveCounter) LiveCount(project, role string) int { return 0 }

func (c *liveCounter) LiveEphemeral() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.live)
}

func (c *liveCounter) IsLive(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.live[id]
}

func (c *liveCounter) set(id string, live bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if live {
		c.live[id] = true
	} else {
		delete(c.live, id)
	}
}

// twoProjects has room for five ephemeral sessions in each of acme and beta.
var twoProjects = StaticPolicy{
	{Project: "acme", Role: "worker"}: {MaxEphemeral: 5, MaxPersonal: 5, StandingNames: []string{"bot"}},
	{Project: "beta", Role: "worker"}: {MaxEphemeral: 5},
}

func grantIn(t *testing.T, a *Allocator, project, id string) bool {
	t.Helper()
	ok, err := a.Grant(context.Background(), Request{Project: project, Role: "worker", ReservationID: id})
	if err != nil {
		t.Fatalf("grant %s/%s: %v", project, id, err)
	}
	return ok
}

// With a ledger, the Jam-wide cap rides along on every ephemeral grant
// (Caps.Global), and never on a standing or personal one.
func TestGrant_JamWideCap_LedgerCaps(t *testing.T) {
	fl := &fakeLedger{grantResult: true}
	a := New(fakeCounter{}, twoProjects, fl)
	a.SetMaxConcurrent(8)
	grantIn(t, a, "acme", "c1")
	if fl.grantCaps != (Caps{Kind: 5, Global: 8}) {
		t.Errorf("ephemeral caps = %+v, want {Kind:5 Global:8}", fl.grantCaps)
	}
	if _, err := a.Grant(context.Background(), Request{Project: "acme", Role: "worker", ReservationID: "p1", Kind: SessionPersonal, Owner: "ann"}); err != nil {
		t.Fatal(err)
	}
	if fl.grantCaps.Global != 0 {
		t.Errorf("personal caps = %+v, want no Global", fl.grantCaps)
	}
	if _, err := a.Grant(context.Background(), Request{Project: "acme", Role: "worker", ReservationID: "s1", Kind: SessionStanding, Name: "bot"}); err != nil {
		t.Fatal(err)
	}
	if fl.grantCaps.Global != 0 {
		t.Errorf("standing caps = %+v, want no Global", fl.grantCaps)
	}

	unset := New(fakeCounter{}, twoProjects, fl)
	grantIn(t, unset, "acme", "c2")
	if fl.grantCaps != (Caps{Kind: 5}) {
		t.Errorf("unset caps = %+v, want no Global", fl.grantCaps)
	}
}

// Without a ledger, two projects with room under their own caps are denied
// once the Jam-wide cap is reached, and a freed slot goes to whichever asks
// first.
func TestGrant_JamWideCap_Registry(t *testing.T) {
	c := &liveCounter{live: map[string]bool{}}
	a := New(c, twoProjects, nil)
	a.SetMaxConcurrent(3)
	for _, g := range []struct{ project, id string }{{"acme", "a1"}, {"beta", "b1"}, {"acme", "a2"}} {
		if !grantIn(t, a, g.project, g.id) {
			t.Fatalf("%s/%s denied under the Jam-wide cap", g.project, g.id)
		}
	}
	if grantIn(t, a, "beta", "b2") || grantIn(t, a, "acme", "a3") {
		t.Fatal("granted past the Jam-wide cap")
	}
	// a1's instance goes live: it still holds one slot, not two.
	c.set("a1", true)
	if grantIn(t, a, "beta", "b3") {
		t.Fatal("a live instance freed its pending slot")
	}
	// b1's raise fails and compensates: the next asker, beta, takes the slot.
	if err := a.RecordRelease(context.Background(), "beta", "worker", "b1"); err != nil {
		t.Fatal(err)
	}
	if !grantIn(t, a, "beta", "b4") {
		t.Fatal("the freed slot was not granted to the first asker")
	}
	if grantIn(t, a, "acme", "a4") {
		t.Fatal("granted past the Jam-wide cap after the slot was taken")
	}
	// a1's session ends: acme asks first and gets it.
	c.set("a1", false)
	if !grantIn(t, a, "acme", "a5") {
		t.Fatal("an ended session's slot was not granted")
	}
	if running, limit, ok, err := a.JamWide(context.Background()); err != nil || !ok || running != 3 || limit != 3 {
		t.Errorf("JamWide = %d of %d (%v, %v), want 3 of 3", running, limit, ok, err)
	}
}

// A ledger-less grant that never goes live nor compensates stops holding its
// slot after pendingTTL.
func TestGrant_JamWideCap_RegistryPendingExpires(t *testing.T) {
	now := time.Unix(1000, 0)
	a := New(&liveCounter{live: map[string]bool{}}, twoProjects, nil)
	a.now = func() time.Time { return now }
	a.SetMaxConcurrent(1)
	if !grantIn(t, a, "acme", "a1") || grantIn(t, a, "beta", "b1") {
		t.Fatal("want the first grant only")
	}
	now = now.Add(pendingTTL + time.Second)
	if !grantIn(t, a, "beta", "b2") {
		t.Fatal("an expired pending grant still holds its slot")
	}
}

// Concurrent ledger-less grants across projects never exceed the Jam-wide cap.
func TestGrant_JamWideCap_RegistryConcurrent(t *testing.T) {
	a := New(&liveCounter{live: map[string]bool{}}, StaticPolicy{
		{Project: "acme", Role: "worker"}: {MaxEphemeral: 100},
		{Project: "beta", Role: "worker"}: {MaxEphemeral: 100},
	}, nil)
	a.SetMaxConcurrent(4)
	var granted atomic.Int32
	var wg sync.WaitGroup
	for i := range 64 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			project := []string{"acme", "beta"}[i%2]
			ok, err := a.Grant(context.Background(), Request{Project: project, Role: "worker", ReservationID: project + strconv.Itoa(i)})
			if err != nil {
				t.Error(err)
			}
			if ok {
				granted.Add(1)
			}
		}()
	}
	wg.Wait()
	if n := granted.Load(); n != 4 {
		t.Fatalf("granted %d, want exactly the cap of 4", n)
	}
}

// Unset, there is no Jam-wide cap: grants are as before, whatever runs.
func TestGrant_JamWideCap_Unset(t *testing.T) {
	a := New(fakeCounter{n: 0, ephemeral: 1000}, twoProjects, nil)
	if !grantIn(t, a, "acme", "a1") {
		t.Fatal("denied with no Jam-wide cap")
	}
	if _, _, ok, err := a.JamWide(context.Background()); ok || err != nil {
		t.Errorf("JamWide ok = %v, %v; want no cap", ok, err)
	}
}

// With a ledger, the Jam-wide count is the ledger's outstanding ephemeral
// reservations.
func TestJamWide_Ledger(t *testing.T) {
	a := New(fakeCounter{ephemeral: 99}, twoProjects, &fakeLedger{ofKind: 5})
	a.SetMaxConcurrent(8)
	if running, limit, ok, err := a.JamWide(context.Background()); err != nil || !ok || running != 5 || limit != 8 {
		t.Errorf("JamWide = %d of %d (%v, %v), want 5 of 8", running, limit, ok, err)
	}
}
