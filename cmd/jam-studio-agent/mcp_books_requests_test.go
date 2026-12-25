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
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// requestsJam is a fake Jam serving the editing tools' routes, through
// jam.BookRequests, for a session of role editor, which project acme's
// books.writers lists, and the reading routes: book help, with start.md,
// and unit ACME-7, a parent with no request yet.
func requestsJam(t *testing.T) func(string) string {
	t.Helper()
	env, _ := editJam(t, false)
	return env
}

// treeFacts are the ids of treeRequestsJam's page help/start.md and of its
// block "Sign in first.", and of "Hello.".
type treeFacts struct{ Page, Node, Hello string }

// treeRequestsJam is requestsJam on a project whose books are switched to
// the block model: help/start.md reads "Sign in first." in its last block.
func treeRequestsJam(t *testing.T) (func(string) string, treeFacts) {
	t.Helper()
	return editJam(t, true)
}

func editJam(t *testing.T, onTrees bool) (func(string) string, treeFacts) {
	t.Helper()
	var facts treeFacts
	ctx := context.Background()
	st := jam.NewMemStore()
	if err := st.CreateProject("acme"); err != nil {
		t.Fatal(err)
	}
	if err := st.PutRole("acme", jam.Role{Name: "editor"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetProjectBooks("acme", jam.ProjectBooks{Writers: []string{"editor"}}); err != nil {
		t.Fatal(err)
	}
	p, _ := st.GetProject("acme")
	bs := books.NewMem(anchors.StripMarks)
	set := books.Set{Commit: "c1", Books: []books.BookFiles{{
		Book:  books.Book{Name: "help", Folder: "help", Config: []byte("name: help\n")},
		Files: []books.File{{Path: "start.md", Data: []byte("# Start\n\nHello.\n")}},
	}}}
	if _, err := bs.Replace(ctx, string(p.ID), set); err != nil {
		t.Fatal(err)
	}
	if onTrees {
		pg, probs := tree.FromMarkdown("help", "start.md", "# Start\n\nHello.\n\nSign in first.\n", &tree.Counter{}, nil)
		if pg == nil || len(probs) > 0 {
			t.Fatalf("FromMarkdown: %v", probs)
		}
		start := *pg
		start.Label = "help/start"
		bk := []books.TreeBook{{Folder: "help", Name: "help", Title: "Help", Label: "help/", Nav: []books.NavEntry{{Page: start.ID, Title: "Start"}}}}
		if err := bs.SwitchToTree(ctx, string(p.ID), bk, []tree.Page{start}, nil, nil); err != nil {
			t.Fatal(err)
		}
		facts.Page = start.ID
		for _, n := range start.Doc.Content {
			if tree.PlainText(n) == "Sign in first." {
				facts.Node = n.ID()
			}
			if tree.PlainText(n) == "Hello." {
				facts.Hello = n.ID()
			}
		}
		if facts.Node == "" {
			t.Fatal("no Sign in block")
		}
	}
	units := jam.NewMemUnitStore(nil, nil)
	if _, err := units.Create(ctx, p.ID, &jam.UnitRef{Connection: "con_lin", Key: "ACME-7"}, false); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	writes := &jam.BookRequestWrites{Requests: &jam.BookRequests{Store: st, Books: bs, Units: units, Log: log}}
	reader := &jam.BookReader{Store: bs, Units: units, Log: log}
	if onTrees {
		writes.Requests.Trees = bs
		reader.Trees = bs
	}
	inst := jam.Instance{ActorID: string(ident.New(ident.Session)), Project: "acme", Role: "editor", Name: "j.editor"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest, ok := strings.CutPrefix(r.URL.Path, "/squawks/books")
		if !ok || !writes.Serve(w, r, inst, p, rest) && !reader.ServeRead(w, r, string(p.ID), rest) {
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	vars := map[string]string{"JAM_RUNTIME_ADDR": srv.URL, "JAM_IDENTITY_TOKEN": "tok-A", "HOME": t.TempDir()}
	return func(k string) string { return vars[k] }, facts
}

// connectRequestTools connects a client to a server with only the editing
// tools: registering them on the intercom server is the wire-up's.
func connectRequestTools(t *testing.T, getenv func(string) string) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	client, cfgErr := newMessagingClient(getenv)
	s := mcp.NewServer(&mcp.Implementation{Name: "intercom", Version: "0.1.0"}, nil)
	addBookRequestTools(s, client, cfgErr)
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

func TestBookRequestTools(t *testing.T) {
	env := requestsJam(t)
	sess := connectRequestTools(t, env)
	for _, c := range []struct {
		tool  string
		args  map[string]any
		wants []string
	}{
		{"request_create", map[string]any{"unit": "ACME-7", "title": "Seven", "changelog": "Says hi"},
			[]string{`"id":"ACME-7"`, `"lifecycle":"draft"`, `"version":1`}},
		{"request_edit", map[string]any{"id": "ACME-7", "version": 1, "ops": []map[string]any{
			{"op": "change", "page": "help/start.md", "find": "Hello.", "text": "Hi."},
			{"op": "add-page", "path": "help/new.md", "text": "# New\n"},
		}}, []string{`"version":2`, `"files":["help/new.md"]`}},
		{"request_propose", map[string]any{"id": "ACME-7"}, []string{`"lifecycle":"proposed"`}},
	} {
		text, isErr := toolText(t, sess, c.tool, c.args)
		if isErr {
			t.Fatalf("%s %v → %s", c.tool, c.args, text)
		}
		for _, w := range c.wants {
			if !strings.Contains(text, w) {
				t.Errorf("%s %v → %s; want %s in it", c.tool, c.args, text, w)
			}
		}
	}
}

func TestBookRequestToolsRemove(t *testing.T) {
	env := requestsJam(t)
	sess := connectRequestTools(t, env)
	if text, isErr := toolText(t, sess, "request_create", map[string]any{"unit": "ACME-7", "title": "Seven", "changelog": "Says hi"}); isErr {
		t.Fatal(text)
	}
	if text, isErr := toolText(t, sess, "request_remove", map[string]any{"id": "ACME-7"}); isErr || !strings.Contains(text, `"lifecycle":"removed"`) {
		t.Fatalf("request_remove → %v %s", isErr, text)
	}
}

func TestBookRequestToolsRefuse(t *testing.T) {
	env := requestsJam(t)
	sess := connectRequestTools(t, env)
	if text, isErr := toolText(t, sess, "request_create", map[string]any{"unit": "ACME-7", "title": "Seven", "changelog": "Says hi"}); isErr {
		t.Fatal(text)
	}
	for _, c := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"request_create", map[string]any{"unit": "ACME-7", "title": "Again", "changelog": "x"}, "request_create refused (409): unit ACME-7 has a request"},
		{"request_edit", map[string]any{"id": "ACME-7", "version": 3, "ops": []map[string]any{{"op": "fields", "title": "x"}}}, "(409): request ACME-7 is at version 1"},
		{"request_edit", map[string]any{"id": "ACME-7", "version": 1, "ops": []map[string]any{{"op": "change", "page": "help/start.md", "find": "Nowhere", "text": "x"}}}, "(422): op 1 (change)"},
		{"request_edit", map[string]any{"id": "ACME-7", "version": 1, "ops": []map[string]any{}}, "needs ops"},
		{"request_edit", map[string]any{"id": "../x", "version": 1, "ops": []map[string]any{{"op": "fields"}}}, "not a request id"},
		{"request_propose", map[string]any{"id": "ACME-9"}, "(404)"},
		{"request_remove", map[string]any{"id": "a/b"}, "not a request id"},
	} {
		text, isErr := toolText(t, sess, c.tool, c.args)
		if !isErr || !strings.Contains(text, c.want) {
			t.Errorf("%s %v → err=%v %s; want an error with %q", c.tool, c.args, isErr, text, c.want)
		}
	}
}

// The spec tools name a work item: spec_edit's first edit makes its draft
// spec.
func TestSpecTools(t *testing.T) {
	env := requestsJam(t)
	sess := connectRequestTools(t, env)
	for _, c := range []struct {
		tool  string
		args  map[string]any
		wants []string
	}{
		{"spec_edit", map[string]any{"item": "ACME-7", "version": 0, "ops": []map[string]any{
			{"op": "fields", "title": "Seven", "changelog": "Says hi"},
			{"op": "change", "page": "help/start.md", "find": "Hello.", "text": "Hi."},
		}}, []string{`"id":"ACME-7"`, `"lifecycle":"draft"`, `"version":2`}},
		{"spec_read", map[string]any{"item": "ACME-7"}, []string{`"id":"ACME-7"`, `"version":2`}},
		{"spec_propose", map[string]any{"item": "ACME-7"}, []string{`"lifecycle":"proposed"`}},
	} {
		text, isErr := toolText(t, sess, c.tool, c.args)
		if isErr {
			t.Fatalf("%s %v → %s", c.tool, c.args, text)
		}
		for _, w := range c.wants {
			if !strings.Contains(text, w) {
				t.Errorf("%s %v → %s; want %s in it", c.tool, c.args, text, w)
			}
		}
	}
	for _, c := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"spec_read", map[string]any{"item": "ACME-9"}, "isn't one of project acme's"},
		{"spec_read", map[string]any{"item": "../x"}, "not a work item"},
		{"spec_edit", map[string]any{"item": "ACME-7", "version": 0, "ops": []map[string]any{{"op": "fields", "title": "x"}}}, "(409): request ACME-7 is at version 2"},
		{"spec_edit", map[string]any{"item": "ACME-7", "version": 2, "ops": []map[string]any{}}, "needs ops"},
		{"spec_remove", map[string]any{"item": "ACME-7"}, "(403)"},
	} {
		text, isErr := toolText(t, sess, c.tool, c.args)
		if !isErr || !strings.Contains(text, c.want) {
			t.Errorf("%s %v → err=%v %s; want an error with %q", c.tool, c.args, isErr, text, c.want)
		}
	}
}

// On a project on the block model the tools take edits by node id next to
// ops, and forward them as they are.
func TestSpecToolsOnTrees(t *testing.T) {
	env, facts := treeRequestsJam(t)
	sess := connectRequestTools(t, env)
	del := json.RawMessage(`{"op":"delete","page":"` + facts.Page + `","node":"` + facts.Node + `"}`)
	hello := json.RawMessage(`{"op":"delete","page":"` + facts.Page + `","node":"` + facts.Hello + `"}`)
	for _, c := range []struct {
		tool  string
		args  map[string]any
		wants []string
	}{
		{"spec_edit", map[string]any{"item": "ACME-7", "version": 0, "ops": []map[string]any{
			{"op": "fields", "title": "Seven", "changelog": "Says hi"},
			{"op": "change", "page": "help/start.md", "find": "Sign in", "text": "Log in"},
		}}, []string{`"changes"`, `"version":2`}},
		{"spec_edit", map[string]any{"item": "ACME-7", "version": 2, "edits": []json.RawMessage{del}}, []string{`"version":3`}},
		// No ops key at all: the input schema doesn't require it.
		{"request_edit", map[string]any{"id": "ACME-7", "version": 3, "edits": []json.RawMessage{hello}}, []string{`"version":4`}},
	} {
		text, isErr := toolText(t, sess, c.tool, c.args)
		if isErr {
			t.Fatalf("%s %v → %s", c.tool, c.args, text)
		}
		for _, w := range c.wants {
			if !strings.Contains(text, w) {
				t.Errorf("%s %v → %s; want %s in it", c.tool, c.args, text, w)
			}
		}
	}
	for _, tool := range []string{"spec_edit", "request_edit"} {
		args := map[string]any{"item": "ACME-7", "version": 4}
		if tool == "request_edit" {
			args = map[string]any{"id": "ACME-7", "version": 4}
		}
		text, isErr := toolText(t, sess, tool, args)
		if !isErr || !strings.Contains(text, tool+" needs ops or edits") {
			t.Errorf("%s with neither → err=%v %s", tool, isErr, text)
		}
	}
}

// request_edit and spec_edit name move-page in their op list and their
// description.
func TestBookRequestToolsDescribeMovePage(t *testing.T) {
	sess := connectRequestTools(t, requestsJam(t))
	res, err := sess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, tool := range res.Tools {
		if tool.Name != "request_edit" && tool.Name != "spec_edit" {
			continue
		}
		seen++
		if !strings.Contains(tool.Description, "{op: move-page, page, path}") {
			t.Errorf("%s's description doesn't name move-page: %s", tool.Name, tool.Description)
		}
		schema, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(schema), "remove-page, move-page (block model), add-file") {
			t.Errorf("%s's op list doesn't name move-page: %s", tool.Name, schema)
		}
	}
	if seen != 2 {
		t.Fatalf("saw %d of request_edit and spec_edit", seen)
	}
}
