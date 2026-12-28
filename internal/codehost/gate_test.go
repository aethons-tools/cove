package codehost

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func limited(d time.Duration) func(context.Context) error {
	return func(context.Context) error { return &RateLimitError{Service: "linear", RetryAfter: d} }
}

// A rate limit stops every call on the connection until its RetryAfter has
// passed, and Do returns the call's error.
func TestGateHoldsCallsUntilTheLimitLifts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := NewGate()
		start := time.Now()
		if err := g.Do(t.Context(), PriorityImport, limited(time.Minute)); !errors.As(err, new(*RateLimitError)) {
			t.Fatalf("Do = %v, want the rate limit", err)
		}
		if got := g.Until(); !got.Equal(start.Add(time.Minute)) {
			t.Fatalf("Until = %v, want %v", got, start.Add(time.Minute))
		}
		var ranAt time.Time
		if err := g.Do(t.Context(), PriorityPush, func(context.Context) error { ranAt = time.Now(); return nil }); err != nil {
			t.Fatal(err)
		}
		if ranAt.Sub(start) != time.Minute {
			t.Fatalf("the next call ran after %v, want 1m", ranAt.Sub(start))
		}
	})
}

// A shorter limit never shortens a longer one already in force.
func TestGateKeepsTheLongerLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := NewGate()
		start := time.Now()
		_ = g.Do(t.Context(), PriorityImport, limited(time.Hour))
		g.mu.Lock()
		g.until = time.Time{} // let one more call through, as a call already in flight would be
		g.mu.Unlock()
		_ = g.Do(t.Context(), PriorityImport, limited(time.Hour))
		_ = g.Do(t.Context(), PriorityImport, limited(time.Second))
		if got := g.Until(); got.Sub(start) < time.Hour {
			t.Fatalf("Until = %v after start, want at least 1h", got.Sub(start))
		}
	})
}

// When a limit lifts, pushes go first, then import, then the PR watcher,
// then the relay: a class waits until the classes above it have finished.
func TestGateLiftsInPriorityOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := NewGate()
		_ = g.Do(t.Context(), PriorityImport, limited(time.Minute))
		var mu sync.Mutex
		var order []Priority
		var wg sync.WaitGroup
		for _, p := range []Priority{PriorityRelay, PriorityPRWatcher, PriorityImport, PriorityPush} {
			wg.Go(func() {
				_ = g.Do(t.Context(), p, func(context.Context) error {
					time.Sleep(time.Second) // still running when the next class looks
					mu.Lock()
					order = append(order, p)
					mu.Unlock()
					return nil
				})
			})
			synctest.Wait()
		}
		wg.Wait()
		want := []Priority{PriorityPush, PriorityImport, PriorityPRWatcher, PriorityRelay}
		if !slices.Equal(order, want) {
			t.Fatalf("order = %v, want %v", order, want)
		}
	})
}

// A caller whose context ends while it waits gets the context's error, and
// no longer holds back the classes below it.
func TestGateWaitEndsWithTheContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := NewGate()
		_ = g.Do(t.Context(), PriorityImport, limited(time.Hour))
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		ran := false
		if err := g.Do(ctx, PriorityPush, func(context.Context) error { ran = true; return nil }); !errors.Is(err, context.DeadlineExceeded) || ran {
			t.Fatalf("Do = %v (ran %v), want the deadline and no call", err, ran)
		}
		if g.higherWaiting(PriorityRelay) {
			t.Fatal("the abandoned push still counts as waiting")
		}
	})
}

// A call that panics still lets the classes below it through.
func TestGateSurvivesAPanickingCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := NewGate()
		_ = g.Do(t.Context(), PriorityImport, limited(time.Minute))
		func() {
			defer func() { _ = recover() }()
			_ = g.Do(t.Context(), PriorityPush, func(context.Context) error { panic("boom") })
		}()
		ran := false
		if err := g.Do(t.Context(), PriorityRelay, func(context.Context) error { ran = true; return nil }); err != nil || !ran {
			t.Fatalf("Do after a panic = %v (ran %v)", err, ran)
		}
	})
}

// Every caller on a connection shares its gate.
func TestGatesShareOnePerConnection(t *testing.T) {
	var gs Gates
	if a, b := gs.For("linear"), gs.For("linear"); a != b {
		t.Fatal("two gates for one connection")
	}
	if gs.For("linear") == gs.For("github") {
		t.Fatal("two connections share a gate")
	}
}

// TryDo doesn't wait: while the gate is closed, or a higher class is queued
// for it to lift, it answers a rate limit for the time left without
// calling; once open, it calls, and a limit it meets closes the gate.
func TestGateTryDoDoesNotWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := NewGate()
		_ = g.Do(t.Context(), PriorityImport, limited(time.Hour))
		ran := false
		try := func() error {
			return g.TryDo(t.Context(), PriorityBooks, KindGitHub, func(context.Context) error { ran = true; return nil })
		}
		if rl, ok := errors.AsType[*RateLimitError](try()); !ok || rl.RetryAfter != time.Hour || ran {
			t.Fatalf("TryDo on a closed gate = %v (ran %v), want a RateLimitError of 1h and no call", rl, ran)
		}

		go func() {
			_ = g.Do(t.Context(), PriorityPush, func(context.Context) error { time.Sleep(time.Minute); return nil })
		}()
		synctest.Wait()
		time.Sleep(time.Hour) // the limit lifts; the queued push is still running
		synctest.Wait()
		if rl, ok := errors.AsType[*RateLimitError](try()); !ok || rl.RetryAfter != time.Second || ran {
			t.Fatalf("TryDo behind a queued push = %v (ran %v), want a RateLimitError of 1s and no call", rl, ran)
		}

		time.Sleep(time.Minute)
		synctest.Wait()
		if err := try(); err != nil || !ran {
			t.Fatalf("TryDo on an open gate = %v (ran %v), want the call", err, ran)
		}
		start := time.Now()
		_ = g.TryDo(t.Context(), PriorityBooks, KindGitHub, limited(time.Minute))
		if got := g.Until().Sub(start); got != time.Minute {
			t.Fatalf("TryDo's rate limit closed the gate for %v, want 1m", got)
		}
	})
}
