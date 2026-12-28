package books

import (
	"bytes"
	"path"
	"regexp"
	"slices"

	"gopkg.in/yaml.v3"

	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// coverID is an entry of a district's pages: a page's id (p…) or a nav
// entry's (n…).
var coverID = regexp.MustCompile(`^[pn][0-9a-z]+$`)

// IsCoverID reports whether s is a page's or a nav entry's id, as a
// district's pages name them, rather than one of the old page-label globs.
func IsCoverID(s string) bool { return coverID.MatchString(s) }

// Cover gives the district each of pages (page ids) belongs to
// (books-map.md, "What a district covers"), by the books' navs: the
// district that names the entry nearest the page, the page itself (by its
// id or its nav entry's), else the nearest heading or page above it in the
// nav; the first district in the map's order wins a tie. A page no nav
// entry lists belongs to the first district that names it. A page no
// district covers is left out.
func Cover(m status.Map, navs [][]tree.NavEntry, pages []string) map[string]string {
	owner := map[string]int{}
	for i, d := range m.Districts {
		for _, id := range d.Pages {
			if _, ok := owner[id]; !ok {
				owner[id] = i
			}
		}
	}
	// named is the first district naming one of ids, or -1.
	named := func(ids ...string) int {
		first := -1
		for _, id := range ids {
			if i, ok := owner[id]; ok && id != "" && (first < 0 || i < first) {
				first = i
			}
		}
		return first
	}
	exists := make(map[string]bool, len(pages))
	for _, p := range pages {
		exists[p] = true
	}
	out := map[string]string{}
	listed := map[string]bool{}
	var walk func(es []tree.NavEntry, above int)
	walk = func(es []tree.NavEntry, above int) {
		for _, e := range es {
			d := above
			if i := named(e.ID, e.Page); i >= 0 {
				d = i
			}
			if e.Page != "" && exists[e.Page] && !listed[e.Page] {
				listed[e.Page] = true
				if d >= 0 {
					out[e.Page] = m.Districts[d].ID
				}
			}
			walk(e.Children, d)
		}
	}
	for _, nav := range navs {
		walk(nav, -1)
	}
	for _, p := range pages {
		if listed[p] {
			continue
		}
		if i := named(p); i >= 0 {
			out[p] = m.Districts[i].ID
		}
	}
	return out
}

// GlobPage is a page as MapGlobsToIDs matches the old globs against it: its
// id, its label, and its title.
type GlobPage struct{ ID, Label, Title string }

// MapGlobsToIDs rewrites the map yml so that each district's pages name ids
// only (books.md, "Pages without paths"): its globs become the ids of the
// pages whose labels they match (path.Match), in pages' order, each with its
// title as a comment, after the ids it names already, which stay as they
// are, comments and all. pages is in nav order. changed is false, and out
// nil, when no district names a glob.
func MapGlobsToIDs(yml []byte, pages []GlobPage) (out []byte, changed bool, err error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(yml, &doc); err != nil {
		return nil, false, err
	}
	if len(doc.Content) == 0 {
		return nil, false, nil
	}
	for _, d := range seq(deref(get(deref(doc.Content[0]), "districts"))) {
		ps := deref(get(d, "pages"))
		if ps == nil || ps.Kind != yaml.SequenceNode {
			continue
		}
		var kept []*yaml.Node
		var globs []string
		have := map[string]bool{}
		for _, n := range ps.Content {
			s, ok := str(n)
			switch {
			case !ok:
				kept = append(kept, n)
			case IsCoverID(s):
				kept = append(kept, n)
				have[s] = true
			default:
				globs = append(globs, s)
			}
		}
		if len(globs) == 0 {
			continue
		}
		changed = true
		for _, p := range pages {
			if have[p.ID] || !slices.ContainsFunc(globs, func(g string) bool { ok, _ := path.Match(g, p.Label); return ok }) {
				continue
			}
			have[p.ID] = true
			kept = append(kept, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: p.ID, LineComment: p.Title})
		}
		ps.Content = kept
		if len(kept) > 0 {
			// A comment needs block style, and so does the district around it.
			ps.Style &^= yaml.FlowStyle
			d.Style &^= yaml.FlowStyle
		}
	}
	if !changed {
		return nil, false, nil
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, false, err
	}
	if err := enc.Close(); err != nil {
		return nil, false, err
	}
	return b.Bytes(), true, nil
}
