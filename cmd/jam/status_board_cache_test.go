package main

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/metafore/site"
	"github.com/aethons-tools/cove/internal/tracker"
)

// countingBoard is a BoardLister that counts its calls, answers err, and
// waits for release (when set) before answering.
type countingBoard struct {
	calls   atomic.Int32
	err     error
	release chan struct{}
}

func (b *countingBoard) ListBoard(ctx context.Context, _ time.Time) ([]tracker.BoardIssue, error) {
	b.calls.Add(1)
	if b.release != nil {
		select {
		case <-b.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if b.err != nil {
		return nil, b.err
	}
	return []tracker.BoardIssue{{}}, nil
}

// boardClock is a settable clock for boardCache.Now.
type boardClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *boardClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *boardClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

const boardDoneWindow = 48 * time.Hour

// TestBoardCacheReusesAnswer: two status requests for one project within
// site.CacheTTL make one ListBoard call, even across a rounding boundary of
// the done window; a later one lists again.
func TestBoardCacheReusesAnswer(t *testing.T) {
	clock := &boardClock{t: time.Date(2026, 12, 13, 10, 0, 50, 0, time.UTC)}
	c := &boardCache{Now: clock.now}
	inner := &countingBoard{}
	ctx := context.Background()

	if issues, err := c.lister("p1", inner).ListBoard(ctx, clock.now().Add(-boardDoneWindow)); err != nil || len(issues) != 1 {
		t.Fatalf("first ListBoard = %v, %v; want one issue", issues, err)
	}
	clock.add(20 * time.Second) // into the next minute
	if issues, err := c.lister("p1", inner).ListBoard(ctx, clock.now().Add(-boardDoneWindow)); err != nil || len(issues) != 1 {
		t.Fatalf("second ListBoard = %v, %v; want one issue", issues, err)
	}
	if n := inner.calls.Load(); n != 1 {
		t.Fatalf("ListBoard calls = %d within %v; want 1", n, site.CacheTTL)
	}

	if _, err := c.lister("p2", inner).ListBoard(ctx, clock.now().Add(-boardDoneWindow)); err != nil {
		t.Fatal(err)
	}
	if n := inner.calls.Load(); n != 2 {
		t.Fatalf("ListBoard calls = %d after another project's; want 2", n)
	}

	clock.add(site.CacheTTL)
	if _, err := c.lister("p1", inner).ListBoard(ctx, clock.now().Add(-boardDoneWindow)); err != nil {
		t.Fatal(err)
	}
	if n := inner.calls.Load(); n != 3 {
		t.Fatalf("ListBoard calls = %d after %v; want 3", n, site.CacheTTL)
	}
}

// TestBoardCacheSharesMiss: concurrent misses share one ListBoard call,
// which runs on for the others when the caller that started it goes away.
func TestBoardCacheSharesMiss(t *testing.T) {
	clock := &boardClock{t: time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)}
	c := &boardCache{Now: clock.now}
	inner := &countingBoard{release: make(chan struct{})}
	since := clock.now().Add(-boardDoneWindow)

	first, cancel := context.WithCancel(context.Background())
	firstErr := make(chan error, 1)
	go func() { _, err := c.lister("p", inner).ListBoard(first, since); firstErr <- err }()
	for inner.calls.Load() == 0 {
		time.Sleep(time.Millisecond)
	}

	const others = 5
	var wg sync.WaitGroup
	errs := make([]error, others)
	for i := range others {
		wg.Go(func() { _, errs[i] = c.lister("p", inner).ListBoard(context.Background(), since) })
	}
	cancel() // the caller that started the call goes away
	if err := <-firstErr; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled caller's err = %v; want context.Canceled", err)
	}
	time.Sleep(10 * time.Millisecond) // the others are waiting on the call
	close(inner.release)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("caller %d err = %v; want the shared answer", i, err)
		}
	}
	if n := inner.calls.Load(); n != 1 {
		t.Fatalf("ListBoard calls = %d for concurrent misses; want 1", n)
	}
}

// TestBoardCacheReusesFailure: a failure is reused for site.CacheTTL.
func TestBoardCacheReusesFailure(t *testing.T) {
	clock := &boardClock{t: time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)}
	c := &boardCache{Now: clock.now}
	boom := errors.New("rate limited")
	inner := &countingBoard{err: boom}
	ctx := context.Background()

	for range 2 {
		if _, err := c.lister("p", inner).ListBoard(ctx, clock.now().Add(-boardDoneWindow)); !errors.Is(err, boom) {
			t.Fatalf("ListBoard err = %v; want %v", err, boom)
		}
		clock.add(site.CacheTTL - time.Second)
	}
	if n := inner.calls.Load(); n != 1 {
		t.Fatalf("ListBoard calls = %d within %v of a failure; want 1", n, site.CacheTTL)
	}
	clock.add(time.Second)
	inner.err = nil
	if _, err := c.lister("p", inner).ListBoard(ctx, clock.now().Add(-boardDoneWindow)); err != nil {
		t.Fatalf("ListBoard after %v err = %v; want a fresh answer", site.CacheTTL, err)
	}
	if n := inner.calls.Load(); n != 2 {
		t.Fatalf("ListBoard calls = %d; want 2", n)
	}
}
