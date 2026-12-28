-- A team-only page is marked on the page (books.md, "Pages without paths"):
-- each page in one of its book's internal_areas, as-is and at every revision
-- it had a path in one, gets internal: true in its front matter (an existing
-- internal field is set to true where it is; else the field is added last;
-- a page with no front matter holds JSON null or none), open requests'
-- added and moved pages follow (below), and the books drop internal_areas.
-- This is the last read of a page's path for team-only content.
--
-- Jam wrote an empty list as JSON null, so a book with no internal_areas and
-- a request with no edits hold null, not []: books_list reads either as [].
CREATE OR REPLACE FUNCTION pg_temp.books_list(list jsonb) RETURNS jsonb
    LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE WHEN jsonb_typeof(list) = 'array' THEN list ELSE '[]' END
$$;

CREATE OR REPLACE FUNCTION pg_temp.books_in_area(areas jsonb, path text) RETURNS boolean
    LANGUAGE sql IMMUTABLE AS $$
    SELECT EXISTS (SELECT 1 FROM jsonb_array_elements_text(pg_temp.books_list(areas)) a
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

-- Each open request that adds a page under an area, or moves one there (an
-- as-is page not internal already, or a page it adds earlier), gets a front
-- edit setting internal: true on it after its edits (once a page), so the
-- page lands team-only as before; a request that sets the page's internal
-- field itself is left as it is. A move of an as-is page has the base Apply
-- expects: the hash of the page's internal value, as tree.FillBase gives it
-- (the first 16 hex digits of the SHA-256 of the value's JSON, which Go
-- writes with <, > and & escaped), or none.
UPDATE book_tree_requests r SET edits = r.edits || x.extra
    FROM (SELECT project_id, id, jsonb_agg(edit ORDER BY first) AS extra FROM (
            SELECT DISTINCT ON (q.project_id, q.id, e->>'page') q.project_id, q.id, i AS first,
                jsonb_build_object('op', 'front', 'page', e->>'page', 'field', 'internal', 'value', 'true')
                    || CASE WHEN iv.value IS NULL THEN '{}'::jsonb
                       ELSE jsonb_build_object('base', encode(substr(sha256(convert_to(
                           replace(replace(replace(to_jsonb(iv.value)::text, '<', '\u003c'), '>', '\u003e'), '&', '\u0026'),
                           'UTF8')), 1, 8), 'hex')) END AS edit
            FROM book_tree_requests q
            CROSS JOIN LATERAL jsonb_array_elements(pg_temp.books_list(q.edits)) WITH ORDINALITY ed(e, i)
            LEFT JOIN book_tree_pages p ON p.project_id = q.project_id AND p.page_id = e->>'page'
            LEFT JOIN LATERAL (SELECT a->>'book' AS book FROM jsonb_array_elements(pg_temp.books_list(q.edits)) WITH ORDINALITY ae(a, j)
                WHERE j < i AND a->>'op' = 'add-page' AND a->>'page' = e->>'page' ORDER BY j LIMIT 1) ad ON true
            JOIN book_tree_books b ON b.project_id = q.project_id
                AND b.folder = COALESCE(NULLIF(e->>'book', ''), p.folder, ad.book)
            LEFT JOIN LATERAL (SELECT f->>'value' AS value FROM jsonb_array_elements(
                    CASE WHEN e->>'op' = 'move-page' AND jsonb_typeof(p.front) = 'array' THEN p.front ELSE '[]' END) f
                WHERE f->>'key' = 'internal' LIMIT 1) iv ON true
            WHERE q.state IN ('draft', 'proposed', 'approved', 'building')
              AND e->>'op' IN ('add-page', 'move-page')
              AND pg_temp.books_in_area(b.internal_areas, e->>'path')
              AND (e->>'op' = 'add-page'
                   OR (p.page_id IS NOT NULL AND iv.value IS DISTINCT FROM 'true')
                   OR (p.page_id IS NULL AND ad.book IS NOT NULL))
              AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements(pg_temp.books_list(q.edits)) fe
                  WHERE fe->>'op' = 'front' AND fe->>'field' = 'internal' AND fe->>'page' = e->>'page')
            ORDER BY q.project_id, q.id, e->>'page', i) adds
          GROUP BY project_id, id) x
    WHERE r.project_id = x.project_id AND r.id = x.id;

ALTER TABLE book_tree_books DROP COLUMN internal_areas;
DROP FUNCTION pg_temp.books_in_area(jsonb, text);
DROP FUNCTION pg_temp.books_internal_front(jsonb);
DROP FUNCTION pg_temp.books_list(jsonb);
