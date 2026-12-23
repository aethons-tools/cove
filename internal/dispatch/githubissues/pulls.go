package githubissues

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/aethons-tools/cove/internal/ticketkey"
	"github.com/aethons-tools/cove/internal/tracker"
)

// Pull requests and their head commit's CI, as the PR watcher reads them
// (metafore/books/architecture/usage/jam/pr-watcher.md#what-it-reads, as
// request COV-744 adds it): any repo the token can read, not only the
// tracker's.

// ErrNoPullRequest is a pull request GitHub doesn't show the token: none
// with that number, or a repo it can't read.
var ErrNoPullRequest = errors.New("githubissues: no such pull request")

// ErrCIUnreadable is a commit's CI the token can't read in full: a 404 or
// a 403 (a token without Checks or Commit statuses read), or more check
// runs or statuses than maxFeedPages pages hold, where one on a later page
// could have failed.
var ErrCIUnreadable = errors.New("githubissues: can't read the commit's CI")

// The states of a pull request.
const (
	PullOpen   = "open"
	PullMerged = "merged"
	PullClosed = "closed"
)

// User is a GitHub account.
type User struct {
	Login string
	ID    int64
	Bot   bool // user type "Bot"
}

// PullRequest is a pull request's state: open, merged or closed, and By who
// merged or closed it (zero while open). Head is its head commit's sha, and
// MergeCommit its merge commit's once merged ("" until then).
type PullRequest struct {
	Number      int
	Title       string
	State       string
	By          User
	HTMLURL     string
	Head        string
	MergeCommit string
}

// CheckRun is one check run on a commit: Status queued, in_progress,
// completed (or waiting, requested, pending), and its Conclusion once
// completed (success, failure, neutral, cancelled, skipped, timed_out,
// action_required, startup_failure or stale).
type CheckRun struct {
	Name       string
	Status     string
	Conclusion string
}

// CommitStatus is a commit status's latest State for its Context: error,
// failure, pending or success.
type CommitStatus struct {
	Context string
	State   string
}

// Review is one submitted review of a pull request (State APPROVED,
// CHANGES_REQUESTED, COMMENTED or DISMISSED; PENDING is not submitted).
type Review struct {
	ID      int64
	State   string
	User    User
	HTMLURL string
}

// NewReader builds a Client that reads pull requests only: no tracker repo.
func NewReader(token string, httpc *http.Client) (*Client, error) {
	if token == "" {
		return nil, fmt.Errorf("githubissues: empty token")
	}
	if httpc == nil {
		httpc = http.DefaultClient
	}
	return &Client{http: httpc, token: token}, nil
}

type ghUser struct {
	Login string `json:"login"`
	ID    int64  `json:"id"`
	Type  string `json:"type"`
}

func (u *ghUser) user() User {
	if u == nil {
		return User{}
	}
	return User{Login: u.Login, ID: u.ID, Bot: u.Type == "Bot"}
}

// getPull is getJSON with a 404 as ErrNoPullRequest.
func (c *Client) getPull(ctx context.Context, u string, out any) (string, error) {
	return c.getRead(ctx, u, out, ErrNoPullRequest, http.StatusNotFound)
}

// getCI is getJSON with a 404 or a 403 as ErrCIUnreadable.
func (c *Client) getCI(ctx context.Context, u string, out any) (string, error) {
	return c.getRead(ctx, u, out, ErrCIUnreadable, http.StatusNotFound, http.StatusForbidden)
}

// getRead is getJSON with a rate limit as a *tracker.RateLimitError and the
// codes as unreadable, and the response's Link header.
func (c *Client) getRead(ctx context.Context, u string, out any, unreadable error, codes ...int) (string, error) {
	code, h, raw, err := c.send(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	if rl := tracker.GitHubRateLimit(code, h, raw, time.Now()); rl != nil {
		return "", rl
	}
	if slices.Contains(codes, code) {
		return "", fmt.Errorf("githubissues: GET %s: http %d: %w", u, code, unreadable)
	}
	if code != http.StatusOK {
		return "", fmt.Errorf("githubissues: GET %s: http %d: %s", u, code, c.bodyText(raw))
	}
	return h.Get("Link"), json.Unmarshal(raw, out)
}

// PullRequest reads pull request n of repo ("owner/name"). A closed one that
// isn't merged is read again as an issue, for who closed it.
func (c *Client) PullRequest(ctx context.Context, repo string, n int) (PullRequest, error) {
	if err := ticketkey.ValidRepo(repo); err != nil {
		return PullRequest{}, fmt.Errorf("githubissues: %w", err)
	}
	base := api + "/repos/" + repo
	var pr struct {
		Number   int     `json:"number"`
		Title    string  `json:"title"`
		State    string  `json:"state"`
		Merged   bool    `json:"merged"`
		MergedBy *ghUser `json:"merged_by"`
		HTMLURL  string  `json:"html_url"`
		Head     struct {
			SHA string `json:"sha"`
		} `json:"head"`
		// MergeCommitSHA is the merge commit once merged; before that, a
		// test merge's, which isn't read.
		MergeCommitSHA string `json:"merge_commit_sha"`
	}
	if _, err := c.getPull(ctx, base+"/pulls/"+strconv.Itoa(n), &pr); err != nil {
		return PullRequest{}, err
	}
	out := PullRequest{Number: pr.Number, Title: pr.Title, State: PullOpen, HTMLURL: pr.HTMLURL, Head: pr.Head.SHA}
	switch {
	case pr.Merged:
		out.State, out.By, out.MergeCommit = PullMerged, pr.MergedBy.user(), pr.MergeCommitSHA
	case pr.State == "closed":
		var is struct {
			ClosedBy *ghUser `json:"closed_by"`
		}
		if _, err := c.getPull(ctx, base+"/issues/"+strconv.Itoa(n), &is); err != nil {
			return PullRequest{}, err
		}
		out.State, out.By = PullClosed, is.ClosedBy.user()
	}
	return out, nil
}

// PullReviews lists pull request n's reviews, oldest first, following Link
// rel="next" for at most maxFeedPages pages. A pending review is left out.
func (c *Client) PullReviews(ctx context.Context, repo string, n int) ([]Review, error) {
	if err := ticketkey.ValidRepo(repo); err != nil {
		return nil, fmt.Errorf("githubissues: %w", err)
	}
	u := api + "/repos/" + repo + "/pulls/" + strconv.Itoa(n) + "/reviews?" + url.Values{"per_page": {"100"}}.Encode()
	var out []Review
	for pages := 0; u != "" && pages < maxFeedPages; pages++ {
		var page []struct {
			ID      int64   `json:"id"`
			State   string  `json:"state"`
			User    *ghUser `json:"user"`
			HTMLURL string  `json:"html_url"`
		}
		link, err := c.getPull(ctx, u, &page)
		if err != nil {
			return nil, err
		}
		for _, r := range page {
			if r.State != "PENDING" {
				out = append(out, Review{ID: r.ID, State: r.State, User: r.User.user(), HTMLURL: r.HTMLURL})
			}
		}
		u = nextPage(link)
	}
	return out, nil
}

// CheckRuns lists the check runs on commit sha of repo, the latest of each
// name (GitHub's filter=latest, so a re-run replaces the run it re-runs),
// following Link rel="next" for at most maxFeedPages pages: ErrCIUnreadable
// past them.
func (c *Client) CheckRuns(ctx context.Context, repo, sha string) ([]CheckRun, error) {
	u, err := commitURL(repo, sha, "check-runs", url.Values{"per_page": {"100"}, "filter": {"latest"}})
	if err != nil {
		return nil, err
	}
	var out []CheckRun
	for pages := 0; u != "" && pages < maxFeedPages; pages++ {
		var page struct {
			CheckRuns []struct {
				Name       string `json:"name"`
				Status     string `json:"status"`
				Conclusion string `json:"conclusion"`
			} `json:"check_runs"`
		}
		link, err := c.getCI(ctx, u, &page)
		if err != nil {
			return nil, err
		}
		for _, r := range page.CheckRuns {
			out = append(out, CheckRun{Name: r.Name, Status: r.Status, Conclusion: r.Conclusion})
		}
		u = nextPage(link)
	}
	if u != "" {
		return nil, ciTruncated(repo, sha, "check runs")
	}
	return out, nil
}

// CommitStatuses lists commit sha's statuses in repo, the latest for each
// context (GitHub's combined status), following Link rel="next" for at
// most maxFeedPages pages: ErrCIUnreadable past them.
func (c *Client) CommitStatuses(ctx context.Context, repo, sha string) ([]CommitStatus, error) {
	u, err := commitURL(repo, sha, "status", url.Values{"per_page": {"100"}})
	if err != nil {
		return nil, err
	}
	var out []CommitStatus
	for pages := 0; u != "" && pages < maxFeedPages; pages++ {
		var page struct {
			Statuses []struct {
				Context string `json:"context"`
				State   string `json:"state"`
			} `json:"statuses"`
		}
		link, err := c.getCI(ctx, u, &page)
		if err != nil {
			return nil, err
		}
		for _, s := range page.Statuses {
			out = append(out, CommitStatus{Context: s.Context, State: s.State})
		}
		u = nextPage(link)
	}
	if u != "" {
		return nil, ciTruncated(repo, sha, "statuses")
	}
	return out, nil
}

// ciTruncated is the error of commit sha of repo's CI, what of which run
// past maxFeedPages pages.
func ciTruncated(repo, sha, what string) error {
	return fmt.Errorf("githubissues: %s@%s: %s past %d pages: %w", repo, sha, what, maxFeedPages, ErrCIUnreadable)
}

// commitURL is the API URL of what (check-runs, status) on commit sha of
// repo, with q.
func commitURL(repo, sha, what string, q url.Values) (string, error) {
	if err := ticketkey.ValidRepo(repo); err != nil {
		return "", fmt.Errorf("githubissues: %w", err)
	}
	if !validSHA(sha) {
		return "", fmt.Errorf("githubissues: invalid commit sha %q", sha)
	}
	return api + "/repos/" + repo + "/commits/" + sha + "/" + what + "?" + q.Encode(), nil
}

// validSHA reports whether sha is a hex commit sha.
func validSHA(sha string) bool {
	if len(sha) < 7 || len(sha) > 64 {
		return false
	}
	for _, r := range sha {
		if !('0' <= r && r <= '9' || 'a' <= r && r <= 'f' || 'A' <= r && r <= 'F') {
			return false
		}
	}
	return true
}
