-- Short ids (metafore/books/architecture/usage/jam/ids.md#short-ids): the
-- number behind each short id, by kind; internal/ident formats it
-- (FormatShort). short_id_seq holds each kind's next number: an insert takes
-- it in its own transaction, so a number is never reused. The intercom's
-- migrations (internal/intercom/intercompg) number blobs and boards from the
-- same table.
CREATE TABLE IF NOT EXISTS short_id_seq (
    kind text PRIMARY KEY,
    next bigint NOT NULL
);

-- Channels, sessions and accounts hold theirs on participants: a session has
-- no table of its own, and a deleted channel's short id stays taken. Every
-- session stored so far gets its participants row first: a grandfathered
-- (pre-registry) session id is not a surrogate id.
INSERT INTO participants (id, kind)
SELECT actor_id, 'ses' FROM (SELECT actor_id FROM instances UNION SELECT actor_id FROM ended_sessions) s
WHERE actor_id LIKE 'ses\_%' OR actor_id !~ '^[a-z]{3}_[0-9a-z]{26}$'
ON CONFLICT (id) DO NOTHING;

ALTER TABLE participants ADD COLUMN short_id bigint;
UPDATE participants p SET short_id = n.n
FROM (SELECT id, row_number() OVER (PARTITION BY kind ORDER BY id COLLATE "C") AS n
      FROM participants WHERE kind IN ('chn', 'ses', 'acc')) n
WHERE p.id = n.id;
ALTER TABLE participants ADD CONSTRAINT participants_short_id
    CHECK ((short_id IS NOT NULL) = (kind IN ('chn', 'ses', 'acc')));
CREATE UNIQUE INDEX participants_kind_short_id ON participants (kind, short_id);

ALTER TABLE app_tokens ADD COLUMN short_id bigint;
UPDATE app_tokens t SET short_id = n.n
FROM (SELECT id, row_number() OVER (ORDER BY id COLLATE "C") AS n FROM app_tokens) n
WHERE t.id = n.id;
ALTER TABLE app_tokens ALTER COLUMN short_id SET NOT NULL;
ALTER TABLE app_tokens ADD CONSTRAINT app_tokens_short_id_key UNIQUE (short_id);

INSERT INTO short_id_seq (kind, next)
SELECT kind, max(short_id) + 1 FROM participants WHERE short_id IS NOT NULL GROUP BY kind
UNION ALL
SELECT 'apt', max(short_id) + 1 FROM app_tokens HAVING count(*) > 0
ON CONFLICT (kind) DO UPDATE SET next = GREATEST(short_id_seq.next, EXCLUDED.next);
