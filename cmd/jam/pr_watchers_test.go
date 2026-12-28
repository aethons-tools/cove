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
	"github.com/aethons-tools/cove/internal/codehost/codehosttest"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// watcherKit is a prWatcherSet whose watchers record their starts and run
// until their context ends.
type watcherKit struct {
	s      *prWatcherSet
	gates  *codehost.Gates // the gates the set shares with the connections' other callers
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

func (k *watcherKit) reconcile(t *testing.T, pts ...projectBlock) {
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

// prsBlock is project's block that reads pull requests with connection
// conn.
func prsBlock(project string, conn ident.ID) projectBlock {
	return projectBlock{project: project, config: jam.ProjectRequisitioner{Role: "impl", MaxConcurrent: 1, PullRequests: conn}}
}

// A block's pull-requests connection runs a PR watcher on a client of its
// own, for the projects that read pull requests with it; a block that
// names none runs none; a watcher stops when no block reads pull requests
// with its connection.
func TestPRWatcherSetFollowsBlocks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := newWatcherKit(jam.Connection{ID: "con_gh", Name: "gh", Kind: "github"}, jam.Connection{ID: "con_repo", Name: "repo", Kind: "github"})
		k.stopOnCleanup(t)
		repo := prsBlock("pid_r", "con_repo")
		a := prsBlock("pid_a", "con_gh")
		none := projectBlock{project: "pid_n", config: jam.ProjectRequisitioner{Role: "impl"}}
		k.reconcile(t, repo, a, none)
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
			t.Errorf("gh's watcher = %+v", p)
		}
		// Each watcher waits on its connection's gate, the one the
		// connection's other callers share.
		for name, id := range map[string]string{"repo": "con_repo", "gh": "con_gh"} {
			if g := by[name].gate; g == nil || g != k.gates.For(id) {
				t.Errorf("the %s watcher's gate = %p, want the shared gate %p", name, g, k.gates.For(id))
			}
		}
		// Another project on gh: the same watcher reads both.
		other := prsBlock("pid_b", "con_gh")
		k.reconcile(t, repo, a, other)
		if k.started() != 2 || len(k.opened) != 2 || !slices.Equal(by["gh"].projects(), []ident.ID{"pid_a", "pid_b"}) {
			t.Errorf("a second project restarted or reopened: %d starts, opened %v, projects %v", k.started(), k.opened, by["gh"].projects())
		}
		// The blocks drop gh: that watcher stops, and the repo's runs on.
		a.config.PullRequests = ""
		k.reconcile(t, repo, a)
		if by["gh"].ctx.Err() == nil || by["repo"].ctx.Err() != nil {
			t.Errorf("after pull-requests is dropped: gh ended %v, repo ended %v", by["gh"].ctx.Err() != nil, by["repo"].ctx.Err() != nil)
		}
	})
}

// A tracker block's connection runs no PR watcher: only a block's
// pull-requests connection does.
func TestPRWatcherSetIgnoresATrackerConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := newWatcherKit(jam.Connection{ID: "con_repo", Name: "repo", Kind: "github"})
		k.stopOnCleanup(t)
		k.reconcile(t, projectBlock{project: "pid_r", config: jam.ProjectRequisitioner{Role: "impl", Connection: "con_repo", GitHub: &jam.GitHubBlock{Repo: "acme/app"}}})
		if k.started() != 0 || len(k.opened) != 0 {
			t.Fatalf("started %d, opened %v; want none", k.started(), k.opened)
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

// A gitlab connection's watcher is opened on its blocks' gitlab-url, else
// on gitlab.com; a change of that URL reopens it.
func TestPRWatcherSetGitLab(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := newWatcherKit(jam.Connection{ID: "con_gl", Name: "gl", Kind: "gitlab"}, jam.Connection{ID: "con_gl2", Name: "gl2", Kind: "gitlab"})
		k.stopOnCleanup(t)
		board := prsBlock("pid_b", "con_gl")
		board.config.GitLabURL = "https://gitlab.example.com"
		k.reconcile(t, board, prsBlock("pid_a", "con_gl2"))
		by := k.byConn()
		if r, ok := by["gl"].prs.(mrReader); !ok || r.WebURL() != "https://gitlab.example.com" || k.urls["gl"] != "https://gitlab.example.com" || !slices.Equal(by["gl"].projects(), []ident.ID{"pid_b"}) {
			t.Errorf("gl's watcher = %+v, opened on %q; want a client on its block's gitlab-url", by["gl"], k.urls["gl"])
		}
		if r, ok := by["gl2"].prs.(mrReader); !ok || r.WebURL() != "https://gitlab.com" || k.urls["gl2"] != "" {
			t.Errorf("gl2's client = %T, opened on %q; want a merge request reader on gitlab.com", by["gl2"].prs, k.urls["gl2"])
		}
		// A block on gl2 that names its gitlab-url: reopened on it.
		other := prsBlock("pid_c", "con_gl2")
		other.config.GitLabURL = "https://gitlab.example.com"
		k.reconcile(t, board, prsBlock("pid_a", "con_gl2"), other)
		if k.urls["gl2"] != "https://gitlab.example.com" || by["gl2"].ctx.Err() == nil {
			t.Errorf("gl2 opened on %q, first ended %v; want reopened on the block's gitlab-url", k.urls["gl2"], by["gl2"].ctx.Err() != nil)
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
		if err := k.s.reconcile(t.Context(), []projectBlock{prsBlock("pid_a", "con_gh")}); !errors.Is(err, hookErr) {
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

// A pull-requests connection takes its webhooks on Jam's own route, and its signals nudge its watcher: a review read at once, not
// at the next poll.
func TestPRWatcherWebhook(t *testing.T) {
	k := newPRKit(t)
	r := &countingReader{pullReader: k.w.gh}
	bus := memBus(t)
	signals := newConnSignals()
	conn := jam.Connection{ID: "con_ghacme", Name: "gh-acme", Kind: "github", WebhookCred: "gh-acme-hook", Status: jam.StatusLive}
	secrets := map[string]string{"gh-acme-hook": "s3cret"}
	ws := newPRWatcherSet(nil, nil)
	ws.getConn = func(id ident.ID) (jam.Connection, bool) { return conn, id == conn.ID }
	ws.hook = prWebhook(func(cred string) (string, error) {
		if s, ok := secrets[cred]; ok {
			return s, nil
		}
		return "", errors.New("no such secret")
	}, signals, slog.New(slog.DiscardHandler))
	ws.open = func(jam.Connection, string) (prReader, error) { return r, nil }
	watchers := prWatchers(k.units, k.st, k.dir, k.ic, bus, signals.health, 10*time.Minute, nil)
	ws.watcher = func(c jam.Connection, gate *codehost.Gate, prs prReader, projects func() []ident.ID, poll func() time.Duration) loopRunner {
		w := watchers(c, gate, prs, projects, func() time.Duration { return time.Hour }).(*prWatcher)
		w.settle = 20 * time.Millisecond
		return w
	}
	acme := prsBlock(string(k.acme), conn.ID)
	if err := ws.reconcile(t.Context(), []projectBlock{acme}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.reconcile(context.Background(), nil) }()
	waitFor(t, func() bool { return len(k.events()) == 1 }) // the first poll, which records the title

	names := func(name string) (ident.ID, bool) { return conn.ID, name == conn.Name }
	hooks := trackerHooks(signals, names, bus, "local", slog.New(slog.DiscardHandler))
	f := &hookFixture{handler: withTrackerHooks(http.NotFoundHandler(), hooks)}
	k.gh.AddReview(codehosttest.GHReview{ID: 500, Pull: 5, State: "APPROVED", User: codehosttest.GHUser{Login: "ann", ID: 7}})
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
