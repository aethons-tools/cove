package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/tracker"
)

// fakeProjects is a roleReader over fixed projects and roles.
type fakeProjects struct {
	projects map[string]jam.Project
	roles    map[string]jam.Role // "<project>/<role>"
}

func (f fakeProjects) GetProject(ref string) (jam.Project, bool) {
	p, ok := f.projects[ref]
	return p, ok
}

func (f fakeProjects) GetRole(project, name string) (jam.Role, bool) {
	r, ok := f.roles[project+"/"+name]
	return r, ok
}

func TestRuntimeDispatchParsed(t *testing.T) {
	cfg, err := parseServeConfig([]byte("runtime:\n  dispatch:\n    max-concurrent: 8\n    backstop-interval: 15m\n    resync-interval: 2h\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.validateDispatch(); err != nil {
		t.Fatal(err)
	}
	if n, b := cfg.dispatch(); n != 8 || b != 15*time.Minute || !cfg.ignoredResyncInterval() {
		t.Errorf("dispatch = %d, %s, resync ignored %v", n, b, cfg.ignoredResyncInterval())
	}
	if u := unknownServeKeys([]byte("runtime:\n  dispatch: {}\n")); len(u) != 0 {
		t.Errorf("unknown keys: %v", u)
	}

	// Unset: no Jam-wide cap, the 10m backstop.
	for _, y := range []string{"", "runtime:\n  dispatch: {}\n"} {
		cfg, err := parseServeConfig([]byte(y))
		if err != nil {
			t.Fatal(err)
		}
		if err := cfg.validateDispatch(); err != nil {
			t.Fatal(err)
		}
		if n, b := cfg.dispatch(); n != 0 || b != 10*time.Minute || cfg.ignoredResyncInterval() {
			t.Errorf("%q: dispatch = %d, %s, resync ignored %v", y, n, b, cfg.ignoredResyncInterval())
		}
	}
}

func TestRuntimeDispatchRefused(t *testing.T) {
	for y, want := range map[string]string{
		"runtime:\n  dispatch: {max-concurrent: 0}\n":          "runtime.dispatch.max-concurrent must be > 0",
		"runtime:\n  dispatch: {max-concurrent: -1}\n":         "runtime.dispatch.max-concurrent must be > 0",
		"runtime:\n  dispatch: {backstop-interval: soon}\n":    "runtime.dispatch.backstop-interval",
		"runtime:\n  dispatch: {backstop-interval: \"-1m\"}\n": "runtime.dispatch.backstop-interval",
	} {
		cfg, err := parseServeConfig([]byte(y))
		if err != nil {
			t.Fatal(err)
		}
		if err := cfg.validateDispatch(); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%q: err = %v, want %q", y, err, want)
		}
	}
}

// Serve ignores runtime.dispatch.resync-interval, whatever it holds: no
// tracker adapter resyncs any longer.
func TestRuntimeDispatchResyncIntervalIgnored(t *testing.T) {
	for _, v := range []string{"6h", "never", "0s"} {
		cfg, err := parseServeConfig([]byte("runtime:\n  dispatch: {resync-interval: " + v + "}\n"))
		if err != nil {
			t.Fatal(err)
		}
		if err := cfg.validateDispatch(); err != nil || !cfg.ignoredResyncInterval() {
			t.Errorf("%q: validateDispatch = %v, ignored %v; want it ignored", v, err, cfg.ignoredResyncInterval())
		}
	}
}

// Serve warns that it ignores runtime.dispatch.resync-interval.
func TestServeWarnsOnResyncInterval(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "jam.yml")
	// No store-postgres: serve fails right after the warning.
	if err := os.WriteFile(cfg, []byte("runtime:\n  dispatch: {resync-interval: 6h}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := run([]string{"serve", "--config", cfg}, os.Getenv, &out, &errb); code == 0 {
		t.Fatal("a config with no store-postgres must fail")
	}
	if !strings.Contains(errb.String(), "jam: warning: ignoring runtime.dispatch.resync-interval") {
		t.Errorf("stderr = %q; want the resync-interval warning", errb.String())
	}
}

// Serve refuses to start with runtime.requisitioner.
func TestServeRefusesRuntimeRequisitioner(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "jam.yml")
	if err := os.WriteFile(cfg, []byte("runtime:\n  requisitioner:\n    role: r\n    max-concurrent: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := run([]string{"serve", "--config", cfg}, os.Getenv, &out, &errb); code == 0 {
		t.Fatal("serve started with runtime.requisitioner")
	}
	if !strings.Contains(errb.String(), "runtime.requisitioner was removed") {
		t.Errorf("stderr = %q; want the refusal", errb.String())
	}
}

func TestTrackerLookup(t *testing.T) {
	roles := fakeProjects{roles: map[string]jam.Role{"pid_b/worker": {Allocation: jam.RoleAllocation{MaxEphemeral: 7}}}}
	l := newTrackerLookup(roles, 10*time.Minute)
	if _, ok := l.forProject("pid_a"); ok {
		t.Fatal("empty lookup found a tracker")
	}
	conn := jam.Connection{ID: ident.ID("con_1"), Kind: "linear", Name: "lin"}
	hooked := conn
	hooked.WebhookCred = "hook"
	a := projectTracker{project: "pid_a", conn: conn, config: jam.ProjectRequisitioner{Role: "ic", MaxConcurrent: 3, Connection: conn.ID, Linear: &tracker.Linear{Team: "A"}}}
	b := projectTracker{project: "pid_b", conn: hooked, config: jam.ProjectRequisitioner{Role: "worker", MaxConcurrent: 2, PollInterval: time.Minute, Connection: conn.ID, Linear: &tracker.Linear{Team: "B"}}}
	other := projectTracker{project: "pid_c", conn: jam.Connection{ID: "con_2"}}
	l.set(b)
	l.set(a)
	l.set(other)
	if got, ok := l.forProject("pid_a"); !ok || got.config.Role != "ic" {
		t.Errorf("forProject = %+v, %v", got, ok)
	}
	on := l.onConnection("con_1")
	if len(on) != 2 || on[0].project != "pid_a" || on[1].project != "pid_b" {
		t.Errorf("onConnection = %+v", on)
	}

	st, ok := l.status(context.Background(), "pid_a")
	want := jam.RequisitionerRun{PollInterval: jam.DefaultRequisitionerPoll, Webhooks: jam.WebhooksOff, Cap: 3}
	if !ok || st.Status != want || st.Config.Role != "ic" || st.Tickets == nil || len(st.Tickets) != 0 {
		t.Errorf("status a = %+v, %v", st, ok)
	}
	st, _ = l.status(context.Background(), "pid_b")
	want = jam.RequisitionerRun{PollInterval: time.Minute, Webhooks: jam.WebhooksNotHeardFrom, Cap: 7}
	if st.Status != want {
		t.Errorf("status b = %+v, want %+v", st.Status, want)
	}
	if _, ok := l.status(context.Background(), "pid_x"); ok {
		t.Error("status of a project without a tracker")
	}

	// With a Jam-wide cap, the status carries it and its count; without one,
	// or when it can't be read, it is left out.
	for _, c := range []struct {
		name string
		fn   func(context.Context) (int, int, bool, error)
		want *jam.RequisitionerJamWide
	}{
		{"cap", func(context.Context) (int, int, bool, error) { return 5, 8, true, nil }, &jam.RequisitionerJamWide{Running: 5, Cap: 8}},
		{"none", func(context.Context) (int, int, bool, error) { return 0, 0, false, nil }, nil},
		{"error", func(context.Context) (int, int, bool, error) { return 0, 0, false, errors.New("down") }, nil},
	} {
		l.jamWide = c.fn
		st, _ := l.status(context.Background(), "pid_a")
		if got := st.Status.JamWide; (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
			t.Errorf("%s: jam-wide = %+v, want %+v", c.name, got, c.want)
		}
	}
}
