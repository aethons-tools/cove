package tree

import (
	"slices"
	"strings"
)

// PlainText is a node's text without marks (books-edits.md, "Change lines").
// A hard break gives a space, an image its alt text; a footnote reference,
// inline HTML and a title link give "" (there are no pages here to look a
// title up in); a block's children are joined by a space.
func PlainText(n *Node) string {
	if n == nil {
		return ""
	}
	switch n.Type {
	case TypeText:
		return n.Text
	case TypeHardBreak:
		return " "
	case TypeImage:
		return n.AttrString("alt")
	case TypeFootnoteRef, TypeInlineHTML, TypeTitleLink:
		return ""
	}
	if textblock(n) {
		var b strings.Builder
		for _, c := range n.Content {
			b.WriteString(PlainText(c))
		}
		return b.String()
	}
	parts := make([]string, 0, len(n.Content))
	for _, c := range n.Content {
		parts = append(parts, PlainText(c))
	}
	return strings.Join(parts, " ")
}

// isInline reports whether n is one of the schema's inline nodes.
func isInline(n *Node) bool {
	switch n.Type {
	case TypeText, TypeHardBreak, TypeFootnoteRef, TypeInlineHTML, TypeTitleLink:
		return true
	}
	return false
}

// textblock reports whether n's content is inline.
func textblock(n *Node) bool {
	switch n.Type {
	case TypeHeading, TypeParagraph, TypeDefinitionTerm, TypeTableHeader,
		TypeTableCell, TypeCodeBlock, TypeDiagram:
		return true
	}
	return false
}

// cloneNode returns a deep copy of n.
func cloneNode(n *Node) *Node {
	if n == nil {
		return nil
	}
	c := *n
	c.Attrs = cloneMap(n.Attrs)
	if n.Content != nil {
		c.Content = make([]*Node, len(n.Content))
		for i, k := range n.Content {
			c.Content[i] = cloneNode(k)
		}
	}
	if n.Marks != nil {
		c.Marks = make([]Mark, len(n.Marks))
		for i, m := range n.Marks {
			c.Marks[i] = Mark{Type: m.Type, Attrs: cloneMap(m.Attrs)}
		}
	}
	return &c
}

// cloneMap deep-copies a map of attrs: nested map[string]any and []any
// values are copied too, so a copy shares nothing with m.
func cloneMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	c := make(map[string]any, len(m))
	for k, v := range m {
		c[k] = cloneValue(v)
	}
	return c
}

func cloneValue(v any) any {
	switch v := v.(type) {
	case map[string]any:
		return cloneMap(v)
	case []any:
		if v == nil {
			return v
		}
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = cloneValue(x)
		}
		return out
	}
	return v
}

// clonePages returns a deep copy of ps.
func clonePages(ps Pages) Pages {
	out := make(Pages, len(ps))
	for id, p := range ps {
		c := *p
		c.Front = slices.Clone(p.Front)
		c.Doc = cloneNode(p.Doc)
		out[id] = &c
	}
	return out
}

// locate finds the node with id in p: the node, its parent (p.Doc for a
// child of the doc) and its index among the parent's children.
func locate(p *Page, id string) (node, parent *Node, index int, ok bool) {
	if p == nil || p.Doc == nil || id == "" {
		return nil, nil, 0, false
	}
	var walk func(par *Node) bool
	walk = func(par *Node) bool {
		for i, c := range par.Content {
			if c.ID() == id {
				node, parent, index = c, par, i
				return true
			}
			if walk(c) {
				return true
			}
		}
		return false
	}
	if walk(p.Doc) {
		return node, parent, index, true
	}
	return nil, nil, 0, false
}

// findNode returns the id of the page holding the node with id.
func findNode(ps Pages, id string) (pageID string, ok bool) {
	for _, pid := range sortedPageIDs(ps) {
		if _, _, _, found := locate(ps[pid], id); found {
			return pid, true
		}
	}
	return "", false
}

// sortedPageIDs lists ps's page ids in order, so results don't depend on map order.
func sortedPageIDs(ps Pages) []string {
	ids := make([]string, 0, len(ps))
	for id := range ps {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// blockIDs lists the ids of n and its block descendants in preorder, n's own
// first; it skips a nil node, which only a malformed edit's content holds.
func blockIDs(n *Node) []string {
	var out []string
	var walk func(*Node)
	walk = func(n *Node) {
		if n == nil {
			return
		}
		if id := n.ID(); id != "" {
			out = append(out, id)
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(n)
	return out
}
