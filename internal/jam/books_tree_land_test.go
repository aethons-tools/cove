package jam

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
)

// setTreeState moves request id to state through the store, one legal step at a time.
func (f *reqFixture) setTreeState(id string, to books.State) {
	f.t.Helper()
	ctx, project := context.Background(), string(f.project.ID)
	path := map[books.State][]books.State{
		books.Proposed: {books.Proposed}, books.Approved: {books.Proposed, books.Approved},
		books.Building: {books.Proposed, books.Approved, books.Building},
	}[to]
	for _, s := range path {
		if cur := f.treeRequest(id).State; cur == s || cur == to || (cur == books.Approved && s == books.Proposed) || (cur == books.Building && s != books.Building) {
			continue
		}
		if _, err := f.books.SetTreeRequestState(ctx, project, id, s); err != nil {
			f.t.Fatal(err)
		}
	}
}

// landTree approves request id through the store and lands it: UnitDone for
// ACME-7's own request, applyDoneTree for any other. It answers what Jam says.
func (f *reqFixture) landTree(id string) string {
	f.t.Helper()
	ctx := context.Background()
	f.setTreeState(id, books.Approved)
	f.rq.recheck(ctx, f.project)
	if f.treeRequest(id).Unit == string(f.unit.ID) {
		u, _ := f.units.Unit(f.unit.ID)
		f.rq.UnitDone(ctx, u)
		return ""
	}
	return f.rq.applyDoneTree(ctx, f.project, id, true)
}

// sevenReq stores ACME-7, a draft on the fixture's unit, with edits, and checks the books.
func (f *reqFixture) sevenReq(after []string, edits ...tree.Edit) {
	f.t.Helper()
	ctx, p := context.Background(), string(f.project.ID)
	rev, err := f.books.AsIsRevision(ctx, p)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.books.CreateTreeRequest(ctx, p, books.TreeRequest{ID: "ACME-7", Unit: string(f.unit.ID), Title: "Seven", Changelog: "Says hi", After: after, Base: rev, Edits: edits}); err != nil {
		f.t.Fatal(err)
	}
	f.rq.recheck(ctx, f.project)
}

// unitDone marks ACME-7's unit done.
func (f *reqFixture) unitDone() {
	f.t.Helper()
	done, now := UnitDone, time.Now()
	obs := NewUnitEvent("linear", now, IssueObservedData{Updated: now, Status: &done})
	obs.ID = ObservedEventID(string(f.tracker.ID), "iss-7", now)
	if _, err := f.units.Append(context.Background(), f.unit.ID, obs); err != nil {
		f.t.Fatal(err)
	}
}

func (f *reqFixture) snap() TreeSnap {
	f.t.Helper()
	s, err := f.rq.readTreeSnap(context.Background(), f.project)
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

// newPage is a help page at path made from src, labelled "help/<path>", with ids from n.
func newPage(t *testing.T, path, src string, n int64) tree.Page {
	t.Helper()
	pg, probs := tree.FromMarkdown("help", path, src, &tree.Counter{N: n}, nil)
	if pg == nil || len(probs) > 0 {
		t.Fatalf("FromMarkdown: %v", probs)
	}
	pg.Label = "help/" + strings.TrimSuffix(path, ".md")
	return *pg
}

func addPageEdit(pg tree.Page) tree.Edit {
	return tree.Edit{Op: tree.OpAddPage, Page: pg.ID, Book: pg.Book, Path: pg.Path, Label: pg.Label, Content: pg.Doc}
}

// reword is the diff of start.md with the paragraph at index i (0 is the heading) holding text.
func (f *reqFixture) reword(i int, text string) []tree.Edit {
	return f.treeEdits("start.md", func(d *tree.Node) { d.Content[i].Content = []*tree.Node{tree.Text(text)} })
}

func (f *reqFixture) treeBook() books.TreeBook {
	f.t.Helper()
	bs, err := f.books.TreeBooks(context.Background(), string(f.project.ID))
	if err != nil || len(bs) != 1 {
		f.t.Fatalf("books = %+v, %v", bs, err)
	}
	return bs[0]
}

func (f *reqFixture) treeText(path string) string {
	f.t.Helper()
	return tree.PlainText(f.treePage(path).Doc)
}

func (f *reqFixture) revision() int {
	f.t.Helper()
	r, err := f.books.AsIsRevision(context.Background(), string(f.project.ID))
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

func TestTreeLandOnUnitDone(t *testing.T) {
	f := newTreeFixture(t)
	nw := newPage(t, "new.md", "# New\n\nFresh.\n", 100)
	data := base64.StdEncoding.EncodeToString([]byte("png"))
	f.sevenReq(nil, append(f.reword(2, "Log in first."), addPageEdit(nw), tree.Edit{Op: tree.OpAddFile, Path: "help/images/x.png", Data: data})...)
	f.landTree("ACME-7")

	if got := f.treeText("start.md"); !strings.Contains(got, "Log in first.") || strings.Contains(got, "Sign in first.") {
		t.Errorf("start.md = %q", got)
	}
	if got := f.treePage("new.md"); got.ID != nw.ID || got.Label != "help/new" {
		t.Errorf("new.md = %+v", got)
	}
	start := f.treePage("start.md")
	if nav := f.treeBook().Nav; len(nav) != 2 || nav[0].Page != start.ID || nav[1].Page != nw.ID {
		t.Errorf("nav = %+v; want start then the new page", nav)
	}
	if file, err := f.books.TreeFiles(context.Background(), string(f.project.ID), "help"); err != nil || len(file) != 1 || string(file[0].Data) != "png" {
		t.Errorf("files = %+v, %v", file, err)
	}
	if got := f.treeRequest("ACME-7").State; got != books.Applied {
		t.Errorf("state = %s; want applied", got)
	}
	if f.revision() != 2 {
		t.Errorf("revision = %d; want 2", f.revision())
	}
	if !f.posted("Jam applied request ACME-7") {
		t.Errorf("work log = %+v", f.log())
	}
}

func TestTreeLandNotReady(t *testing.T) {
	f := newTreeFixture(t)
	f.treeReq("B", nil, f.reword(1, "Hi."))
	f.sevenReq([]string{"B"}, f.reword(2, "Log in first.")...)
	f.landTree("ACME-7")
	if got := f.treeRequest("ACME-7").State; got != books.Approved {
		t.Errorf("state = %s; want approved still", got)
	}
	if f.revision() != 1 || strings.Contains(f.treeText("start.md"), "Log in") {
		t.Errorf("something was stored: revision %d", f.revision())
	}
	if !f.posted("Jam didn't apply request ACME-7 when ACME-7 was done: it's blocked by B") {
		t.Errorf("work log = %+v", f.log())
	}
}

func TestTreeLandStaleBlocks(t *testing.T) {
	f := newTreeFixture(t)
	sign := f.nodeOf("start.md", "Sign in first.")
	f.sevenReq(nil, f.reword(2, "Log in first.")...)
	f.treeReq("B", nil, f.reword(2, "Sign in second."))
	f.landDirect("B")
	f.landTree("ACME-7")
	if got := f.treeRequest("ACME-7").State; got != books.Approved || !strings.Contains(f.treeText("start.md"), "Sign in second.") {
		t.Fatalf("state = %s, text %q; want A not applied", got, f.treeText("start.md"))
	}
	if !f.posted("Jam didn't apply request ACME-7 when ACME-7 was done: its edits are stale: help/start.md node " + sign) {
		t.Fatalf("work log = %+v", f.log())
	}

	// A building request takes a drop, and lands at once, its unit done.
	f.setTreeState("ACME-7", books.Building)
	f.unitDone()
	w := SessionWriter(f.ticket)
	_, err := f.rq.TreeEdit(context.Background(), f.project, w, "ACME-7", f.treeRequest("ACME-7").Version, TreeEditBody{Ops: []TreeOp{{Op: "drop", Node: sign}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.treeRequest("ACME-7").State; got != books.Applied {
		t.Errorf("after the drop: %s; want applied", got)
	}
	if !f.posted("Jam applied request ACME-7") {
		t.Errorf("work log = %+v", f.log())
	}
}

// A drop on a building request that leaves another stale edit unsettled is
// refused, naming it, and loses nothing (decision 3).
func TestTreeBuildingDropKeepsOtherStale(t *testing.T) {
	f := newTreeFixture(t)
	hello := f.nodeOf("start.md", "Hello.")
	sign := f.nodeOf("start.md", "Sign in first.")
	both := func(a, b string) []tree.Edit {
		return f.treeEdits("start.md", func(d *tree.Node) {
			d.Content[1].Content = []*tree.Node{tree.Text(a)}
			d.Content[2].Content = []*tree.Node{tree.Text(b)}
		})
	}
	f.sevenReq(nil, both("Hi.", "Log in first.")...)
	f.treeReq("B", nil, both("Howdy.", "Sign in second."))
	f.landDirect("B")
	f.setTreeState("ACME-7", books.Building)
	before := f.treeRequest("ACME-7")
	if len(before.Edits) != 2 {
		t.Fatalf("ACME-7 edits = %+v; want 2", before.Edits)
	}

	w := SessionWriter(f.ticket)
	_, err := f.rq.TreeEdit(context.Background(), f.project, w, "ACME-7", before.Version, TreeEditBody{Ops: []TreeOp{{Op: "drop", Node: sign}}})
	var re *BookRequestError
	if !errors.As(err, &re) || re.Status != http.StatusConflict || !strings.Contains(re.Msg, "node "+hello) {
		t.Fatalf("err = %v; want a 409 naming node %s", err, hello)
	}
	if got := f.treeRequest("ACME-7"); got.Version != before.Version || len(got.Edits) != 2 {
		t.Errorf("ACME-7 version %d, edits %+v; want it untouched", got.Version, got.Edits)
	}

	// Dropping both settles them.
	if _, err := f.rq.TreeEdit(context.Background(), f.project, w, "ACME-7", before.Version, TreeEditBody{Ops: []TreeOp{{Op: "drop", Node: sign}, {Op: "drop", Node: hello}}}); err != nil {
		t.Fatal(err)
	}
	if got := f.treeRequest("ACME-7"); len(got.Edits) != 0 {
		t.Errorf("ACME-7 edits = %+v; want none", got.Edits)
	}
}

func TestTreeLandRebasesOthers(t *testing.T) {
	f := newTreeFixture(t)
	f.sevenReq(nil, f.reword(2, "Log in first.")...)
	f.treeReq("B", nil, f.reword(1, "Hi there."))
	f.rq.recheck(context.Background(), f.project)
	before := f.treeRequest("B")
	f.landTree("ACME-7")
	b := f.treeRequest("B")
	if b.Version <= before.Version || b.Base != f.revision() || b.Base != 2 {
		t.Errorf("B version %d -> %d, base %d; want it moved on to revision 2", before.Version, b.Version, b.Base)
	}
	_, goal, probs := f.snap().Goal("B")
	if len(probs) > 0 || !strings.Contains(tree.PlainText(goal[f.treePage("start.md").ID].Doc), "Hi there.") || !strings.Contains(tree.PlainText(goal[f.treePage("start.md").ID].Doc), "Log in first.") {
		t.Errorf("B's goal = %q, problems %+v", tree.PlainText(goal[f.treePage("start.md").ID].Doc), probs)
	}
	if b.Check == nil || len(b.Check.Stale) > 0 {
		t.Errorf("B's Check = %+v", b.Check)
	}
}

func TestTreeLandRebasesAfterChain(t *testing.T) {
	f := newTreeFixture(t)
	start := f.treePage("start.md")
	hello := f.nodeOf("start.md", "Hello.")
	pages := tree.Pages{start.ID: &start}
	aEdits := []tree.Edit{{Op: tree.OpInsert, Page: start.ID, After: hello, Content: idPara("n50", "Extra.")}}
	f.treeReq("A", nil, aEdits)
	withA, probs := tree.Apply(pages, aEdits)
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	goal, _ := tree.Apply(withA, nil)
	for _, c := range goal[start.ID].Doc.Content {
		if c.ID() == "n50" {
			c.Content = []*tree.Node{tree.Text("Extra, reworded.")}
		}
	}
	f.treeReq("B", []string{"A"}, tree.Diff(withA, goal))
	f.sevenReq(nil, f.reword(2, "Log in first.")...) // C lands
	bEdits, before := f.treeRequest("B").Edits, f.snap()
	f.landTree("ACME-7")

	b := f.treeRequest("B")
	// Rebasing B's edits from before the landing to after it, over the
	// after-chain (A's insert, itself rebased), is clean. Over the bare as-is
	// (the mistake decision 6 rules out) A's node is missing and B is stale.
	after := f.snap()
	oldBase, _ := before.Base("B")
	newBase, _ := after.Base("B")
	if _, probs := tree.Rebase(bEdits, oldBase, newBase); len(probs) > 0 {
		t.Errorf("rebasing B over its after-chain: problems %+v", probs)
	}
	if _, probs := tree.Rebase(bEdits, before.AsIs, after.AsIs); len(probs) == 0 {
		t.Error("rebasing B over the bare as-is is clean; the test no longer tells the two apart")
	}
	if b.Check == nil || len(b.Check.Stale) > 0 {
		t.Errorf("B's Check = %+v; want no stale", b.Check)
	}
	if slices.ContainsFunc(b.Findings, func(x books.Finding) bool { return x.Code == "stale" }) {
		t.Errorf("B's findings = %+v", b.Findings)
	}
	_, g, probs := f.snap().Goal("B")
	if len(probs) > 0 || !strings.Contains(tree.PlainText(g[start.ID].Doc), "Extra, reworded.") {
		t.Errorf("B's goal = %q, problems %+v", tree.PlainText(g[start.ID].Doc), probs)
	}
}

func TestTreeLandRemovedPageDropsNav(t *testing.T) {
	f := newTreeFixture(t)
	nw := newPage(t, "new.md", "# New\n\nFresh.\n", 100)
	f.sevenReq(nil, addPageEdit(nw))
	f.landTree("ACME-7")
	if nav := f.treeBook().Nav; len(nav) != 2 {
		t.Fatalf("nav = %+v", nav)
	}
	stored := f.treePage("new.md")
	f.treeReq("R", nil, []tree.Edit{{Op: tree.OpRemovePage, Page: stored.ID, Base: tree.PageHash(&stored)}})
	f.landTree("R")
	pgs, _ := f.books.TreePages(context.Background(), string(f.project.ID), "help")
	if len(pgs) != 1 || pgs[0].Path != "start.md" {
		t.Errorf("pages = %+v; want only start.md", pgs)
	}
	if nav := f.treeBook().Nav; len(nav) != 1 || nav[0].Page != f.treePage("start.md").ID {
		t.Errorf("nav = %+v; want the removed page's entry gone", nav)
	}
}

func TestTreeLandConvertedNavEdit(t *testing.T) {
	f := newTreeFixture(t)
	ctx, project := context.Background(), string(f.project.ID)
	start := f.treePage("start.md")
	nw, other := newPage(t, "new.md", "# New\n\nFresh.\n", 100), newPage(t, "other.md", "# Other\n\nMore.\n", 200)
	old := f.treeBook().Nav
	navEdit := tree.Edit{Op: tree.OpNav, Book: "help", Base: books.NavHash(old), Nav: []books.NavEntry{
		{Page: start.ID, Title: "Start"}, {Title: "Guides", Children: []books.NavEntry{{Page: nw.ID}}},
	}}
	f.sevenReq(nil, addPageEdit(nw), navEdit)
	if cs := f.snap().Changes("ACME-7"); !hasChange(cs, "nav", "nav of Help") {
		t.Errorf("changes = %+v; want the nav line", cs)
	}
	if rq := f.treeRequest("ACME-7"); slices.ContainsFunc(rq.Findings, func(x books.Finding) bool { return x.Code == "bad-edit" }) {
		t.Errorf("findings = %+v; want no bad-edit", rq.Findings)
	}
	// C changes the nav too, written over the old nav, after ACME-7.
	f.treeReq("C", []string{"ACME-7"}, []tree.Edit{{Op: tree.OpNav, Book: "help", Base: books.NavHash(old), Nav: []books.NavEntry{{Page: start.ID, Title: "Begin"}}}})
	// D only adds a page.
	f.treeReq("D", nil, []tree.Edit{addPageEdit(other)})
	f.rq.recheck(ctx, f.project)

	f.landTree("ACME-7")
	if got := f.treeBook().Nav; books.NavHash(got) != books.NavHash(navEdit.Nav) {
		t.Fatalf("nav = %+v; want the nav edit's", got)
	}
	c := f.treeRequest("C")
	if c.Check == nil || c.Check.Ready || len(c.Check.Stale) == 0 {
		t.Fatalf("C's Check = %+v; want stale on the nav", c.Check)
	}
	if say := f.landTree("C"); !strings.Contains(say, "didn't apply request C") || !strings.Contains(say, "stale") || f.treeRequest("C").State == books.Applied {
		t.Errorf("landing C said %q, state %s", say, f.treeRequest("C").State)
	}
	if _, err := f.rq.TreeEdit(ctx, f.project, f.alicePerson(), "C", f.treeRequest("C").Version, TreeEditBody{Ops: []TreeOp{{Op: "drop", Book: "help"}}}); err != nil {
		t.Fatal(err)
	}
	if c := f.treeRequest("C"); c.Check == nil || !c.Check.Ready {
		t.Errorf("C after the drop: %+v", c.Check)
	}

	d := f.treeRequest("D")
	if d.Check == nil || !d.Check.Ready {
		t.Fatalf("D's Check = %+v; want ready", d.Check)
	}
	if say := f.landTree("D"); !strings.Contains(say, "Jam applied request D") {
		t.Fatalf("landing D said %q", say)
	}
	nav := f.treeBook().Nav
	if len(nav) != 3 || nav[2].Page != other.ID || nav[1].Children[0].Page != nw.ID {
		t.Errorf("nav = %+v; want other.md appended after Guides, New once", nav)
	}
	_ = project
}

func TestTreeLandKeepsStandingOpen(t *testing.T) {
	f := newTreeFixtureWith(t, books.TreeRequest{ID: "ACME-7", Unit: "", Title: "Fixes", Changelog: "Fixes", Standing: true, State: books.Approved, Version: 1, Base: 1, Author: "user:ada"})
	ctx, project := context.Background(), string(f.project.ID)
	// the switch stores the request with the unit it was made for
	if rq := f.treeRequest("ACME-7"); !rq.Standing {
		t.Fatalf("request = %+v", rq)
	}
	for i, words := range []string{"Log in first.", "Log in at once."} {
		rev := f.revision()
		rq := f.treeRequest("ACME-7")
		edits := f.reword(2, words)
		if _, err := f.books.UpdateTreeRequest(ctx, project, "ACME-7", rq.Version, func(e *books.TreeRequest) error { e.Edits, e.Base = edits, rev; return nil }); err != nil {
			t.Fatal(err)
		}
		f.rq.recheck(ctx, f.project)
		before := f.treeRequest("ACME-7").Version
		if say := f.rq.applyDoneTree(ctx, f.project, "ACME-7", true); !strings.Contains(say, "Jam applied request ACME-7") {
			t.Fatalf("round %d: said %q", i, say)
		}
		got := f.treeRequest("ACME-7")
		if !strings.Contains(f.treeText("start.md"), words) || got.State != books.Approved || len(got.Edits) != 0 || got.Base != f.revision() || got.Version <= before {
			t.Errorf("round %d: text %q, request %+v", i, f.treeText("start.md"), got)
		}
	}
}

func TestTreeLandMovePageKeepsLinksLabelDistrict(t *testing.T) {
	f := newTreeFixture(t)
	ctx, project := context.Background(), string(f.project.ID)
	start := f.treePage("start.md")
	// other.md links to start by id; it is put in the books through a request of its own.
	other := newPage(t, "other.md", "# Other\n\nSee [the start](start.md).\n", 100)
	other.Doc = &tree.Node{Type: tree.TypeDoc, Content: []*tree.Node{
		{Type: tree.TypeHeading, Attrs: map[string]any{"id": "n101", "level": float64(1)}, Content: []*tree.Node{tree.Text("Other")}},
		{Type: tree.TypeParagraph, Attrs: map[string]any{"id": "n102"}, Content: []*tree.Node{
			tree.Text("See "), {Type: tree.TypeText, Text: "the start", Marks: []tree.Mark{{Type: tree.MarkLink, Attrs: map[string]any{"href": "page:" + start.ID}}}},
		}},
	}}
	f.treeReq("SETUP", nil, []tree.Edit{addPageEdit(other)})
	f.landTree("SETUP")
	yml := "title: App\ndistricts:\n  - {id: h, name: H, at: [0, 0], size: [1, 1], pages: [" + start.ID + ", " + f.treePage("other.md").ID + "]}\n"
	if _, err := f.books.SetMap(ctx, project, []byte(yml), 0); err != nil {
		t.Fatal(err)
	}

	f.sevenReq(nil, tree.Edit{Op: tree.OpMovePage, Page: start.ID, Book: "help", Path: "guides/start.md"})
	f.landTree("ACME-7")

	got := decodeOK[TreePageText](t, treeGet(t, treeReader(f), project, "/pages/help/other.md"))
	if !strings.Contains(got.Text, "(guides/start.md)") {
		t.Errorf("other.md = %q; want a link to guides/start.md", got.Text)
	}
	moved := f.treePage("guides/start.md")
	if moved.ID != start.ID || moved.Label != "help/start" {
		t.Errorf("moved page = %+v; want the same id and label help/start", moved)
	}
	fs, err := f.books.TreeFindings(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range fs {
		if x.Code == "map-uncovered-page" {
			t.Errorf("finding %+v: the district no longer covers a page", x)
		}
	}
	// The status card's Pages and LinkMap's follow in Tasks 16 and 18, on this fixture.
}

func TestTreeApplyApproverOnly(t *testing.T) {
	f := newTreeFixture(t)
	f.sevenReq(nil, f.reword(2, "Log in first.")...)
	ctx := context.Background()
	if _, err := f.rq.TreeApply(ctx, f.project, SessionWriter(f.ticket), "ACME-7"); refusalStatus(err) != http.StatusForbidden {
		t.Errorf("the implementer's apply: %v; want 403", err)
	}
	f.setTreeState("ACME-7", books.Proposed)
	if _, err := f.rq.TreeApply(ctx, f.project, f.alicePerson(), "ACME-7"); refusalStatus(err) != http.StatusConflict {
		t.Errorf("a proposed request: %v; want 409", err)
	}
	f.setTreeState("ACME-7", books.Approved)
	f.rq.recheck(ctx, f.project)
	got, err := f.rq.TreeApply(ctx, f.project, f.alicePerson(), "ACME-7")
	if err != nil || got.State != books.Applied || !strings.Contains(f.treeText("start.md"), "Log in first.") {
		t.Fatalf("apply = %+v, %v", got, err)
	}
	if !f.posted("applied request ACME-7") {
		t.Errorf("work log = %+v", f.log())
	}
}

func TestTreeApproveLandsDoneUnit(t *testing.T) {
	f := newTreeFixture(t)
	f.sevenReq(nil, f.reword(2, "Log in first.")...)
	f.setTreeState("ACME-7", books.Proposed)
	f.rq.recheck(context.Background(), f.project)
	f.unitDone()
	got, err := f.approveSeven()
	if err != nil || got.State != books.Applied {
		t.Fatalf("approve = %+v, %v; want applied at once", got, err)
	}
	if !strings.Contains(f.treeText("start.md"), "Log in first.") || !f.posted("Jam applied request ACME-7") {
		t.Errorf("text %q, work log %+v", f.treeText("start.md"), f.log())
	}
}

func TestTreeLandRebasesNavEdit(t *testing.T) {
	f := newTreeFixture(t)
	start := f.treePage("start.md")
	nw := newPage(t, "new.md", "# New\n\nFresh.\n", 100)
	old := f.treeBook().Nav
	f.sevenReq(nil, addPageEdit(nw))
	f.treeReq("Q", nil, []tree.Edit{{Op: tree.OpNav, Book: "help", Base: books.NavHash(old), Nav: []books.NavEntry{{Page: start.ID, Title: "Begin"}}}})
	f.landTree("ACME-7")
	want := []books.NavEntry{{Page: start.ID, Title: "Begin"}, {Page: nw.ID}}
	q := f.treeRequest("Q")
	_, nav := splitNav(q.Edits)
	if len(nav) != 1 || books.NavHash(nav[0].Nav) != books.NavHash(want) || nav[0].Base != books.NavHash(f.treeBook().Nav) {
		t.Errorf("Q's nav edit = %+v; want %+v over the new nav", nav, want)
	}
	if q.Check == nil || !q.Check.Ready {
		t.Errorf("Q's Check = %+v; want ready", q.Check)
	}
}

func TestTreeLandKeepsNavIDs(t *testing.T) {
	f := newTreeFixture(t)
	ctx, project := context.Background(), string(f.project.ID)
	// The fixture's nav predates entry ids: the start pass gives them.
	if n, err := giveNavIDs(ctx, f.books, project); err != nil || n != 1 {
		t.Fatalf("giveNavIDs = %d, %v; want 1 book", n, err)
	}
	if n, err := giveNavIDs(ctx, f.books, project); err != nil || n != 0 {
		t.Fatalf("giveNavIDs again = %d, %v; want nothing to do", n, err)
	}
	startID := f.treeBook().Nav[0].ID
	if startID == "" {
		t.Fatalf("nav = %+v; want an id", f.treeBook().Nav)
	}
	start := f.treePage("start.md")
	nw, other := newPage(t, "new.md", "# New\n\nFresh.\n", 100), newPage(t, "other.md", "# Other\n\nMore.\n", 200)

	// A nav edit keeps the ids it's given and gives the rest fresh ones.
	f.sevenReq(nil, addPageEdit(nw))
	nav := []books.NavEntry{{ID: startID, Page: start.ID, Title: "Start"}, {Title: "Guides", Children: []books.NavEntry{{Page: nw.ID}}}}
	if _, err := f.rq.TreeEdit(ctx, f.project, f.alicePerson(), "ACME-7", f.treeRequest("ACME-7").Version,
		TreeEditBody{Edits: []tree.Edit{{Op: tree.OpNav, Book: "help", Nav: nav}}}); err != nil {
		t.Fatal(err)
	}
	_, navEdits := splitNav(f.treeRequest("ACME-7").Edits)
	if len(navEdits) != 1 {
		t.Fatalf("edits = %+v; want one nav edit", f.treeRequest("ACME-7").Edits)
	}
	edited := navEdits[0].Nav
	guides, newID := edited[1].ID, edited[1].Children[0].ID
	if edited[0].ID != startID || guides == "" || newID == "" || guides == newID || guides == startID {
		t.Fatalf("the nav edit's ids = %+v; want %s kept and fresh ids for the rest", edited, startID)
	}

	// Landing it keeps them.
	f.landTree("ACME-7")
	got := f.treeBook().Nav
	if !sameNav(got, edited) {
		t.Fatalf("nav after landing = %+v; want the nav edit's %+v, ids and all", got, edited)
	}

	// A nav edit written with no ids (as converted ones are) takes the
	// book's ids at landing, and a page the landing appends gets a fresh one.
	f.treeReq("C", nil, []tree.Edit{addPageEdit(other), {Op: tree.OpNav, Book: "help", Base: books.NavHash(got),
		Nav: []books.NavEntry{{Title: "Guides", Children: []books.NavEntry{{Page: nw.ID}, {Page: start.ID, Title: "Start"}}}}}})
	if say := f.landTree("C"); !strings.Contains(say, "Jam applied request C") {
		t.Fatalf("landing C said %q", say)
	}
	got = f.treeBook().Nav
	if len(got) != 2 || got[0].ID != guides || got[0].Children[0].ID != newID || got[0].Children[1].ID != startID || got[1].Page != other.ID {
		t.Fatalf("nav after C = %+v; want Guides %s holding New %s and Start %s, then Other", got, guides, newID, startID)
	}
	if id := got[1].ID; id == "" || id == guides || id == newID || id == startID {
		t.Errorf("Other's entry id = %q; want a fresh one", id)
	}
}
