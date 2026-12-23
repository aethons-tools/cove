package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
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
	b, err := buildBookBundle(context.Background(), dir)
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
		Map: "title: App\ndistricts: []\n",
	}
	if !reflect.DeepEqual(b, want) {
		t.Fatalf("bundle = %+v\nwant %+v", b, want)
	}

	// Without a map.yml, no map.
	if err := os.Remove(filepath.Join(dir, "metafore", "map.yml")); err != nil {
		t.Fatal(err)
	}
	if _, err := buildBookBundle(context.Background(), dir); err == nil || !strings.Contains(err.Error(), "commit or stash") {
		t.Fatalf("a metafore/ with changes: err = %v", err)
	}
	if out, err := exec.Command("git", "-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qam", "no map").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	b, err = buildBookBundle(context.Background(), dir)
	if err != nil || b.Map != "" || b.Commit == head {
		t.Fatalf("bundle = %+v, %v", b, err)
	}
}

// A dir in a folder of the checkout reads the checkout's root: its
// metafore/, and its changes.
func TestBuildBookBundleFromAFolder(t *testing.T) {
	dir, head := bookCheckout(t)
	sub := filepath.Join(dir, "metafore", "books")
	want, err := buildBookBundle(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := buildBookBundle(context.Background(), sub); err != nil || b.Commit != head || !reflect.DeepEqual(b, want) {
		t.Fatalf("bundle from a folder = %+v, %v; want the root's, %+v", b, err, want)
	}
	if err := os.WriteFile(filepath.Join(sub, "help", "start", "a.md"), []byte("# A, changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := buildBookBundle(context.Background(), sub); err == nil || !strings.Contains(err.Error(), "commit or stash") {
		t.Fatalf("a folder of a checkout whose metafore/ has changes: err = %v", err)
	}
}

func TestBuildBookBundleRefuses(t *testing.T) {
	if _, err := buildBookBundle(context.Background(), t.TempDir()); err == nil {
		t.Error("not a checkout: no error")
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
	// check is ignored: a file that isn't there doesn't fail the import.
	out := callTool(t, sess, "book_import", map[string]any{"dir": dir, "check": filepath.Join(t.TempDir(), "none.json")})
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

// The import reads HEAD, not the working tree: a file git ignores under
// metafore/books/ isn't posted, and a committed image comes through byte
// for byte.
func TestMCPBookImportReadsHEAD(t *testing.T) {
	dir, head := bookCheckout(t)
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0xff, '\n', 0xfe}
	for p, data := range map[string][]byte{
		".gitignore":                          []byte("metafore/books/help/start/ignored.md\n"),
		"metafore/books/help/images/logo.png": png,
	} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(p)), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "logo"}} {
		args = append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	// Written after the commit, and ignored, so the tree isn't dirty.
	if err := os.WriteFile(filepath.Join(dir, "metafore", "books", "help", "start", "ignored.md"), []byte("# Ignored\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var got bookBundle
	sess := bookImportSession(t, http.StatusOK, `{"commit":"`+head+`","changed":true,"books":1,"requests":1,"map":true}`, &got)
	callTool(t, sess, "book_import", map[string]any{"dir": dir})
	files := got.Books["help"].Files
	if _, ok := files["start/ignored.md"]; ok {
		t.Error("an ignored file was posted")
	}
	if !bytes.Equal(files["images/logo.png"], png) {
		t.Errorf("images/logo.png = %v, want %v", files["images/logo.png"], png)
	}
	if string(files["start/a.md"]) != "# A\n" || string(files["images/shot.png"]) != "PNG" {
		t.Errorf("committed files = %v", files)
	}
}

func TestConvertBundle(t *testing.T) {
	b := bookBundle{
		Commit: "abc",
		Map:    "title: App\n",
		Books: map[string]bookBundleDir{"help": {Files: map[string][]byte{
			"book.yml":        []byte("name: help\n"),
			"start/a.md":      []byte("# A\n\n:::mf-change{req=COV-1 id=1}\nOld.\n:::\n"),
			"start/gone.md":   []byte("# Gone\n"),
			"images/shot.png": []byte("PNG"),
		}}},
		Requests: map[string]bookBundleDir{
			"COV-1": {Files: map[string][]byte{
				"request.yml":     []byte("title: T\nchangelog: C\nremoves:\n  help/start/gone.md: sha256:0000000000000000000000000000000000000000000000000000000000000000\nslots:\n  1:\n    anchored: sha256:0000000000000000000000000000000000000000000000000000000000000000\n    text: New.\n"),
				"help/start/b.md": []byte("# B\n"),
			}},
		},
	}
	got, problems, err := convertBundle(b, func(page string) string { return "7" })
	if err != nil {
		t.Fatal(err)
	}
	if got.Commit != "abc" || got.Map != "title: App\n" {
		t.Errorf("commit and map: %q %q", got.Commit, got.Map)
	}
	help := got.Books["help"].Files
	if want := "# A\n\n:::mf-del{req=COV-1}\nOld.\n:::\n:::mf-ins{req=COV-1}\nNew.\n:::\n"; string(help["start/a.md"]) != want {
		t.Errorf("a.md:\n%s\nwant:\n%s", help["start/a.md"], want)
	}
	if string(help["images/shot.png"]) != "PNG" || string(help["book.yml"]) != "name: help\n" {
		t.Errorf("other files: %q", help)
	}
	r := got.Requests["COV-1"].Files
	if want := "title: T\nchangelog: C\nremoves:\n  help/start/gone.md: \"7\"\n"; string(r["request.yml"]) != want {
		t.Errorf("request.yml:\n%s\nwant:\n%s", r["request.yml"], want)
	}
	if string(r["help/start/b.md"]) != "# B\n" {
		t.Errorf("new page: %q", r["help/start/b.md"])
	}
	// Both hashes are stale.
	var codes []string
	for _, p := range problems {
		codes = append(codes, p.Code)
	}
	if !reflect.DeepEqual(codes, []string{"stale", "stale"}) {
		t.Errorf("problems: %+v", problems)
	}
}

// failingFS is a tree whose every read fails.
type failingFS struct{}

func (failingFS) Open(string) (fs.File, error) { return nil, errors.New("disk on fire") }

// A tree that can't be read is refused, and the bundle left as it was.
func TestConvertTreeReadFails(t *testing.T) {
	b := bookBundle{Commit: "abc", Books: map[string]bookBundleDir{"help": {Files: map[string][]byte{"a.md": []byte("# A\n")}}}}
	got, _, err := convertTree(b, failingFS{}, func(string) string { return "1" })
	if err == nil || !strings.Contains(err.Error(), "reading the bundle: ") || !strings.Contains(err.Error(), "disk on fire") {
		t.Fatalf("err = %v; want the read's", err)
	}
	if !reflect.DeepEqual(got, b) {
		t.Errorf("the bundle changed: %+v", got)
	}
}

func TestConvertBundleRefusesARequestItCantConvert(t *testing.T) {
	page := []byte("# A\n\n:mf-insert{req=COV-1 id=1}\n")
	for name, files := range map[string]map[string][]byte{
		"unreadable":     {"request.yml": []byte("- not a mapping\n")},
		"no changelog":   {"request.yml": []byte("title: T\nslots:\n  1:\n    text: x\n")},
		"no request.yml": {"help/b.md": []byte("# B\n")},
	} {
		t.Run(name, func(t *testing.T) {
			b := bookBundle{
				Books:    map[string]bookBundleDir{"help": {Files: map[string][]byte{"book.yml": []byte("name: help\n"), "a.md": page}}},
				Requests: map[string]bookBundleDir{"COV-1": {Files: files}},
			}
			got, problems, err := convertBundle(b, func(string) string { return "1" })
			if err == nil {
				t.Fatal("no error")
			}
			if len(problems) == 0 {
				t.Error("no problems")
			}
			if !reflect.DeepEqual(got, b) {
				t.Errorf("the bundle changed: %+v", got)
			}
		})
	}
}
