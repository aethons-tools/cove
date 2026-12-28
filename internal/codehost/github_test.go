package codehost_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/codehost"
	"github.com/aethons-tools/cove/internal/codehost/codehosttest"
)

// TestPullRequestReads pins the PR watcher's reads against the fake: a merged
// pull request with who merged it and its merge commit, a closed one with who closed it, its
// reviews in id order across pages, and another repo's or a missing PR as
// ErrNoPullRequest.
func TestPullRequestReads(t *testing.T) {
	ctx := context.Background()
	gh := codehosttest.NewGitHub(t, "acme/app", "jam-bot")
	gh.PerPage = 2
	ann, bot := codehosttest.GHUser{Login: "ann", ID: 7}, codehosttest.GHUser{Login: "review-bot[bot]", ID: 9, Bot: true}
	gh.AddPull(codehosttest.GHPull{Number: 5, Title: "Fix it", Merged: true, MergedBy: ann, ClosedBy: ann, MergeCommit: "c0ffee"})
	gh.AddPull(codehosttest.GHPull{Number: 6, Title: "Drop it", Closed: true, ClosedBy: bot})
	gh.AddPull(codehosttest.GHPull{Number: 8, Title: "Open", MergeCommit: "test-merge"})
	for _, st := range []string{"COMMENTED", "CHANGES_REQUESTED", "APPROVED"} {
		gh.AddReview(codehosttest.GHReview{Pull: 5, State: st, User: bot})
	}
	c, err := codehost.NewGitHub(codehosttest.Token, gh.HTTPClient())
	if err != nil {
		t.Fatal(err)
	}

	p, err := c.PullRequest(ctx, "acme/app", 5)
	if err != nil {
		t.Fatal(err)
	}
	if p.Title != "Fix it" || p.State != codehost.PullMerged || p.By != (codehost.GitHubUser{Login: "ann", ID: 7}) || p.HTMLURL != "https://github.com/acme/app/pull/5" || p.MergeCommit != "c0ffee" {
		t.Fatalf("merged PR = %+v", p)
	}
	if p, err = c.PullRequest(ctx, "acme/app", 6); err != nil || p.State != codehost.PullClosed || p.By != (codehost.GitHubUser{Login: "review-bot[bot]", ID: 9, Bot: true}) {
		t.Fatalf("closed PR = %+v, %v", p, err)
	}
	if p, err = c.PullRequest(ctx, "acme/app", 8); err != nil || p.State != codehost.PullOpen || p.By != (codehost.GitHubUser{}) || p.MergeCommit != "" {
		t.Fatalf("open PR = %+v, %v", p, err)
	}

	rs, err := c.PullReviews(ctx, "acme/app", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 3 || rs[0].State != "COMMENTED" || rs[2].State != "APPROVED" || rs[0].ID >= rs[1].ID || rs[1].ID >= rs[2].ID {
		t.Fatalf("reviews = %+v, want 3 in id order", rs)
	}
	if rs[2].User.Login != "review-bot[bot]" || !rs[2].User.Bot || rs[2].HTMLURL == "" {
		t.Fatalf("review = %+v", rs[2])
	}

	for _, at := range []struct {
		repo string
		n    int
	}{{"acme/app", 99}, {"other/repo", 5}} {
		if _, err := c.PullRequest(ctx, at.repo, at.n); !errors.Is(err, codehost.ErrNoPullRequest) {
			t.Errorf("PullRequest(%s#%d) = %v, want ErrNoPullRequest", at.repo, at.n, err)
		}
	}
}

// TestCommitCIReads pins the PR watcher's CI reads against the fake: a pull
// request's head sha, its head commit's check runs (a re-run replacing the
// run it re-runs, no conclusion while running) and its statuses, and a
// sha that isn't one refused before any call.
func TestCommitCIReads(t *testing.T) {
	ctx := context.Background()
	gh := codehosttest.NewGitHub(t, "acme/app", "jam-bot")
	const sha = "abc1234abc1234abc1234abc1234abc1234abc12"
	gh.AddPull(codehosttest.GHPull{Number: 8, Title: "Open", Head: sha})
	gh.SetCheckRun(sha, codehosttest.GHCheckRun{Name: "gate", Status: "completed", Conclusion: "failure"})
	gh.SetCheckRun(sha, codehosttest.GHCheckRun{Name: "lint", Status: "in_progress", Conclusion: "success"})
	gh.SetCheckRun(sha, codehosttest.GHCheckRun{Name: "gate", Status: "completed", Conclusion: "success"})
	gh.SetStatus(sha, codehosttest.GHStatus{Context: "deploy", State: "pending"})
	c, err := codehost.NewGitHub(codehosttest.Token, gh.HTTPClient())
	if err != nil {
		t.Fatal(err)
	}
	if p, err := c.PullRequest(ctx, "acme/app", 8); err != nil || p.Head != sha {
		t.Fatalf("PR = %+v, %v: want its head sha", p, err)
	}
	runs, err := c.CheckRuns(ctx, "acme/app", sha)
	want := []codehost.CheckRun{{Name: "gate", Status: "completed", Conclusion: "success"}, {Name: "lint", Status: "in_progress"}}
	if err != nil || !slices.Equal(runs, want) {
		t.Fatalf("check runs = %+v, %v: want %+v", runs, err, want)
	}
	sts, err := c.CommitStatuses(ctx, "acme/app", sha)
	if err != nil || !slices.Equal(sts, []codehost.CommitStatus{{Context: "deploy", State: "pending"}}) {
		t.Fatalf("statuses = %+v, %v", sts, err)
	}
	if runs, err := c.CheckRuns(ctx, "acme/app", "def5678"); err != nil || len(runs) != 0 {
		t.Fatalf("a commit with none = %+v, %v", runs, err)
	}
	for _, bad := range []string{"", "main", "../../x", "abc"} {
		if _, err := c.CheckRuns(ctx, "acme/app", bad); err == nil {
			t.Errorf("CheckRuns(%q) = nil error, want refused", bad)
		}
	}
}

// TestCommitCIReadsPages pins the CI reads' paging against the fake: check
// runs and statuses read across pages, and ErrCIUnreadable past the 10
// pages a read follows, or on a 403 or a 404, so a failure on a page it
// didn't read never reads as passing.
func TestCommitCIReadsPages(t *testing.T) {
	ctx := context.Background()
	gh := codehosttest.NewGitHub(t, "acme/app", "jam-bot")
	gh.PerPage = 1
	const sha = "abc1234abc1234abc1234abc1234abc1234abc12"
	for i := range 10 {
		gh.SetCheckRun(sha, codehosttest.GHCheckRun{Name: fmt.Sprint("c", i), Status: "completed", Conclusion: "success"})
		gh.SetStatus(sha, codehosttest.GHStatus{Context: fmt.Sprint("s", i), State: "success"})
	}
	c, err := codehost.NewGitHub(codehosttest.Token, gh.HTTPClient())
	if err != nil {
		t.Fatal(err)
	}
	if runs, err := c.CheckRuns(ctx, "acme/app", sha); err != nil || len(runs) != 10 || runs[9].Name != "c9" {
		t.Fatalf("10 pages of check runs = %+v, %v: want all 10", runs, err)
	}
	if sts, err := c.CommitStatuses(ctx, "acme/app", sha); err != nil || len(sts) != 10 || sts[9].Context != "s9" {
		t.Fatalf("10 pages of statuses = %+v, %v: want all 10", sts, err)
	}

	gh.SetCheckRun(sha, codehosttest.GHCheckRun{Name: "c10", Status: "completed", Conclusion: "failure"})
	gh.SetStatus(sha, codehosttest.GHStatus{Context: "s10", State: "failure"})
	if runs, err := c.CheckRuns(ctx, "acme/app", sha); !errors.Is(err, codehost.ErrCIUnreadable) {
		t.Errorf("11 pages of check runs = %+v, %v: want ErrCIUnreadable", runs, err)
	}
	if sts, err := c.CommitStatuses(ctx, "acme/app", sha); !errors.Is(err, codehost.ErrCIUnreadable) {
		t.Errorf("11 pages of statuses = %+v, %v: want ErrCIUnreadable", sts, err)
	}

	for _, code := range []int{http.StatusForbidden, http.StatusNotFound} {
		gh.CIStatus = code
		if _, err := c.CheckRuns(ctx, "acme/app", sha); !errors.Is(err, codehost.ErrCIUnreadable) || errors.Is(err, codehost.ErrNoPullRequest) {
			t.Errorf("check runs on a %d = %v, want ErrCIUnreadable alone", code, err)
		}
		if _, err := c.CommitStatuses(ctx, "acme/app", sha); !errors.Is(err, codehost.ErrCIUnreadable) || errors.Is(err, codehost.ErrNoPullRequest) {
			t.Errorf("statuses on a %d = %v, want ErrCIUnreadable alone", code, err)
		}
	}
}

// roundTrip is an http.RoundTripper from a func.
type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestNextPageStaysOnTheAPIHost pins the paging guard: a Link rel="next"
// off the API host, or on a host that only starts like it, is never
// followed, so the token doesn't go with it.
func TestNextPageStaysOnTheAPIHost(t *testing.T) {
	const sha = "abc1234abc1234abc1234abc1234abc1234abc12"
	for _, next := range []string{
		"https://evil.example/steal?page=2",
		"https://api.github.com.evil.example/steal?page=2",
	} {
		var seen []string
		httpc := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			seen = append(seen, r.URL.String())
			if r.URL.Host != "api.github.com" {
				t.Errorf("followed a next link off the API host: %s (token %q)", r.URL, r.Header.Get("Authorization"))
			}
			h := http.Header{"Content-Type": {"application/json"}, "Link": {"<" + next + `>; rel="next"`}}
			body := `{"check_runs":[{"name":"c0","status":"completed","conclusion":"success"}]}`
			return &http.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
		})}
		c, err := codehost.NewGitHub("tok", httpc)
		if err != nil {
			t.Fatal(err)
		}
		runs, err := c.CheckRuns(context.Background(), "acme/app", sha)
		if err != nil || len(runs) != 1 || len(seen) != 1 {
			t.Errorf("next %s: check runs = %+v, %v after %q; want the first page alone", next, runs, err, seen)
		}
	}
}
