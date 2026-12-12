package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/githubissues"
	"github.com/aethons-tools/cove/internal/intercom"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/signal"
	"github.com/aethons-tools/cove/internal/tracker"
)

// pullReader is the slice of the GitHub client the PR watcher reads with.
type pullReader interface {
	PullRequest(ctx context.Context, repo string, n int) (githubissues.PullRequest, error)
	PullReviews(ctx context.Context, repo string, n int) ([]githubissues.Review, error)
}

// prWatcher is a project's GitHub relay's pull request side
// (metafore/books/architecture/usage/jam/work-units.md#the-pr-watcher): each poll it
// reads every open pull request the project's units of work record, and posts one
// entry to the unit's work log for each new review and for a merge or a
// close, as the GitHub account that did it. The entry's id names the event,
// so the log refuses it a second time. Every submitted review is offered
// each poll, not those past a mark: a review keeps the id it got when it was
// started, so one left pending can be submitted after a later one. posted
// spares the log the repeats within a serve; after a restart the log's
// refusal is what keeps each once. The store keeps the PR's title and state.
//
// A github signal on its connection that names a PR it reads makes it read
// that PR at once, a burst coalesced into one read; while those signals are
// healthy, the full poll runs every backstop instead of every poll.
type prWatcher struct {
	project  string // the project's id; "" = every project's units
	store    jam.Store
	dir      *directory // who a GitHub account is in a log (directory.author)
	ic       *jam.Intercom
	gh       pullReader
	poll     time.Duration  // 0: a minute
	log      *slog.Logger   // nil: no logging
	conn     string         // the pull-requests connection's name, which its signals carry
	signals  signal.Bus     // nil: no signals, the poll alone
	health   *signal.Health // conn's signals' health; nil: never healthy
	backstop time.Duration  // runtime.dispatch.backstop-interval
	settle   time.Duration  // how long a burst of signals gathers; 0: prSignalSettle

	mu        sync.Mutex
	notBefore time.Time                  // a rate limit's end
	held      map[string]bool            // prKeys signals named that a rate limit kept from a read
	skipped   map[string]bool            // PR URLs already warned unreadable
	posted    map[string]map[string]bool // open PR URL → entry ids in its log
}

// prSignalSettle is how long a burst of signals gathers before the read.
const prSignalSettle = time.Second

// Run polls, and reads the PRs its signals name, until ctx ends.
func (w *prWatcher) Run(ctx context.Context) {
	var batches <-chan []signal.Signal
	if w.signals != nil {
		ch, cancel := w.signals.Subscribe(signal.Filter{Sources: []signal.Source{signal.SourceGitHub}, Connection: w.conn})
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
		w.log.Warn("relay (pull requests): poll failed", "err", err.Error())
	}
}

// interval is the full poll's interval now: the backstop while the
// connection's signals are healthy, else poll (a minute when unset).
func (w *prWatcher) interval() time.Duration {
	if w.health != nil && w.backstop > 0 && w.health.Healthy(w.conn, w.backstop) {
		return w.backstop
	}
	if w.poll <= 0 {
		return time.Minute
	}
	return w.poll
}

// wait is how long after now Run next looks at the poll: when it is due
// since the poll at last, or sooner when the connection's signals stop
// being healthy, which shortens the interval.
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

// heldUntil is when the rate limit that holds PRs signals named ends, if
// it holds any.
func (w *prWatcher) heldUntil() (time.Time, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.notBefore, len(w.held) > 0
}

// Signaled observes a batch of its connection's signals and reads, once
// each, the open PRs of the project's live work logs that their github
// blocks name. A signal never posts by itself: what is posted is what the
// read finds.
func (w *prWatcher) Signaled(ctx context.Context, batch []signal.Signal) error {
	named := map[string]bool{}
	for _, s := range batch {
		if w.health != nil {
			w.health.Observe(s)
		}
		g := s.GitHub
		if g == nil {
			continue
		}
		for _, n := range append([]int{g.Number}, g.Numbers...) {
			if n > 0 {
				named[prKey(g.Repo, n)] = true
			}
		}
	}
	if len(named) == 0 {
		return nil
	}
	return w.read(ctx, named)
}

// prKey names a PR in a repo; GitHub's repo names ignore case.
func prKey(repo string, n int) string {
	return strings.ToLower(repo) + "#" + strconv.Itoa(n)
}

// Tick reads every open pull request of the project's live work logs once. A PR it
// can't read (another host, a repo the token can't see) is skipped, warned
// once; a rate limit ends the tick and holds the next ones until it passes.
func (w *prWatcher) Tick(ctx context.Context) error {
	return w.read(ctx, nil)
}

// read reads the open pull requests of the project's live work logs, as
// Tick says: every one when named is nil, else those named (prKeys) and
// those still held. A rate limit holds the named ones for the read Run
// makes once it passes, so a signal isn't lost to it.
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
	if time.Now().Before(w.notBefore) {
		return nil
	}
	var errs []error
	for _, u := range w.store.ListWorkUnits() {
		ch, ok := w.store.GetChannel(u.Log)
		if !ok || ch.Status != jam.StatusLive || w.project != "" && !inProject(w.store, w.project, ch) {
			continue
		}
		for _, p := range u.PRs {
			if p.State != jam.PROpen {
				continue
			}
			if named != nil {
				if repo, n, err := githubPR(p.URL); err != nil || !w.held[prKey(repo, n)] {
					continue
				}
			}
			err := w.watch(ctx, ch, p)
			var rl *tracker.RateLimitError
			switch {
			case err == nil:
			case errors.As(err, &rl):
				w.notBefore = time.Now().Add(rl.RetryAfter)
				return err // held stays for the read after it
			case errors.Is(err, githubissues.ErrNoPullRequest), errors.Is(err, errNotGitHubPR):
				w.skip(p.URL, err)
			default:
				errs = append(errs, fmt.Errorf("%s: %w", p.URL, err))
			}
		}
	}
	clear(w.held)
	return errors.Join(errs...)
}

func (w *prWatcher) skip(url string, err error) {
	if w.skipped == nil {
		w.skipped = map[string]bool{}
	}
	if !w.skipped[url] && w.log != nil {
		w.log.Warn("relay (pull requests): not watching a pull request", "pr", url, "err", err.Error())
	}
	w.skipped[url] = true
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

// watch posts p's new reviews, then its merge or close, recording each.
func (w *prWatcher) watch(ctx context.Context, ch jam.Channel, p jam.UnitPR) error {
	repo, n, err := githubPR(p.URL)
	if err != nil {
		return err
	}
	pr, err := w.gh.PullRequest(ctx, repo, n)
	if err != nil {
		return err
	}
	reviews, err := w.gh.PullReviews(ctx, repo, n)
	if err != nil {
		return err
	}
	st := jam.PRStatus{Title: pr.Title, State: jam.PROpen}
	what := fmt.Sprintf("pull request [#%d: %s]", n, linkText.Replace(pr.Title))
	key := fmt.Sprintf("pr:%s#%d:", repo, n)
	if w.posted == nil {
		w.posted = map[string]map[string]bool{}
	}
	posted := w.posted[p.URL]
	if posted == nil {
		posted = map[string]bool{}
		w.posted[p.URL] = posted
	}
	for _, r := range reviews {
		id := key + "review:" + strconv.FormatInt(r.ID, 10)
		if posted[id] {
			continue
		}
		if err := w.post(ch, id, r.User, reviewed(r.State)+" "+what+"("+r.HTMLURL+")"); err != nil {
			return err
		}
		posted[id] = true
	}
	var body string
	switch pr.State {
	case githubissues.PullMerged:
		st.State, body = jam.PRMerged, "merged "+what+"("+pr.HTMLURL+")"
	case githubissues.PullClosed:
		st.State, body = jam.PRClosed, "closed "+what+"("+pr.HTMLURL+") without merging"
	}
	if body != "" {
		if err := w.post(ch, key+string(st.State), pr.By, body); err != nil {
			return err
		}
	}
	if st.State != jam.PROpen {
		delete(w.posted, p.URL) // no longer read
	}
	return w.store.SetUnitPR(ch.ID, p.URL, st)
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
var ghost = githubissues.User{Login: "ghost", ID: 10137}

// post appends a Jam note with id to the work log, as by's account (or the
// person it is linked to); the log refusing a duplicate id means it is
// already there.
func (w *prWatcher) post(ch jam.Channel, id string, by githubissues.User, body string) error {
	if by.ID == 0 {
		by = ghost
	}
	from, ok := w.dir.author(tracker.KindGitHub, ch, "", strconv.FormatInt(by.ID, 10), by.Login)
	if !ok {
		return fmt.Errorf("record the author %s", by.Login)
	}
	_, err := w.ic.PostTrusted(ch, intercom.Squawk{ID: id, From: from, Body: body, ContentType: intercom.ContentMarkdown})
	if errors.Is(err, intercom.ErrDuplicateID) {
		return nil
	}
	return err
}

// prReader is a project's PR watcher's GitHub client: its requisitioner
// block's pull-requests connection's (open) when set, else a github
// tracker's own; ok=false: none (a Linear tracker without pull-requests).
func prReader(pullRequests string, trk tracker.Tracker, open func(conn string) (pullReader, error)) (pullReader, bool, error) {
	if pullRequests != "" {
		r, err := open(pullRequests)
		return r, err == nil, err
	}
	r, ok := trk.(pullReader)
	return r, ok, nil
}
