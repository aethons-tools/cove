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

// 0046_book_page_aliases.sql fills book_page_aliases from the pages as they
// are: run it again, as an upgrade does, on a project already on the block
// model.
func TestPgPageAliasesMigration(t *testing.T) {
	s := openPgForUnits(t)
	bookstest.RunPageAliases(t, func(t *testing.T) bookstest.Stores {
		return NewPgBookStore(s.Pool(), bookstest.AsIs)
	}, func(t *testing.T, _ bookstest.Stores, _ string) {
		ctx := context.Background()
		sql, err := migrationFiles.ReadFile("migrations/0046_book_page_aliases.sql")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Pool().Exec(ctx, `DROP TABLE book_page_aliases`); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Pool().Exec(ctx, string(sql)); err != nil {
			t.Fatalf("0046_book_page_aliases.sql: %v", err)
		}
	})
}

// 0050_books_page_relative_file_links.sql marks the projects already on the
// block model; MoveFileLinksToRoot moves their file links once.
func TestPgFileLinksMigration(t *testing.T) {
	s := openPgForUnits(t)
	bookstest.RunFileLinks(t, func(t *testing.T) bookstest.FileLinkStores {
		if err := s.TruncateAllForTest(context.Background()); err != nil {
			t.Fatal(err)
		}
		return NewPgBookStore(s.Pool(), bookstest.AsIs)
	}, func(t *testing.T, _ bookstest.FileLinkStores, project string) {
		if _, err := s.Pool().Exec(context.Background(), `UPDATE book_sets SET page_relative_file_links = true WHERE project_id = $1`, project); err != nil {
			t.Fatal(err)
		}
	})
}
