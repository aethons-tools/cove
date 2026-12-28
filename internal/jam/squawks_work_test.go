package jam

import (
	"net/http"
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
)

// The unit tools' routes (work-units.md, "Writes"): /squawks/work reaches
// the SessionWork set, for the session in its project, ahead of the suffix
// routes; with none set it answers 503.

type workCall struct {
	method, rest, project, session string
}

type fakeSessionWork struct{ calls []workCall }

func (f *fakeSessionWork) ServeWork(w http.ResponseWriter, r *http.Request, inst Instance, p Project, rest string) {
	f.calls = append(f.calls, workCall{r.Method, rest, p.Name, inst.ActorID})
	w.WriteHeader(http.StatusTeapot)
}

func TestSquawksWorkRoutes(t *testing.T) {
	f := newSqFixture(t)
	if rec := f.do(http.MethodGet, "/squawks/work", f.ticket, ""); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("with no SessionWork: %d, want 503", rec.Code)
	}
	wk := &fakeSessionWork{}
	f.h.SetWork(wk)
	for _, c := range []struct{ method, path, rest string }{
		{http.MethodGet, "/squawks/work", ""},
		{http.MethodPost, "/squawks/work", ""},
		{http.MethodGet, "/squawks/work/PRJ-1", "/PRJ-1"},
		{http.MethodPost, "/squawks/work/commit", "/commit"},
		{http.MethodPost, "/squawks/work/PRJ-1/status", "/PRJ-1/status"},
	} {
		wk.calls = nil
		rec := f.do(c.method, c.path, f.ticket, "{}")
		want := []workCall{{c.method, c.rest, f.ticket.Project, f.ticket.ActorID}}
		if rec.Code != http.StatusTeapot || len(wk.calls) != 1 || wk.calls[0] != want[0] {
			t.Errorf("%s %s: %d %+v, want SessionWork's %+v", c.method, c.path, rec.Code, wk.calls, want)
		}
	}
	// /squawks/workers is no unit route.
	wk.calls = nil
	f.do(http.MethodGet, "/squawks/workers", f.ticket, "")
	if len(wk.calls) != 0 {
		t.Errorf("/squawks/workers reached SessionWork: %+v", wk.calls)
	}
	if CoveHandlerFor("/squawks/work") != CoveSquawks || CoveHandlerFor("/squawks/work/PRJ-1/status") != CoveSquawks {
		t.Error("the cove listener doesn't route /squawks/work to the squawks handler")
	}
}

// An owner is a member of the unit's project, or one of its standing
// sessions, by name.
func TestProjectUnitOwners(t *testing.T) {
	st := NewMemStore()
	for _, name := range []string{"app", "ops"} {
		if err := st.CreateProject(name); err != nil {
			t.Fatal(err)
		}
	}
	if err := AddPerson(st, "app", Human{Name: "ann"}); err != nil {
		t.Fatal(err)
	}
	if err := AddPerson(st, "ops", Human{Name: "oz"}); err != nil {
		t.Fatal(err)
	}
	app, _ := st.GetProject("app")
	ops, _ := st.GetProject("ops")
	if err := st.PutStandingSession(app.ID, "dev", "j.dev", string(ident.New(ident.Session))); err != nil {
		t.Fatal(err)
	}
	owner := ProjectUnitOwners(st)
	for _, c := range []struct {
		project ident.ID
		owner   string
		want    bool
	}{
		{app.ID, "user:ann", true},
		{app.ID, "session:j.dev", true},
		{app.ID, "user:oz", false},
		{ops.ID, "user:ann", false},
		{ops.ID, "session:j.dev", false},
		{app.ID, "user:nobody", false},
		{app.ID, "ann", false},
		{app.ID, "role:dev", false},
	} {
		if got := owner(c.project, c.owner); got != c.want {
			t.Errorf("owner(%s, %q) = %v, want %v", c.project, c.owner, got, c.want)
		}
	}
}
