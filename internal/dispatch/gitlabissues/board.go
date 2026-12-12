package gitlabissues

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/logging"
	"github.com/aethons-tools/cove/internal/tracker"
)

// boardRoles is the order an open issue's status labels are matched in, and
// each role's board role.
var boardRoles = []struct {
	role  scheduler.Role
	board tracker.BoardRole
}{
	{scheduler.RoleReady, tracker.RoleReady},
	{scheduler.RoleInProgress, tracker.RoleInProgress},
	{scheduler.RoleInReview, tracker.RoleInReview},
	{scheduler.RoleNeedsInput, tracker.RoleNeedsInput},
	{scheduler.RoleBlocked, tracker.RoleBlocked},
}

// boardIssue is the projection of a listed issue the board reads.
type boardIssue struct {
	glIssue
	UpdatedAt time.Time `json:"updated_at"`
	ClosedAt  time.Time `json:"closed_at"`
}

// boardState is an issue's role and state name: a closed issue is done
// ("closed"); an open one takes its first configured status label, or is
// unmapped ("opened").
func (c *Client) boardState(n glIssue) (tracker.BoardRole, string) {
	if n.State == "closed" {
		return tracker.RoleDone, "closed"
	}
	for _, r := range boardRoles {
		if label := c.labels[r.role]; label != "" && slices.Contains(n.Labels, label) {
			return r.board, label
		}
	}
	return tracker.RoleUnmapped, n.State
}

// ListBoard returns the project's open issues, every one however old, plus
// the issues closed at or after doneSince, for the status view. Every closed
// issue is done: GitLab records no reason for a close. Blockers are the
// description's same-project markers (parseBlockers), each taken from the
// listings when listed there, else read from the issue itself: a closed one
// is satisfied, and one the token can't read (404) has the state "unknown".
func (c *Client) ListBoard(ctx context.Context, doneSince time.Time) ([]tracker.BoardIssue, error) {
	open, err := c.listIssues(ctx, url.Values{"state": {"opened"}})
	if err != nil {
		return nil, err
	}
	closed, err := c.listIssues(ctx, url.Values{"state": {"closed"}, "updated_after": {doneSince.UTC().Format(time.RFC3339Nano)}})
	if err != nil {
		return nil, err
	}
	items := slices.Clone(open)
	for _, n := range closed {
		if !n.ClosedAt.Before(doneSince) {
			items = append(items, n)
		}
	}
	blockersOf := make(map[int][]int, len(items))
	union := map[int]struct{}{}
	for _, n := range items {
		for _, b := range c.parseBlockers(ctx, n.Description, n.IID) {
			blockersOf[n.IID] = append(blockersOf[n.IID], b)
			union[b] = struct{}{}
		}
	}
	listed := make(map[int]glIssue, len(open)+len(closed))
	for _, n := range slices.Concat(open, closed) {
		listed[n.IID] = n.glIssue
	}
	blockers, err := c.boardBlockers(ctx, union, listed)
	if err != nil {
		return nil, err
	}
	out := make([]tracker.BoardIssue, 0, len(items))
	for _, n := range items {
		role, state := c.boardState(n.glIssue)
		bi := tracker.BoardIssue{
			Identifier: c.key(n.IID), Title: n.Title, URL: n.WebURL, State: state, Role: role,
			Team: c.project, Labels: append([]string{}, n.Labels...), Updated: n.UpdatedAt,
		}
		if role == tracker.RoleDone {
			bi.DoneAt = n.ClosedAt
		}
		for _, b := range blockersOf[n.IID] {
			bi.Blockers = append(bi.Blockers, blockers[b])
		}
		out = append(out, bi)
	}
	return out, nil
}

// listIssues lists the project's issues matching q, every page up to
// maxPages (logging when that cap leaves pages unread).
func (c *Client) listIssues(ctx context.Context, q url.Values) ([]boardIssue, error) {
	q.Set("per_page", "100")
	var items []boardIssue
	more, err := c.getPages(ctx, c.projectURL("/issues?"+q.Encode()), func(raw []byte) error {
		var page []boardIssue
		if err := json.Unmarshal(raw, &page); err != nil {
			return err
		}
		items = append(items, page...)
		return nil
	})
	if more {
		logging.From(ctx).Warn("gitlab board: more issues than the page cap reads; the rest are left off the board",
			slog.String("project", c.project), slog.String("state", q.Get("state")), slog.Int("pages", maxPages))
	}
	return items, err
}

// boardBlockers resolves each blocker iid: from listed, the issues
// ListBoard has already listed, else by reading it as closedBlockers does.
// One the token can't read (404) is a blocker in the state "unknown", not
// satisfied.
func (c *Client) boardBlockers(ctx context.Context, iids map[int]struct{}, listed map[int]glIssue) (map[int]tracker.BoardBlocker, error) {
	out := make(map[int]tracker.BoardBlocker, len(iids))
	for n := range iids {
		b := tracker.BoardBlocker{Identifier: c.key(n), State: "unknown"}
		is, ok := listed[n]
		if !ok {
			code, raw, err := c.do(ctx, http.MethodGet, c.projectURL("/issues/"+strconv.Itoa(n)), nil)
			if err != nil {
				return nil, err
			}
			if code == http.StatusNotFound {
				out[n] = b
				continue
			}
			if code != http.StatusOK {
				return nil, fmt.Errorf("gitlabissues: get issue #%d: http %d: %s", n, code, c.bodyText(raw))
			}
			if err := json.Unmarshal(raw, &is); err != nil {
				return nil, err
			}
		}
		_, b.State = c.boardState(is)
		b.Title, b.URL, b.Team, b.Satisfied = is.Title, is.WebURL, c.project, is.State == "closed"
		out[n] = b
	}
	return out, nil
}

// The status view reads the board.
var _ tracker.BoardLister = (*Client)(nil)
