package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The reading tools (metafore/books/architecture/usage/jam/books.md, "The
// reading tools"): a session reads its project's books, requests, and map
// from Jam, each tool a GET under /squawks/books/. Each answers Jam's JSON
// as text.

// maxBooksBytes bounds a reading tool's answer: a page, or a project's page
// list, is well under it.
const maxBooksBytes = 8 << 20

var bookRequestRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

type bookPagesIn struct {
	Book string `json:"book,omitempty" jsonschema:"optional book, by its folder under metafore/books/ (such as help) or its name; default every book"`
}

type bookReadIn struct {
	Page     string   `json:"page" jsonschema:"the page's path under metafore/books/, as book_pages gives it, such as help/start/signing-in.md; on the block model, a page id (such as p1a) also names it"`
	Specs    []string `json:"specs,omitempty" jsonschema:"optional work items whose specs to apply, by tracker key or wrk_ id, such as [COV-1000], or [all] for every open spec (all anywhere in the list means all); default none: the page as-is"`
	Requests []string `json:"requests,omitempty" jsonschema:"optional: another name for specs, kept until the next release: request ids, such as [COV-1000], or [all]"`
	IDs      bool     `json:"ids,omitempty" jsonschema:"optional, on the block model: tag each block with its id as {#n...}; keep the tags in a whole page you send to spec_edit"`
}

type requestReadIn struct {
	ID string `json:"id" jsonschema:"the request's id, its directory's name under metafore/requests/, such as COV-1000"`
}

// bookPagePath is /squawks/books/pages/{page}, each segment escaped, or an
// error the agent reads.
func bookPagePath(page string) (string, error) {
	if page == "" {
		return "", fmt.Errorf("page is required (a path under metafore/books/, from book_pages)")
	}
	segs := strings.Split(page, "/")
	for i, s := range segs {
		if s == "" || s == "." || s == ".." {
			return "", fmt.Errorf("%q is not a page path (a path under metafore/books/, from book_pages)", page)
		}
		segs[i] = url.PathEscape(s)
	}
	return "/squawks/books/pages/" + strings.Join(segs, "/"), nil
}

// booksGet GETs path with q and answers Jam's JSON as text; a refusal (400,
// 404) carries Jam's reason.
func (c *messagingClient) booksGet(ctx context.Context, path string, q url.Values) (*mcp.CallToolResult, any, error) {
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	// One byte over the cap tells a whole answer from a cut one.
	body, status, err := c.doStatusCap(ctx, http.MethodGet, path, nil, maxBooksBytes+1)
	switch {
	case err != nil:
		return nil, nil, err
	case status == http.StatusBadRequest || status == http.StatusNotFound || status == http.StatusServiceUnavailable:
		return nil, nil, fmt.Errorf("Jam refused: %s", trimReason(body))
	case status/100 != 2:
		return nil, nil, fmt.Errorf("Jam books: unexpected status %d", status)
	case len(body) > maxBooksBytes:
		return nil, nil, fmt.Errorf("Jam's answer is over %d MiB", maxBooksBytes>>20)
	}
	return textResult(string(body)), nil, nil
}

func addBookReadTools(s *mcp.Server, client *messagingClient, cfgErr error) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "book_pages",
		Description: "List your project's books (name, folder, label) and each book's pages: path (under metafore/books/, what book_read takes), label (as a ticket's page: label names it), and title. book narrows it to one book.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in bookPagesIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		q := url.Values{}
		setIf(q, "book", in.Book)
		return client.booksGet(ctx, "/squawks/books/pages", q)
	})
	mcp.AddTool(s, &mcp.Tool{
		Name:        "book_read",
		Description: "Read one of your project's book pages as Markdown, by its path under metafore/books/. Without specs: its as-is text, every spec's mark taken out (each mf-ins with its text; each mf-del keeping its text). With specs (work items, by tracker key or wrk_ id, or [all] for every open spec; all anywhere in the list means all): its text with their specs applied (their mf-ins kept, their mf-del dropped); the specs in their after are applied first, in after order. The answer lists the specs applied, by request id, and those left out and why (conflict, after, errors, cycle); other open specs' marks stay in the text. requests is another name for specs. On the block model a page can be named by its id, ids: true tags each block with its id as {#n...} (at the end of a text block, at the start of a list item, quote or table row, and as a <!-- {#n...} --> line before a list or table; keep the tags in a whole page you send to spec_edit), and specs shows their changes as marks.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in bookReadIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		path, err := bookPagePath(in.Page)
		if err != nil {
			return nil, nil, err
		}
		requests := append(slices.Clone(in.Specs), in.Requests...)
		for _, id := range slices.Clone(requests) {
			if !bookRequestRe.MatchString(id) {
				return nil, nil, fmt.Errorf("%q is not a work item (such as COV-1000, a wrk_ id, or all)", id)
			}
			if id == "all" { // all anywhere in the list is every open request
				requests = []string{"all"}
			}
		}
		q := url.Values{}
		setIf(q, "requests", strings.Join(requests, ","))
		if in.IDs {
			q.Set("ids", "1")
		}
		return client.booksGet(ctx, path, q)
	})
	mcp.AddTool(s, &mcp.Tool{
		Name:        "request_read",
		Description: "Read one of your project's requests by its id: its request.yml, its new files' paths under metafore/books/, its lifecycle state and version, its Check state (null when Jam hasn't checked it, or when its request.yml doesn't parse), and its Check findings, as Jam worked them out on the books' last change. On the block model it answers changes and edits.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in requestReadIn) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		if !bookRequestRe.MatchString(in.ID) {
			return nil, nil, fmt.Errorf("%q is not a request id (such as COV-1000)", in.ID)
		}
		return client.booksGet(ctx, "/squawks/books/requests/"+in.ID, nil)
	})
	mcp.AddTool(s, &mcp.Tool{
		Name:        "map_read",
		Description: "Read your project's map as JSON: map, parsed (its title, its districts (id, name, position, size, teams, page-label globs), and its links); yaml, map.yml as written; and version, which map_edit takes. With no map, its refusal (404) names the version map_edit writes against.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		if cfgErr != nil {
			return nil, nil, cfgErr
		}
		return client.booksGet(ctx, "/squawks/books/map", nil)
	})
}

// booksRefusal is Jam's refusal of tool as an error: its status, its
// reason, and its findings, one a line.
func booksRefusal(tool string, status int, raw []byte) error {
	var r struct {
		Error    string `json:"error"`
		Findings []struct {
			File    string `json:"file"`
			Line    int    `json:"line"`
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"findings"`
	}
	if json.Unmarshal(raw, &r) != nil || r.Error == "" {
		r.Error = strings.TrimSpace(string(raw))
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s refused (%d): %s", tool, status, r.Error)
	for _, f := range r.Findings {
		fmt.Fprintf(&sb, "\n%s:%d: %s: %s", f.File, f.Line, f.Code, f.Message)
	}
	return errors.New(sb.String())
}
