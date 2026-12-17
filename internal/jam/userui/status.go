package userui

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/metafore/site"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/aethons-tools/cove/internal/tracker"
)

// A project's status view: its tickets by status, placed on its map
// (metafore/books/architecture/usage/jam/status-view.md).

// StatusSource gives a project's board for the status view: its tracker,
// its team site with the Access headers, and its own tracker team key or
// repository (the requisitioner config's Team, Repo or Project). It returns
// ErrNoBoard for a project with no requisitioner, and a
// *site.ConnectionError when the team site's credential isn't demanded,
// can't be resolved, or has no ':'.
type StatusSource interface {
	Board(ctx context.Context, projectID string) (tracker.BoardLister, site.Site, string, error)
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
	board, s, ownTeam, err := h.d.Status.Board(r.Context(), string(proj.ID))
	switch {
	case errors.Is(err, ErrNoBoard):
		writeAPIError(w, http.StatusNotFound, "not_found", "the project has no board")
		return
	case errors.As(err, new(*site.ConnectionError)):
		h.statusFailed(w, name, "team site", err)
		return
	case err != nil:
		h.statusFailed(w, name, "tracker", err)
		return
	}

	now := time.Now()
	var (
		wg       sync.WaitGroup
		issues   []tracker.BoardIssue
		m        *status.Map
		reqs     map[string]status.Request
		pages    map[string]site.PageRef
		boardErr error
		siteErrs [3]error
	)
	wg.Go(func() { issues, boardErr = board.ListBoard(r.Context(), now.Add(-doneWindow)) })
	wg.Go(func() { m, siteErrs[0] = h.teamSite.Map(r.Context(), s) })
	wg.Go(func() { reqs, siteErrs[1] = h.teamSite.Requests(r.Context(), s) })
	wg.Go(func() { pages, siteErrs[2] = h.teamSite.Pages(r.Context(), s) })
	wg.Wait()
	if boardErr != nil {
		h.statusFailed(w, name, "tracker", boardErr)
		return
	}
	if err := firstErr(siteErrs[:]); err != nil {
		h.statusFailed(w, name, "team site", err)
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

// statusFailed answers 502 naming the source that failed. The error never
// carries the Access headers: the fetcher's errors name the connection, not
// its token.
func (h *handler) statusFailed(w http.ResponseWriter, project, source string, err error) {
	h.lg.Warn("status view: "+source+" failed", "project", project, "err", err)
	writeAPIError(w, http.StatusBadGateway, "bad_gateway", source+": "+err.Error())
}

func firstErr(errs []error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// statusView joins a project's board with its map, its requests' states and
// its pages. A nil map is a project with no map: every ticket is on the
// Unplaced lot. A canceled ticket, or one done before the window, isn't
// shown.
func statusView(proj jam.Project, m *status.Map, reqs map[string]status.Request, pages map[string]site.PageRef,
	issues []tracker.BoardIssue, ownTeam string, now time.Time) StatusView {
	v := StatusView{Project: proj.Name, DocsSite: proj.DocsSite, MapMissing: m == nil,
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
		var req *status.Request
		if r, ok := reqs[i.Identifier]; ok {
			req = &r
		}
		t := StatusTicket{Identifier: i.Identifier, Title: i.Title, URL: i.URL, State: i.State,
			Status: string(status.Classify(i, req)), District: status.Place(placing, ownTeam, i),
			Pages: []StatusPage{}, Labels: nonNil(i.Labels), WaitsOn: nonNil(status.WaitsOn(i, req)), Blockers: []StatusBlocker{}}
		for _, l := range i.Labels {
			label, ok := strings.CutPrefix(l, "page:")
			if !ok {
				continue
			}
			pg := StatusPage{Label: label, Title: label}
			if ref, ok := pages[label]; ok {
				pg.Title, pg.URL = ref.Title, ref.URL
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
