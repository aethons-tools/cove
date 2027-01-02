package userui

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/books/tree"
	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// treeBooksEnv is fixture() with proj's books switched to the block model:
// book help holds a page start.md (listed in its nav, after an outside link)
// and an image img/shot.png, and the open request COV-9 rewords a line of
// the page and adds img/new.png.
func treeBooksEnv(t *testing.T) (*env, jam.Participant, http.Handler, tree.Page) {
	t.Helper()
	return treeEnvWith(t, nil)
}

// treeEnvWith is treeBooksEnv with the open requests build makes of the page
// start, in place of COV-9; nil build keeps COV-9.
func treeEnvWith(t *testing.T, build func(start tree.Page) []books.TreeRequest) (*env, jam.Participant, http.Handler, tree.Page) {
	t.Helper()
	e, p := fixture()
	st := books.NewMem(anchors.StripMarks)
	proj, _ := e.st.GetProject("proj")
	id := string(proj.ID)
	if _, err := st.Replace(context.Background(), id, books.Set{Commit: "c0"}); err != nil {
		t.Fatal(err)
	}
	pg, probs := tree.FromMarkdown("help", "# Start\n\nHello.\n\nSign in first.\n", &tree.Counter{}, nil)
	if pg == nil || len(probs) > 0 {
		t.Fatalf("FromMarkdown: %v", probs)
	}
	start := *pg
	// the goal: the last paragraph reworded
	var goal tree.Page
	raw, _ := json.Marshal(start)
	if err := json.Unmarshal(raw, &goal); err != nil {
		t.Fatal(err)
	}
	last := goal.Doc.Content[len(goal.Doc.Content)-1]
	last.Content[0].Text = "Sign in at once."
	edits := tree.Diff(tree.Pages{start.ID: &start}, tree.Pages{goal.ID: &goal})
	if len(edits) != 1 {
		t.Fatalf("diff = %+v", edits)
	}
	edits = append(edits, tree.Edit{Op: tree.OpAddFile, Path: "help/img/new.png", Data: base64.StdEncoding.EncodeToString([]byte("newpng"))})
	bk := []books.TreeBook{{Folder: "help", Name: "help", Title: "Help",
		Nav: []books.NavEntry{{URL: "https://example.com", Title: "Site"}, {Page: start.ID, Title: "Start"}}}}
	files := []books.File{{Path: "help/img/shot.png", Data: []byte{0x89, 'P', 'N', 'G'}},
		{Path: "help/img/map.svg", Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)},
		{Path: "help/proto/app.html", Data: []byte("<script>alert(1)</script>")}}
	reqs := []books.TreeRequest{{ID: "COV-9", Unit: "COV-9", Title: "Reword", Changelog: "x", Edits: edits, State: books.Draft, Version: 1, Base: 1, Author: "user:alice"}}
	if build != nil {
		reqs = build(start)
	}
	aliases := []books.PageAlias{{Folder: "help", Path: "start", Label: "help/start", Page: start.ID}}
	if err := st.SwitchToTree(context.Background(), id, bk, []tree.Page{start}, files, reqs, aliases); err != nil {
		t.Fatal(err)
	}
	e.Deps.Books, e.Deps.Trees = st, st
	return e, p, Handler(e.Deps, nil), start
}

func TestTreeBooksView(t *testing.T) {
	_, p, h, start := treeBooksEnv(t)
	v := decodeAs[TreeBooksView](t, booksGet(h, p, "proj/books"))
	if v.Model != "tree" || v.Project != "proj" {
		t.Fatalf("view = %+v", v)
	}
	if len(v.Books) != 1 || len(v.Books[0].Nav) != 2 || v.Books[0].Nav[1].Page != start.ID {
		t.Fatalf("books = %+v", v.Books)
	}
	if n := v.Books[0].Nav[0]; n.URL != "https://example.com" || n.Title != "Site" || n.Page != "" {
		t.Errorf("url entry = %+v", n)
	}
	want := TreePageEntry{ID: start.ID, Book: "help", Title: "Start"}
	if len(v.Pages) != 1 || v.Pages[0] != want {
		t.Errorf("pages = %+v; want %+v", v.Pages, want)
	}
	if len(v.Requests) != 1 || v.Requests[0].ID != "COV-9" || v.Requests[0].Title != "Reword" || v.Requests[0].Lifecycle != "draft" {
		t.Fatalf("requests = %+v", v.Requests)
	}
	n := 0
	for _, c := range v.Requests[0].Changes {
		if c.Kind == tree.ChangeKindChanged {
			n++
		}
	}
	if n != 1 {
		t.Errorf("changes = %+v; want one changed line", v.Requests[0].Changes)
	}
}

// changedAttr reports whether some node of n has attrs.change == "changed".
func changedAttr(n *tree.Node) bool {
	if n == nil {
		return false
	}
	if n.AttrString("change") == "changed" {
		return true
	}
	return slices.ContainsFunc(n.Content, changedAttr)
}

func TestTreeBookPageVersions(t *testing.T) {
	_, p, h, start := treeBooksEnv(t)
	base := "proj/books/pages/" + start.ID
	next := decodeAs[TreeBookPage](t, booksGet(h, p, base))
	if next.Page.ID != start.ID || next.Overlay != nil {
		t.Errorf("next = %+v", next)
	}
	if len(next.Requests) != 1 || next.Requests[0].ID != "COV-9" {
		t.Errorf("requests = %+v", next.Requests)
	}
	for _, v := range []string{"goal", "COV-9"} {
		got := decodeAs[TreeBookPage](t, booksGet(h, p, base+"?v="+v))
		if got.Overlay == nil || !changedAttr(got.Overlay.Doc) {
			t.Errorf("v=%s: overlay = %+v; want a changed paragraph", v, got.Overlay)
		}
		if changedAttr(got.Page.Doc) {
			t.Errorf("v=%s: page is marked", v)
		}
	}
	if rec := booksGet(h, p, base+"?v=COV-404"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown version = %d", rec.Code)
	}
	if rec := booksGet(h, p, "proj/books/pages/pzzz"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown page = %d", rec.Code)
	}
}

func TestTreeBookRequest(t *testing.T) {
	_, p, h, _ := treeBooksEnv(t)
	rec := booksGet(h, p, "proj/books/requests/COV-9")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"id", "unit", "title", "changelog", "after", "lifecycle", "version", "base", "findings", "moves", "changes", "edits"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("key %q missing in %s", k, rec.Body)
		}
	}
	v := decodeAs[TreeBookRequest](t, rec)
	if v.ID != "COV-9" || v.Unit != "COV-9" || v.Version != 1 || v.Base != 1 || len(v.Changes) == 0 {
		t.Errorf("request = %+v", v)
	}
	for _, e := range v.Edits {
		if e.Op == tree.OpAddFile && e.Data != "" {
			t.Error("an add-file edit carries its data")
		}
	}
	if !slices.ContainsFunc(v.Edits, func(e tree.Edit) bool { return e.Op == tree.OpAddFile }) {
		t.Error("add-file edit left out")
	}
	if rec := booksGet(h, p, "proj/books/requests/COV-404"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown request = %d", rec.Code)
	}
}

func TestTreeBookRequestMoves(t *testing.T) {
	e, p, _, _ := treeBooksEnv(t)
	e.Deps.BookRequests = &jam.BookRequests{Store: e.st, Books: e.Deps.Books, Trees: e.Deps.Trees}
	h := Handler(e.Deps, nil)
	v := decodeAs[TreeBookRequest](t, booksGet(h, p, "proj/books/requests/COV-9"))
	if !slices.Equal(v.Moves, []string{"edit", "propose", "remove"}) {
		t.Errorf("moves = %v", v.Moves)
	}
}

func TestTreeBookFile(t *testing.T) {
	_, p, h, _ := treeBooksEnv(t)
	rec := booksGet(h, p, "proj/books/help/files/img/shot.png")
	if rec.Code != http.StatusOK || rec.Body.String() != "\x89PNG" || rec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("shot.png = %d %q %v", rec.Code, rec.Body, rec.Header())
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers = %v", rec.Header())
	}
	if rec := booksGet(h, p, "proj/books/help/files/img/new.png"); rec.Code != http.StatusNotFound {
		t.Errorf("new.png as-is = %d", rec.Code)
	}
	rec = booksGet(h, p, "proj/books/help/files/img/new.png?v=COV-9")
	if rec.Code != http.StatusOK || rec.Body.String() != "newpng" {
		t.Errorf("new.png at COV-9 = %d %q", rec.Code, rec.Body)
	}
	if rec := booksGet(h, p, "proj/books/help/files/img/new.png?v=COV-404"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown version = %d", rec.Code)
	}
}

func TestTreeBooksRoutesOnMarks(t *testing.T) {
	_, mp, mh := booksEnv(t)
	rec := booksGet(mh, mp, "proj/books/pages/p1")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"conflict"`) {
		t.Errorf("pages route on marks = %d %s", rec.Code, rec.Body)
	}
	rec = booksGet(mh, mp, "proj/books")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "aren't on the block model yet") {
		t.Errorf("books view on marks = %d %s", rec.Code, rec.Body)
	}
}

// treeWriteEnv is treeBooksEnv with requests written through BookRequests:
// alice is a member and an approver.
func treeWriteEnv(t *testing.T) (jam.Participant, http.Handler, tree.Page) {
	t.Helper()
	e, alice, _, start := treeBooksEnv(t)
	if err := e.st.SetProjectBooks("proj", jam.ProjectBooks{Approvers: []ident.ID{alice.UserID}}); err != nil {
		t.Fatal(err)
	}
	proj, _ := e.st.GetProject("proj")
	units := jam.NewMemUnitStore(nil, nil)
	if _, err := units.CreateRef(t.Context(), proj.ID, &jam.UnitRef{Connection: "con_lin", Key: "PROJ-1"}, false); err != nil {
		t.Fatal(err)
	}
	e.Deps.BookRequests = &jam.BookRequests{Store: e.st, Books: e.Deps.Books, Trees: e.Deps.Trees, Units: units, Talk: e.Intercom}
	return alice, Handler(e.Deps, nil), start
}

// pageCopy is a deep copy of pg, for an editor's goal page.
func pageCopy(t *testing.T, pg tree.Page) tree.Page {
	t.Helper()
	raw, err := json.Marshal(pg)
	if err != nil {
		t.Fatal(err)
	}
	var out tree.Page
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// savePages is the body of an edit of COV-9 at version with pages.
func savePages(t *testing.T, version int, pages ...tree.Page) string {
	t.Helper()
	raw, err := json.Marshal(BookRequestEdit{Version: version, Pages: pages})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestTreeAppEditPages(t *testing.T) {
	alice, h, start := treeWriteEnv(t)
	goal := pageCopy(t, start)
	goal.Doc.Content[1].Content[0].Text = "Hello there."
	got := decodeAs[TreeBookRequest](t, booksPost(h, alice, "proj/books/requests/COV-9/edit", savePages(t, 1, goal)))
	if got.Version != 2 || got.Lifecycle != "draft" {
		t.Fatalf("edit = %+v; want version 2, a draft", got)
	}
	var lines []tree.Change
	for _, c := range got.Changes {
		if c.Kind != tree.ChangeKindNewPage && c.Kind != tree.ChangeKindFront {
			lines = append(lines, c)
		}
	}
	if len(lines) != 1 || lines[0].Kind != tree.ChangeKindChanged {
		t.Errorf("changes = %+v; want one changed line", got.Changes)
	}
}

func TestTreeAppEditSplitParagraph(t *testing.T) {
	alice, h, start := treeWriteEnv(t)
	goal := pageCopy(t, start)
	// the editor splits the last paragraph: both halves carry its id
	last := goal.Doc.Content[len(goal.Doc.Content)-1]
	second := pageCopy(t, goal).Doc.Content[len(goal.Doc.Content)-1]
	last.Content[0].Text = "Sign in"
	second.Content[0].Text = "first."
	goal.Doc.Content = append(goal.Doc.Content, second)
	if last.ID() == "" || last.ID() != second.ID() {
		t.Fatalf("ids = %q, %q", last.ID(), second.ID())
	}
	got := decodeAs[TreeBookRequest](t, booksPost(h, alice, "proj/books/requests/COV-9/edit", savePages(t, 1, goal)))
	var kinds []string
	for _, c := range got.Changes {
		if c.Kind == tree.ChangeKindChanged || c.Kind == tree.ChangeKindAdded {
			kinds = append(kinds, c.Kind)
		}
	}
	slices.Sort(kinds)
	if !slices.Equal(kinds, []string{"added", "changed"}) {
		t.Fatalf("changes = %+v; want one changed and one added", got.Changes)
	}
	ids := map[string]string{}
	for _, c := range got.Changes {
		ids[c.Kind] = c.Node
	}
	if ids["added"] == "" || ids["added"] == ids["changed"] || ids["changed"] != last.ID() {
		t.Errorf("nodes = %v; the first half keeps %s, the second gets a fresh id", ids, last.ID())
	}
}

func TestTreeAppEditConflict(t *testing.T) {
	alice, h, start := treeWriteEnv(t)
	r := booksRefused(t, booksPost(h, alice, "proj/books/requests/COV-9/edit", savePages(t, 7, start)), http.StatusConflict, "conflict")
	if r.Version != 1 {
		t.Errorf("refusal = %+v; want version 1", r)
	}
}

func TestTreeAppMoves(t *testing.T) {
	alice, h, _ := treeWriteEnv(t)
	// COV-9 comes after a request of PROJ-1, so it isn't ready to apply.
	if got := decodeAs[TreeBookRequest](t, booksPost(h, alice, "proj/books/requests", `{"unit":"PROJ-1","title":"First","changelog":"x"}`)); got.ID != "PROJ-1" {
		t.Fatalf("create = %+v", got)
	}
	edit := `{"version":1,"ops":[{"op":"fields","after":["PROJ-1"]}]}`
	if got := decodeAs[TreeBookRequest](t, booksPost(h, alice, "proj/books/requests/COV-9/edit", edit)); got.Version != 2 {
		t.Fatalf("edit = %+v", got)
	}
	got := decodeAs[TreeBookRequest](t, booksPost(h, alice, "proj/books/requests/COV-9/propose", `{}`))
	if got.Lifecycle != "proposed" {
		t.Fatalf("propose = %+v", got)
	}
	booksRefused(t, booksPost(h, alice, "proj/books/requests/COV-9/approve", `{}`), http.StatusBadRequest, "bad_request")
	got = decodeAs[TreeBookRequest](t, booksPost(h, alice, "proj/books/requests/COV-9/approve", `{"version":`+strconv.Itoa(got.Version)+`}`))
	if got.Lifecycle != "approved" {
		t.Fatalf("approve = %+v", got)
	}
	booksRefused(t, booksPost(h, alice, "proj/books/requests/COV-9/apply", `{}`), http.StatusConflict, "conflict")
	got = decodeAs[TreeBookRequest](t, booksPost(h, alice, "proj/books/requests/COV-9/remove", `{}`))
	if got.Lifecycle != "removed" {
		t.Errorf("remove = %+v", got)
	}
}

// goalWith is a copy of pages' page id with its paragraph at index i reworded.
func goalWith(t *testing.T, pg tree.Page, i int, text string) tree.Page {
	t.Helper()
	g := pageCopy(t, pg)
	g.Doc.Content[i].Content[0].Text = text
	return g
}

// treeReq is a draft request of the tests.
func treeReq(id, title string, after []string, edits ...tree.Edit) books.TreeRequest {
	return books.TreeRequest{ID: id, Unit: id, Title: title, Changelog: "x", After: after, Edits: edits, State: books.Draft, Version: 1, Base: 1, Author: "user:alice"}
}

func textOfPara(n *tree.Node) string {
	var b strings.Builder
	for _, c := range n.Content {
		b.WriteString(c.Text)
	}
	return b.String()
}

func TestTreeBooksViewListsAddedPages(t *testing.T) {
	_, p, h, _ := treeEnvWith(t, func(start tree.Page) []books.TreeRequest {
		np, probs := tree.FromMarkdown("help", "# New\n", &tree.Counter{N: 100}, nil)
		if np == nil || len(probs) > 0 {
			t.Fatalf("FromMarkdown: %v", probs)
		}
		return []books.TreeRequest{treeReq("COV-1", "Add", nil,
			tree.Edit{Op: tree.OpAddPage, Page: np.ID, Book: "help", Content: np.Doc})}
	})
	v := decodeAs[TreeBooksView](t, booksGet(h, p, "proj/books"))
	if len(v.Requests) != 1 || len(v.Requests[0].Added) != 1 {
		t.Fatalf("requests = %+v", v.Requests)
	}
	a := v.Requests[0].Added[0]
	if a.ID == "" || a.Book != "help" || a.Title != "New" {
		t.Errorf("added = %+v; want book help, title New", a)
	}
}

func TestTreePageGoalAndBase(t *testing.T) {
	var n3 int
	_, p, h, start := treeEnvWith(t, func(start tree.Page) []books.TreeRequest {
		n3 = len(start.Doc.Content) - 1
		g1 := goalWith(t, start, n3, "One.")
		g2 := goalWith(t, start, n3, "Two.")
		e1 := tree.Diff(tree.Pages{start.ID: &start}, tree.Pages{g1.ID: &g1})
		e2 := tree.Diff(tree.Pages{g1.ID: &g1}, tree.Pages{g2.ID: &g2})
		return []books.TreeRequest{treeReq("COV-1", "One", nil, e1...), treeReq("COV-2", "Two", []string{"COV-1"}, e2...)}
	})
	base := "proj/books/pages/" + start.ID
	got := decodeAs[TreeBookPage](t, booksGet(h, p, base+"?v=COV-2"))
	if got.Goal == nil || got.Base == nil {
		t.Fatalf("goal = %v, base = %v", got.Goal, got.Base)
	}
	if s := textOfPara(got.Goal.Doc.Content[n3]); s != "Two." {
		t.Errorf("goal = %q", s)
	}
	if s := textOfPara(got.Base.Doc.Content[n3]); s != "One." {
		t.Errorf("base = %q", s)
	}
	if s := textOfPara(got.Page.Doc.Content[n3]); s != "Sign in first." {
		t.Errorf("page = %q", s)
	}
	if changedAttr(got.Goal.Doc) {
		t.Error("goal is marked")
	}
	next := decodeAs[TreeBookPage](t, booksGet(h, p, base+"?v=next"))
	if next.Goal != nil || next.Base != nil {
		t.Errorf("next has goal or base: %+v", next)
	}
	if all := decodeAs[TreeBookPage](t, booksGet(h, p, base+"?v=goal")); all.Goal != nil || all.Base != nil {
		t.Errorf("v=goal has goal or base")
	}
}

// TestTreePageWithAfter reads COV-2 as if written after COV-1, which edits
// the same paragraph: the base has COV-1's text, and COV-2's edit, stale
// there, is left out of the goal.
func TestTreePageWithAfter(t *testing.T) {
	var n3 int
	_, p, h, start := treeEnvWith(t, func(start tree.Page) []books.TreeRequest {
		n3 = len(start.Doc.Content) - 1
		g1 := goalWith(t, start, n3, "One.")
		g2 := goalWith(t, start, n3, "Two.")
		e1 := tree.Diff(tree.Pages{start.ID: &start}, tree.Pages{g1.ID: &g1})
		e2 := tree.Diff(tree.Pages{start.ID: &start}, tree.Pages{g2.ID: &g2})
		return []books.TreeRequest{treeReq("COV-1", "One", nil, e1...), treeReq("COV-2", "Two", nil, e2...)}
	})
	base := "proj/books/pages/" + start.ID + "?v=COV-2"
	now := decodeAs[TreeBookPage](t, booksGet(h, p, base))
	if s := textOfPara(now.Base.Doc.Content[n3]); s != "Sign in first." {
		t.Errorf("base = %q", s)
	}
	if s := textOfPara(now.Goal.Doc.Content[n3]); s != "Two." {
		t.Errorf("goal = %q", s)
	}
	got := decodeAs[TreeBookPage](t, booksGet(h, p, base+"&after=COV-1"))
	if got.Goal == nil || got.Base == nil {
		t.Fatalf("goal = %v, base = %v", got.Goal, got.Base)
	}
	if s := textOfPara(got.Base.Doc.Content[n3]); s != "One." {
		t.Errorf("base after COV-1 = %q", s)
	}
	if s := textOfPara(got.Goal.Doc.Content[n3]); s != "One." {
		t.Errorf("goal after COV-1 = %q", s)
	}
	if s := textOfPara(got.Page.Doc.Content[n3]); s != "Sign in first." {
		t.Errorf("page = %q", s)
	}
}

func TestTreePageTheVersionAdds(t *testing.T) {
	var newID string
	_, p, h, _ := treeEnvWith(t, func(start tree.Page) []books.TreeRequest {
		np, _ := tree.FromMarkdown("help", "# New\n", &tree.Counter{N: 100}, nil)
		newID = np.ID
		return []books.TreeRequest{treeReq("COV-1", "Add", nil,
			tree.Edit{Op: tree.OpAddPage, Page: np.ID, Book: "help", Content: np.Doc})}
	})
	base := "proj/books/pages/" + newID
	rec := booksGet(h, p, base+"?v=COV-1")
	if rec.Code != http.StatusOK {
		t.Fatalf("v=COV-1 = %d: %s", rec.Code, rec.Body)
	}
	got := decodeAs[TreeBookPage](t, rec)
	if got.Page.ID != newID || got.Page.Title != "New" {
		t.Errorf("page = %+v; want the version's page", got.Page)
	}
	if got.Goal == nil || got.Goal.ID != newID {
		t.Errorf("goal = %+v", got.Goal)
	}
	if got.Base != nil {
		t.Errorf("base = %+v; want none for a page the request adds", got.Base)
	}
	if rec := booksGet(h, p, base+"?v=next"); rec.Code != http.StatusNotFound {
		t.Errorf("v=next = %d", rec.Code)
	}
}

func TestTreeRequestEditOneBody(t *testing.T) {
	alice, h, start := treeWriteEnv(t)
	if got := decodeAs[TreeBookRequest](t, booksPost(h, alice, "proj/books/requests", `{"unit":"PROJ-1","title":"First","changelog":"x"}`)); got.ID != "PROJ-1" {
		t.Fatalf("create = %+v", got)
	}
	goal := pageCopy(t, start)
	goal.Doc.Content[1].Content[0].Text = "Hello there."
	after, text := []string{"PROJ-1"}, "# New\n"
	raw, err := json.Marshal(BookRequestEdit{Version: 1, Pages: []tree.Page{goal},
		Ops:   []BookEditOp{{Op: "fields", After: &after}, {Op: "add-page", Book: "help", Text: &text}},
		Edits: []tree.Edit{{Op: tree.OpAddFile, Path: "help/img/x.png", Data: base64.StdEncoding.EncodeToString([]byte("x"))}}})
	if err != nil {
		t.Fatal(err)
	}
	got := decodeAs[TreeBookRequest](t, booksPost(h, alice, "proj/books/requests/COV-9/edit", string(raw)))
	if got.Version != 2 || !slices.Equal(got.After, []string{"PROJ-1"}) {
		t.Fatalf("edit = version %d after %v", got.Version, got.After)
	}
	var texts, adds, files int
	for _, e := range got.Edits {
		switch e.Op {
		case tree.OpText:
			texts++
		case tree.OpAddPage:
			adds++
			if e.Page == "" || e.Book != "help" || e.Path != "" || e.Content == nil || len(e.Content.Content) == 0 || e.Content.Content[0].ID() == "" {
				t.Errorf("add-page = %+v; want a page id in help, a heading id", e)
			}
		case tree.OpAddFile:
			files++
		}
	}
	if texts != 1 || adds != 1 || files < 1 {
		t.Errorf("edits = %+v; want one text, one add-page and the file", got.Edits)
	}
}

// An old path route finds its page by book_page_aliases, with or without
// ".md", and answers the page's route; a path no page had is a 404.
func TestTreeBookAlias(t *testing.T) {
	_, p, h, start := treeBooksEnv(t)
	want := jam.BookPageRoute("proj", "help", start.ID, "Start")
	for _, path := range []string{"start", "start.md"} {
		rec := booksGet(h, p, "proj/books/help/aliases/"+path)
		var got TreeBookAlias
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Page != start.ID || got.Route != want {
			t.Errorf("alias %s = %d %s; want %s %s", path, rec.Code, rec.Body, start.ID, want)
		}
	}
	for _, path := range []string{"nope", "start/more"} {
		if rec := booksGet(h, p, "proj/books/help/aliases/"+path); rec.Code != http.StatusNotFound {
			t.Errorf("alias %s = %d; want 404", path, rec.Code)
		}
	}
	if rec := booksGet(h, p, "proj/books/other/aliases/start"); rec.Code != http.StatusNotFound {
		t.Errorf("alias in another book = %d; want 404", rec.Code)
	}
}
