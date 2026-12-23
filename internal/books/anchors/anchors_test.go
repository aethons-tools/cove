package anchors

import (
	"os"
	"path/filepath"
	"strings"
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

func TestStripPageDropsTheLinesAnchorsLeaveBlank(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		{"leaf between blocks", "A.\n\n::mf-insert{req=R id=1}\n\nB.\n", "A.\n\nB.\n"},
		{"leaf at the end", "A.\n\n::mf-insert{req=R id=1}\n", "A.\n"},
		{"leaf at the end, no newline", "A.\n\n::mf-insert{req=R id=1}", "A.\n"},
		{"leaf at the start", "::mf-insert{req=R id=1}\n\nA.\n", "A.\n"},
		{"two leaves", "A.\n\n::mf-insert{req=R id=1}\n\n::mf-insert{req=S id=1}\n\nB.\n", "A.\n\nB.\n"},
		{"leaf before a line", "A.\n\n::mf-insert{req=R id=1}\nB.\n", "A.\n\nB.\n"},
		{"container", "A.\n\n:::mf-delete{req=R id=1}\nD.\n:::\n\nB.\n", "A.\n\nD.\n\nB.\n"},
		{"inline", "A :mf-insert{req=R id=1}b.\n\n\nC.\n", "A b.\n\n\nC.\n"},
		{"the page's own blank lines", "A.\n\n\nB.\n", "A.\n\n\nB.\n"},
		{"crlf", "A.\r\n\r\n::mf-insert{req=R id=1}\r\n\r\nB.\r\n", "A.\r\n\r\nB.\r\n"},
		{"in a quote", "> A.\n>\n> ::mf-insert{req=R id=1}\n>\n> B.\n", "> A.\n>\n> \n>\n> B.\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := StripPage(tc.text); got != tc.want {
				t.Errorf("StripPage(%q) = %q, want %q", tc.text, got, tc.want)
			}
			if Hash(StripPage(tc.text)) != PageHash(tc.text) {
				t.Errorf("StripPage(%q) hashes apart from Strip", tc.text)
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

func TestOverlayAppliesInAfterOrderAndMarks(t *testing.T) {
	page := "Run :mf-change[the old check]{req=COV-1 id=1}.\n"
	first := "the new check :mf-insert{req=COV-2 id=1}"
	second := "twice"
	anchors, _ := FindAnchors(page)
	b := Books{
		Pages: map[string]string{"guide/run.md": page},
		Requests: map[string]*Request{
			"COV-1": {ID: "COV-1", Slots: []Slot{{ID: "1", Anchored: ptr(EnclosedHash(page, anchors, anchors[0])), Text: &first}}},
			"COV-2": {ID: "COV-2", After: []string{"COV-1"}, Slots: []Slot{{ID: "1", Text: &second}}},
		},
	}
	o := Overlay(b, []string{"COV-2"})
	if strings.Join(o.Applied, " ") != "COV-1 COV-2" {
		t.Errorf("applied %v, want COV-1 (in COV-2's after) then COV-2", o.Applied)
	}
	if got, want := o.Pages["guide/run.md"], "Run the new check twice.\n"; got != want {
		t.Errorf("page = %q, want %q", got, want)
	}
	if got, want := o.Marked["guide/run.md"], "Run :overlay[the new check :overlay[twice]{req=COV-2}]{req=COV-1}.\n"; got != want {
		t.Errorf("marked = %q, want %q", got, want)
	}
}

// A blank line ends the paragraph a text directive's label is in: an
// inline slot whose text holds one is marked in parts, and applied as it is.
func TestOverlayMarksAnInlineSlotWithABlankLine(t *testing.T) {
	page := "> Run :mf-change[the old check]{req=COV-1 id=1} now.\n"
	anchors, _ := FindAnchors(page)
	for _, c := range []struct{ text, marked string }{
		{"the first part.\n\nThe second",
			"> Run :overlay[the first part.]{req=COV-1}\n\n:overlay[The second]{req=COV-1} now.\n"},
		{"one.\n\n  \n- two",
			"> Run :overlay[one.]{req=COV-1}\n\n  \n- :overlay[two]{req=COV-1} now.\n"},
		{"one.\n\n# Two\n\n```\na\n\nb\n```\n\n[three]",
			"> Run :overlay[one.]{req=COV-1}\n::overlay{req=COV-1 kind=new}\n# Two\n\n```\na\n\nb\n```\n\n::overlay-end\n\n:overlay[[three]]{req=COV-1} now.\n"},
		{"one.\r\n\r\nTwo\r\n\r\nthree",
			"> Run :overlay[one.]{req=COV-1}\r\n::overlay{req=COV-1 kind=new}\r\nTwo\r\n\r\n::overlay-end\r\n\r\n:overlay[three]{req=COV-1} now.\n"},
		{"one.\n    \nTwo\n\nthree",
			"> Run :overlay[one.]{req=COV-1}\n::overlay{req=COV-1 kind=new}    \nTwo\n\n::overlay-end\n\n:overlay[three]{req=COV-1} now.\n"},
		{"one.\n\t\nTwo\n\nthree",
			"> Run :overlay[one.]{req=COV-1}\n::overlay{req=COV-1 kind=new}\t\nTwo\n\n::overlay-end\n\n:overlay[three]{req=COV-1} now.\n"},
		// What a mark can't hold stays unmarked.
		{"Intro:\n\n- one\n\n    - deep",
			"> Run :overlay[Intro:]{req=COV-1}\n::overlay{req=COV-1 kind=new}\n- one\n\n::overlay-end\n\n:overlay[    - deep]{req=COV-1} now.\n"},
		{"\r\n    ~~~\r\n\r\n    ]",
			"> Run :overlay[\r\n    ~~~]{req=COV-1}\r\n\r\n:overlay[    &#93;]{req=COV-1} now.\n"},
		{"a\n\n```\ncode\n```",
			"> Run :overlay[a]{req=COV-1}\n\n```\ncode\n``` now.\n"},
		{"a\n\n```\nx\n\ny",
			"> Run :overlay[a]{req=COV-1}\n\n```\nx\n\ny now.\n"},
	} {
		b := Books{
			Pages:    map[string]string{"p.md": page},
			Requests: map[string]*Request{"COV-1": {ID: "COV-1", Slots: []Slot{{ID: "1", Anchored: ptr(EnclosedHash(page, anchors, anchors[0])), Text: &c.text}}}},
		}
		o := Overlay(b, []string{"COV-1"})
		if got, want := o.Pages["p.md"], "> Run "+c.text+" now.\n"; got != want {
			t.Errorf("page = %q, want %q", got, want)
		}
		if got := o.Marked["p.md"]; got != c.marked {
			t.Errorf("marked = %q, want %q", got, c.marked)
		}
		// Every mark is a directive the book build renders, and nothing in
		// the marked text is left as a label's brackets.
		if marks, want := overlayMarks(c.marked), strings.Count(c.marked, ":overlay"); marks != want {
			t.Errorf("%q: %d marks parse as directives, want %d", c.marked, marks, want)
		}
	}
}

// overlayMarks counts the overlay directives marked text parses to.
func overlayMarks(marked string) int {
	var marks int
	var visit func(n *node)
	visit = func(n *node) {
		for _, k := range n.children {
			if strings.HasPrefix(k.name, "overlay") {
				marks++
			}
			visit(k)
		}
	}
	visit(parse(marked))
	return marks
}

// A bare GFM URL with a bracket stays outside the marks, where a character
// reference in it would show as written; in a link, emphasis or autolink,
// where a mark's edge would break it, the text stays unmarked.
func TestOverlayKeepsABracketInABareURL(t *testing.T) {
	page := "Run :mf-change[old]{req=COV-1 id=1} now.\n"
	anchors, _ := FindAnchors(page)
	for _, c := range []struct{ text, marked string }{
		{"see http://a/] x", "Run :overlay[see ]{req=COV-1}http://a/] :overlay[x]{req=COV-1} now.\n"},
		{"see http://a/[ x", "Run :overlay[see ]{req=COV-1}http://a/[ :overlay[x]{req=COV-1} now.\n"},
		{"see www.a.b/]).", "Run :overlay[see ]{req=COV-1}www.a.b/]). now.\n"},
		{"[see http://a/] x]", "Run :overlay[[see http://a/] x&#93;]{req=COV-1} now.\n"},
		{"[http://a/](http://b) `]`", "Run :overlay[[http://a/](http://b) ]{req=COV-1}`]` now.\n"},
		{"[a](http://d/]) x", "Run [a](http://d/]) x now.\n"},
		{"![a](http://d/]) x", "Run ![a](http://d/]) x now.\n"},
		{"[a](http://d/]) and `]`", "Run [a](http://d/]) and `]` now.\n"},
		{"see *http://a/]* x", "Run see *http://a/]* x now.\n"},
		{"see ~~http://a/]~~ x", "Run see ~~http://a/]~~ x now.\n"},
		{"see <http://a/]> x", "Run see <http://a/]> x now.\n"},
		{"*see http://a/] x*", "Run *see http://a/] x* now.\n"},
		{"see `]` and http://a/] x", "Run :overlay[see ]{req=COV-1}`]`:overlay[ and ]{req=COV-1}http://a/] :overlay[x]{req=COV-1} now.\n"},
		// A backtick in a URL starts no code span.
		{"http://a/` x `]` y", "Run :overlay[http://a/` x ]{req=COV-1}`]`:overlay[ y]{req=COV-1} now.\n"},
		// What can't hold a URL before it doesn't keep it in the mark.
		{"(a) http://a/] x", "Run :overlay[(a) ]{req=COV-1}http://a/] :overlay[x]{req=COV-1} now.\n"},
		{"snake_case http://a/] x", "Run :overlay[snake_case ]{req=COV-1}http://a/] :overlay[x]{req=COV-1} now.\n"},
		{"1 < 2 http://a/] x", "Run :overlay[1 < 2 ]{req=COV-1}http://a/] :overlay[x]{req=COV-1} now.\n"},
		// What might hold it does.
		{"[a](b http://a/] x", "Run [a](b http://a/] x now.\n"},
		{"_a http://a/] x_", "Run _a http://a/] x_ now.\n"},
		{"<a href=http://a/] x>", "Run <a href=http://a/] x> now.\n"},
	} {
		b := Books{
			Pages:    map[string]string{"p.md": page},
			Requests: map[string]*Request{"COV-1": {ID: "COV-1", Slots: []Slot{{ID: "1", Anchored: ptr(EnclosedHash(page, anchors, anchors[0])), Text: &c.text}}}},
		}
		o := Overlay(b, []string{"COV-1"})
		if got, want := o.Pages["p.md"], "Run "+c.text+" now.\n"; got != want {
			t.Errorf("page = %q, want %q", got, want)
		}
		if got := o.Marked["p.md"]; got != c.marked {
			t.Errorf("marked = %q, want %q", got, c.marked)
		}
		if got, want := overlayMarks(c.marked), strings.Count(c.marked, ":overlay"); got != want {
			t.Errorf("%q: %d marks parse as directives, want %d", c.marked, got, want)
		}
	}
}

// Overlay's marks come off the applied text whatever the anchor's line is
// in: a part they can't be put round stays unmarked, and an end marker the
// text holds with no opening marker before it stays.
func TestOverlayAppliesAnInlineSlotInAnyContainer(t *testing.T) {
	for _, lead := range []string{"", "> ", "- ", "> - ", "1. x\n\n   "} {
		page := lead + "Run :mf-change[old]{req=COV-1 id=1} now.\n"
		anchors, _ := FindAnchors(page)
		for _, text := range []string{"Intro:\n\n- one\n\n    - deep", "\r\n    ~~~\r\n\r\n    ]", "a\n\n```\nx\n\ny", "one\n    \n# Two\n\n> three",
			"one\n\n::overlay-end\n\ntwo"} {
			b := Books{
				Pages:    map[string]string{"p.md": page},
				Requests: map[string]*Request{"COV-1": {ID: "COV-1", Slots: []Slot{{ID: "1", Anchored: ptr(EnclosedHash(page, anchors, anchors[0])), Text: &text}}}},
			}
			if got, want := Overlay(b, []string{"COV-1"}).Pages["p.md"], strings.Replace(page, ":mf-change[old]{req=COV-1 id=1}", text, 1); got != want {
				t.Errorf("%q in %q: page = %q, want %q", text, page, got, want)
			}
		}
	}
}

func TestOverlayLeavesOutARequestInConflict(t *testing.T) {
	page := ":::mf-change{req=A id=1}\nText :mf-insert{req=B id=1}.\n:::\n"
	anchors, _ := FindAnchors(page)
	text := "New."
	b := Books{
		Pages: map[string]string{"p.md": page},
		Requests: map[string]*Request{
			"A": {ID: "A", Slots: []Slot{{ID: "1", Anchored: ptr(EnclosedHash(page, anchors, anchors[0])), Text: &text}}},
			"B": {ID: "B", Slots: []Slot{{ID: "1", Text: &text}}},
		},
	}
	o := OverlayAll(b)
	if len(o.Left) != 1 || o.Left[0].Req != "B" || o.Left[0].Reason != "conflict" || strings.Join(o.Left[0].With, ",") != "A" {
		t.Errorf("left = %+v, want B in conflict with A", o.Left)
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
