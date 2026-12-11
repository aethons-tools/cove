package main

import (
	"context"

	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/jam"
)

// ticketTracker is the slice of tracker.Tracker a ticket session's reports need.
type ticketTracker interface {
	IssueByIdentifier(ctx context.Context, identifier string) (string, error)
	Transition(ctx context.Context, issueID string, role scheduler.Role) error
	PostComment(ctx context.Context, issueID, body string) error
}

// trackerTicketer moves a ticket session's ticket on the Requisitioner's
// tracker (Linear or GitHub) for POST /report
// (jam.TicketReporter) and marks it blocked when wake-on ends the session
// without a final report (wakeon.TicketCloser).
type trackerTicketer struct{ t ticketTracker }

// reportRole maps a report state to the tracker state it moves the ticket to.
func reportRole(state string) (scheduler.Role, bool) {
	switch state {
	case jam.ReportInProgress:
		return scheduler.RoleInProgress, true
	case jam.ReportInReview:
		return scheduler.RoleInReview, true
	case jam.ReportNeedsInput:
		return scheduler.RoleNeedsInput, true
	case jam.ReportBlocked:
		return scheduler.RoleBlocked, true
	case jam.ReportDone:
		return scheduler.RoleDone, true
	}
	return 0, false
}

// Report moves the ticket only: the handler posts the summary to the unit's
// work log, which the tracker relay mirrors as a comment.
func (l trackerTicketer) Report(ctx context.Context, inst jam.Instance, r jam.TicketReport) error {
	role, _ := reportRole(r.State) // validated by the handler
	id, err := l.t.IssueByIdentifier(ctx, inst.Unit)
	if err != nil {
		return err
	}
	return l.t.Transition(ctx, id, role)
}

func (l trackerTicketer) BlockUnfinished(ctx context.Context, inst jam.Instance, reason string) error {
	if inst.Unit == "" || (inst.Report != nil && inst.Report.Terminal()) {
		return nil
	}
	return l.move(ctx, inst.Unit, scheduler.RoleBlocked, "**blocked** — session ended without a final report: "+reason)
}

func (l trackerTicketer) move(ctx context.Context, unit string, role scheduler.Role, body string) error {
	id, err := l.t.IssueByIdentifier(ctx, unit)
	if err != nil {
		return err
	}
	if err := l.t.Transition(ctx, id, role); err != nil {
		return err
	}
	return l.t.PostComment(ctx, id, body)
}

// ticketHolder routes a ticket session's report and wake-on's block to the
// tracker of the session's project (requisitioner.md#what-each-projects-requisitioner-owns): the
// lookup's, draining or not, so a session outlives its project's block. A
// session in a project with no tracker has no ticket: a report answers
// jam.ErrNoTracker and a block is a no-op.
type ticketHolder struct {
	lookup *trackerLookup
	store  interface {
		GetProject(ref string) (jam.Project, bool)
	}
}

// get is the ticketer for a session in project (an id, or a name as an
// older instance or a project not yet created holds it); nil = none.
func (h *ticketHolder) get(project string) *trackerTicketer {
	if h == nil || h.lookup == nil {
		return nil
	}
	pt, ok := h.lookup.forProject(project)
	if !ok && h.store != nil {
		if id, found := jam.ProjectIDOf(h.store, project); found {
			pt, ok = h.lookup.forProject(string(id))
		}
	}
	if !ok || pt.tracker == nil {
		return nil
	}
	return &trackerTicketer{pt.tracker}
}

func (h *ticketHolder) Report(ctx context.Context, inst jam.Instance, r jam.TicketReport) error {
	if t := h.get(inst.Project); t != nil {
		return t.Report(ctx, inst, r)
	}
	return jam.ErrNoTracker
}

func (h *ticketHolder) BlockUnfinished(ctx context.Context, inst jam.Instance, reason string) error {
	if t := h.get(inst.Project); t != nil {
		return t.BlockUnfinished(ctx, inst, reason)
	}
	return nil
}
