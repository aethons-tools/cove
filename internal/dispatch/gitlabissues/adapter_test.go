package gitlabissues_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/gitlabissues"
	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/kit"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/aethons-tools/cove/internal/ticketkey"
	"github.com/aethons-tools/cove/internal/tracker"
	"github.com/aethons-tools/cove/internal/tracker/trackertest"
	"github.com/aethons-tools/cove/internal/unitsync"
)

// recorder records each request it passes on, as "METHOD path?query".
type recorder struct {
	rt   http.RoundTripper
	mu   sync.Mutex
	reqs []string
}

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.reqs = append(r.reqs, req.Method+" "+req.URL.RequestURI())
	r.mu.Unlock()
	return r.rt.RoundTrip(req)
}

// take returns the requests recorded since the last take.
func (r *recorder) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.reqs
	r.reqs = nil
	return out
}

// adapter is the client against gl as a tracker adapter on gate, with the
// recorder its requests pass through.
func adapter(t *testing.T, gl *trackertest.GitLab, gate *tracker.Gate) (*gitlabissues.Adapter, *recorder) {
	t.Helper()
	rec := &recorder{rt: http.DefaultTransport}
	c, err := gitlabissues.NewJam(kit.GitLabTracker{URL: gl.URL(), Project: gl.Project, States: trackertest.GitHubStates()},
		trackertest.Token, &http.Client{Transport: rec})
	if err != nil {
		t.Fatalf("NewJam: %v", err)
	}
	return c.Adapter(gate), rec
}

func keys(is []tracker.Issue) []string {
	out := []string{}
	for _, i := range is {
		out = append(out, i.Key)
	}
	return out
}

var t0 = time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)

func TestAdapterChangesMapsIssues(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.AddIssue(trackertest.GLIssue{IID: 1, Title: "Fix it", Description: "Red.\nBlocked by #2", Labels: []string{"status:in-review", "class:impl"},
		CreatedAt: t0.Add(-time.Hour), UpdatedAt: t0})
	gl.AddIssue(trackertest.GLIssue{IID: 2, Title: "Base", Closed: true, ClosedAt: t0.Add(time.Minute), UpdatedAt: t0.Add(time.Minute)})
	gl.AddIssue(trackertest.GLIssue{IID: 3, Title: "Idea", Labels: []string{"bug"}, UpdatedAt: t0.Add(2 * time.Minute)})
	gl.AddIssue(trackertest.GLIssue{IID: 4, Title: "Two labels", Labels: []string{"status:blocked", "status:ready"}, UpdatedAt: t0.Add(3 * time.Minute)})
	a, _ := adapter(t, gl, nil)
	got, _, err := a.Changes(context.Background(), tracker.Cursor{})
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	want := []tracker.Issue{
		{Key: "acme/board#1", ID: "5001", Team: "acme/board", Title: "Fix it", Body: "Red.\nBlocked by #2", URL: gl.URL() + "/acme/board/-/issues/1",
			State: "status:in-review", Status: status.RoleInReview, Labels: []string{"status:in-review", "class:impl"},
			Blockers: []string{"acme/board#2"}, Created: t0.Add(-time.Hour), Updated: t0},
		{Key: "acme/board#2", ID: "5002", Team: "acme/board", Title: "Base", URL: gl.URL() + "/acme/board/-/issues/2",
			State: "closed", Status: status.RoleDone, Labels: []string{}, Updated: t0.Add(time.Minute), DoneAt: t0.Add(time.Minute)},
		{Key: "acme/board#3", ID: "5003", Team: "acme/board", Title: "Idea", URL: gl.URL() + "/acme/board/-/issues/3",
			State: "opened", Status: status.RoleUnmapped, Labels: []string{"bug"}, Updated: t0.Add(2 * time.Minute)},
		// The status labels are matched in the states' order, as the board does.
		{Key: "acme/board#4", ID: "5004", Team: "acme/board", Title: "Two labels", URL: gl.URL() + "/acme/board/-/issues/4",
			State: "status:ready", Status: status.RoleReady, Labels: []string{"status:blocked", "status:ready"}, Updated: t0.Add(3 * time.Minute)},
	}
	if len(got) != len(want) {
		t.Fatalf("Changes = %q; want %q", keys(got), keys(want))
	}
	for i := range want {
		if !equalIssue(got[i], want[i]) {
			t.Errorf("Changes[%d] = %+v\nwant %+v", i, got[i], want[i])
		}
	}
}

func equalIssue(a, b tracker.Issue) bool {
	return a.Key == b.Key && a.ID == b.ID && a.Team == b.Team && a.Title == b.Title && a.Body == b.Body && a.URL == b.URL &&
		a.State == b.State && a.Status == b.Status && slices.Equal(a.Labels, b.Labels) && slices.Equal(a.Blockers, b.Blockers) &&
		a.Held == b.Held && a.Trashed == b.Trashed && a.Priority == b.Priority &&
		a.Created.Equal(b.Created) && a.Updated.Equal(b.Updated) && a.DoneAt.Equal(b.DoneAt)
}

// The cursor is the latest update read; the next read starts there (at or
// after), and a quiet poll is one call that keeps the cursor.
func TestAdapterChangesCursor(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.AddIssue(trackertest.GLIssue{IID: 2, UpdatedAt: t0.Add(time.Minute)})
	gl.AddIssue(trackertest.GLIssue{IID: 1, UpdatedAt: t0})
	a, rec := adapter(t, gl, nil)
	ctx := context.Background()

	got, cur, err := a.Changes(ctx, tracker.Cursor{})
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if k := keys(got); !slices.Equal(k, []string{"acme/board#1", "acme/board#2"}) {
		t.Errorf("Changes = %q; want oldest update first", k)
	}
	if !cur.Updated.Equal(t0.Add(time.Minute)) {
		t.Errorf("cursor = %v; want the latest update, %v", cur.Updated, t0.Add(time.Minute))
	}
	if r := rec.take(); len(r) != 1 || r[0] != "GET /api/v4/projects/acme%2Fboard/issues?order_by=updated_at&per_page=100&sort=asc" {
		t.Errorf("requests = %q; want one listing with no updated_after", r)
	}

	got, next, err := a.Changes(ctx, cur)
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if k := keys(got); !slices.Equal(k, []string{"acme/board#2"}) || !reflect.DeepEqual(next, cur) {
		t.Errorf("Changes(cursor) = %q, %v; want the issue at the cursor again, and the same cursor", k, next)
	}
	r := rec.take()
	if len(r) != 1 || !strings.Contains(r[0], "updated_after=2026-12-10T08%3A01%3A00Z") {
		t.Errorf("requests = %q; want one listing updated after the cursor", r)
	}

	gl.AddIssue(trackertest.GLIssue{IID: 3, Title: "New", UpdatedAt: t0.Add(time.Hour)})
	got, next, err = a.Changes(ctx, cur)
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if k := keys(got); !slices.Equal(k, []string{"acme/board#2", "acme/board#3"}) || !next.Updated.Equal(t0.Add(time.Hour)) {
		t.Errorf("Changes(cursor) = %q, %v; want the new issue and its update", k, next)
	}

	quiet := tracker.Cursor{Updated: t0.Add(2 * time.Hour)}
	rec.take()
	got, next, err = a.Changes(ctx, quiet)
	if err != nil || len(got) != 0 || !reflect.DeepEqual(next, quiet) {
		t.Errorf("quiet Changes = %q, %v, %v; want nothing and the same cursor", keys(got), next, err)
	}
	if r := rec.take(); len(r) != 1 {
		t.Errorf("quiet poll made %d calls %q; want 1", len(r), r)
	}
}

// A read of more than one page moves the cursor only to the first page's
// last update, so the next call reads the later pages again.
func TestAdapterChangesPages(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.PerPage = 2
	for n := 1; n <= 5; n++ {
		gl.AddIssue(trackertest.GLIssue{IID: n, UpdatedAt: t0.Add(time.Duration(n) * time.Minute)})
	}
	a, rec := adapter(t, gl, nil)
	got, cur, err := a.Changes(context.Background(), tracker.Cursor{})
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if len(got) != 5 || !cur.Updated.Equal(t0.Add(2*time.Minute)) {
		t.Errorf("Changes = %q, %v; want every page's issues, and the first page's last update", keys(got), cur)
	}
	if r := rec.take(); len(r) != 3 || !strings.Contains(r[2], "page=3") {
		t.Errorf("requests = %q; want three pages", r)
	}
}

// An issue on the first page updated during the read moves to the end and
// shifts the later pages, so the read skips one; the cursor stops at the
// first page, so the next call reads the skipped issue.
func TestAdapterChangesShiftedPage(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.PerPage = 2
	for n := 1; n <= 5; n++ {
		gl.AddIssue(trackertest.GLIssue{IID: n, UpdatedAt: t0.Add(time.Duration(n) * time.Minute)})
	}
	a, rec := adapter(t, gl, nil)
	inner := rec.rt
	rec.rt = rtFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("page") == "2" {
			gl.AddIssue(trackertest.GLIssue{IID: 1, UpdatedAt: t0.Add(time.Hour)})
		}
		return inner.RoundTrip(r)
	})
	got, cur, err := a.Changes(context.Background(), tracker.Cursor{})
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if slices.Contains(keys(got), "acme/board#3") || !cur.Updated.Equal(t0.Add(2*time.Minute)) {
		t.Fatalf("Changes = %q, %v; want #3 skipped by the shift, and the cursor at the first page's last update", keys(got), cur)
	}
	rec.rt = inner
	got, _, err = a.Changes(context.Background(), cur)
	if err != nil || !slices.Contains(keys(got), "acme/board#3") {
		t.Errorf("Changes(cursor) = %q, %v; want the skipped #3 read", keys(got), err)
	}
}

// When the whole first page shares since's update, the cursor moves 1ms
// past since instead, so it can't stick.
func TestAdapterChangesFirstPageAtCursor(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.PerPage = 2
	for n := 1; n <= 3; n++ {
		gl.AddIssue(trackertest.GLIssue{IID: n, UpdatedAt: t0})
	}
	gl.AddIssue(trackertest.GLIssue{IID: 4, UpdatedAt: t0.Add(time.Minute)})
	gl.AddIssue(trackertest.GLIssue{IID: 5, UpdatedAt: t0.Add(2 * time.Minute)})
	a, _ := adapter(t, gl, nil)
	_, cur, err := a.Changes(context.Background(), tracker.Cursor{Updated: t0})
	if err != nil || !cur.Updated.Equal(t0.Add(time.Millisecond)) {
		t.Errorf("Changes = %v, %v; want the cursor moved 1ms past since", cur, err)
	}
}

// When the whole first page shares since's update and an issue on it is
// updated during the read, the shift skips the first issue of the second
// page, whose update is earlier than any read after since; the cursor
// moves only 1ms past since, so the next call reads the skipped issue.
func TestAdapterChangesShiftedPageAtCursor(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.PerPage = 2
	for n := 1; n <= 2; n++ {
		gl.AddIssue(trackertest.GLIssue{IID: n, UpdatedAt: t0})
	}
	gl.AddIssue(trackertest.GLIssue{IID: 3, UpdatedAt: t0.Add(time.Second)})
	gl.AddIssue(trackertest.GLIssue{IID: 4, UpdatedAt: t0.Add(time.Minute)})
	gl.AddIssue(trackertest.GLIssue{IID: 5, UpdatedAt: t0.Add(2 * time.Minute)})
	a, rec := adapter(t, gl, nil)
	inner := rec.rt
	rec.rt = rtFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("page") == "2" {
			gl.AddIssue(trackertest.GLIssue{IID: 1, UpdatedAt: t0.Add(time.Hour)})
		}
		return inner.RoundTrip(r)
	})
	got, cur, err := a.Changes(context.Background(), tracker.Cursor{Updated: t0})
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if slices.Contains(keys(got), "acme/board#3") || !cur.Updated.Equal(t0.Add(time.Millisecond)) {
		t.Fatalf("Changes = %q, %v; want #3 skipped by the shift, and the cursor 1ms past since", keys(got), cur)
	}
	rec.rt = inner
	got, _, err = a.Changes(context.Background(), cur)
	if err != nil || !slices.Contains(keys(got), "acme/board#3") {
		t.Errorf("Changes(cursor) = %q, %v; want the skipped #3 read", keys(got), err)
	}
}

// When the page cap leaves pages unread, the cursor stops at the first
// page's last update, and the next call goes on from there.
func TestAdapterChangesPageCap(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.PerPage = 2
	for n := 1; n <= 24; n++ {
		gl.AddIssue(trackertest.GLIssue{IID: n, UpdatedAt: t0.Add(time.Duration(n) * time.Minute)})
	}
	a, _ := adapter(t, gl, nil)
	got, cur, err := a.Changes(context.Background(), tracker.Cursor{})
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if len(got) != 20 || !cur.Updated.Equal(t0.Add(2*time.Minute)) {
		t.Fatalf("Changes = %d issues, %v; want the 10 pages the cap reads, the cursor at the first page's last", len(got), cur)
	}
	got, _, err = a.Changes(context.Background(), cur)
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if k := keys(got); len(k) != 20 || k[0] != "acme/board#2" || k[19] != "acme/board#21" {
		t.Errorf("Changes(cursor) = %q; want the 20 issues from #2", k)
	}
}

// When every issue the page cap reads shares since's update, the read goes
// on past the cap until an issue updated later turns up, returning every
// issue it read; the cursor moves 1ms past since, so the next call doesn't
// read the same pages again.
func TestAdapterChangesReadsPastCapAtCursor(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.PerPage = 2
	for n := 1; n <= 25; n++ {
		gl.AddIssue(trackertest.GLIssue{IID: n, UpdatedAt: t0})
	}
	for n := 26; n <= 29; n++ {
		gl.AddIssue(trackertest.GLIssue{IID: n, UpdatedAt: t0.Add(time.Duration(n) * time.Minute)})
	}
	a, rec := adapter(t, gl, nil)
	got, cur, err := a.Changes(context.Background(), tracker.Cursor{Updated: t0})
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	k := keys(got)
	if !slices.Contains(k, "acme/board#25") || !cur.Updated.Equal(t0.Add(time.Millisecond)) {
		t.Fatalf("Changes = %q, %v; want every issue at since, and the cursor 1ms past since", k, cur)
	}
	if r := rec.take(); len(r) != 13 || !strings.Contains(r[12], "page=13") {
		t.Errorf("requests = %d %q; want the read to stop at page 13, the first with a later update", len(r), r)
	}
	got, next, err := a.Changes(context.Background(), cur)
	if err != nil {
		t.Fatalf("Changes(cursor): %v", err)
	}
	if k := keys(got); !slices.Equal(k, []string{"acme/board#26", "acme/board#27", "acme/board#28", "acme/board#29"}) || !next.Updated.After(cur.Updated) {
		t.Errorf("Changes(cursor) = %q, %v; want only the later issues, and the cursor moved on", k, next)
	}
	if r := rec.take(); len(r) != 2 {
		t.Errorf("requests = %d %q; want the two pages of later issues, not the pages at since", len(r), r)
	}
}

// When every issue shares since's update and they run past the cap, the
// read goes on until the pages end, and the cursor still moves 1ms past
// since.
func TestAdapterChangesReadsPastCapToEnd(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.PerPage = 2
	for n := 1; n <= 45; n++ {
		gl.AddIssue(trackertest.GLIssue{IID: n, UpdatedAt: t0})
	}
	a, rec := adapter(t, gl, nil)
	got, cur, err := a.Changes(context.Background(), tracker.Cursor{Updated: t0})
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if len(got) != 45 || !cur.Updated.Equal(t0.Add(time.Millisecond)) {
		t.Errorf("Changes = %d issues, %v; want all 45, and the cursor 1ms past since", len(got), cur)
	}
	if r := rec.take(); len(r) != 23 {
		t.Errorf("requests = %d; want all 23 pages", len(r))
	}
}

// A blocker in another project the token can't read (403) is left out, as
// a missing one is; any other refusal still fails the read.
func TestAdapterIssuesForbidden(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.AddIssue(trackertest.GLIssue{IID: 1, Title: "Open"})
	a, rec := adapter(t, gl, nil)
	inner := rec.rt
	rec.rt = rtFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.Contains(r.URL.EscapedPath(), "secret%2Frepo"):
			return &http.Response{StatusCode: http.StatusForbidden, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"message":"403 Forbidden"}`)), Request: r}, nil
		case strings.Contains(r.URL.EscapedPath(), "broken%2Frepo"):
			return &http.Response{StatusCode: http.StatusBadGateway, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`bad gateway`)), Request: r}, nil
		}
		return inner.RoundTrip(r)
	})
	got, err := a.Issues(context.Background(), []string{"secret/repo#3", "acme/board#1"}, false)
	if err != nil || !slices.Equal(keys(got), []string{"acme/board#1"}) {
		t.Errorf("Issues = %q, %v; want the forbidden blocker left out and the rest read", keys(got), err)
	}
	if _, err := a.Issues(context.Background(), []string{"broken/repo#3", "acme/board#1"}, false); err == nil || !strings.Contains(err.Error(), "http 502") {
		t.Errorf("Issues = %v; want the 502 to fail the read", err)
	}
}

// rtFunc is a func as an http.RoundTripper.
type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A moved issue is left out, but its update still moves the cursor.
func TestAdapterChangesSkipsMoved(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.AddIssue(trackertest.GLIssue{IID: 1, UpdatedAt: t0})
	gl.AddIssue(trackertest.GLIssue{IID: 2, Closed: true, ClosedAt: t0.Add(time.Minute), UpdatedAt: t0.Add(time.Minute), MovedToID: 9001})
	a, _ := adapter(t, gl, nil)
	got, cur, err := a.Changes(context.Background(), tracker.Cursor{})
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if k := keys(got); !slices.Equal(k, []string{"acme/board#1"}) || !cur.Updated.Equal(t0.Add(time.Minute)) {
		t.Errorf("Changes = %q, %v; want the moved issue left out, and the cursor past it", k, cur)
	}
}

func TestAdapterBlockers(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.AddIssue(trackertest.GLIssue{IID: 1, Description: "Blocked by #10\nDepends on ACME/Board#11\nblocked by Other/Repo#3\n" +
		"Blocked by #1\nDepends on #10\nRelated to #12\nBlocked by #0"})
	a, _ := adapter(t, gl, nil)
	got, _, err := a.Changes(context.Background(), tracker.Cursor{})
	if err != nil || len(got) != 1 {
		t.Fatalf("Changes = %+v, %v", got, err)
	}
	want := []string{"acme/board#10", "acme/board#11", "other/repo#3"}
	if !slices.Equal(got[0].Blockers, want) {
		t.Errorf("Blockers = %q; want %q (each once, another project's kept, itself and relations dropped)", got[0].Blockers, want)
	}
	if got[0].Held {
		t.Error("Held = true; GitLab's blockers are all in the description")
	}
}

func TestAdapterSnapshot(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	gl.AddIssue(trackertest.GLIssue{IID: 1, Labels: []string{"status:ready"}, UpdatedAt: old})
	gl.AddIssue(trackertest.GLIssue{IID: 2, Labels: []string{"bug"}, UpdatedAt: t0})
	gl.AddIssue(trackertest.GLIssue{IID: 3, Closed: true, ClosedAt: t0, UpdatedAt: t0})
	gl.AddIssue(trackertest.GLIssue{IID: 4, Closed: true, ClosedAt: boardSince.Add(-time.Hour), UpdatedAt: t0})
	gl.AddIssue(trackertest.GLIssue{IID: 5, Closed: true, ClosedAt: old, UpdatedAt: old})
	gl.AddIssue(trackertest.GLIssue{IID: 6, Closed: true, ClosedAt: t0, UpdatedAt: t0, MovedToID: 9001})
	a, _ := adapter(t, gl, nil)
	got, err := a.Snapshot(context.Background(), boardSince)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	want := []string{"acme/board#1", "acme/board#2", "acme/board#3"}
	if k := keys(got); !slices.Equal(k, want) {
		t.Errorf("Snapshot = %q; want every open issue and those closed since doneSince, %q", k, want)
	}
	if got[2].Status != status.RoleDone || !got[2].DoneAt.Equal(t0) {
		t.Errorf("closed issue = %+v; want done at %v", got[2], t0)
	}
}

func TestAdapterIssues(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.AddIssue(trackertest.GLIssue{IID: 1, Title: "Open", Labels: []string{"status:in-progress"}, Description: "Blocked by #2"})
	gl.AddIssue(trackertest.GLIssue{IID: 2, Title: "Closed", Closed: true, ClosedAt: t0})
	gl.AddIssue(trackertest.GLIssue{IID: 3, Title: "Moved", Closed: true, ClosedAt: t0, MovedToID: 9001})
	a, rec := adapter(t, gl, nil)
	for _, archived := range []bool{false, true} { // GitLab archives no issues: the same either way
		got, err := a.Issues(context.Background(), []string{"acme/board#2", "ACME/Board#1", "acme/board#3", "acme/board#404", "other/repo#7", "acme/board#1"}, archived)
		if err != nil {
			t.Fatalf("Issues: %v", err)
		}
		if k := keys(got); !slices.Equal(k, []string{"acme/board#2", "acme/board#1"}) {
			t.Errorf("Issues(archived %v) = %q; want the readable ones, each once, moved and missing left out", archived, k)
		}
		if len(got) == 2 && (got[0].Status != status.RoleDone || got[1].Status != status.RoleInProgress ||
			!slices.Equal(got[1].Blockers, []string{"acme/board#2"}) || got[1].Team != "acme/board") {
			t.Errorf("Issues = %+v; want them mapped as Changes maps them", got)
		}
		want := []string{
			"GET /api/v4/projects/acme%2Fboard/issues/2",
			"GET /api/v4/projects/acme%2Fboard/issues/1",
			"GET /api/v4/projects/acme%2Fboard/issues/3",
			"GET /api/v4/projects/acme%2Fboard/issues/404",
			"GET /api/v4/projects/other%2Frepo/issues/7", // another project's, read in its own
		}
		if r := rec.take(); !slices.Equal(r, want) {
			t.Errorf("requests = %q\nwant %q", r, want)
		}
	}
	if _, err := a.Issues(context.Background(), []string{"ACME-1"}, false); !errors.Is(err, ticketkey.ErrGitLab) {
		t.Errorf("Issues(a Linear key) = %v; want ErrGitLab", err)
	}
}

func TestAdapterComments(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.AddIssue(trackertest.GLIssue{IID: 7})
	gl.AddNote(trackertest.GLNote{Issue: 7, Body: "first", Username: "alice", CreatedAt: t0})
	gl.AddNote(trackertest.GLNote{Issue: 7, Body: "added label", Username: "alice", System: true, CreatedAt: t0.Add(time.Minute)})
	gl.AddNote(trackertest.GLNote{Issue: 7, Body: "second", Username: "bob", CreatedAt: t0.Add(2 * time.Minute)})
	a, _ := adapter(t, gl, nil)
	got, err := a.Comments(context.Background(), "acme/board#7")
	if err != nil {
		t.Fatalf("Comments: %v", err)
	}
	want := []scheduler.Comment{{Author: "alice", Body: "first"}, {Author: "bob", Body: "second"}}
	if !slices.Equal(got, want) {
		t.Errorf("Comments = %+v; want %+v", got, want)
	}
	if _, err := a.Comments(context.Background(), "other/repo#7"); !errors.Is(err, ticketkey.ErrOtherRepo) {
		t.Errorf("Comments(another project's) = %v; want ErrOtherRepo", err)
	}
}

// Each move is one edit: done closes the issue, any other status swaps the
// status labels.
func TestAdapterPushMoves(t *testing.T) {
	for _, tc := range []struct {
		status status.BoardRole
		state  string
	}{
		{status.RoleReady, "ready"},
		{status.RoleInProgress, "in-progress"},
		{status.RoleInReview, "in-review"},
		{status.RoleNeedsInput, "needs-input"},
		{status.RoleBlocked, "blocked"},
		{status.RoleDone, "done"},
	} {
		gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
		gl.AddIssue(trackertest.GLIssue{IID: 7, Labels: []string{"status:ready", "class:impl"}})
		a, _ := adapter(t, gl, nil)
		if err := a.Push(context.Background(), tracker.Op{Key: "acme/board#7", Issue: "7", Status: tc.status}); err != nil {
			t.Fatalf("Push(%s): %v", tc.status, err)
		}
		if got := gl.State(7); got != tc.state {
			t.Errorf("Push(%s): state = %q; want %q", tc.status, got, tc.state)
		}
		if w := gl.Writes(); !slices.Equal(w, []string{"PUT /api/v4/projects/acme%2Fboard/issues/7"}) {
			t.Errorf("Push(%s): writes = %q; want one edit", tc.status, w)
		}
		if l := gl.Labels(7); !slices.Contains(l, "class:impl") {
			t.Errorf("Push(%s): labels = %q; want the other labels kept", tc.status, l)
		}
	}
}

func TestAdapterPushComment(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.AddIssue(trackertest.GLIssue{IID: 7, Labels: []string{"status:ready"}})
	a, _ := adapter(t, gl, nil)
	if err := a.Push(context.Background(), tracker.Op{Key: "acme/board#7", Comment: "Raise failed."}); err != nil {
		t.Fatalf("Push(comment): %v", err)
	}
	if n := gl.NotesOn(7); len(n) != 1 || n[0].Body != "Raise failed." || n[0].Username != "jam-bot" {
		t.Errorf("notes = %+v; want the comment", n)
	}
	if w := gl.Writes(); !slices.Equal(w, []string{"POST /api/v4/projects/acme%2Fboard/issues/7/notes"}) {
		t.Errorf("writes = %q; want one note", w)
	}
	if gl.State(7) != "ready" {
		t.Errorf("state = %q; a comment moves nothing", gl.State(7))
	}
}

func TestAdapterPushRefuses(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.AddIssue(trackertest.GLIssue{IID: 7})
	a, _ := adapter(t, gl, nil)
	for name, op := range map[string]tracker.Op{
		"neither":          {Key: "acme/board#7"},
		"both":             {Key: "acme/board#7", Status: status.RoleBlocked, Comment: "why"},
		"canceled":         {Key: "acme/board#7", Status: status.RoleCanceled},
		"unmapped":         {Key: "acme/board#7", Status: status.RoleUnmapped},
		"another project":  {Key: "other/repo#7", Status: status.RoleBlocked},
		"not a gitlab key": {Key: "ACME-7", Comment: "hi"},
	} {
		if err := a.Push(context.Background(), op); err == nil {
			t.Errorf("Push(%s) = nil; want an error", name)
		}
	}
	if w := gl.Writes(); len(w) != 0 {
		t.Errorf("writes = %q; want none", w)
	}
}

// A rate limit closes the connection's shared gate: the next call on it,
// whatever the client, waits rather than calling GitLab.
func TestAdapterRateLimitClosesGate(t *testing.T) {
	gl := trackertest.NewGitLab(t, "acme/board", "jam-bot")
	gl.AddIssue(trackertest.GLIssue{IID: 7})
	gl.Limited = time.Now().Add(time.Hour)
	gate := tracker.NewGate()
	a, rec := adapter(t, gl, gate)
	_, _, err := a.Changes(context.Background(), tracker.Cursor{})
	if rl, ok := errors.AsType[*tracker.RateLimitError](err); !ok || rl.Service != tracker.KindGitLab {
		t.Fatalf("Changes = %v; want a gitlab RateLimitError", err)
	}
	if time.Until(gate.Until()) < 30*time.Minute {
		t.Errorf("gate open until %v; want it closed until the reset", gate.Until())
	}
	rec.take()
	other, rec2 := adapter(t, gl, gate)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	for name, call := range map[string]func() error{
		"Push":     func() error { return other.Push(ctx, tracker.Op{Key: "acme/board#7", Status: status.RoleBlocked}) },
		"Issues":   func() error { _, err := a.Issues(ctx, []string{"acme/board#7"}, false); return err },
		"Snapshot": func() error { _, err := a.Snapshot(ctx, boardSince); return err },
		"Comments": func() error { _, err := a.Comments(ctx, "acme/board#7"); return err },
	} {
		if err := call(); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s while the gate is closed = %v; want it to wait", name, err)
		}
	}
	if r := slices.Concat(rec.take(), rec2.take()); len(r) != 0 {
		t.Errorf("requests while the gate is closed = %q; want none", r)
	}
}

// issue3s is an adapter on grp/proj over a GitLab that holds issue #3 of
// grp/proj and of grp/other, each with its own global id; grp/proj#3 is
// blocked by grp/other#3.
func issue3s(t *testing.T) *gitlabissues.Adapter {
	t.Helper()
	proj := `{"id":1003,"iid":3,"title":"Proj 3","state":"opened","description":"Blocked by grp/other#3","updated_at":"2026-12-10T08:00:00Z","labels":["status:ready"]}`
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/projects/grp%2Fproj/issues", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "["+proj+"]") })
	mux.HandleFunc("GET /api/v4/projects/grp%2Fproj/issues/3", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, proj) })
	mux.HandleFunc("GET /api/v4/projects/grp%2Fother/issues/3", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"id":2003,"iid":3,"title":"Other 3","state":"opened","updated_at":"2026-12-10T08:00:00Z","labels":[]}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c, err := gitlabissues.NewJam(kit.GitLabTracker{URL: srv.URL, Project: "grp/proj", States: trackertest.GitHubStates()}, trackertest.Token, srv.Client())
	if err != nil {
		t.Fatalf("NewJam: %v", err)
	}
	return c.Adapter(nil)
}

func TestAdapterIIDInTwoProjectsHasTwoIDs(t *testing.T) {
	got, err := issue3s(t).Issues(context.Background(), []string{"grp/proj#3", "grp/other#3"}, false)
	if err != nil {
		t.Fatalf("Issues: %v", err)
	}
	if len(got) != 2 || got[0].Key != "grp/proj#3" || got[1].Key != "grp/other#3" {
		t.Fatalf("Issues = %q; want grp/proj#3 and grp/other#3", keys(got))
	}
	if got[0].ID != "1003" || got[1].ID != "2003" {
		t.Errorf("IDs = %q, %q; want each issue's global id, so the two #3s differ", got[0].ID, got[1].ID)
	}
}

func TestAdapterCrossProjectBlockerResolvesToItsProjectsUnit(t *testing.T) {
	units := jam.NewMemUnitStore(nil, nil)
	eng := unitsync.New(unitsync.Config{
		Connection: "gitlab", Adapter: issue3s(t), Units: units, Cursors: &unitsync.MemCursors{},
		Projects: func() []unitsync.Project { return []unitsync.Project{{ID: "prj_P", Scope: "grp/proj"}} },
		Now:      func() time.Time { return t0.Add(24 * time.Hour) },
	})
	if err := eng.Import(context.Background()); err != nil {
		t.Fatalf("Import: %v", err)
	}
	proj, ok := units.UnitByRef("gitlab", "grp/proj#3")
	if !ok {
		t.Fatal("no unit for grp/proj#3")
	}
	other, ok := units.UnitByRef("gitlab", "grp/other#3")
	if !ok || other.ID == proj.ID || other.Ref.Issue != "2003" || !other.Reference {
		t.Fatalf("grp/other#3 = %+v, %v; want a reference unit of its own, with its global id", other, ok)
	}
	if !slices.Equal(proj.Blockers, []ident.ID{other.ID}) {
		t.Errorf("grp/proj#3 blockers = %v; want grp/other#3's unit %s", proj.Blockers, other.ID)
	}
}
