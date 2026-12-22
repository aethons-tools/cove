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
		{"# A\n\nHi.\n", "# A\n\nBye.\n", false},
	} {
		if got := SameAsIs([]byte(c.a), []byte(c.b)); got != c.same {
			t.Errorf("SameAsIs(%q, %q) = %v; want %v", c.a, c.b, got, c.same)
		}
	}
}
