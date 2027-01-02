package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeJam records what the mcp subcommand sent it and lets tests script a
// canned inbox or a failure status.
type fakeJam struct {
	gotAuth   string
	gotMethod string
	gotBody   map[string]any

	failStatus int         // if non-zero, ServeHTTP replies with this status instead
	inbox      []squawkOut // canned GET response
}

func (f *fakeJam) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f.gotAuth = r.Header.Get("Authorization")
		f.gotMethod = r.Method
		if f.failStatus != 0 {
			w.WriteHeader(f.failStatus)
			return
		}
		switch r.Method {
		case http.MethodPost:
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			f.gotBody = body
			w.WriteHeader(http.StatusNoContent)
		case http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"squawks": f.inbox})
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}
}

// connectMCP wires the messaging server (built against the fake Jam via
// getenv) to a client over in-memory transports, per go-sdk v1.7.0's pattern:
// the server side must connect before the client initializes its session.
func connectMCP(t *testing.T, getenv func(string) string) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()

	// Hermetic: never the studio's real agent socket.
	none := filepath.Join(t.TempDir(), "none.sock")
	inner := getenv
	getenv = func(k string) string {
		if v := inner(k); v != "" || k != "JAM_AGENT_SOCKET" {
			return v
		}
		return none
	}
	srv := newMessagingServer(getenv)
	clientTransport, serverTransport := mcp.NewInMemoryTransports()

	serverSession, err := srv.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server Connect: %v", err)
	}
	t.Cleanup(func() { serverSession.Close() })

	cli := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0.0.1"}, nil)
	sess, err := cli.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client Connect: %v", err)
	}
	t.Cleanup(func() { sess.Close() })
	return sess
}

func TestMCPListsReadAndSend(t *testing.T) {
	fh := &fakeJam{}
	backend := httptest.NewServer(fh.handler())
	defer backend.Close()

	env := map[string]string{
		"JAM_RUNTIME_ADDR":   backend.URL,
		"JAM_IDENTITY_TOKEN": "tok-A",
	}
	getenv := func(k string) string { return env[k] }

	sess := connectMCP(t, getenv)
	res, err := sess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	names := map[string]bool{}
	for _, tool := range res.Tools {
		names[tool.Name] = true
	}
	if !names["read"] || !names["send"] || !names["list_targets"] || !names["commit"] || !names["escalate"] || !names["end"] || !names["idle_timeout"] || !names["alarm_set"] || !names["alarm_clear"] || !names["alarm_list"] || !names["expose"] || !names["unexpose"] || !names["exposures"] || !names["report"] || !names["call_in"] || !names["leave"] || !names["mission"] || !names["focus"] {
		t.Fatalf("want read+send+list_targets+commit+escalate+end+idle_timeout+alarm_* tools, got %v", names)
	}
}

func TestMCPSendForwardsToJam(t *testing.T) {
	fh := &fakeJam{}
	backend := httptest.NewServer(fh.handler())
	defer backend.Close()

	env := map[string]string{
		"JAM_RUNTIME_ADDR":   backend.URL,
		"JAM_IDENTITY_TOKEN": "tok-A",
	}
	getenv := func(k string) string { return env[k] }

	sess := connectMCP(t, getenv)
	res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "send",
		Arguments: map[string]any{"text": "hi"},
	})
	if err != nil {
		t.Fatalf("CallTool(send): %v", err)
	}
	if res.IsError {
		t.Fatalf("send tool reported error: %+v", res.Content)
	}
	if fh.gotMethod != http.MethodPost {
		t.Fatalf("Jam saw method %q, want POST", fh.gotMethod)
	}
	if fh.gotAuth != "Bearer tok-A" {
		t.Fatalf("Jam saw Authorization %q, want Bearer tok-A", fh.gotAuth)
	}
	if fh.gotBody["body"] != "hi" {
		t.Fatalf("Jam saw body %v, want {body: hi}", fh.gotBody)
	}
}

// send's mentions reach Jam as the request's mentions.
func TestMCPSendForwardsMentions(t *testing.T) {
	fh := &fakeJam{}
	backend := httptest.NewServer(fh.handler())
	defer backend.Close()
	env := map[string]string{"JAM_RUNTIME_ADDR": backend.URL, "JAM_IDENTITY_TOKEN": "tok-A"}
	sess := connectMCP(t, func(k string) string { return env[k] })
	res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "send",
		Arguments: map[string]any{"text": "over to you", "to": "channel:ops", "mentions": []string{"session:editor"}},
	})
	if err != nil || res.IsError {
		t.Fatalf("CallTool(send) = %+v, %v", res, err)
	}
	if got, _ := json.Marshal(fh.gotBody["mentions"]); string(got) != `["session:editor"]` {
		t.Fatalf("Jam saw mentions %s, want [session:editor]", got)
	}
}

func TestMCPReadReturnsInbox(t *testing.T) {
	fh := &fakeJam{inbox: []squawkOut{
		{ID: "m1", Author: "brent", Body: "hello", At: "2026-09-13T00:00:00Z"},
	}}
	backend := httptest.NewServer(fh.handler())
	defer backend.Close()

	env := map[string]string{
		"JAM_RUNTIME_ADDR":   backend.URL,
		"JAM_IDENTITY_TOKEN": "tok-B",
	}
	getenv := func(k string) string { return env[k] }

	sess := connectMCP(t, getenv)
	res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "read",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("CallTool(read): %v", err)
	}
	if res.IsError {
		t.Fatalf("read tool reported error: %+v", res.Content)
	}
	if fh.gotMethod != http.MethodGet {
		t.Fatalf("Jam saw method %q, want GET", fh.gotMethod)
	}
	if fh.gotAuth != "Bearer tok-B" {
		t.Fatalf("Jam saw Authorization %q, want Bearer tok-B", fh.gotAuth)
	}

	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	var out readOut
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal structured content: %v", err)
	}
	if len(out.Squawks) != 1 || out.Squawks[0].Body != "hello" {
		t.Fatalf("read result = %+v", out)
	}
}

func TestMCPSendForwardsTo(t *testing.T) {
	var gotPath, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c, err := newMessagingClient(func(k string) string {
		switch k {
		case "JAM_RUNTIME_ADDR":
			return srv.URL
		case "JAM_IDENTITY_TOKEN":
			return "tok"
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.send(context.Background(), sendIn{Text: "hi", To: "human:alice"})
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/squawks" || !strings.Contains(gotBody, `"to":"human:alice"`) || !strings.Contains(gotBody, `"body":"hi"`) {
		t.Fatalf("path=%q body=%q", gotPath, gotBody)
	}
	if out != (sendOut{}) {
		t.Fatalf("an older Jam's 204 is an empty result: %+v", out)
	}
}

// A current Jam answers the squawk's id and channel.
func TestMCPSendReturnsIDAndChannel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"m1","channel":{"id":"chn_x","kind":"ticket","label":"ACME-7"}}`))
	}))
	defer srv.Close()
	c, _ := newMessagingClient(func(k string) string {
		switch k {
		case "JAM_RUNTIME_ADDR":
			return srv.URL
		case "JAM_IDENTITY_TOKEN":
			return "tok"
		}
		return ""
	})
	out, err := c.send(context.Background(), sendIn{Text: "hi"})
	if err != nil || out.ID != "m1" || out.Channel != (partyOut{ID: "chn_x", Kind: "ticket", Label: "ACME-7"}) {
		t.Fatalf("send = %+v, %v", out, err)
	}
}

func TestMCPListTargets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/squawks/targets" || r.Method != http.MethodGet {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"targets":[{"target":"human:alice","kind":"human","name":"alice"}]}`))
	}))
	defer srv.Close()
	c, _ := newMessagingClient(func(k string) string {
		switch k {
		case "JAM_RUNTIME_ADDR":
			return srv.URL
		case "JAM_IDENTITY_TOKEN":
			return "tok"
		}
		return ""
	})
	out, err := c.listTargets(context.Background())
	if err != nil || len(out.Targets) != 1 || out.Targets[0].Target != "human:alice" {
		t.Fatalf("out=%+v err=%v", out, err)
	}
}

func TestMCPReadNoParamsSendsNoQuery(t *testing.T) {
	var gotURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotURL = r.URL.String()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"squawks":[]}`))
	}))
	defer srv.Close()
	c, err := newMessagingClient(func(k string) string {
		switch k {
		case "JAM_RUNTIME_ADDR":
			return srv.URL
		case "JAM_IDENTITY_TOKEN":
			return "tok"
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.read(context.Background(), readIn{}); err != nil {
		t.Fatal(err)
	}
	if gotURL != "/squawks" {
		t.Fatalf("url=%q, want /squawks with no query string", gotURL)
	}
}

func TestMCPReadWithSeekParamsSendsQuery(t *testing.T) {
	var gotURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotURL = r.URL.String()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"squawks":[],"committed_cursor":"m9","page_first":"m1","page_last":"m2"}`))
	}))
	defer srv.Close()
	c, err := newMessagingClient(func(k string) string {
		switch k {
		case "JAM_RUNTIME_ADDR":
			return srv.URL
		case "JAM_IDENTITY_TOKEN":
			return "tok"
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.read(context.Background(), readIn{Anchor: "end", Dir: "backward", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(gotURL)
	if err != nil {
		t.Fatalf("parse gotURL: %v", err)
	}
	if u.Path != "/squawks" {
		t.Fatalf("path=%q, want /squawks", u.Path)
	}
	q := u.Query()
	if q.Get("anchor") != "end" || q.Get("dir") != "backward" || q.Get("limit") != "10" {
		t.Fatalf("query=%q, want anchor=end dir=backward limit=10", u.RawQuery)
	}
	if out.CommittedCursor != "m9" || out.PageFirst != "m1" || out.PageLast != "m2" {
		t.Fatalf("out=%+v", out)
	}
}

func TestMCPReadWithIDAnchorSendsQuery(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"squawks":[]}`))
	}))
	defer srv.Close()
	c, err := newMessagingClient(func(k string) string {
		switch k {
		case "JAM_RUNTIME_ADDR":
			return srv.URL
		case "JAM_IDENTITY_TOKEN":
			return "tok"
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.read(context.Background(), readIn{Anchor: "id", ID: "m5"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotQuery, "anchor=id") || !strings.Contains(gotQuery, "id=m5") {
		t.Fatalf("query=%q, want anchor=id and id=m5", gotQuery)
	}
}

func TestMCPReadWithChannelSendsQuery(t *testing.T) {
	var gotQuery url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"squawks":[]}`))
	}))
	defer srv.Close()
	c, err := newMessagingClient(func(k string) string {
		switch k {
		case "JAM_RUNTIME_ADDR":
			return srv.URL
		case "JAM_IDENTITY_TOKEN":
			return "tok"
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.read(context.Background(), readIn{Channel: "work:ACME-7", Anchor: "start"}); err != nil {
		t.Fatal(err)
	}
	if gotQuery.Get("channel") != "work:ACME-7" || gotQuery.Get("anchor") != "start" {
		t.Fatalf("query=%v, want channel=work:ACME-7 anchor=start", gotQuery)
	}
}

func TestMCPCommitPostsUpTo(t *testing.T) {
	var gotPath, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"committed_cursor":"m5"}`))
	}))
	defer srv.Close()
	c, err := newMessagingClient(func(k string) string {
		switch k {
		case "JAM_RUNTIME_ADDR":
			return srv.URL
		case "JAM_IDENTITY_TOKEN":
			return "tok"
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.commit(context.Background(), "m5")
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/squawks/commit" || !strings.Contains(gotBody, `"up_to":"m5"`) {
		t.Fatalf("path=%q body=%q", gotPath, gotBody)
	}
	if out.CommittedCursor != "m5" {
		t.Fatalf("out=%+v", out)
	}
}

func TestMCPCommitToolForwardsToJam(t *testing.T) {
	var gotPath, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"committed_cursor":"m7"}`))
	}))
	defer srv.Close()

	env := map[string]string{
		"JAM_RUNTIME_ADDR":   srv.URL,
		"JAM_IDENTITY_TOKEN": "tok-C",
	}
	getenv := func(k string) string { return env[k] }

	sess := connectMCP(t, getenv)
	res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "commit",
		Arguments: map[string]any{"up_to": "m7"},
	})
	if err != nil {
		t.Fatalf("CallTool(commit): %v", err)
	}
	if res.IsError {
		t.Fatalf("commit tool reported error: %+v", res.Content)
	}
	if gotPath != "/squawks/commit" || !strings.Contains(gotBody, `"up_to":"m7"`) {
		t.Fatalf("path=%q body=%q", gotPath, gotBody)
	}

	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	var out commitOut
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal structured content: %v", err)
	}
	if out.CommittedCursor != "m7" {
		t.Fatalf("commit result = %+v", out)
	}
}

func TestMCPEscalateForwardsCategory(t *testing.T) {
	var gotPath, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	c, err := newMessagingClient(func(k string) string {
		switch k {
		case "JAM_RUNTIME_ADDR":
			return srv.URL
		case "JAM_IDENTITY_TOKEN":
			return "tok"
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.escalate(context.Background(), "infra"); err != nil {
		t.Fatal(err)
	}
	if gotPath != "/escalate" || !strings.Contains(gotBody, `"category":"infra"`) {
		t.Fatalf("path=%q body=%q", gotPath, gotBody)
	}
}

func turnEndClient(t *testing.T, gotMethod, gotPath, gotBody *string) *messagingClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*gotMethod, *gotPath = r.Method, r.URL.Path
		b, _ := io.ReadAll(r.Body)
		*gotBody = string(b)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	c, err := newMessagingClient(func(k string) string {
		switch k {
		case "JAM_RUNTIME_ADDR":
			return srv.URL
		case "JAM_IDENTITY_TOKEN":
			return "tok"
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestMCPEndForwardsReason(t *testing.T) {
	var m, p, b string
	c := turnEndClient(t, &m, &p, &b)
	if err := c.end(context.Background(), "merged"); err != nil {
		t.Fatal(err)
	}
	if m != "POST" || p != "/end" || !strings.Contains(b, `"reason":"merged"`) {
		t.Fatalf("%s %s %s", m, p, b)
	}
}

func TestMCPIdleTimeoutForwards(t *testing.T) {
	var m, p, b string
	c := turnEndClient(t, &m, &p, &b)
	if err := c.idleTimeout(context.Background(), "45m", "next"); err != nil {
		t.Fatal(err)
	}
	if m != "PUT" || p != "/idle" || !strings.Contains(b, `"duration":"45m"`) || !strings.Contains(b, `"scope":"next"`) {
		t.Fatalf("%s %s %s", m, p, b)
	}
}

func TestMCPAlarmSetForwards(t *testing.T) {
	var m, p, b string
	c := turnEndClient(t, &m, &p, &b)
	if err := c.setAlarm(context.Background(), "pr-watch", "*/5 * * * *", "check", "gh pr checks", []string{"github:o/r#7"}); err != nil {
		t.Fatal(err)
	}
	if m != "PUT" || p != "/alarms/pr-watch" || !strings.Contains(b, `"schedule":"*/5 * * * *"`) || !strings.Contains(b, `"note":"check"`) || !strings.Contains(b, `"gate":"gh pr checks"`) ||
		!strings.Contains(b, `"on":["github:o/r#7"]`) {
		t.Fatalf("%s %s %s", m, p, b)
	}
}

// TestMCPAlarmSetSurfacesJamReason: a refused alarm_set says why (Jam's 400
// body), and falls back to the generic status for an empty body or a 5xx.
func TestMCPAlarmSetSurfacesJamReason(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"400 with reason", http.StatusBadRequest, "on: unknown signal source \"githib\"\n", `Jam messages: on: unknown signal source "githib"`},
		{"400 empty", http.StatusBadRequest, "", "Jam messages: unexpected status 400"},
		{"500 with body", http.StatusInternalServerError, "boom\n", "Jam messages: unexpected status 500"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.body == "" {
					w.WriteHeader(tc.status)
					return
				}
				http.Error(w, strings.TrimSuffix(tc.body, "\n"), tc.status)
			}))
			defer srv.Close()
			c, err := newMessagingClient(func(k string) string {
				return map[string]string{"JAM_RUNTIME_ADDR": srv.URL, "JAM_IDENTITY_TOKEN": "secret-tok"}[k]
			})
			if err != nil {
				t.Fatal(err)
			}
			err = c.setAlarm(context.Background(), "pr-watch", "*/30 * * * *", "check", "", []string{"githib:o/r#7"})
			if err == nil || err.Error() != tc.want || strings.Contains(err.Error(), "secret-tok") {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestMCPAlarmClearForwards(t *testing.T) {
	var m, p, b string
	c := turnEndClient(t, &m, &p, &b)
	if err := c.clearAlarm(context.Background(), "pr-watch"); err != nil {
		t.Fatal(err)
	}
	if m != "DELETE" || p != "/alarms/pr-watch" {
		t.Fatalf("%s %s", m, p)
	}
}

func TestMCPAlarmListDecodes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"alarms":[{"name":"nightly","schedule":"0 2 * * *","note":"backup","next_at":"2026-10-06T02:00:00Z","gate":"true","last_gate":{"at":"2026-10-05T02:00:00Z","verdict":"pass","exit":0},"on":["unit:COV-1"],"last_signal":"unit:COV-1 ci.changed"}]}`)
	}))
	defer srv.Close()
	c, err := newMessagingClient(func(k string) string {
		return map[string]string{"JAM_RUNTIME_ADDR": srv.URL, "JAM_IDENTITY_TOKEN": "tok"}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.listAlarms(context.Background())
	if err != nil || len(out.Alarms) != 1 || out.Alarms[0].Name != "nightly" || out.Alarms[0].NextAt != "2026-10-06T02:00:00Z" ||
		out.Alarms[0].Gate != "true" || out.Alarms[0].LastGate == nil || out.Alarms[0].LastGate.Verdict != "pass" ||
		!slices.Equal(out.Alarms[0].On, []string{"unit:COV-1"}) || out.Alarms[0].LastSignal != "unit:COV-1 ci.changed" {
		t.Fatalf("out=%+v err=%v", out, err)
	}
}

func TestMCPReportForwards(t *testing.T) {
	var m, p, b string
	c := turnEndClient(t, &m, &p, &b)
	if err := c.report(context.Background(), "in-review", "PR is up", "https://github.com/o/r/pull/7"); err != nil {
		t.Fatal(err)
	}
	if m != "POST" || p != "/report" || !strings.Contains(b, `"state":"in-review"`) || !strings.Contains(b, `"summary":"PR is up"`) || !strings.Contains(b, `"pr":"https://github.com/o/r/pull/7"`) {
		t.Fatalf("%s %s %s", m, p, b)
	}
}

func TestMCPNonTwoXXIsToolErrorWithoutToken(t *testing.T) {
	fh := &fakeJam{failStatus: http.StatusInternalServerError}
	backend := httptest.NewServer(fh.handler())
	defer backend.Close()

	const secretToken = "super-secret-token-value"
	env := map[string]string{
		"JAM_RUNTIME_ADDR":   backend.URL,
		"JAM_IDENTITY_TOKEN": secretToken,
	}
	getenv := func(k string) string { return env[k] }

	sess := connectMCP(t, getenv)
	res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "send",
		Arguments: map[string]any{"text": "hi"},
	})
	if err != nil {
		t.Fatalf("CallTool(send) protocol error: %v", err)
	}
	if !res.IsError {
		t.Fatal("want a tool-level error on a non-2xx Jam response")
	}
	var text strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text.WriteString(tc.Text)
		}
	}
	if strings.Contains(text.String(), secretToken) {
		t.Fatalf("tool error leaked the token: %q", text.String())
	}
}

func TestMCPSendForwardsContentTypeAndReadReturnsIt(t *testing.T) {
	fh := &fakeJam{inbox: []squawkOut{
		{ID: "m1", Author: "brent", Body: "a_b_c", At: "2026-09-13T00:00:00Z", ContentType: "text/plain"},
	}}
	backend := httptest.NewServer(fh.handler())
	defer backend.Close()
	env := map[string]string{"JAM_RUNTIME_ADDR": backend.URL, "JAM_IDENTITY_TOKEN": "tok-A"}
	sess := connectMCP(t, func(k string) string { return env[k] })

	// Default: no content_type sent (Jam defaults to markdown).
	if _, err := sess.CallTool(context.Background(), &mcp.CallToolParams{Name: "send", Arguments: map[string]any{"text": "**hi**"}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := fh.gotBody["content_type"]; ok {
		t.Fatalf("default send should omit content_type; Jam saw %v", fh.gotBody)
	}
	// Opt-out: forwarded as-is.
	if _, err := sess.CallTool(context.Background(), &mcp.CallToolParams{Name: "send", Arguments: map[string]any{"text": "2 * 3", "content_type": "text/plain"}}); err != nil {
		t.Fatal(err)
	}
	if fh.gotBody["content_type"] != "text/plain" {
		t.Fatalf("Jam saw %v, want content_type text/plain", fh.gotBody)
	}
	// read surfaces each message's content type.
	res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{Name: "read", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	if !strings.Contains(string(raw), `"content_type":"text/plain"`) {
		t.Fatalf("read output %s should carry content_type", raw)
	}
}

func TestMCPCallInAndLeaveToolsForwardToJam(t *testing.T) {
	var paths, bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		paths, bodies = append(paths, r.URL.Path), append(bodies, string(b))
		if strings.HasSuffix(r.URL.Path, "/leave") {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"channel":{"id":"chn_1","kind":"session","label":"spider"},"member":{"id":"usr_1","kind":"user","label":"bob"}}`))
	}))
	defer srv.Close()
	env := map[string]string{"JAM_RUNTIME_ADDR": srv.URL, "JAM_IDENTITY_TOKEN": "tok-C"}
	sess := connectMCP(t, func(k string) string { return env[k] })

	res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{Name: "call_in", Arguments: map[string]any{"who": "user:bob"}})
	if err != nil || res.IsError {
		t.Fatalf("call_in: %v %+v", err, res)
	}
	b, _ := json.Marshal(res.StructuredContent)
	var out callInOut
	if err := json.Unmarshal(b, &out); err != nil || out.Channel.ID != "chn_1" || out.Member.Label != "bob" {
		t.Fatalf("call_in result = %+v, %v", out, err)
	}
	if res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{Name: "leave", Arguments: map[string]any{"channel": "chn_2"}}); err != nil || res.IsError {
		t.Fatalf("leave: %v %+v", err, res)
	}
	if len(paths) != 2 || paths[0] != "/squawks/call-in" || !strings.Contains(bodies[0], `"who":"user:bob"`) ||
		paths[1] != "/squawks/leave" || !strings.Contains(bodies[1], `"channel":"chn_2"`) {
		t.Fatalf("requests = %q %q", paths, bodies)
	}
}

func TestMCPExposeToolsEndToEnd(t *testing.T) {
	var gotM, gotP, gotB string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotM, gotP = r.Method, r.URL.Path
		b, _ := io.ReadAll(r.Body)
		gotB = string(b)
		switch {
		case status != http.StatusOK && r.Method == http.MethodPut:
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":"previews are not enabled on this Jam"}`)
		case r.Method == http.MethodPut:
			_, _ = io.WriteString(w, `{"name":"web","port":3000,"url":"https://web.example.test/"}`)
		case r.Method == http.MethodGet:
			_, _ = io.WriteString(w, `{"exposures":[{"name":"web","port":3000,"url":"https://web.example.test/"}]}`)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()
	env := map[string]string{"JAM_RUNTIME_ADDR": srv.URL, "JAM_IDENTITY_TOKEN": "tok"}
	sess := connectMCP(t, func(k string) string { return env[k] })
	ctx := context.Background()
	text := func(res *mcp.CallToolResult) string {
		if len(res.Content) == 0 {
			return ""
		}
		return res.Content[0].(*mcp.TextContent).Text
	}

	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: "expose", Arguments: map[string]any{"port": 3000, "name": "web"}})
	if err != nil || res.IsError {
		t.Fatalf("expose: %v %+v", err, res)
	}
	if gotM != "PUT" || gotP != "/exposures/web" || !strings.Contains(gotB, `"port":3000`) {
		t.Fatalf("%s %s %s", gotM, gotP, gotB)
	}
	if got := text(res); !strings.Contains(got, "exposed web → https://web.example.test/") || !strings.Contains(got, "post the link in your channel") {
		t.Fatalf("expose text = %q", got)
	}

	res, err = sess.CallTool(ctx, &mcp.CallToolParams{Name: "exposures", Arguments: map[string]any{}})
	if err != nil || res.IsError || gotM != "GET" || gotP != "/exposures" || !strings.Contains(text(res), "web → https://web.example.test/ (port 3000)") {
		t.Fatalf("exposures: %v %+v %s %s", err, res, gotM, gotP)
	}

	res, err = sess.CallTool(ctx, &mcp.CallToolParams{Name: "unexpose", Arguments: map[string]any{"name": "web"}})
	if err != nil || res.IsError || gotM != "DELETE" || gotP != "/exposures/web" || text(res) != "unexposed web" {
		t.Fatalf("unexpose: %v %+v %s %s", err, res, gotM, gotP)
	}

	status = http.StatusConflict
	res, err = sess.CallTool(ctx, &mcp.CallToolParams{Name: "expose", Arguments: map[string]any{"port": 3000, "name": "web"}})
	if err != nil || !res.IsError || !strings.Contains(text(res), "previews are not enabled on this Jam") {
		t.Fatalf("refusal reason not surfaced: %v %+v", err, res)
	}
}

func TestExposureReasonOneBoundedLine(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
	}{
		{"json", `{"error":"previews are not enabled on this Jam"}`, "Jam exposures: previews are not enabled on this Jam"},
		{"multiline", "\n  bad gateway\n<html>\n<body>x</body>", "Jam exposures: bad gateway"},
		{"json multiline", `{"error":"first\nsecond"}`, "Jam exposures: first"},
		{"long", strings.Repeat("é", maxExposureReason+50), "Jam exposures: " + strings.Repeat("é", maxExposureReason) + "…"},
		{"empty", "  \n ", "Jam exposures: unexpected status 502"},
	} {
		if got := exposureReason([]byte(tc.body), http.StatusBadGateway).Error(); got != tc.want {
			t.Errorf("%s: exposureReason = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestIntercomToolsMatchJam pins jam.IntercomTools — what Jam's setup
// inspection says every session is offered — to the tools this server
// registers.
func TestIntercomToolsMatchJam(t *testing.T) {
	env := map[string]string{"JAM_RUNTIME_ADDR": "http://127.0.0.1:1", "JAM_IDENTITY_TOKEN": "tok"}
	sess := connectMCP(t, func(k string) string { return env[k] })
	res, err := sess.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, tool := range res.Tools {
		got = append(got, tool.Name)
	}
	slices.Sort(got)
	if !slices.Equal(got, jam.IntercomTools) {
		t.Fatalf("jam-studio-agent mcp tools = %v\njam.IntercomTools  = %v", got, jam.IntercomTools)
	}
}

func TestMCPMissionForwardsText(t *testing.T) {
	var m, p, b string
	c := turnEndClient(t, &m, &p, &b)
	if err := c.mission(context.Background(), "fixing login"); err != nil {
		t.Fatal(err)
	}
	if m != "PUT" || p != "/mission" || !strings.Contains(b, `"text":"fixing login"`) {
		t.Fatalf("%s %s %s", m, p, b)
	}
}

func TestMCPFocusForwardsText(t *testing.T) {
	var m, p, b string
	c := turnEndClient(t, &m, &p, &b)
	if err := c.focus(context.Background(), "reading the auth code"); err != nil {
		t.Fatal(err)
	}
	if m != "PUT" || p != "/focus" || !strings.Contains(b, `"text":"reading the auth code"`) {
		t.Fatalf("%s %s %s", m, p, b)
	}
}

func TestMCPTurnEndForwardsToAgentSocket(t *testing.T) {
	dir, err := os.MkdirTemp("", "as")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "a.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/turn-end" {
			t.Errorf("got %s %s", r.Method, r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusNoContent)
	})}
	go srv.Serve(ln)
	defer srv.Close()

	env := map[string]string{"JAM_RUNTIME_ADDR": "http://127.0.0.1:1", "JAM_IDENTITY_TOKEN": "tok", "JAM_AGENT_SOCKET": sock}
	sess := connectMCP(t, func(k string) string { return env[k] })
	res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{Name: "turn_end", Arguments: map[string]any{"commit": false, "next": "end", "reason": "done", "no_reply": true}})
	if err != nil || res.IsError {
		t.Fatalf("turn_end: %v %+v", err, res)
	}
	if got["commit"] != false || got["next"] != "end" || got["reason"] != "done" || got["no_reply"] != true {
		t.Fatalf("socket got %v", got)
	}

	env["JAM_AGENT_SOCKET"] = filepath.Join(dir, "none.sock")
	sess = connectMCP(t, func(k string) string { return env[k] })
	res, err = sess.CallTool(context.Background(), &mcp.CallToolParams{Name: "turn_end", Arguments: map[string]any{}})
	if err != nil || !res.IsError || !strings.Contains(fmt.Sprint(res.Content[0]), "upgrade the studio") {
		t.Fatalf("no socket: %v %+v", err, res)
	}
}

func TestMCPKeepToolsForwardToAgentSocket(t *testing.T) {
	dir, err := os.MkdirTemp("", "as")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "a.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path)
		switch r.Method {
		case http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"name":"preview","command":"serve","pid":42,"log":"/agent-data/keep/preview.log"}`)
		case http.MethodGet:
			_, _ = io.WriteString(w, `[{"name":"preview","command":"serve","pid":42}]`)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})}
	go srv.Serve(ln)
	defer srv.Close()
	env := map[string]string{"JAM_RUNTIME_ADDR": "http://127.0.0.1:1", "JAM_IDENTITY_TOKEN": "tok", "JAM_AGENT_SOCKET": sock}
	sess := connectMCP(t, func(k string) string { return env[k] })
	for _, call := range []*mcp.CallToolParams{
		{Name: "keep_start", Arguments: map[string]any{"name": "preview", "command": "serve"}},
		{Name: "keep_list", Arguments: map[string]any{}},
		{Name: "keep_stop", Arguments: map[string]any{"name": "preview"}},
	} {
		res, err := sess.CallTool(context.Background(), call)
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %+v", call.Name, err, res)
		}
	}
	if strings.Join(seen, ",") != "POST /keeps,GET /keeps,DELETE /keeps/preview" {
		t.Fatalf("socket saw %v", seen)
	}
}

// fakeAgentSocket serves the agent socket's turn routes at a fresh path: GET
// /turn answers state, and every POST /turn/sent body is recorded.
func fakeAgentSocket(t *testing.T, state string) (sock string, sent func() []string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "as")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock = filepath.Join(dir, "a.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []string
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /turn":
			_, _ = io.WriteString(w, state)
		case "POST /turn/sent":
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			got = append(got, strings.TrimSpace(string(b)))
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("socket got %s %s", r.Method, r.URL.Path)
		}
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return sock, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), got...)
	}
}

// A send, an ask or a whiteboard with no to goes where the turn's last send
// went; a turn's first one needs one. send, ask and report tell the agent socket the turn sent.
func TestMCPSendDefaultsToTurnsLastSend(t *testing.T) {
	fh := &fakeJam{}
	var backendPosts func(path, body string)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/squawks" {
			fh.handler()(w, r)
			return
		}
		b, _ := io.ReadAll(r.Body)
		if backendPosts != nil {
			backendPosts(r.URL.Path, string(b))
		}
		_, _ = io.WriteString(w, `{}`) // ask, report, board_create
	}))
	defer backend.Close()
	sock, sent := fakeAgentSocket(t, `{"structured":true,"last_to":"user:ann"}`)
	env := map[string]string{"JAM_RUNTIME_ADDR": backend.URL, "JAM_IDENTITY_TOKEN": "tok", "JAM_AGENT_SOCKET": sock}
	sess := connectMCP(t, func(k string) string { return env[k] })
	ctx := context.Background()
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: "send", Arguments: map[string]any{"text": "more"}})
	if err != nil || res.IsError {
		t.Fatalf("send: %v %+v", err, res)
	}
	if fh.gotBody["to"] != "user:ann" {
		t.Fatalf("Jam saw %v, want to user:ann", fh.gotBody)
	}
	posted := map[string]string{}
	backendPosts = func(path, body string) { posted[path] = body }
	ask := &mcp.CallToolParams{Name: "ask", Arguments: map[string]any{"question": "ok?", "options": []map[string]any{{"id": "y", "label": "yes"}, {"id": "n", "label": "no"}}}}
	board := &mcp.CallToolParams{Name: "board_create", Arguments: map[string]any{"title": "Plan"}}
	for _, call := range []*mcp.CallToolParams{
		ask,
		{Name: "report", Arguments: map[string]any{"state": "in-progress", "summary": "going"}},
		board,
	} {
		if res, err := sess.CallTool(ctx, call); err != nil || res.IsError {
			t.Fatalf("%s: %v %+v", call.Name, err, res)
		}
	}
	for _, path := range []string{"/squawks/ask", "/squawks/boards"} {
		if !strings.Contains(posted[path], `"to":"user:ann"`) {
			t.Fatalf("Jam saw %s %q, want to user:ann (the turn's last send)", path, posted[path])
		}
	}
	want := []string{`{"tool":"send","to":"user:ann"}`, `{"tool":"ask"}`, `{"tool":"report"}`}
	if got := sent(); !slices.Equal(got, want) {
		t.Fatalf("socket heard %q, want %q", got, want)
	}

	sock, sent = fakeAgentSocket(t, `{"structured":true}`)
	env["JAM_AGENT_SOCKET"] = sock
	fh.gotBody = nil
	sess = connectMCP(t, func(k string) string { return env[k] })
	res, err = sess.CallTool(ctx, &mcp.CallToolParams{Name: "send", Arguments: map[string]any{"text": "hi"}})
	if err != nil || !res.IsError || !strings.Contains(fmt.Sprint(res.Content[0]), "needs a `to`") || fh.gotBody != nil || len(sent()) != 0 {
		t.Fatalf("first send without to: %v %+v (Jam saw %v)", err, res, fh.gotBody)
	}
	clear(posted)
	for _, call := range []*mcp.CallToolParams{ask, board} {
		res, err := sess.CallTool(ctx, call)
		if err != nil || !res.IsError || !strings.Contains(fmt.Sprint(res.Content[0]), call.Name+" needs a `to`") {
			t.Fatalf("first %s without to: %v %+v", call.Name, err, res)
		}
	}
	if len(posted) != 0 || len(sent()) != 0 {
		t.Fatalf("a refused first post reached Jam (%v) or the socket (%v)", posted, sent())
	}
}

// Jam's 400 for a send with no to (the socket unreachable) reads as the
// same refusal.
func TestMCPSendWithoutToRefusedByJam(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "send needs a `to`", http.StatusBadRequest)
	}))
	defer backend.Close()
	env := map[string]string{"JAM_RUNTIME_ADDR": backend.URL, "JAM_IDENTITY_TOKEN": "tok"}
	sess := connectMCP(t, func(k string) string { return env[k] })
	res, err := sess.CallTool(context.Background(), &mcp.CallToolParams{Name: "send", Arguments: map[string]any{"text": "hi"}})
	if err != nil || !res.IsError || !strings.Contains(fmt.Sprint(res.Content[0]), "a turn's first send names its conversation") {
		t.Fatalf("%v %+v", err, res)
	}
}
