package jam

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/semaphore"

	"github.com/aethons-tools/cove/internal/jam/modelspec"
)

// GitPluginResolver is the PluginResolver serve runs: it resolves model-spec
// plugins with the git CLI on the Jam host, with the host's network
// (model-spec-harness.md#plugin-releases). For each marketplace it fetches the
// tip of the default branch into its own cache (a shallow fetch without the
// files' contents) and reads .claude-plugin/marketplace.json; each plugin then
// resolves from its source there. It never passes a credential: the
// repositories are public, and a URL with userinfo is refused.
type GitPluginResolver struct {
	// Specs lists the stored model-specs (ResolveAll covers every plugin
	// they name).
	Specs func() []ModelSpec
	// CacheDir holds one bare repository per marketplace; it is created when
	// missing.
	CacheDir string
	// MarketplaceURL maps a marketplace name to its repository URL; nil uses
	// modelspec.ClaudeMarketplaceSource on GitHub (GitHubURL).
	MarketplaceURL func(name string) (string, bool)
	// GitHubURL maps a GitHub owner/repo to its clone URL; nil uses
	// https://github.com/<owner/repo>.git.
	GitHubURL func(repo string) string
	// AllowProtocols is GIT_ALLOW_PROTOCOL for every git run: a plugin source
	// is a marketplace's data, so it may not pick a transport that runs a
	// command (ext::). "" = https.
	AllowProtocols string
	// Timeout bounds each git run, its transport children included; 0 =
	// DefaultPluginGitTimeout.
	Timeout time.Duration

	once  sync.Once
	sem   *semaphore.Weighted          // serializes resolutions (they share the cache); waits honour ctx
	known map[string]pluginMarketplace // per marketplace: the last tip read
}

var _ PluginResolver = (*GitPluginResolver)(nil)

// DefaultPluginGitTimeout bounds one git run of a plugin resolution.
const DefaultPluginGitTimeout = 60 * time.Second

// gitWaitDelay is how long a git run that timed out has to release its pipes.
const gitWaitDelay = 2 * time.Second

// marketplaceFile is where a marketplace lists its plugins.
const marketplaceFile = ".claude-plugin/marketplace.json"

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

// Resolve resolves plugins: one shallow fetch per marketplace, and one git
// ls-remote per repository and ref a source names without a sha. Waiting on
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
	return commits, errs
}

// remoteResult memoizes one ls-remote answer.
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
	if err := checkRepoURL(repo); err != nil {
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
		r.commit, r.err = g.lsRemote(ctx, repo, src.Ref)
		remote[key] = r
	}
	if r.err != nil {
		return "", fmt.Errorf("plugin %s@%s: %w", name, mkt, r.err)
	}
	return r.commit, nil
}

// marketplace fetches the tip of mkt's default branch into the cache and
// reads its plugins, again only when the tip moved.
func (g *GitPluginResolver) marketplace(ctx context.Context, mkt string) (pluginMarketplace, error) {
	u, ok := g.marketplaceURL(mkt)
	if !ok {
		return pluginMarketplace{}, fmt.Errorf("marketplace %s is not a known marketplace", mkt)
	}
	if err := checkRepoURL(u); err != nil {
		return pluginMarketplace{}, fmt.Errorf("marketplace %s: %w", mkt, err)
	}
	dir := filepath.Join(g.CacheDir, mkt+".git")
	if err := g.ensureCache(ctx, dir, u); err != nil {
		return pluginMarketplace{}, fmt.Errorf("marketplace %s: cache: %w", mkt, err)
	}
	if _, err := g.git(ctx, dir, "fetch", "--quiet", "--depth", "1", "--filter=blob:none", "origin", "HEAD"); err != nil {
		return pluginMarketplace{}, fmt.Errorf("marketplace %s: fetching %s: %w", mkt, u, err)
	}
	out, err := g.git(ctx, dir, "rev-parse", "--verify", "FETCH_HEAD^{commit}")
	if err != nil {
		return pluginMarketplace{}, fmt.Errorf("marketplace %s: %w", mkt, err)
	}
	tip := strings.TrimSpace(string(out))
	if m, ok := g.known[mkt]; ok && m.tip == tip {
		return m, nil
	}
	// Reading the file fetches its one blob (the cache is a partial clone).
	out, err = g.git(ctx, dir, "cat-file", "blob", tip+":"+marketplaceFile)
	if err != nil {
		return pluginMarketplace{}, fmt.Errorf("marketplace %s: reading %s at %s: %w", mkt, marketplaceFile, short(tip), err)
	}
	var doc struct {
		Plugins []marketplacePlugin `json:"plugins"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		return pluginMarketplace{}, fmt.Errorf("marketplace %s: %s at %s: %w", mkt, marketplaceFile, short(tip), err)
	}
	m := pluginMarketplace{tip: tip, plugins: doc.Plugins}
	if g.known == nil {
		g.known = map[string]pluginMarketplace{}
	}
	g.known[mkt] = m
	return m, nil
}

// ensureCache makes dir a bare repository whose origin is u.
func (g *GitPluginResolver) ensureCache(ctx context.Context, dir, u string) error {
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		if _, err := g.git(ctx, dir, "init", "--quiet", "--bare"); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if _, err := g.git(ctx, dir, "remote", "set-url", "origin", u); err != nil {
		if _, err := g.git(ctx, dir, "remote", "add", "origin", u); err != nil {
			return err
		}
	}
	return nil
}

// lsRemote resolves ref (a branch or tag; "" = the default branch) in repo.
func (g *GitPluginResolver) lsRemote(ctx context.Context, repo, ref string) (string, error) {
	patterns := []string{"HEAD"}
	if ref != "" {
		patterns = []string{ref, ref + "^{}"} // a pattern matches whole trailing components
	}
	out, err := g.git(ctx, "", append([]string{"ls-remote", "--", repo}, patterns...)...)
	if err != nil {
		return "", fmt.Errorf("git ls-remote %s: %w", repo, err)
	}
	refs := map[string]string{}
	for line := range strings.Lines(string(out)) {
		sha, name, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if ok {
			refs[name] = sha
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

// git runs git in dir (none when ""), without a terminal prompt, with only
// AllowProtocols and without the host's git config, and returns its stdout.
// The error carries git's stderr. At the timeout it kills git's process group
// (a transport child, git-remote-https, would keep the pipes open), and stops
// waiting for the pipes gitWaitDelay later.
func (g *GitPluginResolver) git(ctx context.Context, dir string, args ...string) ([]byte, error) {
	timeout := g.Timeout
	if timeout == 0 {
		timeout = DefaultPluginGitTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if dir != "" {
		args = append([]string{"-C", dir}, args...)
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	protocols := g.AllowProtocols
	if protocols == "" {
		protocols = "https"
	}
	// The repositories come from marketplace data: the host's git config and
	// git environment (credential helpers, insteadOf rules, GIT_CONFIG_COUNT
	// and GIT_CONFIG_PARAMETERS) don't apply to them.
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "GIT_") })
	cmd.Env = append(env, "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL="+protocols,
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	cmd.WaitDelay = gitWaitDelay
	gitInOwnGroup(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("%w: %s", err, clipString(msg, 300))
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}

func (g *GitPluginResolver) marketplaceURL(name string) (string, bool) {
	if g.MarketplaceURL != nil {
		return g.MarketplaceURL(name)
	}
	src, ok := modelspec.ClaudeMarketplaceSource(name)
	if !ok {
		return "", false
	}
	return g.githubURL(src), true
}

func (g *GitPluginResolver) githubURL(repo string) string {
	if g.GitHubURL != nil {
		return g.GitHubURL(repo)
	}
	return "https://github.com/" + repo + ".git"
}

// checkRepoURL refuses a repository URL git could read as an option, one
// that doesn't parse as scheme://host/path (git's transport::address form
// hides the address from the parse), or one that carries a credential (it
// would reach git's argv and its messages). It quotes none of them: each may
// carry a credential.
func checkRepoURL(u string) error {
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
	return s[:n] + "…"
}
