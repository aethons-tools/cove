package anchors

import (
	"encoding/json"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The convert golden files are Convert's own output, reviewed by hand:
// protophor has no conversion. Run with -update to write them again.
var update = flag.Bool("update", false, "write the convert golden files again")

// convertTrees are the trees Convert is checked on: protophor's fixtures,
// and the snapshot of cove's books.
func convertTrees(t *testing.T) map[string]fs.FS {
	t.Helper()
	trees := map[string]fs.FS{"cove-metafore": tarFS(t, "testdata/cove-metafore.tar.gz")}
	for _, name := range fixtureTrees {
		trees[name] = os.DirFS(filepath.Join(fixtures, name))
	}
	return trees
}

func revisionOf(page string) string { return "rev:" + page }

func TestConvertMatchesGolden(t *testing.T) {
	for name, fsys := range convertTrees(t) {
		t.Run(name, func(t *testing.T) {
			b, _, err := Load(fsys)
			if err != nil {
				t.Fatal(err)
			}
			m, problems := Convert(b, revisionOf)
			// The pages Convert changed, and every request's request.yml and
			// new pages.
			pages := map[string]string{}
			for p, text := range m.Pages {
				if text != b.Pages[p] {
					pages[p] = text
				}
			}
			requests := map[string]any{}
			for id, r := range m.Requests {
				yml, err := WriteMarkRequest(r)
				if err != nil {
					yml = "refused: " + err.Error()
				}
				requests[id] = map[string]any{"request.yml": yml, "files": r.Files}
			}
			got, err := json.MarshalIndent(map[string]any{"pages": pages, "requests": requests, "problems": problemsOf(problems)}, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			golden := filepath.Join("testdata/convert", name+".json")
			if *update {
				if err := os.WriteFile(golden, append(got, '\n'), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want := readFile(t, golden)
			if strings.TrimSpace(want) != string(got) {
				t.Errorf("Convert differs from %s (go test -run TestConvertMatchesGolden -update writes it):\n%s", golden, firstDiff(strings.TrimSpace(want), string(got)))
			}
		})
	}
}

// TestConvertKeepsTheText checks Convert against protophor's model on
// every tree: each page's as-is text is the same, and, on protophor's
// fixtures, so is each page with a request applied (and those in its
// after), where protophor's overlay (its golden file) applies it whole;
// whitespace and block quote markers aside, which the markup's lines
// change.
func TestConvertKeepsTheText(t *testing.T) {
	for name, fsys := range convertTrees(t) {
		t.Run(name, func(t *testing.T) {
			b, _, err := Load(fsys)
			if err != nil {
				t.Fatal(err)
			}
			m, _ := Convert(b, revisionOf)
			for p, text := range b.Pages {
				if got, want := squash(marksApplied(m.Pages[p], nil)), squash(Strip(text)); got != want {
					t.Errorf("%s as-is:\n%s", p, firstDiff(want, got))
				}
			}
			if name == "cove-metafore" {
				return // its golden file holds digests of the pages, not their text
			}
			var golden struct {
				Overlay map[string]struct {
					Pages   map[string]string `json:"pages"`
					Applied []string          `json:"applied"`
					Left    []Left            `json:"left"`
				} `json:"overlay"`
			}
			if err := json.Unmarshal([]byte(readFile(t, "testdata/golden/"+name+".json")), &golden); err != nil {
				t.Fatal(err)
			}
			compared := 0
			for _, id := range sortedKeys(b.Requests) {
				o := golden.Overlay[id]
				if len(o.Left) > 0 {
					continue
				}
				set := map[string]bool{}
				for _, a := range o.Applied {
					set[a] = true
				}
				for p, text := range o.Pages {
					conv, ok := m.Pages[p]
					if !ok {
						continue
					}
					compared++
					if got, want := squash(marksApplied(conv, set)), squash(Strip(text)); got != want {
						t.Errorf("%s with %s applied:\n%s", p, id, firstDiff(want, got))
					}
				}
			}
			if compared == 0 && name != "fixture-requests-check" {
				t.Error("no page compared with a request applied")
			}
		})
	}
}

// marksApplied returns text with the requests in set applied and the
// others' marks as-is: their mf-ins go with what they hold, and each
// mf-del keeps it. A mark's markup goes.
func marksApplied(text string, set map[string]bool) string {
	marks, _ := FindMarks(text)
	var render func(parent, start, end int) string
	render = func(parent, start, end int) string {
		var b strings.Builder
		at := start
		for i, mk := range marks {
			nearest := -1
			if len(mk.Within) > 0 {
				nearest = mk.Within[len(mk.Within)-1]
			}
			if nearest != parent || mk.Start < start || mk.End > end {
				continue
			}
			b.WriteString(text[at:mk.Start])
			if keep := (mk.Kind == Ins) == set[mk.Req]; keep && mk.Inner != nil {
				b.WriteString(render(i, mk.Inner.Start, mk.Inner.End))
			}
			at = mk.End
		}
		b.WriteString(text[at:end])
		return b.String()
	}
	return render(-1, 0, len(text))
}

// squash drops whitespace and block quote markers.
func squash(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '>' || isJSSpace(r) {
			return -1
		}
		return r
	}, s)
}

func TestFindMarks(t *testing.T) {
	text := "# Page\n\n" +
		":::mf-del{req=COV-1}\nOld text with :mf-ins[a word]{req=COV-2}.\n:::\n" +
		":::mf-ins{req=COV-1}\nNew text.\n:::\n\n" +
		"A line :mf-del[was]{req=COV-3}:mf-ins[is]{req=COV-3} here.\n\n" +
		"```md\n:mf-ins[code]{req=COV-4}\n```\n"
	marks, problems := FindMarks(text)
	if len(problems) > 0 {
		t.Fatalf("problems: %+v", problems)
	}
	type got struct {
		Req    string
		Kind   MarkKind
		Form   Form
		Inner  string
		Line   int
		Within []int
	}
	var gots []got
	for _, m := range marks {
		g := got{Req: m.Req, Kind: m.Kind, Form: m.Form, Line: m.Line, Within: m.Within}
		if m.Inner != nil {
			g.Inner = text[m.Inner.Start:m.Inner.End]
		}
		gots = append(gots, g)
	}
	want := []got{
		{"COV-1", Del, Container, "Old text with :mf-ins[a word]{req=COV-2}.", 3, []int{}},
		{"COV-2", Ins, Inline, "a word", 4, []int{0}},
		{"COV-1", Ins, Container, "New text.", 6, []int{}},
		{"COV-3", Del, Inline, "was", 10, []int{}},
		{"COV-3", Ins, Inline, "is", 10, []int{}},
	}
	gj, _ := json.Marshal(gots)
	wj, _ := json.Marshal(want)
	if string(gj) != string(wj) {
		t.Errorf("FindMarks:\n got %s\nwant %s", gj, wj)
	}
}

func TestFindMarksBadMarks(t *testing.T) {
	for name, text := range map[string]string{
		"leaf":         "::mf-ins{req=COV-1}\n",
		"other name":   ":mf-change[x]{req=COV-1 id=1}\n",
		"no req":       ":mf-del[x]{id=1}\n",
		"label":        ":::mf-del[label]{req=COV-1}\nText.\n:::\n",
		"fence taken":  ":::mf-del{req=COV-1}\n:::mf-ins{req=COV-2}\nText.\n:::\n:::\n",
		"never closed": ":::mf-ins{req=COV-1}\nText.\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, problems := FindMarks(text)
			if len(problems) == 0 || problems[0].Code != "bad-mark" {
				t.Errorf("problems = %+v, want a bad-mark", problems)
			}
		})
	}
}

func TestConvertLengthensFences(t *testing.T) {
	b := ProtophorBooks{
		Pages: map[string]string{"p.md": ":::mf-change{req=A id=1}\nOld.\n:::\n"},
		Requests: map[string]*Request{
			"A": {ID: "A", Slots: []Slot{{ID: "1", Anchored: ptr(Hash("Old.")), Text: ptr("New,\n\n:::mf-change{req=B id=1}\nInner.\n:::\n")}}},
			"B": {ID: "B", Slots: []Slot{{ID: "1", Anchored: ptr(Hash("Inner.")), Text: ptr("Newer.\n")}}},
		},
	}
	m, problems := Convert(b, revisionOf)
	if len(problems) > 0 {
		t.Fatalf("problems: %+v", problems)
	}
	want := ":::mf-del{req=A}\nOld.\n:::\n" +
		"::::mf-ins{req=A}\nNew,\n\n:::mf-del{req=B}\nInner.\n:::\n:::mf-ins{req=B}\nNewer.\n:::\n::::\n"
	if got := m.Pages["p.md"]; got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestConvertRequestFields(t *testing.T) {
	page := "---\nsummary: Old summary.\n---\n# Gone\n"
	b := ProtophorBooks{
		Pages: map[string]string{"gone.md": page, "kept.md": page},
		Requests: map[string]*Request{"A": {
			ID: "A", Title: "T", Changelog: "C", After: []string{"B"},
			Removes: []Removal{{Page: "gone.md", Hash: PageHash(page)}},
			Front:   []FrontEntry{{Page: "kept.md", Field: "summary", Anchored: ptr(Hash("Old summary.")), Text: ptr("New summary.")}},
		}},
	}
	m, problems := Convert(b, revisionOf)
	if len(problems) > 0 {
		t.Fatalf("problems: %+v", problems)
	}
	yml, err := WriteMarkRequest(m.Requests["A"])
	if err != nil {
		t.Fatal(err)
	}
	want := "title: T\nchangelog: C\nafter:\n  - B\nremoves:\n  gone.md: rev:gone.md\nfront:\n  kept.md:\n    summary:\n      was: |-\n        Old summary.\n      text: |-\n        New summary.\n"
	if yml != want {
		t.Errorf("request.yml:\n%s\nwant:\n%s", yml, want)
	}
}

func TestParseMarkRequest(t *testing.T) {
	r, problems := ParseMarkRequest("A", "title: T\nchangelog: C\nremoves:\n  a.md: 12\nfront:\n  b.md:\n    summary:\n      was: Old.\n")
	if len(problems) > 0 {
		t.Fatalf("problems: %+v", problems)
	}
	if r.Removes[0].Revision != "12" || *r.Front[0].Was != "Old." || r.Front[0].Text != nil {
		t.Errorf("request: %+v", r)
	}
	for name, text := range map[string]string{
		"slots":       "title: T\nchangelog: C\nslots:\n  1:\n    text: x\n",
		"no revision": "title: T\nchangelog: C\nremoves:\n  a.md:\n",
		"anchored":    "title: T\nchangelog: C\nfront:\n  b.md:\n    summary:\n      anchored: sha256:00\n",
		"empty entry": "title: T\nchangelog: C\nfront:\n  b.md:\n    summary: {}\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, problems := ParseMarkRequest("A", text); len(problems) == 0 {
				t.Error("no problem")
			}
		})
	}
}

func TestConvertExact(t *testing.T) {
	h := func(s string) *string { return ptr(Hash(s)) }
	for _, tc := range []struct {
		name, page string
		slots      []Slot
		bSlots     []Slot
		want       string
		problem    string
	}{
		{"unclosed at the end with no final newline", ":::mf-delete{req=A id=1}\nOld.", []Slot{{ID: "1", Anchored: h("Old.")}}, nil,
			":::mf-del{req=A}\nOld.\n:::", ""},
		{"unclosed delete in a list item", "- :::mf-delete{req=A id=1}\n  Old.\n- next\n", []Slot{{ID: "1", Anchored: h("Old.")}}, nil,
			"- :::mf-del{req=A}\n  Old.\n  :::\n- next\n", ""},
		{"unclosed change in a list item", "- :::mf-change{req=A id=1}\n  Old.\n- next\n", []Slot{{ID: "1", Anchored: h("Old."), Text: ptr("New.\n")}}, nil,
			"- :::mf-del{req=A}\n  Old.\n  :::\n  :::mf-ins{req=A}\n  New.\n  :::\n- next\n", ""},
		{"a container around a longer fence", "::::note\n:::mf-change{req=A id=1}\nOld.\n:::\n::::\n", []Slot{{ID: "1", Anchored: h("Old."), Text: ptr(":::tip\nHi.\n:::\n")}}, nil,
			":::::note\n:::mf-del{req=A}\nOld.\n:::\n::::mf-ins{req=A}\n:::tip\nHi.\n:::\n::::\n:::::\n", ""},
		{"CRLF", ":::mf-change{req=A id=1}\r\nOld.\r\n:::\r\n", []Slot{{ID: "1", Anchored: h("Old."), Text: ptr("New,\nnewer.\n")}}, nil,
			":::mf-del{req=A}\r\nOld.\r\n:::\r\n:::mf-ins{req=A}\r\nNew,\r\nnewer.\r\n:::\r\n", ""},
		{"an anchor in its own request's other slot", "::mf-insert{req=A id=1}\n", []Slot{{ID: "1", Text: ptr("x :mf-insert{req=A id=2}\n")}, {ID: "2", Text: ptr("y")}}, nil,
			":::mf-ins{req=A}\nx \n:::\n", "self-nested"},
		{"an unclosed container at the end of a page", "::::note\n:::mf-change{req=A id=1}\nOld.\n:::", []Slot{{ID: "1", Anchored: h("Old."), Text: ptr("New.\n")}}, nil,
			"::::note\n:::mf-del{req=A}\nOld.\n:::\n:::mf-ins{req=A}\nNew.\n:::", ""},
		{"a container with no mark stays as written", ":::note\nText.\n\n    :::\n\n:::\n", nil, nil,
			":::note\nText.\n\n    :::\n\n:::\n", ""},
		{"an unclosed container with no mark", "::::note\n:::tip\nx\n:::", nil, nil,
			"::::note\n:::tip\nx\n:::", ""},
		{"a container in a slot's text around a mark whose fence grew", "::mf-insert{req=A id=1}\n",
			[]Slot{{ID: "1", Text: ptr("::::tip\n:::mf-change{req=B id=1}\nOld.\n:::\n::::\n")}},
			[]Slot{{ID: "1", Anchored: h("Old."), Text: ptr(":::note\nNew.\n:::\n")}},
			"::::::mf-ins{req=A}\n:::::tip\n:::mf-del{req=B}\nOld.\n:::\n::::mf-ins{req=B}\n:::note\nNew.\n:::\n::::\n:::::\n::::::\n", ""},
		// The old Overlay marked such a slot in parts; a text directive's
		// label can't hold a blank line, so its text is lost.
		{"an inline slot with a blank line", "a :mf-insert{req=A id=1} b\n", []Slot{{ID: "1", Text: ptr("x\n\ny")}}, nil,
			"a  b\n", "bad-mark"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := ProtophorBooks{Pages: map[string]string{"p.md": tc.page}, Requests: map[string]*Request{"A": {ID: "A", Slots: tc.slots}}}
			if tc.bSlots != nil {
				b.Requests["B"] = &Request{ID: "B", Slots: tc.bSlots}
			}
			m, problems := Convert(b, revisionOf)
			if got := m.Pages["p.md"]; got != tc.want {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
			var codes []string
			for _, p := range problems {
				codes = append(codes, p.Code)
			}
			want := []string{}
			if tc.problem != "" {
				want = []string{tc.problem}
			}
			if strings.Join(codes, ",") != strings.Join(want, ",") {
				t.Errorf("problems: %+v, want %v", problems, want)
			}
		})
	}
}
