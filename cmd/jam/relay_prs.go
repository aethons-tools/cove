package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/codehost"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/signal"
)

// pullReader is the slice of the GitHub client the PR watcher reads with.
type pullReader interface {
	PullRequest(ctx context.Context, repo string, n int) (codehost.PullRequest, error)
	PullReviews(ctx context.Context, repo string, n int) ([]codehost.Review, error)
	CheckRuns(ctx context.Context, repo, sha string) ([]codehost.CheckRun, error)
	CommitStatuses(ctx context.Context, repo, sha string) ([]codehost.CommitStatus, error)
}

// prSignalSettle is how long a burst of signals gathers before the read.
const prSignalSettle = time.Second

// appendRetries is how many times the watcher reads a unit again when an
// append at the seq it read finds the unit moved on (jam.ErrUnitMoved).
const appendRetries = 5

// prReader is a PR watcher's client: a pullReader on a github connection,
// an mrReader on a gitlab one.
type prReader any

// prWatcher is a github or gitlab connection's PR watcher (the
// architecture book's pr-watcher.md), which prWatcherSet runs: each poll it reads every open pull request of every
// unit in the projects that read pull requests with its connection, and of
// no other unit. For each new review, and for a merge or a close, it
// appends a unit event (pr.reviewed, pr.observed) and posts the work-log
// entry for it, both with the event's pr: id, so the stream and the log
// each refuse it a second time. A title that changed while the PR is open
// is a pr.observed with no entry. Its head commit's CI, reduced to one
// result, is a ci.changed when it differs from the PR's ci, with no entry.
// It appends each event on its own, so each append's unit signal names its
// kind. On a gitlab connection a pull request is a merge request, and its
// reviews are its approvals (relay_prs_gitlab.go).
//
// Its calls go through the connection's rate-limit gate, which every other
// caller on the connection shares. A signal on its connection that names a
// PR it reads (a github one by repo and number, a gitlab one by mr), or a CI signal on the head commit its ci names,
// makes it read that PR at once, a burst coalesced into one read; while
// those signals are healthy, the full poll runs every backstop instead of
// every poll interval. Every submitted review is
// offered each poll, not those past a mark: a review keeps the id it got
// when it was started, so one left pending can be submitted after a later
// one.
type prWatcher struct {
	conn     string               // the connection's name, which its signals carry
	source   string               // the connection's id, its events' source ("": conn)
	projects func() []ident.ID    // the projects that read pull requests with conn
	units    jam.UnitStore        // the units, and their PRs
	store    jam.Store            // the work logs' channels
	dir      *directory           // who a GitHub or GitLab account is in a log (directory.author)
	ic       *jam.Intercom        // posts the entries
	gh       pullReader           // a github conn's client
	gl       mrReader             // a gitlab conn's client, instead
	gate     *codehost.Gate       // conn's rate-limit gate
	pollFn   func() time.Duration // the poll interval while its signals aren't healthy; nil or 0: a minute
	log      *slog.Logger         // nil: no logging
	signals  signal.Bus           // nil: no signals, the poll alone
	health   *signal.Health       // conn's signals' health; nil: never healthy
	backstop time.Duration        // runtime.dispatch.backstop-interval
	settle   time.Duration        // how long a burst of signals gathers; 0: prSignalSettle

	mu       sync.Mutex
	held     map[string]bool            // prKeys and shaKeys signals named that a rate limit kept from a read
	skipped  map[string]bool            // PR URLs warned unreadable, until read again
	ciWarned map[string]string          // PR URL → the head and error its CI read was last warned for (ciWarnKey)
	posted   map[string]map[string]bool // unit and open PR URL (unitPRKey) → event ids appended and posted
	// approvals is, by unitPRKey, each user's approvals of an open merge
	// request as the unit's events hold them, by GitLab user id.
	approvals map[string]map[int64]*mrApproval
	// heldDone is, by unit, who merged or closed the PR whose move to done
	// another PR, still open, held back (settleDone).
	heldDone map[ident.ID]ident.ID
}

// Run polls, and reads the PRs its signals name, until ctx ends.
func (w *prWatcher) Run(ctx context.Context) {
	var batches <-chan []signal.Signal
	if w.signals != nil {
		src := signal.SourceGitHub
		if w.gl != nil {
			src = signal.SourceGitLab
		}
		ch, cancel := w.signals.Subscribe(signal.Filter{Sources: []signal.Source{src}, Connection: w.conn})
		settle := w.settle
		if settle <= 0 {
			settle = prSignalSettle
		}
		batches = signal.Coalesce(ch, settle)
		drain := batches // batches goes nil once closed; a nil drain would block
		defer func() {
			cancel()
			for range drain { // Coalesce closes it once ch closes
			}
		}()
	}
	last := time.Now()
	w.logged(w.Tick(ctx))
	t := time.NewTimer(w.wait(last))
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if !time.Now().Before(last.Add(w.interval())) {
				last = time.Now()
				w.logged(w.Tick(ctx))
			} else if _, ok := w.heldUntil(); ok {
				w.logged(w.read(ctx, map[string]bool{}))
			}
		case b, ok := <-batches:
			if !ok {
				batches = nil
				continue
			}
			w.logged(w.Signaled(ctx, b))
			t.Stop()
		}
		t.Reset(w.wait(last))
	}
}

func (w *prWatcher) logged(err error) {
	if err != nil && w.log != nil {
		w.log.Warn("pr watcher: poll failed", "connection", w.conn, "err", err.Error())
	}
}

// interval is the full poll's interval now: the backstop while the
// connection's signals are healthy, else poll (a minute when unset).
func (w *prWatcher) interval() time.Duration {
	if w.health != nil && w.backstop > 0 && w.health.Healthy(w.conn, w.backstop) {
		return w.backstop
	}
	if w.pollFn != nil {
		if d := w.pollFn(); d > 0 {
			return d
		}
	}
	return time.Minute
}

// wait is how long after now Run next looks at the poll: when it is due
// since the poll at last, sooner when the connection's signals stop being
// healthy, which shortens the interval, or when the gate's rate limit ends
// while it holds PRs signals named.
func (w *prWatcher) wait(last time.Time) time.Duration {
	d := time.Until(last.Add(w.interval()))
	if w.health != nil && w.backstop > 0 && w.health.Healthy(w.conn, w.backstop) {
		if at, ok := w.health.Last(w.conn); ok {
			d = min(d, time.Until(at.Add(w.backstop))+time.Millisecond)
		}
	}
	if until, ok := w.heldUntil(); ok {
		d = min(d, time.Until(until))
	}
	return max(d, 0)
}

// heldUntil is when the connection's rate limit ends, if it holds PRs
// signals named.
func (w *prWatcher) heldUntil() (time.Time, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.gate.Until(), len(w.held) > 0
}

// Signaled observes a batch of its connection's signals and reads, once
// each, the open PRs of its units that their github or gitlab blocks name:
// by repo and number, or by mr, or, for a CI signal, by the sha of the head
// commit whose CI the PR's ci holds (a GitLab branch pipeline names no
// merge request). A signal never appends or posts by itself: what is
// appended is what the read finds.
func (w *prWatcher) Signaled(ctx context.Context, batch []signal.Signal) error {
	named := map[string]bool{}
	for _, s := range batch {
		if w.health != nil {
			w.health.Observe(s)
		}
		if g := s.GitHub; g != nil {
			for _, n := range append([]int{g.Number}, g.Numbers...) {
				if n > 0 {
					named[prKey(g.Repo, n)] = true
				}
			}
			if ciSignal(g.Event) && g.SHA != "" {
				named[shaKey(g.SHA)] = true
			}
		}
		if g := s.GitLab; g != nil {
			if g.MR != "" {
				named[strings.ToLower(g.MR)] = true
			}
			if g.Event == "pipeline" && g.SHA != "" {
				named[shaKey(g.SHA)] = true
			}
		}
	}
	if len(named) == 0 {
		return nil
	}
	return w.read(ctx, named)
}

// Tick reads every open pull request of its units once. A PR it can't read
// (another host, a repo the token can't see) is skipped, warned once; a PR
// whose CI it can't read (a token without Checks or Commit statuses read,
// too many to read, a fork's pipeline, an error) is still watched, warned
// once until that changes (warnCI), and is no error; a rate limit ends the
// tick, and the gate holds every call on the connection
// until it passes.
func (w *prWatcher) Tick(ctx context.Context) error {
	return w.read(ctx, nil)
}

// read reads the open pull requests of its units, as Tick says: every one
// when named is nil, else those named (prKeys, or the shaKey of their ci's
// sha) and those still held. A
// rate limit holds the named ones for the read Run makes once it passes,
// so a signal isn't lost to it.
func (w *prWatcher) read(ctx context.Context, named map[string]bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if named != nil {
		if w.held == nil {
			w.held = map[string]bool{}
		}
		for k := range named {
			w.held[k] = true
		}
	}
	if time.Now().Before(w.gate.Until()) {
		return nil
	}
	var errs []error
	read := map[string]bool{}   // unitPRKeys in scope
	urls := map[string]bool{}   // their PR URLs
	open := map[ident.ID]bool{} // units not done or canceled with an open PR in scope
	for _, p := range w.projects() {
		for _, u := range w.units.List(jam.UnitFilter{Project: p}) {
			ch, ok := w.store.GetChannel(u.Log)
			if u.Log == "" || !ok || ch.Status != jam.StatusLive {
				continue
			}
			for _, pr := range u.PRs {
				if pr.State != jam.PROpen {
					continue
				}
				read[unitPRKey(u.ID, pr.URL)] = true
				urls[pr.URL] = true
				if u.Status != jam.UnitDone && u.Status != jam.UnitCanceled {
					open[u.ID] = true
				}
				if named != nil && !w.heldPR(pr) {
					continue
				}
				err := w.watch(ctx, u, ch, pr)
				var rl *codehost.RateLimitError
				switch {
				case err == nil:
					delete(w.skipped, pr.URL)
				case errors.As(err, &rl):
					return err // the gate is closed; held stays for the read after it
				case errors.As(err, new(*ciReadError)):
					delete(w.skipped, pr.URL)
					w.warnCI(pr.URL, err)
				case errors.Is(err, codehost.ErrNoPullRequest), errors.Is(err, errNotGitHubPR),
					errors.Is(err, codehost.ErrNoMergeRequest), errors.Is(err, errNotGitLabMR):
					w.skip(pr.URL, err)
					if from, ok := w.heldDone[u.ID]; ok {
						if err := w.settleDone(ctx, u.ID, pr.URL, false, from); err != nil {
							errs = append(errs, fmt.Errorf("%s: %w", pr.URL, err))
						}
					}
				default:
					errs = append(errs, fmt.Errorf("%s: %w", pr.URL, err))
				}
			}
		}
	}
	clear(w.held)
	// A PR that left the scope while open is read no longer.
	maps.DeleteFunc(w.posted, func(pk string, _ map[string]bool) bool { return !read[pk] })
	maps.DeleteFunc(w.ciWarned, func(url string, _ string) bool { return !urls[url] })
	maps.DeleteFunc(w.approvals, func(pk string, _ map[int64]*mrApproval) bool { return !read[pk] })
	// A unit closed, or with no open PR left in scope, holds no move back.
	maps.DeleteFunc(w.heldDone, func(unit ident.ID, _ ident.ID) bool { return !open[unit] })
	return errors.Join(errs...)
}

// heldPR reports whether held names p, by its number (a merge request by
// its key) or its ci's sha.
func (w *prWatcher) heldPR(p jam.UnitPR) bool {
	if w.gl != nil {
		if project, iid, err := w.gitlabMR(p.URL); err == nil && w.held[mrKey(project, iid)] {
			return true
		}
	} else if repo, n, err := githubPR(p.URL); err == nil && w.held[prKey(repo, n)] {
		return true
	}
	return p.CI != nil && p.CI.SHA != "" && w.held[shaKey(p.CI.SHA)]
}

func (w *prWatcher) skip(url string, err error) {
	w.warnOnce(url, "pr watcher: not watching a pull request", url, err)
}

// warnOnce logs msg about PR url's err the first time it is called with
// key.
func (w *prWatcher) warnOnce(key, msg, url string, err error) {
	if w.skipped == nil {
		w.skipped = map[string]bool{}
	}
	if !w.skipped[key] && w.log != nil {
		w.log.Warn(msg, "connection", w.conn, "pr", url, "err", err.Error())
	}
	w.skipped[key] = true
}

// ciReadError is a PR's CI read that failed, for any reason but a rate
// limit, at its head commit.
type ciReadError struct {
	head string
	err  error
}

func (e *ciReadError) Error() string { return "read CI: " + e.err.Error() }
func (e *ciReadError) Unwrap() error { return e.err }

// warnCI logs that PR url's CI can't be read, err a *ciReadError, the first
// time it fails at its head with that error: a PR stays warned until its
// error or head changes, or a CI read succeeds (ciRead). It is in memory
// only, so a restart warns once more.
func (w *prWatcher) warnCI(url string, err error) {
	var ce *ciReadError
	errors.As(err, &ce)
	key := ce.head + " " + ce.err.Error()
	if w.ciWarned == nil {
		w.ciWarned = map[string]string{}
	}
	if w.ciWarned[url] != key && w.log != nil {
		w.log.Warn("pr watcher: can't read a pull request's CI; still watching it", "connection", w.conn, "pr", url, "head", ce.head, "err", ce.err.Error())
	}
	w.ciWarned[url] = key
}

// call makes one call on the connection through its gate.
func (w *prWatcher) call(ctx context.Context, f func(context.Context) error) error {
	return w.gate.Do(ctx, codehost.PriorityPRWatcher, f)
}

// unitPRKey names a unit's PR in posted.
func unitPRKey(unit ident.ID, url string) string { return string(unit) + " " + url }

// postedFor is the event ids appended and posted for open PR pk
// (unitPRKey).
func (w *prWatcher) postedFor(pk string) map[string]bool {
	if w.posted == nil {
		w.posted = map[string]map[string]bool{}
	}
	posted := w.posted[pk]
	if posted == nil {
		posted = map[string]bool{}
		w.posted[pk] = posted
	}
	return posted
}

// forget drops what it remembers of PR pk (unitPRKey): it is read no
// longer.
func (w *prWatcher) forget(pk string) {
	delete(w.posted, pk)
	delete(w.approvals, pk)
}

// watch appends and posts p's new reviews, then appends its CI when it
// changed, then its merge or close, or a title it hasn't recorded. A CI
// read that fails for any reason but a rate limit still lets the merge or
// close through, and is watch's error after it.
func (w *prWatcher) watch(ctx context.Context, u jam.UnitState, ch jam.Channel, p jam.UnitPR) error {
	if w.gl != nil {
		return w.watchMR(ctx, u, ch, p)
	}
	repo, n, err := githubPR(p.URL)
	if err != nil {
		return err
	}
	var pr codehost.PullRequest
	if err := w.call(ctx, func(ctx context.Context) (err error) { pr, err = w.gh.PullRequest(ctx, repo, n); return err }); err != nil {
		return err
	}
	var reviews []codehost.Review
	if err := w.call(ctx, func(ctx context.Context) (err error) { reviews, err = w.gh.PullReviews(ctx, repo, n); return err }); err != nil {
		return err
	}
	what := fmt.Sprintf("pull request [#%d: %s]", n, linkText.Replace(pr.Title))
	key := fmt.Sprintf("pr:%s#%d:", repo, n)
	pk := unitPRKey(u.ID, p.URL)
	posted := w.postedFor(pk)
	for _, r := range reviews {
		id := key + "review:" + strconv.FormatInt(r.ID, 10)
		if posted[id] {
			continue
		}
		d := jam.PRReviewedData{URL: p.URL, Review: strconv.FormatInt(r.ID, 10), Outcome: strings.ToLower(r.State), Link: r.HTMLURL}
		if err := w.recordGitHub(ctx, u.ID, ch, id, r.User, reviewed(r.State)+" "+what+"("+r.HTMLURL+")", d); err != nil {
			return err
		}
		posted[id] = true
	}
	var ciErr error
	if pr.Head != "" {
		d, err := w.readCI(ctx, repo, pr, p.URL)
		if ciErr, err = w.ciRead(ctx, u.ID, p.URL, pr.Head, d, err); err != nil {
			return err
		}
	}
	obs := jam.PRObservedData{URL: p.URL, Number: n, Title: pr.Title, State: jam.PROpen}
	var body string
	switch pr.State {
	case codehost.PullMerged:
		obs.State, obs.MergeCommit, body = jam.PRMerged, pr.MergeCommit, "merged "+what+"("+pr.HTMLURL+")"
	case codehost.PullClosed:
		obs.State, body = jam.PRClosed, "closed "+what+"("+pr.HTMLURL+") without merging"
	}
	if body != "" {
		from, err := w.githubAuthor(ch, pr.By)
		if err != nil {
			return err
		}
		if err := w.settleDone(ctx, u.ID, p.URL, obs.State == jam.PRMerged, from); err != nil {
			return err
		}
		if err := w.record(ctx, u.ID, ch, key+string(obs.State), from, body, obs); err != nil {
			return err
		}
		w.forget(pk) // no longer read
		return ciErr
	}
	return w.retitled(ctx, u.ID, p, obs, ciErr)
}

// settleDone moves unit to done, by from, once its pull requests have
// settled, when:
//   - it is Jam's own (a tracker-backed unit's tracker moves it), and not
//     done or canceled already;
//   - at least one of its PRs has merged, pr among them when merged;
//   - none of its PRs but pr is still open. A PR closed without merging
//     isn't open, nor is one the watcher doesn't read (doneID) or skipped
//     (skip): it never merges.
//
// pr is the PR whose merge or close watch is about to record, or the one
// read just skipped. watch calls it before it records the merge or close,
// which stops the PR's reads, so a crash between the two moves the unit on
// the next read. When a PR still open holds the move back, heldDone keeps
// from for read to call it again once it skips that PR; only then, so a
// skip alone never moves a unit whose PRs merged long ago. A restart
// forgets heldDone. Every call names the move by the last of the unit's
// merged PRs (doneID), so a repeat is a no-op, even after a person moved
// the unit on. It appends at the seq it read, and reads the unit again when
// it moved on (up to appendRetries times), so a unit canceled meanwhile
// stays canceled. When the unit keeps moving, it returns jam.ErrUnitMoved,
// so watch records neither the merge nor the close and the next read tries
// again, and keeps from in heldDone for a skip's next read.
func (w *prWatcher) settleDone(ctx context.Context, unit ident.ID, pr string, merged bool, from ident.ID) error {
	delete(w.heldDone, unit)
	for range appendRetries + 1 {
		moved, err := w.settleDoneAt(ctx, unit, pr, merged, from)
		if !moved {
			return err
		}
	}
	if w.heldDone == nil {
		w.heldDone = map[ident.ID]ident.ID{}
	}
	w.heldDone[unit] = from
	return fmt.Errorf("move %s to done: %w", unit, jam.ErrUnitMoved)
}

// settleDoneAt is one read and append of settleDone; moved reports that
// the unit moved on past the seq it read.
func (w *prWatcher) settleDoneAt(ctx context.Context, unit ident.ID, pr string, merged bool, from ident.ID) (moved bool, _ error) {
	u, ok := w.units.Unit(unit)
	if !ok || !u.Own() || u.Status == jam.UnitDone || u.Status == jam.UnitCanceled {
		return false, nil
	}
	var id string
	for _, p := range u.PRs {
		d, reads := w.doneID(p.URL)
		switch {
		case !reads:
		case p.URL == pr && merged, p.State == jam.PRMerged:
			id = d
		case p.URL != pr && p.State == jam.PROpen && !w.skipped[p.URL]:
			if w.heldDone == nil {
				w.heldDone = map[ident.ID]ident.ID{}
			}
			w.heldDone[unit] = from
			return false, nil
		}
	}
	if id == "" {
		return false, nil
	}
	ev := jam.NewUnitEvent(jam.UnitSourceJam, time.Time{}, jam.StatusMovedData{Status: jam.UnitDone, From: u.Status})
	ev.ID, ev.Actor = id, string(from)
	_, err := w.units.AppendAt(ctx, unit, u.Seq, ev)
	if errors.Is(err, jam.ErrUnitMoved) {
		return true, nil
	}
	return false, err
}

// doneID is the id of the move to done for the merge of PR url
// (settleDone), false when url isn't one this watcher reads.
func (w *prWatcher) doneID(url string) (string, bool) {
	if w.gl != nil {
		project, iid, err := w.gitlabMR(url)
		return "mr:" + mrKey(project, iid) + ":done", err == nil
	}
	repo, n, err := githubPR(url)
	return fmt.Sprintf("pr:%s#%d:done", repo, n), err == nil
}

// ciRead records the CI d that a read of PR url's CI at head found, when
// err is nil, and returns ciErr, the read's error (a *ciReadError) for
// watch to return after the merge or close, or err, a rate limit or a
// failed append, for watch to return at once. A read that succeeds lets
// the PR's next failed read warn again (warnCI).
func (w *prWatcher) ciRead(ctx context.Context, unit ident.ID, url, head string, d jam.CIChangedData, err error) (ciErr, _ error) {
	var rl *codehost.RateLimitError
	switch {
	case errors.As(err, &rl):
		return nil, err
	case err != nil:
		return &ciReadError{head: head, err: err}, nil
	}
	delete(w.ciWarned, url)
	return nil, w.recordCI(ctx, unit, d)
}

// retitled appends obs, an open PR's, when its title isn't p's, and
// returns ciErr after it.
func (w *prWatcher) retitled(ctx context.Context, unit ident.ID, p jam.UnitPR, obs jam.PRObservedData, ciErr error) error {
	if obs.Title == p.Title {
		return ciErr
	}
	// The title changed while the PR is open: an event with a fresh id,
	// appended only while the unit's PR has another title, so a re-poll
	// appends nothing. It reads the unit again and appends at the seq it
	// read; when the unit moved on, it reads and compares again, up to
	// appendRetries times.
	for range appendRetries + 1 {
		u, ok := w.units.Unit(unit)
		i := slices.IndexFunc(u.PRs, func(q jam.UnitPR) bool { return q.URL == p.URL })
		if !ok || i < 0 || u.PRs[i].Title == obs.Title {
			return ciErr
		}
		_, err := w.units.AppendAt(ctx, unit, u.Seq, jam.NewUnitEvent(cmp.Or(w.source, w.conn), time.Time{}, obs))
		if !errors.Is(err, jam.ErrUnitMoved) {
			if err != nil {
				return err
			}
			return ciErr
		}
	}
	return ciErr
}

// recordGitHub records an entry by a GitHub account (record).
func (w *prWatcher) recordGitHub(ctx context.Context, unit ident.ID, ch jam.Channel, id string, by codehost.GitHubUser, body string, d any) error {
	from, err := w.githubAuthor(ch, by)
	if err != nil {
		return err
	}
	return w.record(ctx, unit, ch, id, from, body, d)
}

// githubAuthor is who GitHub account by is in work log ch
// (directory.author), GitHub's ghost when by names none.
func (w *prWatcher) githubAuthor(ch jam.Channel, by codehost.GitHubUser) (ident.ID, error) {
	if by.ID == 0 {
		by = ghost
	}
	from, ok := w.dir.author(codehost.KindGitHub, ch, strconv.FormatInt(by.ID, 10), by.Login)
	if !ok {
		return "", fmt.Errorf("record the author %s", by.Login)
	}
	return from, nil
}

// record posts body to the work log from from (an account, or the person
// it is linked to), then appends d to the unit's stream by from, both with
// id. It posts first: a merge or a close stops the PR's reads once it is
// appended, so a crash between the two would otherwise lose the entry. A
// re-poll finds the post refused as a duplicate (intercom.ErrDuplicateID),
// which is posted, and appending an id the unit holds is a no-op.
func (w *prWatcher) record(ctx context.Context, unit ident.ID, ch jam.Channel, id string, from ident.ID, body string, d any) error {
	_, err := w.ic.PostTrusted(ch, intercom.Squawk{ID: id, From: from, Body: body, ContentType: intercom.ContentMarkdown})
	if err != nil && !errors.Is(err, intercom.ErrDuplicateID) {
		return err
	}
	ev := jam.NewUnitEvent(cmp.Or(w.source, w.conn), time.Time{}, d)
	ev.ID, ev.Actor = id, string(from)
	_, err = w.units.Append(ctx, unit, ev)
	return err
}

// prKey names a PR in a repo; GitHub's repo names ignore case.
func prKey(repo string, n int) string {
	return strings.ToLower(repo) + "#" + strconv.Itoa(n)
}

var errNotGitHubPR = errors.New("not a github.com pull request URL")

// githubPR is the repo ("owner/name") and number of a github.com pull
// request URL.
func githubPR(raw string) (repo string, n int, err error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host != "github.com" {
		return "", 0, errNotGitHubPR
	}
	seg := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(seg) < 4 || seg[2] != "pull" {
		return "", 0, errNotGitHubPR
	}
	if n, err = strconv.Atoi(seg[3]); err != nil || n < 1 {
		return "", 0, errNotGitHubPR
	}
	return seg[0] + "/" + seg[1], n, nil
}

// linkText escapes a title for a markdown link's text.
var linkText = strings.NewReplacer(`\`, `\\`, "[", `\[`, "]", `\]`)

// reviewed is what a review in state did.
func reviewed(state string) string {
	switch state {
	case "APPROVED":
		return "approved"
	case "CHANGES_REQUESTED":
		return "requested changes on"
	case "DISMISSED":
		return "reviewed (review since dismissed)"
	default:
		return "commented on"
	}
}

// ghost is GitHub's own stand-in for an account it doesn't name.
var ghost = codehost.GitHubUser{Login: "ghost", ID: 10137}

// prWatchers is serve's prWatcherSet.watcher: a github or gitlab
// connection's PR watcher over units, reading with prs (a pullReader or an
// mrReader), posting to the work logs in st through ic as dir names each
// author, its events' source the connection's id.
func prWatchers(units jam.UnitStore, st jam.Store, dir *directory, ic *jam.Intercom, signals signal.Bus, health *signal.Health, backstop time.Duration, log *slog.Logger) func(jam.Connection, *codehost.Gate, prReader, func() []ident.ID, func() time.Duration) loopRunner {
	return func(c jam.Connection, gate *codehost.Gate, prs prReader, projects func() []ident.ID, poll func() time.Duration) loopRunner {
		if log != nil {
			log.Info("Jam relay (pull requests): resident", "connection", c.Name)
		}
		w := &prWatcher{conn: c.Name, source: string(c.ID), projects: projects, units: units, store: st, dir: dir, ic: ic, gate: gate,
			pollFn: poll, log: log, signals: signals, health: health, backstop: backstop}
		switch r := prs.(type) {
		case mrReader:
			w.gl = r
		case pullReader:
			w.gh = r
		}
		return w
	}
}
