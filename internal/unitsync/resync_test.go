package unitsync

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/aethons-tools/cove/internal/tracker"
)

func TestResyncScopeEditReverted(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	r.fake.put(issue("AET-42", "AET", 1))
	r.resync(false)
	ctx := context.Background()
	id := r.unit("AET-42").ID
	if _, err := r.units.Append(ctx, id, jam.NewUnitEvent(jam.UnitSourceJam, t0, jam.UnitReportedData{State: jam.ReportInReview})); err != nil {
		t.Fatal(err)
	}

	// An admin changes P's team AET → COV by mistake.
	r.setProjects(Project{ID: projP, Scope: "COV"})
	r.resync(true)
	st := r.unit("AET-42")
	if st.Gone != jam.GoneOutOfScope || st.Status != jam.UnitInReview {
		t.Fatalf("after the edit: gone %q status %q, want out-of-scope keeping in-review", st.Gone, st.Status)
	}
	seq := st.Seq
	r.resync(false)
	if got := r.kinds(id, seq); len(got) != 0 {
		t.Errorf("a unit still out of scope got %v again", got)
	}

	// The admin reverts; AET-42 itself never changed.
	r.setProjects(Project{ID: projP, Scope: "AET"})
	r.resync(true)
	st = r.unit("AET-42")
	if st.Gone != "" || st.Project != projP || st.Status != jam.UnitInReview {
		t.Errorf("after the revert: gone %q project %q status %q, want back in P as in-review", st.Gone, st.Project, st.Status)
	}
	if got := r.kinds(id, seq); !slices.Equal(got, []jam.UnitEventKind{jam.KindIssueBack}) {
		t.Errorf("events = %v, want only issue.back", got)
	}
}

func TestResyncTeamHandedToAnotherProject(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	r.fake.put(issue("AET-42", "AET", 1))
	old := issue("AET-7", "AET", 0)
	old.Status, old.DoneAt = status.RoleDone, t0.Add(-30*24*time.Hour)
	r.fake.put(old)
	r.fake.archived["AET-7"] = true
	r.resync(false)
	// AET-7 was done before the first snapshot; a dependent brought it in.
	dep := issue("AET-43", "AET", 2)
	dep.Blockers = []string{"AET-7"}
	r.fake.put(dep)
	r.importOnce()

	// P hands AET to P2 in one apply: the block's change resyncs every unit.
	r.setProjects(Project{ID: projP2, Scope: "AET"})
	r.resync(true)
	for _, k := range []string{"AET-42", "AET-43", "AET-7"} {
		if st := r.unit(k); st.Project != projP2 || st.Gone != "" {
			t.Errorf("%s: project %q gone %q, want moved to P2", k, st.Project, st.Gone)
		}
	}
	st := r.unit("AET-42")
	if evs := r.units.Events(st.ID, 0, 0); evs[len(evs)-1].Kind != jam.KindUnitMoved {
		t.Errorf("last event %s, want unit.moved", evs[len(evs)-1].Kind)
	} else if d := evs[len(evs)-1].Data.(jam.UnitMovedData); d.From != projP || d.Project != projP2 {
		t.Errorf("unit.moved = %+v", d)
	}
}

func TestResyncTrashedIssueRestored(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	is := issue("AET-42", "AET", 1)
	r.fake.put(is)
	r.resync(false)
	id := r.unit("AET-42").ID

	is.Trashed = true // trash doesn't change updatedAt
	r.fake.put(is)
	r.resync(false)
	if st := r.unit("AET-42"); st.Gone != jam.GoneDeleted || st.Status != jam.UnitReady {
		t.Fatalf("trashed: gone %q status %q", st.Gone, st.Status)
	}

	is.Trashed = false
	r.fake.put(is)
	r.resync(false)
	if st := r.unit("AET-42"); st.Gone != "" || st.Status != jam.UnitReady {
		t.Fatalf("restored: gone %q status %q", st.Gone, st.Status)
	}

	// Trashed again: the second issue.gone isn't swallowed.
	is.Trashed = true
	r.fake.put(is)
	r.resync(false)
	if st := r.unit("AET-42"); st.Gone != jam.GoneDeleted {
		t.Errorf("trashed again: gone %q", st.Gone)
	}
	n := 0
	for _, k := range r.kinds(id, 0) {
		if k == jam.KindIssueGone {
			n++
		}
	}
	if n != 2 {
		t.Errorf("%d issue.gone events, want 2", n)
	}
}

func TestResyncDeletedIssueReadWithoutItsID(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "acme/board"})
	is := issue("acme/board#3", "acme/board", 1)
	r.fake.put(is)
	r.resync(false)
	id := r.unit("acme/board#3").ID

	// GitHub answers a deleted issue with a 410 that doesn't say its node id.
	r.fake.put(tracker.Issue{Key: is.Key, Team: is.Team, Trashed: true})
	r.resync(false)
	st := r.unit("acme/board#3")
	if st.ID != id || st.Gone != jam.GoneDeleted || st.Ref.Issue != is.ID {
		t.Errorf("deleted = %s gone %q issue %q; want %s gone as deleted, its issue id kept", st.ID, st.Gone, st.Ref.Issue, id)
	}
}

func TestResyncReferenceUnitComesIntoScope(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	r.fake.put(issue("OPS-3", "OPS", 0))
	blocked := issue("AET-5", "AET", 1)
	blocked.Blockers = []string{"OPS-3"}
	r.fake.put(blocked)
	r.importOnce()
	if st := r.unit("OPS-3"); !st.Reference {
		t.Fatalf("OPS-3 = %+v, want a reference unit", st)
	}
	// A resync leaves a reference unit out of scope where it belongs.
	seq := r.unit("OPS-3").Seq
	r.resync(false)
	if got := r.kinds(r.unit("OPS-3").ID, seq); len(got) != 0 {
		t.Fatalf("a resync appended %v to a reference unit out of scope", got)
	}

	// Project Q is configured with team OPS.
	r.setProjects(Project{ID: projP, Scope: "AET"}, Project{ID: projQ, Scope: "OPS"})
	r.resync(true)
	st := r.unit("OPS-3")
	if st.Reference || st.Project != projQ || st.Gone != "" {
		t.Errorf("OPS-3 = project %q reference %v gone %q, want Q's unit", st.Project, st.Reference, st.Gone)
	}
}

func TestResyncReferenceUnitUnreadableAndBack(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	r.fake.put(issue("OPS-3", "OPS", 0))
	blocked := issue("AET-5", "AET", 1)
	blocked.Blockers = []string{"OPS-3"}
	r.fake.put(blocked)
	r.importOnce()

	r.fake.remove("OPS-3") // the token loses access
	r.resync(false)
	if st := r.unit("OPS-3"); st.Gone != jam.GoneUnreadable || !st.Reference {
		t.Fatalf("OPS-3 = gone %q reference %v, want unreadable", st.Gone, st.Reference)
	}
	r.fake.put(issue("OPS-3", "OPS", 0))
	r.resync(false)
	if st := r.unit("OPS-3"); st.Gone != "" || !st.Reference {
		t.Errorf("OPS-3 = gone %q reference %v, want back as a reference unit", st.Gone, st.Reference)
	}
}

func TestResyncBackfilledUnitMovedBeforeFirstObservation(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"}, Project{ID: projP2, Scope: "BLD"})
	bf := r.backfill(projP, "AET-12")
	// Before Jam's first read, AET-12 moved to team BLD and is BLD-3 now.
	r.fake.put(issue("AET-12", "AET", 0))
	r.fake.rekey("AET-12", "BLD-3", "BLD")
	r.resync(false)

	st, ok := r.units.UnitByRef(conn, "BLD-3")
	if !ok || st.ID != bf.ID {
		t.Fatalf("BLD-3's unit = %+v, want the backfilled %s", st, bf.ID)
	}
	if st.Project != projP2 || st.Ref.Issue != "id-AET-12" || st.Gone != "" || st.Status != jam.UnitReady {
		t.Errorf("unit = project %q issue %q gone %q status %q, want P2's, with its tracker id", st.Project, st.Ref.Issue, st.Gone, st.Status)
	}
	if n := len(r.units.List(jam.UnitFilter{Connection: conn})); n != 1 {
		t.Errorf("%d units, want 1", n)
	}
}

func TestResyncUnreadableAndOpenOnly(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	r.fake.put(issue("AET-1", "AET", 1))
	done := issue("AET-2", "AET", 1)
	done.Status, done.DoneAt = status.RoleDone, t0
	r.fake.put(done)
	r.resync(false)

	// Both disappear: an open unit is re-read and found unreadable; a done
	// one, outside the snapshot's 48 hours, isn't read but by a full resync.
	r.fake.remove("AET-1")
	r.fake.remove("AET-2")
	r.fake.takeCalls()
	r.resync(false)
	if calls := r.fake.takeCalls(); !slices.Equal(calls, []string{"snapshot", "issues:AET-1,archived"}) {
		t.Errorf("calls = %v", calls)
	}
	if st := r.unit("AET-1"); st.Gone != jam.GoneUnreadable {
		t.Errorf("AET-1 gone %q, want unreadable", st.Gone)
	}
	if st := r.unit("AET-2"); st.Gone != "" {
		t.Errorf("AET-2 gone %q before a full resync", st.Gone)
	}
	r.resync(true)
	if st := r.unit("AET-2"); st.Gone != jam.GoneUnreadable {
		t.Errorf("AET-2 gone %q after a full resync", st.Gone)
	}
}

func TestResyncIsIdempotent(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	r.fake.put(issue("AET-1", "AET", 1))
	b := issue("AET-2", "AET", 2)
	b.Blockers = []string{"OPS-1", "NOPE-1"}
	r.fake.put(b)
	r.fake.put(issue("OPS-1", "OPS", 0))
	r.resync(false)
	seqs := map[string]int64{}
	for _, st := range r.units.List(jam.UnitFilter{}) {
		seqs[st.Ref.Key] = st.Seq
	}
	r.resync(false)
	r.resync(true)
	for _, st := range r.units.List(jam.UnitFilter{}) {
		if st.Ref.Key == "NOPE-1" {
			continue // unreadable: its issue.gone comes with the first resync that reads it
		}
		if st.Seq != seqs[st.Ref.Key] {
			t.Errorf("%s: seq %d → %d: %v", st.Ref.Key, seqs[st.Ref.Key], st.Seq, r.kinds(st.ID, seqs[st.Ref.Key]))
		}
	}
}

func TestRetireMarksEveryUnitOutOfScope(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	r.fake.put(issue("AET-1", "AET", 1))
	done := issue("AET-2", "AET", 1)
	done.Status, done.DoneAt = status.RoleDone, t0.Add(-30*24*time.Hour)
	r.fake.put(done)
	r.importOnce()
	r.setProjects()
	if err := r.eng.Retire(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"AET-1", "AET-2"} {
		if st := r.unit(k); st.Gone != jam.GoneOutOfScope {
			t.Errorf("%s gone %q, want out-of-scope", k, st.Gone)
		}
	}
}

func TestRetireCreatesNoUnits(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	r.fake.put(issue("AET-1", "AET", 1))
	r.importOnce()
	// AET-2 arrives after the last read; the adapter's scope still holds it.
	r.fake.put(issue("AET-2", "AET", 2))
	r.projects = nil
	if err := r.eng.Retire(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.units.UnitByRef(conn, "AET-2"); ok {
		t.Error("Retire created a unit")
	}
	if st := r.unit("AET-1"); st.Gone != jam.GoneOutOfScope {
		t.Errorf("AET-1 gone %q, want out-of-scope", st.Gone)
	}
}

func TestRetireCreatesNoBlockerUnits(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	is := issue("AET-1", "AET", 1)
	r.fake.put(is)
	r.importOnce()
	// AET-1 gains a new blocker after the last read.
	r.fake.put(issue("AET-5", "AET", 2))
	is.Blockers, is.Updated = []string{"AET-5"}, t0.Add(3*time.Minute)
	r.fake.put(is)
	r.projects = nil
	if err := r.eng.Retire(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.units.UnitByRef(conn, "AET-5"); ok {
		t.Error("Retire created a unit for a blocker")
	}
	if st := r.unit("AET-1"); st.Gone != jam.GoneOutOfScope {
		t.Errorf("AET-1 gone %q, want out-of-scope", st.Gone)
	}
}

func TestResyncRereadsStandInByID(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	blocked := issue("AET-1", "AET", 1)
	blocked.Blockers = []string{"id-OTH-9"}
	r.fake.put(blocked)
	r.importOnce()
	stand := r.unit("id-OTH-9")

	// The token gains access; only the resync's re-read, by the id, sees it.
	r.fake.put(issue("OTH-9", "OTH", 0))
	r.resync(false)
	st := r.unit("OTH-9")
	if st.ID != stand.ID || st.Ref.Issue != "id-OTH-9" || st.Gone != "" || st.Status != jam.UnitReady {
		t.Errorf("OTH-9's unit = %s issue %q gone %q status %q, want the stand-in %s, readable", st.ID, st.Ref.Issue, st.Gone, st.Status, stand.ID)
	}
	if n := len(r.units.List(jam.UnitFilter{Connection: conn})); n != 2 {
		t.Errorf("%d units, want 2", n)
	}
}

func TestImportWithNoProjectsReadsBlockers(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"})
	is := issue("AET-1", "AET", 1)
	r.fake.put(is)
	r.importOnce()
	// AET-1 gains a blocker while Projects briefly returns nothing: only
	// Retire keeps the blockers it had.
	r.fake.put(issue("AET-5", "AET", 2))
	is.Blockers, is.Updated = []string{"AET-5"}, t0.Add(3*time.Minute)
	r.fake.put(is)
	r.projects = nil
	r.importOnce()
	blocker, ok := r.units.UnitByRef(conn, "AET-5")
	if !ok {
		t.Fatal("no unit for the blocker AET-5")
	}
	if got := r.unit("AET-1").Observed.Blockers; !slices.Equal(got, []ident.ID{blocker.ID}) {
		t.Errorf("AET-1 blockers %v, want [%s]", got, blocker.ID)
	}
}

// A parent read in the same snapshot as its child gets its unit first; a
// parent gone out of scope is none at the child's next observation.
func TestResyncParent(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"}, Project{ID: projQ, Scope: "OPS"})
	child := issue("AET-1", "AET", 1)
	child.Parent = "OPS-9"
	r.fake.put(child)
	r.fake.put(issue("OPS-9", "OPS", 2))
	r.resync(false)
	parent := r.unit("OPS-9")
	if got := r.unit("AET-1").Parent; got != parent.ID {
		t.Fatalf("AET-1 parent = %q, want OPS-9's unit %s", got, parent.ID)
	}

	r.setProjects(Project{ID: projP, Scope: "AET"})
	r.resync(true)
	if st := r.unit("OPS-9"); st.Gone != jam.GoneOutOfScope {
		t.Fatalf("OPS-9 = %+v, want gone out of scope", st)
	}
	child.Title, child.Updated = "edited", t0.Add(10*time.Minute)
	r.fake.put(child)
	r.importOnce()
	if got := r.unit("AET-1").Parent; got != "" {
		t.Errorf("AET-1 parent = %q, want none: its parent left every scope", got)
	}
}
