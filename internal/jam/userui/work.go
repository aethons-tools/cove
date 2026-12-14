package userui

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// A unit of work's record and its events, read by its issue key or its id
// (metafore/books/architecture/usage/jam/work-units.md#api and
// work-unit-stream.md#events-api). The units store answers for the units it
// holds; today's work_units record answers for the rest.

const (
	eventsDefault = 100
	eventsMax     = 500
)

func (h *handler) workRoutes(mux *http.ServeMux) {
	// {key...}: a github key, owner/repo#<n>, has a slash; one never ends in
	// /events, as it ends in #<n>.
	mux.HandleFunc("GET /app/user/api/work/{key...}", h.apiWork)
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
	if st, held := h.heldUnit(p, key); held {
		if !h.mayReadUnit(p, st) {
			writeAPIError(w, http.StatusNotFound, "not_found", "no such unit of work")
			return
		}
		writeJSON(w, http.StatusOK, h.unitAnswer(r, p, st))
		return
	}
	log, ok := h.workLog(p, key)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such unit of work")
		return
	}
	writeJSON(w, http.StatusOK, h.workUnit(r, p, log))
}

// apiWorkEvents is GET api/work/{key}/events?after=&limit=: the unit's
// events after seq after, oldest first, at most limit (default 100, at most
// 500), read as the unit is. A unit only in today's record has none.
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
	out := WorkEvents{Events: []WorkEvent{}}
	st, held := h.heldUnit(p, key)
	switch {
	case held && h.mayReadUnit(p, st):
		for _, ev := range h.d.Units.Events(st.ID, after, int(limit)) {
			out.Events = append(out.Events, workEvent(ev))
		}
	case held:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such unit of work")
		return
	default:
		if _, ok := h.workLog(p, key); !ok {
			writeAPIError(w, http.StatusNotFound, "not_found", "no such unit of work")
			return
		}
	}
	writeJSON(w, http.StatusOK, out)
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
// ref's key (or one it held before) among the units of p's projects.
func (h *handler) heldUnit(p jam.Participant, key string) (jam.UnitState, bool) {
	if h.d.Units == nil || key == "" {
		return jam.UnitState{}, false
	}
	if id, err := ident.Parse(key); err == nil && id.Kind() == ident.WorkUnit {
		return h.d.Units.Unit(id)
	}
	for _, name := range p.Projects {
		proj, ok := h.d.Store.GetProject(name)
		if !ok {
			continue
		}
		// UnitByRef needs the connection: try each one the project's units have.
		tried := map[string]bool{}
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

// workLog is the live work log of issue key in p's projects that p may read.
func (h *handler) workLog(p jam.Participant, key string) (jam.Channel, bool) {
	if h.d.Intercom == nil || key == "" {
		return jam.Channel{}, false
	}
	for _, name := range p.Projects {
		proj, ok := h.d.Store.GetProject(name)
		if !ok {
			continue
		}
		for _, ch := range h.d.Store.ListChannels(proj.ID, jam.SourceWork) {
			if workKey(ch) == key && h.d.Intercom.CanSee(p.UserID, ch) {
				return ch, true
			}
		}
	}
	return jam.Channel{}, false
}

// unitAnswer is unit st as viewer p sees it. A native unit's key is its id.
// The title falls back to the current worker's issue title.
func (h *handler) unitAnswer(r *http.Request, p jam.Participant, st jam.UnitState) WorkUnit {
	u := WorkUnit{ID: string(st.ID), Key: string(st.ID), Title: st.Title, URL: st.URL, Log: string(st.Log),
		Status: string(st.Status), Gone: string(st.Gone)}
	if st.Ref != nil {
		u.Key = st.Ref.Key
	} else {
		u.URL = ""
	}
	if st.Reported != nil {
		u.State = st.Reported.State
	}
	if wk, ok := st.CurrentWorker(); ok && u.Title == "" {
		if inst, ok := h.d.Store.GetInstance(string(wk.Session)); ok {
			u.Title = inst.UnitTitle
		}
	}
	u.Workers, u.PullRequests = h.unitRows(r, p, st.Workers, st.PRs)
	return u
}

// workUnit is log's unit, from today's record, as viewer p sees it. The
// title falls back to the current worker's issue title.
func (h *handler) workUnit(r *http.Request, p jam.Participant, log jam.Channel) WorkUnit {
	rec, _ := h.d.Store.WorkUnit(log.ID)
	u := WorkUnit{Key: workKey(log), Title: rec.Issue.Title, URL: rec.Issue.URL, Log: string(log.ID), State: rec.State}
	if u.Title == "" && log.Worker != "" {
		if inst, ok := h.d.Store.GetInstance(string(log.Worker)); ok {
			u.Title = inst.UnitTitle
		}
	}
	u.Workers, u.PullRequests = h.unitRows(r, p, rec.Workers, rec.PRs)
	return u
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
			row.View = sessionViewPath(wk.Session)
		}
		ws = append(ws, row)
	}
	for _, pr := range prs {
		ps = append(ps, UnitPR{URL: pr.URL, Number: pr.Number, Title: pr.Title, State: string(pr.State), ReportedAt: pr.ReportedAt})
	}
	return ws, ps
}

// sessionViewPath is session id's view in the app.
func sessionViewPath(id ident.ID) string { return "/app/user/s/" + string(id) }

// timePtr is t, nil when zero.
func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}
