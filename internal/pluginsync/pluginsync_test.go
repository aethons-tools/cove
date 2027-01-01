package pluginsync

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// writeImage lays out an image seed the way seed-plugins.sh leaves it: the
// plugin cache, marketplace clones and registries (recording runtime paths
// under data) and the seed settings enabling every plugin. plugins maps a
// plugin name to its version; all are in marketplace mkt.
func writeImage(t *testing.T, seed, data string, plugins map[string]string) {
	t.Helper()
	installed := map[string]any{}
	enabled := map[string]any{}
	for name, ver := range plugins {
		id := name + "@mkt"
		rel := filepath.Join("plugins", "cache", "mkt", name, ver)
		mustWrite(t, filepath.Join(seed, rel, ".claude-plugin", "plugin.json"), `{"name":"`+name+`"}`)
		installed[id] = []any{map[string]any{"scope": "user", "installPath": filepath.Join(data, rel), "version": ver}}
		enabled[id] = true
	}
	mustWrite(t, filepath.Join(seed, "plugins", "marketplaces", "mkt", "marketplace.json"), mustJSON(t, plugins))
	mustWrite(t, filepath.Join(seed, "plugins", installedFile), mustJSON(t, map[string]any{"version": 2, "plugins": installed}))
	mustWrite(t, filepath.Join(seed, "plugins", knownFile), mustJSON(t, map[string]any{
		"mkt": map[string]any{"source": map[string]any{"source": "github", "repo": "acme/mkt"}, "installLocation": filepath.Join(data, "plugins", "marketplaces", "mkt")},
	}))
	mustWrite(t, filepath.Join(seed, settingsFile), mustJSON(t, map[string]any{
		"theme":                  "dark",
		"enabledPlugins":         enabled,
		"extraKnownMarketplaces": map[string]any{"mkt": map[string]any{"source": map[string]any{"source": "github", "repo": "acme/mkt"}}},
	}))
}

// firstBoot mimics seed-agent-data.sh's first boot: copy the whole seed.
func firstBoot(t *testing.T, seed, data string) {
	t.Helper()
	if err := copyTree(seed, data); err != nil {
		t.Fatal(err)
	}
}

// The ticket's definition of done: a volume seeded from an image with plugin
// A, booted on an image with A and B, ends with both installed and enabled,
// and its other settings unchanged.
func TestSyncAddsNewImagePluginKeepingSettings(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "agent-data")
	oldSeed := filepath.Join(dir, "old")
	writeImage(t, oldSeed, data, map[string]string{"alpha": "1.0.0"})
	firstBoot(t, oldSeed, data)

	// The runtime's own state since first boot.
	mustWrite(t, filepath.Join(data, settingsFile), mustJSON(t, map[string]any{
		"theme":                  "light",
		"model":                  "opus",
		"enabledPlugins":         map[string]any{"alpha@mkt": true, "mine@other": false},
		"extraKnownMarketplaces": map[string]any{"mkt": map[string]any{"source": map[string]any{"source": "github", "repo": "acme/mkt"}}},
	}))
	mustWrite(t, filepath.Join(data, ".credentials.json"), `{"token":"keep"}`)
	mustWrite(t, filepath.Join(data, "plugins", "data", "alpha", "state"), "runtime")

	newSeed := filepath.Join(dir, "new")
	writeImage(t, newSeed, data, map[string]string{"alpha": "1.0.0", "beta": "2.0.0"})

	changed, err := Sync(newSeed, data)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("Sync reported no change")
	}

	for _, p := range []string{
		"plugins/cache/mkt/alpha/1.0.0/.claude-plugin/plugin.json",
		"plugins/cache/mkt/beta/2.0.0/.claude-plugin/plugin.json",
		"plugins/data/alpha/state",
		".credentials.json",
	} {
		if _, err := os.Stat(filepath.Join(data, p)); err != nil {
			t.Errorf("want %s: %v", p, err)
		}
	}
	if got := read(t, filepath.Join(data, "plugins", "marketplaces", "mkt", "marketplace.json")); got != mustJSON(t, map[string]string{"alpha": "1.0.0", "beta": "2.0.0"}) {
		t.Errorf("marketplace clone not refreshed: %s", got)
	}

	var inst struct {
		Version int `json:"version"`
		Plugins map[string][]struct {
			InstallPath string `json:"installPath"`
		} `json:"plugins"`
	}
	decode(t, filepath.Join(data, "plugins", installedFile), &inst)
	if inst.Version != 2 {
		t.Errorf("installed version = %d", inst.Version)
	}
	for id, path := range map[string]string{
		"alpha@mkt": filepath.Join(data, "plugins/cache/mkt/alpha/1.0.0"),
		"beta@mkt":  filepath.Join(data, "plugins/cache/mkt/beta/2.0.0"),
	} {
		if e := inst.Plugins[id]; len(e) != 1 || e[0].InstallPath != path {
			t.Errorf("installed %s = %+v, want installPath %s", id, e, path)
		}
	}

	var settings map[string]any
	decode(t, filepath.Join(data, settingsFile), &settings)
	want := map[string]any{
		"theme":          "light",
		"model":          "opus",
		"enabledPlugins": map[string]any{"alpha@mkt": true, "beta@mkt": true, "mine@other": false},
		"extraKnownMarketplaces": map[string]any{
			"mkt": map[string]any{"source": map[string]any{"source": "github", "repo": "acme/mkt"}},
		},
	}
	if !reflect.DeepEqual(settings, want) {
		t.Errorf("settings = %v\nwant %v", settings, want)
	}
	if got := read(t, filepath.Join(data, ".credentials.json")); got != `{"token":"keep"}` {
		t.Errorf("credentials changed: %s", got)
	}

	// A second start on the same image is a no-op.
	if changed, err := Sync(newSeed, data); err != nil || changed {
		t.Errorf("second Sync = %v, %v; want no change", changed, err)
	}
}

// A plugin the user disabled stays disabled; a known marketplace or installed
// entry for something the image doesn't ship is kept.
func TestSyncKeepsUserDisableAndForeignEntries(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "agent-data")
	seed := filepath.Join(dir, "seed")
	writeImage(t, seed, data, map[string]string{"alpha": "1.0.0"})
	mustWrite(t, filepath.Join(data, settingsFile), `{"enabledPlugins":{"alpha@mkt":false}}`)
	mustWrite(t, filepath.Join(data, "plugins", installedFile), `{"version":2,"plugins":{"x@other":[{"installPath":"/x"}]}}`)
	mustWrite(t, filepath.Join(data, "plugins", knownFile), `{"other":{"installLocation":"/o"}}`)

	if _, err := Sync(seed, data); err != nil {
		t.Fatal(err)
	}
	var settings struct {
		EnabledPlugins map[string]bool `json:"enabledPlugins"`
	}
	decode(t, filepath.Join(data, settingsFile), &settings)
	if settings.EnabledPlugins["alpha@mkt"] {
		t.Error("a user-disabled plugin was re-enabled")
	}
	var inst struct {
		Plugins map[string]any `json:"plugins"`
	}
	decode(t, filepath.Join(data, "plugins", installedFile), &inst)
	if inst.Plugins["x@other"] == nil || inst.Plugins["alpha@mkt"] == nil {
		t.Errorf("installed plugins = %v; want x@other and alpha@mkt", inst.Plugins)
	}
	var known map[string]any
	decode(t, filepath.Join(data, "plugins", knownFile), &known)
	if known["other"] == nil || known["mkt"] == nil {
		t.Errorf("known marketplaces = %v; want other and mkt", known)
	}
}

// The image's installed_plugins.json "version" wins: its entries are in that
// format (COV-787).
func TestSyncTakesImageInstalledVersion(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "agent-data")
	seed := filepath.Join(dir, "seed")
	writeImage(t, seed, data, map[string]string{"alpha": "1.0.0"})
	mustWrite(t, filepath.Join(data, "plugins", installedFile), `{"version":1,"plugins":{}}`)

	if _, err := Sync(seed, data); err != nil {
		t.Fatal(err)
	}
	var inst struct {
		Version int `json:"version"`
	}
	decode(t, filepath.Join(data, "plugins", installedFile), &inst)
	if inst.Version != 2 {
		t.Errorf("installed version = %d; want the image's 2", inst.Version)
	}
}

// A rewritten settings.json keeps the file's key order and doesn't HTML-escape
// (COV-787): a hand-edited file changes only where the merge changed it.
func TestSyncKeepsSettingsKeyOrderAndText(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "agent-data")
	seed := filepath.Join(dir, "seed")
	writeImage(t, seed, data, map[string]string{"alpha": "1.0.0"})
	mustWrite(t, filepath.Join(data, settingsFile), `{
  "zeta": "a < b && c > d",
  "enabledPlugins": {
    "z@other": true,
    "a@other": false
  },
  "alpha": 1
}
`)

	if _, err := Sync(seed, data); err != nil {
		t.Fatal(err)
	}
	want := `{
  "zeta": "a < b && c > d",
  "enabledPlugins": {
    "z@other": true,
    "a@other": false,
    "alpha@mkt": true
  },
  "alpha": 1,
  "extraKnownMarketplaces": {
    "mkt": {
      "source": {
        "repo": "acme/mkt",
        "source": "github"
      }
    }
  }
}
`
	if got := read(t, filepath.Join(data, settingsFile)); got != want {
		t.Errorf("settings.json =\n%s\nwant\n%s", got, want)
	}
}

// A symlink planted in the volume is replaced, never written through.
func TestSyncNeverWritesThroughSymlinks(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "agent-data")
	seed := filepath.Join(dir, "seed")
	outside := filepath.Join(dir, "outside")
	writeImage(t, seed, data, map[string]string{"alpha": "1.0.0"})
	mustWrite(t, filepath.Join(outside, "settings.json"), `{"x":1}`)
	if err := os.MkdirAll(filepath.Join(outside, "cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(data, "plugins"), 0o755); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{
		filepath.Join(data, settingsFile):       filepath.Join(outside, "settings.json"),
		filepath.Join(data, "plugins", "cache"): filepath.Join(outside, "cache"),
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := Sync(seed, data); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(outside, "settings.json")); got != `{"x":1}` {
		t.Errorf("wrote through the settings symlink: %s", got)
	}
	if entries, _ := os.ReadDir(filepath.Join(outside, "cache")); len(entries) != 0 {
		t.Errorf("wrote through the cache symlink: %v", entries)
	}
	for _, p := range []string{settingsFile, "plugins/cache"} {
		if fi, err := os.Lstat(filepath.Join(data, p)); err != nil || fi.Mode()&os.ModeSymlink != 0 {
			t.Errorf("%s still a symlink (err %v)", p, err)
		}
	}
}

func TestSyncImageWithoutPluginsIsNoop(t *testing.T) {
	dir := t.TempDir()
	seed := filepath.Join(dir, "seed")
	data := filepath.Join(dir, "data")
	mustWrite(t, filepath.Join(seed, settingsFile), `{}`)
	if changed, err := Sync(seed, data); err != nil || changed {
		t.Fatalf("Sync = %v, %v; want no change", changed, err)
	}
	if _, err := os.Stat(data); !os.IsNotExist(err) {
		t.Errorf("data dir touched: %v", err)
	}
}

// An unparseable settings.json fails the sync before anything changes: no
// plugin tree, registry or stamp is written (COV-792).
func TestSyncLeavesUnparseableSettings(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "agent-data")
	seed := filepath.Join(dir, "seed")
	writeImage(t, seed, data, map[string]string{"alpha": "1.0.0"})
	mustWrite(t, filepath.Join(data, settingsFile), `{not json`)
	mustWrite(t, filepath.Join(data, "plugins", installedFile), `{"version":2,"plugins":{}}`)
	before := snapshot(t, data)

	if _, err := Sync(seed, data); err == nil {
		t.Fatal("want an error for unparseable settings")
	}
	if after := snapshot(t, data); !reflect.DeepEqual(after, before) {
		t.Errorf("volume changed:\n%v\nwant\n%v", after, before)
	}
}

// A copy that fails partway leaves the volume's old plugin directory whole,
// writes no stamp, and leaves no temp copy behind; the next start retries
// (COV-792).
func TestSyncFailedCopyKeepsOldDirectory(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "agent-data")
	oldSeed := filepath.Join(dir, "old")
	writeImage(t, oldSeed, data, map[string]string{"alpha": "1.0.0"})
	firstBoot(t, oldSeed, data)

	newSeed := filepath.Join(dir, "new")
	writeImage(t, newSeed, data, map[string]string{"alpha": "1.0.0"})
	mustWrite(t, filepath.Join(newSeed, "plugins", "cache", "mkt", "alpha", "1.0.0", "a.txt"), "new")
	mustWrite(t, filepath.Join(newSeed, "plugins", "cache", "mkt", "alpha", "1.0.0", "z.txt"), "new")
	versionDir := filepath.Join(data, "plugins", "cache", "mkt", "alpha", "1.0.0")
	before := snapshot(t, filepath.Join(data, "plugins"))

	copies := 0
	copyRegular = func(src, dst string, mode fs.FileMode) error {
		if filepath.Base(src) == "z.txt" {
			return errors.New("disk full")
		}
		copies++
		return copyFile(src, dst, mode)
	}
	t.Cleanup(func() { copyRegular = copyFile })

	if _, err := Sync(newSeed, data); err == nil {
		t.Fatal("want the copy's error")
	}
	if copies == 0 {
		t.Fatal("the copy failed before copying anything: not partway")
	}
	if after := snapshot(t, filepath.Join(data, "plugins")); !reflect.DeepEqual(after, before) {
		t.Errorf("plugins changed:\n%v\nwant\n%v", after, before)
	}
	if _, err := os.Stat(filepath.Join(versionDir, ".claude-plugin", "plugin.json")); err != nil {
		t.Errorf("old plugin directory damaged: %v", err)
	}

	copyRegular = copyFile
	if changed, err := Sync(newSeed, data); err != nil || !changed {
		t.Fatalf("retry Sync = %v, %v; want a change", changed, err)
	}
	if got := read(t, filepath.Join(versionDir, "z.txt")); got != "new" {
		t.Errorf("z.txt = %q after retry", got)
	}
}

// A temp dir a crashed sync left beside a plugin directory is removed by the
// next sync, so copies don't pile up in the volume (COV-792).
func TestSyncRemovesStaleTempDirs(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "agent-data")
	seed := filepath.Join(dir, "seed")
	writeImage(t, seed, data, map[string]string{"alpha": "1.0.0"})
	versions := filepath.Join(data, "plugins", "cache", "mkt", "alpha")
	stale := filepath.Join(versions, ".1.0.0.tmp123456")
	mustWrite(t, filepath.Join(stale, "old", "x"), "old")
	mustWrite(t, filepath.Join(stale, "new", "x"), "new")
	other := filepath.Join(versions, ".1.0.0.tmp.keep")
	mustWrite(t, other, "not ours")

	if _, err := Sync(seed, data); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(stale); !os.IsNotExist(err) {
		t.Errorf("stale temp dir kept: %v", err)
	}
	if _, err := os.Lstat(other); err != nil {
		t.Errorf("removed an entry that isn't a temp dir: %v", err)
	}
}

// A temp dir a crashed sync left beside a version or marketplace the image
// no longer ships is removed too (COV-1271).
func TestSyncRemovesStaleTempDirsOfDroppedVersions(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "agent-data")
	seed := filepath.Join(dir, "seed")
	writeImage(t, seed, data, map[string]string{"alpha": "2.0.0"})
	plugins := filepath.Join(data, "plugins")
	stale := []string{
		filepath.Join(plugins, "cache", "mkt", "alpha", ".1.0.0.tmp123456"),
		filepath.Join(plugins, "cache", "mkt", "gone", ".3.0.0.tmp42"),
		filepath.Join(plugins, "marketplaces", ".oldmkt.tmp7"),
	}
	for _, p := range stale {
		mustWrite(t, filepath.Join(p, "new", "x"), "new")
	}
	other := filepath.Join(plugins, "cache", "mkt", "alpha", ".1.0.0.tmp9.note")
	mustWrite(t, other, "a file, not a temp dir")

	if _, err := Sync(seed, data); err != nil {
		t.Fatal(err)
	}
	for _, p := range stale {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("stale temp dir %s kept: %v", p, err)
		}
	}
	if _, err := os.Lstat(other); err != nil {
		t.Errorf("removed an entry that isn't a temp dir: %v", err)
	}
}

// The temp dir sweep never follows a symlink out of the volume: a folder
// matching the temp name beyond a symlinked marketplace or plugin dir stays.
func TestSyncStaleTempSweepSkipsSymlinks(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "agent-data")
	seed := filepath.Join(dir, "seed")
	writeImage(t, seed, data, map[string]string{"alpha": "1.0.0"})
	outside := filepath.Join(dir, "workspace")
	kept := []string{
		filepath.Join(outside, "proj", ".build.tmp1"),
		filepath.Join(outside, ".clone.tmp2"),
	}
	for _, p := range kept {
		mustWrite(t, filepath.Join(p, "x"), "keep")
	}
	cache := filepath.Join(data, "plugins", "cache")
	if err := os.MkdirAll(filepath.Join(cache, "mkt2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(cache, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(cache, "mkt2", "plug")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(data, "plugins", "marketplaces")); err != nil {
		t.Fatal(err)
	}

	if err := removeStaleTemps(filepath.Join(data, "plugins")); err != nil {
		t.Fatal(err)
	}
	if _, err := Sync(seed, data); err != nil {
		t.Fatal(err)
	}
	for _, p := range kept {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("removed %s outside the volume: %v", p, err)
		}
	}
}

// snapshot maps every path under root to its file content, link target or
// "dir", so a test can tell whether anything under root changed.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	m := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			l, err := os.Readlink(p)
			m[rel] = "-> " + l
			return err
		case d.IsDir():
			m[rel] = "dir"
		default:
			m[rel] = read(t, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func mustWrite(t *testing.T, path, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func decode(t *testing.T, path string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(read(t, path)), v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}
