-- A team-only page is marked on the page (books.md, "Pages without paths"):
-- each page in one of its book's internal_areas, as-is and at every revision
-- it had a path in one, gets internal: true in its front matter (an existing
-- internal field is set to true where it is; else the field is added last;
-- a page with no front matter holds JSON null or none),
-- and the books drop internal_areas. This is the last read of a page's path
-- for team-only content.
CREATE OR REPLACE FUNCTION pg_temp.books_in_area(areas jsonb, path text) RETURNS boolean
    LANGUAGE sql IMMUTABLE AS $$
    SELECT EXISTS (SELECT 1 FROM jsonb_array_elements_text(areas) a
        WHERE btrim(a, '/') <> '' AND starts_with(path, btrim(a, '/') || '/'))
$$;

CREATE OR REPLACE FUNCTION pg_temp.books_internal_front(front jsonb) RETURNS jsonb
    LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE WHEN EXISTS (SELECT 1 FROM jsonb_array_elements(f) e WHERE e->>'key' = 'internal')
        THEN (SELECT jsonb_agg(CASE WHEN e->>'key' = 'internal' THEN jsonb_build_object('key', 'internal', 'value', 'true') ELSE e END ORDER BY i)
              FROM jsonb_array_elements(f) WITH ORDINALITY x(e, i))
        ELSE f || '[{"key": "internal", "value": "true"}]'
    END
    FROM (SELECT CASE WHEN jsonb_typeof(front) = 'array' THEN front ELSE '[]' END AS f) norm
$$;

UPDATE book_tree_pages p SET front = pg_temp.books_internal_front(p.front)
    FROM book_tree_books b
    WHERE b.project_id = p.project_id AND b.folder = p.folder AND pg_temp.books_in_area(b.internal_areas, p.path);

UPDATE book_tree_page_revisions r SET page = jsonb_set(r.page, '{front}', pg_temp.books_internal_front(r.page->'front'))
    FROM book_tree_books b
    WHERE r.page IS NOT NULL AND b.project_id = r.project_id AND b.folder = r.page->>'book'
      AND pg_temp.books_in_area(b.internal_areas, r.page->>'path');

ALTER TABLE book_tree_books DROP COLUMN internal_areas;
DROP FUNCTION pg_temp.books_in_area(jsonb, text);
DROP FUNCTION pg_temp.books_internal_front(jsonb);
