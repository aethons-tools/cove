package books_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"io"
	"os"
	"path"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/books/tree"
)

const helpBook = "name: help\ntitle: Help\nlabel: help/\n"

// reqSet is treeSet with the book config above and the requests given,
// each an open Approved request on its own unit.
func reqSet(files map[string]string, requests map[string]string) books.Set {
	set := treeSet(helpBook, files)
	set.Books[0].Label = "help/"
	for id, yml := range requests {
		set.Requests = append(set.Requests, books.Request{ID: id, Unit: "wrk_" + id, Config: []byte(yml), State: books.Approved, Version: 1})
	}
	return set
}

func reqByID(t *testing.T, ts books.TreeSet, id string) books.TreeRequest {
	t.Helper()
	for _, r := range ts.Requests {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("no request %s in %+v", id, ts.Requests)
	return books.TreeRequest{}
}

func TestMarksToTreeRequestAddsOneRow(t *testing.T) {
	// COV-1 replaces the table with one that has another row (an mf-del then
	// an mf-ins: a mark can't sit inside a table). It converts to one insert
	// under the table, not to a whole-table delete and insert.
	set := reqSet(map[string]string{
		"nav.md":   "* [Start](start.md)\n",
		"start.md": "# Start\n\n:::mf-del{req=COV-1}\n| a | b |\n| - | - |\n| 1 | 2 |\n:::\n:::mf-ins{req=COV-1}\n| a | b |\n| - | - |\n| 1 | 2 |\n| 3 | 4 |\n:::\n",
	}, map[string]string{"COV-1": "title: Add a row\nchangelog: Adds a row.\n"})
	ts, problems := books.MarksToTree(set, &tree.Counter{})
	if errs := errorsOf(problems); len(errs) > 0 {
		t.Fatalf("errors: %+v", errs)
	}
	r := reqByID(t, ts, "COV-1")
	page := pageAt(t, ts, "help", "start.md")
	table := page.Doc.Content[1]
	if table.Type != tree.TypeTable {
		t.Fatalf("doc = %+v", page.Doc.Content)
	}
	if len(r.Edits) != 1 {
		t.Fatalf("edits = %+v", r.Edits)
	}
	e := r.Edits[0]
	if e.Op != "insert" || e.Page != page.ID || e.Parent != table.ID() || e.After != table.Content[len(table.Content)-1].ID() ||
		e.Content == nil || e.Content.Type != tree.TypeTableRow {
		t.Errorf("edit = %+v", e)
	}
	if r.Title != "Add a row" || r.Changelog != "Adds a row." || r.Base != 1 || r.State != books.Approved || r.Version != 1 {
		t.Errorf("request = %+v", r)
	}
	if r.Check == nil || !r.Check.Ready {
		t.Errorf("check = %+v, findings %+v", r.Check, r.Findings)
	}
}

func TestMarksToTreeOpenRequestFields(t *testing.T) {
	set := reqSet(map[string]string{"nav.md": "* [Start](start.md)\n", "start.md": "# Start\n\nOne.\n"}, map[string]string{
		"COV-1": "title: One\nchangelog: C1\n",
		"COV-2": "title: Two\nchangelog: C2\nafter: [COV-1]\n",
		"COV-3": "title: Three\nchangelog: C3\nstanding: true\n",
	})
	for i := range set.Requests {
		switch set.Requests[i].ID {
		case "COV-1":
			set.Requests[i].Unit, set.Requests[i].Author, set.Requests[i].Version = "wrk_1", "user:ada", 4
		case "COV-3":
			set.Requests[i].State = books.Building
		}
	}
	ts, problems := books.MarksToTree(set, &tree.Counter{})
	if errs := errorsOf(problems); len(errs) > 0 {
		t.Fatalf("errors: %+v", errs)
	}
	c1, c2, c3 := reqByID(t, ts, "COV-1"), reqByID(t, ts, "COV-2"), reqByID(t, ts, "COV-3")
	if c1.Unit != "wrk_1" || c1.Author != "user:ada" || c1.Version != 4 || c1.State != books.Approved || c1.Title != "One" || c1.Changelog != "C1" || c1.Standing || c1.Base != 1 {
		t.Errorf("COV-1 = %+v", c1)
	}
	if !reflect.DeepEqual(c2.After, []string{"COV-1"}) || c2.Title != "Two" {
		t.Errorf("COV-2 = %+v", c2)
	}
	if !c3.Standing || c3.State != books.Building || c3.Base != 1 || c3.Check == nil {
		t.Errorf("COV-3 = %+v", c3)
	}
	if ids := []string{ts.Requests[0].ID, ts.Requests[1].ID, ts.Requests[2].ID}; !sort.StringsAreSorted(ids) {
		t.Errorf("requests not sorted: %v", ids)
	}
}

func TestMarksToTreeRequestRewordsWords(t *testing.T) {
	set := reqSet(map[string]string{
		"nav.md":   "* [Start](start.md)\n",
		"start.md": "# Start\n\nThe quick :mf-del[brown]{req=COV-1}:mf-ins[red]{req=COV-1} fox.\n",
	}, map[string]string{"COV-1": "title: T\nchangelog: C\n"})
	ts, problems := books.MarksToTree(set, &tree.Counter{})
	if errs := errorsOf(problems); len(errs) > 0 {
		t.Fatalf("errors: %+v", errs)
	}
	para := pageAt(t, ts, "help", "start.md").Doc.Content[1]
	r := reqByID(t, ts, "COV-1")
	if len(r.Edits) != 1 || r.Edits[0].Op != "text" || r.Edits[0].Node != para.ID() {
		t.Fatalf("edits = %+v, paragraph %s", r.Edits, para.ID())
	}
}

func TestMarksToTreeRequestPagesAndFront(t *testing.T) {
	set := reqSet(map[string]string{
		"nav.md":   "* [Start](start.md)\n",
		"start.md": "---\nsummary: Old.\n---\n# Start\n",
		"old.md":   "# Old\n",
	}, map[string]string{"COV-1": "title: T\nchangelog: C\nremoves:\n  help/old.md: " + anchors.RevisionID("# Old\n") +
		"\nfront:\n  help/start.md:\n    summary:\n      was: Old.\n      text: New.\n"})
	set.Requests[0].Files = []books.File{
		{Path: "help/new.md", Data: []byte("# New\n\nHello.\n")},
		{Path: "help/images/x.png", Data: []byte("PNG")},
	}
	ts, problems := books.MarksToTree(set, &tree.Counter{})
	if errs := errorsOf(problems); len(errs) > 0 {
		t.Fatalf("errors: %+v", errs)
	}
	r := reqByID(t, ts, "COV-1")
	byOp := map[string]tree.Edit{}
	for _, e := range r.Edits {
		byOp[e.Op] = e
	}
	if len(r.Edits) != 4 {
		t.Fatalf("edits = %+v", r.Edits)
	}
	add := byOp["add-page"]
	if add.Path != "new.md" || add.Book != "help" || add.Label != books.PageLabel("help/", "new.md", "# New\n\nHello.\n") || add.Content == nil || add.Content.Type != tree.TypeDoc {
		t.Errorf("add-page = %+v", add)
	}
	if rm := byOp["remove-page"]; rm.Page != pageAt(t, ts, "help", "old.md").ID {
		t.Errorf("remove-page = %+v", rm)
	}
	if f := byOp["front"]; f.Field != "summary" || f.Value == nil || strings.TrimSpace(*f.Value) != "New." || f.Page != pageAt(t, ts, "help", "start.md").ID {
		t.Errorf("front = %+v", f)
	}
	if f := byOp["add-file"]; f.Path != "help/images/x.png" || f.Data != base64.StdEncoding.EncodeToString([]byte("PNG")) {
		t.Errorf("add-file = %+v", f)
	}
}

func TestMarksToTreeRequestNav(t *testing.T) {
	set := reqSet(map[string]string{
		"nav.md":   "* [Start](start.md)\n:::mf-ins{req=COV-1}\n* [New](new.md)\n:::\n",
		"start.md": "# Start\n",
	}, map[string]string{"COV-1": "title: T\nchangelog: C\n"})
	set.Requests[0].Files = []books.File{{Path: "help/new.md", Data: []byte("# New\n")}}
	ts, problems := books.MarksToTree(set, &tree.Counter{})
	if errs := errorsOf(problems); len(errs) > 0 {
		t.Fatalf("errors: %+v", errs)
	}
	r := reqByID(t, ts, "COV-1")
	var add, nav *tree.Edit
	for i := range r.Edits {
		switch r.Edits[i].Op {
		case "add-page":
			add = &r.Edits[i]
		case "nav":
			nav = &r.Edits[i]
		}
	}
	if add == nil || nav == nil || len(r.Edits) != 2 {
		t.Fatalf("edits = %+v", r.Edits)
	}
	asIs := ts.Books[0].Nav
	want := []books.NavEntry{{Page: pageAt(t, ts, "help", "start.md").ID, Title: "Start"}, {Page: add.Page, Title: "New"}}
	if nav.Book != "help" || !reflect.DeepEqual(nav.Nav, want) || nav.Base != books.NavHash(asIs) {
		t.Errorf("nav edit = %+v, want nav %+v base %s", nav, want, books.NavHash(asIs))
	}
}

func TestMarksToTreeAfterChain(t *testing.T) {
	set := reqSet(map[string]string{
		"nav.md":   "* [Start](start.md)\n",
		"start.md": "# Start\n\nOne.\n\n:::mf-ins{req=COV-1}\nThe quick :mf-del[brown]{req=COV-2}:mf-ins[red]{req=COV-2} fox jumps.\n:::\n",
	}, map[string]string{
		"COV-1": "title: One\nchangelog: C\n",
		"COV-2": "title: Two\nchangelog: C\nafter: [COV-1]\n",
	})
	ts, problems := books.MarksToTree(set, &tree.Counter{})
	if errs := errorsOf(problems); len(errs) > 0 {
		t.Fatalf("errors: %+v", errs)
	}
	c1, c2 := reqByID(t, ts, "COV-1"), reqByID(t, ts, "COV-2")
	if len(c1.Edits) != 1 || c1.Edits[0].Op != "insert" {
		t.Fatalf("COV-1 edits = %+v", c1.Edits)
	}
	if len(c2.Edits) != 1 || c2.Edits[0].Op != "text" || c2.Edits[0].Node != c1.Edits[0].Content.ID() {
		t.Fatalf("COV-2 edits = %+v, want a text edit of %s", c2.Edits, c1.Edits[0].Content.ID())
	}
	asIs := tree.Pages{}
	for i := range ts.Pages {
		asIs[ts.Pages[i].ID] = &ts.Pages[i]
	}
	applied, probs := tree.Apply(asIs, append(append([]tree.Edit{}, c1.Edits...), c2.Edits...))
	if len(probs) > 0 {
		t.Fatalf("problems: %+v", probs)
	}
	para := applied[pageAt(t, ts, "help", "start.md").ID].Doc.Content[2]
	if got := tree.PlainText(para); got != "The quick red fox jumps." {
		t.Errorf("paragraph = %q", got)
	}
	if c2.Check == nil || !reflect.DeepEqual(c2.Check.BlockedBy, []string{"COV-1"}) {
		t.Errorf("COV-2 check = %+v", c2.Check)
	}
}

func TestMarksToTreeRequestRefusals(t *testing.T) {
	files := map[string]string{"nav.md": "* [Start](start.md)\n", "start.md": "# Start\n"}
	for _, tc := range []struct {
		name  string
		files map[string]string
		reqs  map[string]string
		code  string
		want  string // text the message holds
		on    []string
	}{
		{"bad request", files, map[string]string{"COV-1": "- not\n- a mapping\n"}, "bad-request", "", []string{"COV-1"}},
		{"conflict", map[string]string{"nav.md": "* [Start](start.md)\n", "start.md": "# Start\n\n::::mf-del{req=COV-2}\nIntro.\n\n:::mf-ins{req=COV-1}\nSee more.\n:::\n::::\n"}, map[string]string{"COV-1": "title: A\nchangelog: C\n", "COV-2": "title: B\nchangelog: C\n"}, "request-left-out", "conflict", []string{"COV-1"}},
		{"cycle", map[string]string{"nav.md": "* [Start](start.md)\n", "start.md": "# Start\n"},
			map[string]string{"COV-1": "title: A\nchangelog: C\nafter: [COV-2]\n", "COV-2": "title: B\nchangelog: C\nafter: [COV-1]\n"}, "after-cycle", "", []string{"COV-1", "COV-2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := books.MarksToTree(reqSet(tc.files, tc.reqs), &tree.Counter{})
			var on []string
			for _, p := range problems {
				if p.Code == tc.code && p.Level == "error" && strings.Contains(p.Message, tc.want) {
					on = append(on, p.Request)
				}
			}
			sort.Strings(on)
			if len(on) == 0 || (tc.on != nil && !reflect.DeepEqual(on, tc.on)) {
				t.Errorf("%s problems on %v, want %v: %+v", tc.code, on, tc.on, problems)
			}
		})
	}
}

func TestMarksToTreeClosedRequests(t *testing.T) {
	set := reqSet(map[string]string{"nav.md": "* [Start](start.md)\n", "start.md": "# Start\n"}, nil)
	set.Requests = []books.Request{
		{ID: "COV-9", Unit: "wrk_9", Config: []byte("title: Nine\nchangelog: C9\n"), State: books.Applied, Version: 3},
		{ID: "COV-8", Unit: "wrk_8", Config: []byte("title: Eight\nchangelog: C8\nstanding: true\n"), State: books.Applied, Version: 2},
		{ID: "COV-7", Unit: "wrk_7", Config: []byte("- nope"), State: books.Removed, Version: 1},
	}
	ts, problems := books.MarksToTree(set, &tree.Counter{})
	if errs := errorsOf(problems); len(errs) > 0 {
		t.Fatalf("errors: %+v", errs)
	}
	want9 := books.TreeRequest{ID: "COV-9", Unit: "wrk_9", Title: "Nine", Changelog: "C9", State: books.Applied, Version: 3}
	if got := reqByID(t, ts, "COV-9"); !reflect.DeepEqual(got, want9) {
		t.Errorf("COV-9 = %+v, want %+v", got, want9)
	}
	if got := reqByID(t, ts, "COV-8"); !got.Standing || got.Edits != nil || got.Check != nil {
		t.Errorf("COV-8 = %+v", got)
	}
	if got := reqByID(t, ts, "COV-7"); got.Title != "" || got.State != books.Removed || got.Version != 1 {
		t.Errorf("COV-7 = %+v", got)
	}
}

// coveSnapshot is the cove repository's metafore as a marks Set, as ConvertSet
// makes it: tree/testdata/cove-metafore.tar.gz (a copy of anchors'). When
// phase 6 removes ConvertSet, this reads a frozen testdata/cove-marks.json.gz
// instead.
func coveSnapshot(t *testing.T) books.Set {
	t.Helper()
	raw, err := os.ReadFile("tree/testdata/cove-metafore.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var set books.Set
	folders := map[string]*books.BookFiles{}
	reqs := map[string]*books.Request{}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if rest, ok := strings.CutPrefix(h.Name, "metafore/books/"); ok {
			folder, p, _ := strings.Cut(rest, "/")
			b := folders[folder]
			if b == nil {
				b = &books.BookFiles{Book: books.Book{Name: folder, Folder: folder}}
				folders[folder] = b
			}
			if p == books.BookConfigFile {
				b.Config = data
			} else {
				b.Files = append(b.Files, books.File{Path: p, Data: data})
			}
		} else if rest, ok := strings.CutPrefix(h.Name, "metafore/requests/"); ok {
			id, p, _ := strings.Cut(rest, "/")
			r := reqs[id]
			if r == nil {
				r = &books.Request{ID: id, Unit: "wrk_" + id, State: books.Approved, Version: 1}
				reqs[id] = r
			}
			if p == books.RequestConfigFile {
				r.Config = data
			} else {
				r.Files = append(r.Files, books.File{Path: path.Clean(p), Data: data})
			}
		}
	}
	for _, b := range folders {
		set.Books = append(set.Books, *b)
	}
	sort.Slice(set.Books, func(i, j int) bool { return set.Books[i].Folder < set.Books[j].Folder })
	for _, r := range reqs {
		set.Requests = append(set.Requests, *r)
	}
	out, _ := books.ConvertSet(set)
	return out
}

func TestMarksToTreeCoveSnapshot(t *testing.T) {
	set := coveSnapshot(t)
	ts, problems := books.MarksToTree(set, &tree.Counter{})
	if errs := errorsOf(problems); len(errs) > 0 {
		t.Fatalf("%d errors, first: %+v", len(errs), errs[0])
	}
	if len(ts.Pages) < 150 || len(ts.Books) != 2 {
		t.Errorf("%d pages, %d books", len(ts.Pages), len(ts.Books))
	}
	r := reqByID(t, ts, "COV-877")
	if len(r.Edits) < 1 {
		t.Fatalf("COV-877 has no edits")
	}
	have := map[string]bool{}
	for _, p := range ts.Pages {
		have[p.ID] = true
	}
	for _, e := range r.Edits {
		if e.Op == "add-page" {
			have[e.Page] = true // later edits may name a page the request adds
		}
	}
	for _, e := range r.Edits {
		if e.Op != "add-page" && e.Op != "add-file" && e.Op != "nav" && !have[e.Page] {
			t.Errorf("edit %s names page %q, which isn't in the set", e.Op, e.Page)
		}
	}
}

func TestRequestRoundTripWrapsCode(t *testing.T) {
	got := books.RequestRoundTrip("R1", tree.Problem{Level: "info", Code: "round-trip-text", Page: "pg1", Message: "help/a.md: line 2"})
	if got.Level != "error" || got.Code != "request-round-trip" || got.Request != "R1" || got.Page != "pg1" ||
		got.Message != "round-trip-text: help/a.md: line 2" {
		t.Errorf("got %+v", got)
	}
}
