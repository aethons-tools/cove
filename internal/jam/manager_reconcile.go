package jam

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"
)

// strayGrace is how long a stray studio Jam has no record of runs before the
// reconcile loop tears it down (reapStrays): long enough that a record
// glitch, or a raise racing a manager's connect, never costs a studio.
const strayGrace = time.Hour

// strayMark is when a stray was first reported, and by which manager.
type strayMark struct {
	manager string
	since   time.Time
}

// ReconcileManager compares a connecting manager's inventory with Jam's
// records for it. Live or Idled instances the manager no longer reports (by
// actor and location) are marked Lost, so the next Reconcile tears them down.
// Raising instances are left to the raise path. Unknown studios are returned
// as strays; one whose id has no instance at all is torn down once it has
// been a stray for strayGrace (reapStrays). Pinned standing sessions whose state the
// manager lacks are returned in MissingState; the pin is kept.
func (s *Supervisor) ReconcileManager(name string, inv ManagerInventory) ManagerReconcile {
	var out ManagerReconcile
	reported := make(map[ManagedStudio]bool, len(inv.Studios))
	for _, st := range inv.Studios {
		reported[st] = true
	}

	known := map[ManagedStudio]bool{} // non-Gone instances on name
	raising := map[string]bool{}      // actors whose raise is in flight
	var candidates []Instance
	for _, inst := range s.store.ListInstances() {
		if inst.Manager != name || inst.Phase == PhaseGone {
			continue
		}
		switch inst.Phase {
		case PhaseRaising:
			raising[inst.ActorID] = true
			continue
		case PhaseLive, PhaseIdled:
			candidates = append(candidates, inst)
		}
		known[ManagedStudio{ActorID: inst.ActorID, Location: inst.Location}] = true
	}

	slices.SortFunc(candidates, func(a, b Instance) int { return cmp.Compare(a.ActorID, b.ActorID) })
	for _, inst := range candidates {
		if reported[ManagedStudio{ActorID: inst.ActorID, Location: inst.Location}] {
			continue
		}
		cur, ok := s.patchInstance(inst.ActorID, func(c *Instance) {
			if c.Phase == PhaseLive || c.Phase == PhaseIdled {
				c.Phase = PhaseLost
			}
		})
		if !ok || cur.Phase != PhaseLost {
			continue
		}
		out.Lost = append(out.Lost, inst.ActorID)
		s.warn("studio missing from its manager's inventory; marked lost", "id", inst.ActorID, "manager", name)
	}

	for _, st := range inv.Studios {
		if known[st] || raising[st.ActorID] {
			continue
		}
		out.Strays = append(out.Strays, st)
		s.warn("manager reports a studio Jam does not know; torn down after the grace period unless Jam learns it", "manager", name, "grace", strayGrace.String(), "actor", st.ActorID, "location", st.Location)
	}
	slices.SortFunc(out.Strays, func(a, b ManagedStudio) int {
		return cmp.Or(cmp.Compare(a.ActorID, b.ActorID), cmp.Compare(a.Location, b.Location))
	})
	s.markStrays(name, out.Strays)

	owners := make(map[string]bool, len(inv.StateOwners))
	for _, o := range inv.StateOwners {
		owners[o] = true
	}
	for _, ref := range s.store.ListStandingSessions() {
		if ref.Manager != name || owners[ref.SessionID] {
			continue
		}
		out.MissingState = append(out.MissingState, ref.SessionID)
		s.warn("pinned standing session's state is missing on its manager; it will start fresh there", "manager", name, "session", ref.SessionID)
	}
	slices.Sort(out.MissingState)
	return out
}

// ForgetManager marks every Live, Idled or Raising instance on name Lost and
// returns their ids, sorted. It is for a manager revoked with its studios
// still recorded: the next Reconcile tears each one down, which with the
// manager unregistered only revokes its identity and removes its record. The
// containers themselves, if any, are left to the operator.
func (s *Supervisor) ForgetManager(name string) []string {
	var lost []string
	for _, inst := range s.store.ListInstances() {
		if inst.Manager != name || name == "" {
			continue
		}
		switch inst.Phase {
		case PhaseLive, PhaseIdled, PhaseRaising:
		default:
			continue
		}
		cur, ok := s.patchInstance(inst.ActorID, func(c *Instance) {
			if c.Manager == name && (c.Phase == PhaseLive || c.Phase == PhaseIdled || c.Phase == PhaseRaising) {
				c.Phase = PhaseLost
			}
		})
		if !ok || cur.Phase != PhaseLost {
			continue
		}
		lost = append(lost, inst.ActorID)
		s.warn("studio forgotten with its revoked manager; marked lost", "id", inst.ActorID, "manager", name)
	}
	slices.Sort(lost)
	return lost
}

// markStrays records when each of manager name's strays was first reported,
// keeping the earliest time across reconnects (and across managers reporting
// the same id), and forgets the strays name no longer reports. A stray two
// managers report is marked with the last to report it: reapStrays removes it
// there, and waits for that manager when it is away.
func (s *Supervisor) markStrays(name string, strays []ManagedStudio) {
	s.strayMu.Lock()
	defer s.strayMu.Unlock()
	if s.strays == nil {
		s.strays = map[string]strayMark{}
	}
	reported := map[string]bool{}
	for _, st := range strays {
		reported[st.ActorID] = true
		m, ok := s.strays[st.ActorID]
		if !ok {
			m.since = s.now()
		}
		m.manager = name
		s.strays[st.ActorID] = m
	}
	for id, m := range s.strays {
		if m.manager == name && !reported[id] {
			delete(s.strays, id)
		}
	}
}

// reapStrays returns a teardown job for each stray reported strayGrace ago
// or more whose id still has no instance, has no raise in flight, and that no
// standing declaration names; the reconcile pass runs them beside it
// (reconcileTeardowns), each removal waiting at most TeardownAttemptTimeout
// for its manager. With no record, the teardown only removes the studio's
// container; its volumes go to the standing sweep. A stray that gained an
// instance is forgotten; a failed teardown is retried next pass.
func (s *Supervisor) reapStrays() []tearJob {
	now := s.now()
	s.strayMu.Lock()
	var due []string
	on := map[string]string{} // id → the manager that last reported it
	for id, m := range s.strays {
		if now.Sub(m.since) >= strayGrace {
			due = append(due, id)
			on[id] = m.manager
		}
	}
	s.strayMu.Unlock()
	if len(due) == 0 {
		return nil
	}
	slices.Sort(due)
	declared := map[string]bool{}
	for _, ref := range s.store.ListStandingSessions() {
		declared[ref.SessionID] = true
	}
	var jobs []tearJob
	for _, id := range due {
		if _, ok := s.store.GetInstance(id); ok || declared[id] {
			s.forgetStray(id)
			continue
		}
		if s.raising(id) {
			continue // its instance lands shortly, and the next pass forgets it
		}
		jobs = append(jobs, tearJob{id, func(ctx context.Context) { s.reapStray(ctx, on[id], id) }})
	}
	return jobs
}

// reapStray removes stray id's studio on manager, waiting at most
// TeardownAttemptTimeout, and forgets it once removed (or its manager is
// gone from the config).
func (s *Supervisor) reapStray(ctx context.Context, manager, id string) {
	tctx, cancel := s.attemptCtx(ctx)
	defer cancel()
	switch err := s.removeStray(tctx, manager, id); {
	case errors.Is(err, ErrUnknownManager):
		s.forgetStray(id)
		return
	case errors.Is(err, ErrManagerUnavailable):
		return // the removal didn't reach it: wait for it to come back
	case err != nil:
		s.warn("tearing down a stray studio failed; retrying next pass", "actor", id, "err", err.Error())
		return
	}
	s.forgetStray(id)
	s.warn("stray studio torn down: Jam has had no record of it for the grace period", "actor", id, "grace", strayGrace.String())
}

// removeStray removes stray id's studio on manager, the one that last
// reported it. A launcher that removes on a named manager (StudioRemoverOn)
// says whether the removal reached it; otherwise RemoveStudio, which skips a
// manager that is away, runs only once the manager checks available. Either
// way an unknown manager errors with ErrUnknownManager and an unavailable one
// with ErrManagerUnavailable.
func (s *Supervisor) removeStray(ctx context.Context, manager, id string) error {
	if r, ok := s.launcher.(StudioRemoverOn); ok {
		return r.RemoveStudioOn(ctx, manager, id)
	}
	if c, ok := s.launcher.(managerChecker); ok {
		if err := c.ManagerErr(manager); err != nil {
			return err
		}
	}
	return s.Teardown(ctx, id)
}

func (s *Supervisor) forgetStray(id string) {
	s.strayMu.Lock()
	delete(s.strays, id)
	s.strayMu.Unlock()
}
