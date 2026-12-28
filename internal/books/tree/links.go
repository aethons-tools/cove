package tree

import (
	"fmt"
	"net/url"
	"path"
	"reflect"
	"regexp"
	"strings"

	"github.com/aethons-tools/cove/internal/books/anchors"
)

// LinkResolver looks pages and headings up for FromMarkdown and ResolveLinks
// (books-tree.md, "Links").
type LinkResolver interface {
	Page(book, path string) (pageID string, ok bool) // a relative .md target, resolved from the linking page
	Heading(pageID, slug string) (nodeID string, ok bool)
}

// IDLinks is the LinkResolver for a book's pages, which link to each other by
// id only (books-tree.md, "Links"): a relative .md link names no page, so it
// keeps its href with a dead-link info problem. A #slug resolves against the
// linking page.
func IDLinks(pages Pages) LinkResolver { return idLinks{PagesResolver(pages, nil)} }

type idLinks struct{ LinkResolver }

func (idLinks) Page(string, string) (string, bool) { return "", false }

// external is a href that isn't relative to the page: a scheme, or a
// leading slash.
var external = regexp.MustCompile(`(?i)^([a-z][a-z0-9+.-]*:|/)`)

// mdLink reports whether href is a relative .md link: a path, with any query
// or fragment, which names no page of a book (books-tree.md, "Links").
func mdLink(href string) bool {
	p := href
	if i := strings.IndexAny(href, "?#"); i >= 0 {
		p = href[:i]
	}
	return !external.MatchString(href) && strings.HasSuffix(p, ".md")
}

// ResolveLinks rewrites the relative link and title_link hrefs of p to
// page ids, in place (books-tree.md, "Links"). A bare #slug resolves against
// p itself, with p.ID as it is now. A .md link names no page: it keeps its
// href and gives a dead-link info problem; a fragment matching no heading or
// node keeps the page link, holds the fragment in attrs.fragment and gives a
// link-fragment info problem. Hrefs with a scheme, absolute paths, non-.md
// files and page: hrefs are left alone, so a second call changes nothing.
func ResolveLinks(p *Page, links LinkResolver) []Problem { return resolveLinks(p, "", links) }

// ResolveFileLinks is ResolveLinks for p converted from a file of a
// project's old Markdown books at path in its book: a .md link resolves from
// path through links (PagesResolver), and one to path itself names p, unless
// links is IDLinks, which resolves no .md link.
func ResolveFileLinks(p *Page, path string, links LinkResolver) []Problem {
	return resolveLinks(p, path, links)
}

// resolveLinks is ResolveLinks with p read from the file at from, or from
// no file when from is "".
func resolveLinks(p *Page, from string, links LinkResolver) []Problem {
	if p == nil || p.Doc == nil || links == nil {
		return nil
	}
	self := PagesResolver(Pages{p.ID: p}, nil)
	var out []Problem
	seen := map[uintptr]bool{} // a link's attrs are shared by its text runs
	resolve := func(attrs map[string]any, block string) {
		if attrs == nil || seen[reflect.ValueOf(attrs).Pointer()] {
			return
		}
		seen[reflect.ValueOf(attrs).Pointer()] = true
		href, _ := attrs["href"].(string)
		if href == "" || external.MatchString(href) {
			return
		}
		pathPart, frag, _ := strings.Cut(href, "#")
		if pathPart != "" && !strings.HasSuffix(pathPart, ".md") {
			return
		}
		if d, err := url.PathUnescape(pathPart); err == nil {
			pathPart = d
		}
		problem := func(code, format string, args ...any) {
			out = append(out, Problem{Level: "info", Code: code, Page: p.ID, Node: block, Message: fmt.Sprintf(format, args...)})
		}
		var id string
		var r LinkResolver
		if pathPart == "" {
			id, r = p.ID, self
		} else if _, byID := links.(idLinks); byID || from == "" {
			problem("dead-link", "the link %q names no page: a page links to another as page:<id>", href)
			return
		} else {
			target, ok := anchors.ResolveLink(p.Book+"/"+from, pathPart)
			if !ok {
				problem("dead-link", "the link %q leaves the books", href)
				return
			}
			book, rest, _ := strings.Cut(target, "/")
			if book == p.Book && rest == from {
				id, r = p.ID, self
			} else if id, ok = links.Page(book, rest); ok {
				r = links
			} else {
				problem("dead-link", "the link %q names no page", href)
				return
			}
		}
		attrs["href"] = "page:" + id
		if frag == "" {
			return
		}
		slug := frag
		if d, err := url.PathUnescape(frag); err == nil {
			slug = d
		}
		if node, ok := r.Heading(id, slug); ok {
			attrs["href"] = "page:" + id + "#" + node
			return
		}
		attrs["fragment"] = frag
		problem("link-fragment", "the link %q has a fragment that matches no heading", href)
	}
	var walk func(n *Node, block string)
	walk = func(n *Node, block string) {
		if id := n.ID(); id != "" {
			block = id
		}
		if n.Type == TypeTitleLink {
			resolve(n.Attrs, block)
		}
		for _, m := range n.Marks {
			if m.Type == MarkLink {
				resolve(m.Attrs, block)
			}
		}
		for _, c := range n.Content {
			walk(c, block)
		}
	}
	walk(p.Doc, "")
	return out
}

// fileHref splits a relative href that names a file, not a page, into its
// path and the rest, a query or fragment: ok is false for an empty, external,
// absolute, fragment-only, page: or .md href (books-tree.md, "Links").
func fileHref(href string) (p, rest string, ok bool) {
	if href == "" || external.MatchString(href) || strings.HasPrefix(href, "#") {
		return "", "", false
	}
	i := strings.IndexAny(href, "?#")
	if i < 0 {
		i = len(href)
	}
	p, rest = href[:i], href[i:]
	if p == "" || strings.HasSuffix(p, ".md") {
		return "", "", false
	}
	return p, rest, true
}

type pagesResolver struct {
	pages  Pages
	byPath map[[2]string]string // book and path to page id
	slugs  map[string][]slugged
}

type slugged struct{ id, slug string }

// PagePaths is the path of each page's file in its book, by page id, as a
// project's old Markdown books had them. Only converting those books reads
// it (books-tree.md, "Links"): pages have no paths.
type PagePaths map[string]string

// PagesResolver is the LinkResolver for converting a project's old Markdown
// books, over a set of pages: a page by book and its file's path in paths, a
// heading by its slug, failing that any node with that id. Where two pages
// share a book and path, the smaller id wins. It indexes the pages as they
// are when it is called.
func PagesResolver(pages Pages, paths PagePaths) LinkResolver {
	byPath := map[[2]string]string{}
	for id, p := range pages {
		if p == nil || paths[id] == "" {
			continue
		}
		k := [2]string{p.Book, paths[id]}
		if had, ok := byPath[k]; !ok || id < had {
			byPath[k] = id
		}
	}
	return &pagesResolver{pages: pages, byPath: byPath, slugs: map[string][]slugged{}}
}

func (r *pagesResolver) Page(book, path string) (string, bool) {
	id, ok := r.byPath[[2]string{book, path}]
	return id, ok
}

func (r *pagesResolver) Heading(pageID, slug string) (string, bool) {
	p := r.pages[pageID]
	if p == nil || p.Doc == nil {
		return "", false
	}
	hs, ok := r.slugs[pageID]
	if !ok {
		byID := HeadingSlugs(p)
		var walk func(*Node)
		walk = func(n *Node) {
			if n.Type == TypeHeading {
				hs = append(hs, slugged{n.ID(), byID[n.ID()]})
			}
			for _, c := range n.Content {
				walk(c)
			}
		}
		walk(p.Doc)
		r.slugs[pageID] = hs
	}
	for _, h := range hs {
		if h.slug == slug {
			return h.id, true
		}
	}
	var find func(*Node) bool
	find = func(n *Node) bool {
		if n.ID() == slug {
			return true
		}
		for _, c := range n.Content {
			if find(c) {
				return true
			}
		}
		return false
	}
	if slug != "" && find(p.Doc) {
		return slug, true
	}
	return "", false
}

// RelativeLinks is MarkdownOptions.Links for converting a project's old
// Markdown books, for a page from (books-tree.md, "Links"): the relative
// path, by paths, and #slug or #node id, that reaches a node of a page in
// pages. ok is false for a page not in pages or with no path.
func RelativeLinks(from *Page, pages Pages, paths PagePaths) func(pageID, nodeID string) (string, bool) {
	return func(pageID, nodeID string) (string, bool) {
		to := pages[pageID]
		toPath, fromPath := paths[pageID], paths[from.ID]
		if to == nil || to.Doc == nil || toPath == "" {
			return "", false
		}
		frag := ""
		if nodeID != "" {
			frag = "#" + nodeID
			if slug, ok := HeadingSlugs(to)[nodeID]; ok {
				frag = "#" + slug
			}
		}
		if to == from || (to.Book == from.Book && toPath == fromPath) {
			if nodeID == "" {
				return path.Base(toPath), true
			}
			return frag, true
		}
		fromDir := strings.Split(path.Dir(from.Book+"/"+fromPath), "/")
		toParts := strings.Split(to.Book+"/"+toPath, "/")
		i := 0
		for i < len(fromDir) && i < len(toParts)-1 && fromDir[i] == toParts[i] {
			i++
		}
		rel := strings.Repeat("../", len(fromDir)-i) + strings.Join(toParts[i:], "/")
		return rel + frag, true
	}
}
