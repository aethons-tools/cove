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
	"github.com/aethons-tools/cove/internal/ident"
)

// A request applies when the pull request that built it merges
// (metafore/books/architecture/usage/jam/books-lifecycle.md, "Applying"):
// WatchUnits sees a unit's pr.observed with merge_commit, and checks the
// merge here. A merge is settled once every request it names is applied or
// removed, or it names none. Until then, while one of them is building, the
// sweep checks it again with backoff, so a request applies once its build's
// copy matches it, restart or not. A check that fails, on a GitHub read or
// the store, is tried again the same way, and said in the request's
// conversation once it has failed mergeSayAfter times. Each post has an id
// of the merge and its outcome, so a check run again never says a thing
// twice.

const (
	// mergeRetry is how often WatchUnits sweeps the merges not yet settled,
	// and the first wait before a merge is checked again.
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
// connection: what a pull request changes, whether the default branch has
// a commit, and a file at a commit.
type RepoFiles interface {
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

// mergeCheck is where a merged pull request's check stands.
type mergeCheck struct {
	settled  bool
	tries    int       // checks since it was first seen, failed or not settled
	failures int       // checks failed in a row
	next     time.Time // when the sweep checks it again
	seen     bool      // listed by the last sweep
}

// mergeKey names a merged pull request's check.
func mergeKey(pr UnitPR) string { return pr.URL + " " + pr.MergeCommit }

// merged reports whether pr is merged, with its merge commit.
func merged(pr UnitPR) bool { return pr.State == PRMerged && pr.MergeCommit != "" }

// unitMerges checks u's merged pull requests: those not seen before, and,
// with due, those not settled whose wait is over.
func (s *BookRequests) unitMerges(ctx context.Context, u UnitState, due bool) {
	now := time.Now()
	for _, pr := range u.PRs {
		if !merged(pr) {
			continue
		}
		s.mu.Lock()
		c := s.merges[mergeKey(pr)]
		skip := c != nil && (c.settled || !due || now.Before(c.next))
		s.mu.Unlock()
		if !skip {
			s.checkMerge(ctx, u, pr)
		}
	}
}

// sweepMerges checks the merges not settled, whose wait is over, of every
// unit whose request, or whose parent unit's, is building: only those can
// apply a request. It forgets the merges of units no longer listed.
func (s *BookRequests) sweepMerges(ctx context.Context) {
	if s.Units == nil || s.Repos == nil {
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
				if rq.State == books.Building {
					ids[rq.ID] = true
				}
			}
			building[project] = ids
		}
		return ids[id]
	}
	units := s.Units.List(UnitFilter{})
	s.mu.Lock()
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
		if slices.ContainsFunc(s.buildsFor(u), func(id string) bool { return isBuilding(u.Project, id) }) {
			s.unitMerges(ctx, u, true)
		}
	}
}

// buildsFor is the requests u's pull requests may build: its parent unit's
// and its own.
func (s *BookRequests) buildsFor(u UnitState) []string {
	var out []string
	if u.Parent != "" && s.Units != nil {
		if parent, ok := s.Units.Unit(u.Parent); ok {
			out = append(out, RequestID(parent))
		}
	}
	return append(out, RequestID(u))
}

// checkMerge checks pr, u's merged pull request, for requests to apply
// (prMergedIn), and records where it stands. A check that has failed
// mergeSayAfter times in a row is said once in the conversation of the
// request u's work builds.
func (s *BookRequests) checkMerge(ctx context.Context, u UnitState, pr UnitPR) {
	p, ok := s.Store.GetProject(string(u.Project))
	if !ok || p.Status == StatusRemoved || s.Repos == nil {
		return
	}
	repo, n, ok := githubPull(pr.URL)
	settled, err := true, error(nil)
	if ok {
		settled, err = s.prMergedIn(ctx, p, repo, n, pr.MergeCommit)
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
	c.settled, c.seen = settled && err == nil, true
	c.tries++
	if err != nil {
		c.failures++
	} else {
		c.failures = 0
	}
	backoff := mergeSettleBackoff
	if err != nil {
		backoff = mergeBackoff
	}
	c.next = time.Now().Add(mergeRetry << min(c.tries-1, backoff))
	failures := c.failures
	s.mu.Unlock()
	if err == nil {
		return
	}
	s.log().Warn("books requests: checking a merged pull request failed; it is tried again", "project", p.Name, "pr", pr.URL, "commit", pr.MergeCommit, "tries", failures, "error", err.Error())
	if failures < mergeSayAfter {
		return
	}
	for _, id := range s.buildsFor(u) {
		if rq, err := s.Books.Request(ctx, string(p.ID), id); err != nil || !rq.State.Open() {
			continue
		}
		s.postAs(p, id, "books:"+id+":merge:"+pr.MergeCommit+":failed", p.mergeFrom(repo),
			fmt.Sprintf("Jam couldn't check whether pull request #%d in %s (%s) built request %s, after %d tries: %v. It keeps trying, less often.",
				n, repo, shortCommit(pr.MergeCommit), id, failures, err))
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
// merged as commit, in project p. When the pull request changes the
// manifest of a book's copy in repo, it reads the manifests of repo's
// copies at commit, and takes each open request named on the line of a
// file the pull request changed (a file's line changes only with the file,
// books-copy.md, "The manifest"): it applies one that is building, that
// Check gives ready, and whose every file's hash in the copies' manifests
// is the hash of that file with the request applied to the store's text
// now, when the default branch has the merge. Each other request stays as
// it is, and Jam says why in its conversation. It reports whether the merge
// is settled: every request it names applied or removed. It returns an
// error only for a check it couldn't finish.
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
	defer s.lock(p.ID)()
	settled := true
	for _, id := range slices.Sorted(maps.Keys(named)) {
		open, err := s.applyMerged(ctx, p, m, n, id, onDefault)
		if err != nil {
			return false, err
		}
		settled = settled && !open
	}
	return settled, nil
}

// applyMerged applies request id, which the line of a file pull request n
// changed names, or says in its conversation why it doesn't. It reports
// whether the request is still open.
func (s *BookRequests) applyMerged(ctx context.Context, p Project, m *mergedCopies, n int, id string, onDefault bool) (bool, error) {
	rq, err := s.Books.Request(ctx, string(p.ID), id)
	if errors.Is(err, books.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reading request %s: %w", id, err)
	}
	if !rq.State.Open() {
		return false, nil // applied, perhaps by an earlier build, or removed
	}
	from := m.repo.Connection
	merged := fmt.Sprintf("pull request #%d merged in %s (%s)", n, m.repo.Repo, shortCommit(m.commit))
	why := func(outcome, reason string) (bool, error) {
		s.postAs(p, id, "books:"+id+":merge:"+m.commit+":"+outcome, from, fmt.Sprintf("Jam didn't apply request %s when %s: %s.", id, merged, reason))
		return true, nil
	}
	switch {
	case !onDefault:
		return why("off-default", "the default branch doesn't have the merge")
	case rq.State != books.Building:
		return why(string(rq.State), fmt.Sprintf("it's %s, not building; Jam checks again while it is building", rq.State))
	case rq.Check == nil || !rq.Check.Ready:
		return why("not-ready", "Check doesn't give it ready")
	}
	want, err := (&BooksExport{books: s.Books, log: s.log()}).request(ctx, string(p.ID), p.Name, id, m.copies)
	if x, ok := errors.AsType[*exportRefusal](err); ok {
		return why("refused", x.msg)
	}
	if err != nil {
		return false, fmt.Errorf("working out request %s's files: %w", id, err)
	}
	if differ := m.differ(id, want); len(differ) > 0 {
		return why("differs", "the copy isn't the request applied to the books now ("+strings.Join(differ, "; ")+"): export it again, or fix the request")
	}
	tree, _, err := s.tree(ctx, string(p.ID))
	if err != nil {
		return false, fmt.Errorf("reading the books: %w", err)
	}
	if err := s.applyTree(ctx, p, tree, id, m.commit); err != nil {
		if _, refused := errors.AsType[*BookRequestError](err); !refused {
			return false, fmt.Errorf("applying request %s: %w", id, err)
		}
		return why("refused", err.Error())
	}
	s.recheck(ctx, p)
	s.postAs(p, id, "books:"+id+":merge:"+m.commit+":applied", from, fmt.Sprintf("Jam applied request %s, as %s: its text is the books' now.", id, merged))
	return false, nil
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
// once; a copy with none has no lines.
func (m *mergedCopies) manifest(ctx context.Context, folder string) (books.Manifest, error) {
	if man, ok := m.read[folder]; ok {
		return man, nil
	}
	b, err := m.repos.FileAt(ctx, m.repo, m.commit, m.manifestPath(folder))
	if errors.Is(err, ErrNoRepoFile) {
		b, err = nil, nil
	}
	if err != nil {
		return books.Manifest{}, fmt.Errorf("reading %s at %s: %w", m.manifestPath(folder), shortCommit(m.commit), err)
	}
	man, err := books.ParseManifest(b)
	if err != nil {
		return books.Manifest{}, fmt.Errorf("%s at %s: %w", m.manifestPath(folder), shortCommit(m.commit), err)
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
// GitHub leaves the rest out.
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
	g.log().Warn("github: a pull request changes more files than GitHub lists; Jam reads only the first of them",
		"repo", repo.Repo, "pr", n, "files", len(out))
	return out, nil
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
		return nil, fmt.Errorf("github: %s at %s isn't a file GitHub answers whole (type %q, encoding %q)", file, shortCommit(commit), c.Type, c.Encoding)
	}
	return base64.StdEncoding.DecodeString(strings.ReplaceAll(c.Content, "\n", ""))
}
