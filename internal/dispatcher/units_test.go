package dispatcher

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aethons-tools/cove/internal/allocator"
	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/signal"
)

var unitsT0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

const (
	projAcme  ident.ID = "prj_acme"
	projOther ident.ID = "prj_other"
)

// unitsRig is a Units over an in-memory UnitStore, its clock at now.
type unitsRig struct {
	t     *testing.T
	store *jam.MemUnitStore
	r     *fakeRaiser
	reg   *fakeRegistry
	adm   *fakeAdmitter
	u     *Units
	now   time.Time
}

func unitsConfig() UnitsConfig {
	return UnitsConfig{Role: "worker", Project: "acme", ProjectID: projAcme}
}

// newUnitsRig is a Units for project acme over a store whose units of acme
// are keyed COV-n, and of other OTH-n.
func newUnitsRig(t *testing.T) *unitsRig {
	t.Helper()
	rig := &unitsRig{t: t, store: jam.NewMemUnitStore(nil, nil), r: &fakeRaiser{}, reg: &fakeRegistry{}, adm: &fakeAdmitter{grant: true}, now: unitsT0}
	rig.store.KeyPrefixes(func(p ident.ID) (string, bool) {
		switch p {
		case projAcme:
			return "COV", true
		case projOther:
			return "OTH", true
		}
		return "", false
	})
	rig.u = NewUnits(rig.store, rig.r, rig.reg, rig.adm, nil, nil, unitsConfig(), nil)
	rig.u.now = func() time.Time { return rig.now }
	return rig
}

// own creates a unit of Jam's own in project: todo in the autonomous lane
// unless f says otherwise.
func (rig *unitsRig) own(project ident.ID, f jam.UnitFields) jam.UnitState {
	rig.t.Helper()
	if f.Status == "" {
		f.Status = jam.UnitTodo
	}
	if f.Lane == "" {
		f.Lane = jam.LaneAutonomous
	}
	if f.Title == "" {
		f.Title = "a unit"
	}
	s, err := rig.store.Create(context.Background(), project, f, "user:alice")
	if err != nil {
		rig.t.Fatal(err)
	}
	return s
}

// unit creates a unit of acme's: todo in the autonomous lane unless f says
// otherwise.
func (rig *unitsRig) unit(f jam.UnitFields) jam.UnitState {
	rig.t.Helper()
	return rig.own(projAcme, f)
}

func (rig *unitsRig) append(id ident.ID, d any) jam.UnitState {
	rig.t.Helper()
	s, err := rig.store.Append(context.Background(), id, jam.NewUnitEvent(jam.UnitSourceJam, rig.now, d))
	if err != nil {
		rig.t.Fatal(err)
	}
	return s
}

func (rig *unitsRig) state(id ident.ID) jam.UnitState {
	rig.t.Helper()
	s, ok := rig.store.Unit(id)
	if !ok {
		rig.t.Fatalf("unit %s not found", id)
	}
	return s
}

func (rig *unitsRig) raised() []string {
	var keys []string
	for _, s := range rig.r.specs {
		keys = append(keys, s.Unit)
	}
	return keys
}

func (rig *unitsRig) kinds(id ident.ID) []jam.UnitEventKind {
	var out []jam.UnitEventKind
	for _, ev := range rig.store.Events(id, 0, 0) {
		out = append(out, ev.Kind)
	}
	return out
}

func keys(us ...jam.UnitState) []string {
	out := make([]string, len(us))
	for i, u := range us {
		out[i] = u.Key()
	}
	return out
}

func TestUnitsClaimsAndRaises(t *testing.T) {
	rig := newUnitsRig(t)
	u := rig.unit(jam.UnitFields{Title: "do the thing", Body: "the body"})
	rig.u.Pass(context.Background())

	if len(rig.r.specs) != 1 {
		t.Fatalf("raises = %d, want 1", len(rig.r.specs))
	}
	s := rig.r.specs[0]
	if !strings.HasPrefix(s.ActorID, "ses_") || s.Role != "worker" || s.Project != "acme" || s.Unit != "COV-1" || s.UnitID != u.ID {
		t.Fatalf("raise spec = %+v", s)
	}
	if s.Mission != "do the thing" || s.UnitTitle != "do the thing" || s.UnitURL != u.URL {
		t.Fatalf("raise spec mission, title, URL = %q, %q, %q", s.Mission, s.UnitTitle, s.UnitURL)
	}
	for _, want := range []string{"do the thing", "the body", "work:COV-1", "`report`", "gh pr create"} {
		if !strings.Contains(s.Prompt, want) {
			t.Fatalf("prompt lacks %q:\n%s", want, s.Prompt)
		}
	}
	st := rig.state(u.ID)
	if st.Claim == nil || st.Claim.Session != ident.ID(s.ActorID) || st.Claim.Role != "worker" || !st.Claim.At.Equal(unitsT0) {
		t.Fatalf("claim = %+v, want the raised session's, role worker", st.Claim)
	}
	if st.Status != jam.UnitInProgress {
		t.Fatalf("status = %s, want in-progress", st.Status)
	}
	if !slices.Equal(rig.adm.granted, []string{s.ActorID}) || len(rig.adm.released) != 0 {
		t.Fatalf("granted %v, released %v", rig.adm.granted, rig.adm.released)
	}

	// The claim drops it from the next pass.
	rig.u.Pass(context.Background())
	if len(rig.r.specs) != 1 {
		t.Fatalf("a claimed unit was raised again: %v", rig.raised())
	}
}

// A blocker is satisfied only when done: a canceled one still blocks.
// (Priority order, lanes, statuses, projects and
// an open blocker are TestNativeDispatchesTodoAutonomousInPriorityOrder's.)
func TestUnitsGating(t *testing.T) {
	rig := newUnitsRig(t)
	done := rig.unit(jam.UnitFields{Status: jam.UnitDone})
	canceled := rig.unit(jam.UnitFields{Status: jam.UnitCanceled})

	free := rig.unit(jam.UnitFields{})
	unblocked := rig.unit(jam.UnitFields{Blockers: []ident.ID{done.ID}})
	rig.unit(jam.UnitFields{Blockers: []ident.ID{canceled.ID}})
	rig.u.Pass(context.Background())

	if got, want := rig.raised(), keys(free, unblocked); !slices.Equal(got, want) {
		t.Fatalf("raised %v, want %v", got, want)
	}
}

func TestUnitsDedup(t *testing.T) {
	rig := newUnitsRig(t)
	claimed := rig.unit(jam.UnitFields{})
	rig.append(claimed.ID, jam.UnitClaimedData{Session: "ses_claim", Role: "worker"})
	rig.append(claimed.ID, jam.StatusMovedData{Status: jam.UnitTodo}) // a person moved it back
	byID := rig.unit(jam.UnitFields{})
	goneSession := rig.unit(jam.UnitFields{})
	free := rig.unit(jam.UnitFields{})
	rig.reg.insts = []jam.Instance{
		{ActorID: "ses_claim", Phase: jam.PhaseLive},
		{ActorID: "ses_a", Unit: "COV-old-key", UnitID: byID.ID, Phase: jam.PhaseRecovering},
		{ActorID: "ses_c", Unit: goneSession.Key(), Phase: jam.PhaseGone},
	}
	rig.u.Pass(context.Background())
	if got, want := rig.raised(), keys(goneSession, free); !slices.Equal(got, want) {
		t.Fatalf("raised %v, want %v", got, want)
	}
}

func TestUnitsCaps(t *testing.T) {
	rig := newUnitsRig(t)
	rig.adm = &fakeAdmitter{allow: 1}
	rig.u.admitter = rig.adm
	rig.unit(jam.UnitFields{Priority: 3})
	first := rig.unit(jam.UnitFields{Priority: 1})
	rig.unit(jam.UnitFields{Priority: 2})
	rig.u.Pass(context.Background())

	if got, want := rig.raised(), keys(first); !slices.Equal(got, want) {
		t.Fatalf("raised %v, want %v", got, want)
	}
	if rig.adm.calls != 2 {
		t.Fatalf("grants asked = %d, want 2 (it stops at the first denial)", rig.adm.calls)
	}
	for _, req := range rig.adm.requests {
		if req.Project != "acme" || req.Role != "worker" {
			t.Fatalf("grant request = %+v", req)
		}
	}
	if n := len(rig.store.List(jam.UnitFilter{Statuses: []jam.UnitStatus{jam.UnitInProgress}})); n != 1 {
		t.Fatalf("claimed units = %d, want 1: a denied unit isn't claimed", n)
	}
}

func TestUnitsGrantErrorBacksOff(t *testing.T) {
	rig := newUnitsRig(t)
	rig.adm.grantErr = errors.New("ledger down")
	rig.unit(jam.UnitFields{})
	rig.unit(jam.UnitFields{})
	rig.u.Pass(context.Background())
	if len(rig.r.specs) != 0 || rig.adm.calls != 1 {
		t.Fatalf("raised %v after %d grants, want none after 1", rig.raised(), rig.adm.calls)
	}
	if _, res := rig.u.LastPoll(); !strings.Contains(res, "ledger down") {
		t.Fatalf("last result = %q", res)
	}
}

// racingStore moves a unit's stream between the pass's list and its claim,
// as another writer would.
type racingStore struct {
	*jam.MemUnitStore
	unit ident.ID
}

func (s racingStore) AppendAt(ctx context.Context, unit ident.ID, seq int64, evs ...jam.UnitEvent) (jam.UnitState, error) {
	if unit == s.unit {
		title := "renamed"
		if _, err := s.Append(ctx, unit, jam.NewUnitEvent(jam.UnitSourceJam, unitsT0, jam.UnitEditedData{Title: &title})); err != nil {
			return jam.UnitState{}, err
		}
	}
	return s.MemUnitStore.AppendAt(ctx, unit, seq, evs...)
}

func TestUnitsClaimRace(t *testing.T) {
	rig := newUnitsRig(t)
	lost := rig.unit(jam.UnitFields{Priority: 1})
	won := rig.unit(jam.UnitFields{Priority: 2})
	rig.u.units = racingStore{MemUnitStore: rig.store, unit: lost.ID}
	rig.u.Pass(context.Background())

	if got, want := rig.raised(), keys(won); !slices.Equal(got, want) {
		t.Fatalf("raised %v, want %v", got, want)
	}
	if st := rig.state(lost.ID); st.Claim != nil || st.Status != jam.UnitTodo {
		t.Fatalf("the raced unit: claim %+v, status %s; want unclaimed and todo", st.Claim, st.Status)
	}
	if len(rig.adm.granted) != 2 || !slices.Equal(rig.adm.released, rig.adm.granted[:1]) {
		t.Fatalf("granted %v, released %v: the raced unit's slot must be released", rig.adm.granted, rig.adm.released)
	}
}

func TestUnitsRaiseFailure(t *testing.T) {
	rig := newUnitsRig(t)
	rig.r.err = errors.New("no studio manager")
	u := rig.unit(jam.UnitFields{})
	rig.u.Pass(context.Background())

	st := rig.state(u.ID)
	if st.Claim != nil || st.Status != jam.UnitTodo {
		t.Fatalf("claim %+v, status %s; want none and todo", st.Claim, st.Status)
	}
	evs := rig.store.Events(u.ID, 0, 0)
	last := evs[len(evs)-1]
	d, ok := last.Data.(jam.RaiseFailedData)
	if !ok || d.Role != "worker" || d.Error != "no studio manager" || !slices.Equal(rig.adm.released, []string{string(d.Session)}) {
		t.Fatalf("last event %s %+v, released %v", last.Kind, last.Data, rig.adm.released)
	}
	if kinds := rig.kinds(u.ID); !slices.Equal(kinds[len(kinds)-2:], []jam.UnitEventKind{jam.KindUnitClaimed, jam.KindRaiseFailed}) {
		t.Fatalf("events %v", kinds)
	}
}

// A failed raise backs the block off: it claims no unit until 30 seconds
// pass, then doubling with each further failure up to 30 minutes.
func TestUnitsRaiseFailureBacksOff(t *testing.T) {
	rig := newUnitsRig(t)
	rig.r.err = errors.New("no studio manager")
	first := rig.unit(jam.UnitFields{Priority: 1})
	second := rig.unit(jam.UnitFields{Priority: 2})
	rig.unit(jam.UnitFields{Priority: 3}) // each unit's third failure moves it to needs-input
	rig.u.Pass(context.Background())
	if got, want := rig.raised(), keys(first); !slices.Equal(got, want) {
		t.Fatalf("raised %v, want %v: a failed raise ends the pass's claims", got, want)
	}
	if st := rig.state(second.ID); st.Claim != nil || st.Status != jam.UnitTodo {
		t.Fatalf("the next unit: claim %+v, status %s; want unclaimed and todo", st.Claim, st.Status)
	}

	// Each wait: the pass just before it claims nothing; the pass at it
	// claims (and fails again).
	waits := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 30 * time.Minute, 30 * time.Minute}
	for i, w := range waits {
		n := len(rig.r.specs)
		rig.now = rig.now.Add(w - time.Second)
		rig.u.Pass(context.Background())
		if len(rig.r.specs) != n {
			t.Fatalf("failure %d: raised at %v, before the %v backoff ran out", i+1, w-time.Second, w)
		}
		rig.now = rig.now.Add(time.Second)
		rig.u.Pass(context.Background())
		if len(rig.r.specs) != n+1 {
			t.Fatalf("failure %d: raises %d after the %v backoff, want %d", i+1, len(rig.r.specs), w, n+1)
		}
	}
	if len(rig.adm.granted) != len(rig.r.specs) || len(rig.adm.released) != len(rig.adm.granted) {
		t.Fatalf("granted %d, released %d, raises %d: a backed-off pass takes no slot", len(rig.adm.granted), len(rig.adm.released), len(rig.r.specs))
	}
}

// A backoff shows in LastPoll's result while it holds, and is logged once
// however many passes it holds back.
func TestUnitsBackoffShownAndLoggedOnce(t *testing.T) {
	rig := newUnitsRig(t)
	var logged bytes.Buffer
	rig.u.log = slog.New(slog.NewTextHandler(&logged, nil))
	rig.r.err = errors.New("boom")
	rig.unit(jam.UnitFields{Priority: 1})
	rig.u.Pass(context.Background()) // fails: backs off 30 seconds
	until := rig.now.Add(30 * time.Second)
	for range 5 {
		rig.now = rig.now.Add(5 * time.Second)
		rig.u.Pass(context.Background())
		if _, r := rig.u.LastPoll(); r != "backing off until "+until.Format(time.RFC3339) {
			t.Fatalf("result %q during the backoff", r)
		}
	}
	if n := strings.Count(logged.String(), "backing off after a failed raise"); n != 1 {
		t.Fatalf("logged %d times over one backoff, want 1:\n%s", n, logged.String())
	}

	rig.now = until
	rig.u.Pass(context.Background()) // fails again: backs off 1 minute
	rig.now = rig.now.Add(time.Second)
	rig.u.Pass(context.Background())
	rig.u.Pass(context.Background())
	if n := strings.Count(logged.String(), "backing off after a failed raise"); n != 2 {
		t.Fatalf("logged %d times over two backoffs, want 2:\n%s", n, logged.String())
	}

	rig.now = rig.now.Add(time.Minute)
	rig.r.err = nil
	rig.u.Pass(context.Background()) // raises
	if _, r := rig.u.LastPoll(); r != "ok" {
		t.Fatalf("result %q after the backoff, want ok", r)
	}
}

// A successful raise resets the backoff: the next failure waits 30 seconds.
func TestUnitsRaiseSuccessResetsBackoff(t *testing.T) {
	rig := newUnitsRig(t)
	rig.r.err = errors.New("boom")
	rig.unit(jam.UnitFields{Priority: 1})
	rig.u.Pass(context.Background())
	rig.now = rig.now.Add(30 * time.Second)
	rig.u.Pass(context.Background()) // fails again: the backoff is 1 minute
	rig.now = rig.now.Add(time.Minute)
	rig.r.err = nil
	rig.u.Pass(context.Background()) // raises
	if n := len(rig.r.specs); n != 3 {
		t.Fatalf("raises %d, want 3", n)
	}

	rig.r.err = errors.New("boom")
	rig.unit(jam.UnitFields{Priority: 2})
	rig.u.Pass(context.Background()) // fails: the backoff is 30 seconds again
	rig.unit(jam.UnitFields{Priority: 3})
	rig.now = rig.now.Add(30 * time.Second)
	rig.u.Pass(context.Background())
	if n := len(rig.r.specs); n != 5 {
		t.Fatalf("raises %d, want 5: the backoff after a success is 30 seconds", n)
	}
}

// A unit's third failed raise since its last worker moves it to
// needs-input; the two before return it to todo.
func TestUnitsThirdRaiseFailureNeedsInput(t *testing.T) {
	rig := newUnitsRig(t)
	rig.r.err = errors.New("no studio manager")
	u := rig.unit(jam.UnitFields{})
	for i, want := range []jam.UnitStatus{jam.UnitTodo, jam.UnitTodo, jam.UnitNeedsInput} {
		rig.u.Pass(context.Background())
		if st := rig.state(u.ID); st.Claim != nil || st.Status != want {
			t.Fatalf("failure %d: claim %+v, status %s; want none and %s", i+1, st.Claim, st.Status, want)
		}
		rig.now = rig.now.Add(raiseBackoffMax)
	}
	rig.u.Pass(context.Background())
	if n := len(rig.r.specs); n != 3 {
		t.Fatalf("raises %d, want 3: a unit in needs-input isn't raised", n)
	}
}

// cancelOnClaimStore is a UnitStore whose claim (the append at a seq)
// cancels the pass's context once it lands, as a Requisitioner stopped
// mid-pass.
type cancelOnClaimStore struct {
	*jam.MemUnitStore
	cancel context.CancelFunc
}

func (s cancelOnClaimStore) AppendAt(ctx context.Context, unit ident.ID, seq int64, evs ...jam.UnitEvent) (jam.UnitState, error) {
	st, err := s.MemUnitStore.AppendAt(ctx, unit, seq, evs...)
	s.cancel()
	return st, err
}

// Append fails on an ended context, as a store's query would.
func (s cancelOnClaimStore) Append(ctx context.Context, unit ident.ID, evs ...jam.UnitEvent) (jam.UnitState, error) {
	if err := ctx.Err(); err != nil {
		return jam.UnitState{}, err
	}
	return s.MemUnitStore.Append(ctx, unit, evs...)
}

// ctxRaiser is a fakeRaiser that fails on an ended context.
type ctxRaiser struct{ *fakeRaiser }

func (r ctxRaiser) Raise(ctx context.Context, spec jam.RaiseSpec) (jam.Instance, string, string, error) {
	if err := ctx.Err(); err != nil {
		return jam.Instance{}, "", "", err
	}
	return r.fakeRaiser.Raise(ctx, spec)
}

// ctxAdmitter is a fakeAdmitter that fails on an ended context.
type ctxAdmitter struct{ *fakeAdmitter }

func (a ctxAdmitter) Grant(ctx context.Context, req allocator.Request) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return a.fakeAdmitter.Grant(ctx, req)
}

func (a ctxAdmitter) RecordRelease(ctx context.Context, project, role, reservationID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return a.fakeAdmitter.RecordRelease(ctx, project, role, reservationID)
}

// A Requisitioner stopped mid-pass raises the unit it already claimed,
// never leaving it claimed with no session, and claims no other.
func TestUnitsStoppedMidPassFinishesItsClaim(t *testing.T) {
	rig := newUnitsRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := rig.unit(jam.UnitFields{Priority: 1})
	second := rig.unit(jam.UnitFields{Priority: 2})
	rig.u.units = cancelOnClaimStore{MemUnitStore: rig.store, cancel: cancel}
	rig.u.raiser = ctxRaiser{rig.r}
	rig.u.Pass(ctx)

	if got, want := rig.raised(), keys(first); !slices.Equal(got, want) {
		t.Fatalf("raised %v, want %v", got, want)
	}
	if st := rig.state(first.ID); st.Claim == nil || st.Status != jam.UnitInProgress {
		t.Fatalf("the claimed unit: claim %+v, status %s; want claimed and in-progress", st.Claim, st.Status)
	}
	if st := rig.state(second.ID); st.Claim != nil || st.Status != jam.UnitTodo {
		t.Fatalf("the next unit: claim %+v, status %s; want unclaimed and todo", st.Claim, st.Status)
	}
	if len(rig.adm.granted) != 1 || len(rig.adm.released) != 0 {
		t.Fatalf("granted %v, released %v", rig.adm.granted, rig.adm.released)
	}
}

// A raise failing after the Requisitioner is stopped mid-pass still records
// raise.failed and releases the slot, and claims no other unit.
func TestUnitsStoppedMidPassRecordsARaiseFailure(t *testing.T) {
	rig := newUnitsRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	u := rig.unit(jam.UnitFields{Priority: 1})
	next := rig.unit(jam.UnitFields{Priority: 2})
	rig.u.units = cancelOnClaimStore{MemUnitStore: rig.store, cancel: cancel}
	rig.u.admitter = ctxAdmitter{rig.adm}
	rig.r.err = errors.New("boom")
	rig.u.Pass(ctx)

	evs := rig.store.Events(u.ID, 0, 0)
	d, ok := evs[len(evs)-1].Data.(jam.RaiseFailedData)
	if !ok || d.Error != "boom" || !slices.Equal(rig.adm.released, []string{string(d.Session)}) {
		t.Fatalf("last event %+v, released %v; want raise.failed boom and its slot released", evs[len(evs)-1], rig.adm.released)
	}
	if st := rig.state(u.ID); st.Claim != nil || st.Status != jam.UnitTodo {
		t.Fatalf("claim %+v, status %s; want none and todo", st.Claim, st.Status)
	}
	if st := rig.state(next.ID); st.Claim != nil || st.Status != jam.UnitTodo || len(rig.adm.granted) != 1 {
		t.Fatalf("the next unit: claim %+v, status %s, granted %v; want unclaimed, todo, one grant", st.Claim, st.Status, rig.adm.granted)
	}
}

func TestUnitsSweepReleasesLostClaims(t *testing.T) {
	rig := newUnitsRig(t)
	lost := rig.unit(jam.UnitFields{Status: jam.UnitInProgress})
	rig.append(lost.ID, jam.UnitClaimedData{Session: "ses_lost", Role: "worker"})
	young := rig.unit(jam.UnitFields{Status: jam.UnitInProgress})
	live := rig.unit(jam.UnitFields{Status: jam.UnitInProgress})
	rig.append(live.ID, jam.UnitClaimedData{Session: "ses_live", Role: "worker"})
	rig.reg.insts = []jam.Instance{{ActorID: "ses_live", UnitID: live.ID, Phase: jam.PhaseLive}}

	rig.now = unitsT0.Add(4 * time.Minute)
	rig.append(young.ID, jam.UnitClaimedData{Session: "ses_young", Role: "worker"})
	rig.now = unitsT0.Add(6 * time.Minute)
	rig.u.Pass(context.Background())

	if st := rig.state(lost.ID); st.Claim != nil || st.Status != jam.UnitInProgress {
		t.Fatalf("lost claim: claim %+v, status %s; want released, status unchanged", st.Claim, st.Status)
	}
	evs := rig.store.Events(lost.ID, 0, 0)
	if d, ok := evs[len(evs)-1].Data.(jam.ClaimReleasedData); !ok || d.Session != "ses_lost" || d.Reason != jam.ReleaseLost {
		t.Fatalf("last event %+v, want claim.released lost", evs[len(evs)-1])
	}
	if st := rig.state(young.ID); st.Claim == nil {
		t.Fatal("a claim younger than 5 minutes was released")
	}
	if st := rig.state(live.ID); st.Claim == nil {
		t.Fatal("a claim with a live session was released")
	}
	if len(rig.r.specs) != 0 {
		t.Fatalf("raised %v: a released claim leaves the unit in-progress", rig.raised())
	}
}

func TestUnitsSweepStopsLostWorkers(t *testing.T) {
	rig := newUnitsRig(t)
	lost := rig.unit(jam.UnitFields{Status: jam.UnitInReview})
	rig.append(lost.ID, jam.WorkerStartedData{Session: "ses_lost", Label: "w1"})
	live := rig.unit(jam.UnitFields{Status: jam.UnitInReview})
	rig.append(live.ID, jam.WorkerStartedData{Session: "ses_live", Label: "w2"})
	rig.reg.insts = []jam.Instance{{ActorID: "ses_live", Phase: jam.PhaseRecovering}}
	rig.u.Pass(context.Background())

	if _, ok := rig.state(lost.ID).CurrentWorker(); ok {
		t.Fatal("a lost worker is still current")
	}
	evs := rig.store.Events(lost.ID, 0, 0)
	if d, ok := evs[len(evs)-1].Data.(jam.WorkerStoppedData); !ok || d.Session != "ses_lost" || d.Reason != jam.ReleaseLost {
		t.Fatalf("last event %+v, want worker.stopped lost", evs[len(evs)-1])
	}
	if w, ok := rig.state(live.ID).CurrentWorker(); !ok || w.Session != "ses_live" {
		t.Fatal("a recovering worker was stopped")
	}
	// The next pass appends nothing more.
	n := len(evs)
	rig.u.Pass(context.Background())
	if got := len(rig.store.Events(lost.ID, 0, 0)); got != n {
		t.Fatalf("events %d → %d: the sweep repeated itself", n, got)
	}
}

// fakeBus is a signal.Bus whose subscribers read what the test publishes.
type fakeBus struct {
	ch   chan signal.Signal
	once sync.Once
}

func (b *fakeBus) Publish(s signal.Signal) { b.ch <- s }
func (b *fakeBus) Subscribe(signal.Filter) (<-chan signal.Signal, func()) {
	return b.ch, func() { b.once.Do(func() { close(b.ch) }) }
}

// newSignalledUnits is rig's Units again, polling hourly, passing on bus's
// unit signals.
func (rig *unitsRig) newSignalledUnits(bus signal.Bus) *Units {
	cfg := unitsConfig()
	cfg.PollInterval = time.Hour
	return NewUnits(rig.store, rig.r, rig.reg, rig.adm, nil, bus, cfg, nil)
}

func TestUnitsRunPassesOnAUnitSignal(t *testing.T) {
	rig := newUnitsRig(t)
	bus := &fakeBus{ch: make(chan signal.Signal, 4)}
	rig.u = rig.newSignalledUnits(bus)
	rig.u.settle = time.Millisecond
	passes := make(chan struct{}, 8)
	rig.u.now = func() time.Time {
		select {
		case passes <- struct{}{}:
		default:
		}
		return unitsT0
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { rig.u.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	waitPass := func(what string) {
		t.Helper()
		select {
		case <-passes:
		case <-time.After(5 * time.Second):
			t.Fatalf("no pass %s", what)
		}
	}
	drain := func() {
		for {
			select {
			case <-passes:
			case <-time.After(50 * time.Millisecond):
				return
			}
		}
	}
	waitPass("at start")
	drain()

	bus.Publish(signal.Signal{Source: signal.SourceUnit, Unit: &signal.Unit{Unit: "wrk_x", Projects: []string{string(projOther)}}})
	select {
	case <-passes:
		t.Fatal("a pass on another project's signal")
	case <-time.After(100 * time.Millisecond):
	}
	bus.Publish(signal.Signal{Source: signal.SourceUnit, Unit: &signal.Unit{Unit: "wrk_x", Projects: []string{string(projAcme)}}})
	waitPass("on the project's signal")
}

// A truncated unit signal makes a pass even when the projects it lists
// don't include the Requisitioner's: its project may be among those cut.
func TestUnitsRunPassesOnATruncatedUnitSignal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newUnitsRig(t)
		bus := &fakeBus{ch: make(chan signal.Signal, 4)}
		rig.u = rig.newSignalledUnits(bus)
		rig.u.settle = time.Second
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { rig.u.Run(ctx); close(done) }()
		defer func() { cancel(); <-done }()
		synctest.Wait()
		start, _ := rig.u.LastPoll()

		bus.Publish(signal.Signal{Source: signal.SourceUnit, Unit: &signal.Unit{Unit: "wrk_x", Projects: []string{string(projOther)}}})
		time.Sleep(time.Minute)
		synctest.Wait()
		if last, _ := rig.u.LastPoll(); !last.Equal(start) {
			t.Fatalf("a pass at %v on another project's signal", last)
		}

		bus.Publish(signal.Signal{Source: signal.SourceUnit, Unit: &signal.Unit{Unit: "wrk_x", Projects: []string{string(projOther)}, Truncated: true}})
		time.Sleep(time.Second)
		synctest.Wait()
		if last, _ := rig.u.LastPoll(); !last.Equal(time.Now()) {
			t.Fatalf("last pass at %v, want one on the truncated signal at %v", last, time.Now())
		}
	})
}

// errRequests is a RequestReader that can't be read.
type errRequests struct{ err error }

func (f errRequests) Spec(context.Context, string, string) (books.Request, error) {
	return books.Request{}, f.err
}

func (f errRequests) Request(context.Context, string, string) (books.Request, error) {
	return books.Request{}, f.err
}

// The Requisitioner doesn't dispatch a unit whose parent unit's spec is
// draft or proposed (specs.md, "The approval gate").
func TestUnitsHoldsUnapprovedRequests(t *testing.T) {
	rig := newUnitsRig(t)
	states := []books.State{books.Draft, books.Proposed, books.Approved, books.Building, "", books.Applied}
	specs := unitSpecs{}
	var parents []ident.ID
	for _, st := range states {
		p := rig.unit(jam.UnitFields{Status: jam.UnitBacklog})
		if st != "" { // "": its parent has no spec
			specs[p.ID] = st
		}
		parents = append(parents, p.ID)
	}
	rig.u.requests = specs
	var want []string
	for i, p := range parents {
		c := rig.unit(jam.UnitFields{Parent: p})
		if i >= 2 { // the draft's and the proposed's are held
			want = append(want, c.Key())
		}
	}
	want = append(want, rig.unit(jam.UnitFields{}).Key()) // no parent
	rig.u.Pass(context.Background())

	if got := rig.raised(); !slices.Equal(got, want) {
		t.Fatalf("raised %v, want %v", got, want)
	}
}

// A unit waits while the specs that may hold it can't be read: its own,
// and its parent's.
func TestUnitsHoldsWhenTheRequestCantBeRead(t *testing.T) {
	rig := newUnitsRig(t)
	rig.u.requests = errRequests{errors.New("store down")}
	p := rig.unit(jam.UnitFields{Status: jam.UnitBacklog})
	rig.unit(jam.UnitFields{Parent: p.ID})
	rig.unit(jam.UnitFields{})
	rig.u.Pass(context.Background())
	if got := rig.raised(); len(got) != 0 {
		t.Fatalf("raised %v, want none", got)
	}
}

// An item whose own spec is draft or proposed waits, and so does every
// unit any depth under it; an approved spec holds none, children planned
// later too.
func TestUnitsHoldsAnItemAndItsTreeForItsSpec(t *testing.T) {
	rig := newUnitsRig(t)
	none := rig.unit(jam.UnitFields{}) // no spec
	p := rig.unit(jam.UnitFields{})
	c := rig.unit(jam.UnitFields{Parent: p.ID, Status: jam.UnitBacklog})
	rig.unit(jam.UnitFields{Parent: c.ID}) // under a proposed spec, two down
	a := rig.unit(jam.UnitFields{})
	ac := rig.unit(jam.UnitFields{Parent: a.ID})
	rig.u.requests = unitSpecs{p.ID: books.Proposed, a.ID: books.Approved}
	rig.u.Pass(context.Background())
	if got, want := rig.raised(), keys(none, a, ac); !slices.Equal(got, want) {
		t.Fatalf("raised %v, want %v", got, want)
	}
}

type fakeBriefer struct {
	text string
	err  error
}

func (b fakeBriefer) SpecBrief(context.Context, jam.UnitState) (string, error) { return b.text, b.err }

// The spec section comes after the unit and before the protocol (the rest
// of the brief is TestNativeBrief's); a failing briefer leaves it out.
func TestUnitsBriefInPrompt(t *testing.T) {
	rig := newUnitsRig(t)
	rig.u.SetBriefs(fakeBriefer{text: "## The spec: X"})
	rig.unit(jam.UnitFields{Body: "the body"})
	rig.u.Pass(context.Background())
	if len(rig.r.specs) != 1 {
		t.Fatalf("raises = %d", len(rig.r.specs))
	}
	p := rig.r.specs[0].Prompt
	a, b, c := strings.Index(p, "the body"), strings.Index(p, "## The spec: X"), strings.Index(p, "work:COV-1")
	if a < 0 || b < a || c < b {
		t.Fatalf("order wrong (%d, %d, %d):\n%s", a, b, c, p)
	}

	bad := newUnitsRig(t)
	bad.u.SetBriefs(fakeBriefer{err: errors.New("boom")})
	bad.unit(jam.UnitFields{})
	bad.u.Pass(context.Background())
	if len(bad.r.specs) != 1 || strings.Contains(bad.r.specs[0].Prompt, "The spec") {
		t.Fatalf("a failing briefer: raises = %d", len(bad.r.specs))
	}
}
