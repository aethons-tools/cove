package gitlabissues_test

import (
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/gitlabissues"
	"github.com/aethons-tools/cove/internal/tracker"
	"github.com/aethons-tools/cove/internal/tracker/trackertest"
)

func mrReader(t *testing.T, g *trackertest.GitLab) *gitlabissues.Client {
	t.Helper()
	c, err := gitlabissues.NewReader(g.URL(), trackertest.Token, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestNewReader(t *testing.T) {
	if _, err := gitlabissues.NewReader("https://gitlab.example.com", "", nil); err == nil {
		t.Error("an empty token: want an error")
	}
	if _, err := gitlabissues.NewReader("https://user:pw@gitlab.example.com", "tok", nil); err == nil {
		t.Error("a URL with credentials: want an error")
	}
	c, err := gitlabissues.NewReader("https://gitlab.example.com/sub/", "tok", nil)
	if err != nil || c.WebURL() != "https://gitlab.example.com/sub" {
		t.Fatalf("WebURL = %q, %v", c.WebURL(), err)
	}
}

// A merge request, open, merged and closed, with its head pipeline; its
// approvers; and a pipeline and its jobs, by the project's numeric id.
func TestMergeRequests(t *testing.T) {
	g := trackertest.NewGitLab(t, "acme/ops/app", "jam-bot")
	c := mrReader(t, g)
	ctx := t.Context()
	ann := trackertest.GLUser{ID: 7, Username: "ann"}
	g.SetPipeline(trackertest.GLPipeline{ID: 90, SHA: "abc1234", Status: "failed", Jobs: []trackertest.GLJob{
		{Name: "lint", Status: "failed"}, {Name: "test", Status: "success"}, {Name: "flaky", Status: "failed", AllowFailure: true},
	}})
	g.AddMergeRequest(trackertest.GLMergeRequest{IID: 7, Title: "Fix", SHA: "abc1234", Pipeline: 90})
	mr, err := c.MergeRequest(ctx, "acme/ops/app", 7)
	if err != nil {
		t.Fatal(err)
	}
	if mr.IID != 7 || mr.Title != "Fix" || mr.State != gitlabissues.MergeRequestOpen || mr.SHA != "abc1234" || mr.WebURL != g.MRWebURL(7) {
		t.Fatalf("MergeRequest = %+v", mr)
	}
	if p := mr.Pipeline; p == nil || p.ID != 90 || p.ProjectID != trackertest.GLProjectID || p.Status != "failed" || p.SHA != "abc1234" {
		t.Fatalf("head pipeline = %+v", mr.Pipeline)
	}

	g.SetApprovers(7, ann, trackertest.GLUser{ID: 8, Username: "bob"})
	us, err := c.MergeRequestApprovers(ctx, "acme/ops/app", 7)
	if err != nil || len(us) != 2 || us[0] != (gitlabissues.User{ID: 7, Username: "ann"}) {
		t.Fatalf("approvers = %+v, %v", us, err)
	}

	pid := strconv.Itoa(trackertest.GLProjectID)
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

	g.AddMergeRequest(trackertest.GLMergeRequest{IID: 7, Title: "Fix", State: "merged", By: ann})
	if mr, err = c.MergeRequest(ctx, "acme/ops/app", 7); err != nil || mr.State != gitlabissues.MergeRequestMerged || mr.By.Username != "ann" || mr.Pipeline != nil {
		t.Fatalf("merged = %+v, %v", mr, err)
	}
	g.AddMergeRequest(trackertest.GLMergeRequest{IID: 7, Title: "Fix", State: "merged", By: ann, OldMerge: true})
	if mr, err = c.MergeRequest(ctx, "acme/ops/app", 7); err != nil || mr.By.Username != "ann" {
		t.Fatalf("merged, by merged_by only = %+v, %v", mr, err)
	}
	g.AddMergeRequest(trackertest.GLMergeRequest{IID: 7, Title: "Fix", State: "closed", By: ann})
	if mr, err = c.MergeRequest(ctx, "acme/ops/app", 7); err != nil || mr.State != gitlabissues.MergeRequestClosed || mr.By.ID != 7 {
		t.Fatalf("closed = %+v, %v", mr, err)
	}
	g.AddMergeRequest(trackertest.GLMergeRequest{IID: 7, Title: "Fix", State: "locked"})
	if mr, err = c.MergeRequest(ctx, "acme/ops/app", 7); err != nil || mr.State != gitlabissues.MergeRequestOpen {
		t.Fatalf("locked = %+v, %v", mr, err)
	}
}

func TestMergeRequestMissingAndLimited(t *testing.T) {
	g := trackertest.NewGitLab(t, "acme/ops/app", "jam-bot")
	c := mrReader(t, g)
	if _, err := c.MergeRequest(t.Context(), "acme/ops/app", 9); !errors.Is(err, gitlabissues.ErrNoMergeRequest) {
		t.Fatalf("a missing merge request = %v, want ErrNoMergeRequest", err)
	}
	// A pipeline it can't read is its own error: the merge request still is.
	if _, err := c.Pipeline(t.Context(), "acme/ops/app", 99); !errors.Is(err, gitlabissues.ErrNoPipeline) || errors.Is(err, gitlabissues.ErrNoMergeRequest) {
		t.Fatalf("a missing pipeline = %v, want ErrNoPipeline only", err)
	}
	if _, err := c.MergeRequest(t.Context(), "acme/../x", 9); err == nil {
		t.Fatal("an invalid project: want an error")
	}
	g.Limited = time.Now().Add(time.Minute)
	var rl *tracker.RateLimitError
	if _, err := c.MergeRequestApprovers(t.Context(), "acme/ops/app", 9); !errors.As(err, &rl) {
		t.Fatalf("rate limited = %v, want a RateLimitError", err)
	}
}
