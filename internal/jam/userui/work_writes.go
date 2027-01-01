package userui

import (
	"cmp"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/ticketkey"
)

// Members and sessions create and change units of work, and list them
// (the architecture book's work-units.md, "Writes"): item_create, item_edit,
// item_move, item_read and item_list, as the Jam app's routes for a member
// and as /squawks/work for a session in its own project (SessionWork). Every
// write is a UnitStore event; a refused one appends nothing and answers 422
// with the rule it breaks.

// workListMax is the most units item_list answers.
const workListMax = 200

// workCaller is who writes: a member, or a session in its project.
type workCaller struct {
	p     jam.Participant // a member's; zero for a session
	actor string          // the events' actor: user:<name> or session:<label>
	from  ident.ID        // a move's note's author in the work log
	// projects are the projects whose units the caller may name as a
	// parent, a blocker or a filter: a member's projects, a session's own.
	projects []ident.ID
}

// sees reports whether c may name a unit of project (c.projects).
func (c workCaller) sees(project ident.ID) bool { return slices.Contains(c.projects, project) }

// workRetries is how many times a write without a seq reads the unit again
// when another write lands between its read and its append.
const workRetries = 5

func (h *handler) workWriteRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /app/user/api/projects/{project}/work", h.apiWorkCreate)
	mux.HandleFunc("GET /app/user/api/projects/{project}/work", h.apiWorkList)
	mux.HandleFunc("PATCH /app/user/api/work/{key...}", h.apiWorkEdit)
	// {key...}/status: a github key, owner/repo#<n>, never ends in /status.
	mux.HandleFunc("POST /app/user/api/work/{key...}", h.apiWorkMove)
}

// workMember is the member calling a work route, and the project its
// {project} names when it has one: a project of theirs, else not found.
func (h *handler) workMember(w http.ResponseWriter, r *http.Request) (workCaller, jam.Project, bool) {
	p, ok := jam.ParticipantFrom(r)
	if !ok {
		writeAPIError(w, http.StatusForbidden, "forbidden", "sign in as a project member")
		return workCaller{}, jam.Project{}, false
	}
	c := workCaller{p: p, actor: "user:" + p.Name, from: p.UserID, projects: h.projectIDs(p)}
	name := r.PathValue("project")
	if name == "" {
		return c, jam.Project{}, true
	}
	proj, ok := h.d.Store.GetProject(name)
	if !ok || !slices.Contains(p.Projects, name) || h.d.Units == nil {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such project")
		return workCaller{}, jam.Project{}, false
	}
	return c, proj, true
}

// memberUnit is the unit key names, in a project of member c's; any other
// key is not found.
func (h *handler) memberUnit(w http.ResponseWriter, c workCaller, key string) (jam.UnitState, bool) {
	u, ok := h.heldUnit(c.p, key)
	if !ok || u.Project == "" || !h.inProjects(c.p, u.Project) {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such unit of work")
		return jam.UnitState{}, false
	}
	return u, true
}

// apiWorkCreate is POST api/projects/{project}/work: item_create.
func (h *handler) apiWorkCreate(w http.ResponseWriter, r *http.Request) {
	var req WorkCreate
	if !decodeJSON(w, r, &req) {
		return
	}
	c, proj, ok := h.workMember(w, r)
	if !ok {
		return
	}
	h.createItem(w, r, c, proj, req)
}

// apiWorkList is GET api/projects/{project}/work: item_list.
func (h *handler) apiWorkList(w http.ResponseWriter, r *http.Request) {
	if c, proj, ok := h.workMember(w, r); ok {
		h.listItems(w, r, c, proj)
	}
}

// apiWorkEdit is PATCH api/work/{key}: item_edit.
func (h *handler) apiWorkEdit(w http.ResponseWriter, r *http.Request) {
	var req WorkEdit
	if !decodeJSON(w, r, &req) {
		return
	}
	c, _, ok := h.workMember(w, r)
	if !ok {
		return
	}
	if u, ok := h.memberUnit(w, c, r.PathValue("key")); ok {
		h.editItem(w, r, c, u, req)
	}
}

// apiWorkMove is POST api/work/{key}/status: item_move.
func (h *handler) apiWorkMove(w http.ResponseWriter, r *http.Request) {
	key, ok := strings.CutSuffix(r.PathValue("key"), "/status")
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such route")
		return
	}
	var req WorkMove
	if !decodeJSON(w, r, &req) {
		return
	}
	c, _, ok := h.workMember(w, r)
	if !ok {
		return
	}
	if u, ok := h.memberUnit(w, c, key); ok {
		h.moveItem(w, r, c, u, req)
	}
}

// SessionWork is the unit tools' routes for sessions (jam.SessionWork) over
// d: a session reads and writes only its own project's units, and reads one
// as the work API answers it.
func SessionWork(d Deps, lg *slog.Logger) jam.SessionWork {
	return sessionWork{h: newHandler(d, lg)}
}

type sessionWork struct{ h *handler }

// ServeWork implements jam.SessionWork: rest "" is GET (item_list) or POST
// (item_create); rest /{key} is GET (item_read) or POST (item_edit, a
// WorkEdit); rest /{key}/status is POST (item_move).
func (s sessionWork) ServeWork(w http.ResponseWriter, r *http.Request, inst jam.Instance, p jam.Project, rest string) {
	h := s.h
	if h.d.Units == nil {
		writeAPIError(w, http.StatusServiceUnavailable, "unavailable", "units of work aren't kept on this jam")
		return
	}
	c := workCaller{actor: "session:" + cmp.Or(inst.Name, inst.ActorID), from: ident.ID(inst.ActorID),
		projects: []ident.ID{p.ID}}
	if rest == "" || rest == "/" {
		switch r.Method {
		case http.MethodGet:
			h.listItems(w, r, c, p)
		case http.MethodPost:
			var req WorkCreate
			if decodeJSON(w, r, &req) {
				h.createItem(w, r, c, p, req)
			}
		default:
			writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET or POST")
		}
		return
	}
	key, move := strings.CutSuffix(strings.TrimPrefix(rest, "/"), "/status")
	u, ok := h.unitByKey([]ident.ID{p.ID}, key)
	if !ok || u.Project != p.ID {
		u, ok = jam.ItemUnit(h.d.Units, p.ID, key) // a tracker-backed unit, by its issue key
	}
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such unit of work in your project")
		return
	}
	switch {
	case r.Method == http.MethodGet && !move:
		h.writeJSON(w, r, http.StatusOK, h.unitAnswer(r, c.p, c.sees, u))
	case r.Method == http.MethodPost && move:
		var req WorkMove
		if decodeJSON(w, r, &req) {
			h.moveItem(w, r, c, u, req)
		}
	case r.Method == http.MethodPost:
		var req WorkEdit
		if decodeJSON(w, r, &req) {
			h.editItem(w, r, c, u, req)
		}
	default:
		writeAPIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET or POST")
	}
}

// unitByKey is the unit key names: by its wrk_ id, in any project, else by
// its key or an alias among the units of projects (UnitStore.UnitByKey).
func (h *handler) unitByKey(projects []ident.ID, key string) (jam.UnitState, bool) {
	if h.d.Units == nil || key == "" {
		return jam.UnitState{}, false
	}
	if id, err := ident.Parse(key); err == nil && id.Kind() == ident.WorkUnit {
		return h.d.Units.Unit(id)
	}
	if c, err := ticketkey.Canonical(key); err == nil {
		key = c
	}
	return h.d.Units.UnitByKey(projects, key)
}

// seenUnit is the unit key names in a project c sees.
func (h *handler) seenUnit(c workCaller, key string) (jam.UnitState, bool) {
	u, ok := h.unitByKey(c.projects, strings.TrimSpace(key))
	return u, ok && u.Project != "" && c.sees(u.Project)
}

// unitIDs are the ids of the units keys name in the projects c sees, or a
// refusal naming the one that names none.
func (h *handler) unitIDs(c workCaller, what string, keys []string) ([]ident.ID, error) {
	ids := []ident.ID{}
	for _, k := range keys {
		u, ok := h.seenUnit(c, k)
		if !ok {
			return nil, fmt.Errorf("%s %q: no such unit: %w", what, k, jam.ErrUnitRefused)
		}
		ids = append(ids, u.ID)
	}
	return ids, nil
}

// unitID is unitIDs for one key; "" is none.
func (h *handler) unitID(c workCaller, what, key string) (ident.ID, error) {
	if key == "" {
		return "", nil
	}
	ids, err := h.unitIDs(c, what, []string{key})
	if err != nil {
		return "", err
	}
	return ids[0], nil
}

// createItem is item_create: a unit in proj with its next key.
func (h *handler) createItem(w http.ResponseWriter, r *http.Request, c workCaller, proj jam.Project, req WorkCreate) {
	if _, ok := jam.ProjectKeyPrefixes(h.d.Store)(proj.ID); !ok {
		writeAPIError(w, http.StatusUnprocessableEntity, "refused",
			fmt.Sprintf("project %s has no key-prefix in its work block, so Jam can't key a new unit: an operator sets work.key-prefix first", proj.Name))
		return
	}
	f := jam.UnitFields{Title: req.Title, Body: req.Body, Priority: req.Priority, Labels: req.Labels, Pages: pageIDs(req.Pages), Owner: req.Owner,
		Lane: jam.UnitLane(req.Lane), Status: jam.UnitStatus(req.Status)}
	var err error
	if f.Parent, err = h.unitID(c, "parent", req.Parent); err != nil {
		h.workRefused(w, err)
		return
	}
	if len(req.Blockers) > 0 {
		if f.Blockers, err = h.unitIDs(c, "blocker", req.Blockers); err != nil {
			h.workRefused(w, err)
			return
		}
	}
	st, err := h.d.Units.Create(r.Context(), proj.ID, f, c.actor)
	if err != nil {
		h.workRefused(w, err)
		return
	}
	h.writeJSON(w, r, http.StatusOK, h.unitAnswer(r, c.p, c.sees, st))
}

// editItem is item_edit: one unit.edited with the fields req gives that
// differ from the unit's, none when none does. With req's seq, it appends
// only while the unit is still at it; without, it appends while the unit
// is at the seq it read, and reads it again when another write landed in
// between, so the fields it compares, and the lists add_ and remove_
// change, are the unit's as it appends.
func (h *handler) editItem(w http.ResponseWriter, r *http.Request, c workCaller, u jam.UnitState, req WorkEdit) {
	for try := 1; ; try++ {
		d, err := h.editOf(c, u, req.Fields)
		if err != nil {
			h.workRefused(w, err)
			return
		}
		if d == (jam.UnitEditedData{}) {
			h.writeJSON(w, r, http.StatusOK, h.unitAnswer(r, c.p, c.sees, u))
			return
		}
		ev := jam.NewUnitEvent(jam.UnitSourceJam, time.Now(), d)
		ev.Actor = c.actor
		if req.ID != "" {
			// Its own kind's prefix: a caller's id never takes another event's,
			// such as the cutover's.
			ev.ID = "edit:" + req.ID
		}
		seq := u.Seq
		if req.Seq != nil {
			seq = *req.Seq
		}
		st, err := h.d.Units.AppendAt(r.Context(), u.ID, seq, ev)
		if errors.Is(err, jam.ErrUnitMoved) && req.Seq == nil && try < workRetries {
			if u, err = h.reread(u.ID); err == nil {
				continue
			}
		}
		if err != nil {
			h.workRefused(w, err)
			return
		}
		h.writeJSON(w, r, http.StatusOK, h.unitAnswer(r, c.p, c.sees, st))
		return
	}
}

// reread is unit id as the store holds it now.
func (h *handler) reread(id ident.ID) (jam.UnitState, error) {
	u, ok := h.d.Units.Unit(id)
	if !ok {
		return u, fmt.Errorf("unit %s: %w", id, jam.ErrNotFound)
	}
	return u, nil
}

// editOf is the unit.edited f makes of u: the fields that differ.
func (h *handler) editOf(c workCaller, u jam.UnitState, f WorkEditFields) (jam.UnitEditedData, error) {
	var d jam.UnitEditedData
	if f.Title != nil && *f.Title != u.Title {
		d.Title = f.Title
	}
	if f.Body != nil && *f.Body != u.Body {
		d.Body = f.Body
	}
	if f.Parent != nil {
		id, err := h.unitID(c, "parent", strings.TrimSpace(*f.Parent))
		if err != nil {
			return d, err
		}
		if id != u.Parent {
			d.Parent = &id
		}
	}
	if f.Blockers != nil || len(f.AddBlockers) > 0 || len(f.RemoveBlockers) > 0 {
		var whole *[]ident.ID
		if f.Blockers != nil {
			ids, err := h.unitIDs(c, "blocker", *f.Blockers)
			if err != nil {
				return d, err
			}
			// The whole list keeps the blockers in projects c can't see,
			// as remove_blockers can't name them; a dangling id goes.
			kept := slices.DeleteFunc(slices.Clone(u.Blockers), func(id ident.ID) bool {
				b, ok := h.d.Units.Unit(id)
				return !ok || b.Project == "" || c.sees(b.Project)
			})
			ids = append(kept, ids...)
			whole = &ids
		}
		add, err := h.unitIDs(c, "blocker", f.AddBlockers)
		if err != nil {
			return d, err
		}
		remove, err := h.unitIDs(c, "blocker", f.RemoveBlockers)
		if err != nil {
			return d, err
		}
		if b := editedList(u.Blockers, whole, add, remove); !slices.Equal(b, u.Blockers) {
			d.Blockers = &b
		}
	}
	if f.Labels != nil || len(f.AddLabels) > 0 || len(f.RemoveLabels) > 0 {
		if l := editedList(u.Labels, f.Labels, f.AddLabels, f.RemoveLabels); !slices.Equal(l, u.Labels) {
			d.Labels = &l
		}
	}
	if f.Pages != nil || len(f.AddPages) > 0 || len(f.RemovePages) > 0 {
		var whole *[]string
		if f.Pages != nil {
			ids := pageIDs(*f.Pages)
			whole = &ids
		}
		if p := editedList(u.Pages, whole, pageIDs(f.AddPages), pageIDs(f.RemovePages)); !slices.Equal(p, u.Pages) {
			d.Pages = &p
		}
	}
	if f.Priority != nil && *f.Priority != u.Priority {
		d.Priority = f.Priority
	}
	if f.Owner != nil && *f.Owner != u.Owner {
		d.Owner = f.Owner
	}
	if f.Lane != nil && jam.UnitLane(*f.Lane) != u.Lane {
		lane := jam.UnitLane(*f.Lane)
		d.Lane = &lane
	}
	return d, nil
}

// pageIDs are ids, each trimmed, without the empty ones and repeats; nil
// for none.
func pageIDs(ids []string) []string {
	var out []string
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// editedList is cur, or whole when given, with add appended (each not in it
// yet) and remove taken out; never nil, so an event clears a list.
func editedList[T comparable](cur []T, whole *[]T, add, remove []T) []T {
	out := slices.Clone(cur)
	if whole != nil {
		out = slices.Clone(*whole)
	}
	for _, v := range add {
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	out = slices.DeleteFunc(out, func(v T) bool { return slices.Contains(remove, v) })
	if out == nil {
		out = []T{}
	}
	return out
}

// moveItem is item_move: status.moved, when req's status differs from the
// unit's, appended while the unit is at the seq it read (read again when
// another write landed in between), and its note posted to the unit's work
// log; a note with no move is posted too, saying so, unless it retries a
// move that landed: that posts the move's note. The event and the note
// share one id: req's, so that a retry of either adds nothing, else a new
// one.
func (h *handler) moveItem(w http.ResponseWriter, r *http.Request, c workCaller, u jam.UnitState, req WorkMove) {
	to := jam.UnitStatus(strings.TrimSpace(req.Status))
	note := strings.TrimSpace(req.Note)
	id := ident.New(ident.WorkUnit).Body()
	if req.ID != "" {
		// Its own kind's prefix, as an edit's: a caller's id never takes
		// another event's.
		id = "move:" + req.ID
	}
	for try := 1; ; try++ {
		if to == u.Status {
			if note != "" {
				body := fmt.Sprintf("%s stays **%s**.\n\n%s", u.Key(), to, note)
				if moved, ok := h.movedBy(u.ID, req.ID, id); ok {
					// A retry of a move that landed: its note as the move
					// would have posted it.
					body = movedNote(u.Key(), moved.From, moved.Status, note)
				}
				u = h.postNote(u, c, id, body)
			}
			h.writeJSON(w, r, http.StatusOK, h.unitAnswer(r, c.p, c.sees, u))
			return
		}
		ev := jam.NewUnitEvent(jam.UnitSourceJam, time.Now(), jam.StatusMovedData{Status: to, From: u.Status, Note: req.Note})
		ev.ID, ev.Actor = id, c.actor
		st, err := h.d.Units.AppendAt(r.Context(), u.ID, u.Seq, ev)
		if errors.Is(err, jam.ErrUnitMoved) && try < workRetries {
			if u, err = h.reread(u.ID); err == nil {
				continue
			}
		}
		if err != nil {
			h.workRefused(w, err)
			return
		}
		if note != "" {
			st = h.postNote(st, c, ev.ID, movedNote(st.Key(), u.Status, to, note))
		}
		h.writeJSON(w, r, http.StatusOK, h.unitAnswer(r, c.p, c.sees, st))
		return
	}
}

// movedNote is the work-log note of a move of the unit key from from to to.
func movedNote(key string, from, to jam.UnitStatus, note string) string {
	return fmt.Sprintf("Moved %s from %s to **%s**.\n\n%s", key, from, to, note)
}

// movedBy is the data of unit's status.moved event id, when the caller gave
// an id (reqID) and the unit has that event: the move a retry repeats.
func (h *handler) movedBy(unit ident.ID, reqID, id string) (jam.StatusMovedData, bool) {
	if reqID == "" {
		return jam.StatusMovedData{}, false
	}
	for _, ev := range h.d.Units.Events(unit, 0, 0) {
		if d, ok := ev.Data.(jam.StatusMovedData); ok && ev.ID == id && ev.Kind == jam.KindStatusMoved {
			return d, true
		}
	}
	return jam.StatusMovedData{}, false
}

// postNote posts body, from c, to u's work log as entry move:<unit>:<id>,
// and is u as the store holds it then: with its log, when the post made it.
// A failed post is logged; the move stands.
func (h *handler) postNote(u jam.UnitState, c workCaller, id, body string) jam.UnitState {
	if h.d.Intercom == nil {
		return u
	}
	m := intercom.Squawk{ID: "move:" + string(u.ID) + ":" + id, From: c.from, ContentType: intercom.ContentMarkdown, Body: body}
	if err := h.d.Intercom.PostToUnit(u, m); err != nil && !errors.Is(err, intercom.ErrDuplicateID) {
		h.lg.Warn("work API: posting a move's note to the work log failed", "unit", u.ID, "err", err)
	}
	if now, ok := h.d.Units.Unit(u.ID); ok {
		return now
	}
	return u
}

// listItems is item_list: proj's units that match the query's status (one,
// or several comma-separated), lane (none for none), parent (a key in a
// project c sees), owner,
// label (each one given), page (a page id its pages name), and text (in the key or the title), newest first,
// at most workListMax.
func (h *handler) listItems(w http.ResponseWriter, r *http.Request, c workCaller, proj jam.Project) {
	q := r.URL.Query()
	f := jam.UnitFilter{Project: proj.ID, Owner: q.Get("owner"), Labels: q["label"], Page: strings.TrimSpace(q.Get("page"))}
	for s := range strings.SplitSeq(q.Get("status"), ",") {
		if s = strings.TrimSpace(s); s != "" {
			f.Statuses = append(f.Statuses, jam.UnitStatus(s))
		}
	}
	if lane := q.Get("lane"); lane != "" {
		l := jam.UnitLane(lane)
		if lane == "none" {
			l = ""
		}
		f.Lane = &l
	}
	out := WorkList{Items: []WorkItem{}}
	if key := q.Get("parent"); key != "" {
		parent, ok := h.seenUnit(c, key)
		if !ok {
			h.writeJSON(w, r, http.StatusOK, out)
			return
		}
		f.Parent = parent.ID
	}
	text := strings.ToLower(strings.TrimSpace(q.Get("text")))
	units := h.d.Units.List(f)
	slices.Reverse(units) // newest first, among those created at once
	slices.SortStableFunc(units, func(a, b jam.UnitState) int { return b.Created.Compare(a.Created) })
	keys := map[ident.ID]string{}
	for _, u := range units {
		if len(out.Items) == workListMax {
			break
		}
		if text != "" && !strings.Contains(strings.ToLower(u.Key()), text) && !strings.Contains(strings.ToLower(u.Title), text) {
			continue
		}
		it := WorkItem{Key: u.Key(), Title: u.Title, Status: string(u.Status), Priority: u.Priority, Lane: string(u.Lane), Owner: u.Owner,
			Labels: append([]string{}, u.Labels...), Pages: append([]string{}, u.Pages...)}
		if u.Parent != "" {
			if _, ok := keys[u.Parent]; !ok {
				keys[u.Parent] = string(u.Parent)
				if p, ok := h.d.Units.Unit(u.Parent); ok {
					keys[u.Parent] = p.Key()
				}
			}
			it.Parent = keys[u.Parent]
		}
		out.Items = append(out.Items, it)
	}
	h.writeJSON(w, r, http.StatusOK, out)
}

// workRefused answers a write's error: 422 with the rule a refused one
// breaks, 409 when the unit moved past the seq the caller read, else 500.
func (h *handler) workRefused(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, jam.ErrUnitRefused):
		writeAPIError(w, http.StatusUnprocessableEntity, "refused", err.Error())
	case errors.Is(err, jam.ErrUnitMoved):
		writeAPIError(w, http.StatusConflict, "conflict", err.Error()+": read the unit again")
	default:
		h.lg.Error("work API: units store failed", "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal", "units of work unavailable")
	}
}
