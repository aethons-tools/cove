package anchors

import (
	"testing"
)

// StripMarksPage took StripPage's place in COV-971: these are its cases on
// marks, with the page's own blank run next to a mark's lines (COV-1011).
func TestStripMarksPageDropsTheLinesMarksLeaveBlank(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		{"mark between blocks", "A.\n\n:::mf-ins{req=R}\nN.\n:::\n\nB.\n", "A.\n\nB.\n"},
		{"mark next to the page's own blank run", "A.\n\n:::mf-ins{req=R}\nN.\n:::\n\n\n\nB.\n", "A.\n\nB.\n"},
		{"mark at the end", "A.\n\n:::mf-ins{req=R}\nN.\n:::\n", "A.\n"},
		{"mf-del keeps what it holds", "A.\n\n:::mf-del{req=R}\nD.\n:::\n\nB.\n", "A.\n\nD.\n\nB.\n"},
		{"the page's own blank lines", "A.\n\n\nB.\n", "A.\n\n\nB.\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := StripMarksPage(tc.text); got != tc.want {
				t.Errorf("StripMarksPage(%q) = %q, want %q", tc.text, got, tc.want)
			}
		})
	}
}

func TestHashCollapsesWhitespace(t *testing.T) {
	if Hash("a  b\n c ") != Hash(" a b c") {
		t.Error("Hash differs for text that differs only in whitespace")
	}
	if Hash("a b") == Hash("ab") {
		t.Error("Hash ignores a word break")
	}
	if got := Hash(""); got != "sha256:e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Errorf("Hash(\"\") = %s", got)
	}
}

func ptr(s string) *string { return &s }
