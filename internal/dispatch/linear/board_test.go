package linear

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/logging"
	"github.com/aethons-tools/cove/internal/tracker"
)

// gqlReq is one decoded GraphQL request the fake transport saw.
type gqlReq struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables"`
}

// boardClient returns a Client whose requests after New's state fetch go to
// handle, and the requests it saw.
func boardClient(t *testing.T, handle func(gqlReq) string) (*Client, *[]gqlReq) {
	t.Helper()
	var seen []gqlReq
	calls := 0
	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return jsonResp(statesResponse), nil
		}
		raw, _ := io.ReadAll(r.Body)
		var q gqlReq
		if err := json.Unmarshal(raw, &q); err != nil {
			t.Fatalf("request body: %v", err)
		}
		seen = append(seen, q)
		return jsonResp(handle(q)), nil
	})
	return c, &seen
}

func isBlockerLookup(q gqlReq) bool { return strings.Contains(q.Query, "$ids") }

// boardPage is an issues page with the given nodes.
func boardPage(nodes string, next bool, cursor string) string {
	return fmt.Sprintf(`{"data":{"issues":{"nodes":[%s],"pageInfo":{"hasNextPage":%t,"endCursor":%q}}}}`, nodes, next, cursor)
}

func issueJSON(id, ident, stateName, stateType, rels string) string {
	return fmt.Sprintf(`{"id":%q,"identifier":%q,"title":"t %s","url":"https://linear.app/x/%s",
 "state":{"name":%q,"type":%q},"labels":{"nodes":[{"name":"page:arch/x"}]},"team":{"key":"AET"},
 "updatedAt":"2026-12-10T10:00:00.000Z","completedAt":null,"inverseRelations":{"nodes":[%s]}}`,
		id, ident, ident, ident, stateName, stateType, rels)
}

func blocksRel(blocker, issue string) string {
	return fmt.Sprintf(`{"type":"blocks","issue":{"id":%q},"relatedIssue":{"id":%q}}`, blocker, issue)
}

func blockerNodes(nodes ...string) string {
	return `{"data":{"issues":{"nodes":[` + strings.Join(nodes, ",") + `]}}}`
}

func blockerNode(id, ident, team, stateName, stateType string) string {
	return fmt.Sprintf(`{"id":%q,"identifier":%q,"title":"b %s","url":"https://linear.app/x/%s","team":{"key":%q},"state":{"name":%q,"type":%q}}`,
		id, ident, ident, ident, team, stateName, stateType)
}

func TestListBoardQuery(t *testing.T) {
	since := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	c, seen := boardClient(t, func(q gqlReq) string { return boardPage("", false, "") })
	if _, err := c.ListBoard(context.Background(), since); err != nil {
		t.Fatalf("ListBoard: %v", err)
	}
	if len(*seen) != 1 {
		t.Fatalf("requests = %d; want 1 (no blockers, no lookup)", len(*seen))
	}
	q := (*seen)[0]
	for _, want := range []string{
		"team:{key:{eq:$key}}",
		"or:[{completedAt:{null:true},canceledAt:{null:true}},{completedAt:{gte:$since}}]",
		"state{name type}", "labels(first:$nested){nodes{name}}", "team{key}", "updatedAt", "completedAt",
		"inverseRelations(first:$nested){nodes{type issue{id} relatedIssue{id}} pageInfo{hasNextPage}}",
		"pageInfo{hasNextPage endCursor}",
	} {
		if !strings.Contains(q.Query, want) {
			t.Errorf("query lacks %q: %s", want, q.Query)
		}
	}
	if q.Variables["key"] != "AET" || q.Variables["since"] != "2026-12-10T00:00:00Z" ||
		q.Variables["first"] != float64(boardPageSize) || q.Variables["nested"] != float64(nestedFirst) {
		t.Errorf("variables = %v; want key AET, since 2026-12-10T00:00:00Z, first %d, nested %d", q.Variables, boardPageSize, nestedFirst)
	}
}

func TestListBoardRoles(t *testing.T) {
	nodes := strings.Join([]string{
		issueJSON("i1", "AET-1", "Todo", "unstarted", ""),
		issueJSON("i2", "AET-2", "In Progress", "started", ""),
		issueJSON("i3", "AET-3", "In Review", "started", ""),
		issueJSON("i4", "AET-4", "Needs Input", "unstarted", ""),
		issueJSON("i5", "AET-5", "Backlog", "backlog", ""),
		strings.Replace(issueJSON("i6", "AET-6", "Shipped", "completed", ""),
			`"completedAt":null`, `"completedAt":"2026-12-11T09:00:00.000Z"`, 1),
		issueJSON("i7", "AET-7", "Canceled", "canceled", ""),
		issueJSON("i8", "AET-8", "Triage", "triage", ""),
	}, ",")
	c, _ := boardClient(t, func(q gqlReq) string { return boardPage(nodes, false, "") })
	got, err := c.ListBoard(context.Background(), time.Time{})
	if err != nil {
		t.Fatalf("ListBoard: %v", err)
	}
	want := map[string]tracker.BoardRole{
		"AET-1": tracker.RoleReady, "AET-2": tracker.RoleInProgress, "AET-3": tracker.RoleInReview,
		"AET-4": tracker.RoleNeedsInput, "AET-5": tracker.RoleBlocked, "AET-6": tracker.RoleDone,
		"AET-8": tracker.RoleUnmapped,
	}
	if len(got) != len(want) {
		t.Fatalf("got %d issues; want %d (the canceled one dropped): %+v", len(got), len(want), got)
	}
	for _, i := range got {
		if i.Role != want[i.Identifier] {
			t.Errorf("%s role = %q; want %q", i.Identifier, i.Role, want[i.Identifier])
		}
		if i.Team != "AET" || len(i.Labels) != 1 || i.Labels[0] != "page:arch/x" {
			t.Errorf("%s team/labels = %q %v", i.Identifier, i.Team, i.Labels)
		}
		if !i.Updated.Equal(time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)) {
			t.Errorf("%s updated = %v", i.Identifier, i.Updated)
		}
	}
	for _, i := range got {
		if i.Identifier == "AET-6" && !i.DoneAt.Equal(time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)) {
			t.Errorf("AET-6 doneAt = %v", i.DoneAt)
		}
		if i.Identifier == "AET-6" && i.State != "Shipped" {
			t.Errorf("AET-6 state = %q; want Shipped", i.State)
		}
	}
}

func TestListBoardBlockers(t *testing.T) {
	rels := strings.Join([]string{
		blocksRel("b-done", "i1"),
		blocksRel("b-canceled", "i1"),
		// The other end order: the issue itself as "issue".
		`{"type":"blocks","issue":{"id":"i1"},"relatedIssue":{"id":"b-other"}}`,
		blocksRel("b-gone", "i1"),
		`{"type":"related","issue":{"id":"r1"},"relatedIssue":{"id":"i1"}}`,
		`{"type":"duplicate","issue":{"id":"r2"},"relatedIssue":{"id":"i1"}}`,
	}, ",")
	c, seen := boardClient(t, func(q gqlReq) string {
		if isBlockerLookup(q) {
			return blockerNodes(
				blockerNode("b-done", "AET-10", "AET", "Done", "completed"),
				blockerNode("b-canceled", "AET-11", "AET", "Canceled", "canceled"),
				blockerNode("b-other", "OPS-3", "OPS", "In Review", "started"),
			)
		}
		return boardPage(issueJSON("i1", "AET-1", "Todo", "unstarted", rels), false, "")
	})
	got, err := c.ListBoard(context.Background(), time.Time{})
	if err != nil {
		t.Fatalf("ListBoard: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d issues; want 1", len(got))
	}
	want := []tracker.BoardBlocker{
		{Identifier: "AET-10", Title: "b AET-10", URL: "https://linear.app/x/AET-10", State: "Done", Team: "AET", Satisfied: true},
		{Identifier: "AET-11", Title: "b AET-11", URL: "https://linear.app/x/AET-11", State: "Canceled", Team: "AET", Satisfied: false},
		{Identifier: "OPS-3", Title: "b OPS-3", URL: "https://linear.app/x/OPS-3", State: "In Review", Team: "OPS", Satisfied: false},
		{Identifier: "b-gone", State: "unknown"},
	}
	bs := got[0].Blockers
	if len(bs) != len(want) {
		t.Fatalf("blockers = %+v; want %+v", bs, want)
	}
	for k := range want {
		if bs[k] != want[k] {
			t.Errorf("blocker %d = %+v; want %+v", k, bs[k], want[k])
		}
	}
	var lookups int
	for _, q := range *seen {
		if isBlockerLookup(q) {
			lookups++
			if !strings.Contains(q.Query, "issues(first:$first,includeArchived:true,filter:{id:{in:$ids}})") ||
				!strings.Contains(q.Query, "nodes{id identifier title url team{key} state{name type}}") {
				t.Errorf("lookup query = %s", q.Query)
			}
		}
	}
	if lookups != 1 {
		t.Errorf("lookups = %d; want 1", lookups)
	}
}

func TestListBoardBlockerChunks(t *testing.T) {
	var rels []string
	for k := range 120 {
		rels = append(rels, blocksRel(fmt.Sprintf("b%d", k), "i1"))
	}
	var sizes []int
	c, _ := boardClient(t, func(q gqlReq) string {
		if !isBlockerLookup(q) {
			return boardPage(issueJSON("i1", "AET-1", "Todo", "unstarted", strings.Join(rels, ",")), false, "")
		}
		if q.Variables["first"] != float64(50) {
			t.Errorf("first = %v; want 50", q.Variables["first"])
		}
		ids, _ := q.Variables["ids"].([]any)
		sizes = append(sizes, len(ids))
		var nodes []string
		for _, id := range ids {
			s := id.(string)
			nodes = append(nodes, blockerNode(s, "AET-"+s, "AET", "Done", "completed"))
		}
		return blockerNodes(nodes...)
	})
	got, err := c.ListBoard(context.Background(), time.Time{})
	if err != nil {
		t.Fatalf("ListBoard: %v", err)
	}
	if fmt.Sprint(sizes) != "[50 50 20]" {
		t.Errorf("chunk sizes = %v; want [50 50 20]", sizes)
	}
	if len(got[0].Blockers) != 120 {
		t.Fatalf("blockers = %d; want 120", len(got[0].Blockers))
	}
	for _, b := range got[0].Blockers {
		if !b.Satisfied || b.State != "Done" {
			t.Fatalf("blocker %+v not resolved", b)
		}
	}
}

func TestListBoardPages(t *testing.T) {
	c, seen := boardClient(t, func(q gqlReq) string {
		switch q.Variables["after"] {
		case nil:
			return boardPage(issueJSON("i1", "AET-1", "Todo", "unstarted", ""), true, "c1")
		case "c1":
			return boardPage(issueJSON("i2", "AET-2", "Todo", "unstarted", ""), true, "c2")
		default:
			return boardPage(issueJSON("i3", "AET-3", "Todo", "unstarted", ""), false, "")
		}
	})
	got, err := c.ListBoard(context.Background(), time.Time{})
	if err != nil {
		t.Fatalf("ListBoard: %v", err)
	}
	if len(got) != 3 || len(*seen) != 3 {
		t.Fatalf("issues = %d, requests = %d; want 3 and 3", len(got), len(*seen))
	}
	if (*seen)[2].Variables["after"] != "c2" {
		t.Errorf("third page after = %v; want c2", (*seen)[2].Variables["after"])
	}
}

// A cursor Linear doesn't advance, or doesn't give, ends the paging.
func TestListBoardStuckCursor(t *testing.T) {
	for _, cursor := range []string{"", "c1"} {
		c, seen := boardClient(t, func(q gqlReq) string {
			if q.Variables["after"] == nil {
				return boardPage(issueJSON("i1", "AET-1", "Todo", "unstarted", ""), true, "c1")
			}
			return boardPage(issueJSON("i2", "AET-2", "Todo", "unstarted", ""), true, cursor)
		})
		if _, err := c.ListBoard(context.Background(), time.Time{}); err != nil {
			t.Fatalf("ListBoard: %v", err)
		}
		if len(*seen) != 2 {
			t.Errorf("cursor %q: requests = %d; want 2", cursor, len(*seen))
		}
	}
}

// Paging stops at maxBoardPages, with a warning, however many pages remain.
func TestListBoardPageCap(t *testing.T) {
	c, seen := boardClient(t, func(q gqlReq) string {
		after, _ := q.Variables["after"].(string)
		return boardPage(issueJSON("i"+after, "AET-"+after, "Todo", "unstarted", ""), true, after+"x")
	})
	var logged strings.Builder
	lg, err := logging.New(logging.Options{Mode: logging.Unattended, Stderr: &logged})
	if err != nil {
		t.Fatalf("logging.New: %v", err)
	}
	got, err := c.ListBoard(logging.Into(context.Background(), lg), time.Time{})
	if err != nil {
		t.Fatalf("ListBoard: %v", err)
	}
	if len(*seen) != maxBoardPages || len(got) != maxBoardPages {
		t.Errorf("requests = %d, issues = %d; want %d of each", len(*seen), len(got), maxBoardPages)
	}
	if !strings.Contains(logged.String(), "page cap") {
		t.Errorf("log = %q; want the page-cap warning", logged.String())
	}
}

// An issue with more relations than one read gives stays blocked.
func TestListBoardMoreRelations(t *testing.T) {
	c, _ := boardClient(t, func(q gqlReq) string {
		if isBlockerLookup(q) {
			return blockerNodes(blockerNode("b1", "AET-10", "AET", "Done", "completed"))
		}
		n := strings.Replace(issueJSON("i1", "AET-1", "Todo", "unstarted", blocksRel("b1", "i1")),
			`"inverseRelations":{"nodes":[`, `"inverseRelations":{"pageInfo":{"hasNextPage":true},"nodes":[`, 1)
		return boardPage(n, false, "")
	})
	got, err := c.ListBoard(context.Background(), time.Time{})
	if err != nil {
		t.Fatalf("ListBoard: %v", err)
	}
	bs := got[0].Blockers
	if len(bs) != 2 || !bs[0].Satisfied || bs[1] != (tracker.BoardBlocker{Identifier: moreRelations, State: "unknown"}) {
		t.Errorf("blockers = %+v; want AET-10 and an unsatisfied stand-in for the unread relations", bs)
	}
}
