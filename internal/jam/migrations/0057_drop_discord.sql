-- Jam no longer connects to Discord (COV-1292): drop what it stored for it.
-- The store reads each thing it drops first, and logs it once this has run
-- (discordDrops in pgstore_discord.go). Each room keeps its name, members and history.

-- discord connections and the accounts on them. Their participants rows
-- stay: a channel membership or a squawk may still name one.
DROP TABLE channel_bindings;
DELETE FROM accounts WHERE connection_id IN (SELECT id FROM connections WHERE kind = 'discord');
DELETE FROM connections WHERE kind = 'discord';

-- members' delivery addresses.
ALTER TABLE memberships DROP COLUMN delivery;

-- room (and work log) bindings, as each channel's doc holds them.
UPDATE channels SET doc = doc - 'bindings' WHERE doc ? 'bindings';

-- each project's chat service, and the delivery addresses of roster humans
-- an older Jam has not yet made users.
UPDATE projects SET doc = doc - 'chat_service' WHERE doc ? 'chat_service';
UPDATE projects SET doc = jsonb_set(doc, '{roster,humans}', (
    SELECT jsonb_agg(h - 'delivery' ORDER BY i)
    FROM jsonb_array_elements(doc #> '{roster,humans}') WITH ORDINALITY AS t(h, i)))
WHERE jsonb_typeof(doc #> '{roster,humans}') = 'array'
  AND EXISTS (SELECT 1 FROM jsonb_array_elements(doc #> '{roster,humans}') AS t(h) WHERE h ? 'delivery');
