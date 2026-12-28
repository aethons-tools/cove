-- Pages without paths (metafore/books/architecture/usage/jam/books.md):
-- each page's path in its book, without .md, and its label, by its page id,
-- so an old route or an old page: label still finds the page once pages have
-- neither. This migration fills it from the pages as they are; nothing else
-- adds to it.
CREATE TABLE book_page_aliases (
    project_id text NOT NULL REFERENCES book_sets(project_id) ON DELETE CASCADE,
    folder text NOT NULL, path text NOT NULL, label text NOT NULL, page_id text NOT NULL,
    PRIMARY KEY (project_id, folder, path));
CREATE INDEX book_page_aliases_label ON book_page_aliases (project_id, label);

INSERT INTO book_page_aliases (project_id, folder, path, label, page_id)
SELECT project_id, folder, regexp_replace(path, '\.md$', ''), label, page_id FROM book_tree_pages
ON CONFLICT DO NOTHING;
