package adminui_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/adminui"
)

// richRoleCred knows the rich role's credentials, and credKnown's.
func richRoleCred(n string) bool { return credKnown(n) || n == "git-default" || n == "anth-key" }

// A scope edit replaces destinations (with their credentials), addressing
// and TTL, and keeps the allocation and egress; an unknown credential, a bad
// TTL or destinations field, an unknown kit or a missing role is refused.
func TestRoleAPIScopeEdit(t *testing.T) {
	e := editOn(t, editSetup{seed: seedRichRole(t), cred: richRoleCred})
	h := e.H
	before, _ := e.Store().GetRole("acme", "review")
	const path = "/app/admin/api/projects/acme/roles/review/scope"
	var res adminui.RoleResult
	if rec := apiDo(t, h, "POST", path, map[string]string{"destinations": "git=other-pat", "addressing": "human:bob,\nchannel:eng", "ttl": "7200", "kit": ""}, &res); rec.Code != 200 {
		t.Fatalf("scope = %d %s", rec.Code, rec.Body)
	}
	r, _ := e.Store().GetRole("acme", "review")
	if !reflect.DeepEqual(r.Scope.Destinations, []string{"git"}) || r.Scope.Credentials["git"] != "other-pat" ||
		!reflect.DeepEqual(r.Scope.Addressing, []string{"human:bob", "channel:eng"}) || r.Scope.TTL != 2*time.Hour { // a bare integer is seconds
		t.Fatalf("scope = %+v", r.Scope)
	}
	if !reflect.DeepEqual(r.Allocation, before.Allocation) || !reflect.DeepEqual(r.Scope.Egress, before.Scope.Egress) {
		t.Errorf("a scope edit changed allocation or egress")
	}
	if !reflect.DeepEqual(r.Scope.Rooms, before.Scope.Rooms) {
		t.Errorf("a scope edit changed the rooms: %+v", r.Scope.Rooms)
	}
	if r.Scope.Observe != before.Scope.Observe || !res.Role.Observes {
		t.Errorf("a scope edit changed observe: %q", r.Scope.Observe)
	}
	if want := []adminui.RoleRoomRow{{Name: "eng", Wake: "all"}}; !reflect.DeepEqual(res.Role.Rooms, want) {
		t.Errorf("answered rooms = %+v, want %+v", res.Role.Rooms, want)
	}
	if res.Role.TTL != "2h" {
		t.Errorf("answered role = %+v", res.Role)
	}
	for name, tc := range map[string]struct {
		body map[string]string
		want string
	}{
		"unknown cred": {map[string]string{"destinations": "git=nope"}, ""},
		"bad dests":    {map[string]string{"destinations": "git="}, ""},
		"bad ttl":      {map[string]string{"ttl": "soon"}, `TTL must be a duration like \"30m\" or \"1h30m\"`},
		"negative ttl": {map[string]string{"ttl": "-5m"}, "TTL must be a duration"},
		"unknown kit":  {map[string]string{"kit": "ghost"}, `kit \"ghost\" does not exist`},
		"unknown spec": {map[string]string{"modelSpec": "ghost"}, "ghost"},
	} {
		rec := apiDo(t, h, "POST", path, tc.body, nil)
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("%s = %d %s, want 400 %q", name, rec.Code, rec.Body, tc.want)
		}
	}
	if after, _ := e.Store().GetRole("acme", "review"); !reflect.DeepEqual(after.Scope, r.Scope) {
		t.Errorf("a refused edit changed the scope: %+v", after.Scope)
	}
	wantErr(t, apiDo(t, h, "POST", "/app/admin/api/projects/acme/roles/ghost/scope", map[string]string{}, nil), 404, "not_found")
}

// An allocation edit sets every limit and keeps the scope and the standing
// sessions; a negative count or a bad duration is refused.
func TestRoleAPIAllocationEdit(t *testing.T) {
	e := editOn(t, editSetup{seed: seedRichRole(t), cred: richRoleCred})
	h := e.H
	before, _ := e.Store().GetRole("acme", "review")
	const path = "/app/admin/api/projects/acme/roles/review/allocation"
	if rec := apiDo(t, h, "POST", path, map[string]string{"maxEphemeral": "3", "maxPersonal": "1", "maxPersonalPerOwner": "",
		"idleAfter": "30m", "nagEvery": "", "reclaimAfter": "72h"}, nil); rec.Code != 200 {
		t.Fatalf("allocation = %d %s", rec.Code, rec.Body)
	}
	r, _ := e.Store().GetRole("acme", "review")
	a := r.Allocation
	if a.MaxEphemeral != 3 || a.MaxPersonal != 1 || a.MaxPersonalPerOwner != 0 || a.IdleAfter != 30*time.Minute || a.NagEvery != 0 || a.ReclaimAfter != 72*time.Hour {
		t.Fatalf("allocation = %+v", a)
	}
	if !reflect.DeepEqual(a.Standing, before.Allocation.Standing) || !reflect.DeepEqual(r.Scope, before.Scope) {
		t.Errorf("an allocation edit changed scope or standing")
	}
	for _, bad := range []map[string]string{{"maxPersonal": "-1"}, {"maxEphemeral": "x"}, {"idleAfter": "later"}, {"reclaimAfter": "-1h"}} {
		wantErr(t, apiDo(t, h, "POST", path, bad, nil), 400, "bad_request")
	}
	if after, _ := e.Store().GetRole("acme", "review"); !reflect.DeepEqual(after.Allocation, a) {
		t.Errorf("a refused edit changed the allocation: %+v", after.Allocation)
	}
}

// A scope edit that leaves out kit or model-spec keeps the stored one; one
// that sends it empty clears it (COV-430).
func TestRoleAPIScopeEditKeepsAbsentKitAndSpec(t *testing.T) {
	store := seedRichRole(t)
	if _, _, err := jam.PushStudioKit(store, "web", "kind: studio\n"); err != nil {
		t.Fatal(err)
	}
	if err := store.PutModelSpec(jam.ModelSpec{Name: "opus", Type: jam.HarnessClaude, Version: "2.1.0",
		Principal: jam.ModelPrincipal{Credential: "anth-key"}, Claude: &jam.ClaudeSpec{Provider: "anthropic"}}); err != nil {
		t.Fatal(err)
	}
	e := editOn(t, editSetup{seed: store, cred: richRoleCred})
	const path = "/app/admin/api/projects/acme/roles/review/scope"
	post := func(body map[string]string) jam.Role {
		t.Helper()
		if rec := apiDo(t, e.H, "POST", path, body, nil); rec.Code != 200 {
			t.Fatalf("scope %v = %d %s", body, rec.Code, rec.Body)
		}
		r, _ := e.Store().GetRole("acme", "review")
		return r
	}
	if r := post(map[string]string{"kit": "web", "modelSpec": "opus"}); r.Kit != "web" || r.ModelSpec != "opus" {
		t.Fatalf("set: kit %q, model-spec %q", r.Kit, r.ModelSpec)
	}
	before, _ := e.Store().GetRole("acme", "review")
	if r := post(map[string]string{"ttl": "1h"}); r.Kit != "web" || r.ModelSpec != "opus" ||
		!reflect.DeepEqual(r.Scope.Destinations, before.Scope.Destinations) || !reflect.DeepEqual(r.Scope.Addressing, before.Scope.Addressing) {
		t.Errorf("absent fields: kit %q, model-spec %q, scope %+v; want them kept", r.Kit, r.ModelSpec, r.Scope)
	}
	if r := post(map[string]string{"modelSpec": ""}); r.Kit != "web" || r.ModelSpec != "" {
		t.Errorf("modelSpec empty: kit %q, model-spec %q; want kit kept, spec cleared", r.Kit, r.ModelSpec)
	}
	if r := post(map[string]string{"kit": ""}); r.Kit != "" {
		t.Errorf("kit empty: kit %q; want cleared", r.Kit)
	}
}

// A placement edit sets the strategy and the ordered manager list, keeps the
// rest of the role, and the role detail answers it; an unknown strategy or a
// name listed twice is refused, and a name that isn't a registered manager is
// accepted. The role detail lists the registered managers to pick from.
func TestRoleAPIPlacementEdit(t *testing.T) {
	registered := func() []string { return []string{"mac-a", "mac-b"} }
	e := editOn(t, editSetup{seed: seedRichRole(t), cred: richRoleCred, opts: []adminui.Option{adminui.WithRegisteredManagers(registered)}})
	h := e.H
	before, _ := e.Store().GetRole("acme", "review")
	const path = "/app/admin/api/projects/acme/roles/review/placement"
	var d adminui.RoleDetail
	apiDo(t, h, "GET", "/app/admin/api/projects/acme/roles/review", nil, &d)
	if d.PlacementStrategy != jam.PlacementOrdered || len(d.PlacementManagers) != 0 {
		t.Fatalf("unset placement = %q %v", d.PlacementStrategy, d.PlacementManagers)
	}
	if !reflect.DeepEqual(d.RegisteredManagers, registered()) {
		t.Errorf("registered managers = %v, want %v", d.RegisteredManagers, registered())
	}
	var res adminui.RoleResult
	if rec := apiDo(t, h, "POST", path, adminui.PlacementSave{PlacementStrategy: "spread", PlacementManagers: []string{" mac-b", "not-a-manager"}}, &res); rec.Code != 200 {
		t.Fatalf("placement = %d %s", rec.Code, rec.Body)
	}
	r, _ := e.Store().GetRole("acme", "review")
	if want := (jam.PlacementPolicy{Strategy: "spread", Managers: []string{"mac-b", "not-a-manager"}}); !reflect.DeepEqual(r.Placement, want) {
		t.Fatalf("placement = %+v, want %+v", r.Placement, want)
	}
	if res.Role.PlacementStrategy != "spread" || !reflect.DeepEqual(res.Role.PlacementManagers, []string{"mac-b", "not-a-manager"}) {
		t.Errorf("answered placement = %q %v", res.Role.PlacementStrategy, res.Role.PlacementManagers)
	}
	if !reflect.DeepEqual(res.Role.RegisteredManagers, registered()) {
		t.Errorf("answered registered managers = %v", res.Role.RegisteredManagers)
	}
	if !reflect.DeepEqual(r.Scope, before.Scope) || !reflect.DeepEqual(r.Allocation, before.Allocation) {
		t.Errorf("a placement edit changed scope or allocation")
	}
	for name, body := range map[string]adminui.PlacementSave{
		"unknown strategy": {PlacementStrategy: "random"},
		"listed twice":     {PlacementManagers: []string{"mac-a", "mac-a"}},
		"empty name":       {PlacementManagers: []string{" "}},
	} {
		if rec := apiDo(t, h, "POST", path, body, nil); rec.Code != 400 {
			t.Errorf("%s = %d %s, want 400", name, rec.Code, rec.Body)
		}
	}
	if after, _ := e.Store().GetRole("acme", "review"); !reflect.DeepEqual(after.Placement, r.Placement) {
		t.Errorf("a refused edit changed the placement: %+v", after.Placement)
	}
	// ordered with no list clears it back to unset.
	apiDo(t, h, "POST", path, adminui.PlacementSave{PlacementStrategy: "ordered"}, nil)
	if after, _ := e.Store().GetRole("acme", "review"); !reflect.DeepEqual(after.Placement, jam.PlacementPolicy{}) {
		t.Errorf("cleared placement = %+v", after.Placement)
	}
	wantErr(t, apiDo(t, h, "POST", "/app/admin/api/projects/acme/roles/ghost/placement", adminui.PlacementSave{}, nil), 404, "not_found")
}
