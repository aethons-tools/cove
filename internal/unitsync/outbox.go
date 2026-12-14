package unitsync

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/tracker"
)

// The outbox's timings (tracker-adapters.md#the-outbox).
const (
	pushBackoffMin = 2 * time.Second // a failed push's first retry
	pushBackoffMax = 5 * time.Minute // the longest wait between retries
	pushGiveUp     = 24 * time.Hour  // a row's failure clock, and a gone unit's hold
	pushTimeout    = time.Minute     // one push call
	outboxPoll     = time.Minute     // a pass with nothing due sooner
	outboxUnits    = 8               // units pushed at once
	startedTries   = 5               // superseded checks raced by appends, before a try counts as failed
)

// WorkLogPoster posts an entry in a unit's work log.
type WorkLogPoster func(ctx context.Context, unit jam.UnitState, text string) error

// Outbox pushes one connection's outbox rows to its tracker: the push side
// of the connection's adapter (tracker-adapters.md#the-outbox). It pushes a
// unit's rows in order, one at a time, and different units' rows at once.
//
// Before a row's first try it makes the superseded check and appends
// push.started in one AppendAt step; a failed push is retried with backoff,
// from 2 s doubling to 5 min, and marked failed (push.failed, and an entry in
// the unit's work log) once its 24-hour clock runs out. A gone unit's rows
// are held, retrying none, until its issue.back, which restarts their clock;
// a unit gone as deleted has them marked failed at once, and one gone as
// out-of-scope or unreadable 24 hours after its issue.gone.
type Outbox struct {
	connection string
	adapter    tracker.Adapter
	units      jam.UnitStore
	rows       jam.UnitOutbox
	gate       *tracker.Gate
	workLog    WorkLogPoster // nil: no entries
	log        *slog.Logger
	now        func() time.Time

	nudge chan struct{}
}

// NewOutbox returns connection's outbox, pushing through adapter behind the
// connection's rate-limit gate, and posting its failures to workLog (nil:
// none) and log (nil: discarded).
func NewOutbox(connection string, adapter tracker.Adapter, units jam.UnitStore, rows jam.UnitOutbox, gate *tracker.Gate, workLog WorkLogPoster, log *slog.Logger) *Outbox {
	return &Outbox{
		connection: connection, adapter: adapter, units: units, rows: rows, gate: gate, workLog: workLog,
		log: cmp.Or(log, slog.New(slog.DiscardHandler)), now: time.Now,
		nudge: make(chan struct{}, 1),
	}
}

// Counts are the connection's pending, held and failed rows, for the
// adapter's status.
func (o *Outbox) Counts() jam.OutboxCounts { return o.rows.OutboxCounts(o.connection) }

// Nudge makes Run pass again now: an append added rows, or a unit came back.
func (o *Outbox) Nudge() {
	select {
	case o.nudge <- struct{}{}:
	default:
	}
}

// Run passes over the outbox until ctx ends: again when a row is due, when
// Nudge is called, and at least once a minute.
func (o *Outbox) Run(ctx context.Context) {
	for {
		wait := outboxPoll
		if next := o.Pass(ctx); !next.IsZero() {
			wait = min(wait, max(next.Sub(o.now()), 0))
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-o.nudge:
		case <-timer.C:
		}
		timer.Stop()
	}
}

// Pass pushes every row that is due, each unit's in order and units at
// once, holds or fails a gone unit's rows, and returns when the next row is
// due (zero: none is waiting on a time).
func (o *Outbox) Pass(ctx context.Context) time.Time {
	byUnit := map[ident.ID][]jam.OutboxRow{}
	var order []ident.ID
	for _, r := range o.rows.OutboxOpen(o.connection) {
		if _, ok := byUnit[r.Unit]; !ok {
			order = append(order, r.Unit)
		}
		byUnit[r.Unit] = append(byUnit[r.Unit], r)
	}
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		next time.Time
	)
	slots := make(chan struct{}, outboxUnits)
	for _, unit := range order {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			at := o.pushUnit(ctx, unit, byUnit[unit])
			mu.Lock()
			if !at.IsZero() && (next.IsZero() || at.Before(next)) {
				next = at
			}
			mu.Unlock()
		})
	}
	wg.Wait()
	return next
}

// pushUnit pushes unit's open rows, in order, until one isn't due or
// fails, and returns when it is next due (zero: none waits on a time).
func (o *Outbox) pushUnit(ctx context.Context, unit ident.ID, rows []jam.OutboxRow) time.Time {
	st, ok := o.units.Unit(unit)
	if !ok {
		// No stream to append push.failed to, nor work log to post in: the
		// rows are only marked failed.
		o.log.Warn("outbox: rows for a unit the store doesn't hold; marking them failed", "connection", o.connection, "unit", unit)
		for _, r := range rows {
			r.FailedAt, r.Error = o.now(), "the unit is not in the store"
			o.save(ctx, r)
		}
		return time.Time{}
	}
	if st.Gone != "" {
		return o.hold(ctx, st, rows)
	}
	for i, r := range rows {
		if r.Held {
			// The unit is back: each held row's 24-hour clock starts again now.
			now := o.now()
			r.Held, r.ClockFrom, r.NextAt = false, now, now
			if !o.save(ctx, r) {
				return now.Add(pushBackoffMin)
			}
			rows[i] = r
		}
	}
	for _, r := range rows {
		if ctx.Err() != nil {
			return time.Time{}
		}
		if r.NextAt.After(o.now()) {
			return r.NextAt
		}
		if at, done := o.pushRow(ctx, r); !done {
			return at
		}
	}
	return time.Time{}
}

// hold holds a gone unit's rows, retrying none, and marks them failed when
// the unit is gone as deleted, or has been gone for 24 hours. It returns
// when they fail (zero: they have).
func (o *Outbox) hold(ctx context.Context, st jam.UnitState, rows []jam.OutboxRow) time.Time {
	var reason string
	var until time.Time
	if st.Gone == jam.GoneDeleted {
		reason = "the issue was deleted"
	} else {
		until = o.goneAt(st).Add(pushGiveUp)
		if !o.now().Before(until) {
			reason = fmt.Sprintf("the issue has been %s for 24 hours", st.Gone)
		}
	}
	for _, r := range rows {
		if reason != "" {
			o.fail(ctx, st, r, reason)
			continue
		}
		if !r.Held {
			r.Held = true
			o.save(ctx, r)
		}
	}
	if reason != "" {
		return time.Time{}
	}
	return until
}

// goneAt is when st's unit last went gone: its latest issue.gone.
func (o *Outbox) goneAt(st jam.UnitState) time.Time {
	var at time.Time
	for _, ev := range o.events(st.ID) {
		if _, ok := ev.Data.(jam.IssueGoneData); ok {
			at = ev.At
		}
	}
	return cmp.Or(at, o.now())
}

// pushRow pushes r, after the superseded check and push.started on its
// first try. It reports whether r is settled (pushed, skipped, or failed),
// and if not, when it is next due.
func (o *Outbox) pushRow(ctx context.Context, r jam.OutboxRow) (time.Time, bool) {
	var (
		st  jam.UnitState
		chk rowCheck
	)
	for try := 0; ; try++ {
		chk = o.check(r)
		st = chk.state
		if chk.supersededBy != 0 {
			// A person's move in the tracker after the row's event wins: skip
			// it. Its echo, if it started, went with that move.
			r.DoneAt, r.Error = o.now(), fmt.Sprintf("superseded by the move observed at seq %d", chk.supersededBy)
			return time.Time{}, o.save(ctx, r)
		}
		if chk.started {
			break
		}
		started := jam.NewUnitEvent(jam.UnitSourceJam, o.now(), jam.PushStartedData{Push: r.ID, Status: jam.UnitStatus(r.Op.Status)})
		_, err := o.units.AppendAt(ctx, r.Unit, st.Seq, started)
		if err == nil {
			break
		}
		if !errors.Is(err, jam.ErrUnitMoved) || try+1 >= startedTries {
			// The try fails before the push: it backs off, and counts
			// toward the row's 24 hours, as a failed push does.
			return o.tryFailed(ctx, st, r, chk.backAt, fmt.Errorf("appending push.started: %w", err))
		}
	}

	op := r.Op
	if st.Ref != nil { // push to the issue's key now, should it have changed since the row was added
		op.Key, op.Issue = st.Ref.Key, cmp.Or(st.Ref.Issue, op.Issue)
	}
	err := o.gate.Do(ctx, tracker.PriorityPush, func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, pushTimeout)
		defer cancel()
		return o.adapter.Push(ctx, op)
	})
	if ctx.Err() != nil {
		return time.Time{}, false
	}
	if err == nil {
		r.Attempts++
		r.DoneAt, r.Error = o.now(), ""
		return time.Time{}, o.save(ctx, r)
	}
	if _, limited := errors.AsType[*tracker.RateLimitError](err); limited {
		// The gate holds the next try until the limit lifts, and lets pushes
		// go first then; a rate limit isn't the tracker refusing the push.
		r.Error = err.Error()
		return o.retry(ctx, r, false), false
	}
	return o.tryFailed(ctx, st, r, chk.backAt, err)
}

// tryFailed counts a failed try of r: it marks r failed once 24 hours have
// passed since its clock started, or since the unit last came back if that's
// later, and otherwise saves r due again after its backoff.
func (o *Outbox) tryFailed(ctx context.Context, st jam.UnitState, r jam.OutboxRow, backAt time.Time, err error) (time.Time, bool) {
	r.Attempts++
	r.Error = err.Error()
	// A unit that went and came back between passes had its rows released
	// without a pass holding them: its issue.back restarts their clock too.
	if !o.now().Before(maxTime(r.ClockFrom, backAt).Add(pushGiveUp)) {
		return time.Time{}, o.fail(ctx, st, r, err.Error())
	}
	o.log.Info("outbox: push failed; retrying", "connection", o.connection, "unit", r.Unit, "row", r.ID, "attempts", r.Attempts, "err", err)
	return o.retry(ctx, r, true), false
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// retry saves r due again after its backoff (backoff false: at once) and
// returns when.
func (o *Outbox) retry(ctx context.Context, r jam.OutboxRow, backoff bool) time.Time {
	r.NextAt = o.now()
	if backoff {
		r.NextAt = r.NextAt.Add(pushBackoff(r.Attempts))
	}
	o.save(ctx, r)
	return r.NextAt
}

// pushBackoff is the wait after a row's attempts-th failure: 2 s, doubling,
// to 5 min.
func pushBackoff(attempts int) time.Duration {
	d := pushBackoffMin
	for i := 1; i < attempts && d < pushBackoffMax; i++ {
		d *= 2
	}
	return min(d, pushBackoffMax)
}

// fail marks r failed: it appends push.failed, which drops the row's echo,
// and posts an entry in the unit's work log. It reports whether it did.
func (o *Outbox) fail(ctx context.Context, st jam.UnitState, r jam.OutboxRow, reason string) bool {
	failed := jam.NewUnitEvent(jam.UnitSourceJam, o.now(), jam.PushFailedData{Push: r.ID, Error: reason})
	if _, err := o.units.Append(ctx, r.Unit, failed); err != nil {
		o.log.Warn("outbox: appending push.failed", "connection", o.connection, "unit", r.Unit, "row", r.ID, "err", err)
		return false
	}
	r.FailedAt, r.Error = o.now(), reason
	if !o.save(ctx, r) {
		return false
	}
	o.log.Warn("outbox: push failed for good", "connection", o.connection, "unit", r.Unit, "row", r.ID, "err", reason)
	if o.workLog != nil {
		if err := o.workLog(ctx, st, failedEntry(st, r.Op, reason)); err != nil {
			o.log.Warn("outbox: posting a failed push to the work log", "connection", o.connection, "unit", r.Unit, "row", r.ID, "err", err)
		}
	}
	return true
}

// failedEntry is the work-log entry for a push marked failed.
func failedEntry(st jam.UnitState, op tracker.Op, reason string) string {
	key := op.Key
	if st.Ref != nil {
		key = st.Ref.Key
	}
	what := fmt.Sprintf("move %s to %s", key, op.Status)
	if !op.IsMove() {
		what = "comment on " + key
	}
	return fmt.Sprintf("Jam gave up trying to %s in the tracker: %s", what, reason)
}

// save stores r's changes, and reports whether it could.
func (o *Outbox) save(ctx context.Context, r jam.OutboxRow) bool {
	if err := o.rows.UpdateOutboxRow(ctx, r); err != nil {
		o.log.Warn("outbox: saving a row", "connection", o.connection, "unit", r.Unit, "row", r.ID, "err", err)
		return false
	}
	return true
}

// rowCheck is what a row's unit stream says about it: the unit's state,
// whether the row's push.started is in it, the seq of the issue.observed
// that supersedes the row (0: none does), and when the unit last came back
// (zero: never).
type rowCheck struct {
	state        jam.UnitState
	started      bool
	supersededBy int64
	backAt       time.Time
}

// check makes r's superseded check: a move is superseded when an
// issue.observed after the row's event set the unit's status, which only a
// status that changed in the tracker, isn't Jam's own move coming back, and
// isn't out of date does.
func (o *Outbox) check(r jam.OutboxRow) rowCheck {
	var c rowCheck
	for _, ev := range o.events(r.Unit) {
		switch d := ev.Data.(type) {
		case jam.PushStartedData:
			c.started = c.started || d.Push == r.ID
		case jam.IssueBackData:
			c.backAt = ev.At
		case jam.IssueObservedData:
			if ev.Seq > r.Seq && c.supersededBy == 0 && r.Op.IsMove() && setsStatus(c.state, d) {
				c.supersededBy = ev.Seq
			}
		}
		c.state = jam.ApplyUnitEvent(c.state, ev, nil)
	}
	return c
}

// setsStatus reports whether d, applied to s, sets the unit's status: it
// carries a status, isn't out of date, and isn't one of Jam's echoes.
func setsStatus(s jam.UnitState, d jam.IssueObservedData) bool {
	return d.Status != nil && !d.Updated.Before(s.Updated) &&
		!slices.ContainsFunc(s.Echoes, func(e jam.UnitEcho) bool { return e.Status == *d.Status })
}

// events is unit's whole stream, oldest first.
func (o *Outbox) events(unit ident.ID) []jam.UnitEvent {
	const page = 500
	var out []jam.UnitEvent
	for {
		evs := o.units.Events(unit, int64(len(out)), page)
		out = append(out, evs...)
		if len(evs) < page {
			return out
		}
	}
}
