package githubissues

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/logging"
	"github.com/aethons-tools/cove/internal/ticketkey"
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
	ghIssue
	StateReason string    `json:"state_reason"` // "completed" | "not_planned" | "reopened" | ""
	UpdatedAt   time.Time `json:"updated_at"`
	ClosedAt    time.Time `json:"closed_at"`
}

// labelNames is n's label names, never nil.
func labelNames(n ghIssue) []string {
	names := make([]string, 0, len(n.Labels))
	for _, l := range n.Labels {
		names = append(names, l.Name)
	}
	return names
}

// boardState is an issue's role and state name: a closed issue is done
// ("closed"); an open one takes its first configured status label, or is
// unmapped ("open").
func (c *Client) boardState(n ghIssue) (tracker.BoardRole, string) {
	if n.State == "closed" {
		return tracker.RoleDone, "closed"
	}
	names := labelNames(n)
	for _, r := range boardRoles {
		if label := c.labels[r.role]; label != "" && slices.Contains(names, label) {
			return r.board, label
		}
	}
	return tracker.RoleUnmapped, n.State
}

// ListBoard returns the repo's open issues, every one however old, plus the
// issues closed at or after doneSince, for the status view. A closed issue
// is done unless it was closed as not planned (canceled: dropped); pull
// requests are dropped. Blockers are the body's same-repo markers
// (parseBlockers), each taken from the listings when listed there, else read
// from the issue itself: a closed one is satisfied, and one the token can't
// read (404) or that was deleted (410) has the state "unknown".
func (c *Client) ListBoard(ctx context.Context, doneSince time.Time) ([]tracker.BoardIssue, error) {
	open, err := c.listIssues(ctx, url.Values{"state": {"open"}})
	if err != nil {
		return nil, err
	}
	since := doneSince.Truncate(time.Second).UTC().Format(time.RFC3339)
	closed, err := c.listIssues(ctx, url.Values{"state": {"closed"}, "sort": {"updated"}, "since": {since}})
	if err != nil {
		return nil, err
	}
	var items []boardIssue
	items = append(items, open...)
	for _, n := range closed {
		if n.StateReason != "not_planned" && !n.ClosedAt.Before(doneSince) {
			items = append(items, n)
		}
	}
	blockersOf := make(map[int][]int, len(items))
	union := map[int]struct{}{}
	for _, n := range items {
		for _, b := range c.parseBlockers(ctx, n.Body, n.Number) {
			blockersOf[n.Number] = append(blockersOf[n.Number], b)
			union[b] = struct{}{}
		}
	}
	listed := make(map[int]ghIssue, len(open)+len(closed))
	for _, n := range slices.Concat(open, closed) {
		listed[n.Number] = n.ghIssue
	}
	blockers, err := c.boardBlockers(ctx, union, listed)
	if err != nil {
		return nil, err
	}
	out := make([]tracker.BoardIssue, 0, len(items))
	for _, n := range items {
		role, state := c.boardState(n.ghIssue)
		bi := tracker.BoardIssue{
			Identifier: c.key(n.Number), Title: n.Title, URL: n.HTMLURL, State: state, Role: role,
			Team: c.repo, Labels: labelNames(n.ghIssue), Updated: n.UpdatedAt,
		}
		if role == tracker.RoleDone {
			bi.DoneAt = n.ClosedAt
		}
		for _, b := range blockersOf[n.Number] {
			bi.Blockers = append(bi.Blockers, blockers[b])
		}
		out = append(out, bi)
	}
	return out, nil
}

// listIssues lists the repo's issues matching q, 100 a page, following
// Link rel="next" (on the API host only) for at most maxFeedPages pages
// (logging when that cap leaves pages unread), and drops pull requests.
func (c *Client) listIssues(ctx context.Context, q url.Values) ([]boardIssue, error) {
	q.Set("per_page", "100")
	var items []boardIssue
	u := api + "/repos/" + c.repo + "/issues?" + q.Encode()
	for pages := 0; u != ""; pages++ {
		if pages == maxFeedPages {
			logging.From(ctx).Warn("github board: more issues than the page cap reads; the rest are left off the board",
				slog.String("repo", c.repo), slog.String("state", q.Get("state")), slog.Int("pages", maxFeedPages))
			break
		}
		var page []boardIssue
		link, err := c.getJSONLink(ctx, u, &page)
		if err != nil {
			return nil, err
		}
		for _, n := range page {
			if n.PullRequest == nil {
				items = append(items, n)
			}
		}
		u = nextPage(link)
	}
	return items, nil
}

// boardBlockers resolves each blocker issue number: from listed, the issues
// ListBoard has already listed, else by reading it as closedBlockers does.
// One the token can't read (404) or that was deleted (410) is a blocker in
// the state "unknown", not satisfied. One transferred to another repo is
// read through GitHub's redirect, and its team and identifier name the repo
// it is in now.
func (c *Client) boardBlockers(ctx context.Context, nums map[int]struct{}, listed map[int]ghIssue) (map[int]tracker.BoardBlocker, error) {
	out := make(map[int]tracker.BoardBlocker, len(nums))
	for n := range nums {
		b := tracker.BoardBlocker{Identifier: c.key(n), State: "unknown"}
		is, ok := listed[n]
		repo := c.repo
		if !ok {
			code, raw, err := c.do(ctx, http.MethodGet, api+"/repos/"+c.repo+"/issues/"+strconv.Itoa(n), nil)
			if err != nil {
				return nil, err
			}
			if code == http.StatusNotFound || code == http.StatusGone {
				out[n] = b
				continue
			}
			if code != http.StatusOK {
				return nil, fmt.Errorf("githubissues: get issue #%d: http %d: %s", n, code, c.bodyText(raw))
			}
			var got struct {
				ghIssue
				RepositoryURL string `json:"repository_url"`
			}
			if err := json.Unmarshal(raw, &got); err != nil {
				return nil, err
			}
			is = got.ghIssue
			if r, ok := strings.CutPrefix(got.RepositoryURL, api+"/repos/"); ok && r != "" && !strings.EqualFold(r, c.repo) {
				repo = r
				b.Identifier = ticketkey.GitHub(repo, is.Number)
			}
		}
		_, b.State = c.boardState(is)
		b.Title, b.URL, b.Team, b.Satisfied = is.Title, is.HTMLURL, repo, is.State == "closed"
		out[n] = b
	}
	return out, nil
}

// The status view reads the board.
var _ tracker.BoardLister = (*Client)(nil)
