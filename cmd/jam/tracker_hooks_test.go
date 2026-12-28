package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/signal/webhook"
)

func sign(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return hex.EncodeToString(mac.Sum(nil))
}

// pubRecorder is a signal.Bus that records what is published and delivers
// nothing.
type pubRecorder struct {
	mu  sync.Mutex
	got []signal.Signal
}

func (b *pubRecorder) Publish(s signal.Signal) {
	b.mu.Lock()
	b.got = append(b.got, s)
	b.mu.Unlock()
}

func (*pubRecorder) Subscribe(signal.Filter) (<-chan signal.Signal, func()) {
	ch := make(chan signal.Signal)
	close(ch)
	return ch, func() {}
}

func (b *pubRecorder) published() []signal.Signal {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.got)
}

// Webhook bodies the reduction takes, and their headers.
const (
	ghBody = `{"action":"opened","number":7,"pull_request":{"number":7,"state":"open","updated_at":"2026-12-03T20:59:04Z","head":{"ref":"cov-1","sha":"abc"}},"repository":{"full_name":"acme/x"}}`
	glBody = `{"object_kind":"merge_request","project":{"path_with_namespace":"Acme/Ops/Board"},"object_attributes":{"iid":12,"state":"opened","action":"open","updated_at":"2026-12-03T20:59:04Z"}}`
)

func ghHeaders(secret, event, body string) map[string]string {
	return map[string]string{"X-GitHub-Event": event, "X-GitHub-Delivery": "gd-1", "X-Hub-Signature-256": "sha256=" + sign(secret, body)}
}

func glHeaders(token string) map[string]string {
	return map[string]string{"X-Gitlab-Event": "Merge Request Hook", "X-Gitlab-Event-UUID": "ge-1", "X-Gitlab-Token": token}
}

// hookFixture is serve's connection signals with a GitHub connection "gh"
// and a GitLab one "gl", both with webhooks, and "plain" and "gl-plain"
// (no webhook-cred), behind the admin handler; the admin handler answers
// 418. The route publishes to bus.
type hookFixture struct {
	signals    *connSignals
	bus        signal.Bus
	handler    http.Handler
	adminCalls int
}

func newHookFixture(bus signal.Bus) *hookFixture {
	f := &hookFixture{signals: newConnSignals(), bus: bus}
	conns := map[string]jam.Connection{
		"gh":       {ID: "con_gh", Kind: "github", Name: "gh", WebhookCred: "gh-hook"},
		"gl":       {ID: "con_gl", Kind: "gitlab", Name: "gl", WebhookCred: "gl-hook"},
		"plain":    {ID: "con_plain", Kind: "github", Name: "plain"},
		"gl-plain": {ID: "con_gl_plain", Kind: "gitlab", Name: "gl-plain"},
	}
	for name, c := range conns {
		if c.WebhookCred != "" {
			if err := f.signals.setWebhook(c.ID, c.Kind, []byte(name+"-secret")); err != nil {
				panic(err)
			}
		}
	}
	names := func(name string) (ident.ID, bool) {
		c, ok := conns[name]
		return c.ID, ok
	}
	admin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.adminCalls++
		w.WriteHeader(http.StatusTeapot)
	})
	f.handler = withTrackerHooks(admin, trackerHooks(f.signals, names, bus, "local", slog.New(slog.DiscardHandler)))
	return f
}

func (f *hookFixture) post(path, body string, h map[string]string) int {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	for k, v := range h {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	return w.Code
}

// memBuses numbers the in-memory buses the tests open: a mem:// topic
// lives for the process, so each needs a name of its own.
var memBuses atomic.Int32

// memBus opens an in-memory bus of its own for t.
func memBus(t *testing.T) *signal.PubSub {
	t.Helper()
	url := fmt.Sprintf("mem://test-signals-%d", memBuses.Add(1))
	b, err := signal.Open(t.Context(), url, url, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b
}

// healthy waits until conn's signals are healthy.
func (f *hookFixture) healthy(t *testing.T, conn string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !f.signals.health.Healthy(conn, 10*time.Minute) {
		if time.Now().After(deadline) {
			t.Fatalf("a signal on %s left it not healthy", conn)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A verified webhook on Jam's own route is published to the bus, with this
// Jam's origin, and the connection signals' subscription records its
// connection's health.
func TestTrackerHooksPublishToTheBus(t *testing.T) {
	bus := memBus(t)
	f := newHookFixture(bus)
	f.signals.follow(t.Context(), bus)
	seen, cancel := bus.Subscribe(codeHostSignals)
	defer cancel()
	next := func() signal.Signal {
		t.Helper()
		select {
		case s := <-seen:
			return s
		case <-time.After(5 * time.Second):
			t.Fatal("no signal published")
		}
		return signal.Signal{}
	}

	if c := f.post("/hooks/tracker/gh", ghBody, ghHeaders("gh-secret", "pull_request", ghBody)); c != http.StatusOK {
		t.Fatalf("signed GitHub webhook: %d, want 200", c)
	}
	s := next()
	if s.Source != signal.SourceGitHub || s.Connection != "gh" || s.Origin != "local" || s.GitHub == nil || s.GitHub.Repo != "acme/x" || s.GitHub.Number != 7 {
		t.Errorf("GitHub signal = %+v", s)
	}
	f.healthy(t, "gh")

	if c := f.post("/hooks/tracker/gl", glBody, glHeaders("gl-secret")); c != http.StatusOK {
		t.Fatalf("GitLab webhook with its token: %d, want 200", c)
	}
	s = next()
	if s.Source != signal.SourceGitLab || s.Connection != "gl" || s.Origin != "local" || s.ID != "gitlab:ge-1" || s.GitLab == nil || s.GitLab.MR != "acme/ops/board!12" {
		t.Errorf("GitLab signal = %+v", s)
	}
	f.healthy(t, "gl")
	if f.signals.health.Healthy("plain", 10*time.Minute) {
		t.Error("another connection is healthy")
	}
	if f.adminCalls != 0 {
		t.Errorf("the admin handler served %d webhook(s)", f.adminCalls)
	}
}

// A signal from elsewhere on the bus (the hub's receiver) records its
// connection's health just as one from the route does: the connection
// signals follow the bus, not the route.
func TestConnSignalsFollowTheBus(t *testing.T) {
	bus := memBus(t)
	f := newHookFixture(bus)
	f.signals.follow(t.Context(), bus)
	bus.Publish(signal.Signal{V: signal.Version, ID: "intercom:x", At: time.Now(), Source: signal.SourceIntercom, Intercom: &signal.Intercom{Channel: "chn_x", Message: "sqk_x"}})
	bus.Publish(signal.Signal{V: signal.Version, ID: "github:x", At: time.Now(), Source: signal.SourceGitHub, Connection: "plain", GitHub: &signal.GitHub{Repo: "acme/x", Event: "push"}})
	f.healthy(t, "plain")
	if f.signals.health.Healthy("gh", 10*time.Minute) {
		t.Error("another connection is healthy")
	}
}

func TestTrackerHooksRefused(t *testing.T) {
	body := ghBody
	for _, tc := range []struct {
		name, path string
		header     map[string]string
		want       int
	}{
		{"missing GitHub signature", "/hooks/tracker/gh", map[string]string{"X-GitHub-Event": "pull_request", "X-GitHub-Delivery": "gd-1"}, http.StatusUnauthorized},
		{"GitHub signature without sha256=", "/hooks/tracker/gh", map[string]string{"X-GitHub-Event": "pull_request", "X-GitHub-Delivery": "gd-1", "X-Hub-Signature-256": sign("gh-secret", body)}, http.StatusUnauthorized},
		{"non-hex GitHub signature", "/hooks/tracker/gh", map[string]string{"X-GitHub-Event": "pull_request", "X-GitHub-Delivery": "gd-1", "X-Hub-Signature-256": "sha256=zz"}, http.StatusUnauthorized},
		{"bad GitHub signature", "/hooks/tracker/gh", ghHeaders("gl-secret", "pull_request", body), http.StatusUnauthorized},
		{"GitLab's token on GitHub", "/hooks/tracker/gh", glHeaders("gh-secret"), http.StatusUnauthorized},
		{"missing GitLab token", "/hooks/tracker/gl", map[string]string{"X-Gitlab-Event": "Merge Request Hook", "X-Gitlab-Event-UUID": "ge-1"}, http.StatusUnauthorized},
		{"wrong GitLab token", "/hooks/tracker/gl", glHeaders("gh-secret"), http.StatusUnauthorized},
		{"GitHub's signature on GitLab", "/hooks/tracker/gl", ghHeaders("gl-secret", "pull_request", body), http.StatusUnauthorized},
		{"GitLab without a webhook-cred", "/hooks/tracker/gl-plain", glHeaders("gl-plain-secret"), http.StatusNotFound},
		{"unknown connection", "/hooks/tracker/nope", ghHeaders("gh-secret", "pull_request", body), http.StatusNotFound},
		{"no webhook-cred", "/hooks/tracker/plain", ghHeaders("plain-secret", "pull_request", body), http.StatusNotFound},
		{"no connection", "/hooks/tracker/", nil, http.StatusNotFound},
		{"nested path", "/hooks/tracker/gh/x", ghHeaders("gh-secret", "pull_request", body), http.StatusNotFound},
		{"verified, not JSON", "/hooks/tracker/gh", ghHeaders("gh-secret", "pull_request", "{"), http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bus := &pubRecorder{}
			f := newHookFixture(bus)
			b := body
			if tc.want == http.StatusBadRequest {
				b = "{"
			}
			if c := f.post(tc.path, b, tc.header); c != tc.want {
				t.Errorf("status %d, want %d", c, tc.want)
			}
			if got := bus.published(); len(got) != 0 {
				t.Errorf("a refused webhook published %+v", got)
			}
		})
	}
}

// A verified webhook that names nothing to publish (GitHub's ping) is
// answered 200 and publishes nothing.
func TestTrackerHooksNothingToPublish(t *testing.T) {
	bus := &pubRecorder{}
	f := newHookFixture(bus)
	ping := `{"zen":"Keep it logically awesome."}`
	issue := `{"action":"opened","issue":{"number":7},"repository":{"full_name":"acme/x"}}`
	glIssue := `{"object_kind":"issue","project":{"path_with_namespace":"acme/board"},"object_attributes":{"iid":12,"action":"open"}}`
	for name, c := range map[string]struct {
		path, body string
		h          map[string]string
	}{
		"ping":         {"/hooks/tracker/gh", ping, ghHeaders("gh-secret", "ping", ping)},
		"github issue": {"/hooks/tracker/gh", issue, ghHeaders("gh-secret", "issues", issue)},
		"gitlab issue": {"/hooks/tracker/gl", glIssue, map[string]string{"X-Gitlab-Event": "Issue Hook", "X-Gitlab-Event-UUID": "ge-1", "X-Gitlab-Token": "gl-secret"}},
	} {
		if code := f.post(c.path, c.body, c.h); code != http.StatusOK {
			t.Fatalf("%s: %d, want 200", name, code)
		}
	}
	if got := bus.published(); len(got) != 0 {
		t.Errorf("published %+v", got)
	}
}

func TestTrackerHooksBodyCap(t *testing.T) {
	bus := &pubRecorder{}
	f := newHookFixture(bus)
	body := strings.Repeat("x", webhook.MaxBody+1)
	if c := f.post("/hooks/tracker/gh", body, ghHeaders("gh-secret", "pull_request", body)); c != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize body: %d, want 413", c)
	}
	if got := bus.published(); len(got) != 0 {
		t.Error("an oversize body published a signal")
	}
}

func TestTrackerHooksOnlyPOST(t *testing.T) {
	f := newHookFixture(&pubRecorder{})
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/hooks/tracker/gh", nil))
	if w.Code != http.StatusTeapot || f.adminCalls != 1 {
		t.Errorf("GET went to the hooks (status %d, admin calls %d)", w.Code, f.adminCalls)
	}
}

// setWebhook holds only a github or gitlab connection's non-empty secret.
func TestSetWebhookRefusesAnEmptySecret(t *testing.T) {
	l := newConnSignals()
	if err := l.setWebhook("con_1", "github", nil); err == nil {
		t.Fatal("an empty secret was accepted")
	}
	if _, ok := l.webhook("con_1"); ok {
		t.Error("a refused secret is held")
	}
	for _, kind := range []string{"discord", "linear"} {
		if err := l.setWebhook("con_1", kind, []byte("s")); err == nil {
			t.Errorf("a %s connection's webhook was accepted", kind)
		}
	}
	if err := l.setWebhook("con_2", "gitlab", []byte("s")); err != nil {
		t.Errorf("a gitlab connection's webhook: %v", err)
	}
	if h, ok := l.webhook("con_2"); !ok || h.kind != signal.SourceGitLab || string(h.secret) != "s" {
		t.Errorf("con_2's webhook = %+v, %v", h, ok)
	}
}

// A connection's webhooks are healthy with a signal on it within the
// backstop; else off when nothing can deliver one, and not heard from when
// its webhook-cred or a hub can.
func TestConnSignalsWebhooks(t *testing.T) {
	l := newConnSignals()
	l.backstop = 10 * time.Minute
	plain, withCred := jam.Connection{Name: "plain"}, jam.Connection{Name: "gh", WebhookCred: "gh-hook"}
	if got := l.webhooks(plain); got != jam.WebhooksOff {
		t.Errorf("no cred, no hub = %q", got)
	}
	if got := l.webhooks(withCred); got != jam.WebhooksNotHeardFrom {
		t.Errorf("a cred = %q", got)
	}
	l.hub = true
	if got := l.webhooks(plain); got != jam.WebhooksNotHeardFrom {
		t.Errorf("a hub = %q", got)
	}
	l.health.Observe(signal.Signal{V: signal.Version, ID: "github:x", At: time.Now(), Source: signal.SourceGitHub, Connection: "plain", GitHub: &signal.GitHub{Repo: "acme/x", Event: "push"}})
	if got := l.webhooks(plain); got != jam.WebhooksHealthy {
		t.Errorf("after a signal = %q", got)
	}
}
