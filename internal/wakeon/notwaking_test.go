package wakeon

import (
	"context"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/condition"
)

// notWakingKit is an engine over one standing session with a reply (Seq 6,
// at start) past its WaitSeq (5), reporting into a fresh tracker.
func notWakingKit(t *testing.T, inst jam.Instance, inbox []intercom.Squawk) (*Engine, *fakeReg, *condition.Tracker, func(time.Time)) {
	t.Helper()
	reg := &fakeReg{insts: []jam.Instance{inst}}
	e := New(reg, &fakeWaker{}, &fakeReaper{}, &fakeIdler{}, &fakeInbox{byActor: map[string][]intercom.Squawk{inst.ActorID: inbox}},
		Config{WarmTimeout: time.Hour, NotWakingAfter: 15 * time.Minute}, nil)
	now := time.Unix(100_000, 0)
	e.now = func() time.Time { return now }
	tr := condition.New(condition.Options{Now: func() time.Time { return now }})
	e.SetNotWaking(tr)
	return e, reg, tr, func(at time.Time) { now = at }
}

var notWakingStart = time.Unix(100_000, 0)

func standingWaiting() jam.Instance {
	return jam.Instance{ActorID: "ses_bot", Project: "acme", Role: "review", Name: "bot", SessionKind: jam.SessionKindStanding,
		Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, WaitingSince: notWakingStart, WaitSeq: 5}
}

func waitingReply() intercom.Squawk {
	m := extInbound("ses_bot", 6, "id-6")
	m.At = notWakingStart
	return m
}

const notWakingKey = "standing.not-waking:acme/review/bot"

func TestNotWaking_RaisedPastThreshold(t *testing.T) {
	e, _, tr, setNow := notWakingKit(t, standingWaiting(), []intercom.Squawk{waitingReply()})
	setNow(notWakingStart.Add(14 * time.Minute))
	e.tick(context.Background())
	if tr.IsOpen(notWakingKey) {
		t.Fatal("raised before the message had waited 15m")
	}
	setNow(notWakingStart.Add(16 * time.Minute))
	e.tick(context.Background())
	c, ok := tr.Get(notWakingKey)
	if !ok {
		t.Fatalf("a standing session with a message waiting 16m and no turn must raise %s; open=%v", notWakingKey, tr.Open())
	}
	if c.Severity != condition.Warning {
		t.Errorf("severity = %s, want warning", c.Severity)
	}
	// One condition per episode: a later check keeps it, not a second one.
	setNow(notWakingStart.Add(30 * time.Minute))
	e.tick(context.Background())
	if got := tr.OpenKeys(NotWakingKind); len(got) != 1 {
		t.Fatalf("open %s conditions = %v, want one", NotWakingKind, got)
	}
	if c2, _ := tr.Get(notWakingKey); !c2.Since.Equal(c.Since) {
		t.Errorf("the episode's condition restarted: since %v, then %v", c.Since, c2.Since)
	}
}

func TestNotWaking_TurnClears(t *testing.T) {
	e, reg, tr, setNow := notWakingKit(t, standingWaiting(), []intercom.Squawk{waitingReply()})
	setNow(notWakingStart.Add(16 * time.Minute))
	e.tick(context.Background())
	if !tr.IsOpen(notWakingKey) {
		t.Fatal("not raised")
	}
	// The session runs a turn: entering Running moves its WaitSeq to the tail.
	reg.insts[0].Activity, reg.insts[0].WaitSeq = jam.ActivityRunning, 6
	setNow(notWakingStart.Add(17 * time.Minute))
	e.tick(context.Background())
	if tr.IsOpen(notWakingKey) {
		t.Fatal("a turn must clear the condition")
	}
	// Back to waiting with nothing new: stays clear.
	reg.insts[0].Activity = jam.ActivityWaiting
	setNow(notWakingStart.Add(40 * time.Minute))
	e.tick(context.Background())
	if tr.IsOpen(notWakingKey) {
		t.Fatal("raised again with nothing waiting")
	}
}

func TestNotWaking_NothingWaiting(t *testing.T) {
	old := waitingReply()
	old.Seq = 5 // at the baseline: already seen
	e, _, tr, setNow := notWakingKit(t, standingWaiting(), []intercom.Squawk{old})
	setNow(notWakingStart.Add(10 * time.Hour))
	e.tick(context.Background())
	if len(tr.Open()) != 0 {
		t.Fatalf("a standing session with nothing waiting raised %v", tr.Open())
	}
}

func TestNotWaking_OnlyStandingAndNotMuted(t *testing.T) {
	for name, edit := range map[string]func(*jam.Instance){
		"ephemeral": func(i *jam.Instance) { i.SessionKind = "" },
		"muted":     func(i *jam.Instance) { i.MessagesMuted = true },
		"ending":    func(i *jam.Instance) { i.Phase = jam.PhaseTerminating },
	} {
		inst := standingWaiting()
		edit(&inst)
		e, _, tr, setNow := notWakingKit(t, inst, []intercom.Squawk{waitingReply()})
		setNow(notWakingStart.Add(time.Hour))
		e.tick(context.Background())
		if len(tr.Open()) != 0 {
			t.Errorf("%s: raised %v", name, tr.Open())
		}
	}
}

func TestNotWaking_GoneSessionClears(t *testing.T) {
	e, reg, tr, setNow := notWakingKit(t, standingWaiting(), []intercom.Squawk{waitingReply()})
	setNow(notWakingStart.Add(16 * time.Minute))
	e.tick(context.Background())
	reg.insts = nil
	setNow(notWakingStart.Add(17 * time.Minute))
	e.tick(context.Background())
	if tr.IsOpen(notWakingKey) {
		t.Fatal("a session that is gone must not stay flagged")
	}
}

func TestNotWaking_OffAtZero(t *testing.T) {
	e, _, tr, setNow := notWakingKit(t, standingWaiting(), []intercom.Squawk{waitingReply()})
	e.cfg.NotWakingAfter = 0
	setNow(notWakingStart.Add(10 * time.Hour))
	e.tick(context.Background())
	if len(tr.Open()) != 0 {
		t.Fatalf("not-waking-after 0 is off, got %v", tr.Open())
	}
}
