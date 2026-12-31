package jam

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam/gitsource"
	"github.com/aethons-tools/cove/internal/kittree/kittreetest"
	"github.com/aethons-tools/cove/internal/secretstore"
)

var allCreds = ConfigEnv{CredExists: func(string) bool { return true }}

var planNow = time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)

const ghDest = "kind: destination\nversion: 1\nroute: /gh/\nupstream: https://api.github.com\n"

// fullTreeFiles holds every kind once (two users).
var fullTreeFiles = map[string]string{
	"users/bob.yml":        "kind: user\nversion: 1\nlogins: [bob@example.com]\n",
	"users/alice.yml":      "kind: user\nversion: 1\n",
	"connections/acme.yml": "kind: connection\nversion: 1\nservice: discord\ncred: acme-bot\n",
	"destinations/gh.yml":  ghDest,
	"model-specs/fast.yml": "kind: model-spec\nversion: 1\ntype: claude\nharness-version: 2.1.3\nprincipal: {credential: anthropic}\nclaude: {provider: anthropic}\n",
	"kits/web-dev/kit.yml": "kind: studio\negress: [registry.npmjs.org]\n",
	"kits/app/kit.yml":     "kind: studio\nbase: {kit: ../web-dev}\n",
	"projects/app/project.yml": `kind: project
version: 1
chat-service: acme
members: [{user: bob, delivery: [{service: discord, address: "111"}]}, {user: alice}]
escalation: [{targets: [user:alice], timeout: 30m}]
escalation-by-category:
  infra: [{targets: [user:bob]}]
rooms:
  - key: ops
    label: Operations
    bindings: [{connection: acme, ref: "c-ops"}]
`,
	"projects/app/context.md": "Ship it.\n",
	"projects/app/roles/ic.yml": `kind: role
version: 1
kit: app
model-spec: fast
scope: {destinations: [gh], ttl: 1h}
allocation:
  standing: [{name: triage, prompt: Triage the queue.}]
context: {core: Be brief.}
`,
	"context.md": "Be kind.\n",
}

// unnormalizedTreeFiles is written the way a person might: an unnormalized
// egress domain, a 90m duration, a room label equal to its key, an explicit
// mode both, a delivery, and context cores without a trailing newline.
var unnormalizedTreeFiles = map[string]string{
	"users/bob.yml":        "kind: user\nversion: 1\n",
	"connections/acme.yml": "kind: connection\nversion: 1\nservice: discord\n",
	"destinations/gh.yml":  ghDest + "note: GitHub\n",
	"model-specs/fast.yml": "kind: model-spec\nversion: 1\ntype: claude\nharness-version: 2.1.3\nprincipal: {credential: anthropic}\nclaude: {provider: anthropic}\n",
	"kits/web-dev/kit.yml": "kind: studio\n",
	"kits/app/kit.yml":     "kind: studio\nbase: {kit: ../web-dev}\n",
	"projects/app/project.yml": `kind: project
version: 1
members: [{user: bob, delivery: [{service: discord, address: "111"}]}]
escalation: [{targets: [user:bob], timeout: 90m}]
rooms: [{key: ops, label: ops, bindings: [{connection: acme, ref: c1, mode: both}]}]
`,
	"projects/app/context.md": "Ship it.",
	"projects/app/roles/ic.yml": `kind: role
version: 1
kit: app
scope: {ttl: 90m, egress: [GitHub.com]}
allocation: {idle-after: 90m}
`,
	"context.md": "Be kind.",
}

func treeOf(t *testing.T, files map[string]string) *ConfigTree {
	t.Helper()
	tr, err := LoadConfigTree(writeTree(t, files))
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

// exportTree is exp written as config write writes it, loaded back.
func exportTree(t *testing.T, exp ConfigTreeExport) *ConfigTree {
	t.Helper()
	dir := t.TempDir()
	writeExport(t, dir, exp)
	tr, err := LoadConfigTree(dir)
	if err != nil {
		t.Fatal(err)
	}
	return tr
}

// plannedKitYML is kit k's version v's kit.yml as the plan's write carries it.
func plannedKitYML(w ConfigWrite, k Kit, v int) string {
	for _, tr := range w.KitObjects.Trees {
		if tr.Hash() == k.Trees[v] {
			if e, ok := tr.Lookup("kit.yml"); ok {
				return string(w.KitObjects.Blobs[e.SHA256])
			}
		}
	}
	return ""
}

func planOn(t *testing.T, st *MemStore, tr *ConfigTree) ConfigPlan {
	t.Helper()
	return PlanConfig(ConfigPlanInput{
		Tree: tr, Snapshot: st.ExportConfig(), Instances: st.ListInstances(), Marks: st.ListConfigMarks(),
		Env: allCreds, Source: gitsource.Source{Repo: ConfigDirRepo}, Commit: ConfigDirCommit, Now: planNow,
	})
}

func applyPlan(t *testing.T, st *MemStore, p ConfigPlan) {
	t.Helper()
	if len(p.Refusals) > 0 {
		t.Fatalf("refusals: %v", p.Refusals)
	}
	if err := st.ApplyConfig(p.write); err != nil {
		t.Fatal(err)
	}
}

func opOf(p ConfigPlan, kind, name string) ConfigOp {
	for _, o := range p.Ops {
		if o.Kind == kind && o.Name == name {
			return o
		}
	}
	return ConfigOp{}
}

func TestPlanCreatesInOrder(t *testing.T) {
	tr := treeOf(t, fullTreeFiles) // every kind once; role app/ic binds kit app (../web-dev) and model-spec fast
	p := planOn(t, NewMemStore(), tr)
	if len(p.Refusals) > 0 {
		t.Fatal(p.Refusals)
	}
	var order []string
	for _, o := range p.Ops {
		order = append(order, o.Kind)
	}
	want := []string{ConfigKindUser, ConfigKindUser, ConfigKindConnection, ConfigKindDestination, ConfigKindModelSpec,
		ConfigKindKit, ConfigKindKit, ConfigKindProject, ConfigKindRole, ConfigKindJamContext}
	if !slices.Equal(order, want) {
		t.Fatalf("order %v", order)
	}
	if yml := plannedKitYML(p.write, p.write.Kits[1], 1); yml != "kind: studio\nbase: {kit: web-dev@v1}\n" {
		t.Fatalf("app not pinned to its parent: %+v", p.write.Kits)
	}
	if m := p.write.Kits[0].Meta[1]; m.Source == nil || m.Source.Repo != ConfigDirRepo || m.Source.Dir != "kits/web-dev" {
		t.Fatalf("provenance %+v", m)
	}
	if len(p.write.Marks) != len(p.Ops) || p.write.Marks[0].Commit != ConfigDirCommit {
		t.Fatalf("marks %+v", p.write.Marks)
	}
	st := NewMemStore()
	applyPlan(t, st, planOn(t, st, tr))
	if again := planOn(t, st, tr); again.Counts()[ConfigUnchanged] != len(again.Ops) || len(again.Refusals) > 0 {
		t.Fatalf("full tree re-plan: %+v", again)
	}
}

func TestPlanTable(t *testing.T) {
	st := NewMemStore()
	tr := treeOf(t, map[string]string{"destinations/gh.yml": ghDest})
	applyPlan(t, st, planOn(t, st, tr))

	if o := opOf(planOn(t, st, tr), ConfigKindDestination, "gh"); o.Action != ConfigUnchanged {
		t.Fatalf("re-plan %+v", o)
	}
	changed := treeOf(t, map[string]string{"destinations/gh.yml": ghDest + "note: hi\n"})
	if o := opOf(planOn(t, st, changed), ConfigKindDestination, "gh"); o.Action != ConfigUpdate {
		t.Fatalf("update %+v", o)
	}
	_ = st.AddDestination(Destination{Name: "other", Endpoints: []Endpoint{{Name: "other", Route: "/o/", Upstream: "https://o.example"}}})
	same := treeOf(t, map[string]string{"destinations/gh.yml": ghDest,
		"destinations/other.yml": "kind: destination\nversion: 1\nroute: /o/\nupstream: https://o.example\n"})
	if o := opOf(planOn(t, st, same), ConfigKindDestination, "other"); o.Action != ConfigAdopt {
		t.Fatalf("adopt %+v", o)
	}
	differs := treeOf(t, map[string]string{"destinations/other.yml": "kind: destination\nversion: 1\nroute: /x/\nupstream: https://o.example\n"})
	if p := planOn(t, st, differs); len(p.Refusals) > 0 || opOf(p, ConfigKindDestination, "other").Action != ConfigUpdate {
		t.Fatalf("unmanaged update %+v", p)
	}
	if p := planOn(t, st, treeOf(t, nil)); !slices.Contains(p.Unmanaged, ConfigKey{ConfigKindDestination, "other"}) {
		t.Fatalf("unmanaged %v", p.Unmanaged)
	}
}

func TestPlanReferencesResolveAgainstPlannedState(t *testing.T) {
	tr := treeOf(t, map[string]string{
		"projects/app/project.yml":  "kind: project\nversion: 1\nmembers: [{user: ghost}]\nescalation: [{targets: [user:bob]}]\n",
		"projects/app/roles/ic.yml": "kind: role\nversion: 1\nkit: web-dev\nmodel-spec: nope\n",
		"users/bob.yml":             "kind: user\nversion: 1\n",
	})
	p := planOn(t, NewMemStore(), tr)
	for _, want := range []string{
		"projects/app/project.yml: member ghost is not a user in the repo or Jam",
		"projects/app/roles/ic.yml: kit web-dev not found (not in the repo or Jam)",
	} {
		if !slices.Contains(p.Refusals, want) {
			t.Errorf("missing %q in %v", want, p.Refusals)
		}
	}
	if slices.ContainsFunc(p.Refusals, func(s string) bool { return strings.Contains(s, "user:bob") }) {
		t.Fatal("bob is in the repo: escalation must resolve")
	}
}

func TestPlanSeededDefaultModelSpec(t *testing.T) {
	st := NewMemStore()
	// EnsureDefaultModelSpec seeds from the anthropic destination's credential.
	if err := st.AddDestination(Destination{Name: "anthropic", Endpoints: []Endpoint{{Name: "anthropic", Route: "/anthropic/", Upstream: "https://api.anthropic.com"}}, CredName: "anthropic"}); err != nil {
		t.Fatal(err)
	}
	if created, err := EnsureDefaultModelSpec(st, false); err != nil || !created {
		t.Fatal(created, err)
	}
	tr := treeOf(t, map[string]string{"model-specs/" + DefaultModelSpec + ".yml": "kind: model-spec\nversion: 1\ntype: claude\nharness-version: 2.1.99\nprincipal: {credential: anthropic}\nclaude: {provider: anthropic}\n"})
	p := planOn(t, st, tr)
	if len(p.Refusals) > 0 || opOf(p, ConfigKindModelSpec, DefaultModelSpec).Action != ConfigUpdate {
		t.Fatalf("%+v", p)
	}
	applyPlan(t, st, p)
	if ms, _ := st.GetModelSpec(DefaultModelSpec); ms.Version != "2.1.99" {
		t.Fatalf("adopted spec not written: %+v", ms)
	}
}

func TestPlanReapplyIsUnchanged(t *testing.T) {
	st := NewMemStore()
	tr := treeOf(t, unnormalizedTreeFiles) // egress GitHub.com, ttl 90m, room label == key, mode both, a delivery, core without "\n"
	if len(tr.Refusals) > 0 {
		t.Fatal(tr.Refusals)
	}
	first := planOn(t, st, tr)
	kinds := map[string]bool{}
	for _, o := range first.Ops {
		kinds[o.Kind] = true
	}
	if len(kinds) != 8 {
		t.Fatalf("fixture must cover every kind: %v", kinds)
	}
	applyPlan(t, st, first)
	again := planOn(t, st, tr)
	if len(again.Ops) != len(first.Ops) || len(again.Refusals) > 0 {
		t.Fatalf("re-plan %+v", again)
	}
	for _, o := range again.Ops {
		if o.Action != ConfigUnchanged {
			t.Errorf("%s %s: %s\nbefore:\n%s\nafter:\n%s", o.Kind, o.Name, o.Action, o.Before, o.After)
		}
	}
	exp, _ := ExportConfigTree(st.ExportConfig(), st.ListConfigMarks(), nil, false)
	if p := planOn(t, st, exportTree(t, exp)); len(p.Refusals) > 0 || p.Counts()[ConfigUnchanged] != len(p.Ops) || len(p.Ops) != len(first.Ops) {
		t.Fatalf("write-then-plan is not a no-op: %+v", p)
	}
}

func TestPlanPinsRefused(t *testing.T) {
	p := planOn(t, NewMemStore(), treeOf(t, map[string]string{"projects/app/roles/ic.yml": "kind: role\nversion: 1\nkit: web@v2\n"}))
	if !slices.Contains(p.Refusals, "projects/app/roles/ic.yml: kit web@v2 pins a version; versions are per-Jam — name the kit") {
		t.Fatal(p.Refusals)
	}
}

func TestPlanHostKeyInRepoJamYML(t *testing.T) {
	p := planOn(t, NewMemStore(), treeOf(t, map[string]string{"jam.yml": "listen: \":443\"\n" +
		"dev-identity:\n  user: u\nconfig:\n  github:\n    url: https://github.com/a/b\n"}))
	if !slices.Equal(p.Refusals, []string{"jam.yml: config is a host key that only a later file may set",
		"jam.yml: dev-identity is a host key that only a later file may set"}) {
		t.Fatal(p.Refusals)
	}
}

// A host-key default in jam.yml counts in the diff when the running serve
// uses it, and not when a later file on that host overrides it.
func TestPlanServeConfigDiffHostKeyDefaults(t *testing.T) {
	running := map[string]any{"display-name": "A", "listen": "127.0.0.1:8080"}
	cases := []struct {
		name  string
		local map[string]any
		want  string
	}{
		{"uses the default", map[string]any{"admin-listen": "127.0.0.1:8081"}, "differs"},
		{"sets its own", map[string]any{"listen": ":443"}, "same"},
	}
	for _, c := range cases {
		hostKeys := LayeredHostKeys(running, c.local)
		in := ConfigPlanInput{Tree: treeOf(t, map[string]string{"jam.yml": "display-name: A\nlisten: 127.0.0.1:9090\n"}),
			Env: ConfigEnv{CredExists: allCreds.CredExists, Serve: ServeConfigWithout(MergeServeConfigs(running, c.local), hostKeys),
				ServeHostKeys: hostKeys}, Commit: ConfigDirCommit, Now: time.Now()}
		sc := PlanConfig(in).ServeConfig
		if sc.State != c.want || (c.want == "differs" && !slices.Equal(sc.Keys, []string{"listen"})) {
			t.Errorf("%s: %+v", c.name, sc)
		}
	}
}

func TestPlanServeConfigDiff(t *testing.T) {
	in := ConfigPlanInput{Tree: treeOf(t, map[string]string{"jam.yml": "display-name: A\n"}), Env: ConfigEnv{
		CredExists: allCreds.CredExists, Serve: map[string]any{"display-name": "B"}}, Commit: ConfigDirCommit, Now: time.Now()}
	if sc := PlanConfig(in).ServeConfig; sc.State != "differs" || !slices.Equal(sc.Keys, []string{"display-name"}) {
		t.Fatalf("%+v", sc)
	}
	in.Env.Serve = map[string]any{"display-name": "A"}
	if sc := PlanConfig(in).ServeConfig; sc.State != "same" {
		t.Fatalf("%+v", sc)
	}
	in.Env.Serve = nil
	if sc := PlanConfig(in).ServeConfig; sc.State != "unknown" {
		t.Fatalf("%+v", sc)
	}
	in.Env.Serve, in.Tree = map[string]any{}, treeOf(t, nil)
	if sc := PlanConfig(in).ServeConfig; sc.State != "absent" {
		t.Fatalf("%+v", sc)
	}
}

func TestPlanRefusalWritesNothing(t *testing.T) {
	tr := treeOf(t, map[string]string{"users/bob.yml": "kind: user\nversion: 1\n", "kits/app/kit.yml": "kind: studio\nbase: {kit: ../../x}\n"})
	p := planOn(t, NewMemStore(), tr)
	if len(p.Refusals) == 0 {
		t.Fatal("expected a refusal")
	}
	// Task 8's ApplyConfigTree refuses a plan with refusals before ApplyConfig; this pins the input it must refuse.
}

func TestPlanDigestStable(t *testing.T) {
	tr := treeOf(t, fullTreeFiles)
	a, b := planOn(t, NewMemStore(), tr), planOn(t, NewMemStore(), tr)
	if a.Digest == "" || a.Digest != b.Digest {
		t.Fatalf("%q vs %q", a.Digest, b.Digest)
	}
}

func TestPlanConnectionServiceCannotChange(t *testing.T) {
	st := NewMemStore()
	applyPlan(t, st, planOn(t, st, treeOf(t, map[string]string{"connections/acme.yml": "kind: connection\nversion: 1\nservice: linear\n"})))
	p := planOn(t, st, treeOf(t, map[string]string{"connections/acme.yml": "kind: connection\nversion: 1\nservice: discord\n"}))
	if !slices.Contains(p.Refusals, "connections/acme.yml: service cannot change (linear → discord); remove the file, apply, then add it back") {
		t.Fatal(p.Refusals)
	}
}

func TestPlanProjectUpdateKeepsDeliveryBindingAndArchivesRooms(t *testing.T) {
	st := NewMemStore()
	base := map[string]string{
		"users/bob.yml":        "kind: user\nversion: 1\n",
		"connections/acme.yml": "kind: connection\nversion: 1\nservice: discord\n",
		"projects/app/project.yml": `kind: project
version: 1
members: [{user: bob, delivery: [{service: discord, address: "111"}]}]
rooms: [{key: ops, bindings: [{connection: acme, ref: c1}]}, {key: old}]
`,
	}
	applyPlan(t, st, planOn(t, st, treeOf(t, base)))
	proj, _ := st.GetProject("app")
	bob, _ := st.liveUserNamed("bob")
	ms, _ := st.GetMembership(proj.ID, bob.ID)
	ms.Delivery[0].UserID = "999" // only a migration binds one; PutMembership clears it
	st.mu.Lock()
	st.applyPutMembership(ms)
	st.mu.Unlock()
	base["projects/app/project.yml"] = `kind: project
version: 1
members: [{user: bob, delivery: [{service: discord, address: "111"}]}]
rooms: [{key: ops, label: Ops, bindings: [{connection: acme, ref: c1}]}]
`
	p := planOn(t, st, treeOf(t, base))
	if o := opOf(p, ConfigKindProject, "app"); o.Action != ConfigUpdate {
		t.Fatalf("%+v %v", o, p.Refusals)
	}
	if len(p.write.Memberships) != 0 {
		t.Fatalf("an unchanged delivery is not rewritten: %+v", p.write.Memberships)
	}
	applyPlan(t, st, p)
	if ms, _ := st.GetMembership(proj.ID, bob.ID); ms.Delivery[0].UserID != "999" {
		t.Fatalf("delivery binding lost: %+v", ms)
	}
	rooms := st.ListChannels(proj.ID, SourceRoom)
	if len(rooms) != 1 || rooms[0].Key != "ops" || rooms[0].Label != "Ops" {
		t.Fatalf("rooms %+v", rooms)
	}
}

func TestCheckStandingDecl(t *testing.T) {
	have := []StandingSession{{Name: "a", Prompt: "p"}}
	for _, c := range []struct {
		s    StandingSession
		want string
	}{
		{StandingSession{Prompt: "p"}, "name and prompt are required"},
		{StandingSession{Name: "x/y", Prompt: "p"}, `standing session name "x/y" must not contain /`},
		{StandingSession{Name: "ses_aa0003", Prompt: "p"}, `standing session name "ses_aa0003" can't look like a short id: a short id resolves before a label`},
		{StandingSession{Name: "SES_AAOOO3", Prompt: "p"}, `standing session name "SES_AAOOO3" can't look like a short id: a short id resolves before a label`},
		{StandingSession{Name: "a", Prompt: "p"}, `standing session "a" is declared twice`},
	} {
		if err := checkStandingDecl(have, c.s); err == nil || err.Error() != c.want {
			t.Errorf("%+v: %v, want %q", c.s, err, c.want)
		}
	}
	if err := checkStandingDecl(have, StandingSession{Name: "b", Prompt: "p"}); err != nil {
		t.Fatal(err)
	}
}

// A role in the config repo whose standing session is named like a short id
// is refused at plan time, as the console refuses it: the name is the
// session's label, and a short id resolves before a label.
func TestPlanRefusesStandingShortIDName(t *testing.T) {
	files := map[string]string{
		"projects/app/project.yml":  "kind: project\nversion: 1\n",
		"projects/app/roles/ic.yml": "kind: role\nversion: 1\nallocation:\n  standing: [{name: SES_AAOOO3, prompt: p}]\n",
	}
	p := planWith(t, NewMemStore(), treeOf(t, files), ConfigEnv{})
	want := `projects/app/roles/ic.yml: standing session name "SES_AAOOO3" can't look like a short id: a short id resolves before a label`
	if !slices.Contains(p.Refusals, want) {
		t.Fatalf("refusals = %v, want %q", p.Refusals, want)
	}
}

// roomTree is project app (with connection acme) holding the given rooms YAML.
func roomTree(rooms string) map[string]string {
	return map[string]string{
		"connections/acme.yml":     "kind: connection\nversion: 1\nservice: discord\n",
		"projects/app/project.yml": "kind: project\nversion: 1\nrooms:\n" + rooms,
	}
}

func TestPlanRoomRenameKeepsItsBinding(t *testing.T) {
	st := NewMemStore()
	applyPlan(t, st, planOn(t, st, treeOf(t, roomTree("  - {key: ops, bindings: [{connection: acme, ref: c1}]}\n"))))
	renamed := treeOf(t, roomTree("  - {key: operations, bindings: [{connection: acme, ref: c1}]}\n"))
	p := planOn(t, st, renamed)
	applyPlan(t, st, p)
	proj, _ := st.GetProject("app")
	if rooms := st.ListChannels(proj.ID, SourceRoom); len(rooms) != 1 || rooms[0].Key != "operations" || len(rooms[0].Bindings) != 1 {
		t.Fatalf("rooms %+v", rooms)
	}
	if again := planOn(t, st, renamed); again.Counts()[ConfigUnchanged] != len(again.Ops) {
		t.Fatalf("re-plan %+v", again.Ops)
	}
}

func TestPlanBindingMovesBetweenRooms(t *testing.T) {
	st := NewMemStore()
	applyPlan(t, st, planOn(t, st, treeOf(t, roomTree("  - {key: b}\n  - {key: z, bindings: [{connection: acme, ref: c1}]}\n"))))
	moved := treeOf(t, roomTree("  - {key: b, bindings: [{connection: acme, ref: c1}]}\n  - {key: z}\n"))
	p := planOn(t, st, moved)
	applyPlan(t, st, p)
	proj, _ := st.GetProject("app")
	rooms := st.ListChannels(proj.ID, SourceRoom)
	if len(rooms) != 2 || len(rooms[0].Bindings) != 1 || len(rooms[1].Bindings) != 0 {
		t.Fatalf("rooms %+v", rooms)
	}
	// Bindings release before they are taken: a store checking the ingress
	// uniqueness per write (Postgres) never sees c1 on two live rooms.
	held := map[ident.ID]bool{}
	for _, c := range p.write.Channels {
		has := slices.ContainsFunc(c.Bindings, func(b Binding) bool { return b.Ref == "c1" }) && c.Status == StatusLive
		delete(held, c.ID)
		if has {
			held[c.ID] = true
		}
		if len(held) > 1 {
			t.Fatalf("c1 held twice mid-write: %+v", p.write.Channels)
		}
	}
}

func TestPlanRoomBindingOrderIsNotAChange(t *testing.T) {
	st := NewMemStore()
	files := roomTree("  - {key: ops, bindings: [{connection: acme, ref: c2}, {connection: acme, ref: c1}]}\n")
	applyPlan(t, st, planOn(t, st, treeOf(t, files)))
	files["projects/app/project.yml"] = "kind: project\nversion: 1\nrooms:\n  - {key: ops, bindings: [{connection: acme, ref: c1}, {connection: acme, ref: c2}]}\n"
	p := planOn(t, st, treeOf(t, files))
	if o := opOf(p, ConfigKindProject, "app"); o.Action != ConfigUnchanged || len(p.write.Channels) != 0 {
		t.Fatalf("%+v %+v", o, p.write.Channels)
	}
}

// Until the config apply fetches kit sources, a .source.yml is refused, and
// the managed kit it names is never planned as a delete.
func TestPlanRefusesUnfetchedKitSources(t *testing.T) {
	st := NewMemStore()
	applyPlan(t, st, planOn(t, st, treeOf(t, map[string]string{"kits/app/kit.yml": "kind: studio\n"})))
	p := planOn(t, st, treeOf(t, map[string]string{
		"kits/app.source.yml": "kind: kit-source\nversion: 1\ngit: https://github.com/acme/kits//app@main\n",
	}))
	if !slices.Contains(p.Refusals, "kits: the kit sources (kits/<name>.source.yml) were not fetched") {
		t.Fatalf("refusals %v", p.Refusals)
	}
	if op := opOf(p, ConfigKindKit, "app"); op.Action == ConfigDelete {
		t.Fatalf("an unfetched source plans a delete: %+v", op)
	}
}

var cfgSrc = gitsource.Source{Repo: "https://github.com/acme/jam", Dir: "cfg", Ref: "main"}

// gitPlanOn plans tr against st as an apply of src at commit.
func gitPlanOn(t *testing.T, st *MemStore, tr *ConfigTree, src gitsource.Source, commit string) ConfigPlan {
	t.Helper()
	return PlanConfig(ConfigPlanInput{
		Tree: tr, Snapshot: st.ExportConfig(), Instances: st.ListInstances(), Marks: st.ListConfigMarks(),
		Env: allCreds, Source: src, Commit: commit, Now: planNow,
	})
}

func markOf(st *MemStore, kind, name string) ConfigMark {
	for _, mk := range st.ListConfigMarks() {
		if mk.Kind == kind && mk.Name == name {
			return mk
		}
	}
	return ConfigMark{}
}

// sourceKitJam applies a tree holding kits/app.source.yml (kitsRepo//app@main
// at k1) as config commit c1.
func sourceKitJam(t *testing.T) (*MemStore, *fakeFetcher) {
	t.Helper()
	kits := newFakeFetcher(t, map[string]string{"main": "k1"}, map[string]map[string]string{"k1": {"app/kit.yml": "kind: studio\nprompt: hi\n"}})
	st := NewMemStore()
	p := gitPlanOn(t, st, fetchedTree(t, map[string]string{"kits/app.source.yml": appSourceYML}, repoFetcher{kitsRepo: kits}), cfgSrc, "c1")
	if op := opOf(p, ConfigKindKit, "app"); op.Action != ConfigCreate || op.Path != "kits/app.source.yml" {
		t.Fatalf("op %+v", op)
	}
	if len(p.KitSources) != 1 || p.KitSources[0] != (ConfigKitSource{Path: "kits/app.source.yml", Source: "https://github.com/acme/kits//app@main", Commit: "k1"}) {
		t.Fatalf("kit sources %+v", p.KitSources)
	}
	applyPlan(t, st, p)
	return st, kits
}

func TestPlanSourceKitCreateTracksIt(t *testing.T) {
	st, _ := sourceKitJam(t)
	k, _ := st.GetKit("app")
	want := KitSource{Repo: kitsRepo, Dir: "app", Ref: "main", Commit: "k1"}
	if k.Source == nil || *k.Source != want || k.Meta[1].Source == nil || *k.Meta[1].Source != want {
		t.Fatalf("tracked %+v provenance %+v", k.Source, k.Meta[1].Source)
	}
	if mk := markOf(st, ConfigKindKit, "app"); mk.Commit != "c1" {
		t.Fatalf("mark %+v: want the config commit", mk)
	}
}

func TestPlanSourceKitReapplyAndCommitOnlyMove(t *testing.T) {
	st, kits := sourceKitJam(t)
	files := map[string]string{"kits/app.source.yml": appSourceYML}
	again := gitPlanOn(t, st, fetchedTree(t, files, repoFetcher{kitsRepo: kits}), cfgSrc, "c1")
	if op := opOf(again, ConfigKindKit, "app"); op.Action != ConfigUnchanged || len(again.write.Kits) != 0 {
		t.Fatalf("reapply: %+v kits=%d", op, len(again.write.Kits))
	}
	kits.commit("main", "k2", map[string]string{"app/kit.yml": "kind: studio\nprompt: hi\n", "README": "moved"})
	moved := gitPlanOn(t, st, fetchedTree(t, files, repoFetcher{kitsRepo: kits}), cfgSrc, "c1")
	if op := opOf(moved, ConfigKindKit, "app"); op.Action != ConfigUnchanged || ConfigChanges(moved) != 0 {
		t.Fatalf("commit-only move: %+v", moved.Ops)
	}
	if len(moved.write.Kits) != 1 || moved.write.Kits[0].Source.Commit != "k2" || len(moved.write.Kits[0].VersionNumbers()) != 1 {
		t.Fatalf("the tracked commit does not advance alone: %+v", moved.write.Kits)
	}
	if len(moved.refreshMarks) != 0 {
		t.Fatalf("a commit-only move rewrites no mark: %+v", moved.refreshMarks)
	}
}

func TestPlanSourceKitUpdateOverEdit(t *testing.T) {
	st, kits := sourceKitJam(t)
	files := map[string]string{"kits/app.source.yml": appSourceYML}
	kits.commit("main", "k2", map[string]string{"app/kit.yml": "kind: studio\nprompt: two\n"})
	p := gitPlanOn(t, st, fetchedTree(t, files, repoFetcher{kitsRepo: kits}), cfgSrc, "c2")
	if op := opOf(p, ConfigKindKit, "app"); op.Action != ConfigUpdate {
		t.Fatalf("op %+v", op)
	}
	// Edited in Jam since: the repo still wins.
	if _, _, err := PushStudioKit(st, "app", "kind: studio\nprompt: jam\n"); err != nil {
		t.Fatal(err)
	}
	p = gitPlanOn(t, st, fetchedTree(t, files, repoFetcher{kitsRepo: kits}), cfgSrc, "c2")
	if op := opOf(p, ConfigKindKit, "app"); op.Action != ConfigUpdate || len(p.Refusals) > 0 {
		t.Fatalf("op %+v refusals %v", op, p.Refusals)
	}
}

// A kit sync that lands the content the config repo also has makes the next
// plan unchanged with a stale mark: the plan lists the mark to refresh, so
// the mark records what Jam holds.
func TestPlanRefreshesStaleMarkOfUnchangedKit(t *testing.T) {
	st, kits := sourceKitJam(t)
	files := map[string]string{"kits/app.source.yml": appSourceYML}
	kits.commit("main", "k2", map[string]string{"app/kit.yml": "kind: studio\nprompt: two\n"})
	if _, _, err := PushStudioKit(st, "app", "kind: studio\nprompt: two\n"); err != nil { // as a kit sync would
		t.Fatal(err)
	}
	p := gitPlanOn(t, st, fetchedTree(t, files, repoFetcher{kitsRepo: kits}), cfgSrc, "c2")
	if op := opOf(p, ConfigKindKit, "app"); op.Action != ConfigUnchanged || ConfigChanges(p) != 0 {
		t.Fatalf("ops %+v", p.Ops)
	}
	if len(p.refreshMarks) != 1 || p.refreshMarks[0].Name != "app" || p.refreshMarks[0].Commit != "c2" ||
		p.refreshMarks[0].Digest == markOf(st, ConfigKindKit, "app").Digest {
		t.Fatalf("refresh marks %+v", p.refreshMarks)
	}
	// With the refreshed mark written, the repo's next change is an update.
	if err := st.ApplyConfig(ConfigWrite{Kits: p.write.Kits, Marks: p.refreshMarks}); err != nil {
		t.Fatal(err)
	}
	kits.commit("main", "k3", map[string]string{"app/kit.yml": "kind: studio\nprompt: three\n"})
	p = gitPlanOn(t, st, fetchedTree(t, files, repoFetcher{kitsRepo: kits}), cfgSrc, "c3")
	if op := opOf(p, ConfigKindKit, "app"); op.Action != ConfigUpdate || len(p.Refusals) > 0 {
		t.Fatalf("op %+v refusals %v", op, p.Refusals)
	}
}

func TestPlanInlineKitFromGitRecordsProvenanceAndUntracks(t *testing.T) {
	st := NewMemStore()
	tr := treeOf(t, map[string]string{"kits/web/kit.yml": "kind: studio\n"})
	applyPlan(t, st, gitPlanOn(t, st, tr, cfgSrc, "c9"))
	k, _ := st.GetKit("web")
	want := KitSource{Repo: cfgSrc.Repo, Dir: "cfg/kits/web", Ref: "main", Commit: "c9"}
	if k.Source != nil || k.Meta[1].Source == nil || *k.Meta[1].Source != want {
		t.Fatalf("tracked %+v provenance %+v", k.Source, k.Meta[1].Source)
	}
	if mk := markOf(st, ConfigKindKit, "web"); mk.Commit != "c9" {
		t.Fatalf("mark %+v", mk)
	}
	// Tracked in Jam since: the repo's inline copy is an update that
	// untracks it, with no new version (same config).
	if err := st.SetKitSource("web", &KitSource{Repo: kitsRepo, Dir: "web", Ref: "main"}); err != nil {
		t.Fatal(err)
	}
	p := gitPlanOn(t, st, tr, cfgSrc, "c9")
	if op := opOf(p, ConfigKindKit, "web"); op.Action != ConfigUpdate || op.Path != "kits/web/kit.yml" {
		t.Fatalf("op %+v", op)
	}
	applyPlan(t, st, p)
	if k, _ := st.GetKit("web"); k.Source != nil || len(k.VersionNumbers()) != 1 {
		t.Fatalf("%+v", k)
	}
}

// An unreachable kit source plans no delete of its kit or of the path
// ancestors that track the same repo and ref.
func TestPlanSourceKitFetchFailureIsNotADelete(t *testing.T) {
	kits := newFakeFetcher(t, map[string]string{"main": "k1"}, map[string]map[string]string{"k1": {
		"app/kit.yml":  "kind: studio\nbase: {kit: ../base}\n",
		"base/kit.yml": "kind: studio\nprompt: hi\n",
	}})
	st := NewMemStore()
	files := map[string]string{"kits/app.source.yml": appSourceYML}
	applyPlan(t, st, gitPlanOn(t, st, fetchedTree(t, files, repoFetcher{kitsRepo: kits}), cfgSrc, "c1"))
	if _, ok := st.GetKit("base"); !ok || markOf(st, ConfigKindKit, "base").Name == "" {
		t.Fatal("the ancestor is not a managed kit")
	}
	broken := fetchedTree(t, files, repoFetcher{}) // the kits repo is unreachable
	p := gitPlanOn(t, st, broken, cfgSrc, "c2")
	for _, n := range []string{"app", "base"} {
		if op := opOf(p, ConfigKindKit, n); op.Action == ConfigDelete {
			t.Fatalf("an unreachable source plans a delete: %+v", op)
		}
	}
	if !slices.Equal(p.Refusals, []string{"kits/app.source.yml: git fetch failed: repository not found"}) {
		t.Fatalf("refusals %v: want only the fetch's", p.Refusals)
	}
	if len(p.KitSources) != 0 {
		t.Fatalf("an unfetched source is listed: %+v", p.KitSources)
	}
	// A .source.yml the tree refuses to load — misnamed, or missing git: —
	// protects its kit and the ancestors its live source brought in.
	for _, tc := range []struct{ name, path, body, refusal string }{
		{"misnamed", "kits/app.source.yaml", appSourceYML, "kits/app.source.yaml: use .yml"},
		{"no git", "kits/app.source.yml", "kind: kit-source\nversion: 1\n", "kits/app.source.yml"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := gitPlanOn(t, st, fetchedTree(t, map[string]string{tc.path: tc.body}, repoFetcher{kitsRepo: kits}), cfgSrc, "c3")
			for _, n := range []string{"app", "base"} {
				if op := opOf(p, ConfigKindKit, n); op.Action == ConfigDelete {
					t.Fatalf("a refused source file plans a delete: %+v", op)
				}
			}
			if !slices.ContainsFunc(p.Refusals, func(r string) bool { return strings.HasPrefix(r, tc.refusal) }) {
				t.Fatalf("refusals %v: want one at %s", p.Refusals, tc.refusal)
			}
		})
	}
}

// Kits a cycle leaves out of the tree are refused, never planned as deletes.
func TestPlanKitCycleIsNotADelete(t *testing.T) {
	st := NewMemStore()
	applyPlan(t, st, planOn(t, st, treeOf(t, map[string]string{
		"kits/a/kit.yml": "kind: studio\n",
		"kits/b/kit.yml": "kind: studio\nbase: {kit: a}\n",
	})))
	p := planOn(t, st, treeOf(t, map[string]string{
		"kits/a/kit.yml": "kind: studio\nbase: {kit: b}\n",
		"kits/b/kit.yml": "kind: studio\nbase: {kit: a}\n",
	}))
	if !slices.Contains(p.Refusals, "kits: cycle among a, b") {
		t.Fatalf("refusals %v", p.Refusals)
	}
	for _, n := range []string{"a", "b"} {
		if op := opOf(p, ConfigKindKit, n); op.Action == ConfigDelete {
			t.Fatalf("a kit in a cycle plans a delete: %+v", op)
		}
	}
}

// A tracked kit's delete is located at its .source.yml.
func TestPlanSourceKitDeleteIsAtItsSourceFile(t *testing.T) {
	st, _ := sourceKitJam(t)
	p := gitPlanOn(t, st, treeOf(t, map[string]string{}), cfgSrc, "c2")
	if op := opOf(p, ConfigKindKit, "app"); op.Action != ConfigDelete || op.Path != "kits/app.source.yml" {
		t.Fatalf("op %+v", op)
	}
}

func TestPlanKitUpdateCarriesItsDiff(t *testing.T) {
	st := NewMemStore()
	if _, _, err := PushKitFiles(st, "app", kittreetest.Files("kit.yml", "kind: studio\nprompt: a\n")); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	mustWrite(t, dir+"/kits/app/kit.yml", "kind: studio\nprompt: b\n", 0o644)
	tr, err := LoadConfigTree(dir)
	if err != nil {
		t.Fatal(err)
	}
	marks := []ConfigMark{{Kind: ConfigKindKit, Name: "app", Commit: "c", Digest: configObject{Canon: liveCanon(t, st, "app")}.Digest()}}
	plan := PlanConfig(ConfigPlanInput{Tree: tr, Snapshot: st.ExportConfig(), Marks: marks, Env: allCreds, Source: gitsource.Source{Repo: ConfigDirRepo}, Commit: ConfigDirCommit, Now: time.Unix(1, 0)})
	op := opOf(plan, ConfigKindKit, "app")
	if op.Action != ConfigUpdate || !strings.Contains(op.Diff, "  -prompt: a\n  +prompt: b\n") {
		t.Fatalf("op = %+v", op)
	}
}

// liveCanon is kit name's canonical form in st (its current tree's listing).
func liveCanon(t *testing.T, st Store, name string) []byte {
	t.Helper()
	v, _ := LoadKitVersion(st, name, 0)
	return kitCanon(v.Tree, st.KitBlob, nil)
}

func userOf(st *MemStore, name string) User {
	for _, u := range st.ListUsers() {
		if u.Name == name {
			return u
		}
	}
	return User{}
}

// The repo always wins: an unmanaged object the repo holds differently is
// updated and marked, never refused.
func TestPlanUpdatesUnmanagedObject(t *testing.T) {
	st := NewMemStore()
	if _, err := st.CreateUser(User{ID: ident.New(ident.User), Name: "bob", Status: StatusLive, Logins: []string{"bob@old.example"}}); err != nil {
		t.Fatal(err)
	}
	p := planOn(t, st, treeOf(t, map[string]string{"users/bob.yml": "kind: user\nversion: 1\nlogins: [bob@new.example]\n"}))
	if len(p.Refusals) > 0 || len(p.Ops) != 1 {
		t.Fatalf("ops %+v refusals %v", p.Ops, p.Refusals)
	}
	if op := p.Ops[0]; op.Kind != ConfigKindUser || op.Name != "bob" || op.Action != ConfigUpdate {
		t.Fatalf("op %+v", op)
	}
	applyPlan(t, st, p)
	if u := userOf(st, "bob"); !slices.Equal(u.Logins, []string{"bob@new.example"}) {
		t.Fatalf("user %+v", u)
	}
	if mk := markOf(st, ConfigKindUser, "bob"); mk.Commit != ConfigDirCommit {
		t.Fatalf("mark %+v", mk)
	}
}

func TestPlanAdoptsEqualUnmanaged(t *testing.T) {
	st := NewMemStore()
	if _, err := st.CreateUser(User{ID: ident.New(ident.User), Name: "bob", Status: StatusLive, Logins: []string{"bob@example.com"}}); err != nil {
		t.Fatal(err)
	}
	p := planOn(t, st, treeOf(t, map[string]string{"users/bob.yml": "kind: user\nversion: 1\nlogins: [bob@example.com]\n"}))
	if op := opOf(p, ConfigKindUser, "bob"); op.Action != ConfigAdopt || len(p.Refusals) > 0 {
		t.Fatalf("op %+v refusals %v", op, p.Refusals)
	}
	applyPlan(t, st, p)
	if mk := markOf(st, ConfigKindUser, "bob"); mk.Commit != ConfigDirCommit {
		t.Fatalf("mark %+v", mk)
	}
}

func TestPlanUpdatesUnmanagedKit(t *testing.T) {
	st := NewMemStore()
	if _, _, err := PushStudioKit(st, "k", "kind: studio\nprompt: jam\n"); err != nil {
		t.Fatal(err)
	}
	p := planOn(t, st, treeOf(t, map[string]string{"kits/k/kit.yml": "kind: studio\nprompt: repo\n"}))
	if op := opOf(p, ConfigKindKit, "k"); op.Action != ConfigUpdate || len(p.Refusals) > 0 {
		t.Fatalf("op %+v refusals %v", op, p.Refusals)
	}
	applyPlan(t, st, p)
	if k, _ := st.GetKit("k"); !slices.Contains(k.VersionNumbers(), 2) {
		t.Fatalf("no v2: %v", k.VersionNumbers())
	}
	if mk := markOf(st, ConfigKindKit, "k"); mk.Commit != ConfigDirCommit {
		t.Fatalf("mark %+v", mk)
	}
}

// A managed object edited in Jam since its mark is overwritten: the plan
// shows the Jam edit it replaces, with no refusal.
func TestPlanOverwritesEditedManaged(t *testing.T) {
	st := NewMemStore()
	applyPlan(t, st, planOn(t, st, treeOf(t, map[string]string{"destinations/gh.yml": ghDest})))
	d, _ := findDestination(st, "gh")
	d.Note = "edited in Jam"
	_ = st.AddDestination(d)
	p := planOn(t, st, treeOf(t, map[string]string{"destinations/gh.yml": ghDest + "note: repo\n"}))
	if op := opOf(p, ConfigKindDestination, "gh"); op.Action != ConfigUpdate || !strings.Contains(op.Before, "note: edited in Jam") ||
		!strings.Contains(op.After, "note: repo") || len(p.Refusals) > 0 {
		t.Fatalf("op %+v refusals %v", op, p.Refusals)
	}
	applyPlan(t, st, p)
	if d, _ := findDestination(st, "gh"); d.Note != "repo" {
		t.Fatalf("destination %+v", d)
	}
}

func TestPlanDeletesEditedManaged(t *testing.T) {
	st := NewMemStore()
	applyPlan(t, st, planOn(t, st, treeOf(t, map[string]string{"destinations/gh.yml": ghDest})))
	d, _ := findDestination(st, "gh")
	d.Note = "edited in Jam"
	_ = st.AddDestination(d)
	p := planOn(t, st, treeOf(t, nil))
	if op := opOf(p, ConfigKindDestination, "gh"); op.Action != ConfigDelete || len(p.Refusals) > 0 {
		t.Fatalf("op %+v refusals %v", op, p.Refusals)
	}
	applyPlan(t, st, p)
	if _, ok := findDestination(st, "gh"); ok {
		t.Fatal("gh not deleted")
	}
	if mk := markOf(st, ConfigKindDestination, "gh"); mk.Name != "" {
		t.Fatalf("mark kept %+v", mk)
	}
}

// A role's scope.rooms must name rooms of its project, in the planned
// state: a room the same plan adds resolves; one no file has is refused, as
// is a listed room the project file drops.
func TestPlanRoleRoomsMustExist(t *testing.T) {
	st := NewMemStore()
	files := map[string]string{
		"projects/app/project.yml":  "kind: project\nversion: 1\nrooms: [{key: ops}]\n",
		"projects/app/roles/ic.yml": "kind: role\nversion: 1\nscope: {rooms: [{name: ops, wake: all}]}\n",
	}
	applyPlan(t, st, planOn(t, st, treeOf(t, files)))
	if r, _ := st.GetRole("app", "ic"); len(r.Scope.Rooms) != 1 || r.Scope.Rooms[0] != (RoomMembership{Name: "ops", Wake: WakeAll}) {
		t.Fatalf("rooms = %+v", r.Scope.Rooms)
	}
	files["projects/app/roles/ic.yml"] = "kind: role\nversion: 1\nscope: {rooms: [{name: ops}, {name: eng}]}\n"
	p := planOn(t, st, treeOf(t, files))
	if want := "projects/app/roles/ic.yml: scope.rooms: eng is not a room of project app"; !slices.Contains(p.Refusals, want) {
		t.Errorf("missing %q in %v", want, p.Refusals)
	}
	files["projects/app/roles/ic.yml"] = "kind: role\nversion: 1\nscope: {rooms: [{name: ops, wake: all}]}\n"
	files["projects/app/project.yml"] = "kind: project\nversion: 1\n"
	p = planOn(t, st, treeOf(t, files))
	if want := "projects/app/roles/ic.yml: scope.rooms: ops is not a room of project app"; !slices.Contains(p.Refusals, want) {
		t.Errorf("unchanged role over a dropped room: missing %q in %v", want, p.Refusals)
	}
}

// A role's cache profile applies from the repo, is refused out of range at
// plan time, and survives export and re-import; a role without one stores
// the zero profile.
func TestPlanRoleCache(t *testing.T) {
	st := NewMemStore()
	files := map[string]string{
		"projects/app/project.yml":  "kind: project\nversion: 1\n",
		"projects/app/roles/ed.yml": "kind: role\nversion: 1\ncache: {ttl: 1h, keep-warm: 4h, threshold: 30000}\n",
		"projects/app/roles/ic.yml": "kind: role\nversion: 1\n",
	}
	applyPlan(t, st, planOn(t, st, treeOf(t, files)))
	if r, _ := st.GetRole("app", "ed"); r.Cache != (CachePolicy{TTL: time.Hour, KeepWarm: 4 * time.Hour, Threshold: 30000}) {
		t.Fatalf("cache = %+v", r.Cache)
	}
	if r, _ := st.GetRole("app", "ic"); r.Cache != (CachePolicy{}) {
		t.Fatalf("no cache = %+v", r.Cache)
	}
	exp, err := ExportConfigTree(st.ExportConfig(), st.ListConfigMarks(), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if y := exp.Files["projects/app/roles/ed.yml"]; !strings.Contains(y, "cache:\n  ttl: 1h\n  keep-warm: 4h\n  threshold: 30000\n") {
		t.Fatalf("exported:\n%s", y)
	}
	if y := exp.Files["projects/app/roles/ic.yml"]; strings.Contains(y, "cache") {
		t.Fatalf("exported a cache for a role without one:\n%s", y)
	}
	if p := planOn(t, st, exportTree(t, exp)); len(p.Refusals) > 0 || p.Counts()[ConfigUnchanged] != len(p.Ops) {
		t.Fatalf("re-import is not a no-op: %+v", p)
	}
	for cache, want := range map[string]string{
		"{ttl: 10m}":        "cache.ttl must be 5m or 1h",
		"{keep-warm: 25h}":  "cache.keep-warm must be 0 to 24h",
		"{threshold: -1}":   "cache.threshold must be >= 0",
		"{ttl: 5m, x: 1}":   `unknown field "x"`,
		"{keep-warm: soon}": "cache.keep-warm is not a duration (e.g. 90s, 30m, 4h)",
	} {
		files["projects/app/roles/ed.yml"] = "kind: role\nversion: 1\ncache: " + cache + "\n"
		tr, err := LoadConfigTree(writeTree(t, files))
		if err != nil {
			t.Fatal(err)
		}
		refusals := append(slices.Clone(tr.Refusals), planOn(t, st, tr).Refusals...)
		if want := "projects/app/roles/ed.yml: " + want; !slices.Contains(refusals, want) {
			t.Errorf("%s: missing %q in %v", cache, want, refusals)
		}
	}
	for _, cache := range []string{"{ttl: 5m}", "{keep-warm: 0}", "{keep-warm: 24h}", "{threshold: 0}"} {
		files["projects/app/roles/ed.yml"] = "kind: role\nversion: 1\ncache: " + cache + "\n"
		if p := planOn(t, st, treeOf(t, files)); len(p.Refusals) > 0 {
			t.Errorf("%s refused: %v", cache, p.Refusals)
		}
	}
}

// A credential the config repo names must be in a secret store
// (CredExists): each kind that names one refuses a name no store has, with
// the credential's own refusal; a connection's cred is checked as its
// webhook-cred is.
func TestPlanRefusesCredentialNoStoreHas(t *testing.T) {
	env := ConfigEnv{CredExists: func(n string) bool { return n == "stored" }}
	for _, tc := range []struct{ name, path, file string }{
		{"connection cred", "connections/acme.yml", "kind: connection\nversion: 1\nservice: discord\ncred: %s\n"},
		{"connection webhook-cred", "connections/lin.yml", "kind: connection\nversion: 1\nservice: linear\ncred: stored\nwebhook-cred: %s\n"},
		{"destination", "destinations/gh.yml", ghDest + "cred_name: %s\n"},
		{"model spec", "model-specs/fast.yml", "kind: model-spec\nversion: 1\ntype: claude\nharness-version: 2.1.3\nprincipal: {credential: %s}\nclaude: {provider: anthropic}\n"},
		{"assistant spec", "assistant-specs/haiku.yml", strings.Replace(assistantFile, "credential: anthropic", "credential: %s", 1)},
		{"role", "projects/app/roles/ic.yml", "kind: role\nversion: 1\nscope: {destinations: [gh], credentials: {gh: %s}, ttl: 1h}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{tc.path: fmt.Sprintf(tc.file, "stored")}
			if tc.name == "role" {
				files["projects/app/project.yml"] = "kind: project\nversion: 1\n"
				files["destinations/gh.yml"] = ghDest
			}
			st := NewMemStore()
			if p := planWith(t, st, treeOf(t, files), env); len(p.Refusals) > 0 {
				t.Fatalf("a stored credential is refused: %v", p.Refusals)
			}
			files[tc.path] = fmt.Sprintf(tc.file, "missing")
			p := planWith(t, st, treeOf(t, files), env)
			want := tc.path + ": credential missing: no secret store has it"
			if !slices.Contains(p.Refusals, want) {
				t.Fatalf("refusals = %v, want %q", p.Refusals, want)
			}
		})
	}
}

// A store that fails to answer is its own refusal, with the store's error,
// not "no secret store has it"; and every lookup of one plan shares one
// deadline.
func TestPlanRefusesCredentialAStoreFailedOn(t *testing.T) {
	var deadlines []time.Time
	env := ConfigEnv{CredLookup: func(ctx context.Context, n string) (bool, error) {
		d, ok := ctx.Deadline()
		if !ok {
			t.Errorf("lookup of %s has no deadline", n)
		}
		deadlines = append(deadlines, d)
		switch n {
		case "down":
			return false, &secretstore.StoreError{Store: "managed", Credential: n, Err: errors.New("503 UNAVAILABLE: hunter2")}
		case "odd":
			return false, errors.New("503 UNAVAILABLE: hunter2")
		}
		return n == "stored", nil
	}}
	files := map[string]string{
		"destinations/gh.yml":  ghDest + "cred_name: down\n",
		"destinations/lin.yml": "kind: destination\nversion: 1\nroute: /lin/\nupstream: https://api.linear.app\ncred_name: stored\n",
		"destinations/odd.yml": "kind: destination\nversion: 1\nroute: /odd/\nupstream: https://odd.example.com\ncred_name: odd\n",
	}
	p := planWith(t, NewMemStore(), treeOf(t, files), env)
	// The refusal names the store that failed, never its error text.
	want := []string{
		"destinations/gh.yml: credential down: secret store managed failed to answer (see the serve log)",
		"destinations/odd.yml: credential odd: a secret store failed to answer (see the serve log)",
	}
	if !slices.Equal(p.Refusals, want) {
		t.Fatalf("refusals = %q, want %q", p.Refusals, want)
	}
	if len(deadlines) != 3 || !deadlines[0].Equal(deadlines[1]) || !deadlines[0].Equal(deadlines[2]) {
		t.Fatalf("deadlines = %v, want one shared by every lookup", deadlines)
	}
}

// An object with another problem besides a credential no store has shows
// both, even when its validator stops at the other one.
func TestPlanShowsCredentialRefusalWithOtherProblems(t *testing.T) {
	env := ConfigEnv{CredExists: func(n string) bool { return n == "stored" }}
	for _, tc := range []struct{ name, path, file, other string }{
		{"destination", "destinations/gh.yml", ghDest + "cred_name: missing\noauth_beta: true\n", "oauth_beta was removed"},
		{"model spec", "model-specs/fast.yml", "kind: model-spec\nversion: 1\ntype: claude\nprincipal: {credential: missing}\nclaude: {provider: anthropic}\n", "version is required"},
		{"assistant spec", "assistant-specs/haiku.yml", strings.Replace(strings.Replace(assistantFile, "credential: anthropic", "credential: missing", 1), "model: {id: claude-haiku-4-5-20251001}\n", "", 1), "model.id is required"},
		{"role", "projects/app/roles/ic.yml", "kind: role\nversion: 1\nkit: nope\nscope: {destinations: [gh], credentials: {gh: missing}, ttl: 1h}\n", "kit nope not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{tc.path: tc.file}
			if tc.name == "role" {
				files["projects/app/project.yml"] = "kind: project\nversion: 1\n"
				files["destinations/gh.yml"] = ghDest
			}
			p := planWith(t, NewMemStore(), treeOf(t, files), env)
			i := slices.IndexFunc(p.Refusals, func(r string) bool { return strings.HasPrefix(r, tc.path+": ") })
			if i < 0 {
				t.Fatalf("refusals = %v, want one for %s", p.Refusals, tc.path)
			}
			if r := p.Refusals[i]; !strings.Contains(r, tc.other) || !strings.Contains(r, "credential missing: no secret store has it") {
				t.Fatalf("refusal = %q, want both %q and the credential's", r, tc.other)
			}
		})
	}
}

// accept-sessions-from names resolve to project ids against the planned
// state, a project the plan creates after the one that lists it included;
// the export shows names, so a re-plan is unchanged.
func TestPlanAcceptSessionsFromResolvesToIDs(t *testing.T) {
	st := NewMemStore()
	tr := treeOf(t, map[string]string{
		"projects/app/project.yml": "kind: project\nversion: 1\naccept-sessions-from: [zed, \"*\"]\n",
		"projects/zed/project.yml": "kind: project\nversion: 1\n",
	})
	applyPlan(t, st, planOn(t, st, tr))
	app, zed := mustProject(t, st, "app"), mustProject(t, st, "zed")
	if want := []string{string(zed.ID), "*"}; !slices.Equal(app.AcceptSessionsFrom, want) {
		t.Fatalf("stored = %q, want %q", app.AcceptSessionsFrom, want)
	}
	if again := planOn(t, st, tr); len(again.Refusals) > 0 || again.Counts()[ConfigUnchanged] != len(again.Ops) {
		t.Fatalf("re-plan %+v", again)
	}
	for list, want := range map[string]string{
		"[ghost]": `projects/app/project.yml: accept-sessions-from: project not found: "ghost"`,
		"[app]":   "projects/app/project.yml: accept-sessions-from lists the project itself (app)",
	} {
		bad := treeOf(t, map[string]string{"projects/app/project.yml": "kind: project\nversion: 1\naccept-sessions-from: " + list + "\n"})
		if p := planOn(t, st, bad); !slices.Contains(p.Refusals, want) {
			t.Errorf("%s: refusals %q, want %q", list, p.Refusals, want)
		}
	}
	// Deleting zed while app still lists it is refused: the repo would name a
	// removed project. Dropping it from app in the same plan, or deleting
	// both, applies, and the re-plan is unchanged.
	keepApp := treeOf(t, map[string]string{"projects/app/project.yml": "kind: project\nversion: 1\naccept-sessions-from: [zed]\n"})
	if p, want := planOn(t, st, keepApp), "cannot delete project zed: project app accepts sessions from it"; !slices.Contains(p.Refusals, want) {
		t.Errorf("refusals %q, want %q", p.Refusals, want)
	}
	if p := planOn(t, st, treeOf(t, map[string]string{"projects/other/project.yml": "kind: project\nversion: 1\n"})); len(p.Refusals) > 0 {
		t.Errorf("deleting both: refusals %q", p.Refusals)
	}
	dropZed := treeOf(t, map[string]string{"projects/app/project.yml": "kind: project\nversion: 1\naccept-sessions-from: [\"*\"]\n"})
	applyPlan(t, st, planOn(t, st, dropZed))
	if again := planOn(t, st, dropZed); len(again.Refusals) > 0 || again.Counts()[ConfigUnchanged] != len(again.Ops) {
		t.Fatalf("re-plan after delete %+v", again)
	}
}

// A project the repo's accept-sessions-from lists can be renamed in Jam (the
// list holds its id) but not removed: merging the removal would be refused.
// Once the repo drops it, removing works.
func TestRepoListedProjectRemoveRefused(t *testing.T) {
	st := NewMemStore()
	if err := st.CreateProject("zed"); err != nil {
		t.Fatal(err)
	}
	listing := treeOf(t, map[string]string{"projects/app/project.yml": "kind: project\nversion: 1\naccept-sessions-from: [zed]\n"})
	applyPlan(t, st, planOn(t, st, listing))
	if err := st.RenameProject("zed", "zed2"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if err := st.RemoveProject("zed2"); !errors.Is(err, ErrProjectInUse) {
		t.Fatalf("remove: err = %v, want ErrProjectInUse", err)
	}
	applyPlan(t, st, planOn(t, st, treeOf(t, map[string]string{"projects/app/project.yml": "kind: project\nversion: 1\n"})))
	if err := st.RemoveProject("zed2"); err != nil {
		t.Fatalf("remove once unlisted: %v", err)
	}
}

// Renaming the repo's lister (on a branch, where config edits happen) keeps
// the early refusal: the mark moves with the project.
func TestRenamedListerStillRefusesRemove(t *testing.T) {
	st := NewMemStore()
	if err := st.CreateProject("zed"); err != nil {
		t.Fatal(err)
	}
	listing := treeOf(t, map[string]string{"projects/app/project.yml": "kind: project\nversion: 1\naccept-sessions-from: [zed]\n"})
	applyPlan(t, st, planOn(t, st, listing))
	if err := st.RenameProject("app", "app2"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if err := st.RemoveProject("zed"); !errors.Is(err, ErrProjectInUse) || !strings.Contains(err.Error(), "app2") {
		t.Fatalf("remove: err = %v, want ErrProjectInUse naming app2", err)
	}
}

const projectWithBooks = `kind: project
version: 1
members: [{user: you}]
repos: [{repo: aethons-tools/cove, connection: gh}]
books:
  writers: [editor]
  reviewer: reviewer
  approvers: [you]
`

// booksTree is a project with every books setting, and the roles, member and
// repo they name.
func booksTree() map[string]string {
	return map[string]string{
		"projects/app/project.yml":        projectWithBooks,
		"projects/app/roles/editor.yml":   "kind: role\nversion: 1\n",
		"projects/app/roles/reviewer.yml": "kind: role\nversion: 1\n",
		"users/you.yml":                   "kind: user\nversion: 1\n",
		"connections/gh.yml":              "kind: connection\nversion: 1\nservice: github\ncred: gh-pat\n",
	}
}

// A project's books settings: planned, exported back as written, and a
// role, member or repo they name can't be deleted from under them.
func TestPlanProjectBooks(t *testing.T) {
	files := booksTree()
	st := NewMemStore()
	applyPlan(t, st, planOn(t, st, treeOf(t, files)))
	p, _ := st.GetProject("app")
	you, _ := st.LookupName(ident.User, "you")
	want := ProjectBooks{Writers: []string{"editor"}, Reviewer: "reviewer", Approvers: []ident.ID{you}}
	if !reflect.DeepEqual(p.Books, want) {
		t.Fatalf("Books = %+v, want %+v", p.Books, want)
	}
	exp, err := ExportConfigTree(st.ExportConfig(), nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	wantYAML := "books:\n  writers:\n    - editor\n  reviewer: reviewer\n  approvers:\n    - you\n"
	if got := exp.Files["projects/app/project.yml"]; !strings.Contains(got, wantYAML) {
		t.Fatalf("exported:\n%s", got)
	}
	if again := planOn(t, st, exportTree(t, exp)); len(again.Refusals) > 0 || again.Counts()[ConfigUnchanged] != len(again.Ops) {
		t.Fatalf("re-plan of the export: %+v", again)
	}
	for _, tc := range []struct{ drop, replace, want string }{
		{drop: "projects/app/roles/editor.yml", want: "projects/app/project.yml: books.writers: editor is not a role of project app"},
		{drop: "projects/app/roles/reviewer.yml", want: "projects/app/project.yml: books.reviewer: reviewer is not a role of project app"},
		{replace: "members: [{user: you}]\n", want: "projects/app/project.yml: books.approvers: you is not a member of project app"},
	} {
		changed := maps.Clone(files)
		if tc.drop != "" {
			delete(changed, tc.drop)
		} else {
			changed["projects/app/project.yml"] = strings.Replace(projectWithBooks, tc.replace, "", 1)
		}
		if p := planOn(t, st, treeOf(t, changed)); !slices.Contains(p.Refusals, tc.want) {
			t.Errorf("refusals %v, want %q", p.Refusals, tc.want)
		}
	}
	cleared := maps.Clone(files)
	cleared["projects/app/project.yml"] = "kind: project\nversion: 1\nbooks: {writers: []}\n"
	applyPlan(t, st, planOn(t, st, treeOf(t, cleared)))
	if p, _ := st.GetProject("app"); !reflect.DeepEqual(p.Books, ProjectBooks{}) {
		t.Fatalf("cleared books = %+v", p.Books)
	}
}

func TestPlanProjectBooksRefusals(t *testing.T) {
	for _, tc := range []struct{ books, want string }{
		{"books: {writers: [ghost]}", "projects/app/project.yml: books.writers: ghost is not a role of project app"},
		{"books: {reviewer: ghost}", "projects/app/project.yml: books.reviewer: ghost is not a role of project app"},
		{"books: {writers: ['']}", "books.writers: entry 1 is empty"},
		{"books: {approvers: [nobody]}", "books.approvers: nobody is not a user in the repo or Jam"},
		{"books: {approvers: [alice]}", "projects/app/project.yml: books.approvers: alice is not a member of project app"},
		{"books: {approvers: [you, you]}", "books.approvers: lists you twice"},
	} {
		files := map[string]string{
			"projects/app/project.yml":      "kind: project\nversion: 1\nmembers: [{user: you}]\nrepos: [{repo: aethons-tools/cove, connection: gh}]\n" + tc.books + "\n",
			"projects/app/roles/editor.yml": "kind: role\nversion: 1\n",
			"projects/web/roles/ghost.yml":  "kind: role\nversion: 1\n", // another project's role
			"users/you.yml":                 "kind: user\nversion: 1\n",
			"users/alice.yml":               "kind: user\nversion: 1\n", // not a member
			"connections/gh.yml":            "kind: connection\nversion: 1\nservice: github\ncred: gh-pat\n",
		}
		p := planOn(t, NewMemStore(), treeOf(t, files))
		if !slices.ContainsFunc(p.Refusals, func(r string) bool { return strings.Contains(r, tc.want) }) {
			t.Errorf("%s: refusals %v, want %q", tc.books, p.Refusals, tc.want)
		}
	}
}

// A repos: entry's publish: connection is planned as a live github
// connection, kept apart from connection:, and exported back.
func TestPlanProjectRepoPublish(t *testing.T) {
	project := func(repos string) map[string]string {
		return map[string]string{
			"projects/app/project.yml":   "kind: project\nversion: 1\nrepos: " + repos + "\n",
			"connections/gh-read.yml":    "kind: connection\nversion: 1\nservice: github\ncred: gh-pat\n",
			"connections/gh-release.yml": "kind: connection\nversion: 1\nservice: github\ncred: gh-release-pat\n",
			"connections/lin.yml":        "kind: connection\nversion: 1\nservice: linear\ncred: lin-key\n",
		}
	}
	st := NewMemStore()
	applyPlan(t, st, planOn(t, st, treeOf(t, project("[{repo: aethons-tools/cove, connection: gh-read, publish: gh-release}]"))))
	p, _ := st.GetProject("app")
	read, _ := st.LookupName(ident.Connection, "gh-read")
	rel, _ := st.LookupName(ident.Connection, "gh-release")
	if len(p.Repos) != 1 || p.Repos[0].Connection != read || p.Repos[0].Publish != rel || read == rel {
		t.Fatalf("Repos = %+v, want connection %s and publish %s", p.Repos, read, rel)
	}
	exp, err := ExportConfigTree(st.ExportConfig(), nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := exp.Files["projects/app/project.yml"]; !strings.Contains(got, "publish: gh-release") || !strings.Contains(got, "connection: gh-read") {
		t.Fatalf("exported:\n%s", got)
	}
	if again := planOn(t, st, exportTree(t, exp)); len(again.Refusals) > 0 || again.Counts()[ConfigUnchanged] != len(again.Ops) {
		t.Fatalf("re-plan of the export: %+v", again)
	}

	// An entry with no publish: exports none.
	st2 := NewMemStore()
	applyPlan(t, st2, planOn(t, st2, treeOf(t, project("[{repo: aethons-tools/cove, connection: gh-read}]"))))
	if p, _ := st2.GetProject("app"); p.Repos[0].Publish != "" {
		t.Errorf("Publish = %q, want none", p.Repos[0].Publish)
	}
	exp2, _ := ExportConfigTree(st2.ExportConfig(), nil, nil, true)
	if strings.Contains(exp2.Files["projects/app/project.yml"], "publish") {
		t.Errorf("exported a publish: %s", exp2.Files["projects/app/project.yml"])
	}

	for repos, want := range map[string]string{
		"[{repo: aethons-tools/cove, connection: gh-read, publish: ghost}]":   "publish connection ghost is not in the repo or Jam",
		"[{repo: aethons-tools/cove, connection: gh-read, publish: lin}]":     "want a github connection",
		"[{repo: aethons-tools/cove, connection: gh-read, publish: gh-read}]": "is its connection too",
	} {
		pl := planOn(t, NewMemStore(), treeOf(t, project(repos)))
		if !slices.ContainsFunc(pl.Refusals, func(r string) bool { return strings.Contains(r, want) }) {
			t.Errorf("%s: refusals %v, want %q", repos, pl.Refusals, want)
		}
	}
}

// A project's work.key-prefix: planned, exported back as written, minted
// with, and cleared by a block with none.
func TestPlanProjectWork(t *testing.T) {
	files := map[string]string{"projects/app/project.yml": "kind: project\nversion: 1\nwork:\n  key-prefix: ' APP '\n"}
	st := NewMemStore()
	applyPlan(t, st, planOn(t, st, treeOf(t, files)))
	p, _ := st.GetProject("app")
	if p.Work.KeyPrefix != "APP" {
		t.Fatalf("work = %+v", p.Work)
	}
	exp, err := ExportConfigTree(st.ExportConfig(), nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := exp.Files["projects/app/project.yml"]; !strings.Contains(got, "work:\n  key-prefix: APP\n") {
		t.Fatalf("exported:\n%s", got)
	}
	if again := planOn(t, st, exportTree(t, exp)); len(again.Refusals) > 0 || again.Counts()[ConfigUnchanged] != len(again.Ops) {
		t.Fatalf("re-plan of the export: %+v", again)
	}
	units := NewMemUnitStore(nil, nil)
	units.KeyPrefixes(ProjectKeyPrefixes(st))
	if u, err := units.Create(context.Background(), p.ID, UnitFields{Title: "First"}, "user:ann"); err != nil || u.UnitKey != "APP-1" {
		t.Fatalf("Create = %+v, %v; want APP-1", u, err)
	}
	files["projects/app/project.yml"] = "kind: project\nversion: 1\nwork: {}\n"
	applyPlan(t, st, planOn(t, st, treeOf(t, files)))
	if p, _ := st.GetProject("app"); p.Work.KeyPrefix != "" {
		t.Fatalf("cleared work = %+v", p.Work)
	}
}

func TestPlanProjectWorkRefusals(t *testing.T) {
	for _, tc := range []struct{ work, want string }{
		{"work: {key-prefix: cov}", `projects/app/project.yml: work.key-prefix: "cov" isn't 1 to 10 capital letters or digits, starting with a letter`},
		{"work: {key-prefix: 1COV}", `work.key-prefix: "1COV" isn't`},
		{"work: {key-prefix: ABCDEFGHIJK}", `work.key-prefix: "ABCDEFGHIJK" isn't`},
		{"work: {key-prefix: CO-V}", `work.key-prefix: "CO-V" isn't`},
		{"work: {key-prefix: COV, next: 3}", `unknown field "next"`},
		{"work: {key-prefix: WEB}", "projects/web/project.yml: work.key-prefix: project app has key prefix WEB"},
	} {
		files := map[string]string{
			"projects/app/project.yml": "kind: project\nversion: 1\n" + tc.work + "\n",
			"projects/web/project.yml": "kind: project\nversion: 1\nwork: {key-prefix: WEB}\n",
		}
		p := planOn(t, NewMemStore(), treeOf(t, files))
		if !slices.ContainsFunc(p.Refusals, func(r string) bool { return strings.Contains(r, tc.want) }) {
			t.Errorf("%s: refusals %v, want %q", tc.work, p.Refusals, tc.want)
		}
	}
}

// The plan refuses a key prefix another project's units' keys have, and
// keeps one the project's own units have.
func TestPlanProjectWorkUnitKeys(t *testing.T) {
	st := NewMemStore()
	applyPlan(t, st, planOn(t, st, treeOf(t, map[string]string{
		"projects/app/project.yml": "kind: project\nversion: 1\n",
		"projects/web/project.yml": "kind: project\nversion: 1\n",
	})))
	web, _ := st.GetProject("web")
	units := NewMemUnitStore(nil, nil)
	if _, err := units.CreateRef(context.Background(), web.ID, &UnitRef{Connection: "linear", Key: "COV-7", Issue: "uuid-7"}, false); err != nil {
		t.Fatal(err)
	}
	plan := func(project string) ConfigPlan {
		files := map[string]string{
			"projects/app/project.yml": "kind: project\nversion: 1\n",
			"projects/web/project.yml": "kind: project\nversion: 1\n",
		}
		files["projects/"+project+"/project.yml"] += "work: {key-prefix: COV}\n"
		env := allCreds
		env.UnitKeyProjects = UnitKeyProjects(st, units)
		return PlanConfig(ConfigPlanInput{Tree: treeOf(t, files), Snapshot: st.ExportConfig(), Env: env, Source: gitsource.Source{Repo: ConfigDirRepo}, Commit: ConfigDirCommit, Now: planNow})
	}
	want := "projects/app/project.yml: work.key-prefix: project web's units have keys COV-<n>"
	if p := plan("app"); !slices.Contains(p.Refusals, want) {
		t.Fatalf("refusals %v, want %q", p.Refusals, want)
	}
	if p := plan("web"); len(p.Refusals) > 0 {
		t.Fatalf("the project's own units' prefix: refusals %v", p.Refusals)
	}
}
