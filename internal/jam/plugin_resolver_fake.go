package jam

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
)

// FakePluginResolver is a PluginResolver for tests: it answers from Commits
// and Errs, set before the code under test runs, and records each call's
// plugins (Calls).
type FakePluginResolver struct {
	// Commits maps a plugin to the commit it resolves to.
	Commits map[string]string
	// Errs maps a plugin to the error resolving it fails with; it wins over
	// Commits.
	Errs map[string]error

	mu    sync.Mutex
	calls [][]string
}

var _ PluginResolver = (*FakePluginResolver)(nil)

// ResolveAll resolves every plugin in Commits or Errs.
func (f *FakePluginResolver) ResolveAll(ctx context.Context) (map[string]string, map[string]error) {
	f.record(nil)
	plugins := slices.Collect(maps.Keys(f.Commits))
	plugins = append(plugins, slices.Collect(maps.Keys(f.Errs))...)
	return f.resolve(plugins)
}

// Resolve resolves plugins; one in neither Commits nor Errs fails as unknown.
func (f *FakePluginResolver) Resolve(ctx context.Context, plugins []string) (map[string]string, map[string]error) {
	f.record(slices.Clone(plugins))
	return f.resolve(plugins)
}

// Calls returns the plugins of each call so far, in order (nil for ResolveAll).
func (f *FakePluginResolver) Calls() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *FakePluginResolver) record(plugins []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, plugins)
}

func (f *FakePluginResolver) resolve(plugins []string) (map[string]string, map[string]error) {
	commits, errs := map[string]string{}, map[string]error{}
	for _, p := range plugins {
		if err, ok := f.Errs[p]; ok {
			errs[p] = err
		} else if c, ok := f.Commits[p]; ok {
			commits[p] = c
		} else {
			errs[p] = fmt.Errorf("fake plugin resolver: unknown plugin %s", p)
		}
	}
	return commits, errs
}
