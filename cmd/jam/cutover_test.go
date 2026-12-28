package main

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/aethons-tools/cove/internal/tracker"
)

// cutoverKit is project acme on Linear team ACME (connection lin), with
// member ann, its Requisitioner and the connection's adapter driven by
// hand, a channel log, and the cutover runner over them.
type cutoverKit struct {
	*reqFixture
	acme   string // its id
	conn   jam.Connection
	block  *jam.ProjectRequisitioner
	trk    *fakeTracker
	lg     *intercom.Log
	runner *cutoverRunner
}

func newCutoverKit(t *testing.T) *cutoverKit {
	t.Helper()
	k := &cutoverKit{reqFixture: newReqFixture(t)}
	k.acme = k.project(t, "acme", "impl")
	var err error
	if k.conn, err = k.st.CreateConnection(jam.Connection{Kind: "linear", Name: "lin"}); err != nil {
		t.Fatal(err)
	}
	if err := jam.AddPerson(k.st, "acme", jam.Human{Name: "ann"}); err != nil {
		t.Fatal(err)
	}
	k.units.CheckOwners(jam.ProjectUnitOwners(k.st))
	k.units.KeyPrefixes(jam.ProjectKeyPrefixes(k.st))
	k.block = linearBlock("impl", "ACME", 2)
	k.block.Connection = k.conn.ID
	k.block.Linear.DispatchLabelPrefix, k.block.Linear.ClassLabelPrefix = "dispatch:", "class:"
	k.reqFixture.block(t, "acme", k.block)
	k.trk = k.team("ACME")
	k.trk.self = "uid-jam"

	trackerOf := func(ident.ID) (ident.ID, bool) { return k.conn.ID, true }
	k.lg = intercom.NewMemLog(nil)
	ic := jam.NewIntercom(k.st, trackerOf, k.lg, nil, nil)
	ic.SetUnits(k.units)
	k.runner = &cutoverRunner{
		reqs: k.set, adapters: k.adapters, units: k.units, outbox: k.units,
		dir:     &directory{store: k.st, ic: ic, tracker: trackerOf, units: k.units},
		workLog: func(u jam.UnitState) error { _, err := ic.UnitWorkLog(u); return err },
		owners:  jam.ProjectUnitOwners(k.st), drain: 50 * time.Millisecond, poll: 5 * time.Millisecond,
		log: slog.New(slog.DiscardHandler),
	}
	return k
}

func (k *cutoverKit) plan() jam.CutoverPlan {
	return jam.CutoverPlan{Project: ident.ID(k.acme), Name: "acme", Block: *k.block, KeyPrefix: "ACME"}
}

func (k *cutoverKit) unit(t *testing.T, key string) jam.UnitState {
	t.Helper()
	u, ok := k.units.UnitByRef(string(k.conn.ID), key)
	if !ok {
		t.Fatalf("no unit for %s", key)
	}
	return u
}

// copies is how many times each comment is in the log, by the relay's id.
func (k *cutoverKit) copies(ids ...string) map[string]int {
	n := map[string]int{}
	for _, id := range ids {
		for range k.lg.SeenIDs("in:linear:" + id) {
			n[id]++
		}
	}
	return n
}

// A project's cutover on a fake tracker: a failed step leaves the units on
// the tracker and dispatch held until the apply ends it; the retry
// repeats nothing, copies each comment the relay hasn't delivered once,
// drops the rows still pending, and converts each unit per the table
// (work-cutover.md#each-unit), the unit with no project that blocks one
// too. Once the apply writes the new block, the relay and the adapter
// stop, and the Requisitioner dispatches Jam's units.
func TestCutover(t *testing.T) {
	k := newCutoverKit(t)
	ctx := t.Context()
	at := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	k.trk.put(tracker.Issue{Key: "ACME-1", Title: "one", Status: status.RoleReady, State: "Todo", Labels: []string{"dispatch:go", "owner:ann", "page:arch/books", "bug", "page:arch/books-again"}, Blockers: []string{"OPS-9"}})
	k.trk.put(tracker.Issue{Key: "ACME-2", Title: "two", Status: status.RoleDone, State: "Done", Labels: []string{"class:attended", "owner:zed", "page:gone"}})
	k.trk.put(tracker.Issue{Key: "ACME-3", Title: "three", Status: status.RoleUnmapped, State: "Triage"})
	k.trk.put(tracker.Issue{Key: "OPS-9", Title: "theirs", Status: status.RoleDone, State: "Done", Team: "OPS"})
	k.trk.feed = map[string][]tracker.FeedComment{
		"ACME-1": {
			{ID: "c1", Body: "first", Author: "Bob", AuthorID: "uid-bob", CreatedAt: at, IssueIdentifier: "ACME-1"},
			{ID: "c2", Body: "jam's own", Author: "Jam", AuthorID: "uid-jam", CreatedAt: at.Add(time.Minute), IssueIdentifier: "ACME-1"},
		},
		"ACME-2": {{ID: "c3", Body: "done's", Author: "Bob", AuthorID: "uid-bob", CreatedAt: at, IssueIdentifier: "ACME-2"}},
		"ACME-3": {{ID: "c4", Body: "third", Author: "Cy", AuthorID: "uid-cy", CreatedAt: at, IssueIdentifier: "ACME-3"}},
	}
	// acme's books had pages labelled arch/books and arch/books-again, the
	// same page now; no page had the label gone.
	k.runner.pageAlias = func(_ context.Context, project, label string) (string, error) {
		if project == k.acme && (label == "arch/books" || label == "arch/books-again") {
			return "p7", nil
		}
		return "", books.ErrNotFound
	}
	k.reconcile(t)
	a := k.adapter(t, k.acme)
	if err := a.engine.Import(ctx); err != nil {
		t.Fatal(err)
	}
	// The Requisitioner claims ACME-1; its move to in-progress is still in
	// the outbox (no push runs here) when the cutover starts.
	disp := k.set.running[k.acme].disp
	disp.Pass(ctx)
	if r := k.raiser.raised(); len(r) != 1 || r[0].Unit != "ACME-1" {
		t.Fatalf("raised %+v before the cutover", r)
	}
	// The tracker changed since the last read: the last resync reads it.
	k.trk.put(tracker.Issue{Key: "ACME-3", Title: "three, renamed", Status: status.RoleUnmapped, State: "Triage"})

	// A read of ACME-3's comments fails: the step ends the cutover.
	k.trk.feedErr = map[string]error{"ACME-3": errors.New("rate limited")}
	_, err := k.runner.Cutover(ctx, k.plan())
	if err == nil || !strings.Contains(err.Error(), "the comments: unit ACME-3: rate limited") {
		t.Fatalf("Cutover = %v", err)
	}
	if u := k.unit(t, "ACME-1"); u.Own() {
		t.Fatalf("a failed step converted ACME-1: %+v", u)
	}
	if got := k.unit(t, "ACME-3"); got.Title != "three, renamed" {
		t.Errorf("after the last resync: ACME-3's title %q", got.Title)
	}
	k.trk.ready("ACME-4")
	if err := a.engine.Import(ctx); err != nil {
		t.Fatal(err)
	}
	disp.Pass(ctx)
	if r := k.raiser.raised(); len(r) != 1 {
		t.Fatalf("raised %+v while the cutover holds dispatch", r)
	}
	k.runner.CutoverDone(ident.ID(k.acme), false) // the apply ended
	disp.Pass(ctx)
	if r := k.raiser.raised(); len(r) != 2 || r[1].Unit != "ACME-4" {
		t.Fatalf("raised %+v once the failed cutover released dispatch", r)
	}
	if n := k.copies("c1"); n["c1"] != 1 {
		t.Fatalf("c1 copied %d times by the failed try", n["c1"])
	}

	// The retry.
	k.trk.feedErr = nil
	rep, err := k.runner.Cutover(ctx, k.plan())
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	want := jam.CutoverReport{Project: "acme", Tracker: "linear ACME", Units: 5, Comments: 1,
		Dropped: []string{"ACME-1: move to in-progress", "ACME-4: move to in-progress"}}
	if rep.Project != want.Project || rep.Tracker != want.Tracker || rep.Units != want.Units || rep.Comments != want.Comments || !slices.Equal(rep.Dropped, want.Dropped) {
		t.Fatalf("report %+v, want %+v", rep, want)
	}
	if n := k.copies("c1", "c2", "c3", "c4"); n["c1"] != 1 || n["c2"] != 0 || n["c3"] != 0 || n["c4"] != 1 {
		t.Fatalf("copies %v: want c1 and c4 once, not Jam's own c2 nor the done unit's c3", n)
	}
	if rows := k.units.OutboxOpen(string(k.conn.ID)); len(rows) != 0 {
		t.Fatalf("outbox rows still open after the cutover: %+v", rows)
	}

	// Each unit, per the table.
	one, two, three, ops := k.unit(t, "ACME-1"), k.unit(t, "ACME-2"), k.unit(t, "ACME-3"), k.unit(t, "OPS-9")
	for _, u := range []jam.UnitState{one, two, three, ops} {
		if !u.Own() || u.Imported == nil || u.Key() != u.Imported.Key {
			t.Errorf("%s: own %v, imported %+v", u.Key(), u.Own(), u.Imported)
		}
	}
	if one.Lane != jam.LaneAutonomous || one.Owner != "user:ann" || !slices.Equal(one.Labels, []string{"bug"}) || !slices.Equal(one.Pages, []string{"p7"}) || one.Status != jam.UnitInProgress {
		t.Errorf("ACME-1 = lane %q, owner %q, labels %v, pages %v, status %q", one.Lane, one.Owner, one.Labels, one.Pages, one.Status)
	}
	if two.Lane != jam.LaneAttended || two.Owner != "" || !slices.Equal(two.Labels, []string{"owner:zed", "page:gone"}) || len(two.Pages) != 0 || two.Status != jam.UnitDone {
		t.Errorf("ACME-2 = lane %q, owner %q, labels %v, pages %v, status %q", two.Lane, two.Owner, two.Labels, two.Pages, two.Status)
	}
	if three.Status != jam.UnitBacklog || three.Lane != "" {
		t.Errorf("ACME-3 = status %q, lane %q", three.Status, three.Lane)
	}
	if ops.Project != ident.ID(k.acme) || ops.Status != jam.UnitDone {
		t.Errorf("OPS-9 = project %q, status %q; want acme's, done", ops.Project, ops.Status)
	}

	// A third run repeats nothing.
	again, err := k.runner.Cutover(ctx, k.plan())
	if err != nil || again.Comments != 0 || again.Units != 5 || len(again.Dropped) != 0 {
		t.Fatalf("again = %+v, %v", again, err)
	}
	if u := k.unit(t, "ACME-1"); u.Seq != one.Seq {
		t.Errorf("again appended to ACME-1: seq %d, was %d", u.Seq, one.Seq)
	}

	// The apply writes the new block (step 6).
	if err := k.st.SetProjectWork("acme", jam.ProjectWork{KeyPrefix: "ACME"}); err != nil {
		t.Fatal(err)
	}
	k.reqFixture.block(t, "acme", &jam.ProjectRequisitioner{Role: "impl", MaxConcurrent: 2})
	k.runner.CutoverDone(ident.ID(k.acme), true)
	k.reconcile(t)
	k.adapters.retired.Wait()
	if k.relays[0].ctx.Err() == nil {
		t.Error("the project's comment relay still runs")
	}
	if _, ok := k.adapters.running[k.conn.ID]; ok {
		t.Error("the connection's adapter still runs, with no block naming it")
	}
	if _, ok := k.lookup.forProject(k.acme); ok {
		t.Error("the project still has a tracker in the lookup")
	}
	r := k.set.running[k.acme]
	if r == nil || r.disp == nil || r.pt.tracker != nil {
		t.Fatalf("the Requisitioner after the cutover: %+v", r)
	}
	// Dispatch is on Jam's units: a new one in todo and the autonomous lane
	// is raised by its key.
	lane := jam.LaneAutonomous
	u, err := k.units.Create(ctx, ident.ID(k.acme), jam.UnitFields{Title: "new", Lane: lane, Status: jam.UnitTodo}, "user:ann")
	if err != nil {
		t.Fatal(err)
	}
	r.disp.Pass(ctx)
	raised := k.raiser.raised()
	if last := raised[len(raised)-1]; last.Unit != u.Key() || last.UnitID != u.ID || !strings.HasPrefix(u.Key(), "ACME-") {
		t.Fatalf("raised %+v after the cutover; want %s", raised, u.Key())
	}
}

// A block that names no tracker runs its project's Requisitioner on Jam's
// units: it opens no tracker and starts no relay or adapter.
func TestRequisitionersRunABlockWithNoTracker(t *testing.T) {
	f := newReqFixture(t)
	p := f.project(t, "acme", "impl")
	f.block(t, "acme", &jam.ProjectRequisitioner{Role: "impl", MaxConcurrent: 1})
	f.reconcile(t)
	r := f.set.running[p]
	if r == nil || r.disp == nil || r.pt.tracker != nil {
		t.Fatalf("running = %+v", r)
	}
	if len(f.opens) > 0 || len(f.relays) > 0 || len(f.adapters.running) > 0 {
		t.Fatalf("opened %v, relays %d, adapters %d; want none", f.opens, len(f.relays), len(f.adapters.running))
	}
	if pol, ok := f.set.Policy(p, "impl"); !ok || pol.MaxEphemeral != 1 {
		t.Fatalf("fallback = %+v, %v", pol, ok)
	}
}

// beforeWrite is a units store that runs hook once, just before its first
// AppendAt: the adapter's import landing between step 5's read and its
// write.
type beforeWrite struct {
	jam.UnitStore
	hook func()
}

func (b *beforeWrite) AppendAt(ctx context.Context, unit ident.ID, seq int64, evs ...jam.UnitEvent) (jam.UnitState, error) {
	b.run()
	return b.UnitStore.AppendAt(ctx, unit, seq, evs...)
}

func (b *beforeWrite) Append(ctx context.Context, unit ident.ID, evs ...jam.UnitEvent) (jam.UnitState, error) {
	b.run()
	return b.UnitStore.Append(ctx, unit, evs...)
}

func (b *beforeWrite) run() {
	if h := b.hook; h != nil {
		b.hook = nil
		h()
	}
}

// A tracker change the adapter imports while step 5 runs isn't overwritten:
// the unit's cutover is worked out again from it.
func TestCutoverKeepsAnImportDuringItsWrites(t *testing.T) {
	k := newCutoverKit(t)
	ctx := t.Context()
	k.trk.put(tracker.Issue{Key: "ACME-1", Title: "one", Status: status.RoleReady, State: "Todo", Labels: []string{"dispatch:go"}})
	k.reconcile(t)
	a := k.adapter(t, k.acme)
	if err := a.engine.Import(ctx); err != nil {
		t.Fatal(err)
	}
	k.runner.units = &beforeWrite{UnitStore: k.units, hook: func() {
		k.trk.move("ACME-1", status.RoleDone)
		if err := a.engine.Import(ctx); err != nil {
			t.Error(err)
		}
	}}
	if _, err := k.runner.Cutover(ctx, k.plan()); err != nil {
		t.Fatal(err)
	}
	if u := k.unit(t, "ACME-1"); !u.Own() || u.Status != jam.UnitDone {
		t.Fatalf("ACME-1 = own %v, status %q; want Jam's own and done, as the tracker last said", u.Own(), u.Status)
	}
}

// A page: label whose page the books can't be asked about ends the
// cutover before the unit's unit.cutover: the retry converts it.
func TestCutoverStopsWhenAPageLabelCantBeRead(t *testing.T) {
	k := newCutoverKit(t)
	ctx := t.Context()
	k.trk.put(tracker.Issue{Key: "ACME-1", Title: "one", Status: status.RoleReady, State: "Todo", Labels: []string{"page:arch/books"}})
	k.reconcile(t)
	a := k.adapter(t, k.acme)
	if err := a.engine.Import(ctx); err != nil {
		t.Fatal(err)
	}
	k.runner.pageAlias = func(context.Context, string, string) (string, error) { return "", errors.New("connection reset") }
	if _, err := k.runner.Cutover(ctx, k.plan()); err == nil || !strings.Contains(err.Error(), "unit ACME-1: page label arch/books: connection reset") {
		t.Fatalf("Cutover = %v", err)
	}
	if u := k.unit(t, "ACME-1"); u.Own() {
		t.Fatalf("ACME-1 converted though its page label wasn't read: %+v", u)
	}
	k.runner.pageAlias = func(context.Context, string, string) (string, error) { return "p7", nil }
	if _, err := k.runner.Cutover(ctx, k.plan()); err != nil {
		t.Fatal(err)
	}
	if u := k.unit(t, "ACME-1"); !u.Own() || !slices.Equal(u.Pages, []string{"p7"}) || len(u.Labels) != 0 {
		t.Fatalf("ACME-1 = own %v, pages %v, labels %v; want Jam's own, [p7], none", u.Own(), u.Pages, u.Labels)
	}
}
