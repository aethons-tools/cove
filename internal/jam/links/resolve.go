package links

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/ticketkey"
)

// CacheTTL is how long a ticket check or a book site's search index is
// reused.
const CacheTTL = 10 * time.Minute

// The services' default API endpoints.
const (
	DefaultGitHubAPI = "https://api.github.com"
	DefaultGitHubWeb = "https://github.com"
	DefaultLinearAPI = "https://api.linear.app/graphql"
)

// maxBody bounds a response body read (a book's search index is the
// largest, about 50 KB today).
const maxBody = 16 << 20

// CredResolver returns a credential's value by name (jam.CredResolver).
type CredResolver interface {
	Resolve(name string) (string, error)
}

// Resolver is Jam's part of the duty: it checks references, builds their
// URLs from a link map and checks their targets. Its ticket checks and
// search indexes are cached for CacheTTL. Creds is required.
type Resolver struct {
	Creds CredResolver
	HTTP  *http.Client     // nil = http.DefaultClient
	Now   func() time.Time // nil = time.Now
	// The services' endpoints ("" = the Default*); tests point them at a
	// fake.
	GitHubAPI, GitHubWeb, LinearAPI string

	mu    sync.Mutex
	cache map[string]cached
}

type cached struct {
	val any
	at  time.Time
}

// errNotFound is a target that doesn't exist: its reference stays plain.
var errNotFound = errors.New("links: no such target")

// Link marks up text under m with refs (the model's answer): each reference
// whose text is its key, whose URL m builds and whose target exists is
// wrapped in a markdown link; any other stays plain. It returns the linked
// text and the links it added, or ctx's error, leaving text as it was, when
// ctx ends first.
func (r *Resolver) Link(ctx context.Context, m Map, text string, refs []Ref) (string, []Link, error) {
	places := placed(text, refs)
	if len(places) == 0 {
		return text, nil, nil
	}
	msg := &message{r: r, m: m, text: text, places: places}
	urls := make([]string, len(places))
	var wg sync.WaitGroup
	for i, p := range places {
		wg.Go(func() { urls[i] = msg.url(ctx, p.ref) })
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-ctx.Done():
		return text, nil, ctx.Err()
	case <-done:
	}
	if err := ctx.Err(); err != nil {
		return text, nil, err
	}
	linked, links := wrapLinks(text, places, urls)
	return linked, links, nil
}

// message is one message's resolution: its references share the commit
// its code links point at.
type message struct {
	r      *Resolver
	m      Map
	text   string
	places []place

	commitOnce sync.Once
	commit     string
}

// url is ref's URL, "" when it stays plain.
func (msg *message) url(ctx context.Context, ref Ref) string {
	var u string
	var err error
	switch ref.Kind {
	case KindTicket, KindPR:
		u, err = msg.number(ctx, ref)
	case KindCode:
		u, err = msg.code(ctx, ref.Key)
	case KindPage:
		u, err = msg.page(ctx, ref.Key)
	case KindSession:
		u, err = msg.session(ref.Key)
	default:
		err = errNotFound
	}
	if err != nil {
		return ""
	}
	return safeURL(u)
}

// safeURL is u as a markdown link destination: no spaces or parentheses.
func safeURL(u string) string {
	return strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29", "<", "%3C", ">", "%3E").Replace(u)
}

// ---- tickets and pull requests ----

var (
	linearKey = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*-[0-9]+$`)
	bareKey   = regexp.MustCompile(`^#([0-9]+)$`)
)

// number resolves a ticket or a pull request. A GitHub number (#N or
// owner/name#N) is whichever GitHub says it is (number's issue); a Linear or
// GitLab key is a ticket on the project's tracker.
func (msg *message) number(ctx context.Context, ref Ref) (string, error) {
	t := msg.m.Tracker
	if repo, n, ok := msg.githubNumber(ref.Key); ok {
		is, err := msg.issue(ctx, repo, n)
		if err != nil {
			return "", err
		}
		if is.PR || t != nil && t.Kind == "github" && strings.EqualFold(repo.Name, t.Repo) {
			return is.URL, nil
		}
		return "", errNotFound // an issue outside the tracker
	}
	if ref.Kind != KindTicket || t == nil {
		return "", errNotFound
	}
	switch t.Kind {
	case "linear":
		if linearKey.MatchString(ref.Key) {
			return msg.r.linearIssue(ctx, *t, strings.ToUpper(ref.Key))
		}
	case "gitlab":
		if project, iid, err := ticketkey.ParseGitLab(ref.Key); err == nil && strings.EqualFold(project, t.Repo) {
			return msg.r.gitlabIssue(ctx, *t, project, iid)
		}
	}
	return "", errNotFound
}

// githubNumber is the repo and number a GitHub number reference names: a
// bare #N is on the tracker's repo in a GitHub-tracked project, else the
// first of repos:; owner/name#N must be one of those repos. ok=false: not
// a GitHub number, or on a repo outside the project.
func (msg *message) githubNumber(key string) (Repo, int, bool) {
	t := msg.m.Tracker
	if b := bareKey.FindStringSubmatch(key); b != nil {
		n, err := strconv.Atoi(b[1])
		if err != nil || n < 1 {
			return Repo{}, 0, false
		}
		switch {
		case t != nil && t.Kind == "github":
			return msg.repo(t.Repo), n, true
		case len(msg.m.Repos) > 0:
			return msg.m.Repos[0], n, true
		}
		return Repo{}, 0, false
	}
	name, n, err := ticketkey.ParseGitHub(key)
	if err != nil {
		return Repo{}, 0, false
	}
	if t != nil && t.Kind == "github" && strings.EqualFold(name, t.Repo) {
		return msg.repo(t.Repo), n, true
	}
	for _, r := range msg.m.Repos {
		if strings.EqualFold(r.Name, name) {
			return r, n, true
		}
	}
	return Repo{}, 0, false
}

// repo is the project's repo name with the credential to ask it with: its
// repos: entry's, else (the tracker's repo) the tracker's.
func (msg *message) repo(name string) Repo {
	for _, r := range msg.m.Repos {
		if strings.EqualFold(r.Name, name) {
			return r
		}
	}
	return Repo{Name: name, Cred: msg.m.Tracker.Cred}
}

// issueInfo is what GitHub says a number is.
type issueInfo struct {
	URL string
	PR  bool
}

// issue asks GitHub what number n in repo is (cached).
func (msg *message) issue(ctx context.Context, repo Repo, n int) (issueInfo, error) {
	key := "github:" + strings.ToLower(repo.Name) + "#" + strconv.Itoa(n)
	return cachedCall(msg.r, key, func() (issueInfo, error) {
		var is struct {
			HTMLURL     string          `json:"html_url"`
			PullRequest json.RawMessage `json:"pull_request"`
		}
		if err := msg.r.github(ctx, repo, "/issues/"+strconv.Itoa(n), &is); err != nil {
			return issueInfo{}, err
		}
		return issueInfo{URL: is.HTMLURL, PR: len(is.PullRequest) > 0 && string(is.PullRequest) != "null"}, nil
	})
}

// pullHead is the head commit of pull request n in repo (never cached: a
// head moves).
func (r *Resolver) pullHead(ctx context.Context, repo Repo, n int) (string, error) {
	var pr struct {
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	if err := r.github(ctx, repo, "/pulls/"+strconv.Itoa(n), &pr); err != nil {
		return "", err
	}
	if pr.Head.SHA == "" {
		return "", errNotFound
	}
	return pr.Head.SHA, nil
}

func (r *Resolver) linearIssue(ctx context.Context, t Tracker, key string) (string, error) {
	return cachedCall(r, "linear:"+t.Cred+":"+key, func() (string, error) {
		tok, err := r.Creds.Resolve(t.Cred)
		if err != nil {
			return "", err
		}
		body, _ := json.Marshal(map[string]any{ // strings always encode
			"query":     `query($id: String!) { issue(id: $id) { url } }`,
			"variables": map[string]string{"id": key},
		})
		var out struct {
			Data struct {
				Issue *struct {
					URL string `json:"url"`
				} `json:"issue"`
			} `json:"data"`
		}
		if err := r.do(ctx, http.MethodPost, or(r.LinearAPI, DefaultLinearAPI), tok, body, &out); err != nil {
			return "", err
		}
		if out.Data.Issue == nil || out.Data.Issue.URL == "" {
			return "", errNotFound // Linear answers an unknown key with an error and no issue
		}
		return out.Data.Issue.URL, nil
	})
}

func (r *Resolver) gitlabIssue(ctx context.Context, t Tracker, project string, iid int) (string, error) {
	return cachedCall(r, "gitlab:"+t.BaseURL+":"+project+"#"+strconv.Itoa(iid), func() (string, error) {
		tok, err := r.Creds.Resolve(t.Cred)
		if err != nil {
			return "", err
		}
		u := strings.TrimRight(t.BaseURL, "/") + "/api/v4/projects/" + url.PathEscape(project) + "/issues/" + strconv.Itoa(iid)
		var is struct {
			WebURL string `json:"web_url"`
		}
		if err := r.do(ctx, http.MethodGet, u, "Bearer "+tok, nil, &is); err != nil {
			return "", err
		}
		if is.WebURL == "" {
			return "", errNotFound
		}
		return is.WebURL, nil
	})
}

// ---- code ----

var (
	codeKey = regexp.MustCompile(`^([A-Za-z0-9_.][A-Za-z0-9_./-]*?)(?::([0-9]+)(?:-([0-9]+))?)?(?:@([A-Za-z0-9_./-]+))?$`)
	hashRE  = regexp.MustCompile(`\b[0-9a-f]{7,40}\b`)
	pullURL = regexp.MustCompile(`^https://github\.com/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/pull/([0-9]+)(?:[/?#].*)?$`)
)

// code resolves a path in the first repo at the commit the message refers
// to (codeCommit), and checks the file is there.
func (msg *message) code(ctx context.Context, key string) (string, error) {
	if len(msg.m.Repos) == 0 {
		return "", errNotFound
	}
	c := codeKey.FindStringSubmatch(key)
	if c == nil || !cleanPath(c[1]) {
		return "", errNotFound
	}
	path, from, to, at := c[1], c[2], c[3], c[4]
	anchor := ""
	if from != "" {
		a, _ := strconv.Atoi(from)
		b, _ := strconv.Atoi(or(to, from))
		if a < 1 || b < a {
			return "", errNotFound
		}
		anchor = "#L" + from
		if to != "" {
			anchor += "-L" + to
		}
	}
	repo := msg.m.Repos[0]
	sha := ""
	if at != "" {
		sha, _ = msg.r.commitOf(ctx, repo, at)
	}
	if sha == "" {
		msg.commitOnce.Do(func() { msg.commit = msg.codeCommit(ctx) })
		sha = msg.commit
	}
	if sha == "" {
		return "", errNotFound
	}
	if err := msg.r.github(ctx, repo, "/contents/"+escapePath(path)+"?ref="+sha, nil); err != nil {
		return "", err
	}
	return strings.TrimRight(or(msg.r.GitHubWeb, DefaultGitHubWeb), "/") + "/" + repo.Name + "/blob/" + sha + "/" + escapePath(path) + anchor, nil
}

// cleanPath reports whether p is a relative path that stays in the repo.
func cleanPath(p string) bool {
	for seg := range strings.SplitSeq(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func escapePath(p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

// codeCommit is the commit the message's code links point at when a
// reference names none: the first of a commit hash the message names, the
// head of a pull request it names, the head of the session's own open pull
// request, and the head of the repo's default branch — each only when it is
// a commit in the first repo. "": none.
func (msg *message) codeCommit(ctx context.Context) string {
	repo := msg.m.Repos[0]
	for _, h := range hashRE.FindAllString(msg.text, -1) {
		if strings.Trim(h, "0123456789") == "" {
			continue // a number, not a hash
		}
		if sha, err := msg.r.commitOf(ctx, repo, h); err == nil {
			return sha
		}
	}
	for _, p := range msg.places {
		if p.ref.Kind != KindTicket && p.ref.Kind != KindPR {
			continue
		}
		r, n, ok := msg.githubNumber(p.ref.Key)
		if !ok || !strings.EqualFold(r.Name, repo.Name) {
			continue
		}
		if is, err := msg.issue(ctx, r, n); err == nil && is.PR {
			if sha, err := msg.r.pullHead(ctx, repo, n); err == nil {
				return sha
			}
		}
	}
	if p := pullURL.FindStringSubmatch(msg.m.OwnPR); p != nil && strings.EqualFold(p[1], repo.Name) {
		n, _ := strconv.Atoi(p[2])
		if sha, err := msg.r.pullHead(ctx, repo, n); err == nil {
			return sha
		}
	}
	var info struct {
		DefaultBranch string `json:"default_branch"`
	}
	if msg.r.github(ctx, repo, "", &info) == nil && info.DefaultBranch != "" {
		if sha, err := msg.r.commitOf(ctx, repo, info.DefaultBranch); err == nil {
			return sha
		}
	}
	return ""
}

// commitOf is the commit hash ref (a commit or a branch) names in repo.
func (r *Resolver) commitOf(ctx context.Context, repo Repo, ref string) (string, error) {
	var c struct {
		SHA string `json:"sha"`
	}
	if err := r.github(ctx, repo, "/commits/"+url.PathEscape(ref), &c); err != nil {
		return "", err
	}
	if c.SHA == "" {
		return "", errNotFound
	}
	return c.SHA, nil
}

// ---- pages ----

// page resolves a book page's path on the project's book site: the page in
// the one book whose search index has it ("" in none or in two).
func (msg *message) page(ctx context.Context, key string) (string, error) {
	site := strings.TrimRight(msg.m.DocsSite, "/")
	stem, ok := strings.CutSuffix(key, ".adoc")
	if site == "" || !ok || !cleanPath(key) {
		return "", errNotFound
	}
	idx, err := cachedCall(msg.r, "page:"+site, func() (searchIndex, error) { return msg.r.searchIndex(ctx, site) })
	if err != nil {
		return "", err
	}
	var found *indexDoc
	for _, id := range slices.Sorted(maps.Keys(idx.Store.Documents)) {
		d := idx.Store.Documents[id]
		if d.path() != stem+".html" {
			continue
		}
		if found != nil && found.Component != d.Component {
			return "", errNotFound // a path in two books
		}
		// Of a book's versions, the first that isn't a prerelease.
		if found == nil || idx.prerelease(*found) && !idx.prerelease(d) {
			found = &d
		}
	}
	if found == nil {
		return "", errNotFound
	}
	return site + found.URL, nil
}

// searchIndex is the part of a book site's search index (the
// @antora/lunr-extension's search-index.js) a page link reads.
type searchIndex struct {
	Store struct {
		Documents         map[string]indexDoc `json:"documents"`
		ComponentVersions map[string]struct {
			Prerelease any `json:"prerelease"`
		} `json:"componentVersions"`
	} `json:"store"`
}

type indexDoc struct {
	URL       string `json:"url"`
	Component string `json:"component"`
	Version   string `json:"version"`
}

// path is d's page path in its book: its URL without the book and the
// version.
func (d indexDoc) path() string {
	p, _ := strings.CutPrefix(d.URL, "/"+d.Component+"/")
	if d.Version != "" {
		p, _ = strings.CutPrefix(p, d.Version+"/")
	}
	return p
}

func (idx searchIndex) prerelease(d indexDoc) bool {
	v, ok := idx.Store.ComponentVersions[d.Component+"/"+d.Version]
	return ok && v.Prerelease != nil && v.Prerelease != false && v.Prerelease != ""
}

// searchIndex fetches site's search index.
func (r *Resolver) searchIndex(ctx context.Context, site string) (searchIndex, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, site+"/search-index.js", nil)
	if err != nil {
		return searchIndex{}, errNotFound
	}
	resp, err := r.http().Do(req)
	if err != nil {
		return searchIndex{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return searchIndex{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return searchIndex{}, fmt.Errorf("links: search index answered HTTP %d", resp.StatusCode)
	}
	// antoraSearch.initSearch(lunr, {…})
	i, j := bytes.IndexByte(raw, '{'), bytes.LastIndexByte(raw, '}')
	var idx searchIndex
	if i < 0 || j < i || json.Unmarshal(raw[i:j+1], &idx) != nil {
		return searchIndex{}, errors.New("links: unreadable search index")
	}
	return idx, nil
}

// ---- sessions ----

func (msg *message) session(label string) (string, error) {
	if msg.m.Session == nil {
		return "", errNotFound
	}
	if p, ok := msg.m.Session(label); ok {
		return p, nil
	}
	return "", errNotFound
}

// ---- HTTP ----

// github GETs path under repo's API URL ("" = the repo itself) with repo's
// credential, decoding into out (nil: only check it exists, with HEAD).
func (r *Resolver) github(ctx context.Context, repo Repo, path string, out any) error {
	tok, err := r.Creds.Resolve(repo.Cred)
	if err != nil {
		return err
	}
	method := http.MethodGet
	if out == nil {
		method = http.MethodHead
	}
	u := strings.TrimRight(or(r.GitHubAPI, DefaultGitHubAPI), "/") + "/repos/" + repo.Name + path
	return r.do(ctx, method, u, "Bearer "+tok, nil, out)
}

// do makes one request; a 404, 410 or 422 is errNotFound (GitHub answers
// 422 for a commit it doesn't have).
func (r *Resolver) do(ctx context.Context, method, u, auth string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(body))
	if err != nil {
		return errNotFound
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := r.http().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return err
	}
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone || resp.StatusCode == http.StatusUnprocessableEntity:
		return errNotFound
	case resp.StatusCode/100 != 2:
		return fmt.Errorf("links: HTTP %d", resp.StatusCode)
	case out == nil:
		return nil
	}
	return json.Unmarshal(raw, out)
}

func (r *Resolver) http() *http.Client {
	if r.HTTP != nil {
		return r.HTTP
	}
	return http.DefaultClient
}

func (r *Resolver) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func or(s, def string) string {
	if s != "" {
		return s
	}
	return def
}

// cachedCall is key's value from r's cache, or f's, cached for CacheTTL
// when it is a value or errNotFound (a failed check is asked again).
func cachedCall[T any](r *Resolver, key string, f func() (T, error)) (T, error) {
	now := r.now()
	r.mu.Lock()
	if c, ok := r.cache[key]; ok && now.Sub(c.at) < CacheTTL {
		r.mu.Unlock()
		if err, ok := c.val.(error); ok {
			var zero T
			return zero, err
		}
		return c.val.(T), nil
	}
	r.mu.Unlock()
	v, err := f()
	if err != nil && !errors.Is(err, errNotFound) {
		return v, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cache == nil {
		r.cache = map[string]cached{}
	}
	for k, c := range r.cache { // drop what has expired
		if now.Sub(c.at) >= CacheTTL {
			delete(r.cache, k)
		}
	}
	if err != nil {
		r.cache[key] = cached{err, now}
	} else {
		r.cache[key] = cached{v, now}
	}
	return v, err
}
