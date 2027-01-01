package jam

import (
	"context"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/studio"
)

// withKit makes a kit, asking for docker or not, the default the test
// roles raise from.
func withKit(t *testing.T, sup *Supervisor, store Store, name string, docker bool) {
	t.Helper()
	ref, err := EnsureStudioKit(store, name, studio.StudioKit{Kind: studio.Kind, Egress: []string{"github.com"}, Docker: docker})
	if err != nil {
		t.Fatal(err)
	}
	sup.SetDefaultStudioKit(ref)
}

// The kit, not the caller, says whether a raise asks for docker; a docker
// kit's studio goes to a manager with docker.
func TestRaiseTakesDockerFromKit(t *testing.T) {
	p := newPlacingFake("a", "b")
	p.docker = map[string]bool{"b": true}
	sup, store, _ := supTestKit(t, p)
	withKit(t, sup, store, "plain", false)
	inst, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest", Docker: true})
	if err != nil {
		t.Fatal(err)
	}
	if inst.Manager != "a" || p.by["a"].gotSpec.Docker {
		t.Fatalf("plain kit: manager %q, docker %v; want a, no docker", inst.Manager, p.by["a"].gotSpec.Docker)
	}
	withKit(t, sup, store, "dock", true)
	inst, _, _, err = sup.Raise(context.Background(), RaiseSpec{ActorID: "w2", Role: "guest"})
	if err != nil {
		t.Fatal(err)
	}
	if inst.Manager != "b" || !p.by["b"].gotSpec.Docker {
		t.Fatalf("docker kit: manager %q, docker %v; want b, docker", inst.Manager, p.by["b"].gotSpec.Docker)
	}
}

// A standing session pinned to a connected manager without the docker its kit
// asks for is placed afresh; a pin to a disconnected one is kept (its docker
// is unknown until it connects), and so is one whose kit doesn't ask.
func TestStandingPinWithoutDockerIsCleared(t *testing.T) {
	sup, store, p, pid, sid := pinFixture(t, "a", "b")
	p.docker = map[string]bool{"b": true}
	_ = store.SetStandingSessionManager(pid, "guest", "spider", "a")

	withKit(t, sup, store, "plain", false)
	if _, err := raiseStanding(sup, sid, Placement{}); err != nil {
		t.Fatal(err)
	}
	if got := store.StandingSessionManager(pid, "guest", "spider"); got != "a" {
		t.Fatalf("plain kit: pin = %q, want a", got)
	}
	if err := sup.Teardown(context.Background(), sid); err != nil {
		t.Fatal(err)
	}

	withKit(t, sup, store, "dock", true)
	p.avail["a"] = false
	if _, err := raiseStanding(sup, sid, Placement{}); err == nil {
		t.Fatal("pinned to a disconnected manager: want the raise to wait for it")
	}
	if got := store.StandingSessionManager(pid, "guest", "spider"); got != "a" {
		t.Fatalf("disconnected: pin = %q, want a kept", got)
	}

	p.avail["a"] = true
	inst, err := raiseStanding(sup, sid, Placement{})
	if err != nil {
		t.Fatal(err)
	}
	if inst.Manager != "b" || store.StandingSessionManager(pid, "guest", "spider") != "b" {
		t.Fatalf("manager %q pin %q, want b/b", inst.Manager, store.StandingSessionManager(pid, "guest", "spider"))
	}
}

// Recovery moves a session off a manager without the docker its kit now asks
// for, telling the new studio why, as it does for a placement change.
func TestRestartMovesSessionOffManagerWithoutDocker(t *testing.T) {
	p := newPlacingFake("a", "b")
	p.docker = map[string]bool{"b": true}
	sup, store, _ := supTestKit(t, p)
	withKit(t, sup, store, "plain", false)
	if _, _, _, err := sup.Raise(context.Background(), RaiseSpec{ActorID: "w1", Role: "guest", Prompt: "P"}); err != nil {
		t.Fatal(err)
	}
	withKit(t, sup, store, "dock", true)
	inst, _ := store.GetInstance("w1")
	if got := sup.RestartMove(inst); !strings.HasSuffix(got, "drops its stored state: a has no docker, which its kit asks for.") {
		t.Fatalf("warning %q", got)
	}
	if err := sup.Restart(context.Background(), "w1"); err != nil {
		t.Fatal(err)
	}
	if err := sup.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, ok := store.GetInstance("w1")
	if !ok || got.Phase != PhaseLive || got.Manager != "b" {
		t.Fatalf("instance %+v, %v; want live on b", got, ok)
	}
	spec := p.by["b"].gotSpec
	if spec.MovedFrom != "a" || !strings.Contains(spec.Prompt, "its studio was replaced, and a has no docker, which its kit asks for.") {
		t.Fatalf("spec on b: moved from %q, prompt %q", spec.MovedFrom, spec.Prompt)
	}
}
