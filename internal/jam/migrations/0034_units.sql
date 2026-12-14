-- Units of work as event streams (metafore/books/architecture/usage/jam/work-unit-stream.md):
-- each unit's identity and ref, its events, the state projected from them,
-- the outbox of changes its adapter pushes to the issue, the keys its ref
-- held before, and each connection's import cursors
-- (metafore/books/architecture/usage/jam/tracker-adapters.md).

-- One row per unit. n orders the units by creation. The ref's columns are
-- NULL for a native unit, and issue_id until the tracker's id is known.
CREATE TABLE units (
    id             text PRIMARY KEY,
    n              bigint GENERATED ALWAYS AS IDENTITY UNIQUE,
    project_id     text,
    connection     text,
    key            text,
    issue_id       text,
    url            text,
    reference      boolean NOT NULL DEFAULT false,
    log_channel_id text REFERENCES channels(id) ON DELETE SET NULL,
    CHECK ((connection IS NULL) = (key IS NULL)),
    CHECK (issue_id IS NULL OR key IS NOT NULL)
);
CREATE UNIQUE INDEX units_ref ON units (connection, key) WHERE key IS NOT NULL;
CREATE UNIQUE INDEX units_issue ON units (connection, issue_id) WHERE issue_id IS NOT NULL;
CREATE INDEX units_project ON units (project_id);

-- One row per event, in the unit's order (seq, from 1 with no gaps). An id
-- appends once per unit.
CREATE TABLE unit_events (
    unit_id     text NOT NULL REFERENCES units(id) ON DELETE CASCADE,
    seq         bigint NOT NULL,
    id          text NOT NULL,
    kind        text NOT NULL,
    source      text NOT NULL,
    actor       text NOT NULL DEFAULT '',
    at          timestamptz NOT NULL,
    recorded_at timestamptz NOT NULL,
    data        jsonb NOT NULL,
    PRIMARY KEY (unit_id, seq),
    UNIQUE (unit_id, id)
);

-- One row per unit: the state its events project, as of seq, with the
-- fields List selects by as columns. Only an append writes it.
CREATE TABLE unit_state (
    unit_id  text PRIMARY KEY REFERENCES units(id) ON DELETE CASCADE,
    seq      bigint NOT NULL,
    state    jsonb NOT NULL,
    status   text NOT NULL,
    dispatch boolean NOT NULL DEFAULT false,
    gone     text NOT NULL DEFAULT '',
    priority integer NOT NULL DEFAULT 0,
    updated  timestamptz
);
CREATE INDEX unit_state_status ON unit_state (status);

-- One row per change an adapter must push to a unit's issue, added in the
-- append of the event it comes from (seq). id orders a unit's rows;
-- clock_from is where its 24-hour failure clock starts.
CREATE TABLE unit_outbox (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    unit_id    text NOT NULL REFERENCES units(id) ON DELETE CASCADE,
    seq        bigint NOT NULL,
    connection text NOT NULL,
    op         jsonb NOT NULL,
    attempts   integer NOT NULL DEFAULT 0,
    clock_from timestamptz NOT NULL,
    held       boolean NOT NULL DEFAULT false,
    next_at    timestamptz NOT NULL,
    done_at    timestamptz,
    failed_at  timestamptz,
    error      text NOT NULL DEFAULT ''
);
CREATE INDEX unit_outbox_pending ON unit_outbox (connection, unit_id, id) WHERE done_at IS NULL AND failed_at IS NULL;

-- One row per key a unit's ref held before: a key is one unit's alias at
-- most, and a unit's current key (units.key) wins over another's alias.
CREATE TABLE unit_aliases (
    connection text NOT NULL,
    key        text NOT NULL,
    unit_id    text NOT NULL REFERENCES units(id) ON DELETE CASCADE,
    PRIMARY KEY (connection, key)
);

-- Each connection's import cursors: the latest updated its adapter has
-- read, per scope (a team, a repository, a project) it reads.
CREATE TABLE adapter_cursors (
    connection text NOT NULL,
    scope      text NOT NULL DEFAULT '',
    cursor     timestamptz NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (connection, scope)
);

-- Backfill a unit for each work_units row. jam_ident_body mints an ident
-- body (internal/ident) for time at: 48 bits of its Unix milliseconds,
-- then 80 random bits (the random bits of a v4 UUID), as 26 base-32 digits.
CREATE FUNCTION jam_ident_body(at timestamptz) RETURNS text LANGUAGE sql VOLATILE AS $$
    SELECT string_agg(substr('0123456789abcdefghjkmnpqrstvwxyz', substring(b FROM i * 5 + 1 FOR 5)::integer + 1, 1), '' ORDER BY i)
    FROM (
        SELECT B'00' || substring(floor(extract(epoch FROM at) * 1000)::bigint::bit(64) FROM 17)
                     || substring(u FROM 1 FOR 48) || substring(u FROM 67 FOR 32) AS b
        FROM (SELECT ('x' || replace(gen_random_uuid()::text, '-', ''))::bit(128) AS u) r
    ) x, generate_series(0, 25) i
$$;

-- Each unit: its work log, its project, and its ref from the log's key
-- (<connection>/<key>). base is the earliest time its record knows, when
-- its unit.created and issue.observed happened. When two logs hold one
-- ref, a live log's unit (the newest) keeps it and the others are native.
CREATE TEMP TABLE backfill_units ON COMMIT DROP AS
SELECT w.channel_id,
       c.project_id,
       CASE WHEN strpos(c.key, '/') > 0 THEN split_part(c.key, '/', 1) END AS connection,
       CASE WHEN strpos(c.key, '/') > 0 THEN substr(c.key, strpos(c.key, '/') + 1) END AS key,
       w.title, w.url, w.state, w.state_at,
       LEAST(c.created_at, w.state_at,
             (SELECT min(started_at) FROM work_unit_workers x WHERE x.channel_id = w.channel_id),
             (SELECT min(reported_at) FROM work_unit_prs x WHERE x.channel_id = w.channel_id)) AS base,
       row_number() OVER (PARTITION BY c.key ORDER BY c.status = 'live' DESC, c.created_at DESC, w.channel_id) AS nth
FROM work_units w
JOIN channels c ON c.id = w.channel_id
ORDER BY c.created_at, w.channel_id;

UPDATE backfill_units SET connection = NULL, key = NULL WHERE nth > 1 OR connection = '' OR key = '';
ALTER TABLE backfill_units ADD COLUMN unit_id text;
UPDATE backfill_units SET unit_id = 'wrk_' || jam_ident_body(base);

INSERT INTO units (id, project_id, connection, key, url, log_channel_id)
SELECT unit_id, project_id, connection, key, CASE WHEN key IS NOT NULL THEN NULLIF(url, '') END, channel_id
FROM backfill_units
ORDER BY base, channel_id;

-- Each unit's workers, in their order (ord). A time the record doesn't
-- know is base, and no worker's events are before an earlier worker's, so
-- they keep that order. A session that was worker twice: its last turn's
-- ids are the plain ones, which its live stop (worker.stopped) names, and
-- its earlier turns' ids name their place.
CREATE TEMP TABLE backfill_workers ON COMMIT DROP AS
SELECT b.unit_id, x.ord, x.session_id, x.label, x.stopped,
       COALESCE(x.started_at, b.base) AS start_at,
       COALESCE(x.stopped_at, x.started_at, b.base) AS stop_at,
       row_number() OVER (PARTITION BY x.channel_id, x.session_id ORDER BY x.ord DESC) AS later
FROM backfill_units b
JOIN work_unit_workers x ON x.channel_id = b.channel_id;

UPDATE backfill_workers w SET start_at = GREATEST(w.start_at, p.prev_at)
FROM (SELECT unit_id, ord, max(GREATEST(start_at, stop_at)) OVER (PARTITION BY unit_id ORDER BY ord ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING) AS prev_at
      FROM backfill_workers) p
WHERE p.unit_id = w.unit_id AND p.ord = w.ord AND p.prev_at > w.start_at;
UPDATE backfill_workers SET stop_at = start_at WHERE stop_at < start_at;

-- Its events, in time order (ties: in the order below, and the workers' in
-- theirs): unit.created; an issue.observed of its title and URL whose
-- updated is the zero time, so the adapter's first read isn't out of date;
-- each worker's start and stop; its reported state; and each PR. A time the
-- record doesn't know is base.
CREATE TEMP TABLE backfill_events ON COMMIT DROP AS
SELECT unit_id, base AS at, 0 AS rank, 0 AS ord, 0 AS sub, jam_ident_body(base) AS id, 'unit.created' AS kind,
       jsonb_strip_nulls(jsonb_build_object(
           'project', project_id,
           'ref', CASE WHEN key IS NOT NULL THEN jsonb_build_object('connection', connection, 'key', key) END)) AS data
FROM backfill_units
UNION ALL
SELECT unit_id, base, 1, 0, 0,
       COALESCE(connection, '') || ':' || COALESCE(key, '') || ':0001-01-01T00:00:00Z',
       'issue.observed',
       jsonb_strip_nulls(jsonb_build_object('updated', '0001-01-01T00:00:00Z'::text, 'title', NULLIF(title, ''), 'url', NULLIF(url, '')))
FROM backfill_units
UNION ALL
SELECT unit_id, start_at, 2, ord, 0,
       'start:' || session_id || CASE WHEN later > 1 THEN ':' || ord ELSE '' END,
       'worker.started',
       jsonb_build_object('session', session_id, 'label', label)
FROM backfill_workers
UNION ALL
SELECT unit_id, stop_at, 2, ord, 1,
       'stop:' || session_id || CASE WHEN later > 1 THEN ':' || ord ELSE '' END,
       'worker.stopped',
       jsonb_build_object('session', session_id, 'reason', 'ended'::text)
FROM backfill_workers
WHERE stopped
UNION ALL
SELECT unit_id, COALESCE(state_at, base), 3, 0, 0, jam_ident_body(COALESCE(state_at, base)), 'unit.reported',
       jsonb_build_object('state', state)
FROM backfill_units
WHERE state <> ''
UNION ALL
SELECT b.unit_id, p.reported_at, 4, p.ord, 0,
       'pr:' || COALESCE(substring(p.url FROM '^https?://[^/]+/([^/]+/[^/]+)/pull/[0-9]+') || '#' || p.number, p.url) || ':' || p.state,
       'pr.observed',
       jsonb_strip_nulls(jsonb_build_object('url', p.url, 'number', NULLIF(p.number, 0), 'title', NULLIF(p.title, ''), 'state', p.state))
FROM backfill_units b
JOIN work_unit_prs p ON p.channel_id = b.channel_id;

INSERT INTO unit_events (unit_id, seq, id, kind, source, at, recorded_at, data)
SELECT unit_id, row_number() OVER (PARTITION BY unit_id ORDER BY at, rank, ord, sub), id, kind, 'jam', at, now(), data
FROM backfill_events;

-- The backfilled units' unit_state rows are projected in Go, by the events
-- above, when the unit store opens (NewPgUnitStore): the projection is the
-- Go code's, so it isn't written twice.
DROP FUNCTION jam_ident_body(timestamptz);
