// Package allocator is Jam's capacity authority (the "Allocator" role from the
// orchestration design): it rations session existence per (project, role) against
// a budget. Slice 1 is an in-memory admission check that moves the concurrency cap
// out of the Requisitioner; the event-sourced reservation ledger arrives in a later
// slice, behind this same interface.
package allocator

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sync"
	"time"
)

// Key identifies a role within a project — the allocation aggregate's key.
type Key struct{ Project, Role string }

// Counter reports how many sessions currently exist (are live) for a
// (project, role). Slice 1's implementation counts globally, preserving the
// Requisitioner's prior max-concurrent semantics.
type Counter interface {
	LiveCount(project, role string) int
	// LiveEphemeral reports how many ephemeral (ticket) sessions are live
	// across every project — the Jam-wide cap's count without a ledger.
	LiveEphemeral() int
	// IsLive reports whether a specific actor (reservationID == actorID) currently
	// holds a live instance — the reconcile sweep's dangling-reservation signal.
	IsLive(actorID string) bool
}

// SessionKind is what kind of session a reservation holds. It is distinct from
// Kind, which is the allocation *event* type.
type SessionKind string

const (
	// SessionEphemeral is a Requisitioner-raised session for one unit of work.
	SessionEphemeral SessionKind = "ephemeral"
	// SessionStanding is an operator-declared, named session that lives until
	// dismissed. Admitted only for a declared name (Policy.StandingNames).
	SessionStanding SessionKind = "standing"
	// SessionPersonal is a human's ad-hoc session that lives until its owner
	// releases it. Admitted only with the ledger (see ErrNeedsLedger).
	SessionPersonal SessionKind = "personal"
)

// ErrUnsupportedKind means the Allocator does not (yet) admit this session kind.
var ErrUnsupportedKind = errors.New("allocator: unsupported session kind")

// ErrNeedsLedger means the session kind requires the allocation ledger
// (Postgres): personal sessions have no file-store fallback.
var ErrNeedsLedger = errors.New("allocator: personal sessions need the allocation ledger (store-postgres)")

// Request asks for one reservation. Name is set for standing sessions, Owner for
// personal ones. An empty Kind means SessionEphemeral.
type Request struct {
	Project, Role string
	ReservationID string
	Kind          SessionKind
	Name          string
	Owner         string
}

// Policy is a (project, role)'s allocation policy. A later slice adds requester
// grants.
type Policy struct {
	// MaxEphemeral caps concurrent ephemeral sessions; <= 0 admits none.
	MaxEphemeral int
	// MaxPersonal caps concurrent personal sessions across all owners (the pool);
	// <= 0 admits none.
	MaxPersonal int
	// MaxPersonalPerOwner caps one owner's concurrent personal sessions; <= 0
	// means the pool cap only.
	MaxPersonalPerOwner int
	// StandingNames are the role's declared standing sessions; a standing grant
	// must name one, and their count caps the role's standing reservations.
	StandingNames []string
}

// Caps are the limits a ledger grant must satisfy atomically: Kind caps the
// outstanding reservations of the request's session kind in its (project, role)
// stream; Owner, if > 0, also caps those with the request's owner; Global, if
// > 0, also caps those of the request's session kind across every stream (the
// Jam-wide cap).
type Caps struct {
	Kind   int
	Owner  int
	Global int
}

// PolicySource returns the allocation policy for a (project, role); ok=false
// means none is configured, and admission fails closed.
type PolicySource interface {
	Policy(project, role string) (Policy, bool)
}

// StaticPolicy is a fixed policy table (tests, and the Requisitioner-seeded
// fallback behind cmd/jam's roster-sourced policy).
type StaticPolicy map[Key]Policy

// Policy implements PolicySource.
func (p StaticPolicy) Policy(project, role string) (Policy, bool) {
	pol, ok := p[Key{Project: project, Role: role}]
	return pol, ok
}

// Kind is an allocation event type.
type Kind string

// KindReservationGranted records that a session was granted for a (project, role).
// Slice 2 records grants only; ReservationRequested/Denied/Withdrawn/Released are
// defined-but-deferred (Released lands in Slice 3).
const KindReservationGranted Kind = "reservation_granted"

// KindReservationReleased records that a session's reservation was released (its
// Studio was torn down) for a (project, role). Slice 3 records releases so the
// shadow ledger's outstanding count (granted − released) tracks reality; the cap
// stays on the registry count.
const KindReservationReleased Kind = "reservation_released"

// Event is one allocation event. Category is the project (the grouping/shard
// axis); the stream is keyed by (Project, Role). Revision/seq/timestamp are
// assigned by the store on append. SessionKind/Name/Owner describe the
// reservation's session; the store derives them for a release from the
// reservation's latest grant, so release callers leave them empty.
type Event struct {
	Category      string
	Project, Role string
	Kind          Kind
	ReservationID string
	SessionKind   SessionKind
	Name          string
	Owner         string
}

// Reservation identifies an outstanding reservation — one still holding a slot
// (net granted − released > 0). The reconcile Sweep (Slice 5) folds the ledger to
// these and releases the ones whose actor has no live instance. SessionKind/Name/
// Owner come from the reservation's latest grant (an empty SessionKind is legacy,
// i.e. ephemeral).
type Reservation struct {
	Project, Role string
	ReservationID string
	SessionKind   SessionKind
	Name          string
	Owner         string
}

// Ledger is the durable reservation ledger: it appends allocation events and, as
// of Slice 4, is the authoritative OCC admission gate via Grant. Optional: a nil
// Ledger (file-store dev, no Postgres) means the Allocator has no ledger, so Grant
// falls back to the registry live count and RecordRelease only frees an
// in-flight Jam-wide slot. Implemented
// by internal/allocator/allocpg.
type Ledger interface {
	Record(ctx context.Context, ev Event) error
	// Grant atomically appends a ReservationGranted for req iff the outstanding
	// reservations of req.Kind in its (project, role) stream are below caps.Kind
	// and, when caps.Owner > 0, those of req.Kind with req.Owner are below
	// caps.Owner — both checked in the same atomic step.
	Grant(ctx context.Context, req Request, caps Caps) (bool, error)
	// OutstandingOfKind returns the outstanding reservations of kind across
	// every stream — the Jam-wide count.
	OutstandingOfKind(ctx context.Context, kind SessionKind) (int, error)
	// OutstandingReservations returns the net-outstanding reservations (granted −
	// released > 0) whose latest grant predates olderThan — the reconcile sweep's
	// grace-windowed candidate set.
	OutstandingReservations(ctx context.Context, olderThan time.Time) ([]Reservation, error)
}

// Allocator decides admission: may another session exist for (project, role)?
type Allocator struct {
	counter Counter
	policy  PolicySource
	ledger  Ledger
	now     func() time.Time // injectable clock for the sweep cutoff; defaults to time.Now
	log     *slog.Logger
	// projectKey maps a project reference to the form streams are keyed by
	// (Jam: the project's id); nil = as given.
	projectKey func(string) string
	// maxConcurrent is the Jam-wide cap on ephemeral sessions
	// (runtime.dispatch.max-concurrent); <= 0 = none.
	maxConcurrent int

	// Without a ledger, the Jam-wide count is the live ephemeral instances plus
	// pending: the grants whose instance is not live yet, by reservation id
	// (with when granted). mu serializes those grants so they can't overshoot.
	mu      sync.Mutex
	pending map[string]time.Time
}

// pendingTTL is how long a ledger-less Jam-wide grant counts before its
// instance is live: a raise that neither goes live nor compensates in that
// time stops holding its slot.
const pendingTTL = 15 * time.Minute

// SetMaxConcurrent sets the Jam-wide cap on ephemeral (ticket) sessions
// across every project (runtime.dispatch.max-concurrent); n <= 0 means none.
// Call before use.
func (a *Allocator) SetMaxConcurrent(n int) { a.maxConcurrent = max(n, 0) }

// SetProjectKey sets how a request's project is keyed in the ledger (Jam: a
// name or id → the project's id), so callers that name a project and those
// that hold its id reach the same stream. Call before use.
func (a *Allocator) SetProjectKey(f func(string) string) { a.projectKey = f }

func (a *Allocator) key(project string) string {
	if a.projectKey == nil {
		return project
	}
	return a.projectKey(project)
}

// New builds an Allocator. ledger may be nil: with no event store (file-store dev)
// Grant falls back to the registry live count and RecordRelease is a no-op. The
// sweep clock defaults to time.Now and the logger to a discard logger (the wiring
// in cmd/jam can override either after construction).
func New(counter Counter, policy PolicySource, ledger Ledger) *Allocator {
	return &Allocator{
		counter: counter,
		policy:  policy,
		ledger:  ledger,
		now:     time.Now,
		log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		pending: map[string]time.Time{},
	}
}

// Grant admits (and reserves) a session for req's (project, role). An empty Kind
// means ephemeral; an unknown kind fails closed with ErrUnsupportedKind.
//
// Ephemeral: the cap is the policy's MaxEphemeral. With a ledger it is the
// authoritative OCC admission — an atomic append that grants iff the stream's
// outstanding ephemeral reservations are below the cap. Without one (file-store
// dev) it falls back to the registry live count vs the cap (Slice-1 global
// behavior). With a Jam-wide cap (SetMaxConcurrent), the ephemeral sessions
// across every project must be below it too: with a ledger in the same atomic
// grant (Caps.Global); without one, the live ephemeral instances plus the
// grants not live yet, under a lock. First come, first served.
//
// Personal: req.Owner is required, and so is the ledger (ErrNeedsLedger — no
// file-store fallback). The ledger grants iff the pool (MaxPersonal) and, when
// set, the owner's share (MaxPersonalPerOwner) are both below their caps, in
// one atomic step.
//
// Standing: req.Name must be one of the policy's StandingNames (else denied).
// With a ledger the grant is capped at the number of declared names; without
// one it is admitted by the declaration alone — the standing reconciler raises
// each name under one actor id, so there is never more than one per name.
//
// Fail-closed when no policy (or no cap for the kind) is configured.
//
// Grant reserves the slot before the raise; the caller must compensate (call
// RecordRelease for the same reservation id) on any post-grant failure. In
// file-store mode Grant reserves only a Jam-wide slot until the instance is
// live, and RecordRelease frees just that, so compensation is harmless there.
func (a *Allocator) Grant(ctx context.Context, req Request) (bool, error) {
	req.Project = a.key(req.Project)
	if req.Kind == "" {
		req.Kind = SessionEphemeral
	}
	switch req.Kind {
	case SessionEphemeral:
		pol, ok := a.policy.Policy(req.Project, req.Role)
		if !ok || pol.MaxEphemeral <= 0 {
			return false, nil // no policy ⇒ fail closed
		}
		if a.ledger != nil {
			return a.ledger.Grant(ctx, req, Caps{Kind: pol.MaxEphemeral, Global: a.maxConcurrent})
		}
		if a.maxConcurrent == 0 {
			return a.counter.LiveCount(req.Project, req.Role) < pol.MaxEphemeral, nil
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.counter.LiveCount(req.Project, req.Role) >= pol.MaxEphemeral || a.jamWideLocked() >= a.maxConcurrent {
			return false, nil
		}
		a.pending[req.ReservationID] = a.now()
		return true, nil
	case SessionPersonal:
		if req.Owner == "" {
			return false, errors.New("allocator: a personal session needs an owner")
		}
		if a.ledger == nil {
			return false, ErrNeedsLedger
		}
		pol, ok := a.policy.Policy(req.Project, req.Role)
		if !ok || pol.MaxPersonal <= 0 {
			return false, nil // no personal pool ⇒ fail closed
		}
		return a.ledger.Grant(ctx, req, Caps{Kind: pol.MaxPersonal, Owner: pol.MaxPersonalPerOwner})
	case SessionStanding:
		pol, ok := a.policy.Policy(req.Project, req.Role)
		if !ok || req.Name == "" || !slices.Contains(pol.StandingNames, req.Name) {
			return false, nil // not a declared name ⇒ fail closed
		}
		if a.ledger == nil {
			return true, nil
		}
		return a.ledger.Grant(ctx, req, Caps{Kind: len(pol.StandingNames)})
	default:
		return false, fmt.Errorf("%w: %s", ErrUnsupportedKind, req.Kind)
	}
}

// jamWideLocked is the ledger-less Jam-wide count: the pending grants (less
// the ones now live or expired) plus the live ephemeral instances. Pending is
// read first, so an instance going live between the two counts twice rather
// than not at all. Hold a.mu.
func (a *Allocator) jamWideLocked() int {
	cutoff := a.now().Add(-pendingTTL)
	for id, at := range a.pending {
		if at.Before(cutoff) || a.counter.IsLive(id) {
			delete(a.pending, id)
		}
	}
	return len(a.pending) + a.counter.LiveEphemeral()
}

// JamWide is the Jam-wide cap (runtime.dispatch.max-concurrent) and the
// ephemeral sessions it counts across every project — the ledger's
// outstanding reservations, else the registry's live ones plus grants not
// live yet. ok=false means there is no Jam-wide cap.
func (a *Allocator) JamWide(ctx context.Context) (running, limit int, ok bool, err error) {
	if a.maxConcurrent == 0 {
		return 0, 0, false, nil
	}
	if a.ledger != nil {
		running, err = a.ledger.OutstandingOfKind(ctx, SessionEphemeral)
		if err != nil {
			return 0, 0, false, err
		}
		return running, a.maxConcurrent, true, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.jamWideLocked(), a.maxConcurrent, true, nil
}

// SetLogger routes the reconcile sweep's diagnostics to log (nil is ignored). The
// sweep is otherwise silent (New defaults to a discard logger); cmd/jam
// calls this so a resident SweepLoop's Info/Warn records reach the sink.
func (a *Allocator) SetLogger(log *slog.Logger) {
	if log != nil {
		a.log = log
	}
}

// Sweep reclaims leaked slots: it releases outstanding ephemeral and standing reservations
// (whose latest grant is older than grace) whose actor has no live instance — the
// crash-between-grant-and-raise gap Slice 4 left open. No ledger (file-store dev)
// ⇒ nothing to sweep. Best-effort and idempotent: a per-reservation release
// failure is logged and skipped (the next tick retries), and releasing an
// already-live or already-released reservation is harmless (the net-count query
// excludes it next pass). Standing reservations are swept too: a standing cove's
// teardown releases its reservation and the standing reconciler grants right
// before it raises, so an old one with no live cove was leaked the same way (and
// would otherwise block that name's re-grant at the declared-name cap). Personal
// reservations own their lifecycle (owner release) and are never swept. Returns
// the number swept.
func (a *Allocator) Sweep(ctx context.Context, grace time.Duration) (int, error) {
	if a.ledger == nil {
		return 0, nil
	}
	outstanding, err := a.ledger.OutstandingReservations(ctx, a.now().Add(-grace))
	if err != nil {
		return 0, err
	}
	swept := 0
	for _, r := range outstanding {
		if r.SessionKind == SessionPersonal {
			continue // personal — not the sweep's to release
		}
		if a.counter.IsLive(r.ReservationID) {
			continue // a real session — leave it
		}
		// Release on the reservation's own stream (as the ledger keyed it).
		if err := a.ledger.Record(ctx, Event{Category: r.Project, Project: r.Project, Role: r.Role, Kind: KindReservationReleased, ReservationID: r.ReservationID}); err != nil {
			a.log.Warn("allocator: sweep release failed", "reservation", r.ReservationID, "err", err.Error())
			continue
		}
		swept++
	}
	return swept, nil
}

// SweepLoop runs Sweep every interval until ctx is cancelled — Jam's resident
// reconcile loop, like Dispatcher.Run. Errors and non-zero sweeps are logged.
func (a *Allocator) SweepLoop(ctx context.Context, interval, grace time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if n, err := a.Sweep(ctx, grace); err != nil {
				a.log.Warn("allocator: sweep failed", "err", err.Error())
			} else if n > 0 {
				a.log.Info("allocator: swept leaked reservations", "count", n)
			}
		}
	}
}

// RecordRelease durably records that a session's reservation was released (its
// Studio was torn down, or a post-grant failure compensated) for (project, role).
// It frees the slot Grant reserved. With a nil Ledger (file-store dev) it only
// frees a Jam-wide grant not live yet.
func (a *Allocator) RecordRelease(ctx context.Context, project, role, reservationID string) error {
	if a.ledger == nil {
		a.mu.Lock()
		delete(a.pending, reservationID)
		a.mu.Unlock()
		return nil
	}
	project = a.key(project)
	return a.ledger.Record(ctx, Event{
		Category:      project,
		Project:       project,
		Role:          role,
		Kind:          KindReservationReleased,
		ReservationID: reservationID,
	})
}
