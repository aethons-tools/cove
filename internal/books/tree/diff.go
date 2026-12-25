package tree

import (
	"slices"
	"sort"
	"strconv"
)

// AssignIDs gives every block in goal that lacks an id a fresh one from ids,
// and gives a fresh id to every copy of an id used more than once except the
// one that stays where base had it (books-edits.md, "Diffing trees"). An
// editor copies attrs.id on paste, so goal can hold one id twice; the copies
// are new blocks, not moves. The keeper is the occurrence on base's page
// whose parent id and previous-sibling id match base's; else the one on that
// page whose parent matches; else the first on that page; an id base never
// had keeps its first occurrence. Blocks are judged in preorder, in page-id
// order, and a block under a copy sees its parent's fresh id, so a pasted
// subtree is wholly new. A block whose id fails IDPattern, or whose type
// differs from the type of base's block with that id, gets a fresh id too:
// no edit changes a block's type, so it is a new block. AssignIDs changes
// goal only.
func AssignIDs(goal, base Pages, ids IDs) {
	type where struct{ page, parent, prev, typ string }
	baseAt := map[string]where{}
	for _, pid := range sortedPageIDs(base) {
		if base[pid].Doc == nil {
			continue
		}
		var walk func(parent *Node, pid, parentID string)
		walk = func(parent *Node, pid, parentID string) {
			prev := ""
			for _, c := range parent.Content {
				if isInline(c) {
					continue
				}
				if id := c.ID(); id != "" {
					baseAt[id] = where{pid, parentID, prev, c.Type}
					prev = id
				}
				walk(c, pid, c.ID())
			}
		}
		walk(base[pid].Doc, pid, "")
	}

	// occ is one block of goal.
	type occ struct {
		node         *Node
		page         string
		parent, prev *Node // nil: the doc, or first child
	}
	var order []*occ
	byID := map[string][]*occ{}
	bad := map[*Node]bool{} // an id goal can't keep, whatever its copies
	badID := func(c *Node) bool {
		id := c.ID()
		if id == "" {
			return false
		}
		b, ok := baseAt[id]
		return !idRE.MatchString(id) || ok && b.typ != c.Type
	}
	for _, pid := range sortedPageIDs(goal) {
		if goal[pid].Doc == nil {
			continue
		}
		var walk func(parent *Node, up *Node, pid string)
		walk = func(parent *Node, up *Node, pid string) {
			var prev *Node
			for _, c := range parent.Content {
				if isInline(c) {
					continue
				}
				o := &occ{node: c, page: pid, parent: up, prev: prev}
				order = append(order, o)
				if badID(c) {
					bad[c] = true
				} else if id := c.ID(); id != "" {
					byID[id] = append(byID[id], o)
				}
				prev = c
				walk(c, c, pid)
			}
		}
		walk(goal[pid].Doc, nil, pid)
	}

	const gone = "\x00" // an id no block has
	keepOf := map[*Node]bool{}
	keeper := map[string]*Node{}
	deciding := map[string]bool{}
	var keeps func(n *Node) bool
	idOf := func(n *Node) string {
		if n == nil {
			return ""
		}
		if keeps(n) {
			return n.ID()
		}
		return gone
	}
	pick := func(id string) *Node {
		occs := byID[id]
		b, ok := baseAt[id]
		if !ok || deciding[id] {
			return occs[0].node
		}
		deciding[id] = true
		defer delete(deciding, id)
		var onPage []*occ
		for _, o := range occs {
			if o.page == b.page {
				onPage = append(onPage, o)
			}
		}
		if len(onPage) == 0 {
			return occs[0].node
		}
		for _, o := range onPage {
			if idOf(o.parent) == b.parent && idOf(o.prev) == b.prev {
				return o.node
			}
		}
		for _, o := range onPage {
			if idOf(o.parent) == b.parent {
				return o.node
			}
		}
		return onPage[0].node
	}
	keeps = func(n *Node) bool {
		if v, ok := keepOf[n]; ok {
			return v
		}
		id := n.ID()
		var v bool
		switch {
		case id == "" || bad[n]:
		case len(byID[id]) == 1:
			v = true
		default:
			k, ok := keeper[id]
			if !ok {
				k = pick(id)
				keeper[id] = k
			}
			v = k == n
		}
		keepOf[n] = v
		return v
	}
	for _, o := range order {
		if !keeps(o.node) {
			if o.node.Attrs == nil {
				o.node.Attrs = map[string]any{}
			}
			o.node.Attrs["id"] = ids.Next()
		}
	}
}

// Diff returns the edits that turn base into goal, by block id (books-edits.md,
// "Diffing trees"). Every block in goal must have an id, used once: call
// AssignIDs first. Diff applies each edit to a working copy of base as it
// goes and emits it only when Apply's rules accept it, so Base hashes are
// taken from the tree the edit meets and Apply(base, Diff(base, goal)) is
// goal. An edit that no tree can accept is left out; a page added or moved onto the
// path of a page that is removed waits for the removal; pages that swap paths
// go by way of a free path. Diff changes neither argument.
func Diff(base, goal Pages) []Edit {
	w := clonePages(base)
	d := &differ{w: w, a: newApplier(w), goal: goal, fresh: map[string]bool{}, freshDoc: map[string]bool{}, inGoal: map[string]bool{}}
	d.index()
	for _, p := range goal {
		if p.Doc != nil {
			for _, id := range blockIDs(p.Doc) {
				d.inGoal[id] = true
			}
		}
	}
	ids := sortedPageIDs(goal)
	sort.SliceStable(ids, func(i, j int) bool {
		a, b := goal[ids[i]], goal[ids[j]]
		if a.Book != b.Book {
			return a.Book < b.Book
		}
		return a.Path < b.Path
	})
	var deferred []Edit
	for _, id := range ids {
		d.page(goal[id], &deferred)
	}
	retry := func() {
		for progress := true; progress && len(deferred) > 0; {
			progress = false
			var rest []Edit
			for _, e := range deferred {
				if d.emit(e) {
					progress = true
				} else {
					rest = append(rest, e)
				}
			}
			deferred = rest
		}
	}
	retry()
	for _, id := range sortedPageIDs(base) {
		if goal[id] == nil && d.w[id] != nil {
			d.emit(Edit{Op: OpRemovePage, Page: id, Base: PageHash(d.w[id])})
		}
	}
	// What waited for a removed page's path can go now.
	pending := d.pending
	d.pending, d.retried = nil, true
	for _, g := range pending {
		d.page(g, &deferred)
	}
	retry()
	// Moves left waiting go round a cycle (two pages swap paths): move a
	// page in the way to a free path, so the waiting move can go, then its own.
	for len(deferred) > 0 {
		q := d.holder(deferred[0])
		if q == nil || goal[q.ID] == nil {
			break
		}
		if !d.emit(Edit{Op: OpMovePage, Page: q.ID, Book: q.Book, Path: d.freePath(q.Book, q.Path)}) {
			break
		}
		n := len(deferred)
		retry()
		if len(deferred) >= n {
			break
		}
	}
	d.deletes()
	return d.edits
}

// spot is where the working copy holds a block.
type spot struct {
	page   string
	parent string // "" is the page's doc
	node   *Node
}

type differ struct {
	w        Pages
	a        *applier // applies edits to w
	goal     Pages
	edits    []Edit
	at       map[string]spot
	fresh    map[string]bool // ids inserted by this diff
	freshDoc map[string]bool // pages added by this diff
	inGoal   map[string]bool
	retried  bool
	pending  []*Page // goal pages whose add-page waits for a removed page's path
}

// index builds at from the working copy.
func (d *differ) index() {
	d.at = map[string]spot{}
	for pid, p := range d.w {
		if p.Doc != nil {
			d.indexKids(pid, p.Doc, "")
		}
	}
}

// indexKids records where the block descendants of n (id parentID, "" for
// a doc) are: on page pid.
func (d *differ) indexKids(pid string, n *Node, parentID string) {
	for _, c := range n.Content {
		if isInline(c) {
			continue
		}
		d.at[c.ID()] = spot{pid, parentID, c}
		d.indexKids(pid, c, c.ID())
	}
}

// unindex forgets n's block subtree.
func (d *differ) unindex(n *Node) {
	for _, id := range blockIDs(n) {
		delete(d.at, id)
	}
}

// holder is the page of the working copy at move-page e's book and path.
func (d *differ) holder(e Edit) *Page {
	for _, pid := range sortedPageIDs(d.w) {
		if q := d.w[pid]; pid != e.Page && q.Book == e.Book && q.Path == e.Path {
			return q
		}
	}
	return nil
}

// freePath is a path in book, made from path, that no page of the working
// copy holds.
func (d *differ) freePath(book, path string) string {
	taken := map[string]bool{}
	for _, q := range d.w {
		if q.Book == book {
			taken[q.Path] = true
		}
	}
	for i := 1; ; i++ {
		p := path + ".swap"
		if i > 1 {
			p += strconv.Itoa(i)
		}
		if !taken[p] {
			return p
		}
	}
}

// emit applies e to the working copy and records it; false when Apply's
// rules refuse it.
func (d *differ) emit(e Edit) bool {
	var gone *Node // what a delete or remove-page takes out
	switch e.Op {
	case OpDelete:
		gone = d.at[e.Node].node
	case OpRemovePage:
		if p := d.w[e.Page]; p != nil {
			gone = p.Doc
		}
	}
	if d.a.apply(e) != nil {
		return false
	}
	d.edits = append(d.edits, e)
	// Keep at up to date with the working copy.
	switch e.Op {
	case OpDelete, OpRemovePage:
		d.unindex(gone)
	case OpInsert:
		if n, _, _, ok := d.a.locate(e.Page, e.Content.ID()); ok {
			d.at[n.ID()] = spot{e.Page, e.Parent, n}
			d.indexKids(e.Page, n, n.ID())
		}
	case OpMove:
		n := d.at[e.Node].node
		d.at[e.Node] = spot{e.Page, e.Parent, n}
		d.indexKids(e.Page, n, e.Node)
	case OpAddPage:
		d.indexKids(e.Page, d.w[e.Page].Doc, "")
	}
	return true
}

// without returns a copy of n with every descendant whose id the working
// copy holds removed (it is moved in afterwards).
func (d *differ) without(n *Node) *Node {
	c := *n
	c.Attrs = cloneMap(n.Attrs)
	c.Content = nil
	for _, k := range n.Content {
		switch {
		case isInline(k):
			c.Content = append(c.Content, cloneNode(k))
		case d.has(k.ID()):
		default:
			c.Content = append(c.Content, d.without(k))
		}
	}
	return &c
}

func (d *differ) has(id string) bool { _, ok := d.at[id]; return ok }

func (d *differ) markFresh(n *Node) {
	for _, id := range blockIDs(n) {
		d.fresh[id] = true
	}
}

// page emits the edits for one goal page.
func (d *differ) page(g *Page, deferred *[]Edit) {
	p := d.w[g.ID]
	if p == nil {
		content := d.without(g.Doc)
		if !d.emit(Edit{Op: OpAddPage, Page: g.ID, Book: g.Book, Path: g.Path, Label: g.Label, Content: content}) {
			// The path may be held by a page this diff removes: try again
			// after the removals.
			if !d.retried {
				d.pending = append(d.pending, g)
			}
			return
		}
		d.freshDoc[g.ID] = true
		d.markFresh(content)
		for _, f := range g.Front {
			v := f.Value
			d.emit(Edit{Op: OpFront, Page: g.ID, Field: f.Key, Value: &v})
		}
	} else {
		if p.Book != g.Book || p.Path != g.Path {
			e := Edit{Op: OpMovePage, Page: g.ID, Book: g.Book, Path: g.Path}
			if !d.emit(e) {
				*deferred = append(*deferred, e)
			}
		}
		d.front(p, g)
	}
	if g.Doc != nil {
		d.children(g.ID, g.Doc, "")
	}
}

// front emits a front edit for each goal field whose value differs, then for
// each field goal lacks.
func (d *differ) front(p *Page, g *Page) {
	old := map[string]string{}
	for _, f := range p.Front {
		old[f.Key] = f.Value
	}
	want := map[string]bool{}
	for _, f := range g.Front {
		want[f.Key] = true
		if v, ok := old[f.Key]; ok && v == f.Value {
			continue
		}
		e := Edit{Op: OpFront, Page: g.ID, Field: f.Key}
		if v, ok := old[f.Key]; ok {
			e.Base = hashText(v)
		}
		v := f.Value
		e.Value = &v
		d.emit(e)
	}
	for _, f := range slices.Clone(p.Front) {
		if !want[f.Key] {
			d.emit(Edit{Op: OpFront, Page: g.ID, Field: f.Key, Base: hashText(f.Value)})
		}
	}
}

// children walks the block children of goal node gp (parentID, "" for a
// page's doc) in order.
func (d *differ) children(pageID string, gp *Node, parentID string) {
	var kids []*Node
	for _, c := range gp.Content {
		if !isInline(c) {
			kids = append(kids, c)
		}
	}
	if len(kids) == 0 {
		return
	}
	keep := d.keepSet(pageID, parentID, kids)
	prev := ""
	for _, c := range kids {
		id := c.ID()
		switch s, held := d.at[id]; {
		case d.fresh[id]:
		case !held:
			content := d.without(c)
			e := Edit{Op: OpInsert, Page: pageID, Parent: parentID, After: prev, Content: content}
			if !d.emit(e) {
				continue
			}
			d.markFresh(content)
		default:
			if s.page != pageID || s.parent != parentID || !keep[id] {
				d.emit(Edit{Op: OpMove, Page: pageID, Node: id, Parent: parentID, After: prev})
			}
			d.edit(pageID, c)
		}
		prev = id
		d.children(pageID, c, id)
	}
}

// keepSet is the ids of kids that already sit in the right order under the
// parent in the working copy: the LCS of the parent's children common to the
// working copy and goal.
func (d *differ) keepSet(pageID, parentID string, kids []*Node) map[string]bool {
	var wParent *Node
	if parentID == "" {
		if p := d.w[pageID]; p != nil {
			wParent = p.Doc
		}
	} else if s, ok := d.at[parentID]; ok {
		wParent = s.node
	}
	keep := map[string]bool{}
	if wParent == nil {
		return keep
	}
	goalKid := map[string]bool{}
	for _, c := range kids {
		goalKid[c.ID()] = true
	}
	var wList []string
	inW := map[string]bool{}
	for _, c := range wParent.Content {
		if !isInline(c) && goalKid[c.ID()] {
			wList = append(wList, c.ID())
			inW[c.ID()] = true
		}
	}
	var gList []string
	for _, c := range kids {
		if inW[c.ID()] {
			gList = append(gList, c.ID())
		}
	}
	for _, pr := range lcs(wList, gList) {
		keep[gList[pr[1]]] = true
	}
	return keep
}

// edit emits the attrs and text edits that make the working copy's block
// match goal's c.
func (d *differ) edit(pageID string, c *Node) {
	id := c.ID()
	w := d.at[id].node
	set := map[string]any{}
	for k, v := range c.Attrs {
		if k != "id" && hashOf(v) != hashOf(w.Attrs[k]) {
			set[k] = v
		}
	}
	for k, v := range w.Attrs {
		if _, ok := c.Attrs[k]; !ok && k != "id" && hashOf(v) != hashOf(nil) {
			set[k] = nil
		}
	}
	if len(set) > 0 {
		keys := make([]string, 0, len(set))
		for k := range set {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		d.emit(Edit{Op: OpAttrs, Page: pageID, Node: id, Attrs: set, Base: hashAttrs(w.Attrs, keys)})
	}
	if textblock(w) && textblock(c) && hashRuns(normRuns(w.Content)) != hashRuns(normRuns(c.Content)) {
		was := cloneRuns(w.Content)
		d.emit(Edit{Op: OpText, Page: pageID, Node: id, Was: was, Now: cloneRuns(c.Content), Base: hashRuns(was)})
	}
}

// deletes emits a delete for each block of the working copy that goal lacks,
// whose parent goal keeps; the rest go with their parent.
func (d *differ) deletes() {
	var gone []spot
	for _, pid := range sortedPageIDs(d.w) {
		p := d.w[pid]
		if p.Doc == nil {
			continue
		}
		var walk func(n *Node, parentID string)
		walk = func(n *Node, parentID string) {
			for _, c := range n.Content {
				if isInline(c) {
					continue
				}
				if !d.inGoal[c.ID()] {
					gone = append(gone, spot{pid, parentID, c})
					continue
				}
				walk(c, c.ID())
			}
		}
		walk(p.Doc, "")
	}
	for _, s := range gone {
		d.emit(Edit{Op: OpDelete, Page: s.page, Node: s.node.ID(), Base: Hash(s.node)})
	}
}
