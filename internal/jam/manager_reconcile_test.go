package jam

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"
)

func putMgrInst(t *testing.T, store Store, id, mgr, loc string, ph Phase) {
	t.Helper()
	if err := store.PutInstance(Instance{ActorID: id, Role: "guest", Manager: mgr, Location: loc, Phase: ph}); err != nil {
		t.Fatal(err)
	}
}

func phaseOf(t *testing.T, store Store, id string) Phase {
	t.Helper()
	i, ok := store.GetInstance(id)
	if !ok {
		t.Fatalf("instance %s missing", id)
	}
	return i.Phase
}

func TestReconcileManagerMarksMissingLost(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{})
	putMgrInst(t, store, "x1", "m", "L1", PhaseLive)
	got := sup.ReconcileManager("m", ManagerInventory{})
	if !slices.Equal(got.Lost, []string{"x1"}) {
		t.Fatalf("Lost = %v", got.Lost)
	}
	if p := phaseOf(t, store, "x1"); p != PhaseLost {
		t.Fatalf("phase = %s", p)
	}
}

func TestReconcileManagerLocationMismatch(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{})
	putMgrInst(t, store, "x1", "m", "L1", PhaseLive)
	got := sup.ReconcileManager("m", ManagerInventory{Studios: []ManagedStudio{{ActorID: "x1", Location: "L2"}}})
	if phaseOf(t, store, "x1") != PhaseLost || !slices.Equal(got.Lost, []string{"x1"}) {
		t.Fatalf("got %+v", got)
	}
	if !slices.Equal(got.Strays, []ManagedStudio{{ActorID: "x1", Location: "L2"}}) {
		t.Fatalf("Strays = %v", got.Strays)
	}
}

func TestReconcileManagerIgnoresOtherManagers(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{})
	putMgrInst(t, store, "y1", "n", "L", PhaseLive)
	putMgrInst(t, store, "z1", "", "L", PhaseLive)
	got := sup.ReconcileManager("m", ManagerInventory{})
	if len(got.Lost) != 0 || phaseOf(t, store, "y1") != PhaseLive || phaseOf(t, store, "z1") != PhaseLive {
		t.Fatalf("got %+v", got)
	}
}

func TestReconcileManagerKeepsIdledPresent(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{})
	putMgrInst(t, store, "x1", "m", "L1", PhaseIdled)
	got := sup.ReconcileManager("m", ManagerInventory{Studios: []ManagedStudio{{ActorID: "x1", Location: "L1"}}})
	if phaseOf(t, store, "x1") != PhaseIdled || len(got.Lost) != 0 || len(got.Strays) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestReconcileManagerRaisingUntouched(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{})
	putMgrInst(t, store, "r1", "m", "", PhaseRaising)
	putMgrInst(t, store, "r2", "m", "", PhaseRaising)
	got := sup.ReconcileManager("m", ManagerInventory{Studios: []ManagedStudio{{ActorID: "r2", Location: "Lr"}}})
	if phaseOf(t, store, "r1") != PhaseRaising || phaseOf(t, store, "r2") != PhaseRaising {
		t.Fatalf("raising changed: %+v", got)
	}
	if len(got.Lost) != 0 || len(got.Strays) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestReconcileManagerStrays(t *testing.T) {
	f := &fakeLauncher{}
	sup, _, _ := supTestKit(t, f)
	got := sup.ReconcileManager("m", ManagerInventory{Studios: []ManagedStudio{{ActorID: "q", Location: "Lq"}}})
	if !slices.Equal(got.Strays, []ManagedStudio{{ActorID: "q", Location: "Lq"}}) {
		t.Fatalf("Strays = %v", got.Strays)
	}
	if len(f.tornDown) != 0 {
		t.Fatalf("teardown called: %v", f.tornDown)
	}
}

func TestReconcileManagerTerminatingNotStray(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{})
	putMgrInst(t, store, "t1", "m", "L1", PhaseTerminating)
	got := sup.ReconcileManager("m", ManagerInventory{Studios: []ManagedStudio{{ActorID: "t1", Location: "L1"}}})
	if len(got.Strays) != 0 || len(got.Lost) != 0 || phaseOf(t, store, "t1") != PhaseTerminating {
		t.Fatalf("got %+v", got)
	}
}

func TestReconcileManagerMissingState(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{})
	pid, _ := ProjectIDOf(store, "default")
	if err := store.PutStandingSession(pid, "guest", "spider", "s1"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetStandingSessionManager(pid, "guest", "spider", "m"); err != nil {
		t.Fatal(err)
	}
	got := sup.ReconcileManager("m", ManagerInventory{StateOwners: []string{}})
	if !slices.Equal(got.MissingState, []string{"s1"}) {
		t.Fatalf("MissingState = %v", got.MissingState)
	}
	if store.StandingSessionManager(pid, "guest", "spider") != "m" {
		t.Fatal("pin dropped")
	}
	got = sup.ReconcileManager("m", ManagerInventory{StateOwners: []string{"s1"}})
	if len(got.MissingState) != 0 {
		t.Fatalf("MissingState = %v", got.MissingState)
	}
}

func TestForgetManagerMarksItsStudiosLost(t *testing.T) {
	sup, store, _ := supTestKit(t, &fakeLauncher{})
	putMgrInst(t, store, "a", "m", "L", PhaseLive)
	putMgrInst(t, store, "b", "m", "L", PhaseIdled)
	putMgrInst(t, store, "c", "m", "L", PhaseRaising)
	putMgrInst(t, store, "d", "m", "L", PhaseTerminating)
	putMgrInst(t, store, "e", "m", "L", PhaseGone)
	putMgrInst(t, store, "f", "n", "L", PhaseLive)
	putMgrInst(t, store, "g", "", "L", PhaseLive)
	got := sup.ForgetManager("m")
	if !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Fatalf("ForgetManager = %v, want [a b c]", got)
	}
	for id, want := range map[string]Phase{"a": PhaseLost, "b": PhaseLost, "c": PhaseLost, "d": PhaseTerminating, "e": PhaseGone, "f": PhaseLive, "g": PhaseLive} {
		if p := phaseOf(t, store, id); p != want {
			t.Errorf("%s phase = %s, want %s", id, p, want)
		}
	}
}

// A stray Jam has no record of is torn down once it has been a stray for
// strayGrace; one a standing declaration names, one with a raise in flight,
// and one with an instance record are left (COV-1305).
func TestReconcileTearsDownStraysAfterGrace(t *testing.T) {
	rl := &removerLauncher{fakeLauncher: &fakeLauncher{liveness: LivenessAlive}}
	sup, store, _ := supTestKit(t, rl)
	now := time.Unix(10000, 0)
	sup.now = func() time.Time { return now }
	if err := AddStanding(store, "default", "guest", StandingSession{Name: "bot", Prompt: "p"}); err != nil {
		t.Fatal(err)
	}
	standing := SeedStandingSession(store, "default", "guest", "bot")
	if err := store.AddActor(Actor{ID: "raising1", TokenHash: "deadbeef", Grants: []Grant{{Project: "default", Role: "guest"}}}); err != nil {
		t.Fatal(err)
	}
	putMgrInst(t, store, "x1", "n", "L", PhaseLive) // recorded on another manager
	inv := ManagerInventory{Studios: []ManagedStudio{
		{ActorID: "gone1", Location: "L"}, {ActorID: standing, Location: "L"},
		{ActorID: "raising1", Location: "L"}, {ActorID: "x1", Location: "L"},
	}}
	sup.ReconcileManager("m", inv)

	now = now.Add(strayGrace - time.Second)
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(rl.removed) != 0 {
		t.Fatalf("removed %v within the grace period", rl.removed)
	}

	sup.ReconcileManager("m", inv) // a reconnect keeps the first-seen time
	now = now.Add(time.Second)
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rl.removed, []string{"gone1"}) {
		t.Fatalf("removed = %v, want [gone1]", rl.removed)
	}
	if len(rl.tornDown) != 0 {
		t.Fatalf("tornDown = %v: a recorded studio must never get a full teardown", rl.tornDown)
	}
	if _, ok := store.GetInstance("x1"); !ok {
		t.Fatal("x1's instance must be kept")
	}
	if _, ok := sup.strays["raising1"]; !ok {
		t.Fatal("a stray with a raise in flight stays marked until its instance lands")
	}
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(rl.removed) != 1 {
		t.Fatalf("a torn-down stray must be forgotten; removed = %v", rl.removed)
	}
}

// A stray the manager no longer reports when it reconnects is forgotten, and
// a failed removal is retried on the next pass.
func TestReconcileStrayForgottenAndRetried(t *testing.T) {
	rl := &removerLauncher{fakeLauncher: &fakeLauncher{}}
	sup, _, _ := supTestKit(t, rl)
	now := time.Unix(10000, 0)
	sup.now = func() time.Time { return now }
	sup.ReconcileManager("m", ManagerInventory{Studios: []ManagedStudio{{ActorID: "a1", Location: "L"}, {ActorID: "b1", Location: "L"}}})
	sup.ReconcileManager("m", ManagerInventory{Studios: []ManagedStudio{{ActorID: "b1", Location: "L"}}})
	now = now.Add(strayGrace)
	rl.err = errors.New("docker down")
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	rl.err = nil
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rl.removed, []string{"b1", "b1"}) {
		t.Fatalf("removed = %v, want b1 tried twice and a1 forgotten", rl.removed)
	}
}

// checkedRemover is a removerLauncher that knows its managers' availability
// (as fleet.Router does).
type checkedRemover struct {
	*removerLauncher
	mgrErr map[string]error
}

func (c *checkedRemover) ManagerErr(name string) error { return c.mgrErr[name] }

// A due stray whose manager is away waits for it (RemoveStudio would skip
// it and remove nothing); one whose manager is no longer registered is
// forgotten.
func TestReconcileStrayWaitsForItsManager(t *testing.T) {
	rl := &checkedRemover{removerLauncher: &removerLauncher{fakeLauncher: &fakeLauncher{}}, mgrErr: map[string]error{
		"m": fmt.Errorf("%w: m", ErrManagerUnavailable),
		"n": fmt.Errorf("%w: n", ErrUnknownManager),
	}}
	sup, _, _ := supTestKit(t, rl)
	now := time.Unix(10000, 0)
	sup.now = func() time.Time { return now }
	sup.ReconcileManager("m", ManagerInventory{Studios: []ManagedStudio{{ActorID: "a1", Location: "L"}}})
	sup.ReconcileManager("n", ManagerInventory{Studios: []ManagedStudio{{ActorID: "b1", Location: "L"}}})
	now = now.Add(strayGrace)
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(rl.removed) != 0 {
		t.Fatalf("removed = %v, want none", rl.removed)
	}
	if _, ok := sup.strays["b1"]; ok {
		t.Fatal("a stray on an unregistered manager must be forgotten")
	}
	delete(rl.mgrErr, "m") // m is back
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rl.removed, []string{"a1"}) {
		t.Fatalf("removed = %v, want [a1] once m is back", rl.removed)
	}
}

// Another manager reporting the same stray keeps its first-seen time.
func TestReconcileStrayKeepsEarliestAcrossManagers(t *testing.T) {
	rl := &removerLauncher{fakeLauncher: &fakeLauncher{}}
	sup, _, _ := supTestKit(t, rl)
	now := time.Unix(10000, 0)
	sup.now = func() time.Time { return now }
	sup.ReconcileManager("m", ManagerInventory{Studios: []ManagedStudio{{ActorID: "a1", Location: "L"}}})
	now = now.Add(strayGrace / 2)
	sup.ReconcileManager("n", ManagerInventory{Studios: []ManagedStudio{{ActorID: "a1", Location: "L"}}})
	now = now.Add(strayGrace / 2)
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rl.removed, []string{"a1"}) {
		t.Fatalf("removed = %v, want [a1]", rl.removed)
	}
}

// onRemover removes a studio on a named manager (StudioRemoverOn, as
// fleet.Router does), erroring for the managers in mgrErr.
type onRemover struct {
	*fakeLauncher
	mgrErr  map[string]error
	removed []string // manager/actor
}

func (o *onRemover) RemoveStudioOn(_ context.Context, manager, actorID string) error {
	if err := o.mgrErr[manager]; err != nil {
		return err
	}
	o.removed = append(o.removed, manager+"/"+actorID)
	return nil
}

// A stray whose manager drops before the removal reaches it stays marked,
// with no "torn down" log, and is removed once the manager is back; one
// whose manager is no longer registered is forgotten (COV-1321).
func TestReconcileStrayRemovalMustReachItsManager(t *testing.T) {
	rl := &onRemover{fakeLauncher: &fakeLauncher{}, mgrErr: map[string]error{
		"m": fmt.Errorf("%w: m", ErrManagerUnavailable),
		"n": fmt.Errorf("%w: n", ErrUnknownManager),
	}}
	sup, _, _ := supTestKit(t, rl)
	var logs bytes.Buffer
	sup.log = slog.New(slog.NewTextHandler(&logs, nil))
	now := time.Unix(10000, 0)
	sup.now = func() time.Time { return now }
	sup.ReconcileManager("m", ManagerInventory{Studios: []ManagedStudio{{ActorID: "a1", Location: "L"}}})
	sup.ReconcileManager("n", ManagerInventory{Studios: []ManagedStudio{{ActorID: "b1", Location: "L"}}})
	now = now.Add(strayGrace)
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(rl.removed) != 0 {
		t.Fatalf("removed = %v, want none", rl.removed)
	}
	if strings.Contains(logs.String(), "stray studio torn down") {
		t.Fatalf("logged a teardown that didn't happen:\n%s", logs.String())
	}
	if _, ok := sup.strays["a1"]; !ok {
		t.Fatal("a stray whose removal didn't reach its manager must stay marked")
	}
	if _, ok := sup.strays["b1"]; ok {
		t.Fatal("a stray on an unregistered manager must be forgotten")
	}
	delete(rl.mgrErr, "m") // m is back
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rl.removed, []string{"m/a1"}) {
		t.Fatalf("removed = %v, want [m/a1] once m is back", rl.removed)
	}
	if _, ok := sup.strays["a1"]; ok || !strings.Contains(logs.String(), "stray studio torn down") {
		t.Fatal("a removed stray must be logged and forgotten")
	}
}

// Two managers reporting one stray id: it is marked with the last to report
// it, the reap waits on that manager while it is away, and removes the
// studio there alone, never on the earlier reporter (COV-1321).
func TestReconcileStrayRemovedOnLastReporter(t *testing.T) {
	rl := &onRemover{fakeLauncher: &fakeLauncher{}, mgrErr: map[string]error{
		"n": fmt.Errorf("%w: n", ErrManagerUnavailable),
	}}
	sup, _, _ := supTestKit(t, rl)
	now := time.Unix(10000, 0)
	sup.now = func() time.Time { return now }
	sup.ReconcileManager("m", ManagerInventory{Studios: []ManagedStudio{{ActorID: "a1", Location: "L"}}})
	sup.ReconcileManager("n", ManagerInventory{Studios: []ManagedStudio{{ActorID: "a1", Location: "L"}}})
	if got := sup.strays["a1"].manager; got != "n" {
		t.Fatalf("marked on %q, want the last reporter n", got)
	}
	now = now.Add(strayGrace)
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(rl.removed) != 0 {
		t.Fatalf("removed = %v while n is away, want none", rl.removed)
	}
	delete(rl.mgrErr, "n")
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rl.removed, []string{"n/a1"}) {
		t.Fatalf("removed = %v, want [n/a1]", rl.removed)
	}
}

// hangingRemover is a fake manager whose removal of a stray in hang never
// answers until its context ends (or release closes).
type hangingRemover struct{ *tearLauncher }

func (h hangingRemover) RemoveStudioOn(ctx context.Context, _, actorID string) error {
	return h.Teardown(ctx, Instance{ActorID: actorID})
}

// A stray whose removal never answers doesn't hold up the pass: it runs
// beside it, at most one attempt in flight, and the stray stays marked.
func TestReconcileNotHeldUpByHangingStrayRemoval(t *testing.T) {
	f := newTearLauncher()
	f.hang["s1"] = true
	sup, store, clk := supTestKit(t, hangingRemover{f})
	sup.reconcile = 200 * time.Millisecond
	t.Cleanup(func() { releaseTeardowns(t, sup, f) })
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "live", Role: "guest"}); err != nil {
		t.Fatal(err)
	}
	sup.ReconcileManager("m", ManagerInventory{Studios: []ManagedStudio{{ActorID: "s1", Location: "L"}}})
	*clk = clk.Add(strayGrace)
	reconcileNotHeldUp(t, sup, store, clk, f, "s1")
	sup.strayMu.Lock()
	_, marked := sup.strays["s1"]
	sup.strayMu.Unlock()
	if !marked {
		t.Fatal("a stray whose removal hangs must stay marked")
	}
}
