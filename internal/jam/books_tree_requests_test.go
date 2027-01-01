package jam

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/intercom"
)

// okTree is ok for a tree project's answer.
func (f *reqFixture) okTree(inst Instance, rest, body string) TreeRequestRead {
	f.t.Helper()
	rec := f.do(inst, rest, body)
	if rec.Code != http.StatusOK {
		f.t.Fatalf("POST %s = %d %s", rest, rec.Code, rec.Body)
	}
	var out TreeRequestRead
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		f.t.Fatal(err)
	}
	return out
}

// landDirect lands request id straight through the store: it approves it,
// applies its node edits to the as-is pages and stores the changed pages.
// It rebases nothing, so the other open requests keep their old base.
func (f *reqFixture) landDirect(id string) {
	f.t.Helper()
	ctx, project := context.Background(), string(f.project.ID)
	for f.treeRequest(id).State != books.Approved {
		next := books.Proposed
		if f.treeRequest(id).State == books.Proposed {
			next = books.Approved
		}
		if _, err := f.books.SetTreeRequestState(ctx, project, id, next); err != nil {
			f.t.Fatal(err)
		}
	}
	var snap TreeSnap
	if err := f.books.ViewTree(ctx, project, func(r books.TreeReader) (err error) { snap, err = ReadTree(ctx, r, project); return err }); err != nil {
		f.t.Fatal(err)
	}
	nodes, _ := splitNav(f.treeRequest(id).Edits)
	goal, probs := tree.Apply(snap.AsIs, nodes)
	if len(probs) > 0 {
		f.t.Fatalf("landing %s: %+v", id, probs)
	}
	var changed []tree.Page
	for pid, p := range goal {
		if tree.PageHash(p) != tree.PageHash(snap.AsIs[pid]) {
			changed = append(changed, *p)
		}
	}
	if _, err := f.books.ApplyTree(ctx, project, id, changed, nil, nil); err != nil {
		f.t.Fatal(err)
	}
	f.rq.recheck(ctx, f.project)
}

func hasChange(cs []tree.Change, kind, text string) bool {
	return slices.ContainsFunc(cs, func(c tree.Change) bool { return c.Kind == kind && strings.Contains(c.Line, text) })
}

func idPara(id, text string) *tree.Node {
	return &tree.Node{Type: tree.TypeParagraph, Attrs: map[string]any{"id": id}, Content: []*tree.Node{tree.Text(text)}}
}

func TestTreeCreateEditPropose(t *testing.T) {
	f := newTreeFixture(t)
	got := f.okTree(f.ticket, "/requests", `{"unit":"ACME-7","title":"Seven","changelog":"Says hi"}`)
	if got.ID != "ACME-7" || got.Lifecycle != books.Draft || got.Version != 1 || len(got.Changes) != 0 || got.Changes == nil {
		t.Fatalf("create = %+v", got)
	}
	got = f.okTree(f.ticket, "/requests/ACME-7/edit", `{"version":1,"ops":[{"op":"change","page":"p1","find":"Sign in","text":"Log in"}]}`)
	if got.Version != 2 || len(got.Changes) != 1 || got.Changes[0].Kind != "changed" || got.Base != 1 {
		t.Fatalf("edit = %+v", got)
	}
	if got := f.okTree(f.ticket, "/requests/ACME-7/propose", ""); got.Lifecycle != books.Proposed {
		t.Fatalf("propose = %+v", got)
	}
	u, _ := f.units.Unit(f.unit.ID)
	if !isMember(f.store, u.Log, f.reviewer) {
		t.Fatal("the reviewer wasn't called in")
	}
	asked := slices.ContainsFunc(f.log(), func(m intercom.Squawk) bool {
		return strings.Contains(m.Body, "request_read(ACME-7)") && strings.Contains(m.Body, "specs: [ACME-7]") && slices.Contains(intercom.Mentions(m), f.reviewer)
	})
	if !asked || !f.posted("proposed request ACME-7") {
		t.Errorf("work log = %+v", f.log())
	}
	f.refused(f.ticket, "/requests/ACME-7/propose", "", http.StatusConflict)
}

func TestTreeEditDirectEdits(t *testing.T) {
	f := newTreeFixture(t)
	f.create()
	start := f.treePage(treeStartID)
	sign := f.nodeOf(treeStartID, "Sign in first.")
	body, _ := json.Marshal(map[string]any{"version": 1, "edits": []tree.Edit{{Op: tree.OpDelete, Page: start.ID, Node: sign}}})
	got := f.okTree(f.ticket, "/requests/ACME-7/edit", string(body))
	if len(got.Changes) != 1 || got.Changes[0].Kind != "removed" {
		t.Fatalf("delete = %+v", got.Changes)
	}
	data := base64.StdEncoding.EncodeToString([]byte("png"))
	body, _ = json.Marshal(map[string]any{"version": 2, "edits": []tree.Edit{{Op: tree.OpAddFile, Path: "help/images/x.png", Data: data}}})
	f.okTree(f.ticket, "/requests/ACME-7/edit", string(body))
	hasFile := func() bool {
		return slices.ContainsFunc(f.treeRequest("ACME-7").Edits, func(e tree.Edit) bool {
			return e.Op == tree.OpAddFile && e.Path == "help/images/x.png" && e.Data == data
		})
	}
	if !hasFile() {
		t.Fatalf("stored edits = %+v; want the add-file", f.treeRequest("ACME-7").Edits)
	}
	// A pages save keeps it.
	body, _ = json.Marshal(map[string]any{"version": 3, "pages": []tree.Page{start}})
	f.okTree(f.ticket, "/requests/ACME-7/edit", string(body))
	if !hasFile() {
		t.Errorf("stored edits after a pages save = %+v; want the add-file kept", f.treeRequest("ACME-7").Edits)
	}
}

func TestTreeEditPageDroppedTag(t *testing.T) {
	f := newTreeFixture(t)
	f.create()
	h, hello := f.nodeOf(treeStartID, "Start"), f.nodeOf(treeStartID, "Hello.")
	text := "# Start {#" + h + "}\n\nHello. {#" + hello + "}\n\nSign in first.\n"
	body, _ := json.Marshal(map[string]any{"version": 1, "ops": []map[string]any{{"op": "page", "page": treeStartID, "text": text}}})
	got := f.okTree(f.ticket, "/requests/ACME-7/edit", string(body))
	if len(got.Changes) != 2 || !hasChange(got.Changes, "removed", "Sign in first.") || !hasChange(got.Changes, "added", "Sign in first.") {
		t.Errorf("changes = %+v; want one removed and one added line for the text", got.Changes)
	}
}

func TestTreeEditStaleVersion(t *testing.T) {
	f := newTreeFixture(t)
	f.create()
	f.okTree(f.ticket, "/requests/ACME-7/edit", `{"version":1,"ops":[{"op":"fields","title":"Eight"}]}`)
	r := f.refused(f.ticket, "/requests/ACME-7/edit", `{"version":1,"ops":[{"op":"fields","title":"Nine"}]}`, http.StatusConflict)
	if r.Version != 2 {
		t.Errorf("refusal = %+v; want version 2", r)
	}
	f.refused(f.ticket, "/requests/ACME-7/edit", `{"version":2}`, http.StatusBadRequest)
}

// A stale nav edit's finding names its book, by its folder, for the app's
// Drop this change.
func TestTreeEditRefusedOnStaleNav(t *testing.T) {
	f := newTreeFixture(t)
	start := f.treePage(treeStartID)
	f.treeReq("A", nil, []tree.Edit{{Op: tree.OpNav, Book: "help", Base: "0000000000000000", Nav: []books.NavEntry{{Page: start.ID, Title: "First"}}}})
	version := f.treeRequest("A").Version
	r := f.refused(f.ticket, "/requests/A/edit", `{"version":`+itoa(version)+`,"ops":[{"op":"fields","title":"Eight"}]}`, http.StatusConflict)
	if !slices.ContainsFunc(r.Findings, func(x books.Finding) bool { return x.Code == "stale" && x.Book == "help" }) {
		t.Errorf("refusal = %+v; want a stale finding naming the book help", r)
	}
}

func TestTreeEditRefusedOnStale(t *testing.T) {
	f := newTreeFixture(t)
	reword := func(text string) []tree.Edit {
		return f.treeEdits(treeStartID, func(d *tree.Node) { d.Content[1].Content = []*tree.Node{tree.Text(text)} })
	}
	f.treeReq("A", nil, reword("Hello there."))
	f.treeReq("B", nil, reword("Hello again."))
	f.landDirect("B")
	hello := f.nodeOf(treeStartID, "Hello again.")
	version := f.treeRequest("A").Version
	r := f.refused(f.ticket, "/requests/A/edit", `{"version":`+itoa(version)+`,"ops":[{"op":"insert","page":"p1","find":"Sign in first.","text":"Extra.\n"}]}`, http.StatusConflict)
	if !strings.Contains(r.Error, hello) || !slices.ContainsFunc(r.Findings, func(x books.Finding) bool { return x.Code == "stale" }) {
		t.Errorf("refusal = %+v; want it to name %s with a stale finding", r, hello)
	}
	if f.treeRequest("A").Version != version {
		t.Error("a refused edit stored something")
	}
	got := f.okTree(f.ticket, "/requests/A/edit", `{"version":`+itoa(version)+`,"ops":[{"op":"drop","node":"`+hello+`"}]}`)
	if hasChange(got.Changes, "changed", "Hello") || len(got.Changes) != 0 {
		t.Errorf("changes after the drop = %+v", got.Changes)
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestTreeEditApprovedGoesBackToProposed(t *testing.T) {
	f := newTreeFixture(t)
	ctx, project := context.Background(), string(f.project.ID)
	f.create()
	for _, s := range []books.State{books.Proposed, books.Approved} {
		if _, err := f.books.SetTreeRequestState(ctx, project, "ACME-7", s); err != nil {
			t.Fatal(err)
		}
	}
	got := f.okTree(f.ticket, "/requests/ACME-7/edit", `{"version":1,"ops":[{"op":"change","page":"p1","find":"Hello.","text":"Hi."}]}`)
	if got.Lifecycle != books.Proposed || !f.posted("so it's proposed again") {
		t.Errorf("edit = %+v; log %+v", got, f.log())
	}
}

func TestTreeBuildingTakesOnlyDrop(t *testing.T) {
	f := newTreeFixture(t)
	ctx, project := context.Background(), string(f.project.ID)
	f.create()
	f.okTree(f.ticket, "/requests/ACME-7/edit", `{"version":1,"ops":[{"op":"change","page":"p1","find":"Sign in","text":"Log in"}]}`)
	for _, s := range []books.State{books.Proposed, books.Approved, books.Building} {
		if _, err := f.books.SetTreeRequestState(ctx, project, "ACME-7", s); err != nil {
			t.Fatal(err)
		}
	}
	r := f.refused(f.ticket, "/requests/ACME-7/edit", `{"version":2,"ops":[{"op":"change","page":"p1","find":"Hello.","text":"Hi."}]}`, http.StatusConflict)
	if !strings.Contains(r.Error, "takes only drop") {
		t.Errorf("refusal = %q", r.Error)
	}
	f.refused(f.ticket, "/requests/ACME-7/edit", `{"version":2,"edits":[{"op":"nav","book":"help"}]}`, http.StatusConflict)
	sign := f.nodeOf(treeStartID, "Sign in first.")
	got := f.okTree(f.ticket, "/requests/ACME-7/edit", `{"version":2,"ops":[{"op":"drop","node":"`+sign+`"}]}`)
	if got.Lifecycle != books.Building || len(got.Changes) != 0 {
		t.Errorf("drop = %+v", got)
	}
}

func TestTreeSpecEditFirstEdit(t *testing.T) {
	f := newTreeFixture(t)
	// A refused first edit makes nothing.
	f.refused(f.ticket, "/specs/ACME-7/edit", `{"version":0,"ops":[{"op":"fields","title":"Seven"},{"op":"change","page":"p1","find":"l","text":"L"}]}`, http.StatusUnprocessableEntity)
	if _, err := f.books.TreeRequest(context.Background(), string(f.project.ID), "ACME-7"); !errors.Is(err, books.ErrNotFound) {
		t.Fatalf("TreeRequest after a refused first edit = %v; want ErrNotFound", err)
	}
	got := f.okTree(f.ticket, "/specs/ACME-7/edit", `{"version":0,"ops":[{"op":"fields","title":"Seven"},{"op":"change","page":"p1","find":"Hello.","text":"Hi."}]}`)
	if got.ID != "ACME-7" || got.Version != 2 || got.Title != "Seven" || len(got.Changes) != 1 {
		t.Fatalf("first edit = %+v", got)
	}
	if rq := f.treeRequest("ACME-7"); rq.Unit != string(f.unit.ID) {
		t.Errorf("unit = %q", rq.Unit)
	}
	if got := f.okTree(f.ticket, "/specs/ACME-7/edit", `{"version":2,"ops":[{"op":"fields","changelog":"Hi"}]}`); got.Version != 3 {
		t.Errorf("second edit = %+v", got)
	}
	if got := f.okTree(f.ticket, "/specs/ACME-7/propose", ""); got.Lifecycle != books.Proposed {
		t.Errorf("spec_propose = %+v", got)
	}
}

func TestTreeRemoveRefusedWhileAfter(t *testing.T) {
	f := newTreeFixture(t)
	ctx := context.Background()
	f.treeReq("A", nil, nil)
	f.treeReq("B", []string{"A"}, nil)
	if _, err := f.rq.TreeRemove(ctx, f.project, f.alicePerson(), "A"); !refusedWith(err, http.StatusConflict) {
		t.Fatalf("removing A while B is after it = %v; want 409", err)
	}
	if rq, err := f.rq.TreeRemove(ctx, f.project, f.alicePerson(), "B"); err != nil || rq.State != books.Removed {
		t.Fatalf("removing B = %+v, %v", rq, err)
	}
	if rq, err := f.rq.TreeRemove(ctx, f.project, f.alicePerson(), "A"); err != nil || rq.State != books.Removed {
		t.Fatalf("removing A = %+v, %v", rq, err)
	}
}

func TestTreeEditRebasesDependents(t *testing.T) {
	f := newTreeFixture(t)
	ctx, project := context.Background(), string(f.project.ID)
	f.treeReq("A", nil, f.treeEdits(treeStartID, func(d *tree.Node) { d.Content = append(d.Content, idPara("n90", "Inserted.")) }))
	var snap TreeSnap
	if err := f.books.ViewTree(ctx, project, func(r books.TreeReader) (err error) { snap, err = ReadTree(ctx, r, project); return err }); err != nil {
		t.Fatal(err)
	}
	base, _ := snap.Base("A")
	_ = base
	withA, _ := tree.Apply(snap.AsIs, f.treeRequest("A").Edits)
	goal, _ := tree.Apply(withA, nil)
	start := f.treePage(treeStartID)
	last := goal[start.ID].Doc
	last.Content[len(last.Content)-1].Content = []*tree.Node{tree.Text("Inserted, reworded.")}
	f.treeReq("B", []string{"A"}, tree.Diff(withA, goal))
	before := f.treeRequest("B")

	f.okTree(f.ticket, "/requests/A/edit", `{"version":1,"ops":[{"op":"change","page":"p1","find":"Hello.","text":"Hi."}]}`)
	after := f.treeRequest("B")
	if after.Version != before.Version+1 || len(after.Edits) == 0 {
		t.Fatalf("B = %+v, before %+v; want its version moved on", after, before)
	}
	if err := f.books.ViewTree(ctx, project, func(r books.TreeReader) (err error) { snap, err = ReadTree(ctx, r, project); return err }); err != nil {
		t.Fatal(err)
	}
	if _, _, probs := snap.Goal("B"); len(probs) > 0 {
		t.Errorf("B's edits no longer apply: %+v", probs)
	}
}

func TestTreeEditKeepsNavEdit(t *testing.T) {
	f := newTreeFixture(t)
	start := f.treePage(treeStartID)
	nav := tree.Edit{Op: tree.OpNav, Book: "help", Nav: []books.NavEntry{{Page: start.ID, Title: "Begin"}},
		Base: books.NavHash([]books.NavEntry{{Page: start.ID, Title: "Start"}})}
	f.treeReq("A", nil, append(f.treeEdits(treeStartID, func(d *tree.Node) { d.Content[1].Content = []*tree.Node{tree.Text("Hello there.")} }), nav))
	hasNav := func() bool {
		return slices.ContainsFunc(f.treeRequest("A").Edits, func(e tree.Edit) bool { return e.Op == tree.OpNav && e.Book == "help" })
	}
	got := f.okTree(f.ticket, "/requests/A/edit", `{"version":1,"ops":[{"op":"change","page":"p1","find":"Sign in","text":"Log in"}]}`)
	if !hasNav() || got.Changes[len(got.Changes)-1].Kind != "nav" {
		t.Fatalf("after a change op: edits %+v, changes %+v", f.treeRequest("A").Edits, got.Changes)
	}
	cur := f.treePage(treeStartID)
	body, _ := json.Marshal(map[string]any{"version": 2, "pages": []tree.Page{cur}})
	got = f.okTree(f.ticket, "/requests/A/edit", string(body))
	if !hasNav() || got.Changes[len(got.Changes)-1].Kind != "nav" {
		t.Fatalf("after a pages save: edits %+v, changes %+v", f.treeRequest("A").Edits, got.Changes)
	}
	f.okTree(f.ticket, "/requests/A/edit", `{"version":3,"ops":[{"op":"drop","book":"help"}]}`)
	if hasNav() {
		t.Error("drop book kept the nav edit")
	}
}

func TestTreeRoutesRefuseMarksOps(t *testing.T) {
	f := newTreeFixture(t)
	f.create()
	r := f.refused(f.ticket, "/requests/ACME-7/edit", `{"version":1,"ops":[{"op":"change","in":"B","page":"p1","find":"Hello.","text":"Hi."}]}`, http.StatusUnprocessableEntity)
	if !strings.Contains(r.Error, "in isn't used") {
		t.Errorf("refusal = %q; want it to name in", r.Error)
	}
}

func TestTreeWritesNeedWriters(t *testing.T) {
	f := newTreeFixture(t)
	outsider := Instance{ActorID: string(ident.New(ident.Session)), Project: "acme", Role: "nobody", Name: "outsider", Phase: PhaseLive}
	for _, c := range []struct{ rest, body string }{
		{"/requests", `{"unit":"ACME-7","title":"Seven","changelog":"x"}`},
		{"/requests/ACME-7/edit", `{"version":1,"ops":[{"op":"fields","title":"x"}]}`},
		{"/requests/ACME-7/edit", `{"version":1,"edits":[{"op":"nav","book":"help"}]}`},
		{"/requests/ACME-7/edit", `{"version":1,"pages":[{"id":"p1"}]}`},
		{"/requests/ACME-7/propose", ""},
		{"/requests/ACME-7/remove", ""},
		{"/specs/ACME-7/edit", `{"version":0,"ops":[{"op":"fields","title":"x"}]}`},
		{"/specs/ACME-7/remove", ""},
	} {
		r := f.refused(outsider, c.rest, c.body, http.StatusForbidden)
		if !strings.Contains(r.Error, "books.writers") {
			t.Errorf("%s: refusal = %q; want it to name books.writers", c.rest, r.Error)
		}
	}
	if _, err := f.books.TreeRequest(context.Background(), string(f.project.ID), "ACME-7"); !errors.Is(err, books.ErrNotFound) {
		t.Errorf("a refused write stored a request: %v", err)
	}
}

// authorTold is ACME-7's work log's entry with body, and whether it has one.
func (f *reqFixture) authorTold(body string) (intercom.Squawk, bool) {
	i := slices.IndexFunc(f.log(), func(m intercom.Squawk) bool { return m.Body == body })
	if i < 0 {
		return intercom.Squawk{}, false
	}
	return f.log()[i], true
}

// otherWrites makes ACME-7 as f.other, a running session on no unit, and
// proposes it.
func (f *reqFixture) otherWrites() {
	f.t.Helper()
	ctx := context.Background()
	if err := f.store.PutInstance(f.other); err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.rq.TreeCreate(ctx, f.project, SessionWriter(f.other), "ACME-7", "Seven", "Says hi"); err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.rq.TreePropose(ctx, f.project, SessionWriter(f.other), "ACME-7"); err != nil {
		f.t.Fatal(err)
	}
	f.rq.recheck(ctx, f.project)
}

func TestTreeApproveWakesSessionAuthor(t *testing.T) {
	f := newTreeFixture(t)
	f.otherWrites()
	if _, err := f.approveSeven(); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("Request ACME-7 is approved at version %d: plan its build.", f.treeRequest("ACME-7").Version)
	m, ok := f.authorTold(want)
	if !ok || !slices.Equal(intercom.Mentions(m), []ident.ID{ident.ID(f.other.ActorID)}) {
		t.Fatalf("work log = %+v; want %q naming the author", f.log(), want)
	}
	u, _ := f.units.Unit(f.unit.ID)
	if !isMember(f.store, u.Log, ident.ID(f.other.ActorID)) {
		t.Error("the author wasn't called in")
	}
}

func TestTreeRemoveByAnotherWakesSessionAuthor(t *testing.T) {
	f := newTreeFixture(t)
	f.otherWrites()
	if _, err := f.rq.TreeRemove(context.Background(), f.project, f.alicePerson(), "ACME-7"); err != nil {
		t.Fatal(err)
	}
	m, ok := f.authorTold("Request ACME-7 was removed by user:" + f.alice.Name + ": its edits are gone.")
	if !ok || !slices.Equal(intercom.Mentions(m), []ident.ID{ident.ID(f.other.ActorID)}) {
		t.Fatalf("work log = %+v; want the removal naming the author", f.log())
	}
}

func TestTreeRemoveByAuthorWakesNoOne(t *testing.T) {
	f := newTreeFixture(t)
	f.create()
	if _, err := f.rq.TreeRemove(context.Background(), f.project, SessionWriter(f.ticket), "ACME-7"); err != nil {
		t.Fatal(err)
	}
	for _, m := range f.log() {
		if strings.Contains(m.Body, "was removed by") || len(intercom.Mentions(m)) > 0 {
			t.Errorf("work log has %+v; want no word to the author", m)
		}
	}
}

func TestTreeApproveEndedAuthorNotCalledIn(t *testing.T) {
	f := newTreeFixture(t)
	f.otherWrites()
	f.other.Phase = PhaseGone
	if err := f.store.PutInstance(f.other); err != nil {
		t.Fatal(err)
	}
	if _, err := f.approveSeven(); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("Request ACME-7 is approved at version %d: plan its build.", f.treeRequest("ACME-7").Version)
	m, ok := f.authorTold(want)
	if !ok || len(intercom.Mentions(m)) > 0 {
		t.Fatalf("work log = %+v; want %q naming no one", f.log(), want)
	}
	u, _ := f.units.Unit(f.unit.ID)
	if isMember(f.store, u.Log, ident.ID(f.other.ActorID)) {
		t.Error("the ended author was called in")
	}
}

// A running session with the author's label in another project is not the
// author (runningSession's SameProject): it is neither named nor called in.
func TestTreeApproveAuthorLabelInOtherProjectNotWoken(t *testing.T) {
	f := newTreeFixture(t)
	f.otherWrites()
	f.other.Phase = PhaseGone
	if err := f.store.PutInstance(f.other); err != nil {
		t.Fatal(err)
	}
	if err := f.store.CreateProject("beta"); err != nil {
		t.Fatal(err)
	}
	twin := Instance{ActorID: string(ident.New(ident.Session)), Project: "beta", Role: "impl", Name: f.other.Name, Phase: PhaseLive}
	if err := f.store.PutInstance(twin); err != nil {
		t.Fatal(err)
	}
	if _, err := f.approveSeven(); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("Request ACME-7 is approved at version %d: plan its build.", f.treeRequest("ACME-7").Version)
	m, ok := f.authorTold(want)
	if !ok || len(intercom.Mentions(m)) > 0 {
		t.Fatalf("work log = %+v; want %q naming no one", f.log(), want)
	}
	u, _ := f.units.Unit(f.unit.ID)
	if isMember(f.store, u.Log, ident.ID(twin.ActorID)) {
		t.Error("the other project's session was called in")
	}
}

func TestTreeApproveTellsPersonAuthor(t *testing.T) {
	f := newTreeFixture(t)
	ctx := context.Background()
	if _, err := f.rq.TreeCreate(ctx, f.project, f.alicePerson(), "ACME-7", "Seven", "Says hi"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.rq.TreePropose(ctx, f.project, f.alicePerson(), "ACME-7"); err != nil {
		t.Fatal(err)
	}
	f.rq.recheck(ctx, f.project)
	if _, err := f.approveSeven(); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("Request ACME-7 is approved at version %d: plan its build.", f.treeRequest("ACME-7").Version)
	m, ok := f.authorTold(want)
	if !ok || len(intercom.Mentions(m)) > 0 {
		t.Fatalf("work log = %+v; want %q naming no one", f.log(), want)
	}
}
