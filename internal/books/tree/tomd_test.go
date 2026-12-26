package tree

import (
	"encoding/json"
	"testing"
)

// parse reads src as the page b/a/x.md with ids from a fresh counter.
func parse(t *testing.T, src string) *Page {
	t.Helper()
	p, probs := FromMarkdown("b", "a/x.md", src, &Counter{}, nil)
	for _, pr := range probs {
		if pr.Level == "error" {
			t.Fatalf("FromMarkdown(%q): %+v", src, pr)
		}
	}
	return p
}

func pageJSON(t *testing.T, p *Page) string {
	t.Helper()
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestToMarkdown(t *testing.T) {
	tests := []struct{ name, md, tagged string }{
		{"blocks", "# T\n\na\nb\n\nc\n", "# T {#n2}\n\na\nb {#n3}\n\nc {#n4}\n"},
		{"tight list nested", "* a\n* b\n  * c\n  * d\n", "<!-- {#n2} -->\n* {#n3} a {#n4}\n* {#n5} b {#n6}\n  <!-- {#n7} -->\n  * {#n8} c {#n9}\n  * {#na} d {#nb}\n"},
		{"loose list", "* a\n\n* b\n", "<!-- {#n2} -->\n* {#n3} a {#n4}\n\n* {#n5} b {#n6}\n"},
		{"loose item", "* a\n\n  b\n", "<!-- {#n2} -->\n* {#n3} a {#n4}\n\n  b {#n5}\n"},
		{"bullets alternate", "* a\n\n- b\n\n* c\n", "<!-- {#n2} -->\n* {#n3} a {#n4}\n\n<!-- {#n5} -->\n- {#n6} b {#n7}\n\n<!-- {#n8} -->\n* {#n9} c {#na}\n"},
		{"ordered", "3. a\n4. b\n\n1) c\n\n1. d\n", "<!-- {#n2} -->\n3. {#n3} a {#n4}\n4. {#n5} b {#n6}\n\n<!-- {#n7} -->\n1) {#n8} c {#n9}\n\n<!-- {#na} -->\n1. {#nb} d {#nc}\n"},
		{"wide marker", "9. a\n10. b\n    * c\n", "<!-- {#n2} -->\n9. {#n3} a {#n4}\n10. {#n5} b {#n6}\n    <!-- {#n7} -->\n    * {#n8} c {#n9}\n"},
		{"task boxes", "* [x] a\n* [ ] b\n", "<!-- {#n2} -->\n* [x] {#n3} a {#n4}\n* [ ] {#n5} b {#n6}\n"},
		{"item with code", "* a\n  ```go\n  x\n  ```\n* b\n", "<!-- {#n2} -->\n* {#n3} a {#n4}\n  ```go {#n5}\n  x\n  ```\n* {#n6} b {#n7}\n"},
		{"item starting with code", "* ```\n  x\n  ```\n  a\n", "<!-- {#n2} -->\n* {#n3}\n  ``` {#n4}\n  x\n  ```\n  a {#n5}\n"},
		{"item with a list after a paragraph", "* a\n  * b\n", "<!-- {#n2} -->\n* {#n3} a {#n4}\n  <!-- {#n5} -->\n  * {#n6} b {#n7}\n"},
		{"blockquote", "> a\n>\n> b\n>\n> * c\n", "> {#n2} a {#n3}\n>\n> b {#n4}\n>\n> <!-- {#n5} -->\n> * {#n6} c {#n7}\n"},
		{"quote soft break", "> a\n> b\n", "> {#n2} a\n> b {#n3}\n"},
		{"code", "```go\nx\n\ny\n```\n\n```\n```\n", "```go {#n2}\nx\n\ny\n```\n\n``` {#n3}\n```\n"},
		{"long fence", "````\n```\nx\n```\n````\n", "```` {#n2}\n```\nx\n```\n````\n"},
		{"diagram", "```mermaid\nflowchart TD\n```\n\n```mermaid alt=\"A flow\"\nflowchart TD\n```\n", "```mermaid {#n2}\nflowchart TD\n```\n\n```mermaid alt=\"A flow\" {#n3}\nflowchart TD\n```\n"},
		{"containers", "::::internal\n:::note\nx\n:::\n\ny\n::::\n", "::::internal{#n2}\n:::note{#n3}\nx {#n4}\n:::\n\ny {#n5}\n::::\n"},
		{"table", "| a | b | c | d |\n| --- | :-- | --: | :-: |\n| 1 | 2 | 3 | 4 |\n", "<!-- {#n2} -->\n| {#n3} a {#n4} | b {#n5} | c {#n6} | d {#n7} |\n| --- | :-- | --: | :-: |\n| {#n8} 1 {#n9} | 2 {#na} | 3 {#nb} | 4 {#nc} |\n"},
		{"table cell pipe", "| a \\| b |\n| --- |\n| `c \\| d` |\n", "<!-- {#n2} -->\n| {#n3} a \\| b {#n4} |\n| --- |\n| {#n5} `c \\| d` {#n6} |\n"},
		{"definition list", "T1\n: D1\n: D1b\n\nT2\n: D2\n\n  D2b\n", "<!-- {#n2} -->\nT1 {#n3}\n: {#n4} D1 {#n5}\n: {#n6} D1b {#n7}\n\nT2 {#n8}\n: {#n9} D2 {#na}\n\n  D2b {#nb}\n"},
		{"rule", "a\n\n---\n\nb\n", "a {#n2}\n\n<!-- {#n3} -->\n---\n\nb {#n4}\n"},
		{"html", "<div>\nx\n</div>\n\na\n", "<!-- {#n2} -->\n<div>\nx\n</div>\n\na {#n3}\n"},
		{"marks", "**a** _b_ ~~c~~ `d` [e](f \"g\") **_h_**\n", "**a** _b_ ~~c~~ `d` [e](f \"g\") **_h_** {#n2}\n"},
		{"em as star", "a*b*c and _d_.\n", "a*b*c and _d_. {#n2}\n"},
		{"reopened mark", "**a [b](u) c**\n\n[**a** b](u)\n", "**a [b](u) c** {#n2}\n\n[**a** b](u) {#n3}\n"},
		{"code spans", "``a`b`` ` `` `\n", "``a`b`` ` `` ` {#n2}\n"},
		{"code span shortest run", "`x` ` ```a ` ``a`b``\n", "`x` ` ```a ` ``a`b`` {#n2}\n"},
		{"links", "[](a.md)\n\n[x](<a b.md>)\n\n[x](a.md#s)\n\nsee http://x.com/a\n\n[x](http://x.com/ \"t\")\n", "[](a.md) {#n2}\n\n[x](<a b.md>) {#n3}\n\n[x](a.md#s) {#n4}\n\nsee http://x.com/a {#n5}\n\n[x](http://x.com/ \"t\") {#n6}\n"},
		{"directives", ":internal[x] :note[y]{a=\"1\" b=\"2\"}\n", ":internal[x] :note[y]{a=\"1\" b=\"2\"} {#n2}\n"},
		{"hard break", "a\\\nb\n", "a\\\nb {#n2}\n"},
		{"footnote", "a[^1]\n\n[^1]: x\n", "a[^1] {#n2}\n\n[^1]: {#n3} x {#n4}\n"},
		{"inline html", "a <b>c</b>\n", "a <b>c</b> {#n2}\n"},
		{"image", "![Alt](../images/x.png \"T\")\n\n![](https://x.com/y.png)\n", "![Alt](../images/x.png \"T\") {#n2}\n\n![](https://x.com/y.png) {#n3}\n"},
		{"empty item", "*\n* a\n", "<!-- {#n2} -->\n* {#n3}\n* {#n4} a {#n5}\n"},
		{"cell inline html pipe", "| a |\n| --- |\n| <span title=\"x\\|y\">z</span> |\n", "<!-- {#n2} -->\n| {#n3} a {#n4} |\n| --- |\n| {#n5} <span title=\"x\\|y\">z</span> {#n6} |\n"},
		{"cell link pipe", "| a |\n| --- |\n| [l](http://x/a\\|b \"t\\|u\") |\n", "<!-- {#n2} -->\n| {#n3} a {#n4} |\n| --- |\n| {#n5} [l](http://x/a\\|b \"t\\|u\") {#n6} |\n"},
		{"cell bare url pipe", "| a |\n| --- |\n| http://x/a\\|b |\n", "<!-- {#n2} -->\n| {#n3} a {#n4} |\n| --- |\n| {#n5} http://x/a\\|b {#n6} |\n"},
		{"tight item with html", "* a\n  <div>x</div>\n* b\n", "<!-- {#n2} -->\n* {#n3} a {#n4}\n  <!-- {#n5} -->\n  <div>x</div>\n* {#n6} b {#n7}\n"},
		{"diagram alt with a double quote", "```mermaid alt='Say \"hi\"'\nflowchart TD\n```\n", "```mermaid alt='Say \"hi\"' {#n2}\nflowchart TD\n```\n"},
		{"diagram alt with a single quote", "```mermaid alt=\"It's a flow\"\nflowchart TD\n```\n", "```mermaid alt=\"It's a flow\" {#n2}\nflowchart TD\n```\n"},
		{"diagram alt with a backslash", "```mermaid alt=\"C:\\dir \\\\* x \\\\\"\nflowchart TD\n```\n", "```mermaid alt=\"C:\\dir \\\\* x \\\\\" {#n2}\nflowchart TD\n```\n"},
		{"diagram alt with a reference", "```mermaid alt=\"a \\&amp; b & c\"\nflowchart TD\n```\n", "```mermaid alt=\"a \\&amp; b & c\" {#n2}\nflowchart TD\n```\n"},
		{"rule that is first", "***\n\na\n", "<!-- {#n2} -->\n---\n\na {#n3}\n"},
		{"link around em before a letter", "[*a*](u)b\n", "[*a*](u)b {#n2}\n"},
		{"link around strong before a letter", "[**a**](u)b\n", "[**a**](u)b {#n2}\n"},
		{"link around strong after a letter", "a[**b**](u)\n", "a[**b**](u) {#n2}\n"},
		{"link around strike before a letter", "[~~a~~](u)b\n", "[~~a~~](u)b {#n2}\n"},
		{"colon after a soft break", "x\n\\: y\n", "x\n\\: y {#n2}\n"},
		{"delimiter row after a soft break", "a|b\n\\---|---\n", "a|b\n\\---|--- {#n2}\n"},
		{"tilde fence for a backtick in the info", "~~~a`b\nx\n~~~\n", "~~~a`b {#n2}\nx\n~~~\n"},
		{"image alt with a reference", "![\\&amp;](x.png)\n", "![\\&amp;](x.png) {#n2}\n"},
		{"diagram alt with a backtick", "~~~mermaid alt=\"a`b\"\ng\n~~~\n", "~~~mermaid alt=\"a`b\" {#n2}\ng\n~~~\n"},
		{"link title with a reference", "[t](u \"&amp;amp;\")\n", "[t](u \"&amp;amp;\") {#n2}\n"},
		{"image title with a reference", "![a](x.png \"&amp;amp;\")\n", "![a](x.png \"&amp;amp;\") {#n2}\n"},
		{"title link title with a reference", "[](u \"&amp;amp;\")\n", "[](u \"&amp;amp;\") {#n2}\n"},
		{"em over two links before a letter", "[*a*](u)[*b*](v)c\n", "[*a*](u)[*b*](v)c {#n2}\n"},
		{"strong over two links before a letter", "[**a**](u)[**b**](v)c\n", "[**a**](u)[**b**](v)c {#n2}\n"},
		{"em over a link and text", "*[a](u) b*c\n", "*[a](u) b*c {#n2}\n"},
		{"link target with a reference", "[t](a&amp;amp;b)\n\n![a](x&amp;amp;.png)\n", "[t](a&amp;amp;b) {#n2}\n\n![a](x&amp;amp;.png) {#n3}\n"},
		{"directive attr with a reference", ":c[x]{k=\"&amp;amp;\"}\n", ":c[x]{k=\"&amp;amp;\"} {#n2}\n"},
		{"strong over a link after a letter and text", "x[**a**](u)**y**\n", "x[**a**](u)**y** {#n2}\n"},
		{"em over text and a link before a letter", "*x*[*a*](u)b\n", "*x*[*a*](u)b {#n2}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { checkToMarkdown(t, tt.md, tt.md, tt.tagged) })
	}
	// src isn't in house style: it is written md, which reads back the same tree.
	normalised := []struct{ name, src, md, tagged string }{
		{"link around underscore em before a letter", "[_a_](u)s\n", "[*a*](u)s\n", "[*a*](u)s {#n2}\n"},
		{"em over two links after a letter", "x[*a*](u)[*b*](v)\n", "x[_a_](u)[_b_](v)\n", "x[_a_](u)[_b_](v) {#n2}\n"},
		{"title link without an href is text", "see []() here\n", "see \\[\\]() here\n", "see \\[\\]() here {#n2}\n"},
		{"title link with an empty angle href is text", "[](<>)\n", "\\[\\](<>)\n", "\\[\\](<>) {#n2}\n"},
		{"em over a link after a letter and text", "x[*a*](u)*y*\n", "x[*a*](u)_y_\n", "x[*a*](u)_y_ {#n2}\n"},
		{"em over links and text before a letter", "[*a*](u)*x*[*b*](v)c\n", "*[a](u)x*[*b*](v)c\n", "*[a](u)x*[*b*](v)c {#n2}\n"},
	}
	for _, tt := range normalised {
		t.Run(tt.name, func(t *testing.T) { checkToMarkdown(t, tt.src, tt.md, tt.tagged) })
	}
}

// checkToMarkdown parses src and checks that it is written md, and tagged with
// IDs, and that both read back the same tree.
func checkToMarkdown(t *testing.T, src, md, tagged string) {
	t.Helper()
	p := parse(t, src)
	if got := ToMarkdown(p, MarkdownOptions{}); got != md {
		t.Fatalf("got:\n%s\nwant:\n%s", got, md)
	}
	if got := ToMarkdown(p, MarkdownOptions{IDs: true}); got != tagged {
		t.Fatalf("tagged got:\n%s\nwant:\n%s", got, tagged)
	}
	back, probs := FromMarkdown("b", "a/x.md", tagged, &failIDs{t: t}, nil)
	if len(probs) > 0 {
		t.Fatalf("problems reading the tagged form: %+v", probs)
	}
	back.ID = p.ID // the replay's page id is arbitrary
	jsonEqual(t, back, pageJSON(t, p))
	jsonEqual(t, parse(t, md), pageJSON(t, p))
}

func TestToMarkdownDiagramAlt(t *testing.T) {
	tests := []struct{ alt, info string }{
		{`A flow`, `alt="A flow"`},
		{`Say "hi"`, `alt='Say "hi"'`},
		{`It's`, `alt="It's"`},
		{`a\b`, `alt="a\b"`},
		{`a\*b`, `alt="a\\*b"`},
		{`a\"b`, `alt='a\\"b'`},
		{`end\`, `alt="end\\"`},
		{`a\\b`, `alt="a\\\b"`},
		{`a &amp; b`, `alt="a \&amp; b"`},
		{`&#42; &xy; &x; & &;`, `alt="\&#42; \&xy; &x; & &;"`},
		{`\&lt;`, `alt="\\\&lt;"`},
	}
	for _, tt := range tests {
		t.Run(tt.alt, func(t *testing.T) {
			p := handPage(withID("n1", NewNode(TypeDiagram, map[string]any{"alt": tt.alt}, Text("graph TD"))))
			if probs := Validate(p.Doc); len(probs) > 0 {
				t.Fatalf("Validate: %v", probs)
			}
			md := ToMarkdown(p, MarkdownOptions{})
			if want := "```mermaid " + tt.info + "\ngraph TD\n```\n"; md != want {
				t.Fatalf("got %q, want %q", md, want)
			}
			back := parse(t, md)
			if got := back.Doc.Content[0].AttrString("alt"); got != tt.alt {
				t.Fatalf("%q reads back as alt %q", md, got)
			}
		})
	}
}

// handPage is a page with the given blocks, laid out as FromMarkdown would give it.
func handPage(blocks ...*Node) *Page {
	return &Page{ID: "p1", Book: "b", Path: "a/x.md", Doc: &Node{Type: TypeDoc, Content: blocks}}
}

func withID(id string, n *Node) *Node {
	if n.Attrs == nil {
		n.Attrs = map[string]any{}
	}
	n.Attrs["id"] = id
	return n
}

func para(id string, content ...*Node) *Node {
	return withID(id, NewNode(TypeParagraph, nil, content...))
}

func TestToMarkdownEscapesOnlyWhatWouldParse(t *testing.T) {
	tests := []struct{ text, want string }{
		{"snake_case", "snake_case"},
		{"a * b", `a \* b`},
		{"x\n1. y", "x\n1\\. y"},
		{"x\n# y", "x\n\\# y"},
		{"host:443", "host:443"},
		{":c[x]", `\:c\[x\]`},
		{"<name>", `\<name>`},
		{"a & b", "a & b"},
		{"&amp;", `\&amp;`},
		{"ends {#n5}", `ends \{#n5}`},
		{"`x`", "\\`x\\`"},
		{"[x]", `\[x\]`},
		{"~a~", `\~a\~`},
		{"x\n> y\n- z\n+ w", "x\n\\> y\n\\- z\n\\+ w"},
		{"x\n---", "x\n\\---"},
		{"x\n===", "x\n\\==="},
		{"x\n:::", "x\n\\:::"},
		{"1) y", `1\) y`},
		{"2024.5 and 1.5", "2024.5 and 1.5"},
		{"_x_ and a_b_ and _", `\_x\_ and a_b\_ and \_`},
		{`a\b \* c\`, `a\b \\\* c\`},
		{"wow![x]", `wow\!\[x\]`},
		{"http://x.y and www.x.y", `http\://x.y and www\.x.y`},
		{"#hashtag and a # b", "#hashtag and a # b"},
		{"x\n: y", "x\n\\: y"},
		{"x\n:\ty", "x\n\\:\ty"},
		{"x\n:y and a: b", "x\n:y and a: b"},
		{"a|b\n---|---", "a|b\n\\---|---"},
		{"a|b\n| --- | :-: |", "a|b\n\\| --- | :-: |"},
		{"a|b\n:-|-:", "a|b\n\\:-|-:"},
	}
	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			p := handPage(para("n2", Text(tt.text)))
			if got := ToMarkdown(p, MarkdownOptions{}); got != tt.want+"\n" {
				t.Fatalf("got %q, want %q", got, tt.want+"\n")
			}
			back, probs := FromMarkdown("b", "a/x.md", tt.want+"\n", &Counter{}, nil)
			if len(probs) > 0 {
				t.Fatalf("problems: %+v", probs)
			}
			if len(back.Doc.Content) != 1 || back.Doc.Content[0].Type != TypeParagraph ||
				len(back.Doc.Content[0].Content) != 1 || back.Doc.Content[0].Content[0].Text != tt.text ||
				len(back.Doc.Content[0].Content[0].Marks) > 0 {
				t.Fatalf("reads back as %s, want one text node %q", pageJSON(t, back), tt.text)
			}
		})
	}
}

func TestToMarkdownKeepsAdjacentListsApart(t *testing.T) {
	item := func(id, text string) *Node {
		return withID(id, NewNode(TypeListItem, nil, para(id+"p", Text(text))))
	}
	list := func(typ, id string, items ...*Node) *Node { return withID(id, NewNode(typ, nil, items...)) }
	tests := []struct {
		name   string
		blocks []*Node
		want   string
		wantID string
	}{
		{"bullets", []*Node{list(TypeBulletList, "n1", item("n2", "a")), list(TypeBulletList, "n3", item("n4", "b"))},
			"* a\n\n- b\n", ""},
		{"ordered", []*Node{list(TypeOrderedList, "n1", item("n2", "a")), list(TypeOrderedList, "n3", item("n4", "b"))},
			"1. a\n\n1) b\n", ""},
		{"three", []*Node{list(TypeBulletList, "n1", item("n2", "a")), list(TypeBulletList, "n3", item("n4", "b")), list(TypeBulletList, "n5", item("n6", "c"))},
			"* a\n\n- b\n\n* c\n", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := handPage(tt.blocks...)
			for _, o := range []MarkdownOptions{{}, {IDs: true}} {
				md := ToMarkdown(p, o)
				if !o.IDs && md != tt.want {
					t.Fatalf("got %q, want %q", md, tt.want)
				}
				back, probs := FromMarkdown("b", "a/x.md", md, &Counter{}, nil)
				if len(probs) > 0 {
					t.Fatalf("problems: %+v", probs)
				}
				if len(back.Doc.Content) != len(tt.blocks) {
					t.Fatalf("IDs=%v: %q reads back as %d blocks, want %d", o.IDs, md, len(back.Doc.Content), len(tt.blocks))
				}
				if o.IDs {
					for i, b := range back.Doc.Content {
						if b.ID() != tt.blocks[i].ID() {
							t.Fatalf("list %d has id %q, want %q (%q)", i, b.ID(), tt.blocks[i].ID(), md)
						}
					}
				}
			}
		})
	}
}

func TestToMarkdownFencesOutlastTheirContent(t *testing.T) {
	code := func(id, text string) *Node {
		return withID(id, NewNode(TypeCodeBlock, nil, Text(text)))
	}
	t.Run("backticks", func(t *testing.T) {
		p := handPage(code("n1", "a\n```\nb\n````x"))
		want := "`````\na\n```\nb\n````x\n`````\n"
		if got := ToMarkdown(p, MarkdownOptions{}); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		back := parse(t, want)
		if got := back.Doc.Content[0].Content[0].Text; got != "a\n```\nb\n````x" {
			t.Fatalf("reads back as %q", got)
		}
	})
	t.Run("indented backticks", func(t *testing.T) {
		for _, text := range []string{"a\n   ```\nb", "a\n  ````\nb", " ```"} {
			p := handPage(code("n1", text))
			md := ToMarkdown(p, MarkdownOptions{})
			back := parse(t, md)
			if len(back.Doc.Content) != 1 || back.Doc.Content[0].Content[0].Text != text {
				t.Fatalf("%q written as %q reads back as %s", text, md, pageJSON(t, back))
			}
		}
		md := ToMarkdown(handPage(code("n1", "   ```")), MarkdownOptions{})
		if want := "````\n   ```\n````\n"; md != want {
			t.Fatalf("got %q, want %q", md, want)
		}
	})
	t.Run("indented colons in code in a note", func(t *testing.T) {
		p := handPage(withID("n1", NewNode(TypeNote, nil, code("n2", "x\n   :::\ny"))))
		want := "::::note\n```\nx\n   :::\ny\n```\n::::\n"
		if got := ToMarkdown(p, MarkdownOptions{}); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		back := parse(t, want)
		n := back.Doc.Content[0]
		if len(back.Doc.Content) != 1 || n.Type != TypeNote || len(n.Content) != 1 || n.Content[0].Content[0].Text != "x\n   :::\ny" {
			t.Fatalf("reads back as %s", pageJSON(t, back))
		}
	})
	t.Run("internal around note", func(t *testing.T) {
		note := withID("n2", NewNode(TypeNote, nil, para("n3", Text("x"))))
		p := handPage(withID("n1", NewNode(TypeInternal, nil, note)))
		want := "::::internal\n:::note\nx\n:::\n::::\n"
		if got := ToMarkdown(p, MarkdownOptions{}); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		back := parse(t, want)
		if back.Doc.Content[0].Type != TypeInternal || back.Doc.Content[0].Content[0].Type != TypeNote {
			t.Fatalf("reads back as %s", pageJSON(t, back))
		}
	})
	t.Run("colons in code in a note", func(t *testing.T) {
		p := handPage(withID("n1", NewNode(TypeNote, nil, code("n2", ":::\nx\n:::"))))
		want := "::::note\n```\n:::\nx\n:::\n```\n::::\n"
		if got := ToMarkdown(p, MarkdownOptions{}); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		for _, o := range []MarkdownOptions{{}, {IDs: true}} {
			back, probs := FromMarkdown("b", "a/x.md", ToMarkdown(p, o), &Counter{N: 0}, nil)
			if len(probs) > 0 {
				t.Fatalf("%+v: %+v", o, probs)
			}
			n := back.Doc.Content[0]
			if len(back.Doc.Content) != 1 || n.Type != TypeNote || len(n.Content) != 1 || n.Content[0].Content[0].Text != ":::\nx\n:::" {
				t.Fatalf("%+v reads back as %s", o, pageJSON(t, back))
			}
		}
	})
}

func TestToMarkdownRendersUnresolvedLinksVerbatim(t *testing.T) {
	link := func(href string, attrs map[string]any) *Node {
		a := map[string]any{"href": href, "title": nil, "fragment": nil}
		for k, v := range attrs {
			a[k] = v
		}
		return Text("t", Mark{Type: MarkLink, Attrs: a})
	}
	t.Run("page link without Links", func(t *testing.T) {
		p := handPage(para("n1", link("page:p9#n4", nil)))
		md := ToMarkdown(p, MarkdownOptions{})
		if md != "[t](page:p9#n4)\n" {
			t.Fatalf("got %q", md)
		}
		back := parse(t, md)
		m := back.Doc.Content[0].Content[0].Marks[0]
		if m.Attrs["href"] != "page:p9#n4" {
			t.Fatalf("reads back as %v", m.Attrs)
		}
	})
	t.Run("page link with a fragment without Links", func(t *testing.T) {
		attrs := map[string]any{"href": "page:p9", "title": nil, "fragment": "gone"}
		p := handPage(para("n1", Text("t", Mark{Type: MarkLink, Attrs: attrs})),
			para("n2", NewNode(TypeTitleLink, map[string]any{"href": "page:p9", "title": nil, "fragment": "gone"})))
		md := ToMarkdown(p, MarkdownOptions{})
		if md != "[t](page:p9#gone)\n\n[](page:p9#gone)\n" {
			t.Fatalf("got %q", md)
		}
		back := parse(t, ToMarkdown(p, MarkdownOptions{IDs: true}))
		back.ID = p.ID
		jsonEqual(t, back, pageJSON(t, p))
	})
	t.Run("page link with fragments shaped like node ids without Links", func(t *testing.T) {
		for _, tt := range []struct{ frag, md string }{
			{"notes", "page:p9#%6Eotes"},
			{"n4", "page:p9#%6E4"},
			{"a%20b", "page:p9#a%2520b"},
			{"%6Eotes", "page:p9#%256Eotes"},
		} {
			p := handPage(para("n1", link("page:p9", map[string]any{"fragment": tt.frag})),
				para("n2", NewNode(TypeTitleLink, map[string]any{"href": "page:p9", "title": nil, "fragment": tt.frag})))
			md := ToMarkdown(p, MarkdownOptions{})
			if want := "[t](" + tt.md + ")\n\n[](" + tt.md + ")\n"; md != want {
				t.Fatalf("got %q, want %q", md, want)
			}
			back := parse(t, ToMarkdown(p, MarkdownOptions{IDs: true}))
			back.ID = p.ID
			jsonEqual(t, back, pageJSON(t, p))
		}
	})
	t.Run("page link Links can't resolve", func(t *testing.T) {
		p := handPage(para("n1", link("page:p9", nil)))
		md := ToMarkdown(p, MarkdownOptions{Links: func(string, string) (string, bool) { return "", false }})
		if md != "[t](page:p9)\n" {
			t.Fatalf("got %q", md)
		}
	})
	t.Run("fragment", func(t *testing.T) {
		p := handPage(para("n1", link("page:p2", map[string]any{"fragment": "gone"})))
		md := ToMarkdown(p, MarkdownOptions{Links: func(id, node string) (string, bool) { return "../b.md", id == "p2" }})
		if md != "[t](../b.md#gone)\n" {
			t.Fatalf("got %q", md)
		}
	})
	t.Run("dead and foreign links", func(t *testing.T) {
		for _, href := range []string{"nope.md", "x.html", "https://x.com/a?b=1&c=2", "#"} {
			p := handPage(para("n1", link(href, nil)))
			md := ToMarkdown(p, MarkdownOptions{})
			if want := "[t](" + href + ")\n"; md != want {
				t.Fatalf("got %q, want %q", md, want)
			}
		}
	})
	t.Run("resolved through RelativeLinks", func(t *testing.T) {
		a := parse(t, "# A\n\ntext\n")
		b, _ := FromMarkdown("b", "a/y.md", "[x](x.md#a) [y](x.md)\n", &Counter{N: 10}, nil)
		pages := Pages{a.ID: a, b.ID: b}
		if probs := ResolveLinks(b, PagesResolver(pages)); len(probs) > 0 {
			t.Fatalf("problems: %+v", probs)
		}
		md := ToMarkdown(b, MarkdownOptions{Links: RelativeLinks(b, pages)})
		if md != "[x](x.md#a) [y](x.md)\n" {
			t.Fatalf("got %q", md)
		}
	})
}

func TestToMarkdownFrontMatter(t *testing.T) {
	p := handPage(para("n1", Text("x")))
	p.Front = []Field{
		{"summary", "A page."},
		{"read_when", "- a\n- b"},
		{"owner", "kind: x"},
		{"empty", ""},
		{"flag", "true"},
	}
	want := "---\nsummary: A page.\nread_when:\n  - a\n  - b\nowner:\n  kind: x\nempty:\nflag: true\n---\n\nx\n"
	if got := ToMarkdown(p, MarkdownOptions{}); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	back := parse(t, want)
	if len(back.Front) != len(p.Front) {
		t.Fatalf("reads back %d fields: %+v", len(back.Front), back.Front)
	}
	for i, f := range back.Front {
		if f != p.Front[i] {
			t.Fatalf("field %d reads back as %+v, want %+v", i, f, p.Front[i])
		}
	}
}

func TestToMarkdownLeadingRuleWithoutFrontMatter(t *testing.T) {
	// covered by the "rule that is first" row; this one also checks the page
	// with front matter keeps ---.
	p := handPage(withID("n1", NewNode(TypeHorizontalRule, nil)), para("n2", Text("a")))
	p.Front = []Field{{"k", "v"}}
	if got, want := ToMarkdown(p, MarkdownOptions{}), "---\nk: v\n---\n\n---\n\na\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
