package jam

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
)

// connsStore is a Store with these connections.
type connsStore struct {
	Store
	m map[ident.ID]Connection
}

func (s connsStore) GetConnection(id ident.ID) (Connection, bool) { c, ok := s.m[id]; return c, ok }

// fakeGitHub is GitHub's git data API on acme/docs: it records "METHOD path",
// the auth and the body of each request, and keeps one branch, books-export.
type fakeGitHub struct {
	mu     sync.Mutex
	reqs   []string
	auths  []string
	bodies map[string]string
	head   string            // books-export's commit; "" = no branch
	files  map[string]string // the head's tree: path → content
	blobs  map[string]string // blob sha → content
	trees  map[string]map[string]string
	// moves is how many ref updates to refuse with 422 as though the branch
	// had moved, with moveBody (default: not a fast forward); afterMove, when
	// set, then changes the branch as the publish that won the race did.
	moves     int
	moveBody  string
	afterMove func(g *fakeGitHub)
	// refuseRef is the status of every ref update, with refuseBody (default:
	// a 403's message); 0 = the update stands.
	refuseRef  int
	refuseBody string
	// blobBody, when set, is a 422 answer to every blob create.
	blobBody string
	n        int
}

func newFakeGitHub(t *testing.T, files map[string]string) (*fakeGitHub, *httptest.Server) {
	t.Helper()
	g := &fakeGitHub{bodies: map[string]string{}, blobs: map[string]string{}, trees: map[string]map[string]string{}}
	if files != nil {
		g.trees["t0"], g.files, g.head = files, files, "c0"
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		key := r.Method + " " + r.URL.RequestURI()
		g.mu.Lock()
		defer g.mu.Unlock()
		g.reqs = append(g.reqs, key)
		g.auths = append(g.auths, r.Header.Get("Authorization"))
		g.bodies[key] = string(body)
		g.n++
		const base = "/repos/acme/docs/git"
		var in map[string]any
		_ = json.Unmarshal(body, &in)
		switch {
		case key == "GET "+base+"/ref/heads/books-export":
			if g.head == "" {
				http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
				return
			}
			_, _ = io.WriteString(w, `{"object":{"sha":"`+g.head+`"}}`)
		case strings.HasPrefix(key, "GET "+base+"/commits/"):
			_, _ = io.WriteString(w, `{"tree":{"sha":"t0"}}`)
		case key == "POST "+base+"/blobs" && g.blobBody != "":
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = io.WriteString(w, g.blobBody)
		case key == "POST "+base+"/blobs":
			raw, _ := base64.StdEncoding.DecodeString(in["content"].(string))
			sha := "b" + string(rune('0'+g.n))
			g.blobs[sha] = string(raw)
			_, _ = io.WriteString(w, `{"sha":"`+sha+`"}`)
		case key == "POST "+base+"/trees":
			t := map[string]string{}
			if bt, ok := in["base_tree"].(string); ok {
				maps.Copy(t, g.trees[bt])
			}
			for _, e := range in["tree"].([]any) {
				e := e.(map[string]any)
				t[e["path"].(string)] = g.blobs[e["sha"].(string)]
			}
			sha := "t1"
			if bt, ok := in["base_tree"].(string); ok && maps.Equal(t, g.trees[bt]) {
				sha = bt
			}
			g.trees[sha] = t
			_, _ = io.WriteString(w, `{"sha":"`+sha+`"}`)
		case key == "POST "+base+"/commits":
			_, _ = io.WriteString(w, `{"sha":"c1"}`)
		case key == "PATCH "+base+"/refs/heads/books-export", key == "POST "+base+"/refs":
			if g.refuseRef != 0 {
				w.WriteHeader(g.refuseRef)
				body := g.refuseBody
				if body == "" {
					body = `{"message":"Resource not accessible by personal access token"}`
				}
				_, _ = io.WriteString(w, body)
				return
			}
			if g.moves > 0 {
				g.moves--
				body := g.moveBody
				if body == "" {
					body = `{"message":"Update is not a fast forward"}`
				}
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = io.WriteString(w, body)
				if g.afterMove != nil {
					g.afterMove(g)
				}
				return
			}
			g.head, g.files = "c1", g.trees["t1"]
			_, _ = io.WriteString(w, `{"object":{"sha":"c1"}}`)
		default:
			http.Error(w, `{"message":"unexpected"}`, http.StatusTeapot)
		}
	}))
	t.Cleanup(ts.Close)
	return g, ts
}

func (g *fakeGitHub) seen() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.reqs...)
}

func branchFilesFor(ts *httptest.Server) *GitHubBranchFiles {
	st := connsStore{Store: NewMemStore(), m: map[ident.ID]Connection{
		"c-read": {ID: "c-read", Name: "gh-read", Kind: "github", Status: StatusLive, CredName: "read-tok"},
		"c-pub":  {ID: "c-pub", Name: "gh-publish", Kind: "github", Status: StatusLive, CredName: "pub-tok"},
		"c-lin":  {ID: "c-lin", Name: "lin", Kind: "linear", Status: StatusLive, CredName: "pub-tok"},
	}}
	return &GitHubBranchFiles{Store: st, Creds: staticCreds{"read-tok": "read-secret", "pub-tok": "pub-secret"}, API: ts.URL}
}

var publishRepo = ProjectRepo{Repo: "acme/docs", Connection: "c-read", Publish: "c-pub"}

const gitBase = "/repos/acme/docs/git"

func TestGitHubBranchFilesCreatesTheBranch(t *testing.T) {
	g, ts := newFakeGitHub(t, nil)
	if err := branchFilesFor(ts).PutBranchFile(t.Context(), publishRepo, "books-export", "help.json", []byte(`{"x":1}`)); err != nil {
		t.Fatal(err)
	}
	want := []string{"GET " + gitBase + "/ref/heads/books-export", "POST " + gitBase + "/blobs", "POST " + gitBase + "/trees", "POST " + gitBase + "/commits", "POST " + gitBase + "/refs"}
	if got := g.seen(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("requests = %v, want %v", got, want)
	}
	if g.files["help.json"] != `{"x":1}` {
		t.Errorf("branch files = %v", g.files)
	}
	if c := g.bodies["POST "+gitBase+"/commits"]; !strings.Contains(c, `"parents":[]`) {
		t.Errorf("the first commit has parents: %s", c)
	}
	if b := g.bodies["POST "+gitBase+"/trees"]; strings.Contains(b, "base_tree") {
		t.Errorf("a new branch's tree has a base: %s", b)
	}
	if r := g.bodies["POST "+gitBase+"/refs"]; !strings.Contains(r, `"ref":"refs/heads/books-export"`) {
		t.Errorf("ref body = %s", r)
	}
	for _, a := range g.auths {
		if a != "Bearer pub-secret" {
			t.Errorf("auth = %q", a)
		}
	}
}

// The commit goes on top of the head, keeps the other books' files, and moves
// the branch without force.
func TestGitHubBranchFilesUpdatesTheBranch(t *testing.T) {
	g, ts := newFakeGitHub(t, map[string]string{"other.json": "o", "help.json": "old"})
	if err := branchFilesFor(ts).PutBranchFile(t.Context(), publishRepo, "books-export", "help.json", []byte("new")); err != nil {
		t.Fatal(err)
	}
	if got := g.seen(); got[len(got)-1] != "PATCH "+gitBase+"/refs/heads/books-export" {
		t.Fatalf("requests = %v", got)
	}
	if g.files["help.json"] != "new" || g.files["other.json"] != "o" {
		t.Errorf("branch files = %v", g.files)
	}
	if c := g.bodies["POST "+gitBase+"/commits"]; !strings.Contains(c, `"parents":["c0"]`) {
		t.Errorf("commit = %s", c)
	}
	if r := g.bodies["PATCH "+gitBase+"/refs/heads/books-export"]; !strings.Contains(r, `"force":false`) {
		t.Errorf("ref update = %s", r)
	}
}

func TestGitHubBranchFilesUnchangedMakesNoCommit(t *testing.T) {
	g, ts := newFakeGitHub(t, map[string]string{"help.json": "same"})
	if err := branchFilesFor(ts).PutBranchFile(t.Context(), publishRepo, "books-export", "help.json", []byte("same")); err != nil {
		t.Fatal(err)
	}
	for _, r := range g.seen() {
		if strings.Contains(r, "/commits") && strings.HasPrefix(r, "POST") || strings.Contains(r, "/refs") {
			t.Errorf("an unchanged file made %s", r)
		}
	}
}

// A ref update refused because the branch moved builds the commit again on
// the new head; it gives up after branchPutTries.
func TestGitHubBranchFilesRetriesAMovedBranch(t *testing.T) {
	g, ts := newFakeGitHub(t, map[string]string{"help.json": "old"})
	g.moves = 1
	if err := branchFilesFor(ts).PutBranchFile(t.Context(), publishRepo, "books-export", "help.json", []byte("new")); err != nil {
		t.Fatal(err)
	}
	if g.files["help.json"] != "new" {
		t.Errorf("branch files = %v", g.files)
	}

	g, ts = newFakeGitHub(t, map[string]string{"help.json": "old"})
	g.moves = branchPutTries
	err := branchFilesFor(ts).PutBranchFile(t.Context(), publishRepo, "books-export", "help.json", []byte("new"))
	if ge, ok := errors.AsType[*GitHubError](err); !ok || ge.Status != http.StatusUnprocessableEntity || !strings.Contains(err.Error(), "fast forward") {
		t.Fatalf("a branch that keeps moving: %v", err)
	}
	if n := strings.Count(strings.Join(g.seen(), "|"), "PATCH"); n != branchPutTries {
		t.Errorf("%d ref updates, want %d", n, branchPutTries)
	}
}

// Two first publishes race: the other one creates the branch first, so this
// one's create is refused, and it commits again on top of the new branch.
func TestGitHubBranchFilesRetriesABranchCreatedMeanwhile(t *testing.T) {
	g, ts := newFakeGitHub(t, nil)
	g.moves, g.moveBody = 1, `{"message":"Reference already exists"}`
	g.afterMove = func(g *fakeGitHub) {
		g.trees["t0"], g.files, g.head = map[string]string{"other.json": "o"}, map[string]string{"other.json": "o"}, "c0"
	}
	if err := branchFilesFor(ts).PutBranchFile(t.Context(), publishRepo, "books-export", "help.json", []byte("new")); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(g.seen(), "|")
	if !strings.Contains(got, "POST "+gitBase+"/refs|GET "+gitBase+"/ref/heads/books-export") || !strings.HasSuffix(got, "PATCH "+gitBase+"/refs/heads/books-export") {
		t.Fatalf("requests = %v", g.seen())
	}
	if g.files["help.json"] != "new" || g.files["other.json"] != "o" {
		t.Errorf("branch files = %v", g.files)
	}
}

// The branch is deleted between the read and the update: the update is
// refused, and the retry creates the branch again.
func TestGitHubBranchFilesRetriesABranchDeletedMeanwhile(t *testing.T) {
	g, ts := newFakeGitHub(t, map[string]string{"help.json": "old"})
	g.moves, g.moveBody = 1, `{"message":"Reference does not exist"}`
	g.afterMove = func(g *fakeGitHub) { g.head, g.files = "", nil }
	if err := branchFilesFor(ts).PutBranchFile(t.Context(), publishRepo, "books-export", "help.json", []byte("new")); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(g.seen(), "|")
	if !strings.Contains(got, "PATCH "+gitBase+"/refs/heads/books-export|GET "+gitBase+"/ref/heads/books-export") || !strings.HasSuffix(got, "POST "+gitBase+"/refs") {
		t.Fatalf("requests = %v", g.seen())
	}
	if g.files["help.json"] != "new" || g.head != "c1" {
		t.Errorf("branch = %s %v", g.head, g.files)
	}
}

func TestGitHubBranchFilesRefusals(t *testing.T) {
	g, ts := newFakeGitHub(t, map[string]string{"help.json": "old"})
	g.refuseRef = http.StatusForbidden
	err := branchFilesFor(ts).PutBranchFile(t.Context(), publishRepo, "books-export", "help.json", []byte("{}"))
	ge, ok := errors.AsType[*GitHubError](err)
	if !ok || ge.Status != 403 || !strings.Contains(err.Error(), "Resource not accessible") || !strings.Contains(err.Error(), "403") {
		t.Fatalf("a 403 ref update: %v", err)
	}

	n := len(g.seen())
	err = branchFilesFor(ts).PutBranchFile(t.Context(), ProjectRepo{Repo: "acme/docs", Connection: "c-read", Publish: "c-lin"}, "books-export", "help.json", nil)
	if err == nil || !errors.Is(err, errRepoConnection) || !strings.Contains(err.Error(), "acme/docs") {
		t.Errorf("a connection that isn't github: %v", err)
	}
	if len(g.seen()) != n {
		t.Error("a call reached GitHub through a connection that isn't github")
	}
}

func TestGitHubBranchFilesUsesThePublishConnection(t *testing.T) {
	g, ts := newFakeGitHub(t, nil)
	bf := branchFilesFor(ts)
	if err := bf.PutBranchFile(t.Context(), publishRepo, "books-export", "help.json", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	for _, a := range g.auths {
		if strings.Contains(a, "read-secret") {
			t.Errorf("the read credential was sent: %q", a)
		}
	}
	n := len(g.seen())
	err := bf.PutBranchFile(t.Context(), ProjectRepo{Repo: "acme/docs", Connection: "c-read"}, "books-export", "help.json", []byte("{}"))
	if !errors.Is(err, errNoPublish) || len(g.seen()) != n {
		t.Errorf("an entry without publish: err %v, %d new requests", err, len(g.seen())-n)
	}
}

// A 422 that isn't about the ref's place, such as a ruleset's, isn't retried.
func TestGitHubBranchFilesRulesetRefusalIsNotRetried(t *testing.T) {
	g, ts := newFakeGitHub(t, map[string]string{"help.json": "old"})
	g.refuseRef = http.StatusUnprocessableEntity
	g.refuseBody = `{"message":"Repository rule violations found\n\nCannot update this protected ref.\n\n"}`
	err := branchFilesFor(ts).PutBranchFile(t.Context(), publishRepo, "books-export", "help.json", []byte("new"))
	if err == nil || errors.Is(err, errBranchMoved) || !strings.Contains(err.Error(), "Repository rule violations") {
		t.Fatalf("a ruleset refusal: %v", err)
	}
	if n := strings.Count(strings.Join(g.seen(), "|"), "PATCH"); n != 1 {
		t.Errorf("%d ref updates, want 1", n)
	}
}

// A refusal names the call, and a 422's errors list says what it rejected.
func TestGitHubBranchFilesErrorDetails(t *testing.T) {
	g, ts := newFakeGitHub(t, nil)
	g.blobBody = `{"message":"Validation Failed","errors":[{"resource":"Blob","field":"content","code":"too_large"},"a plain one",{"message":"said outright"}]}`
	err := branchFilesFor(ts).PutBranchFile(t.Context(), publishRepo, "books-export", "help.json", []byte("{}"))
	want := "github: POST /repos/acme/docs/git/blobs: HTTP 422: Validation Failed (Blob content too_large; a plain one; said outright)"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %s", err, want)
	}
}

type staticCreds map[string]string

func (s staticCreds) Resolve(name string) (string, error) {
	v, ok := s[name]
	if !ok {
		return "", errors.New("no such credential")
	}
	return v, nil
}
