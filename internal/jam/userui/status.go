package userui

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/aethons-tools/cove/internal/tracker"
)

// A project's status view: its tickets by status, placed on its map
// (metafore/books/architecture/usage/jam/status-view.md).

// StatusSource gives a project's board for the status view, and its own
// tracker team key or repository (the requisitioner config's Team, Repo or
// Project). It returns ErrNoBoard for a project with no requisitioner.
type StatusSource interface {
	Board(ctx context.Context, projectID string) (tracker.BoardLister, string, error)
}

// ErrNoBoard is a project with no requisitioner: it has no status view.
var ErrNoBoard = errors.New("userui: the project has no requisitioner")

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
	board, ownTeam, err := h.d.Status.Board(r.Context(), string(proj.ID))
	switch {
	case errors.Is(err, ErrNoBoard):
		writeAPIError(w, http.StatusNotFound, "not_found", "the project has no board")
		return
	case err != nil:
		h.statusFailed(w, name, "tracker", err)
		return
	}
	now := time.Now()
	issues, err := board.ListBoard(r.Context(), now.Add(-doneWindow))
	if err != nil {
		h.statusFailed(w, name, "tracker", err)
		return
	}
	m, reqs, pages, err := h.statusBooks(r.Context(), proj)
	if err != nil {
		h.lg.Error("status view: books store failed", "project", name, "err", err)
		writeAPIError(w, http.StatusInternalServerError, "internal", "books unavailable")
		return
	}
	v := statusView(proj, m, reqs, pages, issues, ownTeam, now)
	agents := h.statusAgents(r, p, proj.Name)
	v.Agents = make([]string, len(agents))
	for i, inst := range agents {
		v.Agents[i] = inst.ActorID
	}
	v.Board = h.statusBoard(r, p, agents)
	h.writeJSON(w, r, http.StatusOK, v)
}

// specboardPreview is the name the editor exposes the spec board under.
const specboardPreview = "specboard"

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

// statusBoard is the preview named specboard of the first of agents (the
// agent chats' list) whose studio exposes one the viewer may open, as its
// Previews list shows it; nil when there is none or previews are off.
func (h *handler) statusBoard(r *http.Request, p jam.Participant, agents []jam.Instance) *StatusBoard {
	if h.d.PreviewURL == nil {
		return nil
	}
	for _, inst := range agents {
		var pane SessionPane
		h.panePreviews(r, p, inst, &pane)
		for _, pv := range pane.Previews {
			if pv.Name == specboardPreview {
				return &StatusBoard{Session: inst.ActorID, Preview: pv.URL}
			}
		}
	}
	return nil
}

// statusFailed answers 502 naming the source that failed.
func (h *handler) statusFailed(w http.ResponseWriter, project, source string, err error) {
	h.lg.Warn("status view: "+source+" failed", "project", project, "err", err)
	writeAPIError(w, http.StatusBadGateway, "bad_gateway", source+": "+err.Error())
}

// statusBooks is what the status view reads of proj from Jam's books store:
// its map (nil when it has none), its requests by request id, and its pages
// by label, each with its title and its route in the Books view. With no
// books store, it is all empty.
func (h *handler) statusBooks(ctx context.Context, proj jam.Project) (*status.Map, map[string]books.Request, map[string]StatusPage, error) {
	reqs, pages := map[string]books.Request{}, map[string]StatusPage{}
	if h.d.Books == nil {
		return nil, reqs, pages, nil
	}
	id := string(proj.ID)
	var m *status.Map
	switch got, err := h.d.Books.Map(ctx, id); {
	case err == nil:
		m = &got.Map
	case !errors.Is(err, books.ErrNotFound):
		return nil, nil, nil, err
	}
	rqs, err := h.d.Books.Requests(ctx, id)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, rq := range rqs {
		reqs[rq.ID] = rq
	}
	bs, err := h.d.Books.Books(ctx, id)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, b := range bs {
		files, err := h.d.Books.Files(ctx, id, b.Folder)
		if err != nil {
			return nil, nil, nil, err
		}
		for _, f := range files {
			if !isBookPage(f.Path) {
				continue
			}
			text := string(f.Data)
			label := books.PageLabel(b.Label, f.Path, text)
			if _, ok := pages[label]; ok { // the first book, then path, has it
				continue
			}
			title := books.PageTitle(anchors.Strip(text))
			if title == "" {
				title = label
			}
			pages[label] = StatusPage{Label: label, Title: title, URL: bookPageRoute(proj.Name, b.Folder, f.Path)}
		}
	}
	return m, reqs, pages, nil
}

// bookPageRoute is a page's route in the Jam app's Books view, as the app's
// booksPath builds it: the page's path in its book, without .md
// (metafore/books/architecture/usage/jam/books-view.md).
func bookPageRoute(project, folder, p string) string {
	segs := strings.Split(strings.TrimSuffix(p, ".md"), "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return "/app/user/p/" + url.PathEscape(project) + "/books/" + url.PathEscape(folder) + "/" + strings.Join(segs, "/")
}

// statusView joins a project's board with its map, its requests and its
// pages (statusBooks). A nil map is a project with no map: every ticket is on the
// Unplaced lot. A canceled ticket, or one done before the window, isn't
// shown.
func statusView(proj jam.Project, m *status.Map, reqs map[string]books.Request, pages map[string]StatusPage,
	issues []tracker.BoardIssue, ownTeam string, now time.Time) StatusView {
	v := StatusView{Project: proj.Name, MapMissing: m == nil,
		Tickets: []StatusTicket{}, Outside: []StatusBlocker{}, Fetched: now}
	var placing status.Map
	if m != nil {
		placing = *m
		v.Map = statusMap(*m)
	}
	outside := map[string]bool{}
	for _, i := range issues {
		if i.Role == tracker.RoleCanceled || i.Role == tracker.RoleDone && i.DoneAt.Before(now.Add(-doneWindow)) {
			continue
		}
		req := ticketRequest(i, reqs)
		t := StatusTicket{Identifier: i.Identifier, Title: i.Title, URL: i.URL, State: i.State,
			Status: string(status.Classify(i, req)), District: status.Place(placing, ownTeam, i),
			Pages: []StatusPage{}, Labels: nonNil(i.Labels), WaitsOn: nonNil(status.WaitsOn(i, req)), Blockers: []StatusBlocker{}}
		for _, l := range i.Labels {
			label, ok := strings.CutPrefix(l, "page:")
			if !ok {
				continue
			}
			pg, ok := pages[label]
			if !ok {
				pg = StatusPage{Label: label, Title: label}
			}
			t.Pages = append(t.Pages, pg)
		}
		for _, b := range i.Blockers {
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

// ticketRequest is i's request as status.Classify takes it: its own Check
// state when i is a request's parent unit, else its parent unit's request's,
// marked Unapproved while that request is draft or proposed
// (books-lifecycle.md, "The states"); nil when it has none, or one with no
// Check state that holds nothing up.
func ticketRequest(i tracker.BoardIssue, reqs map[string]books.Request) *status.Request {
	rq, ok := reqs[i.Identifier]
	if !ok {
		if rq, ok = reqs[i.Parent]; !ok || i.Parent == "" {
			return nil
		}
		if jam.Unapproved(rq.State) {
			out := status.Request{Ready: true}
			if rq.Check != nil {
				out = *rq.Check
			}
			out.Unapproved = true
			return &out
		}
	}
	if rq.Check == nil {
		return nil
	}
	out := *rq.Check
	return &out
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
