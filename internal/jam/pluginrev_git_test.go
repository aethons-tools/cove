package jam

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sync/semaphore"

	"github.com/aethons-tools/cove/internal/jam/gitsource/gittest"
)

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

// missingRepos answers 404 for every repository: a host that has none.
func missingRepos(t *testing.T) string {
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	return srv.URL
}

// testResolver resolves marketplace "aethons-tools" from the repository
// mktURL serves (a depth-1 clone: not GitHub) and GitHub owner/repo names
// from repos (a 404 for the rest), over http to the loopback only.
func testResolver(t *testing.T, mktURL string, repos map[string]string) *GitPluginResolver {
	missing := missingRepos(t)
	return &GitPluginResolver{
		MarketplaceSource: func(name string) (string, bool) {
			if name != "aethons-tools" {
				return "", false
			}
			return mktURL, true
		},
		GitHubURL: func(repo string) string {
			if u, ok := repos[repo]; ok {
				return u
			}
			return missing + "/" + repo + ".git"
		},
		AllowProtocols: "http",
	}
}

// githubResolver is testResolver with marketplace "aethons-tools" on GitHub,
// as aethons-tools/mkt: its refs from mktURL, its files from a raw server
// that counts the GETs it answers.
func githubResolver(t *testing.T, mktURL string) (*GitPluginResolver, *atomic.Int32) {
	var gets atomic.Int32
	raw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		repo, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/aethons-tools/"), "/")
		commit, path, _ := strings.Cut(rest, "/")
		body, ok := gittest.Show(t, mktURL, commit, path)
		if repo != "mkt" || !ok {
			http.NotFound(w, r)
			return
		}
		gets.Add(1)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(raw.Close)
	g := testResolver(t, "", map[string]string{"aethons-tools/mkt": mktURL})
	g.MarketplaceSource = func(name string) (string, bool) { return "aethons-tools/mkt", name == "aethons-tools" }
	g.GitHubRawBase = raw.URL
	return g, &gets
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
	mkt, tip, update := gittest.Serve(t, marketplaceJSON(t, map[string]any{"local": "./plugins/local"}))
	gh, gets := githubResolver(t, mkt)
	for name, g := range map[string]*GitPluginResolver{"clone": testResolver(t, mkt, nil), "github": gh} {
		if c, err := resolveOne(t, g, "local@aethons-tools"); err != nil || c != tip {
			t.Fatalf("%s: path source = %q, %v; want the marketplace tip %s", name, c, err, tip)
		}
	}
	// The tip hasn't moved: marketplace.json isn't read again.
	if _, err := resolveOne(t, gh, "local@aethons-tools"); err != nil || gets.Load() != 1 {
		t.Fatalf("an unmoved tip = %v, %d raw GETs; want 1", err, gets.Load())
	}
	// Any commit to the marketplace moves it.
	tip2 := update(map[string]string{"README.md": "x"})
	for name, g := range map[string]*GitPluginResolver{"clone": testResolver(t, mkt, nil), "github": gh} {
		if c, err := resolveOne(t, g, "local@aethons-tools"); err != nil || c != tip2 {
			t.Fatalf("%s: after a marketplace commit = %q, %v; want %s", name, c, err, tip2)
		}
	}
	if gets.Load() != 2 {
		t.Fatalf("raw GETs = %d; want 2 (one per tip)", gets.Load())
	}
}

func TestGitPluginResolverGitHubMarketplaceFileMissing(t *testing.T) {
	mkt, _, _ := gittest.Serve(t, map[string]string{"README.md": "no marketplace here"})
	g, _ := githubResolver(t, mkt)
	if _, err := resolveOne(t, g, "local@aethons-tools"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("a marketplace without %s = %v; want the GET's 404", marketplaceFile, err)
	}
}

func TestGitPluginResolverRepositorySources(t *testing.T) {
	plug, _, update := gittest.Serve(t, map[string]string{"a": "1"})
	branchTip := update(map[string]string{"plugin/p": "1"})
	gittest.Git(t, plug, "branch", "plugin", branchTip)
	gittest.Git(t, plug, "tag", "-a", "-m", "v1.0.0", "v1.0.0", "plugin")
	mainTip := update(map[string]string{"a": "2"})

	mkt, _, _ := gittest.Serve(t, marketplaceJSON(t, map[string]any{
		"gh":        map[string]any{"source": "github", "repo": "aethons-tools/protophor"},
		"byurl":     map[string]any{"source": "url", "url": plug, "ref": "plugin"},
		"tagged":    map[string]any{"source": "url", "url": plug, "ref": "v1.0.0"},
		"fulltag":   map[string]any{"source": "url", "url": plug, "ref": "refs/tags/v1.0.0"},
		"protophor": map[string]any{"source": "git-subdir", "url": plug, "path": "plugin", "ref": "plugin"},
		"shorthand": map[string]any{"source": "git-subdir", "url": "aethons-tools/protophor", "path": "plugin"},
	}))
	g := testResolver(t, mkt, map[string]string{"aethons-tools/protophor": plug})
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
	mkt, _, _ := gittest.Serve(t, marketplaceJSON(t, map[string]any{
		// The repository doesn't exist: a pinned sha needs no ref listing.
		"pinned": map[string]any{"source": "git-subdir", "url": "http://127.0.0.1:1/repo.git", "path": "p", "ref": "plugin", "sha": sha},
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
	other, _, _ := gittest.Serve(t, nil)
	mkt, _, _ := gittest.Serve(t, marketplaceJSON(t, map[string]any{
		"gone":    map[string]any{"source": "github", "repo": "o/missing"},
		"noref":   map[string]any{"source": "url", "url": other, "ref": "no-such-branch"},
		"cred":    map[string]any{"source": "url", "url": "http://x:secret-token@127.0.0.1/r.git"},
		"badcred": map[string]any{"source": "url", "url": "http://x:secret-token@127.0.0.1/r%zz.git"},
		"ext":     map[string]any{"source": "url", "url": "ext::sh -c touch% /tmp/pwned"},
		"helper":  map[string]any{"source": "url", "url": "http::http://x:secret-token@127.0.0.1/r.git"},
		"option":  map[string]any{"source": "url", "url": "--upload-pack=touch /tmp/pwned"},
		"opaque":  map[string]any{"source": "url", "url": "ssh:x@example.com/r.git"},
		"nohost":  map[string]any{"source": "url", "url": "http:///r.git"},
		"scheme":  map[string]any{"source": "url", "url": "ssh://example.com/r.git"},
		"query":   map[string]any{"source": "url", "url": other + "x?private_token=secret-token"},
		"badref":  map[string]any{"source": "url", "url": other, "ref": "a b"},
		"optref":  map[string]any{"source": "url", "url": other, "ref": "-x"},
		"badgh":   map[string]any{"source": "github", "repo": "not a repo"},
		"null":    nil,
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
		"scheme@aethons-tools":      "scheme ssh is not allowed",
		"query@aethons-tools":       "r.gitx",
		"badref@aethons-tools":      "is not a git ref",
		"optref@aethons-tools":      "is not a git ref",
		"badgh@aethons-tools":       "is not owner/repo",
		"null@aethons-tools":        "has no source",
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
	g := &GitPluginResolver{}
	for _, u := range []string{"https://[::1]/r.git", "https://[2001:db8::1]:8443/o/r.git"} {
		if err := g.checkRepoURL(u); err != nil {
			t.Errorf("checkRepoURL(%s) = %v; want nil", u, err)
		}
	}
}

func TestGitPluginResolverAllowsOnlyItsProtocols(t *testing.T) {
	g := &GitPluginResolver{} // https only
	if err := g.checkRepoURL("http://127.0.0.1/r.git"); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("checkRepoURL(http) = %v; want the scheme refused", err)
	}
	if err := g.checkRepoURL("https://example.com/r.git"); err != nil {
		t.Fatalf("checkRepoURL(https) = %v; want nil", err)
	}
}

// A file URL without a path after the scheme (file:r.git) parses as opaque,
// not scheme://host/path: it is refused even where file is allowed.
func TestCheckRepoURLRefusesOpaqueFile(t *testing.T) {
	g := &GitPluginResolver{AllowProtocols: "https:file"}
	if err := g.checkRepoURL("file:r.git"); err == nil || !strings.Contains(err.Error(), "doesn't parse") {
		t.Fatalf("checkRepoURL(file:r.git) = %v; want it refused as not scheme://host/path", err)
	}
	if err := g.checkRepoURL("file:///srv/r.git"); err != nil {
		t.Fatalf("checkRepoURL(file:///srv/r.git) = %v; want nil", err)
	}
}

func TestGitPluginResolverMarketplaceDown(t *testing.T) {
	g := testResolver(t, missingRepos(t)+"/mkt.git", nil)
	_, errs := g.Resolve(context.Background(), []string{"a@aethons-tools", "b@aethons-tools"})
	if len(errs) != 2 || !strings.Contains(errs["a@aethons-tools"].Error(), "marketplace aethons-tools") {
		t.Fatalf("errs = %v; want both plugins failed with the marketplace", errs)
	}
}

func TestGitPluginResolverResolveAllCoversStoredSpecs(t *testing.T) {
	mkt, tip, _ := gittest.Serve(t, marketplaceJSON(t, map[string]any{"a": "./a", "b": "./b", "c": "./c"}))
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

func TestGitPluginResolverTimeoutStopsAStalledHost(t *testing.T) {
	// The host accepts and never answers.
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
		_, err := g.resolveRef(context.Background(), "http://"+ln.Addr().String()+"/r.git", "")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("listing a stalled host's refs succeeded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("listing a stalled host's refs outlived its timeout")
	}
}

func TestGitPluginResolverIgnoresHostGitConfig(t *testing.T) {
	plug, tip, _ := gittest.Serve(t, map[string]string{"a": "1"})
	// A host rule that would send the repository's URL elsewhere.
	rule := "[url \"http://127.0.0.1:1/\"]\n\tinsteadOf = " + plug + "\n"
	home := t.TempDir()
	for _, p := range []string{filepath.Join(home, ".gitconfig"), filepath.Join(home, "global")} {
		if err := os.WriteFile(p, []byte(rule), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "global"))
	g := &GitPluginResolver{AllowProtocols: "http"}
	if c, err := g.resolveRef(context.Background(), plug, ""); err != nil || c != tip {
		t.Fatalf("resolving under a host insteadOf = %q, %v; want %s", c, err, tip)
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

// proxy serves target through a reverse proxy that calls before on each
// request first, and returns the proxy's URL for target's path.
func proxy(t *testing.T, target string, before func(r *http.Request)) string {
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	rp := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: u.Scheme, Host: u.Host})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		before(r)
		rp.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + u.Path
}

func isRefListing(r *http.Request) bool { return strings.HasSuffix(r.URL.Path, "/info/refs") }

func TestGitPluginResolverListsEachRepositoryRefOnce(t *testing.T) {
	plug, tip, _ := gittest.Serve(t, map[string]string{"a": "1"})
	var listings atomic.Int32
	counted := proxy(t, plug, func(r *http.Request) {
		if isRefListing(r) {
			listings.Add(1)
		}
	})
	mkt, _, _ := gittest.Serve(t, marketplaceJSON(t, map[string]any{
		"one": map[string]any{"source": "url", "url": counted, "ref": "main"},
		"two": map[string]any{"source": "git-subdir", "url": counted, "path": "p", "ref": "main"},
	}))
	commits, errs := testResolver(t, mkt, nil).Resolve(context.Background(), []string{"one@aethons-tools", "two@aethons-tools"})
	if len(errs) != 0 || commits["one@aethons-tools"] != tip || commits["two@aethons-tools"] != tip {
		t.Fatalf("Resolve = %v, %v; want both at %s", commits, errs, tip)
	}
	if n := listings.Load(); n != 1 {
		t.Fatalf("ref listings = %d; want 1 for one repository and ref", n)
	}
}

func TestGitPluginResolverBranchBeforeTag(t *testing.T) {
	plug, tagged, update := gittest.Serve(t, map[string]string{"a": "1"})
	gittest.Git(t, plug, "tag", "-a", "-m", "dup", "dup", tagged)
	branch := update(map[string]string{"a": "2"})
	gittest.Git(t, plug, "branch", "dup", branch)
	g := &GitPluginResolver{AllowProtocols: "http"}
	if c, err := g.resolveRef(context.Background(), plug, "dup"); err != nil || c != branch {
		t.Fatalf("a ref both a branch and a tag = %q, %v; want the branch's %s", c, err, branch)
	}
}

func TestGitPluginResolverReadsMarketplaceAtTheClonesTip(t *testing.T) {
	mkt, _, update := gittest.Serve(t, marketplaceJSON(t, map[string]any{"local": "./p"}))
	var listings atomic.Int32
	var moved string
	// A commit lands between the resolver's ref listing and its clone's.
	racing := proxy(t, mkt, func(r *http.Request) {
		if isRefListing(r) && listings.Add(1) == 2 {
			moved = update(map[string]string{"README.md": "x"})
		}
	})
	if c, err := resolveOne(t, testResolver(t, racing, nil), "local@aethons-tools"); err != nil || c != moved {
		t.Fatalf("path source = %q, %v; want the clone's tip %s, which the file came from", c, err, moved)
	}
}

func TestGitPluginResolverCapsMarketplaceFile(t *testing.T) {
	big := map[string]string{marketplaceFile: `{"plugins":[]}` + strings.Repeat(" ", maxMarketplaceFile)}
	mkt, _, _ := gittest.Serve(t, big)
	gh, _ := githubResolver(t, mkt)
	for name, g := range map[string]*GitPluginResolver{"clone": testResolver(t, mkt, nil), "github": gh} {
		if _, err := resolveOne(t, g, "local@aethons-tools"); err == nil || !strings.Contains(err.Error(), "over 4194304 bytes") {
			t.Errorf("%s: an oversize %s = %v; want it refused", name, marketplaceFile, err)
		}
	}
}

func TestGitPluginResolverBoundsAHostileHost(t *testing.T) {
	const limit = 1 << 20
	hostile := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/endless/") { // a ref listing that never ends
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			pkt := func(s string) []byte { return []byte(fmt.Sprintf("%04x", 4+len(s)) + s) }
			ref := strings.Repeat("1", 40) + " refs/heads/x"
			_, _ = w.Write([]byte("001e# service=git-upload-pack\n0000"))
			_, _ = w.Write(pkt(ref + "\x00ofs-delta\n"))
			line := pkt(ref + "\n")
			for r.Context().Err() == nil {
				if _, err := w.Write(line); err != nil {
					return
				}
			}
			return
		}
		w.WriteHeader(http.StatusNotFound) // an error page bigger than the limit
		chunk := []byte(strings.Repeat("e", 64<<10))
		for range 4 * limit / len(chunk) {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	defer hostile.Close()
	for _, path := range []string{"/endless/r.git", "/big404/r.git"} {
		mkt, _, _ := gittest.Serve(t, marketplaceJSON(t, map[string]any{
			"p": map[string]any{"source": "url", "url": hostile.URL + path},
		}))
		g := testResolver(t, mkt, nil)
		g.MaxBytes = limit
		start := time.Now()
		_, err := resolveOne(t, g, "p@aethons-tools")
		if err == nil || !strings.Contains(err.Error(), "byte limit") {
			t.Errorf("%s: err = %v; want the byte limit named", path, err)
		}
		if err != nil && len(err.Error()) > maxPluginErr+len("…") {
			t.Errorf("%s: error text is %d bytes; want at most %d", path, len(err.Error()), maxPluginErr)
		}
		if time.Since(start) > 10*time.Second {
			t.Errorf("%s: took %s; want the limit, not the timeout, to stop it", path, time.Since(start))
		}
	}
}

func TestGitPluginResolverCloneLimitCountsDownloadBytes(t *testing.T) {
	const limit = 256 << 10
	noise := make([]byte, 2*limit) // incompressible: its pack is bigger than limit
	_, _ = rand.NewChaCha8([32]byte{}).Read(noise)
	files := marketplaceJSON(t, map[string]any{"local": "./p"})
	files["noise.bin"] = string(noise)
	big, _, _ := gittest.Serve(t, files)
	// Compressible: bigger than limit unpacked, its pack far smaller.
	files = marketplaceJSON(t, map[string]any{"local": "./p"})
	files["zeros.bin"] = strings.Repeat("\x00", 4*limit)
	small, tip, _ := gittest.Serve(t, files)

	g := &GitPluginResolver{AllowProtocols: "http", MaxBytes: limit}
	if _, _, err := g.cloneFile(context.Background(), big, marketplaceFile); err == nil || !strings.Contains(err.Error(), "byte limit") {
		t.Errorf("a pack over MaxBytes = %v; want the byte limit named", err)
	}
	if c, body, err := g.cloneFile(context.Background(), small, marketplaceFile); err != nil || c != tip || string(body) != files[marketplaceFile] {
		t.Errorf("a pack under MaxBytes that unpacks past it = %q, %q, %v; want the tip %s and %s", c, body, err, tip, marketplaceFile)
	}
}

func TestTidyErrorRedactsAndClips(t *testing.T) {
	inner := errors.New("GET https://u:secret-token@h.example/r.git?private_token=secret-token: " + strings.Repeat("x", 2*maxPluginErr))
	err := tidyError(inner)
	if strings.Contains(err.Error(), "secret-token") || len(err.Error()) > maxPluginErr+len("…") || !errors.Is(err, inner) {
		t.Fatalf("tidyError = %q (%d bytes); want no secret, at most %d bytes, and the original wrapped", err, len(err.Error()), maxPluginErr)
	}
}
