package status

import (
	"context"
	"time"
)

// BoardRole is a ticket's role on the board: its unit's status, as the
// status view reads it (the architecture book's status-view.md).
type BoardRole string

// The board roles: a unit's statuses. RoleReady and RoleUnmapped are a
// tracker-backed unit's until its project's cutover, which converts them to
// RoleTodo and RoleBacklog (work-cutover.md#each-unit).
const (
	RoleBacklog    BoardRole = "backlog"
	RoleTodo       BoardRole = "todo"
	RoleReady      BoardRole = "ready"
	RoleInProgress BoardRole = "in-progress"
	RoleInReview   BoardRole = "in-review"
	RoleNeedsInput BoardRole = "needs-input"
	RoleBlocked    BoardRole = "blocked"
	RoleDone       BoardRole = "done"
	RoleCanceled   BoardRole = "canceled"
	RoleUnmapped   BoardRole = "unmapped"
)

// The lanes a todo ticket is picked up by: anything else (none) is nobody.
// They are jam.UnitLane's values, which this package doesn't import.
const (
	LaneAutonomous = "autonomous"
	LaneAttended   = "attended"
)

// BoardBlocker is one ticket a board issue waits on.
type BoardBlocker struct {
	Identifier string `json:"identifier"`
	// Title and URL are empty for a blocker in a project the viewer isn't
	// a member of (the status API blanks them).
	Title string `json:"title"`
	URL   string `json:"url"`
	// State is the blocker's status, or for a tracker-backed one its
	// tracker's state name; "unknown" when the token can't read it.
	State string `json:"state"`
	// Team is the prefix of the blocker's key; "" when unreadable.
	Team string `json:"team"`
	// Satisfied is true when the Requisitioner counts the blocker as cleared:
	// a done one (a canceled one still blocks, but for GitHub, where any
	// closed issue satisfies).
	Satisfied bool `json:"satisfied"`
	// Project is the Jam project id of the blocker's unit; "" when the
	// lister doesn't read it, or the unit has none.
	Project string `json:"project,omitempty"`
}

// BoardIssue is one ticket on a project's board.
type BoardIssue struct {
	Identifier string `json:"identifier"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	// State is the unit's status, or for a tracker-backed unit its
	// tracker's state name.
	State  string    `json:"state"`
	Role   BoardRole `json:"role"`
	Team   string    `json:"team"` // the prefix of its key: COV for COV-766, owner/repo for owner/repo#12
	Labels []string  `json:"labels"`
	// Pages are the book pages the unit concerns, by page id; one may name
	// no page.
	Pages []string `json:"pages,omitempty"`
	// Owner is user:<name> or session:<name>; "" for none.
	Owner string `json:"owner,omitempty"`
	// Lane is how its work is picked up: LaneAutonomous, LaneAttended, or ""
	// for none.
	Lane string `json:"lane,omitempty"`
	// Own reports a unit of Jam's own, not a tracker-backed one.
	Own      bool           `json:"own,omitempty"`
	Updated  time.Time      `json:"updated"`
	DoneAt   time.Time      `json:"doneAt"` // zero unless Role is RoleDone
	Blockers []BoardBlocker `json:"blockers"`
	// Parent is the parent issue's identifier; "" for none, or when the
	// lister doesn't read it.
	Parent string `json:"parent,omitempty"`
	// ParentProject is the Jam project id of the parent's unit, whose
	// books hold its request; "" when the lister doesn't read it, which
	// reads as the board's own project.
	ParentProject string `json:"parentProject,omitempty"`
}

// BoardLister lists a project's board for the status view.
type BoardLister interface {
	// ListBoard returns the open tickets, plus the tickets done since
	// doneSince, and never canceled ones.
	ListBoard(ctx context.Context, doneSince time.Time) ([]BoardIssue, error)
}
