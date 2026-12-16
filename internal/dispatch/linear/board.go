package linear

import (
	"context"
	"log/slog"
	"time"

	"github.com/aethons-tools/cove/internal/logging"
	"github.com/aethons-tools/cove/internal/tracker"
)

// boardPageSize is how many issues ListBoard and ListReady ask for per page. With
// nestedFirst relations and labels on each, a page stays well under
// Linear's query complexity cap.
const boardPageSize = 25

// maxBoardPages caps the pages one paged read takes: ListBoard's and
// ListReady's (readyNodes; 1,000 issues each), and the tracker adapter's
// Changes and Snapshot (adapterPages; 2,000), so a cursor Linear doesn't
// advance can't loop one forever. Changes reads on past it only while its
// own cursor would otherwise stick.
const maxBoardPages = 40

// nestedFirst is how many relations and labels a query reads per issue,
// asked for explicitly rather than left to Linear's default.
const nestedFirst = 50

// moreRelations stands in for the blockers of an issue with more relations
// than nestedFirst: unread, so the issue stays blocked.
const moreRelations = "more relations than read"

// blockerChunk is how many blocker ids one by-id lookup asks for.
const blockerChunk = 50

// boardNode is the GraphQL projection of an issue on the board.
type boardNode struct {
	ID         string `json:"id"`
	Identifier string `json:"identifier"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	State      struct {
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"state"`
	Labels struct {
		Nodes []struct {
			Name string `json:"name"`
		} `json:"nodes"`
	} `json:"labels"`
	Team struct {
		Key string `json:"key"`
	} `json:"team"`
	UpdatedAt        time.Time  `json:"updatedAt"`
	CompletedAt      *time.Time `json:"completedAt"`
	InverseRelations struct {
		Nodes []struct {
			Type  string `json:"type"`
			Issue struct {
				ID string `json:"id"`
			} `json:"issue"`
			RelatedIssue struct {
				ID string `json:"id"`
			} `json:"relatedIssue"`
		} `json:"nodes"`
		PageInfo struct {
			HasNextPage bool `json:"hasNextPage"`
		} `json:"pageInfo"`
	} `json:"inverseRelations"`
}

// ListBoard returns the team's open issues, plus those completed since
// doneSince, for the status view. Canceled issues are dropped. Each issue's
// "blocks" blockers are resolved by id in a separate lookup, as ListReady's
// doneBlockers does, so the view agrees with dispatch: a blocker is satisfied
// only in a completed state, and one the lookup leaves out (the token can't
// read it) has the state "unknown" and still blocks. An issue with more
// relations than nestedFirst gets a moreRelations blocker, "unknown" too. At
// most maxBoardPages pages are read, logging when that cap leaves issues out.
func (c *Client) ListBoard(ctx context.Context, doneSince time.Time) ([]tracker.BoardIssue, error) {
	const q = `query($key:String!,$since:DateTimeOrDuration!,$first:Int!,$nested:Int!,$after:String){issues(first:$first,after:$after,filter:{team:{key:{eq:$key}},or:[{completedAt:{null:true},canceledAt:{null:true}},{completedAt:{gte:$since}}]}){nodes{id identifier title url state{name type} labels(first:$nested){nodes{name}} team{key} updatedAt completedAt inverseRelations(first:$nested){nodes{type issue{id} relatedIssue{id}} pageInfo{hasNextPage}}} pageInfo{hasNextPage endCursor}}}`
	vars := map[string]any{"key": c.team, "since": doneSince.UTC().Format(time.RFC3339Nano), "first": boardPageSize, "nested": nestedFirst}
	var nodes []boardNode
	for pages := 0; ; pages++ {
		if pages == maxBoardPages {
			logging.From(ctx).Warn("linear board: more issues than the page cap reads; the rest are left off the board",
				slog.String("team", c.team), slog.Int("pages", maxBoardPages))
			break
		}
		var out struct {
			Issues struct {
				Nodes    []boardNode `json:"nodes"`
				PageInfo struct {
					HasNextPage bool   `json:"hasNextPage"`
					EndCursor   string `json:"endCursor"`
				} `json:"pageInfo"`
			} `json:"issues"`
		}
		if err := c.do(ctx, q, vars, &out); err != nil {
			return nil, err
		}
		nodes = append(nodes, out.Issues.Nodes...)
		next := out.Issues.PageInfo.EndCursor
		if !out.Issues.PageInfo.HasNextPage || next == "" || next == vars["after"] {
			break
		}
		vars["after"] = next
	}

	// Each issue's blocker ids, in relation order, and their union in
	// first-seen order for the by-id lookup.
	blockersOf := make(map[string][]string, len(nodes))
	var ids []string
	seen := map[string]bool{}
	for _, n := range nodes {
		for _, rel := range n.InverseRelations.Nodes {
			if rel.Type != "blocks" {
				continue
			}
			blocker := rel.Issue.ID
			if blocker == "" || blocker == n.ID {
				blocker = rel.RelatedIssue.ID // the endpoint that isn't this issue
			}
			if blocker == "" || blocker == n.ID {
				continue
			}
			blockersOf[n.ID] = append(blockersOf[n.ID], blocker)
			if !seen[blocker] {
				seen[blocker] = true
				ids = append(ids, blocker)
			}
		}
	}
	resolved, err := c.boardBlockers(ctx, ids)
	if err != nil {
		return nil, err
	}

	issues := make([]tracker.BoardIssue, 0, len(nodes))
	for _, n := range nodes {
		role, ok := c.boardRole(n.State.Name, n.State.Type)
		if !ok {
			continue
		}
		labels := make([]string, len(n.Labels.Nodes))
		for i, l := range n.Labels.Nodes {
			labels[i] = l.Name
		}
		issue := tracker.BoardIssue{
			Identifier: n.Identifier, Title: n.Title, URL: n.URL,
			State: n.State.Name, Role: role, Team: n.Team.Key,
			Labels: labels, Updated: n.UpdatedAt,
		}
		if role == tracker.RoleDone && n.CompletedAt != nil {
			issue.DoneAt = *n.CompletedAt
		}
		for _, id := range blockersOf[n.ID] {
			b, ok := resolved[id]
			if !ok {
				// Unreadable: the relation carries only the id, so it stands
				// in for the identifier.
				b = tracker.BoardBlocker{Identifier: id, State: "unknown"}
			}
			issue.Blockers = append(issue.Blockers, b)
		}
		if n.InverseRelations.PageInfo.HasNextPage {
			issue.Blockers = append(issue.Blockers, tracker.BoardBlocker{Identifier: moreRelations, State: "unknown"})
		}
		issues = append(issues, issue)
	}
	return issues, nil
}

// boardRole maps a Linear state to a board role: a completed state type is
// done and a canceled one is dropped (ok false); otherwise the configured
// state names decide, and an unconfigured state is RoleUnmapped.
func (c *Client) boardRole(name, typ string) (tracker.BoardRole, bool) {
	switch typ {
	case "completed":
		return tracker.RoleDone, true
	case "canceled":
		return tracker.RoleCanceled, false
	}
	switch name {
	case c.states.Ready:
		return tracker.RoleReady, true
	case c.states.InProgress:
		return tracker.RoleInProgress, true
	case c.states.InReview:
		return tracker.RoleInReview, true
	case c.states.NeedsInput:
		return tracker.RoleNeedsInput, true
	case c.states.Blocked:
		return tracker.RoleBlocked, true
	case c.states.Done:
		return tracker.RoleDone, true
	}
	return tracker.RoleUnmapped, true
}

// boardBlockers looks the given issue ids up in chunks, archived ones
// included, and returns the ones the token can read, by id.
func (c *Client) boardBlockers(ctx context.Context, ids []string) (map[string]tracker.BoardBlocker, error) {
	const q = `query($ids:[ID!],$first:Int!){issues(first:$first,includeArchived:true,filter:{id:{in:$ids}}){nodes{id identifier title url team{key} state{name type}}}}`
	got := make(map[string]tracker.BoardBlocker, len(ids))
	for start := 0; start < len(ids); start += blockerChunk {
		chunk := ids[start:min(start+blockerChunk, len(ids))]
		var out struct {
			Issues struct {
				Nodes []struct {
					ID         string `json:"id"`
					Identifier string `json:"identifier"`
					Title      string `json:"title"`
					URL        string `json:"url"`
					Team       struct {
						Key string `json:"key"`
					} `json:"team"`
					State struct {
						Name string `json:"name"`
						Type string `json:"type"`
					} `json:"state"`
				} `json:"nodes"`
			} `json:"issues"`
		}
		if err := c.do(ctx, q, map[string]any{"ids": chunk, "first": blockerChunk}, &out); err != nil {
			return nil, err
		}
		for _, n := range out.Issues.Nodes {
			got[n.ID] = tracker.BoardBlocker{
				Identifier: n.Identifier, Title: n.Title, URL: n.URL,
				State: n.State.Name, Team: n.Team.Key,
				Satisfied: n.State.Type == "completed",
			}
		}
	}
	return got, nil
}

var _ tracker.BoardLister = (*Client)(nil)
