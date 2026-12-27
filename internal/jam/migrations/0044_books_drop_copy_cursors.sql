-- Manifest following is gone (books-lifecycle.md, "Applying"): drop each book set's copy cursors.
ALTER TABLE book_sets DROP COLUMN copy_cursors;
