package gitlabissues_test

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/gitlabissues"
	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/kit"
	"github.com/aethons-tools/cove/internal/logging"
	"github.com/aethons-tools/cove/internal/ticketkey"
	"github.com/aethons-tools/cove/internal/tracker"
	"github.com/aethons-tools/cove/internal/tracker/trackertest"
)

var ready = []string{"status:ready", "dispatch:go"}

func ids(is []scheduler.Issue) []string {
	var out []string
	for _, i := range is {
		out = append(out, i.ID)
	}
	return out
}

func listReady(t *testing.T, gl *trackertest.GitLab) []scheduler.Issue {
	t.Helper()
	got, err := gl.Client(t).ListReady(context.Background())
	if err != nil {
		t.Fatalf("ListReady: %v", err)
	}
	return got
}

func TestNewJamRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		gt    kit.GitLabTracker
		token string
	}{
		"empty token":       {kit.GitLabTracker{Project: "acme/board"}, ""},
		"no project":        {kit.GitLabTracker{}, "tok"},
		"one segment":       {kit.GitLabTracker{Project: "board"}, "tok"},
		"dot segment":       {kit.GitLabTracker{Project: "acme/../board"}, "tok"},
		"not http(s)":       {kit.GitLabTracker{URL: "ftp://gl.example.com", Project: "acme/board"}, "tok"},
		"no host in url":    {kit.GitLabTracker{URL: "https://", Project: "acme/board"}, "tok"},
		"url with password": {kit.GitLabTracker{URL: "ftp://u:hunter2@gl.example.com", Project: "acme/board"}, "tok"},
		"https userinfo":    {kit.GitLabTracker{URL: "https://u:hunter2@gl.example.com", Project: "acme/board"}, "tok"},
	} {
		_, err := gitlabissues.NewJam(tc.gt, tc.token, nil)
		if err == nil {
			t.Errorf("%s: NewJam = nil error; want a refusal", name)
		} else if strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: NewJam error %q leaks the URL's password", name, err)
		}
	}
}

func TestListReadyParsesIssue(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.AddIssue(trackertest.GLIssue{IID: 42, Title: "Fix the build", Description: "It is red.",
		Labels: []string{"class:impl", "status:ready", "dispatch:go"}})
	got := listReady(t, gl)
	if len(got) != 1 {
		t.Fatalf("ListReady = %+v; want one issue", got)
	}
	want := scheduler.Issue{ID: "42", Identifier: "acme/board#42", Title: "Fix the build",
		URL: gl.URL() + "/acme/board/-/issues/42", Description: "It is red.", Class: "impl", DispatchLabeled: true}
	if got[0] != want {
		t.Fatalf("issue = %+v; want %+v", got[0], want)
	}
}

func TestListReadyFiltersLabelsAndState(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.AddIssue(trackertest.GLIssue{IID: 1, Labels: ready})
	gl.AddIssue(trackertest.GLIssue{IID: 2, Labels: []string{"status:ready"}})                      // no dispatch label
	gl.AddIssue(trackertest.GLIssue{IID: 3, Labels: []string{"status:in-progress", "dispatch:go"}}) // not ready
	gl.AddIssue(trackertest.GLIssue{IID: 4, Labels: ready, Closed: true})
	if got := ids(listReady(t, gl)); strings.Join(got, ",") != "1" {
		t.Fatalf("ListReady ids = %v; want [1]", got)
	}
}

func TestListReadyPaginates(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.PerPage = 2
	var want []string
	for n := 1; n <= 5; n++ {
		gl.AddIssue(trackertest.GLIssue{IID: n, Labels: ready})
		want = append(want, strconv.Itoa(n))
	}
	if got := ids(listReady(t, gl)); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("ListReady ids = %v; want %v (three pages)", got, want)
	}
}

func TestListReadyBlockers(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.AddIssue(trackertest.GLIssue{IID: 8, Closed: true})
	gl.AddIssue(trackertest.GLIssue{IID: 9})
	for _, i := range []trackertest.GLIssue{
		{IID: 1, Description: "Depends on #9"},                // open blocker: held
		{IID: 2, Description: "Depends on #8\nblocked by #8"}, // all closed: listed
		{IID: 3, Description: "no markers"},                   // listed
		{IID: 4, Description: "Blocked by other/proj#9"},      // cross-project: ignored
		{IID: 5, Description: "Blocked by #5"},                // self: ignored
		{IID: 6, Description: "Depends on #8, depends on #9"}, // one open: held
		{IID: 7, Description: "Depends on #77"},               // unresolvable: held
		{IID: 10, Description: "Depends on Acme/Board#8"},     // this project by path: closed, listed
		{IID: 11, Description: "Depends on Acme/Board#9"},     // this project by path, any case: open, held
	} {
		i.Labels = ready
		gl.AddIssue(i)
	}
	var logs bytes.Buffer
	lg, err := logging.New(logging.Options{Mode: logging.Unattended, Stderr: &logs})
	if err != nil {
		t.Fatalf("logging.New: %v", err)
	}
	ctx := logging.Into(context.Background(), lg)
	got, err := gl.Client(t).ListReady(ctx)
	if err != nil {
		t.Fatalf("ListReady: %v", err)
	}
	if s := strings.Join(ids(got), ","); s != "2,3,4,5,10" {
		t.Fatalf("ListReady ids = %s; want 2,3,4,5,10", s)
	}
	if !strings.Contains(logs.String(), "other/proj#9") {
		t.Fatalf("log = %q; want the cross-project reference noted", logs.String())
	}
}

func TestNestedGroupProjectIsEscaped(t *testing.T) {
	// The fake routes only /projects/acme%2Fsub%2Fboard/…; an unescaped path 404s.
	gl := trackertest.NewGitLab(t, "acme/sub/board", "jam-bot")
	gl.AddIssue(trackertest.GLIssue{IID: 1, Labels: ready, Description: "Depends on #2"})
	gl.AddIssue(trackertest.GLIssue{IID: 2, Closed: true})
	gl.AddNote(trackertest.GLNote{Issue: 1, Body: "hi", Username: "brent"})
	c := gl.Client(t)
	got, err := c.ListReady(context.Background())
	if err != nil || len(got) != 1 || got[0].Identifier != "acme/sub/board#1" {
		t.Fatalf("ListReady = %+v, %v; want acme/sub/board#1", got, err)
	}
	if cs, err := c.Comments(context.Background(), "1"); err != nil || len(cs) != 1 {
		t.Fatalf("Comments = %+v, %v; want one", cs, err)
	}
	if id, err := c.IssueByIdentifier(context.Background(), "Acme/Sub/Board#1"); err != nil || id != "1" {
		t.Fatalf("IssueByIdentifier = %q, %v; want 1", id, err)
	}
}

func TestCommentsSkipsSystemNotes(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.PerPage = 1
	gl.AddIssue(trackertest.GLIssue{IID: 1})
	gl.AddNote(trackertest.GLNote{Issue: 1, Body: "first", Username: "brent"})
	gl.AddNote(trackertest.GLNote{Issue: 1, Body: "added ~status:ready label", Username: "brent", System: true})
	gl.AddNote(trackertest.GLNote{Issue: 1, Body: "second", Username: "jam-bot"})
	gl.AddNote(trackertest.GLNote{Issue: 2, Body: "elsewhere", Username: "brent"})
	got, err := gl.Client(t).Comments(context.Background(), "1")
	if err != nil {
		t.Fatalf("Comments: %v", err)
	}
	want := []scheduler.Comment{{Author: "brent", Body: "first"}, {Author: "jam-bot", Body: "second"}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("Comments = %+v; want %+v", got, want)
	}
}

func TestIssueByIdentifier(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.AddIssue(trackertest.GLIssue{IID: 7})
	c := gl.Client(t)
	ctx := context.Background()
	if id, err := c.IssueByIdentifier(ctx, "acme/board#7"); err != nil || id != "7" {
		t.Fatalf("same project: %q, %v; want 7", id, err)
	}
	if _, err := c.IssueByIdentifier(ctx, "acme/other#7"); !errors.Is(err, ticketkey.ErrOtherRepo) {
		t.Fatalf("other project: err = %v; want ErrOtherRepo", err)
	}
	if _, err := c.IssueByIdentifier(ctx, "acme/board#8"); err == nil {
		t.Fatal("missing issue: want an error")
	}
	if _, err := c.IssueByIdentifier(ctx, "ACME-1"); !errors.Is(err, ticketkey.ErrGitLab) {
		t.Fatalf("malformed key: err = %v; want ErrGitLab", err)
	}
}

func TestViewer(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	if got, err := gl.Client(t).Viewer(context.Background()); err != nil || got != "jam-bot" {
		t.Fatalf("Viewer = %q, %v; want jam-bot", got, err)
	}
}

func TestRateLimitIsRateLimitError(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.Limited = time.Now().Add(time.Hour)
	c := gl.Client(t)
	ctx := context.Background()
	calls := map[string]func() error{
		"ListReady":         func() error { _, err := c.ListReady(ctx); return err },
		"Comments":          func() error { _, err := c.Comments(ctx, "1"); return err },
		"IssueByIdentifier": func() error { _, err := c.IssueByIdentifier(ctx, "acme/board#1"); return err },
		"Viewer":            func() error { _, err := c.Viewer(ctx); return err },
		"Transition":        func() error { return c.Transition(ctx, "1", scheduler.RoleInReview) },
		"Transition(Done)":  func() error { return c.Transition(ctx, "1", scheduler.RoleDone) },
		"PostComment":       func() error { return c.PostComment(ctx, "1", "hi") },
		"CommentFeed":       func() error { _, err := c.CommentFeed(ctx, time.Now(), 100); return err },
	}
	for name, call := range calls {
		var rl *tracker.RateLimitError
		if err := call(); !errors.As(err, &rl) || rl.Service != tracker.KindGitLab || rl.RetryAfter < 59*time.Minute {
			t.Errorf("%s: err = %v; want a gitlab RateLimitError of about an hour", name, err)
		}
	}
}
