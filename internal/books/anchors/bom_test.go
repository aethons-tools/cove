package anchors

import (
	"slices"
	"strings"
	"testing"
)

const bom = "\ufeff"

// A page that starts with a byte-order mark has the anchors, front matter
// and edits of the same page without it, at offsets that count the mark.
func TestFindAnchorsAfterABOM(t *testing.T) {
	for _, text := range []string{
		"::mf-insert{req=A id=1}\n",
		":::mf-change{req=A id=1}\nOld.\n:::\n",
		"Run :mf-change[it]{req=A id=1} now.\n",
		"---\ntitle: T\n---\n::mf-insert{req=A id=1}\n",
	} {
		want, _ := FindAnchors(text)
		got, problems := FindAnchors(bom + text)
		if len(got) != 1 || len(problems) > 0 {
			t.Fatalf("%q: anchors %+v, problems %+v", bom+text, got, problems)
		}
		a, w := got[0], want[0]
		if a.Start != w.Start+len(bom) || a.End != w.End+len(bom) || a.Line != w.Line {
			t.Errorf("%q: anchor %+v, want %+v moved by the mark", bom+text, a, w)
		}
		if w.Inner != nil && (a.Inner == nil || *a.Inner != (Span{w.Inner.Start + len(bom), w.Inner.End + len(bom)})) {
			t.Errorf("%q: encloses %+v, want %+v moved by the mark", bom+text, a.Inner, w.Inner)
		}
		if got, want := Strip(bom+text), bom+Strip(text); got != want {
			t.Errorf("Strip = %q, want %q", got, want)
		}
	}
	for _, text := range []string{":::mf-ins{req=A}\n\nText.\n\n:::\n\nMore.\n", ":::mf-del{req=A}\n\nText.\n\n:::\n"} {
		drop := func(text string) string {
			marks, _ := FindMarks(text)
			return splice(text, []edit{dropEdit(text, marks, 0)})
		}
		if got, want := drop(bom+text), bom+drop(text); got != want {
			t.Errorf("dropEdit(%q) = %q, want %q", bom+text, got, want)
		}
	}
	fp := readFront(bom + "---\ntitle: T\n---\nText.\n")
	if f, ok := fp.field("title"); !ok || f.value != "T" || f.start != len(bom)+4 {
		t.Errorf("front matter %+v", fp)
	}
	if got, want := applyFront(bom+"Text.\n", []FrontEntry{{Field: "title", Text: ptr("T")}}), bom+"---\ntitle: T\n---\nText.\n"; got != want {
		t.Errorf("front matter added: %q, want %q", got, want)
	}
}

func TestOpsAndApplyAfterABOM(t *testing.T) {
	front := reqR + "front:\n  p.md:\n    summary:\n      was: A page\n      text: The page\n"
	added := reqR + "front:\n  p.md:\n    owner:\n      text: me\n"
	bare := strings.SplitN(opsPage, "---\n", 3)[2]
	for _, c := range []struct {
		name, req string
		ops       []Op
	}{
		{"change in the first block", reqR, []Op{{Op: "change", Page: "p.md", Find: "Releases", Text: str("Release notes")}}},
		{"insert before the first block", reqR, []Op{{Op: "insert", Page: "p.md", Find: "# Releases", Before: true, Text: str("Intro.\n\nMore.\n")}}},
		{"delete the first block", reqR, []Op{{Op: "delete", Page: "p.md", Find: "# Releases"}}},
		{"page", reqR, []Op{{Op: "page", Page: "p.md", Text: str(strings.Replace(opsPage, "# Releases", "Intro.\n\n# Release notes", 1))}}},
		// The bare page has no summary to change.
		{"front entry", front, nil},
		{"front entry that adds a field", added, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			// The page edited, applied, and overlaid.
			run := func(page string) [3]string {
				b := opsBooks(t, map[string]string{"p.md": page}, map[string]string{"R": c.req})
				if c.ops != nil {
					ops := slices.Clone(c.ops)
					for i, op := range ops {
						if op.Op == "page" {
							ops[i].Text = str(page[:bomLen(page)] + *op.Text)
						}
					}
					b, _ = edited(t, b, "R", ops...)
				}
				res, err := ApplyMarks(b, "R")
				if err != nil {
					t.Fatalf("ApplyMarks: %v", err)
				}
				return [3]string{b.Pages["p.md"], res.Written["p.md"], OverlayAllMarks(b).Pages["p.md"]}
			}
			pages := []string{opsPage, bare}
			if c.name == "front entry" {
				pages = pages[:1]
			}
			for _, page := range pages {
				plain, marked := run(page), run(bom+page)
				if plain[1] == page {
					t.Fatal("ApplyMarks changed nothing")
				}
				for i, what := range []string{"edited", "applied", "overlaid"} {
					if marked[i] != bom+plain[i] {
						t.Errorf("page %s:\n%q\nwant\n%q", what, marked[i], bom+plain[i])
					}
				}
			}
		})
	}
}
