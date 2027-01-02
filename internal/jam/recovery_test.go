package jam

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"
)

// raiseWorker raises a ticket session the way the Requisitioner does.
func raiseWorker(t *testing.T, sup *Supervisor) Instance {
	t.Helper()
	inst, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest", Unit: "AET-1", UnitID: "wrk_01jaet1", Prompt: "do AET-1", Mission: "AET-1", UnitTitle: "Fix AET"})
	if err != nil {
		t.Fatal(err)
	}
	if inst.UnitTitle != "Fix AET" || inst.UnitID != "wrk_01jaet1" {
		t.Fatalf("UnitTitle, UnitID = %q, %q, want the raise spec's", inst.UnitTitle, inst.UnitID)
	}
	return inst
}

// A studio found dead (lease expired, probe dead) is not ended: the session
// goes recovering, its studio torn down but its instance, identity slot,
// channels and ticket untouched.
func TestReconcileLostSessionRecovers(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessDead}
	sup, store, clk := supTestKit(t, f)
	tb, fr := &fakeTicketBlocker{}, &fakeReleaser{}
	sup.SetTicketBlocker(tb)
	sup.SetReleaser(fr)
	raiseWorker(t, sup)
	*clk = clk.Add(2 * time.Minute)
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, ok := store.GetInstance("w1")
	if !ok || got.Phase != PhaseRecovering || got.Recovery == nil || got.Recovery.Reason != "lost" || !got.Recovery.Next.Equal(clk.Add(RecoveryBackoffInitial)) {
		t.Fatalf("instance = %+v, %v; want recovering", got, ok)
	}
	if len(f.tornDown) != 1 || len(f.purged) != 0 || len(tb.calls) != 0 || len(fr.calls) != 0 {
		t.Fatalf("tornDown=%v purged=%v blocked=%v released=%v", f.tornDown, f.purged, tb.calls, fr.calls)
	}
	if len(store.ListActors()) != 0 {
		t.Fatal("the dead studio's identity must be revoked")
	}
}

// An agent that exits without end (Done) recovers the same way; one that
// asked to end is ended.
func TestReportDoneWithoutEndRecovers(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, f)
	raiseWorker(t, sup)
	if err := sup.Report(context.Background(), "w1", ActivityDone); err != nil {
		t.Fatal(err)
	}
	if got, ok := store.GetInstance("w1"); !ok || got.Phase != PhaseRecovering || got.Recovery.Reason != "agent exited" {
		t.Fatalf("instance = %+v, %v; want recovering", got, ok)
	}

	g := &fakeLauncher{liveness: LivenessAlive}
	sup2, store2, _ := supTestKit(t, g)
	raiseWorker(t, sup2)
	if err := sup2.SetEndRequested("w1", "done"); err != nil {
		t.Fatal(err)
	}
	if err := sup2.Report(context.Background(), "w1", ActivityDone); err != nil {
		t.Fatal(err)
	}
	if _, ok := store2.GetInstance("w1"); ok {
		t.Fatal("a session that asked to end is ended, not recovered")
	}
}

// Once due, a recovering session is re-raised under the same id, onto its
// prompt and kind, keeping its inbox cursor, focus and report.
func TestRecoveringSessionReraised(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessDead}
	sup, store, clk := supTestKit(t, f)
	raiseWorker(t, sup)
	sup.patchInstance("w1", func(i *Instance) {
		i.CommitSeq, i.CommitCursor, i.Focus = 42, "m42", "fixing tests"
		i.Report = &TicketReport{State: ReportInReview, PR: "https://x/pr/1"}
	})
	*clk = clk.Add(2 * time.Minute)
	if err := sup.Reconcile(context.Background()); err != nil { // → recovering
		t.Fatal(err)
	}
	f.liveness = LivenessAlive
	*clk = clk.Add(RecoveryBackoffInitial)
	if err := sup.Reconcile(context.Background()); err != nil { // → re-raised
		t.Fatal(err)
	}
	got, ok := store.GetInstance("w1")
	if !ok || got.Phase != PhaseLive || got.Recovery != nil || !got.Recoverable {
		t.Fatalf("instance = %+v, %v; want live again", got, ok)
	}
	if f.gotSpec.ActorID != "w1" || f.gotSpec.Prompt != "do AET-1" || f.gotSpec.Unit != "AET-1" || f.gotSpec.UnitID != "wrk_01jaet1" || f.gotSpec.Mission != "AET-1" || f.gotSpec.UnitTitle != "Fix AET" {
		t.Fatalf("re-raise spec = %+v", f.gotSpec)
	}
	if got.CommitSeq != 42 || got.CommitCursor != "m42" || got.Focus != "fixing tests" || got.Report == nil || got.Report.State != ReportInReview {
		t.Fatalf("kept state = %+v", got)
	}
	if len(f.raised) != 2 {
		t.Fatalf("raises = %v", f.raised)
	}
}

// raiseBot raises the standing session w1, as the standing
// reconciler's ensure does.
func raiseBot(t *testing.T, sup *Supervisor) Instance {
	t.Helper()
	inst, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Project: "default", Role: "guest", Name: "bot", SessionKind: SessionKindStanding, Prompt: "P"})
	if err != nil {
		t.Fatal(err)
	}
	return inst
}

// A restarted standing session is raised again with its record: its inbox
// cursor, focus, report, alarms and escalation category. An alarm that came
// due while it was down fires once after the raise.
func TestRestartedStandingSessionKeepsRecord(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessAlive}
	sup, store, clk := supTestKit(t, f)
	raiseBot(t, sup)
	due := Alarm{Name: "check", Schedule: clk.Add(time.Minute).Format(time.RFC3339), Note: "look", NextAt: clk.Add(time.Minute)}
	gated := Alarm{Name: "pr", Schedule: "*/5 * * * *", Gate: "true", Note: "pr", NextAt: clk.Add(5 * time.Minute)}
	sup.patchInstance("w1", func(i *Instance) {
		i.CommitSeq, i.CommitCursor, i.Focus = 42, "m42", "fixing tests"
		i.Report = &TicketReport{State: ReportInReview, PR: "https://x/pr/1"}
		i.Alarms = []Alarm{due, gated}
		i.EscalationCategory = "infra"
	})
	if err := sup.Restart(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.GetInstance("w1"); ok {
		t.Fatal("a standing restart tears the studio down for the reconciler to re-raise")
	}
	*clk = clk.Add(2 * time.Minute) // the one-shot comes due while it is down
	raiseBot(t, sup)
	got, _ := store.GetInstance("w1")
	if got.CommitSeq != 42 || got.CommitCursor != "m42" || got.Focus != "fixing tests" || got.Report == nil || got.Report.State != ReportInReview || got.EscalationCategory != "infra" {
		t.Fatalf("kept record = %+v", got)
	}
	if !reflect.DeepEqual(got.Alarms, []Alarm{due, gated}) {
		t.Fatalf("alarms = %+v, want %+v", got.Alarms, []Alarm{due, gated})
	}
	sup.patchInstance("w1", func(i *Instance) { i.Activity = ActivityWaiting })
	for range 2 {
		if _, err := sup.FireAlarms("w1", *clk); err != nil {
			t.Fatal(err)
		}
	}
	got, _ = store.GetInstance("w1")
	if a := got.Alarms[0]; !a.FiredAt.Equal(*clk) || !a.NextAt.IsZero() {
		t.Fatalf("due alarm = %+v, want fired once at %v", a, *clk)
	}
	// The next restart keeps the record as it is then.
	sup.patchInstance("w1", func(i *Instance) { i.Focus = "reviewing" })
	if err := sup.Teardown(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	raiseBot(t, sup)
	if got, _ := store.GetInstance("w1"); got.Focus != "reviewing" || got.CommitSeq != 42 {
		t.Fatalf("second restart record = %+v", got)
	}
}

// A standing session whose record was forgotten (the standing reconciler's
// reset or dismissal) is raised with an empty one; so is a ticket session
// raised under a torn-down id.
func TestForgottenStandingRecordStartsEmpty(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, f)
	raiseBot(t, sup)
	sup.patchInstance("w1", func(i *Instance) {
		i.CommitSeq, i.CommitCursor, i.Focus, i.EscalationCategory = 42, "m42", "fixing tests", "infra"
		i.Report = &TicketReport{State: ReportInReview}
		i.Alarms = []Alarm{{Name: "check", Schedule: "*/5 * * * *", NextAt: sup.now()}}
	})
	if err := sup.Teardown(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	sup.ForgetRecord("w1")
	empty := func() {
		t.Helper()
		got, _ := store.GetInstance("w1")
		if got.CommitCursor != "" || got.Focus != "" || got.Report != nil || got.Alarms != nil || got.EscalationCategory != "" || got.CommitSeq == 42 {
			t.Fatalf("record = %+v, want empty", got)
		}
	}
	raiseBot(t, sup)
	empty()

	sup.patchInstance("w1", func(i *Instance) { i.Focus, i.CommitSeq = "fixing tests", 42 })
	if err := sup.Teardown(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	raiseWorker(t, sup) // not standing: takes no kept record
	empty()
}

// A standing session torn down, then raised by a new Supervisor on the same
// store (a Jam restart in between), gets its kept record back; a reset's
// ForgetRecord deletes it from the store.
func TestStandingRecordSurvivesJamRestart(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessAlive}
	sup, store, clk := supTestKit(t, f)
	raiseBot(t, sup)
	alarms := []Alarm{{Name: "pr", Schedule: "*/5 * * * *", Gate: "true", Note: "pr", NextAt: clk.Add(5 * time.Minute)}}
	sup.patchInstance("w1", func(i *Instance) {
		i.CommitSeq, i.CommitCursor = 42, "m42"
		i.Alarms = alarms
	})
	if err := sup.Teardown(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	restarted := NewSupervisor(store, f, "holder-B", 60*time.Second, 30*time.Second,
		func() time.Time { return *clk }, slog.New(slog.NewTextHandler(io.Discard, nil)))
	raiseBot(t, restarted)
	got, _ := store.GetInstance("w1")
	if got.CommitSeq != 42 || got.CommitCursor != "m42" || !reflect.DeepEqual(got.Alarms, alarms) {
		t.Fatalf("record after restart = %+v, want cursor m42@42 and alarms %+v", got, alarms)
	}
	if _, ok := store.SessionRecord("w1"); ok {
		t.Fatal("the raise that restored the record must delete it")
	}

	if err := restarted.Teardown(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.SessionRecord("w1"); !ok {
		t.Fatal("a standing teardown must keep the record in the store")
	}
	restarted.ForgetRecord("w1")
	if _, ok := store.SessionRecord("w1"); ok {
		t.Fatal("ForgetRecord must delete the kept record from the store")
	}
}

// A re-raise that keeps failing backs off, then gives up: the session ends
// for good — its ticket blocked and its slot released.
func TestRecoveryGivesUp(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessDead}
	sup, store, clk := supTestKit(t, f)
	tb, fr := &fakeTicketBlocker{}, &fakeReleaser{}
	sup.SetTicketBlocker(tb)
	sup.SetReleaser(fr)
	raiseWorker(t, sup)
	*clk = clk.Add(2 * time.Minute)
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.raiseErr = errors.New("no manager")
	for i := 0; i < RecoveryMaxAttempts; i++ {
		got, ok := store.GetInstance("w1")
		if !ok {
			t.Fatalf("gave up after %d attempts, want %d", i, RecoveryMaxAttempts)
		}
		*clk = got.Recovery.Next
		if err := sup.Reconcile(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := store.GetInstance("w1"); ok {
		t.Fatal("still recovering after the last attempt")
	}
	if len(tb.calls) != 1 || tb.calls[0] != "AET-1:re-raise gave up" || len(fr.calls) != 1 {
		t.Fatalf("blocked=%v released=%v", tb.calls, fr.calls)
	}
}

// A session raised before recovery existed is ended as before.
func TestLegacySessionNotRecovered(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessDead}
	sup, store, clk := supTestKit(t, f)
	if err := store.PutInstance(Instance{ActorID: "old", Project: "default", Role: "guest", Phase: PhaseLive, Lease: Lease{Holder: "holder-A", Expiry: clk.Add(time.Second)}}); err != nil {
		t.Fatal(err)
	}
	*clk = clk.Add(2 * time.Minute)
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.GetInstance("old"); ok {
		t.Fatal("a legacy session must be torn down, not recovered")
	}
}

// A studio lost with its manager (removed, or force-revoked) is ended, not
// recovered: its state went with the manager.
func TestLostWithItsManagerNotRecovered(t *testing.T) {
	s := &recoverySpy{}
	sup, store, _ := supTestKit(t, s)
	inst := raiseWorker(t, sup)
	sup.patchInstance(inst.ActorID, func(i *Instance) { i.Phase, i.Manager = PhaseLost, "m-gone" })
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.GetInstance("w1"); ok {
		t.Fatal("a session lost with its manager must be ended")
	}
}

// recoverySpy is a placing fakeLauncher that knows no managers.
type recoverySpy struct{ fakeLauncher }

func (r *recoverySpy) RaiseOn(ctx context.Context, spec RaiseSpec, creds LaunchCreds) (Placed, error) {
	loc, err := r.Raise(ctx, spec, creds)
	return Placed{Location: loc}, err
}
func (r *recoverySpy) PrepareKitOn(ctx context.Context, _ string, def KitDefinition) (KitStatus, error) {
	return r.PrepareKit(ctx, def)
}
func (r *recoverySpy) ImageTagOn(_ string, ref KitRef) string { return r.ImageTag(ref) }
func (r *recoverySpy) HasManager(string) bool                 { return false }

// A dying stream's late report doesn't touch a recovering session.
func TestRecoveringIgnoresStaleReports(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, f)
	raiseWorker(t, sup)
	if err := sup.Report(context.Background(), "w1", ActivityDone); err != nil {
		t.Fatal(err)
	}
	if err := sup.Report(context.Background(), "w1", ActivityWaiting); err == nil {
		t.Fatal("a report for a recovering session must be refused")
	}
	if err := sup.Heartbeat("w1"); err == nil {
		t.Fatal("a heartbeat for a recovering session must be refused")
	}
	if got, _ := store.GetInstance("w1"); got.Phase != PhaseRecovering || got.Activity != "" || !got.Lease.Expiry.IsZero() {
		t.Fatalf("instance = %+v", got)
	}
}

// Restart tears a session's studio down and recovers it at once, keeping the
// session; a standing one is torn down for its reconciler to re-raise; a
// legacy one can't be restarted.
func TestRestartRecoversAtOnce(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessAlive}
	sup, store, clk := supTestKit(t, f)
	raiseWorker(t, sup)
	if err := sup.Restart(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetInstance("w1")
	if got.Phase != PhaseRecovering || got.Recovery.Reason != "restarted" || !got.Recovery.Next.Equal(*clk) {
		t.Fatalf("after restart = %+v", got)
	}
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.GetInstance("w1"); got.Phase != PhaseLive {
		t.Fatalf("not re-raised: %+v", got)
	}

	if err := store.PutInstance(Instance{ActorID: "old", Project: "default", Role: "guest", Phase: PhaseLive}); err != nil {
		t.Fatal(err)
	}
	if err := sup.Restart(context.Background(), "old"); !errors.Is(err, ErrNotRestartable) {
		t.Fatalf("legacy restart = %v", err)
	}
}

// Restart of a recovering session clears why it was held or deferred, so a
// stale reason neither shows it held nor suppresses the next deferral's log.
func TestRestartClearsHeldAndDeferred(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessAlive}
	sup, store, clk := supTestKit(t, f)
	raiseWorker(t, sup)
	sup.patchInstance("w1", func(i *Instance) {
		i.Phase = PhaseRecovering
		i.Recovery = &Recovery{Since: *clk, Next: clk.Add(time.Hour), Held: "m1 is not in role dev's placement", Deferred: "restart would move the session"}
	})
	if err := sup.Restart(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetInstance("w1")
	if got.Recovery == nil || got.Recovery.Held != "" || got.Recovery.Deferred != "" || !got.Recovery.Next.Equal(*clk) {
		t.Fatalf("after restart = %+v", got.Recovery)
	}
}

// raceLauncher runs during a Raise whatever onRaise does (say, an operator's
// End landing while a re-raise is in flight).
type raceLauncher struct {
	fakeLauncher
	onRaise func()
}

func (r *raceLauncher) Raise(ctx context.Context, spec RaiseSpec, creds LaunchCreds) (string, error) {
	if r.onRaise != nil {
		f := r.onRaise
		r.onRaise = nil
		f()
	}
	return r.fakeLauncher.Raise(ctx, spec, creds)
}

// A session ended while its re-raise is in flight stays ended: the re-raise
// rolls its new studio and identity back instead of reviving it.
func TestEndDuringReraiseStaysEnded(t *testing.T) {
	l := &raceLauncher{fakeLauncher: fakeLauncher{liveness: LivenessDead}}
	sup, store, clk := supTestKit(t, l)
	raiseWorker(t, sup)
	*clk = clk.Add(2 * time.Minute)
	if err := sup.Reconcile(context.Background()); err != nil { // → recovering
		t.Fatal(err)
	}
	l.onRaise = func() {
		if err := sup.Teardown(context.Background(), "w1"); err != nil {
			t.Error(err)
		}
	}
	*clk = clk.Add(RecoveryBackoffInitial)
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, ok := store.GetInstance("w1"); ok {
		t.Fatalf("ended session revived: %+v", got)
	}
	if len(store.ListActors()) != 0 {
		t.Fatal("the rolled-back re-raise left an identity behind")
	}
}

// failTeardownLauncher fails its next teardowns.
type failTeardownLauncher struct {
	fakeLauncher
	fails int
}

func (f *failTeardownLauncher) Teardown(ctx context.Context, inst Instance) error {
	if f.fails > 0 {
		f.fails--
		return errors.New("docker hiccup")
	}
	return f.fakeLauncher.Teardown(ctx, inst)
}

// An agent that exits without end, whose studio then fails to tear down, is
// retried by the next reconcile pass rather than stranded.
func TestDoneRecoveryRetriedAfterTeardownFailure(t *testing.T) {
	l := &failTeardownLauncher{fakeLauncher: fakeLauncher{liveness: LivenessAlive}}
	sup, store, _ := supTestKit(t, l)
	raiseWorker(t, sup)
	l.fails = 1
	_ = sup.Report(context.Background(), "w1", ActivityDone) // the attach server ignores this error
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.GetInstance("w1"); got.Phase != PhaseRecovering {
		t.Fatalf("after a failed teardown and a reconcile pass = %+v; want recovering", got)
	}
}

// Waiting on infrastructure (a kit still building, no manager available)
// doesn't use up re-raise attempts: only the age limit ends such a recovery.
func TestRecoveryTransientFailuresDontCount(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessDead}
	sup, store, clk := supTestKit(t, f)
	raiseWorker(t, sup)
	*clk = clk.Add(2 * time.Minute)
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.raiseErr = fmt.Errorf("%w: m1", ErrManagerUnavailable)
	for i := 0; i < RecoveryMaxAttempts+3; i++ {
		got, ok := store.GetInstance("w1")
		if !ok {
			t.Fatalf("gave up after %d transient failures", i)
		}
		*clk = got.Recovery.Next
		if err := sup.Reconcile(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := store.GetInstance("w1")
	if got.Recovery == nil || got.Recovery.Attempts != 0 {
		t.Fatalf("transient failures counted: %+v", got.Recovery)
	}
	*clk = got.Recovery.Since.Add(RecoveryMaxAge)
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.GetInstance("w1"); ok {
		t.Fatal("still recovering past the age limit")
	}
}

// Restart only restarts a running (or paused, or recovering) session: one
// being ended, or that asked to end, is refused.
func TestRestartRefusesEndingSessions(t *testing.T) {
	f := &fakeLauncher{liveness: LivenessAlive}
	sup, store, _ := supTestKit(t, f)
	raiseWorker(t, sup)
	sup.patchInstance("w1", func(i *Instance) { i.Phase = PhaseTerminating })
	if err := sup.Restart(context.Background(), "w1"); err == nil {
		t.Fatal("restart of a terminating session must be refused")
	}
	sup.patchInstance("w1", func(i *Instance) { i.Phase, i.EndRequested = PhaseLive, &EndRequest{Reason: "done"} })
	if err := sup.Restart(context.Background(), "w1"); !errors.Is(err, ErrEnding) {
		t.Fatalf("restart of a session that asked to end = %v", err)
	}
	if got, _ := store.GetInstance("w1"); got.Phase == PhaseRecovering {
		t.Fatal("refused restart still recovered the session")
	}
}

// A recovering session whose manager goes away is ended, not re-raised
// elsewhere with empty state; its ticket names the removed manager, also when
// the recovery was held there.
func TestRecoveringOnARemovedManagerGivesUp(t *testing.T) {
	s := &recoverySpy{}
	sup, store, clk := supTestKit(t, s)
	tb := &fakeTicketBlocker{}
	sup.SetTicketBlocker(tb)
	raiseWorker(t, sup)
	sup.patchInstance("w1", func(i *Instance) {
		i.Phase, i.Manager = PhaseRecovering, "m-gone"
		i.Recovery = &Recovery{Since: *clk, Next: *clk, Held: "m-gone is not in role dev's placement"}
	})
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := store.GetInstance("w1"); ok {
		t.Fatal("a recovering session on a removed manager must be ended")
	}
	if len(s.raised) != 1 {
		t.Fatalf("re-raised elsewhere: %v", s.raised)
	}
	if want := "AET-1:its manager m-gone was removed, its state with it"; len(tb.calls) != 1 || tb.calls[0] != want {
		t.Fatalf("ticket blocked %q; want [%q]", tb.calls, want)
	}
}

// Restart moves a session whose role's placement no longer lists its
// manager to one it lists, telling the new studio, as recovery does; it warns
// first that the move drops the session's stored state.
func TestRestartMovesSessionOffItsRolePlacement(t *testing.T) {
	p := newPlacingFake("a", "b")
	sup, store, _ := supTestKit(t, p)
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest", Prompt: "P", Placement: Placement{Managers: []string{"a"}}}); err != nil {
		t.Fatal(err)
	}
	setPlacement(t, store, "default", "guest", PlacementPolicy{Managers: []string{"a", "b"}})
	if inst, _ := store.GetInstance("w1"); sup.RestartMove(inst) != "" {
		t.Fatalf("listed: warning %q, want none", sup.RestartMove(inst))
	}
	setPlacement(t, store, "default", "guest", PlacementPolicy{Managers: []string{"b"}})
	inst, _ := store.GetInstance("w1")
	if got, want := sup.RestartMove(inst), "This moves the session to another manager and drops its stored state: a is not in role guest's placement."; got != want {
		t.Fatalf("unlisted: warning %q, want %q", got, want)
	}
	if err := sup.Restart(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, ok := store.GetInstance("w1")
	if !ok || got.Phase != PhaseLive || got.Manager != "b" || got.RaisePrompt != "P" {
		t.Fatalf("instance %+v, %v; want live on b, its prompt kept", got, ok)
	}
	if spec := p.by["b"].gotSpec; spec.MovedFrom != "a" || !strings.HasPrefix(spec.Prompt, "Jam moved this session from manager a to manager b") {
		t.Fatalf("spec on b = %+v", spec)
	}
}

// hangKit is a supervisor whose fake manager never answers a teardown of
// hung, with a live studio "live" whose lease each pass must renew. A pass
// waits at most 100ms for the teardowns it starts.
func hangKit(t *testing.T, hung string) (*Supervisor, Store, *time.Time, *tearLauncher) {
	t.Helper()
	f := newTearLauncher()
	f.hang[hung] = true
	sup, store, clk := supTestKit(t, f)
	sup.reconcile = 200 * time.Millisecond
	t.Cleanup(func() { releaseTeardowns(t, sup, f) })
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "live", Role: "guest"}); err != nil {
		t.Fatal(err)
	}
	return sup, store, clk, f
}

// reconcileNotHeldUp runs two passes, each of which must finish well before
// a teardown attempt's timeout, and checks live's lease was renewed and
// hung's teardown has had one attempt, still in flight.
func reconcileNotHeldUp(t *testing.T, sup *Supervisor, store Store, clk *time.Time, f *tearLauncher, hung string) {
	t.Helper()
	for pass := 1; pass <= 2; pass++ {
		live, _ := store.GetInstance("live")
		live.Lease.Expiry = clk.Add(time.Second)
		if err := store.PutInstance(live); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if err := sup.Reconcile(context.Background()); err != nil {
			t.Fatal(err)
		}
		if d := time.Since(start); d > 10*time.Second {
			t.Fatalf("pass %d took %v: a hanging teardown held it up", pass, d)
		}
		if got, _ := store.GetInstance("live"); !got.Lease.Expiry.Equal(clk.Add(60 * time.Second)) {
			t.Fatalf("pass %d: live lease expiry = %v, want renewed to %v", pass, got.Lease.Expiry, clk.Add(60*time.Second))
		}
	}
	if n, _ := f.calls(hung); n != 1 {
		t.Fatalf("%s teardown attempts = %d, want 1 in flight across both passes", hung, n)
	}
	if len(f.purged) != 0 {
		t.Fatalf("purged %v: a teardown must keep the state", f.purged)
	}
}

// A lost session whose recovery's teardown never answers doesn't hold up
// the pass: it runs beside it, at most one attempt in flight, and the
// session stays lost for a later pass.
func TestReconcileNotHeldUpByHangingRecovery(t *testing.T) {
	sup, store, clk, f := hangKit(t, "w1")
	raiseWorker(t, sup)
	inst, _ := store.GetInstance("w1")
	inst.Phase = PhaseLost
	if err := store.PutInstance(inst); err != nil {
		t.Fatal(err)
	}
	reconcileNotHeldUp(t, sup, store, clk, f, "w1")
	if got, ok := store.GetInstance("w1"); !ok || got.Phase != PhaseLost {
		t.Fatalf("w1 = %+v (ok %v), want still lost while its teardown hangs", got, ok)
	}
}

// A recovery that gives up while its final teardown never answers doesn't
// hold up the pass: the session is terminating, its teardown beside the pass.
func TestReconcileNotHeldUpByHangingGiveUp(t *testing.T) {
	sup, store, clk, f := hangKit(t, "w1")
	raiseWorker(t, sup)
	inst, _ := store.GetInstance("w1")
	inst.Phase = PhaseRecovering
	inst.Recovery = &Recovery{Since: clk.Add(-RecoveryMaxAge), Next: *clk, Reason: "lost"}
	if err := store.PutInstance(inst); err != nil {
		t.Fatal(err)
	}
	reconcileNotHeldUp(t, sup, store, clk, f, "w1")
	if got, ok := store.GetInstance("w1"); !ok || got.Phase != PhaseTerminating {
		t.Fatalf("w1 = %+v (ok %v), want terminating while its teardown hangs", got, ok)
	}
}

// markRecovering's teardown waits at most an attempt's timeout for a manager
// that doesn't answer, leaving the session as it was.
func TestMarkRecoveringTeardownTimesOut(t *testing.T) {
	sup, store, _, _ := hangKit(t, "w1")
	sup.tearWait = 50 * time.Millisecond
	inst := raiseWorker(t, sup)
	start := time.Now()
	if err := sup.markRecovering(context.Background(), inst, "lost"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("markRecovering = %v, want a deadline exceeded", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("markRecovering took %v, want about the attempt timeout", d)
	}
	if got, _ := store.GetInstance("w1"); got.Phase != PhaseLive {
		t.Fatalf("w1 phase = %s, want left live", got.Phase)
	}
}
