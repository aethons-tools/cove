package trackertest

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/gitlabissues"
	"github.com/aethons-tools/cove/internal/kit"
)

// GLIssue is one issue in the fake project.
type GLIssue struct {
	IID                int
	Title, Description string
	Closed             bool
	Labels             []string
}

// GLNote is one note (comment) on an issue in the fake project.
type GLNote struct {
	ID       int64 // 0: assigned
	Issue    int
	Body     string
	Username string
	System   bool // a system note (label or state change), not a person's
}

// GitLab is a fake GitLab REST v4 API for one project, at srv.URL/api/v4. It
// covers what the read half of gitlabissues calls: the issue list (labels,
// state, paginated with X-Next-Page), one issue, its notes, and /user. The
// project is routed only by its URL-escaped full path, as GitLab takes it.
type GitLab struct {
	Project, Username string
	PerPage           int // page size override (0: the request's per_page)
	// Limited, when set, answers every request 429 with RateLimit-Remaining: 0
	// and RateLimit-Reset at this time.
	Limited time.Time

	srv    *httptest.Server
	mu     sync.Mutex
	issues map[int]*GLIssue
	notes  []GLNote
	seq    int64
}

func NewGitLab(t testing.TB, project, username string) *GitLab {
	g := &GitLab{Project: project, Username: username, issues: map[int]*GLIssue{}, seq: 1000}
	g.srv = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.srv.Close)
	return g
}

// URL is the fake instance's URL (the tracker's url).
func (g *GitLab) URL() string { return g.srv.URL }

// Client is Jam's GitLab client against the fake.
func (g *GitLab) Client(t testing.TB) *gitlabissues.Client {
	t.Helper()
	c, err := gitlabissues.NewJam(kit.GitLabTracker{URL: g.srv.URL, Project: g.Project, ClassLabelPrefix: "class:", DispatchLabelPrefix: "dispatch:", States: GitHubStates()}, Token, g.srv.Client())
	if err != nil {
		t.Fatalf("gitlabissues.NewJam: %v", err)
	}
	return c
}

func (g *GitLab) AddIssue(i GLIssue) {
	g.mu.Lock()
	defer g.mu.Unlock()
	i.Labels = slices.Clone(i.Labels)
	g.issues[i.IID] = &i
}

// AddNote adds a note, assigning its id when 0.
func (g *GitLab) AddNote(n GLNote) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if n.ID == 0 {
		g.seq++
		n.ID = g.seq
	}
	g.notes = append(g.notes, n)
}

func (g *GitLab) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+Token && r.Header.Get("PRIVATE-TOKEN") != Token {
		writeJSON(w, http.StatusUnauthorized, msg("401 Unauthorized"))
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.Limited.IsZero() {
		w.Header().Set("RateLimit-Remaining", "0")
		w.Header().Set("RateLimit-Reset", strconv.FormatInt(g.Limited.Unix(), 10))
		writeJSON(w, http.StatusTooManyRequests, msg("Retry later"))
		return
	}
	path := r.URL.EscapedPath()
	prefix := "/api/v4/projects/" + url.PathEscape(g.Project) + "/issues"
	switch {
	case r.Method != http.MethodGet:
		writeJSON(w, http.StatusMethodNotAllowed, msg("405 Method Not Allowed"))
	case path == "/api/v4/user":
		writeJSON(w, http.StatusOK, map[string]any{"id": 1, "username": g.Username})
	case path == prefix:
		g.list(w, r)
	case strings.HasPrefix(path, prefix+"/"):
		g.issue(w, r, strings.Split(strings.TrimPrefix(path, prefix+"/"), "/"))
	default:
		writeJSON(w, http.StatusNotFound, msg("404 Project Not Found"))
	}
}

// list serves GET /projects/:id/issues, honouring state (opened, closed,
// all) and labels (comma-separated, all required), in iid order.
func (g *GitLab) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var want []string
	if l := q.Get("labels"); l != "" {
		want = strings.Split(l, ",")
	}
	var all []map[string]any
	for _, n := range slices.Sorted(maps.Keys(g.issues)) {
		i := g.issues[n]
		switch {
		case q.Get("state") == "opened" && i.Closed, q.Get("state") == "closed" && !i.Closed:
		case slices.ContainsFunc(want, func(l string) bool { return !slices.Contains(i.Labels, l) }):
		default:
			all = append(all, g.issueJSON(i))
		}
	}
	writePage(w, q, g.PerPage, all)
}

// writePage writes all's page of q (page, per_page; GitLab's default 20),
// with X-Next-Page set when another follows.
func writePage(w http.ResponseWriter, q url.Values, perPage int, all []map[string]any) {
	per, _ := strconv.Atoi(q.Get("per_page"))
	if perPage > 0 {
		per = perPage
	}
	if per <= 0 {
		per = 20
	}
	page, _ := strconv.Atoi(q.Get("page"))
	page = max(page, 1)
	lo := min((page-1)*per, len(all))
	hi := min(lo+per, len(all))
	next := ""
	if hi < len(all) {
		next = strconv.Itoa(page + 1)
	}
	w.Header().Set("X-Next-Page", next)
	w.Header().Set("X-Page", strconv.Itoa(page))
	out := []map[string]any{}
	out = append(out, all[lo:hi]...)
	writeJSON(w, http.StatusOK, out)
}

func (g *GitLab) issueJSON(i *GLIssue) map[string]any {
	state := "opened"
	if i.Closed {
		state = "closed"
	}
	return map[string]any{"id": 5000 + i.IID, "iid": i.IID, "title": i.Title, "description": i.Description,
		"state": state, "labels": slices.Clone(i.Labels),
		"web_url": g.srv.URL + "/" + g.Project + "/-/issues/" + strconv.Itoa(i.IID)}
}

// issue serves GET /projects/:id/issues/:iid and its notes (sort=asc|desc,
// default desc as GitLab's).
func (g *GitLab) issue(w http.ResponseWriter, r *http.Request, seg []string) {
	n, err := strconv.Atoi(seg[0])
	i, ok := g.issues[n]
	if err != nil || !ok {
		writeJSON(w, http.StatusNotFound, msg("404 Not found"))
		return
	}
	switch {
	case len(seg) == 1:
		writeJSON(w, http.StatusOK, g.issueJSON(i))
	case len(seg) == 2 && seg[1] == "notes":
		var all []map[string]any
		for _, c := range g.notes {
			if c.Issue == n {
				all = append(all, map[string]any{"id": c.ID, "body": c.Body, "system": c.System,
					"noteable_iid": c.Issue, "author": map[string]any{"username": c.Username}})
			}
		}
		if r.URL.Query().Get("sort") != "asc" {
			slices.Reverse(all)
		}
		writePage(w, r.URL.Query(), g.PerPage, all)
	default:
		writeJSON(w, http.StatusNotFound, msg("404 Not found"))
	}
}
