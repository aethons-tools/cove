package jam

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/books/tree"
)

const treeStart = "# Start\n\nHello.\n\nSign in first.\n"

// newTreeFixture is newReqFixture with acme's books switched to the block
// model (the marks request COV-1 stays as the rollback copy), and
// f.rq.Trees set.
func newTreeFixture(t *testing.T) *reqFixture {
	t.Helper()
	return newTreeFixtureWith(t)
}

// treeStartID is the id of the tree fixture's start.md, the first its counter gives.
const treeStartID = "p1"

// newTreeFixtureWith is newTreeFixture with requests stored in the switch.
func newTreeFixtureWith(t *testing.T, requests ...books.TreeRequest) *reqFixture {
	t.Helper()
	f := newReqFixture(t)
	f.rq.Trees = f.books
	pg, probs := tree.FromMarkdown("help", "start.md", treeStart, &tree.Counter{}, nil)
	if pg == nil || len(probs) > 0 {
		t.Fatalf("FromMarkdown: %v", probs)
	}
	start := *pg
	if start.ID != treeStartID {
		t.Fatalf("start's id = %s; want %s", start.ID, treeStartID)
	}
	start.Label = "help/start"
	bk := []books.TreeBook{{Folder: "help", Name: "help", Title: "Help", Label: "help/", Nav: []books.NavEntry{{Page: start.ID, Title: "Start"}}}}
	if err := f.books.SwitchToTree(context.Background(), string(f.project.ID), bk, []tree.Page{start}, nil, requests); err != nil {
		t.Fatal(err)
	}
	return f
}

// treePage is the stored page at path.
func (f *reqFixture) treePage(path string) tree.Page {
	f.t.Helper()
	pgs, err := f.books.TreePages(context.Background(), string(f.project.ID), "help")
	if err != nil {
		f.t.Fatal(err)
	}
	for _, p := range pgs {
		if p.Path == path {
			return p
		}
	}
	f.t.Fatalf("no page %s", path)
	return tree.Page{}
}

// nodeOf is the id of the block of page path whose text is text.
func (f *reqFixture) nodeOf(path, text string) string {
	f.t.Helper()
	var find func(n *tree.Node) string
	find = func(n *tree.Node) string {
		if n == nil {
			return ""
		}
		if n.ID() != "" && tree.PlainText(n) == text {
			// prefer the innermost block
			for _, c := range n.Content {
				if id := find(c); id != "" {
					return id
				}
			}
			return n.ID()
		}
		for _, c := range n.Content {
			if id := find(c); id != "" {
				return id
			}
		}
		return ""
	}
	if id := find(f.treePage(path).Doc); id != "" {
		return id
	}
	f.t.Fatalf("no block %q in %s", text, path)
	return ""
}

func TestBooksModel(t *testing.T) {
	ctx := context.Background()
	if m, err := BooksModel(ctx, nil, "x"); err != nil || m != ModelNone {
		t.Fatalf("nil trees: %q %v", m, err)
	}
	f := newReqFixture(t)
	if m, err := BooksModel(ctx, f.books, string(f.project.ID)); err != nil || m != books.ModelMarks {
		t.Fatalf("marks project: %q %v", m, err)
	}
	if m, err := BooksModel(ctx, f.books, "nope"); err != nil || m != ModelNone {
		t.Fatalf("unknown project: %q %v", m, err)
	}
	g := newTreeFixture(t)
	if m, err := BooksModel(ctx, g.books, string(g.project.ID)); err != nil || m != books.ModelTree {
		t.Fatalf("tree project: %q %v", m, err)
	}
	if got, err := g.rq.model(ctx, g.project); err != nil || got != books.ModelTree {
		t.Fatalf("rq.model: %q %v", got, err)
	}
	if errNotTree.Status != 409 || errNotTree.Msg != errNotTreeText {
		t.Fatalf("errNotTree: %+v", errNotTree)
	}
}

func TestModelRequestsReadsTheModel(t *testing.T) {
	ctx := context.Background()
	f := newTreeFixture(t)
	p := string(f.project.ID)
	if _, err := f.books.CreateTreeRequest(ctx, p, books.TreeRequest{ID: "ACME-7", Unit: string(f.unit.ID), Title: "Seven", Changelog: "Sevens"}); err != nil {
		t.Fatal(err)
	}
	m := f.rq.specs()
	if _, err := m.Request(ctx, p, "COV-1"); !errors.Is(err, books.ErrNotFound) {
		t.Fatalf("Request COV-1 = %v, want ErrNotFound", err)
	}
	r, err := m.Request(ctx, p, "ACME-7")
	if err != nil || r.State != books.Draft {
		t.Fatalf("Request ACME-7 = %+v %v", r, err)
	}
	if s, err := m.Spec(ctx, p, string(f.unit.ID)); err != nil || s.ID != "ACME-7" {
		t.Fatalf("Spec = %+v %v", s, err)
	}
	if r, err := m.SetRequestState(ctx, p, "ACME-7", books.Proposed); err != nil || r.State != books.Proposed {
		t.Fatalf("SetRequestState = %+v %v", r, err)
	}
	if tr, _ := f.books.TreeRequest(ctx, p, "ACME-7"); tr.State != books.Proposed {
		t.Fatalf("tree request state %q", tr.State)
	}
	// the marks COV-1 is unchanged (read it through the marks mover).
	old, err := f.books.Request(ctx, p, "COV-1")
	if err != nil || old.State == books.Proposed {
		t.Fatalf("marks COV-1 = %+v %v", old, err)
	}
}

func TestTreeRequestAsRequestKeepsTitle(t *testing.T) {
	tr := books.TreeRequest{ID: "ACME-7", Unit: "u1", Title: "Seven: a title", Changelog: "Sevens", After: []string{"ACME-3"}, State: books.Proposed, Version: 4, Author: "user:ada"}
	rq := TreeRequestAsRequest(tr)
	if rq.ID != "ACME-7" || rq.Unit != "u1" || rq.State != books.Proposed || rq.Version != 4 || rq.Author != "user:ada" || len(rq.Files) != 0 {
		t.Fatalf("fields: %+v", rq)
	}
	mr, probs := anchors.ParseMarkRequest(rq.ID, string(rq.Config))
	if mr == nil || len(probs) > 0 {
		t.Fatalf("parse: %v", probs)
	}
	if mr.Title != tr.Title || mr.Changelog != tr.Changelog || len(mr.After) != 1 || mr.After[0] != "ACME-3" {
		t.Fatalf("parsed %+v", mr)
	}
}

type countingIDs struct {
	books.TreeStore
	calls int
}

func (c *countingIDs) NextIDs(ctx context.Context, project string, n int) ([]string, error) {
	c.calls++
	return c.TreeStore.NextIDs(ctx, project, n)
}

func TestTreeIDsBatches(t *testing.T) {
	f := newTreeFixture(t)
	cs := &countingIDs{TreeStore: f.books}
	ids := newTreeIDs(context.Background(), cs, string(f.project.ID))
	seen := map[string]bool{}
	for i := 0; i < 65; i++ {
		id := ids.Next()
		if !strings.HasPrefix(id, "n") || seen[id] {
			t.Fatalf("id %d = %q (dup or bad)", i, id)
		}
		seen[id] = true
	}
	if ids.Err() != nil || cs.calls != 2 {
		t.Fatalf("err %v, NextIDs calls %d, want 2", ids.Err(), cs.calls)
	}
	bad := newTreeIDs(context.Background(), f.books, "nope")
	if bad.Next() != "" || bad.Err() == nil || bad.Next() != "" {
		t.Fatal("a failed allocation should leave \"\" and an error")
	}
}
