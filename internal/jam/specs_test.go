package jam

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/ident"
)

// An item's spec holds the item and every unit under it while it is draft
// or proposed; an approved spec holds none of them, those added later too.
func TestHoldingSpec(t *testing.T) {
	rig := newBuildsRig(t, nil)
	ctx := context.Background()
	p10 := rig.unit("COV-10", "", UnitBacklog) // approved
	p20 := rig.unit("COV-20", "", UnitReady)   // proposed
	p40 := rig.unit("COV-40", "", UnitBacklog) // draft
	c21 := rig.unit("COV-21", p20.ID, UnitReady)
	c11 := rig.unit("COV-11", p10.ID, UnitReady)
	for _, tc := range []struct {
		name string
		u    UnitState
		want string // the spec holding it; "" for none
	}{
		{"an item with a proposed spec", p20, "COV-20"},
		{"a child", c21, "COV-20"},
		{"a grandchild", rig.unit("COV-211", c21.ID, UnitReady), "COV-20"},
		{"in another project", rig.unitIn("prj_other", "OTH-1", c21.ID, UnitReady), "COV-20"},
		{"under a draft", rig.unit("COV-41", p40.ID, UnitReady), "COV-40"},
		{"an item with an approved spec", p10, ""},
		{"a child added later under an approved spec", rig.unit("COV-12", p10.ID, UnitReady), ""},
		{"a grandchild under an approved spec", rig.unit("COV-111", c11.ID, UnitReady), ""},
		{"no spec over it", rig.unit("COV-50", "", UnitReady), ""},
		{"an unknown parent", rig.unit("COV-61", "wrk_missing", UnitReady), ""},
	} {
		rq, held, err := HoldingSpec(ctx, rig.units, rig.books, tc.u)
		if err != nil || held != (tc.want != "") || rq.ID != tc.want {
			t.Errorf("%s: HoldingSpec = %q, %v, %v; want %q", tc.name, rq.ID, held, err, tc.want)
		}
	}

	// An edit to an approved spec returns it to proposed, which holds its
	// units again.
	if _, err := rig.books.SetRequestState(ctx, string(buildsProject), "COV-10", books.Proposed); err != nil {
		t.Fatal(err)
	}
	if rq, held, _ := HoldingSpec(ctx, rig.units, rig.books, c11); !held || rq.ID != "COV-10" {
		t.Errorf("COV-11 under a spec proposed again: HoldingSpec = %q, %v; want COV-10", rq.ID, held)
	}
}

// A cycle of parents ends.
func TestHoldingSpecCycle(t *testing.T) {
	rig := newBuildsRig(t, nil)
	ctx := context.Background()
	a := rig.unit("COV-70", "", UnitReady)
	b := rig.unit("COV-71", a.ID, UnitReady)
	parent := b.ID
	a, err := rig.units.Append(ctx, a.ID, NewUnitEvent("linear", time.Now(), IssueObservedData{Updated: time.Now(), Parent: &parent}))
	if err != nil {
		t.Fatal(err)
	}
	if _, held, err := HoldingSpec(ctx, rig.units, rig.books, a); err != nil || held {
		t.Errorf("HoldingSpec in a cycle = %v, %v; want none", held, err)
	}
	if !Under(rig.units, a, b.ID) || Under(rig.units, a, "wrk_other") {
		t.Error("Under in a cycle: want COV-70 under COV-71, and not under another")
	}
}

// A unit's spec is the request on it, or, for a request on no unit, the
// one whose id is its key; a request on another unit isn't its spec.
func TestUnitSpec(t *testing.T) {
	rig := newBuildsRig(t, nil)
	ctx := context.Background()
	p10 := rig.unit("COV-10", "", UnitBacklog)
	native, err := rig.units.Create(ctx, buildsProject, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	other := rig.unit("COV-80", "", UnitBacklog)
	for _, rq := range []books.Request{
		{ID: string(native.ID), Unit: string(native.ID), Config: []byte("title: x\n")},
		{ID: "COV-81", Unit: string(other.ID), Config: []byte("title: x\n")},
	} {
		if _, err := rig.books.CreateRequest(ctx, string(buildsProject), rq); err != nil {
			t.Fatal(err)
		}
	}
	stray := rig.unit("COV-81", "", UnitBacklog)
	for _, tc := range []struct {
		name string
		u    UnitState
		want string
	}{
		{"an imported request, by key", p10, "COV-10"},
		{"a native unit's, on it", native, string(native.ID)},
		{"a request on it, by another id", other, "COV-81"},
		{"another unit's request with its key", stray, ""},
		{"no project", UnitState{ID: "wrk_x"}, ""},
	} {
		rq, ok, err := UnitSpec(ctx, rig.books, tc.u)
		if err != nil || ok != (tc.want != "") || rq.ID != tc.want {
			t.Errorf("%s: UnitSpec = %q, %v, %v; want %q", tc.name, rq.ID, ok, err, tc.want)
		}
	}
	ids, err := SpecIDs(ctx, rig.units, rig.books, buildsProject, []string{"cov-80", string(native.ID), "COV-30", "all", "COV-81"})
	if want := []string{"COV-81", string(native.ID), "COV-30", "all", "COV-81"}; err != nil || !slices.Equal(ids, want) {
		t.Errorf("SpecIDs = %v, %v; want %v", ids, err, want)
	}
	if u, ok := ItemUnit(rig.units, "prj_other", "COV-10"); ok {
		t.Errorf("ItemUnit of another project's key = %s; want none", u.ID)
	}
	if u, ok := ItemUnit(rig.units, buildsProject, string(p10.ID)); !ok || u.ID != p10.ID {
		t.Errorf("ItemUnit by wrk_ id = %s, %v; want COV-10's", u.ID, ok)
	}
	if _, ok := ItemUnit(rig.units, buildsProject, string(ident.New(ident.WorkUnit))); ok {
		t.Error("ItemUnit of an unknown wrk_ id: want none")
	}
}

// An item's spec moves to building when the item itself starts, or a unit
// any depth under it does.
func TestRequestBuildsStartedItemOrGrandchild(t *testing.T) {
	rig := newBuildsRig(t, nil)
	ctx := context.Background()
	p10 := rig.unit("COV-10", "", UnitInProgress)
	p30 := rig.unit("COV-30", "", UnitBacklog)
	c31 := rig.unit("COV-31", p30.ID, UnitBacklog)
	g := rig.unit("COV-311", c31.ID, UnitInProgress)
	for _, u := range []UnitState{p10, g} {
		if got, err := rig.b.Started(ctx, u); err != nil || !got {
			t.Errorf("Started(%s) = %v, %v; want true", u.Key(), got, err)
		}
	}
	for id, want := range map[string]books.State{"COV-10": books.Building, "COV-30": books.Building} {
		if got := rig.state(id); got != want {
			t.Errorf("%s is %s; want %s", id, got, want)
		}
	}
}

// A merged pull request builds the specs on its unit and the units over
// it, as UnitSpec finds them: a spec on a unit whose key has changed too.
func TestBuildsForFindsSpecsOnTheirUnits(t *testing.T) {
	rig := newBuildsRig(t, nil)
	ctx := context.Background()
	p := rig.unit("ENG-5", "", UnitBacklog) // was COV-90
	if _, err := rig.books.CreateRequest(ctx, string(buildsProject), books.Request{ID: "COV-90", Unit: string(p.ID), Config: []byte("title: x\n")}); err != nil {
		t.Fatal(err)
	}
	c := rig.unit("ENG-6", p.ID, UnitInProgress)
	s := &BookRequests{Books: rig.books, Units: rig.units}
	if got, want := s.buildsFor(ctx, s.Books, c), []string{"COV-90", "ENG-6"}; !slices.Equal(got, want) {
		t.Errorf("buildsFor = %v; want %v", got, want)
	}
}

// countingReader is a RequestReader that counts its reads, and fails them
// while fail is set.
type countingReader struct {
	RequestReader
	reads int
	fail  error
}

func (r *countingReader) Spec(ctx context.Context, project, unit string) (books.Request, error) {
	r.reads++
	if r.fail != nil {
		return books.Request{}, r.fail
	}
	return r.RequestReader.Spec(ctx, project, unit)
}

func (r *countingReader) Request(ctx context.Context, project, id string) (books.Request, error) {
	r.reads++
	if r.fail != nil {
		return books.Request{}, r.fail
	}
	return r.RequestReader.Request(ctx, project, id)
}

// A pass's SpecCache reads each unit's spec once, its spec or the lack of
// one, however many units under it the pass asks about; a read that fails
// is tried again.
func TestSpecCacheReadsEachSpecOnce(t *testing.T) {
	rig := newBuildsRig(t, nil)
	ctx := context.Background()
	p20 := rig.unit("COV-20", "", UnitReady) // proposed
	p50 := rig.unit("COV-50", "", UnitReady) // no spec
	kids := []UnitState{rig.unit("COV-21", p20.ID, UnitReady), rig.unit("COV-22", p20.ID, UnitReady)}
	none := []UnitState{rig.unit("COV-51", p50.ID, UnitReady), rig.unit("COV-52", p50.ID, UnitReady)}
	r := &countingReader{RequestReader: rig.books}
	specs := NewSpecCache(r)
	for _, u := range kids {
		if rq, held, err := HoldingSpec(ctx, rig.units, specs, u); err != nil || !held || rq.ID != "COV-20" {
			t.Errorf("HoldingSpec(%s) = %q, %v, %v; want COV-20", u.Ref.Key, rq.ID, held, err)
		}
	}
	for _, u := range none {
		if _, held, err := HoldingSpec(ctx, rig.units, specs, u); err != nil || held {
			t.Errorf("HoldingSpec(%s) = %v, %v; want none", u.Ref.Key, held, err)
		}
	}
	before := r.reads
	for _, u := range append(kids, none...) {
		HoldingSpec(ctx, rig.units, specs, u)
	}
	if r.reads != before {
		t.Errorf("asking again read the store %d more times; want none", r.reads-before)
	}

	r = &countingReader{RequestReader: rig.books, fail: errors.New("store down")}
	specs = NewSpecCache(r)
	if _, _, err := UnitSpec(ctx, specs, p20); err == nil {
		t.Fatal("UnitSpec with the store down succeeded")
	}
	r.fail = nil
	if rq, ok, err := UnitSpec(ctx, specs, p20); err != nil || !ok || rq.ID != "COV-20" {
		t.Errorf("UnitSpec once the store is back = %q, %v, %v; want COV-20", rq.ID, ok, err)
	}
}
