package tree

import "slices"

// cloneEdit returns a deep copy of e.
func cloneEdit(e Edit) Edit {
	if e.Content != nil {
		e.Content = cloneNode(e.Content)
	}
	e.Was, e.Now = cloneRuns(e.Was), cloneRuns(e.Now)
	if e.Attrs != nil {
		e.Attrs = cloneMap(e.Attrs)
	}
	if e.Value != nil {
		v := *e.Value
		e.Value = &v
	}
	return e
}

// Rebase moves edits, written against the pages oldBase, onto the pages
// newBase (books-edits.md, "Rebasing"). Each of oldBase and newBase is an
// as-is plus a request's after. It returns every edit that still has an
// effect: a clean edit, rewritten against newBase when needed (fresh Base,
// Was and After), and a stale edit unchanged, with one stale Problem per
// stale edit (the caller sets Request). An edit whose effect newBase already
// has is dropped; a delete whose node has moved to another page is stale,
// not dropped. A malformed edit is kept unchanged with its bad-edit problem.
// Rebase never changes its arguments, and the edits it returns share nothing
// with them.
func Rebase(edits []Edit, oldBase, newBase Pages) ([]Edit, []Problem) {
	o, w := newApplier(clonePages(oldBase)), newApplier(clonePages(newBase))
	var out []Edit
	var probs []Problem
	for _, e := range edits {
		kept, drop, pr := rebaseOne(o.ps, w, e)
		switch {
		case pr != nil:
			probs = append(probs, *pr)
			out = append(out, cloneEdit(e))
		case drop:
		default:
			out = append(out, kept) // rebaseOne applied it to w
		}
		o.apply(e) // the old tree keeps following the original edits
	}
	return out, probs
}

// rebaseOne decides one edit against the working trees: the edit to keep
// (rewritten when needed), whether to drop it, or the problem that keeps it
// unchanged. It applies the kept edit to wa; apply leaves wa as it was
// when it refuses an edit, so a refused try needs no copy of it.
func rebaseOne(o Pages, wa *applier, e Edit) (kept Edit, drop bool, pr *Problem) {
	w := wa.ps
	failed := wa.apply(e)
	if failed == nil {
		return cloneEdit(e), false, nil
	}
	tryAgain := func(r Edit) (Edit, bool, *Problem) {
		if pr := wa.apply(r); pr != nil {
			return Edit{}, false, pr
		}
		return r, false, nil
	}
	if failed.Code == "bad-edit" {
		return Edit{}, false, failed
	}
	p := w[e.Page]
	var node *Node
	if p != nil && p.Doc != nil && e.Node != "" {
		node, _, _, _ = locate(p, e.Node)
	}
	switch e.Op {
	case OpInsert, OpMove:
		if p == nil || p.Doc == nil || e.After == "" {
			return Edit{}, false, failed
		}
		parent := p.Doc
		if e.Parent != "" {
			var ok bool
			if parent, _, _, ok = locate(p, e.Parent); !ok {
				return Edit{}, false, failed
			}
		}
		if childIndex(parent, e.After) >= 0 {
			return Edit{}, false, failed
		}
		r := cloneEdit(e)
		after, ok := goneSibling(o, p, parent, e)
		if !ok {
			return Edit{}, false, failed
		}
		r.After = after
		return tryAgain(r)
	case OpText:
		if node == nil || !textblock(node) {
			return Edit{}, false, failed
		}
		cur := normRuns(node.Content)
		if hashRuns(cur) == hashRuns(normRuns(e.Now)) {
			return Edit{}, true, nil
		}
		merged, ok := mergeRuns(e.Was, cur, e.Now)
		if !ok {
			s := stale(e, "its text has changed")
			return Edit{}, false, &s
		}
		r := cloneEdit(e)
		r.Was, r.Now = cloneRuns(cur), cloneRuns(merged) // merged shares marks with e
		r.Base = hashRuns(r.Was)
		return tryAgain(r)
	case OpDelete:
		if node == nil {
			if _, moved := findNode(w, e.Node); moved {
				// It moved to another page: deleting it there is a new decision.
				s := stale(e, "the node has changed")
				return Edit{}, false, &s
			}
			return Edit{}, true, nil
		}
	case OpRemovePage:
		if p == nil {
			return Edit{}, true, nil
		}
	case OpAttrs:
		if node != nil && len(e.Attrs) > 0 {
			keys := make([]string, 0, len(e.Attrs))
			for k := range e.Attrs {
				keys = append(keys, k)
			}
			if hashAttrs(node.Attrs, keys) == hashAttrs(e.Attrs, keys) {
				return Edit{}, true, nil
			}
		}
	case OpFront:
		if p != nil {
			i := slices.IndexFunc(p.Front, func(f Field) bool { return f.Key == e.Field })
			if (e.Value == nil && i < 0) || (e.Value != nil && i >= 0 && p.Front[i].Value == *e.Value) {
				return Edit{}, true, nil
			}
		}
	}
	return Edit{}, false, failed
}

// goneSibling is the sibling an insert or move should now follow, when the
// one it followed is gone: the nearest earlier sibling of e.After in the old
// tree that is still a child of parent, else "" (first).
// ok is false when the old tree doesn't have e.After under e.Parent either.
func goneSibling(o Pages, p *Page, parent *Node, e Edit) (after string, ok bool) {
	op := o[e.Page]
	if op == nil || op.Doc == nil {
		return "", false
	}
	oparent := op.Doc
	if e.Parent != "" {
		if oparent, _, _, ok = locate(op, e.Parent); !ok {
			return "", false
		}
	}
	i := childIndex(oparent, e.After)
	if i < 0 {
		return "", false
	}
	for j := i - 2; j >= 0; j-- { // i-1 is After itself
		if id := oparent.Content[j].ID(); id != "" && childIndex(parent, id) > 0 {
			return id, true
		}
	}
	return "", true
}
