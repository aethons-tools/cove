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
