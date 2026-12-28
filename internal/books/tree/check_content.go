package tree

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

var frontKey = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

// ValidFront reports why f can't be a front-matter field (books-edits.md,
// "Check over trees"): its key is letters, digits, _, . and -, and its value is
// one YAML document, a boolean for internal and normative. An empty value is
// YAML null and passes.
func ValidFront(f Field) error {
	if !frontKey.MatchString(f.Key) {
		return fmt.Errorf("the key %q is not letters, digits, _, . and -", f.Key)
	}
	dec := yaml.NewDecoder(strings.NewReader(f.Value))
	var n yaml.Node
	if err := dec.Decode(&n); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return fmt.Errorf("the value of %s is not YAML: %v", f.Key, err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return fmt.Errorf("the value of %s is more than one YAML document", f.Key)
	}
	if f.Key == "internal" || f.Key == "normative" {
		var b bool
		if err := n.Decode(&b); err != nil {
			return fmt.Errorf("%s is true or false", f.Key)
		}
	}
	return nil
}

// badFront reports each front edit of r that sets an invalid field. An edit
// with no value deletes the field and is always valid; one with no field is
// a bad-edit, reported elsewhere.
func badFront(r RequestEdits) []Problem {
	var out []Problem
	for _, e := range r.Edits {
		if e.Op != OpFront || e.Value == nil || e.Field == "" {
			continue
		}
		if err := ValidFront(Field{Key: e.Field, Value: *e.Value}); err != nil {
			out = append(out, Problem{
				Level: "error", Code: "bad-front", Page: e.Page, Field: e.Field, Request: r.ID,
				Message: fmt.Sprintf("front matter %s: %v", e.Field, err),
			})
		}
	}
	return out
}

// noAlt reports each image or diagram r adds, or whose alt it sets, with a
// blank alt. goal is the tree with r applied.
func noAlt(r RequestEdits, goal Pages) []Problem {
	var out []Problem
	blank := func(v any) bool {
		s, _ := v.(string)
		return strings.TrimSpace(s) == ""
	}
	report := func(page, node string) {
		out = append(out, Problem{
			Level: "error", Code: "no-alt", Page: page, Node: node, Request: r.ID,
			Message: "an image or diagram needs alt text",
		})
	}
	var walk func(page string, n *Node)
	walk = func(page string, n *Node) {
		if (n.Type == TypeImage || n.Type == TypeDiagram) && blank(n.Attr("alt")) {
			report(page, n.ID())
		}
		for _, c := range n.Content {
			walk(page, c)
		}
	}
	for _, e := range r.Edits {
		switch e.Op {
		case OpInsert, OpAddPage:
			if e.Content != nil {
				walk(e.Page, e.Content)
			}
		case OpAttrs:
			v, set := e.Attrs["alt"]
			if !set || !blank(v) {
				continue
			}
			if n, _, _, ok := locate(goal[e.Page], e.Node); ok && (n.Type == TypeImage || n.Type == TypeDiagram) {
				report(e.Page, e.Node)
			}
		}
	}
	return out
}

// pageLink is a link to a page, or to a block on it, in block.
type pageLink struct{ href, block string }

// pageLinks lists the page: links in n's subtree, and its relative .md
// links, link marks and title_link nodes, each with the nearest block holding
// it; block is the id of the block n sits in. A link repeated in one block is
// listed once.
func pageLinks(n *Node, block string) []pageLink {
	var out []pageLink
	seen := map[pageLink]bool{}
	var walk func(n *Node, block string)
	walk = func(n *Node, block string) {
		if id := n.ID(); id != "" {
			block = id
		}
		add := func(attrs map[string]any) {
			if href, _ := attrs["href"].(string); strings.HasPrefix(href, "page:") || mdLink(href) {
				if l := (pageLink{href, block}); !seen[l] {
					seen[l] = true
					out = append(out, l)
				}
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
			walk(c, block)
		}
	}
	walk(n, block)
	return out
}

// linkTarget splits a page: href into its page id and node id.
func linkTarget(href string) (page, node string) {
	page, node, _ = strings.Cut(strings.TrimPrefix(href, "page:"), "#")
	return
}

// deadLinks reports the page: links that point at nothing in goal (r
// applied) and are r's doing: links r adds, relative .md links among them,
// and links that r left dangling by removing their target (a page, or a node
// or an ancestor) or moving it to another page. A link r removes and adds
// again isn't one it adds. base is the tree before r.
func deadLinks(r RequestEdits, base, goal Pages) []Problem {
	dead := func(href string) bool {
		if mdLink(href) {
			return true
		}
		pid, nid := linkTarget(href)
		p := goal[pid]
		if p == nil {
			return true
		}
		if nid == "" {
			return false
		}
		_, _, _, ok := locate(p, nid)
		return !ok
	}
	var out []Problem
	seen := map[string]bool{}
	report := func(page, block, href, why string) {
		key := page + "\x00" + block + "\x00" + href
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, Problem{
			Level: "decision", Code: "dead-link", Page: page, Node: block, Request: r.ID,
			Message: why,
		})
	}
	title := func(page string) string {
		if p := goal[page]; p != nil && p.Title != "" {
			return p.Title
		}
		if p := base[page]; p != nil && p.Title != "" {
			return p.Title
		}
		return page
	}
	addedDead := func(page string, l pageLink) {
		why := fmt.Sprintf("%s links to %s, which doesn't exist", title(page), l.href)
		if mdLink(l.href) {
			why = fmt.Sprintf("%s links to %s, a path, which names no page: a page links to another as page:<id>", title(page), l.href)
		}
		report(page, l.block, l.href, why)
	}
	// dropped is the hrefs of the links in the blocks and pages r removes.
	dropped := map[string]bool{}
	for _, e := range r.Edits {
		var n *Node
		switch e.Op {
		case OpDelete:
			n, _, _, _ = locate(base[e.Page], e.Node)
		case OpRemovePage:
			if p := base[e.Page]; p != nil {
				n = p.Doc
			}
		}
		if n != nil {
			for _, l := range pageLinks(n, "") {
				dropped[l.href] = true
			}
		}
	}
	added := func(page string, n *Node, block string) {
		for _, l := range pageLinks(n, block) {
			if !dropped[l.href] && dead(l.href) {
				addedDead(page, l)
			}
		}
	}

	removed, moved := map[string]bool{}, map[string]bool{}
	for _, e := range r.Edits {
		switch e.Op {
		case OpInsert:
			if e.Content != nil {
				added(e.Page, e.Content, "")
			}
		case OpAddPage:
			if e.Content != nil {
				added(e.Page, e.Content, "")
			}
		case OpText:
			was := map[string]bool{}
			for _, n := range e.Was {
				for _, l := range pageLinks(n, e.Node) {
					was[l.href] = true
				}
			}
			for _, n := range e.Now {
				for _, l := range pageLinks(n, e.Node) {
					if !was[l.href] && dead(l.href) {
						addedDead(e.Page, l)
					}
				}
			}
		case OpRemovePage:
			removed[e.Page] = true
		case OpMove:
			if src, ok := findNode(base, e.Node); ok && src != e.Page {
				n, _, _, _ := locate(base[src], e.Node)
				for _, id := range blockIDs(n) {
					moved[id] = true
				}
			}
		case OpDelete:
			removed[e.Node] = true
			if n, _, _, ok := locate(base[e.Page], e.Node); ok {
				for _, id := range blockIDs(n) {
					removed[id] = true
				}
			}
		}
	}
	for _, pid := range sortedPageIDs(goal) {
		if goal[pid].Doc == nil {
			continue
		}
		for _, l := range pageLinks(goal[pid].Doc, "") {
			tp, tn := linkTarget(l.href)
			switch {
			case mdLink(l.href):
				// A path names no node: its fragment isn't a node id.
			case !dead(l.href):
			case removed[tp] || tn != "" && removed[tn]:
				report(pid, l.block, l.href, fmt.Sprintf("%s links to %s, which request %s removes", title(pid), l.href, r.ID))
			case tn != "" && moved[tn]:
				report(pid, l.block, l.href, fmt.Sprintf("%s links to %s, which request %s moves to another page", title(pid), l.href, r.ID))
			}
		}
	}
	return out
}
