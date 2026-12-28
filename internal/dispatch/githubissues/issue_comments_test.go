package githubissues

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/tracker"
)

// An issue's comments for a cutover: every page, as the feed gives them.
func TestIssueComments(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/acme/board/issues/7/comments", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "2" {
			io.WriteString(w, "["+ghCommentJSON(1003, "issues/7", "ci[bot]", "Bot", "2026-10-26T12:02:00Z", "2026-10-26T12:02:00Z")+"]")
			return
		}
		w.Header().Set("Link", `<https://api.github.com/repos/acme/board/issues/7/comments?per_page=100&page=2>; rel="next"`)
		io.WriteString(w, "["+strings.Join([]string{
			ghCommentJSON(1001, "issues/7", "brent", "User", "2026-10-26T12:00:00Z", "2026-10-26T12:00:00Z"),
			ghCommentJSON(1002, "issues/7", "ann", "User", "2026-10-26T12:01:00Z", "2026-10-26T12:01:00Z"),
		}, ",")+"]")
	})
	var r tracker.IssueCommentReader = newJamClient(t, mux)
	got, err := r.IssueComments(context.Background(), "acme/board#7")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].ID != "1001" || got[2].ID != "1003" || !got[2].AuthorBot {
		t.Fatalf("comments = %+v", got)
	}
	if c := got[0]; c.Author != "brent" || c.AuthorID != "42" || c.IssueIdentifier != "acme/board#7" || c.Body != "b1001" {
		t.Errorf("first = %+v", c)
	}
	if _, err := r.IssueComments(context.Background(), "acme/other#7"); err == nil {
		t.Error("another repo's issue: no error")
	}
}
