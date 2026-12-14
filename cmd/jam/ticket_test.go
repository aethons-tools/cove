package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
)

// A session's report needs only its own project's tracker, found by the
// project's id or its name, draining or not: the unit's adapter moves the
// issue from the outbox. A session in a project without one has no ticket.
func TestTicketHolderReportsByProject(t *testing.T) {
	ctx := context.Background()
	var unset ticketHolder
	if err := unset.Report(ctx, jam.Instance{Unit: "AET-1"}, jam.TicketReport{}); !errors.Is(err, jam.ErrNoTracker) {
		t.Fatalf("unset holder: %v", err)
	}
	l := newTrackerLookup(nil, time.Minute)
	l.set(projectTracker{project: "pid_a", tracker: &fakeTracker{}})
	l.set(projectTracker{project: "pid_b", tracker: &fakeTracker{}})
	h := &ticketHolder{lookup: l, store: fakeProjects{projects: map[string]jam.Project{"bravo": {ID: "pid_b", Name: "bravo"}}}}
	for _, inst := range []jam.Instance{{Project: "pid_a", Unit: "AET-1"}, {Project: "bravo", Unit: "BRV-2"}} {
		if err := h.Report(ctx, inst, jam.TicketReport{State: "done"}); err != nil {
			t.Errorf("report in %s: %v", inst.Project, err)
		}
	}
	if err := h.Report(ctx, jam.Instance{Project: "pid_c", Unit: "C-1"}, jam.TicketReport{State: "done"}); !errors.Is(err, jam.ErrNoTracker) {
		t.Errorf("a project without a tracker: %v", err)
	}
	l.drain("pid_a") // its block removed: its sessions still report
	if err := h.Report(ctx, jam.Instance{Project: "pid_a", Unit: "AET-1"}, jam.TicketReport{State: "done"}); err != nil {
		t.Errorf("draining tracker: %v", err)
	}
}
