package books

import "testing"

func TestSameAsIs(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"# A\n\nHi.\n", "# A\n\nHi.\n", true},
		{"# A\n\nHi.\n\n\n", "# A\n\nHi.\n", true},
		{"# A\n\n\n\nHi.\n", "# A\n\nHi.\n", true},
		{"\n# A\n\nHi.\n", "# A\n\nHi.\n", true},
		{"# A\n  \nHi.\n", "# A\n\nHi.\n", true},
		{"# A\nHi.\n", "# A\n\nHi.\n", false},
		// Blank lines in fenced code count; after the fence they don't.
		{"```\na\n\nb\n```\n\n\nHi.\n", "```\na\nb\n```\n\nHi.\n", false},
		{"~~~~\na\n~~~\n\n\nb\n~~~~\n", "~~~~\na\n~~~\n\nb\n~~~~\n", false},
		{"```go\na\n\nb\n```\n\n\nHi.\n", "```go\na\n\nb\n```\n\nHi.\n", true},
		{"# A\n\nHi.\n", "# A\n\nBye.\n", false},
	} {
		if got := SameAsIs([]byte(c.a), []byte(c.b)); got != c.same {
			t.Errorf("SameAsIs(%q, %q) = %v; want %v", c.a, c.b, got, c.same)
		}
	}
}
