package gitlabissues_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aethons-tools/cove/internal/dispatch/gitlabissues"
	"github.com/aethons-tools/cove/internal/kit"
	"github.com/aethons-tools/cove/internal/tracker"
	"github.com/aethons-tools/cove/internal/tracker/trackertest"
)

// An issue's comments for a cutover: its notes oldest first, as the feed
// gives them, no system or internal note, a bot flagged.
func TestAdapterIssueComments(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v4/projects/grp%2Fproj/issues/3/notes", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `[
		 {"id":12,"body":"second","created_at":"2026-12-10T09:00:00Z","author":{"id":8,"username":"ci"}},
		 {"id":11,"body":"moved","system":true,"created_at":"2026-12-10T08:30:00Z","author":{"id":7,"username":"ann"}},
		 {"id":13,"body":"secret","internal":true,"created_at":"2026-12-10T08:40:00Z","author":{"id":7,"username":"ann"}},
		 {"id":10,"body":"first","created_at":"2026-12-10T08:00:00Z","author":{"id":7,"username":"ann"}}]`)
	})
	mux.HandleFunc("GET /api/v4/users/7", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"bot":false}`) })
	mux.HandleFunc("GET /api/v4/users/8", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"bot":true}`) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c, err := gitlabissues.NewJam(kit.GitLabTracker{URL: srv.URL, Project: "grp/proj", States: trackertest.GitHubStates()}, trackertest.Token, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	var r tracker.IssueCommentReader = c.Adapter(nil)
	got, err := r.IssueComments(context.Background(), "grp/proj#3")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "10" || got[1].ID != "12" {
		t.Fatalf("comments = %+v; want 10, 12", got)
	}
	if c := got[0]; c.Author != "ann" || c.AuthorID != "7" || c.AuthorBot || c.IssueIdentifier != "grp/proj#3" || c.Body != "first" {
		t.Errorf("first = %+v", c)
	}
	if !got[1].AuthorBot {
		t.Errorf("second = %+v; want a bot's", got[1])
	}
	if _, err := r.IssueComments(context.Background(), "grp/other#3"); err == nil {
		t.Error("another project's issue: no error")
	}
}
