package intercom

import "testing"

func TestDeliveredBody(t *testing.T) {
	cases := map[string]string{
		"!! hi":          "hi",
		"!!hi":           "hi",
		"!!  hi":         " hi", // one space only
		"!!":             "",
		"!! ":            "",
		"  !! hi":        "  hi",
		"\n\t!! hi":      "\n\thi",
		"!!\nhi":         "\nhi",
		"!! !! hi":       "!! hi", // stripped once
		"hi !! there":    "hi !! there",
		"! hi":           "! hi",
		"!!!x":           "!x",
		"hi":             "hi",
		"":               "",
		"  plain, kept ": "  plain, kept ",
	}
	for in, want := range cases {
		if got := DeliveredBody(in); got != want {
			t.Errorf("DeliveredBody(%q) = %q, want %q", in, got, want)
		}
	}
}
