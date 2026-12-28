package links

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fake is GitHub, Linear, GitLab and a book site in one server.
type fake struct {
	mu   sync.Mutex
	hits []string // "METHOD path"
	auth map[string]string
	// routes answer "METHOD path?query" (or "METHOD path") with a status
	// and a JSON body; a missing one is a 404.
	routes map[string]any
	delay  time.Duration
}

type status int

func newFake(t *testing.T, routes map[string]any) (*fake, *httptest.Server) {
	f := &fake{routes: routes, auth: map[string]string{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body) // so the server sees the client go
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-r.Context().Done():
			return
		}
	}
	key := r.Method + " " + r.URL.EscapedPath()
	if r.URL.RawQuery != "" {
		key += "?" + r.URL.RawQuery
	}
	if r.URL.Path == "/graphql" {
		var q struct {
			Variables map[string]string `json:"variables"`
		}
		json.Unmarshal(body, &q)
		key += " " + q.Variables["id"]
	}
	f.mu.Lock()
	f.hits = append(f.hits, key)
	f.auth[key] = r.Header.Get("Authorization")
	v, ok := f.routes[key]
	f.mu.Unlock()
	switch v := v.(type) {
	case nil:
		if ok {
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	case status:
		w.WriteHeader(int(v))
	case string:
		io.WriteString(w, v)
	default:
		json.NewEncoder(w).Encode(v)
	}
}

func (f *fake) hit(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, h := range f.hits {
		if h == key {
			n++
		}
	}
	return n
}

type creds map[string]string

func (c creds) Resolve(name string) (string, error) {
	if v, ok := c[name]; ok {
		return v, nil
	}
	return "", errors.New("no such credential")
}

var testCreds = creds{"gh": "gh-token", "gh-tracker": "tracker-token", "lin": "lin-token", "gl": "gl-token"}

func resolver(srv *httptest.Server) *Resolver {
	return &Resolver{Creds: testCreds, GitHubAPI: srv.URL, GitHubWeb: "https://github.com", LinearAPI: srv.URL + "/graphql"}
}

// at is a reference to the first key in text.
func at(text, kind, key string) Ref {
	i := strings.Index(text, key)
	return Ref{Start: i, End: i + len(key), Kind: kind, Key: key}
}

const sha = "0123456789abcdef0123456789abcdef01234567"

var acme = []Repo{{Name: "acme/app", Cred: "gh"}, {Name: "acme/lib", Cred: "gh"}}

func linearMap() Map { return Map{Tracker: &Tracker{Kind: "linear", Cred: "lin"}, Repos: acme} }

func githubMap() Map {
	return Map{Tracker: &Tracker{Kind: "github", Cred: "gh-tracker", Repo: "acme/board"}, Repos: acme}
}

func link(t *testing.T, r *Resolver, m Map, text string, refs ...Ref) (string, []Link) {
	t.Helper()
	out, links, err := r.Link(context.Background(), m, text, refs)
	if err != nil {
		t.Fatalf("Link: %v", err)
	}
	return out, links
}

func TestOffsetMismatchStaysPlain(t *testing.T) {
	_, srv := newFake(t, map[string]any{"POST /graphql COV-485": map[string]any{"data": map[string]any{"issue": map[string]string{"url": "https://linear.app/acme/issue/COV-485"}}}})
	text := "Fixed COV-485 today."
	for _, ref := range []Ref{
		{Start: 5, End: 12, Kind: KindTicket, Key: "COV-485"}, // off by one
		{Start: 6, End: 13, Kind: KindTicket, Key: "COV-486"}, // another key
		{Start: 6, End: 99, Kind: KindTicket, Key: "COV-485"}, // past the end
		{Start: -1, End: 6, Kind: KindTicket, Key: "COV-485"}, // before the start
		{Start: 7, End: 13, Kind: KindTicket, Key: "OV-485"},  // part of a word
		{Start: 6, End: 12, Kind: KindTicket, Key: "COV-48"},  // part of a word
		{Start: 13, End: 6, Kind: KindTicket, Key: "COV-485"}, // reversed
	} {
		if got, links := link(t, resolver(srv), linearMap(), text, ref); got != text || links != nil {
			t.Errorf("%+v: got %q %v, want the text unchanged", ref, got, links)
		}
	}
	got, links := link(t, resolver(srv), linearMap(), text, at(text, KindTicket, "COV-485"))
	if want := "Fixed [COV-485](https://linear.app/acme/issue/COV-485) today."; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if want := []Link{{Start: 6, End: 13, Kind: KindTicket, Key: "COV-485", URL: "https://linear.app/acme/issue/COV-485"}}; fmt.Sprint(links) != fmt.Sprint(want) {
		t.Fatalf("links %+v, want %+v", links, want)
	}
}

func TestEachKind(t *testing.T) {
	f, srv := newFake(t, map[string]any{
		"POST /graphql COV-485":                                           map[string]any{"data": map[string]any{"issue": map[string]string{"url": "https://linear.app/acme/issue/COV-485"}}},
		"GET /repos/acme/lib/issues/813":                                  map[string]any{"html_url": "https://github.com/acme/lib/pull/813", "pull_request": map[string]any{}},
		"GET /repos/acme/app/issues/12":                                   map[string]any{"html_url": "https://github.com/acme/app/pull/12", "pull_request": map[string]any{}},
		"GET /repos/acme/app/pulls/12":                                    map[string]any{"head": map[string]string{"sha": sha}},
		"GET /repos/acme/app/commits/" + sha:                              map[string]string{"sha": sha},
		"HEAD /repos/acme/app/contents/internal/jam/wakeon.go?ref=" + sha: nil,
		"GET /search-index.js":                                            `antoraSearch.initSearch(lunr, {"index":{},"store":{"documents":{"1":{"url":"/architecture/next/usage/jam/wake-on.html","component":"architecture","version":"next"}}}})`,
	})
	m := linearMap()
	m.DocsSite = srv.URL
	m.Session = func(label string) (string, bool) {
		if label == "j.editor" {
			return "/app/user/s/ses_1", true
		}
		return "", false
	}
	text := "COV-485 needs acme/lib#813 and #12; see `internal/jam/wakeon.go:88`, usage/jam/wake-on.adoc and ask j.editor."
	got, links := link(t, resolver(srv), m, text,
		at(text, KindTicket, "COV-485"), at(text, KindPR, "acme/lib#813"), at(text, KindPR, "#12"),
		at(text, KindCode, "internal/jam/wakeon.go:88"), at(text, KindPage, "usage/jam/wake-on.adoc"), at(text, KindSession, "j.editor"))
	want := "[COV-485](https://linear.app/acme/issue/COV-485) needs [acme/lib#813](https://github.com/acme/lib/pull/813) and [#12](https://github.com/acme/app/pull/12); " +
		"see [`internal/jam/wakeon.go:88`](https://github.com/acme/app/blob/" + sha + "/internal/jam/wakeon.go#L88), " +
		"[usage/jam/wake-on.adoc](" + srv.URL + "/architecture/next/usage/jam/wake-on.html) and ask [j.editor](/app/user/s/ses_1)."
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if len(links) != 6 {
		t.Fatalf("links %+v, want 6", links)
	}
	for _, l := range links {
		if text[l.Start:l.End] != l.Key {
			t.Errorf("link %+v: offsets aren't into the original text", l)
		}
	}
	if a := f.auth["POST /graphql COV-485"]; a != "lin-token" {
		t.Errorf("Linear asked with %q, want the tracker's credential", a)
	}
	if a := f.auth["GET /repos/acme/lib/issues/813"]; a != "Bearer gh-token" {
		t.Errorf("GitHub asked with %q, want the repo's credential", a)
	}
}

func TestGitLabTicket(t *testing.T) {
	f, srv := newFake(t, map[string]any{
		"GET /api/v4/projects/grp%2Fproj/issues/12": map[string]string{"web_url": "https://gitlab.example/grp/proj/-/issues/12"},
	})
	m := Map{Tracker: &Tracker{Kind: "gitlab", Cred: "gl", Repo: "grp/proj", BaseURL: srv.URL}}
	text := "See grp/proj#12 and other/proj#3."
	got, _ := link(t, resolver(srv), m, text, at(text, KindTicket, "grp/proj#12"), at(text, KindTicket, "other/proj#3"))
	if want := "See [grp/proj#12](https://gitlab.example/grp/proj/-/issues/12) and other/proj#3."; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if f.hit("GET /api/v4/projects/other%2Fproj/issues/3") != 0 {
		t.Fatal("asked GitLab about a project outside the tracker")
	}
}

// A cut-over project's tickets are its units: checked against Jam's
// records (the map's Unit), never a tracker's API. A bare #N is still a
// pull request in the first repo.
func TestUnitTickets(t *testing.T) {
	f, srv := newFake(t, map[string]any{
		"GET /repos/acme/app/issues/7": map[string]any{"html_url": "https://github.com/acme/app/issues/7"},
		"GET /repos/acme/app/issues/8": map[string]any{"html_url": "https://github.com/acme/app/pull/8", "pull_request": map[string]any{"url": "x"}},
	})
	units := map[string]string{"COV-12": "/app/user/w/COV-12", "acme/board#3": "/app/user/w/acme%2Fboard%233"}
	m := Map{Repos: acme, Unit: func(key string) (string, bool) { p, ok := units[key]; return p, ok }}
	if m.Kinds()[KindTicket] == "" {
		t.Fatalf("kinds %v, want tickets", m.Kinds())
	}
	text := "COV-12, acme/board#3, COV-99, #7 and #8"
	refs := []Ref{at(text, KindTicket, "COV-12"), at(text, KindTicket, "acme/board#3"), at(text, KindTicket, "COV-99"),
		at(text, KindTicket, "#7"), at(text, KindPR, "#8")}
	got, _ := link(t, resolver(srv), m, text, refs...)
	if want := "[COV-12](/app/user/w/COV-12), [acme/board#3](/app/user/w/acme%2Fboard%233), COV-99, #7 and [#8](https://github.com/acme/app/pull/8)"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	for _, h := range f.hits {
		if strings.HasPrefix(h, "POST /graphql") {
			t.Fatalf("asked a tracker: %v", f.hits)
		}
	}
}

func TestTargetThatDoesNotExist(t *testing.T) {
	f, srv := newFake(t, map[string]any{
		"POST /graphql COV-9":                map[string]any{"data": map[string]any{"issue": nil}, "errors": []any{map[string]string{"message": "Entity not found"}}},
		"GET /repos/acme/app/commits/" + sha: map[string]string{"sha": sha},
		"GET /search-index.js":               `antoraSearch.initSearch(lunr, {"store":{"documents":{}}})`,
	})
	m := linearMap()
	m.DocsSite = srv.URL
	m.Session = func(string) (string, bool) { return "", false }
	text := "COV-9, acme/app#5, acme/other#5, gone.go@" + sha[:7] + ", usage/x.adoc and j.ghost"
	refs := []Ref{at(text, KindTicket, "COV-9"), at(text, KindPR, "acme/app#5"), at(text, KindPR, "acme/other#5"),
		at(text, KindCode, "gone.go@"+sha[:7]), at(text, KindPage, "usage/x.adoc"), at(text, KindSession, "j.ghost")}
	f.routes["GET /repos/acme/app/commits/"+sha[:7]] = map[string]string{"sha": sha}
	if got, links := link(t, resolver(srv), m, text, refs...); got != text || links != nil {
		t.Fatalf("got %q %v, want the text unchanged", got, links)
	}
	if f.hit("GET /repos/acme/other/issues/5") != 0 {
		t.Fatal("asked GitHub about a repo outside repos:")
	}
}

func TestBareNumbers(t *testing.T) {
	routes := func() map[string]any {
		return map[string]any{
			"GET /repos/acme/board/issues/7": map[string]any{"html_url": "https://github.com/acme/board/issues/7"},
			"GET /repos/acme/board/issues/8": map[string]any{"html_url": "https://github.com/acme/board/pull/8", "pull_request": map[string]any{"url": "x"}},
			"GET /repos/acme/app/issues/7":   map[string]any{"html_url": "https://github.com/acme/app/issues/7"},
			"GET /repos/acme/app/issues/8":   map[string]any{"html_url": "https://github.com/acme/app/pull/8", "pull_request": map[string]any{"url": "x"}},
		}
	}
	text := "Closes #7 via #8."
	refs := []Ref{at(text, KindTicket, "#7"), at(text, KindPR, "#8")}

	t.Run("github-tracked: the tracker's repo, issue or pull request", func(t *testing.T) {
		f, srv := newFake(t, routes())
		got, links := link(t, resolver(srv), githubMap(), text, refs...)
		if want := "Closes [#7](https://github.com/acme/board/issues/7) via [#8](https://github.com/acme/board/pull/8)."; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		if links[0].Kind != KindTicket || links[1].Kind != KindPR {
			t.Errorf("kinds %v", links)
		}
		if a := f.auth["GET /repos/acme/board/issues/7"]; a != "Bearer tracker-token" {
			t.Errorf("asked the tracker's repo with %q, want the tracker's credential", a)
		}
	})
	t.Run("linear-tracked: the first repo, pull requests only", func(t *testing.T) {
		_, srv := newFake(t, routes())
		got, _ := link(t, resolver(srv), linearMap(), text, refs...)
		if want := "Closes #7 via [#8](https://github.com/acme/app/pull/8)."; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})
	t.Run("the model's kind doesn't matter", func(t *testing.T) {
		_, srv := newFake(t, routes())
		got, links := link(t, resolver(srv), githubMap(), "#8", Ref{0, 2, KindTicket, "#8"})
		if got != "[#8](https://github.com/acme/board/pull/8)" || links[0].Kind != KindTicket {
			t.Fatalf("got %q %v", got, links)
		}
	})
	t.Run("no tracker repo and no repos", func(t *testing.T) {
		f, srv := newFake(t, routes())
		m := Map{Tracker: &Tracker{Kind: "linear", Cred: "lin"}}
		if got, _ := link(t, resolver(srv), m, text, refs...); got != text {
			t.Fatalf("got %q", got)
		}
		if len(f.hits) != 0 {
			t.Fatalf("asked %v", f.hits)
		}
	})
}

func TestCommitOrder(t *testing.T) {
	const (
		named  = "1111111111111111111111111111111111111111"
		hash   = "2222222222222222222222222222222222222222"
		prHead = "3333333333333333333333333333333333333333"
		own    = "4444444444444444444444444444444444444444"
		main   = "5555555555555555555555555555555555555555"
	)
	base := func() map[string]any {
		r := map[string]any{
			"GET /repos/acme/app/commits/feature%2Fx": map[string]string{"sha": named},
			"GET /repos/acme/app/commits/222222a":     map[string]string{"sha": hash},
			"GET /repos/acme/app/issues/40":           map[string]any{"html_url": "https://github.com/acme/app/pull/40", "pull_request": map[string]any{}},
			"GET /repos/acme/app/pulls/40":            map[string]any{"head": map[string]string{"sha": prHead}},
			"GET /repos/acme/app/pulls/41":            map[string]any{"head": map[string]string{"sha": own}},
			"GET /repos/acme/app":                     map[string]string{"default_branch": "main"},
			"GET /repos/acme/app/commits/main":        map[string]string{"sha": main},
		}
		for _, s := range []string{named, hash, prHead, own, main} {
			r["HEAD /repos/acme/app/contents/a.go?ref="+s] = nil
		}
		return r
	}
	m := linearMap()
	m.OwnPR = "https://github.com/acme/app/pull/41"
	for _, c := range []struct {
		name, text string
		drop       []string
		want       string
	}{
		{"the reference's own branch", "a.go@feature/x after 222222a in #40", nil, named},
		{"a hash in the message", "a.go after 222222a in #40", nil, hash},
		{"a hash not in the repo is skipped", "a.go after 222222a in #40", []string{"GET /repos/acme/app/commits/222222a"}, prHead},
		{"a pull request in the message", "a.go in #40", nil, prHead},
		{"the session's own pull request", "a.go now", nil, own},
		{"the default branch", "a.go now", []string{"GET /repos/acme/app/pulls/41"}, main},
		{"a named branch not in the repo is skipped", "a.go@nope now", nil, own},
	} {
		t.Run(c.name, func(t *testing.T) {
			routes := base()
			for _, d := range c.drop {
				delete(routes, d)
			}
			_, srv := newFake(t, routes)
			key := strings.Fields(c.text)[0]
			refs := []Ref{at(c.text, KindCode, key)}
			if strings.Contains(c.text, "#40") {
				refs = append(refs, at(c.text, KindPR, "#40"))
			}
			_, links := link(t, resolver(srv), m, c.text, refs...)
			if len(links) == 0 || links[0].URL != "https://github.com/acme/app/blob/"+c.want+"/a.go" {
				t.Fatalf("links %+v, want a.go at %s", links, c.want)
			}
		})
	}
}

func TestCodeLines(t *testing.T) {
	_, srv := newFake(t, map[string]any{
		"GET /repos/acme/app":                           map[string]string{"default_branch": "main"},
		"GET /repos/acme/app/commits/main":              map[string]string{"sha": sha},
		"HEAD /repos/acme/app/contents/a.go?ref=" + sha: nil,
	})
	for key, want := range map[string]string{
		"a.go":     "/a.go",
		"a.go:7":   "/a.go#L7",
		"a.go:7-9": "/a.go#L7-L9",
		"a.go:9-7": "",
		"../a.go":  "",
		"a.go:0":   "",
	} {
		text := "see " + key + " now"
		_, links := link(t, resolver(srv), Map{Repos: acme}, text, at(text, KindCode, key))
		got := ""
		if len(links) > 0 {
			got = strings.TrimPrefix(links[0].URL, "https://github.com/acme/app/blob/"+sha)
		}
		if got != want {
			t.Errorf("%s: got %q, want %q", key, got, want)
		}
	}
}

func TestCodeFencesAndSpans(t *testing.T) {
	_, srv := newFake(t, map[string]any{
		"POST /graphql COV-1": map[string]any{"data": map[string]any{"issue": map[string]string{"url": "https://l/COV-1"}}},
	})
	r := resolver(srv)
	for _, c := range []struct{ name, text, want string }{
		{"a fenced block", "x\n```go\nCOV-1\n```\n", "x\n```go\nCOV-1\n```\n"},
		{"a tilde fence", "~~~\nCOV-1\n~~~", "~~~\nCOV-1\n~~~"},
		{"an unclosed fence", "```\nCOV-1", "```\nCOV-1"},
		{"after a fence", "```\nx\n```\nCOV-1", "```\nx\n```\n[COV-1](https://l/COV-1)"},
		{"a whole code span", "see `COV-1`.", "see [`COV-1`](https://l/COV-1)."},
		{"a padded code span", "see `` COV-1 ``.", "see [`` COV-1 ``](https://l/COV-1)."},
		{"part of a code span", "see `COV-1 x`.", "see `COV-1 x`."},
		{"an existing link", "see [COV-1](https://x).", "see [COV-1](https://x)."},
		{"an existing link's text in a code span", "see [`COV-1`](https://x).", "see [`COV-1`](https://x)."},
		{"a reference link", "see [COV-1][1].", "see [COV-1][1]."},
		{"a URL", "see https://x/COV-1 now", "see https://x/COV-1 now"},
		{"an autolink", "see <https://x/COV-1>", "see <https://x/COV-1>"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, _ := link(t, r, linearMap(), c.text, at(c.text, KindTicket, "COV-1"))
			if got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestOverlappingReferencesKeepTheFirst(t *testing.T) {
	_, srv := newFake(t, map[string]any{
		"POST /graphql COV-1": map[string]any{"data": map[string]any{"issue": map[string]string{"url": "https://l/COV-1"}}},
	})
	text := "COV-1 and COV-1"
	got, links := link(t, resolver(srv), linearMap(), text, Ref{0, 5, KindTicket, "COV-1"}, Ref{0, 5, KindTicket, "COV-1"}, Ref{10, 15, KindTicket, "COV-1"})
	if got != "[COV-1](https://l/COV-1) and [COV-1](https://l/COV-1)" || len(links) != 2 {
		t.Fatalf("got %q %v", got, links)
	}
}

func TestTimeoutLeavesTheTextUnchanged(t *testing.T) {
	f, srv := newFake(t, map[string]any{
		"POST /graphql COV-1": map[string]any{"data": map[string]any{"issue": map[string]string{"url": "https://l/COV-1"}}},
	})
	f.delay = 5 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	text := "COV-1"
	got, links, err := resolver(srv).Link(ctx, linearMap(), text, []Ref{{0, 5, KindTicket, "COV-1"}})
	if !errors.Is(err, context.DeadlineExceeded) || got != text || links != nil {
		t.Fatalf("got %q %v %v, want the text unchanged and the deadline", got, links, err)
	}
}

func TestTicketAndPageChecksAreCached(t *testing.T) {
	f, srv := newFake(t, map[string]any{
		"POST /graphql COV-1":  map[string]any{"data": map[string]any{"issue": map[string]string{"url": "https://l/COV-1"}}},
		"POST /graphql COV-2":  map[string]any{"data": map[string]any{"issue": nil}},
		"GET /search-index.js": `antoraSearch.initSearch(lunr, {"store":{"documents":{"1":{"url":"/b/v/p.html","component":"b","version":"v"}}}})`,
	})
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	r := resolver(srv)
	r.Now = func() time.Time { return now }
	m := linearMap()
	m.DocsSite = srv.URL
	text := "COV-1 COV-2 p.adoc"
	refs := []Ref{at(text, KindTicket, "COV-1"), at(text, KindTicket, "COV-2"), at(text, KindPage, "p.adoc")}
	for range 3 {
		link(t, r, m, text, refs...)
	}
	for _, k := range []string{"POST /graphql COV-1", "POST /graphql COV-2", "GET /search-index.js"} {
		if n := f.hit(k); n != 1 {
			t.Errorf("%s asked %d times within the TTL, want 1", k, n)
		}
	}
	now = now.Add(CacheTTL)
	link(t, r, m, text, refs...)
	if n := f.hit("POST /graphql COV-1"); n != 2 {
		t.Errorf("asked %d times after the TTL, want 2", n)
	}
}

func TestPages(t *testing.T) {
	_, srv := newFake(t, map[string]any{
		"GET /search-index.js": `antoraSearch.initSearch(lunr, {"store":{"documents":{
			"1":{"url":"/architecture/goal/usage/a.html","component":"architecture","version":"goal"},
			"2":{"url":"/architecture/released/usage/a.html","component":"architecture","version":"released"},
			"3":{"url":"/architecture/released/usage/b.html","component":"architecture","version":"released"},
			"4":{"url":"/jam/released/usage/b.html","component":"jam","version":"released"}},
			"componentVersions":{"architecture/goal":{"prerelease":true},"architecture/released":{}}}})`,
	})
	m := Map{DocsSite: srv.URL + "/"}
	text := "usage/a.adoc and usage/b.adoc"
	got, _ := link(t, resolver(srv), m, text, at(text, KindPage, "usage/a.adoc"), at(text, KindPage, "usage/b.adoc"))
	if want := "[usage/a.adoc](" + srv.URL + "/architecture/released/usage/a.html) and usage/b.adoc"; got != want {
		t.Fatalf("got %q, want %q (a path in two books stays plain)", got, want)
	}
}

// testCatalog is a book site's catalog.json: architecture has a page in
// three versions, one moved to Markdown, one only in prereleases, and one
// that jam has too.
const testCatalog = `{"books": [
	{"name": "architecture", "title": "Architecture", "versions": [
		{"name": "released", "prerelease": false}, {"name": "next", "prerelease": true}, {"name": "goal", "prerelease": true}]},
	{"name": "jam", "title": "Jam", "versions": [{"name": "released", "prerelease": false}]}],
 "pages": [
	{"book": "architecture", "version": "goal", "path": "usage/jam/wake-on.md", "title": "Waking a session", "url": "/architecture/goal/usage/jam/wake-on.html"},
	{"book": "architecture", "version": "next", "path": "usage/jam/wake-on.md", "title": "Waking a session", "url": "/architecture/next/usage/jam/wake-on.html"},
	{"book": "architecture", "version": "released", "path": "usage/jam/wake-on.adoc", "title": "Waking a session", "url": "/architecture/released/usage/jam/wake-on.html"},
	{"book": "architecture", "version": "goal", "path": "usage/new.md", "title": "New", "url": "/architecture/goal/usage/new.html"},
	{"book": "architecture", "version": "next", "path": "usage/new.md", "title": "New", "url": "/architecture/next/usage/new.html"},
	{"book": "architecture", "version": "released", "path": "usage/b.md", "title": "B", "url": "/architecture/released/usage/b.html"},
	{"book": "jam", "version": "released", "path": "usage/b.md", "title": "B", "url": "/jam/released/usage/b.html"}]}`

func TestCatalogPages(t *testing.T) {
	f, srv := newFake(t, map[string]any{
		"GET /catalog.json":    testCatalog,
		"GET /search-index.js": `antoraSearch.initSearch(lunr, {"store":{"documents":{"1":{"url":"/architecture/released/usage/b.html","component":"architecture","version":"released"}}}})`,
	})
	m := Map{DocsSite: srv.URL + "/"}
	for _, c := range []struct{ key, want string }{
		{"usage/jam/wake-on.md", "/architecture/released/usage/jam/wake-on.html"}, // the first version that isn't a prerelease
		{"usage/jam/wake-on.adoc", "/architecture/released/usage/jam/wake-on.html"},
		{"usage/new.md", "/architecture/next/usage/new.html"}, // only in prereleases: the first
		{"usage/new.adoc", "/architecture/next/usage/new.html"},
		{"usage/b.md", ""},        // a path in two books
		{"usage/none.md", ""},     // in no book
		{"usage/jam/wake-on", ""}, // neither .md nor .adoc
	} {
		text := "see " + c.key
		got, _ := link(t, resolver(srv), m, text, at(text, KindPage, c.key))
		want := text
		if c.want != "" {
			want = "see [" + c.key + "](" + srv.URL + c.want + ")"
		}
		if got != want {
			t.Errorf("%s: got %q, want %q", c.key, got, want)
		}
	}
	if n := f.hit("GET /search-index.js"); n != 0 {
		t.Errorf("read the search index %d times, want 0 (the site has a catalog)", n)
	}
}

func TestCatalogFallsBackToSearchIndex(t *testing.T) {
	index := `antoraSearch.initSearch(lunr, {"store":{"documents":{"1":{"url":"/architecture/released/usage/a.html","component":"architecture","version":"released"}}}})`
	for name, routes := range map[string]map[string]any{
		"404":       {"GET /search-index.js": index},
		"200 HTML":  {"GET /catalog.json": "<!DOCTYPE html><html><body>Not found</body></html>", "GET /search-index.js": index},
		"200 other": {"GET /catalog.json": map[string]any{"name": "not a catalog"}, "GET /search-index.js": index},
	} {
		t.Run(name, func(t *testing.T) {
			_, srv := newFake(t, routes)
			m := Map{DocsSite: srv.URL}
			text := "usage/a.adoc and usage/a.md"
			got, _ := link(t, resolver(srv), m, text, at(text, KindPage, "usage/a.adoc"), at(text, KindPage, "usage/a.md"))
			if want := "[usage/a.adoc](" + srv.URL + "/architecture/released/usage/a.html) and usage/a.md"; got != want {
				t.Fatalf("got %q, want %q (only .adoc keys resolve in a search index)", got, want)
			}
		})
	}
}

func TestCatalogFailureIsNotCached(t *testing.T) {
	f, srv := newFake(t, map[string]any{
		"GET /catalog.json":    status(http.StatusServiceUnavailable),
		"GET /search-index.js": `antoraSearch.initSearch(lunr, {"store":{"documents":{"1":{"url":"/b/v/p.html","component":"b","version":"v"}}}})`,
	})
	m := Map{DocsSite: srv.URL}
	text := "p.adoc"
	r := resolver(srv)
	for range 2 {
		if got, _ := link(t, r, m, text, at(text, KindPage, "p.adoc")); got != text {
			t.Fatalf("got %q, want it plain", got)
		}
	}
	if n := f.hit("GET /catalog.json"); n != 2 {
		t.Errorf("asked the catalog %d times, want 2 (a 5xx isn't cached)", n)
	}
	if n := f.hit("GET /search-index.js"); n != 0 {
		t.Errorf("read the search index %d times, want 0 (a 5xx isn't a missing catalog)", n)
	}
}

func TestParse(t *testing.T) {
	refs, err := Parse("```json\n{\"references\": [{\"start\": 0, \"end\": 5, \"kind\": \"ticket\", \"key\": \"COV-1\"}, {\"start\": 6, \"end\": 7, \"kind\": \"wiki\", \"key\": \"x\"}]}\n```")
	if err != nil || len(refs) != 1 || refs[0] != (Ref{0, 5, KindTicket, "COV-1"}) {
		t.Fatalf("got %v %v", refs, err)
	}
	if refs, err := Parse(`{"references": []}`); err != nil || len(refs) != 0 {
		t.Fatalf("none: got %v %v", refs, err)
	}
	for _, a := range []string{"no", `{"refs": []}`, `{"references": "x"}`} {
		if _, err := Parse(a); !errors.Is(err, ErrAnswer) {
			t.Errorf("%q: got %v, want ErrAnswer", a, err)
		}
	}
}

func TestKindsFollowTheMap(t *testing.T) {
	if k := (Map{}).Kinds(); len(k) != 0 {
		t.Fatalf("an empty map: %v", k)
	}
	m := githubMap()
	m.DocsSite = "https://books"
	m.Session = func(string) (string, bool) { return "", false }
	k := m.Kinds()
	for _, kind := range []string{KindTicket, KindPR, KindCode, KindPage, KindSession} {
		if k[kind] == "" {
			t.Errorf("no %s in %v", kind, k)
		}
	}
	if in := Input(m, "hi"); !strings.Contains(in, `"text":"hi"`) {
		t.Fatalf("input %s", in)
	}
}
