// Package pluginsync brings a studio's persisted Claude Code plugin state
// (/agent-data) in line with its image's plugin seed on every start of
// jam-studio-agent (COV-745).
//
// The harness layer's seed-plugins.sh installs the model-spec's plugins into
// the image's first-boot seed (/home/agent/.init-agent-data/plugins) and
// enables them in the seed's settings.json. The sealed seed-agent-data.sh
// copies that seed into /agent-data only on first boot, so a standing session
// upgraded in place would keep its old plugins forever. Sync merges the
// image's plugin set into /agent-data instead:
//
//   - each plugin cache version (plugins/cache/<market>/<plugin>/<version>)
//     and marketplace clone (plugins/marketplaces/<market>) the image ships
//     replaces the volume's copy; other entries in the volume are kept;
//   - installed_plugins.json and known_marketplaces.json take the image's
//     entries (they already record runtime /agent-data paths) and keep the
//     volume's other entries and keys, except that installed_plugins.json
//     takes the image's "version";
//   - settings.json gains each image plugin missing from enabledPlugins (a
//     plugin the user set false stays false) and the image's marketplaces in
//     extraKnownMarketplaces; every other key is kept.
//
// It runs as the agent user after the sealed boot, reads only the image, and
// never touches the network. It parses every JSON file before changing
// anything, so an unparseable one leaves the volume as it was. Every file
// write renames a complete, synced copy over the path; a directory is copied
// beside its place, the old one moved aside and the copy renamed in, so a
// crash between those two renames leaves the directory missing until the next
// start. No write goes through a symlink in the volume. A stamp of the image's
// registries, written last, makes a start on an unchanged image a no-op, and
// its absence after any failure or crash makes the next start sync again.
package pluginsync

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Default paths inside a studio.
const (
	SeedDir = "/home/agent/.init-agent-data" // the image's first-boot seed
	DataDir = "/agent-data"                  // the persisted CLAUDE_CONFIG_DIR
)

// stampFile, under DataDir/plugins, records the image plugin set last synced.
const stampFile = ".jam-image-plugins"

const (
	installedFile = "installed_plugins.json"
	knownFile     = "known_marketplaces.json"
	settingsFile  = "settings.json"
)

// Sync merges seed's plugin set into data (see the package doc). It reports
// whether it changed anything. An image without seeded plugins syncs nothing.
func Sync(seed, data string) (bool, error) {
	seedPlugins := filepath.Join(seed, "plugins")
	installed, err := os.ReadFile(filepath.Join(seedPlugins, installedFile))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	known, err := readOptional(filepath.Join(seedPlugins, knownFile))
	if err != nil {
		return false, err
	}
	seedSettings, err := readOptional(filepath.Join(seed, settingsFile))
	if err != nil {
		return false, err
	}
	stamp := stampOf(installed, known, seedSettings)
	dataPlugins := filepath.Join(data, "plugins")
	if cur, err := os.ReadFile(filepath.Join(dataPlugins, stampFile)); err == nil && string(cur) == stamp {
		return false, nil
	}

	// Merge every registry and settings.json before changing anything, so an
	// unparseable file fails the sync with the volume untouched. A plugins dir
	// that isn't a real directory is replaced below, so its files count as
	// missing.
	fromVolume := isRealDir(dataPlugins)
	writes := []pending{}
	w, err := merged(filepath.Join(dataPlugins, installedFile), fromVolume, installed, mergeInstalled)
	if err != nil {
		return false, err
	}
	writes = append(writes, w)
	if known != nil {
		w, err := merged(filepath.Join(dataPlugins, knownFile), fromVolume, known, mergeKnown)
		if err != nil {
			return false, err
		}
		writes = append(writes, w)
	}
	if seedSettings != nil {
		w, err := merged(filepath.Join(data, settingsFile), true, seedSettings, mergeSettings)
		if err != nil {
			return false, err
		}
		writes = append(writes, w)
	}

	if err := ensureDir(data, dataPlugins); err != nil {
		return false, err
	}
	if err := syncTrees(seedPlugins, dataPlugins); err != nil {
		return false, err
	}
	for _, w := range writes {
		if err := writeReplace(w.path, w.data, w.mode); err != nil {
			return false, err
		}
	}
	// The stamp goes last: a sync that failed anywhere runs again next start.
	return true, writeReplace(filepath.Join(dataPlugins, stampFile), []byte(stamp), 0o644)
}

// isRealDir reports whether dir is a directory and not a symlink to one.
func isRealDir(dir string) bool {
	fi, err := os.Lstat(dir)
	return err == nil && fi.IsDir()
}

func readOptional(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

func stampOf(parts ...[]byte) string {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d\n", len(p))
		h.Write(p)
	}
	return hex.EncodeToString(h.Sum(nil)) + "\n"
}

// syncTrees replaces, in dataPlugins, each cache version and marketplace clone
// the seed ships, and copies any other top-level seed entry the volume lacks.
func syncTrees(seedPlugins, dataPlugins string) error {
	var units []string // paths relative to the plugins dir
	cacheVersions, err := filepath.Glob(filepath.Join(seedPlugins, "cache", "*", "*", "*"))
	if err != nil {
		return err
	}
	markets, err := filepath.Glob(filepath.Join(seedPlugins, "marketplaces", "*"))
	if err != nil {
		return err
	}
	for _, p := range append(cacheVersions, markets...) {
		rel, _ := filepath.Rel(seedPlugins, p)
		units = append(units, rel)
	}
	if err := removeStaleTemps(dataPlugins); err != nil {
		return err
	}
	for _, rel := range units {
		dst := filepath.Join(dataPlugins, rel)
		if err := ensureDir(dataPlugins, filepath.Dir(dst)); err != nil {
			return err
		}
		if err := replaceTree(filepath.Join(seedPlugins, rel), dst); err != nil {
			return err
		}
	}

	entries, err := os.ReadDir(seedPlugins)
	if err != nil {
		return err
	}
	for _, e := range entries {
		switch e.Name() {
		case "cache", "marketplaces", installedFile, knownFile:
			continue
		}
		dst := filepath.Join(dataPlugins, e.Name())
		if _, err := os.Lstat(dst); err == nil {
			continue
		}
		if err := replaceTree(filepath.Join(seedPlugins, e.Name()), dst); err != nil {
			return err
		}
	}
	return nil
}

// removeStaleTemps removes the temp dirs a crashed replaceTree left beside
// any cache version or marketplace clone in dataPlugins, also beside those
// the image no longer ships, which replaceTree never visits. It descends
// only through real directories, never a symlink, so it removes nothing
// outside the volume.
func removeStaleTemps(dataPlugins string) error {
	if !isRealDir(dataPlugins) {
		return nil
	}
	var parents []string // the dirs holding versions and clones
	markets, err := realSubdirs(filepath.Join(dataPlugins, "cache"))
	if err != nil {
		return err
	}
	for _, m := range markets {
		plugins, err := realSubdirs(m)
		if err != nil {
			return err
		}
		parents = append(parents, plugins...)
	}
	if isRealDir(filepath.Join(dataPlugins, "marketplaces")) {
		parents = append(parents, filepath.Join(dataPlugins, "marketplaces"))
	}
	for _, dir := range parents {
		entries, err := realSubdirs(dir)
		if err != nil {
			return err
		}
		for _, p := range entries {
			if ok, _ := filepath.Match(".*.tmp[0-9]*", filepath.Base(p)); !ok {
				continue
			}
			if err := os.RemoveAll(p); err != nil {
				return err
			}
		}
	}
	return nil
}

// realSubdirs is the paths of dir's entries that are real directories, not
// symlinks; none when dir isn't a real directory.
func realSubdirs(dir string) ([]string, error) {
	if !isRealDir(dir) {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() { // DirEntry doesn't follow symlinks
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out, nil
}

// replaceTree puts a copy of src at dst, replacing whatever dst holds, all or
// nothing: it copies src to a temp sibling of dst, moves any old dst aside,
// renames the copy into place and only then removes the old one. A copy that
// fails leaves dst as it was.
func replaceTree(src, dst string) error {
	// A crash leaves its temp dir behind; drop those first so copies don't pile
	// up in the volume. MkdirTemp's suffix is digits, so the glob matches only
	// this dst's temp dirs.
	prefix := filepath.Join(filepath.Dir(dst), "."+filepath.Base(dst)+".tmp")
	stale, err := filepath.Glob(globEscape(prefix) + "[0-9]*")
	if err != nil {
		return err
	}
	for _, p := range stale {
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	stage, err := os.MkdirTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".tmp*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	staged := filepath.Join(stage, "new")
	if err := copyTree(src, staged); err != nil {
		return err
	}
	old := filepath.Join(stage, "old")
	hadOld := true
	if err := os.Rename(dst, old); errors.Is(err, fs.ErrNotExist) {
		hadOld = false
	} else if err != nil {
		return err
	}
	if err := os.Rename(staged, dst); err != nil {
		if hadOld {
			if rerr := os.Rename(old, dst); rerr != nil {
				return errors.Join(err, rerr)
			}
		}
		return err
	}
	return nil // the deferred RemoveAll drops the old tree
}

// globEscape escapes filepath.Glob's metacharacters in s.
func globEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(`*?[\\`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// ensureDir makes dir (under root, which must exist or be creatable) a real
// directory, replacing any symlink or non-directory on the way, so later writes
// beneath it never leave the volume.
func ensureDir(root, dir string) error {
	rel, err := filepath.Rel(root, dir)
	if err != nil || strings.HasPrefix(rel, "..") {
		return fmt.Errorf("pluginsync: %s is outside %s", dir, root)
	}
	p := root
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	if rel == "." {
		return nil
	}
	for _, seg := range strings.Split(rel, string(filepath.Separator)) {
		p = filepath.Join(p, seg)
		fi, err := os.Lstat(p)
		if err == nil && fi.IsDir() {
			continue
		}
		if err == nil {
			if err := os.RemoveAll(p); err != nil {
				return err
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := os.Mkdir(p, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// copyTree copies src to dst (which must not exist), keeping modes and
// symlinks as symlinks.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		case d.IsDir():
			return os.Mkdir(target, info.Mode().Perm()|0o700)
		case d.Type().IsRegular():
			return copyRegular(p, target, info.Mode().Perm())
		default:
			return nil // sockets, devices: not plugin content
		}
	})
}

// copyRegular copies one regular file; tests swap it to fail a copy partway.
var copyRegular = copyFile

func copyFile(src, dst string, mode fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// pending is a file write that merged worked out.
type pending struct {
	path string
	data []byte
	mode fs.FileMode
}

// merged merges the image's JSON object img into the volume's file at path
// with merge, and returns the write that replaces the file. A missing or empty
// file, or any file when fromVolume is false, merges into {}; an unparseable
// one is an error. The result keeps the file's key order and doesn't
// HTML-escape, so a hand-edited file changes only where the merge changed it.
func merged(path string, fromVolume bool, img []byte, merge func(cur, img *object) error) (pending, error) {
	imgObj := &object{}
	if err := json.Unmarshal(img, imgObj); err != nil {
		return pending{}, fmt.Errorf("pluginsync: image %s: %w", filepath.Base(path), err)
	}
	cur := &object{}
	mode := fs.FileMode(0o644)
	if fi, err := os.Lstat(path); fromVolume && err == nil && fi.Mode().IsRegular() {
		mode = fi.Mode().Perm()
		b, err := os.ReadFile(path)
		if err != nil {
			return pending{}, err
		}
		if len(bytes.TrimSpace(b)) > 0 {
			if err := json.Unmarshal(b, cur); err != nil { // null is {}
				return pending{}, fmt.Errorf("pluginsync: %s: %w", path, err)
			}
		}
	}
	if err := merge(cur, imgObj); err != nil {
		return pending{}, fmt.Errorf("pluginsync: %s: %w", path, err)
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(cur); err != nil {
		return pending{}, err
	}
	return pending{path, out.Bytes(), mode}, nil
}

// mergeInstalled takes the image's plugins entries over the volume's, and the
// image's "version" (the registry's format, which its entries are in).
func mergeInstalled(cur, img *object) error {
	for _, k := range img.keys {
		if _, ok := cur.vals[k]; !ok || k == "version" {
			cur.set(k, img.vals[k])
		}
	}
	return mergeKey(cur, img, "plugins", true)
}

// mergeKnown takes the image's marketplaces over the volume's.
func mergeKnown(cur, img *object) error {
	for _, k := range img.keys {
		cur.set(k, img.vals[k])
	}
	return nil
}

// mergeSettings adds the image's plugins the volume doesn't mention to
// enabledPlugins and takes the image's extraKnownMarketplaces entries.
func mergeSettings(cur, img *object) error {
	if err := mergeKey(cur, img, "enabledPlugins", false); err != nil {
		return err
	}
	return mergeKey(cur, img, "extraKnownMarketplaces", true)
}

// mergeKey merges the object img[key] into the object cur[key]: an image entry
// replaces the volume's when override is set, else only fills a missing one.
func mergeKey(cur, img *object, key string, override bool) error {
	raw, ok := img.vals[key]
	if !ok {
		return nil
	}
	from := &object{}
	if err := json.Unmarshal(raw, from); err != nil {
		return fmt.Errorf("image %s: %w", key, err)
	}
	into := &object{}
	if b, ok := cur.vals[key]; ok {
		if err := json.Unmarshal(b, into); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
	}
	for _, k := range from.keys {
		if _, ok := into.vals[k]; ok && !override {
			continue
		}
		into.set(k, from.vals[k])
	}
	b, err := into.MarshalJSON() // not json.Marshal, which would HTML-escape it
	if err != nil {
		return err
	}
	cur.set(key, b)
	return nil
}

// object is a JSON object that keeps its keys in order; null decodes as {}.
type object struct {
	keys []string
	vals map[string]json.RawMessage
}

// set sets k to v, adding a new key at the end.
func (o *object) set(k string, v json.RawMessage) {
	if o.vals == nil {
		o.vals = map[string]json.RawMessage{}
	}
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
}

// UnmarshalJSON implements json.Unmarshaler. A repeated key keeps its first
// place and its last value, as encoding/json would.
func (o *object) UnmarshalJSON(b []byte) error {
	*o = object{}
	dec := json.NewDecoder(bytes.NewReader(b))
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if tok == nil {
		return nil
	}
	if tok != json.Delim('{') {
		return fmt.Errorf("not an object: %s", bytes.TrimSpace(b))
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return err
		}
		o.set(tok.(string), v)
	}
	_, err = dec.Token() // the closing }
	return err
}

// MarshalJSON implements json.Marshaler, in key order and without HTML
// escaping.
func (o object) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	out := []byte{'{'}
	for i, k := range o.keys {
		if i > 0 {
			out = append(out, ',')
		}
		buf.Reset()
		if err := enc.Encode(k); err != nil {
			return nil, err
		}
		out = append(out, bytes.TrimSuffix(buf.Bytes(), []byte{'\n'})...)
		out = append(out, ':')
		out = append(out, o.vals[k]...)
	}
	return append(out, '}'), nil
}

// writeReplace writes b to a temp file beside path and renames it over path,
// so a symlink at path is replaced, never written through.
func writeReplace(path string, b []byte, mode fs.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}
