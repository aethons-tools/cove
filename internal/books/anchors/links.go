package anchors

import (
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
)

// Link is a link in a page's text to another page: its URL as written, the
// path it names (the URL without its #slug, decoded), and its line.
type Link struct {
	URL  string
	Path string
	Line int
}

// external is a URL that isn't relative to the page: a scheme, //host, or
// /path, as protophor's links.js has it.
var external = regexp.MustCompile(`(?i)^([a-z][a-z0-9+.-]*:|/)`)

// PageLinks lists the links in text, inline links and link reference
// definitions, that name a .md file relative to the page, as protophor's
// links.js checks them; in order of line. A link in code is no link.
func PageLinks(text string) []Link {
	t := parseText(text)
	starts := lineStarts(text)
	var out []Link
	add := func(u string, at int) {
		if external.MatchString(u) {
			return
		}
		p, _, _ := strings.Cut(u, "#")
		if !strings.HasSuffix(p, ".md") {
			return
		}
		if decoded, err := url.PathUnescape(p); err == nil {
			p = decoded
		}
		out = append(out, Link{URL: u, Path: p, Line: lineOf(starts, at)})
	}
	t.allInlines(func(n *inline) {
		if n.kind == "link" {
			add(n.url, n.start)
		}
	})
	var defs func(n *node)
	defs = func(n *node) {
		for _, c := range n.children {
			if c.kind == kindDefinition {
				add(c.def.link.url, c.start)
			}
			defs(c)
		}
	}
	defs(t.root)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Line < out[j].Line })
	return out
}

// ResolveLink is the path under metafore/books/ that a link's path names
// from page, a path under metafore/books/; ok is false when it leaves the
// books.
func ResolveLink(page, p string) (string, bool) {
	target := path.Join(path.Dir(page), p)
	if target == ".." || strings.HasPrefix(target, "../") || target == "." {
		return "", false
	}
	return target, true
}
