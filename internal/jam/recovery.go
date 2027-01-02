package jam

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"
)

// Recovery: a session whose studio dies — found Lost, or its agent exits
// without asking to end — is not ended. It goes PhaseRecovering: its studio
// is torn down and its identity revoked, but its instance stays (so the
// Requisitioner still sees its ticket worked and its allocator slot stays
// held), its channels and ticket are untouched, and its state volumes are
// kept. The reconcile loop re-raises it under the same id, onto the same
// manager when it is still there, where it resumes its conversation. A
// re-raise that keeps failing backs off and, after RecoveryMaxAttempts or
// RecoveryMaxAge, gives up: a final teardown, its unfinished ticket blocked.
const (
	RecoveryBackoffInitial = 30 * time.Second
	RecoveryBackoffMax     = 30 * time.Minute
	RecoveryMaxAttempts    = 5
	RecoveryMaxAge         = 2 * time.Hour
)

// recoverable reports whether inst's dying studio is recovered rather than
// ended: raised since recovery existed, and not asked to end.
func recoverable(inst Instance) bool {
	return inst.Recoverable && inst.EndRequested == nil
}

// recoverableHere is recoverable, and inst's manager still configured: a
// studio lost with its manager (removed, or force-revoked) took its state with
// it, so the session is ended instead.
func (s *Supervisor) recoverableHere(inst Instance) bool {
	if !recoverable(inst) {
		return false
	}
	pl, ok := s.launcher.(PlacingLauncher)
	return !ok || pl.HasManager(cmp.Or(inst.Manager, LocalManager))
}

// unplaced reports whether inst runs on a configured manager that its role's
// placement no longer lists: recovery moves it to a listed one, its state left
// behind.
func (s *Supervisor) unplaced(inst Instance) bool {
	pl, ok := s.launcher.(PlacingLauncher)
	return ok && inst.Manager != "" && pl.HasManager(inst.Manager) && !s.roleLists(inst)
}

// lacksKitDocker reports whether inst runs on a manager that is connected
// without the docker its role's kit asks for: recovery moves it to one with
// docker, its state left behind.
func (s *Supervisor) lacksKitDocker(inst Instance) bool {
	if inst.Manager == "" {
		return false
	}
	role, ok := s.store.GetRole(inst.Project, inst.Role)
	return ok && s.lacksDocker(inst.Project, role, inst.Manager)
}

// roleLists reports whether inst's role's placement lists its manager; a
// missing role lists none.
func (s *Supervisor) roleLists(inst Instance) bool {
	role, ok := s.store.GetRole(inst.Project, inst.Role)
	return ok && role.Placement.Lists(inst.Manager)
}

// ErrKitPreparing is a raise deferred while its kit's image builds.
var ErrKitPreparing = errors.New("kit is preparing")

// kitPreparingError is a raise deferred while kit's image builds (errors.Is
// ErrKitPreparing).
type kitPreparingError struct{ kit KitRef }

func (e kitPreparingError) Error() string {
	return fmt.Sprintf("kit %s is preparing; deferring", e.kit)
}
func (e kitPreparingError) Is(target error) bool { return target == ErrKitPreparing }

// transientRaiseErr reports whether a raise failed waiting on infrastructure
// — a kit not ready or still building, no manager available — rather than
// for a reason a retry won't fix.
func transientRaiseErr(err error) bool {
	return errors.Is(err, ErrKitPreparing) || errors.Is(err, ErrKitNotReady) || errors.Is(err, ErrManagerUnavailable)
}

// recoveryBackoff is the delay before the next re-raise after attempts
// failures (30s doubling, capped at 30m).
func recoveryBackoff(attempts int) time.Duration {
	if attempts <= 0 {
		return RecoveryBackoffInitial
	}
	return min(RecoveryBackoffInitial<<min(attempts, 16), RecoveryBackoffMax)
}

// markRecovering tears inst's dead studio down, keeping the session: its
// instance goes PhaseRecovering with its first re-raise due after
// RecoveryBackoffInitial. Its state, channels, ticket and slot are left as
// they are. The teardown waits at most TeardownAttemptTimeout for its
// manager; a launcher failure leaves it as it was, for the next pass.
func (s *Supervisor) markRecovering(ctx context.Context, inst Instance, reason string) error {
	if s.sink != nil {
		s.sink.RequestTeardown(inst.ActorID)
	}
	if s.tunnels != nil {
		s.tunnels.CloseAll(inst.ActorID)
	}
	tctx, cancel := s.attemptCtx(ctx)
	err := s.launcher.Teardown(tctx, inst)
	cancel()
	if err != nil {
		return err
	}
	if err := s.revokeActor(inst.ActorID); err != nil {
		return err
	}
	if s.tunnels != nil {
		s.tunnels.Reopen(inst.ActorID)
	}
	now := s.now()
	s.patchInstance(inst.ActorID, func(i *Instance) {
		i.Phase, i.Activity, i.Lease = PhaseRecovering, "", Lease{}
		i.Exposures, i.KeptProcesses = nil, 0
		i.Recovery = &Recovery{Since: now, Next: now.Add(RecoveryBackoffInitial), Reason: reason}
	})
	s.notifyExposures(inst.ActorID)
	if s.log != nil {
		s.log.Warn("session's studio died; recovering it", "id", inst.ActorID, "reason", reason)
	}
	return nil
}

// recoverJob is a reconcile pass's markRecovering of inst, run beside the
// pass (reconcileTeardowns).
func (s *Supervisor) recoverJob(inst Instance, reason string) tearJob {
	return tearJob{inst.ActorID, func(ctx context.Context) {
		if err := s.markRecovering(ctx, inst, reason); err != nil {
			s.warn("reconcile: recovering a lost session failed", "id", inst.ActorID, "err", err.Error())
		}
	}}
}

// giveUpJob is a reconcile pass's giveUpRecovery of inst, run beside the
// pass (reconcileTeardowns).
func (s *Supervisor) giveUpJob(inst Instance, why string) tearJob {
	return tearJob{inst.ActorID, func(ctx context.Context) { s.giveUpRecovery(ctx, inst, why) }}
}

// recoverDue re-raises a recovering inst once its attempt is due, recording a
// failure's backoff, or gives up past the limits: it then reports the pass's
// job that ends the session (giveUpJob), for the pass to run beside it.
func (s *Supervisor) recoverDue(ctx context.Context, inst Instance, now time.Time) (giveUp tearJob, ok bool) {
	rec := cmp.Or(inst.Recovery, &Recovery{Since: now, Next: now})
	if now.Before(rec.Next) {
		return tearJob{}, false
	}
	if !s.recoverableHere(inst) || now.Sub(rec.Since) >= RecoveryMaxAge {
		// Its manager went away (its state with it), or it has waited too
		// long. A held one is ended too, not moved: an upgrade never moves a
		// session off its state, and its ticket, marked blocked, says why.
		why := "re-raise gave up"
		switch {
		case recoverable(inst) && !s.recoverableHere(inst):
			why = "its manager " + cmp.Or(inst.Manager, LocalManager) + " was removed, its state with it"
		case rec.Held != "":
			why = "held on its manager past the recovery age limit rather than moved: " + rec.Held
		}
		return s.giveUpJob(inst, why), true
	}
	err := s.reraise(ctx, inst)
	switch {
	case err == nil, errors.Is(err, errRecoveryOvertaken):
		return tearJob{}, false // re-raised, or ended meanwhile: nothing more to do
	case errors.As(err, new(wouldMoveError)), transientRaiseErr(err):
		// Waiting on infrastructure (a kit still building, no manager
		// available), or for an in-place re-raise's manager to be placed
		// again, uses up no attempt: only the age limit ends it. It is logged
		// when its reason changes, not every pass.
		var held string
		if wm := (wouldMoveError{}); errors.As(err, &wm) {
			held = wm.why
		}
		if s.log != nil && err.Error() != rec.Deferred {
			if held != "" {
				s.log.Warn("recovery: held on its manager rather than moved; an operator's Restart moves it",
					"id", inst.ActorID, "manager", inst.Manager, "why", held)
			} else {
				s.log.Info("recovery: re-raise deferred", "id", inst.ActorID, "err", err.Error())
			}
		}
		s.patchInstance(inst.ActorID, func(i *Instance) {
			if i.Recovery != nil {
				i.Recovery.Next = now.Add(RecoveryBackoffInitial)
				i.Recovery.Held, i.Recovery.Deferred = held, err.Error()
			}
		})
		return tearJob{}, false
	}
	attempts := rec.Attempts + 1
	if s.log != nil {
		s.log.Warn("recovery: re-raise failed", "id", inst.ActorID, "attempt", attempts, "err", err.Error())
	}
	if attempts >= RecoveryMaxAttempts {
		return s.giveUpJob(inst, "re-raise gave up"), true
	}
	s.patchInstance(inst.ActorID, func(i *Instance) {
		i.Recovery = &Recovery{Since: rec.Since, Next: now.Add(recoveryBackoff(attempts)), Attempts: attempts, Reason: rec.Reason, InPlace: rec.InPlace}
	})
	return tearJob{}, false
}

// reraise raises inst again under its id, with the spec it was raised with,
// on its manager while that is still configured and its role's placement lists
// it, then restores what the session had: its inbox cursor, focus, ticket
// report, alarms and escalation category. One its role's placement no longer
// lists, or whose manager lacks the docker its kit asks for, is placed afresh
// by the role's placement (MovedFrom), with empty state — unless an
// upgrade's restart (Recovery.InPlace) recovers it: that one isn't moved
// (wouldMoveError) and waits, as for a manager.
func (s *Supervisor) reraise(ctx context.Context, inst Instance) error {
	if inst.Recovery != nil && inst.Recovery.InPlace {
		if why := s.moveReason(inst); why != "" {
			return wouldMoveError{why}
		}
	}
	spec := RaiseSpec{
		ActorID: inst.ActorID, Project: inst.Project, Role: inst.Role, Unit: inst.Unit, UnitID: inst.UnitID, UnitTitle: inst.UnitTitle, UnitURL: inst.UnitURL,
		Mission: inst.Mission, Prompt: inst.RaisePrompt,
		Owner: inst.Owner, OwnerID: inst.OwnerID, Name: inst.Name, SessionKind: inst.SessionKind,
		recovering: true,
	}
	switch pl, ok := s.launcher.(PlacingLauncher); {
	case s.unplaced(inst):
		spec.MovedFrom = inst.Manager
	case s.lacksKitDocker(inst):
		spec.MovedFrom = inst.Manager
		spec.moveReason = inst.Manager + " has no docker, which its kit asks for"
	case ok && inst.Manager != "" && pl.HasManager(inst.Manager):
		spec.Placement = Placement{Managers: []string{inst.Manager}}
	}
	raised, _, _, err := s.Raise(ctx, spec)
	if err != nil {
		return err
	}
	s.patchInstance(inst.ActorID, recordOf(inst).restore)
	if s.log != nil {
		if spec.MovedFrom != "" {
			s.log.Warn("recovery: session moved off a manager it can no longer run on; its state stayed there",
				"id", inst.ActorID, "from", spec.MovedFrom, "to", raised.Manager)
		} else {
			s.log.Info("recovery: session re-raised", "id", inst.ActorID)
		}
	}
	return nil
}

// giveUpRecovery ends a session whose re-raises keep failing: a final
// teardown, its unfinished ticket marked blocked (why), its slot released.
func (s *Supervisor) giveUpRecovery(ctx context.Context, inst Instance, why string) {
	s.blockUnfinished(ctx, inst, why)
	s.patchInstance(inst.ActorID, func(i *Instance) { i.Phase = PhaseTerminating })
	if err := s.Teardown(ctx, inst.ActorID); err != nil && s.log != nil {
		s.log.Warn("recovery: teardown after giving up failed", "id", inst.ActorID, "err", err.Error())
	}
	if s.log != nil {
		s.log.Warn("recovery: gave up re-raising the session; ended it", "id", inst.ActorID, "why", why)
	}
}

// ErrEnding is a Restart of a session that asked to end: it ends at its turn's end.
var ErrEnding = errors.New("session asked to end; it ends at its turn's end")

// ErrNotRestartable is a Restart of a session raised before recovery existed:
// ending it is the only way to replace its studio.
var ErrNotRestartable = errors.New("session was raised before restart existed; end it instead")

// wouldMoveError is an upgrade's Restart, or its re-raise, of a session that
// recovery would move off its manager, dropping its stored state (why:
// RestartMove's reason): the upgrade pass skips it; recovery waits.
type wouldMoveError struct{ why string }

func (e wouldMoveError) Error() string {
	return "restart would move the session to another manager and drop its stored state: " + e.why
}

// moveReason is why recovery would re-raise inst on another manager, leaving
// its stored state behind (reraise's MovedFrom), or "" when it stays: its
// role's placement no longer lists its manager, or that manager lacks the
// docker its kit asks for. A standing session's reconciler raises it again
// by its pin, so it never moves here.
func (s *Supervisor) moveReason(inst Instance) string {
	switch {
	case inst.SessionKind == SessionKindStanding:
		return ""
	case s.unplaced(inst):
		return inst.Manager + " is not in role " + inst.Role + "'s placement"
	case s.lacksKitDocker(inst):
		return inst.Manager + " has no docker, which its kit asks for"
	}
	return ""
}

// RestartMove is the warning a Restart of inst gives first when it would move
// the session to another manager and drop its stored state, or "" when it
// stays on its manager.
func (s *Supervisor) RestartMove(inst Instance) string {
	why := s.moveReason(inst)
	if why == "" {
		return ""
	}
	return "This moves the session to another manager and drops its stored state: " + why + "."
}

// Restart restarts a session's studio, keeping the session: a standing one is
// torn down for its reconciler to re-raise (its state kept); any other is
// recovered at once — its studio torn down and re-raised on the next
// reconcile pass, resuming its conversation. One recovery would move off its
// manager (RestartMove) moves, with empty state, even one an upgrade's restart
// held on its manager. A Restart that lands drops the session's pending
// upgrade: the new studio runs the current image anyway.
func (s *Supervisor) Restart(ctx context.Context, actorID string) error {
	if err := s.restart(ctx, actorID, false); err != nil {
		return err
	}
	s.DropUpgrade(actorID)
	return nil
}

// restartInPlace is the upgrade pass's Restart: it checks the session's
// placement again, refusing (wouldMoveError) a restart that would move it
// off its manager and drop its state, and marks its recovery in place, so a
// placement change before the re-raise doesn't move it either.
func (s *Supervisor) restartInPlace(ctx context.Context, actorID string) error {
	return s.restart(ctx, actorID, true)
}

func (s *Supervisor) restart(ctx context.Context, actorID string, inPlace bool) error {
	inst, ok := s.store.GetInstance(actorID)
	if !ok || inst.Phase == PhaseGone {
		return fmt.Errorf("no session %q", actorID)
	}
	if inst.EndRequested != nil {
		return ErrEnding
	}
	if inst.Phase != PhaseLive && inst.Phase != PhaseIdled && inst.Phase != PhaseRecovering {
		return fmt.Errorf("session %q is %s: nothing to restart", actorID, inst.Phase)
	}
	if inst.SessionKind == SessionKindStanding {
		return s.Teardown(ctx, actorID)
	}
	if inPlace {
		if why := s.moveReason(inst); why != "" {
			return wouldMoveError{why}
		}
	}
	if inst.Phase == PhaseRecovering {
		// Its held or deferred reason is stale once it is restarted: the
		// next re-raise records afresh why it waits, and logs it.
		now := s.now()
		s.patchInstance(actorID, func(i *Instance) {
			if i.Recovery != nil {
				i.Recovery.Next, i.Recovery.InPlace = now, inPlace
				i.Recovery.Held, i.Recovery.Deferred = "", ""
			}
		})
		return nil
	}
	if !recoverable(inst) {
		return ErrNotRestartable
	}
	if err := s.markRecovering(ctx, inst, "restarted"); err != nil {
		return err
	}
	now := s.now()
	s.patchInstance(actorID, func(i *Instance) {
		if i.Recovery != nil {
			i.Recovery.Next, i.Recovery.InPlace = now, inPlace
		}
	})
	return nil
}
