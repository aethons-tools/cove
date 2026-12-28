package books_test

import (
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/bookstest"
)

func TestMem(t *testing.T) {
	bookstest.Run(t, func(*testing.T) books.Store { return books.NewMem(bookstest.AsIs) })
}

func TestMemTree(t *testing.T) {
	bookstest.RunTree(t, func(*testing.T) bookstest.Stores { return books.NewMem(bookstest.AsIs) })
}

func TestMemPageAliases(t *testing.T) {
	bookstest.RunPageAliases(t, func(*testing.T) bookstest.Stores { return books.NewMem(bookstest.AsIs) },
		func(t *testing.T, s bookstest.Stores, project string) {
			if err := s.(*books.Mem).FillPageAliases(project); err != nil {
				t.Fatal(err)
			}
		})
}

func TestMemFileLinks(t *testing.T) {
	bookstest.RunFileLinks(t, func(*testing.T) bookstest.FileLinkStores { return books.NewMem(bookstest.AsIs) },
		func(t *testing.T, s bookstest.FileLinkStores, project string) {
			if err := s.(*books.Mem).MarkFileLinksPageRelative(project); err != nil {
				t.Fatal(err)
			}
		})
}
