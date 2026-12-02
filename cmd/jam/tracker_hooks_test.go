package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/scheduler"
	"github.com/aethons-tools/cove/internal/dispatcher"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// kickCounter is a poller that counts its kicks.
type kickCounter struct{ kicks int }

func (k *kickCounter) Kick() { k.kicks++ }

func sign(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return hex.EncodeToString(mac.Sum(nil))
}

// hookFixture is a lookup with a Linear connection "lin" and a GitHub one
// "gh" (both with webhooks, a project each), and "plain" (no webhook-cred,
// one project), behind the admin handler; the admin handler answers 418.
type hookFixture struct {
	lookup         *trackerLookup
	lin, gh, plain *kickCounter
	handler        http.Handler
	adminCalls     int
}

func newHookFixture() *hookFixture {
	f := &hookFixture{lookup: newTrackerLookup(nil, 10*time.Minute), lin: &kickCounter{}, gh: &kickCounter{}, plain: &kickCounter{}}
	conns := map[string]jam.Connection{
		"lin":   {ID: "con_lin", Kind: "linear", Name: "lin", WebhookCred: "lin-hook"},
		"gh":    {ID: "con_gh", Kind: "github", Name: "gh", WebhookCred: "gh-hook"},
		"plain": {ID: "con_plain", Kind: "linear", Name: "plain"},
	}
	for name, k := range map[string]*kickCounter{"lin": f.lin, "gh": f.gh, "plain": f.plain} {
		c := conns[name]
		f.lookup.set(projectTracker{project: "pid_" + name, conn: c})
		f.lookup.addPoller("pid_"+name, k)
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
	f.handler = withTrackerHooks(admin, trackerHooks(f.lookup, names, slog.New(slog.DiscardHandler)))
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

func TestTrackerHooksSignedNudge(t *testing.T) {
	f := newHookFixture()
	body := `{"action":"update","type":"Issue"}`
	if c := f.post("/hooks/tracker/lin", body, map[string]string{"Linear-Signature": sign("lin-secret", body)}); c != http.StatusOK {
		t.Fatalf("signed Linear webhook: %d, want 200", c)
	}
	if f.lin.kicks != 1 || f.gh.kicks != 0 || f.plain.kicks != 0 {
		t.Fatalf("kicks after Linear = lin %d gh %d plain %d, want 1 0 0", f.lin.kicks, f.gh.kicks, f.plain.kicks)
	}
	if c := f.post("/hooks/tracker/gh", body, map[string]string{"X-Hub-Signature-256": "sha256=" + sign("gh-secret", body)}); c != http.StatusOK {
		t.Fatalf("signed GitHub webhook: %d, want 200", c)
	}
	if f.lin.kicks != 1 || f.gh.kicks != 1 || f.plain.kicks != 0 {
		t.Fatalf("kicks after GitHub = lin %d gh %d plain %d, want 1 1 0", f.lin.kicks, f.gh.kicks, f.plain.kicks)
	}
	if f.adminCalls != 0 {
		t.Errorf("the admin handler served %d webhook(s)", f.adminCalls)
	}
}

func TestTrackerHooksRefused(t *testing.T) {
	body := `{"action":"update"}`
	for _, tc := range []struct {
		name, path string
		header     map[string]string
		want       int
	}{
		{"missing Linear signature", "/hooks/tracker/lin", nil, http.StatusUnauthorized},
		{"bad Linear signature", "/hooks/tracker/lin", map[string]string{"Linear-Signature": sign("wrong", body)}, http.StatusUnauthorized},
		{"non-hex Linear signature", "/hooks/tracker/lin", map[string]string{"Linear-Signature": "zz"}, http.StatusUnauthorized},
		{"GitHub's header on Linear", "/hooks/tracker/lin", map[string]string{"X-Hub-Signature-256": "sha256=" + sign("lin-secret", body)}, http.StatusUnauthorized},
		{"missing GitHub signature", "/hooks/tracker/gh", nil, http.StatusUnauthorized},
		{"GitHub signature without sha256=", "/hooks/tracker/gh", map[string]string{"X-Hub-Signature-256": sign("gh-secret", body)}, http.StatusUnauthorized},
		{"bad GitHub signature", "/hooks/tracker/gh", map[string]string{"X-Hub-Signature-256": "sha256=" + sign("lin-secret", body)}, http.StatusUnauthorized},
		{"unknown connection", "/hooks/tracker/nope", map[string]string{"Linear-Signature": sign("lin-secret", body)}, http.StatusNotFound},
		{"no webhook-cred", "/hooks/tracker/plain", map[string]string{"Linear-Signature": sign("plain-secret", body)}, http.StatusNotFound},
		{"no connection", "/hooks/tracker/", nil, http.StatusNotFound},
		{"nested path", "/hooks/tracker/lin/x", map[string]string{"Linear-Signature": sign("lin-secret", body)}, http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newHookFixture()
			if c := f.post(tc.path, body, tc.header); c != tc.want {
				t.Errorf("status %d, want %d", c, tc.want)
			}
			if f.lin.kicks+f.gh.kicks+f.plain.kicks != 0 {
				t.Errorf("a refused webhook kicked a poll")
			}
			if f.lookup.webhooks(jam.Connection{ID: "con_lin", WebhookCred: "x"}) != jam.WebhooksNotHeardFrom ||
				f.lookup.webhooks(jam.Connection{ID: "con_gh", WebhookCred: "x"}) != jam.WebhooksNotHeardFrom {
				t.Errorf("a refused webhook counted as heard from")
			}
		})
	}
}

func TestTrackerHooksBodyCap(t *testing.T) {
	f := newHookFixture()
	body := strings.Repeat("x", maxTrackerHookBody+1)
	if c := f.post("/hooks/tracker/lin", body, map[string]string{"Linear-Signature": sign("lin-secret", body)}); c != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize body: %d, want 413", c)
	}
	if f.lin.kicks != 0 {
		t.Error("an oversize body kicked a poll")
	}
}

func TestTrackerHooksOnlyPOST(t *testing.T) {
	f := newHookFixture()
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/hooks/tracker/lin", nil))
	if w.Code != http.StatusTeapot || f.adminCalls != 1 {
		t.Errorf("GET went to the hooks (status %d, admin calls %d)", w.Code, f.adminCalls)
	}
}

func TestWebhookHealthSwitchesTheInterval(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	l := newTrackerLookup(nil, 10*time.Minute)
	l.now = func() time.Time { return now }
	hooked := jam.Connection{ID: "con_1", Kind: "linear", WebhookCred: "hook"}
	l.set(projectTracker{project: "pid_a", conn: hooked, config: jam.ProjectRequisitioner{PollInterval: time.Minute}})
	l.set(projectTracker{project: "pid_b", conn: hooked})
	l.set(projectTracker{project: "pid_off", conn: jam.Connection{ID: "con_2"}, config: jam.ProjectRequisitioner{PollInterval: time.Minute}})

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
	check("before any webhook", time.Minute, jam.DefaultRequisitionerPoll, jam.WebhooksNotHeardFrom)

	if n := l.nudge("con_1"); n != 2 {
		t.Errorf("nudge reached %d projects, want 2", n)
	}
	check("just heard", 10*time.Minute, 10*time.Minute, jam.WebhooksHealthy)

	now = now.Add(10*time.Minute - time.Second)
	check("within the backstop", 10*time.Minute, 10*time.Minute, jam.WebhooksHealthy)

	now = now.Add(time.Second)
	check("webhooks stopped", time.Minute, jam.DefaultRequisitionerPoll, jam.WebhooksNotHeardFrom)

	l.nudge("con_1")
	check("heard again", 10*time.Minute, 10*time.Minute, jam.WebhooksHealthy)
	if l.interval("pid_x") != 0 {
		t.Error("interval of a project without a tracker")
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

// A Requisitioner polls at once on a webhook, every backstop while its
// connection is healthy, and at its poll-interval again once webhooks stop.
func TestRequisitionerBackstopPoll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newTrackerLookup(nil, 10*time.Minute) // time.Now: the bubble's fake clock
		l.set(projectTracker{project: "pid_a", conn: jam.Connection{ID: "con_1", WebhookCred: "hook"}, config: jam.ProjectRequisitioner{PollInterval: time.Minute}})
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
		l.nudge("con_1")
		step(0, 3, "on a webhook")
		step(9*time.Minute, 3, "9m into the backstop")
		step(time.Minute, 4, "after the backstop")
		step(time.Minute, 5, "a poll-interval after webhooks stopped")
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
}
