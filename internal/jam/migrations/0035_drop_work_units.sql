-- The units of work's records before their event streams
-- (metafore/books/architecture/usage/jam/work-unit-stream.md#storage):
-- 0034 backfilled the units from them, and nothing reads them now.
DROP TABLE work_unit_prs, work_unit_workers, work_units;

-- UnitByLog finds a unit by its work log.
CREATE INDEX units_log ON units (log_channel_id);
