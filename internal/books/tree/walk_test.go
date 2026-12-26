package tree

import (
	"io/fs"
	"strings"
	"testing"
)

func TestPlainText(t *testing.T) {
	tests := []struct {
		name string
		n    *Node
		want string
	}{
		{"marks", para("n1", txt("a "), txt("b", strong())), "a b"},
		{"table", table("n1", row("n2", header("n3", "A"), header("n4", "B")), row("n5", cell("n6", "c"), cell("n7", "d"))), "A B c d"},
		{"image", image("n1", "x.png", "Alt"), "Alt"},
		{"hard break", para("n1", txt("a"), &Node{Type: TypeHardBreak}, txt("b")), "a b"},
		{"title link", para("n1", txt("See "), titleLink("page:p2"), txt(" now")), "See  now"},
	}
	for _, tt := range tests {
		if got := PlainText(tt.n); got != tt.want {
			t.Errorf("%s: PlainText = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestTextblockCoversFromMarkdown(t *testing.T) {
	fsys := snapshotFS(t)
	counter := &Counter{}
	var checked, inlineKids, titleLinks, headers int
	for _, rel := range bookPages(t, fsys, "metafore/books") {
		b, err := fs.ReadFile(fsys, "metafore/books/"+rel)
		if err != nil {
			t.Fatal(err)
		}
		book, rest, _ := strings.Cut(rel, "/")
		p, _ := FromMarkdown(book, rest, string(b), counter, nil)
		var walk func(n *Node)
		walk = func(n *Node) {
			switch n.Type {
			case TypeTitleLink:
				titleLinks++
			case TypeTableHeader:
				headers++
			}
			checked++
			var inline, block int
			for _, c := range n.Content {
				if isInline(c) {
					inline++
				} else {
					block++
					if c.ID() == "" {
						t.Errorf("%s: %s has a child %s that is neither inline nor has an id", rel, n.Type, c.Type)
					}
				}
			}
			if inline > 0 && block == 0 {
				inlineKids++
				if !textblock(n) {
					t.Errorf("%s: %s has only inline children but isn't a textblock", rel, n.Type)
				}
			}
			if textblock(n) && block > 0 {
				t.Errorf("%s: textblock %s has a block child", rel, n.Type)
			}
			for _, c := range n.Content {
				walk(c)
			}
		}
		walk(p.Doc)
	}
	if checked == 0 || inlineKids == 0 || titleLinks == 0 || headers == 0 {
		t.Errorf("snapshot too thin: nodes %d, textblocks %d, title links %d, headers %d", checked, inlineKids, titleLinks, headers)
	}
}

func TestLocate(t *testing.T) {
	p := pg("p1", "a.md", doc(heading("n1", 1, "A"), table("n2", row("n3", header("n4", "H")), row("n5", cell("n6", "c"), cell("n7", "d")))))
	n, par, i, ok := locate(p, "n2")
	if !ok || n.ID() != "n2" || par != p.Doc || i != 1 {
		t.Errorf("doc child: %v %v %d %v", n, par == p.Doc, i, ok)
	}
	n, par, i, ok = locate(p, "n7")
	if !ok || n.ID() != "n7" || par.ID() != "n5" || i != 1 {
		t.Errorf("cell: %v %v %d %v", n, par, i, ok)
	}
	if _, _, _, ok := locate(p, "nope"); ok {
		t.Error("a missing id was found")
	}
	if pid, ok := findNode(pagesOf(p), "n6"); !ok || pid != "p1" {
		t.Errorf("findNode = %q %v", pid, ok)
	}
	if got := blockIDs(p.Doc.Content[1].Content[1]); strings.Join(got, ",") != "n5,n6,n7" {
		t.Errorf("blockIDs = %v", got)
	}
}

func TestClonePagesIsDeep(t *testing.T) {
	orig := pagesOf(pg("p1", "a.md", doc(heading("n1", 1, "A"),
		para("n2", txt("x", link("page:p2"))), image("n3", "x.png", "a")), Field{"k", "v"}))
	before := pageJSON(t, orig["p1"])
	c := clonePages(orig)["p1"]
	c.Doc.Content[0].Content[0].Text = "Z"
	c.Doc.Content[2].Attrs["alt"] = "z"
	c.Doc.Content[1].Content[0].Marks[0].Attrs["href"] = "z"
	c.Doc.Content[1].Content[0].Marks[0].Type = "z"
	c.Front[0].Value = "z"
	c.Doc.Content = c.Doc.Content[:1]
	if after := pageJSON(t, orig["p1"]); after != before {
		t.Errorf("original changed:\n%s\n%s", before, after)
	}
}
