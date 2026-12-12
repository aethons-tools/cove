package agentrun

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/aethons-tools/cove/internal/jam/snippet"
)

// ConnectorSource fetches the studio's current connector (GET /connector).
type ConnectorSource interface {
	Fetch(ctx context.Context) (snippet.Connector, error)
}

// GitRouter rewrites the global git config when the connector's git route,
// target or host changes: newTarget (e.g. https://github.com/) →
// newBase+newRoute (no rewrite when newRoute is ""), dropping oldBase+oldRoute's
// rewrite; the credential helper is scoped to newBase iff newRoute != "", and
// dropped from oldBase when it moves or goes. A base is the connector's
// GitBase: the Jam's own, or https://<GitHost> for an endpoint on a subdomain.
type GitRouter interface {
	Route(oldBase, oldRoute, newBase, newRoute, newTarget string) error
}

// ConnectorConfig turns on the per-turn connector refresh. Nil Config.Connector
// (an older launcher that sets no JAM_BASE_URL) keeps today's behavior: every
// spawn inherits jam-studio-agent's env.
type ConnectorConfig struct {
	Source  ConnectorSource
	Git     GitRouter // nil → execGit
	BaseURL string    // https://<jam host>
	Token   string    // the identity token; expanded in memory, never logged
	Initial snippet.Connector
	Environ func() []string // nil → os.Environ
}

// HTTPConnectorSource is the production ConnectorSource: snippet.Fetch through
// the cove's proxy (http.ProxyFromEnvironment via the default transport) with
// the system trust store.
func HTTPConnectorSource(baseURL, token string) ConnectorSource {
	return httpSource{hc: &http.Client{Timeout: 10 * time.Second}, base: baseURL, token: token}
}

type httpSource struct {
	hc          *http.Client
	base, token string
}

func (s httpSource) Fetch(ctx context.Context) (snippet.Connector, error) {
	return snippet.FetchContext(ctx, s.hc, s.base, s.token)
}

// connectorRefresher applies the current connector before each agent spawn. It
// is single-goroutine (Run's turn loop) — no locking.
type connectorRefresher struct {
	cfg      ConnectorConfig
	log      *slog.Logger
	last     snippet.Connector // last applied (initially the raise-time one)
	route    string            // git route currently configured
	target   string            // its GitTarget ("" = the github.com default)
	host     string            // its GitHost ("" = the Jam host)
	reported string            // last fingerprint reported up
}

func newConnectorRefresher(cfg ConnectorConfig, log *slog.Logger) *connectorRefresher {
	if cfg.Git == nil {
		cfg.Git = execGit{}
	}
	if cfg.Environ == nil {
		cfg.Environ = os.Environ
	}
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &connectorRefresher{cfg: cfg, log: log, last: cfg.Initial, route: cfg.Initial.GitRoute, target: cfg.Initial.GitTarget, host: cfg.Initial.GitHost}
}

// prepare fetches the current connector (falling back to the last applied one
// on any error), applies its git route, target and host if any differs from the one configured
// (so a failed rewrite is retried every turn, fetch failure or not), and returns
// the spawn env, the fingerprint of what is actually in effect, and whether that
// fingerprint is new since the last report. Logs carry key counts and
// fingerprints, never values.
func (r *connectorRefresher) prepare(ctx context.Context) (env []string, fp string, changed bool) {
	cur, err := r.cfg.Source.Fetch(ctx)
	if err != nil {
		r.log.Warn("agentrun: connector refresh failed; using the last applied connector", "err", err.Error())
		cur = r.last
	}
	if cur.GitRoute != r.route || cur.GitTarget != r.target || cur.GitHost != r.host {
		oldBase := snippet.Connector{GitHost: r.host}.GitBase(r.cfg.BaseURL)
		if gerr := r.cfg.Git.Route(oldBase, r.route, cur.GitBase(r.cfg.BaseURL), cur.GitRoute, cur.RewriteTarget()); gerr != nil {
			// Env still applies; the route is retried next turn (r.route unchanged).
			r.log.Warn("agentrun: git route refresh failed", "err", gerr.Error())
		} else {
			r.route, r.target, r.host = cur.GitRoute, cur.GitTarget, cur.GitHost
		}
	}
	env = r.spawnEnv(cur)
	r.last = cur
	// Report what is in effect: cur's env with the route git actually has, so a
	// failed rewrite shows as stale in Jam rather than ok.
	applied := cur
	applied.GitRoute, applied.GitTarget, applied.GitHost = r.route, r.target, r.host
	fp = snippet.Fingerprint(applied)
	if fp != r.reported {
		r.log.Info("agentrun: connector applied", "fingerprint", fp[:12], "env_keys", len(cur.Env))
		r.reported, changed = fp, true
	}
	return env, fp, changed
}

// changed re-fetches the connector and reports whether it (or its model spec)
// differs from the one the last spawn applied, so an open episode is restarted
// on it (usage/jam-studio-agent/open-episode.md#wakes-into-an-open-episode). Nothing is applied. A failed fetch is logged
// and reports no change: the open episode is kept.
func (r *connectorRefresher) changed(ctx context.Context) bool {
	cur, err := r.cfg.Source.Fetch(ctx)
	if err != nil {
		r.log.Warn("agentrun: connector refresh failed; keeping the open episode", "err", err.Error())
		return false
	}
	return snippet.Fingerprint(cur) != snippet.Fingerprint(r.last)
}

// spawnEnv is jam-studio-agent's env minus every key the raise-time (Initial) or
// previous connector owned, or the current one sets (incl. the identity-token vars Expand re-emits with
// the same value), plus the current connector expanded in memory — so a key a
// destination dropped is gone, and no key appears twice.
func (r *connectorRefresher) spawnEnv(cur snippet.Connector) []string {
	exp := cur.Expand(r.cfg.BaseURL, r.cfg.Token)
	owned := map[string]bool{}
	// Initial's keys are always owned: jam-studio-agent's process env carries the
	// raise-time values for its whole lifetime, so a key dropped later must stay
	// stripped on every subsequent turn, not just the turn it was dropped.
	for k := range r.cfg.Initial.Env {
		owned[k] = true
	}
	for k := range r.last.Env {
		owned[k] = true
	}
	for k := range exp {
		owned[k] = true
	}
	var env []string
	for _, kv := range r.cfg.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if !owned[k] {
			env = append(env, kv)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(exp)) {
		env = append(env, k+"="+exp[k])
	}
	return env
}

// execGit is the production GitRouter: `git config --global` via argv (no shell),
// with the keys snippet.Connector.GitConfig renders at raise.
type execGit struct{}

func (execGit) Route(oldBase, oldRoute, newBase, newRoute, newTarget string) error {
	if oldRoute != "" {
		if err := gitUnset(snippet.GitRewriteKey(oldBase, oldRoute)); err != nil {
			return err
		}
	}
	if newRoute == "" || oldBase != newBase {
		if err := gitUnset(snippet.GitHelperKey(oldBase)); err != nil || newRoute == "" {
			return err
		}
	}
	if err := exec.Command("git", "config", "--global", snippet.GitRewriteKey(newBase, newRoute), newTarget).Run(); err != nil {
		return err
	}
	return exec.Command("git", "config", "--global", snippet.GitHelperKey(newBase), snippet.GitHelper()).Run()
}

// gitUnset removes every value of key; exit 5 (key absent) is fine.
func gitUnset(key string) error {
	if err := exec.Command("git", "config", "--global", "--unset-all", key).Run(); err != nil && !isExit(err, 5) {
		return err
	}
	return nil
}

func isExit(err error, code int) bool {
	var ee *exec.ExitError
	return errors.As(err, &ee) && ee.ExitCode() == code
}
