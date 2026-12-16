package jam

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"time"
)

// StorePluginResolutions saves each resolved commit to store as its plugin's
// latest resolution, at now. A plugin in errs keeps its last resolution, and
// Jam logs a warning that names it (model-spec-harness.md#plugin-releases).
func StorePluginResolutions(store PluginRevStore, log *slog.Logger, now time.Time, commits map[string]string, errs map[string]error) {
	for _, p := range slices.Sorted(maps.Keys(commits)) {
		if err := store.PutPluginRev(PluginRev{Plugin: p, Commit: commits[p], ResolvedAt: now}); err != nil {
			log.Warn("plugin check: storing the resolution failed", "plugin", p, "err", err.Error())
		}
	}
	for _, p := range slices.Sorted(maps.Keys(errs)) {
		args := []any{"plugin", p, "err", errs[p].Error()}
		if c, ok := store.PluginRev(p); ok {
			args = append(args, "kept", c)
		}
		log.Warn("plugin check: can't resolve the plugin; it keeps its last resolution", args...)
	}
}

// RunPluginChecks resolves every plugin a model-spec names (ResolveAll) at
// once and then every interval (runtime.plugin-check-interval), storing each
// resolution, until ctx is done.
func RunPluginChecks(ctx context.Context, r PluginResolver, store PluginRevStore, interval time.Duration, log *slog.Logger) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		commits, errs := r.ResolveAll(ctx)
		if ctx.Err() != nil {
			return
		}
		StorePluginResolutions(store, log, time.Now(), commits, errs)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
