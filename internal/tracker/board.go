package tracker

import (
	"context"
	"time"
)

// BoardRole is a ticket's place in a tracker's state map, as the status view
// reads it (metafore/books/architecture/usage/jam/status-view.md). Unlike
// scheduler.Role it also names the states the map has no role for.
type BoardRole string

// The board roles. RoleCanceled is read from the tracker itself (Linear's
// canceled state type, GitHub's not_planned); RoleUnmapped is an open ticket
// in none of the mapped states, such as Linear's backlog.
const (
	RoleReady      BoardRole = "ready"
	RoleInProgress BoardRole = "in-progress"
	RoleInReview   BoardRole = "in-review"
	RoleNeedsInput BoardRole = "needs-input"
	RoleBlocked    BoardRole = "blocked"
	RoleDone       BoardRole = "done"
	RoleCanceled   BoardRole = "canceled"
	RoleUnmapped   BoardRole = "unmapped"
)

// BoardBlocker is one ticket a board issue waits on.
type BoardBlocker struct {
	Identifier string `json:"identifier"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	// State is the tracker's state name; "unknown" when the token can't
	// read the blocker (another team, or a deleted issue).
	State string `json:"state"`
	// Team is the blocker's tracker team key or repository; "" when unreadable.
	Team string `json:"team"`
	// Satisfied is true when the Requisitioner counts the blocker as cleared:
	// a completed Linear issue (a canceled one still blocks), or a closed
	// GitHub or GitLab issue.
	Satisfied bool `json:"satisfied"`
}

// BoardIssue is one ticket on a project's board.
type BoardIssue struct {
	Identifier string         `json:"identifier"`
	Title      string         `json:"title"`
	URL        string         `json:"url"`
	State      string         `json:"state"` // the tracker's state name
	Role       BoardRole      `json:"role"`
	Team       string         `json:"team"` // the tracker team key or repository
	Labels     []string       `json:"labels"`
	Updated    time.Time      `json:"updated"`
	DoneAt     time.Time      `json:"doneAt"` // zero unless Role is RoleDone
	Blockers   []BoardBlocker `json:"blockers"`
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
