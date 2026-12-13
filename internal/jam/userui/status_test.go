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

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/appui"
	"github.com/aethons-tools/cove/internal/metafore/site"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/aethons-tools/cove/internal/tracker"
)

// The status view's API (metafore/books/architecture/usage/jam/status-view.md):
// GET api/projects/{project}/status over a fake board and a fake team site.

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
	site    site.Site
	ownTeam string
	err     error
	asked   string
}

func (f *fakeStatus) Board(_ context.Context, projectID string) (tracker.BoardLister, site.Site, string, error) {
	f.asked = projectID
	return f.board, f.site, f.ownTeam, f.err
}

const (
	statusMapJSON = `{"title":"Jam","districts":[
 {"id":"intercom","name":"Intercom & sessions","at":[0,0],"size":[4,3],"height":1.2,"outside":false,"teams":[],"pages":["arch/usage/jam/session-*"]},
 {"id":"books","name":"Books","at":[5,0],"size":[3,3],"height":1,"outside":false,"teams":[],"pages":["arch/book-build"]},
 {"id":"process","name":"Process","at":[0,5],"size":[2,2],"height":1,"outside":true,"teams":["AET"],"pages":[]}],
 "links":[["intercom","books"]]}`
	statusRequestsJSON = `{"requests":{"COV-3":{"ready":false,"conflicts":["COV-9"],"stale":[],"blockedBy":[],"unanchored":[],"notAfter":[],"errors":0},
 "COV-2":{"ready":true,"conflicts":[],"stale":[],"blockedBy":[],"unanchored":[],"notAfter":[],"errors":0}}}`
	statusCatalogJSON = `{"books":[],"pages":[
 {"book":"architecture","version":"next","path":"book-build.md","label":"arch/book-build","title":"The book build","url":"/architecture/next/book-build.html"}]}`
)

// statusSite is a team site that serves the three files to the Access
// token's headers; files overrides them (a missing path is a 404).
func statusSite(t *testing.T, files map[string]string) site.Site {
	t.Helper()
	if files == nil {
		files = map[string]string{"/map.json": statusMapJSON, "/requests.json": statusRequestsJSON, "/catalog.json": statusCatalogJSON}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("CF-Access-Client-Secret") != "s3cret" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		body, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	h := http.Header{}
	h.Set("CF-Access-Client-Id", "id.access")
	h.Set("CF-Access-Client-Secret", "s3cret")
	return site.Site{URL: srv.URL, Connection: "team-access", Header: h}
}

// statusIssues is a board: one ticket per status, a canceled one, and one
// done before the window.
func statusIssues(now time.Time) []tracker.BoardIssue {
	return []tracker.BoardIssue{
		{Identifier: "COV-1", Title: "Shipped", Role: tracker.RoleDone, DoneAt: now.Add(-time.Hour), Team: "COV",
			Labels: []string{"page:arch/usage/jam/session-card"}},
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

// docsSiteStore gives every project a docs-site (set only by config apply).
type docsSiteStore struct{ jam.Store }

func (s docsSiteStore) GetProject(name string) (jam.Project, bool) {
	p, ok := s.Store.GetProject(name)
	p.DocsSite = "https://books.example"
	return p, ok
}

func statusEnv(t *testing.T, src StatusSource) (*env, jam.Participant, *bytes.Buffer, http.Handler) {
	t.Helper()
	e, p := fixture()
	e.Deps.Store = docsSiteStore{e.st}
	e.Deps.Status = src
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
	src.site = statusSite(t, nil)
	e, p, _, h := statusEnv(t, src)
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
	if v.Project != "proj" || v.DocsSite != "https://books.example" || v.MapMissing || v.Map == nil || len(v.Map.Districts) != 3 || v.Fetched.IsZero() {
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
	wantPages := []StatusPage{
		{Label: "arch/book-build", Title: "The book build", URL: src.site.URL + "/architecture/next/book-build.html"},
		{Label: "arch/nowhere", Title: "arch/nowhere"}, // not in the catalog: no URL
	}
	if got := byID["COV-2"].Pages; !reflect.DeepEqual(got, wantPages) {
		t.Errorf("COV-2 pages = %+v\nwant %+v", got, wantPages)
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
	e, p, _, h := statusEnv(t, src)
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

// A project with no map (the site answers 404, or it has no team site)
// still shows every ticket, all on the Unplaced lot (Review Focus 1).
func TestStatusAPINoMap(t *testing.T) {
	for name, s := range map[string]func(*testing.T) site.Site{
		"404":     func(t *testing.T) site.Site { return statusSite(t, map[string]string{}) },
		"no site": func(*testing.T) site.Site { return site.Site{} },
	} {
		t.Run(name, func(t *testing.T) {
			src := &fakeStatus{board: &fakeBoard{issues: statusIssues(time.Now())}, site: s(t), ownTeam: "COV"}
			_, p, _, h := statusEnv(t, src)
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
			}
		})
	}
}

// A failing source answers 502 naming it, never an empty map; no log line
// carries the Access token (Review Focus 3).
func TestStatusAPIFailures(t *testing.T) {
	refused := func(t *testing.T) site.Site {
		s := statusSite(t, nil)
		s.Header = s.Header.Clone()
		s.Header.Set("CF-Access-Client-Secret", "wrong-s3cret")
		return s
	}
	broken := func(t *testing.T) site.Site {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusInternalServerError) }))
		t.Cleanup(srv.Close)
		s := statusSite(t, nil)
		s.URL = srv.URL
		return s
	}
	for _, tc := range []struct {
		name  string
		src   func(*testing.T) *fakeStatus
		error string
	}{
		{"tracker", func(t *testing.T) *fakeStatus {
			return &fakeStatus{board: &fakeBoard{err: errors.New("linear: HTTP 500")}, site: statusSite(t, nil)}
		}, "tracker: linear: HTTP 500"},
		{"site", func(t *testing.T) *fakeStatus {
			return &fakeStatus{board: &fakeBoard{}, site: broken(t)}
		}, "team site: map.json: HTTP 500"},
		{"refused", func(t *testing.T) *fakeStatus {
			return &fakeStatus{board: &fakeBoard{}, site: refused(t)}
		}, "team site: Cloudflare Access refused connection team-access's token"},
		{"credential", func(t *testing.T) *fakeStatus {
			return &fakeStatus{err: &site.ConnectionError{Connection: "team-access", Err: errors.New("credential team-token isn't demanded")}}
		}, "team site: connection team-access: credential team-token isn't demanded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, p, logs, h := statusEnv(t, tc.src(t))
			rec := getStatus(h, p, "proj")
			if rec.Code != http.StatusBadGateway {
				t.Fatalf("status %d, want 502: %s", rec.Code, rec.Body)
			}
			var got APIError
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Error != tc.error {
				t.Errorf("error = %q, want %q", got.Error, tc.error)
			}
			if logs.Len() == 0 {
				t.Error("the failure isn't logged")
			}
			for _, secret := range []string{"s3cret", "id.access"} {
				if strings.Contains(logs.String(), secret) {
					t.Errorf("a log line carries the Access header %q: %s", secret, logs)
				}
			}
		})
	}
}

// boardEnv is statusEnv over sessionEnv's sessions, with previews on: the
// personal session (alice's, raised first) and the standing one (role dev,
// which grants members preview).
func boardEnv(t *testing.T) (*env, jam.Participant, jam.Instance, jam.Instance, http.Handler) {
	t.Helper()
	e, p, personal, standing, _ := sessionEnv(t)
	e.Deps.Store = docsSiteStore{e.st}
	e.Deps.Status = &fakeStatus{board: &fakeBoard{}, site: statusSite(t, nil)}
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
