package jam

import (
	"context"
	"errors"
	"slices"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// mapGlobsToIDs turns the page-label globs of project's map into the ids of
// the pages they match, in nav order, each with its title as a comment
// (books.md, "Pages without paths"; books.MapGlobsToIDs), stores the map,
// and runs Check. It runs when Jam starts and when a project switches to
// the block model; a map that names no glob, or a project with no map, is
// left alone. It reports whether it changed the map. The caller holds the
// project's books lock.
func mapGlobsToIDs(ctx context.Context, trees books.TreeStore, marks books.Store, project string) (bool, error) {
	m, err := marks.Map(ctx, project)
	if errors.Is(err, books.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !slices.ContainsFunc(m.Map.Districts, func(d status.District) bool { return len(d.Pages) > 0 }) {
		return false, nil // nothing to turn into ids: skip reading the trees
	}
	var snap TreeSnap
	err = trees.ViewTree(ctx, project, func(r books.TreeReader) error {
		var err error
		snap, err = ReadTree(ctx, r, project)
		return err
	})
	if err != nil {
		return false, err
	}
	known := map[string]bool{}
	for id, pg := range snap.AsIs {
		if pg != nil {
			known[id] = true
		}
	}
	for _, nav := range snap.Navs() {
		tree.AddNavIDs(known, nav)
	}
	aliases, err := trees.PageAliases(ctx, project)
	if err != nil {
		return false, err
	}
	labels := map[string]string{}
	for _, a := range aliases { // a page's first alias, by path, names it
		if _, ok := labels[a.Page]; !ok {
			labels[a.Page] = a.Label
		}
	}
	yml, changed, err := books.MapGlobsToIDs(m.YAML, snap.navOrder(labels), known)
	if err != nil || !changed {
		return false, err
	}
	if _, err := marks.SetMap(ctx, project, yml, m.Version); err != nil {
		return false, err
	}
	return true, checkTreeIn(ctx, trees, marks, project)
}

// navOrder is s's as-is pages in nav order, each book's in the books'
// order, then the pages no nav lists, by id, as books.MapGlobsToIDs takes
// them, each with its old label from labels (by page id; a page with none
// has no label, and no glob matches it).
func (s TreeSnap) navOrder(labels map[string]string) []books.GlobPage {
	var out []books.GlobPage
	seen := map[string]bool{}
	add := func(id string) {
		if pg := s.AsIs[id]; pg != nil && !seen[id] {
			seen[id] = true
			out = append(out, books.GlobPage{ID: id, Label: labels[id], Title: pg.Title})
		}
	}
	var walk func(es []tree.NavEntry)
	walk = func(es []tree.NavEntry) {
		for _, e := range es {
			if e.Page != "" {
				add(e.Page)
			}
			walk(e.Children)
		}
	}
	for _, nav := range s.Navs() {
		walk(nav)
	}
	for _, id := range slices.Sorted(mapKeys(s.AsIs)) {
		add(id)
	}
	return out
}
