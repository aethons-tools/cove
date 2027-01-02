package jam

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aethons-tools/cove/internal/jam/condition"
	"github.com/aethons-tools/cove/internal/jam/gitsource"
)

// KitSourceBehindKind is the condition kind of a tracked kit whose source's
// ref has moved past the kit's tracked commit (kit.source.behind:<name>).
const KitSourceBehindKind = "kit.source.behind"

// KitSourceUnreachableKind is the condition kind of a tracked kit whose
// source Jam could not resolve: the repo can't be reached or authenticated,
// or the ref is gone (kit.source.unreachable:<name>).
const KitSourceUnreachableKind = "kit.source.unreachable"

// DefaultKitSourceCheckEvery is runtime.kit-source-check-interval's default:
// how often the KitSourceChecker resolves the tracked sources.
const DefaultKitSourceCheckEvery = 15 * time.Minute

// KitResolver resolves a kit source's ref to a commit; *gitsource.Fetcher
// implements it (with its credentials and redacted errors).
type KitResolver interface {
	Resolve(ctx context.Context, src gitsource.Source) (string, error)
}

// kitRef is what one resolve answers for: a repo and a ref (the dir does not
// change the commit).
type kitRef struct{ repo, ref string }

// kitResolution is the last resolve of a kitRef: the commit, or the error.
type kitResolution struct {
	commit string
	err    error
}

// KitSourceChecker raises kit.source.behind and kit.source.unreachable for
// the tracked kits. Resolve resolves every tracked (repo, ref) once; Evaluate
// reconciles both kinds against the store as it is now and the last
// resolutions, without the network, so a sync, untrack or removal clears its
// condition at the next Evaluate. It never syncs.
type KitSourceChecker struct {
	Store      Store
	Resolver   KitResolver
	Conditions *condition.Tracker

	mu   sync.Mutex
	last map[kitRef]kitResolution // the last Resolve's answers
}

// trackedKits is every kit with a tracked source, by name.
func trackedKits(store Store) []Kit {
	var out []Kit
	for _, k := range store.ListKits() {
		if k.Source != nil {
			out = append(out, k)
		}
	}
	slices.SortFunc(out, func(a, b Kit) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// Resolve resolves each tracked kit's (repo, ref) once, replacing the last
// resolutions, and then runs Evaluate.
func (c *KitSourceChecker) Resolve(ctx context.Context) {
	got := map[kitRef]kitResolution{}
	for _, k := range trackedKits(c.Store) {
		r := kitRef{k.Source.Repo, k.Source.Ref}
		if _, done := got[r]; done {
			continue
		}
		commit, err := c.Resolver.Resolve(ctx, gitsource.Source{Repo: r.repo, Ref: r.ref})
		if ctx.Err() != nil {
			return // shutting down: keep the last resolutions and conditions
		}
		got[r] = kitResolution{commit, err}
	}
	c.mu.Lock()
	c.last = got
	c.mu.Unlock()
	c.Evaluate()
}

// Evaluate reconciles both kinds from the last resolutions: behind (info) for
// a tracked kit whose (repo, ref) resolved to a commit other than its tracked
// one; unreachable (warning) for one whose resolve failed. A kit that is
// untracked, removed, current, or not yet resolved (its source changed since
// the last Resolve) has neither. Texts name the kit, the source (no
// credential: a kit source never holds one) and commits; an error is
// gitsource's redacted text, redacted again.
func (c *KitSourceChecker) Evaluate() {
	c.mu.Lock()
	last := c.last
	c.mu.Unlock()
	var behind, unreachable []condition.Condition
	for _, k := range trackedKits(c.Store) {
		r, ok := last[kitRef{k.Source.Repo, k.Source.Ref}]
		if !ok {
			continue
		}
		src := gitsource.Source{Repo: k.Source.Repo, Dir: k.Source.Dir, Ref: k.Source.Ref}.String()
		if r.err != nil {
			unreachable = append(unreachable, condition.Condition{Key: condition.Key(KitSourceUnreachableKind, k.Name), Severity: condition.Warning,
				Summary: fmt.Sprintf("kit %s: Jam can't resolve its tracked source", k.Name),
				Detail:  fmt.Sprintf("resolving %s failed: %s", src, gitsource.Redact(r.err.Error())),
				Fix:     fmt.Sprintf("check the repo is reachable and a kits.git credential covers it, and that the ref exists; or stop tracking it: jam kit untrack %s", k.Name)})
			continue
		}
		if r.commit == k.Source.Commit {
			continue
		}
		// The summary stays fixed while the source keeps moving: it is a
		// label of jam_attention_condition. The commits go in Detail.
		behind = append(behind, condition.Condition{Key: condition.Key(KitSourceBehindKind, k.Name), Severity: condition.Info,
			Summary: fmt.Sprintf("kit %s is behind its tracked source", k.Name),
			Detail:  fmt.Sprintf("%s is at commit %s; the kit is at %s", src, r.commit, cmp.Or(k.Source.Commit, "no commit")),
			Fix:     fmt.Sprintf("jam kit sync %s to take the new commit, or jam kit untrack %s to stop following it", k.Name, k.Name)})
	}
	c.Conditions.Reconcile(KitSourceBehindKind, behind)
	c.Conditions.Reconcile(KitSourceUnreachableKind, unreachable)
}

// Run resolves now and every `every` (runtime.kit-source-check-interval),
// and evaluates every `evaluate` in between (ConfigChecksEvery in serve),
// until ctx ends. every <= 0 disables it: Run returns at once.
func (c *KitSourceChecker) Run(ctx context.Context, every, evaluate time.Duration, log *slog.Logger) {
	if every <= 0 || c.Conditions == nil {
		return
	}
	if log != nil {
		log.Info("Jam kit source checks: resident", "interval", every)
	}
	resolve := time.NewTicker(every)
	defer resolve.Stop()
	eval := time.NewTicker(evaluate)
	defer eval.Stop()
	c.Resolve(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-resolve.C:
			c.Resolve(ctx)
		case <-eval.C:
			c.Evaluate()
		}
	}
}
