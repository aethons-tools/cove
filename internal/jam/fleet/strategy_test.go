package fleet

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/aethons-tools/cove/internal/jam"
)

// roleSpec is a raise placed by a role's list and strategy, naming none.
func roleSpec(strategy string, list ...string) jam.RaiseSpec {
	return jam.RaiseSpec{Role: "r", Placement: jam.Placement{Role: list, Strategy: strategy}}
}

func withStatuses(r *Router, sts ...jam.ManagerStatus) {
	r.SetStatuses(func() []jam.ManagerStatus { return sts })
}

func mem(total, used uint64) *jam.HostStats { return &jam.HostStats{MemTotal: total, MemUsed: used} }

func TestRankByStrategy(t *testing.T) {
	r := placeRouter(t, newFake("a"), newFake("b"), newFake("c"), newFake("d"))
	withStatuses(r,
		jam.ManagerStatus{Name: "a", Capacity: 4, Studios: 3, Host: mem(16, 4)},  // share .75, free 12
		jam.ManagerStatus{Name: "b", Capacity: 4, Studios: 1, Host: mem(16, 12)}, // share .25, free 4
		jam.ManagerStatus{Name: "c", Capacity: 2, Studios: 1},                    // share .5, no memory report
		jam.ManagerStatus{Name: "d", Capacity: 8, Studios: 2, Host: mem(32, 8)},  // share .25, free 24
	)
	for _, tc := range []struct {
		strategy string
		list     []string
		want     []string
	}{
		{jam.PlacementOrdered, []string{"c", "a", "d", "b"}, []string{"c", "a", "d", "b"}},
		{"", []string{"c", "a"}, []string{"c", "a"}},
		{jam.PlacementSpread, []string{"a", "b", "c", "d"}, []string{"b", "d", "c", "a"}},
		{jam.PlacementSpread, []string{"d", "b"}, []string{"d", "b"}}, // tie: list order
		{jam.PlacementRoomiest, []string{"c", "a", "b", "d"}, []string{"d", "a", "b", "c"}},
		{jam.PlacementRoomiest, nil, []string{"d", "a", "b", "c"}}, // no list: every manager
	} {
		got, skipped := r.candidates(roleSpec(tc.strategy, tc.list...).Placement)
		if !slices.Equal(got, tc.want) || len(skipped) != 0 {
			t.Errorf("%s %v: got %v (skipped %v), want %v", tc.strategy, tc.list, got, skipped, tc.want)
		}
	}
}

func TestRankTiesGoToListOrder(t *testing.T) {
	r := placeRouter(t, newFake("a"), newFake("b"), newFake("c"))
	withStatuses(r,
		jam.ManagerStatus{Name: "a", Capacity: 2, Studios: 1, Host: mem(8, 4)},
		jam.ManagerStatus{Name: "b", Capacity: 4, Studios: 2, Host: mem(8, 4)},
		jam.ManagerStatus{Name: "c"}, // no capacity set: none in use; no memory report
	)
	for _, tc := range []struct {
		strategy string
		list     []string
		want     []string
	}{
		{jam.PlacementSpread, []string{"b", "a"}, []string{"b", "a"}},
		{jam.PlacementSpread, []string{"a", "b"}, []string{"a", "b"}},
		{jam.PlacementSpread, []string{"a", "c"}, []string{"c", "a"}},
		{jam.PlacementRoomiest, []string{"b", "a"}, []string{"b", "a"}},
		{jam.PlacementRoomiest, []string{"c", "a"}, []string{"a", "c"}},
	} {
		if got, _ := r.candidates(roleSpec(tc.strategy, tc.list...).Placement); !slices.Equal(got, tc.want) {
			t.Errorf("%s %v: got %v, want %v", tc.strategy, tc.list, got, tc.want)
		}
	}
}

func TestRankSpreadUnlimitedByStudios(t *testing.T) {
	r := placeRouter(t, newFake("a"), newFake("b"), newFake("c"), newFake("d"), newFake("e"))
	withStatuses(r,
		jam.ManagerStatus{Name: "a", Studios: 5}, // no capacity set
		jam.ManagerStatus{Name: "b", Studios: 2}, // no capacity set
		jam.ManagerStatus{Name: "c", Capacity: 4},
		jam.ManagerStatus{Name: "d", Capacity: 4, Studios: 1},
		jam.ManagerStatus{Name: "e", Studios: 2}, // no capacity set, as many studios as b
	)
	for _, tc := range []struct {
		list []string
		want []string
	}{
		{[]string{"a", "b"}, []string{"b", "a"}},
		{[]string{"b", "a"}, []string{"b", "a"}},
		{[]string{"a", "c"}, []string{"a", "c"}},                     // unlimited vs set capacity: list order
		{[]string{"c", "a"}, []string{"c", "a"}},                     // unlimited vs set capacity: list order
		{[]string{"d", "a", "c", "b"}, []string{"b", "c", "a", "d"}}, // unlimited swap places; c keeps its own
		{[]string{"b", "e"}, []string{"b", "e"}},                     // unlimited, same studios: list order
		{[]string{"e", "b"}, []string{"e", "b"}},                     // unlimited, same studios: list order
	} {
		if got, _ := r.candidates(roleSpec(jam.PlacementSpread, tc.list...).Placement); !slices.Equal(got, tc.want) {
			t.Errorf("%v: got %v, want %v", tc.list, got, tc.want)
		}
	}
}

func TestRankWithoutStatusesKeepsOrder(t *testing.T) {
	r := placeRouter(t, newFake("a"), newFake("b"))
	for _, s := range []string{jam.PlacementSpread, jam.PlacementRoomiest} {
		if got, _ := r.candidates(roleSpec(s, "b", "a").Placement); !slices.Equal(got, []string{"b", "a"}) {
			t.Errorf("%s: got %v", s, got)
		}
	}
}

func TestRaiseOnRoleListSkipsUnregistered(t *testing.T) {
	r := placeRouter(t, newFake("a"), newFake("b"))
	p, err := r.RaiseOn(context.Background(), roleSpec(jam.PlacementOrdered, "ghost", "b"), jam.LaunchCreds{})
	if err != nil || p.Manager != "b" {
		t.Fatalf("got %+v, %v", p, err)
	}
}

func TestRaiseOnRoleListNeverLeavesIt(t *testing.T) {
	a, b := newFake("a"), newFake("b")
	b.avail.Store(false)
	r := placeRouter(t, a, b)
	_, err := r.RaiseOn(context.Background(), roleSpec(jam.PlacementOrdered, "ghost", "b"), jam.LaunchCreds{})
	var noMgr *jam.NoManagerError
	if !errors.As(err, &noMgr) {
		t.Fatalf("err = %v", err)
	}
	if want := []string{"ghost: not registered", "b: unavailable"}; !slices.Equal(noMgr.Reasons, want) {
		t.Fatalf("reasons = %v", noMgr.Reasons)
	}
	if got := a.get(&a.raised); len(got) != 0 {
		t.Fatalf("raised on a, which the list leaves out: %v", got)
	}
}

func TestRaiseOnFirstRankedThenNextOnDecline(t *testing.T) {
	a, b, c := newFake("a"), newFake("b"), newFake("c")
	r := placeRouter(t, a, b, c)
	withStatuses(r,
		jam.ManagerStatus{Name: "a", Host: mem(8, 6)},
		jam.ManagerStatus{Name: "b", Host: mem(8, 1)},
		jam.ManagerStatus{Name: "c", Host: mem(8, 3)},
	)
	p, err := r.RaiseOn(context.Background(), roleSpec(jam.PlacementRoomiest, "a", "b", "c"), jam.LaunchCreds{})
	if err != nil || p.Manager != "b" {
		t.Fatalf("got %+v, %v", p, err)
	}
	b.raiseErr = errors.New("at capacity")
	p, err = r.RaiseOn(context.Background(), roleSpec(jam.PlacementRoomiest, "a", "b", "c"), jam.LaunchCreds{})
	if err != nil || p.Manager != "c" {
		t.Fatalf("after b declines: got %+v, %v", p, err)
	}
}

func TestRaiseOnNamedReplacesStrategy(t *testing.T) {
	r := placeRouter(t, newFake("a"), newFake("b"))
	withStatuses(r, jam.ManagerStatus{Name: "a", Host: mem(8, 7)}, jam.ManagerStatus{Name: "b", Host: mem(8, 1)})
	sp := roleSpec(jam.PlacementRoomiest, "a", "b")
	sp.Placement.Managers = []string{"a", "b"}
	p, err := r.RaiseOn(context.Background(), sp, jam.LaunchCreds{})
	if err != nil || p.Manager != "a" {
		t.Fatalf("got %+v, %v", p, err)
	}
}

var errNo = errors.New("at capacity")
