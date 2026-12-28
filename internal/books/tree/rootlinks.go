package tree

import "github.com/aethons-tools/cove/internal/books/anchors"

// FileHrefFromRoot is href, a link on the page at pagePath that reads a
// relative file path from the page's folder, as a project's old Markdown
// books and the pages Jam stored before COV-1080 do, read from the book's
// root instead (books-tree.md, "Links"), with its query and fragment. ok is
// false for an href that names no file (fileHref), and leaves is true, with
// href kept, for a path that climbs out of the book.
func FileHrefFromRoot(pagePath, href string) (stored string, leaves bool) {
	p, rest, ok := fileHref(href)
	if !ok {
		return href, false
	}
	target, ok := anchors.ResolveLink(pagePath, p)
	if !ok {
		return href, true
	}
	return target + rest, false
}

// RootLinks moves a project's stored file links from their page's folder to
// the book's root, once (books.md, "File links from the book's root"): the
// pages, their revisions, and the requests' edits. It keeps every edit's
// Base matching what the edit was written against, so a request that would
// have landed still lands. Feed it every page and revision first (Page), then
// every edit (Edit), then fix each edit's Base (Base).
type RootLinks struct {
	nodes map[string]string // a block's Hash before to its Hash after
	pages map[string]string // a page's PageHash before to its PageHash after
}

// NewRootLinks is a RootLinks that has seen nothing.
func NewRootLinks() *RootLinks {
	return &RootLinks{nodes: map[string]string{}, pages: map[string]string{}}
}

// Page moves p's file links to the book's root, from p.Path, and reports
// whether any changed. p's doc is replaced, not changed in place.
func (r *RootLinks) Page(p *Page) bool {
	doc, changed := r.subtree(p.Doc, p.Path)
	if !changed {
		return false
	}
	was := PageHash(p)
	p.Doc = doc
	r.pages[was] = PageHash(p)
	return true
}

// Edit moves the file links in e's nodes to the book's root, from pagePath,
// the path of the page e is on, and reports whether any changed. It leaves
// e's Base alone: Base fixes it once every edit has been seen.
func (r *RootLinks) Edit(e *Edit, pagePath string) bool {
	var changed bool
	if e.Content != nil {
		e.Content, changed = r.subtree(e.Content, pagePath)
	}
	was, now := e.Was, e.Now
	e.Was = r.runs(was, pagePath)
	e.Now = r.runs(now, pagePath)
	if e.Op == OpText && e.Base == hashRuns(was) {
		e.Base = hashRuns(e.Was)
	}
	return changed || hashRuns(was) != hashRuns(e.Was) || hashRuns(now) != hashRuns(e.Now)
}

// Base sets e's Base to what it is once the links have moved, and reports
// whether it changed: a delete's to the node's Hash after, a remove-page's
// to the page's PageHash after. A text edit's Edit already set. A Base that
// matched nothing it has seen, a stale one, stays as it is.
func (r *RootLinks) Base(e *Edit) bool {
	var to map[string]string
	switch e.Op {
	case OpDelete:
		to = r.nodes
	case OpRemovePage:
		to = r.pages
	default:
		return false
	}
	if now, ok := to[e.Base]; ok && now != e.Base {
		e.Base = now
		return true
	}
	return false
}

// subtree is n with its file links moved from pagePath, and whether any
// moved; n itself when none did. It records the Hash of each block that
// changed.
func (r *RootLinks) subtree(n *Node, pagePath string) (*Node, bool) {
	if n == nil {
		return nil, false
	}
	var c *Node
	own := func() {
		if c == nil {
			c = cloneNode(n)
		}
	}
	if n.Type == TypeTitleLink {
		if h, _ := FileHrefFromRoot(pagePath, n.AttrString("href")); h != n.AttrString("href") {
			own()
			c.Attrs["href"] = h
		}
	}
	for i, m := range n.Marks {
		if m.Type != MarkLink {
			continue
		}
		href, _ := m.Attrs["href"].(string)
		if h, _ := FileHrefFromRoot(pagePath, href); h != href {
			own()
			c.Marks[i].Attrs["href"] = h
		}
	}
	for i, k := range n.Content {
		if kn, changed := r.subtree(k, pagePath); changed {
			own()
			c.Content[i] = kn
		}
	}
	if c == nil {
		return n, false
	}
	if n.ID() != "" {
		r.nodes[Hash(n)] = Hash(c)
	}
	return c, true
}

// runs is runs with their file links moved from pagePath.
func (r *RootLinks) runs(runs []*Node, pagePath string) []*Node {
	if runs == nil {
		return nil
	}
	out := make([]*Node, len(runs))
	for i, n := range runs {
		out[i], _ = r.subtree(n, pagePath)
	}
	return out
}
