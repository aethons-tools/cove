package main

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/dispatcher"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
)

// reportSetter stamps reports, as the supervisor does.
type reportSetter struct{ st *jam.MemStore }

func (s reportSetter) SetReport(actorID string, r jam.TicketReport) error {
	inst, _ := s.st.GetInstance(actorID)
	inst.Report = &r
	return s.st.PutInstance(inst)
}

// unitsServe is jam serve's units of work, wired as serve wires them, over
// in-memory stores: the Requisitioners of projects acme and ops, each with
// a block of role impl, the intercom that appends Jam's unit events, and
// POST /report. Every unit is Jam's own. The Requisitioners' passes are
// driven by hand.
type unitsServe struct {
	t      *testing.T
	st     *jam.MemStore
	units  *jam.MemUnitStore
	ic     *jam.Intercom
	lg     *intercom.Log
	set    *requisitionerSet
	raiser *recordingRaiser
	report http.Handler
	acme   ident.ID
	ops    ident.ID
}

func newUnitsServe(t *testing.T) *unitsServe {
	t.Helper()
	s := &unitsServe{t: t, st: jam.NewMemStore()}
	ctx := t.Context()
	for _, name := range []string{"acme", "ops"} {
		mustCreateProject(t, s.st, name)
		if err := s.st.PutRole(name, jam.Role{Name: "impl", Scope: jam.Scope{Addressing: []string{"user:*", "channel:*"}}}); err != nil {
			t.Fatal(err)
		}
	}
	s.acme, _ = jam.ProjectIDOf(s.st, "acme")
	s.ops, _ = jam.ProjectIDOf(s.st, "ops")

	s.units = jam.NewMemUnitStore(nil, nil)
	s.units.KeyPrefixes(func(p ident.ID) (string, bool) {
		switch p {
		case s.acme:
			return "ACME", true
		case s.ops:
			return "OPS", true
		}
		return "", false
	})
	s.units.KeepLogs(s.st, nil)
	s.lg = intercom.NewMemLog(nil)
	s.ic = jam.NewIntercom(s.st, nil, s.lg, nil, nil)
	s.ic.SetUnits(s.units)
	s.raiser = &recordingRaiser{st: s.st}
	s.set = newRequisitionerSet(s.st, s.units, raiseAndSetUp{s.raiser, s.ic}, grantAll{}, nil)
	s.set.run = func(context.Context, *dispatcher.Units) {}
	for _, project := range []ident.ID{s.acme, s.ops} {
		if err := s.st.SetProjectRequisitioner(string(project), &jam.ProjectRequisitioner{Role: "impl", MaxConcurrent: 2}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.set.reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	rh := jam.NewReportHandler(s.st, ticketReporter{}, reportSetter{s.st}, time.Now, slog.New(slog.DiscardHandler))
	rh.SetIntercom(s.ic)
	s.report = rh
	return s
}

// raiseAndSetUp raises as the supervisor does: the instance in the store,
// then its conversations set up, which makes the session its unit's worker.
type raiseAndSetUp struct {
	*recordingRaiser
	ic *jam.Intercom
}

func (r raiseAndSetUp) Raise(ctx context.Context, spec jam.RaiseSpec) (jam.Instance, string, string, error) {
	inst, a, b, err := r.recordingRaiser.Raise(ctx, spec)
	if err != nil {
		return inst, a, b, err
	}
	return inst, a, b, r.ic.SetUp(inst)
}

// ready makes an autonomous todo unit in project, titled title.
func (s *unitsServe) ready(project ident.ID, title string) jam.UnitState {
	s.t.Helper()
	u, err := s.units.Create(s.t.Context(), project, jam.UnitFields{Title: title, Lane: jam.LaneAutonomous, Status: jam.UnitTodo}, "user:ann")
	if err != nil {
		s.t.Fatal(err)
	}
	return u
}

// pass has project's Requisitioner make a pass.
func (s *unitsServe) pass(project ident.ID) {
	s.t.Helper()
	r := s.set.running[string(project)]
	if r == nil || r.disp == nil {
		s.t.Fatalf("no Requisitioner runs for %s", project)
	}
	r.disp.Pass(s.t.Context())
}

// unit is the unit key names.
func (s *unitsServe) unit(key string) jam.UnitState {
	s.t.Helper()
	u, ok := s.units.UnitByKey([]ident.ID{s.acme, s.ops}, key)
	if !ok {
		s.t.Fatalf("no unit for %s", key)
	}
	return u
}

// postReport posts a report as session, as its studio's report tool does.
func (s *unitsServe) postReport(token, body string) int {
	req := httptest.NewRequest(http.MethodPost, "/report", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	s.report.ServeHTTP(rec, req)
	return rec.Code
}

// The whole flow of a unit of work through jam serve: a ready unit of
// Jam's own; the Requisitioner of its project dispatches it; the session
// reports, once however often it retries; and the project's status board
// lists it.
func TestServeUnitsFlow(t *testing.T) {
	s := newUnitsServe(t)
	u := s.ready(s.acme, "do it")
	key := u.Key()

	// Dispatched: claimed, and raised on the unit.
	s.pass(s.ops) // another project's: it claims nothing
	if r := s.raiser.raised(); len(r) != 0 {
		t.Fatalf("ops raised %+v", r)
	}
	s.pass(s.acme)
	r := s.raiser.raised()
	if len(r) != 1 || r[0].Unit != key || r[0].UnitID != u.ID || r[0].Project != string(s.acme) {
		t.Fatalf("raised %+v", r)
	}
	session := r[0].ActorID
	if u = s.unit(key); u.Status != jam.UnitInProgress || u.Claim == nil || len(u.Workers) != 1 || u.Log == "" {
		t.Fatalf("dispatched: %+v", u)
	}

	// Reported: unit.reported; a retry appends nothing more to its log.
	if err := s.st.AddActor(jam.Actor{ID: session, TokenHash: jam.HashToken("tok"), Grants: []jam.Grant{{Project: "acme", Role: "impl"}}}); err != nil {
		t.Fatal(err)
	}
	report := `{"state":"in-review","summary":"PR is up","pr":"https://github.com/acme/app/pull/9"}`
	for range 2 {
		if code := s.postReport("tok", report); code != http.StatusNoContent {
			t.Fatalf("report = %d", code)
		}
	}
	if u = s.unit(key); u.Status != jam.UnitInReview || u.Reported == nil || len(u.PRs) != 1 {
		t.Fatalf("reported: %+v", u)
	}
	if entries := s.lg.ChannelBefore(u.Log, 1<<62, 100); len(entries) != 1 || !strings.Contains(entries[0].Body, "PR is up") {
		t.Fatalf("the log's entries = %+v, want the report once", entries)
	}

	// Each project's status board lists it where it is.
	for project, want := range map[ident.ID]int{s.acme: 1, s.ops: 0} {
		b, _, err := newUnitBoard(s.st, s.units, string(project))
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := b.ListBoard(t.Context(), time.Time{}); len(got) != want {
			t.Errorf("%s's board = %+v, want %d", project, got, want)
		}
	}
}

// An unfinished session's teardown blocks its unit, once however often it
// is told.
func TestServeUnitsBlock(t *testing.T) {
	s := newUnitsServe(t)
	key := s.ready(s.acme, "block me").Key()
	s.pass(s.acme)
	inst, _ := s.st.GetInstance(s.raiser.raised()[0].ActorID)
	blocker := s.ic.UnitBlocker(nil)
	for range 2 {
		if err := blocker.BlockUnfinished(t.Context(), inst, "the session ended"); err != nil {
			t.Fatal(err)
		}
	}
	if u := s.unit(key); u.Status != jam.UnitBlocked {
		t.Fatalf("blocked: %+v", u)
	}
}

// A raise that fails releases the claim and moves the unit to needs-input.
func TestServeUnitsRaiseFailure(t *testing.T) {
	s := newUnitsServe(t)
	s.raiser.err = errNoStudio
	key := s.ready(s.acme, "no room").Key()
	s.pass(s.acme)
	if r := s.raiser.raised(); len(r) != 1 || r[0].Unit != key {
		t.Fatalf("raised %+v", r)
	}
	if u := s.unit(key); u.Status != jam.UnitNeedsInput || u.Claim != nil {
		t.Fatalf("after the failed raise: %+v", u)
	}
}

var errNoStudio = errString("no studio")

type errString string

func (e errString) Error() string { return string(e) }
