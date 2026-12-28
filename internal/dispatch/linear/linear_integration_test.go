//go:build integration

package linear

import (
	"context"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/tracker"
)

//	TestLive hits real Linear. Run with: LINEAR_TOKEN=… LINEAR_TEAM=AET \
//	  go test -tags integration ./internal/dispatch/linear/ -run TestLive -v
func TestLive(t *testing.T) {
	token, team := os.Getenv("LINEAR_TOKEN"), os.Getenv("LINEAR_TEAM")
	if token == "" || team == "" {
		t.Skip("set LINEAR_TOKEN and LINEAR_TEAM to run the live smoke test")
	}
	cfg := tracker.Linear{
		Team: team, ClassLabelPrefix: "class:",
		States: tracker.StateMap{Ready: "Todo", InProgress: "In Progress", InReview: "In Review", Done: "Done", NeedsInput: "Needs Input", Blocked: "Backlog"},
	}
	c, err := New(cfg, token, http.DefaultClient)
	if err != nil {
		t.Fatalf("New (state map): %v", err)
	}
	if _, err := c.ListReady(context.Background()); err != nil {
		t.Fatalf("ListReady: %v", err)
	}
	// The board's query: the real schema takes its or filter and
	// canceledAt:{null:true}, and a full page stays under the complexity cap.
	board, err := c.ListBoard(context.Background(), time.Now().Add(-14*24*time.Hour))
	if err != nil {
		t.Fatalf("ListBoard: %v", err)
	}
	t.Logf("ListBoard: %d issues", len(board))
}
