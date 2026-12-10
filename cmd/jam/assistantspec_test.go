package main

import (
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/assistantspec"
)

// `assistant-spec list|show` read what the store holds (specs change only in git).
func TestAssistantSpecReadCommands(t *testing.T) {
	store := jam.NewMemStore()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ts := httptest.NewServer(jam.NewAdminHandler(store, nil, nil, jam.LoopbackAuthenticator{}, func(string) bool { return true }, nil, log, nil,
		jam.WithAssistantSpecs(store)))
	t.Cleanup(ts.Close)
	a := jam.AssistantSpec{Name: "haiku", Model: assistantspec.Model{ID: "claude-haiku-4-5-20251001"}, Principal: jam.AssistantPrincipal{Credential: "anthropic"},
		Provider: "anthropic", Duties: jam.AssistantDuties{Triage: true, Links: true}, Timeouts: assistantspec.Timeouts{Triage: "2s"}}
	if err := store.PutAssistantSpec(a); err != nil {
		t.Fatal(err)
	}
	if err := store.PutModelSpec(jam.ModelSpec{Name: "fast", Assistant: "haiku"}); err != nil {
		t.Fatal(err)
	}

	code, out, errs := runJam("assistant-spec", "list", "--admin-url", ts.URL)
	if code != 0 || out != "haiku\tclaude-haiku-4-5-20251001\tanthropic\tduties=triage,links\tused-by=fast\n" {
		t.Fatalf("list: code=%d out=%q err=%q", code, out, errs)
	}
	code, out, errs = runJam("assistant-spec", "show", "--admin-url", ts.URL, "haiku")
	if code != 0 || !strings.Contains(out, "name: haiku") || !strings.Contains(out, "credential: anthropic") || !strings.Contains(out, "triage: 2s") {
		t.Fatalf("show: code=%d out=%q err=%q", code, out, errs)
	}
	if code, _, _ := runJam("assistant-spec", "show", "--admin-url", ts.URL, "ghost"); code != 1 {
		t.Fatalf("show of an absent spec: code=%d, want 1", code)
	}
	if code, _, _ := runJam("assistant-spec", "show", "--admin-url", ts.URL); code != 2 {
		t.Fatalf("show without a name: code=%d, want 2", code)
	}
	for _, args := range [][]string{{"assistant-spec", "frob"}, {"assistant-spec"}} {
		if code, _, _ := runJam(args...); code != 2 {
			t.Fatalf("%v: code=%d, want 2", args, code)
		}
	}
}
