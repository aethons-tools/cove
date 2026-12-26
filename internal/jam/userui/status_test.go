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
	"github.com/aethons-tools/cove/internal/tracker"
)

// The status view's API (metafore/books/architecture/usage/jam/status-view.md):
// GET api/projects/{project}/status over a fake board and an in-memory
// books store.

type fakeBoard struct {
	issues []tracker.BoardIssue
	err    error
	since  time.Time
}

func (b *fakeBoard) ListBoard(_ context.Context, doneSince time.Time) ([]tracker.BoardIssue, error) {
	b.since = doneSince
	return b.issues, b.err
}

type fakeStatus struct {
	board   tracker.BoardLister
	ownTeam string
	err     error
	asked   string
}

func (f *fakeStatus) Board(_ context.Context, projectID string) (tracker.BoardLister, string, error) {
	f.asked = projectID
	return f.board, f.ownTeam, f.err
}

const statusMapJSON = `{"title":"Jam","districts":[
 {"id":"intercom","name":"Intercom & sessions","at":[0,0],"size":[4,3],"height":1.2,"outside":false,"teams":[],"pages":["arch/usage/jam/session-*"]},
 {"id":"books","name":"Books","at":[5,0],"size":[3,3],"height":1,"outside":false,"teams":[],"pages":["arch/book-build"]},
 {"id":"process","name":"Process","at":[0,5],"size":[2,2],"height":1,"outside":true,"teams":["AET"],"pages":[]}],
 "links":[["intercom","books"]]}`

// statusSet is proj's import: the map, the architecture book (labeled
// arch/) with book-build.md, a page whose front matter names its id, and
// one with no heading, a second book that also has arch/book-build, and
// requests COV-3 (conflicts), COV-2 (ready) and COV-8 (no state).
func statusSet(t *testing.T) books.Set {
	t.Helper()
	var m status.Map
	if err := json.Unmarshal([]byte(statusMapJSON), &m); err != nil {
		t.Fatal(err)
	}
	return books.Set{Commit: "c1", Map: &m,
		Books: []books.BookFiles{
			{Book: books.Book{Name: "jam", Folder: "architecture", Label: "arch/", Config: []byte("name: jam\n")},
				Files: []books.File{
					{Path: "book-build.md", Data: []byte("# The book build\n\nHow it builds.\n")},
					{Path: "usage/jam/session card.md", Data: []byte("---\nid: usage/jam/session-card\n---\n# Session cards\n")},
					{Path: "untitled.md", Data: []byte("No heading.\n")},
					{Path: "nav.md", Data: []byte("* [Build](book-build.md)\n")},
				}},
			{Book: books.Book{Name: "copy", Folder: "zcopy", Label: "arch/", Config: []byte("name: copy\n")},
				Files: []books.File{{Path: "book-build.md", Data: []byte("# Another book build\n")}}},
		},
		Requests: []books.Request{
			{ID: "COV-3", Config: []byte("title: x\n"), Check: &status.Request{Conflicts: []string{"COV-9"}}},
			{ID: "COV-2", Config: []byte("title: x\n"), Check: &status.Request{Ready: true}},
			{ID: "COV-8", Config: []byte("title: x\n")},
		},
	}
}

// statusIssues is a board: one ticket per status, a canceled one, and one
// done before the window.
func statusIssues(now time.Time) []tracker.BoardIssue {
	return []tracker.BoardIssue{
		{Identifier: "COV-1", Title: "Shipped", Role: tracker.RoleDone, DoneAt: now.Add(-time.Hour), Team: "COV",
			Labels: []string{"page:arch/usage/jam/session-card", "page:arch/untitled"}},
		{Identifier: "COV-2", Title: "Ready, its request ready", Role: tracker.RoleReady, Team: "COV",
			Labels: []string{"bug", "page:arch/book-build", "page:arch/nowhere"}},
		{Identifier: "COV-3", Title: "Its request conflicts", Role: tracker.RoleReady, Team: "COV"},
		{Identifier: "COV-4", Title: "Waits on another team", Role: tracker.RoleInProgress, Team: "COV",
			Blockers: []tracker.BoardBlocker{{Identifier: "AET-7", Title: "Process", State: "In Review", Team: "AET"}}},
		{Identifier: "COV-5", Title: "Also waits on it", Role: tracker.RoleUnmapped, Team: "COV",
			Blockers: []tracker.BoardBlocker{{Identifier: "AET-7", Title: "Process", State: "In Review", Team: "AET"},
				{Identifier: "COV-1", State: "Done", Team: "COV", Satisfied: true}}},
		{Identifier: "COV-6", Title: "Canceled", Role: tracker.RoleCanceled, Team: "COV"},
		{Identifier: "COV-7", Title: "Done long ago", Role: tracker.RoleDone, DoneAt: now.Add(-72 * time.Hour), Team: "COV"},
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
	e.Deps.Books = st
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
	// Canceled COV-6 and COV-7, done before the window, aren't shown.
	want := []row{
		{"COV-1", "done", "intercom"}, {"COV-2", "ready", "books"}, {"COV-3", "waiting", status.Unplaced},
		{"COV-4", "blocked", status.Unplaced}, {"COV-5", "plan", status.Unplaced},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tickets = %v\nwant %v", got, want)
	}
	byID := map[string]StatusTicket{}
	for _, tk := range v.Tickets {
		byID[tk.Identifier] = tk
	}
	// The first book by folder has arch/book-build; arch/nowhere is in no
	// book, so it has no URL.
	wantPages := []StatusPage{
		{Label: "arch/book-build", Title: "The book build", URL: "/app/user/p/proj/books/architecture/book-build"},
		{Label: "arch/nowhere", Title: "arch/nowhere"},
	}
	if got := byID["COV-2"].Pages; !reflect.DeepEqual(got, wantPages) {
		t.Errorf("COV-2 pages = %+v\nwant %+v", got, wantPages)
	}
	// A page's label is its front matter's id when it has one, and its
	// path is escaped; a page with no heading keeps its label as its title.
	wantPages = []StatusPage{
		{Label: "arch/usage/jam/session-card", Title: "Session cards", URL: "/app/user/p/proj/books/architecture/usage/jam/session%20card"},
		{Label: "arch/untitled", Title: "arch/untitled", URL: "/app/user/p/proj/books/architecture/untitled"},
	}
	if got := byID["COV-1"].Pages; !reflect.DeepEqual(got, wantPages) {
		t.Errorf("COV-1 pages = %+v\nwant %+v", got, wantPages)
	}
	if got := byID["COV-2"].WaitsOn; len(got) != 0 {
		t.Errorf("COV-2 waits on %v, want nothing", got)
	}
	if got := byID["COV-3"].WaitsOn; !reflect.DeepEqual(got, []string{"request: conflict"}) {
		t.Errorf("COV-3 waits on %v", got)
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

// A non-member, an unknown project and a project with no requisitioner are
// all not found.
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
// its blockers; no books, so each page keeps its label as its title.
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
					if pg.URL != "" || pg.Title != pg.Label {
						t.Errorf("%s page %+v, want its label as its title and no URL", tk.Identifier, pg)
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
	issues := []tracker.BoardIssue{
		{Identifier: "COV-11", Role: tracker.RoleReady, Parent: "COV-10"},
		{Identifier: "COV-21", Role: tracker.RoleInProgress, Parent: "COV-20"},
		{Identifier: "COV-31", Role: tracker.RoleReady, Parent: "COV-30"},
		{Identifier: "COV-41", Role: tracker.RoleReady, Parent: "COV-40"},
		{Identifier: "COV-50", Role: tracker.RoleReady},                      // its own draft spec holds it
		{Identifier: "COV-51", Role: tracker.RoleUnmapped, Parent: "COV-10"}, // in the backlog: needs planning
		{Identifier: "COV-61", Role: tracker.RoleReady, Parent: "COV-60"},    // its parent has no request
		{Identifier: "COV-22", Role: tracker.RoleReady, Parent: "COV-20"},    // its own request, under a proposed one
		{Identifier: "COV-32", Role: tracker.RoleReady, Parent: "COV-30"},    // its own request, under an approved one
		{Identifier: "COV-12", Role: tracker.RoleReady, Parent: "COV-11"},    // under COV-11, under a draft spec
		{Identifier: "COV-33", Role: tracker.RoleReady, Parent: "COV-31"},    // under COV-31, under an approved spec
		{Identifier: "COV-95", Role: tracker.RoleReady, Parent: "COV-96"},    // parents in a cycle
		{Identifier: "COV-96", Role: tracker.RoleReady, Parent: "COV-95"},
	}
	parents := map[string]books.Request{"OTH-10": {ID: "OTH-10", State: books.Proposed}}
	issues = append(issues,
		tracker.BoardIssue{Identifier: "COV-71", Role: tracker.RoleReady, Parent: "OTH-10", ParentProject: "prj_other"}, // its parent's request is in another project
		tracker.BoardIssue{Identifier: "COV-81", Role: tracker.RoleReady, Parent: "COV-10", ParentProject: "prj_other"}, // its parent is in another project, which has no request for it
		tracker.BoardIssue{Identifier: "COV-91", Role: tracker.RoleReady, Parent: "COV-10", ParentProject: "prj_proj"},  // its parent is in the project
	)
	v := statusView(jam.Project{ID: "prj_proj", Name: "proj"}, nil, reqs, parents, nil, map[string]StatusPage{}, nil, issues, "COV", time.Now())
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

// removedBook is a books store where a re-import removed the architecture
// book between Books and its pages, and whose Files fails: the status view
// reads pages with Pages, not every file's bytes.
type removedBook struct{ books.Store }

func (s removedBook) Pages(ctx context.Context, project, folder string) ([]books.File, error) {
	if folder == "architecture" {
		return nil, books.ErrNotFound
	}
	return s.Store.Pages(ctx, project, folder)
}

func (removedBook) Files(context.Context, string, string) ([]books.File, error) {
	return nil, errors.New("Files read every file's bytes")
}

// A book removed while the status view reads it is left out, not a 500.
func TestStatusAPIBookRemoved(t *testing.T) {
	set := statusSet(t)
	e, p, _, _ := statusEnv(t, &fakeStatus{board: &fakeBoard{issues: statusIssues(time.Now())}, ownTeam: "COV"}, &set)
	e.Deps.Books = removedBook{e.Deps.Books}
	rec := getStatus(Handler(e.Deps, slog.New(slog.DiscardHandler)), p, "proj")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	v := decodeAs[StatusView](t, rec)
	want := []StatusPage{
		{Label: "arch/book-build", Title: "Another book build", URL: "/app/user/p/proj/books/zcopy/book-build"},
		{Label: "arch/nowhere", Title: "arch/nowhere"},
	}
	i := slices.IndexFunc(v.Tickets, func(tk StatusTicket) bool { return tk.Identifier == "COV-2" })
	if i < 0 {
		t.Fatalf("tickets = %+v; want COV-2", v.Tickets)
	}
	if got := v.Tickets[i].Pages; !reflect.DeepEqual(got, want) {
		t.Errorf("COV-2 pages = %+v\nwant %+v", got, want)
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
	set := books.Set{Commit: "c1", Requests: []books.Request{{ID: "OTH-10", Config: []byte("title: x\n")}}}
	if _, err := e.Deps.Books.Replace(t.Context(), string(other.ID), set); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Deps.Books.SetRequestState(t.Context(), string(other.ID), "OTH-10", books.Proposed); err != nil {
		t.Fatal(err)
	}
	board.issues = []tracker.BoardIssue{
		{Identifier: "COV-1", Role: tracker.RoleReady, Team: "COV", Parent: "OTH-10", ParentProject: string(other.ID)},
		{Identifier: "COV-2", Role: tracker.RoleReady, Team: "COV", Parent: "OTH-11", ParentProject: string(other.ID)}, // its parent has no request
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

// heldBySpecs reads the approval gate as the Requisitioner does
// (jam.HoldingSpec): up through every unit over a ticket, past a parent in
// another project, so a proposed spec above that parent holds the ticket.
func TestStatusHeldBySpecs(t *testing.T) {
	ctx := t.Context()
	units := jam.NewMemUnitStore(nil, nil)
	st := books.NewMem(anchors.StripMarks)
	unit := func(project ident.ID, key string, parent ident.ID) jam.UnitState {
		t.Helper()
		u, err := units.Create(ctx, project, &jam.UnitRef{Connection: "linear", Key: key}, false)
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
		if _, err := st.Replace(ctx, string(project), books.Set{Commit: "c1", Requests: []books.Request{{ID: id, Config: []byte("title: x\nchangelog: x\n")}}}); err != nil {
			t.Fatal(err)
		}
		if state == books.Approved { // as Replace imports it
			return
		}
		if _, err := st.SetRequestState(ctx, string(project), id, state); err != nil {
			t.Fatal(err)
		}
	}
	proj := jam.Project{ID: "prj_proj", Name: "proj"}
	g := unit("prj_other", "OTH-1", "")        // proposed
	p := unit("prj_other", "OTH-2", g.ID)      // no spec of its own
	unit(proj.ID, "COV-1", p.ID)               // under both
	unit(proj.ID, "COV-2", "")                 // no spec over it
	spec("prj_other", "OTH-1", books.Proposed) // Replace replaces the set:
	spec("prj_proj", "COV-9", books.Approved)  // one request per project
	h := &handler{d: Deps{Units: units, Books: st}, lg: slog.New(slog.DiscardHandler)}
	unit(proj.ID, "COV-3", "") // not on the board: not read
	board := []tracker.BoardIssue{{Identifier: "COV-1", Role: tracker.RoleReady}, {Identifier: "COV-2", Role: tracker.RoleReady},
		{Identifier: "COV-4", Role: tracker.RoleCanceled}}
	unit(proj.ID, "COV-4", g.ID) // canceled: not shown, not read
	held, err := h.heldBySpecs(ctx, proj, board, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]bool{"COV-1": true, "COV-2": false}; !reflect.DeepEqual(held, want) {
		t.Errorf("heldBySpecs = %v, want %v", held, want)
	}
	// So the view shows COV-1 waiting, whatever the board says of its parents.
	v := statusView(proj, nil, map[string]books.Request{}, map[string]books.Request{}, held, map[string]StatusPage{}, nil,
		[]tracker.BoardIssue{{Identifier: "COV-1", Role: tracker.RoleReady, Parent: "OTH-2", ParentProject: "prj_other"}}, "COV", time.Now())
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
	u, err := units.Create(ctx, proj.ID, &jam.UnitRef{Connection: "linear", Key: "COV-1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	switchTree(t, st, string(proj.ID), books.TreeRequest{ID: "COV-1", Unit: string(u.ID), Title: "One", Changelog: "x", State: books.Draft})
	h := &handler{d: Deps{Units: units, Books: st, Trees: st}, lg: slog.New(slog.DiscardHandler)}
	board := []tracker.BoardIssue{{Identifier: "COV-1", Role: tracker.RoleReady}}
	held, err := h.heldBySpecs(ctx, proj, board, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]bool{"COV-1": true}; !reflect.DeepEqual(held, want) {
		t.Fatalf("heldBySpecs = %v, want %v", held, want)
	}
	v := statusView(proj, nil, map[string]books.Request{}, map[string]books.Request{}, held, map[string]StatusPage{}, nil, board, "COV", time.Now())
	if tk := v.Tickets[0]; tk.Status != "waiting" || !slices.Equal(tk.WaitsOn, []string{"spec: not approved"}) {
		t.Errorf("COV-1 = %s %v, want waiting on spec: not approved", tk.Status, tk.WaitsOn)
	}
}

// statusTreeEnv is treeBooksEnv with the status view over a board of COV-9
// (the unit of the open request, which rewords a line of help/start), COV-8
// (no spec) and COV-7 (no spec), and the tree's request COV-9 in state.
func statusTreeEnv(t *testing.T) (*env, jam.Participant, *books.Mem, string) {
	t.Helper()
	e, p, _, _ := treeBooksEnv(t)
	proj, _ := e.st.GetProject("proj")
	e.Deps.Status = &fakeStatus{ownTeam: "COV", board: &fakeBoard{issues: []tracker.BoardIssue{
		{Identifier: "COV-9", Title: "Reword", Role: tracker.RoleReady, Team: "COV", Labels: []string{"page:help/start"}},
		{Identifier: "COV-8", Title: "No spec", Role: tracker.RoleReady, Team: "COV"},
	}}}
	return e, p, e.Deps.Trees.(*books.Mem), string(proj.ID)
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
	e, p, _, _ := statusTreeEnv(t)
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
	want := []StatusPage{{Label: "help/start", Title: "Start", URL: jam.BookPageRoute("proj", "help", "start.md")}}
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

// A page's label is stored with it: after a move its label still resolves,
// to the page's new route.
func TestStatusPageLabelAfterMove(t *testing.T) {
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
	want := []StatusPage{{Label: "help/start", Title: "Start", URL: jam.BookPageRoute("proj", "help", "guides/start.md")}}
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
	e.Deps.Status = &fakeStatus{ownTeam: "COV", board: &fakeBoard{issues: []tracker.BoardIssue{
		{Identifier: "COV-9", Role: tracker.RoleReady, Team: "COV"},
		{Identifier: "COV-20", Role: tracker.RoleReady, Team: "COV", Parent: "OTH-1", ParentProject: string(other.ID)},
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
	issues := []tracker.BoardIssue{
		{Identifier: "COV-9", Role: tracker.RoleReady},
		{Identifier: "COV-7", Role: tracker.RoleReady},
		{Identifier: "COV-8", Role: tracker.RoleReady},
	}
	v := statusView(jam.Project{ID: "prj_jam", Name: "jam"}, nil, reqs, map[string]books.Request{}, nil, map[string]StatusPage{}, nil, issues, "COV", time.Now())
	for id, want := range map[string]string{"COV-9": "/app/user/p/jam/books?v=COV-9", "COV-7": "", "COV-8": ""} {
		if got := ticketOf(t, v, id).SpecURL; got != want {
			t.Errorf("%s specUrl = %q, want %q", id, got, want)
		}
	}
}
