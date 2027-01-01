package userui

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// The Work tab's tree, GET api/work, and its saved grouping and sorting,
// GET and PUT api/prefs/work-tree (the architecture book's member tabs
// page, The work tree).

// The tree's saved grouping and sorting; the first of each is the default.
var (
	workTreeGroups = []string{"state", "project", "none"}
	workTreeSorts  = []string{"priority", "key", "changed"}
)

// apiWorkTree is GET api/work?project=&closed=1: a row for each unit of
// the viewer's projects (only those named, when project is given) that they
// may read, by key; units done or canceled only with closed=1.
func (h *handler) apiWorkTree(w http.ResponseWriter, r *http.Request) {
	p, ok := jam.ParticipantFrom(r)
	if !ok {
		writeAPIError(w, http.StatusForbidden, "forbidden", "sign in as a project member")
		return
	}
	q := r.URL.Query()
	named := q["project"]
	closed := q.Get("closed") == "1"
	out := WorkTree{Units: []WorkTreeRow{}}
	if h.d.Units == nil {
		h.writeJSON(w, r, http.StatusOK, out)
		return
	}
	gone := false
	var units []jam.UnitState
	for _, name := range p.Projects {
		if len(named) > 0 && !slices.Contains(named, name) {
			continue
		}
		proj, ok := h.d.Store.GetProject(name)
		if !ok {
			continue
		}
		for _, u := range h.d.Units.List(jam.UnitFilter{Project: proj.ID, Gone: &gone}) {
			if !closed && (u.Status == jam.UnitDone || u.Status == jam.UnitCanceled) {
				continue
			}
			if h.mayReadUnit(p, u) {
				units = append(units, u)
			}
		}
	}
	var logs []ident.ID
	for _, u := range units {
		if u.Log != "" {
			logs = append(logs, u.Log)
		}
	}
	views := jam.AttentionIn(h.d.Store, h.d.Intercom, h.d.Log, p.UserID, logs)
	specs := h.specStates(r.Context(), units)
	places := h.mapStatuses(r.Context(), units, closed)
	sees := func(id ident.ID) bool { return h.inProjects(p, id) }
	for _, u := range units {
		row := h.workTreeRow(sees, u)
		if v, ok := views[u.Log]; ok && u.Log != "" {
			row.Unread, row.NeedsYou = v.Unread, v.NeedsYou
		}
		if state, ok := specs[u.ID]; ok {
			row.Spec = &WorkTreeSpec{State: state}
		}
		if pl, ok := places[u.ID]; ok {
			row.MapStatus, row.WaitsOn = pl.status, pl.waitsOn
		}
		out.Units = append(out.Units, row)
	}
	slices.SortStableFunc(out.Units, func(a, b WorkTreeRow) int {
		return cmp.Or(cmp.Compare(a.Project, b.Project), cmp.Compare(a.Key, b.Key))
	})
	h.writeJSON(w, r, http.StatusOK, out)
}

// workTreeRow is unit u's row, but for its spec, unread, and needsYou. The
// title falls back to the current worker's issue title, as unitAnswer's.
func (h *handler) workTreeRow(sees func(project ident.ID) bool, u jam.UnitState) WorkTreeRow {
	row := WorkTreeRow{Key: u.Key(), Title: u.Title, Status: string(u.Status), Priority: u.Priority, Lane: string(u.Lane), Changed: u.Updated}
	if proj, ok := h.d.Store.GetProject(string(u.Project)); ok {
		row.Project = proj.Name
	}
	if u.Parent != "" {
		ref := h.unitRef(sees, u.Parent)
		row.Parent = &ref
	}
	if wk, ok := u.CurrentWorker(); ok {
		if inst, ok := h.d.Store.GetInstance(string(wk.Session)); ok {
			if row.Title == "" {
				row.Title = inst.UnitTitle
			}
			if card, ok := h.card(inst); ok {
				row.Worker = &WorkWorker{ID: inst.ActorID, Label: card.Name, State: card.State}
			}
		}
	}
	return row
}

// specStates is the state of each of units' specs, by unit, as
// jam.UnitSpec finds them: the request on the unit, else the one whose id
// is its key (jam.RequestID) and that is on no other unit. It reads each
// project's requests once; a project whose books can't be read (logged)
// shows no specs, so the tree still shows.
func (h *handler) specStates(ctx context.Context, units []jam.UnitState) map[ident.ID]string {
	out := map[ident.ID]string{}
	if h.d.Books == nil {
		return out
	}
	byProject := map[ident.ID][]jam.UnitState{}
	for _, u := range units {
		if u.Project != "" {
			byProject[u.Project] = append(byProject[u.Project], u)
		}
	}
	for project, us := range byProject {
		model, err := jam.BooksModel(ctx, h.d.Trees, string(project))
		if err != nil {
			h.lg.Warn("work tree: books store failed", "project", project, "err", err)
			continue
		}
		if model != books.ModelTree {
			continue // not on the block model: no specs
		}
		reqs, err := h.d.Trees.TreeRequests(ctx, string(project))
		if err != nil {
			h.lg.Warn("work tree: books store failed", "project", project, "err", err)
			continue
		}
		byUnit, byID := map[string]books.TreeRequest{}, map[string]books.TreeRequest{}
		for _, rq := range reqs { // by id: a unit's first is its spec
			if _, dup := byUnit[rq.Unit]; rq.Unit != "" && !dup {
				byUnit[rq.Unit] = rq
			}
			byID[rq.ID] = rq
		}
		for _, u := range us {
			rq, ok := byUnit[string(u.ID)]
			if !ok {
				rq, ok = byID[jam.RequestID(u)]
				ok = ok && (rq.Unit == "" || rq.Unit == string(u.ID))
			}
			if ok {
				out[u.ID] = string(rq.State)
			}
		}
	}
	return out
}

// mapStatuses is, by unit, where the status view puts each of units'
// tickets and what it waits on, as boardStatuses classifies its project's
// board: with closed, its board's every done ticket too. A canceled unit,
// one its board doesn't list, and every unit of a project with no board or
// whose board or books can't be read (logged, at most once per
// boardWarnEvery for each project) have none, so the tree still shows.
func (h *handler) mapStatuses(ctx context.Context, units []jam.UnitState, closed bool) map[ident.ID]ticketPlace {
	out := map[ident.ID]ticketPlace{}
	if h.d.Status == nil {
		return out
	}
	byProject := map[ident.ID]map[string]ident.ID{} // a unit's id by its key
	for _, u := range units {
		if u.Project == "" || u.Status == jam.UnitCanceled {
			continue
		}
		if byProject[u.Project] == nil {
			byProject[u.Project] = map[string]ident.ID{}
		}
		byProject[u.Project][u.Key()] = u.ID
	}
	now := time.Now()
	doneSince := now // without closed, the tree has no done units
	if closed {
		doneSince = time.Time{}
	}
	for project, ids := range byProject {
		proj, ok := h.d.Store.GetProject(string(project))
		if !ok {
			continue
		}
		places, err := h.boardStatuses(ctx, proj, doneSince, now)
		if err != nil && !errors.Is(err, ErrNoBoard) {
			if h.boardWarns.due(project, now) {
				h.lg.Warn("work tree: status view failed", "project", proj.Name, "err", err)
			}
			continue
		}
		h.boardWarns.ok(project)
		if err != nil {
			continue
		}
		for key, pl := range places {
			if id, ok := ids[key]; ok {
				out[id] = pl
			}
		}
	}
	return out
}

// boardWarnEvery is how often mapStatuses logs that one project's board or
// books still can't be read: the tree is polled by every open client.
const boardWarnEvery = 15 * time.Minute

// warnLimiter rate-limits a warning per project: due reports true at most
// once per boardWarnEvery for a project, and at once again after ok.
// Its zero value is ready to use; it is safe for concurrent use.
type warnLimiter struct {
	mu   sync.Mutex
	last map[ident.ID]time.Time // when each failing project last warned
}

// due reports whether project's warning is due at now, and if so records it.
func (l *warnLimiter) due(project ident.ID, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if at, ok := l.last[project]; ok && now.Sub(at) < boardWarnEvery {
		return false
	}
	if l.last == nil {
		l.last = map[ident.ID]time.Time{}
	}
	l.last[project] = now
	return true
}

// ok forgets project's failure: its next one warns at once.
func (l *warnLimiter) ok(project ident.ID) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.last, project)
}

// apiWorkTreePrefs is GET api/prefs/work-tree: the viewer's saved grouping
// and sorting, state and priority when none is saved.
func (h *handler) apiWorkTreePrefs(w http.ResponseWriter, r *http.Request) {
	p, ok := jam.ParticipantFrom(r)
	if !ok {
		writeAPIError(w, http.StatusForbidden, "forbidden", "sign in as a project member")
		return
	}
	prefs := WorkTreePrefs{Group: workTreeGroups[0], Sort: workTreeSorts[0]}
	if raw, ok := h.d.Store.UserPref(p.UserID, jam.PrefWorkTree); ok {
		var saved WorkTreePrefs
		if json.Unmarshal(raw, &saved) == nil {
			if slices.Contains(workTreeGroups, saved.Group) {
				prefs.Group = saved.Group
			}
			if slices.Contains(workTreeSorts, saved.Sort) {
				prefs.Sort = saved.Sort
			}
		}
	}
	h.writeJSON(w, r, http.StatusOK, prefs)
}

// apiPutWorkTreePrefs is PUT api/prefs/work-tree: saves the viewer's
// grouping and sorting.
func (h *handler) apiPutWorkTreePrefs(w http.ResponseWriter, r *http.Request) {
	var req WorkTreePrefs
	if !decodeJSON(w, r, &req) {
		return
	}
	p, ok := jam.ParticipantFrom(r)
	if !ok {
		writeAPIError(w, http.StatusForbidden, "forbidden", "sign in as a project member")
		return
	}
	if !slices.Contains(workTreeGroups, req.Group) || !slices.Contains(workTreeSorts, req.Sort) {
		writeAPIError(w, http.StatusBadRequest, "bad_request", `group is "state", "project", or "none"; sort is "priority", "key", or "changed"`)
		return
	}
	raw, _ := json.Marshal(req)
	if err := h.d.Store.PutUserPref(p.UserID, jam.PrefWorkTree, raw); err != nil {
		h.lg.Error("userui work tree prefs save failed", "error", err.Error())
		writeAPIError(w, http.StatusInternalServerError, "internal", "couldn't save the preferences")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
