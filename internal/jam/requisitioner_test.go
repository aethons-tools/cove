package jam

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam/gitsource"
	"github.com/aethons-tools/cove/internal/secretstore"
)

// reqTreeFiles is a project with a requisitioner block, its role and its
// pull-requests connection (with a webhook-cred), and a linear connection.
func reqTreeFiles() map[string]string {
	return map[string]string{
		"connections/linear-don.yml": "kind: connection\nversion: 1\nservice: linear\ncred: linear-don-bot\n",
		"connections/gh-don.yml":     "kind: connection\nversion: 1\nservice: github\ncred: gh-don-bot\nwebhook-cred: gh-don-hook\n",
		"projects/donuts/project.yml": `kind: project
version: 1
work:
  key-prefix: DON
requisitioner:
  role: jam-go
  max-concurrent: 3
  poll-interval: 90s
  pull-requests: gh-don
`,
		"projects/donuts/roles/jam-go.yml": "kind: role\nversion: 1\n",
	}
}

func planWith(t *testing.T, st *MemStore, tr *ConfigTree, env ConfigEnv) ConfigPlan {
	t.Helper()
	return PlanConfig(ConfigPlanInput{
		Tree: tr, Snapshot: st.ExportConfig(), Instances: st.ListInstances(), Marks: st.ListConfigMarks(),
		Env: env, Source: gitsource.Source{Repo: ConfigDirRepo}, Commit: ConfigDirCommit, Now: planNow,
	})
}

// A valid block applies, is stored with its connections by id, exports as
// written (canonical), and re-plans unchanged.
func TestPlanRequisitionerRoundTrips(t *testing.T) {
	st := NewMemStore()
	files := reqTreeFiles()
	applyPlan(t, st, planOn(t, st, treeOf(t, files)))
	p, ok := st.GetProject("donuts")
	if !ok || p.Requisitioner == nil {
		t.Fatalf("project = %+v", p)
	}
	r := *p.Requisitioner
	gh, _ := st.LookupName(ident.Connection, "gh-don")
	if r.Role != "jam-go" || r.MaxConcurrent != 3 || r.PollInterval != 90*time.Second || r.PullRequests != gh || r.Connection != "" || r.NamesTracker() {
		t.Errorf("stored = %+v", r)
	}
	if c, _ := st.GetConnection(gh); c.WebhookCred != "gh-don-hook" {
		t.Errorf("webhook-cred = %q", c.WebhookCred)
	}

	exp, err := ExportConfigTree(st.ExportConfig(), st.ListConfigMarks(), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	got := string(exp.Files["projects/donuts/project.yml"])
	for _, want := range []string{"role: jam-go", "max-concurrent: 3", "poll-interval: 1m30s", "pull-requests: gh-don"} {
		if !strings.Contains(got, want) {
			t.Errorf("export lacks %q:\n%s", want, got)
		}
	}
	if !strings.Contains(string(exp.Files["connections/gh-don.yml"]), "webhook-cred: gh-don-hook") {
		t.Errorf("connection export:\n%s", exp.Files["connections/gh-don.yml"])
	}

	again := planOn(t, st, exportTree(t, exp))
	if len(again.Refusals) > 0 {
		t.Fatal(again.Refusals)
	}
	for _, op := range again.Ops {
		if op.Action != ConfigUnchanged {
			t.Errorf("re-plan of the export: %s %s %s", op.Action, op.Kind, op.Name)
		}
	}
	if again := planOn(t, st, treeOf(t, files)); opOf(again, ConfigKindProject, "donuts").Action != ConfigUnchanged {
		t.Errorf("re-plan of the repo: %+v", opOf(again, ConfigKindProject, "donuts"))
	}

	// Dropping the block clears it.
	files["projects/donuts/project.yml"] = "kind: project\nversion: 1\nwork: {key-prefix: DON}\n"
	applyPlan(t, st, planOn(t, st, treeOf(t, files)))
	if p, _ := st.GetProject("donuts"); p.Requisitioner != nil {
		t.Errorf("removed block still stored: %+v", p.Requisitioner)
	}
}

// Blocks that read pull requests on one gitlab connection apply when they
// agree on its gitlab-url; SetRequisitioner (the admin console's write)
// refuses one that disagrees.
func TestRequisitionerGitLabSharedConnection(t *testing.T) {
	block := func(prefix, role, url string) string {
		return "kind: project\nversion: 1\nwork: {key-prefix: " + prefix + "}\nrequisitioner:\n  role: " + role + "\n  max-concurrent: 1\n  pull-requests: gl-acme\n" + url
	}
	files := map[string]string{
		"connections/gl-acme.yml":        "kind: connection\nversion: 1\nservice: gitlab\ncred: gitlab-bot\n",
		"projects/acme/project.yml":      block("ACM", "worker", ""),
		"projects/acme/roles/worker.yml": "kind: role\nversion: 1\n",
		"projects/zoo/project.yml":       block("ZOO", "ic", "  gitlab-url: https://GitLab.com/\n"),
		"projects/zoo/roles/ic.yml":      "kind: role\nversion: 1\n",
		"projects/elm/roles/ic.yml":      "kind: role\nversion: 1\n",
		"projects/elm/project.yml":       "kind: project\nversion: 1\nwork: {key-prefix: ELM}\n",
	}
	st := NewMemStore()
	applyPlan(t, st, planOn(t, st, treeOf(t, files)))
	if p, _ := st.GetProject("zoo"); p.Requisitioner == nil {
		t.Fatal("zoo's block not stored")
	}
	f := &RequisitionerFile{Role: "ic", MaxConcurrent: 1, PullRequests: "gl-acme", GitLabURL: "https://gl.example.com"}
	err := SetRequisitioner(st, "elm", f, func(string) (bool, error) { return true, nil }, nil)
	if err == nil || !strings.Contains(err.Error(), "requisitioner.gitlab-url https://gl.example.com:") {
		t.Fatalf("SetRequisitioner = %v", err)
	}
	f.GitLabURL = "https://gitlab.com"
	if err := SetRequisitioner(st, "elm", f, func(string) (bool, error) { return true, nil }, nil); err != nil {
		t.Fatalf("SetRequisitioner agreeing = %v", err)
	}
}

// Each rule refuses the block, naming the project's file and the field,
// and the apply writes nothing (the last good config stays).
func TestPlanRequisitionerRefusals(t *testing.T) {
	block := func(s string) string {
		return "kind: project\nversion: 1\nwork: {key-prefix: DON}\nrequisitioner:\n" + s
	}
	const head = "  role: jam-go\n  max-concurrent: 3\n"
	const removeTracker = ": Jam holds the units; remove the tracker (work-cutover.md)"
	for _, tc := range []struct {
		name  string
		edit  func(files map[string]string)
		creds []string // demanded; nil = all
		want  string
	}{
		{name: "no role", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block("  max-concurrent: 3\n")
		}, want: "projects/donuts/project.yml: requisitioner.role is required"},
		{name: "role of another project", edit: func(f map[string]string) {
			f["projects/other/project.yml"] = "kind: project\nversion: 1\n"
			f["projects/other/roles/ops.yml"] = "kind: role\nversion: 1\n"
			f["projects/donuts/project.yml"] = block("  role: ops\n  max-concurrent: 3\n")
		}, want: "projects/donuts/project.yml: requisitioner.role: ops is not a role of project donuts"},
		{name: "max-concurrent", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block("  role: jam-go\n")
		}, want: "projects/donuts/project.yml: requisitioner.max-concurrent must be > 0"},
		{name: "poll-interval", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block(head + "  poll-interval: soon\n")
		}, want: "projects/donuts/project.yml: requisitioner.poll-interval"},
		{name: "no key prefix", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = "kind: project\nversion: 1\nrequisitioner:\n" + head
		}, want: "projects/donuts/project.yml: requisitioner: a project with a requisitioner block needs work.key-prefix"},
		{name: "a linear tracker", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block(head + "  connection: linear-don\n  linear: {team: DON}\n")
		}, want: "projects/donuts/project.yml: requisitioner.linear" + removeTracker},
		{name: "a github tracker", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block(head + "  connection: gh-don\n  github: {repo: acme/donuts}\n")
		}, want: "projects/donuts/project.yml: requisitioner.github" + removeTracker},
		{name: "a gitlab tracker", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block(head + "  gitlab: {project: acme/donuts}\n")
		}, want: "projects/donuts/project.yml: requisitioner.gitlab" + removeTracker},
		{name: "a tracker connection", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block(head + "  connection: linear-don\n")
		}, want: "projects/donuts/project.yml: requisitioner.connection" + removeTracker},
		{name: "a linear tracker with secrets", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block(head + "  linear: {team: DON, secrets: {api-key: linear-don-bot}}\n")
		}, want: "projects/donuts/project.yml: requisitioner.linear" + removeTracker},
		{name: "a github tracker with secrets", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block(head + "  github: {repo: acme/donuts, secrets: {token: gh-don-bot}}\n")
		}, want: "projects/donuts/project.yml: requisitioner.github" + removeTracker},
		{name: "a gitlab tracker with secrets", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block(head + "  gitlab: {project: acme/donuts, secrets: {token: gl-don-bot}}\n")
		}, want: "projects/donuts/project.yml: requisitioner.gitlab" + removeTracker},
		{name: "a tracker with no key prefix", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = "kind: project\nversion: 1\nrequisitioner:\n" + head + "  linear: {team: DON}\n"
		}, want: "projects/donuts/project.yml: requisitioner.linear" + removeTracker},
		{name: "gitlab-url with a user", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block(head + "  gitlab-url: https://tok@gl.example.com\n")
		}, want: "projects/donuts/project.yml: requisitioner.gitlab-url must not carry a user, password, query or fragment"},
		{name: "gitlab-url without a gitlab pull-requests connection", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block(head + "  gitlab-url: https://gl.example.com\n")
		}, want: "projects/donuts/project.yml: requisitioner.gitlab-url: set it only with a gitlab pull-requests connection"},
		{name: "unknown pull-requests", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block(head + "  pull-requests: nope\n")
		}, want: "projects/donuts/project.yml: requisitioner.pull-requests: connection nope is not in the repo or Jam"},
		{name: "pull-requests kind", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block(head + "  pull-requests: linear-don\n")
		}, want: "projects/donuts/project.yml: requisitioner.pull-requests: linear-don is a linear connection, want github or gitlab"},
		{name: "pull-requests cred in no store", creds: []string{"linear-don-bot", "gh-don-hook"},
			want: "connections/gh-don.yml: credential gh-don-bot: no secret store has it"},
		{name: "webhook-cred in no store", creds: []string{"linear-don-bot", "gh-don-bot"},
			want: "connections/gh-don.yml: credential gh-don-hook: no secret store has it"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := NewMemStore()
			files := reqTreeFiles()
			if tc.edit != nil {
				tc.edit(files)
			}
			env := ConfigEnv{CredExists: func(string) bool { return true }}
			if tc.creds != nil {
				env.CredExists = func(n string) bool { return slices.Contains(tc.creds, n) }
			}
			p := planWith(t, st, treeOf(t, files), env)
			if !slices.ContainsFunc(p.Refusals, func(r string) bool { return strings.HasPrefix(r, tc.want) }) {
				t.Fatalf("missing %q in %v", tc.want, p.Refusals)
			}
			if slices.ContainsFunc(p.Refusals, func(r string) bool { return strings.Contains(r, "unknown field") }) {
				t.Fatalf("unknown-field refusal in %v", p.Refusals)
			}
		})
	}
}

// A role or connection the block needs can't be removed from under it, even
// when its project file is unchanged.
func TestPlanRequisitionerNeedsStayPut(t *testing.T) {
	st := NewMemStore()
	files := reqTreeFiles()
	applyPlan(t, st, planOn(t, st, treeOf(t, files)))

	noRole := maps.Clone(files)
	delete(noRole, "projects/donuts/roles/jam-go.yml")
	p := planOn(t, st, treeOf(t, noRole))
	if want := "projects/donuts/project.yml: requisitioner.role: jam-go is not a role of project donuts"; !slices.Contains(p.Refusals, want) {
		t.Errorf("missing %q in %v", want, p.Refusals)
	}

	noConn := maps.Clone(files)
	delete(noConn, "connections/gh-don.yml")
	p = planOn(t, st, treeOf(t, noConn))
	if !slices.ContainsFunc(p.Refusals, func(r string) bool {
		return strings.HasPrefix(r, "cannot delete connection gh-don:") && strings.Contains(r, `project "donuts"'s requisitioner connection`)
	}) {
		t.Errorf("connection delete not refused: %v", p.Refusals)
	}
}

// An unchanged block whose connection's credential has left every secret
// store is refused, naming the credential.
func TestPlanRequisitionerCredLeftTheStores(t *testing.T) {
	st := NewMemStore()
	files := reqTreeFiles()
	applyPlan(t, st, planOn(t, st, treeOf(t, files)))
	p := planWith(t, st, treeOf(t, files), ConfigEnv{CredExists: func(n string) bool { return n != "gh-don-bot" }})
	if want := "projects/donuts/project.yml: requisitioner.pull-requests: gh-don's cred: credential gh-don-bot: no secret store has it"; !slices.Contains(p.Refusals, want) {
		t.Errorf("missing %q in %v", want, p.Refusals)
	}
}

// A block whose connection's credential a store failed to answer for is
// refused naming that store, not saying no store has it, and without the
// store's error text.
func TestPlanRequisitionerCredStoreFailed(t *testing.T) {
	st := NewMemStore()
	files := reqTreeFiles()
	applyPlan(t, st, planOn(t, st, treeOf(t, files)))
	env := ConfigEnv{CredLookup: func(_ context.Context, n string) (bool, error) {
		if n == "gh-don-hook" {
			return false, &secretstore.StoreError{Store: "managed", Credential: n, Err: errors.New("503 UNAVAILABLE: hunter2")}
		}
		return true, nil
	}}
	p := planWith(t, st, treeOf(t, files), env)
	want := "projects/donuts/project.yml: requisitioner.pull-requests: gh-don's webhook-cred: credential gh-don-hook: secret store managed failed to answer (see the serve log)"
	if !slices.Contains(p.Refusals, want) {
		t.Errorf("missing %q in %v", want, p.Refusals)
	}
	for _, r := range p.Refusals {
		if strings.Contains(r, "hunter2") || strings.Contains(r, "UNAVAILABLE") || strings.Contains(r, "no secret store has it") {
			t.Errorf("refusal %q quotes the store's error or says no store has it", r)
		}
	}
}

// The admin console's Dispatch write refuses a block whose connection's
// credential a store failed to answer for as the plan does: naming that
// store, not saying no store has it, and without the store's error text.
func TestSetRequisitionerCredStoreFailed(t *testing.T) {
	st := NewMemStore()
	applyPlan(t, st, planOn(t, st, treeOf(t, reqTreeFiles())))
	f := &RequisitionerFile{Role: "jam-go", MaxConcurrent: 2, PullRequests: "gh-don"}
	asked := map[string]int{}
	lookup := func(n string) (bool, error) {
		asked[n]++
		if n == "gh-don-hook" {
			return false, &secretstore.StoreError{Store: "managed", Credential: n, Err: errors.New("503 UNAVAILABLE: hunter2")}
		}
		return true, nil
	}
	err := SetRequisitioner(st, "donuts", f, lookup, nil)
	want := "requisitioner.pull-requests: gh-don's webhook-cred: credential gh-don-hook: secret store managed failed to answer (see the serve log)"
	if err == nil || err.Error() != want {
		t.Fatalf("SetRequisitioner = %v\nwant %s", err, want)
	}
	for n, c := range asked {
		if c != 1 {
			t.Errorf("%s looked up %d times, want once", n, c)
		}
	}
	if p, _ := st.GetProject("donuts"); p.Requisitioner.MaxConcurrent != 3 {
		t.Errorf("refused write stored %+v", p.Requisitioner)
	}
	// A store that answers no: no store has it.
	err = SetRequisitioner(st, "donuts", f, func(n string) (bool, error) { return n != "gh-don-hook", nil }, nil)
	if want := "requisitioner.pull-requests: gh-don's webhook-cred: credential gh-don-hook: no secret store has it"; err == nil || err.Error() != want {
		t.Errorf("SetRequisitioner = %v\nwant %s", err, want)
	}
}

func TestTrackerRef(t *testing.T) {
	for _, c := range []struct {
		r    ProjectRequisitioner
		kind string
		ref  string
	}{
		{ProjectRequisitioner{Linear: &LinearBlock{Team: "don"}}, "linear", "linear:DON"},
		{ProjectRequisitioner{GitHub: &GitHubBlock{Repo: "Acme/Board"}}, "github", "github:acme/board"},
		{ProjectRequisitioner{GitLab: &GitLabBlock{Project: "Acme/Sub/Board"}}, "gitlab", "gitlab:gitlab.com/acme/sub/board"},
		{ProjectRequisitioner{GitLab: &GitLabBlock{URL: "https://GL.example.com:8443/", Project: "acme/board"}}, "gitlab", "gitlab:gl.example.com:8443/acme/board"},
		{ProjectRequisitioner{GitLab: &GitLabBlock{URL: "https://gitlab.com:443", Project: "acme/board"}}, "gitlab", "gitlab:gitlab.com/acme/board"},
	} {
		if got := c.r.TrackerKind(); got != c.kind {
			t.Errorf("TrackerKind(%+v) = %q; want %q", c.r, got, c.kind)
		}
		if got := c.r.TrackerRef(); got != c.ref {
			t.Errorf("TrackerRef(%+v) = %q; want %q", c.r, got, c.ref)
		}
	}
	// One GitLab project on two instances is two trackers.
	a := ProjectRequisitioner{GitLab: &GitLabBlock{Project: "acme/board"}}
	b := ProjectRequisitioner{GitLab: &GitLabBlock{URL: "https://gitlab.example.com", Project: "acme/board"}}
	if a.TrackerRef() == b.TrackerRef() {
		t.Errorf("TrackerRef on two instances = %q for both", a.TrackerRef())
	}
}

func TestCheckNoTrackers(t *testing.T) {
	st := NewMemStore()
	for _, n := range []string{"acme", "beta", "zulu"} {
		must(t, st.CreateProject(n))
	}
	must(t, st.SetProjectRequisitioner("acme", &ProjectRequisitioner{Role: "impl", MaxConcurrent: 1, PullRequests: "con_gh"}))
	if err := CheckNoTrackers(st); err != nil {
		t.Fatalf("CheckNoTrackers with no tracker = %v; want nil", err)
	}
	for _, c := range []struct {
		r    ProjectRequisitioner
		want string
	}{
		{ProjectRequisitioner{Connection: "con_lin", Linear: &LinearBlock{Team: "ACM"}}, "project zulu still uses linear team ACM: cut it over first (work-cutover.md)"},
		{ProjectRequisitioner{Connection: "con_gh", GitHub: &GitHubBlock{Repo: "acme/app"}}, "project zulu still uses github repo acme/app: cut it over first (work-cutover.md)"},
		{ProjectRequisitioner{Connection: "con_gl", GitLab: &GitLabBlock{URL: "https://gl.example.com", Project: "acme/app"}}, "project zulu still uses gitlab project gl.example.com/acme/app: cut it over first (work-cutover.md)"},
	} {
		c.r.Role, c.r.MaxConcurrent = "impl", 1
		must(t, st.SetProjectRequisitioner("zulu", &c.r))
		if err := CheckNoTrackers(st); err == nil || err.Error() != c.want {
			t.Errorf("CheckNoTrackers = %v; want %q", err, c.want)
		}
	}
	// The first project by name is named.
	must(t, st.SetProjectRequisitioner("beta", &ProjectRequisitioner{Role: "impl", MaxConcurrent: 1, Connection: "con_lin", Linear: &LinearBlock{Team: "BET"}}))
	if err := CheckNoTrackers(st); err == nil || !strings.HasPrefix(err.Error(), "project beta still uses linear team BET") {
		t.Errorf("CheckNoTrackers = %v; want project beta named", err)
	}
}
