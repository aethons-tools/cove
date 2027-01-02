package jam

import (
	"reflect"
	"slices"
	"testing"
)

func TestMergeServeConfigs(t *testing.T) {
	repo := map[string]any{"display-name": "A", "ui-origins": []any{"x"}, "pool": map[string]any{"cred-name": "anthropic", "refresh-interval": "5m"}}
	local := map[string]any{"listen": ":443", "ui-origins": []any{"y"}, "pool": map[string]any{"store": "/var/pool.json"}}
	got := MergeServeConfigs(repo, local)
	want := map[string]any{"display-name": "A", "listen": ":443", "ui-origins": []any{"y"},
		"pool": map[string]any{"cred-name": "anthropic", "refresh-interval": "5m", "store": "/var/pool.json"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	repo["pool"].(map[string]any)["cred-name"] = "mutated"
	if got["pool"].(map[string]any)["cred-name"] != "anthropic" {
		t.Fatal("merge aliases its input")
	}
}

func TestHostKeysAndPortable(t *testing.T) {
	doc := map[string]any{"listen": ":1", "display-name": "A", "runtime": map[string]any{"listen": ":2"},
		"pool": map[string]any{"store": "/p", "cred-name": "c"}, "previews": map[string]any{"tls": map[string]any{"cert": "c"}, "domain": "d.example"},
		"config": map[string]any{"github": map[string]any{"url": "https://github.com/a/b"}}}
	doc["dev-identity"] = map[string]any{"user": "u"}
	if r := HostKeyRefusals("jam.yml", doc); !slices.Equal(r, []string{
		"jam.yml: dev-identity is a host key that only a later file may set",
		"jam.yml: config is a host key that only a later file may set"}) {
		t.Fatalf("refusal %v", r)
	}
	delete(doc, "dev-identity")
	p := PortableServeConfig(doc)
	want := map[string]any{"display-name": "A", "runtime": map[string]any{"listen": ":2"}, "pool": map[string]any{"cred-name": "c"},
		"previews": map[string]any{"domain": "d.example"}}
	if !reflect.DeepEqual(p, want) {
		t.Fatalf("portable %v", p)
	}
}

func TestLayeredHostKeys(t *testing.T) {
	repo := map[string]any{"listen": ":1", "ui-origins": []any{"https://jam.example"}, "pool": map[string]any{"cred-name": "c"}}
	local := map[string]any{"listen": ":2", "pool": map[string]any{"store": "/p"}}
	if got := LayeredHostKeys(repo, local); !slices.Equal(got, []string{"listen", "dev-identity", "pool.store", "config"}) {
		t.Fatalf("host keys %v", got)
	}
	if got := ServeConfigWithout(MergeServeConfigs(repo, local), LayeredHostKeys(repo, local)); !reflect.DeepEqual(got,
		map[string]any{"ui-origins": []any{"https://jam.example"}, "pool": map[string]any{"cred-name": "c"}}) {
		t.Fatalf("running %v", got)
	}
}

func TestDiffServeConfig(t *testing.T) {
	a := map[string]any{"display-name": "A", "kits": map[string]any{"git": []any{"x"}}, "pool": map[string]any{"refresh-interval": "5m"}}
	b := map[string]any{"display-name": "A", "kits": map[string]any{"git": []any{"y"}}, "metrics": map[string]any{"token-cred": "m"}}
	if got := DiffServeConfig(a, b); !slices.Equal(got, []string{"kits.git", "metrics.token-cred", "pool.refresh-interval"}) {
		t.Fatalf("diff %v", got)
	}
	if DiffServeConfig(a, a) != nil {
		t.Fatal("same must be nil")
	}
}

// secret-stores is a host key: a host serve file that sets it shows no drift
// against a repo jam.yml that doesn't.
func TestSecretStoresIsAHostKey(t *testing.T) {
	repo := map[string]any{"display-name": "A"}
	local := map[string]any{"secret-stores": []any{map[string]any{"name": "local", "kind": "file", "path": "/etc/jam/creds.yml"}}}
	running := ServeConfigWithout(MergeServeConfigs(repo, local), LayeredHostKeys(repo, local))
	if got := DiffServeConfig(PortableServeConfig(repo), running); got != nil {
		t.Fatalf("diff %v, want none", got)
	}
}

// A later file that sets part of a host key leaves out only the paths it
// sets; one that replaces it (a non-map over a map, or a map over a non-map)
// leaves out the whole key.
func TestLayeredHostKeysSplit(t *testing.T) {
	repo := map[string]any{"store-postgres": map[string]any{"host": "db1", "database": "jam"}, "tls": "/etc/tls",
		"admin-tls": map[string]any{"cert": "c"}}
	local := map[string]any{"store-postgres": map[string]any{"password-cred": "pg"}, "tls": map[string]any{"cert": "c"},
		"admin-tls": "/etc/admin-tls"}
	if got := LayeredHostKeys(repo, local); !slices.Equal(got, []string{"dev-identity", "tls", "admin-tls", "store-postgres.password-cred", "config"}) {
		t.Fatalf("host keys %v", got)
	}
}
