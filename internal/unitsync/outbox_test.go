package unitsync

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/aethons-tools/cove/internal/tracker"
)

// pushAdapter is a tracker.Adapter whose Push records each op and answers
// with fail's error (nil fail: success).
type pushAdapter struct {
	mu     sync.Mutex
	pushed []tracker.Op
	fail   func(op tracker.Op) error
}

func (a *pushAdapter) Changes(context.Context, tracker.Cursor) ([]tracker.Issue, tracker.Cursor, error) {
	return nil, tracker.Cursor{}, nil
}
func (a *pushAdapter) Snapshot(context.Context, time.Time) ([]tracker.Issue, error) { return nil, nil }
func (a *pushAdapter) Issues(context.Context, []string, bool) ([]tracker.Issue, error) {
	return nil, nil
}
func (a *pushAdapter) Comments(context.Context, string) ([]scheduler.Comment, error) {
	return nil, nil
}

func (a *pushAdapter) Push(_ context.Context, op tracker.Op) error {
	a.mu.Lock()
	fail := a.fail
	a.pushed = append(a.pushed, op)
	a.mu.Unlock()
	if fail != nil {
		return fail(op)
	}
	return nil
}

func (a *pushAdapter) ops() []tracker.Op {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.pushed)
}

// outboxRig is an Outbox over the in-memory store and a pushAdapter, on a
// clock the test moves.
type outboxRig struct {
	t       *testing.T
	ctx     context.Context
	store   *jam.MemUnitStore
	adapter *pushAdapter
	outbox  *Outbox
	now     time.Time
	posted  []string // work-log entries
	updated time.Time
}

func newOutboxRig(t *testing.T) *outboxRig {
	r := &outboxRig{t: t, ctx: t.Context(), store: jam.NewMemUnitStore(nil, nil), adapter: &pushAdapter{}}
	// The store stamps rows with the wall clock, so the rig's clock starts
	// just after it: a new row is due.
	r.now = time.Now().Add(time.Second)
	r.updated = r.now.Add(-time.Hour)
	var mu sync.Mutex
	post := func(_ context.Context, u jam.UnitState, text string) error {
		mu.Lock()
		defer mu.Unlock()
		r.posted = append(r.posted, u.Ref.Key+": "+text)
		return nil
	}
	r.outbox = NewOutbox("linear", r.adapter, r.store, r.store, tracker.NewGate(), post, nil)
	r.outbox.now = func() time.Time { return r.now }
	return r
}

func (r *outboxRig) advance(d time.Duration) { r.now = r.now.Add(d) }

func (r *outboxRig) unit(key string) ident.ID {
	r.t.Helper()
	u, err := r.store.CreateRef(r.ctx, "prj_a", &jam.UnitRef{Connection: "linear", Key: key, Issue: "id-" + key}, false)
	if err != nil {
		r.t.Fatal(err)
	}
	return u.ID
}

func (r *outboxRig) append(unit ident.ID, d any) jam.UnitState {
	r.t.Helper()
	st, err := r.store.Append(r.ctx, unit, jam.NewUnitEvent(jam.UnitSourceJam, r.now, d))
	if err != nil {
		r.t.Fatal(err)
	}
	return st
}

// observe appends an issue.observed of status, updated at updated.
func (r *outboxRig) observeAt(unit ident.ID, status jam.UnitStatus, updated time.Time) jam.UnitState {
	r.t.Helper()
	st, _ := r.store.Unit(unit)
	ev := jam.NewUnitEvent("linear", r.now, jam.IssueObservedData{Updated: updated, Status: &status})
	ev.ID = jam.ObservedEventID("linear", st.Ref.Issue, updated)
	st, err := r.store.Append(r.ctx, unit, ev)
	if err != nil {
		r.t.Fatal(err)
	}
	return st
}

// observe appends an issue.observed of status, updated after every earlier one.
func (r *outboxRig) observe(unit ident.ID, status jam.UnitStatus) jam.UnitState {
	r.updated = r.updated.Add(time.Minute)
	return r.observeAt(unit, status, r.updated)
}

func (r *outboxRig) claim(unit ident.ID, session ident.ID) jam.UnitState {
	return r.append(unit, jam.UnitClaimedData{Session: session, Role: "coder"})
}

func (r *outboxRig) state(unit ident.ID) jam.UnitState {
	st, _ := r.store.Unit(unit)
	return st
}

func (r *outboxRig) kinds(unit ident.ID) []jam.UnitEventKind {
	var ks []jam.UnitEventKind
	for _, ev := range r.store.Events(unit, 0, 0) {
		ks = append(ks, ev.Kind)
	}
	return ks
}

func (r *outboxRig) count(unit ident.ID, kind jam.UnitEventKind) int {
	n := 0
	for _, k := range r.kinds(unit) {
		if k == kind {
			n++
		}
	}
	return n
}

func move(key string, to jam.UnitStatus) tracker.Op {
	return tracker.Op{Key: key, Issue: "id-" + key, Status: status.BoardRole(to)}
}

func statuses(echoes []jam.UnitEcho) []jam.UnitStatus {
	var out []jam.UnitStatus
	for _, e := range echoes {
		out = append(out, e.Status)
	}
	return out
}

// A raise that fails before the claim's move is pushed: the unit's rows go
// in order, and the claim's move coming back doesn't undo needs-input.
func TestOutboxFastRaiseFailure(t *testing.T) {
	r := newOutboxRig(t)
	u := r.unit("AET-1")
	r.claim(u, "ses_1")
	r.append(u, jam.RaiseFailedData{Session: "ses_1", Role: "coder", Error: "no capacity"})

	r.outbox.Pass(r.ctx)

	ops := r.adapter.ops()
	if len(ops) != 3 || ops[0] != move("AET-1", jam.UnitInProgress) || ops[1].Comment == "" || ops[2] != move("AET-1", jam.UnitNeedsInput) {
		t.Fatalf("pushed %+v, want the claim's move, the comment, then needs-input", ops)
	}
	if got := r.count(u, jam.KindPushStarted); got != 3 {
		t.Errorf("push.started appended %d times, want 3", got)
	}
	st := r.state(u)
	if got := statuses(st.Echoes); !slices.Equal(got, []jam.UnitStatus{jam.UnitInProgress, jam.UnitNeedsInput}) {
		t.Errorf("echoes %v", got)
	}

	st = r.observe(u, jam.UnitInProgress) // the claim's move comes back
	if st.Status != jam.UnitNeedsInput || !slices.Equal(statuses(st.Echoes), []jam.UnitStatus{jam.UnitNeedsInput}) {
		t.Errorf("after the claim's echo: status %s, echoes %v; want needs-input, [needs-input]", st.Status, statuses(st.Echoes))
	}
	st = r.observe(u, jam.UnitNeedsInput)
	if st.Status != jam.UnitNeedsInput || len(st.Echoes) != 0 {
		t.Errorf("after the last echo: status %s, echoes %v", st.Status, statuses(st.Echoes))
	}
	if c := r.outbox.Counts(); c != (jam.OutboxCounts{}) {
		t.Errorf("counts %+v, want none open", c)
	}
}

// A stale read of an old status, out of date by its updated, doesn't
// supersede Jam's move.
func TestOutboxStaleReadDoesNotSupersede(t *testing.T) {
	r := newOutboxRig(t)
	u := r.unit("AET-2")
	r.observe(u, jam.UnitReady)
	stale := r.updated.Add(-30 * time.Second)
	r.claim(u, "ses_1")
	r.observeAt(u, jam.UnitBacklog, stale)

	r.outbox.Pass(r.ctx)

	if ops := r.adapter.ops(); !slices.Equal(ops, []tracker.Op{move("AET-2", jam.UnitInProgress)}) {
		t.Fatalf("pushed %+v, want the claim's move", ops)
	}
	if st := r.state(u); st.Status != jam.UnitInProgress {
		t.Errorf("status %s, want in-progress", st.Status)
	}
}

// Two of Jam's moves to the same status: a read of the first coming back
// between them doesn't supersede the later rows, and each echo is used up
// once.
func TestOutboxDuplicateEchoes(t *testing.T) {
	r := newOutboxRig(t)
	u := r.unit("AET-3")
	r.claim(u, "ses_1")
	r.outbox.Pass(r.ctx)
	r.append(u, jam.RaiseFailedData{Session: "ses_1", Role: "coder", Error: "boom"})
	r.claim(u, "ses_2")
	r.observe(u, jam.UnitInProgress) // the first claim's move, back before the later rows push

	r.outbox.Pass(r.ctx)

	ops := r.adapter.ops()
	want := []tracker.Op{move("AET-3", jam.UnitInProgress), ops[1], move("AET-3", jam.UnitNeedsInput), move("AET-3", jam.UnitInProgress)}
	if !slices.Equal(ops, want) || ops[1].Comment == "" {
		t.Fatalf("pushed %+v, want in-progress, the comment, needs-input, in-progress", ops)
	}
	st := r.state(u)
	if got := statuses(st.Echoes); !slices.Equal(got, []jam.UnitStatus{jam.UnitNeedsInput, jam.UnitInProgress}) {
		t.Fatalf("echoes %v, want [needs-input in-progress]", got)
	}
	st = r.observe(u, jam.UnitInProgress) // the tracker caught up at once: the newest echo and all before it go
	if st.Status != jam.UnitInProgress || len(st.Echoes) != 0 {
		t.Errorf("status %s, echoes %v; want in-progress and none", st.Status, statuses(st.Echoes))
	}
	st = r.observe(u, jam.UnitInProgress)
	if st.Status != jam.UnitInProgress {
		t.Errorf("status %s after a repeat read", st.Status)
	}
}

// A push that keeps failing is retried from 2 s doubling to 5 min, then
// marked failed after 24 hours: push.failed drops its echo, and the unit's
// work log says so.
func TestOutboxFailedPush(t *testing.T) {
	r := newOutboxRig(t)
	r.adapter.fail = func(tracker.Op) error { return errors.New("tracker says no") }
	u := r.unit("AET-4")
	r.claim(u, "ses_1")
	start := r.now

	var waits []time.Duration
	for range 12 {
		next := r.outbox.Pass(r.ctx)
		waits = append(waits, next.Sub(r.now))
		r.now = next
	}
	want := []time.Duration{2, 4, 8, 16, 32, 64, 128, 256, 300, 300, 300, 300}
	for i := range want {
		want[i] *= time.Second
	}
	if !slices.Equal(waits, want) {
		t.Errorf("backoff %v, want %v", waits, want)
	}
	if got := r.count(u, jam.KindPushStarted); got != 1 {
		t.Errorf("push.started appended %d times over retries, want 1", got)
	}
	if st := r.state(u); len(st.Echoes) != 1 {
		t.Fatalf("echoes %v while the row retries", statuses(st.Echoes))
	}
	if c := r.outbox.Counts(); c != (jam.OutboxCounts{Pending: 1}) {
		t.Errorf("counts %+v while retrying", c)
	}

	r.now = start.Add(24 * time.Hour)
	if next := r.outbox.Pass(r.ctx); !next.IsZero() {
		t.Errorf("next %v after the row failed", next)
	}
	rows := r.store.OutboxRows(u)
	if rows[0].FailedAt.IsZero() || rows[0].Error != "tracker says no" {
		t.Errorf("row %+v, want failed with the push's error", rows[0])
	}
	if got := r.kinds(u); got[len(got)-1] != jam.KindPushFailed {
		t.Errorf("events %v, want push.failed last", got)
	}
	if st := r.state(u); len(st.Echoes) != 0 || st.Status != jam.UnitInProgress {
		t.Errorf("echoes %v, status %s; want the echo dropped", statuses(st.Echoes), st.Status)
	}
	if len(r.posted) != 1 || !strings.Contains(r.posted[0], "AET-4: Jam gave up trying to move AET-4 to in-progress") {
		t.Errorf("work log %q", r.posted)
	}
	if c := r.outbox.Counts(); c != (jam.OutboxCounts{Failed: 1}) {
		t.Errorf("counts %+v, want one failed", c)
	}
	n := len(r.adapter.ops())
	r.advance(time.Hour)
	r.outbox.Pass(r.ctx)
	if len(r.adapter.ops()) != n {
		t.Error("a failed row was pushed again")
	}
}

// A push that timed out but landed: Jam marks it failed after 24 hours, and
// the next read counts the tracker's status as a person's move, clearing the
// newer echoes, so the unit holds what the tracker holds.
func TestOutboxTimedOutPushThatLanded(t *testing.T) {
	r := newOutboxRig(t)
	u := r.unit("AET-5")
	r.adapter.fail = func(op tracker.Op) error {
		if op.Status == status.BoardRole(jam.UnitInReview) {
			return context.DeadlineExceeded // it landed; the answer didn't
		}
		return nil
	}
	r.claim(u, "ses_1")
	r.append(u, jam.UnitReportedData{State: string(jam.UnitInReview), Session: "ses_1"})
	start := r.now
	r.outbox.Pass(r.ctx)
	if st := r.state(u); !slices.Equal(statuses(st.Echoes), []jam.UnitStatus{jam.UnitInProgress, jam.UnitInReview}) {
		t.Fatalf("echoes %v", statuses(st.Echoes))
	}

	r.now = start.Add(24 * time.Hour)
	r.outbox.Pass(r.ctx)
	st := r.state(u)
	if got := statuses(st.Echoes); !slices.Equal(got, []jam.UnitStatus{jam.UnitInProgress}) {
		t.Fatalf("echoes %v after the failure, want [in-progress]", got)
	}
	// Meanwhile Jam queues another move, still on its way when the read comes.
	r.adapter.fail = func(tracker.Op) error { return errors.New("down") }
	r.append(u, jam.UnitBlockedData{Session: "ses_1", Reason: "ended"})
	r.outbox.Pass(r.ctx)

	st = r.observe(u, jam.UnitInReview) // the tracker has the push Jam counted as failed
	if st.Status != jam.UnitInReview || len(st.Echoes) != 0 {
		t.Errorf("status %s, echoes %v; want in-review and the newer echoes cleared", st.Status, statuses(st.Echoes))
	}
}

// A person's move in the tracker while a push is pending supersedes it,
// before its first try (no push.started, no echo) or between retries.
func TestOutboxPersonsMoveSupersedes(t *testing.T) {
	t.Run("before the first try", func(t *testing.T) {
		r := newOutboxRig(t)
		u := r.unit("AET-6")
		r.claim(u, "ses_1")
		r.observe(u, jam.UnitCanceled)

		r.outbox.Pass(r.ctx)

		if ops := r.adapter.ops(); len(ops) != 0 {
			t.Errorf("pushed %+v, want nothing", ops)
		}
		if got := r.count(u, jam.KindPushStarted); got != 0 {
			t.Errorf("push.started appended %d times, want none", got)
		}
		rows := r.store.OutboxRows(u)
		if rows[0].DoneAt.IsZero() || !strings.HasPrefix(rows[0].Error, "superseded") {
			t.Errorf("row %+v, want settled as superseded", rows[0])
		}
		if st := r.state(u); st.Status != jam.UnitCanceled || len(st.Echoes) != 0 {
			t.Errorf("status %s, echoes %v", st.Status, statuses(st.Echoes))
		}
	})
	t.Run("between retries", func(t *testing.T) {
		r := newOutboxRig(t)
		u := r.unit("AET-7")
		r.adapter.fail = func(tracker.Op) error { return errors.New("down") }
		r.claim(u, "ses_1")
		next := r.outbox.Pass(r.ctx)
		st := r.observe(u, jam.UnitDone)
		if st.Status != jam.UnitDone || len(st.Echoes) != 0 {
			t.Fatalf("status %s, echoes %v after the person's move", st.Status, statuses(st.Echoes))
		}
		r.adapter.fail = nil
		r.now = next

		r.outbox.Pass(r.ctx)

		if ops := r.adapter.ops(); len(ops) != 1 {
			t.Errorf("pushed %+v, want only the failed first try", ops)
		}
		if c := r.outbox.Counts(); c != (jam.OutboxCounts{}) {
			t.Errorf("counts %+v, want the row settled", c)
		}
		if st := r.state(u); st.Status != jam.UnitDone {
			t.Errorf("status %s, want done", st.Status)
		}
	})
	t.Run("a comment still goes", func(t *testing.T) {
		r := newOutboxRig(t)
		u := r.unit("AET-8")
		r.append(u, jam.UnitBlockedData{Session: "ses_1", Reason: "ended"})
		r.observe(u, jam.UnitReady)

		r.outbox.Pass(r.ctx)

		if ops := r.adapter.ops(); len(ops) != 1 || ops[0].Comment == "" {
			t.Errorf("pushed %+v, want the comment only", ops)
		}
	})
}

// A gone unit's rows are held, retrying none, until issue.back, which
// pushes them and restarts their 24-hour clock.
func TestOutboxHoldsAGoneUnitsRows(t *testing.T) {
	r := newOutboxRig(t)
	u := r.unit("AET-9")
	r.adapter.fail = func(tracker.Op) error { return errors.New("down") }
	r.claim(u, "ses_1")
	r.outbox.Pass(r.ctx) // one failed try, so the row has started
	r.advance(20 * time.Hour)
	r.append(u, jam.IssueGoneData{Reason: jam.GoneOutOfScope})
	goneAt := r.now

	next := r.outbox.Pass(r.ctx)
	if !next.Equal(goneAt.Add(24 * time.Hour)) {
		t.Errorf("next %v, want 24 hours after issue.gone", next)
	}
	if c := r.outbox.Counts(); c != (jam.OutboxCounts{Held: 1}) {
		t.Errorf("counts %+v, want one held", c)
	}
	r.advance(10 * time.Hour) // past the row's own 24 hours, but held
	r.outbox.Pass(r.ctx)
	if n := len(r.adapter.ops()); n != 1 {
		t.Errorf("pushed %d times while held, want only the first try", n)
	}

	r.append(u, jam.IssueBackData{})
	r.outbox.Pass(r.ctx) // fails again, on a fresh clock
	rows := r.store.OutboxRows(u)
	if rows[0].Held || !rows[0].ClockFrom.Equal(r.now) || !rows[0].FailedAt.IsZero() {
		t.Fatalf("row %+v, want released with its clock from now", rows[0])
	}
	if n := len(r.adapter.ops()); n != 2 {
		t.Errorf("pushed %d times, want a try on release", n)
	}
	r.adapter.fail = nil
	r.now = rows[0].NextAt
	r.outbox.Pass(r.ctx)
	if c := r.outbox.Counts(); c != (jam.OutboxCounts{}) {
		t.Errorf("counts %+v, want the row pushed", c)
	}
	if got := r.count(u, jam.KindPushStarted); got != 1 {
		t.Errorf("push.started appended %d times, want 1", got)
	}
}

// A unit gone as deleted has its held rows marked failed; one gone as
// out-of-scope or unreadable, 24 hours after its issue.gone.
func TestOutboxFailsAGoneUnitsRows(t *testing.T) {
	for _, reason := range []jam.GoneReason{jam.GoneDeleted, jam.GoneOutOfScope, jam.GoneUnreadable} {
		t.Run(string(reason), func(t *testing.T) {
			r := newOutboxRig(t)
			u := r.unit("AET-10")
			r.claim(u, "ses_1")
			r.append(u, jam.RaiseFailedData{Session: "ses_1", Role: "coder", Error: "boom"})
			r.append(u, jam.IssueGoneData{Reason: reason})

			r.outbox.Pass(r.ctx)
			if reason != jam.GoneDeleted {
				if c := r.outbox.Counts(); c != (jam.OutboxCounts{Held: 3}) {
					t.Fatalf("counts %+v, want three held", c)
				}
				r.advance(24*time.Hour - time.Second)
				r.outbox.Pass(r.ctx)
				if c := r.outbox.Counts(); c.Held != 3 {
					t.Fatalf("counts %+v a second before 24 hours", c)
				}
				r.advance(time.Second)
				r.outbox.Pass(r.ctx)
			}

			if ops := r.adapter.ops(); len(ops) != 0 {
				t.Errorf("pushed %+v for a gone unit", ops)
			}
			if c := r.outbox.Counts(); c != (jam.OutboxCounts{Failed: 3}) {
				t.Errorf("counts %+v, want three failed", c)
			}
			if got := r.count(u, jam.KindPushFailed); got != 3 {
				t.Errorf("push.failed appended %d times, want 3", got)
			}
			if len(r.posted) != 3 || !strings.Contains(r.posted[0], string(reason)) {
				t.Errorf("work log %q", r.posted)
			}
		})
	}
}

// A rate limit isn't a failed try: the row is due again at once, and waits
// at the connection's gate until the limit lifts.
func TestOutboxRateLimit(t *testing.T) {
	r := newOutboxRig(t)
	u := r.unit("AET-11")
	limited := true
	r.adapter.fail = func(tracker.Op) error {
		if limited {
			limited = false
			return &tracker.RateLimitError{Service: "linear", RetryAfter: 50 * time.Millisecond}
		}
		return nil
	}
	r.claim(u, "ses_1")

	if next := r.outbox.Pass(r.ctx); !next.Equal(r.now) {
		t.Errorf("next %v, want at once", next)
	}
	if rows := r.store.OutboxRows(u); rows[0].Attempts != 0 {
		t.Errorf("attempts %d after a rate limit, want 0", rows[0].Attempts)
	}
	if until := r.outbox.gate.Until(); until.IsZero() {
		t.Error("the gate didn't close")
	}
	r.outbox.Pass(r.ctx)
	if c := r.outbox.Counts(); c != (jam.OutboxCounts{}) {
		t.Errorf("counts %+v after the limit lifted", c)
	}
}

// Different units' rows push at once: one unit's slow push doesn't hold
// back another's.
func TestOutboxPushesUnitsAtOnce(t *testing.T) {
	r := newOutboxRig(t)
	a, b := r.unit("AET-12"), r.unit("AET-13")
	bPushed := make(chan struct{})
	r.adapter.fail = func(op tracker.Op) error {
		switch op.Key {
		case "AET-12":
			select {
			case <-bPushed:
				return nil
			case <-time.After(5 * time.Second):
				return errors.New("AET-13 never pushed while AET-12 waited")
			}
		case "AET-13":
			close(bPushed)
		}
		return nil
	}
	r.claim(a, "ses_1")
	r.claim(b, "ses_2")

	r.outbox.Pass(r.ctx)

	if c := r.outbox.Counts(); c != (jam.OutboxCounts{}) {
		t.Errorf("counts %+v, rows %+v", c, r.store.OutboxRows(a))
	}
}

// A row pushes to the issue's current key, should it have changed since
// the row was added.
func TestOutboxPushesToTheCurrentKey(t *testing.T) {
	r := newOutboxRig(t)
	u := r.unit("AET-14")
	r.claim(u, "ses_1")
	key := "BET-1"
	r.updated = r.updated.Add(time.Minute)
	ev := jam.NewUnitEvent("linear", r.now, jam.IssueObservedData{Updated: r.updated, Key: &key})
	ev.ID = jam.ObservedEventID("linear", "id-AET-14", r.updated)
	if _, err := r.store.Append(r.ctx, u, ev); err != nil {
		t.Fatal(err)
	}

	r.outbox.Pass(r.ctx)

	if ops := r.adapter.ops(); len(ops) != 1 || ops[0].Key != "BET-1" || ops[0].Issue != "id-AET-14" {
		t.Errorf("pushed %+v, want to BET-1", ops)
	}
}

func TestPushBackoff(t *testing.T) {
	for attempts, want := range map[int]time.Duration{1: 2 * time.Second, 2: 4 * time.Second, 8: 256 * time.Second, 9: 5 * time.Minute, 100: 5 * time.Minute} {
		if got := pushBackoff(attempts); got != want {
			t.Errorf("pushBackoff(%d) = %v, want %v", attempts, got, want)
		}
	}
}

// Run passes again when nudged.
func TestOutboxRunNudge(t *testing.T) {
	r := newOutboxRig(t)
	r.outbox.now = time.Now // Run waits on real timers
	ctx, cancel := context.WithCancel(r.ctx)
	done := make(chan struct{})
	go func() { r.outbox.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	u := r.unit("AET-15")
	r.claim(u, "ses_1")
	r.outbox.Nudge()
	deadline := time.Now().Add(5 * time.Second)
	for len(r.adapter.ops()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("Run didn't push after a nudge")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := fmt.Sprint(r.adapter.ops()[0].Status); got != string(jam.UnitInProgress) {
		t.Errorf("pushed %s", got)
	}
}

// brokenStore is a MemUnitStore whose AppendAt answers with appendAt's
// error, and which doesn't hold the unit hidden.
type brokenStore struct {
	*jam.MemUnitStore
	appendAt func() error
	hidden   ident.ID
}

func (s *brokenStore) AppendAt(ctx context.Context, unit ident.ID, seq int64, evs ...jam.UnitEvent) (jam.UnitState, error) {
	if s.appendAt != nil {
		if err := s.appendAt(); err != nil {
			return jam.UnitState{}, err
		}
	}
	return s.MemUnitStore.AppendAt(ctx, unit, seq, evs...)
}

func (s *brokenStore) Unit(id ident.ID) (jam.UnitState, bool) {
	if id == s.hidden {
		return jam.UnitState{}, false
	}
	return s.MemUnitStore.Unit(id)
}

// broken makes r's outbox read units through a brokenStore.
func (r *outboxRig) broken() *brokenStore {
	s := &brokenStore{MemUnitStore: r.store}
	now := r.outbox.now
	r.outbox = NewOutbox("linear", r.adapter, s, r.store, tracker.NewGate(), r.outbox.workLog, nil)
	r.outbox.now = now
	return s
}

// A row whose push.started can't be appended backs off, counts its tries,
// and is marked failed after 24 hours, as a failed push is.
func TestOutboxStartedAppendFails(t *testing.T) {
	for name, err := range map[string]error{"store error": errors.New("db down"), "lost every race": jam.ErrUnitMoved} {
		t.Run(name, func(t *testing.T) {
			r := newOutboxRig(t)
			s := r.broken()
			calls := 0
			s.appendAt = func() error { calls++; return err }
			u := r.unit("AET-20")
			r.claim(u, "ses_1")

			start := r.now
			next := r.outbox.Pass(r.ctx)
			if want := start.Add(2 * time.Second); !next.Equal(want) {
				t.Fatalf("next %v, want 2 s after the try", next.Sub(start))
			}
			if row := r.store.OutboxRows(u)[0]; row.Attempts != 1 || !strings.Contains(row.Error, "push.started") {
				t.Errorf("row %+v, want one try counted, with the error", row)
			}
			for passes := 0; !next.IsZero(); passes++ {
				if passes > 1000 {
					t.Fatal("the row never failed")
				}
				r.now = next
				next = r.outbox.Pass(r.ctx)
			}
			if row := r.store.OutboxRows(u)[0]; row.FailedAt.IsZero() || row.FailedAt.Before(start.Add(24*time.Hour)) {
				t.Errorf("row %+v, want failed after 24 hours", row)
			}
			if len(r.adapter.ops()) != 0 || len(r.posted) != 1 {
				t.Errorf("pushed %d, posted %q; want no push and one work-log entry", len(r.adapter.ops()), r.posted)
			}
			if calls > 1000*startedTries {
				t.Errorf("%d AppendAt calls", calls)
			}
		})
	}
}

// A unit that comes back has all its held rows released at once, not only
// the first.
func TestOutboxReleasesEveryHeldRow(t *testing.T) {
	r := newOutboxRig(t)
	u := r.unit("AET-21")
	r.claim(u, "ses_1")
	r.append(u, jam.RaiseFailedData{Session: "ses_1", Role: "coder", Error: "boom"})
	r.append(u, jam.IssueGoneData{Reason: jam.GoneOutOfScope})
	r.outbox.Pass(r.ctx)
	n := len(r.store.OutboxRows(u))
	if c := r.outbox.Counts(); n < 2 || c != (jam.OutboxCounts{Held: n}) {
		t.Fatalf("counts %+v, want all %d rows held", c, n)
	}

	r.append(u, jam.IssueBackData{})
	r.adapter.fail = func(tracker.Op) error { return errors.New("down") }
	r.outbox.Pass(r.ctx)
	if c := r.outbox.Counts(); c != (jam.OutboxCounts{Pending: n}) {
		t.Errorf("counts %+v, want all %d rows pending", c, n)
	}
}

// A unit that goes and comes back between passes restarts its rows' clocks
// at its issue.back.
func TestOutboxBackBetweenPassesRestartsTheClock(t *testing.T) {
	r := newOutboxRig(t)
	u := r.unit("AET-22")
	r.adapter.fail = func(tracker.Op) error { return errors.New("down") }
	r.claim(u, "ses_1")
	r.outbox.Pass(r.ctx)
	r.advance(23 * time.Hour)
	r.append(u, jam.IssueGoneData{Reason: jam.GoneUnreadable})
	r.append(u, jam.IssueBackData{})
	r.advance(2 * time.Hour)

	r.outbox.Pass(r.ctx)
	if row := r.store.OutboxRows(u)[0]; !row.FailedAt.IsZero() {
		t.Errorf("row %+v failed 2 hours after its unit came back", row)
	}
	r.advance(22 * time.Hour)
	r.outbox.Pass(r.ctx)
	if row := r.store.OutboxRows(u)[0]; row.FailedAt.IsZero() {
		t.Errorf("row %+v, want failed 24 hours after its unit came back", row)
	}
}

// Rows for a unit the store doesn't hold are marked failed, not left pending.
func TestOutboxRowsForAMissingUnit(t *testing.T) {
	r := newOutboxRig(t)
	s := r.broken()
	u := r.unit("AET-23")
	r.claim(u, "ses_1")
	s.hidden = u

	if next := r.outbox.Pass(r.ctx); !next.IsZero() {
		t.Errorf("next %v, want none", next)
	}
	if c := r.outbox.Counts(); c != (jam.OutboxCounts{Failed: 1}) {
		t.Errorf("counts %+v, want the row failed", c)
	}
	if len(r.adapter.ops()) != 0 {
		t.Errorf("pushed %v", r.adapter.ops())
	}
}
