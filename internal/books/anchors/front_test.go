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
		entry FrontEntry
		want  string
	}{
		{"change a quoted string", FrontEntry{Field: "summary", Anchored: ptr(Hash(`"Old: the summary."`)), Text: ptr(`"New: the summary."`)},
			strings.Replace(frontTestPage, `"Old: the summary."`, `"New: the summary."`, 1)},
		{"change a list", FrontEntry{Field: "tags", Anchored: ptr(Hash("- a\n- b")), Text: ptr("- c\n- d\n- e")},
			strings.Replace(frontTestPage, "  - a\n  - b\n", "  - c\n  - d\n  - e\n", 1)},
		{"change a block scalar", FrontEntry{Field: "read_when", Anchored: ptr(Hash("|\n  You are here.\n  Or there.")), Text: ptr(">-\n  Folded\n  text.")},
			strings.Replace(frontTestPage, "read_when: |\n  You are here.\n  Or there.\n", "read_when: >-\n  Folded\n  text.\n", 1)},
		{"change a list to a string", FrontEntry{Field: "tags", Anchored: ptr(Hash("- a\n- b")), Text: ptr("'none'")},
			strings.Replace(frontTestPage, "tags:\n  - a\n  - b\n", "tags: 'none'\n", 1)},
		{"add a field", FrontEntry{Field: "updated", Text: ptr("2026-12-22")},
			strings.Replace(frontTestPage, "owns: x\n", "owns: x\nupdated: 2026-12-22\n", 1)},
		{"add a list", FrontEntry{Field: "see", Text: ptr("- one\n- two")},
			strings.Replace(frontTestPage, "owns: x\n", "owns: x\nsee:\n  - one\n  - two\n", 1)},
		{"delete a quoted string", FrontEntry{Field: "summary", Anchored: ptr(Hash(`"Old: the summary."`))},
			strings.Replace(frontTestPage, "summary: \"Old: the summary.\"\n", "", 1)},
		{"delete a list", FrontEntry{Field: "tags", Anchored: ptr(Hash("- a\n- b"))},
			strings.Replace(frontTestPage, "tags:\n  - a\n  - b\n", "", 1)},
		{"delete a block scalar", FrontEntry{Field: "read_when", Anchored: ptr(Hash("|\n  You are here.\n  Or there."))},
			strings.Replace(frontTestPage, "read_when: |\n  You are here.\n  Or there.\n", "", 1)},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.entry.Page = "help/start.md"
			yml := requestWith(t, "COV-1", []FrontEntry{c.entry})
			b := loadTree(t, map[string]string{
				BooksDir + "/help/start.md":          frontTestPage,
				RequestsDir + "/COV-1/" + RequestYML: yml,
			})
			if problems, states := Analyze(b); len(problems) > 0 || !states["COV-1"].Ready {
				t.Fatalf("problems = %+v, state = %+v", problems, states["COV-1"])
			}
			res, err := Apply(b, "COV-1")
			if err != nil {
				t.Fatal(err)
			}
			if got := res.Written["help/start.md"]; got != c.want {
				t.Errorf("applied:\n%s\nwant:\n%s", got, c.want)
			}
			o := Overlay(b, []string{"COV-1"})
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

// requestWith writes request id's request.yml with front, checking that
// it reads back as written.
func requestWith(t *testing.T, id string, front []FrontEntry, after ...string) string {
	t.Helper()
	r := &Request{ID: id, Title: "T", Changelog: "C", After: after, Front: front, Files: map[string]string{}}
	yml, err := WriteRequest(r)
	if err != nil {
		t.Fatal(err)
	}
	back, problems := ParseRequest(id, yml)
	// The entries come back by page, in order.
	sorted := slices.Clone(front)
	slices.SortStableFunc(sorted, func(a, b FrontEntry) int { return strings.Compare(a.Page, b.Page) })
	if len(problems) > 0 || !reflect.DeepEqual(back.Front, sorted) {
		t.Fatalf("%s reads back as %+v, %+v", yml, back.Front, problems)
	}
	return yml
}

func TestFrontRoundTripsThroughRequestYML(t *testing.T) {
	front := []FrontEntry{
		{Page: "help/start.md", Field: "summary", Anchored: ptr(Hash("x")), Text: ptr(`"Protophor in cove: the books' build."`)},
		{Page: "help/start.md", Field: "tags", Anchored: ptr(Hash("- a")), Text: ptr("- a\n- b")},
		{Page: "help/start.md", Field: "read_when", Text: ptr("|\n  Line one.\n  Line two.\n")},
		{Page: "architecture/a.md", Field: "owns", Anchored: ptr(Hash("y"))},
	}
	yml := requestWith(t, "COV-1", front)
	want := `title: T
changelog: C
front:
  architecture/a.md:
    owns:
      anchored: ` + Hash("y") + `
  help/start.md:
    summary:
      anchored: ` + Hash("x") + `
      text: |-
        "Protophor in cove: the books' build."
    tags:
      anchored: ` + Hash("- a") + `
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
		{"an entry not a mapping", head + "front:\n  a.md:\n    f: x\n", "front: a.md: f: must be a mapping with anchored, text or both"},
		{"an empty entry", head + "front:\n  a.md:\n    f: {}\n", "front: a.md: f: has neither anchored nor text"},
		{"a bad hash", head + "front:\n  a.md:\n    f:\n      anchored: x\n", "front: a.md: f: anchored must be a sha256: hash"},
		{"an unknown field", head + "front:\n  a.md:\n    f:\n      text: x\n      what: y\n", `front: a.md: f: unknown field "what"`},
		{"text not text", head + "front:\n  a.md:\n    f:\n      text: [x]\n", "front: a.md: f: text must be text"},
		{"text a quoted string on two lines", head + "front:\n  a.md:\n    f:\n      text: \"\\\"two\\nlines\\\"\"\n", "front: a.md: f: text isn't a YAML value"},
		{"text not YAML", head + "front:\n  a.md:\n    f:\n      text: \"a: b: c\"\n", "front: a.md: f: text isn't a YAML value"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, problems := ParseRequest("COV-1", c.yml)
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
	summary := Hash(`"Old: the summary."`)
	change := func(anchored, text string) FrontEntry {
		return FrontEntry{Page: page, Field: "summary", Anchored: ptr(anchored), Text: ptr(text)}
	}
	for _, c := range []struct {
		name     string
		requests map[string][]FrontEntry
		after    map[string][]string
		removes  bool
		newPage  bool
		pageText string
		want     []string // code COV-n field
		check    func(map[string]*State) bool
	}{
		{name: "a removed page", requests: map[string][]FrontEntry{"COV-1": {change(summary, "x")}}, removes: true,
			want: []string{"bad-request COV-1 summary"}},
		{name: "a new page", requests: map[string][]FrontEntry{"COV-1": {change(summary, "x")}}, newPage: true,
			want: []string{"bad-request COV-1 summary"}},
		{name: "adding a field the page has", requests: map[string][]FrontEntry{"COV-1": {{Page: page, Field: "owns", Text: ptr("y")}}},
			want: []string{"bad-request COV-1 owns"}},
		{name: "a changed value", requests: map[string][]FrontEntry{"COV-1": {change(Hash("other"), "x")}},
			want: []string{"stale COV-1 summary"},
			check: func(s map[string]*State) bool {
				return reflect.DeepEqual(s["COV-1"].Stale, []Stale{{Page: page, Field: "summary", Anchored: Hash("other"), Actual: summary}}) && !s["COV-1"].Ready
			}},
		{name: "a field gone", requests: map[string][]FrontEntry{"COV-1": {{Page: page, Field: "gone", Anchored: ptr(summary)}}},
			want: []string{"stale COV-1 gone"},
			check: func(s map[string]*State) bool {
				return reflect.DeepEqual(s["COV-1"].Stale, []Stale{{Page: page, Field: "gone", Anchored: summary}})
			}},
		{name: "a page gone", requests: map[string][]FrontEntry{"COV-1": {{Page: "help/gone.md", Field: "summary", Anchored: ptr(summary)}}},
			want: []string{"stale COV-1 summary"}},
		{name: "two requests on one field", requests: map[string][]FrontEntry{"COV-1": {change(summary, "x")}, "COV-2": {change(summary, "y")}},
			want: []string{"conflict COV-1 summary", "conflict COV-2 summary"},
			check: func(s map[string]*State) bool {
				return slices.Equal(s["COV-1"].Conflicts, []string{"COV-2"}) && slices.Equal(s["COV-2"].Conflicts, []string{"COV-1"})
			}},
		{name: "two requests on two fields", requests: map[string][]FrontEntry{"COV-1": {change(summary, "x")}, "COV-2": {{Page: page, Field: "owns", Anchored: ptr(Hash("x"))}}},
			check: func(s map[string]*State) bool { return s["COV-1"].Ready && s["COV-2"].Ready }},
		{name: "after, over the earlier text", requests: map[string][]FrontEntry{"COV-1": {change(summary, "x")}, "COV-2": {change(Hash("x"), "y")}},
			after: map[string][]string{"COV-2": {"COV-1"}},
			check: func(s map[string]*State) bool {
				return s["COV-1"].Ready && slices.Equal(s["COV-2"].BlockedBy, []string{"COV-1"})
			}},
		{name: "a chain of after", requests: map[string][]FrontEntry{
			"COV-1": {change(summary, "x")}, "COV-2": {change(Hash("x"), "y")}, "COV-3": {change(Hash("y"), "z")}},
			after: map[string][]string{"COV-2": {"COV-1"}, "COV-3": {"COV-2"}},
			check: func(s map[string]*State) bool {
				return s["COV-1"].Ready && len(s["COV-3"].Conflicts) == 0 && len(s["COV-3"].Stale) == 0
			}},
		{name: "a chain of after, the middle on another field", requests: map[string][]FrontEntry{
			"COV-1": {change(summary, "x")}, "COV-2": {{Page: page, Field: "owns", Anchored: ptr(Hash("x"))}}, "COV-3": {change(Hash("x"), "z")}},
			after: map[string][]string{"COV-2": {"COV-1"}, "COV-3": {"COV-2"}},
			check: func(s map[string]*State) bool { return s["COV-1"].Ready && len(s["COV-3"].Stale) == 0 }},
		{name: "after, over the as-is text", requests: map[string][]FrontEntry{"COV-1": {change(summary, "x")}, "COV-2": {change(summary, "y")}},
			after: map[string][]string{"COV-2": {"COV-1"}},
			want:  []string{"stale COV-2 summary"}},
		{name: "after, adding a field the earlier deletes", requests: map[string][]FrontEntry{
			"COV-1": {{Page: page, Field: "owns", Anchored: ptr(Hash("x"))}}, "COV-2": {{Page: page, Field: "owns", Text: ptr("z")}}},
			after: map[string][]string{"COV-2": {"COV-1"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			files := map[string]string{BooksDir + "/" + page: frontTestPage}
			for id, front := range c.requests {
				yml := requestWith(t, id, front, c.after[id]...)
				if c.removes {
					yml += "removes:\n  " + page + ": " + PageHash(frontTestPage) + "\n"
				}
				if c.newPage {
					files[RequestsDir+"/"+id+"/"+page] = "# New\n"
					delete(files, BooksDir+"/"+page)
				}
				files[RequestsDir+"/"+id+"/"+RequestYML] = yml
			}
			problems, states := Analyze(loadTree(t, files))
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
// earlier one's text, in Overlay and in Apply; and Apply refuses a stale
// front entry.
func TestFrontAfterApplies(t *testing.T) {
	page := "help/start.md"
	summary := Hash(`"Old: the summary."`)
	b := loadTree(t, map[string]string{
		BooksDir + "/" + page:                frontTestPage,
		RequestsDir + "/COV-1/" + RequestYML: requestWith(t, "COV-1", []FrontEntry{{Page: page, Field: "summary", Anchored: ptr(summary), Text: ptr("first")}}),
		RequestsDir + "/COV-2/" + RequestYML: requestWith(t, "COV-2", []FrontEntry{{Page: page, Field: "summary", Anchored: ptr(Hash("first")), Text: ptr("second")}}, "COV-1"),
	})
	want := strings.Replace(frontTestPage, `"Old: the summary."`, "second", 1)
	o := Overlay(b, []string{"COV-2"})
	if !slices.Equal(o.Applied, []string{"COV-1", "COV-2"}) || o.Pages[page] != want {
		t.Fatalf("overlay applied %q:\n%s", o.Applied, o.Pages[page])
	}
	res, err := Apply(b, "COV-1")
	if err != nil {
		t.Fatal(err)
	}
	b.Pages[page] = res.Written[page]
	delete(b.Requests, "COV-1")
	if res, err = Apply(b, "COV-2"); err != nil || res.Written[page] != want {
		t.Fatalf("applying COV-2: %v\n%s", err, res.Written[page])
	}
	b.Pages[page] = frontTestPage
	_, err = Apply(b, "COV-2")
	var refused *Refusal
	if !errors.As(err, &refused) || !slices.Equal(refused.Reasons, []string{"its front entry for summary in help/start.md is stale: the field's value has changed"}) {
		t.Fatalf("applying a stale entry: %v", err)
	}
}
