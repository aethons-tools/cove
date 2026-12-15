package main

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/dispatch/githubissues"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// The CI result (metafore/books/architecture/usage/jam/pr-watcher.md#the-ci-result,
// as request COV-744 adds it): a PR's head commit's check runs and commit
// statuses, or its GitLab pipeline, each counted as one of these, reduced to
// one jam.CIResult.
type ciCount int

const (
	ciNeither ciCount = iota
	ciPassed
	ciRunning
	ciWaiting
	ciFailed
)

// checkRunCount is what a GitHub check run counts as.
func checkRunCount(r githubissues.CheckRun) ciCount {
	if r.Status != "completed" {
		return ciRunning
	}
	switch r.Conclusion {
	case "failure", "timed_out", "cancelled", "startup_failure", "stale":
		return ciFailed
	case "action_required":
		return ciWaiting
	case "success":
		return ciPassed
	}
	return ciNeither // neutral, skipped
}

// commitStatusCount is what a GitHub commit status counts as.
func commitStatusCount(s githubissues.CommitStatus) ciCount {
	switch s.State {
	case "failure", "error":
		return ciFailed
	case "pending":
		return ciRunning
	case "success":
		return ciPassed
	}
	return ciNeither
}

// githubCI reduces a head commit's check runs and statuses to its result,
// and the names of those that failed, sorted.
func githubCI(runs []githubissues.CheckRun, statuses []githubissues.CommitStatus) (jam.CIResult, []string) {
	worst := ciNeither
	var failed []string
	count := func(c ciCount, name string) {
		worst = max(worst, c)
		if c == ciFailed {
			failed = append(failed, name)
		}
	}
	for _, r := range runs {
		count(checkRunCount(r), r.Name)
	}
	for _, s := range statuses {
		count(commitStatusCount(s), s.Context)
	}
	return ciResult(worst, failed)
}

// ciResult is the result of CI whose worst count is worst, with the names
// of those that failed, sorted and each once (nil unless failing).
func ciResult(worst ciCount, failed []string) (jam.CIResult, []string) {
	switch worst {
	case ciFailed:
		slices.Sort(failed)
		return jam.CIFailing, slices.Compact(failed)
	case ciWaiting:
		return jam.CIWaiting, nil
	case ciRunning:
		return jam.CIPending, nil
	case ciPassed:
		return jam.CIPassing, nil
	}
	return jam.CINone, nil
}

// readCI reads PR n of repo's head commit's CI, two calls through the gate.
func (w *prWatcher) readCI(ctx context.Context, repo string, pr githubissues.PullRequest, url string) (jam.CIChangedData, error) {
	var runs []githubissues.CheckRun
	if err := w.call(ctx, func(ctx context.Context) (err error) { runs, err = w.gh.CheckRuns(ctx, repo, pr.Head); return err }); err != nil {
		return jam.CIChangedData{}, err
	}
	var statuses []githubissues.CommitStatus
	if err := w.call(ctx, func(ctx context.Context) (err error) {
		statuses, err = w.gh.CommitStatuses(ctx, repo, pr.Head)
		return err
	}); err != nil {
		return jam.CIChangedData{}, err
	}
	res, failed := githubCI(runs, statuses)
	return jam.CIChangedData{URL: url, SHA: pr.Head, Result: res, Failed: failed, Link: strings.TrimSuffix(pr.HTMLURL, "/") + "/checks"}, nil
}

// ciRetries is how many times recordCI reads a unit again after it moved.
const ciRetries = 5

// recordCI appends d as a ci.changed, on its own, when it differs from the
// unit's PR's ci, at the seq it read; when the unit has moved on, it reads
// it and compares again, up to ciRetries times, then leaves it to the next
// read. A unit with no PR at d's URL appends nothing.
func (w *prWatcher) recordCI(ctx context.Context, unit ident.ID, d jam.CIChangedData) error {
	for range ciRetries + 1 {
		u, ok := w.units.Unit(unit)
		if !ok {
			return nil
		}
		i := slices.IndexFunc(u.PRs, func(p jam.UnitPR) bool { return p.URL == d.URL })
		if i < 0 || !u.PRs[i].CI.Changes(d) {
			return nil
		}
		_, err := w.units.AppendAt(ctx, unit, u.Seq, jam.NewUnitEvent(cmp.Or(w.source, w.conn), time.Time{}, d))
		if !errors.Is(err, jam.ErrUnitMoved) {
			return err
		}
	}
	return nil
}

// ciSignal reports whether a github signal's event is a CI one, which names
// the PRs whose head commit is its sha.
func ciSignal(event string) bool {
	return event == "check_suite" || event == "check_run" || event == "status"
}

// shaKey names a head commit in held; shas are hex, compared lowercased.
func shaKey(sha string) string { return "sha:" + strings.ToLower(sha) }
