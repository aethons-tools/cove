### Task 4: Migration 0043 and `PgBookStore` as a `TreeStore`

**Files:**
- Create: `internal/jam/migrations/0043_books_tree.sql`, `internal/jam/pgstore_books_tree.go`, `internal/jam/pgstore_books_tree_test.go` (`//go:build integration`)
- Modify: `internal/jam/pgstore_books.go` (`writeTx` at `:654`, `replaceTx`), `internal/jam/pgstore_testhelpers.go:20` (the `TRUNCATE` list)

**Interfaces:**
- Consumes: Task 1, Task 2's `RunTree`, `openPgForUnits` (`pgstore_units_test.go:19`), `TruncateAllForTest`, and `pgSnapshot`/`pgBookReader` (`pgstore_books.go:40-75`).
- Produces: `var _ books.TreeStore = (*PgBookStore)(nil)`, and `pgBookReader` implementing `books.TreeReader`.

- [ ] **Step 1: Write the migration**, with the header comment `-- Books as block trees (metafore/books/architecture/usage/jam/books.md, "The records") …`

```sql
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
```

Add `book_tree_requests, book_tree_page_revisions, book_tree_files, book_tree_pages, book_tree_books,` to the front of `TruncateAllForTest`'s list.

- [ ] **Step 2: Write the failing integration test** in `pgstore_books_tree_test.go`

```go
func TestPgBookTreeStore(t *testing.T) {
	s := openPgForUnits(t)
	bookstest.RunTree(t, func(t *testing.T) bookstest.Stores {
		if err := s.TruncateAllForTest(context.Background()); err != nil { t.Fatal(err) }
		return NewPgBookStore(s.Pool(), bookstest.AsIs)
	})
}
```

Run: `go vet -tags integration ./internal/jam/`
Expected: FAIL to compile (`*PgBookStore` doesn't implement `books.TreeStore`).

- [ ] **Step 3: Implement `pgstore_books_tree.go`.**
  - Add `treeWriteTx(ctx, what, project, fn)`. It runs `SELECT model … FOR UPDATE`, and answers `ErrNotFound` for no row and `ErrModel` when the model isn't `tree`.
  - Change `writeTx` to answer `ErrModel` on a `tree` row. `SetMap` moves to an `anyWriteTx` that doesn't check the model. `replaceTx` answers `ErrModel` when the existing row is `tree`.
  - Tree reads run in `r.snapshot`. Each first checks the model (`treeModelQ`).
  - `NextIDs` runs `UPDATE book_sets SET next_id = next_id + $2 … RETURNING next_id - $2`.
  - `ApplyTree` sets the request `applied` unless `standing` is true (then its state is left alone), bumps `tree_revision`, upserts pages with the new revision, writes a `book_tree_page_revisions` row per written page and a NULL row per removed page, and splits each file path at its first `/`.
  - `TreePagesAt(r)` reads, per page, the latest revision row ≤ r (`DISTINCT ON (page_id) … WHERE revision <= r ORDER BY page_id, revision DESC`), and leaves the page out when that row's `page` is NULL: a page removed at or before r stays removed. Skipping NULL rows instead would bring a removed page back from an older revision. It answers `ErrNotFound` when `r < 1` or `r > tree_revision`.
  - Map 23505 on `book_tree_requests_unit` or `book_tree_requests_pkey` to `ErrExists` (as `isSpecViolation` does).
  - `SwitchToTree`, in one `writeTx`-style transaction on a `marks` row:
    1. Run `ValidateTree`.
    2. Insert books, pages (revision 1), and revision rows.
    3. Insert files and requests, storing each request's `Check` as `check_state` and the requests' `Findings`, joined, as `tree_findings`.
    4. Set `model='tree'`, `tree_revision=1`, and `next_id=GREATEST(next_id, MaxTreeID+1)`.

- [ ] **Step 4: Verify.** Run `go vet -tags integration ./internal/jam/ && go test ./internal/jam/ -run 'Books|Pg'`. Expected: it compiles, and the hermetic tests pass. CI's `store-integration.yml` runs `TestPgBookTreeStore` with no change, because it runs every integration test in `./internal/jam/...`.

- [ ] **Step 5: Commit, and open PR 3a**

```bash
git add internal/jam/migrations/0043_books_tree.sql internal/jam/pgstore_books_tree.go internal/jam/pgstore_books_tree_test.go internal/jam/pgstore_books.go internal/jam/pgstore_testhelpers.go
git commit -m "jam: the tree store on Postgres (migration 0043)"
```

---

## PR 3b: the conversion (hermetic, in `internal/books`)

