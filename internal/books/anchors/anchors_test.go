package anchors

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindAnchorsSkipsCodeAndReportsBadAnchors(t *testing.T) {
	text := "Run :mf-change[the old check]{req=COV-1 id=1} now.\n\n" +
		"`:mf-insert{req=COV-1 id=2}` is code.\n\n" +
		"::mf-change{req=COV-1 id=3}\n\n" +
		":::mf-delete{req=COV-1}\nGone.\n:::\n"
	anchors, problems := FindAnchors(text)
	if len(anchors) != 1 || anchors[0].Req != "COV-1" || anchors[0].ID != "1" || anchors[0].Kind != Change || anchors[0].Form != Inline {
		t.Fatalf("anchors = %+v, want the one inline change", anchors)
	}
	if got := text[anchors[0].Inner.Start:anchors[0].Inner.End]; got != "the old check" {
		t.Errorf("inner = %q, want the enclosed text", got)
	}
	want := []string{"mf-change can't be written as a leaf directive", "mf-delete needs a req and an id"}
	if len(problems) != len(want) {
		t.Fatalf("problems = %+v, want %q", problems, want)
	}
	for i, p := range problems {
		if p.Code != "bad-anchor" || p.Message != want[i] {
			t.Errorf("problem %d = %+v, want bad-anchor %q", i, p, want[i])
		}
	}
}

// The pages below have no anchor for protophor (micromark): an image's
// text is its alt, a string; an autolink is a URL; and a definition's title,
// in a setext heading's text too, is a string.
func TestFindAnchorsFindsNoneWhereMicromarkHasNoText(t *testing.T) {
	for name, text := range map[string]string{
		"image":                "See ![a :mf-change[X]{req=R id=1} b](i.png) here.\n",
		"image in a link":      "[![a :mf-insert{req=R id=1}](u)](v)\n",
		"link in an image":     "![x [y](z) :mf-insert{req=R id=1}](u)\n",
		"image reference":      "![a :mf-insert{req=R id=1}][B]\n\n[b]: /u\n",
		"image shortcut":       "![a :mf-insert{req=R id=1}]\n\n[a :mf-insert{req=R id=1}]: /u\n",
		"autolink":             "See <http://x/:mf-insert{req=R}> here.\n",
		"definition title":     "[a]: /u \":mf-change[X]{req=R id=1}\"\n\nText.\n",
		"title over setext":    "[a]: /u \":mf-change[X]{req=R id=1}\"\n===\n",
		"title over a heading": "[a]: /u \":mf-change[X]{req=R id=1}\"\nText\n---\n",
	} {
		anchors, problems := FindAnchors(text)
		if len(anchors) != 0 || len(problems) != 0 {
			t.Errorf("%s: anchors %+v, problems %+v; want none", name, anchors, problems)
		}
		if got := Strip(text); got != text {
			t.Errorf("%s: Strip = %q, want the page as is", name, got)
		}
	}
	// An image without a link or a definition is text.
	if anchors, _ := FindAnchors("![a :mf-insert{req=R id=1}](u v w)\n"); len(anchors) != 1 {
		t.Errorf("anchors = %+v, want the one in the brackets' text", anchors)
	}
}

func TestFindAnchorsCountsLinesAsMicromarkDoes(t *testing.T) {
	for _, text := range []string{
		"One\r\rTwo\r:mf-insert{req=R id=1}\r",
		"One\r\n\r\nTwo\r\n:mf-insert{req=R id=1}\r\n",
		"One\n\nTwo\n:mf-insert{req=R id=1}\n",
	} {
		anchors, _ := FindAnchors(text)
		if len(anchors) != 1 || anchors[0].Line != 4 {
			t.Errorf("FindAnchors(%q) = %+v, want one anchor on line 4", text, anchors)
		}
	}
}

func TestStripKeepsWhatChangesEncloseAndDropsInserts(t *testing.T) {
	text := "A :mf-change[*b*]{req=R id=1} c:mf-insert{req=R id=2}.\n\n:::mf-delete{req=R id=3}\nD.\n:::\n"
	if got, want := Strip(text), "A *b* c.\n\nD.\n"; got != want {
		t.Errorf("Strip = %q, want %q", got, want)
	}
}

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

func TestEnclosedHashIgnoresOtherAnchors(t *testing.T) {
	text := ":::mf-change{req=A id=1}\nOne :mf-change[two]{req=B id=1} three.\n:::\n"
	anchors, _ := FindAnchors(text)
	if got, want := EnclosedHash(text, anchors, anchors[0]), Hash("One two three."); got != want {
		t.Errorf("EnclosedHash = %s, want the hash of the stripped text, %s", got, want)
	}
}

func ptr(s string) *string { return &s }

// FuzzFindAnchors checks the scanner never fails on any text and keeps
// every anchor inside it.
func FuzzFindAnchors(f *testing.F) {
	mds, _ := filepath.Glob("testdata/markdown/*.md")
	for _, m := range mds {
		b, err := os.ReadFile(m)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(string(b))
	}
	f.Fuzz(func(t *testing.T, text string) {
		anchors, _ := FindAnchors(text)
		for _, a := range anchors {
			if a.Start < 0 || a.Start > a.End || a.End > len(text) {
				t.Fatalf("anchor %+v outside the text (%d bytes)", a, len(text))
			}
			if a.Inner != nil && (a.Inner.Start < a.Start || a.Inner.End > a.End || a.Inner.Start > a.Inner.End) {
				t.Fatalf("anchor %+v encloses text outside it", a)
			}
		}
		_ = Strip(text)
		_ = unmark(text)
	})
}
