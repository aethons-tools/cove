package jam

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// PluginRev is a plugin's resolution: the commit Jam resolved a model-spec
// plugin id (such as protophor@aethons-tools) to, and when
// (metafore/books/architecture/usage/jam/model-spec-harness.md#plugin-releases).
type PluginRev struct {
	Plugin     string    `json:"plugin"`
	Commit     string    `json:"commit"`
	ResolvedAt time.Time `json:"resolvedAt"`
}

// PluginRevStore is the Store's plugin_revs table: each plugin's latest
// resolution, kept across a restart. Rows are never deleted: a plugin Jam
// can't resolve keeps its last resolution.
type PluginRevStore interface {
	// PluginRev is the commit plugin last resolved to; false when Jam has
	// never resolved it.
	PluginRev(plugin string) (string, bool)
	// PluginRevs lists every stored resolution, sorted by plugin.
	PluginRevs() []PluginRev
	// PutPluginRev records r as r.Plugin's latest resolution, replacing any
	// earlier one. An empty plugin, or a commit that isn't 40 lowercase hex
	// characters, is refused.
	PutPluginRev(r PluginRev) error
}

// errPluginRevEmpty refuses a resolution without a plugin or a commit.
var errPluginRevEmpty = errors.New("plugin resolution: plugin and commit are required")

// pluginCommitRE is the one commit form the harness accepts
// (harnessinstall.Install.Validate): a full, lowercase commit id. A
// resolution in any other form would fail every build that names it.
var pluginCommitRE = regexp.MustCompile(`^[0-9a-f]{40}$`)

func (m *memState) PluginRev(plugin string) (string, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	r, ok := m.pluginRevs[plugin]
	return r.Commit, ok
}

func (m *memState) PluginRevs() []PluginRev {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]PluginRev, 0, len(m.pluginRevs))
	for _, r := range m.pluginRevs {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b PluginRev) int { return strings.Compare(a.Plugin, b.Plugin) })
	return out
}

// checkPluginRev validates r and normalizes its time to UTC, truncated to
// the microsecond Postgres keeps.
func checkPluginRev(r PluginRev) (PluginRev, error) {
	if r.Plugin == "" || r.Commit == "" {
		return PluginRev{}, errPluginRevEmpty
	}
	if !pluginCommitRE.MatchString(r.Commit) {
		return PluginRev{}, fmt.Errorf("plugin resolution: %s: commit %q is not 40 lowercase hex characters", r.Plugin, r.Commit)
	}
	r.ResolvedAt = r.ResolvedAt.UTC().Truncate(time.Microsecond)
	return r, nil
}

func (fs *MemStore) PutPluginRev(r PluginRev) error {
	r, err := checkPluginRev(r)
	if err != nil {
		return err
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.pluginRevs[r.Plugin] = r
	return nil
}

// PluginResolver resolves model-spec plugins to commits
// (model-spec-harness.md#plugin-releases). Each call returns the commit of
// every plugin it resolved and, separately, the error of every plugin it
// couldn't; a plugin is in exactly one of the two.
type PluginResolver interface {
	// ResolveAll resolves every plugin a model-spec names.
	ResolveAll(ctx context.Context) (commits map[string]string, errs map[string]error)
	// Resolve resolves the given plugins.
	Resolve(ctx context.Context, plugins []string) (commits map[string]string, errs map[string]error)
}
