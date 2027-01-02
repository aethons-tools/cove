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

	"github.com/aethons-tools/cove/internal/codehost"
	"github.com/aethons-tools/cove/internal/codehost/codehosttest"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/signal"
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
	ats   int // AppendAts of a ci.changed made

	// gap runs once, before the next AppendAt, as another writer would
	// between the watcher's read and its append.
	gap func(unit ident.ID)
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
	if len(evs) > 0 && evs[0].Kind == jam.KindCIChanged {
		u.ats++
	}
	move := u.moves > 0
	if move {
		u.moves--
	}
	gap := u.gap
	u.gap = nil
	u.mu.Unlock()
	if gap != nil {
		gap(unit)
	}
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
	gh    *codehosttest.GitHub
	log   jam.Channel
	units *loggedUnits
	unit  ident.ID
	acme  ident.ID
	gate  *codehost.Gate
	w     *prWatcher
}

func newPRKit(t *testing.T) *prKit {
	t.Helper()
	k := &prKit{relayKit: newRelayKit(t), gh: codehosttest.NewGitHub(t, "acme/app", "jam-bot"), gate: codehost.NewGate()}
	var err error
	if k.log, err = k.ticketChannel(); err != nil {
		t.Fatal(err)
	}
	k.acme, _ = jam.ProjectIDOf(k.st, "acme")
	k.units = &loggedUnits{MemUnitStore: jam.NewMemUnitStore(nil, nil), logs: map[ident.ID]ident.ID{}}
	k.unit = k.addUnit(k.acme, "ACME-7", k.log.ID, prURL)
	k.gh.AddPull(codehosttest.GHPull{Number: 5, Title: "Fix the thing"})
	k.w = k.watcher()
	return k
}

// addUnit creates a unit in project with its work log, and reports pr for it.
func (k *prKit) addUnit(project ident.ID, key string, log ident.ID, pr string) ident.ID {
	k.t.Helper()
	ctx := context.Background()
	u, err := k.units.CreateRef(ctx, project, &jam.UnitRef{Connection: "linear", Key: key}, false)
	if err != nil {
		k.t.Fatal(err)
	}
	k.units.logs[u.ID] = log
	if _, err := k.units.Append(ctx, u.ID, jam.NewUnitEvent(jam.UnitSourceJam, time.Now(), jam.UnitReportedData{State: jam.ReportInReview, PR: pr})); err != nil {
		k.t.Fatal(err)
	}
	return u.ID
}

// addOwnUnit creates a unit of Jam's own in project with its work log,
// reports pr for it, then blocks it, as a ticket session that ends while
// its PR waits for the merge queue leaves it.
func (k *prKit) addOwnUnit(project ident.ID, log ident.ID, pr string) ident.ID {
	k.t.Helper()
	ctx := context.Background()
	k.units.KeyPrefixes(func(ident.ID) (string, bool) { return "COV", true })
	u, err := k.units.Create(ctx, project, jam.UnitFields{Title: "Fix the thing", Status: jam.UnitTodo}, "user:ann")
	if err != nil {
		k.t.Fatal(err)
	}
	k.units.logs[u.ID] = log
	if _, err := k.units.Append(ctx, u.ID,
		jam.NewUnitEvent(jam.UnitSourceJam, time.Now(), jam.UnitReportedData{State: jam.ReportInReview, PR: pr}),
		jam.NewUnitEvent(jam.UnitSourceJam, time.Now(), jam.UnitBlockedData{Session: "ses_1", Reason: "ended"})); err != nil {
		k.t.Fatal(err)
	}
	return u.ID
}

// reportPR reports pr, one more PR of unit's, open.
func (k *prKit) reportPR(unit ident.ID, pr string) {
	k.t.Helper()
	if _, err := k.units.Append(context.Background(), unit,
		jam.NewUnitEvent(jam.UnitSourceJam, time.Now(), jam.UnitReportedData{State: jam.ReportInReview, PR: pr})); err != nil {
		k.t.Fatal(err)
	}
}

// doneMoves are the ids of unit's moves to done.
func (k *prKit) doneMoves(unit ident.ID) []string {
	var ids []string
	for _, ev := range k.units.Events(unit, 0, 100) {
		if d, ok := ev.Data.(jam.StatusMovedData); ok && d.Status == jam.UnitDone {
			ids = append(ids, ev.ID)
		}
	}
	return ids
}

// status is unit's status.
func (k *prKit) status(unit ident.ID) jam.UnitStatus {
	u, _ := k.units.Unit(unit)
	return u.Status
}

// watcher is a new PR watcher over the kit's stores, reading acme's units:
// a fresh one is a restart.
func (k *prKit) watcher() *prWatcher {
	k.t.Helper()
	gh, err := codehost.NewGitHub(codehosttest.Token, k.gh.HTTPClient())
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
	ann, bot := codehosttest.GHUser{Login: "ann", ID: 7}, codehosttest.GHUser{Login: "review-bot[bot]", ID: 9, Bot: true}
	k.gh.AddReview(codehosttest.GHReview{ID: 101, Pull: 5, State: "CHANGES_REQUESTED", User: ann})
	k.gh.AddReview(codehosttest.GHReview{ID: 102, Pull: 5, State: "PENDING", User: ann})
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

	k.gh.AddReview(codehosttest.GHReview{ID: 103, Pull: 5, State: "APPROVED", User: bot})
	k.gh.AddPull(codehosttest.GHPull{Number: 5, Title: "Fix the thing", Merged: true, MergedBy: ann, ClosedBy: ann, MergeCommit: "c0ffee"})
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
	k.gh.AddPull(codehosttest.GHPull{Number: 5, Title: "Fix [the] thing", Closed: true, ClosedBy: codehosttest.GHUser{Login: "bob-gh", ID: 8}})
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

// A crash between posting a merge and appending it: the next read appends
// it, and the log refuses the entry a second time.
func TestPRWatcherAppendsAfterAFailedAppend(t *testing.T) {
	k := newPRKit(t)
	k.tick() // the title
	k.gh.AddPull(codehosttest.GHPull{Number: 5, Title: "Fix the thing", Merged: true, MergedBy: codehosttest.GHUser{Login: "ann", ID: 7}})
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
	k.gh.AddPull(codehosttest.GHPull{Number: 5, Title: "Fix the other thing", MergeCommit: "test-merge"})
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

// A title another read observed between the watcher's read and its append
// isn't observed again; a unit that moved on is read again and retitled.
func TestPRWatcherRetriesATitle(t *testing.T) {
	k := newPRKit(t)
	k.tick()
	k.gh.AddPull(codehosttest.GHPull{Number: 5, Title: "Fix the other thing"})
	k.units.gap = func(unit ident.ID) {
		d := jam.PRObservedData{URL: prURL, Number: 5, Title: "Fix the other thing", State: jam.PROpen}
		if _, err := k.units.MemUnitStore.Append(context.Background(), unit, jam.NewUnitEvent("con_ghacme", time.Now(), d)); err != nil {
			t.Error(err)
		}
	}
	k.tick()
	k.gh.AddPull(codehosttest.GHPull{Number: 5, Title: "Fix it all"})
	k.units.moves = 1
	k.tick()
	var titles []string
	for _, ev := range k.events() {
		titles = append(titles, ev.Data.(jam.PRObservedData).Title)
	}
	if strings.Join(titles, "|") != "Fix the thing|Fix the other thing|Fix it all" {
		t.Fatalf("titles observed = %q, want each title once", titles)
	}
}

// It reads the units of its projects only.
func TestPRWatcherReadsItsProjectsUnits(t *testing.T) {
	k := newPRKit(t)
	other := k.addUnit("prj_other", "ACME-8", k.log.ID, "https://github.com/acme/app/pull/6")
	k.gh.AddPull(codehosttest.GHPull{Number: 6, Title: "Elsewhere"})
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

func (r *rateLimited) PullRequest(context.Context, string, int) (codehost.PullRequest, error) {
	r.calls++
	return codehost.PullRequest{}, &codehost.RateLimitError{Service: codehost.KindGitHub, RetryAfter: time.Hour}
}

// A rate limit closes the connection's gate, which every caller on it
// shares; while it is closed, the watcher makes no call, and holds what a
// signal names for the read after it.
func TestPRWatcherSharesTheGate(t *testing.T) {
	k := newPRKit(t)
	rl := &rateLimited{pullReader: k.w.gh}
	k.w.gh = rl
	var e *codehost.RateLimitError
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
	_ = k2.gate.Do(context.Background(), codehost.PriorityImport, func(context.Context) error {
		return &codehost.RateLimitError{Service: codehost.KindGitHub, RetryAfter: time.Hour}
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
	k.gh.AddReview(codehosttest.GHReview{ID: 300, Pull: 5, State: "APPROVED", User: codehosttest.GHUser{Login: "ann", ID: 7}})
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
	k.gh.AddReview(codehosttest.GHReview{ID: 400, Pull: 5, State: "APPROVED", User: codehosttest.GHUser{Login: "ann", ID: 7}})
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

func (r *countingReader) PullRequest(ctx context.Context, repo string, n int) (codehost.PullRequest, error) {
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
	gate *codehost.Gate
	once sync.Once
	read chan struct{}
}

func (r *limitingReader) PullRequest(ctx context.Context, repo string, n int) (codehost.PullRequest, error) {
	first := false
	r.once.Do(func() {
		first = true
		_ = r.gate.Do(ctx, codehost.PriorityImport, func(context.Context) error {
			return &codehost.RateLimitError{Service: codehost.KindGitHub, RetryAfter: time.Hour}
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
	k.gh.AddPull(codehosttest.GHPull{Number: 6, Title: "Another"})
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

// A unit of Jam's own moves to done when its PR merges, once, by who merged
// it, across a re-poll and a restart; a tracker-backed unit is left to its
// tracker.
func TestPRWatcherMergeMovesAnOwnUnitToDone(t *testing.T) {
	k := newPRKit(t)
	own := k.addOwnUnit(k.acme, k.log.ID, prURL)
	if got := k.status(own); got != jam.UnitBlocked {
		t.Fatalf("status = %s, want blocked before the merge", got)
	}
	k.tick()
	if got := k.status(own); got != jam.UnitBlocked {
		t.Fatalf("status = %s, want blocked while the PR is open", got)
	}
	k.gh.AddPull(codehosttest.GHPull{Number: 5, Title: "Fix the thing", Merged: true, MergedBy: codehosttest.GHUser{Login: "ann", ID: 7}})
	k.tick()
	k.w = k.watcher()
	k.tick()
	if got := k.status(own); got != jam.UnitDone {
		t.Fatalf("status = %s, want done after the merge", got)
	}
	var moves []jam.UnitEvent
	for _, ev := range k.units.Events(own, 0, 100) {
		if ev.Kind == jam.KindStatusMoved {
			moves = append(moves, ev)
		}
	}
	if len(moves) != 1 || moves[0].ID != "pr:acme/app#5:done" || k.ic.PartyOf(ident.ID(moves[0].Actor)).Label != "ann" {
		t.Fatalf("moves = %+v, want one to done, by ann", moves)
	}
	if d := moves[0].Data.(jam.StatusMovedData); d.Status != jam.UnitDone || d.From != jam.UnitBlocked {
		t.Fatalf("move = %+v, want blocked to done", d)
	}
	if got := k.status(k.unit); got != jam.UnitInReview {
		t.Fatalf("tracker-backed unit's status = %s, want in-review, left to its tracker", got)
	}
}

// A unit of Jam's own canceled between the watcher's read of it and its
// move to done stays canceled.
func TestPRWatcherMergeKeepsAUnitCanceledInTheGap(t *testing.T) {
	k := newPRKit(t)
	own := k.addOwnUnit(k.acme, k.log.ID, prURL)
	k.tick()
	k.units.gap = func(unit ident.ID) {
		ev := jam.NewUnitEvent(jam.UnitSourceJam, time.Now(), jam.StatusMovedData{Status: jam.UnitCanceled, From: jam.UnitBlocked})
		if _, err := k.units.MemUnitStore.Append(context.Background(), unit, ev); err != nil {
			t.Error(err)
		}
	}
	k.gh.AddPull(codehosttest.GHPull{Number: 5, Title: "Fix the thing", Merged: true, MergedBy: codehosttest.GHUser{Login: "ann", ID: 7}})
	k.tick()
	if k.units.gap != nil {
		t.Fatal("the move to done appended without AppendAt")
	}
	if got, moves := k.status(own), k.doneMoves(own); got != jam.UnitCanceled || len(moves) != 0 {
		t.Fatalf("status %s, moves to done %v: want canceled, none", got, moves)
	}
}

// A unit of Jam's own that keeps moving past every try at its move to done
// leaves the merge unrecorded, so a later read moves it.
func TestPRWatcherMergeRetriesAUnitThatKeepsMoving(t *testing.T) {
	k := newPRKit(t)
	own := k.addOwnUnit(k.acme, k.log.ID, prURL)
	k.tick()
	k.gh.AddPull(codehosttest.GHPull{Number: 5, Title: "Fix the thing", Merged: true, MergedBy: codehosttest.GHUser{Login: "ann", ID: 7}})
	k.units.moves = appendRetries + 1
	if err := k.w.Tick(context.Background()); !errors.Is(err, jam.ErrUnitMoved) {
		t.Fatalf("Tick = %v, want ErrUnitMoved", err)
	}
	u, _ := k.units.Unit(own)
	if u.Status == jam.UnitDone || u.PRs[0].State != jam.PROpen {
		t.Fatalf("status %s, PR %s: want not done, and the merge not recorded", u.Status, u.PRs[0].State)
	}
	k.tick()
	if got, moves := k.status(own), k.doneMoves(own); got != jam.UnitDone || !slices.Equal(moves, []string{"pr:acme/app#5:done"}) {
		t.Fatalf("status %s, moves to done %v: want done once on the next read", got, moves)
	}
}

// A unit of Jam's own with two PRs stays open when the first merges and
// moves to done when the second, its last open one, does.
func TestPRWatcherMergeMovesAnOwnUnitOnItsLastOpenPR(t *testing.T) {
	k := newPRKit(t)
	own := k.addOwnUnit(k.acme, k.log.ID, prURL)
	k.reportPR(own, "https://github.com/acme/app/pull/6")
	k.gh.AddPull(codehosttest.GHPull{Number: 6, Title: "Fix the other thing"})
	k.gh.AddPull(codehosttest.GHPull{Number: 5, Title: "Fix the thing", Merged: true, MergedBy: codehosttest.GHUser{Login: "ann", ID: 7}})
	k.tick()
	u, _ := k.units.Unit(own)
	if u.Status == jam.UnitDone || u.PRs[0].State != jam.PRMerged {
		t.Fatalf("status %s, #5 %s: want not done while #6 is open, and #5 merged", u.Status, u.PRs[0].State)
	}
	k.gh.AddPull(codehosttest.GHPull{Number: 6, Title: "Fix the other thing", Merged: true, MergedBy: codehosttest.GHUser{Login: "ann", ID: 7}})
	k.tick()
	if got, moves := k.status(own), k.doneMoves(own); got != jam.UnitDone || !slices.Equal(moves, []string{"pr:acme/app#6:done"}) {
		t.Fatalf("status %s, moves to done %v: want done once, by #6's merge", got, moves)
	}
}

// A move to done held back by an open PR is forgotten once a person closes
// the unit.
func TestPRWatcherForgetsAHeldMoveOfAClosedUnit(t *testing.T) {
	k := newPRKit(t)
	own := k.addOwnUnit(k.acme, k.log.ID, prURL)
	k.reportPR(own, "https://github.com/acme/app/pull/6")
	k.gh.AddPull(codehosttest.GHPull{Number: 6, Title: "Fix the other thing"})
	k.gh.AddPull(codehosttest.GHPull{Number: 5, Title: "Fix the thing", Merged: true, MergedBy: codehosttest.GHUser{Login: "ann", ID: 7}})
	k.tick()
	if _, ok := k.w.heldDone[own]; !ok {
		t.Fatal("no move to done held back while #6 is open")
	}
	closed := jam.NewUnitEvent(jam.UnitSourceJam, time.Now(), jam.StatusMovedData{Status: jam.UnitCanceled, From: jam.UnitInReview})
	if _, err := k.units.Append(context.Background(), own, closed); err != nil {
		t.Fatal(err)
	}
	k.tick()
	if _, ok := k.w.heldDone[own]; ok {
		t.Fatal("a closed unit's held move to done lingers")
	}
}

// A move to done held back by an open PR is forgotten once the unit's work
// log is no longer live, so the watcher no longer reads it (COV-1277).
func TestPRWatcherForgetsAHeldMoveOfAUnitWithNoLiveLog(t *testing.T) {
	k := newPRKit(t)
	own := k.addOwnUnit(k.acme, k.log.ID, prURL)
	k.reportPR(own, "https://github.com/acme/app/pull/6")
	k.gh.AddPull(codehosttest.GHPull{Number: 6, Title: "Fix the other thing"})
	k.gh.AddPull(codehosttest.GHPull{Number: 5, Title: "Fix the thing", Merged: true, MergedBy: codehosttest.GHUser{Login: "ann", ID: 7}})
	k.tick()
	if _, ok := k.w.heldDone[own]; !ok {
		t.Fatal("no move to done held back while #6 is open")
	}
	if err := k.st.ArchiveChannel(k.log.ID); err != nil {
		t.Fatal(err)
	}
	k.tick()
	if _, ok := k.w.heldDone[own]; ok {
		t.Fatal("the held move to done of a unit with no live log lingers")
	}
}

// A unit of Jam's own moves to done when its last open PR closes without
// merging after another merged, and not when none merged.
func TestPRWatcherCloseMovesAnOwnUnitWithAMergedPR(t *testing.T) {
	k := newPRKit(t)
	own := k.addOwnUnit(k.acme, k.log.ID, prURL)
	k.reportPR(own, "https://github.com/acme/app/pull/6")
	k.gh.AddPull(codehosttest.GHPull{Number: 6, Title: "Fix the other thing"})
	k.gh.AddPull(codehosttest.GHPull{Number: 5, Title: "Fix the thing", Merged: true, MergedBy: codehosttest.GHUser{Login: "ann", ID: 7}})
	k.tick()
	if got := k.status(own); got == jam.UnitDone {
		t.Fatalf("status = %s, want not done while #6 is open", got)
	}
	k.gh.AddPull(codehosttest.GHPull{Number: 6, Title: "Fix the other thing", Closed: true})
	k.tick()
	if got, moves := k.status(own), k.doneMoves(own); got != jam.UnitDone || !slices.Equal(moves, []string{"pr:acme/app#5:done"}) {
		t.Fatalf("status %s, moves to done %v: want done once, named by #5's merge", got, moves)
	}

	none := k.addOwnUnit(k.acme, k.log.ID, "https://github.com/acme/app/pull/8")
	k.gh.AddPull(codehosttest.GHPull{Number: 8, Title: "Abandoned", Closed: true})
	k.tick()
	if got := k.status(none); got == jam.UnitDone {
		t.Fatalf("status = %s, want not done when no PR merged", got)
	}
}

// A unit of Jam's own moves to done when its PR merges even when another of
// its PRs was closed without merging.
func TestPRWatcherMergeMovesAnOwnUnitPastAClosedPR(t *testing.T) {
	k := newPRKit(t)
	own := k.addOwnUnit(k.acme, k.log.ID, prURL)
	k.reportPR(own, "https://github.com/acme/app/pull/6")
	k.gh.AddPull(codehosttest.GHPull{Number: 6, Title: "Abandoned", Closed: true})
	k.tick()
	k.gh.AddPull(codehosttest.GHPull{Number: 5, Title: "Fix the thing", Merged: true, MergedBy: codehosttest.GHUser{Login: "ann", ID: 7}})
	k.tick()
	if got := k.status(own); got != jam.UnitDone {
		t.Fatalf("status = %s, want done: a closed PR isn't open", got)
	}
}

// A PR the watcher can't read (another host, one the token can't see)
// doesn't hold a unit of Jam's own open, even when the watcher restarted
// and its merged PR is read before the unreadable one; a person who moves
// the unit on afterwards isn't overruled.
func TestPRWatcherMergeMovesAnOwnUnitPastAnUnreadablePR(t *testing.T) {
	k := newPRKit(t)
	own := k.addOwnUnit(k.acme, k.log.ID, prURL)
	k.reportPR(own, "https://gitlab.com/acme/app/-/merge_requests/3")
	k.reportPR(own, "https://github.com/acme/app/pull/9") // not in the repo
	k.tick()
	k.w = k.watcher() // forgets what it skipped
	k.gh.AddPull(codehosttest.GHPull{Number: 5, Title: "Fix the thing", Merged: true, MergedBy: codehosttest.GHUser{Login: "ann", ID: 7}})
	k.tick()
	if got, moves := k.status(own), k.doneMoves(own); got != jam.UnitDone || !slices.Equal(moves, []string{"pr:acme/app#5:done"}) {
		t.Fatalf("status %s, moves to done %v: want done once, named by #5's merge", got, moves)
	}
	evs := k.units.Events(own, 0, 100)
	if i := slices.IndexFunc(evs, func(ev jam.UnitEvent) bool { return ev.ID == "pr:acme/app#5:done" }); k.ic.PartyOf(ident.ID(evs[i].Actor)).Label != "ann" {
		t.Fatalf("move = %+v, want it by ann, who merged #5", evs[i])
	}
	back := jam.NewUnitEvent(jam.UnitSourceJam, time.Now(), jam.StatusMovedData{Status: jam.UnitInProgress, From: jam.UnitDone})
	if _, err := k.units.Append(context.Background(), own, back); err != nil {
		t.Fatal(err)
	}
	k.tick()
	if got := k.status(own); got != jam.UnitInProgress {
		t.Fatalf("status = %s, want in-progress, as the person moved it", got)
	}
}

// A PR the watcher skips doesn't move a unit of Jam's own whose PR merged
// before, with no move to done held back: a person kept it open.
func TestPRWatcherSkipLeavesAnOwnUnitWithAnOldMerge(t *testing.T) {
	k := newPRKit(t)
	own := k.addOwnUnit(k.acme, k.log.ID, prURL)
	k.reportPR(own, "https://example.com/not-a-pr")
	k.reportPR(own, "https://github.com/acme/app/pull/9") // not in the repo
	if _, err := k.units.Append(context.Background(), own,
		jam.NewUnitEvent(jam.UnitSourceJam, time.Now(), jam.PRObservedData{URL: prURL, Number: 5, Title: "Fix the thing", State: jam.PRMerged}),
		jam.NewUnitEvent(jam.UnitSourceJam, time.Now(), jam.StatusMovedData{Status: jam.UnitInProgress, From: jam.UnitInReview})); err != nil {
		t.Fatal(err)
	}
	k.tick()
	if got, moves := k.status(own), k.doneMoves(own); got != jam.UnitInProgress || len(moves) != 0 {
		t.Fatalf("status %s, moves to done %v: want in-progress, as the person kept it", got, moves)
	}
}

// A crash between moving a unit of Jam's own to done and recording the
// merge: the next read records the merge and doesn't move the unit again,
// even when a person moved it on since.
func TestPRWatcherMergeMovesAnOwnUnitOnce(t *testing.T) {
	k := newPRKit(t)
	own := k.addOwnUnit(k.acme, k.log.ID, prURL)
	k.tick()
	ctx := context.Background()
	moved := jam.NewUnitEvent(jam.UnitSourceJam, time.Now(), jam.StatusMovedData{Status: jam.UnitDone, From: jam.UnitBlocked})
	moved.ID = "pr:acme/app#5:done" // the move the crashed read appended
	again := jam.NewUnitEvent(jam.UnitSourceJam, time.Now(), jam.StatusMovedData{Status: jam.UnitInProgress, From: jam.UnitDone})
	if _, err := k.units.Append(ctx, own, moved, again); err != nil {
		t.Fatal(err)
	}
	k.gh.AddPull(codehosttest.GHPull{Number: 5, Title: "Fix the thing", Merged: true, MergedBy: codehosttest.GHUser{Login: "ann", ID: 7}})
	k.tick()
	u, _ := k.units.Unit(own)
	if u.Status != jam.UnitInProgress || u.PRs[0].State != jam.PRMerged {
		t.Fatalf("status %s, PR %s: want in-progress, as the person moved it, and merged", u.Status, u.PRs[0].State)
	}
}
