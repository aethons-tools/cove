package tree

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
)

var idRE = regexp.MustCompile("^" + IDPattern + "$")

// Apply applies edits to a copy of base, in order, and returns the copy and a
// Problem for each edit that doesn't apply (books-edits.md, "Applying edits").
// A malformed edit gives a bad-edit problem, an edit written against a tree
// that has since changed gives a stale one; either way the later edits still
// apply. Apply never changes base or edits.
func Apply(base Pages, edits []Edit) (Pages, []Problem) {
	a := newApplier(clonePages(base))
	var probs []Problem
	for _, e := range edits {
		if p := a.apply(e); p != nil {
			probs = append(probs, *p)
		}
	}
	return a.ps, probs
}

// applier applies edits to ps in place. It indexes ps's nodes once, and keeps
// the index up to date as it applies, so an edit doesn't search the tree.
// Change ps only through it.
type applier struct {
	ps Pages
	at map[string]where // by id, every block of ps
}

// where is where a node of an applier's pages is.
type where struct {
	page   string
	node   *Node
	parent *Node // the node's parent: the page's doc for a top-level block
}

func newApplier(ps Pages) *applier {
	a := &applier{ps: ps, at: map[string]where{}}
	for _, pid := range sortedPageIDs(ps) { // the first page holding an id keeps it, as findNode
		a.index(pid, ps[pid].Doc)
	}
	return a
}

// index records n's block descendants on page pid (an inline node has no
// id); the first block holding an id keeps it, as locate finds it.
func (a *applier) index(pid string, n *Node) {
	if n == nil {
		return
	}
	for _, c := range n.Content {
		if c == nil || isInline(c) {
			continue
		}
		if id := c.ID(); id != "" {
			if _, ok := a.at[id]; !ok {
				a.at[id] = where{pid, c, n}
			}
		}
		a.index(pid, c)
	}
}

// indexNode records n, a child of parent on page pid, and its descendants.
func (a *applier) indexNode(pid string, parent, n *Node) {
	if id := n.ID(); id != "" {
		if _, ok := a.at[id]; !ok {
			a.at[id] = where{pid, n, parent}
		}
	}
	a.index(pid, n)
}

// unindex forgets n and its block descendants.
func (a *applier) unindex(n *Node) {
	if n == nil || isInline(n) {
		return
	}
	if id := n.ID(); id != "" && a.at[id].node == n {
		delete(a.at, id)
	}
	for _, c := range n.Content {
		a.unindex(c)
	}
}

// setPage puts p in ps as page id, in place of any page it held.
func (a *applier) setPage(id string, p *Page) {
	if old := a.ps[id]; old != nil {
		a.unindex(old.Doc)
	}
	a.ps[id] = p
	a.index(id, p.Doc)
}

// used reports whether a block of ps holds id.
func (a *applier) used(id string) bool {
	_, ok := a.at[id]
	return ok
}

// locate is locate(a.ps[pageID], id), from the index.
func (a *applier) locate(pageID, id string) (node, parent *Node, index int, ok bool) {
	pl, ok := a.at[id]
	if !ok || pl.page != pageID {
		return nil, nil, 0, false
	}
	i := slices.Index(pl.parent.Content, pl.node)
	if i < 0 {
		return nil, nil, 0, false
	}
	return pl.node, pl.parent, i, true
}

// childIndex is childIndex(parent, after), from the index.
func (a *applier) childIndex(parent *Node, after string) int {
	if after == "" {
		return 0
	}
	pl, ok := a.at[after]
	if !ok || pl.parent != parent {
		return -1
	}
	if i := slices.Index(parent.Content, pl.node); i >= 0 {
		return i + 1
	}
	return -1
}

// subject names what an edit is about, for a message.
func subject(e Edit) string {
	if e.Node != "" {
		return e.Node
	}
	return e.Page
}

// stale is the problem for an edit that no longer applies (books-edits.md,
// "Applying edits"); why is one of the documented reasons.
func stale(e Edit, why string) Problem {
	return Problem{
		Level: "decision", Code: "stale", Page: e.Page, Node: e.Node, Field: e.Field,
		Message: fmt.Sprintf("%s of %s no longer applies: %s", e.Op, subject(e), why),
	}
}

// badEdit is the problem for a malformed edit (books-edits.md, "Applying edits").
func badEdit(e Edit, why string) Problem {
	return Problem{
		Level: "error", Code: "bad-edit", Page: e.Page, Node: e.Node, Field: e.Field,
		Message: fmt.Sprintf("%s of %s is malformed: %s", e.Op, subject(e), why),
	}
}

// jsonSafe reports whether every attr in n's subtree (and its marks) is a
// JSON value, so it can be hashed and stored, and no child is null.
func jsonSafe(n *Node) bool {
	if n == nil {
		return true
	}
	if !attrsSafe(n.Attrs) {
		return false
	}
	for _, m := range n.Marks {
		if !attrsSafe(m.Attrs) {
			return false
		}
	}
	for _, c := range n.Content {
		if c == nil || !jsonSafe(c) {
			return false
		}
	}
	return true
}

// attrsSafe reports whether every attr value is JSON-shaped: a scalar, or a
// map[string]any or []any of them, nested to any depth, as a directive mark's
// attrs are (books-edits.md, "Applying edits"). A NaN or infinite float is not.
func attrsSafe(m map[string]any) bool {
	for _, v := range m {
		if !valueSafe(v) {
			return false
		}
	}
	return true
}

func valueSafe(v any) bool {
	switch v := v.(type) {
	case nil, bool, string, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, json.Number:
		return true
	case float32:
		return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
	case float64:
		return !math.IsNaN(v) && !math.IsInf(v, 0)
	case map[string]any:
		return attrsSafe(v)
	case []any:
		for _, x := range v {
			if !valueSafe(x) {
				return false
			}
		}
		return true
	}
	return false
}

// shapeOf reports a null child or a node with no type in n's subtree.
func shapeOf(n *Node) string {
	if n.Type == "" {
		return "a node has no type"
	}
	for _, c := range n.Content {
		if c == nil {
			return "a child is null"
		}
		if why := shapeOf(c); why != "" {
			return why
		}
	}
	return ""
}

// checkContent reports why content can't be added to a's pages: every block
// needs a fresh, well-formed id, unused there and unique within content.
func (a *applier) checkContent(content *Node) string {
	if why := shapeOf(content); why != "" {
		return why
	}
	if !jsonSafe(content) {
		return "an attribute is not a plain value"
	}
	seen := map[string]bool{}
	var why string
	var walk func(n *Node)
	walk = func(n *Node) {
		if why != "" || isInline(n) {
			return
		}
		if n.Type != TypeDoc {
			id := n.ID()
			switch {
			case id == "":
				why = "a block has no id"
				return
			case !idRE.MatchString(id):
				why = "id " + id + " is not an id"
				return
			case a.used(id) || seen[id]:
				why = "id " + id + " is already in use"
				return
			}
			seen[id] = true
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(content)
	return why
}

// titleOf is the text of a doc's first top-level level-1 heading, or "".
func titleOf(doc *Node) string {
	if doc == nil {
		return ""
	}
	for _, n := range doc.Content {
		if n != nil && n.Type == TypeHeading && n.AttrInt("level") == 1 {
			return strings.TrimSpace(HeadingText(n))
		}
	}
	return ""
}

// normRuns makes an empty list nil, so hashes of "no runs" agree.
func normRuns(r []*Node) []*Node {
	if len(r) == 0 {
		return nil
	}
	return r
}

func cloneRuns(r []*Node) []*Node {
	if len(r) == 0 {
		return nil
	}
	out := make([]*Node, len(r))
	for i, n := range r {
		out[i] = cloneNode(n)
	}
	return out
}

func allInline(r []*Node) bool {
	for _, n := range r {
		if n == nil || !isInline(n) || !jsonSafe(n) {
			return false
		}
	}
	return true
}

// childIndex is the index after which a new child goes: 0 for after "", else
// one past the child with id after; -1 when there is no such child.
func childIndex(parent *Node, after string) int {
	if after == "" {
		return 0
	}
	for i, c := range parent.Content {
		if c.ID() == after {
			return i + 1
		}
	}
	return -1
}

// apply applies e to a's pages in place and returns nil, or the problem that
// stopped it, in which case the pages are unchanged. The checks run in order:
// well-formed, target present, Base matches, then the change.
func (a *applier) apply(e Edit) *Problem {
	ps := a.ps
	fail := func(p Problem) *Problem { return &p }
	switch e.Op {
	case OpAddFile:
		return nil
	case OpAddPage:
		return a.addPage(e)
	case OpInsert, OpDelete, OpMove, OpText, OpAttrs, OpRemovePage, OpMovePage, OpFront:
	default:
		return fail(badEdit(e, "unknown op "+e.Op))
	}

	// Well-formed.
	switch e.Op {
	case OpInsert:
		if e.Content == nil || isInline(e.Content) || e.Content.Type == TypeDoc {
			return fail(badEdit(e, "content is not a block"))
		}
	case OpText:
		if !allInline(e.Was) || !allInline(e.Now) {
			return fail(badEdit(e, "was and now must be inline content"))
		}
	case OpAttrs:
		if len(e.Attrs) == 0 {
			return fail(badEdit(e, "no attributes"))
		}
		if _, ok := e.Attrs["id"]; ok {
			return fail(badEdit(e, "the id attribute can't be set"))
		}
		if !attrsSafe(e.Attrs) {
			return fail(badEdit(e, "an attribute is not a plain value"))
		}
	case OpMove:
		if e.Parent != "" && e.Parent == e.Node {
			return fail(badEdit(e, "a node can't move under itself"))
		}
		if e.After != "" && e.After == e.Node {
			return fail(badEdit(e, "a node can't follow itself"))
		}
	case OpMovePage:
		if e.Path == "" {
			return fail(badEdit(e, "no path"))
		}
	case OpFront:
		if e.Field == "" {
			return fail(badEdit(e, "no field"))
		}
	}

	// Target present.
	p := ps[e.Page]
	if p == nil {
		return fail(stale(e, "the page is gone"))
	}
	switch e.Op {
	case OpRemovePage:
		if e.Base != PageHash(p) {
			return fail(stale(e, "the page has changed"))
		}
		a.unindex(p.Doc)
		delete(ps, e.Page)
		return nil
	case OpMovePage:
		book := e.Book
		if book == "" {
			book = p.Book
		}
		for _, q := range ps {
			if q != p && q.Book == book && q.Path == e.Path {
				return fail(stale(e, book+"/"+e.Path+" is taken"))
			}
		}
		p.Book, p.Path = book, e.Path
		return nil
	case OpFront:
		return applyFront(p, e)
	}

	before := titleOf(p.Doc)
	var src *Page
	var srcBefore string
	var pr *Problem
	switch e.Op {
	case OpInsert:
		pr = a.insertNode(p, e)
	case OpMove:
		src, srcBefore, pr = a.moveNode(p, e)
	default:
		pr = a.editNode(p, e)
	}
	if pr != nil {
		return pr
	}
	if after := titleOf(p.Doc); after != before {
		p.Title = after
	}
	if src != nil && src != p {
		if after := titleOf(src.Doc); after != srcBefore {
			src.Title = after
		}
	}
	return nil
}

func (a *applier) insertNode(p *Page, e Edit) *Problem {
	if why := a.checkContent(e.Content); why != "" {
		b := badEdit(e, why)
		return &b
	}
	if p.Doc == nil {
		s := stale(e, "the page has changed")
		return &s
	}
	parent := p.Doc
	if e.Parent != "" {
		var ok bool
		if parent, _, _, ok = a.locate(p.ID, e.Parent); !ok {
			s := stale(e, "its parent is gone")
			return &s
		}
	}
	at := a.childIndex(parent, e.After)
	if at < 0 {
		s := stale(e, "the block it follows is gone")
		return &s
	}
	c := cloneNode(e.Content)
	parent.Content = slices.Insert(parent.Content, at, c)
	a.indexNode(p.ID, parent, c)
	return nil
}

// moveNode moves e.Node under e.Parent of p; it returns the page the node
// came from and that page's title before, for the caller to refresh.
func (a *applier) moveNode(p *Page, e Edit) (*Page, string, *Problem) {
	pl, ok := a.at[e.Node]
	if !ok {
		s := stale(e, "the node is gone")
		return nil, "", &s
	}
	src := a.ps[pl.page]
	node, from, idx, _ := a.locate(pl.page, e.Node)
	if e.Parent != "" && slices.Contains(blockIDs(node), e.Parent) {
		b := badEdit(e, "a node can't move under its own descendant")
		return nil, "", &b
	}
	if p.Doc == nil {
		s := stale(e, "the page has changed")
		return nil, "", &s
	}
	parent := p.Doc
	if e.Parent != "" {
		if parent, _, _, ok = a.locate(p.ID, e.Parent); !ok {
			s := stale(e, "its parent is gone")
			return nil, "", &s
		}
	}
	if a.childIndex(parent, e.After) < 0 {
		s := stale(e, "the block it follows is gone")
		return nil, "", &s
	}
	srcBefore := titleOf(src.Doc)
	from.Content = slices.Delete(from.Content, idx, idx+1)
	at := a.childIndex(parent, e.After) // after the detach, so indexes are right
	parent.Content = slices.Insert(parent.Content, at, node)
	a.unindex(node)
	a.indexNode(p.ID, parent, node)
	return src, srcBefore, nil
}

// editNode applies delete, text and attrs.
func (a *applier) editNode(p *Page, e Edit) *Problem {
	node, parent, idx, ok := a.locate(p.ID, e.Node)
	if !ok {
		s := stale(e, "the node is gone")
		return &s
	}
	switch e.Op {
	case OpDelete:
		if e.Base != Hash(node) {
			s := stale(e, "the node has changed")
			return &s
		}
		parent.Content = slices.Delete(parent.Content, idx, idx+1)
		a.unindex(node)
	case OpText:
		if !textblock(node) {
			b := badEdit(e, "the node holds no text")
			return &b
		}
		if e.Base != hashRuns(e.Was) || hashRuns(normRuns(e.Was)) != hashRuns(normRuns(node.Content)) {
			s := stale(e, "its text has changed")
			return &s
		}
		node.Content = cloneRuns(e.Now)
	case OpAttrs:
		keys := make([]string, 0, len(e.Attrs))
		for k := range e.Attrs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if e.Base != hashAttrs(node.Attrs, keys) {
			s := stale(e, "its attribute "+strings.Join(keys, ", ")+" has changed")
			return &s
		}
		if node.Attrs == nil {
			node.Attrs = map[string]any{}
		}
		setAttrs(node, e.Attrs)
	}
	return nil
}

// setAttrs sets each of attrs on n. A nil value deletes the key, except a
// key the schema gives n's type with a null default (a list item's
// checked), which it sets to null, as NewNode does.
func setAttrs(n *Node, attrs map[string]any) {
	for k, v := range attrs {
		if d, ok := schema[n.Type].attrs[k]; v == nil && !(ok && d == nil) {
			delete(n.Attrs, k)
		} else {
			n.Attrs[k] = cloneValue(v)
		}
	}
}

func applyFront(p *Page, e Edit) *Problem {
	i := slices.IndexFunc(p.Front, func(f Field) bool { return f.Key == e.Field })
	old := ""
	if i >= 0 {
		old = hashText(p.Front[i].Value)
	}
	if e.Base != old {
		s := stale(e, "the field has changed")
		return &s
	}
	switch {
	case e.Value == nil && i >= 0:
		p.Front = slices.Delete(p.Front, i, i+1)
	case e.Value == nil:
	case i >= 0:
		p.Front[i].Value = *e.Value
	default:
		p.Front = append(p.Front, Field{Key: e.Field, Value: *e.Value})
	}
	return nil
}

func (a *applier) addPage(e Edit) *Problem {
	ps := a.ps
	if e.Page == "" || e.Path == "" || e.Book == "" || e.Content == nil || e.Content.Type != TypeDoc {
		b := badEdit(e, "an added page needs an id, a book, a path and a doc")
		return &b
	}
	if why := a.checkContent(e.Content); why != "" {
		b := badEdit(e, why)
		return &b
	}
	if ps[e.Page] != nil {
		s := stale(e, "the page has changed")
		return &s
	}
	for _, q := range ps {
		if q.Book == e.Book && q.Path == e.Path {
			s := stale(e, e.Book+"/"+e.Path+" is taken")
			return &s
		}
	}
	doc := cloneNode(e.Content)
	a.setPage(e.Page, &Page{ID: e.Page, Book: e.Book, Path: e.Path, Label: e.Label, Title: titleOf(doc), Doc: doc})
	return nil
}
