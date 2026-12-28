package main

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aethons-tools/cove/internal/codehost"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/kit"
	"github.com/aethons-tools/cove/internal/tracker/trackertest"
)

// watcherKit is a prWatcherSet whose watchers record their starts and run
// until their context ends.
type watcherKit struct {
	s      *prWatcherSet
	gates  *codehost.Gates // the gates the set shares with the trackers
	mu     sync.Mutex
	starts []prStart // each PR watcher started, in order
	opened []string  // the connections opened, in order
	urls   map[string]string
}

// prStart is a PR watcher's start: its connection, its gate, its client
// and its projects, until ctx ends.
type prStart struct {
	conn     string
	gate     *codehost.Gate
	prs      prReader
	projects func() []ident.ID
	ctx      context.Context
}

type prRunner struct {
	k     *watcherKit
	start prStart
}

func (r prRunner) Run(ctx context.Context) {
	r.k.mu.Lock()
	r.start.ctx = ctx
	r.k.starts = append(r.k.starts, r.start)
	r.k.mu.Unlock()
	<-ctx.Done()
}

// newWatcherKit is a watcher set over conns, live, by id.
func newWatcherKit(conns ...jam.Connection) *watcherKit {
	gates := &codehost.Gates{}
	k := &watcherKit{s: newPRWatcherSet(gates, nil), gates: gates, urls: map[string]string{}}
	byID := map[ident.ID]jam.Connection{}
	for _, c := range conns {
		c.Status = jam.StatusLive
		byID[c.ID] = c
	}
	k.s.getConn = func(id ident.ID) (jam.Connection, bool) { c, ok := byID[id]; return c, ok }
	k.s.open = func(c jam.Connection, gitlabURL string) (prReader, error) {
		k.mu.Lock()
		k.opened, k.urls[c.Name] = append(k.opened, c.Name), gitlabURL
		k.mu.Unlock()
		if c.Kind == "gitlab" {
			return codehost.NewGitLab(cmp.Or(gitlabURL, "https://gitlab.com"), "tok", nil)
		}
		return codehost.NewGitHub("tok", nil)
	}
	k.s.watcher = func(c jam.Connection, gate *codehost.Gate, prs prReader, projects func() []ident.ID, _ func() time.Duration) loopRunner {
		return prRunner{k: k, start: prStart{conn: c.Name, gate: gate, prs: prs, projects: projects}}
	}
	return k
}

func (k *watcherKit) reconcile(t *testing.T, pts ...projectTracker) {
	t.Helper()
	if err := k.s.reconcile(t.Context(), pts); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
}

// stopOnCleanup stops k's watchers when t ends.
func (k *watcherKit) stopOnCleanup(t *testing.T) {
	t.Cleanup(func() { _ = k.s.reconcile(context.Background(), nil) })
}

// byConn is the last start of each connection's watcher.
func (k *watcherKit) byConn() map[string]prStart {
	k.mu.Lock()
	defer k.mu.Unlock()
	out := map[string]prStart{}
	for _, p := range k.starts {
		out[p.conn] = p
	}
	return out
}

func (k *watcherKit) started() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.starts)
}

// githubBlock is project's block on a GitHub Issues tracker on connection
// repo, which reads its pull requests too while it names no pull-requests.
func githubBlock(project string) projectTracker {
	return projectTracker{project: project, conn: jam.Connection{ID: "con_repo", Name: "repo", Kind: "github"},
		config: jam.ProjectRequisitioner{Role: "impl", Connection: "con_repo", GitHub: &kit.GitHubTracker{Repo: "acme/app"}}, tracker: &fakeTracker{}}
}

// prsBlock is project's block that reads pull requests with connection
// conn, and names no tracker.
func prsBlock(project string, conn ident.ID) projectTracker {
	return projectTracker{project: project, config: jam.ProjectRequisitioner{Role: "impl", MaxConcurrent: 1, PullRequests: conn}}
}

// A github tracker's connection runs a PR watcher on a client of its own; a
// block's pull-requests connection runs one, for the projects that read
// pull requests with it; a watcher stops when no block reads pull requests
// with its connection.
func TestPRWatcherSetFollowsBlocks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := newWatcherKit(jam.Connection{ID: "con_gh", Name: "gh", Kind: "github"})
		k.stopOnCleanup(t)
		repo := githubBlock("pid_r")
		lin := prsBlock("pid_a", "con_gh")
		lin.conn, lin.config.Connection, lin.config.Linear = jam.Connection{ID: "con_lin", Name: "lin", Kind: "linear"}, "con_lin", &kit.LinearTracker{Team: "ACME"}
		k.reconcile(t, repo, lin)
		by := k.byConn()
		if k.started() != 2 || !slices.Equal(k.opened, []string{"gh", "repo"}) {
			t.Fatalf("PR watchers = %+v, opened %v", by, k.opened)
		}
		if p := by["repo"]; !slices.Equal(p.projects(), []ident.ID{"pid_r"}) {
			t.Errorf("the repo's watcher = %+v", p)
		}
		if _, ok := by["repo"].prs.(*codehost.GitHub); !ok {
			t.Errorf("the repo's watcher reads with %T, want a client of its own", by["repo"].prs)
		}
		if p := by["gh"]; !slices.Equal(p.projects(), []ident.ID{"pid_a"}) {
			t.Errorf("the pull-requests connection's watcher = %+v", p)
		}
		// Each watcher waits on its connection's gate, the one the
		// connection's trackers share.
		for name, id := range map[string]string{"repo": "con_repo", "gh": "con_gh"} {
			if g := by[name].gate; g == nil || g != k.gates.For(id) {
				t.Errorf("the %s watcher's gate = %p, want the shared gate %p", name, g, k.gates.For(id))
			}
		}
		// Another project on gh: the same watcher reads both.
		other := prsBlock("pid_b", "con_gh")
		k.reconcile(t, repo, lin, other)
		if k.started() != 2 || len(k.opened) != 2 || !slices.Equal(by["gh"].projects(), []ident.ID{"pid_a", "pid_b"}) {
			t.Errorf("a second project restarted or reopened: %d starts, opened %v, projects %v", k.started(), k.opened, by["gh"].projects())
		}
		// The blocks drop gh: that watcher stops, and the repo's runs on.
		lin.config.PullRequests = ""
		k.reconcile(t, repo, lin)
		if by["gh"].ctx.Err() == nil || by["repo"].ctx.Err() != nil {
			t.Errorf("after pull-requests is dropped: gh ended %v, repo ended %v", by["gh"].ctx.Err() != nil, by["repo"].ctx.Err() != nil)
		}
	})
}

// A watcher runs for a pull-requests connection that no tracker adapter
// runs on: a block that names no tracker, and a connection whose last
// tracker block went while a block still reads pull requests with it,
// whose watcher runs on, not restarted.
func TestPRWatcherRunsWithoutATrackerAdapter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := newWatcherKit(jam.Connection{ID: "con_gh", Name: "gh", Kind: "github"}, jam.Connection{ID: "con_repo", Name: "repo", Kind: "github"})
		k.stopOnCleanup(t)
		ak := newAdapterKit()
		ak.stopOnCleanup(t)
		both := func(pts ...projectTracker) {
			t.Helper()
			ak.reconcile(t, pts...)
			k.reconcile(t, pts...)
		}
		both(prsBlock("pid_a", "con_gh"))
		if len(ak.s.running) != 0 {
			t.Fatalf("tracker adapters = %v, want none", ak.s.running)
		}
		if p, ok := k.byConn()["gh"]; !ok || !slices.Equal(p.projects(), []ident.ID{"pid_a"}) || p.ctx.Err() != nil {
			t.Fatalf("gh's watcher = %+v, want running for pid_a", p)
		}

		repo := githubBlock("pid_r")
		both(repo, prsBlock("pid_a", "con_repo"))
		if ak.s.running["con_repo"] == nil {
			t.Fatal("the repo's tracker adapter didn't start")
		}
		started := k.started()
		both(prsBlock("pid_a", "con_repo"))
		ak.s.retired.Wait()
		if _, ok := ak.s.running["con_repo"]; ok {
			t.Fatal("the repo's tracker adapter runs on with no tracker block")
		}
		p := k.byConn()["repo"]
		if k.started() != started || p.ctx.Err() != nil || !slices.Equal(p.projects(), []ident.ID{"pid_a"}) {
			t.Fatalf("the repo's watcher = %+v after %d starts (was %d), want running on for pid_a", p, k.started(), started)
		}
	})
}

// A draining block's watcher runs on until its sessions end.
func TestPRWatcherSetDrainingBlock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := newWatcherKit(jam.Connection{ID: "con_gh", Name: "gh", Kind: "github"})
		k.stopOnCleanup(t)
		b := prsBlock("pid_a", "con_gh")
		k.reconcile(t, b)
		b.draining = true
		k.reconcile(t, b)
		p := k.byConn()["gh"]
		if k.started() != 1 || p.ctx.Err() != nil {
			t.Fatalf("draining: %d starts, ended %v; want the watcher running on", k.started(), p.ctx.Err() != nil)
		}
		k.reconcile(t)
		if p.ctx.Err() == nil {
			t.Fatal("the last session ended: want the watcher stopped")
		}
	})
}

// A gitlab connection's watcher is opened on its tracker blocks'
// gitlab.url, else on gitlab.com; a change of that URL reopens it.
func TestPRWatcherSetGitLab(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := newWatcherKit(jam.Connection{ID: "con_gl", Name: "gl", Kind: "gitlab"}, jam.Connection{ID: "con_gl2", Name: "gl2", Kind: "gitlab"})
		k.stopOnCleanup(t)
		board := projectTracker{project: "pid_b", conn: jam.Connection{ID: "con_gl", Name: "gl", Kind: "gitlab"},
			config: jam.ProjectRequisitioner{Role: "impl", Connection: "con_gl", GitLab: &kit.GitLabTracker{URL: "https://gitlab.example.com", Project: "acme/board"}}, tracker: &fakeTracker{}}
		k.reconcile(t, board, prsBlock("pid_a", "con_gl2"))
		by := k.byConn()
		if r, ok := by["gl"].prs.(mrReader); !ok || r.WebURL() != "https://gitlab.example.com" || !slices.Equal(by["gl"].projects(), []ident.ID{"pid_b"}) {
			t.Errorf("the GitLab tracker's watcher = %+v, want a client on its gitlab.url", by["gl"])
		}
		if r, ok := by["gl2"].prs.(mrReader); !ok || r.WebURL() != "https://gitlab.com" || k.urls["gl2"] != "" {
			t.Errorf("gl2's client = %T, opened on %q; want a merge request reader on gitlab.com", by["gl2"].prs, k.urls["gl2"])
		}
		// A GitLab tracker block on gl2 gives it its gitlab.url: reopened.
		other := board
		other.project, other.conn, other.config.Connection = "pid_c", jam.Connection{ID: "con_gl2", Name: "gl2", Kind: "gitlab"}, "con_gl2"
		k.reconcile(t, board, prsBlock("pid_a", "con_gl2"), other)
		if k.urls["gl2"] != "https://gitlab.example.com" || by["gl2"].ctx.Err() == nil {
			t.Errorf("gl2 opened on %q, first ended %v; want reopened on its tracker block's gitlab.url", k.urls["gl2"], by["gl2"].ctx.Err() != nil)
		}
		if p := k.byConn()["gl2"]; !slices.Equal(p.projects(), []ident.ID{"pid_a", "pid_c"}) {
			t.Errorf("gl2's projects = %v", p.projects())
		}
	})
}

// A connection that isn't github or gitlab, or isn't in Jam, runs no
// watcher; one whose client or webhook-cred fails starts on a later
// reconcile once it doesn't.
func TestPRWatcherSetRefusals(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := newWatcherKit(jam.Connection{ID: "con_lin", Name: "lin", Kind: "linear"}, jam.Connection{ID: "con_gh", Name: "gh", Kind: "github", WebhookCred: "gh-hook"})
		k.stopOnCleanup(t)
		k.reconcile(t, prsBlock("pid_a", "con_lin"), prsBlock("pid_b", "con_gone"))
		if k.started() != 0 || len(k.opened) != 0 {
			t.Fatalf("started %d, opened %v; want none", k.started(), k.opened)
		}
		hookErr := errors.New("no such secret")
		k.s.hook = func(c jam.Connection) error {
			if c.WebhookCred != "" {
				return hookErr
			}
			return nil
		}
		if err := k.s.reconcile(t.Context(), []projectTracker{prsBlock("pid_a", "con_gh")}); !errors.Is(err, hookErr) {
			t.Fatalf("reconcile = %v, want the webhook-cred's error", err)
		}
		if k.started() != 0 || len(k.opened) != 0 {
			t.Fatalf("started %d, opened %v; want none while its webhook-cred fails", k.started(), k.opened)
		}
		hookErr = nil
		k.reconcile(t, prsBlock("pid_a", "con_gh"))
		if k.started() != 1 {
			t.Fatalf("started %d once its webhook-cred resolves, want 1", k.started())
		}
	})
}

// A pull-requests connection with no tracker takes its webhooks on Jam's
// own route, and its signals nudge its watcher: a review read at once, not
// at the next poll.
func TestPRWatcherWebhookWithoutATracker(t *testing.T) {
	k := newPRKit(t)
	r := &countingReader{pullReader: k.w.gh}
	bus := memBus(t)
	lookup := newTrackerLookup(nil, 10*time.Minute)
	conn := jam.Connection{ID: "con_ghacme", Name: "gh-acme", Kind: "github", WebhookCred: "gh-acme-hook", Status: jam.StatusLive}
	secrets := map[string]string{"gh-acme-hook": "s3cret"}
	ws := newPRWatcherSet(nil, nil)
	ws.getConn = func(id ident.ID) (jam.Connection, bool) { return conn, id == conn.ID }
	ws.hook = prWebhook(func(cred string) (string, error) {
		if s, ok := secrets[cred]; ok {
			return s, nil
		}
		return "", errors.New("no such secret")
	}, lookup, slog.New(slog.DiscardHandler))
	ws.open = func(jam.Connection, string) (prReader, error) { return r, nil }
	watchers := prWatchers(k.units, k.st, k.dir, k.ic, bus, lookup.health, 10*time.Minute, nil)
	ws.watcher = func(c jam.Connection, gate *codehost.Gate, prs prReader, projects func() []ident.ID, poll func() time.Duration) loopRunner {
		w := watchers(c, gate, prs, projects, func() time.Duration { return time.Hour }).(*prWatcher)
		w.settle = 20 * time.Millisecond
		return w
	}
	acme := prsBlock(string(k.acme), conn.ID)
	if err := ws.reconcile(t.Context(), []projectTracker{acme}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.reconcile(context.Background(), nil) }()
	waitFor(t, func() bool { return len(k.events()) == 1 }) // the first poll, which records the title

	names := func(name string) (ident.ID, bool) { return conn.ID, name == conn.Name }
	hooks := trackerHooks(lookup, names, bus, "local", slog.New(slog.DiscardHandler))
	f := &hookFixture{handler: withTrackerHooks(http.NotFoundHandler(), hooks)}
	k.gh.AddReview(trackertest.GHReview{ID: 500, Pull: 5, State: "APPROVED", User: trackertest.GHUser{Login: "ann", ID: 7}})
	body := `{"action":"submitted","pull_request":{"number":5,"state":"open","head":{"ref":"x","sha":"abc1234"}},"review":{"state":"approved","submitted_at":"2026-12-28T10:00:00Z"},"repository":{"full_name":"acme/app"}}`
	if code := f.post(trackerHooksPrefix+"gh-acme", body, ghHeaders("wrong", "pull_request_review", body)); code != http.StatusUnauthorized {
		t.Fatalf("a bad signature = %d, want 401", code)
	}
	if code := f.post(trackerHooksPrefix+"gh-acme", body, ghHeaders("s3cret", "pull_request_review", body)); code != http.StatusOK {
		t.Fatalf("the webhook = %d, want 200", code)
	}
	waitFor(t, func() bool { return len(k.entries()) == 1 })
	if n := r.total(); n != 2 {
		t.Fatalf("reads = %v, want the first poll and the signal's", r.reads)
	}
}

// A block that names no tracker reads its gitlab pull-requests connection
// on its gitlab-url.
func TestPRWatcherSetGitLabURL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := newWatcherKit(jam.Connection{ID: "con_gl", Name: "gl", Kind: "gitlab"})
		k.stopOnCleanup(t)
		pt := prsBlock("pid_a", "con_gl")
		pt.config.GitLabURL = "https://gitlab.example.com"
		k.reconcile(t, pt)
		if r, ok := k.byConn()["gl"].prs.(mrReader); !ok || r.WebURL() != "https://gitlab.example.com" || k.urls["gl"] != "https://gitlab.example.com" {
			t.Errorf("gl's client = %T, opened on %q; want one on the block's gitlab-url", k.byConn()["gl"].prs, k.urls["gl"])
		}
	})
}
