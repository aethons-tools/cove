package jam

import (
	"errors"
	"io"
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

// fakeGitHub is GitHub's API and uploads host: it records "METHOD path" and the auth of each request.
type fakeGitHub struct {
	mu       sync.Mutex
	reqs     []string
	auths    []string
	types    map[string]string // request → Content-Type
	bodies   map[string]string
	release  string // the body of GET releases/tags/manual; "" = 404
	uploadAs int    // the upload's status; 0 = 201
}

func newFakeGitHub(t *testing.T, release string) (*fakeGitHub, *httptest.Server) {
	t.Helper()
	g := &fakeGitHub{release: release, types: map[string]string{}, bodies: map[string]string{}}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		key := r.Method + " " + r.URL.RequestURI()
		g.mu.Lock()
		g.reqs = append(g.reqs, key)
		g.auths = append(g.auths, r.Header.Get("Authorization"))
		g.types[key] = r.Header.Get("Content-Type")
		g.bodies[key] = string(body)
		g.mu.Unlock()
		switch {
		case key == "GET /repos/acme/docs/releases/tags/manual":
			if g.release == "" {
				http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
				return
			}
			io.WriteString(w, g.release)
		case key == "POST /repos/acme/docs/releases":
			w.WriteHeader(http.StatusCreated)
			io.WriteString(w, `{"id":7,"assets":[]}`)
		case strings.HasPrefix(key, "DELETE /repos/acme/docs/releases/assets/"):
			w.WriteHeader(http.StatusNoContent)
		case strings.HasPrefix(key, "POST /repos/acme/docs/releases/7/assets?"):
			if g.uploadAs != 0 {
				w.WriteHeader(g.uploadAs)
				io.WriteString(w, `{"message":"Resource not accessible by personal access token"}`)
				return
			}
			w.WriteHeader(http.StatusCreated)
			io.WriteString(w, `{"id":99}`)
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

func releasesFor(ts *httptest.Server) *GitHubReleases {
	st := connsStore{Store: NewMemStore(), m: map[ident.ID]Connection{
		"c-read": {ID: "c-read", Name: "gh-read", Kind: "github", Status: StatusLive, CredName: "read-tok"},
		"c-pub":  {ID: "c-pub", Name: "gh-release", Kind: "github", Status: StatusLive, CredName: "pub-tok"},
		"c-lin":  {ID: "c-lin", Name: "lin", Kind: "linear", Status: StatusLive, CredName: "pub-tok"},
	}}
	return &GitHubReleases{Store: st, Creds: staticCreds{"read-tok": "read-secret", "pub-tok": "pub-secret"}, API: ts.URL, Uploads: ts.URL}
}

var publishRepo = ProjectRepo{Repo: "acme/docs", Connection: "c-read", Publish: "c-pub"}

func TestGitHubReleasesCreatesThePreRelease(t *testing.T) {
	g, ts := newFakeGitHub(t, "")
	if err := releasesFor(ts).PutReleaseAsset(t.Context(), publishRepo, "manual", "help.json", []byte(`{"x":1}`)); err != nil {
		t.Fatal(err)
	}
	want := []string{"GET /repos/acme/docs/releases/tags/manual", "POST /repos/acme/docs/releases", "POST /repos/acme/docs/releases/7/assets?name=help.json"}
	if got := g.seen(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("requests = %v, want %v", got, want)
	}
	create := g.bodies["POST /repos/acme/docs/releases"]
	if !strings.Contains(create, `"tag_name":"manual"`) || !strings.Contains(create, `"prerelease":true`) {
		t.Errorf("create body = %s", create)
	}
	up := want[2]
	if g.bodies[up] != `{"x":1}` || g.types[up] != "application/json" {
		t.Errorf("upload = %q as %q", g.bodies[up], g.types[up])
	}
	for _, a := range g.auths {
		if a != "Bearer pub-secret" {
			t.Errorf("auth = %q", a)
		}
	}
}

func TestGitHubReleasesReplacesTheAsset(t *testing.T) {
	g, ts := newFakeGitHub(t, `{"id":7,"assets":[{"id":41,"name":"other.json"},{"id":42,"name":"help.json"}]}`)
	if err := releasesFor(ts).PutReleaseAsset(t.Context(), publishRepo, "manual", "help.json", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	want := []string{"GET /repos/acme/docs/releases/tags/manual", "DELETE /repos/acme/docs/releases/assets/42", "POST /repos/acme/docs/releases/7/assets?name=help.json"}
	if got := g.seen(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("requests = %v, want %v", got, want)
	}
}

func TestGitHubReleasesRefusals(t *testing.T) {
	g, ts := newFakeGitHub(t, `{"id":7,"assets":[]}`)
	g.uploadAs = http.StatusForbidden
	err := releasesFor(ts).PutReleaseAsset(t.Context(), publishRepo, "manual", "help.json", []byte("{}"))
	ge, ok := errors.AsType[*GitHubError](err)
	if !ok || ge.Status != 403 || !strings.Contains(err.Error(), "Resource not accessible") || !strings.Contains(err.Error(), "403") {
		t.Fatalf("a 403 upload: %v", err)
	}

	n := len(g.seen())
	err = releasesFor(ts).PutReleaseAsset(t.Context(), ProjectRepo{Repo: "acme/docs", Connection: "c-read", Publish: "c-lin"}, "manual", "help.json", nil)
	if err == nil || !errors.Is(err, errRepoConnection) || !strings.Contains(err.Error(), "acme/docs") {
		t.Errorf("a connection that isn't github: %v", err)
	}
	if len(g.seen()) != n {
		t.Error("a call reached GitHub through a connection that isn't github")
	}
}

func TestGitHubReleasesUsesThePublishConnection(t *testing.T) {
	g, ts := newFakeGitHub(t, "")
	rel := releasesFor(ts)
	if err := rel.PutReleaseAsset(t.Context(), publishRepo, "manual", "help.json", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	for _, a := range g.auths {
		if strings.Contains(a, "read-secret") {
			t.Errorf("the read credential was sent: %q", a)
		}
	}
	n := len(g.seen())
	err := rel.PutReleaseAsset(t.Context(), ProjectRepo{Repo: "acme/docs", Connection: "c-read"}, "manual", "help.json", []byte("{}"))
	if !errors.Is(err, errNoPublish) || len(g.seen()) != n {
		t.Errorf("an entry without publish: err %v, %d new requests", err, len(g.seen())-n)
	}
}
