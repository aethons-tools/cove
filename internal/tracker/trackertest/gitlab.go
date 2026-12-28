package trackertest

import (
	"cmp"
	"encoding/json"
	"hash/crc32"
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
	"github.com/aethons-tools/cove/internal/tracker"
)

// GLIssue is one issue in the fake project.
type GLIssue struct {
	IID                int
	Title, Description string
	Closed             bool
	Labels             []string
	UpdatedAt          time.Time // its last edit; a note on it counts too (zero: none)
	ClosedAt           time.Time // when it was closed (zero: closed_at is null)
	CreatedAt          time.Time // its creation (zero: created_at is null)
	MovedToID          int64     // the global id of its copy in another project (0: not moved)
}

// GLNote is one note (comment) on an issue in the fake project.
type GLNote struct {
	ID       int64 // 0: assigned
	Issue    int
	Body     string
	Username string
	UserID   int64 // 0: derived from Username
	Bot      bool  // the author is a bot user (shown by /users/:id, never on the note)
	System   bool  // a system note (label or state change), not a person's
	Internal bool  // an internal note, seen only by Reporter and above
	// CreatedAt is the note's creation (zero: when it is added).
	CreatedAt time.Time
}

// GitLab is a fake GitLab REST v4 API for one project, at srv.URL/api/v4. It
// covers what gitlabissues calls: the issue list (labels, state,
// updated_after, ordered by iid or updated_at, paginated with X-Next-Page),
// one issue and its edit (state_event, add_labels, remove_labels), its notes
// (listed, created), /user and /users/:id; and a merge request, its
// approvals, and a pipeline and its jobs (gitlab_mrs.go). The issues are
// routed only by the project's URL-escaped full path, as GitLab takes it;
// merge requests and pipelines by its numeric id (GLProjectID) too.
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
	writes []string // "METHOD path" of each write served
	// UserLookups counts the GET /users/:id requests served.
	UserLookups int

	mrs       map[int]*GLMergeRequest
	approvers map[int][]GLUser
	pipelines map[int64]*GLPipeline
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
	c, err := gitlabissues.NewJam(tracker.GitLab{URL: g.srv.URL, Project: g.Project, ClassLabelPrefix: "class:", DispatchLabelPrefix: "dispatch:", States: GitHubStates()}, Token, g.srv.Client())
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

// AddNote adds a note, assigning its id when 0 and its creation when zero.
func (g *GitLab) AddNote(n GLNote) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.addNote(n)
}

func (g *GitLab) addNote(n GLNote) {
	if n.ID == 0 {
		g.seq++
		n.ID = g.seq
	}
	if n.CreatedAt.IsZero() {
		n.CreatedAt = time.Now().UTC()
	}
	g.notes = append(g.notes, n)
}

// State is issue iid's role: "done" when closed, else its status label's
// ("in-review"), else "".
func (g *GitLab) State(iid int) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	i, ok := g.issues[iid]
	switch {
	case !ok:
		return ""
	case i.Closed:
		return "done"
	}
	for _, l := range i.Labels {
		if r, ok := trimStatus(l); ok {
			return r
		}
	}
	return ""
}

// Labels is issue iid's labels.
func (g *GitLab) Labels(iid int) []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if i, ok := g.issues[iid]; ok {
		return slices.Clone(i.Labels)
	}
	return nil
}

// NotesOn is the notes on issue iid, in the order they were added.
func (g *GitLab) NotesOn(iid int) []GLNote {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []GLNote
	for _, n := range g.notes {
		if n.Issue == iid {
			out = append(out, n)
		}
	}
	return out
}

// Writes is the "METHOD path" of each write the fake served, in order.
func (g *GitLab) Writes() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.writes)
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
	if r.Method != http.MethodGet {
		g.writes = append(g.writes, r.Method+" "+path)
	}
	switch {
	case r.Method != http.MethodGet && r.Method != http.MethodPut && r.Method != http.MethodPost:
		writeJSON(w, http.StatusMethodNotAllowed, msg("405 Method Not Allowed"))
	case path == "/api/v4/user" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"id": 1, "username": g.Username})
	case strings.HasPrefix(path, "/api/v4/users/") && r.Method == http.MethodGet:
		g.user(w, strings.TrimPrefix(path, "/api/v4/users/"))
	case path == prefix && r.Method == http.MethodGet:
		g.list(w, r)
	case strings.HasPrefix(path, prefix+"/"):
		g.issue(w, r, strings.Split(strings.TrimPrefix(path, prefix+"/"), "/"))
	case r.Method == http.MethodGet && strings.HasPrefix(g.route(path), "merge_requests/"):
		g.mergeRequest(w, strings.Split(strings.TrimPrefix(g.route(path), "merge_requests/"), "/"))
	case r.Method == http.MethodGet && strings.HasPrefix(g.route(path), "pipelines/"):
		g.pipeline(w, r, strings.Split(strings.TrimPrefix(g.route(path), "pipelines/"), "/"))
	default:
		writeJSON(w, http.StatusNotFound, msg("404 Project Not Found"))
	}
}

// list serves GET /projects/:id/issues, honouring state (opened, closed,
// all), labels (comma-separated, all required) and updated_after (on or
// after), in iid order or, with order_by=updated_at, by update (sort=asc;
// else newest first, as GitLab's default).
func (g *GitLab) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var want []string
	if l := q.Get("labels"); l != "" {
		want = strings.Split(l, ",")
	}
	var after time.Time
	if a := q.Get("updated_after"); a != "" {
		var err error
		if after, err = time.Parse(time.RFC3339Nano, a); err != nil {
			writeJSON(w, http.StatusBadRequest, msg("updated_after is invalid"))
			return
		}
	}
	var hits []*GLIssue
	for _, n := range slices.Sorted(maps.Keys(g.issues)) {
		i := g.issues[n]
		switch {
		case q.Get("state") == "opened" && i.Closed, q.Get("state") == "closed" && !i.Closed:
		case slices.ContainsFunc(want, func(l string) bool { return !slices.Contains(i.Labels, l) }):
		case !after.IsZero() && g.updated(i).Before(after):
		default:
			hits = append(hits, i)
		}
	}
	if q.Get("order_by") == "updated_at" {
		slices.SortStableFunc(hits, func(a, b *GLIssue) int { return g.updated(a).Compare(g.updated(b)) })
		if q.Get("sort") != "asc" {
			slices.Reverse(hits)
		}
	}
	all := make([]map[string]any, 0, len(hits))
	for _, i := range hits {
		all = append(all, g.issueJSON(i))
	}
	writePage(w, q, g.PerPage, all)
}

// updated is issue i's updated_at: its last edit, or a later note on it.
func (g *GitLab) updated(i *GLIssue) time.Time {
	at := i.UpdatedAt
	for _, n := range g.notes {
		if n.Issue == i.IID && n.CreatedAt.After(at) {
			at = n.CreatedAt
		}
	}
	return at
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
	var closedAt, createdAt, movedTo any
	if !i.ClosedAt.IsZero() {
		closedAt = i.ClosedAt.Format(time.RFC3339Nano)
	}
	if !i.CreatedAt.IsZero() {
		createdAt = i.CreatedAt.Format(time.RFC3339Nano)
	}
	if i.MovedToID != 0 {
		movedTo = i.MovedToID
	}
	return map[string]any{"closed_at": closedAt, "created_at": createdAt, "moved_to_id": movedTo, "id": 5000 + i.IID, "iid": i.IID, "title": i.Title, "description": i.Description,
		"state": state, "labels": slices.Clone(i.Labels), "updated_at": g.updated(i).Format(time.RFC3339Nano),
		"web_url": g.srv.URL + "/" + g.Project + "/-/issues/" + strconv.Itoa(i.IID)}
}

// issue serves GET and PUT /projects/:id/issues/:iid, and GET and POST its
// notes (listed by creation, sort=asc|desc, default desc as GitLab's).
func (g *GitLab) issue(w http.ResponseWriter, r *http.Request, seg []string) {
	n, err := strconv.Atoi(seg[0])
	i, ok := g.issues[n]
	if err != nil || !ok {
		writeJSON(w, http.StatusNotFound, msg("404 Not found"))
		return
	}
	switch {
	case len(seg) == 1 && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, g.issueJSON(i))
	case len(seg) == 1 && r.Method == http.MethodPut:
		g.edit(w, r, i)
	case len(seg) == 2 && seg[1] == "notes" && r.Method == http.MethodGet:
		notes := slices.Clone(g.notes)
		slices.SortStableFunc(notes, func(a, b GLNote) int {
			return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
		})
		var all []map[string]any
		for _, c := range notes {
			if c.Issue == n {
				all = append(all, noteJSON(c))
			}
		}
		if r.URL.Query().Get("sort") != "asc" {
			slices.Reverse(all)
		}
		writePage(w, r.URL.Query(), g.PerPage, all)
	case len(seg) == 2 && seg[1] == "notes" && r.Method == http.MethodPost:
		var in struct {
			Body string `json:"body"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Body == "" {
			writeJSON(w, http.StatusBadRequest, msg("body is missing"))
			return
		}
		g.addNote(GLNote{Issue: n, Body: in.Body, Username: g.Username})
		writeJSON(w, http.StatusCreated, noteJSON(g.notes[len(g.notes)-1]))
	default:
		writeJSON(w, http.StatusNotFound, msg("404 Not found"))
	}
}

// edit serves PUT /projects/:id/issues/:iid: state_event (close, reopen),
// add_labels and remove_labels (comma-separated). Closing a closed issue,
// adding a label it carries and removing one it lacks are no-ops (200).
func (g *GitLab) edit(w http.ResponseWriter, r *http.Request, i *GLIssue) {
	var in struct {
		StateEvent   string `json:"state_event"`
		AddLabels    string `json:"add_labels"`
		RemoveLabels string `json:"remove_labels"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, msg("400 Bad request"))
		return
	}
	switch in.StateEvent {
	case "":
	case "close":
		i.Closed = true
	case "reopen":
		i.Closed = false
	default:
		writeJSON(w, http.StatusBadRequest, msg("state_event does not have a valid value"))
		return
	}
	for _, l := range splitLabels(in.RemoveLabels) {
		i.Labels = slices.DeleteFunc(i.Labels, func(x string) bool { return x == l })
	}
	for _, l := range splitLabels(in.AddLabels) {
		if !slices.Contains(i.Labels, l) {
			i.Labels = append(i.Labels, l)
		}
	}
	i.UpdatedAt = time.Now().UTC()
	writeJSON(w, http.StatusOK, g.issueJSON(i))
}

func splitLabels(s string) []string {
	var out []string
	for l := range strings.SplitSeq(s, ",") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// user serves GET /users/:id for a note's author: its username and bot
// flag, as the notes' author (UserBasic) does not carry it.
func (g *GitLab) user(w http.ResponseWriter, id string) {
	g.UserLookups++
	for _, n := range g.notes {
		if strconv.FormatInt(n.uid(), 10) == id {
			writeJSON(w, http.StatusOK, map[string]any{"id": n.uid(), "username": n.Username, "bot": n.Bot})
			return
		}
	}
	writeJSON(w, http.StatusNotFound, msg("404 User Not Found"))
}

// uid is the note author's id: UserID, else derived from Username.
func (c GLNote) uid() int64 {
	if c.UserID != 0 {
		return c.UserID
	}
	return int64(crc32.ChecksumIEEE([]byte(c.Username)))
}

// noteJSON is a note as the notes API returns it: its author a UserBasic,
// with no bot field.
func noteJSON(c GLNote) map[string]any {
	return map[string]any{"id": c.ID, "body": c.Body, "system": c.System, "internal": c.Internal, "noteable_iid": c.Issue,
		"created_at": c.CreatedAt.Format(time.RFC3339Nano),
		"author":     map[string]any{"id": c.uid(), "username": c.Username}}
}
