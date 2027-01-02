package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/mint"
	"github.com/aethons-tools/cove/internal/runner"
	"github.com/aethons-tools/cove/internal/secret"
	"github.com/aethons-tools/cove/internal/secretstore"
	"github.com/aethons-tools/cove/internal/usersecret"
)

// openSecretStores builds the stores serve asks for credentials, in order
// (the architecture book's secret-stores.md), each read through
// health so its failures raise secret-store:<store>. A file that doesn't load
// at startup fails serve.
func openSecretStores(cfg serveConfig, r runner.Runner, health *jam.StoreHealth) (secretstore.Chain, error) {
	chain, err := secretstore.Open(cfg.secretStores(), secretstore.Deps{
		Runner: r,
		Mint: func(g map[string]usersecret.Source) usersecret.MintExpander {
			return mint.Expander(r, g, "")
		},
		Report: health.Load,
	})
	if err != nil {
		if len(cfg.SecretStores) == 0 {
			// The one store is credentials-file's: name it as before
			// secret-stores, not as the store it makes.
			if inner := errors.Unwrap(err); inner != nil {
				err = inner
			}
			return nil, fmt.Errorf("credentials file: %w", err)
		}
		return nil, fmt.Errorf("secret-stores: %w", err)
	}
	// A gcp store's cred is read from the file stores at each use; a cred
	// no file store has fails serve here.
	ctx, cancel := context.WithTimeout(context.Background(), jam.StoreLookupTimeout)
	defer cancel()
	if err := secretstore.BindGCPCreds(ctx, chain); err != nil {
		return nil, fmt.Errorf("secret-stores: %w", err)
	}
	return chain, nil
}

// watchSecretStores runs each store that checks its source in the background
// until ctx is done.
func watchSecretStores(ctx context.Context, chain secretstore.Chain) {
	for _, st := range chain {
		if w, ok := st.(secretstore.Watcher); ok {
			go w.Watch(ctx)
		}
	}
}

// specPlanner is a store that can say how it resolves a name without
// resolving it (the file store), so the startup check runs no command.
type specPlanner interface {
	Plan(name string) (secret.Spec, bool, error)
}

// unwrapper is a store wrapped by jam.WatchStores.
type unwrapper interface{ Unwrap() secretstore.Store }

// missingReporter is a store that can say its file was not found (the file
// store).
type missingReporter interface{ Missing() bool }

func plannerOf(st secretstore.Store) (specPlanner, bool) { return storeAs[specPlanner](st) }

// storeAs is st, or the store it wraps, as a T.
func storeAs[T any](st secretstore.Store) (T, bool) {
	for {
		if t, ok := st.(T); ok {
			return t, true
		}
		u, ok := st.(unwrapper)
		if !ok {
			var zero T
			return zero, false
		}
		st = u.Unwrap()
	}
}

// has reports whether a store of chain has name, asking them in order as a
// lookup does. A file store is only planned: a command: source doesn't run.
// With probe, a store that can say whether it has a name without reading it
// (a gcp store) is asked that way, so it doesn't hold the value.
func has(ctx context.Context, chain secretstore.Chain, name string, probe bool) (bool, error) {
	for _, st := range chain {
		var ok bool
		var err error
		if p, isPlanner := plannerOf(st); isPlanner {
			_, ok, err = p.Plan(name)
		} else if pr, isProber := storeAs[secretstore.Prober](st); probe && isProber {
			ok, err = pr.Exists(ctx, name)
		} else {
			_, ok, err = st.Lookup(ctx, name)
		}
		if err != nil {
			return false, &secretstore.StoreError{Store: st.Name(), Credential: name, Err: err}
		}
		if ok {
			return true, nil
		}
	}
	return false, nil
}

// storeHas is has as a predicate for the admin writes' credential check: a
// store that fails to answer counts as not having the name (fail closed),
// and is logged by store and name only. The config plan asks storeLookup.
// With probe (a config branch's edits, which may never be applied), a gcp
// store is probed, so it doesn't hold the value.
func storeHas(chain secretstore.Chain, log *slog.Logger, probe bool) func(string) bool {
	return func(name string) bool {
		ctx, cancel := context.WithTimeout(context.Background(), jam.StoreLookupTimeout)
		defer cancel()
		ok, err := has(ctx, chain, name, probe)
		if err != nil {
			log.Warn("secret store lookup failed", "credential", name, "reason", err.Error())
		}
		return ok
	}
}

// storeLookup is has for the config plan's credential check
// (jam.ConfigEnv.CredLookup): it logs a store's failure with its error, and
// the plan refuses the name naming only the store. The plan gives every lookup
// its one deadline. It probes, so a plan that is never applied leaves no value
// held.
func storeLookup(chain secretstore.Chain, log *slog.Logger) func(context.Context, string) (bool, error) {
	return func(ctx context.Context, name string) (bool, error) {
		ok, err := has(ctx, chain, name, true)
		if err != nil {
			log.Warn("secret store lookup failed", "credential", name, "reason", err.Error())
		}
		return ok, err
	}
}

// checkDemandedCredentials fails closed on a name listed under credentials:
// that no store has, naming the stores asked, or the file of a file store
// whose file was not found.
func checkDemandedCredentials(cfg serveConfig, chain secretstore.Chain) error {
	ctx, cancel := context.WithTimeout(context.Background(), jam.StoreLookupTimeout)
	defer cancel()
	var missing []string
	for _, name := range cfg.demandedCredentials() {
		ok, err := has(ctx, chain, name, false)
		if err != nil {
			return err
		}
		if !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		// A file store whose file doesn't exist is named as that, so the
		// operator looks for the file, not for a key in it.
		var notFound []error
		for i, sc := range cfg.secretStores() {
			if sc.Kind != secretstore.KindFile || i >= len(chain) {
				continue
			}
			if m, ok := storeAs[missingReporter](chain[i]); ok && m.Missing() {
				p := sc.FilePath(nil)
				if abs, err := filepath.Abs(p); err == nil {
					p = abs
				}
				notFound = append(notFound, fmt.Errorf("credentials file not found: %s", p))
			}
		}
		if len(notFound) > 0 {
			return errors.Join(notFound...)
		}
		var asked []string
		for _, sc := range cfg.secretStores() {
			if sc.Kind == secretstore.KindFile {
				asked = append(asked, sc.Name+" ("+sc.FilePath(nil)+")")
			} else {
				asked = append(asked, sc.Name)
			}
		}
		return fmt.Errorf("credential(s) demanded in the serve config but no secret store has them (asked %s): %s",
			strings.Join(asked, ", "), strings.Join(missing, ", "))
	}
	return nil
}

// plannedSpecs is how the file stores resolve the demanded credentials, for
// warnPreRenameCredentialCommands. Names a file store doesn't have, or can't
// plan, are left out.
func plannedSpecs(cfg serveConfig, chain secretstore.Chain) map[string]secret.Spec {
	out := map[string]secret.Spec{}
	for _, name := range cfg.demandedCredentials() {
		for _, st := range chain {
			p, ok := plannerOf(st)
			if !ok {
				continue
			}
			if spec, ok, err := p.Plan(name); err == nil && ok {
				out[name] = spec
				break
			}
		}
	}
	return out
}
