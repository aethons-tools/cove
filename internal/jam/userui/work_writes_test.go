package userui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// Members' and sessions' writes to units of work (the architecture book's
// work-units.md, "Writes"): item_create, item_edit, item_move, item_read and
// item_list.

// writesEnv is newConvEnv with a units store keying project proj's units
// PRJ-<n>, its standing session spider, and project other (OTH), whose unit
// OTH-1 alice can't reach.
type writesEnv struct {
	*convEnv
	units *jam.MemUnitStore
	proj  jam.Project
	oth1  jam.UnitState
}

func newWritesEnv(t *testing.T) *writesEnv {
	t.Helper()
	c := newConvEnv(t)
	for _, name := range []string{"other"} {
		if err := c.st.CreateProject(name); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.st.SetProjectWork("proj", jam.ProjectWork{KeyPrefix: "PRJ"}); err != nil {
		t.Fatal(err)
	}
	if err := c.st.SetProjectWork("other", jam.ProjectWork{KeyPrefix: "OTH"}); err != nil {
		t.Fatal(err)
	}
	proj, _ := c.st.GetProject("proj")
	if err := c.st.PutStandingSession(proj.ID, "dev", "spider", c.spider.ActorID); err != nil {
		t.Fatal(err)
	}
	units := jam.NewMemUnitStore(nil, nil)
	units.KeyPrefixes(jam.ProjectKeyPrefixes(c.st))
	units.CheckOwners(jam.ProjectUnitOwners(c.st))
	c.Intercom.SetUnits(units)
	c.Deps.Units = units
	other, _ := c.st.GetProject("other")
	oth1, err := units.Create(context.Background(), other.ID, jam.UnitFields{Title: "theirs"}, "user:zed")
	if err != nil {
		t.Fatal(err)
	}
	return &writesEnv{convEnv: c, units: units, proj: proj, oth1: oth1}
}

// projects scope a key lookup to proj and other.
func (e *writesEnv) projects() []ident.ID { return []ident.ID{e.proj.ID, e.oth1.Project} }

// do serves method path with body (JSON; "" for none) as p.
func (e *writesEnv) do(p jam.Participant, method, path, body string) *httptest.ResponseRecorder {
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	Handler(e.Deps, nil).ServeHTTP(rec, asPrincipal(r, p, false))
	return rec
}

// create is alice's item_create of body in proj, which must succeed.
func (e *writesEnv) create(t *testing.T, body string) WorkUnit {
	t.Helper()
	return decodeAs[WorkUnit](t, e.do(e.p, "POST", "/app/user/api/projects/proj/work", body))
}

// events are unit key's events.
func (e *writesEnv) events(t *testing.T, key string) []jam.UnitEvent {
	t.Helper()
	u, ok := e.units.UnitByKey(e.projects(), key)
	if !ok {
		t.Fatalf("no unit %s", key)
	}
	return e.units.Events(u.ID, 0, 0)
}

// carol is a member of no project of alice's.
var carol = jam.Participant{UserID: ident.New(ident.User), Name: "carol", Projects: []string{"other"}}

// wantStatus checks rec answers status with an error whose code or message
// says says.
func wantStatus(t *testing.T, what string, rec *httptest.ResponseRecorder, status int, says string) {
	t.Helper()
	var e APIError
	_ = json.Unmarshal(rec.Body.Bytes(), &e)
	if rec.Code != status || e.Code != says && !strings.Contains(e.Error, says) {
		t.Errorf("%s: %d %s, want %d saying %q", what, rec.Code, rec.Body, status, says)
	}
}

// item_create keys a unit with the project's next key, with the fields
// given, units named by key, and the creator as its unit.created's actor;
// GET api/work/{key} reads it.
func TestWorkCreate(t *testing.T) {
	e := newWritesEnv(t)
	first := e.create(t, `{"title":"First"}`)
	if first.Key != "PRJ-1" || first.Title != "First" || first.Status != "backlog" || first.Seq != 1 {
		t.Errorf("first = %+v, want PRJ-1 First in backlog at seq 1", first)
	}
	// A blocker may be a unit of another project the caller is a member of.
	both := e.p
	both.Projects = []string{"proj", "other"}
	second := decodeAs[WorkUnit](t, e.do(both, "POST", "/app/user/api/projects/proj/work", `{"title":"Second","body":"more","parent":"PRJ-1","blockers":["PRJ-1","OTH-1"],"priority":2,
		"labels":["idea"],"owner":"session:spider","lane":"autonomous","status":"todo"}`))
	if second.Key != "PRJ-2" || second.Status != "todo" {
		t.Errorf("second = %+v, want PRJ-2 in todo", second)
	}
	u, _ := e.units.UnitByKey(e.projects(), "PRJ-2")
	p1, _ := e.units.UnitByKey(e.projects(), "PRJ-1")
	if u.Body != "more" || u.Parent != p1.ID || !reflect.DeepEqual(u.Blockers, []ident.ID{p1.ID, e.oth1.ID}) || u.Priority != 2 ||
		!reflect.DeepEqual(u.Labels, []string{"idea"}) || u.Owner != "session:spider" || u.Lane != jam.LaneAutonomous {
		t.Errorf("PRJ-2 = %+v", u)
	}
	if evs := e.events(t, "PRJ-2"); len(evs) != 1 || evs[0].Kind != jam.KindUnitCreated || evs[0].Actor != "user:alice" {
		t.Errorf("PRJ-2's events = %+v, want its unit.created by user:alice", evs)
	}
	if got := decodeAs[WorkUnit](t, e.do(e.p, "GET", "/app/user/api/work/PRJ-2", "")); got.ID != string(u.ID) || got.Key != "PRJ-2" {
		t.Errorf("GET PRJ-2 = %+v", got)
	}
}

// A creation the state doesn't allow appends nothing and answers 422 with
// the rule; one in a project with no key-prefix says why.
func TestWorkCreateRefused(t *testing.T) {
	e := newWritesEnv(t)
	for _, c := range []struct{ body, says string }{
		{`{"title":""}`, "no title"},
		{`{"title":"x","priority":7}`, "priority 7"},
		{`{"title":"x","lane":"fast"}`, `lane "fast"`},
		{`{"title":"x","status":"ready"}`, `status "ready"`},
		{`{"title":"x","owner":"user:carol"}`, `owner "user:carol"`},
		{`{"title":"x","parent":"PRJ-9"}`, `parent "PRJ-9": no such unit`},
		{`{"title":"x","blockers":["NOPE-1"]}`, `blocker "NOPE-1": no such unit`},
		// A unit of a project alice isn't in is none she may name.
		{`{"title":"x","blockers":["OTH-1"]}`, `blocker "OTH-1": no such unit`},
		{`{"title":"x","parent":"OTH-1"}`, `parent "OTH-1": no such unit`},
	} {
		wantStatus(t, c.body, e.do(e.p, "POST", "/app/user/api/projects/proj/work", c.body), http.StatusUnprocessableEntity, c.says)
	}
	if got := e.units.List(jam.UnitFilter{Project: e.proj.ID}); len(got) != 0 {
		t.Errorf("proj's units = %+v, want none", got)
	}
	if err := e.st.SetProjectWork("proj", jam.ProjectWork{}); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, "no key-prefix", e.do(e.p, "POST", "/app/user/api/projects/proj/work", `{"title":"x"}`), http.StatusUnprocessableEntity, "no key-prefix")
}

// The routes are a member's: anyone else gets 404, as for no such project
// or unit.
func TestWorkRoutesNonMember(t *testing.T) {
	e := newWritesEnv(t)
	e.create(t, `{"title":"First"}`)
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/app/user/api/projects/proj/work", `{"title":"x"}`},
		{"GET", "/app/user/api/projects/proj/work", ""},
		{"PATCH", "/app/user/api/work/PRJ-1", `{"fields":{"title":"y"}}`},
		{"POST", "/app/user/api/work/PRJ-1/status", `{"status":"todo"}`},
		{"GET", "/app/user/api/work/PRJ-1", ""},
	} {
		wantStatus(t, "carol "+c.method+" "+c.path, e.do(carol, c.method, c.path, c.body), http.StatusNotFound, "not_found")
	}
	// Nor may alice reach other's unit, by its key or its id.
	for _, key := range []string{"OTH-1", string(e.oth1.ID)} {
		wantStatus(t, "alice edits "+key, e.do(e.p, "PATCH", "/app/user/api/work/"+key, `{"fields":{"title":"y"}}`), http.StatusNotFound, "not_found")
		wantStatus(t, "alice moves "+key, e.do(e.p, "POST", "/app/user/api/work/"+key+"/status", `{"status":"todo"}`), http.StatusNotFound, "not_found")
	}
	wantStatus(t, "alice creates in other", e.do(e.p, "POST", "/app/user/api/projects/other/work", `{"title":"x"}`), http.StatusNotFound, "not_found")
	if u, _ := e.units.UnitByKey(e.projects(), "PRJ-1"); u.Title != "First" || u.Seq != 1 {
		t.Errorf("PRJ-1 = %+v, want it unchanged", u)
	}
}

// item_edit appends one unit.edited with the fields that differ; with id a
// retry appends nothing more; with a seq the unit has moved past it answers
// 409; a refused edit answers 422.
func TestWorkEdit(t *testing.T) {
	e := newWritesEnv(t)
	e.create(t, `{"title":"First","labels":["a","b"]}`)
	e.create(t, `{"title":"Second"}`)
	edit := func(key, body string) *httptest.ResponseRecorder {
		return e.do(e.p, "PATCH", "/app/user/api/work/"+key, body)
	}
	got := decodeAs[WorkUnit](t, edit("PRJ-1", `{"fields":{"title":"First!","body":"","add_labels":["c","a"],"remove_labels":["b"],"add_blockers":["PRJ-2"],"owner":"user:alice"},"id":"e1","seq":1}`))
	if got.Title != "First!" || got.Seq != 2 {
		t.Errorf("edited = %+v, want First! at seq 2", got)
	}
	evs := e.events(t, "PRJ-1")
	p2, _ := e.units.UnitByKey(e.projects(), "PRJ-2")
	title, labels, blockers, owner := "First!", []string{"a", "c"}, []ident.ID{p2.ID}, "user:alice"
	want := jam.UnitEditedData{Title: &title, Labels: &labels, Blockers: &blockers, Owner: &owner}
	if len(evs) != 2 || !reflect.DeepEqual(evs[1].Data, want) || evs[1].Actor != "user:alice" {
		t.Fatalf("events = %+v, want unit.created, then the edit %+v", evs, want)
	}
	// The retry, and an edit that changes nothing, append nothing.
	decodeAs[WorkUnit](t, edit("PRJ-1", `{"fields":{"title":"Again"},"id":"e1","seq":1}`))
	decodeAs[WorkUnit](t, edit("PRJ-1", `{"fields":{"title":"First!","labels":["a","c"]}}`))
	if evs := e.events(t, "PRJ-1"); len(evs) != 2 {
		t.Errorf("events after the retry = %d, want 2", len(evs))
	}
	wantStatus(t, "stale seq", edit("PRJ-1", `{"fields":{"title":"Late"},"seq":1}`), http.StatusConflict, "at seq 2, not 1")
	for _, c := range []struct{ body, says string }{
		{`{"fields":{"add_blockers":["PRJ-1"]}}`, "can't block itself"},
		{`{"fields":{"parent":"PRJ-1"}}`, "its own parent"},
		{`{"fields":{"priority":-1}}`, "priority -1"},
		{`{"fields":{"owner":"session:nobody"}}`, `owner "session:nobody"`},
	} {
		wantStatus(t, c.body, edit("PRJ-1", c.body), http.StatusUnprocessableEntity, c.says)
	}
	// PRJ-2's parent PRJ-1 would make PRJ-1 its own ancestor.
	decodeAs[WorkUnit](t, edit("PRJ-2", `{"fields":{"parent":"PRJ-1"}}`))
	wantStatus(t, "a cycle", edit("PRJ-1", `{"fields":{"parent":"PRJ-2"}}`), http.StatusUnprocessableEntity, "its own ancestor")
	// Whole lists, and none.
	decodeAs[WorkUnit](t, edit("PRJ-1", `{"fields":{"labels":[],"blockers":[]}}`))
	if u, _ := e.units.UnitByKey(e.projects(), "PRJ-1"); len(u.Labels) != 0 || len(u.Blockers) != 0 {
		t.Errorf("PRJ-1 = %+v, want no labels or blockers", u)
	}
}

// item_edit's whole blockers list keeps the blockers the caller can't see,
// as remove_blockers can't name them; a caller who sees them replaces them.
func TestWorkEditKeepsUnseenBlockers(t *testing.T) {
	e := newWritesEnv(t)
	both := e.p
	both.Projects = []string{"proj", "other"}
	e.create(t, `{"title":"First"}`)
	decodeAs[WorkUnit](t, e.do(both, "POST", "/app/user/api/projects/proj/work", `{"title":"Second","blockers":["OTH-1","PRJ-1"]}`))
	blockers := func() []ident.ID {
		u, _ := e.units.UnitByKey(e.projects(), "PRJ-2")
		return u.Blockers
	}
	p1, _ := e.units.UnitByKey(e.projects(), "PRJ-1")
	// alice can't see OTH-1: replacing the list keeps it.
	decodeAs[WorkUnit](t, e.do(e.p, "PATCH", "/app/user/api/work/PRJ-2", `{"fields":{"blockers":[]}}`))
	if got, want := blockers(), []ident.ID{e.oth1.ID}; !reflect.DeepEqual(got, want) {
		t.Errorf("after alice's [] blockers = %v, want %v", got, want)
	}
	decodeAs[WorkUnit](t, e.do(e.p, "PATCH", "/app/user/api/work/PRJ-2", `{"fields":{"blockers":["PRJ-1"]}}`))
	if got, want := blockers(), []ident.ID{e.oth1.ID, p1.ID}; !reflect.DeepEqual(got, want) {
		t.Errorf("after alice's [PRJ-1] blockers = %v, want %v", got, want)
	}
	// A member of both projects replaces it.
	decodeAs[WorkUnit](t, e.do(both, "PATCH", "/app/user/api/work/PRJ-2", `{"fields":{"blockers":[]}}`))
	if got := blockers(); len(got) != 0 {
		t.Errorf("after both's [] blockers = %v, want none", got)
	}
	// Replacing the list drops a blocker whose unit can't be found, or is in
	// no project, though alice can't see it either.
	ref, err := e.units.CreateRef(t.Context(), "", &jam.UnitRef{Connection: "linear", Key: "EXT-1"}, true)
	if err != nil {
		t.Fatal(err)
	}
	lost := e.create(t, `{"title":"Lost"}`)
	p2, _ := e.units.UnitByKey(e.projects(), "PRJ-2")
	all := []ident.ID{e.oth1.ID, ref.ID, ident.ID(lost.ID)}
	if _, err := e.units.Append(t.Context(), p2.ID, jam.NewUnitEvent(jam.UnitSourceJam, time.Now(), jam.UnitEditedData{Blockers: &all})); err != nil {
		t.Fatal(err)
	}
	e.Deps.Units = hidingUnits{MemUnitStore: e.units, hide: ident.ID(lost.ID)}
	decodeAs[WorkUnit](t, e.do(e.p, "PATCH", "/app/user/api/work/PRJ-2", `{"fields":{"blockers":[]}}`))
	if got, want := blockers(), []ident.ID{e.oth1.ID}; !reflect.DeepEqual(got, want) {
		t.Errorf("after alice's [] over a lost and a projectless blocker, blockers = %v, want %v", got, want)
	}
}

// hidingUnits is a units store that can't find unit hide.
type hidingUnits struct {
	*jam.MemUnitStore
	hide ident.ID
}

func (h hidingUnits) Unit(id ident.ID) (jam.UnitState, bool) {
	if id == h.hide {
		return jam.UnitState{}, false
	}
	return h.MemUnitStore.Unit(id)
}

// A tracker-backed unit is edited and moved in its tracker, not in Jam.
func TestWorkEditTrackerUnit(t *testing.T) {
	e := newWritesEnv(t)
	u, err := e.units.CreateRef(t.Context(), e.proj.ID, &jam.UnitRef{Connection: "linear", Key: "COV-1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	wantStatus(t, "edit", e.do(e.p, "PATCH", "/app/user/api/work/"+string(u.ID), `{"fields":{"title":"x"}}`), http.StatusUnprocessableEntity, "its tracker backs")
	wantStatus(t, "move", e.do(e.p, "POST", "/app/user/api/work/"+string(u.ID)+"/status", `{"status":"todo"}`), http.StatusUnprocessableEntity, "its tracker backs")
}

// item_move appends status.moved when the status differs, and posts its
// note to the unit's work log with it.
func TestWorkMove(t *testing.T) {
	e := newWritesEnv(t)
	e.create(t, `{"title":"First"}`)
	move := func(body string) *httptest.ResponseRecorder {
		return e.do(e.p, "POST", "/app/user/api/work/PRJ-1/status", body)
	}
	if got := decodeAs[WorkUnit](t, move(`{"status":"todo","note":"Ready to go."}`)); got.Status != "todo" || got.Log == "" {
		t.Errorf("moved = %+v, want todo with a log", got)
	}
	evs := e.events(t, "PRJ-1")
	if len(evs) != 2 || !reflect.DeepEqual(evs[1].Data, jam.StatusMovedData{Status: jam.UnitTodo, From: jam.UnitBacklog, Note: "Ready to go."}) || evs[1].Actor != "user:alice" {
		t.Fatalf("events = %+v, want unit.created, then the move", evs)
	}
	u, _ := e.units.UnitByKey(e.projects(), "PRJ-1")
	msgs := e.lg.ChannelSince(u.Log, 0, 0)
	if len(msgs) != 1 || msgs[0].From != e.p.UserID || !strings.Contains(msgs[0].Body, "to **todo**") || !strings.Contains(msgs[0].Body, "Ready to go.") {
		t.Errorf("work log = %+v, want alice's note with the move", msgs)
	}
	// A move to the status it has appends nothing, but its note is posted,
	// saying so; one the state doesn't list is refused.
	decodeAs[WorkUnit](t, move(`{"status":"todo","note":"again"}`))
	wantStatus(t, "unknown status", move(`{"status":"shipped"}`), http.StatusUnprocessableEntity, `status "shipped"`)
	if evs := e.events(t, "PRJ-1"); len(evs) != 2 {
		t.Errorf("events = %d, want 2", len(evs))
	}
	if msgs := e.lg.ChannelSince(u.Log, 0, 0); len(msgs) != 2 || !strings.Contains(msgs[1].Body, "PRJ-1 stays **todo**") || !strings.Contains(msgs[1].Body, "again") {
		t.Errorf("work log = %+v, want the note with no move", msgs)
	}
	// A move with no note posts nothing.
	decodeAs[WorkUnit](t, move(`{"status":"done"}`))
	if u, _ := e.units.UnitByKey(e.projects(), "PRJ-1"); u.Status != jam.UnitDone || u.DoneAt.IsZero() {
		t.Errorf("PRJ-1 = %+v, want done", u)
	}
	if msgs := e.lg.ChannelSince(u.Log, 0, 0); len(msgs) != 2 {
		t.Errorf("work log = %d entries, want 2", len(msgs))
	}
	wantStatus(t, "not /status", e.do(e.p, "POST", "/app/user/api/work/PRJ-1", `{"status":"todo"}`), http.StatusNotFound, "not_found")
}

// item_move with an id is idempotent: a retry, whether the move landed or
// the unit already had the status, appends and posts nothing more.
func TestWorkMoveRetry(t *testing.T) {
	e := newWritesEnv(t)
	e.create(t, `{"title":"First"}`)
	move := func(body string) {
		t.Helper()
		decodeAs[WorkUnit](t, e.do(e.p, "POST", "/app/user/api/work/PRJ-1/status", body))
	}
	move(`{"status":"todo","note":"Ready to go.","id":"m1"}`)
	move(`{"status":"todo","note":"Ready to go.","id":"m1"}`)
	move(`{"status":"todo","note":"Still ready.","id":"s1"}`)
	move(`{"status":"todo","note":"Still ready.","id":"s1"}`)
	if evs := e.events(t, "PRJ-1"); len(evs) != 2 {
		t.Errorf("events = %d, want 2: unit.created, then the move", len(evs))
	}
	u, _ := e.units.UnitByKey(e.projects(), "PRJ-1")
	msgs := e.lg.ChannelSince(u.Log, 0, 0)
	if len(msgs) != 2 || !strings.Contains(msgs[0].Body, "to **todo**") || !strings.Contains(msgs[1].Body, "stays **todo**") {
		t.Errorf("work log = %+v, want the move's note, then one stays note", msgs)
	}
}

// A retry of a move that landed but whose note didn't post posts the
// move's note, not a stays one.
func TestWorkMoveRetryPostsMovedNote(t *testing.T) {
	e := newWritesEnv(t)
	e.create(t, `{"title":"First"}`)
	u, _ := e.units.UnitByKey(e.projects(), "PRJ-1")
	// The move lands; its note never posts.
	ev := jam.NewUnitEvent(jam.UnitSourceJam, time.Now(), jam.StatusMovedData{Status: jam.UnitTodo, From: jam.UnitBacklog, Note: "Ready to go."})
	ev.ID, ev.Actor = "move:m1", "user:alice"
	if _, err := e.units.Append(context.Background(), u.ID, ev); err != nil {
		t.Fatal(err)
	}
	decodeAs[WorkUnit](t, e.do(e.p, "POST", "/app/user/api/work/PRJ-1/status", `{"status":"todo","note":"Ready to go.","id":"m1"}`))
	if evs := e.events(t, "PRJ-1"); len(evs) != 2 {
		t.Errorf("events = %d, want 2: unit.created, then the move", len(evs))
	}
	u, _ = e.units.UnitByKey(e.projects(), "PRJ-1")
	msgs := e.lg.ChannelSince(u.Log, 0, 0)
	if len(msgs) != 1 || !strings.HasPrefix(msgs[0].Body, "Moved PRJ-1 from backlog to **todo**.") || !strings.Contains(msgs[0].Body, "Ready to go.") {
		t.Errorf("work log = %+v, want the move's note", msgs)
	}
}

// item_list is the project's units that match, newest first, at most 200.
func TestWorkList(t *testing.T) {
	e := newWritesEnv(t)
	e.create(t, `{"title":"Login page","labels":["ui"],"lane":"autonomous","status":"todo"}`)
	e.create(t, `{"title":"Fix login","parent":"PRJ-1","owner":"user:alice","labels":["ui","bug"],"priority":1}`)
	e.create(t, `{"title":"Docs","lane":"attended"}`)
	list := func(q string) []string {
		t.Helper()
		var keys []string
		for _, it := range decodeAs[WorkList](t, e.do(e.p, "GET", "/app/user/api/projects/proj/work"+q, "")).Items {
			keys = append(keys, it.Key)
		}
		return keys
	}
	for _, c := range []struct {
		q    string
		want []string
	}{
		{"", []string{"PRJ-3", "PRJ-2", "PRJ-1"}},
		{"?status=todo", []string{"PRJ-1"}},
		{"?status=todo,backlog", []string{"PRJ-3", "PRJ-2", "PRJ-1"}},
		{"?lane=attended", []string{"PRJ-3"}},
		{"?lane=none", []string{"PRJ-2"}},
		{"?parent=PRJ-1", []string{"PRJ-2"}},
		{"?parent=NOPE-1", nil},
		{"?parent=OTH-1", nil}, // a project alice isn't in
		{"?owner=user:alice", []string{"PRJ-2"}},
		{"?label=ui", []string{"PRJ-2", "PRJ-1"}},
		{"?label=ui&label=bug", []string{"PRJ-2"}},
		{"?text=LOGIN", []string{"PRJ-2", "PRJ-1"}},
		{"?text=prj-3", []string{"PRJ-3"}},
	} {
		if got := list(c.q); !reflect.DeepEqual(got, c.want) {
			t.Errorf("list %q = %v, want %v", c.q, got, c.want)
		}
	}
	got := decodeAs[WorkList](t, e.do(e.p, "GET", "/app/user/api/projects/proj/work?parent=PRJ-1", "")).Items
	want := []WorkItem{{Key: "PRJ-2", Title: "Fix login", Status: "backlog", Priority: 1, Owner: "user:alice", Parent: "PRJ-1", Labels: []string{"ui", "bug"}, Pages: []string{}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("PRJ-1's children = %+v, want %+v", got, want)
	}
	for i := range 200 {
		if _, err := e.units.Create(t.Context(), e.proj.ID, jam.UnitFields{Title: fmt.Sprint("bulk ", i)}, "user:alice"); err != nil {
			t.Fatal(err)
		}
	}
	if got := list(""); len(got) != workListMax || got[0] != "PRJ-203" {
		t.Errorf("list = %d units from %v, want %d from PRJ-203", len(got), got[:1], workListMax)
	}
}

// sessionDo serves a session's /squawks/work{rest} through SessionWork.
func (e *writesEnv) sessionDo(inst jam.Instance, method, rest, body string) *httptest.ResponseRecorder {
	var r *http.Request
	rest, query, _ := strings.Cut(rest, "?")
	if body == "" {
		r = httptest.NewRequest(method, "/squawks/work"+rest+"?"+query, nil)
	} else {
		r = httptest.NewRequest(method, "/squawks/work"+rest, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	p, _ := e.st.GetProject(inst.Project)
	SessionWork(e.Deps, nil).ServeWork(rec, r, inst, p, rest)
	return rec
}

// A session makes the same writes in its own project, as itself, reads a
// unit as the work API answers it, and reaches no other project's unit.
func TestSessionWork(t *testing.T) {
	e := newWritesEnv(t)
	inst := e.spider
	created := decodeAs[WorkUnit](t, e.sessionDo(inst, "POST", "", `{"title":"From a session","labels":["idea"]}`))
	if created.Key != "PRJ-1" {
		t.Fatalf("created = %+v, want PRJ-1", created)
	}
	if evs := e.events(t, "PRJ-1"); evs[0].Actor != "session:spider" {
		t.Errorf("actor = %q, want session:spider", evs[0].Actor)
	}
	edited := decodeAs[WorkUnit](t, e.sessionDo(inst, "POST", "/PRJ-1", `{"fields":{"title":"Renamed"},"seq":1}`))
	if edited.Title != "Renamed" || edited.Seq != 2 {
		t.Errorf("edited = %+v", edited)
	}
	wantStatus(t, "stale seq", e.sessionDo(inst, "POST", "/PRJ-1", `{"fields":{"title":"Late"},"seq":1}`), http.StatusConflict, "conflict")
	wantStatus(t, "refused", e.sessionDo(inst, "POST", "/PRJ-1", `{"fields":{"priority":9}}`), http.StatusUnprocessableEntity, "priority 9")
	moved := decodeAs[WorkUnit](t, e.sessionDo(inst, "POST", "/PRJ-1/status", `{"status":"todo","note":"go"}`))
	if moved.Status != "todo" {
		t.Errorf("moved = %+v", moved)
	}
	u, _ := e.units.UnitByKey(e.projects(), "PRJ-1")
	if msgs := e.lg.ChannelSince(u.Log, 0, 0); len(msgs) != 1 || msgs[0].From != ident.ID(inst.ActorID) {
		t.Errorf("work log = %+v, want spider's note", msgs)
	}
	read := decodeAs[WorkUnit](t, e.sessionDo(inst, "GET", "/PRJ-1", ""))
	want := decodeAs[WorkUnit](t, e.do(e.p, "GET", "/app/user/api/work/PRJ-1", ""))
	if !reflect.DeepEqual(read, want) {
		t.Errorf("item_read = %+v\nwant the work API's %+v", read, want)
	}
	var list WorkList
	if err := json.Unmarshal(e.sessionDo(inst, "GET", "?text=renamed", "").Body.Bytes(), &list); err != nil || len(list.Items) != 1 || list.Items[0].Key != "PRJ-1" {
		t.Errorf("item_list = %+v (%v), want PRJ-1", list, err)
	}
	for _, c := range []struct{ method, rest, body string }{
		{"GET", "/OTH-1", ""},
		{"GET", "/" + string(e.oth1.ID), ""},
		{"POST", "/OTH-1", `{"fields":{"title":"x"}}`},
		{"POST", "/OTH-1/status", `{"status":"todo"}`},
	} {
		wantStatus(t, c.method+" "+c.rest, e.sessionDo(inst, c.method, c.rest, c.body), http.StatusNotFound, "not_found")
	}
	// A session in a project with no key-prefix is told why it can't create.
	if err := e.st.SetProjectWork("proj", jam.ProjectWork{}); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, "no key-prefix", e.sessionDo(inst, "POST", "", `{"title":"x"}`), http.StatusUnprocessableEntity, "no key-prefix")
}

// racingUnits is a units store where another write lands on a unit just
// before the next AppendAt: the edit or the move racing it.
type racingUnits struct {
	*jam.MemUnitStore
	race func(unit ident.ID)
}

func (r *racingUnits) AppendAt(ctx context.Context, unit ident.ID, seq int64, evs ...jam.UnitEvent) (jam.UnitState, error) {
	if race := r.race; race != nil {
		r.race = nil
		race(unit)
	}
	return r.MemUnitStore.AppendAt(ctx, unit, seq, evs...)
}

// An edit or a move with no seq that another write lands before applies to
// the unit as that write left it: no label is lost, a title already set is
// no change, and a move says where the unit moved from. With a seq, the
// same race answers 409.
func TestWorkWritesRace(t *testing.T) {
	e := newWritesEnv(t)
	e.create(t, `{"title":"First","labels":["a"]}`)
	racing := &racingUnits{MemUnitStore: e.units}
	e.Deps.Units = racing
	other := func(d any) func(ident.ID) {
		return func(unit ident.ID) {
			if _, err := e.units.Append(context.Background(), unit, jam.NewUnitEvent(jam.UnitSourceJam, time.Now(), d)); err != nil {
				t.Fatal(err)
			}
		}
	}
	racing.race = other(jam.UnitEditedData{Labels: &[]string{"a", "x"}})
	got := decodeAs[WorkUnit](t, e.do(e.p, "PATCH", "/app/user/api/work/PRJ-1", `{"fields":{"add_labels":["y"]}}`))
	if u, _ := e.units.UnitByKey(e.projects(), "PRJ-1"); !reflect.DeepEqual(u.Labels, []string{"a", "x", "y"}) || got.Seq != u.Seq {
		t.Errorf("labels = %v at seq %d (answered %d), want [a x y]", u.Labels, u.Seq, got.Seq)
	}
	racing.race = other(jam.UnitEditedData{Title: ptr("Renamed")})
	seq := got.Seq
	decodeAs[WorkUnit](t, e.do(e.p, "PATCH", "/app/user/api/work/PRJ-1", `{"fields":{"title":"Renamed"}}`))
	if evs := e.events(t, "PRJ-1"); int64(len(evs)) != seq+1 {
		t.Errorf("events = %d, want %d: the other edit only", len(evs), seq+1)
	}
	racing.race = other(jam.StatusMovedData{Status: jam.UnitTodo, From: jam.UnitBacklog})
	decodeAs[WorkUnit](t, e.do(e.p, "POST", "/app/user/api/work/PRJ-1/status", `{"status":"in-progress"}`))
	evs := e.events(t, "PRJ-1")
	if last := evs[len(evs)-1].Data; last != (jam.StatusMovedData{Status: jam.UnitInProgress, From: jam.UnitTodo}) {
		t.Errorf("the move = %+v, want from todo", last)
	}
	u, _ := e.units.UnitByKey(e.projects(), "PRJ-1")
	racing.race = other(jam.UnitEditedData{Title: ptr("Again")})
	wantStatus(t, "a seq", e.do(e.p, "PATCH", "/app/user/api/work/PRJ-1", fmt.Sprintf(`{"fields":{"title":"Mine"},"seq":%d}`, u.Seq)), http.StatusConflict, "conflict")
}

func ptr[T any](v T) *T { return &v }

// A unit names book pages by id: item_create and item_edit (pages,
// add_pages, remove_pages) set them, item_read answers each with its title
// and route in the Books view (an id that names no page only by its id), and
// item_list filters by one and lists them.
func TestWorkPages(t *testing.T) {
	e := newWritesEnv(t)
	st := books.NewMem(anchors.StripMarks)
	switchTree(t, st, string(e.proj.ID))
	e.Deps.Books, e.Deps.Trees = st, st
	pages, err := st.TreePages(t.Context(), string(e.proj.ID), "help")
	if err != nil || len(pages) != 1 {
		t.Fatalf("pages = %v (%v)", pages, err)
	}
	start := pages[0].ID

	u := e.create(t, `{"title":"Docs","pages":[" `+start+`","pgone","",  "pgone"]}`)
	want := []WorkPage{{ID: start, Title: "Start", URL: "/app/user/p/proj/books/help/" + start + "/start"}, {ID: "pgone"}}
	if !reflect.DeepEqual(u.Pages, want) {
		t.Errorf("created pages = %+v, want %+v", u.Pages, want)
	}
	e.create(t, `{"title":"Other"}`)
	if got := decodeAs[WorkUnit](t, e.do(e.p, "GET", "/app/user/api/work/PRJ-2", "")); got.Pages == nil || len(got.Pages) != 0 {
		t.Errorf("a unit with no pages answers %#v, want []", got.Pages)
	}

	edit := func(key, body string) WorkUnit {
		t.Helper()
		return decodeAs[WorkUnit](t, e.do(e.p, "PATCH", "/app/user/api/work/"+key, body))
	}
	edit("PRJ-1", `{"fields":{"add_pages":["p3",`+strconv.Quote(start)+`],"remove_pages":["pgone"]}}`)
	if u, _ := e.units.UnitByKey(e.projects(), "PRJ-1"); !reflect.DeepEqual(u.Pages, []string{start, "p3"}) {
		t.Errorf("PRJ-1's pages = %v, want [%s p3]", u.Pages, start)
	}
	edit("PRJ-2", `{"fields":{"pages":["p3"]}}`)

	list := func(q string) []WorkItem {
		t.Helper()
		return decodeAs[WorkList](t, e.do(e.p, "GET", "/app/user/api/projects/proj/work"+q, "")).Items
	}
	if got := list("?page=p3"); len(got) != 2 || got[0].Key != "PRJ-2" || !reflect.DeepEqual(got[1].Pages, []string{start, "p3"}) {
		t.Errorf("list ?page=p3 = %+v, want PRJ-2, then PRJ-1 with its pages", got)
	}
	if got := list("?page=" + start); len(got) != 1 || got[0].Key != "PRJ-1" {
		t.Errorf("list ?page=%s = %+v, want PRJ-1", start, got)
	}

	edit("PRJ-1", `{"fields":{"pages":[]}}`)
	if u, _ := e.units.UnitByKey(e.projects(), "PRJ-1"); len(u.Pages) != 0 {
		t.Errorf("PRJ-1's pages = %v, want none", u.Pages)
	}
	many := make([]string, jam.MaxUnitPages+1)
	for i := range many {
		many[i] = strconv.Quote(fmt.Sprint("p", i))
	}
	wantStatus(t, "too many pages", e.do(e.p, "PATCH", "/app/user/api/work/PRJ-1", `{"fields":{"pages":[`+strings.Join(many, ",")+`]}}`),
		http.StatusUnprocessableEntity, "at most 20")

	// A project with no books on the block model names each page by its id.
	e.Deps.Books, e.Deps.Trees = nil, nil
	if got := decodeAs[WorkUnit](t, e.do(e.p, "GET", "/app/user/api/work/PRJ-2", "")); !reflect.DeepEqual(got.Pages, []WorkPage{{ID: "p3"}}) {
		t.Errorf("with no books, pages = %+v, want p3 by its id", got.Pages)
	}
}

// GET api/work/{key} answers a unit's item fields: its priority, labels,
// owner and lane, its parent and blockers and its children by key, title
// and status, and, for a unit cut over from its tracker, the issue it came
// from.
func TestWorkReadItemFields(t *testing.T) {
	e := newWritesEnv(t)
	e.create(t, `{"title":"Parent"}`)
	e.create(t, `{"title":"Blocker","status":"todo"}`)
	both := e.p
	both.Projects = []string{"proj", "other"}
	decodeAs[WorkUnit](t, e.do(both, "POST", "/app/user/api/projects/proj/work", `{"title":"Child","body":"the body","parent":"PRJ-1","blockers":["PRJ-2","OTH-1"],
		"priority":2,"labels":["idea","ui"],"owner":"session:spider","lane":"attended"}`))
	child := decodeAs[WorkUnit](t, e.do(both, "GET", "/app/user/api/work/PRJ-3", ""))
	if !child.Own || child.Body != "the body" || child.Priority != 2 || !reflect.DeepEqual(child.Labels, []string{"idea", "ui"}) ||
		child.Owner != "session:spider" || child.Lane != "attended" || child.Imported != nil {
		t.Errorf("PRJ-3 = %+v", child)
	}
	if want := (&WorkRef{Key: "PRJ-1", Title: "Parent", Status: "backlog"}); !reflect.DeepEqual(child.Parent, want) {
		t.Errorf("parent = %+v, want %+v", child.Parent, want)
	}
	if want := []WorkRef{{Key: "PRJ-2", Title: "Blocker", Status: "todo"}, {Key: "OTH-1", Title: "theirs", Status: "backlog"}}; !reflect.DeepEqual(child.Blockers, want) {
		t.Errorf("blockers = %+v, want %+v", child.Blockers, want)
	}
	if len(child.Children) != 0 {
		t.Errorf("children = %+v, want none", child.Children)
	}
	// A reader not in other sees OTH-1 by its key alone, as a parent too.
	decodeAs[WorkUnit](t, e.do(both, "POST", "/app/user/api/projects/proj/work", `{"title":"Under theirs","parent":"OTH-1","blockers":["OTH-1"]}`))
	for _, u := range []WorkUnit{
		decodeAs[WorkUnit](t, e.do(e.p, "GET", "/app/user/api/work/PRJ-3", "")),
		decodeAs[WorkUnit](t, e.do(e.p, "GET", "/app/user/api/work/PRJ-4", "")),
	} {
		if got := u.Blockers[len(u.Blockers)-1]; got != (WorkRef{Key: "OTH-1"}) {
			t.Errorf("%s: OTH-1 to a reader not in other = %+v, want its key alone", u.Key, got)
		}
	}
	if u := decodeAs[WorkUnit](t, e.do(e.p, "GET", "/app/user/api/work/PRJ-4", "")); u.Project != "proj" || !reflect.DeepEqual(u.Parent, &WorkRef{Key: "OTH-1"}) {
		t.Errorf("PRJ-4: project %q, parent %+v, want proj and OTH-1 by its key alone", u.Project, u.Parent)
	}
	// By its wrk_ id too.
	parent := decodeAs[WorkUnit](t, e.do(e.p, "GET", "/app/user/api/work/"+e.create(t, `{"title":"Second child","parent":"PRJ-1"}`).Parent.Key, ""))
	byID := decodeAs[WorkUnit](t, e.do(e.p, "GET", "/app/user/api/work/"+parent.ID, ""))
	for _, u := range []WorkUnit{parent, byID} {
		if want := []WorkRef{{Key: "PRJ-3", Title: "Child", Status: "backlog"}, {Key: "PRJ-5", Title: "Second child", Status: "backlog"}}; !reflect.DeepEqual(u.Children, want) {
			t.Errorf("children = %+v, want %+v", u.Children, want)
		}
		if u.Parent != nil || len(u.Blockers) != 0 || u.Labels == nil || u.Blockers == nil {
			t.Errorf("PRJ-1's parent %+v, blockers %#v, labels %#v: want none, as empty lists", u.Parent, u.Blockers, u.Labels)
		}
	}

	// A unit cut over from its tracker names the issue it came from.
	ref := &jam.UnitRef{Connection: "lin", Key: "AET-42", Issue: "iss_1", URL: "https://linear.app/acme/issue/AET-42"}
	u, err := e.units.CreateRef(context.Background(), e.proj.ID, ref, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.units.Append(context.Background(), u.ID, jam.NewUnitEvent(jam.UnitSourceJam, time.Now(), jam.UnitCutoverData{Key: "AET-42", Status: jam.UnitTodo})); err != nil {
		t.Fatal(err)
	}
	cut := decodeAs[WorkUnit](t, e.do(e.p, "GET", "/app/user/api/work/AET-42", ""))
	if want := (&WorkImported{Key: "AET-42", URL: "https://linear.app/acme/issue/AET-42"}); !reflect.DeepEqual(cut.Imported, want) || cut.URL != "" || !cut.Own {
		t.Errorf("AET-42's imported %+v, url %q; want %+v, no url, and Jam's own", cut.Imported, cut.URL, want)
	}
}
