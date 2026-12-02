package main

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/allocator"
	"github.com/aethons-tools/cove/internal/dispatcher"
	"github.com/aethons-tools/cove/internal/jam"
)

func newPolicyStore(t *testing.T) *jam.MemStore {
	t.Helper()
	st := jam.NewMemStore()
	return st
}

// The roster Role's max-ephemeral wins over the Requisitioner's max-concurrent
// fallback, and is read live (a later edit is seen on the next grant).
func TestRosterPolicy_RoleWinsOverFallback(t *testing.T) {
	st := newPolicyStore(t)
	mustCreateProject(t, st, "acme")
	if err := st.PutRole("acme", jam.Role{Name: "worker", Allocation: jam.RoleAllocation{MaxEphemeral: 7}}); err != nil {
		t.Fatal(err)
	}
	p := rosterPolicy{store: st, fallback: allocator.StaticPolicy{{Project: "acme", Role: "worker"}: {MaxEphemeral: 2}}}
	if pol, ok := p.Policy("acme", "worker"); !ok || pol.MaxEphemeral != 7 {
		t.Fatalf("Policy = %+v,%v; want roster value 7", pol, ok)
	}
	if err := st.PutRole("acme", jam.Role{Name: "worker", Allocation: jam.RoleAllocation{MaxEphemeral: 9}}); err != nil {
		t.Fatal(err)
	}
	if pol, ok := p.Policy("acme", "worker"); !ok || pol.MaxEphemeral != 9 {
		t.Fatalf("Policy after edit = %+v,%v; want live roster value 9", pol, ok)
	}
}

// A role that sets no max-ephemeral uses the Requisitioner's fallback.
func TestRosterPolicy_UnsetRoleUsesFallback(t *testing.T) {
	st := newPolicyStore(t)
	mustCreateProject(t, st, "acme")
	if err := st.PutRole("acme", jam.Role{Name: "worker"}); err != nil {
		t.Fatal(err)
	}
	p := rosterPolicy{store: st, fallback: allocator.StaticPolicy{{Project: "acme", Role: "worker"}: {MaxEphemeral: 2}}}
	if pol, ok := p.Policy("acme", "worker"); !ok || pol.MaxEphemeral != 2 {
		t.Fatalf("Policy = %+v,%v; want fallback 2", pol, ok)
	}
}

// The role's personal caps pass through to the policy, alongside the
// Requisitioner's ephemeral fallback when the role sets no max-ephemeral.
func TestRosterPolicy_PersonalCaps(t *testing.T) {
	st := newPolicyStore(t)
	mustCreateProject(t, st, "acme")
	if err := st.PutRole("acme", jam.Role{Name: "worker", Allocation: jam.RoleAllocation{MaxPersonal: 3, MaxPersonalPerOwner: 1}}); err != nil {
		t.Fatal(err)
	}
	p := rosterPolicy{store: st, fallback: allocator.StaticPolicy{{Project: "acme", Role: "worker"}: {MaxEphemeral: 2}}}
	want := allocator.Policy{MaxEphemeral: 2, MaxPersonal: 3, MaxPersonalPerOwner: 1}
	if pol, ok := p.Policy("acme", "worker"); !ok || !reflect.DeepEqual(pol, want) {
		t.Fatalf("Policy = %+v,%v; want %+v", pol, ok, want)
	}
	// With no Requisitioner fallback (Jam serving without a Requisitioner), a role
	// with only personal caps still has a policy — its ephemeral cap is 0.
	p = rosterPolicy{store: st}
	want = allocator.Policy{MaxPersonal: 3, MaxPersonalPerOwner: 1}
	if pol, ok := p.Policy("acme", "worker"); !ok || !reflect.DeepEqual(pol, want) {
		t.Fatalf("Policy (no fallback) = %+v,%v; want %+v", pol, ok, want)
	}
}

// An unknown role with no fallback has no policy (the Allocator fails closed).
func TestRosterPolicy_NoRoleNoFallback(t *testing.T) {
	p := rosterPolicy{store: newPolicyStore(t), fallback: allocator.StaticPolicy{{Project: "acme", Role: "worker"}: {MaxEphemeral: 2}}}
	if pol, ok := p.Policy("acme", "reviewer"); ok {
		t.Fatalf("Policy = %+v,%v; want none", pol, ok)
	}
}

// Without a Requisitioner, the Allocator's policy has no ephemeral fallback (the
// roster alone decides); with one, the Requisitioner's max-concurrent seeds the
// fallback for its own (project, role), with an empty project normalized to
// the default so grants and releases share one stream.
func TestNewRosterPolicy_FallbackOnlyWithRequisitioner(t *testing.T) {
	st := newPolicyStore(t)
	if pol, ok := newRosterPolicy(st, nil).Policy(jam.DefaultProject, "worker"); ok {
		t.Fatalf("no Requisitioner: policy = %+v, want none", pol)
	}
	dc := &requisitionerConfig{Role: "worker", MaxConcurrent: 2}
	p := newRosterPolicy(st, legacyFallback(t, st, dc, resolveRequisitionerProject(st, dc, nil)))
	if pol, ok := p.Policy(jam.DefaultProject, "worker"); !ok || pol.MaxEphemeral != 2 {
		t.Fatalf("Requisitioner fallback = %+v,%v; want max-ephemeral 2 on %s/worker", pol, ok, jam.DefaultProject)
	}
}

// legacyFallback is a requisitionerSet running only the legacy block dc in
// project, with its role, reconciled: the Allocator's fallback serve builds
// for it.
func legacyFallback(t *testing.T, st *jam.MemStore, dc *requisitionerConfig, project string) *requisitionerSet {
	t.Helper()
	if err := st.PutRole(project, jam.Role{Name: dc.Role}); err != nil {
		t.Fatal(err)
	}
	lookup := newTrackerLookup(st, time.Minute)
	s := newRequisitionerSet(st, lookup, nil, nil, nil, nil)
	s.run = func(context.Context, *dispatcher.Dispatcher) {}
	s.legacy = &projectTracker{project: project, config: legacyRequisitioner(dc, "con_1", ""), tracker: &fakeTracker{}}
	if err := s.reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s
}

// The role's declared standing names pass through to the policy, and a role
// that declares only standing sessions still has a policy.
func TestRosterPolicy_StandingNames(t *testing.T) {
	st := newPolicyStore(t)
	mustCreateProject(t, st, "acme")
	if err := st.PutRole("acme", jam.Role{Name: "reviewer", Allocation: jam.RoleAllocation{Standing: []jam.StandingSession{{Name: "alice-bot", Prompt: "p"}, {Name: "bob-bot", Prompt: "q"}}}}); err != nil {
		t.Fatal(err)
	}
	p := rosterPolicy{store: st}
	want := allocator.Policy{StandingNames: []string{"alice-bot", "bob-bot"}}
	if pol, ok := p.Policy("acme", "reviewer"); !ok || !reflect.DeepEqual(pol, want) {
		t.Fatalf("Policy = %+v,%v; want %+v", pol, ok, want)
	}
}

// The Requisitioner's project is resolved to its id at startup (the default
// one created if missing), so its fallback and its dispatch survive a rename.
func TestRequisitionerProjectByID(t *testing.T) {
	st := newPolicyStore(t)
	dc := &requisitionerConfig{Role: "worker", MaxConcurrent: 2}
	id := resolveRequisitionerProject(st, dc, nil)
	def, ok := st.GetProject(jam.DefaultProject)
	if !ok || id != string(def.ID) {
		t.Fatalf("resolved = %q, default = %+v %v", id, def, ok)
	}
	mustCreateProject(t, st, "acme")
	dc.Project = "acme"
	id = resolveRequisitionerProject(st, dc, nil)
	p := newRosterPolicy(st, legacyFallback(t, st, dc, id))
	if err := st.RenameProject("acme", "apex"); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"apex", id} {
		if pol, ok := p.Policy(ref, "worker"); !ok || pol.MaxEphemeral != 2 {
			t.Fatalf("fallback after rename via %q = %+v, %v", ref, pol, ok)
		}
	}
}
