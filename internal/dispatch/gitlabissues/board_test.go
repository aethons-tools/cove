package gitlabissues_test

import (
	"bytes"
	"context"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/gitlabissues"
	"github.com/aethons-tools/cove/internal/kit"
	"github.com/aethons-tools/cove/internal/logging"
	"github.com/aethons-tools/cove/internal/tracker"
	"github.com/aethons-tools/cove/internal/tracker/trackertest"
)

var boardSince = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

func listBoard(t *testing.T, gl *trackertest.GitLab) map[string]tracker.BoardIssue {
	t.Helper()
	got, err := gl.Client(t).ListBoard(context.Background(), boardSince)
	if err != nil {
		t.Fatalf("ListBoard: %v", err)
	}
	byKey := map[string]tracker.BoardIssue{}
	for _, i := range got {
		byKey[i.Identifier] = i
	}
	if len(byKey) != len(got) {
		t.Fatalf("ListBoard = %+v; an issue is listed twice", got)
	}
	return byKey
}

func TestListBoardRoles(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	recent := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	gl.AddIssue(trackertest.GLIssue{IID: 1, Title: "Old", UpdatedAt: old, Labels: []string{"status:ready", "page:arch/book-build"}})
	gl.AddIssue(trackertest.GLIssue{IID: 2, Title: "Idea", UpdatedAt: recent, Labels: []string{"bug"}})
	gl.AddIssue(trackertest.GLIssue{IID: 4, Title: "Shipped", Closed: true, ClosedAt: recent, UpdatedAt: recent})
	gl.AddIssue(trackertest.GLIssue{IID: 5, Title: "Long done", Closed: true, ClosedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), UpdatedAt: recent})
	gl.AddIssue(trackertest.GLIssue{IID: 6, Title: "Done long ago", Closed: true, ClosedAt: old, UpdatedAt: old})
	got := listBoard(t, gl)

	want := map[string]struct {
		role  tracker.BoardRole
		state string
	}{
		"acme/board#1": {tracker.RoleReady, "status:ready"}, // updated before doneSince, still listed
		"acme/board#2": {tracker.RoleUnmapped, "opened"},
		"acme/board#4": {tracker.RoleDone, "closed"},
	}
	if len(got) != len(want) {
		t.Fatalf("ListBoard = %v; want only %v", slices.Sorted(maps.Keys(got)), want)
	}
	for k, w := range want {
		if i := got[k]; i.Role != w.role || i.State != w.state || i.Team != "acme/board" {
			t.Errorf("%s = role %q, state %q, team %q; want %q, %q, acme/board", k, i.Role, i.State, i.Team, w.role, w.state)
		}
	}
	if done := got["acme/board#4"]; !done.DoneAt.Equal(recent) {
		t.Errorf("#4 DoneAt = %v; want its closed_at", done.DoneAt)
	}
	if !got["acme/board#1"].DoneAt.IsZero() {
		t.Errorf("#1 DoneAt = %v; want zero on an open issue", got["acme/board#1"].DoneAt)
	}
	if l := got["acme/board#1"].Labels; !slices.Equal(l, []string{"status:ready", "page:arch/book-build"}) {
		t.Errorf("#1 Labels = %q; want every label", l)
	}
}

func TestListBoardBlockers(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.AddIssue(trackertest.GLIssue{IID: 1, Title: "Waits", Labels: []string{"status:ready"},
		Description: "Blocked by #10\nDepends on acme/board#11\nBlocked by #404\nBlocked by other/repo#3\nRelated to #12"})
	gl.AddIssue(trackertest.GLIssue{IID: 10, Title: "Base", Closed: true})
	gl.AddIssue(trackertest.GLIssue{IID: 11, Title: "Other", Labels: []string{"status:in-review"}})
	bs := listBoard(t, gl)["acme/board#1"].Blockers
	want := []tracker.BoardBlocker{
		{Identifier: "acme/board#10", Title: "Base", URL: gl.URL() + "/acme/board/-/issues/10", State: "closed", Team: "acme/board", Satisfied: true},
		{Identifier: "acme/board#11", Title: "Other", URL: gl.URL() + "/acme/board/-/issues/11", State: "status:in-review", Team: "acme/board"},
		{Identifier: "acme/board#404", State: "unknown"},
	}
	if !slices.Equal(bs, want) {
		t.Errorf("Blockers = %+v\nwant %+v", bs, want)
	}
}

func TestListBoardPages(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.PerPage = 2
	for n := 1; n <= 5; n++ {
		gl.AddIssue(trackertest.GLIssue{IID: n, Title: "T"})
	}
	if got := listBoard(t, gl); len(got) != 5 {
		t.Errorf("ListBoard = %v; want every page's issues", slices.Sorted(maps.Keys(got)))
	}
}

// countingTransport counts the single-issue GETs it passes on.
type countingTransport struct {
	rt   http.RoundTripper
	gets []string
}

func (c *countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == http.MethodGet && !strings.HasSuffix(r.URL.Path, "/issues") {
		c.gets = append(c.gets, r.URL.Path)
	}
	return c.rt.RoundTrip(r)
}

func TestListBoardBlockersFromListing(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.AddIssue(trackertest.GLIssue{IID: 1, Title: "Waits", Description: "Blocked by #2\nBlocked by #3"})
	gl.AddIssue(trackertest.GLIssue{IID: 2, Title: "Open one", Labels: []string{"status:in-progress"}})
	gl.AddIssue(trackertest.GLIssue{IID: 3, Title: "Closed one", Closed: true, ClosedAt: boardSince.Add(time.Hour), UpdatedAt: boardSince.Add(time.Hour)})
	ct := &countingTransport{rt: http.DefaultTransport}
	c, err := gitlabissues.NewJam(kit.GitLabTracker{URL: gl.URL(), Project: gl.Project, States: trackertest.GitHubStates()},
		trackertest.Token, &http.Client{Transport: ct})
	if err != nil {
		t.Fatalf("NewJam: %v", err)
	}
	got, err := c.ListBoard(context.Background(), boardSince)
	if err != nil {
		t.Fatalf("ListBoard: %v", err)
	}
	if len(ct.gets) != 0 {
		t.Errorf("read %q; want every blocker taken from the listing", ct.gets)
	}
	var bs []tracker.BoardBlocker
	for _, i := range got {
		if i.Identifier == "acme/board#1" {
			bs = i.Blockers
		}
	}
	want := []tracker.BoardBlocker{
		{Identifier: "acme/board#2", Title: "Open one", URL: gl.URL() + "/acme/board/-/issues/2", State: "status:in-progress", Team: "acme/board"},
		{Identifier: "acme/board#3", Title: "Closed one", URL: gl.URL() + "/acme/board/-/issues/3", State: "closed", Team: "acme/board", Satisfied: true},
	}
	if !slices.Equal(bs, want) {
		t.Errorf("Blockers = %+v\nwant %+v", bs, want)
	}
}

func TestListBoardPageCap(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.PerPage = 1
	for n := 1; n <= 11; n++ {
		gl.AddIssue(trackertest.GLIssue{IID: n, Title: "T"})
	}
	var logged bytes.Buffer
	lg, err := logging.New(logging.Options{Mode: logging.Unattended, Stderr: &logged})
	if err != nil {
		t.Fatalf("logging.New: %v", err)
	}
	got, err := gl.Client(t).ListBoard(logging.Into(context.Background(), lg), boardSince)
	if err != nil {
		t.Fatalf("ListBoard: %v", err)
	}
	if len(got) != 10 {
		t.Errorf("ListBoard = %d issues; want the 10 pages the cap reads", len(got))
	}
	if !strings.Contains(logged.String(), "page cap") {
		t.Errorf("log = %q; want the page-cap warning", logged.String())
	}
}
