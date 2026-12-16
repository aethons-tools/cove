package linear

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/kit"
)

// rtFunc is a fake http.RoundTripper returning canned responses per request.
type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jsonResp(body string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}

func testCfg() kit.LinearTracker {
	return kit.LinearTracker{
		Team:             "AET",
		ClassLabelPrefix: "class:",
		States: kit.StateMap{
			Ready: "Todo", InProgress: "In Progress", InReview: "In Review",
			Done: "Done", NeedsInput: "Needs Input", Blocked: "Backlog",
		},
	}
}

// statesResponse is the workflowStates payload New fetches at construction.
const statesResponse = `{"data":{"workflowStates":{"nodes":[
 {"id":"s-todo","name":"Todo","type":"unstarted"},
 {"id":"s-prog","name":"In Progress","type":"started"},
 {"id":"s-rev","name":"In Review","type":"started"},
 {"id":"s-done","name":"Done","type":"completed"},
 {"id":"s-ni","name":"Needs Input","type":"unstarted"},
 {"id":"s-block","name":"Backlog","type":"backlog"}]}}}`

func newTestClient(t *testing.T, rt rtFunc) *Client {
	t.Helper()
	c, err := New(testCfg(), "tok", &http.Client{Transport: rt})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return c
}

// F6: a zero tracker (no team) is a soft error before any network call,
// never a panic or a query for team "".
func TestNewRejectsZeroTracker(t *testing.T) {
	called := false
	_, err := New(kit.LinearTracker{}, "tok", &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		called = true
		return jsonResp(statesResponse), nil
	})})
	if err == nil || !strings.Contains(err.Error(), "no linear tracker configured") {
		t.Fatalf("New(zero tracker) = %v; want the no-tracker error", err)
	}
	if called {
		t.Fatal("New(zero tracker) made a network call")
	}
}

func TestNewFetchesStateMapAndAuthHeader(t *testing.T) {
	var sawAuth string
	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		sawAuth = r.Header.Get("Authorization")
		return jsonResp(statesResponse), nil
	})
	if sawAuth != "tok" {
		t.Fatalf("Authorization = %q; want tok", sawAuth)
	}
	if c.stateID[scheduler.RoleInReview] != "s-rev" {
		t.Fatalf("RoleInReview id = %q; want s-rev", c.stateID[scheduler.RoleInReview])
	}
}

func TestTransitionSendsIssueUpdate(t *testing.T) {
	var body map[string]any
	calls := 0
	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return jsonResp(statesResponse), nil // New's fetch
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		return jsonResp(`{"data":{"issueUpdate":{"success":true}}}`), nil
	})
	if err := c.Transition(context.Background(), "i1", scheduler.RoleInReview); err != nil {
		t.Fatalf("Transition: %v", err)
	}
	q, _ := body["query"].(string)
	vars, _ := body["variables"].(map[string]any)
	if !strings.Contains(q, "issueUpdate") {
		t.Fatalf("query missing issueUpdate: %s", q)
	}
	if vars["stateId"] != "s-rev" || vars["id"] != "i1" {
		t.Fatalf("variables = %v; want id=i1 stateId=s-rev", vars)
	}
}

func TestPostCommentSendsCommentCreate(t *testing.T) {
	var body map[string]any
	calls := 0
	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return jsonResp(statesResponse), nil
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		return jsonResp(`{"data":{"commentCreate":{"success":true}}}`), nil
	})
	if err := c.PostComment(context.Background(), "i9", "hello"); err != nil {
		t.Fatalf("PostComment: %v", err)
	}
	vars, _ := body["variables"].(map[string]any)
	if vars["issueId"] != "i9" || vars["body"] != "hello" {
		t.Fatalf("variables = %v; want issueId=i9 body=hello", vars)
	}
}

func TestListReadyParsesIssuesAndClass(t *testing.T) {
	const resp = `{"data":{"issues":{"nodes":[
	 {"id":"i1","identifier":"AET-1","title":"T1","url":"https://linear.app/aet/issue/AET-1","description":"D1","labels":{"nodes":[{"name":"class:implement"},{"name":"p1"}]}}
	]}}}`
	calls := 0
	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return jsonResp(statesResponse), nil
		}
		return jsonResp(resp), nil
	})
	got, err := c.ListReady(context.Background())
	if err != nil {
		t.Fatalf("ListReady: %v", err)
	}
	if len(got) != 1 || got[0].Identifier != "AET-1" || got[0].Class != "implement" || got[0].URL != "https://linear.app/aet/issue/AET-1" {
		t.Fatalf("ListReady = %+v; want one AET-1 with class implement and its URL", got)
	}
}

// runReadyGated drives ListReady with canned responses: the state map (at New),
// then the READY-issues query, then the authoritative blocker-state lookup.
func runReadyGated(t *testing.T, ready, blockerStates string) []scheduler.Issue {
	t.Helper()
	calls := 0
	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		switch calls {
		case 1:
			return jsonResp(statesResponse), nil
		case 2:
			return jsonResp(ready), nil
		default:
			return jsonResp(blockerStates), nil
		}
	})
	got, err := c.ListReady(context.Background())
	if err != nil {
		t.Fatalf("ListReady: %v", err)
	}
	return got
}

func TestListReadyDispatchesOnlyWhenBlockersDone(t *testing.T) {
	// Both are in READY. b1's sole blocker is Done → dispatchable. b2's blocker is
	// still In Review (started) → held: a dependency is satisfied ONLY at Done
	// (COV-56/COV-65). Doneness comes from the authoritative id→state lookup.
	const ready = `{"data":{"issues":{"nodes":[
	 {"id":"b1","identifier":"AET-B1","title":"","description":"","labels":{"nodes":[]},
	  "inverseRelations":{"nodes":[{"type":"blocks","issue":{"id":"blk1"},"relatedIssue":{"id":"b1"}}]}},
	 {"id":"b2","identifier":"AET-B2","title":"","description":"","labels":{"nodes":[]},
	  "inverseRelations":{"nodes":[{"type":"blocks","issue":{"id":"blk2"},"relatedIssue":{"id":"b2"}}]}}
	]}}}`
	const blockerStates = `{"data":{"issues":{"nodes":[
	 {"id":"blk1","state":{"type":"completed"}},
	 {"id":"blk2","state":{"type":"started"}}
	]}}}`
	got := runReadyGated(t, ready, blockerStates)
	if len(got) != 1 || got[0].ID != "b1" {
		t.Fatalf("ListReady = %+v; want only b1 (its blocker is Done)", got)
	}
}

// A READY issue with more relations than one read gives is held: a blocker
// may be among the unread ones.
func TestListReadyHoldsOnUnreadRelations(t *testing.T) {
	const ready = `{"data":{"issues":{"nodes":[
	 {"id":"m1","identifier":"AET-M1","title":"","description":"","labels":{"nodes":[]},
	  "inverseRelations":{"nodes":[{"type":"blocks","issue":{"id":"blk1"},"relatedIssue":{"id":"m1"}}],"pageInfo":{"hasNextPage":true}}}
	]}}}`
	got := runReadyGated(t, ready, `{"data":{"issues":{"nodes":[{"id":"blk1","state":{"type":"completed"}}]}}}`)
	if len(got) != 0 {
		t.Fatalf("ListReady = %+v; want m1 held (its relations weren't all read)", got)
	}
}

// The blocker lookup includes archived issues: Linear archives completed
// issues on its own, and such a blocker is done, not missing.
func TestListReadyBlockerLookupIncludesArchived(t *testing.T) {
	calls := 0
	var lookup string
	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		switch calls {
		case 1:
			return jsonResp(statesResponse), nil
		case 2:
			return jsonResp(`{"data":{"issues":{"nodes":[{"id":"a1","identifier":"AET-A1","labels":{"nodes":[]},
			 "inverseRelations":{"nodes":[{"type":"blocks","issue":{"id":"blk1"},"relatedIssue":{"id":"a1"}}]}}]}}}`), nil
		}
		raw, _ := io.ReadAll(r.Body)
		lookup = string(raw)
		return jsonResp(`{"data":{"issues":{"nodes":[{"id":"blk1","state":{"type":"completed"}}]}}}`), nil
	})
	if _, err := c.ListReady(context.Background()); err != nil {
		t.Fatalf("ListReady: %v", err)
	}
	if !strings.Contains(lookup, "includeArchived:true") {
		t.Errorf("blocker lookup = %s; want archived issues included", lookup)
	}
}

// A READY issue with NO blockers is dispatchable — and the blocker lookup is not
// even needed. (No third request is made when there are no blocker ids.)
func TestListReadyDispatchesUnblockedIssue(t *testing.T) {
	const ready = `{"data":{"issues":{"nodes":[
	 {"id":"free","identifier":"AET-FREE","title":"","description":"","labels":{"nodes":[{"name":"class:implement"}]},
	  "inverseRelations":{"nodes":[]}}
	]}}}`
	// blockerStates would only be used if there were blocker ids; there are none.
	got := runReadyGated(t, ready, `{"data":{"issues":{"nodes":[]}}}`)
	if len(got) != 1 || got[0].ID != "free" || got[0].Class != "implement" {
		t.Fatalf("ListReady = %+v; want the unblocked free issue", got)
	}
}

// A mid-chain completion must not cascade: with a grandparent Done but the direct
// blocker not, only the direct dependent is dispatchable (COV-56).
func TestListReadyDoesNotCascadeMultiLevel(t *testing.T) {
	// c2 blocked by c1 (Done); c3 blocked by c2 (not Done). Only c2 dispatchable.
	// c2 is both a READY issue and c3's blocker; the authoritative lookup reports
	// c2's real state (not completed), so its done-ness can't leak to c3.
	const ready = `{"data":{"issues":{"nodes":[
	 {"id":"c2","identifier":"AET-C2","title":"","description":"","labels":{"nodes":[]},
	  "inverseRelations":{"nodes":[{"type":"blocks","issue":{"id":"c1"},"relatedIssue":{"id":"c2"}}]}},
	 {"id":"c3","identifier":"AET-C3","title":"","description":"","labels":{"nodes":[]},
	  "inverseRelations":{"nodes":[{"type":"blocks","issue":{"id":"c2"},"relatedIssue":{"id":"c3"}}]}}
	]}}}`
	const blockerStates = `{"data":{"issues":{"nodes":[
	 {"id":"c1","state":{"type":"completed"}},
	 {"id":"c2","state":{"type":"started"}}
	]}}}`
	got := runReadyGated(t, ready, blockerStates)
	if len(got) != 1 || got[0].ID != "c2" {
		t.Fatalf("ListReady = %+v; want only c2 (c3 held — its blocker c2 is not Done)", got)
	}
}

// A READY issue whose blocker id resolves to nothing (deleted/missing) is held,
// not dispatched on a phantom satisfied dependency.
func TestListReadyHoldsOnMissingBlocker(t *testing.T) {
	const ready = `{"data":{"issues":{"nodes":[
	 {"id":"d1","identifier":"AET-D1","title":"","description":"","labels":{"nodes":[]},
	  "inverseRelations":{"nodes":[{"type":"blocks","issue":{"id":"gone"},"relatedIssue":{"id":"d1"}}]}}
	]}}}`
	const blockerStates = `{"data":{"issues":{"nodes":[]}}}`
	if got := runReadyGated(t, ready, blockerStates); len(got) != 0 {
		t.Fatalf("ListReady = %+v; want none (blocker missing → not satisfied)", got)
	}
}

func TestIssueByIdentifierSendsIdentifierAsVariable(t *testing.T) {
	const resp = `{"data":{"issue":{"id":"i-internal-42"}}}`
	var body map[string]any
	calls := 0
	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return jsonResp(statesResponse), nil
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		return jsonResp(resp), nil
	})
	got, err := c.IssueByIdentifier(context.Background(), "AET-42")
	if err != nil {
		t.Fatalf("IssueByIdentifier: %v", err)
	}
	if got != "i-internal-42" {
		t.Fatalf("IssueByIdentifier = %q; want i-internal-42", got)
	}
	q, _ := body["query"].(string)
	vars, _ := body["variables"].(map[string]any)
	if strings.Contains(q, "AET-42") {
		t.Fatalf("identifier was concatenated into the query string: %s", q)
	}
	if vars["id"] != "AET-42" {
		t.Fatalf("variables = %v; want id=AET-42 passed as a GraphQL variable", vars)
	}
}

func TestIssueByIdentifierNotFound(t *testing.T) {
	calls := 0
	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return jsonResp(statesResponse), nil
		}
		return jsonResp(`{"data":{"issue":null}}`), nil
	})
	_, err := c.IssueByIdentifier(context.Background(), "AET-999")
	if err == nil {
		t.Fatalf("IssueByIdentifier: want error for not-found identifier, got nil")
	}
	if !strings.Contains(err.Error(), "AET-999") {
		t.Fatalf("error = %v; want it to mention the identifier AET-999", err)
	}
}

func TestCommentFeedParsesAndSendsVars(t *testing.T) {
	var gotVars map[string]any
	calls := 0
	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return jsonResp(statesResponse), nil // New's fetch
		}
		var body struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		gotVars = body.Variables
		resp := `{"data":{"comments":{"nodes":[
			{"id":"c1","body":"please hold","createdAt":"2026-09-14T10:00:00.000Z","user":{"displayName":"Brent"},"issue":{"identifier":"ACME-42"},"parent":null},
			{"id":"c2","body":"why?","createdAt":"2026-09-14T11:00:00.000Z","user":{"displayName":"Brent"},"issue":{"identifier":"ACME-42"},"parent":{"id":"c1"}}
		]}}}`
		return jsonResp(resp), nil
	})
	since := time.Date(2026, 9, 14, 9, 0, 0, 0, time.UTC)
	got, err := c.CommentFeed(context.Background(), since, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 ||
		got[0].ID != "c1" || got[0].Author != "Brent" || got[0].IssueIdentifier != "ACME-42" || got[0].ParentID != "" ||
		got[1].ParentID != "c1" || got[1].Body != "why?" {
		t.Fatalf("parse: %+v", got)
	}
	if got[0].CreatedAt.IsZero() {
		t.Fatal("CreatedAt must parse")
	}
	// team key + since + first are sent as variables
	if gotVars["key"] == nil || gotVars["since"] == nil || gotVars["first"] == nil {
		t.Fatalf("missing vars: %v", gotVars)
	}
}

func TestViewerReturnsUserID(t *testing.T) {
	calls := 0
	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return jsonResp(statesResponse), nil // New's fetch
		}
		return jsonResp(`{"data":{"viewer":{"id":"u-jam","displayName":"jam-bot"}}}`), nil
	})
	id, err := c.Viewer(context.Background())
	if err != nil || id != "u-jam" {
		t.Fatalf("viewer=%q err=%v; want the user id", id, err)
	}
}

func TestCommentsParsesThread(t *testing.T) {
	const resp = `{"data":{"issue":{"comments":{"nodes":[
	 {"body":"hi","user":{"displayName":"brent"}},
	 {"body":"yo","user":{"displayName":"agent"}}]}}}}`
	calls := 0
	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return jsonResp(statesResponse), nil
		}
		return jsonResp(resp), nil
	})
	got, err := c.Comments(context.Background(), "i1")
	if err != nil {
		t.Fatalf("Comments: %v", err)
	}
	if len(got) != 2 || got[0].Author != "brent" || got[1].Body != "yo" {
		t.Fatalf("Comments = %+v", got)
	}
}

func TestNewDefaultsDispatchPrefix(t *testing.T) {
	// testCfg leaves DispatchLabelPrefix empty, as a Jam serve config may.
	// New must still default the prefix so the dispatch gate is active, not open.
	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		return jsonResp(statesResponse), nil
	})
	if c.dispatchPrefix != "dispatch:" {
		t.Fatalf("dispatchPrefix = %q; want \"dispatch:\" (defaulted)", c.dispatchPrefix)
	}
}

// ListReady returns issues in dispatch order: Urgent, High, Medium, Low, then
// No priority (Linear's 0) last; the oldest first within a priority (COV-713).
func TestListReadyOrdersByPriorityThenAge(t *testing.T) {
	node := func(id string, prio int, created string) string {
		return `{"id":"` + id + `","identifier":"AET-` + id + `","title":"","description":"","priority":` + strconv.Itoa(prio) +
			`,"createdAt":"` + created + `","labels":{"nodes":[]},"inverseRelations":{"nodes":[]}}`
	}
	ready := `{"data":{"issues":{"nodes":[` + strings.Join([]string{
		node("none", 0, "2026-12-01T00:00:00Z"),
		node("low", 4, "2026-12-02T00:00:00Z"),
		node("urgent-new", 1, "2026-12-05T00:00:00Z"),
		node("medium", 3, "2026-12-03T00:00:00Z"),
		node("urgent-old", 1, "2026-12-04T00:00:00Z"),
		node("high", 2, "2026-12-06T00:00:00Z"),
	}, ",") + `]}}}`
	got := runReadyGated(t, ready, `{"data":{"issues":{"nodes":[]}}}`)
	var ids []string
	for _, i := range got {
		ids = append(ids, i.ID)
	}
	want := []string{"urgent-old", "urgent-new", "high", "medium", "low", "none"}
	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("ListReady order = %v; want %v", ids, want)
	}
}

// ListReady reads every page of ready issues, so an Urgent issue past the
// first page is still returned, and first (COV-715).
func TestListReadyPagesAndOrdersAcrossPages(t *testing.T) {
	node := func(id string, prio int, created string) string {
		return `{"id":"` + id + `","identifier":"AET-` + id + `","title":"","description":"","priority":` + strconv.Itoa(prio) +
			`,"createdAt":"` + created + `","labels":{"nodes":[]},"inverseRelations":{"nodes":[]}}`
	}
	var first []string
	for i := range boardPageSize {
		first = append(first, node("low"+strconv.Itoa(i), 4, "2026-12-01T00:00:00Z"))
	}
	pages := []string{
		`{"data":{"issues":{"nodes":[` + strings.Join(first, ",") + `],"pageInfo":{"hasNextPage":true,"endCursor":"c1"}}}}`,
		`{"data":{"issues":{"nodes":[` + node("urgent", 1, "2026-12-05T00:00:00Z") + `],"pageInfo":{"hasNextPage":false,"endCursor":"c2"}}}}`,
	}
	var vars []map[string]any
	calls := 0
	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			return jsonResp(statesResponse), nil
		}
		var q struct {
			Variables map[string]any `json:"variables"`
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		vars = append(vars, q.Variables)
		return jsonResp(pages[calls-2]), nil
	})
	got, err := c.ListReady(context.Background())
	if err != nil {
		t.Fatalf("ListReady: %v", err)
	}
	if len(got) != boardPageSize+1 {
		t.Fatalf("ListReady = %d issues; want %d", len(got), boardPageSize+1)
	}
	if got[0].ID != "urgent" {
		t.Fatalf("ListReady first = %+v; want the Urgent one from page 2", got[0])
	}
	if len(vars) != 2 || vars[0]["first"] != float64(boardPageSize) || vars[0]["after"] != nil || vars[1]["after"] != "c1" {
		t.Fatalf("page variables = %v; want first %d, then after c1", vars, boardPageSize)
	}
}

// The blocker-state lookup asks in chunks of blockerChunk, so a blocker past
// Linear's default page is still resolved (COV-715).
func TestListReadyLooksUpBlockersInChunks(t *testing.T) {
	var rels []string
	for i := range blockerChunk + 1 {
		rels = append(rels, `{"type":"blocks","issue":{"id":"b`+strconv.Itoa(i)+`"},"relatedIssue":{"id":"x"}}`)
	}
	ready := `{"data":{"issues":{"nodes":[{"id":"x","identifier":"AET-x","title":"","description":"","labels":{"nodes":[]},"inverseRelations":{"nodes":[` +
		strings.Join(rels, ",") + `]}}]}}}`
	var lookups int
	calls := 0
	c := newTestClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		switch calls {
		case 1:
			return jsonResp(statesResponse), nil
		case 2:
			return jsonResp(ready), nil
		}
		lookups++
		var q struct {
			Variables struct {
				IDs   []string `json:"ids"`
				First int      `json:"first"`
			} `json:"variables"`
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if len(q.Variables.IDs) > blockerChunk || q.Variables.First != blockerChunk {
			t.Fatalf("lookup asked for %d ids, first %d; want at most %d, first %d", len(q.Variables.IDs), q.Variables.First, blockerChunk, blockerChunk)
		}
		var nodes []string
		for _, id := range q.Variables.IDs {
			nodes = append(nodes, `{"id":"`+id+`","state":{"type":"completed"}}`)
		}
		return jsonResp(`{"data":{"issues":{"nodes":[` + strings.Join(nodes, ",") + `]}}}`), nil
	})
	got, err := c.ListReady(context.Background())
	if err != nil {
		t.Fatalf("ListReady: %v", err)
	}
	if lookups != 2 || len(got) != 1 {
		t.Fatalf("lookups = %d, ListReady = %+v; want 2 lookups and x dispatched (all blockers Done)", lookups, got)
	}
}
