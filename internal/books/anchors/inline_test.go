package anchors

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

func TestInlinesMatchTheBookBuild(t *testing.T) {
	for _, name := range markdownCases(t) {
		t.Run(name, func(t *testing.T) {
			src := readFile(t, filepath.Join("testdata/markdown", name+".md"))
			want := readFile(t, filepath.Join("testdata/markdown", name+".inlines"))
			if got := dumpInlines(parseText(src)); got != want {
				t.Errorf("inlines differ from the book build's:\n%s", firstDiff(want, got))
			}
		})
	}
}

// dumpInlines writes a page's inline nodes in the format of testdata/markdown/*.inlines.
func dumpInlines(tt *textTree) string {
	var b strings.Builder
	var inl func(nodes []*inline, depth int)
	inl = func(nodes []*inline, depth int) {
		for _, n := range nodes {
			fmt.Fprintf(&b, "%s%s %d-%d", strings.Repeat("  ", depth), n.kind, n.start, n.end)
			switch n.kind {
			case "text", "inlineCode", "html":
				b.WriteString(" " + jsonString(n.value))
			}
			switch n.kind {
			case "link", "image", "linkReference", "imageReference":
				if n.kind == "link" || n.kind == "image" {
					b.WriteString(" url=" + jsonString(n.url))
					if n.title != "" {
						b.WriteString(" title=" + jsonString(n.title))
					}
				}
			}
			if n.ident != "" {
				b.WriteString(" id=" + jsonString(n.ident))
			}
			if n.refType != "" {
				b.WriteString(" ref=" + n.refType)
			}
			if n.kind == "textDirective" {
				b.WriteString(" " + n.name)
			}
			b.WriteByte('\n')
			if n.kind != "image" && n.kind != "imageReference" {
				inl(n.children, depth+1)
			}
		}
	}
	var walk func(n *node)
	walk = func(n *node) {
		for _, c := range n.children {
			switch {
			case c.kind == kindParagraph, c.kind == kindHeading:
				b.WriteString("block\n")
				inl(tt.inlines[c], 0)
			case c.kind == kindLeafDirective:
				b.WriteString("leafDirective\n")
				inl(tt.inlines[c], 0)
			case c.kind == kindTable:
				for _, row := range tt.cells[c] {
					for _, cell := range row {
						b.WriteString("block\n")
						inl(cell, 0)
					}
				}
			}
			walk(c)
		}
	}
	walk(tt.root)
	return b.String()
}

func TestInlinesOfCovesPagesMatchTheBookBuild(t *testing.T) {
	var want map[string]string
	if err := json.Unmarshal([]byte(readFile(t, "testdata/golden/cove-metafore-inlines.json")), &want); err != nil {
		t.Fatal(err)
	}
	fsys := tarFS(t, "testdata/cove-metafore.tar.gz")
	n := 0
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".md") {
			return err
		}
		n++
		text, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256([]byte(dumpInlines(parseText(string(text)))))
		if got := "sha256:" + hex.EncodeToString(sum[:]); got != want[p] {
			t.Errorf("%s: inlines differ from the book build's", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n != len(want) {
		t.Errorf("%d pages, want %d", n, len(want))
	}
}
