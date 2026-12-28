package codehost

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Priority orders a connection's callers when a rate limit lifts (the
// architecture book's pr-watcher.md and tracker-adapters.md): pushes first,
// then import, then the PR watcher, then the relay, then the books' reads.
type Priority int

const (
	PriorityPush      Priority = iota // the outbox's pushes
	PriorityImport                    // Changes, the resync, and a raise's read of comments
	PriorityPRWatcher                 // the PR watcher's reads
	PriorityRelay                     // the comment relay's reads and posts
	PriorityBooks                     // the books' reads of a repos: entry (import and merge checks)
	numPriorities
)

// Gate is a connection's rate-limit gate, shared by every caller on the
// connection. A *RateLimitError from any call closes it until its RetryAfter
// has passed, and stops every call on the connection until then. When it
// lifts, the callers that waited go in Priority order: a class goes once no
// caller of a higher one is waiting or still running.
type Gate struct {
	now func() time.Time

	mu      sync.Mutex
	until   time.Time
	waiting [numPriorities]int // callers queued by a rate limit, until their call returns
	changed chan struct{}      // closed and replaced on every change
}

// NewGate returns an open gate.
func NewGate() *Gate { return &Gate{now: time.Now, changed: make(chan struct{})} }

// Until is when the current rate limit lifts; zero or past when there is none.
func (g *Gate) Until() time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.until
}

// Do runs call once the gate lets a caller of priority p through, and
// closes the gate when call returns a *RateLimitError. It returns call's
// error, or ctx's when ctx ends first.
func (g *Gate) Do(ctx context.Context, p Priority, call func(context.Context) error) error {
	queued := false
	g.mu.Lock()
	for {
		wait := g.until.Sub(g.now())
		if wait <= 0 && !g.higherWaiting(p) {
			break
		}
		if !queued {
			queued = true
			g.waiting[p]++
		}
		changed := g.changed
		g.mu.Unlock()
		var timer *time.Timer
		var lifted <-chan time.Time
		if wait > 0 {
			timer = time.NewTimer(wait)
			lifted = timer.C
		}
		select {
		case <-ctx.Done():
		case <-changed:
		case <-lifted:
		}
		if timer != nil {
			timer.Stop()
		}
		g.mu.Lock()
		if ctx.Err() != nil {
			g.waiting[p]--
			g.broadcast()
			g.mu.Unlock()
			return ctx.Err()
		}
	}
	g.mu.Unlock()
	return g.run(ctx, p, queued, call)
}

// TryDo is Do for a caller that doesn't wait: while the gate is closed, or
// a caller of a priority above p is queued for it to lift, it returns a
// *RateLimitError for the time left (at least a second) without running
// call.
func (g *Gate) TryDo(ctx context.Context, p Priority, service string, call func(context.Context) error) error {
	g.mu.Lock()
	if wait := g.until.Sub(g.now()); wait > 0 || g.higherWaiting(p) {
		g.mu.Unlock()
		return &RateLimitError{Service: service, RetryAfter: max(wait, time.Second)}
	}
	g.mu.Unlock()
	return g.run(ctx, p, false, call)
}

// run runs call for a caller the gate let through, and closes the gate when
// call returns a *RateLimitError.
func (g *Gate) run(ctx context.Context, p Priority, queued bool, call func(context.Context) error) error {
	var err error
	defer func() { // even when call panics, so a queued caller never holds back the others for good
		g.mu.Lock()
		defer g.mu.Unlock()
		if queued {
			g.waiting[p]--
		}
		if rl, ok := errors.AsType[*RateLimitError](err); ok {
			if until := g.now().Add(rl.RetryAfter); until.After(g.until) {
				g.until = until
			}
		}
		g.broadcast()
	}()
	err = call(ctx)
	return err
}

// higherWaiting reports whether a caller of a priority above p is queued.
// The caller holds g.mu.
func (g *Gate) higherWaiting(p Priority) bool {
	for q := range p {
		if g.waiting[q] > 0 {
			return true
		}
	}
	return false
}

// broadcast wakes every waiting caller to look again. The caller holds g.mu.
func (g *Gate) broadcast() {
	close(g.changed)
	g.changed = make(chan struct{})
}

// Gates holds each connection's gate, so every caller on a connection
// shares one.
type Gates struct {
	mu    sync.Mutex
	gates map[string]*Gate
}

// For returns connection's gate, making it on first use.
func (gs *Gates) For(connection string) *Gate {
	gs.mu.Lock()
	defer gs.mu.Unlock()
	if gs.gates == nil {
		gs.gates = map[string]*Gate{}
	}
	g, ok := gs.gates[connection]
	if !ok {
		g = NewGate()
		gs.gates[connection] = g
	}
	return g
}
