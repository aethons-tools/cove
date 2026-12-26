package main

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// booksJam is a fake Jam serving the reading routes from an in-memory
// store: book help, whose start.md has COV-1's mark, and COV-2, written
// against COV-1's text (after: [COV-1]). It records the last request's URI.
func booksJam(t *testing.T) (env func(string) string, uri *string) {
	t.Helper()
	store := books.NewMem(anchors.StripMarks)
	set := books.Set{
		Commit: "c1",
		Books: []books.BookFiles{{
			Book: books.Book{Name: "jam", Folder: "help", Label: "help/"},
			Files: []books.File{
				{Path: "nav.md", Data: []byte("* [](start.md)\n")},
				{Path: "start.md", Data: []byte("# Start\n\n:::mf-ins{req=COV-1}\nSign in :mf-ins[with your key]{req=COV-2} first.\n:::\n")},
			},
		}},
		Requests: []books.Request{
			{ID: "COV-1", Config: []byte("title: One\n")},
			{ID: "COV-2", Config: []byte("title: Two\nafter: [COV-1]\n"),
				Check: &status.Request{BlockedBy: []string{"COV-1"}}},
		},
		Map:     &status.Map{Title: "Cove"},
		MapYAML: []byte("title: Cove\ndistricts: []\n"),
	}
	if _, err := store.Replace(context.Background(), "prj_a", set); err != nil {
		t.Fatal(err)
	}
	reader := &jam.BookReader{Store: store, Log: slog.New(slog.DiscardHandler)}
	var last string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		last = r.URL.RequestURI()
		rest, ok := strings.CutPrefix(r.URL.Path, "/squawks/books")
		if !ok || !reader.ServeRead(w, r, "prj_a", rest) {
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	vars := map[string]string{"JAM_RUNTIME_ADDR": srv.URL, "JAM_IDENTITY_TOKEN": "tok-A", "HOME": t.TempDir()}
	return func(k string) string { return vars[k] }, &last
}

// connectBookTools connects a client to a server with only the reading
// tools: registering them on the intercom server is the wire-up's.
func connectBookTools(t *testing.T, getenv func(string) string) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	client, cfgErr := newMessagingClient(getenv)
	s := mcp.NewServer(&mcp.Implementation{Name: "intercom", Version: "0.1.0"}, nil)
	addBookReadTools(s, client, cfgErr)
	ct, st := mcp.NewInMemoryTransports()
	ss, err := s.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	sess, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close() })
	return sess
}

func TestBookReadTools(t *testing.T) {
	env, uri := booksJam(t)
	sess := connectBookTools(t, env)
	for _, c := range []struct {
		tool  string
		args  map[string]any
		uri   string
		wants []string
	}{
		{"book_pages", map[string]any{}, "/squawks/books/pages",
			[]string{`"path":"help/start.md"`, `"label":"help/start"`, `"title":"Start"`}},
		{"book_pages", map[string]any{"book": "help"}, "/squawks/books/pages?book=help", []string{`"folder":"help"`}},
		{"book_read", map[string]any{"page": "help/start.md"}, "/squawks/books/pages/help/start.md",
			[]string{`"text":"# Start\n\n\n"`}},
		// COV-2 is after COV-1: asking for it applies COV-1 first.
		{"book_read", map[string]any{"page": "help/start.md", "requests": []string{"COV-2"}}, "/squawks/books/pages/help/start.md?requests=COV-2",
			[]string{`Sign in with your key first.`, `"applied":["COV-1","COV-2"]`}},
		{"book_read", map[string]any{"page": "help/start.md", "requests": []string{"all"}}, "/squawks/books/pages/help/start.md?requests=all",
			[]string{`"applied":["COV-1","COV-2"]`}},
		// all anywhere in the list is all.
		{"book_read", map[string]any{"page": "help/start.md", "requests": []string{"COV-1", "all"}}, "/squawks/books/pages/help/start.md?requests=all",
			[]string{`"applied":["COV-1","COV-2"]`}},
		{"request_read", map[string]any{"id": "COV-2"}, "/squawks/books/requests/COV-2",
			[]string{`"request_yml":"title: Two\nafter: [COV-1]`, `"blockedBy":["COV-1"]`, `"files":[]`}},
		{"map_read", map[string]any{}, "/squawks/books/map", []string{`"title":"Cove"`, `"yaml":"title: Cove\ndistricts: []\n"`, `"version":1`}},
	} {
		text, isErr := toolText(t, sess, c.tool, c.args)
		if isErr || *uri != c.uri {
			t.Errorf("%s %v: GET %s err=%v → %s", c.tool, c.args, *uri, isErr, text)
			continue
		}
		for _, w := range c.wants {
			if !strings.Contains(text, w) {
				t.Errorf("%s %v → %s; want %s in it", c.tool, c.args, text, w)
			}
		}
	}
}

func TestBookReadToolsRefuse(t *testing.T) {
	env, _ := booksJam(t)
	sess := connectBookTools(t, env)
	for _, c := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"book_read", map[string]any{"page": "help/missing.md"}, "unknown page help/missing.md"},
		{"book_read", map[string]any{"page": "help/start.md", "requests": []string{"COV-9"}}, "unknown request COV-9"},
		{"request_read", map[string]any{"id": "COV-9"}, "unknown request COV-9"},
		{"book_pages", map[string]any{"book": "nope"}, "unknown book nope"},
		{"book_read", map[string]any{"page": "help/../x.md"}, "not a page path"},
		{"book_read", map[string]any{"page": ""}, "page is required"},
		{"book_read", map[string]any{"page": "help/start.md", "requests": []string{"a/b"}}, "not a work item"},
		{"book_read", map[string]any{"page": "help/start.md", "specs": []string{"a/b"}}, "not a work item"},
		{"request_read", map[string]any{"id": "../map"}, "not a request id"},
	} {
		text, isErr := toolText(t, sess, c.tool, c.args)
		if !isErr || !strings.Contains(text, c.want) {
			t.Errorf("%s %v → err=%v %s; want an error with %q", c.tool, c.args, isErr, text, c.want)
		}
	}
}

func TestBookReadToolsIDs(t *testing.T) {
	env, uri := booksJam(t)
	sess := connectBookTools(t, env)
	for _, c := range []struct {
		args map[string]any
		uri  string
	}{
		{map[string]any{"page": "help/start.md", "ids": true}, "/squawks/books/pages/help/start.md?ids=1"},
		{map[string]any{"page": "p1a"}, "/squawks/books/pages/p1a"},
	} {
		*uri = ""
		toolText(t, sess, "book_read", c.args) // the fake Jam may refuse the id; the URI is what is checked
		if *uri != c.uri {
			t.Errorf("book_read %v: GET %q, want %q", c.args, *uri, c.uri)
		}
	}
	*uri = ""
	text, isErr := toolText(t, sess, "book_read", map[string]any{"page": "p1a/../x"})
	if !isErr || !strings.Contains(text, "not a page path") || *uri != "" {
		t.Errorf("p1a/../x: err=%v %s, Jam called with %q", isErr, text, *uri)
	}
}
