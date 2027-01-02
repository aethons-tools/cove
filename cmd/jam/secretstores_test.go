package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/gitsource"
	"github.com/aethons-tools/cove/internal/runner"
	"github.com/aethons-tools/cove/internal/secretstore"
)

// openAndCheckCredentials builds cfg's stores and runs serve's startup check.
func openAndCheckCredentials(t *testing.T, cfg serveConfig) error {
	t.Helper()
	chain, err := openSecretStores(cfg, &runner.Fake{}, jam.NewStoreHealth(nil))
	if err != nil {
		return err
	}
	return checkDemandedCredentials(cfg, chain)
}

func writeCredFile(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "credentials.yml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestParseSecretStores(t *testing.T) {
	cfg, err := parseServeConfig([]byte(`
secret-stores:
  - name: managed
    kind: gcp
    project: acme-jam
    prefix: jam-
    writable: true
    refresh: 10m
  - name: local
    kind: file
    path: /etc/jam/credentials.yml
`))
	if err != nil {
		t.Fatal(err)
	}
	want := []secretstore.Config{
		{Name: "managed", Kind: "gcp", Project: "acme-jam", Prefix: "jam-", Writable: true, Refresh: "10m"},
		{Name: "local", Kind: "file", Path: "/etc/jam/credentials.yml"},
	}
	if len(cfg.SecretStores) != 2 || cfg.SecretStores[0] != want[0] || cfg.SecretStores[1] != want[1] {
		t.Fatalf("SecretStores = %+v", cfg.SecretStores)
	}
	if err := cfg.validateSecretStores(); err != nil {
		t.Fatal(err)
	}
	if got := cfg.secretStoreNames(); strings.Join(got, ",") != "managed,local" {
		t.Fatalf("names = %v", got)
	}
}

func TestValidateSecretStores(t *testing.T) {
	file := secretstore.Config{Name: "local", Kind: "file", Path: "/x/credentials.yml"}
	for _, tc := range []struct {
		name string
		cfg  serveConfig
		want []string // substrings of the error; none means valid
	}{
		{"unset", serveConfig{CredentialsFile: "/x/c.yml"}, nil},
		{"file store", serveConfig{SecretStores: []secretstore.Config{file}}, nil},
		{"credentials-file refused, pointing at the file store's path",
			serveConfig{CredentialsFile: "/x/c.yml", SecretStores: []secretstore.Config{{Name: "managed", Kind: "gcp", Project: "p", Prefix: "jam-"}, file}},
			[]string{"credentials-file", "secret-stores[1].path", `"local"`}},
		{"credentials-file refused without a file store",
			serveConfig{CredentialsFile: "/x/c.yml", SecretStores: []secretstore.Config{{Name: "managed", Kind: "gcp", Project: "p", Prefix: "jam-"}}},
			[]string{"credentials-file", "kind file", "path"}},
		{"name used twice", serveConfig{SecretStores: []secretstore.Config{file, file}}, []string{"secret-stores[1]", "used twice"}},
		{"unknown kind", serveConfig{SecretStores: []secretstore.Config{{Name: "v", Kind: "vault"}}}, []string{"secret-stores[0]", "unknown kind"}},
		{"gcp needs a project", serveConfig{SecretStores: []secretstore.Config{{Name: "m", Kind: "gcp", Prefix: "jam-"}}}, []string{"project is required"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cfg.validateSecretStores()
			if len(tc.want) == 0 {
				if err != nil {
					t.Fatalf("err = %v, want none", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("err = nil, want %v", tc.want)
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("err = %v, want it to contain %q", err, w)
				}
			}
		})
	}
}

// Without secret-stores, serve has one file store, local, at credentials-file.
func TestDefaultSecretStore(t *testing.T) {
	cfg := serveConfig{CredentialsFile: "/etc/jam/credentials.yml"}
	got := cfg.secretStores()
	if len(got) != 1 || got[0] != (secretstore.Config{Name: "local", Kind: "file", Path: "/etc/jam/credentials.yml"}) {
		t.Fatalf("secretStores() = %+v", got)
	}
	chain, err := openSecretStores(serveConfig{CredentialsFile: writeCredFile(t, "credentials:\n  a: { value: x }\n")}, &runner.Fake{}, jam.NewStoreHealth(nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(chain) != 1 || chain[0].Name() != "local" || chain[0].Kind() != "file" {
		t.Fatalf("chain = %v", chain.Names())
	}
}

// A name listed under credentials: that no store has fails serve, naming the
// credential and the stores asked; a later store supplies a name an earlier
// one lacks. The check runs no command: source.
func TestCheckDemandedCredentialsAcrossStores(t *testing.T) {
	first := writeCredFile(t, "credentials:\n  a: { value: sekret-a }\n")
	second := writeCredFile(t, "credentials:\n  b: { command: [pass, b] }\n")
	cfg := serveConfig{
		SecretStores: []secretstore.Config{{Name: "one", Kind: "file", Path: first}, {Name: "two", Kind: "file", Path: second}},
		Credentials:  map[string]credSpec{"a": {}, "b": {}},
	}
	f := &runner.Fake{}
	chain, err := openSecretStores(cfg, f, jam.NewStoreHealth(nil))
	if err != nil {
		t.Fatal(err)
	}
	if err := checkDemandedCredentials(cfg, chain); err != nil {
		t.Fatalf("a and b are supplied: %v", err)
	}
	if len(f.Calls) != 0 {
		t.Fatalf("the check ran %d commands", len(f.Calls))
	}
	cfg.Credentials["missing"] = credSpec{}
	err = checkDemandedCredentials(cfg, chain)
	if err == nil {
		t.Fatal("want fail-closed on missing")
	}
	for _, w := range []string{"missing", "one (" + first + ")", "two (" + second + ")"} {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("err = %v, want %q", err, w)
		}
	}
	if strings.Contains(err.Error(), "sekret-a") {
		t.Fatalf("err leaks a value: %v", err)
	}
}

// A credentials file that doesn't exist is named as not found when a
// demanded credential is missing, by its absolute path; a file that exists but
// lacks the name keeps the no-store-has-them error; and a missing file with
// nothing demanded still lets serve start.
func TestCheckDemandedCredentialsMissingFile(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	abs := filepath.Join(dir, "absent.yml")
	for _, path := range []string{abs, "absent.yml"} {
		err := openAndCheckCredentials(t, serveConfig{CredentialsFile: path, Credentials: map[string]credSpec{"gh-pat": {}}})
		if err == nil || err.Error() != "credentials file not found: "+abs {
			t.Fatalf("path %q: err = %v, want credentials file not found: %s", path, err, abs)
		}
	}

	present := writeCredFile(t, "credentials:\n  other: { value: sekret }\n")
	err := openAndCheckCredentials(t, serveConfig{CredentialsFile: present, Credentials: map[string]credSpec{"gh-pat": {}}})
	if err == nil || !strings.Contains(err.Error(), "no secret store has them") || !strings.Contains(err.Error(), "gh-pat") ||
		strings.Contains(err.Error(), "not found") || strings.Contains(err.Error(), "sekret") {
		t.Fatalf("err = %v, want the no-store-has-them error", err)
	}

	if err := openAndCheckCredentials(t, serveConfig{CredentialsFile: abs}); err != nil {
		t.Fatalf("nothing demanded: err = %v, want none", err)
	}
}

// A file that doesn't load at startup fails serve. Without secret-stores, the
// error names the credentials file, not the store serve makes of it.
func TestOpenSecretStoresFailsOnABadFile(t *testing.T) {
	cfg := serveConfig{CredentialsFile: writeCredFile(t, "credentials: [not, a, map]\n")}
	_, err := openSecretStores(cfg, &runner.Fake{}, jam.NewStoreHealth(nil))
	if err == nil || !strings.HasPrefix(err.Error(), "credentials file: ") || strings.Contains(err.Error(), "secret store") {
		t.Fatalf("err = %v, want it to name the credentials file", err)
	}
	cfg = serveConfig{SecretStores: []secretstore.Config{{Name: "mine", Kind: secretstore.KindFile, Path: cfg.CredentialsFile}}}
	_, err = openSecretStores(cfg, &runner.Fake{}, jam.NewStoreHealth(nil))
	if err == nil || !strings.HasPrefix(err.Error(), `secret-stores: secret store "mine": `) {
		t.Fatalf("err = %v, want it to name the store", err)
	}
}

// storeChain opens cfg's stores, read through the health tracker as serve
// reads them.
func storeChain(t *testing.T, cfg serveConfig) secretstore.Chain {
	t.Helper()
	health := jam.NewStoreHealth(nil)
	chain, err := openSecretStores(cfg, &runner.Fake{}, health)
	if err != nil {
		t.Fatal(err)
	}
	return jam.WatchStores(chain, health)
}

// The config plan asks the secret stores: an apply naming a credential a
// store has applies though credentials: doesn't list it, and one naming a
// credential no store has is refused, the connection's cred included.
func TestConfigPlanAsksSecretStores(t *testing.T) {
	cfg := serveConfig{CredentialsFile: writeCredFile(t, "credentials:\n  gh-pat: { value: sekret-gh }\n  lin-bot: { command: [pass, lin] }\n")}
	f := &runner.Fake{}
	chain, err := openSecretStores(cfg, f, jam.NewStoreHealth(nil))
	if err != nil {
		t.Fatal(err)
	}
	env := jam.ConfigEnv{CredExists: cfg.credSupplied(storeHas(chain, slog.Default(), false)), CredLookup: cfg.credLookup(storeLookup(chain, slog.Default()))}
	plan := func(files map[string]string) jam.ConfigPlan {
		t.Helper()
		dir := t.TempDir()
		for p, body := range files {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, p), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		tr, err := jam.LoadConfigTree(dir)
		if err != nil {
			t.Fatal(err)
		}
		st := jam.NewMemStore()
		return jam.PlanConfig(jam.ConfigPlanInput{Tree: tr, Snapshot: st.ExportConfig(), Env: env,
			Source: gitsource.Source{Repo: jam.ConfigDirRepo}, Commit: jam.ConfigDirCommit, Now: time.Unix(1, 0)})
	}
	files := map[string]string{
		"connections/lin.yml": "kind: connection\nversion: 1\nservice: linear\ncred: lin-bot\n",
		"destinations/gh.yml": "kind: destination\nversion: 1\nroute: /gh/\nupstream: https://api.github.com\ncred_name: gh-pat\n",
	}
	if p := plan(files); len(p.Refusals) > 0 {
		t.Fatalf("stored credentials refused: %v", p.Refusals)
	}
	if len(f.Calls) != 0 {
		t.Fatalf("the check ran %d commands", len(f.Calls))
	}
	files["connections/lin.yml"] = "kind: connection\nversion: 1\nservice: linear\ncred: lin-gone\n"
	p := plan(files)
	if want := "connections/lin.yml: credential lin-gone: no secret store has it"; !slices.Contains(p.Refusals, want) {
		t.Fatalf("refusals = %v, want %q", p.Refusals, want)
	}
}

// A PR watcher's connection resolves at startup with a credential only a
// store has: the connection names it, so it is demanded without a
// credentials: entry.
func TestConnectionWithStoreOnlyCredential(t *testing.T) {
	cfg := serveConfig{CredentialsFile: writeCredFile(t, "credentials:\n  gh-tok: { value: github-token }\n")}
	st := jam.NewMemStore()
	if _, err := st.CreateConnection(jam.Connection{Kind: "github", Name: "github-main", CredName: "gh-tok"}); err != nil {
		t.Fatal(err)
	}
	conn, cred, err := resolveServeConnection(st, "pull-requests connection github-main", "github", "github-main", cfg.demandSet(st))
	if err != nil || conn.Name != "github-main" || cred != "gh-tok" {
		t.Fatalf("resolve = %+v %q %v", conn, cred, err)
	}
	tok, err := jam.NewStoreResolver(storeChain(t, cfg)).Resolve(cred)
	if err != nil || tok != "github-token" {
		t.Fatalf("token = %q, %v", tok, err)
	}
}

// A gcp store's cred is bound to the file stores at startup: one no file
// store has fails serve.
func TestOpenSecretStoresBindsGCPCred(t *testing.T) {
	cfg := serveConfig{SecretStores: []secretstore.Config{
		{Name: "managed", Kind: secretstore.KindGCP, Project: "acme-jam", Prefix: "jam-", Cred: "gcp-key"},
		{Name: "local", Kind: secretstore.KindFile, Path: writeCredFile(t, "credentials:\n  other: { value: x }\n")},
	}}
	_, err := openSecretStores(cfg, &runner.Fake{}, jam.NewStoreHealth(nil))
	if err == nil || !strings.Contains(err.Error(), "gcp-key") {
		t.Fatalf("err = %v, want the unbound cred named", err)
	}
}

// probeStore is a store that can probe, recording how it was asked.
type probeStore struct {
	has             map[string]bool
	lookups, probes []string
}

func (p *probeStore) Name() string { return "managed" }
func (p *probeStore) Kind() string { return secretstore.KindGCP }
func (p *probeStore) Lookup(_ context.Context, name string) (secretstore.Secret, bool, error) {
	p.lookups = append(p.lookups, name)
	return secretstore.Secret{Value: []byte("v")}, p.has[name], nil
}
func (p *probeStore) Exists(_ context.Context, name string) (bool, error) {
	p.probes = append(p.probes, name)
	if name == "broken" {
		return false, errors.New("503 UNAVAILABLE")
	}
	return p.has[name], nil
}

// The config plan probes a store that can (a gcp store), through the health
// wrapper, so a planned name's value is never read or held; the admin writes'
// check and the startup check still look it up.
func TestConfigPlanProbesGCPStore(t *testing.T) {
	ps := &probeStore{has: map[string]bool{"found": true}}
	chain := jam.WatchStores(secretstore.Chain{ps}, jam.NewStoreHealth(nil))
	var logged bytes.Buffer
	lookup := storeLookup(chain, slog.New(slog.NewTextHandler(&logged, nil)))
	if ok, err := lookup(context.Background(), "found"); err != nil || !ok {
		t.Fatalf("found = %v, %v; want true", ok, err)
	}
	if ok, err := lookup(context.Background(), "gone"); err != nil || ok {
		t.Fatalf("gone = %v, %v; want false", ok, err)
	}
	_, err := lookup(context.Background(), "broken")
	var se *secretstore.StoreError
	if !errors.As(err, &se) || se.Store != ps.Name() || se.Credential != "broken" || !strings.Contains(err.Error(), "UNAVAILABLE") {
		t.Fatalf("broken: err = %#v; want a *secretstore.StoreError with the store's error", err)
	}
	// The plan's refusal names only the store, so the error text is logged.
	if !strings.Contains(logged.String(), "UNAVAILABLE") || !strings.Contains(logged.String(), "credential=broken") {
		t.Fatalf("log = %q; want the failure with its error", logged.String())
	}
	if len(ps.lookups) != 0 || !slices.Equal(ps.probes, []string{"found", "gone", "broken"}) {
		t.Fatalf("lookups %v, probes %v; want only probes", ps.lookups, ps.probes)
	}
	storeHas(chain, slog.Default(), false)("found")
	if !slices.Equal(ps.lookups, []string{"found"}) {
		t.Fatalf("lookups %v; want storeHas to look up", ps.lookups)
	}
}

// A config branch's edits check their credentials with storeHas probing: a
// name only a gcp store has is found by its probe and never looked up, so the
// store holds no value for it; a store that can't probe is still asked.
func TestBranchEditCredCheckProbesGCPStore(t *testing.T) {
	ps := &probeStore{has: map[string]bool{"gcp-only": true}}
	cfg := serveConfig{CredentialsFile: writeCredFile(t, "credentials:\n  gh-pat: { value: sekret-gh }\n")}
	file, err := openSecretStores(cfg, &runner.Fake{}, jam.NewStoreHealth(nil))
	if err != nil {
		t.Fatal(err)
	}
	chain := jam.WatchStores(append(file, ps), jam.NewStoreHealth(nil))
	exists := cfg.credSupplied(storeHas(chain, slog.Default(), true))
	if !exists("gcp-only") || !exists("gh-pat") || exists("gone") || exists("broken") {
		t.Fatal("want gcp-only and gh-pat found, gone and broken not")
	}
	if len(ps.lookups) != 0 || !slices.Equal(ps.probes, []string{"gcp-only", "gone", "broken"}) {
		t.Fatalf("lookups %v, probes %v; want only probes", ps.lookups, ps.probes)
	}
}
