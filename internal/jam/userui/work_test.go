package userui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// A unit of work's record (the architecture book's work-units.md):
// GET api/work/{key}, and the rail's work row's state.

func workAs(c *convEnv, p jam.Participant, admin bool, key string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	Handler(c.Deps, nil).ServeHTTP(rec, asPrincipal(httptest.NewRequest("GET", "/app/user/api/work/"+key, nil), p, admin))
	return rec
}

// The rail's work row says the unit's state.
func TestWorkRowState(t *testing.T) {
	c, _, _ := unitsEnv(t)
	if r := railAs(t, c, false, ""); len(r.Work) != 1 || r.Work[0].State != "in-review" {
		t.Errorf("work rows = %+v, want COV-1 in review", r.Work)
	}
}

// unitsEnv is newConvEnv with a units store holding COV-1, logged in
// c.work, whose stream has spider's turn, a body, a report with a PR, and a
// second PR whose CI is failing;
// and COV-2, which has no log yet.
func unitsEnv(t *testing.T) (c *convEnv, cov1, cov2 jam.UnitState) {
	t.Helper()
	c = newConvEnv(t)
	ctx := t.Context()
	units := jam.NewMemUnitStore(nil, nil)
	proj, _ := c.st.GetProject("proj")
	cov1, err := units.CreateRef(ctx, proj.ID, &jam.UnitRef{Connection: "linear", Key: "COV-1", URL: "https://linear.app/acme/issue/COV-1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := units.SetUnitLog(ctx, cov1.ID, c.work.ID); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	title, body := "Fix the flaky login test", "the secret plan"
	if _, err := units.Append(ctx, cov1.ID,
		jam.UnitEvent{Kind: jam.KindIssueObserved, Source: "linear", At: at, Data: jam.IssueObservedData{Updated: at, Title: &title, Body: &body}},
		jam.UnitEvent{Kind: jam.KindWorkerStarted, At: at.Add(time.Minute), Data: jam.WorkerStartedData{Session: ident.ID(c.spider.ActorID), Label: "spider"}},
		jam.UnitEvent{Kind: jam.KindUnitReported, Actor: c.spider.ActorID, At: at.Add(time.Hour), Data: jam.UnitReportedData{State: jam.ReportInReview, PR: "https://github.com/acme/app/pull/9"}},
		jam.UnitEvent{Kind: jam.KindPRObserved, Source: "github", At: at.Add(2 * time.Hour), Data: jam.PRObservedData{URL: "https://github.com/acme/app/pull/10", Number: 10, Title: "Follow-up", State: jam.PROpen}},
		jam.UnitEvent{Kind: jam.KindCIChanged, Source: "github", At: at.Add(3 * time.Hour), Data: jam.CIChangedData{URL: "https://github.com/acme/app/pull/10", SHA: "abc", Result: jam.CIFailing, Failed: []string{"gate"}, Link: "https://github.com/acme/app/pull/10/checks"}},
	); err != nil {
		t.Fatal(err)
	}
	cov1, _ = units.Unit(cov1.ID)
	cov2, err = units.CreateRef(ctx, proj.ID, &jam.UnitRef{Connection: "linear", Key: "COV-2"}, false)
	if err != nil {
		t.Fatal(err)
	}
	c.Deps.Units = units
	return c, cov1, cov2
}

// The units store answers for a unit it holds, by its key or its id.
func TestWorkUnitAPIFromUnits(t *testing.T) {
	c, cov1, _ := unitsEnv(t)
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	started, reported := at.Add(time.Minute), at.Add(time.Hour)
	want := WorkUnit{
		ID: string(cov1.ID), Key: "COV-1", Title: "Fix the flaky login test", Body: "the secret plan", URL: "https://linear.app/acme/issue/COV-1", Log: string(c.work.ID), ShortLog: c.short(t, string(c.work.ID)), Project: "proj",
		State: "in-review", Status: "in-review", Labels: []string{}, Blockers: []WorkRef{}, Children: []WorkRef{},
		Workers: []UnitWorker{{Session: c.spider.ActorID, ShortSession: c.short(t, c.spider.ActorID), Label: "spider", Started: &started, Current: true}},
		PullRequests: []UnitPR{
			{URL: "https://github.com/acme/app/pull/9", Number: 9, State: "open", ReportedAt: reported},
			{URL: "https://github.com/acme/app/pull/10", Number: 10, Title: "Follow-up", State: "open", ReportedAt: at.Add(2 * time.Hour),
				CI: &UnitCI{Result: "failing", SHA: "abc", Failed: []string{"gate"}, Link: "https://github.com/acme/app/pull/10/checks", ChangedAt: at.Add(3 * time.Hour)}},
		},
	}
	want.Seq, want.Pages = cov1.Seq, []WorkPage{}
	for _, key := range []string{"COV-1", string(cov1.ID)} {
		if got := decodeAs[WorkUnit](t, workAs(c, c.p, false, key)); !reflect.DeepEqual(got, want) {
			t.Errorf("work unit %s = %+v\nwant %+v", key, got, want)
		}
	}
	// One who may not read its log may not read it, by key or id.
	carol := jam.Participant{UserID: ident.New(ident.User), Name: "carol", Projects: []string{"proj"}}
	for _, key := range []string{"COV-1", string(cov1.ID), "wrk_" + ident.New(ident.WorkUnit).Body()} {
		if rec := workAs(c, carol, false, key); rec.Code != http.StatusNotFound {
			t.Errorf("carol reads %s: status %d, want 404", key, rec.Code)
		}
	}
}

// A unit with no log yet is its project's members' to read, and no one
// else's.
func TestWorkUnitAPINoLog(t *testing.T) {
	c, _, cov2 := unitsEnv(t)
	got := decodeAs[WorkUnit](t, workAs(c, c.p, false, "COV-2"))
	want := WorkUnit{ID: string(cov2.ID), Key: "COV-2", Project: "proj", Status: "backlog", Labels: []string{}, Blockers: []WorkRef{}, Children: []WorkRef{}, Workers: []UnitWorker{}, PullRequests: []UnitPR{}, Pages: []WorkPage{}, Seq: cov2.Seq}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("unit with no log = %+v\nwant %+v", got, want)
	}
	carol := jam.Participant{UserID: ident.New(ident.User), Name: "carol", Projects: []string{"proj"}}
	if rec := workAs(c, carol, false, "COV-2"); rec.Code != http.StatusNotFound {
		t.Errorf("carol reads COV-2: status %d, want 404", rec.Code)
	}
}

// A unit's page shows its spec: the request on it, or the one its key
// names, with its state and its place in the Books view; a unit with no
// spec has none.
func TestWorkUnitAPISpec(t *testing.T) {
	c, cov1, _ := unitsEnv(t)
	proj, _ := c.st.GetProject("proj")
	st := books.NewMem(anchors.StripMarks)
	switchTree(t, st, string(proj.ID), books.TreeRequest{ID: "COV-1", Title: "Say more", Changelog: "More", State: books.Proposed, Version: 1})
	c.Deps.Books, c.Deps.Trees = st, st
	got := decodeAs[WorkUnit](t, workAs(c, c.p, false, string(cov1.ID)))
	if got.Spec == nil {
		t.Fatal("COV-1 has no spec")
	}
	want := &WorkSpec{ID: "COV-1", Title: "Say more", State: "proposed", Version: got.Spec.Version, URL: "/app/user/p/proj/books?v=COV-1", Changes: []tree.Change{}}
	if !reflect.DeepEqual(got.Spec, want) {
		t.Errorf("spec = %+v, want %+v", got.Spec, want)
	}
	if got := decodeAs[WorkUnit](t, workAs(c, c.p, false, "COV-2")); got.Spec != nil {
		t.Errorf("COV-2's spec = %+v, want none", got.Spec)
	}
}

// api/work reads only the units store: a key no unit has is not found,
// though its work log is there.
func TestWorkUnitAPIReadsOnlyUnits(t *testing.T) {
	c := newConvEnv(t)
	c.Deps.Units = jam.NewMemUnitStore(nil, nil)
	for _, key := range []string{"COV-1", "COV-1/events", "COV-404", "COV-404/events"} {
		if rec := workAs(c, c.p, false, key); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", key, rec.Code)
		}
	}
	c.Deps.Units = nil
	if rec := workAs(c, c.p, false, "COV-1"); rec.Code != http.StatusNotFound {
		t.Errorf("no units store: status %d, want 404", rec.Code)
	}
}

// removedStore is a store whose GetUser says user gone is removed, though
// its memberships stand (a real removal drops them too).
type removedStore struct {
	*jam.MemStore
	gone ident.ID
}

func (s removedStore) GetUser(id ident.ID) (jam.User, bool) {
	u, ok := s.MemStore.GetUser(id)
	if ok && id == s.gone {
		u.Status = jam.StatusRemoved
	}
	return u, ok
}

// A unit with no log is not for a live user who is not a member of its
// project, nor for a member who is not live.
func TestWorkUnitAPINoLogMembership(t *testing.T) {
	c, _, cov2 := unitsEnv(t)
	dave, err := c.st.CreateUser(jam.User{Name: "dave"})
	if err != nil {
		t.Fatal(err)
	}
	if err := jam.AddPerson(c.st, "proj", jam.Human{Name: "eve"}); err != nil {
		t.Fatal(err)
	}
	eveID, _ := c.st.LookupName(ident.User, "eve")
	eve := jam.Participant{UserID: eveID, Name: "eve", Projects: []string{"proj"}}
	// eve, live, reads it: what keeps her out below is her status alone.
	if rec := workAs(c, eve, false, "COV-2"); rec.Code != http.StatusOK {
		t.Fatalf("eve, a live member, reads COV-2: status %d, want 200", rec.Code)
	}
	nonMember := jam.Participant{UserID: dave.ID, Name: "dave", Projects: []string{"proj"}}
	for _, key := range []string{"COV-2", string(cov2.ID)} {
		if rec := workAs(c, nonMember, false, key); rec.Code != http.StatusNotFound {
			t.Errorf("dave, live but not a member, reads %s: status %d, want 404", key, rec.Code)
		}
	}
	c.Deps.Store = removedStore{MemStore: c.st, gone: eveID}
	for _, key := range []string{"COV-2", string(cov2.ID)} {
		if rec := workAs(c, eve, false, key); rec.Code != http.StatusNotFound {
			t.Errorf("eve, a member but removed, reads %s: status %d, want 404", key, rec.Code)
		}
	}
}

// A unit in a project that is not one of the viewer's is not found by its
// id, with a log or without, though the viewer is a member of that project
// and may see its log.
func TestWorkUnitAPIOtherProject(t *testing.T) {
	c, _, _ := unitsEnv(t)
	ctx := t.Context()
	if err := c.st.CreateProject("other"); err != nil {
		t.Fatal(err)
	}
	other, _ := c.st.GetProject("other")
	if err := c.st.AddMember(other.ID, c.p.UserID); err != nil {
		t.Fatal(err)
	}
	units := c.Deps.Units.(*jam.MemUnitStore)
	noLog, err := units.CreateRef(ctx, other.ID, &jam.UnitRef{Connection: "linear", Key: "OTH-1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	logged, err := units.CreateRef(ctx, other.ID, &jam.UnitRef{Connection: "linear", Key: "OTH-2"}, false)
	if err != nil {
		t.Fatal(err)
	}
	log, err := c.st.CreateChannel(jam.Channel{ID: ident.New(ident.Channel), ProjectID: other.ID, Kind: jam.SourceWork, Key: "linear/OTH-2", Label: "OTH-2"})
	if err != nil {
		t.Fatal(err)
	}
	if err := units.SetUnitLog(ctx, logged.ID, log.ID); err != nil {
		t.Fatal(err)
	}
	// With other among her projects, alice reads both: what keeps her out
	// below is the project alone.
	both := c.p
	both.Projects = []string{"proj", "other"}
	for _, st := range []jam.UnitState{noLog, logged} {
		if rec := workAs(c, both, false, string(st.ID)); rec.Code != http.StatusOK {
			t.Fatalf("alice in proj and other reads %s: status %d, want 200", st.ID, rec.Code)
		}
	}
	for _, tc := range []struct {
		name string
		st   jam.UnitState
	}{{"no log", noLog}, {"with a log", logged}} {
		for _, key := range []string{string(tc.st.ID), string(tc.st.ID) + "/events"} {
			if rec := workAs(c, c.p, false, key); rec.Code != http.StatusNotFound {
				t.Errorf("unit in other, %s: alice in proj reads %s: status %d, want 404", tc.name, key, rec.Code)
			}
		}
	}
}

// A native unit, one with no ref, is keyed by its id and has no URL, even
// one observed.
func TestWorkUnitAPINative(t *testing.T) {
	c, _, _ := unitsEnv(t)
	ctx := t.Context()
	proj, _ := c.st.GetProject("proj")
	units := c.Deps.Units.(*jam.MemUnitStore)
	native, err := units.CreateRef(ctx, proj.ID, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	title, url := "Tidy the docs", "https://example.com/native"
	if _, err := units.Append(ctx, native.ID, jam.UnitEvent{Kind: jam.KindIssueObserved, Source: "jam", At: at,
		Data: jam.IssueObservedData{Updated: at, Title: &title, URL: &url}}); err != nil {
		t.Fatal(err)
	}
	if st, _ := units.Unit(native.ID); st.URL != url {
		t.Fatalf("native unit's URL in the store = %q, want %q", st.URL, url)
	}
	want := WorkUnit{ID: string(native.ID), Key: string(native.ID), Title: title, Project: "proj", Status: "backlog", Labels: []string{}, Blockers: []WorkRef{}, Children: []WorkRef{}, Workers: []UnitWorker{}, PullRequests: []UnitPR{}, Pages: []WorkPage{}, Seq: 2}
	if got := decodeAs[WorkUnit](t, workAs(c, c.p, false, string(native.ID))); !reflect.DeepEqual(got, want) {
		t.Errorf("native unit = %+v\nwant %+v", got, want)
	}
}

// A unit's events come at most limit at a time: 100 when limit is not
// given or not positive, and never more than 500.
func TestWorkUnitEventsLimit(t *testing.T) {
	c, cov1, _ := unitsEnv(t)
	units := c.Deps.Units.(*jam.MemUnitStore)
	at := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	evs := make([]jam.UnitEvent, 600)
	for i := range evs {
		title := fmt.Sprintf("title %d", i)
		evs[i] = jam.UnitEvent{Kind: jam.KindIssueObserved, Source: "linear", At: at.Add(time.Duration(i) * time.Second),
			Data: jam.IssueObservedData{Updated: at.Add(time.Duration(i) * time.Second), Title: &title}}
	}
	if _, err := units.Append(t.Context(), cov1.ID, evs...); err != nil {
		t.Fatal(err)
	}
	total := len(units.Events(cov1.ID, 0, 0))
	if total <= 500 {
		t.Fatalf("COV-1 has %d events, want more than 500", total)
	}
	for _, tc := range []struct {
		query string
		want  int
	}{
		{"", 100},
		{"?limit=0", 100},
		{"?limit=-3", 100},
		{"?limit=7", 7},
		{"?limit=500", 500},
		{"?limit=501", 500},
		{"?limit=100000", 500},
		{"?after=10", 100},
		{"?after=10&limit=100000", 500},
		{fmt.Sprintf("?after=%d&limit=100000", total-3), 3},
	} {
		got := decodeAs[WorkEvents](t, workAs(c, c.p, false, "COV-1/events"+tc.query))
		if len(got.Events) != tc.want {
			t.Errorf("events%s: %d events, want %d", tc.query, len(got.Events), tc.want)
		}
	}
}

// noListUnits is a units store whose lookup by List fails the test.
type noListUnits struct {
	jam.UnitStore
	t *testing.T
}

// List lists a unit's children (f.Parent set), the answer's; any other
// list fails the test.
func (s noListUnits) List(f jam.UnitFilter) []jam.UnitState {
	if f.Parent != "" {
		return s.UnitStore.List(f)
	}
	s.t.Error("units store listed: want the project's tracker tried first")
	return nil
}

// A unit on its project's tracker connection is read by key from that
// connection, without listing the project's units.
func TestWorkUnitAPIByProjectTracker(t *testing.T) {
	c, _, _ := unitsEnv(t)
	conn, err := c.st.CreateConnection(jam.Connection{Kind: "linear", Name: "linear-acme"})
	if err != nil {
		t.Fatal(err)
	}
	proj, _ := c.st.GetProject("proj")
	if got, ok := jam.ProjectTracker(c.st, proj.ID); !ok || got.ID != conn.ID {
		t.Fatalf("project tracker = %+v, %v; want %s", got, ok, conn.ID)
	}
	cov9, err := c.Deps.Units.CreateRef(t.Context(), proj.ID, &jam.UnitRef{Connection: string(conn.ID), Key: "COV-9"}, false)
	if err != nil {
		t.Fatal(err)
	}
	c.Deps.Units = noListUnits{c.Deps.Units, t}
	want := WorkUnit{ID: string(cov9.ID), Key: "COV-9", Project: "proj", Status: "backlog", Labels: []string{}, Blockers: []WorkRef{}, Children: []WorkRef{}, Workers: []UnitWorker{}, PullRequests: []UnitPR{}, Pages: []WorkPage{}, Seq: cov9.Seq}
	if got := decodeAs[WorkUnit](t, workAs(c, c.p, false, "COV-9")); !reflect.DeepEqual(got, want) {
		t.Errorf("COV-9 = %+v\nwant %+v", got, want)
	}
	if rec := workAs(c, c.p, false, "COV-9/events"); rec.Code != http.StatusOK {
		t.Errorf("COV-9 events: status %d, want 200", rec.Code)
	}
}

// A unit's spec on the block model is read from the tree store, its title
// from the request's title.
func TestWorkUnitAPITreeSpec(t *testing.T) {
	c, cov1, _ := unitsEnv(t)
	proj, _ := c.st.GetProject("proj")
	st := books.NewMem(anchors.StripMarks)
	switchTree(t, st, string(proj.ID), books.TreeRequest{ID: "COV-1", Unit: string(cov1.ID), Title: "Say more", Changelog: "More", State: books.Draft, Version: 1})
	c.Deps.Books, c.Deps.Trees = st, st
	got := decodeAs[WorkUnit](t, workAs(c, c.p, false, string(cov1.ID)))
	want := &WorkSpec{ID: "COV-1", Title: "Say more", State: "draft", Version: 1, URL: "/app/user/p/proj/books?v=COV-1", Changes: []tree.Change{}}
	if !reflect.DeepEqual(got.Spec, want) {
		t.Errorf("spec = %+v, want %+v", got.Spec, want)
	}
}

// A unit's spec on the block model lists its change lines, the same ones the
// Books view shows.
func TestWorkUnitAPITreeSpecChanges(t *testing.T) {
	c, cov1, _ := unitsEnv(t)
	proj, _ := c.st.GetProject("proj")
	st := books.NewMem(anchors.StripMarks)
	switchTree(t, st, string(proj.ID))
	pages, err := st.TreePages(t.Context(), string(proj.ID), "help")
	if err != nil || len(pages) != 1 {
		t.Fatalf("pages = %v, %v", pages, err)
	}
	was := pages[0]
	var goal tree.Page
	raw, _ := json.Marshal(was)
	if err := json.Unmarshal(raw, &goal); err != nil {
		t.Fatal(err)
	}
	goal.Doc.Content[len(goal.Doc.Content)-1].Content[0].Text = "Hello."
	edits := tree.Diff(tree.Pages{was.ID: &was}, tree.Pages{goal.ID: &goal})
	if _, err := st.CreateTreeRequest(t.Context(), string(proj.ID), books.TreeRequest{ID: "COV-1", Unit: string(cov1.ID), Title: "Say more",
		Changelog: "More", Edits: edits, State: books.Draft, Base: 1}); err != nil {
		t.Fatal(err)
	}
	c.Deps.Books, c.Deps.Trees = st, st
	got := decodeAs[WorkUnit](t, workAs(c, c.p, false, string(cov1.ID)))
	if got.Spec == nil || len(got.Spec.Changes) != 1 || got.Spec.Changes[0].Kind != tree.ChangeKindChanged {
		t.Fatalf("spec = %+v, want one change line", got.Spec)
	}
}
