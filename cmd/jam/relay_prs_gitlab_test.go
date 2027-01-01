package main

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/codehost"
	"github.com/aethons-tools/cove/internal/codehost/codehosttest"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/signal"
)

// glKit is prKit's work log, with a unit in project acme whose merge
// request !7 is on a fake GitLab (project acme/ops/app), read with
// connection gl-acme. The kit's GitHub unit is on another host, so the
// GitLab watcher skips it.
type glKit struct {
	*prKit
	gl  *codehosttest.GitLab
	url string // !7's
}

var (
	glAnn = codehosttest.GLUser{ID: 7, Username: "ann"}
	glBob = codehosttest.GLUser{ID: 8, Username: "bob"}
)

func newGLKit(t *testing.T) *glKit {
	t.Helper()
	k := &glKit{prKit: newPRKit(t), gl: codehosttest.NewGitLab(t, "acme/ops/app", "jam-bot")}
	k.url = k.gl.MRWebURL(7)
	k.unit = k.addUnit(k.acme, "ACME-9", k.log.ID, k.url)
	k.gl.AddMergeRequest(codehosttest.GLMergeRequest{IID: 7, Title: "Fix the thing", SHA: headA})
	k.w = k.watcher()
	return k
}

// watcher is a new PR watcher on gl-acme: a fresh one is a restart.
func (k *glKit) watcher() *prWatcher {
	k.t.Helper()
	gl, err := codehost.NewGitLab(k.gl.URL(), codehosttest.Token, nil)
	if err != nil {
		k.t.Fatal(err)
	}
	return &prWatcher{conn: "gl-acme", source: "con_glacme", projects: func() []ident.ID { return []ident.ID{k.acme} },
		units: k.units, store: k.st, dir: k.dir, ic: k.ic, gl: gl, gate: k.gate}
}

// wantOnce checks that the work log's merge request entries, and the
// unit's events with an mr: id, are ids in order: each entry with its
// event, by the same author.
func (k *glKit) wantOnce(ids ...string) {
	k.t.Helper()
	var es []string
	from := map[string]ident.ID{}
	for _, m := range k.lg.ChannelBefore(k.log.ID, 1<<62, 100) {
		if strings.HasPrefix(m.ID, "mr:") {
			es, from[m.ID] = append(es, m.ID), m.From
		}
	}
	var evs []string
	for _, ev := range k.units.Events(k.unit, 0, 0) {
		if strings.HasPrefix(ev.ID, "mr:") {
			if ev.Source != "con_glacme" || ident.ID(ev.Actor) != from[ev.ID] {
				k.t.Fatalf("event %s from %q by %q, want con_glacme by its entry's %q", ev.ID, ev.Source, ev.Actor, from[ev.ID])
			}
			evs = append(evs, ev.ID)
		}
	}
	if !slices.Equal(es, ids) || !slices.Equal(evs, ids) {
		k.t.Fatalf("entries %v, events %v: want each of %v once", es, evs, ids)
	}
}

// body is the work log's entry id.
func (k *glKit) body(id string) string {
	for _, m := range k.lg.ChannelBefore(k.log.ID, 1<<62, 100) {
		if m.ID == id {
			return m.Body
		}
	}
	return ""
}

// review is the pr.reviewed with id.
func (k *glKit) review(id string) jam.PRReviewedData {
	for _, ev := range k.units.Events(k.unit, 0, 0) {
		if ev.ID == id {
			return ev.Data.(jam.PRReviewedData)
		}
	}
	k.t.Fatalf("no event %s", id)
	return jam.PRReviewedData{}
}

// wantCI checks the unit's ci.changed results and shas, in order.
func (k *glKit) wantCI(want ...string) []jam.CIChangedData {
	k.t.Helper()
	var got []string
	var out []jam.CIChangedData
	for _, ev := range k.units.Events(k.unit, 0, 0) {
		if ev.Kind == jam.KindCIChanged {
			d := ev.Data.(jam.CIChangedData)
			got, out = append(got, string(d.Result)+"@"+d.SHA[:3]), append(out, d)
		}
	}
	if !slices.Equal(got, want) {
		k.t.Fatalf("ci.changed = %v, want %v", got, want)
	}
	return out
}

const (
	glApproval1 = "mr:acme/ops/app!7:approval:7:1"
	glRemoved1  = "mr:acme/ops/app!7:approval-removed:7:1"
	glApproval2 = "mr:acme/ops/app!7:approval:7:2"
)

// Each approval posts one entry and appends one pr.reviewed, across
// re-polls and a restart, which compares the approvers with the unit's
// events and posts nothing again.
func TestPRWatcherGitLabApprovalsAcrossARestart(t *testing.T) {
	k := newGLKit(t)
	k.gl.SetApprovers(7, glAnn)
	k.tick()
	k.tick()
	k.wantOnce(glApproval1)
	if b := k.body(glApproval1); b != "approved merge request [!7: Fix the thing]("+k.url+")" {
		t.Fatalf("entry = %q", b)
	}
	if d := k.review(glApproval1); d.URL != k.url || d.Review != glApproval1 || d.Outcome != "approved" || d.Link != k.url {
		t.Fatalf("pr.reviewed = %+v", d)
	}
	if p := k.prOf(k.url); p.Title != "Fix the thing" || p.Number != 7 || p.State != jam.PROpen {
		t.Fatalf("MR = %+v, want its title and iid recorded", p)
	}

	k.w = k.watcher()
	k.tick()
	k.wantOnce(glApproval1)

	// Another approver, then a restart.
	k.gl.SetApprovers(7, glBob, glAnn)
	k.tick()
	k.w = k.watcher()
	k.tick()
	k.wantOnce(glApproval1, "mr:acme/ops/app!7:approval:8:1")
}

// An approval removed posts the removal, by the approver, and one given
// again after it posts again, with the next k; a restart between them
// posts nothing again.
func TestPRWatcherGitLabApprovalRemovedAndGivenAgain(t *testing.T) {
	k := newGLKit(t)
	k.gl.SetApprovers(7, glAnn)
	k.tick()
	k.gl.SetApprovers(7)
	k.tick()
	k.w = k.watcher()
	k.tick()
	k.wantOnce(glApproval1, glRemoved1)
	if b := k.body(glRemoved1); b != "removed approval of merge request [!7: Fix the thing]("+k.url+")" {
		t.Fatalf("entry = %q", b)
	}
	if d := k.review(glRemoved1); d.Outcome != "approval-removed" || d.Review != glRemoved1 {
		t.Fatalf("pr.reviewed = %+v", d)
	}

	k.gl.SetApprovers(7, glAnn)
	k.tick()
	k.w = k.watcher()
	k.tick()
	k.wantOnce(glApproval1, glRemoved1, glApproval2)
	if got := k.ic.PartyOf(k.entryFrom(glApproval2)).Label; got != "ann" {
		t.Fatalf("approved again by %q, want ann", got)
	}
}

// A restart after an approval, its removal and the approval given again
// reads all three from the unit's events: a removal after it posts the
// removal of the second, by the approver, and an approval after that the
// third.
func TestPRWatcherGitLabRestartReadsARemoval(t *testing.T) {
	k := newGLKit(t)
	k.gl.SetApprovers(7, glAnn)
	k.tick()
	k.gl.SetApprovers(7)
	k.tick()
	k.gl.SetApprovers(7, glAnn)
	k.w = k.watcher()
	k.tick()
	k.wantOnce(glApproval1, glRemoved1, glApproval2)

	k.gl.SetApprovers(7)
	k.w = k.watcher()
	k.tick()
	removed2 := "mr:acme/ops/app!7:approval-removed:7:2"
	k.wantOnce(glApproval1, glRemoved1, glApproval2, removed2)
	if got := k.ic.PartyOf(k.entryFrom(removed2)).Label; got != "ann" {
		t.Fatalf("removal after a restart by %q, want ann", got)
	}
	k.gl.SetApprovers(7, glAnn)
	k.w = k.watcher()
	k.tick()
	k.wantOnce(glApproval1, glRemoved1, glApproval2, removed2, "mr:acme/ops/app!7:approval:7:3")
}

// A restart after a removal whose first read of the unit's events finds
// none (a failed read) doesn't keep them: the next read reads them again,
// so an approval given again is the second.
func TestPRWatcherGitLabRereadsApprovalsAfterAFailedRead(t *testing.T) {
	k := newGLKit(t)
	k.gl.SetApprovers(7, glAnn)
	k.tick()
	k.gl.SetApprovers(7)
	k.tick()
	k.w = k.watcher()
	k.units.reads = 1
	k.tick()
	k.wantOnce(glApproval1, glRemoved1)

	k.gl.SetApprovers(7, glAnn)
	k.tick()
	k.wantOnce(glApproval1, glRemoved1, glApproval2)
}

// noPipeline is a reader that can't read any pipeline (a fork's).
type noPipeline struct{ mrReader }

func (noPipeline) Pipeline(context.Context, string, int64) (codehost.Pipeline, error) {
	return codehost.Pipeline{}, fmt.Errorf("gitlabissues: GET …: %w", codehost.ErrNoPipeline)
}

// failingPipeline is a reader whose pipeline reads fail with its error.
type failingPipeline struct {
	mrReader
	err error
}

func (r failingPipeline) Pipeline(context.Context, string, int64) (codehost.Pipeline, error) {
	return codehost.Pipeline{}, r.err
}

// A pipeline the token can't read is warned once, as a GitHub CI read's
// is, not a poll error each read: the merge request is still watched, its
// approvals posted.
func TestPRWatcherGitLabUnreadablePipeline(t *testing.T) {
	k := newGLKit(t)
	var logs strings.Builder
	k.w.log = slog.New(slog.NewTextHandler(&logs, nil))
	k.gl.SetPipeline(codehosttest.GLPipeline{ID: 90, SHA: headA, Status: "success"})
	k.gl.AddMergeRequest(codehosttest.GLMergeRequest{IID: 7, Title: "Fix the thing", SHA: headA, Pipeline: 90})
	k.gl.SetApprovers(7, glAnn)
	k.w.gl = noPipeline{k.w.gl}
	for range 2 {
		k.tick()
	}
	if k.w.skipped[k.url] {
		t.Fatal("the merge request is skipped for its pipeline")
	}
	if n := strings.Count(logs.String(), "can't read a pull request's CI"); n != 1 {
		t.Fatalf("logged %q, want the CI warning once", logs.String())
	}
	k.wantOnce(glApproval1)
	k.wantCI()
}

// A merge request whose pipeline read keeps failing is warned once, not
// each poll, until a read succeeds or its head changes: each warns again.
func TestPRWatcherGitLabWarnsAFailingPipelineReadOncePerMR(t *testing.T) {
	k := newGLKit(t)
	var logs strings.Builder
	k.w.log = slog.New(slog.NewTextHandler(&logs, nil))
	warned := func(want int) {
		t.Helper()
		if n := strings.Count(logs.String(), "can't read a pull request's CI"); n != want {
			t.Fatalf("logged the CI warning %d times, want %d; logs:\n%s", n, want, logs.String())
		}
	}
	k.gl.SetPipeline(codehosttest.GLPipeline{ID: 90, SHA: headA, Status: "success"})
	k.gl.AddMergeRequest(codehosttest.GLMergeRequest{IID: 7, Title: "Fix the thing", SHA: headA, Pipeline: 90})
	gl := k.w.gl
	k.w.gl = noPipeline{gl}
	for range 3 {
		k.tick()
	}
	warned(1)

	k.w.gl = gl
	k.tick()
	k.wantCI("passing@abc")
	k.w.gl = noPipeline{gl}
	k.tick()
	k.tick()
	warned(2)

	k.gl.AddMergeRequest(codehosttest.GLMergeRequest{IID: 7, Title: "Fix the thing", SHA: headB, Pipeline: 90})
	k.tick()
	k.tick()
	warned(3)

	// A changed error at the same head warns again, once.
	k.w.gl = failingPipeline{gl, fmt.Errorf("gitlabissues: GET …: 502 Bad Gateway")}
	k.tick()
	k.tick()
	warned(4)
}

// entryFrom is who posted the work log's entry id.
func (k *glKit) entryFrom(id string) ident.ID {
	for _, m := range k.lg.ChannelBefore(k.log.ID, 1<<62, 100) {
		if m.ID == id {
			return m.From
		}
	}
	return ""
}

// prOf is the unit's PR at url.
func (k *prKit) prOf(url string) jam.UnitPR {
	u, _ := k.units.Unit(k.unit)
	for _, p := range u.PRs {
		if p.URL == url {
			return p
		}
	}
	return jam.UnitPR{}
}

// A merge and a close post once each, by who merged or closed it, and end
// the merge request's reads.
func TestPRWatcherGitLabMergedAndClosedOnce(t *testing.T) {
	k := newGLKit(t)
	k.tick()
	k.gl.AddMergeRequest(codehosttest.GLMergeRequest{IID: 7, Title: "Fix the thing", State: "merged", By: glBob})
	k.tick()
	k.w = k.watcher()
	k.tick()
	k.wantOnce("mr:acme/ops/app!7:merged")
	if b := k.body("mr:acme/ops/app!7:merged"); b != "merged merge request [!7: Fix the thing]("+k.url+")" {
		t.Fatalf("entry = %q", b)
	}
	if got := k.ic.PartyOf(k.entryFrom("mr:acme/ops/app!7:merged")).Label; got != "bob" {
		t.Fatalf("merged by %q, want bob", got)
	}
	if p := k.prOf(k.url); p.State != jam.PRMerged {
		t.Fatalf("MR = %+v, want merged", p)
	}

	k2 := newGLKit(t)
	k2.gl.AddMergeRequest(codehosttest.GLMergeRequest{IID: 7, Title: "Fix the thing", State: "closed", By: glAnn})
	k2.tick()
	k2.tick()
	k2.wantOnce("mr:acme/ops/app!7:closed")
	if b := k2.body("mr:acme/ops/app!7:closed"); !strings.HasSuffix(b, ") without merging") {
		t.Fatalf("entry = %q", b)
	}
}

// Each pipeline status counts as the table in pr-watcher.md "The CI
// result" says.
func TestPipelineCounts(t *testing.T) {
	for status, want := range map[string]jam.CIResult{
		"failed": jam.CIFailing, "canceling": jam.CIFailing, "canceled": jam.CIFailing,
		"manual": jam.CIWaiting, "blocked": jam.CIWaiting,
		"created": jam.CIPending, "waiting_for_resource": jam.CIPending, "waiting_for_callback": jam.CIPending, "preparing": jam.CIPending,
		"pending": jam.CIPending, "running": jam.CIPending, "scheduled": jam.CIPending,
		"success": jam.CIPassing, "skipped": jam.CINone,
	} {
		if got, _ := ciResult(pipelineCount(status), nil); got != want {
			t.Errorf("pipeline %s = %s, want %s", status, got, want)
		}
	}
}

// A failed pipeline's jobs are read, and failed names those that failed,
// not one allowed to; a re-poll appends nothing. A merge request with no
// pipeline has none.
func TestPRWatcherGitLabFailedPipelineJobs(t *testing.T) {
	k := newGLKit(t)
	k.tick()
	k.wantCI("none@abc")
	k.gl.SetPipeline(codehosttest.GLPipeline{ID: 90, SHA: headA, Status: "failed", Jobs: []codehosttest.GLJob{
		{Name: "test", Status: "failed"}, {Name: "build", Status: "success"}, {Name: "lint", Status: "failed"},
		{Name: "flaky", Status: "failed", AllowFailure: true}, {Name: "deploy", Status: "skipped"},
	}})
	k.gl.AddMergeRequest(codehosttest.GLMergeRequest{IID: 7, Title: "Fix the thing", SHA: headA, Pipeline: 90})
	k.tick()
	k.tick()
	k.w = k.watcher()
	k.tick()
	evs := k.wantCI("none@abc", "failing@abc")
	if d := evs[0]; d.Link != k.url+"/pipelines" {
		t.Fatalf("no pipeline: link %q", d.Link)
	}
	if d := evs[1]; !slices.Equal(d.Failed, []string{"lint", "test"}) || d.URL != k.url || !strings.HasSuffix(d.Link, "/acme/ops/app/-/pipelines/90") {
		t.Fatalf("ci.changed = %+v", d)
	}
	// A passing pipeline reads no jobs.
	r := &countingMRReader{mrReader: k.w.gl}
	k.w.gl = r
	k.gl.SetPipeline(codehosttest.GLPipeline{ID: 90, SHA: headA, Status: "success"})
	k.tick()
	k.wantCI("none@abc", "failing@abc", "passing@abc")
	if r.jobs != 0 {
		t.Fatalf("%d job reads for a passing pipeline, want none", r.jobs)
	}
}

// A pipeline signal names the open merge requests whose ci holds its sha:
// a branch pipeline names no merge request. A merge request signal names
// its own. Each is read once.
func TestPRWatcherGitLabSignals(t *testing.T) {
	k := newGLKit(t)
	k.gl.SetPipeline(codehosttest.GLPipeline{ID: 90, SHA: headA, Status: "running"})
	k.gl.AddMergeRequest(codehosttest.GLMergeRequest{IID: 7, Title: "Fix the thing", SHA: headA, Pipeline: 90})
	k.tick()
	k.wantCI("pending@abc")
	r := &countingMRReader{mrReader: k.w.gl}
	k.w.gl = r
	k.gl.SetPipeline(codehosttest.GLPipeline{ID: 90, SHA: headA, Status: "success"})
	sig := func(id, event, mr, sha string) signal.Signal {
		return signal.Signal{V: signal.Version, ID: id, At: time.Now(), Source: signal.SourceGitLab, Connection: "gl-acme",
			GitLab: &signal.GitLab{Project: "acme/ops/app", Event: event, MR: mr, SHA: sha}}
	}
	if err := k.w.Signaled(context.Background(), []signal.Signal{sig("s0", "pipeline", "", headB), sig("s1", "merge_request", "acme/ops/app!8", "")}); err != nil {
		t.Fatal(err)
	}
	if r.total() != 0 {
		t.Fatalf("reads = %v, want none for another commit's pipeline or another merge request", r.reads)
	}
	if err := k.w.Signaled(context.Background(), []signal.Signal{sig("s2", "pipeline", "", strings.ToUpper(headA)), sig("s3", "pipeline", "", headA)}); err != nil {
		t.Fatal(err)
	}
	if r.total() != 1 {
		t.Fatalf("reads = %v, want one of !7 for its branch pipeline", r.reads)
	}
	k.wantCI("pending@abc", "passing@abc")

	k.gl.SetApprovers(7, glAnn)
	if err := k.w.Signaled(context.Background(), []signal.Signal{sig("s4", "merge_request", "Acme/Ops/App!7", ""), sig("s5", "pipeline", "acme/ops/app!7", headA)}); err != nil {
		t.Fatal(err)
	}
	if r.total() != 2 {
		t.Fatalf("reads = %v, want one more of !7", r.reads)
	}
	k.wantOnce(glApproval1)
}

// Run subscribes to its connection's gitlab signals.
func TestPRWatcherGitLabRunSubscribes(t *testing.T) {
	k := newGLKit(t)
	bus := &fakeBus{ch: make(chan signal.Signal, 8), filter: make(chan signal.Filter, 1)}
	k.w.signals, k.w.pollFn = bus, func() time.Duration { return time.Hour }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { k.w.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	if f := <-bus.filter; f.Connection != "gl-acme" || !slices.Equal(f.Sources, []signal.Source{signal.SourceGitLab}) {
		t.Fatalf("filter = %+v, want gitlab on gl-acme", f)
	}
}

// A merge request URL is on the watcher's instance, under its path.
func TestGitLabMRURL(t *testing.T) {
	gl, _ := codehost.NewGitLab("https://git.example.com/gitlab", "tok", nil)
	w := &prWatcher{gl: gl}
	for raw, want := range map[string]string{
		"https://git.example.com/gitlab/acme/ops/app/-/merge_requests/7":       "acme/ops/app!7",
		"https://GIT.example.com/gitlab/acme/app/-/merge_requests/12/diffs":    "acme/app!12",
		"https://git.example.com/acme/app/-/merge_requests/7":                  "",
		"https://gitlab.com/gitlab/acme/app/-/merge_requests/7":                "",
		"https://git.example.com/gitlab/acme/app/-/issues/7":                   "",
		"https://git.example.com/gitlab/acme/app/-/merge_requests/x":           "",
		"https://github.com/acme/app/pull/5":                                   "",
		"https://git.example.com/gitlab/acme/../app/-/merge_requests/7":        "",
		"https://git.example.com/gitlab/acme/app/-/merge_requests/0":           "",
		"https://git.example.com/gitlab/acme/ops/app/-/merge_requests/7#note1": "acme/ops/app!7",
	} {
		project, iid, err := w.gitlabMR(raw)
		got := ""
		if err == nil {
			got = mrKey(project, iid)
		}
		if got != want {
			t.Errorf("gitlabMR(%s) = %q (%v), want %q", raw, got, err, want)
		}
	}
}

// countingMRReader counts the merge requests a watcher reads, by key, and
// its job reads.
type countingMRReader struct {
	mrReader
	mu    sync.Mutex
	reads map[string]int
	jobs  int
}

func (r *countingMRReader) MergeRequest(ctx context.Context, project string, iid int) (codehost.MergeRequest, error) {
	r.mu.Lock()
	if r.reads == nil {
		r.reads = map[string]int{}
	}
	r.reads[mrKey(project, iid)]++
	r.mu.Unlock()
	return r.mrReader.MergeRequest(ctx, project, iid)
}

func (r *countingMRReader) PipelineJobs(ctx context.Context, project string, id int64) ([]codehost.Job, error) {
	r.mu.Lock()
	r.jobs++
	r.mu.Unlock()
	return r.mrReader.PipelineJobs(ctx, project, id)
}

func (r *countingMRReader) total() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, c := range r.reads {
		n += c
	}
	return n
}

// A merge moves a unit of Jam's own to done on GitLab too, by who merged it.
func TestPRWatcherGitLabMergeMovesAnOwnUnitToDone(t *testing.T) {
	k := newGLKit(t)
	own := k.addOwnUnit(k.acme, k.log.ID, k.url)
	k.gl.AddMergeRequest(codehosttest.GLMergeRequest{IID: 7, Title: "Fix the thing", State: "merged", By: glBob})
	k.tick()
	k.tick()
	if got := k.status(own); got != jam.UnitDone {
		t.Fatalf("status = %s, want done after the merge", got)
	}
	evs := k.units.Events(own, 0, 100)
	if i := slices.IndexFunc(evs, func(ev jam.UnitEvent) bool { return ev.ID == "mr:acme/ops/app!7:done" }); i < 0 || k.ic.PartyOf(ident.ID(evs[i].Actor)).Label != "bob" {
		t.Fatalf("events = %+v, want the move to done, by bob", evs)
	}
	if got := k.status(k.unit); got != jam.UnitInReview {
		t.Fatalf("tracker-backed unit's status = %s, want in-review", got)
	}
}

// A unit of Jam's own with two merge requests on GitLab stays open when the
// first merges and moves to done when the second does.
func TestPRWatcherGitLabMergeMovesAnOwnUnitOnItsLastOpenMR(t *testing.T) {
	k := newGLKit(t)
	own := k.addOwnUnit(k.acme, k.log.ID, k.url)
	k.reportPR(own, k.gl.MRWebURL(8))
	k.gl.AddMergeRequest(codehosttest.GLMergeRequest{IID: 8, Title: "Fix the other thing", By: glBob})
	k.gl.AddMergeRequest(codehosttest.GLMergeRequest{IID: 7, Title: "Fix the thing", State: "merged", By: glBob})
	k.tick()
	if got := k.status(own); got == jam.UnitDone {
		t.Fatalf("status = %s, want not done while !8 is open", got)
	}
	k.gl.AddMergeRequest(codehosttest.GLMergeRequest{IID: 8, Title: "Fix the other thing", State: "merged", By: glBob})
	k.tick()
	if got, moves := k.status(own), k.doneMoves(own); got != jam.UnitDone || !slices.Equal(moves, []string{"mr:acme/ops/app!8:done"}) {
		t.Fatalf("status %s, moves to done %v: want done once, by !8's merge", got, moves)
	}
}
