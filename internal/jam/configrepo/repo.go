// Package configrepo writes to a Jam's followed config repo
// (metafore/books/architecture/usage/jam/config-git-sources.md) with go-git alone: its branches,
// a branch's files, new branches, commits to them, merges into the followed
// branch (refused on a per-file conflict), and GitHub pull requests or
// GitLab merge requests. It
// keeps one bare clone at Path, fetched in full before every operation.
package configrepo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/storage/filesystem/dotgit"

	"github.com/aethons-tools/cove/internal/jam/gitsource"
)

var (
	// ErrStale is a branch that moved since the caller read it: someone
	// else committed, or pushed by hand. Nothing was written.
	ErrStale = errors.New("the branch moved since it was read; reload it")
	// ErrNoBranch is a branch the repo doesn't have.
	ErrNoBranch = errors.New("no such branch")
	// ErrBranchExists is a branch name already taken.
	ErrBranchExists = errors.New("the branch already exists")
	// ErrRemote matches every failure talking to the remote (fetch, push,
	// GitHub): the message says what, redacted.
	ErrRemote = errors.New("config repo: the remote failed")
	// ErrFollowedBranch is a write to the followed branch itself: it changes
	// only by Merge (or in git).
	ErrFollowedBranch = errors.New("the followed branch is read-only; edit on a branch")
	// ErrCheckedOut is a write to a branch that a local config repo has
	// checked out: moving it would leave that worktree behind. The message
	// names the path and branch.
	ErrCheckedOut = errors.New("the branch is checked out in the config repo")
)

// Repo is the followed config repo: its URL, the followed branch, the
// credentials (gitsource.Creds.For(URL)) and the bare clone's directory.
// Its methods are safe for concurrent use; they run one at a time.
type Repo struct {
	URL    string
	Branch string
	Creds  gitsource.Creds
	Path   string
	// Auth, when non-nil, supplies the transport auth instead of Creds
	// (ssh remotes: SSHAuth).
	Auth func() (transport.AuthMethod, error)

	mu sync.Mutex
}

// BranchInfo is one branch and its head commit.
type BranchInfo struct {
	Name string `json:"name"`
	Head string `json:"head"`
}

// File is one file's content and mode (filemode.Regular or Executable).
type File struct {
	Data []byte
	Mode filemode.FileMode
}

const remoteName = "origin"

func remoteRef(branch string) plumbing.ReferenceName {
	return plumbing.NewRemoteReferenceName(remoteName, branch)
}

// open opens (or creates) the bare clone and fetches every branch, pruning
// those gone. The caller holds mu.
func (r *Repo) open(ctx context.Context) (*git.Repository, transport.AuthMethod, error) {
	remoteURL := r.URL
	if IsLocal(r.URL) {
		installLocal()
		remoteURL = (&url.URL{Scheme: "file", Path: LocalPath(r.URL)}).String()
	}
	repo, err := git.PlainOpen(r.Path)
	if errors.Is(err, git.ErrRepositoryNotExists) {
		repo, err = git.PlainInit(r.Path, true)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("config repo: opening the clone: %w", err)
	}
	repo, auth, err := r.fetch(ctx, repo, remoteURL)
	if errors.Is(err, dotgit.ErrEmptyRefFile) {
		// go-git rewrites a ref in place, so a crash (or a full disk) mid-write
		// leaves it empty, and every later fetch fails on it. The clone is only
		// a cache of the remote (writes push at once): rebuild it and fetch again.
		if err := os.RemoveAll(r.Path); err != nil {
			return nil, nil, fmt.Errorf("config repo: removing the damaged clone: %w", err)
		}
		if repo, err = git.PlainInit(r.Path, true); err != nil {
			return nil, nil, fmt.Errorf("config repo: recreating the clone: %w", err)
		}
		repo, auth, err = r.fetch(ctx, repo, remoteURL)
	}
	if err != nil {
		return nil, nil, err
	}
	return repo, auth, nil
}

// fetch points the clone's origin at remoteURL and fetches every branch,
// pruning those gone. A damaged clone's ErrEmptyRefFile is returned as is, for
// open to rebuild it; any other fetch failure is explained.
func (r *Repo) fetch(ctx context.Context, repo *git.Repository, remoteURL string) (*git.Repository, transport.AuthMethod, error) {
	cfg, err := repo.Config()
	if err != nil {
		return nil, nil, fmt.Errorf("config repo: reading the clone's config: %w", err)
	}
	if rc, ok := cfg.Remotes[remoteName]; !ok || len(rc.URLs) != 1 || rc.URLs[0] != remoteURL {
		cfg.Remotes[remoteName] = &config.RemoteConfig{Name: remoteName, URLs: []string{remoteURL},
			Fetch: []config.RefSpec{"+refs/heads/*:refs/remotes/origin/*"}}
		if err := repo.SetConfig(cfg); err != nil {
			return nil, nil, fmt.Errorf("config repo: writing the clone's config: %w", err)
		}
	}
	var auth transport.AuthMethod
	if r.Auth != nil {
		auth, err = r.Auth()
	} else {
		auth, err = r.Creds.AuthFor(r.URL)
	}
	if err != nil {
		// The credential (a token or ssh key) could not be had: a remote
		// failure an operator fixes in the serve config, not a clone fault.
		return nil, nil, &remoteError{fmt.Sprintf("config repo: fetch %s: auth unavailable: %s", gitsource.Redact(r.URL), gitsource.Redact(err.Error()))}
	}
	err = repo.FetchContext(ctx, &git.FetchOptions{RemoteName: remoteName, Auth: auth, Force: true, Prune: true,
		RefSpecs: []config.RefSpec{"+refs/heads/*:refs/remotes/origin/*"}})
	switch {
	case err == nil, errors.Is(err, git.NoErrAlreadyUpToDate):
		return repo, auth, nil
	case errors.Is(err, dotgit.ErrEmptyRefFile):
		return nil, nil, err
	}
	return nil, nil, r.explain("fetch", err)
}

// remoteError is a redacted remote failure; it matches ErrRemote.
type remoteError struct{ msg string }

func (e *remoteError) Error() string        { return e.msg }
func (e *remoteError) Is(target error) bool { return target == ErrRemote }

// explain is a git failure as an operator can act on it, redacted.
func (r *Repo) explain(op string, err error) error {
	repo := gitsource.Redact(r.URL)
	switch {
	case errors.Is(err, transport.ErrAuthenticationRequired), errors.Is(err, transport.ErrAuthorizationFailed):
		return &remoteError{fmt.Sprintf("config repo: %s %s: auth failed (check the config repo's cred)", op, repo)}
	case errors.Is(err, transport.ErrRepositoryNotFound):
		return &remoteError{fmt.Sprintf("config repo: %s %s: repository not found (or the credential can't see it)", op, repo)}
	}
	return &remoteError{fmt.Sprintf("config repo: %s %s: %s", op, repo, gitsource.Redact(err.Error()))}
}

// Branches lists the repo's branches, by name.
func (r *Repo) Branches(ctx context.Context) ([]BranchInfo, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	repo, _, err := r.open(ctx)
	if err != nil {
		return nil, err
	}
	return branches(repo)
}

func branches(repo *git.Repository) ([]BranchInfo, error) {
	refs, err := repo.References()
	if err != nil {
		return nil, err
	}
	defer refs.Close()
	prefix := "refs/remotes/" + remoteName + "/"
	var out []BranchInfo
	err = refs.ForEach(func(ref *plumbing.Reference) error {
		name := ref.Name().String()
		if ref.Type() != plumbing.HashReference || !strings.HasPrefix(name, prefix) || name == prefix+"HEAD" {
			return nil
		}
		out = append(out, BranchInfo{Name: strings.TrimPrefix(name, prefix), Head: ref.Hash().String()})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, err
}

// head is branch's fetched commit; ErrNoBranch when there is none.
func head(repo *git.Repository, branch string) (*object.Commit, error) {
	ref, err := repo.Reference(remoteRef(branch), true)
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		return nil, ErrNoBranch
	}
	if err != nil {
		return nil, err
	}
	return repo.CommitObject(ref.Hash())
}

// Files is branch's head and every file in it, by slash path.
func (r *Repo) Files(ctx context.Context, branch string) (string, map[string]File, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	repo, _, err := r.open(ctx)
	if err != nil {
		return "", nil, err
	}
	c, err := head(repo, branch)
	if err != nil {
		return "", nil, err
	}
	files, err := filesOf(c)
	return c.Hash.String(), files, err
}

// filesOf reads every file in c's tree.
func filesOf(c *object.Commit) (map[string]File, error) {
	tree, err := c.Tree()
	if err != nil {
		return nil, err
	}
	out := map[string]File{}
	err = tree.Files().ForEach(func(f *object.File) error {
		rd, err := f.Reader()
		if err != nil {
			return err
		}
		defer rd.Close()
		data, err := io.ReadAll(rd)
		if err != nil {
			return err
		}
		out[f.Name] = File{Data: data, Mode: f.Mode}
		return nil
	})
	return out, err
}
