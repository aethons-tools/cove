package jam

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
)

// failingUnits is a MemUnitStore whose appends fail while err is set.
type failingUnits struct {
	*MemUnitStore
	err error
}

func (u *failingUnits) Append(ctx context.Context, unit ident.ID, evs ...UnitEvent) (UnitState, error) {
	if u.err != nil {
		return UnitState{}, u.err
	}
	return u.MemUnitStore.Append(ctx, unit, evs...)
}

// withUnits gives f's intercom a unit store holding ACME-7's unit, and
// returns the store and the unit.
func (f *icFixture) withUnits() (*failingUnits, UnitState) {
	f.t.Helper()
	units := &failingUnits{MemUnitStore: NewMemUnitStore(nil, nil)}
	u, err := units.CreateRef(context.Background(), f.project.ID, &UnitRef{Connection: string(f.tracker.ID), Key: "ACME-7"}, false)
	if err != nil {
		f.t.Fatal(err)
	}
	// The ticket session works on it, by its id.
	f.ticket.UnitID = u.ID
	if err := f.store.PutInstance(f.ticket); err != nil {
		f.t.Fatal(err)
	}
	f.ic.SetUnits(units)
	return units, u
}

// kinds is the kinds of unit's events after seq, with their ids.
func kinds(units UnitStore, unit ident.ID, after int64) []string {
	var out []string
	for _, ev := range units.Events(unit, after, 0) {
		out = append(out, string(ev.Kind)+" "+ev.ID)
	}
	return out
}

// reports is unit's unit.reported events after seq (a report's post also
// makes its session the worker: worker.started).
func reports(units UnitStore, unit ident.ID, after int64) []UnitEvent {
	var out []UnitEvent
	for _, ev := range units.Events(unit, after, 0) {
		if ev.Kind == KindUnitReported {
			out = append(out, ev)
		}
	}
	return out
}

func eqStrings(a, b []string) bool {
	return strings.Join(a, "|") == strings.Join(b, "|")
}

// A worker swap appends worker.started (once per stint), and a session's
// end appends worker.stopped and, for the claim's holder, claim.released.
func TestIntercomAppendsWorkerEvents(t *testing.T) {
	f := newICFixture(t)
	units, u := f.withUnits()
	f.ticket.UnitID, f.ticket.RaisedAt = u.ID, time.Unix(1000, 0)
	a := ident.ID(f.ticket.ActorID)
	if _, err := units.Append(context.Background(), u.ID, NewUnitEvent(UnitSourceJam, time.Now(), UnitClaimedData{Session: a, Role: "impl"})); err != nil {
		t.Fatal(err)
	}
	if err := f.ic.SetUp(f.ticket); err != nil {
		t.Fatal(err)
	}
	if err := f.ic.SetUp(f.ticket); err != nil { // again: a no-op
		t.Fatal(err)
	}
	next := f.ticket
	next.ActorID, next.Name, next.RaisedAt = string(ident.New(ident.Session)), "bee", time.Unix(2000, 0)
	if err := f.store.PutInstance(next); err != nil {
		t.Fatal(err)
	}
	if err := f.ic.SetUp(next); err != nil {
		t.Fatal(err)
	}
	// The first session ends: it's no longer the worker, but holds the claim.
	if err := f.ic.Ended(f.ticket); err != nil {
		t.Fatal(err)
	}
	if err := f.ic.Ended(next); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"unit.claimed claim:" + string(a),
		"worker.started start:" + string(a),
		"worker.started start:" + next.ActorID,
		"claim.released release:" + string(a),
		"worker.stopped stop:" + next.ActorID,
	}
	if got := kinds(units, u.ID, 1); !eqStrings(got, want) {
		t.Fatalf("events = %q\nwant %q", got, want)
	}
	st, _ := units.Unit(u.ID)
	if st.Claim != nil || len(st.Workers) != 2 || !st.Workers[1].Stopped || st.Workers[1].Label != "bee" {
		t.Fatalf("state = %+v", st)
	}
	if evs := units.Events(u.ID, 4, 1); len(evs) != 1 || evs[0].Data != (ClaimReleasedData{Session: a, Reason: ReleaseEnded}) {
		t.Fatalf("claim.released = %+v", evs)
	}
}

// A session that takes its unit back after another worker ended starts a new
// stint, with its own worker.started, so the stream and the work log agree
// on the worker (A → B → A); its end stops that stint.
func TestIntercomWorkerStintPerTakeover(t *testing.T) {
	f := newICFixture(t)
	units, u := f.withUnits()
	f.ticket.RaisedAt = time.Unix(1000, 0)
	a := ident.ID(f.ticket.ActorID)
	b := f.ticket
	b.ActorID, b.Name, b.RaisedAt = string(ident.New(ident.Session)), "bee", time.Unix(2000, 0)
	if err := f.store.PutInstance(b); err != nil {
		t.Fatal(err)
	}
	for _, step := range []func() error{
		func() error { return f.ic.SetUp(f.ticket) },
		func() error { return f.ic.SetUp(b) },
		func() error { return f.ic.Ended(b) },
		func() error { return f.ic.SetUp(f.ticket) }, // A posts again: it takes the unit back
		func() error { return f.ic.SetUp(f.ticket) }, // again: a no-op
	} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	ch, ok, err := f.ic.ticketChannel(f.ticket, false)
	if err != nil || !ok || ch.Worker != a {
		t.Fatalf("work log = %+v, %v, %v; want worker %s", ch, ok, err, a)
	}
	st, _ := units.Unit(u.ID)
	if w, ok := st.CurrentWorker(); !ok || w.Session != a || len(st.Workers) != 3 {
		t.Fatalf("stream's workers = %+v", st.Workers)
	}
	if err := f.ic.Ended(f.ticket); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"worker.started start:" + string(a),
		"worker.started start:" + b.ActorID,
		"worker.stopped stop:" + b.ActorID,
		"worker.started start:" + string(a) + "#2",
		"worker.stopped stop:" + string(a) + "#2",
	}
	if got := kinds(units, u.ID, 1); !eqStrings(got, want) {
		t.Fatalf("events = %q\nwant %q", got, want)
	}
	if st, _ = units.Unit(u.ID); len(st.Workers) != 3 || !st.Workers[2].Stopped {
		t.Fatalf("after A's end: %+v", st.Workers)
	}
}

// A failed append never fails the swap or the end; no unit store, or a
// session with no unit, appends nothing.
func TestIntercomWorkerAppendFailureIsNonFatal(t *testing.T) {
	f := newICFixture(t)
	units, u := f.withUnits()
	units.err = errors.New("db down")
	if err := f.ic.SetUp(f.ticket); err != nil {
		t.Fatal(err)
	}
	if err := f.ic.Ended(f.ticket); err != nil {
		t.Fatal(err)
	}
	units.err = nil
	if err := f.ic.Ended(f.personal); err != nil {
		t.Fatal(err)
	}
	if got := kinds(units, u.ID, 1); len(got) != 0 {
		t.Fatalf("events = %q", got)
	}
	f.ic.SetUnits(nil)
	if err := f.ic.SetUp(f.ticket); err != nil {
		t.Fatal(err)
	}
}

// reportVia POSTs body to /report as f's ticket session.
func reportVia(h *ReportHandler, f *sqFixture, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/report", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer tok-"+f.ticket.ActorID)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// A report appends unit.reported and posts its entry under an id that names
// the event; a retry appends and posts nothing; the same report after
// another change of state is a new report.
func TestReportAppendsUnitReported(t *testing.T) {
	f := newSqFixture(t)
	units, u := f.withUnits()
	h := NewReportHandler(f.store, &fakeReporter{}, &fakeReportSetter{}, func() time.Time { return f.now }, testLogger())
	h.SetIntercom(f.ic)
	const body = `{"state":"in-review","summary":"PR is up","pr":"https://github.com/o/r/pull/7"}`
	if rec := reportVia(h, f, body); rec.Code != http.StatusNoContent {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	evs := reports(units, u.ID, 1)
	want := UnitReportedData{State: ReportInReview, Summary: "PR is up", PR: "https://github.com/o/r/pull/7", Session: ident.ID(f.ticket.ActorID)}
	if len(evs) != 1 || evs[0].Data != want || evs[0].Actor != f.ticket.ActorID {
		t.Fatalf("events = %+v", evs)
	}
	first := evs[0]
	entries := func() []string {
		var out []string
		for _, m := range f.log.ChannelBefore(f.workLog().ID, 0, 10) {
			out = append(out, m.ID)
		}
		return out
	}
	if got := entries(); !eqStrings(got, []string{ReportEntryID(u.ID, first.ID)}) {
		t.Fatalf("entries = %q", got)
	}
	st, _ := units.Unit(u.ID)
	if st.Status != UnitInReview || len(st.PRs) != 1 || st.PRs[0].Number != 7 {
		t.Fatalf("state = %+v", st)
	}

	// A retry: nothing appended, nothing posted again.
	if rec := reportVia(h, f, body); rec.Code != http.StatusNoContent {
		t.Fatalf("retry: %d %s", rec.Code, rec.Body)
	}
	if got := reports(units, u.ID, first.Seq); len(got) != 0 {
		t.Fatalf("retry appended %+v", got)
	}
	if got := entries(); len(got) != 1 {
		t.Fatalf("retry posted: %q", got)
	}

	// A change of state in between (here an issue moved by a person, then the
	// same report again): a new report.
	moved := UnitNeedsInput
	obs := NewUnitEvent("linear", f.now, IssueObservedData{Updated: f.now, Status: &moved})
	obs.ID = "obs-1"
	if _, err := units.Append(context.Background(), u.ID, obs); err != nil {
		t.Fatal(err)
	}
	if rec := reportVia(h, f, body); rec.Code != http.StatusNoContent {
		t.Fatalf("repeat: %d %s", rec.Code, rec.Body)
	}
	evs = reports(units, u.ID, first.Seq)
	if len(evs) != 1 || evs[0].Kind != KindUnitReported || evs[0].ID == first.ID {
		t.Fatalf("repeat appended %+v", evs)
	}
	if got := entries(); !eqStrings(got, []string{ReportEntryID(u.ID, first.ID), ReportEntryID(u.ID, evs[0].ID)}) {
		t.Fatalf("entries = %q", got)
	}
}

// The status-setting event a retry compares with ignores events that set no
// status, and Jam's own move coming back, but not another session's report.
func TestReportRetryComparesTheLastStatusChange(t *testing.T) {
	f := newSqFixture(t)
	units, u := f.withUnits()
	h := NewReportHandler(f.store, &fakeReporter{}, &fakeReportSetter{}, func() time.Time { return f.now }, testLogger())
	h.SetIntercom(f.ic)
	const body = `{"state":"in-progress","summary":"on it"}`
	if rec := reportVia(h, f, body); rec.Code != http.StatusNoContent {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	seq := reports(units, u.ID, 0)[0].Seq
	// Jam pushes in-progress, and it comes back; a PR is observed.
	inProgress := UnitInProgress
	obs := NewUnitEvent("linear", f.now, IssueObservedData{Updated: f.now, Status: &inProgress})
	obs.ID = "obs-1"
	if _, err := units.Append(context.Background(), u.ID,
		NewUnitEvent(UnitSourceJam, f.now, PushStartedData{Push: 1, Status: UnitInProgress}),
		obs,
		NewUnitEvent("github", f.now, PRObservedData{URL: "https://github.com/o/r/pull/9", State: PROpen}),
	); err != nil {
		t.Fatal(err)
	}
	if rec := reportVia(h, f, body); rec.Code != http.StatusNoContent {
		t.Fatalf("retry: %d %s", rec.Code, rec.Body)
	}
	if got := reports(units, u.ID, seq); len(got) != 0 {
		t.Fatalf("retry appended %+v", got)
	}
	// Another session's same report is its own.
	other := UnitReportedData{State: ReportInProgress, Summary: "on it", Session: "ses_other"}
	if _, err := units.Append(context.Background(), u.ID, NewUnitEvent(UnitSourceJam, f.now, other)); err != nil {
		t.Fatal(err)
	}
	if rec := reportVia(h, f, body); rec.Code != http.StatusNoContent {
		t.Fatalf("after other: %d %s", rec.Code, rec.Body)
	}
	if got := reports(units, u.ID, seq); len(got) != 2 || got[0].Data != other {
		t.Fatalf("after other appended %+v", got)
	}
}

// An out-of-date issue.observed between a report and its retry sets no status,
// so the retry still matches the report: nothing appended, nothing posted.
func TestReportRetryIgnoresAnOutOfDateObservation(t *testing.T) {
	f := newSqFixture(t)
	units, u := f.withUnits()
	ctx := context.Background()
	// The issue was last seen updated now.
	seen := NewUnitEvent("linear", f.now, IssueObservedData{Updated: f.now})
	seen.ID = "obs-0"
	if _, err := units.Append(ctx, u.ID, seen); err != nil {
		t.Fatal(err)
	}
	h := NewReportHandler(f.store, &fakeReporter{}, &fakeReportSetter{}, func() time.Time { return f.now }, testLogger())
	h.SetIntercom(f.ic)
	const body = `{"state":"in-progress","summary":"on it"}`
	if rec := reportVia(h, f, body); rec.Code != http.StatusNoContent {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	first := reports(units, u.ID, 0)
	if len(first) != 1 {
		t.Fatalf("reports = %+v", first)
	}
	// An observation older than the last one arrives late.
	moved := UnitNeedsInput
	stale := NewUnitEvent("linear", f.now, IssueObservedData{Updated: f.now.Add(-time.Hour), Status: &moved})
	stale.ID = "obs-stale"
	if _, err := units.Append(ctx, u.ID, stale); err != nil {
		t.Fatal(err)
	}
	if st, _ := units.Unit(u.ID); st.Status != UnitInProgress {
		t.Fatalf("the stale observation set the status: %+v", st)
	}
	posted := len(f.log.ChannelBefore(f.workLog().ID, 0, 10))
	if rec := reportVia(h, f, body); rec.Code != http.StatusNoContent {
		t.Fatalf("retry: %d %s", rec.Code, rec.Body)
	}
	if got := reports(units, u.ID, first[0].Seq); len(got) != 0 {
		t.Fatalf("retry after a stale observation appended %+v", got)
	}
	if got := len(f.log.ChannelBefore(f.workLog().ID, 0, 10)); got != posted {
		t.Fatalf("retry after a stale observation posted: %d entries, want %d", got, posted)
	}
}

// A failed append fails the report (502, retry), before its entry is posted.
func TestReportUnitAppendFailureIs502(t *testing.T) {
	f := newSqFixture(t)
	units, _ := f.withUnits()
	units.err = errors.New("db down")
	set := &fakeReportSetter{}
	h := NewReportHandler(f.store, &fakeReporter{}, set, func() time.Time { return f.now }, testLogger())
	h.SetIntercom(f.ic)
	if rec := reportVia(h, f, `{"state":"in-progress","summary":"on it"}`); rec.Code != http.StatusBadGateway {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if _, ok := f.store.ChannelByKey(f.project.ID, SourceWork, string(f.tracker.ID)+"/ACME-7"); ok && len(f.log.ChannelBefore(f.workLog().ID, 0, 10)) != 0 || len(set.set) != 0 {
		t.Fatal("a failed append posted or stamped the report")
	}
}

type fakeBlocker struct {
	got []string
	err error
}

func (b *fakeBlocker) BlockUnfinished(_ context.Context, inst Instance, reason string) error {
	b.got = append(b.got, inst.ActorID+": "+reason)
	return b.err
}

// An unfinished session's block appends unit.blocked, then moves the ticket;
// a failed append still moves it. A finished session's appends nothing.
func TestUnitBlockerAppendsUnitBlocked(t *testing.T) {
	f := newICFixture(t)
	units, u := f.withUnits()
	next := &fakeBlocker{}
	b := f.ic.UnitBlocker(next)
	ctx := context.Background()
	if err := b.BlockUnfinished(ctx, f.ticket, "idle timeout"); err != nil {
		t.Fatal(err)
	}
	evs := units.Events(u.ID, 1, 0)
	if len(evs) != 1 || evs[0].ID != "block:"+f.ticket.ActorID || evs[0].Data != (UnitBlockedData{Session: ident.ID(f.ticket.ActorID), Reason: "idle timeout"}) {
		t.Fatalf("events = %+v", evs)
	}
	if st, _ := units.Unit(u.ID); st.Status != UnitBlocked || st.Reported == nil || st.Reported.State != ReportBlocked {
		t.Fatalf("state = %+v", st)
	}
	done := f.ticket
	done.ActorID, done.Report = string(ident.New(ident.Session)), &TicketReport{State: ReportDone}
	if err := b.BlockUnfinished(ctx, done, "end"); err != nil {
		t.Fatal(err)
	}
	units.err = errors.New("db down")
	other := f.ticket
	other.ActorID = string(ident.New(ident.Session))
	if err := b.BlockUnfinished(ctx, other, "end"); err != nil {
		t.Fatalf("with a tracker move, a failed append is only logged: %v", err)
	}
	if len(next.got) != 2 || len(units.Events(u.ID, 2, 0)) != 0 {
		t.Fatalf("moved %q", next.got)
	}
	// With nothing to move the ticket, the failed append is the answer.
	if err := f.ic.UnitBlocker(nil).BlockUnfinished(ctx, other, "end"); err == nil {
		t.Fatal("want the append's error")
	}
}

// A member's or a session's move, and a cutover, set the status: a report
// before one isn't the last status change a retry compares with.
func TestSetsStatusMovesAndCutover(t *testing.T) {
	for _, d := range []any{StatusMovedData{Status: UnitInReview, From: UnitTodo}, UnitCutoverData{Key: "APP-1", Status: UnitTodo}} {
		if !setsStatus(UnitState{}, NewUnitEvent(UnitSourceJam, time.Time{}, d)) {
			t.Errorf("%T sets no status", d)
		}
	}
}
