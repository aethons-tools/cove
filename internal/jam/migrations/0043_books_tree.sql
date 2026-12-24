-- Books as block trees (metafore/books/architecture/usage/jam/books.md,
-- "The records"): book_sets.model is the per-project switch ('marks' until
-- the one-time conversion), and the tree tables sit next to the marks
-- tables, which stay as they are on a switched project (the rollback).
-- book_sets.next_id numbers node and page ids, tree_revision is the as-is
-- revision, and tree_findings holds the last tree check's findings.
ALTER TABLE book_sets
    ADD COLUMN model text NOT NULL DEFAULT 'marks' CHECK (model IN ('marks', 'tree')),
    ADD COLUMN next_id bigint NOT NULL DEFAULT 1,
    ADD COLUMN tree_revision int NOT NULL DEFAULT 0,
    ADD COLUMN tree_findings jsonb NOT NULL DEFAULT '[]';

CREATE TABLE book_tree_books (
    project_id text NOT NULL REFERENCES book_sets(project_id) ON DELETE CASCADE,
    folder text NOT NULL, name text NOT NULL, title text NOT NULL, label text NOT NULL,
    nav jsonb NOT NULL DEFAULT '[]', internal_areas jsonb NOT NULL DEFAULT '[]',
    public boolean NOT NULL DEFAULT false,
    PRIMARY KEY (project_id, folder));

CREATE TABLE book_tree_pages (
    project_id text NOT NULL, page_id text NOT NULL, folder text NOT NULL, path text NOT NULL,
    label text NOT NULL, title text NOT NULL, front jsonb NOT NULL DEFAULT '[]', doc jsonb NOT NULL,
    revision int NOT NULL,                       -- the as-is revision it last changed at
    PRIMARY KEY (project_id, page_id), UNIQUE (project_id, folder, path),
    FOREIGN KEY (project_id, folder) REFERENCES book_tree_books ON DELETE CASCADE);

-- Each page as it was at each revision it changed at; page NULL: removed then.
CREATE TABLE book_tree_page_revisions (
    project_id text NOT NULL REFERENCES book_sets(project_id) ON DELETE CASCADE,
    page_id text NOT NULL, revision int NOT NULL, page jsonb,
    PRIMARY KEY (project_id, page_id, revision));

CREATE TABLE book_tree_files (
    project_id text NOT NULL, folder text NOT NULL, path text NOT NULL, data bytea NOT NULL,
    PRIMARY KEY (project_id, folder, path),
    FOREIGN KEY (project_id, folder) REFERENCES book_tree_books ON DELETE CASCADE);

CREATE TABLE book_tree_requests (
    project_id text NOT NULL REFERENCES book_sets(project_id) ON DELETE CASCADE,
    id text NOT NULL, unit_id text NOT NULL DEFAULT '', title text NOT NULL DEFAULT '',
    changelog text NOT NULL DEFAULT '', after jsonb NOT NULL DEFAULT '[]',
    standing boolean NOT NULL DEFAULT false, base int NOT NULL DEFAULT 0,
    edits jsonb NOT NULL DEFAULT '[]',
    state text NOT NULL CHECK (state IN ('draft','proposed','approved','building','applied','removed')),
    version int NOT NULL DEFAULT 1, author text NOT NULL DEFAULT '', check_state jsonb,
    PRIMARY KEY (project_id, id));
CREATE UNIQUE INDEX book_tree_requests_unit ON book_tree_requests (project_id, unit_id) WHERE unit_id <> '';
