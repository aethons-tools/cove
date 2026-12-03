package signal

import (
	"testing"
	"time"
)

func TestHealth(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	h := NewHealth(func() time.Time { return now })
	if h.Healthy("gh-acme", 10*time.Minute) {
		t.Error("healthy before any signal")
	}
	if _, ok := h.Last("gh-acme"); ok {
		t.Error("Last set before any signal")
	}
	h.Observe(prSignal())
	h.Observe(boardSignal("b:1")) // no connection: nothing recorded
	if last, ok := h.Last("gh-acme"); !ok || !last.Equal(now) {
		t.Errorf("Last = %v, %v", last, ok)
	}
	now = now.Add(10 * time.Minute)
	if !h.Healthy("gh-acme", 10*time.Minute) {
		t.Error("unhealthy at exactly the interval")
	}
	now = now.Add(time.Second)
	if h.Healthy("gh-acme", 10*time.Minute) {
		t.Error("healthy past the interval")
	}
	if h.Healthy("", time.Hour) {
		t.Error("the empty connection is healthy")
	}
}
