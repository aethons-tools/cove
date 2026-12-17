-- The app scope (metafore/books/architecture/usage/jam/app-scope.md): each
-- person's scope, whether Common is in it and the projects they cleared, by
-- project id, so a rename keeps them and a removed project is skipped on
-- read. Saving replaces it. A person with no row has everything in scope.
-- Kept when the person is removed, like their rail order.
CREATE TABLE app_scopes (
    user_id    text        PRIMARY KEY,
    common     boolean     NOT NULL,
    hidden     text[]      NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);
