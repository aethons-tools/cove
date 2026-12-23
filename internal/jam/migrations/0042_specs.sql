-- A request is a work item's spec (metafore/books/architecture/usage/jam/
-- specs.md): unit_id is the unit it is the spec of, '' until Jam places it
-- on one (an imported request). A unit has one spec at most.
ALTER TABLE book_requests ADD COLUMN unit_id text NOT NULL DEFAULT '';

-- The move from requests to specs, once: each request goes on its parent
-- unit, the unit of its project whose key (or, for a native unit, whose id)
-- is the request's id, or whose ref held that key before. A request takes
-- the unit its id names directly over one an alias names, and the first
-- made among several. A unit takes one request: the one that names it
-- directly over one by an alias, and the first by id among several. A
-- request with no unit, or that loses its unit to another, stays on none.
WITH candidates AS (
    SELECT q.project_id, q.id AS request_id, n.id AS unit_id, n.n,
           COALESCE(n.key = q.id, n.id = q.id) AS direct
    FROM book_requests q
    JOIN units n ON n.project_id = q.project_id
    LEFT JOIN unit_aliases a ON a.unit_id = n.id AND a.key = q.id
    WHERE n.key = q.id OR (n.key IS NULL AND n.id = q.id) OR a.key IS NOT NULL
), by_request AS (
    SELECT DISTINCT ON (project_id, request_id) *
    FROM candidates
    ORDER BY project_id, request_id, direct DESC, n
), by_unit AS (
    SELECT *, ROW_NUMBER() OVER (PARTITION BY project_id, unit_id ORDER BY direct DESC, request_id COLLATE "C") AS rank
    FROM by_request
)
UPDATE book_requests r SET unit_id = u.unit_id
FROM by_unit u
WHERE u.rank = 1 AND r.project_id = u.project_id AND r.id = u.request_id;

CREATE UNIQUE INDEX book_requests_unit ON book_requests (project_id, unit_id) WHERE unit_id <> '';
