package signal

import (
	"sync"
	"time"
)

// Health tracks when a signal last arrived on each connection: a connection
// is healthy while that is within an interval (signal-hub.adoc#health). The
// Requisitioner and the PR watcher poll at their backstop interval while
// their connection is healthy. It is safe for concurrent use.
type Health struct {
	now  func() time.Time
	mu   sync.Mutex
	last map[string]time.Time
}

// NewHealth returns an empty tracker; now is its clock (nil: time.Now).
func NewHealth(now func() time.Time) *Health {
	if now == nil {
		now = time.Now
	}
	return &Health{now: now, last: map[string]time.Time{}}
}

// Observe records that s arrived now on its connection. A signal without a
// connection records nothing.
func (h *Health) Observe(s Signal) {
	if s.Connection == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.last[s.Connection] = h.now()
}

// Last is when a signal last arrived on connection, and false when none
// has.
func (h *Health) Last(connection string) (time.Time, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, ok := h.last[connection]
	return t, ok
}

// Healthy reports whether a signal arrived on connection within the last
// interval.
func (h *Health) Healthy(connection string, interval time.Duration) bool {
	t, ok := h.Last(connection)
	return ok && h.now().Sub(t) <= interval
}
