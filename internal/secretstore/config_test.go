package secretstore

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfigValidate(t *testing.T) {
	gcp := func(mod func(*Config)) Config {
		c := Config{Name: "managed", Kind: KindGCP, Project: "acme-jam", Prefix: "jam-"}
		mod(&c)
		return c
	}
	tests := []struct {
		name string
		c    Config
		err  string // "" means valid
	}{
		{"file", Config{Name: "local", Kind: KindFile}, ""},
		{"file with path", Config{Name: "local", Kind: KindFile, Path: "/x.yml"}, ""},
		{"gcp", gcp(func(*Config) {}), ""},
		{"gcp full", gcp(func(c *Config) { c.Cred = "gcp-sa"; c.Writable = true; c.Refresh = "10m" }), ""},
		{"gcp refresh 1m", gcp(func(c *Config) { c.Refresh = "1m" }), ""},
		{"gcp refresh 1h", gcp(func(c *Config) { c.Refresh = "1h" }), ""},
		{"gcp prefix 64", gcp(func(c *Config) { c.Prefix = strings.Repeat("a", 64) }), ""},
		{"name 32", Config{Name: strings.Repeat("a", 32), Kind: KindFile}, ""},

		{"no name", Config{Kind: KindFile}, "name is required"},
		{"name too long", Config{Name: strings.Repeat("a", 33), Kind: KindFile}, "name must be"},
		{"name upper", Config{Name: "Local", Kind: KindFile}, "name must be"},
		{"name underscore", Config{Name: "my_store", Kind: KindFile}, "name must be"},
		{"no kind", Config{Name: "x"}, "kind is required"},
		{"unknown kind", Config{Name: "x", Kind: "vault"}, `unknown kind "vault"`},
		{"file project", Config{Name: "x", Kind: KindFile, Project: "p"}, "project applies only to a gcp store"},
		{"file prefix", Config{Name: "x", Kind: KindFile, Prefix: "p"}, "prefix applies only"},
		{"file cred", Config{Name: "x", Kind: KindFile, Cred: "c"}, "cred applies only"},
		{"file writable", Config{Name: "x", Kind: KindFile, Writable: true}, "writable applies only"},
		{"file refresh", Config{Name: "x", Kind: KindFile, Refresh: "5m"}, "refresh applies only"},
		{"gcp path", gcp(func(c *Config) { c.Path = "/x" }), "path applies only to a file store"},
		{"gcp no project", gcp(func(c *Config) { c.Project = "" }), "project is required"},
		{"gcp no prefix", gcp(func(c *Config) { c.Prefix = "" }), "prefix must be"},
		{"gcp prefix 65", gcp(func(c *Config) { c.Prefix = strings.Repeat("a", 65) }), "prefix must be"},
		{"gcp prefix slash", gcp(func(c *Config) { c.Prefix = "jam/" }), "prefix must be"},
		{"gcp refresh bad", gcp(func(c *Config) { c.Refresh = "soon" }), "not a duration"},
		{"gcp refresh short", gcp(func(c *Config) { c.Refresh = "59s" }), "from 1m to 1h"},
		{"gcp refresh long", gcp(func(c *Config) { c.Refresh = "61m" }), "from 1m to 1h"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.c.Validate()
			if tt.err == "" {
				if err != nil {
					t.Fatalf("Validate: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Fatalf("Validate = %v, want containing %q", err, tt.err)
			}
		})
	}
}

func TestConfigRefreshInterval(t *testing.T) {
	for in, want := range map[string]time.Duration{"": DefaultRefresh, "15m": 15 * time.Minute} {
		got, err := Config{Refresh: in}.RefreshInterval()
		if err != nil || got != want {
			t.Fatalf("RefreshInterval(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
}

func TestValidateList(t *testing.T) {
	ok := []Config{
		{Name: "managed", Kind: KindGCP, Project: "p", Prefix: "jam-"},
		{Name: "local", Kind: KindFile},
	}
	if err := ValidateList(ok); err != nil {
		t.Fatalf("ValidateList: %v", err)
	}
	if err := ValidateList(nil); err != nil {
		t.Fatalf("ValidateList(nil): %v", err)
	}
	dup := append(ok, Config{Name: "local", Kind: KindFile, Path: "/other.yml"})
	if err := ValidateList(dup); err == nil || !strings.Contains(err.Error(), "secret-stores[2]") || !strings.Contains(err.Error(), "used twice") {
		t.Fatalf("ValidateList(dup) = %v", err)
	}
	bad := []Config{{Name: "local", Kind: KindFile}, {Name: "x", Kind: "vault"}}
	if err := ValidateList(bad); err == nil || !strings.Contains(err.Error(), "secret-stores[1]") {
		t.Fatalf("ValidateList(bad) = %v", err)
	}
}

func TestNewUnregisteredKind(t *testing.T) {
	registryMu.RLock()
	_, has := registry[KindGCP]
	registryMu.RUnlock()
	if has {
		t.Skip("gcp is registered in this build")
	}
	_, err := New(Config{Name: "managed", Kind: KindGCP, Project: "p", Prefix: "jam-"}, Deps{})
	if err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatalf("New(gcp) = %v, want not available", err)
	}
}

func TestNewInvalidConfig(t *testing.T) {
	if _, err := New(Config{Name: "local"}, Deps{}); err == nil {
		t.Fatal("New with no kind: want an error")
	}
}

func TestRegisterTwicePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("Register(file) again: want a panic")
		}
	}()
	Register(KindFile, newFile)
}

func TestRegisterNilPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("Register(nil): want a panic")
		}
	}()
	Register("nil-test", nil)
}

func TestKindsHasFile(t *testing.T) {
	found := false
	for _, k := range Kinds() {
		found = found || k == KindFile
	}
	if !found {
		t.Fatalf("Kinds = %v, want file", Kinds())
	}
}

func TestOpen(t *testing.T) {
	dir := t.TempDir()
	cs := []Config{
		{Name: "first", Kind: KindFile, Path: filepath.Join(dir, "a.yml")},
		{Name: "second", Kind: KindFile, Path: filepath.Join(dir, "b.yml")},
	}
	c, err := Open(cs, Deps{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(c.Names(), ",") != "first,second" {
		t.Fatalf("Names = %v", c.Names())
	}
	if _, err := Open(append(cs, cs[0]), Deps{}); err == nil {
		t.Fatal("Open with a duplicate name: want an error")
	}
}
