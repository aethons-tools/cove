-- A request is a work item's spec (metafore/books/architecture/usage/jam/
-- specs.md): unit_id is the unit it is the spec of, '' until Jam places it
-- on one (an imported request). A unit has one spec at most.
ALTER TABLE book_requests ADD COLUMN unit_id text NOT NULL DEFAULT '';

-- The move from requests to specs, once: each request goes on its parent
-- unit, the unit of the project whose key (or, for a native unit, whose id)
-- is the request's id, or whose ref held that key before. Among several,
-- the first made wins; a request with no such unit stays on none.
UPDATE book_requests r SET unit_id = u.id
FROM (
    SELECT DISTINCT ON (q.project_id, q.id) q.project_id, q.id AS request_id, n.id
    FROM book_requests q
    JOIN units n ON n.project_id = q.project_id
    LEFT JOIN unit_aliases a ON a.unit_id = n.id AND a.key = q.id
    WHERE n.key = q.id OR (n.key IS NULL AND n.id = q.id) OR a.key IS NOT NULL
    ORDER BY q.project_id, q.id, COALESCE(n.key = q.id, n.id = q.id) DESC, n.n
) u
WHERE r.project_id = u.project_id AND r.id = u.request_id;

CREATE UNIQUE INDEX book_requests_unit ON book_requests (project_id, unit_id) WHERE unit_id <> '';
