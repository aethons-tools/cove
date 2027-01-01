package main

import (
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"sync"

	"github.com/aethons-tools/cove/internal/relay"
)

// fileCursors is a small file-backed relay.Cursors: a JSON
// map["service/<project id>"]→cursor, mutex-guarded, loaded at open, saved on
// every SetIngress. key maps a project reference to the id it is stored
// under (nil: as given).
type fileCursors struct {
	path string
	mu   sync.Mutex
	m    map[string]string
	key  func(string) string
}

// keyedBy sets how projects are keyed, and re-keys entries an older Jam
// stored by project name (once, keeping the old file as <path>.bak).
func (c *fileCursors) keyedBy(key func(string) string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.key = key
	rekeyed := map[string]string{}
	changed := false
	for k, v := range c.m { // keys already by id first: they win over a re-keyed name
		if _, project, ok := strings.Cut(k, "/"); !ok || key(project) == project {
			rekeyed[k] = v
		}
	}
	for k, v := range c.m {
		service, project, ok := strings.Cut(k, "/")
		if !ok || key(project) == project {
			continue
		}
		changed = true
		if nk := cursorKey(service, key(project)); rekeyed[nk] == "" {
			rekeyed[nk] = v
		}
	}
	if !changed {
		return nil
	}
	if _, err := os.Stat(c.path + ".bak"); os.IsNotExist(err) { // keep the first
		if old, err := os.ReadFile(c.path); err == nil {
			if err := writeFileAtomic(c.path+".bak", old); err != nil {
				return err
			}
		}
	}
	c.m = rekeyed
	return c.save()
}

// writeFileAtomic writes data to path by a temp file renamed over it, so a
// crash never leaves a torn file.
func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (c *fileCursors) projectKey(project string) string {
	if c.key == nil {
		return project
	}
	return c.key(project)
}

// save writes the map (atomically). Caller holds mu.
func (c *fileCursors) save() error {
	data, err := json.MarshalIndent(c.m, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(c.path, data)
}

// newFileCursors loads path (tolerating a missing or corrupt/torn file —
// either starts empty rather than failing).
func newFileCursors(path string) (*fileCursors, error) {
	c := &fileCursors{path: path, m: map[string]string{}}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return c, nil
		}
		return nil, err
	}
	if len(data) == 0 {
		return c, nil
	}
	var m map[string]string
	if err := json.Unmarshal(data, &m); err != nil {
		// torn/corrupt file: fall back to the re-key's backup, else start empty.
		if bak, berr := os.ReadFile(path + ".bak"); berr == nil && json.Unmarshal(bak, &m) == nil {
			c.m = m
		}
		return c, nil
	}
	c.m = m
	return c, nil
}

func cursorKey(service, project string) string { return service + "/" + project }

func (c *fileCursors) Ingress(service, project string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.m[cursorKey(service, c.projectKey(project))]
}

func (c *fileCursors) SetIngress(service, project, cursor string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[cursorKey(service, c.projectKey(project))] = cursor
	return c.save()
}

// fileMarkers is a file-backed relay.Markers: a JSON map[service]EgressMark,
// mutex-guarded, loaded at open, saved on every SetEgress. Nested Pending maps
// round-trip through encoding/json.
type fileMarkers struct {
	path string
	mu   sync.Mutex
	m    map[string]relay.EgressMark
}

// newFileMarkers loads path, tolerating a missing or corrupt/torn file (either
// starts empty rather than failing).
func newFileMarkers(path string) (*fileMarkers, error) {
	fm := &fileMarkers{path: path, m: map[string]relay.EgressMark{}}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return fm, nil
		}
		return nil, err
	}
	if len(data) == 0 {
		return fm, nil
	}
	var m map[string]relay.EgressMark
	if err := json.Unmarshal(data, &m); err != nil {
		return fm, nil // torn/corrupt: tolerate, start empty
	}
	fm.m = m
	return fm, nil
}

// copyEgressMark deep-copies an EgressMark's nested Pending maps so a caller can
// mutate the returned mark without touching fileMarkers' stored state, and so a
// stored mark can't be mutated by the caller after SetEgress. This is load-
// bearing for engines sharing one *fileMarkers: one engine's SetEgress
// marshals the whole map while another mutates its own Pending — without
// this copy that's a concurrent map iteration/write (fatal).
func copyEgressMark(mk relay.EgressMark) relay.EgressMark {
	if mk.Pending == nil {
		return mk
	}
	p := make(map[string]map[string]bool, len(mk.Pending))
	for id, targets := range mk.Pending {
		tc := make(map[string]bool, len(targets))
		for k, v := range targets {
			tc[k] = v
		}
		p[id] = tc
	}
	mk.Pending = p
	return mk
}

func (fm *fileMarkers) Egress(service string) relay.EgressMark {
	fm.mu.Lock()
	defer fm.mu.Unlock()
	return copyEgressMark(fm.m[service])
}

func (fm *fileMarkers) SetEgress(service string, mk relay.EgressMark) error {
	fm.mu.Lock()
	defer fm.mu.Unlock()
	fm.m[service] = copyEgressMark(mk)
	data, err := json.MarshalIndent(fm.m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(fm.path, data, 0o600)
}

// has reports whether service has a persisted mark (the one-time seed guard).
func (fm *fileMarkers) has(service string) bool {
	fm.mu.Lock()
	defer fm.mu.Unlock()
	_, ok := fm.m[service]
	return ok
}

// needsSeed reports whether service's egress low-water must be (re-)seeded to
// the current Log tail: either no marker is persisted yet, or one is but its
// LastSeq is zero. The zero case covers the COV-184 upgrade: a pre-COV-184
// marker persisted the low-water as LastMsg (a string id); that field no
// longer exists on EgressMark, so an old marker file unmarshals into a
// present-but-LastSeq==0 entry. Without this check, `has(service)` alone
// would be true and the seed would be skipped, so egress would resume
// ListSince(0) — re-delivering the entire backlog to the Service.
func (fm *fileMarkers) needsSeed(service string) bool {
	return !fm.has(service) || fm.Egress(service).LastSeq == 0
}

// settleCutover moves service's egress mark onto the channel log: legacy
// squawks it had not yet delivered at the cutover (above LastSeq, below
// cutover) are not delivered — the relays render only the channel log — and
// in-flight bookkeeping for legacy ids is dropped. It reports how many legacy
// seqs it skipped (0: the mark was already settled).
func (fm *fileMarkers) settleCutover(service string, cutover int64, seqOf func(id string) (int64, bool)) (int64, error) {
	if !fm.has(service) {
		return 0, nil // unseeded: seeded to the tail elsewhere
	}
	mk := fm.Egress(service)
	var skipped int64
	if mk.LastSeq < cutover-1 {
		skipped, mk.LastSeq = cutover-1-mk.LastSeq, cutover-1
	}
	changed := skipped > 0
	for id := range mk.Pending {
		if seq, ok := seqOf(id); !ok || seq < cutover {
			delete(mk.Pending, id)
			changed = true
		}
	}
	if !changed {
		return 0, nil
	}
	return skipped, fm.SetEgress(service, mk)
}

// dropService removes every cursor of service and reports how many it removed.
func (c *fileCursors) dropService(service string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for k := range c.m {
		if strings.HasPrefix(k, service+"/") {
			delete(c.m, k)
			n++
		}
	}
	if n == 0 {
		return 0, nil
	}
	return n, c.save()
}

// drop removes service's egress mark and reports whether it had one.
func (fm *fileMarkers) drop(service string) (bool, error) {
	fm.mu.Lock()
	defer fm.mu.Unlock()
	if _, ok := fm.m[service]; !ok {
		return false, nil
	}
	delete(fm.m, service)
	data, err := json.MarshalIndent(fm.m, "", "  ")
	if err != nil {
		return false, err
	}
	return true, os.WriteFile(fm.path, data, 0o600)
}

// dropDiscordRelayState drops what an older Jam's Discord relay kept in the
// relay state files under dir — its ingress cursors, its egress mark and the
// receipts file — logging each thing it drops. It runs at every start, push
// or not, and creates no file. Jam has no Discord relay (the architecture
// book's upgrading page, "Upgrading past Discord").
func dropDiscordRelayState(dir string, log *slog.Logger) error {
	const service = "discord"
	cursorsPath, markersPath, receiptsPath := relayStatePaths(dir)
	cursors, err := newFileCursors(cursorsPath)
	if err != nil {
		return err
	}
	n, err := cursors.dropService(service)
	if err != nil {
		return err
	}
	if n > 0 {
		log.Info("relay: dropped the Discord relay's ingress cursors", "count", n)
	}
	markers, err := newFileMarkers(markersPath)
	if err != nil {
		return err
	}
	had, err := markers.drop(service)
	if err != nil {
		return err
	}
	if had {
		log.Info("relay: dropped the Discord relay's egress mark")
	}
	switch err := os.Remove(receiptsPath); {
	case err == nil:
		log.Info("relay: dropped the Discord relay's receipts", "path", receiptsPath)
	case !os.IsNotExist(err):
		return err
	}
	return nil
}
