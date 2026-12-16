// Package gitlabissues is a GitLab project's Issues as Jam's tracker (NewJam),
// at parity with internal/dispatch/githubissues: the REST v4 API at
// <url>/api/v4, the project addressed by its URL-escaped full path. Lifecycle
// states are status labels and Done is an issue being closed; blocker gating
// is a description convention (Depends on #N / Blocked by #N, same-project).
// It is not the config repo's GitLab client (internal/jam/configrepo).
package gitlabissues

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/kit"
	"github.com/aethons-tools/cove/internal/logging"
	"github.com/aethons-tools/cove/internal/ticketkey"
	"github.com/aethons-tools/cove/internal/tracker"
)

// Client talks to one GitLab project's Issues; it satisfies tracker.Tracker
// and tracker.CursorFeed.
type Client struct {
	http           *http.Client
	token          string
	api            string                    // "<url>/api/v4"
	project        string                    // full path, "group/sub/name"
	prefix         string                    // class label prefix, e.g. "class:"
	dispatchPrefix string                    // dispatch label prefix: only issues with a label under it are dispatchable
	labels         map[scheduler.Role]string // role → status label
	bots           sync.Map                  // note author id (int64) → is a bot (bool), from GET /users/:id
}

// NewJam builds the Client Jam uses. Ticket keys are "group/project#iid", the
// dispatch-label gate defaults to "dispatch:" and the class prefix to
// "class:". The project is required and validated, the URL defaults to
// gitlab.com; an empty token is an error. No network call is made.
func NewJam(gt kit.GitLabTracker, token string, httpc *http.Client) (*Client, error) {
	project := strings.Trim(strings.TrimSpace(gt.Project), "/")
	if err := ticketkey.ValidProject(project); err != nil {
		return nil, fmt.Errorf("gitlabissues: %w", err)
	}
	api, err := apiURL(gt.BaseURL())
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, fmt.Errorf("gitlabissues: empty tracker token")
	}
	if httpc == nil {
		httpc = http.DefaultClient
	}
	return &Client{
		http: httpc, token: token, project: project, api: api,
		prefix:         cmp.Or(gt.ClassLabelPrefix, "class:"),
		dispatchPrefix: cmp.Or(gt.DispatchLabelPrefix, "dispatch:"),
		labels: map[scheduler.Role]string{
			scheduler.RoleReady:      gt.States.Ready,
			scheduler.RoleInProgress: gt.States.InProgress,
			scheduler.RoleInReview:   gt.States.InReview,
			scheduler.RoleNeedsInput: gt.States.NeedsInput,
			scheduler.RoleBlocked:    gt.States.Blocked,
		},
	}, nil
}

// apiURL is the REST v4 API URL of the GitLab instance at base.
func apiURL(base string) (string, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
		// Not the URL itself: it can carry a user and password, which would
		// otherwise ride along in every request error.
		return "", fmt.Errorf("gitlabissues: url is not an http(s) GitLab instance without credentials")
	}
	return strings.TrimRight(u.String(), "/") + "/api/v4", nil
}

// projectURL is the API URL of path under this project
// (/projects/<url-escaped full path><path>).
func (c *Client) projectURL(path string) string {
	return c.api + "/projects/" + url.PathEscape(c.project) + path
}

// send issues a REST call and returns the status, headers, body and any
// transport error, with Bearer auth.
func (c *Client) send(ctx context.Context, method, u string, payload []byte) (int, http.Header, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(payload))
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	raw := new(bytes.Buffer)
	_, _ = raw.ReadFrom(resp.Body)
	return resp.StatusCode, resp.Header, raw.Bytes(), nil
}

// do is send without the headers. A rate limit is a *tracker.RateLimitError.
func (c *Client) do(ctx context.Context, method, u string, payload []byte) (int, []byte, error) {
	code, h, raw, err := c.send(ctx, method, u, payload)
	if err == nil {
		if rl := rateLimit(code, h, time.Now()); rl != nil {
			return code, raw, rl
		}
	}
	return code, raw, err
}

// bodyText is an error body for a message: trimmed, with the token
// redacted should a proxy have echoed the request.
func (c *Client) bodyText(raw []byte) string {
	text := strings.TrimSpace(string(raw))
	if c.token == "" {
		return text // NewJam refuses an empty token; never ReplaceAll("")
	}
	return strings.ReplaceAll(text, c.token, "[redacted]")
}

// rateLimit reads a GitLab rate-limit refusal: a 429, or any other error
// status with RateLimit-Remaining: 0. The wait is Retry-After (at least a
// second), else until RateLimit-Reset (a Unix time), else a minute for a
// 429. A success is never one, nor an error without the headers.
func rateLimit(code int, h http.Header, now time.Time) error {
	if code < http.StatusBadRequest {
		return nil
	}
	exhausted := h.Get("RateLimit-Remaining") == "0"
	if code != http.StatusTooManyRequests && !exhausted {
		return nil
	}
	if s, err := strconv.Atoi(h.Get("Retry-After")); err == nil && s >= 0 {
		return &tracker.RateLimitError{Service: tracker.KindGitLab, RetryAfter: max(time.Duration(s)*time.Second, time.Second)}
	}
	if reset, err := strconv.ParseInt(h.Get("RateLimit-Reset"), 10, 64); err == nil {
		return &tracker.RateLimitError{Service: tracker.KindGitLab, RetryAfter: max(time.Unix(reset, 0).Sub(now), time.Second)}
	}
	if code == http.StatusTooManyRequests {
		return &tracker.RateLimitError{Service: tracker.KindGitLab, RetryAfter: time.Minute}
	}
	return nil
}

// maxPages caps the pages one listing reads (100 a page), so a runaway
// project can't drain the rate budget in one poll.
const maxPages = 10

// errStop is a page callback's "read no further pages" (not an error).
var errStop = errors.New("gitlabissues: stop paging")

// getPages GETs u (whose query sets per_page) and each following page,
// as GitLab's X-Next-Page names it, for at most maxPages pages, passing each
// 200 body to page; page returning errStop ends it early. more reports that
// the page cap left pages unread. A rate limit is a *tracker.RateLimitError.
func (c *Client) getPages(ctx context.Context, u string, page func(raw []byte) error) (more bool, err error) {
	next := u
	for pages := 0; next != ""; pages++ {
		if pages == maxPages {
			return true, nil
		}
		code, h, raw, err := c.send(ctx, http.MethodGet, next, nil)
		if err != nil {
			return false, err
		}
		if rl := rateLimit(code, h, time.Now()); rl != nil {
			return false, rl
		}
		if code != http.StatusOK {
			return false, fmt.Errorf("gitlabissues: GET %s: http %d: %s", next, code, c.bodyText(raw))
		}
		if err := page(raw); errors.Is(err, errStop) {
			return false, nil
		} else if err != nil {
			return false, err
		}
		next = ""
		if n, err := strconv.Atoi(h.Get("X-Next-Page")); err == nil && n > 0 {
			next, err = withPage(u, n)
			if err != nil {
				return false, err
			}
		}
	}
	return false, nil
}

// withPage is u with its page query parameter set to n.
func withPage(u string, n int) (string, error) {
	p, err := url.Parse(u)
	if err != nil {
		return "", err
	}
	q := p.Query()
	q.Set("page", strconv.Itoa(n))
	p.RawQuery = q.Encode()
	return p.String(), nil
}

// glIssue is the projection of an issue payload.
type glIssue struct {
	IID         int      `json:"iid"`
	Title       string   `json:"title"`
	WebURL      string   `json:"web_url"`
	Description string   `json:"description"`
	State       string   `json:"state"` // "opened" | "closed"
	Labels      []string `json:"labels"`
}

func (c *Client) toIssue(n glIssue) scheduler.Issue {
	class, dispatchLabeled := scheduler.ClassifyLabels(n.Labels, c.prefix, c.dispatchPrefix)
	return scheduler.Issue{
		ID: strconv.Itoa(n.IID), Identifier: c.key(n.IID), Title: n.Title, URL: n.WebURL,
		Description: n.Description, Class: class, DispatchLabeled: dispatchLabeled,
	}
}

// key is issue iid's identifier: "group/project#iid".
func (c *Client) key(iid int) string { return ticketkey.GitLab(c.project, iid) }

// list returns the project's open issues carrying label, every page.
func (c *Client) list(ctx context.Context, label string) ([]glIssue, error) {
	q := url.Values{"state": {"opened"}, "labels": {label}, "per_page": {"100"}}
	var items []glIssue
	_, err := c.getPages(ctx, c.projectURL("/issues?"+q.Encode()), func(raw []byte) error {
		var page []glIssue
		if err := json.Unmarshal(raw, &page); err != nil {
			return err
		}
		items = append(items, page...)
		return nil
	})
	return items, err
}

// blockerRef matches a description blocker marker: "Depends on #N" /
// "Blocked by #N" (same project), or "path#N" whose optional group 1 is the
// path — this project's (same project) or another's (cross-project).
var blockerRef = regexp.MustCompile(`(?i)(?:depends on|blocked by)\s+([A-Za-z0-9._-]+(?:/[A-Za-z0-9._-]+)*)?#(\d+)`)

// parseBlockers extracts the same-project blocker iids referenced in body,
// bare (#N) or by this project's full path. A cross-project marker
// (group/proj#N) is dropped with a logged note; a self-reference is ignored.
func (c *Client) parseBlockers(ctx context.Context, body string, self int) []int {
	var iids []int
	for _, m := range blockerRef.FindAllStringSubmatch(body, -1) {
		if m[1] != "" && !strings.EqualFold(m[1], c.project) {
			logging.From(ctx).Warn("ignoring cross-project blocker reference (same-project only)",
				slog.String("project", c.project), slog.Int("issue", self), slog.String("ref", m[1]+"#"+m[2]))
			continue
		}
		n, err := strconv.Atoi(m[2])
		if err != nil || n == self {
			continue
		}
		iids = append(iids, n)
	}
	return iids
}

// closedBlockers resolves the given iids and returns the set that is closed.
// An iid that can't be resolved (404) is treated as NOT closed, so a
// dependent stays held rather than releasing on a phantom blocker.
func (c *Client) closedBlockers(ctx context.Context, iids map[int]struct{}) (map[int]bool, error) {
	closed := make(map[int]bool, len(iids))
	for n := range iids {
		code, raw, err := c.do(ctx, http.MethodGet, c.projectURL("/issues/"+strconv.Itoa(n)), nil)
		if err != nil {
			return nil, err
		}
		if code == http.StatusNotFound {
			continue // unresolved blocker → treated as still blocking
		}
		if code != http.StatusOK {
			return nil, fmt.Errorf("gitlabissues: get issue #%d: http %d: %s", n, code, c.bodyText(raw))
		}
		var out glIssue
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, err
		}
		if out.State == "closed" {
			closed[n] = true
		}
	}
	return closed, nil
}

// ListReady returns open issues carrying the READY status label and a
// dispatch label whose same-project blockers (Depends on #N / Blocked by #N
// in the description) are all closed, or which have none. Each blocker's
// state is read from the issue itself, never from the listing.
func (c *Client) ListReady(ctx context.Context) ([]scheduler.Issue, error) {
	items, err := c.list(ctx, c.labels[scheduler.RoleReady])
	if err != nil {
		return nil, err
	}
	// The dispatch gate first: an issue not tagged for dispatch is never
	// raised, so its blockers are not worth a GET each.
	gated := items[:0]
	for _, n := range items {
		if n.State != "closed" && c.toIssue(n).DispatchLabeled {
			gated = append(gated, n)
		}
	}
	items = gated
	blockersOf := make(map[int][]int, len(items))
	union := map[int]struct{}{}
	for _, n := range items {
		for _, b := range c.parseBlockers(ctx, n.Description, n.IID) {
			blockersOf[n.IID] = append(blockersOf[n.IID], b)
			union[b] = struct{}{}
		}
	}
	closed, err := c.closedBlockers(ctx, union)
	if err != nil {
		return nil, err
	}
	var issues []scheduler.Issue
	for _, n := range items {
		dispatchable := true
		for _, b := range blockersOf[n.IID] {
			if !closed[b] {
				dispatchable = false
				break
			}
		}
		if dispatchable {
			issues = append(issues, c.toIssue(n))
		}
	}
	return issues, nil
}

// Comments lists an issue's notes, oldest first, as
// scheduler.Comment{Author: username, Body}. System notes (label changes,
// state changes, …) are skipped. issueID is the iid (as set on Issue.ID).
func (c *Client) Comments(ctx context.Context, issueID string) ([]scheduler.Comment, error) {
	q := url.Values{"sort": {"asc"}, "order_by": {"created_at"}, "per_page": {"100"}}
	cs := []scheduler.Comment{}
	_, err := c.getPages(ctx, c.projectURL("/issues/"+url.PathEscape(issueID)+"/notes?"+q.Encode()), func(raw []byte) error {
		var page []struct {
			Body   string `json:"body"`
			System bool   `json:"system"`
			Author struct {
				Username string `json:"username"`
			} `json:"author"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return err
		}
		for _, n := range page {
			if !n.System {
				cs = append(cs, scheduler.Comment{Author: n.Author.Username, Body: n.Body})
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return cs, nil
}

// Transition realizes a role change on an issue, in one PUT. For
// scheduler.RoleDone the issue is closed (state_event=close: a closed issue
// IS done); for every other role the role's status label is added and its
// sibling status labels removed (add_labels, remove_labels), so an open
// issue never carries two. Both are idempotent: GitLab answers 200 to
// closing a closed issue, adding a present label and removing an absent
// one. issueID is the iid (as set on Issue.ID).
func (c *Client) Transition(ctx context.Context, issueID string, role scheduler.Role) error {
	edit := map[string]string{"state_event": "close"}
	if role != scheduler.RoleDone {
		label := c.labels[role]
		if label == "" {
			return fmt.Errorf("gitlabissues: no status label for role %d", role)
		}
		var siblings []string
		for r, sib := range c.labels {
			if r != role && sib != "" && sib != label && !slices.Contains(siblings, sib) {
				siblings = append(siblings, sib)
			}
		}
		slices.Sort(siblings)
		edit = map[string]string{"add_labels": label, "remove_labels": strings.Join(siblings, ",")}
	}
	payload, err := json.Marshal(edit)
	if err != nil {
		return err
	}
	u := c.projectURL("/issues/" + url.PathEscape(issueID))
	code, raw, err := c.do(ctx, http.MethodPut, u, payload)
	if err != nil {
		return err
	}
	if code != http.StatusOK {
		return fmt.Errorf("gitlabissues: PUT %s: http %d: %s", u, code, c.bodyText(raw))
	}
	return nil
}

// PostComment creates a note on an issue. issueID is the iid.
func (c *Client) PostComment(ctx context.Context, issueID, body string) error {
	payload, err := json.Marshal(map[string]string{"body": body})
	if err != nil {
		return err
	}
	u := c.projectURL("/issues/" + url.PathEscape(issueID) + "/notes")
	code, raw, err := c.do(ctx, http.MethodPost, u, payload)
	if err != nil {
		return err
	}
	if code != http.StatusCreated && code != http.StatusOK {
		return fmt.Errorf("gitlabissues: POST %s: http %d: %s", u, code, c.bodyText(raw))
	}
	return nil
}

// IssueByIdentifier resolves a ticket key ("group/project#iid") to the iid
// the other methods take. The key must name this Client's project (else
// ticketkey.ErrOtherRepo); GitLab paths are case-insensitive. A missing
// issue is an error.
func (c *Client) IssueByIdentifier(ctx context.Context, identifier string) (string, error) {
	project, iid, err := ticketkey.ParseGitLab(identifier)
	if err != nil {
		return "", err
	}
	key := ticketkey.GitLab(project, iid) // the canonical spelling, for messages
	if !strings.EqualFold(project, c.project) {
		return "", fmt.Errorf("gitlabissues: ticket %s: %w (%s)", key, ticketkey.ErrOtherRepo, c.project)
	}
	id := strconv.Itoa(iid)
	code, raw, err := c.do(ctx, http.MethodGet, c.projectURL("/issues/"+id), nil)
	if err != nil {
		return "", err
	}
	if code == http.StatusNotFound {
		return "", fmt.Errorf("gitlabissues: no issue %s", key)
	}
	if code != http.StatusOK {
		return "", fmt.Errorf("gitlabissues: get issue %s: http %d: %s", key, code, c.bodyText(raw))
	}
	return id, nil
}

// Viewer returns the username the token authenticates as (GET /user) — the
// relay's self-filter.
func (c *Client) Viewer(ctx context.Context) (string, error) {
	u := c.api + "/user"
	code, raw, err := c.do(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	if code != http.StatusOK {
		return "", fmt.Errorf("gitlabissues: GET %s: http %d: %s", u, code, c.bodyText(raw))
	}
	var out struct {
		Username string `json:"username"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", err
	}
	return out.Username, nil
}

// glNote is the projection of an issue note. Its author is a UserBasic,
// which carries no bot flag (isBot looks it up).
type glNote struct {
	ID        int64  `json:"id"`
	Body      string `json:"body"`
	System    bool   `json:"system"`
	Internal  bool   `json:"internal"`
	CreatedAt string `json:"created_at"`
	Author    struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
	} `json:"author"`
}

// feedNote is a note the feed read: created at at, on issue iid.
type feedNote struct {
	n   glNote
	at  time.Time
	iid int
}

// CommentFeed returns the project's issue notes created at or after since,
// oldest first, at most limit (100 when limit <= 0). It is CommentFeedCursor
// without the cursor.
func (c *Client) CommentFeed(ctx context.Context, since time.Time, limit int) ([]tracker.FeedComment, error) {
	out, _, err := c.CommentFeedCursor(ctx, since, limit)
	return out, err
}

// CommentFeedCursor lists the project's issues updated at or after since
// (updated_after, order_by=updated_at, sort=asc; a new note updates its
// issue), reads each one's notes newest first down to since, and returns
// the notes created at or after since across them, in creation order, at
// most limit. One created exactly at since is kept (the relay dedups by
// id). System notes (label and state changes) are skipped, and so are
// internal notes, which only the project's Reporters and above may see.
// AuthorBot is the author's bot flag (isBot).
//
// next is where the following poll should start, by GitHub's rules: the
// latest created_at of every note this call consumed — returned or
// skipped — and never before since. A note past the limit is not consumed,
// so it is read again. On an error next is since. A rate limit is a
// *tracker.RateLimitError. Each listing reads at most maxPages pages; one
// cut short is logged, as a note beyond it can be missed.
func (c *Client) CommentFeedCursor(ctx context.Context, since time.Time, limit int) (out []tracker.FeedComment, next time.Time, err error) {
	if limit <= 0 {
		limit = 100
	}
	q := url.Values{"updated_after": {since.UTC().Format(time.RFC3339Nano)}, "order_by": {"updated_at"}, "sort": {"asc"}, "per_page": {"100"}}
	var iids []int
	more, err := c.getPages(ctx, c.projectURL("/issues?"+q.Encode()), func(raw []byte) error {
		var page []glIssue
		if err := json.Unmarshal(raw, &page); err != nil {
			return err
		}
		for _, n := range page {
			iids = append(iids, n.IID)
		}
		return nil
	})
	if err != nil {
		return nil, since, err
	}
	if more {
		c.truncated(ctx, "issues updated since the cursor", 0)
	}
	var notes []feedNote
	for _, iid := range iids {
		ns, err := c.notesSince(ctx, iid, since)
		if err != nil {
			return nil, since, err
		}
		notes = append(notes, ns...)
	}
	slices.SortStableFunc(notes, func(a, b feedNote) int {
		return cmp.Or(a.at.Compare(b.at), cmp.Compare(a.n.ID, b.n.ID))
	})
	next = since
	for _, f := range notes {
		if len(out) >= limit {
			break // unconsumed: the cursor stays before it
		}
		if f.at.After(next) {
			next = f.at
		}
		if f.n.System || f.n.Internal {
			continue
		}
		bot, err := c.isBot(ctx, f.n.Author.ID, f.n.Author.Username)
		if err != nil {
			return nil, since, err
		}
		out = append(out, tracker.FeedComment{
			ID: strconv.FormatInt(f.n.ID, 10), Body: f.n.Body, CreatedAt: f.at,
			Author: f.n.Author.Username, AuthorID: strconv.FormatInt(f.n.Author.ID, 10), AuthorBot: bot,
			IssueIdentifier: c.key(f.iid),
		})
	}
	return out, next, nil
}

// tokenBot matches the username GitLab gives a project or group access
// token's bot user (project_<id>_bot_<hex>, group_<id>_bot_<hex>).
var tokenBot = regexp.MustCompile(`^(?:project|group)_\d+_bot(?:_[0-9a-f]+)?$`)

// isBot reports whether note author id (username) is a bot user. A note's
// author carries no bot flag, so it is read from GET /users/:id once per
// author and kept; an access token's bot is known by its username without
// a call, and a user GitLab no longer has (404) is no bot. A rate limit is
// a *tracker.RateLimitError.
func (c *Client) isBot(ctx context.Context, id int64, username string) (bool, error) {
	if tokenBot.MatchString(username) {
		return true, nil
	}
	if bot, ok := c.bots.Load(id); ok {
		return bot.(bool), nil
	}
	u := c.api + "/users/" + strconv.FormatInt(id, 10)
	code, raw, err := c.do(ctx, http.MethodGet, u, nil)
	if err != nil {
		return false, err
	}
	var out struct {
		Bot bool `json:"bot"`
	}
	switch code {
	case http.StatusOK:
		if err := json.Unmarshal(raw, &out); err != nil {
			return false, err
		}
	case http.StatusNotFound:
	default:
		return false, fmt.Errorf("gitlabissues: GET %s: http %d: %s", u, code, c.bodyText(raw))
	}
	c.bots.Store(id, out.Bot)
	return out.Bot, nil
}

// notesSince is issue iid's notes created at or after since, read newest
// first and no further than the first page reaching before since.
func (c *Client) notesSince(ctx context.Context, iid int, since time.Time) ([]feedNote, error) {
	q := url.Values{"order_by": {"created_at"}, "sort": {"desc"}, "per_page": {"100"}}
	var out []feedNote
	more, err := c.getPages(ctx, c.projectURL("/issues/"+strconv.Itoa(iid)+"/notes?"+q.Encode()), func(raw []byte) error {
		var page []glNote
		if err := json.Unmarshal(raw, &page); err != nil {
			return err
		}
		done := false
		for _, n := range page {
			at, err := time.Parse(time.RFC3339Nano, n.CreatedAt)
			if err != nil {
				continue
			}
			if at.Before(since) {
				done = true
				continue
			}
			out = append(out, feedNote{n: n, at: at, iid: iid})
		}
		if done {
			return errStop
		}
		return nil
	})
	if more {
		c.truncated(ctx, "notes created since the cursor", iid)
	}
	return out, err
}

// truncated logs a feed listing the page cap cut short.
func (c *Client) truncated(ctx context.Context, what string, iid int) {
	attrs := []any{slog.String("project", c.project), slog.Int("pages", maxPages)}
	if iid > 0 {
		attrs = append(attrs, slog.Int("issue", iid))
	}
	logging.From(ctx).Warn("gitlab comment feed: more "+what+" than one poll reads; notes beyond it can be missed", attrs...)
}

// Jam's tracker contract.
var _ tracker.Tracker = (*Client)(nil)

// The client places its own feed cursor (notes it reads and skips).
var _ tracker.CursorFeed = (*Client)(nil)
