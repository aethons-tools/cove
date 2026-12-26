package books

import (
	"encoding/json"
	"strings"

	"github.com/aethons-tools/cove/internal/books/tree"
)

// matchIDs gives goal's blocks the ids of the base blocks they continue, so
// tree.Diff sees an edit where a request changed a block and not a delete and
// an insert. goal's blocks come from a fresh parse, so they have new ids; a
// block that matches takes its base block's id, and relabel maps its old id
// to the new one. A block with no match keeps its own id (an insert), and a
// base block with no match is gone (a delete). Moves aren't looked for.
//
// base and goal are the same kind of node (docs, or a pair already matched).
// A node whose children are text stops here: tree.Diff does the words.
// Otherwise the children are matched first by exact content (a longest common
// subsequence of their types and attrs-without-ids and content), then, in each
// gap between exact pairs, by type and word overlap: a block pairs with the
// first base block after the last one paired in the gap that has its type
// and shares at least half its words (a Dice score), or, for a container (a
// list, table, row, quote, note, internal block or definition list), is the
// only one of its type on both sides of the gap.
func matchIDs(base, goal *tree.Node, relabel map[string]string) {
	m := &matcher{relabel: relabel, keys: map[*tree.Node]string{}}
	m.match(base, goal)
}

// containers are the block types matched by being alone of their type in a gap.
var containers = map[string]bool{
	tree.TypeBulletList: true, tree.TypeOrderedList: true, tree.TypeTable: true,
	tree.TypeTableRow: true, tree.TypeBlockquote: true, tree.TypeNote: true,
	tree.TypeInternal: true, tree.TypeDefinitionList: true,
}

type matcher struct {
	relabel map[string]string
	keys    map[*tree.Node]string
}

// match pairs a with b: b takes a's id, then their children are matched.
func (m *matcher) match(a, b *tree.Node) {
	m.adopt(a, b)
	if len(a.Content) == 0 || len(b.Content) == 0 || inline(a.Content[0]) || inline(b.Content[0]) {
		return
	}
	m.children(a.Content, b.Content)
}

// adopt gives b a's id, if both have one.
func (m *matcher) adopt(a, b *tree.Node) {
	aid, bid := a.ID(), b.ID()
	if aid == "" || bid == "" {
		return
	}
	b.Attrs["id"] = aid
	m.relabel[bid] = aid
}

// same adopts a's ids across b, whose structure is a's.
func (m *matcher) same(a, b *tree.Node) {
	m.adopt(a, b)
	for i := range a.Content {
		if i < len(b.Content) {
			m.same(a.Content[i], b.Content[i])
		}
	}
}

func (m *matcher) children(as, bs []*tree.Node) {
	ak, bk := make([]string, len(as)), make([]string, len(bs))
	for i, n := range as {
		ak[i] = m.key(n)
	}
	for i, n := range bs {
		bk[i] = m.key(n)
	}
	pairs := lcsPairs(ak, bk)
	ai, bi := 0, 0
	for _, p := range append(pairs, [2]int{len(as), len(bs)}) {
		m.gap(as[ai:p[0]], bs[bi:p[1]])
		if p[0] < len(as) {
			m.same(as[p[0]], bs[p[1]])
		}
		ai, bi = p[0]+1, p[1]+1
	}
}

// gap pairs the base blocks as with the goal blocks bs between two exact pairs.
func (m *matcher) gap(as, bs []*tree.Node) {
	last := -1
	for _, b := range bs {
		for i := last + 1; i < len(as); i++ {
			a := as[i]
			if a.Type != b.Type {
				continue
			}
			if dice(a, b) >= 0.5 || (containers[b.Type] && count(as, b.Type) == 1 && count(bs, b.Type) == 1) {
				m.match(a, b)
				last = i
				break
			}
		}
	}
}

func count(ns []*tree.Node, typ string) int {
	n := 0
	for _, c := range ns {
		if c.Type == typ {
			n++
		}
	}
	return n
}

// key is n's type and its JSON without any attrs.id.
func (m *matcher) key(n *tree.Node) string {
	if k, ok := m.keys[n]; ok {
		return k
	}
	b, _ := json.Marshal(withoutIDs(n)) // plain data: can't fail
	k := n.Type + string(b)
	m.keys[n] = k
	return k
}

// withoutIDs is a copy of n whose attrs lack id.
func withoutIDs(n *tree.Node) *tree.Node {
	c := *n
	if n.Attrs != nil {
		c.Attrs = make(map[string]any, len(n.Attrs))
		for k, v := range n.Attrs {
			if k != "id" {
				c.Attrs[k] = v
			}
		}
	}
	if n.Content != nil {
		c.Content = make([]*tree.Node, len(n.Content))
		for i, k := range n.Content {
			c.Content[i] = withoutIDs(k)
		}
	}
	return &c
}

func inline(n *tree.Node) bool {
	switch n.Type {
	case tree.TypeText, tree.TypeHardBreak, tree.TypeFootnoteRef, tree.TypeInlineHTML, tree.TypeTitleLink:
		return true
	}
	return false
}

// dice is the Dice coefficient of the words of a and b as multisets; two
// nodes with no words score 1.
func dice(a, b *tree.Node) float64 {
	aw, bw := strings.Fields(tree.PlainText(a)), strings.Fields(tree.PlainText(b))
	if len(aw)+len(bw) == 0 {
		return 1
	}
	have := map[string]int{}
	for _, w := range aw {
		have[w]++
	}
	common := 0
	for _, w := range bw {
		if have[w] > 0 {
			have[w]--
			common++
		}
	}
	return 2 * float64(common) / float64(len(aw)+len(bw))
}

// lcsPairs is a longest common subsequence of a and b as index pairs, in order.
func lcsPairs(a, b []string) [][2]int {
	n, k := len(a), len(b)
	l := make([][]int, n+1)
	for i := range l {
		l[i] = make([]int, k+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := k - 1; j >= 0; j-- {
			if a[i] == b[j] {
				l[i][j] = l[i+1][j+1] + 1
			} else {
				l[i][j] = max(l[i+1][j], l[i][j+1])
			}
		}
	}
	var out [][2]int
	for i, j := 0, 0; i < n && j < k; {
		switch {
		case a[i] == b[j]:
			out = append(out, [2]int{i, j})
			i++
			j++
		case l[i+1][j] >= l[i][j+1]:
			i++
		default:
			j++
		}
	}
	return out
}
