package jam

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/studio"
)

// fakeStanding is the standing reconciler's side of an upgrade: targets maps
// a session id to the declaration it is (err refuses every id), and
// RaiseUpgraded raises the session again through the supervisor (raiseErr
// fails it).
type fakeStanding struct {
	sup      *Supervisor
	targets  map[string]StandingUpgradeTarget
	err      error
	raiseErr error
	raised   []string // RaiseUpgraded ids, in order
}

func (f *fakeStanding) StandingUpgradeTarget(id string) (StandingUpgradeTarget, error) {
	if f.err != nil {
		return StandingUpgradeTarget{}, f.err
	}
	t, ok := f.targets[id]
	if !ok {
		return StandingUpgradeTarget{}, fmt.Errorf("%w: session %s", ErrStandingNotDeclared, id)
	}
	return t, nil
}

func (f *fakeStanding) RaiseUpgraded(ctx context.Context, id string) error {
	f.raised = append(f.raised, id)
	if f.raiseErr != nil {
		return f.raiseErr
	}
	t := f.targets[id]
	_, _, _, err := f.sup.Raise(ctx, RaiseSpec{ActorID: id, Project: t.Project, Role: t.Role, Name: t.Name, SessionKind: SessionKindStanding})
	return err
}

// upgradePassKit: role default/dev (kit "web") declares standing session
// "bot", raised through l and now waiting; the supervisor's upgrade queue is
// wired to a fakeStanding and runs prepares inline.
func upgradePassKit(t *testing.T, l Launcher) (*Supervisor, Store, *fakeStanding, string) {
	t.Helper()
	sup, store, _ := supTestKit(t, l)
	if _, err := EnsureStudioKit(store, "web", studio.StudioKit{Kind: studio.Kind, Egress: []string{"github.com"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutRole("default", Role{Name: "dev", Kit: "web", Scope: Scope{Destinations: []string{"anthropic"}, TTL: time.Hour}}); err != nil {
		t.Fatal(err)
	}
	if err := AddStanding(store, "default", "dev", StandingSession{Name: "bot", Prompt: "p"}); err != nil {
		t.Fatal(err)
	}
	id := SeedStandingSession(store, "default", "dev", "bot")
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: id, Project: "default", Role: "dev", Name: "bot", SessionKind: SessionKindStanding}); err != nil {
		t.Fatal(err)
	}
	setActivity(t, store, id, PhaseLive, ActivityWaiting)
	fs := &fakeStanding{sup: sup, targets: map[string]StandingUpgradeTarget{id: {Project: "default", Role: "dev", Name: "bot"}}}
	sup.SetStandingUpgrades(fs)
	sup.spawn = func(f func()) { f() }
	return sup, store, fs, id
}

func setActivity(t *testing.T, store Store, id string, p Phase, a Activity) {
	t.Helper()
	inst, ok := store.GetInstance(id)
	if !ok {
		t.Fatalf("no instance %s", id)
	}
	inst.Phase, inst.Activity = p, a
	if err := store.PutInstance(inst); err != nil {
		t.Fatal(err)
	}
}

// staleKit is upgradePassKit on a fakeLauncher whose image has gone stale
// (asm1 → asm2) and whose prepares report ready.
func staleKit(t *testing.T) (*Supervisor, Store, *fakeLauncher, *fakeStanding, string) {
	t.Helper()
	fl := &fakeLauncher{liveness: LivenessAlive, asm: "asm1"}
	sup, store, fs, id := upgradePassKit(t, fl)
	fl.asm, fl.prepareState = "asm2", KitReady
	return sup, store, fl, fs, id
}

func imageOf(store Store, id string) string {
	inst, _ := store.GetInstance(id)
	return inst.ImageTag
}

// An upgrade queued by session id goes through every state to a restart:
// queued; preparing (with the build's step) until the image is ready;
// waiting-for-idle while busy; teardown-failed while the teardown fails; then
// a plain teardown — state kept, no purge — and the reconciler raises it
// again on the current image, and the upgrade is gone.
func TestUpgradeEveryStateToRestart(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive, asm: "asm1"}
	sup, store, fs, id := upgradePassKit(t, fl)
	ctx := context.Background()
	fl.asm = "asm2" // stale
	sup.SetKitActivity(func(KitRef, string) (ManagerActivity, bool) {
		return ManagerActivity{Kind: ActivityPrepareKit, Step: "building", Detail: "step 7/12"}, true
	})
	var pending func()
	sup.spawn = func(f func()) { pending = f }

	if err := sup.QueueUpgrade(id, false); err != nil {
		t.Fatal(err)
	}
	if got := sup.UpgradeState(id); got != UpgradeQueued {
		t.Fatalf("state = %q, want queued", got)
	}
	sup.AdvanceUpgrades(ctx)
	if got := sup.UpgradeState(id); got != "preparing: building step 7/12" {
		t.Fatalf("state = %q, want preparing with the build's step", got)
	}
	pending() // the build is still preparing
	sup.SetKitActivity(nil)
	sup.spawn = func(f func()) { f() }
	sup.AdvanceUpgrades(ctx)
	if got := sup.UpgradeState(id); got != UpgradePreparing || len(fl.tornDown) != 0 {
		t.Fatalf("state = %q torn=%v, want preparing and nothing torn down", got, fl.tornDown)
	}

	fl.prepareState = KitReady
	setActivity(t, store, id, PhaseLive, ActivityRunning)
	sup.AdvanceUpgrades(ctx) // prepares: ready
	sup.AdvanceUpgrades(ctx)
	if got := sup.UpgradeState(id); got != UpgradeWaitingIdle+": live, activity running" || len(fl.tornDown) != 0 {
		t.Fatalf("state = %q torn=%v, want waiting-for-idle", got, fl.tornDown)
	}

	setActivity(t, store, id, PhaseLive, ActivityWaiting)
	fl.teardownErr = errors.New("docker gone")
	sup.AdvanceUpgrades(ctx)
	if got := sup.UpgradeState(id); !strings.HasPrefix(got, UpgradeTeardownFailed+": ") || !strings.Contains(got, "docker gone") || len(fs.raised) != 0 {
		t.Fatalf("state = %q raised=%v, want teardown-failed and no raise", got, fs.raised)
	}

	fl.teardownErr = nil
	sup.AdvanceUpgrades(ctx)
	if got := sup.UpgradeState(id); got != "" {
		t.Fatalf("state after the restart = %q, want none", got)
	}
	if !slices.Equal(fs.raised, []string{id}) || !strings.HasSuffix(imageOf(store, id), "-asm2") || len(fl.purged) != 0 {
		t.Fatalf("raised=%v image=%q purged=%v; want one re-raise on asm2, state kept", fs.raised, imageOf(store, id), fl.purged)
	}
	sup.AdvanceUpgrades(ctx)
	if len(fs.raised) != 1 {
		t.Fatalf("a done upgrade must not repeat; raised=%v", fs.raised)
	}
}

// Idle is idled, or live and waiting, blocked or done; a busy session's
// upgrade waits (never refused) and completes once it is idle.
func TestUpgradeBusyWaitsThenCompletes(t *testing.T) {
	for _, busy := range []Activity{ActivityRunning, ActivityHolding, ""} {
		sup, store, fl, _, id := staleKit(t)
		ctx := context.Background()
		setActivity(t, store, id, PhaseLive, busy)
		_ = sup.QueueUpgrade(id, false)
		for range 3 {
			sup.AdvanceUpgrades(ctx)
		}
		if len(fl.tornDown) != 0 || !strings.HasPrefix(sup.UpgradeState(id), UpgradeWaitingIdle) {
			t.Fatalf("%q: torn=%v state=%q; want waiting-for-idle", busy, fl.tornDown, sup.UpgradeState(id))
		}
		setActivity(t, store, id, PhaseLive, ActivityBlocked)
		sup.AdvanceUpgrades(ctx)
		if !slices.Equal(fl.tornDown, []string{id}) || !strings.HasSuffix(imageOf(store, id), "-asm2") || sup.UpgradeState(id) != "" {
			t.Fatalf("%q: once idle: torn=%v image=%q state=%q", busy, fl.tornDown, imageOf(store, id), sup.UpgradeState(id))
		}
	}
	for _, idle := range []struct {
		p Phase
		a Activity
	}{{PhaseIdled, ActivityWaiting}, {PhaseLive, ActivityDone}} {
		sup, store, fl, _, id := staleKit(t)
		setActivity(t, store, id, idle.p, idle.a)
		_ = sup.QueueUpgrade(id, false)
		sup.AdvanceUpgrades(context.Background())
		sup.AdvanceUpgrades(context.Background())
		if len(fl.tornDown) != 1 {
			t.Fatalf("%s/%s must count as idle; torn=%v", idle.p, idle.a, fl.tornDown)
		}
	}
}

// A waiting standing session with an open SSH or preview connection is busy:
// the upgrade waits until the connections close (COV-262).
func TestUpgradeWaitsForOpenConnections(t *testing.T) {
	sup, store, fl, _, id := staleKit(t)
	ctx := context.Background()
	rc := &recCloser{live: map[string]int{id: 2}}
	sup.SetTunnelCloser(rc)
	setActivity(t, store, id, PhaseLive, ActivityWaiting)
	_ = sup.QueueUpgrade(id, false)
	sup.AdvanceUpgrades(ctx)
	sup.AdvanceUpgrades(ctx)
	if st := sup.UpgradeState(id); st != UpgradeWaitingIdle+": 2 open connection(s)" || len(fl.tornDown) != 0 {
		t.Fatalf("connected: state=%q torn=%v", st, fl.tornDown)
	}
	rc.live[id] = 0
	sup.AdvanceUpgrades(ctx)
	if !slices.Equal(fl.tornDown, []string{id}) || sup.UpgradeState(id) != "" {
		t.Fatalf("once closed: torn=%v state=%q", fl.tornDown, sup.UpgradeState(id))
	}
}

// --force upgrades a standing session with open connections all the same.
func TestUpgradeForceProceedsWithOpenConnections(t *testing.T) {
	sup, store, fl, _, id := staleKit(t)
	sup.SetTunnelCloser(&recCloser{live: map[string]int{id: 1}})
	setActivity(t, store, id, PhaseLive, ActivityWaiting)
	_ = sup.QueueUpgrade(id, true)
	sup.AdvanceUpgrades(context.Background())
	sup.AdvanceUpgrades(context.Background())
	if !slices.Equal(fl.tornDown, []string{id}) {
		t.Fatalf("forced: torn=%v state=%q", fl.tornDown, sup.UpgradeState(id))
	}
}

// A forced upgrade proceeds while the session is busy, and a re-queue keeps
// the one upgrade, OR-ing force.
func TestUpgradeForceProceedsWhileBusy(t *testing.T) {
	sup, store, fl, _, id := staleKit(t)
	setActivity(t, store, id, PhaseLive, ActivityRunning)
	_ = sup.QueueUpgrade(id, true)
	_ = sup.QueueUpgrade(id, false)
	if n := len(sup.upgrades); n != 1 {
		t.Fatalf("pending = %d, want one", n)
	}
	sup.AdvanceUpgrades(context.Background())
	sup.AdvanceUpgrades(context.Background())
	if !slices.Equal(fl.tornDown, []string{id}) || !strings.HasSuffix(imageOf(store, id), "-asm2") {
		t.Fatalf("forced: torn=%v image=%q", fl.tornDown, imageOf(store, id))
	}
}

// While the current image is not ready the upgrade stays "preparing", with
// the last prepare's failure; nothing is torn down or raised. Once ready it
// goes ahead.
func TestUpgradePreparingNoTeardown(t *testing.T) {
	sup, store, fl, fs, id := staleKit(t)
	ctx := context.Background()
	fl.prepareState = KitPreparing
	_ = sup.QueueUpgrade(id, false)
	sup.AdvanceUpgrades(ctx)
	sup.AdvanceUpgrades(ctx)
	if len(fl.tornDown) != 0 || len(fs.raised) != 0 || sup.UpgradeState(id) != UpgradePreparing || fl.prepareCalls != 2 {
		t.Fatalf("not ready: torn=%v raised=%v state=%q prepares=%d", fl.tornDown, fs.raised, sup.UpgradeState(id), fl.prepareCalls)
	}
	fl.prepareErr = errors.New("build: base not verified")
	sup.AdvanceUpgrades(ctx)
	sup.AdvanceUpgrades(ctx)
	if st := sup.UpgradeState(id); !strings.HasPrefix(st, UpgradePreparing+": ") || !strings.Contains(st, "base not verified") || len(fl.tornDown) != 0 {
		t.Fatalf("prepare error: state=%q torn=%v", st, fl.tornDown)
	}
	fl.prepareErr, fl.prepareState = nil, KitReady
	sup.AdvanceUpgrades(ctx)
	sup.AdvanceUpgrades(ctx)
	if !slices.Equal(fl.tornDown, []string{id}) || !strings.HasSuffix(imageOf(store, id), "-asm2") {
		t.Fatalf("once ready: torn=%v image=%q", fl.tornDown, imageOf(store, id))
	}
}

// A re-raise that fails clears the upgrade: the failure is the reconciler's
// (it backs the name off).
func TestUpgradeRaiseFailureClears(t *testing.T) {
	sup, _, fl, fs, id := staleKit(t)
	fs.raiseErr = errors.New("grant denied")
	_ = sup.QueueUpgrade(id, false)
	sup.AdvanceUpgrades(context.Background())
	sup.AdvanceUpgrades(context.Background())
	if !slices.Equal(fl.tornDown, []string{id}) || !slices.Equal(fs.raised, []string{id}) || sup.UpgradeState(id) != "" {
		t.Fatalf("torn=%v raised=%v state=%q; want the upgrade cleared", fl.tornDown, fs.raised, sup.UpgradeState(id))
	}
}

// A session with no studio is handed to the reconciler to raise at once.
func TestUpgradeNoStudioRaises(t *testing.T) {
	sup, store, fl, fs, id := staleKit(t)
	if err := sup.Teardown(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	_ = sup.QueueUpgrade(id, false)
	sup.AdvanceUpgrades(context.Background())
	sup.AdvanceUpgrades(context.Background())
	if len(fl.tornDown) != 1 || !slices.Equal(fs.raised, []string{id}) || !strings.HasSuffix(imageOf(store, id), "-asm2") {
		t.Fatalf("torn=%v raised=%v image=%q", fl.tornDown, fs.raised, imageOf(store, id))
	}
}

// Queueing passes the reconciler's refusals through; a pending upgrade whose
// session is no longer a declaration's (dismissed, reset) is dropped, as is
// one DropUpgrade forgets.
func TestUpgradeRefusedAndDropped(t *testing.T) {
	sup, _, fl, fs, id := staleKit(t)
	fs.err = fmt.Errorf("%w: %s", ErrStandingResetPending, id)
	if err := sup.QueueUpgrade(id, false); !errors.Is(err, ErrStandingResetPending) || sup.UpgradeState(id) != "" {
		t.Fatalf("reset pending = %v, state %q", err, sup.UpgradeState(id))
	}
	if err := sup.QueueUpgrade("nobody", false); !errors.Is(err, ErrStandingResetPending) {
		t.Fatalf("unknown = %v", err)
	}
	fs.err = nil
	if err := sup.QueueUpgrade("nobody", false); !errors.Is(err, ErrStandingNotDeclared) {
		t.Fatalf("unknown = %v", err)
	}

	_ = sup.QueueUpgrade(id, false)
	delete(fs.targets, id) // dismissed
	sup.AdvanceUpgrades(context.Background())
	if sup.UpgradeState(id) != "" || len(fl.tornDown) != 0 || fl.prepareCalls != 0 {
		t.Fatalf("dismissed: state=%q torn=%v prepares=%d; want dropped untouched", sup.UpgradeState(id), fl.tornDown, fl.prepareCalls)
	}

	fs.targets[id] = StandingUpgradeTarget{Project: "default", Role: "dev", Name: "bot"}
	_ = sup.QueueUpgrade(id, false)
	sup.DropUpgrade(id)
	if sup.UpgradeState(id) != "" {
		t.Fatalf("dropped: state = %q", sup.UpgradeState(id))
	}

	sup.SetStandingUpgrades(nil)
	if err := sup.QueueUpgrade(id, false); !errors.Is(err, ErrStandingNotDeclared) {
		t.Fatalf("no reconciler = %v", err)
	}
	var none *Supervisor
	if none.UpgradeState(id) != "" {
		t.Fatal("a nil supervisor has no upgrade")
	}
}

// A studio under the session's id that is not this declaration's is left
// alone: the upgrade stays pending as an error.
func TestUpgradeHeldByAnotherCove(t *testing.T) {
	sup, store, fl, _, id := staleKit(t)
	inst, _ := store.GetInstance(id)
	inst.SessionKind = SessionKindPersonal
	if err := store.PutInstance(inst); err != nil {
		t.Fatal(err)
	}
	_ = sup.QueueUpgrade(id, false)
	sup.AdvanceUpgrades(context.Background())
	sup.AdvanceUpgrades(context.Background())
	if st := sup.UpgradeState(id); st != UpgradeError+": actor id held by another cove" || len(fl.tornDown) != 0 {
		t.Fatalf("state=%q torn=%v", st, fl.tornDown)
	}
}

// The upgrade prepares on the session's pinned manager and no other: while
// it is unavailable it stays preparing and retries there; once it answers
// the upgrade proceeds.
func TestUpgradePreparesOnlyOnPin(t *testing.T) {
	p := newPlacingFake("m0", "m1")
	sup, _, fs, id := upgradePassKit(t, p)
	fs.targets[id] = StandingUpgradeTarget{Project: "default", Role: "dev", Name: "bot", Manager: "m1"}
	for _, n := range []string{"m0", "m1"} {
		p.by[n].asm = "asm2" // stale
	}
	p.by["m1"].prepareErr = fmt.Errorf("manager m1: %w", ErrManagerUnavailable)
	ctx := context.Background()
	_ = sup.QueueUpgrade(id, false)
	sup.AdvanceUpgrades(ctx)
	sup.AdvanceUpgrades(ctx)
	if st := sup.UpgradeState(id); !strings.HasPrefix(st, UpgradePreparing) || len(fs.raised) != 0 || p.by["m1"].prepareCalls != 2 {
		t.Fatalf("pin down: state=%q raised=%v prepares on m1=%d", st, fs.raised, p.by["m1"].prepareCalls)
	}
	p.by["m1"].prepareErr, p.by["m1"].prepareState = nil, KitReady
	sup.AdvanceUpgrades(ctx)
	sup.AdvanceUpgrades(ctx)
	if !slices.Equal(fs.raised, []string{id}) || p.by["m0"].prepareCalls != 0 {
		t.Fatalf("once the pin answers: raised=%v state=%q prepares on m0=%d", fs.raised, sup.UpgradeState(id), p.by["m0"].prepareCalls)
	}
}

// An unpinned session prepares where its state is: with no studio, the
// default manager; with a studio raised before pins, that studio's manager
// ("" meaning local), never whichever manager is the default.
func TestUpgradeUnpinnedManager(t *testing.T) {
	for _, tc := range []struct {
		instMgr, want string
		down          bool
	}{{down: true, want: "m0"}, {instMgr: "", want: LocalManager}, {instMgr: "m2", want: "m2"}} {
		p := newPlacingFake("m0", LocalManager, "m2")
		sup, store, _, id := upgradePassKit(t, p)
		for _, fl := range p.by {
			fl.asm, fl.prepareState = "asm2", KitReady
		}
		if tc.down {
			if err := sup.Teardown(context.Background(), id); err != nil {
				t.Fatal(err)
			}
		} else {
			inst, _ := store.GetInstance(id)
			inst.Manager = tc.instMgr
			if err := store.PutInstance(inst); err != nil {
				t.Fatal(err)
			}
		}
		_ = sup.QueueUpgrade(id, false)
		sup.AdvanceUpgrades(context.Background())
		for n, fl := range p.by {
			if want := map[bool]int{true: 1}[n == tc.want]; fl.prepareCalls != want {
				t.Fatalf("instance manager %q (down %v): prepares on %s = %d, want %d", tc.instMgr, tc.down, n, fl.prepareCalls, want)
			}
		}
	}
}

// A failed prepare waits for the next regular pass: it kicks no pass, so a
// prepare that fails at once (its manager not connected) can't spin the
// upgrade loop.
func TestUpgradePrepareFailureKicksNoPass(t *testing.T) {
	fl := &fakeLauncher{liveness: LivenessAlive, asm: "asm1"}
	sup, _, _, id := upgradePassKit(t, fl)
	fl.asm = "asm2" // stale
	fl.prepareErr = fmt.Errorf("%w: mac-1", ErrManagerUnavailable)
	if err := sup.QueueUpgrade(id, false); err != nil {
		t.Fatal(err)
	}
	<-sup.upgradeKick // QueueUpgrade's own kick

	sup.AdvanceUpgrades(context.Background())

	select {
	case <-sup.upgradeKick:
		t.Fatal("a failed prepare kicked another pass")
	default:
	}
	if got := sup.UpgradeState(id); !strings.Contains(got, "manager unavailable") {
		t.Fatalf("state = %q, want the prepare's failure", got)
	}
}

// An operator's Restart drops a pending upgrade, of a standing session and
// of any other: the new studio runs the current image anyway (COV-1347).
func TestOperatorRestartDropsPendingUpgrade(t *testing.T) {
	t.Run("standing", func(t *testing.T) {
		sup, _, fl, fs, id := staleKit(t)
		ctx := context.Background()
		fl.prepareState = KitPreparing
		_ = sup.QueueUpgrade(id, false)
		sup.AdvanceUpgrades(ctx)
		if st := sup.UpgradeState(id); st != UpgradePreparing {
			t.Fatalf("before the restart: upgrade %q, want preparing", st)
		}
		if err := sup.Restart(ctx, id); err != nil {
			t.Fatal(err)
		}
		if st := sup.UpgradeState(id); st != "" {
			t.Fatalf("after the restart: upgrade %q, want none", st)
		}
		fl.prepareState = KitReady
		sup.AdvanceUpgrades(ctx)
		if len(fs.raised) != 0 || fl.prepareCalls != 1 {
			t.Fatalf("a dropped upgrade went ahead: raised=%v prepares=%d", fs.raised, fl.prepareCalls)
		}
	})
	t.Run("ephemeral", func(t *testing.T) {
		sup, store, p, id := sessionUpgradeKit(t, "")
		ctx := context.Background()
		p.by["m1"].prepareState = KitPreparing
		_ = sup.QueueUpgrade(id, false)
		sup.AdvanceUpgrades(ctx)
		if st := sup.UpgradeState(id); st != UpgradePreparing {
			t.Fatalf("before the restart: upgrade %q, want preparing", st)
		}
		if err := sup.Restart(ctx, id); err != nil {
			t.Fatal(err)
		}
		if got, _ := store.GetInstance(id); got.Phase != PhaseRecovering || sup.UpgradeState(id) != "" {
			t.Fatalf("after the restart: phase %s, upgrade %q; want recovering, none", got.Phase, sup.UpgradeState(id))
		}
	})
}
