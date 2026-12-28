// Package linear is a Linear team as Jam's tracker.Tracker, and as its
// connection's tracker.Adapter (adapter.go): a small GraphQL client over the
// Linear API. Live calls are exercised by the integration-tagged test.
package linear

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/kit"
	"github.com/aethons-tools/cove/internal/logging"
	"github.com/aethons-tools/cove/internal/tracker"
)

const endpoint = "https://api.linear.app/graphql"

// Client talks to one Linear team. It satisfies tracker.Tracker and
// tracker.Adapter.
type Client struct {
	http           *http.Client
	token          string
	team           string
	prefix         string       // class label prefix
	dispatchPrefix string       // dispatch label prefix (gates which issues are raised)
	states         kit.StateMap // role → configured state name
	stateID        map[scheduler.Role]string
	gate           *tracker.Gate // the connection's rate-limit gate; nil: none (SetGate)
}

// New constructs a Client for the team lt names and resolves its state names
// to ids up front. A tracker with no team is an error, not a query for "".
func New(lt kit.LinearTracker, token string, httpc *http.Client) (*Client, error) {
	if lt.Team == "" {
		return nil, fmt.Errorf("linear: no linear tracker configured (empty team)")
	}
	if httpc == nil {
		httpc = http.DefaultClient
	}
	// Default the dispatch-label prefix: without it the prefix arrives empty
	// and the gate opens (every ready issue would be raised).
	dispatchPrefix := lt.DispatchLabelPrefix
	if dispatchPrefix == "" {
		dispatchPrefix = "dispatch:"
	}
	c := &Client{
		http: httpc, token: token,
		team:           lt.Team,
		prefix:         lt.ClassLabelPrefix,
		dispatchPrefix: dispatchPrefix,
		states:         lt.States,
	}
	if err := c.loadStates(context.Background()); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Client) loadStates(ctx context.Context) error {
	const q = `query($key:String!){workflowStates(filter:{team:{key:{eq:$key}}}){nodes{id name type}}}`
	var out struct {
		WorkflowStates struct {
			Nodes []struct{ ID, Name, Type string } `json:"nodes"`
		} `json:"workflowStates"`
	}
	if err := c.do(ctx, q, map[string]any{"key": c.team}, &out); err != nil {
		return err
	}
	byName := map[string]string{}
	for _, n := range out.WorkflowStates.Nodes {
		byName[n.Name] = n.ID
	}
	c.stateID = map[scheduler.Role]string{}
	roles := map[scheduler.Role]string{
		scheduler.RoleReady: c.states.Ready, scheduler.RoleInProgress: c.states.InProgress,
		scheduler.RoleInReview: c.states.InReview, scheduler.RoleDone: c.states.Done,
		scheduler.RoleNeedsInput: c.states.NeedsInput, scheduler.RoleBlocked: c.states.Blocked,
	}
	for role, name := range roles {
		id, ok := byName[name]
		if !ok {
			return fmt.Errorf("linear: team %s has no workflow state named %q (for role %d)", c.team, name, role)
		}
		c.stateID[role] = id
	}
	return nil
}

// do posts a GraphQL query and unmarshals data into out. An error the API
// answers with is an *apiError.
func (c *Client) do(ctx context.Context, query string, vars map[string]any, out any) error {
	return c.post(ctx, query, vars, out, false)
}

// post is do that, when limits is set, returns a rate limit as a
// *tracker.RateLimitError: the tracker adapter's calls (call) set it.
func (c *Client) post(ctx context.Context, query string, vars map[string]any, out any, limits bool) error {
	payload, _ := json.Marshal(map[string]any{"query": query, "variables": vars})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	var envelope struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message    string `json:"message"`
			Path       []any  `json:"path"`
			Extensions struct {
				Code string `json:"code"`
			} `json:"extensions"`
		} `json:"errors"`
	}
	decodeErr := json.Unmarshal(raw, &envelope)
	limited := resp.StatusCode == http.StatusTooManyRequests
	for _, e := range envelope.Errors {
		limited = limited || e.Extensions.Code == "RATELIMITED"
	}
	if limits && limited {
		return rateLimit(resp.Header, time.Now())
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("linear: http %d", resp.StatusCode)
	}
	if decodeErr != nil {
		return decodeErr
	}
	if len(envelope.Errors) > 0 {
		err := &apiError{Message: envelope.Errors[0].Message}
		var paths [][]any
		for _, e := range envelope.Errors {
			if !slices.Contains(e.Path, any("inverseRelations")) && !slices.Contains(e.Path, any("parent")) {
				return err
			}
			paths = append(paths, e.Path)
		}
		// Every error is on a relation or a parent: the rest of data may
		// still be read.
		err.RelationPaths = paths
		if out != nil && len(envelope.Data) > 0 && string(envelope.Data) != "null" {
			if jerr := json.Unmarshal(envelope.Data, out); jerr != nil {
				return jerr
			}
		}
		return err
	}
	if out != nil {
		return json.Unmarshal(envelope.Data, out)
	}
	return nil
}

// apiError is an error the Linear API answered a query with. When every
// error is on an issue's relations or parent (RelationPaths, each a GraphQL
// error path through "inverseRelations" or "parent", such as a blocker or a
// parent the token can't read),
// post still decodes the rest of data into out, so a caller can read the
// issues and hold the ones whose relations it didn't (relationsUnread).
type apiError struct {
	Message       string
	RelationPaths [][]any
}

func (e *apiError) Error() string { return "linear: " + e.Message }

// rateLimit reads when a Linear rate limit lifts: the latest reset (a Unix
// time in milliseconds) of the request and complexity limits it has used
// up, else Retry-After in seconds, else the complexity limit's reset (Linear
// refuses a costly query before that limit reaches 0), else a minute; at
// least a second.
func rateLimit(h http.Header, now time.Time) *tracker.RateLimitError {
	resetOf := func(kind string) (time.Duration, bool) {
		ms, err := strconv.ParseInt(h.Get("X-RateLimit-"+kind+"-Reset"), 10, 64)
		return time.UnixMilli(ms).Sub(now), err == nil
	}
	wait, reset := time.Duration(0), false
	for _, kind := range []string{"Requests", "Complexity"} {
		if h.Get("X-RateLimit-"+kind+"-Remaining") != "0" {
			continue
		}
		if d, ok := resetOf(kind); ok {
			wait, reset = max(wait, d), true
		}
	}
	if !reset {
		if s, err := strconv.Atoi(h.Get("Retry-After")); err == nil && s >= 0 {
			wait = time.Duration(s) * time.Second
		} else if d, ok := resetOf("Complexity"); ok {
			wait = d
		} else {
			wait = time.Minute
		}
	}
	return &tracker.RateLimitError{Service: tracker.KindLinear, RetryAfter: max(wait, time.Second)}
}

// Transition moves an issue to the state configured for role.
func (c *Client) Transition(ctx context.Context, issueID string, role scheduler.Role) error {
	id, ok := c.stateID[role]
	if !ok {
		return fmt.Errorf("linear: no state id for role %d", role)
	}
	const m = `mutation($id:String!,$stateId:String!){issueUpdate(id:$id,input:{stateId:$stateId}){success}}`
	var out struct{ IssueUpdate struct{ Success bool } }
	if err := c.do(ctx, m, map[string]any{"id": issueID, "stateId": id}, &out); err != nil {
		return err
	}
	if !out.IssueUpdate.Success {
		return fmt.Errorf("linear: issueUpdate reported failure for %s", issueID)
	}
	return nil
}

// PostComment adds a comment to an issue.
func (c *Client) PostComment(ctx context.Context, issueID, body string) error {
	const m = `mutation($issueId:String!,$body:String!){commentCreate(input:{issueId:$issueId,body:$body}){success}}`
	var out struct{ CommentCreate struct{ Success bool } }
	if err := c.do(ctx, m, map[string]any{"issueId": issueID, "body": body}, &out); err != nil {
		return err
	}
	if !out.CommentCreate.Success {
		return fmt.Errorf("linear: commentCreate reported failure for %s", issueID)
	}
	return nil
}

// issueNode is the shared GraphQL projection for an issue.
type issueNode struct {
	ID          string `json:"id"`
	Identifier  string `json:"identifier"`
	Title       string `json:"title"`
	URL         string `json:"url"`
	Description string `json:"description"`
	// Priority is Linear's 0 (No priority), 1 (Urgent) … 4 (Low); a Float in
	// its schema.
	Priority  float64   `json:"priority"`
	CreatedAt time.Time `json:"createdAt"`
	Labels    struct {
		Nodes []struct {
			Name string `json:"name"`
		} `json:"nodes"`
	} `json:"labels"`
	InverseRelations struct {
		Nodes []struct {
			Type  string `json:"type"`
			Issue struct {
				ID string `json:"id"`
			} `json:"issue"`
			RelatedIssue struct {
				ID string `json:"id"`
			} `json:"relatedIssue"`
		} `json:"nodes"`
		PageInfo struct {
			HasNextPage bool `json:"hasNextPage"`
		} `json:"pageInfo"`
	} `json:"inverseRelations"`
}

func (c *Client) toIssue(n issueNode) scheduler.Issue {
	names := make([]string, len(n.Labels.Nodes))
	for i, l := range n.Labels.Nodes {
		names[i] = l.Name
	}
	class, dispatchLabeled := scheduler.ClassifyLabels(names, c.prefix, c.dispatchPrefix)
	return scheduler.Issue{
		ID: n.ID, Identifier: n.Identifier, Title: n.Title, URL: n.URL,
		Description: n.Description, Class: class, DispatchLabeled: dispatchLabeled,
	}
}

// ListReady returns issues in the READY state that are dispatchable now: every
// "blocks" blocker has reached the Done (completed) state, or the issue has no
// blockers. Blocked-ness lives in the relationships, not the state — nothing
// promotes BLOCKED→READY or touches the backlog (COV-65). A READY issue still waiting on a blocker is simply not returned; it
// waits in READY until its blockers finish. An issue with more relations than
// one read gives (nestedFirst) is held too, with a warning: its blockers
// weren't all seen.
//
// A dependency is satisfied ONLY at Done — In Progress / In Review / Backlog do
// NOT count. Blocker doneness is resolved by a SEPARATE, authoritative id→state
// lookup (doneBlockers), never read from the relation projection, which proved
// unreliable and cascaded premature releases down multi-level chains (COV-56).
// The blocker is taken as the relation endpoint that isn't the issue itself,
// sidestepping any issue/relatedIssue ambiguity in how Linear presents an
// inverse relation.
//
// Every ready issue is read, page by page (readyNodes), and the issues come
// back in dispatch order (byPriority) across all pages: Urgent, High, Medium,
// Low, then No priority, the oldest first within each (COV-713). The
// Requisitioner claims in this order up to its cap.
func (c *Client) ListReady(ctx context.Context) ([]scheduler.Issue, error) {
	nodes, err := c.readyNodes(ctx)
	if err != nil {
		return nil, err
	}

	// Map each ready issue to its blocker ids, and union those ids for one
	// authoritative state lookup.
	blockersOf := make(map[string][]string, len(nodes))
	idSet := map[string]struct{}{}
	for _, n := range nodes {
		for _, rel := range n.InverseRelations.Nodes {
			if rel.Type != "blocks" {
				continue
			}
			blocker := rel.Issue.ID
			if blocker == "" || blocker == n.ID {
				blocker = rel.RelatedIssue.ID // the endpoint that isn't this issue
			}
			if blocker == "" || blocker == n.ID {
				continue
			}
			blockersOf[n.ID] = append(blockersOf[n.ID], blocker)
			idSet[blocker] = struct{}{}
		}
	}

	done, err := c.doneBlockers(ctx, idSet)
	if err != nil {
		return nil, err
	}

	slices.SortStableFunc(nodes, byPriority)
	var issues []scheduler.Issue
	for _, n := range nodes {
		dispatchable := !n.InverseRelations.PageInfo.HasNextPage
		if !dispatchable {
			logging.From(ctx).Warn("linear: holding an issue with more relations than one read gives",
				slog.String("issue", n.Identifier), slog.Int("read", nestedFirst))
		}
		for _, b := range blockersOf[n.ID] {
			if !done[b] {
				dispatchable = false
				break
			}
		}
		if dispatchable {
			issues = append(issues, c.toIssue(n))
		}
	}
	return issues, nil
}

// readyNodes reads every issue in the READY state, a page of boardPageSize at
// a time, so an issue past Linear's default first page is still seen
// (COV-715). Like ListBoard, it stops at maxBoardPages, logging that the cap
// left issues out.
func (c *Client) readyNodes(ctx context.Context) ([]issueNode, error) {
	const q = `query($key:String!,$state:String!,$first:Int!,$nested:Int!,$after:String){issues(first:$first,after:$after,filter:{team:{key:{eq:$key}},state:{name:{eq:$state}}}){nodes{id identifier title url description priority createdAt labels(first:$nested){nodes{name}} inverseRelations(first:$nested){nodes{type issue{id} relatedIssue{id}} pageInfo{hasNextPage}}} pageInfo{hasNextPage endCursor}}}`
	vars := map[string]any{"key": c.team, "state": c.states.Ready, "first": boardPageSize, "nested": nestedFirst}
	var nodes []issueNode
	for pages := 0; ; pages++ {
		if pages == maxBoardPages {
			logging.From(ctx).Warn("linear: more ready issues than the page cap reads; the rest are not dispatched",
				slog.String("team", c.team), slog.Int("pages", maxBoardPages))
			break
		}
		var out struct {
			Issues struct {
				Nodes    []issueNode `json:"nodes"`
				PageInfo struct {
					HasNextPage bool   `json:"hasNextPage"`
					EndCursor   string `json:"endCursor"`
				} `json:"pageInfo"`
			} `json:"issues"`
		}
		if err := c.do(ctx, q, vars, &out); err != nil {
			return nil, err
		}
		nodes = append(nodes, out.Issues.Nodes...)
		next := out.Issues.PageInfo.EndCursor
		if !out.Issues.PageInfo.HasNextPage || next == "" || next == vars["after"] {
			break
		}
		vars["after"] = next
	}
	return nodes, nil
}

// byPriority orders issues for dispatch: by priority, Urgent (1) first and
// No priority (0) after Low (4), then the oldest first.
func byPriority(a, b issueNode) int {
	rank := func(p float64) float64 {
		if p <= 0 {
			return math.MaxFloat64
		}
		return p
	}
	return cmp.Or(cmp.Compare(rank(a.Priority), rank(b.Priority)), a.CreatedAt.Compare(b.CreatedAt))
}

// doneBlockers looks the given issue ids up directly and returns the set in a
// completed (Done) state — the authoritative satisfied-dependency check. The
// lookup includes archived issues, so a blocker Linear archived after it was
// completed still counts as done, and asks in chunks of blockerChunk so no id
// falls off a default page. Ids the
// lookup doesn't return (deleted/inaccessible) are treated as NOT done, so a
// dependent stays blocked rather than releasing on a phantom blocker.
func (c *Client) doneBlockers(ctx context.Context, ids map[string]struct{}) (map[string]bool, error) {
	done := make(map[string]bool, len(ids))
	if len(ids) == 0 {
		return done, nil
	}
	list := make([]string, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	const q = `query($ids:[ID!],$first:Int!){issues(first:$first,includeArchived:true,filter:{id:{in:$ids}}){nodes{id state{type}}}}`
	for start := 0; start < len(list); start += blockerChunk {
		chunk := list[start:min(start+blockerChunk, len(list))]
		var out struct {
			Issues struct {
				Nodes []struct {
					ID    string `json:"id"`
					State struct {
						Type string `json:"type"`
					} `json:"state"`
				} `json:"nodes"`
			} `json:"issues"`
		}
		if err := c.do(ctx, q, map[string]any{"ids": chunk, "first": blockerChunk}, &out); err != nil {
			return nil, err
		}
		for _, n := range out.Issues.Nodes {
			if n.State.Type == "completed" {
				done[n.ID] = true
			}
		}
	}
	return done, nil
}

// IssueByIdentifier resolves a human-readable ticket identifier (e.g. "AET-42")
// to Linear's internal issue id, for callers (PostComment/Comments) that take
// the internal id. The identifier is always sent as a GraphQL variable, never
// concatenated into the query string, so it can't be used to inject into the
// query.
func (c *Client) IssueByIdentifier(ctx context.Context, identifier string) (string, error) {
	const q = `query($id:String!){issue(id:$id){id}}`
	var out struct {
		Issue *struct {
			ID string `json:"id"`
		} `json:"issue"`
	}
	if err := c.do(ctx, q, map[string]any{"id": identifier}, &out); err != nil {
		return "", err
	}
	if out.Issue == nil || out.Issue.ID == "" {
		return "", fmt.Errorf("linear: no issue found for identifier %q", identifier)
	}
	return out.Issue.ID, nil
}

// Comments lists an issue's comments. It takes the issue's id or its key,
// and goes through the rate-limit gate, when there is one, as an import
// call: it is the tracker.Adapter's read for a ticket session's brief too.
func (c *Client) Comments(ctx context.Context, issueID string) ([]scheduler.Comment, error) {
	const q = `query($id:String!){issue(id:$id){comments{nodes{body user{displayName}}}}}`
	var out struct {
		Issue struct {
			Comments struct {
				Nodes []struct {
					Body string `json:"body"`
					User struct {
						DisplayName string `json:"displayName"`
					} `json:"user"`
				} `json:"nodes"`
			} `json:"comments"`
		} `json:"issue"`
	}
	if err := c.call(ctx, tracker.PriorityImport, q, map[string]any{"id": issueID}, &out); err != nil {
		return nil, err
	}
	cs := make([]scheduler.Comment, 0, len(out.Issue.Comments.Nodes))
	for _, n := range out.Issue.Comments.Nodes {
		cs = append(cs, scheduler.Comment{Author: n.User.DisplayName, Body: n.Body})
	}
	return cs, nil
}

// IssueComments implements tracker.IssueCommentReader: the comments of
// the issue key names, oldest first, as CommentFeed gives them, every page,
// through the rate-limit gate as an import call.
func (c *Client) IssueComments(ctx context.Context, key string) ([]FeedComment, error) {
	const q = `query($id:String!,$after:String){issue(id:$id){identifier comments(first:100,after:$after){nodes{id body createdAt user{id displayName} parent{id}} pageInfo{hasNextPage endCursor}}}}`
	var fs []FeedComment
	vars := map[string]any{"id": key, "after": nil}
	for {
		var out struct {
			Issue struct {
				Identifier string `json:"identifier"`
				Comments   struct {
					Nodes []struct {
						ID        string `json:"id"`
						Body      string `json:"body"`
						CreatedAt string `json:"createdAt"`
						User      *struct {
							ID          string `json:"id"`
							DisplayName string `json:"displayName"`
						} `json:"user"`
						Parent *struct {
							ID string `json:"id"`
						} `json:"parent"`
					} `json:"nodes"`
					PageInfo struct {
						HasNextPage bool   `json:"hasNextPage"`
						EndCursor   string `json:"endCursor"`
					} `json:"pageInfo"`
				} `json:"comments"`
			} `json:"issue"`
		}
		if err := c.call(ctx, tracker.PriorityImport, q, vars, &out); err != nil {
			return nil, err
		}
		for _, n := range out.Issue.Comments.Nodes {
			at, _ := time.Parse(time.RFC3339, n.CreatedAt)
			fc := FeedComment{ID: n.ID, Body: n.Body, CreatedAt: at, IssueIdentifier: cmp.Or(out.Issue.Identifier, key)}
			if n.User != nil {
				fc.Author, fc.AuthorID = n.User.DisplayName, n.User.ID
			}
			if n.Parent != nil {
				fc.ParentID = n.Parent.ID
			}
			fs = append(fs, fc)
		}
		if !out.Issue.Comments.PageInfo.HasNextPage {
			break
		}
		vars["after"] = out.Issue.Comments.PageInfo.EndCursor
	}
	slices.SortStableFunc(fs, func(a, b FeedComment) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return fs, nil
}

// FeedComment is one comment from the team-scoped comments feed (Jam's
// shared shape; ParentID is the Linear parent comment id).
type FeedComment = tracker.FeedComment

// CommentFeed returns comments in the Client's team created after `since`,
// oldest-first, capped at `limit`. Backs the relay Linear ingress adapter.
func (c *Client) CommentFeed(ctx context.Context, since time.Time, limit int) ([]FeedComment, error) {
	const q = `query($key:String!,$since:DateTimeOrDuration!,$first:Int!){comments(filter:{issue:{team:{key:{eq:$key}}},createdAt:{gt:$since}},orderBy:createdAt,first:$first){nodes{id body createdAt user{id displayName} issue{identifier} parent{id}}}}`
	var out struct {
		Comments struct {
			Nodes []struct {
				ID        string `json:"id"`
				Body      string `json:"body"`
				CreatedAt string `json:"createdAt"`
				User      struct {
					ID          string `json:"id"`
					DisplayName string `json:"displayName"`
				} `json:"user"`
				Issue struct {
					Identifier string `json:"identifier"`
				} `json:"issue"`
				Parent *struct {
					ID string `json:"id"`
				} `json:"parent"`
			} `json:"nodes"`
		} `json:"comments"`
	}
	if err := c.do(ctx, q, map[string]any{"key": c.team, "since": since.UTC().Format(time.RFC3339Nano), "first": limit}, &out); err != nil {
		return nil, err
	}
	fs := make([]FeedComment, 0, len(out.Comments.Nodes))
	for _, n := range out.Comments.Nodes {
		at, _ := time.Parse(time.RFC3339, n.CreatedAt) // Linear returns RFC3339; tolerate parse failure as zero
		fc := FeedComment{ID: n.ID, Body: n.Body, CreatedAt: at, Author: n.User.DisplayName, AuthorID: n.User.ID, IssueIdentifier: n.Issue.Identifier}
		if n.Parent != nil {
			fc.ParentID = n.Parent.ID
		}
		fs = append(fs, fc)
	}
	return fs, nil
}

// Viewer returns the user id of the identity the Client's token
// authenticates as (Jam's own Linear user) — for the ingress self-post
// filter, which matches a comment's author id: a display name isn't unique,
// and a person who shares Jam's must still be heard (COV-359).
func (c *Client) Viewer(ctx context.Context) (string, error) {
	const q = `query{viewer{id}}`
	var out struct {
		Viewer struct {
			ID string `json:"id"`
		} `json:"viewer"`
	}
	if err := c.do(ctx, q, nil, &out); err != nil {
		return "", err
	}
	return out.Viewer.ID, nil
}

var _ tracker.Tracker = (*Client)(nil)
