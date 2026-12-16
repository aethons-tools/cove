package jam

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sync/semaphore"
)

// gitRepo is a local bare repository a test pushes commits to, standing in
// for a marketplace or plugin repository (no network).
type gitRepo struct {
	t          *testing.T
	work, bare string
}

func newGitRepo(t *testing.T, name string) *gitRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	r := &gitRepo{t: t, work: filepath.Join(dir, name), bare: filepath.Join(dir, name+".git")}
	r.git("", "init", "-q", "--bare", "-b", "main", r.bare)
	r.git(r.bare, "config", "uploadpack.allowFilter", "true")
	r.git("", "init", "-q", "-b", "main", r.work)
	return r
}

// url is the repository's file:// URL.
func (r *gitRepo) url() string { return "file://" + r.bare }

func (r *gitRepo) git(dir string, args ...string) string {
	r.t.Helper()
	if dir != "" {
		args = append([]string{"-C", dir}, args...)
	}
	cmd := exec.Command("git", args...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit writes files on branch, pushes it, and returns the new commit.
func (r *gitRepo) commit(branch string, files map[string]string) string {
	r.t.Helper()
	if r.git(r.work, "branch", "--show-current") != branch {
		if r.git(r.work, "branch", "--list", branch) == "" {
			r.git(r.work, "checkout", "-q", "-b", branch)
		} else {
			r.git(r.work, "checkout", "-q", branch)
		}
	}
	for p, body := range files {
		full := filepath.Join(r.work, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
	r.git(r.work, "add", "-A")
	r.git(r.work, "commit", "-q", "--allow-empty", "-m", "update")
	r.git(r.work, "push", "-q", r.bare, branch)
	return r.git(r.work, "rev-parse", "HEAD")
}

// marketplaceJSON renders a marketplace.json listing plugins (name → source).
func marketplaceJSON(t *testing.T, plugins map[string]any) map[string]string {
	t.Helper()
	var list []map[string]any
	for name, src := range plugins {
		list = append(list, map[string]any{"name": name, "source": src})
	}
	b, err := json.Marshal(map[string]any{"name": "m", "plugins": list})
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{marketplaceFile: string(b)}
}

// testResolver resolves marketplace "aethons-tools" from mkt and GitHub
// owner/repo names from repos, over file:// only.
func testResolver(t *testing.T, mkt *gitRepo, repos map[string]*gitRepo) *GitPluginResolver {
	return &GitPluginResolver{
		CacheDir: filepath.Join(t.TempDir(), "cache"),
		MarketplaceURL: func(name string) (string, bool) {
			if name != "aethons-tools" {
				return "", false
			}
			return mkt.url(), true
		},
		GitHubURL: func(repo string) string {
			if r, ok := repos[repo]; ok {
				return r.url()
			}
			return "file:///nonexistent/" + repo
		},
		AllowProtocols: "file",
	}
}

func resolveOne(t *testing.T, g *GitPluginResolver, plugin string) (string, error) {
	t.Helper()
	commits, errs := g.Resolve(context.Background(), []string{plugin})
	if len(commits)+len(errs) != 1 {
		t.Fatalf("Resolve(%s) = %v, %v: want exactly one answer", plugin, commits, errs)
	}
	return commits[plugin], errs[plugin]
}

func TestGitPluginResolverPathSourceFollowsMarketplaceTip(t *testing.T) {
	mkt := newGitRepo(t, "mkt")
	tip := mkt.commit("main", marketplaceJSON(t, map[string]any{"local": "./plugins/local"}))
	g := testResolver(t, mkt, nil)
	if c, err := resolveOne(t, g, "local@aethons-tools"); err != nil || c != tip {
		t.Fatalf("path source = %q, %v; want the marketplace tip %s", c, err, tip)
	}
	// Any commit to the marketplace moves it.
	tip2 := mkt.commit("main", map[string]string{"README.md": "x"})
	if c, err := resolveOne(t, g, "local@aethons-tools"); err != nil || c != tip2 {
		t.Fatalf("after a marketplace commit = %q, %v; want %s", c, err, tip2)
	}
}

func TestGitPluginResolverRepositorySources(t *testing.T) {
	plug := newGitRepo(t, "protophor")
	mainTip := plug.commit("main", map[string]string{"a": "1"})
	branchTip := plug.commit("plugin", map[string]string{"plugin/p": "1"})
	plug.git(plug.work, "tag", "-a", "-m", "v1", "v1.0.0")
	plug.git(plug.work, "push", "-q", plug.bare, "v1.0.0")

	mkt := newGitRepo(t, "mkt")
	mkt.commit("main", marketplaceJSON(t, map[string]any{
		"gh":        map[string]any{"source": "github", "repo": "aethons-tools/protophor"},
		"byurl":     map[string]any{"source": "url", "url": plug.url(), "ref": "plugin"},
		"tagged":    map[string]any{"source": "url", "url": plug.url(), "ref": "v1.0.0"},
		"fulltag":   map[string]any{"source": "url", "url": plug.url(), "ref": "refs/tags/v1.0.0"},
		"protophor": map[string]any{"source": "git-subdir", "url": plug.url(), "path": "plugin", "ref": "plugin"},
		"shorthand": map[string]any{"source": "git-subdir", "url": "aethons-tools/protophor", "path": "plugin"},
	}))
	g := testResolver(t, mkt, map[string]*gitRepo{"aethons-tools/protophor": plug})
	for plugin, want := range map[string]string{
		"gh@aethons-tools":        mainTip,   // no ref: the default branch's tip
		"byurl@aethons-tools":     branchTip, // ref names a branch
		"tagged@aethons-tools":    branchTip, // an annotated tag peels to its commit
		"fulltag@aethons-tools":   branchTip, // so does its full ref name
		"protophor@aethons-tools": branchTip, // the worked example: plugin/ at the plugin branch
		"shorthand@aethons-tools": mainTip,
	} {
		if c, err := resolveOne(t, g, plugin); err != nil || c != want {
			t.Errorf("%s = %q, %v; want %s", plugin, c, err, want)
		}
	}
}

func TestGitPluginResolverPinnedSHA(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	mkt := newGitRepo(t, "mkt")
	mkt.commit("main", marketplaceJSON(t, map[string]any{
		// The repository doesn't exist: a pinned sha needs no ls-remote.
		"pinned": map[string]any{"source": "git-subdir", "url": "file:///nonexistent/repo.git", "path": "p", "ref": "plugin", "sha": sha},
		"short":  map[string]any{"source": "github", "repo": "o/r", "sha": "0123abc"},
	}))
	g := testResolver(t, mkt, nil)
	if c, err := resolveOne(t, g, "pinned@aethons-tools"); err != nil || c != sha {
		t.Fatalf("pinned = %q, %v; want %s", c, err, sha)
	}
	if _, err := resolveOne(t, g, "short@aethons-tools"); err == nil {
		t.Fatal("an abbreviated sha resolved; want an error")
	}
}

func TestGitPluginResolverFailures(t *testing.T) {
	mkt := newGitRepo(t, "mkt")
	mkt.commit("main", marketplaceJSON(t, map[string]any{
		"gone":    map[string]any{"source": "github", "repo": "o/missing"},
		"noref":   map[string]any{"source": "url", "url": mkt.url(), "ref": "no-such-branch"},
		"cred":    map[string]any{"source": "url", "url": "https://x:secret-token@example.com/r.git"},
		"badcred": map[string]any{"source": "url", "url": "https://x:secret-token@example.com/r%zz.git"},
		"ext":     map[string]any{"source": "url", "url": "ext::sh -c touch% /tmp/pwned"},
		"helper":  map[string]any{"source": "url", "url": "https::https://x:secret-token@example.com/r.git"},
		"option":  map[string]any{"source": "url", "url": "--upload-pack=touch /tmp/pwned"},
		"opaque":  map[string]any{"source": "url", "url": "ssh:x@example.com/r.git"},
		"nohost":  map[string]any{"source": "url", "url": "https:///r.git"},
		"npm":     map[string]any{"source": "npm", "package": "x"},
		"listed":  "./p",
		"badspec": 7,
	}))
	g := testResolver(t, mkt, nil)
	cases := map[string]string{
		"gone@aethons-tools":        "o/missing",
		"noref@aethons-tools":       "no ref no-such-branch",
		"cred@aethons-tools":        "credential",
		"badcred@aethons-tools":     "doesn't parse",
		"ext@aethons-tools":         "doesn't parse",
		"helper@aethons-tools":      "doesn't parse",
		"option@aethons-tools":      "not a URL",
		"opaque@aethons-tools":      "doesn't parse",
		"nohost@aethons-tools":      "doesn't parse",
		"npm@aethons-tools":         "names no git repository",
		"unlisted@aethons-tools":    "no longer lists plugin unlisted",
		"badspec@aethons-tools":     "source",
		"x@claude-plugins-official": "not a known marketplace",
		"not-an-id":                 "not a plugin id",
	}
	var plugins []string
	for p := range cases {
		plugins = append(plugins, p)
	}
	commits, errs := g.Resolve(context.Background(), append(plugins, "listed@aethons-tools"))
	if len(commits) != 1 || commits["listed@aethons-tools"] == "" {
		t.Fatalf("commits = %v; want only listed@aethons-tools", commits)
	}
	for p, want := range cases {
		err := errs[p]
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v; want it to mention %q", p, err, want)
		}
		if err != nil && strings.Contains(err.Error(), "secret-token") {
			t.Errorf("%s: the error carries the token: %v", p, err)
		}
	}
	if _, err := os.Stat("/tmp/pwned"); err == nil {
		t.Fatal("a plugin source ran a command")
	}
}

func TestCheckRepoURLAcceptsIPv6Hosts(t *testing.T) {
	for _, u := range []string{"https://[::1]/r.git", "https://[2001:db8::1]:8443/o/r.git"} {
		if err := checkRepoURL(u); err != nil {
			t.Errorf("checkRepoURL(%s) = %v; want nil", u, err)
		}
	}
}

func TestGitPluginResolverMarketplaceDown(t *testing.T) {
	mkt := newGitRepo(t, "mkt")
	g := testResolver(t, mkt, nil) // the marketplace has no commits: the fetch fails
	_, errs := g.Resolve(context.Background(), []string{"a@aethons-tools", "b@aethons-tools"})
	if len(errs) != 2 || !strings.Contains(errs["a@aethons-tools"].Error(), "marketplace aethons-tools") {
		t.Fatalf("errs = %v; want both plugins failed with the marketplace", errs)
	}
}

func TestGitPluginResolverResolveAllCoversStoredSpecs(t *testing.T) {
	mkt := newGitRepo(t, "mkt")
	tip := mkt.commit("main", marketplaceJSON(t, map[string]any{"a": "./a", "b": "./b", "c": "./c"}))
	g := testResolver(t, mkt, nil)
	g.Specs = func() []ModelSpec {
		return []ModelSpec{
			{Name: "one", Claude: &ClaudeSpec{Plugins: []string{"a@aethons-tools", "b@aethons-tools"}}},
			{Name: "two", Claude: &ClaudeSpec{Plugins: []string{"b@aethons-tools"}}},
			{Name: "none"},
		}
	}
	commits, errs := g.ResolveAll(context.Background())
	if len(errs) != 0 || len(commits) != 2 || commits["a@aethons-tools"] != tip || commits["b@aethons-tools"] != tip {
		t.Fatalf("ResolveAll = %v, %v; want a and b at %s", commits, errs, tip)
	}
}

func TestGitPluginResolverAllowsOnlyItsProtocols(t *testing.T) {
	plug := newGitRepo(t, "plug")
	plug.commit("main", map[string]string{"a": "1"})
	g := &GitPluginResolver{} // https only
	if _, err := g.lsRemote(context.Background(), plug.url(), ""); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("ls-remote over file:// = %v; want the transport refused", err)
	}
}

func TestGitPluginResolverTimeoutStopsAStalledHost(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	for _, v := range []string{"http_proxy", "HTTP_PROXY", "https_proxy", "HTTPS_PROXY", "all_proxy", "ALL_PROXY"} {
		t.Setenv(v, "")
	}
	t.Setenv("no_proxy", "*")
	// The host accepts and never answers: git-remote-http, git's child,
	// waits on it with git's pipes open.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()
	g := &GitPluginResolver{AllowProtocols: "http", Timeout: 500 * time.Millisecond}
	done := make(chan error, 1)
	go func() {
		_, err := g.lsRemote(context.Background(), "http://"+ln.Addr().String()+"/r.git", "")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("ls-remote of a stalled host succeeded")
		}
	case <-time.After(gitWaitDelay):
		// WaitDelay alone would end the wait only here: the group kill must
		// end git-remote-http with git.
		t.Fatal("ls-remote of a stalled host outlived its timeout")
	}
}

func TestGitPluginResolverIgnoresHostGitConfig(t *testing.T) {
	plug := newGitRepo(t, "plug")
	tip := plug.commit("main", map[string]string{"a": "1"})
	// A host rule that would send the repository's URL elsewhere.
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(cfg, []byte("[url \"file:///nonexistent/\"]\n\tinsteadOf = "+plug.url()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	// The same rule through git's environment.
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url.file:///nonexistent/.insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", plug.url())
	t.Setenv("GIT_CONFIG_PARAMETERS", "'url.file:///nonexistent/.insteadof'='"+plug.url()+"'")
	g := &GitPluginResolver{AllowProtocols: "file"}
	if c, err := g.lsRemote(context.Background(), plug.url(), ""); err != nil || c != tip {
		t.Fatalf("ls-remote under a host insteadOf = %q, %v; want %s", c, err, tip)
	}
}

func TestGitPluginResolverWaitHonoursContext(t *testing.T) {
	g := &GitPluginResolver{}
	g.once.Do(func() { g.sem = semaphore.NewWeighted(1) })
	if err := g.sem.Acquire(context.Background(), 1); err != nil { // a resolution in flight
		t.Fatal(err)
	}
	defer g.sem.Release(1)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	commits, errs := g.Resolve(ctx, []string{"a@aethons-tools"})
	if len(commits) != 0 || !errors.Is(errs["a@aethons-tools"], context.DeadlineExceeded) {
		t.Fatalf("Resolve behind another = %v, %v; want a@aethons-tools failed with the deadline", commits, errs)
	}
}
