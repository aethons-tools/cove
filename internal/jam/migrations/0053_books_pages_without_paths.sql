-- Pages without paths (metafore/books/architecture/usage/jam/books.md): a
-- book page's id is its only key and its book's nav its only place, so a
-- page, a revision and an open request's edits lose their paths and labels,
-- and a book its label (COV-1074).
--
-- It needs COV-1080's release first: a project still marked
-- page_relative_file_links has file links Jam moves from each page's path,
-- at startup, which it can't do once the paths are gone.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM book_sets WHERE page_relative_file_links) THEN
        RAISE EXCEPTION 'books: % project(s) still have page-relative file links (book_sets.page_relative_file_links): run the release with COV-1080 once, which moves them at startup, before this one',
            (SELECT count(*) FROM book_sets WHERE page_relative_file_links);
    END IF;
END
$$;

-- The old paths and labels stay in book_page_aliases: each page's as it is
-- now (0046 took the pages as they were then), then each page an open
-- request adds. An alias already there stays.
INSERT INTO book_page_aliases (project_id, folder, path, label, page_id)
SELECT project_id, folder, regexp_replace(path, '\.md$', ''), label, page_id FROM book_tree_pages
ON CONFLICT DO NOTHING;

INSERT INTO book_page_aliases (project_id, folder, path, label, page_id)
SELECT q.project_id, e->>'book', regexp_replace(e->>'path', '\.md$', ''), coalesce(e->>'label', ''), e->>'page'
FROM book_tree_requests q
CROSS JOIN LATERAL jsonb_array_elements(q.edits) e
WHERE q.state IN ('draft', 'proposed', 'approved', 'building') AND e->>'op' = 'add-page'
  AND coalesce(e->>'book', '') <> '' AND coalesce(e->>'path', '') <> '' AND coalesce(e->>'page', '') <> ''
ON CONFLICT DO NOTHING;

-- An open request's remove-page base hashed the page's path. Jam moves those
-- bases at startup, in Go (PgBookStore.MoveRemovePageBases), since SQL can't
-- hash a page as Go does: it reads each page's old path here, the as-is
-- page's or the one an open request's add-page gave, and deletes a project's
-- rows once it has moved them.
CREATE TABLE book_page_old_paths (
    project_id text NOT NULL REFERENCES book_sets(project_id) ON DELETE CASCADE,
    page_id text NOT NULL, path text NOT NULL,
    PRIMARY KEY (project_id, page_id));

INSERT INTO book_page_old_paths (project_id, page_id, path)
SELECT DISTINCT ON (q.project_id, e->>'page') q.project_id, e->>'page', coalesce(p.path, a.path, '')
FROM book_tree_requests q
CROSS JOIN LATERAL jsonb_array_elements(q.edits) e
LEFT JOIN book_tree_pages p ON p.project_id = q.project_id AND p.page_id = e->>'page'
LEFT JOIN LATERAL (SELECT ae->>'path' AS path
    FROM book_tree_requests aq CROSS JOIN LATERAL jsonb_array_elements(aq.edits) ae
    WHERE aq.project_id = q.project_id AND aq.state IN ('draft', 'proposed', 'approved', 'building')
      AND ae->>'op' = 'add-page' AND ae->>'page' = e->>'page' AND coalesce(ae->>'path', '') <> ''
    ORDER BY aq.id COLLATE "C" LIMIT 1) a ON true
WHERE q.state IN ('draft', 'proposed', 'approved', 'building') AND e->>'op' = 'remove-page'
  AND coalesce(e->>'page', '') <> ''
ORDER BY q.project_id, e->>'page';

-- The pages, as-is and at each revision, lose their paths and labels.
ALTER TABLE book_tree_pages DROP CONSTRAINT IF EXISTS book_tree_pages_project_id_folder_path_key;
ALTER TABLE book_tree_pages DROP COLUMN path, DROP COLUMN label;
ALTER TABLE book_tree_books DROP COLUMN label;

UPDATE book_tree_page_revisions SET page = page - 'path' - 'label'
WHERE page IS NOT NULL AND (page ? 'path' OR page ? 'label');

-- An open request's move-page edits go, as a page's place is its book's nav,
-- and its add-page edits lose their paths and labels. A closed request's
-- edits stay as they landed.
UPDATE book_tree_requests q SET edits = coalesce((
    SELECT jsonb_agg(CASE WHEN e->>'op' = 'add-page' THEN e - 'path' - 'label' ELSE e END ORDER BY i)
    FROM jsonb_array_elements(q.edits) WITH ORDINALITY x(e, i)
    WHERE e->>'op' IS DISTINCT FROM 'move-page'), '[]')
WHERE q.state IN ('draft', 'proposed', 'approved', 'building')
  AND EXISTS (SELECT 1 FROM jsonb_array_elements(q.edits) e
      WHERE e->>'op' = 'move-page' OR (e->>'op' = 'add-page' AND (e ? 'path' OR e ? 'label')));

ALTER TABLE book_sets DROP COLUMN page_relative_file_links;
