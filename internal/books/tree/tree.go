// Package tree holds a book page as a tree of ProseMirror-shaped nodes with
// stable ids, and converts a page's Markdown to that tree and back.
// It is pure: it stores nothing and touches no files.
// The design is owned by books-tree.md.
package tree

import (
	"strconv"

	"gopkg.in/yaml.v3"
)

// Node is a ProseMirror JSON node (books-tree.md, "The node model").
type Node struct {
	Type    string         `json:"type"`
	Attrs   map[string]any `json:"attrs,omitempty"` // a block's "id" is here
	Content []*Node        `json:"content,omitempty"`
	Text    string         `json:"text,omitempty"`  // text nodes only
	Marks   []Mark         `json:"marks,omitempty"` // text nodes only
}

// Mark is a ProseMirror mark on a text node.
type Mark struct {
	Type  string         `json:"type"`
	Attrs map[string]any `json:"attrs,omitempty"`
}

// ID returns the node's id attr, or "" when it has none.
func (n *Node) ID() string { return n.AttrString("id") }

// Attr returns the attr named key, or nil when absent.
func (n *Node) Attr(key string) any {
	if n == nil {
		return nil
	}
	return n.Attrs[key]
}

// AttrString returns the attr as a string, or "" when absent, nil or not a string.
func (n *Node) AttrString(key string) string {
	s, _ := n.Attr(key).(string)
	return s
}

// AttrInt returns the attr as an int; it accepts int, int64 and float64
// (what JSON decoding produces), and gives 0 for anything else.
func (n *Node) AttrInt(key string) int {
	switch v := n.Attr(key).(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	}
	return 0
}

// Field is a front-matter key and its value as raw YAML.
type Field struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Page is a book page (books-tree.md, "The node model").
type Page struct {
	ID    string  `json:"id"`    // "p…"
	Book  string  `json:"book"`  // the book's folder
	Path  string  `json:"path"`  // under the book, e.g. "usage/jam/books.md"; display and URLs only
	Label string  `json:"label"` // frozen at creation
	Title string  `json:"title"` // the level-1 heading's text
	Front []Field `json:"front,omitempty"`
	Doc   *Node   `json:"doc"` // type "doc"
}

// Pages is a set of pages by page id.
type Pages map[string]*Page

// frontBool reports whether the front-matter field key is the YAML boolean true.
func (p *Page) frontBool(key string) bool {
	for _, f := range p.Front {
		if f.Key != key {
			continue
		}
		var b bool
		if err := yaml.Unmarshal([]byte(f.Value), &b); err != nil {
			return false
		}
		return b
	}
	return false
}

// Internal reports whether the front matter has "internal" as YAML true (books-tree.md, "Front matter").
func (p *Page) Internal() bool { return p.frontBool("internal") }

// Normative reports whether the front matter has "normative" as YAML true (books-tree.md, "Front matter").
func (p *Page) Normative() bool { return p.frontBool("normative") }

// IDs allocates node and page ids from a project's counter (books-tree.md, "Ids").
type IDs interface{ Next() string } // "n1a"; pages use "p" + Next()[1:]

// Counter is an IDs held in memory: Next increments N and returns "n" + base 36 of N.
type Counter struct{ N int64 }

// Next returns the next id.
func (c *Counter) Next() string {
	c.N++
	return "n" + strconv.FormatInt(c.N, 36)
}

// Problem is something a conversion or check reports (books-tree.md, "Problems").
type Problem struct {
	Level   string `json:"level"` // error | decision | info
	Code    string `json:"code"`
	Page    string `json:"page,omitempty"` // page id
	Node    string `json:"node,omitempty"` // node id
	Request string `json:"request,omitempty"`
	Field   string `json:"field,omitempty"` // a front edit's field (phase 2)
	Message string `json:"message"`
}
