package wakeon

import (
	"context"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
)

// recTunnels is fakeTunnels that records CloseAll and Reopen in order.
type recTunnels struct {
	live  map[string]int
	calls []string
}

func (r *recTunnels) Live(actorID string) int { return r.live[actorID] }
func (r *recTunnels) CloseAll(actorID string) {
	r.live[actorID] = 0
	r.calls = append(r.calls, "close:"+actorID)
}
func (r *recTunnels) Reopen(actorID string) { r.calls = append(r.calls, "reopen:"+actorID) }

// tunnelIdler is Supervisor.Idle's refusal: it pauses nothing while a
// tunnel is live (ErrStudioInUse, which wake-on ignores).
type tunnelIdler struct {
	fakeIdler
	tun *recTunnels
}

func (t *tunnelIdler) Idle(ctx context.Context, a string) error {
	if t.tun.live[a] > 0 {
		return jam.ErrStudioInUse
	}
	return t.fakeIdler.Idle(ctx, a)
}

// recHoldNotices records each hold-ended notice's actor and hold length.
type recHoldNotices struct{ got []string }

func (r *recHoldNotices) NotifyHoldEnded(_ context.Context, inst jam.Instance, held time.Duration) error {
	r.got = append(r.got, inst.ActorID+" "+held.String())
	return nil
}

// holdKit is a Live, Waiting studio s1 past warm-timeout with one open
// tunnel, in an engine capping holds at holdMax, with a settable clock.
func holdKit(holdMax time.Duration) (*Engine, *fakeReg, *tunnelIdler, *recTunnels, *recHoldNotices, func(time.Duration)) {
	reg := &fakeReg{insts: []jam.Instance{
		{ActorID: "s1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting, WaitingSince: time.Unix(0, 0)},
	}}
	tun := &recTunnels{live: map[string]int{"s1": 1}}
	idler := &tunnelIdler{tun: tun}
	e := New(reg, &fakeWaker{}, &fakeReaper{}, idler, &fakeInbox{}, Config{WarmTimeout: time.Minute, CollabHoldMax: holdMax}, nil)
	notices := &recHoldNotices{}
	e.SetTunnels(tun, notices)
	now := time.Unix(0, 0)
	e.now = func() time.Time { return now }
	return e, reg, idler, tun, notices, func(d time.Duration) { now = time.Unix(0, 0).Add(d) }
}

// Past collaboration-hold-max the tunnels stop holding: Jam closes them
// (CloseAll, then Reopen), posts one notice, and the pause runs again.
func TestCollabHold_PastCap_ClosesTunnelsAndNotifies(t *testing.T) {
	e, _, idler, tun, notices, at := holdKit(8 * time.Hour)
	at(2 * time.Minute) // hold starts: would otherwise pause
	e.tick(context.Background())
	at(2*time.Minute + 8*time.Hour) // exactly the cap: still held
	e.tick(context.Background())
	if len(idler.idled) != 0 || len(tun.calls) != 0 {
		t.Fatalf("within the cap: idled=%v calls=%v", idler.idled, tun.calls)
	}
	at(3*time.Minute + 8*time.Hour)
	e.tick(context.Background())
	if want := []string{"close:s1", "reopen:s1"}; len(tun.calls) != 2 || tun.calls[0] != want[0] || tun.calls[1] != want[1] {
		t.Fatalf("tunnel calls = %v, want %v", tun.calls, want)
	}
	if len(notices.got) != 1 || notices.got[0] != "s1 8h1m0s" {
		t.Fatalf("notices = %v, want [s1 8h1m0s]", notices.got)
	}
	if len(idler.idled) != 1 {
		t.Fatalf("past the cap the pause must run: idled=%v", idler.idled)
	}
	// A reconnect in the same wait holds nothing: its tunnel is closed just
	// before the pause (Idle refuses while one is live), with no new notice.
	tun.live["s1"] = 1
	e.tick(context.Background())
	if len(idler.idled) != 2 || len(tun.calls) != 3 || tun.calls[2] != "close:s1" || len(notices.got) != 1 {
		t.Fatalf("reconnect after the cap: idled=%v calls=%v notices=%v", idler.idled, tun.calls, notices.got)
	}
}

// A gate's resume moves WaitingSince but runs no agent turn: a cut-off hold
// stays cut off.
func TestCollabHold_GateResumeKeepsCap(t *testing.T) {
	e, reg, idler, tun, notices, at := holdKit(time.Hour)
	at(2 * time.Minute)
	e.tick(context.Background())
	at(3*time.Minute + time.Hour)
	e.tick(context.Background()) // capped
	reg.insts[0].WaitingSince = time.Unix(0, 0).Add(2 * time.Hour)
	tun.live["s1"] = 1
	at(2*time.Hour + 2*time.Minute)
	e.tick(context.Background())
	if len(idler.idled) != 2 || len(notices.got) != 1 {
		t.Fatalf("after a gate resume: idled=%v notices=%v", idler.idled, notices.got)
	}
}

// A studio that keeps processes running is never paused, so its tunnels hold
// off nothing: no hold starts, and nothing is closed past the cap.
func TestCollabHold_KeptProcessesStartNoHold(t *testing.T) {
	e, reg, _, tun, notices, at := holdKit(time.Hour)
	reg.insts[0].KeptProcesses = 1
	at(2 * time.Minute)
	e.tick(context.Background())
	at(10 * time.Hour)
	e.tick(context.Background())
	if len(tun.calls) != 0 || len(notices.got) != 0 || len(e.holds) != 0 {
		t.Fatalf("kept processes: calls=%v notices=%v holds=%v", tun.calls, notices.got, e.holds)
	}
}

// Past the cap a role's on-idle teardown runs again.
func TestCollabHold_PastCap_OnIdleTeardownRuns(t *testing.T) {
	e, _, reap, _, _ := turnEndEngine([]jam.Instance{{ActorID: "t", Project: "p", Role: "t", Phase: jam.PhaseLive,
		Activity: jam.ActivityWaiting, WaitingSince: time.Unix(9000, 0), IdleDeadline: time.Unix(9999, 0)}},
		nil, fakeRoles{"p/t": {TurnEnd: jam.TurnEndPolicy{IdleTimeout: time.Minute, OnIdle: jam.OnIdleTeardown}}})
	e.cfg.CollabHoldMax = time.Hour
	tun := &recTunnels{live: map[string]int{"t": 1}}
	e.SetTunnels(tun, nil)
	now := time.Unix(10000, 0)
	e.now = func() time.Time { return now }
	e.tick(context.Background())
	if len(reap.down) != 0 {
		t.Fatalf("within the cap: torn down %v", reap.down)
	}
	now = now.Add(time.Hour + time.Minute)
	e.tick(context.Background())
	if len(reap.down) != 1 || len(tun.calls) != 2 {
		t.Fatalf("past the cap: down=%v calls=%v", reap.down, tun.calls)
	}
}

// Past the cap the personal idle ladder reclaims again.
func TestCollabHold_PastCap_LadderReclaims(t *testing.T) {
	start := time.Unix(100_000, 0)
	var events []string
	n := &fakeNagger{log: &events}
	reap := &orderedReaper{log: &events}
	inst := personal("p1", start)
	inst.Phase = jam.PhaseLive
	e, _, _, setNow := ladderKit(jam.RoleAllocation{IdleAfter: time.Hour, ReclaimAfter: 72 * time.Hour}, n, reap, inst)
	e.cfg.CollabHoldMax = 8 * time.Hour
	tun := &recTunnels{live: map[string]int{"p1": 1}}
	e.SetTunnels(tun, nil)
	setNow(start.Add(70 * time.Hour)) // hold starts
	e.tick(context.Background())
	setNow(start.Add(77 * time.Hour))
	e.tick(context.Background())
	if len(events) != 0 {
		t.Fatalf("within the cap: events=%v", events)
	}
	setNow(start.Add(78*time.Hour + time.Minute))
	e.tick(context.Background())
	if len(events) != 2 || events[1] != "teardown:p1" {
		t.Fatalf("past the cap: events=%v", events)
	}
}

// collaboration-hold-max 0 keeps the old behaviour: tunnels hold without limit.
func TestCollabHold_ZeroIsNoCap(t *testing.T) {
	e, _, idler, tun, notices, at := holdKit(0)
	at(2 * time.Minute)
	e.tick(context.Background())
	at(1000 * time.Hour)
	e.tick(context.Background())
	if len(idler.idled) != 0 || len(tun.calls) != 0 || len(notices.got) != 0 {
		t.Fatalf("no cap: idled=%v calls=%v notices=%v", idler.idled, tun.calls, notices.got)
	}
}

// The hold is measured from when it started — the first check that found a
// tunnel holding a waiting studio — not from WaitingSince.
func TestCollabHold_MeasuredFromHoldStart(t *testing.T) {
	e, _, idler, tun, _, at := holdKit(time.Hour)
	tun.live["s1"] = 0
	at(30 * time.Minute) // waiting, no tunnel: nothing held, and it pauses
	e.tick(context.Background())
	if len(idler.idled) != 1 {
		t.Fatalf("no tunnel: idled=%v", idler.idled)
	}
	tun.live["s1"] = 1
	at(50 * time.Minute) // hold starts here, 50m after WaitingSince
	e.tick(context.Background())
	at(50*time.Minute + time.Hour) // 1h50m after WaitingSince, 1h into the hold
	e.tick(context.Background())
	if len(idler.idled) != 1 || len(tun.calls) != 0 {
		t.Fatalf("within an hour of the hold start: idled=%v calls=%v", idler.idled, tun.calls)
	}
	at(51*time.Minute + time.Hour)
	e.tick(context.Background())
	if len(tun.calls) != 2 || len(idler.idled) != 2 {
		t.Fatalf("past an hour of the hold: idled=%v calls=%v", idler.idled, tun.calls)
	}
}

// A check that finds no tunnel ends an uncapped hold; the next starts afresh.
// A new wait (an agent turn ended: TurnEndedAt moved) starts a new hold too.
func TestCollabHold_GapAndNewWaitRestartHold(t *testing.T) {
	e, reg, _, tun, _, at := holdKit(time.Hour)
	at(2 * time.Minute)
	e.tick(context.Background()) // hold starts at 2m
	tun.live["s1"] = 0
	at(40 * time.Minute)
	e.tick(context.Background()) // gap: hold ends
	tun.live["s1"] = 1
	at(50 * time.Minute)
	e.tick(context.Background()) // new hold at 50m
	at(50*time.Minute + time.Hour)
	e.tick(context.Background())
	if len(tun.calls) != 0 {
		t.Fatalf("after a gap the hold restarts: calls=%v", tun.calls)
	}
	// The session runs and waits again: its capped-or-not hold is forgotten.
	reg.insts[0].Activity = jam.ActivityRunning
	e.tick(context.Background())
	if len(e.holds) != 0 {
		t.Fatalf("a running studio keeps no hold: %v", e.holds)
	}
	reg.insts[0].Activity = jam.ActivityWaiting
	reg.insts[0].WaitingSince = time.Unix(0, 0).Add(2 * time.Hour)
	reg.insts[0].TurnEndedAt = time.Unix(0, 0).Add(2 * time.Hour)
	at(2*time.Hour + 2*time.Minute)
	e.tick(context.Background()) // hold starts at 2h2m
	at(2*time.Hour + 2*time.Minute + time.Hour)
	e.tick(context.Background())
	if len(tun.calls) != 0 {
		t.Fatalf("a new wait's hold starts afresh: calls=%v", tun.calls)
	}
}
