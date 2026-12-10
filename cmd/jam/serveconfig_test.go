package main

import (
	"slices"
	"strings"
	"testing"
)

func TestLoadServeConfigs(t *testing.T) {
	files := map[string]string{
		"jam.yml":       "display-name: A\nruntime:\n  listen: \":7\"\n",
		"jam.local.yml": "listen: \":443\"\nadmin-listen: 127.0.0.1:8081\n",
		"bad.yml":       "dev-identity:\n  user: u\n",
		"cfg.yml":       "config:\n  github:\n    url: https://github.com/a/b\n",
	}
	read := func(p string) ([]byte, error) { return []byte(files[p]), nil }
	merged, portable, hostKeys, err := loadServeConfigs([]string{"jam.yml", "jam.local.yml"}, read)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := parseServeConfig(merged)
	if err != nil || cfg.Listen != ":443" || cfg.DisplayName != "A" || cfg.Runtime.Listen != ":7" {
		t.Fatalf("cfg %+v err %v", cfg, err)
	}
	if _, ok := portable["listen"]; ok || portable["display-name"] != "A" {
		t.Fatalf("portable %v", portable)
	}
	if !slices.Contains(hostKeys, "listen") || slices.Contains(hostKeys, "ui-origins") {
		t.Fatalf("host keys %v", hostKeys)
	}
	for _, f := range []string{"bad.yml", "cfg.yml"} {
		key := map[string]string{"bad.yml": "dev-identity", "cfg.yml": "config"}[f]
		if _, _, _, err := loadServeConfigs([]string{f, "jam.local.yml"}, read); err == nil ||
			err.Error() != f+": "+key+" is a host key that only a later file may set" {
			t.Fatalf("%s in the first file: %v", key, err)
		}
		if m, _, hk, err := loadServeConfigs([]string{f}, read); err != nil || !strings.Contains(string(m), key) || hk != nil {
			t.Fatalf("one --config behaves as today: %v", err)
		}
	}
}

// A host key in the first of several files is a default: a later file
// overrides it, and a host that doesn't uses it.
func TestLoadServeConfigsHostKeyDefaults(t *testing.T) {
	files := map[string]string{
		"jam.yml":       "display-name: A\nlisten: 127.0.0.1:8080\nui-origins: [https://jam.example]\n",
		"override.yml":  "listen: \":443\"\n",
		"as-is.yml":     "admin-listen: 127.0.0.1:8081\n",
		"local-dev.yml": "dev-identity:\n  user: u\n",
	}
	read := func(p string) ([]byte, error) { return []byte(files[p]), nil }
	merged, portable, hostKeys, err := loadServeConfigs([]string{"jam.yml", "override.yml"}, read)
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err := parseServeConfig(merged); err != nil || cfg.Listen != ":443" || !slices.Equal(cfg.UIOrigins, []string{"https://jam.example"}) {
		t.Fatalf("overridden: cfg %+v err %v", cfg, err)
	}
	if _, ok := portable["listen"]; ok || !slices.Contains(hostKeys, "listen") || portable["ui-origins"] == nil {
		t.Fatalf("overridden: portable %v host keys %v", portable, hostKeys)
	}
	merged, portable, hostKeys, err = loadServeConfigs([]string{"jam.yml", "as-is.yml"}, read)
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err := parseServeConfig(merged); err != nil || cfg.Listen != "127.0.0.1:8080" || cfg.AdminListen != "127.0.0.1:8081" {
		t.Fatalf("as is: cfg %+v err %v", cfg, err)
	}
	if portable["listen"] != "127.0.0.1:8080" || slices.Contains(hostKeys, "listen") || !slices.Contains(hostKeys, "admin-listen") {
		t.Fatalf("as is: portable %v host keys %v", portable, hostKeys)
	}
	if _, _, _, err := loadServeConfigs([]string{"jam.yml", "local-dev.yml"}, read); err != nil {
		t.Fatalf("dev-identity in a later file: %v", err)
	}
}

// Serve checks required keys on the merged config: a block may be split
// across files, and a key no file sets names every file read.
func TestLoadServeConfigsMergedCheck(t *testing.T) {
	files := map[string]string{
		"jam.yml": "display-name: A\nstore-postgres:\n  host: db\n  database: jam\n  user: jam\n  sslmode: require\n" +
			"credentials:\n  pg:\n",
		"jam.local.yml":  "store-postgres:\n  password-cred: pg\n",
		"bare.yml":       "display-name: A\n",
		"bare.local.yml": "listen: \":443\"\n",
	}
	read := func(p string) ([]byte, error) { return []byte(files[p]), nil }
	check := func(paths ...string) error {
		t.Helper()
		merged, _, _, err := loadServeConfigs(paths, read)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := parseServeConfig(merged)
		if err != nil {
			t.Fatal(err)
		}
		if err := cfg.validateStorage(); err != nil {
			return requiredIn(err, paths)
		}
		return requiredIn(cfg.validateStorePostgres(), paths)
	}
	if err := check("jam.yml", "jam.local.yml"); err != nil {
		t.Fatalf("split block: %v", err)
	}
	if err := check("jam.yml"); err == nil || err.Error() != "store-postgres.password-cred is required" {
		t.Fatalf("one file alone: %v", err)
	}
	if err := check("bare.yml", "bare.local.yml"); err == nil || err.Error() != "store-postgres is required; none of bare.yml, bare.local.yml sets it" {
		t.Fatalf("missing from every file: %v", err)
	}
	if err := check("bare.yml"); err == nil || !strings.HasPrefix(err.Error(), "store-postgres is required (Jam is Postgres-only") {
		t.Fatalf("one --config behaves as today: %v", err)
	}
}

func TestLoadServeConfigsScalarText(t *testing.T) {
	files := map[string]string{
		"one.yml":   "state-dir: 0777\ndisplay-name: 1.10\n",
		"jam.yml":   "display-name: 1.10\nruntime:\n  listen: \":7\"\n",
		"local.yml": "state-dir: 0777\n",
		"typo.yml":  "display-name: A\nlisten: [1]\n",
	}
	read := func(p string) ([]byte, error) { return []byte(files[p]), nil }
	m, _, _, err := loadServeConfigs([]string{"one.yml"}, read)
	if err != nil || string(m) != files["one.yml"] {
		t.Fatalf("single file must pass through: %q %v", m, err)
	}
	cfg, err := parseServeConfig(m)
	if err != nil || cfg.StateDir != "0777" || cfg.DisplayName != "1.10" {
		t.Fatalf("cfg %+v %v", cfg, err)
	}
	m, _, _, err = loadServeConfigs([]string{"jam.yml", "local.yml"}, read)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = parseServeConfig(m)
	if err != nil || cfg.StateDir != "0777" || cfg.DisplayName != "1.10" || cfg.Runtime.Listen != ":7" {
		t.Fatalf("merged %q cfg %+v %v", m, cfg, err)
	}
	_, want := parseServeConfig([]byte(files["typo.yml"]))
	m, _, _, err = loadServeConfigs([]string{"typo.yml"}, read)
	if err != nil {
		t.Fatal(err)
	}
	if _, got := parseServeConfig(m); want == nil || got == nil || got.Error() != want.Error() {
		t.Fatalf("error differs: %v vs %v", got, want)
	}
}
