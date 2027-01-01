package jam

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/kit"
)

// DefaultRequisitionerPoll is a Requisitioner's poll interval when its block
// sets none.
const DefaultRequisitionerPoll = 30 * time.Second

// ProjectRequisitioner is a project's Requisitioner: the requisitioner block
// of its project.yml (requisitioner-config.md), with its connections by id.
// Exactly one of Linear, GitHub and GitLab is set.
type ProjectRequisitioner struct {
	Role          string        `json:"role"`
	MaxConcurrent int           `json:"max_concurrent"`
	PollInterval  time.Duration `json:"poll_interval,omitempty"` // 0 = DefaultRequisitionerPoll
	// Connection is the tracker's connection (kind linear, github or gitlab, as the
	// tracker block); PullRequests the github connection the PR watcher reads
	// with ("" = a GitHub tracker's own; a Linear or GitLab tracker has none).
	// A gitlab PullRequests is accepted, but not watched yet: there is no
	// GitLab PR watcher.
	Connection   ident.ID `json:"connection,omitempty"`
	PullRequests ident.ID `json:"pull_requests,omitempty"`
	// GitLabURL is a gitlab PullRequests connection's instance on a block
	// that names no tracker ("": gitlab.com).
	GitLabURL string       `json:"gitlab_url,omitempty"`
	Linear    *LinearBlock `json:"linear,omitempty"`
	GitHub    *GitHubBlock `json:"github,omitempty"`
	GitLab    *GitLabBlock `json:"gitlab,omitempty"`
}

// TrackerKind is the kind of the block's tracker (and of its connection):
// linear, github or gitlab; "" for a block that names none, a project's
// whose units are Jam's own (work-cutover.md).
func (r ProjectRequisitioner) TrackerKind() string {
	switch {
	case r.GitHub != nil:
		return "github"
	case r.GitLab != nil:
		return "gitlab"
	case r.Linear != nil:
		return "linear"
	}
	return ""
}

// NamesTracker reports whether the block names a tracker.
func (r ProjectRequisitioner) NamesTracker() bool { return r.TrackerKind() != "" }

// TrackerRef names the tracker the block claims tickets from: the Linear
// team, the GitHub repo, or the GitLab instance's host and project path,
// prefixed by its kind. No two projects may share
// one (one tracker, one project), so it is case-folded as the trackers
// match them.
func (r ProjectRequisitioner) TrackerRef() string {
	if r.GitHub != nil {
		return "github:" + strings.ToLower(r.GitHub.Repo)
	}
	if r.GitLab != nil {
		return "gitlab:" + r.GitLab.Host() + "/" + strings.ToLower(r.GitLab.Project)
	}
	if r.Linear != nil {
		return "linear:" + strings.ToUpper(r.Linear.Team)
	}
	return ""
}

// trackerName names the block's tracker for a person: "linear team ACM",
// "github repo acme/app" or "gitlab project gitlab.com/acme/app".
func (r ProjectRequisitioner) trackerName() string {
	switch {
	case r.GitHub != nil:
		return "github repo " + r.GitHub.Repo
	case r.GitLab != nil:
		return "gitlab project " + r.GitLab.Host() + "/" + r.GitLab.Project
	case r.Linear != nil:
		return "linear team " + r.Linear.Team
	}
	return ""
}

// CheckNoTrackers refuses a Jam with a project whose requisitioner block
// still names a tracker, naming the first by name: Jam no longer reads the
// trackers, so serve starts only once every project has cut over
// (work-cutover.md, "The release that removes the trackers").
func CheckNoTrackers(store Store) error {
	names := store.ListProjects()
	slices.Sort(names)
	for _, name := range names {
		p, ok := store.GetProject(name)
		if !ok || p.Status == StatusRemoved || p.Requisitioner == nil || !p.Requisitioner.NamesTracker() {
			continue
		}
		return fmt.Errorf("project %s still uses %s: cut it over first (work-cutover.md)", p.Name, p.Requisitioner.trackerName())
	}
	return nil
}

// Poll is the block's poll interval with the default applied.
func (r ProjectRequisitioner) Poll() time.Duration {
	if r.PollInterval > 0 {
		return r.PollInterval
	}
	return DefaultRequisitionerPoll
}

// LogRequisitionerBlocks logs the requisitioner block of each of the named
// projects that has one, as the config follower applies it: serve starts or
// updates the project's Requisitioner on its next reconcile.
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
		log.Info("requisitioner: project block applied; serve runs it from its next reconcile",
			"project", p.Name, "role", r.Role, "max-concurrent", r.MaxConcurrent)
	}
}

func copyRequisitioner(r *ProjectRequisitioner) *ProjectRequisitioner {
	if r == nil {
		return nil
	}
	c := *r
	if r.Linear != nil {
		l := *r.Linear
		c.Linear = &l
	}
	if r.GitHub != nil {
		g := *r.GitHub
		c.GitHub = &g
	}
	if r.GitLab != nil {
		g := *r.GitLab
		c.GitLab = &g
	}
	return &c
}

// The webhook states a RequisitionerStatus reports (requisitioner.md#webhooks-and-the-backstop-poll).
const (
	WebhooksOff          = "off"            // no webhook-cred and no Google Cloud signal hub
	WebhooksHealthy      = "healthy"        // a signal on the connection arrived within the backstop interval
	WebhooksNotHeardFrom = "not heard from" // a webhook-cred or a hub, but no signal within it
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
	// JamWide is runtime.dispatch.max-concurrent and the ticket sessions it
	// counts across every project; nil = no Jam-wide cap.
	JamWide *RequisitionerJamWide `json:"jam_wide,omitempty"`
}

// RequisitionerJamWide is the Jam-wide cap on ticket sessions and how many
// run across every project (the Dispatch page's "Jam-wide 5 of 8").
type RequisitionerJamWide struct {
	Running int `json:"running"`
	Cap     int `json:"cap"`
}

// RequisitionerTicket is one ticket session a project's Requisitioner raised.
type RequisitionerTicket struct {
	Ticket string    `json:"ticket"`
	Title  string    `json:"title,omitempty"`
	Agent  string    `json:"agent"`
	Since  time.Time `json:"since"`
}

// requisitionerRefs is what a requisitioner block resolves and is checked
// against: the project's roles, the connections and the credentials the
// secret stores have — the planned state for the config plan (planner.reqRefs), the
// store for an admin write (SetRequisitioner).
type requisitionerRefs struct {
	hasRole    func(proj Project, role string) bool
	conn       func(id ident.ID) (Connection, bool)
	connNamed  func(name string) (Connection, bool) // a live connection
	credExists func(name string) bool
	// credErr is why a store failed to answer for a name credExists denies;
	// nil (or a nil error) means no store has it.
	credErr func(name string) error
}

// resolve turns a file's requisitioner block into the stored one, its
// connections by id (nil: none). check checks it.
func (e requisitionerRefs) resolve(f *RequisitionerFile) (*ProjectRequisitioner, error) {
	if f == nil {
		return nil, nil
	}
	r := &ProjectRequisitioner{Role: f.Role, MaxConcurrent: f.MaxConcurrent}
	if f.PollInterval != "" {
		d, err := parseConfigDuration("requisitioner.poll-interval", f.PollInterval)
		if err != nil {
			return nil, err
		}
		r.PollInterval = d
	}
	conn := func(field, name string) (ident.ID, error) {
		c, ok := e.connNamed(name)
		if !ok {
			return "", fmt.Errorf("requisitioner.%s: connection %s is not in the repo or Jam", field, name)
		}
		return c.ID, nil
	}
	r.GitLabURL = f.GitLabURL
	if f.PullRequests != "" {
		var err error
		if r.PullRequests, err = conn("pull-requests", f.PullRequests); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// check checks proj's block r: its role is a role of the project, and its
// connections are live, of the right kind, with credentials a store has.
func (e requisitionerRefs) check(proj Project, r ProjectRequisitioner) error {
	if !e.hasRole(proj, r.Role) {
		return fmt.Errorf("requisitioner.role: %s is not a role of project %s", r.Role, proj.Name)
	}
	if r.PullRequests != "" {
		if err := e.checkConnection("pull-requests", r.PullRequests, "github", "gitlab"); err != nil {
			return err
		}
	}
	if r.GitLabURL != "" {
		if c, ok := e.conn(r.PullRequests); !ok || c.Kind != "gitlab" {
			return errors.New("requisitioner.gitlab-url: set it only with a gitlab pull-requests connection")
		}
	}
	return nil
}

// checkConnection checks a requisitioner block's connection (field): live,
// of one of kinds, and its credentials in a secret store.
func (e requisitionerRefs) checkConnection(field string, id ident.ID, kinds ...string) error {
	c, ok := e.conn(id)
	if !ok || c.Status != StatusLive {
		name := string(id)
		if ok {
			name = c.Name
		}
		return fmt.Errorf("requisitioner.%s: connection %s is not in the repo or Jam", field, name)
	}
	cred := func(n string) bool { return e.credExists != nil && e.credExists(n) }
	switch {
	case !slices.Contains(kinds, c.Kind):
		return fmt.Errorf("requisitioner.%s: %s is a %s connection, want %s", field, c.Name, c.Kind, strings.Join(kinds, " or "))
	case c.CredName == "":
		return fmt.Errorf("requisitioner.%s: %s has no cred", field, c.Name)
	case !cred(c.CredName):
		return fmt.Errorf("requisitioner.%s: %s's cred: %s", field, c.Name, e.credRefusal(c.CredName))
	case c.WebhookCred != "" && !cred(c.WebhookCred):
		return fmt.Errorf("requisitioner.%s: %s's webhook-cred: %s", field, c.Name, e.credRefusal(c.WebhookCred))
	}
	return nil
}

// credRefusal is the refusal for a credential credExists denies: the store
// that failed to answer for it, or that no store has it.
func (e requisitionerRefs) credRefusal(name string) string {
	if e.credErr != nil {
		if err := e.credErr(name); err != nil {
			return credFailed(name, err)
		}
	}
	return credMissing(name)
}

// gitlabInstance is a GitLab instance's URL (raw, the default applied) as
// blocks sharing a gitlab connection compare it: the scheme, the host as
// kit.GitLabHost has it, and the path without a trailing slash.
func gitlabInstance(raw string) string {
	base := kit.GitLabBaseURL(raw)
	u, err := url.Parse(base)
	if err != nil {
		return base
	}
	return strings.ToLower(u.Scheme) + "://" + kit.GitLabHost(raw) + strings.TrimRight(u.Path, "/")
}

// SetRequisitioner sets project's requisitioner block to f, or removes it
// when f is nil — the admin console's Dispatch write. f is checked as the
// config plan checks a project.yml block (its own rules, its role,
// connections and credentials, one tracker per project), and a refusal
// names the field. lookup says whether a secret store has a
// credential, or the error of a store that failed to answer for it, which
// refuses it as credFailed does; units are the project's units, which decide
// whether the change would cut it over or strand them (CheckWorkWrite; nil:
// none).
func SetRequisitioner(store Store, project string, f *RequisitionerFile, lookup func(string) (bool, error), units UnitStore) error {
	p, ok := store.GetProject(project)
	if !ok {
		return fmt.Errorf("%w: %q", ErrProjectNotFound, project)
	}
	if f == nil {
		now := copyProject(p)
		now.Requisitioner = nil
		if err := CheckWorkWrite(p, now, units); err != nil {
			return err
		}
		return store.SetProjectRequisitioner(project, nil)
	}
	c := *f // normalize trims in place: leave the caller's block alone
	f = &c
	if err := f.normalize(); err != nil {
		return err
	}
	if p.Work.KeyPrefix == "" {
		return errors.New("requisitioner: a project with a requisitioner block needs work.key-prefix: its units are Jam's own (projects.md#the-work-block)")
	}
	creds := map[string]credLookup{} // each name looked up once
	cred := func(name string) credLookup {
		l, ok := creds[name]
		if !ok {
			l.ok, l.err = lookup(name)
			creds[name] = l
		}
		return l
	}
	refs := requisitionerRefs{
		hasRole: func(proj Project, role string) bool {
			_, ok := store.GetRole(proj.Name, role)
			return ok
		},
		conn: store.GetConnection,
		connNamed: func(name string) (Connection, bool) {
			for _, c := range store.ListConnections() {
				if c.Status == StatusLive && c.Name == name {
					return c, true
				}
			}
			return Connection{}, false
		},
		credExists: func(name string) bool { return cred(name).ok },
		credErr:    func(name string) error { return cred(name).err },
	}
	r, err := refs.resolve(f)
	if err != nil {
		return err
	}
	if err := refs.check(p, *r); err != nil {
		return err
	}
	now := copyProject(p)
	now.Requisitioner = r
	if err := CheckWorkWrite(p, now, units); err != nil {
		return err
	}
	seen := map[ident.ID]prURL{}
	for _, n := range store.ListProjects() {
		o, ok := store.GetProject(n)
		if !ok || o.ID == p.ID || o.Status == StatusRemoved || o.Requisitioner == nil {
			continue
		}
		prGitLabURLConflict(*o.Requisitioner, o.Name, seen) // records o's
	}
	if err := prGitLabURLConflict(*r, p.Name, seen); err != nil {
		return err
	}
	return store.SetProjectRequisitioner(project, r)
}

// RequisitionerFileOf is a stored requisitioner block as project.yml holds
// it, its connections by name.
func RequisitionerFileOf(store Store, r ProjectRequisitioner) RequisitionerFile {
	return requisitionerFileOf(r, func(id ident.ID) (Connection, bool) { return store.GetConnection(id) })
}

// requisitionerFileOf is RequisitionerFileOf, with conn looking up a
// connection by id.
func requisitionerFileOf(r ProjectRequisitioner, conn func(ident.ID) (Connection, bool)) RequisitionerFile {
	name := func(id ident.ID) string {
		if c, ok := conn(id); ok {
			return c.Name
		}
		return string(id)
	}
	f := RequisitionerFile{Role: r.Role, MaxConcurrent: r.MaxConcurrent, GitLabURL: r.GitLabURL}
	if r.Connection != "" {
		f.Connection = name(r.Connection)
	}
	if r.PollInterval > 0 {
		f.PollInterval = formatConfigDuration(r.PollInterval)
	}
	if r.PullRequests != "" {
		f.PullRequests = name(r.PullRequests)
	}
	if r.Linear != nil {
		l := *r.Linear
		f.Linear = &l
	}
	if r.GitHub != nil {
		g := *r.GitHub
		f.GitHub = &g
	}
	if r.GitLab != nil {
		g := *r.GitLab
		f.GitLab = &g
	}
	return f
}

// errCutoverByPlan refuses a console write that would cut project over:
// a cutover runs its steps on a config apply (work-cutover.md).
func errCutoverByPlan(project string) error {
	return fmt.Errorf("requisitioner: dropping project %s's tracker cuts it over to Jam's units; commit it to the config repo, where the config plan runs the cutover (work-cutover.md)", project)
}

// errCutoverFinal refuses a tracker on project, whose units are Jam's own.
func errCutoverFinal(project string) error {
	return fmt.Errorf("requisitioner: project %s's units are Jam's own; a cutover is final, and no change puts a project back on a tracker (work-cutover.md)", project)
}

// prURL is the gitlab-url a project's block with no tracker gives its
// gitlab pull-requests connection.
type prURL struct{ project, url string }

// prGitLabURLConflict is the refusal for project's block r, which names no
// tracker, when an earlier such block (in seen, by connection) names the
// same gitlab pull-requests connection on another instance; it records r's
// otherwise.
func prGitLabURLConflict(r ProjectRequisitioner, project string, seen map[ident.ID]prURL) error {
	if r.PullRequests == "" {
		return nil
	}
	o, ok := seen[r.PullRequests]
	if !ok {
		seen[r.PullRequests] = prURL{project, r.GitLabURL}
		return nil
	}
	if gitlabInstance(r.GitLabURL) == gitlabInstance(o.url) {
		return nil
	}
	return fmt.Errorf("requisitioner.gitlab-url %s: project %s's block reads that pull-requests connection on %s; blocks sharing a gitlab connection must agree on gitlab-url",
		kit.GitLabBaseURL(r.GitLabURL), o.project, kit.GitLabBaseURL(o.url))
}
