package jam

import (
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParsePlacement(t *testing.T) {
	got, err := ParsePlacement([]string{"a", "b"}, "2m")
	if err != nil || !reflect.DeepEqual(got, Placement{Managers: []string{"a", "b"}, Timeout: 2 * time.Minute}) {
		t.Fatalf("ParsePlacement = %+v, %v", got, err)
	}
	got, err = ParsePlacement(nil, "")
	if err != nil || !reflect.DeepEqual(got, Placement{}) {
		t.Fatalf("zero ParsePlacement = %+v, %v", got, err)
	}
	for _, bad := range []string{"-1s", "soon"} {
		if _, err := ParsePlacement(nil, bad); err == nil {
			t.Errorf("timeout %q: want an error", bad)
		}
	}
}

func placingAdmin(t *testing.T, store Store, sup *Supervisor, alloc SessionAllocator) http.Handler {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	op := "auth0|alice"
	return NewAdminHandler(store, sup, alloc, switchOperator{id: &op}, func(string) bool { return true }, nil, log, nil)
}

func TestPostCovesPassesPlacement(t *testing.T) {
	p := newPlacingFake("a", "b")
	sup, store, _ := supTestKit(t, p)
	h := placingAdmin(t, store, sup, nil)
	rec := doJSON(t, h, "POST", "/admin/coves", CoveRaiseBody{ID: "w1", Role: "guest", Managers: []string{"b"}, PlacementTimeout: "0s"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("raise = %d %s", rec.Code, rec.Body.String())
	}
	if got := p.by["b"].gotSpec.Placement.Managers; !reflect.DeepEqual(got, []string{"b"}) {
		t.Fatalf("placement managers = %v, want [b]", got)
	}
	if inst, _ := store.GetInstance(ResolveSession(store, "w1")); inst.Manager != "b" {
		t.Fatalf("instance manager = %q, want b", inst.Manager)
	}
}

func TestPostCovesBadPlacementTimeout400(t *testing.T) {
	p := newPlacingFake("a")
	sup, store, _ := supTestKit(t, p)
	h := placingAdmin(t, store, sup, nil)
	rec := doJSON(t, h, "POST", "/admin/coves", CoveRaiseBody{ID: "w1", Role: "guest", PlacementTimeout: "-5s"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("raise = %d %s, want 400", rec.Code, rec.Body.String())
	}
	if len(p.by["a"].raised) != 0 {
		t.Fatal("a raise happened")
	}
}

func TestPersonalSessionPassesPlacement(t *testing.T) {
	k := newSessionKit(t)
	p := newPlacingFake("a", "b")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sup := NewSupervisor(k.store, p, "holder-placing", time.Minute, 30*time.Second, nil, log)
	h := placingAdmin(t, k.store, sup, k.alloc)
	rec := doJSON(t, h, "POST", "/admin/sessions/personal", PersonalSessionBody{Project: "acme", Role: "pair", Prompt: "hi", Managers: []string{"b"}, PlacementTimeout: "10s"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("request = %d %s", rec.Code, rec.Body.String())
	}
	spec := p.by["b"].gotSpec
	if !reflect.DeepEqual(spec.Placement, Placement{Managers: []string{"b"}, Timeout: 10 * time.Second}) {
		t.Fatalf("placement = %+v", spec.Placement)
	}
	// A bad timeout is refused before any slot is granted.
	n := len(k.alloc.grants)
	rec = doJSON(t, h, "POST", "/admin/sessions/personal", PersonalSessionBody{Project: "acme", Role: "pair", PlacementTimeout: "soon"})
	if rec.Code != http.StatusBadRequest || len(k.alloc.grants) != n {
		t.Fatalf("bad timeout = %d, grants %d -> %d", rec.Code, n, len(k.alloc.grants))
	}
}

func TestCoveSummaryCarriesManager(t *testing.T) {
	store := NewMemStore()
	if err := store.PutInstance(Instance{ActorID: "w1", Role: "guest", Manager: "b", Phase: PhaseLive}); err != nil {
		t.Fatal(err)
	}
	got := CoveSummaries(store, nil)
	if len(got) != 1 || got[0].Manager != "b" {
		t.Fatalf("summaries = %+v", got)
	}
}

// setPlacement gives project/role the placement p.
func setPlacement(t *testing.T, store Store, project, role string, p PlacementPolicy) {
	t.Helper()
	r, ok := store.GetRole(project, role)
	if !ok {
		t.Fatalf("no role %s/%s", project, role)
	}
	r.Placement = p
	if err := store.PutRole(project, r); err != nil {
		t.Fatal(err)
	}
}

func TestPostCovesRefusesManagerOutsideRolePlacement(t *testing.T) {
	p := newPlacingFake("a", "b")
	sup, store, _ := supTestKit(t, p)
	setPlacement(t, store, "default", "guest", PlacementPolicy{Managers: []string{"a"}})
	h := placingAdmin(t, store, sup, nil)
	rec := doJSON(t, h, "POST", "/admin/coves", CoveRaiseBody{ID: "w1", Role: "guest", Managers: []string{"a", "b"}})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "manager b is not in role guest's placement") {
		t.Fatalf("raise = %d %s, want 400 naming b", rec.Code, rec.Body.String())
	}
	if len(p.by["a"].raised)+len(p.by["b"].raised) != 0 || len(store.ListActors()) != 0 {
		t.Fatal("a refused raise raised or enrolled")
	}
}

func TestPostCovesFillsRolePlacement(t *testing.T) {
	p := newPlacingFake("a", "b")
	sup, store, _ := supTestKit(t, p)
	setPlacement(t, store, "default", "guest", PlacementPolicy{Strategy: PlacementSpread, Managers: []string{"b", "a"}})
	h := placingAdmin(t, store, sup, nil)
	if rec := doJSON(t, h, "POST", "/admin/coves", CoveRaiseBody{ID: "w1", Role: "guest"}); rec.Code != http.StatusCreated {
		t.Fatalf("raise = %d %s", rec.Code, rec.Body.String())
	}
	want := Placement{Role: []string{"b", "a"}, Strategy: PlacementSpread}
	if got := p.by["b"].gotSpec.Placement; !reflect.DeepEqual(got, want) {
		t.Fatalf("placement = %+v, want %+v", got, want)
	}
}

func TestPersonalSessionRefusesManagerOutsideRolePlacement(t *testing.T) {
	k := newSessionKit(t)
	setPlacement(t, k.store, "acme", "pair", PlacementPolicy{Managers: []string{"a"}})
	p := newPlacingFake("a", "b")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sup := NewSupervisor(k.store, p, "holder-placing", time.Minute, 30*time.Second, nil, log)
	h := placingAdmin(t, k.store, sup, k.alloc)
	n := len(k.alloc.grants)
	rec := doJSON(t, h, "POST", "/admin/sessions/personal", PersonalSessionBody{Project: "acme", Role: "pair", Prompt: "hi", Managers: []string{"b"}})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "manager b is not in role pair's placement") || len(k.alloc.grants) != n {
		t.Fatalf("request = %d %s, grants %d -> %d; want 400 before any grant", rec.Code, rec.Body.String(), n, len(k.alloc.grants))
	}
}

func TestPlacementApplyRole(t *testing.T) {
	role := Role{Name: "r", Placement: PlacementPolicy{Strategy: PlacementRoomiest, Managers: []string{"a", "b"}}}
	p := Placement{Timeout: time.Second}
	if err := p.ApplyRole(role); err != nil || !reflect.DeepEqual(p, Placement{Timeout: time.Second, Role: []string{"a", "b"}, Strategy: PlacementRoomiest}) {
		t.Fatalf("none named: %+v, %v", p, err)
	}
	p = Placement{Managers: []string{"b"}}
	if err := p.ApplyRole(role); err != nil || !reflect.DeepEqual(p, Placement{Managers: []string{"b"}}) {
		t.Fatalf("named in list: %+v, %v", p, err)
	}
	p = Placement{Managers: []string{"b", "c"}}
	err := p.ApplyRole(role)
	if err == nil || err.Error() != "manager c is not in role r's placement" || WriteStatus(err, 0) != http.StatusBadRequest {
		t.Fatalf("named outside list: %v", err)
	}
	p = Placement{Managers: []string{"z"}}
	if err := p.ApplyRole(Role{Name: "any"}); err != nil {
		t.Fatalf("a role with no list allows any: %v", err)
	}
	p = Placement{}
	if err := p.ApplyRole(Role{Name: "any"}); err != nil || !reflect.DeepEqual(p, Placement{Strategy: PlacementOrdered}) {
		t.Fatalf("no list: %+v, %v", p, err)
	}
}
