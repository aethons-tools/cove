package assistant_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam/assistant"
	"github.com/aethons-tools/cove/internal/jam/assistantspec"
	"github.com/aethons-tools/cove/internal/jam/sessionevents"
)

const (
	secret      = "sk-ant-api03-SECRET"
	instruction = "Answer wake or quiet."
	input       = "PRIVATE-MESSAGE-BODY thanks!"
)

// fakeProvider answers each request with its handler and keeps what it got.
type fakeProvider struct {
	mu      sync.Mutex
	reqs    []*http.Request
	bodies  [][]byte
	handler http.HandlerFunc
}

func (f *fakeProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.reqs, f.bodies = append(f.reqs, r), append(f.bodies, b)
	f.mu.Unlock()
	f.handler(w, r)
}

// answering answers with text and usage, as the Messages API does.
func answering(text string, u assistant.Usage) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"type": "message", "stop_reason": "end_turn",
			"content": []map[string]any{{"type": "text", "text": text}}, "usage": u})
	}
}

type creds map[string]string

func (c creds) Resolve(name string) (string, error) {
	if v, ok := c[name]; ok {
		return v, nil
	}
	return "", fmt.Errorf("no credential configured for %q", name)
}

// harness is a Client over a fake provider, recording into a real
// sessionevents store, logging into a buffer.
type harness struct {
	client   *assistant.Client
	provider *fakeProvider
	store    *sessionevents.MemStore
	logs     *bytes.Buffer
	spec     assistantspec.Spec
}

func newHarness(t *testing.T, handler http.HandlerFunc) *harness {
	t.Helper()
	h := &harness{provider: &fakeProvider{handler: handler}, store: sessionevents.NewMemStore(), logs: &bytes.Buffer{},
		spec: assistantspec.Spec{Name: "haiku", Model: assistantspec.Model{ID: "claude-haiku-4-5"}, Provider: "anthropic",
			Principal: assistantspec.Principal{Credential: "anthropic"}, Duties: assistantspec.Duties{Triage: true}}}
	srv := httptest.NewServer(h.provider)
	t.Cleanup(srv.Close)
	ing := sessionevents.NewIngest(h.store, sessionevents.NewHub(), nil)
	h.client = &assistant.Client{
		Specs: func(actor string) (*assistantspec.Spec, error) {
			if actor != "w1" {
				return nil, nil
			}
			s := h.spec
			return &s, nil
		},
		Creds: creds{"anthropic": secret},
		Record: func(actor string, at time.Time, raw []byte) error {
			_, err := ing.Record(actor, sessionevents.Stamp{}, at, raw)
			return err
		},
		HTTP:    srv.Client(),
		Log:     slog.New(slog.NewTextHandler(h.logs, nil)),
		BaseURL: srv.URL,
	}
	return h
}

var triage = assistant.Request{Duty: assistantspec.DutyTriage, Instruction: instruction, Input: input}

// wakeOrQuiet is a triage-like parser: anything but the two words is unparseable.
func wakeOrQuiet(s string) (string, error) {
	if s = strings.TrimSpace(s); s != "wake" && s != "quiet" {
		return "", errors.New("not a triage result")
	}
	return s, nil
}

// events are actor w1's recorded assistant events, decoded.
func (h *harness) events(t *testing.T) []map[string]any {
	t.Helper()
	evs, err := h.store.List(sessionevents.Filter{ActorID: "w1", StreamID: sessionevents.JamStreamID("w1")})
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, ev := range evs {
		var m map[string]any
		if err := json.Unmarshal(ev.Raw, &m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

// noLeak fails when the logs or events hold the credential or a body.
func (h *harness) noLeak(t *testing.T) {
	t.Helper()
	evs, _ := h.store.List(sessionevents.Filter{ActorID: "w1", StreamID: sessionevents.JamStreamID("w1")})
	all := h.logs.String()
	for _, ev := range evs {
		all += string(ev.Raw)
	}
	for _, s := range []string{secret, "PRIVATE-MESSAGE-BODY", instruction, "QUOTED-REQUEST"} {
		if strings.Contains(all, s) {
			t.Fatalf("%q leaked into the logs or events:\n%s", s, all)
		}
	}
}

func TestCallSuccess(t *testing.T) {
	h := newHarness(t, answering("quiet", assistant.Usage{InputTokens: 1000, OutputTokens: 10, CacheRead: 2000}))
	got, err := assistant.Call(context.Background(), h.client, "w1", triage, wakeOrQuiet)
	if err != nil || got != "quiet" {
		t.Fatalf("Call = %q, %v", got, err)
	}
	r := h.provider.reqs[0]
	if r.URL.Path != "/v1/messages" || r.Header.Get("x-api-key") != secret || r.Header.Get("anthropic-version") == "" {
		t.Fatalf("request %s %v", r.URL.Path, r.Header)
	}
	var body map[string]any
	json.Unmarshal(h.provider.bodies[0], &body)
	sys := body["system"].([]any)[0].(map[string]any)
	msg := body["messages"].([]any)[0].(map[string]any)
	if body["model"] != "claude-haiku-4-5" || sys["text"] != instruction || sys["cache_control"] == nil || msg["content"] != input {
		t.Fatalf("body = %s", h.provider.bodies[0])
	}
	evs := h.events(t)
	if len(evs) != 1 {
		t.Fatalf("events = %v", evs)
	}
	ev := evs[0]
	// claude-haiku-4-5: 1000 in × $1 + 2000 cache reads × $0.10 + 10 out × $5, per million
	if ev["type"] != "cove" || ev["subtype"] != "assistant" || ev["duty"] != "triage" || ev["result"] != "quiet" ||
		math.Abs(ev["cost_usd"].(float64)-0.00125) > 1e-12 || ev["error"] != nil || ev["ms"] == nil {
		t.Fatalf("event = %v", ev)
	}
	if u := ev["usage"].(map[string]any); u["input_tokens"] != 1000.0 || u["cache_read_input_tokens"] != 2000.0 || u["output_tokens"] != 10.0 {
		t.Fatalf("usage = %v", u)
	}
	if h.logs.Len() != 0 {
		t.Fatalf("a success logged: %s", h.logs)
	}
	h.noLeak(t)
}

func TestCallCountsInTheSessionTotals(t *testing.T) {
	h := newHarness(t, answering("wake", assistant.Usage{InputTokens: 1000, OutputTokens: 10}))
	for range 2 {
		if _, err := assistant.Call(context.Background(), h.client, "w1", triage, wakeOrQuiet); err != nil {
			t.Fatal(err)
		}
	}
	h.provider.handler = func(w http.ResponseWriter, r *http.Request) { http.Error(w, "", http.StatusInternalServerError) }
	if _, err := assistant.Call(context.Background(), h.client, "w1", triage, wakeOrQuiet); err == nil {
		t.Fatal("a failed call answered")
	}
	tot, err := sessionevents.NewTotalsCache(h.store).Of("w1")
	if err != nil {
		t.Fatal(err)
	}
	// Two calls of 1000 in × $1 + 10 out × $5 per million; the failed one costs nothing.
	if math.Abs(tot.CostUSD-0.0021) > 1e-12 || tot.InputTokens != 2000 || tot.OutputTokens != 20 || tot.Turns != 0 {
		t.Fatalf("totals = %+v", tot)
	}
}

func TestCallTimeout(t *testing.T) {
	release := make(chan struct{})
	h := newHarness(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	defer close(release)
	h.spec.Timeouts.Triage = "500ms"
	start := time.Now()
	_, err := assistant.Call(context.Background(), h.client, "w1", triage, wakeOrQuiet)
	if err == nil || !strings.Contains(err.Error(), "timed out after 500ms") {
		t.Fatalf("err = %v, want a timeout", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("the call took %s: the duty's timeout wasn't honored", d)
	}
	evs := h.events(t)
	if len(evs) != 1 || !strings.Contains(fmt.Sprint(evs[0]["error"]), "timed out") || evs[0]["result"] != nil {
		t.Fatalf("events = %v", evs)
	}
	if !strings.Contains(h.logs.String(), "level=WARN") || !strings.Contains(h.logs.String(), "session=w1") || !strings.Contains(h.logs.String(), "duty=triage") {
		t.Fatalf("logs = %s", h.logs)
	}
	h.noLeak(t)
}

func TestCallErrors(t *testing.T) {
	for _, c := range []struct {
		name    string
		handler http.HandlerFunc
		want    string
	}{
		{"provider error", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"QUOTED-REQUEST PRIVATE-MESSAGE-BODY"}}`)
		}, "provider answered HTTP 400 (invalid_request_error)"},
		{"transport error", func(w http.ResponseWriter, r *http.Request) {
			hj, _ := w.(http.Hijacker)
			conn, _, _ := hj.Hijack()
			conn.Close()
		}, "transport:"},
		{"unparseable answer", answering("I think it should wake, PRIVATE-MESSAGE-BODY", assistant.Usage{InputTokens: 1000}), "unparseable answer"},
		{"not json", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "<html>") }, "unparseable answer"},
		{"refusal", func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `{"stop_reason":"refusal","content":[{"type":"text","text":"wake"}],"usage":{"input_tokens":5}}`)
		}, "no answer (stop reason refusal)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, c.handler)
			got, err := assistant.Call(context.Background(), h.client, "w1", triage, wakeOrQuiet)
			if err == nil || !strings.Contains(err.Error(), c.want) || got != "" {
				t.Fatalf("Call = %q, %v; want an error with %q and no guess", got, err, c.want)
			}
			evs := h.events(t)
			if len(evs) != 1 || evs[0]["error"] != err.Error() || evs[0]["result"] != nil {
				t.Fatalf("events = %v", evs)
			}
			if !strings.Contains(h.logs.String(), "level=WARN") {
				t.Fatalf("not logged at WARN: %s", h.logs)
			}
			h.noLeak(t)
		})
	}
}

func TestCallUnresolvedCredential(t *testing.T) {
	h := newHarness(t, answering("wake", assistant.Usage{}))
	h.spec.Principal.Credential = "missing"
	if _, err := assistant.Call(context.Background(), h.client, "w1", triage, wakeOrQuiet); err == nil || !strings.Contains(err.Error(), `credential "missing" did not resolve`) {
		t.Fatalf("err = %v", err)
	}
	if len(h.provider.reqs) != 0 {
		t.Fatal("called the provider without a credential")
	}
}

func TestCallNoAssistant(t *testing.T) {
	h := newHarness(t, answering("wake", assistant.Usage{}))
	if _, err := assistant.Call(context.Background(), h.client, "w2", triage, wakeOrQuiet); !errors.Is(err, assistant.ErrNoAssistant) {
		t.Fatalf("no spec: err = %v", err)
	}
	focus := triage
	focus.Duty = assistantspec.DutyFocus
	if _, err := assistant.Call(context.Background(), h.client, "w1", focus, wakeOrQuiet); !errors.Is(err, assistant.ErrNoAssistant) {
		t.Fatalf("duty off: err = %v", err)
	}
	if len(h.provider.reqs) != 0 || len(h.events(t)) != 0 || h.logs.Len() != 0 {
		t.Fatal("a call without an assistant was made, recorded or logged")
	}
	h.client.Specs = func(string) (*assistantspec.Spec, error) { return nil, errors.New("model-spec gone") }
	if _, err := assistant.Call(context.Background(), h.client, "w1", triage, wakeOrQuiet); err == nil || errors.Is(err, assistant.ErrNoAssistant) {
		t.Fatalf("a spec that doesn't resolve: err = %v", err)
	}
	if evs := h.events(t); len(evs) != 1 || evs[0]["error"] == nil {
		t.Fatalf("an unresolved spec isn't recorded as a failure: %v", evs)
	}
}

func TestCallProviders(t *testing.T) {
	for _, c := range []struct {
		provider, model string
		env             map[string]string
		path, version   string
	}{
		{"vertex", "claude-haiku-4-5@20251001", map[string]string{"CLOUD_ML_REGION": "us-east5", "ANTHROPIC_VERTEX_PROJECT_ID": "proj"},
			"/v1/projects/proj/locations/us-east5/publishers/anthropic/models/claude-haiku-4-5@20251001:rawPredict", "vertex-2023-10-16"},
		{"bedrock", "global.anthropic.claude-haiku-4-5-20251001-v1:0", map[string]string{"AWS_REGION": "us-west-2"},
			"/model/global.anthropic.claude-haiku-4-5-20251001-v1:0/invoke", "bedrock-2023-05-31"},
	} {
		t.Run(c.provider, func(t *testing.T) {
			h := newHarness(t, answering("wake", assistant.Usage{InputTokens: 1000}))
			h.spec.Provider, h.spec.Model.ID, h.spec.ProviderEnv = c.provider, c.model, c.env
			if _, err := assistant.Call(context.Background(), h.client, "w1", triage, wakeOrQuiet); err != nil {
				t.Fatal(err)
			}
			r := h.provider.reqs[0]
			var body map[string]any
			json.Unmarshal(h.provider.bodies[0], &body)
			if r.URL.Path != c.path || r.Header.Get("Authorization") != "Bearer "+secret || r.Header.Get("x-api-key") != "" ||
				body["anthropic_version"] != c.version || body["model"] != nil {
				t.Fatalf("request %s %v %s", r.URL.Path, r.Header, h.provider.bodies[0])
			}
			if ev := h.events(t)[0]; math.Abs(ev["cost_usd"].(float64)-0.001) > 1e-12 {
				t.Fatalf("cost of a %s model id = %v", c.provider, ev["cost_usd"])
			}
		})
	}
	h := newHarness(t, answering("wake", assistant.Usage{}))
	h.spec.Provider, h.spec.ProviderEnv = "vertex", nil
	if _, err := assistant.Call(context.Background(), h.client, "w1", triage, wakeOrQuiet); err == nil || !strings.Contains(err.Error(), "CLOUD_ML_REGION") {
		t.Fatalf("vertex without a region: err = %v", err)
	}
}

func TestCost(t *testing.T) {
	u := assistant.Usage{InputTokens: 1e6, OutputTokens: 1e6, CacheRead: 1e6, CacheCreation: 1e6}
	if got := assistant.Cost("claude-haiku-4-5-20251001", u); math.Abs(got-(1+5+0.1+1.25)) > 1e-9 {
		t.Fatalf("haiku = %v", got)
	}
	if got := assistant.Cost("some-other-model", u); got != 0 {
		t.Fatalf("an unknown model = %v, want 0", got)
	}
}
