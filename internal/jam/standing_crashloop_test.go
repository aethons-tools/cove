package jam

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam/condition"
)

func TestStandingCrashloopConditions(t *testing.T) {
	st := NewMemStore()
	if err := st.PutRole(DefaultProject, Role{Name: "guest"}); err != nil {
		t.Fatal(err)
	}
	pid, ok := ProjectIDOf(st, DefaultProject)
	if !ok {
		t.Fatal("no default project")
	}
	if err := st.PutStandingSession(pid, "guest", "spider", "ses_one"); err != nil {
		t.Fatal(err)
	}
	if err := st.PutStandingSession(pid, "guest", "ant", "ses_two"); err != nil {
		t.Fatal(err)
	}
	starts := NewFailStreaks()
	tr := condition.New(condition.Options{})
	key := condition.Key(StandingCrashloopKind, "ses_one")

	for range StandingCrashloopAfter - 1 {
		starts.Fail("ses_one")
	}
	starts.Fail("ses_two")
	StandingCrashloopConditions(st, starts, tr)
	if open := tr.OpenKeys(StandingCrashloopKind); len(open) != 0 {
		t.Fatalf("raised below the threshold: %v", open)
	}

	starts.Fail("ses_one")
	StandingCrashloopConditions(st, starts, tr)
	c, ok := tr.Get(key)
	if !ok || c.Severity != condition.Warning {
		t.Fatalf("not raised at the threshold: %+v", c)
	}
	if want := "standing session " + DefaultProject + "/guest/spider keeps failing to start"; c.Summary != want {
		t.Fatalf("summary = %q, want %q", c.Summary, want)
	}
	// Another failure keeps the summary (a metric label); the count is in Detail.
	starts.Fail("ses_one")
	StandingCrashloopConditions(st, starts, tr)
	if c2, _ := tr.Get(key); c2.Summary != c.Summary || !strings.Contains(c2.Detail, "failed to start 4 times in a row") {
		t.Fatalf("after a 4th failure: %+v", c2)
	}
	if open := tr.OpenKeys(StandingCrashloopKind); len(open) != 1 {
		t.Fatalf("open = %v; want only %s", open, key)
	}

	// A start clears it on the next check.
	starts.Reset("ses_one")
	StandingCrashloopConditions(st, starts, tr)
	if tr.IsOpen(key) {
		t.Fatal("still open after a start")
	}

	// A session dismissed while failing clears too, and its streak goes.
	for range StandingCrashloopAfter {
		starts.Fail("ses_one")
	}
	StandingCrashloopConditions(st, starts, tr)
	if !tr.IsOpen(key) {
		t.Fatal("not raised again")
	}
	if err := st.RemoveStandingSession(pid, "guest", "spider"); err != nil {
		t.Fatal(err)
	}
	StandingCrashloopConditions(st, starts, tr)
	if tr.IsOpen(key) {
		t.Fatal("still open after the session was dismissed")
	}
	if n := starts.Count("ses_one"); n != 0 {
		t.Fatalf("a dismissed session's streak is kept: %d", n)
	}
}

func TestRunConfigChecksRaisesStandingCrashloop(t *testing.T) {
	st := NewMemStore()
	if err := st.PutRole(DefaultProject, Role{Name: "guest"}); err != nil {
		t.Fatal(err)
	}
	pid, _ := ProjectIDOf(st, DefaultProject)
	if err := st.PutStandingSession(pid, "guest", "spider", "ses_one"); err != nil {
		t.Fatal(err)
	}
	starts := NewFailStreaks()
	for range StandingCrashloopAfter {
		starts.Fail("ses_one")
	}
	tr := condition.New(condition.Options{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // a cancelled loop checks once, then returns
	RunConfigChecks(ctx, st, tr, starts, time.Hour, nil)
	if !tr.IsOpen(condition.Key(StandingCrashloopKind, "ses_one")) {
		t.Fatal("RunConfigChecks did not raise standing.crashloop")
	}
}

func TestFailStreaksNilSafe(t *testing.T) {
	var f *FailStreaks
	f.Fail("x")
	f.Reset("x")
	if f.Count("x") != 0 {
		t.Fatal("nil FailStreaks counted")
	}
}
