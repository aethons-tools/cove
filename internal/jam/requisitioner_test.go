package jam

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam/gitsource"
	"github.com/aethons-tools/cove/internal/kit"
)

// reqTreeFiles is a project with a Linear requisitioner block, its role and
// its connections (a webhook-cred on the tracker's).
func reqTreeFiles() map[string]string {
	return map[string]string{
		"connections/linear-don.yml": "kind: connection\nversion: 1\nservice: linear\ncred: linear-don-bot\nwebhook-cred: linear-don-hook\n",
		"connections/gh-don.yml":     "kind: connection\nversion: 1\nservice: github\ncred: gh-don-bot\n",
		"projects/donuts/project.yml": `kind: project
version: 1
requisitioner:
  role: jam-go
  max-concurrent: 3
  poll-interval: 90s
  connection: linear-don
  pull-requests: gh-don
  linear:
    team: DON
    class-label-prefix: "class:"
    states: {ready: Todo, in-progress: In Progress, in-review: In Review, done: Done, needs-input: Needs Input, blocked: Blocked}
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
	lin, _ := st.LookupName(ident.Connection, "linear-don")
	gh, _ := st.LookupName(ident.Connection, "gh-don")
	if r.Role != "jam-go" || r.MaxConcurrent != 3 || r.PollInterval != 90*time.Second || r.Connection != lin || r.PullRequests != gh {
		t.Errorf("stored = %+v", r)
	}
	if r.Linear == nil || r.Linear.Team != "DON" || r.Linear.States.Ready != "Todo" || r.GitHub != nil {
		t.Errorf("tracker = %+v / %+v", r.Linear, r.GitHub)
	}
	if c, _ := st.GetConnection(lin); c.WebhookCred != "linear-don-hook" {
		t.Errorf("webhook-cred = %q", c.WebhookCred)
	}

	exp, err := ExportConfigTree(st.ExportConfig(), st.ListConfigMarks(), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	got := string(exp.Files["projects/donuts/project.yml"])
	for _, want := range []string{"role: jam-go", "max-concurrent: 3", "poll-interval: 1m30s", "connection: linear-don", "pull-requests: gh-don", "team: DON", "ready: Todo"} {
		if !strings.Contains(got, want) {
			t.Errorf("export lacks %q:\n%s", want, got)
		}
	}
	if !strings.Contains(string(exp.Files["connections/linear-don.yml"]), "webhook-cred: linear-don-hook") {
		t.Errorf("connection export:\n%s", exp.Files["connections/linear-don.yml"])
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
	files["projects/donuts/project.yml"] = "kind: project\nversion: 1\n"
	applyPlan(t, st, planOn(t, st, treeOf(t, files)))
	if p, _ := st.GetProject("donuts"); p.Requisitioner != nil {
		t.Errorf("removed block still stored: %+v", p.Requisitioner)
	}
}

// A GitLab block applies and is stored, with or without a github or gitlab
// pull-requests connection.
func TestPlanRequisitionerGitLab(t *testing.T) {
	for _, prs := range []string{"", "  pull-requests: gh-acme\n", "  pull-requests: gl-acme\n", "  pull-requests: gl-prs\n"} {
		st := NewMemStore()
		files := map[string]string{
			"connections/gl-acme.yml": "kind: connection\nversion: 1\nservice: gitlab\ncred: gitlab-bot\n",
			"connections/gh-acme.yml": "kind: connection\nversion: 1\nservice: github\ncred: github-bot\n",
			"connections/gl-prs.yml":  "kind: connection\nversion: 1\nservice: gitlab\ncred: gitlab-prs\n",
			"projects/acme/project.yml": "kind: project\nversion: 1\nrequisitioner:\n  role: worker\n  max-concurrent: 5\n  connection: gl-acme\n" + prs +
				"  gitlab:\n    url: https://gl.example.com\n    project: acme/sub/board\n" +
				"    states: {ready: status::ready, in-progress: status::in-progress, in-review: status::in-review, needs-input: status::needs-input, blocked: status::blocked}\n",
			"projects/acme/roles/worker.yml": "kind: role\nversion: 1\n",
		}
		applyPlan(t, st, planOn(t, st, treeOf(t, files)))
		p, _ := st.GetProject("acme")
		r := p.Requisitioner
		if r == nil || r.GitLab == nil || r.GitLab.Project != "acme/sub/board" || r.TrackerKind() != "gitlab" || (r.PullRequests != "") != (prs != "") {
			t.Fatalf("pull-requests %q: stored = %+v", prs, r)
		}
	}
}

// Blocks whose GitLab trackers share a gitlab connection apply when they
// agree on its instance, however each spells gitlab.url; SetRequisitioner
// (the admin console's write) refuses one that disagrees.
func TestRequisitionerGitLabSharedConnection(t *testing.T) {
	const states = "    states: {ready: status::ready, in-progress: status::in-progress, in-review: status::in-review, needs-input: status::needs-input, blocked: status::blocked}\n"
	block := func(role, url, project string) string {
		return "kind: project\nversion: 1\nrequisitioner:\n  role: " + role + "\n  max-concurrent: 1\n  connection: gl-acme\n  gitlab:\n" + url + "    project: " + project + "\n" + states
	}
	files := map[string]string{
		"connections/gl-acme.yml":        "kind: connection\nversion: 1\nservice: gitlab\ncred: gitlab-bot\n",
		"projects/acme/project.yml":      block("worker", "", "acme/board"),
		"projects/acme/roles/worker.yml": "kind: role\nversion: 1\n",
		"projects/zoo/project.yml":       block("ic", "    url: https://GitLab.com/\n", "acme/zoo"),
		"projects/zoo/roles/ic.yml":      "kind: role\nversion: 1\n",
		"projects/elm/roles/ic.yml":      "kind: role\nversion: 1\n",
		"projects/elm/project.yml":       "kind: project\nversion: 1\n",
	}
	st := NewMemStore()
	applyPlan(t, st, planOn(t, st, treeOf(t, files)))
	if p, _ := st.GetProject("zoo"); p.Requisitioner == nil {
		t.Fatal("zoo's block not stored")
	}
	f := &RequisitionerFile{Role: "ic", MaxConcurrent: 1, Connection: "gl-acme", GitLab: &kit.GitLabTracker{URL: "https://gl.example.com", Project: "acme/elm",
		States: kit.StateMap{Ready: "r", InProgress: "p", InReview: "v", NeedsInput: "n", Blocked: "b"}}}
	err := SetRequisitioner(st, "elm", f, func(string) bool { return true }, nil)
	if err == nil || !strings.Contains(err.Error(), "requisitioner.gitlab.url https://gl.example.com: project acme's GitLab tracker uses connection gl-acme on https://gitlab.com") {
		t.Fatalf("SetRequisitioner = %v", err)
	}
	f.GitLab.URL = "https://gitlab.com"
	if err := SetRequisitioner(st, "elm", f, func(string) bool { return true }, nil); err != nil {
		t.Fatalf("SetRequisitioner agreeing = %v", err)
	}
}

// A GitHub block round-trips too (states are labels; done is unused).
func TestPlanRequisitionerGitHub(t *testing.T) {
	st := NewMemStore()
	files := map[string]string{
		"connections/gh-acme.yml": "kind: connection\nversion: 1\nservice: github\ncred: github-bot\n",
		"projects/acme/project.yml": `kind: project
version: 1
requisitioner:
  role: worker
  max-concurrent: 5
  connection: gh-acme
  github:
    repo: " acme/board "
    states: {ready: status:ready, in-progress: status:in-progress, in-review: status:in-review, needs-input: status:needs-input, blocked: status:blocked}
`,
		"projects/acme/roles/worker.yml": "kind: role\nversion: 1\n",
	}
	applyPlan(t, st, planOn(t, st, treeOf(t, files)))
	p, _ := st.GetProject("acme")
	if r := p.Requisitioner; r == nil || r.GitHub == nil || r.GitHub.Repo != "acme/board" || r.TrackerKind() != "github" || r.Poll() != DefaultRequisitionerPoll {
		t.Fatalf("stored = %+v", r)
	}
	if again := planOn(t, st, treeOf(t, files)); opOf(again, ConfigKindProject, "acme").Action != ConfigUnchanged {
		t.Errorf("re-plan: %+v", opOf(again, ConfigKindProject, "acme"))
	}
}

// Each rule refuses the block, naming the project's file and the field,
// and the apply writes nothing (the last good config stays).
func TestPlanRequisitionerRefusals(t *testing.T) {
	block := func(s string) string { return "kind: project\nversion: 1\nrequisitioner:\n" + s }
	const linear = "  linear: {team: DON}\n"
	const head = "  role: jam-go\n  max-concurrent: 3\n  connection: linear-don\n"
	const glStates = "{ready: status::ready, in-progress: status::in-progress, in-review: status::in-review, needs-input: status::needs-input, blocked: status::blocked}"
	const glConn = "kind: connection\nversion: 1\nservice: gitlab\ncred: gl-don-bot\nwebhook-cred: gl-don-hook\n"
	const gitlab = "  gitlab: {project: acme/sub/board, states: " + glStates + "}\n"
	for _, tc := range []struct {
		name  string
		edit  func(files map[string]string)
		creds []string // demanded; nil = all
		env   ConfigEnv
		want  string
	}{
		{name: "no role", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block("  max-concurrent: 3\n  connection: linear-don\n" + linear)
		}, want: "projects/donuts/project.yml: requisitioner.role is required"},
		{name: "role of another project", edit: func(f map[string]string) {
			f["projects/other/project.yml"] = "kind: project\nversion: 1\n"
			f["projects/other/roles/ops.yml"] = "kind: role\nversion: 1\n"
			f["projects/donuts/project.yml"] = block("  role: ops\n  max-concurrent: 3\n  connection: linear-don\n" + linear)
		}, want: "projects/donuts/project.yml: requisitioner.role: ops is not a role of project donuts"},
		{name: "max-concurrent", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block("  role: jam-go\n  connection: linear-don\n" + linear)
		}, want: "projects/donuts/project.yml: requisitioner.max-concurrent must be > 0"},
		{name: "poll-interval", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block(head + "  poll-interval: soon\n" + linear)
		}, want: "projects/donuts/project.yml: requisitioner.poll-interval"},
		{name: "a connection and no tracker", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block(head)
		}, want: "projects/donuts/project.yml: requisitioner.connection is a tracker's connection: set its linear, github or gitlab block, or remove it"},
		{name: "no tracker and no key prefix", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block("  role: jam-go\n  max-concurrent: 3\n")
		}, want: "projects/donuts/project.yml: requisitioner: set one of linear, github or gitlab; a block that names no tracker is a project's whose units are Jam's own, which needs work.key-prefix (work-cutover.md)"},
		{name: "gitlab-url with a tracker", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block(head + "  gitlab-url: https://gl.example.com\n" + linear)
		}, want: "projects/donuts/project.yml: requisitioner.gitlab-url is for a block that names no tracker; a GitLab tracker sets gitlab.url"},
		{name: "gitlab-url with a user", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = "kind: project\nversion: 1\nwork: {key-prefix: DON}\nrequisitioner:\n  role: jam-go\n  max-concurrent: 3\n  gitlab-url: https://tok@gl.example.com\n"
		}, want: "projects/donuts/project.yml: requisitioner.gitlab-url must not carry a user, password, query or fragment"},
		{name: "gitlab-url without a gitlab pull-requests connection", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = "kind: project\nversion: 1\nwork: {key-prefix: DON}\nrequisitioner:\n  role: jam-go\n  max-concurrent: 3\n  gitlab-url: https://gl.example.com\n"
		}, want: "projects/donuts/project.yml: requisitioner.gitlab-url: set it only with a gitlab pull-requests connection"},
		{name: "two trackers", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block(head + linear + "  github: {repo: a/b}\n")
		}, want: "projects/donuts/project.yml: requisitioner: set exactly one of linear, github or gitlab"},
		{name: "github repo", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block("  role: jam-go\n  max-concurrent: 3\n  connection: gh-don\n  github: {repo: nope}\n")
		}, want: "projects/donuts/project.yml: requisitioner.github.repo"},
		{name: "github states", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block("  role: jam-go\n  max-concurrent: 3\n  connection: gh-don\n  github: {repo: a/b}\n")
		}, want: "projects/donuts/project.yml: requisitioner.github.states.ready is required"},
		{name: "no connection", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block("  role: jam-go\n  max-concurrent: 3\n" + linear)
		}, want: "projects/donuts/project.yml: requisitioner.connection is required"},
		{name: "unknown connection", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block("  role: jam-go\n  max-concurrent: 3\n  connection: nope\n" + linear)
		}, want: "projects/donuts/project.yml: requisitioner.connection: connection nope is not in the repo or Jam"},
		{name: "connection kind", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block("  role: jam-go\n  max-concurrent: 3\n  connection: gh-don\n" + linear)
		}, want: "projects/donuts/project.yml: requisitioner.connection: gh-don is a github connection, want linear"},
		{name: "pull-requests kind", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block(head + "  pull-requests: linear-don\n" + linear)
		}, want: "projects/donuts/project.yml: requisitioner.pull-requests: linear-don is a linear connection, want github or gitlab"},
		{name: "connection cred in no store", creds: []string{"gh-don-bot", "linear-don-hook"},
			want: "connections/linear-don.yml: credential linear-don-bot: no secret store has it"},
		{name: "pull-requests cred in no store", creds: []string{"linear-don-bot", "linear-don-hook"},
			want: "connections/gh-don.yml: credential gh-don-bot: no secret store has it"},
		{name: "webhook-cred in no store", creds: []string{"linear-don-bot", "gh-don-bot"},
			want: "connections/linear-don.yml: credential linear-don-hook: no secret store has it"},
		{name: "one tracker, one project", edit: func(f map[string]string) {
			f["projects/zoo/project.yml"] = block("  role: ic\n  max-concurrent: 1\n  connection: linear-don\n  linear: {team: don}\n")
			f["projects/zoo/roles/ic.yml"] = "kind: role\nversion: 1\n"
		}, want: "projects/zoo/project.yml: requisitioner.linear.team don is also project donuts's tracker; one tracker, one project"},
		{name: "secrets", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block(head + "  linear: {team: DON, secrets: {X: {description: y}}}\n")
		}, want: "projects/donuts/project.yml: requisitioner.linear.secrets is not read"},
		{name: "tracker poll-interval", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block(head + "  linear: {team: DON, poll-interval: 1m}\n")
		}, want: "projects/donuts/project.yml: requisitioner.linear.poll-interval is not read; set requisitioner.poll-interval"},
		{name: "gitlab url disagrees", edit: func(f map[string]string) {
			f["connections/gl-don.yml"] = glConn
			f["projects/donuts/project.yml"] = block("  role: jam-go\n  max-concurrent: 3\n  connection: gl-don\n" + gitlab)
			f["projects/zoo/project.yml"] = block("  role: ic\n  max-concurrent: 1\n  connection: gl-don\n  gitlab: {url: \"https://gl.example.com\", project: acme/zoo, states: " + glStates + "}\n")
			f["projects/zoo/roles/ic.yml"] = "kind: role\nversion: 1\n"
		}, want: "projects/zoo/project.yml: requisitioner.gitlab.url https://gl.example.com: project donuts's GitLab tracker uses connection gl-don on https://gitlab.com; blocks sharing a gitlab connection must agree on gitlab.url"},
		{name: "linear and gitlab", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block(head + linear + gitlab)
		}, want: "projects/donuts/project.yml: requisitioner: set exactly one of linear, github or gitlab"},
		{name: "github and gitlab", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block(head + "  github: {repo: a/b}\n" + gitlab)
		}, want: "projects/donuts/project.yml: requisitioner: set exactly one of linear, github or gitlab"},
		{name: "gitlab project one segment", edit: func(f map[string]string) {
			f["connections/gl-don.yml"] = glConn
			f["projects/donuts/project.yml"] = block("  role: jam-go\n  max-concurrent: 3\n  connection: gl-don\n  gitlab: {project: board, states: " + glStates + "}\n")
		}, want: "projects/donuts/project.yml: requisitioner.gitlab.project: gitlab project must be a full path"},
		{name: "gitlab project dot-dot", edit: func(f map[string]string) {
			f["connections/gl-don.yml"] = glConn
			f["projects/donuts/project.yml"] = block("  role: jam-go\n  max-concurrent: 3\n  connection: gl-don\n  gitlab: {project: acme/../board, states: " + glStates + "}\n")
		}, want: "projects/donuts/project.yml: requisitioner.gitlab.project: gitlab project must be a full path"},
		{name: "gitlab url", edit: func(f map[string]string) {
			f["connections/gl-don.yml"] = glConn
			f["projects/donuts/project.yml"] = block("  role: jam-go\n  max-concurrent: 3\n  connection: gl-don\n  gitlab: {url: \"ssh://gitlab.com\", project: acme/board, states: " + glStates + "}\n")
		}, want: "projects/donuts/project.yml: requisitioner.gitlab.url must be an http or https URL"},
		{name: "gitlab empty label", edit: func(f map[string]string) {
			f["connections/gl-don.yml"] = glConn
			f["projects/donuts/project.yml"] = block("  role: jam-go\n  max-concurrent: 3\n  connection: gl-don\n  gitlab: {project: acme/board}\n")
		}, want: "projects/donuts/project.yml: requisitioner.gitlab.states.ready is required"},
		{name: "gitlab connection kind", edit: func(f map[string]string) {
			f["projects/donuts/project.yml"] = block("  role: jam-go\n  max-concurrent: 3\n  connection: gh-don\n" + gitlab)
		}, want: "projects/donuts/project.yml: requisitioner.connection: gh-don is a github connection, want gitlab"},
		{name: "gitlab one tracker, one project", edit: func(f map[string]string) {
			f["connections/gl-don.yml"] = glConn
			f["projects/donuts/project.yml"] = block("  role: jam-go\n  max-concurrent: 3\n  connection: gl-don\n" + gitlab)
			f["projects/zoo/project.yml"] = block("  role: ic\n  max-concurrent: 1\n  connection: gl-don\n  gitlab: {url: \"https://GitLab.com/\", project: Acme/Sub/Board, states: " + glStates + "}\n")
			f["projects/zoo/roles/ic.yml"] = "kind: role\nversion: 1\n"
		}, want: "projects/zoo/project.yml: requisitioner.gitlab.project gitlab.com/Acme/Sub/Board is also project donuts's tracker; one tracker, one project"},
		{name: "gitlab webhook-cred in no store", creds: []string{"linear-don-bot", "linear-don-hook", "gh-don-bot", "gl-don-bot"}, edit: func(f map[string]string) {
			f["connections/gl-don.yml"] = glConn
		}, want: "connections/gl-don.yml: credential gl-don-hook: no secret store has it"},
		{name: "gitlab cred in no store", creds: []string{"linear-don-bot", "linear-don-hook", "gh-don-bot", "gl-don-hook"}, edit: func(f map[string]string) {
			f["connections/gl-don.yml"] = glConn
			f["projects/donuts/project.yml"] = block("  role: jam-go\n  max-concurrent: 3\n  connection: gl-don\n" + gitlab)
		}, want: "connections/gl-don.yml: credential gl-don-bot: no secret store has it"},
		{name: "same team, padded", edit: func(f map[string]string) {
			f["projects/zoo/project.yml"] = block("  role: ic\n  max-concurrent: 1\n  connection: linear-don\n  linear: {team: \" DON \"}\n")
			f["projects/zoo/roles/ic.yml"] = "kind: role\nversion: 1\n"
		}, want: "projects/zoo/project.yml: requisitioner.linear.team DON is also project donuts's tracker; one tracker, one project"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := NewMemStore()
			files := reqTreeFiles()
			if tc.edit != nil {
				tc.edit(files)
			}
			env := tc.env
			env.CredExists = func(string) bool { return true }
			if tc.creds != nil {
				env.CredExists = func(n string) bool { return slices.Contains(tc.creds, n) }
			}
			p := planWith(t, st, treeOf(t, files), env)
			if !slices.ContainsFunc(p.Refusals, func(r string) bool { return strings.HasPrefix(r, tc.want) }) {
				t.Fatalf("missing %q in %v", tc.want, p.Refusals)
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
	p := planWith(t, st, treeOf(t, files), ConfigEnv{CredExists: func(n string) bool { return n != "linear-don-bot" }})
	if want := "projects/donuts/project.yml: requisitioner.connection: linear-don's cred: credential linear-don-bot: no secret store has it"; !slices.Contains(p.Refusals, want) {
		t.Errorf("missing %q in %v", want, p.Refusals)
	}
}

func TestProjectRequisitionerTrackerRef(t *testing.T) {
	st := NewMemStore()
	applyPlan(t, st, planOn(t, st, treeOf(t, reqTreeFiles())))
	p, _ := st.GetProject("donuts")
	if got := p.Requisitioner.TrackerRef(); got != "linear:DON" {
		t.Errorf("TrackerRef = %q", got)
	}
	if p.Requisitioner.Poll() != 90*time.Second {
		t.Errorf("Poll = %s", p.Requisitioner.Poll())
	}
}

func TestTrackerRef(t *testing.T) {
	for _, c := range []struct {
		r    ProjectRequisitioner
		kind string
		ref  string
	}{
		{ProjectRequisitioner{Linear: &kit.LinearTracker{Team: "don"}}, "linear", "linear:DON"},
		{ProjectRequisitioner{GitHub: &kit.GitHubTracker{Repo: "Acme/Board"}}, "github", "github:acme/board"},
		{ProjectRequisitioner{GitLab: &kit.GitLabTracker{Project: "Acme/Sub/Board"}}, "gitlab", "gitlab:gitlab.com/acme/sub/board"},
		{ProjectRequisitioner{GitLab: &kit.GitLabTracker{URL: "https://GL.example.com:8443/", Project: "acme/board"}}, "gitlab", "gitlab:gl.example.com:8443/acme/board"},
		{ProjectRequisitioner{GitLab: &kit.GitLabTracker{URL: "https://gitlab.com:443", Project: "acme/board"}}, "gitlab", "gitlab:gitlab.com/acme/board"},
	} {
		if got := c.r.TrackerKind(); got != c.kind {
			t.Errorf("TrackerKind(%+v) = %q; want %q", c.r, got, c.kind)
		}
		if got := c.r.TrackerRef(); got != c.ref {
			t.Errorf("TrackerRef(%+v) = %q; want %q", c.r, got, c.ref)
		}
	}
	// One GitLab project on two instances is two trackers.
	a := ProjectRequisitioner{GitLab: &kit.GitLabTracker{Project: "acme/board"}}
	b := ProjectRequisitioner{GitLab: &kit.GitLabTracker{URL: "https://gitlab.example.com", Project: "acme/board"}}
	if a.TrackerRef() == b.TrackerRef() {
		t.Errorf("TrackerRef on two instances = %q for both", a.TrackerRef())
	}
}
