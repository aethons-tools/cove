package tree

import (
	"slices"
	"sort"
)

// The overlay's attributes and marks (books-edits.md, "Marking a goal tree").
const (
	AttrChange    = "change"
	AttrReq       = "req"
	ChangeNew     = "new"
	ChangeOld     = "old"
	ChangeChanged = "changed"
	ChangeMoved   = "moved"
	MarkIns       = "ins" // an inline mark, with attrs.req
	MarkDel       = "del" // an inline mark, with attrs.req
	// AttrWas holds a raw block's attrs before its first change, so the
	// marked Markdown can show the old block whole.
	AttrWas = "was"
	// AttrSteps holds a raw block's states, one for each request that
	// changed or added it, in order: {req, attrs}, its attrs after that
	// request (its text then is in its ins and del runs), so the marked
	// Markdown can show each request's change under its own id.
	AttrSteps = "steps"
)

// rawBlock reports whether n's text is written raw (a fence or HTML), so ins
// and del marks can't show inside it: the marked Markdown shows the old
// block whole, then the new.
func rawBlock(n *Node) bool {
	switch n.Type {
	case TypeCodeBlock, TypeDiagram, TypeHTMLBlock:
		return true
	}
	return false
}

// keepWas records a raw block's attrs in AttrWas before its first change.
func keepWas(n *Node) {
	if !rawBlock(n) || n.Attr(AttrWas) != nil || n.Attr(AttrChange) != nil {
		return
	}
	was := map[string]any{}
	for k, v := range cloneMap(n.Attrs) {
		if k != "id" {
			was[k] = v
		}
	}
	if n.Attrs == nil {
		n.Attrs = map[string]any{}
	}
	n.Attrs[AttrWas] = was
}

// overlayAttr reports whether k is an attr the overlay adds.
func overlayAttr(k string) bool {
	switch k {
	case AttrChange, AttrReq, AttrWas, AttrSteps:
		return true
	}
	return false
}

// keepStep records, after req changed or added raw block n, n's attrs as
// req's step in AttrSteps; a request's later change to n updates its step.
func keepStep(n *Node, req string) {
	if !rawBlock(n) {
		return
	}
	attrs := map[string]any{}
	for k, v := range n.Attrs {
		if k != "id" && !overlayAttr(k) {
			attrs[k] = cloneValue(v)
		}
	}
	step := map[string]any{AttrReq: req, "attrs": attrs}
	steps, _ := n.Attrs[AttrSteps].([]any)
	if last := len(steps) - 1; last >= 0 {
		if s, _ := steps[last].(map[string]any); s[AttrReq] == req {
			steps[last] = step
			return
		}
	}
	n.Attrs[AttrSteps] = append(steps, step)
}

// rawStep is one of a raw block's AttrSteps.
type rawStep struct {
	req   string
	attrs map[string]any
}

// rawSteps is n's AttrSteps.
func rawSteps(n *Node) []rawStep {
	steps, _ := n.Attr(AttrSteps).([]any)
	var out []rawStep
	for _, x := range steps {
		s, _ := x.(map[string]any)
		req, _ := s[AttrReq].(string)
		attrs, _ := s["attrs"].(map[string]any)
		out = append(out, rawStep{req, attrs})
	}
	return out
}

// Overlay is a goal tree with its changes marked (books-edits.md, "Marking a
// goal tree"): a changed node carries attrs.change and attrs.req, changed
// text carries ins and del marks, each with attrs.req.
type Overlay struct {
	Pages    Pages
	Problems []Problem // the stale edits MarkPages skipped, each with its Request
}

// afterOrder returns ids in an order where each comes after the ones
// before(id) names among them, else by id; those it can't order, as their
// befores go round, are its cycle.
func afterOrder(ids []string, before func(string) []string) (sorted, cycle []string) {
	todo := append([]string(nil), ids...)
	sort.Strings(todo)
	sorted = []string{}
	for more := true; more; {
		more = false
		for i, id := range todo {
			waits := false
			for _, b := range before(id) {
				waits = waits || slices.Contains(todo, b)
			}
			if waits {
				continue
			}
			sorted = append(sorted, id)
			todo = slices.Delete(todo, i, i+1)
			more = true
			break
		}
	}
	return sorted, todo
}

// afterGoal returns base with the requests in id's after closure applied in
// after order, without id's own edits, and the request id (nil when no
// request has that id). Requests in an after cycle, and those waiting on
// one, are left out (books-edits.md, "Requests as edit lists").
func afterGoal(base Pages, requests []RequestEdits, id string) (Pages, *RequestEdits) {
	byID := map[string]*RequestEdits{}
	for i := range requests {
		byID[requests[i].ID] = &requests[i]
	}
	own := byID[id]
	goal := clonePages(base)
	if own == nil {
		return goal, nil
	}
	var closure []string
	for todo := []string{id}; len(todo) > 0; {
		cur := todo[0]
		todo = todo[1:]
		if slices.Contains(closure, cur) {
			continue
		}
		closure = append(closure, cur)
		if r := byID[cur]; r != nil {
			todo = append(todo, r.After...)
		}
	}
	sorted, _ := afterOrder(closure, func(x string) []string {
		if r := byID[x]; r != nil {
			return r.After
		}
		return nil
	})
	a := newApplier(goal)
	for _, x := range sorted {
		if x == id || byID[x] == nil {
			continue
		}
		for _, e := range byID[x].Edits {
			a.apply(e)
		}
	}
	return goal, own
}

// Goal returns base with the requests in id's after closure applied in after
// order, then id's own edits, and id's own stale and malformed edits as
// problems, each with Request set (books-edits.md, "Requests as edit lists").
func Goal(base Pages, requests []RequestEdits, id string) (Pages, []Problem) {
	goal, own := afterGoal(base, requests, id)
	if own == nil {
		return goal, nil
	}
	var probs []Problem
	a := newApplier(goal)
	for _, e := range own.Edits {
		if p := a.apply(e); p != nil {
			p.Request = id
			probs = append(probs, *p)
		}
	}
	return goal, probs
}

// setChange marks n as changed by req: the first request to mark a node
// decides, except that old replaces any earlier value.
func setChange(n *Node, change, req string) {
	if n == nil {
		return
	}
	if cur, _ := n.Attrs[AttrChange].(string); cur != "" && change != ChangeOld {
		return
	}
	if n.Attrs == nil {
		n.Attrs = map[string]any{}
	}
	n.Attrs[AttrChange] = change
	n.Attrs[AttrReq] = req
}

// MarkPages returns base with the requests applied, in the order given (the
// caller's after order), and their changes marked: an inserted node is new,
// a deleted one stays in place as old, a moved one is at its new place as
// moved, edited text carries ins and del marks, other edits make a node
// changed. Edits that don't apply are skipped and returned as problems
// (books-edits.md, "Marking a goal tree"). It doesn't change base.
func MarkPages(base Pages, requests []RequestEdits) *Overlay {
	g, m := newApplier(clonePages(base)), newApplier(clonePages(base))
	ov := &Overlay{}
	for _, r := range requests {
		for _, e := range r.Edits {
			if e.Op == OpInsert && e.Content != nil && heldByRemoved(m, g, e.Content) {
				s := stale(e, "its id is held by a removed block")
				s.Request = r.ID
				ov.Problems = append(ov.Problems, s)
				continue
			}
			if p := g.apply(e); p != nil {
				p.Request = r.ID
				ov.Problems = append(ov.Problems, *p)
				continue
			}
			mirror(m, g.ps, e, r.ID)
		}
	}
	ov.Pages = m.ps
	return ov
}

// heldByRemoved reports whether content has a block id that only a removed
// block, still in the marked copy m, holds: the plain goal g has let it go.
func heldByRemoved(m, g *applier, content *Node) bool {
	return slices.ContainsFunc(blockIDs(content), func(id string) bool { return m.used(id) && !g.used(id) })
}

// mirror makes on the marked copy ma the change that e (already applied to
// the plain goal g) made.
func mirror(ma *applier, g Pages, e Edit, req string) {
	m := ma.ps
	switch e.Op {
	case OpAddPage:
		if p := g[e.Page]; p != nil {
			ma.setPage(e.Page, clonePages(Pages{e.Page: p})[e.Page])
			setChange(m[e.Page].Doc, ChangeNew, req)
		}
		return
	case OpRemovePage:
		if p := m[e.Page]; p != nil {
			setChange(p.Doc, ChangeOld, req)
		}
		return
	case OpMovePage:
		if mp, gp := m[e.Page], g[e.Page]; mp != nil && gp != nil {
			mp.Book, mp.Path = gp.Book, gp.Path
		}
		return
	case OpFront:
		if mp, gp := m[e.Page], g[e.Page]; mp != nil && gp != nil {
			mp.Front = slices.Clone(gp.Front)
		}
		return
	case OpAddFile:
		return
	case OpMove:
		if ma.apply(e) == nil {
			if w, ok := ma.at[e.Node]; ok {
				setChange(w.node, ChangeMoved, req)
			}
		}
		return
	}
	p := m[e.Page]
	if p == nil {
		return
	}
	switch e.Op {
	case OpInsert:
		parent := p.Doc
		if e.Parent != "" {
			var ok bool
			if parent, _, _, ok = ma.locate(e.Page, e.Parent); !ok {
				return
			}
		}
		at := ma.childIndex(parent, e.After)
		if at < 0 {
			return
		}
		c := cloneNode(e.Content)
		setChange(c, ChangeNew, req)
		keepStep(c, req)
		parent.Content = slices.Insert(parent.Content, at, c)
		ma.indexNode(e.Page, parent, c)
	case OpDelete:
		n, _, _, _ := ma.locate(e.Page, e.Node)
		setChange(n, ChangeOld, req)
	case OpText:
		if n, _, _, ok := ma.locate(e.Page, e.Node); ok {
			keepWas(n)
			n.Content = markRuns(n.Content, e.Was, e.Now, req)
			setChange(n, ChangeChanged, req)
			keepStep(n, req)
		}
	case OpAttrs:
		if n, _, _, ok := ma.locate(e.Page, e.Node); ok {
			keepWas(n)
			if n.Attrs == nil {
				n.Attrs = map[string]any{}
			}
			setAttrs(n, e.Attrs)
			setChange(n, ChangeChanged, req)
			keepStep(n, req)
		}
	}
}

// unit is one rune of text, or one non-text inline node, with its marks.
type unit struct {
	node  *Node // the non-text node; nil for a rune
	r     rune
	marks []Mark
}

func (u unit) deleted() bool {
	return slices.ContainsFunc(u.marks, func(m Mark) bool { return m.Type == MarkDel })
}

func unitsOf(runs []*Node) []unit {
	var out []unit
	for _, n := range runs {
		if n.Type != TypeText {
			out = append(out, unit{node: n, marks: n.Marks})
			continue
		}
		for _, r := range n.Text {
			out = append(out, unit{r: r, marks: n.Marks})
		}
	}
	return out
}

// withMark returns marks with m added, in nesting order (ins and del last).
func withMark(marks []Mark, typ, req string) []Mark {
	out := append(slices.Clone(marks), Mark{Type: typ, Attrs: map[string]any{AttrReq: req}})
	SortMarks(out)
	return out
}

// markRuns returns the inline content marked has with the change from was to
// now marked by req (books-edits.md, "Marking a goal tree"): the units of
// marked that are not deleted spell was; those the word diff removes get a
// del mark, the text it adds is inserted with an ins mark, and units an
// earlier request deleted stay where they are.
func markRuns(marked []*Node, was, now []*Node, req string) []*Node {
	src := unitsOf(marked)
	var out []unit
	// take moves n plain units (and any deleted ones before them) from src
	// to out, marking the plain ones del when del is set.
	take := func(n int, del bool) {
		for n > 0 && len(src) > 0 {
			u := src[0]
			src = src[1:]
			if u.deleted() {
				out = append(out, u)
				continue
			}
			if del {
				u.marks = withMark(u.marks, MarkDel, req)
			}
			out = append(out, u)
			n--
		}
	}
	for _, seg := range WordDiff(was, now) {
		us := unitsOf(seg.Runs)
		switch seg.Op {
		case "=":
			take(len(us), false)
		case "-":
			take(len(us), true)
		case "+":
			for _, u := range us {
				u.marks = withMark(u.marks, MarkIns, req)
				out = append(out, u)
			}
		}
	}
	out = append(out, src...)

	var res []*Node
	for _, u := range out {
		if u.node != nil {
			c := cloneNode(u.node)
			c.Marks = slices.Clone(u.marks)
			res = append(res, c)
			continue
		}
		if last := len(res) - 1; last >= 0 && res[last].Type == TypeText && marksEqual(res[last].Marks, u.marks) {
			res[last].Text += string(u.r)
			continue
		}
		res = append(res, &Node{Type: TypeText, Text: string(u.r), Marks: slices.Clone(u.marks)})
	}
	return res
}
