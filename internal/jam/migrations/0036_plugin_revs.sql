-- Plugin resolutions (metafore/books/architecture/usage/jam/model-spec-harness.md#plugin-releases):
-- the commit Jam last resolved each model-spec plugin to, so a restart keeps it.
-- A resolution replaces the plugin's row; rows are never deleted.
CREATE TABLE plugin_revs (
    plugin      text PRIMARY KEY,
    commit      text NOT NULL,
    resolved_at timestamptz NOT NULL
);
