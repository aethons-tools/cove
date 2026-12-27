package anchors

import "testing"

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
