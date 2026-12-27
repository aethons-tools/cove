package anchors

import (
	"io/fs"
	"path"
	"reflect"
	"strings"
	"testing"
)

// inlineText returns the concatenated values of text inlines.
func inlineText(in []*InlineNode) string {
	var sb strings.Builder
	for _, n := range in {
		sb.WriteString(n.Value)
		sb.WriteString(inlineText(n.Children))
	}
	return sb.String()
}

func TestParseSyntax(t *testing.T) {
	eq := func(t *testing.T, what string, got, want any) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %#v, want %#v", what, got, want)
		}
	}
	first := func(t *testing.T, s *Syntax) *Block {
		t.Helper()
		if len(s.Blocks) == 0 {
			t.Fatal("no blocks")
		}
		return s.Blocks[0]
	}
	yes := true
	no := false
	tests := []struct {
		name, src string
		check     func(t *testing.T, s *Syntax)
	}{
		{"atx", "### Hi ###\n", func(t *testing.T, s *Syntax) {
			b := first(t, s)
			eq(t, "kind", b.Kind, "heading")
			eq(t, "level", b.Level, 3)
			eq(t, "text", inlineText(b.Inlines), "Hi")
		}},
		{"setext 1", "Hi\n===\n", func(t *testing.T, s *Syntax) {
			eq(t, "level", first(t, s).Level, 1)
		}},
		{"setext 2", "Hi\nthere\n---\n", func(t *testing.T, s *Syntax) {
			b := first(t, s)
			eq(t, "kind", b.Kind, "heading")
			eq(t, "level", b.Level, 2)
		}},
		{"fence info", "```yaml title\na: 1\n\nb: 2\n```\n", func(t *testing.T, s *Syntax) {
			b := first(t, s)
			eq(t, "kind", b.Kind, "code")
			eq(t, "fenced", b.Fenced, true)
			eq(t, "info", b.Info, "yaml title")
			eq(t, "text", b.Text, "a: 1\n\nb: 2")
		}},
		{"fence indented in an item", "* a\n\n  ```go\n  x := 1\n    y\n  ```\n", func(t *testing.T, s *Syntax) {
			code := first(t, s).Children[0].Children[1]
			eq(t, "kind", code.Kind, "code")
			eq(t, "info", code.Info, "go")
			eq(t, "text", code.Text, "x := 1\n  y")
		}},
		{"indented code", "    a\n\n    b\n\n", func(t *testing.T, s *Syntax) {
			b := first(t, s)
			eq(t, "fenced", b.Fenced, false)
			eq(t, "info", b.Info, "")
			eq(t, "text", b.Text, "a\n\nb")
		}},
		{"html", "<div>\nx\n</div>\n", func(t *testing.T, s *Syntax) {
			b := first(t, s)
			eq(t, "kind", b.Kind, "html")
			eq(t, "text", b.Text, "<div>\nx\n</div>")
		}},
		{"thematic break and quote", "> a\n\n---\n", func(t *testing.T, s *Syntax) {
			eq(t, "kinds", []string{s.Blocks[0].Kind, s.Blocks[1].Kind}, []string{"blockquote", "thematicBreak"})
			eq(t, "child", s.Blocks[0].Children[0].Kind, "paragraph")
		}},
		{"ordered", "3. a\n4. b\n", func(t *testing.T, s *Syntax) {
			b := first(t, s)
			eq(t, "kind", b.Kind, "list")
			eq(t, "ordered", b.Ordered, true)
			eq(t, "start", b.ListStart, 3)
			eq(t, "items", len(b.Children), 2)
			eq(t, "item kind", b.Children[0].Kind, "listItem")
		}},
		{"bullet", "* a\n", func(t *testing.T, s *Syntax) {
			b := first(t, s)
			eq(t, "ordered", b.Ordered, false)
			eq(t, "start", b.ListStart, 1)
		}},
		{"loose between items", "* a\n\n* b\n", func(t *testing.T, s *Syntax) {
			eq(t, "tight", first(t, s).Tight, false)
		}},
		{"tight", "* a\n* b\n", func(t *testing.T, s *Syntax) {
			eq(t, "tight", first(t, s).Tight, true)
		}},
		{"loose within an item", "* a\n\n  b\n", func(t *testing.T, s *Syntax) {
			eq(t, "tight", first(t, s).Tight, false)
		}},
		{"nested loose list", "* a\n  * b\n\n  * c\n* d\n", func(t *testing.T, s *Syntax) {
			b := first(t, s)
			eq(t, "outer tight", b.Tight, true)
			eq(t, "inner tight", b.Children[0].Children[1].Tight, false)
		}},
		{"nested tight list in a loose one", "* a\n  * b\n  * c\n\n* d\n", func(t *testing.T, s *Syntax) {
			b := first(t, s)
			eq(t, "outer tight", b.Tight, false)
			eq(t, "inner tight", b.Children[0].Children[1].Tight, true)
		}},
		{"task items", "* [x] done\n* [ ] todo\n* [X] big\n* plain\n", func(t *testing.T, s *Syntax) {
			items := first(t, s).Children
			eq(t, "x", items[0].Checked, &yes)
			eq(t, "space", items[1].Checked, &no)
			eq(t, "X", items[2].Checked, &yes)
			if items[3].Checked != nil {
				t.Errorf("plain item Checked = %v", *items[3].Checked)
			}
			eq(t, "text", inlineText(items[0].Children[0].Inlines), "done")
			eq(t, "item kind", items[0].Children[0].Kind, "paragraph")
		}},
		{"table", "| a | b |\n|:--|--:|\n| c |\n", func(t *testing.T, s *Syntax) {
			b := first(t, s)
			eq(t, "kind", b.Kind, "table")
			eq(t, "align", b.Align, []string{"left", "right"})
			eq(t, "rows", len(b.Rows), 2)
			eq(t, "header cells", len(b.Rows[0]), 2)
			eq(t, "second row cells", len(b.Rows[1]), 1)
			eq(t, "cell text", inlineText(b.Rows[1][0]), "c")
			eq(t, "cells", len(b.Cells), 3)
			eq(t, "delimiter", b.Cells[1], []Span{{11, 14}, {15, 18}})
			eq(t, "header", b.Cells[0], []Span{{2, 3}, {6, 7}})
		}},
		{"table alignments", "|a|b|c|d|\n|-|:-:|:-|-:|\n", func(t *testing.T, s *Syntax) {
			eq(t, "align", first(t, s).Align, []string{"", "center", "left", "right"})
		}},
		{"deflist", "Term\n: Desc\n", func(t *testing.T, s *Syntax) {
			b := first(t, s)
			eq(t, "kind", b.Kind, "defList")
			eq(t, "children", len(b.Children), 2)
			eq(t, "term", b.Children[0].Kind, "defListTerm")
			eq(t, "term text", inlineText(b.Children[0].Inlines), "Term")
			eq(t, "desc", b.Children[1].Kind, "defListDescription")
			eq(t, "desc child", b.Children[1].Children[0].Kind, "paragraph")
		}},
		{"container directive", ":::note[Hi]{#n9}\nBody\n:::\n", func(t *testing.T, s *Syntax) {
			b := first(t, s)
			eq(t, "kind", b.Kind, "containerDirective")
			eq(t, "name", b.Name, "note")
			eq(t, "attrs", b.Attrs, map[string]string{"id": "n9"})
			eq(t, "has label", b.HasLabel, true)
			eq(t, "label", inlineText(b.DirLabel), "Hi")
			eq(t, "children", len(b.Children), 1)
			eq(t, "text", inlineText(b.Children[0].Inlines), "Body")
		}},
		{"container directive without label", ":::internal\nBody\n:::\n", func(t *testing.T, s *Syntax) {
			b := first(t, s)
			eq(t, "has label", b.HasLabel, false)
			eq(t, "label", len(b.DirLabel), 0)
			eq(t, "children", len(b.Children), 1)
		}},
		{"leaf directive", "::youtube[Video]{#v}\n", func(t *testing.T, s *Syntax) {
			b := first(t, s)
			eq(t, "kind", b.Kind, "leafDirective")
			eq(t, "name", b.Name, "youtube")
			eq(t, "has label", b.HasLabel, true)
			eq(t, "label", inlineText(b.DirLabel), "Video")
		}},
		{"reference link", "[a][r]\n\n[r]: /u \"T\"\n", func(t *testing.T, s *Syntax) {
			eq(t, "blocks", len(s.Blocks), 1)
			b := first(t, s)
			eq(t, "kind", b.Kind, "paragraph")
			l := b.Inlines[0]
			eq(t, "link kind", l.Kind, "link")
			eq(t, "url", l.URL, "/u")
			eq(t, "title", l.Title, "T")
			eq(t, "label", inlineText(l.Children), "a")
			eq(t, "defs", s.Defs, 1)
		}},
		{"image", "![alt *x*](a.png \"T\")\n", func(t *testing.T, s *Syntax) {
			im := first(t, s).Inlines[0]
			eq(t, "kind", im.Kind, "image")
			eq(t, "url", im.URL, "a.png")
			eq(t, "title", im.Title, "T")
			eq(t, "alt", im.Value, "alt x")
		}},
		{"directive without label", "host:443\n", func(t *testing.T, s *Syntax) {
			in := first(t, s).Inlines
			var d *InlineNode
			for _, n := range in {
				if n.Kind == "textDirective" {
					d = n
				}
			}
			if d == nil {
				t.Fatalf("no textDirective in %#v", in)
			}
			eq(t, "name", d.Name, "443")
			eq(t, "has label", d.HasLabel, false)
		}},
		{"directive with label", ":c[x]\n", func(t *testing.T, s *Syntax) {
			d := first(t, s).Inlines[0]
			eq(t, "kind", d.Kind, "textDirective")
			eq(t, "name", d.Name, "c")
			eq(t, "has label", d.HasLabel, true)
			eq(t, "label", inlineText(d.Children), "x")
		}},
		{"front matter", "---\nsummary: x\nowns:\n  - a\n  - b\n---\n# T\n", func(t *testing.T, s *Syntax) {
			eq(t, "front", s.Front, []FrontField{{"summary", "x"}, {"owns", "- a\n- b"}})
			eq(t, "blocks", len(s.Blocks), 1)
			eq(t, "kind", first(t, s).Kind, "heading")
		}},
		{"no front matter", "# T\n", func(t *testing.T, s *Syntax) {
			if s.Front != nil {
				t.Errorf("Front = %#v, want nil", s.Front)
			}
		}},
		{"soft break", "a\nb\n", func(t *testing.T, s *Syntax) {
			in := first(t, s).Inlines
			eq(t, "inlines", len(in), 1)
			eq(t, "kind", in[0].Kind, "text")
			eq(t, "value", in[0].Value, "a\nb")
		}},
		{"emphasis and code", "a *b* **c** ~~d~~ `e` <x>\\\nf  \ng\n", func(t *testing.T, s *Syntax) {
			var kinds []string
			for _, n := range first(t, s).Inlines {
				kinds = append(kinds, n.Kind)
			}
			eq(t, "kinds", kinds, []string{"text", "emphasis", "text", "strong", "text", "delete", "text", "inlineCode", "text", "html", "break", "text", "break", "text"})
		}},
		{"footnotes", "x[^1].\n\n[^1]: Note.\n", func(t *testing.T, s *Syntax) {
			eq(t, "blocks", len(s.Blocks), 2)
			p, f := s.Blocks[0], s.Blocks[1]
			eq(t, "paragraph", p.Kind, "paragraph")
			eq(t, "ref kind", p.Inlines[1].Kind, "footnoteReference")
			eq(t, "ref label", p.Inlines[1].Label, "1")
			eq(t, "def kind", f.Kind, "footnoteDefinition")
			eq(t, "def label", f.Label, "1")
			eq(t, "def inlines", len(f.Inlines), 1)
			eq(t, "def text", f.Inlines[0].Value, "Note.")
		}},
		{"footnote definition alone", "[^2]: Note.\n", func(t *testing.T, s *Syntax) {
			b := first(t, s)
			eq(t, "kind", b.Kind, "footnoteDefinition")
			eq(t, "label", b.Label, "2")
			eq(t, "text", inlineText(b.Inlines), "Note.")
		}},
		{"CRLF", "a\r\nb\r\n\r\n# H\r\n", func(t *testing.T, s *Syntax) {
			eq(t, "text", first(t, s).Inlines[0].Value, "a\nb")
			eq(t, "level", s.Blocks[1].Level, 1)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { tt.check(t, ParseSyntax(tt.src)) })
	}
}

// walkBlocks calls fn on each block under blocks, depth first.
func walkBlocks(blocks []*Block, fn func(*Block)) {
	for _, b := range blocks {
		fn(b)
		walkBlocks(b.Children, fn)
	}
}

// coveBookPages returns the pages of the snapshot of cove's books (the tree
// package's copy, whose pages have no protophor anchors): its .md files under
// metafore/books/ except nav.md and changes.md, by path.
func coveBookPages(t *testing.T) map[string]string {
	t.Helper()
	fsys := tarFS(t, "../tree/testdata/cove-metafore.tar.gz")
	pages := map[string]string{}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".md") || !strings.Contains(p, "metafore/books/") {
			return err
		}
		if base := path.Base(p); base == "nav.md" || base == "changes.md" {
			return nil
		}
		b, err := fs.ReadFile(fsys, p)
		pages[p] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return pages
}

func TestParseSyntaxCoversCovesBooks(t *testing.T) {
	pages := coveBookPages(t)
	if len(pages) != 195 {
		t.Fatalf("%d pages, want 195", len(pages))
	}
	var tables, fenced, tasks, loose int
	for name, raw := range pages {
		src := raw
		s := ParseSyntax(src)

		// Every parseText paragraph, heading and table is in the view once,
		// at the same Start. A label paragraph is a container directive's
		// DirLabel.
		want := map[int]int{}
		labels := 0
		var walk func(n *node)
		walk = func(n *node) {
			for _, c := range n.children {
				switch {
				case c.kind == kindParagraph && c.isLabel:
					labels++
				case c.kind == kindParagraph || c.kind == kindHeading || c.kind == kindTable:
					want[c.start]++
				}
				walk(c)
			}
		}
		walk(parseText(src).root)
		got := map[int]int{}
		haveLabels := 0
		walkBlocks(s.Blocks, func(b *Block) {
			if b.Kind == "" {
				t.Errorf("%s: block at %d has no Kind", name, b.Start)
			}
			switch b.Kind {
			case "paragraph", "heading", "table", "defListTerm", "footnoteDefinition":
				got[b.Start]++
			case "containerDirective":
				if b.HasLabel {
					haveLabels++
				}
			}
			switch {
			case b.Kind == "table":
				tables++
			case b.Kind == "code" && b.Fenced:
				fenced++
			case b.Kind == "listItem" && b.Checked != nil:
				tasks++
			case b.Kind == "list" && !b.Tight:
				loose++
			}
		})
		if !reflect.DeepEqual(got, want) || haveLabels != labels {
			t.Errorf("%s: the view's text blocks %v (labels %d) differ from parseText's %v (labels %d)", name, got, haveLabels, want, labels)
		}
	}
	for _, c := range []struct {
		what      string
		got, want int
	}{{"tables", tables, 166}, {"fenced code blocks", fenced, 172}, {"task items", tasks, 98}, {"loose lists", loose, 9}} {
		if c.got != c.want {
			t.Errorf("%s: %d, want %d", c.what, c.got, c.want)
		}
	}
}
