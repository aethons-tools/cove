package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/browserauth"
	"github.com/aethons-tools/cove/internal/jam/configrepo"
	"github.com/aethons-tools/cove/internal/jam/gitsource"
	"github.com/aethons-tools/cove/internal/jam/preview"
	"github.com/aethons-tools/cove/internal/jam/sessionevents"
	"github.com/aethons-tools/cove/internal/secretstore"
	"github.com/aethons-tools/cove/internal/wakeon"
	"gopkg.in/yaml.v3"
)

// credSpec is the YAML shape for one serve-config credentials: entry. The
// strategy (Command/Value) is the removed inline form, kept only so
// validateCredentials can refuse it; Exchange is the one setting a demand may
// carry — how Jam uses the supplied value (credExchangeGCP), never the value.
type credSpec struct {
	Command  []string `yaml:"command"`
	Value    string   `yaml:"value"`
	Exchange string   `yaml:"exchange"`
}

// credExchangeGCP marks a credential whose supplied value is a Google
// credentials JSON: the broker exchanges it for short-lived GCP access tokens
// (jam.GCPTokenResolver), and that token is what a destination applies.
const credExchangeGCP = "gcp"

// devIdentityConfig names the user dev-identity impersonates. The
// pre-registry form {project, human} is accepted as the user named human.
type devIdentityConfig struct {
	User              string `yaml:"user"`
	DeprecatedProject string `yaml:"project"`
	DeprecatedHuman   string `yaml:"human"`
}

// serveConfig is the on-disk config for `jam serve`.
type serveConfig struct {
	// DisplayName names this Jam in the admin UI: the title bar reads
	// "<name> Jam" (its brand). Optional; one line, at
	// most 64 characters, trimmed.
	DisplayName string `yaml:"display-name"`
	// OperatorNotes is the Jam's operator notes. Serve ignores it: a config
	// apply takes it from the followed repo's jam.yml into the store.
	OperatorNotes string `yaml:"operator-notes"`
	Listen        string `yaml:"listen"`
	AdminListen   string `yaml:"admin-listen"`
	// UIHosts are extra Host values accepted for the browser UI on a loopback
	// connection, beyond the loopback literals (127.0.0.1/::1/localhost). Set a
	// custom loopback-bound hostname here (e.g. jam.local.example); otherwise
	// the UI refuses it, defeating DNS-rebinding attempts.
	UIHosts []string `yaml:"ui-hosts"`
	// UIOrigins are extra exact origins (scheme://host[:port]) the browser UI's
	// CSRF write check accepts besides the request's own Host — e.g. the
	// a proxy on another address (http://localhost:8090) fronting the admin listener.
	UIOrigins []string `yaml:"ui-origins"`
	// DevIdentity — DEV ONLY: loopback browser requests to /app act as
	// this user with no login (see browserauth.DevIdentity). serve
	// refuses it unless admin-listen is loopback.
	DevIdentity *devIdentityConfig `yaml:"dev-identity"`
	TLS         tlsFiles           `yaml:"tls"`
	AdminTLS    tlsFiles           `yaml:"admin-tls"`
	// Store, IntercomLog and SessionEventsDir are REMOVED file backends
	// (Postgres-only Jam, the architecture book's serve.md). They are kept only so
	// validateStorage can reject a config that still sets them.
	Store            string `yaml:"store"`
	IntercomLog      string `yaml:"intercom-log"`
	SessionEventsDir string `yaml:"session-events-dir"`
	// StateDir holds Jam's remaining file state (relay cursors and
	// markers — no Postgres equivalent yet). Empty → jamStateDir().
	StateDir string `yaml:"state-dir"`
	// SessionEventsRetention bounds how long session events are kept: "<N>d"
	// or a Go duration; empty keeps forever.
	SessionEventsRetention string `yaml:"session-events-retention"`
	// StorePostgres is required: Postgres is Jam's only store backend. The DB password is never inline — it is a
	// named credential resolved on the host in memory (see password-cred).
	StorePostgres *storePostgresConfig `yaml:"store-postgres"`
	// CredentialsFile is the protected supply file that resolves each demanded
	// credential's strategy (value/command/global/mint). Empty => the XDG default
	// (~/.config/jam/credentials.yml). Strategies never live in this serve
	// config — see the architecture book's credentials.md.
	CredentialsFile string              `yaml:"credentials-file"`
	Credentials     map[string]credSpec `yaml:"credentials"`
	// SecretStores is the ordered list of stores that supply credentials
	// (the architecture book's secret-stores.md). Empty => one
	// file store, local, at credentials-file; set, it refuses credentials-file.
	SecretStores []secretstore.Config `yaml:"secret-stores"`
	// Pool, when set, enables the subscription-OAuth account pool: the anthropic
	// destination's cred (cred-name) is resolved from the pool by cove identity,
	// coves are seeded in subscription mode, and a background refresher rotates
	// pool tokens. Absent ⇒ the anthropic destination keeps its configured
	// (x-api-key/federated) credential and coves launch in API-key mode.
	Pool *poolConfig `yaml:"pool"`

	// Metrics, when set, serves the operator-attention exposition at /metrics
	// on the broker listener, gated on a scrape token (a demanded credential).
	// See the architecture book's monitoring.md.
	Metrics *metricsConfig `yaml:"metrics"`
	// SSH, when set, enables studio SSH collaboration: Jam's SSH user CA (an
	// ed25519 private key, a demanded credential) issues short-lived certs
	// that every raised studio's sshd trusts. Absent ⇒ SSH collaboration off.
	// See the architecture book's serve.md.
	SSH *sshConfig `yaml:"ssh"`
	// Kits configures git access for kit sources: credentials by URL prefix.
	// Absent ⇒ only anonymous public repos can be imported. See
	// the architecture book's serve.md.
	Kits *kitsConfig `yaml:"kits"`
	// Config names the config repo the Jam follows (config.github): git is
	// the only source of its configuration. See the architecture book's serve.md and
	// config-git-sources.md.
	Config *configRepoConfig `yaml:"config"`
	// Blobs enables attachments: an S3-compatible bucket (the architecture book's attachments.md).
	Blobs *blobsConfig `yaml:"blobs"`
	// Previews, when set, serves studio previews at <name>--<label>.<domain>
	// (and the login host jam.<domain>) on the admin listener, with its own
	// wildcard cert picked by SNI. Absent ⇒ previews off. See
	// the architecture book's previews.md.
	Previews *previewsConfig `yaml:"previews"`
	// Destinations, when set, serves destination endpoints that have a
	// subdomain at <subdomain>.<domain> on the cove-facing listener, with
	// their own wildcard cert picked by SNI. Absent ⇒ no endpoint may have a
	// subdomain. See the architecture book's serve.md.
	Destinations *destinationsConfig `yaml:"destinations"`
	OperatorAuth struct {
		OIDC *struct {
			Issuer          string `yaml:"issuer"`
			Audience        string `yaml:"audience"`
			RequireScope    string `yaml:"require-scope"`
			DeviceClientID  string `yaml:"device-client-id"`
			DeviceScope     string `yaml:"device-scope"`
			BrowserClientID string `yaml:"browser-client-id"`
			BrowserScope    string `yaml:"browser-scope"`
		} `yaml:"oidc"`
	} `yaml:"operator-auth"`
	Runtime struct {
		Listen            string `yaml:"listen"`
		LeaseTTL          string `yaml:"lease-ttl"`
		ReconcileInterval string `yaml:"reconcile-interval"`
		// PluginCheckInterval is how often Jam resolves model-spec plugins
		// again (pluginCheckInterval).
		PluginCheckInterval string `yaml:"plugin-check-interval"`
		// KitSourceCheckInterval is how often Jam resolves the tracked kit
		// sources for kit.source.behind (kitSourceCheckInterval).
		KitSourceCheckInterval string `yaml:"kit-source-check-interval"`
		// Launcher only detects the removed runtime.launcher block, which
		// parseServeConfig refuses (errRuntimeLauncherRemoved).
		Launcher       yaml.Node       `yaml:"launcher"`
		StudioManagers bool            `yaml:"studio-managers"` // accept remote Studio Manager connections
		Dispatch       *dispatchConfig `yaml:"dispatch"`
		// Requisitioner and Dispatcher (its pre-rename name) only detect
		// the removed runtime.requisitioner block, which parseServeConfig
		// refuses (errRuntimeRequisitionerRemoved).
		Requisitioner yaml.Node `yaml:"requisitioner"`
		Dispatcher    yaml.Node `yaml:"dispatcher"`
		// Discord only detects the removed runtime.discord block, which
		// serve ignores with a warning (ignoredDiscord).
		Discord    yaml.Node         `yaml:"discord"`
		Push       *pushConfig       `yaml:"push"`
		SignalHub  *signalHubConfig  `yaml:"signal-hub"`
		Wake       *wakeConfig       `yaml:"wake"`
		AgentWakes *agentWakesConfig `yaml:"agent-wakes"`
		// EscalationPollInterval is how often the escalation engine checks
		// waiting sessions.
		EscalationPollInterval string `yaml:"escalation-poll-interval"`
	} `yaml:"runtime"`

	// deprecated lists the {old, new} key pairs parseServeConfig folded from a
	// deprecated alias (Harbor → Jam rename); serve warns once for each. See
	// the architecture book's renamed-from-harbor.md.
	deprecated [][2]string
	// staleDestinations is set when destinations: was a list of destination
	// definitions (destinationsConfig.list): ignored, and serve warns.
	staleDestinations bool
}

// wakeConfig configures the resident wake-on engine (internal/wakeon), which
// always runs (the Postgres message log is always present).
// Each field is optional; unset, the engine's default applies.
type wakeConfig struct {
	PollInterval string `yaml:"poll-interval"`
	WaitMax      string `yaml:"wait-max"`
	WarmTimeout  string `yaml:"warm-timeout"`
	// CollabHoldMax caps how long open SSH or preview tunnels hold a waiting
	// studio's timers; unset = wakeon.DefaultCollabHoldMax, 0 = no cap.
	CollabHoldMax string `yaml:"collaboration-hold-max"`
	// NotWakingAfter is how long a standing session's message may wait
	// without a turn before Jam raises standing.not-waking for it; unset =
	// wakeon.DefaultNotWakingAfter, 0 = off.
	NotWakingAfter string `yaml:"not-waking-after"`
	// DeprecatedSessionWakeLimit is runtime.agent-wakes.count's old name,
	// accepted with a warning (both set is an error); parseServeConfig folds
	// it into AgentWakes and clears it.
	DeprecatedSessionWakeLimit *int `yaml:"session-wake-limit"`
}

// agentWakesConfig is the agent-to-agent limit (conversations.adoc#rate-limit):
// session messages stop waking sessions in a conversation once its last
// Count messages are all session-authored and all within Window.
type agentWakesConfig struct {
	// Count is the run of session messages; unset = 8, 0 = session
	// messages never wake sessions.
	Count *int `yaml:"count"`
	// Window is how close together the run must be; unset = 10m.
	Window string `yaml:"window"`
}

// runtime.agent-wakes' defaults.
const (
	defaultAgentWakeCount  = 8
	defaultAgentWakeWindow = 10 * time.Minute
)

// agentWakes resolves runtime.agent-wakes (Count 0: session wakes off).
func (c serveConfig) agentWakes() wakeon.AgentWakes {
	a := wakeon.AgentWakes{Count: defaultAgentWakeCount, Window: defaultAgentWakeWindow}
	if w := c.Runtime.AgentWakes; w != nil {
		if w.Count != nil {
			a.Count = *w.Count
		}
		if d, err := time.ParseDuration(w.Window); err == nil && d > 0 {
			a.Window = d
		}
	}
	return a
}

// wakeSettings resolves the wake-on engine's settings, per field:
// runtime.wake if set, else zero (the engine's default) — but
// collaboration-hold-max, whose zero is no cap, defaults to
// wakeon.DefaultCollabHoldMax, and not-waking-after, whose zero is off, to
// wakeon.DefaultNotWakingAfter; runtime.wake values are checked by
// validateWake.
func (c serveConfig) wakeSettings() wakeon.Config {
	var w wakeConfig
	if c.Runtime.Wake != nil {
		w = *c.Runtime.Wake
	}
	dur := func(s string) time.Duration {
		v, _ := time.ParseDuration(s) // "" or invalid → 0 → engine default
		return v
	}
	holdMax := wakeon.DefaultCollabHoldMax
	if w.CollabHoldMax != "" {
		holdMax = max(dur(w.CollabHoldMax), 0)
	}
	notWaking := wakeon.DefaultNotWakingAfter
	if w.NotWakingAfter != "" {
		notWaking = max(dur(w.NotWakingAfter), 0)
	}
	return wakeon.Config{
		PollInterval:   dur(w.PollInterval),
		MaxWait:        dur(w.WaitMax),
		WarmTimeout:    dur(w.WarmTimeout),
		CollabHoldMax:  holdMax,
		NotWakingAfter: notWaking,
	}
}

// validateSessionEvents checks session-events-retention parses.
func (c serveConfig) validateSessionEvents() error {
	_, err := sessionevents.ParseRetention(c.SessionEventsRetention)
	return err
}

// alertmanagerURL is the configured Alertmanager's base URL, or "".
func alertmanagerURL(c serveConfig) string {
	if c.Metrics == nil {
		return ""
	}
	return c.Metrics.AlertmanagerURL
}

// displayName is the trimmed display-name ("" when unset).
func (c serveConfig) displayName() string { return strings.TrimSpace(c.DisplayName) }

// validateDisplayName refuses a display-name that spans lines, holds control,
// invisible or bidi-override characters (anything but printable text and plain
// spaces), or runs past 64 characters.
func (c serveConfig) validateDisplayName() error {
	n := c.displayName()
	if utf8.RuneCountInString(n) > 64 {
		return fmt.Errorf("display-name: at most 64 characters, got %d", utf8.RuneCountInString(n))
	}
	for _, r := range n {
		if !unicode.IsPrint(r) {
			return fmt.Errorf("display-name: must be one line of printable text (no control, invisible or line-separator characters)")
		}
	}
	return nil
}

// validateWake checks runtime.wake's durations parse. A no-op when unset.
func (c serveConfig) validateWake() error {
	if v := c.Runtime.EscalationPollInterval; v != "" {
		if d, err := time.ParseDuration(v); err != nil || d <= 0 {
			return fmt.Errorf("runtime.escalation-poll-interval: want a positive duration, got %q", v)
		}
	}
	if a := c.Runtime.AgentWakes; a != nil {
		if a.Count != nil && *a.Count < 0 {
			return fmt.Errorf("runtime.agent-wakes.count: want 0 (off) or more, got %d", *a.Count)
		}
		if a.Window != "" {
			if d, err := time.ParseDuration(a.Window); err != nil || d <= 0 {
				return fmt.Errorf("runtime.agent-wakes.window: want a positive duration, got %q", a.Window)
			}
		}
	}
	w := c.Runtime.Wake
	if w == nil {
		return nil
	}
	for name, v := range map[string]string{"poll-interval": w.PollInterval, "wait-max": w.WaitMax, "warm-timeout": w.WarmTimeout, "collaboration-hold-max": w.CollabHoldMax, "not-waking-after": w.NotWakingAfter} {
		if v == "" {
			continue
		}
		if _, err := time.ParseDuration(v); err != nil {
			return fmt.Errorf("runtime.wake.%s: %w", name, err)
		}
	}
	if d, err := time.ParseDuration(w.CollabHoldMax); err == nil && d < 0 {
		return fmt.Errorf("runtime.wake.collaboration-hold-max: want 0 (no cap) or a positive duration, got %q", w.CollabHoldMax)
	}
	if d, err := time.ParseDuration(w.NotWakingAfter); err == nil && d < 0 {
		return fmt.Errorf("runtime.wake.not-waking-after: want 0 (off) or a positive duration, got %q", w.NotWakingAfter)
	}
	return nil
}

// poolConfig configures the subscription-OAuth account pool. TokenURL, ClientID,
// and Scope are optional and default to the probed Claude Code constants
// (see jam.Refresher).
type poolConfig struct {
	Store           string `yaml:"store"`            // path to the pool JSON file (required)
	CredName        string `yaml:"cred-name"`        // the anthropic destination cred that routes to the pool (required)
	RefreshInterval string `yaml:"refresh-interval"` // ticker cadence; default 5m
	RefreshMargin   string `yaml:"refresh-margin"`   // refresh when within this of expiry; default 15m
	TokenURL        string `yaml:"token-url"`        // default jam.defaultTokenURL
	ClientID        string `yaml:"client-id"`        // default jam.defaultClientID
	Scope           string `yaml:"scope"`            // default jam.defaultScope
}

// metricsConfig enables /metrics. TokenCred names a demanded credential (the
// scrape token's value comes from the credentials file). AlertmanagerURL, when
// set, is linked from the admin UI's Health tab.
type metricsConfig struct {
	TokenCred       string `yaml:"token-cred"`
	AlertmanagerURL string `yaml:"alertmanager-url"`
}

// validateMetrics checks a set metrics block: token-cred is required and
// demanded; alertmanager-url, if set, is an http(s) URL.
func (c serveConfig) validateMetrics() error {
	m := c.Metrics
	if m == nil {
		return nil
	}
	if m.TokenCred == "" {
		return requiredKeyError{key: "metrics.token-cred"}
	}
	if _, ok := c.Credentials[m.TokenCred]; !ok {
		return fmt.Errorf("metrics.token-cred %q is not a demanded credential", m.TokenCred)
	}
	if slices.Contains(c.gcpCredentials(), m.TokenCred) || (c.Pool != nil && m.TokenCred == c.Pool.CredName) {
		return fmt.Errorf("metrics.token-cred %q must be a plain static credential, not a gcp-exchange or pool credential", m.TokenCred)
	}
	if m.AlertmanagerURL != "" {
		u, err := url.Parse(m.AlertmanagerURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("metrics.alertmanager-url %q must be an http(s) URL", m.AlertmanagerURL)
		}
	}
	return nil
}

// sshConfig enables studio SSH collaboration. CACred names a demanded
// credential whose value is Jam's ed25519 SSH CA private key.
type sshConfig struct {
	CACred string `yaml:"ca-cred"`
}

// validateSSH checks a set ssh block: ca-cred is required, demanded, and a
// plain static credential (the rules validateMetrics applies to token-cred).
func (c serveConfig) validateSSH() error {
	s := c.SSH
	if s == nil {
		return nil
	}
	if s.CACred == "" {
		return requiredKeyError{key: "ssh.ca-cred"}
	}
	if _, ok := c.Credentials[s.CACred]; !ok {
		return fmt.Errorf("ssh.ca-cred %q is not a demanded credential", s.CACred)
	}
	if slices.Contains(c.gcpCredentials(), s.CACred) || (c.Pool != nil && s.CACred == c.Pool.CredName) {
		return fmt.Errorf("ssh.ca-cred %q must be a plain static credential, not a gcp-exchange or pool credential", s.CACred)
	}
	return nil
}

// blobsConfig is the attachments bucket: S3-compatible (MinIO, AWS S3, R2,
// GCS interop). The keys are demanded credentials, resolved in memory.
type blobsConfig struct {
	Endpoint      string `yaml:"endpoint"`
	Bucket        string `yaml:"bucket"`
	Region        string `yaml:"region"`
	PathStyle     bool   `yaml:"path-style"`
	MaxSize       string `yaml:"max-size"`
	AccessKeyCred string `yaml:"access-key-cred"`
	SecretKeyCred string `yaml:"secret-key-cred"`
}

// defaultBlobMax and maxBlobMax bound an attachment's size.
const (
	defaultBlobMax = 25 << 20
	maxBlobMax     = 1 << 30
)

// maxBytes is the per-file cap (max-size, default 25 MB). Call after
// validateBlobs.
func (b *blobsConfig) maxBytes() int64 {
	n, _ := parseByteSize(b.MaxSize)
	return n
}

// parseByteSize parses "25MB" (KB, MB, GB; binary multiples); "" is the default.
func parseByteSize(s string) (int64, error) {
	s = strings.TrimSpace(strings.ToUpper(s))
	if s == "" {
		return defaultBlobMax, nil
	}
	for suffix, mult := range map[string]int64{"KB": 1 << 10, "MB": 1 << 20, "GB": 1 << 30} {
		if num, ok := strings.CutSuffix(s, suffix); ok {
			n, err := strconv.ParseInt(strings.TrimSpace(num), 10, 64)
			if err != nil || n <= 0 {
				break
			}
			if n > maxBlobMax/mult {
				return 0, fmt.Errorf("over 1GB")
			}
			return n * mult, nil
		}
	}
	return 0, fmt.Errorf("want a size like 25MB")
}

// validateBlobs checks a set blobs block: an http(s) endpoint with a host and
// no userinfo, a bucket, a size within bounds, and both keys demanded, plain
// static credentials (the rules validateSSH applies).
func (c serveConfig) validateBlobs() error {
	b := c.Blobs
	if b == nil {
		return nil
	}
	u, err := url.Parse(b.Endpoint)
	if b.Endpoint == "" || err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || (u.Path != "" && u.Path != "/") {
		return fmt.Errorf("blobs.endpoint must be http(s)://host[:port]")
	}
	if b.Bucket == "" {
		return requiredKeyError{key: "blobs.bucket"}
	}
	n, err := parseByteSize(b.MaxSize)
	if err != nil {
		return fmt.Errorf("blobs.max-size: %w", err)
	}
	if n > maxBlobMax {
		return fmt.Errorf("blobs.max-size is over 1GB")
	}
	for _, kc := range [...]struct{ key, cred string }{{"access-key-cred", b.AccessKeyCred}, {"secret-key-cred", b.SecretKeyCred}} {
		key, cred := kc.key, kc.cred
		switch {
		case cred == "":
			return requiredKeyError{key: "blobs." + key}
		case !c.demands(cred):
			return fmt.Errorf("blobs.%s %q is not a demanded credential", key, cred)
		case slices.Contains(c.gcpCredentials(), cred) || (c.Pool != nil && cred == c.Pool.CredName):
			return fmt.Errorf("blobs.%s %q must be a plain static credential, not a gcp-exchange or pool credential", key, cred)
		}
	}
	return nil
}

func (c serveConfig) demands(cred string) bool {
	_, ok := c.Credentials[cred]
	return ok
}

// kitsConfig configures kit git sources.
type kitsConfig struct {
	Git []kitGitCred `yaml:"git"`
}

// kitGitCred supplies a credential for the git repos under URL: a demanded
// credential whose value is `token` or `user:token` (the longest matching
// prefix wins).
type kitGitCred struct {
	URL  string `yaml:"url"`
	Cred string `yaml:"cred"`
}

// validateKits checks the kits block: each url is a valid repo-URL prefix
// (gitsource.ValidatePrefix: https or loopback http, trailing '/', no userinfo,
// dotted host or loopback), unique, and each cred is demanded and a plain
// static credential (the rules validateSSH applies to ca-cred). Errors name the
// entry by index, never echoing a url.
func (c serveConfig) validateKits() error {
	if c.Kits == nil {
		return nil
	}
	seen := map[string]bool{}
	for i, g := range c.Kits.Git {
		if g.URL == "" {
			return requiredKeyError{key: fmt.Sprintf("kits.git[%d].url", i)}
		}
		if err := gitsource.ValidatePrefix(g.URL); err != nil {
			return fmt.Errorf("kits.git[%d].url: %w", i, err)
		}
		key := g.URL
		if u, err := url.Parse(g.URL); err == nil {
			key = strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) + u.Path
		}
		if seen[key] {
			return fmt.Errorf("kits.git[%d].url duplicates an earlier entry", i)
		}
		seen[key] = true
		if g.Cred == "" {
			return requiredKeyError{key: fmt.Sprintf("kits.git[%d].cred", i)}
		}
		if _, ok := c.Credentials[g.Cred]; !ok {
			return fmt.Errorf("kits.git[%d].cred %q is not a demanded credential", i, g.Cred)
		}
		if slices.Contains(c.gcpCredentials(), g.Cred) || (c.Pool != nil && g.Cred == c.Pool.CredName) {
			return fmt.Errorf("kits.git[%d].cred %q must be a plain static credential, not a gcp-exchange or pool credential", i, g.Cred)
		}
	}
	return nil
}

// configRepoConfig is the followed config repo, by its hosting service:
// exactly one of github and gitlab. The kind decides how a PR is opened (a
// pull request or a merge request); clone, push and merge are plain git.
type configRepoConfig struct {
	GitHub *configRepoHost `yaml:"github"`
	GitLab *configRepoHost `yaml:"gitlab"`
	Git    *configRepoHost `yaml:"git"`
}

// configRepoHost is a config repo on GitHub (or GitHub Enterprise) or GitLab
// (gitlab.com or self-hosted): its https URL, the demanded credential that
// reads and pushes it (and opens pull or merge requests), the branch the Jam
// follows (default main) and the repo dir holding the config (default the
// root).
type configRepoHost struct {
	URL    string `yaml:"url"`
	Cred   string `yaml:"cred"`
	Branch string `yaml:"branch"`
	Dir    string `yaml:"dir"`
	// HostKeys is config.git's ssh host keys (known_hosts lines, public).
	HostKeys string `yaml:"host-keys"`

	kind string // github | gitlab | git, set by configRepo
}

// defaultConfigBranch is the followed branch when the config block sets none.
const defaultConfigBranch = "main"

// configRepo is the configured repo with its kind; nil = none (or several
// set: validateConfigRepo refuses that).
func (c serveConfig) configRepo() *configRepoHost {
	if c.Config == nil {
		return nil
	}
	var set []*configRepoHost
	var kinds []string
	for _, k := range []struct {
		kind string
		h    *configRepoHost
	}{{"github", c.Config.GitHub}, {"gitlab", c.Config.GitLab}, {"git", c.Config.Git}} {
		if k.h != nil {
			set, kinds = append(set, k.h), append(kinds, k.kind)
		}
	}
	if len(set) != 1 {
		return nil
	}
	r := *set[0]
	r.kind = kinds[0]
	return &r
}

// scpURLRE is the scp form of an ssh remote: user@host:path.
var scpURLRE = regexp.MustCompile(`^[^@/:\s]+@[^/:\s]+:.+$`)

// validateGitRepoURL checks a config.git url: a local path, file://, ssh://
// or user@host:path. It never quotes the url (it may carry userinfo).
func validateGitRepoURL(u string) (ssh bool, err error) {
	switch {
	case configrepo.IsLocal(u):
		return false, nil
	case strings.HasPrefix(u, "ssh://"):
		if p, perr := url.Parse(u); perr != nil || p.Host == "" || p.Path == "" {
			return false, errors.New("config.git.url: not a valid ssh:// URL")
		} else if _, has := p.User.Password(); has {
			return false, errors.New("config.git.url: must not carry a password")
		}
		return true, nil
	case !strings.Contains(u, "://") && scpURLRE.MatchString(u):
		return true, nil
	}
	return false, errors.New("config.git.url: want a local path, file://, ssh:// or user@host:path (for https use config.github or config.gitlab)")
}

// validateConfigRepo checks the config block: exactly one kind; for github
// and gitlab an https (or loopback http) repo URL with no userinfo, a
// branch and clean relative dir gitsource accepts (gitsource.Parse owns
// those rules and never quotes the URL) and a demanded cred that is not a
// gcp-exchange or pool credential; for git a local or ssh URL, a required
// branch, and for ssh the cred and host keys.
func (c serveConfig) validateConfigRepo() error {
	if c.Config == nil {
		return nil
	}
	g := c.configRepo()
	if g == nil {
		return errors.New("config: set one of config.github, config.gitlab and config.git")
	}
	key := "config." + g.kind
	if g.URL == "" {
		return requiredKeyError{key: key + ".url"}
	}
	needCred := true
	if g.kind == "git" {
		ssh, err := validateGitRepoURL(g.URL)
		if err != nil {
			return err
		}
		if g.Branch == "" {
			return requiredKeyError{key: "config.git.branch"}
		}
		// Branch and dir rules are gitsource's; check them on a stand-in repo.
		if _, err := gitsource.Parse(gitsource.Source{Repo: "https://example.invalid/r", Dir: g.Dir, Ref: g.Branch}.String()); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		if ssh {
			if g.Cred == "" {
				return requiredKeyError{key: "config.git.cred", cond: " for ssh"}
			}
			if g.HostKeys == "" {
				return requiredKeyError{key: "config.git.host-keys", cond: " for ssh"}
			}
		} else {
			if g.Cred != "" {
				return errors.New("config.git.cred is only for ssh")
			}
			if g.HostKeys != "" {
				return errors.New("config.git.host-keys is only for ssh")
			}
			needCred = false
		}
	} else {
		if _, err := gitsource.Parse(c.followedSource().String()); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		if g.Cred == "" {
			return requiredKeyError{key: key + ".cred"}
		}
	}
	if !needCred {
		return nil
	}
	if _, ok := c.Credentials[g.Cred]; !ok {
		return fmt.Errorf("%s.cred %q is not a demanded credential", key, g.Cred)
	}
	if slices.Contains(c.gcpCredentials(), g.Cred) || (c.Pool != nil && g.Cred == c.Pool.CredName) {
		return fmt.Errorf("%s.cred %q must not be a gcp-exchange or pool credential", key, g.Cred)
	}
	return nil
}

// followedSource is the config repo the Jam follows; zero without one.
func (c serveConfig) followedSource() gitsource.Source {
	g := c.configRepo()
	if g == nil {
		return gitsource.Source{}
	}
	branch := g.Branch
	if branch == "" {
		branch = defaultConfigBranch
	}
	return gitsource.Source{Repo: g.URL, Dir: g.Dir, Ref: branch}
}

// tlsFiles names a PEM certificate (chain) and its private key on disk.
type tlsFiles struct {
	Cert string `yaml:"cert"`
	Key  string `yaml:"key"`
}

// tlsMissing names the first of cert and key that t leaves unset; "" when
// both are set.
func tlsMissing(t *tlsFiles) string {
	switch {
	case t == nil || t.Cert == "":
		return "cert"
	case t.Key == "":
		return "key"
	}
	return ""
}

// previewsConfig enables studio previews under Domain, served with TLS's
// certificate (which must cover *.<domain>).
type previewsConfig struct {
	Domain string    `yaml:"domain"`
	TLS    *tlsFiles `yaml:"tls"`
}

// validDomain reports whether d is a lowercase DNS name of at least two labels.
func validDomain(d string) bool { return jam.ValidDomain(d) }

// validatePreviews checks a set previews block: domain is a lowercase DNS name
// of at least two labels; tls.cert/tls.key are set; the admin listener serves
// TLS (previews ride it); and browser login is configured (viewers sign in).
func (c serveConfig) validatePreviews() error {
	p := c.Previews
	if p == nil {
		return nil
	}
	if !validDomain(p.Domain) {
		return fmt.Errorf("previews.domain %q must be a lowercase DNS name of at least two labels (e.g. preview.jam.example)", p.Domain)
	}
	if key := tlsMissing(p.TLS); key != "" {
		return requiredKeyError{key: "previews.tls." + key, hint: " (a certificate covering *." + p.Domain + ")"}
	}
	if c.AdminListen == "" || !c.adminUsesTLS() {
		return fmt.Errorf("previews requires the admin listener on TLS (set admin-listen and admin-tls)")
	}
	if c.browserAuthConfig() == nil {
		return fmt.Errorf("previews requires browser login (set operator-auth.oidc.browser-client-id)")
	}
	// The admin API must not be reached by a name under the domain: those
	// requests all go to the preview handler. Only names the config states
	// can be checked (an IP or wildcard admin-listen says nothing).
	if h, _, err := net.SplitHostPort(c.AdminListen); err == nil && h != "" && net.ParseIP(h) == nil && preview.UnderDomain(h, p.Domain) {
		return fmt.Errorf("admin-listen host %q is under previews.domain %q; serve the admin API at a name outside it", h, p.Domain)
	}
	for _, h := range c.UIHosts {
		if preview.UnderDomain(h, p.Domain) {
			return fmt.Errorf("ui-hosts entry %q is under previews.domain %q; use a name outside it", h, p.Domain)
		}
	}
	return nil
}

// credFixHint is the remedy a cred.unavailable condition shows for name.
func (c serveConfig) credFixHint(name string) string {
	switch {
	case slices.Contains(c.gcpCredentials(), name):
		return "if it supplies a user ADC: run `gcloud auth application-default login` on the Jam host (Jam re-reads it within 10s); otherwise replace the Google credentials JSON for " + name
	case c.Pool != nil && name == c.Pool.CredName:
		return "check the pool's accounts: `jam pool list --store " + c.Pool.Store + "`"
	}
	if len(c.SecretStores) > 0 {
		return "put " + name + " in one of the secret stores (" + strings.Join(c.secretStoreNames(), ", ") + "), or fix the store that fails"
	}
	return "check the credentials file entry " + name + " (" + c.credentialsFilePath() + ")"
}

// storeFixHint is the remedy a secret-store condition shows for store.
func (c serveConfig) storeFixHint(store string) string {
	for _, sc := range c.secretStores() {
		if sc.Name != store {
			continue
		}
		if sc.Kind == secretstore.KindGCP {
			return "check that project " + sc.Project + " is reachable and the Jam's account has the roles in the architecture book's secret-stores.md#setting-up-google-secret-manager on secrets " + sc.Prefix + "*"
		}
		return "fix the credentials file " + sc.FilePath(nil) + " so it loads (Jam reads it again within 10s)"
	}
	return ""
}

// validatePool checks a set pool block. Store and CredName are required; the
// endpoint/client/scope default in the refresher, and durations parse.
func (c serveConfig) validatePool() error {
	if c.Pool == nil {
		return nil
	}
	if c.Pool.Store == "" {
		return requiredKeyError{key: "pool.store"}
	}
	if c.Pool.CredName == "" {
		return requiredKeyError{key: "pool.cred-name"}
	}
	if _, _, err := c.poolDurations(); err != nil {
		return err
	}
	return nil
}

// poolDurations returns the refresh interval and margin, defaulting to 5m / 15m.
func (c serveConfig) poolDurations() (interval, margin time.Duration, err error) {
	interval, margin = 5*time.Minute, 15*time.Minute
	if c.Pool == nil {
		return interval, margin, nil
	}
	if s := c.Pool.RefreshInterval; s != "" {
		if interval, err = time.ParseDuration(s); err != nil {
			return 0, 0, fmt.Errorf("pool.refresh-interval: %w", err)
		}
	}
	if s := c.Pool.RefreshMargin; s != "" {
		if margin, err = time.ParseDuration(s); err != nil {
			return 0, 0, fmt.Errorf("pool.refresh-margin: %w", err)
		}
	}
	return interval, margin, nil
}

// dispatchConfig is runtime.dispatch: what is Jam-wide about the
// per-project Requisitioners (requisitioner-config.md#config-runtimedispatch).
type dispatchConfig struct {
	// MaxConcurrent caps ticket sessions across every project; nil = no cap.
	MaxConcurrent *int `yaml:"max-concurrent"`
	// BackstopInterval is the PR watcher's poll interval while its webhooks
	// are healthy; "" = defaultBackstopInterval.
	BackstopInterval string `yaml:"backstop-interval"`
	// ResyncInterval was the tracker adapters' resync interval: serve
	// ignores it, with a warning (ignoredResyncInterval).
	ResyncInterval string `yaml:"resync-interval"`
}

// defaultBackstopInterval is runtime.dispatch.backstop-interval's default.
const defaultBackstopInterval = 10 * time.Minute

// dispatch resolves runtime.dispatch: the Jam-wide cap (0 = none) and the
// backstop interval. validateDispatch has checked the values.
func (c serveConfig) dispatch() (maxConcurrent int, backstop time.Duration) {
	backstop = defaultBackstopInterval
	d := c.Runtime.Dispatch
	if d == nil {
		return 0, backstop
	}
	if d.MaxConcurrent != nil {
		maxConcurrent = *d.MaxConcurrent
	}
	if v, err := time.ParseDuration(d.BackstopInterval); err == nil && v > 0 {
		backstop = v
	}
	return maxConcurrent, backstop
}

// ignoredResyncInterval reports whether the config sets
// runtime.dispatch.resync-interval, which serve ignores: no tracker adapter
// resyncs any longer (work-cutover.md).
func (c serveConfig) ignoredResyncInterval() bool {
	return c.Runtime.Dispatch != nil && c.Runtime.Dispatch.ResyncInterval != ""
}

// ignoredDiscord reports whether the config sets runtime.discord, which serve
// ignores with a warning (warnIgnoredServeKeys): Jam has no Discord relay.
func (c serveConfig) ignoredDiscord() bool {
	return !c.Runtime.Discord.IsZero()
}

// warnIgnoredServeKeys writes to w, once each at serve start, a warning for
// every key of the serve config (data, parsed as cfg) that serve ignores.
func warnIgnoredServeKeys(w io.Writer, cfg serveConfig, data []byte) {
	if unknown := unknownServeKeys(data); len(unknown) > 0 {
		fmt.Fprintf(w, "jam: warning: ignoring unknown jam.yml key(s): %s\n", strings.Join(unknown, ", "))
	}
	if cfg.staleDestinations {
		fmt.Fprintln(w, "jam: warning: ignoring the destinations: list in jam.yml")
		fmt.Fprintln(w, "jam: note: destinations are managed in the config repo (see `jam config`); destinations: here takes only the destinations domain ({domain, tls})")
	}
	if cfg.ignoredResyncInterval() {
		fmt.Fprintln(w, "jam: warning: ignoring runtime.dispatch.resync-interval: no tracker adapter resyncs any longer (the architecture book's requisitioner-config.md#config-runtimedispatch)")
	}
	if cfg.ignoredDiscord() {
		fmt.Fprintln(w, `jam: warning: ignoring runtime.discord: Jam has no Discord relay any longer; remove it, and its bot token's name under credentials: (the architecture book's upgrading page, "Upgrading past Discord")`)
	}
}

// validateDispatch checks runtime.dispatch when present: a set
// max-concurrent is > 0, and backstop-interval is a positive duration.
func (c serveConfig) validateDispatch() error {
	d := c.Runtime.Dispatch
	if d == nil {
		return nil
	}
	if d.MaxConcurrent != nil && *d.MaxConcurrent <= 0 {
		return errors.New("runtime.dispatch.max-concurrent must be > 0 (omit it for no Jam-wide cap)")
	}
	if d.BackstopInterval != "" {
		if v, err := time.ParseDuration(d.BackstopInterval); err != nil || v <= 0 {
			return fmt.Errorf("runtime.dispatch.backstop-interval %q is not a positive duration (e.g. 10m)", d.BackstopInterval)
		}
	}
	return nil
}

const removedStorageHint = "Jam is Postgres-only: set store-postgres instead. To keep an existing file Jam's config, run `jam export` against it (on the old version) and `jam import` into the Postgres Jam (the architecture book's backup.md); squawk history and session events in the old files are not migrated"

// validateStorage requires store-postgres and rejects the removed file-backend
// keys with a migration hint.
func (c serveConfig) validateStorage() error {
	for _, k := range []struct{ name, val string }{
		{"store", c.Store}, {"intercom-log", c.IntercomLog}, {"session-events-dir", c.SessionEventsDir},
	} {
		if k.val != "" {
			if c.StorePostgres != nil {
				return fmt.Errorf("%s is no longer supported; remove it — it was ignored because store-postgres is set, so no migration is needed", k.name)
			}
			return fmt.Errorf("%s is no longer supported. %s", k.name, removedStorageHint)
		}
	}
	if c.StorePostgres == nil {
		return requiredKeyError{key: "store-postgres", hint: " (Jam is Postgres-only; see the architecture book's serve.md)"}
	}
	return nil
}

// errStateDirNotAbsolute is returned when no absolute state directory can be
// resolved, so relay files are never written relative to the working directory.
var errStateDirNotAbsolute = errors.New("state-dir: cannot resolve an absolute directory (set state-dir: in the serve config)")

// jamStateDir is $XDG_STATE_HOME/jam, else ~/.local/state/jam.
func jamStateDir() (string, error) {
	s := xdgStateHome()
	if s == "" {
		return "", errStateDirNotAbsolute
	}
	return filepath.Join(s, "jam"), nil
}

// stateDir is where Jam keeps its remaining file state (relay cursors and
// markers; the jam rename's studio-migration record). It must resolve to an absolute path.
func (c serveConfig) stateDir() (string, error) {
	dir := c.StateDir
	if dir == "" {
		var err error
		if dir, err = jamStateDir(); err != nil {
			return "", err
		}
	}
	if !filepath.IsAbs(dir) {
		return "", errStateDirNotAbsolute
	}
	return dir, nil
}

// relayStatePaths returns the relay cursor and marker files under dir, and
// the receipts file an older Jam's Discord relay kept there
// (dropDiscordRelayState drops it at start).
func relayStatePaths(dir string) (cursors, markers, receipts string) {
	return filepath.Join(dir, "relay-cursors.json"), filepath.Join(dir, "relay-markers.json"), filepath.Join(dir, "relay-receipts.json")
}

// storePostgresConfig selects and configures the Postgres store backend. The
// password is never inline: PasswordCred names an entry in `credentials`,
// resolved on the host in memory when serve assembles the DSN.
type storePostgresConfig struct {
	Host         string `yaml:"host"`
	Port         int    `yaml:"port"`
	Database     string `yaml:"database"`
	User         string `yaml:"user"`
	SSLMode      string `yaml:"sslmode"`
	PasswordCred string `yaml:"password-cred"`
}

// validateStorePostgres checks store-postgres when present: required fields set,
// and password-cred names a configured credential. A no-op when unset (use
// validateStorage to require it).
func (c serveConfig) validateStorePostgres() error {
	p := c.StorePostgres
	if p == nil {
		return nil
	}
	for name, v := range map[string]string{"host": p.Host, "database": p.Database, "user": p.User, "sslmode": p.SSLMode, "password-cred": p.PasswordCred} {
		if v == "" {
			return requiredKeyError{key: "store-postgres." + name}
		}
	}
	if _, ok := c.Credentials[p.PasswordCred]; !ok {
		return fmt.Errorf("store-postgres.password-cred %q is not a configured credential", p.PasswordCred)
	}
	return nil
}

// operatorLoginConfig builds the public device-flow client config Jam
// advertises at /admin/login-config, or nil when device login isn't configured
// (no device-client-id). Scope defaults to "openid".
func (c serveConfig) operatorLoginConfig() *jam.OperatorLoginConfig {
	o := c.OperatorAuth.OIDC
	if o == nil || o.DeviceClientID == "" {
		return nil
	}
	scope := o.DeviceScope
	if scope == "" {
		scope = "openid"
	}
	return &jam.OperatorLoginConfig{Issuer: o.Issuer, Audience: o.Audience, ClientID: o.DeviceClientID, Scope: scope}
}

// browserAuthConfig builds the browser (Authorization Code + PKCE) login config
// when OIDC and a browser-client-id are set; nil disables browser login (the
// off-loopback UI is then refused, loopback still works). Scope defaults to
// "openid profile email".
func (c serveConfig) browserAuthConfig() *browserauth.RawConfig {
	o := c.OperatorAuth.OIDC
	if o == nil || o.BrowserClientID == "" {
		return nil
	}
	scope := o.BrowserScope
	if scope == "" {
		scope = "openid profile email"
	}
	// The login asks for openid (the ID token names the roster user) and the
	// operator scope (the access token makes the viewer an admin).
	return &browserauth.RawConfig{Issuer: o.Issuer, ClientID: o.BrowserClientID, Scope: withScopes(scope, "openid", o.RequireScope), Audience: o.Audience}
}

// browserLoginAdminsEveryone reports whether browser login is configured with
// no require-scope: any access token for the audience then verifies, so every
// signed-in user (Inbox members included) is an admin.
func (c serveConfig) browserLoginAdminsEveryone() bool {
	return c.browserAuthConfig() != nil && c.OperatorAuth.OIDC.RequireScope == ""
}

// withScopes adds each non-empty want missing from the space-separated scope:
// openid in front, the rest at the end.
func withScopes(scope string, want ...string) string {
	have := strings.Fields(scope)
	for _, w := range want {
		if w == "" || slices.Contains(have, w) {
			continue
		}
		if w == "openid" {
			have = append([]string{w}, have...)
		} else {
			have = append(have, w)
		}
	}
	return strings.Join(have, " ")
}

// adminTLS resolves the admin listener's cert/key: admin-tls if set, else the
// top-level tls. ok is false when neither is configured.
func (c serveConfig) adminTLS() (cert, key string, ok bool) {
	if c.AdminTLS.Cert != "" && c.AdminTLS.Key != "" {
		return c.AdminTLS.Cert, c.AdminTLS.Key, true
	}
	if c.TLS.Cert != "" && c.TLS.Key != "" {
		return c.TLS.Cert, c.TLS.Key, true
	}
	return "", "", false
}

// adminUsesTLS reports whether to serve the admin API over TLS: off-loopback
// (required by validateAdminExposure) or an explicit admin-tls block (opt-in on
// loopback). Reusing the broker's tls: does not upgrade a loopback listener.
func (c serveConfig) adminUsesTLS() bool {
	if !isLoopbackAddr(c.AdminListen) {
		return true
	}
	return c.AdminTLS.Cert != "" && c.AdminTLS.Key != ""
}

// validateAdminExposure refuses an off-loopback admin listener that lacks TLS or
// OIDC — either would expose the admin API to token interception or no real auth.
func (c serveConfig) validateAdminExposure() error {
	if c.AdminListen == "" || isLoopbackAddr(c.AdminListen) {
		return nil
	}
	if _, _, ok := c.adminTLS(); !ok {
		return fmt.Errorf("admin-listen %q is off-loopback but no TLS is configured (set `tls` or `admin-tls`)", c.AdminListen)
	}
	if c.OperatorAuth.OIDC == nil {
		return fmt.Errorf("admin-listen %q is off-loopback but operator auth is loopback-only (configure `operator-auth.oidc`)", c.AdminListen)
	}
	return nil
}

// isLoopbackAddr reports whether a host:port listen address binds only loopback.
// Empty host, 0.0.0.0 and :: are all-interfaces (non-loopback).
func isLoopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	if host == "" {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// serveConfigKeys is the set of recognized top-level YAML keys, derived from
// serveConfig's yaml tags so it can't drift as fields are added.
func serveConfigKeys() map[string]bool {
	return yamlKeys(reflect.TypeOf(serveConfig{}))
}

// runtimeConfigKeys is the set of recognized keys under `runtime:`.
func runtimeConfigKeys() map[string]bool {
	f, _ := reflect.TypeOf(serveConfig{}).FieldByName("Runtime")
	return yamlKeys(f.Type)
}

// yamlKeys returns the yaml tag names of struct type t's fields.
func yamlKeys(t reflect.Type) map[string]bool {
	keys := map[string]bool{}
	for i := 0; i < t.NumField(); i++ {
		if name, _, _ := strings.Cut(t.Field(i).Tag.Get("yaml"), ","); name != "" && name != "-" {
			keys[name] = true
		}
	}
	return keys
}

// unknownServeKeys returns the top-level keys in the jam.yml that serveConfig
// does not recognize, sorted. The bootstrap config is parsed leniently (unknown
// keys are silently dropped), so a typo'd key would otherwise vanish without a
// word. (A stray `destinations:` list is serveConfig.staleDestinations.)
func unknownServeKeys(data []byte) []string {
	var m map[string]any
	if yaml.Unmarshal(data, &m) != nil {
		return nil // a genuine parse error surfaces from parseServeConfig instead
	}
	known := serveConfigKeys()
	var out []string
	for k := range m {
		if !known[k] {
			out = append(out, k)
		}
	}
	// One level into runtime: too (reported dotted), so a typo'd runtime block
	// such as `runtime.wak` is flagged rather than silently ignored.
	if rt, ok := m["runtime"].(map[string]any); ok {
		rknown := runtimeConfigKeys()
		for k := range rt {
			if !rknown[k] {
				out = append(out, "runtime."+k)
			}
		}
	}
	sort.Strings(out)
	return out
}

// runtimeDurations resolves the supervisor's lease-ttl and reconcile-interval,
// defaulting to 60s and 30s. reconcile-interval must be strictly less than
// lease-ttl, so a live owner always renews before its own lease expires.
func (c serveConfig) runtimeDurations() (ttl, reconcile time.Duration, err error) {
	ttl, reconcile = 60*time.Second, 30*time.Second
	if c.Runtime.LeaseTTL != "" {
		if ttl, err = time.ParseDuration(c.Runtime.LeaseTTL); err != nil {
			return 0, 0, fmt.Errorf("runtime.lease-ttl: %w", err)
		}
	}
	if c.Runtime.ReconcileInterval != "" {
		if reconcile, err = time.ParseDuration(c.Runtime.ReconcileInterval); err != nil {
			return 0, 0, fmt.Errorf("runtime.reconcile-interval: %w", err)
		}
	}
	if reconcile >= ttl {
		return 0, 0, fmt.Errorf("runtime.reconcile-interval (%s) must be less than lease-ttl (%s)", reconcile, ttl)
	}
	return ttl, reconcile, nil
}

// defaultPluginCheckInterval and minPluginCheckInterval are
// runtime.plugin-check-interval's default and floor: each check lists the refs
// of each marketplace and plugin repository.
const (
	defaultPluginCheckInterval = 15 * time.Minute
	minPluginCheckInterval     = time.Minute
)

// pluginCheckInterval resolves runtime.plugin-check-interval: how often Jam
// resolves model-spec plugins again (COV-799). Default 15m; under 1m is an
// error.
func (c serveConfig) pluginCheckInterval() (time.Duration, error) {
	v := c.Runtime.PluginCheckInterval
	if v == "" {
		return defaultPluginCheckInterval, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("runtime.plugin-check-interval: %w", err)
	}
	if d < minPluginCheckInterval {
		return 0, fmt.Errorf("runtime.plugin-check-interval %q: must be at least %s", v, minPluginCheckInterval)
	}
	return d, nil
}

// minKitSourceCheckInterval is runtime.kit-source-check-interval's floor:
// each check resolves every tracked kit's repo and ref.
const minKitSourceCheckInterval = time.Minute

// kitSourceCheckInterval resolves runtime.kit-source-check-interval: how often
// Jam resolves the tracked kit sources to raise kit.source.behind (COV-276).
// Default jam.DefaultKitSourceCheckEvery; "off" is 0 (no checks); under 1m
// is an error.
func (c serveConfig) kitSourceCheckInterval() (time.Duration, error) {
	v := c.Runtime.KitSourceCheckInterval
	switch v {
	case "":
		return jam.DefaultKitSourceCheckEvery, nil
	case "off":
		return 0, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("runtime.kit-source-check-interval: %w (or off)", err)
	}
	if d < minKitSourceCheckInterval {
		return 0, fmt.Errorf("runtime.kit-source-check-interval %q: must be at least %s, or off", v, minKitSourceCheckInterval)
	}
	return d, nil
}

// errRuntimeRequisitionerRemoved refuses a config that still has
// runtime.requisitioner (or runtime.dispatcher): its tracker is gone
// (work-cutover.md).
var errRuntimeRequisitionerRemoved = errors.New("runtime.requisitioner was removed: it named a tracker, which Jam no longer reads. Move its role, max-concurrent and poll-interval into its project's requisitioner block, after the project's cutover, and its wake-poll-interval, warm-timeout and escalation-poll-interval into runtime.wake and runtime.escalation-poll-interval (the architecture book's requisitioner-config.md#the-old-runtimerequisitioner-block)")

// errRuntimeLauncherRemoved refuses a config that still has runtime.launcher:
// Studio Managers run studios now, so the block has no meaning left.
var errRuntimeLauncherRemoved = errors.New("runtime.launcher was removed: Jam no longer runs studios itself. Run jam-colima next to Colima (the architecture book's jam-colima/host.md) and set runtime.studio-managers: true. Studios the old launcher raised are dropped on startup and their standing sessions start fresh (the architecture book's studio-managers.md#retiring-the-in-process-launcher)")

// parseServeConfig parses the serve config YAML, folding deprecated key
// aliases into their new names (recorded in c.deprecated for serve to warn
// about). A key set under both its old and new name is an error.
func parseServeConfig(data []byte) (serveConfig, error) {
	var c serveConfig
	if err := yaml.Unmarshal(data, &c); err != nil {
		return serveConfig{}, err
	}
	if !c.Runtime.Launcher.IsZero() {
		return serveConfig{}, errRuntimeLauncherRemoved
	}
	if c.Destinations != nil && c.Destinations.list {
		c.Destinations, c.staleDestinations = nil, true
	}
	if !c.Runtime.Requisitioner.IsZero() || !c.Runtime.Dispatcher.IsZero() {
		return serveConfig{}, errRuntimeRequisitionerRemoved
	}
	if w := c.Runtime.Wake; w != nil && w.DeprecatedSessionWakeLimit != nil {
		if c.Runtime.AgentWakes != nil && c.Runtime.AgentWakes.Count != nil {
			return serveConfig{}, fmt.Errorf("runtime: both agent-wakes.count and wake.session-wake-limit are set; wake.session-wake-limit is the deprecated name — keep only agent-wakes.count")
		}
		if c.Runtime.AgentWakes == nil {
			c.Runtime.AgentWakes = &agentWakesConfig{}
		}
		c.Runtime.AgentWakes.Count, w.DeprecatedSessionWakeLimit = w.DeprecatedSessionWakeLimit, nil
		c.deprecated = append(c.deprecated, [2]string{"runtime.wake.session-wake-limit", "runtime.agent-wakes.count"})
	}
	if d := c.DevIdentity; d != nil {
		switch {
		case d.User != "" && (d.DeprecatedHuman != "" || d.DeprecatedProject != ""):
			return serveConfig{}, fmt.Errorf("dev-identity: both user and project/human are set; project/human is the deprecated form — keep only user")
		case d.DeprecatedHuman != "":
			if d.DeprecatedProject == "" {
				return serveConfig{}, fmt.Errorf("dev-identity: the deprecated human needs its project (or use user)")
			}
			c.deprecated = append(c.deprecated, [2]string{"dev-identity.project/human", "dev-identity.user"})
		case d.User == "":
			return serveConfig{}, requiredKeyError{key: "dev-identity.user"}
		}
		if !isLoopbackAddr(c.AdminListen) {
			return serveConfig{}, fmt.Errorf("dev-identity: admin-listen %q is off-loopback; dev-identity skips login and is only allowed on a loopback admin listener", c.AdminListen)
		}
	}
	for _, o := range c.UIOrigins {
		if err := validateOrigin(o); err != nil {
			return serveConfig{}, fmt.Errorf("ui-origins: %w", err)
		}
	}
	return c, nil
}

// validateOrigin checks o is a bare web origin, scheme://host[:port] with an
// http(s) scheme and no path — the exact form a browser sends in Origin.
func validateOrigin(o string) error {
	u, err := url.Parse(o)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
		return fmt.Errorf("%q is not an origin (want scheme://host[:port], e.g. http://localhost:8090)", o)
	}
	return nil
}

// credSupplied returns whether a credential the config repo names can be
// resolved: a secret store has it (has), or (when the pool is enabled) it is
// the pool's cred-name, which the ChainResolver serves from the subscription
// account pool by identity rather than from a store. The config plan and the
// admin writes check each name with it (credentials.md#demand-and-supply).
func (c serveConfig) credSupplied(has func(string) bool) func(string) bool {
	return func(n string) bool {
		if c.Pool != nil && n == c.Pool.CredName {
			return true
		}
		return has(n)
	}
}

// credLookup is credSupplied for a lookup that says when a store failed to
// answer (jam.ConfigEnv.CredLookup).
func (c serveConfig) credLookup(lookup func(context.Context, string) (bool, error)) func(context.Context, string) (bool, error) {
	return func(ctx context.Context, n string) (bool, error) {
		if c.Pool != nil && n == c.Pool.CredName {
			return true, nil
		}
		return lookup(ctx, n)
	}
}

// demandSet is every credential serve demands: the names listed under
// credentials:, and those the Jam's config, applied from the config repo,
// names (credentials.md#demand-and-supply).
func (c serveConfig) demandSet(st jam.Store) func(string) bool {
	return func(n string) bool {
		return c.demands(n) || jam.ConfigNamesCredential(st, n)
	}
}

// poolCredName is the pool's cred-name; "" when no pool is enabled.
func (c serveConfig) poolCredName() string {
	if c.Pool == nil {
		return ""
	}
	return c.Pool.CredName
}

// credentialsFileHint is the shared tail for every "an inline secret is no longer
// allowed here" error — it points the operator at the supply file + its doc.
const credentialsFileHint = "supply its strategy in the jam credentials file (see the architecture book's credentials.md)"

// validateCredentials enforces the demand/supply split: a serve-config
// credentials: entry names a credential only; an inline command:/value: (the old
// form) is a hard error pointing at the credentials file. An exchange must be a
// known one.
func (c serveConfig) validateCredentials() error {
	for _, name := range c.demandedCredentials() {
		cs := c.Credentials[name]
		if len(cs.Command) > 0 || cs.Value != "" {
			return fmt.Errorf("credentials.%s: an inline command/value is no longer allowed — list the name only and %s", name, credentialsFileHint)
		}
		switch cs.Exchange {
		case "":
		case credExchangeGCP:
			if c.Pool != nil && name == c.Pool.CredName {
				return fmt.Errorf("credentials.%s: the pool's credential cannot also be exchange: %s", name, credExchangeGCP)
			}
		default:
			return fmt.Errorf("credentials.%s: exchange %q is not supported (want %s)", name, cs.Exchange, credExchangeGCP)
		}
	}
	return nil
}

// gcpCredentials is the sorted set of demanded credentials with exchange: gcp.
func (c serveConfig) gcpCredentials() []string {
	var out []string
	for _, name := range c.demandedCredentials() {
		if c.Credentials[name].Exchange == credExchangeGCP {
			out = append(out, name)
		}
	}
	return out
}

// demandedCredentials is the sorted set of credential names the serve config
// demands (the credentials: keys). The supply file must resolve every one.
func (c serveConfig) demandedCredentials() []string {
	out := make([]string, 0, len(c.Credentials))
	for name := range c.Credentials {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// credNames lists the credentials: keys plus the pool's credential, for
// clearStaleCredConditions. Names only; never values.
func (c serveConfig) credNames() []string {
	out := c.demandedCredentials()
	if c.Pool != nil && c.Pool.CredName != "" && !slices.Contains(out, c.Pool.CredName) {
		out = append(out, c.Pool.CredName)
		sort.Strings(out)
	}
	return out
}

// validateSecretStores checks the secret-stores: list. With it set,
// credentials-file is refused: a file store's path takes its place.
func (c serveConfig) validateSecretStores() error {
	if len(c.SecretStores) == 0 {
		return nil
	}
	if c.CredentialsFile != "" {
		for i, sc := range c.SecretStores {
			if sc.Kind == secretstore.KindFile {
				return fmt.Errorf("credentials-file: not allowed with secret-stores; remove it and set the file store's path instead: secret-stores[%d].path (store %q)", i, sc.Name)
			}
		}
		return fmt.Errorf("credentials-file: not allowed with secret-stores; remove it, and to keep that file add a store of kind %s with its path to secret-stores", secretstore.KindFile)
	}
	return secretstore.ValidateList(c.SecretStores)
}

// secretStores is the list of stores serve asks: secret-stores, else one
// file store named local at credentials-file.
func (c serveConfig) secretStores() []secretstore.Config {
	if len(c.SecretStores) > 0 {
		return c.SecretStores
	}
	return []secretstore.Config{{Name: defaultSecretStore, Kind: secretstore.KindFile, Path: c.credentialsFilePath()}}
}

// defaultSecretStore is the name of the one file store serve has without
// secret-stores.
const defaultSecretStore = "local"

// secretStoreNames are the stores' names, in the order serve asks them.
func (c serveConfig) secretStoreNames() []string {
	var out []string
	for _, sc := range c.secretStores() {
		out = append(out, sc.Name)
	}
	return out
}

// credentialsFilePath is the supply file to load: the explicit credentials-file
// when set, else the XDG default ~/.config/jam/credentials.yml.
func (c serveConfig) credentialsFilePath() string {
	if c.CredentialsFile != "" {
		return c.CredentialsFile
	}
	return filepath.Join(configDir(), "credentials.yml")
}

// escalationPollInterval resolves the escalation engine's poll interval:
// runtime.escalation-poll-interval, else 0 (the engine default). An
// unparsable value is the default.
func (c serveConfig) escalationPollInterval() time.Duration {
	d, _ := time.ParseDuration(c.Runtime.EscalationPollInterval)
	return d
}
