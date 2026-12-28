-- Units of Jam's own (metafore/books/architecture/usage/jam/work-unit-stream.md#storage):
-- each unit's key, unique among units, and the number in it, for the next
-- key a project mints; the lane and the owner as unit_state columns for List.
--
-- units.key held the ref's key: it is ref_key now, with connection, issue_id
-- and url the tracker issue a unit has or was imported from. The new key is
-- the unit's own key, or a tracker-backed unit's issue key. Two units of one
-- issue key on two connections can't both hold it: the earliest live one
-- does, and the other is found by its ref.

ALTER TABLE units RENAME COLUMN key TO ref_key;
ALTER TABLE units ADD COLUMN key text, ADD COLUMN key_number bigint;

UPDATE units u SET key = f.ref_key
FROM (
    SELECT DISTINCT ON (x.ref_key) x.id, x.ref_key
    FROM units x LEFT JOIN unit_state s ON s.unit_id = x.id
    WHERE x.ref_key IS NOT NULL
    ORDER BY x.ref_key, coalesce(s.gone, '') = 'deleted', x.n
) f
WHERE u.id = f.id;

-- The number in a key of the form <PREFIX>-<n> (PREFIX a capital letter, then
-- capitals and digits), as keyNumber reads it; NULL for any other key.
UPDATE units SET key_number = substring(key from '^[A-Z][A-Z0-9]*-([1-9][0-9]{0,17})$')::bigint
WHERE key IS NOT NULL;

CREATE UNIQUE INDEX units_key ON units (key) WHERE key IS NOT NULL;

ALTER TABLE unit_state ADD COLUMN lane text NOT NULL DEFAULT '', ADD COLUMN owner text NOT NULL DEFAULT '';
UPDATE unit_state SET lane = coalesce(state->>'lane', ''), owner = coalesce(state->>'owner', '');
