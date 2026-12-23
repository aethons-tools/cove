package tracker

import (
	"bytes"
	"net/http"
	"strconv"
	"time"
)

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
