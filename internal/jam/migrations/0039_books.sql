-- Books in Jam (metafore/books/architecture/usage/jam/books.md, "The records"):
-- each project's books, their files and the files' revisions, its requests,
-- and its map. An import replaces a project's rows in one transaction
-- (PgBookStore.Replace). project_id is a project's id, as units hold it.

-- One row per project that has been imported: the last import's commit and
-- its map (NULL: the project has no map), as status.Map's JSON.
CREATE TABLE book_sets (
    project_id  text PRIMARY KEY,
    commit      text NOT NULL,
    imported_at timestamptz NOT NULL,
    map         jsonb
);

-- One row per book: its folder under metafore/books/, book.yml's name and
-- label, and book.yml.
CREATE TABLE books (
    project_id text NOT NULL REFERENCES book_sets(project_id) ON DELETE CASCADE,
    folder     text NOT NULL,
    name       text NOT NULL,
    label      text NOT NULL,
    config     bytea NOT NULL,
    PRIMARY KEY (project_id, folder)
);

-- One row per file of a book, as imported (a page with its anchors), with
-- the hex SHA-256 of data.
CREATE TABLE book_files (
    project_id text NOT NULL,
    folder     text NOT NULL,
    path       text NOT NULL,
    data       bytea NOT NULL,
    hash       text NOT NULL,
    PRIMARY KEY (project_id, folder, path),
    FOREIGN KEY (project_id, folder) REFERENCES books ON DELETE CASCADE
);

-- One row per revision of a file (n from 1): a page's as-is text or a
-- file's bytes, the commit it was imported from, and the hex SHA-256 of
-- data. A file's revisions go with it.
CREATE TABLE book_revisions (
    project_id  text NOT NULL,
    folder      text NOT NULL,
    path        text NOT NULL,
    n           int NOT NULL,
    commit      text NOT NULL,
    imported_at timestamptz NOT NULL,
    data        bytea NOT NULL,
    hash        text NOT NULL,
    PRIMARY KEY (project_id, folder, path, n),
    FOREIGN KEY (project_id, folder, path) REFERENCES book_files ON DELETE CASCADE
);

-- One row per request: request.yml, and its Check state as status.Request's
-- JSON (NULL: the import carried none).
CREATE TABLE book_requests (
    project_id text NOT NULL REFERENCES book_sets(project_id) ON DELETE CASCADE,
    id         text NOT NULL,
    config     bytea NOT NULL,
    state      jsonb,
    PRIMARY KEY (project_id, id)
);

-- One row per new file of a request, by its path under metafore/books/.
CREATE TABLE book_request_files (
    project_id text NOT NULL,
    request_id text NOT NULL,
    path       text NOT NULL,
    data       bytea NOT NULL,
    PRIMARY KEY (project_id, request_id, path),
    FOREIGN KEY (project_id, request_id) REFERENCES book_requests ON DELETE CASCADE
);
