-- Ended sessions (metafore/books/architecture/usage/jam/rail-api.md#looking-up):
-- each session's instance as it was when it ended, which Teardown moves here
-- from instances. A standing session's next end replaces its row; rows are
-- never deleted.
CREATE TABLE ended_sessions (
    actor_id text PRIMARY KEY,
    doc      jsonb NOT NULL
);
