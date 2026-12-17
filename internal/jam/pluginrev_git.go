package jam

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/storage/memory"
	"golang.org/x/sync/semaphore"

	"github.com/aethons-tools/cove/internal/jam/gitsource"
	"github.com/aethons-tools/cove/internal/jam/modelspec"
)

// GitPluginResolver is the PluginResolver serve runs: it resolves model-spec
// plugins in process with go-git and plain HTTP, on the Jam host, with the
// host's network (model-spec-harness.md#plugin-releases); Jam has no git
// binary. For each marketplace it lists the repository's refs for the tip of
// its default branch, and reads .claude-plugin/marketplace.json again only
// when that tip moved: from raw.githubusercontent.com for a GitHub
// marketplace, else from a depth-1 clone in memory. Each plugin then resolves
// from its source there. It never sends a credential: the repositories are
// public, and a URL with userinfo is refused.
type GitPluginResolver struct {
	// Specs lists the stored model-specs (ResolveAll covers every plugin
	// they name).
	Specs func() []ModelSpec
	// MarketplaceSource maps a marketplace name to its repository: GitHub's
	// owner/repo, or another host's URL. nil = modelspec.ClaudeMarketplaceSource.
	MarketplaceSource func(name string) (string, bool)
	// GitHubURL maps a GitHub owner/repo to its clone URL; nil uses
	// https://github.com/<owner/repo>.git.
	GitHubURL func(repo string) string
	// GitHubRawBase serves a GitHub repository's files at a commit, as
	// <base>/<owner/repo>/<commit>/<path>; "" = https://raw.githubusercontent.com.
	GitHubRawBase string
	// HTTPClient reads GitHubRawBase; nil = http.DefaultClient.
	HTTPClient *http.Client
	// AllowProtocols lists, colon-separated, the URL schemes a repository may
	// use: a plugin source is a marketplace's data. "" = https.
	AllowProtocols string
	// Timeout bounds each network operation (a ref listing, a clone, a GET);
	// 0 = DefaultPluginGitTimeout.
	Timeout time.Duration
	// MaxBytes bounds the response bytes of each ref listing or clone: a
	// plugin's host is a third party, and go-git reads into Jam's memory.
	// It counts bytes downloaded (a clone's pack as sent), not the unpacked
	// clone, so a compressible pack can unpack to more than MaxBytes in
	// memory. 0 = DefaultPluginMaxBytes.
	MaxBytes int64

	once  sync.Once
	sem   *semaphore.Weighted          // serializes resolutions (they share known); waits honour ctx
	known map[string]pluginMarketplace // per marketplace: the last tip read
}

var _ PluginResolver = (*GitPluginResolver)(nil)

// DefaultPluginGitTimeout bounds one network operation of a plugin resolution.
const DefaultPluginGitTimeout = 60 * time.Second

// DefaultPluginMaxBytes bounds the response bytes of one ref listing or clone.
const DefaultPluginMaxBytes = 16 << 20

// maxPluginErr bounds an error's text: a host's error page reaches it, and
// the error reaches the log.
const maxPluginErr = 500

// marketplaceFile is where a marketplace lists its plugins.
const marketplaceFile = ".claude-plugin/marketplace.json"

// maxMarketplaceFile caps the marketplace.json Jam reads.
const maxMarketplaceFile = 4 << 20

// pluginMarketplace is a marketplace's tip and the plugins it lists there.
type pluginMarketplace struct {
	tip     string
	plugins []marketplacePlugin
}

// marketplacePlugin is one entry of marketplace.json's plugins.
type marketplacePlugin struct {
	Name   string          `json:"name"`
	Source json.RawMessage `json:"source"`
}

// pluginSource is an object source: one that names a repository.
type pluginSource struct {
	Source string `json:"source"`
	Repo   string `json:"repo"` // github
	URL    string `json:"url"`  // url, git-subdir
	Ref    string `json:"ref"`
	SHA    string `json:"sha"`
}

var (
	fullSHA     = regexp.MustCompile(`^[0-9a-f]{40}$`)
	githubRepo  = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	gitRefChars = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)
	// gitTransport matches git's transport::address form, as git tells it
	// apart: unreserved characters, then "::".
	gitTransport = regexp.MustCompile(`^[A-Za-z0-9._~-]+::`)
)

// ResolveAll resolves every plugin a stored model-spec names.
func (g *GitPluginResolver) ResolveAll(ctx context.Context) (map[string]string, map[string]error) {
	var plugins []string
	if g.Specs != nil {
		for _, m := range g.Specs() {
			if m.Claude != nil {
				plugins = append(plugins, m.Claude.Plugins...)
			}
		}
	}
	slices.Sort(plugins)
	return g.Resolve(ctx, slices.Compact(plugins))
}

// Resolve resolves plugins: one ref listing per marketplace (and a read of
// its marketplace.json when its tip moved), and one ref listing per
// repository and ref a source names without a sha. Waiting on
// another resolution stops with ctx: every plugin then fails with ctx's error.
func (g *GitPluginResolver) Resolve(ctx context.Context, plugins []string) (map[string]string, map[string]error) {
	commits, errs := map[string]string{}, map[string]error{}
	g.once.Do(func() { g.sem = semaphore.NewWeighted(1) })
	if err := g.sem.Acquire(ctx, 1); err != nil {
		for _, p := range plugins {
			errs[p] = err
		}
		return commits, errs
	}
	defer g.sem.Release(1)
	byMarket := map[string][]string{}
	for _, p := range plugins {
		if err := modelspec.CheckClaudePlugin(p); err != nil {
			errs[p] = err
			continue
		}
		_, mkt, _ := strings.Cut(p, "@")
		byMarket[mkt] = append(byMarket[mkt], p)
	}
	remote := map[[2]string]remoteResult{} // per (url, ref), within this call
	for mkt, ps := range byMarket {
		m, err := g.marketplace(ctx, mkt)
		if err != nil {
			for _, p := range ps {
				errs[p] = err
			}
			continue
		}
		for _, p := range ps {
			name, _, _ := strings.Cut(p, "@")
			c, err := g.plugin(ctx, m, mkt, name, remote)
			if err != nil {
				errs[p] = err
			} else {
				commits[p] = c
			}
		}
	}
	for p, err := range errs {
		errs[p] = tidyError(err)
	}
	return commits, errs
}

// pluginError is an error with its text tidied for the log; it unwraps to
// the original.
type pluginError struct {
	msg string
	err error
}

func (e *pluginError) Error() string { return e.msg }
func (e *pluginError) Unwrap() error { return e.err }

// tidyError strips the userinfo, query and fragment from every URL in err's
// text and clips it to maxPluginErr bytes.
func tidyError(err error) error {
	return &pluginError{msg: clipString(gitsource.Redact(err.Error()), maxPluginErr), err: err}
}

// remoteResult memoizes one ref lookup.
type remoteResult struct {
	commit string
	err    error
}

// plugin resolves the plugin name of marketplace mkt from its source in m.
func (g *GitPluginResolver) plugin(ctx context.Context, m pluginMarketplace, mkt, name string, remote map[[2]string]remoteResult) (string, error) {
	i := slices.IndexFunc(m.plugins, func(e marketplacePlugin) bool { return e.Name == name })
	if i < 0 {
		return "", fmt.Errorf("marketplace %s no longer lists plugin %s (at %s)", mkt, name, short(m.tip))
	}
	raw := m.plugins[i].Source
	if raw == nil || string(raw) == "null" {
		return "", fmt.Errorf("marketplace %s: plugin %s has no source", mkt, name)
	}
	var path string
	if json.Unmarshal(raw, &path) == nil {
		// A path in the marketplace: it moves with the marketplace's tip.
		return m.tip, nil
	}
	var src pluginSource
	if err := json.Unmarshal(raw, &src); err != nil {
		return "", fmt.Errorf("marketplace %s: plugin %s: source: %w", mkt, name, err)
	}
	var repo string
	switch src.Source {
	case "github":
		if !githubRepo.MatchString(src.Repo) {
			return "", fmt.Errorf("marketplace %s: plugin %s: github source repo %q is not owner/repo", mkt, name, src.Repo)
		}
		repo = g.githubURL(src.Repo)
	case "url", "git-subdir":
		repo = src.URL
		if githubRepo.MatchString(repo) { // git-subdir accepts GitHub's owner/repo
			repo = g.githubURL(repo)
		}
	default:
		return "", fmt.Errorf("marketplace %s: plugin %s: source %q names no git repository Jam can resolve", mkt, name, src.Source)
	}
	if src.SHA != "" {
		if !fullSHA.MatchString(src.SHA) {
			return "", fmt.Errorf("marketplace %s: plugin %s: sha %q is not a full commit id", mkt, name, src.SHA)
		}
		return src.SHA, nil
	}
	if err := g.checkRepoURL(repo); err != nil {
		return "", fmt.Errorf("marketplace %s: plugin %s: %w", mkt, name, err)
	}
	if fullSHA.MatchString(src.Ref) {
		return src.Ref, nil
	}
	if src.Ref != "" && (!gitRefChars.MatchString(src.Ref) || strings.HasPrefix(src.Ref, "-")) {
		return "", fmt.Errorf("marketplace %s: plugin %s: ref %q is not a git ref", mkt, name, src.Ref)
	}
	key := [2]string{repo, src.Ref}
	r, ok := remote[key]
	if !ok {
		r.commit, r.err = g.resolveRef(ctx, repo, src.Ref)
		remote[key] = r
	}
	if r.err != nil {
		return "", fmt.Errorf("plugin %s@%s: %w", name, mkt, r.err)
	}
	return r.commit, nil
}

// marketplace resolves the tip of mkt's default branch and reads its
// plugins, again only when the tip moved.
func (g *GitPluginResolver) marketplace(ctx context.Context, mkt string) (pluginMarketplace, error) {
	src, ok := g.marketplaceSource(mkt)
	if !ok {
		return pluginMarketplace{}, fmt.Errorf("marketplace %s is not a known marketplace", mkt)
	}
	u := src
	if githubRepo.MatchString(src) {
		u = g.githubURL(src)
	}
	if err := g.checkRepoURL(u); err != nil {
		return pluginMarketplace{}, fmt.Errorf("marketplace %s: %w", mkt, err)
	}
	tip, err := g.resolveRef(ctx, u, "")
	if err != nil {
		return pluginMarketplace{}, fmt.Errorf("marketplace %s: %w", mkt, err)
	}
	if m, ok := g.known[mkt]; ok && m.tip == tip {
		return m, nil
	}
	var body []byte
	if githubRepo.MatchString(src) {
		body, err = g.githubFile(ctx, src, tip, marketplaceFile)
	} else {
		// The clone's tip may have moved past the listing's: read at the
		// clone's, which the file came from.
		var cloned string
		cloned, body, err = g.cloneFile(ctx, u, marketplaceFile)
		if cloned != "" {
			tip = cloned
		}
	}
	if err != nil {
		return pluginMarketplace{}, fmt.Errorf("marketplace %s: reading %s at %s: %w", mkt, marketplaceFile, short(tip), err)
	}
	var doc struct {
		Plugins []marketplacePlugin `json:"plugins"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return pluginMarketplace{}, fmt.Errorf("marketplace %s: %s at %s: %w", mkt, marketplaceFile, short(tip), err)
	}
	m := pluginMarketplace{tip: tip, plugins: doc.Plugins}
	if g.known == nil {
		g.known = map[string]pluginMarketplace{}
	}
	g.known[mkt] = m
	return m, nil
}

// resolveRef resolves ref (a branch or tag; "" = the default branch) in repo
// from its ref listing, as git ls-remote would.
func (g *GitPluginResolver) resolveRef(ctx context.Context, repo, ref string) (string, error) {
	ctx, cancel, over := g.limit(ctx)
	defer cancel()
	r := git.NewRemote(memory.NewStorage(), &config.RemoteConfig{Name: git.DefaultRemoteName, URLs: []string{repo}})
	list, err := r.ListContext(ctx, &git.ListOptions{PeelingOption: git.AppendPeeled})
	if err != nil {
		return "", fmt.Errorf("listing the refs of %s: %w", repo, g.overErr(over, err))
	}
	refs := map[string]string{}
	var head plumbing.ReferenceName // HEAD's branch, when the server names it
	for _, r := range list {
		switch {
		case r.Name() == plumbing.HEAD && r.Type() == plumbing.SymbolicReference:
			head = r.Target()
		case r.Type() == plumbing.HashReference:
			refs[r.Name().String()] = r.Hash().String()
		}
	}
	if head != "" {
		if c, ok := refs[head.String()]; ok {
			refs["HEAD"] = c
		}
	}
	want := []string{"HEAD"}
	if ref != "" {
		// A tag's peeled commit is the one Claude Code installs, so each ^{}
		// comes before its tag.
		want = []string{ref + "^{}", ref, "refs/heads/" + ref, "refs/tags/" + ref + "^{}", "refs/tags/" + ref}
	}
	for _, w := range want {
		if c, ok := refs[w]; ok {
			return c, nil
		}
	}
	if ref == "" {
		return "", fmt.Errorf("%s has no default branch", repo)
	}
	return "", fmt.Errorf("%s has no ref %s", repo, ref)
}

// githubFile reads the file at path in GitHub's repo at commit, with one GET.
func (g *GitPluginResolver) githubFile(ctx context.Context, repo, commit, path string) ([]byte, error) {
	ctx, cancel := g.withTimeout(ctx)
	defer cancel()
	base := g.GitHubRawBase
	if base == "" {
		base = "https://raw.githubusercontent.com"
	}
	u := strings.TrimSuffix(base, "/") + "/" + repo + "/" + commit + "/" + path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	c := g.HTTPClient
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", u, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMarketplaceFile+1))
	if err != nil {
		return nil, fmt.Errorf("GET %s: %w", u, err)
	}
	if len(body) > maxMarketplaceFile {
		return nil, fmt.Errorf("GET %s: over %d bytes", u, maxMarketplaceFile)
	}
	return body, nil
}

// cloneFile clones the tip of repo's default branch at depth 1 into memory
// and returns that tip and the file at path there.
func (g *GitPluginResolver) cloneFile(ctx context.Context, repo, path string) (string, []byte, error) {
	ctx, cancel, over := g.limit(ctx)
	defer cancel()
	r, err := git.CloneContext(ctx, memory.NewStorage(), nil, &git.CloneOptions{
		URL: repo, Depth: 1, SingleBranch: true, Tags: git.NoTags,
	})
	if err != nil {
		return "", nil, fmt.Errorf("cloning %s: %w", repo, g.overErr(over, err))
	}
	head, err := r.Head()
	if err != nil {
		return "", nil, err
	}
	tip := head.Hash().String()
	c, err := r.CommitObject(head.Hash())
	if err != nil {
		return tip, nil, err
	}
	f, err := c.File(path)
	if err != nil {
		return tip, nil, err
	}
	if f.Size > maxMarketplaceFile {
		return tip, nil, fmt.Errorf("over %d bytes", maxMarketplaceFile)
	}
	body, err := f.Contents()
	return tip, []byte(body), err
}

func (g *GitPluginResolver) withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	timeout := g.Timeout
	if timeout == 0 {
		timeout = DefaultPluginGitTimeout
	}
	return context.WithTimeout(ctx, timeout)
}

// limit is withTimeout plus MaxBytes on go-git's HTTP responses (through
// gitsource's transport); over reports whether a response ran past it.
func (g *GitPluginResolver) limit(ctx context.Context) (context.Context, context.CancelFunc, func() bool) {
	ctx, over := gitsource.LimitBytes(ctx, g.maxBytes())
	ctx, cancel := g.withTimeout(ctx)
	return ctx, cancel, over
}

func (g *GitPluginResolver) maxBytes() int64 {
	if g.MaxBytes > 0 {
		return g.MaxBytes
	}
	return DefaultPluginMaxBytes
}

// overErr names the byte limit when a response ran past it; else err.
func (g *GitPluginResolver) overErr(over func() bool, err error) error {
	if over() {
		return fmt.Errorf("the response ran past the %d-byte limit", g.maxBytes())
	}
	return err
}

func (g *GitPluginResolver) marketplaceSource(name string) (string, bool) {
	if g.MarketplaceSource != nil {
		return g.MarketplaceSource(name)
	}
	return modelspec.ClaudeMarketplaceSource(name)
}

func (g *GitPluginResolver) githubURL(repo string) string {
	if g.GitHubURL != nil {
		return g.GitHubURL(repo)
	}
	return "https://github.com/" + repo + ".git"
}

// checkRepoURL refuses a repository URL that doesn't parse as
// scheme://host/path (git's transport::address form hides the address from
// the parse), whose scheme AllowProtocols doesn't list, or that carries a
// credential (it would reach go-git and its messages). It quotes none of
// them: each may carry a credential.
func (g *GitPluginResolver) checkRepoURL(u string) error {
	if u == "" || strings.HasPrefix(u, "-") {
		return errors.New("repository URL is not a URL; Jam refuses it")
	}
	p, err := url.Parse(u)
	if err != nil || gitTransport.MatchString(u) || p.Opaque != "" || p.Host == "" && p.Scheme != "file" {
		return errors.New("repository URL doesn't parse as scheme://host/path; Jam refuses it")
	}
	if p.User != nil {
		return errors.New("repository URL carries a credential; Jam refuses it")
	}
	protocols := g.AllowProtocols
	if protocols == "" {
		protocols = "https"
	}
	if !slices.Contains(strings.Split(protocols, ":"), p.Scheme) {
		return fmt.Errorf("repository URL scheme %s is not allowed (want %s); Jam refuses it", p.Scheme, protocols)
	}
	return nil
}

// short abbreviates a commit id for messages.
func short(c string) string {
	if len(c) > 12 {
		return c[:12]
	}
	return c
}

// clipString shortens s to at most n bytes for a message.
func clipString(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}
