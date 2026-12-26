package tree

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Test builders. Each block builder sets attrs.id; text nodes have none. An
// empty id leaves the id out, so a tree can be compared with ids removed.
// `para(id, content...)` is declared in tomd_test.go.

func txt(s string, marks ...Mark) *Node { return Text(s, marks...) }
func em() Mark                          { return Mark{Type: MarkEm} }
func strong() Mark                      { return Mark{Type: MarkStrong} }
func code() Mark                        { return Mark{Type: MarkCode} }
func link(href string) Mark             { return Mark{Type: MarkLink, Attrs: map[string]any{"href": href}} }

// blockOf is a node of type typ with attrs and id (when not empty).
func blockOf(id, typ string, attrs map[string]any, content ...*Node) *Node {
	n := NewNode(typ, attrs, content...)
	if id != "" {
		return withID(id, n)
	}
	return n
}

func doc(blocks ...*Node) *Node { return &Node{Type: TypeDoc, Content: blocks} }
func ps(id, s string) *Node     { return para(id, txt(s)) }

func heading(id string, level int, s string) *Node {
	return blockOf(id, TypeHeading, map[string]any{"level": level}, txt(s))
}
func bullets(id string, items ...*Node) *Node { return blockOf(id, TypeBulletList, nil, items...) }
func item(id string, blocks ...*Node) *Node   { return blockOf(id, TypeListItem, nil, blocks...) }
func table(id string, rows ...*Node) *Node    { return blockOf(id, TypeTable, nil, rows...) }
func row(id string, cells ...*Node) *Node     { return blockOf(id, TypeTableRow, nil, cells...) }
func header(id, s string) *Node               { return blockOf(id, TypeTableHeader, nil, txt(s)) }
func cell(id, s string) *Node                 { return blockOf(id, TypeTableCell, nil, txt(s)) }
func codeBlock(id, lang, src string) *Node {
	return blockOf(id, TypeCodeBlock, map[string]any{"language": lang}, txt(src))
}
func image(id, src, alt string) *Node {
	return blockOf(id, TypeImage, map[string]any{"src": src, "alt": alt})
}
func diagram(id, alt, src string) *Node {
	return blockOf(id, TypeDiagram, map[string]any{"alt": alt}, txt(src))
}
func titleLink(href string) *Node { return NewNode(TypeTitleLink, map[string]any{"href": href}) }

// pg is a page of book "arch" at path, labelled "arch/" + path without ".md",
// titled as FromMarkdown titles it.
func pg(id, path string, d *Node, front ...Field) *Page {
	p := &Page{ID: id, Book: "arch", Path: path, Label: "arch/" + strings.TrimSuffix(path, ".md"), Front: front, Doc: d}
	for _, n := range d.Content {
		if n.Type == TypeHeading && n.AttrInt("level") == 1 {
			p.Title = strings.TrimSpace(HeadingText(n))
			break
		}
	}
	return p
}

func pagesOf(ps ...*Page) Pages {
	out := Pages{}
	for _, p := range ps {
		out[p.ID] = p
	}
	return out
}

// samePages reports the first page whose JSON differs between got and want.
func samePages(t *testing.T, got, want Pages) {
	t.Helper()
	ids := map[string]bool{}
	for id := range got {
		ids[id] = true
	}
	for id := range want {
		ids[id] = true
	}
	var order []string
	for id := range ids {
		order = append(order, id)
	}
	sort.Strings(order)
	for _, id := range order {
		g, w := "null", "null"
		if p, ok := got[id]; ok {
			g = pageJSON(t, p)
		}
		if p, ok := want[id]; ok {
			w = pageJSON(t, p)
		}
		if g != w {
			t.Errorf("page %s differs:\n got  %s\n want %s", id, g, w)
			return
		}
	}
}

// seqIDs allocates "n" + base 36 of 10000+n, which match IDPattern.
type seqIDs struct{ n int }

func (s *seqIDs) Next() string {
	id := "n" + strconv.FormatInt(int64(10000+s.n), 36)
	s.n++
	return id
}

// stripIDs removes every attrs.id from n's tree and returns its JSON.
func stripIDs(t *testing.T, n *Node) string {
	t.Helper()
	c := cloneNode(n)
	var walk func(*Node)
	walk = func(n *Node) {
		delete(n.Attrs, "id")
		for _, k := range n.Content {
			walk(k)
		}
	}
	walk(c)
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestBuildersMatchFromMarkdown(t *testing.T) {
	src := "# T\n\nHello *you*\n\n- a\n\n| A |\n| - |\n| b |\n\n![Alt](x.png)\n\n```go\nx\n```\n"
	p, _ := FromMarkdown("arch", "t.md", src, &seqIDs{}, nil)
	want := doc(heading("", 1, "T"), para("", txt("Hello "), txt("you", em())), bullets("", item("", ps("", "a"))),
		table("", row("", header("", "A")), row("", cell("", "b"))), image("", "x.png", "Alt"), codeBlock("", "go", "x"))
	if got, w := stripIDs(t, p.Doc), stripIDs(t, want); got != w {
		t.Errorf("doc:\n got  %s\n want %s", got, w)
	}

	res := PagesResolver(pagesOf(pg("p9", "x.md", doc(heading("n90", 1, "X")))))
	p, _ = FromMarkdown("arch", "t.md", "See [](x.md) now\n", &seqIDs{}, res)
	want = doc(para("", txt("See "), titleLink("page:p9"), txt(" now")))
	if got, w := stripIDs(t, p.Doc), stripIDs(t, want); got != w {
		t.Errorf("title link doc:\n got  %s\n want %s", got, w)
	}
}
