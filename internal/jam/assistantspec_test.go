package jam

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/jam/assistantspec"
)

// validAssistant is a valid assistant spec; tests mutate copies.
func validAssistant() AssistantSpec {
	return AssistantSpec{
		Name:      "haiku-assistant",
		Model:     assistantspec.Model{ID: "claude-haiku-4-5-20251001"},
		Principal: AssistantPrincipal{Credential: "anthropic"},
		Provider:  "anthropic",
		Duties:    AssistantDuties{Triage: true, Focus: true},
		Timeouts:  assistantspec.Timeouts{Triage: "2s"},
	}
}

func TestValidateAssistantSpecPrincipal(t *testing.T) {
	if err := ValidateAssistantSpec(validAssistant(), credIs("anthropic"), "pool-sub"); err != nil {
		t.Fatalf("valid spec refused: %v", err)
	}
	for _, tc := range []struct{ cred, want string }{
		{"", "principal.credential is required"},
		{PoolPrincipal, `"pool" is the subscription pool`},
		{"pool-sub", `"pool-sub" is the subscription pool`}, // the pool's cred-name
		{"ghost", `"ghost" does not resolve`},
	} {
		a := validAssistant()
		a.Principal.Credential = tc.cred
		err := ValidateAssistantSpec(a, credIs("anthropic", "pool-sub"), "pool-sub")
		if WriteStatus(err, 0) != http.StatusBadRequest || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("credential %q: err = %v, want 400 %q", tc.cred, err, tc.want)
		}
	}
	a := validAssistant()
	a.Duties = AssistantDuties{}
	if err := ValidateAssistantSpec(a, credIs("anthropic"), ""); WriteStatus(err, 0) != http.StatusBadRequest {
		t.Fatalf("no duties: err = %v, want 400", err)
	}
}

// A model-spec's assistant is empty or an existing assistant spec.
func TestModelSpecAssistantMustExist(t *testing.T) {
	st := NewMemStore()
	creds := credIs("anthropic")
	m := validSpec()
	m.Assistant = "haiku-assistant"
	if err := CreateModelSpec(st, m, creds, false); WriteStatus(err, 0) != http.StatusBadRequest || !strings.Contains(err.Error(), `assistant "haiku-assistant"`) {
		t.Fatalf("missing assistant: err = %v, want 400", err)
	}
	must(t, st.PutAssistantSpec(validAssistant()))
	must(t, CreateModelSpec(st, m, creds, false))
	m.Assistant = ""
	must(t, UpdateModelSpec(st, m, creds, false))
}

// An assistant spec a model-spec names can't be deleted; the refusal names it.
func TestRemoveAssistantSpecRefusedWhileNamed(t *testing.T) {
	st := NewMemStore()
	must(t, st.PutAssistantSpec(validAssistant()))
	m := validSpec()
	m.Assistant = "haiku-assistant"
	must(t, st.PutModelSpec(m))
	err := st.RemoveAssistantSpec("haiku-assistant")
	if !errors.Is(err, ErrAssistantSpecInUse) || !strings.Contains(err.Error(), m.Name) {
		t.Fatalf("err = %v, want ErrAssistantSpecInUse naming %s", err, m.Name)
	}
	m.Assistant = ""
	must(t, st.PutModelSpec(m))
	must(t, st.RemoveAssistantSpec("haiku-assistant"))
	if err := st.RemoveAssistantSpec("haiku-assistant"); err == nil {
		t.Fatal("removing an absent assistant spec must error")
	}
}

func TestAdminAssistantSpecListShow(t *testing.T) {
	store := NewMemStore()
	h := NewAdminHandler(store, nil, nil, LoopbackAuthenticator{}, credIs("anthropic"), nil, slog.New(slog.NewTextHandler(io.Discard, nil)), nil,
		WithAssistantSpecs(store))
	must(t, store.PutAssistantSpec(validAssistant()))
	idle := validAssistant()
	idle.Name = "a-idle"
	must(t, store.PutAssistantSpec(idle))
	for _, n := range []string{"fast", "slow"} {
		m := validSpec()
		m.Name, m.Assistant = n, "haiku-assistant"
		must(t, store.PutModelSpec(m))
	}

	rec := doReq(t, h, "GET", "/admin/assistant-specs", nil)
	var list []AssistantSpecRow
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list) != 2 {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	if list[0].Name != "a-idle" || len(list[0].UsedBy) != 0 || list[1].Name != "haiku-assistant" || !slices.Equal(list[1].UsedBy, []string{"fast", "slow"}) {
		t.Fatalf("list = %+v", list)
	}
	rec = doReq(t, h, "GET", "/admin/assistant-specs/haiku-assistant", nil)
	var got AssistantSpec
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Model.ID != "claude-haiku-4-5-20251001" || !got.Duties.Triage {
		t.Fatalf("show = %d %s", rec.Code, rec.Body)
	}
	if rec := doReq(t, h, "GET", "/admin/assistant-specs/ghost", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("show missing = %d, want 404", rec.Code)
	}
}

// The assistant runs in Jam: the model-spec delivered to a studio is the
// same with or without one.
func TestModelSpecForStripsAssistant(t *testing.T) {
	st := connectorStore(t, []Destination{legacyAnthropic}, map[string]Scope{"w": {Destinations: []string{"anthropic"}}})
	must(t, st.PutAssistantSpec(validAssistant()))
	m := validSpec()
	m.Name = DefaultModelSpec
	must(t, st.PutModelSpec(m))
	before, err := ModelSpecFor(st, actorWith("w"))
	if err != nil || before == nil {
		t.Fatalf("ModelSpecFor = %v, %v", before, err)
	}
	m.Assistant = "haiku-assistant"
	must(t, st.PutModelSpec(m))
	after, err := ModelSpecFor(st, actorWith("w"))
	if err != nil || after == nil || after.Assistant != "" {
		t.Fatalf("ModelSpecFor = %+v, %v", after, err)
	}
	if string(mustJSON(t, before)) != string(mustJSON(t, after)) {
		t.Fatalf("delivered spec changed:\n%s\n%s", mustJSON(t, before), mustJSON(t, after))
	}
}

const assistantFile = `kind: assistant-spec
version: 1
model: {id: claude-haiku-4-5-20251001}
principal: {credential: anthropic}
provider: anthropic
duties: {triage: true, links: true}
timeouts: {links: 2s}
note: the assistant
`

const fastNaming = "kind: model-spec\nversion: 1\ntype: claude\nharness-version: 2.1.3\nprincipal: {credential: anthropic}\nclaude: {provider: anthropic}\nassistant: haiku\n"

func TestParseAssistantSpecFileIsStrict(t *testing.T) {
	f, err := ParseAssistantSpecFile("assistant-specs/haiku.yml", "haiku", []byte(assistantFile))
	if err != nil || f.spec().Name != "haiku" || !f.spec().Duties.Links || f.spec().Timeouts.Links != "2s" {
		t.Fatalf("parse = %+v, %v", f, err)
	}
	if _, err := ParseAssistantSpecFile("assistant-specs/haiku.yml", "haiku", []byte(assistantFile+"temperature: 1\n")); err == nil || !strings.Contains(err.Error(), `unknown field "temperature"`) {
		t.Fatalf("unknown key: err = %v", err)
	}
	if _, err := ParseAssistantSpecFile("assistant-specs/haiku.yml", "haiku", []byte(strings.Replace(assistantFile, "assistant-spec", "model-spec", 1))); err == nil {
		t.Fatal("wrong kind accepted")
	}
}

// The config-git round trip: the plan creates the assistant spec before the
// model-spec naming it, an export writes both back as they were, a re-plan
// is unchanged, and deleting the named spec is refused until no model-spec
// names it.
func TestPlanAssistantSpecRoundTrip(t *testing.T) {
	files := map[string]string{"assistant-specs/haiku.yml": assistantFile, "model-specs/fast.yml": fastNaming}
	st := NewMemStore()
	p := planOn(t, st, treeOf(t, files))
	if len(p.Refusals) > 0 {
		t.Fatal(p.Refusals)
	}
	var order []string
	for _, o := range p.Ops {
		order = append(order, o.Kind+" "+o.Name+" "+o.Action)
	}
	if !slices.Equal(order, []string{"assistant-spec haiku create", "model-spec fast create"}) {
		t.Fatalf("ops %v", order)
	}
	applyPlan(t, st, p)
	if a, ok := st.GetAssistantSpec("haiku"); !ok || a.Note != "the assistant" {
		t.Fatalf("stored %+v %v", a, ok)
	}
	if m, _ := st.GetModelSpec("fast"); m.Assistant != "haiku" {
		t.Fatalf("model-spec assistant %q", m.Assistant)
	}

	exp, err := ExportConfigTree(st.ExportConfig(), nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := exp.Files["assistant-specs/haiku.yml"]; got != assistantFileCanon {
		t.Fatalf("exported:\n%s", got)
	}
	if again := planOn(t, st, exportTree(t, exp)); len(again.Refusals) > 0 || again.Counts()[ConfigUnchanged] != len(again.Ops) {
		t.Fatalf("re-plan of the export: %+v", again)
	}

	del := planOn(t, st, treeOf(t, map[string]string{"model-specs/fast.yml": fastNaming}))
	if !slices.ContainsFunc(del.Refusals, func(r string) bool {
		return strings.Contains(r, "cannot delete assistant-spec haiku") && strings.Contains(r, `model-spec fast`)
	}) {
		t.Fatalf("delete of a named spec not refused: %v", del.Refusals)
	}
	unnamed := strings.Replace(fastNaming, "assistant: haiku\n", "", 1)
	ok := planOn(t, st, treeOf(t, map[string]string{"model-specs/fast.yml": unnamed}))
	if len(ok.Refusals) > 0 || opOf(ok, ConfigKindAssistantSpec, "haiku").Action != ConfigDelete {
		t.Fatalf("delete once unnamed: %+v", ok)
	}
	applyPlan(t, st, ok)
	if _, found := st.GetAssistantSpec("haiku"); found {
		t.Fatal("assistant spec not deleted")
	}
}

// assistantFileCanon is assistantFile as config write renders it.
const assistantFileCanon = `kind: assistant-spec
version: 1
model:
  id: claude-haiku-4-5-20251001
principal:
  credential: anthropic
provider: anthropic
duties:
  triage: true
  links: true
timeouts:
  links: 2s
note: the assistant
`

func TestPlanAssistantSpecRefusals(t *testing.T) {
	missing := planOn(t, NewMemStore(), treeOf(t, map[string]string{"model-specs/fast.yml": fastNaming}))
	if !slices.Contains(missing.Refusals, `model-specs/fast.yml: assistant "haiku" is not an assistant spec`) {
		t.Fatalf("refusals %v", missing.Refusals)
	}
	pooled := strings.Replace(assistantFile, "credential: anthropic", "credential: pool", 1)
	p := planOn(t, NewMemStore(), treeOf(t, map[string]string{"assistant-specs/haiku.yml": pooled}))
	if !slices.ContainsFunc(p.Refusals, func(r string) bool {
		return strings.HasPrefix(r, "assistant-specs/haiku.yml: principal.credential \"pool\"")
	}) {
		t.Fatalf("refusals %v", p.Refusals)
	}
	st := NewMemStore()
	env := allCreds
	env.PoolConfigured, env.PoolCredName = true, "anthropic"
	p = PlanConfig(ConfigPlanInput{Tree: treeOf(t, map[string]string{"assistant-specs/haiku.yml": assistantFile}), Snapshot: st.ExportConfig(), Env: env, Now: planNow})
	if !slices.ContainsFunc(p.Refusals, func(r string) bool { return strings.Contains(r, `"anthropic" is the subscription pool`) }) {
		t.Fatalf("the pool's cred-name accepted: %v", p.Refusals)
	}
	unknown := planOn(t, NewMemStore(), treeOf(t, map[string]string{"assistant-specs/haiku.yml": assistantFile + "temperature: 1\n"}))
	if !slices.Contains(unknown.Refusals, `assistant-specs/haiku.yml: unknown field "temperature"`) {
		t.Fatalf("refusals %v", unknown.Refusals)
	}
}

// jam export and jam import carry assistant specs; an import refuses a
// model-spec naming an assistant spec the backup lacks, and an invalid spec.
func TestSnapshotAssistantSpecs(t *testing.T) {
	src := NewMemStore()
	must(t, src.PutAssistantSpec(validAssistant()))
	m := validSpec()
	m.Assistant = "haiku-assistant"
	must(t, src.PutModelSpec(m))
	snap := src.ExportConfig()
	if len(snap.AssistantSpecs) != 1 || snap.AssistantSpecs[0].Name != "haiku-assistant" {
		t.Fatalf("export %+v", snap.AssistantSpecs)
	}
	dst := NewMemStore()
	must(t, dst.ImportConfig(snap))
	if a, ok := dst.GetAssistantSpec("haiku-assistant"); !ok || a.Timeouts.Triage != "2s" {
		t.Fatalf("imported %+v %v", a, ok)
	}
	if err := dst.ImportConfig(snap); !errors.Is(err, ErrConfigNotEmpty) {
		t.Fatalf("re-import into a non-empty store: %v", err)
	}

	orphan := src.ExportConfig()
	orphan.AssistantSpecs = nil
	if err := NewMemStore().ImportConfig(orphan); !errors.Is(err, ErrInvalidConfig) || !strings.Contains(err.Error(), "haiku-assistant") {
		t.Fatalf("orphan reference: err = %v", err)
	}
	bad := src.ExportConfig()
	bad.AssistantSpecs[0].Principal.Credential = PoolPrincipal
	if err := NewMemStore().ImportConfig(bad); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("pool principal: err = %v", err)
	}
	if b, _ := json.Marshal(NewMemStore().ExportConfig()); strings.Contains(string(b), "assistant_specs") {
		t.Fatal("an export without assistant specs must omit the field")
	}
}

// ApplyConfigTree writes assistant specs through Store.ApplyConfig.
func TestApplyConfigTreeAssistantSpec(t *testing.T) {
	st := NewMemStore()
	tr := treeOf(t, map[string]string{"assistant-specs/haiku.yml": assistantFile})
	if _, err := ApplyConfigTree(context.Background(), st, nil, tr, allCreds, dirOpts(), nil, "local"); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.GetAssistantSpec("haiku"); !ok {
		t.Fatal("not applied")
	}
}

const projectWithRepos = `kind: project
version: 1
repos:
  - {repo: aethons-tools/cove, connection: gh}
  - {repo: aethons-tools/jam-config, connection: gh}
docs-site: https://docs.example.com/
`

// A project's repos and docs-site: planned with their connections resolved,
// exported back as written, and a connection a repo names can't be deleted.
func TestPlanProjectReposAndDocsSite(t *testing.T) {
	files := map[string]string{
		"connections/gh.yml":       "kind: connection\nversion: 1\nservice: github\ncred: gh-pat\n",
		"projects/app/project.yml": projectWithRepos,
	}
	st := NewMemStore()
	applyPlan(t, st, planOn(t, st, treeOf(t, files)))
	p, _ := st.GetProject("app")
	c, _ := st.liveConnectionNamed("gh")
	if len(p.Repos) != 2 || p.Repos[0] != (ProjectRepo{Repo: "aethons-tools/cove", Connection: c.ID}) || p.DocsSite != "https://docs.example.com/" {
		t.Fatalf("project %+v", p)
	}
	exp, err := ExportConfigTree(st.ExportConfig(), nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := exp.Files["projects/app/project.yml"]; !strings.Contains(got, "repos:\n  - repo: aethons-tools/cove\n    connection: gh\n") || !strings.Contains(got, "docs-site: https://docs.example.com/\n") {
		t.Fatalf("exported:\n%s", got)
	}
	if again := planOn(t, st, exportTree(t, exp)); len(again.Refusals) > 0 || again.Counts()[ConfigUnchanged] != len(again.Ops) {
		t.Fatalf("re-plan of the export: %+v", again)
	}
	del := planOn(t, st, treeOf(t, map[string]string{"projects/app/project.yml": projectWithRepos}))
	if !slices.ContainsFunc(del.Refusals, func(r string) bool {
		return strings.Contains(r, "cannot delete connection gh") && strings.Contains(r, "repo aethons-tools/cove")
	}) {
		t.Fatalf("delete of a repo's connection not refused: %v", del.Refusals)
	}
}

const projectWithTeamSite = `kind: project
version: 1
team-site: {url: https://team.example.com/, connection: team-access}
`

// A project's team-site: planned with its cloudflare-access connection
// resolved, exported back as written, and its connection can't be deleted.
func TestPlanProjectTeamSite(t *testing.T) {
	files := map[string]string{
		"connections/team-access.yml": "kind: connection\nversion: 1\nservice: cloudflare-access\ncred: team-token\n",
		"projects/app/project.yml":    projectWithTeamSite,
	}
	st := NewMemStore()
	applyPlan(t, st, planOn(t, st, treeOf(t, files)))
	p, _ := st.GetProject("app")
	c, _ := st.liveConnectionNamed("team-access")
	if p.TeamSite == nil || *p.TeamSite != (TeamSite{URL: "https://team.example.com/", Connection: c.ID}) {
		t.Fatalf("project %+v", p)
	}
	exp, err := ExportConfigTree(st.ExportConfig(), nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := exp.Files["projects/app/project.yml"]; !strings.Contains(got, "team-site:\n  url: https://team.example.com/\n  connection: team-access\n") {
		t.Fatalf("exported:\n%s", got)
	}
	if again := planOn(t, st, exportTree(t, exp)); len(again.Refusals) > 0 || again.Counts()[ConfigUnchanged] != len(again.Ops) {
		t.Fatalf("re-plan of the export: %+v", again)
	}
	del := planOn(t, st, treeOf(t, map[string]string{"projects/app/project.yml": projectWithTeamSite}))
	if !slices.ContainsFunc(del.Refusals, func(r string) bool {
		return strings.Contains(r, "cannot delete connection team-access") && strings.Contains(r, "team-site")
	}) {
		t.Fatalf("delete of the team-site's connection not refused: %v", del.Refusals)
	}
}

func TestPlanProjectTeamSiteRefusals(t *testing.T) {
	conns := map[string]string{
		"connections/team-access.yml": "kind: connection\nversion: 1\nservice: cloudflare-access\ncred: team-token\n",
		"connections/gh.yml":          "kind: connection\nversion: 1\nservice: github\ncred: gh-pat\n",
	}
	for _, tc := range []struct{ project, want string }{
		{"team-site: {url: http://team.example.com/, connection: team-access}", "team-site.url must be an https base URL"},
		{"team-site: {url: team.example.com, connection: team-access}", "team-site.url must be an https base URL"},
		{"team-site: {url: 'https://team.example.com/#x', connection: team-access}", "team-site.url must be an https base URL"},
		{"team-site: {url: 'https://team.example.com/?', connection: team-access}", "team-site.url must be an https base URL"},
		{"team-site: {url: 'https://team.example.com/a b/', connection: team-access}", "team-site.url must be an https base URL"},
		{"team-site: {url: 'https://team.example.com:99999/', connection: team-access}", "team-site.url must be an https base URL"},
		{"team-site: {url: https://team.example.com/}", "team-site.connection is required"},
		{"team-site: {url: https://team.example.com/, connection: ghost}", "team-site: connection ghost is not in the repo or Jam"},
		{"team-site: {url: https://team.example.com/, connection: gh}", `team-site: connection "gh" is a github connection; want a cloudflare-access connection`},
		{"rooms: [{key: ops, bindings: [{connection: team-access, ref: x}]}]", "is a cloudflare-access connection"},
	} {
		files := maps.Clone(conns)
		files["projects/app/project.yml"] = "kind: project\nversion: 1\n" + tc.project + "\n"
		p := planOn(t, NewMemStore(), treeOf(t, files))
		if !slices.ContainsFunc(p.Refusals, func(r string) bool { return strings.Contains(r, tc.want) }) {
			t.Errorf("%s: refusals %v, want %q", tc.project, p.Refusals, tc.want)
		}
	}
}

func TestPlanProjectReposRefusals(t *testing.T) {
	conns := map[string]string{
		"connections/gh.yml":     "kind: connection\nversion: 1\nservice: github\ncred: gh-pat\n",
		"connections/linear.yml": "kind: connection\nversion: 1\nservice: linear\ncred: lin\n",
	}
	for _, tc := range []struct{ project, want string }{
		{"repos: [{repo: cove, connection: gh}]", "repos[0].repo"},
		{"repos: [{repo: a/b, connection: ''}]", "repos[0].connection is required"},
		{"repos: [{repo: a/b, connection: gh}, {repo: A/B, connection: gh}]", "repos lists A/B twice"},
		{"repos: [{repo: a/b, connection: ghost}]", "a/b's connection ghost is not in the repo or Jam"},
		{"repos: [{repo: a/b, connection: linear}]", `a/b's connection "linear" is a linear connection; want a github connection`},
		{"repos: [{repo: a/b, connection: gh, branch: main}]", `unknown field "branch"`},
		{"docs-site: docs.example.com", "docs-site must be an http(s) base URL"},
		{"docs-site: https://docs.example.com/?q=1", "docs-site must be an http(s) base URL"},
		{"docs-site: 'https://docs.example.com/?'", "docs-site must be an http(s) base URL"},
		{"docs-site: 'https://docs.example.com/a b/'", "docs-site must be an http(s) base URL"},
		{"docs-site: 'https://docs.example.com:0/'", "docs-site must be an http(s) base URL"},
	} {
		files := maps.Clone(conns)
		files["projects/app/project.yml"] = "kind: project\nversion: 1\n" + tc.project + "\n"
		p := planOn(t, NewMemStore(), treeOf(t, files))
		if !slices.ContainsFunc(p.Refusals, func(r string) bool { return strings.Contains(r, tc.want) }) {
			t.Errorf("%s: refusals %v, want %q", tc.project, p.Refusals, tc.want)
		}
	}
}
