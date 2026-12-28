package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// booksAdminFixture is an admin server over a marks project "acme" (with one
// page when withBooks); seen records each put-book body.
func booksAdminFixture(t *testing.T, withBooks bool) (url string, mem *books.Mem, projectID string, seen *[]string) {
	t.Helper()
	store := jam.NewMemStore()
	if err := store.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	p, _ := store.GetProject("acme")
	projectID = string(p.ID)
	mem = books.NewMem(anchors.StripMarks)
	if withBooks {
		ctx := context.Background()
		set := books.Set{Commit: "c1", Books: []books.BookFiles{{
			Book:  books.Book{Name: "help", Folder: "help", Config: []byte("name: help\ntitle: Help\n")},
			Files: []books.File{{Path: "start.md", Data: []byte("# Start\n\nHello.\n")}},
		}}}
		if _, err := mem.Replace(ctx, projectID, set); err != nil {
			t.Fatal(err)
		}
	}
	locks := &jam.BooksLocks{}
	sw := &jam.BooksSwitch{Store: store, Books: mem, Trees: mem, Locks: locks}
	set := &jam.BookSettings{Trees: mem, Locks: locks}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	admin := jam.NewAdminHandler(store, nil, nil, jam.LoopbackAuthenticator{}, func(string) bool { return false }, nil, log, nil,
		jam.WithBooksAdmin(store, sw, set, nil))
	seen = new([]string)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			body, _ := io.ReadAll(r.Body)
			*seen = append(*seen, string(body))
			r.Body = io.NopCloser(strings.NewReader(string(body)))
		}
		admin.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return ts.URL, mem, projectID, seen
}

func TestBooksSwitchCommand(t *testing.T) {
	url, mem, id, _ := booksAdminFixture(t, true)
	code, out, errs := runJam("books", "switch", "--project", "acme", "--admin-url", url)
	if code != 0 || !strings.Contains(out, "dry run, nothing stored") || !strings.Contains(out, "1 pages") {
		t.Fatalf("dry run: code=%d out=%q err=%q", code, out, errs)
	}
	if m, _ := mem.Model(context.Background(), id); m != books.ModelMarks {
		t.Fatalf("a dry run switched the project: %q", m)
	}
	code, out, errs = runJam("books", "switch", "--project", "acme", "--admin-url", url, "--apply")
	if code != 0 || !strings.Contains(out, "; switched") {
		t.Fatalf("apply: code=%d out=%q err=%q", code, out, errs)
	}
	if code, _, _ := runJam("books", "switch", "--project", "acme", "--admin-url", url, "--apply"); code != 1 {
		t.Fatalf("again: code=%d, want 1", code)
	}

	// A conversion with an error problem fails the dry run as well as the apply.
	url, mem, id, _ = booksAdminFixture(t, true)
	if err := mem.SeedRequest(id, books.Request{ID: "COV-1", Unit: "ACME-7", Author: "user:ada", Config: []byte("- not\n- a mapping\n")}); err != nil {
		t.Fatal(err)
	}
	code, out, errs = runJam("books", "switch", "--project", "acme", "--admin-url", url)
	if code != 1 || !strings.Contains(out, "error bad-request") {
		t.Fatalf("dry run with errors: code=%d out=%q err=%q, want 1", code, out, errs)
	}
	code, out, errs = runJam("books", "switch", "--project", "acme", "--admin-url", url, "--apply")
	if code != 1 || !strings.Contains(out, "error bad-request") {
		t.Fatalf("apply with errors: code=%d out=%q err=%q, want 1", code, out, errs)
	}
	if m, _ := mem.Model(context.Background(), id); m != books.ModelMarks {
		t.Fatalf("a conversion with errors switched the project: %q", m)
	}
}

func TestBooksPutBookCommand(t *testing.T) {
	url, mem, id, seen := booksAdminFixture(t, false)
	code, out, errs := runJam("books", "put-book", "--project", "acme", "--admin-url", url,
		"--folder", "help", "--name", "help", "--title", "Help")
	if code != 0 {
		t.Fatalf("put-book: code=%d out=%q err=%q", code, out, errs)
	}
	got, err := mem.TreeBooks(context.Background(), id)
	if err != nil || len(got) != 1 || got[0].Title != "Help" {
		t.Fatalf("stored %+v, %v", got, err)
	}
	// Team-only pages are marked on the page, and a book has no label: the flags are gone.
	if code, _, _ := runJam("books", "put-book", "--project", "acme", "--admin-url", url, "--folder", "help", "--label", "help/"); code != 2 {
		t.Errorf("--label: code=%d, want 2", code)
	}
	if code, _, _ := runJam("books", "put-book", "--project", "acme", "--admin-url", url, "--folder", "help", "--internal-areas", "ops"); code != 2 {
		t.Errorf("--internal-areas: code=%d, want 2", code)
	}
	code, _, errs = runJam("books", "put-book", "--project", "acme", "--admin-url", url, "--folder", "help", "--public")
	if code != 0 {
		t.Fatalf("--public: code=%d err=%q", code, errs)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte((*seen)[1]), &body); err != nil || len(body) != 2 || body["folder"] != "help" || body["public"] != true {
		t.Fatalf("second body %v, want only folder and public", (*seen)[1])
	}
	got, _ = mem.TreeBooks(context.Background(), id)
	if !got[0].Public || got[0].Title != "Help" {
		t.Fatalf("after --public: %+v", got[0])
	}
	if code, _, _ := runJam("books", "put-book", "--project", "acme", "--admin-url", url, "--public"); code != 2 {
		t.Fatalf("no --folder: code=%d, want 2", code)
	}
}

// publishAdminFixture is an admin server over a tree project "acme" whose
// books help (public) and notes hold a page each; published records the
// branch updates that reach the fake GitHub.
func publishAdminFixture(t *testing.T) (url string, published *[]string) {
	t.Helper()
	store := jam.NewMemStore()
	if err := store.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	p, _ := store.GetProject("acme")
	mem := books.NewMem(anchors.StripMarks)
	ctx := context.Background()
	if err := mem.CreateBookSet(ctx, string(p.ID)); err != nil {
		t.Fatal(err)
	}
	for _, b := range []books.TreeBook{{Folder: "help", Name: "help", Title: "Help", Public: true}, {Folder: "notes", Name: "notes", Title: "Notes"}} {
		if err := mem.PutBook(ctx, string(p.ID), b); err != nil {
			t.Fatal(err)
		}
	}
	published = new([]string)
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/git/ref/heads/books-export"):
			_, _ = io.WriteString(w, `{"object":{"sha":"c0"}}`)
		case r.Method == "GET":
			_, _ = io.WriteString(w, `{"tree":{"sha":"t0"}}`)
		case r.Method == "PATCH":
			*published = append(*published, r.URL.RequestURI())
			_, _ = io.WriteString(w, `{}`)
		default:
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"sha":"x1"}`)
		}
	}))
	t.Cleanup(gh.Close)
	st := cmdReposStore{Store: store}
	cs := cmdConns{Store: st}
	bf := &jam.GitHubBranchFiles{Store: cs, Creds: cmdCreds{}, API: gh.URL}
	pub := &jam.ManualPublisher{Store: st, Trees: mem, Branch: bf}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	admin := jam.NewAdminHandler(st, nil, nil, jam.LoopbackAuthenticator{}, func(string) bool { return false }, nil, log, nil,
		jam.WithBooksAdmin(st, &jam.BooksSwitch{Store: st, Books: mem, Trees: mem}, &jam.BookSettings{Trees: mem}, pub))
	ts := httptest.NewServer(admin)
	t.Cleanup(ts.Close)
	return ts.URL, published
}

type cmdReposStore struct{ jam.Store }

func (s cmdReposStore) GetProject(name string) (jam.Project, bool) {
	p, ok := s.Store.GetProject(name)
	p.Repos = []jam.ProjectRepo{{Repo: "acme/docs", Connection: "c-read", Publish: "c-pub"}}
	return p, ok
}

type cmdConns struct{ jam.Store }

func (cmdConns) GetConnection(id ident.ID) (jam.Connection, bool) {
	return jam.Connection{ID: id, Name: string(id), Kind: "github", Status: jam.StatusLive, CredName: "tok"}, true
}

type cmdCreds struct{}

func (cmdCreds) Resolve(string) (string, error) { return "secret", nil }

func TestBooksPublishCommand(t *testing.T) {
	url, published := publishAdminFixture(t)
	code, out, errs := runJam("books", "publish", "--project", "acme", "--admin-url", url, "--folder", "help")
	if code != 0 || !strings.Contains(out, "published acme/docs books-export help.json: 0 pages") || len(*published) != 1 {
		t.Fatalf("publish: code=%d out=%q err=%q published=%v", code, out, errs, *published)
	}
	*published = nil
	code, out, errs = runJam("books", "publish", "--project", "acme", "--admin-url", url, "--folder", "notes", "--dry-run")
	if code != 0 || !strings.Contains(out, "0 pages, 0 files; dry run, nothing published") || len(*published) != 0 {
		t.Fatalf("dry run: code=%d out=%q err=%q published=%v", code, out, errs, *published)
	}
	if code, _, errs := runJam("books", "publish", "--project", "acme", "--admin-url", url, "--folder", "notes"); code != 1 || !strings.Contains(errs, "409") && !strings.Contains(errs, "public") {
		t.Errorf("a book that isn't public: code=%d err=%q, want 1", code, errs)
	}
	if code, _, _ := runJam("books", "publish", "--project", "acme", "--admin-url", url); code != 2 {
		t.Errorf("no --folder: code=%d, want 2", code)
	}
}

// jam books verify is gone with the books' git copy (books-copy.md);
// switch, put-book and publish stay.
func TestBooksVerifyGone(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"books", "verify"}, func(string) string { return "" }, &out, &errb); code != 2 {
		t.Fatalf("jam books verify = %d, stdout %q; want 2 (usage)", code, out.String())
	}
	if !strings.Contains(errb.String(), "expected switch|put-book|publish") {
		t.Errorf("stderr %q: want the usage naming switch|put-book|publish", errb.String())
	}
}

func TestBooksCommand(t *testing.T) {
	env := func(string) string { return "" }
	var out, errb bytes.Buffer
	for _, args := range [][]string{{"books"}, {"books", "check"}} {
		out.Reset()
		errb.Reset()
		if code := run(args, env, &out, &errb); code != 2 || !strings.Contains(errb.String(), "switch|put-book|publish") {
			t.Errorf("jam %v = %d, stderr %q", args, code, errb.String())
		}
	}
}
