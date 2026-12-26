package tree

import (
	"regexp"
	"testing"
)

func TestHash(t *testing.T) {
	a := para("n1", txt("hi"))
	tests := []struct {
		name string
		x, y *Node
		same bool
	}{
		{"same node twice", a, cloneNode(a), true},
		{"nil attrs vs empty map", &Node{Type: TypeParagraph}, &Node{Type: TypeParagraph, Attrs: map[string]any{}}, true},
		{"int vs float64", &Node{Type: TypeHeading, Attrs: map[string]any{"level": 2}}, &Node{Type: TypeHeading, Attrs: map[string]any{"level": float64(2)}}, true},
		{"one rune", para("n1", txt("hi")), para("n1", txt("ho")), false},
		{"a child's id", item("n1", ps("n2", "x")), item("n1", ps("n3", "x")), false},
	}
	for _, tt := range tests {
		if got := Hash(tt.x) == Hash(tt.y); got != tt.same {
			t.Errorf("%s: equal = %v, want %v", tt.name, got, tt.same)
		}
	}
	if h := Hash(a); !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(h) {
		t.Errorf("Hash = %q, want 16 hex digits", h)
	}
}

func TestPageHash(t *testing.T) {
	p := pg("p1", "a.md", doc(heading("n1", 1, "A")), Field{"k", "v"})
	h := PageHash(p)
	if PageHash(clonePages(pagesOf(p))["p1"]) != h {
		t.Error("a clone's hash differs")
	}
	change := map[string]func(*Page){
		"doc":   func(p *Page) { p.Doc.Content[0].Content[0].Text = "B" },
		"front": func(p *Page) { p.Front[0].Value = "w" },
		"path":  func(p *Page) { p.Path = "b.md" },
	}
	for name, f := range change {
		c := clonePages(pagesOf(p))["p1"]
		f(c)
		if PageHash(c) == h {
			t.Errorf("hash didn't change with %s", name)
		}
	}
}

func TestPageHashEmptyFrontIsNil(t *testing.T) {
	a := pg("p1", "a.md", doc(heading("n1", 1, "A")))
	b := clonePages(pagesOf(a))["p1"]
	a.Front, b.Front = []Field{}, nil
	if PageHash(a) != PageHash(b) {
		t.Error("an empty front hashes unlike a nil one")
	}
}
