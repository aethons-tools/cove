package userui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// A unit of work's record and its events, read by its issue key or its id
// (the architecture book's work-units.md#api and
// work-unit-stream.md#events-api), from the units store alone.

const (
	eventsDefault = 100
	eventsMax     = 500
)

func (h *handler) workRoutes(mux *http.ServeMux) {
	// {key...}: a github key, owner/repo#<n>, has a slash; one never ends in
	// /events, as it ends in #<n>.
	mux.HandleFunc("GET /app/user/api/work/{key...}", h.apiWork)
	h.workWriteRoutes(mux)
}

// apiWork is GET api/work/{key}: the unit of work key in the viewer's
// projects, for one who may read it; any other key is not found.
// GET api/work/{key}/events is apiWorkEvents.
func (h *handler) apiWork(w http.ResponseWriter, r *http.Request) {
	p, ok := jam.ParticipantFrom(r)
	if !ok {
		writeAPIError(w, http.StatusForbidden, "forbidden", "sign in as a project member")
		return
	}
	key, events := strings.CutSuffix(r.PathValue("key"), "/events")
	if events {
		h.apiWorkEvents(w, r, p, key)
		return
	}
	st, held := h.heldUnit(p, key)
	if !held || !h.mayReadUnit(p, st) {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such unit of work")
		return
	}
	h.writeJSON(w, r, http.StatusOK, h.unitAnswer(r, p, func(id ident.ID) bool { return h.inProjects(p, id) }, st))
}

// apiWorkEvents is GET api/work/{key}/events?after=&limit=: the unit's
// events after seq after, oldest first, at most limit (default 100, at most
// 500), read as the unit is.
func (h *handler) apiWorkEvents(w http.ResponseWriter, r *http.Request, p jam.Participant, key string) {
	q := r.URL.Query()
	after, err := intParam(q.Get("after"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "after: not a number")
		return
	}
	limit, err := intParam(q.Get("limit"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "limit: not a number")
		return
	}
	switch {
	case limit <= 0:
		limit = eventsDefault
	case limit > eventsMax:
		limit = eventsMax
	}
	st, held := h.heldUnit(p, key)
	if !held || !h.mayReadUnit(p, st) {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such unit of work")
		return
	}
	out := WorkEvents{Events: []WorkEvent{}}
	for _, ev := range h.d.Units.Events(st.ID, after, int(limit)) {
		out.Events = append(out.Events, workEvent(ev))
	}
	h.writeJSON(w, r, http.StatusOK, out)
}

// workEvent is ev on the wire: its data as a JSON object, an
// issue.observed's body left out.
func workEvent(ev jam.UnitEvent) WorkEvent {
	data := map[string]any{}
	if b, err := json.Marshal(ev.Data); err == nil {
		_ = json.Unmarshal(b, &data) // null leaves it empty
	}
	if data == nil {
		data = map[string]any{}
	}
	if ev.Kind == jam.KindIssueObserved {
		delete(data, "body")
	}
	return WorkEvent{Seq: ev.Seq, Kind: string(ev.Kind), Source: ev.Source, Actor: ev.Actor, At: ev.At, Data: data}
}

// heldUnit is the unit the units store holds by key: by its id, or by its
// ref's key (or one it held before) among the units of p's projects. Each
// project's tracker connection is tried first, without reading its units.
func (h *handler) heldUnit(p jam.Participant, key string) (jam.UnitState, bool) {
	if h.d.Units == nil || key == "" {
		return jam.UnitState{}, false
	}
	if id, err := ident.Parse(key); err == nil && id.Kind() == ident.WorkUnit {
		return h.d.Units.Unit(id)
	}
	if u, ok := h.unitByKey(key); ok && u.Own() && h.inProjects(p, u.Project) {
		return u, true
	}
	var projs []jam.Project
	for _, name := range p.Projects {
		if proj, ok := h.d.Store.GetProject(name); ok {
			projs = append(projs, proj)
		}
	}
	tried := map[ident.ID]map[string]bool{}
	for _, proj := range projs {
		tried[proj.ID] = map[string]bool{}
		if c, ok := jam.ProjectTracker(h.d.Store, proj.ID); ok {
			tried[proj.ID][string(c.ID)] = true
			if u, ok := h.d.Units.UnitByRef(string(c.ID), key); ok && u.Project == proj.ID {
				return u, true
			}
		}
	}
	for _, proj := range projs {
		// UnitByRef needs the connection: try each other one the project's units have.
		tried := tried[proj.ID]
		for _, st := range h.d.Units.List(jam.UnitFilter{Project: proj.ID}) {
			if st.Ref == nil || tried[st.Ref.Connection] {
				continue
			}
			tried[st.Ref.Connection] = true
			if u, ok := h.d.Units.UnitByRef(st.Ref.Connection, key); ok && u.Project == proj.ID {
				return u, true
			}
		}
	}
	return jam.UnitState{}, false
}

// mayReadUnit reports whether p may read unit st: as p may read its work
// log, or, with no log yet, as a live member of its project.
func (h *handler) mayReadUnit(p jam.Participant, st jam.UnitState) bool {
	if st.Log == "" {
		usr, ok := h.d.Store.GetUser(p.UserID)
		return ok && usr.Status == jam.StatusLive && st.Project != "" && h.inProjects(p, st.Project) &&
			h.d.Store.IsMember(st.Project, p.UserID)
	}
	if h.d.Intercom == nil {
		return false
	}
	ch, ok := h.d.Store.GetChannel(st.Log)
	return ok && ch.Status == jam.StatusLive && h.inProjects(p, ch.ProjectID) && h.d.Intercom.CanSee(p.UserID, ch)
}

// inProjects reports whether project id is one of p's projects.
func (h *handler) inProjects(p jam.Participant, id ident.ID) bool {
	for _, name := range p.Projects {
		if proj, ok := h.d.Store.GetProject(name); ok && proj.ID == id {
			return true
		}
	}
	return false
}

// unitAnswer is unit st as viewer p sees it (a session's: the zero
// Participant, who may open no session view). Its key is jam.UnitState.Key's.
// The title falls back to the current worker's issue title. A parent or
// blocker in a project sees doesn't report is named by its key alone.
func (h *handler) unitAnswer(r *http.Request, p jam.Participant, sees func(project ident.ID) bool, st jam.UnitState) WorkUnit {
	u := WorkUnit{ID: string(st.ID), Key: st.Key(), Title: st.Title, Body: st.Body, URL: st.URL, Log: string(st.Log),
		Status: string(st.Status), Gone: string(st.Gone), Seq: st.Seq,
		Own: st.Own(), Priority: st.Priority, Labels: append([]string{}, st.Labels...), Owner: st.Owner, Lane: string(st.Lane),
		Blockers: []WorkRef{}, Children: []WorkRef{}}
	if st.Ref == nil {
		u.URL = ""
	}
	if proj, ok := h.d.Store.GetProject(string(st.Project)); ok {
		u.Project = proj.Name
	}
	if st.Reported != nil {
		u.State = st.Reported.State
	}
	if wk, ok := st.CurrentWorker(); ok && u.Title == "" {
		if inst, ok := h.d.Store.GetInstance(string(wk.Session)); ok {
			u.Title = inst.UnitTitle
		}
	}
	if st.Parent != "" {
		ref := h.unitRef(sees, st.Parent)
		u.Parent = &ref
	}
	for _, id := range st.Blockers {
		u.Blockers = append(u.Blockers, h.unitRef(sees, id))
	}
	if st.Project != "" {
		for _, c := range h.d.Units.List(jam.UnitFilter{Project: st.Project, Parent: st.ID}) {
			u.Children = append(u.Children, WorkRef{Key: c.Key(), Title: c.Title, Status: string(c.Status)})
		}
	}
	if st.Imported != nil {
		u.Imported = &WorkImported{Key: st.Imported.Key, URL: st.Imported.URL}
	}
	u.Workers, u.PullRequests = h.unitRows(r, p, st.Workers, st.PRs)
	u.Pages = h.unitPages(r.Context(), st)
	u.Spec = h.unitSpec(r.Context(), st)
	return u
}

// unitPages are the pages st names, each with its title and route when a
// page has its id; each only by its id when the books store can't be read
// (logged), so the page still shows.
func (h *handler) unitPages(ctx context.Context, st jam.UnitState) []WorkPage {
	out := []WorkPage{}
	if len(st.Pages) == 0 {
		return out
	}
	pages, err := jam.UnitPages(ctx, h.d.Trees, string(st.Project), st.Pages)
	if err != nil {
		h.lg.Warn("work API: books store failed", "unit", st.ID, "err", err)
	}
	proj, projOK := h.d.Store.GetProject(string(st.Project))
	for _, p := range pages {
		wp := WorkPage{ID: p.ID, Title: p.Title}
		if p.Named() && projOK {
			wp.URL = jam.BookPageRoute(proj.Name, p.Folder, p.ID, p.Title)
		}
		out = append(out, wp)
	}
	return out
}

// unitRef is unit id as a unit's page names it: by its id alone when the
// store doesn't hold it, by its key alone when its project isn't one sees
// reports.
func (h *handler) unitRef(sees func(project ident.ID) bool, id ident.ID) WorkRef {
	u, ok := h.d.Units.Unit(id)
	if !ok {
		return WorkRef{Key: string(id)}
	}
	if u.Project == "" || !sees(u.Project) {
		return WorkRef{Key: u.Key()}
	}
	return WorkRef{Key: u.Key(), Title: u.Title, Status: string(u.Status)}
}

// unitSpec is st's spec as its page shows it: nil when it has none, or
// when the books store can't be read (logged), so the page still shows.
func (h *handler) unitSpec(ctx context.Context, st jam.UnitState) *WorkSpec {
	if h.d.Books == nil {
		return nil
	}
	rq, ok, err := jam.UnitSpec(ctx, jam.ModelRequests{Trees: h.d.Trees}, st)
	if err != nil {
		h.lg.Warn("work API: books store failed", "unit", st.ID, "err", err)
		return nil
	}
	if !ok {
		return nil
	}
	spec := &WorkSpec{ID: rq.ID, Title: requestTitle(rq), State: string(rq.State), Version: rq.Version, Changes: []tree.Change{}}
	if proj, ok := h.d.Store.GetProject(string(st.Project)); ok {
		if model, err := jam.BooksModel(ctx, h.d.Trees, string(proj.ID)); err == nil && model == books.ModelTree {
			if snap, err := h.readTree(ctx, proj); err != nil {
				h.lg.Warn("work API: books store failed", "unit", st.ID, "err", err)
			} else {
				spec.Changes = nonNil(snap.Changes(rq.ID))
			}
		}
	}
	if proj, ok := h.d.Store.GetProject(string(st.Project)); ok {
		spec.URL = "/app/user/p/" + url.PathEscape(proj.Name) + "/books?v=" + url.QueryEscape(rq.ID)
	}
	return spec
}

// unitRows are a unit's workers and pull requests as viewer p sees them:
// each worker's view linked when p may open it.
func (h *handler) unitRows(r *http.Request, p jam.Participant, workers []jam.UnitWorker, prs []jam.UnitPR) ([]UnitWorker, []UnitPR) {
	ws, ps := []UnitWorker{}, []UnitPR{}
	for _, wk := range workers {
		row := UnitWorker{Session: string(wk.Session), Label: wk.Label, Started: timePtr(wk.Started), Current: !wk.Stopped}
		if wk.Stopped {
			row.Stopped = timePtr(wk.StoppedAt)
		}
		if _, ok := h.viewedSession(r, p, string(wk.Session)); ok {
			row.View = h.sessionViewPath(r.Context(), wk.Session)
		}
		ws = append(ws, row)
	}
	for _, pr := range prs {
		row := UnitPR{URL: pr.URL, Number: pr.Number, Title: pr.Title, State: string(pr.State), ReportedAt: pr.ReportedAt}
		if ci := pr.CI; ci != nil {
			row.CI = &UnitCI{Result: string(ci.Result), SHA: ci.SHA, Failed: append([]string{}, ci.Failed...), Link: ci.Link, ChangedAt: ci.ChangedAt}
		}
		ps = append(ps, row)
	}
	return ws, ps
}

// sessionViewPath is session id's view in the app, by its short id when it
// has one.
func (h *handler) sessionViewPath(ctx context.Context, id ident.ID) string {
	if s := h.shortID(ctx, string(id)); s != "" {
		return "/app/user/s/" + s
	}
	return "/app/user/s/" + string(id)
}

// timePtr is t, nil when zero.
func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
