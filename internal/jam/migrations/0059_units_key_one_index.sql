-- One index for units.key (COV-1129): the unique units_key takes
-- text_pattern_ops, so it serves both equality and the key-prefix range
-- 0051's units_key_pattern served, and units_key_pattern goes. The unique
-- index keeps its name, which the store reads off a unique violation.

DROP INDEX units_key;
CREATE UNIQUE INDEX units_key ON units (key text_pattern_ops) WHERE key IS NOT NULL;
DROP INDEX units_key_pattern;
