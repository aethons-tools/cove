package jam

import (
	"cmp"
	"context"
	"errors"
	"sync"
	"time"
)

// A stuck teardown (coves.md, "A stuck teardown"): each attempt waits at most
// TeardownAttemptTimeout for the studio's manager; a studio still terminating
// TeardownStuckAfter after its teardown began is force-stopped, and listed
// under attention.
const (
	TeardownAttemptTimeout = 2 * time.Minute
	TeardownStuckAfter     = 5 * time.Minute
)

// teardownSettle bounds how long a reconcile pass waits, after it has renewed
// every lease, for the teardown attempts it started: a manager that answers at
// once finishes its teardown within the pass, and one that doesn't is left to
// finish beside the next passes. Never more than half the reconcile interval.
const teardownSettle = 5 * time.Second

// ForceStopper is the optional launcher surface that kills and removes a
// studio's container at once, skipping what a teardown does first (unpausing
// it, capturing its agent log), and keeps all of its volumes. The supervisor
// uses it for a teardown stuck past TeardownStuckAfter. An absent container
// is not an error.
type ForceStopper interface {
	ForceStop(ctx context.Context, inst Instance) error
}

// TeardownStuck reports whether inst's teardown is stuck at now: it is still
// terminating more than TeardownStuckAfter after its teardown began.
func TeardownStuck(inst Instance, now time.Time) bool {
	return inst.Phase == PhaseTerminating && !inst.TeardownSince.IsZero() && now.Sub(inst.TeardownSince) > TeardownStuckAfter
}

// ErrForceStopUnsupported is a force-stop the studio's manager can't do (a
// manager built before the op): the supervisor falls back to a plain teardown.
var ErrForceStopUnsupported = errors.New("manager does not support force-stop")

// stopStudio removes inst's studio for a teardown, waiting at most
// TeardownAttemptTimeout for its manager: a force-stop once the teardown is
// stuck past TeardownStuckAfter (and the launcher can), a plain launcher
// teardown before then. A plain attempt's wait also ends when the teardown
// turns stuck, so the force-stop isn't held back by an attempt in flight.
func (s *Supervisor) stopStudio(ctx context.Context, inst Instance) error {
	wait := cmp.Or(s.tearWait, TeardownAttemptTimeout)
	fs, canForce := s.launcher.(ForceStopper)
	if !inst.TeardownSince.IsZero() && canForce {
		left := TeardownStuckAfter - s.now().Sub(inst.TeardownSince)
		if left <= 0 {
			s.warn("teardown stuck: force-stopping the studio", "id", inst.ActorID, "manager", inst.Manager,
				"since", inst.TeardownSince.UTC().Format(time.RFC3339), "last_err", inst.TeardownError)
			fctx, cancel := context.WithTimeout(ctx, wait)
			defer cancel()
			err := fs.ForceStop(fctx, inst)
			if !errors.Is(err, ErrForceStopUnsupported) {
				return err
			}
			s.warn("teardown stuck: the manager can't force-stop; trying a plain teardown", "id", inst.ActorID, "manager", inst.Manager)
		} else {
			wait = min(wait, left)
		}
	}
	tctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	return s.launcher.Teardown(tctx, inst)
}

// tearJob is a teardown a reconcile pass runs beside it (reconcileTeardowns):
// run removes studio id's container, logging its own failure.
type tearJob struct {
	id  string
	run func(context.Context)
}

// teardownJob is a reconcile pass's plain teardown of id.
func (s *Supervisor) teardownJob(id string) tearJob {
	return tearJob{id, func(ctx context.Context) {
		if err := s.Teardown(ctx, id); err != nil {
			s.warn("reconcile teardown failed", "id", id, "err", err.Error())
		}
	}}
}

// attemptCtx bounds one call to a studio's manager by the teardown attempt
// timeout (TeardownAttemptTimeout; tests shorten it).
func (s *Supervisor) attemptCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, cmp.Or(s.tearWait, TeardownAttemptTimeout))
}

// reconcileTeardowns runs each of jobs beside the reconcile pass, at most one
// in flight per studio (a job whose studio's last one is still running is
// skipped), and waits for them at most teardownSettle (or half the reconcile
// interval, if less). A manager that never answers thus holds up neither the
// pass nor the other studios' teardowns; its attempt gives up after
// TeardownAttemptTimeout, and a later pass retries.
func (s *Supervisor) reconcileTeardowns(ctx context.Context, jobs []tearJob) {
	var wg sync.WaitGroup
	for _, j := range jobs {
		if !s.startTeardown(j.id) {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer s.endTeardown(j.id)
			j.run(ctx)
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	wait := teardownSettle
	if s.reconcile > 0 {
		wait = min(wait, s.reconcile/2)
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-done:
	case <-t.C:
	case <-ctx.Done():
	}
}

// startTeardown marks a reconcile teardown of id in flight, reporting false
// when one already is.
func (s *Supervisor) startTeardown(id string) bool {
	s.tearMu.Lock()
	defer s.tearMu.Unlock()
	if s.tearing[id] {
		return false
	}
	if s.tearing == nil {
		s.tearing = map[string]bool{}
	}
	s.tearing[id] = true
	return true
}

func (s *Supervisor) endTeardown(id string) {
	s.tearMu.Lock()
	defer s.tearMu.Unlock()
	delete(s.tearing, id)
}
