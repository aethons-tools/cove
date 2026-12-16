package ident

import (
	"math"
	"strings"
	"testing"
)

func TestFormatShortEdges(t *testing.T) {
	for _, c := range []struct {
		n    uint64
		want string
	}{
		{1, "chn_aa0001"},
		{2, "chn_aa0002"},
		{9999, "chn_aa9999"},
		{10000, "chn_ab0001"},
		{22 * 9999, "chn_az9999"},
		{22*9999 + 1, "chn_ba0001"},
		{484 * 9999, "chn_zz9999"},
		{484*9999 + 1, "chn_aaa0001"},
		{(484 + 22*22*22) * 9999, "chn_zzz9999"},
		{(484+22*22*22)*9999 + 1, "chn_aaaa0001"},
	} {
		got := FormatShort(Channel, c.n)
		if got != c.want {
			t.Errorf("FormatShort(chn, %d) = %q, want %q", c.n, got, c.want)
		}
		k, n, err := ParseShort(got)
		if err != nil || k != Channel || n != c.n {
			t.Errorf("ParseShort(%q) = %q, %d, %v; want chn, %d", got, k, n, err, c.n)
		}
	}
}

func TestFormatShortCountsTwoLetters(t *testing.T) {
	// Two letters give 4,839,516 short ids of a kind.
	if got := FormatShort(Blob, 4_839_516); got != "blb_zz9999" {
		t.Fatalf("FormatShort(blb, 4839516) = %q", got)
	}
}

func TestFormatShortSortsByNumber(t *testing.T) {
	prev := FormatShort(Board, 1)
	for n := uint64(2); n < 300_000; n += 997 {
		s := FormatShort(Board, n)
		if !(len(s) == len(prev) && s > prev) {
			t.Fatalf("%q (n=%d) does not sort after %q", s, n, prev)
		}
		prev = s
	}
}

func TestShortRoundTripsEveryKindAndLargeNumbers(t *testing.T) {
	for _, k := range ShortKinds() {
		for _, n := range []uint64{1, 9999, 10000, 4_839_516, 4_839_517, 1 << 40, math.MaxUint64} {
			s := FormatShort(k, n)
			if !IsShort(s) {
				t.Fatalf("IsShort(%q) = false", s)
			}
			gk, gn, err := ParseShort(s)
			if err != nil || gk != k || gn != n {
				t.Fatalf("ParseShort(%q) = %q, %d, %v; want %q, %d", s, gk, gn, err, k, n)
			}
		}
	}
}

func TestParseShortIsLenient(t *testing.T) {
	for in, want := range map[string]string{
		"CHN_AA0042":  "chn_aa0042",
		"Ses_Ab1032":  "ses_ab1032",
		"brd_aao0o7":  "brd_aa0007",
		"blb_aaIOO2":  "blb_aa1002",
		"apt_zzl0i1":  "apt_zz1011",
		"acc_aaa0001": "acc_aaa0001",
	} {
		k, n, err := ParseShort(in)
		if err != nil {
			t.Errorf("ParseShort(%q): %v", in, err)
			continue
		}
		if got := FormatShort(k, n); got != want {
			t.Errorf("ParseShort(%q) formats as %q, want %q", in, got, want)
		}
	}
}

func TestParseShortRejects(t *testing.T) {
	for _, s := range []string{
		"",
		"chn",
		"chn_",
		"aa0001",
		"chn_a0001",  // one letter
		"chn_aa001",  // three digits
		"chn_aa0000", // digits start at 0001
		"chn_ai0001", // i is not a letter of short ids
		"chn_au0001", // nor u
		"chn_ao0001", // nor o
		"chn_aa00x1", // a letter in the digits
		"chn_aa-001", //
		"usr_aa0001", // users have names, not short ids
		"wrk_aa0001", // nor units
		"xyz_aa0001", // no such kind
		"chn_" + strings.Repeat("z", 20) + "9999", // past 2⁶⁴
		"chn_cckbsskexcsx1897",                    // 2⁶⁴ exactly
		string(New(Channel)),                      // a full id
	} {
		if IsShort(s) {
			t.Errorf("IsShort(%q) = true", s)
		}
		if _, _, err := ParseShort(s); err == nil {
			t.Errorf("ParseShort(%q) = nil error", s)
		}
	}
}

func TestFormatShortPanics(t *testing.T) {
	for name, f := range map[string]func(){
		"zero":      func() { FormatShort(Channel, 0) },
		"no shorts": func() { FormatShort(User, 1) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			f()
		}()
	}
}
