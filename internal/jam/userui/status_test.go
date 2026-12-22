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
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/appui"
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
	st := books.NewMem(anchors.Strip)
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

// The board is the specboard preview of the first agent in the chats that
// exposes one: an operator's chats list every session, in start order.
func TestStatusAPIBoard(t *testing.T) {
	e, p, personal, standing, h := boardEnv(t)
	get := func() StatusView {
		return statusAs(t, h, asPrincipal(httptest.NewRequest("GET", "/app/user/api/projects/proj/status", nil), p, true))
	}
	expose(t, e, personal, "app")
	expose(t, e, standing, "web", specboardPreview)
	want := &StatusBoard{Session: standing.ActorID, Preview: "https://specboard--" + standing.ActorID + ".preview.test/"}
	if got := get().Board; !reflect.DeepEqual(got, want) {
		t.Errorf("board = %+v, want %+v", got, want)
	}
	expose(t, e, personal, specboardPreview)
	want = &StatusBoard{Session: personal.ActorID, Preview: "https://specboard--" + personal.ActorID + ".preview.test/"}
	if got := get().Board; !reflect.DeepEqual(got, want) {
		t.Errorf("both expose one: board = %+v, want the first chat's %+v", got, want)
	}

	// A ticket session isn't in the chats, so its board isn't the view's.
	expose(t, e, personal)
	expose(t, e, standing)
	ticket, _, _ := ticketSession(t, e, p)
	expose(t, e, ticket, specboardPreview)
	h = Handler(e.Deps, nil) // ticketSession rewires the intercom
	if got := get().Board; got != nil {
		t.Errorf("only a ticket session exposes one: board = %+v, want none", got)
	}
}

// With no specboard preview, none the viewer has the preview right on, or
// previews off, the view has no board.
func TestStatusAPINoBoard(t *testing.T) {
	statusReq := func() *http.Request {
		return httptest.NewRequest("GET", "/app/user/api/projects/proj/status", nil)
	}
	t.Run("no preview", func(t *testing.T) {
		e, p, personal, standing, h := boardEnv(t)
		expose(t, e, personal, "app")
		expose(t, e, standing, "web")
		rec := getStatus(h, p, "proj")
		if v := decodeAs[StatusView](t, rec); v.Board != nil || strings.Contains(rec.Body.String(), `"board"`) {
			t.Errorf("board = %+v in %s, want it absent", v.Board, rec.Body)
		}
	})
	t.Run("no right", func(t *testing.T) {
		// A loopback admin with no operator opens every session's view, but
		// has the preview right only by the rules: here dev grants members none.
		e, p, _, standing, h := boardEnv(t)
		proj, _ := e.st.GetProject("proj")
		if err := e.st.PutRole(string(proj.ID), jam.Role{Name: "dev", Collaborate: jam.CollaboratePolicy{Preview: "none"}}); err != nil {
			t.Fatal(err)
		}
		expose(t, e, standing, specboardPreview)
		r := appui.WithPrincipal(jam.WithParticipant(statusReq(), p), appui.Principal{User: &p, Admin: true, Local: true})
		if got := statusAs(t, h, r).Board; got != nil {
			t.Errorf("board = %+v, want none", got)
		}
	})
	t.Run("previews off", func(t *testing.T) {
		e, p, personal, _, _ := boardEnv(t)
		expose(t, e, personal, specboardPreview)
		e.Deps.PreviewURL = nil
		h := Handler(e.Deps, nil)
		if got := decodeAs[StatusView](t, getStatus(h, p, "proj")).Board; got != nil {
			t.Errorf("board = %+v, want none", got)
		}
	})
}

// A viewer in two projects, with a session in each exposing a specboard,
// gets only the viewed project's board, and its chats list only that
// project's agents, though an operator's rail lists both.
func TestStatusAPIBoardOfTheViewedProject(t *testing.T) {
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
	expose(t, e, elsewhere, specboardPreview)
	expose(t, e, standing, specboardPreview)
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
	if want := (&StatusBoard{Session: standing.ActorID, Preview: "https://specboard--" + standing.ActorID + ".preview.test/"}); !reflect.DeepEqual(v.Board, want) {
		t.Errorf("proj's board = %+v, want its own session's %+v", v.Board, want)
	}
	if want := []string{personal.ActorID, standing.ActorID}; !slices.Equal(v.Agents, want) {
		t.Errorf("proj's agents = %v, want %v", v.Agents, want)
	}
	v = get("other")
	if want := (&StatusBoard{Session: elsewhere.ActorID, Preview: "https://specboard--" + elsewhere.ActorID + ".preview.test/"}); !reflect.DeepEqual(v.Board, want) {
		t.Errorf("other's board = %+v, want %+v", v.Board, want)
	}
	if want := []string{elsewhere.ActorID}; !slices.Equal(v.Agents, want) {
		t.Errorf("other's agents = %v, want %v", v.Agents, want)
	}
}

// A ticket's request is its own when it is a request's parent unit, else its
// parent unit's; a ticket under a draft or proposed request waits on its
// approval (status-view.md).
func TestStatusViewParentRequest(t *testing.T) {
	reqs := map[string]books.Request{
		"COV-10": {ID: "COV-10", State: books.Draft},
		"COV-20": {ID: "COV-20", State: books.Proposed, Check: &status.Request{Stale: []status.Stale{{Slot: "1"}}}},
		"COV-30": {ID: "COV-30", State: books.Approved, Check: &status.Request{Ready: true}},
		"COV-40": {ID: "COV-40", State: books.Building, Check: &status.Request{Conflicts: []string{"COV-9"}}},
		"COV-50": {ID: "COV-50", State: books.Draft, Check: &status.Request{Ready: true}},
	}
	issues := []tracker.BoardIssue{
		{Identifier: "COV-11", Role: tracker.RoleReady, Parent: "COV-10"},
		{Identifier: "COV-21", Role: tracker.RoleInProgress, Parent: "COV-20"},
		{Identifier: "COV-31", Role: tracker.RoleReady, Parent: "COV-30"},
		{Identifier: "COV-41", Role: tracker.RoleReady, Parent: "COV-40"},
		{Identifier: "COV-50", Role: tracker.RoleReady},                      // its own draft request holds nothing up
		{Identifier: "COV-51", Role: tracker.RoleUnmapped, Parent: "COV-10"}, // in the backlog: needs planning
		{Identifier: "COV-61", Role: tracker.RoleReady, Parent: "COV-60"},    // its parent has no request
	}
	v := statusView(jam.Project{Name: "proj"}, nil, reqs, map[string]StatusPage{}, issues, "COV", time.Now())
	type row struct {
		status  string
		waitsOn []string
	}
	want := map[string]row{
		"COV-11": {"waiting", []string{"request: not approved"}},
		"COV-21": {"blocked", []string{"request: not approved", "request: stale"}},
		"COV-31": {"ready", []string{}},
		"COV-41": {"waiting", []string{"request: conflict"}},
		"COV-50": {"ready", []string{}},
		"COV-51": {"plan", []string{}},
		"COV-61": {"ready", []string{}},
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
