package jam

import (
	"log/slog"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/kit"
)

// DefaultRequisitionerPoll is a Requisitioner's poll interval when its block
// sets none.
const DefaultRequisitionerPoll = 30 * time.Second

// ProjectRequisitioner is a project's Requisitioner: the requisitioner block
// of its project.yml (requisitioner-config.adoc), with its connections by id.
// Exactly one of Linear and GitHub is set.
type ProjectRequisitioner struct {
	Role          string        `json:"role"`
	MaxConcurrent int           `json:"max_concurrent"`
	PollInterval  time.Duration `json:"poll_interval,omitempty"` // 0 = DefaultRequisitionerPoll
	// Connection is the tracker's connection (kind linear or github, as the
	// tracker block); PullRequests the github connection the PR watcher
	// reads with ("" = a GitHub tracker's own; a Linear tracker has none).
	Connection   ident.ID           `json:"connection"`
	PullRequests ident.ID           `json:"pull_requests,omitempty"`
	Linear       *kit.LinearTracker `json:"linear,omitempty"`
	GitHub       *kit.GitHubTracker `json:"github,omitempty"`
}

// TrackerKind is the kind of the block's tracker (and of its connection).
func (r ProjectRequisitioner) TrackerKind() string {
	if r.GitHub != nil {
		return "github"
	}
	return "linear"
}

// TrackerRef names the tracker the block claims tickets from: the Linear
// team or the GitHub repo, prefixed by its kind. No two projects may share
// one (one tracker, one project), so it is case-folded as the trackers
// match them.
func (r ProjectRequisitioner) TrackerRef() string {
	if r.GitHub != nil {
		return "github:" + strings.ToLower(r.GitHub.Repo)
	}
	if r.Linear != nil {
		return "linear:" + strings.ToUpper(r.Linear.Team)
	}
	return ""
}

// Poll is the block's poll interval with the default applied.
func (r ProjectRequisitioner) Poll() time.Duration {
	if r.PollInterval > 0 {
		return r.PollInterval
	}
	return DefaultRequisitionerPoll
}

// LogRequisitionerBlocks logs the requisitioner block of each of the named
// projects that has one. Serve does not run them yet: it runs only the
// serve config's runtime.requisitioner.
func LogRequisitionerBlocks(store Store, projects []string, log *slog.Logger) {
	if log == nil {
		return
	}
	for _, n := range projects {
		p, ok := store.GetProject(n)
		if !ok || p.Requisitioner == nil {
			continue
		}
		r := p.Requisitioner
		log.Info("requisitioner: project block stored, not yet run (serve runs only runtime.requisitioner)",
			"project", p.Name, "role", r.Role, "tracker", r.TrackerRef(), "max-concurrent", r.MaxConcurrent)
	}
}

func copyRequisitioner(r *ProjectRequisitioner) *ProjectRequisitioner {
	if r == nil {
		return nil
	}
	c := *r
	if r.Linear != nil {
		l := *r.Linear
		l.Secrets = nil
		c.Linear = &l
	}
	if r.GitHub != nil {
		g := *r.GitHub
		g.Secrets = nil
		c.GitHub = &g
	}
	return &c
}

// The webhook states a RequisitionerStatus reports (requisitioner.adoc#webhooks).
const (
	WebhooksOff          = "off"            // the connection has no webhook-cred
	WebhooksHealthy      = "healthy"        // a verified webhook arrived within the backstop interval
	WebhooksNotHeardFrom = "not heard from" // a webhook-cred, but no verified webhook within it
)

// RequisitionerStatus is one project's Requisitioner as the admin API
// returns it: its config, how it is running, and the tickets it raised that
// are still running. A field nothing fills yet stays zero.
type RequisitionerStatus struct {
	Config  ProjectRequisitioner  `json:"config"`
	Status  RequisitionerRun      `json:"status"`
	Tickets []RequisitionerTicket `json:"tickets"`
}

// RequisitionerRun is how a project's Requisitioner is running.
type RequisitionerRun struct {
	PollInterval time.Duration `json:"poll_interval"` // the interval in use (the backstop while webhooks are healthy)
	LastPoll     time.Time     `json:"last_poll,omitzero"`
	LastResult   string        `json:"last_result,omitempty"` // "ok", or why the last poll failed
	Webhooks     string        `json:"webhooks"`              // WebhooksOff, WebhooksHealthy or WebhooksNotHeardFrom
	Running      int           `json:"running"`               // ticket sessions running
	Cap          int           `json:"cap"`                   // the project's cap (the role's max-ephemeral, else max-concurrent)
}

// RequisitionerTicket is one ticket session a project's Requisitioner raised.
type RequisitionerTicket struct {
	Ticket string    `json:"ticket"`
	Title  string    `json:"title,omitempty"`
	Agent  string    `json:"agent"`
	Since  time.Time `json:"since"`
}
