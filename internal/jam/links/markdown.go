package links

import (
	"regexp"
	"sort"
	"strings"
)

// span is the byte range [start, end) of a text.
type span struct{ start, end int }

func (s span) overlaps(o span) bool { return s.start < o.end && o.start < s.end }

// codeSpan is an inline code span: outer holds its backticks, inner the
// content a reference must match whole.
type codeSpan struct{ outer, inner span }

// markup is what of a markdown text can't take a link: its fenced code
// blocks, existing links, autolinks and bare URLs (blocked), and its inline
// code spans outside them (code), which a link wraps whole.
type markup struct {
	blocked []span
	code    []codeSpan
}

// bareURL is a URL markdown renderers link by themselves.
var bareURL = regexp.MustCompile(`(?i)\b(?:https?://|www\.)[^\s<>]+`)

// autolink is <scheme:…>.
var autolink = regexp.MustCompile(`<[A-Za-z][A-Za-z0-9+.-]{1,31}:[^\s<>]*>`)

// scan reads text's markup.
func scan(text string) markup {
	var m markup
	from := 0
	for _, f := range fences(text) {
		m.inline(text, span{from, f.start})
		m.blocked = append(m.blocked, f)
		from = f.end
	}
	m.inline(text, span{from, len(text)})
	return m
}

// fences are text's fenced code blocks, each from its opening line to the
// end of its closing line (or of text, when it never closes).
func fences(text string) []span {
	var out []span
	open, char, n := -1, byte(0), 0
	for at := 0; at < len(text); {
		end := strings.IndexByte(text[at:], '\n')
		if end < 0 {
			end = len(text)
		} else {
			end += at + 1
		}
		line := strings.TrimRight(text[at:end], "\r\n")
		trimmed := strings.TrimLeft(line, " ")
		if len(line)-len(trimmed) <= 3 && trimmed != "" {
			c := trimmed[0]
			run := len(trimmed) - len(strings.TrimLeft(trimmed, string(c)))
			switch {
			case open < 0 && (c == '`' || c == '~') && run >= 3 && (c == '~' || !strings.Contains(trimmed[run:], "`")):
				open, char, n = at, c, run
			case open >= 0 && c == char && run >= n && strings.TrimSpace(trimmed[run:]) == "":
				out = append(out, span{open, end})
				open = -1
			}
		}
		at = end
	}
	if open >= 0 {
		out = append(out, span{open, len(text)})
	}
	return out
}

// inline reads the code spans, links, autolinks and bare URLs in seg.
func (m *markup) inline(text string, seg span) {
	s := text[seg.start:seg.end]
	var code []codeSpan
	for i := 0; i < len(s); {
		switch s[i] {
		case '\\':
			i += 2
			continue
		case '`':
			n := run(s, i, '`')
			if j := closingRun(s, i+n, n); j >= 0 {
				in := span{i + n, j}
				if c := s[in.start:in.end]; len(c) >= 2 && c[0] == ' ' && c[len(c)-1] == ' ' && strings.TrimSpace(c) != "" {
					in = span{in.start + 1, in.end - 1}
				}
				code = append(code, codeSpan{span{i, j + n}, in})
				i = j + n
				continue
			}
			i += n
			continue
		}
		i++
	}
	var blocked []span
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] != '[' || inCode(code, i) {
			continue
		}
		if end := linkEnd(s, i, code); end > 0 {
			blocked = append(blocked, span{i, end})
			i = end - 1
		}
	}
	for _, re := range []*regexp.Regexp{autolink, bareURL} {
		for _, loc := range re.FindAllStringIndex(s, -1) {
			if !inCode(code, loc[0]) {
				blocked = append(blocked, span{loc[0], loc[1]})
			}
		}
	}
	for _, b := range blocked {
		m.blocked = append(m.blocked, span{seg.start + b.start, seg.start + b.end})
	}
	for _, c := range code {
		if !overlapsAny(blocked, c.outer) {
			m.code = append(m.code, codeSpan{span{seg.start + c.outer.start, seg.start + c.outer.end}, span{seg.start + c.inner.start, seg.start + c.inner.end}})
		}
	}
}

// run is the length of the run of c at s[i].
func run(s string, i int, c byte) int {
	n := 0
	for i+n < len(s) && s[i+n] == c {
		n++
	}
	return n
}

// closingRun is where the next run of exactly n backticks from i starts
// (-1: none).
func closingRun(s string, i, n int) int {
	for i < len(s) {
		if s[i] != '`' {
			i++
			continue
		}
		r := run(s, i, '`')
		if r == n {
			return i
		}
		i += r
	}
	return -1
}

func inCode(code []codeSpan, i int) bool {
	for _, c := range code {
		if i >= c.outer.start && i < c.outer.end {
			return true
		}
	}
	return false
}

// linkEnd is the end of the link (or image) whose text opens at s[i]:
// [text](destination) or [text][label]; 0 when none opens there.
func linkEnd(s string, i int, code []codeSpan) int {
	depth := 0
	j := i
	for ; j < len(s); j++ {
		if inCode(code, j) {
			continue
		}
		switch s[j] {
		case '\\':
			j++
			continue
		case '[':
			depth++
			continue
		case ']':
			depth--
		}
		if depth == 0 {
			break
		}
	}
	if j+1 >= len(s) {
		return 0
	}
	open, closer := s[j+1], byte(0)
	switch open {
	case '(':
		closer = ')'
	case '[':
		closer = ']'
	default:
		return 0
	}
	depth = 0
	for k := j + 1; k < len(s); k++ {
		switch s[k] {
		case '\\':
			k++
		case open:
			depth++
		case closer:
			if depth--; depth == 0 {
				return k + 1
			}
		case '\n':
			if k+1 < len(s) && s[k+1] == '\n' { // a blank line ends it
				return 0
			}
		}
	}
	return 0
}

func overlapsAny(spans []span, s span) bool {
	for _, b := range spans {
		if b.overlaps(s) {
			return true
		}
	}
	return false
}

// place is where a reference sits in the text: at its key (ref), wrapped at
// wrap (the key, or the whole code span holding it).
type place struct {
	ref  Ref
	wrap span
}

// placed checks refs against text and its markup and returns the ones a
// link can wrap, in text order: the text between a reference's offsets is
// its key, as written, outside fenced code and existing links, not part of a
// longer word, and in a code span only as the span's whole content. Of two
// that overlap, the first is kept.
func placed(text string, refs []Ref) []place {
	m := scan(text)
	var out []place
	for _, r := range refs {
		if r.Start < 0 || r.End > len(text) || r.Start >= r.End || text[r.Start:r.End] != r.Key ||
			strings.ContainsAny(r.Key, "[]\n") {
			continue
		}
		at := span{r.Start, r.End}
		if overlapsAny(m.blocked, at) {
			continue
		}
		wrap, ok := at, true
		for _, c := range m.code {
			if c.outer.overlaps(at) {
				wrap, ok = c.outer, c.inner == at
				break
			}
		}
		if !ok || wrap == at && (wordByte(text, r.Start-1) || wordByte(text, r.End)) {
			continue
		}
		out = append(out, place{r, wrap})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].wrap.start < out[j].wrap.start })
	kept := out[:0]
	for _, p := range out {
		if len(kept) == 0 || kept[len(kept)-1].wrap.end <= p.wrap.start {
			kept = append(kept, p)
		}
	}
	return kept
}

// wordByte reports whether text[i] continues a word, so a key beside it is
// only part of one.
func wordByte(text string, i int) bool {
	if i < 0 || i >= len(text) {
		return false
	}
	c := text[i]
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80 ||
		strings.IndexByte("_-/#@", c) >= 0
}

// wrapLinks wraps each place with its URL (urls[i] for places[i]; "" leaves
// it plain) and returns the text and the links it added.
func wrapLinks(text string, places []place, urls []string) (string, []Link) {
	var b strings.Builder
	var links []Link
	at := 0
	for i, p := range places {
		if urls[i] == "" {
			continue
		}
		b.WriteString(text[at:p.wrap.start])
		b.WriteString("[" + text[p.wrap.start:p.wrap.end] + "](" + urls[i] + ")")
		at = p.wrap.end
		links = append(links, Link{Start: p.ref.Start, End: p.ref.End, WrapStart: p.wrap.start, WrapEnd: p.wrap.end, Kind: p.ref.Kind, Key: p.ref.Key, URL: urls[i]})
	}
	b.WriteString(text[at:])
	return b.String(), links
}
