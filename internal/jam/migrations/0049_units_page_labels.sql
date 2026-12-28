-- Pages without paths (metafore/books/architecture/usage/jam/books.md): a
-- unit of Jam's own, of a project already cut over or made in Jam, gets its
-- page: labels turned into its pages by book_page_aliases, as a project's
-- cutover does from now on (work-cutover.md#each-unit). A page: label names
-- the page that had its label, the first page id by byte when several did;
-- one that names no page stays in its labels.
--
-- Each such unit gets a unit.edited (id page-labels) with its labels without
-- those, and its pages followed by theirs, each once. Its unit_state row goes:
-- the unit store projects it again from its events when it opens
-- (PgUnitStore.projectMissing), so nothing writes the state directly.

CREATE TEMP TABLE unit_page_labels ON COMMIT DROP AS
SELECT s.unit_id, l.label, l.ord,
       (SELECT a.page_id FROM book_page_aliases a
        WHERE a.project_id = coalesce(nullif(s.state->>'project', ''), u.project_id)
          AND l.label LIKE 'page:%' AND a.label = substr(l.label, 6)
        ORDER BY a.page_id COLLATE "C" LIMIT 1) AS page_id
FROM unit_state s
JOIN units u ON u.id = s.unit_id
CROSS JOIN LATERAL jsonb_array_elements_text(coalesce(s.state->'labels', '[]')) WITH ORDINALITY AS l(label, ord)
WHERE coalesce(s.state->>'key', '') <> '';

DELETE FROM unit_page_labels x
WHERE NOT EXISTS (SELECT 1 FROM unit_page_labels y WHERE y.unit_id = x.unit_id AND y.page_id IS NOT NULL);

CREATE TEMP TABLE unit_page_edits ON COMMIT DROP AS
SELECT l.unit_id,
       (SELECT coalesce(jsonb_agg(k.label ORDER BY k.ord), '[]') FROM unit_page_labels k
        WHERE k.unit_id = l.unit_id AND k.page_id IS NULL) AS labels,
       (SELECT jsonb_agg(p.id ORDER BY p.src, p.ord) FROM (
            SELECT DISTINCT ON (q.id) q.id, q.src, q.ord FROM (
                SELECT e.id, 0 AS src, e.ord FROM unit_state s,
                    jsonb_array_elements_text(coalesce(s.state->'pages', '[]')) WITH ORDINALITY AS e(id, ord)
                WHERE s.unit_id = l.unit_id
                UNION ALL
                SELECT k.page_id, 1, k.ord FROM unit_page_labels k
                WHERE k.unit_id = l.unit_id AND k.page_id IS NOT NULL
            ) q ORDER BY q.id, q.src, q.ord
        ) p) AS pages
FROM (SELECT DISTINCT unit_id FROM unit_page_labels) l;

INSERT INTO unit_events (unit_id, seq, id, kind, source, actor, at, recorded_at, data)
SELECT e.unit_id, (SELECT max(v.seq) FROM unit_events v WHERE v.unit_id = e.unit_id) + 1,
       'page-labels', 'unit.edited', 'jam', '', now(), now(),
       jsonb_build_object('labels', e.labels, 'pages', e.pages)
FROM unit_page_edits e;

DELETE FROM unit_state s USING unit_page_edits e WHERE s.unit_id = e.unit_id;
