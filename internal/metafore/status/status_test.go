package status

import (
	"slices"
	"testing"

	"github.com/aethons-tools/cove/internal/tracker"
)

// TestClassify covers each row of the Statuses table
// (the architecture book's status-view.md#statuses).
func TestClassify(t *testing.T) {
	open := []tracker.BoardBlocker{{Identifier: "COV-1", State: "Todo"}}
	done := []tracker.BoardBlocker{{Identifier: "COV-1", State: "Done", Satisfied: true}}
	notReady := &Request{Conflicts: []string{"COV-9"}}
	for _, tc := range []struct {
		name string
		i    tracker.BoardIssue
		req  *Request
		want Status
	}{
		{"done", tracker.BoardIssue{Role: tracker.RoleDone, Blockers: open}, notReady, Done},
		{"needs input", tracker.BoardIssue{Role: tracker.RoleNeedsInput}, nil, Blocked},
		{"blocked", tracker.BoardIssue{Role: tracker.RoleBlocked}, nil, Blocked},
		{"in progress, open blocker", tracker.BoardIssue{Role: tracker.RoleInProgress, Blockers: open}, nil, Blocked},
		{"in progress, request not ready", tracker.BoardIssue{Role: tracker.RoleInProgress}, notReady, Blocked},
		{"in review, open blocker", tracker.BoardIssue{Role: tracker.RoleInReview, Blockers: open}, nil, Blocked},
		{"in review, request not ready", tracker.BoardIssue{Role: tracker.RoleInReview}, notReady, Blocked},
		{"in review", tracker.BoardIssue{Role: tracker.RoleInReview, Blockers: done}, nil, Review},
		{"in progress", tracker.BoardIssue{Role: tracker.RoleInProgress}, &Request{Ready: true}, Progress},
		{"ready, open blocker", tracker.BoardIssue{Role: tracker.RoleReady, Blockers: open}, nil, Waiting},
		{"ready, request not ready", tracker.BoardIssue{Role: tracker.RoleReady}, notReady, Waiting},
		{"ready, blockers satisfied", tracker.BoardIssue{Role: tracker.RoleReady, Blockers: done}, nil, Ready},
		{"ready, request ready", tracker.BoardIssue{Role: tracker.RoleReady}, &Request{Ready: true}, Ready},
		{"backlog", tracker.BoardIssue{Role: tracker.RoleUnmapped}, nil, Plan},
		{"backlog, open blocker", tracker.BoardIssue{Role: tracker.RoleUnmapped, Blockers: open}, nil, Plan},
		{"backlog, request not ready", tracker.BoardIssue{Role: tracker.RoleUnmapped}, notReady, Plan},
		{"ready, spec not approved", tracker.BoardIssue{Role: tracker.RoleReady}, &Request{Ready: true, Unapproved: true}, Waiting},
		{"in progress, request not approved", tracker.BoardIssue{Role: tracker.RoleInProgress}, &Request{Ready: true, Unapproved: true}, Blocked},
		{"backlog, request not approved", tracker.BoardIssue{Role: tracker.RoleUnmapped}, &Request{Ready: true, Unapproved: true}, Plan},
	} {
		if got := Classify(tc.i, tc.req); got != tc.want {
			t.Errorf("%s: Classify = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func testMap() Map {
	return Map{Districts: []District{
		{ID: "a", Pages: []string{"n1"}},
		{ID: "b", Pages: []string{"p2"}},
		{ID: "p", Outside: true, Teams: []string{"AET"}},
	}}
}

func TestPlace(t *testing.T) {
	m := testMap()
	// The districts that cover the pages with these labels (books.Cover).
	byLabel := map[string]string{"arch/book-build": "b", "arch/usage/jam/session-card": "a"}
	for _, tc := range []struct {
		name string
		own  string
		i    tracker.BoardIssue
		want string
	}{
		{"first matching label", "COV", tracker.BoardIssue{Team: "COV", Labels: []string{"bug", "page:arch/book-build", "page:arch/usage/jam/session-card"}}, "b"},
		{"later label", "COV", tracker.BoardIssue{Team: "COV", Labels: []string{"page:arch/nowhere", "page:arch/usage/jam/session-card"}}, "a"},
		{"other team", "COV", tracker.BoardIssue{Team: "AET"}, "p"},
		{"other team before labels", "COV", tracker.BoardIssue{Team: "AET", Labels: []string{"page:arch/book-build"}}, "p"},
		{"no page label", "COV", tracker.BoardIssue{Team: "COV", Labels: []string{"bug"}}, Unplaced},
		{"no match", "COV", tracker.BoardIssue{Team: "COV", Labels: []string{"page:arch/nowhere"}}, Unplaced},
		{"own team named by a district", "AET", tracker.BoardIssue{Team: "AET", Labels: []string{"page:arch/book-build"}}, "b"},
		{"own team in another case", "aet", tracker.BoardIssue{Team: "AET", Labels: []string{"page:arch/book-build"}}, "b"},
	} {
		if got := Place(m, tc.own, tc.i, byLabel); got != tc.want {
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
	if got := PlaceBlocker(m, "aet", tracker.BoardBlocker{Team: "AET"}); got != "" {
		t.Errorf("own team in another case: %q, want empty", got)
	}
}

func TestWaitsOn(t *testing.T) {
	blockers := []tracker.BoardBlocker{
		{Identifier: "COV-601", State: "In Review"},
		{Identifier: "COV-600", State: "Done", Satisfied: true},
	}
	canceled := []tracker.BoardBlocker{{Identifier: "COV-9", State: "Canceled"}}
	for _, tc := range []struct {
		name string
		i    tracker.BoardIssue
		req  *Request
		want []string
	}{
		{"in progress, blocker", tracker.BoardIssue{Role: tracker.RoleInProgress, Blockers: blockers}, nil, []string{"COV-601 (In Review)"}},
		{"in review, blocker", tracker.BoardIssue{Role: tracker.RoleInReview, Blockers: blockers}, nil, []string{"COV-601 (In Review)"}},
		{"needs input", tracker.BoardIssue{Role: tracker.RoleNeedsInput}, nil, []string{"an answer from its owner"}},
		{"blocked", tracker.BoardIssue{Role: tracker.RoleBlocked}, nil, []string{"an answer from its owner"}},
		{"needs input, blocker, request not ready", tracker.BoardIssue{Role: tracker.RoleNeedsInput, Blockers: blockers}, &Request{Stale: []Stale{{Page: "help/a.md"}}},
			[]string{"COV-601 (In Review)", "an answer from its owner", "request: stale"}},
		{"blocked, blocker", tracker.BoardIssue{Role: tracker.RoleBlocked, Blockers: blockers}, nil, []string{"COV-601 (In Review)", "an answer from its owner"}},
		{"ready, blocker", tracker.BoardIssue{Role: tracker.RoleReady, Blockers: blockers}, nil, []string{"COV-601 (In Review)"}},
		{"ready, stale request", tracker.BoardIssue{Role: tracker.RoleReady}, &Request{Stale: []Stale{{Page: "help/a.md"}}}, []string{"request: stale"}},
		{"ready, after-blocked request", tracker.BoardIssue{Role: tracker.RoleReady}, &Request{BlockedBy: []string{"COV-555"}}, []string{"request: after COV-555"}},
		{"ready, request not ready", tracker.BoardIssue{Role: tracker.RoleReady}, &Request{}, []string{"request: not ready"}},
		{"ready, request ready", tracker.BoardIssue{Role: tracker.RoleReady}, &Request{Ready: true}, nil},
		{"ready, spec not approved", tracker.BoardIssue{Role: tracker.RoleReady}, &Request{Ready: true, Unapproved: true}, []string{"spec: not approved"}},
		{"ready, spec not approved, stale", tracker.BoardIssue{Role: tracker.RoleReady}, &Request{Unapproved: true, Stale: []Stale{{Page: "help/a.md"}}},
			[]string{"spec: not approved", "request: stale"}},
		{"done, canceled blocker", tracker.BoardIssue{Role: tracker.RoleDone, Blockers: canceled}, &Request{Conflicts: []string{"x"}}, nil},
		{"in review", tracker.BoardIssue{Role: tracker.RoleInReview}, nil, nil},
		{"in progress", tracker.BoardIssue{Role: tracker.RoleInProgress}, nil, nil},
		{"backlog, open blocker", tracker.BoardIssue{Role: tracker.RoleUnmapped, Blockers: blockers}, nil, nil},
	} {
		if got := WaitsOn(tc.i, tc.req); !slices.Equal(got, tc.want) || (tc.want == nil) != (got == nil) {
			t.Errorf("%s: WaitsOn = %q, want %q", tc.name, got, tc.want)
		}
	}
}
