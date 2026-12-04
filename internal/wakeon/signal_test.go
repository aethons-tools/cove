package wakeon

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/signal/filter"
)

// signalKit is one session's registry, alarm signals, and gates behind one
// lock: the bus delivers on its own goroutine while Run ticks.
type signalKit struct {
	mu   sync.Mutex
	inst jam.Instance
	ran  []time.Time
}

func (k *signalKit) ListInstances() []jam.Instance {
	k.mu.Lock()
	defer k.mu.Unlock()
	inst := k.inst
	inst.Alarms = append([]jam.Alarm(nil), inst.Alarms...)
	return []jam.Instance{inst}
}

func (k *signalKit) SignalAlarms(_ string, s signal.Signal, now time.Time) (bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	a := &k.inst.Alarms[0]
	entries, _ := filter.ParseList(a.On)
	if !filter.MatchAny(entries, s) {
		return false, nil
	}
	a.SignalDue, a.LastSignal = now, jam.SignalLabel(s)
	return true, nil
}

func (k *signalKit) StartGate(_, _, runID string, now time.Time) (jam.Alarm, bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	a := &k.inst.Alarms[0]
	if k.inst.Activity == jam.ActivityRunning || a.GateRun != nil || !a.Due(now) {
		return *a, false, nil
	}
	a.GateRun = &jam.GateRun{RunID: runID, StartedAt: now, Signal: a.LastSignal}
	return *a, true, nil
}

func (k *signalKit) ResolveGate(string, string, jam.GateOutcome) error { return nil }
func (k *signalKit) Connected(string) bool                             { return true }

func (k *signalKit) RunGate(string, string, string, string, time.Duration) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.ran = append(k.ran, time.Now())
}

func (k *signalKit) setActivity(a jam.Activity) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.inst.Activity = a
}

func (k *signalKit) gateRuns() []time.Time {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]time.Time(nil), k.ran...)
}

func (k *signalKit) lastSignal() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.inst.Alarms[0].LastSignal
}

// A signal matching a gated alarm while the session runs brings it due; its
// gate runs within a second of the turn's end, on the kick the cove's status
// report sends, not at the next poll.
func TestRun_SignalRunsGateWithinASecondOfTurnEnd(t *testing.T) {
	url := fmt.Sprintf("mem://wakeon-signal-%d", time.Now().UnixNano()) // a mem:// topic opens once a process
	bus, err := signal.Open(context.Background(), url, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	k := &signalKit{inst: jam.Instance{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityRunning, SessionKind: jam.SessionKindStanding,
		Alarms: []jam.Alarm{{Name: "pr", Schedule: "@hourly", Gate: "./pr-gate.sh 812", NextAt: time.Now().Add(time.Hour),
			On: []string{"github:aethons-tools/cove#812"}}}}}
	e := New(k, &fakeWaker{}, &fakeReaper{}, &fakeIdler{}, nil, Config{PollInterval: time.Hour, WarmTimeout: time.Hour}, nil)
	e.SetTurnEnd(nil, nil, nil)
	e.SetGates(k, k)
	e.SetSignals(bus, k)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go e.Run(ctx)
	time.Sleep(50 * time.Millisecond) // let Run subscribe

	bus.Publish(signal.Signal{V: signal.Version, ID: "s1", At: time.Now(), Source: signal.SourceGitHub, Connection: "gh",
		GitHub: &signal.GitHub{Repo: "aethons-tools/cove", Event: "pull_request_review", Action: "submitted", Number: 812}})
	waitFor(t, func() bool { return k.lastSignal() != "" }, "the signal to bring the alarm due")
	if got := k.lastSignal(); got != "github:aethons-tools/cove#812 pull_request_review.submitted" {
		t.Fatalf("last signal = %q", got)
	}
	time.Sleep(300 * time.Millisecond) // the kick's tick: held while it runs
	if runs := k.gateRuns(); len(runs) != 0 {
		t.Fatalf("the gate ran mid-turn: %v", runs)
	}

	ended := time.Now()
	k.setActivity(jam.ActivityWaiting)
	e.Kick() // the cove's status report
	waitFor(t, func() bool { return len(k.gateRuns()) == 1 }, "the gate to run")
	if d := k.gateRuns()[0].Sub(ended); d > time.Second {
		t.Fatalf("the gate ran %v after the turn ended; want within a second", d)
	}
}

// A signal no alarm's on list matches brings nothing due, and no tick.
func TestSignal_NoMatchNoKick(t *testing.T) {
	k := &signalKit{inst: jam.Instance{ActorID: "a1", Alarms: []jam.Alarm{{Name: "pr", On: []string{"github:o/r#1"}}}}}
	e := New(k, &fakeWaker{}, &fakeReaper{}, &fakeIdler{}, nil, Config{}, nil)
	e.SetSignals(nil, k)
	e.signal(signal.Signal{V: signal.Version, ID: "s1", Source: signal.SourceGitHub, GitHub: &signal.GitHub{Repo: "o/r", Event: "push", Number: 2}})
	select {
	case <-e.kick:
		t.Fatal("kicked for a signal nothing matched")
	default:
	}
}

// The wake names the signal that fired the alarm.
func TestTick_SignalFiredAlarmWakeNamesSignal(t *testing.T) {
	e, wake, _, _, _ := turnEndEngine([]jam.Instance{{ActorID: "a1", Phase: jam.PhaseLive, Activity: jam.ActivityWaiting,
		SessionKind: jam.SessionKindStanding, WaitingSince: time.Unix(9990, 0),
		Alarms: []jam.Alarm{{Name: "pr", Note: "PR changed", NextAt: time.Unix(20000, 0), FiredAt: time.Unix(9999, 0),
			FireKind: jam.WakeAlarm, FireDetail: "reviewed", FireSignal: "github:aethons-tools/cove#812 pull_request_review.submitted"}}}}, nil, nil)
	e.tick(context.Background())
	want := jam.WakeReason{Kind: jam.WakeAlarm, Alarm: "pr", Note: "PR changed", Detail: "reviewed",
		Signal: "github:aethons-tools/cove#812 pull_request_review.submitted"}
	if len(wake.reasons) != 1 || len(wake.reasons[0]) != 1 || wake.reasons[0][0] != want {
		t.Fatalf("reasons = %+v; want %+v", wake.reasons, want)
	}
}
