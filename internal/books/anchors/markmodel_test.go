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

// convertedTrees returns each tree, read as protophor's format, and
// converted to marks, with each page's revision its as-is text's.
func convertedTrees(t *testing.T) map[string][2]any {
	t.Helper()
	out := map[string][2]any{}
	for name, fsys := range convertTrees(t) {
		b, _, err := Load(fsys)
		if err != nil {
			t.Fatal(err)
		}
		m, _ := Convert(b, func(p string) string { return RevisionID(Strip(b.Pages[p])) })
		out[name] = [2]any{b, m}
	}
	return out
}

func TestStripMarksKeepsTheAsIsText(t *testing.T) {
	for name, tree := range convertedTrees(t) {
		t.Run(name, func(t *testing.T) {
			b, m := tree[0].(Books), tree[1].(MarkBooks)
			for p, text := range b.Pages {
				if got, want := StripMarks(m.Pages[p]), Strip(text); got != want {
					t.Errorf("%s:\n%s", p, firstDiff(want, got))
				}
				if got, want := StripMarksPage(m.Pages[p]), StripPage(text); got != want {
					t.Errorf("%s, written out:\n%s", p, firstDiff(want, got))
				}
			}
		})
	}
}

func TestApplyMarksAppliesAsApplyDid(t *testing.T) {
	for name, tree := range convertedTrees(t) {
		t.Run(name, func(t *testing.T) {
			b, m := tree[0].(Books), tree[1].(MarkBooks)
			applied := 0
			for _, id := range sortedKeys(b.Requests) {
				old, err := Apply(b, id)
				res, merr := ApplyMarks(m, id)
				if err != nil {
					continue
				}
				if merr != nil {
					t.Errorf("%s: Apply applies it, ApplyMarks refuses it: %v", id, merr)
					continue
				}
				applied++
				if !slices.Equal(old.Deleted, res.Deleted) || old.Dropped != res.Dropped {
					t.Errorf("%s: deleted %v, dropped %q; want %v, %q", id, res.Deleted, res.Dropped, old.Deleted, old.Dropped)
				}
				for p, text := range old.Written {
					got, ok := res.Written[p]
					if !ok {
						got = m.Pages[p]
					}
					if want := Strip(text); StripMarks(got) != want {
						t.Errorf("%s: %s:\n%s", id, p, firstDiff(want, StripMarks(got)))
					}
				}
				for p := range res.Written {
					if _, ok := old.Written[p]; !ok {
						t.Errorf("%s: writes %s, which Apply doesn't", id, p)
					}
				}
			}
			if applied == 0 && name != "fixture-requests-check" {
				t.Error("no request applied")
			}
		})
	}
}

func TestRemoveMarksRemovesAsRemoveDid(t *testing.T) {
	for name, tree := range convertedTrees(t) {
		t.Run(name, func(t *testing.T) {
			b, m := tree[0].(Books), tree[1].(MarkBooks)
			for _, id := range sortedKeys(m.Requests) {
				old, err := Remove(b, id)
				res, merr := RemoveMarks(m, id)
				if (err == nil) != (merr == nil) {
					t.Errorf("%s: Remove: %v, RemoveMarks: %v", id, err, merr)
				}
				if err != nil || merr != nil {
					continue
				}
				for p, text := range res.Written {
					want, ok := old.Written[p]
					if !ok {
						want = b.Pages[p]
					}
					if got := StripMarks(text); CollapseBlank(got) != CollapseBlank(Strip(want)) {
						t.Errorf("%s: %s:\n%s", id, p, firstDiff(Strip(want), got))
					}
					if marks, _ := FindMarks(text); slices.ContainsFunc(marks, func(mk Mark) bool { return mk.Req == id }) {
						t.Errorf("%s: %s keeps its marks", id, p)
					}
				}
			}
		})
	}
}

// affected returns the requests that the conversion changes on its way:
// those with a slot with no anchor, a stale slot, or format errors, and
// the requests after them.
func affected(b Books) map[string]bool {
	_, states := Analyze(b)
	out := map[string]bool{}
	for id, s := range states {
		if len(s.Unanchored) > 0 || s.Errors > 0 || slices.ContainsFunc(s.Stale, func(x Stale) bool { return x.Slot != "" }) {
			out[id] = true
		}
	}
	for id := range b.Requests {
		for q := range out {
			if isAfter(b, id, q) {
				out[id] = true
			}
		}
	}
	for id := range b.Broken {
		out[id] = true
	}
	return out
}

func TestOverlayMarksOverlaysAsOverlayDid(t *testing.T) {
	for name, tree := range convertedTrees(t) {
		t.Run(name, func(t *testing.T) {
			b, m := tree[0].(Books), tree[1].(MarkBooks)
			hit := affected(b)
			for _, ids := range append([][]string{nil}, func() [][]string {
				var all [][]string
				for _, id := range sortedKeys(b.Requests) {
					all = append(all, []string{id})
				}
				return all
			}()...) {
				var old, got *Overlaid
				if ids == nil {
					old, got = OverlayAll(b), OverlayAllMarks(m)
				} else {
					old, got = Overlay(b, ids), OverlayMarks(m, ids)
				}
				if slices.ContainsFunc(append(append(slices.Clone(old.Applied), got.Applied...), ids...), func(id string) bool { return hit[id] }) ||
					slices.ContainsFunc(old.Left, func(l Left) bool { return hit[l.Req] }) {
					continue
				}
				if !slices.Equal(old.Applied, got.Applied) {
					t.Errorf("%v: applied %v, want %v", ids, got.Applied, old.Applied)
					continue
				}
				if !reflect.DeepEqual(old.Changes, got.Changes) && len(old.Applied) > 0 {
					t.Errorf("%v: changes %+v, want %+v", ids, got.Changes, old.Changes)
				}
				for p, text := range old.Pages {
					if want, got := squash(Strip(text)), squash(StripMarks(got.Pages[p])); got != want {
						t.Errorf("%v: %s:\n%s", ids, p, firstDiff(want, got))
					}
				}
				// A page with no other request's marks is marked as it was.
				for p, text := range old.Marked {
					if marked := got.Marked[p]; Strip(text) == text && StripMarks(marked) == marked && marked != text {
						t.Errorf("%v: %s marked:\n%s", ids, p, firstDiff(text, marked))
					}
				}
			}
		})
	}
}

func TestAnalyzeMarksReadiesAsAnalyzeDid(t *testing.T) {
	for name, tree := range convertedTrees(t) {
		t.Run(name, func(t *testing.T) {
			b, m := tree[0].(Books), tree[1].(MarkBooks)
			_, old := Analyze(b)
			_, got := AnalyzeMarks(m)
			for id, s := range old {
				g := got[id]
				// A slot with no anchor is dropped in the conversion, and a
				// stale slot converts with the text its anchor encloses.
				staleSlot := slices.ContainsFunc(s.Stale, func(x Stale) bool { return x.Slot != "" })
				if len(s.Unanchored) > 0 || staleSlot || s.Errors > 0 {
					continue
				}
				// A mark in text an open request adds, inside a third's
				// mf-del, is in conflict with the third, where its anchor
				// in the slot's text wasn't; it is after-blocked either way.
				if g.Ready != s.Ready || !slices.Equal(g.BlockedBy, s.BlockedBy) || !slices.Equal(g.NotAfter, s.NotAfter) ||
					len(s.BlockedBy) == 0 && !slices.Equal(g.Conflicts, s.Conflicts) {
					t.Errorf("%s: %+v, want %+v", id, *g, *s)
				}
			}
		})
	}
}

func TestAnalyzeMarks(t *testing.T) {
	page := "---\nsummary: Old.\n---\n# P\n\nText.\n"
	req := func(id string, after ...string) *MarkRequest {
		return &MarkRequest{ID: id, Title: "T", Changelog: "C", After: after, Files: map[string]string{}}
	}
	for _, tc := range []struct {
		name  string
		pages map[string]string
		reqs  []*MarkRequest
		codes []string
		check func(map[string]*MarkState) bool
	}{
		{"a change is ready",
			map[string]string{"p.md": ":::mf-del{req=A}\nOld.\n:::\n:::mf-ins{req=A}\nNew.\n:::\n"},
			[]*MarkRequest{req("A")}, nil,
			func(s map[string]*MarkState) bool { return s["A"].Ready }},
		{"a mark of no request",
			map[string]string{"p.md": "Text :mf-ins[x]{req=Z}.\n"}, nil, []string{"no-request"}, nil},
		{"a bad mark",
			map[string]string{"p.md": "::mf-ins{req=A}\n"}, []*MarkRequest{req("A")}, []string{"bad-mark"}, nil},
		{"a mark inside its own",
			map[string]string{"p.md": ":::mf-ins{req=A}\nText :mf-del[x]{req=A}.\n:::\n"}, []*MarkRequest{req("A")}, []string{"self-nested"},
			func(s map[string]*MarkState) bool { return s["A"].Errors == 1 && !s["A"].Ready }},
		{"a mark inside another's mf-del",
			map[string]string{"p.md": ":::mf-del{req=A}\nText :mf-ins[x]{req=B}.\n:::\n"}, []*MarkRequest{req("A"), req("B")}, []string{"conflict"},
			func(s map[string]*MarkState) bool {
				return s["A"].Ready && slices.Equal(s["B"].Conflicts, []string{"A"}) && !s["B"].Ready
			}},
		{"a mark inside another's mf-ins, not after it",
			map[string]string{"p.md": ":::mf-ins{req=A}\nText :mf-ins[x]{req=B}.\n:::\n"}, []*MarkRequest{req("A"), req("B")}, []string{"not-after"},
			func(s map[string]*MarkState) bool { return slices.Equal(s["B"].NotAfter, []string{"A"}) }},
		{"a mark inside another's mf-ins, after it",
			map[string]string{"p.md": ":::mf-ins{req=A}\nText :mf-ins[x]{req=B}.\n:::\n"}, []*MarkRequest{req("A"), req("B", "A")}, nil,
			func(s map[string]*MarkState) bool {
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
			func(s map[string]*MarkState) bool { return s["A"].Ready }},
		{"a page it removes, changed",
			map[string]string{"p.md": page}, []*MarkRequest{{ID: "A", Title: "T", Changelog: "C", Removes: []PageRevision{{Page: "p.md", Revision: RevisionID("# Before\n")}}}},
			[]string{"stale"},
			func(s map[string]*MarkState) bool {
				return reflect.DeepEqual(s["A"].Stale, []MarkStale{{Page: "p.md"}})
			}},
		{"a page it removes, with only blank lines changed",
			map[string]string{"p.md": page}, []*MarkRequest{{ID: "A", Title: "T", Changelog: "C", Removes: []PageRevision{{Page: "p.md", Revision: RevisionID(strings.Replace(page, "\n\n", "\n\n\n", 1))}}}}, nil,
			func(s map[string]*MarkState) bool { return s["A"].Ready }},
		{"a front entry as written",
			map[string]string{"p.md": page}, []*MarkRequest{{ID: "A", Title: "T", Changelog: "C", Front: []FrontChange{{Page: "p.md", Field: "summary", Was: ptr("Old."), Text: ptr("New.")}}}}, nil,
			func(s map[string]*MarkState) bool { return s["A"].Ready }},
		{"a front entry whose field changed",
			map[string]string{"p.md": page}, []*MarkRequest{{ID: "A", Title: "T", Changelog: "C", Front: []FrontChange{{Page: "p.md", Field: "summary", Was: ptr("Older."), Text: ptr("New.")}}}},
			[]string{"stale"},
			func(s map[string]*MarkState) bool {
				return reflect.DeepEqual(s["A"].Stale, []MarkStale{{Page: "p.md", Field: "summary"}})
			}},
		{"an after cycle",
			map[string]string{}, []*MarkRequest{req("A", "B"), req("B", "A")}, []string{"after-cycle", "after-cycle"}, nil},
		{"no after cycle through an emptied standing request",
			map[string]string{}, []*MarkRequest{{ID: "fixes", Title: "T", Changelog: "C", Standing: true, After: []string{"A"}}, req("A", "fixes")}, nil, nil},
		{"a standing request with no marks blocks none",
			map[string]string{"p.md": "Text :mf-ins[x]{req=B}.\n"}, []*MarkRequest{{ID: "fixes", Title: "T", Changelog: "C", Standing: true}, req("B", "fixes")}, nil,
			func(s map[string]*MarkState) bool { return s["B"].Ready }},
		{"a standing request with marks blocks",
			map[string]string{"p.md": "Text :mf-ins[x]{req=fixes}.\n"}, []*MarkRequest{{ID: "fixes", Title: "T", Changelog: "C", Standing: true}, req("B", "fixes")}, nil,
			func(s map[string]*MarkState) bool { return slices.Equal(s["B"].BlockedBy, []string{"fixes"}) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := MarkBooks{Pages: tc.pages, Requests: map[string]*MarkRequest{}}
			for _, r := range tc.reqs {
				b.Requests[r.ID] = r
			}
			problems, states := AnalyzeMarks(b)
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
	b := MarkBooks{Pages: map[string]string{"p.md": page}, Requests: map[string]*MarkRequest{"A": {ID: "A", Title: "T", Changelog: "C"}}}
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
