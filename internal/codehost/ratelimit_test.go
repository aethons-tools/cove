package codehost

import (
	"errors"
	"net/http"
	"strconv"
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

func TestGitLabRateLimit(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	reset := strconv.FormatInt(now.Add(90*time.Second).Unix(), 10)
	for name, tc := range map[string]struct {
		code int
		h    map[string]string
		want time.Duration // 0: not a rate limit
	}{
		"429 retry-after":          {429, map[string]string{"Retry-After": "30"}, 30 * time.Second},
		"429 retry-after 0":        {429, map[string]string{"Retry-After": "0"}, time.Second},
		"429 reset":                {429, map[string]string{"RateLimit-Remaining": "0", "RateLimit-Reset": reset}, 90 * time.Second},
		"429 bare":                 {429, nil, time.Minute},
		"403 exhausted with reset": {403, map[string]string{"RateLimit-Remaining": "0", "RateLimit-Reset": reset}, 90 * time.Second},
		"403 exhausted no reset":   {403, map[string]string{"RateLimit-Remaining": "0"}, 0},
		"403 plain":                {403, nil, 0},
		"200 exhausted":            {200, map[string]string{"RateLimit-Remaining": "0", "RateLimit-Reset": reset}, 0},
		"reset passed":             {429, map[string]string{"RateLimit-Reset": strconv.FormatInt(now.Add(-time.Hour).Unix(), 10)}, time.Second},
	} {
		h := http.Header{}
		for k, v := range tc.h {
			h.Set(k, v)
		}
		err := GitLabRateLimit(tc.code, h, now)
		rl, _ := err.(*RateLimitError)
		switch {
		case tc.want == 0 && err != nil:
			t.Errorf("%s: GitLabRateLimit = %v; want nil", name, err)
		case tc.want != 0 && (rl == nil || rl.RetryAfter != tc.want || rl.Service != KindGitLab):
			t.Errorf("%s: GitLabRateLimit = %v; want gitlab, retry after %v", name, err, tc.want)
		}
	}
}
