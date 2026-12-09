// Package gitlabissues is a GitLab project's Issues as Jam's tracker (NewJam),
// at parity with internal/dispatch/githubissues: the REST v4 API at
// <url>/api/v4, the project addressed by its URL-escaped full path. Lifecycle
// states are status labels and Done is an issue being closed; blocker gating
// is a description convention (Depends on #N / Blocked by #N, same-project).
// This is the read half (COV-500): ListReady, Comments, IssueByIdentifier and
// Viewer. It is not the config repo's GitLab client (internal/jam/configrepo).
package gitlabissues

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/kit"
	"github.com/aethons-tools/cove/internal/logging"
	"github.com/aethons-tools/cove/internal/ticketkey"
	"github.com/aethons-tools/cove/internal/tracker"
)

// Client talks to one GitLab project's Issues.
type Client struct {
	http           *http.Client
	token          string
	api            string                    // "<url>/api/v4"
	project        string                    // full path, "group/sub/name"
	prefix         string                    // class label prefix, e.g. "class:"
	dispatchPrefix string                    // dispatch label prefix: only issues with a label under it are dispatchable
	labels         map[scheduler.Role]string // role → status label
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
	base, err := url.Parse(gt.BaseURL())
	if err != nil || base.Host == "" || (base.Scheme != "https" && base.Scheme != "http") || base.User != nil {
		// Not the URL itself: it can carry a user and password, which would
		// otherwise ride along in every request error.
		return nil, fmt.Errorf("gitlabissues: url is not an http(s) GitLab instance without credentials")
	}
	if token == "" {
		return nil, fmt.Errorf("gitlabissues: empty tracker token")
	}
	if httpc == nil {
		httpc = http.DefaultClient
	}
	return &Client{
		http: httpc, token: token, project: project,
		api:            strings.TrimRight(base.String(), "/") + "/api/v4",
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

// getPages GETs u (whose query sets per_page) and each following page,
// as GitLab's X-Next-Page names it, for at most maxPages pages, passing each
// 200 body to page. A rate limit is a *tracker.RateLimitError.
func (c *Client) getPages(ctx context.Context, u string, page func(raw []byte) error) error {
	next := u
	for pages := 0; next != "" && pages < maxPages; pages++ {
		code, h, raw, err := c.send(ctx, http.MethodGet, next, nil)
		if err != nil {
			return err
		}
		if rl := rateLimit(code, h, time.Now()); rl != nil {
			return rl
		}
		if code != http.StatusOK {
			return fmt.Errorf("gitlabissues: GET %s: http %d: %s", next, code, c.bodyText(raw))
		}
		if err := page(raw); err != nil {
			return err
		}
		next = ""
		if n, err := strconv.Atoi(h.Get("X-Next-Page")); err == nil && n > 0 {
			next, err = withPage(u, n)
			if err != nil {
				return err
			}
		}
	}
	return nil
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
	err := c.getPages(ctx, c.projectURL("/issues?"+q.Encode()), func(raw []byte) error {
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
	err := c.getPages(ctx, c.projectURL("/issues/"+url.PathEscape(issueID)+"/notes?"+q.Encode()), func(raw []byte) error {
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
