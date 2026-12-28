package adminui

import (
	"cmp"
	"context"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/kit"
)

// A project's Dispatch page (the architecture book's ui-projects.md#sections):
// its Requisitioner, from the project's requisitioner block and serve's
// status of it, and the block's writes, on a branch.

// WithRequisitioners shows how serve runs each project's Requisitioner on
// its Dispatch page: status is a project's, by id (ok=false: serve runs
// none for it), and jamWideMax is runtime.dispatch.max-concurrent (0 =
// none).
func WithRequisitioners(status func(ctx context.Context, project string) (jam.RequisitionerStatus, bool), jamWideMax int) Option {
	return func(o *options) { o.reqStatus, o.jamWideMax = status, jamWideMax }
}

// WithUnits has a project's Dispatch page link each ticket to its issue,
// from the units of work's state (nil, the default: no links).
func WithUnits(units jam.UnitStore) Option {
	return func(o *options) { o.units = units }
}

// dispatchAPI is what the Dispatch page reads besides the store.
type dispatchAPI struct {
	status     func(ctx context.Context, project string) (jam.RequisitionerStatus, bool) // nil: none known
	jamWideMax int
	credExists func(string) bool
	units      jam.UnitStore // nil: no ticket links
}

// statusOf is serve's status of p's Requisitioner.
func (d dispatchAPI) statusOf(ctx context.Context, p jam.Project) (jam.RequisitionerStatus, bool) {
	if d.status == nil {
		return jam.RequisitionerStatus{}, false
	}
	if st, ok := d.status(ctx, string(p.ID)); ok {
		return st, true
	}
	return d.status(ctx, p.Name) // serve keys a project it found by name only by its name
}

// Defaults a Dispatch set-up fills in for the fields it leaves out.
const (
	defaultDispatchLabel = "dispatch:"
	defaultClassLabel    = "class:"
)

// defaultStates is a new tracker's state map, by tracker kind: Linear's
// stock workflow, and GitHub's (and GitLab's) status labels.
func defaultStates(kind string) kit.StateMap {
	if kind == "github" || kind == "gitlab" {
		return kit.StateMap{Ready: "status:ready", InProgress: "status:in-progress", InReview: "status:in-review",
			NeedsInput: "status:needs-input", Blocked: "status:blocked"}
	}
	return kit.StateMap{Ready: "Todo", InProgress: "In Progress", InReview: "In Review",
		NeedsInput: "Needs Input", Blocked: "Blocked", Done: "Done"}
}

// trackerFields are the parts of a tracker block every kind shares.
type trackerFields struct {
	dispatch, class string
	states          kit.StateMap
}

func trackerFieldsOf(r *jam.ProjectRequisitioner) (trackerFields, bool) {
	switch {
	case r == nil:
	case r.Linear != nil:
		return trackerFields{r.Linear.DispatchLabelPrefix, r.Linear.ClassLabelPrefix, r.Linear.States}, true
	case r.GitHub != nil:
		return trackerFields{r.GitHub.DispatchLabelPrefix, r.GitHub.ClassLabelPrefix, r.GitHub.States}, true
	case r.GitLab != nil:
		return trackerFields{r.GitLab.DispatchLabelPrefix, r.GitLab.ClassLabelPrefix, r.GitLab.States}, true
	}
	return trackerFields{}, false
}

// liveConnectionNamed is the live connection named name.
func liveConnectionNamed(store jam.Store, name string) (jam.Connection, bool) {
	for _, c := range store.ListConnections() {
		if c.Status == jam.StatusLive && c.Name == name {
			return c, true
		}
	}
	return jam.Connection{}, false
}

// dispatchFile is the requisitioner block a PUT writes: saved (nil when
// setting dispatch up) with s's fields over it. A field s leaves out keeps
// its saved value, or its default. The tracker's kind is its connection's;
// changing kind keeps the labels, and starts the new kind's states from its
// defaults. A GitLab block's url and project are kept as saved (the page
// does not edit them yet).
func dispatchFile(store jam.Store, saved *jam.ProjectRequisitioner, s DispatchSave) jam.RequisitionerFile {
	var f jam.RequisitionerFile
	team, repo := "", ""
	oldKind := ""
	var gl kit.GitLabTracker
	if saved != nil {
		f = jam.RequisitionerFileOf(store, *saved)
		oldKind = saved.TrackerKind()
		if saved.Linear != nil {
			team = saved.Linear.Team
		}
		if saved.GitHub != nil {
			repo = saved.GitHub.Repo
		}
		if saved.GitLab != nil {
			gl.URL, gl.Project = saved.GitLab.URL, saved.GitLab.Project
		}
		f.Linear, f.GitHub, f.GitLab = nil, nil, nil
	}
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = *v
		}
	}
	set(&f.Connection, s.Connection)
	set(&f.Role, s.Role)
	set(&f.PollInterval, s.PollInterval)
	set(&f.PullRequests, s.PullRequests)
	set(&team, s.Team)
	set(&repo, s.Repo)
	if s.MaxConcurrent != nil {
		f.MaxConcurrent = *s.MaxConcurrent
	}

	kind := oldKind
	if c, ok := liveConnectionNamed(store, f.Connection); ok && slices.Contains(jam.TrackerKinds, c.Kind) {
		kind = c.Kind
	} else if kind == "" && s.Repo != nil && s.Team == nil {
		kind = "github"
	}
	tf, ok := trackerFieldsOf(saved)
	if !ok {
		tf = trackerFields{defaultDispatchLabel, defaultClassLabel, defaultStates(kind)}
	} else if kind != oldKind {
		tf.states = defaultStates(kind)
	}
	set(&tf.dispatch, s.DispatchLabel)
	set(&tf.class, s.ClassLabel)
	if st := s.States; st != nil {
		set(&tf.states.Ready, st.Ready)
		set(&tf.states.InProgress, st.InProgress)
		set(&tf.states.InReview, st.InReview)
		set(&tf.states.NeedsInput, st.NeedsInput)
		set(&tf.states.Blocked, st.Blocked)
		set(&tf.states.Done, st.Done)
	}
	switch kind {
	case "github":
		tf.states.Done = "" // done closes the issue
		f.GitHub = &kit.GitHubTracker{Repo: repo, DispatchLabelPrefix: tf.dispatch, ClassLabelPrefix: tf.class, States: tf.states}
	case "gitlab":
		tf.states.Done = "" // done closes the issue
		gl.DispatchLabelPrefix, gl.ClassLabelPrefix, gl.States = tf.dispatch, tf.class, tf.states
		f.GitLab = &gl
	default:
		f.Linear = &kit.LinearTracker{Team: team, DispatchLabelPrefix: tf.dispatch, ClassLabelPrefix: tf.class, States: tf.states}
	}
	return f
}

// projectDispatchOf is project's Dispatch page.
func projectDispatchOf(ctx context.Context, store jam.Store, d dispatchAPI, project string) (ProjectDispatch, bool) {
	p, ok := store.GetProject(project)
	if !ok {
		return ProjectDispatch{}, false
	}
	out := ProjectDispatch{Project: p.Name, Tickets: []DispatchTicket{}, Connections: []DispatchConnection{}, Roles: []string{}}
	for _, c := range store.ListConnections() {
		if c.Status == jam.StatusLive && slices.Contains(jam.TrackerKinds, c.Kind) {
			out.Connections = append(out.Connections, DispatchConnection{Name: c.Name, Kind: c.Kind})
		}
	}
	slices.SortFunc(out.Connections, func(a, b DispatchConnection) int { return cmp.Compare(a.Name, b.Name) })
	for _, r := range store.ListRoles(p.Name) {
		out.Roles = append(out.Roles, r.Name)
	}
	slices.Sort(out.Roles)
	if r := p.Requisitioner; r != nil {
		out.Config = dispatchConfigOf(store, *r)
	}
	st, hasStatus := d.statusOf(ctx, p)
	if hasStatus {
		out.Status = &DispatchStatus{PollInterval: fmtDur(st.Status.PollInterval), LastResult: st.Status.LastResult,
			Webhooks: st.Status.Webhooks, Running: st.Status.Running, Cap: st.Status.Cap}
		if !st.Status.LastPoll.IsZero() {
			out.Status.LastPoll = st.Status.LastPoll.UTC().Format(time.RFC3339)
		}
		urls := ticketURLs(d.units, p.ID)
		for _, t := range st.Tickets {
			out.Tickets = append(out.Tickets, DispatchTicket{Ticket: t.Ticket, Title: t.Title, URL: urls[t.Agent], Agent: t.Agent,
				Role: st.Config.Role, Since: t.Since})
		}
	}
	switch {
	case hasStatus && st.Status.JamWide != nil: // the Allocator's own count
		out.JamWide = &DispatchJamWide{MaxConcurrent: st.Status.JamWide.Cap, Running: st.Status.JamWide.Running}
	case d.jamWideMax > 0:
		out.JamWide = &DispatchJamWide{MaxConcurrent: d.jamWideMax}
		for _, n := range store.ListProjects() {
			if q, ok := store.GetProject(n); ok {
				if st, ok := d.statusOf(ctx, q); ok {
					out.JamWide.Running += st.Status.Running
				}
			}
		}
	}
	return out, true
}

// ticketURLs is the issue URL of each current worker of project's units,
// by session.
func ticketURLs(units jam.UnitStore, project ident.ID) map[string]string {
	out := map[string]string{}
	if units == nil {
		return out
	}
	for _, u := range units.List(jam.UnitFilter{Project: project, Busy: true}) {
		if w, ok := u.CurrentWorker(); ok && u.URL != "" {
			out[string(w.Session)] = u.URL
		}
	}
	return out
}

func dispatchConfigOf(store jam.Store, r jam.ProjectRequisitioner) *DispatchConfig {
	f := jam.RequisitionerFileOf(store, r)
	c := &DispatchConfig{Connection: f.Connection, ConnectionKind: r.TrackerKind(), Role: r.Role, MaxConcurrent: r.MaxConcurrent,
		PollInterval: f.PollInterval, DefaultPoll: fmtDur(jam.DefaultRequisitionerPoll), PullRequests: f.PullRequests}
	if r.Linear != nil {
		c.Team = r.Linear.Team
	}
	if r.GitHub != nil {
		c.Repo = r.GitHub.Repo
	}
	if tf, ok := trackerFieldsOf(&r); ok {
		c.DispatchLabel, c.ClassLabel = tf.dispatch, tf.class
		s := tf.states
		c.States = DispatchStates{Ready: s.Ready, InProgress: s.InProgress, InReview: s.InReview, NeedsInput: s.NeedsInput, Blocked: s.Blocked, Done: s.Done}
	}
	return c
}

func apiDispatch(api *http.ServeMux, store jam.Store, d dispatchAPI, log *slog.Logger) {
	path := apiPrefix + "projects/{project}/requisitioner"
	answer := func(w http.ResponseWriter, r *http.Request, project string) {
		out, ok := projectDispatchOf(r.Context(), store, d, project)
		if !ok {
			writeAPIError(w, http.StatusNotFound, "not_found", "project "+`"`+project+`"`+" not found")
			return
		}
		writeJSON(w, http.StatusOK, out)
	}
	api.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) { answer(w, r, r.PathValue("project")) })
	write := func(what string, apply func(s *DispatchSave, p jam.Project) error) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var s *DispatchSave // nil: DELETE
			if r.Method == http.MethodPut {
				s = &DispatchSave{}
				if !decodeJSON(w, r, s) {
					return
				}
			}
			project := r.PathValue("project")
			p, ok := store.GetProject(project)
			if !ok {
				writeAPIError(w, http.StatusNotFound, "not_found", "project "+`"`+project+`"`+" not found")
				return
			}
			if err := apply(s, p); err != nil {
				apiFail(w, err, http.StatusBadRequest)
				return
			}
			log.Info("ui project "+what, "operator", jam.OperatorID(r), "project", project)
			answer(w, r, project)
		}
	}
	api.HandleFunc("PUT "+path, write("requisitioner set", func(s *DispatchSave, p jam.Project) error {
		f := dispatchFile(store, p.Requisitioner, *s)
		return jam.SetRequisitioner(store, p.Name, &f, d.credExists, d.units)
	}))
	api.HandleFunc("DELETE "+path, write("requisitioner removed", func(_ *DispatchSave, p jam.Project) error {
		return jam.SetRequisitioner(store, p.Name, nil, d.credExists, d.units)
	}))
}
