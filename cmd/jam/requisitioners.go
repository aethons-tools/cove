package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aethons-tools/cove/internal/allocator"
	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/dispatcher"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/kit"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/tracker"
)

// requisitionerReconcile is how often serve reads the projects'
// requisitioner blocks from the store: the config follower has no change
// notification, so a block it applies takes effect within this.
const requisitionerReconcile = 15 * time.Second

// requisitionerStore is the slice of jam.Store requisitionerSet reads.
type requisitionerStore interface {
	ListProjects() []string
	GetProject(ref string) (jam.Project, bool)
	GetRole(project, name string) (jam.Role, bool)
	GetInstance(actorID string) (jam.Instance, bool)
	ListInstances() []jam.Instance
}

// trackerOpener opens project's tracker for its block r: the block's
// connection and the tracker on it (requisitionerSet.open).
type trackerOpener func(project string, r jam.ProjectRequisitioner) (jam.Connection, tracker.Tracker, error)

// requisitionerSet runs one Requisitioner per project with a requisitioner
// block (requisitioner.md), the deprecated runtime.requisitioner block
// counting as its project's. reconcile keeps it in step with the store: it
// starts a project's Requisitioner when its block appears, has it use a
// changed block from its next pass, and stops it when the block, its project
// or the role it raises goes. A stopped one's tracker stays in the lookup,
// draining, until the last session on one of its project's tickets ends.
//
// A Requisitioner works from the units' state (dispatcher.Units): the
// tracker adapters, one per connection the running blocks name, read the
// trackers into units and push its claims back (adapters), the PR
// watchers, one per pull-requests connection, read the units' pull
// requests (watchers), and reconcile keeps both in step with the blocks.
//
// It is also the Allocator's fallback policy: each block's max-concurrent
// for its (project, role).
type requisitionerSet struct {
	store  requisitionerStore
	lookup *trackerLookup
	raiser dispatcher.Raiser
	admit  dispatcher.Admitter
	open   trackerOpener
	units  jam.UnitStore // the units the Requisitioners read
	// requests are the projects' requests, which hold a unit whose parent
	// unit's request isn't approved (nil: none hold).
	requests jam.RequestReader
	// briefs adds a unit's specs to its ticket session's brief (nil: none).
	briefs dispatcher.SpecBriefer
	// logs reads a unit's work log for a native project's brief (nil:
	// none).
	logs dispatcher.WorkLogs
	// pages reads the book pages a unit names for a native project's brief
	// (nil: each by its id).
	pages dispatcher.Pages
	// signals carries the unit signals a Requisitioner makes a pass on (nil:
	// its poll alone).
	signals signal.Bus
	// adapters are the connections' tracker adapters (nil: none run).
	adapters *adapterSet
	// watchers are the pull-requests connections' PR watchers (nil: none
	// run).
	watchers *prWatcherSet
	// labels is the units store's copy of the blocks' label prefixes, kept
	// in step with the blocks (nil: none kept).
	labels *unitLabelSet
	// relays starts project's tracker relay on its tracker (nil: none) and
	// returns its stop, which ends it and waits until it has. Each tracker
	// reconcile opens gets its own; it restarts when the block's
	// poll-interval changes, and ends when the block moves to another
	// tracker or the project drops its tracker.
	relays func(ctx context.Context, pt projectTracker) (stop func(), err error)
	// run runs a started Requisitioner until ctx ends (go d.Run; a test's
	// no-op, passing by hand).
	run func(ctx context.Context, d *dispatcher.Units)
	log *slog.Logger
	// legacy is the runtime.requisitioner block's project tracker, opened by
	// serve at start (nil: none): a block reconcile neither reads from the
	// store nor reopens.
	legacy *projectTracker

	mu      sync.Mutex
	running map[string]*projectRequisitioner // by project id
	// failed is the block whose tracker last failed to open, by project, so
	// a failure is logged once, not every reconcile.
	failed map[string]jam.ProjectRequisitioner
	// noRole is the role each block waits for, by project: a block whose
	// role isn't in its project doesn't run, logged once.
	noRole map[string]string
	// held are the projects whose cutover holds their Requisitioner
	// (work-cutover.md, step 1), by id.
	held     map[string]bool
	fallback atomic.Pointer[allocator.StaticPolicy]
	kick     chan struct{} // a pending Kick (buffered 1: kicks coalesce)
}

// projectRequisitioner is one project's Requisitioner as requisitionerSet
// runs it.
type projectRequisitioner struct {
	pt     projectTracker
	disp   *dispatcher.Units // nil while draining
	cancel context.CancelFunc
	// endRelays ends the relay on pt's tracker (nil: none runs).
	endRelays func()
}

func newRequisitionerSet(st requisitionerStore, lookup *trackerLookup, units jam.UnitStore, raiser dispatcher.Raiser, admit dispatcher.Admitter, open trackerOpener, log *slog.Logger) *requisitionerSet {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	s := &requisitionerSet{
		store: st, lookup: lookup, units: units, raiser: raiser, admit: admit, open: open, log: log,
		run:     func(ctx context.Context, d *dispatcher.Units) { go d.Run(ctx) },
		running: map[string]*projectRequisitioner{},
		failed:  map[string]jam.ProjectRequisitioner{},
		noRole:  map[string]string{},
		held:    map[string]bool{},
		kick:    make(chan struct{}, 1),
	}
	s.fallback.Store(&allocator.StaticPolicy{})
	return s
}

var _ allocator.PolicySource = (*requisitionerSet)(nil)

// Policy implements allocator.PolicySource: the max-concurrent of the block
// of project (by id) whose role is role.
func (s *requisitionerSet) Policy(project, role string) (allocator.Policy, bool) {
	return s.fallback.Load().Policy(project, role)
}

// Run reconciles every interval, and at once on a Kick, until ctx ends.
func (s *requisitionerSet) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.kick:
		}
		_ = s.reconcile(ctx) // logged
	}
}

// Kick asks Run to reconcile now (the config follower applied a commit);
// kicks while one is pending coalesce. It never blocks.
func (s *requisitionerSet) Kick() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// blocks is every requisitioner block to run, by project id: each live
// project's, and the legacy one while its project is live. A block whose
// role isn't in its project is left out: its Requisitioner claims nothing
// it couldn't raise.
func (s *requisitionerSet) blocks() map[string]jam.ProjectRequisitioner {
	out := map[string]jam.ProjectRequisitioner{}
	for _, name := range s.store.ListProjects() {
		p, ok := s.store.GetProject(name)
		if !ok || p.Status == jam.StatusRemoved || p.Requisitioner == nil {
			continue
		}
		key := string(p.ID)
		if key == "" {
			key = p.Name
		}
		out[key] = *p.Requisitioner
	}
	if s.legacy != nil {
		if p, ok := s.store.GetProject(s.legacy.project); ok && p.Status != jam.StatusRemoved {
			out[s.legacy.project] = s.legacy.config
		}
	}
	noRole := map[string]string{}
	for project, cfg := range out {
		if _, ok := s.store.GetRole(project, cfg.Role); ok {
			continue
		}
		delete(out, project)
		noRole[project] = cfg.Role
		if s.noRole[project] != cfg.Role {
			s.log.Warn("requisitioner: its role is not in the project; it claims no tickets until the role is back", "project", project, "role", cfg.Role)
		}
	}
	s.noRole = noRole
	return out
}

// reconcile brings the running Requisitioners in step with the blocks. A
// block whose tracker fails to open is logged once and not tried again until
// it changes: a project's running Requisitioner keeps its last good block
// meanwhile, and a new one doesn't start. The error joins those failures.
func (s *requisitionerSet) reconcile(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	want := s.blocks()
	if s.labels != nil {
		s.labels.set(want)
	}
	var errs []error
	fallback := allocator.StaticPolicy{}
	for project, cfg := range want {
		if err := s.apply(ctx, project, cfg); err != nil {
			errs = append(errs, fmt.Errorf("project %s: requisitioner: %w", project, err))
		}
		if r := s.running[project]; r != nil && r.disp != nil { // the block it runs: cfg, or the last good one
			fallback[allocator.Key{Project: project, Role: r.pt.config.Role}] = allocator.Policy{MaxEphemeral: r.pt.config.MaxConcurrent}
		}
	}
	s.fallback.Store(&fallback)
	for project, r := range s.running {
		if _, ok := want[project]; ok {
			continue
		}
		if r.disp != nil {
			s.stop(project, r)
		}
		if !s.ticketsLive(project) {
			if r.endRelays != nil {
				r.endRelays()
			}
			s.lookup.remove(project)
			jam.SetProjectTracker(ident.ID(project), "")
			delete(s.running, project)
			s.log.Info("requisitioner: tracker closed (its last ticket session ended)", "project", project)
		}
	}
	for project := range s.failed {
		if _, ok := want[project]; !ok {
			delete(s.failed, project)
		}
	}
	// A draining block's adapter runs on for its sessions' reports and
	// blocks, as its tracker stays open for them, and its PR watcher for
	// their pull requests.
	var pts []projectTracker
	for _, r := range s.running {
		pt := r.pt
		pt.draining = r.disp == nil
		pts = append(pts, pt)
	}
	if s.adapters != nil {
		s.adapters.reconcile(ctx, pts)
	}
	if s.watchers != nil {
		if err := s.watchers.reconcile(ctx, pts); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// apply starts project's Requisitioner on block cfg, or updates the running
// one to it.
func (s *requisitionerSet) apply(ctx context.Context, project string, cfg jam.ProjectRequisitioner) error {
	if !cfg.NamesTracker() {
		s.applyNative(project, cfg)
		return nil
	}
	r := s.running[project]
	// relaysDown: its relays should run but don't (a restart on it failed).
	relaysDown := r != nil && s.relays != nil && r.endRelays == nil
	if r != nil && r.disp != nil && !relaysDown && reflect.DeepEqual(r.pt.config, cfg) {
		return nil // unchanged
	}
	if f, ok := s.failed[project]; ok && reflect.DeepEqual(f, cfg) {
		return errors.New("its tracker or relays didn't start (logged)")
	}
	pt := projectTracker{project: project, config: cfg}
	var endRelays func()
	if r != nil {
		endRelays = r.endRelays
	}
	opened := false // pt's tracker is new: its relays start on it
	switch {
	case s.legacy != nil && project == s.legacy.project:
		pt, opened = *s.legacy, r == nil
	case r != nil && sameTracker(r.pt.config, cfg):
		pt.conn, pt.tracker = r.pt.conn, r.pt.tracker
	default:
		conn, trk, err := s.open(project, cfg)
		if err != nil {
			s.failed[project] = cfg
			s.log.Warn("requisitioner: opening the project's tracker failed; its last good block (if any) runs until the block changes", "project", project, "err", err.Error())
			return err
		}
		pt.conn, pt.tracker = conn, trk
		opened = true
	}
	restart := relaysDown || r != nil && r.pt.config.PollInterval != cfg.PollInterval
	if (opened || restart) && s.relays != nil {
		if !opened && endRelays != nil {
			// The same tracker and relay mark: the old relays stop first, so
			// two never deliver from one mark.
			endRelays()
			endRelays = nil
			r.endRelays = nil
		}
		stop, err := s.relays(ctx, pt)
		if err != nil {
			s.failed[project] = cfg
			s.log.Warn("requisitioner: starting the project's tracker relay failed; its last good block (if any) raises, without it, until the block changes", "project", project, "err", err.Error())
			return err
		}
		if endRelays != nil {
			endRelays() // the last tracker's
		}
		endRelays = stop
	}
	delete(s.failed, project)
	s.lookup.set(pt)
	jam.SetProjectTracker(ident.ID(project), pt.conn.ID) // its sessions' tickets are on it
	// While the connection's webhooks are healthy it polls every backstop
	// instead; a unit signal naming its project makes a pass at once.
	ucfg := dispatcher.UnitsConfig{
		Role: cfg.Role, Project: project, ProjectID: ident.ID(project), Connection: string(pt.conn.ID),
		Tracker: cfg.TrackerKind(), Scope: ownTeam(cfg), PollInterval: cfg.Poll(),
		Interval: func() time.Duration { return s.lookup.interval(project) },
	}
	if r != nil && r.disp != nil {
		r.disp.Update(ucfg)
		r.pt, r.endRelays = pt, endRelays
		s.log.Info("requisitioner: block changed; used from its next pass", "project", project, "role", cfg.Role, "tracker", cfg.TrackerRef(), "max-concurrent", cfg.MaxConcurrent)
		return nil
	}
	var comments dispatcher.Commenter = noComments{}
	if s.adapters != nil {
		comments = s.adapters.commenter(pt.conn.ID)
	}
	s.start(ctx, pt, ucfg, comments, endRelays)
	s.log.Info("requisitioner: resident", "project", project, "kind", cfg.TrackerKind(), "role", cfg.Role, "tracker", cfg.TrackerRef(), "max-concurrent", cfg.MaxConcurrent)
	return nil
}

// start starts pt's project's Requisitioner on ucfg (held while its
// cutover is under way).
func (s *requisitionerSet) start(ctx context.Context, pt projectTracker, ucfg dispatcher.UnitsConfig, comments dispatcher.Commenter, endRelays func()) {
	d := dispatcher.NewUnits(s.units, comments, s.raiser, s.store, s.admit, s.requests, s.signals, ucfg, s.log)
	if s.held[pt.project] {
		d.Hold(true)
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.running[pt.project] = &projectRequisitioner{pt: pt, disp: d, cancel: cancel, endRelays: endRelays}
	if s.briefs != nil {
		d.SetBriefs(s.briefs)
	}
	if s.logs != nil {
		d.SetLogs(s.logs)
	}
	if s.pages != nil {
		d.SetPages(s.pages)
	}
	s.lookup.setRequisitioner(pt.project, d)
	s.run(runCtx, d)
}

// applyNative starts project's Requisitioner on block cfg, which names no
// tracker (the project's units are Jam's own), or moves the running one to
// it. A project that had a tracker leaves it here, at the end of its
// cutover (work-cutover.md, step 6): its comment relay stops, it leaves the
// lookup, and the adapters' reconcile stops the connection's adapter once
// no other block names it.
func (s *requisitionerSet) applyNative(project string, cfg jam.ProjectRequisitioner) {
	r := s.running[project]
	if r != nil && r.disp != nil && r.pt.tracker == nil && reflect.DeepEqual(r.pt.config, cfg) {
		return // unchanged
	}
	if r != nil && r.endRelays != nil {
		r.endRelays()
		r.endRelays = nil
		s.log.Info("requisitioner: the project's tracker relay stopped; its units are Jam's own", "project", project)
	}
	delete(s.failed, project)
	s.lookup.removeTracker(project)
	jam.SetProjectTracker(ident.ID(project), "")
	pt := projectTracker{project: project, config: cfg}
	ucfg := dispatcher.UnitsConfig{
		Role: cfg.Role, Project: project, ProjectID: ident.ID(project), PollInterval: cfg.Poll(),
		Interval: func() time.Duration { return s.lookup.interval(project) },
	}
	if r != nil && r.disp != nil {
		r.disp.Update(ucfg)
		r.pt = pt
		s.log.Info("requisitioner: block changed; used from its next pass", "project", project, "role", cfg.Role, "tracker", "none", "max-concurrent", cfg.MaxConcurrent)
		return
	}
	s.start(context.Background(), pt, ucfg, noComments{}, nil)
	s.log.Info("requisitioner: resident", "project", project, "kind", "jam", "role", cfg.Role, "max-concurrent", cfg.MaxConcurrent)
}

// hold holds project's Requisitioner for its cutover (work-cutover.md,
// step 1): it claims and raises nothing until release, and once hold
// returns, a pass under way has ended.
func (s *requisitionerSet) hold(project string) {
	s.mu.Lock()
	s.held[project] = true
	var d *dispatcher.Units
	if r := s.running[project]; r != nil {
		d = r.disp
	}
	s.mu.Unlock()
	if d != nil {
		d.Hold(true)
	}
}

// release releases project's Requisitioner from hold.
func (s *requisitionerSet) release(project string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.held, project)
	if r := s.running[project]; r != nil && r.disp != nil {
		r.disp.Hold(false)
	}
}

// tracker is project's running tracker: its block, connection and client
// (false when it runs none).
func (s *requisitionerSet) tracker(project string) (projectTracker, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.running[project]
	if r == nil || r.pt.tracker == nil {
		return projectTracker{}, false
	}
	return r.pt, true
}

// stop stops project's Requisitioner (its block, project or role was
// removed): it claims no more, a pass under way finishing the unit it
// claimed, and its tracker drains.
func (s *requisitionerSet) stop(project string, r *projectRequisitioner) {
	r.cancel()
	s.lookup.drain(project)
	r.disp = nil
	s.log.Info("requisitioner: stopped (its block, project or role was removed); sessions on its tickets keep running", "project", project)
}

// ticketsLive reports whether a session on one of project's tickets is
// still live: its tracker stays open for its report and wake-on.
func (s *requisitionerSet) ticketsLive(project string) bool {
	for _, inst := range s.store.ListInstances() {
		if inst.Unit != "" && inst.Phase != jam.PhaseGone && onProject(s.store, inst, project) {
			return true
		}
	}
	return false
}

// onProject reports whether inst is on project (an id). An older instance
// holds its project by name (ticketHolder.get).
func onProject(r interface {
	GetProject(ref string) (jam.Project, bool)
}, inst jam.Instance, project string) bool {
	if inst.Project == project {
		return true
	}
	if r == nil {
		return false
	}
	id, ok := jam.ProjectIDOf(r, inst.Project)
	return ok && string(id) == project
}

// noComments is the Commenter of a Requisitioner with no tracker adapter
// to read comments through (a test's).
type noComments struct{}

func (noComments) Comments(context.Context, string) ([]scheduler.Comment, error) { return nil, nil }

// unitLogs reads a unit's work log for its ticket session's brief
// (dispatcher.WorkLogs): the log's entries, each author by the name people
// know it by.
type unitLogs struct {
	log interface {
		ChannelBefore(ch ident.ID, beforeSeq int64, limit int) []intercom.Squawk
	}
	names interface {
		Resolve(id ident.ID) (jam.Entry, bool)
		GetInstance(actorID string) (jam.Instance, bool)
		EndedSession(actorID string) (jam.Instance, bool)
	}
}

// Recent implements dispatcher.WorkLogs. The log reports no error: a read
// that fails is logged by the intercom store, and reads as no entries.
func (l unitLogs) Recent(u jam.UnitState, n int) ([]dispatcher.LogEntry, error) {
	if u.Log == "" {
		return nil, nil
	}
	var out []dispatcher.LogEntry
	for _, m := range l.log.ChannelBefore(u.Log, 0, n) {
		out = append(out, dispatcher.LogEntry{Author: l.author(m.From), At: m.At, Body: m.Body})
	}
	return out, nil
}

// author is id as people name it: a user's or a session's name, else id.
func (l unitLogs) author(id ident.ID) string {
	if e, ok := l.names.Resolve(id); ok && e.Name != "" {
		return e.Label()
	}
	for _, get := range []func(string) (jam.Instance, bool){l.names.GetInstance, l.names.EndedSession} {
		if inst, ok := get(string(id)); ok {
			return cmp.Or(inst.Name, inst.ActorID)
		}
	}
	return string(id)
}

// sameTracker reports whether blocks a and b read the same tracker with the
// same client: same connection, same tracker block.
func sameTracker(a, b jam.ProjectRequisitioner) bool {
	return a.Connection == b.Connection && reflect.DeepEqual(a.Linear, b.Linear) && reflect.DeepEqual(a.GitHub, b.GitHub) && reflect.DeepEqual(a.GitLab, b.GitLab)
}

// serveTrackerOpener is serve's trackerOpener: it resolves the block's
// connection and credential (and its webhook-cred into the lookup), as
// serve does for runtime.requisitioner, and opens the tracker.
func serveTrackerOpener(st jam.Store, lookup *trackerLookup, demanded func(string) bool, creds jam.CredResolver, gates *tracker.Gates) trackerOpener {
	return func(project string, r jam.ProjectRequisitioner) (jam.Connection, tracker.Tracker, error) {
		kind := r.TrackerKind()
		c, ok := st.GetConnection(r.Connection)
		if !ok || c.Status != jam.StatusLive {
			return jam.Connection{}, nil, fmt.Errorf("requisitioner.connection: %s is not in Jam", r.Connection)
		}
		field := "projects/" + jam.ProjectName(st, project) + ": requisitioner"
		conn, cred, err := resolveServeConnection(st, field, kind, c.Name, "", demanded)
		if err != nil {
			return jam.Connection{}, nil, err
		}
		tok, err := creds.Resolve(cred)
		if err != nil {
			return jam.Connection{}, nil, fmt.Errorf("connection %s credential: %w", conn.Name, err)
		}
		if conn.WebhookCred != "" { // the tracker webhooks' signing secret (requisitioner.md#webhooks-and-the-backstop-poll)
			hook, err := creds.Resolve(conn.WebhookCred)
			if err != nil {
				return jam.Connection{}, nil, fmt.Errorf("connection %s webhook-cred: %w", conn.Name, err)
			}
			if err := lookup.setWebhook(conn.ID, kind, []byte(hook)); err != nil {
				return jam.Connection{}, nil, fmt.Errorf("connection %s webhook-cred: %w", conn.Name, err)
			}
		}
		setTrackerRepo(conn.ID, r.GitHub, r.GitLab)
		trk, err := openTracker(&requisitionerConfig{Linear: r.Linear, GitHub: r.GitHub, GitLab: r.GitLab}, tok, nil)
		if err != nil {
			return jam.Connection{}, nil, err
		}
		gateTracker(trk, gates.For(string(conn.ID)))
		return conn, trk, nil
	}
}

// setTrackerRepo records the repo (github) or project (gitlab) tracker
// connection conn is on: only its issues are deliverable, so other repos'
// and projects' keys are refused. A linear tracker records nothing.
func setTrackerRepo(conn ident.ID, gh *kit.GitHubTracker, gl *kit.GitLabTracker) {
	switch {
	case gh != nil:
		jam.SetTrackerRepo(conn, strings.TrimSpace(gh.Repo))
	case gl != nil:
		jam.SetTrackerRepo(conn, strings.Trim(strings.TrimSpace(gl.Project), "/"))
	}
}
