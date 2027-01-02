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

// KitSourceUnreachableAfter is how many checks in a row must fail to
// resolve a kit's source before kit.source.unreachable opens: one network
// blip is ridden out.
const KitSourceUnreachableAfter = 2

// kitRef is what one resolve answers for: a repo and a ref (the dir does not
// change the commit).
type kitRef struct{ repo, ref string }

// kitCheck is the last check of one kit: its tracked source as it was then
// (commit included) and what its ref resolved to, or the error and how many
// checks of that same source failed in a row.
type kitCheck struct {
	src    KitSource
	commit string
	err    error
	fails  int
}

// KitSourceChecker raises kit.source.behind and kit.source.unreachable for
// the tracked kits. Resolve resolves every tracked (repo, ref) once; Evaluate
// reconciles both kinds against the store as it is now and the last check,
// without the network, so a sync, untrack or removal clears its condition at
// the next Evaluate. It never syncs.
type KitSourceChecker struct {
	Store      Store
	Resolver   KitResolver
	Conditions *condition.Tracker

	mu     sync.Mutex
	checks map[string]kitCheck // by kit name: the last Resolve's
	evalMu sync.Mutex          // serializes Evaluate, so an older view never reconciles after a newer one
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

// Resolve resolves each tracked kit's (repo, ref) once, records each kit's
// check (replacing the last ones), and then runs Evaluate.
func (c *KitSourceChecker) Resolve(ctx context.Context) {
	type answer struct {
		commit string
		err    error
	}
	answers := map[kitRef]answer{}
	c.mu.Lock()
	prev := c.checks
	c.mu.Unlock()
	checks := map[string]kitCheck{}
	for _, k := range trackedKits(c.Store) {
		r := kitRef{k.Source.Repo, k.Source.Ref}
		a, done := answers[r]
		if !done {
			commit, err := c.Resolver.Resolve(ctx, gitsource.Source{Repo: r.repo, Ref: r.ref})
			if ctx.Err() != nil {
				return // shutting down: keep the last checks and conditions
			}
			a = answer{commit, err}
			answers[r] = a
		}
		ch := kitCheck{src: *k.Source, commit: a.commit, err: a.err}
		if a.err != nil {
			ch.fails = 1
			if p, ok := prev[k.Name]; ok && p.err != nil && p.src.Repo == r.repo && p.src.Ref == r.ref {
				ch.fails = p.fails + 1
			}
		}
		checks[k.Name] = ch
	}
	c.mu.Lock()
	c.checks = checks
	c.mu.Unlock()
	c.Evaluate()
}

// Evaluate reconciles both kinds from the last checks: behind (info) for a
// tracked kit whose ref resolved to a commit other than its tracked one;
// unreachable (warning) for one whose source failed to resolve
// KitSourceUnreachableAfter checks in a row. A kit that is untracked,
// removed, current, or whose tracked source (commit included: a sync) changed
// since its check has neither until the next check. Texts name the kit, the
// source (no credential: a kit source never holds one) and commits; an error
// is gitsource's redacted text, redacted again.
func (c *KitSourceChecker) Evaluate() {
	c.evalMu.Lock()
	defer c.evalMu.Unlock()
	c.mu.Lock()
	checks := c.checks
	c.mu.Unlock()
	var behind, unreachable []condition.Condition
	for _, k := range trackedKits(c.Store) {
		r, ok := checks[k.Name]
		if !ok || r.src != *k.Source {
			continue
		}
		src := gitsource.Source{Repo: k.Source.Repo, Dir: k.Source.Dir, Ref: k.Source.Ref}.String()
		if r.err != nil {
			if r.fails < KitSourceUnreachableAfter {
				continue
			}
			unreachable = append(unreachable, condition.Condition{Key: condition.Key(KitSourceUnreachableKind, k.Name), Severity: condition.Warning,
				Summary: fmt.Sprintf("kit %s: Jam can't resolve its tracked source", k.Name),
				Detail:  fmt.Sprintf("resolving %s failed %d checks in a row: %s", src, r.fails, gitsource.Redact(r.err.Error())),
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

// Run resolves now and every `every` (runtime.kit-source-check-interval) in
// one goroutine, and evaluates every `evaluate` (ConfigChecksEvery in serve)
// in another, so a slow resolve never holds up the evaluation, until ctx
// ends. every <= 0 turns the checks off: Run clears every open condition of
// both kinds (they survive restarts) and returns.
func (c *KitSourceChecker) Run(ctx context.Context, every, evaluate time.Duration, log *slog.Logger) {
	if c.Conditions == nil {
		return
	}
	if every <= 0 {
		c.Conditions.Reconcile(KitSourceBehindKind, nil)
		c.Conditions.Reconcile(KitSourceUnreachableKind, nil)
		return
	}
	if log != nil {
		log.Info("Jam kit source checks: resident", "interval", every)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		resolve := time.NewTicker(every)
		defer resolve.Stop()
		for {
			c.Resolve(ctx)
			select {
			case <-ctx.Done():
				return
			case <-resolve.C:
			}
		}
	}()
	defer wg.Wait()
	eval := time.NewTicker(evaluate)
	defer eval.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-eval.C:
			c.Evaluate()
		}
	}
}
