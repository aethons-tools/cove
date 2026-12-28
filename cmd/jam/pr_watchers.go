package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/codehost"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/tracker"
)

// prWatcherSet runs one PR watcher per github or gitlab connection that
// some project's requisitioner block names as its pull-requests (the
// architecture book's pr-watcher.md), on a client of its own, whether or
// not a tracker adapter runs on the connection. Until a project's cutover,
// a block without pull-requests whose tracker is GitHub's or GitLab's reads
// pull requests with its tracker's connection, as before.
//
// reconcile keeps it in step with the blocks, running and draining: a
// connection's watcher starts when a block first names it, and stops when
// no block names it and the last ticket session of a block that named it
// has ended (requisitioner-config.md#how-a-change-applies). The watcher
// follows its connection's signals itself (prWatcher.Run).
type prWatcherSet struct {
	gates   *codehost.Gates                       // each connection's rate-limit gate, shared with its other callers
	getConn func(ident.ID) (jam.Connection, bool) // a pull-requests connection, by id
	// hook registers conn's webhook secret, when it names one, for Jam's
	// own route (pr-watcher.md#webhooks); nil: none.
	hook func(conn jam.Connection) error
	// open opens conn's GitHub or GitLab client, a gitlab one on the
	// instance at gitlabURL ("": gitlab.com).
	open func(conn jam.Connection, gitlabURL string) (prReader, error)
	// watcher makes conn's PR watcher, reading with prs.
	watcher func(conn jam.Connection, gate *codehost.Gate, prs prReader, projects func() []ident.ID, poll func() time.Duration) loopRunner
	log     *slog.Logger
	// runLoop runs a watcher until ctx ends (r.Run; a test's stand-in).
	runLoop func(ctx context.Context, r loopRunner)

	mu      sync.Mutex
	running map[ident.ID]*connWatcher // by connection id
	warned  map[string]bool           // the warnings wants logged, so each is logged once
}

// connWatcher is one connection's PR watcher as prWatcherSet runs it.
type connWatcher struct {
	conn      jam.Connection
	gitlabURL string
	prs       prReader

	mu       sync.Mutex
	projects []ident.ID      // the projects that read pull requests with it
	polls    []time.Duration // their blocks' poll-intervals

	cancel context.CancelFunc
	done   *sync.WaitGroup
}

// prWant is what the blocks ask of one connection's PR watcher.
type prWant struct {
	conn      jam.Connection
	gitlabURL string // the gitlab.url of the blocks whose GitLab tracker is on it ("": gitlab.com)
	projects  []ident.ID
	polls     []time.Duration
}

// newPRWatcherSet returns the PR watchers over the connections' gates
// (nil: gates of their own).
func newPRWatcherSet(gates *codehost.Gates, log *slog.Logger) *prWatcherSet {
	if gates == nil {
		gates = &codehost.Gates{}
	}
	return &prWatcherSet{
		gates: gates, log: cmp.Or(log, slog.New(slog.DiscardHandler)), running: map[ident.ID]*connWatcher{},
		runLoop: func(ctx context.Context, r loopRunner) { r.Run(ctx) },
	}
}

// reconcile brings the running watchers in step with pts, the running
// requisitioner blocks and the draining ones. It returns the errors of the
// connections whose watcher it couldn't start; it tries them again on the
// next reconcile.
func (s *prWatcherSet) reconcile(ctx context.Context, pts []projectTracker) error {
	want := s.wants(pts)
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, w := range s.running {
		if pw, ok := want[id]; ok && pw.gitlabURL == w.gitlabURL {
			continue
		}
		delete(s.running, id)
		w.stop()
		s.log.Info("pr watcher: stopped (no block reads pull requests with its connection)", "connection", w.conn.Name)
	}
	var errs []error
	for _, id := range slices.Sorted(maps.Keys(want)) {
		pw := want[id]
		if w := s.running[id]; w != nil {
			w.set(pw)
			continue
		}
		w, err := s.start(ctx, pw)
		if err != nil {
			errs = append(errs, fmt.Errorf("connection %s: pull requests: %w", pw.conn.Name, err))
			continue
		}
		s.running[id] = w
	}
	return errors.Join(errs...)
}

// wants is what pts ask of each connection's PR watcher, by connection id:
// a block's pull-requests connection, else its GitHub or GitLab tracker's.
func (s *prWatcherSet) wants(pts []projectTracker) map[ident.ID]*prWant {
	want := map[ident.ID]*prWant{}
	urls := map[ident.ID]string{} // each connection's GitLab trackers' gitlab.url
	add := func(c jam.Connection, pt projectTracker) {
		w := want[c.ID]
		if w == nil {
			w = &prWant{conn: c}
			want[c.ID] = w
		}
		w.projects, w.polls = append(w.projects, ident.ID(pt.project)), append(w.polls, pt.config.Poll())
	}
	// The running blocks before the draining ones, as the adapters order them.
	pts = slices.Clone(pts)
	slices.SortFunc(pts, func(a, b projectTracker) int {
		return cmp.Or(cmp.Compare(boolRank(a.draining), boolRank(b.draining)), strings.Compare(a.project, b.project))
	})
	for _, pt := range pts {
		if g := pt.config.GitLab; g != nil && pt.conn.ID != "" {
			if _, ok := urls[pt.conn.ID]; !ok {
				urls[pt.conn.ID] = g.BaseURL() // the blocks on a connection agree on it
			}
		}
		if u := pt.config.GitLabURL; u != "" && !pt.config.NamesTracker() {
			if _, ok := urls[pt.config.PullRequests]; !ok {
				urls[pt.config.PullRequests] = u // a block with no tracker names its pull-requests connection's instance
			}
		}
		switch {
		case pt.config.PullRequests != "":
			c, ok := s.connection(pt.config.PullRequests)
			if !ok {
				s.warnOnce("pr watcher: the block's pull-requests connection is not in Jam; its pull requests aren't read", "project", pt.project, "connection", pt.config.PullRequests)
				continue
			}
			if c.Kind != tracker.KindGitHub && c.Kind != tracker.KindGitLab {
				s.warnOnce("pr watcher: no PR watcher for the block's pull-requests connection's kind; its pull requests aren't read", "project", pt.project, "connection", c.Name, "kind", c.Kind)
				continue
			}
			add(c, pt)
		case pt.conn.ID != "" && (pt.config.GitHub != nil || pt.config.GitLab != nil):
			add(pt.conn, pt)
		}
	}
	for id, w := range want {
		w.gitlabURL = urls[id]
	}
	return want
}

func (s *prWatcherSet) connection(id ident.ID) (jam.Connection, bool) {
	if s.getConn == nil {
		return jam.Connection{}, false
	}
	c, ok := s.getConn(id)
	return c, ok && c.Status == jam.StatusLive
}

// warnOnce logs a warning the first time wants finds it.
func (s *prWatcherSet) warnOnce(msg string, args ...any) {
	key := fmt.Sprint(msg, args)
	if s.warned == nil {
		s.warned = map[string]bool{}
	}
	if !s.warned[key] {
		s.warned[key] = true
		s.log.Warn(msg, args...)
	}
}

// start registers pw's connection's webhook secret, opens its client, and
// starts its watcher.
func (s *prWatcherSet) start(ctx context.Context, pw *prWant) (*connWatcher, error) {
	if s.open == nil || s.watcher == nil {
		return nil, errors.New("no pull request client")
	}
	if s.hook != nil {
		if err := s.hook(pw.conn); err != nil {
			return nil, err
		}
	}
	prs, err := s.open(pw.conn, pw.gitlabURL)
	if err != nil {
		return nil, err
	}
	w := &connWatcher{conn: pw.conn, gitlabURL: pw.gitlabURL, prs: prs}
	w.set(pw)
	r := s.watcher(pw.conn, s.gates.For(string(pw.conn.ID)), prs, w.projectIDs, func() time.Duration { return shortest(w.pollIntervals()) })
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	w.cancel, w.done = cancel, &sync.WaitGroup{}
	w.done.Go(func() { s.runLoop(runCtx, r) })
	s.log.Info("pr watcher: started", "connection", pw.conn.Name, "projects", len(pw.projects))
	return w, nil
}

// prWebhook is serve's prWatcherSet.hook: it resolves a connection's
// webhook-cred with resolve and holds the secret in l, which checks the
// webhooks to Jam's own route with it (pr-watcher.md#webhooks), with or
// without a tracker on the connection. A connection without a webhook-cred
// takes none.
func prWebhook(resolve func(cred string) (string, error), l *trackerLookup, log *slog.Logger) func(jam.Connection) error {
	return func(c jam.Connection) error {
		if c.WebhookCred == "" {
			return nil
		}
		secret, err := resolve(c.WebhookCred)
		if err == nil {
			err = l.setWebhook(c.ID, c.Kind, []byte(secret))
		}
		if err != nil {
			return fmt.Errorf("webhook-cred: %w", err)
		}
		log.Info("pr watcher: webhooks on", "connection", c.Name, "route", trackerHooksPrefix+c.Name)
		return nil
	}
}

// stop stops w and waits until it has.
func (w *connWatcher) stop() {
	w.cancel()
	w.done.Wait()
}

// set holds pw's projects and poll-intervals as w's.
func (w *connWatcher) set(pw *prWant) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.projects, w.polls = slices.Clone(pw.projects), slices.Clone(pw.polls)
}

func (w *connWatcher) projectIDs() []ident.ID {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.projects)
}

func (w *connWatcher) pollIntervals() []time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.polls)
}
