-- accept-sessions-from lists projects by id (COV-704), so a project that
-- later takes a listed project's freed name gains nothing. Each stored name
-- becomes its live project's id; "*" and a project's id (live or removed)
-- stay; a name no live project holds, an id no project has (it grants
-- nothing), the project itself and a repeat are dropped, and an emptied list
-- is removed (the doc omits an empty one).
WITH resolved AS (
    SELECT p.id, (
        SELECT jsonb_agg(to_jsonb(x.v) ORDER BY x.ord)
        FROM (
            SELECT DISTINCT ON (r.v) r.v, r.ord
            FROM (
                SELECT e.ord, CASE
                    WHEN e.v = '*' THEN '*'
                    WHEN EXISTS (SELECT 1 FROM projects q WHERE q.id = e.v) THEN e.v
                    ELSE (SELECT q.id FROM projects q WHERE q.name = e.v AND q.status = 'live')
                END AS v
                FROM jsonb_array_elements_text(p.doc->'accept_sessions_from') WITH ORDINALITY AS e(v, ord)
            ) r
            WHERE r.v IS NOT NULL AND r.v <> p.id
            ORDER BY r.v, r.ord
        ) x
    ) AS from_ids
    FROM projects p
    WHERE jsonb_typeof(p.doc->'accept_sessions_from') = 'array'
)
UPDATE projects p
SET doc = CASE
        WHEN r.from_ids IS NULL THEN p.doc - 'accept_sessions_from'
        ELSE jsonb_set(p.doc, '{accept_sessions_from}', r.from_ids)
    END,
    version = p.version + 1,
    updated_at = now()
FROM resolved r
WHERE p.id = r.id;
