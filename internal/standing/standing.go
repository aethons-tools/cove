// Package standing is Jam's standing-session reconciler: a resident loop that
// keeps exactly one live cove per standing session declared on a role
// (RoleAllocation.Standing). A declared name with no cove is granted and raised;
// one whose cove died is raised again as the same session (the standing-session
// map; a new declaration starts a new one), and resumes:
// its /agent-data and workspace volumes survive and jam-studio-agent continues the
// prior conversation (COV-249); a cove whose name is no longer declared, or
// whose role is gone, is torn down. Persisted state is purged level-triggered:
// every pass sweeps the state of names no longer declared (once no cove uses
// it), and ResetStanding purges a declared name's state, holding it back from
// being raised until that's done. An upgrade (COV-251) is the supervisor's:
// it queues and passes it by session id (jam.Supervisor.QueueUpgrade), and
// the reconciler only resolves the declaration a session is and raises it
// again after the upgrade's teardown (jam.StandingUpgrades). A name whose
// raise keeps failing backs off exponentially. It lives outside internal/jam
// core (Jam must not import it) and is wired from cmd/jam whenever Jam serves.
package standing

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/allocator"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// Roster reads the declarations and keeps the standing-session map — which
// session each declaration currently is (satisfied by jam.Store).
type Roster interface {
	ListProjects() []string
	ListRoles(project string) []jam.Role
	LookupName(k ident.Kind, name string) (ident.ID, bool)
	Resolve(id ident.ID) (jam.Entry, bool)
	StandingSessionID(project ident.ID, role, name string) (string, bool)
	PutStandingSession(project ident.ID, role, name, sessionID string) error
	RemoveStandingSession(project ident.ID, role, name string) error
	ListStandingSessions() []jam.StandingSessionRef
}

// Registry reads the durable Instance registry (satisfied by jam.Store).
type Registry interface {
	ListInstances() []jam.Instance
}

// Granter is Jam's capacity authority (satisfied by *allocator.Allocator).
type Granter interface {
	Grant(ctx context.Context, req allocator.Request) (bool, error)
	RecordRelease(ctx context.Context, project, role, reservationID string) error
}

// Supervisor raises and tears down coves and manages their persisted state
// (satisfied by *jam.Supervisor). Teardown records the reservation release
// itself and never touches state; PurgeState refuses state still in use.
type Supervisor interface {
	Raise(ctx context.Context, spec jam.RaiseSpec) (jam.Instance, string, string, error)
	Teardown(ctx context.Context, actorID string) error
	PurgeState(ctx context.Context, actorID string) error
	StateOwners(ctx context.Context) ([]string, error)
	// DropUpgrade forgets a session's pending upgrade (a reset raises it
	// fresh on the current image anyway).
	DropUpgrade(sessionID string)
	// ForgetRecord drops the session record a standing teardown kept for the
	// session's next raise, so a reset or dismissed session starts empty.
	ForgetRecord(actorID string)
}

// Actors is the actor store, used to clear a leftover identity. A crash between
// Raise enrolling a standing cove's actor and recording its instance leaves an
// actor with the standing id and no cove; every later Raise would then fail
// "already exists". Satisfied by jam.Store.
type Actors interface {
	ListActors() []jam.Actor
	RemoveActor(id string) error
}

// Backoff bounds for a name whose raise fails: the first retry waits
// BackoffInitial, each further failure doubles it, up to BackoffMax.
const (
	DefaultInterval = 30 * time.Second
	BackoffInitial  = 30 * time.Second
	BackoffMax      = 30 * time.Minute
)

// backoff is one name's raise-failure state (in memory; a restart retries at once).
type backoff struct {
	fails int
	next  time.Time
}

// Reconciler keeps the declared standing sessions running.
type Reconciler struct {
	roster   Roster
	registry Registry
	granter  Granter
	sup      Supervisor
	actors   Actors           // optional; nil ⇒ leftover identities are not cleared
	starts   *jam.FailStreaks // each session's failed raises in a row; nil ⇒ not recorded
	interval time.Duration
	now      func() time.Time
	log      *slog.Logger
	// mu serializes Tick and ResetStanding, so a reset can't interleave with
	// an ensure that would re-raise the name on its old state.
	mu      sync.Mutex
	backoff map[string]backoff // actor id → raise-failure backoff
	// stMu guards resetting, which the admin API and the supervisor's upgrade
	// passes read without waiting on mu (a pass may hold it across raises).
	// Writers hold both.
	stMu sync.Mutex
	// resetting holds the actor ids whose reset is pending (teardown or purge
	// failed): ensure won't raise them; each Tick retries. In memory only.
	resetting map[string]bool
	// resetKeys is each pending reset's declaration, whose map entry the
	// reset drops once done (the next raise starts a new session).
	resetKeys map[string]declKey
}

// New builds a Reconciler that ticks every interval (DefaultInterval if <= 0).
// log may be nil.
func New(roster Roster, registry Registry, granter Granter, sup Supervisor, interval time.Duration, log *slog.Logger) *Reconciler {
	if interval <= 0 {
		interval = DefaultInterval
	}
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Reconciler{
		roster: roster, registry: registry, granter: granter, sup: sup,
		interval: interval, now: time.Now, log: log, backoff: map[string]backoff{}, resetting: map[string]bool{}, resetKeys: map[string]declKey{},
	}
}

// SetActors lets the reconciler clear a leftover identity for a declared name
// that has no live cove (see Actors).
func (r *Reconciler) SetActors(a Actors) { r.actors = a }

// SetStartFailures has the reconciler record each session's failed raises
// in a row in f, by session id, which the standing.crashloop check reads
// (jam.StandingCrashloopConditions).
func (r *Reconciler) SetStartFailures(f *jam.FailStreaks) { r.starts = f }

// Run reconciles until ctx is cancelled: an immediate tick, then every interval
// (mirrors Supervisor.Run).
func (r *Reconciler) Run(ctx context.Context) {
	r.Tick(ctx)
	t := time.NewTicker(r.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.Tick(ctx)
		}
	}
}

// declKey identifies one declaration by its project's id (stable across a
// rename); it is matched against an Instance's (Project, Role, Name).
type declKey struct{ project, role, name string }

// projectName is the live project pid's current name.
func (r *Reconciler) projectName(pid string) (string, bool) {
	e, ok := r.roster.Resolve(ident.ID(pid))
	if !ok || e.Kind != ident.Project || e.Status != jam.StatusLive {
		return "", false
	}
	return e.Name, true
}

// instProjectID is an instance's project reference as an id (a name on an
// instance from before 1b-2a is looked up).
func (r *Reconciler) instProjectID(ref string) (ident.ID, bool) {
	if e, ok := r.roster.Resolve(ident.ID(ref)); ok && e.Kind == ident.Project {
		return e.ID, true
	}
	return r.roster.LookupName(ident.Project, ref)
}

// sameProject reports whether an instance's project reference (its project's
// id; a name on an instance from before 1b-2a) is the project named name.
func (r *Reconciler) sameProject(ref, name string) bool {
	if ref == name {
		return true
	}
	pid, ok := r.roster.LookupName(ident.Project, name)
	return ok && string(pid) == ref
}

// sessionID is the session the declaration (project, role, name) currently
// is, from the standing-session map; when it has none and mint is set, a new
// session is started (minted and recorded). Restarts and upgrades keep the
// entry; a reset drops it.
func (r *Reconciler) sessionID(project, role, name string, mint bool) (string, ident.ID, error) {
	pid, ok := r.roster.LookupName(ident.Project, project)
	if !ok {
		return "", "", fmt.Errorf("project %q has no id", project)
	}
	if id, ok := r.roster.StandingSessionID(pid, role, name); ok {
		return id, pid, nil
	}
	if !mint {
		return "", pid, nil
	}
	id := string(ident.New(ident.Session))
	if err := r.roster.PutStandingSession(pid, role, name, id); err != nil {
		return "", "", fmt.Errorf("recording the new session: %w", err)
	}
	r.log.Info("standing: new session", "id", id, "project", project, "role", role, "name", name)
	return id, pid, nil
}

// Tick runs one reconcile pass: finish pending resets, ensure a cove for
// every declared name, tear down standing coves that are no longer declared,
// then sweep the persisted state of names no longer declared.
func (r *Reconciler) Tick(ctx context.Context) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id := range r.resetting {
		if err := r.finishReset(ctx, id); err != nil {
			r.log.Warn("standing: reset still pending", "id", id, "err", err.Error())
		}
	}

	byID := map[string]jam.Instance{}
	for _, inst := range r.registry.ListInstances() {
		if inst.Phase != jam.PhaseGone {
			byID[inst.ActorID] = inst
		}
	}

	declared := map[declKey]bool{}
	declaredIDs := map[string]bool{}
	for _, project := range r.roster.ListProjects() {
		pid, ok := r.roster.LookupName(ident.Project, project)
		if !ok {
			continue // no id yet: nothing of it can be declared by id
		}
		for _, role := range r.roster.ListRoles(project) {
			for _, s := range role.Allocation.Standing {
				declared[declKey{string(pid), role.Name, s.Name}] = true
				id, _, err := r.sessionID(project, role.Name, s.Name, true)
				if err != nil {
					r.log.Warn("standing: no session for declaration", "project", project, "role", role.Name, "name", s.Name, "err", err.Error())
					continue
				}
				declaredIDs[id] = true
				_ = r.ensure(ctx, id, project, role.Name, s, byID) // logged inside; retried next pass
			}
		}
	}
	// A dismissed declaration's entry goes once its studio is gone; its
	// session ends (its state is swept below). While a studio still holds it
	// (a teardown failed), a re-declared name adopts that studio.
	for _, e := range r.roster.ListStandingSessions() {
		if declared[declKey{string(e.ProjectID), e.Role, e.Name}] || r.resetting[e.SessionID] {
			continue
		}
		if _, live := byID[e.SessionID]; live {
			continue
		}
		if err := r.roster.RemoveStandingSession(e.ProjectID, e.Role, e.Name); err != nil {
			r.log.Warn("standing: dropping a dismissed session's entry failed", "id", e.SessionID, "err", err.Error())
		}
	}

	for id, inst := range byID {
		if inst.SessionKind != jam.SessionKindStanding {
			continue // ephemeral and personal coves are not ours
		}
		if !teardownable(declaredIDs, id) {
			continue // the declaration's current session (re-declared while dismissed)
		}
		if pid, ok := r.instProjectID(inst.Project); ok && declared[declKey{string(pid), inst.Role, inst.Name}] {
			continue
		}
		if err := r.sup.Teardown(ctx, inst.ActorID); err != nil {
			r.log.Warn("standing: teardown of dismissed session failed", "id", inst.ActorID, "err", err.Error())
			continue
		}
		r.sup.ForgetRecord(inst.ActorID)
		delete(r.backoff, inst.ActorID)
		r.starts.Reset(inst.ActorID)
		r.log.Info("standing: dismissed session torn down", "id", inst.ActorID, "project", inst.Project, "role", inst.Role, "name", inst.Name)
	}

	r.sweep(ctx, declaredIDs)
}

// sweep purges the persisted state of every actor id not declared on any role
// and with no instance: a dismissed name (even one dismissed while down), a
// removed role, a purge that failed before, and — since every session keeps
// state (uniform sessions) — any other session once it is gone. A session
// that still has an instance (live, or recovering after its studio died)
// keeps its state, as does one being raised (it has an identity). State still
// in use (its cove not yet gone) is left for a later pass.
func (r *Reconciler) sweep(ctx context.Context, declaredIDs map[string]bool) {
	owners, err := r.sup.StateOwners(ctx)
	if err != nil {
		r.log.Warn("standing: listing persisted state failed", "err", err.Error())
		return
	}
	live := map[string]bool{} // read now: this pass's teardowns are gone already
	for _, inst := range r.registry.ListInstances() {
		live[inst.ActorID] = inst.Phase != jam.PhaseGone
	}
	if r.actors != nil {
		// A raise in flight enrolls its identity and creates its volumes
		// before its instance is recorded: spare its state too.
		for _, a := range r.actors.ListActors() {
			live[a.ID] = true
		}
	}
	var failed []string
	for _, id := range owners {
		if declaredIDs[id] || live[id] {
			continue
		}
		if err := r.sup.PurgeState(ctx, id); err != nil {
			r.log.Info("standing: undeclared session's state not purged yet; retrying next pass", "id", id, "err", err.Error())
			failed = append(failed, id)
			continue
		}
		r.sup.ForgetRecord(id)
		r.log.Info("standing: undeclared session's state purged", "id", id)
	}
	if len(failed) == 0 {
		return
	}
	// A purge that errors only because an unrelated manager is down has
	// still purged the state where it is, and the next pass no longer lists
	// the id: forget its record once no available manager lists it.
	left, err := r.sup.StateOwners(ctx)
	if err != nil {
		return
	}
	for _, id := range failed {
		if !slices.Contains(left, id) {
			r.sup.ForgetRecord(id)
		}
	}
}

// ResetStanding resets the declared standing session name of (project, role):
// its cove is torn down and its persisted state purged, the declaration kept,
// so the next pass raises it fresh. It clears the name's backoff. Serialized
// with Tick; until the purge succeeds the name is held back from raising and
// each Tick retries — an error here means the reset is pending, not lost. The
// caller (jam.ResetStanding) has checked the name is declared.
func (r *Reconciler) ResetStanding(ctx context.Context, project, role, name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	id, pid, err := r.sessionID(project, role, name, false)
	if err != nil {
		return err
	}
	if id == "" {
		return nil // never started: nothing to reset
	}
	delete(r.backoff, id)
	r.stMu.Lock()
	r.resetting[id] = true
	r.resetKeys[id] = declKey{string(pid), role, name}
	r.stMu.Unlock()
	r.sup.DropUpgrade(id) // the reset raises it fresh, on the current image
	r.log.Info("standing: reset requested", "id", id, "project", project, "role", role, "name", name)
	return r.finishReset(ctx, id)
}

// StandingUpgradeTarget resolves the standing session id to the declaration
// it currently is, for its upgrade's passes (jam.StandingUpgrades). Errors
// wrap jam.ErrStandingNotDeclared (no declaration's current session, or its
// project is gone) or jam.ErrStandingResetPending.
func (r *Reconciler) StandingUpgradeTarget(sessionID string) (jam.StandingUpgradeTarget, error) {
	t, _, err := r.upgradeTarget(sessionID)
	return t, err
}

// upgradeTarget is StandingUpgradeTarget plus the declaration itself.
func (r *Reconciler) upgradeTarget(sessionID string) (jam.StandingUpgradeTarget, jam.StandingSession, error) {
	r.stMu.Lock()
	resetting := r.resetting[sessionID]
	r.stMu.Unlock()
	if resetting {
		return jam.StandingUpgradeTarget{}, jam.StandingSession{}, fmt.Errorf("%w: %s", jam.ErrStandingResetPending, sessionID)
	}
	for _, e := range r.roster.ListStandingSessions() {
		if e.SessionID != sessionID {
			continue
		}
		project, ok := r.projectName(string(e.ProjectID))
		if !ok {
			break
		}
		s, ok := r.declaration(project, e.Role, e.Name)
		if !ok {
			break
		}
		return jam.StandingUpgradeTarget{Project: project, Role: e.Role, Name: e.Name, Manager: e.Manager}, s, nil
	}
	return jam.StandingUpgradeTarget{}, jam.StandingSession{}, fmt.Errorf("%w: session %s", jam.ErrStandingNotDeclared, sessionID)
}

// RaiseUpgraded raises the standing session again once its upgrade's
// teardown is done (or at once when it had no studio), clearing its backoff
// (jam.StandingUpgrades). Serialized with Tick: a studio a pass raised
// meanwhile is kept. A failed raise backs the name off as usual.
func (r *Reconciler) RaiseUpgraded(ctx context.Context, sessionID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, s, err := r.upgradeTarget(sessionID)
	if err != nil {
		return err
	}
	byID := map[string]jam.Instance{}
	for _, inst := range r.registry.ListInstances() {
		if inst.Phase != jam.PhaseGone {
			byID[inst.ActorID] = inst
		}
	}
	delete(r.backoff, sessionID)
	return r.ensure(ctx, sessionID, t.Project, t.Role, s, byID)
}

// declaration returns the declared standing session name of (project, role).
func (r *Reconciler) declaration(project, role, name string) (jam.StandingSession, bool) {
	for _, ro := range r.roster.ListRoles(project) {
		if ro.Name != role {
			continue
		}
		for _, s := range ro.Allocation.Standing {
			if s.Name == name {
				return s, true
			}
		}
	}
	return jam.StandingSession{}, false
}

// finishReset tears id's cove down, purges its state and ends the session —
// its map entry goes, so the next pass starts a new one — clearing its reset
// mark on success. Caller holds mu.
func (r *Reconciler) finishReset(ctx context.Context, id string) error {
	if err := r.sup.Teardown(ctx, id); err != nil {
		return fmt.Errorf("teardown: %w", err)
	}
	r.sup.ForgetRecord(id) // a reset starts the session with an empty record
	if err := r.sup.PurgeState(ctx, id); err != nil {
		return fmt.Errorf("purge state: %w", err)
	}
	if k, ok := r.resetKeys[id]; ok {
		pid := ident.ID(k.project)
		if cur, ok := r.roster.StandingSessionID(pid, k.role, k.name); ok && cur == id {
			if err := r.roster.RemoveStandingSession(pid, k.role, k.name); err != nil {
				return fmt.Errorf("ending the session: %w", err)
			}
		}
	}
	r.stMu.Lock()
	delete(r.resetting, id)
	delete(r.resetKeys, id)
	r.stMu.Unlock()
	r.log.Info("standing: session reset (ended)", "id", id)
	return nil
}

// ensure makes sure the declared name s of (project, role) has a cove: grant,
// then raise, releasing the grant and backing off if the raise fails. It
// returns nil when the name has a cove (live already, or raised now), else why
// not (Tick only logs it; RaiseUpgraded returns it).
func (r *Reconciler) ensure(ctx context.Context, id, project, role string, s jam.StandingSession, byID map[string]jam.Instance) error {
	if r.resetting[id] {
		return fmt.Errorf("reset pending") // its old state isn't purged yet: raising would re-attach it
	}
	if inst, ok := byID[id]; ok {
		if inst.SessionKind != jam.SessionKindStanding || !r.sameProject(inst.Project, project) || inst.Role != role || inst.Name != s.Name {
			r.log.Warn("standing: actor id held by another cove; not raising", "id", id, "project", project, "role", role, "name", s.Name)
			return fmt.Errorf("actor id %s held by another cove", id)
		}
		delete(r.backoff, id) // live: nothing to do
		r.starts.Reset(id)
		return nil
	}
	now := r.now()
	if b, ok := r.backoff[id]; ok && now.Before(b.next) {
		return fmt.Errorf("backing off until %s", b.next.Format(time.RFC3339))
	}
	// No live cove holds this Jam-owned id, so an actor with it can only be
	// left over from a raise that crashed before recording its instance.
	if r.actors != nil {
		for _, a := range r.actors.ListActors() {
			if a.ID != id {
				continue
			}
			if err := r.actors.RemoveActor(id); err != nil {
				r.log.Warn("standing: removing leftover identity failed", "id", id, "err", err.Error())
				return fmt.Errorf("removing leftover identity: %w", err)
			}
			r.log.Warn("standing: removed leftover identity from an interrupted raise", "id", id)
			break
		}
	}
	granted, err := r.granter.Grant(ctx, allocator.Request{
		Project: project, Role: role, ReservationID: id,
		Kind: allocator.SessionStanding, Name: s.Name,
	})
	if err != nil {
		r.log.Warn("standing: grant failed", "id", id, "err", err.Error())
		return fmt.Errorf("grant: %w", err)
	}
	if !granted {
		r.log.Warn("standing: grant denied", "id", id, "project", project, "role", role, "name", s.Name)
		return fmt.Errorf("grant denied")
	}
	_, _, _, err = r.sup.Raise(ctx, jam.RaiseSpec{
		ActorID: id, Project: project, Role: role, Name: s.Name,
		Prompt: s.Prompt, SessionKind: jam.SessionKindStanding,
	})
	if err != nil {
		// Grant, then raise, then compensate: free the reserved slot.
		if rerr := r.granter.RecordRelease(context.WithoutCancel(ctx), project, role, id); rerr != nil {
			r.log.Warn("standing: compensating release failed", "id", id, "err", rerr.Error())
		}
		b := r.backoff[id]
		b.fails++
		delay := min(BackoffInitial<<min(b.fails-1, 16), BackoffMax)
		b.next = now.Add(delay)
		r.backoff[id] = b
		r.starts.Fail(id)
		r.log.Warn("standing: raise failed; backing off", "id", id, "fails", b.fails, "retry_in", delay, "err", err.Error())
		return fmt.Errorf("raise: %w", err)
	}
	delete(r.backoff, id)
	r.starts.Reset(id)
	r.log.Info("standing: session raised", "id", id, "project", project, "role", role, "name", s.Name)
	return nil
}

// teardownable: a standing studio whose session is no declaration's current
// one may be torn down.
func teardownable(declaredIDs map[string]bool, id string) bool { return !declaredIDs[id] }
