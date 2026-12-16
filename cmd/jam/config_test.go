package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/gitsource"
	"github.com/aethons-tools/cove/internal/kit"
	"github.com/aethons-tools/cove/internal/runner"
	"github.com/aethons-tools/cove/internal/secret"
	"github.com/aethons-tools/cove/internal/wakeon"
	"golang.org/x/crypto/ssh"
	"gopkg.in/yaml.v3"
)

func TestUnknownServeKeys(t *testing.T) {
	// a clean config → no unknowns
	if got := unknownServeKeys([]byte("listen: \":8443\"\nadmin-listen: \"127.0.0.1:8081\"\nstore-postgres: {}\n")); len(got) != 0 {
		t.Fatalf("clean config unknowns = %v", got)
	}
	// hyphen/underscore typos → reported, sorted
	got := unknownServeKeys([]byte("listen: \":8443\"\nruntime: {wak: {}}\nadmin_listen: x\n"))
	if want := []string{"admin_listen", "runtime.wak"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("unknowns = %v, want %v", got, want)
	}
	// every known key is accepted (guards the reflect-derived set against drift)
	known := "listen: a\nadmin-listen: b\ntls: {}\nadmin-tls: {}\nstore: s\ncredentials: {}\noperator-auth: {}\nintercom-log: m\nsession-events-dir: e\nstate-dir: d\nstore-postgres: {}\n"
	if got := unknownServeKeys([]byte(known)); len(got) != 0 {
		t.Fatalf("all-known config flagged: %v", got)
	}
}

func TestIsLoopbackAddr(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1:8081": true, "localhost:8081": true, "[::1]:8081": true,
		":8081": false, "0.0.0.0:8081": false, "10.0.0.5:8081": false, "jam.example:8081": false,
	}
	for addr, want := range cases {
		if got := isLoopbackAddr(addr); got != want {
			t.Errorf("isLoopbackAddr(%q) = %v, want %v", addr, got, want)
		}
	}
}

func TestAdminTLSAndUsesTLS(t *testing.T) {
	// only top-level tls → resolves it, but loopback stays plain
	c := serveConfig{AdminListen: "127.0.0.1:8081"}
	c.TLS.Cert, c.TLS.Key = "/t.pem", "/t.key"
	if cert, key, ok := c.adminTLS(); !ok || cert != "/t.pem" || key != "/t.key" {
		t.Fatalf("adminTLS = %q,%q,%v", cert, key, ok)
	}
	if c.adminUsesTLS() {
		t.Fatal("loopback with only top-level tls must stay plain HTTP")
	}
	// explicit admin-tls opts loopback into TLS and overrides the cert
	c.AdminTLS.Cert, c.AdminTLS.Key = "/a.pem", "/a.key"
	if cert, _, _ := c.adminTLS(); cert != "/a.pem" {
		t.Fatalf("admin-tls should override: cert=%q", cert)
	}
	if !c.adminUsesTLS() {
		t.Fatal("explicit admin-tls must enable TLS on loopback")
	}
	// off-loopback always uses TLS
	if !(serveConfig{AdminListen: "0.0.0.0:8081"}).adminUsesTLS() {
		t.Fatal("off-loopback must use TLS")
	}
	// neither cert → not ok
	if _, _, ok := (serveConfig{}).adminTLS(); ok {
		t.Fatal("no cert configured must be ok=false")
	}
}

func TestValidateAdminExposure(t *testing.T) {
	withTLS := func(c *serveConfig) { c.TLS.Cert, c.TLS.Key = "/t.pem", "/t.key" }
	withOIDC := func(c *serveConfig) {
		c.OperatorAuth.OIDC = &struct {
			Issuer          string `yaml:"issuer"`
			Audience        string `yaml:"audience"`
			RequireScope    string `yaml:"require-scope"`
			DeviceClientID  string `yaml:"device-client-id"`
			DeviceScope     string `yaml:"device-scope"`
			BrowserClientID string `yaml:"browser-client-id"`
			BrowserScope    string `yaml:"browser-scope"`
		}{Issuer: "i", Audience: "a"}
	}
	// loopback: always ok, even plain + loopback-auth (today's setup)
	if err := (serveConfig{AdminListen: "127.0.0.1:8081"}).validateAdminExposure(); err != nil {
		t.Fatalf("loopback plain should pass: %v", err)
	}
	// off-loopback, both TLS + OIDC → ok
	ok := serveConfig{AdminListen: "0.0.0.0:8081"}
	withTLS(&ok)
	withOIDC(&ok)
	if err := ok.validateAdminExposure(); err != nil {
		t.Fatalf("off-loopback+TLS+OIDC should pass: %v", err)
	}
	// off-loopback missing TLS → error
	noTLS := serveConfig{AdminListen: "0.0.0.0:8081"}
	withOIDC(&noTLS)
	if err := noTLS.validateAdminExposure(); err == nil {
		t.Fatal("off-loopback without TLS must fail")
	}
	// off-loopback missing OIDC → error
	noOIDC := serveConfig{AdminListen: "0.0.0.0:8081"}
	withTLS(&noOIDC)
	if err := noOIDC.validateAdminExposure(); err == nil {
		t.Fatal("off-loopback without OIDC must fail")
	}
}

func TestOperatorLoginConfig(t *testing.T) {
	cfg, err := parseServeConfig([]byte(`
operator-auth:
  oidc:
    issuer: https://acme.us.auth0.com/
    audience: https://jam.acme/api
    device-client-id: NativeClientId123
`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	lc := cfg.operatorLoginConfig()
	if lc == nil || lc.ClientID != "NativeClientId123" || lc.Issuer != "https://acme.us.auth0.com/" ||
		lc.Audience != "https://jam.acme/api" || lc.Scope != "openid" {
		t.Fatalf("login config = %+v (want default scope openid)", lc)
	}

	// no device-client-id → no login config (login disabled)
	none, _ := parseServeConfig([]byte("operator-auth:\n  oidc:\n    issuer: x\n    audience: y\n"))
	if none.operatorLoginConfig() != nil {
		t.Fatal("expected nil login config without device-client-id")
	}
}

func TestParseServeConfigOIDC(t *testing.T) {
	cfg, err := parseServeConfig([]byte(`
listen: ":8443"
admin-listen: "127.0.0.1:8081"
store-postgres: {}
operator-auth:
  oidc:
    issuer: https://acme.us.auth0.com/
    audience: https://jam.acme/api
    require-scope: jam:admin
`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.OperatorAuth.OIDC == nil || cfg.OperatorAuth.OIDC.Issuer != "https://acme.us.auth0.com/" ||
		cfg.OperatorAuth.OIDC.Audience != "https://jam.acme/api" || cfg.OperatorAuth.OIDC.RequireScope != "jam:admin" {
		t.Fatalf("oidc = %+v", cfg.OperatorAuth.OIDC)
	}
}

func TestParseServeConfig(t *testing.T) {
	yml := `
listen: ":8443"
admin-listen: "127.0.0.1:8081"
tls: { cert: /c.pem, key: /k.pem }
state-dir: /var/lib/jam/state
credentials:
  anthropic-key: {}
  git-pat: {}
`
	cfg, err := parseServeConfig([]byte(yml))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.Listen != ":8443" || cfg.AdminListen != "127.0.0.1:8081" || cfg.StateDir != "/var/lib/jam/state" {
		t.Fatalf("cfg = %+v", cfg)
	}
	// Credentials are name-only demands; values come from the credentials file.
	names := map[string]bool{}
	for _, n := range cfg.demandedCredentials() {
		names[n] = true
	}
	if !names["git-pat"] || !names["anthropic-key"] {
		t.Fatalf("demandedCredentials = %v, want git-pat and anthropic-key", names)
	}
}

func TestRuntimeDurationsDefaults(t *testing.T) {
	c, err := parseServeConfig([]byte("listen: \":443\"\nstate-dir: /tmp/s\n"))
	if err != nil {
		t.Fatal(err)
	}
	ttl, rec, err := c.runtimeDurations()
	if err != nil {
		t.Fatal(err)
	}
	if ttl != 60*time.Second || rec != 30*time.Second {
		t.Fatalf("defaults = %s / %s", ttl, rec)
	}
}

func TestRuntimeDurationsParsedAndValidated(t *testing.T) {
	c, err := parseServeConfig([]byte("runtime:\n  lease-ttl: 2m\n  reconcile-interval: 40s\n"))
	if err != nil {
		t.Fatal(err)
	}
	ttl, rec, err := c.runtimeDurations()
	if err != nil || ttl != 2*time.Minute || rec != 40*time.Second {
		t.Fatalf("parsed = %s / %s err=%v", ttl, rec, err)
	}

	bad, _ := parseServeConfig([]byte("runtime:\n  lease-ttl: 30s\n  reconcile-interval: 60s\n"))
	if _, _, err := bad.runtimeDurations(); err == nil {
		t.Fatal("expected error when reconcile-interval >= lease-ttl")
	}
}

func TestPluginCheckIntervalDefaultAndFloor(t *testing.T) {
	for cfg, want := range map[string]time.Duration{
		"": 15 * time.Minute,
		"runtime:\n  plugin-check-interval: 1m\n": time.Minute,
		"runtime:\n  plugin-check-interval: 2h\n": 2 * time.Hour,
		"runtime:\n  lease-ttl: 2m\n":             15 * time.Minute,
	} {
		c, err := parseServeConfig([]byte(cfg))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := c.pluginCheckInterval(); err != nil || got != want {
			t.Errorf("%q: pluginCheckInterval = %s, %v; want %s", cfg, got, err, want)
		}
	}
	for _, v := range []string{"59s", "0s", "-5m", "soon"} {
		c, err := parseServeConfig([]byte("runtime:\n  plugin-check-interval: " + v + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.pluginCheckInterval(); err == nil || !strings.Contains(err.Error(), "runtime.plugin-check-interval") {
			t.Errorf("%s: err = %v; want a runtime.plugin-check-interval error", v, err)
		}
	}
	if got := unknownServeKeys([]byte("runtime:\n  plugin-check-interval: 15m\n")); len(got) != 0 {
		t.Fatalf("unknown keys = %v, want none", got)
	}
}

func TestRuntimeIsAKnownServeKey(t *testing.T) {
	// runtime: must not be reported as an unknown key.
	if got := unknownServeKeys([]byte("runtime:\n  lease-ttl: 1m\n")); len(got) != 0 {
		t.Fatalf("unknown keys = %v, want none", got)
	}
}

func TestRuntimeListenParsed(t *testing.T) {
	c, err := parseServeConfig([]byte("runtime:\n  listen: 127.0.0.1:9090\n  lease-ttl: 1m\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Runtime.Listen != "127.0.0.1:9090" {
		t.Fatalf("runtime.listen = %q", c.Runtime.Listen)
	}
	// runtime is still a known key (no unknown-key warning).
	if got := unknownServeKeys([]byte("runtime:\n  listen: :9090\n")); len(got) != 0 {
		t.Fatalf("unknown keys = %v", got)
	}
}

// runtime.launcher is gone: Jam no longer runs studios itself, so a config
// that still has the block (or any of its keys, harbor-host included) fails to
// load rather than being silently ignored.
func TestServeConfigRejectsRuntimeLauncher(t *testing.T) {
	const want = "runtime.launcher was removed: Jam no longer runs studios itself. Run jam-colima next to Colima (metafore/books/architecture/usage/jam-colima/host.md) and set runtime.studio-managers: true. Studios the old launcher raised are dropped on startup and their standing sessions start fresh (metafore/books/architecture/usage/jam/studio-managers.md#retiring-the-in-process-launcher)"
	for name, yml := range map[string]string{
		"block":       "listen: \":443\"\nstate-dir: /tmp/s\nruntime: {launcher: {runtime-addr: x:443, jam-host: x}}\n",
		"harbor-host": "runtime:\n  launcher:\n    harbor-host: h.example\n",
		"empty":       "runtime:\n  launcher: {}\n",
		"null":        "runtime:\n  launcher:\n",
	} {
		_, err := parseServeConfig([]byte(yml))
		if err == nil || err.Error() != want {
			t.Errorf("%s: err = %v, want %q", name, err, want)
		}
	}
	// No block: loads.
	if _, err := parseServeConfig([]byte("runtime:\n  studio-managers: true\n")); err != nil {
		t.Fatalf("without runtime.launcher: %v", err)
	}
}

func TestRuntimeRequisitionerParsed(t *testing.T) {
	c, err := parseServeConfig([]byte(`
runtime:
  requisitioner:
    role: implementer
    project: cove
    max-concurrent: 3
    poll-interval: 45s
    wake-poll-interval: 15s
    wait-max: 24h
    warm-timeout: 5m
    escalation-poll-interval: 45s
    tracker-token-cred: linear-bot
    linear:
      team: COV
      poll-interval: 60s
      states: { ready: Todo, in-progress: In Progress, in-review: In Review, done: Done, needs-input: Needs Input, blocked: Backlog }
`))
	if err != nil {
		t.Fatal(err)
	}
	dc := c.Runtime.Requisitioner
	if dc == nil {
		t.Fatal("runtime.requisitioner did not parse")
	}
	if dc.Role != "implementer" ||
		dc.Project != "cove" ||
		dc.MaxConcurrent != 3 ||
		dc.PollInterval != "45s" ||
		dc.WakePollInterval != "15s" ||
		dc.WaitMax != "24h" ||
		dc.WarmTimeout != "5m" ||
		dc.EscalationPollInterval != "45s" {
		t.Fatalf("Requisitioner config = %+v", dc)
	}
	if dc.TrackerTokenCred != "linear-bot" {
		t.Fatalf("tracker-token-cred = %q", dc.TrackerTokenCred)
	}
	if dc.Linear == nil || dc.Linear.Team != "COV" {
		t.Fatalf("linear.team did not parse: %+v", dc.Linear)
	}
	// runtime.requisitioner is a known key (no unknown-key warning).
	if got := unknownServeKeys([]byte("runtime:\n  requisitioner:\n    role: r\n")); len(got) != 0 {
		t.Fatalf("unknown keys = %v", got)
	}
}

func TestValidateRequisitionerRequiredFields(t *testing.T) {
	// no Requisitioner block at all → no error.
	if err := (serveConfig{}).validateRequisitioner(); err != nil {
		t.Fatalf("nil Requisitioner should not error: %v", err)
	}
	base := func() *requisitionerConfig {
		return &requisitionerConfig{
			Role:             "implementer",
			MaxConcurrent:    1,
			Linear:           &kit.LinearTracker{Team: "COV"},
			TrackerTokenCred: "linear-bot",
		}
	}
	// all required fields present → ok.
	c := serveConfig{Credentials: map[string]credSpec{"linear-bot": {}}}
	c.Runtime.Requisitioner = base()
	if err := c.validateRequisitioner(); err != nil {
		t.Fatalf("complete Requisitioner block should not error: %v", err)
	}

	for field, mutate := range map[string]func(*requisitionerConfig){
		"role":               func(d *requisitionerConfig) { d.Role = "" },
		"max-concurrent":     func(d *requisitionerConfig) { d.MaxConcurrent = 0 },
		"linear":             func(d *requisitionerConfig) { d.Linear = nil },
		"tracker-token-cred": func(d *requisitionerConfig) { d.TrackerTokenCred = "" },
	} {
		bad := serveConfig{Credentials: map[string]credSpec{"linear-bot": {}}}
		bad.Runtime.Requisitioner = base()
		mutate(bad.Runtime.Requisitioner)
		if err := bad.validateRequisitioner(); err == nil {
			t.Fatalf("missing/invalid %s should error", field)
		}
	}
}

func TestBrowserAuthConfig(t *testing.T) {
	cfg, err := parseServeConfig([]byte(`
operator-auth:
  oidc:
    issuer: https://idp/
    audience: aud
    browser-client-id: bcid
`))
	if err != nil {
		t.Fatal(err)
	}
	bc := cfg.browserAuthConfig()
	if bc == nil || bc.ClientID != "bcid" || bc.Audience != "aud" || bc.Issuer != "https://idp/" || bc.Scope != "openid profile email" {
		t.Fatalf("browserAuthConfig = %+v, want bcid/aud/default-scope", bc)
	}

	none, _ := parseServeConfig([]byte("operator-auth:\n  oidc:\n    issuer: x\n    audience: y\n"))
	if none.browserAuthConfig() != nil {
		t.Error("no browser-client-id should yield nil")
	}
}

func TestBrowserLoginAdminsEveryone(t *testing.T) {
	for name, tc := range map[string]struct {
		yaml string
		want bool
	}{
		"login, empty scope": {"    browser-client-id: b\n", true},
		"login, scope set":   {"    browser-client-id: b\n    require-scope: jam:admin\n", false},
		"no login, empty":    {"", false},
	} {
		cfg, err := parseServeConfig([]byte("operator-auth:\n  oidc:\n    issuer: https://idp/\n    audience: aud\n" + tc.yaml))
		if err != nil {
			t.Fatal(name, err)
		}
		if got := cfg.browserLoginAdminsEveryone(); got != tc.want {
			t.Errorf("%s: = %v, want %v", name, got, tc.want)
		}
	}
}

// The /app login asks for the operator scope (require-scope) so its access
// token can make the viewer an admin; openid is always present, once.
func TestBrowserAuthConfigRequestsOperatorScope(t *testing.T) {
	for name, extra := range map[string]string{
		"default scope":        "",
		"browser-scope set":    "    browser-scope: profile jam:admin\n",
		"browser-scope openid": "    browser-scope: openid email\n",
	} {
		t.Run(name, func(t *testing.T) {
			cfg, err := parseServeConfig([]byte("operator-auth:\n  oidc:\n    issuer: https://idp/\n    audience: aud\n    browser-client-id: bcid\n    require-scope: jam:admin\n" + extra))
			if err != nil {
				t.Fatal(err)
			}
			n := map[string]int{}
			for _, s := range strings.Fields(cfg.browserAuthConfig().Scope) {
				n[s]++
			}
			if n["openid"] != 1 || n["jam:admin"] != 1 {
				t.Fatalf("scope = %q, want openid and jam:admin exactly once each", cfg.browserAuthConfig().Scope)
			}
		})
	}
}

func TestUIHostsParsed(t *testing.T) {
	cfg, err := parseServeConfig([]byte("ui-hosts:\n  - jam.local.aethons.tools\n  - jam.internal\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.UIHosts) != 2 || cfg.UIHosts[0] != "jam.local.aethons.tools" || cfg.UIHosts[1] != "jam.internal" {
		t.Fatalf("UIHosts = %v, want the two configured hosts", cfg.UIHosts)
	}
	// ui-hosts is a known key (not flagged as unknown).
	if got := unknownServeKeys([]byte("ui-hosts: [a]\n")); len(got) != 0 {
		t.Fatalf("ui-hosts flagged as unknown: %v", got)
	}
}

func TestUIOriginsParsedAndValidated(t *testing.T) {
	cfg, err := parseServeConfig([]byte("ui-origins:\n  - http://localhost:8090\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.UIOrigins) != 1 || cfg.UIOrigins[0] != "http://localhost:8090" {
		t.Fatalf("UIOrigins = %v, want [http://localhost:8090]", cfg.UIOrigins)
	}
	if got := unknownServeKeys([]byte("ui-origins: [a]\n")); len(got) != 0 {
		t.Fatalf("ui-origins flagged as unknown: %v", got)
	}
	// An origin is scheme://host[:port] — no path, no bare host, no other scheme.
	for _, bad := range []string{"localhost:8090", "http://localhost:8090/ui", "ftp://x", "http://"} {
		if _, err := parseServeConfig([]byte("ui-origins: [\"" + bad + "\"]\n")); err == nil {
			t.Errorf("ui-origins %q accepted, want an error", bad)
		}
	}
}

func TestDevIdentityParsedAndLoopbackOnly(t *testing.T) {
	cfg, err := parseServeConfig([]byte("admin-listen: 127.0.0.1:8081\ndev-identity:\n  user: you\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DevIdentity == nil || cfg.DevIdentity.User != "you" {
		t.Fatalf("DevIdentity = %+v, want user you", cfg.DevIdentity)
	}
	// The pre-registry form {project, human} still parses, as the user named human.
	cfg, err = parseServeConfig([]byte("admin-listen: 127.0.0.1:8081\ndev-identity:\n  project: test\n  human: you\n"))
	if err != nil || cfg.DevIdentity.DeprecatedHuman != "you" || len(cfg.deprecated) == 0 {
		t.Fatalf("deprecated form = %+v (deprecated %v), %v", cfg.DevIdentity, cfg.deprecated, err)
	}
	if cfg.DevIdentity.DeprecatedProject != "test" {
		t.Fatalf("the deprecated form must keep its project for the legacy alias: %+v", cfg.DevIdentity)
	}
	for name, bad := range map[string]string{
		"off-loopback admin": "admin-listen: 0.0.0.0:8081\ndev-identity:\n  user: you\n",
		"missing user":       "admin-listen: 127.0.0.1:8081\ndev-identity:\n  project: test\n",
		"both forms":         "admin-listen: 127.0.0.1:8081\ndev-identity:\n  user: you\n  human: you\n",
		"human, no project":  "admin-listen: 127.0.0.1:8081\ndev-identity:\n  human: you\n",
	} {
		if _, err := parseServeConfig([]byte(bad)); err == nil {
			t.Errorf("%s: accepted, want an error", name)
		}
	}
}

func TestServeConfigStorePostgres(t *testing.T) {
	y := "store-postgres:\n  host: db\n  port: 5432\n  database: jam\n  user: jam\n  sslmode: verify-full\n  password-cred: jam-db\n"
	var c serveConfig
	if err := yaml.Unmarshal([]byte(y), &c); err != nil {
		t.Fatal(err)
	}
	if c.StorePostgres == nil {
		t.Fatal("StorePostgres is nil")
	}
	if c.StorePostgres.Host != "db" || c.StorePostgres.Port != 5432 || c.StorePostgres.Database != "jam" ||
		c.StorePostgres.User != "jam" || c.StorePostgres.SSLMode != "verify-full" || c.StorePostgres.PasswordCred != "jam-db" {
		t.Fatalf("StorePostgres = %+v", c.StorePostgres)
	}
	// Absent block => nil.
	var empty serveConfig
	if err := yaml.Unmarshal([]byte("listen: \":443\"\n"), &empty); err != nil {
		t.Fatal(err)
	}
	if empty.StorePostgres != nil {
		t.Fatalf("StorePostgres default = %+v, want nil", empty.StorePostgres)
	}
}

func TestValidateStorePostgres(t *testing.T) {
	// nil block passes validateStorePostgres; presence is enforced by validateStorage.
	if err := (serveConfig{}).validateStorePostgres(); err != nil {
		t.Fatalf("nil store-postgres should be valid: %v", err)
	}
	// missing required fields error.
	c := serveConfig{StorePostgres: &storePostgresConfig{Host: "db"}}
	if err := c.validateStorePostgres(); err == nil {
		t.Fatal("expected error for missing required fields")
	}
	// password-cred must resolve to a configured credential.
	c = serveConfig{
		Credentials:   map[string]credSpec{},
		StorePostgres: &storePostgresConfig{Host: "db", Database: "h", User: "u", SSLMode: "require", PasswordCred: "missing"},
	}
	if err := c.validateStorePostgres(); err == nil {
		t.Fatal("expected error when password-cred is not a configured credential")
	}
	c.Credentials["jam-db"] = credSpec{Command: []string{"echo", "pw"}}
	c.StorePostgres.PasswordCred = "jam-db"
	if err := c.validateStorePostgres(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
}

func TestValidateDiscord(t *testing.T) {
	var c serveConfig
	c.Runtime.Discord = &discordConfig{} // no bot-token-cred
	if err := c.validateDiscord(); err == nil {
		t.Fatal("expected error for missing bot-token-cred")
	}
	c.Credentials = map[string]credSpec{"discord-bot": {}}
	c.Runtime.Discord = &discordConfig{BotTokenCred: "discord-bot"}
	if err := c.validateDiscord(); err != nil {
		t.Fatalf("valid discord: %v", err)
	}
	var empty serveConfig // Discord unset → no-op
	if err := empty.validateDiscord(); err != nil {
		t.Fatalf("unset discord must be a no-op: %v", err)
	}
}

// runtime.wake parses, and is a known runtime key; an unknown runtime sub-key
// is reported (dotted) so a typo'd block doesn't vanish silently.
func TestRuntimeWakeParsedAndKnown(t *testing.T) {
	c, err := parseServeConfig([]byte("runtime:\n  wake:\n    poll-interval: 5s\n    wait-max: 2h\n    warm-timeout: 90s\n"))
	if err != nil {
		t.Fatal(err)
	}
	if w := c.Runtime.Wake; w == nil || w.PollInterval != "5s" || w.WaitMax != "2h" || w.WarmTimeout != "90s" {
		t.Fatalf("runtime.wake = %+v", c.Runtime.Wake)
	}
	if got := unknownServeKeys([]byte("runtime:\n  wake:\n    wait-max: 2h\n")); len(got) != 0 {
		t.Fatalf("unknown keys = %v, want none", got)
	}
	if got := unknownServeKeys([]byte("runtime:\n  wak:\n    wait-max: 2h\n")); len(got) != 1 || got[0] != "runtime.wak" {
		t.Fatalf("unknown keys = %v, want [runtime.wak]", got)
	}
}

// Each wake-on setting resolves runtime.wake > runtime.requisitioner > the engine
// default (zero), independently per field.
func TestWakeSettingsPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name string
		yaml string
		want wakeon.Config
	}{
		{"defaults", "runtime: {}\n", wakeon.Config{}},
		{"Requisitioner fallback", "runtime:\n  requisitioner:\n    wake-poll-interval: 15s\n    wait-max: 24h\n    warm-timeout: 5m\n",
			wakeon.Config{PollInterval: 15 * time.Second, MaxWait: 24 * time.Hour, WarmTimeout: 5 * time.Minute}},
		{"wake wins", "runtime:\n  wake:\n    poll-interval: 5s\n    wait-max: 2h\n    warm-timeout: 90s\n  requisitioner:\n    wake-poll-interval: 15s\n    wait-max: 24h\n    warm-timeout: 5m\n",
			wakeon.Config{PollInterval: 5 * time.Second, MaxWait: 2 * time.Hour, WarmTimeout: 90 * time.Second}},
		{"per field", "runtime:\n  wake:\n    wait-max: 2h\n  requisitioner:\n    wake-poll-interval: 15s\n    wait-max: 24h\n",
			wakeon.Config{PollInterval: 15 * time.Second, MaxWait: 2 * time.Hour}},
		{"wake only", "runtime:\n  wake:\n    warm-timeout: 90s\n", wakeon.Config{WarmTimeout: 90 * time.Second}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := parseServeConfig([]byte(tc.yaml))
			if err != nil {
				t.Fatal(err)
			}
			if got := c.wakeSettings(); got != tc.want {
				t.Fatalf("wakeSettings = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// An invalid runtime.wake duration is a config error (the Requisitioner's legacy
// fields stay lenient: invalid ⇒ engine default).
func TestValidateWake(t *testing.T) {
	if err := (serveConfig{}).validateWake(); err != nil {
		t.Fatalf("unset runtime.wake: %v", err)
	}
	for _, y := range []string{"poll-interval: soon", "wait-max: x", "warm-timeout: 1parsec"} {
		c, err := parseServeConfig([]byte("runtime:\n  wake:\n    " + y + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		if err := c.validateWake(); err == nil {
			t.Fatalf("%s: want a validation error", y)
		}
	}
	c, _ := parseServeConfig([]byte("runtime:\n  wake:\n    wait-max: 2h\n"))
	if err := c.validateWake(); err != nil {
		t.Fatalf("valid runtime.wake: %v", err)
	}
}

func TestParseServeConfigPool(t *testing.T) {
	cfg, err := parseServeConfig([]byte(`
pool:
  store: /var/lib/jam/pool.json
  cred-name: anthropic-sub
  refresh-interval: 5m
  refresh-margin: 15m
`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.Pool == nil || cfg.Pool.CredName != "anthropic-sub" || cfg.Pool.Store != "/var/lib/jam/pool.json" {
		t.Fatalf("pool block not parsed: %+v", cfg.Pool)
	}
	iv, mg, err := cfg.poolDurations()
	if err != nil {
		t.Fatalf("poolDurations: %v", err)
	}
	if iv != 5*time.Minute || mg != 15*time.Minute {
		t.Fatalf("durations = %v / %v", iv, mg)
	}
}

func TestValidatePoolRequiresStoreAndCred(t *testing.T) {
	c := serveConfig{Pool: &poolConfig{Store: "", CredName: "x"}}
	if err := c.validatePool(); err == nil {
		t.Fatal("missing store should fail validation")
	}
	c = serveConfig{Pool: &poolConfig{Store: "/p.json", CredName: ""}}
	if err := c.validatePool(); err == nil {
		t.Fatal("missing cred-name should fail validation")
	}
	c = serveConfig{Pool: &poolConfig{Store: "/p.json", CredName: "anthropic-sub"}}
	if err := c.validatePool(); err != nil {
		t.Fatalf("valid pool block should pass: %v", err)
	}
}

func TestPoolDurationsDefault(t *testing.T) {
	c := serveConfig{Pool: &poolConfig{Store: "/p.json", CredName: "x"}}
	iv, mg, err := c.poolDurations()
	if err != nil {
		t.Fatalf("poolDurations: %v", err)
	}
	if iv != 5*time.Minute || mg != 15*time.Minute {
		t.Fatalf("defaults = %v / %v, want 5m/15m", iv, mg)
	}
}

func TestParseClaudeAiOauth(t *testing.T) {
	data := []byte(`{"claudeAiOauth":{"accessToken":"sk-ant-oat01-AAA","refreshToken":"sk-ant-ort01-BBB","expiresAt":1893456000000,"subscriptionType":"pro"}}`)
	acct, err := parseClaudeAiOauth("pool-a", data)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if acct.Name != "pool-a" || acct.AccessToken != "sk-ant-oat01-AAA" || acct.RefreshToken != "sk-ant-ort01-BBB" {
		t.Fatalf("account = %+v", acct)
	}
	if acct.ExpiresAt.UnixMilli() != 1893456000000 {
		t.Fatalf("expiresAt = %v", acct.ExpiresAt)
	}
}

func TestParseClaudeAiOauthMissingTokens(t *testing.T) {
	if _, err := parseClaudeAiOauth("x", []byte(`{"claudeAiOauth":{"accessToken":"a"}}`)); err == nil {
		t.Fatal("missing refreshToken should error")
	}
	if _, err := parseClaudeAiOauth("x", []byte(`not json`)); err == nil {
		t.Fatal("bad json should error")
	}
}

// A credential the config names is supplied when a store has it, whether
// or not credentials: lists it, or when it is the pool's cred-name.
func TestCredSuppliedAsksStores(t *testing.T) {
	c := serveConfig{
		Credentials: map[string]credSpec{"git-pat": {}},
		Pool:        &poolConfig{Store: "/p.json", CredName: "anthropic-sub"},
	}
	inStore := func(n string) bool { return n == "stored-only" }
	ok := c.credSupplied(inStore)
	if !ok("stored-only") {
		t.Fatal("a name a store has should be supplied, though credentials: doesn't list it")
	}
	if ok("git-pat") {
		t.Fatal("a name listed under credentials: that no store has must not be supplied")
	}
	if !ok("anthropic-sub") {
		t.Fatal("the pool cred-name should be accepted (the pool resolves it)")
	}
	if ok("nope") {
		t.Fatal("an unknown name must not be supplied")
	}
	// No pool block ⇒ the pool cred name is not accepted.
	c2 := serveConfig{Credentials: map[string]credSpec{"git-pat": {}}}
	if c2.credSupplied(inStore)("anthropic-sub") {
		t.Fatal("without a pool block, the pool cred must not resolve")
	}
}

// The demand set is the credentials: keys plus every name the Jam's config
// names.
func TestDemandSetIncludesConfigNames(t *testing.T) {
	st := jam.NewMemStore()
	if _, err := st.CreateConnection(jam.Connection{Kind: "linear", Name: "lin", CredName: "lin-bot"}); err != nil {
		t.Fatal(err)
	}
	if err := st.AddDestination(jam.Destination{Name: "gh", CredName: "gh-pat"}); err != nil {
		t.Fatal(err)
	}
	d := serveConfig{Credentials: map[string]credSpec{"db-pw": {}}}.demandSet(st)
	for _, n := range []string{"db-pw", "lin-bot", "gh-pat"} {
		if !d(n) {
			t.Errorf("%s is not demanded", n)
		}
	}
	if d("nope") {
		t.Error("nope is demanded")
	}
}

func TestValidateCredentials_InlineStrategyRejected(t *testing.T) {
	cfg, err := parseServeConfig([]byte(`
credentials:
  anthropic-key:
    command: ["jam", "mint", "anthropic"]
`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := cfg.validateCredentials(); err == nil {
		t.Fatal("want error for an inline command under credentials:, got nil")
	}
}

func TestValidateCredentials_NameOnlyOK(t *testing.T) {
	cfg, err := parseServeConfig([]byte(`
credentials:
  anthropic-key:
  git-pat:
`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := cfg.validateCredentials(); err != nil {
		t.Fatalf("name-only credentials should validate: %v", err)
	}
	got := cfg.demandedCredentials()
	if len(got) != 2 || got[0] != "anthropic-key" || got[1] != "git-pat" {
		t.Fatalf("demandedCredentials = %v", got)
	}
}

func TestValidateCredentials_ExchangeGCP(t *testing.T) {
	cfg, err := parseServeConfig([]byte(`
credentials:
  git-pat:
  vertex-gcp: { exchange: gcp }
`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := cfg.validateCredentials(); err != nil {
		t.Fatalf("exchange: gcp should validate: %v", err)
	}
	if got := cfg.gcpCredentials(); len(got) != 1 || got[0] != "vertex-gcp" {
		t.Fatalf("gcpCredentials = %v", got)
	}
	if got := cfg.demandedCredentials(); len(got) != 2 {
		t.Fatalf("an exchange credential is still demanded: %v", got)
	}
	for name, yml := range map[string]string{
		"unknown exchange": "credentials:\n  c: { exchange: aws }\n",
		"pool credential":  "pool: { store: /tmp/p.json, cred-name: c }\ncredentials:\n  c: { exchange: gcp }\n",
	} {
		cfg, err := parseServeConfig([]byte(yml))
		if err != nil {
			t.Fatalf("%s: parse: %v", name, err)
		}
		if err := cfg.validateCredentials(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestCredentialsFilePath_DefaultUnderXDG(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/tmp/xdg")
	var cfg serveConfig
	if got := cfg.credentialsFilePath(); got != "/tmp/xdg/jam/credentials.yml" {
		t.Fatalf("default path = %q", got)
	}
	cfg.CredentialsFile = "/etc/jam/creds.yml"
	if got := cfg.credentialsFilePath(); got != "/etc/jam/creds.yml" {
		t.Fatalf("explicit path = %q", got)
	}
}

func TestValidateDiscord_InlineBotTokenRejected(t *testing.T) {
	cfg, err := parseServeConfig([]byte(`
credentials:
  discord-bot:
runtime:
  discord:
    bot-token: { value: "x" }
`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := cfg.validateDiscord(); err == nil {
		t.Fatal("want error for inline runtime.discord.bot-token, got nil")
	}
}

func TestValidateDiscord_CredReferenceOK(t *testing.T) {
	cfg, err := parseServeConfig([]byte(`
credentials:
  discord-bot:
runtime:
  discord:
    bot-token-cred: discord-bot
`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := cfg.validateDiscord(); err != nil {
		t.Fatalf("bot-token-cred reference should validate: %v", err)
	}
}

func TestValidateDiscord_CredMustBeDemanded(t *testing.T) {
	cfg, err := parseServeConfig([]byte(`
runtime:
  discord:
    bot-token-cred: nope
`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := cfg.validateDiscord(); err == nil {
		t.Fatal("want error: bot-token-cred names an undemanded credential")
	}
}

func TestValidateRequisitioner_InlineTrackerTokenRejected(t *testing.T) {
	cfg, err := parseServeConfig([]byte(`
credentials:
  linear-bot:
runtime:
  requisitioner:
    role: worker
    max-concurrent: 1
    linear: { team: T }
    tracker-token: { value: "x" }
`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := cfg.validateRequisitioner(); err == nil {
		t.Fatal("want error for inline runtime.requisitioner.tracker-token, got nil")
	}
}

func TestValidateRequisitioner_CredReferenceOK(t *testing.T) {
	cfg, err := parseServeConfig([]byte(`
credentials:
  linear-bot:
runtime:
  requisitioner:
    role: worker
    max-concurrent: 1
    linear: { team: T }
    tracker-token-cred: linear-bot
`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := cfg.validateRequisitioner(); err != nil {
		t.Fatalf("tracker-token-cred reference should validate: %v", err)
	}
}

func TestValidateDiscord_PoolCredNotAccepted(t *testing.T) {
	cfg := serveConfig{}
	cfg.Pool = &poolConfig{CredName: "anthropic-sub"}
	cfg.Runtime.Discord = &discordConfig{BotTokenCred: "anthropic-sub"}
	if err := cfg.validateDiscord(); err == nil {
		t.Fatal("want error: the pool cred is not a demanded credentials: key")
	}
}

func TestValidateRequisitioner_PoolCredNotAccepted(t *testing.T) {
	cfg := serveConfig{}
	cfg.Pool = &poolConfig{CredName: "anthropic-sub"}
	cfg.Runtime.Requisitioner = &requisitionerConfig{Role: "w", MaxConcurrent: 1, Linear: &kit.LinearTracker{}, TrackerTokenCred: "anthropic-sub"}
	if err := cfg.validateRequisitioner(); err == nil {
		t.Fatal("want error: the pool cred is not a demanded credentials: key")
	}
}

func TestParseServeConfigSessionEvents(t *testing.T) {
	c, err := parseServeConfig([]byte("session-events-retention: 30d\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.SessionEventsRetention != "30d" {
		t.Fatalf("%+v", c)
	}
	if err := c.validateSessionEvents(); err != nil {
		t.Fatal(err)
	}
	bad, _ := parseServeConfig([]byte("session-events-retention: forever\n"))
	if err := bad.validateSessionEvents(); err == nil {
		t.Fatal("want a validation error")
	}
}

func TestValidateRemovedStorageKeys(t *testing.T) {
	pg := "store-postgres: {host: h, port: 5432, database: d, user: u, password-cred: p, sslmode: disable}\n"
	for _, key := range []string{"store: /var/lib/jam/store.json", "intercom-log: /var/lib/jam/log.jsonl", "session-events-dir: /var/lib/jam/events"} {
		name := strings.SplitN(key, ":", 2)[0]
		// Without store-postgres: export/import migration hint.
		c, err := parseServeConfig([]byte(key + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		err = c.validateStorage()
		if err == nil || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), "jam export") || !strings.Contains(err.Error(), "not migrated") {
			t.Errorf("%s: want removed-key error naming it with the export/import hint, got %v", name, err)
		}
		// With store-postgres: the key was ignored, so just delete it.
		c, err = parseServeConfig([]byte(pg + key + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		err = c.validateStorage()
		if err == nil || !strings.Contains(err.Error(), name+" is no longer supported; remove it") || !strings.Contains(err.Error(), "no migration") || strings.Contains(err.Error(), "jam export") {
			t.Errorf("%s (postgres set): want remove-it/no-migration error without export hint, got %v", name, err)
		}
	}
}

func TestValidateStorageRequiresPostgres(t *testing.T) {
	c, _ := parseServeConfig([]byte("listen: \":443\"\n"))
	if err := c.validateStorage(); err == nil || !strings.Contains(err.Error(), "store-postgres") {
		t.Fatalf("want store-postgres required, got %v", err)
	}
	ok, _ := parseServeConfig([]byte("store-postgres: {host: h, port: 5432, database: d, user: u, password-cred: p, sslmode: disable}\n"))
	if err := ok.validateStorage(); err != nil {
		t.Fatalf("valid postgres config: %v", err)
	}
}

func TestStateDirDefault(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "/xdg/state")
	if got, err := (serveConfig{}).stateDir(); err != nil || got != "/xdg/state/jam" {
		t.Fatalf("XDG: got %q, %v", got, err)
	}
	t.Setenv("XDG_STATE_HOME", "")
	home, _ := os.UserHomeDir()
	if got, err := (serveConfig{}).stateDir(); err != nil || got != filepath.Join(home, ".local", "state", "jam") {
		t.Fatalf("home default: got %q, %v", got, err)
	}
	c, _ := parseServeConfig([]byte("state-dir: /srv/jam-state\n"))
	if got, err := c.stateDir(); err != nil || got != "/srv/jam-state" {
		t.Fatalf("explicit: got %q, %v", got, err)
	}
}

func TestStateDirRejectsRelative(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "rel/state")
	if _, err := (serveConfig{}).stateDir(); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("relative XDG: want error, got %v", err)
	}
	t.Setenv("XDG_STATE_HOME", "")
	c, _ := parseServeConfig([]byte("state-dir: rel/state\n"))
	if _, err := c.stateDir(); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("relative explicit: want error, got %v", err)
	}
	t.Setenv("HOME", "")
	if _, err := (serveConfig{}).stateDir(); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("HOME unset: want error, got %v", err)
	}
}

func TestRelayStatePaths(t *testing.T) {
	c, m, r := relayStatePaths("/srv/state")
	if c != "/srv/state/relay-cursors.json" || m != "/srv/state/relay-markers.json" || r != "/srv/state/relay-receipts.json" {
		t.Fatalf("%s %s %s", c, m, r)
	}
}

// credNames (what the UI suggests) lists the credentials: keys and the pool's credential.
func TestCredNames(t *testing.T) {
	c := serveConfig{Credentials: map[string]credSpec{"gh-pat": {}, "anth-key": {}}, Pool: &poolConfig{CredName: "pool-cred"}}
	got := c.credNames()
	want := []string{"anth-key", "gh-pat", "pool-cred"}
	if !slices.Equal(got, want) {
		t.Fatalf("credNames = %v, want %v", got, want)
	}
	// a pool reusing a listed credential isn't listed twice
	c.Pool.CredName = "gh-pat"
	if got := c.credNames(); !slices.Equal(got, []string{"anth-key", "gh-pat"}) {
		t.Errorf("credNames with shared pool cred = %v", got)
	}
}

// The escalation poll interval: runtime.escalation-poll-interval wins over
// runtime.requisitioner's key (kept for compatibility); neither = default.
func TestEscalationPollInterval(t *testing.T) {
	for yml, want := range map[string]time.Duration{
		"runtime:\n  escalation-poll-interval: 10s\n  requisitioner:\n    escalation-poll-interval: 20s\n": 10 * time.Second,
		"runtime:\n  requisitioner:\n    escalation-poll-interval: 20s\n":                                  20 * time.Second,
		"runtime:\n  listen: x\n": 0,
	} {
		cfg, err := parseServeConfig([]byte(yml))
		if err != nil {
			t.Fatalf("%q: %v", yml, err)
		}
		if got := cfg.escalationPollInterval(); got != want {
			t.Errorf("%q = %v, want %v", yml, got, want)
		}
	}
	bad, err := parseServeConfig([]byte("runtime:\n  escalation-poll-interval: soon\n"))
	if err == nil && bad.validateWake() == nil {
		t.Fatal("an invalid runtime.escalation-poll-interval must be refused")
	}
}

// runtime.agent-wakes is the agent-to-agent limit's count and window
// (8 and 10 minutes unset); runtime.wake.session-wake-limit is its count's
// deprecated alias.
func TestAgentWakes(t *testing.T) {
	for yml, want := range map[string]wakeon.AgentWakes{
		"runtime:\n  listen: x\n":                                  {Count: 8, Window: 10 * time.Minute},
		"runtime:\n  agent-wakes:\n    count: 3\n    window: 2m\n": {Count: 3, Window: 2 * time.Minute},
		"runtime:\n  agent-wakes:\n    window: 1h\n":               {Count: 8, Window: time.Hour},
		"runtime:\n  agent-wakes:\n    count: 0\n":                 {Count: 0, Window: 10 * time.Minute},
		"runtime:\n  wake:\n    session-wake-limit: 3\n":           {Count: 3, Window: 10 * time.Minute},
		"runtime:\n  wake:\n    session-wake-limit: 0\n":           {Count: 0, Window: 10 * time.Minute},
	} {
		cfg, err := parseServeConfig([]byte(yml))
		if err != nil || cfg.validateWake() != nil {
			t.Fatalf("%q: %v / %v", yml, err, cfg.validateWake())
		}
		if got := cfg.agentWakes(); got != want {
			t.Errorf("%q = %+v, want %+v", yml, got, want)
		}
	}
	alias, _ := parseServeConfig([]byte("runtime:\n  wake:\n    session-wake-limit: 3\n"))
	if !slices.Contains(alias.deprecated, [2]string{"runtime.wake.session-wake-limit", "runtime.agent-wakes.count"}) {
		t.Errorf("the alias must warn: deprecated = %v", alias.deprecated)
	}
	if _, err := parseServeConfig([]byte("runtime:\n  agent-wakes:\n    count: 3\n  wake:\n    session-wake-limit: 4\n")); err == nil {
		t.Error("the count under both names must be refused")
	}
	for _, yml := range []string{
		"runtime:\n  agent-wakes:\n    count: -1\n",
		"runtime:\n  wake:\n    session-wake-limit: -1\n",
		"runtime:\n  agent-wakes:\n    window: soon\n",
		"runtime:\n  agent-wakes:\n    window: 0s\n",
	} {
		bad, err := parseServeConfig([]byte(yml))
		if err == nil && bad.validateWake() == nil {
			t.Errorf("%q must be refused", yml)
		}
	}
}

// display-name is optional, one line, at most 64 characters; it is trimmed.
func TestDisplayNameConfig(t *testing.T) {
	cfg, err := parseServeConfig([]byte("display-name: \"  Aethon  \"\nlisten: 127.0.0.1:8443\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.validateDisplayName(); err != nil || cfg.displayName() != "Aethon" {
		t.Fatalf("display-name = %q, %v", cfg.displayName(), err)
	}
	if (serveConfig{}).validateDisplayName() != nil || (serveConfig{}).displayName() != "" {
		t.Error("an unset display-name is valid and empty")
	}
	if (serveConfig{DisplayName: "   "}).displayName() != "" {
		t.Error("a whitespace-only display-name is unset")
	}
	for _, bad := range []string{"two\nlines", "tab\there", "line\u2028sep", "zero\u200bwidth", "bidi\u202eoverride", strings.Repeat("x", 65)} {
		if err := (serveConfig{DisplayName: bad}).validateDisplayName(); err == nil {
			t.Errorf("display-name %q should be refused", bad)
		}
	}
	if err := (serveConfig{DisplayName: strings.Repeat("é", 64)}).validateDisplayName(); err != nil {
		t.Errorf("64 characters (not bytes) is fine: %v", err)
	}
}

func TestValidateMetrics(t *testing.T) {
	ok, err := parseServeConfig([]byte("credentials:\n  prom-scrape:\nmetrics:\n  token-cred: prom-scrape\n  alertmanager-url: http://localhost:9093\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := ok.validateMetrics(); err != nil {
		t.Fatalf("valid metrics refused: %v", err)
	}
	for name, yml := range map[string]string{
		"no token-cred":    "metrics: {}\n",
		"undemanded cred":  "metrics:\n  token-cred: nope\n",
		"bad alertmanager": "credentials:\n  t:\nmetrics:\n  token-cred: t\n  alertmanager-url: ftp://x\n",
		"gcp cred":         "credentials:\n  g: { exchange: gcp }\nmetrics:\n  token-cred: g\n",
		"pool cred":        "credentials:\n  sub:\npool: { store: /tmp/p.json, cred-name: sub }\nmetrics:\n  token-cred: sub\n",
	} {
		c, err := parseServeConfig([]byte(yml))
		if err != nil {
			t.Fatalf("%s: parse: %v", name, err)
		}
		if err := c.validateMetrics(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	none, _ := parseServeConfig([]byte("listen: :443\n"))
	if err := none.validateMetrics(); err != nil {
		t.Fatalf("absent metrics must validate: %v", err)
	}
}

func TestValidateSSH(t *testing.T) {
	ok, err := parseServeConfig([]byte("credentials:\n  jam-ssh-ca:\nssh:\n  ca-cred: jam-ssh-ca\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := ok.validateSSH(); err != nil {
		t.Fatalf("valid ssh refused: %v", err)
	}
	if ok.SSH.CACred != "jam-ssh-ca" {
		t.Fatalf("ca-cred = %q", ok.SSH.CACred)
	}
	for name, yml := range map[string]string{
		"no ca-cred":      "ssh: {}\n",
		"undemanded cred": "ssh:\n  ca-cred: nope\n",
		"gcp cred":        "credentials:\n  g: { exchange: gcp }\nssh:\n  ca-cred: g\n",
		"pool cred":       "credentials:\n  sub:\npool: { store: /tmp/p.json, cred-name: sub }\nssh:\n  ca-cred: sub\n",
	} {
		c, err := parseServeConfig([]byte(yml))
		if err != nil {
			t.Fatalf("%s: parse: %v", name, err)
		}
		if err := c.validateSSH(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	none, _ := parseServeConfig([]byte("listen: :443\n"))
	if err := none.validateSSH(); err != nil {
		t.Fatalf("absent ssh must validate: %v", err)
	}
}

// resolveSSHCA builds the CA from the demanded credential; absent ssh is nil;
// a bad key fails without echoing the key.
func TestResolveSSHCA(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, _ := ssh.MarshalPrivateKey(priv, "")
	// The credential value arrives trimmed of its trailing newline (command
	// sources) — it must still parse.
	keyPEM := strings.TrimSuffix(string(pem.EncodeToMemory(block)), "\n")
	cfg := serveConfig{SSH: &sshConfig{CACred: "jam-ssh-ca"}}
	ca, err := resolveSSHCA(cfg, jam.NewSecretResolver(runner.OS{}, map[string]secret.Spec{"jam-ssh-ca": {Name: "jam-ssh-ca", Literal: true, Value: keyPEM}}))
	if err != nil || ca == nil {
		t.Fatalf("resolveSSHCA = %v, %v", ca, err)
	}
	want, _ := ssh.NewPublicKey(priv.Public())
	if !bytes.Equal(ca.PublicKey(), ssh.MarshalAuthorizedKey(want)) {
		t.Fatalf("public key = %q", ca.PublicKey())
	}

	if ca, err := resolveSSHCA(serveConfig{}, nil); ca != nil || err != nil {
		t.Fatalf("absent ssh = %v, %v; want nil, nil", ca, err)
	}

	bad := "-----BEGIN OPENSSH PRIVATE KEY-----\nc2VjcmV0LWtleS1tYXRlcmlhbA==\n-----END OPENSSH PRIVATE KEY-----"
	_, err = resolveSSHCA(cfg, jam.NewSecretResolver(runner.OS{}, map[string]secret.Spec{"jam-ssh-ca": {Name: "jam-ssh-ca", Literal: true, Value: bad}}))
	if err == nil || strings.Contains(err.Error(), "c2VjcmV0") || !strings.Contains(err.Error(), "jam-ssh-ca") {
		t.Fatalf("err = %v; want a failure naming the cred, never the key", err)
	}
}

func TestCredFixHint(t *testing.T) {
	c, _ := parseServeConfig([]byte("credentials:\n  vertex-gcp: { exchange: gcp }\n  git-pat:\npool: { store: /tmp/p.json, cred-name: anthropic-sub }\n"))
	if h := c.credFixHint("vertex-gcp"); !strings.Contains(h, "gcloud auth application-default login") {
		t.Errorf("gcp hint = %q", h)
	}
	if h := c.credFixHint("anthropic-sub"); !strings.Contains(h, "jam pool list") {
		t.Errorf("pool hint = %q", h)
	}
	if h := c.credFixHint("git-pat"); !strings.Contains(h, "git-pat") || !strings.Contains(h, "credentials") {
		t.Errorf("default hint = %q", h)
	}
}

func TestValidatePreviews(t *testing.T) {
	const base = "admin-listen: 0.0.0.0:8443\nadmin-tls: { cert: /a.crt, key: /a.key }\noperator-auth:\n  oidc: { issuer: https://idp.example, browser-client-id: web }\n"
	const block = "previews:\n  domain: preview.jam.example\n  tls: { cert: /p.crt, key: /p.key }\n"
	ok, err := parseServeConfig([]byte(base + block))
	if err != nil {
		t.Fatal(err)
	}
	if err := ok.validatePreviews(); err != nil {
		t.Fatalf("valid previews refused: %v", err)
	}
	if ok.Previews == nil || ok.Previews.Domain != "preview.jam.example" || ok.Previews.TLS == nil || ok.Previews.TLS.Cert != "/p.crt" || ok.Previews.TLS.Key != "/p.key" {
		t.Fatalf("previews parsed as %+v", ok.Previews)
	}
	for name, yml := range map[string]string{
		"missing tls":          base + "previews:\n  domain: preview.jam.example\n",
		"missing tls key":      base + "previews:\n  domain: preview.jam.example\n  tls: { cert: /p.crt }\n",
		"admin not TLS":        "admin-listen: 127.0.0.1:8080\noperator-auth:\n  oidc: { issuer: https://idp.example, browser-client-id: web }\n" + block,
		"no admin listener":    "operator-auth:\n  oidc: { issuer: https://idp.example, browser-client-id: web }\n" + block,
		"no browser-client-id": "admin-listen: 0.0.0.0:8443\nadmin-tls: { cert: /a.crt, key: /a.key }\noperator-auth:\n  oidc: { issuer: https://idp.example, device-client-id: cli }\n" + block,
		"no oidc":              "admin-listen: 127.0.0.1:8443\nadmin-tls: { cert: /a.crt, key: /a.key }\n" + block,
		"uppercase domain":     base + "previews:\n  domain: Preview.Jam.Example\n  tls: { cert: /p.crt, key: /p.key }\n",
		"single label":         base + "previews:\n  domain: example\n  tls: { cert: /p.crt, key: /p.key }\n",
		"empty label":          base + "previews:\n  domain: a..b\n  tls: { cert: /p.crt, key: /p.key }\n",
		"no domain":            base + "previews:\n  tls: { cert: /p.crt, key: /p.key }\n",
		"hyphen edge":          base + "previews:\n  domain: -a.example\n  tls: { cert: /p.crt, key: /p.key }\n",
		"admin host is login":  "admin-listen: jam.preview.jam.example:8443\nadmin-tls: { cert: /a.crt, key: /a.key }\noperator-auth:\n  oidc: { issuer: https://idp.example, browser-client-id: web }\n" + block,
		"admin host under":     "admin-listen: Admin.Preview.Jam.Example:8443\nadmin-tls: { cert: /a.crt, key: /a.key }\noperator-auth:\n  oidc: { issuer: https://idp.example, browser-client-id: web }\n" + block,
		"admin host is domain": "admin-listen: preview.jam.example:8443\nadmin-tls: { cert: /a.crt, key: /a.key }\noperator-auth:\n  oidc: { issuer: https://idp.example, browser-client-id: web }\n" + block,
		"ui-host under":        base + "ui-hosts: [ui.preview.jam.example]\n" + block,
	} {
		c, err := parseServeConfig([]byte(yml))
		if err != nil {
			t.Fatalf("%s: parse: %v", name, err)
		}
		if err := c.validatePreviews(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	named, _ := parseServeConfig([]byte("admin-listen: jam.example:8443\nadmin-tls: { cert: /a.crt, key: /a.key }\noperator-auth:\n  oidc: { issuer: https://idp.example, browser-client-id: web }\n" + block))
	if err := named.validatePreviews(); err != nil {
		t.Fatalf("admin host outside the domain refused: %v", err)
	}
	none, _ := parseServeConfig([]byte("listen: :443\n"))
	if err := none.validatePreviews(); err != nil {
		t.Fatalf("absent previews must validate: %v", err)
	}
	if unknown := unknownServeKeys([]byte(base + block)); len(unknown) != 0 {
		t.Fatalf("previews flagged unknown: %v", unknown)
	}
}

func TestValidateKits(t *testing.T) {
	ok, err := parseServeConfig([]byte("credentials:\n  gh-kits:\n  gl:\nkits:\n  git:\n    - url: https://github.com/acme/\n      cred: gh-kits\n    - url: http://127.0.0.1:3000/\n      cred: gl\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := ok.validateKits(); err != nil {
		t.Fatalf("valid kits refused: %v", err)
	}
	if len(ok.Kits.Git) != 2 || ok.Kits.Git[0].Cred != "gh-kits" {
		t.Fatalf("kits = %+v", ok.Kits)
	}
	for name, yml := range map[string]string{
		"http url":        "credentials:\n  c:\nkits:\n  git:\n    - {url: \"http://git.example.com/a/\", cred: c}\n",
		"ftp url":         "credentials:\n  c:\nkits:\n  git:\n    - {url: \"ftp://git.example.com/a/\", cred: c}\n",
		"userinfo":        "credentials:\n  c:\nkits:\n  git:\n    - {url: \"https://u:p@git.example.com/a/\", cred: c}\n",
		"no trailing /":   "credentials:\n  c:\nkits:\n  git:\n    - {url: \"https://git.example.com/a\", cred: c}\n",
		"single-label":    "credentials:\n  c:\nkits:\n  git:\n    - {url: \"https://gitserver/a/\", cred: c}\n",
		"empty url":       "credentials:\n  c:\nkits:\n  git:\n    - {cred: c}\n",
		"no cred":         "kits:\n  git:\n    - {url: \"https://git.example.com/a/\"}\n",
		"undemanded cred": "kits:\n  git:\n    - {url: \"https://git.example.com/a/\", cred: nope}\n",
		"gcp cred":        "credentials:\n  g: { exchange: gcp }\nkits:\n  git:\n    - {url: \"https://git.example.com/a/\", cred: g}\n",
		"pool cred":       "credentials:\n  sub:\npool: { store: /tmp/p.json, cred-name: sub }\nkits:\n  git:\n    - {url: \"https://git.example.com/a/\", cred: sub}\n",
		"duplicate":       "credentials:\n  c:\nkits:\n  git:\n    - {url: \"https://git.example.com/a/\", cred: c}\n    - {url: \"https://GIT.example.com/a/\", cred: c}\n",
	} {
		c, err := parseServeConfig([]byte(yml))
		if err != nil {
			t.Fatalf("%s: parse: %v", name, err)
		}
		err = c.validateKits()
		if err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), "u:p") {
			t.Errorf("%s: error echoes userinfo: %v", name, err)
		}
	}
	none, _ := parseServeConfig([]byte("listen: :443\n"))
	if err := none.validateKits(); err != nil {
		t.Fatalf("absent kits must validate: %v", err)
	}
}

func TestValidateBlobs(t *testing.T) {
	const creds = "credentials:\n  bk:\n  bs:\n"
	ok, err := parseServeConfig([]byte(creds + "blobs:\n  endpoint: https://s3.example.com\n  bucket: jam\n  region: us-east-1\n  access-key-cred: bk\n  secret-key-cred: bs\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := ok.validateBlobs(); err != nil {
		t.Fatalf("valid blobs refused: %v", err)
	}
	if got := ok.Blobs.maxBytes(); got != 25<<20 {
		t.Fatalf("default max = %d", got)
	}
	sized, _ := parseServeConfig([]byte(creds + "blobs:\n  endpoint: http://minio.internal:9000\n  bucket: jam\n  path-style: true\n  max-size: 100MB\n  access-key-cred: bk\n  secret-key-cred: bs\n"))
	if err := sized.validateBlobs(); err != nil || sized.Blobs.maxBytes() != 100<<20 || !sized.Blobs.PathStyle {
		t.Fatalf("sized = %+v, %v", sized.Blobs, err)
	}
	base := "  access-key-cred: bk\n  secret-key-cred: bs\n"
	for name, yml := range map[string]string{
		"no endpoint":       creds + "blobs:\n  bucket: jam\n" + base,
		"bad endpoint":      creds + "blobs:\n  endpoint: s3.example.com\n  bucket: jam\n" + base,
		"userinfo endpoint": creds + "blobs:\n  endpoint: https://u:p@s3.example.com\n  bucket: jam\n" + base,
		"no bucket":         creds + "blobs:\n  endpoint: https://s3.example.com\n" + base,
		"undemanded cred":   creds + "blobs:\n  endpoint: https://s3.example.com\n  bucket: jam\n  access-key-cred: nope\n  secret-key-cred: bs\n",
		"no secret cred":    creds + "blobs:\n  endpoint: https://s3.example.com\n  bucket: jam\n  access-key-cred: bk\n",
		"bad size":          creds + "blobs:\n  endpoint: https://s3.example.com\n  bucket: jam\n  max-size: lots\n" + base,
		"too big":           creds + "blobs:\n  endpoint: https://s3.example.com\n  bucket: jam\n  max-size: 2GB\n" + base,
		"overflow":          creds + "blobs:\n  endpoint: https://s3.example.com\n  bucket: jam\n  max-size: 8589934592GB\n" + base,
		"wraps to zero":     creds + "blobs:\n  endpoint: https://s3.example.com\n  bucket: jam\n  max-size: 17179869184GB\n" + base,
		"zero":              creds + "blobs:\n  endpoint: https://s3.example.com\n  bucket: jam\n  max-size: 0MB\n" + base,
		"gcp cred":          "credentials:\n  g: { exchange: gcp }\n  bs:\nblobs:\n  endpoint: https://s3.example.com\n  bucket: jam\n  access-key-cred: g\n  secret-key-cred: bs\n",
	} {
		c, err := parseServeConfig([]byte(yml))
		if err != nil {
			t.Fatalf("%s: parse: %v", name, err)
		}
		if err := c.validateBlobs(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	none, _ := parseServeConfig([]byte("listen: :443\n"))
	if err := none.validateBlobs(); err != nil {
		t.Fatalf("absent blobs must validate: %v", err)
	}
}

// The dev sample config parses, its blobs block (dev/docker-compose.yml's
// Garage) validates, and it runs studios on Studio Managers.
func TestDevSampleConfigValidates(t *testing.T) {
	b, err := os.ReadFile("../../dev/examples/jam.dev.yml.example")
	if err != nil {
		t.Fatal(err)
	}
	c, err := parseServeConfig(b)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.validateBlobs(); err != nil || c.Blobs == nil {
		t.Fatalf("blobs: %+v %v", c.Blobs, err)
	}
	if !c.Runtime.StudioManagers {
		t.Error("runtime.studio-managers should be true")
	}
}

func ghBlock() *kit.GitHubTracker {
	return &kit.GitHubTracker{Repo: "acme/board", States: kit.StateMap{Ready: "status:ready", InProgress: "status:in-progress",
		InReview: "status:in-review", NeedsInput: "status:needs-input", Blocked: "status:blocked"}}
}

func glBlock() *kit.GitLabTracker {
	return &kit.GitLabTracker{Project: "acme/board", States: kit.StateMap{Ready: "status::ready", InProgress: "status::in-progress",
		InReview: "status::in-review", NeedsInput: "status::needs-input", Blocked: "status::blocked"}}
}

func TestValidateRequisitionerTrackerChoice(t *testing.T) {
	for name, tc := range map[string]struct {
		mutate func(*requisitionerConfig)
		want   string // "" = valid
	}{
		"github":          {func(d *requisitionerConfig) { d.GitHub = ghBlock() }, ""},
		"linear":          {func(d *requisitionerConfig) { d.Linear = &kit.LinearTracker{Team: "T"} }, ""},
		"neither":         {func(d *requisitionerConfig) {}, "runtime.requisitioner: set exactly one of linear, github or gitlab"},
		"both":            {func(d *requisitionerConfig) { d.Linear, d.GitHub = &kit.LinearTracker{Team: "T"}, ghBlock() }, "runtime.requisitioner: set exactly one of linear, github or gitlab"},
		"padded repo":     {func(d *requisitionerConfig) { d.GitHub = ghBlock(); d.GitHub.Repo = " acme/board " }, ""}, // checked trimmed, as NewJam uses it
		"bad repo":        {func(d *requisitionerConfig) { d.GitHub = ghBlock(); d.GitHub.Repo = "acme" }, "runtime.requisitioner.github.repo: github repo must be owner/name"},
		"dot-dot repo":    {func(d *requisitionerConfig) { d.GitHub = ghBlock(); d.GitHub.Repo = "acme/.." }, "github repo must be owner/name"},
		"missing state":   {func(d *requisitionerConfig) { d.GitHub = ghBlock(); d.GitHub.States.Blocked = "" }, "runtime.requisitioner.github.states.blocked is required"},
		"github + legacy": {func(d *requisitionerConfig) { d.GitHub, d.Connection, d.TrackerTokenCred = ghBlock(), "", "gh-bot" }, "tracker-token-cred is Linear-only"},
		"gitlab":          {func(d *requisitionerConfig) { d.GitLab = glBlock() }, ""},
		"gitlab nested":   {func(d *requisitionerConfig) { d.GitLab = glBlock(); d.GitLab.Project = "acme/sub/board" }, ""},
		"gitlab url":      {func(d *requisitionerConfig) { d.GitLab = glBlock(); d.GitLab.URL = "https://gl.example.com" }, ""},
		"gitlab bad url":  {func(d *requisitionerConfig) { d.GitLab = glBlock(); d.GitLab.URL = "gl.example.com" }, "runtime.requisitioner.gitlab.url"},
		"gitlab project":  {func(d *requisitionerConfig) { d.GitLab = glBlock(); d.GitLab.Project = "acme" }, "runtime.requisitioner.gitlab.project"},
		"gitlab dots":     {func(d *requisitionerConfig) { d.GitLab = glBlock(); d.GitLab.Project = "acme/../board" }, "runtime.requisitioner.gitlab.project"},
		"gitlab state":    {func(d *requisitionerConfig) { d.GitLab = glBlock(); d.GitLab.States.Ready = "" }, "runtime.requisitioner.gitlab.states.ready is required"},
		"gitlab + legacy": {func(d *requisitionerConfig) { d.GitLab, d.Connection, d.TrackerTokenCred = glBlock(), "", "gh-bot" }, "tracker-token-cred is Linear-only"},
		"linear + gitlab": {func(d *requisitionerConfig) { d.Linear, d.GitLab = &kit.LinearTracker{Team: "T"}, glBlock() }, "runtime.requisitioner: set exactly one of linear, github or gitlab"},
		"github + gitlab": {func(d *requisitionerConfig) { d.GitHub, d.GitLab = ghBlock(), glBlock() }, "runtime.requisitioner: set exactly one of linear, github or gitlab"},
		"all three": {func(d *requisitionerConfig) {
			d.Linear, d.GitHub, d.GitLab = &kit.LinearTracker{Team: "T"}, ghBlock(), glBlock()
		}, "runtime.requisitioner: set exactly one of linear, github or gitlab"},
	} {
		t.Run(name, func(t *testing.T) {
			c := serveConfig{Credentials: map[string]credSpec{"gh-bot": {}}}
			c.Runtime.Requisitioner = &requisitionerConfig{Role: "w", MaxConcurrent: 1, Connection: "gh-acme"}
			tc.mutate(c.Runtime.Requisitioner)
			err := c.validateRequisitioner()
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("validate = %v; want %q", err, tc.want)
			}
			if strings.HasPrefix(tc.want, "runtime.requisitioner: ") && err.Error() != tc.want {
				t.Fatalf("validate = %q; want exactly %q", err, tc.want)
			}
		})
	}
}

func TestParseRequisitionerGitHubBlock(t *testing.T) {
	cfg, err := parseServeConfig([]byte(`
runtime:
  requisitioner:
    role: worker
    max-concurrent: 1
    connection: gh-acme
    github:
      repo: acme/board
      poll-interval: 2m
      dispatch-label-prefix: "go:"
      states: { ready: "status:ready", in-progress: "status:in-progress", in-review: "status:in-review", needs-input: "status:needs-input", blocked: "status:blocked" }
`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	d := cfg.Runtime.Requisitioner
	if d.GitHub == nil || d.GitHub.Repo != "acme/board" || d.GitHub.DispatchLabelPrefix != "go:" || d.trackerKind() != "github" || d.pollInterval() != "2m" {
		t.Fatalf("github block = %+v", d.GitHub)
	}
	if err := cfg.validateRequisitioner(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	d.PollInterval = "45s"
	if d.pollInterval() != "45s" {
		t.Fatal("requisitioner poll-interval wins over the tracker block's")
	}
}

func TestParseRequisitionerGitLabBlock(t *testing.T) {
	cfg, err := parseServeConfig([]byte(`
runtime:
  requisitioner:
    role: worker
    max-concurrent: 1
    connection: gl-acme
    gitlab:
      project: acme/sub/board
      dispatch-label-prefix: "go:"
      states: { ready: "status::ready", in-progress: "status::in-progress", in-review: "status::in-review", needs-input: "status::needs-input", blocked: "status::blocked" }
`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	d := cfg.Runtime.Requisitioner
	if d.GitLab == nil || d.GitLab.Project != "acme/sub/board" || d.GitLab.BaseURL() != "https://gitlab.com" || d.trackerKind() != "gitlab" {
		t.Fatalf("gitlab block = %+v", d.GitLab)
	}
	if err := cfg.validateRequisitioner(); err != nil {
		t.Fatalf("validate: %v", err)
	}
}

// F10: a Linear requisitioner keeps its effective poll interval — its own
// poll-interval only; linear.poll-interval stays unhonoured.
func TestPollIntervalLinearUnchanged(t *testing.T) {
	d := &requisitionerConfig{Linear: &kit.LinearTracker{Team: "T", PollInterval: "5m"}}
	if d.trackerKind() != "linear" || d.pollInterval() != "" {
		t.Fatalf("linear: kind %q, poll %q; want linear and the Requisitioner default", d.trackerKind(), d.pollInterval())
	}
	d.PollInterval = "45s"
	if d.pollInterval() != "45s" {
		t.Fatalf("linear with its own poll-interval = %q", d.pollInterval())
	}
}

func TestValidateConfigRepo(t *testing.T) {
	ok, err := parseServeConfig([]byte("credentials:\n  jam-git:\nconfig:\n  github:\n    url: https://github.com/acme/jam-config\n    cred: jam-git\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := ok.validateConfigRepo(); err != nil {
		t.Fatalf("valid config repo refused: %v", err)
	}
	if got := ok.followedSource(); got != (gitsource.Source{Repo: "https://github.com/acme/jam-config", Ref: "main"}) {
		t.Fatalf("followed = %+v", got)
	}
	full, _ := parseServeConfig([]byte("credentials:\n  c:\nconfig:\n  github: {url: \"https://github.com/acme/jam-config\", cred: c, branch: live, dir: jam/prod}\n"))
	if err := full.validateConfigRepo(); err != nil {
		t.Fatal(err)
	}
	if got := full.followedSource(); got != (gitsource.Source{Repo: "https://github.com/acme/jam-config", Dir: "jam/prod", Ref: "live"}) {
		t.Fatalf("followed = %+v", got)
	}
	for name, yml := range map[string]string{
		"no url":          "credentials:\n  c:\nconfig:\n  github: {cred: c}\n",
		"http url":        "credentials:\n  c:\nconfig:\n  github: {url: \"http://git.example.com/a\", cred: c}\n",
		"userinfo":        "credentials:\n  c:\nconfig:\n  github: {url: \"https://u:p@git.example.com/a\", cred: c}\n",
		"no cred":         "config:\n  github: {url: \"https://git.example.com/a\"}\n",
		"undemanded cred": "config:\n  github: {url: \"https://git.example.com/a\", cred: nope}\n",
		"pool cred":       "credentials:\n  sub:\npool: { store: /tmp/p.json, cred-name: sub }\nconfig:\n  github: {url: \"https://git.example.com/a\", cred: sub}\n",
		"gcp cred":        "credentials:\n  g: { exchange: gcp }\nconfig:\n  github: {url: \"https://git.example.com/a\", cred: g}\n",
		"unclean dir":     "credentials:\n  c:\nconfig:\n  github: {url: \"https://git.example.com/a\", cred: c, dir: \"../x\"}\n",
		"empty block":     "config: {}\n",
	} {
		c, err := parseServeConfig([]byte(yml))
		if err != nil {
			t.Fatalf("%s: parse: %v", name, err)
		}
		err = c.validateConfigRepo()
		if err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), "u:p") || !strings.Contains(err.Error(), "config") {
			t.Errorf("%s: error %q", name, err)
		}
	}
	none, _ := parseServeConfig([]byte("listen: :443\n"))
	if err := none.validateConfigRepo(); err != nil || none.followedSource() != (gitsource.Source{}) {
		t.Fatalf("absent config: %v %+v", err, none.followedSource())
	}
}

func TestResolveKitFetcherAddsConfigRepoCred(t *testing.T) {
	cfg, _ := parseServeConfig([]byte("credentials:\n  c:\nconfig:\n  github: {url: \"https://github.com/acme/jam-config\", cred: c}\n"))
	f, err := resolveKitFetcher(cfg, jam.NewSecretResolver(runner.OS{}, map[string]secret.Spec{"c": {Name: "c", Value: "tok", Literal: true}}))
	if err != nil {
		t.Fatal(err)
	}
	if cr, ok := f.Creds.For("https://github.com/acme/jam-config"); !ok || cr.Name != "c" {
		t.Fatalf("cred = %v %v", cr, ok)
	}
}

func TestValidateConfigRepoGitLab(t *testing.T) {
	ok, err := parseServeConfig([]byte("credentials:\n  gl:\nconfig:\n  gitlab:\n    url: https://gitlab.com/aethons-tools/jam-config\n    cred: gl\n    dir: config\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := ok.validateConfigRepo(); err != nil {
		t.Fatalf("valid gitlab refused: %v", err)
	}
	if got := ok.followedSource(); got != (gitsource.Source{Repo: "https://gitlab.com/aethons-tools/jam-config", Dir: "config", Ref: "main"}) {
		t.Fatalf("followed = %+v", got)
	}
	if r := ok.configRepo(); r == nil || r.kind != "gitlab" || r.Cred != "gl" {
		t.Fatalf("repo = %+v", r)
	}
	both, _ := parseServeConfig([]byte("credentials:\n  c:\nconfig:\n  github: {url: \"https://github.com/a/b\", cred: c}\n  gitlab: {url: \"https://gitlab.com/a/b\", cred: c}\n"))
	if err := both.validateConfigRepo(); err == nil || !strings.Contains(err.Error(), "one of") {
		t.Fatalf("both = %v", err)
	}
	bad, _ := parseServeConfig([]byte("config:\n  gitlab: {url: \"https://gitlab.com/a/b\", cred: nope}\n"))
	if err := bad.validateConfigRepo(); err == nil || !strings.Contains(err.Error(), "config.gitlab.cred") {
		t.Fatalf("bad cred = %v", err)
	}
	// The GitLab credential is sent as oauth2, on any host.
	self, _ := parseServeConfig([]byte("credentials:\n  c:\nconfig:\n  gitlab: {url: \"https://git.example.com/a/b\", cred: c}\n"))
	f, err := resolveKitFetcher(self, jam.NewSecretResolver(runner.OS{}, map[string]secret.Spec{"c": {Name: "c", Value: "tok", Literal: true}}))
	if err != nil {
		t.Fatal(err)
	}
	if cr, ok := f.Creds.For("https://git.example.com/a/b"); !ok || cr.User != "oauth2" {
		t.Fatalf("cred = %v %v", cr, ok)
	}
}

func TestValidateConfigRepoGit(t *testing.T) {
	const ssh = "credentials:\n  k:\n"
	for name, tc := range map[string]struct{ yml, want string }{
		"both":         {"credentials:\n  c:\nconfig:\n  github: {url: \"https://github.com/a/b\", cred: c}\n  git: {url: /srv/x, branch: main}\n", "config: set one of config.github, config.gitlab and config.git"},
		"https":        {"config:\n  git: {url: \"https://github.com/a/b\", branch: main}\n", "config.git.url: want a local path, file://, ssh:// or user@host:path (for https use config.github or config.gitlab)"},
		"relative":     {"config:\n  git: {url: ../x, branch: main}\n", "config.git.url: want a local path"},
		"no branch":    {"config:\n  git: {url: /srv/x}\n", "config.git.branch is required"},
		"ssh no cred":  {"config:\n  git: {url: \"ssh://git@h/x.git\", branch: main, host-keys: \"h ssh-ed25519 AAAA\"}\n", "config.git.cred is required for ssh"},
		"ssh no hosts": {ssh + "config:\n  git: {url: \"git@h:x.git\", branch: main, cred: k}\n", "config.git.host-keys is required for ssh"},
		"local cred":   {ssh + "config:\n  git: {url: /srv/x, branch: main, cred: k}\n", "config.git.cred is only for ssh"},
		"local hosts":  {"config:\n  git: {url: file:///srv/x, branch: main, host-keys: x}\n", "config.git.host-keys is only for ssh"},
		"undemanded":   {"config:\n  git: {url: \"git@h:x.git\", branch: main, cred: k, host-keys: x}\n", "config.git.cred \"k\" is not a demanded credential"},
		"valid local":  {"config:\n  git: {url: /srv/x, branch: main}\n", ""},
		"valid file":   {"config:\n  git: {url: file:///srv/x, branch: live, dir: jam}\n", ""},
		"valid ssh":    {ssh + "config:\n  git: {url: \"ssh://git@h:2222/x.git\", branch: main, cred: k, host-keys: \"h ssh-ed25519 AAAA\"}\n", ""},
		"valid scp":    {ssh + "config:\n  git: {url: \"git@h:x.git\", branch: main, cred: k, host-keys: \"h ssh-ed25519 AAAA\"}\n", ""},
	} {
		c, err := parseServeConfig([]byte(tc.yml))
		if err != nil {
			t.Fatalf("%s: parse: %v", name, err)
		}
		err = c.validateConfigRepo()
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: refused: %v", name, err)
		case tc.want != "" && (err == nil || !strings.HasPrefix(err.Error(), tc.want)):
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
	c, _ := parseServeConfig([]byte("config:\n  git: {url: /srv/x, branch: live, dir: jam}\n"))
	if got := c.followedSource(); got != (gitsource.Source{Repo: "/srv/x", Dir: "jam", Ref: "live"}) {
		t.Fatalf("followed = %+v", got)
	}
	// No gitsource cred for a git config repo.
	f, err := resolveKitFetcher(c, nil)
	if err != nil || len(f.Creds) != 0 {
		t.Fatalf("fetcher = %+v %v", f, err)
	}
}
