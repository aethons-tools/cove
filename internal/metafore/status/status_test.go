package status

import (
	"slices"
	"testing"
)

// TestClassify covers each row of the Statuses table
// (the architecture book's status-view.md#statuses).
func TestClassify(t *testing.T) {
	open := []BoardBlocker{{Identifier: "COV-1", State: "Todo"}}
	done := []BoardBlocker{{Identifier: "COV-1", State: "Done", Satisfied: true}}
	notReady := &Request{Conflicts: []string{"COV-9"}}
	for _, tc := range []struct {
		name string
		i    BoardIssue
		req  *Request
		want Status
	}{
		{"done", BoardIssue{Role: RoleDone, Blockers: open}, notReady, Done},
		{"needs input", BoardIssue{Role: RoleNeedsInput}, nil, Blocked},
		{"blocked", BoardIssue{Role: RoleBlocked}, nil, Blocked},
		{"in progress, open blocker", BoardIssue{Role: RoleInProgress, Blockers: open}, nil, Blocked},
		{"in progress, request not ready", BoardIssue{Role: RoleInProgress}, notReady, Blocked},
		{"in review, open blocker", BoardIssue{Role: RoleInReview, Blockers: open}, nil, Blocked},
		{"in review, request not ready", BoardIssue{Role: RoleInReview}, notReady, Blocked},
		{"in review", BoardIssue{Role: RoleInReview, Blockers: done}, nil, Review},
		{"in progress", BoardIssue{Role: RoleInProgress}, &Request{Ready: true}, Progress},
		{"ready, open blocker", BoardIssue{Role: RoleReady, Blockers: open}, nil, Waiting},
		{"ready, request not ready", BoardIssue{Role: RoleReady}, notReady, Waiting},
		{"ready, blockers satisfied", BoardIssue{Role: RoleReady, Blockers: done}, nil, Ready},
		{"ready, request ready", BoardIssue{Role: RoleReady}, &Request{Ready: true}, Ready},
		{"backlog", BoardIssue{Role: RoleUnmapped}, nil, Plan},
		{"backlog, open blocker", BoardIssue{Role: RoleUnmapped, Blockers: open}, nil, Plan},
		{"backlog, request not ready", BoardIssue{Role: RoleUnmapped}, notReady, Plan},
		{"ready, spec not approved", BoardIssue{Role: RoleReady}, &Request{Ready: true, Unapproved: true}, Waiting},
		{"in progress, request not approved", BoardIssue{Role: RoleInProgress}, &Request{Ready: true, Unapproved: true}, Blocked},
		{"backlog, request not approved", BoardIssue{Role: RoleUnmapped}, &Request{Ready: true, Unapproved: true}, Plan},
		{"todo, autonomous", BoardIssue{Role: RoleTodo, Lane: LaneAutonomous}, nil, Ready},
		{"todo, attended", BoardIssue{Role: RoleTodo, Lane: LaneAttended, Blockers: done}, &Request{Ready: true}, Ready},
		{"todo, no lane", BoardIssue{Role: RoleTodo}, nil, Plan},
		{"todo, unknown lane", BoardIssue{Role: RoleTodo, Lane: "someday"}, nil, Plan},
		{"todo, no lane, open blocker", BoardIssue{Role: RoleTodo, Blockers: open}, nil, Plan},
		{"todo, no lane, spec not approved", BoardIssue{Role: RoleTodo}, &Request{Ready: true, Unapproved: true}, Plan},
		{"todo, open blocker", BoardIssue{Role: RoleTodo, Lane: LaneAutonomous, Blockers: open}, nil, Waiting},
		{"todo, request not ready", BoardIssue{Role: RoleTodo, Lane: LaneAttended}, notReady, Waiting},
		{"todo, spec not approved", BoardIssue{Role: RoleTodo, Lane: LaneAutonomous}, &Request{Ready: true, Unapproved: true}, Waiting},
		{"native backlog", BoardIssue{Role: RoleBacklog, Lane: LaneAutonomous}, nil, Plan},
		{"native backlog, open blocker", BoardIssue{Role: RoleBacklog, Blockers: open}, nil, Plan},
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
		i    BoardIssue
		want string
	}{
		{"first matching label", "COV", BoardIssue{Team: "COV", Labels: []string{"bug", "page:arch/book-build", "page:arch/usage/jam/session-card"}}, "b"},
		{"later label", "COV", BoardIssue{Team: "COV", Labels: []string{"page:arch/nowhere", "page:arch/usage/jam/session-card"}}, "a"},
		{"other team", "COV", BoardIssue{Team: "AET"}, "p"},
		{"other team before labels", "COV", BoardIssue{Team: "AET", Labels: []string{"page:arch/book-build"}}, "p"},
		{"no page label", "COV", BoardIssue{Team: "COV", Labels: []string{"bug"}}, Unplaced},
		{"no match", "COV", BoardIssue{Team: "COV", Labels: []string{"page:arch/nowhere"}}, Unplaced},
		{"own team named by a district", "AET", BoardIssue{Team: "AET", Labels: []string{"page:arch/book-build"}}, "b"},
		{"own team in another case", "aet", BoardIssue{Team: "AET", Labels: []string{"page:arch/book-build"}}, "b"},
	} {
		if got := Place(m, tc.own, tc.i, byLabel); got != tc.want {
			t.Errorf("%s: Place = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestPlaceBlocker(t *testing.T) {
	m := testMap()
	if got := PlaceBlocker(m, "COV", BoardBlocker{Team: "AET"}); got != "p" {
		t.Errorf("other team: %q, want p", got)
	}
	if got := PlaceBlocker(m, "COV", BoardBlocker{Team: "COV"}); got != "" {
		t.Errorf("own team: %q, want empty", got)
	}
	if got := PlaceBlocker(m, "COV", BoardBlocker{Team: ""}); got != "" {
		t.Errorf("unreadable: %q, want empty", got)
	}
	if got := PlaceBlocker(m, "AET", BoardBlocker{Team: "AET"}); got != "" {
		t.Errorf("own team named by a district: %q, want empty", got)
	}
	if got := PlaceBlocker(m, "aet", BoardBlocker{Team: "AET"}); got != "" {
		t.Errorf("own team in another case: %q, want empty", got)
	}
}

func TestWaitsOn(t *testing.T) {
	blockers := []BoardBlocker{
		{Identifier: "COV-601", State: "In Review"},
		{Identifier: "COV-600", State: "Done", Satisfied: true},
	}
	canceled := []BoardBlocker{{Identifier: "COV-9", State: "Canceled"}}
	for _, tc := range []struct {
		name string
		i    BoardIssue
		req  *Request
		want []string
	}{
		{"in progress, blocker", BoardIssue{Role: RoleInProgress, Blockers: blockers}, nil, []string{"COV-601 (In Review)"}},
		{"in review, blocker", BoardIssue{Role: RoleInReview, Blockers: blockers}, nil, []string{"COV-601 (In Review)"}},
		{"needs input", BoardIssue{Role: RoleNeedsInput}, nil, []string{"an answer from its owner"}},
		{"blocked", BoardIssue{Role: RoleBlocked}, nil, []string{"an answer from its owner"}},
		{"needs input, blocker, request not ready", BoardIssue{Role: RoleNeedsInput, Blockers: blockers}, &Request{Stale: []Stale{{Page: "help/a.md"}}},
			[]string{"COV-601 (In Review)", "an answer from its owner", "request: stale"}},
		{"blocked, blocker", BoardIssue{Role: RoleBlocked, Blockers: blockers}, nil, []string{"COV-601 (In Review)", "an answer from its owner"}},
		{"ready, blocker", BoardIssue{Role: RoleReady, Blockers: blockers}, nil, []string{"COV-601 (In Review)"}},
		{"ready, stale request", BoardIssue{Role: RoleReady}, &Request{Stale: []Stale{{Page: "help/a.md"}}}, []string{"request: stale"}},
		{"ready, after-blocked request", BoardIssue{Role: RoleReady}, &Request{BlockedBy: []string{"COV-555"}}, []string{"request: after COV-555"}},
		{"ready, request not ready", BoardIssue{Role: RoleReady}, &Request{}, []string{"request: not ready"}},
		{"ready, request ready", BoardIssue{Role: RoleReady}, &Request{Ready: true}, nil},
		{"ready, spec not approved", BoardIssue{Role: RoleReady}, &Request{Ready: true, Unapproved: true}, []string{"spec: not approved"}},
		{"ready, spec not approved, stale", BoardIssue{Role: RoleReady}, &Request{Unapproved: true, Stale: []Stale{{Page: "help/a.md"}}},
			[]string{"spec: not approved", "request: stale"}},
		{"done, canceled blocker", BoardIssue{Role: RoleDone, Blockers: canceled}, &Request{Conflicts: []string{"x"}}, nil},
		{"in review", BoardIssue{Role: RoleInReview}, nil, nil},
		{"in progress", BoardIssue{Role: RoleInProgress}, nil, nil},
		{"backlog, open blocker", BoardIssue{Role: RoleUnmapped, Blockers: blockers}, nil, nil},
		{"todo, no lane, open blocker", BoardIssue{Role: RoleTodo, Blockers: blockers}, nil, nil},
	} {
		if got := WaitsOn(tc.i, tc.req); !slices.Equal(got, tc.want) || (tc.want == nil) != (got == nil) {
			t.Errorf("%s: WaitsOn = %q, want %q", tc.name, got, tc.want)
		}
	}
}
