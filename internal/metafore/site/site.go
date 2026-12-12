// Package site reads the files the book build publishes on a project's team
// site for the status view: map.json, requests.json and catalog.json
// (metafore/books/architecture/usage/jam/status-view.md). The team site is
// behind Cloudflare Access, so each request carries the Access service
// token's headers, to the site's host only.
package site

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/aethons-tools/cove/internal/metafore/status"
)

// CacheTTL is how long a file's answer, a failure included, is reused, so
// the app's refetches on `changed` events don't each reach the team site.
const CacheTTL = 60 * time.Second

// maxBody bounds a file read: a larger file is an error.
const maxBody = 16 << 20

// ErrAccessRefused is Cloudflare Access refusing the service token: a 401,
// a 403, or a 200 that isn't JSON (Access's login page).
var ErrAccessRefused = errors.New("Cloudflare Access refused the token")

// Site is a project's team site: its base URL, the name of the
// cloudflare-access connection whose token reads it, and that token as the
// headers to send (CF-Access-Client-Id and CF-Access-Client-Secret). An
// empty URL is a project with no team site.
type Site struct {
	URL, Connection string
	Header          http.Header
}

// ConnectionError is a team site's connection that can't give its token:
// its credential isn't demanded, can't be resolved, or isn't
// <client id>:<client secret>.
type ConnectionError struct {
	Connection string
	Err        error
}

func (e *ConnectionError) Error() string { return "connection " + e.Connection + ": " + e.Err.Error() }
func (e *ConnectionError) Unwrap() error { return e.Err }

// refusedError is ErrAccessRefused for one connection's token.
type refusedError struct{ connection string }

func (e refusedError) Error() string {
	return "Cloudflare Access refused connection " + e.connection + "'s token"
}
func (e refusedError) Is(target error) bool { return target == ErrAccessRefused }

// PageRef is a book page as the team site's catalog.json lists it.
type PageRef struct {
	Title string
	URL   string // absolute: the site's URL joined with the page's
}

// Fetcher fetches and caches the team site's files. The zero value is
// ready to use.
type Fetcher struct {
	HTTP *http.Client     // nil = http.DefaultClient
	Now  func() time.Time // nil = time.Now

	mu     sync.Mutex
	cache  map[string]entry
	flight singleflight.Group // by cache key
}

type entry struct {
	val any
	err error
	at  time.Time
}

// Map is the site's map.json; nil, nil when the site has none or s has no
// URL.
func (f *Fetcher) Map(ctx context.Context, s Site) (*status.Map, error) {
	return fetch(ctx, f, s, "map.json", func(raw []byte) (*status.Map, error) {
		var m status.Map
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, err
		}
		return &m, nil
	})
}

// Requests is the site's requests.json, by request id; nil, nil when the
// site has none or s has no URL.
func (f *Fetcher) Requests(ctx context.Context, s Site) (map[string]status.Request, error) {
	return fetch(ctx, f, s, "requests.json", func(raw []byte) (map[string]status.Request, error) {
		var r status.Requests
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		if r.Requests == nil {
			r.Requests = map[string]status.Request{}
		}
		return r.Requests, nil
	})
}

// catalog is the part of catalog.json the status view reads: each page's
// label, title and site-relative URL.
type catalog struct {
	Pages []struct {
		Version string `json:"version"`
		Label   string `json:"label"`
		Title   string `json:"title"`
		URL     string `json:"url"`
	} `json:"pages"`
}

// nextVersion is the version a page links to: the books as they stand on
// main.
const nextVersion = "next"

// Pages is the site's catalog.json as page label → page, the Next version
// of each page, else the first version the catalog lists; nil, nil when the
// site has none or s has no URL.
func (f *Fetcher) Pages(ctx context.Context, s Site) (map[string]PageRef, error) {
	base := strings.TrimRight(s.URL, "/")
	return fetch(ctx, f, s, "catalog.json", func(raw []byte) (map[string]PageRef, error) {
		var c catalog
		if err := json.Unmarshal(raw, &c); err != nil {
			return nil, err
		}
		out := map[string]PageRef{}
		next := map[string]bool{}
		for _, p := range c.Pages {
			if p.Label == "" || next[p.Label] {
				continue
			}
			if _, ok := out[p.Label]; ok && p.Version != nextVersion {
				continue
			}
			out[p.Label] = PageRef{Title: p.Title, URL: base + p.URL}
			next[p.Label] = p.Version == nextVersion
		}
		return out, nil
	})
}

// fetchTimeout bounds one fetch of a file, which runs on after the viewer
// that started it goes away, for the others waiting on it.
const fetchTimeout = 30 * time.Second

// fetch is file from s, decoded by parse, from f's cache when fresh. On a
// miss, one fetch of the file runs at a time: concurrent callers wait for it
// and share its answer.
func fetch[T any](ctx context.Context, f *Fetcher, s Site, file string, parse func([]byte) (T, error)) (T, error) {
	var zero T
	if s.URL == "" {
		return zero, nil
	}
	key := s.Connection + " " + strings.TrimRight(s.URL, "/") + "/" + file
	f.mu.Lock()
	if e, ok := f.cache[key]; ok && f.now().Sub(e.at) < CacheTTL {
		f.mu.Unlock()
		v, _ := e.val.(T)
		return v, e.err
	}
	f.mu.Unlock()

	ch := f.flight.DoChan(key, func() (any, error) {
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), fetchTimeout)
		defer cancel()
		now := f.now()
		var v T
		raw, err := f.get(fctx, s, file)
		if err == nil && raw != nil {
			if v, err = parse(raw); err != nil {
				err = fmt.Errorf("%s: %w", file, err)
			}
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.cache == nil {
			f.cache = map[string]entry{}
		}
		for k, e := range f.cache { // drop what has expired
			if now.Sub(e.at) >= CacheTTL {
				delete(f.cache, k)
			}
		}
		f.cache[key] = entry{val: v, err: err, at: now}
		return v, err
	})
	select {
	case r := <-ch:
		v, _ := r.Val.(T)
		return v, r.Err
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}

// get GETs file under s's URL with s's headers: its body, nil when the
// site answers 404.
func (f *Fetcher) get(ctx context.Context, s Site, file string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(s.URL, "/")+"/"+file, nil)
	if err != nil {
		return nil, err
	}
	for k, vs := range s.Header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	req.Header.Set("Accept", "application/json")
	resp, err := f.client(s, req.URL.Host).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	refused := refusedError{s.Connection}
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, nil
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, refused
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("%s: HTTP %d", file, resp.StatusCode)
	case !isJSON(resp.Header.Get("Content-Type")):
		return nil, refused
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err == nil && len(raw) > maxBody {
		return nil, fmt.Errorf("%s: larger than %d MiB", file, maxBody>>20)
	}
	return raw, err
}

// client is f's client, made to drop s's headers on a redirect away from
// host.
func (f *Fetcher) client(s Site, host string) *http.Client {
	c := *http.DefaultClient
	if f.HTTP != nil {
		c = *f.HTTP
	}
	next := c.CheckRedirect
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Host != host {
			for k := range s.Header {
				req.Header.Del(k)
			}
		}
		if next != nil {
			return next(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &c
}

// isJSON reports whether a Content-Type is JSON.
func isJSON(ct string) bool {
	mt, _, err := mime.ParseMediaType(ct)
	return err == nil && (mt == "application/json" || strings.HasSuffix(mt, "+json"))
}

func (f *Fetcher) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now()
}
