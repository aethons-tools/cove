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

// The rail's work row says the unit's state.
func TestWorkRowState(t *testing.T) {
	c := newConvEnv(t)
	redispatched(t, c)
	if r := railAs(t, c, false, ""); len(r.Work) != 1 || r.Work[0].State != "in-review" {
		t.Errorf("work rows = %+v, want COV-1 in review", r.Work)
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

// api/work reads only the units store: a unit only today's record holds,
// and a key no unit has, are not found.
func TestWorkUnitAPIReadsOnlyUnits(t *testing.T) {
	c := newConvEnv(t)
	redispatched(t, c)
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
