package unitsync

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// A unit cut over from its tracker (work-cutover.md) is Jam's own: the
// adapter appends nothing to it, whether its project's scope is still read
// or not, and a project still on the tracker on the same connection keeps
// syncing, finding the cut-over unit as its issues' blocker and parent.
func TestCutOverUnitOnASharedConnection(t *testing.T) {
	r := newRig(t, Project{ID: projP, Scope: "AET"}, Project{ID: projQ, Scope: "COV"})
	r.fake.put(issue("AET-42", "AET", 1))
	blocked := issue("COV-1", "COV", 2)
	blocked.Blockers = []string{"AET-42"}
	r.fake.put(blocked)
	child := issue("COV-3", "COV", 3)
	child.Parent = "AET-42"
	r.fake.put(child)
	r.importOnce()

	aet := r.unit("AET-42")
	cut, err := r.units.Append(context.Background(), aet.ID, jam.NewUnitEvent(jam.UnitSourceJam, t0.Add(time.Hour), jam.CutoverOf(aet, jam.LabelPrefixes{}, nil, "")))
	if err != nil {
		t.Fatal(err)
	}
	if !cut.Own() {
		t.Fatalf("AET-42 after its cutover = %+v", cut)
	}

	// The adapter still reads P's scope: the changed issue is skipped.
	changed := issue("AET-42", "AET", 10)
	changed.Title = "changed in the tracker"
	r.fake.put(changed)
	r.importOnce()
	r.resync(true)

	// P is gone; Q, still on the tracker, goes on.
	r.setProjects(Project{ID: projQ, Scope: "COV"})
	blocked.Title, blocked.Updated = "edited", t0.Add(20*time.Minute)
	r.fake.put(blocked)
	child.Title, child.Updated = "edited", t0.Add(21*time.Minute)
	r.fake.put(child)
	r.fake.put(issue("COV-2", "COV", 22))
	r.importOnce()
	r.resync(true)

	if st := r.unit("AET-42"); st.Seq != cut.Seq || st.Title != aet.Title {
		t.Errorf("the adapter appended to the cut-over unit: seq %d (was %d), title %q", st.Seq, cut.Seq, st.Title)
	}
	if got := r.unit("COV-1"); got.Title != "edited" || !slices.Equal(got.Blockers, []ident.ID{aet.ID}) {
		t.Errorf("COV-1: title %q, blockers %v; want edited, blocked by %s", got.Title, got.Blockers, aet.ID)
	}
	if got := r.unit("COV-3"); got.Title != "edited" || got.Parent != aet.ID {
		t.Errorf("COV-3: title %q, parent %q; want edited, %s", got.Title, got.Parent, aet.ID)
	}
	if got := r.unit("COV-2"); got.Project != projQ {
		t.Errorf("COV-2 = %+v, want Q's unit", got)
	}
}

// A push still pending when its unit is cut over is dropped, not retried:
// the outbox pushes nothing for it and counts nothing open.
func TestOutboxRowDroppedAtCutover(t *testing.T) {
	r := newOutboxRig(t)
	u := r.unit("AET-1")
	r.observe(u, jam.UnitReady)
	st := r.claim(u, "ses_1")
	if c := r.outbox.Counts(); c.Pending != 1 {
		t.Fatalf("before the cutover: %+v, want the claim's move pending", c)
	}
	r.append(u, jam.CutoverOf(st, jam.LabelPrefixes{}, nil, ""))
	for range 20 {
		r.outbox.Pass(r.ctx)
		r.advance(13 * time.Hour)
	}
	if ops := r.adapter.ops(); len(ops) != 0 {
		t.Errorf("pushed %+v after the cutover", ops)
	}
	if c := r.outbox.Counts(); c.Pending != 0 || c.Held != 0 {
		t.Errorf("counts %+v, want nothing pending or held", c)
	}
}
