package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The editing tools (metafore/books/architecture/usage/jam/books-lifecycle.md,
// "Editing a request"): a session of a books.writers role writes its
// project's requests in Jam, each tool a POST under /squawks/books/requests.
// Each answers the request as request_read does.

type requestCreateIn struct {
	Unit      string `json:"unit" jsonschema:"the parent unit: its tracker key, such as COV-1000, or its wrk_ id; its key becomes the request's id"`
	Title     string `json:"title" jsonschema:"the request's title"`
	Changelog string `json:"changelog" jsonschema:"one line for the books' changes page"`
}

type requestEditIn struct {
	ID      string          `json:"id" jsonschema:"the request's id, such as COV-1000"`
	Version int             `json:"version" jsonschema:"the request's version you read, from request_read; Jam refuses the edit when the request has moved on"`
	Ops     []requestEditOp `json:"ops" jsonschema:"the ops, applied in order: all of them, or none"`
}

// requestEditOp is one op, as books-lifecycle.md's ops table has it; Jam
// places the anchors and works out their hashes.
type requestEditOp struct {
	Op        string        `json:"op" jsonschema:"page, change, insert, delete, front, slot, drop, reanchor, add-page, remove-page, add-file, or fields"`
	Page      string        `json:"page,omitempty" jsonschema:"page, change, insert, delete, front: the page's path under metafore/books/"`
	Field     string        `json:"field,omitempty" jsonschema:"front: the front-matter field to set or delete"`
	Path      string        `json:"path,omitempty" jsonschema:"add-page, remove-page, add-file: the path under metafore/books/"`
	Find      string        `json:"find,omitempty" jsonschema:"change, insert, delete: text that occurs once in the page's text (or in's slot text)"`
	Before    bool          `json:"before,omitempty" jsonschema:"insert: put text before find, not after it"`
	In        *requestInRef `json:"in,omitempty" jsonschema:"change, insert, delete: edit the slot text of a request in this one's after, not the page"`
	Text      *string       `json:"text,omitempty" jsonschema:"page: the whole page with the request applied; change, insert, slot, add-page: the new text (an insert ending in a line break is blocks); front: the field's value as YAML, or null or left out to delete the field"`
	Slot      string        `json:"slot,omitempty" jsonschema:"slot, drop, reanchor: the slot's id"`
	Data      string        `json:"data,omitempty" jsonschema:"add-file: the file's bytes in base64, up to 10 MiB"`
	Title     *string       `json:"title,omitempty" jsonschema:"fields: the new title"`
	Changelog *string       `json:"changelog,omitempty" jsonschema:"fields: the new changelog"`
	After     *[]string     `json:"after,omitempty" jsonschema:"fields: the requests this one is written after"`
}

type requestInRef struct {
	Request string `json:"request" jsonschema:"the request in after"`
	Slot    string `json:"slot" jsonschema:"its slot's id"`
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

// requestPath is /squawks/books/requests/{id}/{verb}, or an error the agent
// reads.
func requestPath(id, verb string) (string, error) {
	if !bookRequestRe.MatchString(id) {
		return "", fmt.Errorf("%q is not a request id (such as COV-1000)", id)
	}
	return "/squawks/books/requests/" + id + "/" + verb, nil
}

func addBookRequestTools(s *mcp.Server, client *messagingClient, cfgErr error) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "request_create",
		Description: "Create a request in your project's books, in draft, on a parent unit (its tracker key or wrk_ id), with the unit's key as its id. Refused when the unit has a request, or isn't your project's. Your role must be in the project's books.writers. Answers the request as request_read does.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in requestCreateIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		return client.booksPost(ctx, "request_create", "/squawks/books/requests", in)
	})
	mcp.AddTool(s, &mcp.Tool{
		Name: "request_edit",
		Description: "Edit a request with ops, applied in order: all of them, or none. Jam places the anchors and works out their hashes. " +
			"version is the request's version you read (request_read); when it has moved on Jam refuses (409, with the version now): read it again and redo the edit. " +
			"A refused op is named, with why (422). An edit returns an approved request to proposed, except reanchor alone; a building request takes only reanchor. " +
			"Ops: {op: page, page, text} the whole page with the request applied; {op: change, page, find, text}; {op: insert, page, find, before?, text}; {op: delete, page, find}; " +
			"{op: front, page, field, text} sets a front-matter field to text, a YAML value, or deletes it when text is null or left out (change, insert, and delete refuse front matter); " +
			"change, insert, and delete take in: {request, slot} for a request in after in place of page; {op: slot, slot, text}; {op: drop, slot}; {op: reanchor, slot}; " +
			"{op: add-page, path, text}; {op: remove-page, path}; {op: add-file, path, data (base64)}; {op: fields, title?, changelog?, after?}.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in requestEditIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		path, err := requestPath(in.ID, "edit")
		if err != nil {
			return nil, nil, err
		}
		if len(in.Ops) == 0 {
			return nil, nil, errors.New("request_edit needs ops")
		}
		return client.booksPost(ctx, "request_edit", path, struct {
			Version int             `json:"version"`
			Ops     []requestEditOp `json:"ops"`
		}{in.Version, in.Ops})
	})
	mcp.AddTool(s, &mcp.Tool{
		Name:        "request_propose",
		Description: "Propose a draft request: it moves to proposed, ready for review and approval, and Jam asks the project's reviewer to review it in the request's conversation (its parent unit's work log).",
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
		Description: "Remove a draft request you created: Jam strips its anchors and keeps the books as they are. Refused when another open request is written after it.",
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
