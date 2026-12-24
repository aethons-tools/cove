package tree

import (
	"strconv"
	"strings"
	"unicode"
)

// Slug is github-slugger 2.0.0's BananaSlug.slug. seen holds the occurrences
// of every slug handed out so far by one document.
func Slug(text string, seen map[string]int) string {
	base := slugBase(text)
	s := base
	for {
		if _, dup := seen[s]; !dup {
			break
		}
		seen[base]++
		s = base + "-" + strconv.Itoa(seen[base])
	}
	seen[s] = 0
	return s
}

// slugBase lowercases like JS toLowerCase, drops what github-slugger drops
// and turns spaces into hyphens.
func slugBase(text string) string {
	rs := []rune(text)
	var b strings.Builder
	for i, r := range rs {
		var low string
		switch {
		case r == 'İ':
			low = "i̇"
		case r == 'Σ':
			low = "σ"
			if finalSigma(rs, i) {
				low = "ς"
			}
		default:
			low = string(unicode.ToLower(r))
		}
		for _, c := range low {
			switch {
			case c == ' ':
				b.WriteByte('-')
			case c == '-', unicode.IsLetter(c),
				unicode.In(c, unicode.Mn, unicode.Mc, unicode.Me, unicode.Nd, unicode.Nl, unicode.Pc):
				b.WriteRune(c)
			}
		}
	}
	return b.String()
}

// finalSigma reports whether the Σ at rs[i] ends a word: a cased letter
// before it and none after, skipping case-ignorable marks.
func finalSigma(rs []rune, i int) bool {
	before := false
	for j := i - 1; j >= 0; j-- {
		if isIgnorable(rs[j]) {
			continue
		}
		before = unicode.IsLetter(rs[j])
		break
	}
	if !before {
		return false
	}
	for j := i + 1; j < len(rs); j++ {
		if isIgnorable(rs[j]) {
			continue
		}
		return !unicode.IsLetter(rs[j])
	}
	return true
}

func isIgnorable(r rune) bool {
	return unicode.In(r, unicode.Mn, unicode.Me, unicode.Lm, unicode.Sk) || r == '\'' || r == '.' || r == ':' || r == '·' || r == '’'
}

// HeadingText is the text of a heading's inline content: the text nodes'
// text, whatever their marks. hard_break, inline_html, footnote_ref and
// title_link give "".
func HeadingText(n *Node) string {
	var b strings.Builder
	var walk func(*Node)
	walk = func(n *Node) {
		if n.Type == TypeText {
			b.WriteString(n.Text)
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

// HeadingSlugs maps each heading's node id to its slug. One seen map counts
// duplicates across the whole page, in document order, at any depth.
func HeadingSlugs(p *Page) map[string]string {
	out := map[string]string{}
	seen := map[string]int{}
	var walk func(*Node)
	walk = func(n *Node) {
		if n.Type == TypeHeading {
			out[n.ID()] = Slug(HeadingText(n), seen)
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	if p != nil && p.Doc != nil {
		walk(p.Doc)
	}
	return out
}
