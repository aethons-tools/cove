package main

import (
	"cmp"
	"context"
	"log/slog"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aethons-tools/cove/internal/allocator"
	"github.com/aethons-tools/cove/internal/dispatcher"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/signal"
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

// projectBlock is one project's requisitioner block as serve runs it.
type projectBlock struct {
	project string // the project's id (its name while it doesn't exist)
	config  jam.ProjectRequisitioner
	// draining: the project's block was removed, and it stays only for the
	// sessions it raised that still run (their pull requests). It has no
	// status.
	draining bool
}

// requisitionerSet runs one Requisitioner per project with a requisitioner
// block (requisitioner.md). reconcile keeps it in step with the store: it
// starts a project's Requisitioner when its block appears, has it use a
// changed block from its next pass, and stops it when the block, its project
// or the role it raises goes. A stopped one's block stays, draining, until
// the last session on one of its project's tickets ends.
//
// A Requisitioner works from the units' state (dispatcher.Units): the PR
// watchers, one per pull-requests connection, read the units' pull requests
// (watchers), and reconcile keeps them in step with the blocks.
//
// It is also the Allocator's fallback policy: each block's max-concurrent
// for its (project, role).
type requisitionerSet struct {
	store  requisitionerStore
	raiser dispatcher.Raiser
	admit  dispatcher.Admitter
	units  jam.UnitStore // the units the Requisitioners read
	// requests are the projects' requests, which hold a unit whose parent
	// unit's request isn't approved (nil: none hold).
	requests jam.RequestReader
	// briefs adds a unit's specs to its ticket session's brief (nil: none).
	briefs dispatcher.SpecBriefer
	// logs reads a unit's work log for its brief (nil: none).
	logs dispatcher.WorkLogs
	// pages reads the book pages a unit names for its brief (nil: each by
	// its id).
	pages dispatcher.Pages
	// signals carries the unit signals a Requisitioner makes a pass on (nil:
	// its poll alone).
	signals signal.Bus
	// watchers are the pull-requests connections' PR watchers (nil: none
	// run).
	watchers *prWatcherSet
	// webhooks is the webhook state of a block's pull-requests connection
	// (jam.WebhooksOff, …), for a status; nil: off.
	webhooks func(pullRequests ident.ID) string
	// jamWide is the Jam-wide cap and its count (the Allocator's JamWide),
	// for a status; nil = none.
	jamWide func(context.Context) (running, limit int, ok bool, err error)
	// run runs a started Requisitioner until ctx ends (go d.Run; a test's
	// no-op, passing by hand).
	run func(ctx context.Context, d *dispatcher.Units)
	log *slog.Logger

	mu      sync.Mutex
	running map[string]*projectRequisitioner // by project id
	// noRole is the role each block waits for, by project: a block whose
	// role isn't in its project doesn't run, logged once.
	noRole   map[string]string
	fallback atomic.Pointer[allocator.StaticPolicy]
	kick     chan struct{} // a pending Kick (buffered 1: kicks coalesce)
}

// projectRequisitioner is one project's Requisitioner as requisitionerSet
// runs it.
type projectRequisitioner struct {
	pb     projectBlock
	disp   *dispatcher.Units // nil while draining
	cancel context.CancelFunc
}

func newRequisitionerSet(st requisitionerStore, units jam.UnitStore, raiser dispatcher.Raiser, admit dispatcher.Admitter, log *slog.Logger) *requisitionerSet {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	s := &requisitionerSet{
		store: st, units: units, raiser: raiser, admit: admit, log: log,
		run:     func(ctx context.Context, d *dispatcher.Units) { go d.Run(ctx) },
		running: map[string]*projectRequisitioner{},
		noRole:  map[string]string{},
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
// project's. A block whose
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

// reconcile brings the running Requisitioners in step with the blocks. The
// error joins the PR watchers' that didn't start.
func (s *requisitionerSet) reconcile(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	want := s.blocks()
	fallback := allocator.StaticPolicy{}
	for project, cfg := range want {
		s.apply(ctx, project, cfg)
		fallback[allocator.Key{Project: project, Role: cfg.Role}] = allocator.Policy{MaxEphemeral: cfg.MaxConcurrent}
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
			delete(s.running, project)
			s.log.Info("requisitioner: block closed (its last ticket session ended)", "project", project)
		}
	}
	// A draining block's PR watcher runs on for its sessions' pull
	// requests.
	var pbs []projectBlock
	for _, r := range s.running {
		pb := r.pb
		pb.draining = r.disp == nil
		pbs = append(pbs, pb)
	}
	if s.watchers != nil {
		return s.watchers.reconcile(ctx, pbs)
	}
	return nil
}

// apply starts project's Requisitioner on block cfg, or moves the running
// one to it.
func (s *requisitionerSet) apply(ctx context.Context, project string, cfg jam.ProjectRequisitioner) {
	r := s.running[project]
	if r != nil && r.disp != nil && reflect.DeepEqual(r.pb.config, cfg) {
		return // unchanged
	}
	pb := projectBlock{project: project, config: cfg}
	ucfg := dispatcher.UnitsConfig{Role: cfg.Role, Project: project, ProjectID: ident.ID(project), PollInterval: cfg.Poll()}
	if r != nil && r.disp != nil {
		r.disp.Update(ucfg)
		r.pb = pb
		s.log.Info("requisitioner: block changed; used from its next pass", "project", project, "role", cfg.Role, "max-concurrent", cfg.MaxConcurrent)
		return
	}
	d := dispatcher.NewUnits(s.units, s.raiser, s.store, s.admit, s.requests, s.signals, ucfg, s.log)
	if s.briefs != nil {
		d.SetBriefs(s.briefs)
	}
	if s.logs != nil {
		d.SetLogs(s.logs)
	}
	if s.pages != nil {
		d.SetPages(s.pages)
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.running[project] = &projectRequisitioner{pb: pb, disp: d, cancel: cancel}
	s.run(runCtx, d)
	s.log.Info("requisitioner: resident", "project", project, "role", cfg.Role, "max-concurrent", cfg.MaxConcurrent)
}

// stop stops project's Requisitioner (its block, project or role was
// removed): it claims no more, a pass under way finishing the unit it
// claimed, and its block drains.
func (s *requisitionerSet) stop(project string, r *projectRequisitioner) {
	r.cancel()
	r.disp = nil
	s.log.Info("requisitioner: stopped (its block, project or role was removed); sessions on its tickets keep running", "project", project)
}

// ticketsLive reports whether a session on one of project's tickets is
// still live: its block drains until it ends.
func (s *requisitionerSet) ticketsLive(project string) bool {
	for _, inst := range s.store.ListInstances() {
		if inst.Unit != "" && inst.Phase != jam.PhaseGone && onProject(s.store, inst, project) {
			return true
		}
	}
	return false
}

// status is project's Requisitioner as the admin API returns it: false when
// serve runs none for it (none set up, or its block removed). Running counts
// the live ephemeral sessions of the block's role in the project (what its
// cap counts); Tickets are the project's live sessions on a ticket, oldest
// first. The Jam-wide cap and count are left out when there is no cap, or
// when they can't be read.
func (s *requisitionerSet) status(ctx context.Context, project string) (jam.RequisitionerStatus, bool) {
	s.mu.Lock()
	r := s.running[project]
	var pb projectBlock
	var d *dispatcher.Units
	if r != nil {
		pb, d = r.pb, r.disp
	}
	s.mu.Unlock()
	if d == nil {
		return jam.RequisitionerStatus{}, false
	}
	st := jam.RequisitionerStatus{
		Config: pb.config,
		Status: jam.RequisitionerRun{
			PollInterval: pb.config.Poll(),
			Webhooks:     jam.WebhooksOff,
			Cap:          pb.config.MaxConcurrent,
		},
		Tickets: []jam.RequisitionerTicket{},
	}
	st.Status.LastPoll, st.Status.LastResult = d.LastPoll()
	if s.webhooks != nil {
		st.Status.Webhooks = s.webhooks(pb.config.PullRequests)
	}
	for _, inst := range s.store.ListInstances() {
		if inst.Phase == jam.PhaseGone || !onProject(s.store, inst, project) {
			continue
		}
		if inst.Role == pb.config.Role && inst.SessionKind != jam.SessionKindPersonal && inst.SessionKind != jam.SessionKindStanding {
			st.Status.Running++
		}
		if inst.Unit != "" {
			st.Tickets = append(st.Tickets, jam.RequisitionerTicket{Ticket: inst.Unit, Title: inst.UnitTitle, Agent: inst.ActorID, Since: inst.RaisedAt})
		}
	}
	slices.SortStableFunc(st.Tickets, func(a, b jam.RequisitionerTicket) int { return a.Since.Compare(b.Since) })
	if r, ok := s.store.GetRole(project, pb.config.Role); ok && r.Allocation.MaxEphemeral > 0 {
		st.Status.Cap = r.Allocation.MaxEphemeral
	}
	if s.jamWide != nil {
		if running, limit, ok, err := s.jamWide(ctx); err == nil && ok {
			st.Status.JamWide = &jam.RequisitionerJamWide{Running: running, Cap: limit}
		}
	}
	return st, true
}

// onProject reports whether inst is on project (an id). An older instance
// holds its project by name.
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
