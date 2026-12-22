-- The last commit Jam read of each generated copy's manifest on its
-- repository's default branch (metafore/books/architecture/usage/jam/
-- books-lifecycle.md, "Applying"), as a JSON object of commits by the
-- copy's key. An import leaves it alone.
ALTER TABLE book_sets ADD COLUMN copy_cursors jsonb NOT NULL DEFAULT '{}';
