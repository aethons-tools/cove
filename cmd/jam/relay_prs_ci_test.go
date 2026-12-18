package main

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/githubissues"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/tracker/trackertest"
)

const (
	headA = "abc1234abc1234abc1234abc1234abc1234abc12"
	headB = "def5678def5678def5678def5678def5678def56"
)

// Each check run's conclusion and state, and each commit status's state,
// counts as the table in pr-watcher.md "The CI result" says, and the
// result is the first that holds.
func TestGitHubCIReduces(t *testing.T) {
	run := func(status, concl string) githubissues.CheckRun {
		return githubissues.CheckRun{Name: "c", Status: status, Conclusion: concl}
	}
	for _, tc := range []struct {
		name string
		run  githubissues.CheckRun
		want jam.CIResult
	}{
		{"failure", run("completed", "failure"), jam.CIFailing},
		{"timed_out", run("completed", "timed_out"), jam.CIFailing},
		{"cancelled", run("completed", "cancelled"), jam.CIFailing},
		{"startup_failure", run("completed", "startup_failure"), jam.CIFailing},
		{"stale", run("completed", "stale"), jam.CIFailing},
		{"action_required", run("completed", "action_required"), jam.CIWaiting},
		{"queued", run("queued", ""), jam.CIPending},
		{"in_progress", run("in_progress", ""), jam.CIPending},
		{"waiting", run("waiting", ""), jam.CIPending},
		{"success", run("completed", "success"), jam.CIPassing},
		{"neutral", run("completed", "neutral"), jam.CINone},
		{"skipped", run("completed", "skipped"), jam.CINone},
	} {
		if got, _ := githubCI([]githubissues.CheckRun{tc.run}, nil); got != tc.want {
			t.Errorf("check run %s = %s, want %s", tc.name, got, tc.want)
		}
	}
	for state, want := range map[string]jam.CIResult{"failure": jam.CIFailing, "error": jam.CIFailing, "pending": jam.CIPending, "success": jam.CIPassing} {
		if got, _ := githubCI(nil, []githubissues.CommitStatus{{Context: "ci/x", State: state}}); got != want {
			t.Errorf("status %s = %s, want %s", state, got, want)
		}
	}
	if got, _ := githubCI(nil, nil); got != jam.CINone {
		t.Errorf("nothing ran = %s, want none", got)
	}

	// The first that holds: failing, waiting, pending, passing.
	all := []githubissues.CheckRun{
		{Name: "pass", Status: "completed", Conclusion: "success"},
		{Name: "run", Status: "in_progress"},
		{Name: "wait", Status: "completed", Conclusion: "action_required"},
		{Name: "lint", Status: "completed", Conclusion: "failure"},
	}
	sts := []githubissues.CommitStatus{{Context: "deploy", State: "error"}, {Context: "lint", State: "failure"}}
	for i, want := range []jam.CIResult{jam.CIPassing, jam.CIPending, jam.CIWaiting, jam.CIFailing} {
		got, failed := githubCI(all[:i+1], nil)
		if got != want || (want != jam.CIFailing) != (failed == nil) {
			t.Errorf("%d runs = %s %v, want %s", i+1, got, failed, want)
		}
	}
	if got, failed := githubCI(all, sts); got != jam.CIFailing || !slices.Equal(failed, []string{"deploy", "lint"}) {
		t.Errorf("runs and statuses = %s %v, want failing [deploy lint], sorted, each once", got, failed)
	}
}

// ciEvents is the unit's ci.changed events' data, oldest first.
func (k *prKit) ciEvents() []jam.CIChangedData {
	var out []jam.CIChangedData
	for _, ev := range k.units.Events(k.unit, 0, 1000) {
		if ev.Kind == jam.KindCIChanged {
			if ev.Source != "con_ghacme" {
				k.t.Fatalf("ci.changed from %q, want con_ghacme", ev.Source)
			}
			out = append(out, ev.Data.(jam.CIChangedData))
		}
	}
	return out
}

// wantCI checks the unit's ci.changed results and shas, in order.
func (k *prKit) wantCI(want ...string) {
	k.t.Helper()
	var got []string
	for _, d := range k.ciEvents() {
		got = append(got, string(d.Result)+"@"+d.SHA[:3])
	}
	if !slices.Equal(got, want) {
		k.t.Fatalf("ci.changed = %v, want %v", got, want)
	}
}

// A PR's head commit's CI is a ci.changed when its sha, result or failed
// changes, and only then: not on a burst or a re-poll or a restart that
// finds the same, but on each result of a re-run. It posts nothing.
func TestPRWatcherAppendsCIChanged(t *testing.T) {
	k := newPRKit(t)
	k.gh.AddPull(trackertest.GHPull{Number: 5, Title: "Fix the thing", Head: headA})
	k.tick()
	k.wantCI("none@abc")

	k.gh.SetCheckRun(headA, trackertest.GHCheckRun{Name: "gate", Status: "queued"})
	k.tick()
	// A burst that changes nothing: more checks running, a status pending.
	k.gh.SetCheckRun(headA, trackertest.GHCheckRun{Name: "gate", Status: "in_progress"})
	k.gh.SetCheckRun(headA, trackertest.GHCheckRun{Name: "lint", Status: "queued"})
	k.gh.SetStatus(headA, trackertest.GHStatus{Context: "deploy", State: "pending"})
	k.tick()
	k.tick()
	k.wantCI("none@abc", "pending@abc")

	k.gh.SetCheckRun(headA, trackertest.GHCheckRun{Name: "gate", Status: "completed", Conclusion: "failure"})
	k.tick()
	k.gh.SetCheckRun(headA, trackertest.GHCheckRun{Name: "lint", Status: "completed", Conclusion: "failure"})
	k.tick()
	k.w = k.watcher() // a restart finds the same
	k.tick()
	k.wantCI("none@abc", "pending@abc", "failing@abc", "failing@abc")
	evs := k.ciEvents()
	if d := evs[2]; !slices.Equal(d.Failed, []string{"gate"}) || d.URL != prURL || d.SHA != headA || d.Link != prURL+"/checks" {
		t.Fatalf("ci.changed = %+v", d)
	}
	if d := evs[3]; !slices.Equal(d.Failed, []string{"gate", "lint"}) {
		t.Fatalf("ci.changed failed = %v, want gate and lint", d.Failed)
	}
	if ci := k.pr().CI; ci == nil || ci.Result != jam.CIFailing || ci.SHA != headA || len(ci.Failed) != 2 || ci.ChangedAt.IsZero() {
		t.Fatalf("PR ci = %+v", ci)
	}

	// A re-run on the same commit: pending, then passing.
	k.gh.SetCheckRun(headA, trackertest.GHCheckRun{Name: "gate", Status: "in_progress"})
	k.gh.SetCheckRun(headA, trackertest.GHCheckRun{Name: "lint", Status: "completed", Conclusion: "success"})
	k.gh.SetStatus(headA, trackertest.GHStatus{Context: "deploy", State: "success"})
	k.tick()
	k.gh.SetCheckRun(headA, trackertest.GHCheckRun{Name: "gate", Status: "completed", Conclusion: "success"})
	k.tick()
	// A new head commit whose CI hasn't started.
	k.gh.AddPull(trackertest.GHPull{Number: 5, Title: "Fix the thing", Head: headB})
	k.tick()
	k.wantCI("none@abc", "pending@abc", "failing@abc", "failing@abc", "pending@abc", "passing@abc", "none@def")
	if n := len(k.entries()); n != 0 {
		t.Fatalf("%d work-log entries, want none for ci.changed", n)
	}
}

// Each ci.changed is appended on its own, so its append's unit signal
// names its kind.
func TestPRWatcherAppendsCIOnItsOwn(t *testing.T) {
	k := newPRKit(t)
	k.gh.AddPull(trackertest.GHPull{Number: 5, Title: "Fix the thing", Head: headA})
	k.gh.AddReview(trackertest.GHReview{ID: 101, Pull: 5, State: "APPROVED", User: trackertest.GHUser{Login: "ann", ID: 7}})
	k.gh.SetCheckRun(headA, trackertest.GHCheckRun{Name: "gate", Status: "completed", Conclusion: "success"})
	before := k.units.Events(k.unit, 0, 100)
	k.tick()
	evs := k.units.Events(k.unit, before[len(before)-1].Seq, 100)
	var kinds []jam.UnitEventKind
	for _, ev := range evs {
		kinds = append(kinds, ev.Kind)
	}
	if !slices.Equal(kinds, []jam.UnitEventKind{jam.KindPRReviewed, jam.KindCIChanged, jam.KindPRObserved}) {
		t.Fatalf("kinds = %v", kinds)
	}
	if k.units.ats != 1 {
		t.Fatalf("%d AppendAts, want the ci.changed's alone", k.units.ats)
	}
}

// A unit that moved on is read again and compared again, up to 5 times;
// after that the next read appends it.
func TestPRWatcherRetriesAMovedUnit(t *testing.T) {
	k := newPRKit(t)
	k.gh.AddPull(trackertest.GHPull{Number: 5, Title: "Fix the thing", Head: headA})
	k.units.moves = 3
	k.tick()
	k.wantCI("none@abc")
	if k.units.ats != 4 {
		t.Fatalf("%d AppendAts, want 3 moved and the one that appended", k.units.ats)
	}

	k.gh.SetCheckRun(headA, trackertest.GHCheckRun{Name: "gate", Status: "completed", Conclusion: "success"})
	k.units.moves, k.units.ats = 100, 0
	k.tick()
	if k.units.ats != ciRetries+1 {
		t.Fatalf("%d AppendAts, want %d", k.units.ats, ciRetries+1)
	}
	k.wantCI("none@abc")
	k.units.moves = 0
	k.tick()
	k.wantCI("none@abc", "passing@abc")
}

// A ci the unit already holds, which another read appended, appends
// nothing.
func TestPRWatcherHoldsTheSameCI(t *testing.T) {
	k := newPRKit(t)
	k.gh.AddPull(trackertest.GHPull{Number: 5, Title: "Fix the thing", Head: headA})
	d := jam.CIChangedData{URL: prURL, SHA: headA, Result: jam.CINone, Link: prURL + "/checks"}
	if _, err := k.units.MemUnitStore.Append(context.Background(), k.unit, jam.NewUnitEvent("con_ghacme", time.Now(), d)); err != nil {
		t.Fatal(err)
	}
	k.tick()
	k.wantCI("none@abc")
	if k.units.ats != 0 {
		t.Fatalf("%d AppendAts, want none", k.units.ats)
	}
}

// A CI signal names the open PRs whose ci holds its sha, which it reads
// once; a CI signal on another commit reads nothing.
func TestPRWatcherReadsACISignalBySHA(t *testing.T) {
	k := newPRKit(t)
	k.gh.AddPull(trackertest.GHPull{Number: 5, Title: "Fix the thing", Head: headA})
	k.tick()
	r := &countingReader{pullReader: k.w.gh}
	k.w.gh = r
	k.gh.SetStatus(headA, trackertest.GHStatus{Context: "deploy", State: "failure"})
	sig := func(id, event, sha string) signal.Signal {
		s := ghSignal(id, "acme/app", event, 0)
		s.GitHub.SHA = sha
		return s
	}
	if err := k.w.Signaled(context.Background(), []signal.Signal{sig("s0", "status", headB), sig("s1", "push", headA)}); err != nil {
		t.Fatal(err)
	}
	if r.total() != 0 {
		t.Fatalf("reads = %v, want none for another commit's CI or a push", r.reads)
	}
	// An uppercase sha on its own names the PR too: shas compare
	// lowercased.
	if err := k.w.Signaled(context.Background(), []signal.Signal{sig("s2", "check_run", strings.ToUpper(headA))}); err != nil {
		t.Fatal(err)
	}
	if r.total() != 1 {
		t.Fatalf("reads = %v, want one of #5 for its sha in uppercase", r.reads)
	}
	k.wantCI("none@abc", "failing@abc")
	burst := []signal.Signal{sig("s3", "status", headA), sig("s4", "check_run", headA), sig("s5", "check_suite", headA)}
	if err := k.w.Signaled(context.Background(), burst); err != nil {
		t.Fatal(err)
	}
	if r.total() != 2 {
		t.Fatalf("reads = %v, want one more of #5 for the burst", r.reads)
	}
}

// A CI read that fails still lets a merge or a close through, and is
// warned, not the read's error.
func TestPRWatcherMergesWhenTheCIReadFails(t *testing.T) {
	ann := trackertest.GHUser{Login: "ann", ID: 7}
	for _, pr := range []trackertest.GHPull{
		{Number: 5, Title: "Fix the thing", Head: headA, Merged: true, MergedBy: ann, ClosedBy: ann},
		{Number: 5, Title: "Fix the thing", Head: headA, Closed: true, ClosedBy: ann},
	} {
		k := newPRKit(t)
		k.gh.AddPull(pr)
		var logs strings.Builder
		k.w.log = slog.New(slog.NewTextHandler(&logs, nil))
		k.gh.CIStatus = http.StatusInternalServerError
		k.tick()
		if n := strings.Count(logs.String(), "can't read a pull request's CI"); n != 1 {
			t.Fatalf("logged %q, want the CI warning once", logs.String())
		}
		want := jam.PRMerged
		if !pr.Merged {
			want = jam.PRClosed
		}
		k.wantOnce("pr:acme/app#5:" + string(want))
		if p := k.pr(); p.State != want {
			t.Fatalf("PR = %+v, want %s", p, want)
		}
		k.wantCI()
	}
}

// A PR whose CI the token can't read (a 403: no Checks or Commit statuses
// read; a 404) is still watched, warned once, and is no poll's error: its
// CI is read once it can be, and its merge goes through.
func TestPRWatcherWatchesAPRWithUnreadableCI(t *testing.T) {
	for _, code := range []int{http.StatusForbidden, http.StatusNotFound} {
		k := newPRKit(t)
		var logs strings.Builder
		k.w.log = slog.New(slog.NewTextHandler(&logs, nil))
		k.gh.AddPull(trackertest.GHPull{Number: 5, Title: "Fix the thing", Head: headA})
		k.gh.CIStatus = code
		k.tick()
		k.tick()
		k.wantCI()
		if n := strings.Count(logs.String(), "can't read a pull request's CI"); n != 1 || strings.Contains(logs.String(), "not watching") {
			t.Fatalf("%d: logged %q, want the CI warning once, and the PR still watched", code, logs.String())
		}

		k.gh.CIStatus = 0
		k.gh.SetCheckRun(headA, trackertest.GHCheckRun{Name: "gate", Status: "completed", Conclusion: "success"})
		k.tick()
		k.wantCI("passing@abc")

		k.gh.CIStatus = code
		k.gh.AddPull(trackertest.GHPull{Number: 5, Title: "Fix the thing", Head: headA, Merged: true, MergedBy: trackertest.GHUser{Login: "ann", ID: 7}})
		k.tick()
		k.wantOnce("pr:acme/app#5:merged")
	}
}

// A PR whose CI read keeps failing is warned once, not each poll, until a
// read succeeds, its head changes, or the error changes: each warns again.
func TestPRWatcherWarnsAFailingCIReadOncePerPR(t *testing.T) {
	k := newPRKit(t)
	var logs strings.Builder
	k.w.log = slog.New(slog.NewTextHandler(&logs, nil))
	warned := func(want int) {
		t.Helper()
		if n := strings.Count(logs.String(), "can't read a pull request's CI"); n != want {
			t.Fatalf("logged the CI warning %d times, want %d; logs:\n%s", n, want, logs.String())
		}
	}
	k.gh.AddPull(trackertest.GHPull{Number: 5, Title: "Fix the thing", Head: headA})
	k.gh.CIStatus = http.StatusInternalServerError
	for range 3 {
		k.tick()
	}
	warned(1)

	k.gh.CIStatus = 0
	k.tick()
	k.gh.CIStatus = http.StatusInternalServerError
	k.tick()
	k.tick()
	warned(2)

	k.gh.AddPull(trackertest.GHPull{Number: 5, Title: "Fix the thing", Head: headB})
	k.tick()
	k.tick()
	warned(3)

	k.gh.CIStatus = http.StatusForbidden
	k.tick()
	k.tick()
	warned(4)
}

// A PR that leaves the scope and comes back is warned for its unreadable CI
// again: the watcher forgot it while it was out.
func TestPRWatcherWarnsACIReadAgainAfterLeavingScope(t *testing.T) {
	k := newPRKit(t)
	var logs strings.Builder
	k.w.log = slog.New(slog.NewTextHandler(&logs, nil))
	k.gh.AddPull(trackertest.GHPull{Number: 5, Title: "Fix the thing", Head: headA})
	k.gh.CIStatus = http.StatusInternalServerError
	k.tick()
	k.tick()
	projects := k.w.projects
	k.w.projects = func() []ident.ID { return nil }
	k.tick()
	k.w.projects = projects
	k.tick()
	k.tick()
	if n := strings.Count(logs.String(), "can't read a pull request's CI"); n != 2 {
		t.Fatalf("logged the CI warning %d times, want 2 (once before leaving the scope, once after); logs:\n%s", n, logs.String())
	}
}

// The CI warning is kept apart from the not-watching one: a PR warned for
// its unreadable CI that then can't be read at all is warned for that too,
// each once.
func TestPRWatcherWarnsUnreadableCIApartFromNotWatching(t *testing.T) {
	k := newPRKit(t)
	var logs strings.Builder
	k.w.log = slog.New(slog.NewTextHandler(&logs, nil))
	k.gh.AddPull(trackertest.GHPull{Number: 5, Title: "Fix the thing", Head: headA})
	k.gh.CIStatus = http.StatusForbidden
	k.tick()

	// A GitHub without the pull request: reading it is a 404.
	gh, err := githubissues.NewReader(trackertest.Token, trackertest.NewGitHub(t, "acme/app", "jam-bot").HTTPClient())
	if err != nil {
		t.Fatal(err)
	}
	k.w.gh = gh
	k.tick()
	k.tick()
	for _, msg := range []string{"can't read a pull request's CI", "not watching a pull request"} {
		if n := strings.Count(logs.String(), msg); n != 1 {
			t.Errorf("logged %q %d times, want once; logs:\n%s", msg, n, logs.String())
		}
	}
}
