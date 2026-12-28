package unitsync

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/aethons-tools/cove/internal/tracker"
)

func TestImportCreatesUnitsAndPersistsCursor(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	r.fake.put(issue("AET-1", "AET", 1))
	r.fake.put(issue("AET-2", "AET", 2))
	r.importOnce()

	st := r.unit("AET-1")
	if st.Project != projP || st.Reference || st.Status != jam.UnitReady || st.Title != "Title of AET-1" || st.Ref.Issue != "id-AET-1" {
		t.Fatalf("AET-1's unit = %+v", st)
	}
	if got, _ := r.cursors.Cursor(context.Background(), conn); !got.Updated.Equal(t0.Add(2 * time.Minute)) {
		t.Errorf("cursor = %v, want the latest updated read", got.Updated)
	}
	ev := r.units.Events(st.ID, 1, 0)[0]
	if ev.ID != jam.ObservedEventID(conn, "id-AET-1", t0.Add(time.Minute)) || ev.Source != conn {
		t.Errorf("observation id %q source %q", ev.ID, ev.Source)
	}
}

func TestImportAppendsOnlyChangedFields(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	is := issue("AET-1", "AET", 1)
	r.fake.put(is)
	r.importOnce()
	id := r.unit("AET-1").ID
	seq := r.unit("AET-1").Seq

	// A comment bumps updated alone: nothing is appended, but the cursor moves.
	is.Updated = t0.Add(5 * time.Minute)
	r.fake.put(is)
	r.importOnce()
	if got := r.kinds(id, seq); len(got) != 0 {
		t.Fatalf("an updated-only change appended %v", got)
	}
	if got, _ := r.cursors.Cursor(context.Background(), conn); !got.Updated.Equal(is.Updated) {
		t.Errorf("cursor = %v, want %v even when nothing was appended", got.Updated, is.Updated)
	}

	// A title change carries the title, and no status.
	is.Title, is.Updated = "New title", t0.Add(6*time.Minute)
	r.fake.put(is)
	r.importOnce()
	evs := r.units.Events(id, seq, 0)
	if len(evs) != 1 {
		t.Fatalf("events = %v, want one observation", r.kinds(id, seq))
	}
	d := evs[0].Data.(jam.IssueObservedData)
	if d.Title == nil || *d.Title != "New title" || d.Status != nil || d.Key != nil || d.Labels != nil {
		t.Errorf("observation = %+v, want only the title", d)
	}

	// Reading the same issue again appends nothing.
	if err := r.cursors.SetCursor(context.Background(), conn, tracker.Cursor{}); err != nil {
		t.Fatal(err)
	}
	seq = r.unit("AET-1").Seq
	r.importOnce()
	if got := r.kinds(id, seq); len(got) != 0 {
		t.Errorf("a re-read appended %v", got)
	}
}

func TestImportKeepsJamsMoveWhenStatusUnchanged(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	is := issue("AET-1", "AET", 1)
	r.fake.put(is)
	r.importOnce()
	st := r.unit("AET-1")
	ctx := context.Background()
	if _, err := r.units.Append(ctx, st.ID, jam.NewUnitEvent(jam.UnitSourceJam, t0, jam.UnitClaimedData{Session: "ses_1", Role: "coder"})); err != nil {
		t.Fatal(err)
	}
	// The tracker still says ready, and someone edits the body.
	is.Body, is.Updated = "more detail", t0.Add(3*time.Minute)
	r.fake.put(is)
	r.importOnce()
	if got := r.unit("AET-1"); got.Status != jam.UnitInProgress || got.Body != "more detail" {
		t.Errorf("status %q body %q: a read with an unchanged status must not undo Jam's move", got.Status, got.Body)
	}
}

func TestImportBlockers(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	// AET-10 was done long ago and Linear archived it; OPS-3 is in no scope;
	// GONE-1 the token can't read.
	done := issue("AET-10", "AET", 0)
	done.Status, done.DoneAt = status.RoleDone, t0.Add(-90*24*time.Hour)
	r.fake.put(done)
	r.fake.archived["AET-10"] = true
	r.fake.put(issue("OPS-3", "OPS", 0))
	blocked := issue("AET-50", "AET", 5)
	blocked.Blockers = []string{"AET-10", "OPS-3", "GONE-1"}
	blocked.Held = true
	r.fake.put(blocked)
	r.importOnce()

	if calls := r.fake.takeCalls(); !slices.Contains(calls, "issues:AET-10,OPS-3,GONE-1,archived") {
		t.Errorf("calls = %v, want the blockers read with archived issues included", calls)
	}
	aet10, ops3, gone1 := r.unit("AET-10"), r.unit("OPS-3"), r.unit("GONE-1")
	if aet10.Project != projP || aet10.Reference || aet10.Status != jam.UnitDone || !jam.BlockerSatisfied(aet10, false) {
		t.Errorf("archived in-scope blocker = %+v, want a done unit of P that satisfies", aet10)
	}
	if ops3.Project != "" || !ops3.Reference || ops3.Gone != "" {
		t.Errorf("out-of-scope blocker = %+v, want a reference unit", ops3)
	}
	if !gone1.Reference || gone1.Status != jam.UnitUnmapped || gone1.Title != "GONE-1" {
		t.Errorf("unreadable blocker = %+v, want an unmapped reference unit titled by its key", gone1)
	}
	st := r.unit("AET-50")
	if want := []ident.ID{aet10.ID, ops3.ID, gone1.ID}; !slices.Equal(st.Blockers, want) {
		t.Errorf("blockers = %v, want %v", st.Blockers, want)
	}
	if !st.Held {
		t.Error("an issue with more relations than read must be held")
	}

	// Observing AET-50 again refreshes its reference blockers, and only those.
	blocked.Title, blocked.Updated = "edited", t0.Add(7*time.Minute)
	r.fake.put(blocked)
	r.importOnce()
	if calls := r.fake.takeCalls(); !slices.Equal(calls, []string{"changes", "issues:OPS-3,GONE-1,archived"}) {
		t.Errorf("calls = %v, want the reference blockers refreshed", calls)
	}
}

func TestImportTrashedBlockerGetsDeletedUnit(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	trashed := issue("AET-9", "AET", 0)
	trashed.Trashed = true
	r.fake.put(trashed)
	blocked := issue("AET-50", "AET", 5)
	blocked.Blockers = []string{"AET-9"}
	r.fake.put(blocked)
	r.importOnce()
	if st := r.unit("AET-9"); st.Gone != jam.GoneDeleted || jam.BlockerSatisfied(st, true) {
		t.Errorf("trashed blocker = %+v, want a unit gone as deleted", st)
	}
}

func TestImportBlockerCycleEnds(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	a, b := issue("OPS-1", "OPS", 0), issue("OPS-2", "OPS", 0)
	a.Blockers, b.Blockers = []string{"OPS-2"}, []string{"OPS-1"}
	r.fake.put(a)
	r.fake.put(b)
	c := issue("AET-1", "AET", 1)
	c.Blockers = []string{"OPS-1"}
	r.fake.put(c)
	r.importOnce()
	if got := r.unit("OPS-1").Blockers; len(got) != 1 || got[0] != r.unit("OPS-2").ID {
		t.Errorf("OPS-1 blockers = %v", got)
	}
}

func TestImportLinearTeamMove(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"}, Project{ID: projP2, Scope: "BLD"})
	r.fake.put(issue("AET-12", "AET", 1))
	r.importOnce()
	before := r.unit("AET-12")

	// AET-12 moves to team BLD, which P2 uses, and becomes BLD-3; its
	// Linear id stays.
	r.fake.rekey("AET-12", "BLD-3", "BLD")
	r.importOnce()
	st, ok := r.units.UnitByIssue(conn, "id-AET-12")
	if !ok || st.ID != before.ID {
		t.Fatalf("the moved issue made a second unit")
	}
	if st.Ref.Key != "BLD-3" || st.Project != projP2 {
		t.Errorf("unit after the move: key %q project %q, want BLD-3 in P2", st.Ref.Key, st.Project)
	}
	if got := r.kinds(st.ID, before.Seq); !slices.Equal(got, []jam.UnitEventKind{jam.KindUnitMoved, jam.KindIssueObserved}) {
		t.Errorf("events = %v, want the move at once with the observation", got)
	}
	if alias, ok := r.units.UnitByRef(conn, "AET-12"); !ok || alias.ID != st.ID {
		t.Error("the old key no longer finds the unit")
	}
	if n := len(r.units.List(jam.UnitFilter{Connection: conn})); n != 1 {
		t.Errorf("%d units, want 1", n)
	}
}

func TestImportFindsBackfilledUnitByPreviousKey(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	bf := r.backfill(projP, "AET-1")
	r.fake.put(issue("AET-1", "AET", 0))
	r.fake.rekey("AET-1", "AET-77", "AET")
	r.importOnce()
	st := r.unit("AET-77")
	if st.ID != bf.ID || st.Ref.Issue != "id-AET-1" {
		t.Errorf("unit = %s issue %q, want the backfilled %s given its tracker id", st.ID, st.Ref.Issue, bf.ID)
	}
}

func TestRunImportsOnNudgeAndPoll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t, Project{ID: projP, Scope: "AET"})
		r.eng.cfg.PollInterval = func() time.Duration { return time.Minute }
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		r.fake.put(issue("AET-1", "AET", 1))
		r.eng.Nudge()
		r.eng.Nudge() // a burst coalesces
		done := make(chan struct{})
		go func() { r.eng.Run(ctx); close(done) }()
		synctest.Wait()
		if calls := r.fake.takeCalls(); !slices.Equal(calls, []string{"snapshot", "changes"}) {
			t.Fatalf("calls = %v, want the start's resync, then one Changes read", calls)
		}
		if _, ok := r.units.UnitByRef(conn, "AET-1"); !ok {
			t.Fatal("no unit")
		}

		r.eng.Nudge()
		synctest.Wait()
		if calls := r.fake.takeCalls(); !slices.Equal(calls, []string{"changes"}) {
			t.Fatalf("nudge: calls = %v, want one Changes read", calls)
		}

		time.Sleep(time.Minute)
		synctest.Wait()
		if calls := r.fake.takeCalls(); !slices.Equal(calls, []string{"changes"}) {
			t.Fatalf("poll: calls = %v", calls)
		}

		r.eng.ScopeChanged()
		synctest.Wait()
		if calls := r.fake.takeCalls(); len(calls) == 0 || calls[0] != "snapshot" {
			t.Fatalf("scope change: calls = %v, want a resync", calls)
		}

		time.Sleep(DefaultResyncInterval - time.Second)
		synctest.Wait()
		if calls := r.fake.takeCalls(); !slices.Contains(calls, "snapshot") {
			t.Fatalf("resync interval: calls = %v, want a resync", calls)
		}
		cancel()
		<-done
	})
}

func TestImportBlockerNamedByIDBecomesReadable(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	// The token can't read AET-1's blocker, so the adapter names it by its id.
	blocked := issue("AET-1", "AET", 1)
	blocked.Blockers = []string{"id-OTH-9"}
	r.fake.put(blocked)
	r.importOnce()
	stand := r.unit("id-OTH-9")
	if !stand.Reference || stand.Status != jam.UnitUnmapped {
		t.Fatalf("stand-in = %+v, want an unmapped reference unit", stand)
	}

	// The token gains access: the relation names OTH-9, and AET-1's updated
	// doesn't move.
	r.fake.put(issue("OTH-9", "OTH", 0))
	blocked.Blockers = []string{"OTH-9"}
	r.fake.put(blocked)
	r.importOnce()
	st := r.unit("OTH-9")
	if st.ID != stand.ID || st.Ref.Issue != "id-OTH-9" || st.Gone != "" || st.Status != jam.UnitReady {
		t.Errorf("OTH-9's unit = %s issue %q gone %q status %q, want the stand-in %s, readable", st.ID, st.Ref.Issue, st.Gone, st.Status, stand.ID)
	}
	if got := r.unit("AET-1").Blockers; !slices.Equal(got, []ident.ID{stand.ID}) {
		t.Errorf("AET-1 blockers = %v, want [%s]", got, stand.ID)
	}
	if n := len(r.units.List(jam.UnitFilter{Connection: conn})); n != 2 {
		t.Errorf("%d units, want 2", n)
	}
	r.resync(false)
	if st := r.unit("OTH-9"); st.Gone != "" {
		t.Errorf("after a resync: gone %q", st.Gone)
	}
}

func TestImportSkipsIssuesNoProjectScopes(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	// The adapter reads team COV, which no project lists yet.
	r.fake.setScopes("AET", "COV")
	r.fake.put(issue("COV-1", "COV", 1))
	r.importOnce()
	r.resync(false)
	if _, ok := r.units.UnitByRef(conn, "COV-1"); ok {
		t.Error("an issue in no project's scope got a unit")
	}
}

func TestImportOutOfScopeBlockerReadEarlierInPass(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	// The adapter reads team COV, which no project lists; Changes returns
	// COV-1 before AET-2, which it blocks.
	r.fake.setScopes("AET", "COV")
	r.fake.put(issue("COV-1", "COV", 1))
	blocked := issue("AET-2", "AET", 2)
	blocked.Blockers = []string{"COV-1"}
	r.fake.put(blocked)
	r.importOnce()
	cov := r.unit("COV-1")
	if !cov.Reference {
		t.Errorf("COV-1 = %+v, want a reference unit", cov)
	}
	if got := r.unit("AET-2").Blockers; !slices.Equal(got, []ident.ID{cov.ID}) {
		t.Errorf("AET-2 blockers = %v, want [%s]", got, cov.ID)
	}
}

func TestImportBlockerNamedByIDOfExistingUnit(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	r.fake.put(issue("AET-9", "AET", 1))
	r.importOnce()
	aet9 := r.unit("AET-9")

	// The token can't read AET-9 any more, and a new dependent names it by
	// its id.
	r.fake.remove("AET-9")
	blocked := issue("AET-2", "AET", 2)
	blocked.Blockers = []string{"id-AET-9"}
	r.fake.put(blocked)
	r.importOnce()
	if got := r.unit("AET-2").Blockers; !slices.Equal(got, []ident.ID{aet9.ID}) {
		t.Errorf("AET-2 blockers = %v, want AET-9's unit %s", got, aet9.ID)
	}
	if _, ok := r.units.UnitByRef(conn, "id-AET-9"); ok {
		t.Error("a second unit was made for AET-9")
	}
}

func TestImportIssueReadWithoutItsIDKeepsTheUnits(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "acme/board"})
	is := issue("acme/board#3", "acme/board", 1)
	r.fake.put(is)
	r.importOnce()
	id := r.unit("acme/board#3").ID

	edited := is
	edited.ID, edited.Title, edited.Updated = "", "edited", is.Updated.Add(time.Minute)
	r.fake.put(edited)
	r.importOnce()
	st := r.unit("acme/board#3")
	if st.ID != id || st.Title != "edited" || st.Ref.Issue != is.ID || st.Observed.Issue != is.ID {
		t.Errorf("unit = %s title %q issue %q observed %q; want %s edited, its issue id kept", st.ID, st.Title, st.Ref.Issue, st.Observed.Issue, id)
	}
}

// A Keeps project keeps the units already in it, but is never where a
// moved or new unit lands: those go to a project that takes units in on
// the scope, else out of scope.
func TestImportKeepsProjectTakesNoUnitsIn(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"}, Project{ID: projP2, Scope: "BLD"})
	r.fake.put(issue("AET-1", "AET", 1))
	r.fake.put(issue("BLD-1", "BLD", 1))
	r.fake.put(issue("BLD-2", "BLD", 1))
	r.importOnce()

	// P keeps AET, and Q, after it, takes AET's units in.
	r.setProjects(Project{ID: projP, Scope: "AET", Keeps: true}, Project{ID: projQ, Scope: "AET"}, Project{ID: projP2, Scope: "BLD"})
	r.fake.put(issue("AET-2", "AET", 2))
	r.fake.rekey("BLD-1", "AET-3", "AET")
	r.importOnce()
	if st := r.unit("AET-1"); st.Project != projP || st.Gone != "" {
		t.Errorf("AET-1 = %+v, want it kept in P", st)
	}
	if st := r.unit("AET-2"); st.Project != projQ || st.Reference {
		t.Errorf("new AET-2 = %+v, want it in Q, not the Keeps P", st)
	}
	if st := r.unit("AET-3"); st.Project != projQ || st.Gone != "" {
		t.Errorf("moved AET-3 = %+v, want it moved to Q, not the Keeps P", st)
	}

	// P alone keeps AET: a new issue gets no unit, and a moved one goes out
	// of scope where it was.
	r.setProjects(Project{ID: projP, Scope: "AET", Keeps: true}, Project{ID: projP2, Scope: "BLD"})
	r.fake.put(issue("AET-4", "AET", 3))
	r.fake.rekey("BLD-2", "AET-5", "AET")
	r.importOnce()
	if st := r.unit("AET-1"); st.Project != projP || st.Gone != "" {
		t.Errorf("AET-1 = %+v, want it still kept in P", st)
	}
	if st, ok := r.units.UnitByRef(conn, "AET-4"); ok {
		t.Errorf("new AET-4 = %+v, want no unit, not one in the Keeps P", st)
	}
	if st := r.unit("AET-5"); st.Project != projP2 || st.Gone != jam.GoneOutOfScope {
		t.Errorf("moved AET-5 = %+v, want it out of scope in P2, not moved to the Keeps P", st)
	}
}

func TestImportParent(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	// AET-1 is read before its parent AET-9 (an older update), which still
	// gets its unit first; OPS-3 is in no scope and is only a blocker's
	// reference unit; AET-4's parent has no unit, and isn't read.
	r.fake.put(issue("OPS-3", "OPS", 0))
	child := issue("AET-1", "AET", 1)
	child.Parent = "AET-9"
	r.fake.put(child)
	r.fake.put(issue("AET-9", "AET", 2))
	out := issue("AET-2", "AET", 3)
	out.Parent, out.Blockers = "OPS-3", []string{"OPS-3"}
	r.fake.put(out)
	orphan := issue("AET-4", "AET", 4)
	orphan.Parent = "AET-77"
	r.fake.put(orphan)
	r.importOnce()

	parent := r.unit("AET-9")
	if got := r.unit("AET-1").Parent; got != parent.ID {
		t.Errorf("AET-1 parent = %q, want AET-9's unit %s", got, parent.ID)
	}
	if got := r.unit("OPS-3"); !got.Reference {
		t.Fatalf("OPS-3 = %+v, want a reference unit", got)
	}
	if got := r.unit("AET-2").Parent; got != "" {
		t.Errorf("AET-2 parent = %q, want none: its parent is out of scope", got)
	}
	if got := r.unit("AET-4").Parent; got != "" {
		t.Errorf("AET-4 parent = %q, want none: its parent has no unit", got)
	}
	if calls := r.fake.takeCalls(); slices.ContainsFunc(calls, func(c string) bool { return c != "changes" && c != "issues:OPS-3,archived" }) {
		t.Errorf("calls = %v, want no parent read", calls)
	}
	if got := r.unit("AET-9").Parent; got != "" {
		t.Errorf("AET-9 parent = %q, want none", got)
	}

	// The parent removed is observed as none.
	id, seq := r.unit("AET-1").ID, r.unit("AET-1").Seq
	child.Parent, child.Updated = "", t0.Add(10*time.Minute)
	r.fake.put(child)
	r.importOnce()
	evs := r.units.Events(id, seq, 0)
	if len(evs) != 1 {
		t.Fatalf("events = %v, want one observation", r.kinds(id, seq))
	}
	if d := evs[0].Data.(jam.IssueObservedData); d.Parent == nil || *d.Parent != "" || d.Title != nil {
		t.Errorf("observation = %+v, want only the parent, cleared", d)
	}
	if got := r.unit("AET-1").Parent; got != "" {
		t.Errorf("AET-1 parent = %q, want none", got)
	}
}
