package githubissues

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/aethons-tools/cove/internal/ticketkey"
	"github.com/aethons-tools/cove/internal/tracker"
	"github.com/aethons-tools/cove/internal/unitsync"
)

var changesFrom = time.Date(2026, 12, 9, 12, 0, 0, 500_000_000, time.UTC)

func byKey(t *testing.T, got []tracker.Issue) map[string]tracker.Issue {
	t.Helper()
	m := map[string]tracker.Issue{}
	for _, i := range got {
		if _, dup := m[i.Key]; dup {
			t.Fatalf("issue %s returned twice", i.Key)
		}
		m[i.Key] = i
	}
	return m
}

func TestChangesPagesFromTheCursorAndSkipsPullRequests(t *testing.T) {
	var calls int
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/board/issues", func(w http.ResponseWriter, r *http.Request) {
		calls++
		q := r.URL.Query()
		want := "direction=asc&per_page=100&since=2026-12-09T12%3A00%3A00Z&sort=updated&state=all"
		if q.Get("page") == "" && r.URL.RawQuery != want {
			t.Errorf("first page query = %s; want %s", r.URL.RawQuery, want)
		}
		switch q.Get("page") {
		case "":
			w.Header().Set("Link", `<https://api.github.com/repos/acme/board/issues?page=2>; rel="next"`)
			io.WriteString(w, `[
			 {"number":1,"title":"One","state":"open","updated_at":"2026-12-09T12:00:00Z","labels":[{"name":"status:ready"}]},
			 {"number":2,"title":"PR","state":"open","updated_at":"2026-12-09T13:00:00Z","pull_request":{}}]`)
		case "2":
			io.WriteString(w, `[
			 {"number":3,"title":"Three","state":"open","updated_at":"2026-12-09T12:30:00Z"},
			 {"number":4,"title":"Late PR","state":"closed","updated_at":"2026-12-09T14:00:00Z","pull_request":{}}]`)
		default:
			t.Errorf("unexpected page %q", q.Get("page"))
		}
	})
	got, next, err := newJamClient(t, mux).Changes(context.Background(), tracker.Cursor{Updated: changesFrom})
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if calls != 2 {
		t.Errorf("calls = %d; want 2 pages", calls)
	}
	keys := []string{}
	for _, i := range got {
		keys = append(keys, i.Key)
	}
	if !slices.Equal(keys, []string{"acme/board#1", "acme/board#3"}) {
		t.Errorf("keys = %v; want #1 and #3, pull requests skipped", keys)
	}
	if want := time.Date(2026, 12, 9, 14, 0, 0, 0, time.UTC); !next.Updated.Equal(want) {
		t.Errorf("next = %v; want %v, the latest updated read (pull requests included)", next.Updated, want)
	}
}

func TestChangesQuietPollIsOneCallAndKeepsTheCursor(t *testing.T) {
	var calls int
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/board/issues", func(w http.ResponseWriter, r *http.Request) {
		calls++
		io.WriteString(w, `[]`)
	})
	_, next, err := newJamClient(t, mux).Changes(context.Background(), tracker.Cursor{Updated: changesFrom})
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if calls != 1 || !next.Updated.Equal(changesFrom) {
		t.Errorf("calls = %d, next = %v; want 1 call and the cursor kept", calls, next.Updated)
	}
}

func TestChangesFromTheStartAsksNoSince(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/board/issues", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("since") {
			t.Errorf("zero cursor asks since=%s", r.URL.Query().Get("since"))
		}
		io.WriteString(w, `[{"number":1,"state":"open","updated_at":"2026-01-01T00:00:00Z"}]`)
	})
	_, next, err := newJamClient(t, mux).Changes(context.Background(), tracker.Cursor{})
	if err != nil || !next.Updated.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("Changes = %v, %v", next, err)
	}
}

func TestChangesStopsAtThePageCap(t *testing.T) {
	var calls int
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/board/issues", func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Link", fmt.Sprintf(`<https://api.github.com/repos/acme/board/issues?page=%d>; rel="next"`, calls+1))
		fmt.Fprintf(w, `[{"number":%d,"state":"open","updated_at":"2026-12-10T00:%02d:00Z"}]`, calls, calls)
	})
	got, next, err := newJamClient(t, mux).Changes(context.Background(), tracker.Cursor{Updated: changesFrom})
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if calls != maxFeedPages || len(got) != maxFeedPages {
		t.Errorf("calls = %d, issues = %d; want %d each", calls, len(got), maxFeedPages)
	}
	if want := time.Date(2026, 12, 10, 0, maxFeedPages, 0, 0, time.UTC); !next.Updated.Equal(want) {
		t.Errorf("next = %v; want %v, so the next read carries on", next.Updated, want)
	}
}

func TestChangesErrorKeepsTheCursor(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/board/issues", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	since := tracker.Cursor{Updated: changesFrom}
	got, next, err := newJamClient(t, mux).Changes(context.Background(), since)
	if err == nil || got != nil || !reflect.DeepEqual(next, since) {
		t.Errorf("Changes = %v, %v, %v; want an error and the cursor kept", got, next, err)
	}
}

func TestChangesMapsStatusAndBlockers(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/board/issues", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `[
		 {"number":1,"node_id":"I_kwDOA1","title":"Ready","body":"Blocked by #7 and depends on #8.\nDepends on other/repo#9. Blocked by #1.","state":"open",
		  "html_url":"https://github.com/acme/board/issues/1","created_at":"2026-12-01T00:00:00Z","updated_at":"2026-12-10T00:00:00Z",
		  "labels":[{"name":"dispatch:go"},{"name":"status:ready"}]},
		 {"number":2,"state":"open","labels":[{"name":"status:in-progress"}]},
		 {"number":3,"state":"open","labels":[{"name":"status:in-review"}]},
		 {"number":4,"state":"open","labels":[{"name":"status:needs-input"}]},
		 {"number":5,"state":"open","labels":[{"name":"status:blocked"}]},
		 {"number":6,"state":"open","labels":[{"name":"bug"}]},
		 {"number":7,"state":"closed","state_reason":"completed","closed_at":"2026-12-10T01:00:00Z"},
		 {"number":8,"state":"closed","state_reason":"not_planned","closed_at":"2026-12-10T02:00:00Z"}]`)
	})
	got, _, err := newJamClient(t, mux).Changes(context.Background(), tracker.Cursor{})
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	m := byKey(t, got)
	for n, want := range map[int]struct {
		status status.BoardRole
		state  string
	}{
		1: {status.RoleReady, "status:ready"}, 2: {status.RoleInProgress, "status:in-progress"},
		3: {status.RoleInReview, "status:in-review"}, 4: {status.RoleNeedsInput, "status:needs-input"},
		5: {status.RoleBlocked, "status:blocked"}, 6: {status.RoleUnmapped, "open"},
		7: {status.RoleDone, "closed"}, 8: {status.RoleCanceled, "closed"},
	} {
		i := m[ticketkey.GitHub("acme/board", n)]
		if i.Status != want.status || i.State != want.state {
			t.Errorf("#%d = %s (%q); want %s (%q)", n, i.Status, i.State, want.status, want.state)
		}
	}
	one := m["acme/board#1"]
	if one.ID != "I_kwDOA1" || one.Team != "acme/board" || one.Title != "Ready" || one.URL != "https://github.com/acme/board/issues/1" ||
		!one.Created.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) || !one.Updated.Equal(time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)) ||
		!slices.Equal(one.Labels, []string{"dispatch:go", "status:ready"}) || one.Held || one.Priority != 0 || !one.DoneAt.IsZero() {
		t.Errorf("#1 = %+v", one)
	}
	if want := []string{"acme/board#7", "acme/board#8"}; !slices.Equal(one.Blockers, want) {
		t.Errorf("#1 blockers = %v; want %v (same repo, no self-reference)", one.Blockers, want)
	}
	if done := m["acme/board#7"]; !done.DoneAt.Equal(time.Date(2026, 12, 10, 1, 0, 0, 0, time.UTC)) {
		t.Errorf("#7 DoneAt = %v; want its closed_at", done.DoneAt)
	}
	if canceled := m["acme/board#8"]; !canceled.DoneAt.IsZero() {
		t.Errorf("#8 DoneAt = %v; a canceled issue isn't done", canceled.DoneAt)
	}
}

func TestChangesReadsTheSubIssueParent(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/board/issues", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `[
		 {"number":1,"state":"open","parent_issue_url":"https://api.github.com/repos/acme/board/issues/9"},
		 {"number":2,"state":"open","parent_issue_url":"https://api.github.com/repos/Other/Repo/issues/4"},
		 {"number":3,"state":"open"},
		 {"number":4,"state":"open","parent_issue_url":"https://example.com/repos/acme/board/issues/9"},
		 {"number":5,"state":"open","repository_url":"https://ghe.example.com/api/v3/repos/acme/board",
		  "parent_issue_url":"https://ghe.example.com/api/v3/repos/acme/board/issues/9"},
		 {"number":6,"state":"open","repository_url":"https://ghe.example.com/api/v3/repos/acme/board",
		  "parent_issue_url":"https://api.github.com/repos/acme/board/issues/9"},
		 {"number":7,"state":"open","repository_url":"https://ghe.example.com/api/v3/repos/repos/board",
		  "parent_issue_url":"https://ghe.example.com/api/v3/repos/repos/board/issues/9"}]`)
	})
	got, _, err := newJamClient(t, mux).Changes(context.Background(), tracker.Cursor{})
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	m := byKey(t, got)
	for key, want := range map[string]string{
		"acme/board#1": "acme/board#9", "acme/board#2": "other/repo#4", // the parent's repo, whichever holds it
		"acme/board#3": "", "acme/board#4": "", // none, and a URL that isn't GitHub's API
		"acme/board#5":  "acme/board#9",  // GitHub Enterprise: the API root its repository_url names
		"acme/board#6":  "",              // a parent under another API root
		"repos/board#7": "repos/board#9", // an owner named repos
	} {
		if p := m[key].Parent; p != want {
			t.Errorf("%s parent = %q; want %q", key, p, want)
		}
	}
}

func TestSnapshotListsOpenAndRecentlyClosed(t *testing.T) {
	doneSince := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/board/issues", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch q.Get("state") {
		case "open":
			if q.Has("since") {
				t.Errorf("open list asks since")
			}
			io.WriteString(w, `[{"number":1,"state":"open","updated_at":"2026-01-01T00:00:00Z"},{"number":2,"state":"open","pull_request":{}}]`)
		case "closed":
			if q.Get("sort") != "updated" || q.Get("since") != "2026-12-09T12:00:00Z" || q.Get("per_page") != "100" {
				t.Errorf("closed list query = %s", r.URL.RawQuery)
			}
			io.WriteString(w, `[
			 {"number":3,"state":"closed","state_reason":"completed","closed_at":"2026-12-10T00:00:00Z"},
			 {"number":4,"state":"closed","state_reason":"not_planned","closed_at":"2026-12-10T00:00:00Z"},
			 {"number":5,"state":"closed","state_reason":"completed","closed_at":"2026-12-01T00:00:00Z","updated_at":"2026-12-10T00:00:00Z"}]`)
		default:
			t.Errorf("state = %q", q.Get("state"))
		}
	})
	got, err := newJamClient(t, mux).Snapshot(context.Background(), doneSince)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	m := byKey(t, got)
	if len(m) != 3 || m["acme/board#1"].Status != status.RoleUnmapped || m["acme/board#3"].Status != status.RoleDone ||
		m["acme/board#4"].Status != status.RoleCanceled {
		t.Errorf("Snapshot = %+v; want #1 open, #3 done, #4 canceled (no PR, nothing closed before doneSince)", got)
	}
}

func TestIssuesReadsMovedTrashedAndMissing(t *testing.T) {
	var archivedAsked bool
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/board/issues/{n}", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("archived") {
			archivedAsked = true
		}
		switch r.PathValue("n") {
		case "1":
			io.WriteString(w, `{"number":1,"title":"Here","state":"open","body":"Depends on #2","repository_url":"https://api.github.com/repos/acme/board","labels":[{"name":"status:blocked"}]}`)
		case "5": // transferred: GitHub redirects to the issue's new home
			http.Redirect(w, r, "https://api.github.com/repositories/42/issues/17", http.StatusMovedPermanently)
		case "6":
			w.WriteHeader(http.StatusGone)
			io.WriteString(w, `{"message":"This issue was deleted"}`)
		case "8":
			io.WriteString(w, `{"number":8,"state":"open","pull_request":{}}`)
		case "10": // SAML enforcement, or no access
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"message":"Resource protected by organization SAML enforcement."}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	mux.HandleFunc("GET /repositories/42/issues/17", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("redirected read lost its token")
		}
		io.WriteString(w, `{"number":17,"node_id":"I_kwDOB17","title":"Moved","state":"closed","state_reason":"completed","body":"Blocked by #3","repository_url":"https://api.github.com/repos/Acme/Elsewhere"}`)
	})
	mux.HandleFunc("GET /repos/off/repo/issues/1", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusGone)
		io.WriteString(w, `{"message":"Issues are disabled for this repo"}`)
	})
	mux.HandleFunc("GET /repos/other/repo/issues/9", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"number":9,"title":"Other","state":"open","repository_url":"https://api.github.com/repos/other/repo"}`)
	})
	keys := []string{"acme/board#1", "Acme/Board#5", "acme/board#6", "acme/board#7", "acme/board#8", "other/repo#9", "AET-1", "acme/board#10", "off/repo#1"}
	got, err := newJamClient(t, mux).Issues(context.Background(), keys, true)
	if err != nil {
		t.Fatalf("Issues: %v", err)
	}
	if archivedAsked {
		t.Errorf("archived reached GitHub, which archives no issues")
	}
	m := byKey(t, got)
	if len(m) != 4 {
		t.Errorf("Issues = %+v; want #1, the moved #5, the deleted #6 and other/repo#9 (404, 403, issues turned off, PR and a Linear key left out)", got)
	}
	if one := m["acme/board#1"]; one.Status != status.RoleBlocked || !slices.Equal(one.Blockers, []string{"acme/board#2"}) || one.Trashed {
		t.Errorf("#1 = %+v", one)
	}
	moved := m["acme/elsewhere#17"]
	if moved.ID != "I_kwDOB17" || moved.Team != "acme/elsewhere" || moved.Status != status.RoleDone ||
		!slices.Equal(moved.PreviousKeys, []string{"acme/board#5"}) || !slices.Equal(moved.Blockers, []string{"acme/elsewhere#3"}) {
		t.Errorf("moved = %+v; want its key in acme/elsewhere, the old key in PreviousKeys, blockers in its repo", moved)
	}
	if gone := m["acme/board#6"]; !gone.Trashed || gone.ID != "" {
		t.Errorf("#6 = %+v; want Trashed, with no ID: GitHub doesn't say a deleted issue's node id", gone)
	}
	if other := m["other/repo#9"]; other.Team != "other/repo" || other.PreviousKeys != nil {
		t.Errorf("other/repo#9 = %+v", other)
	}
}

func TestIssuesFailsOnAServerError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/board/issues/{n}", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	})
	if _, err := newJamClient(t, mux).Issues(context.Background(), []string{"acme/board#1"}, false); err == nil {
		t.Error("Issues on a 502 = nil error")
	}
}

func TestCommentsTakesAKeyOrANumber(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/board/issues/4/comments", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `[{"body":"hi","user":{"login":"ann"}}]`)
	})
	c := newJamClient(t, mux)
	for _, id := range []string{"acme/board#4", "Acme/Board#4", "4"} {
		got, err := c.Comments(context.Background(), id)
		if err != nil || len(got) != 1 || got[0].Author != "ann" || got[0].Body != "hi" {
			t.Errorf("Comments(%q) = %+v, %v", id, got, err)
		}
	}
	if _, err := c.Comments(context.Background(), "other/repo#4"); !errors.Is(err, ticketkey.ErrOtherRepo) {
		t.Errorf("Comments(other repo) = %v; want ErrOtherRepo", err)
	}
	if _, err := c.Comments(context.Background(), "AET-4"); err == nil {
		t.Error("Comments(Linear key) = nil error")
	}
}

// pushRecorder is a GitHub that records each write as "METHOD path body".
func pushRecorder(t *testing.T) (*Client, func() []string) {
	var mu sync.Mutex
	var calls []string
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+string(body)))
		mu.Unlock()
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/comments"):
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNotFound) // the label isn't on the issue
		}
		io.WriteString(w, `{}`)
	})
	return newJamClient(t, h), func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := calls
		calls = nil
		return out
	}
}

func TestPushMoves(t *testing.T) {
	c, calls := pushRecorder(t)
	for _, tc := range []struct {
		status status.BoardRole
		label  string
	}{
		{status.RoleReady, "status:ready"}, {status.RoleInProgress, "status:in-progress"},
		{status.RoleInReview, "status:in-review"}, {status.RoleNeedsInput, "status:needs-input"},
		{status.RoleBlocked, "status:blocked"},
	} {
		if err := c.Push(context.Background(), tracker.Op{Key: "acme/board#4", Status: tc.status}); err != nil {
			t.Fatalf("Push(%s): %v", tc.status, err)
		}
		got := calls()
		if len(got) != 5 || got[0] != `POST /repos/acme/board/issues/4/labels {"labels":["`+tc.label+`"]}` {
			t.Errorf("Push(%s) = %q; want the label added, then the other four removed", tc.status, got)
		}
		for _, d := range got[1:] {
			if !strings.HasPrefix(d, "DELETE /repos/acme/board/issues/4/labels/status:") || strings.HasSuffix(d, tc.label) {
				t.Errorf("Push(%s) call %q; want a sibling label removed", tc.status, d)
			}
		}
	}
	if err := c.Push(context.Background(), tracker.Op{Key: "acme/board#9", Issue: "4", Status: status.RoleDone}); err != nil {
		t.Fatalf("Push(done): %v", err)
	}
	if got := calls(); !slices.Equal(got, []string{`PATCH /repos/acme/board/issues/9 {"state":"closed"}`}) {
		t.Errorf("Push(done) = %q; want issue 9 (the key's, not op.Issue) closed", got)
	}
}

func TestPushComment(t *testing.T) {
	c, calls := pushRecorder(t)
	if err := c.Push(context.Background(), tracker.Op{Key: "acme/board#4", Comment: "Raise failed."}); err != nil {
		t.Fatalf("Push(comment): %v", err)
	}
	if got := calls(); !slices.Equal(got, []string{`POST /repos/acme/board/issues/4/comments {"body":"Raise failed."}`}) {
		t.Errorf("Push(comment) = %q; want one comment", got)
	}
}

func TestPushRefusesABadOp(t *testing.T) {
	c, calls := pushRecorder(t)
	for _, op := range []tracker.Op{
		{Key: "acme/board#4"},
		{Key: "acme/board#4", Status: status.RoleInProgress, Comment: "both"},
		{Key: "acme/board#4", Status: status.RoleCanceled},
		{Key: "acme/board#4", Status: status.RoleUnmapped},
		{Key: "other/repo#4", Comment: "elsewhere"},
		{Key: "acme/elsewhere#17", Issue: "17", Comment: "transferred"},
		{Key: "AET-4", Issue: "4", Comment: "not GitHub"},
	} {
		if err := c.Push(context.Background(), op); err == nil {
			t.Errorf("Push(%+v) = nil error", op)
		}
	}
	if got := calls(); len(got) != 0 {
		t.Errorf("refused pushes called GitHub: %q", got)
	}
}

func TestAdapterCallsGoThroughTheSharedGate(t *testing.T) {
	var calls int
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/board/issues", func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	c := newJamClient(t, mux)
	g := tracker.NewGate()
	c.SetGate(g)
	_, _, err := c.Changes(context.Background(), tracker.Cursor{})
	if _, ok := errors.AsType[*tracker.RateLimitError](err); !ok {
		t.Fatalf("Changes = %v; want a RateLimitError", err)
	}
	if until := time.Until(g.Until()); until < 50*time.Second {
		t.Errorf("gate closes for %v; want the 60 s Retry-After", until)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	ops := map[string]func() error{
		"Changes":  func() error { _, _, err := c.Changes(ctx, tracker.Cursor{}); return err },
		"Snapshot": func() error { _, err := c.Snapshot(ctx, time.Time{}); return err },
		"Issues":   func() error { _, err := c.Issues(ctx, []string{"acme/board#1"}, false); return err },
		"Comments": func() error { _, err := c.Comments(ctx, "acme/board#1"); return err },
		"Push":     func() error { return c.Push(ctx, tracker.Op{Key: "acme/board#1", Comment: "x"}) },
	}
	for name, op := range ops {
		if err := op(); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s while rate limited = %v; want it held at the gate", name, err)
		}
	}
	if calls != 1 {
		t.Errorf("GitHub calls = %d; want only the first, the rest held", calls)
	}
}

func TestPushFailsOnARedirectedWrite(t *testing.T) {
	var reads int
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/acme/board/issues/5/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://api.github.com/repositories/42/issues/17"+strings.TrimPrefix(r.URL.Path, "/repos/acme/board/issues/5"), http.StatusMovedPermanently)
	})
	mux.HandleFunc("/repositories/42/", func(w http.ResponseWriter, r *http.Request) {
		reads++
		io.WriteString(w, `{}`)
	})
	c := newJamClient(t, mux)
	for _, op := range []tracker.Op{{Key: "acme/board#5", Comment: "x"}, {Key: "acme/board#5", Status: status.RoleInProgress}} {
		if err := c.Push(context.Background(), op); err == nil {
			t.Errorf("Push(%+v) to a transferred issue = nil error", op)
		}
	}
	if reads != 0 {
		t.Errorf("redirected writes were followed %d times", reads)
	}
}

func TestCommentsByNumberSkipsTheGate(t *testing.T) {
	var calls int
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/board/issues/4/comments", func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		io.WriteString(w, `[]`)
	})
	c := newJamClient(t, mux)
	if _, err := c.Comments(context.Background(), "acme/board#4"); err == nil {
		t.Fatal("rate-limited Comments = nil error")
	}
	// The legacy dispatcher's read by number fails fast, as before the adapter.
	if _, err := c.Comments(context.Background(), "4"); err != nil || calls != 2 {
		t.Errorf("Comments(4) under a closed gate = %v after %d calls; want it to reach GitHub", err, calls)
	}
}

// serveIssue3s serves issue #3 of acme/board and of acme/other, each with
// its own node id, and acme/board#4, which is blocked by #3 of its repo.
func serveIssue3s(mux *http.ServeMux) {
	board3 := `{"number":3,"node_id":"I_board3","title":"Board 3","state":"open","updated_at":"2026-12-10T00:00:00Z",
	 "repository_url":"https://api.github.com/repos/acme/board"}`
	board4 := `{"number":4,"node_id":"I_board4","title":"Board 4","state":"open","body":"Blocked by #3","updated_at":"2026-12-10T00:01:00Z",
	 "repository_url":"https://api.github.com/repos/acme/board","labels":[{"name":"status:ready"}]}`
	mux.HandleFunc("GET /repos/acme/board/issues", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "["+board4+"]") })
	mux.HandleFunc("GET /repos/acme/board/issues/3", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, board3) })
	mux.HandleFunc("GET /repos/acme/board/issues/4", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, board4) })
	mux.HandleFunc("GET /repos/acme/other/issues/3", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"number":3,"node_id":"I_other3","title":"Other 3","state":"open","updated_at":"2026-12-10T00:00:00Z",
		 "repository_url":"https://api.github.com/repos/acme/other"}`)
	})
}

func TestIssueNumberInTwoReposHasTwoIDs(t *testing.T) {
	mux := http.NewServeMux()
	serveIssue3s(mux)
	got, err := newJamClient(t, mux).Issues(context.Background(), []string{"acme/board#3", "acme/other#3"}, false)
	if err != nil {
		t.Fatalf("Issues: %v", err)
	}
	m := byKey(t, got)
	board, other := m["acme/board#3"], m["acme/other#3"]
	if board.ID != "I_board3" || other.ID != "I_other3" {
		t.Errorf("IDs = %q, %q; want each issue's node id, so the two #3s differ", board.ID, other.ID)
	}
}

// GitHub blockers name issues in the blocked issue's repo only, so the
// collision shows when another repo's #3 already has a unit on the
// connection: acme/board#4's blocker #3 must resolve to acme/board#3's own
// unit, not to acme/other#3's.
func TestBlockerResolvesToItsRepositorysUnit(t *testing.T) {
	mux := http.NewServeMux()
	serveIssue3s(mux)
	c := newJamClient(t, mux)
	units := jam.NewMemUnitStore(nil, nil)
	got, err := c.Issues(context.Background(), []string{"acme/other#3"}, false)
	if err != nil || len(got) != 1 {
		t.Fatalf("Issues = %+v, %v", got, err)
	}
	other, err := units.CreateRef(context.Background(), "", &jam.UnitRef{Connection: "github", Key: got[0].Key, Issue: got[0].ID}, true)
	if err != nil {
		t.Fatal(err)
	}
	eng := unitsync.New(unitsync.Config{
		Connection: "github", Adapter: c, Units: units, Cursors: &unitsync.MemCursors{},
		Projects: func() []unitsync.Project { return []unitsync.Project{{ID: "prj_P", Scope: "acme/board"}} },
		Now:      func() time.Time { return time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC) },
	})
	if err := eng.Import(context.Background()); err != nil {
		t.Fatalf("Import: %v", err)
	}
	board3, ok := units.UnitByRef("github", "acme/board#3")
	if !ok || board3.ID == other.ID || board3.Ref.Issue != "I_board3" {
		t.Fatalf("acme/board#3 = %+v, %v; want a unit of its own, with its node id", board3, ok)
	}
}
