package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aethons-tools/cove/internal/jam"
)

// map_edit (the architecture book's books-map.md, "Reading
// and changing it"): replaces the project's map with a whole new map.yml,
// written against the version map_read gave (POST /squawks/books/map).

type mapEditIn struct {
	YAML    string `json:"yaml" jsonschema:"the whole map as map.yml: it replaces the project's map"`
	Version int    `json:"version" jsonschema:"the map's version as map_read gave it; with no map, the version map_read's refusal names (0 for a project that has never had one)"`
}

type mapEditOut struct {
	Version int `json:"version"`
}

// mapEdit posts in to Jam.
func (c *messagingClient) mapEdit(ctx context.Context, in mapEditIn) (mapEditOut, error) {
	if in.YAML == "" {
		return mapEditOut{}, errors.New("yaml is required: the whole map")
	}
	body, err := json.Marshal(jam.BookMapEdit{YAML: in.YAML, Version: in.Version})
	if err != nil {
		return mapEditOut{}, err
	}
	raw, status, err := c.doStatus(ctx, http.MethodPost, "/squawks/books/map", body)
	switch {
	case err != nil:
		return mapEditOut{}, errors.New("map_edit: request to Jam failed")
	case status != http.StatusOK:
		return mapEditOut{}, booksRefusal("map_edit", status, raw)
	}
	var m jam.BookMapRead
	if err := json.Unmarshal(raw, &m); err != nil {
		return mapEditOut{}, errors.New("map_edit: decoding Jam's answer")
	}
	return mapEditOut{Version: m.Version}, nil
}

// addMapEditTool adds map_edit.
func addMapEditTool(s *mcp.Server, client *messagingClient, cfgErr error) {
	mcp.AddTool(s, &mcp.Tool{
		Name: "map_edit",
		Description: "Replace your project's map with yaml, the whole map.yml, written against version, the map's version as map_read gave it. Answers the map's new version. " +
			"A district's pages are ids: a page's (p…) or a nav entry's (n…), which covers its page and every page under it in the nav; a page belongs to the district naming the entry nearest it, the first in the map's order on a tie. A comment after an id is kept. " +
			"Jam refuses an edit on an older version (409, naming the version now: read the map again and redo your change), a map that isn't valid (422, with the bad-map findings), and a session whose role isn't in the project's books.writers (403). An edit that stands runs Check and redraws the status page.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in mapEditIn) (*mcp.CallToolResult, mapEditOut, error) {
		if cfgErr != nil {
			return nil, mapEditOut{}, cfgErr
		}
		out, err := client.mapEdit(ctx, in)
		return nil, out, err
	})
}
