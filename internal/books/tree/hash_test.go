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
	p := pg("p1", doc(heading("n1", 1, "A")), Field{"k", "v"})
	h := PageHash(p)
	if PageHash(clonePages(pagesOf(p))["p1"]) != h {
		t.Error("a clone's hash differs")
	}
	change := map[string]func(*Page){
		"doc":   func(p *Page) { p.Doc.Content[0].Content[0].Text = "B" },
		"front": func(p *Page) { p.Front[0].Value = "w" },
		"book":  func(p *Page) { p.Book = "help" },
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
	a := pg("p1", doc(heading("n1", 1, "A")))
	b := clonePages(pagesOf(a))["p1"]
	a.Front, b.Front = []Field{}, nil
	if PageHash(a) != PageHash(b) {
		t.Error("an empty front hashes unlike a nil one")
	}
}

// PathPageHash is the PageHash Jam gave a page while pages had paths: this
// value is what that code answered for the page.
func TestPathPageHash(t *testing.T) {
	p := &Page{ID: "p1", Book: "help", Front: []Field{{"summary", "s"}},
		Doc: NewNode(TypeDoc, nil, NewNode(TypeHeading, map[string]any{"id": "n1", "level": 1}, Text("Start")))}
	if got := PathPageHash(p, "guides/start.md"); got != "503c70401d9a2169" {
		t.Errorf("PathPageHash = %s; want 503c70401d9a2169", got)
	}
	if PathPageHash(p, "") == PageHash(p) {
		t.Error("PathPageHash with no path is PageHash")
	}
}
