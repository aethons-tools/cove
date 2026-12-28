package tracker

import (
	"context"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// Adapter is a connection's tracker adapter: the one piece of Jam that reads
// a tracker into unit events and pushes Jam's transitions back
// (the architecture book's tracker-adapters.md). The Linear,
// GitHub Issues and GitLab Issues clients implement it; the comment relay's
// calls stay on the same client.
type Adapter interface {
	// Changes lists the issues in scope updated at or after the cursor, and the cursor to pass next.
	Changes(ctx context.Context, since Cursor) ([]Issue, Cursor, error)
	// Snapshot lists every open issue in scope, and those done since doneSince.
	Snapshot(ctx context.Context, doneSince time.Time) ([]Issue, error)
	// Issues reads the issues with these keys, in scope or not; archived ones only when archived is true.
	// An issue in the Linear trash is returned with Trashed set.
	Issues(ctx context.Context, keys []string, archived bool) ([]Issue, error)
	// Comments lists an issue's comments, for a ticket session's brief.
	Comments(ctx context.Context, key string) ([]scheduler.Comment, error)
	// Push makes one change to an issue: a transition or a comment.
	Push(ctx context.Context, op Op) error
}

// Issue is an issue normalized for an issue.observed event: its key, the
// tracker's id, and the event's fields, with Status mapped from the block's
// states, and Blockers and Parent as keys.
type Issue struct {
	Key string // the ticket key: "AET-42", "owner/repo#12", "group/project#12"
	// ID is the tracker's own id, unique within the connection across every
	// team, repository or project it reaches: Linear's issue id, GitHub's
	// issue node id, or GitLab's global issue id, never a per-repository
	// number. Empty when the tracker doesn't say it (a deleted GitHub issue).
	ID string
	// PreviousKeys are keys the issue had before (Linear's previousIdentifiers),
	// so a unit backfilled under an old key is still found.
	PreviousKeys []string
	Team         string // the tracker scope that holds it: the Linear team key, or the repository
	Title        string
	Body         string
	URL          string
	State        string           // the tracker's state name
	Status       status.BoardRole // State mapped as the status view's board roles map it
	Priority     int              // Linear's 1 (urgent) to 4 (low), 0 for none; always 0 on GitHub and GitLab
	Labels       []string
	Blockers     []string // the blockers' keys
	// Parent is the parent issue's key: Linear's parent, GitHub's sub-issue
	// parent; "" for none, and always on GitLab.
	Parent string
	// Held is true when the issue has more relations than the adapter reads
	// (50 on Linear), so its blockers aren't all known.
	Held    bool
	Trashed bool // the issue is in the Linear trash
	Created time.Time
	Updated time.Time
	DoneAt  time.Time // zero unless the issue is done
}

// Cursor is where an adapter's next Changes read starts: the latest updated
// time it has read. The zero Cursor reads from the start. An adapter that
// reads several scopes (a connection that two projects' blocks name with
// different teams) keeps each scope's in Scopes, and Updated is the
// earliest of them.
type Cursor struct {
	Updated time.Time            `json:"updated,omitzero"`
	Scopes  map[string]time.Time `json:"scopes,omitempty"`
}

// Op is one change an adapter pushes to an issue: a move to Status, or a
// Comment. Exactly one of them is set.
type Op struct {
	Key     string           `json:"key"`             // the issue's key when the change was queued
	Issue   string           `json:"issue,omitempty"` // the tracker's own id, when known
	Status  status.BoardRole `json:"status,omitempty"`
	Comment string           `json:"comment,omitempty"`
}

// IsMove reports whether op is a transition rather than a comment.
func (op Op) IsMove() bool { return op.Status != "" }

// IssueCommentReader is an Adapter that reads one issue's comments as the
// comment feed gives them, each with its id and its author's: the cutover's
// copy of the comments the relay hasn't delivered (work-cutover.md). The
// key must be in the adapter's scope.
type IssueCommentReader interface {
	IssueComments(ctx context.Context, key string) ([]FeedComment, error)
}
