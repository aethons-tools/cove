package tree

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// jsonEqual compares got, marshalled, with the JSON text want, and reports the first differing line.
func jsonEqual(t *testing.T, got any, want string) {
	t.Helper()
	var w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("bad want JSON: %v\n%s", err, want)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var g any
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	if reflect.DeepEqual(g, w) {
		return
	}
	gl := strings.Split(indent(t, g), "\n")
	wl := strings.Split(indent(t, w), "\n")
	for i := 0; i < max(len(gl), len(wl)); i++ {
		var a, b string
		if i < len(gl) {
			a = gl[i]
		}
		if i < len(wl) {
			b = wl[i]
		}
		if a != b {
			t.Fatalf("line %d differs\n got: %s\nwant: %s\n\nfull got:\n%s", i+1, a, b, strings.Join(gl, "\n"))
		}
	}
}

func indent(t *testing.T, v any) string {
	t.Helper()
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestFromMarkdown(t *testing.T) {
	const (
		strongEm = `[{"type":"strong"},{"type":"em"}]`
		linkU    = `{"type":"link","attrs":{"href":"u","title":null,"fragment":null}}`
	)
	tests := []struct{ name, src, want string }{
		{"heading and soft break", "## Hi\n\na\nb\n", `[
 {"type":"heading","attrs":{"id":"n2","level":2},"content":[{"type":"text","text":"Hi"}]},
 {"type":"paragraph","attrs":{"id":"n3"},"content":[{"type":"text","text":"a\nb"}]}]`},
		{"every mark", "*a* **b** ~~c~~ `d` **_x_** :internal[i] :c[j]{k=v} :e[f] [l](u \"T\")\n", `[
 {"type":"paragraph","attrs":{"id":"n2"},"content":[
  {"type":"text","text":"a","marks":[{"type":"em"}]},{"type":"text","text":" "},
  {"type":"text","text":"b","marks":[{"type":"strong"}]},{"type":"text","text":" "},
  {"type":"text","text":"c","marks":[{"type":"strike"}]},{"type":"text","text":" "},
  {"type":"text","text":"d","marks":[{"type":"code"}]},{"type":"text","text":" "},
  {"type":"text","text":"x","marks":` + strongEm + `},{"type":"text","text":" "},
  {"type":"text","text":"i","marks":[{"type":"internal_phrase"}]},{"type":"text","text":" "},
  {"type":"text","text":"j","marks":[{"type":"directive","attrs":{"name":"c","attrs":{"k":"v"}}}]},{"type":"text","text":" "},
  {"type":"text","text":"f","marks":[{"type":"directive","attrs":{"name":"e","attrs":null}}]},{"type":"text","text":" "},
  {"type":"text","text":"l","marks":[{"type":"link","attrs":{"href":"u","title":"T","fragment":null}}]}]}]`},
		{"strong link", "**[x](u)**\n", `[{"type":"paragraph","attrs":{"id":"n2"},"content":[
  {"type":"text","text":"x","marks":[{"type":"strong"},` + linkU + `]}]}]`},
		{"link strong", "[**x**](u)\n", `[{"type":"paragraph","attrs":{"id":"n2"},"content":[
  {"type":"text","text":"x","marks":[{"type":"strong"},` + linkU + `]}]}]`},
		{"hard break", "a\\\nb\n", `[{"type":"paragraph","attrs":{"id":"n2"},"content":[
  {"type":"text","text":"a"},{"type":"hard_break"},{"type":"text","text":"b"}]}]`},
		{"inline html", "a <kbd>k</kbd>\n", `[{"type":"paragraph","attrs":{"id":"n2"},"content":[
  {"type":"text","text":"a "},{"type":"inline_html","attrs":{"raw":"<kbd>"}},{"type":"text","text":"k"},{"type":"inline_html","attrs":{"raw":"</kbd>"}}]}]`},
		{"title link", "[](x.md)\n", `[{"type":"paragraph","attrs":{"id":"n2"},"content":[
  {"type":"title_link","attrs":{"href":"x.md","title":null,"fragment":null}}]}]`},
		{"tight bullet list", "* a\n* b\n", `[{"type":"bullet_list","attrs":{"id":"n2","tight":true},"content":[
  {"type":"list_item","attrs":{"id":"n3","checked":null},"content":[{"type":"paragraph","attrs":{"id":"n4"},"content":[{"type":"text","text":"a"}]}]},
  {"type":"list_item","attrs":{"id":"n5","checked":null},"content":[{"type":"paragraph","attrs":{"id":"n6"},"content":[{"type":"text","text":"b"}]}]}]}]`},
		{"loose ordered list from 3", "3. a\n\n4. b\n", `[{"type":"ordered_list","attrs":{"id":"n2","start":3,"tight":false},"content":[
  {"type":"list_item","attrs":{"id":"n3","checked":null},"content":[{"type":"paragraph","attrs":{"id":"n4"},"content":[{"type":"text","text":"a"}]}]},
  {"type":"list_item","attrs":{"id":"n5","checked":null},"content":[{"type":"paragraph","attrs":{"id":"n6"},"content":[{"type":"text","text":"b"}]}]}]}]`},
		{"task list", "- [x] a\n- [ ] b\n", `[{"type":"bullet_list","attrs":{"id":"n2","tight":true},"content":[
  {"type":"list_item","attrs":{"id":"n3","checked":true},"content":[{"type":"paragraph","attrs":{"id":"n4"},"content":[{"type":"text","text":"a"}]}]},
  {"type":"list_item","attrs":{"id":"n5","checked":false},"content":[{"type":"paragraph","attrs":{"id":"n6"},"content":[{"type":"text","text":"b"}]}]}]}]`},
		{"blockquote", "> q\n", `[{"type":"blockquote","attrs":{"id":"n2"},"content":[
  {"type":"paragraph","attrs":{"id":"n3"},"content":[{"type":"text","text":"q"}]}]}]`},
		{"table with alignment", "| a | b |\n|:--|--:|\n| 1 | 2 |\n", `[{"type":"table","attrs":{"id":"n2"},"content":[
  {"type":"table_row","attrs":{"id":"n3"},"content":[
   {"type":"table_header","attrs":{"id":"n4","align":"left"},"content":[{"type":"text","text":"a"}]},
   {"type":"table_header","attrs":{"id":"n5","align":"right"},"content":[{"type":"text","text":"b"}]}]},
  {"type":"table_row","attrs":{"id":"n6"},"content":[
   {"type":"table_cell","attrs":{"id":"n7","align":"left"},"content":[{"type":"text","text":"1"}]},
   {"type":"table_cell","attrs":{"id":"n8","align":"right"},"content":[{"type":"text","text":"2"}]}]}]}]`},
		{"short row", "| a | b |\n|---|---|\n| 1 |\n", `[{"type":"table","attrs":{"id":"n2"},"content":[
  {"type":"table_row","attrs":{"id":"n3"},"content":[
   {"type":"table_header","attrs":{"id":"n4","align":null},"content":[{"type":"text","text":"a"}]},
   {"type":"table_header","attrs":{"id":"n5","align":null},"content":[{"type":"text","text":"b"}]}]},
  {"type":"table_row","attrs":{"id":"n6"},"content":[
   {"type":"table_cell","attrs":{"id":"n7","align":null},"content":[{"type":"text","text":"1"}]},
   {"type":"table_cell","attrs":{"id":"n8","align":null}}]}]}]`},
		{"go code", "```go\nx := 1\n```\n", `[{"type":"code_block","attrs":{"id":"n2","language":"go"},"content":[{"type":"text","text":"x := 1"}]}]`},
		{"mermaid", "```mermaid\ngraph TD\n```\n", `[{"type":"diagram","attrs":{"id":"n2","alt":""},"content":[{"type":"text","text":"graph TD"}]}]`},
		{"mermaid with alt", "```mermaid alt=\"A flow\"\ngraph TD\n```\n", `[{"type":"diagram","attrs":{"id":"n2","alt":"A flow"},"content":[{"type":"text","text":"graph TD"}]}]`},
		{"mermaid alt with escape", "```mermaid alt=\"a \\* b\"\ngraph TD\n```\n", `[{"type":"diagram","attrs":{"id":"n2","alt":"a * b"},"content":[{"type":"text","text":"graph TD"}]}]`},
		{"mermaid alt with reference", "```mermaid alt=\"a &amp; b\"\ngraph TD\n```\n", `[{"type":"diagram","attrs":{"id":"n2","alt":"a & b"},"content":[{"type":"text","text":"graph TD"}]}]`},
		{"mermaid alt trimmed", "```mermaid alt=\" Flow \"\ngraph TD\n```\n", `[{"type":"diagram","attrs":{"id":"n2","alt":"Flow"},"content":[{"type":"text","text":"graph TD"}]}]`},
		{"repeated em", "*a *b* c*\n", `[{"type":"paragraph","attrs":{"id":"n2"},"content":[{"type":"text","text":"a b c","marks":[{"type":"em"}]}]}]`},
		{"mermaid with single-quoted alt", "```mermaid alt='Say \"hi\"'\ngraph TD\n```\n", `[{"type":"diagram","attrs":{"id":"n2","alt":"Say \"hi\""},"content":[{"type":"text","text":"graph TD"}]}]`},
		{"image", "![A](../images/x.png \"T\")\n", `[{"type":"image","attrs":{"id":"n2","src":"images/x.png","alt":"A","title":"T"}}]`},
		{"external image", "![](https://x/y.png)\n", `[{"type":"image","attrs":{"id":"n2","src":"https://x/y.png","alt":null,"title":null}}]`},
		{"note in internal", "::::internal\n:::note\nx\n:::\n::::\n", `[{"type":"internal","attrs":{"id":"n2"},"content":[
  {"type":"note","attrs":{"id":"n3"},"content":[{"type":"paragraph","attrs":{"id":"n4"},"content":[{"type":"text","text":"x"}]}]}]}]`},
		{"definition list", "T\n: a\n: b\n", `[{"type":"definition_list","attrs":{"id":"n2"},"content":[
  {"type":"definition_term","attrs":{"id":"n3"},"content":[{"type":"text","text":"T"}]},
  {"type":"definition_description","attrs":{"id":"n4"},"content":[{"type":"paragraph","attrs":{"id":"n5"},"content":[{"type":"text","text":"a"}]}]},
  {"type":"definition_description","attrs":{"id":"n6"},"content":[{"type":"paragraph","attrs":{"id":"n7"},"content":[{"type":"text","text":"b"}]}]}]}]`},
		{"horizontal rule", "a\n\n---\n", `[{"type":"paragraph","attrs":{"id":"n2"},"content":[{"type":"text","text":"a"}]},{"type":"horizontal_rule","attrs":{"id":"n3"}}]`},
		{"html comment", "<!-- c -->\n", `[{"type":"html_block","attrs":{"id":"n2","raw":"<!-- c -->"}}]`},
		{"footnotes", "a[^1]\n\n[^1]: Note.\n", `[
 {"type":"paragraph","attrs":{"id":"n2"},"content":[{"type":"text","text":"a"},{"type":"footnote_ref","attrs":{"label":"1"}}]},
 {"type":"footnote_definition","attrs":{"id":"n3","label":"1"},"content":[{"type":"paragraph","attrs":{"id":"n4"},"content":[{"type":"text","text":"Note."}]}]}]`},
		{"colon text", "host:443\n", `[{"type":"paragraph","attrs":{"id":"n2"},"content":[{"type":"text","text":"host:443"}]}]`},
		{"reference link", "[a][r]\n\n[r]: u\n", `[{"type":"paragraph","attrs":{"id":"n2"},"content":[{"type":"text","text":"a","marks":[` + linkU + `]}]}]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, probs := FromMarkdown("book", "usage/p.md", tt.src, &Counter{}, nil)
			if p.ID != "p1" {
				t.Errorf("page id = %q", p.ID)
			}
			if v := Validate(p.Doc); len(v) > 0 {
				t.Errorf("schema problems: %+v", v)
			}
			jsonEqual(t, p.Doc.Content, tt.want)
			for _, pr := range probs {
				if pr.Level == "error" {
					t.Errorf("unexpected problem %+v", pr)
				}
			}
		})
	}
}

func TestFromMarkdownProblems(t *testing.T) {
	tests := []struct {
		name, src string
		code      string
		level     string
		node      string // the problem's node id, "" for none
		doc       string // the doc's content, when it matters; "" to skip
	}{
		{"short row", "| a | b |\n|---|---|\n| 1 |\n", "table-cells", "info", "n2", ""},
		{"link definition", "[a][r]\n\n[r]: u\n", "link-definition", "info", "", ""},
		{"image mixed with text", "x ![A](y.png)\n", "unsupported-markdown", "error", "n2",
			`[{"type":"html_block","attrs":{"id":"n2","raw":"x ![A](y.png)"}}]`},
		{"image leaving the book", "![A](../../../x.png)\n", "unsupported-markdown", "error", "n2",
			`[{"type":"html_block","attrs":{"id":"n2","raw":"![A](../../../x.png)"}}]`},
		{"other container", ":::other\nx\n:::\n", "unsupported-markdown", "error", "n2",
			`[{"type":"html_block","attrs":{"id":"n2","raw":":::other\nx\n:::"}}]`},
		{"labelled container", ":::note[L]\nx\n:::\n", "unsupported-markdown", "error", "n2", ""},
		{"bad directive id", ":::note{#x1}\nx\n:::\n", "unsupported-markdown", "error", "n2", ""},
		{"leaf directive", "::youtube[V]\n", "unsupported-markdown", "error", "n2", ""},
		{"long row", "| a |\n|---|\n| 1 | 2 |\n", "unsupported-markdown", "error", "n2", ""},
		{"table term", "| a |\n|---|\n| 1 |\n: d\n", "unsupported-markdown", "error", "n2", ""},
		{"mermaid alt with escaped quote", "```mermaid alt=\"Say \\\"hi\\\"\"\ngraph TD\n```\n", "unsupported-markdown", "error", "n2",
			"[{\"type\":\"html_block\",\"attrs\":{\"id\":\"n2\",\"raw\":\"```mermaid alt=\\\"Say \\\\\\\"hi\\\\\\\"\\\"\\ngraph TD\\n```\"}}]"},
		{"mermaid alt with inner quote", "```mermaid alt=\"Say \"hi\"\"\ngraph TD\n```\n", "unsupported-markdown", "error", "n2", ""},
		{"mermaid alt with quote reference", "```mermaid alt=\"&quot;x\"\ngraph TD\n```\n", "unsupported-markdown", "error", "n2", ""},
		{"code info dropped", "```yaml title=\"x\"\na: 1\n```\n", "code-info-dropped", "info", "n2", ""},
		{"link of an image", "[<img src=\"a.png\">](https://x)\n", "unsupported-markdown", "error", "n2", ""},
		{"empty-label directive", "x :c[] y\n", "unsupported-markdown", "error", "n2", ""},
		{"empty-label internal", "x :internal[] y\n", "unsupported-markdown", "error", "n2", ""},
		{"empty-label directive with attrs", "x :c[]{k=v} y\n", "unsupported-markdown", "error", "n2", ""},
		{"nested directives", ":c[:d[x]]\n", "unsupported-markdown", "error", "n2", ""},
		{"link without href", "[x]()\n", "unsupported-markdown", "error", "n2", ""},
		{"link with empty angle href", "[x](<>)\n", "unsupported-markdown", "error", "n2", ""},
		{"directive over html only", "x :c[<b>] y\n", "unsupported-markdown", "error", "n2", ""},
		{"internal over html only", "x :internal[<kbd>] y\n", "unsupported-markdown", "error", "n2", ""},
		{"directive over footnote only", "x :c[[^1]] y\n\n[^1]: n\n", "unsupported-markdown", "error", "n2", ""},
		{"mermaid info words dropped", "```mermaid title=\"t\" alt=\"x\"\ng\n```\n", "code-info-dropped", "info", "n2", ""},
		{"cut mermaid keeps its tag", "```mermaid alt=\"a\"b\" {#n31}\ng\n```\n", "unsupported-markdown", "error", "n31", ""},
		{"attribute directive without label", ":c{k=v}\n", "unsupported-markdown", "error", "n2", ""},
		{"mermaid alt with a line break", "```mermaid alt=\"a&#10;b\"\ng\n```\n", "unsupported-markdown", "error", "n2", ""},
		{"html inside a link", "[<kbd>K</kbd>](u)\n", "inline-marks", "info", "n2", ""},
		{"hard break inside a link", "[a\\\nb](u)\n", "inline-marks", "info", "n2", ""},
		{"footnote ref inside em", "*x[^1]*\n\n[^1]: n\n", "inline-marks", "info", "n2", ""},
		{"html inside a table cell's strong", "| a |\n|---|\n| **<b>x</b>** |\n", "inline-marks", "info", "n6", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, probs := FromMarkdown("book", "usage/p.md", tt.src, &Counter{}, nil)
			var got []Problem
			for _, pr := range probs {
				if pr.Code == tt.code {
					got = append(got, pr)
				}
			}
			if len(got) != 1 {
				t.Fatalf("problems %+v, want one %s", probs, tt.code)
			}
			if got[0].Level != tt.level || got[0].Node != tt.node || got[0].Page != "p1" {
				t.Errorf("problem = %+v, want level %s node %q page p1", got[0], tt.level, tt.node)
			}
			if tt.doc != "" {
				jsonEqual(t, p.Doc.Content, tt.doc)
			}
			if tt.code == "unsupported-markdown" && p.Doc.Content[0].Type != TypeHTMLBlock {
				t.Errorf("first block is %s, want html_block", p.Doc.Content[0].Type)
			}
			if v := Validate(p.Doc); len(v) > 0 {
				t.Errorf("schema problems: %+v", v)
			}
		})
	}
}

func TestFromMarkdownDirectiveID(t *testing.T) {
	src := ":::note{#n9}\nx\n:::\n\n:::note{#n9}\ny\n:::\n"
	p, probs := FromMarkdown("book", "p.md", src, &Counter{}, nil)
	if p.Doc.Content[0].ID() != "n9" {
		t.Errorf("first id = %q, want n9", p.Doc.Content[0].ID())
	}
	if id := p.Doc.Content[1].ID(); id == "n9" || id == "" {
		t.Errorf("second id = %q, want a fresh one", id)
	}
	if len(probs) != 1 || probs[0].Code != "duplicate-id" || probs[0].Level != "error" || probs[0].Node != p.Doc.Content[1].ID() {
		t.Errorf("problems = %+v", probs)
	}
}

func TestFromMarkdownSameJSONForMarkOrder(t *testing.T) {
	a, _ := FromMarkdown("b", "p.md", "**[x](u)**\n", &Counter{}, nil)
	b, _ := FromMarkdown("b", "p.md", "[**x**](u)\n", &Counter{}, nil)
	jsonEqual(t, a.Doc, mustJSON(t, b.Doc))
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestFromMarkdownPageFields(t *testing.T) {
	src := "---\ntitle: T\ninternal: true\nlist:\n  - a\n---\n\n## Not it\n\n# The *title* `x`\n\n# Another\n"
	p, _ := FromMarkdown("arch", "usage/p.md", src, &Counter{}, nil)
	if p.Book != "arch" || p.Path != "usage/p.md" || p.Label != "" {
		t.Errorf("page = %+v", p)
	}
	if p.Title != "The title x" {
		t.Errorf("title = %q", p.Title)
	}
	want := []Field{{"title", "T"}, {"internal", "true"}, {"list", "- a"}}
	if !reflect.DeepEqual(p.Front, want) {
		t.Errorf("front = %+v, want %+v", p.Front, want)
	}
	if !p.Internal() {
		t.Error("Internal() is false")
	}
	q, _ := FromMarkdown("arch", "p.md", "no heading\n", &Counter{}, nil)
	if q.Title != "" {
		t.Errorf("title = %q, want empty", q.Title)
	}
	r, _ := FromMarkdown("arch", "p.md", "> # quoted\n\ntext\n", &Counter{}, nil)
	if r.Title != "" {
		t.Errorf("a nested H1 gave title %q", r.Title)
	}
}

type recordingIDs struct {
	Counter
	got []string
}

func (r *recordingIDs) Next() string {
	id := r.Counter.Next()
	r.got = append(r.got, id)
	return id
}

func TestFromMarkdownAllocatesInPreorder(t *testing.T) {
	src := "# T\n\n* a\n* b\n\n  | h |\n  |---|\n  | c |\n\n> q\n"
	ids := &recordingIDs{}
	p, _ := FromMarkdown("b", "p.md", src, ids, nil)
	if ids.got[0] != "n1" || p.ID != "p1" {
		t.Fatalf("first id %q, page %q", ids.got[0], p.ID)
	}
	var order []string
	var walk func(*Node)
	walk = func(n *Node) {
		if n.ID() != "" {
			order = append(order, n.ID())
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(p.Doc)
	want := ids.got[1:]
	if !reflect.DeepEqual(order, want) {
		t.Errorf("pre-order ids %v, allocated %v", order, want)
	}
	if len(order) < 10 {
		t.Errorf("only %d ids; the page should have more", len(order))
	}
}

func TestFromMarkdownUntidyPages(t *testing.T) {
	clean := "---\ntitle: T\n---\n\n# H\n\ntext\nmore\n\n```\ncode\n```\n"
	want, _ := FromMarkdown("b", "p.md", clean, &Counter{}, nil)
	for _, src := range []string{
		strings.ReplaceAll(clean, "\n", "\r\n"),
		"\uFEFF" + clean,
		"\uFEFF" + strings.ReplaceAll(clean, "\n", "\r\n"),
	} {
		got, probs := FromMarkdown("b", "p.md", src, &Counter{}, nil)
		jsonEqual(t, got, mustJSON(t, want))
		if len(probs) > 0 {
			t.Errorf("problems %+v", probs)
		}
	}
	for name, src := range map[string]string{"body only": "just text\n", "front only": "---\ntitle: T\n---\n", "empty": ""} {
		p, probs := FromMarkdown("b", "p.md", src, &Counter{}, nil)
		if len(probs) > 0 {
			t.Errorf("%s: problems %+v", name, probs)
		}
		if v := Validate(p.Doc); len(v) > 0 {
			t.Errorf("%s: %+v", name, v)
		}
	}
}

func TestFromMarkdownValidTrees(t *testing.T) {
	for _, src := range []string{"*a *b* c*\n", "**a **b** c**\n", "~~a ~~b~~ c~~\n", ":c[:d[x]]\n", "[x]()\n", "[x](<>)\n", "[]()\n", "[](<>)\n", "see []() here\n", "*[]()*\n", "[<img src=\"a.png\">](https://x)\n", "x :c[] y\n", "x :internal[] y\n", "x :c[]{k=v} y\n", "```mermaid alt=\"Say \\\"hi\\\"\"\ng\n```\n"} {
		p, _ := FromMarkdown("book", "p.md", src, &Counter{}, nil)
		if v := Validate(p.Doc); len(v) > 0 {
			t.Errorf("%q: schema problems %+v", src, v)
		}
	}
}

func TestFromMarkdownInlineMarksOnlyInsideMarks(t *testing.T) {
	for _, src := range []string{
		"[a](u) <b>x</b> y\\\nz[^1]\n\n[^1]: n\n",
		"# [a\\\nb](u)\n", // a heading folds the break to a space
		"x :c[<b>] y\n",   // unsupported: the html_block's error says it
	} {
		_, probs := FromMarkdown("book", "usage/p.md", src, &Counter{}, nil)
		for _, pr := range probs {
			if pr.Code == "inline-marks" {
				t.Errorf("%q: %+v", src, pr)
			}
		}
	}
}
