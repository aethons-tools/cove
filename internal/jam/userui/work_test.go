package userui

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// A unit of work's record (metafore/books/architecture/usage/jam/work-units.md):
// GET api/work/{key}, and the rail's work row's state.

func workAs(c *convEnv, p jam.Participant, admin bool, key string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	Handler(c.Deps, nil).ServeHTTP(rec, asPrincipal(httptest.NewRequest("GET", "/app/user/api/work/"+key, nil), p, admin))
	return rec
}

// redispatched gives COV-1 a past worker that ended, spider as its current
// worker, and a reported PR.
func redispatched(t *testing.T, c *convEnv) (t0, t1, t2 time.Time) {
	t.Helper()
	t0 = time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)
	t1, t2 = t0.Add(time.Hour), t0.Add(2*time.Hour)
	issue := jam.UnitIssue{Title: "Fix the flaky login test", URL: "https://linear.app/acme/issue/COV-1"}
	if err := c.st.StartUnitWorker(c.work.ID, jam.UnitWorker{Session: "ses_01j9q3oldoldoldoldoldoldold", Label: "ses_01j9q3oldoldoldoldoldoldold", Started: t0}, issue); err != nil {
		t.Fatal(err)
	}
	if err := c.st.StartUnitWorker(c.work.ID, jam.UnitWorker{Session: ident.ID(c.spider.ActorID), Label: "spider", Started: t1}, jam.UnitIssue{}); err != nil {
		t.Fatal(err)
	}
	if err := c.st.ReportUnit(c.work.ID, jam.ReportInReview, "https://github.com/acme/app/pull/9", t2); err != nil {
		t.Fatal(err)
	}
	return t0, t1, t2
}

func TestWorkUnitAPI(t *testing.T) {
	c := newConvEnv(t)
	t0, t1, t2 := redispatched(t, c)
	want := WorkUnit{
		Key: "COV-1", Title: "Fix the flaky login test", URL: "https://linear.app/acme/issue/COV-1", Log: string(c.work.ID), State: "in-review",
		Workers: []UnitWorker{
			{Session: "ses_01j9q3oldoldoldoldoldoldold", Label: "ses_01j9q3oldoldoldoldoldoldold", Started: &t0, Stopped: &t1},
			{Session: c.spider.ActorID, Label: "spider", Started: &t1, Current: true},
		},
		PullRequests: []UnitPR{{URL: "https://github.com/acme/app/pull/9", Number: 9, State: "open", ReportedAt: t2}},
	}
	// A project member may read the log, so the unit; spider is a standing
	// session, so only an operator may open its view.
	if got := decodeAs[WorkUnit](t, workAs(c, c.p, false, "COV-1")); !reflect.DeepEqual(got, want) {
		t.Errorf("work unit = %+v\nwant %+v", got, want)
	}
	want.Workers[1].View = "/app/user/s/" + c.spider.ActorID
	if got := decodeAs[WorkUnit](t, workAs(c, c.p, true, "COV-1")); !reflect.DeepEqual(got, want) {
		t.Errorf("work unit as an operator = %+v\nwant %+v", got, want)
	}
	// The rail's work row says the unit's state.
	if r := railAs(t, c, false, ""); len(r.Work) != 1 || r.Work[0].State != "in-review" {
		t.Errorf("work rows = %+v, want COV-1 in review", r.Work)
	}
}

// Someone who may not read the log may not read the unit: the same 404 as a
// key with no unit.
func TestWorkUnitAPIRefusals(t *testing.T) {
	c := newConvEnv(t)
	redispatched(t, c)
	carol := jam.Participant{UserID: ident.New(ident.User), Name: "carol", Projects: []string{"proj"}}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"outsider": workAs(c, carol, false, "COV-1"),
		"no unit":  workAs(c, c.p, false, "COV-404"),
	} {
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", name, rec.Code)
		}
	}
	// A log with no record yet is a unit with no workers, state or PRs.
	c2 := newConvEnv(t)
	got := decodeAs[WorkUnit](t, workAs(c2, c2.p, false, "COV-1"))
	if got.Key != "COV-1" || got.State != "" || got.Workers == nil || len(got.Workers) != 0 || got.PullRequests == nil {
		t.Errorf("unrecorded unit = %#v", got)
	}
}

// loggedUnits is a units store whose units have the work logs logs gives
// (the in-memory store keeps none; jam serve's does).
type loggedUnits struct {
	*jam.MemUnitStore
	logs map[ident.ID]ident.ID
}

func (u loggedUnits) withLog(st jam.UnitState, ok bool) (jam.UnitState, bool) {
	st.Log = u.logs[st.ID]
	return st, ok
}

func (u loggedUnits) Unit(id ident.ID) (jam.UnitState, bool) {
	return u.withLog(u.MemUnitStore.Unit(id))
}
func (u loggedUnits) UnitByRef(connection, key string) (jam.UnitState, bool) {
	return u.withLog(u.MemUnitStore.UnitByRef(connection, key))
}

// unitsEnv is newConvEnv with a units store holding COV-1, logged in
// c.work, whose stream has spider's turn, a body, and a report with a PR;
// and COV-2, which has no log yet.
func unitsEnv(t *testing.T) (c *convEnv, cov1, cov2 jam.UnitState) {
	t.Helper()
	c = newConvEnv(t)
	ctx := t.Context()
	units := loggedUnits{MemUnitStore: jam.NewMemUnitStore(nil, nil), logs: map[ident.ID]ident.ID{}}
	proj, _ := c.st.GetProject("proj")
	cov1, err := units.Create(ctx, proj.ID, &jam.UnitRef{Connection: "linear", Key: "COV-1", URL: "https://linear.app/acme/issue/COV-1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	units.logs[cov1.ID] = c.work.ID
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	title, body := "Fix the flaky login test", "the secret plan"
	if _, err := units.Append(ctx, cov1.ID,
		jam.UnitEvent{Kind: jam.KindIssueObserved, Source: "linear", At: at, Data: jam.IssueObservedData{Updated: at, Title: &title, Body: &body}},
		jam.UnitEvent{Kind: jam.KindWorkerStarted, At: at.Add(time.Minute), Data: jam.WorkerStartedData{Session: ident.ID(c.spider.ActorID), Label: "spider"}},
		jam.UnitEvent{Kind: jam.KindUnitReported, Actor: c.spider.ActorID, At: at.Add(time.Hour), Data: jam.UnitReportedData{State: jam.ReportInReview, PR: "https://github.com/acme/app/pull/9"}},
	); err != nil {
		t.Fatal(err)
	}
	cov1, _ = units.Unit(cov1.ID)
	cov2, err = units.Create(ctx, proj.ID, &jam.UnitRef{Connection: "linear", Key: "COV-2"}, false)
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
		ID: string(cov1.ID), Key: "COV-1", Title: "Fix the flaky login test", URL: "https://linear.app/acme/issue/COV-1", Log: string(c.work.ID),
		State: "in-review", Status: "in-review",
		Workers:      []UnitWorker{{Session: c.spider.ActorID, Label: "spider", Started: &started, Current: true}},
		PullRequests: []UnitPR{{URL: "https://github.com/acme/app/pull/9", Number: 9, State: "open", ReportedAt: reported}},
	}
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
	want := WorkUnit{ID: string(cov2.ID), Key: "COV-2", Status: "backlog", Workers: []UnitWorker{}, PullRequests: []UnitPR{}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("unit with no log = %+v\nwant %+v", got, want)
	}
	carol := jam.Participant{UserID: ident.New(ident.User), Name: "carol", Projects: []string{"proj"}}
	if rec := workAs(c, carol, false, "COV-2"); rec.Code != http.StatusNotFound {
		t.Errorf("carol reads COV-2: status %d, want 404", rec.Code)
	}
}

// A key the units store doesn't hold falls back to today's record; one
// neither holds is not found.
func TestWorkUnitAPIFallback(t *testing.T) {
	c := newConvEnv(t)
	redispatched(t, c)
	c.Deps.Units = jam.NewMemUnitStore(nil, nil)
	got := decodeAs[WorkUnit](t, workAs(c, c.p, false, "COV-1"))
	if got.ID != "" || got.Status != "" || got.Title != "Fix the flaky login test" || got.State != "in-review" || len(got.Workers) != 2 {
		t.Errorf("fallback = %+v", got)
	}
	if ev := decodeAs[WorkEvents](t, workAs(c, c.p, false, "COV-1/events")); ev.Events == nil || len(ev.Events) != 0 {
		t.Errorf("fallback events = %#v, want none", ev)
	}
	for _, key := range []string{"COV-404", "COV-404/events"} {
		if rec := workAs(c, c.p, false, key); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", key, rec.Code)
		}
	}
}

// GET api/work/{key}/events pages the unit's events, an issue.observed's
// body left out, as the unit is read.
func TestWorkUnitEvents(t *testing.T) {
	c, cov1, _ := unitsEnv(t)
	page := decodeAs[WorkEvents](t, workAs(c, c.p, false, "COV-1/events?after=1&limit=2"))
	if len(page.Events) != 2 || page.Events[0].Seq != 2 || page.Events[1].Seq != 3 {
		t.Fatalf("events after 1, 2 of them = %+v", page.Events)
	}
	obs := page.Events[0]
	if obs.Kind != "issue.observed" || obs.Source != "linear" || obs.Data["title"] != "Fix the flaky login test" {
		t.Errorf("observed = %+v", obs)
	}
	if _, ok := obs.Data["body"]; ok {
		t.Errorf("observed data has its body: %v", obs.Data)
	}
	if w := page.Events[1]; w.Kind != "worker.started" || w.Source != "jam" || w.Data["label"] != "spider" {
		t.Errorf("worker.started = %+v", w)
	}
	all := decodeAs[WorkEvents](t, workAs(c, c.p, false, string(cov1.ID)+"/events"))
	if len(all.Events) != 4 || all.Events[0].Kind != "unit.created" || all.Events[3].Actor != c.spider.ActorID {
		t.Errorf("all events = %+v", all.Events)
	}
	carol := jam.Participant{UserID: ident.New(ident.User), Name: "carol", Projects: []string{"proj"}}
	if rec := workAs(c, carol, false, "COV-1/events"); rec.Code != http.StatusNotFound {
		t.Errorf("carol reads COV-1's events: status %d, want 404", rec.Code)
	}
	if rec := workAs(c, c.p, false, "COV-1/events?after=x"); rec.Code != http.StatusBadRequest {
		t.Errorf("after=x: status %d, want 400", rec.Code)
	}
}
