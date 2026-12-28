package main

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/dispatcher"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/signal/signaltest"
	"github.com/aethons-tools/cove/internal/tracker"
	"github.com/aethons-tools/cove/internal/unitsync"
)

// teamView is one Linear team's client on a fake tracker that holds every
// team's issues: Changes and Snapshot read that team's only, as a block's
// client does, and a key moves between teams within the one tracker.
type teamView struct {
	*fakeTracker
	team string
}

func (v teamView) Changes(ctx context.Context, since tracker.Cursor) ([]tracker.Issue, tracker.Cursor, error) {
	issues, _, err := v.fakeTracker.Changes(ctx, since)
	issues = slices.DeleteFunc(issues, func(is tracker.Issue) bool { return is.Team != v.team })
	next := tracker.Cursor{Updated: since.Updated}
	for _, is := range issues {
		next.Updated = is.Updated // oldest update first
	}
	return issues, next, err
}

func (v teamView) Snapshot(ctx context.Context, doneSince time.Time) ([]tracker.Issue, error) {
	issues, err := v.fakeTracker.Snapshot(ctx, doneSince)
	return slices.DeleteFunc(issues, func(is tracker.Issue) bool { return is.Team != v.team }), err
}

// rekey moves the issue at old to team, under key now: a Linear issue moved
// between teams keeps its id and gets a new key.
func (f *fakeTracker) rekey(old, now, team string) {
	f.mu.Lock()
	is := f.issues[old]
	delete(f.issues, old)
	f.mu.Unlock()
	is.PreviousKeys = append(is.PreviousKeys, old)
	is.Key, is.Team = now, team
	f.put(is)
}

// reportSetter stamps reports, as the supervisor does.
type reportSetter struct{ st *jam.MemStore }

func (s reportSetter) SetReport(actorID string, r jam.TicketReport) error {
	inst, _ := s.st.GetInstance(actorID)
	inst.Report = &r
	return s.st.PutInstance(inst)
}

// unitsServe is jam serve's units of work, wired as serve wires them, over
// in-memory stores and one fake Linear tracker that holds teams ACME and
// OPS on connection lin: the Requisitioners and their tracker adapters, the
// intercom that appends Jam's unit events, and POST /report. Project acme's
// block reads team ACME, and project ops's team OPS. The adapters' loops
// are driven by hand.
type unitsServe struct {
	t        *testing.T
	st       *jam.MemStore
	units    *jam.MemUnitStore
	ic       *jam.Intercom
	lg       *intercom.Log
	set      *requisitionerSet
	adapters *adapterSet
	raiser   *recordingRaiser
	report   http.Handler
	linear   *fakeTracker
	lin      jam.Connection
	acme     ident.ID
	ops      ident.ID
}

func newUnitsServe(t *testing.T) *unitsServe { return newUnitsServeRunning(t, false) }

// newUnitsServeRunning is newUnitsServe, its adapters' loops running when
// live is set, until the test ends.
func newUnitsServeRunning(t *testing.T, live bool) *unitsServe {
	t.Helper()
	s := &unitsServe{t: t, st: jam.NewMemStore(), linear: &fakeTracker{}}
	ctx := t.Context()
	for _, name := range []string{"acme", "ops"} {
		mustCreateProject(t, s.st, name)
		if err := s.st.PutRole(name, jam.Role{Name: "impl", Scope: jam.Scope{Addressing: []string{"user:*", "channel:*"}}}); err != nil {
			t.Fatal(err)
		}
	}
	s.acme, _ = jam.ProjectIDOf(s.st, "acme")
	s.ops, _ = jam.ProjectIDOf(s.st, "ops")
	var err error
	if s.lin, err = s.st.CreateConnection(jam.Connection{Kind: "linear", Name: "lin"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		jam.SetProjectTracker(s.acme, "")
		jam.SetProjectTracker(s.ops, "")
	})

	labels := &unitLabelSet{}
	s.units = jam.NewMemUnitStore(nil, labels.labels())
	s.units.KeepLogs(s.st, nil)
	s.lg = intercom.NewMemLog(nil)
	s.ic = jam.NewIntercom(s.st, nil, s.lg, nil, nil)
	s.ic.SetUnits(s.units)
	s.raiser = &recordingRaiser{st: s.st}
	lookup := newTrackerLookup(s.st, 10*time.Minute)
	open := func(project string, r jam.ProjectRequisitioner) (jam.Connection, tracker.Tracker, error) {
		return s.lin, teamView{fakeTracker: s.linear, team: r.Linear.Team}, nil
	}
	s.set = newRequisitionerSet(s.st, lookup, s.units, raiseAndSetUp{s.raiser, s.ic}, grantAll{}, open, nil)
	s.set.run = func(context.Context, *dispatcher.Units) {}
	s.set.labels = labels
	s.adapters = newAdapterSet(s.units, s.units, &unitsync.MemCursors{}, nil, nil)
	if !live {
		s.adapters.runLoop = func(context.Context, loopRunner) {}
	}
	s.adapters.workLog = unitWorkLog(s.st, s.ic)
	s.set.adapters = s.adapters
	for project, team := range map[ident.ID]string{s.acme: "ACME", s.ops: "OPS"} {
		b := linearBlock("impl", team, 2)
		b.Connection = s.lin.ID
		if err := s.st.SetProjectRequisitioner(string(project), b); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.set.reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { // stops the adapters, after their last resyncs
		s.adapters.reconcile(context.Background(), nil)
		s.adapters.retired.Wait()
	})
	rh := jam.NewReportHandler(s.st, &ticketHolder{lookup: lookup, store: s.st}, reportSetter{s.st}, time.Now, slog.New(slog.DiscardHandler))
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

// adapter is the connection's running tracker adapter.
func (s *unitsServe) adapter() *connAdapter {
	s.t.Helper()
	a := s.adapters.running[s.lin.ID]
	if a == nil || a.engine == nil {
		s.t.Fatal("no tracker adapter runs on lin")
	}
	return a
}

// read has the adapter read the tracker's changes, as a webhook's nudge
// does.
func (s *unitsServe) read() {
	s.t.Helper()
	if err := s.adapter().engine.Import(s.t.Context()); err != nil {
		s.t.Fatal(err)
	}
}

// push has the adapter push its outbox.
func (s *unitsServe) push() { s.adapter().outbox.Pass(s.t.Context()) }

// pass has project's Requisitioner make a pass.
func (s *unitsServe) pass(project ident.ID) {
	s.t.Helper()
	r := s.set.running[string(project)]
	if r == nil || r.disp == nil {
		s.t.Fatalf("no Requisitioner runs for %s", project)
	}
	r.disp.Pass(s.t.Context())
}

// unit is the unit key names on lin.
func (s *unitsServe) unit(key string) jam.UnitState {
	s.t.Helper()
	u, ok := s.units.UnitByRef(string(s.lin.ID), key)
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

// The whole flow of a unit of work through jam serve, with a fake tracker:
// the adapter observes an issue; the Requisitioner dispatches it; the
// session reports; the adapter pushes each of Jam's moves, and Jam's own
// moves coming back move nothing; a person's move in the tracker moves the
// unit; and a move to another team takes the unit, and its work log, to the
// project that reads that team.
func TestServeUnitsFlow(t *testing.T) {
	s := newUnitsServe(t)

	// Observed: the adapter creates the issue's unit in acme, ready.
	s.linear.ready("ACME-1")
	s.read()
	u := s.unit("ACME-1")
	if u.Project != s.acme || u.Status != jam.UnitReady || !u.Dispatch || u.Title != "do ACME-1" {
		t.Fatalf("observed: %+v", u)
	}

	// Dispatched: claimed, raised on the unit, and its claim pushed.
	s.pass(s.ops) // ops reads another team: it claims nothing
	if r := s.raiser.raised(); len(r) != 0 {
		t.Fatalf("ops raised %+v", r)
	}
	s.pass(s.acme)
	r := s.raiser.raised()
	if len(r) != 1 || r[0].Unit != "ACME-1" || r[0].UnitID != u.ID || r[0].Project != string(s.acme) {
		t.Fatalf("raised %+v", r)
	}
	session := r[0].ActorID
	if u = s.unit("ACME-1"); u.Status != jam.UnitInProgress || u.Claim == nil || len(u.Workers) != 1 || u.Log == "" {
		t.Fatalf("dispatched: %+v", u)
	}
	s.push()
	if m := s.linear.moves(); !slices.Equal(m, []string{"ACME-1 in-progress"}) {
		t.Fatalf("moves = %q", m)
	}
	s.read() // Jam's own move coming back
	if u = s.unit("ACME-1"); u.Status != jam.UnitInProgress || len(u.Echoes) != 0 {
		t.Fatalf("the claim's echo: %+v", u)
	}

	// Reported: unit.reported, pushed once; a retry appends and pushes
	// nothing more.
	if err := s.st.AddActor(jam.Actor{ID: session, TokenHash: jam.HashToken("tok"), Grants: []jam.Grant{{Project: "acme", Role: "impl"}}}); err != nil {
		t.Fatal(err)
	}
	report := `{"state":"in-review","summary":"PR is up","pr":"https://github.com/acme/app/pull/9"}`
	for range 2 {
		if code := s.postReport("tok", report); code != http.StatusNoContent {
			t.Fatalf("report = %d", code)
		}
	}
	if u = s.unit("ACME-1"); u.Status != jam.UnitInReview || u.Reported == nil || len(u.PRs) != 1 {
		t.Fatalf("reported: %+v", u)
	}
	s.push()
	s.push()
	if m := s.linear.moves(); !slices.Equal(m, []string{"ACME-1 in-progress", "ACME-1 in-review"}) {
		t.Fatalf("moves after the report = %q", m)
	}
	if entries := s.lg.ChannelBefore(u.Log, 1<<62, 100); len(entries) != 1 || !strings.Contains(entries[0].Body, "PR is up") {
		t.Fatalf("the log's entries = %+v, want the report once", entries)
	}
	s.read()
	if u = s.unit("ACME-1"); u.Status != jam.UnitInReview || len(u.Echoes) != 0 {
		t.Fatalf("the report's echo: %+v", u)
	}

	// Moved by a person: the tracker's status moves the unit.
	s.linear.move("ACME-1", status.RoleNeedsInput)
	s.read()
	if u = s.unit("ACME-1"); u.Status != jam.UnitNeedsInput {
		t.Fatalf("a person's move: %+v", u)
	}
	s.push()
	if m := s.linear.moves(); len(m) != 2 {
		t.Fatalf("a person's move pushed %q", m[2:])
	}

	// Moved to another team: the unit, found by the tracker's id, takes
	// the new key and moves to ops, its log with it, under the new key;
	// its worker stays.
	s.linear.rekey("ACME-1", "OPS-3", "OPS")
	s.read()
	moved, ok := s.units.Unit(u.ID)
	if !ok || moved.Project != s.ops || moved.Ref.Key != "OPS-3" || moved.Log != u.Log {
		t.Fatalf("moved: %+v", moved)
	}
	if w, ok := moved.CurrentWorker(); !ok || string(w.Session) != session {
		t.Fatalf("the worker after the move: %+v", moved.Workers)
	}
	log, _ := s.st.GetChannel(moved.Log)
	if log.ProjectID != s.ops || !strings.HasSuffix(log.Key, "/OPS-3") {
		t.Fatalf("the log after the move: %+v", log)
	}
	if old, ok := s.units.UnitByRef(string(s.lin.ID), "ACME-1"); !ok || old.ID != u.ID {
		t.Fatalf("the old key finds %+v %v, want the unit", old, ok)
	}
	// Each project's status board lists it where it is now.
	for project, want := range map[ident.ID]int{s.acme: 0, s.ops: 1} {
		b, _, err := newUnitBoard(s.st, s.units, string(project))
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := b.ListBoard(t.Context(), time.Time{}); len(got) != want {
			t.Errorf("%s's board = %+v, want %d", project, got, want)
		}
	}
}

// An unfinished session's teardown blocks its unit, and the adapter comments
// and moves the issue once each, from the outbox alone.
func TestServeUnitsBlockPushesOnce(t *testing.T) {
	s := newUnitsServe(t)
	s.linear.ready("ACME-2")
	s.read()
	s.pass(s.acme)
	s.push()
	inst, _ := s.st.GetInstance(s.raiser.raised()[0].ActorID)
	blocker := s.ic.UnitBlocker(nil)
	for range 2 {
		if err := blocker.BlockUnfinished(t.Context(), inst, "the session ended"); err != nil {
			t.Fatal(err)
		}
	}
	s.push()
	want := []string{"ACME-2 in-progress", "ACME-2 comment: Jam marked this issue blocked: the session ended", "ACME-2 blocked"}
	if p := s.linear.pushes(); !slices.Equal(p, want) {
		t.Fatalf("pushes = %q, want %q", p, want)
	}
	if u := s.unit("ACME-2"); u.Status != jam.UnitBlocked {
		t.Fatalf("blocked: %+v", u)
	}
}

// A raise that fails releases the claim, and the adapter comments the error
// on the issue and moves it to needs-input.
func TestServeUnitsRaiseFailure(t *testing.T) {
	s := newUnitsServe(t)
	s.raiser.err = errNoStudio
	s.linear.comments = map[string][]scheduler.Comment{"ACME-3": {{Author: "ann", Body: "context"}}}
	s.linear.ready("ACME-3")
	s.read()
	s.pass(s.acme)
	s.push()
	p := s.linear.pushes()
	if len(p) != 3 || p[0] != "ACME-3 in-progress" || !strings.Contains(p[1], "no studio") || p[2] != "ACME-3 needs-input" {
		t.Fatalf("pushes = %q", p)
	}
	if u := s.unit("ACME-3"); u.Status != jam.UnitNeedsInput || u.Claim != nil {
		t.Fatalf("after the failed raise: %+v", u)
	}
	if r := s.raiser.raised(); len(r) != 1 || !strings.Contains(r[0].Prompt, "context") {
		t.Fatalf("the raise's brief lacks the issue's comments: %+v", r)
	}
}

var errNoStudio = errString("no studio")

type errString string

func (e errString) Error() string { return string(e) }

// A webhook signal on a connection makes its adapter read the tracker's
// changes at once; a unit signal whose event adds outbox rows has the
// outboxes push at once. Both long before their poll.
func TestAdapterSetFollowsSignals(t *testing.T) {
	s := newUnitsServeRunning(t, true)
	bus := signaltest.Bus(t)
	s.adapters.follow(t.Context(), bus)
	waitFor(t, func() bool { return s.linear.snapshotted() }) // the adapter's resync at start

	s.linear.ready("ACME-4")
	bus.Publish(signal.Signal{V: signal.Version, ID: "w1", At: time.Now(), Source: signal.SourceLinear, Connection: "lin", Linear: &signal.Linear{Type: "Issue", Action: "update"}})
	waitFor(t, func() bool { _, ok := s.units.UnitByRef(string(s.lin.ID), "ACME-4"); return ok })

	s.pass(s.acme) // claims ACME-4: a row in the outbox
	u := s.unit("ACME-4")
	bus.Publish(signal.Signal{V: signal.Version, ID: "u1", At: time.Now(), Source: signal.SourceUnit, Unit: &signal.Unit{Unit: string(u.ID), Projects: []string{string(s.acme)}, Kind: string(jam.KindUnitClaimed), Seq: u.Seq}})
	waitFor(t, func() bool { return slices.Equal(s.linear.moves(), []string{"ACME-4 in-progress"}) })
}
