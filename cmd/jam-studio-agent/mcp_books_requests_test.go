package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// requestsJam is a fake Jam serving the editing tools' routes, through
// jam.BookRequests, for a session of role editor, which project acme's
// books.writers lists, and the reading routes: book help (on the block
// model), with start.md, and unit ACME-7, a parent with no request yet.
func requestsJam(t *testing.T) func(string) string {
	t.Helper()
	env, _ := editJam(t)
	return env
}

// treeFacts are the ids of treeRequestsJam's page help/start.md and of its
// block "Sign in first.", and of "Hello.".
type treeFacts struct{ Page, Node, Hello string }

// treeRequestsJam is requestsJam with the ids of the page and its blocks:
// help/start.md reads "Sign in first." in its last block.
func treeRequestsJam(t *testing.T) (func(string) string, treeFacts) {
	t.Helper()
	return editJam(t)
}

func editJam(t *testing.T) (func(string) string, treeFacts) {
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
	{
		pg, probs := tree.FromMarkdown("help", "# Start\n\nHello.\n\nSign in first.\n", &tree.Counter{}, nil)
		if pg == nil || len(probs) > 0 {
			t.Fatalf("FromMarkdown: %v", probs)
		}
		start := *pg
		bk := []books.TreeBook{{Folder: "help", Name: "help", Title: "Help", Nav: []books.NavEntry{{Page: start.ID, Title: "Start"}}}}
		if err := bs.SwitchToTree(ctx, string(p.ID), bk, []tree.Page{start}, nil, nil, nil); err != nil {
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
	if _, err := units.CreateRef(ctx, p.ID, &jam.UnitRef{Connection: "con_lin", Key: "ACME-7"}, false); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	writes := &jam.BookRequestWrites{Requests: &jam.BookRequests{Store: st, Books: bs, Trees: bs, Units: units, Log: log}}
	reader := &jam.BookReader{Store: bs, Trees: bs, Units: units, Log: log}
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
			{"op": "change", "page": "p1", "find": "Hello.", "text": "Hi."},
			{"op": "add-page", "book": "help", "text": "# New\n"},
		}}, []string{`"version":2`, `{"id":"p1","title":"Start"}`, `"title":"New"}`}},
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
		{"request_edit", map[string]any{"id": "ACME-7", "version": 1, "ops": []map[string]any{{"op": "change", "page": "p1", "find": "Nowhere", "text": "x"}}}, "(422): op 1 (change)"},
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
			{"op": "change", "page": "p1", "find": "Hello.", "text": "Hi."},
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
			{"op": "change", "page": "p1", "find": "Sign in", "text": "Log in"},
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

// request_edit and spec_edit name pages by id: add-page takes a book, and
// move-page is gone, a move being a nav edit.
func TestBookRequestToolsDescribePagesByID(t *testing.T) {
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
		for _, want := range []string{"A page is named by its id", "{op: add-page, book, text}", "{op: remove-page, page}", "add-page {book, content}", "a page moves by a nav edit"} {
			if !strings.Contains(tool.Description, want) {
				t.Errorf("%s's description lacks %q: %s", tool.Name, want, tool.Description)
			}
		}
		schema, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(schema), "add-page, remove-page, add-file, or fields") || !strings.Contains(string(schema), "the page's id, as book_pages lists it") {
			t.Errorf("%s's op schema doesn't name pages by id: %s", tool.Name, schema)
		}
		for _, text := range []string{tool.Description, string(schema)} {
			if regexp.MustCompile(`\bmove-page`).MatchString(text) || strings.Contains(text, "the page's path") {
				t.Errorf("%s still describes move-page or page paths: %s", tool.Name, text)
			}
		}
	}
	if seen != 2 {
		t.Fatalf("saw %d of request_edit and spec_edit", seen)
	}
}

// An add-file op with localPath sends the same request as the same op with
// data, and a bad localPath is refused before anything is sent.
func TestSpecEditAddFileLocalPath(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, r.URL.Path+" "+string(b))
		w.Write([]byte(`{"id":"ACME-7"}`))
	}))
	t.Cleanup(srv.Close)
	vars := map[string]string{"JAM_RUNTIME_ADDR": srv.URL, "JAM_IDENTITY_TOKEN": "tok-A", "HOME": t.TempDir()}
	sess := connectRequestTools(t, func(k string) string { return vars[k] })

	png := []byte("\x89PNG\r\n\x1a\n\x00\xffimage bytes")
	dir := t.TempDir()
	local := filepath.Join(dir, "books-edit.png")
	if err := os.WriteFile(local, png, 0o600); err != nil {
		t.Fatal(err)
	}
	fields := map[string]any{"op": "fields", "title": "Seven"}
	for _, c := range []struct {
		tool string
		id   map[string]any
	}{
		{"spec_edit", map[string]any{"item": "ACME-7"}},
		{"request_edit", map[string]any{"id": "ACME-7"}},
	} {
		bodies = nil
		for _, file := range []map[string]any{
			{"op": "add-file", "path": "help/images/books-edit.png", "data": base64.StdEncoding.EncodeToString(png)},
			{"op": "add-file", "path": "help/images/books-edit.png", "localPath": local},
		} {
			args := map[string]any{"version": 1, "ops": []map[string]any{fields, file}}
			maps.Copy(args, c.id)
			if text, isErr := toolText(t, sess, c.tool, args); isErr {
				t.Fatalf("%s %v → %s", c.tool, args, text)
			}
		}
		if len(bodies) != 2 || bodies[0] != bodies[1] {
			t.Fatalf("%s: localPath sent %q; data sent %q", c.tool, bodies[1:], bodies[:1])
		}
		if strings.Contains(bodies[1], "localPath") {
			t.Errorf("%s sent localPath on the wire: %s", c.tool, bodies[1])
		}
	}

	big := filepath.Join(dir, "big.png")
	if err := os.WriteFile(big, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, tree.MaxFileSize+1); err != nil {
		t.Fatal(err)
	}
	bodies = nil
	for _, c := range []struct {
		op   map[string]any
		want string
	}{
		{map[string]any{"op": "add-file", "path": "help/a.png", "localPath": filepath.Join(dir, "missing.png")}, "op 1 (add-file): localPath " + filepath.Join(dir, "missing.png")},
		{map[string]any{"op": "add-file", "path": "help/a.png", "localPath": dir}, "not a regular file"},
		{map[string]any{"op": "add-file", "path": "help/a.png", "localPath": big}, "the file is over 10 MiB"},
		{map[string]any{"op": "add-file", "path": "help/a.png", "localPath": local, "data": "AAAA"}, "data or localPath, not both"},
		{map[string]any{"op": "add-file", "path": "help/a.png", "localPath": "books-edit.png"}, "localPath books-edit.png: not an absolute path"},
		{map[string]any{"op": "add-page", "path": "help/a.md", "text": "# A\n", "localPath": local}, "only add-file takes localPath"},
	} {
		args := map[string]any{"item": "ACME-7", "version": 1, "ops": []map[string]any{c.op}}
		text, isErr := toolText(t, sess, "spec_edit", args)
		if !isErr || !strings.Contains(text, c.want) {
			t.Errorf("spec_edit %v → err=%v %s; want an error with %q", c.op, isErr, text, c.want)
		}
	}

	// A FIFO is refused, not waited on: opening one with no writer would
	// hang the tool, so it is opened non-blocking and refused once open. The
	// call has a deadline, so a dropped O_NONBLOCK fails here, not at the
	// test binary's timeout. (The gap between a stat and an open that
	// O_NONBLOCK also closes takes a race to show, so no test has it.)
	fifo := filepath.Join(dir, "fifo.png")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	op := map[string]any{"op": "add-file", "path": "help/a.png", "localPath": fifo}
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: "spec_edit", Arguments: map[string]any{"item": "ACME-7", "version": 1, "ops": []map[string]any{op}}})
	if err != nil {
		// Open the FIFO's other end, so the hung handler returns and the
		// session's cleanup doesn't wait on it.
		if w, werr := os.OpenFile(fifo, os.O_RDWR, 0); werr == nil {
			defer w.Close()
		}
		t.Fatalf("spec_edit with a FIFO: %v (did opening it hang?)", err)
	}
	if len(res.Content) == 0 {
		t.Fatalf("spec_edit with a FIFO → %+v; want a result with content", res)
	}
	if tc, ok := res.Content[0].(*mcp.TextContent); !res.IsError || !ok || !strings.Contains(tc.Text, "not a regular file") {
		t.Errorf("spec_edit with a FIFO → %+v; want not a regular file", res.Content)
	}
	if len(bodies) != 0 {
		t.Errorf("a refused localPath sent %q", bodies)
	}

	// An empty file goes to Jam the same way through data and localPath, and
	// Jam decides whether it will do.
	empty := filepath.Join(dir, "empty.png")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, file := range []map[string]any{
		{"op": "add-file", "path": "help/a.png"},
		{"op": "add-file", "path": "help/a.png", "data": ""},
		{"op": "add-file", "path": "help/a.png", "localPath": empty},
	} {
		args := map[string]any{"item": "ACME-7", "version": 1, "ops": []map[string]any{file}}
		if text, isErr := toolText(t, sess, "spec_edit", args); isErr {
			t.Fatalf("spec_edit %v → %s", file, text)
		}
	}
	if len(bodies) != 3 || bodies[0] != bodies[1] || bodies[0] != bodies[2] {
		t.Errorf("an empty file sent %q; want the same body each way", bodies)
	}
}
