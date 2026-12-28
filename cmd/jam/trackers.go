package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/tracker"
)

// projectTracker is one project's tracker as serve opened it: the project's
// requisitioner block, its tracker connection, and the tracker.
type projectTracker struct {
	project string // the project's id (its name while it doesn't exist)
	config  jam.ProjectRequisitioner
	conn    jam.Connection
	tracker tracker.Tracker
	// draining: the project's block was removed, and the tracker stays open
	// only for the sessions it raised that still run (their report and
	// wake-on). It has no status and no webhook nudges it.
	draining bool
}

// lastPoller is a project's Requisitioner as its status reads it
// (*dispatcher.Dispatcher).
type lastPoller interface{ LastPoll() (time.Time, string) }

// poller is a poll loop a webhook signal runs at once: a project's tracker
// relay's comment feed (*relay.Engine). The connection's tracker adapter
// follows the signals itself (adapterSet.follow).
type poller interface{ Kick() }

// trackerHook is a connection's webhook on Jam's own route: its kind (which
// signature header it sends, and the signal's source) and the
// webhook-cred's value, the signing secret.
type trackerHook struct {
	kind   signal.Source
	secret []byte
}

// trackerLookup is serve's per-project tracker lookup: what the
// Requisitioner, ticketHolder, the relay directory and icTracker ask for a
// project's tracker, by project, or by connection for a webhook signal. It holds the tracker of every project serve runs a
// Requisitioner for (requisitionerSet keeps it current), and of every
// project whose block was removed while sessions it raised still run.
//
// It follows the bus's github, linear and gitlab signals (follow): each nudges the
// tracker relays on its connection, and keeps that connection's health
// (requisitioner.md#webhooks-and-the-backstop-poll). A connection is healthy
// once a signal on it arrived within the last backstop, and its
// Requisitioners and tracker adapter then poll every backstop instead of
// their poll-interval.
type trackerLookup struct {
	roles    roleReader       // a role's max-ephemeral, for a status's cap
	backstop time.Duration    // runtime.dispatch.backstop-interval
	now      func() time.Time // the clock (a test's fake)
	// jamWide is the Jam-wide cap and its count (the Allocator's JamWide);
	// nil = none.
	jamWide func(context.Context) (running, limit int, ok bool, err error)
	// instances lists the Instance registry, for a status's running count
	// and tickets; nil = none counted.
	instances func() []jam.Instance
	// hub: a Google Cloud signal hub is set (runtime.signal-hub), so
	// webhooks can reach a connection without its webhook-cred.
	hub bool
	// health is each connection's signal health, by connection name.
	health *signal.Health

	mu        sync.RWMutex
	byProject map[string]projectTracker
	pollers   map[string][]poller      // by project
	polls     map[string]lastPoller    // by project: its Requisitioner
	hooks     map[ident.ID]trackerHook // by connection: the ones with a webhook-cred
}

func newTrackerLookup(roles roleReader, backstop time.Duration) *trackerLookup {
	l := &trackerLookup{
		roles: roles, backstop: backstop, now: time.Now,
		byProject: map[string]projectTracker{},
		pollers:   map[string][]poller{},
		polls:     map[string]lastPoller{},
		hooks:     map[ident.ID]trackerHook{},
	}
	l.health = signal.NewHealth(func() time.Time { return l.now() })
	return l
}

// addPoller has a signal on project's connection run p at once.
func (l *trackerLookup) addPoller(project string, p poller) {
	l.mu.Lock()
	l.pollers[project] = append(l.pollers[project], p)
	l.mu.Unlock()
}

// removePoller undoes addPoller(project, p).
func (l *trackerLookup) removePoller(project string, p poller) {
	l.mu.Lock()
	l.pollers[project] = slices.DeleteFunc(l.pollers[project], func(q poller) bool { return q == p })
	l.mu.Unlock()
}

// setRequisitioner has project's status read its last poll from p (nil:
// none).
func (l *trackerLookup) setRequisitioner(project string, p lastPoller) {
	l.mu.Lock()
	if p == nil {
		delete(l.polls, project)
	} else {
		l.polls[project] = p
	}
	l.mu.Unlock()
}

// setWebhook holds conn's webhook: its kind (tracker.KindLinear,
// tracker.KindGitHub or tracker.KindGitLab) and signing secret (GitLab's
// token). It refuses an empty secret: anyone could sign with it.
func (l *trackerLookup) setWebhook(conn ident.ID, kind string, secret []byte) error {
	if len(secret) == 0 {
		return errors.New("the signing secret is empty")
	}
	src := signal.Source(kind)
	if src != signal.SourceLinear && src != signal.SourceGitHub && src != signal.SourceGitLab {
		return fmt.Errorf("a %s connection takes no webhooks", kind)
	}
	l.mu.Lock()
	l.hooks[conn] = trackerHook{kind: src, secret: secret}
	l.mu.Unlock()
	return nil
}

// webhook is conn's webhook; false when serve holds none for it (an unknown
// connection, or one without a webhook-cred).
func (l *trackerLookup) webhook(conn ident.ID) (trackerHook, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	h, ok := l.hooks[conn]
	return h, ok
}

// trackerSignals are the signals the lookup follows.
var trackerSignals = signal.Filter{Sources: []signal.Source{signal.SourceGitHub, signal.SourceLinear, signal.SourceGitLab}}

// follow subscribes to bus's github, linear and gitlab signals, and takes
// them until ctx ends: each records its connection's health and nudges it.
// A burst on a connection is one nudge: each poller's Kick coalesces.
func (l *trackerLookup) follow(ctx context.Context, bus signal.Bus) {
	ch, cancel := bus.Subscribe(trackerSignals)
	go func() {
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case s, ok := <-ch:
				if !ok {
					return
				}
				l.health.Observe(s)
				l.nudge(s.Connection)
			}
		}
	}()
}

// nudge runs at once the polls of every project on the connection named
// conn: its tracker relay's comment feed. It returns how many projects it
// nudged.
func (l *trackerLookup) nudge(conn string) int {
	l.mu.RLock()
	var ps []poller
	n := 0
	for project, pt := range l.byProject {
		if pt.conn.Name == conn && !pt.draining {
			ps = append(ps, l.pollers[project]...)
			n++
		}
	}
	l.mu.RUnlock()
	for _, p := range ps {
		p.Kick()
	}
	return n
}

// webhooks is conn's webhook state: WebhooksHealthy with a signal on it
// within the last backstop; else WebhooksOff when nothing can deliver one
// (no webhook-cred and no Google Cloud hub), and WebhooksNotHeardFrom when
// something can.
func (l *trackerLookup) webhooks(conn jam.Connection) string {
	switch {
	case l.health.Healthy(conn.Name, l.backstop):
		return jam.WebhooksHealthy
	case conn.WebhookCred == "" && !l.hub:
		return jam.WebhooksOff
	}
	return jam.WebhooksNotHeardFrom
}

// interval is the poll interval project's Requisitioner uses now: the
// backstop while its connection's webhooks are healthy, else its
// poll-interval. 0 for a project without a tracker.
func (l *trackerLookup) interval(project string) time.Duration {
	pt, ok := l.forProject(project)
	if !ok {
		return 0
	}
	if l.webhooks(pt.conn) == jam.WebhooksHealthy {
		return l.backstop
	}
	return pt.config.Poll()
}

// relayInterval is how often the tracker relay on the connection named
// conn reads its comment feed now: the backstop while conn's signals are
// healthy, else 0, the relay's own interval (15 s).
func (l *trackerLookup) relayInterval(conn string) time.Duration {
	if l.health.Healthy(conn, l.backstop) {
		return l.backstop
	}
	return 0
}

// set holds pt as its project's tracker, replacing any before it.
func (l *trackerLookup) set(pt projectTracker) {
	l.mu.Lock()
	l.byProject[pt.project] = pt
	l.mu.Unlock()
}

// projects lists the projects with a tracker, by id, sorted.
func (l *trackerLookup) projects() []string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return slices.Sorted(maps.Keys(l.byProject))
}

// drain marks project's tracker draining (its block was removed): it stays
// for its sessions' report and wake-on until remove.
func (l *trackerLookup) drain(project string) {
	l.mu.Lock()
	if pt, ok := l.byProject[project]; ok {
		pt.draining = true
		l.byProject[project] = pt
	}
	delete(l.polls, project)
	l.mu.Unlock()
}

// removeTracker drops project's tracker and its pollers, keeping its
// Requisitioner's status: its block names no tracker any longer.
func (l *trackerLookup) removeTracker(project string) {
	l.mu.Lock()
	delete(l.byProject, project)
	delete(l.pollers, project)
	l.mu.Unlock()
}

// remove drops project's tracker and its pollers.
func (l *trackerLookup) remove(project string) {
	l.mu.Lock()
	delete(l.byProject, project)
	delete(l.pollers, project)
	delete(l.polls, project)
	l.mu.Unlock()
}

// forProject is project's (by id) tracker, draining or not.
func (l *trackerLookup) forProject(project string) (projectTracker, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	pt, ok := l.byProject[project]
	return pt, ok
}

// onConnection is every project's tracker on connection conn, by project.
func (l *trackerLookup) onConnection(conn ident.ID) []projectTracker {
	l.mu.RLock()
	defer l.mu.RUnlock()
	var out []projectTracker
	for _, pt := range l.byProject {
		if pt.conn.ID == conn && !pt.draining {
			out = append(out, pt)
		}
	}
	slices.SortFunc(out, func(a, b projectTracker) int { return strings.Compare(a.project, b.project) })
	return out
}

// status is project's Requisitioner as the admin API returns it: false when
// serve runs none for it (none set up, or its block removed). Running counts
// the live ephemeral sessions of the block's role in the project (what its
// cap counts); Tickets are the project's live sessions on a ticket, oldest
// first. The Jam-wide cap and count are left out when there is no cap, or
// when they can't be read.
func (l *trackerLookup) status(ctx context.Context, project string) (jam.RequisitionerStatus, bool) {
	pt, ok := l.forProject(project)
	if !ok || pt.draining {
		return jam.RequisitionerStatus{}, false
	}
	st := jam.RequisitionerStatus{
		Config: pt.config,
		Status: jam.RequisitionerRun{
			PollInterval: l.interval(project),
			Webhooks:     l.webhooks(pt.conn),
			Cap:          pt.config.MaxConcurrent,
		},
		Tickets: []jam.RequisitionerTicket{},
	}
	l.mu.RLock()
	p := l.polls[project]
	l.mu.RUnlock()
	if p != nil {
		st.Status.LastPoll, st.Status.LastResult = p.LastPoll()
	}
	if l.instances != nil {
		for _, inst := range l.instances() {
			if inst.Phase == jam.PhaseGone || !onProject(l.roles, inst, project) {
				continue
			}
			if inst.Role == pt.config.Role && inst.SessionKind != jam.SessionKindPersonal && inst.SessionKind != jam.SessionKindStanding {
				st.Status.Running++
			}
			if inst.Unit != "" {
				st.Tickets = append(st.Tickets, jam.RequisitionerTicket{Ticket: inst.Unit, Title: inst.UnitTitle, Agent: inst.ActorID, Since: inst.RaisedAt})
			}
		}
		slices.SortStableFunc(st.Tickets, func(a, b jam.RequisitionerTicket) int { return a.Since.Compare(b.Since) })
	}
	if l.roles != nil {
		if r, ok := l.roles.GetRole(project, pt.config.Role); ok && r.Allocation.MaxEphemeral > 0 {
			st.Status.Cap = r.Allocation.MaxEphemeral
		}
	}
	if l.jamWide != nil {
		if running, limit, ok, err := l.jamWide(ctx); err == nil && ok {
			st.Status.JamWide = &jam.RequisitionerJamWide{Running: running, Cap: limit}
		}
	}
	return st, true
}

// legacyRequisitioner reads the deprecated runtime.requisitioner block as
// the requisitioner block of its project: the same fields, its connections
// by id (pullRequests "" = none set), less the project and the wake and
// escalation fallbacks.
func legacyRequisitioner(dc *requisitionerConfig, conn, pullRequests ident.ID) jam.ProjectRequisitioner {
	r := jam.ProjectRequisitioner{Role: dc.Role, MaxConcurrent: dc.MaxConcurrent, Connection: conn, PullRequests: pullRequests}
	r.PollInterval, _ = time.ParseDuration(dc.pollInterval()) // "" or invalid → 0 → the default
	if dc.Linear != nil {
		l := *dc.Linear
		l.Secrets = nil
		r.Linear = &l
	}
	if dc.GitHub != nil {
		g := *dc.GitHub
		g.Secrets = nil
		g.Repo = strings.TrimSpace(g.Repo)
		r.GitHub = &g
	}
	if dc.GitLab != nil {
		g := *dc.GitLab
		g.URL, g.Project = strings.TrimSpace(g.URL), strings.TrimSpace(g.Project)
		r.GitLab = &g
	}
	return r
}

// checkLegacyRequisitioner refuses the deprecated runtime.requisitioner
// block when its project's project.yml sets a requisitioner block too.
func checkLegacyRequisitioner(st roleReader, dc *requisitionerConfig) error {
	if dc == nil {
		return nil
	}
	name := requisitionerProject(dc)
	if p, ok := st.GetProject(name); ok && p.Requisitioner != nil {
		return fmt.Errorf("runtime.requisitioner: project %q sets its own requisitioner; remove one", name)
	}
	return nil
}

// legacyRequisitionerWarning is serve's warning for the deprecated
// runtime.requisitioner block.
func legacyRequisitionerWarning(dc *requisitionerConfig) string {
	p := requisitionerProject(dc)
	return fmt.Sprintf("runtime.requisitioner is deprecated: it is read as project %q's requisitioner block; move it into projects/%s/project.yml without its project field (see the architecture book's requisitioner-config.md#the-old-runtimerequisitioner-block)", p, p)
}
