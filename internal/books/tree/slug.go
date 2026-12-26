package tree

import (
	"strconv"
	"strings"
	"unicode"
)

// Slug is github-slugger 2.0.0's BananaSlug.slug. seen holds the occurrences
// of every slug handed out so far by one document.
//
// One difference is left: github-slugger's character class predates Unicode
// 14, so it drops letters, marks and digits added since (such as
// U+0870–U+0887), and Slug keeps them.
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
				unicode.In(c, unicode.Mn, unicode.Mc, unicode.Me, unicode.Nd, unicode.Nl, unicode.Pc),
				unicode.Is(unicode.Other_Alphabetic, c): // circled and squared letters, such as Ⓐ and 🅰
				b.WriteRune(c)
			}
		}
	}
	return b.String()
}

// finalSigma reports whether the Σ at rs[i] ends a word: a cased letter
// before it and none after, skipping case-ignorable marks (Unicode's
// Final_Sigma, as JS toLowerCase applies it).
func finalSigma(rs []rune, i int) bool {
	before := false
	for j := i - 1; j >= 0; j-- {
		if isIgnorable(rs[j]) {
			continue
		}
		before = isCased(rs[j])
		break
	}
	if !before {
		return false
	}
	for j := i + 1; j < len(rs); j++ {
		if isIgnorable(rs[j]) {
			continue
		}
		return !isCased(rs[j])
	}
	return true
}

// isCased is Unicode's Cased property: 日 is a letter but has no case.
func isCased(r rune) bool {
	return unicode.In(r, unicode.Lu, unicode.Ll, unicode.Lt, unicode.Other_Lowercase, unicode.Other_Uppercase)
}

// isIgnorable is Unicode's Case_Ignorable property: Mn, Me, Cf, Lm, Sk and
// Word_Break's MidLetter, MidNumLet and Single_Quote.
func isIgnorable(r rune) bool {
	return unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf, unicode.Lm, unicode.Sk) ||
		strings.ContainsRune("'.:·\u0387՟״‘’․‧︓﹒﹕＇．：", r)
}

// HeadingText is the text of a heading's inline content: the text nodes'
// text, whatever their marks. hard_break, inline_html, footnote_ref and
// title_link give "", and so do nil nodes.
func HeadingText(n *Node) string {
	var b strings.Builder
	var walk func(*Node)
	walk = func(n *Node) {
		if n == nil {
			return
		}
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
// duplicates across the whole page, in document order, at any depth. It
// skips nil content entries, which Validate reports.
func HeadingSlugs(p *Page) map[string]string {
	out := map[string]string{}
	seen := map[string]int{}
	var walk func(*Node)
	walk = func(n *Node) {
		if n == nil {
			return
		}
		if n.Type == TypeHeading {
			out[n.ID()] = Slug(HeadingText(n), seen)
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	if p != nil {
		walk(p.Doc)
	}
	return out
}
