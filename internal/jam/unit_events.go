package jam

import (
	"context"

	"github.com/aethons-tools/cove/internal/ident"
)

// Jam's own operations append their unit events here
// (work-units.md, "How Jam appends a unit's events"): a worker's start and
// stop, a claim's release, a report, and an unfinished session's block. Each
// finds the session's unit by Instance.UnitID, or by its ticket's ref when
// the session carries none (one raised before units, or by hand).

// SetUnits has the intercom append the unit events of its sessions' worker
// swaps, ends, reports, and blocks to units. nil (the default) appends none.
// Call before serving.
func (ic *Intercom) SetUnits(units UnitStore) { ic.units = units }

// Units is the store SetUnits set (nil: none).
func (ic *Intercom) Units() UnitStore { return ic.units }

// unitOf is the unit inst works on: by its UnitID, or, when it has none, by
// its ticket key: a unit of Jam's own's in its project (ownUnitByKey).
// ok=false when the intercom has no units, or inst no unit.
func (ic *Intercom) unitOf(inst Instance) (UnitState, bool) {
	if ic.units == nil {
		return UnitState{}, false
	}
	if inst.UnitID != "" {
		return ic.units.Unit(inst.UnitID)
	}
	if inst.Unit == "" {
		return UnitState{}, false
	}
	p, ok := ic.store.GetProject(orDefaultProject(inst.Project))
	if !ok {
		return UnitState{}, false
	}
	return ic.jamUnit(p.ID, inst.Unit)
}

// workerStarted appends worker.started for inst, now its unit's worker,
// unless it already is the stream's: each stint has its own, so a session
// that takes its unit back after another worker starts a new stint (best
// effort: a failure is logged).
func (ic *Intercom) workerStarted(inst Instance) {
	u, ok := ic.unitOf(inst)
	if !ok {
		return
	}
	self := ident.ID(inst.ActorID)
	if w, ok := u.CurrentWorker(); ok && w.Session == self {
		return
	}
	ev := NewUnitEvent(UnitSourceJam, ic.now(), WorkerStartedData{Session: self, Label: sessionLabel(inst), Stint: WorkerStint(u, self)})
	_, err := ic.units.Append(context.Background(), u.ID, ev)
	ic.appendFailed("worker.started", u.ID, err)
}

// sessionEnded appends, for an ended session, worker.stopped when it is its
// unit's current worker and claim.released when it holds the unit's claim
// (best effort: a failure is logged).
func (ic *Intercom) sessionEnded(inst Instance) {
	u, ok := ic.unitOf(inst)
	if !ok {
		return
	}
	self, now := ident.ID(inst.ActorID), ic.now()
	var evs []UnitEvent
	if w, ok := u.CurrentWorker(); ok && w.Session == self {
		evs = append(evs, NewUnitEvent(UnitSourceJam, now, WorkerStoppedData{Session: self, Reason: ReleaseEnded, Stint: WorkerStint(u, self)}))
	}
	if u.Claim != nil && u.Claim.Session == self {
		evs = append(evs, NewUnitEvent(UnitSourceJam, now, ClaimReleasedData{Session: self, Reason: ReleaseEnded}))
	}
	if len(evs) == 0 {
		return
	}
	_, err := ic.units.Append(context.Background(), u.ID, evs...)
	ic.appendFailed("worker.stopped and claim.released", u.ID, err)
}

func (ic *Intercom) appendFailed(what string, unit ident.ID, err error) {
	if err != nil && ic.log != nil {
		ic.log.Warn("intercom: appending to the unit's stream failed (non-fatal)", "what", what, "unit", string(unit), "err", err.Error())
	}
}

// ReportEntryID is the work-log entry id of a report, named by its
// unit.reported event, so a retried report posts its entry once.
func ReportEntryID(unit ident.ID, event string) string {
	return "report:" + string(unit) + ":" + event
}

// reportUnit appends unit.reported for inst's report r, unless it is a
// retry: the unit's last event that set its status is a unit.reported from
// the same session with the same state, summary, and PR. It returns the id of
// the report's work-log entry ("" when inst has no unit: the entry gets a
// fresh id, as before units).
func (ic *Intercom) reportUnit(ctx context.Context, inst Instance, r TicketReport) (string, error) {
	u, ok := ic.unitOf(inst)
	if !ok {
		return "", nil
	}
	d := UnitReportedData{State: r.State, Summary: r.Summary, PR: r.PR, Session: ident.ID(inst.ActorID)}
	if ev, ok := ic.lastStatusEvent(u); ok {
		if held, ok := ev.Data.(UnitReportedData); ok && held == d {
			return ReportEntryID(u.ID, ev.ID), nil
		}
	}
	ev := NewUnitEvent(UnitSourceJam, r.At, d)
	ev.ID, ev.Actor = ident.New(ident.WorkUnit).Body(), inst.ActorID
	if _, err := ic.units.Append(ctx, u.ID, ev); err != nil {
		return "", err
	}
	return ReportEntryID(u.ID, ev.ID), nil
}

// lastStatusEvent is the last event of u's stream that set its status
// (ok=false: none can be a retried report's). Only a unit whose status and
// last report are the same state can have a report as that event, so any
// other is answered without reading the stream.
func (ic *Intercom) lastStatusEvent(u UnitState) (UnitEvent, bool) {
	if u.Reported == nil || u.Reported.State != string(u.Status) {
		return UnitEvent{}, false
	}
	var (
		s    UnitState
		last UnitEvent
		ok   bool
	)
	for _, ev := range ic.units.Events(u.ID, 0, 0) {
		if setsStatus(s, ev) {
			last, ok = ev, true
		}
		s = ApplyUnitEvent(s, ev, nil)
	}
	return last, ok
}

// setsStatus reports whether ev, applied to s, sets the unit's status
// (work-unit-stream.md#events): an issue.observed only when it is in date
// and its status isn't one of Jam's own moves coming back.
func setsStatus(s UnitState, ev UnitEvent) bool {
	switch d := ev.Data.(type) {
	case UnitCreatedData, UnitCutoverData, StatusMovedData, UnitClaimedData, RaiseFailedData, UnitReportedData, UnitBlockedData:
		return true
	case IssueObservedData:
		if d.Status == nil || d.Updated.Before(s.Updated) {
			return false
		}
		for _, e := range s.Echoes {
			if e.Status == *d.Status {
				return false
			}
		}
		return true
	}
	return false
}

// UnitBlocker returns the TicketBlocker (and wake-on's TicketCloser) that
// first records an unfinished session's unit as blocked (unit.blocked), then
// has next move its ticket (nil: none). A failed append is logged and
// doesn't stop next: the teardown goes ahead either way.
func (ic *Intercom) UnitBlocker(next TicketBlocker) TicketBlocker {
	return unitBlocker{ic: ic, next: next}
}

type unitBlocker struct {
	ic   *Intercom
	next TicketBlocker
}

func (b unitBlocker) BlockUnfinished(ctx context.Context, inst Instance, reason string) error {
	if inst.Unit == "" && inst.UnitID == "" || inst.Report != nil && inst.Report.Terminal() {
		return nil
	}
	var err error
	if u, ok := b.ic.unitOf(inst); ok {
		ev := NewUnitEvent(UnitSourceJam, b.ic.now(), UnitBlockedData{Session: ident.ID(inst.ActorID), Reason: reason})
		if _, err = b.ic.units.Append(ctx, u.ID, ev); err != nil {
			b.ic.appendFailed("unit.blocked", u.ID, err)
		}
	}
	if b.next != nil {
		return b.next.BlockUnfinished(ctx, inst, reason)
	}
	return err
}
