package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// booksJam is a fake Jam serving the reading routes from an in-memory
// store with project prj_a on the block model: book help, whose start.md
// reads "Sign in first.", COV-1, which rewords it "Sign in with your key
// first.", and COV-2, after COV-1. It records the last request's URI.
func booksJam(t *testing.T) (env func(string) string, uri *string) {
	t.Helper()
	ctx := context.Background()
	store := books.NewMem(anchors.StripMarks)
	set := books.Set{
		Commit:  "c1",
		Map:     &status.Map{Title: "Cove"},
		MapYAML: []byte("title: Cove\ndistricts: []\n"),
	}
	if _, err := store.Replace(ctx, "prj_a", set); err != nil {
		t.Fatal(err)
	}
	pg, probs := tree.FromMarkdown("help", "start.md", "# Start\n\nSign in first.\n", &tree.Counter{}, nil)
	if pg == nil || len(probs) > 0 {
		t.Fatalf("FromMarkdown: %v", probs)
	}
	start := *pg
	start.Label = "help/start"
	var goal tree.Page
	raw, _ := json.Marshal(start)
	if err := json.Unmarshal(raw, &goal); err != nil {
		t.Fatal(err)
	}
	goal.Doc.Content[len(goal.Doc.Content)-1].Content[0].Text = "Sign in with your key first."
	edits := tree.Diff(tree.Pages{start.ID: &start}, tree.Pages{goal.ID: &goal})
	bk := []books.TreeBook{{Folder: "help", Name: "help", Title: "Help", Label: "help/", Nav: []books.NavEntry{{Page: start.ID, Title: "Start"}}}}
	reqs := []books.TreeRequest{
		{ID: "COV-1", Title: "One", Changelog: "x", Edits: edits, State: books.Approved, Version: 1, Base: 1},
		{ID: "COV-2", Title: "Two", Changelog: "x", After: []string{"COV-1"}, State: books.Approved, Version: 1, Base: 1,
			Check: &status.Request{BlockedBy: []string{"COV-1"}}},
	}
	if err := store.SwitchToTree(ctx, "prj_a", bk, []tree.Page{start}, nil, reqs); err != nil {
		t.Fatal(err)
	}
	reader := &jam.BookReader{Store: store, Trees: store, Log: slog.New(slog.DiscardHandler)}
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
			[]string{`"pages":[{"id":"p1","title":"Start"}]`}},
		{"book_pages", map[string]any{"book": "help"}, "/squawks/books/pages?book=help", []string{`"folder":"help"`}},
		{"book_read", map[string]any{"page": "p1"}, "/squawks/books/pages/p1",
			[]string{`"text":"# Start\n\nSign in first.\n"`}},
		// COV-2 is after COV-1: asking for it applies COV-1 first.
		{"book_read", map[string]any{"page": "p1", "requests": []string{"COV-2"}}, "/squawks/books/pages/p1?requests=COV-2",
			[]string{`Sign in :mf-ins[with your key ]{req=COV-1}first.`, `"applied":["COV-1","COV-2"]`}},
		{"book_read", map[string]any{"page": "p1", "requests": []string{"all"}}, "/squawks/books/pages/p1?requests=all",
			[]string{`"applied":["COV-1","COV-2"]`}},
		// all anywhere in the list is all.
		{"book_read", map[string]any{"page": "p1", "requests": []string{"COV-1", "all"}}, "/squawks/books/pages/p1?requests=all",
			[]string{`"applied":["COV-1","COV-2"]`}},
		{"request_read", map[string]any{"id": "COV-2"}, "/squawks/books/requests/COV-2",
			[]string{`"title":"Two"`, `"after":["COV-1"]`, `"blockedBy":["COV-1"]`, `"pages":[]`}},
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

// book_pages and book_read name pages by id, in nav order.
func TestBookReadToolsDescribePagesByID(t *testing.T) {
	env, _ := booksJam(t)
	sess := connectBookTools(t, env)
	res, err := sess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"book_pages": {"by id (what book_read and spec_edit take) and title", "in the book's nav order, then the pages no nav entry lists"},
		"book_read":  {"by its id, as book_pages lists it"},
	}
	for _, tool := range res.Tools {
		for _, w := range want[tool.Name] {
			if !strings.Contains(tool.Description, w) {
				t.Errorf("%s's description lacks %q: %s", tool.Name, w, tool.Description)
			}
		}
		if _, ok := want[tool.Name]; ok && (strings.Contains(tool.Description, "path") || strings.Contains(tool.Description, "label")) {
			t.Errorf("%s's description still names paths or labels: %s", tool.Name, tool.Description)
		}
		delete(want, tool.Name)
	}
	if len(want) > 0 {
		t.Errorf("tools not listed: %v", want)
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
		{"book_read", map[string]any{"page": "p999"}, "unknown page p999"},
		{"book_read", map[string]any{"page": "help/start.md"}, "not a page id"},
		{"book_read", map[string]any{"page": "p1", "requests": []string{"COV-9"}}, "unknown request COV-9"},
		{"request_read", map[string]any{"id": "COV-9"}, "unknown request COV-9"},
		{"book_pages", map[string]any{"book": "nope"}, "unknown book nope"},
		{"book_read", map[string]any{"page": "../x"}, "not a page id"},
		{"book_read", map[string]any{"page": ""}, "page is required"},
		{"book_read", map[string]any{"page": "p1", "requests": []string{"a/b"}}, "not a work item"},
		{"book_read", map[string]any{"page": "p1", "specs": []string{"a/b"}}, "not a work item"},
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
		{map[string]any{"page": "p1", "ids": true}, "/squawks/books/pages/p1?ids=1"},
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
	if !isErr || !strings.Contains(text, "not a page id") || *uri != "" {
		t.Errorf("p1a/../x: err=%v %s, Jam called with %q", isErr, text, *uri)
	}
}
