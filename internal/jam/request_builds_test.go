package jam

import (
	"context"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/aethons-tools/cove/internal/signal"
)

// buildsRig is project acme's units and books, on the block model: COV-10
// and COV-30 are approved requests that Check finds ready, COV-20 a proposed
// one, and COV-40 a draft.
type buildsRig struct {
	t     *testing.T
	units *MemUnitStore
	books *books.Mem
	b     *RequestBuilds
}

const buildsProject ident.ID = "prj_acme"

// newBareBuildsRig is a buildsRig whose project holds no requests yet.
func newBareBuildsRig(t *testing.T, pub UnitPublisher) *buildsRig {
	t.Helper()
	rig := &buildsRig{t: t, units: NewMemUnitStore(pub, nil), books: books.NewMem(anchors.StripMarks)}
	rig.b = &RequestBuilds{Units: rig.units, Books: ModelRequests{Trees: rig.books}, Settle: time.Millisecond}
	return rig
}

// switchTo puts the project on the block model, holding reqs.
func (rig *buildsRig) switchTo(reqs ...books.TreeRequest) {
	rig.t.Helper()
	pg, probs := tree.FromMarkdown("help", "start.md", "# Start\n\nHello.\n", &tree.Counter{}, nil)
	if pg == nil || len(probs) > 0 {
		rig.t.Fatalf("FromMarkdown: %v", probs)
	}
	pg.Label = "help/start"
	bk := []books.TreeBook{{Folder: "help", Name: "help", Title: "Help", Label: "help/", Nav: []books.NavEntry{{Page: pg.ID, Title: "Start"}}}}
	if _, err := rig.books.Replace(context.Background(), string(buildsProject), books.Set{Commit: "c1"}); err != nil {
		rig.t.Fatal(err)
	}
	if err := rig.books.SwitchToTree(context.Background(), string(buildsProject), bk, []tree.Page{*pg}, nil, reqs); err != nil {
		rig.t.Fatal(err)
	}
}

// treeRequest is a request with id in state, checked as st.
func treeRequest(id string, state books.State, st *status.Request) books.TreeRequest {
	return books.TreeRequest{ID: id, Title: id, Changelog: id, State: state, Version: 1, Check: st}
}

func newBuildsRig(t *testing.T, pub UnitPublisher) *buildsRig {
	t.Helper()
	rig := newBareBuildsRig(t, pub)
	rig.switchTo(
		treeRequest("COV-10", books.Approved, &status.Request{Ready: true}),
		treeRequest("COV-20", books.Proposed, &status.Request{Ready: true}),
		treeRequest("COV-30", books.Approved, &status.Request{Ready: true}),
		treeRequest("COV-40", books.Draft, nil),
	)
	return rig
}

// unit is a unit of acme with key, its parent the unit parent ("" for
// none), in status.
func (rig *buildsRig) unit(key string, parent ident.ID, status UnitStatus) UnitState {
	rig.t.Helper()
	return rig.unitIn(buildsProject, key, parent, status)
}

// unitIn is unit, in project.
func (rig *buildsRig) unitIn(project ident.ID, key string, parent ident.ID, status UnitStatus) UnitState {
	rig.t.Helper()
	ctx := context.Background()
	u, err := rig.units.CreateRef(ctx, project, &UnitRef{Connection: "linear", Key: key}, false)
	if err != nil {
		rig.t.Fatal(err)
	}
	d := IssueObservedData{Updated: time.Now(), Status: &status}
	if parent != "" {
		d.Parent = &parent
	}
	if u, err = rig.units.Append(ctx, u.ID, NewUnitEvent("linear", time.Now(), d)); err != nil {
		rig.t.Fatal(err)
	}
	return u
}

func (rig *buildsRig) state(id string) books.State {
	rig.t.Helper()
	rq, err := rig.books.TreeRequest(context.Background(), string(buildsProject), id)
	if err != nil {
		rig.t.Fatal(err)
	}
	return rq.State
}

// The first unit under an approved request's parent to start moves the
// request to building; a unit under an unapproved one, or one not started,
// moves nothing.
func TestRequestBuildsStarted(t *testing.T) {
	rig := newBuildsRig(t, nil)
	ctx := context.Background()
	p10 := rig.unit("COV-10", "", UnitBacklog)
	p20 := rig.unit("COV-20", "", UnitBacklog)
	p30 := rig.unit("COV-30", "", UnitBacklog)
	p40 := rig.unit("COV-40", "", UnitBacklog)

	for _, tc := range []struct {
		name string
		u    UnitState
		want bool
	}{
		{"ready, not started", rig.unit("COV-11", p10.ID, UnitReady), false},
		{"the parent itself", rig.unit("COV-12", "", UnitInProgress), false},
		{"under a proposed request", rig.unit("COV-21", p20.ID, UnitInProgress), false},
		{"under a draft", rig.unit("COV-41", p40.ID, UnitInProgress), false},
		{"in progress", rig.unit("COV-13", p10.ID, UnitInProgress), true},
		{"a second unit, once building", rig.unit("COV-14", p10.ID, UnitInProgress), false},
		{"in review", rig.unit("COV-31", p30.ID, UnitInReview), true},
	} {
		if got, err := rig.b.Started(ctx, tc.u); err != nil || got != tc.want {
			t.Errorf("%s: Started = %v, %v; want %v", tc.name, got, err, tc.want)
		}
	}
	for id, want := range map[string]books.State{"COV-10": books.Building, "COV-20": books.Proposed, "COV-30": books.Building, "COV-40": books.Draft} {
		if got := rig.state(id); got != want {
			t.Errorf("%s is %s; want %s", id, got, want)
		}
	}
}

// A unit in another project from its parent moves the request in the
// parent's project.
func TestRequestBuildsStartedOtherProject(t *testing.T) {
	rig := newBuildsRig(t, nil)
	p10 := rig.unit("COV-10", "", UnitBacklog)
	u := rig.unitIn("prj_other", "OTH-1", p10.ID, UnitInProgress)
	if got, err := rig.b.Started(context.Background(), u); err != nil || !got {
		t.Errorf("Started = %v, %v; want true", got, err)
	}
	if got := rig.state("COV-10"); got != books.Building {
		t.Errorf("COV-10 is %s; want building", got)
	}
}

// StartedUnder moves an approved request for a unit under its parent that
// is already in progress, and leaves one whose units haven't started.
func TestRequestBuildsStartedUnder(t *testing.T) {
	rig := newBuildsRig(t, nil)
	ctx := context.Background()
	p10 := rig.unit("COV-10", "", UnitBacklog)
	p30 := rig.unit("COV-30", "", UnitBacklog)
	rig.unit("COV-11", p10.ID, UnitReady)
	rig.unitIn("prj_other", "OTH-1", p10.ID, UnitInReview)
	rig.unit("COV-31", p30.ID, UnitReady)
	rig.unit("COV-32", "", UnitInProgress)
	for _, p := range []UnitState{p10, p30} {
		if err := rig.b.StartedUnder(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]books.State{"COV-10": books.Building, "COV-30": books.Approved} {
		if got := rig.state(id); got != want {
			t.Errorf("%s is %s; want %s", id, got, want)
		}
	}
}

// unitBus is a signal.Bus that hands each signal published to its one
// subscriber.
type unitBus struct{ ch chan signal.Signal }

func (b *unitBus) Publish(s signal.Signal) {
	select {
	case b.ch <- s:
	default:
	}
}

func (b *unitBus) Subscribe(signal.Filter) (<-chan signal.Signal, func()) {
	return b.ch, func() {}
}

// Follow moves a request whose unit was in progress before it started, and
// one whose unit starts after, on its signal.
func TestRequestBuildsFollow(t *testing.T) {
	bus := &unitBus{ch: make(chan signal.Signal, 64)}
	rig := newBuildsRig(t, bus)
	p10 := rig.unit("COV-10", "", UnitBacklog)
	p30 := rig.unit("COV-30", "", UnitBacklog)
	rig.unit("COV-11", p10.ID, UnitInProgress) // before Follow
	later := rig.unit("COV-31", p30.ID, UnitReady)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rig.b.Follow(ctx, bus)
	waitState(t, rig, "COV-10", books.Building)
	if got := rig.state("COV-30"); got != books.Approved {
		t.Fatalf("COV-30 is %s before its unit started; want approved", got)
	}

	if _, err := rig.units.Append(ctx, later.ID, NewUnitEvent(UnitSourceJam, time.Now(), UnitClaimedData{Session: "ses_1", Role: "coder"})); err != nil {
		t.Fatal(err)
	}
	waitState(t, rig, "COV-30", books.Building)
}

func waitState(t *testing.T, rig *buildsRig, id string, want books.State) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for rig.state(id) != want {
		if time.Now().After(deadline) {
			t.Fatalf("%s is %s; want %s", id, rig.state(id), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Started moves the request only once it holds the request's project's
// books lock, so it doesn't land between another writer's read and write.
func TestRequestBuildsStartedWaitsOnTheBooksLock(t *testing.T) {
	rig := newBuildsRig(t, nil)
	ctx := context.Background()
	rig.b.Locks = &BooksLocks{}
	p10 := rig.unit("COV-10", "", UnitBacklog)
	u := rig.unit("COV-11", p10.ID, UnitInProgress)
	unlock, err := rig.b.Locks.Lock(ctx, string(buildsProject))
	if err != nil {
		t.Fatal(err)
	}
	moved := make(chan bool, 1)
	go func() {
		ok, err := rig.b.Started(ctx, u)
		if err != nil {
			t.Error(err)
		}
		moved <- ok
	}()
	select {
	case <-moved:
		t.Fatal("Started moved the request while another writer held the project's books lock")
	case <-time.After(lockWait):
	}
	if got := rig.state("COV-10"); got != books.Approved {
		t.Fatalf("COV-10 is %s while the lock is held; want approved", got)
	}
	unlock()
	select {
	case ok := <-moved:
		if !ok {
			t.Error("Started = false once the lock was let go; want it to move the request")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Started didn't return once the lock was let go")
	}
	if got := rig.state("COV-10"); got != books.Building {
		t.Errorf("COV-10 is %s; want building", got)
	}
}

// treeBuildsRig is a buildsRig holding approved requests COV-10 (no Check
// problem), COV-20 (one Check error), COV-30 (one dead link), COV-40 (a
// Check that is nothing but ready) and COV-50 (no Check).
func treeBuildsRig(t *testing.T) *buildsRig {
	t.Helper()
	rig := newBareBuildsRig(t, nil)
	rig.switchTo(
		treeRequest("COV-10", books.Approved, &status.Request{Ready: true}),
		treeRequest("COV-20", books.Approved, &status.Request{Errors: 1}),
		treeRequest("COV-30", books.Approved, &status.Request{DeadLinks: []string{"page:p999"}}),
		treeRequest("COV-40", books.Approved, &status.Request{Ready: true}),
		treeRequest("COV-50", books.Approved, nil),
	)
	return rig
}

// An approved spec with a Check error or a dead link, or with no Check, waits
// for it; with neither it moves to building.
func TestTreeBuildGatedOnCheck(t *testing.T) {
	rig := treeBuildsRig(t)
	ctx := context.Background()
	for _, tc := range []struct {
		spec string
		want bool
		then books.State
	}{
		{"COV-20", false, books.Approved},
		{"COV-30", false, books.Approved},
		{"COV-40", true, books.Building},
		{"COV-50", false, books.Approved},
	} {
		parent := rig.unit(tc.spec, "", UnitBacklog)
		u := rig.unit(tc.spec+"1", parent.ID, UnitInProgress)
		if got, err := rig.b.Started(ctx, u); err != nil || got != tc.want {
			t.Errorf("%s: Started = %v, %v; want %v", tc.spec, got, err, tc.want)
		}
		if got := rig.state(tc.spec); got != tc.then {
			t.Errorf("%s is %s; want %s", tc.spec, got, tc.then)
		}
	}
}
