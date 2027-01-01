package jam

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
)

var unitT0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

// minute is unitT0 plus n minutes: an issue's updated time.
func minute(n int) time.Time { return unitT0.Add(time.Duration(n) * time.Minute) }

const testUnit ident.ID = "wrk_test"

var aet42 = UnitRef{Connection: "linear", Key: "AET-42", Issue: "uuid-42", URL: "https://linear.app/acme/issue/AET-42"}

// project projects a unit created with aet42 in project prj_a, then evs, as
// a store would number them.
func project(evs ...UnitEvent) UnitState {
	return ProjectUnit(numbered(append([]UnitEvent{created()}, evs...)), nil)
}

func numbered(evs []UnitEvent) []UnitEvent {
	out := slices.Clone(evs)
	for i := range out {
		out[i].Unit, out[i].Seq = testUnit, int64(i+1)
		if out[i].At.IsZero() {
			out[i].At = unitT0
		}
	}
	return out
}

func created() UnitEvent {
	r := aet42
	return UnitEvent{ID: "c", Kind: KindUnitCreated, Source: UnitSourceJam, Data: UnitCreatedData{Project: "prj_a", Ref: &r}}
}

func jamEv(d any) UnitEvent { return NewUnitEvent(UnitSourceJam, time.Time{}, d) }

// observed is an issue.observed at updated minute n, carrying status st
// ("" = the status didn't change).
func observed(n int, st UnitStatus) UnitEvent {
	d := IssueObservedData{Updated: minute(n)}
	if st != "" {
		d.Status = &st
	}
	return NewUnitEvent("linear", minute(n), d)
}

func claimed(session ident.ID) UnitEvent {
	return jamEv(UnitClaimedData{Session: session, Role: "coder"})
}
func pushed(row int64, st UnitStatus) UnitEvent { return jamEv(PushStartedData{Push: row, Status: st}) }
func reported(state string) UnitEvent {
	return jamEv(UnitReportedData{State: state, Session: "ses_a"})
}
func raiseFailed() UnitEvent {
	return jamEv(RaiseFailedData{Session: "ses_a", Role: "coder", Error: "no capacity"})
}

func echoStatuses(s UnitState) []UnitStatus {
	var out []UnitStatus
	for _, e := range s.Echoes {
		out = append(out, e.Status)
	}
	return out
}

// Each rule of work-unit-stream.md#the-state that moves a unit's status,
// echoes, gone flag or claim, including the scenarios from the request's
// review (cove PR #970).
func TestProjectUnitStatusRules(t *testing.T) {
	cases := []struct {
		name   string
		evs    []UnitEvent
		status UnitStatus
		echoes []UnitStatus
		gone   GoneReason
		claim  ident.ID
	}{
		{name: "a new unit is in the backlog", status: UnitBacklog},
		{name: "an observed status sets it", evs: []UnitEvent{observed(1, UnitReady)}, status: UnitReady},
		{name: "a claim moves it in progress", evs: []UnitEvent{observed(1, UnitReady), claimed("ses_a")}, status: UnitInProgress, claim: "ses_a"},
		{name: "a started move is an echo", evs: []UnitEvent{claimed("ses_a"), pushed(1, UnitInProgress)},
			status: UnitInProgress, echoes: []UnitStatus{UnitInProgress}, claim: "ses_a"},
		{name: "a comment's push is no echo", evs: []UnitEvent{pushed(1, "")}, status: UnitBacklog},
		{name: "Jam's own move coming back uses its echo and sets nothing",
			evs:    []UnitEvent{observed(1, UnitReady), claimed("ses_a"), pushed(1, UnitInProgress), observed(2, UnitInProgress)},
			status: UnitInProgress, claim: "ses_a"},
		{name: "a person's move sets the status and clears the echoes",
			evs:    []UnitEvent{claimed("ses_a"), pushed(1, UnitInProgress), reported(ReportInReview), pushed(2, UnitInReview), observed(2, UnitDone)},
			status: UnitDone, claim: "ses_a"},
		{name: "an observation without a status keeps Jam's move",
			evs:    []UnitEvent{observed(1, UnitReady), claimed("ses_a"), observed(2, "")},
			status: UnitInProgress, claim: "ses_a"},
		// Scenario A: a fast raise failure; the claim's in-progress comes back
		// after todo, and is matched, so todo stands.
		{name: "a raise failure isn't undone by the claim's echo",
			evs:    []UnitEvent{observed(1, UnitReady), claimed("ses_a"), pushed(1, UnitInProgress), raiseFailed(), observed(2, UnitInProgress)},
			status: UnitTodo, echoes: nil},
		// The first review's stale read: the raise failure's comment bumps the
		// issue, and a read that finds its status unchanged carries none.
		{name: "a stale read after a raise failure doesn't undo it",
			evs:    []UnitEvent{observed(1, UnitReady), claimed("ses_a"), pushed(1, UnitInProgress), observed(2, UnitInProgress), raiseFailed(), observed(3, "")},
			status: UnitTodo},
		// Scenario B: a person moves the issue Done and back to In Review, the
		// status Jam pushed; that echo was used up, so it is a move.
		{name: "a person's move back to a status Jam pushed is a move",
			evs: []UnitEvent{reported(ReportInReview), pushed(1, UnitInReview), observed(1, UnitInReview),
				observed(2, UnitDone), observed(3, UnitInReview)},
			status: UnitInReview},
		// After an outage, in-progress lands while in-review's push has
		// started and done's hasn't: each read drops only its echo and older.
		{name: "echoes are matched oldest first",
			evs: []UnitEvent{claimed("ses_a"), pushed(1, UnitInProgress), reported(ReportInReview), pushed(2, UnitInReview), reported(ReportDone),
				observed(1, UnitInProgress)},
			status: UnitDone, echoes: []UnitStatus{UnitInReview}, claim: "ses_a"},
		{name: "the later echo is still Jam's own",
			evs: []UnitEvent{claimed("ses_a"), pushed(1, UnitInProgress), reported(ReportInReview), pushed(2, UnitInReview), reported(ReportDone),
				observed(1, UnitInProgress), observed(2, UnitInReview)},
			status: UnitDone, claim: "ses_a"},
		// Pushes drain before import after a rate limit: [in-progress,
		// todo, in-progress] and a read of in-progress match the newest.
		{name: "a status twice in the echoes matches the newest",
			evs: []UnitEvent{claimed("ses_a"), pushed(1, UnitInProgress), raiseFailed(), pushed(2, UnitTodo), claimed("ses_b"), pushed(3, UnitInProgress),
				observed(1, UnitInProgress)},
			status: UnitInProgress, claim: "ses_b"},
		{name: "so a person's later move to an older echo's status is a move",
			evs: []UnitEvent{claimed("ses_a"), pushed(1, UnitInProgress), raiseFailed(), pushed(2, UnitTodo), claimed("ses_b"), pushed(3, UnitInProgress),
				observed(1, UnitInProgress), observed(2, UnitTodo)},
			status: UnitTodo, claim: "ses_b"},
		{name: "a failed push drops its echo",
			evs:    []UnitEvent{claimed("ses_a"), pushed(1, UnitInProgress), reported(ReportDone), pushed(2, UnitDone), jamEv(PushFailedData{Push: 1, Error: "bad state"})},
			status: UnitDone, echoes: []UnitStatus{UnitDone}, claim: "ses_a"},
		{name: "so a person's move to a failed push's status is a move",
			evs: []UnitEvent{claimed("ses_a"), pushed(1, UnitInProgress), reported(ReportDone), pushed(2, UnitDone), jamEv(PushFailedData{Push: 1, Error: "bad state"}),
				observed(1, UnitInProgress)},
			status: UnitInProgress, claim: "ses_a"},
		{name: "an out-of-date observation sets nothing",
			evs:    []UnitEvent{observed(5, UnitReady), claimed("ses_a"), raiseFailed(), observed(3, UnitInProgress)},
			status: UnitTodo},
		{name: "an observation as new as the last isn't out of date",
			evs:    []UnitEvent{observed(5, UnitReady), observed(5, UnitInReview)},
			status: UnitInReview},
		{name: "a backfilled observation, with no updated, doesn't make the first read out of date",
			evs:    []UnitEvent{reported(ReportBlocked), NewUnitEvent("linear", time.Time{}, IssueObservedData{Title: ptrTo("Fix it")}), observed(1, UnitReady)},
			status: UnitReady},
		{name: "gone keeps the status", evs: []UnitEvent{reported(ReportInReview), jamEv(IssueGoneData{Reason: GoneOutOfScope})},
			status: UnitInReview, gone: GoneOutOfScope},
		{name: "back clears gone and keeps the status",
			evs:    []UnitEvent{reported(ReportInReview), jamEv(IssueGoneData{Reason: GoneUnreadable}), jamEv(IssueBackData{})},
			status: UnitInReview},
		{name: "gone again after back",
			evs:    []UnitEvent{jamEv(IssueGoneData{Reason: GoneOutOfScope}), jamEv(IssueBackData{}), jamEv(IssueGoneData{Reason: GoneDeleted})},
			status: UnitBacklog, gone: GoneDeleted},
		{name: "a claim released when its session ends keeps the status",
			evs:    []UnitEvent{observed(1, UnitReady), claimed("ses_a"), jamEv(ClaimReleasedData{Session: "ses_a", Reason: ReleaseEnded})},
			status: UnitInProgress},
		{name: "a lost claim is released",
			evs:    []UnitEvent{claimed("ses_a"), jamEv(ClaimReleasedData{Session: "ses_a", Reason: ReleaseLost})},
			status: UnitInProgress},
		{name: "another session's release leaves the claim",
			evs:    []UnitEvent{claimed("ses_b"), jamEv(ClaimReleasedData{Session: "ses_a", Reason: ReleaseLost})},
			status: UnitInProgress, claim: "ses_b"},
		{name: "a person moves a released unit back to ready",
			evs:    []UnitEvent{claimed("ses_a"), pushed(1, UnitInProgress), observed(1, UnitInProgress), jamEv(ClaimReleasedData{Session: "ses_a", Reason: ReleaseLost}), observed(2, UnitReady)},
			status: UnitReady},
		{name: "a raise failure clears the claim and returns it to todo", evs: []UnitEvent{claimed("ses_a"), raiseFailed()}, status: UnitTodo},
		{name: "a second raise failure returns it to todo", evs: []UnitEvent{claimed("ses_a"), raiseFailed(), claimed("ses_b"), raiseFailed()}, status: UnitTodo},
		{name: "the third raise failure moves it to needs-input",
			evs:    []UnitEvent{claimed("ses_a"), raiseFailed(), claimed("ses_b"), raiseFailed(), claimed("ses_c"), raiseFailed()},
			status: UnitNeedsInput},
		{name: "a failure after the third stays needs-input",
			evs:    []UnitEvent{claimed("ses_a"), raiseFailed(), claimed("ses_b"), raiseFailed(), claimed("ses_c"), raiseFailed(), claimed("ses_d"), raiseFailed()},
			status: UnitNeedsInput},
		{name: "a worker's start restarts the count",
			evs: []UnitEvent{claimed("ses_a"), raiseFailed(), claimed("ses_b"), raiseFailed(), claimed("ses_c"), jamEv(WorkerStartedData{Session: "ses_c"}),
				jamEv(WorkerStoppedData{Session: "ses_c", Reason: ReleaseEnded}), claimed("ses_d"), raiseFailed()},
			status: UnitTodo},
		{name: "a report sets the status", evs: []UnitEvent{claimed("ses_a"), reported(ReportInReview)}, status: UnitInReview, claim: "ses_a"},
		{name: "an unfinished session's end blocks the unit", evs: []UnitEvent{jamEv(UnitBlockedData{Session: "ses_a", Reason: "ended unfinished"})}, status: UnitBlocked},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := project(c.evs...)
			if s.Status != c.status {
				t.Errorf("status = %q, want %q", s.Status, c.status)
			}
			if got := echoStatuses(s); !slices.Equal(got, c.echoes) {
				t.Errorf("echoes = %v, want %v", got, c.echoes)
			}
			if s.Gone != c.gone {
				t.Errorf("gone = %q, want %q", s.Gone, c.gone)
			}
			var claim ident.ID
			if s.Claim != nil {
				claim = s.Claim.Session
			}
			if claim != c.claim {
				t.Errorf("claim = %q, want %q", claim, c.claim)
			}
			if s.Seq != int64(len(c.evs)+1) {
				t.Errorf("seq = %d, want %d", s.Seq, len(c.evs)+1)
			}
		})
	}
}

// An observation sets the fields it carries, in the state and in observed,
// and leaves the others; a key, an issue id or a URL updates the ref.
func TestProjectUnitObservation(t *testing.T) {
	first := IssueObservedData{
		Updated: minute(1), Title: ptrTo("Fix the login"), Body: ptrTo("It fails."), State: ptrTo("Todo"), Status: ptrTo(UnitReady),
		Priority: ptrTo(2), Labels: ptrTo([]string{"bug", "class:go", "dispatch:yes"}), Blockers: ptrTo([]ident.ID{"wrk_b"}),
		Held: ptrTo(true), Created: ptrTo(minute(0)), Parent: ptrTo[ident.ID]("wrk_p"),
	}
	second := IssueObservedData{Updated: minute(2), Key: ptrTo("BLD-3"), Issue: ptrTo("uuid-42b"), URL: ptrTo("https://linear.app/acme/issue/BLD-3"), Held: ptrTo(false), DoneAt: ptrTo(minute(2))}
	want := UnitState{
		ID: testUnit, Project: "prj_a", Ref: &UnitRef{Connection: "linear", Key: "BLD-3", Issue: "uuid-42b", URL: "https://linear.app/acme/issue/BLD-3"},
		Title: "Fix the login", Body: "It fails.", URL: "https://linear.app/acme/issue/BLD-3", State: "Todo", Status: UnitReady, Priority: 2,
		Labels: []string{"bug", "class:go", "dispatch:yes"}, Dispatch: true, Class: "go", Blockers: []ident.ID{"wrk_b"}, Parent: "wrk_p",
		Observed: UnitObserved{
			Updated: minute(2), Key: "BLD-3", Issue: "uuid-42b", Title: "Fix the login", Body: "It fails.", URL: "https://linear.app/acme/issue/BLD-3", Parent: "wrk_p",
			State: "Todo", Status: UnitReady, Priority: 2, Labels: []string{"bug", "class:go", "dispatch:yes"}, Blockers: []ident.ID{"wrk_b"},
			Created: minute(0), DoneAt: minute(2),
		},
		Created: minute(0), Updated: minute(2), DoneAt: minute(2), Seq: 3,
	}
	s := ProjectUnit(numbered([]UnitEvent{created(), NewUnitEvent("linear", minute(1), first), NewUnitEvent("linear", minute(2), second)}),
		func(ident.ID) LabelPrefixes { return LabelPrefixes{Class: "class:"} })
	if !reflect.DeepEqual(s, want) {
		t.Fatalf("state =\n%+v\nwant\n%+v", s, want)
	}

	// A parent removed is observed as none; an observation without parent
	// keeps it.
	cleared := ApplyUnitEvent(s, numbered([]UnitEvent{NewUnitEvent("linear", minute(3), IssueObservedData{Updated: minute(3), Parent: ptrTo[ident.ID]("")})})[0], nil)
	if cleared.Parent != "" || cleared.Observed.Parent != "" {
		t.Errorf("parent cleared = %q (observed %q), want none", cleared.Parent, cleared.Observed.Parent)
	}
	if kept := ApplyUnitEvent(s, numbered([]UnitEvent{observed(3, "")})[0], nil); kept.Parent != "wrk_p" {
		t.Errorf("parent = %q after an observation without one, want wrk_p kept", kept.Parent)
	}
}

// dispatch and class follow the labels and the project's prefixes; a move
// takes the new project's prefixes and makes a reference unit the
// project's own.
func TestProjectUnitDispatchAndClass(t *testing.T) {
	labels := func(p ident.ID) LabelPrefixes {
		switch p {
		case "prj_b":
			return LabelPrefixes{Dispatch: "go:", Class: "kind:"}
		case "prj_c":
			return LabelPrefixes{}
		}
		return LabelPrefixes{Class: "class:"}
	}
	obs := NewUnitEvent("linear", minute(1), IssueObservedData{Updated: minute(1), Labels: ptrTo([]string{"kind:web", "class:go", "class:js", "go:now"})})
	ref := aet42
	ref.Key = "OPS-3"
	cases := []struct {
		name      string
		evs       []UnitEvent
		dispatch  bool
		class     string
		project   ident.ID
		reference bool
	}{
		{name: "the default dispatch prefix", evs: []UnitEvent{created(), obs}, class: "go", project: "prj_a"},
		{name: "the default class prefix", evs: []UnitEvent{{ID: "c", Kind: KindUnitCreated, Data: UnitCreatedData{Project: "prj_c"}},
			NewUnitEvent("linear", minute(1), IssueObservedData{Updated: minute(1), Labels: ptrTo([]string{"bug", "class:go"})})},
			class: "go", project: "prj_c"},
		{name: "a dispatch label", evs: []UnitEvent{created(), NewUnitEvent("linear", minute(1), IssueObservedData{Updated: minute(1), Labels: ptrTo([]string{"dispatch:x"})})},
			dispatch: true, project: "prj_a"},
		{name: "a label removed", evs: []UnitEvent{created(), obs, NewUnitEvent("linear", minute(2), IssueObservedData{Updated: minute(2), Labels: ptrTo([]string{})})},
			project: "prj_a"},
		{name: "a moved unit takes the new project's prefixes",
			evs:      []UnitEvent{created(), obs, NewUnitEvent("linear", minute(2), UnitMovedData{Project: "prj_b", From: "prj_a"})},
			dispatch: true, class: "web", project: "prj_b"},
		{name: "a reference unit moved into a project is its own",
			evs: []UnitEvent{{ID: "c", Kind: KindUnitCreated, Data: UnitCreatedData{Ref: &ref, Reference: true}}, obs,
				NewUnitEvent("linear", minute(2), UnitMovedData{Project: "prj_b"})},
			dispatch: true, class: "web", project: "prj_b"},
		{name: "a reference unit", evs: []UnitEvent{{ID: "c", Kind: KindUnitCreated, Data: UnitCreatedData{Ref: &ref, Reference: true}}, obs},
			class: "go", reference: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := ProjectUnit(numbered(c.evs), labels)
			if s.Dispatch != c.dispatch || s.Class != c.class || s.Project != c.project || s.Reference != c.reference {
				t.Fatalf("dispatch, class, project, reference = %v, %q, %q, %v; want %v, %q, %q, %v",
					s.Dispatch, s.Class, s.Project, s.Reference, c.dispatch, c.class, c.project, c.reference)
			}
		})
	}
}

// Workers: a start stops the current worker, the current one starting again
// is a no-op, and a stop stops only that session.
func TestProjectUnitWorkers(t *testing.T) {
	start := func(n int, s ident.ID, label string) UnitEvent {
		return NewUnitEvent(UnitSourceJam, minute(n), WorkerStartedData{Session: s, Label: label})
	}
	stop := func(n int, s ident.ID) UnitEvent {
		return NewUnitEvent(UnitSourceJam, minute(n), WorkerStoppedData{Session: s, Reason: ReleaseEnded})
	}
	s := project(start(1, "ses_a", "ant"), start(2, "ses_b", "bee"), start(3, "ses_b", "bee"), stop(4, "ses_a"))
	want := []UnitWorker{
		{Session: "ses_a", Label: "ant", Started: minute(1), Stopped: true, StoppedAt: minute(2)},
		{Session: "ses_b", Label: "bee", Started: minute(2)},
	}
	if !reflect.DeepEqual(s.Workers, want) {
		t.Fatalf("workers = %+v\nwant %+v", s.Workers, want)
	}
	if w, ok := s.CurrentWorker(); !ok || w.Session != "ses_b" {
		t.Fatalf("current worker = %+v, %v", w, ok)
	}
	s = ApplyUnitEvent(s, stop(5, "ses_b"), nil)
	if _, ok := s.CurrentWorker(); ok || !s.Workers[1].StoppedAt.Equal(minute(5)) {
		t.Fatalf("after its stop: %+v", s.Workers)
	}
}

// A report records its state and when, and its PR once; the PR watcher's
// observations set a PR's fields, and add one it hasn't seen.
func TestProjectUnitReportsAndPRs(t *testing.T) {
	const pr = "https://github.com/acme/app/pull/12"
	s := project(
		NewUnitEvent(UnitSourceJam, minute(1), UnitReportedData{State: ReportInReview, PR: pr, Session: "ses_a"}),
		NewUnitEvent(UnitSourceJam, minute(2), UnitReportedData{State: ReportInReview, PR: pr, Session: "ses_a"}),
		NewUnitEvent("github", minute(3), PRObservedData{URL: pr, Title: "Fix it", State: PRMerged, MergeCommit: "c0ffee"}),
		NewUnitEvent("github", minute(4), PRReviewedData{URL: pr, Review: "approved"}),
		NewUnitEvent("github", minute(5), PRObservedData{URL: "https://github.com/acme/app/pull/13", Number: 13, Title: "Follow-up", State: PROpen}),
	)
	want := []UnitPR{
		{URL: pr, Number: 12, Title: "Fix it", State: PRMerged, MergeCommit: "c0ffee", ReportedAt: minute(1)},
		{URL: "https://github.com/acme/app/pull/13", Number: 13, Title: "Follow-up", State: PROpen, ReportedAt: minute(5)},
	}
	if !reflect.DeepEqual(s.PRs, want) {
		t.Fatalf("PRs = %+v\nwant %+v", s.PRs, want)
	}
	if s.Reported == nil || s.Reported.State != ReportInReview || !s.Reported.At.Equal(minute(2)) {
		t.Fatalf("reported = %+v", s.Reported)
	}
}

// Projecting the same events again gives the same state, and applying an
// event never changes the state it was given.
func TestProjectUnitIsPure(t *testing.T) {
	evs := numbered([]UnitEvent{created(), observed(1, UnitReady), claimed("ses_a"), pushed(1, UnitInProgress), pushed(2, UnitInReview),
		NewUnitEvent(UnitSourceJam, minute(2), WorkerStartedData{Session: "ses_a"}), observed(2, UnitInProgress)})
	a, b := ProjectUnit(evs, nil), ProjectUnit(evs, nil)
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("two projections differ:\n%+v\n%+v", a, b)
	}
	before := ProjectUnit(evs[:6], nil)
	kept := before.Clone()
	ApplyUnitEvent(before, evs[6], nil)
	ApplyUnitEvent(before, NewUnitEvent(UnitSourceJam, minute(3), WorkerStoppedData{Session: "ses_a"}), nil)
	if !reflect.DeepEqual(before, kept) {
		t.Fatalf("ApplyUnitEvent changed its argument:\n%+v\nwas\n%+v", before, kept)
	}
}

// A blocker is satisfied only when done; one gone as deleted or
// unreadable never is, and one gone out of scope is judged by its status.
func TestBlockerSatisfied(t *testing.T) {
	cases := []struct {
		status UnitStatus
		gone   GoneReason
		want   bool
	}{
		{UnitDone, "", true},
		{UnitInReview, "", false},
		{UnitCanceled, "", false},
		{UnitDone, GoneDeleted, false},
		{UnitDone, GoneUnreadable, false},
		{UnitDone, GoneOutOfScope, true},
		{UnitReady, GoneOutOfScope, false},
		{UnitUnmapped, "", false},
	}
	for _, c := range cases {
		if got := BlockerSatisfied(UnitState{Status: c.status, Gone: c.gone}); got != c.want {
			t.Errorf("BlockerSatisfied(%s, gone %q) = %v, want %v", c.status, c.gone, got, c.want)
		}
	}
}

// The kinds with ids of their own get them from NewUnitEvent.
func TestNewUnitEventIDs(t *testing.T) {
	cases := []struct {
		d    any
		kind UnitEventKind
		id   string
	}{
		{UnitClaimedData{Session: "ses_a"}, KindUnitClaimed, "claim:ses_a"},
		{ClaimReleasedData{Session: "ses_a"}, KindClaimReleased, "release:ses_a"},
		{WorkerStartedData{Session: "ses_a"}, KindWorkerStarted, "start:ses_a"},
		{WorkerStoppedData{Session: "ses_a"}, KindWorkerStopped, "stop:ses_a"},
		{WorkerStartedData{Session: "ses_a", Stint: 1}, KindWorkerStarted, "start:ses_a"},
		{WorkerStartedData{Session: "ses_a", Stint: 3}, KindWorkerStarted, "start:ses_a#3"},
		{WorkerStoppedData{Session: "ses_a", Stint: 3}, KindWorkerStopped, "stop:ses_a#3"},
		{UnitBlockedData{Session: "ses_a"}, KindUnitBlocked, "block:ses_a"},
		{PushStartedData{Push: 7}, KindPushStarted, "push:7"},
		{PushFailedData{Push: 7}, KindPushFailed, "push-failed:7"},
		{UnitReportedData{State: ReportDone}, KindUnitReported, ""},
		{IssueGoneData{Reason: GoneDeleted}, KindIssueGone, ""},
		{IssueBackData{}, KindIssueBack, ""},
		{UnitMovedData{Project: "prj_b"}, KindUnitMoved, ""},
		{RaiseFailedData{}, KindRaiseFailed, ""},
	}
	for _, c := range cases {
		if ev := NewUnitEvent(UnitSourceJam, unitT0, c.d); ev.Kind != c.kind || ev.ID != c.id {
			t.Errorf("NewUnitEvent(%T) = %s %q, want %s %q", c.d, ev.Kind, ev.ID, c.kind, c.id)
		}
	}
	if got := ObservedEventID("linear", "uuid-42", time.Date(2026, 12, 1, 9, 0, 0, 5, time.FixedZone("x", 3600))); got != "linear:uuid-42:2026-12-01T08:00:00.000000005Z" {
		t.Errorf("ObservedEventID = %q", got)
	}
}

// An event's JSON decodes its data as its kind's type, for every kind.
func TestUnitEventJSONRoundTrip(t *testing.T) {
	r := aet42
	datas := []any{
		UnitCreatedData{Project: "prj_a", Ref: &r},
		IssueObservedData{Updated: minute(1), Key: ptrTo("AET-43"), Status: ptrTo(UnitReady), Labels: ptrTo([]string{}), Blockers: ptrTo([]ident.ID{"wrk_b"}), Held: ptrTo(false)},
		IssueGoneData{Reason: GoneOutOfScope}, IssueBackData{}, UnitMovedData{Project: "prj_b", From: "prj_a"},
		UnitClaimedData{Session: "ses_a", Role: "coder"}, ClaimReleasedData{Session: "ses_a", Reason: ReleaseLost},
		RaiseFailedData{Session: "ses_a", Role: "coder", Error: "boom"}, WorkerStartedData{Session: "ses_a", Label: "ant"},
		WorkerStoppedData{Session: "ses_a", Reason: ReleaseEnded}, UnitReportedData{State: ReportDone, Summary: "ok", PR: "https://x/pull/1", Session: "ses_a"},
		UnitBlockedData{Session: "ses_a", Reason: "ended"}, PRObservedData{URL: "u", Number: 1, Title: "t", State: PROpen},
		PRReviewedData{URL: "u", Review: "r", Outcome: "approved", Link: "l"},
		CIChangedData{URL: "u", SHA: "s", Result: CIFailing, Failed: []string{"gate"}, Link: "l"}, PushStartedData{Push: 3, Status: UnitDone}, PushFailedData{Push: 3, Error: "e"},
		UnitCutoverData{Key: "AET-42", Status: UnitTodo, Lane: LaneAttended, Owner: "user:ann", Labels: []string{"bug"}},
		UnitEditedData{Title: ptrTo("t"), Parent: ptrTo[ident.ID](""), Blockers: ptrTo([]ident.ID{"wrk_b"}), Priority: ptrTo(0), Labels: ptrTo([]string{}), Owner: ptrTo(""), Lane: ptrTo(LaneAutonomous)},
		StatusMovedData{Status: UnitDone, From: UnitInReview, Note: "shipped"},
	}
	if len(datas) != len(unitDataDecoders) {
		t.Fatalf("%d kinds tested, %d known", len(datas), len(unitDataDecoders))
	}
	for _, d := range datas {
		ev := NewUnitEvent("linear", minute(1), d)
		ev.Unit, ev.Seq, ev.ID, ev.Actor, ev.Recorded = testUnit, 4, "e4", "alice", minute(2)
		b, err := json.Marshal(ev)
		if err != nil {
			t.Fatal(err)
		}
		var got UnitEvent
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatalf("%s: %v", b, err)
		}
		if !reflect.DeepEqual(got, ev) {
			t.Errorf("round trip of %s:\n got %+v\nwant %+v", ev.Kind, got, ev)
		}
	}
	var ev UnitEvent
	if err := json.Unmarshal([]byte(`{"kind":"unit.renamed","data":{}}`), &ev); err == nil {
		t.Error("an unknown kind decoded")
	}
}

func TestUnitFilterMatch(t *testing.T) {
	s := UnitState{Project: "prj_a", Ref: &UnitRef{Connection: "linear", Key: "AET-1"}, Status: UnitReady, Dispatch: true, Updated: minute(5)}
	cases := []struct {
		name string
		f    UnitFilter
		want bool
	}{
		{"everything", UnitFilter{}, true},
		{"its project", UnitFilter{Project: "prj_a"}, true},
		{"another project", UnitFilter{Project: "prj_b"}, false},
		{"its connection", UnitFilter{Connection: "linear"}, true},
		{"another connection", UnitFilter{Connection: "github"}, false},
		{"its status", UnitFilter{Statuses: []UnitStatus{UnitDone, UnitReady}}, true},
		{"other statuses", UnitFilter{Statuses: []UnitStatus{UnitDone}}, false},
		{"dispatch", UnitFilter{Dispatch: ptrTo(true)}, true},
		{"not dispatch", UnitFilter{Dispatch: ptrTo(false)}, false},
		{"not reference", UnitFilter{Reference: ptrTo(false)}, true},
		{"reference", UnitFilter{Reference: ptrTo(true)}, false},
		{"not gone", UnitFilter{Gone: ptrTo(false)}, true},
		{"gone", UnitFilter{Gone: ptrTo(true)}, false},
		{"updated since before", UnitFilter{UpdatedSince: minute(5)}, true},
		{"updated since after", UnitFilter{UpdatedSince: minute(6)}, false},
	}
	for _, c := range cases {
		if got := c.f.Match(s); got != c.want {
			t.Errorf("%s: Match = %v, want %v", c.name, got, c.want)
		}
	}
	if (UnitFilter{Connection: "linear"}).Match(UnitState{}) {
		t.Error("a native unit matched a connection")
	}
}

func TestPRNumber(t *testing.T) {
	for url, want := range map[string]int{
		"https://github.com/acme/app/pull/42":              42,
		"https://github.com/acme/app/pull/42/files":        42,
		"https://gitlab.com/acme/app/-/merge_requests/7":   7,
		"https://example.com/acme/app/pull/x":              0,
		"https://github.com/acme/app/issues/3":             0,
		"https://github.com/acme/app/pull/42#discussion_r": 42,
	} {
		if got := PRNumber(url); got != want {
			t.Errorf("PRNumber(%q) = %d, want %d", url, got, want)
		}
	}
}

func TestUnitStateKey(t *testing.T) {
	for _, tc := range []struct {
		name string
		u    UnitState
		want string
	}{
		{"key", UnitState{ID: "wrk_1", Ref: &UnitRef{Key: "COV-1", Issue: "uuid-1"}}, "COV-1"},
		{"native", UnitState{ID: "wrk_1"}, "wrk_1"},
	} {
		if got := tc.u.Key(); got != tc.want {
			t.Errorf("%s: Key = %q, want %q", tc.name, got, tc.want)
		}
	}
}
