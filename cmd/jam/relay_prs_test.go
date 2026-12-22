package main

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/githubissues"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/tracker"
	"github.com/aethons-tools/cove/internal/tracker/trackertest"
)

// loggedUnits is a MemUnitStore whose units' work logs the test sets (no
// event sets a unit's log), and whose next appends can be made to fail.
type loggedUnits struct {
	*jam.MemUnitStore
	mu    sync.Mutex
	logs  map[ident.ID]ident.ID
	fails int // appends left to fail
	reads int // Events reads left to fail, reading none
	moves int // AppendAts left to move the unit on first, so they find it moved
	ats   int // AppendAts made
}

func (u *loggedUnits) withLog(s jam.UnitState) jam.UnitState {
	u.mu.Lock()
	defer u.mu.Unlock()
	s.Log = u.logs[s.ID]
	return s
}

func (u *loggedUnits) List(f jam.UnitFilter) []jam.UnitState {
	out := u.MemUnitStore.List(f)
	for i := range out {
		out[i] = u.withLog(out[i])
	}
	return out
}

func (u *loggedUnits) Unit(id ident.ID) (jam.UnitState, bool) {
	s, ok := u.MemUnitStore.Unit(id)
	return u.withLog(s), ok
}

func (u *loggedUnits) Events(unit ident.ID, afterSeq int64, limit int) []jam.UnitEvent {
	u.mu.Lock()
	if u.reads > 0 {
		u.reads--
		u.mu.Unlock()
		return nil
	}
	u.mu.Unlock()
	return u.MemUnitStore.Events(unit, afterSeq, limit)
}

var errAppendFailed = errors.New("append failed")

func (u *loggedUnits) Append(ctx context.Context, unit ident.ID, evs ...jam.UnitEvent) (jam.UnitState, error) {
	u.mu.Lock()
	if u.fails > 0 {
		u.fails--
		u.mu.Unlock()
		return jam.UnitState{}, errAppendFailed
	}
	u.mu.Unlock()
	return u.MemUnitStore.Append(ctx, unit, evs...)
}

func (u *loggedUnits) AppendAt(ctx context.Context, unit ident.ID, seq int64, evs ...jam.UnitEvent) (jam.UnitState, error) {
	u.mu.Lock()
	u.ats++
	move := u.moves > 0
	if move {
		u.moves--
	}
	u.mu.Unlock()
	if move {
		if _, err := u.MemUnitStore.Append(ctx, unit, jam.NewUnitEvent(jam.UnitSourceJam, time.Now(), jam.UnitReportedData{State: jam.ReportInReview})); err != nil {
			return jam.UnitState{}, err
		}
	}
	return u.MemUnitStore.AppendAt(ctx, unit, seq, evs...)
}

// prKit is relayKit's ticket session on ACME-7, whose unit in project
// acme has a pull request reported, on a fake GitHub (repo acme/app) read
// with connection gh-acme.
type prKit struct {
	*relayKit
	gh    *trackertest.GitHub
	log   jam.Channel
	units *loggedUnits
	unit  ident.ID
	acme  ident.ID
	gate  *tracker.Gate
	w     *prWatcher
}

func newPRKit(t *testing.T) *prKit {
	t.Helper()
	k := &prKit{relayKit: newRelayKit(t), gh: trackertest.NewGitHub(t, "acme/app", "jam-bot"), gate: tracker.NewGate()}
	var err error
	if k.log, err = k.ticketChannel(); err != nil {
		t.Fatal(err)
	}
	k.acme, _ = jam.ProjectIDOf(k.st, "acme")
	k.units = &loggedUnits{MemUnitStore: jam.NewMemUnitStore(nil, nil), logs: map[ident.ID]ident.ID{}}
	k.unit = k.addUnit(k.acme, "ACME-7", k.log.ID, prURL)
	k.gh.AddPull(trackertest.GHPull{Number: 5, Title: "Fix the thing"})
	k.w = k.watcher()
	return k
}

// addUnit creates a unit in project with its work log, and reports pr for it.
func (k *prKit) addUnit(project ident.ID, key string, log ident.ID, pr string) ident.ID {
	k.t.Helper()
	ctx := context.Background()
	u, err := k.units.Create(ctx, project, &jam.UnitRef{Connection: "linear", Key: key}, false)
	if err != nil {
		k.t.Fatal(err)
	}
	k.units.logs[u.ID] = log
	if _, err := k.units.Append(ctx, u.ID, jam.NewUnitEvent(jam.UnitSourceJam, time.Now(), jam.UnitReportedData{State: jam.ReportInReview, PR: pr})); err != nil {
		k.t.Fatal(err)
	}
	return u.ID
}

// watcher is a new PR watcher over the kit's stores, reading acme's units:
// a fresh one is a restart.
func (k *prKit) watcher() *prWatcher {
	k.t.Helper()
	gh, err := githubissues.NewReader(trackertest.Token, k.gh.HTTPClient())
	if err != nil {
		k.t.Fatal(err)
	}
	return &prWatcher{conn: "gh-acme", source: "con_ghacme", projects: func() []ident.ID { return []ident.ID{k.acme} },
		units: k.units, store: k.st, dir: k.dir, ic: k.ic, gh: gh, gate: k.gate}
}

func (k *prKit) tick() {
	k.t.Helper()
	if err := k.w.Tick(context.Background()); err != nil {
		k.t.Fatalf("Tick: %v", err)
	}
}

// entries is the work log's PR entries, oldest first.
func (k *prKit) entries() []intercom.Squawk {
	var out []intercom.Squawk
	for _, m := range k.lg.ChannelBefore(k.log.ID, math.MaxInt64, 100) {
		if strings.HasPrefix(m.ID, "pr:") {
			out = append(out, m)
		}
	}
	return out
}

// events is the unit's PR watcher events, oldest first.
func (k *prKit) events() []jam.UnitEvent {
	var out []jam.UnitEvent
	for _, ev := range k.units.Events(k.unit, 0, 100) {
		if ev.Kind == jam.KindPRObserved || ev.Kind == jam.KindPRReviewed {
			out = append(out, ev)
		}
	}
	return out
}

func (k *prKit) pr() jam.UnitPR {
	u, _ := k.units.Unit(k.unit)
	return u.PRs[0]
}

// wantOnce checks that the work log's PR entries, and the unit's PR events
// other than a title's, are ids in order: each entry with its event.
func (k *prKit) wantOnce(ids ...string) {
	k.t.Helper()
	es := k.entries()
	var got []string
	var evs []jam.UnitEvent
	for _, ev := range k.events() {
		if ev.Source != "con_ghacme" {
			k.t.Fatalf("event %s from %q, want con_ghacme", ev.ID, ev.Source)
		}
		if strings.HasPrefix(ev.ID, "pr:") { // not a title's
			got, evs = append(got, ev.ID), append(evs, ev)
		}
	}
	if len(got) != len(ids) || len(es) != len(ids) {
		k.t.Fatalf("events %v, entries %d: want each of %v once", got, len(es), ids)
	}
	for i, id := range ids {
		if got[i] != id || es[i].ID != id {
			k.t.Fatalf("event %d = %s, entry %d = %s: want %s", i, got[i], i, es[i].ID, id)
		}
		if evs[i].Actor != string(es[i].From) {
			k.t.Fatalf("event %s by %q, its entry from %q: want the same", id, evs[i].Actor, es[i].From)
		}
	}
}

// A review, a merge and a close each append one event and post one entry,
// with the same id, even across a re-poll and a restart.
func TestPRWatcherReviewsAndMergeOnce(t *testing.T) {
	k := newPRKit(t)
	ann, bot := trackertest.GHUser{Login: "ann", ID: 7}, trackertest.GHUser{Login: "review-bot[bot]", ID: 9, Bot: true}
	k.gh.AddReview(trackertest.GHReview{ID: 101, Pull: 5, State: "CHANGES_REQUESTED", User: ann})
	k.gh.AddReview(trackertest.GHReview{ID: 102, Pull: 5, State: "PENDING", User: ann})
	k.tick()
	k.wantOnce("pr:acme/app#5:review:101")
	es := k.entries()
	if !strings.HasPrefix(es[0].Body, "requested changes on pull request [#5: Fix the thing](https://github.com/acme/app/pull/5#pullrequestreview-101") {
		t.Fatalf("entry = %q", es[0].Body)
	}
	if got := k.ic.PartyOf(es[0].From).Label; got != "ann" {
		t.Fatalf("changes requested by %q, want ann", got)
	}
	ev := k.events()[0]
	if d, ok := ev.Data.(jam.PRReviewedData); !ok || d.URL != prURL || d.Review != "101" || d.Outcome != "changes_requested" || !strings.HasSuffix(d.Link, "#pullrequestreview-101") {
		t.Fatalf("pr.reviewed = %+v", ev.Data)
	}
	// The first read records the PR's title, with no entry.
	if p := k.pr(); p.Title != "Fix the thing" || p.State != jam.PROpen {
		t.Fatalf("PR = %+v, want its title recorded", p)
	}
	n := len(k.units.Events(k.unit, 0, 100))

	// A re-poll, and a restart, append and post nothing.
	k.tick()
	k.w = k.watcher()
	k.tick()
	k.wantOnce("pr:acme/app#5:review:101")
	if got := len(k.units.Events(k.unit, 0, 100)); got != n {
		t.Fatalf("after a re-poll and a restart: %d events, want %d", got, n)
	}

	k.gh.AddReview(trackertest.GHReview{ID: 103, Pull: 5, State: "APPROVED", User: bot})
	k.gh.AddPull(trackertest.GHPull{Number: 5, Title: "Fix the thing", Merged: true, MergedBy: ann, ClosedBy: ann, MergeCommit: "c0ffee"})
	k.tick()
	k.tick()
	k.wantOnce("pr:acme/app#5:review:101", "pr:acme/app#5:review:103", "pr:acme/app#5:merged")
	if es := k.entries(); es[2].Body != "merged pull request [#5: Fix the thing](https://github.com/acme/app/pull/5)" || k.ic.PartyOf(es[2].From).Label != "ann" {
		t.Fatalf("merge entry = %+v", es[2])
	}
	if p := k.pr(); p.State != jam.PRMerged || p.Number != 5 || p.MergeCommit != "c0ffee" {
		t.Fatalf("PR = %+v, want merged, with its merge commit", p)
	}
	evs := k.events()
	if d := evs[len(evs)-1].Data.(jam.PRObservedData); d.State != jam.PRMerged || d.MergeCommit != "c0ffee" {
		t.Fatalf("pr.observed = %+v, want the merge commit", d)
	}
}

func TestPRWatcherClosedOnce(t *testing.T) {
	k := newPRKit(t)
	k.gh.AddPull(trackertest.GHPull{Number: 5, Title: "Fix [the] thing", Closed: true, ClosedBy: trackertest.GHUser{Login: "bob-gh", ID: 8}})
	k.tick()
	k.w = k.watcher()
	k.tick()
	k.wantOnce("pr:acme/app#5:closed")
	if es := k.entries(); es[0].Body != `closed pull request [#5: Fix \[the\] thing](https://github.com/acme/app/pull/5) without merging` {
		t.Fatalf("entry = %q", es[0].Body)
	}
	if p := k.pr(); p.State != jam.PRClosed || p.Title != "Fix [the] thing" {
		t.Fatalf("PR = %+v, want closed", p)
	}
}

// A merge, recorded, tells merged of the PR and its merge commit, once; a
// close tells it nothing.
func TestPRWatcherTellsOfAMerge(t *testing.T) {
	type merge struct {
		project ident.ID
		repo    string
		n       int
		commit  string
	}
	var got []merge
	ann := trackertest.GHUser{Login: "ann", ID: 7}
	k := newPRKit(t)
	k.w.merged = func(_ context.Context, project ident.ID, repo string, n int, commit string) {
		got = append(got, merge{project, repo, n, commit})
	}
	k.tick()
	k.gh.AddPull(trackertest.GHPull{Number: 5, Title: "Fix the thing", Merged: true, MergedBy: ann, ClosedBy: ann, MergeCommit: "c0ffee"})
	k.tick()
	k.tick()
	if want := []merge{{k.acme, "acme/app", 5, "c0ffee"}}; !slices.Equal(got, want) {
		t.Fatalf("merged = %+v; want %+v", got, want)
	}

	k = newPRKit(t)
	k.w.merged = func(context.Context, ident.ID, string, int, string) { t.Error("merged told of a close") }
	k.gh.AddPull(trackertest.GHPull{Number: 5, Title: "Fix the thing", Closed: true, ClosedBy: ann})
	k.tick()
}

// A crash between posting a merge and appending it: the next read appends
// it, and the log refuses the entry a second time.
func TestPRWatcherAppendsAfterAFailedAppend(t *testing.T) {
	k := newPRKit(t)
	k.tick() // the title
	k.gh.AddPull(trackertest.GHPull{Number: 5, Title: "Fix the thing", Merged: true, MergedBy: trackertest.GHUser{Login: "ann", ID: 7}})
	k.units.fails = 1
	if err := k.w.Tick(context.Background()); !errors.Is(err, errAppendFailed) {
		t.Fatalf("Tick = %v, want the failed append", err)
	}
	if n := len(k.entries()); n != 1 {
		t.Fatalf("%d entries, want the merge posted", n)
	}
	if p := k.pr(); p.State != jam.PROpen {
		t.Fatalf("PR = %+v, want still open", p)
	}
	k.w = k.watcher()
	k.tick()
	k.wantOnce("pr:acme/app#5:merged")
	if p := k.pr(); p.State != jam.PRMerged {
		t.Fatalf("PR = %+v, want merged", p)
	}
}

// A title that changed while the PR is open is one pr.observed, with no
// entry.
func TestPRWatcherObservesATitle(t *testing.T) {
	k := newPRKit(t)
	k.tick()
	// An open PR's merge_commit_sha is a test merge's, which isn't read.
	k.gh.AddPull(trackertest.GHPull{Number: 5, Title: "Fix the other thing", MergeCommit: "test-merge"})
	k.tick()
	k.tick()
	var titles []string
	for _, ev := range k.events() {
		d := ev.Data.(jam.PRObservedData)
		if d.State != jam.PROpen || d.URL != prURL || d.Number != 5 || d.MergeCommit != "" {
			t.Fatalf("pr.observed = %+v", d)
		}
		titles = append(titles, d.Title)
	}
	if strings.Join(titles, "|") != "Fix the thing|Fix the other thing" || len(k.entries()) != 0 {
		t.Fatalf("titles observed = %q, entries %d: want each title once, and no entry", titles, len(k.entries()))
	}
	if p := k.pr(); p.Title != "Fix the other thing" {
		t.Fatalf("PR = %+v", p)
	}
}

// It reads the units of its projects only.
func TestPRWatcherReadsItsProjectsUnits(t *testing.T) {
	k := newPRKit(t)
	other := k.addUnit("prj_other", "ACME-8", k.log.ID, "https://github.com/acme/app/pull/6")
	k.gh.AddPull(trackertest.GHPull{Number: 6, Title: "Elsewhere"})
	r := &countingReader{pullReader: k.w.gh}
	k.w.gh = r
	k.tick()
	if r.reads[prKey("acme/app", 5)] != 1 || r.total() != 1 {
		t.Fatalf("reads = %v, want #5 only", r.reads)
	}
	if u, _ := k.units.Unit(other); u.PRs[0].Title != "" {
		t.Fatalf("the other project's PR = %+v: read", u.PRs[0])
	}
}

// rateLimited is a reader whose every call hits a rate limit.
type rateLimited struct {
	pullReader
	calls int
}

func (r *rateLimited) PullRequest(context.Context, string, int) (githubissues.PullRequest, error) {
	r.calls++
	return githubissues.PullRequest{}, &tracker.RateLimitError{Service: tracker.KindGitHub, RetryAfter: time.Hour}
}

// A rate limit closes the connection's gate, which every caller on it
// shares; while it is closed, the watcher makes no call, and holds what a
// signal names for the read after it.
func TestPRWatcherSharesTheGate(t *testing.T) {
	k := newPRKit(t)
	rl := &rateLimited{pullReader: k.w.gh}
	k.w.gh = rl
	var e *tracker.RateLimitError
	if err := k.w.Tick(context.Background()); !errors.As(err, &e) {
		t.Fatalf("Tick = %v, want the rate limit", err)
	}
	if !k.gate.Until().After(time.Now()) {
		t.Fatal("the rate limit didn't close the connection's gate")
	}
	if err := k.w.Signaled(context.Background(), []signal.Signal{ghSignal("s1", "acme/app", "pull_request_review", 5)}); err != nil {
		t.Fatal(err)
	}
	k.tick()
	if rl.calls != 1 {
		t.Fatalf("%d calls, want none after the rate limit", rl.calls)
	}
	if _, held := k.w.heldUntil(); !held {
		t.Fatal("the signaled PR isn't held for the read after the rate limit")
	}

	// Another caller's rate limit holds the watcher too.
	k2 := newPRKit(t)
	r := &countingReader{pullReader: k2.w.gh}
	k2.w.gh = r
	_ = k2.gate.Do(context.Background(), tracker.PriorityImport, func(context.Context) error {
		return &tracker.RateLimitError{Service: tracker.KindGitHub, RetryAfter: time.Hour}
	})
	k2.tick()
	if r.total() != 0 {
		t.Fatalf("reads = %v during another caller's rate limit, want none", r.reads)
	}
}

// A burst of signals that name a watched PR is one read of it.
func TestPRWatcherReadsASignaledPROnce(t *testing.T) {
	k := newPRKit(t)
	r := &countingReader{pullReader: k.w.gh}
	k.w.gh = r
	k.gh.AddReview(trackertest.GHReview{ID: 300, Pull: 5, State: "APPROVED", User: trackertest.GHUser{Login: "ann", ID: 7}})
	burst := []signal.Signal{
		ghSignal("s1", "acme/app", "pull_request_review", 5),
		ghSignal("s2", "Acme/App", "pull_request_review_comment", 5),
		ghSignal("s3", "acme/app", "check_suite", 0, 5, 9),
		ghSignal("s4", "acme/app", "pull_request_review", 6),
	}
	if err := k.w.Signaled(context.Background(), burst); err != nil {
		t.Fatal(err)
	}
	if n := r.total(); n != 1 {
		t.Fatalf("reads = %v, want one of #5", r.reads)
	}
	k.wantOnce("pr:acme/app#5:review:300")
}

// Run reads at once, then on a signal long before its next poll.
func TestPRWatcherRun(t *testing.T) {
	k := newPRKit(t)
	r := &countingReader{pullReader: k.w.gh}
	k.w.gh = r
	bus := &fakeBus{ch: make(chan signal.Signal, 8), filter: make(chan signal.Filter, 1)}
	k.w.signals, k.w.pollFn, k.w.settle = bus, func() time.Duration { return time.Hour }, 20*time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { k.w.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	if f := <-bus.filter; f.Connection != "gh-acme" || len(f.Sources) != 1 || f.Sources[0] != signal.SourceGitHub {
		t.Fatalf("filter = %+v, want github on gh-acme", f)
	}
	waitFor(t, func() bool { return len(k.events()) == 1 }) // the first poll, which records the title
	k.gh.AddReview(trackertest.GHReview{ID: 400, Pull: 5, State: "APPROVED", User: trackertest.GHUser{Login: "ann", ID: 7}})
	bus.Publish(ghSignal("s1", "acme/app", "pull_request_review", 5))
	waitFor(t, func() bool { return len(k.entries()) == 1 })
	if n := r.total(); n != 2 {
		t.Fatalf("reads = %v, want the first poll and the signal's", r.reads)
	}
}

func TestPRWatcherIntervalFollowsHealth(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	h := signal.NewHealth(func() time.Time { return now })
	w := &prWatcher{conn: "gh-acme", pollFn: func() time.Duration { return 30 * time.Second }, backstop: 10 * time.Minute, health: h}
	if got := w.interval(); got != 30*time.Second {
		t.Fatalf("no signal yet: %v, want the poll-interval", got)
	}
	h.Observe(ghSignal("s1", "acme/app", "push", 0))
	if got := w.interval(); got != 10*time.Minute {
		t.Fatalf("healthy: %v, want the backstop", got)
	}
	if got := (&prWatcher{}).interval(); got != time.Minute {
		t.Fatalf("defaults: %v, want a minute", got)
	}
}

// countingReader counts the pull requests a watcher reads, by "repo#n".
type countingReader struct {
	pullReader
	mu    sync.Mutex
	reads map[string]int
}

func (r *countingReader) PullRequest(ctx context.Context, repo string, n int) (githubissues.PullRequest, error) {
	r.mu.Lock()
	if r.reads == nil {
		r.reads = map[string]int{}
	}
	r.reads[prKey(repo, n)]++
	r.mu.Unlock()
	return r.pullReader.PullRequest(ctx, repo, n)
}

// total is how many reads there were.
func (r *countingReader) total() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, c := range r.reads {
		n += c
	}
	return n
}

// ghSignal is a github signal on connection gh-acme.
func ghSignal(id, repo, event string, number int, numbers ...int) signal.Signal {
	return signal.Signal{V: signal.Version, ID: id, At: time.Now(), Source: signal.SourceGitHub, Connection: "gh-acme",
		GitHub: &signal.GitHub{Repo: repo, Event: event, Number: number, Numbers: numbers}}
}

// fakeBus is a Bus whose one subscriber's channel the test feeds.
type fakeBus struct {
	ch     chan signal.Signal
	filter chan signal.Filter
	once   sync.Once
}

func (b *fakeBus) Publish(s signal.Signal) { b.ch <- s }

func (b *fakeBus) Subscribe(f signal.Filter) (<-chan signal.Signal, func()) {
	b.filter <- f
	return b.ch, func() { b.once.Do(func() { close(b.ch) }) }
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); {
		if time.Now().After(end) {
			t.Fatal("timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

const prURL = "https://github.com/acme/app/pull/5"

// limitingReader is a reader whose first read lets another caller on the
// connection hit a rate limit, mid-poll, and closes read once it is made.
type limitingReader struct {
	*countingReader
	gate *tracker.Gate
	once sync.Once
	read chan struct{}
}

func (r *limitingReader) PullRequest(ctx context.Context, repo string, n int) (githubissues.PullRequest, error) {
	first := false
	r.once.Do(func() {
		first = true
		_ = r.gate.Do(ctx, tracker.PriorityImport, func(context.Context) error {
			return &tracker.RateLimitError{Service: tracker.KindGitHub, RetryAfter: time.Hour}
		})
	})
	pr, err := r.countingReader.PullRequest(ctx, repo, n)
	if first {
		close(r.read)
	}
	return pr, err
}

// Another caller's rate limit in the middle of a poll holds the watcher's
// next call in the gate: it makes none until the limit lifts or the
// poll's context ends.
func TestPRWatcherWaitsForARateLimitMidPoll(t *testing.T) {
	k := newPRKit(t)
	k.addUnit(k.acme, "ACME-8", k.log.ID, "https://github.com/acme/app/pull/6")
	k.gh.AddPull(trackertest.GHPull{Number: 6, Title: "Another"})
	r := &limitingReader{countingReader: &countingReader{pullReader: k.w.gh}, gate: k.gate, read: make(chan struct{})}
	k.w.gh = r
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- k.w.Tick(ctx) }()
	select {
	case <-r.read:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the first read")
	}
	// The poll is held in the gate: it doesn't end until its context does.
	select {
	case err := <-done:
		t.Fatalf("Tick = %v while the gate is closed, want it held", err)
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("Tick = %v, want the poll's context to end it", err)
	}
	if n := r.total(); n != 1 {
		t.Fatalf("reads = %v, want only the one before the rate limit", r.reads)
	}
}

// A PR that leaves the watcher's scope while open is forgotten at the next
// read.
func TestPRWatcherForgetsAPROutOfScope(t *testing.T) {
	k := newPRKit(t)
	k.tick()
	if len(k.w.posted) != 1 {
		t.Fatalf("posted = %v, want #5's entry", k.w.posted)
	}
	k.w.projects = func() []ident.ID { return nil }
	k.tick()
	if len(k.w.posted) != 0 {
		t.Fatalf("posted = %v after #5 left the scope, want none", k.w.posted)
	}
}
