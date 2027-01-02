package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/ident"
)

// attachJam is a fake Jam for uploads, sends and blob downloads.
type attachJam struct {
	uploads []string // X-Filename of each upload
	bodies  []string
	send    map[string]any
	short   string // the X-Short-Id a download answers with ("": none)
	path    string // the last download's path
}

func (j *attachJam) env(t *testing.T) func(string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/squawks/uploads":
			b, _ := io.ReadAll(r.Body)
			j.uploads, j.bodies = append(j.uploads, r.Header.Get("X-Filename")), append(j.bodies, string(b))
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"ref":"blb_`+strings.Repeat("0", 25)+string(rune('a'+len(j.uploads)))+`","size":3}`)
		case r.URL.Path == "/squawks" && r.Method == http.MethodPost:
			_ = json.NewDecoder(r.Body).Decode(&j.send)
			_, _ = io.WriteString(w, `{"id":"s1","channel":{"id":"chn_x"}}`)
		case strings.HasPrefix(r.URL.Path, "/squawks/blobs/"):
			j.path = r.URL.Path
			if j.short != "" {
				w.Header().Set("X-Short-Id", j.short)
			}
			w.Header().Set("Content-Type", "text/plain")
			w.Header().Set("Content-Disposition", `attachment; filename="../build.log"`)
			_, _ = io.WriteString(w, "log lines\n")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	env := map[string]string{"JAM_RUNTIME_ADDR": srv.URL, "JAM_IDENTITY_TOKEN": "tok-A", "HOME": t.TempDir()}
	return func(k string) string { return env[k] }
}

func TestMCPSendAttachUploadsThenSends(t *testing.T) {
	j := &attachJam{}
	getenv := j.env(t)
	dir := t.TempDir()
	a, b := filepath.Join(dir, "shot.png"), filepath.Join(dir, "notes.txt")
	_ = os.WriteFile(a, []byte("PNG"), 0o600)
	_ = os.WriteFile(b, []byte("hi"), 0o600)
	sess := connectMCP(t, getenv)
	callTool(t, sess, "send", map[string]any{"text": "see attached", "attach": []any{a, b}})
	if len(j.uploads) != 2 || j.uploads[0] != "shot.png" || j.bodies[0] != "PNG" || j.uploads[1] != "notes.txt" {
		t.Fatalf("uploads = %v %v", j.uploads, j.bodies)
	}
	refs, _ := j.send["attachments"].([]any)
	if len(refs) != 2 || j.send["body"] != "see attached" {
		t.Fatalf("send = %v", j.send)
	}
	res, err := sess.CallTool(context.Background(), mcpParams("send", map[string]any{"text": "x", "attach": []any{filepath.Join(dir, "missing")}}))
	if err == nil && !res.IsError {
		t.Fatal("a missing file should fail the send")
	}
}

func TestMCPFetchWritesOnce(t *testing.T) {
	j := &attachJam{}
	getenv := j.env(t)
	sess := connectMCP(t, getenv)
	ref := "blb_01j9q3aaaaaaaaaaaaaaaaaaaa"
	out := callTool(t, sess, "fetch", map[string]any{"ref": ref})
	p, _ := out["path"].(string)
	if want := filepath.Join(getenv("HOME"), "attachments", ref+"-build.log"); p != want {
		t.Fatalf("path = %q, want %q", p, want)
	}
	if b, _ := os.ReadFile(p); string(b) != "log lines\n" {
		t.Fatalf("content = %q", b)
	}
	if st, _ := os.Stat(filepath.Dir(p)); st.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode = %v", st.Mode())
	}
	res, err := sess.CallTool(context.Background(), mcpParams("fetch", map[string]any{"ref": ref}))
	if err == nil && !res.IsError {
		t.Fatal("fetching over an existing file should fail")
	}
	if res, err := sess.CallTool(context.Background(), mcpParams("fetch", map[string]any{"ref": "../etc"})); err == nil && !res.IsError {
		t.Fatal("a non-blob ref should fail")
	}
}

// fetch takes a short id, in any case, and names the file by the short id
// Jam answers with, whichever id it was given; a header that isn't an
// attachment id is ignored.
func TestMCPFetchShortID(t *testing.T) {
	j := &attachJam{short: "blb_aa0001"}
	getenv := j.env(t)
	sess := connectMCP(t, getenv)
	dir := filepath.Join(getenv("HOME"), "attachments")
	out := callTool(t, sess, "fetch", map[string]any{"ref": "BLB_AA0001"})
	if p, want := out["path"], filepath.Join(dir, "blb_aa0001-build.log"); p != want || j.path != "/squawks/blobs/BLB_AA0001" {
		t.Fatalf("path = %v (GET %s), want %s", p, j.path, want)
	}
	j.short = "blb_aa0002"
	if p, want := callTool(t, sess, "fetch", map[string]any{"ref": "blb_01j9q3aaaaaaaaaaaaaaaaaaaa"})["path"], filepath.Join(dir, "blb_aa0002-build.log"); p != want {
		t.Fatalf("by full id: path = %v, want %s", p, want)
	}
	j.short = "../escape"
	if p, want := callTool(t, sess, "fetch", map[string]any{"ref": "blb_aa0003"})["path"], filepath.Join(dir, "blb_aa0003-build.log"); p != want {
		t.Fatalf("a bad header: path = %v, want %s", p, want)
	}
}

// isRef takes exactly a short id or a full id of its kind: not another
// kind's, nor a prefix and some characters.
func TestIsRef(t *testing.T) {
	for _, c := range []struct {
		s    string
		k    ident.Kind
		want bool
	}{
		{"blb_aa1032", ident.Blob, true},
		{"BLB_AA1032", ident.Blob, true},
		{"blb_01j9q3aaaaaaaaaaaaaaaaaaaa", ident.Blob, true},
		{"brd_aa0007", ident.Board, true},
		{"brd_01j9q3aaaaaaaaaaaaaaaaaaaa", ident.Board, true},
		{"brd_aa0007", ident.Blob, false},
		{"blb_01j9q3aaaaaaaaaaaaaaaaaaaa", ident.Board, false},
		{"blb_abcdef", ident.Blob, false},
		{"blb_aa00", ident.Blob, false},
		{"blb_01j9q3aaaaaaaaaaaaaaaaa", ident.Blob, false},
		{"blb_91j9q3aaaaaaaaaaaaaaaaaa", ident.Blob, false},
		{"../etc", ident.Blob, false},
	} {
		if got := isRef(c.s, c.k); got != c.want {
			t.Errorf("isRef(%q, %s) = %v, want %v", c.s, c.k, got, c.want)
		}
	}
}

// A relative attach path is read from $HOME, not the MCP server's cwd; with
// HOME unset it is refused.
func TestMCPSendAttachRelativeToHome(t *testing.T) {
	j := &attachJam{}
	getenv := j.env(t)
	_ = os.WriteFile(filepath.Join(getenv("HOME"), "notes.txt"), []byte("hi"), 0o600)
	sess := connectMCP(t, getenv)
	callTool(t, sess, "send", map[string]any{"text": "x", "attach": []any{"notes.txt"}})
	if len(j.bodies) != 1 || j.bodies[0] != "hi" {
		t.Fatalf("uploads = %v", j.bodies)
	}
	noHome := connectMCP(t, func(k string) string {
		if k == "HOME" {
			return ""
		}
		return getenv(k)
	})
	if res, err := noHome.CallTool(context.Background(), mcpParams("send", map[string]any{"text": "x", "attach": []any{"notes.txt"}})); err == nil && !res.IsError {
		t.Fatal("a relative path with HOME unset should fail")
	}
}

// fetch with no path and HOME unset is refused (it would write under the
// cwd); an existing ~/attachments is tightened to 0700.
func TestMCPFetchHomeDir(t *testing.T) {
	j := &attachJam{}
	getenv := j.env(t)
	dir := filepath.Join(getenv("HOME"), "attachments")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	callTool(t, connectMCP(t, getenv), "fetch", map[string]any{"ref": "blb_aa0001"})
	if st, _ := os.Stat(dir); st.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode = %v, want 0700", st.Mode().Perm())
	}
	noHome := connectMCP(t, func(k string) string {
		if k == "HOME" {
			return ""
		}
		return getenv(k)
	})
	j.path = ""
	for _, in := range []map[string]any{{"ref": "blb_aa0002"}, {"ref": "blb_aa0002", "path": "x.log"}} {
		if res, err := noHome.CallTool(context.Background(), mcpParams("fetch", in)); err == nil && !res.IsError {
			t.Fatalf("fetch %v with HOME unset should fail", in)
		}
	}
	if j.path != "" {
		t.Fatalf("fetch with HOME unset downloaded %s first", j.path)
	}
}

// A relative fetch path is under $HOME, as a relative attach path is, so
// fetch then attach of "x.log" name the same file.
func TestMCPFetchRelativeToHome(t *testing.T) {
	j := &attachJam{}
	getenv := j.env(t)
	sess := connectMCP(t, getenv)
	out := callTool(t, sess, "fetch", map[string]any{"ref": "blb_aa0001", "path": "x.log"})
	if p, want := out["path"], filepath.Join(getenv("HOME"), "x.log"); p != want {
		t.Fatalf("path = %v, want %s", p, want)
	}
	callTool(t, sess, "send", map[string]any{"text": "x", "attach": []any{"x.log"}})
	if len(j.bodies) != 1 || j.bodies[0] != "log lines\n" {
		t.Fatalf("uploads = %q", j.bodies)
	}
}
