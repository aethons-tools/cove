-- Books in Jam, stage 2 (metafore/books/architecture/usage/jam/books.md,
-- "The records"): a request's lifecycle state, version, and author beside
-- its Check state; the request that made a revision; and the map's YAML as
-- written, its version, and the last Check's findings.

-- map_yaml is map.yml as written (NULL with no map); map_version is raised
-- by each change to the map, and stays when the map goes, so an edit
-- written against an older map is refused. findings is the last Check's
-- findings, as []books.Finding's JSON.
ALTER TABLE book_sets
    ADD COLUMN map_yaml    bytea,
    ADD COLUMN map_version int NOT NULL DEFAULT 0,
    ADD COLUMN findings    jsonb NOT NULL DEFAULT '[]';
-- A map stored before stage 2 has no YAML: it is version 1 with map_yaml
-- NULL until the next import writes its YAML. That import counts the map
-- as changed, so it raises the version to 2 and sends one books signal.
UPDATE book_sets SET map_version = 1 WHERE map IS NOT NULL;

-- check_state is the request's Check state (status.Request's JSON; NULL: none);
-- state its lifecycle state; version from 1; author who created it ('' for
-- an imported request). Requests imported before stage 2 are approved.
ALTER TABLE book_requests RENAME COLUMN state TO check_state;
ALTER TABLE book_requests
    ADD COLUMN state   text NOT NULL DEFAULT 'approved'
        CHECK (state IN ('draft', 'proposed', 'approved', 'building', 'applied', 'removed')),
    ADD COLUMN version int NOT NULL DEFAULT 1,
    ADD COLUMN author  text NOT NULL DEFAULT '';

-- request is the request whose Apply made the revision ('' for an import).
ALTER TABLE book_revisions ADD COLUMN request text NOT NULL DEFAULT '';
