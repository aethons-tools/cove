package fleet

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// placedSupervisor is a jam.Supervisor over a Router holding ms, with a guest
// role whose placement is p.
func placedSupervisor(t *testing.T, p jam.PlacementPolicy, ms ...*fakeManager) (*jam.Supervisor, jam.Store, *Router, *time.Time) {
	t.Helper()
	store := jam.NewMemStore()
	if err := store.PutRole("default", jam.Role{Name: "guest", Scope: jam.Scope{Destinations: []string{"anthropic"}, TTL: time.Hour}, Placement: p}); err != nil {
		t.Fatal(err)
	}
	r := newRouter()
	for _, m := range ms {
		mustAdd(t, r, m)
	}
	clk := time.Unix(1000, 0).UTC()
	sup := jam.NewSupervisor(store, r, "holder-A", time.Minute, 30*time.Second,
		func() time.Time { return clk }, slog.New(slog.DiscardHandler))
	return sup, store, r, &clk
}

func setRolePlacement(t *testing.T, store jam.Store, p jam.PlacementPolicy) {
	t.Helper()
	role, _ := store.GetRole("default", "guest")
	role.Placement = p
	if err := store.PutRole("default", role); err != nil {
		t.Fatal(err)
	}
}

func TestRaisePlacesByRolePlacement(t *testing.T) {
	m0, m1, m2 := newFake("m0"), newFake("m1"), newFake("m2")
	sup, _, r, _ := placedSupervisor(t, jam.PlacementPolicy{Strategy: jam.PlacementRoomiest, Managers: []string{"ghost", "m0", "m1"}}, m0, m1, m2)
	withStatuses(r,
		jam.ManagerStatus{Name: "m0", Host: mem(8, 6)},
		jam.ManagerStatus{Name: "m1", Host: mem(8, 2)},
		jam.ManagerStatus{Name: "m2", Host: mem(64, 0)}, // roomiest, but not listed
	)
	inst, _, _, err := sup.Raise(context.Background(), jam.RaiseSpec{ActorID: "w1", Role: "guest"})
	if err != nil || inst.Manager != "m1" {
		t.Fatalf("manager = %q, %v; want m1", inst.Manager, err)
	}
	m1.raiseErr = errNo
	inst, _, _, err = sup.Raise(context.Background(), jam.RaiseSpec{ActorID: "w2", Role: "guest"})
	if err != nil || inst.Manager != "m0" {
		t.Fatalf("after m1 declines: manager = %q, %v; want m0", inst.Manager, err)
	}
	m0.raiseErr = errNo
	if _, _, _, err := sup.Raise(context.Background(), jam.RaiseSpec{ActorID: "w3", Role: "guest"}); err == nil {
		t.Fatal("placed outside the role's list")
	}
	if got := m2.get(&m2.raised); len(got) != 0 {
		t.Fatalf("raised on m2, which the role leaves out: %v", got)
	}
}

func TestRaiseRefusesNamedManagerOutsideRolePlacement(t *testing.T) {
	m0, m1 := newFake("m0"), newFake("m1")
	sup, store, _, _ := placedSupervisor(t, jam.PlacementPolicy{Managers: []string{"m0"}}, m0, m1)
	_, _, _, err := sup.Raise(context.Background(), jam.RaiseSpec{ActorID: "w1", Role: "guest", Placement: jam.Placement{Managers: []string{"m1"}}})
	if err == nil || err.Error() != "manager m1 is not in role guest's placement" {
		t.Fatalf("err = %v", err)
	}
	if len(store.ListActors()) != 0 || len(m1.get(&m1.raised)) != 0 {
		t.Fatal("a refused raise enrolled or raised")
	}
	// Named managers replace the strategy, in their order.
	setRolePlacement(t, store, jam.PlacementPolicy{Managers: []string{"m0", "m1"}})
	inst, _, _, err := sup.Raise(context.Background(), jam.RaiseSpec{ActorID: "w2", Role: "guest", Placement: jam.Placement{Managers: []string{"m1", "m0"}}})
	if err != nil || inst.Manager != "m1" {
		t.Fatalf("manager = %q, %v; want m1", inst.Manager, err)
	}
}

func TestStandingPinOutsideRolePlacementIsCleared(t *testing.T) {
	m0, m1 := newFake("m0"), newFake("m1")
	sup, store, _, _ := placedSupervisor(t, jam.PlacementPolicy{Managers: []string{"m1"}}, m0, m1)
	pid, _ := jam.ProjectIDOf(store, "default")
	sid := string(ident.New(ident.Session))
	if err := store.PutStandingSession(pid, "guest", "spider", sid); err != nil {
		t.Fatal(err)
	}
	if err := store.SetStandingSessionManager(pid, "guest", "spider", "m0"); err != nil {
		t.Fatal(err)
	}
	inst, _, _, err := sup.Raise(context.Background(), jam.RaiseSpec{ActorID: sid, Role: "guest", Name: "spider", SessionKind: jam.SessionKindStanding})
	if err != nil || inst.Manager != "m1" {
		t.Fatalf("manager = %q, %v; want m1", inst.Manager, err)
	}
	if got := store.StandingSessionManager(pid, "guest", "spider"); got != "m1" {
		t.Fatalf("pin = %q, want m1", got)
	}
}

func TestStandingPinInRolePlacementHolds(t *testing.T) {
	m0, m1 := newFake("m0"), newFake("m1")
	sup, store, _, _ := placedSupervisor(t, jam.PlacementPolicy{Managers: []string{"m1", "m0"}}, m0, m1)
	pid, _ := jam.ProjectIDOf(store, "default")
	sid := string(ident.New(ident.Session))
	if err := store.PutStandingSession(pid, "guest", "spider", sid); err != nil {
		t.Fatal(err)
	}
	if err := store.SetStandingSessionManager(pid, "guest", "spider", "m0"); err != nil {
		t.Fatal(err)
	}
	inst, _, _, err := sup.Raise(context.Background(), jam.RaiseSpec{ActorID: sid, Role: "guest", Name: "spider", SessionKind: jam.SessionKindStanding})
	if err != nil || inst.Manager != "m0" {
		t.Fatalf("manager = %q, %v; want the pin m0", inst.Manager, err)
	}
}

// recoverOn marks w1 recovering on manager, due now.
func recoverOn(t *testing.T, store jam.Store, clk time.Time, manager string) {
	t.Helper()
	inst, ok := store.GetInstance("w1")
	if !ok {
		t.Fatal("no w1")
	}
	inst.Phase, inst.Manager, inst.Lease = jam.PhaseRecovering, manager, jam.Lease{}
	inst.Recovery = &jam.Recovery{Since: clk, Next: clk}
	if err := store.PutInstance(inst); err != nil {
		t.Fatal(err)
	}
	for _, a := range store.ListActors() {
		if err := store.RemoveActor(a.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRecoveryKeepsManagerTheRoleLists(t *testing.T) {
	m0, m1 := newFake("m0"), newFake("m1")
	sup, store, _, clk := placedSupervisor(t, jam.PlacementPolicy{Managers: []string{"m1", "m0"}}, m0, m1)
	if _, _, _, err := sup.Raise(context.Background(), jam.RaiseSpec{ActorID: "w1", Role: "guest"}); err != nil {
		t.Fatal(err)
	}
	recoverOn(t, store, *clk, "m0")
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, ok := store.GetInstance("w1")
	if !ok || got.Phase != jam.PhaseLive || got.Manager != "m0" {
		t.Fatalf("instance = %+v, %v; want live on m0", got, ok)
	}
}

// A session whose studio dies on a manager its role no longer lists is
// placed afresh on a listed one, told of the move; the prompt it keeps for a
// later recovery is its own.
func TestRecoveryMovesSessionOffManagerTheRoleNoLongerLists(t *testing.T) {
	m0, m1 := newFake("m0"), newFake("m1")
	sup, store, _, clk := placedSupervisor(t, jam.PlacementPolicy{}, m0, m1)
	if _, _, _, err := sup.Raise(context.Background(), jam.RaiseSpec{ActorID: "w1", Role: "guest", Prompt: "do COV-1"}); err != nil {
		t.Fatal(err)
	}
	setRolePlacement(t, store, jam.PlacementPolicy{Managers: []string{"m1"}})
	recoverOn(t, store, *clk, "m0")
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, ok := store.GetInstance("w1")
	if !ok || got.Phase != jam.PhaseLive || got.Manager != "m1" || got.RaisePrompt != "do COV-1" {
		t.Fatalf("instance = %+v, %v; want live on m1, its prompt kept", got, ok)
	}
	prompts := m1.get(&m1.prompts)
	if len(prompts) != 1 || !strings.Contains(prompts[0], "from manager m0 to manager m1") ||
		!strings.Contains(prompts[0], "stayed on m0") || !strings.HasSuffix(prompts[0], "do COV-1") {
		t.Fatalf("prompts on m1 = %q; want the move, then the prompt", prompts)
	}
}

func TestPlacementChangeMovesNoRunningStudio(t *testing.T) {
	m0, m1 := newFake("m0"), newFake("m1")
	sup, store, _, _ := placedSupervisor(t, jam.PlacementPolicy{Managers: []string{"m0"}}, m0, m1)
	if _, _, _, err := sup.Raise(context.Background(), jam.RaiseSpec{ActorID: "w1", Role: "guest"}); err != nil {
		t.Fatal(err)
	}
	setRolePlacement(t, store, jam.PlacementPolicy{Managers: []string{"m1"}})
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, ok := store.GetInstance("w1")
	if !ok || got.Phase != jam.PhaseLive || got.Manager != "m0" {
		t.Fatalf("instance = %+v, %v; want still live on m0", got, ok)
	}
	if n := len(m0.get(&m0.tornDown)); n != 0 || !slices.Equal(m1.get(&m1.raised), nil) {
		t.Fatalf("torn down %d on m0, raised %v on m1", n, m1.get(&m1.raised))
	}
}
