package anchors

import (
	"errors"
	"math/rand/v2"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const diffPage = `---
summary: A page
---
# Releases

Each release has ship notes and a tag.

* One item
* Two items

` + "```sh\njust release\n```" + `

Run it on Fridays.
`

// pageOp applies a page op to request R's page p.md, and returns the books
// after and what the op changed.
func pageOp(t *testing.T, b Books, text string) (Books, Edited) {
	t.Helper()
	return edited(t, b, "R", Op{Op: "page", Page: "p.md", Text: &text})
}

func TestPageOpTheSameTextChangesNothing(t *testing.T) {
	b := opsBooks(t, map[string]string{"p.md": diffPage}, map[string]string{"R": reqR})
	_, e := pageOp(t, b, diffPage)
	if len(e.Pages) != 0 {
		t.Errorf("changed %v", e.Pages)
	}
	// A paragraph whose lines were only broken anew matches.
	_, e = pageOp(t, b, strings.Replace(diffPage, "ship notes and", "ship notes\nand", 1))
	if len(e.Pages) != 0 {
		t.Errorf("changed:\n%s", e.Pages["p.md"])
	}
}

func TestPageOpRuns(t *testing.T) {
	b := opsBooks(t, map[string]string{"p.md": diffPage}, map[string]string{"R": reqR})
	for _, c := range []struct{ name, text, page string }{
		{
			name: "a changed paragraph is an mf-del and an mf-ins",
			text: strings.Replace(diffPage, "a tag.", "a signed tag.", 1),
			page: "# Releases\n\n:::mf-del{req=R}\n\nEach release has ship notes and a tag.\n\n:::\n\n" +
				":::mf-ins{req=R}\n\nEach release has ship notes and a signed tag.\n\n:::\n\n* One item",
		},
		{
			name: "added blocks are an mf-ins",
			text: strings.Replace(diffPage, "* One item", "A list:\n\n> Quoted.\n\n* One item", 1),
			page: "a tag.\n\n:::mf-ins{req=R}\n\nA list:\n\n> Quoted.\n\n:::\n\n* One item",
		},
		{
			name: "added blocks at the end",
			text: diffPage + "\nThe end.\n",
			page: "Run it on Fridays.\n\n:::mf-ins{req=R}\n\nThe end.\n\n:::\n",
		},
		{
			name: "dropped blocks are an mf-del",
			text: strings.Replace(diffPage, "* One item\n* Two items\n\n", "", 1),
			page: ":::mf-del{req=R}\n\n* One item\n* Two items\n\n:::",
		},
		{
			name: "code matches only on its exact text",
			text: strings.Replace(diffPage, "just release", "just  release", 1),
			page: ":::mf-del{req=R}\n\n```sh\njust release\n```\n\n:::\n\n:::mf-ins{req=R}\n\n```sh\njust  release\n```\n\n:::",
		},
		{
			name: "two runs are two changes",
			text: strings.Replace(strings.Replace(diffPage, "# Releases", "# Shipping", 1), "Fridays", "Mondays", 1),
			page: ":::mf-del{req=R}\n\nRun it on Fridays.\n\n:::\n\n:::mf-ins{req=R}\n\nRun it on Mondays.\n\n:::\n",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			after, _ := pageOp(t, b, c.text)
			if !strings.Contains(after.Pages["p.md"], c.page) {
				t.Errorf("page:\n%s\nwant it to hold:\n%s", after.Pages["p.md"], c.page)
			}
			// The page with R applied is the text written, and its as-is
			// text the same.
			if got := viewOf(after); !slices.Equal(keysOf(got), keysOf(c.text)) {
				t.Errorf("R applied:\n%s\nwant:\n%s", got, c.text)
			}
			if CollapseBlank(StripMarks(after.Pages["p.md"])) != CollapseBlank(diffPage) {
				t.Errorf("as-is:\n%s", StripMarks(after.Pages["p.md"]))
			}
		})
	}
}

func TestPageOpTakesTheRequestsOwnMarksIn(t *testing.T) {
	page := "Intro :mf-del[text]{req=R}:mf-ins[words]{req=R} here.\n\n:::mf-del{req=R}\n\nOld one.\n\nOld two.\n\n:::\n\n" +
		":::mf-ins{req=R}\n\nNew one.\n\nNew two.\n\n:::\n\n:::mf-ins{req=R}\n\nInserted.\n\n:::\n\nEnd.\n"
	b := opsBooks(t, map[string]string{"p.md": page}, map[string]string{"R": reqR})
	view := viewOf(b)
	if want := "Intro words here.\n\nNew one.\n\nNew two.\n\nInserted.\n\nEnd.\n"; !slices.Equal(keysOf(view), keysOf(want)) {
		t.Fatalf("view:\n%s", view)
	}
	_, e := pageOp(t, b, view)
	if len(e.Pages) != 0 {
		t.Fatalf("the view as it is changed the page:\n%s", e.Pages["p.md"])
	}

	t.Run("a run over an inline change is container marks", func(t *testing.T) {
		after, _ := pageOp(t, b, strings.Replace(view, "Intro words here.", "Intro other words here.", 1))
		want := ":::mf-del{req=R}\n\nIntro text here.\n\n:::\n\n:::mf-ins{req=R}\n\nIntro other words here.\n\n:::\n"
		if !strings.HasPrefix(after.Pages["p.md"], want) {
			t.Errorf("page:\n%s", after.Pages["p.md"])
		}
	})
	t.Run("a run over one block of a mark takes all of it", func(t *testing.T) {
		after, _ := pageOp(t, b, strings.Replace(view, "New two.", "Newer two.", 1))
		want := ":::mf-del{req=R}\n\nOld one.\n\nOld two.\n\n:::\n\n:::mf-ins{req=R}\n\nNew one.\n\nNewer two.\n\n:::"
		if !strings.Contains(after.Pages["p.md"], want) {
			t.Errorf("page:\n%s", after.Pages["p.md"])
		}
	})
	t.Run("an insert between blocks of a mark takes it in", func(t *testing.T) {
		after, _ := pageOp(t, b, strings.Replace(view, "New two.", "Between.\n\nNew two.", 1))
		if !strings.Contains(after.Pages["p.md"], ":::mf-ins{req=R}\n\nNew one.\n\nBetween.\n\nNew two.\n\n:::") {
			t.Errorf("page:\n%s", after.Pages["p.md"])
		}
	})
	t.Run("dropping a mark's added blocks drops the mark", func(t *testing.T) {
		after, _ := pageOp(t, b, strings.Replace(view, "Inserted.\n\n", "", 1))
		if strings.Contains(after.Pages["p.md"], "Inserted") {
			t.Errorf("page:\n%s", after.Pages["p.md"])
		}
	})
	t.Run("dropping a change's added blocks deletes what it removes", func(t *testing.T) {
		after, _ := pageOp(t, b, strings.Replace(view, "New one.\n\nNew two.\n\n", "", 1))
		if !strings.Contains(after.Pages["p.md"], ":::mf-del{req=R}\n\nOld one.\n\nOld two.\n\n:::\n\n:::mf-ins{req=R}\n\nInserted.") {
			t.Errorf("page:\n%s", after.Pages["p.md"])
		}
	})
}

func TestPageOpWritesInTheTextAnAfterRequestAdds(t *testing.T) {
	b := afterBooks(t)
	view := viewOf(b)
	after, e := pageOp(t, b, strings.Replace(view, "New text here.", "Newer text here.", 1))
	want := "::::mf-ins{req=A}\n\n:::mf-del{req=R}\n\nNew text here.\n\n:::\n\n:::mf-ins{req=R}\n\nNewer text here.\n\n:::\n\n::::"
	if !strings.Contains(after.Pages["p.md"], want) {
		t.Errorf("page:\n%s\nwant it to hold:\n%s", after.Pages["p.md"], want)
	}
	if len(e.Requests) != 0 {
		t.Errorf("requests changed: %v", e.Requests)
	}
	// An insert after A's last block goes in A's text too.
	after, _ = pageOp(t, b, strings.Replace(view, "New text here.", "New text here.\n\nAdded.", 1))
	if !strings.Contains(after.Pages["p.md"], "::::mf-ins{req=A}\n\nNew text here.\n\n:::mf-ins{req=R}\n\nAdded.\n\n:::\n\n::::") {
		t.Errorf("page:\n%s", after.Pages["p.md"])
	}
}

func TestPageOpRefusals(t *testing.T) {
	page := "---\ntitle: x\n---\nOne :mf-del[old]{req=O}:mf-ins[new]{req=O} text.\n\n:::mf-del{req=A}\n\nOld.\n\n:::\n\n:::mf-ins{req=A}\n\nPara.\n\n:::\n\nTwo.\n"
	b := opsBooks(t, map[string]string{"p.md": page}, map[string]string{
		"O": "title: O\nchangelog: O\n",
		"A": "title: A\nchangelog: A\n",
		"R": reqR + "after: [A]\n",
	})
	view := viewOf(b)
	for _, c := range []struct{ name, from, to, want string }{
		{"another request's mark", "One :mf-del[old]{req=O}:mf-ins[new]{req=O} text.", "One more text.", "holds O's mark, and O isn't in R's after"},
		{"across two places", "Para.\n\nTwo.", "Para!\n\nTwo!", "runs across the text of two places"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if !strings.Contains(view, c.from) {
				t.Fatalf("%q isn't in the view:\n%s", c.from, view)
			}
			text := strings.Replace(view, c.from, c.to, 1)
			refusedOps(t, b, "R", c.want, Op{Op: "page", Page: "p.md", Text: &text})
		})
	}
	refusedOps(t, b, "R", "there's no page none.md", Op{Op: "page", Page: "none.md", Text: str("x")})
	refusedOps(t, b, "R", "it needs text", Op{Op: "page", Page: "p.md"})
}

func TestPageOpInlineAfterChangeIsRefused(t *testing.T) {
	page := "One :mf-del[old]{req=A}:mf-ins[new]{req=A} text.\n\nTwo.\n"
	b := opsBooks(t, map[string]string{"p.md": page}, map[string]string{"A": "title: A\nchangelog: A\n", "R": reqR + "after: [A]\n"})
	text := strings.Replace(viewOf(b), "One new text.", "One newer text.", 1)
	refusedOps(t, b, "R", "edit it with {op: change, page, find, text, in: A}", Op{Op: "page", Page: "p.md", Text: &text})
}

func TestLCS(t *testing.T) {
	got := lcs(strings.Split("abcbdab", ""), strings.Split("bdcaba", ""))
	if len(got) != 4 {
		t.Errorf("lcs %v", got)
	}
	for i := 1; i < len(got); i++ {
		if got[i][0] <= got[i-1][0] || got[i][1] <= got[i-1][1] {
			t.Errorf("lcs %v isn't in order", got)
		}
	}
}

// lcsFull is lcs by a full table, as it was before it left out the start
// and end a and b share.
func lcsFull(a, b []string) [][2]int {
	n, m := len(a), len(b)
	table := make([][]int, n+1)
	for i := range table {
		table[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				table[i][j] = table[i+1][j+1] + 1
			} else {
				table[i][j] = max(table[i+1][j], table[i][j+1])
			}
		}
	}
	var out [][2]int
	for i, j := 0, 0; i < n && j < m; {
		switch {
		case a[i] == b[j]:
			out = append(out, [2]int{i, j})
			i++
			j++
		case table[i+1][j] >= table[i][j+1]:
			i++
		default:
			j++
		}
	}
	return out
}

// Leaving out the shared start and end gives the same pairs as the full
// table, including where its walk matches into the shared end early.
func TestLCSIsTheFullTables(t *testing.T) {
	cases := [][2]string{
		{"zx", "xwx"}, {"yx", "xyx"}, {"xyx", "xy"}, {"abcbdab", "bdcaba"},
		{"", "abc"}, {"abc", ""}, {"abc", "abc"}, {"aab", "ab"}, {"abab", "baba"},
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for range 5000 {
		word := func() string {
			s := make([]byte, rng.IntN(9))
			for i := range s {
				s[i] = "abc"[rng.IntN(3)]
			}
			return string(s)
		}
		start, end := word(), word()
		cases = append(cases, [2]string{start + word() + end, start + word() + end})
	}
	for _, c := range cases {
		a, b := strings.Split(c[0], ""), strings.Split(c[1], "")
		if c[0] == "" {
			a = nil
		}
		if c[1] == "" {
			b = nil
		}
		if got, want := lcs(a, b), lcsFull(a, b); !reflect.DeepEqual(got, want) {
			t.Errorf("lcs(%q, %q) = %v, want %v", c[0], c[1], got, want)
		}
	}
}

// Long lists that differ only in the middle cost no full table.
func TestLCSOfLongListsThatShareTheirEndsIsCheap(t *testing.T) {
	a := make([]string, 100000)
	for i := range a {
		a[i] = strconv.Itoa(i)
	}
	b := slices.Clone(a)
	b[50000] = "changed"
	var got [][2]int
	allocs := testing.AllocsPerRun(1, func() { got = lcs(a, a) })
	if len(got) != len(a) || got[len(a)-1] != [2]int{len(a) - 1, len(a) - 1} {
		t.Errorf("lcs of a list with itself has %d pairs", len(got))
	}
	if allocs > 100 {
		t.Errorf("lcs of a list with itself made %v allocations", allocs)
	}
	got = lcs(a, b)
	if len(got) != len(a)-1 || got[50000] != [2]int{50001, 50001} {
		t.Errorf("lcs of lists one block apart has %d pairs", len(got))
	}
}

// Long lists that differ throughout their middle cost no table past
// maxLCSCells: the middle is replaced whole.
func TestLCSOfLongListsThatDifferIsBounded(t *testing.T) {
	a := []string{"start"}
	b := []string{"start"}
	for i := range 2000 {
		a = append(a, strconv.Itoa(i))
		b = append(b, "new"+strconv.Itoa(i), strconv.Itoa(i))
	}
	a, b = append(a, "end"), append(b, "new", "end")
	want := [][2]int{{0, 0}, {len(a) - 1, len(b) - 1}}
	if got := lcs(a, b); !reflect.DeepEqual(got, want) {
		t.Errorf("lcs = %d pairs, want %v", len(got), want)
	}
}

// On cove's own books, converted to marks, a page op with each request's
// view of a page it changes changes nothing; with a block of that view
// edited, the request's view afterwards is the text written, or the op is
// refused.
func TestPageOpOnCovesBooks(t *testing.T) {
	old, _, err := Load(tarFS(t, "testdata/cove-metafore.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Convert(old, func(p string) string { return RevisionID(Strip(old.Pages[p])) })
	ops, refused := 0, 0
	for _, id := range sortedKeys(b.Requests) {
		// The pages that hold its marks are all its view changes.
		some := Books{Pages: map[string]string{}, Requests: b.Requests, Broken: b.Broken}
		for p, text := range b.Pages {
			if strings.Contains(text, id) {
				some.Pages[p] = text
			}
		}
		o := OverlayMarks(some, []string{id})
		if len(o.Left) > 0 {
			continue
		}
		for _, p := range o.Changes[id].Changed {
			if _, ok := b.Pages[p]; !ok {
				continue
			}
			view := o.Pages[p]
			e, err := ApplyOps(b, id, []Op{{Op: "page", Page: p, Text: &view}})
			if err != nil {
				t.Errorf("%s %s, as it is: %v", id, p, err)
				continue
			}
			if len(e.Pages) > 0 || len(e.Requests) > 0 || !reflect.DeepEqual(e.Request, b.Requests[id]) {
				t.Errorf("%s %s, as it is, changed %v", id, p, sortedKeys(e.Pages))
			}
			blocks := parse(view).children
			for i := 0; i < len(blocks); i += 3 {
				n := blocks[i]
				if n.kind == kindYAML {
					continue
				}
				text := view[:lineStart(view, n.start)] + "Edited.\n" + view[lineEndNL(view, n.end):]
				ops++
				e, err := ApplyOps(b, id, []Op{{Op: "page", Page: p, Text: &text}})
				if err != nil {
					refused++
					t.Logf("%s %s block %d: %v", id, p, i, err)
					var r *Refusal
					if !errors.As(err, &r) {
						t.Fatalf("%s %s block %d: %v", id, p, i, err)
					}
					continue
				}
				// Page p alone, with the requests, gives its view.
				after := withEdit(Books{Pages: map[string]string{p: b.Pages[p]}, Requests: b.Requests, Broken: b.Broken}, id, e)
				if got := OverlayMarks(after, []string{id}).Pages[p]; !slices.Equal(keysOf(got), keysOf(text)) {
					t.Errorf("%s %s block %d: the view afterwards isn't the text written:\n%s", id, p, i, firstDiff(text, got))
				}
				if StripMarks(after.Pages[p]) != StripMarks(b.Pages[p]) && CollapseBlank(StripMarks(after.Pages[p])) != CollapseBlank(StripMarks(b.Pages[p])) {
					t.Errorf("%s %s block %d: the as-is text changed", id, p, i)
				}
				if s := analyzeMarks(after).states[id]; s.Errors > 0 || len(s.Stale) > 0 {
					t.Errorf("%s %s block %d: %+v", id, p, i, s)
				}
			}
		}
	}
	t.Logf("%d edits, %d refused", ops, refused)
}
