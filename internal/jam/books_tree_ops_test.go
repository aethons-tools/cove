package jam

import (
	"encoding/base64"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
)

// opsPage is a "help" page named name (for messages) made from src, with a "p…" id.
func opsPage(t *testing.T, ctr *tree.Counter, name, src string) *tree.Page {
	t.Helper()
	pg, probs := tree.FromMarkdown("help", src, ctr, nil)
	if pg == nil || len(probs) > 0 {
		t.Fatalf("FromMarkdown %s: %v", name, probs)
	}
	pg.ID = "p" + ctr.Next()[1:]
	return pg
}

// opsFixture is a snapshot of one book "help" holding the pages, and a work on it.
func opsFixture(t *testing.T, srcs ...string) (TreeSnap, *treeWork, []*tree.Page, *tree.Counter) {
	t.Helper()
	ctr := &tree.Counter{}
	var pages []*tree.Page
	for i, src := range srcs {
		path := "start.md"
		if i > 0 {
			path = "other" + string(rune('a'+i)) + ".md"
		}
		pages = append(pages, opsPage(t, ctr, path, src))
	}
	s := snapOf(nil, pages)
	return s, &treeWork{Base: s.AsIs}, pages, ctr
}

func strp(s string) *string { return &s }

func wantRefusal(t *testing.T, err error, status int, contains ...string) {
	t.Helper()
	var be *BookRequestError
	if !errors.As(err, &be) {
		t.Fatalf("err = %v, want a *BookRequestError", err)
	}
	if be.Status != status {
		t.Errorf("status = %d, want %d (%s)", be.Status, status, be.Msg)
	}
	for _, c := range contains {
		if !strings.Contains(be.Msg, c) {
			t.Errorf("message %q lacks %q", be.Msg, c)
		}
	}
}

// blockWith is the id of the block of p whose text is text.
func blockWith(t *testing.T, p *tree.Page, text string) string {
	t.Helper()
	var found string
	var walk func(n *tree.Node)
	walk = func(n *tree.Node) {
		if n.ID() != "" && tree.PlainText(n) == text && found == "" {
			found = n.ID()
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(p.Doc)
	if found == "" {
		t.Fatalf("no block %q on %s", text, p.ID)
	}
	return found
}

func diffOf(w *treeWork) []tree.Edit { return tree.Diff(w.Base, w.Goal) }

func TestTreeOpsChange(t *testing.T) {
	s, w, pages, ctr := opsFixture(t, "# Start\n\nHello.\n\nSign in first.\n")
	start := pages[0]
	sign := blockWith(t, start, "Sign in first.")
	op := TreeOp{Op: "change", Page: start.ID, Find: "Sign in", Text: strp("Log in")}
	if err := applyTreeOps(s, w, []TreeOp{op}, ctr); err != nil {
		t.Fatal(err)
	}
	edits := diffOf(w)
	if len(edits) != 1 || edits[0].Op != tree.OpText || edits[0].Node != sign {
		t.Fatalf("Diff = %+v, want one text edit on %s", edits, sign)
	}
	if got := tree.PlainText(w.Goal[start.ID].Doc.Content[2]); got != "Log in first." {
		t.Errorf("goal paragraph = %q", got)
	}
	if got := w.Goal[start.ID].Doc.Content[2].ID(); got != sign {
		t.Errorf("paragraph id = %s, want %s", got, sign)
	}
	if tree.PlainText(s.AsIs[start.ID].Doc.Content[2]) != "Sign in first." {
		t.Error("the base page was changed")
	}

	// A table: the row's first cell holds the row's tag and its own.
	s, w, pages, ctr = opsFixture(t, "# Statuses\n\n| Blocked | Waiting |\n|---|---|\n| a | b |\n")
	table := pages[0].Doc.Content[1]
	row, cell := table.Content[0], table.Content[0].Content[0]
	md := tree.ToMarkdown(pages[0], tree.MarkdownOptions{IDs: true})
	if !strings.Contains(md, "| {#"+row.ID()+"} Blocked {#"+cell.ID()+"} |") {
		t.Fatalf("table Markdown = %q", md)
	}
	op = TreeOp{Op: "change", Page: pages[0].ID, Find: "Blocked", Text: strp("Held")}
	if err := applyTreeOps(s, w, []TreeOp{op}, ctr); err != nil {
		t.Fatal(err)
	}
	edits = diffOf(w)
	if len(edits) != 1 || edits[0].Op != tree.OpText || edits[0].Node != cell.ID() {
		t.Fatalf("Diff = %+v, want one text edit on the cell %s", edits, cell.ID())
	}
	gt := w.Goal[pages[0].ID].Doc.Content[1]
	if gt.ID() != table.ID() || gt.Content[0].ID() != row.ID() || gt.Content[0].Content[0].ID() != cell.ID() {
		t.Error("the table, its row or its cell lost an id")
	}
}

func TestTreeOpsInsertBlocks(t *testing.T) {
	s, w, pages, ctr := opsFixture(t, "# Start\n\nHello.\n\nSign in first.\n")
	start := pages[0]
	hello := blockWith(t, start, "Hello.")
	op := TreeOp{Op: "insert", Page: start.ID, Find: "Hello.", Text: strp("New para.\n")}
	if err := applyTreeOps(s, w, []TreeOp{op}, ctr); err != nil {
		t.Fatal(err)
	}
	edits := diffOf(w)
	if len(edits) != 1 || edits[0].Op != tree.OpInsert || edits[0].Parent != "" || edits[0].After != hello {
		t.Fatalf("Diff = %+v, want one insert after %s", edits, hello)
	}
	if id := edits[0].Content.ID(); !strings.HasPrefix(id, "n") || id == hello || tree.PlainText(edits[0].Content) != "New para." {
		t.Errorf("content = %s %q", id, tree.PlainText(edits[0].Content))
	}

	// Before a block, and inline text.
	s, w, pages, ctr = opsFixture(t, "# Start\n\nHello.\n\nSign in first.\n")
	sign := blockWith(t, pages[0], "Sign in first.")
	hello = blockWith(t, pages[0], "Hello.")
	ops := []TreeOp{
		{Op: "insert", Page: pages[0].ID, Find: "Sign in", Before: true, Text: strp("Before sign.\n")},
		{Op: "insert", Page: pages[0].ID, Find: "Hello", Text: strp(", world")},
	}
	if err := applyTreeOps(s, w, ops, ctr); err != nil {
		t.Fatal(err)
	}
	var gotText []string
	for _, n := range w.Goal[pages[0].ID].Doc.Content {
		gotText = append(gotText, tree.PlainText(n))
	}
	if want := []string{"Start", "Hello, world.", "Before sign.", "Sign in first."}; !reflect.DeepEqual(gotText, want) {
		t.Errorf("blocks = %q, want %q", gotText, want)
	}
	if w.Goal[pages[0].ID].Doc.Content[3].ID() != sign || w.Goal[pages[0].ID].Doc.Content[1].ID() != hello {
		t.Error("an existing block lost its id")
	}
}

func TestTreeOpsDeleteBlock(t *testing.T) {
	s, w, pages, ctr := opsFixture(t, "# Start\n\nHello.\n\nSign in first.\n")
	start := pages[0]
	sign := blockWith(t, start, "Sign in first.")
	op := TreeOp{Op: "delete", Page: start.ID, Find: "Sign in first."}
	if err := applyTreeOps(s, w, []TreeOp{op}, ctr); err != nil {
		t.Fatal(err)
	}
	edits := diffOf(w)
	if len(edits) != 1 || edits[0].Op != tree.OpDelete || edits[0].Node != sign {
		t.Fatalf("Diff = %+v, want one delete of %s", edits, sign)
	}

	// Words in a block: only a text edit.
	s, w, pages, ctr = opsFixture(t, "# Start\n\nHello there.\n")
	op = TreeOp{Op: "delete", Page: pages[0].ID, Find: " there"}
	if err := applyTreeOps(s, w, []TreeOp{op}, ctr); err != nil {
		t.Fatal(err)
	}
	if edits = diffOf(w); len(edits) != 1 || edits[0].Op != tree.OpText {
		t.Fatalf("Diff = %+v, want one text edit", edits)
	}

	// A list item's text: the item goes.
	s, w, pages, ctr = opsFixture(t, "# Start\n\n* one\n* two\n")
	op = TreeOp{Op: "delete", Page: pages[0].ID, Find: "one"}
	if err := applyTreeOps(s, w, []TreeOp{op}, ctr); err != nil {
		t.Fatal(err)
	}
	list := w.Goal[pages[0].ID].Doc.Content[1]
	if len(list.Content) != 1 || tree.PlainText(list.Content[0]) != "two" {
		t.Errorf("list = %+v", list)
	}
}

func TestTreeOpsFindTwice(t *testing.T) {
	s, w, pages, ctr := opsFixture(t, "# Start\n\nHello.\n\nSign in first.\n\nLog in later.\n")
	start := pages[0]
	op := TreeOp{Op: "change", Page: start.ID, Find: "in", Text: strp("out")}
	err := applyTreeOps(s, w, []TreeOp{op}, ctr)
	wantRefusal(t, err, 422, "op 1 (change): find occurs 2 times in "+start.ID)
	op.Find = "nowhere"
	wantRefusal(t, applyTreeOps(s, w, []TreeOp{op}, ctr), 422, "find occurs 0 times")
	// Overlapping matches count: "aa" occurs twice in "aaa".
	s2, w2, pages2, ctr2 := opsFixture(t, "# Start\n\nSay aaa.\n")
	op2 := TreeOp{Op: "change", Page: pages2[0].ID, Find: "aa", Text: strp("b")}
	wantRefusal(t, applyTreeOps(s2, w2, []TreeOp{op2}, ctr2), 422, "find occurs 2 times")
	op.Find = ""
	wantRefusal(t, applyTreeOps(s, w, []TreeOp{op}, ctr), 422, "needs find")
}

func TestTreeOpsFindRefusals(t *testing.T) {
	src := "---\nsummary: a thing\n---\n# Start\n\nHello.\n"
	s, w, pages, ctr := opsFixture(t, src)
	start := pages[0]
	wantRefusal(t, applyTreeOps(s, w, []TreeOp{{Op: "change", Page: start.ID, Find: "a thing", Text: strp("x")}}, ctr), 422, "front matter")
	wantRefusal(t, applyTreeOps(s, w, []TreeOp{{Op: "change", Page: "help/start.md", Find: "x", Text: strp("x")}}, ctr), 422, "no page help/start.md")
	wantRefusal(t, applyTreeOps(s, w, []TreeOp{{Op: "change", Page: start.ID, Find: "Hello"}}, ctr), 422, "needs text")
	// A change that leaves a tag-shaped text, or reuses an id.
	s, w, pages, ctr = opsFixture(t, "# Start\n\nHello. {#n77}\n\nWorld.\n")
	wantRefusal(t, applyTreeOps(s, w, []TreeOp{{Op: "change", Page: pages[0].ID, Find: "World.", Text: strp("Hi. {#n77}")}}, ctr), 422)
	if w.touched || len(diffOf(w)) != 0 {
		t.Error("a refused op changed the goal")
	}
}

func TestTreeOpsPage(t *testing.T) {
	s, w, pages, ctr := opsFixture(t, "# Start\n\nHello.\n\nSign in first.\n")
	start := pages[0]
	md := tree.ToMarkdown(start, tree.MarkdownOptions{IDs: true})
	hello := blockWith(t, start, "Hello.")
	op := TreeOp{Op: "page", Page: start.ID, Text: strp(strings.Replace(md, "Hello.", "Howdy.", 1))}
	if err := applyTreeOps(s, w, []TreeOp{op}, ctr); err != nil {
		t.Fatal(err)
	}
	edits := diffOf(w)
	if len(edits) != 1 || edits[0].Op != tree.OpText || edits[0].Node != hello {
		t.Fatalf("Diff = %+v, want one text edit on %s", edits, hello)
	}
	if !w.Settled[start.ID] {
		t.Error("the resent page isn't Settled")
	}
	if got := w.Goal[start.ID]; got.ID != start.ID || got.Book != start.Book {
		t.Errorf("page = %+v", got)
	}

	s, w, pages, ctr = opsFixture(t, "# Start\n\nHello.\n")
	md = tree.ToMarkdown(pages[0], tree.MarkdownOptions{IDs: true}) + "\nA new paragraph.\n"
	if err := applyTreeOps(s, w, []TreeOp{{Op: "page", Page: pages[0].ID, Text: &md}}, ctr); err != nil {
		t.Fatal(err)
	}
	edits = diffOf(w)
	if len(edits) != 1 || edits[0].Op != tree.OpInsert {
		t.Fatalf("Diff = %+v, want one insert", edits)
	}
	wantRefusal(t, applyTreeOps(s, w, []TreeOp{{Op: "page", Page: pages[0].ID}}, ctr), 422, "needs text")
}

func TestTreeOpsPageDroppedTag(t *testing.T) {
	s, w, pages, ctr := opsFixture(t, "# Start\n\nHello.\n\nSign in first.\n")
	md := tree.ToMarkdown(pages[0], tree.MarkdownOptions{IDs: true})
	hello := blockWith(t, pages[0], "Hello.")
	md = strings.Replace(md, "Hello. {#"+hello+"}", "Hello.", 1)
	if err := applyTreeOps(s, w, []TreeOp{{Op: "page", Page: pages[0].ID, Text: &md}}, ctr); err != nil {
		t.Fatal(err)
	}
	var del, ins int
	for _, e := range diffOf(w) {
		switch e.Op {
		case tree.OpDelete:
			del++
		case tree.OpInsert:
			ins++
		}
	}
	if del != 1 || ins != 1 {
		t.Errorf("a dropped tag gave %d deletes and %d inserts, want one each", del, ins)
	}
}

func TestTreeOpsPageUnknownID(t *testing.T) {
	s, w, pages, ctr := opsFixture(t, "# Start\n\nHello.\n")
	md := tree.ToMarkdown(pages[0], tree.MarkdownOptions{IDs: true}) + "\nNew. {#nzzz}\n"
	err := applyTreeOps(s, w, []TreeOp{{Op: "page", Page: pages[0].ID, Text: &md}}, ctr)
	wantRefusal(t, err, 422, "op 1 (page): unknown block id nzzz: leave the tag off a new block")
	if len(diffOf(w)) != 0 {
		t.Error("a refused page changed the goal")
	}
	// A block the request deleted may come back by its tag.
	del := TreeOp{Op: "delete", Page: pages[0].ID, Find: "Hello."}
	back := tree.ToMarkdown(pages[0], tree.MarkdownOptions{IDs: true})
	if err := applyTreeOps(s, w, []TreeOp{del, {Op: "page", Page: pages[0].ID, Text: &back}}, ctr); err != nil {
		t.Fatalf("a deleted block's tag: %v", err)
	}
	if len(diffOf(w)) != 0 {
		t.Errorf("Diff = %+v, want none", diffOf(w))
	}
}

func block(id, text string) *tree.Node {
	return tree.NewNode(tree.TypeParagraph, map[string]any{"id": id}, tree.Text(text))
}

func pageOf(id string, blocks ...*tree.Node) *tree.Page {
	return &tree.Page{ID: id, Book: "help", Doc: tree.NewNode(tree.TypeDoc, nil, blocks...)}
}

func TestSettleIDsDuplicates(t *testing.T) {
	fresh := func(id string, taken ...string) {
		t.Helper()
		if !strings.HasPrefix(id, "n") || id == "" {
			t.Errorf("id %q isn't an id", id)
		}
		for _, x := range taken {
			if id == x {
				t.Errorf("id %q was kept, want a fresh one", id)
			}
		}
	}
	// A paragraph split in two, both carrying n5.
	before := tree.Pages{"p1": pageOf("p1", block("n5", "Alpha beta."))}
	goal := tree.Pages{"p1": pageOf("p1", block("n5", "Alpha."), block("n5", "Beta."))}
	if err := settleIDs(before, goal, map[string]bool{"p1": true}, false, &tree.Counter{N: 100}); err != nil {
		t.Fatal(err)
	}
	kids := goal["p1"].Doc.Content
	if kids[0].ID() != "n5" {
		t.Errorf("first half id = %s, want n5", kids[0].ID())
	}
	fresh(kids[1].ID(), "n5")

	// A block of Q's pasted into P while Q isn't sent.
	before = tree.Pages{
		"p1": pageOf("p1", block("n1", "One.")),
		"p2": pageOf("p2", block("n7", "Seven.")),
	}
	goal = tree.Pages{
		"p1": pageOf("p1", block("n1", "One."), block("n7", "Seven.")),
		"p2": before["p2"],
	}
	if err := settleIDs(before, goal, map[string]bool{"p1": true}, false, &tree.Counter{N: 100}); err != nil {
		t.Fatal(err)
	}
	fresh(goal["p1"].Doc.Content[1].ID(), "n7")
	if goal["p2"].Doc.Content[0].ID() != "n7" {
		t.Errorf("Q's block id = %s, want n7", goal["p2"].Doc.Content[0].ID())
	}

	// n7 moved: in P, missing from a sent Q.
	goal = tree.Pages{
		"p1": pageOf("p1", block("n1", "One."), block("n7", "Seven.")),
		"p2": pageOf("p2"),
	}
	if err := settleIDs(before, goal, map[string]bool{"p1": true, "p2": true}, false, &tree.Counter{N: 100}); err != nil {
		t.Fatal(err)
	}
	if got := goal["p1"].Doc.Content[1].ID(); got != "n7" {
		t.Errorf("a moved block's id = %s, want n7", got)
	}

	// strict: an id naming no block is refused unless ids gave it out.
	goal = tree.Pages{"p1": pageOf("p1", block("n1", "One."), block("nzzz", "New."))}
	wantRefusal(t, settleIDs(before, goal, map[string]bool{"p1": true}, true, &tree.Counter{N: 100}), 422, "unknown block id nzzz")
	rec := newRecordedIDs(&tree.Counter{N: 100})
	issued := rec.Next()
	goal = tree.Pages{"p1": pageOf("p1", block("n1", "One."), block(issued, "New."))}
	if err := settleIDs(before, goal, map[string]bool{"p1": true}, true, rec); err != nil {
		t.Errorf("an id ids gave out: %v", err)
	}
}

func TestTreeOpsDrop(t *testing.T) {
	s, w, pages, _ := opsFixture(t, "# Start\n\nHello.\n")
	start := pages[0]
	hello := blockWith(t, start, "Hello.")
	text := tree.FillBase(s.AsIs, tree.Edit{Op: tree.OpText, Page: start.ID, Node: hello, Now: []*tree.Node{tree.Text("Howdy.")}})
	ins := tree.Edit{Op: tree.OpInsert, Page: start.ID, After: hello, Content: block("n9", "Added.")}
	nav := tree.Edit{Op: tree.OpNav, Book: "help", Nav: []books.NavEntry{{Page: start.ID}}, Base: books.NavHash(nil)}
	w.Edits = []tree.Edit{text, ins}
	w.Nav = []tree.Edit{nav}

	if err := applyTreeOps(s, w, []TreeOp{{Op: "drop", Node: "n9"}}, &tree.Counter{N: 100}); err != nil {
		t.Fatal(err)
	}
	want, probs := tree.Apply(s.AsIs, []tree.Edit{text})
	if len(probs) > 0 {
		t.Fatal(probs)
	}
	if !reflect.DeepEqual(w.Goal, want) {
		t.Errorf("Goal = %+v, want Apply(Base, [text])", w.Goal)
	}
	if !reflect.DeepEqual(w.Edits, []tree.Edit{text}) {
		t.Errorf("Edits = %+v", w.Edits)
	}
	if len(w.Nav) != 1 {
		t.Errorf("Nav = %+v, a node drop left it alone", w.Nav)
	}
	if err := applyTreeOps(s, w, []TreeOp{{Op: "drop", Book: "help"}}, &tree.Counter{N: 100}); err != nil {
		t.Fatal(err)
	}
	if len(w.Nav) != 0 {
		t.Errorf("Nav = %+v, want none", w.Nav)
	}
	wantRefusal(t, applyTreeOps(s, w, []TreeOp{{Op: "drop", Find: "x"}}, &tree.Counter{N: 100}), 422, "drop takes node or book")

	// A drop after another op in the same call keeps that op's change.
	w = &treeWork{Base: s.AsIs, Edits: []tree.Edit{text, ins}}
	ops := []TreeOp{
		{Op: "change", Page: start.ID, Find: "Howdy.", Text: strp("Hi.")},
		{Op: "drop", Node: "n9"},
	}
	if err := applyTreeOps(s, w, ops, &tree.Counter{N: 100}); err != nil {
		t.Fatal(err)
	}
	if got := tree.PlainText(w.Goal[start.ID].Doc.Content[1]); got != "Hi." || len(w.Goal[start.ID].Doc.Content) != 2 {
		t.Errorf("goal = %q (%d blocks)", got, len(w.Goal[start.ID].Doc.Content))
	}
}

func TestTreeOpsDropTakesWhatAnInsertAdded(t *testing.T) {
	s, w, pages, _ := opsFixture(t, "# Start\n\nHello.\n")
	start := pages[0]
	hello := blockWith(t, start, "Hello.")
	list := tree.NewNode(tree.TypeBulletList, map[string]any{"id": "n20"}, tree.NewNode(tree.TypeListItem, map[string]any{"id": "n21"}, block("n22", "item")))
	ins := tree.Edit{Op: tree.OpInsert, Page: start.ID, After: hello, Content: list}
	inner := tree.FillBase(tree.Pages{start.ID: start}, tree.Edit{Op: tree.OpText, Page: start.ID, Node: hello, Now: []*tree.Node{tree.Text("x")}})
	after, _ := tree.Apply(s.AsIs, []tree.Edit{ins})
	edit22 := tree.FillBase(after, tree.Edit{Op: tree.OpText, Page: start.ID, Node: "n22", Now: []*tree.Node{tree.Text("changed")}})
	w.Edits = []tree.Edit{ins, edit22, inner}
	if err := applyTreeOps(s, w, []TreeOp{{Op: "drop", Node: "n20"}}, &tree.Counter{N: 100}); err != nil {
		t.Fatal(err)
	}
	if len(w.Edits) != 1 || w.Edits[0].Node != hello {
		t.Errorf("Edits = %+v, want only the edit on %s", w.Edits, hello)
	}
}

// A nav edit's entry with no id takes the id its page has in the nav it is
// written against, rather than a fresh one.
func TestTreeDirectNavCarriesIDs(t *testing.T) {
	s, w, pages, ctr := opsFixture(t, "# Start\n", "# Other\n")
	ctr.N = 100
	start, other := pages[0].ID, pages[1].ID
	s.Books[0].Nav = []books.NavEntry{{ID: "n50", Page: start}, {ID: "n51", Page: other}}
	nav := []books.NavEntry{{Page: other}, {Page: start}, {Title: "New", URL: "https://example.com"}}
	if err := applyDirectEdits(s, w, []tree.Edit{{Op: tree.OpNav, Book: "help", Nav: nav}}, ctr); err != nil {
		t.Fatal(err)
	}
	got := w.Nav[0].Nav
	if got[0].ID != "n51" || got[1].ID != "n50" || got[2].ID == "" || got[2].ID == "n50" || got[2].ID == "n51" {
		t.Errorf("nav ids = %+v; want n51, n50 and a fresh one", got)
	}
}

// A stale nav is a 409, even when it holds an id gone from the nav now.
func TestTreeDirectNavStaleBeforeUnknownID(t *testing.T) {
	s, w, pages, ctr := opsFixture(t, "# Start\n")
	ctr.N = 100
	stale := tree.Edit{Op: tree.OpNav, Book: "help", Base: "1111111111111111", Nav: []books.NavEntry{{ID: "n50", Page: pages[0].ID}}}
	wantRefusal(t, applyDirectEdits(s, w, []tree.Edit{stale}, ctr), 409, "nav of help")
}

func TestTreeDirectEditsFillBase(t *testing.T) {
	src := "# Start\n\nHello.\n\nSign in first.\n"
	setup := func() (TreeSnap, *treeWork, *tree.Page, *tree.Counter) {
		s, w, pages, ctr := opsFixture(t, src, "# Other\n")
		ctr.N = 100
		return s, w, pages[0], ctr
	}
	s, w, start, ctr := setup()
	hello := blockWith(t, start, "Hello.")
	sign := blockWith(t, start, "Sign in first.")
	heading := start.Doc.Content[0].ID()
	other := ""
	for id := range s.AsIs {
		if id != start.ID {
			other = id
		}
	}

	edits := []tree.Edit{
		{Op: tree.OpText, Page: start.ID, Node: hello, Now: []*tree.Node{tree.Text("Howdy.")}},
		{Op: tree.OpAttrs, Page: start.ID, Node: heading, Attrs: map[string]any{"level": 2}},
		{Op: tree.OpDelete, Page: start.ID, Node: sign},
		{Op: tree.OpFront, Page: start.ID, Field: "summary", Value: strp("A page.")},
		{Op: tree.OpRemovePage, Page: other},
		{Op: tree.OpInsert, Page: start.ID, After: hello, Content: tree.NewNode(tree.TypeParagraph, nil, tree.Text("Fresh."))},
	}
	for _, e := range edits {
		s, w, _, ctr = setup()
		if err := applyDirectEdits(s, w, []tree.Edit{e}, ctr); err != nil {
			t.Errorf("%s: %v", e.Op, err)
			continue
		}
		if len(diffOf(w)) == 0 {
			t.Errorf("%s changed nothing", e.Op)
		}
	}
	// All of them in one call.
	s, w, _, ctr = setup()
	if err := applyDirectEdits(s, w, edits[:5], ctr); err != nil {
		t.Fatal(err)
	}
	if _, ok := w.Goal[other]; ok {
		t.Error("remove-page left the page")
	}

	// A wrong Base is a 409 naming the node.
	s, w, _, ctr = setup()
	bad := tree.Edit{Op: tree.OpText, Page: start.ID, Node: hello, Was: []*tree.Node{tree.Text("Hello.")}, Now: []*tree.Node{tree.Text("x")}, Base: "0000000000000000"}
	wantRefusal(t, applyDirectEdits(s, w, []tree.Edit{bad}, ctr), 409, "edit 1 (text)", hello)
	if w.touched {
		t.Error("a refused edit changed the goal")
	}
	wantRefusal(t, applyDirectEdits(s, w, []tree.Edit{{Op: tree.OpDelete, Page: start.ID, Node: "n99999"}}, ctr), 409, "n99999")

	// Nav edits land in w.Nav with Base NavHash(BaseNav).
	s, w, _, ctr = setup()
	nav := tree.Edit{Op: tree.OpNav, Book: "help", Nav: []books.NavEntry{{Page: start.ID}, {Page: other}}}
	if err := applyDirectEdits(s, w, []tree.Edit{nav}, ctr); err != nil {
		t.Fatal(err)
	}
	if len(w.Nav) != 1 || w.Nav[0].Base != books.NavHash(s.BaseNav("", "help")) || len(w.Nav[0].Nav) != 2 {
		t.Errorf("Nav = %+v", w.Nav)
	}
	nav.Nav = []books.NavEntry{{Page: start.ID}}
	if err := applyDirectEdits(s, w, []tree.Edit{nav}, ctr); err != nil {
		t.Fatal(err)
	}
	if len(w.Nav) != 1 || len(w.Nav[0].Nav) != 1 {
		t.Errorf("a second nav edit on the book: Nav = %+v", w.Nav)
	}
	// An entry with no id gets a fresh one, and keeps it in the next nav
	// edit; an id Jam didn't give this nav, or one on two entries, is refused.
	nav.Nav = []books.NavEntry{{Page: start.ID}, {Title: "Usage", Children: []books.NavEntry{{Page: other}}}}
	if err := applyDirectEdits(s, w, []tree.Edit{nav}, ctr); err != nil {
		t.Fatal(err)
	}
	given := w.Nav[0].Nav
	if given[0].ID == "" || given[1].ID == "" || given[1].Children[0].ID == "" || given[0].ID == given[1].ID || given[1].ID == given[1].Children[0].ID {
		t.Fatalf("nav ids = %+v; want fresh, distinct ids", given)
	}
	if nav.Nav[1].ID != "" {
		t.Errorf("applyDirectEdits changed the edit it was given: %+v", nav.Nav)
	}
	moved := []books.NavEntry{given[1], given[0]}
	if err := applyDirectEdits(s, w, []tree.Edit{{Op: tree.OpNav, Book: "help", Nav: moved}}, ctr); err != nil {
		t.Fatal(err)
	}
	if got := w.Nav[0].Nav; got[0].ID != given[1].ID || got[1].ID != given[0].ID || got[0].Children[0].ID != given[1].Children[0].ID {
		t.Errorf("nav ids after a move = %+v; want %+v's kept", got, given)
	}
	wantRefusal(t, applyDirectEdits(s, w, []tree.Edit{{Op: tree.OpNav, Book: "help", Nav: []books.NavEntry{{ID: given[0].ID, Page: start.ID}, {ID: given[0].ID, Title: "x"}}}}, ctr), 422, given[0].ID)
	// The counter is ahead of every id it gave: n900 is one it hasn't.
	wantRefusal(t, applyDirectEdits(s, w, []tree.Edit{{Op: tree.OpNav, Book: "help", Nav: []books.NavEntry{{ID: "n900", Page: start.ID}, {}}}}, ctr), 422, "n900")
	wantRefusal(t, applyDirectEdits(s, w, []tree.Edit{{Op: tree.OpNav, Book: "help", Nav: []books.NavEntry{{Page: "p999"}}}}, ctr), 422, "p999")
	// An entry naming no page and no URL, with no title, places nothing
	// (COV-1005's nav edit lost every page id this way): refused, at any depth.
	wantRefusal(t, applyDirectEdits(s, w, []tree.Edit{{Op: tree.OpNav, Book: "help", Nav: []books.NavEntry{{Page: start.ID, Children: []books.NavEntry{{}}}}}}, ctr), 422, "names no page and no url")
	wantRefusal(t, applyDirectEdits(s, w, []tree.Edit{{Op: tree.OpNav, Book: "help", Nav: []books.NavEntry{{Children: []books.NavEntry{{Page: start.ID}}}}}}, ctr), 422, "names no page and no url")
	wantRefusal(t, applyDirectEdits(s, w, []tree.Edit{{Op: tree.OpNav, Book: "nope"}}, ctr), 422, "no book")
	wantRefusal(t, applyDirectEdits(s, w, []tree.Edit{{Op: tree.OpNav, Book: "help", Base: "1111111111111111"}}, ctr), 409, "nav of help")

	// move-page is gone: a move is a nav edit.
	s, w, start, ctr = setup()
	wantRefusal(t, applyDirectEdits(s, w, []tree.Edit{{Op: "move-page", Page: start.ID, Book: "help", Path: "x.md"}}, ctr), 422, "a move is a nav edit")
	if len(diffOf(w)) != 0 {
		t.Errorf("a refused move-page changed the tree")
	}

	// add-file lands in w.Files, and a second on the path replaces it.
	s, w, _, ctr = setup()
	file := func(data string) tree.Edit {
		return tree.Edit{Op: tree.OpAddFile, Path: "help/images/x.png", Data: base64.StdEncoding.EncodeToString([]byte(data))}
	}
	if err := applyDirectEdits(s, w, []tree.Edit{file("one")}, ctr); err != nil {
		t.Fatal(err)
	}
	if err := applyDirectEdits(s, w, []tree.Edit{file("two"), {Op: tree.OpAddFile, Path: "help/images/y.png", Data: file("y").Data}}, ctr); err != nil {
		t.Fatal(err)
	}
	if len(w.Files) != 2 || w.Files[0].Data != file("two").Data || w.Files[1].Path != "help/images/y.png" {
		t.Errorf("Files = %+v", w.Files)
	}
	wantRefusal(t, applyDirectEdits(s, w, []tree.Edit{{Op: tree.OpAddFile, Path: "help/a.png", Data: "!!"}}, ctr), 422, "base64")
	wantRefusal(t, applyDirectEdits(s, w, []tree.Edit{{Op: tree.OpAddFile, Path: "nobook/a.png"}}, ctr), 422)
	wantRefusal(t, applyDirectEdits(s, w, []tree.Edit{{Op: tree.OpAddFile, Path: "help/a.md"}}, ctr), 422, "add-page")
}

func TestTreeOpsPages(t *testing.T) {
	s, w, pages, ctr := opsFixture(t, "# Start\n\nHello.\n")
	start := pages[0]
	// add-page takes the book and the text; the title is the first heading,
	// and Jam makes the stored path from the page's id.
	if err := applyTreeOps(s, w, []TreeOp{{Op: "add-page", Book: "help", Text: strp("# New\n\nBody.\n")}}, ctr); err != nil {
		t.Fatal(err)
	}
	var added *tree.Page
	for id, p := range w.Goal {
		if id != start.ID {
			added = p
		}
	}
	if added == nil || !strings.HasPrefix(added.ID, "p") || added.Book != "help" || added.Title != "New" {
		t.Fatalf("added page = %+v", added)
	}
	if edits := diffOf(w); len(edits) != 1 || edits[0].Op != tree.OpAddPage || edits[0].Book != "help" || edits[0].Page != added.ID {
		t.Errorf("Diff = %+v", edits)
	}
	// A second page with the same title is a page of its own.
	if err := applyTreeOps(s, w, []TreeOp{{Op: "add-page", Book: "help", Text: strp("# New\n")}}, ctr); err != nil {
		t.Fatal(err)
	}
	if len(w.Goal) != 3 {
		t.Errorf("goal has %d pages; want 3", len(w.Goal))
	}
	wantRefusal(t, applyTreeOps(s, w, []TreeOp{{Op: "add-page", Path: "help/new.md"}}, ctr), 422, "add-page takes book, not path")
	wantRefusal(t, applyTreeOps(s, w, []TreeOp{{Op: "add-page", Text: strp("# X\n")}}, ctr), 422, "needs book")
	wantRefusal(t, applyTreeOps(s, w, []TreeOp{{Op: "add-page", Book: "nobook"}}, ctr), 422, "no book nobook")

	// move-page is gone: a page's place is its book's nav.
	wantRefusal(t, applyTreeOps(s, w, []TreeOp{{Op: "move-page", Page: start.ID, Path: "help/guide/start.md"}}, ctr), 422, "op 1 (move-page)", "a move is a nav edit")

	// The find ops and remove-page take a page id, not a path.
	wantRefusal(t, applyTreeOps(s, w, []TreeOp{{Op: "remove-page", Page: "help/start.md"}}, ctr), 422, "no page help/start.md")

	// remove-page.
	if err := applyTreeOps(s, w, []TreeOp{{Op: "remove-page", Page: start.ID}}, ctr); err != nil {
		t.Fatal(err)
	}
	if _, ok := w.Goal[start.ID]; ok {
		t.Error("remove-page left the page")
	}
	wantRefusal(t, applyTreeOps(s, w, []TreeOp{{Op: "remove-page", Page: start.ID}}, ctr), 422, "no page")
}

func TestTreeOpsFrontAndFields(t *testing.T) {
	s, w, pages, ctr := opsFixture(t, "# Start\n")
	id := pages[0].ID
	if err := applyTreeOps(s, w, []TreeOp{{Op: "front", Page: id, Field: "summary", Text: strp("x")}}, ctr); err != nil {
		t.Fatal(err)
	}
	if got := w.Goal[id].Front; !reflect.DeepEqual(got, []tree.Field{{Key: "summary", Value: "x"}}) {
		t.Errorf("Front = %+v", got)
	}
	if len(s.AsIs[id].Front) != 0 {
		t.Error("front changed the base page")
	}
	if err := applyTreeOps(s, w, []TreeOp{{Op: "front", Page: id, Field: "summary"}}, ctr); err != nil {
		t.Fatal(err)
	}
	if len(w.Goal[id].Front) != 0 {
		t.Errorf("Front = %+v, want none", w.Goal[id].Front)
	}
	wantRefusal(t, applyTreeOps(s, w, []TreeOp{{Op: "front", Page: id}}, ctr), 422, "field")

	after := []string{"ACME-1"}
	ops := []TreeOp{{Op: "fields", Title: strp("T"), Changelog: strp("C"), After: &after}}
	if err := applyTreeOps(s, w, ops, ctr); err != nil {
		t.Fatal(err)
	}
	if w.Title != "T" || w.Changelog != "C" || !reflect.DeepEqual(w.After, after) {
		t.Errorf("fields = %q %q %v", w.Title, w.Changelog, w.After)
	}
	wantRefusal(t, applyTreeOps(s, w, []TreeOp{{Op: "fields"}}, ctr), 422, "needs title")
	wantRefusal(t, applyTreeOps(s, w, []TreeOp{{Op: "fly"}}, ctr), 422, `unknown op "fly"`)
}

func TestTreeOpsRefuseIn(t *testing.T) {
	s, w, pages, ctr := opsFixture(t, "# Start\n\nHello.\n")
	op := TreeOp{Op: "change", Page: pages[0].ID, Find: "Hello", Text: strp("Hi"), In: "B"}
	err := applyTreeOps(s, w, []TreeOp{op}, ctr)
	wantRefusal(t, err, 422, "op 1 (change): in isn't used on the block model: edit the goal pages, which hold B's changes")
}

func TestTreeOpsValidate(t *testing.T) {
	s, w, pages, ctr := opsFixture(t, "# Start\n\nHello.\n")
	start := pages[0]
	video := &tree.Node{Type: "video", Attrs: map[string]any{"id": "n800"}}
	bad := tree.Edit{Op: tree.OpInsert, Page: start.ID, After: blockWith(t, start, "Hello."), Content: video}
	err := applyDirectEdits(s, w, []tree.Edit{bad}, ctr)
	wantRefusal(t, err, 422, "edit 1 (insert)")
	if w.touched || len(diffOf(w)) != 0 {
		t.Error("a refused edit changed the goal")
	}
}

func TestWithoutTags(t *testing.T) {
	tests := []struct{ name, md, want string }{
		{"heading", "## Statuses {#n12}\n", "## Statuses\n"},
		{"paragraph", "Text that\nwraps. {#n13}\n", "Text that\nwraps.\n"},
		{"term", "Term {#n14}\n: {#n15} An outside service. {#n16}\n", "Term\n: An outside service.\n"},
		{"table", "<!-- {#n9} -->\n| {#n23} Blocked {#n24} | Waiting {#n25} |\n|---|---|\n| a {#n26} | b {#n27} |\n", "| Blocked | Waiting |\n|---|---|\n| a | b |\n"},
		{"items", "* {#n12} Install it. {#n13}\n* [x] {#n14} Done. {#n15}\n", "* Install it.\n* [x] Done.\n"},
		{"quote", "> {#n7} Quoted. {#n8}\n", "> Quoted.\n"},
		{"footnote", "[^1]: {#n17} See there. {#n18}\n", "[^1]: See there.\n"},
		{"note", ":::note{#n9}\nx {#n3}\n:::\n", ":::note\nx\n:::\n"},
		{"code info", "```yaml {#n30}\na: 1 {#n31}\n```\n", "```yaml\na: 1 {#n31}\n```\n"},
		{"code no info", "``` {#n30}\nb\n```\n", "```\nb\n```\n"},
		{"image", "![Alt](images/x.png) {#n31}\n", "![Alt](images/x.png)\n"},
		{"escaped", "A \\{#n5} b. {#n6}\n", "A \\{#n5} b.\n"},
		{"code span", "Use `{#n5}` and `x {#n6}` here. {#n7}\n", "Use `{#n5}` and `x {#n6}` here.\n"},
		{"comment in quote", "> <!-- {#n9} -->\n> * a {#n1}\n", "> \n> * a\n"},
		{"rule", "<!-- {#n9} -->\n---\n", "---\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			plain, at := withoutTags(tc.md)
			if plain != tc.want {
				t.Errorf("plain = %q, want %q", plain, tc.want)
			}
			if len(at) != len(plain) {
				t.Fatalf("at has %d offsets for %d bytes", len(at), len(plain))
			}
			for i := range plain {
				if tc.md[at[i]] != plain[i] {
					t.Fatalf("at[%d] = %d points at %q, not %q", i, at[i], tc.md[at[i]], plain[i])
				}
			}
		})
	}
}

// failedIDs is an allocator whose store failed: Next answers "".
type failedIDs struct{}

func (failedIDs) Next() string { return "" }
func (failedIDs) Err() error   { return errors.New("store down") }

// A direct add-page takes the book and the doc: Jam gives the page its id
// and its stored path, and refuses a path.
func TestTreeDirectAddPageByBook(t *testing.T) {
	s, w, pages, ctr := opsFixture(t, "# Start\n\nHello.\n")
	doc := &tree.Node{Type: tree.TypeDoc, Content: []*tree.Node{{Type: tree.TypeHeading, Attrs: map[string]any{"level": float64(1)}, Content: []*tree.Node{tree.Text("New")}}}}
	if err := applyDirectEdits(s, w, []tree.Edit{{Op: tree.OpAddPage, Book: "help", Content: doc}}, ctr); err != nil {
		t.Fatal(err)
	}
	var added *tree.Page
	for id, p := range w.Goal {
		if id != pages[0].ID {
			added = p
		}
	}
	if added == nil || added.Book != "help" || added.Title != "New" || added.Doc.Content[0].ID() == "" {
		t.Fatalf("added page = %+v", added)
	}
	wantRefusal(t, applyDirectEdits(s, w, []tree.Edit{{Op: tree.OpAddPage, Book: "help", Path: "x.md", Content: doc}}, ctr), 422, "edit 1 (add-page)", "takes book, not path")
	wantRefusal(t, applyDirectEdits(s, w, []tree.Edit{{Op: tree.OpAddPage, Book: "nope", Content: doc}}, ctr), 422, "no book nope")
}

// A failed id allocation is an error, not a panic.
func TestTreeAddPageFailedIDs(t *testing.T) {
	s, w, _, _ := opsFixture(t, "# Start\n\nHello.\n")
	err := applyDirectEdits(s, w, []tree.Edit{{Op: tree.OpAddPage, Book: "help"}}, failedIDs{})
	if err == nil || !strings.Contains(err.Error(), "store down") {
		t.Errorf("direct add-page = %v; want the store's error", err)
	}
	s, w, _, _ = opsFixture(t, "# Start\n\nHello.\n")
	if err := applyTreeOps(s, w, []TreeOp{{Op: "add-page", Book: "help", Text: strp("# New\n\nBody.\n")}}, failedIDs{}); err == nil || !strings.Contains(err.Error(), "store down") {
		t.Errorf("add-page op = %v; want the store's error", err)
	}
}

// A direct insert whose content reuses a block's id is refused (decision 9).
func TestTreeDirectInsertReusedID(t *testing.T) {
	s, w, pages, ctr := opsFixture(t, "# Start\n\nHello.\n")
	start := pages[0]
	head := start.Doc.Content[0].ID()
	hello := start.Doc.Content[1].ID()
	err := applyDirectEdits(s, w, []tree.Edit{{Op: tree.OpInsert, Page: start.ID, After: hello, Content: idPara(head, "Again.")}}, ctr)
	wantRefusal(t, err, 422, "already in use")
}
