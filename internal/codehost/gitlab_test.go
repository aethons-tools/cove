package codehost_test

import (
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/codehost"
	"github.com/aethons-tools/cove/internal/codehost/codehosttest"
)

func mrReader(t *testing.T, g *codehosttest.GitLab) *codehost.GitLab {
	t.Helper()
	c, err := codehost.NewGitLab(g.URL(), codehosttest.Token, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestNewGitLab(t *testing.T) {
	if _, err := codehost.NewGitLab("https://gitlab.example.com", "", nil); err == nil {
		t.Error("an empty token: want an error")
	}
	if _, err := codehost.NewGitLab("https://user:pw@gitlab.example.com", "tok", nil); err == nil {
		t.Error("a URL with credentials: want an error")
	}
	c, err := codehost.NewGitLab("https://gitlab.example.com/sub/", "tok", nil)
	if err != nil || c.WebURL() != "https://gitlab.example.com/sub" {
		t.Fatalf("WebURL = %q, %v", c.WebURL(), err)
	}
}

// A merge request, open, merged and closed, with its head pipeline; its
// approvers; and a pipeline and its jobs, by the project's numeric id.
func TestMergeRequests(t *testing.T) {
	g := codehosttest.NewGitLab(t, "acme/ops/app", "jam-bot")
	c := mrReader(t, g)
	ctx := t.Context()
	ann := codehosttest.GLUser{ID: 7, Username: "ann"}
	g.SetPipeline(codehosttest.GLPipeline{ID: 90, SHA: "abc1234", Status: "failed", Jobs: []codehosttest.GLJob{
		{Name: "lint", Status: "failed"}, {Name: "test", Status: "success"}, {Name: "flaky", Status: "failed", AllowFailure: true},
	}})
	g.AddMergeRequest(codehosttest.GLMergeRequest{IID: 7, Title: "Fix", SHA: "abc1234", Pipeline: 90})
	mr, err := c.MergeRequest(ctx, "acme/ops/app", 7)
	if err != nil {
		t.Fatal(err)
	}
	if mr.IID != 7 || mr.Title != "Fix" || mr.State != codehost.MergeRequestOpen || mr.SHA != "abc1234" || mr.WebURL != g.MRWebURL(7) {
		t.Fatalf("MergeRequest = %+v", mr)
	}
	if p := mr.Pipeline; p == nil || p.ID != 90 || p.ProjectID != codehosttest.GLProjectID || p.Status != "failed" || p.SHA != "abc1234" {
		t.Fatalf("head pipeline = %+v", mr.Pipeline)
	}

	g.SetApprovers(7, ann, codehosttest.GLUser{ID: 8, Username: "bob"})
	us, err := c.MergeRequestApprovers(ctx, "acme/ops/app", 7)
	if err != nil || len(us) != 2 || us[0] != (codehost.GitLabUser{ID: 7, Username: "ann"}) {
		t.Fatalf("approvers = %+v, %v", us, err)
	}

	pid := strconv.Itoa(codehosttest.GLProjectID)
	p, err := c.Pipeline(ctx, pid, 90)
	if err != nil || p.Status != "failed" || p.WebURL == "" {
		t.Fatalf("Pipeline = %+v, %v", p, err)
	}
	g.PerPage = 1
	jobs, err := c.PipelineJobs(ctx, pid, 90)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, j := range jobs {
		names = append(names, j.Name)
	}
	if !slices.Equal(names, []string{"lint", "test", "flaky"}) || !jobs[2].AllowFailure {
		t.Fatalf("jobs = %+v, want every page", jobs)
	}

	g.AddMergeRequest(codehosttest.GLMergeRequest{IID: 7, Title: "Fix", State: "merged", By: ann})
	if mr, err = c.MergeRequest(ctx, "acme/ops/app", 7); err != nil || mr.State != codehost.MergeRequestMerged || mr.By.Username != "ann" || mr.Pipeline != nil {
		t.Fatalf("merged = %+v, %v", mr, err)
	}
	g.AddMergeRequest(codehosttest.GLMergeRequest{IID: 7, Title: "Fix", State: "merged", By: ann, OldMerge: true})
	if mr, err = c.MergeRequest(ctx, "acme/ops/app", 7); err != nil || mr.By.Username != "ann" {
		t.Fatalf("merged, by merged_by only = %+v, %v", mr, err)
	}
	g.AddMergeRequest(codehosttest.GLMergeRequest{IID: 7, Title: "Fix", State: "closed", By: ann})
	if mr, err = c.MergeRequest(ctx, "acme/ops/app", 7); err != nil || mr.State != codehost.MergeRequestClosed || mr.By.ID != 7 {
		t.Fatalf("closed = %+v, %v", mr, err)
	}
	g.AddMergeRequest(codehosttest.GLMergeRequest{IID: 7, Title: "Fix", State: "locked"})
	if mr, err = c.MergeRequest(ctx, "acme/ops/app", 7); err != nil || mr.State != codehost.MergeRequestOpen {
		t.Fatalf("locked = %+v, %v", mr, err)
	}
}

func TestMergeRequestMissingAndLimited(t *testing.T) {
	g := codehosttest.NewGitLab(t, "acme/ops/app", "jam-bot")
	c := mrReader(t, g)
	if _, err := c.MergeRequest(t.Context(), "acme/ops/app", 9); !errors.Is(err, codehost.ErrNoMergeRequest) {
		t.Fatalf("a missing merge request = %v, want ErrNoMergeRequest", err)
	}
	// A pipeline it can't read is its own error: the merge request still is.
	if _, err := c.Pipeline(t.Context(), "acme/ops/app", 99); !errors.Is(err, codehost.ErrNoPipeline) || errors.Is(err, codehost.ErrNoMergeRequest) {
		t.Fatalf("a missing pipeline = %v, want ErrNoPipeline only", err)
	}
	if _, err := c.MergeRequest(t.Context(), "acme/../x", 9); err == nil {
		t.Fatal("an invalid project: want an error")
	}
	g.Limited = time.Now().Add(time.Minute)
	var rl *codehost.RateLimitError
	if _, err := c.MergeRequestApprovers(t.Context(), "acme/ops/app", 9); !errors.As(err, &rl) {
		t.Fatalf("rate limited = %v, want a RateLimitError", err)
	}
}
