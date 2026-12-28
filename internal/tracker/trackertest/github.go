package trackertest

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/githubissues"
	"github.com/aethons-tools/cove/internal/tracker"
)

// GHIssue is one issue (or pull request) in the fake repo.
type GHIssue struct {
	Number      int
	Title, Body string
	Closed      bool
	Labels      []string
	PullRequest bool
}

// GHComment is one comment in the fake repo.
type GHComment struct {
	ID        int64 // 0: assigned
	Issue     int
	Body      string
	Login     string
	UserID    int64
	Bot       bool // user type "Bot"
	OnPull    bool // a pull request's conversation (html_url …/pull/N)
	CreatedAt time.Time
	UpdatedAt time.Time // an edit's time; zero: never edited (CreatedAt)
}

// GHUser is a GitHub account in the fake.
type GHUser struct {
	Login string
	ID    int64
	Bot   bool // user type "Bot"
}

func (u GHUser) json() map[string]any {
	typ := "User"
	if u.Bot {
		typ = "Bot"
	}
	return map[string]any{"login": u.Login, "id": u.ID, "type": typ}
}

// GHPull is one pull request in the fake repo: closed (and merged, by
// MergedBy, as MergeCommit) or open. ClosedBy is who closed it (the issue's
// closed_by).
type GHPull struct {
	Number      int
	Title       string
	Closed      bool
	Merged      bool
	MergedBy    GHUser
	ClosedBy    GHUser
	Head        string // its head commit's sha
	MergeCommit string // merge_commit_sha: the merge commit once merged, a test merge's before
}

// GHCheckRun is one check run on a commit in the fake repo: Status
// (queued, in_progress, completed) and, once completed, Conclusion.
type GHCheckRun struct {
	Name, Status, Conclusion string
}

// GHStatus is a commit status in the fake repo.
type GHStatus struct {
	Context, State string
}

// GHReview is one review of a pull request in the fake repo.
type GHReview struct {
	ID    int64 // 0: assigned
	Pull  int
	State string // APPROVED, CHANGES_REQUESTED, COMMENTED, DISMISSED, PENDING
	User  GHUser
}

// updated is c's updated_at: its edit, else its creation.
func (c GHComment) updated() time.Time {
	if c.UpdatedAt.IsZero() {
		return c.CreatedAt
	}
	return c.UpdatedAt
}

// GitHub is a fake GitHub REST API for one repo. It covers search, issues,
// labels, comments, the repo comment feed (paginated) and /user.
type GitHub struct {
	Repo, Login string
	PerPage     int // feed page size override (0: the request's per_page)
	CIStatus    int // the HTTP status a commit's CI reads answer with, an error (0: 200)

	srv      *httptest.Server
	mu       sync.Mutex
	issues   map[int]*GHIssue
	comments []GHComment
	pulls    map[int]*GHPull
	reviews  []GHReview
	checks   map[string][]GHCheckRun // by sha, the latest of each name
	statuses map[string][]GHStatus   // by sha, the latest of each context
	seq      int64
}

// GitHubStates is the status-label map the fake's client is built with.
func GitHubStates() tracker.StateMap {
	return tracker.StateMap{Ready: "status:ready", InProgress: "status:in-progress", InReview: "status:in-review",
		NeedsInput: "status:needs-input", Blocked: "status:blocked"}
}

func NewGitHub(t testing.TB, repo, login string) *GitHub {
	g := &GitHub{Repo: repo, Login: login, issues: map[int]*GHIssue{}, pulls: map[int]*GHPull{}, seq: 1000}
	g.srv = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.srv.Close)
	return g
}

// HTTPClient reaches the fake in place of api.github.com.
func (g *GitHub) HTTPClient() *http.Client { return Rewrite(g.srv) }

// Client is Jam's GitHub client against the fake.
func (g *GitHub) Client(t testing.TB) *githubissues.Client {
	t.Helper()
	c, err := githubissues.NewJam(tracker.GitHub{Repo: g.Repo, ClassLabelPrefix: "class:", DispatchLabelPrefix: "dispatch:", States: GitHubStates()}, Token, g.HTTPClient())
	if err != nil {
		t.Fatalf("githubissues.NewJam: %v", err)
	}
	return c
}

func (g *GitHub) AddIssue(i GHIssue) {
	g.mu.Lock()
	defer g.mu.Unlock()
	i.Labels = slices.Clone(i.Labels)
	g.issues[i.Number] = &i
}

// AddPull adds (or replaces) pull request p.
func (g *GitHub) AddPull(p GHPull) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.pulls[p.Number] = &p
}

// SetCheckRun sets the check run on commit sha named r.Name: a re-run
// replaces the run it re-runs, as GitHub's filter=latest lists them.
func (g *GitHub) SetCheckRun(sha string, r GHCheckRun) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.checks == nil {
		g.checks = map[string][]GHCheckRun{}
	}
	g.checks[sha] = setBy(g.checks[sha], r, func(c GHCheckRun) bool { return c.Name == r.Name })
}

// SetStatus sets commit sha's status for s.Context.
func (g *GitHub) SetStatus(sha string, s GHStatus) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.statuses == nil {
		g.statuses = map[string][]GHStatus{}
	}
	g.statuses[sha] = setBy(g.statuses[sha], s, func(c GHStatus) bool { return c.Context == s.Context })
}

// setBy replaces the element of xs that same matches with x, else appends x.
func setBy[T any](xs []T, x T, same func(T) bool) []T {
	if i := slices.IndexFunc(xs, same); i >= 0 {
		xs[i] = x
		return xs
	}
	return append(xs, x)
}

// AddReview adds a review, assigning its id when 0 (ids only grow).
func (g *GitHub) AddReview(r GHReview) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if r.ID == 0 {
		g.seq++
		r.ID = g.seq
	}
	g.reviews = append(g.reviews, r)
}

func (g *GitHub) AddComment(c GHComment) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if c.ID == 0 {
		g.seq++
		c.ID = g.seq
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = time.Now().UTC().Truncate(time.Second)
	}
	g.comments = append(g.comments, c)
}

// State is issue n's role: "done" when closed, else its status label's.
func (g *GitHub) State(n int) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	i := g.issues[n]
	if i.Closed {
		return "done"
	}
	for _, l := range i.Labels {
		if role, ok := trimStatus(l); ok {
			return role
		}
	}
	return ""
}

func (g *GitHub) CommentsOn(n int) []GHComment {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []GHComment
	for _, c := range g.comments {
		if c.Issue == n {
			out = append(out, c)
		}
	}
	return out
}

func msg(s string) map[string]string { return map[string]string{"message": s} }

func (g *GitHub) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+Token {
		writeJSON(w, http.StatusUnauthorized, msg("Bad credentials"))
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	prefix := "/repos/" + g.Repo
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/user":
		writeJSON(w, http.StatusOK, map[string]any{"login": g.Login, "id": 1, "type": "User"})
	case r.Method == http.MethodGet && r.URL.Path == "/search/issues":
		g.search(w, r.URL.Query().Get("q"))
	case r.Method == http.MethodGet && r.URL.Path == prefix+"/issues/comments":
		g.feed(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, prefix+"/pulls/"):
		g.pull(w, r, strings.Split(strings.TrimPrefix(r.URL.Path, prefix+"/pulls/"), "/"))
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, prefix+"/commits/"):
		g.commit(w, r, strings.Split(strings.TrimPrefix(r.URL.Path, prefix+"/commits/"), "/"))
	case strings.HasPrefix(r.URL.Path, prefix+"/issues/"):
		g.issue(w, r, strings.Split(strings.TrimPrefix(r.URL.Path, prefix+"/issues/"), "/"))
	default:
		writeJSON(w, http.StatusNotFound, msg("Not Found"))
	}
}

var searchLabel = regexp.MustCompile(`label:"([^"]*)"`)

// search honours repo:, is:open and one quoted label:. It ignores is:issue
// and returns matching pull requests too, so the client's own pull request
// filter is what keeps them out of the ready list.
func (g *GitHub) search(w http.ResponseWriter, q string) {
	m := searchLabel.FindStringSubmatch(q)
	items := []map[string]any{}
	for _, n := range slices.Sorted(maps.Keys(g.issues)) {
		i := g.issues[n]
		switch {
		case !strings.Contains(q, "repo:"+g.Repo), m == nil, !slices.Contains(i.Labels, m[1]):
		case strings.Contains(q, "is:open") && i.Closed:
		default:
			items = append(items, g.issueJSON(i))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (g *GitHub) issueJSON(i *GHIssue) map[string]any {
	labels := []map[string]string{}
	for _, l := range i.Labels {
		labels = append(labels, map[string]string{"name": l})
	}
	state := "open"
	if i.Closed {
		state = "closed"
	}
	out := map[string]any{"number": i.Number, "title": i.Title, "body": i.Body, "state": state, "labels": labels}
	if i.PullRequest {
		out["pull_request"] = map[string]string{"url": api + "/repos/" + g.Repo + "/pulls/" + strconv.Itoa(i.Number)}
	}
	return out
}

func (g *GitHub) commentJSON(c GHComment) map[string]any {
	kind, typ := "issues", "User"
	if c.OnPull {
		kind = "pull"
	}
	if c.Bot {
		typ = "Bot"
	}
	n, id := strconv.Itoa(c.Issue), strconv.FormatInt(c.ID, 10)
	at, up := c.CreatedAt.UTC().Format(time.RFC3339), c.updated().UTC().Format(time.RFC3339)
	return map[string]any{"id": c.ID, "body": c.Body, "created_at": at, "updated_at": up,
		"html_url":  "https://github.com/" + g.Repo + "/" + kind + "/" + n + "#issuecomment-" + id,
		"issue_url": api + "/repos/" + g.Repo + "/issues/" + n,
		"user":      map[string]any{"login": c.Login, "id": c.UserID, "type": typ}}
}

// pull serves GET /repos/{r}/pulls/{n} and its reviews (in id order, paged
// like the feed).
func (g *GitHub) pull(w http.ResponseWriter, r *http.Request, seg []string) {
	n, err := strconv.Atoi(seg[0])
	p, ok := g.pulls[n]
	if err != nil || !ok {
		writeJSON(w, http.StatusNotFound, msg("Not Found"))
		return
	}
	switch {
	case len(seg) == 1:
		writeJSON(w, http.StatusOK, g.pullJSON(p))
	case len(seg) == 2 && seg[1] == "reviews":
		var all []GHReview
		for _, rv := range g.reviews {
			if rv.Pull == n {
				all = append(all, rv)
			}
		}
		slices.SortStableFunc(all, func(a, b GHReview) int { return int(a.ID - b.ID) })
		lo, hi := g.page(w, r, len(all))
		out := []map[string]any{}
		for _, rv := range all[lo:hi] {
			out = append(out, map[string]any{"id": rv.ID, "state": rv.State, "user": rv.User.json(),
				"html_url": "https://github.com/" + g.Repo + "/pull/" + strconv.Itoa(n) + "#pullrequestreview-" + strconv.FormatInt(rv.ID, 10)})
		}
		writeJSON(w, http.StatusOK, out)
	default:
		writeJSON(w, http.StatusNotFound, msg("Not Found"))
	}
}

// page is the bounds of r's page (page, per_page; PerPage overrides it,
// GitHub's default 30) of n, setting an absolute api.github.com Link
// rel="next" when another follows.
func (g *GitHub) page(w http.ResponseWriter, r *http.Request, n int) (lo, hi int) {
	q := r.URL.Query()
	per, _ := strconv.Atoi(q.Get("per_page"))
	if g.PerPage > 0 {
		per = g.PerPage
	}
	if per <= 0 {
		per = 30
	}
	page, _ := strconv.Atoi(q.Get("page"))
	page = max(page, 1)
	lo = min((page-1)*per, n)
	hi = min(lo+per, n)
	if hi < n {
		q.Set("page", strconv.Itoa(page+1))
		w.Header().Set("Link", "<"+api+r.URL.Path+"?"+q.Encode()+`>; rel="next"`)
	}
	return lo, hi
}

// commit serves GET /repos/{r}/commits/{sha}/check-runs and its combined
// /status, paged, or CIStatus.
func (g *GitHub) commit(w http.ResponseWriter, r *http.Request, seg []string) {
	if g.CIStatus != 0 {
		writeJSON(w, g.CIStatus, msg(http.StatusText(g.CIStatus)))
		return
	}
	switch {
	case len(seg) == 2 && seg[1] == "check-runs":
		all := g.checks[seg[0]]
		lo, hi := g.page(w, r, len(all))
		runs := []map[string]any{}
		for _, c := range all[lo:hi] {
			var concl any
			if c.Status == "completed" {
				concl = c.Conclusion
			}
			runs = append(runs, map[string]any{"name": c.Name, "status": c.Status, "conclusion": concl})
		}
		writeJSON(w, http.StatusOK, map[string]any{"total_count": len(all), "check_runs": runs})
	case len(seg) == 2 && seg[1] == "status":
		all := g.statuses[seg[0]]
		lo, hi := g.page(w, r, len(all))
		sts := []map[string]any{}
		for _, s := range all[lo:hi] {
			sts = append(sts, map[string]any{"context": s.Context, "state": s.State})
		}
		writeJSON(w, http.StatusOK, map[string]any{"sha": seg[0], "statuses": sts})
	default:
		writeJSON(w, http.StatusNotFound, msg("Not Found"))
	}
}

func (g *GitHub) pullJSON(p *GHPull) map[string]any {
	state := "open"
	if p.Closed || p.Merged {
		state = "closed"
	}
	out := map[string]any{"number": p.Number, "title": p.Title, "state": state, "merged": p.Merged,
		"html_url": "https://github.com/" + g.Repo + "/pull/" + strconv.Itoa(p.Number), "merged_by": nil,
		"head": map[string]any{"sha": p.Head}, "merge_commit_sha": nil}
	if p.MergeCommit != "" {
		out["merge_commit_sha"] = p.MergeCommit
	}
	if p.Merged {
		out["merged_by"] = p.MergedBy.json()
	}
	return out
}

func (g *GitHub) issue(w http.ResponseWriter, r *http.Request, seg []string) {
	n, err := strconv.Atoi(seg[0])
	if p, ok := g.pulls[n]; ok && len(seg) == 1 && r.Method == http.MethodGet {
		out := g.pullJSON(p) // a pull request read as an issue: its closed_by
		out["pull_request"] = map[string]string{"url": api + "/repos/" + g.Repo + "/pulls/" + strconv.Itoa(n)}
		out["closed_by"] = nil
		if p.Closed || p.Merged {
			out["closed_by"] = p.ClosedBy.json()
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	i, ok := g.issues[n]
	if err != nil || !ok {
		writeJSON(w, http.StatusNotFound, msg("Not Found"))
		return
	}
	switch {
	case len(seg) == 1 && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, g.issueJSON(i))
	case len(seg) == 1 && r.Method == http.MethodPatch:
		var b struct {
			State string `json:"state"`
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		i.Closed = b.State == "closed"
		writeJSON(w, http.StatusOK, g.issueJSON(i))
	case len(seg) == 2 && seg[1] == "labels" && r.Method == http.MethodPost:
		var b struct {
			Labels []string `json:"labels"`
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		for _, l := range b.Labels {
			if !slices.Contains(i.Labels, l) {
				i.Labels = append(i.Labels, l)
			}
		}
		writeJSON(w, http.StatusOK, g.issueJSON(i)["labels"])
	case len(seg) == 3 && seg[1] == "labels" && r.Method == http.MethodDelete:
		k := slices.Index(i.Labels, seg[2])
		if k < 0 {
			writeJSON(w, http.StatusNotFound, msg("Label does not exist"))
			return
		}
		i.Labels = slices.Delete(i.Labels, k, k+1)
		writeJSON(w, http.StatusOK, g.issueJSON(i)["labels"])
	case len(seg) == 2 && seg[1] == "comments" && r.Method == http.MethodPost:
		var b struct {
			Body string `json:"body"`
		}
		_ = json.NewDecoder(r.Body).Decode(&b)
		g.seq++
		c := GHComment{ID: g.seq, Issue: n, Body: b.Body, Login: g.Login, UserID: 1, CreatedAt: time.Now().UTC().Truncate(time.Second)}
		g.comments = append(g.comments, c)
		writeJSON(w, http.StatusCreated, g.commentJSON(c))
	case len(seg) == 2 && seg[1] == "comments" && r.Method == http.MethodGet:
		out := []map[string]any{}
		for _, c := range g.comments {
			if c.Issue == n {
				out = append(out, g.commentJSON(c))
			}
		}
		writeJSON(w, http.StatusOK, out)
	default:
		writeJSON(w, http.StatusNotFound, msg("Not Found"))
	}
}

// feed serves GET /repos/{r}/issues/comments: updated at or after since (as
// GitHub filters it: an old comment edited since comes back), oldest created
// first, paged with an absolute api.github.com Link rel="next".
func (g *GitHub) feed(w http.ResponseWriter, r *http.Request) {
	since, _ := time.Parse(time.RFC3339, r.URL.Query().Get("since"))
	var all []GHComment
	for _, c := range g.comments {
		if !c.updated().Before(since) {
			all = append(all, c)
		}
	}
	slices.SortStableFunc(all, func(a, b GHComment) int { return a.CreatedAt.Compare(b.CreatedAt) })
	lo, hi := g.page(w, r, len(all))
	out := []map[string]any{}
	for _, c := range all[lo:hi] {
		out = append(out, g.commentJSON(c))
	}
	writeJSON(w, http.StatusOK, out)
}
