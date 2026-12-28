package jam

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/signal"
)

// signalSession raises w1, a member of one room, waiting since 12:00, with
// an alarm "pr" on that room: schedule and gate as given.
func signalSession(t *testing.T, schedule, gate string) (*Supervisor, Store, *time.Time, ident.ID) {
	t.Helper()
	sup, store, now := raiseWithTurnEnd(t, TurnEndPolicy{})
	*now = time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	p, _ := store.GetProject("default")
	ch, err := store.CreateChannel(Channel{ID: ident.New(ident.Channel), ProjectID: p.ID, Kind: SourceRoom, Key: "ops", Label: "ops", Status: StatusLive})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.JoinChannel(ch.ID, "w1", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := sup.SetAlarm("w1", "pr", schedule, "PR changed", gate, []string{"intercom:" + string(ch.ID)}); err != nil {
		t.Fatal(err)
	}
	if err := sup.Report(context.Background(), "w1", ActivityWaiting); err != nil {
		t.Fatal(err)
	}
	return sup, store, now, ch.ID
}

func roomSignal(ch ident.ID) signal.Signal {
	return signal.Signal{V: signal.Version, ID: "s1", Source: signal.SourceIntercom, Intercom: &signal.Intercom{Channel: string(ch), Message: "m1"}}
}

// A matching signal brings a gated alarm due at once: its gate run is a
// signal's, and the alarm names the signal.
func TestSignalAlarmsBringsGatedAlarmDue(t *testing.T) {
	sup, store, now, ch := signalSession(t, "@hourly", "./gate.sh")
	*now = now.Add(10 * time.Minute)
	due, err := sup.SignalAlarms("w1", roomSignal(ch), *now)
	if err != nil || !due {
		t.Fatalf("due = %v, err = %v; want the alarm due", due, err)
	}
	a := mustAlarm(t, store, "pr")
	if !a.SignalDue.Equal(*now) || a.LastSignal != "intercom:"+string(ch) || !a.NextAt.Equal(time.Date(2026, 10, 5, 13, 0, 0, 0, time.UTC)) {
		t.Fatalf("alarm = %+v", a)
	}
	if _, ok, _ := sup.StartGate("w1", "pr", "r1", *now); !ok {
		t.Fatal("the gate didn't start on the signal")
	}
	if a := mustAlarm(t, store, "pr"); a.GateRun == nil || a.GateRun.Signal != "intercom:"+string(ch) || !a.SignalDue.IsZero() {
		t.Fatalf("run = %+v; want a signal's run", a.GateRun)
	}
	_ = sup.ResolveGate("w1", "r1", GateOutcome{At: *now, Exit: 0, Output: "reviewed"})
	a = mustAlarm(t, store, "pr")
	if a.FiredAt.IsZero() || a.FireSignal != "intercom:"+string(ch) || a.FireDetail != "reviewed" ||
		!a.NextAt.Equal(time.Date(2026, 10, 5, 13, 0, 0, 0, time.UTC)) || !a.SignalDue.IsZero() {
		t.Fatalf("alarm = %+v; want fired naming the signal, its schedule unchanged", a)
	}
}

// A signal's gate run that doesn't pass keeps a one-shot alarm, its time
// unchanged; a run at the alarm's own time still drops it.
func TestSignalGateNotYetKeepsOneShot(t *testing.T) {
	sup, store, now, ch := signalSession(t, "2026-10-05T14:00:00Z", "false")
	_, _ = sup.SignalAlarms("w1", roomSignal(ch), *now)
	_, _, _ = sup.StartGate("w1", "pr", "r1", *now)
	_ = sup.ResolveGate("w1", "r1", GateOutcome{At: *now, Exit: 1})
	a := mustAlarm(t, store, "pr")
	if !a.FiredAt.IsZero() || !a.NextAt.Equal(time.Date(2026, 10, 5, 14, 0, 0, 0, time.UTC)) || a.LastGate == nil {
		t.Fatalf("alarm = %+v; want kept, un-fired, at 14:00", a)
	}
	at := time.Date(2026, 10, 5, 14, 0, 0, 0, time.UTC)
	if _, ok, _ := sup.StartGate("w1", "pr", "r2", at); !ok {
		t.Fatal("the scheduled run didn't start")
	}
	_ = sup.ResolveGate("w1", "r2", GateOutcome{At: at, Exit: 1})
	if inst, _ := store.GetInstance("w1"); len(inst.Alarms) != 0 {
		t.Fatalf("alarms = %+v; the scheduled run's not-yet drops a one-shot", inst.Alarms)
	}
}

// A one-shot alarm a signal fires is removed when the session runs; a cron
// alarm keeps its next scheduled match.
func TestSignalFiredOneShotRetires(t *testing.T) {
	sup, store, now, ch := signalSession(t, "2026-10-05T14:00:00Z", "")
	_, _ = sup.SignalAlarms("w1", roomSignal(ch), *now)
	alarms, _ := sup.FireAlarms("w1", *now)
	if a := alarms[0]; a.FiredAt.IsZero() || a.FireSignal != "intercom:"+string(ch) || !a.NextAt.Equal(time.Date(2026, 10, 5, 14, 0, 0, 0, time.UTC)) {
		t.Fatalf("alarm = %+v; want fired on the signal, its time unchanged", a)
	}
	_ = sup.Report(context.Background(), "w1", ActivityRunning)
	if inst, _ := store.GetInstance("w1"); len(inst.Alarms) != 0 {
		t.Fatalf("alarms = %+v; want the fired one-shot removed", inst.Alarms)
	}
}

// After a signal's run, matches wait until a minute after it, then count
// once.
func TestSignalThrottledToOncePerMinute(t *testing.T) {
	sup, store, now, ch := signalSession(t, "@hourly", "false")
	t0 := *now
	_, _ = sup.SignalAlarms("w1", roomSignal(ch), t0)
	_, _, _ = sup.StartGate("w1", "pr", "r1", t0)
	// A match during the run waits for the quiet minute after it.
	_, _ = sup.SignalAlarms("w1", roomSignal(ch), t0.Add(5*time.Second))
	done := t0.Add(10 * time.Second)
	_ = sup.ResolveGate("w1", "r1", GateOutcome{At: done, Exit: 1})
	quiet := done.Add(time.Minute)
	if a := mustAlarm(t, store, "pr"); !a.SignalDue.Equal(quiet) || !a.SignalQuiet.Equal(quiet) {
		t.Fatalf("alarm = %+v; want due again at %v", a, quiet)
	}
	for _, at := range []time.Duration{20 * time.Second, 40 * time.Second} {
		if due, _ := sup.SignalAlarms("w1", roomSignal(ch), t0.Add(at)); due {
			t.Fatalf("a match %v in is due within the quiet minute", at)
		}
	}
	if _, ok, _ := sup.StartGate("w1", "pr", "r2", quiet.Add(-time.Second)); ok {
		t.Fatal("the gate ran again within the quiet minute")
	}
	if _, ok, _ := sup.StartGate("w1", "pr", "r2", quiet); !ok {
		t.Fatal("the held matches didn't run the gate once the minute was over")
	}
	_ = sup.ResolveGate("w1", "r2", GateOutcome{At: quiet, Exit: 1})
	if a := mustAlarm(t, store, "pr"); !a.SignalDue.IsZero() {
		t.Fatalf("alarm = %+v; the held matches count once", a)
	}
}

// Jam checks membership again when a signal matches: a channel the session
// has left no longer brings its alarm due.
func TestSignalAfterLeavingChannelIgnored(t *testing.T) {
	sup, store, now, ch := signalSession(t, "@hourly", "./gate.sh")
	if err := store.LeaveChannel(ch, "w1", 1); err != nil {
		t.Fatal(err)
	}
	if due, err := sup.SignalAlarms("w1", roomSignal(ch), *now); due || err != nil {
		t.Fatalf("due = %v, err = %v", due, err)
	}
	if a := mustAlarm(t, store, "pr"); !a.SignalDue.IsZero() || a.LastSignal != "" {
		t.Fatalf("alarm = %+v; want untouched", a)
	}
}

// A github signal counts only on the project's pull-requests connection.
func TestSignalGitHubOnProjectConnectionOnly(t *testing.T) {
	sup, store, now := raiseWithTurnEnd(t, TurnEndPolicy{})
	*now = time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)
	conn, err := store.CreateConnection(Connection{Kind: "github", Name: "gh-acme"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetProjectRequisitioner("default", &ProjectRequisitioner{Role: "te", PullRequests: conn.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := sup.SetAlarm("w1", "pr", "@hourly", "", "./gate.sh", []string{"github:aethons-tools/cove#812"}); err != nil {
		t.Fatal(err)
	}
	_ = sup.Report(context.Background(), "w1", ActivityWaiting)
	review := func(conn string) signal.Signal {
		return signal.Signal{V: signal.Version, ID: "s1", Source: signal.SourceGitHub, Connection: conn,
			GitHub: &signal.GitHub{Repo: "aethons-tools/cove", Event: "pull_request_review", Action: "submitted", Number: 812}}
	}
	if due, _ := sup.SignalAlarms("w1", review("gh-other"), *now); due {
		t.Fatal("a signal on another connection brought the alarm due")
	}
	if due, _ := sup.SignalAlarms("w1", review("gh-acme"), *now); !due {
		t.Fatal("a signal on the project's connection didn't bring the alarm due")
	}
	if a := mustAlarm(t, store, "pr"); a.LastSignal != "github:aethons-tools/cove#812 pull_request_review.submitted" {
		t.Fatalf("last signal = %q", a.LastSignal)
	}
}

// Jam reads no tracker: an alarm with a linear entry, or a gitlab entry
// naming an issue, is refused with a message that says so. A github entry
// on the GitHub tracker's own repo still is on the project's connections,
// and a gitlab one on a gitlab pull-requests connection.
func TestAlarmsOnTrackerRefused(t *testing.T) {
	sup, store, _ := raiseWithTurnEnd(t, TurnEndPolicy{})
	gh, err := store.CreateConnection(Connection{Kind: "github", Name: "gh-acme"})
	if err != nil {
		t.Fatal(err)
	}
	gl, err := store.CreateConnection(Connection{Kind: "gitlab", Name: "gl-acme"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetProjectRequisitioner("default", &ProjectRequisitioner{Role: "te", Connection: gh.ID,
		GitHub: &GitHubBlock{Repo: "aethons-tools/cove"}}); err != nil {
		t.Fatal(err)
	}
	for _, on := range []string{"linear:COV", "linear:COV-470 Comment.create", "gitlab:acme/ops/board#12"} {
		_, err := sup.SetAlarm("w1", "pr", "@hourly", "", "", []string{on})
		if err == nil || !strings.Contains(err.Error(), "Jam reads no tracker") {
			t.Errorf("%s: err = %v, want refused: Jam reads no tracker", on, err)
		}
	}
	if _, err := sup.SetAlarm("w1", "pr", "@hourly", "", "", []string{"github:aethons-tools/other"}); err == nil {
		t.Error("a github entry off the tracker's repo was set without a pull-requests connection")
	}
	if _, err := sup.SetAlarm("w1", "pr", "@hourly", "", "", []string{"github:aethons-tools/cove#1"}); err != nil {
		t.Errorf("a github entry on the tracker's repo: %v", err)
	}
	if err := store.SetProjectRequisitioner("default", &ProjectRequisitioner{Role: "te", Connection: gh.ID, PullRequests: gl.ID,
		GitLab: &GitLabBlock{Project: "acme/ops/board"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := sup.SetAlarm("w1", "pr", "@hourly", "", "", []string{"gitlab:acme/ops/app"}); err != nil {
		t.Errorf("a gitlab entry on the gitlab pull-requests connection: %v", err)
	}
	if inst, _ := store.GetInstance("w1"); len(inst.Alarms) != 1 || inst.Alarms[0].On[0] != "gitlab:acme/ops/app" {
		t.Fatalf("alarms = %+v; want only the gitlab one", inst.Alarms)
	}
}

// An alarm stored with an entry that no longer parses (a linear one, set
// before trackers went) still wakes on its other entries.
func TestSignalSkipsAStoredEntryThatNoLongerParses(t *testing.T) {
	sup, store, now, ch := signalSession(t, "@hourly", "./gate.sh")
	inst, _ := store.GetInstance("w1")
	inst.Alarms[0].On = append([]string{"linear:COV-470"}, inst.Alarms[0].On...)
	if err := store.PutInstance(inst); err != nil {
		t.Fatal(err)
	}
	if due, err := sup.SignalAlarms("w1", roomSignal(ch), *now); err != nil || !due {
		t.Fatalf("due = %v, err = %v; want the room's signal to bring the alarm due", due, err)
	}
}

func TestSignalLabel(t *testing.T) {
	for _, c := range []struct {
		s    signal.Signal
		want string
	}{
		{signal.Signal{Source: signal.SourceGitHub, GitHub: &signal.GitHub{Repo: "o/r", Event: "pull_request_review", Action: "submitted", Number: 812}},
			"github:o/r#812 pull_request_review.submitted"},
		{signal.Signal{Source: signal.SourceGitHub, GitHub: &signal.GitHub{Repo: "o/r", Event: "check_suite", Action: "completed", Numbers: []int{7}, Ref: "b"}},
			"github:o/r#7 check_suite.completed"},
		{signal.Signal{Source: signal.SourceGitHub, GitHub: &signal.GitHub{Repo: "o/r", Event: "push", Ref: "main"}}, "github:o/r@main push"},
		{signal.Signal{Source: signal.SourceGitLab, GitLab: &signal.GitLab{Project: "a/b/c", MR: "a/b/c!7", Event: "merge_request", Action: "merged"}},
			"gitlab:a/b/c!7 merge_request.merged"},
		{signal.Signal{Source: signal.SourceGitLab, GitLab: &signal.GitLab{Project: "a/b/c", MR: "a/b/c!7", Event: "pipeline", SHA: "s", Ref: "f", Status: "failed"}},
			"gitlab:a/b/c!7 pipeline failed"},
		{signal.Signal{Source: signal.SourceGitLab, GitLab: &signal.GitLab{Project: "a/b/c", Event: "pipeline", SHA: "s", Ref: "main", Status: "success"}},
			"gitlab:a/b/c@main pipeline success"},
		{signal.Signal{Source: signal.SourceGitLab, GitLab: &signal.GitLab{Project: "a/b/c", Event: "pipeline", SHA: "s", Status: "running"}},
			"gitlab:a/b/c pipeline running"},
		{signal.Signal{Source: signal.SourceIntercom, Intercom: &signal.Intercom{Channel: "chn_1", Message: "m"}}, "intercom:chn_1"},
		{signal.Signal{Source: signal.SourceStudio, Studio: &signal.Studio{Session: "w2", Activity: "waiting", Changed: []string{"activity"}}},
			"studio:w2 waiting"},
	} {
		if got := SignalLabel(c.s); got != c.want {
			t.Errorf("SignalLabel = %q, want %q", got, c.want)
		}
	}
}
