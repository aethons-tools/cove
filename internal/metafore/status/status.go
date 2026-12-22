// Package status is the status view's pure logic: which of seven statuses a
// ticket is in, what it waits on, and which district of the project's map it
// stands on (metafore/books/architecture/usage/jam/status-view.md).
package status

import (
	"path"
	"slices"
	"strings"

	"github.com/aethons-tools/cove/internal/tracker"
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
// Unapproved isn't Check's: the status view sets it when the request is the
// ticket's parent unit's and is draft or proposed (books-lifecycle.md, "The
// states"), which holds the ticket up whatever Check says.
type Request struct {
	Ready      bool     `json:"ready"`
	Conflicts  []string `json:"conflicts"`
	Stale      []Stale  `json:"stale"`
	BlockedBy  []string `json:"blockedBy"`
	Unanchored []string `json:"unanchored"`
	NotAfter   []string `json:"notAfter"`
	DeadLinks  []string `json:"deadLinks"`
	Errors     int      `json:"errors"`
	Unapproved bool     `json:"-"`
}

// Stale is a slot, page, or front-matter field (Page's Field) whose hash
// no longer matches the book.
type Stale struct {
	Slot     string `json:"slot,omitempty"`
	Page     string `json:"page,omitempty"`
	Field    string `json:"field,omitempty"`
	Anchored string `json:"anchored"`
	Actual   string `json:"actual"`
}

// Requests is requests.json: Check's state for each open request, by
// request id.
type Requests struct {
	Requests map[string]Request `json:"requests"`
}

// Map is map.json: metafore/map.yml, as the book build publishes it.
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
	Teams   []string  `json:"teams"`   // tracker teams or repos whose tickets land here
	Pages   []string  `json:"pages"`   // page-label globs
}

// Classify gives a ticket's status. req is the ticket's request: its own,
// when the ticket is a request's parent unit, else its parent unit's; nil
// when it has none.
func Classify(i tracker.BoardIssue, req *Request) Status {
	started := i.Role == tracker.RoleInProgress || i.Role == tracker.RoleInReview
	switch {
	case i.Role == tracker.RoleDone:
		return Done
	case i.Role == tracker.RoleNeedsInput || i.Role == tracker.RoleBlocked, started && waiting(i, req):
		return Blocked
	case i.Role == tracker.RoleInReview:
		return Review
	case i.Role == tracker.RoleInProgress:
		return Progress
	case i.Role == tracker.RoleReady && waiting(i, req):
		return Waiting
	case i.Role == tracker.RoleReady:
		return Ready
	}
	return Plan
}

// waiting reports whether a ticket waits on another ticket or on its request:
// it has an unsatisfied blocker, or a request that isn't ready or approved.
func waiting(i tracker.BoardIssue, req *Request) bool {
	if req != nil && (!req.Ready || req.Unapproved) {
		return true
	}
	return slices.ContainsFunc(i.Blockers, func(b tracker.BoardBlocker) bool { return !b.Satisfied })
}

// WaitsOn lists, for people, what a blocked or waiting ticket waits on: each
// unsatisfied blocker with its state, its owner's answer, its request's
// approval, and its request's findings. It is nil for a ticket of any other
// status.
func WaitsOn(i tracker.BoardIssue, req *Request) []string {
	if st := Classify(i, req); st != Blocked && st != Waiting {
		return nil
	}
	var out []string
	for _, b := range i.Blockers {
		if !b.Satisfied {
			out = append(out, b.Identifier+" ("+b.State+")")
		}
	}
	if i.Role == tracker.RoleNeedsInput || i.Role == tracker.RoleBlocked {
		out = append(out, "an answer from its owner")
	}
	if req != nil && req.Unapproved {
		out = append(out, "request: not approved")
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
	if len(req.Unanchored) > 0 {
		out = append(out, "request: unanchored slot")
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
// the one its first matching page: label leads to; else Unplaced. A ticket is
// never placed by its title. Teams compare without regard to case: an issue
// key names a GitHub or GitLab repository in lowercase.
func Place(m Map, ownTeam string, i tracker.BoardIssue) string {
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
		for _, d := range m.Districts {
			for _, glob := range d.Pages {
				if ok, _ := path.Match(glob, label); ok {
					return d.ID
				}
			}
		}
	}
	return Unplaced
}

// PlaceBlocker gives the district an outside blocker is drawn on: the one
// whose teams name the blocker's team. It is "" when the blocker is the
// project's own (ownTeam: the requisitioner config's Team, Repo or Project),
// unreadable, or named by no district; such a blocker isn't drawn on its own.
func PlaceBlocker(m Map, ownTeam string, b tracker.BoardBlocker) string {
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
