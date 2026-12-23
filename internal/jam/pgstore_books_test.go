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

// ReplaceChecked stores an import and its Check in one transaction: a
// Check that fails to save leaves the import unstored.
func TestPgBookStoreReplaceCheckedIsOneStep(t *testing.T) {
	ctx := context.Background()
	s := openPgForUnits(t)
	if err := s.TruncateAllForTest(ctx); err != nil {
		t.Fatal(err)
	}
	bs := NewPgBookStore(s.Pool(), bookstest.AsIs)
	set := func(commit, text string) books.Set {
		return books.Set{Commit: commit, Books: []books.BookFiles{{
			Book:  books.Book{Name: "help", Folder: "help"},
			Files: []books.File{{Path: "a.md", Data: []byte(text)}},
		}}}
	}
	const prj = "prj_a"
	if _, err := bs.ReplaceChecked(ctx, prj, set("c1", "# One\n"), nil, nil); err != nil {
		t.Fatal(err)
	}
	// The Check's save fails when its findings say so.
	for _, q := range []string{
		`CREATE OR REPLACE FUNCTION books_test_fail_check() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.findings::text LIKE '%fail the save%' THEN RAISE EXCEPTION 'the Check failed to save'; END IF;
			RETURN NEW;
		END $$`,
		`DROP TRIGGER IF EXISTS books_test_fail_check ON book_sets`,
		`CREATE TRIGGER books_test_fail_check BEFORE UPDATE OF findings ON book_sets FOR EACH ROW EXECUTE FUNCTION books_test_fail_check()`,
	} {
		if _, err := s.Pool().Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = s.Pool().Exec(ctx, `DROP TRIGGER IF EXISTS books_test_fail_check ON book_sets`)
		_, _ = s.Pool().Exec(ctx, `DROP FUNCTION IF EXISTS books_test_fail_check()`)
	})
	fail := []books.Finding{{Level: "info", File: "help/a.md", Message: "fail the save"}}
	if _, err := bs.ReplaceChecked(ctx, prj, set("c2", "# Two\n"), fail, nil); err == nil {
		t.Fatal("ReplaceChecked with a Check that fails to save succeeded")
	}
	if c, _ := bs.Commit(ctx, prj); c != "c1" {
		t.Errorf("Commit = %q; want c1", c)
	}
	if f, _ := bs.File(ctx, prj, "help", "a.md"); string(f.Data) != "# One\n" {
		t.Errorf("a.md = %q; want c1's", f.Data)
	}
	// The retry is a change.
	changed, err := bs.ReplaceChecked(ctx, prj, set("c2", "# Two\n"), nil, nil)
	if err != nil || !changed {
		t.Errorf("retry = %v, %v; want a change", changed, err)
	}
}
