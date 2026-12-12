package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/jam"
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

// The gcp kind isn't in this build yet: serve refuses to start with it.
func TestOpenSecretStoresRefusesAnUnavailableKind(t *testing.T) {
	cfg := serveConfig{SecretStores: []secretstore.Config{{Name: "managed", Kind: "gcp", Project: "p", Prefix: "jam-"}}}
	if _, err := openSecretStores(cfg, &runner.Fake{}, jam.NewStoreHealth(nil)); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatalf("err = %v", err)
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

// A file that doesn't load at startup fails serve.
func TestOpenSecretStoresFailsOnABadFile(t *testing.T) {
	cfg := serveConfig{CredentialsFile: writeCredFile(t, "credentials: [not, a, map]\n")}
	if _, err := openSecretStores(cfg, &runner.Fake{}, jam.NewStoreHealth(nil)); err == nil {
		t.Fatal("want an error")
	}
}
