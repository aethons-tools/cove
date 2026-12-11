-- The kept records of torn-down standing sessions (metafore/books/architecture/usage/jam/standing-state.md#the-session-record-across-a-restart):
-- the inbox cursor, focus, ticket report, alarms and escalation category a
-- standing session had when its studio was torn down, by session id, for the
-- re-raise under the same id. Deleted when that raise restores it, and by a
-- reset or dismissal.
CREATE TABLE kept_session_records (
    actor_id text PRIMARY KEY,
    doc      jsonb NOT NULL
);
