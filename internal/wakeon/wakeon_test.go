package wakeon

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
)

// TestParticipantSendWakesWaitingStudio is the wake-on integration check: a
// person's /me reply into a waiting ticket session's conversation, posted
// through the real jam.ParticipantSendHandler, wakes the session on the next
// wake-on tick — exactly as a relayed reply does.
func TestParticipantSendWakesWaitingStudio(t *testing.T) {
	st := jam.NewMemStore()
	if err := st.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	if err := jam.AddPerson(st, "acme", jam.Human{Name: "alice"}); err != nil {
		t.Fatal(err)
	}
	alice, _ := st.LookupName(ident.User, "alice")
	tracker, err := st.CreateConnection(jam.Connection{Kind: "linear", Name: "linear"})
	if err != nil {
		t.Fatal(err)
	}
	inst := jam.Instance{
		ActorID: "a1", Project: "acme", Unit: "ACME-1",
		Phase: jam.PhaseLive, Activity: jam.ActivityWaiting,
		WaitingSince: time.Unix(1990, 0), WaitSeq: 0, // baseline: empty log tail
	}
	if err := st.PutInstance(inst); err != nil {
		t.Fatal(err)
	}
	lg := intercom.NewMemLog(nil)
	ic := jam.NewIntercom(st, func(ident.ID) (ident.ID, bool) { return tracker.ID, true }, lg, nil, nil)
	if err := ic.SetUp(inst); err != nil {
		t.Fatal(err)
	}
	ticket, _ := ic.TicketChannelOf(inst)

	h := jam.NewParticipantSendHandler(st, ic, nil)
	r := httptest.NewRequest("POST", "/me/send", strings.NewReader(`{"to":"`+string(ticket.ID)+`","body":"go ahead"}`))
	r = jam.WithParticipant(r, jam.Participant{UserID: alice, Projects: []string{"acme"}, Name: "alice"})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 204 {
		t.Fatalf("send status = %d, want 204 (%s)", w.Code, w.Body.String())
	}

	reg := &fakeReg{insts: []jam.Instance{inst}}
	wake := &fakeWaker{}
	e := New(reg, wake, &fakeReaper{}, &fakeIdler{}, jam.SessionInbox{Log: lg}, Config{MaxWait: time.Hour, WarmTimeout: 10 * time.Minute}, nil)
	e.now = func() time.Time { return time.Unix(2000, 0) }
	e.tick(context.Background())

	if !contains(wake.woke, "a1") {
		t.Fatalf("a person's reply posted through the send path must wake the session, got wake=%v", wake.woke)
	}
}

type fakeReg struct{ insts []jam.Instance }

// ListInstances returns a snapshot, as the registry does: a change made during
// a tick (StartGate) is not seen in the instances that tick already holds.
func (f *fakeReg) ListInstances() []jam.Instance {
	out := make([]jam.Instance, len(f.insts))
	for i, inst := range f.insts {
		inst.Alarms = slices.Clone(inst.Alarms)
		out[i] = inst
	}
	return out
}

type fakeWaker struct {
	woke    []string
	reasons [][]jam.WakeReason
}

func (f *fakeWaker) Wake(a string, rs ...jam.WakeReason) {
	f.woke = append(f.woke, a)
	f.reasons = append(f.reasons, rs)
}

// fakeReaper records teardowns. With reg set, a teardown that lands removes
// the instance from it, as the supervisor's does; while fail is set, a
// teardown fails and leaves the instance terminating.
type fakeReaper struct {
	down []string
	reg  *fakeReg
	fail error
}

func (f *fakeReaper) Teardown(_ context.Context, a string) error {
	f.down = append(f.down, a)
	if f.reg == nil {
		return f.fail
	}
	for i, inst := range f.reg.insts {
		if inst.ActorID != a {
			continue
		}
		if f.fail != nil {
			f.reg.insts[i].Phase = jam.PhaseTerminating
			return f.fail
		}
		f.reg.insts = slices.Delete(f.reg.insts, i, i+1)
		break
	}
	return nil
}

type fakeIdler struct {
	idled   []string
	resumed []string
}

func (f *fakeIdler) Idle(_ context.Context, a string) error { f.idled = append(f.idled, a); return nil }
func (f *fakeIdler) Resume(_ context.Context, a string) error {
	f.resumed = append(f.resumed, a)
	return nil
}

// fakeInbox scripts ReadInboxSince per actor ref, standing in for *intercom.Log.
// The Seq > afterSeq filter mirrors the real backend's append-order semantics
// (Seq, never the id, decides ordering — see extInbound/COV-184).
type fakeInbox struct {
	byActor map[string][]intercom.Squawk // actor ref → its inbox
}

func (f *fakeInbox) Since(p ident.ID, afterSeq int64, limit int) []intercom.Squawk {
	var out []intercom.Squawk
	for _, m := range f.byActor[string(p)] {
		if m.Seq <= afterSeq {
			continue
		}
		out = append(out, m)
		if limit > 0 && len(out) == limit {
			break
		}
	}
	return out
}

// extInbound is an external-origin (human) inbound message addressed to
// coveID, with the given append-order Seq (compared against WaitSeq by
// ReadInboxSince) and log id. The id is deliberately NOT required to sort
// lexically consistent with seq — see the COV-184 regression test below,
// which exploits exactly that to prove ordering is Seq-based, not id-based.
func extInbound(coveID string, seq int64, id string) intercom.Squawk {
	return intercom.Squawk{
		Seq:  seq,
		ID:   id,
		From: ident.ID("human:" + "alice"),
		Body: "reply",
	}
}

func contains(ss []string, s string) bool {
	for _, v := range ss {
		if v == s {
			return true
		}
	}
	return false
}

func TestTick_ExternalReplyAfterWaitSeq_Wakes(t *testing.T) {
	waitStart := time.Unix(1000, 0)
	reg := &fakeReg{insts: []jam.Instance{
		{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, Unit: "AET-1", WaitingSince: waitStart, WaitSeq: 5},
	}}
	inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{
		"a1": {extInbound("a1", 6, "id-6")},
	}}
	wake := &fakeWaker{}
	reap := &fakeReaper{}
	idler := &fakeIdler{}
	e := New(reg, wake, reap, idler, inbox, Config{MaxWait: time.Hour, WarmTimeout: 10 * time.Minute}, nil)
	e.now = func() time.Time { return time.Unix(2000, 0) }

	e.tick(context.Background())

	if !contains(wake.woke, "a1") {
		t.Fatalf("an external reply with Seq > WaitSeq must Wake the cove, got wake=%v", wake.woke)
	}
	if len(idler.idled) != 0 || len(idler.resumed) != 0 || len(reap.down) != 0 {
		t.Errorf("expected only Wake, got idle=%v resume=%v teardown=%v", idler.idled, idler.resumed, reap.down)
	}
}

// TestTick_COV184_ExternalReplyWakesRegardlessOfLexicalIDOrder is the
// COV-184 regression: before the append-Seq fix, a reply was judged "after"
// the wake-on baseline by comparing message ids lexically. That's wrong once
// ids can come from different, non-interleaved id-namespaces (e.g. an
// ingress adapter minting "in:github:..." ids alongside the log's own
// "<unixnano>-<rand>" ids) — a later-arriving reply can easily have an id
// that sorts BEFORE an earlier baseline id, so the lexical compare would
// silently never wake the cove. Seq is the log's actual append order and is
// immune to this: here the reply's id ("in:github:aaa") sorts lexically
// BEFORE a stand-in baseline id ("in:linear:zzz") it logically follows, yet
// its Seq (6) is still greater than WaitSeq (5) — and that must be enough to
// wake.
func TestTick_COV184_ExternalReplyWakesRegardlessOfLexicalIDOrder(t *testing.T) {
	const baselineID = "in:linear:zzz" // hypothetical id the WaitSeq=5 baseline would have carried
	waitStart := time.Unix(1000, 0)
	reg := &fakeReg{insts: []jam.Instance{
		{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, Unit: "AET-1", WaitingSince: waitStart, WaitSeq: 5},
	}}
	replyID := "in:github:aaa"
	if replyID >= baselineID {
		t.Fatalf("test setup invariant broken: replyID %q must sort lexically BEFORE baselineID %q", replyID, baselineID)
	}
	inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{
		"a1": {extInbound("a1", 6, replyID)},
	}}
	wake := &fakeWaker{}
	reap := &fakeReaper{}
	idler := &fakeIdler{}
	e := New(reg, wake, reap, idler, inbox, Config{MaxWait: time.Hour, WarmTimeout: 10 * time.Minute}, nil)
	e.now = func() time.Time { return time.Unix(2000, 0) }

	e.tick(context.Background())

	if !contains(wake.woke, "a1") {
		t.Fatalf("Seq(6) > WaitSeq(5) must wake even though the reply id %q sorts lexically before %q — got wake=%v", replyID, baselineID, wake.woke)
	}
}

func TestTick_PreBaselineInbound_NoWake_IdlesPastWarmTimeout(t *testing.T) {
	waitStart := time.Unix(1000, 0)
	reg := &fakeReg{insts: []jam.Instance{
		{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, Unit: "AET-1", WaitingSince: waitStart, WaitSeq: 5},
	}}
	// inbound at the WaitSeq baseline (Seq == WaitSeq, not >) → not a reply
	inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{
		"a1": {extInbound("a1", 5, "id-5")},
	}}
	wake := &fakeWaker{}
	reap := &fakeReaper{}
	idler := &fakeIdler{}
	e := New(reg, wake, reap, idler, inbox, Config{MaxWait: time.Hour, WarmTimeout: 30 * time.Second}, nil)
	e.now = func() time.Time { return time.Unix(2000, 0) } // > WaitingSince + WarmTimeout

	e.tick(context.Background())

	if contains(wake.woke, "a1") {
		t.Fatal("pre-baseline inbound (Seq <= WaitSeq) must not wake")
	}
	if !contains(idler.idled, "a1") {
		t.Fatal("no reply past warm-timeout → Idle")
	}
}

func TestTick_InternalOriginInbound_NoWake(t *testing.T) {
	waitStart := time.Unix(1000, 0)
	reg := &fakeReg{insts: []jam.Instance{
		{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, Unit: "AET-1", WaitingSince: waitStart, WaitSeq: 5},
	}}
	internal := intercom.Squawk{
		Seq:  6,
		ID:   "id-6",
		From: ident.ID("actor:" + "a2"),
		Body: "internal",
	}
	inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{"a1": {internal}}}
	wake := &fakeWaker{}
	reap := &fakeReaper{}
	idler := &fakeIdler{}
	e := New(reg, wake, reap, idler, inbox, Config{MaxWait: time.Hour, WarmTimeout: time.Hour}, nil)
	e.now = func() time.Time { return time.Unix(2000, 0) }

	e.tick(context.Background())

	if contains(wake.woke, "a1") {
		t.Fatal("internal-origin inbound must not wake")
	}
}

func TestTick_IdledWaiting_ExternalReply_Resumes_NoDirectWake(t *testing.T) {
	waitStart := time.Unix(1000, 0)
	reg := &fakeReg{insts: []jam.Instance{
		{ActorID: "a1", Phase: jam.PhaseIdled, Activity: jam.ActivityWaiting, Unit: "AET-1", WaitingSince: waitStart, WaitSeq: 5},
	}}
	inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{
		"a1": {extInbound("a1", 6, "id-6")},
	}}
	wake := &fakeWaker{}
	reap := &fakeReaper{}
	idler := &fakeIdler{}
	e := New(reg, wake, reap, idler, inbox, Config{MaxWait: time.Hour, WarmTimeout: time.Hour}, nil)
	e.now = func() time.Time { return time.Unix(2000, 0) }

	e.tick(context.Background())

	if !contains(idler.resumed, "a1") {
		t.Fatalf("Idled + reply → Resume (not Wake), got resume=%v", idler.resumed)
	}
	if contains(wake.woke, "a1") {
		t.Fatal("must not directly Wake an Idled instance")
	}
	if len(idler.idled) != 0 {
		t.Errorf("Idle called unexpectedly: %v", idler.idled)
	}
}

func TestTick_NilInbox_NoWakeNoTeardown(t *testing.T) {
	waitStart := time.Unix(0, 0)
	reg := &fakeReg{insts: []jam.Instance{
		{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, Unit: "AET-1", WaitingSince: waitStart},
	}}
	wake := &fakeWaker{}
	reap := &fakeReaper{}
	idler := &fakeIdler{}
	e := New(reg, wake, reap, idler, nil /* nil inbox */, Config{MaxWait: time.Minute}, nil)
	e.now = func() time.Time { return time.Unix(1_000_000, 0) } // way past max-wait

	e.tick(context.Background())

	if contains(reap.down, "a1") {
		t.Fatal("waiting is never reaped")
	}
	if contains(wake.woke, "a1") {
		t.Fatal("nil inbox must never wake")
	}
}

func TestTick_NilInbox_NoReplyWaking_ButPauseStillRuns(t *testing.T) {
	waitStart := time.Unix(0, 0)
	reg := &fakeReg{insts: []jam.Instance{
		{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, Unit: "AET-1", WaitingSince: waitStart},
	}}
	wake := &fakeWaker{}
	reap := &fakeReaper{}
	idler := &fakeIdler{}
	e := New(reg, wake, reap, idler, nil /* nil inbox */, Config{MaxWait: time.Hour, WarmTimeout: time.Minute}, nil)
	e.now = func() time.Time { return time.Unix(0, 0).Add(2 * time.Minute) } // past WarmTimeout, within MaxWait

	e.tick(context.Background())

	if contains(wake.woke, "a1") {
		t.Fatal("nil inbox must never wake")
	}
	if !contains(idler.idled, "a1") {
		t.Fatal("nil inbox must still allow warm-timeout Idle (pause)")
	}
	if len(reap.down) != 0 {
		t.Errorf("Teardown called unexpectedly: %v", reap.down)
	}
}

func TestTick_NonWaitingIgnored(t *testing.T) {
	reg := &fakeReg{insts: []jam.Instance{
		{ActorID: "a1", Activity: jam.ActivityRunning, Unit: "AET-1", WaitingSince: time.Unix(0, 0)},
	}}
	inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{
		"a1": {extInbound("a1", 1, "id-1")},
	}}
	wake := &fakeWaker{}
	reap := &fakeReaper{}
	idler := &fakeIdler{}
	e := New(reg, wake, reap, idler, inbox, Config{}, nil)

	e.tick(context.Background())

	if len(wake.woke) != 0 || len(reap.down) != 0 || len(idler.idled) != 0 || len(idler.resumed) != 0 {
		t.Errorf("expected no side effects for non-Waiting instance, got wake=%v reap=%v idle=%v resume=%v",
			wake.woke, reap.down, idler.idled, idler.resumed)
	}
}

// TestTick_EndingSessionIgnored: a session past Live (its teardown or recovery
// in flight) has no stream to wake and is the supervisor's to finish: a pending
// reply neither wakes it (a dropped Wake, resent every tick) nor pauses it.
func TestTick_EndingSessionIgnored(t *testing.T) {
	for _, phase := range []jam.Phase{jam.PhaseTerminating, jam.PhaseLost, jam.PhaseRecovering, jam.PhaseGone} {
		reg := &fakeReg{insts: []jam.Instance{
			{ActorID: "a1", Phase: phase, Activity: jam.ActivityWaiting, Unit: "AET-1", WaitingSince: time.Unix(0, 0)},
		}}
		inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{
			"a1": {extInbound("a1", 1, "id-1")},
		}}
		wake := &fakeWaker{}
		reap := &fakeReaper{}
		idler := &fakeIdler{}
		e := New(reg, wake, reap, idler, inbox, Config{MaxWait: time.Hour, WarmTimeout: time.Minute}, nil)
		e.now = func() time.Time { return time.Unix(0, 0).Add(2 * time.Minute) }

		e.tick(context.Background())

		if len(wake.woke) != 0 || len(reap.down) != 0 || len(idler.idled) != 0 || len(idler.resumed) != 0 {
			t.Errorf("%s: expected no side effects, got wake=%v reap=%v idle=%v resume=%v",
				phase, wake.woke, reap.down, idler.idled, idler.resumed)
		}
	}
}

func TestTick_LiveWaiting_PastWarmTimeout_NoReply_Idles(t *testing.T) {
	reg := &fakeReg{insts: []jam.Instance{
		{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, Unit: "AET-1", WaitingSince: time.Unix(0, 0)},
	}}
	inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{}} // no reply
	wake := &fakeWaker{}
	reap := &fakeReaper{}
	idler := &fakeIdler{}
	e := New(reg, wake, reap, idler, inbox, Config{MaxWait: 30 * time.Minute, WarmTimeout: 1 * time.Minute}, nil)
	e.now = func() time.Time { return time.Unix(0, 0).Add(2 * time.Minute) } // past WarmTimeout, within MaxWait

	e.tick(context.Background())

	if len(idler.idled) != 1 || idler.idled[0] != "a1" {
		t.Errorf("Idle = %v, want [a1]", idler.idled)
	}
	if len(idler.resumed) != 0 {
		t.Errorf("Resume called unexpectedly: %v", idler.resumed)
	}
	if len(wake.woke) != 0 {
		t.Errorf("Wake called unexpectedly: %v", wake.woke)
	}
	if len(reap.down) != 0 {
		t.Errorf("Teardown called unexpectedly: %v", reap.down)
	}
}

// A collaboration wake keeps an old WaitingSince; its warm window runs from
// CollabResumedAt, so the studio is not paused again until WarmTimeout after it.
func TestTick_LiveWaiting_CollabResumed_IdlesOnlyPastWarmTimeout(t *testing.T) {
	for _, tc := range []struct {
		name     string
		since    time.Duration // now - CollabResumedAt
		wantIdle bool
	}{
		{"within warm timeout", 30 * time.Second, false},
		{"past warm timeout", 2 * time.Minute, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Unix(0, 0).Add(time.Hour)
			reg := &fakeReg{insts: []jam.Instance{
				{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, Unit: "AET-1", WaitingSince: time.Unix(0, 0), CollabResumedAt: now.Add(-tc.since)},
			}}
			idler := &fakeIdler{}
			e := New(reg, &fakeWaker{}, &fakeReaper{}, idler, &fakeInbox{byActor: map[string][]intercom.Squawk{}}, Config{MaxWait: 2 * time.Hour, WarmTimeout: time.Minute}, nil)
			e.now = func() time.Time { return now }

			e.tick(context.Background())

			if got := len(idler.idled) == 1; got != tc.wantIdle {
				t.Errorf("Idle = %v, want idled %v", idler.idled, tc.wantIdle)
			}
		})
	}
}

func TestTick_IdledWaiting_NoReply_WithinMaxWait_NoOp(t *testing.T) {
	reg := &fakeReg{insts: []jam.Instance{
		{ActorID: "a1", Phase: jam.PhaseIdled, Activity: jam.ActivityWaiting, Unit: "AET-1", WaitingSince: time.Unix(0, 0)},
	}}
	inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{}} // no reply
	wake := &fakeWaker{}
	reap := &fakeReaper{}
	idler := &fakeIdler{}
	e := New(reg, wake, reap, idler, inbox, Config{MaxWait: 30 * time.Minute, WarmTimeout: 1 * time.Minute}, nil)
	e.now = func() time.Time { return time.Unix(0, 0).Add(2 * time.Minute) } // past WarmTimeout, within MaxWait

	e.tick(context.Background())

	if len(idler.idled) != 0 {
		t.Errorf("Idle called unexpectedly on an already-Idled instance: %v", idler.idled)
	}
	if len(idler.resumed) != 0 {
		t.Errorf("Resume called unexpectedly: %v", idler.resumed)
	}
	if len(wake.woke) != 0 {
		t.Errorf("Wake called unexpectedly: %v", wake.woke)
	}
	if len(reap.down) != 0 {
		t.Errorf("Teardown called unexpectedly: %v", reap.down)
	}
}

// TestTick_EphemeralNeverReapedForWaiting: no session is torn down for
// waiting, however long — a ticket session waiting for help keeps its studio
// and work (uniform sessions); a pending reply still wakes it.
func TestTick_EphemeralNeverReapedForWaiting(t *testing.T) {
	for _, phase := range []jam.Phase{jam.PhaseLive, jam.PhaseIdled} {
		t.Run(string(phase), func(t *testing.T) {
			reg := &fakeReg{insts: []jam.Instance{
				{ActorID: "a1", Phase: phase, Activity: jam.ActivityWaiting, Unit: "AET-1", WaitingSince: time.Unix(0, 0)},
				{ActorID: "a2", Phase: phase, Activity: jam.ActivityWaiting, WaitingSince: time.Unix(0, 0)},
			}}
			inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{
				"a1": {extInbound("a1", 1, "id-1")},
			}}
			reap := &fakeReaper{}
			e := New(reg, &fakeWaker{}, reap, &fakeIdler{}, inbox, Config{MaxWait: 30 * time.Minute, WarmTimeout: 1 * time.Minute}, nil)
			e.now = func() time.Time { return time.Unix(0, 0).Add(48 * time.Hour) }

			e.tick(context.Background())

			if len(reap.down) != 0 {
				t.Errorf("Teardown = %v, want none: waiting is never reaped", reap.down)
			}
		})
	}
}

// TestTick_PersonalSessionNotReapedPastMaxWait: a personal session waits on its
// owner indefinitely — past MaxWait it is not torn down, but is still idled
// after the warm-timeout and woken (resumed, then woken) on a reply. So is an
// ephemeral one: no kind is reaped for waiting.
func TestTick_PersonalSessionNotReapedPastMaxWait(t *testing.T) {
	waitStart := time.Unix(1000, 0)
	now := func() time.Time { return waitStart.Add(2 * time.Hour) } // past MaxWait (1h)
	cfg := Config{MaxWait: time.Hour, WarmTimeout: time.Minute}

	t.Run("idled, not reaped", func(t *testing.T) {
		reg := &fakeReg{insts: []jam.Instance{
			{ActorID: "p1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, SessionKind: jam.SessionKindPersonal, Owner: "alice", WaitingSince: waitStart},
			{ActorID: "e1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, Unit: "AET-1", WaitingSince: waitStart},
		}}
		reap, idler := &fakeReaper{}, &fakeIdler{}
		e := New(reg, &fakeWaker{}, reap, idler, &fakeInbox{}, cfg, nil)
		e.now = now
		e.tick(context.Background())
		if contains(reap.down, "p1") {
			t.Fatalf("personal session torn down for waiting: %v", reap.down)
		}
		if !contains(idler.idled, "p1") {
			t.Fatalf("personal session past warm-timeout must still be idled; idled=%v", idler.idled)
		}
		if contains(reap.down, "e1") {
			t.Fatalf("an ephemeral session is not reaped for waiting either; down=%v", reap.down)
		}
	})

	t.Run("idled + reply resumes; live + reply wakes", func(t *testing.T) {
		inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{
			"p1": {extInbound("p1", 6, "id-6")},
			"p2": {extInbound("p2", 6, "id-6")},
		}}
		reg := &fakeReg{insts: []jam.Instance{
			{ActorID: "p1", Phase: jam.PhaseIdled, Activity: jam.ActivityWaiting, SessionKind: jam.SessionKindPersonal, WaitingSince: waitStart, WaitSeq: 5},
			{ActorID: "p2", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, SessionKind: jam.SessionKindPersonal, WaitingSince: waitStart, WaitSeq: 5},
		}}
		wake, reap, idler := &fakeWaker{}, &fakeReaper{}, &fakeIdler{}
		e := New(reg, wake, reap, idler, inbox, cfg, nil)
		e.now = now
		e.tick(context.Background())
		if len(reap.down) != 0 {
			t.Fatalf("personal sessions torn down: %v", reap.down)
		}
		if !contains(idler.resumed, "p1") || !contains(wake.woke, "p2") {
			t.Fatalf("want p1 resumed and p2 woken; resumed=%v woke=%v", idler.resumed, wake.woke)
		}
	})
}

// --- personal-session idle ladder (session-kinds slice 4) ---

type fakeRoles map[string]jam.Role // "project/role" → role

func (f fakeRoles) GetRole(project, name string) (jam.Role, bool) {
	r, ok := f[project+"/"+name]
	return r, ok
}

type fakeNagRecorder struct {
	at   map[string][]time.Time
	kept []keepCall
	regs *fakeReg // when set, RecordNag/KeepWaiting also update the registry's instance (as the real store would)
}

type keepCall struct {
	actor    string
	afterSeq int64
	at       time.Time
}

func (f *fakeNagRecorder) KeepWaiting(actorID string, afterSeq int64, at time.Time) error {
	f.kept = append(f.kept, keepCall{actorID, afterSeq, at})
	if f.regs != nil {
		for i := range f.regs.insts {
			if f.regs.insts[i].ActorID == actorID {
				f.regs.insts[i].WaitSeq = afterSeq
				f.regs.insts[i].WaitingSince = at
				f.regs.insts[i].LastNagAt = time.Time{}
				f.regs.insts[i].Nags = 0
			}
		}
	}
	return nil
}

func (f *fakeNagRecorder) RecordNag(actorID string, at time.Time) error {
	if f.at == nil {
		f.at = map[string][]time.Time{}
	}
	f.at[actorID] = append(f.at[actorID], at)
	if f.regs != nil {
		for i := range f.regs.insts {
			if f.regs.insts[i].ActorID == actorID {
				f.regs.insts[i].LastNagAt = at
				f.regs.insts[i].Nags++
			}
		}
	}
	return nil
}

type nagCall struct {
	kind  string // "nag" | "reclaimed" | "kept" | "released"
	actor string
	idle  time.Duration
}

type fakeNagger struct {
	calls []nagCall
	fail  error
	log   *[]string // shared event log, to assert notice-before-teardown ordering
}

func (f *fakeNagger) Nag(_ context.Context, inst jam.Instance, idle time.Duration) error {
	if f.fail != nil {
		return f.fail
	}
	f.calls = append(f.calls, nagCall{"nag", inst.ActorID, idle})
	return nil
}

func (f *fakeNagger) NotifyReclaimed(_ context.Context, inst jam.Instance, idle time.Duration) error {
	if f.fail != nil {
		return f.fail
	}
	f.calls = append(f.calls, nagCall{"reclaimed", inst.ActorID, idle})
	if f.log != nil {
		*f.log = append(*f.log, "notice:"+inst.ActorID)
	}
	return nil
}

func (f *fakeNagger) NotifyKept(_ context.Context, inst jam.Instance, next time.Duration) error {
	if f.fail != nil {
		return f.fail
	}
	f.calls = append(f.calls, nagCall{"kept", inst.ActorID, next})
	return nil
}

func (f *fakeNagger) NotifyReleased(_ context.Context, inst jam.Instance) error {
	if f.fail != nil {
		return f.fail
	}
	f.calls = append(f.calls, nagCall{"released", inst.ActorID, 0})
	if f.log != nil {
		*f.log = append(*f.log, "released:"+inst.ActorID)
	}
	return nil
}

type orderedReaper struct {
	fakeReaper
	log *[]string
}

func (o *orderedReaper) Teardown(ctx context.Context, a string) error {
	*o.log = append(*o.log, "teardown:"+a)
	return o.fakeReaper.Teardown(ctx, a)
}

func personal(id string, waitingSince time.Time) jam.Instance {
	return jam.Instance{
		ActorID: id, Project: "acme", Role: "pair", Owner: "alice",
		SessionKind: jam.SessionKindPersonal,
		Phase:       jam.PhaseIdled, Activity: jam.ActivityWaiting, WaitingSince: waitingSince,
	}
}

// ladderKit wires an engine with the idle ladder: role acme/pair with the given
// allocation, a registry holding insts, and a clock set by the returned setter.
func ladderKit(alloc jam.RoleAllocation, nagger Nagger, reap Reaper, insts ...jam.Instance) (*Engine, *fakeReg, *fakeNagRecorder, func(time.Time)) {
	reg := &fakeReg{insts: insts}
	rec := &fakeNagRecorder{regs: reg}
	e := New(reg, &fakeWaker{}, reap, &fakeIdler{}, &fakeInbox{}, Config{MaxWait: time.Minute, WarmTimeout: time.Minute}, nil)
	e.SetIdleLadder(fakeRoles{"acme/pair": {Name: "pair", Allocation: alloc}}, rec, nagger)
	now := time.Unix(0, 0)
	e.now = func() time.Time { return now }
	return e, reg, rec, func(t time.Time) { now = t }
}

func TestIdleLadder_NagCadence(t *testing.T) {
	start := time.Unix(100_000, 0)
	n := &fakeNagger{}
	e, _, rec, setNow := ladderKit(jam.RoleAllocation{IdleAfter: time.Hour, NagEvery: 3 * time.Hour}, n, &fakeReaper{}, personal("p1", start))
	ctx := context.Background()

	setNow(start.Add(59 * time.Minute)) // before idle-after
	e.tick(ctx)
	if len(n.calls) != 0 {
		t.Fatalf("nagged before idle-after: %+v", n.calls)
	}

	setNow(start.Add(time.Hour)) // at idle-after: first nag
	e.tick(ctx)
	if len(n.calls) != 1 || n.calls[0] != (nagCall{"nag", "p1", time.Hour}) || len(rec.at["p1"]) != 1 {
		t.Fatalf("want first nag at idle-after; calls=%+v recorded=%v", n.calls, rec.at)
	}

	setNow(start.Add(3*time.Hour + 59*time.Minute)) // before nag-every since the last nag
	e.tick(ctx)
	if len(n.calls) != 1 {
		t.Fatalf("re-nagged before nag-every: %+v", n.calls)
	}

	setNow(start.Add(4 * time.Hour)) // nag-every after the last nag: second nag
	e.tick(ctx)
	if len(n.calls) != 2 || n.calls[1] != (nagCall{"nag", "p1", 4 * time.Hour}) || len(rec.at["p1"]) != 2 {
		t.Fatalf("want a second nag at nag-every; calls=%+v recorded=%v", n.calls, rec.at)
	}
}

// Defaults: idle-after 4h, nag-every 24h, never reclaimed — a role with no idle
// settings (or no role record at all) still gets the ladder.
func TestIdleLadder_DefaultsAndNeverReclaimed(t *testing.T) {
	start := time.Unix(100_000, 0)
	n := &fakeNagger{}
	reap := &fakeReaper{}
	e, _, _, setNow := ladderKit(jam.RoleAllocation{}, n, reap, personal("p1", start))
	setNow(start.Add(4*time.Hour - time.Second))
	e.tick(context.Background())
	if len(n.calls) != 0 {
		t.Fatalf("nagged before the default 4h: %+v", n.calls)
	}
	setNow(start.Add(4 * time.Hour))
	e.tick(context.Background())
	if len(n.calls) != 1 {
		t.Fatalf("want a nag at the default 4h: %+v", n.calls)
	}
	setNow(start.Add(27 * time.Hour)) // 23h after the nag: not yet
	e.tick(context.Background())
	if len(n.calls) != 1 {
		t.Fatalf("re-nagged before the default 24h: %+v", n.calls)
	}
	setNow(start.Add(365 * 24 * time.Hour)) // a year on: reclaim-after unset = never
	e.tick(context.Background())
	if len(reap.down) != 0 || contains(kinds(n.calls), "reclaimed") {
		t.Fatalf("reclaim-after unset must never reclaim; down=%v calls=%+v", reap.down, n.calls)
	}
}

func kinds(cs []nagCall) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.kind)
	}
	return out
}

// A reply starts a new Waiting period (Supervisor.Report sets a fresh
// WaitingSince and clears the nag state): no immediate nag.
func TestIdleLadder_ReplyResetsLadder(t *testing.T) {
	start := time.Unix(100_000, 0)
	inst := personal("p1", start.Add(10*time.Hour)) // re-entered Waiting after a reply; nags cleared
	n := &fakeNagger{}
	e, _, _, setNow := ladderKit(jam.RoleAllocation{IdleAfter: time.Hour, NagEvery: time.Hour}, n, &fakeReaper{}, inst)
	setNow(start.Add(10*time.Hour + 30*time.Minute))
	e.tick(context.Background())
	if len(n.calls) != 0 {
		t.Fatalf("nagged right after a reply reset the ladder: %+v", n.calls)
	}
}

// A reply pending this tick wakes the cove — it is not nagged or reclaimed.
func TestIdleLadder_PendingReplyWakesInsteadOfNagging(t *testing.T) {
	start := time.Unix(100_000, 0)
	inst := personal("p1", start)
	inst.Phase = jam.PhaseLive
	inst.WaitSeq = 5
	n := &fakeNagger{}
	reap := &fakeReaper{}
	e, _, _, setNow := ladderKit(jam.RoleAllocation{IdleAfter: time.Hour, ReclaimAfter: 2 * time.Hour}, n, reap, inst)
	e.inbox = &fakeInbox{byActor: map[string][]intercom.Squawk{"p1": {extInbound("p1", 6, "id-6")}}}
	wake := &fakeWaker{}
	e.wake = wake
	setNow(start.Add(3 * time.Hour))
	e.tick(context.Background())
	if len(n.calls) != 0 || len(reap.down) != 0 || !contains(wake.woke, "p1") {
		t.Fatalf("want wake only; calls=%+v down=%v woke=%v", n.calls, reap.down, wake.woke)
	}
}

func TestIdleLadder_ReclaimNoticeThenTeardown(t *testing.T) {
	start := time.Unix(100_000, 0)
	var events []string
	n := &fakeNagger{log: &events}
	reap := &orderedReaper{log: &events}
	e, _, _, setNow := ladderKit(jam.RoleAllocation{IdleAfter: time.Hour, ReclaimAfter: 72 * time.Hour}, n, reap, personal("p1", start))
	setNow(start.Add(72*time.Hour - time.Second))
	e.tick(context.Background())
	if len(reap.down) != 0 {
		t.Fatalf("reclaimed before reclaim-after: %v", reap.down)
	}
	setNow(start.Add(72 * time.Hour))
	e.tick(context.Background())
	if len(events) != 2 || events[0] != "notice:p1" || events[1] != "teardown:p1" {
		t.Fatalf("want the notice then teardown; events=%v", events)
	}
	last := n.calls[len(n.calls)-1]
	if last != (nagCall{"reclaimed", "p1", 72 * time.Hour}) {
		t.Fatalf("reclaim notice = %+v", last)
	}
}

// A failed nag is logged and retried next tick; it never tears the session down
// and records no nag.
func TestIdleLadder_FailedNagRetriedNeverTearsDown(t *testing.T) {
	start := time.Unix(100_000, 0)
	n := &fakeNagger{fail: errors.New("log unavailable")}
	reap := &fakeReaper{}
	e, _, rec, setNow := ladderKit(jam.RoleAllocation{IdleAfter: time.Hour}, n, reap, personal("p1", start))
	setNow(start.Add(2 * time.Hour))
	e.tick(context.Background())
	if len(reap.down) != 0 || len(rec.at) != 0 {
		t.Fatalf("failed nag: down=%v recorded=%v", reap.down, rec.at)
	}
	n.fail = nil
	e.tick(context.Background())
	if len(n.calls) != 1 || len(rec.at["p1"]) != 1 {
		t.Fatalf("want the nag retried next tick; calls=%+v recorded=%v", n.calls, rec.at)
	}
}

// A failed reclaim notice is retried next tick rather than reclaiming the
// session silently.
func TestIdleLadder_FailedReclaimNoticeDefersReclaim(t *testing.T) {
	start := time.Unix(100_000, 0)
	n := &fakeNagger{fail: errors.New("log unavailable")}
	reap := &fakeReaper{}
	e, _, _, setNow := ladderKit(jam.RoleAllocation{ReclaimAfter: time.Hour}, n, reap, personal("p1", start))
	setNow(start.Add(2 * time.Hour))
	e.tick(context.Background())
	if len(reap.down) != 0 {
		t.Fatalf("reclaimed without delivering the notice: %v", reap.down)
	}
	n.fail = nil
	e.tick(context.Background())
	if !contains(reap.down, "p1") {
		t.Fatalf("want reclaim once the notice lands; down=%v", reap.down)
	}
}

// With no nagger (no intercom log) there are no nags or notices, but a
// configured reclaim still happens.
func TestIdleLadder_NilNagger(t *testing.T) {
	start := time.Unix(100_000, 0)
	reap := &fakeReaper{}
	e, _, rec, setNow := ladderKit(jam.RoleAllocation{IdleAfter: time.Hour, ReclaimAfter: 3 * time.Hour}, nil, reap, personal("p1", start))
	setNow(start.Add(2 * time.Hour))
	e.tick(context.Background()) // past idle-after: would nag, but no nagger
	if len(rec.at) != 0 || len(reap.down) != 0 {
		t.Fatalf("nil nagger: recorded=%v down=%v", rec.at, reap.down)
	}
	setNow(start.Add(3 * time.Hour))
	e.tick(context.Background())
	if !contains(reap.down, "p1") {
		t.Fatalf("nil nagger must still reclaim; down=%v", reap.down)
	}
}

// Ephemeral coves are untouched by the ladder: no nags, and no teardown for
// waiting.
func TestIdleLadder_EphemeralUnaffected(t *testing.T) {
	start := time.Unix(100_000, 0)
	eph := jam.Instance{ActorID: "e1", Project: "acme", Role: "pair", Unit: "AET-1", Phase: jam.PhaseIdled, Activity: jam.ActivityWaiting, WaitingSince: start}
	n := &fakeNagger{}
	reap := &fakeReaper{}
	e, _, rec, setNow := ladderKit(jam.RoleAllocation{IdleAfter: time.Second, ReclaimAfter: time.Hour}, n, reap, eph)
	e.cfg.MaxWait = 100 * time.Hour
	setNow(start.Add(10 * time.Hour)) // past idle-after and reclaim-after, within wait-max
	e.tick(context.Background())
	if len(n.calls) != 0 || len(rec.at) != 0 || len(reap.down) != 0 {
		t.Fatalf("ephemeral touched by the ladder: calls=%+v recorded=%v down=%v", n.calls, rec.at, reap.down)
	}
	setNow(start.Add(101 * time.Hour))
	e.tick(context.Background())
	if len(reap.down) != 0 || len(n.calls) != 0 {
		t.Fatalf("ephemeral must be left alone; down=%v calls=%+v", reap.down, n.calls)
	}
}

// A standing session is resident like a personal one: past wait-max it is not
// torn down (still idled), and it gets no idle-ladder nags or reclaim — it has
// no owner to nag.
func TestTick_StandingSessionResident_NoLadder(t *testing.T) {
	start := time.Unix(100_000, 0)
	st := jam.Instance{
		ActorID: "standing-acme-pair-bot", Project: "acme", Role: "pair", Name: "bot",
		SessionKind: jam.SessionKindStanding,
		Phase:       jam.PhaseLive, Activity: jam.ActivityWaiting, WaitingSince: start,
	}
	n := &fakeNagger{}
	reap := &fakeReaper{}
	e, _, rec, setNow := ladderKit(jam.RoleAllocation{IdleAfter: time.Second, NagEvery: time.Second, ReclaimAfter: time.Minute}, n, reap, st)
	idler := &fakeIdler{}
	e.idler = idler
	setNow(start.Add(100 * time.Hour)) // far past wait-max (1m), idle-after and reclaim-after
	e.tick(context.Background())
	if len(reap.down) != 0 {
		t.Fatalf("standing session torn down for waiting: %v", reap.down)
	}
	if len(n.calls) != 0 || len(rec.at) != 0 {
		t.Fatalf("standing session nagged: calls=%+v recorded=%v", n.calls, rec.at)
	}
	if !contains(idler.idled, st.ActorID) {
		t.Fatalf("standing session past warm-timeout must still be idled; idled=%v", idler.idled)
	}
}

// --- reply-to-act on nags: an owner's keep/release reply to a nag ---

// nagID is the id of one of actor's nags (as the nagger stamps it).
func nagID(actor string) string { return jam.NagMessageID(actor, time.Unix(50_000, 7)) }

// reply is an external reply from `from` to cove, replying to replyTo.
func reply(cove string, seq int64, from, replyTo, body string) intercom.Squawk {
	return intercom.Squawk{
		Seq: seq, ID: "in:github:r" + body, ReplyTo: replyTo, Body: body,
		From: ident.ID("human:" + from),
	}
}

// failingReaper fails the first `fails` teardowns, then succeeds.
type failingReaper struct {
	fakeReaper
	fails, calls int
}

func (f *failingReaper) Teardown(ctx context.Context, a string) error {
	f.calls++
	if f.calls <= f.fails {
		return errors.New("launcher unavailable")
	}
	return f.fakeReaper.Teardown(ctx, a)
}

// cmdKit wires a ladder engine holding one Waiting personal session p1 (owner
// alice, WaitSeq 5, Idled unless phase says otherwise) whose inbox holds msgs.
type cmdKit struct {
	e     *Engine
	reg   *fakeReg
	rec   *fakeNagRecorder
	n     *fakeNagger
	wake  *fakeWaker
	idler *fakeIdler
	inbox *fakeInbox
	now   time.Time
}

func newCmdKit(t *testing.T, reap Reaper, inst jam.Instance, msgs ...intercom.Squawk) *cmdKit {
	t.Helper()
	k := &cmdKit{n: &fakeNagger{}, wake: &fakeWaker{}, idler: &fakeIdler{}, now: time.Unix(200_000, 0)}
	k.e, k.reg, k.rec, _ = ladderKit(jam.RoleAllocation{IdleAfter: 2 * time.Hour, NagEvery: time.Hour}, k.n, reap, inst)
	k.inbox = &fakeInbox{byActor: map[string][]intercom.Squawk{inst.ActorID: msgs}}
	k.e.inbox, k.e.wake, k.e.idler = k.inbox, k.wake, k.idler
	k.e.now = func() time.Time { return k.now }
	return k
}

func waitingPersonal() jam.Instance {
	inst := personal("p1", time.Unix(199_000, 0)) // idle 1000s: under idle-after, so no nag this tick
	inst.WaitSeq = 5
	inst.LastNagAt = time.Unix(199_500, 0)
	inst.Nags = 1
	return inst
}

// woke reports whether the cove was woken this tick (a Live cove is woken, an
// Idled one resumed).
func (k *cmdKit) woke(id string) bool {
	return contains(k.wake.woke, id) || contains(k.idler.resumed, id)
}

func TestReplyToAct_OwnerReleaseTearsDownAndNotifies(t *testing.T) {
	var events []string
	reap := &orderedReaper{log: &events}
	k := newCmdKit(t, reap, waitingPersonal(), reply("p1", 6, "alice", nagID("p1"), "release"))
	k.n.log = &events
	k.e.tick(context.Background())
	if len(events) != 2 || events[0] != "teardown:p1" || events[1] != "released:p1" {
		t.Fatalf("want teardown then the released notice; events=%v", events)
	}
	if k.woke("p1") || len(k.rec.kept) != 0 {
		t.Fatalf("release must not wake or keep: woke=%v resumed=%v kept=%+v", k.wake.woke, k.idler.resumed, k.rec.kept)
	}
}

func TestReplyToAct_CommandWordsNormalized(t *testing.T) {
	for _, tc := range []struct {
		body string
		cmd  string // "release" | "keep"
	}{
		{"Release!", "release"}, {" keep. ", "keep"}, {"KEEP", "keep"}, {"release\n", "release"}, {"Keep!!", "keep"},
	} {
		t.Run(tc.body, func(t *testing.T) {
			reap := &fakeReaper{}
			k := newCmdKit(t, reap, waitingPersonal(), reply("p1", 6, "alice", nagID("p1"), tc.body))
			k.e.tick(context.Background())
			if k.woke("p1") {
				t.Fatalf("%q must be a command, not wake", tc.body)
			}
			if got := contains(reap.down, "p1"); got != (tc.cmd == "release") {
				t.Fatalf("%q: torn down = %v", tc.body, got)
			}
			if got := len(k.rec.kept) == 1; got != (tc.cmd == "keep") {
				t.Fatalf("%q: kept = %+v", tc.body, k.rec.kept)
			}
		})
	}
}

func TestReplyToAct_KeepRestartsIdleClockWithoutWaking(t *testing.T) {
	reap := &fakeReaper{}
	k := newCmdKit(t, reap, waitingPersonal(),
		reply("p1", 6, "alice", nagID("p1"), "keep"),
		reply("p1", 8, "alice", nagID("p1"), "keep"))
	k.e.tick(context.Background())
	if len(k.rec.kept) != 1 || k.rec.kept[0] != (keepCall{"p1", 8, k.now}) {
		t.Fatalf("want KeepWaiting(p1, 8, now); kept=%+v", k.rec.kept)
	}
	got := k.reg.insts[0]
	if got.WaitSeq != 8 || !got.WaitingSince.Equal(k.now) || got.Nags != 0 || !got.LastNagAt.IsZero() {
		t.Fatalf("ladder not reset: %+v", got)
	}
	if len(k.n.calls) != 1 || k.n.calls[0] != (nagCall{"kept", "p1", 2 * time.Hour}) {
		t.Fatalf("want one kept notice naming the next reminder (idle-after); calls=%+v", k.n.calls)
	}
	if k.woke("p1") || len(reap.down) != 0 {
		t.Fatalf("keep must not wake or tear down: woke=%v resumed=%v down=%v", k.wake.woke, k.idler.resumed, reap.down)
	}
	if got.Phase != jam.PhaseIdled {
		t.Fatalf("an Idled session stays paused after keep: %v", got.Phase)
	}
}

func TestReplyToAct_KeepNotRetriggeredNextTick(t *testing.T) {
	k := newCmdKit(t, &fakeReaper{}, waitingPersonal(), reply("p1", 6, "alice", nagID("p1"), "keep"))
	k.e.tick(context.Background())
	k.now = k.now.Add(time.Minute)
	k.e.tick(context.Background())
	if len(k.rec.kept) != 1 || len(k.n.calls) != 1 || k.woke("p1") {
		t.Fatalf("keep processed more than once: kept=%+v calls=%+v woke=%v", k.rec.kept, k.n.calls, k.wake.woke)
	}
}

func TestReplyToAct_KeepThenNextNagAfterIdleAfter(t *testing.T) {
	k := newCmdKit(t, &fakeReaper{}, waitingPersonal(), reply("p1", 6, "alice", nagID("p1"), "keep"))
	k.e.tick(context.Background())
	kept := k.now
	k.now = kept.Add(2*time.Hour - time.Second)
	k.e.tick(context.Background())
	if kinds(k.n.calls)[len(k.n.calls)-1] != "kept" {
		t.Fatalf("nagged before idle-after from the keep: %+v", k.n.calls)
	}
	k.now = kept.Add(2 * time.Hour)
	k.e.tick(context.Background())
	if last := k.n.calls[len(k.n.calls)-1]; last != (nagCall{"nag", "p1", 2 * time.Hour}) {
		t.Fatalf("want the next nag idle-after from the keep; calls=%+v", k.n.calls)
	}
}

func TestReplyToAct_NotACommand_Wakes(t *testing.T) {
	for name, m := range map[string]intercom.Squawk{
		"keep not replying to a nag":      reply("p1", 6, "alice", "00000000-some-cove-msg", "keep"),
		"keep replying to nothing":        reply("p1", 6, "alice", "", "keep"),
		"release from a non-owner":        reply("p1", 6, "mallory", nagID("p1"), "release"),
		"release by display name only":    reply("p1", 6, "Alice", nagID("p1"), "release"),
		"release replying to another nag": reply("p1", 6, "alice", nagID("p1x"), "release"),
		"release in a sentence":           reply("p1", 6, "alice", nagID("p1"), "release it please"),
	} {
		t.Run(name, func(t *testing.T) {
			reap := &fakeReaper{}
			k := newCmdKit(t, reap, waitingPersonal(), m)
			k.e.tick(context.Background())
			if !k.woke("p1") {
				t.Fatal("an ordinary reply must wake")
			}
			if len(reap.down) != 0 || len(k.rec.kept) != 0 || len(k.n.calls) != 0 {
				t.Fatalf("an ordinary reply must not act: down=%v kept=%+v calls=%+v", reap.down, k.rec.kept, k.n.calls)
			}
		})
	}
}

func TestReplyToAct_KeepWithOtherTextWakes(t *testing.T) {
	reap := &fakeReaper{}
	k := newCmdKit(t, reap, waitingPersonal(),
		reply("p1", 6, "alice", nagID("p1"), "keep"),
		reply("p1", 7, "alice", "", "actually, try the other branch"))
	k.e.tick(context.Background())
	if !k.woke("p1") || len(k.rec.kept) != 0 || len(reap.down) != 0 {
		t.Fatalf("keep + other text must wake only: woke=%v kept=%+v down=%v", k.woke("p1"), k.rec.kept, reap.down)
	}
}

func TestReplyToAct_ReleaseWinsOverOtherText(t *testing.T) {
	reap := &fakeReaper{}
	k := newCmdKit(t, reap, waitingPersonal(),
		reply("p1", 6, "alice", "", "one more thing"),
		reply("p1", 7, "alice", nagID("p1"), "keep"),
		reply("p1", 8, "alice", nagID("p1"), "release"))
	k.e.tick(context.Background())
	if !contains(reap.down, "p1") || k.woke("p1") || len(k.rec.kept) != 0 {
		t.Fatalf("release + other text must release: down=%v woke=%v kept=%+v", reap.down, k.woke("p1"), k.rec.kept)
	}
}

func TestReplyToAct_FailedTeardownRetriedNextTick(t *testing.T) {
	reap := &failingReaper{fails: 1}
	k := newCmdKit(t, reap, waitingPersonal(), reply("p1", 6, "alice", nagID("p1"), "release"))
	k.e.tick(context.Background())
	if len(reap.down) != 0 || k.woke("p1") || len(k.n.calls) != 0 {
		t.Fatalf("a failed teardown must not wake or notify: down=%v woke=%v calls=%+v", reap.down, k.woke("p1"), k.n.calls)
	}
	k.e.tick(context.Background())
	if !contains(reap.down, "p1") || len(k.n.calls) != 1 || k.n.calls[0].kind != "released" {
		t.Fatalf("want the release retried next tick; down=%v calls=%+v", reap.down, k.n.calls)
	}
}

func TestReplyToAct_FailedNotifyDoesNotUndo(t *testing.T) {
	t.Run("release", func(t *testing.T) {
		reap := &fakeReaper{}
		k := newCmdKit(t, reap, waitingPersonal(), reply("p1", 6, "alice", nagID("p1"), "release"))
		k.n.fail = errors.New("log unavailable")
		k.e.tick(context.Background())
		if !contains(reap.down, "p1") || k.woke("p1") {
			t.Fatalf("release stands despite a failed notice: down=%v woke=%v", reap.down, k.woke("p1"))
		}
	})
	t.Run("keep", func(t *testing.T) {
		k := newCmdKit(t, &fakeReaper{}, waitingPersonal(), reply("p1", 6, "alice", nagID("p1"), "keep"))
		k.n.fail = errors.New("log unavailable")
		k.e.tick(context.Background())
		if len(k.rec.kept) != 1 || k.woke("p1") {
			t.Fatalf("keep stands despite a failed notice: kept=%+v woke=%v", k.rec.kept, k.woke("p1"))
		}
		k.e.tick(context.Background())
		if len(k.rec.kept) != 1 {
			t.Fatalf("a failed notice must not re-run keep: kept=%+v", k.rec.kept)
		}
	})
}

// Only personal sessions act on commands: a standing or ephemeral session's
// "release" (even one shaped like a reply to its nag) wakes it as today.
func TestReplyToAct_NonPersonalWakes(t *testing.T) {
	for _, kind := range []string{jam.SessionKindStanding, ""} {
		t.Run("kind="+kind, func(t *testing.T) {
			inst := waitingPersonal()
			inst.SessionKind = kind
			reap := &fakeReaper{}
			k := newCmdKit(t, reap, inst, reply("p1", 6, "alice", nagID("p1"), "release"))
			k.e.cfg.MaxWait = 1000 * time.Hour
			k.e.tick(context.Background())
			if !k.woke("p1") || len(reap.down) != 0 || len(k.rec.kept) != 0 {
				t.Fatalf("want wake only: woke=%v down=%v kept=%+v", k.woke("p1"), reap.down, k.rec.kept)
			}
		})
	}
}

// fakeCursor records SetWaitSeq calls and applies them to a fakeReg.
type fakeCursor struct {
	reg *fakeReg
	set map[string]int64
}

func (f *fakeCursor) SetWaitSeq(actorID string, seq int64) error {
	if f.set == nil {
		f.set = map[string]int64{}
	}
	f.set[actorID] = seq
	for i := range f.reg.insts {
		if f.reg.insts[i].ActorID == actorID {
			f.reg.insts[i].WaitSeq = seq
		}
	}
	return nil
}

// A reply to a Running cove (its agent holding a live episode open for a
// background task, or mid-turn) must Wake it — the cove delivers the Wake into
// the live process or coalesces it — and advance its baseline past the reply so
// the next tick does not Wake again. It is never paused or reaped for it.
func TestTick_ReplyToRunningCoveWakesOnceAndAdvancesBaseline(t *testing.T) {
	reg := &fakeReg{insts: []jam.Instance{
		{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityRunning, SessionKind: jam.SessionKindPersonal, Owner: "alice", WaitSeq: 5},
	}}
	inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{
		"a1": {extInbound("a1", 6, "id-6"), extInbound("a1", 8, "id-8")},
	}}
	wake, reap, idler := &fakeWaker{}, &fakeReaper{}, &fakeIdler{}
	cur := &fakeCursor{reg: reg}
	e := New(reg, wake, reap, idler, inbox, Config{MaxWait: time.Minute, WarmTimeout: time.Second}, nil)
	e.SetRunningWake(cur)
	e.now = func() time.Time { return time.Unix(2000, 0) }

	e.tick(context.Background())
	if len(wake.woke) != 1 || wake.woke[0] != "a1" {
		t.Fatalf("a reply to a Running cove must Wake it once, got wake=%v", wake.woke)
	}
	if rs := wake.reasons[0]; len(rs) != 1 || rs[0].Kind != jam.WakeSquawk {
		t.Fatalf("a reply wake carries the squawk reason, got %v", rs)
	}
	if cur.set["a1"] != 8 {
		t.Fatalf("baseline advanced to %d, want 8 (the latest reply woken for)", cur.set["a1"])
	}
	e.tick(context.Background())
	if len(wake.woke) != 1 {
		t.Fatalf("an already-woken reply must not Wake again, got wake=%v", wake.woke)
	}
	if len(idler.idled) != 0 || len(reap.down) != 0 {
		t.Errorf("a Running cove is never paused or reaped, got idle=%v teardown=%v", idler.idled, reap.down)
	}
}

// Without SetRunningWake (no cursor to advance), Running coves are left alone.
func TestTick_RunningCoveIgnoredWithoutCursor(t *testing.T) {
	reg := &fakeReg{insts: []jam.Instance{
		{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityRunning, WaitSeq: 5},
	}}
	inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{"a1": {extInbound("a1", 6, "id-6")}}}
	wake := &fakeWaker{}
	e := New(reg, wake, &fakeReaper{}, &fakeIdler{}, inbox, Config{MaxWait: time.Minute, WarmTimeout: time.Second}, nil)
	e.tick(context.Background())
	if len(wake.woke) != 0 {
		t.Fatalf("no cursor: Running coves must not be woken, got %v", wake.woke)
	}
}

func TestTick_ReplyToHoldingCoveWakesWithSquawkReason(t *testing.T) {
	reg := &fakeReg{insts: []jam.Instance{
		{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityHolding, SessionKind: jam.SessionKindStanding, WaitSeq: 5},
	}}
	inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{"a1": {extInbound("a1", 6, "id-6")}}}
	wake := &fakeWaker{}
	cur := &fakeCursor{reg: reg}
	e := New(reg, wake, &fakeReaper{}, &fakeIdler{}, inbox, Config{MaxWait: time.Minute, WarmTimeout: time.Second}, nil)
	e.SetRunningWake(cur)
	e.now = func() time.Time { return time.Unix(2000, 0) }
	e.tick(context.Background())
	if len(wake.woke) != 1 || len(wake.reasons[0]) != 1 || wake.reasons[0][0].Kind != jam.WakeSquawk {
		t.Fatalf("want one squawk wake, got woke=%v reasons=%v", wake.woke, wake.reasons)
	}
	if cur.set["a1"] != 6 {
		t.Fatalf("baseline = %d, want 6", cur.set["a1"])
	}
}

func TestTick_HoldingCoveNeverPausedOrReaped(t *testing.T) {
	reg := &fakeReg{insts: []jam.Instance{
		{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityHolding, SessionKind: "", // a ticket (non-resident) session: wait-max would reap it if it were waiting
			WaitingSince: time.Unix(0, 0)}, // stale stamp from an earlier wait must not matter
	}}
	reap, idler := &fakeReaper{}, &fakeIdler{}
	e := New(reg, &fakeWaker{}, reap, idler, &fakeInbox{}, Config{MaxWait: time.Minute, WarmTimeout: time.Second}, nil)
	e.SetRunningWake(&fakeCursor{reg: reg})
	e.now = func() time.Time { return time.Unix(100000, 0) }
	e.tick(context.Background())
	if len(reap.down) != 0 || len(idler.idled) != 0 {
		t.Fatalf("holding cove paused/reaped: teardown=%v idle=%v", reap.down, idler.idled)
	}
}

type fakeEnder struct{ ended []string }

func (f *fakeEnder) NotifyEnded(_ context.Context, inst jam.Instance, reason string) error {
	f.ended = append(f.ended, inst.ActorID+":"+reason)
	return nil
}

// turnEndEngine builds an engine with the turn-end hooks on, at now=10000s.
func turnEndEngine(insts []jam.Instance, inbox Inbox, roles fakeRoles) (*Engine, *fakeWaker, *fakeReaper, *fakeIdler, *fakeEnder) {
	reg := &fakeReg{insts: insts}
	wake, reap, idler, ender := &fakeWaker{}, &fakeReaper{reg: reg}, &fakeIdler{}, &fakeEnder{}
	if inbox == nil {
		inbox = &fakeInbox{}
	}
	e := New(reg, wake, reap, idler, inbox, Config{MaxWait: time.Hour, WarmTimeout: 24 * time.Hour}, nil)
	e.SetRunningWake(&fakeCursor{reg: reg})
	e.SetTurnEnd(roles, ender, &fakeAlarms{reg: reg})
	e.now = func() time.Time { return time.Unix(10000, 0) }
	return e, wake, reap, idler, ender
}

func TestTick_EndRequestedWaitingTornDownAndNotified(t *testing.T) {
	e, wake, reap, _, ender := turnEndEngine([]jam.Instance{{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting,
		SessionKind: jam.SessionKindPersonal, Owner: "alice", WaitingSince: time.Unix(9990, 0),
		EndRequested: &jam.EndRequest{Reason: "wrapped up"}}}, nil, nil)
	e.tick(context.Background())
	if len(reap.down) != 1 || len(ender.ended) != 1 || ender.ended[0] != "a1:wrapped up" || len(wake.woke) != 0 {
		t.Fatalf("teardown=%v ended=%v woke=%v", reap.down, ender.ended, wake.woke)
	}
}

func TestTick_EndRequestedTornDownOnceNotifiedWhenGone(t *testing.T) {
	e, _, reap, _, ender := turnEndEngine([]jam.Instance{{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting,
		SessionKind: jam.SessionKindPersonal, Owner: "alice", WaitingSince: time.Unix(9990, 0),
		EndRequested: &jam.EndRequest{Reason: "wrapped up"}}}, nil, nil)
	reap.fail = errors.New("manager unreachable")
	for range 3 {
		e.tick(context.Background())
	}
	if len(reap.down) != 1 || len(ender.ended) != 0 {
		t.Fatalf("stuck teardown: teardowns=%v ended=%v; want one teardown from wake-on and no notice", reap.down, ender.ended)
	}
	// The supervisor's reconcile loop finishes the teardown.
	reap.reg.insts = nil
	e.tick(context.Background())
	e.tick(context.Background())
	if len(reap.down) != 1 || len(ender.ended) != 1 || ender.ended[0] != "a1:wrapped up" {
		t.Fatalf("after teardown: teardowns=%v ended=%v; want one notice", reap.down, ender.ended)
	}
}

func TestTick_EndRequestedRaisedAgainUnderSameID(t *testing.T) {
	// A standing session is raised again under its id: one whose teardown
	// wake-on began, then the supervisor finished, comes back before the next
	// tick. The old one is announced, and the new one's own end is torn down.
	e, _, reap, _, ender := turnEndEngine([]jam.Instance{{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting,
		Owner: "alice", RaisedAt: time.Unix(1000, 0), WaitingSince: time.Unix(9990, 0),
		EndRequested: &jam.EndRequest{Reason: "first"}}}, nil, nil)
	reap.fail = errors.New("manager unreachable")
	e.tick(context.Background())
	reap.fail = nil
	reap.reg.insts = []jam.Instance{{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityRunning,
		Owner: "alice", RaisedAt: time.Unix(2000, 0)}}
	e.tick(context.Background())
	if len(reap.down) != 1 || len(ender.ended) != 1 || ender.ended[0] != "a1:first" {
		t.Fatalf("raised again: teardowns=%v ended=%v; want the old one announced, no teardown", reap.down, ender.ended)
	}
	reap.reg.insts[0].Activity, reap.reg.insts[0].WaitingSince = jam.ActivityWaiting, time.Unix(9995, 0)
	reap.reg.insts[0].EndRequested = &jam.EndRequest{Reason: "second"}
	e.tick(context.Background())
	e.tick(context.Background())
	if len(reap.down) != 2 || len(ender.ended) != 2 || ender.ended[1] != "a1:second" {
		t.Fatalf("new one ends: teardowns=%v ended=%v; want one more teardown and its notice", reap.down, ender.ended)
	}
}

func TestTick_EndRequestedRaisedAgainAlreadyEnding(t *testing.T) {
	// The new session under the id has asked to end by the first tick that
	// sees it: both the old one's notice and the new one's teardown happen.
	e, _, reap, _, ender := turnEndEngine([]jam.Instance{{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting,
		Owner: "alice", RaisedAt: time.Unix(1000, 0), WaitingSince: time.Unix(9990, 0),
		EndRequested: &jam.EndRequest{Reason: "first"}}}, nil, nil)
	reap.fail = errors.New("manager unreachable")
	e.tick(context.Background())
	reap.fail = nil
	reap.reg.insts = []jam.Instance{{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting,
		Owner: "alice", RaisedAt: time.Unix(2000, 0), WaitingSince: time.Unix(9995, 0),
		EndRequested: &jam.EndRequest{Reason: "second"}}}
	e.tick(context.Background())
	if len(reap.down) != 2 || len(ender.ended) != 2 || ender.ended[0] != "a1:first" || ender.ended[1] != "a1:second" {
		t.Fatalf("teardowns=%v ended=%v; want both notices and one more teardown", reap.down, ender.ended)
	}
}

func TestTick_EndRequestedTerminatingLeftToSupervisor(t *testing.T) {
	// A session found already terminating (its teardown begun before a Jam
	// restart, or by the supervisor) is not torn down here, and is announced
	// once it is gone.
	e, _, reap, _, ender := turnEndEngine([]jam.Instance{{ActorID: "a1", Phase: jam.PhaseTerminating, Activity: jam.ActivityWaiting,
		Owner: "alice", EndRequested: &jam.EndRequest{Reason: "done"}}}, nil, nil)
	e.tick(context.Background())
	if len(reap.down) != 0 || len(ender.ended) != 0 {
		t.Fatalf("teardowns=%v ended=%v; want neither while terminating", reap.down, ender.ended)
	}
	reap.reg.insts = nil
	e.tick(context.Background())
	if len(ender.ended) != 1 {
		t.Fatalf("ended=%v; want one notice once gone", ender.ended)
	}
}

func TestTick_EndRequestedNeverWoken(t *testing.T) {
	for _, act := range []jam.Activity{jam.ActivityRunning, jam.ActivityHolding} {
		inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{"a1": {extInbound("a1", 6, "id-6")}}}
		e, wake, reap, _, _ := turnEndEngine([]jam.Instance{{ActorID: "a1", Phase: jam.PhaseLive, Activity: act, WaitSeq: 5,
			EndRequested: &jam.EndRequest{Reason: "x"}}}, inbox, nil)
		e.tick(context.Background())
		if len(wake.woke) != 0 || len(reap.down) != 0 {
			t.Fatalf("%s: woke=%v teardown=%v; want neither until it waits", act, wake.woke, reap.down)
		}
	}
}

func TestTick_IdleDeadlineWakes(t *testing.T) {
	e, wake, _, _, _ := turnEndEngine([]jam.Instance{{ActorID: "a1", Project: "p", Role: "r", Phase: jam.PhaseLive,
		Activity: jam.ActivityWaiting, SessionKind: jam.SessionKindStanding, WaitingSince: time.Unix(9000, 0),
		IdleDeadline: time.Unix(9999, 0)}}, nil, fakeRoles{"p/r": {TurnEnd: jam.TurnEndPolicy{IdleTimeout: time.Minute}}})
	e.tick(context.Background())
	if len(wake.woke) != 1 || wake.reasons[0][0].Kind != jam.WakeIdle {
		t.Fatalf("woke=%v reasons=%v", wake.woke, wake.reasons)
	}
}

func TestTick_IdleDeadlineNotYetDue(t *testing.T) {
	e, wake, _, _, _ := turnEndEngine([]jam.Instance{{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting,
		SessionKind: jam.SessionKindStanding, WaitingSince: time.Unix(9000, 0), IdleDeadline: time.Unix(10001, 0)}}, nil, nil)
	e.tick(context.Background())
	if len(wake.woke) != 0 {
		t.Fatalf("woke before the deadline: %v", wake.woke)
	}
}

func TestTick_IdleDeadlineTeardown(t *testing.T) {
	e, wake, reap, _, _ := turnEndEngine([]jam.Instance{{ActorID: "a1", Project: "p", Role: "r", Phase: jam.PhaseLive,
		Activity: jam.ActivityWaiting, WaitingSince: time.Unix(9000, 0), IdleDeadline: time.Unix(9999, 0)}},
		nil, fakeRoles{"p/r": {TurnEnd: jam.TurnEndPolicy{IdleTimeout: time.Minute, OnIdle: jam.OnIdleTeardown}}})
	e.tick(context.Background())
	if len(reap.down) != 1 || len(wake.woke) != 0 {
		t.Fatalf("teardown=%v woke=%v", reap.down, wake.woke)
	}
}

func TestTick_IdleWakeResumesPausedSession(t *testing.T) {
	e, wake, _, idler, _ := turnEndEngine([]jam.Instance{{ActorID: "a1", Phase: jam.PhaseIdled, Activity: jam.ActivityWaiting,
		SessionKind: jam.SessionKindStanding, WaitingSince: time.Unix(9000, 0), IdleDeadline: time.Unix(9999, 0)}}, nil, nil)
	e.tick(context.Background())
	if len(idler.resumed) != 1 || len(wake.woke) != 0 {
		t.Fatalf("resumed=%v woke=%v; want resume now, wake later", idler.resumed, wake.woke)
	}
	// Once resumed (Live again) the still-armed deadline wakes it.
	e.reg.(*fakeReg).insts[0].Phase = jam.PhaseLive
	e.tick(context.Background())
	if len(wake.woke) != 1 || wake.reasons[0][0].Kind != jam.WakeIdle {
		t.Fatalf("after resume: woke=%v reasons=%v", wake.woke, wake.reasons)
	}
}

func TestTick_HoldingIdleWakeButNotTeardown(t *testing.T) {
	roles := fakeRoles{"p/w": {TurnEnd: jam.TurnEndPolicy{IdleTimeout: time.Minute}}, "p/t": {TurnEnd: jam.TurnEndPolicy{IdleTimeout: time.Minute, OnIdle: jam.OnIdleTeardown}}}
	e, wake, reap, _, _ := turnEndEngine([]jam.Instance{
		{ActorID: "w", Project: "p", Role: "w", Phase: jam.PhaseLive, Activity: jam.ActivityHolding, IdleDeadline: time.Unix(9999, 0)},
		{ActorID: "t", Project: "p", Role: "t", Phase: jam.PhaseLive, Activity: jam.ActivityHolding, IdleDeadline: time.Unix(9999, 0)},
	}, nil, roles)
	e.tick(context.Background())
	if len(wake.woke) != 1 || wake.woke[0] != "w" || len(reap.down) != 0 {
		t.Fatalf("woke=%v teardown=%v", wake.woke, reap.down)
	}
}

// A dropped idle wake (no stream yet) must be retried: the deadline stays armed
// until the cove reports Running, so every tick while it is due re-sends.
func TestTick_IdleWakeRetriedUntilRunning(t *testing.T) {
	e, wake, _, _, _ := turnEndEngine([]jam.Instance{{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting,
		SessionKind: jam.SessionKindStanding, WaitingSince: time.Unix(9000, 0), IdleDeadline: time.Unix(9999, 0)}}, nil, nil)
	e.tick(context.Background())
	e.tick(context.Background())
	if len(wake.woke) != 2 {
		t.Fatalf("woke=%v; want the idle wake re-sent while still waiting", wake.woke)
	}
}

// Squawk and idle deadline due together: only squawk wakes, on this tick and
// the next (the reply is still unread until the cove runs).
func TestTick_SquawkBeatsIdleAcrossTicks(t *testing.T) {
	inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{"a1": {extInbound("a1", 6, "id-6")}}}
	e, wake, _, _, _ := turnEndEngine([]jam.Instance{{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting,
		SessionKind: jam.SessionKindStanding, WaitSeq: 5, WaitingSince: time.Unix(9000, 0), IdleDeadline: time.Unix(9999, 0)}}, inbox, nil)
	e.tick(context.Background())
	e.tick(context.Background())
	for i, rs := range wake.reasons {
		if len(rs) != 1 || rs[0].Kind != jam.WakeSquawk {
			t.Fatalf("wake %d reasons=%v; want squawk only", i, rs)
		}
	}
}

// fakeAlarms mirrors Supervisor.FireAlarms on the registry's instances.
type fakeAlarms struct{ reg *fakeReg }

func (f *fakeAlarms) FireAlarms(id string, now time.Time) ([]jam.Alarm, error) {
	for i := range f.reg.insts {
		if f.reg.insts[i].ActorID != id {
			continue
		}
		for j, a := range f.reg.insts[i].Alarms {
			if a.Gate == "" && !a.NextAt.IsZero() && !a.NextAt.After(now) { // gated alarms fire on their gate's verdict
				if a.FiredAt.IsZero() {
					a.FiredAt = now
				}
				a.NextAt = jam.NextAfter(a, time.UTC, now)
				f.reg.insts[i].Alarms[j] = a
			}
		}
		return f.reg.insts[i].Alarms, nil
	}
	return nil, nil
}

var due = time.Unix(9999, 0) // before turnEndEngine's now (10000)

const dueAt = "1970-01-01T02:46:39Z" // == due, a one-shot schedule

func TestTick_AlarmWakesWaiting(t *testing.T) {
	e, wake, _, _, _ := turnEndEngine([]jam.Instance{{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting,
		SessionKind: jam.SessionKindStanding, WaitingSince: time.Unix(9000, 0),
		Alarms: []jam.Alarm{{Name: "nightly", Schedule: dueAt, Note: "backup", NextAt: due}}}}, nil, nil)
	e.tick(context.Background())
	if len(wake.woke) != 1 || len(wake.reasons[0]) != 1 || wake.reasons[0][0] != (jam.WakeReason{Kind: jam.WakeAlarm, Alarm: "nightly", Note: "backup"}) {
		t.Fatalf("woke=%v reasons=%v", wake.woke, wake.reasons)
	}
}

func TestTick_FiredAlarmResentUntilRunning(t *testing.T) {
	e, wake, _, _, _ := turnEndEngine([]jam.Instance{{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting,
		SessionKind: jam.SessionKindStanding, WaitingSince: time.Unix(9000, 0),
		Alarms: []jam.Alarm{{Name: "x", Schedule: dueAt, NextAt: due}}}}, nil, nil)
	e.tick(context.Background())
	e.tick(context.Background())
	if len(wake.woke) != 2 {
		t.Fatalf("woke=%v; want the alarm wake re-sent while still waiting", wake.woke)
	}
}

func TestTick_AlarmHeldWhileRunning(t *testing.T) {
	e, wake, _, _, _ := turnEndEngine([]jam.Instance{{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityRunning,
		Alarms: []jam.Alarm{{Name: "x", Schedule: "@hourly", NextAt: due}}}}, nil, nil)
	e.tick(context.Background())
	if len(wake.woke) != 0 || !e.reg.(*fakeReg).insts[0].Alarms[0].FiredAt.IsZero() {
		t.Fatalf("fired while running: woke=%v alarms=%+v", wake.woke, e.reg.(*fakeReg).insts[0].Alarms)
	}
}

func TestTick_AlarmAndSquawkOneWake(t *testing.T) {
	inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{"a1": {extInbound("a1", 6, "id-6")}}}
	e, wake, _, _, _ := turnEndEngine([]jam.Instance{{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting,
		SessionKind: jam.SessionKindStanding, WaitSeq: 5, WaitingSince: time.Unix(9000, 0),
		Alarms: []jam.Alarm{{Name: "x", Note: "n", Schedule: "@hourly", NextAt: due}}}}, inbox, nil)
	e.tick(context.Background())
	if len(wake.woke) != 1 || len(wake.reasons[0]) != 2 || wake.reasons[0][0].Kind != jam.WakeSquawk || wake.reasons[0][1].Alarm != "x" {
		t.Fatalf("woke=%v reasons=%v; want one wake with squawk then the alarm", wake.woke, wake.reasons)
	}
}

func TestTick_AlarmWakesHolding(t *testing.T) {
	e, wake, _, _, _ := turnEndEngine([]jam.Instance{{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityHolding,
		Alarms: []jam.Alarm{{Name: "x", Schedule: "@hourly", NextAt: due}}}}, nil, nil)
	e.tick(context.Background())
	if len(wake.woke) != 1 || wake.reasons[0][0].Kind != jam.WakeAlarm {
		t.Fatalf("woke=%v reasons=%v", wake.woke, wake.reasons)
	}
}

func TestTick_AlarmResumesPausedThenWakes(t *testing.T) {
	e, wake, _, idler, _ := turnEndEngine([]jam.Instance{{ActorID: "a1", Phase: jam.PhaseIdled, Activity: jam.ActivityWaiting,
		SessionKind: jam.SessionKindStanding, WaitingSince: time.Unix(9000, 0),
		Alarms: []jam.Alarm{{Name: "x", Schedule: "@hourly", NextAt: due}}}}, nil, nil)
	e.tick(context.Background())
	if len(idler.resumed) != 1 || len(wake.woke) != 0 {
		t.Fatalf("resumed=%v woke=%v", idler.resumed, wake.woke)
	}
	e.reg.(*fakeReg).insts[0].Phase = jam.PhaseLive
	e.tick(context.Background())
	if len(wake.woke) != 1 || wake.reasons[0][0].Alarm != "x" {
		t.Fatalf("after resume: woke=%v reasons=%v", wake.woke, wake.reasons)
	}
}

func TestTick_AlarmBeatsIdle(t *testing.T) {
	e, wake, _, _, _ := turnEndEngine([]jam.Instance{{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting,
		SessionKind: jam.SessionKindStanding, WaitingSince: time.Unix(9000, 0), IdleDeadline: due,
		Alarms: []jam.Alarm{{Name: "x", Schedule: "@hourly", NextAt: due}}}}, nil, nil)
	e.tick(context.Background())
	if len(wake.woke) != 1 {
		t.Fatalf("woke=%v", wake.woke)
	}
	for _, r := range wake.reasons[0] {
		if r.Kind == jam.WakeIdle {
			t.Fatalf("idle wake alongside a fired alarm: %v", wake.reasons)
		}
	}
}

// An alarm is a wake condition: a due alarm wakes a long-waiting session,
// and nothing is reaped for waiting.
func TestTick_LongWaitingAlarmsWake(t *testing.T) {
	old := time.Unix(10000-7200, 0) // waited 2h > MaxWait 1h; non-resident
	e, wake, reap, _, _ := turnEndEngine([]jam.Instance{
		{ActorID: "later", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, WaitingSince: old,
			Alarms: []jam.Alarm{{Name: "x", Schedule: "@daily", NextAt: time.Unix(50000, 0)}}},
		{ActorID: "due", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, WaitingSince: old,
			Alarms: []jam.Alarm{{Name: "y", Schedule: dueAt, NextAt: due}}},
		{ActorID: "none", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, WaitingSince: old},
	}, nil, nil)
	e.tick(context.Background())
	if len(reap.down) != 0 {
		t.Fatalf("teardown=%v; want none", reap.down)
	}
	if len(wake.woke) != 1 || wake.woke[0] != "due" {
		t.Fatalf("woke=%v; want the due alarm to wake", wake.woke)
	}
}

// fakeGates mirrors Supervisor.StartGate/ResolveGate on the registry and
// records the gates run (attach.Server.RunGate).
type fakeGates struct {
	reg          *fakeReg
	disconnected bool
	ran          []string // "actor/alarm/command"
	resolved     []jam.GateOutcome
}

func (f *fakeGates) alarm(id, name string) *jam.Alarm {
	for i := range f.reg.insts {
		if f.reg.insts[i].ActorID == id {
			for j := range f.reg.insts[i].Alarms {
				if f.reg.insts[i].Alarms[j].Name == name {
					return &f.reg.insts[i].Alarms[j]
				}
			}
		}
	}
	return nil
}

func (f *fakeGates) StartGate(id, name, runID string, now time.Time) (jam.Alarm, bool, error) {
	a := f.alarm(id, name)
	if a == nil || a.GateRun != nil {
		return jam.Alarm{}, false, nil
	}
	a.GateRun = &jam.GateRun{RunID: runID, StartedAt: now}
	return *a, true, nil
}

func (f *fakeGates) ResolveGate(id, runID string, o jam.GateOutcome) error {
	f.resolved = append(f.resolved, o)
	for i := range f.reg.insts {
		for j := range f.reg.insts[i].Alarms {
			a := &f.reg.insts[i].Alarms[j]
			if a.GateRun == nil || a.GateRun.RunID != runID {
				continue
			}
			a.GateRun = nil
			switch o.Verdict() {
			case jam.GatePass:
				a.FiredAt, a.FireKind, a.FireDetail = o.At, jam.WakeAlarm, o.Output
			case jam.GateFailed:
				a.FiredAt, a.FireKind, a.FireDetail = o.At, jam.WakeGateFailed, "failed: timed out"
			}
		}
	}
	return nil
}

func (f *fakeGates) Connected(string) bool { return !f.disconnected }

func (f *fakeGates) RunGate(id, runID, alarm, command string, _ time.Duration) {
	f.ran = append(f.ran, id+"/"+alarm+"/"+command)
}

func gateEngine(inst jam.Instance) (*Engine, *fakeWaker, *fakeIdler, *fakeGates) {
	e, wake, _, idler, _ := turnEndEngine([]jam.Instance{inst}, nil, nil)
	g := &fakeGates{reg: e.reg.(*fakeReg)}
	e.SetGates(g, g)
	return e, wake, idler, g
}

func gatedInst(phase jam.Phase, act jam.Activity) jam.Instance {
	return jam.Instance{ActorID: "a1", Phase: phase, Activity: act, SessionKind: jam.SessionKindStanding, WaitingSince: time.Unix(9000, 0),
		Alarms: []jam.Alarm{{Name: "ci", Schedule: "*/5 * * * *", Note: "CI changed", Gate: "gh run view", NextAt: due}}}
}

func TestTick_GateRunsWhenDue(t *testing.T) {
	e, wake, _, g := gateEngine(gatedInst(jam.PhaseLive, jam.ActivityWaiting))
	e.tick(context.Background())
	if len(g.ran) != 1 || g.ran[0] != "a1/ci/gh run view" || len(wake.woke) != 0 {
		t.Fatalf("ran=%v woke=%v", g.ran, wake.woke)
	}
}

func TestTick_GatePassWakesWithOutput(t *testing.T) {
	e, wake, _, g := gateEngine(gatedInst(jam.PhaseLive, jam.ActivityWaiting))
	e.tick(context.Background())
	_ = g.ResolveGate("a1", g.alarm("a1", "ci").GateRun.RunID, jam.GateOutcome{At: time.Unix(10000, 0), Exit: 0, Output: "green"})
	e.tick(context.Background())
	if len(wake.woke) != 1 || wake.reasons[0][0] != (jam.WakeReason{Kind: jam.WakeAlarm, Alarm: "ci", Note: "CI changed", Detail: "green"}) {
		t.Fatalf("woke=%v reasons=%v", wake.woke, wake.reasons)
	}
}

func TestTick_GateFailureWakesGateFailed(t *testing.T) {
	e, wake, _, g := gateEngine(gatedInst(jam.PhaseLive, jam.ActivityWaiting))
	e.tick(context.Background())
	_ = g.ResolveGate("a1", g.alarm("a1", "ci").GateRun.RunID, jam.GateOutcome{At: time.Unix(10000, 0), Exit: -1, TimedOut: true})
	e.tick(context.Background())
	if len(wake.woke) != 1 || wake.reasons[0][0].Kind != jam.WakeGateFailed || !strings.Contains(wake.reasons[0][0].Detail, "timed out") {
		t.Fatalf("woke=%v reasons=%v", wake.woke, wake.reasons)
	}
}

func TestTick_GateNoResultFailsAfterGrace(t *testing.T) {
	inst := gatedInst(jam.PhaseLive, jam.ActivityWaiting)
	inst.Alarms[0].GateRun = &jam.GateRun{RunID: "r0", StartedAt: time.Unix(10000-91, 0)}
	e, wake, _, g := gateEngine(inst)
	e.tick(context.Background())
	if len(g.resolved) != 1 || !g.resolved[0].NoResult || len(g.ran) != 0 {
		t.Fatalf("resolved=%v ran=%v; want a no-result resolution, no new run", g.resolved, g.ran)
	}
	if len(wake.woke) != 1 || wake.reasons[0][0].Kind != jam.WakeGateFailed {
		t.Fatalf("woke=%v reasons=%v", wake.woke, wake.reasons)
	}
}

func TestTick_GateInFlightNotRerun(t *testing.T) {
	inst := gatedInst(jam.PhaseLive, jam.ActivityWaiting)
	inst.Alarms[0].GateRun = &jam.GateRun{RunID: "r0", StartedAt: time.Unix(10000-10, 0)}
	e, _, _, g := gateEngine(inst)
	e.tick(context.Background())
	if len(g.ran) != 0 || len(g.resolved) != 0 {
		t.Fatalf("ran=%v resolved=%v", g.ran, g.resolved)
	}
}

func TestTick_GateResumesPausedFirst(t *testing.T) {
	e, _, idler, g := gateEngine(gatedInst(jam.PhaseIdled, jam.ActivityWaiting))
	e.tick(context.Background())
	if len(idler.resumed) != 1 || len(g.ran) != 0 {
		t.Fatalf("resumed=%v ran=%v", idler.resumed, g.ran)
	}
	e.reg.(*fakeReg).insts[0].Phase = jam.PhaseLive
	e.tick(context.Background())
	if len(g.ran) != 1 {
		t.Fatalf("after resume: ran=%v", g.ran)
	}
}

func TestTick_GateHeldWhileRunning(t *testing.T) {
	e, _, _, g := gateEngine(gatedInst(jam.PhaseLive, jam.ActivityRunning))
	e.tick(context.Background())
	if len(g.ran) != 0 {
		t.Fatalf("ran while running: %v", g.ran)
	}
}

func TestTick_GateRunsForHolding(t *testing.T) {
	e, _, _, g := gateEngine(gatedInst(jam.PhaseLive, jam.ActivityHolding))
	e.tick(context.Background())
	if len(g.ran) != 1 {
		t.Fatalf("ran=%v", g.ran)
	}
}

// A cove with a gate in flight is not paused at warm-timeout: freezing it would
// turn a real answer into a "no result" failure.
func TestTick_NoPauseWhileGateRuns(t *testing.T) {
	inst := gatedInst(jam.PhaseLive, jam.ActivityWaiting)
	inst.WaitingSince = time.Unix(10000-90000, 0) // well past any warm-timeout
	inst.Alarms[0].GateRun = &jam.GateRun{RunID: "r0", StartedAt: time.Unix(10000-10, 0)}
	e, _, idler, _ := gateEngine(inst)
	e.cfg.WarmTimeout = time.Second
	e.tick(context.Background())
	if len(idler.idled) != 0 {
		t.Fatalf("paused a cove mid-gate: %v", idler.idled)
	}
}

// A cove past warm-timeout whose gate is started this tick is not paused in
// the same tick: the tick's snapshot shows no gate in flight yet (COV-307).
func TestTick_NoPauseInTickThatStartsGate(t *testing.T) {
	inst := gatedInst(jam.PhaseLive, jam.ActivityWaiting)
	inst.WaitingSince = time.Unix(10000-90000, 0) // well past any warm-timeout
	e, _, idler, g := gateEngine(inst)
	e.cfg.WarmTimeout = time.Second
	e.tick(context.Background())
	if len(g.ran) != 1 {
		t.Fatalf("ran=%v; want the due gate run", g.ran)
	}
	if len(idler.idled) != 0 {
		t.Fatalf("paused a cove in the tick that started its gate: %v", idler.idled)
	}
}

// RunGate is only sent over a connected stream (a request to a cove with no
// stream would be dropped and later fail as "no result").
func TestTick_GateWaitsForStream(t *testing.T) {
	e, _, _, g := gateEngine(gatedInst(jam.PhaseLive, jam.ActivityWaiting))
	g.disconnected = true
	e.tick(context.Background())
	if len(g.ran) != 0 || g.alarm("a1", "ci").GateRun != nil {
		t.Fatalf("ran=%v run=%+v with no stream", g.ran, g.alarm("a1", "ci").GateRun)
	}
}

// fakeTickets records BlockUnfinished calls as "actor:reason".
type fakeTickets struct {
	blocked []string
	err     error
}

func (f *fakeTickets) BlockUnfinished(_ context.Context, inst jam.Instance, reason string) error {
	f.blocked = append(f.blocked, inst.ActorID+":"+reason)
	return f.err
}

func ticketEngine(insts []jam.Instance, roles fakeRoles) (*Engine, *fakeReaper, *fakeTickets) {
	e, _, reap, _, _ := turnEndEngine(insts, nil, roles)
	tk := &fakeTickets{}
	e.SetTickets(tk, &fakeReports{reg: e.reg.(*fakeReg)})
	return e, reap, tk
}

func TestTick_EndUnfinishedBlocksThenTearsDown(t *testing.T) {
	e, reap, tk := ticketEngine([]jam.Instance{{ActorID: "a1", Unit: "AET-1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting,
		WaitingSince: time.Unix(9990, 0), EndRequested: &jam.EndRequest{Reason: "gave up"}}}, nil)
	tk.err = errors.New("linear down")
	e.tick(context.Background())
	if len(tk.blocked) != 1 || tk.blocked[0] != "a1:gave up" || len(reap.down) != 1 {
		t.Fatalf("blocked=%v teardown=%v; want block attempted, teardown anyway", tk.blocked, reap.down)
	}
}

func TestTick_IdleTeardownBlocks(t *testing.T) {
	e, reap, tk := ticketEngine([]jam.Instance{{ActorID: "a1", Unit: "AET-1", Project: "p", Role: "r", Phase: jam.PhaseLive,
		Activity: jam.ActivityWaiting, WaitingSince: time.Unix(9000, 0), IdleDeadline: time.Unix(9999, 0)}},
		fakeRoles{"p/r": {TurnEnd: jam.TurnEndPolicy{IdleTimeout: time.Minute, OnIdle: jam.OnIdleTeardown}}})
	e.tick(context.Background())
	if len(tk.blocked) != 1 || tk.blocked[0] != "a1:idle timeout" || len(reap.down) != 1 {
		t.Fatalf("blocked=%v teardown=%v", tk.blocked, reap.down)
	}
}

// fakeReports records the blocked report wake-on stamps after marking a
// ticket, onto the registry (like Supervisor.SetReport).
type fakeReports struct{ reg *fakeReg }

func (f *fakeReports) SetReport(id string, r jam.TicketReport) error {
	for i := range f.reg.insts {
		if f.reg.insts[i].ActorID == id {
			f.reg.insts[i].Report = &r
		}
	}
	return nil
}

// failingReaper never tears down.
type flakyReaper struct{ tries int }

func (f *flakyReaper) Teardown(context.Context, string) error {
	f.tries++
	return errors.New("launcher down")
}

// A teardown that fails before the session is terminating (still live: no one
// else retries it) is tried again next tick, but must not re-post "blocked"
// every tick: the block is recorded as the session's report, so it happens once.
func TestTick_BlockOnceAcrossFailedTeardowns(t *testing.T) {
	reg := &fakeReg{insts: []jam.Instance{{ActorID: "a1", Unit: "AET-1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting,
		WaitingSince: time.Unix(9990, 0), EndRequested: &jam.EndRequest{Reason: "done"}}}}
	reap := &flakyReaper{}
	e := New(reg, &fakeWaker{}, reap, &fakeIdler{}, &fakeInbox{}, Config{MaxWait: time.Hour, WarmTimeout: time.Hour}, nil)
	e.SetTurnEnd(nil, nil, nil)
	tk := &blockingTickets{}
	e.SetTickets(tk, &fakeReports{reg: reg})
	e.now = func() time.Time { return time.Unix(10000, 0) }
	e.tick(context.Background())
	e.tick(context.Background())
	if reap.tries != 2 || tk.calls != 1 {
		t.Fatalf("teardown tries=%d block calls=%d; want 2 tries, 1 block", reap.tries, tk.calls)
	}
}

// blockingTickets mirrors trackerTicketer.BlockUnfinished's no-op for a
// terminally-reported session, and checks the call is time-bounded.
type blockingTickets struct {
	calls      int
	noDeadline bool
}

func (b *blockingTickets) BlockUnfinished(ctx context.Context, inst jam.Instance, _ string) error {
	if inst.Report != nil && inst.Report.Terminal() {
		return nil
	}
	if _, ok := ctx.Deadline(); !ok {
		b.noDeadline = true
	}
	b.calls++
	return nil
}

// The tracker call during a teardown is time-bounded: a stalled tracker must
// not freeze the wake-on tick.
func TestTick_BlockCallHasDeadline(t *testing.T) {
	reg := &fakeReg{insts: []jam.Instance{{ActorID: "a1", Unit: "AET-1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting,
		WaitingSince: time.Unix(9990, 0), EndRequested: &jam.EndRequest{Reason: "done"}}}}
	e := New(reg, &fakeWaker{}, &fakeReaper{}, &fakeIdler{}, &fakeInbox{}, Config{MaxWait: time.Hour, WarmTimeout: time.Hour}, nil)
	e.SetTurnEnd(nil, nil, nil)
	tk := &blockingTickets{}
	e.SetTickets(tk, &fakeReports{reg: reg})
	e.now = func() time.Time { return time.Unix(10000, 0) }
	e.tick(context.Background())
	if tk.calls != 1 || tk.noDeadline {
		t.Fatalf("calls=%d noDeadline=%v", tk.calls, tk.noDeadline)
	}
}

// In the channel log a person is their user id: the owner's keep/release is
// recognized by the session's OwnerID; the same words from anyone else are
// an ordinary reply.
func TestReplyToAct_OwnerByUserID(t *testing.T) {
	inst := waitingPersonal()
	inst.OwnerID = "usr_01j9q3aaaaaaaaaaaaaaaaaaaa"
	byID := intercom.Squawk{Seq: 6, ID: "r1", ReplyTo: nagID("p1"), Body: "release", From: inst.OwnerID}
	reap := &fakeReaper{}
	k := newCmdKit(t, reap, inst, byID)
	k.e.tick(context.Background())
	if !contains(reap.down, "p1") || k.woke("p1") {
		t.Fatalf("the owner's release (by user id) must release: down=%v woke=%v", reap.down, k.wake.woke)
	}
	other := byID
	other.From = "usr_01j9q3bbbbbbbbbbbbbbbbbbbb"
	reap = &fakeReaper{}
	k = newCmdKit(t, reap, inst, other)
	k.e.tick(context.Background())
	if contains(reap.down, "p1") || !k.woke("p1") {
		t.Fatalf("someone else's release must only wake: down=%v woke=%v", reap.down, k.wake.woke)
	}
}

// A person's or an account's post wakes a waiting session; without session
// wakes (SetSessionWakes), another session's (in a channel they share)
// doesn't — it waits to be read — and a legacy squawk from another session
// never does.
func TestTick_EveryDeliveryWakes(t *testing.T) {
	for _, tc := range []struct {
		from ident.ID
		wake bool
	}{
		{"usr_01j9q3aaaaaaaaaaaaaaaaaaaa", true},
		{"acc_01j9q3aaaaaaaaaaaaaaaaaaaa", true},
		{"ses_01j9q3bbbbbbbbbbbbbbbbbbbb", false},
		{"standing-acme-impl-x", false}, // a grandfathered session id
		{"actor:a2", false},
	} {
		reg := &fakeReg{insts: []jam.Instance{
			{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, Unit: "AET-1", WaitingSince: time.Unix(1000, 0), WaitSeq: 5},
		}}
		inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{"a1": {{Seq: 6, ID: "m6", From: tc.from, Body: "x"}}}}
		wake := &fakeWaker{}
		e := New(reg, wake, &fakeReaper{}, &fakeIdler{}, inbox, Config{MaxWait: time.Hour, WarmTimeout: time.Hour}, nil)
		e.now = func() time.Time { return time.Unix(2000, 0) }
		e.tick(context.Background())
		if got := contains(wake.woke, "a1"); got != tc.wake {
			t.Errorf("from %s: woke = %v, want %v", tc.from, got, tc.wake)
		}
	}
}

// fakeHistory is a channel's log for the agent-to-agent limit.
type fakeHistory struct {
	byChannel map[ident.ID][]intercom.Squawk
}

func (f fakeHistory) ChannelBefore(ch ident.ID, beforeSeq int64, limit int) []intercom.Squawk {
	var out []intercom.Squawk
	for _, m := range f.byChannel[ch] {
		if beforeSeq <= 0 || m.Seq < beforeSeq {
			out = append(out, m)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

// fakeResumes is the conversations' last Resume.
type fakeResumes map[ident.ID]time.Time

func (f fakeResumes) GetChannel(id ident.ID) (jam.Channel, bool) {
	return jam.Channel{ID: id, ResumedAt: f[id]}, true
}

func (f fakeResumes) SetChannelResumed(id ident.ID, at time.Time) error {
	f[id] = at
	return nil
}

// limitFixture is a channel's log for the agent-to-agent limit, at minute
// marks from t0: a person (p) or a session (s, or a1, the woken session).
const (
	limitSes    = ident.ID("ses_01j9q3bbbbbbbbbbbbbbbbbbbb")
	limitPerson = ident.ID("usr_01j9q3aaaaaaaaaaaaaaaaaaaa")
	limitCh     = ident.ID("chn_01j9q3cccccccccccccccccccc")
)

var limitT0 = time.Unix(100000, 0)

func limitMsg(seq int64, from ident.ID, minute int) intercom.Squawk {
	return intercom.Squawk{Seq: seq, ID: fmt.Sprintf("m%d", seq), Channel: limitCh, From: from, Body: "x", At: limitT0.Add(time.Duration(minute) * time.Minute)}
}

// limitRun ticks a1 waiting on history's last message, with a limit of 3
// in 10 minutes, and reports whether it woke.
func limitRun(history []intercom.Squawk, resumes fakeResumes) bool {
	last := history[len(history)-1]
	reg := &fakeReg{insts: []jam.Instance{
		{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, WaitingSince: time.Unix(1000, 0), WaitSeq: last.Seq - 1},
	}}
	inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{"a1": {last}}}
	wake := &fakeWaker{}
	e := New(reg, wake, &fakeReaper{}, &fakeIdler{}, inbox, Config{MaxWait: time.Hour, WarmTimeout: time.Hour}, nil)
	e.SetSessionWakes(fakeHistory{byChannel: map[ident.ID][]intercom.Squawk{limitCh: history}}, resumes, AgentWakes{Count: 3, Window: 10 * time.Minute})
	e.now = func() time.Time { return last.At.Add(time.Hour) }
	e.tick(context.Background())
	return contains(wake.woke, "a1")
}

// With session wakes on, another session's message wakes a waiting session,
// until the agent-to-agent limit trips (conversations.adoc#rate-limit): the
// last count messages before it are all session-authored and, with it, all
// within the window. Then it is delivered but wakes no one.
func TestTick_AgentLimit(t *testing.T) {
	p, s := limitPerson, limitSes
	for name, tc := range map[string]struct {
		history []intercom.Squawk
		wake    bool
	}{
		"a person, then three session messages":         {[]intercom.Squawk{limitMsg(1, p, 0), limitMsg(2, s, 1), limitMsg(3, "a1", 2), limitMsg(4, s, 3)}, true},
		"four session messages in the window":           {[]intercom.Squawk{limitMsg(1, p, 0), limitMsg(2, s, 1), limitMsg(3, "a1", 2), limitMsg(4, s, 3), limitMsg(5, s, 4)}, false},
		"the window spans exactly 10 minutes":           {[]intercom.Squawk{limitMsg(2, s, 0), limitMsg(3, "a1", 2), limitMsg(4, s, 3), limitMsg(5, s, 10)}, false},
		"four session messages, slower than the window": {[]intercom.Squawk{limitMsg(2, s, 0), limitMsg(3, "a1", 2), limitMsg(4, s, 3), limitMsg(5, s, 11)}, true},
		"a person's message wakes":                      {[]intercom.Squawk{limitMsg(2, s, 0), limitMsg(3, s, 1), limitMsg(4, s, 2), limitMsg(5, s, 3), limitMsg(6, p, 4)}, true},
		"a person posted within the run":                {[]intercom.Squawk{limitMsg(2, s, 0), limitMsg(3, s, 1), limitMsg(4, p, 2), limitMsg(5, s, 3), limitMsg(6, s, 4)}, true},
	} {
		if got := limitRun(tc.history, nil); got != tc.wake {
			t.Errorf("%s: woke = %v, want %v", name, got, tc.wake)
		}
	}
}

// Resume restarts the count: messages from before it never count.
func TestTick_AgentLimitResume(t *testing.T) {
	s := limitSes
	history := []intercom.Squawk{limitMsg(1, s, 0), limitMsg(2, s, 1), limitMsg(3, "a1", 2), limitMsg(4, s, 3), limitMsg(5, s, 4)}
	if limitRun(history, fakeResumes{limitCh: limitT0.Add(30 * time.Second)}) {
		t.Error("one message from before the Resume, then four: the limit must still trip")
	}
	if !limitRun(history, fakeResumes{limitCh: limitT0.Add(90 * time.Second)}) {
		t.Error("two messages from after the Resume: the limit must not trip")
	}
	if !limitRun(history, fakeResumes{limitCh: limitT0.Add(time.Hour)}) {
		t.Error("a message delivered before a Resume must wake once it is pressed")
	}
}

// Tripped reports whether a session message posted now would wake no one;
// Resume lifts it, records the time, and kicks a tick.
func TestEngine_TrippedAndResume(t *testing.T) {
	s := limitSes
	history := []intercom.Squawk{limitMsg(1, limitPerson, 0), limitMsg(2, s, 1), limitMsg(3, s, 2), limitMsg(4, s, 3)}
	resumes := fakeResumes{}
	e := New(&fakeReg{}, &fakeWaker{}, &fakeReaper{}, &fakeIdler{}, &fakeInbox{}, Config{}, nil)
	now := limitT0.Add(5 * time.Minute)
	e.now = func() time.Time { return now }
	if e.Tripped(limitCh) {
		t.Fatal("without session wakes, nothing trips")
	}
	e.SetSessionWakes(fakeHistory{byChannel: map[ident.ID][]intercom.Squawk{limitCh: history}}, resumes, AgentWakes{Count: 3, Window: 10 * time.Minute})
	if !e.Tripped(limitCh) {
		t.Fatal("three session messages within the window: tripped")
	}
	if e.Tripped("chn_01j9q3dddddddddddddddddddd") {
		t.Fatal("an empty conversation isn't tripped")
	}
	now = limitT0.Add(12 * time.Minute)
	if e.Tripped(limitCh) {
		t.Fatal("the window slid past: not tripped")
	}
	now = limitT0.Add(5 * time.Minute)
	if err := e.Resume(limitCh); err != nil {
		t.Fatal(err)
	}
	if !resumes[limitCh].Equal(now) {
		t.Fatalf("Resume recorded %v, want %v", resumes[limitCh], now)
	}
	if e.Tripped(limitCh) {
		t.Fatal("after Resume: not tripped")
	}
	select {
	case <-e.kick:
	default:
		t.Fatal("Resume must kick a tick")
	}
	if err := New(&fakeReg{}, &fakeWaker{}, &fakeReaper{}, &fakeIdler{}, &fakeInbox{}, Config{}, nil).Resume(limitCh); err == nil {
		t.Fatal("Resume without a store must fail")
	}
}

// A session's notices (its nags, "ended", the breaker's) are for people:
// they never wake another session; a session calling one in does.
func TestTick_SessionNoticesDontWakeSessions(t *testing.T) {
	const ses = ident.ID("ses_01j9q3bbbbbbbbbbbbbbbbbbbb")
	for id, want := range map[string]bool{"nag:x:1": false, "notice:x:1": false, "breaker:c:1": false, "callin:c:a1:1": true, "m7": true} {
		reg := &fakeReg{insts: []jam.Instance{{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, WaitingSince: time.Unix(1000, 0), WaitSeq: 6}}}
		m := intercom.Squawk{Seq: 7, ID: id, Channel: "chn_01j9q3cccccccccccccccccccc", From: ses, Body: "x"}
		inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{"a1": {m}}}
		wake := &fakeWaker{}
		e := New(reg, wake, &fakeReaper{}, &fakeIdler{}, inbox, Config{MaxWait: time.Hour, WarmTimeout: time.Hour}, nil)
		e.SetSessionWakes(fakeHistory{byChannel: map[ident.ID][]intercom.Squawk{m.Channel: {m}}}, nil, AgentWakes{Count: 8, Window: 10 * time.Minute})
		e.now = func() time.Time { return time.Unix(2000, 0) }
		e.tick(context.Background())
		if got := contains(wake.woke, "a1"); got != want {
			t.Errorf("%s: woke = %v, want %v", id, got, want)
		}
	}
}

// countingHistory counts its reads.
type countingHistory struct {
	fakeHistory
	reads int
}

func (c *countingHistory) ChannelBefore(ch ident.ID, beforeSeq int64, limit int) []intercom.Squawk {
	c.reads++
	return c.fakeHistory.ChannelBefore(ch, beforeSeq, limit)
}

// A delivery's verdict can't change (earlier seqs are settled) until a
// Resume, so a suppressed delivery is checked against the log once, not every
// tick; a Resume checks it again.
func TestTick_LimitVerdictIsCached(t *testing.T) {
	var history []intercom.Squawk
	for i := int64(1); i <= 5; i++ {
		history = append(history, limitMsg(i, limitSes, int(i)))
	}
	reg := &fakeReg{insts: []jam.Instance{{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, WaitingSince: time.Unix(1000, 0), WaitSeq: 4}}}
	inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{"a1": {history[4]}}}
	h := &countingHistory{fakeHistory: fakeHistory{byChannel: map[ident.ID][]intercom.Squawk{limitCh: history}}}
	wake := &fakeWaker{}
	e := New(reg, wake, &fakeReaper{}, &fakeIdler{}, inbox, Config{MaxWait: time.Hour, WarmTimeout: time.Hour}, nil)
	e.SetSessionWakes(h, fakeResumes{}, AgentWakes{Count: 3, Window: 10 * time.Minute})
	e.now = func() time.Time { return limitT0.Add(time.Hour) }
	e.tick(context.Background())
	first := h.reads
	for range 3 {
		e.tick(context.Background())
	}
	if h.reads != first || len(wake.woke) != 0 {
		t.Fatalf("reads %d → %d over later ticks, woke %v", first, h.reads, wake.woke)
	}
	if err := e.Resume(limitCh); err != nil {
		t.Fatal(err)
	}
	e.tick(context.Background())
	if !contains(wake.woke, "a1") {
		t.Fatalf("after Resume the delivery must wake: woke %v", wake.woke)
	}
}

// fakeTunnels reports the tunnels in use per studio.
type fakeTunnels map[string]int

func (f fakeTunnels) Live(actorID string) int { return f[actorID] }
func (f fakeTunnels) CloseAll(actorID string) { f[actorID] = 0 }
func (f fakeTunnels) Reopen(string)           {}

// A studio with a tunnel in use (an IDE or shell over SSH) is not paused at
// warm-timeout; one without is.
func TestTick_TunnelInUse_NotIdled(t *testing.T) {
	reg := &fakeReg{insts: []jam.Instance{
		{ActorID: "busy", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, WaitingSince: time.Unix(0, 0)},
		{ActorID: "quiet", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, WaitingSince: time.Unix(0, 0)},
	}}
	idler := &fakeIdler{}
	e := New(reg, &fakeWaker{}, &fakeReaper{}, idler, &fakeInbox{}, Config{MaxWait: 30 * time.Minute, WarmTimeout: time.Minute}, nil)
	e.SetTunnels(fakeTunnels{"busy": 1}, nil)
	e.now = func() time.Time { return time.Unix(0, 0).Add(2 * time.Minute) }
	e.tick(context.Background())
	if len(idler.idled) != 1 || idler.idled[0] != "quiet" {
		t.Fatalf("Idle = %v, want [quiet]", idler.idled)
	}
}

// Live SSH is activity for an on-idle teardown too: it is held while a
// tunnel is in use (an on-idle wake still fires).
func TestTick_TunnelInUse_HoldsWaitingTeardowns(t *testing.T) {
	e2, wake, reap2, _, _ := turnEndEngine([]jam.Instance{{ActorID: "t", Project: "p", Role: "t", Phase: jam.PhaseLive,
		Activity: jam.ActivityWaiting, WaitingSince: time.Unix(9000, 0), IdleDeadline: time.Unix(9999, 0)},
		{ActorID: "w", Project: "p", Role: "w", Phase: jam.PhaseLive, SessionKind: jam.SessionKindStanding,
			Activity: jam.ActivityWaiting, WaitingSince: time.Unix(9000, 0), IdleDeadline: time.Unix(9999, 0)}},
		nil, fakeRoles{"p/t": {TurnEnd: jam.TurnEndPolicy{IdleTimeout: time.Minute, OnIdle: jam.OnIdleTeardown}}, "p/w": {TurnEnd: jam.TurnEndPolicy{IdleTimeout: time.Minute}}})
	e2.SetTunnels(fakeTunnels{"t": 1, "w": 1}, nil)
	e2.tick(context.Background())
	if len(reap2.down) != 0 {
		t.Fatalf("on-idle teardown with a tunnel in use: %v", reap2.down)
	}
	if len(wake.woke) != 1 || wake.woke[0] != "w" {
		t.Fatalf("on-idle wake with a tunnel in use: woke=%v, want [w]", wake.woke)
	}
}

// The personal idle ladder treats live SSH as the owner being there: no nag,
// no reclaim while a tunnel is in use; it carries on once the last closes.
func TestIdleLadder_TunnelInUseHoldsNagsAndReclaim(t *testing.T) {
	start := time.Unix(100_000, 0)
	var events []string
	n := &fakeNagger{log: &events}
	reap := &orderedReaper{log: &events}
	inst := personal("p1", start)
	inst.Phase = jam.PhaseLive
	e, _, _, setNow := ladderKit(jam.RoleAllocation{IdleAfter: time.Hour, ReclaimAfter: 72 * time.Hour}, n, reap, inst)
	tun := fakeTunnels{"p1": 2}
	e.SetTunnels(tun, nil)
	setNow(start.Add(72 * time.Hour))
	e.tick(context.Background())
	if len(events) != 0 || len(n.calls) != 0 {
		t.Fatalf("ladder ran with a tunnel in use: events=%v calls=%v", events, n.calls)
	}
	tun["p1"] = 0
	e.tick(context.Background())
	if len(events) != 2 || events[1] != "teardown:p1" {
		t.Fatalf("ladder after the tunnel closed: events=%v", events)
	}
}

// Another session's auto-posted turn end never wakes a session (a reply
// would otherwise bounce between them); its plain post does; a person's post
// carrying the part (only possible via the store) still wakes.
func TestRepliesSkipSessionAutoPosts(t *testing.T) {
	const ses = ident.ID("ses_01j9q3bbbbbbbbbbbbbbbbbbbb")
	const person = ident.ID("usr_01j9q3aaaaaaaaaaaaaaaaaaaa")
	const ch = ident.ID("chn_01j9q3cccccccccccccccccccc")
	auto := []intercom.Part{{Type: intercom.TurnEndPartType}}
	for name, tc := range map[string]struct {
		from  ident.ID
		parts []intercom.Part
		wake  bool
	}{
		"session auto-post": {ses, auto, false},
		"session post":      {ses, nil, true},
		"person with part":  {person, auto, true},
	} {
		reg := &fakeReg{insts: []jam.Instance{{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, WaitingSince: time.Unix(1000, 0), WaitSeq: 6}}}
		m := intercom.Squawk{Seq: 7, ID: "m7", Channel: ch, From: tc.from, Body: "x", Parts: tc.parts}
		inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{"a1": {m}}}
		wake := &fakeWaker{}
		e := New(reg, wake, &fakeReaper{}, &fakeIdler{}, inbox, Config{MaxWait: time.Hour, WarmTimeout: time.Hour}, nil)
		e.SetSessionWakes(fakeHistory{byChannel: map[ident.ID][]intercom.Squawk{ch: {m}}}, nil, AgentWakes{Count: 8, Window: 10 * time.Minute})
		e.now = func() time.Time { return time.Unix(2000, 0) }
		e.tick(context.Background())
		if got := contains(wake.woke, "a1"); got != tc.wake {
			t.Errorf("%s: woke = %v, want %v", name, got, tc.wake)
		}
	}
}

// A muted session (PUT /mute) isn't woken by a new message; a fired alarm
// still wakes it.
func TestRepliesMuted(t *testing.T) {
	reg := &fakeReg{insts: []jam.Instance{{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, WaitingSince: time.Unix(1000, 0), WaitSeq: 5, MessagesMuted: true}}}
	inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{"a1": {{Seq: 6, ID: "m6", From: "usr_01j9q3aaaaaaaaaaaaaaaaaaaa", Body: "x"}}}}
	wake := &fakeWaker{}
	e := New(reg, wake, &fakeReaper{}, &fakeIdler{}, inbox, Config{MaxWait: time.Hour, WarmTimeout: time.Hour}, nil)
	e.now = func() time.Time { return time.Unix(2000, 0) }
	e.tick(context.Background())
	if contains(wake.woke, "a1") {
		t.Fatal("a muted session was woken by a message")
	}
	alarmed, aw, _, _, _ := turnEndEngine([]jam.Instance{{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting,
		SessionKind: jam.SessionKindStanding, WaitingSince: time.Unix(9000, 0), WaitSeq: 5, MessagesMuted: true,
		Alarms: []jam.Alarm{{Name: "nightly", Schedule: dueAt, NextAt: due}}}}, inbox, nil)
	alarmed.tick(context.Background())
	if len(aw.woke) != 1 || len(aw.reasons[0]) != 1 || aw.reasons[0][0].Kind != jam.WakeAlarm {
		t.Fatalf("muted with a due alarm: woke=%v reasons=%v", aw.woke, aw.reasons)
	}
}

func TestReplyToAct_ReleaseWhileMuted(t *testing.T) {
	var events []string
	reap := &orderedReaper{log: &events}
	inst := waitingPersonal()
	inst.MessagesMuted = true
	k := newCmdKit(t, reap, inst, reply("p1", 6, "alice", nagID("p1"), "release"))
	k.n.log = &events
	k.e.tick(context.Background())
	if len(events) != 2 || events[0] != "teardown:p1" {
		t.Fatalf("a muted session's owner can still release it; events=%v", events)
	}
}

func TestKeptProcessesNotPaused(t *testing.T) {
	inst := jam.Instance{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, SessionKind: jam.SessionKindStanding,
		WaitingSince: time.Unix(1000, 0), KeptProcesses: 1}
	idler := &fakeIdler{}
	e := New(&fakeReg{insts: []jam.Instance{inst}}, &fakeWaker{}, &fakeReaper{}, idler, nil, Config{MaxWait: time.Hour, WarmTimeout: time.Minute}, nil)
	e.now = func() time.Time { return time.Unix(9000, 0) }
	e.tick(context.Background())
	if len(idler.idled) != 0 {
		t.Fatalf("a waiting session with kept processes was paused: %v", idler.idled)
	}
	inst.KeptProcesses = 0
	e = New(&fakeReg{insts: []jam.Instance{inst}}, &fakeWaker{}, &fakeReaper{}, idler, nil, Config{MaxWait: time.Hour, WarmTimeout: time.Minute}, nil)
	e.now = func() time.Time { return time.Unix(9000, 0) }
	e.tick(context.Background())
	if len(idler.idled) != 1 {
		t.Fatalf("without kept processes it is paused at warm-timeout: %v", idler.idled)
	}
}

// countingReg counts sweeps (each tick lists the instances once).
type countingReg struct{ n atomic.Int32 }

func (c *countingReg) ListInstances() []jam.Instance { c.n.Add(1); return nil }

func TestRun_KickTicksWithoutWaitingForThePoll(t *testing.T) {
	reg := &countingReg{}
	e := New(reg, &fakeWaker{}, &fakeReaper{}, &fakeIdler{}, nil, Config{PollInterval: time.Hour}, nil)
	e.kickDelay = time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go e.Run(ctx)
	waitFor(t, func() bool { return reg.n.Load() == 1 }, "the first tick")

	e.Kick()

	waitFor(t, func() bool { return reg.n.Load() == 2 }, "a tick after Kick")
}

func TestRun_KickBurstCoalescesIntoOneTick(t *testing.T) {
	reg := &countingReg{}
	e := New(reg, &fakeWaker{}, &fakeReaper{}, &fakeIdler{}, nil, Config{PollInterval: time.Hour}, nil)
	e.kickDelay = 50 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go e.Run(ctx)
	waitFor(t, func() bool { return reg.n.Load() == 1 }, "the first tick")

	for range 5 {
		e.Kick()
	}

	waitFor(t, func() bool { return reg.n.Load() == 2 }, "a tick after the burst")
	time.Sleep(150 * time.Millisecond)
	if n := reg.n.Load(); n != 2 {
		t.Fatalf("a burst of kicks within the delay must run one tick, got %d ticks", n)
	}
}

func TestTick_ResumeKicksSoTheWakeFollowsPromptly(t *testing.T) {
	reg := &fakeReg{insts: []jam.Instance{
		{ActorID: "a1", Phase: jam.PhaseIdled, Activity: jam.ActivityWaiting, WaitingSince: time.Unix(1000, 0), WaitSeq: 5},
	}}
	inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{"a1": {extInbound("a1", 6, "id-6")}}}
	e := New(reg, &fakeWaker{}, &fakeReaper{}, &fakeIdler{}, inbox, Config{MaxWait: time.Hour, WarmTimeout: time.Hour}, nil)
	e.now = func() time.Time { return time.Unix(2000, 0) }

	e.tick(context.Background())

	select {
	case <-e.kick:
	default:
		t.Fatal("a successful Resume must kick the engine, so the Wake is sent on the next (prompt) tick, not a full poll later")
	}
}

func waitFor(t *testing.T, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// fakeConversations is the channel registry the wake rules read.
type fakeConversations struct {
	chans   map[ident.ID]jam.Channel
	members map[ident.ID][]jam.ChannelMember
}

func (f fakeConversations) GetChannel(id ident.ID) (jam.Channel, bool) {
	c, ok := f.chans[id]
	return c, ok
}

func (f fakeConversations) ChannelMembers(id ident.ID) []jam.ChannelMember { return f.members[id] }

// Who wakes follows the conversation's kind (conversations.adoc#wake): in a
// dm or group, every session member; in a room, only the sessions a message
// mentions and those that joined with wake: all; in a work log, only the
// current worker. A message that wakes no one still waits in the inbox.
func TestTick_WakeRulesPerKind(t *testing.T) {
	const (
		self   = ident.ID("ses_01j9q3dddddddddddddddddddd")
		other  = ident.ID("ses_01j9q3eeeeeeeeeeeeeeeeeeee")
		person = ident.ID("usr_01j9q3aaaaaaaaaaaaaaaaaaaa")
		dm     = ident.ID("chn_01j9q3dm000000000000000000")
		group  = ident.ID("chn_01j9q3gr000000000000000000")
		room   = ident.ID("chn_01j9q3rm000000000000000000")
		work   = ident.ID("chn_01j9q3wk000000000000000000")
		sess   = ident.ID("chn_01j9q3ss000000000000000000")
	)
	named := func(ids ...ident.ID) []intercom.Part { return []intercom.Part{intercom.MentionsPart(ids)} }
	for name, tc := range map[string]struct {
		m        intercom.Squawk
		wakeAll  bool     // self joined the room with wake: all
		worker   ident.ID // the work log's current worker
		wantWake bool
	}{
		"dm: a person's message":                 {m: intercom.Squawk{Channel: dm, From: person}, wantWake: true},
		"dm: a session's message":                {m: intercom.Squawk{Channel: dm, From: other}, wantWake: true},
		"group: a person's message":              {m: intercom.Squawk{Channel: group, From: person}, wantWake: true},
		"session channel: as today":              {m: intercom.Squawk{Channel: sess, From: person}, wantWake: true},
		"room: not mentioned":                    {m: intercom.Squawk{Channel: room, From: person}},
		"room: mentioned":                        {m: intercom.Squawk{Channel: room, From: person, Parts: named(self)}, wantWake: true},
		"room: another session mentioned":        {m: intercom.Squawk{Channel: room, From: person, Parts: named(other)}},
		"room: a session mentions it":            {m: intercom.Squawk{Channel: room, From: other, Parts: named(self)}, wantWake: true},
		"room: wake all":                         {m: intercom.Squawk{Channel: room, From: person}, wakeAll: true, wantWake: true},
		"room: a call-in of it":                  {m: intercom.Squawk{ID: "callin:" + string(room) + ":" + string(self) + ":1", Channel: room, From: person}, wantWake: true},
		"work: the current worker":               {m: intercom.Squawk{Channel: work, From: person}, worker: self, wantWake: true},
		"work: not the current worker":           {m: intercom.Squawk{Channel: work, From: person}, worker: other},
		"work: no worker":                        {m: intercom.Squawk{Channel: work, From: person}},
		"work: mentioned but not the worker":     {m: intercom.Squawk{Channel: work, From: person, Parts: named(self)}, worker: other},
		"no channel (a legacy squawk): as today": {m: intercom.Squawk{From: person}, wantWake: true},
		"an unknown channel: as today":           {m: intercom.Squawk{Channel: "chn_01j9q3zzzzzzzzzzzzzzzzzz", From: person}, wantWake: true},
	} {
		tc.m.Seq, tc.m.Body = 6, "x"
		if tc.m.ID == "" {
			tc.m.ID = "m6"
		}
		wake := jam.WakeNamed
		if tc.wakeAll {
			wake = jam.WakeAll
		}
		convs := fakeConversations{
			chans: map[ident.ID]jam.Channel{
				dm: {ID: dm, Kind: jam.SourceDM}, group: {ID: group, Kind: jam.SourceGroup},
				room: {ID: room, Kind: jam.SourceRoom}, sess: {ID: sess, Kind: jam.SourceSession},
				work: {ID: work, Kind: jam.SourceWork, Worker: tc.worker},
			},
			members: map[ident.ID][]jam.ChannelMember{room: {{ParticipantID: self, Wake: wake}, {ParticipantID: other, Wake: jam.WakeNamed}}},
		}
		reg := &fakeReg{insts: []jam.Instance{
			{ActorID: string(self), Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, WaitingSince: time.Unix(1000, 0), WaitSeq: 5},
		}}
		inbox := &fakeInbox{byActor: map[string][]intercom.Squawk{string(self): {tc.m}}}
		w := &fakeWaker{}
		e := New(reg, w, &fakeReaper{}, &fakeIdler{}, inbox, Config{MaxWait: time.Hour, WarmTimeout: time.Hour}, nil)
		e.SetSessionWakes(fakeHistory{}, nil, AgentWakes{Count: 8, Window: 10 * time.Minute})
		e.SetConversations(convs)
		e.now = func() time.Time { return time.Unix(2000, 0) }
		e.tick(context.Background())
		if got := contains(w.woke, string(self)); got != tc.wantWake {
			t.Errorf("%s: woke = %v, want %v", name, got, tc.wantWake)
		}
	}
}
