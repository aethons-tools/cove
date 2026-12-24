package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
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
		jam.WithBooksAdmin(store, sw, set))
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
}

func TestBooksPutBookCommand(t *testing.T) {
	url, mem, id, seen := booksAdminFixture(t, false)
	code, out, errs := runJam("books", "put-book", "--project", "acme", "--admin-url", url,
		"--folder", "help", "--name", "help", "--title", "Help", "--label", "help/", "--internal-areas", "ops, hr,")
	if code != 0 {
		t.Fatalf("put-book: code=%d out=%q err=%q", code, out, errs)
	}
	got, err := mem.TreeBooks(context.Background(), id)
	if err != nil || len(got) != 1 || got[0].Title != "Help" || got[0].Label != "help/" || !slices.Equal(got[0].InternalAreas, []string{"ops", "hr"}) {
		t.Fatalf("stored %+v, %v", got, err)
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
	if !got[0].Public || got[0].Label != "help/" {
		t.Fatalf("after --public: %+v", got[0])
	}
	if code, _, _ := runJam("books", "put-book", "--project", "acme", "--admin-url", url, "--public"); code != 2 {
		t.Fatalf("no --folder: code=%d, want 2", code)
	}
}
