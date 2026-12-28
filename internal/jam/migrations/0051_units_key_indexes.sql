-- Indexes for the unit store's key lookups
-- (metafore/books/architecture/usage/jam/work-unit-stream.md#storage).
--
-- text_pattern_ops compares bytes, so a key's prefix is a range on it
-- (key ~>=~ 'COV-' AND key ~<~ 'COV.'), as Create and KeyPrefixUse read
-- it, whatever the database's collation; equality uses it too.

CREATE INDEX units_key_pattern ON units (key text_pattern_ops) WHERE key IS NOT NULL;
CREATE INDEX units_ref_key ON units (ref_key text_pattern_ops) WHERE ref_key IS NOT NULL;
CREATE INDEX unit_aliases_key ON unit_aliases (key text_pattern_ops);
