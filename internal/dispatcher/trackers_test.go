package dispatcher

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/tracker/trackertest"
)

// TestRequisitionerOnBothTrackers runs one real poll pass of the
// Requisitioner against each tracker's fake, through the shared interface:
// only the dispatch-labeled issue is claimed and raised, keyed by its
// ticket key; every other issue's state is untouched.
func TestRequisitionerOnBothTrackers(t *testing.T) {
	for _, c := range trackertest.Both(t) {
		t.Run(c.Kind, func(t *testing.T) {
			raiser := &fakeRaiser{}
			d := New(c.Tracker, raiser, &fakeRegistry{}, &fakeAdmitter{grant: true}, Config{Role: "worker", Project: "acme"}, nil)
			d.tick(context.Background())
			if len(raiser.specs) != 1 {
				t.Fatalf("raised %d; want 1: %+v", len(raiser.specs), raiser.specs)
			}
			s := raiser.specs[0]
			if s.Unit != c.Key || s.Mission != "Fix the build" || !strings.Contains(s.Prompt, c.Key) || !strings.Contains(s.Prompt, "It is red.") {
				t.Fatalf("spec = %+v", s)
			}
			if got := c.State(); got != "in-progress" {
				t.Fatalf("claimed issue state = %q; want in-progress", got)
			}
			// The issues not dispatched are left as they were: the unlabeled
			// one, and (GitHub) the pull request labelled like the claimed one.
			untouched := map[string]string{}
			if c.Linear != nil {
				untouched["ACME-2"] = c.Linear.IssueState("lin-2")
			}
			if c.GitHub != nil {
				untouched["#2"], untouched["#3 (pull request)"] = c.GitHub.State(2), c.GitHub.State(3)
			}
			for issue, state := range untouched {
				if state != "Ready" && state != "ready" {
					t.Errorf("%s state = %q; want untouched (ready)", issue, state)
				}
			}
		})
	}
}

// TestRequisitionerClaimsByPriority: with room for one session and two
// ready Linear issues, the Urgent one is claimed although the No-priority
// one is older and listed first (COV-713).
func TestRequisitionerClaimsByPriority(t *testing.T) {
	lin := trackertest.NewLinear(t, "ACME", "Jam")
	older := time.Date(2026, 12, 13, 15, 46, 0, 0, time.UTC)
	lin.AddIssue(trackertest.LinIssue{ID: "lin-1", Identifier: "ACME-1", Title: "No priority", State: "Ready",
		Labels: []string{"dispatch:go"}, CreatedAt: older})
	lin.AddIssue(trackertest.LinIssue{ID: "lin-2", Identifier: "ACME-2", Title: "Urgent", State: "Ready",
		Labels: []string{"dispatch:go"}, Priority: 1, CreatedAt: older.Add(time.Hour)})
	raiser := &fakeRaiser{}
	d := New(lin.Client(t), raiser, &fakeRegistry{}, &fakeAdmitter{allow: 1}, Config{Role: "worker", Project: "acme"}, nil)
	d.tick(context.Background())
	var units []string
	for _, s := range raiser.specs {
		units = append(units, s.Unit)
	}
	if len(units) != 1 || units[0] != "ACME-2" {
		t.Fatalf("raised %v; want only ACME-2 (Urgent)", units)
	}
	if got := lin.IssueState("lin-1"); got != "Ready" {
		t.Errorf("ACME-1 state = %q; want Ready (waits for a slot)", got)
	}
}
