package tracker

import (
	"errors"
	"net/http"
	"testing"
	"time"
)

// Final fix 5: Retry-After: 0 is clamped to a second — never an immediate
// (busy) retry.
func TestRateLimitRetryAfterZeroClamped(t *testing.T) {
	h := http.Header{"Retry-After": {"0"}}
	var rl *RateLimitError
	if err := GitHubRateLimit(http.StatusTooManyRequests, h, nil, time.Now()); !errors.As(err, &rl) || rl.RetryAfter != time.Second {
		t.Fatalf("GitHubRateLimit(Retry-After: 0) = %v; want RetryAfter 1s", err)
	}
}
