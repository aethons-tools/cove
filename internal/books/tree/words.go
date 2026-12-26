package tree

import (
	"encoding/json"
	"slices"
	"unicode"
)

// Segment is a stretch of inline nodes that a word diff keeps, removes or
// adds (books-edits.md, "Word diff").
type Segment struct {
	Op   string  // "=" | "-" | "+"
	Runs []*Node // inline nodes
}

// token is one unit a word diff compares: a word, a stretch of whitespace,
// one other rune, or one non-text inline node. A text token's node carries
// the marks of the text node it came from.
type token struct {
	key   string
	node  *Node
	units int // runes of text, or 1 for a non-text inline node
}

func isCJK(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana)
}

func isWordRune(r rune) bool {
	return !isCJK(r) && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '\'')
}

// tokens splits inline nodes into tokens (books-edits.md, "Word diff"). It
// skips a nil node, which only a malformed edit holds.
func tokens(runs []*Node) []token {
	var out []token
	for _, n := range runs {
		if n == nil {
			continue
		}
		if n.Type != TypeText {
			b, _ := json.Marshal(n)
			out = append(out, token{key: string(b), node: n, units: 1})
			continue
		}
		var marks []Mark // an empty list keys as no marks
		if len(n.Marks) > 0 {
			marks = n.Marks
		}
		mb, _ := json.Marshal(marks)
		suffix := "\x00" + string(mb)
		rs := []rune(n.Text)
		for i := 0; i < len(rs); {
			j := i + 1
			switch {
			case isWordRune(rs[i]):
				for j < len(rs) && isWordRune(rs[j]) {
					j++
				}
			case unicode.IsSpace(rs[i]):
				for j < len(rs) && unicode.IsSpace(rs[j]) {
					j++
				}
			}
			s := string(rs[i:j])
			out = append(out, token{key: s + suffix, node: &Node{Type: TypeText, Text: s, Marks: n.Marks}, units: j - i})
			i = j
		}
	}
	return out
}

func keysOf(ts []token) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.key
	}
	return out
}

// runsOf joins tokens into inline nodes, merging neighbouring text tokens
// that have the same marks.
func runsOf(ts []token) []*Node {
	var out []*Node
	for _, t := range ts {
		if last := len(out) - 1; last >= 0 && t.node.Type == TypeText && out[last].Type == TypeText &&
			marksEqual(out[last].Marks, t.node.Marks) {
			out[last] = &Node{Type: TypeText, Text: out[last].Text + t.node.Text, Marks: t.node.Marks}
			continue
		}
		c := *t.node
		out = append(out, &c)
	}
	return out
}

// gap is a stretch between two paired tokens: was[wlo:whi] became now[nlo:nhi].
type gap struct{ wlo, whi, nlo, nhi int }

// gaps returns the stretches where was and now differ.
func gaps(was, now []token) []gap {
	var out []gap
	pi, pj := 0, 0
	for _, p := range append(lcs(keysOf(was), keysOf(now)), [2]int{len(was), len(now)}) {
		if p[0] > pi || p[1] > pj {
			out = append(out, gap{pi, p[0], pj, p[1]})
		}
		pi, pj = p[0]+1, p[1]+1
	}
	return out
}

// WordDiff compares two lists of inline nodes word by word and returns the
// segments that turn was into now: "=" keeps, "-" removes, "+" adds. Within a
// gap the removed words come before the added (books-edits.md, "Word diff").
func WordDiff(was, now []*Node) []Segment {
	w, n := tokens(was), tokens(now)
	var out []Segment
	emit := func(op string, ts []token) {
		if len(ts) == 0 {
			return
		}
		out = append(out, Segment{Op: op, Runs: runsOf(ts)})
	}
	pj := 0
	for _, g := range gaps(w, n) {
		emit("=", n[pj:g.nlo])
		emit("-", w[g.wlo:g.whi])
		emit("+", n[g.nlo:g.nhi])
		pj = g.nhi
	}
	emit("=", n[pj:])
	return out
}

// span is a range of units in the old runs: [lo, hi); empty for an insertion.
type span struct{ lo, hi int }

func unitOffsets(ts []token) []int {
	off := make([]int, len(ts)+1)
	for i, t := range ts {
		off[i+1] = off[i] + t.units
	}
	return off
}

func spansOf(gs []gap, off []int) []span {
	var out []span
	for _, g := range gs {
		out = append(out, span{off[g.wlo], off[g.whi]})
	}
	return out
}

// changedSpans returns the unit ranges of was that now changes; an insertion
// is an empty span. A unit is a rune of text or one non-text inline node.
func changedSpans(was, now []*Node) []span {
	w := tokens(was)
	return spansOf(gaps(w, tokens(now)), unitOffsets(w))
}

// overlaps reports whether two changes touch the same words: their ranges
// share a unit, or an insertion lies within (or at an end of) the other.
func overlaps(a, b span) bool {
	if a.lo < b.hi && b.lo < a.hi {
		return true
	}
	if a.lo == a.hi {
		return b.lo <= a.lo && a.lo <= b.hi
	}
	if b.lo == b.hi {
		return a.lo <= b.lo && b.lo <= a.hi
	}
	return false
}

// mergeRuns applies both mine's and theirs' changes to was when they change
// different words, and returns the result; false when any two overlap
// (books-edits.md, "Word diff").
func mergeRuns(was, mine, theirs []*Node) ([]*Node, bool) {
	w := tokens(was)
	off := unitOffsets(w)
	mt, tt := tokens(mine), tokens(theirs)
	mg, tg := gaps(w, mt), gaps(w, tt)
	for _, a := range spansOf(mg, off) {
		for _, b := range spansOf(tg, off) {
			if overlaps(a, b) {
				return nil, false
			}
		}
	}
	type side struct {
		g    gap
		toks []token
	}
	var all []side
	for _, g := range mg {
		all = append(all, side{g, mt[g.nlo:g.nhi]})
	}
	for _, g := range tg {
		all = append(all, side{g, tt[g.nlo:g.nhi]})
	}
	slices.SortFunc(all, func(a, b side) int { return a.g.wlo - b.g.wlo })
	var out []token
	pos := 0
	for _, s := range all {
		out = append(out, w[pos:s.g.wlo]...)
		out = append(out, s.toks...)
		pos = s.g.whi
	}
	out = append(out, w[pos:]...)
	return runsOf(out), true
}
