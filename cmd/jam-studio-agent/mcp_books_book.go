package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// book_put: a writer's change to one of its project's books on the block
// model (POST /squawks/books/book). public and internalAreas are an
// operator's, so the tool has no such fields.

// bookPutIn holds the optional fields as pointers, so a left-out field is
// absent from the body (Jam keeps its value) and an empty one is sent.
type bookPutIn struct {
	Folder string            `json:"folder,omitempty" jsonschema:"required: the book's folder, such as help"`
	Name   *string           `json:"name,omitempty" jsonschema:"the book's name; a new book needs one"`
	Title  *string           `json:"title,omitempty" jsonschema:"the book's title; a new book needs one"`
	Label  *string           `json:"label,omitempty" jsonschema:"the page label prefix: empty, or a prefix ending in /"`
	Nav    *[]map[string]any `json:"nav,omitempty" jsonschema:"the book's nav: entries (id, title, page id or url, children) by page id; keep each entry's id as book_put or the books gave it, and leave a new entry's out: Jam gives it one"`
}

// bookPut posts in to Jam and answers the stored book.
func (c *messagingClient) bookPut(ctx context.Context, in bookPutIn) (map[string]any, error) {
	if in.Folder == "" {
		return nil, errors.New("folder is required")
	}
	body, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	raw, status, err := c.doStatus(ctx, http.MethodPost, "/squawks/books/book", body)
	switch {
	case err != nil:
		return nil, errors.New("book_put: request to Jam failed")
	case status != http.StatusOK:
		return nil, booksRefusal("book_put", status, raw)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, errors.New("book_put: decoding Jam's answer")
	}
	return out, nil
}

// addBookPutTool adds book_put.
func addBookPutTool(s *mcp.Server, client *messagingClient, cfgErr error) {
	mcp.AddTool(s, &mcp.Tool{
		Name: "book_put",
		Description: "Add or change a book of your project on the block model: folder, and any of name, title, label (empty or a prefix ending in /) and nav (entries by page id, each keeping its id; a new entry has none and Jam gives it one); a field you leave out keeps its value. A new book needs name and title. " +
			"Whether a book is published (public) and which folders are team-only (internalAreas) are an operator's settings: ask a person. " +
			"Refused for a project with no books in Jam or whose books aren't on the block model yet (409), a bad setting (422), and a role not in books.writers (403).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in bookPutIn) (*mcp.CallToolResult, map[string]any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		out, err := client.bookPut(ctx, in)
		return nil, out, err
	})
}
