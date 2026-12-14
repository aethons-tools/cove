package jam

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
)

// logsFixture is an sqFixture whose intercom has a unit store that keeps
// its units' work logs (KeepLogs), with ACME-7's unit, which the ticket
// session works on (its UnitID).
type logsFixture struct {
	*sqFixture
	units  *MemUnitStore
	unit   UnitState
	warned *bytes.Buffer
}

func newLogsFixture(t *testing.T, addressing ...string) *logsFixture {
	t.Helper()
	f := &logsFixture{sqFixture: newSqFixture(t, addressing...), warned: &bytes.Buffer{}}
	f.units = NewMemUnitStore(nil, nil)
	f.units.KeepLogs(f.store, slog.New(slog.NewTextHandler(f.warned, nil)))
	var err error
	f.unit, err = f.units.Create(context.Background(), f.project.ID, &UnitRef{Connection: string(f.tracker.ID), Key: "ACME-7", Issue: "iss-7"}, false)
	if err != nil {
		t.Fatal(err)
	}
	f.ic.SetUnits(f.units)
	f.ticket.UnitID, f.ticket.RaisedAt = f.unit.ID, time.Unix(1000, 0)
	if err := f.store.PutInstance(f.ticket); err != nil {
		t.Fatal(err)
	}
	return f
}

// observeKey appends the observation that the unit's issue is keyed key now,
// with a unit.moved to project when it is set: a Linear team move.
func (f *logsFixture) observeKey(key string, project ident.ID) UnitState {
	f.t.Helper()
	now := time.Now()
	obs := NewUnitEvent("linear", now, IssueObservedData{Updated: now, Key: &key})
	obs.ID = ObservedEventID(string(f.tracker.ID), "iss-7", now)
	evs := []UnitEvent{obs}
	if project != "" {
		evs = append(evs, NewUnitEvent("linear", now, UnitMovedData{Project: project, From: f.project.ID}))
	}
	st, err := f.units.Append(context.Background(), f.unit.ID, evs...)
	if err != nil {
		f.t.Fatal(err)
	}
	return st
}

// setUp sets the ticket session up and returns its unit's work log.
func (f *logsFixture) setUp() Channel {
	f.t.Helper()
	if err := f.ic.SetUp(f.ticket); err != nil {
		f.t.Fatal(err)
	}
	u, _ := f.units.Unit(f.unit.ID)
	ch, ok := f.store.GetChannel(u.Log)
	if !ok {
		f.t.Fatal("SetUp recorded no work log on the unit")
	}
	return ch
}

func (f *logsFixture) channel(id ident.ID) Channel {
	f.t.Helper()
	ch, ok := f.store.GetChannel(id)
	if !ok {
		f.t.Fatalf("no channel %s", id)
	}
	return ch
}

// The unit's work log is made on its key and recorded on the unit
// (units.log_channel_id), and the session finds it through the unit.
func TestUnitLogIsRecordedOnTheUnit(t *testing.T) {
	f := newLogsFixture(t)
	log := f.setUp()
	if log.Key != string(f.tracker.ID)+"/ACME-7" || log.Label != "ACME-7" || log.ProjectID != f.project.ID ||
		!slices.Equal(log.Bindings, []Binding{{ConnectionID: f.tracker.ID, Ref: "ACME-7", Mode: BindBoth}}) {
		t.Fatalf("log = %+v", log)
	}
	if ch, ok := f.ic.TicketChannelOf(f.ticket); !ok || ch.ID != log.ID {
		t.Fatalf("TicketChannelOf = %+v %v", ch, ok)
	}
	// A log the unit doesn't record isn't the unit's, whatever its key: once
	// the unit records another, the session finds that one.
	other, err := f.store.CreateChannel(Channel{ProjectID: f.project.ID, Kind: SourceWork, Key: "elsewhere", Label: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.units.SetUnitLog(context.Background(), f.unit.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	if ch, ok := f.ic.TicketChannelOf(f.ticket); !ok || ch.ID != other.ID {
		t.Fatalf("TicketChannelOf = %+v %v, want the recorded log", ch, ok)
	}
	if err := f.units.SetUnitLog(context.Background(), ident.New(ident.WorkUnit), other.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetUnitLog of no unit = %v", err)
	}
}

// A Linear team move while a session runs: the observation that re-keys the
// issue re-keys its log and re-binds it, and a room that held the old key's
// binding holds the new key's. The session's report, its own log (by either
// key), others' work: and worker: targets, and the issue's comments on the
// new key all reach the same log.
func TestUnitLogFollowsKeyChange(t *testing.T) {
	f := newLogsFixture(t, "ticket:*", "user:*")
	log := f.setUp()
	conn := f.tracker.ID
	if err := f.store.SetChannelBindings(f.room.ID, []Binding{{ConnectionID: conn, Ref: "ACME-7", Mode: BindEgress}}); err != nil {
		t.Fatal(err)
	}

	f.observeKey("OPS-3", "")

	log = f.channel(log.ID)
	if log.Key != string(conn)+"/OPS-3" || log.Label != "OPS-3" ||
		!slices.Equal(log.Bindings, []Binding{{ConnectionID: conn, Ref: "OPS-3", Mode: BindBoth}}) {
		t.Fatalf("log after the move = %+v", log)
	}
	if room := f.channel(f.room.ID); !slices.Equal(room.Bindings, []Binding{{ConnectionID: conn, Ref: "OPS-3", Mode: BindEgress}}) {
		t.Fatalf("room bindings = %+v", room.Bindings)
	}
	if ch, ok := f.store.ChannelByBinding(conn, "OPS-3"); !ok || ch.ID != log.ID {
		t.Fatalf("the new key's comments go to %+v %v", ch, ok)
	}
	if _, ok := f.store.ChannelByKey(f.project.ID, SourceWork, string(conn)+"/ACME-7"); ok {
		t.Fatal("a log is still keyed by the old key")
	}

	// The session still names its ticket by its old key.
	if f.ticket.Unit != "ACME-7" {
		t.Fatal("fixture: the session's ticket key changed")
	}
	if err := f.ic.SetUp(f.ticket); err != nil { // as at serve start
		t.Fatal(err)
	}
	if got := f.store.ListChannels(f.project.ID, SourceWork); len(got) != 1 || got[0].ID != log.ID {
		t.Fatalf("work logs = %+v, want only the unit's", got)
	}
	for _, addr := range []string{"", "work:ACME-7", "work:OPS-3", "ticket:OPS-3", "work:" + string(f.unit.ID)} {
		if pl := f.mustPlan(f.ticket, addr); pl.Channel.ID != log.ID {
			t.Errorf("the session's %q = %s, want its log", addr, pl.Channel.ID)
		}
	}
	for _, addr := range []string{"work:ACME-7", "work:OPS-3"} {
		if pl := f.mustPlan(f.personal, addr); pl.Channel.ID != log.ID {
			t.Errorf("another session's %q = %s, want the unit's log", addr, pl.Channel.ID)
		}
	}
	if pl := f.mustPlan(f.personal, "worker:OPS-3"); !slices.Contains(pl.Audience, ident.ID(f.ticket.ActorID)) {
		t.Errorf("worker:OPS-3 doesn't reach the worker: %+v", pl)
	}
	if pl, err := f.ic.PlanWorkerDM(f.alice.ID, "OPS-3"); err != nil || !slices.Contains(pl.Audience, ident.ID(f.ticket.ActorID)) {
		t.Errorf("alice's worker:OPS-3 = %+v, %v", pl, err)
	}

	h := NewReportHandler(f.store, &fakeReporter{}, &fakeReportSetter{}, func() time.Time { return f.now }, testLogger())
	h.SetIntercom(f.ic)
	if rec := reportVia(h, f.sqFixture, `{"state":"in-progress","summary":"on it"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("report: %d %s", rec.Code, rec.Body)
	}
	evs := reports(f.units, f.unit.ID, 0)
	if len(evs) != 1 {
		t.Fatalf("unit.reported = %+v", evs)
	}
	if got := f.log.ChannelBefore(log.ID, 0, 10); len(got) != 1 || got[0].ID != ReportEntryID(f.unit.ID, evs[0].ID) {
		t.Fatalf("the report's entry isn't in the log: %+v", got)
	}
	if err := f.ic.Reported(f.ticket, TicketReport{State: ReportInProgress, At: f.now}); err != nil {
		t.Fatal(err)
	}
	if wu, ok := f.store.WorkUnit(log.ID); !ok || wu.State != ReportInProgress {
		t.Fatalf("work unit record = %+v %v", wu, ok)
	}

	// Its end takes it out of the same log.
	if err := f.ic.Ended(f.ticket); err != nil {
		t.Fatal(err)
	}
	if ch := f.channel(log.ID); ch.Worker != "" || isMember(f.store, ch.ID, ident.ID(f.ticket.ActorID)) {
		t.Fatalf("log after the end = %+v", ch)
	}
	if f.warned.Len() > 0 {
		t.Fatalf("warned: %s", f.warned)
	}
}

// A handover between projects: unit.moved moves the log's channel to the
// unit's new project, with its members, history, and worker; the team
// move's new key re-keys it in the same append.
func TestUnitLogMovesWithItsUnit(t *testing.T) {
	f := newLogsFixture(t)
	log := f.setUp()
	f.must(f.store.JoinChannel(log.ID, f.alice.ID, 11))
	if _, err := f.ic.Notify(f.ticket, "", "hello"); err != nil {
		t.Fatal(err)
	}
	f.must(f.store.CreateProject("ops"))
	ops, _ := f.store.GetProject("ops")

	st := f.observeKey("OPS-3", ops.ID)

	if st.Project != ops.ID {
		t.Fatalf("unit's project = %s", st.Project)
	}
	moved := f.channel(log.ID)
	key := string(f.tracker.ID) + "/OPS-3"
	if moved.ProjectID != ops.ID || moved.Key != key || moved.Worker != ident.ID(f.ticket.ActorID) {
		t.Fatalf("log after the handover = %+v", moved)
	}
	if ch, ok := f.store.ChannelByKey(ops.ID, SourceWork, key); !ok || ch.ID != log.ID {
		t.Fatal("the log isn't reached through its new project")
	}
	if got := f.store.ListChannels(f.project.ID, SourceWork); len(got) != 0 {
		t.Fatalf("acme still lists %+v", got)
	}
	for _, p := range []ident.ID{f.alice.ID, ident.ID(f.ticket.ActorID)} {
		if !isMember(f.store, log.ID, p) {
			t.Errorf("%s is no longer a member", p)
		}
	}
	if got := f.log.ChannelBefore(log.ID, 0, 10); len(got) != 1 || got[0].Body != "hello" {
		t.Fatalf("history = %+v", got)
	}
	// Other sessions find the log by its unit's keys in its new project
	// only.
	for _, key := range []string{"ACME-7", "OPS-3"} {
		if ch, ok := f.ic.logByKey(ops.ID, f.tracker.ID, key); !ok || ch.ID != log.ID {
			t.Fatalf("logByKey(ops, %s) = %+v %v", key, ch, ok)
		}
		if ch, ok := f.ic.logByKey(f.project.ID, f.tracker.ID, key); ok {
			t.Fatalf("logByKey(acme, %s) = %s, want none: the log is on ops", key, ch.ID)
		}
	}
	// The session, still on acme with its old key, works in the same log.
	if ch, ok := f.ic.TicketChannelOf(f.ticket); !ok || ch.ID != log.ID {
		t.Fatalf("TicketChannelOf = %+v %v", ch, ok)
	}

	// A move alone doesn't change the log's key.
	back := NewUnitEvent("linear", time.Now(), UnitMovedData{Project: f.project.ID, From: ops.ID})
	if _, err := f.units.Append(context.Background(), f.unit.ID, back); err != nil {
		t.Fatal(err)
	}
	if ch := f.channel(log.ID); ch.ProjectID != f.project.ID || ch.Key != key {
		t.Fatalf("log after moving back = %+v", ch)
	}
}

// A binding conflict: another live channel already holds the new key's
// binding. The append succeeds, the unit keeps its log, keyed by the new
// key while that is free, the log keeps the old key's binding, and a
// warning names both channels.
func TestUnitLogBindingConflict(t *testing.T) {
	f := newLogsFixture(t)
	log := f.setUp()
	conn := f.tracker.ID
	holder, err := f.store.CreateChannel(Channel{ProjectID: f.project.ID, Kind: SourceWork, Key: "stray", Label: "stray",
		Bindings: []Binding{{ConnectionID: conn, Ref: "OPS-3", Mode: BindBoth}}})
	if err != nil {
		t.Fatal(err)
	}

	st := f.observeKey("OPS-3", "")

	if st.Ref.Key != "OPS-3" || st.Log != log.ID {
		t.Fatalf("unit = %+v", st)
	}
	got := f.channel(log.ID)
	oldBinding := []Binding{{ConnectionID: conn, Ref: "ACME-7", Mode: BindBoth}}
	if got.Key != string(conn)+"/OPS-3" || !slices.Equal(got.Bindings, oldBinding) {
		t.Fatalf("log = %+v, want keyed by OPS-3 and bound to ACME-7", got)
	}
	if ch, _ := f.store.ChannelByBinding(conn, "OPS-3"); ch.ID != holder.ID {
		t.Fatalf("the new key's binding moved to %s", ch.ID)
	}
	w := f.warned.String()
	if !strings.Contains(w, "level=WARN") || !strings.Contains(w, string(log.ID)) || !strings.Contains(w, string(holder.ID)) {
		t.Fatalf("warning = %q, want one naming both channels", w)
	}
	if ch, ok := f.ic.TicketChannelOf(f.ticket); !ok || ch.ID != log.ID {
		t.Fatalf("the session lost its log: %+v %v", ch, ok)
	}

	// When the new key is a live log's key too, the log keeps its old key.
	f.warned.Reset()
	if err := f.store.RenameChannel(holder.ID, string(conn)+"/OPS-4", "OPS-4"); err != nil {
		t.Fatal(err)
	}
	if err := f.store.SetChannelBindings(holder.ID, []Binding{{ConnectionID: conn, Ref: "OPS-4", Mode: BindBoth}}); err != nil {
		t.Fatal(err)
	}
	f.observeKey("OPS-4", "")
	if got := f.channel(log.ID); got.Key != string(conn)+"/OPS-3" || !slices.Equal(got.Bindings, oldBinding) {
		t.Fatalf("log = %+v, want its old key", got)
	}
	if w := f.warned.String(); strings.Count(w, "level=WARN") != 2 {
		t.Fatalf("warnings = %q, want the key's and the binding's", w)
	}
}

// A room that holds the new key's ingress binding keeps posting to it while
// After a binding conflict, a clean re-key binds the log to the new key
// alone: the key it kept from the conflict goes, so its posts reach the
// issue once and a comment never comes back onto it.
func TestUnitLogConflictThenACleanReKey(t *testing.T) {
	f := newLogsFixture(t)
	log := f.setUp()
	conn := f.tracker.ID
	if _, err := f.store.CreateChannel(Channel{ProjectID: f.project.ID, Kind: SourceWork, Key: "stray", Label: "stray",
		Bindings: []Binding{{ConnectionID: conn, Ref: "OPS-3", Mode: BindBoth}}}); err != nil {
		t.Fatal(err)
	}
	f.observeKey("OPS-3", "")
	f.observeKey("OPS-4", "")

	got := f.channel(log.ID)
	if got.Key != string(conn)+"/OPS-4" || !slices.Equal(got.Bindings, []Binding{{ConnectionID: conn, Ref: "OPS-4", Mode: BindBoth}}) {
		t.Fatalf("log = %+v, want keyed by and bound to OPS-4 alone", got)
	}
	if ch, ok := f.store.ChannelByBinding(conn, "ACME-7"); ok {
		t.Fatalf("ACME-7's binding is still %s's", ch.ID)
	}
}

// A log made from the unit as it was before a re-key and a move (a set-up
// that raced them) is brought in step with the unit as it is recorded: it
// takes the unit's key, its binding and its project, and a later re-key
// binds it to one key.
func TestUnitLogMadeFromAStaleUnit(t *testing.T) {
	f := newLogsFixture(t)
	conn := f.tracker.ID
	f.must(f.store.CreateProject("ops"))
	ops, _ := f.store.GetProject("ops")
	stale := f.unit
	f.observeKey("OPS-3", ops.ID)

	log, ok, err := f.ic.unitTicketChannel(f.ticket, stale, true)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	got := f.channel(log.ID)
	if got.ProjectID != ops.ID || got.Key != string(conn)+"/OPS-3" ||
		!slices.Equal(got.Bindings, []Binding{{ConnectionID: conn, Ref: "OPS-3", Mode: BindBoth}}) {
		t.Fatalf("log = %+v, want it on ops, keyed by and bound to OPS-3", got)
	}
	f.observeKey("OPS-4", "")
	if got := f.channel(log.ID); !slices.Equal(got.Bindings, []Binding{{ConnectionID: conn, Ref: "OPS-4", Mode: BindBoth}}) {
		t.Fatalf("log after a re-key = %+v, want bound to OPS-4 alone", got)
	}
}

// A move into a project that has a live work log with the log's key leaves
// the log where it is, with a warning naming both.
func TestUnitLogMoveCollision(t *testing.T) {
	f := newLogsFixture(t)
	log := f.setUp()
	f.must(f.store.CreateProject("ops"))
	ops, _ := f.store.GetProject("ops")
	other, err := f.store.CreateChannel(Channel{ProjectID: ops.ID, Kind: SourceWork, Key: log.Key, Label: log.Label})
	if err != nil {
		t.Fatal(err)
	}

	moved := NewUnitEvent("linear", time.Now(), UnitMovedData{Project: ops.ID, From: f.project.ID})
	st, err := f.units.Append(context.Background(), f.unit.ID, moved)
	if err != nil {
		t.Fatal(err)
	}
	if st.Project != ops.ID {
		t.Fatalf("unit's project = %s", st.Project)
	}
	if got := f.channel(log.ID); got.ProjectID != f.project.ID {
		t.Fatalf("log moved to %s onto %s's key", got.ProjectID, other.ID)
	}
	if w := f.warned.String(); !strings.Contains(w, string(log.ID)) || !strings.Contains(w, string(other.ID)) {
		t.Fatalf("warning = %q, want one naming both logs", w)
	}
}

// the re-keyed log gets its replies, as when a log is made.
func TestUnitLogTakesTheNewKeyFromARoom(t *testing.T) {
	f := newLogsFixture(t)
	log := f.setUp()
	conn := f.tracker.ID
	if err := f.store.SetChannelBindings(f.room.ID, []Binding{{ConnectionID: conn, Ref: "OPS-3", Mode: BindBoth}}); err != nil {
		t.Fatal(err)
	}
	f.observeKey("OPS-3", "")
	if ch, _ := f.store.ChannelByBinding(conn, "OPS-3"); ch.ID != log.ID {
		t.Fatalf("the new key's replies go to %s, want the log", ch.ID)
	}
	if room := f.channel(f.room.ID); !slices.Equal(room.Bindings, []Binding{{ConnectionID: conn, Ref: "OPS-3", Mode: BindEgress}}) {
		t.Fatalf("room bindings = %+v", room.Bindings)
	}
}

// Without KeepLogs a store changes no channel; without units the intercom
// finds a log by its key, as before units.
func TestUnitLogsOff(t *testing.T) {
	f := newICFixture(t)
	units := NewMemUnitStore(nil, nil)
	u, err := units.Create(context.Background(), f.project.ID, &UnitRef{Connection: string(f.tracker.ID), Key: "ACME-7"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.ic.SetUp(f.ticket); err != nil {
		t.Fatal(err)
	}
	log := f.workLog()
	if err := units.SetUnitLog(context.Background(), u.ID, log.ID); err != nil {
		t.Fatal(err)
	}
	key := "OPS-3"
	obs := NewUnitEvent("linear", time.Now(), IssueObservedData{Updated: time.Now(), Key: &key})
	if _, err := units.Append(context.Background(), u.ID, obs); err != nil {
		t.Fatal(err)
	}
	if ch := f.workLog(); ch.ID != log.ID || ch.Bindings[0].Ref != "ACME-7" {
		t.Fatalf("log = %+v, want it unchanged", ch)
	}
}
