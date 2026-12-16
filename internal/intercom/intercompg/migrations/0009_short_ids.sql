-- Short ids for blobs and boards
-- (metafore/books/architecture/usage/jam/ids.md#short-ids): the number behind
-- each, in its kind; internal/ident formats it. short_id_seq is the control
-- plane's (internal/jam/migrations/0036_short_ids.sql), which serve migrates
-- first; it is created here too, the same, for a database with only the
-- intercom's tables. The stored blobs and boards are numbered in id order.
CREATE TABLE IF NOT EXISTS short_id_seq (
    kind text PRIMARY KEY,
    next bigint NOT NULL
);

ALTER TABLE blobs ADD COLUMN short_id bigint;
UPDATE blobs b SET short_id = n.n
FROM (SELECT id, row_number() OVER (ORDER BY id COLLATE "C") AS n FROM blobs) n
WHERE b.id = n.id;
ALTER TABLE blobs ALTER COLUMN short_id SET NOT NULL;
ALTER TABLE blobs ADD CONSTRAINT blobs_short_id_key UNIQUE (short_id);

ALTER TABLE boards ADD COLUMN short_id bigint;
UPDATE boards b SET short_id = n.n
FROM (SELECT id, row_number() OVER (ORDER BY id COLLATE "C") AS n FROM boards) n
WHERE b.id = n.id;
ALTER TABLE boards ALTER COLUMN short_id SET NOT NULL;
ALTER TABLE boards ADD CONSTRAINT boards_short_id_key UNIQUE (short_id);

INSERT INTO short_id_seq (kind, next)
SELECT 'blb', max(short_id) + 1 FROM blobs HAVING count(*) > 0
UNION ALL
SELECT 'brd', max(short_id) + 1 FROM boards HAVING count(*) > 0
ON CONFLICT (kind) DO UPDATE SET next = GREATEST(short_id_seq.next, EXCLUDED.next);
