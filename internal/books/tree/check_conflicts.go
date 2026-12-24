package tree

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// place is where a move puts a node.
type place struct{ page, parent, after string }

// pathUse is one request's claim on a page path.
type pathUse struct{ op, page string }

// touch is what one request's edits put their hands on, for Check's conflict
// rules (books-edits.md, "Check"). Two requests that aren't after each other
// conflict when their touches clash.
type touch struct {
	text    map[string][]span            // node -> changed ranges of its old runs
	runs    map[string][2][]*Node        // node -> Was, Now of its text edit
	deleted map[string]*Node             // node id -> its base subtree
	touched map[string]bool              // nodes an edit changes, inserts under, moves or deletes
	attrs   map[string]map[string]string // node -> key -> new value (as JSON)
	moves   map[string]place             // node -> where it goes
	front   map[string]string            // page+field -> new value ("\x00" for delete)
	removed map[string]bool              // pages removed
	from    map[string]bool              // pages a move takes a node off, as-is
	onPage  map[string]bool              // pages an edit other than add-page/remove-page names
	paths   map[string][]pathUse         // book+path -> the page ops claiming it
	files   map[string]string            // path -> data
	links   map[string]bool              // targets "p1" or "p1#n9" of links the edits add
	pageOf  map[string]string            // node id -> its page, for reporting
}

func valueKey(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%#v", v)
	}
	return string(b)
}

// touches collects what r's edits touch, reading deleted subtrees from base.
func touches(r RequestEdits, base Pages) touch {
	t := touch{
		text: map[string][]span{}, runs: map[string][2][]*Node{}, deleted: map[string]*Node{},
		touched: map[string]bool{}, attrs: map[string]map[string]string{}, moves: map[string]place{},
		front: map[string]string{}, removed: map[string]bool{}, from: map[string]bool{}, onPage: map[string]bool{},
		paths: map[string][]pathUse{}, files: map[string]string{}, links: map[string]bool{},
		pageOf: map[string]string{},
	}
	touch1 := func(page, node string) {
		if node == "" {
			return
		}
		t.touched[node] = true
		if _, ok := t.pageOf[node]; !ok {
			t.pageOf[node] = page
		}
	}
	for _, e := range r.Edits {
		if e.Page != "" && e.Op != OpAddPage && e.Op != OpRemovePage {
			t.onPage[e.Page] = true
		}
		switch e.Op {
		case OpText:
			t.text[e.Node] = append(t.text[e.Node], changedSpans(e.Was, e.Now)...)
			t.runs[e.Node] = [2][]*Node{e.Was, e.Now}
			touch1(e.Page, e.Node)
			t.addLinks(e.Now, e.Was)
		case OpAttrs:
			m := t.attrs[e.Node]
			if m == nil {
				m = map[string]string{}
				t.attrs[e.Node] = m
			}
			for k, v := range e.Attrs {
				m[k] = valueKey(v)
			}
			touch1(e.Page, e.Node)
		case OpDelete:
			sub := &Node{Attrs: map[string]any{"id": e.Node}}
			if p := base[e.Page]; p != nil {
				if n, _, _, ok := locate(p, e.Node); ok {
					sub = n
				}
			}
			t.deleted[e.Node] = sub
			touch1(e.Page, e.Node)
		case OpInsert:
			touch1(e.Page, e.Parent)
			if e.Content != nil {
				t.addLinkNode(e.Content)
			}
		case OpMove:
			t.moves[e.Node] = place{e.Page, e.Parent, e.After}
			if pid, ok := findNode(base, e.Node); ok {
				t.from[pid] = true
			}
			touch1(e.Page, e.Node)
			touch1(e.Page, e.Parent)
		case OpFront:
			v := "\x00"
			if e.Value != nil {
				v = *e.Value
			}
			t.front[e.Page+"\x00"+e.Field] = v
		case OpRemovePage:
			t.removed[e.Page] = true
		case OpAddPage:
			k := e.Book + "\x00" + e.Path
			t.paths[k] = append(t.paths[k], pathUse{OpAddPage, e.Page})
			if e.Content != nil {
				t.addLinkNode(e.Content)
			}
		case OpMovePage:
			book := e.Book
			if book == "" && base[e.Page] != nil {
				book = base[e.Page].Book
			}
			k := book + "\x00" + e.Path
			t.paths[k] = append(t.paths[k], pathUse{OpMovePage, e.Page})
		case OpAddFile:
			t.files[e.Path] = e.Data
		}
	}
	return t
}

// addLinks records the link targets in now that was doesn't already have.
func (t *touch) addLinks(now, was []*Node) {
	old := touch{links: map[string]bool{}}
	for _, n := range was {
		old.addLinkNode(n)
	}
	cur := touch{links: map[string]bool{}}
	for _, n := range now {
		cur.addLinkNode(n)
	}
	for k := range cur.links {
		if !old.links[k] {
			t.links[k] = true
		}
	}
}

// addLinkNode records the page: targets of the links in n's subtree.
func (t *touch) addLinkNode(n *Node) {
	if n == nil {
		return
	}
	add := func(attrs map[string]any) {
		if href, _ := attrs["href"].(string); strings.HasPrefix(href, "page:") {
			t.links[strings.TrimPrefix(href, "page:")] = true
		}
	}
	if n.Type == TypeTitleLink {
		add(n.Attrs)
	}
	for _, m := range n.Marks {
		if m.Type == MarkLink {
			add(m.Attrs)
		}
	}
	for _, c := range n.Content {
		t.addLinkNode(c)
	}
}

// clash is one thing two requests disagree on: a node or page id, a front
// field, and why.
type clash struct{ page, node, field, why string }

// conflicts returns the node or page ids a and b clash on, in clashes' order
// (one per clash, so an id can repeat); empty when they can both land.
func conflicts(a, b touch) []string {
	var ids []string
	for _, c := range clashes(a, b) {
		id := c.node
		if id == "" {
			id = c.page
		}
		ids = append(ids, id)
	}
	return ids
}

func clashes(a, b touch) []clash {
	var out []clash
	add := func(page, node, field, why string) { out = append(out, clash{page, node, field, why}) }
	pageFor := func(node string) string {
		if p := a.pageOf[node]; p != "" {
			return p
		}
		return b.pageOf[node]
	}

	// Text: the same words, differently.
	for _, n := range sortedKeysOf(a.text) {
		if _, ok := b.text[n]; !ok {
			continue
		}
		ra, rb := a.runs[n], b.runs[n]
		if hashRuns(ra[1]) == hashRuns(rb[1]) {
			continue // the same outcome
		}
		if overlapAny(a.text[n], b.text[n]) {
			add(pageFor(n), n, "", "both change the same words of "+n)
		}
	}

	// A delete against another's edit anywhere in the deleted subtree.
	del := func(x, y touch) {
		for _, d := range sortedKeysOf(x.deleted) {
			for _, id := range subtreeIDs(x.deleted[d], d) {
				if !y.touched[id] {
					continue
				}
				if _, same := y.deleted[id]; same && id == d {
					continue // both delete one node
				}
				add(pageFor(id), id, "", "one deletes "+d+" and the other edits "+id)
			}
		}
	}
	del(a, b)
	del(b, a)

	// Attrs: one key, two values.
	for _, n := range sortedKeysOf(a.attrs) {
		for _, k := range sortedKeysOf(a.attrs[n]) {
			if v, ok := b.attrs[n][k]; ok && v != a.attrs[n][k] {
				add(pageFor(n), n, "", fmt.Sprintf("both set %s of %s, to different values", k, n))
			}
		}
	}

	// Moves: one node, two places.
	for _, n := range sortedKeysOf(a.moves) {
		if p, ok := b.moves[n]; ok && p != a.moves[n] {
			add(pageFor(n), n, "", "both move "+n+", to different places")
		}
	}

	// Front: one field, two values.
	for _, k := range sortedKeysOf(a.front) {
		if v, ok := b.front[k]; ok && v != a.front[k] {
			page, field, _ := strings.Cut(k, "\x00")
			add(page, "", field, fmt.Sprintf("both set front field %s of %s, to different values", field, page))
		}
	}

	// A removed page against any edit on it, or a move off it.
	rem := func(x, y touch) {
		for _, p := range sortedKeysOf(x.removed) {
			if y.onPage[p] || y.from[p] {
				add(p, "", "", "one removes page "+p+" and the other edits it")
			}
		}
	}
	rem(a, b)
	rem(b, a)

	// Two pages onto one path.
	for _, k := range sortedKeysOf(a.paths) {
		for _, ua := range a.paths[k] {
			for _, ub := range b.paths[k] {
				if ua.op == OpMovePage && ub.op == OpMovePage && ua.page == ub.page {
					continue
				}
				_, path, _ := strings.Cut(k, "\x00")
				add(ua.page, "", "", "both put a page at "+path)
			}
		}
	}

	// One file path, two contents.
	for _, p := range sortedKeysOf(a.files) {
		if d, ok := b.files[p]; ok && d != a.files[p] {
			add("", "", "", "both add the file "+p+", with different data")
		}
	}

	// A removed link target.
	gone := func(x, y touch) {
		for _, l := range sortedKeysOf(y.links) {
			pg, node, _ := strings.Cut(l, "#")
			if x.removed[pg] {
				add(pg, "", "", "one removes page "+pg+" and the other links to it")
			} else if _, ok := x.deleted[node]; ok && node != "" {
				add(pageFor(node), node, "", "one deletes "+node+" and the other links to it")
			} else if node != "" {
				for _, d := range sortedKeysOf(x.deleted) {
					for _, id := range subtreeIDs(x.deleted[d], d) {
						if id == node {
							add(pageFor(d), node, "", "one deletes "+node+" and the other links to it")
						}
					}
				}
			}
		}
	}
	gone(a, b)
	gone(b, a)
	return out
}

func overlapAny(as, bs []span) bool {
	for _, x := range as {
		for _, y := range bs {
			if overlaps(x, y) {
				return true
			}
		}
	}
	return false
}

// subtreeIDs lists the ids in n's subtree, falling back to id alone.
func subtreeIDs(n *Node, id string) []string {
	ids := blockIDs(n)
	if len(ids) == 0 {
		return []string{id}
	}
	return ids
}

func sortedKeysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
