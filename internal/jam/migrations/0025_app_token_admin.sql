-- App tokens minted with operator standing from now on may use the admin
-- API (metafore/books/architecture/usage/jam/app-tokens.md). Existing tokens stay without it.
ALTER TABLE app_tokens ADD COLUMN admin boolean NOT NULL DEFAULT false;
