package linear

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/logging"
	"github.com/aethons-tools/cove/internal/metafore/status"
	"github.com/aethons-tools/cove/internal/tracker"
)

// adapterNodeJSON is an issue as the adapter's queries return it. extra is
// spliced in as more fields; rels are its inverse relations.
func adapterNodeJSON(id, ident, stateName, stateType, updated, extra, rels string, more bool) string {
	if extra != "" {
		extra = "," + extra
	}
	return fmt.Sprintf(`{"id":%q,"identifier":%q,"previousIdentifiers":[],"title":"t %s","description":"d %s",
 "url":"https://linear.app/x/%s","priority":2,"createdAt":"2026-12-01T09:00:00.000Z","updatedAt":%q,
 "completedAt":null,"archivedAt":null,"trashed":null,"state":{"name":%q,"type":%q},"team":{"key":"AET"},
 "labels":{"nodes":[{"name":"class:impl"}]},"inverseRelations":{"nodes":[%s],"pageInfo":{"hasNextPage":%t}}%s}`,
		id, ident, ident, ident, ident, updated, stateName, stateType, rels, more, extra)
}

// blocksRelKey is a "blocks" inverse relation that carries both ends' keys.
func blocksRelKey(blockerID, blockerKey, issueID, issueKey string) string {
	return fmt.Sprintf(`{"type":"blocks","issue":{"id":%q,"identifier":%q},"relatedIssue":{"id":%q,"identifier":%q}}`,
		blockerID, blockerKey, issueID, issueKey)
}

// oneIssue is issue(id:)'s answer.
func oneIssue(node string) string { return `{"data":{"issue":` + node + `}}` }

const notFound = `{"errors":[{"message":"Entity not found: Issue","extensions":{"code":"INPUT_ERROR"}}],"data":null}`

func TestChangesQueryAndCursor(t *testing.T) {
	since := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	c, seen := boardClient(t, func(q gqlReq) string {
		if q.Variables["after"] == nil {
			return boardPage(adapterNodeJSON("i1", "AET-1", "Todo", "unstarted", "2026-12-10T10:00:00.000Z", "", "", false), true, "p2")
		}
		return boardPage(adapterNodeJSON("i2", "AET-2", "Todo", "unstarted", "2026-12-11T10:00:00.000Z", "", "", false), false, "p3")
	})
	issues, next, err := c.Changes(context.Background(), tracker.Cursor{Updated: since})
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if len(issues) != 2 || issues[0].Key != "AET-1" || issues[1].Key != "AET-2" {
		t.Fatalf("issues = %+v; want AET-1 then AET-2", issues)
	}
	if want := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC); !next.Updated.Equal(want) {
		t.Errorf("next cursor = %v; want the latest update read, %v", next.Updated, want)
	}
	if len(*seen) != 2 || (*seen)[1].Variables["after"] != "p2" {
		t.Fatalf("requests = %+v; want two pages, the second after p2", *seen)
	}
	q := (*seen)[0]
	for _, want := range []string{
		"team:{key:{eq:$key}}", "updatedAt:{gte:$since}", "sort:[{updatedAt:{order:Ascending}}]",
		"previousIdentifiers", "trashed", "archivedAt",
		"inverseRelations(first:$nested){nodes{type issue{id identifier} relatedIssue{id identifier}} pageInfo{hasNextPage}}",
		"pageInfo{hasNextPage endCursor}",
	} {
		if !strings.Contains(q.Query, want) {
			t.Errorf("query lacks %q: %s", want, q.Query)
		}
	}
	if q.Variables["key"] != "AET" || q.Variables["since"] != "2026-12-10T00:00:00Z" ||
		q.Variables["first"] != float64(adapterPageSize) || q.Variables["nested"] != float64(nestedFirst) {
		t.Errorf("variables = %v; want key AET, since 2026-12-10T00:00:00Z, first %d, nested %d", q.Variables, adapterPageSize, nestedFirst)
	}
}

// A quiet poll costs one call and leaves the cursor where it was.
func TestChangesQuietPoll(t *testing.T) {
	since := tracker.Cursor{Updated: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)}
	c, seen := boardClient(t, func(gqlReq) string { return boardPage("", false, "") })
	issues, next, err := c.Changes(context.Background(), since)
	if err != nil || len(issues) != 0 || !reflect.DeepEqual(next, since) || len(*seen) != 1 {
		t.Fatalf("Changes = %v, %v, %v after %d calls; want nothing, the same cursor, one call", issues, next, err, len(*seen))
	}
}

// The zero cursor reads from the start.
func TestChangesZeroCursor(t *testing.T) {
	c, seen := boardClient(t, func(gqlReq) string {
		return boardPage(adapterNodeJSON("i1", "AET-1", "Todo", "unstarted", "2026-07-10T10:00:00.000Z", "", "", false), false, "")
	})
	_, next, err := c.Changes(context.Background(), tracker.Cursor{})
	if err != nil || next.Updated.IsZero() {
		t.Fatalf("Changes = %v, %v; want the cursor moved to the issue read", next, err)
	}
	if got := (*seen)[0].Variables["since"]; got != "0001-01-01T00:00:00Z" {
		t.Errorf("since = %v; want the zero time", got)
	}
}

// At the page cap the cursor stops at the last issue read, so the next read
// goes on from there.
func TestChangesPageCap(t *testing.T) {
	page := 0
	c, seen := boardClient(t, func(gqlReq) string {
		page++
		at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(page) * time.Minute)
		return boardPage(adapterNodeJSON(fmt.Sprintf("i%d", page), fmt.Sprintf("AET-%d", page), "Todo", "unstarted", at.Format(time.RFC3339Nano), "", "", false), true, fmt.Sprintf("p%d", page))
	})
	var logged strings.Builder
	lg, err := logging.New(logging.Options{Mode: logging.Unattended, Stderr: &logged})
	if err != nil {
		t.Fatalf("logging.New: %v", err)
	}
	issues, next, err := c.Changes(logging.Into(context.Background(), lg), tracker.Cursor{})
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if len(*seen) != maxBoardPages || len(issues) != maxBoardPages {
		t.Fatalf("read %d pages, %d issues; want %d of each", len(*seen), len(issues), maxBoardPages)
	}
	if want := time.Date(2026, 12, 1, 0, maxBoardPages, 0, 0, time.UTC); !next.Updated.Equal(want) {
		t.Errorf("next = %v; want the last issue read, %v", next.Updated, want)
	}
	if !strings.Contains(logged.String(), "page cap") {
		t.Errorf("log = %q; want the page-cap warning", logged.String())
	}
}

// If every issue read by the page cap shares the cursor's update, the
// cursor wouldn't move, so Changes reads on past the cap until a later
// update turns up, and logs the stuck timestamp.
func TestChangesReadsPastCapWhenStuck(t *testing.T) {
	since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	page := 0
	c, seen := boardClient(t, func(gqlReq) string {
		page++
		at := since
		if page == maxBoardPages+2 {
			at = since.Add(time.Minute)
		}
		return boardPage(adapterNodeJSON(fmt.Sprintf("i%d", page), fmt.Sprintf("AET-%d", page), "Todo", "unstarted", at.Format(time.RFC3339Nano), "", "", false), true, fmt.Sprintf("p%d", page))
	})
	var logged strings.Builder
	lg, err := logging.New(logging.Options{Mode: logging.Unattended, Stderr: &logged})
	if err != nil {
		t.Fatalf("logging.New: %v", err)
	}
	issues, next, err := c.Changes(logging.Into(context.Background(), lg), tracker.Cursor{Updated: since})
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if len(*seen) != maxBoardPages+2 || len(issues) != maxBoardPages+2 {
		t.Fatalf("read %d pages, %d issues; want %d of each: on past the cap to the later update", len(*seen), len(issues), maxBoardPages+2)
	}
	if !next.Updated.Equal(since.Add(time.Minute)) {
		t.Errorf("next = %v; want the later update, %v", next.Updated, since.Add(time.Minute))
	}
	if !strings.Contains(logged.String(), "shares the cursor's update") || !strings.Contains(logged.String(), "2026-12-01T00:00:00Z") {
		t.Errorf("log = %q; want the stuck timestamp logged", logged.String())
	}
}

// relationError is a partial answer: data, with an error on the relation at
// path, as Linear might answer a blocker the token can't read.
func relationError(data, path string) string {
	return `{"data":` + data + `,"errors":[{"message":"Entity not found: Issue","path":` + path + `,"extensions":{"code":"INPUT_ERROR"}}]}`
}

// An error on one issue's relations holds that issue rather than failing
// the page; the rest of the page reads as usual.
func TestChangesRelationErrorHoldsIssue(t *testing.T) {
	unreadable := `{"type":"blocks","issue":null,"relatedIssue":{"id":"i1","identifier":"AET-1"}}`
	page := `{"issues":{"nodes":[` +
		adapterNodeJSON("i1", "AET-1", "Todo", "unstarted", "2026-12-10T10:00:00.000Z", "", unreadable, false) + `,` +
		adapterNodeJSON("i2", "AET-2", "Todo", "unstarted", "2026-12-10T11:00:00.000Z", "", "", false) +
		`],"pageInfo":{"hasNextPage":false,"endCursor":"p1"}}}`
	c, _ := boardClient(t, func(gqlReq) string {
		return relationError(page, `["issues","nodes",0,"inverseRelations","nodes",0,"issue"]`)
	})
	issues, _, err := c.Changes(context.Background(), tracker.Cursor{})
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if len(issues) != 2 || !issues[0].Held || issues[1].Held {
		t.Fatalf("issues = %+v; want both, AET-1 held, AET-2 not", issues)
	}
	for _, tc := range []struct{ name, data, path string }{
		{"not on a relation", page, `["issues","nodes",0,"title"]`},
		{"no such issue", page, `["issues","nodes",5,"inverseRelations"]`},
		{"no such issue's parent", page, `["issues","nodes",5,"parent"]`},
		{"no data", "null", `["issues","nodes",0,"inverseRelations"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := boardClient(t, func(gqlReq) string { return relationError(tc.data, tc.path) })
			if _, _, err := c.Changes(context.Background(), tracker.Cursor{}); err == nil {
				t.Fatal("Changes = nil error; want the error")
			}
		})
	}
}

// Issues holds an issue whose relations Linear answered with an error, not
// leaving it out as not found.
func TestIssuesRelationErrorHoldsIssue(t *testing.T) {
	unreadable := `{"type":"blocks","issue":null,"relatedIssue":{"id":"i1","identifier":"AET-1"}}`
	c, _ := boardClient(t, func(gqlReq) string {
		return relationError(`{"issue":`+adapterNodeJSON("i1", "AET-1", "Todo", "unstarted", "2026-12-10T10:00:00.000Z", "", unreadable, false)+`}`,
			`["issue","inverseRelations","nodes",0,"issue"]`)
	})
	issues, err := c.Issues(context.Background(), []string{"AET-1"}, false)
	if err != nil || len(issues) != 1 || !issues[0].Held {
		t.Fatalf("Issues = %+v, %v; want AET-1, held", issues, err)
	}
}

func TestIssuesRelationErrorWithNoIssueSkipsKey(t *testing.T) {
	c, _ := boardClient(t, func(r gqlReq) string {
		if r.Variables["id"] == "AET-2" {
			return `{"data":{"issue":` + adapterNodeJSON("i2", "AET-2", "Todo", "unstarted", "2026-12-10T10:00:00.000Z", "", "", false) + `}}`
		}
		return `{"data":{"issue":null},"errors":[{"message":"Entity not found: Issue","path":["issue","inverseRelations","nodes",0,"issue"]}]}`
	})
	issues, err := c.Issues(context.Background(), []string{"AET-1", "AET-2"}, false)
	if err != nil || len(issues) != 1 || issues[0].Key != "AET-2" {
		t.Fatalf("Issues = %+v, %v; want AET-1 left out and AET-2 read", issues, err)
	}
}

func TestChangesError(t *testing.T) {
	since := tracker.Cursor{Updated: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)}
	c, _ := boardClient(t, func(gqlReq) string { return `{"errors":[{"message":"boom"}]}` })
	_, next, err := c.Changes(context.Background(), since)
	if err == nil || !reflect.DeepEqual(next, since) {
		t.Fatalf("Changes = %v, %v; want an error and the cursor unmoved", next, err)
	}
}

func TestAdapterStatusMapping(t *testing.T) {
	for _, tc := range []struct {
		name, typ, extra string
		want             status.BoardRole
		done             bool
	}{
		{"Todo", "unstarted", "", status.RoleReady, false},
		{"In Progress", "started", "", status.RoleInProgress, false},
		{"In Review", "started", "", status.RoleInReview, false},
		{"Needs Input", "unstarted", "", status.RoleNeedsInput, false},
		{"Backlog", "backlog", "", status.RoleBlocked, false},
		{"Triage", "triage", "", status.RoleUnmapped, false},
		{"Shipped", "completed", `"completedAt":"2026-12-12T08:00:00.000Z"`, status.RoleDone, true},
		{"Won't do", "canceled", "", status.RoleCanceled, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node := adapterNodeJSON("i1", "AET-1", tc.name, tc.typ, "2026-12-12T09:00:00.000Z", "", "", false)
			if tc.extra != "" { // completedAt replaces the null the node has
				node = strings.Replace(node, `"completedAt":null`, tc.extra, 1)
			}
			c, _ := boardClient(t, func(gqlReq) string { return boardPage(node, false, "") })
			issues, err := c.Snapshot(context.Background(), time.Time{})
			if err != nil || len(issues) != 1 {
				t.Fatalf("Snapshot = %+v, %v", issues, err)
			}
			is := issues[0]
			if is.Status != tc.want || is.State != tc.name {
				t.Errorf("status = %q (state %q); want %q", is.Status, is.State, tc.want)
			}
			if tc.done != !is.DoneAt.IsZero() {
				t.Errorf("DoneAt = %v; want set only when done", is.DoneAt)
			}
		})
	}
}

func TestAdapterIssueFields(t *testing.T) {
	node := strings.Replace(adapterNodeJSON("i1", "AET-1", "Todo", "unstarted", "2026-12-12T09:00:00.000Z", "", "", false),
		`"previousIdentifiers":[]`, `"previousIdentifiers":["OLD-7"]`, 1)
	c, _ := boardClient(t, func(gqlReq) string { return boardPage(node, false, "") })
	issues, err := c.Snapshot(context.Background(), time.Time{})
	if err != nil || len(issues) != 1 {
		t.Fatalf("Snapshot = %+v, %v", issues, err)
	}
	is := issues[0]
	if is.Key != "AET-1" || is.ID != "i1" || !slices.Equal(is.PreviousKeys, []string{"OLD-7"}) || is.Team != "AET" ||
		is.Title != "t AET-1" || is.Body != "d AET-1" || is.URL != "https://linear.app/x/AET-1" || is.Priority != 2 ||
		!slices.Equal(is.Labels, []string{"class:impl"}) || is.Held || is.Trashed ||
		!is.Created.Equal(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)) || !is.Updated.Equal(time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("issue = %+v", is)
	}
}

func TestAdapterBlockers(t *testing.T) {
	rels := strings.Join([]string{
		blocksRelKey("b1", "AET-10", "i1", "AET-1"),
		// the endpoints the other way round: the blocker is still the one that isn't this issue
		blocksRelKey("i1", "AET-1", "b2", "OPS-3"),
		`{"type":"related","issue":{"id":"r1","identifier":"AET-11"},"relatedIssue":{"id":"i1","identifier":"AET-1"}}`,
		// a blocker the token can read only the id of stands in by its id
		`{"type":"blocks","issue":{"id":"b3","identifier":""},"relatedIssue":{"id":"i1","identifier":"AET-1"}}`,
	}, ",")
	nodes := adapterNodeJSON("i1", "AET-1", "Todo", "unstarted", "2026-12-12T09:00:00.000Z", "", rels, false) + "," +
		adapterNodeJSON("i2", "AET-2", "Todo", "unstarted", "2026-12-12T09:00:00.000Z", "", blocksRelKey("b1", "AET-10", "i2", "AET-2"), true)
	c, _ := boardClient(t, func(gqlReq) string { return boardPage(nodes, false, "") })
	issues, _, err := c.Changes(context.Background(), tracker.Cursor{})
	if err != nil || len(issues) != 2 {
		t.Fatalf("Changes = %+v, %v", issues, err)
	}
	if want := []string{"AET-10", "OPS-3", "b3"}; !slices.Equal(issues[0].Blockers, want) || issues[0].Held {
		t.Errorf("AET-1 blockers = %v, held %t; want %v, not held", issues[0].Blockers, issues[0].Held, want)
	}
	if !issues[1].Held || !slices.Equal(issues[1].Blockers, []string{"AET-10"}) {
		t.Errorf("AET-2 = blockers %v, held %t; want the blockers read and held, past %d relations", issues[1].Blockers, issues[1].Held, nestedFirst)
	}
}

func TestAdapterParent(t *testing.T) {
	nodes := strings.Join([]string{
		adapterNodeJSON("i1", "AET-1", "Todo", "unstarted", "2026-12-12T09:00:00.000Z", `"parent":{"id":"p1","identifier":"AET-9"}`, "", false),
		// a parent the token can read only the id of stands in by its id
		adapterNodeJSON("i2", "AET-2", "Todo", "unstarted", "2026-12-12T09:00:00.000Z", `"parent":{"id":"p2","identifier":""}`, "", false),
		adapterNodeJSON("i3", "AET-3", "Todo", "unstarted", "2026-12-12T09:00:00.000Z", `"parent":null`, "", false),
	}, ",")
	c, _ := boardClient(t, func(q gqlReq) string {
		if !strings.Contains(q.Query, "parent{id identifier}") {
			t.Errorf("query reads no parent: %s", q.Query)
		}
		return boardPage(nodes, false, "")
	})
	issues, _, err := c.Changes(context.Background(), tracker.Cursor{})
	if err != nil || len(issues) != 3 {
		t.Fatalf("Changes = %+v, %v", issues, err)
	}
	for i, want := range []string{"AET-9", "p2", ""} {
		if issues[i].Parent != want {
			t.Errorf("%s parent = %q; want %q", issues[i].Key, issues[i].Parent, want)
		}
	}
}

// A parent the token can't read errors only its own path: the issue reads
// with no parent, not held, and the rest of the page reads as usual.
func TestAdapterParentErrorReadsNone(t *testing.T) {
	page := `{"issues":{"nodes":[` +
		adapterNodeJSON("i1", "AET-1", "Todo", "unstarted", "2026-12-12T09:00:00.000Z", `"parent":{"id":"p1","identifier":""}`, "", false) + `,` +
		adapterNodeJSON("i2", "AET-2", "Todo", "unstarted", "2026-12-12T09:00:00.000Z", `"parent":{"id":"p2","identifier":"AET-9"}`, "", false) +
		`],"pageInfo":{"hasNextPage":false,"endCursor":"p1"}}}`
	c, _ := boardClient(t, func(gqlReq) string {
		return relationError(page, `["issues","nodes",0,"parent"]`)
	})
	issues, _, err := c.Changes(context.Background(), tracker.Cursor{})
	if err != nil || len(issues) != 2 {
		t.Fatalf("Changes = %+v, %v; want both issues", issues, err)
	}
	if issues[0].Parent != "" || issues[0].Held || issues[1].Parent != "AET-9" {
		t.Errorf("issues = %+v; want AET-1 with no parent, not held, and AET-2 under AET-9", issues)
	}

	c, _ = boardClient(t, func(gqlReq) string {
		return relationError(`{"issue":`+adapterNodeJSON("i1", "AET-1", "Todo", "unstarted", "2026-12-12T09:00:00.000Z", `"parent":{"id":"p1","identifier":""}`, "", false)+`}`,
			`["issue","parent"]`)
	})
	one, err := c.Issues(context.Background(), []string{"AET-1"}, false)
	if err != nil || len(one) != 1 || one[0].Parent != "" || one[0].Held {
		t.Fatalf("Issues = %+v, %v; want AET-1 with no parent, not held", one, err)
	}
}

func TestSnapshotQuery(t *testing.T) {
	since := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	c, seen := boardClient(t, func(q gqlReq) string {
		if q.Variables["after"] == nil {
			return boardPage(adapterNodeJSON("i1", "AET-1", "Todo", "unstarted", "2026-12-12T09:00:00.000Z", "", "", false), true, "p2")
		}
		return boardPage(adapterNodeJSON("i2", "AET-2", "Todo", "unstarted", "2026-12-12T09:00:00.000Z", "", "", false), false, "")
	})
	issues, err := c.Snapshot(context.Background(), since)
	if err != nil || len(issues) != 2 {
		t.Fatalf("Snapshot = %+v, %v; want both pages' issues", issues, err)
	}
	q := (*seen)[0]
	for _, want := range []string{
		"team:{key:{eq:$key}}",
		"or:[{completedAt:{null:true},canceledAt:{null:true}},{completedAt:{gte:$since}},{canceledAt:{gte:$since}}]",
		"pageInfo{hasNextPage endCursor}",
	} {
		if !strings.Contains(q.Query, want) {
			t.Errorf("query lacks %q: %s", want, q.Query)
		}
	}
	if q.Variables["since"] != "2026-12-12T00:00:00Z" || q.Variables["first"] != float64(adapterPageSize) {
		t.Errorf("variables = %v", q.Variables)
	}
}

func TestIssues(t *testing.T) {
	archived := `"archivedAt":"2026-12-01T00:00:00.000Z"`
	nodes := map[string]string{
		"AET-1": adapterNodeJSON("i1", "AET-1", "Todo", "unstarted", "2026-12-12T09:00:00.000Z", "", "", false),
		// archived when it was completed
		"AET-2": strings.Replace(adapterNodeJSON("i2", "AET-2", "Done", "completed", "2026-12-12T09:00:00.000Z", "", "", false), `"archivedAt":null`, archived, 1),
		// in the trash, which archives it too
		"AET-3": strings.Replace(strings.Replace(adapterNodeJSON("i3", "AET-3", "Todo", "unstarted", "2026-12-12T09:00:00.000Z", "", "", false),
			`"archivedAt":null`, archived, 1), `"trashed":null`, `"trashed":true`, 1),
		// moved to another team: the old key reads it under its new one
		"OLD-4": strings.Replace(adapterNodeJSON("i4", "OPS-9", "Todo", "unstarted", "2026-12-12T09:00:00.000Z", "", "", false),
			`"previousIdentifiers":[]`, `"previousIdentifiers":["OLD-4"]`, 1),
	}
	nodes["i1"] = nodes["AET-1"] // by Linear id
	handle := func(q gqlReq) string {
		if n, ok := nodes[q.Variables["id"].(string)]; ok {
			return oneIssue(n)
		}
		return notFound
	}
	keys := func(is []tracker.Issue) []string {
		var out []string
		for _, i := range is {
			out = append(out, i.Key)
		}
		return out
	}

	c, seen := boardClient(t, handle)
	got, err := c.Issues(context.Background(), []string{"AET-1", "AET-2", "AET-3", "OLD-4", "AET-404", "i1"}, false)
	if err != nil {
		t.Fatalf("Issues: %v", err)
	}
	if want := []string{"AET-1", "AET-3", "OPS-9"}; !slices.Equal(keys(got), want) {
		t.Errorf("Issues(archived false) = %v; want %v: the archived one left out, the trashed one kept, the missing one skipped, AET-1 once", keys(got), want)
	}
	if len(*seen) != 6 {
		t.Errorf("calls = %d; want one a key", len(*seen))
	}
	q := (*seen)[0]
	if !strings.Contains(q.Query, "issue(id:$id)") || q.Variables["nested"] != float64(nestedFirst) {
		t.Errorf("query = %s, %v", q.Query, q.Variables)
	}
	for _, is := range got {
		if is.Trashed != (is.Key == "AET-3") {
			t.Errorf("%s Trashed = %t", is.Key, is.Trashed)
		}
		if is.Key == "OPS-9" && (is.ID != "i4" || !slices.Equal(is.PreviousKeys, []string{"OLD-4"})) {
			t.Errorf("moved issue = %+v; want its id and its old key", is)
		}
	}

	c, _ = boardClient(t, handle)
	got, err = c.Issues(context.Background(), []string{"AET-2", "AET-3"}, true)
	if err != nil || !slices.Equal(keys(got), []string{"AET-2", "AET-3"}) {
		t.Fatalf("Issues(archived true) = %v, %v; want both", keys(got), err)
	}
	if got[0].Status != status.RoleDone {
		t.Errorf("archived done issue status = %q", got[0].Status)
	}
}

func TestIssuesError(t *testing.T) {
	c, _ := boardClient(t, func(gqlReq) string { return `{"errors":[{"message":"boom"}]}` })
	if _, err := c.Issues(context.Background(), []string{"AET-1"}, true); err == nil {
		t.Fatal("Issues: want the API's error, not a skip")
	}
}

func TestPushMoves(t *testing.T) {
	for _, tc := range []struct {
		status status.BoardRole
		state  string
	}{
		{status.RoleReady, "s-todo"}, {status.RoleInProgress, "s-prog"}, {status.RoleInReview, "s-rev"},
		{status.RoleNeedsInput, "s-ni"}, {status.RoleBlocked, "s-block"}, {status.RoleDone, "s-done"},
	} {
		t.Run(string(tc.status), func(t *testing.T) {
			c, seen := boardClient(t, func(gqlReq) string { return `{"data":{"issueUpdate":{"success":true}}}` })
			if err := c.Push(context.Background(), tracker.Op{Key: "AET-1", Issue: "i1", Status: tc.status}); err != nil {
				t.Fatalf("Push: %v", err)
			}
			if len(*seen) != 1 {
				t.Fatalf("calls = %d; want 1", len(*seen))
			}
			q := (*seen)[0]
			if !strings.Contains(q.Query, "issueUpdate") || q.Variables["id"] != "i1" || q.Variables["stateId"] != tc.state {
				t.Errorf("request = %s %v; want issueUpdate of i1 to %s", q.Query, q.Variables, tc.state)
			}
		})
	}
}

func TestPushByKey(t *testing.T) {
	c, seen := boardClient(t, func(gqlReq) string { return `{"data":{"issueUpdate":{"success":true}}}` })
	if err := c.Push(context.Background(), tracker.Op{Key: "AET-1", Status: status.RoleDone}); err != nil {
		t.Fatalf("Push: %v", err)
	}
	if (*seen)[0].Variables["id"] != "AET-1" {
		t.Errorf("id = %v; want the key when the op has no id", (*seen)[0].Variables["id"])
	}
}

func TestPushComment(t *testing.T) {
	c, seen := boardClient(t, func(gqlReq) string { return `{"data":{"commentCreate":{"success":true}}}` })
	if err := c.Push(context.Background(), tracker.Op{Key: "AET-1", Issue: "i1", Comment: "raise failed"}); err != nil {
		t.Fatalf("Push: %v", err)
	}
	q := (*seen)[0]
	if len(*seen) != 1 || !strings.Contains(q.Query, "commentCreate") || q.Variables["issueId"] != "i1" || q.Variables["body"] != "raise failed" {
		t.Errorf("requests = %+v; want one commentCreate on i1", *seen)
	}
}

func TestPushFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		op    tracker.Op
		reply string
		calls int
	}{
		"both":           {tracker.Op{Key: "AET-1", Status: status.RoleDone, Comment: "x"}, "", 0},
		"neither":        {tracker.Op{Key: "AET-1"}, "", 0},
		"no issue":       {tracker.Op{Status: status.RoleDone}, "", 0},
		"canceled":       {tracker.Op{Key: "AET-1", Status: status.RoleCanceled}, "", 0},
		"unmapped":       {tracker.Op{Key: "AET-1", Status: status.RoleUnmapped}, "", 0},
		"move refused":   {tracker.Op{Key: "AET-1", Status: status.RoleDone}, `{"data":{"issueUpdate":{"success":false}}}`, 1},
		"comment failed": {tracker.Op{Key: "AET-1", Comment: "x"}, `{"data":{"commentCreate":{"success":false}}}`, 1},
		"api error":      {tracker.Op{Key: "AET-1", Comment: "x"}, `{"errors":[{"message":"boom"}]}`, 1},
	} {
		t.Run(name, func(t *testing.T) {
			c, seen := boardClient(t, func(gqlReq) string { return tc.reply })
			if err := c.Push(context.Background(), tc.op); err == nil {
				t.Fatal("Push: want an error")
			}
			if len(*seen) != tc.calls {
				t.Errorf("calls = %d; want %d", len(*seen), tc.calls)
			}
		})
	}
}

// rateLimitedClient is a Client whose calls after New get resp's status,
// headers and body.
func rateLimitedClient(t *testing.T, code int, h http.Header, body string) (*Client, *int) {
	t.Helper()
	calls := 0
	c := newTestClient(t, func(*http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return jsonResp(statesResponse), nil
		}
		return &http.Response{StatusCode: code, Header: h, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	return c, &calls
}

const rateLimited = `{"errors":[{"message":"Rate limit exceeded","extensions":{"code":"RATELIMITED"}}]}`

func TestRateLimit(t *testing.T) {
	reset := time.Now().Add(90 * time.Second)
	for name, tc := range map[string]struct {
		code     int
		h        http.Header
		body     string
		min, max time.Duration
	}{
		"requests used up": {http.StatusBadRequest, http.Header{
			"X-Ratelimit-Requests-Remaining": {"0"}, "X-Ratelimit-Requests-Reset": {strconv.FormatInt(reset.UnixMilli(), 10)},
			"X-Ratelimit-Complexity-Remaining": {"500"}, "X-Ratelimit-Complexity-Reset": {strconv.FormatInt(reset.Add(time.Hour).UnixMilli(), 10)},
		}, rateLimited, 80 * time.Second, 90 * time.Second},
		"complexity used up": {http.StatusBadRequest, http.Header{
			"X-Ratelimit-Complexity-Remaining": {"0"}, "X-Ratelimit-Complexity-Reset": {strconv.FormatInt(reset.UnixMilli(), 10)},
		}, rateLimited, 80 * time.Second, 90 * time.Second},
		"reset passed":    {http.StatusBadRequest, http.Header{"X-Ratelimit-Requests-Remaining": {"0"}, "X-Ratelimit-Requests-Reset": {"1000"}}, rateLimited, time.Second, time.Second},
		"429 retry-after": {http.StatusTooManyRequests, http.Header{"Retry-After": {"7"}}, "", 7 * time.Second, 7 * time.Second},
		"complexity refused, not used up": {http.StatusBadRequest, http.Header{
			"X-Ratelimit-Requests-Remaining": {"4000"}, "X-Ratelimit-Requests-Reset": {strconv.FormatInt(reset.Add(time.Hour).UnixMilli(), 10)},
			"X-Ratelimit-Complexity-Remaining": {"1200"}, "X-Ratelimit-Complexity-Reset": {strconv.FormatInt(reset.UnixMilli(), 10)},
		}, rateLimited, 80 * time.Second, 90 * time.Second},
		"no hint":         {http.StatusBadRequest, http.Header{}, rateLimited, time.Minute, time.Minute},
		"in a 200 errors": {http.StatusOK, http.Header{}, rateLimited, time.Minute, time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := rateLimitedClient(t, tc.code, tc.h, tc.body)
			_, _, err := c.Changes(context.Background(), tracker.Cursor{})
			rl, ok := errors.AsType[*tracker.RateLimitError](err)
			if !ok {
				t.Fatalf("Changes = %v; want a *tracker.RateLimitError", err)
			}
			if rl.Service != tracker.KindLinear || rl.RetryAfter < tc.min || rl.RetryAfter > tc.max {
				t.Errorf("RateLimitError = %+v; want linear, RetryAfter in [%v, %v]", rl, tc.min, tc.max)
			}
		})
	}
}

// Any other refusal keeps today's error.
func TestNonRateLimitHTTPError(t *testing.T) {
	c, _ := rateLimitedClient(t, http.StatusBadRequest, http.Header{}, `{"errors":[{"message":"bad","extensions":{"code":"INPUT_ERROR"}}]}`)
	_, _, err := c.Changes(context.Background(), tracker.Cursor{})
	if err == nil || err.Error() != "linear: http 400" {
		t.Fatalf("Changes = %v; want linear: http 400", err)
	}
}

// Every adapter call goes through the gate: a rate limit on one closes it
// for the next, which then waits and makes no call.
func TestAdapterCallsGoThroughTheGate(t *testing.T) {
	calls := []func(context.Context, *Client) error{
		func(ctx context.Context, c *Client) error { _, _, err := c.Changes(ctx, tracker.Cursor{}); return err },
		func(ctx context.Context, c *Client) error { _, err := c.Snapshot(ctx, time.Time{}); return err },
		func(ctx context.Context, c *Client) error {
			_, err := c.Issues(ctx, []string{"AET-1"}, true)
			return err
		},
		func(ctx context.Context, c *Client) error { _, err := c.Comments(ctx, "AET-1"); return err },
		func(ctx context.Context, c *Client) error {
			return c.Push(ctx, tracker.Op{Key: "AET-1", Status: status.RoleDone})
		},
		func(ctx context.Context, c *Client) error { return c.Push(ctx, tracker.Op{Key: "AET-1", Comment: "x"}) },
	}
	for i, call := range calls {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			c, n := rateLimitedClient(t, http.StatusTooManyRequests, http.Header{"Retry-After": {"60"}}, "")
			g := tracker.NewGate()
			c.SetGate(g)
			if err := call(context.Background(), c); !isRateLimit(err) {
				t.Fatalf("first call = %v; want a rate limit", err)
			}
			if g.Until().IsZero() {
				t.Fatal("the rate limit left the gate open")
			}
			before := *n
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			defer cancel()
			if err := call(ctx, c); !errors.Is(err, context.DeadlineExceeded) || *n != before {
				t.Fatalf("second call = %v after %d more requests; want it held at the gate", err, *n-before)
			}
		})
	}
}

func isRateLimit(err error) bool {
	_, ok := errors.AsType[*tracker.RateLimitError](err)
	return ok
}

// Outside the adapter a rate limit is the error it is today.
func TestTrackerCallsKeepTodaysRateLimitError(t *testing.T) {
	c, _ := rateLimitedClient(t, http.StatusTooManyRequests, http.Header{"Retry-After": {"7"}}, "")
	if _, err := c.ListReady(context.Background()); err == nil || isRateLimit(err) || err.Error() != "linear: http 429" {
		t.Fatalf("ListReady = %v; want linear: http 429", err)
	}
}
