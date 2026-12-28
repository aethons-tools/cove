package jam

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/jam/gitsource"
)

// configMu serializes config applies. It is taken before kitMu: an apply
// holds configMu, then kitMu, then the store's own lock.
var configMu sync.Mutex

var (
	// ErrConfigRefused is an apply whose plan has refusals; nothing is written.
	ErrConfigRefused = errors.New("config plan has refusals")
	// ErrConfigPlanChanged is an apply whose plan no longer has the digest
	// the operator reviewed; nothing is written.
	ErrConfigPlanChanged = errors.New("the config plan changed since it was reviewed; run config diff again")
)

// ConfigApplyOptions is one ApplyConfigTree run's provenance and mode.
type ConfigApplyOptions struct {
	Source     gitsource.Source // {Repo: ConfigDirRepo} for --dir; the git source for --git (set by ApplyConfigSource)
	Commit     string           // ConfigDirCommit for --dir
	DryRun     bool             // plan only (config diff)
	WantDigest string           // "" = any plan; else the reviewed plan's digest
	Now        time.Time
}

// ConfigApplyResult is an apply's (or a dry run's) plan and outcome. Applied
// is false for a dry run and for a plan that changes nothing.
type ConfigApplyResult struct {
	Plan    ConfigPlan     `json:"plan"`
	Applied bool           `json:"applied"`
	Counts  map[string]int `json:"counts,omitempty"`
	Source  string         `json:"source,omitempty"` // "dir", or the git source planned
	Commit  string         `json:"commit,omitempty"` // the config commit planned; "" for --dir
	// Cutovers are the reports of the projects the apply cut over
	// (work-cutover.md).
	Cutovers []CutoverReport `json:"cutovers,omitempty"`
}

// ApplyConfigTree plans tree against store — fetching its .source.yml kits
// with f first (f may be nil when it has none) — and, unless opt.DryRun,
// writes the whole plan in one Store.ApplyConfig call. A plan with refusals
// is ErrConfigRefused, a plan whose digest is not opt.WantDigest is
// ErrConfigPlanChanged; either writes nothing. configMu is held from the
// first fetch to the write, kitMu only for the plan and the write, and no
// kit lock at all: no kit push lands between plan and write, and two config
// runs never interleave. actor is the operator the audit log names; log may
// be nil.
func ApplyConfigTree(ctx context.Context, store Store, f KitFetcher, tree *ConfigTree, env ConfigEnv, opt ConfigApplyOptions, log *slog.Logger, actor string) (ConfigApplyResult, error) {
	configMu.Lock() // the fetch deadline starts here: queue wait does not count
	defer configMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, ConfigFetchTimeout)
	defer cancel()
	return applyConfigTreeLocked(ctx, store, f, tree, env, opt, log, actor)
}

// applyConfigTreeLocked is ApplyConfigTree for a caller holding configMu.
func applyConfigTreeLocked(ctx context.Context, store Store, f KitFetcher, tree *ConfigTree, env ConfigEnv, opt ConfigApplyOptions, log *slog.Logger, actor string) (ConfigApplyResult, error) {
	if tree == nil {
		tree = &ConfigTree{}
	}
	FetchConfigKits(ctx, f, tree) // holding configMu only: kitMu is never held across a fetch
	if err := configFetchErr(ctx); err != nil {
		return ConfigApplyResult{}, err
	}
	return planAndWriteConfig(ctx, store, tree, env, opt, log, actor)
}

// planAndWriteConfig plans the fetched tree and, unless a dry run, refused
// or stale, writes it, holding kitMu for just that. A plan that cuts
// projects over runs their steps first (env.Cutover), without kitMu, then
// plans again: it writes only a plan with the same digest, and ends each
// cutover with whether it did (CutoverDone).
func planAndWriteConfig(ctx context.Context, store Store, tree *ConfigTree, env ConfigEnv, opt ConfigApplyOptions, log *slog.Logger, actor string) (ConfigApplyResult, error) {
	kitMu.Lock() // configMu → kitMu → store mu, as every kit writer takes kitMu before the store
	locked := true
	defer func() {
		if locked {
			kitMu.Unlock()
		}
	}()
	plan := planConfigFor(store, tree, env, opt)
	res := ConfigApplyResult{Plan: plan, Source: configSourceLabel(env, opt.Source), Commit: provenanceCommit(opt.Commit)}
	if opt.DryRun {
		return res, nil
	}
	if err := checkPlan(plan, opt.WantDigest); err != nil {
		return res, err
	}
	if len(plan.Cutovers) > 0 && env.Cutover != nil {
		// The steps take minutes (the outbox's drain alone up to 10): no kit
		// push waits on them. configMu still keeps other applies out.
		kitMu.Unlock()
		locked = false
		reports, done, err := runCutovers(ctx, env.Cutover, plan.Cutovers, log)
		applied := false
		defer func() {
			for _, p := range done {
				env.Cutover.CutoverDone(p, applied)
			}
		}()
		if err != nil {
			return res, err
		}
		kitMu.Lock()
		locked = true
		// The steps read the tracker themselves: the re-plan doesn't refuse
		// a rate limit they met.
		replan := env
		replan.CutoverReady = nil
		again := planConfigFor(store, tree, replan, opt)
		if err := checkPlan(again, plan.Digest); err != nil {
			return res, err
		}
		res.Plan, res.Cutovers = again, reports
		res, err = writeConfigPlan(store, env, opt, log, actor, res)
		applied = err == nil
		if applied {
			for _, rep := range reports {
				logCutover(log, rep)
			}
		}
		return res, err
	}
	return writeConfigPlan(store, env, opt, log, actor, res)
}

// planConfigFor plans tree against store.
func planConfigFor(store Store, tree *ConfigTree, env ConfigEnv, opt ConfigApplyOptions) ConfigPlan {
	return PlanConfig(ConfigPlanInput{Tree: tree, Snapshot: store.configSnapshot(), Instances: store.ListInstances(),
		Marks: store.ListConfigMarks(), Env: env, Source: opt.Source, Commit: opt.Commit, Now: opt.Now})
}

// checkPlan refuses a plan with refusals, or whose digest isn't want ("" =
// any).
func checkPlan(plan ConfigPlan, want string) error {
	if len(plan.Refusals) > 0 {
		return fmt.Errorf("%w:\n%s", ErrConfigRefused, strings.Join(plan.Refusals, "\n"))
	}
	if want != "" && want != plan.Digest {
		return ErrConfigPlanChanged
	}
	return nil
}

// writeConfigPlan writes res.Plan to store, holding kitMu.
func writeConfigPlan(store Store, env ConfigEnv, opt ConfigApplyOptions, log *slog.Logger, actor string, res ConfigApplyResult) (ConfigApplyResult, error) {
	plan := res.Plan
	res.Counts = plan.Counts()
	changes := planChanges(plan)
	w := plan.write
	w.ConfigSource = trackedRecord(store, env, opt, changes)
	if !changes {
		// Nothing to apply; still record what moved without changing an
		// object — the .source.yml kits' tracked commits, the config
		// source's commit, the stale marks of unchanged objects: no
		// version, no other mark, no audit entry.
		if meta := (ConfigWrite{Kits: w.Kits, KitObjects: w.KitObjects, Marks: plan.refreshMarks, ConfigSource: w.ConfigSource}); !meta.Empty() {
			if err := store.ApplyConfig(meta); err != nil {
				return res, fmt.Errorf("config apply: write: %w", err)
			}
		}
		return res, nil
	}
	if err := store.ApplyConfig(w); err != nil {
		return res, fmt.Errorf("config apply: write: %w", err)
	}
	if len(w.RemoveKits) > 0 {
		gcKitObjects(store, log)
	}
	res.Applied = true
	logConfigApply(log, actor, env, opt, plan)
	return res, nil
}

// planChanges reports whether plan writes anything beyond re-marking
// unchanged objects. (Every op writes a mark, so plan.write is never empty
// when there are ops; a forgotten mark has no op.)
func planChanges(plan ConfigPlan) bool {
	return ConfigChanges(plan) > 0
}

// ConfigChanges is the number of changes plan makes: its creates, updates,
// deletes and adopts, and its forgotten marks.
func ConfigChanges(plan ConfigPlan) int {
	n := plan.Counts()
	return n[ConfigCreate] + n[ConfigUpdate] + n[ConfigCutover] + n[ConfigDelete] + n[ConfigAdopt] + n[ConfigForget]
}

// configAuditMsgs is each kind's usual admin audit message by action.
var configAuditMsgs = map[string]map[string]string{
	ConfigKindDestination:   {ConfigCreate: "admin destination added", ConfigUpdate: "admin destination added", ConfigDelete: "admin destination removed"},
	ConfigKindModelSpec:     {ConfigCreate: "admin model-spec created", ConfigUpdate: "admin model-spec updated", ConfigDelete: "admin model-spec deleted"},
	ConfigKindAssistantSpec: {ConfigCreate: "admin assistant spec created", ConfigUpdate: "admin assistant spec updated", ConfigDelete: "admin assistant spec deleted"},
	ConfigKindUser:          {ConfigCreate: "admin user created", ConfigUpdate: "admin user updated", ConfigDelete: "admin user removed"},
	ConfigKindConnection:    {ConfigCreate: "admin connection created", ConfigUpdate: "admin connection cred set", ConfigDelete: "admin connection removed"},
	ConfigKindKit:           {ConfigCreate: "admin kit pushed", ConfigUpdate: "admin kit pushed", ConfigDelete: "admin kit removed"},
	ConfigKindProject:       {ConfigCreate: "admin project created", ConfigUpdate: "admin project updated", ConfigCutover: "admin project updated", ConfigDelete: "admin project removed"},
	ConfigKindRole:          {ConfigCreate: "admin role put", ConfigUpdate: "admin role put", ConfigDelete: "admin role removed"},
	ConfigKindJamContext:    {ConfigCreate: "admin jam context set", ConfigUpdate: "admin jam context set", ConfigDelete: "admin jam context set"},
	ConfigKindJamNotes:      {ConfigCreate: "admin jam notes set", ConfigUpdate: "admin jam notes set", ConfigDelete: "admin jam notes set"},
}

// logConfigApply writes the apply's audit: one "config applied" entry with
// the source, commit, counts and operator, then each written object's
// usual admin entry with via=config. Names only, never values.
func logConfigApply(log *slog.Logger, actor string, env ConfigEnv, opt ConfigApplyOptions, plan ConfigPlan) {
	if log == nil {
		return
	}
	source := configSourceLabel(env, opt.Source)
	n := plan.Counts()
	log.Info("config applied", "operator", actor, "source", source, "commit", opt.Commit,
		"created", n[ConfigCreate], "updated", n[ConfigUpdate], "cut-over", n[ConfigCutover], "deleted", n[ConfigDelete],
		"adopted", n[ConfigAdopt], "forgotten", n[ConfigForget], "unchanged", n[ConfigUnchanged])
	for _, op := range plan.Ops {
		if msg, ok := configAuditMsgs[op.Kind][op.Action]; ok {
			log.Info(msg, "operator", actor, "via", "config", "kind", op.Kind, "name", op.Name)
		}
	}
}
