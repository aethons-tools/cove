package linear

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/tracker"
)

// An issue's comments for a cutover: every page, oldest first, each with
// its id and its author's.
func TestIssueComments(t *testing.T) {
	var afters []any
	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(raw), "comments(first") {
			return jsonResp(statesResponse), nil
		}
		var body struct {
			Variables map[string]any `json:"variables"`
		}
		_ = json.Unmarshal(raw, &body)
		afters = append(afters, body.Variables["after"])
		if body.Variables["after"] == nil {
			return jsonResp(`{"data":{"issue":{"identifier":"AET-7","comments":{"nodes":[
			 {"id":"c2","body":"second","createdAt":"2026-12-10T09:00:00Z","user":{"id":"u2","displayName":"Bo"},"parent":{"id":"c1"}}],
			 "pageInfo":{"hasNextPage":true,"endCursor":"p2"}}}}}`), nil
		}
		return jsonResp(`{"data":{"issue":{"identifier":"AET-7","comments":{"nodes":[
		 {"id":"c1","body":"first","createdAt":"2026-12-10T08:00:00Z","user":{"id":"u1","displayName":"Ann"}}],
		 "pageInfo":{"hasNextPage":false,"endCursor":"p3"}}}}}`), nil
	})
	var r tracker.IssueCommentReader = c
	got, err := r.IssueComments(context.Background(), "AET-7")
	if err != nil {
		t.Fatal(err)
	}
	if len(afters) != 2 || afters[1] != "p2" {
		t.Fatalf("pages read after %v", afters)
	}
	if len(got) != 2 || got[0].ID != "c1" || got[1].ID != "c2" {
		t.Fatalf("comments = %+v; want c1, c2", got)
	}
	if c := got[1]; c.Author != "Bo" || c.AuthorID != "u2" || c.ParentID != "c1" || c.IssueIdentifier != "AET-7" {
		t.Errorf("second = %+v", c)
	}
}
