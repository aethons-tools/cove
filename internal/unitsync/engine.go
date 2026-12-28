// Package unitsync is a connection's tracker adapter
// (the architecture book's tracker-adapters.md) over a
// tracker.Adapter and a jam.UnitStore. Engine is the import side: Import
// reads Changes on a nudge and at the poll interval; Resync reads the
// snapshot and the units missing from it, and applies the place rules; both
// keep the blockers' units, reference units included. Outbox is the push
// side: it pushes Jam's transitions to the tracker.
package unitsync

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/tracker"
)

// Project is a project on the connection and its tracker scope: the Linear
// team key, the GitHub repo, or the GitLab project, as tracker.Issue.Team
// names it.
type Project struct {
	ID    ident.ID
	Scope string
	// Keeps: the project holds only the units already in it, and is never
	// where a moved or new unit lands (a removed block whose sessions
	// still run).
	Keeps bool
}

// CursorStore keeps each connection's import cursor (adapter_cursors).
type CursorStore interface {
	// Cursor is the connection's cursor; the zero Cursor when it has none.
	Cursor(ctx context.Context, connection string) (tracker.Cursor, error)
	SetCursor(ctx context.Context, connection string, c tracker.Cursor) error
}

// MemCursors is the in-memory CursorStore.
type MemCursors struct {
	mu sync.Mutex
	m  map[string]tracker.Cursor
}

// Cursor implements CursorStore.
func (m *MemCursors) Cursor(_ context.Context, connection string) (tracker.Cursor, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.m[connection], nil
}

// SetCursor implements CursorStore.
func (m *MemCursors) SetCursor(_ context.Context, connection string, c tracker.Cursor) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.m == nil {
		m.m = map[string]tracker.Cursor{}
	}
	m.m[connection] = c
	return nil
}

// DefaultResyncInterval is runtime.dispatch.resync-interval's default.
const DefaultResyncInterval = 6 * time.Hour

// SnapshotWindow is how far back the resync's Snapshot reads done issues.
const SnapshotWindow = 48 * time.Hour

// Config is an Engine's connection and what it reads and writes.
type Config struct {
	Connection string
	Adapter    tracker.Adapter
	Units      jam.UnitStore
	Cursors    CursorStore
	// Projects lists the projects whose blocks name the connection now, with
	// their scopes; none once no block does.
	Projects func() []Project
	// PollInterval is the connection's poll interval: the backstop interval
	// while its signals are healthy, else the shortest poll-interval of the
	// blocks that name it.
	PollInterval   func() time.Duration
	ResyncInterval time.Duration // 0: DefaultResyncInterval
	Now            func() time.Time
	Log            *slog.Logger
}

// Engine imports one connection's tracker into units of work. Run drives
// it; Import and Resync are single passes, which never overlap: a pass
// called from outside Run (a cutover's last resync) waits for Run's.
type Engine struct {
	cfg    Config
	nudge  chan struct{}
	scoped chan struct{}

	passMu sync.Mutex // held by each pass

	errMu   sync.Mutex
	lastErr error // the last pass's error (nil: it read the tracker)
}

// LastErr is the error of the engine's last pass, nil when it read the
// tracker (or none has run).
func (e *Engine) LastErr() error {
	e.errMu.Lock()
	defer e.errMu.Unlock()
	return e.lastErr
}

func (e *Engine) setLastErr(err error) {
	if errors.Is(err, context.Canceled) {
		return // stopped, not failed
	}
	e.errMu.Lock()
	e.lastErr = err
	e.errMu.Unlock()
}

// New returns an Engine for cfg.
func New(cfg Config) *Engine {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	cfg.Log = cmp.Or(cfg.Log, slog.Default())
	cfg.ResyncInterval = cmp.Or(cfg.ResyncInterval, DefaultResyncInterval)
	if cfg.Projects == nil {
		cfg.Projects = func() []Project { return nil }
	}
	return &Engine{cfg: cfg, nudge: make(chan struct{}, 1), scoped: make(chan struct{}, 1)}
}

// Nudge asks Run for a Changes read: a signal arrived on the connection.
// A burst of nudges coalesces into one read.
func (e *Engine) Nudge() { signal(e.nudge) }

// ScopeChanged asks Run for a resync of every unit of the connection: a
// block's scope or connection changed.
func (e *Engine) ScopeChanged() { signal(e.scoped) }

func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// Run resyncs at start, then reads Changes on each nudge and at the poll
// interval, and resyncs every resync interval and on each ScopeChanged,
// until ctx is done. A failed pass is logged and the next one tries again.
// When no block names the connection any longer, stop Run and call Retire.
func (e *Engine) Run(ctx context.Context) {
	e.logErr("resync", e.Resync(ctx, false))
	resync := time.NewTicker(e.cfg.ResyncInterval)
	defer resync.Stop()
	for {
		poll := time.NewTimer(e.pollInterval())
		select {
		case <-ctx.Done():
			poll.Stop()
			return
		case <-e.nudge:
			e.logErr("import", e.Import(ctx))
		case <-poll.C:
			e.logErr("import", e.Import(ctx))
		case <-resync.C:
			e.logErr("resync", e.Resync(ctx, false))
		case <-e.scoped:
			e.logErr("resync", e.Resync(ctx, true))
		}
		poll.Stop()
	}
}

// Retire is the last resync of a connection no block names any longer: it
// reads every unit, so each is marked out of scope or moved where it
// belongs.
func (e *Engine) Retire(ctx context.Context) error { return e.resync(ctx, true, true) }

func (e *Engine) pollInterval() time.Duration {
	if e.cfg.PollInterval != nil {
		if d := e.cfg.PollInterval(); d > 0 {
			return d
		}
	}
	return time.Minute
}

func (e *Engine) logErr(pass string, err error) {
	if err != nil && !errors.Is(err, context.Canceled) {
		e.cfg.Log.Warn("tracker adapter "+pass+" failed", "connection", e.cfg.Connection, "err", err)
	}
}
