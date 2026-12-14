package main

import (
	"context"

	"github.com/aethons-tools/cove/internal/jam"
)

// ticketHolder is a ticket session's POST /report reporter
// (jam.TicketReporter). It moves nothing on the tracker itself: the report
// handler appends unit.reported, and wake-on's block of an unfinished
// session appends unit.blocked (jam.Intercom.UnitBlocker), and the unit's
// tracker adapter pushes each to the tracker from the outbox
// (tracker-adapters.md#the-outbox). It answers jam.ErrNoTracker for a
// session in a project with no tracker: the lookup's, draining or not, so a
// session outlives its project's block.
type ticketHolder struct {
	lookup *trackerLookup
	store  interface {
		GetProject(ref string) (jam.Project, bool)
	}
}

// hasTracker reports whether project (an id, or a name as an older
// instance or a project not yet created holds it) has a tracker.
func (h *ticketHolder) hasTracker(project string) bool {
	if h == nil || h.lookup == nil {
		return false
	}
	if _, ok := h.lookup.forProject(project); ok {
		return true
	}
	if h.store != nil {
		if id, found := jam.ProjectIDOf(h.store, project); found {
			_, ok := h.lookup.forProject(string(id))
			return ok
		}
	}
	return false
}

// Report implements jam.TicketReporter: the unit's adapter moves the issue
// from the outbox, so a report needs only its project's tracker.
func (h *ticketHolder) Report(_ context.Context, inst jam.Instance, _ jam.TicketReport) error {
	if h.hasTracker(inst.Project) {
		return nil
	}
	return jam.ErrNoTracker
}
