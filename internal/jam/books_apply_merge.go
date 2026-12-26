package jam

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/signal"
)

// A request applies when its build reaches the default branch
// (metafore/books/architecture/usage/jam/books-lifecycle.md, "Applying"),
// seen two ways. Jam follows each copy's manifest on the default branch: on
// each sweep (sweepEvery), at once on a github push to the default branch of
// a commit it hasn't read for the copy, and at once when a unit's
// pr.observed gains merge_commit, it lists the commits that changed the
// manifest since the last one it read (the copy's cursor, kept in the books
// store), and checks each, oldest first, for the requests its manifest names
// and those that remove a page whose line it drops. And when a unit's pull
// request merges, it checks the merge for the requests on the lines of the
// files the pull request changed.
//
// A check is settled once no request it names is still approved or
// building, unapplied. Until then the sweep checks it again with backoff,
// so a request applies once its build's copy matches it, restart or not. A
// check that fails, on a GitHub read or the store, is tried again the same
// way; a merge's is said in the request's conversation once it has failed
// mergeSayAfter times. Each post has an id of the commit and its outcome,
// so a check run again, either way, never says a thing twice.

const (
	// mergeRetry is how often WatchUnits sweeps the merges not yet settled
	// while the signals aren't healthy (sweepEvery), and the first wait
	// before a merge is checked again.
	mergeRetry = 10 * time.Minute
	// mergeBackoff caps the doublings of a merge's wait after a check that
	// failed: 10 minutes to 5h20m.
	mergeBackoff = 5
	// mergeSettleBackoff caps them after a check that succeeded but left the
	// merge unsettled, so a request applies soon after its store text is
	// fixed: 10 minutes to 40.
	mergeSettleBackoff = 2
	// mergeSayAfter is how many checks of a merge fail in a row before Jam
	// says so in the request's conversation.
	mergeSayAfter = 3
)

// RepoFiles reads a project's repository on GitHub with its repos: entry's
// connection: what a pull request changes, its default branch, whether
// that has a commit, the commits there that change a file, and a file at a
// commit.
type RepoFiles interface {
	// DefaultBranch is the name of repo's default branch.
	DefaultBranch(ctx context.Context, repo ProjectRepo) (string, error)
	// ManifestCommits is the commits on repo's default branch that change
	// file, after commit after, oldest first. With after "", or after no
	// longer in the file's history there, it is only the latest of them.
	ManifestCommits(ctx context.Context, repo ProjectRepo, file, after string) ([]string, error)
	// PullFiles is the paths pull request n changes.
	PullFiles(ctx context.Context, repo ProjectRepo, n int) ([]string, error)
	// OnDefaultBranch reports whether commit is on repo's default branch.
	OnDefaultBranch(ctx context.Context, repo ProjectRepo, commit string) (bool, error)
	// FileAt is the bytes of the file at file in commit, ErrNoRepoFile
	// when commit has none.
	FileAt(ctx context.Context, repo ProjectRepo, commit, file string) ([]byte, error)
}

// ErrNoRepoFile is a file a commit doesn't have.
var ErrNoRepoFile = errors.New("github: no such file")

// ErrRepoFileNotWhole is a file GitHub doesn't answer whole: too large, or
// not a file. Reading it again doesn't help.
var ErrRepoFileNotWhole = errors.New("github: not a file GitHub answers whole")

// errBadManifest is a manifest Jam can't read as one: it doesn't parse, or
// GitHub doesn't answer it whole. Checking it again doesn't help.
var errBadManifest = errors.New("not a manifest Jam can read")

// mergeCheck is where a merged pull request's check stands.
type mergeCheck struct {
	settled  bool
	tries    int       // checks since it was first seen, failed or not settled
	failures int       // checks failed in a row
	next     time.Time // when the sweep checks it again
	seen     bool      // listed by the last sweep
}

// checked records a check's outcome, and when the sweep checks again:
// after a failure the wait doubles up to mergeBackoff times, after a check
// left unsettled up to mergeSettleBackoff times.
func (c *mergeCheck) checked(settled bool, err error) {
	c.settled, c.seen = settled && err == nil, true
	c.tries++
	backoff := mergeSettleBackoff
	if err != nil {
		c.failures++
		backoff = mergeBackoff
	} else {
		c.failures = 0
	}
	c.next = time.Now().Add(mergeRetry << min(c.tries-1, backoff))
}

// mergeKey names a merged pull request's check.
func mergeKey(pr UnitPR) string { return pr.URL + " " + pr.MergeCommit }

// merged reports whether pr is merged, with its merge commit.
func merged(pr UnitPR) bool { return pr.State == PRMerged && pr.MergeCommit != "" }

// unitMerges checks u's merged pull requests: those not seen before, and,
// with due, those not settled whose wait is over. A merge not seen before,
// but for the sweep's (due), which follows them itself, has Jam follow the
// copies' manifests of u's project at once.
func (s *BookRequests) unitMerges(ctx context.Context, u UnitState, due bool) {
	if p, ok := s.Store.GetProject(string(u.Project)); ok && s.onTreeModel(ctx, p) {
		return
	}
	now := time.Now()
	fresh := false
	for _, pr := range u.PRs {
		if !merged(pr) {
			continue
		}
		s.mu.Lock()
		c := s.merges[mergeKey(pr)]
		skip := c != nil && (c.settled || !due || now.Before(c.next))
		s.mu.Unlock()
		fresh = fresh || c == nil && !due
		if !skip {
			s.checkMerge(ctx, u, pr)
		}
	}
	if fresh {
		if p, ok := s.Store.GetProject(string(u.Project)); ok {
			s.followCopies(ctx, p, true)
		}
	}
}

// sweepMerges follows every project's copies' manifests (followCopies),
// and checks the merges not settled, whose wait is over, of every unit
// whose request, or whose parent unit's, is approved or building: only
// those can apply a request. It forgets the merges of units no longer
// listed, and the follows of copies no project still has: a removed
// project's, or a copy moved.
func (s *BookRequests) sweepMerges(ctx context.Context) {
	if s.Repos == nil {
		return
	}
	copies := map[string]bool{} // by copyKey
	for _, name := range s.Store.ListProjects() {
		p, ok := s.Store.GetProject(name)
		if !ok {
			continue
		}
		if s.onTreeModel(ctx, p) {
			continue
		}
		s.followCopies(ctx, p, false)
		if p.Status == StatusRemoved {
			continue
		}
		for folder, c := range p.Books.Copies {
			copies[copyKey(folder, c)] = true
		}
	}
	s.mu.Lock()
	maps.DeleteFunc(s.follows, func(key string, _ *copyFollow) bool { return !copies[key] })
	s.mu.Unlock()
	if s.Units == nil {
		return
	}
	building := map[ident.ID]map[string]bool{} // by project
	isBuilding := func(project ident.ID, id string) bool {
		ids, ok := building[project]
		if !ok {
			ids = map[string]bool{}
			reqs, err := s.Books.Requests(ctx, string(project))
			if err != nil && !errors.Is(err, books.ErrNotFound) {
				s.log().Error("books requests: reading the requests failed", "project", project, "error", err.Error())
			}
			for _, rq := range reqs {
				if rq.State == books.Approved || rq.State == books.Building {
					ids[rq.ID] = true
				}
			}
			building[project] = ids
		}
		return ids[id]
	}
	specs := NewSpecCache(s.Books)
	units := s.Units.List(UnitFilter{})
	s.mu.Lock()
	s.waiting = false
	for _, c := range s.merges {
		c.seen = false
	}
	for _, u := range units {
		for _, pr := range u.PRs {
			if c := s.merges[mergeKey(pr)]; c != nil {
				c.seen = true
			}
		}
	}
	maps.DeleteFunc(s.merges, func(_ string, c *mergeCheck) bool { return !c.seen })
	s.mu.Unlock()
	for _, u := range units {
		if !slices.ContainsFunc(u.PRs, merged) {
			continue
		}
		if slices.ContainsFunc(s.buildsFor(ctx, specs, u), func(id string) bool { return isBuilding(u.Project, id) }) {
			s.unitMerges(ctx, u, true)
			s.mu.Lock()
			for _, pr := range u.PRs {
				if c := s.merges[mergeKey(pr)]; c != nil && !c.settled {
					s.waiting = true
				}
			}
			s.mu.Unlock()
		}
	}
}

// buildsFor is the requests u's pull requests may build: the specs of the
// units over it, the farthest first, then its own (specs.md, "Building and
// applying"), each as UnitSpec finds it in specs, or, when it can't be
// read, by the unit's key.
func (s *BookRequests) buildsFor(ctx context.Context, specs RequestReader, u UnitState) []string {
	line := []UnitState{u}
	if s.Units != nil {
		line = lineage(s.Units, u)
	}
	out := make([]string, 0, len(line))
	for i := len(line) - 1; i >= 0; i-- {
		id := RequestID(line[i])
		if rq, ok, err := UnitSpec(ctx, specs, line[i]); err == nil && ok {
			id = rq.ID
		}
		out = append(out, id)
	}
	return out
}

// checkMerge checks pr, u's merged pull request, for requests to apply
// (prMergedIn), and records where it stands. A check that has failed
// mergeSayAfter times in a row is said once in the conversation of the
// request u's work builds. A manifest Jam can't read as one is no check to
// try again: the merge is settled, and that is said once, at once.
func (s *BookRequests) checkMerge(ctx context.Context, u UnitState, pr UnitPR) {
	p, ok := s.Store.GetProject(string(u.Project))
	if !ok || p.Status == StatusRemoved || s.Repos == nil || s.onTreeModel(ctx, p) {
		return
	}
	repo, n, ok := githubPull(pr.URL)
	settled, err := true, error(nil)
	if ok {
		settled, err = s.prMergedIn(ctx, p, repo, n, pr.MergeCommit)
	}
	var bad error
	if errors.Is(err, errBadManifest) {
		bad, settled, err = err, true, nil
	}
	s.mu.Lock()
	if s.merges == nil {
		s.merges = map[string]*mergeCheck{}
	}
	c := s.merges[mergeKey(pr)]
	if c == nil {
		c = &mergeCheck{}
		s.merges[mergeKey(pr)] = c
	}
	c.checked(settled, err)
	failures := c.failures
	s.waiting = s.waiting || !c.settled
	s.mu.Unlock()
	if bad != nil {
		s.log().Warn("books requests: a merged pull request's manifest isn't one Jam can read; Jam goes on past it", "project", p.Name, "pr", pr.URL, "commit", pr.MergeCommit, "error", bad.Error())
		s.sayMerge(ctx, p, u, repo, n, pr.MergeCommit, "bad-manifest", func(id string) string {
			return fmt.Sprintf("Jam couldn't check whether pull request #%d in %s (%s) built request %s: %v. It doesn't check it again.",
				n, repo, shortCommit(pr.MergeCommit), id, bad)
		})
		return
	}
	if err == nil {
		return
	}
	s.log().Warn("books requests: checking a merged pull request failed; it is tried again", "project", p.Name, "pr", pr.URL, "commit", pr.MergeCommit, "tries", failures, "error", err.Error())
	if failures < mergeSayAfter {
		return
	}
	s.sayMerge(ctx, p, u, repo, n, pr.MergeCommit, "failed", func(id string) string {
		return fmt.Sprintf("Jam couldn't check whether pull request #%d in %s (%s) built request %s, after %d tries: %v. It keeps trying, less often.",
			n, repo, shortCommit(pr.MergeCommit), id, failures, err)
	})
}

// sayMerge says body(id) about pull request n of repo, merged as commit,
// once for outcome, in the conversation of each open request u's work
// builds.
func (s *BookRequests) sayMerge(ctx context.Context, p Project, u UnitState, repo string, n int, commit, outcome string, body func(id string) string) {
	for _, id := range s.buildsFor(ctx, s.Books, u) {
		if rq, err := s.Books.Request(ctx, string(p.ID), id); err != nil || !rq.State.Open() {
			continue
		}
		s.postAs(p, id, "books:"+id+":merge:"+commit+":"+outcome, p.mergeFrom(repo), body(id))
	}
}

// mergeFrom is who Jam posts about a merge in repo as: the repos: entry's
// connection.
func (p Project) mergeFrom(repo string) ident.ID {
	if i := slices.IndexFunc(p.Repos, func(r ProjectRepo) bool { return strings.EqualFold(r.Repo, repo) }); i >= 0 {
		return p.Repos[i].Connection
	}
	return ""
}

// prMergedIn applies the requests that pull request n of repo built, now
// merged as commit, in project p. When the pull request changes the manifest
// of a book's copy in repo, it reads the manifests of repo's copies at
// commit, and takes each open request named on the line of a file the pull
// request changed (a file's line changes only with the file, books-copy.md,
// "The manifest"): it applies one that is approved or building, that Check
// gives ready, and whose every file's hash in the copies' manifests is the
// hash of that file with the request applied to the store's text now, when
// the default branch has the merge. Each other request stays as it is, and
// Jam says why in its conversation. It reports whether the merge is settled:
// no request it names still approved or building, unapplied. It returns an
// error only for a check it couldn't finish: errBadManifest for a manifest
// the pull request changed that Jam can't read as one. Another copy's
// manifest Jam can't read counts as having no lines, and is logged.
func (s *BookRequests) prMergedIn(ctx context.Context, p Project, repo string, n int, commit string) (bool, error) {
	i := slices.IndexFunc(p.Repos, func(r ProjectRepo) bool { return strings.EqualFold(r.Repo, repo) })
	if i < 0 {
		return true, nil
	}
	m := &mergedCopies{repos: s.Repos, repo: p.Repos[i], commit: commit, copies: map[string]BookCopy{}, read: map[string]books.Manifest{}}
	for folder, c := range p.Books.Copies {
		if strings.EqualFold(c.Repo, repo) {
			m.copies[folder] = c
		}
	}
	if len(m.copies) == 0 {
		return true, nil
	}
	changed, err := s.Repos.PullFiles(ctx, m.repo, n)
	if err != nil {
		return false, fmt.Errorf("reading the pull request's files: %w", err)
	}
	if !slices.ContainsFunc(slices.Collect(maps.Keys(m.copies)), func(folder string) bool { return slices.Contains(changed, m.manifestPath(folder)) }) {
		return true, nil
	}
	// Each copy's manifest is read here, before the project's lock.
	named := map[string]bool{}
	for _, folder := range slices.Sorted(maps.Keys(m.copies)) {
		man, err := m.manifest(ctx, folder)
		if errors.Is(err, errBadManifest) && !slices.Contains(changed, m.manifestPath(folder)) {
			s.log().Warn("books requests: a copy's manifest at a commit isn't one Jam can read; Jam goes on past it", "project", p.Name, "copy", folder, "commit", commit, "error", err.Error())
			m.read[folder] = books.Manifest{}
			continue
		}
		if err != nil {
			return false, err
		}
		for _, l := range man.Lines {
			if l.Request != "" && slices.Contains(changed, path.Join(m.copies[folder].Path, l.Path)) {
				named[l.Request] = true
			}
		}
	}
	if len(named) == 0 {
		return true, nil
	}
	onDefault, err := s.Repos.OnDefaultBranch(ctx, m.repo, commit)
	if err != nil {
		return false, fmt.Errorf("finding the merge commit on the default branch: %w", err)
	}
	return s.applyNamed(ctx, p, m, fmt.Sprintf("pull request #%d merged in %s (%s)", n, m.repo.Repo, shortCommit(commit)), slices.Sorted(maps.Keys(named)), onDefault)
}

// applyNamed applies each request in ids, which m's manifests name, under
// project p's lock (applyMerged); what is what put them there, for the
// conversation, which it posts to once the lock is let go. It reports
// whether the check is settled.
func (s *BookRequests) applyNamed(ctx context.Context, p Project, m *mergedCopies, what string, ids []string, onDefault bool) (bool, error) {
	var posts []mergePost
	defer func() {
		for _, x := range posts {
			s.postAs(p, x.id, x.msgID, m.repo.Connection, x.body)
		}
	}()
	unlock, err := s.lock(ctx, p.ID)
	if err != nil {
		return false, err
	}
	defer unlock()
	settled := true
	for _, id := range ids {
		again, post, err := s.applyMerged(ctx, p, m, what, id, onDefault)
		if post != nil {
			posts = append(posts, *post)
		}
		if err != nil {
			return false, err
		}
		settled = settled && !again
	}
	return settled, nil
}

// mergePost is what applyMerged says in request id's conversation, as the
// entry msgID.
type mergePost struct {
	id, msgID, body string
}

// applyMerged applies request id, which m's manifests name, or says in its
// conversation why it doesn't, once for m's commit; what is what put it
// there ("pull request #5 merged in owner/repo (commit)"). It reports
// whether to check again: the request is still approved or building, and
// what to post, which applyNamed posts once the project's lock is let go.
func (s *BookRequests) applyMerged(ctx context.Context, p Project, m *mergedCopies, what string, id string, onDefault bool) (bool, *mergePost, error) {
	rq, err := s.Books.Request(ctx, string(p.ID), id)
	if errors.Is(err, books.ErrNotFound) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, fmt.Errorf("reading request %s: %w", id, err)
	}
	if !rq.State.Open() {
		return false, nil, nil // applied, perhaps by an earlier build, or removed
	}
	again := rq.State == books.Approved || rq.State == books.Building
	why := func(outcome, reason string) (bool, *mergePost, error) {
		return again, &mergePost{id: id, msgID: "books:" + id + ":merge:" + m.commit + ":" + outcome,
			body: fmt.Sprintf("Jam didn't apply request %s when %s: %s.", id, what, reason)}, nil
	}
	switch {
	case !onDefault:
		return why("off-default", "the default branch doesn't have the merge")
	case !again:
		return why(string(rq.State), fmt.Sprintf("it's %s, not approved or building", rq.State))
	case rq.Check == nil || !rq.Check.Ready:
		return why("not-ready", "Check doesn't give it ready")
	}
	want, err := (&BooksExport{books: s.Books, log: s.log()}).request(ctx, string(p.ID), p.Name, id, m.copies)
	if x, ok := errors.AsType[*exportRefusal](err); ok {
		return why("refused", x.msg)
	}
	if err != nil {
		return false, nil, fmt.Errorf("working out request %s's files: %w", id, err)
	}
	if differ := m.differ(id, want); len(differ) > 0 {
		return why("differs", "the copy isn't the request applied to the books now ("+strings.Join(differ, "; ")+"): export it again, or fix the request")
	}
	tree, _, err := s.tree(ctx, string(p.ID))
	if err != nil {
		return false, nil, fmt.Errorf("reading the books: %w", err)
	}
	if err := s.applyTree(ctx, p, tree, id, m.commit); err != nil {
		if _, refused := errors.AsType[*BookRequestError](err); !refused {
			return false, nil, fmt.Errorf("applying request %s: %w", id, err)
		}
		return why("refused", err.Error())
	}
	s.recheck(ctx, p)
	return false, &mergePost{id: id, msgID: "books:" + id + ":merge:" + m.commit + ":applied",
		body: fmt.Sprintf("Jam applied request %s, as %s: its text is the books' now.", id, what)}, nil
}

// onTreeModel reports whether p's books are on the block model, where a
// copy's manifest and a merged pull request build nothing (phase 6 removes
// this code): merge checks and copy following skip such a project. A model
// that can't be read is logged and the project skipped this round.
func (s *BookRequests) onTreeModel(ctx context.Context, p Project) bool {
	model, err := s.model(ctx, p)
	if err != nil {
		s.log().Error("books requests: reading the books' model failed; the project's merges are skipped this round", "project", p.Name, "error", err.Error())
		return true
	}
	return model == books.ModelTree
}

// copyFollow is where following a copy's manifest stands: the last commit
// checked, the commit before it that changed the manifest ("" when Jam
// doesn't know it), and its check; and the last pushed commit Jam listed
// the manifest's commits for.
type copyFollow struct {
	commit, prev string
	pushed       string
	mergeCheck
}

// copyKey is the key of folder's copy c, its cursor's in the books store:
// a copy moved to another repo or path is followed afresh.
func copyKey(folder string, c BookCopy) string {
	return folder + " " + strings.ToLower(c.Repo) + " " + c.Path
}

// followCopies follows each of project p's copies' manifests (followCopy).
func (s *BookRequests) followCopies(ctx context.Context, p Project, now bool) {
	if s.Repos == nil || p.Status == StatusRemoved || s.onTreeModel(ctx, p) {
		return
	}
	for _, folder := range slices.Sorted(maps.Keys(p.Books.Copies)) {
		s.followCopy(ctx, p, folder, now)
	}
}

// followCopy lists the commits on the default branch that changed folder's
// copy's manifest since its cursor, checks each, oldest first, against the
// one before it (manifestChanged), and moves the cursor past each one
// checked. With none new, it checks the cursor's commit again when its check
// isn't settled and its wait is over, or with now, or when it was never
// checked here (Jam restarted since). A copy whose cursor is unset starts
// from the latest commit that changed its manifest. A read or check that
// fails waits, as a merge's does, unless now. It reports whether it listed
// the commits.
func (s *BookRequests) followCopy(ctx context.Context, p Project, folder string, now bool) bool {
	s.following.Lock()
	defer s.following.Unlock()
	c := p.Books.Copies[folder]
	i := slices.IndexFunc(p.Repos, func(r ProjectRepo) bool { return strings.EqualFold(r.Repo, c.Repo) })
	if i < 0 {
		return false
	}
	repo, key, file := p.Repos[i], copyKey(folder, c), path.Join(c.Path, books.ManifestFile)
	cursor, err := s.Books.CopyCursor(ctx, string(p.ID), key)
	if errors.Is(err, books.ErrNotFound) {
		return false // no books imported yet
	}
	if err != nil {
		s.log().Error("books requests: reading a copy's cursor failed", "project", p.Name, "copy", folder, "error", err.Error())
		return false
	}
	s.mu.Lock()
	if s.follows == nil {
		s.follows = map[string]*copyFollow{}
	}
	f := s.follows[key]
	if f == nil {
		f = &copyFollow{}
		s.follows[key] = f
	}
	waiting := f.tries > 0 && !now && time.Now().Before(f.next)
	failing := waiting && f.failures > 0
	s.mu.Unlock()
	if failing {
		return false
	}
	commits, err := s.Repos.ManifestCommits(ctx, repo, file, cursor)
	if err != nil {
		s.followed(p, folder, f, "", cursor, false, fmt.Errorf("listing the commits that change %s: %w", file, err))
		return false
	}
	if len(commits) == 0 {
		s.mu.Lock()
		done := cursor == "" || f.commit == cursor && (f.settled || waiting)
		prev := ""
		if f.commit == cursor {
			prev = f.prev
		}
		s.mu.Unlock()
		if !done {
			settled, err := s.manifestChanged(ctx, p, repo, folder, prev, cursor)
			s.followed(p, folder, f, prev, cursor, settled, err)
		}
		return true
	}
	prev := cursor
	for _, commit := range commits {
		settled, err := s.manifestChanged(ctx, p, repo, folder, prev, commit)
		s.followed(p, folder, f, prev, commit, settled, err)
		if err != nil {
			return true
		}
		prev = commit
		if err := s.Books.SetCopyCursor(ctx, string(p.ID), key, commit); err != nil {
			s.log().Error("books requests: storing a copy's cursor failed", "project", p.Name, "copy", folder, "commit", commit, "error", err.Error())
			return true
		}
	}
	return true
}

// pushed follows at once each copy's manifest in the repo of sig, a github
// push, when it pushed the repo's default branch to a commit Jam hasn't
// read for the copy: its cursor, or the last push it listed the commits
// for. A push of a commit read costs no GitHub call; the default branch is
// read once for each repo.
func (s *BookRequests) pushed(ctx context.Context, sig signal.Signal) {
	g := sig.GitHub
	if s.Repos == nil || g == nil || g.Event != "push" || g.Ref == "" || g.SHA == "" {
		return
	}
	for _, name := range s.Store.ListProjects() {
		p, ok := s.Store.GetProject(name)
		if !ok || p.Status == StatusRemoved || s.onTreeModel(ctx, p) {
			continue
		}
		for _, folder := range slices.Sorted(maps.Keys(p.Books.Copies)) {
			c := p.Books.Copies[folder]
			i := slices.IndexFunc(p.Repos, func(r ProjectRepo) bool { return strings.EqualFold(r.Repo, c.Repo) })
			if !strings.EqualFold(c.Repo, g.Repo) || i < 0 {
				continue
			}
			key := copyKey(folder, c)
			cursor, err := s.Books.CopyCursor(ctx, string(p.ID), key)
			if err != nil {
				continue // followCopy logs it on the sweep
			}
			s.mu.Lock()
			f := s.follows[key]
			read := g.SHA == cursor || f != nil && f.pushed == g.SHA
			s.mu.Unlock()
			if read {
				continue
			}
			branch, err := s.defaultBranch(ctx, p.Repos[i])
			if err != nil {
				s.log().Warn("books requests: reading a repo's default branch failed; the sweep follows its copies", "project", p.Name, "repo", c.Repo, "error", err.Error())
				continue
			}
			if g.Ref != branch || !s.followCopy(ctx, p, folder, false) {
				continue
			}
			s.mu.Lock()
			if f := s.follows[key]; f != nil {
				f.pushed = g.SHA
			}
			s.mu.Unlock()
		}
	}
}

// repoKey is the key of repo's default branch.
func repoKey(repo ProjectRepo) string {
	return strings.ToLower(repo.Repo) + " " + string(repo.Connection)
}

// defaultBranch is repo's default branch, read once.
func (s *BookRequests) defaultBranch(ctx context.Context, repo ProjectRepo) (string, error) {
	s.mu.Lock()
	branch, ok := s.branches[repoKey(repo)]
	s.mu.Unlock()
	if ok {
		return branch, nil
	}
	branch, err := s.Repos.DefaultBranch(ctx, repo)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	if s.branches == nil {
		s.branches = map[string]string{}
	}
	s.branches[repoKey(repo)] = branch
	s.mu.Unlock()
	return branch, nil
}

// sweepEvery is how often WatchUnits sweeps now: every Backstop, and no
// more often than mergeRetry, while the signals of each connection a copy
// is followed through are healthy, as a push signal then wakes the check,
// and no check waits to be tried again (rechecking); else every
// mergeRetry, so a check waiting is tried again once its wait is over.
// lapse, when not zero, is when the first of them stops being healthy, so
// the sweep may be due sooner.
func (s *BookRequests) sweepEvery() (every time.Duration, lapse time.Time) {
	if s.Health == nil || s.Backstop <= mergeRetry || s.rechecking() {
		return mergeRetry, time.Time{}
	}
	conns := s.followedConnections()
	if len(conns) == 0 {
		return mergeRetry, time.Time{}
	}
	for _, name := range conns {
		if !s.Health.Healthy(name, s.Backstop) {
			return mergeRetry, time.Time{}
		}
		at, _ := s.Health.Last(name)
		if end := at.Add(s.Backstop); lapse.IsZero() || end.Before(lapse) {
			lapse = end
		}
	}
	return s.Backstop, lapse
}

// rechecking reports whether a check waits to be tried again: a building
// unit's merge, or a copy's commit, left unsettled.
func (s *BookRequests) rechecking() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.waiting || slices.ContainsFunc(slices.Collect(maps.Values(s.follows)), func(f *copyFollow) bool { return f.tries > 0 && !f.settled })
}

// sweepWait is how long after now WatchUnits next looks at the sweep: when
// it is due since the sweep at last, or sooner, when a connection's
// signals stop being healthy, which shortens the interval; and at least
// every mergeRetry, as a merge or a push may leave a check waiting since.
func (s *BookRequests) sweepWait(last time.Time) time.Duration {
	every, lapse := s.sweepEvery()
	d := min(time.Until(last.Add(every)), mergeRetry)
	if !lapse.IsZero() {
		d = min(d, time.Until(lapse)+time.Millisecond)
	}
	return max(d, 0)
}

// followedConnections is the names of the connections of the repos:
// entries every project's copies are followed through.
func (s *BookRequests) followedConnections() []string {
	var out []string
	for _, name := range s.Store.ListProjects() {
		p, ok := s.Store.GetProject(name)
		if !ok || p.Status == StatusRemoved {
			continue
		}
		for _, c := range p.Books.Copies {
			i := slices.IndexFunc(p.Repos, func(r ProjectRepo) bool { return strings.EqualFold(r.Repo, c.Repo) })
			if i < 0 {
				continue
			}
			if conn, ok := s.Store.GetConnection(p.Repos[i].Connection); ok && !slices.Contains(out, conn.Name) {
				out = append(out, conn.Name)
			}
		}
	}
	return out
}

// followed records f's check of commit, a fresh one, after prev, for a
// commit f didn't check last, and logs a check that failed.
func (s *BookRequests) followed(p Project, folder string, f *copyFollow, prev, commit string, settled bool, err error) {
	s.mu.Lock()
	if f.commit != commit {
		f.commit, f.prev, f.mergeCheck = commit, prev, mergeCheck{}
	}
	f.checked(settled, err)
	tries := f.failures
	s.mu.Unlock()
	if err != nil {
		s.log().Warn("books requests: following a copy's manifest failed; it is tried again", "project", p.Name, "copy", folder, "commit", commit, "tries", tries, "error", err.Error())
	}
}

// manifestChanged checks commit, on repo's default branch, which changed
// folder's copy's manifest after prev: it reads the manifests of repo's
// copies at commit, and takes each request folder's manifest names, and each
// open request that removes a page whose line commit drops (removing),
// applying it as a merged build's (applyMerged). It reports whether the
// check is settled, and returns an error only for a check it couldn't
// finish. A manifest Jam can't read as one is no check to try again: when it
// is folder's, the commit is settled, naming nothing; another copy's counts
// as having no lines. Either is logged.
func (s *BookRequests) manifestChanged(ctx context.Context, p Project, repo ProjectRepo, folder, prev, commit string) (bool, error) {
	m := &mergedCopies{repos: s.Repos, repo: repo, commit: commit, copies: map[string]BookCopy{}, read: map[string]books.Manifest{}}
	for f, c := range p.Books.Copies {
		if strings.EqualFold(c.Repo, repo.Repo) {
			m.copies[f] = c
		}
	}
	// Each copy's manifest is read here, before the project's lock.
	for _, f := range slices.Sorted(maps.Keys(m.copies)) {
		_, err := m.manifest(ctx, f)
		if errors.Is(err, errBadManifest) {
			s.log().Warn("books requests: a copy's manifest at a commit isn't one Jam can read; Jam goes on past it", "project", p.Name, "copy", f, "commit", commit, "error", err.Error())
			if f == folder {
				return true, nil
			}
			m.read[f] = books.Manifest{}
			continue
		}
		if err != nil {
			return false, err
		}
	}
	var named []string
	for _, l := range m.read[folder].Lines {
		if l.Request != "" && !slices.Contains(named, l.Request) {
			named = append(named, l.Request)
		}
	}
	removing, err := s.removing(ctx, p, m, folder, prev)
	if err != nil {
		return false, err
	}
	for _, id := range removing {
		if !slices.Contains(named, id) {
			named = append(named, id)
		}
	}
	if len(named) == 0 {
		return true, nil
	}
	slices.Sort(named)
	what := fmt.Sprintf("commit %s changed %s in %s", shortCommit(commit), m.manifestPath(folder), repo.Repo)
	return s.applyNamed(ctx, p, m, what, named, true)
}

// removing is the open requests that remove a page of folder's copy whose
// line commit m drops, as a removed page has no line to name its request:
// a page listed in the manifest at prev, and not at m's commit. With prev
// "", or a manifest there Jam can't read as one, it doesn't know what was
// listed before, and takes each removed page with no line at m's commit.
func (s *BookRequests) removing(ctx context.Context, p Project, m *mergedCopies, folder, prev string) ([]string, error) {
	reqs, err := s.Books.Requests(ctx, string(p.ID))
	if errors.Is(err, books.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the requests: %w", err)
	}
	// before is folder's lines at prev, read at the first page it needs;
	// nil when Jam doesn't know them.
	var before map[string]books.ManifestLine
	readBefore := prev != ""
	now := m.read[folder].ByPath()
	var out []string
	for _, rq := range reqs {
		if !rq.State.Open() {
			continue
		}
		parsed, _ := anchors.ParseMarkRequest(rq.ID, string(rq.Config))
		if parsed == nil {
			continue
		}
		for _, rm := range parsed.Removes {
			f, page, ok := books.SplitPath(rm.Page)
			if !ok || f != folder {
				continue
			}
			if _, listed := now[page]; listed {
				continue
			}
			if readBefore {
				readBefore = false
				pm := &mergedCopies{repos: m.repos, repo: m.repo, commit: prev, copies: m.copies, read: map[string]books.Manifest{}}
				man, err := pm.manifest(ctx, folder)
				if err != nil && !errors.Is(err, errBadManifest) {
					return nil, err
				}
				if err == nil {
					before = man.ByPath()
				}
			}
			if _, listed := before[page]; before == nil || listed {
				out = append(out, rq.ID)
				break
			}
		}
	}
	return out, nil
}

// mergedCopies is the copies in a merged pull request's repo, and their
// manifests at its merge commit.
type mergedCopies struct {
	repos  RepoFiles
	repo   ProjectRepo
	commit string
	copies map[string]BookCopy       // by book folder
	read   map[string]books.Manifest // by book folder, at commit
}

func (m *mergedCopies) manifestPath(folder string) string {
	return path.Join(m.copies[folder].Path, books.ManifestFile)
}

// manifest is the manifest of folder's copy at the merge commit, read
// once; a copy with none has no lines. One Jam can't read as a manifest is
// errBadManifest.
func (m *mergedCopies) manifest(ctx context.Context, folder string) (books.Manifest, error) {
	if man, ok := m.read[folder]; ok {
		return man, nil
	}
	b, err := m.repos.FileAt(ctx, m.repo, m.commit, m.manifestPath(folder))
	if errors.Is(err, ErrNoRepoFile) {
		b, err = nil, nil
	}
	if errors.Is(err, ErrRepoFileNotWhole) {
		return books.Manifest{}, fmt.Errorf("%w: %v", errBadManifest, err)
	}
	if err != nil {
		return books.Manifest{}, fmt.Errorf("reading %s at %s: %w", m.manifestPath(folder), shortCommit(m.commit), err)
	}
	man, err := books.ParseManifest(b)
	if err != nil {
		return books.Manifest{}, fmt.Errorf("%w: %s at %s: %v", errBadManifest, m.manifestPath(folder), shortCommit(m.commit), err)
	}
	m.read[folder] = man
	return man, nil
}

// differ is how the copies' manifests differ from want, request id's
// export now: a file it writes with no line or another hash, a page it
// removes that still has a line, or a line naming id for a file it doesn't
// write. None: the copies are the request applied to the books now.
func (m *mergedCopies) differ(id string, want []BookExportCopy) []string {
	var out []string
	wanted := map[string]bool{} // copy folder and path
	for _, c := range want {
		lines := m.read[c.Book].ByPath()
		for _, f := range c.Files {
			wanted[c.Book+"/"+f.Path] = true
			l, ok := lines[f.Path]
			switch {
			case !ok:
				out = append(out, fmt.Sprintf("%s has no line for %s", m.manifestPath(c.Book), f.Path))
			case l.Hash != f.Hash:
				out = append(out, fmt.Sprintf("%s's hash for %s is %s, not %s", m.manifestPath(c.Book), f.Path, l.Hash, f.Hash))
			}
		}
		for _, rm := range c.Removed {
			if _, ok := lines[rm]; ok {
				out = append(out, fmt.Sprintf("%s still lists %s, which the request removes", m.manifestPath(c.Book), rm))
			}
		}
	}
	for _, folder := range slices.Sorted(maps.Keys(m.read)) {
		for _, l := range m.read[folder].Lines {
			if l.Request == id && !wanted[folder+"/"+l.Path] {
				out = append(out, fmt.Sprintf("%s names it for %s, which it doesn't change now", m.manifestPath(folder), l.Path))
			}
		}
	}
	return out
}

// shortCommit is commit's first 12 characters.
func shortCommit(commit string) string {
	return commit[:min(len(commit), 12)]
}

// githubPull is the repo ("owner/name") and number of a github.com pull
// request URL.
func githubPull(raw string) (repo string, n int, ok bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Host != "github.com" {
		return "", 0, false
	}
	seg := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(seg) < 4 || seg[2] != "pull" {
		return "", 0, false
	}
	if n, err = strconv.Atoi(seg[3]); err != nil || n < 1 {
		return "", 0, false
	}
	return seg[0] + "/" + seg[1], n, true
}

// pullFilesPages is how many pages of a pull request's files PullFiles
// reads, as GitHub lists no more.
const pullFilesPages = 30

// PullFiles implements RepoFiles: GitHub's list of a pull request's files,
// up to the 3000 it lists. It logs a pull request that has that many, as
// GitHub leaves out any more (a list of exactly 3000 can't tell).
func (g *GitHubCommits) PullFiles(ctx context.Context, repo ProjectRepo, n int) ([]string, error) {
	const perPage = 100
	var out []string
	for page := 1; page <= pullFilesPages; page++ {
		var files []struct {
			Filename string `json:"filename"`
		}
		err := g.get(ctx, repo, "/pulls/"+strconv.Itoa(n)+"/files?per_page="+strconv.Itoa(perPage)+"&page="+strconv.Itoa(page), &files)
		if errors.Is(err, errNoCommit) {
			return nil, fmt.Errorf("github: no pull request %s#%d", repo.Repo, n)
		}
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			out = append(out, f.Filename)
		}
		if len(files) < perPage {
			return out, nil
		}
	}
	g.log().Warn("github: a pull request changes 3000 or more files, as many as GitHub lists; Jam reads only those it lists",
		"repo", repo.Repo, "pr", n, "files", len(out))
	return out, nil
}

// manifestCommitsPages is how many pages of a file's commits
// ManifestCommits reads looking for the commit it lists after.
const manifestCommitsPages = 10

// ManifestCommits implements RepoFiles: GitHub's list of the commits on the
// default branch that change file, newest first, read until it reaches
// after. It logs an after it doesn't reach, and answers only the latest.
func (g *GitHubCommits) ManifestCommits(ctx context.Context, repo ProjectRepo, file, after string) ([]string, error) {
	const perPage = 100
	var out []string
	for page := 1; page <= manifestCommitsPages; page++ {
		var commits []struct {
			SHA string `json:"sha"`
		}
		err := g.get(ctx, repo, "/commits?path="+url.QueryEscape(file)+"&per_page="+strconv.Itoa(perPage)+"&page="+strconv.Itoa(page), &commits)
		if errors.Is(err, errNoCommit) {
			return nil, fmt.Errorf("github: no repository %s", repo.Repo)
		}
		if err != nil {
			return nil, err
		}
		for _, c := range commits {
			if after == "" {
				return []string{c.SHA}, nil
			}
			if c.SHA == after {
				slices.Reverse(out)
				return out, nil
			}
			out = append(out, c.SHA)
		}
		if len(commits) < perPage {
			break
		}
	}
	if after == "" || len(out) == 0 {
		return nil, nil
	}
	g.log().Warn("github: the last commit Jam read of a manifest isn't in its history on the default branch; Jam goes on from the latest",
		"repo", repo.Repo, "file", file, "after", after)
	return out[:1], nil
}

// FileAt implements RepoFiles: GitHub's contents of file at commit, up to
// the 1 MB its contents API answers in full.
func (g *GitHubCommits) FileAt(ctx context.Context, repo ProjectRepo, commit, file string) ([]byte, error) {
	segs := strings.Split(file, "/")
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	var c struct {
		Type     string `json:"type"`
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
	}
	err := g.get(ctx, repo, "/contents/"+strings.Join(segs, "/")+"?ref="+url.QueryEscape(commit), &c)
	if errors.Is(err, errNoCommit) {
		return nil, ErrNoRepoFile
	}
	if err != nil {
		return nil, err
	}
	if c.Type != "file" || c.Encoding != "base64" {
		return nil, fmt.Errorf("%w: %s at %s (type %q, encoding %q)", ErrRepoFileNotWhole, file, shortCommit(commit), c.Type, c.Encoding)
	}
	return base64.StdEncoding.DecodeString(strings.ReplaceAll(c.Content, "\n", ""))
}
