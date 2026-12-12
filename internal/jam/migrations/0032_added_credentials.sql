-- The credential names added from the console's Credentials page
-- (metafore/books/architecture/usage/jam/ui-credentials.md): names only,
-- never values, so the page lists one that nothing demands yet as unused.
CREATE TABLE added_credentials (
    name     text        PRIMARY KEY,
    added_at timestamptz NOT NULL DEFAULT now()
);
