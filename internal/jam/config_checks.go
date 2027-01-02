package jam

import (
	"context"
	"log/slog"
	"time"

	"github.com/aethons-tools/cove/internal/jam/condition"
)

// ConfigChecksEvery is how often serve re-evaluates the periodic conditions.
const ConfigChecksEvery = time.Minute

// RunConfigChecks evaluates the periodic conditions now and every `every`
// until ctx ends: the kit.migrate conditions, so a push, pin or removal that
// leaves a kit's current version not broken clears its condition within a
// round and a pin onto a broken version opens it, the reserved
// destination env conditions, and standing.crashloop from starts (the
// standing reconciler's failed raises; nil: none recorded). Each is a level
// check: it computes the conditions of its kind that hold now and
// condition.Tracker.Reconcile opens those and clears the rest.
func RunConfigChecks(ctx context.Context, store Store, t *condition.Tracker, starts *FailStreaks, every time.Duration, _ *slog.Logger) {
	if t == nil {
		return
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		kitMigrateConditions(store, t)
		ReservedDestinationEnvConditions(store, t)
		StandingCrashloopConditions(store, starts, t)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
