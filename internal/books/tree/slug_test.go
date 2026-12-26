package tree

import (
	"encoding/json"
	"os"
	"testing"
)

func TestSlugMatchesGithubSlugger(t *testing.T) {
	raw, err := os.ReadFile("testdata/slugs.json")
	if err != nil {
		t.Fatal(err)
	}
	var runs []struct {
		Texts []string `json:"texts"`
		Slugs []string `json:"slugs"`
	}
	if err := json.Unmarshal(raw, &runs); err != nil {
		t.Fatal(err)
	}
	if len(runs) == 0 {
		t.Fatal("no golden runs")
	}
	for i, run := range runs {
		seen := map[string]int{}
		for j, text := range run.Texts {
			if got := Slug(text, seen); got != run.Slugs[j] {
				t.Errorf("run %d: Slug(%q) = %q, want %q", i, text, got, run.Slugs[j])
			}
		}
	}
}

func TestHeadingText(t *testing.T) {
	h := NewNode(TypeHeading, map[string]any{"level": 2},
		Text("Use "),
		Text("the", Mark{Type: MarkStrong}),
		Text(" "),
		Text("jam", Mark{Type: MarkCode}),
		Text(" "),
		Text("tool", Mark{Type: MarkLink, Attrs: map[string]any{"href": "x.md"}}),
	)
	if got := HeadingText(h); got != "Use the jam tool" {
		t.Errorf("HeadingText = %q", got)
	}
	h = NewNode(TypeHeading, map[string]any{"level": 2},
		NewNode(TypeInlineHTML, map[string]any{"raw": "<b>"}),
		NewNode(TypeFootnoteRef, map[string]any{"label": "1"}),
		NewNode(TypeHardBreak, nil),
		NewNode(TypeTitleLink, map[string]any{"href": "x.md"}),
	)
	if got := HeadingText(h); got != "" {
		t.Errorf("HeadingText of non-text inlines = %q, want empty", got)
	}
}

func TestHeadingSlugsCountsDuplicatesAcrossDepths(t *testing.T) {
	head := func(id string) *Node {
		return NewNode(TypeHeading, map[string]any{"id": id, "level": 2}, Text("Usage"))
	}
	doc := NewNode(TypeDoc, nil,
		head("n1"),
		NewNode(TypeInternal, map[string]any{"id": "n2"}, head("n3")),
	)
	got := HeadingSlugs(&Page{Doc: doc})
	if got["n1"] != "usage" || got["n3"] != "usage-1" || len(got) != 2 {
		t.Errorf("HeadingSlugs = %v", got)
	}
}

func TestHeadingTextAndSlugsSkipNil(t *testing.T) {
	if got := HeadingText(nil); got != "" {
		t.Errorf("HeadingText(nil) = %q", got)
	}
	h := NewNode(TypeHeading, map[string]any{"id": "n2", "level": 2}, Text("Use"), nil, Text(" it"))
	if got := HeadingText(h); got != "Use it" {
		t.Errorf("HeadingText with a nil entry = %q", got)
	}
	doc := NewNode(TypeDoc, nil, nil, h, NewNode(TypeNote, map[string]any{"id": "n3"}, nil))
	if got := HeadingSlugs(&Page{Doc: doc}); got["n2"] != "use-it" || len(got) != 1 {
		t.Errorf("HeadingSlugs = %v", got)
	}
	if got := HeadingSlugs(nil); len(got) != 0 {
		t.Errorf("HeadingSlugs(nil) = %v", got)
	}
}
