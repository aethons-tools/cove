package userui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// The status view's API (the architecture book's status-view.md):
// GET api/projects/{project}/status over a fake board and an in-memory
// books store.

type fakeBoard struct {
	issues []status.BoardIssue
	err    error
	since  time.Time
}

func (b *fakeBoard) ListBoard(_ context.Context, doneSince time.Time) ([]status.BoardIssue, error) {
	b.since = doneSince
	return b.issues, b.err
}

type fakeStatus struct {
	board   status.BoardLister
	ownTeam string
	err     error
	asked   string
}

func (f *fakeStatus) Board(_ context.Context, projectID string) (status.BoardLister, string, error) {
	f.asked = projectID
	return f.board, f.ownTeam, f.err
}

const statusMapJSON = `{"title":"Jam","districts":[
 {"id":"intercom","name":"Intercom & sessions","at":[0,0],"size":[4,3],"height":1.2,"outside":false,"teams":[],"pages":["n1"]},
 {"id":"books","name":"Books","at":[5,0],"size":[3,3],"height":1,"outside":false,"teams":[],"pages":["p2"]},
 {"id":"process","name":"Process","at":[0,5],"size":[2,2],"height":1,"outside":true,"teams":["AET"],"pages":[]}],
 "links":[["intercom","books"]]}`

// statusSet is proj's marks set: the map, and nothing else a status view
// reads (a project still on marks has no requests or pages there).
func statusSet(t *testing.T) books.Set {
	t.Helper()
	var m status.Map
	if err := json.Unmarshal([]byte(statusMapJSON), &m); err != nil {
		t.Fatal(err)
	}
	return books.Set{Commit: "c1", Map: &m}
}

// statusIssues is a board: one ticket per status, a canceled one, and one
// done before the window.
func statusIssues(now time.Time) []status.BoardIssue {
	return []status.BoardIssue{
		{Identifier: "COV-1", Title: "Shipped", Role: status.RoleDone, DoneAt: now.Add(-time.Hour), Team: "COV",
			Pages: []string{"p1sc", "p1un"}},
		{Identifier: "COV-2", Title: "Ready, its request ready", Role: status.RoleReady, Team: "COV",
			Labels: []string{"bug", "page:p2"}, Pages: []string{"p2", "p9no"}},
		{Identifier: "COV-3", Title: "Its request conflicts", Role: status.RoleReady, Team: "COV"},
		{Identifier: "COV-4", Title: "Waits on another team", Role: status.RoleInProgress, Team: "COV",
			Blockers: []status.BoardBlocker{{Identifier: "AET-7", Title: "Process", State: "In Review", Team: "AET"}}},
		{Identifier: "COV-5", Title: "Also waits on it", Role: status.RoleUnmapped, Team: "COV",
			Blockers: []status.BoardBlocker{{Identifier: "AET-7", Title: "Process", State: "In Review", Team: "AET"},
				{Identifier: "COV-1", State: "Done", Team: "COV", Satisfied: true}}},
		{Identifier: "COV-6", Title: "Canceled", Role: status.RoleCanceled, Team: "COV"},
		{Identifier: "COV-7", Title: "Done long ago", Role: status.RoleDone, DoneAt: now.Add(-72 * time.Hour), Team: "COV"},
	}
}

// statusEnv is the user area over src, with proj's books store holding set
// (none: an empty store).
func statusEnv(t *testing.T, src StatusSource, set *books.Set) (*env, jam.Participant, *bytes.Buffer, http.Handler) {
	t.Helper()
	e, p := fixture()
	e.Deps.Status = src
	st := books.NewMem(anchors.StripMarks)
	if set != nil {
		proj, _ := e.st.GetProject("proj")
		if _, err := st.Replace(t.Context(), string(proj.ID), *set); err != nil {
			t.Fatal(err)
		}
	}
	e.Deps.Books, e.Deps.Trees = st, st
	var logs bytes.Buffer
	return e, p, &logs, Handler(e.Deps, slog.New(slog.NewTextHandler(&logs, nil)))
}

func getStatus(h http.Handler, p jam.Participant, project string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, asPrincipal(httptest.NewRequest("GET", "/app/user/api/projects/"+project+"/status", nil), p, false))
	return rec
}

func TestStatusAPI(t *testing.T) {
	board := &fakeBoard{issues: statusIssues(time.Now())}
	src := &fakeStatus{board: board, ownTeam: "COV"}
	set := statusSet(t)
	e, p, _, h := statusEnv(t, src, &set)
	before := time.Now()
	rec := getStatus(h, p, "proj")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	v := decodeAs[StatusView](t, rec)
	proj, _ := e.st.GetProject("proj")
	if src.asked != string(proj.ID) {
		t.Errorf("Board asked for %q, want the project's id %q", src.asked, proj.ID)
	}
	if d := before.Sub(board.since); d < doneWindow-time.Minute || d > doneWindow+time.Minute {
		t.Errorf("ListBoard doneSince = %v, want 48 h ago", board.since)
	}
	if v.Project != "proj" || v.MapMissing || v.Map == nil || len(v.Map.Districts) != 3 || v.Fetched.IsZero() {
		t.Errorf("view = %+v", v)
	}
	type row struct{ id, status, district string }
	var got []row
	for _, tk := range v.Tickets {
		got = append(got, row{tk.Identifier, tk.Status, tk.District})
	}
	// Canceled COV-6 and COV-7, done before the window, aren't shown. A
	// project still on marks has no pages for its districts to cover, so
	// no ticket stands on one by its pages (TestStatusTreePlacesByCoverage).
	want := []row{
		{"COV-1", "done", status.Unplaced}, {"COV-2", "ready", status.Unplaced}, {"COV-3", "ready", status.Unplaced},
		{"COV-4", "blocked", status.Unplaced}, {"COV-5", "plan", status.Unplaced},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tickets = %v\nwant %v", got, want)
	}
	byID := map[string]StatusTicket{}
	for _, tk := range v.Tickets {
		byID[tk.Identifier] = tk
	}
	// A project still on marks has no pages to link: each id is its own title.
	wantPages := []StatusPage{{ID: "p2", Title: "p2"}, {ID: "p9no", Title: "p9no"}}
	if got := byID["COV-2"].Pages; !reflect.DeepEqual(got, wantPages) {
		t.Errorf("COV-2 pages = %+v\nwant %+v", got, wantPages)
	}
	if got := byID["COV-2"].WaitsOn; len(got) != 0 {
		t.Errorf("COV-2 waits on %v, want nothing", got)
	}
	if got := byID["COV-3"].WaitsOn; len(got) != 0 {
		t.Errorf("COV-3 waits on %v, want nothing: a marks project has no requests", got)
	}
	if got := byID["COV-4"].WaitsOn; !reflect.DeepEqual(got, []string{"AET-7 (In Review)"}) {
		t.Errorf("COV-4 waits on %v", got)
	}
	// COV-5 is in the backlog: it needs planning, and its card shows its blockers.
	if got := byID["COV-5"].WaitsOn; len(got) != 0 {
		t.Errorf("COV-5 waits on %v, want nothing", got)
	}
	// AET-7 is drawn on process once; COV-1, the project's own, isn't.
	wantOutside := []StatusBlocker{{Identifier: "AET-7", Title: "Process", State: "In Review", Team: "AET", District: "process"}}
	if !reflect.DeepEqual(v.Outside, wantOutside) {
		t.Errorf("outside = %+v\nwant %+v", v.Outside, wantOutside)
	}
	if b := byID["COV-5"].Blockers; len(b) != 2 || b[0].District != "process" || b[1].District != "" {
		t.Errorf("COV-5 blockers = %+v", b)
	}
}

// A non-member, an unknown project and a project with no board are all not
// found.
func TestStatusAPINotFound(t *testing.T) {
	src := &fakeStatus{board: &fakeBoard{}}
	e, p, _, h := statusEnv(t, src, nil)
	if err := e.st.CreateProject("other"); err != nil {
		t.Fatal(err)
	}
	carol := jam.Participant{UserID: ident.New(ident.User), Name: "carol", Projects: []string{"other"}}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"non-member":      getStatus(h, carol, "proj"),
		"unknown project": getStatus(h, p, "nope"),
	} {
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", name, rec.Code)
		}
	}
	src.err = ErrNoBoard
	if rec := getStatus(h, p, "proj"); rec.Code != http.StatusNotFound {
		t.Errorf("no board: status %d, want 404", rec.Code)
	}
}

// With nothing in Jam's books store for the project (no import, or no
// store at all), the view still shows every ticket: no map, every ticket on
// the Unplaced lot (Review Focus 1); no state, so a ticket waits only on
// its blockers; no books, so each page keeps its id as its title.
func TestStatusAPINothingImported(t *testing.T) {
	for name, noStore := range map[string]bool{"empty store": false, "no store": true} {
		t.Run(name, func(t *testing.T) {
			src := &fakeStatus{board: &fakeBoard{issues: statusIssues(time.Now())}, ownTeam: "COV"}
			e, p, _, h := statusEnv(t, src, nil)
			if noStore {
				e.Deps.Books = nil
				h = Handler(e.Deps, nil)
			}
			rec := getStatus(h, p, "proj")
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body)
			}
			v := decodeAs[StatusView](t, rec)
			if !v.MapMissing || v.Map != nil || len(v.Tickets) != 5 || len(v.Outside) != 0 {
				t.Errorf("view = %+v", v)
			}
			for _, tk := range v.Tickets {
				if tk.District != status.Unplaced {
					t.Errorf("%s on %q, want %q", tk.Identifier, tk.District, status.Unplaced)
				}
				for _, pg := range tk.Pages {
					if pg.URL != "" || pg.Title != pg.ID {
						t.Errorf("%s page %+v, want its id as its title and no URL", tk.Identifier, pg)
					}
				}
				if tk.Identifier == "COV-3" && (tk.Status != "ready" || len(tk.WaitsOn) != 0) {
					t.Errorf("COV-3 is %s waiting on %v; with no request state, want ready", tk.Status, tk.WaitsOn)
				}
			}
		})
	}
}

// failingBooks is a books store whose reads fail.
type failingBooks struct{ books.Store }

func (failingBooks) Map(context.Context, string) (books.Map, error) {
	return books.Map{}, errors.New("db: connection refused")
}

// A failing tracker answers 502 naming it; a failing books store answers
// 500, never an empty map, and is logged.
func TestStatusAPIFailures(t *testing.T) {
	t.Run("tracker", func(t *testing.T) {
		_, p, logs, h := statusEnv(t, &fakeStatus{board: &fakeBoard{err: errors.New("linear: HTTP 500")}}, nil)
		rec := getStatus(h, p, "proj")
		var got APIError
		if rec.Code != http.StatusBadGateway || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Error != "tracker: linear: HTTP 500" {
			t.Errorf("status %d, %s; want 502 naming the tracker", rec.Code, rec.Body)
		}
		if logs.Len() == 0 {
			t.Error("the failure isn't logged")
		}
	})
	t.Run("books", func(t *testing.T) {
		e, p, logs, _ := statusEnv(t, &fakeStatus{board: &fakeBoard{}}, nil)
		e.Deps.Books = failingBooks{e.Deps.Books}
		h := Handler(e.Deps, slog.New(slog.NewTextHandler(logs, nil)))
		rec := getStatus(h, p, "proj")
		if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "connection refused") {
			t.Errorf("status %d, %s; want 500 without the store's error", rec.Code, rec.Body)
		}
		if !strings.Contains(logs.String(), "connection refused") {
			t.Errorf("the failure isn't logged: %s", logs)
		}
	})
}

// boardEnv is statusEnv over sessionEnv's sessions, with previews on: the
// personal session (alice's, raised first) and the standing one (role dev,
// which grants members preview).
func boardEnv(t *testing.T) (*env, jam.Participant, jam.Instance, jam.Instance, http.Handler) {
	t.Helper()
	e, p, personal, standing, _ := sessionEnv(t)
	e.Deps.Status = &fakeStatus{board: &fakeBoard{}}
	e.Deps.PreviewURL = func(actorID, name string) (string, error) {
		return "https://" + name + "--" + actorID + ".preview.test/", nil
	}
	proj, _ := e.st.GetProject("proj")
	if err := e.st.PutRole(string(proj.ID), jam.Role{Name: "dev"}); err != nil {
		t.Fatal(err)
	}
	return e, p, personal, standing, Handler(e.Deps, nil)
}

func expose(t *testing.T, e *env, inst jam.Instance, names ...string) {
	t.Helper()
	inst.Exposures = nil
	for i, n := range names {
		inst.Exposures = append(inst.Exposures, jam.Exposure{Name: n, Port: 4410 + i})
	}
	if err := e.st.PutInstance(inst); err != nil {
		t.Fatal(err)
	}
}

// statusAs is the view as r's principal sees it.
func statusAs(t *testing.T, h http.Handler, r *http.Request) StatusView {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	return decodeAs[StatusView](t, rec)
}

// The view has no board: no studio runs one, and a session exposing a
// specboard preview doesn't give the view one (status-page.md, "Board").
func TestStatusAPINoBoard(t *testing.T) {
	e, p, personal, standing, h := boardEnv(t)
	expose(t, e, personal, "specboard")
	expose(t, e, standing, "specboard")
	rec := getStatus(h, p, "proj")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), `"board"`) {
		t.Errorf("the view has a board: %s", rec.Body)
	}
}

// A viewer in two projects, with a session in each, gets chats that list
// only the viewed project's agents, though an operator's rail lists both.
func TestStatusAPIAgentsOfTheViewedProject(t *testing.T) {
	e, p, personal, standing, _ := boardEnv(t)
	if err := e.st.CreateProject("other"); err != nil {
		t.Fatal(err)
	}
	op, _ := e.st.GetProject("other")
	if err := e.st.AddMember(op.ID, p.UserID); err != nil {
		t.Fatal(err)
	}
	if err := e.st.PutRole(string(op.ID), jam.Role{Name: "dev"}); err != nil {
		t.Fatal(err)
	}
	p.Projects = append(p.Projects, "other")
	// Raised before proj's sessions: first in the rail's start order.
	elsewhere := jam.Instance{ActorID: string(ident.New(ident.Session)), Project: "other", Role: "dev", SessionKind: jam.SessionKindStanding,
		Name: "editor", Phase: jam.PhaseLive, Activity: jam.ActivityRunning, RaisedAt: time.Now().Add(-2 * time.Hour)}
	if err := e.st.PutInstance(elsewhere); err != nil {
		t.Fatal(err)
	}
	h := Handler(e.Deps, nil)
	get := func(project string) StatusView {
		return statusAs(t, h, asPrincipal(httptest.NewRequest("GET", "/app/user/api/projects/"+project+"/status", nil), p, true))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, asPrincipal(httptest.NewRequest("GET", "/app/user/api/rail", nil), p, true))
	if rail := decodeAs[RailResponse](t, rec); len(rail.Agents) != 3 || rail.Agents[0].Session != elsewhere.ActorID {
		t.Fatalf("rail agents = %+v, want other's session first, then proj's two", rail.Agents)
	}

	v := get("proj")
	if want := []string{personal.ActorID, standing.ActorID}; !slices.Equal(v.Agents, want) {
		t.Errorf("proj's agents = %v, want %v", v.Agents, want)
	}
	v = get("other")
	if want := []string{elsewhere.ActorID}; !slices.Equal(v.Agents, want) {
		t.Errorf("other's agents = %v, want %v", v.Agents, want)
	}
}

// A ticket's request is its own when it is a request's parent unit, else its
// parent unit's, in the parent's project; a ticket whose own spec, or that of
// a unit over it at any depth, is draft or proposed waits on its approval
// (specs.md, "The approval gate").
func TestStatusViewParentRequest(t *testing.T) {
	reqs := map[string]books.Request{
		"COV-10": {ID: "COV-10", State: books.Draft},
		"COV-20": {ID: "COV-20", State: books.Proposed, Check: &status.Request{Stale: []status.Stale{{Page: "help/a.md"}}}},
		"COV-30": {ID: "COV-30", State: books.Approved, Check: &status.Request{Ready: true}},
		"COV-40": {ID: "COV-40", State: books.Building, Check: &status.Request{Conflicts: []string{"COV-9"}}},
		"COV-50": {ID: "COV-50", State: books.Draft, Check: &status.Request{Ready: true}},
		"COV-22": {ID: "COV-22", State: books.Approved, Check: &status.Request{Ready: true}},
		"COV-32": {ID: "COV-32", State: books.Approved, Check: &status.Request{Conflicts: []string{"COV-9"}}},
	}
	issues := []status.BoardIssue{
		{Identifier: "COV-11", Role: status.RoleReady, Parent: "COV-10"},
		{Identifier: "COV-21", Role: status.RoleInProgress, Parent: "COV-20"},
		{Identifier: "COV-31", Role: status.RoleReady, Parent: "COV-30"},
		{Identifier: "COV-41", Role: status.RoleReady, Parent: "COV-40"},
		{Identifier: "COV-50", Role: status.RoleReady},                      // its own draft spec holds it
		{Identifier: "COV-51", Role: status.RoleUnmapped, Parent: "COV-10"}, // in the backlog: needs planning
		{Identifier: "COV-61", Role: status.RoleReady, Parent: "COV-60"},    // its parent has no request
		{Identifier: "COV-22", Role: status.RoleReady, Parent: "COV-20"},    // its own request, under a proposed one
		{Identifier: "COV-32", Role: status.RoleReady, Parent: "COV-30"},    // its own request, under an approved one
		{Identifier: "COV-12", Role: status.RoleReady, Parent: "COV-11"},    // under COV-11, under a draft spec
		{Identifier: "COV-33", Role: status.RoleReady, Parent: "COV-31"},    // under COV-31, under an approved spec
		{Identifier: "COV-95", Role: status.RoleReady, Parent: "COV-96"},    // parents in a cycle
		{Identifier: "COV-96", Role: status.RoleReady, Parent: "COV-95"},
	}
	parents := map[string]books.Request{"OTH-10": {ID: "OTH-10", State: books.Proposed}}
	issues = append(issues,
		status.BoardIssue{Identifier: "COV-71", Role: status.RoleReady, Parent: "OTH-10", ParentProject: "prj_other"}, // its parent's request is in another project
		status.BoardIssue{Identifier: "COV-81", Role: status.RoleReady, Parent: "COV-10", ParentProject: "prj_other"}, // its parent is in another project, which has no request for it
		status.BoardIssue{Identifier: "COV-91", Role: status.RoleReady, Parent: "COV-10", ParentProject: "prj_proj"},  // its parent is in the project
	)
	v := statusView(jam.Project{ID: "prj_proj", Name: "proj"}, nil, nil, reqs, parents, nil, map[string]StatusPage{}, nil, issues, "COV", nil, time.Now())
	type row struct {
		status  string
		waitsOn []string
	}
	want := map[string]row{
		"COV-11": {"waiting", []string{"spec: not approved"}},
		"COV-21": {"blocked", []string{"spec: not approved", "request: stale"}},
		"COV-31": {"ready", []string{}},
		"COV-41": {"waiting", []string{"request: conflict"}},
		"COV-50": {"waiting", []string{"spec: not approved"}},
		"COV-12": {"waiting", []string{"spec: not approved"}},
		"COV-33": {"ready", []string{}},
		"COV-95": {"ready", []string{}},
		"COV-96": {"ready", []string{}},
		"COV-51": {"plan", []string{}},
		"COV-61": {"ready", []string{}},
		"COV-22": {"waiting", []string{"spec: not approved"}},
		"COV-32": {"waiting", []string{"request: conflict"}},
		"COV-71": {"waiting", []string{"spec: not approved"}},
		"COV-81": {"ready", []string{}},
		"COV-91": {"waiting", []string{"spec: not approved"}},
	}
	for _, tk := range v.Tickets {
		if got := (row{tk.Status, tk.WaitsOn}); !reflect.DeepEqual(got, want[tk.Identifier]) {
			t.Errorf("%s = %+v; want %+v", tk.Identifier, got, want[tk.Identifier])
		}
	}
	if len(v.Tickets) != len(want) {
		t.Errorf("%d tickets; want %d", len(v.Tickets), len(want))
	}
}

// A sub-issue whose parent unit is in another project waits on the parent's
// draft request, read from the parent's project, as the Requisitioner holds
// it (jam.ParentRequest).
func TestStatusAPIParentInAnotherProject(t *testing.T) {
	board := &fakeBoard{}
	e, p, _, h := statusEnv(t, &fakeStatus{board: board, ownTeam: "COV"}, nil)
	if err := e.st.CreateProject("other"); err != nil {
		t.Fatal(err)
	}
	other, _ := e.st.GetProject("other")
	switchTree(t, e.Deps.Books.(*books.Mem), string(other.ID), books.TreeRequest{ID: "OTH-10", Title: "x", Changelog: "x", State: books.Proposed, Version: 1})
	board.issues = []status.BoardIssue{
		{Identifier: "COV-1", Role: status.RoleReady, Team: "COV", Parent: "OTH-10", ParentProject: string(other.ID)},
		{Identifier: "COV-2", Role: status.RoleReady, Team: "COV", Parent: "OTH-11", ParentProject: string(other.ID)}, // its parent has no request
	}
	rec := getStatus(h, p, "proj")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	var v StatusView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, tk := range v.Tickets {
		got[tk.Identifier] = tk.Status
	}
	if want := map[string]string{"COV-1": "waiting", "COV-2": "ready"}; !reflect.DeepEqual(got, want) {
		t.Errorf("statuses = %v; want %v", got, want)
	}
}

// A blocker in another project shows its key and status to everyone, and
// its title and link only to a member of its project; a ticket carries its
// owner and lane.
func TestStatusAPICrossProjectBlocker(t *testing.T) {
	board := &fakeBoard{}
	var m status.Map
	if err := json.Unmarshal([]byte(`{"title":"Jam","districts":[
 {"id":"others","name":"Others","at":[0,0],"size":[2,2],"height":1,"outside":true,"teams":["OTH"],"pages":[]}]}`), &m); err != nil {
		t.Fatal(err)
	}
	e, p, _, h := statusEnv(t, &fakeStatus{board: board, ownTeam: "COV"}, &books.Set{Commit: "c1", Map: &m})
	for _, name := range []string{"other", "mine"} {
		if err := e.st.CreateProject(name); err != nil {
			t.Fatal(err)
		}
	}
	p.Projects = append(p.Projects, "mine")
	proj, _ := e.st.GetProject("proj")
	other, _ := e.st.GetProject("other")
	mine, _ := e.st.GetProject("mine")
	board.issues = []status.BoardIssue{{
		Identifier: "COV-1", Role: status.RoleTodo, Lane: status.LaneAutonomous, Owner: "user:alice", Team: "COV", Own: true,
		Blockers: []status.BoardBlocker{
			{Identifier: "OTH-1", Title: "Secret", URL: "/app/user/w/OTH-1", State: "in-progress", Team: "OTH", Project: string(other.ID)},
			{Identifier: "MIN-1", Title: "Mine", URL: "/app/user/w/MIN-1", State: "todo", Team: "MIN", Project: string(mine.ID)},
			{Identifier: "COV-2", Title: "Own", URL: "/app/user/w/COV-2", State: "done", Team: "COV", Satisfied: true, Project: string(proj.ID)},
			{Identifier: "AET-7", Title: "Tracker's", URL: "https://linear.app/x/issue/AET-7", State: "In Review", Team: "AET"},
		},
	}}
	rec := getStatus(h, p, "proj")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	v := decodeAs[StatusView](t, rec)
	tk := ticketOf(t, v, "COV-1")
	if tk.Owner != "user:alice" || tk.Lane != "autonomous" || tk.Status != "waiting" || !tk.Own {
		t.Errorf("COV-1 = %+v; want waiting, Jam's own, owned by user:alice on lane autonomous", tk)
	}
	// OTH-1 is drawn on others, blanked there too.
	if want := []StatusBlocker{{Identifier: "OTH-1", State: "in-progress", Team: "OTH", District: "others"}}; !reflect.DeepEqual(v.Outside, want) {
		t.Errorf("outside = %+v\nwant %+v", v.Outside, want)
	}
	want := []StatusBlocker{
		{Identifier: "OTH-1", State: "in-progress", Team: "OTH", District: "others"},
		{Identifier: "MIN-1", Title: "Mine", URL: "/app/user/w/MIN-1", State: "todo", Team: "MIN"},
		{Identifier: "COV-2", Title: "Own", URL: "/app/user/w/COV-2", State: "done", Team: "COV", Satisfied: true},
		{Identifier: "AET-7", Title: "Tracker's", URL: "https://linear.app/x/issue/AET-7", State: "In Review", Team: "AET"},
	}
	if !reflect.DeepEqual(tk.Blockers, want) {
		t.Errorf("COV-1 blockers = %+v\nwant %+v", tk.Blockers, want)
	}
	if !slices.Contains(tk.WaitsOn, "OTH-1 (in-progress)") {
		t.Errorf("COV-1 waits on %v; want OTH-1 (in-progress) among them", tk.WaitsOn)
	}
}

// heldBySpecs reads the approval gate as the Requisitioner does
// (jam.HoldingSpec): up through every unit over a ticket, past a parent in
// another project, so a proposed spec above that parent holds the ticket.
func TestStatusHeldBySpecs(t *testing.T) {
	ctx := t.Context()
	units := jam.NewMemUnitStore(nil, nil)
	st := books.NewMem(anchors.StripMarks)
	unit := func(project ident.ID, key string, parent ident.ID) jam.UnitState {
		t.Helper()
		u, err := units.CreateRef(ctx, project, &jam.UnitRef{Connection: "linear", Key: key}, false)
		if err != nil {
			t.Fatal(err)
		}
		if parent != "" {
			if u, err = units.Append(ctx, u.ID, jam.NewUnitEvent("linear", time.Now(), jam.IssueObservedData{Updated: time.Now(), Parent: &parent})); err != nil {
				t.Fatal(err)
			}
		}
		return u
	}
	spec := func(project ident.ID, id string, state books.State) {
		t.Helper()
		switchTree(t, st, string(project), books.TreeRequest{ID: id, Title: "x", Changelog: "x", State: state, Version: 1})
	}
	proj := jam.Project{ID: "prj_proj", Name: "proj"}
	g := unit("prj_other", "OTH-1", "")        // proposed
	p := unit("prj_other", "OTH-2", g.ID)      // no spec of its own
	unit(proj.ID, "COV-1", p.ID)               // under both
	unit(proj.ID, "COV-2", "")                 // no spec over it
	spec("prj_other", "OTH-1", books.Proposed) // switchTree makes the set:
	spec("prj_proj", "COV-9", books.Approved)  // one request per project
	h := &handler{d: Deps{Units: units, Books: st, Trees: st}, lg: slog.New(slog.DiscardHandler)}
	unit(proj.ID, "COV-3", "") // not on the board: not read
	board := []status.BoardIssue{{Identifier: "COV-1", Role: status.RoleReady}, {Identifier: "COV-2", Role: status.RoleReady},
		{Identifier: "COV-4", Role: status.RoleCanceled}}
	unit(proj.ID, "COV-4", g.ID) // canceled: not shown, not read
	held, err := h.heldBySpecs(ctx, proj, board, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]bool{"COV-1": true, "COV-2": false}; !reflect.DeepEqual(held, want) {
		t.Errorf("heldBySpecs = %v, want %v", held, want)
	}
	// So the view shows COV-1 waiting, whatever the board says of its parents.
	v := statusView(proj, nil, nil, map[string]books.Request{}, map[string]books.Request{}, held, map[string]StatusPage{}, nil,
		[]status.BoardIssue{{Identifier: "COV-1", Role: status.RoleReady, Parent: "OTH-2", ParentProject: "prj_other"}}, "COV", nil, time.Now())
	if tk := v.Tickets[0]; tk.Status != "waiting" || !slices.Equal(tk.WaitsOn, []string{"spec: not approved"}) {
		t.Errorf("COV-1 = %s %v, want waiting on spec: not approved", tk.Status, tk.WaitsOn)
	}
}

// switchTree moves project's books in st to the block model, with requests.
func switchTree(t *testing.T, st *books.Mem, project string, requests ...books.TreeRequest) {
	t.Helper()
	pg, probs := tree.FromMarkdown("help", "start.md", "# Start\n\nHi.\n", &tree.Counter{}, nil)
	if pg == nil || len(probs) > 0 {
		t.Fatalf("FromMarkdown: %v", probs)
	}
	if _, err := st.Replace(t.Context(), project, books.Set{Commit: "c1"}); err != nil {
		t.Fatal(err)
	}
	bk := []books.TreeBook{{Folder: "help", Name: "help", Title: "Help", Label: "help/", Nav: []books.NavEntry{{Page: pg.ID, Title: "Start"}}}}
	if err := st.SwitchToTree(t.Context(), project, bk, []tree.Page{*pg}, nil, requests); err != nil {
		t.Fatal(err)
	}
}

// A draft spec on the block model holds its unit's ticket as a marks spec
// does: the held map reads it through the project's own model.
func TestStatusHeldByTreeSpec(t *testing.T) {
	ctx := t.Context()
	units := jam.NewMemUnitStore(nil, nil)
	st := books.NewMem(anchors.StripMarks)
	proj := jam.Project{ID: "prj_proj", Name: "proj"}
	u, err := units.CreateRef(ctx, proj.ID, &jam.UnitRef{Connection: "linear", Key: "COV-1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	switchTree(t, st, string(proj.ID), books.TreeRequest{ID: "COV-1", Unit: string(u.ID), Title: "One", Changelog: "x", State: books.Draft})
	h := &handler{d: Deps{Units: units, Books: st, Trees: st}, lg: slog.New(slog.DiscardHandler)}
	board := []status.BoardIssue{{Identifier: "COV-1", Role: status.RoleReady}}
	held, err := h.heldBySpecs(ctx, proj, board, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]bool{"COV-1": true}; !reflect.DeepEqual(held, want) {
		t.Fatalf("heldBySpecs = %v, want %v", held, want)
	}
	v := statusView(proj, nil, nil, map[string]books.Request{}, map[string]books.Request{}, held, map[string]StatusPage{}, nil, board, "COV", nil, time.Now())
	if tk := v.Tickets[0]; tk.Status != "waiting" || !slices.Equal(tk.WaitsOn, []string{"spec: not approved"}) {
		t.Errorf("COV-1 = %s %v, want waiting on spec: not approved", tk.Status, tk.WaitsOn)
	}
}

// statusTreeEnv is treeBooksEnv with the status view over a board of COV-9
// (the unit of the open request, which rewords a line of help/start, and
// names it in its pages), COV-8 (no spec; a page: label and a title that
// name the page, but no pages), and COV-7 (no spec; a page id that is no
// page, then help/start), and the tree's request COV-9 in state.
func statusTreeEnv(t *testing.T) (*env, jam.Participant, *books.Mem, string) {
	t.Helper()
	e, p, _, start := treeBooksEnv(t)
	proj, _ := e.st.GetProject("proj")
	e.Deps.Status = &fakeStatus{ownTeam: "COV", board: &fakeBoard{issues: []status.BoardIssue{
		{Identifier: "COV-9", Title: "Reword", Role: status.RoleReady, Team: "COV", Pages: []string{start.ID}},
		{Identifier: "COV-8", Title: start.ID, Role: status.RoleReady, Team: "COV", Labels: []string{"page:help/start", "page:" + start.ID}},
		{Identifier: "COV-7", Title: "Two pages", Role: status.RoleReady, Team: "COV", Pages: []string{"p999zz", start.ID}},
	}}}
	return e, p, e.Deps.Trees.(*books.Mem), string(proj.ID)
}

// On the block model a ticket stands on the district that covers the first
// of its pages that any district covers (books.Cover): here help/start, by
// its id; never by its labels or its title.
func TestStatusTreePlacesByCoverage(t *testing.T) {
	e, p, st, proj := statusTreeEnv(t)
	bs, err := st.TreeBooks(t.Context(), proj)
	if err != nil || len(bs) == 0 || len(bs[0].Nav) < 2 {
		t.Fatalf("books = %+v, %v", bs, err)
	}
	yml := "title: T\ndistricts:\n  - {id: other, name: O, at: [0, 0], size: [1, 1], pages: [n999]}\n" +
		"  - {id: help, name: H, at: [2, 0], size: [1, 1], pages: [" + bs[0].Nav[1].Page + "]}\n"
	if _, err := st.SetMap(t.Context(), proj, []byte(yml), 0); err != nil {
		t.Fatal(err)
	}
	rec := getStatus(Handler(e.Deps, slog.New(slog.DiscardHandler)), p, "proj")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	v := decodeAs[StatusView](t, rec)
	if d := ticketOf(t, v, "COV-9").District; d != "help" {
		t.Errorf("COV-9 district = %q, want help", d)
	}
	if d := ticketOf(t, v, "COV-8").District; d != status.Unplaced {
		t.Errorf("COV-8 district = %q, want %s", d, status.Unplaced)
	}
	if d := ticketOf(t, v, "COV-7").District; d != "help" {
		t.Errorf("COV-7 district = %q, want help, by its second page", d)
	}
	start := bs[0].Nav[1].Page
	want := []StatusPage{{ID: "p999zz", Title: "p999zz"}, {ID: start, Title: "Start", URL: jam.BookPageRoute("proj", "help", start, "Start")}}
	if got := ticketOf(t, v, "COV-7").Pages; !reflect.DeepEqual(got, want) {
		t.Errorf("COV-7 pages = %+v, want %+v", got, want)
	}
	if got := ticketOf(t, v, "COV-8").Pages; got == nil || len(got) != 0 {
		t.Errorf("COV-8 pages = %#v, want [] (no page: labels)", got)
	}
}

func ticketOf(t *testing.T, v StatusView, id string) StatusTicket {
	t.Helper()
	i := slices.IndexFunc(v.Tickets, func(tk StatusTicket) bool { return tk.Identifier == id })
	if i < 0 {
		t.Fatalf("tickets = %+v; want %s", v.Tickets, id)
	}
	return v.Tickets[i]
}

// On the block model a ticket that is a spec's unit lists the spec's change
// lines, any other lists none (not null), and its pages come from the trees.
func TestStatusTreeTicketChanges(t *testing.T) {
	e, p, st, proj := statusTreeEnv(t)
	rec := getStatus(Handler(e.Deps, slog.New(slog.DiscardHandler)), p, "proj")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	v := decodeAs[StatusView](t, rec)
	if tk := ticketOf(t, v, "COV-9"); len(tk.Changes) != 1 || tk.Changes[0].Kind != tree.ChangeKindChanged {
		t.Errorf("COV-9 changes = %+v, want one changed line", tk.Changes)
	}
	if tk := ticketOf(t, v, "COV-8"); tk.Changes == nil || len(tk.Changes) != 0 {
		t.Errorf("COV-8 changes = %#v, want []", tk.Changes)
	}
	pages, err := st.TreePages(t.Context(), proj, "help")
	if err != nil || len(pages) != 1 {
		t.Fatalf("pages = %v, %v", pages, err)
	}
	want := []StatusPage{{ID: pages[0].ID, Title: "Start", URL: jam.BookPageRoute("proj", "help", pages[0].ID, "Start")}}
	if got := ticketOf(t, v, "COV-9").Pages; !reflect.DeepEqual(got, want) {
		t.Errorf("COV-9 pages = %+v, want %+v", got, want)
	}
	if !strings.Contains(rec.Body.String(), `"changes":[]`) {
		t.Errorf("body has no empty changes: %s", rec.Body)
	}
}

// A marks project's tickets all carry changes: [].
func TestStatusMarksTicketChangesEmpty(t *testing.T) {
	set := statusSet(t)
	_, p, _, h := statusEnv(t, &fakeStatus{board: &fakeBoard{issues: statusIssues(time.Now())}, ownTeam: "COV"}, &set)
	rec := getStatus(h, p, "proj")
	v := decodeAs[StatusView](t, rec)
	if len(v.Tickets) == 0 {
		t.Fatal("no tickets")
	}
	for _, tk := range v.Tickets {
		if tk.Changes == nil || len(tk.Changes) != 0 {
			t.Errorf("%s changes = %#v, want []", tk.Identifier, tk.Changes)
		}
	}
	if strings.Contains(rec.Body.String(), `"changes":null`) {
		t.Errorf("body has null changes: %s", rec.Body)
	}
}

// A ticket names a page by its id: after a move it still resolves, and its
// route, which names it by id, stays the same.
func TestStatusPageAfterMove(t *testing.T) {
	e, p, st, proj := statusTreeEnv(t)
	pages, err := st.TreePages(t.Context(), proj, "help")
	if err != nil || len(pages) != 1 {
		t.Fatalf("pages = %v, %v", pages, err)
	}
	moved := pages[0]
	moved.Path = "guides/start.md"
	for _, to := range []books.State{books.Proposed, books.Approved, books.Building} {
		if _, err := st.SetTreeRequestState(t.Context(), proj, "COV-9", to); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.ApplyTree(t.Context(), proj, "COV-9", []tree.Page{moved}, nil, nil); err != nil {
		t.Fatal(err)
	}
	v := decodeAs[StatusView](t, getStatus(Handler(e.Deps, slog.New(slog.DiscardHandler)), p, "proj"))
	want := []StatusPage{{ID: moved.ID, Title: "Start", URL: "/app/user/p/proj/books/help/" + moved.ID + "/start"}}
	if got := ticketOf(t, v, "COV-9").Pages; !reflect.DeepEqual(got, want) {
		t.Errorf("COV-9 pages = %+v, want %+v", got, want)
	}
}

// The card reads a tree spec's state and Check from the tree store, not
// from the project's frozen marks rows, in the project and in a parent's.
func TestStatusTreeSpecStateIsLive(t *testing.T) {
	e, p, st, proj := statusTreeEnv(t)
	ctx := t.Context()
	// the marks rows still hold COV-9 as a draft
	marks := books.NewMem(anchors.StripMarks)
	if _, err := marks.Replace(ctx, proj, books.Set{Commit: "c0", Requests: []books.Request{{ID: "COV-9", Config: []byte("title: x\n")}}}); err != nil {
		t.Fatal(err)
	}
	// a parent in another project, a draft in its marks rows
	if err := e.st.CreateProject("other"); err != nil {
		t.Fatal(err)
	}
	other, _ := e.st.GetProject("other")
	if _, err := marks.Replace(ctx, string(other.ID), books.Set{Commit: "c0", Requests: []books.Request{{ID: "OTH-1", Config: []byte("title: x\n")}}}); err != nil {
		t.Fatal(err)
	}
	e.Deps.Books = marks
	for _, to := range []books.State{books.Proposed, books.Approved} {
		if _, err := st.SetTreeRequestState(ctx, proj, "COV-9", to); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetTreeCheck(ctx, proj, nil, map[string]status.Request{"COV-9": {Ready: true}}); err != nil {
		t.Fatal(err)
	}
	switchTree(t, st, string(other.ID), books.TreeRequest{ID: "OTH-1", Unit: "OTH-1", Title: "Parent", State: books.Approved, Version: 1})
	e.Deps.Status = &fakeStatus{ownTeam: "COV", board: &fakeBoard{issues: []status.BoardIssue{
		{Identifier: "COV-9", Role: status.RoleReady, Team: "COV"},
		{Identifier: "COV-20", Role: status.RoleReady, Team: "COV", Parent: "OTH-1", ParentProject: string(other.ID)},
	}}}
	v := decodeAs[StatusView](t, getStatus(Handler(e.Deps, slog.New(slog.DiscardHandler)), p, "proj"))
	for _, id := range []string{"COV-9", "COV-20"} {
		if tk := ticketOf(t, v, id); tk.Status != "ready" || len(tk.WaitsOn) != 0 {
			t.Errorf("%s = %s %v, want ready: its tree spec is approved", id, tk.Status, tk.WaitsOn)
		}
	}
	// and a proposed tree spec still holds it
	if _, err := st.SetTreeRequestState(ctx, proj, "COV-9", books.Proposed); err != nil {
		t.Fatal(err)
	}
	v = decodeAs[StatusView](t, getStatus(Handler(e.Deps, slog.New(slog.DiscardHandler)), p, "proj"))
	if tk := ticketOf(t, v, "COV-9"); tk.Status != "waiting" {
		t.Errorf("COV-9 = %s, want waiting on its proposed tree spec", tk.Status)
	}
}

func TestStatusTicketSpecURL(t *testing.T) {
	reqs := map[string]books.Request{
		"COV-9": {ID: "COV-9", State: books.Draft},
		"COV-8": {ID: "COV-8", State: books.Applied},
	}
	issues := []status.BoardIssue{
		{Identifier: "COV-9", Role: status.RoleReady},
		{Identifier: "COV-7", Role: status.RoleReady},
		{Identifier: "COV-8", Role: status.RoleReady},
	}
	v := statusView(jam.Project{ID: "prj_jam", Name: "jam"}, nil, nil, reqs, map[string]books.Request{}, nil, map[string]StatusPage{}, nil, issues, "COV", nil, time.Now())
	for id, want := range map[string]string{"COV-9": "/app/user/p/jam/books?v=COV-9", "COV-7": "", "COV-8": ""} {
		if got := ticketOf(t, v, id).SpecURL; got != want {
			t.Errorf("%s specUrl = %q, want %q", id, got, want)
		}
	}
}
