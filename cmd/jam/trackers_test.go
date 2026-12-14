package main

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/kit"
)

// fakeProjects is a roleReader over fixed projects and roles.
type fakeProjects struct {
	projects map[string]jam.Project
	roles    map[string]jam.Role // "<project>/<role>"
}

func (f fakeProjects) GetProject(ref string) (jam.Project, bool) {
	p, ok := f.projects[ref]
	return p, ok
}

func (f fakeProjects) GetRole(project, name string) (jam.Role, bool) {
	r, ok := f.roles[project+"/"+name]
	return r, ok
}

func TestRuntimeDispatchParsed(t *testing.T) {
	cfg, err := parseServeConfig([]byte("runtime:\n  dispatch:\n    max-concurrent: 8\n    backstop-interval: 15m\n    resync-interval: 2h\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.validateDispatch(); err != nil {
		t.Fatal(err)
	}
	if n, b := cfg.dispatch(); n != 8 || b != 15*time.Minute || cfg.resyncInterval() != 2*time.Hour {
		t.Errorf("dispatch = %d, %s, resync %s", n, b, cfg.resyncInterval())
	}
	if u := unknownServeKeys([]byte("runtime:\n  dispatch: {}\n")); len(u) != 0 {
		t.Errorf("unknown keys: %v", u)
	}

	// Unset: no Jam-wide cap, the 10m backstop.
	for _, y := range []string{"", "runtime:\n  dispatch: {}\n"} {
		cfg, err := parseServeConfig([]byte(y))
		if err != nil {
			t.Fatal(err)
		}
		if err := cfg.validateDispatch(); err != nil {
			t.Fatal(err)
		}
		if n, b := cfg.dispatch(); n != 0 || b != 10*time.Minute || cfg.resyncInterval() != 0 {
			t.Errorf("%q: dispatch = %d, %s, resync %s", y, n, b, cfg.resyncInterval())
		}
	}
}

func TestRuntimeDispatchRefused(t *testing.T) {
	for y, want := range map[string]string{
		"runtime:\n  dispatch: {max-concurrent: 0}\n":          "runtime.dispatch.max-concurrent must be > 0",
		"runtime:\n  dispatch: {max-concurrent: -1}\n":         "runtime.dispatch.max-concurrent must be > 0",
		"runtime:\n  dispatch: {backstop-interval: soon}\n":    "runtime.dispatch.backstop-interval",
		"runtime:\n  dispatch: {backstop-interval: \"-1m\"}\n": "runtime.dispatch.backstop-interval",
		"runtime:\n  dispatch: {resync-interval: never}\n":     "runtime.dispatch.resync-interval",
		"runtime:\n  dispatch: {resync-interval: 0s}\n":        "runtime.dispatch.resync-interval",
	} {
		cfg, err := parseServeConfig([]byte(y))
		if err != nil {
			t.Fatal(err)
		}
		if err := cfg.validateDispatch(); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%q: err = %v, want %q", y, err, want)
		}
	}
}

// The deprecated block is read as its project's requisitioner block: the
// same fields, less the project and the wake and escalation fallbacks.
func TestLegacyRequisitionerMapsToItsProjectsBlock(t *testing.T) {
	cfg, err := parseServeConfig([]byte(`
runtime:
  requisitioner:
    role: jam-go
    project: donuts
    max-concurrent: 3
    poll-interval: 45s
    connection: gh-don
    pull-requests: gh-prs
    wake-poll-interval: 1m
    escalation-poll-interval: 2m
    github:
      repo: " acme/board "
      states: {ready: r, in-progress: p, in-review: v, needs-input: n, blocked: b}
`))
	if err != nil {
		t.Fatal(err)
	}
	got := legacyRequisitioner(cfg.Runtime.Requisitioner, "con_tracker", "con_prs")
	want := jam.ProjectRequisitioner{
		Role: "jam-go", MaxConcurrent: 3, PollInterval: 45 * time.Second,
		Connection: "con_tracker", PullRequests: "con_prs",
		GitHub: &kit.GitHubTracker{Repo: "acme/board", States: kit.StateMap{Ready: "r", InProgress: "p", InReview: "v", NeedsInput: "n", Blocked: "b"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	if got.GitHub == cfg.Runtime.Requisitioner.GitHub {
		t.Error("the tracker block is shared, not copied")
	}

	// A GitHub block's own poll-interval is the fallback, as before; a
	// Linear block's stays unread.
	dc := &requisitionerConfig{Role: "r", MaxConcurrent: 1, GitHub: &kit.GitHubTracker{Repo: "a/b", PollInterval: "1m"}}
	if r := legacyRequisitioner(dc, "c", ""); r.PollInterval != time.Minute {
		t.Errorf("github poll = %s", r.PollInterval)
	}
	dc = &requisitionerConfig{Role: "r", MaxConcurrent: 1, Linear: &kit.LinearTracker{Team: "T", PollInterval: "1m"}}
	if r := legacyRequisitioner(dc, "c", ""); r.PollInterval != 0 || r.Poll() != jam.DefaultRequisitionerPoll || r.Linear.Team != "T" {
		t.Errorf("linear = %+v", r)
	}
}

// Serve refuses the deprecated block when its project's project.yml sets a
// requisitioner block too (the project defaults to default).
func TestLegacyRequisitionerRefusedBesideAProjectBlock(t *testing.T) {
	block := &jam.ProjectRequisitioner{Role: "jam-go", MaxConcurrent: 1}
	st := fakeProjects{projects: map[string]jam.Project{
		"donuts":           {Name: "donuts", Requisitioner: block},
		"plain":            {Name: "plain"},
		jam.DefaultProject: {Name: jam.DefaultProject, Requisitioner: block},
	}}
	if err := checkLegacyRequisitioner(st, nil); err != nil {
		t.Errorf("no legacy block: %v", err)
	}
	for project, want := range map[string]string{
		"donuts": `runtime.requisitioner: project "donuts" sets its own requisitioner; remove one`,
		"":       `runtime.requisitioner: project "default" sets its own requisitioner; remove one`,
		"plain":  "",
		"absent": "",
	} {
		err := checkLegacyRequisitioner(st, &requisitionerConfig{Project: project})
		if got := ""; err != nil {
			got = err.Error()
			if got != want {
				t.Errorf("project %q: %q, want %q", project, got, want)
			}
		} else if want != "" {
			t.Errorf("project %q: no error, want %q", project, want)
		}
	}
	if w := legacyRequisitionerWarning(&requisitionerConfig{}); !strings.Contains(w, `project "default"'s requisitioner block`) || !strings.Contains(w, "projects/default/project.yml") {
		t.Errorf("warning = %q", w)
	}
}

func TestTrackerLookup(t *testing.T) {
	roles := fakeProjects{roles: map[string]jam.Role{"pid_b/worker": {Allocation: jam.RoleAllocation{MaxEphemeral: 7}}}}
	l := newTrackerLookup(roles, 10*time.Minute)
	if _, ok := l.forProject("pid_a"); ok {
		t.Fatal("empty lookup found a tracker")
	}
	conn := jam.Connection{ID: ident.ID("con_1"), Kind: "linear", Name: "lin"}
	hooked := conn
	hooked.WebhookCred = "hook"
	a := projectTracker{project: "pid_a", conn: conn, config: jam.ProjectRequisitioner{Role: "ic", MaxConcurrent: 3, Connection: conn.ID, Linear: &kit.LinearTracker{Team: "A"}}}
	b := projectTracker{project: "pid_b", conn: hooked, config: jam.ProjectRequisitioner{Role: "worker", MaxConcurrent: 2, PollInterval: time.Minute, Connection: conn.ID, Linear: &kit.LinearTracker{Team: "B"}}}
	other := projectTracker{project: "pid_c", conn: jam.Connection{ID: "con_2"}}
	l.set(b)
	l.set(a)
	l.set(other)
	if got, ok := l.forProject("pid_a"); !ok || got.config.Role != "ic" {
		t.Errorf("forProject = %+v, %v", got, ok)
	}
	on := l.onConnection("con_1")
	if len(on) != 2 || on[0].project != "pid_a" || on[1].project != "pid_b" {
		t.Errorf("onConnection = %+v", on)
	}

	st, ok := l.status(context.Background(), "pid_a")
	want := jam.RequisitionerRun{PollInterval: jam.DefaultRequisitionerPoll, Webhooks: jam.WebhooksOff, Cap: 3}
	if !ok || st.Status != want || st.Config.Role != "ic" || st.Tickets == nil || len(st.Tickets) != 0 {
		t.Errorf("status a = %+v, %v", st, ok)
	}
	st, _ = l.status(context.Background(), "pid_b")
	want = jam.RequisitionerRun{PollInterval: time.Minute, Webhooks: jam.WebhooksNotHeardFrom, Cap: 7}
	if st.Status != want {
		t.Errorf("status b = %+v, want %+v", st.Status, want)
	}
	if _, ok := l.status(context.Background(), "pid_x"); ok {
		t.Error("status of a project without a tracker")
	}

	// With a Jam-wide cap, the status carries it and its count; without one,
	// or when it can't be read, it is left out.
	for _, c := range []struct {
		name string
		fn   func(context.Context) (int, int, bool, error)
		want *jam.RequisitionerJamWide
	}{
		{"cap", func(context.Context) (int, int, bool, error) { return 5, 8, true, nil }, &jam.RequisitionerJamWide{Running: 5, Cap: 8}},
		{"none", func(context.Context) (int, int, bool, error) { return 0, 0, false, nil }, nil},
		{"error", func(context.Context) (int, int, bool, error) { return 0, 0, false, errors.New("down") }, nil},
	} {
		l.jamWide = c.fn
		st, _ := l.status(context.Background(), "pid_a")
		if got := st.Status.JamWide; (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
			t.Errorf("%s: jam-wide = %+v, want %+v", c.name, got, c.want)
		}
	}
}
