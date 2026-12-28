package codehost

import (
	"bytes"
	"net/http"
	"strconv"
	"time"
)

// The code hosts, as a RateLimitError names them.
const (
	KindGitHub = "github"
	KindGitLab = "gitlab"
)

// RateLimitError is a service's refusal to answer until RetryAfter has
// passed. Callers back off rather than retry at once.
type RateLimitError struct {
	Service    string
	RetryAfter time.Duration
}

func (e *RateLimitError) Error() string {
	return e.Service + ": rate limited; retry after " + e.RetryAfter.String()
}

// GitHubRateLimit reads a GitHub rate-limit refusal: a 403 or 429 with Retry-After
// (at least a second: Retry-After: 0 is not a busy retry), or with
// X-RateLimit-Remaining: 0 (wait until X-RateLimit-Reset), a 403
// whose body names a secondary rate limit, or any 429 (both: wait a
// minute). Any other 403 is a permissions error: nil.
func GitHubRateLimit(code int, h http.Header, body []byte, now time.Time) error {
	if code != http.StatusForbidden && code != http.StatusTooManyRequests {
		return nil
	}
	if s, err := strconv.Atoi(h.Get("Retry-After")); err == nil && s >= 0 {
		return &RateLimitError{Service: KindGitHub, RetryAfter: max(time.Duration(s)*time.Second, time.Second)}
	}
	if h.Get("X-RateLimit-Remaining") == "0" {
		if reset, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			return &RateLimitError{Service: KindGitHub, RetryAfter: max(time.Unix(reset, 0).Sub(now), time.Second)}
		}
	}
	if code == http.StatusTooManyRequests || bytes.Contains(bytes.ToLower(body), []byte("secondary rate limit")) {
		return &RateLimitError{Service: KindGitHub, RetryAfter: time.Minute}
	}
	return nil
}

// GitLabRateLimit reads a GitLab rate-limit refusal: a 429, or any other error
// status with RateLimit-Remaining: 0. The wait is Retry-After (at least a
// second), else until RateLimit-Reset (a Unix time), else a minute for a
// 429. A success is never one, nor an error without the headers.
func GitLabRateLimit(code int, h http.Header, now time.Time) error {
	if code < http.StatusBadRequest {
		return nil
	}
	exhausted := h.Get("RateLimit-Remaining") == "0"
	if code != http.StatusTooManyRequests && !exhausted {
		return nil
	}
	if s, err := strconv.Atoi(h.Get("Retry-After")); err == nil && s >= 0 {
		return &RateLimitError{Service: KindGitLab, RetryAfter: max(time.Duration(s)*time.Second, time.Second)}
	}
	if reset, err := strconv.ParseInt(h.Get("RateLimit-Reset"), 10, 64); err == nil {
		return &RateLimitError{Service: KindGitLab, RetryAfter: max(time.Unix(reset, 0).Sub(now), time.Second)}
	}
	if code == http.StatusTooManyRequests {
		return &RateLimitError{Service: KindGitLab, RetryAfter: time.Minute}
	}
	return nil
}
