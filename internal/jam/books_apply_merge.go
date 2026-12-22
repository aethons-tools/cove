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
// merge here. A check that fails, on a GitHub read or the store, is said
// once in the request's conversation and tried again every mergeRetry, and
// again after a restart; each post has an id of the merge's, so a check
// run again never says a thing twice.

// mergeRetry is how often WatchUnits sweeps the merged pull requests it
// hasn't checked: one whose check failed, or that merged while Jam was down.
const mergeRetry = 10 * time.Minute

// RepoFiles reads a project's repository on GitHub with its repos: entry's
// connection: what a pull request changes, a commit's first parent and
// whether the default branch has it, and a file at a commit.
type RepoFiles interface {
	// PullFiles is the paths pull request n changes.
	PullFiles(ctx context.Context, repo ProjectRepo, n int) ([]string, error)
	// FirstParent is commit's first parent: for a merged pull request's
	// merge commit, the base it merged onto.
	FirstParent(ctx context.Context, repo ProjectRepo, commit string) (string, error)
	// OnDefaultBranch reports whether commit is on repo's default branch.
	OnDefaultBranch(ctx context.Context, repo ProjectRepo, commit string) (bool, error)
	// FileAt is the bytes of the file at file in commit, ErrNoRepoFile
	// when commit has none.
	FileAt(ctx context.Context, repo ProjectRepo, commit, file string) ([]byte, error)
}

// ErrNoRepoFile is a file a commit doesn't have.
var ErrNoRepoFile = errors.New("github: no such file")

// mergeKey names a merged pull request's check.
func mergeKey(pr UnitPR) string { return pr.URL + " " + pr.MergeCommit }

// unitMerges checks each of u's merged pull requests that it hasn't yet.
func (s *BookRequests) unitMerges(ctx context.Context, u UnitState) {
	for _, pr := range u.PRs {
		if pr.State == PRMerged && pr.MergeCommit != "" && !s.mergeChecked(pr) {
			s.checkMerge(ctx, u, pr)
		}
	}
}

func (s *BookRequests) mergeChecked(pr UnitPR) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.merges[mergeKey(pr)]
}

// sweepMerges checks the merged pull requests not yet checked of every unit
// whose request, or whose parent unit's, is building: only those can apply
// a request.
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
	for _, u := range s.Units.List(UnitFilter{}) {
		if !slices.ContainsFunc(u.PRs, func(pr UnitPR) bool { return pr.State == PRMerged && pr.MergeCommit != "" && !s.mergeChecked(pr) }) {
			continue
		}
		if slices.ContainsFunc(s.buildsFor(u), func(id string) bool { return isBuilding(u.Project, id) }) {
			s.unitMerges(ctx, u)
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
// (prMergedIn). A check that fails is said in the conversation of the
// request u's work builds, and left to try again.
func (s *BookRequests) checkMerge(ctx context.Context, u UnitState, pr UnitPR) {
	p, ok := s.Store.GetProject(string(u.Project))
	if !ok || p.Status == StatusRemoved || s.Repos == nil {
		return
	}
	repo, n, ok := githubPull(pr.URL)
	if !ok {
		s.markMerge(pr)
		return
	}
	err := s.prMergedIn(ctx, p, repo, n, pr.MergeCommit)
	if err == nil {
		s.markMerge(pr)
		return
	}
	s.log().Warn("books requests: checking a merged pull request failed; it is tried again", "project", p.Name, "pr", pr.URL, "commit", pr.MergeCommit, "error", err.Error())
	for _, id := range s.buildsFor(u) {
		if rq, err := s.Books.Request(ctx, string(p.ID), id); err != nil || !rq.State.Open() {
			continue
		}
		s.postAs(p, id, "books:"+id+":merge:"+pr.MergeCommit+":failed", p.mergeFrom(repo),
			fmt.Sprintf("Jam couldn't yet check whether pull request #%d in %s (%s) built request %s: %v. It tries again every %s.",
				n, repo, shortCommit(pr.MergeCommit), id, err, mergeRetry))
	}
}

func (s *BookRequests) markMerge(pr UnitPR) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.merges == nil {
		s.merges = map[string]bool{}
	}
	s.merges[mergeKey(pr)] = true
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
// manifest of a book's copy in repo, it reads that manifest at commit and
// at its first parent, and takes each open request named on a line the
// pull request changed: it applies one that is building, that Check gives
// ready, and whose every file's hash in the copies' manifests is the hash
// of that file with the request applied to the store's text now, when the
// default branch has the merge. Each other request stays as it is, and Jam
// says why in its conversation. A request already applied or removed is
// passed over. It returns an error only for a check it couldn't finish.
func (s *BookRequests) prMergedIn(ctx context.Context, p Project, repo string, n int, commit string) error {
	i := slices.IndexFunc(p.Repos, func(r ProjectRepo) bool { return strings.EqualFold(r.Repo, repo) })
	if i < 0 {
		return nil
	}
	m := &mergedCopies{repos: s.Repos, repo: p.Repos[i], commit: commit, copies: map[string]BookCopy{}, read: map[string]books.Manifest{}}
	for folder, c := range p.Books.Copies {
		if strings.EqualFold(c.Repo, repo) {
			m.copies[folder] = c
		}
	}
	if len(m.copies) == 0 {
		return nil
	}
	changed, err := s.Repos.PullFiles(ctx, m.repo, n)
	if err != nil {
		return fmt.Errorf("reading the pull request's files: %w", err)
	}
	var touched []string // the copies whose manifest it changes
	for _, folder := range slices.Sorted(maps.Keys(m.copies)) {
		if slices.Contains(changed, m.manifestPath(folder)) {
			touched = append(touched, folder)
		}
	}
	if len(touched) == 0 {
		return nil
	}
	// Each copy's manifest is read here, before the project's lock.
	for _, folder := range slices.Sorted(maps.Keys(m.copies)) {
		if _, err := m.manifest(ctx, folder, commit); err != nil {
			return err
		}
	}
	base, err := s.Repos.FirstParent(ctx, m.repo, commit)
	if err != nil {
		return fmt.Errorf("reading the merge commit's parent: %w", err)
	}
	named := map[string]bool{}
	for _, folder := range touched {
		before, err := m.manifest(ctx, folder, base)
		if err != nil {
			return err
		}
		was := before.ByPath()
		for _, l := range m.read[folder].Lines {
			if l.Request != "" && was[l.Path] != l {
				named[l.Request] = true
			}
		}
	}
	if len(named) == 0 {
		return nil
	}
	onDefault, err := s.Repos.OnDefaultBranch(ctx, m.repo, commit)
	if err != nil {
		return fmt.Errorf("finding the merge commit on the default branch: %w", err)
	}
	defer s.lock(p.ID)()
	for _, id := range slices.Sorted(maps.Keys(named)) {
		if err := s.applyMerged(ctx, p, m, n, id, onDefault); err != nil {
			return err
		}
	}
	return nil
}

// applyMerged applies request id, which a manifest line pull request n
// changed names, or says in its conversation why it doesn't.
func (s *BookRequests) applyMerged(ctx context.Context, p Project, m *mergedCopies, n int, id string, onDefault bool) error {
	rq, err := s.Books.Request(ctx, string(p.ID), id)
	if errors.Is(err, books.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading request %s: %w", id, err)
	}
	if !rq.State.Open() {
		return nil // applied, perhaps by an earlier build, or removed
	}
	from := m.repo.Connection
	merged := fmt.Sprintf("pull request #%d merged in %s (%s)", n, m.repo.Repo, shortCommit(m.commit))
	msgID := "books:" + id + ":merge:" + m.commit
	why := func(reason string) {
		s.postAs(p, id, msgID, from, fmt.Sprintf("Jam didn't apply request %s when %s: %s.", id, merged, reason))
	}
	switch {
	case !onDefault:
		why("the default branch doesn't have the merge")
		return nil
	case rq.State != books.Building:
		why(fmt.Sprintf("it's %s, not building", rq.State))
		return nil
	case rq.Check == nil || !rq.Check.Ready:
		why("Check doesn't give it ready")
		return nil
	}
	want, err := (&BooksExport{books: s.Books, log: s.log()}).request(ctx, string(p.ID), p.Name, id, m.copies)
	if x, ok := errors.AsType[*exportRefusal](err); ok {
		why(x.msg)
		return nil
	}
	if err != nil {
		return fmt.Errorf("working out request %s's files: %w", id, err)
	}
	if differ := m.differ(id, want); len(differ) > 0 {
		why("the copy isn't the request applied to the books now (" + strings.Join(differ, "; ") + "): export it again, or fix the request")
		return nil
	}
	tree, _, err := s.tree(ctx, string(p.ID))
	if err != nil {
		return fmt.Errorf("reading the books: %w", err)
	}
	if err := s.applyTree(ctx, p, tree, id, m.commit); err != nil {
		if _, refused := errors.AsType[*BookRequestError](err); !refused {
			return fmt.Errorf("applying request %s: %w", id, err)
		}
		why(err.Error())
		return nil
	}
	s.recheck(ctx, p)
	s.postAs(p, id, msgID, from, fmt.Sprintf("Jam applied request %s, as %s: its text is the books' now.", id, merged))
	return nil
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

// manifest is the manifest of folder's copy at commit, kept when commit is
// the merge's; a copy with none has no lines.
func (m *mergedCopies) manifest(ctx context.Context, folder, commit string) (books.Manifest, error) {
	if man, ok := m.read[folder]; ok && commit == m.commit {
		return man, nil
	}
	b, err := m.repos.FileAt(ctx, m.repo, commit, m.manifestPath(folder))
	if errors.Is(err, ErrNoRepoFile) {
		b, err = nil, nil
	}
	if err != nil {
		return books.Manifest{}, fmt.Errorf("reading %s at %s: %w", m.manifestPath(folder), shortCommit(commit), err)
	}
	man, err := books.ParseManifest(b)
	if err != nil {
		return books.Manifest{}, fmt.Errorf("%s at %s: %w", m.manifestPath(folder), shortCommit(commit), err)
	}
	if commit == m.commit {
		m.read[folder] = man
	}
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

// PullFiles implements RepoFiles: GitHub's list of a pull request's files,
// up to the 3000 it lists.
func (g *GitHubCommits) PullFiles(ctx context.Context, repo ProjectRepo, n int) ([]string, error) {
	const perPage = 100
	var out []string
	for page := 1; page <= 30; page++ {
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
			break
		}
	}
	return out, nil
}

// FirstParent implements RepoFiles.
func (g *GitHubCommits) FirstParent(ctx context.Context, repo ProjectRepo, commit string) (string, error) {
	var c struct {
		Parents []struct {
			SHA string `json:"sha"`
		} `json:"parents"`
	}
	err := g.get(ctx, repo, "/commits/"+url.PathEscape(commit), &c)
	if errors.Is(err, errNoCommit) {
		return "", fmt.Errorf("github: %s has no commit %s", repo.Repo, shortCommit(commit))
	}
	if err != nil {
		return "", err
	}
	if len(c.Parents) == 0 {
		return "", fmt.Errorf("github: commit %s has no parent", shortCommit(commit))
	}
	return c.Parents[0].SHA, nil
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
