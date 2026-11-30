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
	"github.com/aethons-tools/cove/internal/tracker"
)

// projectTracker is one project's tracker as serve opened it: the project's
// requisitioner block, its tracker connection, and the tracker.
type projectTracker struct {
	project string // the project's id (its name while it doesn't exist)
	config  jam.ProjectRequisitioner
	conn    jam.Connection
	tracker tracker.Tracker
}

// poller is a poll loop a webhook nudge runs at once: a project's
// Requisitioner (*dispatcher.Dispatcher) and its tracker relay's comment feed
// (*relay.Engine).
type poller interface{ Kick() }

// trackerHook is a tracker connection's webhook: its kind (which signature
// header it sends) and the webhook-cred's value, the signing secret.
type trackerHook struct {
	kind   string
	secret []byte
}

// trackerLookup is serve's per-project tracker lookup: what the
// Requisitioner, ticketHolder, the relay directory, the PR watcher and
// icTracker ask for a project's tracker, by project, or by connection for a
// webhook nudge. Today it holds the one tracker serve opens from
// runtime.requisitioner, under its project.
//
// It also keeps each connection's webhook health (requisitioner.adoc#webhooks):
// a connection is healthy once a verified webhook arrived within the last
// backstop, and its Requisitioners then poll every backstop instead of their
// poll-interval.
type trackerLookup struct {
	roles    roleReader       // a role's max-ephemeral, for a status's cap
	backstop time.Duration    // runtime.dispatch.backstop-interval
	now      func() time.Time // the clock (a test's fake)
	// jamWide is the Jam-wide cap and its count (the Allocator's JamWide);
	// nil = none.
	jamWide func(context.Context) (running, limit int, ok bool, err error)

	mu        sync.RWMutex
	byProject map[string]projectTracker
	pollers   map[string][]poller      // by project
	hooks     map[ident.ID]trackerHook // by connection: the ones with a webhook-cred
	heard     map[ident.ID]time.Time   // by connection: the last verified webhook
}

func newTrackerLookup(roles roleReader, backstop time.Duration) *trackerLookup {
	return &trackerLookup{
		roles: roles, backstop: backstop, now: time.Now,
		byProject: map[string]projectTracker{},
		pollers:   map[string][]poller{},
		hooks:     map[ident.ID]trackerHook{},
		heard:     map[ident.ID]time.Time{},
	}
}

// addPoller has a webhook nudge on project's connection run p at once.
func (l *trackerLookup) addPoller(project string, p poller) {
	l.mu.Lock()
	l.pollers[project] = append(l.pollers[project], p)
	l.mu.Unlock()
}

// setWebhook holds conn's webhook: its tracker kind and signing secret. It
// refuses an empty secret: anyone could sign with it.
func (l *trackerLookup) setWebhook(conn ident.ID, kind string, secret []byte) error {
	if len(secret) == 0 {
		return errors.New("the signing secret is empty")
	}
	l.mu.Lock()
	l.hooks[conn] = trackerHook{kind: kind, secret: secret}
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

// nudge records a verified webhook on conn and runs at once the polls of
// every project on it. It returns how many projects it nudged.
func (l *trackerLookup) nudge(conn ident.ID) int {
	l.mu.Lock()
	l.heard[conn] = l.now()
	var ps []poller
	n := 0
	for project, pt := range l.byProject {
		if pt.conn.ID == conn {
			ps = append(ps, l.pollers[project]...)
			n++
		}
	}
	l.mu.Unlock()
	for _, p := range ps {
		p.Kick()
	}
	return n
}

// webhooks is conn's webhook state: WebhooksOff without a webhook-cred,
// WebhooksHealthy with a verified webhook within the last backstop, else
// WebhooksNotHeardFrom.
func (l *trackerLookup) webhooks(conn jam.Connection) string {
	if conn.WebhookCred == "" {
		return jam.WebhooksOff
	}
	l.mu.RLock()
	at, ok := l.heard[conn.ID]
	l.mu.RUnlock()
	if ok && l.now().Sub(at) < l.backstop {
		return jam.WebhooksHealthy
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

// forProject is project's (by id) tracker.
func (l *trackerLookup) forProject(project string) (projectTracker, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	pt, ok := l.byProject[project]
	return pt, ok
}

// onConnection is every project's tracker on connection conn, by project:
// the Requisitioners a webhook nudge on conn polls.
func (l *trackerLookup) onConnection(conn ident.ID) []projectTracker {
	l.mu.RLock()
	defer l.mu.RUnlock()
	var out []projectTracker
	for _, pt := range l.byProject {
		if pt.conn.ID == conn {
			out = append(out, pt)
		}
	}
	slices.SortFunc(out, func(a, b projectTracker) int { return strings.Compare(a.project, b.project) })
	return out
}

// status is project's Requisitioner as the admin API returns it. The poll
// results, the running count and the tickets are not tracked yet and stay
// zero. The Jam-wide cap and count are left out when there is no cap, or
// when they can't be read.
func (l *trackerLookup) status(ctx context.Context, project string) (jam.RequisitionerStatus, bool) {
	pt, ok := l.forProject(project)
	if !ok {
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
	return fmt.Sprintf("runtime.requisitioner is deprecated: it is read as project %q's requisitioner block; move it into projects/%s/project.yml without its project field (see docs/modules/ROOT/pages/usage/jam/requisitioner-config.adoc#legacy-runtime-requisitioner)", p, p)
}
