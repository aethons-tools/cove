package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/aethons-tools/cove/internal/codehost"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/ticketkey"
)

// The PR watcher on a gitlab connection
// (the architecture book's pr-watcher.md, as request COV-744
// adds it): a pull request is a merge request, its reviews are its
// approvals, and its CI is its head pipeline.

// mrReader is the slice of the GitLab client the PR watcher reads with, on
// the instance at WebURL.
type mrReader interface {
	WebURL() string
	MergeRequest(ctx context.Context, project string, iid int) (codehost.MergeRequest, error)
	MergeRequestApprovers(ctx context.Context, project string, iid int) ([]codehost.GitLabUser, error)
	Pipeline(ctx context.Context, project string, id int64) (codehost.Pipeline, error)
	PipelineJobs(ctx context.Context, project string, id int64) ([]codehost.Job, error)
}

// mrApproval is one user's approvals of a merge request as the unit's
// events hold them: the k of the last, whether it still stands, and who
// gave it in the work log (its event's actor).
type mrApproval struct {
	k        int
	approved bool
	actor    ident.ID
}

// The pr.reviewed outcomes of a GitLab approval and of its removal.
const (
	outcomeApproved        = "approved"
	outcomeApprovalRemoved = "approval-removed"
)

// watchMR is watch on a gitlab connection: it appends and posts each
// approval of p since the unit's events, and each removal of one, then
// appends its head pipeline's CI when it changed, then its merge or close,
// or a title it hasn't recorded.
func (w *prWatcher) watchMR(ctx context.Context, u jam.UnitState, ch jam.Channel, p jam.UnitPR) error {
	project, iid, err := w.gitlabMR(p.URL)
	if err != nil {
		return err
	}
	var mr codehost.MergeRequest
	if err := w.call(ctx, func(ctx context.Context) (err error) { mr, err = w.gl.MergeRequest(ctx, project, iid); return err }); err != nil {
		return err
	}
	var approvers []codehost.GitLabUser
	if err := w.call(ctx, func(ctx context.Context) (err error) {
		approvers, err = w.gl.MergeRequestApprovers(ctx, project, iid)
		return err
	}); err != nil {
		return err
	}
	link := cmp.Or(mr.WebURL, p.URL)
	what := fmt.Sprintf("merge request [!%d: %s](%s)", iid, linkText.Replace(mr.Title), link)
	key := "mr:" + mrKey(project, iid) + ":"
	pk := unitPRKey(u.ID, p.URL)
	approvals := w.approvalsOf(u.ID, pk, key)
	slices.SortFunc(approvers, func(a, b codehost.GitLabUser) int { return cmp.Compare(a.ID, b.ID) })
	for _, a := range approvers {
		st := approvals[a.ID]
		if st == nil {
			st = &mrApproval{}
		}
		if st.approved {
			continue
		}
		from, err := w.gitlabAuthor(ch, a)
		if err != nil {
			return err
		}
		k := st.k + 1
		id := fmt.Sprintf("%sapproval:%d:%d", key, a.ID, k)
		d := jam.PRReviewedData{URL: p.URL, Review: id, Outcome: outcomeApproved, Link: link}
		if err := w.record(ctx, u.ID, ch, id, from, "approved "+what, d); err != nil {
			return err
		}
		approvals[a.ID] = &mrApproval{k: k, approved: true, actor: from}
	}
	for _, uid := range slices.Sorted(maps.Keys(approvals)) {
		st := approvals[uid]
		if !st.approved || slices.ContainsFunc(approvers, func(a codehost.GitLabUser) bool { return a.ID == uid }) {
			continue
		}
		id := fmt.Sprintf("%sapproval-removed:%d:%d", key, uid, st.k)
		d := jam.PRReviewedData{URL: p.URL, Review: id, Outcome: outcomeApprovalRemoved, Link: link}
		if err := w.record(ctx, u.ID, ch, id, st.actor, "removed approval of "+what, d); err != nil {
			return err
		}
		st.approved = false
	}
	var ciErr error
	if mr.SHA != "" || mr.Pipeline != nil {
		d, err := w.readPipeline(ctx, project, mr, p.URL)
		if ciErr, err = w.ciRead(ctx, u.ID, p.URL, mr.SHA, d, err); err != nil {
			return err
		}
	}
	obs := jam.PRObservedData{URL: p.URL, Number: iid, Title: mr.Title, State: jam.PROpen}
	var body string
	switch mr.State {
	case codehost.MergeRequestMerged:
		obs.State, body = jam.PRMerged, "merged "+what
	case codehost.MergeRequestClosed:
		obs.State, body = jam.PRClosed, "closed "+what+" without merging"
	}
	if body != "" {
		from, err := w.gitlabAuthor(ch, mr.By)
		if err != nil {
			return err
		}
		if obs.State == jam.PRMerged {
			if err := w.mergedDone(ctx, u.ID, p.URL, key+"done", from); err != nil {
				return err
			}
		}
		if err := w.record(ctx, u.ID, ch, key+string(obs.State), from, body, obs); err != nil {
			return err
		}
		w.forget(pk) // no longer read
		return ciErr
	}
	return w.retitled(ctx, u.ID, p, obs, ciErr)
}

// approvalsOf is each user's approvals of open merge request pk (unitPRKey)
// whose entry ids start with key: remembered, else read from the unit's
// pr.reviewed events, so only the first read after a restart reads them.
func (w *prWatcher) approvalsOf(unit ident.ID, pk, key string) map[int64]*mrApproval {
	if a, ok := w.approvals[pk]; ok {
		return a
	}
	out := map[int64]*mrApproval{}
	evs := w.units.Events(unit, 0, 0)
	for _, ev := range evs {
		if ev.Kind != jam.KindPRReviewed {
			continue
		}
		rest, ok := strings.CutPrefix(ev.ID, key)
		if !ok {
			continue
		}
		what, rest, _ := strings.Cut(rest, ":")
		u, n, _ := strings.Cut(rest, ":")
		uid, err1 := strconv.ParseInt(u, 10, 64)
		k, err2 := strconv.Atoi(n)
		if err1 != nil || err2 != nil {
			continue
		}
		st := out[uid]
		if st == nil {
			st = &mrApproval{}
			out[uid] = st
		}
		switch {
		case what == "approval" && k > st.k:
			st.k, st.approved, st.actor = k, true, ident.ID(ev.Actor)
		case what == "approval-removed" && k == st.k:
			st.approved = false
		}
	}
	if len(evs) == 0 {
		// A unit always holds its unit.created: none is a failed read, so
		// the next read reads them again rather than keep this.
		return out
	}
	if w.approvals == nil {
		w.approvals = map[string]map[int64]*mrApproval{}
	}
	w.approvals[pk] = out
	return out
}

// gitlabAuthor is who a GitLab account is in ch's log (directory.author):
// the member linked to it, else the account; GitLab's ghost when it names
// none.
func (w *prWatcher) gitlabAuthor(ch jam.Channel, by codehost.GitLabUser) (ident.ID, error) {
	uid, label := strconv.FormatInt(by.ID, 10), by.Username
	if by.ID == 0 {
		uid, label = "ghost", "ghost"
	}
	from, ok := w.dir.author(codehost.KindGitLab, ch, "", uid, label)
	if !ok {
		return "", fmt.Errorf("record the author %s", label)
	}
	return from, nil
}

// pipelineCount is what a GitLab pipeline's status counts as.
func pipelineCount(status string) ciCount {
	switch status {
	case "failed", "canceling", "canceled":
		return ciFailed
	case "manual", "blocked":
		return ciWaiting
	case "created", "waiting_for_resource", "waiting_for_callback", "preparing", "pending", "running", "scheduled":
		return ciRunning
	case "success":
		return ciPassed
	}
	return ciNeither // skipped
}

// readPipeline reads mr's head pipeline, one call through the gate, and,
// when it failed, its jobs, another: the CI of the pipeline's commit, its
// failed the jobs that failed (one allowed to fail never fails it). A
// merge request with no head pipeline has none, at its head commit.
func (w *prWatcher) readPipeline(ctx context.Context, project string, mr codehost.MergeRequest, url string) (jam.CIChangedData, error) {
	d := jam.CIChangedData{URL: url, SHA: mr.SHA, Result: jam.CINone, Link: strings.TrimSuffix(mr.WebURL, "/") + "/pipelines"}
	if mr.Pipeline == nil {
		return d, nil
	}
	in := project
	if mr.Pipeline.ProjectID > 0 {
		in = strconv.FormatInt(mr.Pipeline.ProjectID, 10)
	}
	var pl codehost.Pipeline
	if err := w.call(ctx, func(ctx context.Context) (err error) { pl, err = w.gl.Pipeline(ctx, in, mr.Pipeline.ID); return err }); err != nil {
		return jam.CIChangedData{}, err
	}
	var failed []string
	c := pipelineCount(pl.Status)
	if c == ciFailed {
		var jobs []codehost.Job
		if err := w.call(ctx, func(ctx context.Context) (err error) { jobs, err = w.gl.PipelineJobs(ctx, in, pl.ID); return err }); err != nil {
			return jam.CIChangedData{}, err
		}
		for _, j := range jobs {
			if pipelineCount(j.Status) == ciFailed && !j.AllowFailure {
				failed = append(failed, j.Name)
			}
		}
	}
	d.SHA, d.Link = cmp.Or(pl.SHA, mr.SHA), cmp.Or(pl.WebURL, d.Link)
	d.Result, d.Failed = ciResult(c, failed)
	return d, nil
}

// mrKey names a merge request in held, as a gitlab signal's mr does
// (acme/ops/app!7); GitLab's paths ignore case.
func mrKey(project string, iid int) string {
	return strings.ToLower(project) + "!" + strconv.Itoa(iid)
}

var errNotGitLabMR = errors.New("not a merge request URL on the connection's GitLab")

// gitlabMR is the project (its full path) and iid of a merge request URL
// on the watcher's GitLab instance.
func (w *prWatcher) gitlabMR(raw string) (project string, iid int, err error) {
	base, err := url.Parse(w.gl.WebURL())
	if err != nil {
		return "", 0, errNotGitLabMR
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Host, base.Host) {
		return "", 0, errNotGitLabMR
	}
	path := strings.Trim(u.Path, "/")
	if prefix := strings.Trim(base.Path, "/"); prefix != "" {
		var ok bool
		if path, ok = strings.CutPrefix(path, prefix+"/"); !ok {
			return "", 0, errNotGitLabMR
		}
	}
	project, rest, ok := strings.Cut(path, "/-/merge_requests/")
	if !ok || ticketkey.ValidProject(project) != nil {
		return "", 0, errNotGitLabMR
	}
	n, _, _ := strings.Cut(rest, "/")
	if iid, err = strconv.Atoi(n); err != nil || iid < 1 {
		return "", 0, errNotGitLabMR
	}
	return project, iid, nil
}
