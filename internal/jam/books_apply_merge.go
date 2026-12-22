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

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/ident"
)

// RepoFiles reads a project's repository on GitHub with its repos: entry's
// connection: what a pull request changes, and a file at a commit.
type RepoFiles interface {
	// PullFiles is the paths pull request n changes.
	PullFiles(ctx context.Context, repo ProjectRepo, n int) ([]string, error)
	// FileAt is the bytes of the file at file in commit, ErrNoRepoFile
	// when commit has none.
	FileAt(ctx context.Context, repo ProjectRepo, commit, file string) ([]byte, error)
}

// ErrNoRepoFile is a file a commit doesn't have.
var ErrNoRepoFile = errors.New("github: no such file")

// PRMerged applies the requests that pull request n of repo built, now
// merged as commit, in project (books-lifecycle.md, "Applying"). When the
// pull request changes the manifest of a book's copy in repo, it reads that
// manifest at commit and takes each open request it names: it applies one
// that is building, that Check gives ready, and whose every file's hash in
// the copies' manifests is the hash of that file with the request applied
// to the store's text now. Each other request stays as it is, and Jam says
// why in its conversation. A request already applied or removed is passed
// over.
func (s *BookRequests) PRMerged(ctx context.Context, project ident.ID, repo string, n int, commit string) {
	p, ok := s.Store.GetProject(string(project))
	if !ok || p.Status == StatusRemoved {
		return
	}
	s.prMergedIn(ctx, p, repo, n, commit)
}

// prMergedIn is PRMerged in project p.
func (s *BookRequests) prMergedIn(ctx context.Context, p Project, repo string, n int, commit string) {
	if s.Repos == nil || commit == "" {
		return
	}
	i := slices.IndexFunc(p.Repos, func(r ProjectRepo) bool { return strings.EqualFold(r.Repo, repo) })
	if i < 0 {
		return
	}
	m := &mergedCopies{s: s, repo: p.Repos[i], commit: commit, copies: map[string]BookCopy{}, read: map[string]books.Manifest{}}
	for folder, c := range p.Books.Copies {
		if strings.EqualFold(c.Repo, repo) {
			m.copies[folder] = c
		}
	}
	if len(m.copies) == 0 {
		return
	}
	changed, err := s.Repos.PullFiles(ctx, m.repo, n)
	if err != nil {
		s.log().Error("books requests: reading a merged pull request's files failed", "project", p.Name, "repo", repo, "pr", n, "error", err.Error())
		return
	}
	named := map[string]bool{}
	for _, folder := range slices.Sorted(maps.Keys(m.copies)) {
		if !slices.Contains(changed, m.manifestPath(folder)) {
			continue
		}
		man, err := m.manifest(ctx, folder)
		if err != nil {
			s.log().Error("books requests: reading a merged copy's manifest failed", "project", p.Name, "repo", repo, "book", folder, "commit", commit, "error", err.Error())
			continue
		}
		for _, l := range man.Lines {
			if l.Request != "" {
				named[l.Request] = true
			}
		}
	}
	if len(named) == 0 {
		return
	}
	defer s.lock(p.ID)()
	for _, id := range slices.Sorted(maps.Keys(named)) {
		s.applyMerged(ctx, p, m, n, id)
	}
}

// applyMerged applies request id, which a manifest pull request n changed
// names, or says in its conversation why it doesn't.
func (s *BookRequests) applyMerged(ctx context.Context, p Project, m *mergedCopies, n int, id string) {
	rq, err := s.Books.Request(ctx, string(p.ID), id)
	if err != nil {
		if !errors.Is(err, books.ErrNotFound) {
			s.log().Error("books requests: reading the request failed", "project", p.Name, "request", id, "error", err.Error())
		}
		return
	}
	if !rq.State.Open() {
		return // applied, perhaps by an earlier build, or removed
	}
	from := m.repo.Connection
	merged := fmt.Sprintf("pull request #%d merged in %s (%s)", n, m.repo.Repo, shortCommit(m.commit))
	why := func(reason string) {
		s.post(p, id, from, fmt.Sprintf("Jam didn't apply request %s when %s: %s.", id, merged, reason))
	}
	switch {
	case rq.State != books.Building:
		why(fmt.Sprintf("it's %s, not building", rq.State))
		return
	case rq.Check == nil || !rq.Check.Ready:
		why("Check doesn't give it ready")
		return
	}
	want, err := (&BooksExport{books: s.Books, log: s.log()}).request(ctx, string(p.ID), p.Name, id, m.copies)
	if err != nil {
		if x, ok := errors.AsType[*exportRefusal](err); ok {
			why(x.msg)
		} else {
			s.log().Error("books requests: working out a merged request's files failed", "project", p.Name, "request", id, "error", err.Error())
		}
		return
	}
	differ, err := m.differ(ctx, id, want)
	if err != nil {
		s.log().Error("books requests: reading a merged copy's manifest failed", "project", p.Name, "request", id, "commit", m.commit, "error", err.Error())
		return
	}
	if len(differ) > 0 {
		why("the copy isn't the request applied to the books now (" + strings.Join(differ, "; ") + "): export it again, or fix the request")
		return
	}
	tree, _, err := s.tree(ctx, string(p.ID))
	if err == nil {
		err = s.applyTree(ctx, p, tree, id, m.commit)
	}
	if err != nil {
		why(err.Error())
		return
	}
	s.recheck(ctx, p)
	s.post(p, id, from, fmt.Sprintf("Jam applied request %s, as %s: its text is the books' now.", id, merged))
}

// mergedCopies is the copies in a merged pull request's repo, and their
// manifests at its merge commit, each read once.
type mergedCopies struct {
	s      *BookRequests
	repo   ProjectRepo
	commit string
	copies map[string]BookCopy       // by book folder
	read   map[string]books.Manifest // by book folder
}

func (m *mergedCopies) manifestPath(folder string) string {
	return path.Join(m.copies[folder].Path, books.ManifestFile)
}

// manifest is the manifest of folder's copy at the merge commit; a copy
// with none has no lines.
func (m *mergedCopies) manifest(ctx context.Context, folder string) (books.Manifest, error) {
	if man, ok := m.read[folder]; ok {
		return man, nil
	}
	b, err := m.s.Repos.FileAt(ctx, m.repo, m.commit, m.manifestPath(folder))
	if errors.Is(err, ErrNoRepoFile) {
		b, err = nil, nil
	}
	if err != nil {
		return books.Manifest{}, err
	}
	man, err := books.ParseManifest(b)
	if err != nil {
		return books.Manifest{}, fmt.Errorf("%s: %w", m.manifestPath(folder), err)
	}
	m.read[folder] = man
	return man, nil
}

// differ is how the copies' manifests differ from want, request id's
// export now: a file it writes with no line or another hash, a page it
// removes that still has a line, or a line naming id for a file it doesn't
// write. None: the copies are the request applied to the books now.
func (m *mergedCopies) differ(ctx context.Context, id string, want []BookExportCopy) ([]string, error) {
	var out []string
	wanted := map[string]bool{} // copy folder and path
	for _, c := range want {
		man, err := m.manifest(ctx, c.Book)
		if err != nil {
			return nil, err
		}
		lines := man.ByPath()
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
	return out, nil
}

// shortCommit is commit's first 12 characters.
func shortCommit(commit string) string {
	return commit[:min(len(commit), 12)]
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
