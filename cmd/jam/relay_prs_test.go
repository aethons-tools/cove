package main

import (
	"context"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/githubissues"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/tracker"
	"github.com/aethons-tools/cove/internal/tracker/trackertest"
)

// prKit is relayKit's ticket session on ACME-7 with a pull request reported
// for its unit, on a fake GitHub (repo acme/app).
type prKit struct {
	*relayKit
	gh  *trackertest.GitHub
	log jam.Channel
	w   *prWatcher
}

const prURL = "https://github.com/acme/app/pull/5"

func newPRKit(t *testing.T) *prKit {
	t.Helper()
	k := &prKit{relayKit: newRelayKit(t), gh: trackertest.NewGitHub(t, "acme/app", "jam-bot")}
	var err error
	if k.log, err = k.ticketChannel(); err != nil {
		t.Fatal(err)
	}
	if err := k.st.ReportUnit(k.log.ID, jam.ReportInReview, prURL, time.Now()); err != nil {
		t.Fatal(err)
	}
	k.gh.AddPull(trackertest.GHPull{Number: 5, Title: "Fix the thing"})
	k.w = k.watcher()
	return k
}

// watcher is a new PR watcher over the kit's store: a fresh one is a restart.
func (k *prKit) watcher() *prWatcher {
	k.t.Helper()
	gh, err := githubissues.NewReader(trackertest.Token, k.gh.HTTPClient())
	if err != nil {
		k.t.Fatal(err)
	}
	return &prWatcher{store: k.st, dir: k.dir, ic: k.ic, gh: gh}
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

func (k *prKit) tick() {
	k.t.Helper()
	if err := k.w.Tick(context.Background()); err != nil {
		k.t.Fatalf("Tick: %v", err)
	}
}

func (k *prKit) pr() jam.UnitPR {
	u, _ := k.st.WorkUnit(k.log.ID)
	return u.PRs[0]
}

func TestPRWatcherPostsReviewsAndMergeOnce(t *testing.T) {
	k := newPRKit(t)
	ann, bot := trackertest.GHUser{Login: "ann", ID: 7}, trackertest.GHUser{Login: "review-bot[bot]", ID: 9, Bot: true}
	k.gh.AddReview(trackertest.GHReview{Pull: 5, State: "COMMENTED", User: bot})
	k.gh.AddReview(trackertest.GHReview{Pull: 5, State: "CHANGES_REQUESTED", User: ann})
	k.gh.AddReview(trackertest.GHReview{Pull: 5, State: "PENDING", User: ann})
	k.tick()

	es := k.entries()
	if len(es) != 2 {
		t.Fatalf("entries = %+v, want the two submitted reviews", es)
	}
	for i, want := range []string{"commented on pull request [#5: Fix the thing](https://github.com/acme/app/pull/5#pullrequestreview-", "requested changes on pull request [#5: Fix the thing](https://github.com/acme/app/pull/5#pullrequestreview-"} {
		if !strings.HasPrefix(es[i].Body, want) {
			t.Fatalf("entry %d = %q, want it to start %q", i, es[i].Body, want)
		}
		if isSession(es[i].From) || jam.IsNotice(es[i].ID) {
			t.Fatalf("entry %d is from %s (%s): want the reviewer's account, which wakes the worker", i, es[i].From, es[i].ID)
		}
	}
	if got := k.ic.PartyOf(es[1].From).Label; got != "ann" {
		t.Fatalf("changes requested by %q, want ann", got)
	}
	// A Jam note: mirrored to the issue as the reviewer.
	wantSurfaces(t, "review entry", k.trk.Surfaces("linear", es[1]), map[string]string{"linear:ACME-7": "ann: "})
	if p := k.pr(); p.Title != "Fix the thing" || p.State != jam.PROpen {
		t.Fatalf("PR = %+v, want its title recorded", p)
	}

	// A re-poll, and a restart, post nothing new.
	k.tick()
	k.w = k.watcher()
	k.tick()
	if n := len(k.entries()); n != 2 {
		t.Fatalf("after a re-poll and a restart: %d entries, want 2", n)
	}

	k.gh.AddReview(trackertest.GHReview{Pull: 5, State: "APPROVED", User: bot})
	k.gh.AddPull(trackertest.GHPull{Number: 5, Title: "Fix the thing", Merged: true, MergedBy: ann, ClosedBy: ann})
	k.tick()
	es = k.entries()
	if len(es) != 4 || !strings.HasPrefix(es[2].Body, "approved pull request [#5") || es[3].Body != "merged pull request [#5: Fix the thing](https://github.com/acme/app/pull/5)" {
		t.Fatalf("entries = %+v, want the approval then the merge", es)
	}
	if got := k.ic.PartyOf(es[3].From).Label; got != "ann" {
		t.Fatalf("merged by %q, want ann", got)
	}
	if p := k.pr(); p.State != jam.PRMerged {
		t.Fatalf("PR = %+v, want merged", p)
	}

	// A crash after posting but before recording: the store still says open.
	// The log already holds each entry: no repeat.
	if err := k.st.SetUnitPR(k.log.ID, prURL, jam.PRStatus{Title: "Fix the thing", State: jam.PROpen}); err != nil {
		t.Fatal(err)
	}
	k.w = k.watcher()
	k.tick()
	if n := len(k.entries()); n != 4 {
		t.Fatalf("after a crash before recording: %d entries, want 4", n)
	}
	if p := k.pr(); p.State != jam.PRMerged {
		t.Fatalf("PR = %+v, want it recorded again", p)
	}
}

func TestPRWatcherClosed(t *testing.T) {
	k := newPRKit(t)
	k.gh.AddPull(trackertest.GHPull{Number: 5, Title: "Fix [the] thing", Closed: true, ClosedBy: trackertest.GHUser{Login: "bob-gh", ID: 8}})
	k.tick()
	es := k.entries()
	if len(es) != 1 || es[0].Body != `closed pull request [#5: Fix \[the\] thing](https://github.com/acme/app/pull/5) without merging` {
		t.Fatalf("entries = %+v, want the close", es)
	}
	if p := k.pr(); p.State != jam.PRClosed {
		t.Fatalf("PR = %+v, want closed", p)
	}
}

// A PR the token can't read, or that isn't on GitHub, is skipped: the
// others are still watched.
func TestPRWatcherSkipsUnreadable(t *testing.T) {
	k := newPRKit(t)
	for _, u := range []string{"https://github.com/other/repo/pull/1", "https://gitlab.com/acme/app/-/merge_requests/2"} {
		if err := k.st.ReportUnit(k.log.ID, jam.ReportInReview, u, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	k.gh.AddReview(trackertest.GHReview{Pull: 5, State: "APPROVED", User: trackertest.GHUser{Login: "ann", ID: 7}})
	k.tick()
	if es := k.entries(); len(es) != 1 {
		t.Fatalf("entries = %+v, want PR 5's approval", es)
	}
}

func TestPRReaderChoice(t *testing.T) {
	gh, err := githubissues.NewReader("t", nil)
	if err != nil {
		t.Fatal(err)
	}
	var opened string
	open := func(conn string) (pullReader, error) { opened = conn; return gh, nil }
	ghTracker := trackertest.NewGitHub(t, "acme/board", "jam-bot").Client(t)
	if r, ok, err := prReader("", ghTracker, open); err != nil || !ok || r != pullReader(ghTracker) || opened != "" {
		t.Fatalf("github tracker: %v %v %v; want its own client", r, ok, err)
	}
	if _, ok, err := prReader("", &fakeLinearTracker{}, open); err != nil || ok {
		t.Fatalf("linear tracker without pull-requests: ok=%v %v; want no watcher", ok, err)
	}
	if r, ok, err := prReader("gh", &fakeLinearTracker{}, open); err != nil || !ok || r != pullReader(gh) || opened != "gh" {
		t.Fatalf("linear tracker with pull-requests: %v %v %v, opened %q", r, ok, err, opened)
	}
}

// fakeLinearTracker is a tracker that reads no pull requests.
type fakeLinearTracker struct{ tracker.Tracker }

// A review keeps the id it got when it was started: one left pending while a
// later review is posted, then submitted, is still posted (review-bot on #745).
func TestPRWatcherPostsAReviewSubmittedLate(t *testing.T) {
	k := newPRKit(t)
	ann, bot := trackertest.GHUser{Login: "ann", ID: 7}, trackertest.GHUser{Login: "review-bot[bot]", ID: 9, Bot: true}
	k.gh.AddReview(trackertest.GHReview{ID: 101, Pull: 5, State: "APPROVED", User: bot})
	k.tick()
	k.gh.AddReview(trackertest.GHReview{ID: 100, Pull: 5, State: "CHANGES_REQUESTED", User: ann})
	k.tick()
	k.w = k.watcher() // and across a restart, still once
	k.tick()
	es := k.entries()
	if len(es) != 2 || es[0].ID != "pr:acme/app#5:review:101" || es[1].ID != "pr:acme/app#5:review:100" || !strings.HasPrefix(es[1].Body, "requested changes") {
		t.Fatalf("entries = %+v, want 101's approval then 100's request for changes", es)
	}
}

// A project's PR watcher reads its own units' pull requests only, and posts
// each event to that unit's work log in the project.
func TestPRWatcherPostsToItsProjectsWorkLogs(t *testing.T) {
	k := newTwoProjects(t)
	gh := trackertest.NewGitHub(t, "acme/app", "jam-bot")
	urls := map[string]string{"alpha": "https://github.com/acme/app/pull/5", "beta": "https://github.com/acme/app/pull/6"}
	for name, n := range map[string]int{"alpha": 5, "beta": 6} {
		if err := k.st.ReportUnit(k.log(t, name).ID, jam.ReportInReview, urls[name], time.Now()); err != nil {
			t.Fatal(err)
		}
		gh.AddPull(trackertest.GHPull{Number: n, Title: "Fix " + name})
		gh.AddReview(trackertest.GHReview{Pull: n, State: "APPROVED", User: trackertest.GHUser{Login: "ann", ID: 7}})
	}
	r, err := githubissues.NewReader(trackertest.Token, gh.HTTPClient())
	if err != nil {
		t.Fatal(err)
	}
	w := &prWatcher{project: string(k.project["alpha"]), store: k.st, dir: k.dir, ic: k.ic, gh: r}
	if err := w.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	prEntries := func(name string) []string {
		var out []string
		for _, m := range k.lg.ChannelBefore(k.log(t, name).ID, math.MaxInt64, 100) {
			if strings.HasPrefix(m.ID, "pr:") {
				out = append(out, m.Body)
			}
		}
		return out
	}
	if es := prEntries("alpha"); len(es) != 1 || !strings.Contains(es[0], "#5: Fix alpha") {
		t.Fatalf("alpha's log = %q, want #5's approval", es)
	}
	if es := prEntries("beta"); len(es) != 0 {
		t.Fatalf("beta's log = %q: alpha's watcher read beta's unit", es)
	}
	if u, _ := k.st.WorkUnit(k.log(t, "beta").ID); u.PRs[0].Title != "" {
		t.Fatalf("beta's PR = %+v: alpha's watcher recorded it", u.PRs[0])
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

// counted makes w's reads counted.
func counted(w *prWatcher) *countingReader {
	r := &countingReader{pullReader: w.gh}
	w.gh = r
	return r
}

// ghSignal is a github signal on connection gh-acme.
func ghSignal(id, repo, event string, number int, numbers ...int) signal.Signal {
	return signal.Signal{V: signal.Version, ID: id, At: time.Now(), Source: signal.SourceGitHub, Connection: "gh-acme",
		GitHub: &signal.GitHub{Repo: repo, Event: event, Number: number, Numbers: numbers}}
}

// A burst of signals that name a watched PR is one read of it, which posts
// what it finds; a signal alone posts nothing.
func TestPRWatcherReadsASignaledPROnce(t *testing.T) {
	k := newPRKit(t)
	r := counted(k.w)
	k.gh.AddReview(trackertest.GHReview{ID: 300, Pull: 5, State: "APPROVED", User: trackertest.GHUser{Login: "ann", ID: 7}})
	burst := []signal.Signal{
		ghSignal("s1", "acme/app", "pull_request_review", 5),
		ghSignal("s2", "Acme/App", "pull_request_review_comment", 5),
		ghSignal("s3", "acme/app", "check_suite", 0, 5, 9),
	}
	if err := k.w.Signaled(context.Background(), burst); err != nil {
		t.Fatal(err)
	}
	if n := r.total(); n != 1 {
		t.Fatalf("reads = %v, want one of #5", r.reads)
	}
	if es := k.entries(); len(es) != 1 || es[0].ID != "pr:acme/app#5:review:300" {
		t.Fatalf("entries = %+v, want the approval", es)
	}
}

// A signal for a PR the watcher doesn't read, or for another project's
// PR, reads nothing.
func TestPRWatcherIgnoresSignalsForOtherPRs(t *testing.T) {
	k := newPRKit(t)
	r := counted(k.w)
	k.gh.AddReview(trackertest.GHReview{Pull: 5, State: "APPROVED", User: trackertest.GHUser{Login: "ann", ID: 7}})
	for _, s := range []signal.Signal{
		ghSignal("s1", "acme/app", "pull_request_review", 6),
		ghSignal("s2", "other/repo", "pull_request_review", 5),
		ghSignal("s3", "acme/app", "push", 0),
	} {
		if err := k.w.Signaled(context.Background(), []signal.Signal{s}); err != nil {
			t.Fatal(err)
		}
	}
	if n := r.total(); n != 0 || len(k.entries()) != 0 {
		t.Fatalf("reads = %v, entries = %+v: want none", r.reads, k.entries())
	}

	p := newTwoProjects(t)
	gh := trackertest.NewGitHub(t, "acme/app", "jam-bot")
	if err := p.st.ReportUnit(p.log(t, "beta").ID, jam.ReportInReview, "https://github.com/acme/app/pull/6", time.Now()); err != nil {
		t.Fatal(err)
	}
	gh.AddPull(trackertest.GHPull{Number: 6, Title: "Fix beta"})
	gr, err := githubissues.NewReader(trackertest.Token, gh.HTTPClient())
	if err != nil {
		t.Fatal(err)
	}
	cr := &countingReader{pullReader: gr}
	w := &prWatcher{project: string(p.project["alpha"]), store: p.st, dir: p.dir, ic: p.ic, gh: cr}
	if err := w.Signaled(context.Background(), []signal.Signal{ghSignal("s4", "acme/app", "pull_request_review", 6)}); err != nil {
		t.Fatal(err)
	}
	if n := cr.total(); n != 0 {
		t.Fatalf("alpha's watcher read %v: beta's PR", cr.reads)
	}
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

// Run reads a signaled PR at once, a burst in one read, and long before
// its next poll.
func TestPRWatcherRunReadsOnSignal(t *testing.T) {
	k := newPRKit(t)
	r := counted(k.w)
	bus := &fakeBus{ch: make(chan signal.Signal, 8), filter: make(chan signal.Filter, 1)}
	k.w.signals, k.w.conn, k.w.poll, k.w.settle = bus, "gh-acme", time.Hour, 20*time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { k.w.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	if f := <-bus.filter; f.Connection != "gh-acme" || len(f.Sources) != 1 || f.Sources[0] != signal.SourceGitHub {
		t.Fatalf("filter = %+v, want github on gh-acme", f)
	}
	waitFor(t, func() bool { return r.total() == 1 }) // the first poll
	k.gh.AddReview(trackertest.GHReview{ID: 400, Pull: 5, State: "APPROVED", User: trackertest.GHUser{Login: "ann", ID: 7}})
	bus.Publish(ghSignal("s1", "acme/app", "pull_request_review", 5))
	bus.Publish(ghSignal("s2", "acme/app", "pull_request_review", 5))
	waitFor(t, func() bool { return len(k.entries()) == 1 })
	time.Sleep(100 * time.Millisecond)
	if n := r.total(); n != 2 {
		t.Fatalf("reads = %v, want the first poll and one read for the burst", r.reads)
	}
}

// Run returns once ctx ends even when the bus closed its channel first,
// as a closed bus does.
func TestPRWatcherRunReturnsAfterTheBusCloses(t *testing.T) {
	k := newPRKit(t)
	bus := &fakeBus{ch: make(chan signal.Signal, 8), filter: make(chan signal.Filter, 1)}
	k.w.signals, k.w.conn, k.w.poll = bus, "gh-acme", time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { k.w.Run(ctx); close(done) }()
	<-bus.filter
	bus.once.Do(func() { close(bus.ch) })
	time.Sleep(50 * time.Millisecond) // Run sees batches close
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return")
	}
}

// A signal that comes during a rate limit is read once the limit passes,
// not left for the next poll.
func TestPRWatcherReadsASignalHeldByARateLimit(t *testing.T) {
	k := newPRKit(t)
	r := counted(k.w)
	bus := &fakeBus{ch: make(chan signal.Signal, 8), filter: make(chan signal.Filter, 1)}
	k.w.signals, k.w.conn, k.w.poll, k.w.settle = bus, "gh-acme", time.Hour, 10*time.Millisecond
	k.w.notBefore = time.Now().Add(300 * time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { k.w.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	<-bus.filter
	k.gh.AddReview(trackertest.GHReview{ID: 500, Pull: 5, State: "APPROVED", User: trackertest.GHUser{Login: "ann", ID: 7}})
	bus.Publish(ghSignal("s1", "acme/app", "pull_request_review", 5))
	time.Sleep(100 * time.Millisecond)
	if n := r.total(); n != 0 {
		t.Fatalf("reads = %v during the rate limit, want none", r.reads)
	}
	waitFor(t, func() bool { return len(k.entries()) == 1 })
	if n := r.total(); n != 1 {
		t.Fatalf("reads = %v, want one of #5 after the rate limit", r.reads)
	}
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

// The full poll runs every backstop while the connection's signals are
// healthy, and every poll-interval otherwise.
func TestPRWatcherIntervalFollowsHealth(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	h := signal.NewHealth(func() time.Time { return now })
	w := &prWatcher{conn: "gh-acme", poll: 30 * time.Second, backstop: 10 * time.Minute, health: h}
	if got := w.interval(); got != 30*time.Second {
		t.Fatalf("no signal yet: %v, want the poll-interval", got)
	}
	other := ghSignal("s0", "acme/app", "push", 0)
	other.Connection = "gh-other"
	h.Observe(other)
	if got := w.interval(); got != 30*time.Second {
		t.Fatalf("a signal on another connection: %v, want the poll-interval", got)
	}
	// A signal the watcher gets is observed, even one naming no PR it reads.
	if err := w.Signaled(context.Background(), []signal.Signal{ghSignal("s1", "acme/app", "push", 0)}); err != nil {
		t.Fatal(err)
	}
	if got := w.interval(); got != 10*time.Minute {
		t.Fatalf("healthy: %v, want the backstop", got)
	}
	now = now.Add(10*time.Minute + time.Second)
	if got := w.interval(); got != 30*time.Second {
		t.Fatalf("no signal for a backstop: %v, want the poll-interval", got)
	}
	if got := (&prWatcher{}).interval(); got != time.Minute {
		t.Fatalf("defaults: %v, want a minute", got)
	}
}

// As serve wires it, the watcher takes its signals from the bus and their
// health from the tracker lookup: a github signal naming its PR reads it at
// once, and the full poll then runs every backstop.
func TestPRWatcherOnTheBus(t *testing.T) {
	bus := memBus(t)
	trackers := newTrackerLookup(nil, 10*time.Minute)
	trackers.follow(t.Context(), bus)
	k := newPRKit(t)
	r := counted(k.w)
	k.w.signals, k.w.health, k.w.conn = bus, trackers.health, "gh-acme"
	k.w.poll, k.w.backstop, k.w.settle = 30*time.Second, 10*time.Minute, 20*time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { k.w.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	waitFor(t, func() bool { return r.total() == 1 }) // the first poll
	if got := k.w.interval(); got != 30*time.Second {
		t.Fatalf("no signal yet: interval %v, want the poll-interval", got)
	}
	k.gh.AddReview(trackertest.GHReview{ID: 400, Pull: 5, State: "APPROVED", User: trackertest.GHUser{Login: "ann", ID: 7}})
	time.Sleep(50 * time.Millisecond) // let Run subscribe
	bus.Publish(ghSignal("s1", "acme/app", "pull_request_review", 5))
	waitFor(t, func() bool { return r.total() == 2 }) // the signal's read, long before the poll's
	waitFor(t, func() bool { return len(k.entries()) == 1 })
	if got := k.w.interval(); got != 10*time.Minute {
		t.Fatalf("healthy: interval %v, want the backstop", got)
	}
}
