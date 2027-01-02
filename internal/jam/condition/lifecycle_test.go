package condition

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"
)

// ctxPersister blocks every Save until its context ends and reports whether
// that context had a deadline.
type ctxPersister struct {
	fakePersister
	deadline chan bool
}

func (p *ctxPersister) Save(ctx context.Context, c Condition) error {
	_, ok := ctx.Deadline()
	p.deadline <- ok
	<-ctx.Done()
	return ctx.Err()
}

func TestRunFinalFlushIsBounded(t *testing.T) {
	p := &ctxPersister{deadline: make(chan bool, 10)}
	tr := New(Options{Persister: p, Log: quiet(), FlushTimeout: 20 * time.Millisecond})
	tr.Raise(cond("k:a", Warning))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { tr.Run(ctx, time.Hour); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return: final flush unbounded")
	}
	if ok := <-p.deadline; !ok {
		t.Fatal("final flush had no deadline")
	}
}

func TestRunPeriodicFlushIsBounded(t *testing.T) {
	p := &ctxPersister{deadline: make(chan bool, 10)}
	tr := New(Options{Persister: p, Log: quiet(), FlushTimeout: 20 * time.Millisecond})
	tr.Raise(cond("k:a", Warning))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go tr.Run(ctx, time.Millisecond)
	select {
	case ok := <-p.deadline:
		if !ok {
			t.Fatal("periodic flush had no deadline")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no flush")
	}
	select { // the failed save is retried: the first one timed out
	case <-p.deadline:
	case <-time.After(5 * time.Second):
		t.Fatal("periodic flush stuck on a blocked Save")
	}
}

func TestRunNonPositiveIntervalUsesDefault(t *testing.T) {
	for _, every := range []time.Duration{0, -time.Second} {
		p := newFake()
		tr := New(Options{Persister: p, Log: quiet()})
		tr.Raise(cond("k:a", Warning))
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { tr.Run(ctx, every); close(done) }() // panicked in time.NewTicker before
		cancel()
		<-done
		if len(p.saved) != 1 {
			t.Fatalf("every=%v: final flush saved %d, want 1", every, len(p.saved))
		}
	}
}

func resolvedLen(tr *Tracker) int {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return len(tr.resolved)
}

func TestRunTrimsHistoryWithoutReads(t *testing.T) {
	for name, p := range map[string]Persister{"persisted": newFake(), "memory": nil} {
		c := &clock{t: time.Unix(1_000_000, 0)}
		tr := New(Options{Persister: p, Log: quiet(), Now: c.now, Retention: time.Hour})
		tr.Raise(cond("k:a", Warning))
		tr.Clear("k:a")
		c.add(2 * time.Hour) // before Run: the clock is not goroutine-safe
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { tr.Run(ctx, time.Millisecond); close(done) }()
		deadline := time.Now().Add(5 * time.Second)
		for resolvedLen(tr) != 0 {
			if time.Now().After(deadline) {
				t.Fatalf("%s: history not trimmed by Run", name)
			}
			time.Sleep(time.Millisecond)
		}
		cancel()
		<-done
	}
}

func TestClearCapsHistory(t *testing.T) {
	c := &clock{t: time.Unix(1_000_000, 0)}
	tr := New(Options{Log: quiet(), Now: c.now, MaxResolved: 3})
	for i := 0; i < 5; i++ {
		tr.Raise(cond("k:a", Warning))
		c.add(time.Second)
		tr.Clear("k:a")
		c.add(time.Second)
	}
	res := tr.Resolved()
	if len(res) != 3 {
		t.Fatalf("history = %d entries, want capped at 3", len(res))
	}
	if !res[0].ResolvedAt.After(*res[1].ResolvedAt) || !res[1].ResolvedAt.After(*res[2].ResolvedAt) {
		t.Fatalf("history not newest first: %v %v %v", res[0].ResolvedAt, res[1].ResolvedAt, res[2].ResolvedAt)
	}
	if want := c.t.Add(-time.Second); !res[0].ResolvedAt.Equal(want) {
		t.Fatalf("newest = %v, want %v (oldest dropped, not newest)", res[0].ResolvedAt, want)
	}
}

// reentrantHandler calls back into the tracker from Handle: it deadlocks if
// the tracker logs while holding its lock.
type reentrantHandler struct {
	tr *Tracker
	n  *int
}

func (h reentrantHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h reentrantHandler) Handle(context.Context, slog.Record) error {
	h.tr.IsOpen("k:a")
	*h.n++
	return nil
}
func (h reentrantHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h reentrantHandler) WithGroup(string) slog.Handler      { return h }

func TestTrackerDoesNotLogUnderLock(t *testing.T) {
	var n int
	h := reentrantHandler{n: &n}
	tr := New(Options{Log: slog.New(&h)})
	h.tr = tr
	done := make(chan struct{})
	go func() {
		defer close(done)
		tr.Raise(cond("k:a", Warning))    // raised
		tr.Clear("k:a")                   // resolved
		tr.Raise(Condition{Key: "bad"})   // invalid
		tr.Fail(Condition{Key: "bad"}, 1) // invalid
		tr.Fail(cond("k:a", Warning), 1)  // raised
		tr.Ok("k:a")                      // resolved
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("deadlock: the tracker logged while holding its lock")
	}
	if n != 6 {
		t.Fatalf("logged %d lines, want 6", n)
	}
}

func TestFailValidatesBeforeCounting(t *testing.T) {
	tr := New(Options{Log: quiet()})
	for i := 0; i < 5; i++ {
		tr.Fail(Condition{Key: "Not A Key", Severity: Critical}, 3)
		tr.Fail(Condition{Key: "k:ok", Severity: "loud"}, 3)
	}
	tr.Fail(cond("k:b", Warning), 3)
	tr.Clear("k:b") // an explicit Clear resets the count too
	tr.mu.Lock()
	n := len(tr.fails)
	tr.mu.Unlock()
	if n != 0 {
		t.Fatalf("fails holds %d entries, want none", n)
	}
	if len(tr.Open()) != 0 {
		t.Fatalf("invalid conditions raised: %v", keys(tr.Open()))
	}
	// The count stops at the threshold: still raised on every later failure.
	for i := 0; i < 10; i++ {
		tr.Fail(cond("k:c", Warning), 2)
	}
	tr.mu.Lock()
	n = tr.fails["k:c"]
	tr.mu.Unlock()
	if n != 2 || !tr.IsOpen("k:c") {
		t.Fatalf("fails[k:c] = %d, open %v; want 2, open", n, tr.IsOpen("k:c"))
	}
}

// lineCounter counts log records by message.
type lineCounter struct {
	mu sync.Mutex
	n  map[string]int
}

func (h *lineCounter) Enabled(context.Context, slog.Level) bool { return true }
func (h *lineCounter) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	h.n[r.Message]++
	h.mu.Unlock()
	return nil
}
func (h *lineCounter) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *lineCounter) WithGroup(string) slog.Handler      { return h }

func (h *lineCounter) count(msg string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.n[msg]
}

// waitFor polls cond until it holds or 5 s pass.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestRunPrunesPersistedHistoryHourly(t *testing.T) {
	c := &clock{t: time.Unix(1_000_000, 0)} // never advanced while Run reads it
	p := newFake()
	tr := New(Options{Persister: p, Log: quiet(), Now: c.now, Retention: time.Hour})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { tr.Run(ctx, time.Millisecond); close(done) }()
	waitFor(t, "a prune", func() bool { return len(p.prunes()) > 0 })
	time.Sleep(50 * time.Millisecond) // ~50 more ticks, all within the hour
	cancel()
	<-done
	got := p.prunes()
	if len(got) != 1 {
		t.Fatalf("pruned %d times within an hour, want once", len(got))
	}
	if want := c.t.Add(-time.Hour); !got[0].Equal(want) {
		t.Fatalf("pruned before %v, want now - retention = %v", got[0], want)
	}
}

func TestRunRetriesFailedPruneAndLogsOncePerStreak(t *testing.T) {
	c := &clock{t: time.Unix(1_000_000, 0)}
	p := newFake()
	p.pruneErrs = 3
	h := &lineCounter{n: map[string]int{}}
	tr := New(Options{Persister: p, Log: slog.New(h), Now: c.now})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { tr.Run(ctx, time.Millisecond); close(done) }()
	waitFor(t, "the prune to succeed", func() bool { return h.count("conditions history pruned again") > 0 })
	time.Sleep(50 * time.Millisecond) // pruned now: no more tries within the hour
	cancel()
	<-done
	if n := len(p.prunes()); n != 4 {
		t.Fatalf("Prune called %d times, want 4 (3 failures, then the success)", n)
	}
	if n := h.count("conditions history not pruned; retrying"); n != 1 {
		t.Fatalf("logged the prune failure %d times, want once per streak", n)
	}
}
