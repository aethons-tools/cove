package anchors

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The marks model is checked against protophor's on every tree Convert is
// checked on: books converted to marks read, apply, and overlay as they did
// as anchors and slots.

func TestAnalyze(t *testing.T) {
	page := "---\nsummary: Old.\n---\n# P\n\nText.\n"
	req := func(id string, after ...string) *MarkRequest {
		return &MarkRequest{ID: id, Title: "T", Changelog: "C", After: after, Files: map[string]string{}}
	}
	for _, tc := range []struct {
		name  string
		pages map[string]string
		reqs  []*MarkRequest
		codes []string
		check func(map[string]*State) bool
	}{
		{"a change is ready",
			map[string]string{"p.md": ":::mf-del{req=A}\nOld.\n:::\n:::mf-ins{req=A}\nNew.\n:::\n"},
			[]*MarkRequest{req("A")}, nil,
			func(s map[string]*State) bool { return s["A"].Ready }},
		{"a mark of no request",
			map[string]string{"p.md": "Text :mf-ins[x]{req=Z}.\n"}, nil, []string{"no-request"}, nil},
		{"a bad mark",
			map[string]string{"p.md": "::mf-ins{req=A}\n"}, []*MarkRequest{req("A")}, []string{"bad-mark"}, nil},
		{"a mark inside its own",
			map[string]string{"p.md": ":::mf-ins{req=A}\nText :mf-del[x]{req=A}.\n:::\n"}, []*MarkRequest{req("A")}, []string{"self-nested"},
			func(s map[string]*State) bool { return s["A"].Errors == 1 && !s["A"].Ready }},
		{"a mark inside another's mf-del",
			map[string]string{"p.md": ":::mf-del{req=A}\nText :mf-ins[x]{req=B}.\n:::\n"}, []*MarkRequest{req("A"), req("B")}, []string{"conflict"},
			func(s map[string]*State) bool {
				return s["A"].Ready && slices.Equal(s["B"].Conflicts, []string{"A"}) && !s["B"].Ready
			}},
		{"a mark inside another's mf-ins, not after it",
			map[string]string{"p.md": ":::mf-ins{req=A}\nText :mf-ins[x]{req=B}.\n:::\n"}, []*MarkRequest{req("A"), req("B")}, []string{"not-after"},
			func(s map[string]*State) bool { return slices.Equal(s["B"].NotAfter, []string{"A"}) }},
		{"a mark inside another's mf-ins, after it",
			map[string]string{"p.md": ":::mf-ins{req=A}\nText :mf-ins[x]{req=B}.\n:::\n"}, []*MarkRequest{req("A"), req("B", "A")}, nil,
			func(s map[string]*State) bool {
				return s["A"].Ready && slices.Equal(s["B"].BlockedBy, []string{"A"})
			}},
		{"a mark in another's new page, not after it",
			map[string]string{}, []*MarkRequest{{ID: "A", Title: "T", Changelog: "C", Files: map[string]string{"n.md": "Text :mf-ins[x]{req=B}.\n"}}, req("B")},
			[]string{"not-after"}, nil},
		{"a mark in its own new page",
			map[string]string{}, []*MarkRequest{{ID: "A", Title: "T", Changelog: "C", Files: map[string]string{"n.md": "Text :mf-ins[x]{req=A}.\n"}}},
			[]string{"self-nested"}, nil},
		{"a page it removes as written",
			map[string]string{"p.md": page}, []*MarkRequest{{ID: "A", Title: "T", Changelog: "C", Removes: []PageRevision{{Page: "p.md", Revision: RevisionID(page)}}}}, nil,
			func(s map[string]*State) bool { return s["A"].Ready }},
		{"a page it removes, changed",
			map[string]string{"p.md": page}, []*MarkRequest{{ID: "A", Title: "T", Changelog: "C", Removes: []PageRevision{{Page: "p.md", Revision: RevisionID("# Before\n")}}}},
			[]string{"stale"},
			func(s map[string]*State) bool {
				return reflect.DeepEqual(s["A"].Stale, []Stale{{Page: "p.md"}})
			}},
		{"a page it removes, with only blank lines changed",
			map[string]string{"p.md": page}, []*MarkRequest{{ID: "A", Title: "T", Changelog: "C", Removes: []PageRevision{{Page: "p.md", Revision: RevisionID(strings.Replace(page, "\n\n", "\n\n\n", 1))}}}}, nil,
			func(s map[string]*State) bool { return s["A"].Ready }},
		{"a front entry as written",
			map[string]string{"p.md": page}, []*MarkRequest{{ID: "A", Title: "T", Changelog: "C", Front: []FrontChange{{Page: "p.md", Field: "summary", Was: ptr("Old."), Text: ptr("New.")}}}}, nil,
			func(s map[string]*State) bool { return s["A"].Ready }},
		{"a front entry whose field changed",
			map[string]string{"p.md": page}, []*MarkRequest{{ID: "A", Title: "T", Changelog: "C", Front: []FrontChange{{Page: "p.md", Field: "summary", Was: ptr("Older."), Text: ptr("New.")}}}},
			[]string{"stale"},
			func(s map[string]*State) bool {
				return reflect.DeepEqual(s["A"].Stale, []Stale{{Page: "p.md", Field: "summary"}})
			}},
		{"an after cycle",
			map[string]string{}, []*MarkRequest{req("A", "B"), req("B", "A")}, []string{"after-cycle", "after-cycle"}, nil},
		{"no after cycle through an emptied standing request",
			map[string]string{}, []*MarkRequest{{ID: "fixes", Title: "T", Changelog: "C", Standing: true, After: []string{"A"}}, req("A", "fixes")}, nil, nil},
		{"a standing request with no marks blocks none",
			map[string]string{"p.md": "Text :mf-ins[x]{req=B}.\n"}, []*MarkRequest{{ID: "fixes", Title: "T", Changelog: "C", Standing: true}, req("B", "fixes")}, nil,
			func(s map[string]*State) bool { return s["B"].Ready }},
		{"a standing request with marks blocks",
			map[string]string{"p.md": "Text :mf-ins[x]{req=fixes}.\n"}, []*MarkRequest{{ID: "fixes", Title: "T", Changelog: "C", Standing: true}, req("B", "fixes")}, nil,
			func(s map[string]*State) bool { return slices.Equal(s["B"].BlockedBy, []string{"fixes"}) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := Books{Pages: tc.pages, Requests: map[string]*MarkRequest{}}
			for _, r := range tc.reqs {
				b.Requests[r.ID] = r
			}
			problems, states := Analyze(b)
			var codes []string
			for _, p := range problems {
				codes = append(codes, p.Code)
			}
			if !slices.Equal(codes, tc.codes) {
				t.Errorf("findings %v, want %v: %+v", codes, tc.codes, problems)
			}
			if tc.check != nil && !tc.check(states) {
				for id, s := range states {
					t.Logf("%s: %+v", id, *s)
				}
				t.Error("state isn't as it should be")
			}
		})
	}
}

func TestApplyAndRemoveMarks(t *testing.T) {
	page := "# P\n\n" +
		":::mf-del{req=A}\nOld para.\n:::\n:::mf-ins{req=A}\nNew para,\nwith [a link](x.md).\n:::\n\n" +
		"A line :mf-del[was]{req=A}:mf-ins[is &#91;now]{req=A} here, :mf-ins[added]{req=A} too.\n\n" +
		":::mf-del{req=A}\nGone.\n:::\n\n" +
		"- item\n- :::mf-ins{req=A}\n  Inserted\n  item.\n  :::\n\nEnd.\n"
	b := Books{Pages: map[string]string{"p.md": page}, Requests: map[string]*MarkRequest{"A": {ID: "A", Title: "T", Changelog: "C"}}}
	res, err := ApplyMarks(b, "A")
	if err != nil {
		t.Fatal(err)
	}
	applied := "# P\n\nNew para,\nwith [a link](x.md).\n\nA line is [now here, added too.\n\n\n- item\n- Inserted\n  item.\n\nEnd.\n"
	if got := res.Written["p.md"]; got != applied {
		t.Errorf("applied:\n%q\nwant\n%q", got, applied)
	}
	res, err = RemoveMarks(b, "A")
	if err != nil {
		t.Fatal(err)
	}
	removed := "# P\n\nOld para.\n\nA line was here,  too.\n\nGone.\n\n- item\n\nEnd.\n"
	if got := res.Written["p.md"]; got != removed {
		t.Errorf("removed:\n%q\nwant\n%q", got, removed)
	}
	asIs := "# P\n\nOld para.\n\nA line was here,  too.\n\nGone.\n\n- item\n- \n\nEnd.\n"
	if got := StripMarks(page); got != asIs {
		t.Errorf("as-is:\n%q\nwant\n%q", got, asIs)
	}
}

// A standing request in after blocks only while it holds text: emptied, as
// ApplyMarks leaves it, it doesn't, nor does an after cycle through it
// (books-requests.md, "After"). A request that isn't standing blocks
// however empty it is.
func TestAfterAnEmptiedStandingRequest(t *testing.T) {
	text := "new"
	for _, c := range []struct {
		name    string
		page    string
		fixes   MarkRequest // its ID, Title and Changelog filled in
		blocked []string
	}{
		{name: "emptied", page: "# P\n", fixes: MarkRequest{Standing: true}, blocked: []string{}},
		{name: "holding a mark", page: "# P\n\n:::mf-ins{req=fixes}\nnew\n:::\n", fixes: MarkRequest{Standing: true}, blocked: []string{"fixes"}},
		{name: "holding a removal", page: "# P\n", fixes: MarkRequest{Standing: true, Removes: []PageRevision{{Page: "p.md", Revision: RevisionID("# P\n")}}}, blocked: []string{"fixes"}},
		{name: "holding a front entry", page: "# P\n", fixes: MarkRequest{Standing: true, Front: []FrontChange{{Page: "p.md", Field: "summary", Text: &text}}}, blocked: []string{"fixes"}},
		{name: "holding a file", page: "# P\n", fixes: MarkRequest{Standing: true, Files: map[string]string{"img/a.png": "png"}}, blocked: []string{"fixes"}},
		{name: "empty, not standing", page: "# P\n", fixes: MarkRequest{}, blocked: []string{"fixes"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, cycle := range []bool{false, true} {
				fixes := c.fixes
				fixes.ID, fixes.Title, fixes.Changelog = "fixes", "Fixes", "Fixes."
				if cycle {
					fixes.After = []string{"COV-1"}
				}
				b := Books{
					Pages: map[string]string{"p.md": c.page},
					Requests: map[string]*MarkRequest{
						"fixes": &fixes,
						"COV-1": {ID: "COV-1", Title: "One", Changelog: "One.", After: []string{"fixes"}},
					},
				}
				problems, states := Analyze(b)
				s := states["COV-1"]
				if !reflect.DeepEqual(s.BlockedBy, c.blocked) || s.Ready != (len(c.blocked) == 0) {
					t.Errorf("cycle %v: COV-1 blocked by %v, ready %v; want blocked by %v", cycle, s.BlockedBy, s.Ready, c.blocked)
				}
				var cycles []string
				for _, p := range problems {
					if p.Code == "after-cycle" {
						cycles = append(cycles, p.Req)
					}
				}
				var want []string
				if cycle && len(c.blocked) > 0 {
					want = []string{"fixes", "COV-1"}
				}
				if !sameSet(cycles, want) {
					t.Errorf("cycle %v: after-cycle on %v; want %v", cycle, cycles, want)
				}
			}
		})
	}
}

func sameSet(a, b []string) bool {
	a, b = slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b))
	return slices.Equal(a, b)
}
