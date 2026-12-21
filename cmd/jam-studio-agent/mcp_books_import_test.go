package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// bookCheckout makes a git checkout with a metafore/ and returns its root
// and HEAD.
func bookCheckout(t *testing.T) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	for p, s := range map[string]string{
		"README.md":                                 "# app\n",
		"metafore/map.yml":                          "title: App\ndistricts: []\n",
		"metafore/books/help/book.yml":              "name: help\ntitle: Help\n",
		"metafore/books/help/nav.md":                "* [A](start/a.md)\n",
		"metafore/books/help/start/a.md":            "# A\n",
		"metafore/books/help/images/shot.png":       "PNG",
		"metafore/books/help/attachments/notes.txt": "notes",
		"metafore/books/help/drafts/scratch.txt":    "not a book file",
		"metafore/books/help/.hidden.md":            "hidden",
		"metafore/books/notabook/x.md":              "# X\n",
		"metafore/requests/COV-1/request.yml":       "title: T\n",
		"metafore/requests/COV-1/help/start/b.md":   "# B\n",
		"metafore/requests/COV-1/help/images/b.png": "PNG2",
		"metafore/requests/README.md":               "not a request\n",
	} {
		p = filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL=/dev/null")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q")
	run("add", "-A")
	run("commit", "-q", "-m", "books")
	return dir, run("rev-parse", "HEAD")
}

func TestBuildBookBundle(t *testing.T) {
	dir, head := bookCheckout(t)
	check := filepath.Join(t.TempDir(), "check.json")
	if err := os.WriteFile(check, []byte(`{"problems": [], "states": {"COV-1": {"ready": true}}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := buildBookBundle(context.Background(), dir, check)
	if err != nil {
		t.Fatal(err)
	}
	want := bookBundle{
		Commit: head,
		Books: map[string]bookBundleDir{"help": {Files: map[string][]byte{
			"book.yml":              []byte("name: help\ntitle: Help\n"),
			"nav.md":                []byte("* [A](start/a.md)\n"),
			"start/a.md":            []byte("# A\n"),
			"images/shot.png":       []byte("PNG"),
			"attachments/notes.txt": []byte("notes"),
		}}},
		Requests: map[string]bookBundleDir{"COV-1": {Files: map[string][]byte{
			"request.yml":       []byte("title: T\n"),
			"help/start/b.md":   []byte("# B\n"),
			"help/images/b.png": []byte("PNG2"),
		}}},
		Map:   "title: App\ndistricts: []\n",
		Check: json.RawMessage(`{"problems": [], "states": {"COV-1": {"ready": true}}}`),
	}
	if !reflect.DeepEqual(b, want) {
		t.Fatalf("bundle = %+v\nwant %+v", b, want)
	}

	// Without check, no check; without a map.yml, no map.
	if err := os.Remove(filepath.Join(dir, "metafore", "map.yml")); err != nil {
		t.Fatal(err)
	}
	if _, err := buildBookBundle(context.Background(), dir, ""); err == nil || !strings.Contains(err.Error(), "commit or stash") {
		t.Fatalf("a metafore/ with changes: err = %v", err)
	}
	if out, err := exec.Command("git", "-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qam", "no map").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	b, err = buildBookBundle(context.Background(), dir, "")
	if err != nil || b.Map != "" || b.Check != nil || b.Commit == head {
		t.Fatalf("bundle = %+v, %v", b, err)
	}
}

func TestBuildBookBundleRefuses(t *testing.T) {
	dir, _ := bookCheckout(t)
	bad := filepath.Join(t.TempDir(), "check.json")
	_ = os.WriteFile(bad, []byte("request check: 0 errors\n"), 0o600)
	for name, c := range map[string]struct{ dir, check string }{
		"not a checkout":  {t.TempDir(), ""},
		"check not JSON":  {dir, bad},
		"check not there": {dir, filepath.Join(t.TempDir(), "none.json")},
	} {
		if _, err := buildBookBundle(context.Background(), c.dir, c.check); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// bookImportSession serves book_import against a fake Jam that answers
// with status and body, and records the bundle it was posted.
func bookImportSession(t *testing.T, status int, answer string, got *bookBundle) *mcp.ClientSession {
	t.Helper()
	jam := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/squawks/books/import" || r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer tok-A" {
			http.NotFound(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, got)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(jam.Close)
	env := map[string]string{"JAM_RUNTIME_ADDR": jam.URL, "JAM_IDENTITY_TOKEN": "tok-A", "HOME": t.TempDir()}
	client, cfgErr := newMessagingClient(func(k string) string { return env[k] })
	s := mcp.NewServer(&mcp.Implementation{Name: "intercom", Version: "0.1.0"}, nil)
	addBookImportTool(s, client, cfgErr)
	ct, st := mcp.NewInMemoryTransports()
	ss, err := s.Connect(context.Background(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	sess, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close() })
	return sess
}

func TestMCPBookImportPostsTheBundle(t *testing.T) {
	dir, head := bookCheckout(t)
	var got bookBundle
	sess := bookImportSession(t, http.StatusOK, `{"commit":"`+head+`","changed":true,"books":1,"requests":1,"map":true}`, &got)
	out := callTool(t, sess, "book_import", map[string]any{"dir": dir})
	if out["commit"] != head || out["changed"] != true || out["books"] != float64(1) {
		t.Fatalf("out = %v", out)
	}
	if got.Commit != head || string(got.Books["help"].Files["start/a.md"]) != "# A\n" || len(got.Requests["COV-1"].Files) != 3 || got.Map == "" {
		t.Fatalf("posted bundle = %+v", got)
	}
}

func TestMCPBookImportRefused(t *testing.T) {
	dir, _ := bookCheckout(t)
	var got bookBundle
	sess := bookImportSession(t, http.StatusUnprocessableEntity,
		`{"error":"the books or the map aren't valid","findings":[{"level":"error","code":"bad-map","file":"metafore/map.yml","line":3,"message":"district a has no name"}]}`, &got)
	res, err := sess.CallTool(context.Background(), mcpParams("book_import", map[string]any{"dir": dir}))
	if err != nil {
		t.Fatal(err)
	}
	text := ""
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text += tc.Text
		}
	}
	if !res.IsError || !strings.Contains(text, "refused (422)") || !strings.Contains(text, "metafore/map.yml:3: bad-map: district a has no name") {
		t.Fatalf("result = %v %q", res.IsError, text)
	}
}
