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
	// credLookup is credExists with a failing store's error
	// (jam.ConfigEnv.CredLookup; nil: credExists alone).
	credLookup func(ctx context.Context, name string) (bool, error)
	units      jam.UnitStore // nil: no ticket links
}

// lookup is the Dispatch write's credential lookup: credLookup, its lookups
// under one StoreLookupTimeout from ctx, or credExists.
func (d dispatchAPI) lookup(ctx context.Context) (func(string) (bool, error), context.CancelFunc) {
	if d.credLookup == nil {
		return func(name string) (bool, error) { return d.credExists != nil && d.credExists(name), nil }, func() {}
	}
	ctx, cancel := context.WithTimeout(ctx, jam.StoreLookupTimeout)
	return func(name string) (bool, error) { return d.credLookup(ctx, name) }, cancel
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

// dispatchFile is the requisitioner block a PUT writes: saved (nil when
// setting dispatch up) with s's fields over it. A field s leaves out keeps
// its saved value.
func dispatchFile(store jam.Store, saved *jam.ProjectRequisitioner, s DispatchSave) jam.RequisitionerFile {
	var f jam.RequisitionerFile
	if saved != nil {
		f = jam.RequisitionerFileOf(store, *saved)
	}
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = *v
		}
	}
	set(&f.Role, s.Role)
	set(&f.PollInterval, s.PollInterval)
	set(&f.PullRequests, s.PullRequests)
	set(&f.GitLabURL, s.GitLabURL)
	if s.MaxConcurrent != nil {
		f.MaxConcurrent = *s.MaxConcurrent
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
		if c.Status == jam.StatusLive && (c.Kind == "github" || c.Kind == "gitlab") {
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
	return &DispatchConfig{Role: r.Role, MaxConcurrent: r.MaxConcurrent, PollInterval: f.PollInterval,
		DefaultPoll: fmtDur(jam.DefaultRequisitionerPoll), PullRequests: f.PullRequests, GitLabURL: f.GitLabURL}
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
	write := func(what string, apply func(ctx context.Context, s *DispatchSave, p jam.Project) error) http.HandlerFunc {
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
			if err := apply(r.Context(), s, p); err != nil {
				apiFail(w, err, http.StatusBadRequest)
				return
			}
			log.Info("ui project "+what, "operator", jam.OperatorID(r), "project", project)
			answer(w, r, project)
		}
	}
	api.HandleFunc("PUT "+path, write("requisitioner set", func(ctx context.Context, s *DispatchSave, p jam.Project) error {
		f := dispatchFile(store, p.Requisitioner, *s)
		lookup, cancel := d.lookup(ctx)
		defer cancel()
		return jam.SetRequisitioner(store, p.Name, &f, lookup, d.units)
	}))
	api.HandleFunc("DELETE "+path, write("requisitioner removed", func(ctx context.Context, _ *DispatchSave, p jam.Project) error {
		lookup, cancel := d.lookup(ctx)
		defer cancel()
		return jam.SetRequisitioner(store, p.Name, nil, lookup, d.units)
	}))
}
