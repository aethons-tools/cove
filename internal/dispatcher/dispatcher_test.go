package dispatcher

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/allocator"
	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/jam"
)

type fakeTracker struct {
	ready       []scheduler.Issue
	comments    []scheduler.Comment
	transitions []struct {
		id   string
		role scheduler.Role
	}
	transitionErr error
	posted        []struct{ id, body string }
	postErr       error
}

func (f *fakeTracker) ListReady(ctx context.Context) ([]scheduler.Issue, error) {
	return f.ready, nil
}
func (f *fakeTracker) Comments(ctx context.Context, id string) ([]scheduler.Comment, error) {
	return f.comments, nil
}
func (f *fakeTracker) Transition(ctx context.Context, id string, role scheduler.Role) error {
	f.transitions = append(f.transitions, struct {
		id   string
		role scheduler.Role
	}{id, role})
	return f.transitionErr
}

func (f *fakeTracker) PostComment(ctx context.Context, id, body string) error {
	f.posted = append(f.posted, struct{ id, body string }{id, body})
	return f.postErr
}

type fakeRaiser struct {
	specs []jam.RaiseSpec
	err   error
}

func (f *fakeRaiser) Raise(ctx context.Context, spec jam.RaiseSpec) (jam.Instance, string, string, error) {
	f.specs = append(f.specs, spec)
	if f.err != nil {
		return jam.Instance{}, "", "", f.err
	}
	return jam.Instance{ActorID: spec.ActorID}, "tok", "sec", nil
}

type fakeRegistry struct{ insts []jam.Instance }

func (f *fakeRegistry) GetInstance(actorID string) (jam.Instance, bool) {
	for _, i := range f.insts {
		if i.ActorID == actorID {
			return i, true
		}
	}
	return jam.Instance{}, false
}
func (f *fakeRegistry) ListInstances() []jam.Instance { return f.insts }

// fakeAdmitter grants the first `allow` calls, then denies (or always grants when
// `grant` is set) — standing in for the Allocator so Requisitioner tests exercise
// grant-before-raise admission without a registry-derived cap. It records the
// reservation IDs it granted and the ones passed to RecordRelease so tests can
// assert grant ordering and compensation on post-grant failure.
type fakeAdmitter struct {
	allow    int  // grant the first `allow` Grant calls, then deny
	grant    bool // when true, always grant (ignores allow)
	calls    int
	granted  []string
	requests []allocator.Request
	released []string
	grantErr error
}

func (f *fakeAdmitter) Grant(_ context.Context, req allocator.Request) (bool, error) {
	f.calls++
	f.requests = append(f.requests, req)
	if f.grantErr != nil {
		return false, f.grantErr
	}
	ok := f.grant || f.calls <= f.allow
	if ok {
		f.granted = append(f.granted, req.ReservationID)
	}
	return ok, nil
}

func (f *fakeAdmitter) RecordRelease(_ context.Context, project, role, reservationID string) error {
	f.released = append(f.released, reservationID)
	return nil
}

func newTestDispatcher(t *fakeTracker, r *fakeRaiser, reg *fakeRegistry, allow int) *Dispatcher {
	return New(t, r, reg, &fakeAdmitter{allow: allow}, Config{Role: "worker", Project: "acme"}, nil)
}

func TestTickClaimsAndRaises(t *testing.T) {
	tr := &fakeTracker{ready: []scheduler.Issue{{ID: "id1", Identifier: "AET-1", Title: "do a thing", URL: "https://linear.app/aet/issue/AET-1", Description: "the desc", DispatchLabeled: true}}}
	r := &fakeRaiser{}
	d := newTestDispatcher(tr, r, &fakeRegistry{}, 5)
	d.tick(context.Background())

	if len(tr.transitions) != 1 || tr.transitions[0].id != "id1" || tr.transitions[0].role != scheduler.RoleInProgress {
		t.Fatalf("want one InProgress transition on id1, got %+v", tr.transitions)
	}
	if len(r.specs) != 1 {
		t.Fatalf("want 1 raise, got %d", len(r.specs))
	}
	s := r.specs[0]
	if !strings.HasPrefix(s.ActorID, "ses_") || s.Role != "worker" || s.Project != "acme" || s.Unit != "AET-1" {
		t.Fatalf("raise spec = %+v", s)
	}
	if s.UnitURL != "https://linear.app/aet/issue/AET-1" {
		t.Fatalf("raise spec UnitURL = %q, want the issue URL", s.UnitURL)
	}
	if s.Mission != "do a thing" || s.UnitTitle != "do a thing" {
		t.Fatalf("raise spec Mission, UnitTitle = %q, %q, want the issue title", s.Mission, s.UnitTitle)
	}
	if !strings.Contains(s.Prompt, "do a thing") || strings.Contains(s.Prompt, "worker-result") ||
		!strings.Contains(s.Prompt, "`report`") || !strings.Contains(s.Prompt, "`end`") || !strings.Contains(s.Prompt, "gh pr create") {
		t.Fatalf("prompt missing brief or result-protocol:\n%s", s.Prompt)
	}
}

func TestTickSkipsUnlabeledIssues(t *testing.T) {
	// An issue with no dispatch label must never be claimed or raised.
	tr := &fakeTracker{ready: []scheduler.Issue{{ID: "id1", Identifier: "AET-1", DispatchLabeled: false}}}
	r := &fakeRaiser{}
	newTestDispatcher(tr, r, &fakeRegistry{}, 5).tick(context.Background())
	if len(tr.transitions) != 0 || len(r.specs) != 0 {
		t.Fatalf("unlabeled issue must be skipped: transitions=%v raises=%v", tr.transitions, r.specs)
	}
}

func TestTickRaisesOnlyLabeledAmongMixed(t *testing.T) {
	// Mixed batch: only the dispatch-labeled issue is raised.
	tr := &fakeTracker{ready: []scheduler.Issue{
		{ID: "id1", Identifier: "AET-1", DispatchLabeled: false},
		{ID: "id2", Identifier: "AET-2", DispatchLabeled: true},
	}}
	r := &fakeRaiser{}
	newTestDispatcher(tr, r, &fakeRegistry{}, 5).tick(context.Background())
	if len(r.specs) != 1 || r.specs[0].Unit != "AET-2" {
		t.Fatalf("want only AET-2 raised, got %+v", r.specs)
	}
}

func TestTickDedupsExistingInstance(t *testing.T) {
	tr := &fakeTracker{ready: []scheduler.Issue{{ID: "id1", Identifier: "AET-1", DispatchLabeled: true}}}
	r := &fakeRaiser{}
	reg := &fakeRegistry{insts: []jam.Instance{{ActorID: "ses-earlier", Unit: "AET-1", Phase: jam.PhaseLive}}}
	newTestDispatcher(tr, r, reg, 5).tick(context.Background())
	if len(tr.transitions) != 0 || len(r.specs) != 0 {
		t.Fatalf("existing instance must be skipped: transitions=%v raises=%v", tr.transitions, r.specs)
	}
}

func TestTick_RaisesWhileAdmitted_DefersWhenNot(t *testing.T) {
	// The Requisitioner raises while the Allocator admits and defers (backpressure)
	// once it denies. The cap now lives behind Admitter, not a registry count.
	tr := &fakeTracker{ready: []scheduler.Issue{
		{ID: "id1", Identifier: "AET-1", DispatchLabeled: true},
		{ID: "id2", Identifier: "AET-2", DispatchLabeled: true},
		{ID: "id3", Identifier: "AET-3", DispatchLabeled: true},
	}}
	rz := &fakeRaiser{}
	reg := &fakeRegistry{} // no live instances → no dedup skips
	adm := &fakeAdmitter{allow: 2}
	d := New(tr, rz, reg, adm, Config{Role: "worker", Project: "acme"}, nil)

	d.tick(context.Background())

	if len(rz.specs) != 2 {
		t.Fatalf("raised %d, want 2 (admitter allowed 2 then denied)", len(rz.specs))
	}
}

func TestTick_GrantBeforeRaise_SuccessNoRelease(t *testing.T) {
	tr := &fakeTracker{ready: []scheduler.Issue{{ID: "1", Identifier: "AET-1", DispatchLabeled: true}}}
	rz := &fakeRaiser{}
	adm := &fakeAdmitter{grant: true}
	d := New(tr, rz, &fakeRegistry{}, adm, Config{Role: "worker", Project: "acme"}, nil)
	d.tick(context.Background())
	if len(adm.granted) != 1 || len(rz.specs) != 1 || adm.granted[0] != rz.specs[0].ActorID {
		t.Fatalf("Grant calls = %v, want the raised session's id", adm.granted)
	}
	want := allocator.Request{Project: "acme", Role: "worker", ReservationID: rz.specs[0].ActorID, Kind: allocator.SessionEphemeral}
	if adm.requests[0] != want {
		t.Fatalf("Requisitioner requested %+v, want an ephemeral reservation %+v", adm.requests[0], want)
	}
	if len(adm.released) != 0 {
		t.Fatalf("successful raise must not compensate, got releases %v", adm.released)
	}
	if len(rz.specs) != 1 {
		t.Fatalf("want 1 raise after grant, got %d", len(rz.specs))
	}
}

func TestTick_OverBudget_BreaksNoClaimNoRaise(t *testing.T) {
	tr := &fakeTracker{ready: []scheduler.Issue{{ID: "1", Identifier: "AET-1", DispatchLabeled: true}}}
	rz := &fakeRaiser{}
	adm := &fakeAdmitter{allow: 0} // Grant denies immediately
	d := New(tr, rz, &fakeRegistry{}, adm, Config{Role: "worker", Project: "acme"}, nil)
	d.tick(context.Background())
	if len(tr.transitions) != 0 || len(rz.specs) != 0 {
		t.Fatalf("over-budget must not claim or raise: transitions=%v raises=%v", tr.transitions, rz.specs)
	}
	if len(adm.released) != 0 {
		t.Fatalf("no grant happened, nothing to compensate, got %v", adm.released)
	}
}

func TestTick_GrantError_BreaksNoCompensation(t *testing.T) {
	tr := &fakeTracker{ready: []scheduler.Issue{{ID: "1", Identifier: "AET-1", DispatchLabeled: true}}}
	rz := &fakeRaiser{}
	adm := &fakeAdmitter{grantErr: errors.New("store boom")}
	d := New(tr, rz, &fakeRegistry{}, adm, Config{Role: "worker", Project: "acme"}, nil)
	d.tick(context.Background())
	if len(tr.transitions) != 0 || len(rz.specs) != 0 {
		t.Fatalf("grant error must back off before claim/raise: transitions=%v raises=%v", tr.transitions, rz.specs)
	}
	if len(adm.released) != 0 {
		t.Fatalf("no successful grant, nothing to compensate, got %v", adm.released)
	}
}

func TestTick_RaiseFailure_CompensatesRelease(t *testing.T) {
	tr := &fakeTracker{ready: []scheduler.Issue{{ID: "1", Identifier: "AET-1", DispatchLabeled: true}}}
	rz := &fakeRaiser{err: errors.New("launch boom")}
	adm := &fakeAdmitter{grant: true}
	d := New(tr, rz, &fakeRegistry{}, adm, Config{Role: "worker", Project: "acme"}, nil)
	d.tick(context.Background())
	if len(adm.released) != 1 || len(adm.granted) != 1 || adm.released[0] != adm.granted[0] {
		t.Fatalf("expected compensation release of the granted session, got %v (granted %v)", adm.released, adm.granted)
	}
	// ticket moves to needs-input on raise failure
	if len(tr.transitions) != 2 || tr.transitions[1].role != scheduler.RoleNeedsInput {
		t.Fatalf("want [InProgress, NeedsInput], got %+v", tr.transitions)
	}
}

func TestTick_ClaimFailure_CompensatesRelease(t *testing.T) {
	tr := &fakeTracker{
		ready:         []scheduler.Issue{{ID: "1", Identifier: "AET-1", DispatchLabeled: true}},
		transitionErr: errors.New("claim boom"),
	}
	rz := &fakeRaiser{}
	adm := &fakeAdmitter{grant: true}
	d := New(tr, rz, &fakeRegistry{}, adm, Config{Role: "worker", Project: "acme"}, nil)
	d.tick(context.Background())
	if len(rz.specs) != 0 {
		t.Fatalf("claim failure must skip raise, got %d raises", len(rz.specs))
	}
	if len(adm.released) != 1 || len(adm.granted) != 1 || adm.released[0] != adm.granted[0] {
		t.Fatalf("expected compensation release of the granted session, got %v (granted %v)", adm.released, adm.granted)
	}
}

func TestTickRaiseFailureMovesToNeedsInput(t *testing.T) {
	tr := &fakeTracker{ready: []scheduler.Issue{{ID: "id1", Identifier: "AET-1", DispatchLabeled: true}}}
	r := &fakeRaiser{err: errors.New("launch boom")}
	newTestDispatcher(tr, r, &fakeRegistry{}, 5).tick(context.Background())
	// InProgress (claim) then NeedsInput (failure).
	if len(tr.transitions) != 2 ||
		tr.transitions[0].role != scheduler.RoleInProgress ||
		tr.transitions[1].role != scheduler.RoleNeedsInput {
		t.Fatalf("want [InProgress, NeedsInput], got %+v", tr.transitions)
	}
}

// A raise failure leaves a comment on the ticket naming the error and the
// requisitioner (project, role) that tried, and still moves it to Needs Input.
func TestTickRaiseFailureCommentsOnTicket(t *testing.T) {
	tr := &fakeTracker{ready: []scheduler.Issue{{ID: "id1", Identifier: "AET-1", DispatchLabeled: true}}}
	r := &fakeRaiser{err: errors.New(`role "jam-go" not found in project acme`)}
	newTestDispatcher(tr, r, &fakeRegistry{}, 5).tick(context.Background())
	if len(tr.posted) != 1 || tr.posted[0].id != "id1" {
		t.Fatalf("want one comment on id1, got %+v", tr.posted)
	}
	for _, want := range []string{`role "jam-go" not found in project acme`, "project `acme`", "role `worker`"} {
		if !strings.Contains(tr.posted[0].body, want) {
			t.Errorf("comment missing %q:\n%s", want, tr.posted[0].body)
		}
	}
	if len(tr.transitions) != 2 || tr.transitions[1].role != scheduler.RoleNeedsInput {
		t.Fatalf("want [InProgress, NeedsInput], got %+v", tr.transitions)
	}
}

// A comment that fails to post is logged; the ticket still moves to Needs
// Input and the poll goes on to the next ticket.
func TestTickRaiseFailureCommentErrorKeepsGoing(t *testing.T) {
	tr := &fakeTracker{
		ready:   []scheduler.Issue{{ID: "id1", Identifier: "AET-1", DispatchLabeled: true}, {ID: "id2", Identifier: "AET-2", DispatchLabeled: true}},
		postErr: errors.New("tracker down"),
	}
	r := &fakeRaiser{err: errors.New("launch boom")}
	newTestDispatcher(tr, r, &fakeRegistry{}, 5).tick(context.Background())
	if len(r.specs) != 2 {
		t.Fatalf("want both tickets tried, got %d raises", len(r.specs))
	}
	if len(tr.transitions) != 4 || tr.transitions[1].role != scheduler.RoleNeedsInput || tr.transitions[3].role != scheduler.RoleNeedsInput {
		t.Fatalf("want each ticket moved to NeedsInput, got %+v", tr.transitions)
	}
}

func TestTickClaimFailureSkipsRaise(t *testing.T) {
	tr := &fakeTracker{ready: []scheduler.Issue{{ID: "id1", Identifier: "AET-1", DispatchLabeled: true}}, transitionErr: errors.New("claim boom")}
	r := &fakeRaiser{}
	newTestDispatcher(tr, r, &fakeRegistry{}, 5).tick(context.Background())
	if len(r.specs) != 0 {
		t.Fatalf("claim failure must skip raise, got %d raises", len(r.specs))
	}
}

// A ticket whose earlier session is gone gets a new session on re-dispatch.
func TestTickRedispatchStartsNewSession(t *testing.T) {
	tr := &fakeTracker{ready: []scheduler.Issue{{ID: "id1", Identifier: "AET-1", DispatchLabeled: true}}}
	r := &fakeRaiser{}
	reg := &fakeRegistry{insts: []jam.Instance{{ActorID: "ses-earlier", Unit: "AET-1", Phase: jam.PhaseGone}}}
	newTestDispatcher(tr, r, reg, 5).tick(context.Background())
	if len(r.specs) != 1 || r.specs[0].ActorID == "ses-earlier" {
		t.Fatalf("raises = %+v, want one new session", r.specs)
	}
}

// A ticket session waits for people instead of exiting: it calls them in and
// ends only once its work has landed.
func TestTurnEndProtocolNoExitOnQuestion(t *testing.T) {
	for _, want := range []string{"`call_in`", "only once your work has landed"} {
		if !strings.Contains(turnEndProtocol, want) {
			t.Errorf("turnEndProtocol missing %q", want)
		}
	}
	if strings.Contains(turnEndProtocol, "ask with `send` and end your turn") {
		t.Error("turnEndProtocol still tells a stuck session to end its turn after a send")
	}
}

// The brief tells a ticket session it can read its unit's log from the
// start, and how.
func TestPromptTellsTheWorkerToReadItsLog(t *testing.T) {
	tr := &fakeTracker{ready: []scheduler.Issue{{ID: "id1", Identifier: "AET-1", DispatchLabeled: true}}}
	r := &fakeRaiser{}
	newTestDispatcher(tr, r, &fakeRegistry{}, 5).tick(context.Background())
	if len(r.specs) != 1 || !strings.Contains(r.specs[0].Prompt, "`read` tool and `channel: work:AET-1`") {
		t.Fatalf("prompt does not say how to read the log:\n%+v", r.specs)
	}
}

// Update swaps the tracker and config from the next poll; LastPoll reports
// when each poll started and how it went.
func TestUpdateAndLastPoll(t *testing.T) {
	old := &fakeTracker{ready: []scheduler.Issue{{ID: "id1", Identifier: "AET-1", DispatchLabeled: true}}}
	r := &fakeRaiser{}
	d := newTestDispatcher(old, r, &fakeRegistry{}, 5)
	if at, res := d.LastPoll(); !at.IsZero() || res != "" {
		t.Fatalf("before the first poll: %v %q", at, res)
	}
	at := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	d.now = func() time.Time { return at }
	d.Poll(context.Background())
	if got, res := d.LastPoll(); !got.Equal(at) || res != "ok" {
		t.Errorf("after a poll: %v %q", got, res)
	}

	next := &fakeTracker{ready: []scheduler.Issue{{ID: "id2", Identifier: "DON-2", DispatchLabeled: true}}}
	d.Update(next, Config{Role: "lead", Project: "donuts"})
	d.Poll(context.Background())
	if len(r.specs) != 2 || r.specs[1].Unit != "DON-2" || r.specs[1].Role != "lead" || r.specs[1].Project != "donuts" {
		t.Fatalf("raises = %+v", r.specs)
	}
	if len(old.transitions) != 1 || len(next.transitions) != 1 {
		t.Errorf("transitions old %+v, new %+v", old.transitions, next.transitions)
	}
	if d.interval() != defaultPollInterval {
		t.Errorf("interval = %s, want the default", d.interval())
	}

	failing := &failingTracker{}
	d.Update(failing, Config{Role: "lead", Project: "donuts"})
	d.Poll(context.Background())
	if _, res := d.LastPoll(); res != "list ready failed: down" {
		t.Errorf("after a failed poll: %q", res)
	}
}

type failingTracker struct{ fakeTracker }

func (*failingTracker) ListReady(context.Context) ([]scheduler.Issue, error) {
	return nil, errors.New("down")
}

// cancelOnClaim is a fakeTracker whose claim (the move to in-progress)
// cancels the poll's context, as a Requisitioner stopped mid-poll. Like a
// real client, it fails a call on an ended context.
type cancelOnClaim struct {
	*fakeTracker
	cancel context.CancelFunc
}

func (c cancelOnClaim) Comments(ctx context.Context, id string) ([]scheduler.Comment, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return c.fakeTracker.Comments(ctx, id)
}

func (c cancelOnClaim) Transition(ctx context.Context, id string, role scheduler.Role) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	err := c.fakeTracker.Transition(ctx, id, role)
	if role == scheduler.RoleInProgress {
		c.cancel()
	}
	return err
}

// ctxRaiser is a fakeRaiser that fails on an ended context.
type ctxRaiser struct{ *fakeRaiser }

func (r ctxRaiser) Raise(ctx context.Context, spec jam.RaiseSpec) (jam.Instance, string, string, error) {
	if err := ctx.Err(); err != nil {
		return jam.Instance{}, "", "", err
	}
	return r.fakeRaiser.Raise(ctx, spec)
}

// A Requisitioner stopped mid-poll raises the ticket it already claimed,
// never leaving it In Progress with no session, and claims no other.
func TestStoppedMidPollFinishesItsClaim(t *testing.T) {
	tr := &fakeTracker{ready: []scheduler.Issue{
		{ID: "id1", Identifier: "AET-1", DispatchLabeled: true},
		{ID: "id2", Identifier: "AET-2", DispatchLabeled: true},
	}}
	ctx, cancel := context.WithCancel(context.Background())
	r := &fakeRaiser{}
	adm := &fakeAdmitter{grant: true}
	d := New(cancelOnClaim{tr, cancel}, ctxRaiser{r}, &fakeRegistry{}, adm, Config{Role: "worker", Project: "acme"}, nil)
	d.tick(ctx)
	if len(r.specs) != 1 || r.specs[0].Unit != "AET-1" {
		t.Fatalf("raised %+v, want AET-1 only", r.specs)
	}
	if len(tr.transitions) != 1 || len(adm.granted) != 1 || len(adm.released) != 0 {
		t.Fatalf("transitions %+v, granted %v, released %v", tr.transitions, adm.granted, adm.released)
	}

	// Its raise failing after the stop still releases the claim: needs-input.
	tr.transitions = nil
	ctx, cancel = context.WithCancel(context.Background())
	r = &fakeRaiser{err: errors.New("boom")}
	adm = &fakeAdmitter{grant: true}
	tr.ready = tr.ready[:1]
	d = New(cancelOnClaim{tr, cancel}, ctxRaiser{r}, &fakeRegistry{}, adm, Config{Role: "worker", Project: "acme"}, nil)
	d.tick(ctx)
	if len(tr.transitions) != 2 || tr.transitions[1].role != scheduler.RoleNeedsInput || len(adm.released) != 1 {
		t.Fatalf("transitions %+v, released %v", tr.transitions, adm.released)
	}
}
