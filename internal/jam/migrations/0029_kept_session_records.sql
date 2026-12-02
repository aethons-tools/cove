-- The kept records of torn-down standing sessions (docs/modules/ROOT/pages/usage/jam/standing-state.adoc#session-record):
-- the inbox cursor, focus, ticket report, alarms and escalation category a
-- standing session had when its studio was torn down, by session id, for the
-- re-raise under the same id. Deleted when that raise restores it, and by a
-- reset or dismissal.
CREATE TABLE kept_session_records (
    actor_id text PRIMARY KEY,
    doc      jsonb NOT NULL
);
