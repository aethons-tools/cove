package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/jam"
)

// exportCheckout makes a checkout of acme/app holding files, and returns
// its root.
func exportCheckout(t *testing.T, files map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	for p, s := range files {
		p = filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "https://github.com/acme/app.git"}} {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	return dir
}

// exportJam is a fake Jam answering GET /squawks/books/export with
// *status and *answer, and recording the request's URI.
type exportJam struct {
	status int
	answer any
	uri    string
}

func bookExportSession(t *testing.T, j *exportJam) *mcp.ClientSession {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/squawks/books/export" || r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer tok-A" {
			http.NotFound(w, r)
			return
		}
		j.uri = r.URL.RequestURI()
		w.WriteHeader(j.status)
		_ = json.NewEncoder(w).Encode(j.answer)
	}))
	t.Cleanup(srv.Close)
	env := map[string]string{"JAM_RUNTIME_ADDR": srv.URL, "JAM_IDENTITY_TOKEN": "tok-A", "HOME": t.TempDir()}
	client, cfgErr := newMessagingClient(func(k string) string { return env[k] })
	s := mcp.NewServer(&mcp.Implementation{Name: "intercom", Version: "0.1.0"}, nil)
	addBookExportTool(s, client, cfgErr)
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

func exportFile(path, data string, rev int64) jam.BookExportFile {
	return jam.BookExportFile{Path: path, Data: []byte(data), Hash: books.FileHash([]byte(data)), Revision: rev}
}

func helpCopy(files []jam.BookExportFile, removed ...string) jam.BookExportCopy {
	return jam.BookExportCopy{Book: "help", Path: "docs/help", Header: books.ManifestHeader("app", "help"), Files: files, Removed: removed}
}

// readCopy is the copy at dir/docs/help: its manifest, and each file's
// content by its path in the copy, checked against its line.
func readCopy(t *testing.T, dir string) (string, map[string]string) {
	t.Helper()
	root := filepath.Join(dir, "docs", "help")
	man, err := os.ReadFile(filepath.Join(root, books.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	m, err := books.ParseManifest(man)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	lines := m.ByPath()
	err = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if rel == books.ManifestFile || strings.HasPrefix(rel, "nested/") {
			return nil
		}
		b, err := os.ReadFile(p)
		if l, ok := lines[rel]; !ok || l.Hash != books.FileHash(b) {
			t.Errorf("%s: its line %+v doesn't match it", rel, l)
		}
		files[rel] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != len(files) {
		t.Errorf("the manifest has %d lines for %d files", len(lines), len(files))
	}
	return string(man), files
}

// A whole export, then a request's, then a rebased re-export of another,
// each leaving the copy matching its manifest.
func TestMCPBookExport(t *testing.T) {
	dir := exportCheckout(t, map[string]string{
		"README.md":                   "# app\n",
		"docs/help/a.md":              "# A, by hand\n",
		"docs/help/stray/x.md":        "not in Jam\n",
		"docs/help/nested/.manifest":  "# another copy\n",
		"docs/help/nested/n.md":       "nested\n",
		"docs/help/old.md":            "# Old\n",
		"docs/other/untouched.md":     "untouched\n",
		"docs/help/images/.gitignore": "*.tmp\n",
	})
	j := &exportJam{status: http.StatusOK}
	sess := bookExportSession(t, j)
	header := "# " + books.ManifestHeader("app", "help") + "\n"

	// Whole: the copy becomes what Jam sent; a stray file goes, a nested
	// copy stays.
	j.answer = jam.BookExport{Repo: "acme/app", Copies: []jam.BookExportCopy{helpCopy([]jam.BookExportFile{
		exportFile("a.md", "# A\n", 1), exportFile("book.yml", "name: help\n", 1), exportFile("old.md", "# Old\n", 1),
	})}}
	out := callTool(t, sess, "book_export", map[string]any{"dir": dir})
	if j.uri != "/squawks/books/export?repo=acme%2Fapp" {
		t.Fatalf("GET %s", j.uri)
	}
	if out["repo"] != "acme/app" || len(out["copies"].([]any)) != 1 {
		t.Fatalf("out = %v", out)
	}
	man, files := readCopy(t, dir)
	if want := map[string]string{"a.md": "# A\n", "book.yml": "name: help\n", "old.md": "# Old\n"}; !reflect.DeepEqual(files, want) {
		t.Fatalf("files = %v, want %v", files, want)
	}
	if !strings.HasPrefix(man, header) || !strings.Contains(man, "\na.md "+books.FileHash([]byte("# A\n"))+" 1 -\n") {
		t.Fatalf("manifest =\n%s", man)
	}
	for _, p := range []string{"docs/help/stray", "docs/help/images"} {
		if _, err := os.Stat(filepath.Join(dir, p)); !os.IsNotExist(err) {
			t.Errorf("%s is still there (%v)", p, err)
		}
	}
	for _, p := range []string{"docs/help/nested/n.md", "docs/help/nested/.manifest", "docs/other/untouched.md", "README.md"} {
		if _, err := os.Stat(filepath.Join(dir, p)); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}

	// A request: its files and their lines; the page it removes goes.
	j.answer = jam.BookExport{Repo: "acme/app", Request: "COV-1", Copies: []jam.BookExportCopy{helpCopy([]jam.BookExportFile{
		exportFile("a.md", "# A\n\nOne.\n", 2), exportFile("images/new.png", "PNG", 1),
	}, "old.md")}}
	out = callTool(t, sess, "book_export", map[string]any{"dir": dir, "request": "COV-1"})
	if j.uri != "/squawks/books/export?repo=acme%2Fapp&request=COV-1" {
		t.Fatalf("GET %s", j.uri)
	}
	wantCopy := map[string]any{"book": "help", "written": []any{"docs/help/a.md", "docs/help/images/new.png"}, "removed": []any{"docs/help/old.md"}}
	if !reflect.DeepEqual(out["copies"], []any{wantCopy}) {
		t.Fatalf("copies = %v", out["copies"])
	}
	man, files = readCopy(t, dir)
	if want := map[string]string{"a.md": "# A\n\nOne.\n", "book.yml": "name: help\n", "images/new.png": "PNG"}; !reflect.DeepEqual(files, want) {
		t.Fatalf("files = %v, want %v", files, want)
	}
	wantMan := header +
		"a.md " + books.FileHash([]byte("# A\n\nOne.\n")) + " 2 COV-1\n" +
		"book.yml " + books.FileHash([]byte("name: help\n")) + " 1 -\n" +
		"images/new.png " + books.FileHash([]byte("PNG")) + " 1 COV-1\n"
	if man != wantMan {
		t.Fatalf("manifest =\n%s\nwant\n%s", man, wantMan)
	}

	// A rebased re-export of another request on the same file: only its
	// line changes.
	j.answer = jam.BookExport{Repo: "acme/app", Request: "COV-2", Copies: []jam.BookExportCopy{helpCopy([]jam.BookExportFile{
		exportFile("a.md", "# A\n\nOne.\n\nTwo.\n", 3),
	})}}
	callTool(t, sess, "book_export", map[string]any{"dir": dir, "request": "COV-2"})
	man, files = readCopy(t, dir)
	if files["a.md"] != "# A\n\nOne.\n\nTwo.\n" || len(files) != 3 {
		t.Fatalf("files = %v", files)
	}
	wantMan = strings.Replace(wantMan, "a.md "+books.FileHash([]byte("# A\n\nOne.\n"))+" 2 COV-1", "a.md "+books.FileHash([]byte("# A\n\nOne.\n\nTwo.\n"))+" 3 COV-2", 1)
	if man != wantMan {
		t.Fatalf("manifest =\n%s\nwant\n%s", man, wantMan)
	}
}

func TestMCPBookExportRefused(t *testing.T) {
	dir := exportCheckout(t, nil)
	j := &exportJam{status: http.StatusConflict, answer: map[string]any{
		"error":    "request COV-4 isn't ready",
		"findings": []map[string]any{{"level": "decision", "code": "stale", "file": "metafore/requests/COV-4/request.yml", "line": 3, "message": "slot 1 is stale"}},
	}}
	sess := bookExportSession(t, j)
	text, isErr := toolText(t, sess, "book_export", map[string]any{"dir": dir, "request": "COV-4"})
	if !isErr || !strings.Contains(text, "book_export refused (409): request COV-4 isn't ready") || !strings.Contains(text, "metafore/requests/COV-4/request.yml:3: stale: slot 1 is stale") {
		t.Fatalf("result = %v %q", isErr, text)
	}
}

// The tool writes nothing outside a copy's folder, whatever Jam sends.
func TestMCPBookExportUncleanPaths(t *testing.T) {
	for name, c := range map[string]jam.BookExportCopy{
		"copy path":     {Book: "help", Path: "../out", Files: []jam.BookExportFile{exportFile("a.md", "x", 1)}},
		"file path":     helpCopy([]jam.BookExportFile{exportFile("../../a.md", "x", 1)}),
		"removed path":  helpCopy(nil, "/etc/passwd"),
		"the manifest":  helpCopy([]jam.BookExportFile{exportFile(".manifest", "x", 1)}),
		"absolute path": {Book: "help", Path: "/tmp/help"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := exportCheckout(t, nil)
			sess := bookExportSession(t, &exportJam{status: http.StatusOK, answer: jam.BookExport{Repo: "acme/app", Request: "COV-1", Copies: []jam.BookExportCopy{c}}})
			if text, isErr := toolText(t, sess, "book_export", map[string]any{"dir": dir, "request": "COV-1"}); !isErr || !strings.Contains(text, "clean relative path") {
				t.Fatalf("result = %v %q", isErr, text)
			}
		})
	}
}

func TestRepoOfRemote(t *testing.T) {
	for remote, want := range map[string]string{
		"https://github.com/acme/app.git":       "acme/app",
		"https://github.com/acme/app":           "acme/app",
		"https://x-access-token@github.com/a/b": "a/b",
		"git@github.com:acme/app.git":           "acme/app",
		"ssh://git@github.com/acme/app.git":     "acme/app",
		"https://github.com/acme/app/":          "acme/app",
	} {
		if got, err := repoOfRemote(remote); err != nil || got != want {
			t.Errorf("repoOfRemote(%q) = %q, %v; want %q", remote, got, err, want)
		}
	}
	for _, bad := range []string{"", "app", "https://github.com/app"} {
		if got, err := repoOfRemote(bad); err == nil {
			t.Errorf("repoOfRemote(%q) = %q, want an error", bad, got)
		}
	}
}

// A path Jam sends both as a file and removed is a page the request
// replaces: the tool keeps the file it wrote, and its line.
func TestWriteBookExportReplacedPage(t *testing.T) {
	dir := exportCheckout(t, map[string]string{"docs/help/old.md": "# Old\n"})
	out, err := writeBookExport(dir, jam.BookExport{Repo: "acme/app", Request: "COV-7", Copies: []jam.BookExportCopy{
		helpCopy([]jam.BookExportFile{exportFile("old.md", "# Old\n\nNew now.\n", 2)}, "old.md"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []bookExportCopy{{Book: "help", Written: []string{"docs/help/old.md"}}}; !reflect.DeepEqual(out.Copies, want) {
		t.Fatalf("copies = %+v, want %+v", out.Copies, want)
	}
	if _, files := readCopy(t, dir); files["old.md"] != "# Old\n\nNew now.\n" {
		t.Fatalf("files = %q", files)
	}
}
