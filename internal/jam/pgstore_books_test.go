//go:build integration

package jam

import (
	"context"
	"testing"

	"github.com/aethons-tools/cove/internal/books"
	"github.com/aethons-tools/cove/internal/books/bookstest"
)

// TestPgBookStore runs the books.Store contract suite on Postgres.
func TestPgBookStore(t *testing.T) {
	s := openPgForUnits(t)
	bookstest.Run(t, func(t *testing.T) books.Store {
		if err := s.TruncateAllForTest(context.Background()); err != nil {
			t.Fatal(err)
		}
		return NewPgBookStore(s.Pool(), bookstest.AsIs)
	})
}
