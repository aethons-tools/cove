package bookstest

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/tree"
)

// FileLinkStores is a store that moves file links to the book's root.
type FileLinkStores interface {
	Stores
	books.FileLinksMigrator
}

// fileLinkPage is a page made from md at path in help, its ids from ids. A
// relative file link stays as written, as Jam stored it before COV-1080.
func fileLinkPage(t *testing.T, id, path, md string, ids *tree.Counter) tree.Page {
	t.Helper()
	p, _ := tree.FromMarkdown("help", path, md, ids, nil) // a ../ link is a dead-link info
	if p == nil {
		t.Fatalf("FromMarkdown(%s) failed", path)
	}
	p.ID, p.Label = id, ""
	return *p
}

// Hrefs is the href of each link and title link under n, in order.
func Hrefs(n *tree.Node) []string {
	if n == nil {
		return nil
	}
	var out []string
	if n.Type == tree.TypeTitleLink {
		out = append(out, n.AttrString("href"))
	}
	for _, m := range n.Marks {
		if m.Type == tree.MarkLink {
			h, _ := m.Attrs["href"].(string)
			out = append(out, h)
		}
	}
	for _, c := range n.Content {
		out = append(out, Hrefs(c)...)
	}
	return out
}

// RunFileLinks checks a store's MoveFileLinksToRoot (books.md, "File links
// from the book's root"): mark marks a project's tree as stored before
// COV-1080. A nested page's ../attachments/x.html link moves to
// attachments/x.html in the page, its revision and an open request's edits,
// whose bases still match, so the request applies; a page at the root and
// an unmarked project don't change; and a second call moves nothing.
func RunFileLinks(t *testing.T, newStore func(t *testing.T) FileLinkStores, mark func(t *testing.T, s FileLinkStores, project string)) {
	ctx := context.Background()
	s := newStore(t)
	ids := &tree.Counter{N: 10}
	const nested = "# Books\n\nGet [the page](../attachments/x.html) and [the guide](guide.pdf?v=1#p).\n\nSee [y](../attachments/y.html).\n"
	pages := func() []tree.Page {
		ids.N = 10
		return []tree.Page{
			fileLinkPage(t, "p1", "concepts/books.md", nested, ids),
			fileLinkPage(t, "p2", "start.md", "# Start\n\nGet [x](attachments/x.html), [o](../out.pdf) and [w](https://x.test/w.pdf).\n", ids),
			fileLinkPage(t, "p3", "deep/gone.md", "# Gone\n\n[](z.pdf)\n", ids),
		}
	}
	ps := pages()
	asIs := tree.Pages{}
	for i := range ps {
		asIs[ps[i].ID] = &ps[i]
	}
	books1 := []books.TreeBook{{Folder: "help", Name: "help", Title: "Help", Nav: []books.NavEntry{{Page: "p1"}, {Page: "p2"}, {Page: "p3"}}}}
	get, see := ps[0].Doc.Content[1], ps[0].Doc.Content[2]
	added := fileLinkPage(t, "p9", "deep/new.md", "# New\n\n[k](../k.pdf)\n", &tree.Counter{N: 900})
	inserted := fileLinkPage(t, "p8", "x.md", "[n](n.pdf)\n", &tree.Counter{N: 800}).Doc.Content[0]
	now := append(slices.Clone(get.Content), &tree.Node{Type: tree.TypeText, Text: " Also "},
		&tree.Node{Type: tree.TypeText, Text: "this", Marks: []tree.Mark{{Type: tree.MarkLink, Attrs: map[string]any{"href": "../files/new.pdf", "title": nil, "fragment": nil}}}})
	edits := []tree.Edit{
		tree.FillBase(asIs, tree.Edit{Op: tree.OpText, Page: "p1", Node: get.ID(), Now: now}),
		tree.FillBase(asIs, tree.Edit{Op: tree.OpDelete, Page: "p1", Node: see.ID()}),
		tree.FillBase(asIs, tree.Edit{Op: tree.OpRemovePage, Page: "p3"}),
		{Op: tree.OpInsert, Page: "p1", After: get.ID(), Content: inserted},
		{Op: tree.OpAddPage, Page: "p9", Book: "help", Path: "deep/new.md", Content: added.Doc},
	}
	if _, probs := tree.Apply(asIs, edits); len(probs) > 0 {
		t.Fatalf("the edits don't apply before the move: %+v", probs)
	}
	for _, prj := range []string{"prj_a", "prj_b"} {
		replace(t, s, prj, fixture("c1"), true)
		rs := []books.TreeRequest{{ID: "COV-1", Unit: "wrk_1", Title: "One", Base: 1, State: books.Approved, Version: 1, Edits: edits}}
		if err := s.SwitchToTree(ctx, prj, books1, pages(), nil, rs); err != nil {
			t.Fatalf("SwitchToTree: %v", err)
		}
	}
	mark(t, s, "prj_a")

	moved, err := s.MoveFileLinksToRoot(ctx)
	if err != nil || !slices.Equal(moved, []string{"prj_a"}) {
		t.Fatalf("MoveFileLinksToRoot = %v, %v; want [prj_a]", moved, err)
	}
	wantPages := map[string][]string{
		"p1": {"attachments/x.html", "concepts/guide.pdf?v=1#p", "attachments/y.html"},
		"p2": {"attachments/x.html", "../out.pdf", "https://x.test/w.pdf"},
		"p3": {"deep/z.pdf"},
	}
	check := func(when string) {
		t.Helper()
		at1, err := s.TreePagesAt(ctx, "prj_a", 1)
		if err != nil {
			t.Fatal(err)
		}
		held, err := s.TreePages(ctx, "prj_a", "help")
		if err != nil {
			t.Fatal(err)
		}
		for _, set := range [][]tree.Page{held, at1} {
			for _, p := range set {
				if got := Hrefs(p.Doc); !reflect.DeepEqual(got, wantPages[p.ID]) {
					t.Errorf("%s: page %s links = %q; want %q", when, p.ID, got, wantPages[p.ID])
				}
			}
		}
		r, err := s.TreeRequest(ctx, "prj_a", "COV-1")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, e := range r.Edits {
			for _, n := range append(append([]*tree.Node{e.Content}, e.Was...), e.Now...) {
				got = append(got, Hrefs(n)...)
			}
		}
		want := []string{"attachments/x.html", "concepts/guide.pdf?v=1#p", "attachments/x.html", "concepts/guide.pdf?v=1#p", "files/new.pdf", "concepts/n.pdf", "k.pdf"}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: the request's links = %q; want %q", when, got, want)
		}
		base := tree.Pages{}
		for i := range held {
			base[held[i].ID] = &held[i]
		}
		goal, probs := tree.Apply(base, r.Edits)
		if len(probs) > 0 {
			t.Fatalf("%s: the request doesn't apply after the move: %+v", when, probs)
		}
		if got := Hrefs(goal["p1"].Doc); !reflect.DeepEqual(got, []string{"attachments/x.html", "concepts/guide.pdf?v=1#p", "files/new.pdf", "concepts/n.pdf"}) {
			t.Errorf("%s: p1 after the request = %q", when, got)
		}
	}
	check("after the move")

	if moved, err := s.MoveFileLinksToRoot(ctx); err != nil || len(moved) > 0 {
		t.Errorf("a second MoveFileLinksToRoot = %v, %v; want nothing", moved, err)
	}
	check("after a second move")

	other, err := s.TreePages(ctx, "prj_b", "help")
	if err != nil {
		t.Fatal(err)
	}
	if got := Hrefs(other[0].Doc); !reflect.DeepEqual(got, []string{"../attachments/x.html", "guide.pdf?v=1#p", "../attachments/y.html"}) {
		t.Errorf("an unmarked project's page changed: %q", got)
	}
}
