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

	"github.com/aethons-tools/cove/internal/dispatch/gitlabissues"
	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/kit"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/tracker"
	"github.com/aethons-tools/cove/internal/unitsync"
)

// adapterSet runs one tracker adapter per connection that some project's
// requisitioner block names, as its tracker or as its pull-requests
// (metafore/books/architecture/usage/jam/tracker-adapters.md, as request
// COV-719 states it). A tracker connection's adapter imports its scopes
// into units (unitsync.Engine) and pushes the outbox (unitsync.Outbox); a
// github or gitlab connection's also runs the PR watcher, its pull request
// side.
// Every call on a connection goes through the connection's rate-limit gate.
//
// reconcile keeps it in step with the running blocks: it starts a
// connection's adapter when a block first names it, resyncs a connection
// whose blocks' scopes changed, and stops one no block names any longer,
// after one last resync.
type adapterSet struct {
	units   jam.UnitStore
	outbox  jam.UnitOutbox
	cursors unitsync.CursorStore
	gates   *tracker.Gates
	health  *signal.Health // each connection's signal health, by name; nil: never healthy
	// backstop is runtime.dispatch.backstop-interval: the poll interval
	// while a connection's signals are healthy.
	backstop time.Duration
	resync   time.Duration                         // runtime.dispatch.resync-interval; 0: the default
	workLog  unitsync.WorkLogPoster                // the outbox's failure entries; nil: none
	getConn  func(ident.ID) (jam.Connection, bool) // a pull-requests connection, by id
	// openPRs opens a pull-requests connection's GitHub or GitLab client,
	// a gitlab one on the instance at gitlabURL ("": gitlab.com).
	openPRs func(conn jam.Connection, gitlabURL string) (prReader, error)
	// prWatcher makes a github or gitlab connection's PR watcher; nil: none runs.
	prWatcher func(conn jam.Connection, gate *tracker.Gate, prs prReader, projects func() []ident.ID, poll func() time.Duration) loopRunner
	log       *slog.Logger
	// runLoop runs an import, an outbox or a PR watcher until ctx ends
	// (r.Run; a test's no-op, driving their passes by hand).
	runLoop func(ctx context.Context, r loopRunner)

	mu      sync.Mutex
	running map[ident.ID]*connAdapter // by connection id
	retired sync.WaitGroup            // last resyncs under way
	// retiring is each connection's last resync, closed once it is done:
	// an import that starts again on the connection waits for it, so a
	// stale last resync can't mark the new import's units out of scope.
	retiring map[ident.ID]chan struct{}
	warned   map[string]bool // the warnings wants logged, so each is logged once
}

// lastResyncTimeout bounds a connection's last resync: an import that
// starts again on the connection waits for it.
const lastResyncTimeout = 10 * time.Minute

// loopRunner is something that runs until its context ends.
type loopRunner interface{ Run(ctx context.Context) }

// connAdapter is one connection's adapter as adapterSet runs it.
type connAdapter struct {
	conn    jam.Connection
	gate    *tracker.Gate
	adapter *scopedAdapter
	engine  *unitsync.Engine // nil: no block reads issues from the connection
	outbox  *unitsync.Outbox // with engine
	prs     prReader         // the PR watcher's client; nil: none runs

	mu         sync.Mutex
	projects   []unitsync.Project // the projects whose blocks read issues from it, with their scopes
	polls      []time.Duration    // those blocks' poll-intervals
	prProjects []ident.ID         // the projects that read pull requests with it
	prPolls    []time.Duration    // their blocks' poll-intervals

	runCtx       context.Context    // ends when the adapter stops
	cancel       context.CancelFunc // ends runCtx
	importCancel context.CancelFunc // ends engine and outbox
	importDone   *sync.WaitGroup
	prCancel     context.CancelFunc // ends the PR watcher
	prDone       *sync.WaitGroup
}

// newAdapterSet returns the adapters over units, its outbox, and the
// connections' cursors and gates (nil: gates of their own).
func newAdapterSet(units jam.UnitStore, outbox jam.UnitOutbox, cursors unitsync.CursorStore, gates *tracker.Gates, log *slog.Logger) *adapterSet {
	if gates == nil {
		gates = &tracker.Gates{}
	}
	return &adapterSet{
		units: units, outbox: outbox, cursors: cursors, gates: gates,
		log: cmp.Or(log, slog.New(slog.DiscardHandler)), running: map[ident.ID]*connAdapter{},
		runLoop: func(ctx context.Context, r loopRunner) { r.Run(ctx) },
	}
}

// connWant is what the running blocks ask of one connection.
type connWant struct {
	conn       jam.Connection
	scopes     map[string]tracker.Adapter // by scope, lower-cased
	scopeNames map[string]string          // the scope as its block names it, by lower-cased scope
	blocks     map[string]projectTracker  // the block whose client reads the scope, by lower-cased scope
	projects   []unitsync.Project
	polls      []time.Duration
	prs        prReader
	gitlabURL  string // the gitlab.url of the blocks whose GitLab tracker it is
	prProjects []ident.ID
	prPolls    []time.Duration
	err        error // its PR client didn't open
}

// reconcile brings the running adapters in step with pts, the trackers of
// the running requisitioner blocks, and of the removed ones whose ticket
// sessions still run (draining): their reports and blocks are still pushed,
// and their pull requests watched, until the last of them ends. It returns the errors of
// the connections it couldn't start the PR watcher of; their adapters run
// without it.
func (s *adapterSet) reconcile(ctx context.Context, pts []projectTracker) error {
	want := s.wants(pts)
	s.mu.Lock()
	defer s.mu.Unlock()
	var errs []error
	for id, a := range s.running {
		if _, ok := want[id]; ok {
			continue
		}
		delete(s.running, id)
		s.stop(a)
	}
	for _, id := range slices.Sorted(maps.Keys(want)) {
		w := want[id]
		if w.err != nil {
			errs = append(errs, w.err)
		}
		a := s.running[id]
		if a == nil {
			s.running[id] = s.start(ctx, w)
			continue
		}
		s.update(a, w)
	}
	return errors.Join(errs...)
}

// wants is what pts ask of each connection, by connection id.
func (s *adapterSet) wants(pts []projectTracker) map[ident.ID]*connWant {
	want := map[ident.ID]*connWant{}
	of := func(c jam.Connection) *connWant {
		w := want[c.ID]
		if w == nil {
			w = &connWant{conn: c, scopes: map[string]tracker.Adapter{}, scopeNames: map[string]string{}, blocks: map[string]projectTracker{}}
			want[c.ID] = w
		}
		return w
	}
	// The running blocks before the draining ones, so a scope's client and
	// place are a running block's whenever one reads it.
	slices.SortFunc(pts, func(a, b projectTracker) int {
		return cmp.Or(cmp.Compare(boolRank(a.draining), boolRank(b.draining)), strings.Compare(a.project, b.project))
	})
	for _, pt := range pts {
		if pt.tracker == nil || pt.conn.ID == "" {
			continue
		}
		w := of(pt.conn)
		if g := pt.config.GitLab; g != nil && w.gitlabURL == "" {
			w.gitlabURL = g.BaseURL() // the blocks on a connection agree on it
		}
		scope := ownTeam(pt.config)
		first, held := w.blocks[strings.ToLower(scope)]
		if held {
			if trackerStates(first.config) != trackerStates(pt.config) {
				// One client reads a scope: the first block's, with its states.
				s.warnOnce("tracker adapter: two blocks read one scope with different states; the first block's are used", "scope", scope, "project", first.project, "ignored", pt.project)
			}
		} else {
			if a, ok := adapterOf(pt.tracker, s.gates.For(string(pt.conn.ID))); ok {
				w.scopes[strings.ToLower(scope)], w.scopeNames[strings.ToLower(scope)] = a, scope
				w.blocks[strings.ToLower(scope)] = pt
			} else {
				s.warnOnce("tracker adapter: the project's tracker client isn't an adapter; its issues aren't read", "project", pt.project, "connection", pt.conn.Name)
				continue
			}
		}
		// A draining block's scope keeps the units already in its project,
		// and only while no running block reads it: a scope another
		// project's block took over moves its units there at once. It is
		// never where a moved or new unit lands. Its client still pushes
		// their rows.
		if !pt.draining || !held || first.draining {
			w.projects = append(w.projects, unitsync.Project{ID: ident.ID(pt.project), Scope: scope, Keeps: pt.draining})
			w.polls = append(w.polls, pt.config.Poll())
		}
		// The PR watcher: on the block's pull-requests connection, else on a
		// github or gitlab tracker's own.
		switch {
		case pt.config.PullRequests != "":
			c, ok := s.connection(pt.config.PullRequests)
			if !ok {
				s.warnOnce("tracker adapter: the block's pull-requests connection is not in Jam; its pull requests aren't read", "project", pt.project, "connection", pt.config.PullRequests)
				continue
			}
			if c.Kind != tracker.KindGitHub && c.Kind != tracker.KindGitLab {
				s.warnOnce("tracker adapter: no PR watcher for the block's pull-requests connection's kind; its pull requests aren't read", "project", pt.project, "connection", c.Name, "kind", c.Kind)
				continue
			}
			pw := of(c)
			pw.prProjects, pw.prPolls = append(pw.prProjects, ident.ID(pt.project)), append(pw.prPolls, pt.config.Poll())
		case pt.config.TrackerKind() == tracker.KindGitHub || pt.config.TrackerKind() == tracker.KindGitLab:
			if r, ok := ownPRReader(pt.tracker); ok && w.prs == nil {
				w.prs = r
			}
			w.prProjects, w.prPolls = append(w.prProjects, ident.ID(pt.project)), append(w.prPolls, pt.config.Poll())
		}
	}
	for _, w := range want {
		if len(w.prProjects) == 0 || w.prs != nil {
			continue
		}
		if s.openPRs == nil {
			w.err = fmt.Errorf("connection %s: no pull request client", w.conn.Name)
			continue
		}
		if a := s.runningAdapter(w.conn.ID); a != nil && a.prs != nil {
			w.prs = a.prs // already open
			continue
		}
		gh, err := s.openPRs(w.conn, w.gitlabURL)
		if err != nil {
			w.err = fmt.Errorf("connection %s: pull requests: %w", w.conn.Name, err)
			continue
		}
		if g, ok := gh.(interface{ SetGate(*tracker.Gate) }); ok {
			g.SetGate(s.gates.For(string(w.conn.ID)))
		}
		w.prs = gh
	}
	return want
}

// warnOnce logs a warning the first time wants finds it.
func (s *adapterSet) warnOnce(msg string, args ...any) {
	key := fmt.Sprint(msg, args)
	if s.warned == nil {
		s.warned = map[string]bool{}
	}
	if !s.warned[key] {
		s.warned[key] = true
		s.log.Warn(msg, args...)
	}
}

func (s *adapterSet) runningAdapter(id ident.ID) *connAdapter {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running[id]
}

func (s *adapterSet) connection(id ident.ID) (jam.Connection, bool) {
	if s.getConn == nil {
		return jam.Connection{}, false
	}
	c, ok := s.getConn(id)
	return c, ok && c.Status == jam.StatusLive
}

// start starts w's connection's adapter: its import, outbox and PR
// watcher, as w asks for them.
func (s *adapterSet) start(ctx context.Context, w *connWant) *connAdapter {
	a := &connAdapter{conn: w.conn, gate: s.gates.For(string(w.conn.ID)), adapter: &scopedAdapter{}}
	a.set(w)
	a.runCtx, a.cancel = context.WithCancel(context.WithoutCancel(ctx))
	if len(w.scopes) > 0 {
		s.startImport(a)
	}
	s.startPRs(a, w.prs)
	s.log.Info("tracker adapter: started", "connection", w.conn.Name, "scopes", len(w.scopes), "pull-requests", a.prs != nil)
	return a
}

// engineConfig is the import config of a's connection, reading through
// adapter the projects that projects gives.
func (s *adapterSet) engineConfig(a *connAdapter, adapter tracker.Adapter, projects func() []unitsync.Project) unitsync.Config {
	return unitsync.Config{
		Connection: string(a.conn.ID), Adapter: adapter, Units: s.units, Cursors: s.cursors,
		Projects: projects, PollInterval: func() time.Duration { return s.interval(a.conn.Name, a.importPolls()) },
		ResyncInterval: s.resync, Log: s.log,
	}
}

// startImport starts a's import and outbox.
func (s *adapterSet) startImport(a *connAdapter) {
	conn := string(a.conn.ID)
	a.engine = unitsync.New(s.engineConfig(a, a.adapter, a.importProjects))
	a.outbox = unitsync.NewOutbox(conn, a.adapter, s.units, s.outbox, a.gate, s.workLog, s.log)
	ctx, cancel := context.WithCancel(a.runCtx)
	wg := &sync.WaitGroup{}
	engine, outbox, last := a.engine, a.outbox, s.retiring[a.conn.ID]
	run := func(r loopRunner) {
		if last != nil {
			select {
			case <-last:
			case <-ctx.Done():
				return
			}
		}
		s.runLoop(ctx, r)
	}
	wg.Go(func() { run(engine) })
	wg.Go(func() { run(outbox) })
	a.importCancel, a.importDone = cancel, wg
}

// stopImport stops a's import and outbox, then runs the import's last
// resync in the background: through the clients a reads now, with no
// project on the connection, so the place rules mark each unit no other
// connection's adapter holds out of scope (tracker-adapters.md#the-resync).
// Call it before a's clients change.
func (s *adapterSet) stopImport(a *connAdapter) {
	if a.engine == nil {
		return
	}
	a.importCancel()
	clients := &scopedAdapter{}
	clients.set(a.adapter.scopes())
	last := unitsync.New(s.engineConfig(a, clients, func() []unitsync.Project { return nil }))
	done, conn := a.importDone, a.conn.Name
	a.engine, a.outbox, a.importCancel, a.importDone = nil, nil, nil, nil
	retired := make(chan struct{})
	if s.retiring == nil {
		s.retiring = map[ident.ID]chan struct{}{}
	}
	s.retiring[a.conn.ID] = retired
	s.retired.Go(func() {
		defer close(retired)
		done.Wait()
		ctx, cancel := context.WithTimeout(context.Background(), lastResyncTimeout)
		defer cancel()
		if err := last.Retire(ctx); err != nil {
			s.log.Warn("tracker adapter: last resync failed", "connection", conn, "err", err)
		}
	})
}

// stopPRs stops a's PR watcher and waits until it has.
func (a *connAdapter) stopPRs() {
	if a.prCancel == nil {
		return
	}
	a.prCancel()
	a.prDone.Wait()
	a.prCancel, a.prDone = nil, nil
}

// ownPRReader is a tracker's client as its PR watcher's: a GitHub client
// reads pull requests, a GitLab one merge requests on its instance.
func ownPRReader(trk tracker.Tracker) (prReader, bool) {
	switch r := trk.(type) {
	case pullReader:
		return r, true
	case mrReader:
		return r, true
	}
	return nil, false
}

// startPRs starts a's PR watcher on gh, when there is one to run.
func (s *adapterSet) startPRs(a *connAdapter, gh prReader) {
	a.prs = gh
	if gh == nil || s.prWatcher == nil || len(a.prProjectIDs()) == 0 {
		a.prs = nil
		return
	}
	w := s.prWatcher(a.conn, a.gate, gh, a.prProjectIDs, func() time.Duration { return shortest(a.prPollIntervals()) })
	prCtx, cancel := context.WithCancel(a.runCtx)
	wg := &sync.WaitGroup{}
	wg.Go(func() { s.runLoop(prCtx, w) })
	a.prCancel, a.prDone = cancel, wg
}

// update brings a running adapter in step with w: its scopes' clients and
// projects, a resync when a block's scope changed, and its PR watcher.
func (s *adapterSet) update(a *connAdapter, w *connWant) {
	before := a.importProjects()
	if a.engine != nil && len(w.scopes) == 0 {
		// No block reads issues from the connection any longer: the import
		// stops after one last resync, through the clients it read with;
		// the PR watcher runs on.
		s.stopImport(a)
	}
	a.set(w)
	switch {
	case a.engine == nil && len(w.scopes) > 0:
		s.startImport(a) // it resyncs as it starts
	case a.engine != nil && !sameProjects(before, a.importProjects()):
		a.engine.ScopeChanged()
	}
	if a.prs != w.prs || a.prs == nil && len(w.prProjects) > 0 {
		a.stopPRs()
		s.startPRs(a, w.prs)
	}
}

// stop stops a (no block names its connection any longer): its PR watcher
// at once, its import after one last resync of its units.
func (s *adapterSet) stop(a *connAdapter) {
	a.stopPRs()
	s.stopImport(a)
	a.cancel()
	s.log.Info("tracker adapter: stopped (no block names its connection)", "connection", a.conn.Name)
}

// interval is a connection's poll interval: the backstop while its signals
// are healthy, else the shortest of polls.
func (s *adapterSet) interval(conn string, polls []time.Duration) time.Duration {
	if s.health != nil && s.backstop > 0 && s.health.Healthy(conn, s.backstop) {
		return s.backstop
	}
	return shortest(polls)
}

// shortest is the shortest of ds that is set; a minute when none is.
func shortest(ds []time.Duration) time.Duration {
	var out time.Duration
	for _, d := range ds {
		if d > 0 && (out == 0 || d < out) {
			out = d
		}
	}
	return cmp.Or(out, time.Minute)
}

// nudge has the adapter of the connection named conn read its changes at
// once: a webhook signal arrived on it.
func (s *adapterSet) nudge(conn string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.running {
		if a.conn.Name == conn && a.engine != nil {
			a.engine.Nudge()
		}
	}
}

// pushNow has every outbox look at its rows at once: an append added rows,
// or a unit came back.
func (s *adapterSet) pushNow() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.running {
		if a.outbox != nil {
			a.outbox.Nudge()
		}
	}
}

// adapterSignals are the signals an adapterSet follows: its connections'
// webhooks, and the units' appends.
var adapterSignals = signal.Filter{Sources: []signal.Source{signal.SourceGitHub, signal.SourceLinear, signal.SourceGitLab, signal.SourceUnit}}

// follow takes bus's signals until ctx ends: a tracker signal nudges its
// connection's adapter, and a unit signal whose event adds outbox rows, or
// brings a unit back, has the outboxes push at once.
func (s *adapterSet) follow(ctx context.Context, bus signal.Bus) {
	ch, cancel := bus.Subscribe(adapterSignals)
	go func() {
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case sig, ok := <-ch:
				if !ok {
					return
				}
				switch {
				case sig.Unit != nil:
					if pushes(jam.UnitEventKind(sig.Unit.Kind)) {
						s.pushNow()
					}
				case sig.Connection != "":
					s.nudge(sig.Connection)
				}
			}
		}
	}()
}

// pushes reports whether an append whose last event is of kind may have
// rows for the outbox to push: the events that add rows, and issue.back,
// which releases a unit's held rows.
func pushes(kind jam.UnitEventKind) bool {
	switch kind {
	case jam.KindUnitClaimed, jam.KindRaiseFailed, jam.KindUnitReported, jam.KindUnitBlocked, jam.KindIssueBack:
		return true
	}
	return false
}

// commenter is the adapter that reads the issue comments of project's
// units for a raise's brief (dispatcher.Commenter): its block's tracker
// connection's.
func (s *adapterSet) commenter(conn ident.ID) commenterFunc {
	return func(ctx context.Context, key string) ([]scheduler.Comment, error) {
		a := s.runningAdapter(conn)
		if a == nil {
			return nil, fmt.Errorf("connection %s has no tracker adapter running", conn)
		}
		return a.adapter.Comments(ctx, key)
	}
}

// commenterFunc is a function as a dispatcher.Commenter.
type commenterFunc func(ctx context.Context, key string) ([]scheduler.Comment, error)

func (f commenterFunc) Comments(ctx context.Context, key string) ([]scheduler.Comment, error) {
	return f(ctx, key)
}

// set holds w's scopes' clients and projects as a's.
func (a *connAdapter) set(w *connWant) {
	clients := make([]scopeClient, 0, len(w.scopes))
	for _, k := range slices.Sorted(maps.Keys(w.scopes)) {
		clients = append(clients, scopeClient{scope: w.scopeNames[k], adapter: w.scopes[k]})
	}
	a.adapter.set(clients)
	a.mu.Lock()
	a.projects, a.polls = slices.Clone(w.projects), slices.Clone(w.polls)
	a.prProjects, a.prPolls = slices.Clone(w.prProjects), slices.Clone(w.prPolls)
	a.mu.Unlock()
}

func (a *connAdapter) importProjects() []unitsync.Project {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.projects)
}

func (a *connAdapter) importPolls() []time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.polls)
}

func (a *connAdapter) prProjectIDs() []ident.ID {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.prProjects)
}

func (a *connAdapter) prPollIntervals() []time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.prPolls)
}

// sameProjects reports whether a and b hold the same projects with the
// same scopes and Keeps, in any order.
func sameProjects(a, b []unitsync.Project) bool {
	key := func(ps []unitsync.Project) []string {
		out := make([]string, len(ps))
		for i, p := range ps {
			out[i] = fmt.Sprintf("%s %s %t", p.ID, p.Scope, p.Keeps)
		}
		slices.Sort(out)
		return out
	}
	return slices.Equal(key(a), key(b))
}

// boolRank orders false before true.
func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

// trackerStates is a block's state map: what its scope's client maps a
// tracker state to a status with.
func trackerStates(r jam.ProjectRequisitioner) kit.StateMap {
	switch {
	case r.Linear != nil:
		return r.Linear.States
	case r.GitHub != nil:
		return r.GitHub.States
	case r.GitLab != nil:
		return r.GitLab.States
	}
	return kit.StateMap{}
}

// adapterOf is a project's tracker client as its connection's adapter for
// its scope: a GitLab client's adapter calls through gate; a Linear or
// GitHub client's has the gate gateTracker set when it was opened.
func adapterOf(trk tracker.Tracker, gate *tracker.Gate) (tracker.Adapter, bool) {
	if c, ok := trk.(*gitlabissues.Client); ok {
		return c.Adapter(gate), true
	}
	a, ok := trk.(tracker.Adapter)
	return a, ok
}

// gateTracker has a newly opened tracker client make its calls through
// its connection's gate, which every caller on the connection shares.
func gateTracker(trk tracker.Tracker, gate *tracker.Gate) {
	if g, ok := trk.(interface{ SetGate(*tracker.Gate) }); ok {
		g.SetGate(gate)
	}
}

// scopeClient is one scope's client on a connection.
type scopeClient struct {
	scope   string // the Linear team key, the GitHub repo, or the GitLab project
	adapter tracker.Adapter
}

// scopedAdapter is a connection's tracker.Adapter over the clients of its
// scopes: the connection's blocks can name different teams, repos or
// projects, and each block's client reads its own, with its states. Changes
// reads each scope from its own cursor (tracker.Cursor.Scopes); an issue
// key goes to the client of its scope, or the first one when no scope
// holds it (a blocker elsewhere).
type scopedAdapter struct {
	mu      sync.RWMutex
	clients []scopeClient // sorted by scope
}

var _ tracker.Adapter = (*scopedAdapter)(nil)

func (s *scopedAdapter) set(clients []scopeClient) {
	s.mu.Lock()
	s.clients = clients
	s.mu.Unlock()
}

func (s *scopedAdapter) scopes() []scopeClient {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.clients
}

// forKey is the client of key's scope, else the first; nil when it has none.
func (s *scopedAdapter) forKey(key string) tracker.Adapter {
	cs := s.scopes()
	if len(cs) == 0 {
		return nil
	}
	scope := keyScope(key)
	for _, c := range cs {
		if strings.EqualFold(c.scope, scope) {
			return c.adapter
		}
	}
	return cs[0].adapter
}

var errNoScopes = errors.New("the connection's adapter reads no scope")

// Changes implements tracker.Adapter: each scope's changes since its own
// cursor (since.Scopes). The cursor it returns holds
// each scope's, and the earliest of them as Updated. A scope that fails
// fails the read, and since stays where it was.
func (s *scopedAdapter) Changes(ctx context.Context, since tracker.Cursor) ([]tracker.Issue, tracker.Cursor, error) {
	cs := s.scopes()
	if len(cs) == 0 {
		return nil, since, errNoScopes
	}
	var out []tracker.Issue
	next := tracker.Cursor{Scopes: map[string]time.Time{}}
	for i, c := range cs {
		// A cursor saved before it had scopes reads each from its time; a
		// scope new to the cursor reads from the start.
		from := since.Updated
		if since.Scopes != nil {
			from = since.Scopes[c.scope]
		}
		issues, n, err := c.adapter.Changes(ctx, tracker.Cursor{Updated: from})
		if err != nil {
			return nil, since, fmt.Errorf("%s: %w", c.scope, err)
		}
		out = append(out, issues...)
		next.Scopes[c.scope] = n.Updated
		if i == 0 || n.Updated.Before(next.Updated) {
			next.Updated = n.Updated
		}
	}
	return out, next, nil
}

// Snapshot implements tracker.Adapter: every scope's.
func (s *scopedAdapter) Snapshot(ctx context.Context, doneSince time.Time) ([]tracker.Issue, error) {
	cs := s.scopes()
	if len(cs) == 0 {
		return nil, errNoScopes
	}
	var out []tracker.Issue
	for _, c := range cs {
		issues, err := c.adapter.Snapshot(ctx, doneSince)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", c.scope, err)
		}
		out = append(out, issues...)
	}
	return out, nil
}

// Issues implements tracker.Adapter: each key read by its scope's client.
func (s *scopedAdapter) Issues(ctx context.Context, keys []string, archived bool) ([]tracker.Issue, error) {
	byClient := map[tracker.Adapter][]string{}
	var order []tracker.Adapter
	for _, k := range keys {
		a := s.forKey(k)
		if a == nil {
			return nil, errNoScopes
		}
		if _, ok := byClient[a]; !ok {
			order = append(order, a)
		}
		byClient[a] = append(byClient[a], k)
	}
	var out []tracker.Issue
	for _, a := range order {
		issues, err := a.Issues(ctx, byClient[a], archived)
		if err != nil {
			return nil, err
		}
		out = append(out, issues...)
	}
	return out, nil
}

// Comments implements tracker.Adapter.
func (s *scopedAdapter) Comments(ctx context.Context, key string) ([]scheduler.Comment, error) {
	a := s.forKey(key)
	if a == nil {
		return nil, errNoScopes
	}
	return a.Comments(ctx, key)
}

// Push implements tracker.Adapter, with the client of the issue's scope,
// whose block maps the move's status to its tracker state.
func (s *scopedAdapter) Push(ctx context.Context, op tracker.Op) error {
	a := s.forKey(op.Key)
	if a == nil {
		return errNoScopes
	}
	return a.Push(ctx, op)
}

// keyScope is the tracker scope an issue key names: "AET" for AET-42,
// "owner/repo" for owner/repo#12, "group/project" for group/project#12; ""
// when it names none.
func keyScope(k string) string {
	if i := strings.LastIndexByte(k, '#'); i >= 0 {
		return k[:i]
	}
	if i := strings.LastIndexByte(k, '-'); i > 0 {
		return k[:i]
	}
	return ""
}
