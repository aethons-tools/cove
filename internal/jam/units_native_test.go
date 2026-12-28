package jam

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
)

// nativeCreated is the unit.created of COV-7, a unit created in Jam, with f.
func nativeCreated(f UnitFields) UnitEvent {
	f.Title = cmp.Or(f.Title, "Add lanes")
	return UnitEvent{ID: "c", Kind: KindUnitCreated, Source: UnitSourceJam, At: minute(0), Data: UnitCreatedData{Project: "prj_a", Key: "COV-7", UnitFields: f}}
}

func projectNative(f UnitFields, evs ...UnitEvent) UnitState {
	return ProjectUnit(numbered(append([]UnitEvent{nativeCreated(f)}, evs...)), nil)
}

func at(n int, d any) UnitEvent { return NewUnitEvent(UnitSourceJam, minute(n), d) }

// A unit created in Jam has its key, its fields, backlog unless given, and
// is Jam's own; its created and updated are its event's time.
func TestUnitCreatedNative(t *testing.T) {
	s := projectNative(UnitFields{Body: "b", Parent: "wrk_p", Blockers: []ident.ID{"wrk_b"}, Priority: 2, Labels: []string{"idea"}, Pages: []string{"p76z", "pnone"}, Owner: "user:ann", Lane: LaneAttended})
	want := UnitState{
		ID: testUnit, Project: "prj_a", UnitKey: "COV-7", Title: "Add lanes", Body: "b", Parent: "wrk_p",
		Blockers: []ident.ID{"wrk_b"}, Priority: 2, Labels: []string{"idea"}, Pages: []string{"p76z", "pnone"}, Owner: "user:ann", Lane: LaneAttended,
		Status: UnitBacklog, Created: minute(0), Updated: minute(0), Seq: 1,
	}
	if !reflect.DeepEqual(s, want) {
		t.Fatalf("state =\n%+v\nwant\n%+v", s, want)
	}
	if !s.Own() || s.Key() != "COV-7" {
		t.Errorf("Own = %v, Key = %q; want true, COV-7", s.Own(), s.Key())
	}
	if s := projectNative(UnitFields{Status: UnitTodo}); s.Status != UnitTodo {
		t.Errorf("status = %s, want the given todo", s.Status)
	}
	// Labels like dispatch: don't classify a unit of Jam's own: its lane does.
	if s := projectNative(UnitFields{Labels: []string{"dispatch:go", "class:attended"}}); s.Dispatch || s.Class != "" {
		t.Errorf("dispatch %v, class %q; want neither", s.Dispatch, s.Class)
	}
}

// A unit.edited sets the fields it carries, and only those.
func TestUnitEdited(t *testing.T) {
	base := UnitFields{Body: "b", Parent: "wrk_p", Blockers: []ident.ID{"wrk_b"}, Priority: 2, Labels: []string{"idea"}, Pages: []string{"p1"}, Owner: "user:ann", Lane: LaneAttended}
	s := projectNative(base, at(5, UnitEditedData{Title: ptrTo("Lanes"), Labels: &[]string{"x", "y"}, Lane: ptrTo(LaneAutonomous)}))
	if s.Title != "Lanes" || !reflect.DeepEqual(s.Labels, []string{"x", "y"}) || s.Lane != LaneAutonomous {
		t.Errorf("edited: title %q, labels %v, lane %q", s.Title, s.Labels, s.Lane)
	}
	if s.Body != "b" || s.Parent != "wrk_p" || s.Priority != 2 || s.Owner != "user:ann" || len(s.Blockers) != 1 || s.Status != UnitBacklog || !slices.Equal(s.Pages, []string{"p1"}) {
		t.Errorf("an edit changed a field it doesn't carry: %+v", s)
	}
	if s.Updated != minute(5) || s.Created != minute(0) {
		t.Errorf("created %v, updated %v; want minute 0, minute 5", s.Created, s.Updated)
	}
	if s := projectNative(base, at(1, UnitEditedData{Pages: &[]string{"p2", "p3"}})); !slices.Equal(s.Pages, []string{"p2", "p3"}) {
		t.Errorf("pages edited: %v, want the whole list [p2 p3]", s.Pages)
	}
	cleared := projectNative(base, at(1, UnitEditedData{Parent: ptrTo[ident.ID](""), Blockers: &[]ident.ID{}, Pages: &[]string{}, Owner: ptrTo(""), Lane: ptrTo(UnitLane("")), Priority: ptrTo(0), Body: ptrTo("")}))
	if cleared.Parent != "" || len(cleared.Blockers) != 0 || len(cleared.Pages) != 0 || cleared.Owner != "" || cleared.Lane != "" || cleared.Priority != 0 || cleared.Body != "" {
		t.Errorf("clearing edit left %+v", cleared)
	}
}

// A status.moved sets the status, and done_at on done or canceled only.
func TestStatusMoved(t *testing.T) {
	s := projectNative(UnitFields{}, at(1, StatusMovedData{Status: UnitTodo, From: UnitBacklog}))
	if s.Status != UnitTodo || !s.DoneAt.IsZero() || s.Updated != minute(1) {
		t.Errorf("todo: %s, done_at %v, updated %v", s.Status, s.DoneAt, s.Updated)
	}
	s = projectNative(UnitFields{}, at(2, StatusMovedData{Status: UnitDone}))
	if s.Status != UnitDone || s.DoneAt != minute(2) {
		t.Errorf("done: %s, done_at %v", s.Status, s.DoneAt)
	}
	s = projectNative(UnitFields{}, at(2, StatusMovedData{Status: UnitCanceled}), at(3, StatusMovedData{Status: UnitTodo, Note: "reopened"}))
	if s.Status != UnitTodo || !s.DoneAt.IsZero() {
		t.Errorf("reopened: %s, done_at %v; want todo and none", s.Status, s.DoneAt)
	}
	// Jam's own moves still set the status of a unit of Jam's own.
	s = projectNative(UnitFields{}, at(1, StatusMovedData{Status: UnitTodo}), at(2, UnitClaimedData{Session: "ses_a", Role: "coder"}))
	if s.Status != UnitInProgress || s.Claim == nil || s.Updated != minute(2) {
		t.Errorf("claimed: %s, claim %v, updated %v", s.Status, s.Claim, s.Updated)
	}
}

// unit.cutover's conversion of each field (work-cutover.md#each-unit).
func TestCutoverOf(t *testing.T) {
	owners := func(name string) string {
		switch name {
		case "pm":
			return "session:pm"
		case "ann":
			return "user:ann"
		}
		return ""
	}
	pages := func(label string) string {
		switch label {
		case "arch/books", "arch/books-old":
			return "p1w7"
		case "help/start":
			return "p6r"
		}
		return ""
	}
	tracked := func(st UnitStatus, labels ...string) UnitState {
		r := aet42
		return UnitState{ID: testUnit, Project: "prj_a", Ref: &r, Status: st, Labels: labels}
	}
	cases := []struct {
		name    string
		s       UnitState
		p       LabelPrefixes
		project ident.ID
		want    UnitCutoverData
	}{
		{"ready becomes todo", tracked(UnitReady), LabelPrefixes{}, "", UnitCutoverData{Key: "AET-42", Status: UnitTodo}},
		{"unmapped becomes backlog", tracked(UnitUnmapped), LabelPrefixes{}, "", UnitCutoverData{Key: "AET-42", Status: UnitBacklog}},
		{"other statuses stay", tracked(UnitInReview), LabelPrefixes{}, "", UnitCutoverData{Key: "AET-42", Status: UnitInReview}},
		{"dispatch label: autonomous", tracked(UnitDone, "bug", "dispatch:go"), LabelPrefixes{}, "",
			UnitCutoverData{Key: "AET-42", Status: UnitDone, Lane: LaneAutonomous, Labels: []string{"bug"}}},
		{"class:attended wins over dispatch", tracked(UnitReady, "dispatch:go", "class:attended", "class:big"), LabelPrefixes{}, "",
			UnitCutoverData{Key: "AET-42", Status: UnitTodo, Lane: LaneAttended, Labels: []string{"class:big"}}},
		{"the block's prefixes", tracked(UnitReady, "go:now", "kind:attended", "dispatch:go"), LabelPrefixes{Dispatch: "go:", Class: "kind:"}, "",
			UnitCutoverData{Key: "AET-42", Status: UnitTodo, Lane: LaneAttended, Labels: []string{"dispatch:go"}}},
		{"owner: a standing session, else a member", tracked(UnitTodo, "owner:pm", "owner:ann"), LabelPrefixes{}, "",
			UnitCutoverData{Key: "AET-42", Status: UnitTodo, Owner: "session:pm", Labels: []string{"owner:ann"}}},
		{"owner: neither stays a label", tracked(UnitTodo, "owner:zed", "owner:ann"), LabelPrefixes{}, "",
			UnitCutoverData{Key: "AET-42", Status: UnitTodo, Owner: "user:ann", Labels: []string{"owner:zed"}}},
		{"page: labels become pages, once each, in order", tracked(UnitTodo, "page:help/start", "bug", "page:arch/books", "page:arch/books-old"), LabelPrefixes{}, "",
			UnitCutoverData{Key: "AET-42", Status: UnitTodo, Labels: []string{"bug"}, Pages: []string{"p6r", "p1w7"}}},
		{"a page: label that names no page stays", tracked(UnitTodo, "page:gone", "page:help/start"), LabelPrefixes{}, "",
			UnitCutoverData{Key: "AET-42", Status: UnitTodo, Labels: []string{"page:gone"}, Pages: []string{"p6r"}}},
		{"a unit with a project keeps it", tracked(UnitTodo), LabelPrefixes{}, "prj_b", UnitCutoverData{Key: "AET-42", Status: UnitTodo}},
		{"a unit with none takes the one given", UnitState{ID: testUnit, Ref: &UnitRef{Connection: "gh", Key: "acme/app#12"}, Reference: true, Status: UnitDone}, LabelPrefixes{}, "prj_b",
			UnitCutoverData{Key: "acme/app#12", Status: UnitDone, Project: "prj_b"}},
	}
	for _, c := range cases {
		if got := CutoverOf(c.s, c.p, owners, pages, c.project); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: CutoverOf =\n%+v\nwant\n%+v", c.name, got, c.want)
		}
	}
}

// unit.cutover makes a tracker-backed unit Jam's own: its ref becomes
// imported, and it keeps everything it doesn't set.
func TestUnitCutover(t *testing.T) {
	labels := []string{"bug", "dispatch:go"}
	before := project(
		NewUnitEvent("linear", minute(1), IssueObservedData{Updated: minute(1), Title: ptrTo("Fix it"), Status: ptrTo(UnitReady), Labels: &labels, Priority: ptrTo(3), Parent: ptrTo[ident.ID]("wrk_p"), Blockers: &[]ident.ID{"wrk_b"}}),
		jamEv(PRObservedData{URL: "https://github.com/acme/app/pull/4", State: PROpen}),
	)
	if !before.Dispatch || before.Own() {
		t.Fatalf("before: dispatch %v, own %v", before.Dispatch, before.Own())
	}
	d := CutoverOf(before, LabelPrefixes{}, nil, nil, "")
	ev := at(9, d)
	if ev.Kind != KindUnitCutover || ev.ID != "cutover" {
		t.Fatalf("kind %q, id %q; want unit.cutover, cutover", ev.Kind, ev.ID)
	}
	s := project(
		NewUnitEvent("linear", minute(1), IssueObservedData{Updated: minute(1), Title: ptrTo("Fix it"), Status: ptrTo(UnitReady), Labels: &labels, Priority: ptrTo(3), Parent: ptrTo[ident.ID]("wrk_p"), Blockers: &[]ident.ID{"wrk_b"}}),
		jamEv(PRObservedData{URL: "https://github.com/acme/app/pull/4", State: PROpen}),
		ev,
	)
	if s.Ref != nil || s.Imported == nil || *s.Imported != aet42 {
		t.Errorf("ref %v, imported %v; want none, %v", s.Ref, s.Imported, aet42)
	}
	if !s.Own() || s.Key() != "AET-42" || s.UnitKey != "AET-42" {
		t.Errorf("own %v, key %q", s.Own(), s.Key())
	}
	if s.Status != UnitTodo || s.Lane != LaneAutonomous || !reflect.DeepEqual(s.Labels, []string{"bug"}) || s.Dispatch || s.Class != "" {
		t.Errorf("status %s, lane %q, labels %v, dispatch %v, class %q", s.Status, s.Lane, s.Labels, s.Dispatch, s.Class)
	}
	if s.Title != "Fix it" || s.Priority != 3 || s.Parent != "wrk_p" || len(s.Blockers) != 1 || len(s.PRs) != 1 || s.Project != "prj_a" || s.URL != aet42.URL {
		t.Errorf("the cutover dropped a field it keeps: %+v", s)
	}
	if s.Updated != minute(9) {
		t.Errorf("updated = %v, want the cutover's time", s.Updated)
	}
	// A reference unit takes the project it is given.
	ref := ProjectUnit(numbered([]UnitEvent{
		{ID: "c", Kind: KindUnitCreated, Data: UnitCreatedData{Ref: &UnitRef{Connection: "linear", Key: "AET-9"}, Reference: true}},
		at(1, UnitCutoverData{Key: "AET-9", Status: UnitDone, Project: "prj_b"}),
	}), nil)
	if ref.Project != "prj_b" || ref.Reference {
		t.Errorf("reference unit: project %q, reference %v", ref.Project, ref.Reference)
	}
}

// Projecting the new kinds again gives the same state, through JSON too.
func TestNativeReplayDeterminism(t *testing.T) {
	evs := numbered([]UnitEvent{
		nativeCreated(UnitFields{Labels: []string{"a"}, Blockers: []ident.ID{"wrk_b"}}),
		at(1, UnitEditedData{Labels: &[]string{"b"}, Owner: ptrTo("user:ann")}),
		at(2, StatusMovedData{Status: UnitTodo, From: UnitBacklog}),
		at(3, UnitClaimedData{Session: "ses_a", Role: "coder"}),
		at(4, StatusMovedData{Status: UnitDone, Note: "shipped"}),
	})
	a, b := ProjectUnit(evs, nil), ProjectUnit(evs, nil)
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("two projections differ:\n%+v\n%+v", a, b)
	}
	raw, err := json.Marshal(evs)
	if err != nil {
		t.Fatal(err)
	}
	var back []UnitEvent
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	for i := range back {
		if back[i].Kind != evs[i].Kind || reflect.TypeOf(back[i].Data) != reflect.TypeOf(evs[i].Data) {
			t.Errorf("event %d: %s %T back as %s %T", i, evs[i].Kind, evs[i].Data, back[i].Kind, back[i].Data)
		}
	}
	if c := ProjectUnit(back, nil); !reflect.DeepEqual(a, c) {
		t.Fatalf("projection from JSON differs:\n%+v\n%+v", a, c)
	}
	// An edit's data isn't shared with the state it gives.
	labels := []string{"x"}
	s := ApplyUnitEvent(a, at(5, UnitEditedData{Labels: &labels}), nil)
	labels[0] = "changed"
	if s.Labels[0] != "x" {
		t.Errorf("state shares an edit's labels")
	}
	pages := []string{"p1"}
	s = ApplyUnitEvent(a, at(5, UnitEditedData{Pages: &pages}), nil)
	pages[0] = "changed"
	if s.Pages[0] != "p1" || s.Clone().Pages[0] != "p1" {
		t.Errorf("state shares an edit's pages")
	}
	ed := UnitEditedData{Pages: &[]string{"p1"}}
	(*cloneUnitData(ed).(UnitEditedData).Pages)[0] = "changed"
	if (*ed.Pages)[0] != "p1" {
		t.Errorf("cloneUnitData shares an edit's pages")
	}
	orig := UnitCutoverData{Labels: []string{"x"}}
	cloneUnitData(orig).(UnitCutoverData).Labels[0] = "y"
	if orig.Labels[0] != "x" {
		t.Errorf("cloneUnitData shares a cutover's labels")
	}
}

// A unit created in Jam's blocker satisfies it only when done; so does a
// unit of Jam's own's, wherever canceled would satisfy a tracker's.
func TestUnitBlockerSatisfied(t *testing.T) {
	own := UnitState{UnitKey: "COV-1"}
	tracked := UnitState{Ref: &UnitRef{Connection: "gh", Key: "a/b#1"}}
	cases := []struct {
		name          string
		unit, blocker UnitState
		status        UnitStatus
		want          bool
	}{
		{"own blocked, own done", own, own, UnitDone, true},
		{"own blocked, own canceled", own, own, UnitCanceled, false},
		{"own blocked, tracked canceled", own, tracked, UnitCanceled, false},
		{"tracked blocked, own canceled", tracked, own, UnitCanceled, false},
		{"tracked blocked, tracked canceled", tracked, tracked, UnitCanceled, true},
		{"own blocked, own todo", own, own, UnitTodo, false},
	}
	for _, c := range cases {
		c.blocker.Status = c.status
		if got := UnitBlockerSatisfied(c.unit, c.blocker, true); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// Each refusal of work-unit-stream.md#events, as CheckUnitEvent gives it.
func TestCheckUnitEvent(t *testing.T) {
	units := map[ident.ID]UnitState{
		"wrk_p":    {ID: "wrk_p", Parent: "wrk_gp"},
		"wrk_gp":   {ID: "wrk_gp"},
		"wrk_kid":  {ID: "wrk_kid", Parent: testUnit},
		"wrk_gone": {ID: "wrk_gone", Gone: GoneDeleted},
		"wrk_away": {ID: "wrk_away", Gone: GoneOutOfScope},
	}
	c := UnitChecks{
		Unit:  func(id ident.ID) (UnitState, bool) { u, ok := units[id]; return u, ok },
		Owner: func(p ident.ID, o string) bool { return p == "prj_a" && (o == "user:ann" || o == "session:pm") },
	}
	self := UnitState{ID: testUnit, Project: "prj_a", UnitKey: "COV-7"}
	long := strings.Repeat("x", MaxUnitLabelBytes+1)
	many := make([]string, MaxUnitLabels+1)
	for i := range many {
		many[i] = "l"
	}
	manyPages := make([]string, MaxUnitPages+1)
	for i := range manyPages {
		manyPages[i] = fmt.Sprintf("p%d", i)
	}
	edit := func(d UnitEditedData) UnitEvent { return jamEv(d) }
	create := func(f UnitFields) UnitEvent {
		f.Title = cmp.Or(f.Title, "t")
		return UnitEvent{Kind: KindUnitCreated, Data: UnitCreatedData{Project: "prj_a", Key: "COV-8", UnitFields: f}}
	}
	refused := []struct {
		name string
		ev   UnitEvent
	}{
		{"parent unknown", edit(UnitEditedData{Parent: ptrTo[ident.ID]("wrk_none")})},
		{"parent deleted", edit(UnitEditedData{Parent: ptrTo[ident.ID]("wrk_gone")})},
		{"parent itself", edit(UnitEditedData{Parent: ptrTo(testUnit)})},
		{"parent a child: a cycle", edit(UnitEditedData{Parent: ptrTo[ident.ID]("wrk_kid")})},
		{"blocker unknown", edit(UnitEditedData{Blockers: &[]ident.ID{"wrk_p", "wrk_none"}})},
		{"blocker itself", edit(UnitEditedData{Blockers: &[]ident.ID{testUnit}})},
		{"priority 5", edit(UnitEditedData{Priority: ptrTo(5)})},
		{"priority -1", edit(UnitEditedData{Priority: ptrTo(-1)})},
		{"lane unknown", edit(UnitEditedData{Lane: ptrTo(UnitLane("sometimes"))})},
		{"owner not a member", edit(UnitEditedData{Owner: ptrTo("user:zed")})},
		{"owner bare", edit(UnitEditedData{Owner: ptrTo("ann")})},
		{"label too long", edit(UnitEditedData{Labels: &[]string{long}})},
		{"too many labels", edit(UnitEditedData{Labels: &many})},
		{"move to ready", jamEv(StatusMovedData{Status: UnitReady})},
		{"move to unmapped", jamEv(StatusMovedData{Status: UnitUnmapped})},
		{"move to nothing", jamEv(StatusMovedData{})},
		{"create: no title", UnitEvent{Kind: KindUnitCreated, Data: UnitCreatedData{Project: "prj_a", Key: "COV-8"}}},
		{"create: status ready", create(UnitFields{Status: UnitReady})},
		{"create: parent unknown", create(UnitFields{Parent: "wrk_none"})},
		{"create: blocker unknown", create(UnitFields{Blockers: []ident.ID{"wrk_none"}})},
		{"create: priority", create(UnitFields{Priority: 9})},
		{"create: lane", create(UnitFields{Lane: "x"})},
		{"create: owner", create(UnitFields{Owner: "user:zed"})},
		{"create: labels", create(UnitFields{Labels: many})},
		{"too many pages", edit(UnitEditedData{Pages: &manyPages})},
		{"create: pages", create(UnitFields{Pages: manyPages})},
		{"page id not a page's", edit(UnitEditedData{Pages: &[]string{"p1", "n1"}})},
		{"page id empty", edit(UnitEditedData{Pages: &[]string{""}})},
		{"page id with capitals", edit(UnitEditedData{Pages: &[]string{"P1A"}})},
		{"page id too long", edit(UnitEditedData{Pages: &[]string{"p" + strings.Repeat("a", MaxUnitPageIDBytes)}})},
		{"create: page id", create(UnitFields{Pages: []string{"page one"}})},
	}
	for _, r := range refused {
		if err := CheckUnitEvent(self, r.ev, c); !errors.Is(err, ErrUnitRefused) {
			t.Errorf("%s: err = %v, want refused", r.name, err)
		}
	}
	ok := []struct {
		name string
		ev   UnitEvent
	}{
		{"parent with an ancestor", edit(UnitEditedData{Parent: ptrTo[ident.ID]("wrk_p")})},
		{"parent out of scope is live", edit(UnitEditedData{Parent: ptrTo[ident.ID]("wrk_away")})},
		{"no parent", edit(UnitEditedData{Parent: ptrTo[ident.ID]("")})},
		{"blockers", edit(UnitEditedData{Blockers: &[]ident.ID{"wrk_p", "wrk_kid"}})},
		{"priority 4", edit(UnitEditedData{Priority: ptrTo(4)})},
		{"lanes", edit(UnitEditedData{Lane: ptrTo(LaneAttended)})},
		{"no lane", edit(UnitEditedData{Lane: ptrTo(UnitLane(""))})},
		{"owner a session", edit(UnitEditedData{Owner: ptrTo("session:pm")})},
		{"no owner", edit(UnitEditedData{Owner: ptrTo("")})},
		{"labels at the limits", edit(UnitEditedData{Labels: ptrTo(append(make([]string, MaxUnitLabels-1), strings.Repeat("x", MaxUnitLabelBytes)))})},
		{"pages at the limit, one naming no page", edit(UnitEditedData{Pages: ptrTo(manyPages[:MaxUnitPages])})},
		{"page id at the limit", edit(UnitEditedData{Pages: &[]string{"p" + strings.Repeat("a", MaxUnitPageIDBytes-1)}})},
		{"move to todo", jamEv(StatusMovedData{Status: UnitTodo})},
		{"create", create(UnitFields{Parent: "wrk_p", Blockers: []ident.ID{"wrk_gp"}, Priority: 1, Labels: []string{"a"}, Owner: "user:ann", Lane: LaneAutonomous, Status: UnitTodo})},
		{"tracker unit's create", created()},
	}
	for _, o := range ok {
		if err := CheckUnitEvent(self, o.ev, c); err != nil {
			t.Errorf("%s: err = %v, want none", o.name, err)
		}
	}

	// A tracker-backed unit takes its tracker's events and a cutover, but
	// no edit or move in Jam; a unit of Jam's own the reverse.
	r := aet42
	tracked := UnitState{ID: testUnit, Project: "prj_a", Ref: &r, Status: UnitReady}
	cut := UnitCutoverData{Key: "AET-42", Status: UnitTodo, Lane: LaneAttended, Owner: "user:ann"}
	trackerEvs := []UnitEvent{observed(1, UnitReady), jamEv(IssueGoneData{Reason: GoneDeleted}), jamEv(IssueBackData{}),
		jamEv(UnitMovedData{Project: "prj_b"}), jamEv(PushStartedData{Push: 1}), jamEv(PushFailedData{Push: 1})}
	for _, ev := range append(trackerEvs, jamEv(cut)) {
		if err := CheckUnitEvent(tracked, ev, c); err != nil {
			t.Errorf("tracked, %s: err = %v, want none", ev.Kind, err)
		}
		if err := CheckUnitEvent(self, ev, c); !errors.Is(err, ErrUnitRefused) {
			t.Errorf("own, %s: err = %v, want refused", ev.Kind, err)
		}
	}
	for _, ev := range []UnitEvent{jamEv(UnitEditedData{Title: ptrTo("t")}), jamEv(StatusMovedData{Status: UnitTodo})} {
		if err := CheckUnitEvent(tracked, ev, c); !errors.Is(err, ErrUnitRefused) {
			t.Errorf("tracked, %s: err = %v, want refused", ev.Kind, err)
		}
	}
	// A cutover's fields are checked, and it needs an issue to cut over.
	for name, d := range map[string]UnitCutoverData{
		"no key":       {Status: UnitTodo},
		"no status":    {Key: "AET-42"},
		"status ready": {Key: "AET-42", Status: UnitReady},
		"lane":         {Key: "AET-42", Status: UnitTodo, Lane: "x"},
		"owner":        {Key: "AET-42", Status: UnitTodo, Owner: "user:zed"},
	} {
		if err := CheckUnitEvent(tracked, jamEv(d), c); !errors.Is(err, ErrUnitRefused) {
			t.Errorf("cutover, %s: err = %v, want refused", name, err)
		}
	}
	if err := CheckUnitEvent(UnitState{ID: testUnit}, jamEv(cut), c); !errors.Is(err, ErrUnitRefused) {
		t.Errorf("cutover of a unit with no issue: err = %v, want refused", err)
	}
	// With no Owner check, no owner is allowed.
	if err := CheckUnitEvent(self, edit(UnitEditedData{Owner: ptrTo("user:ann")}), UnitChecks{Unit: c.Unit}); !errors.Is(err, ErrUnitRefused) {
		t.Errorf("no owner check: err = %v, want refused", err)
	}
}

// testUnitStoreNative runs the behaviour of units of Jam's own every store
// shares (testUnitStore runs it): Create's keys, UnitByKey, the checks, a
// cutover, and List's lane, parent, owner and labels.
func testUnitStoreNative(t *testing.T, newStore func(pub UnitPublisher) unitStoreUnderTest) {
	ctx := context.Background()
	// fixture is a store whose projects' keys are COV, but AET for aet.
	fixture := func(t *testing.T, pub UnitPublisher) (st unitStoreUnderTest, prj, aet ident.ID) {
		t.Helper()
		st = newStore(pub)
		prj, aet = st.newProject(t), st.newProject(t)
		st.KeyPrefixes(func(p ident.ID) (string, bool) {
			switch p {
			case prj:
				return "COV", true
			case aet:
				return "AET", true
			}
			return "", false
		})
		st.CheckOwners(func(p ident.ID, o string) bool { return o == "user:ann" })
		return st, prj, aet
	}

	t.Run("KeyPrefixUse names the projects whose units' keys have the prefix", func(t *testing.T) {
		m, prj, aet := fixture(t, nil)
		if use := m.KeyPrefixUse("COV"); use.Projects != nil || use.Last != 0 {
			t.Fatalf("empty store: %+v", use)
		}
		if _, err := m.CreateRef(ctx, aet, &UnitRef{Connection: "linear", Key: "COV-41", Issue: "uuid-41"}, false); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Create(ctx, prj, UnitFields{Title: "First"}, "user:ann"); err != nil {
			t.Fatal(err)
		}
		want := []ident.ID{prj, aet}
		slices.Sort(want)
		if use := m.KeyPrefixUse("COV"); !slices.Equal(use.Projects, want) || use.Last != 42 {
			t.Fatalf("KeyPrefixUse(COV) = %+v; want %v, 42", use, want)
		}
		if use := m.KeyPrefixUse("CO"); use.Projects != nil || use.Last != 0 {
			t.Fatalf("KeyPrefixUse(CO) = %+v; want none", use)
		}
	})

	t.Run("KeyPrefixUse names no project for a reference unit", func(t *testing.T) {
		m, _, _ := fixture(t, nil)
		if _, err := m.CreateRef(ctx, "", &UnitRef{Connection: "linear", Key: "COV-7", Issue: "uuid-7"}, true); err != nil {
			t.Fatal(err)
		}
		if use := m.KeyPrefixUse("COV"); use.Projects != nil || use.Last != 7 {
			t.Fatalf("KeyPrefixUse(COV) = %+v; want no project, 7", use)
		}
	})

	t.Run("KeyPrefixUse names the project of each unit of an issue key", func(t *testing.T) {
		m, prj, aet := fixture(t, nil)
		// One issue key on two connections: the second unit doesn't hold it
		// as its key, but its project uses the prefix all the same.
		if _, err := m.CreateRef(ctx, prj, &UnitRef{Connection: "linear", Key: "COV-41", Issue: "uuid-41"}, false); err != nil {
			t.Fatal(err)
		}
		if _, err := m.CreateRef(ctx, aet, &UnitRef{Connection: "other", Key: "COV-41", Issue: "uuid-41"}, false); err != nil {
			t.Fatal(err)
		}
		want := []ident.ID{prj, aet}
		slices.Sort(want)
		if use := m.KeyPrefixUse("COV"); !slices.Equal(use.Projects, want) || use.Last != 41 {
			t.Fatalf("KeyPrefixUse(COV) = %+v; want %v, 41", use, want)
		}
	})

	t.Run("Create mints the project's next key and checks the unit", func(t *testing.T) {
		sigs := &unitSignals{}
		m, prj, aet := fixture(t, sigs)
		imported, err := m.CreateRef(ctx, prj, &UnitRef{Connection: "linear", Key: "COV-41", Issue: "uuid-41"}, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.CreateRef(ctx, prj, &UnitRef{Connection: "linear", Key: "AET-99"}, false); err != nil {
			t.Fatal(err)
		}
		a, err := m.Create(ctx, prj, UnitFields{Title: "First", Owner: "user:ann"}, "user:ann")
		if err != nil {
			t.Fatal(err)
		}
		if a.UnitKey != "COV-42" || a.Status != UnitBacklog || !a.Own() || a.Project != prj {
			t.Fatalf("created %+v; want COV-42, after the imported COV-41", a)
		}
		if evs := m.Events(a.ID, 0, 0); len(evs) != 1 || evs[0].Actor != "user:ann" || evs[0].Kind != KindUnitCreated {
			t.Errorf("events = %+v", evs)
		}
		if got := sigs.last(t).Unit; got.Key != "COV-42" || got.Unit != string(a.ID) {
			t.Errorf("signal = %+v", got)
		}
		if got, ok := m.Unit(a.ID); !ok || !reflect.DeepEqual(got, a) {
			t.Errorf("Unit = %+v, want %+v", got, a)
		}
		b, err := m.Create(ctx, prj, UnitFields{Title: "Second", Parent: a.ID, Blockers: []ident.ID{imported.ID}}, "")
		if err != nil || b.UnitKey != "COV-43" {
			t.Fatalf("second: %+v, %v", b, err)
		}
		if got, ok := m.UnitByKey("COV-43"); !ok || got.ID != b.ID {
			t.Errorf("UnitByKey(COV-43) = %v, %v", got.ID, ok)
		}
		for name, f := range map[string]UnitFields{
			"owner":    {Title: "x", Owner: "user:zed"},
			"parent":   {Title: "x", Parent: "wrk_none"},
			"title":    {},
			"lane":     {Title: "x", Lane: "sometimes"},
			"priority": {Title: "x", Priority: 9},
		} {
			if _, err := m.Create(ctx, prj, f, ""); !errors.Is(err, ErrUnitRefused) {
				t.Errorf("create with bad %s: err = %v, want refused", name, err)
			}
		}
		if _, err := m.Create(ctx, m.newProject(t), UnitFields{Title: "x"}, ""); !errors.Is(err, ErrUnitRefused) {
			t.Errorf("a project with no key prefix: err = %v, want refused", err)
		}
		if len(m.List(UnitFilter{Project: prj})) != 4 {
			t.Errorf("a refused creation made a unit")
		}
		// The numbers go on from the highest, after a gap.
		if c, err := m.Create(ctx, aet, UnitFields{Title: "x"}, ""); err != nil || c.UnitKey != "AET-100" {
			t.Errorf("AET key = %q, %v; want AET-100", c.UnitKey, err)
		}
	})

	t.Run("an append to a unit of Jam's own is checked", func(t *testing.T) {
		m, prj, _ := fixture(t, nil)
		a, err := m.Create(ctx, prj, UnitFields{Title: "First"}, "")
		if err != nil {
			t.Fatal(err)
		}
		b, err := m.Create(ctx, prj, UnitFields{Title: "Second", Parent: a.ID}, "")
		if err != nil {
			t.Fatal(err)
		}
		// A's parent can't become its child B: a cycle. Nothing is appended.
		if _, err := m.Append(ctx, a.ID, jamEv(UnitEditedData{Title: ptrTo("ok")}), jamEv(UnitEditedData{Parent: ptrTo(b.ID)})); !errors.Is(err, ErrUnitRefused) {
			t.Errorf("cycle: err = %v, want refused", err)
		}
		if got, _ := m.Unit(a.ID); got.Seq != 1 || got.Title != "First" {
			t.Errorf("a refused append changed the unit: %+v", got)
		}
		if _, err := m.Append(ctx, a.ID, jamEv(StatusMovedData{Status: UnitReady})); !errors.Is(err, ErrUnitRefused) {
			t.Errorf("move to ready: err = %v, want refused", err)
		}
		st, err := m.Append(ctx, b.ID, jamEv(StatusMovedData{Status: UnitTodo, From: UnitBacklog}), jamEv(UnitEditedData{Lane: ptrTo(LaneAutonomous), Owner: ptrTo("user:ann")}))
		if err != nil || st.Status != UnitTodo || st.Lane != LaneAutonomous || st.Owner != "user:ann" || st.Seq != 3 {
			t.Errorf("move and edit: %+v, %v", st, err)
		}
		if got, _ := m.Unit(b.ID); !reflect.DeepEqual(got, st) {
			t.Errorf("Unit = %+v, want %+v", got, st)
		}
		if _, err := m.Append(ctx, a.ID, jamEv(UnitCutoverData{Key: "COV-1", Status: UnitTodo})); !errors.Is(err, ErrUnitRefused) {
			t.Errorf("cutover of a unit of Jam's own: err = %v, want refused", err)
		}
	})

	t.Run("two creations at once mint two keys", func(t *testing.T) {
		m, prj, _ := fixture(t, nil)
		const n = 8
		keys := make([]string, n)
		errs := make([]error, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				u, err := m.Create(ctx, prj, UnitFields{Title: fmt.Sprintf("unit %d", i)}, "")
				keys[i], errs[i] = u.UnitKey, err
			}()
		}
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		slices.Sort(keys)
		want := []string{"COV-1", "COV-2", "COV-3", "COV-4", "COV-5", "COV-6", "COV-7", "COV-8"}
		if !slices.Equal(keys, want) {
			t.Errorf("keys = %v, want %v", keys, want)
		}
	})

	t.Run("creations at once in two projects of one prefix mint distinct keys", func(t *testing.T) {
		m, prj, aet := fixture(t, nil)
		m.KeyPrefixes(func(ident.ID) (string, bool) { return "COV", true })
		const n = 16
		keys := make([]string, n)
		errs := make([]error, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				p := prj
				if i%2 == 1 {
					p = aet
				}
				u, err := m.Create(ctx, p, UnitFields{Title: fmt.Sprintf("unit %d", i)}, "")
				keys[i], errs[i] = u.UnitKey, err
			}()
		}
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		slices.Sort(keys)
		if keys = slices.Compact(keys); len(keys) != n {
			t.Errorf("keys = %v, want %d distinct", keys, n)
		}
	})

	t.Run("UnitByKey finds a unit by its key or an alias", func(t *testing.T) {
		m, prj, _ := fixture(t, nil)
		u, err := m.CreateRef(ctx, prj, &UnitRef{Connection: "linear", Key: "COV-9", Issue: "uuid-9"}, false)
		if err != nil {
			t.Fatal(err)
		}
		// A tracker-backed unit's key is its issue's.
		if got, ok := m.UnitByKey("COV-9"); !ok || got.ID != u.ID {
			t.Errorf("UnitByKey(COV-9) = %s, %v", got.ID, ok)
		}
		// The issue moves teams: its old key is an alias.
		if _, err := m.Append(ctx, u.ID, NewUnitEvent("linear", minute(1), IssueObservedData{Updated: minute(1), Key: ptrTo("AET-3")})); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"AET-3", "COV-9"} {
			if got, ok := m.UnitByKey(key); !ok || got.ID != u.ID || got.Key() != "AET-3" {
				t.Errorf("UnitByKey(%s) = %s %s, %v", key, got.ID, got.Key(), ok)
			}
		}
		if _, ok := m.UnitByKey("COV-10"); ok {
			t.Errorf("UnitByKey found a key no unit holds")
		}
		// The numbers go on from the alias, and no unit takes it.
		next, err := m.Create(ctx, prj, UnitFields{Title: "x"}, "")
		if err != nil || next.UnitKey != "COV-10" {
			t.Errorf("minted %q, %v; want COV-10, after the alias COV-9", next.UnitKey, err)
		}
		other, err := m.CreateRef(ctx, prj, &UnitRef{Connection: "linear", Key: "COV-1", Issue: "uuid-1"}, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Append(ctx, other.ID, jamEv(UnitCutoverData{Key: "COV-9", Status: UnitTodo})); !errors.Is(err, ErrUnitRefTaken) {
			t.Errorf("a cutover to the alias: err = %v, want taken", err)
		}
		if _, err := m.Append(ctx, other.ID, jamEv(UnitCutoverData{Key: "COV-10", Status: UnitTodo})); !errors.Is(err, ErrUnitRefTaken) {
			t.Errorf("a cutover to a unit's key: err = %v, want taken", err)
		}
	})

	t.Run("one issue key on two connections", func(t *testing.T) {
		m, prj, _ := fixture(t, nil)
		a, err := m.CreateRef(ctx, prj, &UnitRef{Connection: "linear-a", Key: "COV-5", Issue: "a-5"}, false)
		if err != nil {
			t.Fatal(err)
		}
		b, err := m.CreateRef(ctx, prj, &UnitRef{Connection: "linear-b", Key: "COV-5", Issue: "b-5"}, false)
		if err != nil {
			t.Fatal(err)
		}
		if a.ID == b.ID {
			t.Fatal("one unit for two connections' issues")
		}
		if got, ok := m.UnitByKey("COV-5"); !ok || got.ID != a.ID {
			t.Errorf("UnitByKey(COV-5) = %s, %v; want the earlier unit", got.ID, ok)
		}
		if got, ok := m.UnitByRef("linear-b", "COV-5"); !ok || got.ID != b.ID {
			t.Errorf("UnitByRef(linear-b) = %s, %v", got.ID, ok)
		}
		if next, err := m.Create(ctx, prj, UnitFields{Title: "x"}, ""); err != nil || next.UnitKey != "COV-6" {
			t.Errorf("next key = %q, %v", next.UnitKey, err)
		}
	})

	t.Run("a cutover", func(t *testing.T) {
		m, prj, _ := fixture(t, nil)
		u, err := m.CreateRef(ctx, prj, &UnitRef{Connection: "linear", Key: "COV-5", Issue: "uuid-5"}, false)
		if err != nil {
			t.Fatal(err)
		}
		other, err := m.CreateRef(ctx, prj, &UnitRef{Connection: "linear", Key: "COV-2", Issue: "uuid-2"}, false)
		if err != nil {
			t.Fatal(err)
		}
		ready := UnitReady
		if _, err := m.Append(ctx, u.ID, NewUnitEvent("linear", minute(1), IssueObservedData{Updated: minute(1), Status: &ready, Labels: &[]string{"dispatch:go"}})); err != nil {
			t.Fatal(err)
		}
		for _, id := range []ident.ID{u.ID, other.ID} {
			if _, err := m.Append(ctx, id, jamEv(UnitClaimedData{Session: "ses_a", Role: "coder"})); err != nil {
				t.Fatal(err)
			}
		}
		if got := m.OutboxCounts("linear"); got.Pending != 2 {
			t.Fatalf("before: %+v, want 2 pending", got)
		}
		cur, _ := m.Unit(u.ID)
		cut := NewUnitEvent(UnitSourceJam, time.Time{}, CutoverOf(cur, LabelPrefixes{}, nil, nil, ""))
		st, err := m.Append(ctx, u.ID, cut)
		if err != nil {
			t.Fatal(err)
		}
		if !st.Own() || st.Status != UnitInProgress || st.Lane != LaneAutonomous || st.Imported == nil || st.UnitKey != "COV-5" {
			t.Fatalf("after cutover: %+v", st)
		}
		if again, err := m.Append(ctx, u.ID, cut); err != nil || again.Seq != st.Seq {
			t.Errorf("a second cutover appended: seq %d, %v", again.Seq, err)
		}
		// Its open outbox rows are dropped; the other unit's stay.
		if got := m.OutboxCounts("linear"); got.Pending != 1 || got.Failed != 1 {
			t.Errorf("after: %+v, want 1 pending (COV-2's), 1 failed", got)
		}
		if rows := m.OutboxRows(u.ID); len(rows) != 1 || rows[0].FailedAt.IsZero() || rows[0].Error == "" {
			t.Errorf("COV-5's rows = %+v, want one failed with a reason", rows)
		}
		if got, ok := m.UnitByKey("COV-5"); !ok || got.ID != u.ID {
			t.Errorf("UnitByKey: %v", ok)
		}
		// Units still on the tracker find it by its imported issue, but no
		// tracker event applies to it.
		if got, ok := m.UnitByRef("linear", "COV-5"); !ok || got.ID != u.ID {
			t.Errorf("UnitByRef after cutover: %v", ok)
		}
		if got, ok := m.UnitByIssue("linear", "uuid-5"); !ok || got.ID != u.ID {
			t.Errorf("UnitByIssue after cutover: %v", ok)
		}
		if got := m.List(UnitFilter{Connection: "linear"}); len(got) != 1 || got[0].ID != other.ID {
			t.Errorf("List by connection = %d units, want COV-2 alone", len(got))
		}
		if _, err := m.Append(ctx, u.ID, NewUnitEvent("linear", minute(2), IssueObservedData{Updated: minute(2), Status: &ready})); !errors.Is(err, ErrUnitRefused) {
			t.Errorf("issue.observed after the cutover: err = %v, want refused", err)
		}
		rows := len(m.OutboxRows(u.ID))
		if _, err := m.Append(ctx, u.ID, jamEv(UnitReportedData{State: ReportInReview, Session: "ses_a"})); err != nil {
			t.Fatal(err)
		}
		if got := len(m.OutboxRows(u.ID)); got != rows {
			t.Errorf("a report after the cutover added %d outbox rows", got-rows)
		}
		// Its imported issue is its own: CreateRef with it gives the unit back.
		for _, ref := range []UnitRef{{Connection: "linear", Key: "COV-5"}, {Connection: "linear", Key: "COV-500", Issue: "uuid-5"}} {
			if got, err := m.CreateRef(ctx, prj, &ref, false); err != nil || got.ID != u.ID {
				t.Errorf("CreateRef(%v) = %s, %v; want the cut-over unit", ref, got.ID, err)
			}
		}
		if n := len(m.List(UnitFilter{})); n != 2 {
			t.Errorf("CreateRef made a unit with the cut-over key: %d units", n)
		}
		if next, err := m.Create(ctx, prj, UnitFields{Title: "x"}, ""); err != nil || next.UnitKey != "COV-6" {
			t.Errorf("next key: %q, %v", next.UnitKey, err)
		}
	})

	t.Run("a settled outbox row stays settled", func(t *testing.T) {
		m, prj, _ := fixture(t, nil)
		u, err := m.CreateRef(ctx, prj, &UnitRef{Connection: "linear", Key: "COV-5", Issue: "uuid-5"}, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Append(ctx, u.ID, jamEv(UnitClaimedData{Session: "ses_a", Role: "coder"})); err != nil {
			t.Fatal(err)
		}
		held := m.OutboxOpen("linear")
		if len(held) != 1 {
			t.Fatalf("open rows = %+v", held)
		}
		cur, _ := m.Unit(u.ID)
		if _, err := m.Append(ctx, u.ID, jamEv(CutoverOf(cur, LabelPrefixes{}, nil, nil, ""))); err != nil {
			t.Fatal(err)
		}
		// An outbox pass that held a copy of the row can't bring it back.
		row := held[0]
		row.Attempts, row.Error = 1, "try again"
		if err := m.UpdateOutboxRow(ctx, row); err != nil {
			t.Fatal(err)
		}
		if got := m.OutboxRows(u.ID); len(got) != 1 || got[0].FailedAt.IsZero() || got[0].Attempts != 0 {
			t.Errorf("rows = %+v, want the dropped row as it was", got)
		}
	})

	t.Run("List by lane, parent, owner, labels and page", func(t *testing.T) {
		m, prj, _ := fixture(t, nil)
		top, err := m.Create(ctx, prj, UnitFields{Title: "top", Labels: []string{"idea"}}, "")
		if err != nil {
			t.Fatal(err)
		}
		a, err := m.Create(ctx, prj, UnitFields{Title: "a", Parent: top.ID, Lane: LaneAutonomous, Owner: "user:ann", Labels: []string{"page:x", "idea"}, Pages: []string{"p1", "p2"}}, "")
		if err != nil {
			t.Fatal(err)
		}
		b, err := m.Create(ctx, prj, UnitFields{Title: "b", Parent: top.ID, Lane: LaneAttended, Labels: []string{"page:x"}}, "")
		if err != nil {
			t.Fatal(err)
		}
		keys := func(f UnitFilter) []string {
			var out []string
			for _, u := range m.List(f) {
				out = append(out, u.UnitKey)
			}
			return out
		}
		none, auto := UnitLane(""), LaneAutonomous
		for name, c := range map[string]struct {
			f    UnitFilter
			want []string
		}{
			"lane":         {UnitFilter{Lane: &auto}, []string{a.UnitKey}},
			"no lane":      {UnitFilter{Lane: &none}, []string{top.UnitKey}},
			"parent":       {UnitFilter{Parent: top.ID}, []string{a.UnitKey, b.UnitKey}},
			"owner":        {UnitFilter{Owner: "user:ann"}, []string{a.UnitKey}},
			"a label":      {UnitFilter{Labels: []string{"idea"}}, []string{top.UnitKey, a.UnitKey}},
			"every label":  {UnitFilter{Labels: []string{"idea", "page:x"}}, []string{a.UnitKey}},
			"all together": {UnitFilter{Project: prj, Parent: top.ID, Labels: []string{"page:x"}, Statuses: []UnitStatus{UnitBacklog}}, []string{a.UnitKey, b.UnitKey}},
			"none":         {UnitFilter{Owner: "user:zed"}, nil},
			"page":         {UnitFilter{Page: "p2"}, []string{a.UnitKey}},
			"no such page": {UnitFilter{Page: "p9"}, nil},
		} {
			if got := keys(c.f); !slices.Equal(got, c.want) {
				t.Errorf("%s: %v, want %v", name, got, c.want)
			}
		}
		// An edit moves a unit between them.
		if _, err := m.Append(ctx, b.ID, jamEv(UnitEditedData{Lane: &auto, Owner: ptrTo("user:ann"), Parent: ptrTo(ident.ID(""))})); err != nil {
			t.Fatal(err)
		}
		if got := keys(UnitFilter{Lane: &auto, Owner: "user:ann"}); !slices.Equal(got, []string{a.UnitKey, b.UnitKey}) {
			t.Errorf("after the edit, lane and owner: %v", got)
		}
		if got := keys(UnitFilter{Parent: top.ID}); !slices.Equal(got, []string{a.UnitKey}) {
			t.Errorf("after the edit, parent: %v", got)
		}
		if _, err := m.Append(ctx, b.ID, jamEv(UnitEditedData{Pages: &[]string{"p2"}})); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Append(ctx, a.ID, jamEv(UnitEditedData{Pages: &[]string{"p1"}})); err != nil {
			t.Fatal(err)
		}
		if got := keys(UnitFilter{Page: "p2"}); !slices.Equal(got, []string{b.UnitKey}) {
			t.Errorf("after the edits, page: %v", got)
		}
		if got, _ := m.Unit(a.ID); !slices.Equal(got.Pages, []string{"p1"}) {
			t.Errorf("a's pages = %v, want [p1]", got.Pages)
		}
	})
}
