package tree

import (
	"encoding/json"
	"reflect"
	"testing"
)

func seg(op string, runs ...*Node) Segment { return Segment{Op: op, Runs: runs} }

func runsJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestWordDiff(t *testing.T) {
	hb := func() *Node { return NewNode(TypeHardBreak, nil) }
	tests := []struct {
		name string
		was  []*Node
		now  []*Node
		want []Segment
	}{
		{"same", []*Node{txt("a b")}, []*Node{txt("a b")}, []Segment{seg("=", txt("a b"))}},
		{"one word", []*Node{txt("the red fox")}, []*Node{txt("the blue fox")},
			[]Segment{seg("=", txt("the ")), seg("-", txt("red")), seg("+", txt("blue")), seg("=", txt(" fox"))}},
		{"bold one word", []*Node{txt("the red fox")}, []*Node{txt("the "), txt("red", strong()), txt(" fox")},
			[]Segment{seg("=", txt("the ")), seg("-", txt("red")), seg("+", txt("red", strong())), seg("=", txt(" fox"))}},
		{"punctuation", []*Node{txt("Hello, world.")}, []*Node{txt("Hello; world.")},
			[]Segment{seg("=", txt("Hello")), seg("-", txt(",")), seg("+", txt(";")), seg("=", txt(" world."))}},
		{"insert word", []*Node{txt("a c")}, []*Node{txt("a b c")},
			[]Segment{seg("=", txt("a ")), seg("+", txt("b ")), seg("=", txt("c"))}},
		{"hard break", []*Node{txt("a"), hb(), txt("b")}, []*Node{txt("a b")},
			[]Segment{seg("=", txt("a")), seg("-", hb()), seg("+", txt(" ")), seg("=", txt("b"))}},
		{"title link", []*Node{txt("See "), titleLink("page:p2"), txt(" now")}, []*Node{txt("See "), titleLink("page:p2"), txt(" here")},
			[]Segment{seg("=", txt("See "), titleLink("page:p2"), txt(" ")), seg("-", txt("now")), seg("+", txt("here"))}},
		{"cjk", []*Node{txt("日本語です")}, []*Node{txt("日本語でした")},
			[]Segment{seg("=", txt("日本語で")), seg("-", txt("す")), seg("+", txt("した"))}},
		{"empty", nil, []*Node{txt("x")}, []Segment{seg("+", txt("x"))}},
		{"empty marks are no marks", []*Node{txt("the red fox")}, []*Node{{Type: TypeText, Text: "the blue fox", Marks: []Mark{}}},
			[]Segment{seg("=", txt("the ")), seg("-", txt("red")), seg("+", txt("blue")), seg("=", txt(" fox"))}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := WordDiff(tt.was, tt.now)
			if g, w := runsJSON(t, got), runsJSON(t, tt.want); g != w {
				t.Errorf("WordDiff:\n got  %s\n want %s", g, w)
			}
		})
	}
}

func TestWordDiffDoesNotChangeItsInput(t *testing.T) {
	was := []*Node{txt("the red fox", em())}
	now := []*Node{txt("the blue fox", em())}
	before := runsJSON(t, [][]*Node{was, now})
	WordDiff(was, now)
	changedSpans(was, now)
	mergeRuns(was, now, was)
	if after := runsJSON(t, [][]*Node{was, now}); after != before {
		t.Errorf("input changed: %s -> %s", before, after)
	}
}

func TestChangedSpans(t *testing.T) {
	tests := []struct {
		name     string
		was, now string
		want     []span
	}{
		{"word", "the red fox", "the blue fox", []span{{4, 7}}},
		{"insertion", "a c", "a b c", []span{{2, 2}}},
		{"same", "a b", "a b", nil},
	}
	for _, tt := range tests {
		got := changedSpans([]*Node{txt(tt.was)}, []*Node{txt(tt.now)})
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: spans %v, want %v", tt.name, got, tt.want)
		}
	}
	// A non-text node is one unit.
	got := changedSpans([]*Node{txt("ab "), titleLink("page:p2"), txt(" cd")}, []*Node{txt("ab "), titleLink("page:p2"), txt(" ce")})
	if want := []span{{5, 7}}; !reflect.DeepEqual(got, want) {
		t.Errorf("with a link: spans %v, want %v", got, want)
	}
}

func TestOverlaps(t *testing.T) {
	tests := []struct {
		a, b span
		want bool
	}{
		{span{1, 3}, span{2, 4}, true},
		{span{1, 3}, span{3, 5}, false},
		{span{2, 2}, span{1, 3}, true},
		{span{3, 3}, span{3, 3}, true},
		{span{1, 1}, span{1, 3}, true},
		{span{3, 3}, span{1, 3}, true},
		{span{0, 1}, span{2, 3}, false},
	}
	for _, tt := range tests {
		if got := overlaps(tt.a, tt.b); got != tt.want {
			t.Errorf("overlaps(%v, %v) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
		if got := overlaps(tt.b, tt.a); got != tt.want {
			t.Errorf("overlaps(%v, %v) = %v, want %v", tt.b, tt.a, got, tt.want)
		}
	}
}

func TestMergeRuns(t *testing.T) {
	tests := []struct {
		name              string
		was, mine, theirs []*Node
		want              []*Node
		ok                bool
	}{
		{"different words", []*Node{txt("a b c d")}, []*Node{txt("A b c d")}, []*Node{txt("a b c D")}, []*Node{txt("A b c D")}, true},
		{"same word", []*Node{txt("a b c")}, []*Node{txt("a B c")}, []*Node{txt("a X c")}, nil, false},
		{"two insertions at one place", []*Node{txt("a c")}, []*Node{txt("a b c")}, []*Node{txt("a x c")}, nil, false},
		{"marks survive", []*Node{txt("a b c d")}, []*Node{txt("A b c d")},
			[]*Node{txt("a b c "), txt("d", strong())}, []*Node{txt("A b c "), txt("d", strong())}, true},
	}
	for _, tt := range tests {
		got, ok := mergeRuns(tt.was, tt.mine, tt.theirs)
		if ok != tt.ok {
			t.Errorf("%s: ok = %v, want %v", tt.name, ok, tt.ok)
			continue
		}
		if ok {
			if g, w := runsJSON(t, got), runsJSON(t, tt.want); g != w {
				t.Errorf("%s:\n got  %s\n want %s", tt.name, g, w)
			}
		}
	}
}
