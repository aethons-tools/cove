package signal

import (
	"sync"
	"time"
)

// Health tracks when a signal last arrived on each connection: a connection
// is healthy while that is within an interval (signal-hub.adoc#health). The
// Requisitioner and the PR watcher poll at their backstop interval while
// their connection is healthy, and no connection is healthy while the bus
// is down (WatchBus). It is safe for concurrent use.
type Health struct {
	now  func() time.Time
	mu   sync.Mutex
	last map[string]time.Time
	bus  func() BusStatus
}

// NewHealth returns an empty tracker; now is its clock (nil: time.Now).
func NewHealth(now func() time.Time) *Health {
	if now == nil {
		now = time.Now
	}
	return &Health{now: now, last: map[string]time.Time{}}
}

// WatchBus makes every connection unhealthy while status reports the bus
// down, so consumers of webhook signals fall back to their backstops then.
func (h *Health) WatchBus(status func() BusStatus) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.bus = status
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
// interval, and the bus isn't down.
func (h *Health) Healthy(connection string, interval time.Duration) bool {
	h.mu.Lock()
	bus := h.bus
	h.mu.Unlock()
	now := h.now()
	if bus != nil && bus().Down(now) {
		return false
	}
	t, ok := h.Last(connection)
	return ok && now.Sub(t) <= interval
}
