package jam

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/bookstest"
	"github.com/aethons-tools/cove/internal/books/tree"
)

// A project stored before COV-1080 holds a nested page's file link as
// ../attachments/x.html. Once its file links move to the book's root, the
// page links attachments/x.html, and an open request written before the move,
// which rewords the link's paragraph and deletes another holding a link,
// still lands, without a redo.
func TestTreeLandAfterFileLinksMove(t *testing.T) {
	f := newReqFixture(t)
	f.rq.Trees = f.books
	ctx, project := context.Background(), string(f.project.ID)
	src := "# Books\n\nGet [the page](../attachments/x.html).\n\nSee [y](../attachments/y.html).\n"
	p, _ := tree.FromMarkdown("help", "concepts/books.md", src, &tree.Counter{}, nil) // a ../ link: a dead-link info
	pg := *p
	bk := []books.TreeBook{{Folder: "help", Name: "help", Title: "Help", Label: "help/", Nav: []books.NavEntry{{Page: pg.ID}}}}
	if err := f.books.SwitchToTree(ctx, project, bk, []tree.Page{pg}, nil, nil); err != nil {
		t.Fatal(err)
	}
	f.treeReq("A", nil, f.treeEdits("concepts/books.md", func(d *tree.Node) {
		d.Content[1].Content = append(d.Content[1].Content, tree.Text(" Read it first."))
		d.Content = d.Content[:2]
	}))
	f.rq.recheck(ctx, f.project)
	if err := f.books.MarkFileLinksPageRelative(project); err != nil {
		t.Fatal(err)
	}

	if moved, err := f.books.MoveFileLinksToRoot(ctx); err != nil || !slices.Equal(moved, []string{project}) {
		t.Fatalf("MoveFileLinksToRoot = %v, %v", moved, err)
	}
	if got := bookstest.Hrefs(f.treePage("concepts/books.md").Doc); !reflect.DeepEqual(got, []string{"attachments/x.html", "attachments/y.html"}) {
		t.Errorf("links after the move = %q", got)
	}
	if moved, err := f.books.MoveFileLinksToRoot(ctx); err != nil || len(moved) > 0 {
		t.Errorf("a second move = %v, %v; want nothing", moved, err)
	}

	f.landTree("A")
	if got := f.treeRequest("A").State; got != books.Applied {
		t.Fatalf("state = %s; want applied: %+v", got, f.treeRequest("A").Check)
	}
	landed := f.treePage("concepts/books.md")
	if got, want := tree.PlainText(landed.Doc), "Books Get the page. Read it first."; got != want {
		t.Errorf("text = %q; want %q", got, want)
	}
	if got := bookstest.Hrefs(landed.Doc); !reflect.DeepEqual(got, []string{"attachments/x.html"}) {
		t.Errorf("links after landing = %q", got)
	}
}
