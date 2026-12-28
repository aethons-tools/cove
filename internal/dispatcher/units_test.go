package dispatcher

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aethons-tools/cove/internal/allocator"
	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/signal"
)

var unitsT0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

const (
	projAcme  ident.ID = "prj_acme"
	projOther ident.ID = "prj_other"
	connLin            = "lin"
)

type fakeCommenter struct {
	comments []scheduler.Comment
	err      error
	keys     []string
}

func (f *fakeCommenter) Comments(_ context.Context, key string) ([]scheduler.Comment, error) {
	f.keys = append(f.keys, key)
	return f.comments, f.err
}

// unitsRig is a Units over an in-memory UnitStore, its clock at now.
type unitsRig struct {
	t     *testing.T
	store *jam.MemUnitStore
	c     *fakeCommenter
	r     *fakeRaiser
	reg   *fakeRegistry
	adm   *fakeAdmitter
	u     *Units
	now   time.Time
}

func linearUnitsConfig() UnitsConfig {
	return UnitsConfig{Role: "worker", Project: "acme", ProjectID: projAcme, Connection: connLin, Tracker: "linear", Scope: "AET"}
}

func newUnitsRig(t *testing.T, cfg UnitsConfig) *unitsRig {
	t.Helper()
	rig := &unitsRig{t: t, store: jam.NewMemUnitStore(nil, nil), c: &fakeCommenter{}, r: &fakeRaiser{}, reg: &fakeRegistry{}, adm: &fakeAdmitter{grant: true}, now: unitsT0}
	rig.u = NewUnits(rig.store, rig.c, rig.r, rig.reg, rig.adm, nil, nil, cfg, nil)
	rig.u.now = func() time.Time { return rig.now }
	return rig
}

// unitOpt changes a test unit's first observation.
type unitOpt func(*jam.IssueObservedData)

func status(s jam.UnitStatus) unitOpt { return func(d *jam.IssueObservedData) { d.Status = &s } }
func priority(p int) unitOpt          { return func(d *jam.IssueObservedData) { d.Priority = &p } }
func labels(l ...string) unitOpt      { return func(d *jam.IssueObservedData) { d.Labels = &l } }
func held() unitOpt                   { return func(d *jam.IssueObservedData) { h := true; d.Held = &h } }
func blockers(b ...ident.ID) unitOpt {
	return func(d *jam.IssueObservedData) { d.Blockers = &b }
}
func created(at time.Time) unitOpt { return func(d *jam.IssueObservedData) { d.Created = &at } }

// unit creates a unit of project on conn with key: a ready, dispatch-labeled
// issue unless opts say otherwise.
func (rig *unitsRig) unitIn(project ident.ID, conn, key string, opts ...unitOpt) jam.UnitState {
	rig.t.Helper()
	ctx := context.Background()
	s, err := rig.store.CreateRef(ctx, project, &jam.UnitRef{Connection: conn, Key: key, Issue: "id-" + key, URL: "https://tracker/" + key}, false)
	if err != nil {
		rig.t.Fatal(err)
	}
	title, body := "title of "+key, "body of "+key
	d := jam.IssueObservedData{Updated: unitsT0, Title: &title, Body: &body}
	for _, o := range append([]unitOpt{status(jam.UnitReady), labels("dispatch:go"), created(unitsT0)}, opts...) {
		o(&d)
	}
	ev := jam.NewUnitEvent(conn, unitsT0, d)
	ev.ID = jam.ObservedEventID(conn, "id-"+key, unitsT0)
	if s, err = rig.store.Append(ctx, s.ID, ev); err != nil {
		rig.t.Fatal(err)
	}
	return s
}

func (rig *unitsRig) unit(key string, opts ...unitOpt) jam.UnitState {
	rig.t.Helper()
	return rig.unitIn(projAcme, connLin, key, opts...)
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

func TestUnitsClaimsAndRaises(t *testing.T) {
	rig := newUnitsRig(t, linearUnitsConfig())
	rig.c.comments = []scheduler.Comment{{Author: "pm", Body: "please hurry"}}
	u := rig.unit("AET-1")
	rig.u.Pass(context.Background())

	if len(rig.r.specs) != 1 {
		t.Fatalf("raises = %d, want 1", len(rig.r.specs))
	}
	s := rig.r.specs[0]
	if !strings.HasPrefix(s.ActorID, "ses_") || s.Role != "worker" || s.Project != "acme" || s.Unit != "AET-1" || s.UnitID != u.ID {
		t.Fatalf("raise spec = %+v", s)
	}
	if s.Mission != "title of AET-1" || s.UnitTitle != "title of AET-1" || s.UnitURL != "https://tracker/AET-1" {
		t.Fatalf("raise spec mission, title, URL = %q, %q, %q", s.Mission, s.UnitTitle, s.UnitURL)
	}
	for _, want := range []string{"title of AET-1", "body of AET-1", "please hurry", "work:AET-1", "`report`", "gh pr create"} {
		if !strings.Contains(s.Prompt, want) {
			t.Fatalf("prompt lacks %q:\n%s", want, s.Prompt)
		}
	}
	if !slices.Equal(rig.c.keys, []string{"AET-1"}) {
		t.Fatalf("comments read for %v, want AET-1", rig.c.keys)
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

func TestUnitsPriorityOrder(t *testing.T) {
	rig := newUnitsRig(t, linearUnitsConfig())
	rig.unit("AET-1", priority(0))
	rig.unit("AET-2", priority(4))
	rig.unit("AET-3", priority(1), created(unitsT0.Add(time.Hour)))
	rig.unit("AET-4", priority(3))
	rig.unit("AET-5", priority(1))
	rig.unit("AET-6", priority(2))
	rig.unit("AET-7", priority(0), created(unitsT0.Add(-time.Hour)))
	rig.u.Pass(context.Background())

	want := []string{"AET-5", "AET-3", "AET-6", "AET-4", "AET-2", "AET-7", "AET-1"}
	if got := rig.raised(); !slices.Equal(got, want) {
		t.Fatalf("raised %v, want %v", got, want)
	}
}

func TestUnitsGating(t *testing.T) {
	rig := newUnitsRig(t, linearUnitsConfig())
	done := rig.unit("AET-90", status(jam.UnitDone))
	open := rig.unit("AET-91", status(jam.UnitInProgress))
	canceled := rig.unit("AET-92", status(jam.UnitCanceled))
	deleted := rig.unit("AET-93", status(jam.UnitDone))
	rig.append(deleted.ID, jam.IssueGoneData{Reason: jam.GoneDeleted})

	rig.unit("AET-1")                            // raised
	rig.unit("AET-2", blockers(done.ID))         // raised: its blocker is done
	rig.unit("AET-3", labels("class:go"))        // no dispatch label
	rig.unit("AET-4", status(jam.UnitBacklog))   // not ready
	rig.unit("AET-5", held())                    // more relations than read
	rig.unit("AET-6", blockers(open.ID))         // blocked
	rig.unit("AET-7", blockers(canceled.ID))     // a canceled Linear blocker still blocks
	rig.unit("AET-8", blockers(deleted.ID))      // a deleted blocker never is satisfied
	rig.unit("AET-9", blockers("wrk_missing"))   // no unit for the blocker
	rig.unitIn(projAcme, "other-conn", "AET-10") // another connection
	rig.unitIn(projOther, connLin, "AET-11")     // another project
	rig.unit("BOT-12")                           // out of the block's scope
	gone := rig.unit("AET-13")                   // gone
	rig.append(gone.ID, jam.IssueGoneData{Reason: jam.GoneOutOfScope})
	ref, err := rig.store.CreateRef(context.Background(), "", &jam.UnitRef{Connection: connLin, Key: "AET-14"}, true)
	if err != nil {
		t.Fatal(err)
	}
	rig.append(ref.ID, jam.IssueObservedData{Updated: unitsT0, Status: ptr(jam.UnitReady), Labels: &[]string{"dispatch:go"}})

	rig.u.Pass(context.Background())
	if got, want := rig.raised(), []string{"AET-1", "AET-2"}; !slices.Equal(got, want) {
		t.Fatalf("raised %v, want %v", got, want)
	}
}

func TestUnitsCanceledBlockerSatisfiesOnGitHub(t *testing.T) {
	cfg := UnitsConfig{Role: "worker", Project: "acme", ProjectID: projAcme, Connection: "gh", Tracker: "github", Scope: "acme/board"}
	rig := newUnitsRig(t, cfg)
	canceled := rig.unitIn(projAcme, "gh", "acme/board#90", status(jam.UnitCanceled))
	rig.unitIn(projAcme, "gh", "Acme/Board#1", blockers(canceled.ID))
	rig.unitIn(projAcme, "gh", "acme/other#2")
	rig.u.Pass(context.Background())
	if got, want := rig.raised(), []string{"Acme/Board#1"}; !slices.Equal(got, want) {
		t.Fatalf("raised %v, want %v", got, want)
	}
}

func TestUnitsDedup(t *testing.T) {
	rig := newUnitsRig(t, linearUnitsConfig())
	claimed := rig.unit("AET-1")
	rig.append(claimed.ID, jam.UnitClaimedData{Session: "ses_claim", Role: "worker"})
	rig.append(claimed.ID, jam.IssueObservedData{Updated: unitsT0.Add(time.Minute), Status: ptr(jam.UnitReady)}) // a person moved it back
	byID := rig.unit("AET-2")
	rig.unit("AET-3") // its session predates units: found by key
	rig.unit("AET-4") // its session is gone
	rig.unit("AET-5")
	rig.reg.insts = []jam.Instance{
		{ActorID: "ses_claim", Phase: jam.PhaseLive},
		{ActorID: "ses_a", Unit: "AET-2-old-key", UnitID: byID.ID, Phase: jam.PhaseRecovering},
		{ActorID: "ses_b", Unit: "AET-3", Phase: jam.PhaseLive},
		{ActorID: "ses_c", Unit: "AET-4", Phase: jam.PhaseGone},
	}
	rig.u.Pass(context.Background())
	if got, want := rig.raised(), []string{"AET-4", "AET-5"}; !slices.Equal(got, want) {
		t.Fatalf("raised %v, want %v", got, want)
	}
}

func TestUnitsCaps(t *testing.T) {
	rig := newUnitsRig(t, linearUnitsConfig())
	rig.adm = &fakeAdmitter{allow: 1}
	rig.u.admitter = rig.adm
	rig.unit("AET-1", priority(3))
	rig.unit("AET-2", priority(1))
	rig.unit("AET-3", priority(2))
	rig.u.Pass(context.Background())

	if got, want := rig.raised(), []string{"AET-2"}; !slices.Equal(got, want) {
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
	rig := newUnitsRig(t, linearUnitsConfig())
	rig.adm.grantErr = errors.New("ledger down")
	rig.unit("AET-1")
	rig.unit("AET-2")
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
	key string
}

func (s racingStore) AppendAt(ctx context.Context, unit ident.ID, seq int64, evs ...jam.UnitEvent) (jam.UnitState, error) {
	if st, ok := s.Unit(unit); ok && st.Ref.Key == s.key {
		title := "renamed"
		if _, err := s.Append(ctx, unit, jam.NewUnitEvent(connLin, unitsT0, jam.IssueObservedData{Updated: unitsT0.Add(time.Minute), Title: &title})); err != nil {
			return jam.UnitState{}, err
		}
	}
	return s.MemUnitStore.AppendAt(ctx, unit, seq, evs...)
}

func TestUnitsClaimRace(t *testing.T) {
	rig := newUnitsRig(t, linearUnitsConfig())
	rig.u.units = racingStore{MemUnitStore: rig.store, key: "AET-1"}
	lost := rig.unit("AET-1", priority(1))
	rig.unit("AET-2", priority(2))
	rig.u.Pass(context.Background())

	if got, want := rig.raised(), []string{"AET-2"}; !slices.Equal(got, want) {
		t.Fatalf("raised %v, want %v", got, want)
	}
	if st := rig.state(lost.ID); st.Claim != nil || st.Status != jam.UnitReady {
		t.Fatalf("the raced unit: claim %+v, status %s; want unclaimed and ready", st.Claim, st.Status)
	}
	if len(rig.adm.granted) != 2 || !slices.Equal(rig.adm.released, rig.adm.granted[:1]) {
		t.Fatalf("granted %v, released %v: the raced unit's slot must be released", rig.adm.granted, rig.adm.released)
	}
}

func TestUnitsRaiseFailure(t *testing.T) {
	for _, tc := range []struct {
		name     string
		raiseErr error
		commErr  error
		want     string
	}{
		{"raise", errors.New("no studio manager"), nil, "no studio manager"},
		{"comments", nil, errors.New("rate limited"), "comments: rate limited"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newUnitsRig(t, linearUnitsConfig())
			rig.r.err, rig.c.err = tc.raiseErr, tc.commErr
			u := rig.unit("AET-1")
			rig.u.Pass(context.Background())

			st := rig.state(u.ID)
			if st.Claim != nil || st.Status != jam.UnitNeedsInput {
				t.Fatalf("claim %+v, status %s; want none and needs-input", st.Claim, st.Status)
			}
			evs := rig.store.Events(u.ID, 0, 0)
			last := evs[len(evs)-1]
			d, ok := last.Data.(jam.RaiseFailedData)
			if !ok || d.Role != "worker" || d.Error != tc.want || !slices.Equal(rig.adm.released, []string{string(d.Session)}) {
				t.Fatalf("last event %s %+v, released %v", last.Kind, last.Data, rig.adm.released)
			}
			if kinds := rig.kinds(u.ID); !slices.Equal(kinds[len(kinds)-2:], []jam.UnitEventKind{jam.KindUnitClaimed, jam.KindRaiseFailed}) {
				t.Fatalf("events %v", kinds)
			}
		})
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
	rig := newUnitsRig(t, linearUnitsConfig())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rig.u.units = cancelOnClaimStore{MemUnitStore: rig.store, cancel: cancel}
	rig.u.raiser = ctxRaiser{rig.r}
	first := rig.unit("AET-1", priority(1))
	second := rig.unit("AET-2", priority(2))
	rig.u.Pass(ctx)

	if got, want := rig.raised(), []string{"AET-1"}; !slices.Equal(got, want) {
		t.Fatalf("raised %v, want %v", got, want)
	}
	if st := rig.state(first.ID); st.Claim == nil || st.Status != jam.UnitInProgress {
		t.Fatalf("the claimed unit: claim %+v, status %s; want claimed and in-progress", st.Claim, st.Status)
	}
	if st := rig.state(second.ID); st.Claim != nil || st.Status != jam.UnitReady {
		t.Fatalf("the next unit: claim %+v, status %s; want unclaimed and ready", st.Claim, st.Status)
	}
	if len(rig.adm.granted) != 1 || len(rig.adm.released) != 0 {
		t.Fatalf("granted %v, released %v", rig.adm.granted, rig.adm.released)
	}
}

// A raise failing after the Requisitioner is stopped mid-pass still records
// raise.failed and releases the slot, and claims no other unit.
func TestUnitsStoppedMidPassRecordsARaiseFailure(t *testing.T) {
	rig := newUnitsRig(t, linearUnitsConfig())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rig.u.units = cancelOnClaimStore{MemUnitStore: rig.store, cancel: cancel}
	rig.u.admitter = ctxAdmitter{rig.adm}
	rig.r.err = errors.New("boom")
	u := rig.unit("AET-1", priority(1))
	next := rig.unit("AET-2", priority(2))
	rig.u.Pass(ctx)

	evs := rig.store.Events(u.ID, 0, 0)
	d, ok := evs[len(evs)-1].Data.(jam.RaiseFailedData)
	if !ok || d.Error != "boom" || !slices.Equal(rig.adm.released, []string{string(d.Session)}) {
		t.Fatalf("last event %+v, released %v; want raise.failed boom and its slot released", evs[len(evs)-1], rig.adm.released)
	}
	if st := rig.state(u.ID); st.Claim != nil || st.Status != jam.UnitNeedsInput {
		t.Fatalf("claim %+v, status %s; want none and needs-input", st.Claim, st.Status)
	}
	if st := rig.state(next.ID); st.Claim != nil || st.Status != jam.UnitReady || len(rig.adm.granted) != 1 {
		t.Fatalf("the next unit: claim %+v, status %s, granted %v; want unclaimed, ready, one grant", st.Claim, st.Status, rig.adm.granted)
	}
}

func TestUnitsSweepReleasesLostClaims(t *testing.T) {
	rig := newUnitsRig(t, linearUnitsConfig())
	lost := rig.unit("AET-1", status(jam.UnitInProgress))
	rig.append(lost.ID, jam.UnitClaimedData{Session: "ses_lost", Role: "worker"})
	young := rig.unit("AET-2", status(jam.UnitInProgress))
	live := rig.unit("AET-3", status(jam.UnitInProgress))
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
	rig := newUnitsRig(t, linearUnitsConfig())
	lost := rig.unit("AET-1", status(jam.UnitInReview))
	rig.append(lost.ID, jam.WorkerStartedData{Session: "ses_lost", Label: "w1"})
	live := rig.unit("AET-2", status(jam.UnitInReview))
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

func TestUnitsTeamHandover(t *testing.T) {
	// A team handed from acme to other: the adapter moves acme's units, so
	// acme's Requisitioner no longer raises them and other's does.
	acme := newUnitsRig(t, linearUnitsConfig())
	other := &unitsRig{t: t, store: acme.store, c: &fakeCommenter{}, r: &fakeRaiser{}, reg: acme.reg, adm: &fakeAdmitter{grant: true}, now: unitsT0}
	ocfg := linearUnitsConfig()
	ocfg.Project, ocfg.ProjectID = "other", projOther
	other.u = NewUnits(acme.store, other.c, other.r, other.reg, other.adm, nil, nil, ocfg, nil)
	other.u.now = func() time.Time { return other.now }

	u := acme.unit("AET-1")
	acme.append(u.ID, jam.UnitMovedData{Project: projOther, From: projAcme})
	acme.u.Pass(context.Background())
	other.u.Pass(context.Background())
	if len(acme.r.specs) != 0 {
		t.Fatalf("acme raised %v after the move", acme.raised())
	}
	if got := other.raised(); !slices.Equal(got, []string{"AET-1"}) || other.r.specs[0].Project != "other" {
		t.Fatalf("other raised %v (%+v), want AET-1 in project other", got, other.r.specs)
	}

	// acme's block now names a new team: a unit of its old team that the
	// resync hasn't moved yet isn't raised.
	acme.unit("AET-2")
	cfg := linearUnitsConfig()
	cfg.Scope = "NEW"
	acme.u.Update(cfg)
	acme.unit("NEW-3")
	acme.u.Pass(context.Background())
	if got := acme.raised(); !slices.Equal(got, []string{"NEW-3"}) {
		t.Fatalf("acme raised %v, want only NEW-3", got)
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

func TestUnitsRunPassesOnAUnitSignal(t *testing.T) {
	rig := newUnitsRig(t, linearUnitsConfig())
	bus := &fakeBus{ch: make(chan signal.Signal, 4)}
	cfg := linearUnitsConfig()
	cfg.PollInterval = time.Hour
	rig.u = NewUnits(rig.store, rig.c, rig.r, rig.reg, rig.adm, nil, bus, cfg, nil)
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
		rig := newUnitsRig(t, linearUnitsConfig())
		bus := &fakeBus{ch: make(chan signal.Signal, 4)}
		cfg := linearUnitsConfig()
		cfg.PollInterval = time.Hour
		rig.u = NewUnits(rig.store, rig.c, rig.r, rig.reg, rig.adm, nil, bus, cfg, nil)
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

func ptr[T any](v T) *T { return &v }

// fakeRequests is a project's requests by id, for the request hold.
type fakeRequests struct {
	states map[string]books.State
	err    error
}

func (f fakeRequests) Request(_ context.Context, project, id string) (books.Request, error) {
	if f.err != nil {
		return books.Request{}, f.err
	}
	st, ok := f.states[id]
	if !ok || project != string(projAcme) {
		return books.Request{}, books.ErrNotFound
	}
	return books.Request{ID: id, State: st}, nil
}

// Spec finds no request on a unit: each is found by its unit's key.
func (f fakeRequests) Spec(_ context.Context, _, _ string) (books.Request, error) {
	if f.err != nil {
		return books.Request{}, f.err
	}
	return books.Request{}, books.ErrNotFound
}

func parent(id ident.ID) unitOpt { return func(d *jam.IssueObservedData) { d.Parent = &id } }

// The Requisitioner doesn't dispatch a unit whose parent unit's spec is
// draft or proposed (specs.md, "The approval gate").
func TestUnitsHoldsUnapprovedRequests(t *testing.T) {
	rig := newUnitsRig(t, linearUnitsConfig())
	rig.u.requests = fakeRequests{states: map[string]books.State{
		"AET-10": books.Draft, "AET-20": books.Proposed, "AET-30": books.Approved, "AET-40": books.Building,
		"AET-60": books.Applied,
	}}
	parents := map[string]ident.ID{}
	for _, k := range []string{"AET-10", "AET-20", "AET-30", "AET-40", "AET-50", "AET-60"} {
		parents[k] = rig.unit(k, status(jam.UnitBacklog)).ID
	}
	rig.unit("AET-11", parent(parents["AET-10"])) // held: a draft
	rig.unit("AET-21", parent(parents["AET-20"])) // held: proposed
	rig.unit("AET-31", parent(parents["AET-30"]))
	rig.unit("AET-41", parent(parents["AET-40"]))
	rig.unit("AET-51", parent(parents["AET-50"])) // its parent has no request
	rig.unit("AET-61", parent(parents["AET-60"]))
	rig.unit("AET-71", parent("wrk_missing")) // its parent isn't known
	rig.unit("AET-81")                        // no parent
	rig.u.Pass(context.Background())

	want := []string{"AET-31", "AET-41", "AET-51", "AET-61", "AET-71", "AET-81"}
	if got := rig.raised(); !slices.Equal(got, want) {
		t.Fatalf("raised %v, want %v", got, want)
	}
}

// A unit waits while the specs that may hold it can't be read: its own,
// and its parent's.
func TestUnitsHoldsWhenTheRequestCantBeRead(t *testing.T) {
	rig := newUnitsRig(t, linearUnitsConfig())
	rig.u.requests = fakeRequests{err: errors.New("store down")}
	p := rig.unit("AET-10", status(jam.UnitBacklog))
	rig.unit("AET-11", parent(p.ID))
	rig.unit("AET-12")
	rig.u.Pass(context.Background())
	if got := rig.raised(); len(got) != 0 {
		t.Fatalf("raised %v, want none", got)
	}
}

// An item whose own spec is draft or proposed waits, and so does every
// unit any depth under it; an approved spec holds none, children planned
// later too.
func TestUnitsHoldsAnItemAndItsTreeForItsSpec(t *testing.T) {
	rig := newUnitsRig(t, linearUnitsConfig())
	rig.u.requests = fakeRequests{states: map[string]books.State{"AET-10": books.Proposed, "AET-30": books.Approved}}
	rig.unit("AET-20") // no spec
	p := rig.unit("AET-10")
	c := rig.unit("AET-11", parent(p.ID), status(jam.UnitBacklog))
	rig.unit("AET-111", parent(c.ID)) // under a proposed spec, two down
	a := rig.unit("AET-30")
	rig.unit("AET-31", parent(a.ID))
	rig.u.Pass(context.Background())
	if got, want := rig.raised(), []string{"AET-20", "AET-30", "AET-31"}; !slices.Equal(got, want) {
		t.Fatalf("raised %v, want %v", got, want)
	}
}

type fakeBriefer struct {
	text string
	err  error
}

func (b fakeBriefer) SpecBrief(context.Context, jam.UnitState) (string, error) { return b.text, b.err }

func TestUnitsBriefInPrompt(t *testing.T) {
	rig := newUnitsRig(t, linearUnitsConfig())
	rig.u.SetBriefs(fakeBriefer{text: "## The spec: X"})
	rig.unit("AET-1")
	rig.u.Pass(context.Background())
	if len(rig.r.specs) != 1 {
		t.Fatalf("raises = %d", len(rig.r.specs))
	}
	p := rig.r.specs[0].Prompt
	a, b, c := strings.Index(p, "body of AET-1"), strings.Index(p, "## The spec: X"), strings.Index(p, "work:AET-1")
	if a < 0 || b < a || c < b {
		t.Fatalf("order wrong (%d, %d, %d):\n%s", a, b, c, p)
	}

	bad := newUnitsRig(t, linearUnitsConfig())
	bad.u.SetBriefs(fakeBriefer{err: errors.New("boom")})
	bad.unit("AET-1")
	bad.u.Pass(context.Background())
	if len(bad.r.specs) != 1 || strings.Contains(bad.r.specs[0].Prompt, "The spec") {
		t.Fatalf("a failing briefer: raises = %d", len(bad.r.specs))
	}
}
