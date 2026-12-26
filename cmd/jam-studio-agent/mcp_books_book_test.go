package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// bookJam is a fake Jam answering POST /squawks/books/book with *status and
// *answer, and recording the raw body it was sent.
type bookJam struct {
	status int
	answer any
	got    string
}

func bookPutSession(t *testing.T, j *bookJam) *mcp.ClientSession {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/squawks/books/book" || r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer tok-A" {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		j.got = string(body)
		w.WriteHeader(j.status)
		_ = json.NewEncoder(w).Encode(j.answer)
	}))
	t.Cleanup(srv.Close)
	env := map[string]string{"JAM_RUNTIME_ADDR": srv.URL, "JAM_IDENTITY_TOKEN": "tok-A", "HOME": t.TempDir()}
	client, cfgErr := newMessagingClient(func(k string) string { return env[k] })
	s := mcp.NewServer(&mcp.Implementation{Name: "intercom", Version: "0.1.0"}, nil)
	addBookPutTool(s, client, cfgErr)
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

func TestMCPBookPut(t *testing.T) {
	j := &bookJam{status: 200, answer: map[string]any{"folder": "help", "name": "help", "title": "T", "label": "", "nav": []any{}}}
	sess := bookPutSession(t, j)
	text, isErr := toolText(t, sess, "book_put", map[string]any{"folder": "help", "title": "T"})
	if isErr || !strings.Contains(text, `"title":"T"`) {
		t.Fatalf("book_put → %s (error %v)", text, isErr)
	}
	if j.got != `{"folder":"help","title":"T"}` {
		t.Fatalf("Jam got %s; want exactly folder and title", j.got)
	}
	if _, isErr := toolText(t, sess, "book_put", map[string]any{"folder": "help", "label": ""}); isErr || j.got != `{"folder":"help","label":""}` {
		t.Fatalf("empty label: error %v, Jam got %s", isErr, j.got)
	}
	if _, isErr := toolText(t, sess, "book_put", map[string]any{"folder": "help", "nav": []any{map[string]any{"title": "Start", "page": "p1"}}}); isErr || !strings.Contains(j.got, `"nav":[{"page":"p1","title":"Start"}]`) {
		t.Fatalf("nav: error %v, Jam got %s", isErr, j.got)
	}
}

func TestMCPBookPutRefused(t *testing.T) {
	for _, c := range []struct {
		status int
		reason string
	}{{403, "books.writers"}, {409, "jam books put-book"}, {422, "needs a name and a title"}} {
		sess := bookPutSession(t, &bookJam{status: c.status, answer: map[string]string{"error": c.reason}})
		text, isErr := toolText(t, sess, "book_put", map[string]any{"folder": "help"})
		if want := fmt.Sprintf("(%d)", c.status); !isErr || !strings.Contains(text, want) || !strings.Contains(text, c.reason) {
			t.Errorf("%d → %s (error %v); want %s and %q", c.status, text, isErr, want, c.reason)
		}
	}
	sess := bookPutSession(t, &bookJam{status: 200, answer: map[string]any{}})
	if text, isErr := toolText(t, sess, "book_put", map[string]any{}); !isErr || !strings.Contains(text, "folder is required") {
		t.Errorf("no folder → %s (error %v)", text, isErr)
	}
}
