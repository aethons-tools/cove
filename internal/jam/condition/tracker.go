package condition

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"sync"
	"time"
)

// Persister stores condition occurrences, keyed by (Key, Since).
type Persister interface {
	// Load returns every open condition and those resolved at or after resolvedSince.
	Load(ctx context.Context, resolvedSince time.Time) ([]Condition, error)
	// Save upserts one occurrence (identified by Key and Since).
	Save(ctx context.Context, c Condition) error
	// Prune deletes occurrences resolved before resolvedBefore.
	Prune(ctx context.Context, resolvedBefore time.Time) error
}

// Options configures a Tracker. Persister nil keeps conditions in memory only.
type Options struct {
	Persister Persister
	Log       *slog.Logger
	Now       func() time.Time
	Retention time.Duration // resolved history; default 7 days
	// MaxResolved caps the resolved history kept in memory (oldest dropped
	// first); default DefaultMaxResolved.
	MaxResolved int
	// FlushTimeout bounds each Flush and Prune Run makes, the final one
	// included; default DefaultFlushTimeout.
	FlushTimeout time.Duration
}

// Defaults for Options and Run.
const (
	DefaultMaxResolved  = 1000
	DefaultFlushTimeout = 10 * time.Second
	DefaultFlushEvery   = 5 * time.Second
)

// Tracker holds the open conditions and recent history. Raise, Clear, Fail
// and Ok are O(1), never block on I/O and never fail; changes are written to
// the Persister by Flush (Run calls it periodically). A nil *Tracker is a
// valid no-op tracker.
type Tracker struct {
	opt           Options
	mu            sync.Mutex
	open          map[string]Condition
	resolved      []Condition // oldest resolution first
	fails         map[string]int
	dirty         map[string]Condition // occurrence id → latest state, awaiting Save
	flushMu       sync.Mutex           // serializes Flush saves to prevent reordering
	afterSnapshot func()               // hook called after snapshot in Flush; test only
}

// New builds a Tracker, filling defaults.
func New(opt Options) *Tracker {
	if opt.Log == nil {
		opt.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.Retention <= 0 {
		opt.Retention = 7 * 24 * time.Hour
	}
	if opt.MaxResolved <= 0 {
		opt.MaxResolved = DefaultMaxResolved
	}
	if opt.FlushTimeout <= 0 {
		opt.FlushTimeout = DefaultFlushTimeout
	}
	return &Tracker{opt: opt, open: map[string]Condition{}, fails: map[string]int{}, dirty: map[string]Condition{}}
}

func occurrence(c Condition) string { return c.Key + "@" + c.Since.UTC().Format(time.RFC3339Nano) }

// logLine is a log record built under t.mu and written after it is released,
// so a slow or re-entrant handler never holds up the tracker.
type logLine struct {
	level slog.Level
	msg   string
	args  []any
}

func (t *Tracker) emit(l *logLine) {
	if l != nil {
		t.opt.Log.Log(context.Background(), l.level, l.msg, l.args...)
	}
}

func invalidLine(c Condition) *logLine {
	return &logLine{slog.LevelWarn, "condition dropped: invalid key or severity", []any{"key", clip(c.Key, MaxKey), "severity", string(c.Severity)}}
}

// Raise opens c (or refreshes it if already open: Since is kept, LastSeen
// bumped, severity and text updated). Invalid keys or severities are dropped
// with a WARN.
func (t *Tracker) Raise(c Condition) {
	if t == nil {
		return
	}
	t.mu.Lock()
	l := t.raiseLocked(c)
	t.mu.Unlock()
	t.emit(l)
}

func (t *Tracker) raiseLocked(c Condition) *logLine {
	if !validKey(c.Key) || !validSeverity(c.Severity) {
		return invalidLine(c)
	}
	var l *logLine
	c.Summary, c.Detail, c.Fix = clip(c.Summary, MaxSummary), clip(c.Detail, MaxDetail), clip(c.Fix, MaxFix)
	now := t.opt.Now()
	cur, ok := t.open[c.Key]
	if ok {
		c.Since = cur.Since
	} else {
		c.Since = now
		l = &logLine{slog.LevelWarn, "condition raised", []any{"key", c.Key, "severity", string(c.Severity)}}
	}
	c.LastSeen, c.ResolvedAt = now, nil
	t.open[c.Key] = c
	t.dirty[occurrence(c)] = c
	return l
}

// Clear resolves key if open and resets its failure count.
func (t *Tracker) Clear(key string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	l := t.clearLocked(key)
	t.mu.Unlock()
	t.emit(l)
}

func (t *Tracker) clearLocked(key string) *logLine {
	delete(t.fails, key)
	c, ok := t.open[key]
	if !ok {
		return nil
	}
	now := t.opt.Now()
	c.ResolvedAt = &now
	delete(t.open, key)
	t.resolved = append(t.resolved, c)
	if len(t.resolved) > t.opt.MaxResolved {
		t.resolved[0] = Condition{}
		t.resolved = t.resolved[1:]
	}
	t.dirty[occurrence(c)] = c
	return &logLine{slog.LevelInfo, "condition resolved", []any{"key", key, "open_for", now.Sub(c.Since).Round(time.Second).String()}}
}

// Fail records one failure for c.Key and raises c once threshold consecutive
// failures have been seen (and on every failure after that). An invalid key
// or severity is dropped with a WARN and not counted.
func (t *Tracker) Fail(c Condition, threshold int) {
	if t == nil {
		return
	}
	if !validKey(c.Key) || !validSeverity(c.Severity) {
		t.emit(invalidLine(c))
		return
	}
	t.mu.Lock()
	var l *logLine
	if t.fails[c.Key] < threshold {
		t.fails[c.Key]++
	}
	if t.fails[c.Key] >= threshold {
		l = t.raiseLocked(c)
	}
	t.mu.Unlock()
	t.emit(l)
}

// Ok resets key's failure count and resolves it if open.
func (t *Tracker) Ok(key string) { t.Clear(key) }

// Reconcile is one round of a level check of kind: it raises every condition
// in current (as Raise) and resolves every other open condition of kind,
// resetting its failure count (as Clear). Conditions in current of another
// kind are dropped with a WARN. It is O(open conditions + current), under
// one lock; its log lines are written after it.
func (t *Tracker) Reconcile(kind string, current []Condition) {
	if t == nil {
		return
	}
	var lines []*logLine
	t.mu.Lock()
	want := make(map[string]bool, len(current))
	for _, c := range current {
		if c.Kind() != kind {
			lines = append(lines, &logLine{slog.LevelWarn, "condition dropped: not of the reconciled kind", []any{"key", clip(c.Key, MaxKey), "kind", kind}})
			continue
		}
		want[c.Key] = true
		lines = append(lines, t.raiseLocked(c))
	}
	for k, c := range t.open {
		if c.Kind() == kind && !want[k] {
			lines = append(lines, t.clearLocked(k))
		}
	}
	t.mu.Unlock()
	for _, l := range lines {
		t.emit(l)
	}
}

// Get returns key's open condition.
func (t *Tracker) Get(key string) (Condition, bool) {
	if t == nil {
		return Condition{}, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	c, ok := t.open[key]
	return c, ok
}

// IsOpen reports whether key is open.
func (t *Tracker) IsOpen(key string) bool { _, ok := t.Get(key); return ok }

// OpenKeys lists the keys of open conditions of the given kind, sorted.
func (t *Tracker) OpenKeys(kind string) []string {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	var out []string
	for k, c := range t.open {
		if c.Kind() == kind {
			out = append(out, k)
		}
	}
	t.mu.Unlock()
	slices.Sort(out)
	return out
}

// Open lists open conditions: critical, warning, info; oldest first within.
func (t *Tracker) Open() []Condition {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	out := make([]Condition, 0, len(t.open))
	for _, c := range t.open {
		out = append(out, c)
	}
	t.mu.Unlock()
	slices.SortFunc(out, func(a, b Condition) int {
		if r := sevRank(a.Severity) - sevRank(b.Severity); r != 0 {
			return r
		}
		if c := a.Since.Compare(b.Since); c != 0 {
			return c
		}
		return compareStr(a.Key, b.Key)
	})
	return out
}

func compareStr(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// Resolved lists conditions resolved within the retention window, newest first.
func (t *Tracker) Resolved() []Condition {
	if t == nil {
		return nil
	}
	cutoff := t.opt.Now().Add(-t.opt.Retention)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.trimLocked(cutoff)
	out := make([]Condition, 0, len(t.resolved))
	for i := len(t.resolved) - 1; i >= 0; i-- {
		out = append(out, t.resolved[i])
	}
	return out
}

// trimLocked drops history resolved before cutoff.
func (t *Tracker) trimLocked(cutoff time.Time) {
	i, _ := slices.BinarySearchFunc(t.resolved, cutoff, func(c Condition, cut time.Time) int { return c.ResolvedAt.Compare(cut) })
	if i > 0 {
		clear(t.resolved[:i])
		t.resolved = t.resolved[i:]
	}
}

// trim drops history older than the retention window.
func (t *Tracker) trim() {
	cutoff := t.opt.Now().Add(-t.opt.Retention)
	t.mu.Lock()
	t.trimLocked(cutoff)
	t.mu.Unlock()
}

// Load replaces state with the Persister's: open conditions keep their Since.
func (t *Tracker) Load(ctx context.Context) error {
	if t == nil || t.opt.Persister == nil {
		return nil
	}
	cs, err := t.opt.Persister.Load(ctx, t.opt.Now().Add(-t.opt.Retention))
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.open, t.resolved = map[string]Condition{}, nil
	cutoff := t.opt.Now().Add(-t.opt.Retention)
	for _, c := range cs {
		switch {
		case c.IsOpen():
			t.open[c.Key] = c
		case !c.ResolvedAt.Before(cutoff):
			t.resolved = append(t.resolved, c)
		}
	}
	slices.SortFunc(t.resolved, func(a, b Condition) int { return a.ResolvedAt.Compare(*b.ResolvedAt) })
	if n := len(t.resolved) - t.opt.MaxResolved; n > 0 {
		t.resolved = slices.Clone(t.resolved[n:])
	}
	return nil
}

// Flush saves every changed occurrence. Failed saves stay queued (unless a
// newer state superseded them) and the joined error is returned.
func (t *Tracker) Flush(ctx context.Context) error {
	if t == nil || t.opt.Persister == nil {
		return nil
	}
	t.flushMu.Lock()
	defer t.flushMu.Unlock()

	t.mu.Lock()
	batch := t.dirty
	t.dirty = map[string]Condition{}
	t.mu.Unlock()

	if t.afterSnapshot != nil {
		t.afterSnapshot()
	}

	var errs []error
	for id, c := range batch {
		if err := t.opt.Persister.Save(ctx, c); err != nil {
			errs = append(errs, err)
			t.mu.Lock()
			if _, newer := t.dirty[id]; !newer {
				t.dirty[id] = c
			}
			t.mu.Unlock()
		}
	}
	return errors.Join(errs...)
}

// Run flushes every `every` (DefaultFlushEvery when not positive) and trims
// and prunes history hourly, until ctx ends; it then makes a final Flush. Each
// Flush and Prune is bounded by Options.FlushTimeout. A failing Persister is
// logged once per streak, never fatal.
func (t *Tracker) Run(ctx context.Context, every time.Duration) {
	if t == nil {
		return
	}
	if every <= 0 {
		every = DefaultFlushEvery
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	var lastPrune time.Time
	failing := false
	pruneFailing := false
	for {
		select {
		case <-ctx.Done():
			fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), t.opt.FlushTimeout)
			err := t.Flush(fctx)
			cancel()
			if err != nil {
				t.opt.Log.Warn("conditions not persisted at shutdown", "reason", err.Error())
			}
			return
		case <-tick.C:
		}
		fctx, cancel := context.WithTimeout(ctx, t.opt.FlushTimeout)
		err := t.Flush(fctx)
		cancel()
		if err != nil {
			if !failing {
				t.opt.Log.Warn("conditions not persisted; retrying", "reason", err.Error())
			}
			failing = true
		} else if failing {
			failing = false
			t.opt.Log.Info("conditions persisted again")
		}
		now := t.opt.Now()
		if now.Sub(lastPrune) <= time.Hour {
			continue
		}
		t.trim()
		if t.opt.Persister == nil {
			lastPrune = now
			continue
		}
		pctx, cancel := context.WithTimeout(ctx, t.opt.FlushTimeout)
		err = t.opt.Persister.Prune(pctx, now.Add(-t.opt.Retention))
		cancel()
		if err != nil {
			if !pruneFailing {
				t.opt.Log.Warn("conditions history not pruned; retrying", "reason", err.Error())
			}
			pruneFailing = true
		} else {
			if pruneFailing {
				t.opt.Log.Info("conditions history pruned again")
			}
			pruneFailing = false
			lastPrune = now
		}
	}
}
