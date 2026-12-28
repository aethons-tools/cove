// Package codehosttest holds hermetic httptest fakes of the GitHub REST and
// GitLab REST v4 APIs: enough of each for Jam's code host clients
// (internal/codehost) and the PR watcher.
// Tests only.
package codehosttest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
)

// Token is the credential every fake accepts.
const Token = "codehosttest-token"

// api is the GitHub API root the client is hardwired to.
const api = "https://api.github.com"

// Rewrite is an *http.Client that sends every request to srv, whatever its
// URL's host — so a client with a fixed API root reaches the fake. The
// client resolves redirects and Link URLs against the real host first, and
// this transport rewrites them in turn.
func Rewrite(srv *httptest.Server) *http.Client {
	u, _ := url.Parse(srv.URL)
	return &http.Client{Transport: rewrite{u}}
}

type rewrite struct{ to *url.URL }

func (r rewrite) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host, req.Host = r.to.Scheme, r.to.Host, r.to.Host
	return http.DefaultTransport.RoundTrip(req)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// trimStatus is a GitHub status label's role ("status:in-review" → "in-review").
func trimStatus(label string) (string, bool) { return strings.CutPrefix(label, "status:") }
