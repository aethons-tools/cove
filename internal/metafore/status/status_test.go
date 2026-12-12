package status

import (
	"slices"
	"testing"

	"github.com/aethons-tools/cove/internal/tracker"
)

func TestClassifyPrecedence(t *testing.T) {
	open := []tracker.BoardBlocker{{Identifier: "COV-1", State: "Todo"}}
	done := []tracker.BoardBlocker{{Identifier: "COV-1", State: "Done", Satisfied: true}}
	for _, tc := range []struct {
		name string
		i    tracker.BoardIssue
		want Status
	}{
		{"done", tracker.BoardIssue{Role: tracker.RoleDone, Blockers: open}, Done},
		{"in progress, blocked", tracker.BoardIssue{Role: tracker.RoleInProgress, Blockers: open}, Blocked},
		{"ready, blockers satisfied", tracker.BoardIssue{Role: tracker.RoleReady, Blockers: done}, Ready},
		{"in review", tracker.BoardIssue{Role: tracker.RoleInReview}, Progress},
		{"in progress", tracker.BoardIssue{Role: tracker.RoleInProgress}, Progress},
		{"unmapped", tracker.BoardIssue{Role: tracker.RoleUnmapped}, Plan},
		{"unmapped, blocked", tracker.BoardIssue{Role: tracker.RoleUnmapped, Blockers: open}, Blocked},
	} {
		if got := Classify(tc.i, nil); got != tc.want {
			t.Errorf("%s: Classify = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestClassifyStates(t *testing.T) {
	for _, r := range []tracker.BoardRole{tracker.RoleNeedsInput, tracker.RoleBlocked} {
		if got := Classify(tracker.BoardIssue{Role: r}, nil); got != Blocked {
			t.Errorf("%s: Classify = %q, want blocked", r, got)
		}
	}
}

func TestClassifyRequest(t *testing.T) {
	i := tracker.BoardIssue{Role: tracker.RoleReady}
	if got := Classify(i, &Request{Ready: false, Conflicts: []string{"COV-1"}}); got != Blocked {
		t.Errorf("conflicting request: %q, want blocked", got)
	}
	if got := Classify(i, &Request{Ready: true}); got != Ready {
		t.Errorf("ready request: %q, want ready", got)
	}
	if got := Classify(i, nil); got != Ready {
		t.Errorf("no request: %q, want ready", got)
	}
}

func testMap() Map {
	return Map{Districts: []District{
		{ID: "a", Pages: []string{"arch/usage/jam/session-*"}},
		{ID: "b", Pages: []string{"arch/book-build"}},
		{ID: "p", Outside: true, Teams: []string{"AET"}},
	}}
}

func TestPlace(t *testing.T) {
	m := testMap()
	for _, tc := range []struct {
		name string
		i    tracker.BoardIssue
		want string
	}{
		{"first matching label", tracker.BoardIssue{Team: "COV", Labels: []string{"bug", "page:arch/book-build", "page:arch/usage/jam/session-card"}}, "b"},
		{"glob", tracker.BoardIssue{Team: "COV", Labels: []string{"page:arch/nowhere", "page:arch/usage/jam/session-card"}}, "a"},
		{"other team", tracker.BoardIssue{Team: "AET"}, "p"},
		{"other team before labels", tracker.BoardIssue{Team: "AET", Labels: []string{"page:arch/book-build"}}, "p"},
		{"no page label", tracker.BoardIssue{Team: "COV", Labels: []string{"bug"}}, Unplaced},
		{"no match", tracker.BoardIssue{Team: "COV", Labels: []string{"page:arch/nowhere"}}, Unplaced},
		{"own team named by a district", tracker.BoardIssue{Team: "AET", Labels: []string{"page:arch/book-build"}}, "b"},
	} {
		own := "COV"
		if tc.name == "own team named by a district" {
			own = "AET"
		}
		if got := Place(m, own, tc.i); got != tc.want {
			t.Errorf("%s: Place = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestPlaceBlocker(t *testing.T) {
	m := testMap()
	if got := PlaceBlocker(m, "COV", tracker.BoardBlocker{Team: "AET"}); got != "p" {
		t.Errorf("other team: %q, want p", got)
	}
	if got := PlaceBlocker(m, "COV", tracker.BoardBlocker{Team: "COV"}); got != "" {
		t.Errorf("own team: %q, want empty", got)
	}
	if got := PlaceBlocker(m, "COV", tracker.BoardBlocker{Team: ""}); got != "" {
		t.Errorf("unreadable: %q, want empty", got)
	}
	if got := PlaceBlocker(m, "AET", tracker.BoardBlocker{Team: "AET"}); got != "" {
		t.Errorf("own team named by a district: %q, want empty", got)
	}
}

func TestWaitsOn(t *testing.T) {
	i := tracker.BoardIssue{Role: tracker.RoleInProgress, Blockers: []tracker.BoardBlocker{
		{Identifier: "COV-601", State: "In Review"},
		{Identifier: "COV-600", State: "Done", Satisfied: true},
	}}
	if got := WaitsOn(i, nil); !slices.Equal(got, []string{"COV-601 (In Review)"}) {
		t.Errorf("blocker: %q", got)
	}
	if got := WaitsOn(tracker.BoardIssue{Role: tracker.RoleNeedsInput}, nil); !slices.Equal(got, []string{"an answer from its owner"}) {
		t.Errorf("needs input: %q", got)
	}
	stale := &Request{Stale: []Stale{{Slot: "2"}}}
	if got := WaitsOn(tracker.BoardIssue{Role: tracker.RoleReady}, stale); !slices.Equal(got, []string{"request: stale"}) {
		t.Errorf("stale request: %q", got)
	}
	if got := WaitsOn(tracker.BoardIssue{Role: tracker.RoleReady}, &Request{Ready: true}); len(got) != 0 {
		t.Errorf("ready request: %q, want none", got)
	}
	if got := WaitsOn(tracker.BoardIssue{Role: tracker.RoleReady}, &Request{BlockedBy: []string{"COV-555"}}); !slices.Equal(got, []string{"request: after COV-555"}) {
		t.Errorf("after-blocked request: %q", got)
	}
	done := tracker.BoardIssue{Role: tracker.RoleDone, Blockers: []tracker.BoardBlocker{{Identifier: "COV-9", State: "Canceled"}}}
	if got := WaitsOn(done, &Request{Conflicts: []string{"x"}}); got != nil {
		t.Errorf("done ticket: %q, want nil", got)
	}
	if got := WaitsOn(tracker.BoardIssue{Role: tracker.RoleInProgress}, nil); got != nil {
		t.Errorf("unblocked ticket: %q, want nil", got)
	}
}
