-- A book page's relative file links name a file from its book's root, as an
-- image's src does (metafore/books/architecture/usage/jam/books-tree.md,
-- "Links"; COV-1080). The trees stored before hold them relative to the
-- page's folder. Jam moves them at startup, in Go
-- (PgBookStore.MoveFileLinksToRoot), since each open request's edits need
-- their base hashes worked out again, which SQL can't do. This marks the
-- projects it must move: those already on the block model. A project that
-- switches later is converted with its links from the root.
ALTER TABLE book_sets ADD COLUMN page_relative_file_links boolean NOT NULL DEFAULT false;
UPDATE book_sets SET page_relative_file_links = true WHERE model = 'tree';
