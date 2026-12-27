package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aethons-tools/cove/internal/books/tree"
)

// The spec tools (the architecture book's specs.md, "The spec
// tools"): a session of a books.writers role writes a work item's spec in
// Jam, each tool a route under /squawks/books/specs/{item}. The editing tools
// (books-lifecycle.md, "Editing a request"), each a POST under
// /squawks/books/requests, are other names for them until the next release.
// Each answers the spec as request_read does.

type requestCreateIn struct {
	Unit      string `json:"unit" jsonschema:"the parent unit: its tracker key, such as COV-1000, or its wrk_ id; its key becomes the request's id"`
	Title     string `json:"title" jsonschema:"the request's title"`
	Changelog string `json:"changelog" jsonschema:"one line for the books' changes page"`
}

type requestEditIn struct {
	ID      string          `json:"id" jsonschema:"the request's id, such as COV-1000"`
	Version int             `json:"version" jsonschema:"the request's version you read, from request_read; Jam refuses the edit when the request has moved on"`
	Ops     []requestEditOp `json:"ops,omitempty" jsonschema:"the ops, applied in order: all of them, or none; each call needs ops or edits"`
	Edits   []treeEdit      `json:"edits,omitempty" jsonschema:"block model: edits by node id, as editOps describes them, forwarded as they are; applied after ops"`
}

// requestEditOp is one op, as books-lifecycle.md's ops table has it; Jam
// writes the request's marks.
type requestEditOp struct {
	Op        string    `json:"op" jsonschema:"page, change, insert, delete, drop, front, add-page, remove-page, move-page (block model), add-file, or fields"`
	Page      string    `json:"page,omitempty" jsonschema:"page, change, insert, delete, drop, front, move-page: the page's path, folder first"`
	Node      string    `json:"node,omitempty" jsonschema:"block model, drop: the node whose edits to take out"`
	Book      string    `json:"book,omitempty" jsonschema:"block model, drop: the book whose nav edit to take out"`
	Field     string    `json:"field,omitempty" jsonschema:"front: the front-matter field to set or delete"`
	Path      string    `json:"path,omitempty" jsonschema:"add-page, remove-page, add-file: the path, folder first; move-page: the page's new path"`
	Find      string    `json:"find,omitempty" jsonschema:"change, insert, delete, drop: text that occurs once in the page's text (with in: once in the text that request adds)"`
	Before    bool      `json:"before,omitempty" jsonschema:"insert: put text before find, not after it"`
	In        string    `json:"in,omitempty" jsonschema:"change, insert, delete: a request in this one's after: find the text in the text it adds, and write the marks there; page is then optional"`
	Text      *string   `json:"text,omitempty" jsonschema:"page: the whole page with the request applied; change, insert, add-page: the new text (an insert ending in a line break is blocks); front: the field's value as YAML, or null or left out to delete the field"`
	Data      string    `json:"data,omitempty" jsonschema:"add-file: the file's bytes in base64, up to 10 MiB; or localPath"`
	LocalPath string    `json:"localPath,omitempty" jsonschema:"add-file: the path of a file in your studio, up to 10 MiB, which the tool reads and sends as data; or data"`
	Title     *string   `json:"title,omitempty" jsonschema:"fields: the new title"`
	Changelog *string   `json:"changelog,omitempty" jsonschema:"fields: the new changelog"`
	After     *[]string `json:"after,omitempty" jsonschema:"fields: the requests this one is written after"`
}

// treeEdit is one block-model edit, forwarded as the agent wrote it (Jam's
// tree.Edit validates it, so the tool doesn't pin its schema twice). It is a
// map, not a json.RawMessage, because the SDK infers a []byte schema for the
// latter and refuses an object.
type treeEdit map[string]any

type specIn struct {
	Item string `json:"item" jsonschema:"the work item: its tracker key, such as COV-1000, or its wrk_ id"`
}

type specEditIn struct {
	Item    string          `json:"item" jsonschema:"the work item: its tracker key, such as COV-1000, or its wrk_ id"`
	Version int             `json:"version" jsonschema:"the spec's version you read, from spec_read; 0 for an item with no spec yet. Jam refuses the edit when the spec has moved on"`
	Ops     []requestEditOp `json:"ops,omitempty" jsonschema:"the ops, applied in order: all of them, or none; each call needs ops or edits"`
	Edits   []treeEdit      `json:"edits,omitempty" jsonschema:"block model: edits by node id, as editOps describes them, forwarded as they are; applied after ops"`
}

type requestIDIn struct {
	ID string `json:"id" jsonschema:"the request's id, such as COV-1000"`
}

// maxRequestEditBytes is an edit's cap on the wire (jam.MaxBookEditBytes).
const maxRequestEditBytes = 32 << 20

// booksPost POSTs body (nil: {}) to path and answers Jam's JSON as text; a
// refusal carries Jam's reason (and, for a stale edit, the version now).
func (c *messagingClient) booksPost(ctx context.Context, tool, path string, body any) (*mcp.CallToolResult, any, error) {
	if body == nil {
		body = struct{}{}
	}
	b, err := json.Marshal(body)
	if err != nil {
		return nil, nil, err
	}
	if len(b) > maxRequestEditBytes {
		return nil, nil, fmt.Errorf("%s: the edit is over %d MiB", tool, maxRequestEditBytes>>20)
	}
	resp, status, err := c.doStatusCap(ctx, http.MethodPost, path, b, maxBooksBytes+1)
	switch {
	case err != nil:
		return nil, nil, errors.New(tool + ": request to Jam failed")
	case status != http.StatusOK:
		return nil, nil, booksRefusal(tool, status, resp)
	case len(resp) > maxBooksBytes:
		return nil, nil, fmt.Errorf("Jam's answer is over %d MiB", maxBooksBytes>>20)
	}
	return textResult(string(resp)), nil, nil
}

// editBody is an edit's body on the wire: each add-file op's localPath read
// into its data, so Jam sees the op as if the agent had written data.
func editBody(tool string, version int, ops []requestEditOp, edits []treeEdit) (any, error) {
	ops, err := readLocalFiles(tool, ops)
	if err != nil {
		return nil, err
	}
	return struct {
		Version int             `json:"version"`
		Ops     []requestEditOp `json:"ops,omitempty"`
		Edits   []treeEdit      `json:"edits,omitempty"`
	}{version, ops, edits}, nil
}

// readLocalFiles is ops with each add-file op's localPath read into its data
// (base64), or an error the agent reads: an add-file op takes exactly one of
// data and localPath, and the file must be a regular one up to Jam's file
// cap (tree.MaxFileSize).
func readLocalFiles(tool string, ops []requestEditOp) ([]requestEditOp, error) {
	var out []requestEditOp
	for i, op := range ops {
		if op.LocalPath == "" {
			if op.Op == "add-file" && op.Data == "" {
				return nil, fmt.Errorf("%s: op %d (add-file) needs data or localPath", tool, i+1)
			}
			continue
		}
		if op.Op != "add-file" {
			return nil, fmt.Errorf("%s: op %d (%s): only add-file takes localPath", tool, i+1, op.Op)
		}
		if op.Data != "" {
			return nil, fmt.Errorf("%s: op %d (add-file) takes data or localPath, not both", tool, i+1)
		}
		data, err := readLocalFile(op.LocalPath)
		if err != nil {
			return nil, fmt.Errorf("%s: op %d (add-file): %w", tool, i+1, err)
		}
		if out == nil {
			out = slices.Clone(ops)
		}
		out[i].Data = base64.StdEncoding.EncodeToString(data)
		out[i].LocalPath = ""
	}
	if out == nil {
		return ops, nil
	}
	return out, nil
}

// readLocalFile reads the regular file at path, refusing one over
// tree.MaxFileSize before reading it.
func readLocalFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("localPath %s: %w", path, err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("localPath %s: not a regular file", path)
	}
	if st.Size() > tree.MaxFileSize {
		return nil, fmt.Errorf("localPath %s: the file is over %d MiB", path, tree.MaxFileSize>>20)
	}
	data, err := io.ReadAll(io.LimitReader(f, tree.MaxFileSize+1))
	if err != nil {
		return nil, fmt.Errorf("localPath %s: %w", path, err)
	}
	if len(data) > tree.MaxFileSize {
		return nil, fmt.Errorf("localPath %s: the file is over %d MiB", path, tree.MaxFileSize>>20)
	}
	return data, nil
}

// requestPath is /squawks/books/requests/{id}/{verb}, or an error the agent
// reads.
func requestPath(id, verb string) (string, error) {
	if !bookRequestRe.MatchString(id) {
		return "", fmt.Errorf("%q is not a request id (such as COV-1000)", id)
	}
	return "/squawks/books/requests/" + id + "/" + verb, nil
}

// specPath is /squawks/books/specs/{item}[/{verb}], or an error the agent
// reads.
func specPath(item, verb string) (string, error) {
	if !bookRequestRe.MatchString(item) {
		return "", fmt.Errorf("%q is not a work item (its tracker key, such as COV-1000, or its wrk_ id)", item)
	}
	path := "/squawks/books/specs/" + item
	if verb != "" {
		path += "/" + verb
	}
	return path, nil
}

// editOps is request_edit's and spec_edit's description of the ops.
const editOps = "Ops: {op: page, page, text} the whole page with the spec applied; {op: change, page, find, text}; {op: insert, page, find, before?, text}; {op: delete, page, find}; " +
	"change, insert, and delete take in: <request> for a request in after, to edit the text it adds; " +
	"{op: drop, page, find} drops the spec's mark that find is in (an mf-del's text stays, an mf-ins goes with its text); " +
	"{op: front, page, field, text} sets a front-matter field to text, a YAML value, or deletes it when text is null or left out (change, insert, and delete refuse front matter); " +
	"{op: add-page, path, text}; {op: remove-page, path}; {op: add-file, path, data (base64)} or {op: add-file, path, localPath}, a file in your studio the tool reads and sends as data; {op: fields, title?, changelog?, after?}. " +
	"On the block model, edits go by node id: insert {page, parent, after, content}, delete {page, node}, move {page, node, parent, after}, text {page, node, now}, attrs {page, node, attrs}, " +
	"and nav {book, nav}, which sets a book's whole nav when the request lands (base may be left out: Jam fills it). " +
	"{op: page} takes Markdown with ids: true tags, where an untagged block is new and a missing tag is a delete. " +
	"{op: drop, node} takes a node's edits out and {op: drop, book} the book's nav edit; in isn't used. " +
	"On the block model, {op: move-page, page, path} moves a page to path, folder first, keeping its id. " +
	"A page the request adds joins the end of its book's nav at landing without a nav edit."

func addBookRequestTools(s *mcp.Server, client *messagingClient, cfgErr error) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "spec_read",
		Description: "Read a work item's spec, by the item's tracker key or wrk_ id: its request.yml, its new files' paths, folder first, its state (draft, proposed, approved, building, applied, removed) and version, its Check state, and its Check findings. On the block model it answers changes and edits. Refused (404) when the item has no spec.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in specIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		path, err := specPath(in.Item, "")
		if err != nil {
			return nil, nil, err
		}
		return client.booksGet(ctx, path, nil)
	})
	mcp.AddTool(s, &mcp.Tool{
		Name: "spec_edit",
		Description: "Edit a work item's spec with ops, applied in order: all of them, or none. Jam writes the spec's marks (mf-del for the text it removes, mf-ins for the text it adds). " +
			"The first edit on an item with no spec makes a draft one: write it against version 0; its title and changelog are a fields op's, or else the item's title. " +
			"version is the spec's version you read (spec_read); when it has moved on Jam refuses (409, with the version now): read it again and redo the edit. " +
			"A refused op is named, with why (422). An edit returns an approved spec to proposed, which holds again the item's work not yet started; a building spec takes no edit. " +
			"Your role must be in the project's books.writers. " + editOps,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in specEditIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		path, err := specPath(in.Item, "edit")
		if err != nil {
			return nil, nil, err
		}
		if len(in.Ops) == 0 && len(in.Edits) == 0 {
			return nil, nil, errors.New("spec_edit needs ops or edits")
		}
		body, err := editBody("spec_edit", in.Version, in.Ops, in.Edits)
		if err != nil {
			return nil, nil, err
		}
		return client.booksPost(ctx, "spec_edit", path, body)
	})
	mcp.AddTool(s, &mcp.Tool{
		Name:        "spec_propose",
		Description: "Propose a work item's draft spec: it moves to proposed, ready for review and approval, and Jam asks the project's reviewer to review it in the item's work log. The item and the items under it wait until it is approved.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in specIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		path, err := specPath(in.Item, "propose")
		if err != nil {
			return nil, nil, err
		}
		return client.booksPost(ctx, "spec_propose", path, nil)
	})
	mcp.AddTool(s, &mcp.Tool{
		Name:        "spec_remove",
		Description: "Remove a work item's draft spec you made: Jam takes its marks out (each mf-ins with its text) and keeps the books as they are. Refused when another open spec is written after it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in specIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		path, err := specPath(in.Item, "remove")
		if err != nil {
			return nil, nil, err
		}
		return client.booksPost(ctx, "spec_remove", path, nil)
	})

	mcp.AddTool(s, &mcp.Tool{
		Name:        "request_create",
		Description: "Make a work item's spec, in draft, on the item (its tracker key or wrk_ id), with the item's key as its id; spec_edit makes one with its first edit. Refused when the item has a spec, or isn't your project's. Your role must be in the project's books.writers. Answers the spec as request_read does.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in requestCreateIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		return client.booksPost(ctx, "request_create", "/squawks/books/requests", in)
	})
	mcp.AddTool(s, &mcp.Tool{
		Name: "request_edit",
		Description: "Another name for spec_edit, kept until the next release, by the request's id: edit a request with ops, applied in order: all of them, or none. " +
			"version is the request's version you read (request_read); when it has moved on Jam refuses (409, with the version now). " +
			"A refused op is named, with why (422). An edit returns an approved request to proposed; a building request takes no edit. " + editOps,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in requestEditIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		path, err := requestPath(in.ID, "edit")
		if err != nil {
			return nil, nil, err
		}
		if len(in.Ops) == 0 && len(in.Edits) == 0 {
			return nil, nil, errors.New("request_edit needs ops or edits")
		}
		body, err := editBody("request_edit", in.Version, in.Ops, in.Edits)
		if err != nil {
			return nil, nil, err
		}
		return client.booksPost(ctx, "request_edit", path, body)
	})
	mcp.AddTool(s, &mcp.Tool{
		Name:        "request_propose",
		Description: "Another name for spec_propose, kept until the next release, by the request's id. Propose a draft request: it moves to proposed, ready for review and approval, and Jam asks the project's reviewer to review it in the request's conversation (its parent unit's work log).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in requestIDIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		path, err := requestPath(in.ID, "propose")
		if err != nil {
			return nil, nil, err
		}
		return client.booksPost(ctx, "request_propose", path, nil)
	})
	mcp.AddTool(s, &mcp.Tool{
		Name:        "request_remove",
		Description: "Another name for spec_remove, kept until the next release, by the request's id. Remove a draft request you created: Jam takes its marks out (each mf-ins with its text) and keeps the books as they are. Refused when another open request is written after it.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in requestIDIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		path, err := requestPath(in.ID, "remove")
		if err != nil {
			return nil, nil, err
		}
		return client.booksPost(ctx, "request_remove", path, nil)
	})
}
