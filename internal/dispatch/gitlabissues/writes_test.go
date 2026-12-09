package gitlabissues_test

import (
	"context"
	"slices"
	"testing"

	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/tracker/trackertest"
)

// Done closes the issue in one PUT, and closing it again is a no-op.
func TestTransitionDoneCloses(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.AddIssue(trackertest.GLIssue{IID: 7, Labels: []string{"status:in-review", "class:impl"}})
	c := gl.Client(t)
	for range 2 {
		if err := c.Transition(context.Background(), "7", scheduler.RoleDone); err != nil {
			t.Fatalf("Transition(Done): %v", err)
		}
		if got := gl.State(7); got != "done" {
			t.Fatalf("state = %q; want done", got)
		}
	}
	if w := gl.Writes(); len(w) != 2 || w[0] != "PUT /api/v4/projects/acme%2Fboard/issues/7" {
		t.Fatalf("writes = %q; want one PUT a call", w)
	}
}

// Any other role swaps the status labels in one PUT, leaving the issue's
// other labels, and again is a no-op.
func TestTransitionSwapsStatusLabels(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.AddIssue(trackertest.GLIssue{IID: 7, Labels: []string{"status:ready", "status:blocked", "class:impl", "dispatch:go"}})
	c := gl.Client(t)
	for range 2 {
		if err := c.Transition(context.Background(), "7", scheduler.RoleInProgress); err != nil {
			t.Fatalf("Transition(InProgress): %v", err)
		}
		labels := gl.Labels(7)
		slices.Sort(labels)
		if want := []string{"class:impl", "dispatch:go", "status:in-progress"}; !slices.Equal(labels, want) {
			t.Fatalf("labels = %q; want %q", labels, want)
		}
	}
	if w := gl.Writes(); len(w) != 2 {
		t.Fatalf("writes = %q; want one PUT a call", w)
	}
	if err := c.Transition(context.Background(), "7", scheduler.RoleNeedsInput); err != nil || gl.State(7) != "needs-input" {
		t.Fatalf("Transition(NeedsInput): state %q, %v", gl.State(7), err)
	}
}

func TestTransitionErrors(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	c := gl.Client(t)
	if err := c.Transition(context.Background(), "9", scheduler.RoleInReview); err == nil {
		t.Fatal("missing issue: want an error")
	}
	if err := c.Transition(context.Background(), "9", scheduler.Role(99)); err == nil {
		t.Fatal("unknown role: want an error")
	}
}

func TestPostComment(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.AddIssue(trackertest.GLIssue{IID: 7})
	c := gl.Client(t)
	if err := c.PostComment(context.Background(), "7", "on it"); err != nil {
		t.Fatalf("PostComment: %v", err)
	}
	if n := gl.NotesOn(7); len(n) != 1 || n[0].Body != "on it" || n[0].Username != "jam-bot" {
		t.Fatalf("notes = %+v; want one by jam-bot", n)
	}
	if err := c.PostComment(context.Background(), "8", "lost"); err == nil {
		t.Fatal("missing issue: want an error")
	}
}
