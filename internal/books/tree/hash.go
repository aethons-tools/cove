package tree

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// sum16 is the first 16 hex digits of the SHA-256 of b.
func sum16(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

// hashOf hashes v's JSON; map keys sort, so the form is canonical.
func hashOf(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic("tree: hash: " + err.Error()) // nodes hold only JSON-safe values
	}
	return sum16(b)
}

// Hash is the hash of a node's whole subtree (books-edits.md, "Base hashes").
func Hash(n *Node) string { return hashOf(n) }

// PageHash is the hash of a page's book, front matter and doc
// (books-edits.md, "Base hashes"). An empty front hashes as a nil one, as
// JSON reloads it.
func PageHash(p *Page) string {
	front := p.Front
	if len(front) == 0 {
		front = nil
	}
	return hashOf(struct {
		Book  string
		Front []Field
		Doc   *Node
	}{p.Book, front, p.Doc})
}

// PathPageHash is the PageHash of p as Jam worked it out while pages had
// paths, with path as p's: the base of a remove-page written then. Only
// moving those bases to PageHash reads it (books.md, "Pages without paths").
func PathPageHash(p *Page, path string) string {
	front := p.Front
	if len(front) == 0 {
		front = nil
	}
	return hashOf(struct {
		Book  string
		Path  string
		Front []Field
		Doc   *Node
	}{p.Book, path, front, p.Doc})
}

// hashRuns hashes a list of inline nodes.
func hashRuns(runs []*Node) string { return hashOf(runs) }

// hashAttrs hashes the values of keys in attrs; a missing key hashes as null.
func hashAttrs(attrs map[string]any, keys []string) string {
	m := make(map[string]any, len(keys))
	for _, k := range keys {
		m[k] = attrs[k]
	}
	return hashOf(m)
}

// hashText hashes a string.
func hashText(s string) string { return hashOf(s) }
