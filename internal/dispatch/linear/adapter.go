package linear

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/logging"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/aethons-tools/cove/internal/tracker"
)

// adapterPageSize is how many issues Changes and Snapshot ask for per page
// (tracker-adapters.md#import).
const adapterPageSize = 50

// adapterFields is the GraphQL projection of an adapterNode.
const adapterFields = `id identifier previousIdentifiers title description url priority createdAt updatedAt completedAt archivedAt trashed state{name type} team{key} labels(first:$nested){nodes{name}} inverseRelations(first:$nested){nodes{type issue{id identifier} relatedIssue{id identifier}} pageInfo{hasNextPage}} parent{id identifier}`

// adapterNode is an issue as the tracker adapter reads it.
type adapterNode struct {
	ID                  string     `json:"id"`
	Identifier          string     `json:"identifier"`
	PreviousIdentifiers []string   `json:"previousIdentifiers"`
	Title               string     `json:"title"`
	Description         string     `json:"description"`
	URL                 string     `json:"url"`
	Priority            float64    `json:"priority"` // a Float in Linear's schema
	CreatedAt           time.Time  `json:"createdAt"`
	UpdatedAt           time.Time  `json:"updatedAt"`
	CompletedAt         *time.Time `json:"completedAt"`
	ArchivedAt          *time.Time `json:"archivedAt"`
	Trashed             *bool      `json:"trashed"` // null unless the issue is in the trash
	State               struct {
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"state"`
	Team struct {
		Key string `json:"key"`
	} `json:"team"`
	Labels struct {
		Nodes []struct {
			Name string `json:"name"`
		} `json:"nodes"`
	} `json:"labels"`
	InverseRelations struct {
		Nodes []struct {
			Type         string      `json:"type"`
			Issue        relationEnd `json:"issue"`
			RelatedIssue relationEnd `json:"relatedIssue"`
		} `json:"nodes"`
		PageInfo struct {
			HasNextPage bool `json:"hasNextPage"`
		} `json:"pageInfo"`
	} `json:"inverseRelations"`
	Parent *relationEnd `json:"parent"` // null for none
	// relationsUnread is set when Linear answered an error on the issue's
	// relations (markRelationsUnread): its blockers weren't all read.
	relationsUnread bool
}

// markRelationsUnread takes a partial answer err of a query whose nodes
// were read: when every error it carries is on the relations or the parent
// of an issue in nodes (a blocker or a parent the token can't read, say),
// it marks the issues whose relations erred, gives the ones whose parent
// erred none (a parent the token can't see is out of scope), and reports
// true, and the caller goes on with them. In a page, a path is
// issues.nodes.<i>.inverseRelations… or issues.nodes.<i>.parent…; for one
// issue (list false), it is issue.inverseRelations… or issue.parent….
func markRelationsUnread(ctx context.Context, err error, nodes []adapterNode, list bool) bool {
	apiErr, ok := errors.AsType[*apiError](err)
	if !ok || len(apiErr.RelationPaths) == 0 {
		return false
	}
	var marks, parents []int
	for _, p := range apiErr.RelationPaths {
		i, at := 0, 1
		if list {
			f, ok := pathAt(p, 2).(float64)
			if pathAt(p, 0) != "issues" || pathAt(p, 1) != "nodes" || !ok {
				return false
			}
			i, at = int(f), 3
		} else if pathAt(p, 0) != "issue" {
			return false
		}
		if i < 0 || i >= len(nodes) || nodes[i].ID == "" {
			return false
		}
		switch pathAt(p, at) {
		case "inverseRelations":
			marks = append(marks, i)
		case "parent":
			parents = append(parents, i)
		default:
			return false
		}
	}
	for _, i := range parents {
		nodes[i].Parent = nil
		logging.From(ctx).Warn("linear: reading no parent for an issue whose parent Linear answered with an error",
			slog.String("issue", nodes[i].Identifier), slog.String("error", apiErr.Message))
	}
	for _, i := range marks {
		nodes[i].relationsUnread = true
		logging.From(ctx).Warn("linear: holding an issue whose relations Linear answered with an error",
			slog.String("issue", nodes[i].Identifier), slog.String("error", apiErr.Message))
	}
	return true
}

// pathAt is p[i], or nil past its end.
func pathAt(p []any, i int) any {
	if i < len(p) {
		return p[i]
	}
	return nil
}

// relationEnd is one end of an issue relation.
type relationEnd struct {
	ID         string `json:"id"`
	Identifier string `json:"identifier"`
}

// SetGate routes the tracker.Adapter's calls through the connection's
// rate-limit gate, shared by every caller on the connection
// (tracker-adapters.md#rate-limits). Without one they run at once.
func (c *Client) SetGate(g *tracker.Gate) { c.gate = g }

// call is do through the rate-limit gate, as a caller of priority p, with
// a rate limit returned as a *tracker.RateLimitError, which closes the gate.
func (c *Client) call(ctx context.Context, p tracker.Priority, query string, vars map[string]any, out any) error {
	if c.gate == nil {
		return c.post(ctx, query, vars, out, true)
	}
	return c.gate.Do(ctx, p, func(ctx context.Context) error { return c.post(ctx, query, vars, out, true) })
}

// Changes lists the team's issues updated at or after since.UpdatedAt,
// oldest update first, adapterPageSize a page, and the cursor to pass next:
// the latest update read, or since when there is none. It reads at most
// maxBoardPages pages; the cursor then stops at the last issue read, so the
// next call goes on from there. If every issue read by the cap shares
// since's update, that cursor wouldn't move, and each poll would read the
// same issues again; so it reads on past the cap, by endCursor, until an
// issue updated later turns up or the pages run out, logging the timestamp.
// A quiet poll costs one call.
func (c *Client) Changes(ctx context.Context, since tracker.Cursor) ([]tracker.Issue, tracker.Cursor, error) {
	const q = `query($key:String!,$since:DateTimeOrDuration!,$first:Int!,$nested:Int!,$after:String){issues(first:$first,after:$after,filter:{team:{key:{eq:$key}},updatedAt:{gte:$since}},sort:[{updatedAt:{order:Ascending}}]){nodes{` + adapterFields + `} pageInfo{hasNextPage endCursor}}}`
	logged := false
	stuck := func(nodes []adapterNode) bool {
		for _, n := range nodes {
			if n.UpdatedAt.After(since.Updated) {
				return false
			}
		}
		if !logged {
			logged = true
			logging.From(ctx).Warn("linear changes: every issue the page cap reads shares the cursor's update; reading on past the cap",
				slog.String("team", c.team), slog.String("updated", stamp(since.Updated)))
		}
		return true
	}
	nodes, err := c.adapterPages(ctx, q, map[string]any{"since": stamp(since.Updated)}, stuck, "linear changes: more updated issues than the page cap reads; the next read goes on from the last")
	if err != nil {
		return nil, since, err
	}
	next := since
	issues := make([]tracker.Issue, 0, len(nodes))
	for _, n := range nodes {
		if n.UpdatedAt.After(next.Updated) {
			next.Updated = n.UpdatedAt
		}
		issues = append(issues, c.adapterIssue(n))
	}
	return issues, next, nil
}

// Snapshot lists the team's open issues, plus those completed or canceled
// since doneSince, adapterPageSize a page and at most maxBoardPages pages.
// An issue past the cap is left out, so the resync reads it with Issues.
func (c *Client) Snapshot(ctx context.Context, doneSince time.Time) ([]tracker.Issue, error) {
	const q = `query($key:String!,$since:DateTimeOrDuration!,$first:Int!,$nested:Int!,$after:String){issues(first:$first,after:$after,filter:{team:{key:{eq:$key}},or:[{completedAt:{null:true},canceledAt:{null:true}},{completedAt:{gte:$since}},{canceledAt:{gte:$since}}]}){nodes{` + adapterFields + `} pageInfo{hasNextPage endCursor}}}`
	nodes, err := c.adapterPages(ctx, q, map[string]any{"since": stamp(doneSince)}, nil, "linear snapshot: more issues than the page cap reads; the rest are read one by one")
	if err != nil {
		return nil, err
	}
	issues := make([]tracker.Issue, 0, len(nodes))
	for _, n := range nodes {
		issues = append(issues, c.adapterIssue(n))
	}
	return issues, nil
}

// adapterPages reads every page of an issues query over the team, through
// the gate, stopping at maxBoardPages with capped logged; unless past, when
// set, says of the issues read by then to read on, a page at a time, until
// it says no more or the pages run out.
func (c *Client) adapterPages(ctx context.Context, q string, vars map[string]any, past func([]adapterNode) bool, capped string) ([]adapterNode, error) {
	vars["key"], vars["first"], vars["nested"] = c.team, adapterPageSize, nestedFirst
	var nodes []adapterNode
	for pages := 0; ; pages++ {
		if pages >= maxBoardPages && (past == nil || !past(nodes)) {
			if pages == maxBoardPages {
				logging.From(ctx).Warn(capped, slog.String("team", c.team), slog.Int("pages", maxBoardPages))
			}
			break
		}
		var out struct {
			Issues struct {
				Nodes    []adapterNode `json:"nodes"`
				PageInfo struct {
					HasNextPage bool   `json:"hasNextPage"`
					EndCursor   string `json:"endCursor"`
				} `json:"pageInfo"`
			} `json:"issues"`
		}
		if err := c.call(ctx, tracker.PriorityImport, q, vars, &out); err != nil && !markRelationsUnread(ctx, err, out.Issues.Nodes, true) {
			return nil, err
		}
		nodes = append(nodes, out.Issues.Nodes...)
		next := out.Issues.PageInfo.EndCursor
		if !out.Issues.PageInfo.HasNextPage || next == "" || next == vars["after"] {
			break
		}
		vars["after"] = next
	}
	return nodes, nil
}

// Issues reads each issue by its key or its Linear id, in the team or not,
// one call a key. A key the issue had before (moved to another team) reads
// it under its new key. A key the token can't read, or no issue has, is
// left out. An archived issue is returned only when archived is true; an
// issue in the trash is always returned, with Trashed set, so the resync
// sees it as deleted. Two keys of one issue return it once.
func (c *Client) Issues(ctx context.Context, keys []string, archived bool) ([]tracker.Issue, error) {
	const q = `query($id:String!,$nested:Int!){issue(id:$id){` + adapterFields + `}}`
	var issues []tracker.Issue
	seen := map[string]bool{}
	for _, key := range keys {
		var out struct {
			Issue *adapterNode `json:"issue"`
		}
		err := c.call(ctx, tracker.PriorityImport, q, map[string]any{"id": key, "nested": nestedFirst}, &out)
		if err != nil {
			// With no issue read, the key is left out as before, whether or
			// not the error is on a relation: Linear's non-null relations
			// can null the whole issue for one unreadable blocker.
			if out.Issue == nil {
				if apiErr, ok := errors.AsType[*apiError](err); ok && strings.Contains(apiErr.Message, "not found") {
					continue
				}
				return nil, err
			}
			one := []adapterNode{*out.Issue}
			if !markRelationsUnread(ctx, err, one, false) {
				return nil, err
			}
			out.Issue = &one[0]
		}
		n := out.Issue
		if n == nil || seen[n.ID] {
			continue
		}
		trashed := n.Trashed != nil && *n.Trashed
		if n.ArchivedAt != nil && !archived && !trashed {
			continue
		}
		seen[n.ID] = true
		issues = append(issues, c.adapterIssue(*n))
	}
	return issues, nil
}

// Push makes op's one change, through the gate as a push: a move to the
// state the block's states map op.Status to, or a comment. It names the
// issue by its Linear id when op has it, else by its key.
func (c *Client) Push(ctx context.Context, op tracker.Op) error {
	issue := op.Issue
	if issue == "" {
		issue = op.Key
	}
	switch {
	case issue == "":
		return fmt.Errorf("linear: push names no issue")
	case op.IsMove() == (op.Comment != ""):
		return fmt.Errorf("linear: push to %s must be a move or a comment, not both or neither", op.Key)
	case op.Comment != "":
		const m = `mutation($issueId:String!,$body:String!){commentCreate(input:{issueId:$issueId,body:$body}){success}}`
		var out struct{ CommentCreate struct{ Success bool } }
		if err := c.call(ctx, tracker.PriorityPush, m, map[string]any{"issueId": issue, "body": op.Comment}, &out); err != nil {
			return err
		}
		if !out.CommentCreate.Success {
			return fmt.Errorf("linear: commentCreate reported failure for %s", op.Key)
		}
		return nil
	}
	role, ok := pushRoles[op.Status]
	if !ok {
		return fmt.Errorf("linear: no state to move %s to for %q", op.Key, op.Status)
	}
	const m = `mutation($id:String!,$stateId:String!){issueUpdate(id:$id,input:{stateId:$stateId}){success}}`
	var out struct{ IssueUpdate struct{ Success bool } }
	if err := c.call(ctx, tracker.PriorityPush, m, map[string]any{"id": issue, "stateId": c.stateID[role]}, &out); err != nil {
		return err
	}
	if !out.IssueUpdate.Success {
		return fmt.Errorf("linear: issueUpdate reported failure for %s", op.Key)
	}
	return nil
}

// pushRoles maps the statuses Push moves an issue to onto the block's state
// roles. Canceled and unmapped have no configured state, so no move.
var pushRoles = map[status.BoardRole]scheduler.Role{
	status.RoleReady:      scheduler.RoleReady,
	status.RoleInProgress: scheduler.RoleInProgress,
	status.RoleInReview:   scheduler.RoleInReview,
	status.RoleNeedsInput: scheduler.RoleNeedsInput,
	status.RoleBlocked:    scheduler.RoleBlocked,
	status.RoleDone:       scheduler.RoleDone,
}

// adapterIssue normalizes n for issue.observed: its status mapped through
// the block's states as the board maps it (a canceled state is
// RoleCanceled), its "blocks" blockers and its parent as keys, and Held when
// it has more relations than nestedFirst or Linear answered an error on them.
func (c *Client) adapterIssue(n adapterNode) tracker.Issue {
	role, _ := c.boardRole(n.State.Name, n.State.Type)
	labels := make([]string, len(n.Labels.Nodes))
	for i, l := range n.Labels.Nodes {
		labels[i] = l.Name
	}
	is := tracker.Issue{
		Key: n.Identifier, ID: n.ID, PreviousKeys: n.PreviousIdentifiers,
		Team: n.Team.Key, Title: n.Title, Body: n.Description, URL: n.URL,
		State: n.State.Name, Status: role, Priority: int(n.Priority), Labels: labels,
		Held:    n.InverseRelations.PageInfo.HasNextPage || n.relationsUnread,
		Trashed: n.Trashed != nil && *n.Trashed,
		Created: n.CreatedAt, Updated: n.UpdatedAt,
	}
	if role == status.RoleDone && n.CompletedAt != nil {
		is.DoneAt = *n.CompletedAt
	}
	if n.Parent != nil && n.Parent.ID != n.ID {
		is.Parent = cmp.Or(n.Parent.Identifier, n.Parent.ID)
	}
	for _, rel := range n.InverseRelations.Nodes {
		if rel.Type != "blocks" {
			continue
		}
		blocker := rel.Issue
		if blocker.ID == "" || blocker.ID == n.ID {
			blocker = rel.RelatedIssue // the endpoint that isn't this issue
		}
		if blocker.ID == "" || blocker.ID == n.ID {
			continue
		}
		// A blocker whose key isn't readable stands in by its id, as on the board.
		is.Blockers = append(is.Blockers, cmp.Or(blocker.Identifier, blocker.ID))
	}
	return is
}

// stamp is t as Linear's DateTime takes it.
func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

var _ tracker.Adapter = (*Client)(nil)
