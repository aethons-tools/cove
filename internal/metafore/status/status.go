// Package status is the status view's pure logic: the board it reads, which
// of seven statuses a ticket is in, what it waits on, and which district of the project's map it
// stands on (the architecture book's status-view.md).
package status

import (
	"slices"
	"strings"
)

// Status is where a ticket shows in the view.
type Status string

// The statuses, in precedence order: a ticket takes the first that fits.
const (
	Done     Status = "done"
	Blocked  Status = "blocked"
	Review   Status = "review"
	Progress Status = "progress"
	Waiting  Status = "waiting"
	Ready    Status = "ready"
	Plan     Status = "plan"
)

// Unplaced is the lot of the tickets no district takes, drawn as
// "Not on any page".
const Unplaced = "_unplaced"

// Request is Check's state for one open request, as requests.json carries it
// and books.Check works it out (books-requests.md, "A request's Check
// state"). DeadLinks lists the links, as written, that name no page.
// Unapproved isn't Check's: the status view sets it while the ticket's own
// spec, or that of a unit over it, is draft or proposed (specs.md, "The
// approval gate"), which holds the ticket up whatever Check says.
type Request struct {
	Ready      bool     `json:"ready"`
	Conflicts  []string `json:"conflicts"`
	Stale      []Stale  `json:"stale"`
	BlockedBy  []string `json:"blockedBy"`
	NotAfter   []string `json:"notAfter"`
	DeadLinks  []string `json:"deadLinks"`
	Errors     int      `json:"errors"`
	Unapproved bool     `json:"-"`
}

// Stale is a page a request removes that has changed or is gone since the
// request was written, or, with Field, a front-matter field of Page that
// the request changes, whose value has changed or is gone.
type Stale struct {
	Page  string `json:"page"`
	Node  string `json:"node,omitempty"` // a node id; the block model only
	Field string `json:"field,omitempty"`
}

// Requests is requests.json: Check's state for each open request, by
// request id.
type Requests struct {
	Requests map[string]Request `json:"requests"`
}

// Map is map.json: the map.yml the project's map holds, as the status page reads it.
type Map struct {
	Title     string     `json:"title"`
	Districts []District `json:"districts"`
	Links     [][]string `json:"links"` // pairs of district ids
}

// District is one block of the map.
type District struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	At      []float64 `json:"at"`   // grid position of the back corner
	Size    []float64 `json:"size"` // width and depth, in grid units
	Height  float64   `json:"height"`
	Outside bool      `json:"outside"` // a system the project talks to
	Teams   []string  `json:"teams"`   // key prefixes, tracker teams or repos whose tickets land here
	Pages   []string  `json:"pages"`   // the page (p…) and nav entry (n…) ids it covers
}

// Classify gives a ticket's status. req is the ticket's request: its own,
// when the ticket is a request's parent unit, else its parent unit's; nil
// when it has none. A todo ticket is ready or waiting only with a lane:
// with none, nobody picks it up, and it needs planning, whatever it waits
// on. A tracker-backed ticket in its tracker's ready state is ready, as
// before its project's cutover.
func Classify(i BoardIssue, req *Request) Status {
	started := i.Role == RoleInProgress || i.Role == RoleInReview
	queued := i.Role == RoleReady || i.Role == RoleTodo && (i.Lane == LaneAutonomous || i.Lane == LaneAttended)
	switch {
	case i.Role == RoleDone:
		return Done
	case i.Role == RoleNeedsInput || i.Role == RoleBlocked, started && waiting(i, req):
		return Blocked
	case i.Role == RoleInReview:
		return Review
	case i.Role == RoleInProgress:
		return Progress
	case queued && waiting(i, req):
		return Waiting
	case queued:
		return Ready
	}
	return Plan
}

// waiting reports whether a ticket waits on another ticket or on its request:
// it has an unsatisfied blocker, or a request that isn't ready or approved.
func waiting(i BoardIssue, req *Request) bool {
	if req != nil && (!req.Ready || req.Unapproved) {
		return true
	}
	return slices.ContainsFunc(i.Blockers, func(b BoardBlocker) bool { return !b.Satisfied })
}

// WaitsOn lists, for people, what a blocked or waiting ticket waits on: each
// unsatisfied blocker with its state, its owner's answer, its request's
// spec's approval, and its request's findings. It is nil for a ticket of any other
// status.
func WaitsOn(i BoardIssue, req *Request) []string {
	if st := Classify(i, req); st != Blocked && st != Waiting {
		return nil
	}
	var out []string
	for _, b := range i.Blockers {
		if !b.Satisfied {
			out = append(out, b.Identifier+" ("+b.State+")")
		}
	}
	if i.Role == RoleNeedsInput || i.Role == RoleBlocked {
		out = append(out, "an answer from its owner")
	}
	if req != nil && req.Unapproved {
		out = append(out, "spec: not approved")
	}
	if req == nil || req.Ready {
		return out
	}
	n := len(out)
	if len(req.Conflicts) > 0 {
		out = append(out, "request: conflict")
	}
	if len(req.Stale) > 0 {
		out = append(out, "request: stale")
	}
	if len(req.NotAfter) > 0 {
		out = append(out, "request: not-after")
	}
	if req.Errors > 0 {
		out = append(out, "request: format error")
	}
	for _, id := range req.BlockedBy {
		out = append(out, "request: after "+id)
	}
	if len(out) == n {
		out = append(out, "request: not ready")
	}
	return out
}

// Place gives the district a ticket stands on: for a ticket from another team
// than ownTeam (as for PlaceBlocker), the one whose teams name its team; else
// the one that covers its first page: label that a district covers
// (byLabel, a page's label to the district that covers the page, by
// books.Cover); else Unplaced. A ticket is never placed by its title. Teams
// compare without regard to case: an issue key names a GitHub or GitLab
// repository in lowercase.
func Place(m Map, ownTeam string, i BoardIssue, byLabel map[string]string) string {
	if !strings.EqualFold(i.Team, ownTeam) {
		if d := byTeam(m, i.Team); d != "" {
			return d
		}
	}
	for _, l := range i.Labels {
		label, ok := strings.CutPrefix(l, "page:")
		if !ok {
			continue
		}
		if d := byLabel[label]; d != "" {
			return d
		}
	}
	return Unplaced
}

// PlaceBlocker gives the district an outside blocker is drawn on: the one
// whose teams name the blocker's team. It is "" when the blocker is the
// project's own (ownTeam: the project's tracker team key or repository
// while it has a requisitioner block, else its key-prefix), unreadable, or named by no
// district; such a blocker isn't drawn on its own.
func PlaceBlocker(m Map, ownTeam string, b BoardBlocker) string {
	if strings.EqualFold(b.Team, ownTeam) {
		return ""
	}
	return byTeam(m, b.Team)
}

func byTeam(m Map, team string) string {
	if team == "" {
		return ""
	}
	for _, d := range m.Districts {
		if slices.Contains(d.Teams, team) {
			return d.ID
		}
	}
	return ""
}
