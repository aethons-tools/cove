package main

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/tracker"
)

type fakeTicketTracker struct {
	calls    []string
	transErr error
}

func (f *fakeTicketTracker) IssueByIdentifier(_ context.Context, ident string) (string, error) {
	f.calls = append(f.calls, "lookup "+ident)
	return "id-" + ident, nil
}

func (f *fakeTicketTracker) Transition(_ context.Context, id string, role scheduler.Role) error {
	f.calls = append(f.calls, "transition "+id+" "+roleName(role))
	return f.transErr
}

func (f *fakeTicketTracker) PostComment(_ context.Context, id, body string) error {
	f.calls = append(f.calls, "comment "+id+" "+body)
	return nil
}

func roleName(r scheduler.Role) string {
	for s, want := range map[string]scheduler.Role{"in-progress": scheduler.RoleInProgress, "in-review": scheduler.RoleInReview,
		"needs-input": scheduler.RoleNeedsInput, "blocked": scheduler.RoleBlocked, "done": scheduler.RoleDone} {
		if r == want {
			return s
		}
	}
	return "?"
}

func TestTicketerReport(t *testing.T) {
	tr := &fakeTicketTracker{}
	err := trackerTicketer{tr}.Report(context.Background(), jam.Instance{Unit: "AET-1"},
		jam.TicketReport{State: "in-review", Summary: "PR is up", PR: "https://github.com/o/r/pull/7"})
	if err != nil {
		t.Fatal(err)
	}
	// No comment: the summary goes to the unit's work log, which the relay
	// mirrors (jam.ReportHandler).
	want := []string{"lookup AET-1", "transition id-AET-1 in-review"}
	if !slices.Equal(tr.calls, want) {
		t.Fatalf("calls = %q", tr.calls)
	}
}

func TestTicketerReportStates(t *testing.T) {
	for _, s := range []string{"in-progress", "in-review", "needs-input", "blocked", "done"} {
		r, ok := reportRole(s)
		if !ok || roleName(r) != s {
			t.Errorf("%s → %v %v", s, roleName(r), ok)
		}
	}
	if _, ok := reportRole("merged"); ok {
		t.Error("mapped an unknown state")
	}
}

func TestTicketerBlockUnfinished(t *testing.T) {
	for _, c := range []struct {
		name  string
		inst  jam.Instance
		calls int
	}{
		{"no report", jam.Instance{Unit: "AET-1"}, 3},
		{"in-review", jam.Instance{Unit: "AET-1", Report: &jam.TicketReport{State: "in-review"}}, 3},
		{"done", jam.Instance{Unit: "AET-1", Report: &jam.TicketReport{State: "done"}}, 0},
		{"blocked", jam.Instance{Unit: "AET-1", Report: &jam.TicketReport{State: "blocked"}}, 0},
		{"no ticket", jam.Instance{}, 0},
	} {
		tr := &fakeTicketTracker{}
		if err := (trackerTicketer{tr}).BlockUnfinished(context.Background(), c.inst, "wrapped up"); err != nil {
			t.Fatal(err)
		}
		if len(tr.calls) != c.calls {
			t.Errorf("%s: calls = %q", c.name, tr.calls)
		}
		if c.calls == 3 && (tr.calls[1] != "transition id-AET-1 blocked" || tr.calls[2] != "comment id-AET-1 **blocked** — session ended without a final report: wrapped up") {
			t.Errorf("%s: calls = %q", c.name, tr.calls)
		}
	}
}

func TestTicketerErrorsPropagate(t *testing.T) {
	tr := &fakeTicketTracker{transErr: errors.New("boom")}
	if err := (trackerTicketer{tr}).Report(context.Background(), jam.Instance{Unit: "AET-1"}, jam.TicketReport{State: "done", Summary: "x"}); err == nil {
		t.Fatal("no error")
	}
	if len(tr.calls) != 2 {
		t.Fatalf("calls after a failed transition: %q", tr.calls)
	}
}

// A session's report and block reach its own project's tracker, found by
// the project's id or its name; a session in a project without one has no
// ticket.
func TestTicketHolderRoutesByProject(t *testing.T) {
	ctx := context.Background()
	var unset ticketHolder
	if err := unset.Report(ctx, jam.Instance{Unit: "AET-1"}, jam.TicketReport{}); !errors.Is(err, jam.ErrNoTracker) {
		t.Fatalf("unset holder: %v", err)
	}
	if err := unset.BlockUnfinished(ctx, jam.Instance{Unit: "AET-1"}, "x"); err != nil {
		t.Fatalf("unset holder block: %v", err)
	}
	a, b := &fakeTicketTracker{}, &fakeTicketTracker{}
	l := newTrackerLookup(nil, time.Minute)
	l.set(projectTracker{project: "pid_a", tracker: ticketOnly{a}})
	l.set(projectTracker{project: "pid_b", tracker: ticketOnly{b}})
	h := &ticketHolder{lookup: l, store: fakeProjects{projects: map[string]jam.Project{"bravo": {ID: "pid_b", Name: "bravo"}}}}

	if err := h.Report(ctx, jam.Instance{Project: "pid_a", Unit: "AET-1"}, jam.TicketReport{State: "done"}); err != nil {
		t.Fatal(err)
	}
	if err := h.Report(ctx, jam.Instance{Project: "bravo", Unit: "BRV-2"}, jam.TicketReport{State: "in-review"}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"lookup AET-1", "transition id-AET-1 done"}; !slices.Equal(a.calls, want) {
		t.Errorf("project a's tracker: %q", a.calls)
	}
	if want := []string{"lookup BRV-2", "transition id-BRV-2 in-review"}; !slices.Equal(b.calls, want) {
		t.Errorf("project b's tracker: %q", b.calls)
	}
	if err := h.Report(ctx, jam.Instance{Project: "pid_c", Unit: "C-1"}, jam.TicketReport{State: "done"}); !errors.Is(err, jam.ErrNoTracker) {
		t.Errorf("a project without a tracker: %v", err)
	}
	if err := h.BlockUnfinished(ctx, jam.Instance{Project: "pid_c", Unit: "C-1"}, "x"); err != nil {
		t.Errorf("block in a project without a tracker: %v", err)
	}
	l.drain("pid_a") // its block removed: its sessions still report
	a.calls = nil
	if err := h.BlockUnfinished(ctx, jam.Instance{Project: "pid_a", Unit: "AET-1"}, "x"); err != nil || len(a.calls) != 3 {
		t.Errorf("draining tracker: %v, %q", err, a.calls)
	}
}

// ticketOnly is a tracker.Tracker that answers only a ticket's calls.
type ticketOnly struct{ *fakeTicketTracker }

func (ticketOnly) ListReady(context.Context) ([]scheduler.Issue, error)          { return nil, nil }
func (ticketOnly) Comments(context.Context, string) ([]scheduler.Comment, error) { return nil, nil }
func (ticketOnly) CommentFeed(context.Context, time.Time, int) ([]tracker.FeedComment, error) {
	return nil, nil
}
func (ticketOnly) Viewer(context.Context) (string, error) { return "", nil }
