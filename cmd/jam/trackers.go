package main

import (
	"fmt"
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

// trackerLookup is serve's per-project tracker lookup: what the
// Requisitioner, ticketHolder, the relay directory, the PR watcher and
// icTracker ask for a project's tracker, by project, or by connection for a
// webhook nudge. Today it holds the one tracker serve opens from
// runtime.requisitioner, under its project.
type trackerLookup struct {
	roles roleReader // a role's max-ephemeral, for a status's cap

	mu        sync.RWMutex
	byProject map[string]projectTracker
}

func newTrackerLookup(roles roleReader) *trackerLookup {
	return &trackerLookup{roles: roles, byProject: map[string]projectTracker{}}
}

// set holds pt as its project's tracker, replacing any before it.
func (l *trackerLookup) set(pt projectTracker) {
	l.mu.Lock()
	l.byProject[pt.project] = pt
	l.mu.Unlock()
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
// zero; webhooks are never healthy yet, so the poll interval in use is the
// block's.
func (l *trackerLookup) status(project string) (jam.RequisitionerStatus, bool) {
	pt, ok := l.forProject(project)
	if !ok {
		return jam.RequisitionerStatus{}, false
	}
	st := jam.RequisitionerStatus{
		Config: pt.config,
		Status: jam.RequisitionerRun{
			PollInterval: pt.config.Poll(),
			Webhooks:     jam.WebhooksOff,
			Cap:          pt.config.MaxConcurrent,
		},
		Tickets: []jam.RequisitionerTicket{},
	}
	if pt.conn.WebhookCred != "" {
		st.Status.Webhooks = jam.WebhooksNotHeardFrom
	}
	if l.roles != nil {
		if r, ok := l.roles.GetRole(project, pt.config.Role); ok && r.Allocation.MaxEphemeral > 0 {
			st.Status.Cap = r.Allocation.MaxEphemeral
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
