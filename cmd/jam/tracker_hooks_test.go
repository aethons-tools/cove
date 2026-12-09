package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/dispatcher"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/signal/webhook"
)

// kickCounter is a poller that counts its kicks; safe for concurrent use.
type kickCounter struct{ kicks atomic.Int32 }

func (k *kickCounter) Kick() { k.kicks.Add(1) }

func (k *kickCounter) n() int { return int(k.kicks.Load()) }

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
	linBody = `{"action":"update","type":"Issue","createdAt":"2026-12-03T20:59:04Z","data":{"identifier":"COV-474","team":{"key":"COV"},"state":{"name":"Todo"}}}`
	ghBody  = `{"action":"opened","issue":{"number":7,"updated_at":"2026-12-03T20:59:04Z"},"repository":{"full_name":"acme/x"}}`
	glBody  = `{"object_kind":"issue","project":{"path_with_namespace":"Acme/Ops/Board"},"object_attributes":{"iid":12,"state":"opened","action":"open","updated_at":"2026-12-03T20:59:04Z"}}`
)

func linHeaders(secret, body string) map[string]string {
	return map[string]string{"Linear-Delivery": "ld-1", "Linear-Signature": sign(secret, body)}
}

func ghHeaders(secret, event, body string) map[string]string {
	return map[string]string{"X-GitHub-Event": event, "X-GitHub-Delivery": "gd-1", "X-Hub-Signature-256": "sha256=" + sign(secret, body)}
}

func glHeaders(token string) map[string]string {
	return map[string]string{"X-Gitlab-Event": "Issue Hook", "X-Gitlab-Event-UUID": "ge-1", "X-Gitlab-Token": token}
}

// hookFixture is a lookup with a Linear connection "lin", a GitHub one "gh"
// and a GitLab one "gl" (all with webhooks, a project each, and a
// Requisitioner and a relay on each), and "plain" and "gl-plain" (no
// webhook-cred, one project each), behind the admin
// handler; the admin handler answers 418. The route publishes to bus.
type hookFixture struct {
	lookup     *trackerLookup
	kicks      map[string][2]*kickCounter // by connection: its Requisitioner and its relay
	bus        signal.Bus
	handler    http.Handler
	adminCalls int
}

func newHookFixture(bus signal.Bus) *hookFixture {
	f := &hookFixture{lookup: newTrackerLookup(nil, 10*time.Minute), kicks: map[string][2]*kickCounter{}, bus: bus}
	conns := map[string]jam.Connection{
		"lin":      {ID: "con_lin", Kind: "linear", Name: "lin", WebhookCred: "lin-hook"},
		"gh":       {ID: "con_gh", Kind: "github", Name: "gh", WebhookCred: "gh-hook"},
		"gl":       {ID: "con_gl", Kind: "gitlab", Name: "gl", WebhookCred: "gl-hook"},
		"plain":    {ID: "con_plain", Kind: "linear", Name: "plain"},
		"gl-plain": {ID: "con_gl_plain", Kind: "gitlab", Name: "gl-plain"},
	}
	for name, c := range conns {
		k := [2]*kickCounter{{}, {}}
		f.kicks[name] = k
		f.lookup.set(projectTracker{project: "pid_" + name, conn: c})
		f.lookup.addPoller("pid_"+name, k[0])
		f.lookup.addPoller("pid_"+name, k[1])
		if c.WebhookCred != "" {
			if err := f.lookup.setWebhook(c.ID, c.Kind, []byte(name+"-secret")); err != nil {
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
	f.handler = withTrackerHooks(admin, trackerHooks(f.lookup, names, bus, "local", slog.New(slog.DiscardHandler)))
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

// kicked is each connection's kicks: its Requisitioner's and its relay's.
func (f *hookFixture) kicked() map[string][2]int {
	out := map[string][2]int{}
	for name, k := range f.kicks {
		out[name] = [2]int{k[0].n(), k[1].n()}
	}
	return out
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

// A verified webhook on Jam's own route is published to the bus, and the
// lookup's subscription nudges the Requisitioner and the relay on its
// connection, and only those.
func TestTrackerHooksNudgeThroughTheBus(t *testing.T) {
	bus := memBus(t)
	f := newHookFixture(bus)
	f.lookup.follow(t.Context(), bus)
	seen, cancel := bus.Subscribe(trackerSignals)
	defer cancel()
	waitKicks := func(when string, want map[string][2]int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !reflect.DeepEqual(f.kicked(), want) {
			if time.Now().After(deadline) {
				t.Fatalf("%s: kicks %v, want %v", when, f.kicked(), want)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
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

	if c := f.post("/hooks/tracker/lin", linBody, linHeaders("lin-secret", linBody)); c != http.StatusOK {
		t.Fatalf("signed Linear webhook: %d, want 200", c)
	}
	s := next()
	if s.Source != signal.SourceLinear || s.Connection != "lin" || s.Origin != "local" || s.ID != "linear:ld-1" || s.Linear == nil || s.Linear.Issue != "COV-474" {
		t.Errorf("Linear signal = %+v", s)
	}
	waitKicks("after Linear", map[string][2]int{"lin": {1, 1}, "gh": {0, 0}, "gl": {0, 0}, "plain": {0, 0}, "gl-plain": {0, 0}})

	if c := f.post("/hooks/tracker/gh", ghBody, ghHeaders("gh-secret", "issues", ghBody)); c != http.StatusOK {
		t.Fatalf("signed GitHub webhook: %d, want 200", c)
	}
	s = next()
	if s.Source != signal.SourceGitHub || s.Connection != "gh" || s.Origin != "local" || s.GitHub == nil || s.GitHub.Repo != "acme/x" || s.GitHub.Number != 7 {
		t.Errorf("GitHub signal = %+v", s)
	}
	waitKicks("after GitHub", map[string][2]int{"lin": {1, 1}, "gh": {1, 1}, "gl": {0, 0}, "plain": {0, 0}, "gl-plain": {0, 0}})
	if f.lookup.webhooks(jam.Connection{Name: "gh", WebhookCred: "gh-hook"}) != jam.WebhooksHealthy {
		t.Error("a signal on gh left it not healthy")
	}

	if c := f.post("/hooks/tracker/gl", glBody, glHeaders("gl-secret")); c != http.StatusOK {
		t.Fatalf("GitLab webhook with its token: %d, want 200", c)
	}
	s = next()
	if s.Source != signal.SourceGitLab || s.Connection != "gl" || s.Origin != "local" || s.ID != "gitlab:ge-1" || s.GitLab == nil || s.GitLab.Issue != "acme/ops/board#12" {
		t.Errorf("GitLab signal = %+v", s)
	}
	waitKicks("after GitLab", map[string][2]int{"lin": {1, 1}, "gh": {1, 1}, "gl": {1, 1}, "plain": {0, 0}, "gl-plain": {0, 0}})
	if f.adminCalls != 0 {
		t.Errorf("the admin handler served %d webhook(s)", f.adminCalls)
	}
}

// A signal from elsewhere on the bus (the hub's receiver) nudges just as one
// from the route does: the lookup follows the bus, not the route.
func TestTrackerLookupFollowsTheBus(t *testing.T) {
	bus := memBus(t)
	f := newHookFixture(bus)
	f.lookup.follow(t.Context(), bus)
	bus.Publish(signal.Signal{V: signal.Version, ID: "linear:x", At: time.Now(), Source: signal.SourceLinear, Connection: "plain", Linear: &signal.Linear{Type: "Issue"}})
	bus.Publish(signal.Signal{V: signal.Version, ID: "intercom:x", At: time.Now(), Source: signal.SourceIntercom, Intercom: &signal.Intercom{Channel: "chn_x", Message: "sqk_x"}})
	deadline := time.Now().Add(5 * time.Second)
	for f.kicks["plain"][0].n() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("a linear signal on plain didn't nudge it")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := f.kicked(); got["lin"] != [2]int{} || got["gh"] != [2]int{} {
		t.Errorf("kicks %v: another connection was nudged", got)
	}
}

func TestTrackerHooksRefused(t *testing.T) {
	body := linBody
	for _, tc := range []struct {
		name, path string
		header     map[string]string
		want       int
	}{
		{"missing Linear signature", "/hooks/tracker/lin", nil, http.StatusUnauthorized},
		{"bad Linear signature", "/hooks/tracker/lin", linHeaders("wrong", body), http.StatusUnauthorized},
		{"non-hex Linear signature", "/hooks/tracker/lin", map[string]string{"Linear-Delivery": "ld-1", "Linear-Signature": "zz"}, http.StatusUnauthorized},
		{"GitHub's header on Linear", "/hooks/tracker/lin", ghHeaders("lin-secret", "issues", body), http.StatusUnauthorized},
		{"missing GitHub signature", "/hooks/tracker/gh", map[string]string{"X-GitHub-Event": "issues", "X-GitHub-Delivery": "gd-1"}, http.StatusUnauthorized},
		{"GitHub signature without sha256=", "/hooks/tracker/gh", map[string]string{"X-GitHub-Event": "issues", "X-GitHub-Delivery": "gd-1", "X-Hub-Signature-256": sign("gh-secret", body)}, http.StatusUnauthorized},
		{"bad GitHub signature", "/hooks/tracker/gh", ghHeaders("lin-secret", "issues", body), http.StatusUnauthorized},
		{"missing GitLab token", "/hooks/tracker/gl", map[string]string{"X-Gitlab-Event": "Issue Hook", "X-Gitlab-Event-UUID": "ge-1"}, http.StatusUnauthorized},
		{"wrong GitLab token", "/hooks/tracker/gl", glHeaders("gh-secret"), http.StatusUnauthorized},
		{"GitHub's signature on GitLab", "/hooks/tracker/gl", ghHeaders("gl-secret", "issues", body), http.StatusUnauthorized},
		{"GitLab without a webhook-cred", "/hooks/tracker/gl-plain", glHeaders("gl-plain-secret"), http.StatusNotFound},
		{"unknown connection", "/hooks/tracker/nope", linHeaders("lin-secret", body), http.StatusNotFound},
		{"no webhook-cred", "/hooks/tracker/plain", linHeaders("plain-secret", body), http.StatusNotFound},
		{"no connection", "/hooks/tracker/", nil, http.StatusNotFound},
		{"nested path", "/hooks/tracker/lin/x", linHeaders("lin-secret", body), http.StatusNotFound},
		{"verified, not JSON", "/hooks/tracker/lin", linHeaders("lin-secret", "{"), http.StatusBadRequest},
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

// A verified webhook that names nothing a block holds (GitHub's ping) is
// answered 200 and publishes nothing.
func TestTrackerHooksNothingToPublish(t *testing.T) {
	bus := &pubRecorder{}
	f := newHookFixture(bus)
	body := `{"zen":"Keep it logically awesome."}`
	if c := f.post("/hooks/tracker/gh", body, ghHeaders("gh-secret", "ping", body)); c != http.StatusOK {
		t.Fatalf("ping: %d, want 200", c)
	}
	if got := bus.published(); len(got) != 0 {
		t.Errorf("a ping published %+v", got)
	}
}

func TestTrackerHooksBodyCap(t *testing.T) {
	bus := &pubRecorder{}
	f := newHookFixture(bus)
	body := strings.Repeat("x", webhook.MaxBody+1)
	if c := f.post("/hooks/tracker/lin", body, linHeaders("lin-secret", body)); c != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize body: %d, want 413", c)
	}
	if got := bus.published(); len(got) != 0 {
		t.Error("an oversize body published a signal")
	}
}

func TestTrackerHooksOnlyPOST(t *testing.T) {
	f := newHookFixture(&pubRecorder{})
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/hooks/tracker/lin", nil))
	if w.Code != http.StatusTeapot || f.adminCalls != 1 {
		t.Errorf("GET went to the hooks (status %d, admin calls %d)", w.Code, f.adminCalls)
	}
}

// linearSignal is a linear signal on connection conn.
func linearSignal(conn string) signal.Signal {
	return signal.Signal{V: signal.Version, ID: "linear:" + conn, Source: signal.SourceLinear, Connection: conn, Linear: &signal.Linear{Type: "Issue"}}
}

func TestWebhookHealthSwitchesTheInterval(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	l := newTrackerLookup(nil, 10*time.Minute)
	l.now = func() time.Time { return now }
	hooked := jam.Connection{ID: "con_1", Name: "hooked", Kind: "linear", WebhookCred: "hook"}
	l.set(projectTracker{project: "pid_a", conn: hooked, config: jam.ProjectRequisitioner{PollInterval: time.Minute}})
	l.set(projectTracker{project: "pid_b", conn: hooked})
	l.set(projectTracker{project: "pid_off", conn: jam.Connection{ID: "con_2", Name: "plain"}, config: jam.ProjectRequisitioner{PollInterval: time.Minute}})

	check := func(when string, a, b time.Duration, state string) {
		t.Helper()
		if got := l.interval("pid_a"); got != a {
			t.Errorf("%s: pid_a interval %v, want %v", when, got, a)
		}
		if got := l.interval("pid_b"); got != b {
			t.Errorf("%s: pid_b interval %v, want %v", when, got, b)
		}
		if got := l.interval("pid_off"); got != time.Minute {
			t.Errorf("%s: pid_off interval %v, want 1m", when, got)
		}
		st, _ := l.status(context.Background(), "pid_a")
		if st.Status.Webhooks != state || st.Status.PollInterval != a {
			t.Errorf("%s: status %+v, want webhooks %q at %v", when, st.Status, state, a)
		}
		if st, _ := l.status(context.Background(), "pid_off"); st.Status.Webhooks != jam.WebhooksOff {
			t.Errorf("%s: pid_off webhooks %q, want off", when, st.Status.Webhooks)
		}
	}
	check("before any signal", time.Minute, jam.DefaultRequisitionerPoll, jam.WebhooksNotHeardFrom)

	l.health.Observe(linearSignal("hooked"))
	if n := l.nudge("hooked"); n != 2 {
		t.Errorf("nudge reached %d projects, want 2", n)
	}
	check("just heard", 10*time.Minute, 10*time.Minute, jam.WebhooksHealthy)

	now = now.Add(10 * time.Minute)
	check("at the backstop", 10*time.Minute, 10*time.Minute, jam.WebhooksHealthy)

	now = now.Add(time.Second)
	check("signals stopped", time.Minute, jam.DefaultRequisitionerPoll, jam.WebhooksNotHeardFrom)

	l.health.Observe(linearSignal("hooked"))
	check("heard again", 10*time.Minute, 10*time.Minute, jam.WebhooksHealthy)
	if l.interval("pid_x") != 0 {
		t.Error("interval of a project without a tracker")
	}
}

// A connection's webhooks are off only when nothing can deliver them: no
// webhook-cred and no Google Cloud hub.
func TestWebhooksOffOrNotHeardFrom(t *testing.T) {
	for _, tc := range []struct {
		name string
		cred string
		hub  bool
		want string
	}{
		{"no webhook-cred, no hub", "", false, jam.WebhooksOff},
		{"webhook-cred, no hub", "hook", false, jam.WebhooksNotHeardFrom},
		{"no webhook-cred, a hub", "", true, jam.WebhooksNotHeardFrom},
		{"webhook-cred and a hub", "hook", true, jam.WebhooksNotHeardFrom},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newTrackerLookup(nil, 10*time.Minute)
			l.hub = tc.hub
			c := jam.Connection{ID: "con_1", Name: "c", WebhookCred: tc.cred}
			if got := l.webhooks(c); got != tc.want {
				t.Errorf("webhooks = %q, want %q", got, tc.want)
			}
			if tc.want == jam.WebhooksNotHeardFrom {
				l.health.Observe(linearSignal("c"))
				if got := l.webhooks(c); got != jam.WebhooksHealthy {
					t.Errorf("after a signal: webhooks = %q, want healthy", got)
				}
			}
		})
	}
}

// readyCounter is a dispatcher.Tracker with no ready tickets that counts
// its polls.
type readyCounter struct {
	mu    sync.Mutex
	polls int
}

func (r *readyCounter) ListReady(context.Context) ([]scheduler.Issue, error) {
	r.mu.Lock()
	r.polls++
	r.mu.Unlock()
	return nil, nil
}
func (*readyCounter) Comments(context.Context, string) ([]scheduler.Comment, error) { return nil, nil }
func (*readyCounter) Transition(context.Context, string, scheduler.Role) error      { return nil }
func (*readyCounter) PostComment(context.Context, string, string) error             { return nil }

func (r *readyCounter) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.polls
}

// chanBus is a signal.Bus whose one subscriber reads ch.
type chanBus <-chan signal.Signal

func (chanBus) Publish(signal.Signal) {}
func (b chanBus) Subscribe(signal.Filter) (<-chan signal.Signal, func()) {
	return b, func() {}
}

// A Requisitioner polls at once on a signal, every backstop while its
// connection is healthy, and at its poll-interval again once signals stop.
func TestRequisitionerBackstopPoll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newTrackerLookup(nil, 10*time.Minute) // time.Now: the bubble's fake clock
		l.set(projectTracker{project: "pid_a", conn: jam.Connection{ID: "con_1", Name: "c1", WebhookCred: "hook"}, config: jam.ProjectRequisitioner{PollInterval: time.Minute}})
		signals := make(chan signal.Signal)
		l.follow(t.Context(), chanBus(signals))
		tr := &readyCounter{}
		d := dispatcher.New(tr, nil, nil, nil, dispatcher.Config{PollInterval: time.Minute, Interval: func() time.Duration { return l.interval("pid_a") }}, nil)
		l.addPoller("pid_a", d)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go d.Run(ctx)

		step := func(d time.Duration, want int, when string) {
			t.Helper()
			time.Sleep(d)
			synctest.Wait()
			if n := tr.count(); n != want {
				t.Fatalf("%s: %d polls, want %d", when, n, want)
			}
		}
		step(0, 1, "at start")
		step(time.Minute, 2, "after the poll-interval")
		signals <- linearSignal("c1")
		step(0, 3, "on a signal")
		step(9*time.Minute, 3, "9m into the backstop")
		step(time.Minute, 4, "after the backstop")
		// At that poll the signal is exactly backstop old, still within it
		// (signal.Health): one more backstop.
		step(9*time.Minute, 4, "9m into the second backstop")
		step(time.Minute, 5, "after the second backstop")
		step(time.Minute, 6, "a poll-interval after signals stopped")
	})
}

func TestSetWebhookRefusesAnEmptySecret(t *testing.T) {
	l := newTrackerLookup(nil, 10*time.Minute)
	if err := l.setWebhook("con_1", "linear", nil); err == nil {
		t.Fatal("an empty secret was accepted")
	}
	if _, ok := l.webhook("con_1"); ok {
		t.Error("a refused secret is held")
	}
	if err := l.setWebhook("con_1", "discord", []byte("s")); err == nil {
		t.Error("a discord connection's webhook was accepted")
	}
	if err := l.setWebhook("con_2", "gitlab", []byte("s")); err != nil {
		t.Errorf("a gitlab connection's webhook: %v", err)
	}
}

// The tracker relay on a connection reads its comment feed every backstop
// while the connection's signals are healthy, else at its own interval.
func TestRelayIntervalFollowsHealth(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	l := newTrackerLookup(nil, 10*time.Minute)
	l.now = func() time.Time { return now }
	if got := l.relayInterval("hooked"); got != 0 {
		t.Fatalf("before any signal: %v, want 0 (the relay's own)", got)
	}
	l.health.Observe(linearSignal("hooked"))
	if got := l.relayInterval("hooked"); got != 10*time.Minute {
		t.Fatalf("healthy: %v, want the backstop", got)
	}
	if got := l.relayInterval("plain"); got != 0 {
		t.Fatalf("another connection: %v, want 0", got)
	}
	now = now.Add(10*time.Minute + time.Second)
	if got := l.relayInterval("hooked"); got != 0 {
		t.Fatalf("signals stopped: %v, want 0", got)
	}
}
