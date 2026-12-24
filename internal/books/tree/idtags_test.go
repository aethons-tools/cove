package tree

import (
	"fmt"
	"strings"
	"testing"
)

// failIDs allows the page id, then fails the test on any further id: a page
// whose blocks are all tagged needs no fresh ones.
type failIDs struct {
	t     *testing.T
	calls int
}

func (f *failIDs) Next() string {
	f.t.Helper()
	f.calls++
	if f.calls > 1 {
		f.t.Fatal("IDs.Next called for a block that was tagged")
	}
	return "n0"
}

// dump writes a tree as type#id, with text in quotes and children in braces.
func dump(n *Node) string {
	switch {
	case n.Type == TypeText:
		s := fmt.Sprintf("%q", n.Text)
		if len(n.Marks) > 0 {
			s += "+" + n.Marks[0].Type
		}
		return s
	}
	s := n.Type
	if id := n.ID(); id != "" {
		s += "#" + id
	}
	if n.Type == TypeCodeBlock {
		s += fmt.Sprintf("[%s]", n.AttrString("language"))
	}
	if len(n.Content) > 0 {
		var kids []string
		for _, k := range n.Content {
			kids = append(kids, dump(k))
		}
		s += "{" + strings.Join(kids, " ") + "}"
	}
	return s
}

func TestFromMarkdownReadsTags(t *testing.T) {
	tests := []struct{ name, src, want string }{
		{"heading", "## Statuses {#n12}\n", `heading#n12{"Statuses"}`},
		{"paragraph", "Text that\nwraps. {#n13}\n", `paragraph#n13{"Text that\nwraps."}`},
		{"definition", "Term {#n14}\n: {#n15} An outside service. {#n16}\n", `definition_list#n2{definition_term#n14{"Term"} definition_description#n15{paragraph#n16{"An outside service."}}}`},
		{"table", "<!-- {#n9} -->\n| {#n23} Blocked {#n24} | Waiting {#n25} |\n|---|---|\n| a {#n26} | b {#n27} |\n",
			`table#n9{table_row#n23{table_header#n24{"Blocked"} table_header#n25{"Waiting"}} table_row#n2{table_cell#n26{"a"} table_cell#n27{"b"}}}`},
		{"bullet item", "* {#n12} Install it. {#n13}\n", `bullet_list#n2{list_item#n12{paragraph#n13{"Install it."}}}`},
		{"ordered item", "1. {#n12} Install it. {#n13}\n", `ordered_list#n2{list_item#n12{paragraph#n13{"Install it."}}}`},
		{"task item", "* [x] {#n12} Done. {#n13}\n", `bullet_list#n2{list_item#n12{paragraph#n13{"Done."}}}`},
		{"blockquote", "> {#n7} Quoted. {#n8}\n", `blockquote#n7{paragraph#n8{"Quoted."}}`},
		{"footnote", "[^1]: {#n17} See there. {#n18}\n", `footnote_definition#n17{paragraph#n18{"See there."}}`},
		{"note", ":::note{#n9}\nx {#n3}\n:::\n", `note#n9{paragraph#n3{"x"}}`},
		{"code", "```yaml {#n30}\na: 1\n```\n", `code_block#n30[yaml]{"a: 1"}`},
		{"code no language", "``` {#n30}\na\n```\n", `code_block#n30[]{"a"}`},
		{"diagram", "```mermaid {#n30}\ngraph TD\n```\n", `diagram#n30{"graph TD"}`},
		{"image", "![Alt](images/x.png) {#n31}\n", `image#n31`},
		{"item image", "* {#n12} ![Alt](images/x.png) {#n31}\n", `bullet_list#n2{list_item#n12{image#n31}}`},
		{"quote image", "> {#n7} ![Alt](images/x.png) {#n8}\n", `blockquote#n7{image#n8}`},
		{"description image", "Term {#n14}\n: {#n15} ![Alt](images/x.png) {#n16}\n", `definition_list#n2{definition_term#n14{"Term"} definition_description#n15{image#n16}}`},
		{"rule", "<!-- {#n9} -->\n---\n", `horizontal_rule#n9`},
		{"html", "<!-- {#n9} -->\n<div>x</div>\n", `html_block#n9`},
		{"empty item", "* {#n12}\n", `bullet_list#n2{list_item#n12}`},
		{"item starting with code", "* {#n12}\n\n      code\n", `bullet_list#n2{list_item#n12{code_block#n3[]{"code"}}}`},
		{"empty first cell", "| {#n23} {#n24} | b {#n25} |\n|---|---|\n", `table#n2{table_row#n23{table_header#n24 table_header#n25{"b"}}}`},
		{"lone row tag", "| {#n23} | b {#n25} |\n|---|---|\n", `table#n2{table_row#n23{table_header#n3 table_header#n25{"b"}}}`},
		{"tag comment as last child", "> a {#n2}\n>\n> <!-- {#n9} -->\n", `blockquote#n3{paragraph#n2{"a"}}`},
		{"tag comment on tagged block", "<!-- {#n9} -->\n> a\n", `blockquote#n9{paragraph#n2{"a"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, probs := FromMarkdown("b", "p.md", tt.src, &Counter{}, nil)
			if len(probs) > 0 {
				t.Fatalf("problems: %+v", probs)
			}
			var kids []string
			for _, k := range p.Doc.Content {
				kids = append(kids, dump(k))
			}
			got := strings.Join(kids, " ")
			if got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
			if v := Validate(p.Doc); len(v) > 0 {
				t.Errorf("schema problems: %+v", v)
			}
		})
	}
}

func TestFromMarkdownFullyTaggedNeedsNoIDs(t *testing.T) {
	src := "# T {#n1}\n\n<!-- {#n5} -->\n* {#n2} a {#n3}\n\n<!-- {#n4} -->\n| {#n7} h {#n6} |\n|---|\n"
	p, probs := FromMarkdown("b", "p.md", src, &failIDs{t: t}, nil)
	if len(probs) > 0 {
		t.Fatalf("problems: %+v", probs)
	}
	if got := dump(p.Doc.Content[2]); got != `table#n4{table_row#n7{table_header#n6{"h"}}}` {
		t.Errorf("table = %s", got)
	}
}

func TestFromMarkdownTagMistakes(t *testing.T) {
	t.Run("duplicate id", func(t *testing.T) {
		p, probs := FromMarkdown("b", "p.md", "a {#n5}\n\nb {#n5}\n", &Counter{}, nil)
		second := p.Doc.Content[1]
		if p.Doc.Content[0].ID() != "n5" || second.ID() == "n5" || second.ID() == "" {
			t.Fatalf("ids %q %q", p.Doc.Content[0].ID(), second.ID())
		}
		if len(probs) != 1 || probs[0].Code != "duplicate-id" || probs[0].Level != "error" || probs[0].Node != second.ID() {
			t.Errorf("problems = %+v", probs)
		}
		if v := Validate(p.Doc); len(v) > 0 {
			t.Errorf("schema problems: %+v", v)
		}
	})
	t.Run("outer duplicate loses", func(t *testing.T) {
		p, probs := FromMarkdown("b", "p.md", "a {#n5}\n\n> {#n6} b {#n5}\n", &Counter{}, nil)
		bq := p.Doc.Content[1]
		if bq.ID() != "n6" || bq.Content[0].ID() == "n5" || len(probs) != 1 || probs[0].Node != bq.Content[0].ID() {
			t.Errorf("%s %+v", dump(bq), probs)
		}
	})
	tests := []struct{ name, src, want string }{
		{"malformed id", "a {#x1}\n", `paragraph#n2{"a {#x1}"}`},
		{"no space", "text{#n5}\n", `paragraph#n2{"text{#n5}"}`},
		{"escaped tag", "text \\{#n5}\n", `paragraph#n2{"text {#n5}"}`},
		{"escaped lone tag", "\\{#n5}\n", `paragraph#n2{"{#n5}"}`},
		{"escaped leading tag", "* \\{#n5} x\n", `bullet_list#n2{list_item#n3{paragraph#n4{"{#n5} x"}}}`},
		{"code span", "## a `{#n5}`\n", "heading#n2{\"a \" \"{#n5}\"+code}"},
		{"dropped row tag", "| b {#n24} |\n|---|\n", `table#n2{table_row#n3{table_header#n24{"b"}}}`},
		{"item with paragraph tag only", "* text {#n13}\n", `bullet_list#n2{list_item#n3{paragraph#n13{"text"}}}`},
		{"tag then text no space", "* {#n5}x\n", `bullet_list#n2{list_item#n3{paragraph#n4{"{#n5}x"}}}`},
		{"tag in strong", "**a {#n5}**\n", "paragraph#n2{\"a {#n5}\"+strong}"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, probs := FromMarkdown("b", "p.md", tt.src, &Counter{}, nil)
			if len(probs) > 0 {
				t.Fatalf("problems: %+v", probs)
			}
			var kids []string
			for _, k := range p.Doc.Content {
				kids = append(kids, dump(k))
			}
			if got := strings.Join(kids, " "); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
	t.Run("malformed directive id", func(t *testing.T) {
		p, probs := FromMarkdown("b", "p.md", ":::note{#x1}\nx\n:::\n", &Counter{}, nil)
		if p.Doc.Content[0].Type != TypeHTMLBlock || len(probs) != 1 || probs[0].Code != "unsupported-markdown" {
			t.Errorf("%s %+v", dump(p.Doc.Content[0]), probs)
		}
	})
}
