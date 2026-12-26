package tree

import (
	"encoding/json"
	"testing"
)

func TestNodeJSONIsProseMirrorJSON(t *testing.T) {
	doc := &Node{Type: "doc", Content: []*Node{{
		Type:  "heading",
		Attrs: map[string]any{"id": "n1", "level": 2},
		Content: []*Node{{
			Type: "text", Text: "Hi", Marks: []Mark{{Type: "strong"}},
		}},
	}}}
	const want = `{"type":"doc","content":[{"type":"heading","attrs":{"id":"n1","level":2},"content":[{"type":"text","text":"Hi","marks":[{"type":"strong"}]}]}]}`
	got, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
	var back Node
	if err := json.Unmarshal(got, &back); err != nil {
		t.Fatal(err)
	}
	again, err := json.Marshal(&back)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != want {
		t.Fatalf("re-marshal got %s", again)
	}
	if id := back.Content[0].ID(); id != "n1" {
		t.Fatalf("ID() = %q", id)
	}
	if id := (&Node{Type: "text"}).ID(); id != "" {
		t.Fatalf("ID() of idless node = %q", id)
	}
}

func TestCounterNext(t *testing.T) {
	c := &Counter{}
	for i, want := range []string{"n1", "n2", "n3"} {
		if got := c.Next(); got != want {
			t.Fatalf("call %d: got %q want %q", i+1, got, want)
		}
	}
	c = &Counter{}
	var got string
	for i := 0; i < 36; i++ {
		got = c.Next()
	}
	if got != "n10" {
		t.Fatalf("36th call = %q, want n10", got)
	}
	if got := (&Counter{N: 35}).Next(); got != "n10" {
		t.Fatalf("Counter{N:35}.Next() = %q, want n10", got)
	}
	var _ IDs = &Counter{}
}

func TestAttrAccessors(t *testing.T) {
	n := &Node{Attrs: map[string]any{"s": "x", "nil": nil, "i": 3}}
	if n.Attr("s") != "x" || n.Attr("missing") != nil {
		t.Fatal("Attr")
	}
	if n.AttrString("s") != "x" || n.AttrString("nil") != "" || n.AttrString("missing") != "" || n.AttrString("i") != "" {
		t.Fatal("AttrString")
	}
	if (&Node{}).AttrInt("x") != 0 {
		t.Fatal("AttrInt on nil attrs")
	}
}

func TestAttrIntAcceptsJSONNumbers(t *testing.T) {
	for _, v := range []any{int(2), int64(2), float64(2)} {
		n := &Node{Attrs: map[string]any{"level": v}}
		if got := n.AttrInt("level"); got != 2 {
			t.Errorf("%T: got %d", v, got)
		}
	}
}

func TestPageFlags(t *testing.T) {
	cases := []struct {
		front []Field
		in    bool
		norm  bool
	}{
		{[]Field{{"internal", "true"}}, true, false},
		{[]Field{{"internal", "false"}}, false, false},
		{nil, false, false},
		{[]Field{{"normative", "true"}}, false, true},
		{[]Field{{"normative", "false"}, {"internal", "true"}}, true, false},
		{[]Field{{"normative", "nonsense: ["}}, false, false},
	}
	for i, c := range cases {
		p := &Page{Front: c.front}
		if p.Internal() != c.in || p.Normative() != c.norm {
			t.Errorf("case %d: internal=%v normative=%v", i, p.Internal(), p.Normative())
		}
	}
}
