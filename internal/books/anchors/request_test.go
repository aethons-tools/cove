package anchors

import (
	"slices"
	"testing"
)

// TestParseRequestReadsYAML12 checks request.yml texts yaml.v3 reads
// otherwise than protophor's yaml package; each want is what protophor's
// parseRequest gives.
func TestParseRequestReadsYAML12(t *testing.T) {
	const head = "title: T\nchangelog: C\n"
	cases := []struct {
		name, yml string
		title     string
		after     []string
		slots     []string // id=text of each slot, in order
		problems  []string
	}{
		// Text yaml.v3 refuses.
		{name: "text starting with a tab", yml: head + "slots:\n  1:\n    text: |-\n      \tindented\n      next\n",
			slots: []string{"1=\tindented\nnext"}},
		{name: "text only a tab", yml: head + "slots:\n  1:\n    text: |-\n      \t\n", slots: []string{"1=\t"}},
		{name: "text a tab kept", yml: head + "slots:\n  1:\n    text: |+\n      \t\n", slots: []string{"1=\t\n"}},
		{name: "text after a blank line", yml: head + "slots:\n  1:\n    text: |-\n\n      \tx\n", slots: []string{"1=\n\tx"}},
		{name: "a sequence's text", yml: head + "after:\n  - |-\n    \tx\n", after: []string{"\tx"}},
		{name: "a title ending in >", yml: "title: Document the shell prompts $ and >\nchangelog: C\nslots:\n  1:\n    text: |-\n      \tx\n",
			title: "Document the shell prompts $ and >", slots: []string{"1=\tx"}},
		{name: "a comment ending in |", yml: head + "# the text: |\nslots:\n  1:\n    text: |-\n      \tx\n", slots: []string{"1=\tx"}},
		{name: "a tagged text", yml: head + "slots:\n  1:\n    text: !!str |-\n      \tx\n", slots: []string{"1=\tx"}},
		{name: "a sequence's tagged text", yml: head + "after:\n  - !!str |-\n    \tx\n", after: []string{"\tx"}},
		{name: "a tag on its own line", yml: head + "after:\n  - !!str\n    |-\n    \tx\n", after: []string{"\tx"}},
		{name: "a key's tag on its own line", yml: head + "slots:\n  1:\n    text: !!str\n      |-\n      \tx\n", slots: []string{"1=\tx"}},
		{name: "an anchor on its own line, then a comment", yml: head + "after:\n  - &a # c\n\n    # d\n    |-\n    \tx\n", after: []string{"\tx"}},
		{name: "a sequence's text after a key", yml: head + "slots:\n  - - |-\n      \tx\n", problems: []string{"slots must map slot ids to slots"}},
		{name: "a line only a tab", yml: "title: T\n\t\nchangelog: C\n  \t\n"},
		{name: "line separators", yml: "title: a\xe2\x80\xa8b\nchangelog: C\nslots:\n  1:\n    text: |-\n      a\xe2\x80\xa8b\xe2\x80\xa9c\xc2\x85d\n      e\n",
			title: "a\u2028b", slots: []string{"1=a\u2028b\u2029c\u0085d\ne"}},
		{name: "a surrogate pair", yml: "title: \"x\x5cuD83D\x5cude00y\"\nchangelog: C\nslots:\n  \"\x5cuD83D\x5cuDE00\":\n    text: '\x5cuD83D\x5cuDE00'\n",
			title: "x\U0001F600y", slots: []string{"\U0001F600=\x5cuD83D\x5cuDE00"}},
		// Text yaml.v3 refuses that protophor refuses too.
		{name: "a tab less indented", yml: head + "slots:\n  1:\n    text: |-\n      a\n  \t\n      b\n",
			problems: []string{"isn't valid YAML: line 5: found a tab character where an indentation space is expected"}},
		// Text yaml.v3 refuses that protophor reads ("\tx\ny"), but that
		// writeRequest never writes: ParseRequest refuses it still, rather
		// than read it otherwise.
		{name: "a folded text starting with a tab", yml: head + "slots:\n  1:\n    text: >-\n      \tx\n      y\n",
			problems: []string{"isn't valid YAML: line 5: found a tab character where an indentation space is expected"}},
		// YAML 1.1 forms that are text in YAML 1.2.
		{name: "dates", yml: "title: 2026-12-21\nchangelog: 2026-12-21 12:00:00\nafter: [2026-12-21]\nslots:\n  1:\n    text: 2026-12-21T10:00:00Z\n",
			title: "2026-12-21", after: []string{"2026-12-21"}, slots: []string{"1=2026-12-21T10:00:00Z"}},
		{name: "underscores", yml: "title: 1_000\nchangelog: 0b101\n", title: "1_000"},
		{name: "a date tagged", yml: "title: !!timestamp 2026-12-21\nchangelog: C\n", problems: []string{"title must be text"}},
		{name: "a number", yml: "title: 017\nchangelog: C\n", problems: []string{"title must be text"}},
		// Slot ids.
		{name: "slot ids", yml: head + "slots:\n  017:\n    text: a\n  1_000:\n    text: b\n  0o17:\n    text: c\n  0x1F:\n    text: d\n  0b1:\n    text: e\n  -0:\n    text: f\n",
			slots: []string{"0=f", "15=c", "17=a", "31=d", "1_000=b", "0b1=e"}},
		{name: "a null slot id", yml: head + "slots:\n  ~:\n    text: a\n  x:\n    text: b\n  \"\":\n    text: c\n", slots: []string{"=c", "x=b"}},
		{name: "017 and 17", yml: head + "slots:\n  017:\n    text: a\n  17:\n    text: b\n",
			problems: []string{"isn't valid YAML: Map keys must be unique at line 6, column 3:"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, problems := ParseRequest("ME", c.yml)
			var got []string
			for _, p := range problems {
				got = append(got, p.Message[len(RequestYML+": "):])
			}
			if !slices.Equal(got, c.problems) {
				t.Fatalf("problems = %q, want %q", got, c.problems)
			}
			if r == nil {
				return
			}
			title := c.title
			if title == "" && c.problems == nil {
				title = "T"
			}
			if c.problems == nil && r.Title != title {
				t.Errorf("title = %q, want %q", r.Title, title)
			}
			if !slices.Equal(r.After, c.after) {
				t.Errorf("after = %q, want %q", r.After, c.after)
			}
			var slots []string
			for _, s := range r.Slots {
				slots = append(slots, s.ID+"="+*s.Text)
			}
			if !slices.Equal(slots, c.slots) {
				t.Errorf("slots = %q, want %q", slots, c.slots)
			}
		})
	}
}
