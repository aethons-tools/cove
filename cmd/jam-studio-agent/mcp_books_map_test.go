package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aethons-tools/cove/internal/jam"
)

// mapJam is a fake Jam answering POST /squawks/books/map with *status and
// *answer, and recording the edit it was sent.
type mapJam struct {
	status int
	answer any
	got    jam.BookMapEdit
}

func mapEditSession(t *testing.T, j *mapJam) *mcp.ClientSession {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/squawks/books/map" || r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer tok-A" {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &j.got); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(j.status)
		_ = json.NewEncoder(w).Encode(j.answer)
	}))
	t.Cleanup(srv.Close)
	env := map[string]string{"JAM_RUNTIME_ADDR": srv.URL, "JAM_IDENTITY_TOKEN": "tok-A", "HOME": t.TempDir()}
	client, cfgErr := newMessagingClient(func(k string) string { return env[k] })
	s := mcp.NewServer(&mcp.Implementation{Name: "intercom", Version: "0.1.0"}, nil)
	addMapEditTool(s, client, cfgErr)
	ct, st := mcp.NewInMemoryTransports()
	ss, err := s.Connect(context.Background(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	sess, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close() })
	return sess
}

const editedMap = "title: App\ndistricts: []\n"

// An edit that stands answers the map's new version.
func TestMCPMapEdit(t *testing.T) {
	j := &mapJam{status: http.StatusOK, answer: jam.BookMapRead{YAML: editedMap, Version: 4}}
	sess := mapEditSession(t, j)
	text, isErr := toolText(t, sess, "map_edit", map[string]any{"yaml": editedMap, "version": 3})
	if isErr || !strings.Contains(text, `"version":4`) {
		t.Fatalf("map_edit → %s (error %v); want version 4", text, isErr)
	}
	if j.got != (jam.BookMapEdit{YAML: editedMap, Version: 3}) {
		t.Fatalf("Jam got %+v", j.got)
	}
}

// Each refusal reaches the session with Jam's reason, and a 422 with its
// findings.
func TestMCPMapEditRefused(t *testing.T) {
	for _, c := range []struct {
		status int
		answer any
		wants  []string
	}{
		{http.StatusConflict, map[string]any{"error": "the map has changed since version 3: read it again"}, []string{"(409)", "read it again"}},
		{http.StatusUnprocessableEntity, map[string]any{"error": "the map isn't valid", "findings": []map[string]any{
			{"level": "error", "code": "bad-map", "file": "metafore/map.yml", "line": 1, "message": "map.yml has no title"}}},
			[]string{"(422)", "metafore/map.yml:1: bad-map: map.yml has no title"}},
		{http.StatusForbidden, map[string]any{"error": "role coder may not change project app's map: its books.writers doesn't list it"}, []string{"(403)", "books.writers"}},
	} {
		sess := mapEditSession(t, &mapJam{status: c.status, answer: c.answer})
		text, isErr := toolText(t, sess, "map_edit", map[string]any{"yaml": editedMap, "version": 3})
		for _, w := range c.wants {
			if !isErr || !strings.Contains(text, w) {
				t.Errorf("%d: map_edit → %s (error %v); want %q in an error", c.status, text, isErr, w)
			}
		}
	}
	sess := mapEditSession(t, &mapJam{status: http.StatusOK})
	if text, isErr := toolText(t, sess, "map_edit", map[string]any{"yaml": "", "version": 0}); !isErr || !strings.Contains(text, "yaml is required") {
		t.Errorf("no yaml → %s (error %v)", text, isErr)
	}
}
