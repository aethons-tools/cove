package githubissues

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/logging"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/aethons-tools/cove/internal/ticketkey"
	"github.com/aethons-tools/cove/internal/tracker"
)

// The client is its connection's tracker adapter
// (the architecture book's tracker-adapters.md).
var _ tracker.Adapter = (*Client)(nil)

// SetGate makes the adapter's calls go through g, the connection's shared
// rate-limit gate. Until it is set, they go through a gate of the client's
// own. Set it before the client is used.
func (c *Client) SetGate(g *tracker.Gate) { c.gate = g }

// adapterIssue is the projection of an issue the adapter reads.
type adapterIssue struct {
	boardIssue
	NodeID        string    `json:"node_id"` // the issue's id across every repo, which tracker.Issue.ID carries
	CreatedAt     time.Time `json:"created_at"`
	RepositoryURL string    `json:"repository_url"` // {api root}/repos/{owner}/{repo} (apiBase)
	// ParentIssueURL is a sub-issue's parent, as {api root}/repos/{owner}/{repo}/issues/{n};
	// absent for none.
	ParentIssueURL string `json:"parent_issue_url"`
}

// repoOf is the repo that holds n, from its repository_url, under any API
// base (apiBase); c's own repo when the payload doesn't say.
func (c *Client) repoOf(n adapterIssue) string {
	if r, ok := strings.CutPrefix(n.RepositoryURL, apiBase(n)+"/repos/"); ok && ticketkey.ValidRepo(r) == nil {
		return strings.ToLower(r)
	}
	return strings.ToLower(c.repo)
}

// apiBase is the REST API root that served n, from its repository_url
// ({base}/repos/{owner}/{repo}, cut at its last three segments, so an owner
// named repos still reads): https://api.github.com on github.com,
// https://{host}/api/v3 on GitHub Enterprise. api when the payload doesn't
// say.
func apiBase(n adapterIssue) string {
	u := n.RepositoryURL
	i := strings.LastIndex(u, "/")
	if i > 0 {
		i = strings.LastIndex(u[:i], "/")
	}
	if i <= 0 || ticketkey.ValidRepo(u[i+1:]) != nil {
		return api
	}
	base, ok := strings.CutSuffix(u[:i], "/repos")
	if !ok || base == "" {
		return api
	}
	return base
}

// adapterStatus is n's status and state name: as boardState maps them,
// except that an issue closed as not planned is canceled.
func (c *Client) adapterStatus(n adapterIssue) (status.BoardRole, string) {
	if n.State == "closed" && n.StateReason == "not_planned" {
		return status.RoleCanceled, "closed"
	}
	return c.boardState(n.ghIssue)
}

// trackerIssue normalizes n for an issue.observed event. Its id is the
// issue's node id, its blockers are the body's same-repo markers
// (parseBlockers), as keys in the repo that holds n, and its parent is its
// sub-issue parent's key, in whichever repo holds that.
func (c *Client) trackerIssue(ctx context.Context, n adapterIssue) tracker.Issue {
	repo := c.repoOf(n)
	role, state := c.adapterStatus(n)
	is := tracker.Issue{
		Key: ticketkey.GitHub(repo, n.Number), ID: n.NodeID, Team: repo,
		Title: n.Title, Body: n.Body, URL: n.HTMLURL, State: state, Status: role,
		Labels: labelNames(n.ghIssue), Created: n.CreatedAt, Updated: n.UpdatedAt,
	}
	for _, b := range parseBlockersIn(ctx, repo, n.Body, n.Number) {
		is.Blockers = append(is.Blockers, ticketkey.GitHub(repo, b))
	}
	if role == status.RoleDone {
		is.DoneAt = n.ClosedAt
	}
	is.Parent = parentKey(apiBase(n), n.ParentIssueURL)
	return is
}

// parentKey is the key of the issue at u, an issue URL under the API root
// base (parent_issue_url); "" when u isn't one.
func parentKey(base, u string) string {
	rest, ok := strings.CutPrefix(u, base+"/repos/")
	if !ok {
		return ""
	}
	repo, num, ok := strings.Cut(rest, "/issues/")
	n, err := strconv.Atoi(num)
	if !ok || err != nil || n <= 0 || ticketkey.ValidRepo(repo) != nil {
		return ""
	}
	return ticketkey.GitHub(strings.ToLower(repo), n)
}

// Changes reads the repo's issues updated at or after since, oldest update
// first, 100 a page, for at most maxFeedPages pages, skipping pull
// requests. The next cursor is the latest updated_at it read, pull requests
// included, and never before since: a read the page cap cuts short carries
// on from there. GitHub's since is whole seconds, so it asks from the second
// since falls in, and an issue updated in that second is read again.
// GitHub pages by offset, so an issue updated between two page reads moves
// to the end of the list and can be skipped; the next read, or the resync,
// finds it.
func (c *Client) Changes(ctx context.Context, since tracker.Cursor) (out []tracker.Issue, next tracker.Cursor, err error) {
	next = since
	err = c.gate.Do(ctx, tracker.PriorityImport, func(ctx context.Context) error {
		q := url.Values{"state": {"all"}, "sort": {"updated"}, "direction": {"asc"}, "per_page": {"100"}}
		if !since.Updated.IsZero() {
			q.Set("since", since.Updated.Truncate(time.Second).UTC().Format(time.RFC3339))
		}
		u := api + "/repos/" + c.repo + "/issues?" + q.Encode()
		for pages := 0; u != "" && pages < maxFeedPages; pages++ {
			var page []adapterIssue
			link, err := c.getJSONLink(ctx, u, &page)
			if err != nil {
				return err
			}
			for _, n := range page {
				if n.UpdatedAt.After(next.Updated) {
					next.Updated = n.UpdatedAt
				}
				if n.PullRequest == nil {
					out = append(out, c.trackerIssue(ctx, n))
				}
			}
			u = nextPage(link)
		}
		return nil
	})
	if err != nil {
		return nil, since, err
	}
	return out, next, nil
}

// Snapshot lists every open issue in the repo, and the issues closed at or
// after doneSince (canceled ones too, so the resync sees their status),
// skipping pull requests. Each list reads at most maxFeedPages pages of
// 100, logging when that cap leaves pages unread.
func (c *Client) Snapshot(ctx context.Context, doneSince time.Time) ([]tracker.Issue, error) {
	var out []tracker.Issue
	err := c.gate.Do(ctx, tracker.PriorityImport, func(ctx context.Context) error {
		open, err := c.listAdapterIssues(ctx, url.Values{"state": {"open"}})
		if err != nil {
			return err
		}
		since := doneSince.Truncate(time.Second).UTC().Format(time.RFC3339)
		closed, err := c.listAdapterIssues(ctx, url.Values{"state": {"closed"}, "sort": {"updated"}, "since": {since}})
		if err != nil {
			return err
		}
		for _, n := range open {
			out = append(out, c.trackerIssue(ctx, n))
		}
		for _, n := range closed {
			if !n.ClosedAt.Before(doneSince) {
				out = append(out, c.trackerIssue(ctx, n))
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// listAdapterIssues is listIssues for the adapter's projection.
func (c *Client) listAdapterIssues(ctx context.Context, q url.Values) ([]adapterIssue, error) {
	q.Set("per_page", "100")
	var items []adapterIssue
	u := api + "/repos/" + c.repo + "/issues?" + q.Encode()
	for pages := 0; u != ""; pages++ {
		if pages == maxFeedPages {
			logging.From(ctx).Warn("github snapshot: more issues than the page cap reads; the rest wait for Changes",
				slog.String("repo", c.repo), slog.String("state", q.Get("state")), slog.Int("pages", maxFeedPages))
			break
		}
		var page []adapterIssue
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

// Issues reads the issues with these keys, in any repo, one call each.
// GitHub archives no issues, so archived changes nothing. An issue
// transferred to another repo is read through GitHub's redirect, and
// returned under its key there, with the key asked for in PreviousKeys. A
// deleted issue (410 "This issue was deleted") is returned with Trashed set,
// and with no ID: GitHub doesn't say a deleted issue's node id.
// A key the token can't read (403, 404, or a 410 for a repo with issues
// turned off), that names a pull request, or that isn't a GitHub key is left
// out. A rate limit, or any other failed read, fails the call.
func (c *Client) Issues(ctx context.Context, keys []string, archived bool) ([]tracker.Issue, error) {
	var out []tracker.Issue
	err := c.gate.Do(ctx, tracker.PriorityImport, func(ctx context.Context) error {
		for _, key := range keys {
			repo, n, err := ticketkey.ParseGitHub(key)
			if err != nil {
				logging.From(ctx).Warn("github adapter: skipping a key that isn't a GitHub issue",
					slog.String("repo", c.repo), slog.String("key", key))
				continue
			}
			key = ticketkey.GitHub(repo, n)
			u := api + "/repos/" + repo + "/issues/" + strconv.Itoa(n)
			code, raw, err := c.do(ctx, http.MethodGet, u, nil)
			if err != nil {
				return err
			}
			switch code {
			case http.StatusOK:
			case http.StatusGone:
				if bytes.Contains(bytes.ToLower(raw), []byte("issue was deleted")) {
					out = append(out, tracker.Issue{Key: key, Team: repo, Trashed: true})
				}
				continue
			case http.StatusForbidden, http.StatusNotFound:
				continue
			default:
				return fmt.Errorf("githubissues: GET %s: http %d: %s", u, code, c.bodyText(raw))
			}
			var got adapterIssue
			if err := json.Unmarshal(raw, &got); err != nil {
				return err
			}
			if got.PullRequest != nil {
				continue
			}
			if got.RepositoryURL == "" {
				got.RepositoryURL = api + "/repos/" + repo
			}
			is := c.trackerIssue(ctx, got)
			if is.Key != key {
				is.PreviousKeys = []string{key}
			}
			out = append(out, is)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// keyNumber resolves an "owner/repo#N" key in c's repo to the issue number.
func (c *Client) keyNumber(key string) (string, error) {
	repo, n, err := ticketkey.ParseGitHub(key)
	if err != nil {
		return "", fmt.Errorf("githubissues: %q: %w", key, err)
	}
	if !strings.EqualFold(repo, c.repo) {
		return "", fmt.Errorf("githubissues: ticket %s: %w (%s)", ticketkey.GitHub(repo, n), ticketkey.ErrOtherRepo, c.repo)
	}
	return strconv.Itoa(n), nil
}

// adapterComments is Comments for a key in c's repo, through the gate.
func (c *Client) adapterComments(ctx context.Context, key string) ([]scheduler.Comment, error) {
	num, err := c.keyNumber(key)
	if err != nil {
		return nil, err
	}
	var out []scheduler.Comment
	err = c.gate.Do(ctx, tracker.PriorityImport, func(ctx context.Context) error {
		var err error
		out, err = c.Comments(ctx, num)
		return err
	})
	return out, err
}

// IssueComments implements tracker.IssueCommentReader: the comments of the
// issue key names (in c's repo), oldest first, as CommentFeed gives them,
// every page, through the gate as an import call.
func (c *Client) IssueComments(ctx context.Context, key string) ([]tracker.FeedComment, error) {
	num, err := c.keyNumber(key)
	if err != nil {
		return nil, err
	}
	n, _ := strconv.Atoi(num)
	var out []tracker.FeedComment
	u := api + "/repos/" + c.repo + "/issues/" + num + "/comments?per_page=100"
	for u != "" {
		var page []ghComment
		var link string
		err := c.gate.Do(ctx, tracker.PriorityImport, func(ctx context.Context) error {
			var err error
			link, err = c.getJSONLink(ctx, u, &page)
			return err
		})
		if err != nil {
			return nil, err
		}
		for _, cm := range page {
			at, _ := time.Parse(time.RFC3339, cm.CreatedAt)
			out = append(out, tracker.FeedComment{
				ID: strconv.FormatInt(cm.ID, 10), Body: cm.Body, CreatedAt: at,
				Author: cm.User.Login, AuthorID: strconv.FormatInt(cm.User.ID, 10), AuthorBot: cm.User.Type == "Bot",
				IssueIdentifier: c.key(n),
			})
		}
		u = nextPage(link)
	}
	return out, nil
}

// Push makes op's one change to the issue op.Key names, which must be in c's
// repo: a move to op.Status, as Transition makes it, or op.Comment.
// op.Issue is not used: a GitHub issue number names an issue only with its
// repo, which the key carries. A move to canceled or unmapped has no status
// label to set, and is an error. A write GitHub redirects (an issue
// transferred since the key was read) fails rather than being followed as a
// read.
func (c *Client) Push(ctx context.Context, op tracker.Op) error {
	if op.IsMove() == (op.Comment != "") {
		return fmt.Errorf("githubissues: push to %s: want exactly one of a status and a comment", op.Key)
	}
	num, err := c.keyNumber(op.Key)
	if err != nil {
		return err
	}
	w := c.writer()
	if !op.IsMove() {
		return c.gate.Do(ctx, tracker.PriorityPush, func(ctx context.Context) error {
			return w.PostComment(ctx, num, op.Comment)
		})
	}
	role, ok := pushRoles[op.Status]
	if !ok {
		return fmt.Errorf("githubissues: push to %s: no move to %q", op.Key, op.Status)
	}
	return c.gate.Do(ctx, tracker.PriorityPush, func(ctx context.Context) error {
		return w.Transition(ctx, num, role)
	})
}

// writer is c with an HTTP client that refuses to follow a redirect of
// anything but a GET: Go would follow a redirected PATCH, POST or DELETE as
// a GET, and its 200 would count as the write.
func (c *Client) writer() *Client {
	w := *c
	h := *c.http
	h.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if via[0].Method != http.MethodGet {
			return fmt.Errorf("githubissues: %s %s redirected to %s", via[0].Method, via[0].URL, req.URL)
		}
		if c.http.CheckRedirect != nil {
			return c.http.CheckRedirect(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	w.http = &h
	return &w
}

// pushRoles maps the statuses Push can move an issue to.
var pushRoles = map[status.BoardRole]scheduler.Role{
	status.RoleReady:      scheduler.RoleReady,
	status.RoleInProgress: scheduler.RoleInProgress,
	status.RoleInReview:   scheduler.RoleInReview,
	status.RoleNeedsInput: scheduler.RoleNeedsInput,
	status.RoleBlocked:    scheduler.RoleBlocked,
	status.RoleDone:       scheduler.RoleDone,
}
