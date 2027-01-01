package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The unit tools (the architecture book's work-units.md, "Writes"):
// item_create, item_edit, item_move, item_read and item_list, over
// /squawks/work, for the session's own project. Jam answers a unit as its
// work API does (GET /app/user/api/work/{key}); a refused write says the
// rule it breaks (422), and an edit whose seq the unit has moved past says
// so (409).

type itemCreateIn struct {
	Title    string   `json:"title" jsonschema:"the unit's title"`
	Body     string   `json:"body,omitempty" jsonschema:"optional: its body, Markdown"`
	Parent   string   `json:"parent,omitempty" jsonschema:"optional: its parent unit, by key (such as COV-766) or wrk_ id"`
	Blockers []string `json:"blockers,omitempty" jsonschema:"optional: the units that block it, by key or wrk_ id, in your project"`
	Priority int      `json:"priority,omitempty" jsonschema:"optional: 1 (urgent), 2 (high), 3 (medium), 4 (low), or 0 for none"`
	Labels   []string `json:"labels,omitempty" jsonschema:"optional: free-text labels, such as idea or class:attended"`
	Pages    []string `json:"pages,omitempty" jsonschema:"optional: the book pages it concerns, by page id (such as p76z; book_pages lists them), at most 20"`
	Owner    string   `json:"owner,omitempty" jsonschema:"optional: who it waits on when no session works it: user:<name> (a member) or session:<name> (a standing session) of your project"`
	Lane     string   `json:"lane,omitempty" jsonschema:"optional: autonomous (the Requisitioner dispatches it once it is todo and ready) or attended (a person works it); default none, which nothing picks up"`
	Status   string   `json:"status,omitempty" jsonschema:"optional: backlog (the default), todo, in-progress, in-review, needs-input, blocked, done, or canceled"`
}

type itemEditFields struct {
	Title          *string   `json:"title,omitempty" jsonschema:"the new title"`
	Body           *string   `json:"body,omitempty" jsonschema:"the new body, Markdown"`
	Parent         *string   `json:"parent,omitempty" jsonschema:"the new parent, by key or wrk_ id; empty for none"`
	Blockers       *[]string `json:"blockers,omitempty" jsonschema:"the whole list of blockers, by key or wrk_ id; it keeps the blockers in projects you can't see"`
	AddBlockers    []string  `json:"add_blockers,omitempty" jsonschema:"blockers to add"`
	RemoveBlockers []string  `json:"remove_blockers,omitempty" jsonschema:"blockers to remove"`
	Priority       *int      `json:"priority,omitempty" jsonschema:"1 (urgent) to 4 (low), or 0 for none"`
	Labels         *[]string `json:"labels,omitempty" jsonschema:"the whole list of labels"`
	AddLabels      []string  `json:"add_labels,omitempty" jsonschema:"labels to add"`
	RemoveLabels   []string  `json:"remove_labels,omitempty" jsonschema:"labels to remove"`
	Pages          *[]string `json:"pages,omitempty" jsonschema:"the whole list of book pages it concerns, by page id"`
	AddPages       []string  `json:"add_pages,omitempty" jsonschema:"page ids to add"`
	RemovePages    []string  `json:"remove_pages,omitempty" jsonschema:"page ids to remove"`
	Owner          *string   `json:"owner,omitempty" jsonschema:"user:<name> or session:<name>; empty for none"`
	Lane           *string   `json:"lane,omitempty" jsonschema:"autonomous or attended; empty for none"`
}

type itemEditIn struct {
	Key    string         `json:"key" jsonschema:"the unit, by key (such as COV-766) or wrk_ id"`
	Fields itemEditFields `json:"fields" jsonschema:"the fields to set; one you leave out stays as it is"`
	ID     string         `json:"id,omitempty" jsonschema:"optional: the edit's own id; a retry with it appends nothing more"`
	Seq    *int64         `json:"seq,omitempty" jsonschema:"optional: the unit's seq you read (item_read); Jam edits only while the unit is still at it, else refuses (409): read it again"`
}

type itemMoveIn struct {
	Key    string `json:"key" jsonschema:"the unit, by key (such as COV-766) or wrk_ id"`
	Status string `json:"status" jsonschema:"backlog, todo, in-progress, in-review, needs-input, blocked, done, or canceled"`
	Note   string `json:"note,omitempty" jsonschema:"optional: why, posted to the unit's work log with the move"`
	ID     string `json:"id,omitempty" jsonschema:"optional: the move's own id; a retry with it appends and posts nothing more"`
}

type itemKeyIn struct {
	Key string `json:"key" jsonschema:"the unit, by key (such as COV-766) or wrk_ id"`
}

type itemListIn struct {
	Status string `json:"status,omitempty" jsonschema:"optional: only units in this status (several, comma-separated)"`
	Lane   string `json:"lane,omitempty" jsonschema:"optional: autonomous, attended, or none"`
	Parent string `json:"parent,omitempty" jsonschema:"optional: only the children of this unit, by key or wrk_ id"`
	Owner  string `json:"owner,omitempty" jsonschema:"optional: user:<name> or session:<name>"`
	Label  string `json:"label,omitempty" jsonschema:"optional: only units with this label"`
	Page   string `json:"page,omitempty" jsonschema:"optional: only units whose pages name this page id"`
	Text   string `json:"text,omitempty" jsonschema:"optional: text in the unit's key or title"`
}

// itemPath is /squawks/work/{key}{suffix}, or an error the agent reads.
func itemPath(key, suffix string) (string, error) {
	key = strings.TrimSpace(key)
	if key == "" || strings.ContainsAny(key, " \t\r\n?") {
		return "", fmt.Errorf("%q is not a unit's key (such as COV-766) or wrk_ id", key)
	}
	return "/squawks/work/" + url.PathEscape(key) + suffix, nil
}

// workCall sends tool's request to Jam and answers its JSON as text, or
// Jam's refusal as an error.
func (c *messagingClient) workCall(ctx context.Context, tool, method, path string, body any) (*mcp.CallToolResult, any, error) {
	var payload []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, nil, err
		}
		payload = b
	}
	resp, status, err := c.doStatus(ctx, method, path, payload)
	switch {
	case err != nil:
		return nil, nil, errors.New(tool + ": request to Jam failed")
	case status != http.StatusOK:
		return nil, nil, booksRefusal(tool, status, resp)
	}
	return textResult(string(resp)), nil, nil
}

func addWorkTools(s *mcp.Server, client *messagingClient, cfgErr error) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "item_create",
		Description: "Create a unit of work in your project, keyed with the project's next key (such as COV-767). Answers the unit, as item_read does. Refused (422) with the rule it breaks: no title, a parent or blocker that isn't a live unit, a priority, lane, status, or owner the unit can't have, more than 20 pages, a page that isn't a page id (p…), or a project with no work.key-prefix.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in itemCreateIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		return client.workCall(ctx, "item_create", http.MethodPost, "/squawks/work", in)
	})
	mcp.AddTool(s, &mcp.Tool{
		Name:        "item_edit",
		Description: "Edit a unit of your project: one edit with the fields given that differ from the unit's (title, body, parent, blockers, priority, labels, pages, owner, lane; not its status: item_move). blockers, labels, and pages are whole lists (a whole blockers list keeps the blockers in projects you can't see); add_ and remove_ lists change them in place. With id, a retry appends nothing more. With seq, the unit's seq you read, Jam edits only while the unit is still at it, else refuses (409); without seq, Jam reads the unit again when another write lands first, and still refuses (409) after 5 tries. Refused (422) with the rule it breaks. Answers the unit.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in itemEditIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		path, err := itemPath(in.Key, "")
		if err != nil {
			return nil, nil, err
		}
		return client.workCall(ctx, "item_edit", http.MethodPost, path, struct {
			Fields itemEditFields `json:"fields"`
			ID     string         `json:"id,omitempty"`
			Seq    *int64         `json:"seq,omitempty"`
		}{in.Fields, in.ID, in.Seq})
	})
	mcp.AddTool(s, &mcp.Tool{
		Name:        "item_move",
		Description: "Move a unit of your project to a status, when it isn't in it already; the note is posted to the unit's work log with the move. With id, a retry appends and posts nothing more. A ticket session moves its own unit with report, not item_move. Answers the unit.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in itemMoveIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		path, err := itemPath(in.Key, "/status")
		if err != nil {
			return nil, nil, err
		}
		return client.workCall(ctx, "item_move", http.MethodPost, path, struct {
			Status string `json:"status"`
			Note   string `json:"note,omitempty"`
			ID     string `json:"id,omitempty"`
		}{in.Status, in.Note, in.ID})
	})
	mcp.AddTool(s, &mcp.Tool{
		Name:        "item_read",
		Description: "Read a unit of your project by its key or wrk_ id, as the Jam app's work API answers it: its key, title, status, last reported state, pages (each with its id, title, and route in the Books view), work log, workers, pull requests, spec, and seq (what item_edit's seq takes).",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in itemKeyIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		path, err := itemPath(in.Key, "")
		if err != nil {
			return nil, nil, err
		}
		return client.workCall(ctx, "item_read", http.MethodGet, path, nil)
	})
	mcp.AddTool(s, &mcp.Tool{
		Name:        "item_list",
		Description: "List your project's units that match, newest first, at most 200: each one's key, title, status, priority, lane, owner, parent, labels, and pages. page matches a unit whose pages name that page id; text matches a key or the title.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in itemListIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		q := url.Values{}
		setIf(q, "status", in.Status)
		setIf(q, "lane", in.Lane)
		setIf(q, "parent", in.Parent)
		setIf(q, "owner", in.Owner)
		setIf(q, "label", in.Label)
		setIf(q, "page", in.Page)
		setIf(q, "text", in.Text)
		path := "/squawks/work"
		if len(q) > 0 {
			path += "?" + q.Encode()
		}
		return client.workCall(ctx, "item_list", http.MethodGet, path, nil)
	})
}
