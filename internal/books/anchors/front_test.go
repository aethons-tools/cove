package anchors

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// frontPage is a page whose front matter has a field in each YAML form: a
// quoted string, a list, a block scalar, and a plain one.
const frontTestPage = `---
summary: "Old: the summary."
tags:
  - a
  - b
read_when: |
  You are here.
  Or there.
owns: x
---

# Title

Intro.
`

func TestReadFrontValues(t *testing.T) {
	fp := readFront(frontTestPage)
	got := map[string]string{}
	var names []string
	for _, f := range fp.fields {
		names = append(names, f.name)
		got[f.name] = f.value
	}
	if !slices.Equal(names, []string{"summary", "tags", "read_when", "owns"}) {
		t.Fatalf("fields = %q", names)
	}
	want := map[string]string{
		"summary":   `"Old: the summary."`,
		"tags":      "- a\n- b",
		"read_when": "|\n  You are here.\n  Or there.",
		"owns":      "x",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("values = %q, want %q", got, want)
	}
	if v := frontValueOf("# No front matter\n", "summary"); v != nil {
		t.Errorf("a page with no front matter has summary %q", *v)
	}
}

// Each kind of entry, on each YAML form, applied: every other byte of the
// page stays as it was.
func TestApplyFrontEntries(t *testing.T) {
	for _, c := range []struct {
		name  string
		entry FrontChange
		want  string
	}{
		{"change a quoted string", FrontChange{Field: "summary", Was: ptr(`"Old: the summary."`), Text: ptr(`"New: the summary."`)},
			strings.Replace(frontTestPage, `"Old: the summary."`, `"New: the summary."`, 1)},
		{"change a list", FrontChange{Field: "tags", Was: ptr("- a\n- b"), Text: ptr("- c\n- d\n- e")},
			strings.Replace(frontTestPage, "  - a\n  - b\n", "  - c\n  - d\n  - e\n", 1)},
		{"change a block scalar", FrontChange{Field: "read_when", Was: ptr("|\n  You are here.\n  Or there."), Text: ptr(">-\n  Folded\n  text.")},
			strings.Replace(frontTestPage, "read_when: |\n  You are here.\n  Or there.\n", "read_when: >-\n  Folded\n  text.\n", 1)},
		{"change a list to a string", FrontChange{Field: "tags", Was: ptr("- a\n- b"), Text: ptr("'none'")},
			strings.Replace(frontTestPage, "tags:\n  - a\n  - b\n", "tags: 'none'\n", 1)},
		{"add a field", FrontChange{Field: "updated", Text: ptr("2026-12-22")},
			strings.Replace(frontTestPage, "owns: x\n", "owns: x\nupdated: 2026-12-22\n", 1)},
		{"add a list", FrontChange{Field: "see", Text: ptr("- one\n- two")},
			strings.Replace(frontTestPage, "owns: x\n", "owns: x\nsee:\n  - one\n  - two\n", 1)},
		{"delete a quoted string", FrontChange{Field: "summary", Was: ptr(`"Old: the summary."`)},
			strings.Replace(frontTestPage, "summary: \"Old: the summary.\"\n", "", 1)},
		{"delete a list", FrontChange{Field: "tags", Was: ptr("- a\n- b")},
			strings.Replace(frontTestPage, "tags:\n  - a\n  - b\n", "", 1)},
		{"delete a block scalar", FrontChange{Field: "read_when", Was: ptr("|\n  You are here.\n  Or there.")},
			strings.Replace(frontTestPage, "read_when: |\n  You are here.\n  Or there.\n", "", 1)},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.entry.Page = "help/start.md"
			b := frontBooks(map[string]string{"help/start.md": frontTestPage}, requestWith(t, "COV-1", []FrontChange{c.entry}))
			if problems, states := Analyze(b); len(problems) > 0 || !states["COV-1"].Ready {
				t.Fatalf("problems = %+v, state = %+v", problems, states["COV-1"])
			}
			res, err := ApplyMarks(b, "COV-1")
			if err != nil {
				t.Fatal(err)
			}
			if got := res.Written["help/start.md"]; got != c.want {
				t.Errorf("applied:\n%s\nwant:\n%s", got, c.want)
			}
			o := OverlayMarks(b, []string{"COV-1"})
			if got := o.Pages["help/start.md"]; got != c.want {
				t.Errorf("overlaid:\n%s\nwant:\n%s", got, c.want)
			}
			if got := o.Changes["COV-1"].Changed; !slices.Equal(got, []string{"help/start.md"}) {
				t.Errorf("overlay changed %q", got)
			}
		})
	}
}

// A page with no front matter gets one for a field added, and a page's
// line endings and the fields' quoted keys are kept.
func TestApplyFrontKeepsThePage(t *testing.T) {
	add := []FrontEntry{{Field: "summary", Text: ptr("A page.")}}
	if got, want := applyFront("# Title\n", add), "---\nsummary: A page.\n---\n# Title\n"; got != want {
		t.Errorf("no front matter: %q, want %q", got, want)
	}
	crlf := "---\r\nid: x\r\n\"read when\": |\r\n  a\r\n---\r\n# T\r\n"
	got := applyFront(crlf, []FrontEntry{
		{Field: "read when", Anchored: ptr(Hash("|\n  a")), Text: ptr("|\n  b\n  c")},
		{Field: "tags", Text: ptr("- t")},
	})
	if want := "---\r\nid: x\r\n\"read when\": |\r\n  b\r\n  c\r\ntags:\r\n  - t\r\n---\r\n# T\r\n"; got != want {
		t.Errorf("CRLF: %q, want %q", got, want)
	}
}

// frontBooks returns books with pages and requests.
func frontBooks(pages map[string]string, requests ...*MarkRequest) Books {
	b := Books{Pages: pages, Files: map[string]string{}, Requests: map[string]*MarkRequest{}, Broken: map[string]bool{}}
	for _, r := range requests {
		b.Requests[r.ID] = r
	}
	return b
}

// requestWith returns request id with front, checking that its
// request.yml reads back as written.
func requestWith(t *testing.T, id string, front []FrontChange, after ...string) *MarkRequest {
	t.Helper()
	r := &MarkRequest{ID: id, Title: "T", Changelog: "C", After: after, Front: front, Files: map[string]string{}}
	yml, err := WriteMarkRequest(r)
	if err != nil {
		t.Fatal(err)
	}
	back, problems := ParseMarkRequest(id, yml)
	// The entries come back by page, in order.
	sorted := slices.Clone(front)
	slices.SortStableFunc(sorted, func(a, b FrontChange) int { return strings.Compare(a.Page, b.Page) })
	if len(problems) > 0 || !reflect.DeepEqual(back.Front, sorted) {
		t.Fatalf("%s reads back as %+v, %+v", yml, back.Front, problems)
	}
	return r
}

func TestFrontRoundTripsThroughRequestYML(t *testing.T) {
	r := requestWith(t, "COV-1", []FrontChange{
		{Page: "help/start.md", Field: "summary", Was: ptr("x"), Text: ptr(`"Protophor in cove: the books' build."`)},
		{Page: "help/start.md", Field: "tags", Was: ptr("- a"), Text: ptr("- a\n- b")},
		{Page: "help/start.md", Field: "read_when", Text: ptr("|\n  Line one.\n  Line two.\n")},
		{Page: "architecture/a.md", Field: "owns", Was: ptr("y")},
	})
	yml, _ := WriteMarkRequest(r)
	want := `title: T
changelog: C
front:
  architecture/a.md:
    owns:
      was: |-
        y
  help/start.md:
    summary:
      was: |-
        x
      text: |-
        "Protophor in cove: the books' build."
    tags:
      was: |-
        - a
      text: |-
        - a
        - b
    read_when:
      text: |
        |
          Line one.
          Line two.
`
	if yml != want {
		t.Errorf("request.yml:\n%s\nwant:\n%s", yml, want)
	}
}

func TestParseFrontProblems(t *testing.T) {
	const head = "title: T\nchangelog: C\n"
	for _, c := range []struct{ name, yml, want string }{
		{"not a mapping", head + "front: [a]\n", "front must map pages to fields"},
		{"a page not a mapping", head + "front:\n  a.md: x\n", "front: a.md must map fields to entries"},
		{"an entry not a mapping", head + "front:\n  a.md:\n    f: x\n", "front: a.md: f: must be a mapping with was, text or both"},
		{"an empty entry", head + "front:\n  a.md:\n    f: {}\n", "front: a.md: f: has neither was nor text"},
		{"an unknown field", head + "front:\n  a.md:\n    f:\n      text: x\n      what: y\n", `front: a.md: f: unknown field "what"`},
		{"the old model's anchored", head + "front:\n  a.md:\n    f:\n      anchored: x\n      text: y\n", `front: a.md: f: unknown field "anchored"`},
		{"text not text", head + "front:\n  a.md:\n    f:\n      text: [x]\n", "front: a.md: f: text must be text"},
		{"was not text", head + "front:\n  a.md:\n    f:\n      was: [x]\n", "front: a.md: f: was must be text"},
		{"text a quoted string on two lines", head + "front:\n  a.md:\n    f:\n      text: \"\\\"two\\nlines\\\"\"\n", "front: a.md: f: text isn't a YAML value"},
		{"text not YAML", head + "front:\n  a.md:\n    f:\n      text: \"a: b: c\"\n", "front: a.md: f: text isn't a YAML value"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, problems := ParseMarkRequest("COV-1", c.yml)
			var got []string
			for _, p := range problems {
				got = append(got, strings.TrimPrefix(p.Message, RequestYML+": "))
			}
			if !slices.Equal(got, []string{c.want}) {
				t.Fatalf("problems = %q, want %q", got, c.want)
			}
		})
	}
}

// Each finding a front entry can have, and what it does to the request's
// state.
func TestFrontFindings(t *testing.T) {
	page := "help/start.md"
	summary := `"Old: the summary."`
	change := func(was, text string) FrontChange {
		return FrontChange{Page: page, Field: "summary", Was: ptr(was), Text: ptr(text)}
	}
	for _, c := range []struct {
		name     string
		requests map[string][]FrontChange
		after    map[string][]string
		removes  bool
		newPage  bool
		want     []string // code COV-n field
		check    func(map[string]*State) bool
	}{
		{name: "a removed page", requests: map[string][]FrontChange{"COV-1": {change(summary, "x")}}, removes: true,
			want: []string{"bad-request COV-1 summary"}},
		{name: "a new page", requests: map[string][]FrontChange{"COV-1": {change(summary, "x")}}, newPage: true,
			want: []string{"bad-request COV-1 summary"}},
		{name: "adding a field the page has", requests: map[string][]FrontChange{"COV-1": {{Page: page, Field: "owns", Text: ptr("y")}}},
			want: []string{"bad-request COV-1 owns"}},
		{name: "a changed value", requests: map[string][]FrontChange{"COV-1": {change("other", "x")}},
			want: []string{"stale COV-1 summary"},
			check: func(s map[string]*State) bool {
				return reflect.DeepEqual(s["COV-1"].Stale, []Stale{{Page: page, Field: "summary"}}) && !s["COV-1"].Ready
			}},
		{name: "a field gone", requests: map[string][]FrontChange{"COV-1": {{Page: page, Field: "gone", Was: ptr(summary)}}},
			want: []string{"stale COV-1 gone"},
			check: func(s map[string]*State) bool {
				return reflect.DeepEqual(s["COV-1"].Stale, []Stale{{Page: page, Field: "gone"}})
			}},
		{name: "a page gone", requests: map[string][]FrontChange{"COV-1": {{Page: "help/gone.md", Field: "summary", Was: ptr(summary)}}},
			want: []string{"stale COV-1 summary"}},
		{name: "two requests on one field", requests: map[string][]FrontChange{"COV-1": {change(summary, "x")}, "COV-2": {change(summary, "y")}},
			want: []string{"conflict COV-1 summary", "conflict COV-2 summary"},
			check: func(s map[string]*State) bool {
				return slices.Equal(s["COV-1"].Conflicts, []string{"COV-2"}) && slices.Equal(s["COV-2"].Conflicts, []string{"COV-1"})
			}},
		{name: "two requests on two fields", requests: map[string][]FrontChange{"COV-1": {change(summary, "x")}, "COV-2": {{Page: page, Field: "owns", Was: ptr("x")}}},
			check: func(s map[string]*State) bool { return s["COV-1"].Ready && s["COV-2"].Ready }},
		{name: "after, over the earlier text", requests: map[string][]FrontChange{"COV-1": {change(summary, "x")}, "COV-2": {change("x", "y")}},
			after: map[string][]string{"COV-2": {"COV-1"}},
			check: func(s map[string]*State) bool {
				return s["COV-1"].Ready && slices.Equal(s["COV-2"].BlockedBy, []string{"COV-1"})
			}},
		{name: "a chain of after", requests: map[string][]FrontChange{
			"COV-1": {change(summary, "x")}, "COV-2": {change("x", "y")}, "COV-3": {change("y", "z")}},
			after: map[string][]string{"COV-2": {"COV-1"}, "COV-3": {"COV-2"}},
			check: func(s map[string]*State) bool {
				return s["COV-1"].Ready && len(s["COV-3"].Conflicts) == 0 && len(s["COV-3"].Stale) == 0
			}},
		{name: "a chain of after, the middle on another field", requests: map[string][]FrontChange{
			"COV-1": {change(summary, "x")}, "COV-2": {{Page: page, Field: "owns", Was: ptr("x")}}, "COV-3": {change("x", "z")}},
			after: map[string][]string{"COV-2": {"COV-1"}, "COV-3": {"COV-2"}},
			check: func(s map[string]*State) bool { return s["COV-1"].Ready && len(s["COV-3"].Stale) == 0 }},
		{name: "after, over the as-is text", requests: map[string][]FrontChange{"COV-1": {change(summary, "x")}, "COV-2": {change(summary, "y")}},
			after: map[string][]string{"COV-2": {"COV-1"}},
			want:  []string{"stale COV-2 summary"}},
		{name: "after, adding a field the earlier deletes", requests: map[string][]FrontChange{
			"COV-1": {{Page: page, Field: "owns", Was: ptr("x")}}, "COV-2": {{Page: page, Field: "owns", Text: ptr("z")}}},
			after: map[string][]string{"COV-2": {"COV-1"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := frontBooks(map[string]string{page: frontTestPage})
			for id, front := range c.requests {
				r := requestWith(t, id, front, c.after[id]...)
				if c.removes {
					r.Removes = []PageRevision{{Page: page, Revision: PageRevisionID(frontTestPage)}}
				}
				if c.newPage {
					r.Files[page] = "# New\n"
					delete(b.Pages, page)
				}
				b.Requests[id] = r
			}
			problems, states := Analyze(b)
			var got []string
			for _, p := range problems {
				got = append(got, p.Code+" "+p.Req+" "+p.Field)
			}
			if !slices.Equal(got, c.want) {
				t.Fatalf("findings = %q, want %q\n%+v", got, c.want, problems)
			}
			for _, p := range problems {
				if p.Level == "error" && states[p.Req].Errors == 0 {
					t.Errorf("%s leaves %s no errors", p.Code, p.Req)
				}
			}
			if c.check != nil && !c.check(states) {
				for id, s := range states {
					t.Errorf("%s: %+v", id, *s)
				}
			}
		})
	}
}

// A request after another that changes the same field applies over the
// earlier one's text, in OverlayMarks and in ApplyMarks; and ApplyMarks
// refuses a stale front entry.
func TestFrontAfterApplies(t *testing.T) {
	page := "help/start.md"
	b := frontBooks(map[string]string{page: frontTestPage},
		requestWith(t, "COV-1", []FrontChange{{Page: page, Field: "summary", Was: ptr(`"Old: the summary."`), Text: ptr("first")}}),
		requestWith(t, "COV-2", []FrontChange{{Page: page, Field: "summary", Was: ptr("first"), Text: ptr("second")}}, "COV-1"))
	want := strings.Replace(frontTestPage, `"Old: the summary."`, "second", 1)
	o := OverlayMarks(b, []string{"COV-2"})
	if !slices.Equal(o.Applied, []string{"COV-1", "COV-2"}) || o.Pages[page] != want {
		t.Fatalf("overlay applied %q:\n%s", o.Applied, o.Pages[page])
	}
	res, err := ApplyMarks(b, "COV-1")
	if err != nil {
		t.Fatal(err)
	}
	b.Pages[page] = res.Written[page]
	delete(b.Requests, "COV-1")
	if res, err = ApplyMarks(b, "COV-2"); err != nil || res.Written[page] != want {
		t.Fatalf("applying COV-2: %v\n%s", err, res.Written[page])
	}
	b.Pages[page] = frontTestPage
	_, err = ApplyMarks(b, "COV-2")
	var refused *Refusal
	if !errors.As(err, &refused) || !slices.Equal(refused.Reasons, []string{"its front entry for summary in help/start.md is stale: the field has changed or is gone"}) {
		t.Fatalf("applying a stale entry: %v", err)
	}
}
