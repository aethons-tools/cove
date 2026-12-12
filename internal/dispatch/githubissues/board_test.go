package githubissues

import (
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/logging"
	"github.com/aethons-tools/cove/internal/tracker"
)

var boardSince = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

// boardMux is a GitHub serving the open and closed issue lists, and the
// issues #10 (closed) and #11 (open, in review); #410 is deleted (410) and
// every other issue is 404.
func boardMux(t *testing.T, open, closed string) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/board/issues", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch q.Get("state") {
		case "open":
			if q.Has("since") {
				t.Errorf("open list asks since=%s; want every open issue", q.Get("since"))
			}
			io.WriteString(w, open)
		case "closed":
			if q.Get("sort") != "updated" || q.Get("since") != "2026-12-09T12:00:00Z" {
				t.Errorf("closed list query = %s; want sort=updated&since=2026-12-09T12:00:00Z", r.URL.RawQuery)
			}
			io.WriteString(w, closed)
		default:
			t.Errorf("issue list state = %q", q.Get("state"))
		}
	})
	mux.HandleFunc("GET /repos/acme/board/issues/10", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"number":10,"title":"Base","html_url":"https://github.com/acme/board/issues/10","state":"closed"}`)
	})
	mux.HandleFunc("GET /repos/acme/board/issues/11", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"number":11,"title":"Other","html_url":"https://github.com/acme/board/issues/11","state":"open","labels":[{"name":"status:in-review"}]}`)
	})
	mux.HandleFunc("GET /repos/acme/board/issues/410", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusGone)
		io.WriteString(w, `{"message":"This issue was deleted"}`)
	})
	mux.HandleFunc("GET /repos/acme/board/issues/{n}", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `{"message":"Not Found"}`)
	})
	return mux
}

func listBoard(t *testing.T, h http.Handler) map[string]tracker.BoardIssue {
	t.Helper()
	got, err := newJamClient(t, h).ListBoard(context.Background(), boardSince)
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
	got := listBoard(t, boardMux(t, `[
	 {"number":1,"title":"Old","state":"open","updated_at":"2026-01-01T00:00:00Z","labels":[{"name":"status:ready"},{"name":"page:arch/book-build"}]},
	 {"number":2,"title":"Idea","state":"open","updated_at":"2026-12-10T00:00:00Z","labels":[{"name":"bug"}]},
	 {"number":3,"title":"A PR","state":"open","pull_request":{}}]`, `[
	 {"number":4,"title":"Shipped","state":"closed","state_reason":"completed","closed_at":"2026-12-10T08:00:00Z","updated_at":"2026-12-10T08:00:00Z"},
	 {"number":5,"title":"Won't do","state":"closed","state_reason":"not_planned","closed_at":"2026-12-10T08:00:00Z"},
	 {"number":6,"title":"Long done","state":"closed","state_reason":"completed","closed_at":"2026-12-01T08:00:00Z","updated_at":"2026-12-10T09:00:00Z"},
	 {"number":7,"title":"A merged PR","state":"closed","closed_at":"2026-12-10T08:00:00Z","pull_request":{}}]`))

	want := map[string]struct {
		role  tracker.BoardRole
		state string
	}{
		"acme/board#1": {tracker.RoleReady, "status:ready"}, // updated before doneSince, still listed
		"acme/board#2": {tracker.RoleUnmapped, "open"},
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
	if done := got["acme/board#4"]; !done.DoneAt.Equal(time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)) {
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
	got := listBoard(t, boardMux(t, `[
	 {"number":1,"title":"Waits","state":"open","labels":[{"name":"status:ready"}],
	  "body":"Blocked by #10\nDepends on #11\nBlocked by #404\nBlocked by #410\nBlocked by other/repo#3\nRelated to #12"}]`, `[]`))
	bs := got["acme/board#1"].Blockers
	want := []tracker.BoardBlocker{
		{Identifier: "acme/board#10", Title: "Base", URL: "https://github.com/acme/board/issues/10", State: "closed", Team: "acme/board", Satisfied: true},
		{Identifier: "acme/board#11", Title: "Other", URL: "https://github.com/acme/board/issues/11", State: "status:in-review", Team: "acme/board"},
		{Identifier: "acme/board#404", State: "unknown"},
		{Identifier: "acme/board#410", State: "unknown"},
	}
	if !slices.Equal(bs, want) {
		t.Errorf("Blockers = %+v\nwant %+v", bs, want)
	}
}

func TestListBoardPages(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/board/issues", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("state") + r.URL.Query().Get("page") {
		case "open":
			w.Header().Set("Link", `<https://api.github.com/repos/acme/board/issues?state=open&per_page=100&page=2>; rel="next"`)
			io.WriteString(w, `[{"number":1,"title":"P1","state":"open"}]`)
		case "open2":
			io.WriteString(w, `[{"number":2,"title":"P2","state":"open"}]`)
		default:
			io.WriteString(w, `[]`)
		}
	})
	got := listBoard(t, mux)
	if len(got) != 2 {
		t.Errorf("ListBoard = %v; want both pages' issues", slices.Sorted(maps.Keys(got)))
	}
}

func TestListBoardBlockersFromListing(t *testing.T) {
	mux := boardMux(t, `[
	 {"number":1,"title":"Waits","state":"open","body":"Blocked by #2\nBlocked by #3"},
	 {"number":2,"title":"Open one","state":"open","html_url":"https://github.com/acme/board/issues/2","labels":[{"name":"status:in-progress"}]}]`, `[
	 {"number":3,"title":"Closed one","state":"closed","state_reason":"completed","html_url":"https://github.com/acme/board/issues/3","closed_at":"2026-12-10T08:00:00Z"}]`)
	for _, n := range []string{"2", "3"} {
		mux.HandleFunc("GET /repos/acme/board/issues/"+n, func(w http.ResponseWriter, r *http.Request) {
			t.Errorf("GET %s; want the blocker taken from the listing", r.URL.Path)
		})
	}
	bs := listBoard(t, mux)["acme/board#1"].Blockers
	want := []tracker.BoardBlocker{
		{Identifier: "acme/board#2", Title: "Open one", URL: "https://github.com/acme/board/issues/2", State: "status:in-progress", Team: "acme/board"},
		{Identifier: "acme/board#3", Title: "Closed one", URL: "https://github.com/acme/board/issues/3", State: "closed", Team: "acme/board", Satisfied: true},
	}
	if !slices.Equal(bs, want) {
		t.Errorf("Blockers = %+v\nwant %+v", bs, want)
	}
}

func TestListBoardTransferredBlocker(t *testing.T) {
	mux := boardMux(t, `[{"number":1,"title":"Waits","state":"open","body":"Blocked by #12"}]`, `[]`)
	mux.HandleFunc("GET /repos/acme/board/issues/12", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://api.github.com/repositories/77/issues/3", http.StatusMovedPermanently)
	})
	mux.HandleFunc("GET /repositories/77/issues/3", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"number":3,"title":"Moved","html_url":"https://github.com/acme/other/issues/3",
		 "repository_url":"https://api.github.com/repos/acme/other","state":"open"}`)
	})
	bs := listBoard(t, mux)["acme/board#1"].Blockers
	want := []tracker.BoardBlocker{{Identifier: "acme/board#12", Title: "Moved", URL: "https://github.com/acme/other/issues/3", State: "open", Team: "acme/other"}}
	if !slices.Equal(bs, want) {
		t.Errorf("Blockers = %+v\nwant %+v", bs, want)
	}
}

func TestListBoardPageCap(t *testing.T) {
	var requests int
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/board/issues", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("state") != "open" {
			io.WriteString(w, `[]`)
			return
		}
		requests++
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		w.Header().Set("Link", fmt.Sprintf(`<https://api.github.com/repos/acme/board/issues?state=open&per_page=100&page=%d>; rel="next"`, page+1))
		fmt.Fprintf(w, `[{"number":%d,"title":"P","state":"open"}]`, page+1)
	})
	var logged strings.Builder
	lg, err := logging.New(logging.Options{Mode: logging.Unattended, Stderr: &logged})
	if err != nil {
		t.Fatalf("logging.New: %v", err)
	}
	got, err := newJamClient(t, mux).ListBoard(logging.Into(context.Background(), lg), boardSince)
	if err != nil {
		t.Fatalf("ListBoard: %v", err)
	}
	if requests != maxFeedPages || len(got) != maxFeedPages {
		t.Errorf("read %d pages, %d issues; want %d of each", requests, len(got), maxFeedPages)
	}
	if !strings.Contains(logged.String(), "page cap") {
		t.Errorf("log = %q; want the page-cap warning", logged.String())
	}
}
