package tree

import (
	"slices"
	"sort"
)

// FillBase is e with an empty Base set as Apply expects it against pages
// (books-edits.md, "Base hashes"): hashRuns(Was) for text, with Was, when
// empty, first set to the node's current runs; hashAttrs of the keys it sets
// for attrs; Hash(node) for delete; hashText(old value) for front; PageHash for
// remove-page. insert, move, add-page, move-page, add-file and nav keep "". An
// edit whose Base is already set is returned as it is, and so is one whose
// target isn't in pages (Apply reports that). FillBase changes neither pages
// nor e's slices.
func FillBase(pages Pages, e Edit) Edit {
	if e.Base != "" {
		return e
	}
	p := pages[e.Page]
	if p == nil {
		return e
	}
	switch e.Op {
	case OpText:
		node, _, _, ok := locate(p, e.Node)
		if !ok {
			return e
		}
		if len(e.Was) == 0 {
			e.Was = cloneRuns(node.Content)
		}
		e.Base = hashRuns(e.Was)
	case OpAttrs:
		node, _, _, ok := locate(p, e.Node)
		if !ok {
			return e
		}
		keys := make([]string, 0, len(e.Attrs))
		for k := range e.Attrs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		e.Base = hashAttrs(node.Attrs, keys)
	case OpDelete:
		node, _, _, ok := locate(p, e.Node)
		if !ok {
			return e
		}
		e.Base = Hash(node)
	case OpFront:
		if i := slices.IndexFunc(p.Front, func(f Field) bool { return f.Key == e.Field }); i >= 0 {
			e.Base = hashText(p.Front[i].Value)
		}
	case OpRemovePage:
		e.Base = PageHash(p)
	}
	return e
}
