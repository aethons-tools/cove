package site

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/metafore/status"
)

// accessHeader is the Access service token's headers, as Jam sends them.
func accessHeader() http.Header {
	h := http.Header{}
	h.Set("CF-Access-Client-Id", "id.access")
	h.Set("CF-Access-Client-Secret", "s3cret")
	return h
}

// teamSite serves files as JSON when the request carries the Access
// headers, and Access's login page (HTML, 200) when it doesn't.
func teamSite(t *testing.T, files map[string]string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("CF-Access-Client-Id") != "id.access" || r.Header.Get("CF-Access-Client-Secret") != "s3cret" {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html>Sign in with Cloudflare Access</html>"))
			return
		}
		body, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

const mapJSON = `{"title":"Jam","districts":[{"id":"intercom","name":"Intercom & sessions","at":[0,0],"size":[4,3],"height":1.2,"outside":false,"teams":[],"pages":["arch/usage/jam/session-*"]}],"links":[["linear","dispatch"]]}`

const requestsJSON = `{"requests":{"COV-586":{"ready":false,"conflicts":[],"stale":[{"slot":"2","anchored":"sha256:a","actual":"sha256:b"}],"blockedBy":["COV-555"],"unanchored":[],"notAfter":[],"errors":0}}}`

const catalogJSON = `{"books":[{"name":"architecture","title":"Architecture","versions":[{"name":"released","prerelease":false},{"name":"next","prerelease":true}]}],
"pages":[
 {"book":"architecture","version":"released","path":"usage/jam/projects.md","label":"arch/usage/jam/projects","title":"Projects (released)","url":"/architecture/released/usage/jam/projects.html"},
 {"book":"architecture","version":"next","path":"usage/jam/projects.md","label":"arch/usage/jam/projects","title":"Projects","url":"/architecture/next/usage/jam/projects.html"},
 {"book":"help","version":"released","path":"concepts/spec-board.md","label":"ROOT/concepts/spec-board","title":"The spec board","url":"/help/released/concepts/spec-board.html"}]}`

func TestFetcherReadsTheThreeFiles(t *testing.T) {
	srv, _ := teamSite(t, map[string]string{"/map.json": mapJSON, "/requests.json": requestsJSON, "/catalog.json": catalogJSON})
	s := Site{URL: srv.URL + "/", Connection: "team-access", Header: accessHeader()}
	f := &Fetcher{}
	ctx := context.Background()

	m, err := f.Map(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	want := &status.Map{Title: "Jam", Districts: []status.District{{ID: "intercom", Name: "Intercom & sessions", At: []float64{0, 0}, Size: []float64{4, 3}, Height: 1.2,
		Teams: []string{}, Pages: []string{"arch/usage/jam/session-*"}}}, Links: [][]string{{"linear", "dispatch"}}}
	if !reflect.DeepEqual(m, want) {
		t.Errorf("map = %+v\nwant %+v", m, want)
	}

	reqs, err := f.Requests(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := reqs["COV-586"]; !ok || r.Ready || len(r.Stale) != 1 || r.Stale[0].Slot != "2" || !reflect.DeepEqual(r.BlockedBy, []string{"COV-555"}) {
		t.Errorf("requests = %+v", reqs)
	}

	pages, err := f.Pages(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	wantPages := map[string]PageRef{
		// The Next version wins over Released; a page with no Next version
		// keeps the one it has.
		"arch/usage/jam/projects":  {Title: "Projects", URL: srv.URL + "/architecture/next/usage/jam/projects.html"},
		"ROOT/concepts/spec-board": {Title: "The spec board", URL: srv.URL + "/help/released/concepts/spec-board.html"},
	}
	if !reflect.DeepEqual(pages, wantPages) {
		t.Errorf("pages = %+v\nwant %+v", pages, wantPages)
	}
}

// A file the site doesn't have, or a project with no team site, is nil with
// no error: the project has no map.
func TestFetcherMissing(t *testing.T) {
	srv, _ := teamSite(t, nil)
	f := &Fetcher{}
	ctx := context.Background()
	for name, s := range map[string]Site{
		"404":     {URL: srv.URL, Connection: "team-access", Header: accessHeader()},
		"no site": {},
	} {
		if m, err := f.Map(ctx, s); m != nil || err != nil {
			t.Errorf("%s: map = %v, %v; want nil, nil", name, m, err)
		}
		if r, err := f.Requests(ctx, s); r != nil || err != nil {
			t.Errorf("%s: requests = %v, %v; want nil, nil", name, r, err)
		}
		if p, err := f.Pages(ctx, s); p != nil || err != nil {
			t.Errorf("%s: pages = %v, %v; want nil, nil", name, p, err)
		}
	}
}

// A 401, a 403, or a 200 that isn't JSON (Access's login page) is Access
// refusing the token: an error naming the connection, never a missing map.
func TestFetcherAccessRefused(t *testing.T) {
	login, _ := teamSite(t, map[string]string{"/map.json": mapJSON})
	for _, code := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }))
		defer srv.Close()
		_, err := (&Fetcher{}).Map(context.Background(), Site{URL: srv.URL, Connection: "team-access", Header: accessHeader()})
		if !errors.Is(err, ErrAccessRefused) || err.Error() != "Cloudflare Access refused connection team-access's token" {
			t.Errorf("HTTP %d: err = %v", code, err)
		}
	}
	_, err := (&Fetcher{}).Map(context.Background(), Site{URL: login.URL, Connection: "team-access"}) // no token: the login page
	if !errors.Is(err, ErrAccessRefused) {
		t.Errorf("login page: err = %v, want ErrAccessRefused", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusInternalServerError) }))
	defer srv.Close()
	if _, err := (&Fetcher{}).Map(context.Background(), Site{URL: srv.URL, Connection: "team-access"}); err == nil || errors.Is(err, ErrAccessRefused) {
		t.Errorf("HTTP 500: err = %v, want a plain error", err)
	}
}

// The Access headers go to the team site's host only: a redirect to another
// host carries none of them, and one on the same host keeps them.
func TestFetcherHeadersStayOnTheSitesHost(t *testing.T) {
	var leaked atomic.Value
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked.Store(r.Header.Get("CF-Access-Client-Id") + r.Header.Get("CF-Access-Client-Secret"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(mapJSON))
	}))
	defer other.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/map.json": // same host
			http.Redirect(w, r, "/moved/map.json", http.StatusFound)
		case "/moved/map.json":
			if r.Header.Get("CF-Access-Client-Id") == "" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			http.Redirect(w, r, other.URL+"/map.json", http.StatusFound)
		}
	}))
	defer redirect.Close()
	m, err := (&Fetcher{}).Map(context.Background(), Site{URL: redirect.URL, Connection: "team-access", Header: accessHeader()})
	if err != nil || m == nil {
		t.Fatalf("map = %v, %v", m, err)
	}
	if v, _ := leaked.Load().(string); v != "" {
		t.Errorf("the other host got the Access headers: %q", v)
	}
}

// Each answer, a failure included, is reused for CacheTTL.
func TestFetcherCaches(t *testing.T) {
	var hits atomic.Int32
	var fail atomic.Bool
	fail.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if fail.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(mapJSON))
	}))
	defer srv.Close()
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	f := &Fetcher{Now: func() time.Time { return now }}
	s := Site{URL: srv.URL, Connection: "team-access"}
	for range 2 {
		if _, err := f.Map(context.Background(), s); err == nil {
			t.Fatal("want the failure")
		}
	}
	if hits.Load() != 1 {
		t.Errorf("hits = %d, want the failure cached", hits.Load())
	}
	fail.Store(false)
	now = now.Add(CacheTTL)
	for range 2 {
		if m, err := f.Map(context.Background(), s); err != nil || m == nil {
			t.Fatalf("map = %v, %v", m, err)
		}
	}
	if hits.Load() != 2 {
		t.Errorf("hits = %d, want one fetch after the TTL", hits.Load())
	}
}

// A body that isn't the file's shape is an error, not a missing file.
func TestFetcherBadJSON(t *testing.T) {
	srv, _ := teamSite(t, map[string]string{"/map.json": `[1,2]`})
	_, err := (&Fetcher{}).Map(context.Background(), Site{URL: srv.URL, Connection: "team-access", Header: accessHeader()})
	if err == nil || !strings.Contains(err.Error(), "map.json") {
		t.Errorf("err = %v, want one naming map.json", err)
	}
}

// Concurrent loads on a cold cache share one fetch.
func TestFetcherSharesAColdFetch(t *testing.T) {
	release := make(chan struct{})
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(mapJSON))
	}))
	defer srv.Close()
	f := &Fetcher{}
	s := Site{URL: srv.URL, Connection: "team-access"}
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for range 20 {
		wg.Go(func() {
			m, err := f.Map(context.Background(), s)
			if err == nil && m == nil {
				err = errors.New("no map")
			}
			errs <- err
		})
	}
	for hits.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond) // let the others reach the flight
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("Map: %v", err)
		}
	}
	if hits.Load() != 1 {
		t.Errorf("hits = %d, want 1 for 20 concurrent loads", hits.Load())
	}
}

// A file over maxBody is a clear error, not a truncated parse.
func TestFetcherTooLarge(t *testing.T) {
	srv, _ := teamSite(t, map[string]string{"/map.json": `{"title":"` + strings.Repeat("x", maxBody) + `"}`})
	_, err := (&Fetcher{}).Map(context.Background(), Site{URL: srv.URL, Connection: "team-access", Header: accessHeader()})
	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("err = %v, want map.json too large", err)
	}
}
