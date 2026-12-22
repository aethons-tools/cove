package main

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/githubissues"
	"github.com/aethons-tools/cove/internal/dispatch/gitlabissues"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/kit"
	"github.com/aethons-tools/cove/internal/tracker"
	"github.com/aethons-tools/cove/internal/unitsync"
)

func keys(issues []tracker.Issue) []string {
	var out []string
	for _, is := range issues {
		out = append(out, is.Key)
	}
	return out
}

// A connection's adapter over two scopes reads each from its own cursor:
// a busy scope's reads don't hold the quiet one's back, nor skip ahead of
// it. A cursor saved before it had scopes reads each from its time, and a
// scope new to the cursor reads from the start.
func TestScopedAdapterChangesPerScope(t *testing.T) {
	ctx := context.Background()
	world := &fakeTracker{}
	world.ready("ACME-1", "OPS-1")
	a := &scopedAdapter{}
	a.set([]scopeClient{{scope: "ACME", adapter: teamView{world, "ACME"}}, {scope: "OPS", adapter: teamView{world, "OPS"}}})

	got, cur, err := a.Changes(ctx, tracker.Cursor{})
	if err != nil || !slices.Equal(keys(got), []string{"ACME-1", "OPS-1"}) {
		t.Fatalf("first read = %v, %v", keys(got), err)
	}
	acme, ops := world.issue("ACME-1").Updated, world.issue("OPS-1").Updated
	if !reflect.DeepEqual(cur, tracker.Cursor{Updated: acme, Scopes: map[string]time.Time{"ACME": acme, "OPS": ops}}) {
		t.Fatalf("cursor = %+v", cur)
	}
	world.ready("OPS-2")
	if got, cur, _ = a.Changes(ctx, cur); !slices.Equal(keys(got), []string{"ACME-1", "OPS-1", "OPS-2"}) || !cur.Scopes["ACME"].Equal(acme) {
		t.Fatalf("second read = %v, cursor %+v", keys(got), cur) // each from its own cursor, at or after it
	}
	world.ready("ACME-2")
	if got, _, _ = a.Changes(ctx, cur); !slices.Contains(keys(got), "ACME-2") || slices.Contains(keys(got), "OPS-1") {
		t.Fatalf("third read = %v", keys(got))
	}

	// A cursor with no scopes reads every scope from its time.
	if got, _, _ = a.Changes(ctx, tracker.Cursor{Updated: world.issue("ACME-2").Updated}); !slices.Equal(keys(got), []string{"ACME-2"}) {
		t.Errorf("a cursor without scopes read %v", keys(got))
	}
	// A scope the cursor doesn't hold reads from the start.
	if got, _, _ = a.Changes(ctx, tracker.Cursor{Updated: world.clock, Scopes: map[string]time.Time{"ACME": world.clock}}); !slices.Equal(keys(got), []string{"ACME-2", "OPS-1", "OPS-2"}) {
		t.Errorf("a new scope read %v", keys(got))
	}
}

// failingChanges fails Changes.
type failingChanges struct{ *fakeTracker }

func (failingChanges) Changes(context.Context, tracker.Cursor) ([]tracker.Issue, tracker.Cursor, error) {
	return nil, tracker.Cursor{}, errors.New("down")
}

// A scope that fails fails the read, and the cursor stays.
func TestScopedAdapterChangesFails(t *testing.T) {
	world := &fakeTracker{}
	a := &scopedAdapter{}
	a.set([]scopeClient{{scope: "ACME", adapter: world}, {scope: "OPS", adapter: failingChanges{world}}})
	since := tracker.Cursor{Updated: time.Unix(5, 0)}
	if _, cur, err := a.Changes(context.Background(), since); err == nil || !reflect.DeepEqual(cur, since) {
		t.Fatalf("Changes = %+v, %v; want the error and since", cur, err)
	}
	if _, _, err := (&scopedAdapter{}).Changes(context.Background(), since); !errors.Is(err, errNoScopes) {
		t.Fatalf("no scopes: %v", err)
	}
}

// A key goes to its scope's client, whose block maps the states; a key of
// no scope (a blocker elsewhere) to the first.
func TestScopedAdapterRoutesByKey(t *testing.T) {
	ctx := context.Background()
	acme, ops := &fakeTracker{}, &fakeTracker{}
	acme.ready("ACME-1", "X-9")
	ops.ready("OPS-1")
	a := &scopedAdapter{}
	a.set([]scopeClient{{scope: "ACME", adapter: acme}, {scope: "OPS", adapter: ops}})
	for _, op := range []tracker.Op{{Key: "OPS-1", Status: tracker.RoleInProgress}, {Key: "acme-1", Comment: "hi"}, {Key: "X-9", Status: tracker.RoleDone}} {
		if err := a.Push(ctx, op); err != nil {
			t.Fatal(err)
		}
	}
	if p := ops.pushes(); !slices.Equal(p, []string{"OPS-1 in-progress"}) {
		t.Errorf("OPS pushes = %q", p)
	}
	if p := acme.pushes(); !slices.Equal(p, []string{"acme-1 comment: hi", "X-9 done"}) {
		t.Errorf("ACME pushes = %q", p)
	}
	got, err := a.Issues(ctx, []string{"OPS-1", "X-9", "ACME-1"}, true)
	if err != nil || !slices.Equal(keys(got), []string{"OPS-1", "X-9", "ACME-1"}) {
		t.Errorf("Issues = %v, %v", keys(got), err)
	}
}

// adapterKit is an adapterSet whose loops run in the test's bubble, over
// one fake tracker per team.
type adapterKit struct {
	s      *adapterSet
	teams  map[string]*fakeTracker
	prs    []prStart // each PR watcher started, in order
	opened []string  // the pull-requests connections opened
	mu     sync.Mutex
}

// prStart is a PR watcher's start: its connection, its client and its
// projects, until ctx ends.
type prStart struct {
	conn     string
	prs      prReader
	projects func() []ident.ID
	ctx      context.Context
}

type prRunner struct {
	k     *adapterKit
	start prStart
}

func (r prRunner) Run(ctx context.Context) {
	r.k.mu.Lock()
	r.start.ctx = ctx
	r.k.prs = append(r.k.prs, r.start)
	r.k.mu.Unlock()
	<-ctx.Done()
}

func newAdapterKit() *adapterKit {
	k := &adapterKit{teams: map[string]*fakeTracker{}}
	units := jam.NewMemUnitStore(nil, nil)
	k.s = newAdapterSet(units, units, &unitsync.MemCursors{}, nil, nil)
	conns := map[ident.ID]jam.Connection{"con_gh": {ID: "con_gh", Name: "gh", Kind: "github", Status: jam.StatusLive}}
	k.s.getConn = func(id ident.ID) (jam.Connection, bool) { c, ok := conns[id]; return c, ok }
	k.s.openPRs = func(c jam.Connection, _ string) (prReader, error) {
		k.opened = append(k.opened, c.Name)
		return &githubissues.Client{}, nil
	}
	k.s.prWatcher = func(c jam.Connection, _ *tracker.Gate, prs prReader, projects func() []ident.ID, _ func() time.Duration) loopRunner {
		return prRunner{k: k, start: prStart{conn: c.Name, prs: prs, projects: projects}}
	}
	return k
}

func (k *adapterKit) team(key string) *fakeTracker {
	if trk, ok := k.teams[key]; ok {
		return trk
	}
	trk := &fakeTracker{scopes: []string{key}}
	k.teams[key] = trk
	return trk
}

// linear is project's block on team, on connection con_lin.
func (k *adapterKit) linear(project, team string) projectTracker {
	return projectTracker{project: project, conn: jam.Connection{ID: "con_lin", Name: "lin", Kind: "linear"},
		config: *linearBlock("impl", team, 1), tracker: k.team(team)}
}

func (k *adapterKit) reconcile(t *testing.T, pts ...projectTracker) {
	t.Helper()
	if err := k.s.reconcile(t.Context(), pts); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
}

// stopOnCleanup stops k's adapters, and waits for their last resyncs, when
// t ends: inside a synctest bubble, so a test that fails part way still
// ends its bubble with no goroutine left blocked.
func (k *adapterKit) stopOnCleanup(t *testing.T) {
	t.Cleanup(func() {
		if err := k.s.reconcile(context.Background(), nil); err != nil {
			t.Error(err)
		}
		k.s.retired.Wait()
	})
}

func (k *adapterKit) starts() []prStart {
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Clone(k.prs)
}

// The adapters follow the blocks: a connection's adapter starts with the
// first block that names it, and resyncs at start; a block's new scope on
// it resyncs it, and a change that keeps the scopes doesn't; it stops after
// one last resync when no block names it.
func TestAdapterSetFollowsBlocks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := newAdapterKit()
		k.stopOnCleanup(t)
		snaps := func() int { return k.teams["ACME"].snapsRead() }
		k.team("ACME").ready("ACME-1")
		k.reconcile(t, k.linear("pid_a", "ACME"))
		a := k.s.running["con_lin"]
		if a == nil || a.engine == nil || snaps() != 1 {
			t.Fatalf("started: %+v, %d resyncs", a, snaps())
		}
		// Another project on the connection, with another team: the same
		// adapter, over both scopes, resynced.
		k.reconcile(t, k.linear("pid_a", "ACME"), k.linear("pid_b", "OPS"))
		if k.s.running["con_lin"] != a || snaps() != 2 || len(a.adapter.scopes()) != 2 {
			t.Fatalf("a second scope: %d resyncs, scopes %+v", snaps(), a.adapter.scopes())
		}
		// A role change keeps the scopes: no resync.
		b := k.linear("pid_b", "OPS")
		b.config.Role = "lead"
		k.reconcile(t, k.linear("pid_a", "ACME"), b)
		if snaps() != 2 {
			t.Fatalf("a role change resynced: %d", snaps())
		}
		// No block names it: one last resync, and it stops.
		k.reconcile(t)
		k.s.retired.Wait()
		if _, ok := k.s.running["con_lin"]; ok || snaps() != 3 {
			t.Fatalf("stopped: running %v, %d resyncs", ok, snaps())
		}
		if u, ok := k.s.units.UnitByRef("con_lin", "ACME-1"); !ok || u.Gone != jam.GoneOutOfScope || u.Project != "pid_a" {
			t.Fatalf("after the last resync: %+v, want out of scope", u)
		}
	})
}

// A github tracker's connection runs the PR watcher on its client; a
// block's pull-requests connection runs one on a client of its own, for the
// projects that read pull requests with it; a watcher stops when no block
// reads pull requests with its connection.
func TestAdapterSetRunsPRWatchers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := newAdapterKit()
		k.stopOnCleanup(t)
		gh := &fakeGitHubTracker{fakeTracker: &fakeTracker{}}
		repo := projectTracker{project: "pid_r", conn: jam.Connection{ID: "con_repo", Name: "repo", Kind: "github"},
			config: jam.ProjectRequisitioner{Role: "impl", Connection: "con_repo", GitHub: &kit.GitHubTracker{Repo: "acme/app"}}, tracker: gh}
		lin := k.linear("pid_a", "ACME")
		lin.config.PullRequests = "con_gh"
		k.reconcile(t, repo, lin)
		s := k.starts()
		if len(s) != 2 || !slices.Equal(k.opened, []string{"gh"}) {
			t.Fatalf("PR watchers = %+v, opened %v", s, k.opened)
		}
		byConn := map[string]prStart{}
		for _, p := range s {
			byConn[p.conn] = p
		}
		if p := byConn["repo"]; p.prs != prReader(gh) || !slices.Equal(p.projects(), []ident.ID{"pid_r"}) {
			t.Errorf("the repo's watcher = %+v", p)
		}
		if p := byConn["gh"]; !slices.Equal(p.projects(), []ident.ID{"pid_a"}) {
			t.Errorf("the pull-requests connection's watcher = %+v", p)
		}
		if a := k.s.running["con_gh"]; a == nil || a.engine != nil {
			t.Errorf("a pull-requests connection imports issues: %+v", a)
		}
		// Unchanged: nothing restarts or reopens.
		k.reconcile(t, repo, lin)
		if len(k.starts()) != 2 || len(k.opened) != 1 {
			t.Errorf("an unchanged reconcile restarted: %+v, opened %v", k.starts(), k.opened)
		}
		// The block drops its pull-requests: that watcher stops.
		lin.config.PullRequests = ""
		k.reconcile(t, repo, lin)
		if byConn["gh"].ctx.Err() == nil || byConn["repo"].ctx.Err() != nil {
			t.Errorf("after pull-requests is dropped: gh ended %v, repo ended %v", byConn["gh"].ctx.Err() != nil, byConn["repo"].ctx.Err() != nil)
		}
	})
}

// A gitlab connection runs a PR watcher: a GitLab tracker's own client
// reads its merge requests, and a block's gitlab pull-requests connection
// is opened on its tracker blocks' gitlab.url, else on gitlab.com.
func TestAdapterSetGitLabPullRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := newAdapterKit()
		k.stopOnCleanup(t)
		conns := map[ident.ID]jam.Connection{
			"con_gl":  {ID: "con_gl", Name: "gl", Kind: "gitlab", Status: jam.StatusLive},
			"con_gl2": {ID: "con_gl2", Name: "gl2", Kind: "gitlab", Status: jam.StatusLive},
		}
		k.s.getConn = func(id ident.ID) (jam.Connection, bool) { c, ok := conns[id]; return c, ok }
		urls := map[string]string{}
		k.s.openPRs = func(c jam.Connection, gitlabURL string) (prReader, error) {
			k.opened, urls[c.Name] = append(k.opened, c.Name), gitlabURL
			return gitlabissues.NewReader(cmp.Or(gitlabURL, "https://gitlab.com"), "tok", nil)
		}
		gl := &fakeGitLabTracker{fakeTracker: k.team("acme/board")}
		board := projectTracker{project: "pid_b", conn: jam.Connection{ID: "con_gl", Name: "gl", Kind: "gitlab"},
			config: jam.ProjectRequisitioner{Role: "impl", Connection: "con_gl", GitLab: &kit.GitLabTracker{URL: "https://gitlab.example.com", Project: "acme/board"}}, tracker: gl}
		lin := k.linear("pid_a", "ACME")
		lin.config.PullRequests = "con_gl2"
		k.reconcile(t, board, lin)
		byConn := map[string]prStart{}
		for _, p := range k.starts() {
			byConn[p.conn] = p
		}
		if p := byConn["gl"]; p.prs != prReader(gl) || !slices.Equal(p.projects(), []ident.ID{"pid_b"}) {
			t.Errorf("the GitLab tracker's watcher = %+v, want its own client", p)
		}
		if p := byConn["gl2"]; p.prs == nil || !slices.Equal(p.projects(), []ident.ID{"pid_a"}) || urls["gl2"] != "" {
			t.Errorf("the pull-requests connection's watcher = %+v, opened on %q", p, urls["gl2"])
		}
		if r, ok := byConn["gl2"].prs.(mrReader); !ok || r.WebURL() != "https://gitlab.com" {
			t.Errorf("gl2's client = %T, want a merge request reader on gitlab.com", byConn["gl2"].prs)
		}
		if !slices.Equal(k.opened, []string{"gl2"}) {
			t.Errorf("opened %v, want gl2 only", k.opened)
		}

		// A block whose pull-requests is a gitlab connection that another
		// block's GitLab tracker uses: opened on that block's gitlab.url.
		k2 := newAdapterKit()
		k2.stopOnCleanup(t)
		k2.s.getConn = k.s.getConn
		k2.s.openPRs = k.s.openPRs
		other := board
		other.config.PullRequests = "con_gl2"
		other.conn = jam.Connection{ID: "con_gl2", Name: "gl2", Kind: "gitlab"}
		other.config.Connection = "con_gl2"
		lin2 := k2.linear("pid_a", "ACME")
		lin2.config.PullRequests = "con_gl2"
		k2.reconcile(t, lin2, other)
		if urls["gl2"] != "https://gitlab.example.com" {
			t.Errorf("gl2 opened on %q, want its tracker block's gitlab.url", urls["gl2"])
		}
	})
}

// fakeGitLabTracker is a gitlab tracker client that reads merge requests.
type fakeGitLabTracker struct{ *fakeTracker }

func (fakeGitLabTracker) WebURL() string { return "https://gitlab.example.com" }

func (fakeGitLabTracker) MergeRequest(context.Context, string, int) (gitlabissues.MergeRequest, error) {
	return gitlabissues.MergeRequest{}, nil
}

func (fakeGitLabTracker) MergeRequestApprovers(context.Context, string, int) ([]gitlabissues.User, error) {
	return nil, nil
}

func (fakeGitLabTracker) Pipeline(context.Context, string, int64) (gitlabissues.Pipeline, error) {
	return gitlabissues.Pipeline{}, nil
}

func (fakeGitLabTracker) PipelineJobs(context.Context, string, int64) ([]gitlabissues.Job, error) {
	return nil, nil
}

// fakeGitHubTracker is a github tracker client that reads pull requests.
type fakeGitHubTracker struct{ *fakeTracker }

func (fakeGitHubTracker) PullRequest(context.Context, string, int) (githubissues.PullRequest, error) {
	return githubissues.PullRequest{}, nil
}

func (fakeGitHubTracker) PullReviews(context.Context, string, int) ([]githubissues.Review, error) {
	return nil, nil
}

func (fakeGitHubTracker) CheckRuns(context.Context, string, string) ([]githubissues.CheckRun, error) {
	return nil, nil
}

func (fakeGitHubTracker) CommitStatuses(context.Context, string, string) ([]githubissues.CommitStatus, error) {
	return nil, nil
}

// A connection whose last tracker block goes, while a block still reads
// pull requests with it, stops importing after a last resync, through the
// clients it read with, that finds its units out of scope; its PR watcher
// runs on.
func TestAdapterSetRetiresTheImportBesideAPRWatcher(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := newAdapterKit()
		k.stopOnCleanup(t)
		k.s.getConn = func(id ident.ID) (jam.Connection, bool) {
			return jam.Connection{ID: id, Name: string(id), Kind: "github", Status: jam.StatusLive}, true
		}
		gh := &fakeGitHubTracker{fakeTracker: &fakeTracker{}}
		gh.ready("acme/app#1")
		repo := projectTracker{project: "pid_r", conn: jam.Connection{ID: "con_repo", Name: "con_repo", Kind: "github"},
			config: jam.ProjectRequisitioner{Role: "impl", Connection: "con_repo", GitHub: &kit.GitHubTracker{Repo: "acme/app"}}, tracker: gh}
		lin := k.linear("pid_a", "ACME")
		lin.config.PullRequests = "con_repo"
		k.reconcile(t, repo, lin)
		if u, ok := k.s.units.UnitByRef("con_repo", "acme/app#1"); !ok || u.Project != "pid_r" {
			t.Fatalf("imported: %+v %v", u, ok)
		}
		k.reconcile(t, lin)
		k.s.retired.Wait()
		a := k.s.running["con_repo"]
		if a == nil || a.engine != nil || a.prCancel == nil {
			t.Fatalf("after the tracker block went: %+v, want the PR watcher alone", a)
		}
		if u, _ := k.s.units.UnitByRef("con_repo", "acme/app#1"); u.Gone != jam.GoneOutOfScope {
			t.Fatalf("after the last resync: %+v, want out of scope", u)
		}
	})
}

// The events whose rows the outbox pushes at once; others wait for its poll.
func TestPushesOnTheOutboxsEvents(t *testing.T) {
	for _, k := range []jam.UnitEventKind{jam.KindUnitClaimed, jam.KindRaiseFailed, jam.KindUnitReported, jam.KindUnitBlocked, jam.KindIssueBack} {
		if !pushes(k) {
			t.Errorf("%s doesn't push", k)
		}
	}
	for _, k := range []jam.UnitEventKind{jam.KindIssueObserved, jam.KindWorkerStarted, jam.KindPushStarted} {
		if pushes(k) {
			t.Errorf("%s pushes", k)
		}
	}
}

// A project's label prefixes reach its units: a unit's dispatch and class
// come from its block's prefixes, others' from the defaults.
func TestUnitLabelSet(t *testing.T) {
	var l unitLabelSet
	if got := l.labels()("pid_a"); got != (jam.LabelPrefixes{}) {
		t.Fatalf("before any block: %+v", got)
	}
	b := linearBlock("impl", "ACME", 1)
	b.Linear.DispatchLabelPrefix, b.Linear.ClassLabelPrefix = "go:", "kind:"
	l.set(map[string]jam.ProjectRequisitioner{"pid_a": *b})
	units := jam.NewMemUnitStore(nil, l.labels())
	ctx := t.Context()
	for project, want := range map[ident.ID][2]string{"pid_a": {"go:now", "kind:go"}, "pid_b": {"dispatch:x", "class:go"}} {
		u, err := units.Create(ctx, project, &jam.UnitRef{Connection: "con_lin", Key: string(project) + "-1"}, false)
		if err != nil {
			t.Fatal(err)
		}
		labels := []string{want[0], want[1]}
		u, err = units.Append(ctx, u.ID, jam.NewUnitEvent("con_lin", time.Now(), jam.IssueObservedData{Updated: time.Now(), Labels: &labels}))
		if err != nil {
			t.Fatal(err)
		}
		if !u.Dispatch || u.Class != "go" {
			t.Errorf("%s: dispatch %v, class %q", project, u.Dispatch, u.Class)
		}
	}
}

// A removed block's scope, while its sessions still run, stays a place for
// its units only until another project's running block reads it: then its
// units move there at once. Its client stays, for their pushes.
func TestAdapterSetDrainingBlockYieldsItsScope(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := newAdapterKit()
		k.stopOnCleanup(t)
		k.team("ACME").ready("ACME-1")
		a := k.linear("pid_a", "ACME")
		k.reconcile(t, a)
		a.draining = true
		k.reconcile(t, a)
		if u, _ := k.s.units.UnitByRef("con_lin", "ACME-1"); u.Project != "pid_a" || u.Gone != "" {
			t.Fatalf("draining alone: %+v, want it kept in pid_a", u)
		}
		k.reconcile(t, a, k.linear("pid_b", "ACME"))
		if u, _ := k.s.units.UnitByRef("con_lin", "ACME-1"); u.Project != "pid_b" {
			t.Fatalf("after pid_b took the scope: %+v, want it moved to pid_b", u)
		}
		if ps := k.s.running["con_lin"].importProjects(); len(ps) != 1 || ps[0].ID != "pid_b" {
			t.Fatalf("places = %+v, want pid_b's alone", ps)
		}
	})
}

// A connection's import that starts again while its last resync still
// runs waits for it: the stale resync can't mark the new import's units
// out of scope.
func TestAdapterSetRestartWaitsForTheLastResync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := newAdapterKit()
		k.stopOnCleanup(t)
		trk := k.team("ACME")
		trk.ready("ACME-1")
		a := k.linear("pid_a", "ACME")
		k.reconcile(t, a)
		hold := make(chan struct{})
		release := sync.OnceFunc(func() { close(hold) })
		t.Cleanup(release) // before stopOnCleanup's, which waits on the resync
		trk.mu.Lock()
		trk.hold = hold
		trk.mu.Unlock()
		k.reconcile(t)    // the last resync waits in Snapshot
		k.reconcile(t, a) // back again before it ends
		release()
		k.s.retired.Wait()
		synctest.Wait()
		if u, _ := k.s.units.UnitByRef("con_lin", "ACME-1"); u.Gone != "" || u.Project != "pid_a" {
			t.Fatalf("after the restart: %+v, want it in pid_a, not gone", u)
		}
	})
}

// Two blocks reading one scope are warned about once when their states
// differ, and not for settings each keeps (poll-interval, prefixes).
func TestAdapterSetWarnsOnDifferentStates(t *testing.T) {
	var logs []string
	k := newAdapterKit()
	k.s.log = slog.New(recordHandler{&logs})
	k.s.runLoop = func(context.Context, loopRunner) {}
	a, b := k.linear("pid_a", "ACME"), k.linear("pid_b", "ACME")
	b.config.PollInterval = time.Minute
	b.config.Linear = &kit.LinearTracker{Team: "ACME", DispatchLabelPrefix: "go:"}
	k.s.wants([]projectTracker{a, b})
	if slices.ContainsFunc(logs, func(l string) bool { return strings.Contains(l, "states") }) {
		t.Fatalf("warned on settings each block keeps: %q", logs)
	}
	b.config.Linear = &kit.LinearTracker{Team: "ACME", States: kit.StateMap{Ready: "Todo"}}
	k.s.wants([]projectTracker{a, b})
	k.s.wants([]projectTracker{a, b})
	n := 0
	for _, l := range logs {
		if strings.Contains(l, "different states") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("warnings = %q, want one on the states", logs)
	}
}

// recordHandler records each log record's message.
type recordHandler struct{ msgs *[]string }

func (h recordHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h recordHandler) Handle(_ context.Context, r slog.Record) error {
	*h.msgs = append(*h.msgs, r.Message)
	return nil
}
func (h recordHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h recordHandler) WithGroup(string) slog.Handler      { return h }

// Serve's PR watchers name their connection by its id in the events they
// append, and read its signals by its name.
func TestPRWatchersSource(t *testing.T) {
	w := prWatchers(nil, nil, nil, nil, nil, nil, 0, nil, nil)(jam.Connection{ID: "con_gh", Name: "gh"}, nil, nil, nil, nil).(*prWatcher)
	if w.source != "con_gh" || w.conn != "gh" {
		t.Fatalf("watcher source %q, conn %q", w.source, w.conn)
	}
}

// A draining block's scope keeps only the units already in its project: it
// is never where a moved or new unit lands.
func TestAdapterSetDrainingBlockTakesNoUnitsIn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := newAdapterKit()
		k.stopOnCleanup(t)
		k.team("ACME").ready("ACME-1")
		a, b := k.linear("pid_a", "ACME"), k.linear("pid_b", "ACME")
		k.reconcile(t, a)
		a.draining = true
		k.reconcile(t, a, b) // pid_b takes ACME, and ACME-1
		if u, _ := k.s.units.UnitByRef("con_lin", "ACME-1"); u.Project != "pid_b" {
			t.Fatalf("after pid_b took the scope: %+v", u)
		}
		// pid_b's block moves to BETA: ACME-1 goes out of scope, and stays
		// in pid_b; it doesn't move to the draining pid_a.
		bb := k.linear("pid_b", "BETA")
		k.reconcile(t, a, bb)
		if u, _ := k.s.units.UnitByRef("con_lin", "ACME-1"); u.Project != "pid_b" || u.Gone != jam.GoneOutOfScope {
			t.Fatalf("after pid_b left the scope: %+v, want it out of scope in pid_b", u)
		}
		// A new issue on the scope gets no unit in the draining pid_a.
		k.team("ACME").ready("ACME-2")
		if err := k.s.running["con_lin"].engine.Import(t.Context()); err != nil {
			t.Fatal(err)
		}
		if u, ok := k.s.units.UnitByRef("con_lin", "ACME-2"); ok && u.Project == "pid_a" {
			t.Fatalf("a new issue landed in the draining pid_a: %+v", u)
		}
	})
}

// Two draining blocks on one scope: when one's drain ends, its units go out
// of scope, not to the other.
func TestAdapterSetDrainEndsOutOfScope(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := newAdapterKit()
		k.stopOnCleanup(t)
		k.team("ACME").ready("ACME-1")
		a, c := k.linear("pid_a", "ACME"), k.linear("pid_c", "ACME")
		k.reconcile(t, c)
		k.reconcile(t, a, c)
		a.draining, c.draining = true, true
		k.reconcile(t, a, c)
		k.reconcile(t, a)
		if u, _ := k.s.units.UnitByRef("con_lin", "ACME-1"); u.Project != "pid_c" || u.Gone != jam.GoneOutOfScope {
			t.Fatalf("after pid_c's drain ended: %+v, want it out of scope in pid_c", u)
		}
	})
}

func TestSameProjects(t *testing.T) {
	running := []unitsync.Project{{ID: "prj_a", Scope: "AET"}, {ID: "prj_b", Scope: "COV"}}
	for _, tc := range []struct {
		name string
		b    []unitsync.Project
		want bool
	}{
		{"same, other order", []unitsync.Project{{ID: "prj_b", Scope: "COV"}, {ID: "prj_a", Scope: "AET"}}, true},
		{"scope changed", []unitsync.Project{{ID: "prj_a", Scope: "OPS"}, {ID: "prj_b", Scope: "COV"}}, false},
		{"draining", []unitsync.Project{{ID: "prj_a", Scope: "AET", Keeps: true}, {ID: "prj_b", Scope: "COV"}}, false},
		{"one gone", []unitsync.Project{{ID: "prj_a", Scope: "AET"}}, false},
	} {
		if got := sameProjects(running, tc.b); got != tc.want {
			t.Errorf("%s: sameProjects = %v, want %v", tc.name, got, tc.want)
		}
	}
}
