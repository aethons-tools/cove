//go:build integration

package jam

import (
	"context"
	"testing"

	"github.com/aethons-tools/cove/internal/books/bookstest"
)

func TestPgBookTreeStore(t *testing.T) {
	s := openPgForUnits(t)
	bookstest.RunTree(t, func(t *testing.T) bookstest.Stores {
		if err := s.TruncateAllForTest(context.Background()); err != nil {
			t.Fatal(err)
		}
		return NewPgBookStore(s.Pool(), bookstest.AsIs)
	})
}

// SwitchToTree stores a project's page aliases, and the lookups find them.
func TestPgPageAliases(t *testing.T) {
	s := openPgForUnits(t)
	bookstest.RunPageAliases(t, func(t *testing.T) bookstest.Stores {
		if err := s.TruncateAllForTest(context.Background()); err != nil {
			t.Fatal(err)
		}
		return NewPgBookStore(s.Pool(), bookstest.AsIs)
	})
}
