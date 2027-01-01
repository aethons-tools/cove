package userui

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// A project's status view: its tickets by status, placed on its map
// (the architecture book's status-view.md).

// StatusSource gives a project's board for the status view, and its own
// team: while it has a requisitioner block, its tracker team key or
// repository (the block's Team, Repo or Project), else its key-prefix. It
// returns ErrNoBoard for a project with no units and no work block.
type StatusSource interface {
	Board(ctx context.Context, projectID string) (status.BoardLister, string, error)
}

// ErrNoBoard is a project with no units and no work block: it has no
// status view.
var ErrNoBoard = errors.New("userui: the project has no board")

// doneWindow is how long a done ticket stays on the view.
const doneWindow = 48 * time.Hour

func (h *handler) statusRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /app/user/api/projects/{project}/status", h.apiStatus)
}

// apiStatus is GET api/projects/{project}/status: the view of a project the
// viewer is a member of; any other project is not found.
func (h *handler) apiStatus(w http.ResponseWriter, r *http.Request) {
	p, ok := jam.ParticipantFrom(r)
	if !ok {
		writeAPIError(w, http.StatusForbidden, "forbidden", "sign in as a project member")
		return
	}
	name := r.PathValue("project")
	proj, ok := h.d.Store.GetProject(name)
	if !ok || !slices.Contains(p.Projects, name) || h.d.Status == nil {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such project")
		return
	}
	now := time.Now()
	var m *status.Map
	var pages map[string]StatusPage
	var snap *jam.TreeSnap
	b, err := h.readBoard(r.Context(), proj, now.Add(-doneWindow), now, func() (map[string]books.Request, error) {
		var reqs map[string]books.Request
		var err error
		m, reqs, pages, snap, err = h.statusBooks(r.Context(), proj)
		return reqs, err
	})
	var berr booksError
	switch {
	case errors.Is(err, ErrNoBoard):
		writeAPIError(w, http.StatusNotFound, "not_found", "the project has no board")
		return
	case errors.As(err, &berr):
		h.lg.Error("status view: books store failed", "project", name, "err", berr.error)
		writeAPIError(w, http.StatusInternalServerError, "internal", "books unavailable")
		return
	case err != nil:
		h.statusFailed(w, name, "tracker", err)
		return
	}
	member := func(project string) bool {
		other, ok := h.d.Store.GetProject(project)
		return ok && slices.Contains(p.Projects, other.Name)
	}
	v := statusView(proj, m, pageDistricts(m, snap), b.reqs, b.parents, b.held, pages, treeChanges(snap, b.issues, now), b.issues, b.ownTeam, member, now)
	agents := h.statusAgents(r, p, proj.Name)
	v.CanEditMap = slices.Contains(proj.Books.Approvers, p.UserID)
	v.Agents = make([]string, len(agents))
	for i, inst := range agents {
		v.Agents[i] = inst.ActorID
	}
	h.writeJSON(w, r, http.StatusOK, v)
}

// statusAgents is the agent chats' list of project: the sessions of the
// rail's Agents in project, less the ticket sessions, in the rail's order.
func (h *handler) statusAgents(r *http.Request, p jam.Participant, project string) []jam.Instance {
	workers := map[string]bool{}
	for _, w := range h.workRows(p, nil) {
		workers[w.Worker.ID] = true
	}
	out := []jam.Instance{}
	for _, a := range h.agentItems(r, p) {
		if workers[a.Session] {
			continue
		}
		if inst, ok := h.d.Store.GetInstance(a.Session); ok && jam.SameProject(h.d.Store, inst.Project, project) {
			out = append(out, inst)
		}
	}
	return out
}

// statusFailed answers 502 naming the source that failed.
func (h *handler) statusFailed(w http.ResponseWriter, project, source string, err error) {
	h.lg.Warn("status view: "+source+" failed", "project", project, "err", err)
	writeAPIError(w, http.StatusBadGateway, "bad_gateway", source+": "+err.Error())
}

// statusBooks is what the status view reads of proj from Jam's books store:
// its map (nil when it has none), its requests by request id, and its pages
// by id, each with its title and its route in the Books view. With no
// books store, it is all empty. A project on the block model reads its
// requests and pages from its trees, and answers the one snapshot it read;
// a project still on marks has none (nil snapshot).
func (h *handler) statusBooks(ctx context.Context, proj jam.Project) (*status.Map, map[string]books.Request, map[string]StatusPage, *jam.TreeSnap, error) {
	reqs, pages := map[string]books.Request{}, map[string]StatusPage{}
	if h.d.Books == nil {
		return nil, reqs, pages, nil, nil
	}
	id := string(proj.ID)
	var m *status.Map
	switch got, err := h.d.Books.Map(ctx, id); {
	case err == nil:
		m = &got.Map
	case !errors.Is(err, books.ErrNotFound):
		return nil, nil, nil, nil, err
	}
	model, err := jam.BooksModel(ctx, h.d.Trees, id)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if model == books.ModelTree {
		snap, err := h.statusTree(ctx, proj, reqs, pages)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		return m, reqs, pages, &snap, nil
	}
	return m, reqs, pages, nil, nil
}

// statusTree fills reqs (every request, as the marks-shaped readers take it)
// and pages (by page id) from proj's trees, in one read, and answers the
// snapshot of that read.
func (h *handler) statusTree(ctx context.Context, proj jam.Project, reqs map[string]books.Request, pages map[string]StatusPage) (jam.TreeSnap, error) {
	id := string(proj.ID)
	var snap jam.TreeSnap
	err := h.d.Trees.ViewTree(ctx, id, func(r books.TreeReader) error {
		var err error
		if snap, err = jam.ReadTree(ctx, r, id); err != nil {
			return err
		}
		all, err := r.TreeRequests(ctx, id)
		if err != nil {
			return err
		}
		for _, q := range all {
			reqs[q.ID] = jam.TreeRequestAsRequest(q)
		}
		return nil
	})
	if err != nil {
		return jam.TreeSnap{}, err
	}
	for pid, pg := range snap.AsIs {
		if pg == nil {
			continue
		}
		pages[pid] = StatusPage{ID: pid, Title: cmp.Or(pg.Title, pid), URL: bookPageRoute(proj.Name, pg.Book, pid, pg.Title)}
	}
	return snap, nil
}

// pageDistricts is, by page id, the district that covers the page
// (books.Cover), for status.Place. With no map or no snapshot it is empty.
func pageDistricts(m *status.Map, snap *jam.TreeSnap) map[string]string {
	if m == nil || snap == nil {
		return map[string]string{}
	}
	var ids []string
	for id, pg := range snap.AsIs {
		if pg != nil {
			ids = append(ids, id)
		}
	}
	return books.Cover(*m, snap.Navs(), ids)
}

// treeChanges is, by ticket identifier, the change list of each shown
// ticket that is the unit of an open request in snap (nil snap: none).
func treeChanges(snap *jam.TreeSnap, issues []status.BoardIssue, now time.Time) map[string][]tree.Change {
	if snap == nil {
		return nil
	}
	out := map[string][]tree.Change{}
	for _, i := range issues {
		if _, ok := snap.Requests[i.Identifier]; ok && shown(i, now) {
			out[i.Identifier] = snap.Changes(i.Identifier)
		}
	}
	return out
}

// parentRequests is the requests of the issues' parent units that are in
// another project than proj, by the parent's key, each read from its
// parent's project, as jam.ParentRequest reads it. A parent with no request
// is left out.
func (h *handler) parentRequests(ctx context.Context, proj jam.Project, issues []status.BoardIssue) (map[string]books.Request, error) {
	out := map[string]books.Request{}
	if h.d.Books == nil {
		return out, nil
	}
	reqs := jam.ModelRequests{Trees: h.d.Trees}
	for _, i := range issues {
		if i.Parent == "" || !foreignParent(proj, i) {
			continue
		}
		if _, ok := out[i.Parent]; ok {
			continue
		}
		rq, err := reqs.Request(ctx, i.ParentProject, i.Parent)
		switch {
		case errors.Is(err, books.ErrNotFound):
			continue
		case err != nil:
			return nil, err
		}
		out[i.Parent] = rq
	}
	return out, nil
}

// heldBySpecs is, by key (jam.RequestID), whether a draft or proposed spec
// holds each unit of proj's that the view shows (shown), as the
// Requisitioner reads it (jam.HoldingSpec): the unit's own spec, or that of
// any unit over it, in any project. Each unit and spec it reads is read
// once. It is nil with no units store or books store; statusView then walks
// the board instead (holdingSpec).
func (h *handler) heldBySpecs(ctx context.Context, proj jam.Project, issues []status.BoardIssue, now time.Time) (map[string]bool, error) {
	if h.d.Units == nil || h.d.Books == nil {
		return nil, nil
	}
	want := map[string]bool{}
	for _, i := range issues {
		if shown(i, now) {
			want[i.Identifier] = true
		}
	}
	units := &unitCache{UnitStore: h.d.Units, units: map[ident.ID]unitRead{}}
	reqs := &specCache{RequestReader: jam.ModelRequests{Trees: h.d.Trees}, specs: map[[2]string]specRead{}, requests: map[[2]string]specRead{}}
	out := map[string]bool{}
	for _, u := range h.d.Units.List(jam.UnitFilter{Project: proj.ID}) {
		key := jam.RequestID(u)
		if !want[key] {
			continue
		}
		units.units[u.ID] = unitRead{u, true}
		_, held, err := jam.HoldingSpec(ctx, units, reqs, u)
		if err != nil {
			return nil, err
		}
		out[key] = held
	}
	return out, nil
}

// unitCache is a jam.UnitStore that reads each unit once, so heldBySpecs
// walks up through a parent shared by many units once.
type unitCache struct {
	jam.UnitStore
	units map[ident.ID]unitRead
}

type unitRead struct {
	u  jam.UnitState
	ok bool
}

func (c *unitCache) Unit(id ident.ID) (jam.UnitState, bool) {
	if r, ok := c.units[id]; ok {
		return r.u, r.ok
	}
	u, ok := c.UnitStore.Unit(id)
	c.units[id] = unitRead{u, ok}
	return u, ok
}

// specCache is a jam.RequestReader that reads each spec and request once,
// so heldBySpecs reads a parent shared by many units once.
type specCache struct {
	jam.RequestReader
	specs, requests map[[2]string]specRead
}

type specRead struct {
	rq  books.Request
	err error
}

func (c *specCache) Spec(ctx context.Context, project, unit string) (books.Request, error) {
	k := [2]string{project, unit}
	if r, ok := c.specs[k]; ok {
		return r.rq, r.err
	}
	rq, err := c.RequestReader.Spec(ctx, project, unit)
	c.specs[k] = specRead{rq, err}
	return rq, err
}

func (c *specCache) Request(ctx context.Context, project, id string) (books.Request, error) {
	k := [2]string{project, id}
	if r, ok := c.requests[k]; ok {
		return r.rq, r.err
	}
	rq, err := c.RequestReader.Request(ctx, project, id)
	c.requests[k] = specRead{rq, err}
	return rq, err
}

// ticketPlace is where the status view puts a ticket, and what it waits on.
type ticketPlace struct {
	status  string
	waitsOn []string
}

// statusBoard is what the status view classifies a project's board with:
// its tickets, its own team (StatusSource), its requests by request id, its
// tickets' parents' requests (parentRequests), the specs that hold them
// (heldBySpecs), and its tickets by identifier.
type statusBoard struct {
	issues        []status.BoardIssue
	ownTeam       string
	reqs, parents map[string]books.Request
	held          map[string]bool
	byID          map[string]status.BoardIssue
}

// request is i's request as status.Classify takes it (ticketRequest).
func (b statusBoard) request(proj jam.Project, i status.BoardIssue) *status.Request {
	return ticketRequest(proj, i, b.reqs, b.parents, b.held, b.byID)
}

// booksError is a failure of Jam's books store, as against the tracker's.
type booksError struct{ error }

func (e booksError) Unwrap() error { return e.error }

// readBoard reads proj's board, listed with the tickets done since
// doneSince, and what the status view classifies it with: its requests as
// readReqs reads them, its tickets' parents' requests and the specs that
// hold them. A project with no board is ErrNoBoard; a books store failure
// is a booksError, any other the tracker's.
func (h *handler) readBoard(ctx context.Context, proj jam.Project, doneSince, now time.Time,
	readReqs func() (map[string]books.Request, error)) (statusBoard, error) {
	board, ownTeam, err := h.d.Status.Board(ctx, string(proj.ID))
	if err != nil {
		return statusBoard{}, err
	}
	issues, err := board.ListBoard(ctx, doneSince)
	if err != nil {
		return statusBoard{}, err
	}
	b := statusBoard{issues: issues, ownTeam: ownTeam, byID: make(map[string]status.BoardIssue, len(issues))}
	if b.reqs, err = readReqs(); err != nil {
		return statusBoard{}, booksError{err}
	}
	if b.parents, err = h.parentRequests(ctx, proj, issues); err != nil {
		return statusBoard{}, booksError{err}
	}
	if b.held, err = h.heldBySpecs(ctx, proj, issues, now); err != nil {
		return statusBoard{}, booksError{err}
	}
	for _, i := range issues {
		b.byID[i.Identifier] = i
	}
	return b, nil
}

// boardStatuses is, by ticket identifier, where the status view puts each
// ticket of proj's board, listed with those done since doneSince, and what
// it waits on: classified as statusView classifies it, with proj's
// requests, its tickets' parents' requests, and the specs that hold them
// (readBoard). A project with no board is ErrNoBoard.
func (h *handler) boardStatuses(ctx context.Context, proj jam.Project, doneSince, now time.Time) (map[string]ticketPlace, error) {
	b, err := h.readBoard(ctx, proj, doneSince, now, func() (map[string]books.Request, error) {
		return h.statusRequests(ctx, proj)
	})
	if err != nil {
		return nil, err
	}
	out := make(map[string]ticketPlace, len(b.issues))
	for _, i := range b.issues {
		if i.Role == status.RoleCanceled {
			continue
		}
		req := b.request(proj, i)
		out[i.Identifier] = ticketPlace{status: string(status.Classify(i, req)), waitsOn: status.WaitsOn(i, req)}
	}
	return out, nil
}

// statusRequests is proj's requests by request id, as statusBooks reads
// them, without its map or its pages: none with no books store, or for a
// project still on marks.
func (h *handler) statusRequests(ctx context.Context, proj jam.Project) (map[string]books.Request, error) {
	out := map[string]books.Request{}
	if h.d.Books == nil {
		return out, nil
	}
	id := string(proj.ID)
	model, err := jam.BooksModel(ctx, h.d.Trees, id)
	if err != nil || model != books.ModelTree {
		return out, err
	}
	all, err := h.d.Trees.TreeRequests(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, q := range all {
		out[q.ID] = jam.TreeRequestAsRequest(q)
	}
	return out, nil
}

// foreignParent reports whether i's parent unit is in another project than
// proj.
func foreignParent(proj jam.Project, i status.BoardIssue) bool {
	return i.ParentProject != "" && i.ParentProject != string(proj.ID)
}

// bookPageRoute is a page's route in the Jam app's Books view
// (jam.BookPageRoute).
func bookPageRoute(project, folder, id, title string) string {
	return jam.BookPageRoute(project, folder, id, title)
}

// statusView joins a project's board with its map (byPage: a page's id to
// its district, pageDistricts), its requests, its
// tickets' parent units' requests in other projects (parentRequests), whether
// a spec holds each (heldBySpecs) and its pages (statusBooks); changes are the change lists of the tickets that are a tree request's unit. A nil map is a project with no map: every ticket is on the
// Unplaced lot. A canceled ticket, or one done before the window, isn't
// shown. member reports whether the viewer is a member of a project, by id:
// a blocker in another project the viewer isn't a member of shows only its
// key and its state (foreignBlocker).
func statusView(proj jam.Project, m *status.Map, byPage map[string]string, reqs, parents map[string]books.Request, held map[string]bool, pages map[string]StatusPage,
	changes map[string][]tree.Change, issues []status.BoardIssue, ownTeam string, member func(project string) bool, now time.Time) StatusView {
	v := StatusView{Project: proj.Name, MapMissing: m == nil,
		Tickets: []StatusTicket{}, Outside: []StatusBlocker{}, Fetched: now}
	var placing status.Map
	if m != nil {
		placing = *m
		v.Map = statusMap(*m)
	}
	outside := map[string]bool{}
	board := make(map[string]status.BoardIssue, len(issues))
	for _, i := range issues {
		board[i.Identifier] = i
	}
	for _, i := range issues {
		if !shown(i, now) {
			continue
		}
		req := ticketRequest(proj, i, reqs, parents, held, board)
		t := StatusTicket{Identifier: i.Identifier, Title: i.Title, URL: i.URL, State: i.State,
			Status: string(status.Classify(i, req)), District: status.Place(placing, ownTeam, i, byPage),
			Pages: []StatusPage{}, SpecURL: specURL(proj, i, reqs), Changes: nonNil(changes[i.Identifier]), Labels: nonNil(i.Labels),
			Owner: i.Owner, Lane: i.Lane, Own: i.Own, WaitsOn: nonNil(status.WaitsOn(i, req)), Blockers: []StatusBlocker{}}
		for _, id := range i.Pages {
			pg, ok := pages[id]
			if !ok {
				pg = StatusPage{ID: id, Title: id}
			}
			t.Pages = append(t.Pages, pg)
		}
		for _, b := range i.Blockers {
			if foreignBlocker(proj, b, member) {
				b.Title, b.URL = "", ""
			}
			sb := StatusBlocker{Identifier: b.Identifier, Title: b.Title, URL: b.URL, State: b.State, Team: b.Team,
				Satisfied: b.Satisfied, District: status.PlaceBlocker(placing, ownTeam, b)}
			t.Blockers = append(t.Blockers, sb)
			if sb.District != "" && !outside[sb.Identifier] {
				outside[sb.Identifier] = true
				v.Outside = append(v.Outside, sb)
			}
		}
		v.Tickets = append(v.Tickets, t)
	}
	return v
}

// foreignBlocker reports whether b is in another project than proj that the
// viewer isn't a member of (member): the view shows its key and its state,
// and neither its title nor a link.
func foreignBlocker(proj jam.Project, b status.BoardBlocker, member func(project string) bool) bool {
	return b.Project != "" && b.Project != string(proj.ID) && (member == nil || !member(b.Project))
}

// specURL is i's own open spec in the Books view, "" when it has none.
func specURL(proj jam.Project, i status.BoardIssue, reqs map[string]books.Request) string {
	if rq, ok := reqs[i.Identifier]; ok && rq.State.Open() {
		return "/app/user/p/" + url.PathEscape(proj.Name) + "/books?v=" + url.QueryEscape(i.Identifier)
	}
	return ""
}

// shown reports whether the view shows i: not canceled, nor done before the
// window.
func shown(i status.BoardIssue, now time.Time) bool {
	return i.Role != status.RoleCanceled && (i.Role != status.RoleDone || !i.DoneAt.Before(now.Add(-doneWindow)))
}

// ticketRequest is i's request as status.Classify takes it: its own Check
// state when i is a request's parent unit, else its parent unit's request's,
// from parents when the parent unit is in another project than proj;
// marked Unapproved while a spec holds it: as held says, for a unit it
// has, else as holdingSpec walks the board; nil when it has none, or one
// with no Check state that holds nothing up.
func ticketRequest(proj jam.Project, i status.BoardIssue, reqs, parents map[string]books.Request, held map[string]bool,
	board map[string]status.BoardIssue) *status.Request {
	own, hasOwn := reqs[i.Identifier]
	parent, hasParent := reqs[i.Parent]
	if foreignParent(proj, i) {
		parent, hasParent = parents[i.Parent]
	}
	hasParent = hasParent && i.Parent != ""
	rq, ok := own, hasOwn
	if !ok {
		rq, ok = parent, hasParent
	}
	var out *status.Request
	if ok && rq.Check != nil {
		c := *rq.Check
		out = &c
	}
	hold, ok := held[i.Identifier]
	if !ok {
		hold = holdingSpec(proj, i, reqs, parents, board)
	}
	if hold {
		if out == nil {
			out = &status.Request{Ready: true}
		}
		out.Unapproved = true
	}
	return out
}

// maxSpecDepth bounds holdingSpec's walk up a ticket's parents, so a cycle
// of parents ends.
const maxSpecDepth = 64

// holdingSpec reports whether a draft or proposed spec holds i, for a ticket
// heldBySpecs has no answer for: its own, or that of a unit over it
// (specs.md, "The approval gate"). The walk goes up through the tickets on
// the board (board, by identifier), and stops at a parent in another
// project, whose spec is read from parents.
func holdingSpec(proj jam.Project, i status.BoardIssue, reqs, parents map[string]books.Request, board map[string]status.BoardIssue) bool {
	if rq, ok := reqs[i.Identifier]; ok && jam.Unapproved(rq.State) {
		return true
	}
	seen := map[string]bool{i.Identifier: true}
	for cur := i; cur.Parent != "" && !seen[cur.Parent] && len(seen) < maxSpecDepth; {
		seen[cur.Parent] = true
		if foreignParent(proj, cur) {
			rq, ok := parents[cur.Parent]
			return ok && jam.Unapproved(rq.State)
		}
		if rq, ok := reqs[cur.Parent]; ok && jam.Unapproved(rq.State) {
			return true
		}
		next, ok := board[cur.Parent]
		if !ok {
			break
		}
		cur = next
	}
	return false
}

// statusMap is m as the API carries it.
func statusMap(m status.Map) *StatusMap {
	out := &StatusMap{Title: m.Title, Districts: []StatusDistrict{}, Links: [][]string{}}
	for _, l := range m.Links {
		out.Links = append(out.Links, nonNil(l))
	}
	for _, d := range m.Districts {
		out.Districts = append(out.Districts, StatusDistrict{ID: d.ID, Name: d.Name, At: nonNil(d.At), Size: nonNil(d.Size),
			Height: d.Height, Outside: d.Outside, Teams: nonNil(d.Teams), Pages: nonNil(d.Pages)})
	}
	return out
}

// nonNil is s, empty rather than nil, so it encodes as [].
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
