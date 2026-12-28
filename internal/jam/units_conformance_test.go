package jam

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/tracker"
)

// The UnitStore conformance suite: every store runs it, the in-memory one
// (TestMemUnitStore) and the one on Postgres (TestPgUnitStore, under the
// integration build tag).
// unitStoreUnderTest is a UnitStore whose outbox rows a test can read, and
// whose units a test can give a work log.
type unitStoreUnderTest interface {
	UnitStore
	UnitOutbox
	UnitLogs
	OutboxRows(unit ident.ID) []OutboxRow
	CheckOwners(isOwner func(project ident.ID, owner string) bool)
	KeyPrefixes(prefixes UnitKeyPrefixes)
	// newLog is a new work log's channel id, one the store's units may
	// record (Postgres's units reference a channel).
	newLog(t *testing.T) ident.ID
	// newProject is a new project's id, one the store may create units in
	// (Postgres locks its row).
	newProject(t *testing.T) ident.ID
}

// memUnitsUnderTest is a MemUnitStore under the conformance suite: its
// units may record any channel id.
type memUnitsUnderTest struct{ *MemUnitStore }

func (memUnitsUnderTest) newLog(*testing.T) ident.ID { return ident.New(ident.Channel) }

func (memUnitsUnderTest) newProject(*testing.T) ident.ID { return ident.New(ident.Project) }

// unitSignals records the signals a store publishes.
type unitSignals struct {
	mu  sync.Mutex
	got []signal.Signal
}

func (p *unitSignals) Publish(s signal.Signal) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.got = append(p.got, s)
}

func (p *unitSignals) last(t *testing.T) signal.Signal {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.got) == 0 {
		t.Fatal("no signal published")
	}
	return p.got[len(p.got)-1]
}

func (p *unitSignals) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.got)
}

// testUnitStore runs the UnitStore behaviour every implementation shares.
func testUnitStore(t *testing.T, newStore func(pub UnitPublisher) unitStoreUnderTest) {
	ctx := context.Background()
	t.Run("native", func(t *testing.T) { testUnitStoreNative(t, newStore) })
	fixture := func(t *testing.T) (unitStoreUnderTest, *unitSignals, UnitState) {
		t.Helper()
		pub := &unitSignals{}
		st := newStore(pub)
		r := aet42
		u, err := st.CreateRef(ctx, "prj_a", &r, false)
		if err != nil {
			t.Fatal(err)
		}
		return st, pub, u
	}
	appendOK := func(t *testing.T, st UnitStore, unit ident.ID, evs ...UnitEvent) UnitState {
		t.Helper()
		s, err := st.Append(ctx, unit, evs...)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	t.Run("Create mints a unit", func(t *testing.T) {
		st, pub, u := fixture(t)
		if u.ID.Kind() != ident.WorkUnit || u.Seq != 1 || u.Status != UnitBacklog || u.Project != "prj_a" || *u.Ref != aet42 {
			t.Fatalf("created %+v", u)
		}
		evs := st.Events(u.ID, 0, 0)
		if len(evs) != 1 || evs[0].Kind != KindUnitCreated || evs[0].Seq != 1 || evs[0].Source != UnitSourceJam {
			t.Fatalf("events = %+v", evs)
		}
		s := pub.last(t)
		want := signal.Unit{Unit: string(u.ID), Projects: []string{"prj_a"}, Key: "AET-42", Kind: string(KindUnitCreated), Seq: 1}
		if s.ID != signal.UnitID(string(u.ID), 1) || s.Source != signal.SourceUnit || !unitBlockEqual(*s.Unit, want) || s.Validate() != nil {
			t.Fatalf("signal = %+v %+v", s, s.Unit)
		}
	})

	t.Run("Create with a held ref returns its unit", func(t *testing.T) {
		st, pub, u := fixture(t)
		n := pub.count()
		r := aet42
		again, err := st.CreateRef(ctx, "prj_b", &r, false)
		if err != nil || again.ID != u.ID {
			t.Fatalf("Create again = %s, %v; want %s", again.ID, err, u.ID)
		}
		byIssue, err := st.CreateRef(ctx, "prj_a", &UnitRef{Connection: "linear", Key: "AET-99", Issue: aet42.Issue}, false)
		if err != nil || byIssue.ID != u.ID {
			t.Fatalf("Create by its issue id = %s, %v; want %s", byIssue.ID, err, u.ID)
		}
		if pub.count() != n {
			t.Error("a Create that made nothing published a signal")
		}
		other, err := st.CreateRef(ctx, "prj_a", &UnitRef{Connection: "github", Key: "AET-42"}, false)
		if err != nil || other.ID == u.ID {
			t.Fatalf("Create on another connection = %s, %v", other.ID, err)
		}
		a, _ := st.CreateRef(ctx, "prj_a", nil, false)
		b, _ := st.CreateRef(ctx, "prj_a", nil, false)
		if a.ID == b.ID || a.Ref != nil {
			t.Fatalf("two native units: %+v, %+v", a, b)
		}
		if _, err := st.CreateRef(ctx, "prj_a", &UnitRef{Connection: "linear"}, false); err == nil {
			t.Error("Create with no key succeeded")
		}
	})

	t.Run("an event id appends once", func(t *testing.T) {
		st, pub, u := fixture(t)
		obs := observed(1, UnitReady)
		obs.ID = ObservedEventID("linear", aet42.Issue, minute(1))
		s := appendOK(t, st, u.ID, obs, claimed("ses_a"))
		n := pub.count()
		again := appendOK(t, st, u.ID, obs, claimed("ses_a"))
		if again.Seq != s.Seq || len(st.Events(u.ID, 0, 0)) != 3 || pub.count() != n {
			t.Fatalf("a re-append appended: seq %d, want %d; %d events", again.Seq, s.Seq, len(st.Events(u.ID, 0, 0)))
		}
		// One batch that holds an id twice appends it once.
		s = appendOK(t, st, u.ID, jamEv(WorkerStartedData{Session: "ses_a"}), jamEv(WorkerStartedData{Session: "ses_a"}))
		if s.Seq != 4 {
			t.Fatalf("seq = %d, want 4", s.Seq)
		}
		// A fresh id each time for events with none.
		appendOK(t, st, u.ID, reported(ReportInReview))
		if s := appendOK(t, st, u.ID, reported(ReportInReview)); s.Seq != 6 {
			t.Fatalf("seq = %d, want 6", s.Seq)
		}
		evs := st.Events(u.ID, 4, 0)
		if evs[0].ID == "" || evs[0].ID == evs[1].ID {
			t.Fatalf("fresh ids %q, %q", evs[0].ID, evs[1].ID)
		}
	})

	t.Run("AppendAt is conditional", func(t *testing.T) {
		st, pub, u := fixture(t)
		s, err := st.AppendAt(ctx, u.ID, 1, observed(1, UnitReady))
		if err != nil || s.Seq != 2 {
			t.Fatalf("AppendAt at the current seq = %d, %v", s.Seq, err)
		}
		n := pub.count()
		if _, err := st.AppendAt(ctx, u.ID, 1, claimed("ses_a")); !errors.Is(err, ErrUnitMoved) {
			t.Fatalf("AppendAt at an old seq = %v, want ErrUnitMoved", err)
		}
		if got, _ := st.Unit(u.ID); got.Seq != 2 || got.Claim != nil || pub.count() != n || len(st.OutboxRows(u.ID)) != 0 {
			t.Fatalf("a refused AppendAt changed the unit: %+v", got)
		}
		// Two claims read at one seq: only the first wins.
		if _, err := st.AppendAt(ctx, u.ID, 2, claimed("ses_a")); err != nil {
			t.Fatal(err)
		}
		if _, err := st.AppendAt(ctx, u.ID, 2, claimed("ses_b")); !errors.Is(err, ErrUnitMoved) {
			t.Fatalf("the second claim = %v, want ErrUnitMoved", err)
		}
		// A retry of events the unit holds succeeds, wherever the stream is.
		if s, err := st.AppendAt(ctx, u.ID, 2, claimed("ses_a")); err != nil || s.Seq != 3 {
			t.Fatalf("a retried AppendAt = %d, %v", s.Seq, err)
		}
	})

	t.Run("ci.changed sets its PR's ci", func(t *testing.T) {
		st, _, u := fixture(t)
		const pr = "https://github.com/acme/app/pull/12"
		appendOK(t, st, u.ID, NewUnitEvent(UnitSourceJam, minute(1), UnitReportedData{State: ReportInReview, PR: pr, Session: "ses_a"}))
		// ciAt appends d as the PR watcher does: at the seq it read, and
		// only when d changes the PR's ci.
		ciAt := func(n int, d CIChangedData) (UnitState, bool) {
			t.Helper()
			s, _ := st.Unit(u.ID)
			if !s.PRs[0].CI.Changes(d) {
				return s, false
			}
			s, err := st.AppendAt(ctx, u.ID, s.Seq, NewUnitEvent("github", minute(n), d))
			if err != nil {
				t.Fatal(err)
			}
			return s, true
		}
		if s, _ := st.Unit(u.ID); s.PRs[0].CI != nil {
			t.Fatalf("ci before any ci.changed = %+v", s.PRs[0].CI)
		}
		d := CIChangedData{URL: pr, SHA: "aaa", Result: CIPending, Link: "https://github.com/acme/app/pull/12/checks"}
		s, ok := ciAt(2, d)
		want := UnitCI{Result: CIPending, SHA: "aaa", Link: d.Link, ChangedAt: minute(2)}
		if !ok || !reflect.DeepEqual(*s.PRs[0].CI, want) {
			t.Fatalf("ci = %+v, %v; want %+v", s.PRs[0].CI, ok, want)
		}
		// A new result.
		d.Result, d.Failed = CIFailing, []string{"gate", "lint"}
		s, ok = ciAt(3, d)
		want = UnitCI{Result: CIFailing, SHA: "aaa", Failed: []string{"gate", "lint"}, Link: d.Link, ChangedAt: minute(3)}
		if !ok || !reflect.DeepEqual(*s.PRs[0].CI, want) {
			t.Fatalf("ci = %+v, %v; want %+v", s.PRs[0].CI, ok, want)
		}
		// The same result appends nothing.
		n := len(st.Events(u.ID, 0, 0))
		if _, ok := ciAt(4, d); ok || len(st.Events(u.ID, 0, 0)) != n {
			t.Fatalf("the same result appended: %d events, want %d", len(st.Events(u.ID, 0, 0)), n)
		}
		// A new sha, with the same result.
		d.SHA = "bbb"
		s, ok = ciAt(5, d)
		want = UnitCI{Result: CIFailing, SHA: "bbb", Failed: []string{"gate", "lint"}, Link: d.Link, ChangedAt: minute(5)}
		if !ok || !reflect.DeepEqual(*s.PRs[0].CI, want) {
			t.Fatalf("ci = %+v, %v; want %+v", s.PRs[0].CI, ok, want)
		}
		if got, _ := st.Unit(u.ID); !reflect.DeepEqual(*got.PRs[0].CI, want) {
			t.Fatalf("stored ci = %+v, want %+v", got.PRs[0].CI, want)
		}
		// One for a PR the unit doesn't have sets nothing.
		s = appendOK(t, st, u.ID, NewUnitEvent("github", minute(6), CIChangedData{URL: "https://github.com/acme/app/pull/99", SHA: "c", Result: CIPassing}))
		if len(s.PRs) != 1 || !reflect.DeepEqual(*s.PRs[0].CI, want) {
			t.Fatalf("PRs = %+v", s.PRs)
		}
	})

	t.Run("an append is checked", func(t *testing.T) {
		st, _, u := fixture(t)
		if _, err := st.Append(ctx, "wrk_none", claimed("ses_a")); !errors.Is(err, ErrNotFound) {
			t.Errorf("Append to no unit = %v, want ErrNotFound", err)
		}
		bad := claimed("ses_a")
		bad.Kind = KindUnitReported
		if _, err := st.Append(ctx, u.ID, reported(ReportDone), bad); err == nil {
			t.Error("an event whose data isn't its kind's appended")
		}
		if _, err := st.Append(ctx, u.ID, created()); err == nil {
			t.Error("a unit.created appended")
		}
		if got, _ := st.Unit(u.ID); got.Seq != 1 {
			t.Errorf("a refused batch appended: seq %d", got.Seq)
		}
	})

	t.Run("an append fills the event", func(t *testing.T) {
		st, _, u := fixture(t)
		ev := UnitEvent{Kind: KindIssueBack, Data: IssueBackData{}}
		appendOK(t, st, u.ID, ev)
		got := st.Events(u.ID, 1, 0)[0]
		if got.Unit != u.ID || got.Seq != 2 || got.ID == "" || got.Source != UnitSourceJam || got.At.IsZero() || got.Recorded.IsZero() {
			t.Fatalf("appended %+v", got)
		}
	})

	t.Run("outbox rows", func(t *testing.T) {
		st, _, u := fixture(t)
		appendOK(t, st, u.ID, claimed("ses_a"), raiseFailed())
		appendOK(t, st, u.ID, reported(ReportInReview), jamEv(UnitBlockedData{Session: "ses_b", Reason: "its session ended unfinished"}))
		appendOK(t, st, u.ID, pushed(1, UnitInProgress), observed(1, UnitInProgress), jamEv(WorkerStartedData{Session: "ses_c"}))
		appendOK(t, st, u.ID, claimed("ses_a")) // held: no row
		rows := st.OutboxRows(u.ID)
		type row struct {
			seq int64
			op  tracker.Op
		}
		var got []row
		for i, r := range rows {
			if r.Unit != u.ID || r.Connection != "linear" || r.ClockFrom.IsZero() || r.NextAt.IsZero() || r.Held || r.Attempts != 0 {
				t.Errorf("row %d = %+v", i, r)
			}
			if i > 0 && r.ID <= rows[i-1].ID {
				t.Errorf("row ids not in order: %d after %d", r.ID, rows[i-1].ID)
			}
			got = append(got, row{r.Seq, r.Op})
		}
		op := tracker.Op{Key: "AET-42", Issue: "uuid-42"}
		move := func(st status.BoardRole) tracker.Op { o := op; o.Status = st; return o }
		comment := func(s string) tracker.Op { o := op; o.Comment = s; return o }
		want := []row{
			{2, move(status.RoleInProgress)},
			{3, comment("Jam couldn't raise a session for this issue (project `prj_a`, role `coder`):\n\n```\nno capacity\n```\n\nFix the cause, then move the ticket back to ready.")},
			{3, move(status.RoleNeedsInput)},
			{4, move(status.RoleInReview)},
			{5, comment("Jam marked this issue blocked: its session ended unfinished")},
			{5, move(status.RoleBlocked)},
		}
		if !slices.Equal(got, want) {
			t.Fatalf("rows =\n%+v\nwant\n%+v", got, want)
		}
	})

	t.Run("the adapter reads, saves and counts its outbox", func(t *testing.T) {
		st, _, u := fixture(t)
		appendOK(t, st, u.ID, claimed("ses_a"), raiseFailed())
		open := st.OutboxOpen("linear")
		if len(open) != 3 || open[0].Op.Status != status.RoleInProgress || open[2].Op.Status != status.RoleNeedsInput {
			t.Fatalf("open = %+v", open)
		}
		if other := st.OutboxOpen("github"); len(other) != 0 {
			t.Fatalf("another connection's rows: %+v", other)
		}
		now := time.Now().UTC().Truncate(time.Microsecond)
		done, held, failed := open[0], open[1], open[2]
		done.Attempts, done.DoneAt = 1, now
		held.Held, held.Attempts, held.NextAt, held.ClockFrom, held.Error = true, 2, now.Add(time.Hour), now, "unreachable"
		failed.FailedAt, failed.Error = now, "gave up"
		for _, r := range []OutboxRow{done, held, failed} {
			if err := st.UpdateOutboxRow(ctx, r); err != nil {
				t.Fatal(err)
			}
		}
		if c := st.OutboxCounts("linear"); c != (OutboxCounts{Held: 1, Failed: 1}) {
			t.Errorf("counts = %+v", c)
		}
		open = st.OutboxOpen("linear")
		if len(open) != 1 || open[0].ID != held.ID || !open[0].Held || open[0].Attempts != 2 || !open[0].NextAt.Equal(held.NextAt) ||
			!open[0].ClockFrom.Equal(now) || open[0].Error != "unreachable" {
			t.Fatalf("open after the updates = %+v, want %+v", open, held)
		}
		held.ID = 1 << 40
		if err := st.UpdateOutboxRow(ctx, held); !errors.Is(err, ErrNotFound) {
			t.Errorf("updating a row that isn't there: %v", err)
		}
	})

	t.Run("a native unit has no outbox rows", func(t *testing.T) {
		st := newStore(nil)
		u, err := st.CreateRef(ctx, "prj_a", nil, false)
		if err != nil {
			t.Fatal(err)
		}
		appendOK(t, st, u.ID, claimed("ses_a"), raiseFailed(), reported(ReportDone))
		if rows := st.OutboxRows(u.ID); len(rows) != 0 {
			t.Fatalf("rows = %+v", rows)
		}
	})

	t.Run("a changed key is an alias", func(t *testing.T) {
		st, pub, u := fixture(t)
		s := appendOK(t, st, u.ID, NewUnitEvent("linear", minute(1), IssueObservedData{Updated: minute(1), Key: ptrTo("BLD-3")}))
		if s.Ref.Key != "BLD-3" {
			t.Fatalf("ref = %+v", s.Ref)
		}
		if got := pub.last(t).Unit.Key; got != "BLD-3" {
			t.Errorf("signal key = %q, want the new key", got)
		}
		for _, key := range []string{"BLD-3", "AET-42"} {
			if got, ok := st.UnitByRef("linear", key); !ok || got.ID != u.ID {
				t.Errorf("UnitByRef(%s) = %s, %v; want %s", key, got.ID, ok, u.ID)
			}
		}
		if got, ok := st.UnitByIssue("linear", "uuid-42"); !ok || got.ID != u.ID {
			t.Errorf("UnitByIssue = %s, %v", got.ID, ok)
		}
		if _, ok := st.UnitByRef("github", "AET-42"); ok {
			t.Error("an alias found on another connection")
		}
		// Linear gives AET-42 to another issue: its unit's current key wins
		// over the alias.
		other, err := st.CreateRef(ctx, "prj_a", &UnitRef{Connection: "linear", Key: "AET-42", Issue: "uuid-77"}, false)
		if err != nil || other.ID == u.ID {
			t.Fatalf("Create AET-42 for another issue = %s, %v", other.ID, err)
		}
		if got, _ := st.UnitByRef("linear", "AET-42"); got.ID != other.ID {
			t.Errorf("UnitByRef(AET-42) = %s, want the unit that holds it now, %s", got.ID, other.ID)
		}
		// When that unit's key changes in turn, the key is its alias.
		appendOK(t, st, other.ID, NewUnitEvent("linear", minute(1), IssueObservedData{Updated: minute(1), Key: ptrTo("OPS-1")}))
		if got, _ := st.UnitByRef("linear", "AET-42"); got.ID != other.ID {
			t.Errorf("UnitByRef(AET-42) = %s, want its last holder, %s", got.ID, other.ID)
		}
	})

	t.Run("a unit takes back a key it held", func(t *testing.T) {
		st, _, u := fixture(t)
		appendOK(t, st, u.ID, NewUnitEvent("linear", minute(1), IssueObservedData{Updated: minute(1), Key: ptrTo("BLD-3")}))
		appendOK(t, st, u.ID, NewUnitEvent("linear", minute(2), IssueObservedData{Updated: minute(2), Key: ptrTo("AET-42")}))
		for _, key := range []string{"AET-42", "BLD-3"} {
			if got, ok := st.UnitByRef("linear", key); !ok || got.ID != u.ID {
				t.Errorf("UnitByRef(%s) = %s, %v; want %s", key, got.ID, ok, u.ID)
			}
		}
	})

	t.Run("two units never share a ref", func(t *testing.T) {
		st, _, u := fixture(t)
		other, err := st.CreateRef(ctx, "prj_a", &UnitRef{Connection: "linear", Key: "AET-43", Issue: "uuid-43"}, false)
		if err != nil {
			t.Fatal(err)
		}
		for name, d := range map[string]IssueObservedData{
			"key":   {Updated: minute(1), Key: ptrTo("AET-42")},
			"issue": {Updated: minute(1), Issue: ptrTo("uuid-42")},
		} {
			if _, err := st.Append(ctx, other.ID, NewUnitEvent("linear", minute(1), d)); !errors.Is(err, ErrUnitRefTaken) {
				t.Errorf("taking another unit's %s = %v, want ErrUnitRefTaken", name, err)
			}
		}
		if got, _ := st.UnitByRef("linear", "AET-42"); got.ID != u.ID {
			t.Errorf("AET-42 is now %s's", got.ID)
		}
		if got, _ := st.Unit(other.ID); got.Seq != 1 {
			t.Errorf("a refused append appended: seq %d", got.Seq)
		}
	})

	t.Run("two repositories' issue #3 are two units", func(t *testing.T) {
		st := newStore(nil)
		proj, err := st.CreateRef(ctx, "prj_a", &UnitRef{Connection: "gitlab", Key: "grp/proj#3", Issue: "1003"}, false)
		if err != nil {
			t.Fatal(err)
		}
		other, err := st.CreateRef(ctx, "", &UnitRef{Connection: "gitlab", Key: "grp/other#3", Issue: "2003"}, true)
		if err != nil {
			t.Fatal(err)
		}
		if proj.ID == other.ID {
			t.Fatalf("grp/other#3 got grp/proj#3's unit %s", proj.ID)
		}
		for key, want := range map[string]ident.ID{"grp/proj#3": proj.ID, "grp/other#3": other.ID} {
			if got, ok := st.UnitByRef("gitlab", key); !ok || got.ID != want {
				t.Errorf("UnitByRef(%s) = %s, %v; want %s", key, got.ID, ok, want)
			}
		}
		for issue, want := range map[string]ident.ID{"1003": proj.ID, "2003": other.ID} {
			if got, ok := st.UnitByIssue("gitlab", issue); !ok || got.ID != want {
				t.Errorf("UnitByIssue(%s) = %s, %v; want %s", issue, got.ID, ok, want)
			}
		}
	})

	t.Run("a backfilled unit's first observation sets its issue id", func(t *testing.T) {
		st := newStore(nil)
		u, err := st.CreateRef(ctx, "prj_a", &UnitRef{Connection: "linear", Key: "AET-42"}, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := st.UnitByIssue("linear", "uuid-42"); ok {
			t.Fatal("found by an issue id it doesn't have")
		}
		appendOK(t, st, u.ID, NewUnitEvent("linear", unitT0, IssueObservedData{Issue: ptrTo("uuid-42")}))
		if got, ok := st.UnitByIssue("linear", "uuid-42"); !ok || got.ID != u.ID {
			t.Fatalf("UnitByIssue = %s, %v", got.ID, ok)
		}
	})

	t.Run("List filters", func(t *testing.T) {
		st := newStore(nil)
		mk := func(project ident.ID, key string, reference bool, evs ...UnitEvent) ident.ID {
			var ref *UnitRef
			if key != "" {
				ref = &UnitRef{Connection: "linear", Key: key}
			}
			u, err := st.CreateRef(ctx, project, ref, reference)
			if err != nil {
				t.Fatal(err)
			}
			if len(evs) > 0 {
				appendOK(t, st, u.ID, evs...)
			}
			return u.ID
		}
		dispatchable := NewUnitEvent("linear", minute(3), IssueObservedData{Updated: minute(3), Status: ptrTo(UnitReady), Labels: ptrTo([]string{"dispatch:go"})})
		ready := mk("prj_a", "AET-1", false, dispatchable)
		unlabeled := mk("prj_a", "AET-2", false, observed(1, UnitReady))
		gone := mk("prj_a", "AET-3", false, observed(1, UnitReady), jamEv(IssueGoneData{Reason: GoneOutOfScope}))
		ref := mk("", "OPS-1", true)
		otherProject := mk("prj_b", "AET-4", false, observed(1, UnitReady))
		native := mk("prj_a", "", false)
		ids := func(f UnitFilter) []ident.ID {
			var out []ident.ID
			for _, s := range st.List(f) {
				out = append(out, s.ID)
			}
			return out
		}
		cases := []struct {
			name string
			f    UnitFilter
			want []ident.ID
		}{
			{"all, oldest first", UnitFilter{}, []ident.ID{ready, unlabeled, gone, ref, otherProject, native}},
			{"a project", UnitFilter{Project: "prj_a"}, []ident.ID{ready, unlabeled, gone, native}},
			{"ready to dispatch", UnitFilter{Project: "prj_a", Connection: "linear", Statuses: []UnitStatus{UnitReady}, Dispatch: ptrTo(true), Reference: ptrTo(false), Gone: ptrTo(false)}, []ident.ID{ready}},
			{"ready, any label", UnitFilter{Statuses: []UnitStatus{UnitReady}, Gone: ptrTo(false)}, []ident.ID{ready, unlabeled, otherProject}},
			{"gone", UnitFilter{Gone: ptrTo(true)}, []ident.ID{gone}},
			{"reference", UnitFilter{Reference: ptrTo(true)}, []ident.ID{ref}},
			{"updated since", UnitFilter{UpdatedSince: minute(2)}, []ident.ID{ready}},
			{"backlog", UnitFilter{Statuses: []UnitStatus{UnitBacklog}}, []ident.ID{ref, native}},
			{"limited, oldest first", UnitFilter{Project: "prj_a", Limit: 2}, []ident.ID{ready, unlabeled}},
		}
		for _, c := range cases {
			if got := ids(c.f); !slices.Equal(got, c.want) {
				t.Errorf("%s: List = %v, want %v", c.name, got, c.want)
			}
		}
	})

	t.Run("List busy", func(t *testing.T) {
		st := newStore(nil)
		mk := func(key string, evs ...UnitEvent) ident.ID {
			u, err := st.CreateRef(ctx, "prj_a", &UnitRef{Connection: "linear", Key: key}, false)
			if err != nil {
				t.Fatal(err)
			}
			if len(evs) > 0 {
				appendOK(t, st, u.ID, evs...)
			}
			return u.ID
		}
		mk("AET-1", observed(1, UnitReady))
		claim := mk("AET-2", observed(1, UnitReady), claimed("ses_a"))
		worker := mk("AET-3", observed(1, UnitInProgress), jamEv(WorkerStartedData{Session: "ses_b"}))
		mk("AET-4", observed(1, UnitDone), jamEv(WorkerStartedData{Session: "ses_c"}), jamEv(WorkerStoppedData{Session: "ses_c", Reason: ReleaseEnded}))
		var got []ident.ID
		for _, s := range st.List(UnitFilter{Project: "prj_a", Busy: true}) {
			got = append(got, s.ID)
		}
		if want := []ident.ID{claim, worker}; !slices.Equal(got, want) {
			t.Errorf("List busy = %v, want %v", got, want)
		}
	})

	t.Run("Events pages", func(t *testing.T) {
		st, _, u := fixture(t)
		appendOK(t, st, u.ID, observed(1, UnitReady), claimed("ses_a"), reported(ReportInReview), reported(ReportDone))
		seqs := func(evs []UnitEvent) []int64 {
			var out []int64
			for _, e := range evs {
				out = append(out, e.Seq)
			}
			return out
		}
		if got := seqs(st.Events(u.ID, 0, 2)); !slices.Equal(got, []int64{1, 2}) {
			t.Errorf("first page = %v", got)
		}
		if got := seqs(st.Events(u.ID, 2, 2)); !slices.Equal(got, []int64{3, 4}) {
			t.Errorf("second page = %v", got)
		}
		if got := seqs(st.Events(u.ID, 4, 2)); !slices.Equal(got, []int64{5}) {
			t.Errorf("last page = %v", got)
		}
		if got := st.Events(u.ID, 5, 2); len(got) != 0 {
			t.Errorf("past the end = %v", got)
		}
		if got := st.Events("wrk_none", 0, 0); got != nil {
			t.Errorf("no unit = %v", got)
		}
	})

	t.Run("UnitByLog finds the newest unit holding a log", func(t *testing.T) {
		st, _, a := fixture(t)
		log := st.newLog(t)
		if _, ok := st.UnitByLog(log); ok {
			t.Fatal("UnitByLog before any unit has the log: want none")
		}
		if _, ok := st.UnitByLog(""); ok {
			t.Fatal(`UnitByLog("") found a unit without a log`)
		}
		if err := st.SetUnitLog(ctx, a.ID, log); err != nil {
			t.Fatal(err)
		}
		if got, ok := st.UnitByLog(log); !ok || got.ID != a.ID || got.Log != log {
			t.Fatalf("UnitByLog = %+v, %v", got, ok)
		}
		b, err := st.CreateRef(ctx, "prj_a", &UnitRef{Connection: "linear", Key: "AET-43"}, false)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.SetUnitLog(ctx, b.ID, log); err != nil {
			t.Fatal(err)
		}
		if got, _ := st.UnitByLog(log); got.ID != b.ID {
			t.Fatalf("UnitByLog = %s, want the newest unit %s", got.ID, b.ID)
		}
		if got, _ := st.UnitByLog(st.newLog(t)); got.ID != "" {
			t.Fatalf("UnitByLog of another log = %s, want none", got.ID)
		}
	})

	t.Run("the state is a copy", func(t *testing.T) {
		st, _, u := fixture(t)
		s := appendOK(t, st, u.ID, NewUnitEvent("linear", minute(1), IssueObservedData{Updated: minute(1), Labels: ptrTo([]string{"a"})}))
		s.Labels[0], s.Ref.Key = "changed", "changed"
		if got, _ := st.Unit(u.ID); got.Labels[0] != "a" || got.Ref.Key != "AET-42" {
			t.Fatalf("changing a returned state changed the store's: %+v", got)
		}
	})

	t.Run("the events are copies", func(t *testing.T) {
		st, _, u := fixture(t)
		labels := []string{"a"}
		appendOK(t, st, u.ID, NewUnitEvent("linear", minute(1), IssueObservedData{Updated: minute(1), Labels: &labels}))
		failed := []string{"gate"}
		appendOK(t, st, u.ID, NewUnitEvent("github", minute(2), CIChangedData{URL: "https://github.com/acme/app/pull/12", SHA: "a", Result: CIFailing, Failed: failed}))
		labels[0], failed[0] = "changed", "changed"
		*st.Events(u.ID, 1, 1)[0].Data.(IssueObservedData).Labels = nil
		st.Events(u.ID, 0, 1)[0].Data.(UnitCreatedData).Ref.Key = "changed"
		st.Events(u.ID, 2, 1)[0].Data.(CIChangedData).Failed[0] = "changed"
		evs := st.Events(u.ID, 0, 0)
		if got := *evs[1].Data.(IssueObservedData).Labels; !slices.Equal(got, []string{"a"}) {
			t.Errorf("stored labels = %v, want [a]", got)
		}
		if got := evs[0].Data.(UnitCreatedData).Ref.Key; got != "AET-42" {
			t.Errorf("stored key = %q, want AET-42", got)
		}
		if got := evs[2].Data.(CIChangedData).Failed; !slices.Equal(got, []string{"gate"}) {
			t.Errorf("stored failed = %v, want [gate]", got)
		}
	})

	t.Run("a signal names the last event and its projects", func(t *testing.T) {
		st, pub, u := fixture(t)
		ref, err := st.CreateRef(ctx, "", &UnitRef{Connection: "linear", Key: "OPS-3"}, true)
		if err != nil {
			t.Fatal(err)
		}
		if got := pub.last(t).Unit.Projects; len(got) != 0 {
			t.Errorf("an unblocking reference unit's projects = %v", got)
		}
		blocks := NewUnitEvent("linear", minute(1), IssueObservedData{Updated: minute(1), Blockers: ptrTo([]ident.ID{ref.ID})})
		appendOK(t, st, u.ID, blocks)
		r2 := UnitRef{Connection: "linear", Key: "CORE-1"}
		other, _ := st.CreateRef(ctx, "prj_c", &r2, false)
		appendOK(t, st, other.ID, blocks)
		s := appendOK(t, st, ref.ID, observed(1, UnitDone), jamEv(IssueGoneData{Reason: GoneOutOfScope}))
		sig := pub.last(t)
		want := signal.Unit{Unit: string(ref.ID), Projects: []string{"prj_a", "prj_c"}, Key: "OPS-3", Kind: string(KindIssueGone), Seq: s.Seq}
		if !unitBlockEqual(*sig.Unit, want) || sig.ID != signal.UnitID(string(ref.ID), s.Seq) {
			t.Fatalf("signal = %s %+v, want %+v", sig.ID, *sig.Unit, want)
		}
	})
}

func unitBlockEqual(a, b signal.Unit) bool {
	return a.Unit == b.Unit && slices.Equal(a.Projects, b.Projects) && a.Key == b.Key && a.Kind == b.Kind && a.Seq == b.Seq && a.Truncated == b.Truncated
}
