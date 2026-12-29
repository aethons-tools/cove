package jam

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/metafore/status"
)

// treeEdits is the diff from the stored pages to them with change applied
// to a copy of the page id.
func (f *reqFixture) treeEdits(id string, change func(doc *tree.Node)) []tree.Edit {
	f.t.Helper()
	pg := f.treePage(id)
	base := tree.Pages{pg.ID: &pg}
	goal, _ := tree.Apply(base, nil)
	change(goal[pg.ID].Doc)
	return tree.Diff(base, goal)
}

// treeReq stores a draft tree request with edits and after.
func (f *reqFixture) treeReq(id string, after []string, edits []tree.Edit) {
	f.t.Helper()
	ctx, p := context.Background(), string(f.project.ID)
	rev, err := f.books.AsIsRevision(ctx, p)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.books.CreateTreeRequest(ctx, p, books.TreeRequest{ID: id, Title: id, Changelog: id, After: after, Base: rev, Edits: edits}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *reqFixture) treeRequest(id string) books.TreeRequest {
	f.t.Helper()
	r, err := f.books.TreeRequest(context.Background(), string(f.project.ID), id)
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

func lastBlock(doc *tree.Node) *tree.Node { return doc.Content[len(doc.Content)-1] }

func TestTreeRecheckStoresFindings(t *testing.T) {
	f := newTreeFixture(t)
	f.treeReq("A", nil, f.treeEdits(treeStartID, func(d *tree.Node) { d.Content = d.Content[:len(d.Content)-1] }))
	f.treeReq("B", nil, f.treeEdits(treeStartID, func(d *tree.Node) { lastBlock(d).Content = []*tree.Node{tree.Text("Sign in second.")} }))
	f.rq.recheck(context.Background(), f.project)
	a, b := f.treeRequest("A"), f.treeRequest("B")
	if a.Check == nil || !slices.Equal(a.Check.Conflicts, []string{"B"}) || a.Check.Ready {
		t.Errorf("A's Check = %+v, want a conflict with B", a.Check)
	}
	if b.Check == nil || !slices.Equal(b.Check.Conflicts, []string{"A"}) {
		t.Errorf("B's Check = %+v, want a conflict with A", b.Check)
	}
	want := f.nodeOf(treeStartID, "Sign in first.")
	if !slices.ContainsFunc(a.Findings, func(x books.Finding) bool { return x.Code == "conflict" && x.Request == "A" && x.Node == want }) {
		t.Errorf("A's findings = %+v, want a conflict on %s", a.Findings, want)
	}
	f.signalled()
}

// countingTrees counts SetTreeCheck calls.
type countingTrees struct {
	books.TreeStore
	checks int
}

func (c *countingTrees) SetTreeCheck(ctx context.Context, project string, fs []books.Finding, st map[string]status.Request) error {
	c.checks++
	return c.TreeStore.SetTreeCheck(ctx, project, fs, st)
}

// A project still on marks has nothing to check: recheck stores no Check and
// sends no signal.
func TestTreeRecheckLeavesMarksAlone(t *testing.T) {
	f := newReqFixture(t)
	c := &countingTrees{TreeStore: f.books}
	f.rq.Trees = c
	f.rq.recheck(context.Background(), f.project)
	if c.checks != 0 {
		t.Errorf("SetTreeCheck called %d times on a marks project", c.checks)
	}
	if st := f.state("COV-1"); st.Check != nil {
		t.Errorf("COV-1 has a Check %+v: a marks project isn't checked", st.Check)
	}
	select {
	case s := <-f.sigs:
		t.Errorf("signal %+v; want none", s)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestTreeMapEditRechecksTrees(t *testing.T) {
	f := newMapFixture(t)
	ctx := context.Background()
	pg, probs := tree.FromMarkdown("help", "# A\n\nOne.\n", &tree.Counter{}, nil)
	if pg == nil || len(probs) > 0 {
		t.Fatal(probs)
	}
	pg.ID = "p1"
	bk := []books.TreeBook{{Folder: "help", Name: "help", Title: "Help", Nav: []books.NavEntry{{Page: "p1"}}}}
	if err := f.books.SwitchToTree(ctx, f.pid, bk, []tree.Page{*pg}, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	f.h.Trees = f.books
	if w := f.edit("editor", mapV2, 1); w.Code != 200 {
		t.Fatalf("map_edit = %d %s", w.Code, w.Body)
	}
	fs, err := f.books.TreeFindings(ctx, f.pid)
	if err != nil {
		t.Fatal(err)
	}
	var page string
	for _, x := range fs {
		if x.Code == "map-uncovered-page" {
			page = x.Page
		}
	}
	if page != "p1" {
		t.Errorf("findings = %+v, want map-uncovered-page on p1", fs)
	}
}

func TestTreeRecheckNavEdits(t *testing.T) {
	f := newTreeFixture(t)
	ctx := context.Background()
	start := f.treePage(treeStartID)
	nav := func(base []books.NavEntry, n []books.NavEntry) []tree.Edit {
		return []tree.Edit{{Op: tree.OpNav, Book: "help", Nav: n, Base: books.NavHash(base)}}
	}
	cur := []books.NavEntry{{Page: start.ID, Title: "Start"}}
	f.treeReq("A", nil, nav(cur, []books.NavEntry{{Page: start.ID, Title: "First"}}))
	f.treeReq("B", nil, nav(cur, []books.NavEntry{{Page: start.ID, Title: "Begin"}}))
	f.rq.recheck(ctx, f.project)
	a, b := f.treeRequest("A"), f.treeRequest("B")
	if a.Check == nil || !slices.Equal(a.Check.Conflicts, []string{"B"}) || a.Check.Ready || !slices.Equal(b.Check.Conflicts, []string{"A"}) || b.Check.Ready {
		t.Fatalf("A = %+v, B = %+v; want a nav conflict", a.Check, b.Check)
	}
	if !slices.ContainsFunc(a.Findings, func(x books.Finding) bool { return x.Code == "conflict" && x.Request == "A" }) {
		t.Errorf("A's findings = %+v, want a conflict", a.Findings)
	}

	// B after A: B's base nav is A's, so B's edit is written against the wrong nav (stale), but no conflict.
	if _, err := f.books.UpdateTreeRequest(ctx, string(f.project.ID), "B", f.treeRequest("B").Version, func(r *books.TreeRequest) error {
		r.After = []string{"A"}
		r.Edits = nav([]books.NavEntry{{Page: start.ID, Title: "First"}}, []books.NavEntry{{Page: start.ID, Title: "Begin"}})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.rq.recheck(ctx, f.project)
	a, b = f.treeRequest("A"), f.treeRequest("B")
	if len(a.Check.Conflicts) != 0 || len(b.Check.Conflicts) != 0 || len(b.Check.Stale) != 0 || len(b.Check.BlockedBy) != 1 {
		t.Errorf("after: A = %+v, B = %+v; want no conflict, no stale", a.Check, b.Check)
	}

	// A nav edit whose Base isn't the nav's hash is stale.
	if _, err := f.books.UpdateTreeRequest(ctx, string(f.project.ID), "A", f.treeRequest("A").Version, func(r *books.TreeRequest) error {
		r.Edits[0].Base = "0000000000000000"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.rq.recheck(ctx, f.project)
	if a = f.treeRequest("A"); len(a.Check.Stale) != 1 || a.Check.Ready {
		t.Errorf("stale: A = %+v", a.Check)
	}
	if !slices.ContainsFunc(a.Findings, func(x books.Finding) bool { return x.Code == "stale" && x.Book == "help" }) {
		t.Errorf("stale: A's findings = %+v, want a stale finding naming the book help", a.Findings)
	}

	// A nav naming a page that isn't there is a bad-edit, counted once.
	if _, err := f.books.UpdateTreeRequest(ctx, string(f.project.ID), "A", f.treeRequest("A").Version, func(r *books.TreeRequest) error {
		r.Edits = nav(cur, []books.NavEntry{{Page: "p999"}})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.rq.recheck(ctx, f.project)
	a = f.treeRequest("A")
	n := 0
	for _, x := range a.Findings {
		if x.Code == "bad-edit" && x.Request == "A" {
			n++
		}
	}
	if a.Check.Errors != 1 || a.Check.Ready || n != 1 {
		t.Errorf("bad nav: Check = %+v, bad-edit findings %d (%+v)", a.Check, n, a.Findings)
	}
}
