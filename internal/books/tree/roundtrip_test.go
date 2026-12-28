package tree

import (
	"sort"
	"strings"
	"testing"
)

func TestNormalizeMarkdown(t *testing.T) {
	const page = "usage/a.md"
	tests := []struct {
		rule         string
		a, b         string // normalise equal
		miss1, miss2 string // normalise different
	}{
		{"1 emphasis", "*em* and **s** and ~~d~~", "_em_ and __s__ and ~d~", "*em*", "*en*"},
		{"1 nested", "**[x](u)**", "[**x**](u)", "**[x](u)**", "**[y](u)**"},
		{"2 bullets", "- a\n+ b", "*   a\n* b", "- a", "- b"},
		{"2 ordered", "1) x\n2.   y", "1. x\n2. y", "1) x", "1) z"},
		{"2 task box", "- [X] t", "* [x] t", "- [x] t", "- [ ] t"},
		{"3 tables", "| a | b |\n|:--|--:|\n| 1 | 2 |", "|a|b|\n|:-|-:|\n|1|2|", "| a | b |\n|---|---|\n| x | 2 |", "| a | b |\n|---|---|\n| y | 2 |"},
		{"3 table emphasis", "| *a* |\n|---|\n| 1 |", "| _a_ |\n| --- |\n| 1 |", "| a |\n|---|\n| 1 |", "| b |\n|---|\n| 1 |"},
		{"4 self links", "[x](a.md#h)", "[x](#h)", "[x](a.md#h)", "[x](b.md#h)"},
		{"5 line endings", "\uFEFFa\r\nb\r\n", "a\nb\n", "a\nb", "a b"},
		{"6 escapes", `a \* b\`, "a * b", `a \* b`, "a b"},
		{"6 references", "a &lt; b &#x3C; &amp;", "a < b < &", "a &lt; b", "a > b"},
		{"7 fences", ":::::note\nx\n:::::", ":::note\nx\n:::", ":::note", "::note"},
		{"8 whitespace", "  a b  \n   c  ", "a b\nc", "a b", "ab"},
		{"10 code spans", "`` a `` and ````x```` and ```` `b` ````", "`a` and `x` and `` `b` ``", "`a`", "`b`"},
		{"10 code span runs", "`` a`b ``", "``a`b``", "`` a`b ``", "`` a`c ``"},
		{"9 blank lines", "a\n\n\n\nb\n", "a\nb", "a\nb", "ab"},
	}
	for _, tt := range tests {
		t.Run(tt.rule, func(t *testing.T) {
			if a, b := NormalizeMarkdown(page, tt.a), NormalizeMarkdown(page, tt.b); a != b {
				t.Errorf("normalise(%q) = %q, normalise(%q) = %q; want equal", tt.a, a, tt.b, b)
			}
			if a, b := NormalizeMarkdown(page, tt.miss1), NormalizeMarkdown(page, tt.miss2); a == b {
				t.Errorf("normalise(%q) = normalise(%q) = %q; want different", tt.miss1, tt.miss2, a)
			}
		})
	}
}

// codes returns the sorted problem codes.
func codes(probs []Problem) []string {
	var out []string
	for _, p := range probs {
		out = append(out, p.Code)
	}
	sort.Strings(out)
	return out
}

func roundTripOf(t *testing.T, src string, mutate func(p *Page)) []Problem {
	t.Helper()
	p, _ := FromMarkdown("help", src, &Counter{}, nil)
	if mutate != nil {
		mutate(p)
	}
	pages := Pages{p.ID: p}
	paths := PagePaths{p.ID: "p.md"}
	return RoundTrip(src, p, PagesResolver(pages, paths), MarkdownOptions{Links: RelativeLinks(p, pages, paths)})
}

func has(probs []Problem, code string) bool {
	for _, p := range probs {
		if p.Code == code {
			return true
		}
	}
	return false
}

func TestRoundTripReportsEachKind(t *testing.T) {
	t.Run("clean page", func(t *testing.T) {
		src := "---\ntitle: T\n---\n\n# T\n\nhello *world* and [t](b.md \"x\")\n\n* a\n* b\n"
		if got := roundTripOf(t, src, nil); len(got) != 0 {
			t.Errorf("problems = %+v, want none", got)
		}
	})
	t.Run("setext heading is a decision", func(t *testing.T) {
		got := roundTripOf(t, "T\n=\n\ntext\n", nil)
		if c := codes(got); len(c) != 1 || c[0] != "round-trip-text" {
			t.Fatalf("codes = %v, want [round-trip-text]", c)
		}
		if got[0].Level != "decision" || got[0].Page == "" || !strings.Contains(got[0].Message, "line 1") {
			t.Errorf("problem = %+v", got[0])
		}
	})
	t.Run("multi-line setext heading is a decision", func(t *testing.T) {
		src := "Hi\nthere\n===\n\ntext\n"
		got := roundTripOf(t, src, nil)
		if c := codes(got); len(c) != 1 || c[0] != "round-trip-text" || got[0].Level != "decision" {
			t.Fatalf("problems = %+v, want one round-trip-text decision", got)
		}
		p, _ := FromMarkdown("help", src, &Counter{}, nil)
		if p.Title != "Hi there" || p.Doc.Content[0].Content[0].Text != "Hi there" {
			t.Errorf("title %q, heading text %q, want Hi there", p.Title, p.Doc.Content[0].Content[0].Text)
		}
	})
	t.Run("setext heading with a hard break is a decision", func(t *testing.T) {
		for _, src := range []string{"Hi\\\nthere\n===\n\ntext\n", "Hi  \nthere\n---\n\ntext\n"} {
			got := roundTripOf(t, src, nil)
			if c := codes(got); len(c) != 1 || c[0] != "round-trip-text" || got[0].Level != "decision" {
				t.Fatalf("%q: problems = %+v, want one round-trip-text decision", src, got)
			}
			p, _ := FromMarkdown("help", src, &Counter{}, nil)
			if h := p.Doc.Content[0]; len(h.Content) != 1 || h.Content[0].Text != "Hi there" {
				t.Errorf("%q: heading reads as %s, want the text Hi there", src, mustJSON(t, h))
			}
		}
	})
	t.Run("a tree that drops a link title", func(t *testing.T) {
		got := roundTripOf(t, "# T\n\n[x](https://e.com \"t\")\n", func(p *Page) {
			for _, para := range p.Doc.Content {
				for _, n := range para.Content {
					for _, m := range n.Marks {
						m.Attrs["title"] = nil
					}
				}
			}
		})
		if c := codes(got); len(c) != 1 || c[0] != "round-trip-text" {
			t.Errorf("codes = %v, want [round-trip-text]", c)
		}
	})
	t.Run("a tree the writer can't express", func(t *testing.T) {
		got := roundTripOf(t, "# T\n\n```go\nx\n```\n", func(p *Page) {
			p.Doc.Content[1].Attrs["language"] = "go x"
		})
		if !has(got, "round-trip-text") || !has(got, "round-trip-tree") {
			t.Errorf("codes = %v, want round-trip-text and round-trip-tree", codes(got))
		}
		for _, p := range got {
			if p.Code == "round-trip-tree" && p.Level != "error" {
				t.Errorf("level = %s, want error", p.Level)
			}
		}
	})
	t.Run("a block that can't be tagged", func(t *testing.T) {
		got := roundTripOf(t, "# T\n\ntext\n", func(p *Page) {
			delete(p.Doc.Content[1].Attrs, "id")
		})
		if !has(got, "round-trip-ids") {
			t.Errorf("codes = %v, want round-trip-ids", codes(got))
		}
	})
}
