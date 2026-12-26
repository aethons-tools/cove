# Books block model, phase 3: the tree store, the conversion, and the switch — implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Jam can hold a project's books as block trees and its requests as edits (`books.TreeStore` on `books.Mem` and `jam.PgBookStore`), start books for a new project without git, and move a marks-model project onto trees once, checked, through `jam books switch`.

**Architecture:** Migration `0043` adds the tree tables next to the marks tables. `book_sets.model` is the per-project switch, and the `book_sets` row stays the write lock. `books.MarksToTree` is a pure function from a marks `books.Set` to a `books.TreeSet`. It parses the as-is pages (`anchors.StripMarks` + `tree.FromMarkdown`), and derives each open request's edits from its `anchors.OverlayMarks` goal pages with a content-matching id pass and `tree.Diff`. Then it renders everything back and compares the result with the source. `jam.BooksSwitch` runs it under the project's books lock and stores the result in one `SwitchToTree` transaction. The marks rows stay untouched and read-only, as the rollback.

**Tech Stack:** Go, pgx/Postgres 18 (CI only), `internal/books/tree` from phases 1–2, plain `testing`.

**Spec:** `docs/superpowers/specs/2026-12-23-books-block-model-design.md` (sections "The page model", "Requests as edits", "Cutover", "Conversion"), and the roadmap `docs/superpowers/plans/2026-12-24-books-block-model.md` (decisions 1–8, 11, 14; the Shared Contract's "Store: `internal/books` (phase 3)").

## Global Constraints

- Every change is test-first and hermetic: `books.Mem` for store users, `httptest` for routes. Postgres-only tests carry `//go:build integration`.
- Migrations: next number is `0043`. Plain SQL, embedded, one transaction, header comment naming the owner doc, no down migrations.
- Nothing in phases 1–5 changes behaviour for a project that isn't switched. The switch is per project (`book_sets.model = 'tree'`). Every new route refuses an unswitched project with 409 and the message "this project's books aren't on the block model yet".
- New Go code follows the house style: plain English doc comments citing the owner doc by section; plain `testing` table tests, no testify.
- Postgres tests can't run in the studio (Docker Hub is blocked). The Pg store is written to pass `bookstest`'s contract suite in CI (`store-integration.yml`).
- The Shared Contract's names are fixed. This phase adds names (listed in each task's Interfaces block and in "Contract notes") but renames none.
- The conversion is called `MarksToTree` (and the trigger "the switch"). Never `Convert`: that name already means protophor → marks (`books.ConvertSet`, `Store.Convert`, `jam.ConvertBooks`).
- Ids: node ids are `n` + base 36 of a per-project counter, and page ids are `p` + the same counter's next value. They're never reused.
- Page labels are stored, not derived: the conversion freezes `books.PageLabel(bookLabel, path, asIsText)` into `Page.Label`.
- Docs: the owner pages are updated through a Jam request on this phase's work item, exported with `book_export`.
- Commits end with `Co-Authored-By: Claude Opus 5.5 (1M context) <noreply@anthropic.com>`. PR bodies end with `🤖 Generated with [Claude Code](https://claude.com/claude-code)`.

## Review Focus

1. **A request that adds one table row or list item.** It must convert to one `insert` under that table or list, never to a whole-table delete and insert. Task 6 pins it (`TestMarksToTreeRequestAddsOneRow`).
2. **Request B is after request A, and B rewords text that A adds.** B's edit must name A's node id, not a fresh one, and both goals must render back. Task 6 pins it (`TestMarksToTreeAfterChain`).
3. **Links with fragments.** A link to `other.md#some-heading`, an in-page `#frag`, and a fragment that names no heading each convert correctly: the first two become `page:p…#n…` and render back to the original link, and the third keeps the page link with the fragment in `attrs.fragment`, as phase 1's `ResolveLinks` does, and reports `link-fragment` (info). Task 5 pins it (`TestMarksToTreeLinks`).
4. **A second switch, or a switch that fails halfway.** A second switch answers 409. A switch whose store write fails leaves the project on marks with no tree rows. Neither changes anything. Task 2 pins it ("a bad switch changes nothing") and so does Task 7 (`TestBooksSwitchTwice`).
5. **A new id after the switch.** It must never collide with an id the conversion used, including ids inside request edits. Task 2 pins it ("ids after a switch").

---

## File structure

| File | Responsibility |
| --- | --- |
| `internal/books/tree_store.go` (new) | The contract's store types and interfaces, plus `ErrModel`, `ErrInvalid`, `ModelMarks`/`ModelTree`, `ValidateTree`, `ParseTreeID`, `MaxTreeID`, `FindingsFromProblems`, `StatusFromState` |
| `internal/books/check.go` | `Finding` gains `Page`, `Node` |
| `internal/metafore/status/status.go`, `internal/books/anchors/model.go`, `internal/jam/userui/apitypes.go` | `status.Stale`, `anchors.Stale` and `userui.BookStale` each gain `Node` (code converts between them by struct type, so they change together) |
| `internal/books/tree/edit.go` (phase 2's file declaring `Edit`) | `NavEntry`, `Edit.Nav` (op `nav`; `Edit.Book` is phase 2's) |
| `internal/books/bookstest/tree.go` (new) | `RunTree`, the `TreeStore` contract suite, and `TreeFixture` |
| `internal/books/mem_tree.go` (new), `internal/books/mem.go` | `Mem` as a `TreeStore`, and marks writes refused on a tree project |
| `internal/jam/migrations/0043_books_tree.sql` (new) | The tree tables |
| `internal/jam/pgstore_books_tree.go` (new), `internal/jam/pgstore_books.go` | `PgBookStore` as a `TreeStore`, and marks writes refused on a tree project |
| `internal/books/marks_match.go` (new) | `matchIDs`: the content-matching id pass, used only by the conversion |
| `internal/books/marks_to_tree.go` (new) | `MarksToTree`, `TreeSet`, as-is pages, books, nav, files, links, and the round-trip check |
| `internal/books/marks_to_tree_requests.go` (new) | Each request's edits, the after chain, the request round-trip check, and Check state |
| `internal/books/stored.go` | `StoredSetAll` |
| `internal/jam/books_tree_switch.go` (new) | `BooksSwitch`, `TreeSwitchReport` |
| `internal/jam/books_tree_settings.go` (new) | `BookSettings`, `BookPut`: create a book set and put a book |
| `internal/jam/books_tree_admin.go` (new) | `WithBooksAdmin`: the admin routes for the switch and book settings |
| `internal/jam/adminclient/adminclient.go` | `SwitchBooks`, `PutBook` |
| `cmd/jam/books_tree.go` (new), `cmd/jam/books_verify.go`, `cmd/jam/main.go` | `jam books switch`, `jam books put-book`, and the wiring |

Phases 1–2 (`internal/books/tree`) must be merged first.

---

## PR 3a: the tree store

### Task 1: Store types, errors, and id helpers

**Files:**
- Create: `internal/books/tree_store.go`, `internal/books/tree_store_test.go`
- Modify: `internal/books/check.go:23-30` (`Finding`), `internal/metafore/status/status.go:51-54` (`Stale`), `internal/books/anchors/model.go:42` (`anchors.Stale`), `internal/jam/userui/apitypes.go:1005` (`BookStale`), `web/app/src/api/types.ts` (regenerated), and phase 2's file declaring `tree.Edit` (plus its test)

**Interfaces:**
- Consumes: `tree.Page`, `tree.Node`, `tree.Edit`, `tree.Problem`, `tree.State`, `tree.IDs`, `tree.Counter`, `tree.Edit.Book` (phases 1–2); `status.Request`; `CleanName` (`bundle.go:122`); the `label` regexp (`check.go:45`).
- Produces the Shared Contract's `TreeBook`, `NavEntry`, `TreeRequest`, `TreeReader`, and `TreeStore`, verbatim, with these additions:
  - `TreeBook` gets JSON tags: `folder`, `name`, `title`, `label`, `nav`, `internalAreas,omitempty`, `public`.
  - `NavEntry` is declared in `tree` as `tree.NavEntry` (with an added `URL string \`json:"url,omitempty"\``), and `books.NavEntry = tree.NavEntry` is an alias.
  - `TreeRequest` gets `Standing bool`.
  - `TreeReader` gets `TreePagesAt(ctx, project string, revision int) ([]tree.Page, error)` and `TreeFindings(ctx, project string) ([]Finding, error)`.
  - New in `books`:
    - `const ModelMarks, ModelTree = "marks", "tree"`
    - `var ErrModel` ("books: the project's books are on the other model")
    - `var ErrInvalid` ("books: invalid")
    - `func ValidateTree(books []TreeBook, pages []tree.Page, files []File, requests []TreeRequest) error`, which wraps `ErrInvalid`
    - `func ParseTreeID(id string) (int64, bool)`
    - `func MaxTreeID(pages []tree.Page, requests []TreeRequest) int64`
    - `func FindingsFromProblems(ps []tree.Problem) []Finding`
    - `func StatusFromState(s tree.State) status.Request`
    - `func NavHash(nav []NavEntry) string`: a nav edit's `Base`, the first 16 hex digits of SHA-256 over `json.Marshal(nav)`, a nil nav marshalled as `[]`. The conversion writes it (Task 6) and phase 4 checks and fills nav `Base`s with it.
  - `Finding` gets `Page string \`json:"page,omitempty"\`` and `Node string \`json:"node,omitempty"\``. `status.Stale` gets `Node string \`json:"node,omitempty"\``, and so do `anchors.Stale` and `userui.BookStale`, in the same task: `books.Check` converts `status.Stale(x)` from an `anchors.Stale` (`check.go:421`), and `userui.bookCheck` converts `BookStale(st)` from a `status.Stale` (`userui/books.go:160`). A Go conversion between struct types needs identical fields, so adding `Node` to one alone breaks the build. The marks code never sets it.
  - `tree.Edit` gets `Nav []NavEntry \`json:"nav,omitempty"\``. Op `nav` means "set book `Book`'s whole nav to `Nav`", with `Base` = `NavHash(old nav)`. `Edit.Book` is phase 2's field (the page's book for `add-page` and `move-page`); op `nav` reuses it, and this phase doesn't declare it again.
  - Ids come from phase 1's `tree.Counter` (`N` is the last id given; `Next` increments it). This phase adds no counter of its own. A counter that continues a set already holding ids starts at `&tree.Counter{N: MaxTreeID(pages, requests)}`; the stores keep `next_id = MaxTreeID+1` for the same reason (Tasks 3 and 4).

- [ ] **Step 1: Write the failing tests** in `internal/books/tree_store_test.go`

```go
func TestParseTreeID(t *testing.T) {
	// "n1"→1,true; "p10"→36,true; "nz"→35,true; ""/"n"/"x1"/"n-1"/"nA"→0,false
}
func TestMaxTreeID(t *testing.T) {
	// The page ids, every node id in each Doc, and in each request's edits: Node, Parent,
	// After, and ids inside Content, Was, and Now. A fixture whose largest id is "n1z"
	// (in an insert edit's Content) → 71.
}
func TestValidateTree(t *testing.T) {
	// Table; each case wants errors.Is(err, books.ErrInvalid):
	// "book folder with /", "book with no name", "label not a prefix" ("x"), "folder twice",
	// "page id twice", "page in no book", "two pages at one path", "node id twice across pages",
	// "page id not p…", "nav names a page of another book", "file path not <folder>/<path>",
	// "request id twice". Plus the clean fixture → nil.
	// Two requests on one unit → errors.Is(err, books.ErrExists).
}
func TestFindingsFromProblems(t *testing.T) {
	// tree.Problem{Level:"decision", Code:"stale", Page:"p1", Node:"n4", Request:"COV-1", Message:"m"}
	// → books.Finding{Level:"decision", Code:"stale", Request:"COV-1", Page:"p1", Node:"n4", Message:"m"} (File "", Line 0)
}
func TestNavHash(t *testing.T) {
	// nil and an empty nav hash alike (a nil nav is marshalled as []); reordering two entries changes the hash; it is 16 lowercase hex digits
}
func TestStatusFromState(t *testing.T) {
	// tree.State{Ready:true, Conflicts:[]string{"COV-2"}, Stale: []tree.Problem{{Page:"p1", Node:"n4"}}, Errors:0}
	// → status.Request{Ready:true, Conflicts:[COV-2], Stale:[{Page:"p1", Node:"n4"}], BlockedBy:[], NotAfter:[], DeadLinks:[]}
	// Every stale maps to Stale{Page, Node, Field}. A stale front edit (phase 2: code "stale", Node "", Field "summary")
	// maps to Stale{Page: "p1", Field: "summary"}, as marks requests name the field today.
	// DeadLinks lists each dead link's Message.
}
```

In phase 2's `tree` test file, add `TestEditNavJSON`. It checks that `Edit{Op:"nav", Book:"help", Nav:[]NavEntry{{Page:"p1", Title:"Start", Children:[]NavEntry{{URL:"https://x"}}}}}` marshals to `{"op":"nav","book":"help","nav":[{"page":"p1","title":"Start","children":[{"url":"https://x"}]}]}` and back.

- [ ] **Step 2: Run the tests and see them fail**

Run: `go test ./internal/books/ ./internal/books/tree/ -run 'ParseTreeID|MaxTreeID|ValidateTree|FindingsFromProblems|StatusFromState|NavHash|EditNavJSON'`
Expected: FAIL (undefined: `books.ParseTreeID`, …).

- [ ] **Step 3: Implement the types and helpers** in `internal/books/tree_store.go` (and the `tree` additions)

Write each interface method's doc comment with the contract rules that Task 2 tests:
- Lists come sorted: books by folder, pages and files by path, requests by id.
- Each read sees one moment, and each write is one transaction.
- On a project with no `book_sets` row, every method except `CreateBookSet` and `SwitchToTree` answers `ErrNotFound`.
- On a marks project, `Model` answers `"marks"` and every other tree method answers `ErrModel`.
- `TreeFiles` gives paths inside the book, while `SwitchToTree`'s and `ApplyTree`'s `files` give `<folder>/<path>`.
- Empty lists read back as nil.

`StatusFromState` maps `tree.State` field by field. It makes nil lists empty, as `books.Check` does today.

- [ ] **Step 4: Run the tests and see them pass**

Run: the Step 2 command. Expected: PASS. Then run `go build ./... && go vet ./internal/books/... ./internal/jam/userui/` (the three `Stale` types still convert), `go generate ./internal/jam/userui/` (`BookStale` gains `node?` in `types.ts`) and `./scripts/app-types-check.sh`.

- [ ] **Step 5: Commit**

```bash
git add internal/books/tree_store.go internal/books/tree_store_test.go internal/books/check.go internal/metafore/status/status.go internal/books/anchors/model.go internal/jam/userui/apitypes.go web/app/src/api/types.ts internal/books/tree/
git commit -m "books: the tree store's types, errors and id helpers"
```

### Task 2: The `TreeStore` contract suite

**Files:**
- Create: `internal/books/bookstest/tree.go`

**Interfaces:**
- Consumes: everything Task 1 produces, plus the suite's existing helpers `fixture(commit)`, `replace`, `notFound`, and `errBoom` (`bookstest.go`).
- Produces:
  - `type Stores interface{ books.Store; books.TreeStore }`
  - `func RunTree(t *testing.T, newStore func(t *testing.T) Stores)`
  - `func TreeFixture() ([]books.TreeBook, []tree.Page, []books.File, []books.TreeRequest)`. The fixture has books `help` and `architecture` (label `arch/`); pages `p1` `help/start.md` and `p2` `help/usage/run.md` (with a level-2 heading, so a number attr round-trips), and `p3` `architecture/index.md`; file `help/images/a.png`; request `COV-1` (Approved, unit `wrk_1`, after none, `Base` 1, one `text` edit on `n5` and one `insert` whose content holds `n1z`); and request `COV-2` (Applied, unit `wrk_2`, no edits).

- [ ] **Step 1: Write the suite.** Each subtest gets a fresh store, imports `fixture("c1")` with `replace` where it needs a marks project, and compares with `books.SameJSON`, so Mem and Pg compare after JSON round trips.

| Subtest | Assertions |
| --- | --- |
| `tree reads on no project` | `Model`, `TreeBooks`, `TreePages`, `TreePage`, `AsIsRevision`, `TreeRequests`, `TreeSpec`, `TreeFindings`, and `NextIDs` each give `ErrNotFound` |
| `an imported project is on marks` | `Model` = `"marks"`. `TreeBooks`, `TreePages`, `TreeRequests`, `PutBook`, `NextIDs`, `CreateTreeRequest`, `SetTreeCheck`, and `ApplyTree` each give `ErrModel` |
| `create a book set` | `CreateBookSet` → `Model` = `"tree"`, `AsIsRevision` = 0, `TreeBooks` empty, and `Commit` = `""`. A second `CreateBookSet` gives `ErrExists`. `CreateBookSet` on an imported project gives `ErrExists` and leaves it on marks |
| `put a book` | `PutBook(help)` → `TreeBooks` = `[help]`. A second put with a new title replaces it. Refusals that change nothing: folder `a/b`, no name, label `x`, and nav naming page `p9` each give `ErrInvalid` |
| `ids` | On a created set, `NextIDs(3)` = `[n1 n2 n3]` and `NextIDs(1)` = `[n4]`. `NextIDs(0)` and `NextIDs(10001)` give `ErrInvalid` |
| `switch` | `SwitchToTree(TreeFixture())` on the imported project gives `Model` = `"tree"` and `AsIsRevision` = 1. `TreeBooks`, `TreePages("help")`, `TreePage("p3")`, `TreeFiles("help")` (path `images/a.png`), `TreeRequests`, and `TreeSpec("wrk_1")` give the fixture back. The marks reads still give the import (`Commit` = `c1`, and `Pages("help")` is unchanged). `UpdateRequest`, `Apply`, `SetCheck`, `Replace`, and `CreateRequest` give `ErrModel`. `SetMap` still stands. A second `SwitchToTree` gives `ErrModel` |
| `ids after a switch` | `NextIDs(1)` after the switch gives an id whose `ParseTreeID` is greater than `MaxTreeID` of the fixture (that is, > 71) |
| `a bad switch changes nothing` | For each `ValidateTree` refusal (two cases are enough: page id twice, and two requests on one unit), the switch gives `ErrInvalid`/`ErrExists`, `Model` stays `"marks"`, and `TreeBooks` gives `ErrModel`. A switch of a project with no row gives `ErrNotFound` |
| `tree requests` | `CreateTreeRequest` gives `Draft` v1 with the author kept. A duplicate id and a second request on a unit each give `ErrExists`. `TreeSpec("")` gives `ErrNotFound`. `UpdateTreeRequest` setting `Title` and `Edits` gives v2. An older version gives `ErrVersion`. The edit's own `errBoom` gives `errBoom` with nothing changed. An edit to `Proposed` stands, and an edit to `Applied` gives `ErrState`. An edit's changes to `ID`, `Unit`, `Version`, `Author`, `Check`, and `Findings` are dropped. Editing an applied request gives `ErrState`. `SetTreeRequestState(Approved)` keeps the version, and a move `CanSet` refuses gives `ErrState` |
| `apply` | `ApplyTree("COV-1", [p1 with a new doc], ["p2"], [help/images/b.png])` gives the request `Applied` and `AsIsRevision` = 2. `TreePage("p1")` is the new doc, `TreePage("p2")` gives `ErrNotFound`, and `TreeFiles` has both images. `TreePagesAt(1)` gives the old p1, p2, and p3. `TreePagesAt(2)` gives the new p1 and p3, and no p2 (removed at 2). `TreePagesAt(0)` and `TreePagesAt(3)` give `ErrNotFound` (revision 3 doesn't exist yet). Then, after a third landing that changes only p3, `TreePagesAt(3)` gives the new p1 and the newest p3, still with no p2, and `TreePagesAt(4)` gives `ErrNotFound`. `ApplyTree` on a `Draft` gives `ErrState`, with the revision unchanged. `ApplyTree` on an approved request with `Standing` set stores its pages and bumps the revision, but leaves its state `Approved` (and a building one `Building`): phase 4 then clears its edits |
| `check` | `SetTreeCheck(findings, {"COV-1": ready})` → `TreeRequest("COV-1").Check` = ready, `.Findings` = its findings, and `TreeFindings` = all. A second call without COV-1 sets its `Check` to nil |
| `view tree` | Inside `ViewTree`, a `PutBook` made from another goroutine isn't seen. After the read it is |

- [ ] **Step 2: Commit** (the suite compiles but isn't run yet: Tasks 3 and 4 run it)

```bash
git add internal/books/bookstest/tree.go
git commit -m "bookstest: the TreeStore contract suite"
```

### Task 3: `Mem` as a `TreeStore`

**Files:**
- Create: `internal/books/mem_tree.go`
- Modify: `internal/books/mem.go` (`memProject` gets `model string`, `nextID int64`, `revision int`, `tree *memTree`; marks writes refuse a tree project), `internal/books/mem_test.go`

**Interfaces:**
- Consumes: Task 1's types; `copyJSON` (`mem.go:733`) for JSON round-trip parity with Postgres.
- Produces: `var _ TreeStore = (*Mem)(nil)`.

- [ ] **Step 1: Write the failing test** in `internal/books/mem_test.go`

```go
func TestMemTree(t *testing.T) {
	bookstest.RunTree(t, func(*testing.T) bookstest.Stores { return books.NewMem(bookstest.AsIs) })
}
```

- [ ] **Step 2: Run it and see it fail**

Run: `go test ./internal/books/ -run 'TestMem'`
Expected: FAIL (`*books.Mem` doesn't implement `books.TreeStore`).

- [ ] **Step 3: Implement it in `internal/books/mem_tree.go`.**
  - `memTree` holds `books map[folder]TreeBook`, `pages map[id]tree.Page`, `history map[id][]pageRev` (`pageRev{revision int; page *tree.Page}`, where nil is a tombstone), `files map["folder/path"][]byte`, `requests map[id]TreeRequest`, `findings []Finding`, and `states`.
  - Every stored and returned page, request, and book goes through `copyJSON`.
  - `ViewTree` clones the project as `View` does.
  - In `mem.go`, `Replace`, `ReplaceChecked`, `CreateRequest`, `UpdateRequest`, `SetRequestState`, `Apply`, `Remove`, `SetCheck`, `SetCopyCursor`, and `Convert` answer `ErrModel` when `p.model == ModelTree`. `SetMap` doesn't.
  - `SwitchToTree` runs `ValidateTree` before it mutates anything, and sets `nextID = max(nextID, MaxTreeID+1)`.

- [ ] **Step 4: Run the tests and see them pass**

Run: `go test ./internal/books/...`
Expected: PASS (`TestMem` is unchanged, and `TestMemTree` is new).

- [ ] **Step 5: Commit**

```bash
git add internal/books/mem.go internal/books/mem_tree.go internal/books/mem_test.go
git commit -m "books: Mem holds a project's books as trees"
```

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

### Task 5: `MarksToTree`: books, as-is pages, nav, files, links, and the round-trip check

**Files:**
- Create: `internal/books/marks_to_tree.go`, `internal/books/marks_to_tree_test.go`

**Interfaces:**
- Consumes:
  - From `anchors`: `StripMarks`
  - From `books`: `MarkTree(set)` (`check.go:440`), `BookPages`, `NavFiles`, `IsNav`, `PageLabel`, `ParseBookConfig`, `BookTitle`
  - From `tree` (phase 1): `FromMarkdown`, `ResolveLinks`, `PagesResolver`, `RelativeLinks`, `RoundTrip`, `MarkdownOptions`, `HeadingText`, `Counter`, used the way phase 1's contract note 3 describes (`FromMarkdown(…, nil)` over every page, then `ResolveLinks`). This task writes no link resolution, slugging, or normalisation of its own.
- Produces:

```go
// TreeSet is a project's books as MarksToTree gives them, what SwitchToTree stores.
type TreeSet struct {
	Books    []TreeBook
	Pages    []tree.Page   // sorted by book, then path
	Files    []File        // Path is "<folder>/<path in the book>"
	Requests []TreeRequest // sorted by id
}
// MarksToTree is the one-time move of a marks set onto block trees
// (books.md, "The block model"; the design's "Conversion"). set.Requests holds
// every request, open or closed. ids gives every id. Error-level problems mean
// the set mustn't be switched.
func MarksToTree(set Set, ids tree.IDs) (TreeSet, []tree.Problem)
```

  Problem codes:
  - New here, errors: `bad-book`, `bad-request`, `request-left-out`, `after-cycle`, `request-round-trip`
  - New here, infos: `excluded-page`, `nav-entry`
  - Passed through from phase 1, with `Page` set: `FromMarkdown`'s (`unsupported-markdown` and `duplicate-id` errors; `table-cells` and `link-definition` infos), and `ResolveLinks`' (`dead-link` and `link-fragment` infos)
  - `RoundTrip`'s `round-trip-tree`, `round-trip-ids` and `round-trip-text`, with their codes kept and their level raised to `error`. The spec's "Conversion" step 3 makes any difference past phase 1's normalisation a reason not to switch, so the reformat that `RoundTrip` leaves to a person (`round-trip-text`, a `decision` elsewhere) blocks the switch here.

  Each problem's `Message` starts with the page's `<folder>/<path>`, so an operator can find it.

- [ ] **Step 1: Write the failing tests.** Each builds a `Set` inline, the way `check_test.go`'s `newCheckSet` does.

```go
func TestMarksToTreeBooks(t *testing.T) {
	// help (book.yml name: jam, title: Jam manual, nav: [nav.md, projects/nav.md], internal_areas: [ops]) and
	// architecture (label arch/). The navs are nav.md "* [Start](start.md)\n* Concepts\n  * [Run](usage/run.md)\n"
	// and projects/nav.md "* [Change](../change.md)\n* [Site](https://example.com)\n* [Gone](nope.md)\n".
	// want TreeBook{Folder:"help", Name:"jam", Title:"Jam manual", Label:"", InternalAreas:["ops"], Public:false,
	//   Nav: [{Page:<id of help/start.md>, Title:"Start"}, {Title:"Concepts", Children:[{Page:<run>, Title:"Run"}]},
	//         {Page:<change>, Title:"Change"}, {URL:"https://example.com", Title:"Site"}]}
	// (the nav files' entries joined in book.yml's order). An info nav-entry names "Gone".
	// The nav files and book.yml are neither pages nor files.
}
func TestMarksToTreePages(t *testing.T) {
	// A page with front matter (id: run-it, summary: "x", read_when: [a, b]) and request marks (an mf-ins, an mf-del):
	// Page.Path "usage/run.md", Book "help", Label PageLabel("arch/", path, asIs) = "arch/run-it",
	// Front keeps all three keys in order with raw YAML values, Title = the H1, the ID starts with "p",
	// and every block has a unique "n…" id. No page id or node id repeats across the set.
	// No error problems. tree.RoundTrip(StripMarks(text), page, PagesResolver(set), {Links: RelativeLinks(page, set)}) is empty.
}
func TestMarksToTreeLinks(t *testing.T) {
	// a.md has "# Intro" and links "[x](b.md#second-part)", "[y](#intro)", "[z](b.md#nowhere)"; b.md has "## Second part".
	// The link marks' hrefs are "page:<b>#<id of b's Second part heading>", "page:<a>#<a's Intro heading>",
	// and "page:<b>" with attrs.fragment "nowhere" (one info link-fragment, its Message starting "help/a.md").
	// The round trip passes for a.md: ToMarkdown writes all three links back as they were.
	// c.md links "[w](./b.md)": the href is "page:<b>", and c.md fails the round trip with one error round-trip-text,
	// since ToMarkdown writes "b.md" and phase 1's normalisation (a closed list) doesn't fold "./". Cove's books have none.
}
func TestMarksToTreeFiles(t *testing.T) {
	// help/images/a.png → TreeSet.Files {Path:"help/images/a.png", Data:same}. With book.yml exclude: [drafts/],
	// drafts/x.md is a file, not a page, and gives an info excluded-page.
}
func TestMarksToTreeRoundTripFailureIsAnError(t *testing.T) {
	// Arrange a page FromMarkdown can't render back (phase 1 lists what it normalises; pick a construct
	// its round-trip test excludes, or stub through an unexported var roundTrip = tree.RoundTrip).
	// want one problem, level error, code round-trip-text (or round-trip-tree), Page = its id, and a Message
	// starting "help/<path>" and naming the first differing line.
}
func TestMarksToTreeBadBook(t *testing.T) {
	// A book.yml with no title gives an error bad-book naming "help/book.yml".
}
```

- [ ] **Step 2: Run the tests and see them fail.** Run `go test ./internal/books/ -run MarksToTree`. Expected: FAIL (undefined `books.MarksToTree`).

- [ ] **Step 3: Implement it.** The order isn't determined by the signature, so here it is:

```text
1. Books: for each set.Books b, ParseBookConfig(b.Folder+"/book.yml", b.Config) (any finding → bad-book),
   TreeBook{Folder, Name: cfg.Name, Title: BookTitle(b.Book), Label: b.Label, InternalAreas: book.yml internal_areas}.
2. Pages, pass 1: for each b, for each file f with BookPages(b.Book)(f.Path), in folder then path order:
   text := anchors.StripMarks(f.Data); p, probs := tree.FromMarkdown(folder, path, text, ids, nil).
   FromMarkdown gives the page its id first, then its blocks (phase 1, "Ids"). p.Label = PageLabel(b.Label, path, text).
   Collect the pages into pages (tree.Pages) and pass probs through.
3. Pages, pass 2: resolver := tree.PagesResolver(pages); for each p, tree.ResolveLinks(p, resolver).
   Pass its dead-link and link-fragment problems through. An unmatched fragment stays in attrs.fragment.
4. Nav: parse each NavFiles(b) file with tree.FromMarkdown(folder, navPath, data, &tree.Counter{}, nil) (a scratch
   counter: the nav page's own ids are thrown away), then tree.ResolveLinks(navPage, resolver). The first
   bullet_list's list_items become NavEntry{Title: tree.HeadingText of the item's paragraph, Page: the page id of its
   "page:" link, or URL: its absolute link, Children: from the nested list}. A link left as a relative href (a
   dead-link) drops the entry with an info nav-entry.
5. Files: every other file of b except book.yml, the nav files and ".manifest" → File{folder/path, data};
   an excluded .md also gives excluded-page.
6. Round trip, per page: tree.RoundTrip(text, p, resolver, tree.MarkdownOptions{Links: tree.RelativeLinks(p, pages)}).
   Each problem it gives is kept with its code, raised to level error, with the page's <folder>/<path> in front of
   its Message.
```

- [ ] **Step 4: Run the tests and see them pass.** Run `go test ./internal/books/ -run MarksToTree`. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/books/marks_to_tree.go internal/books/marks_to_tree_test.go
git commit -m "books: MarksToTree moves a marks set's pages, books and nav onto trees"
```

### Task 6: `MarksToTree`: requests as edits

**Files:**
- Create: `internal/books/marks_match.go`, `internal/books/marks_match_test.go`, `internal/books/marks_to_tree_requests.go`, `internal/books/marks_to_tree_requests_test.go`

**Interfaces:**
- Consumes:
  - From Task 5: `MarksToTree` internals (the as-is pages, nav parsing, and the round-trip step)
  - From `tree` (phase 1): `FromMarkdown`, `ResolveLinks`, `PagesResolver`, `RelativeLinks`, `RoundTrip`, `Counter`
  - From `anchors`: `OverlayMarks(b, ids) *Overlaid` (`markoverlay.go:19`), with `Overlaid.Pages`, `.Changes`, `.Applied`, and `.Left`; `ParseMarkRequest` (via `MarkTree`); `MarkRequest.{Title, Changelog, Standing, After, Files}`
  - From `tree`: `Diff`, `Apply`, `Check`, `Hash`, `RequestEdits`
  - From Task 1: `FindingsFromProblems`, `StatusFromState`
- Produces:
  - `func matchIDs(base, goal *tree.Node, relabel map[string]string)` (unexported)
  - The requests in `TreeSet.Requests`. Every converted request, open or closed, keeps `ID`, `Unit`, `State`, `Version`, and `Author` from its `books.Request` row, and `Title`, `Changelog`, `After`, and `Standing` from its `MarkRequest` (`ParseMarkRequest`; a closed request whose config doesn't parse keeps them empty). Each open one also has `Base` = 1 (`const SwitchRevision = 1`), its `Edits`, `Check`, and `Findings`. Each closed one has no edits and a nil `Check`. `Standing` comes only from here: no phase gives `TreeCreate`, `TreeOp`, or the `fields` op a standing input, so only a converted request can be standing (the cove *Fixes* request is one).

- [ ] **Step 1: Write the failing `matchIDs` tests** in `marks_match_test.go`. Build the trees with `tree.FromMarkdown` and two `tree.Counter`s, `{}` for the base and `{N:1000}` for the goal.

```go
func TestMatchIDsSameTextKeepsEveryID(t *testing.T)   // identical pages: every goal block id == the base id at the same place
func TestMatchIDsAddedRow(t *testing.T)               // a table with one row added: the table, the other rows and the cells keep their ids; only the new row (and its cells) keep goal ids
func TestMatchIDsRewordedParagraph(t *testing.T)      // "The quick brown fox jumps." → "The quick red fox jumps.": the paragraph keeps its base id
func TestMatchIDsUnrelatedParagraph(t *testing.T)     // a paragraph replaced by one sharing under half its words keeps its goal id (an insert and a delete)
func TestMatchIDsListItemInserted(t *testing.T)       // an item inserted mid-list: the list and every other item keep their ids
func TestMatchIDsRelabelMap(t *testing.T)             // relabel maps each matched goal id to its base id, and nothing else
```

- [ ] **Step 2: Run them and see them fail.** Run `go test ./internal/books/ -run MatchIDs`. Expected: FAIL.

- [ ] **Step 3: Implement `matchIDs`.** The algorithm isn't determined by the tests alone:

```text
matchIDs(a, b): b takes a's id (relabel[b.id] = a.id). A node whose children are inline (text) stops here:
tree.Diff does the words. Otherwise, over the block children A and B:
  key(n) = n.Type + the JSON of n with every attrs.id removed.
  LCS over the keys gives exact pairs; give each pair's subtree the base ids, walking both in step.
  For each gap between exact pairs (the runs A', B'), walk B' in order. A goal node b pairs with the first
  a in A', after the last a paired in this gap, that has b's Type and either
    dice(words(a), words(b)) >= 0.5   (words: the plain text split on spaces, as a multiset), or
    is a container (list, table, table_row, blockquote, note, internal, definition_list) and is the only node
    of its Type in both A' and B'.
  Each such pair recurses matchIDs(a, b). An unpaired goal node keeps its ids (an insert);
  an unpaired base node is gone (a delete). Moves aren't looked for.
```

- [ ] **Step 4: Run them and see them pass.** Run the Step 2 command. Expected: PASS.

- [ ] **Step 5: Write the failing request tests** in `marks_to_tree_requests_test.go`. Each request's `Config` is a marks `request.yml`, as `check_test.go` writes them.

```go
func TestMarksToTreeRequestAddsOneRow(t *testing.T) {
	// COV-1 adds a table row inside an mf-ins around the row's line.
	// want COV-1.Edits == exactly one Edit{Op:"insert", Page:<page>, Parent:<the table's id>, After:<the last row's id>}
	// whose Content is a table_row. Title and Changelog come from request.yml, Base == 1, State and Version are kept,
	// and Check.Ready is true.
}
func TestMarksToTreeOpenRequestFields(t *testing.T) {
	// three open requests: COV-1 (unit wrk_1, author user:ada, Approved, version 4), COV-2 (request.yml after: [COV-1]),
	// and COV-3 (request.yml standing: true, Building).
	// each TreeRequest keeps ID, Unit, Title, Changelog, State, Version and Author from its row and request.yml;
	// COV-2.After == [COV-1]; COV-3.Standing == true and COV-1.Standing == false.
}
func TestMarksToTreeRequestRewordsWords(t *testing.T) {
	// a change (mf-del then mf-ins) of one word in a paragraph → one Edit{Op:"text", Node:<the paragraph's as-is id>}
}
func TestMarksToTreeRequestPagesAndFront(t *testing.T) {
	// a new page (request file help/new.md), removes: [help/old.md], a front change on start.md (summary), and an image file:
	// edits include add-page (Path "new.md", Label PageLabel(book label, "new.md", text), the Content doc),
	// remove-page (Page: old's id), front (Field "summary", Value the new raw YAML), and add-file (Path "help/images/x.png", Data base64).
}
func TestMarksToTreeRequestNav(t *testing.T) {
	// COV-1 adds "* [New](new.md)" to nav.md inside an mf-ins:
	// one Edit{Op:"nav", Book:"help", Nav: as-is nav + {Page:<new page id>, Title:"New"}, Base: books.NavHash(the as-is nav)}
}
func TestMarksToTreeAfterChain(t *testing.T) {
	// COV-1 adds a paragraph; COV-2 (after: [COV-1]) rewords that paragraph's text.
	// COV-2's edits are one text edit whose Node == the Content id of COV-1's insert.
	// tree.Apply(asIs, COV-1 then COV-2 edits) renders to COV-2's goal.
}
func TestMarksToTreeRequestRefusals(t *testing.T) {
	// table: an open request whose request.yml isn't a mapping → error bad-request;
	// two requests in conflict (both change one word) → error request-left-out naming "conflict" for the one OverlayMarks leaves out;
	// COV-1 after COV-2 after COV-1 → error after-cycle.
}
func TestMarksToTreeClosedRequests(t *testing.T) {
	// COV-9, Applied, unit wrk_9, version 3 → TreeRequest{ID:"COV-9", Unit:"wrk_9", State:Applied, Version:3, Title from its config}, no edits, Check nil;
	// COV-8, Applied, with standing: true in its request.yml → Standing true
}
func TestMarksToTreeCoveSnapshot(t *testing.T) {
	// coveSnapshot(t): read tree/testdata/cove-metafore.tar.gz (phase 1's copy, roadmap decision 15) into a Set (one BookFiles per folder under
	// metafore/books/, with book.yml as Config, and metafore/requests/COV-877 as a Request), then books.ConvertSet.
	// MarksToTree(set, &tree.Counter{}) gives no error problems, ≥150 pages, both books, and COV-877 with ≥1 edit
	// and every edit naming a page in the set.
	// Keep coveSnapshot a separate helper: when phase 6 removes ConvertSet, it freezes this Set as
	// testdata/cove-marks.json.gz and repoints coveSnapshot at that file.
}
```

- [ ] **Step 6: Run them and see them fail.** Run `go test ./internal/books/ -run 'MarksToTree(Request|OpenRequest|AfterChain|Closed|Cove)'`. Expected: FAIL.

- [ ] **Step 7: Implement the requests** in `marks_to_tree_requests.go`. The algorithm:

```text
marks := MarkTree(set with only the open requests); asIs := Task 5's pages as tree.Pages.
Order the open requests by their After (open ones only); a cycle → after-cycle for its members.
done := map[id][]tree.Edit; navOf := map[id]map[folder][]NavEntry
Every request, open or closed: TreeRequest{ID, Unit, State, Version, Author} from its books.Request row, and
  {Title, Changelog, After, Standing} from ParseMarkRequest(its Config) (open: After is MarkRequest.After as written).
For each open request R, in order (Broken → bad-request, skip):
  o := anchors.OverlayMarks(marks, []string{R}); R in o.Left → request-left-out (reason, With), skip.
  closure := o.Applied without R.
  base, probs := tree.Apply(asIs, the non-nav edits of closure, in o.Applied order); any probs → request-round-trip.
  baseNav := the as-is navs, each replaced by the last nav edit in closure for that book.
  touched := the union over o.Applied of o.Changes[id].Changed ∪ .Added ∪ the paths of .Removed, without nav files.
  For each touched path P in o.Pages: text := anchors.StripMarks(o.Pages[P]);
    g, probs := tree.FromMarkdown(folder, path, text, ids, nil) (probs pass through, with Request R).
    A path base has: g.ID = base's page id (phase 1's contract note 3: set p.ID before ResolveLinks) and g keeps
    base's Label. A new path keeps the id FromMarkdown gave it, and g.Label = PageLabel as in Task 5.
  goalSet := base with the goal pages put in; for each goal page g: tree.ResolveLinks(g, tree.PagesResolver(goalSet))
    (dead-link and link-fragment pass through, with Request R).
  For each goal page with a base page: matchIDs(base.Doc, g.Doc, relabel).
  Rewrite every link mark "page:X#N" in the goal pages through relabel.
  goal := base with the goal pages put in and each touched path missing from o.Pages taken out.
  edits := tree.Diff(base, goal)
         + for each book whose goal nav (parsed from o.Pages) != baseNav[book]: Edit{Op:"nav", Book, Nav, Base: NavHash(baseNav[book])}
         + for each non-.md path in R's MarkRequest.Files: Edit{Op:"add-file", Path, Data: base64}
  Request round trip: applied := tree.Apply(base, edits without nav); for each touched goal page a,
    tree.RoundTrip(text, a, tree.PagesResolver(applied), tree.MarkdownOptions{Links: tree.RelativeLinks(a, applied)});
    any problem → request-round-trip (error, Request R, Page), its Message naming RoundTrip's code and line.
  done[R] = edits.
Check: problems, states := tree.Check(asIs, the open requests in order as RequestEdits{ID, After, Edits}, nav edits taken out);
  each request: Check = &StatusFromState(states[id]), Findings = FindingsFromProblems(its problems).
Closed requests: the fields above (a bad config leaves Title, Changelog, After and Standing empty); no edits, Check nil.
```

- [ ] **Step 8: Run the tests and see them pass.** Run `go test ./internal/books/...`. Expected: PASS.

- [ ] **Step 9: Commit, and open PR 3b**

```bash
git add internal/books/marks_match.go internal/books/marks_match_test.go internal/books/marks_to_tree_requests.go internal/books/marks_to_tree_requests_test.go
git commit -m "books: MarksToTree turns each open request into edits"
```

---

## PR 3c: the switch, book settings, and the docs

### Task 7: `BooksSwitch`

**Files:**
- Create: `internal/jam/books_tree_switch.go`, `internal/jam/books_tree_switch_test.go`
- Modify: `internal/books/stored.go` (add `StoredSetAll`), `internal/books/stored_test.go`

**Interfaces:**
- Consumes: `MarksToTree`, `tree.Counter`, `TreeStore.SwitchToTree`, `TreeStore.SetTreeCheck`, `BooksLocks.Lock` (`books_lock.go`), `Store.GetProject`, and the `signal.SourceBooks` publish as `recheck` does it (`books_requests.go:682-685`).
- Produces:

```go
// StoredSetAll is StoredSet with every request, open or not.
func StoredSetAll(ctx context.Context, s Store, project string) (Set, error)

// BooksSwitch moves a project's books from marks onto block trees, once (books.md, "The block model").
type BooksSwitch struct {
	Store Store; Books books.Store; Trees books.TreeStore
	Locks *BooksLocks; Bus signal.Bus; Log *slog.Logger
}
type TreeSwitchReport struct {
	Project  string         `json:"project"`
	Switched bool           `json:"switched"`
	Pages    int            `json:"pages"`
	Requests int            `json:"requests"` // open requests converted
	Edits    int            `json:"edits"`
	Problems []tree.Problem `json:"problems"`
}
// Switch converts project (a name) under its books lock and, when apply is set and the
// conversion has no error problems, stores it.
func (s *BooksSwitch) Switch(ctx context.Context, project string, apply bool) (TreeSwitchReport, error)
var ErrSwitchProblems = errors.New("the conversion has errors: the project stays on marks")
```

- [ ] **Step 1: Write the failing tests.** Use a `logsFixture`-free fixture: `NewMemStore()`, project `acme`, `books.NewMem(anchors.StripMarks)` imported with a page and an open request, as `newReqFixture` does at `books_requests_test.go:52-61`, and `signaltest.Bus(t)`.

```go
func TestBooksSwitchDryRun(t *testing.T)      // apply=false: the report has Pages 1, Requests 1, Edits ≥1, Switched false; Model stays "marks"; no signal
func TestBooksSwitchApplies(t *testing.T)     // apply=true: Switched true; Model "tree"; TreeRequest("COV-1").Edits == the report's; Check set (SetTreeCheck ran);
                                              // TreeSpec(acme, COV-1's unit) finds COV-1 with its Unit, State and Author; one books signal
func TestBooksSwitchTwice(t *testing.T)       // a second apply → errors.Is(err, books.ErrModel), nothing changed
func TestBooksSwitchRefusesErrors(t *testing.T) // a request.yml that isn't a mapping: apply → ErrSwitchProblems, the report lists bad-request, Model "marks"
func TestBooksSwitchUnknown(t *testing.T)     // unknown project → books.ErrNotFound; a project with no books → books.ErrNotFound
func TestBooksSwitchHoldsTheLock(t *testing.T) // with the project's lock held, Switch with a 50ms context → errLockWait
```

- [ ] **Step 2: Run them and see them fail.** Run `go test ./internal/jam/ -run BooksSwitch`. Expected: FAIL.

- [ ] **Step 3: Implement it.** `StoredSetAll` is `storedSet` with the `Open()` filter dropped. `Switch` works in this order:
  1. Take the project's lock.
  2. Run `StoredSetAll`, then `MarksToTree(set, &tree.Counter{})`. A marks project holds no tree ids, so the counter starts at zero; `SwitchToTree` then sets the project's `next_id` past `MaxTreeID` of the result.
  3. Fill in the report. When `apply` is set and the conversion has no errors, run `Trees.SwitchToTree`, then `Trees.SetTreeCheck` with all the requests' findings and states (logged on failure; the next recheck redoes it), then publish.
  4. Log `"books switched to the block model"` with the project and the counts.

- [ ] **Step 4: Run them and see them pass.** Run the Step 2 command. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/books/stored.go internal/books/stored_test.go internal/jam/books_tree_switch.go internal/jam/books_tree_switch_test.go
git commit -m "jam: BooksSwitch moves a project's books onto trees"
```

### Task 8: Book settings, the admin routes, and the CLI

**Files:**
- Create: `internal/jam/books_tree_settings.go`, `internal/jam/books_tree_admin.go`, `internal/jam/books_tree_admin_test.go`, `cmd/jam/books_tree.go`, `cmd/jam/books_tree_test.go`
- Modify: `internal/jam/adminclient/adminclient.go`, `cmd/jam/books_verify.go:18-29` (`cmdBooks` dispatch), `cmd/jam/main.go` (the `books` entry's `Brief` at `:177`; build `booksSwitch`/`bookSettings` next to `bookRequests` at `:2309`; append `jam.WithBooksAdmin(...)` to `adminOpts` at `:3217`), `cmd/jam/books_verify_test.go:230` (`TestBooksCommand`'s usage wants)

**Interfaces:**
- Consumes: Task 7's `BooksSwitch`, `TreeStore.CreateBookSet`/`PutBook`/`TreeBooks`, `adminclient.Client.do`, and the `cmdStanding` flag shape (`main.go:1334`).
- Produces:

```go
// BookPut is a book's settings as the admin route (and phase 4's book_put) take them. Every field
// but Folder is optional: a nil field keeps what is stored. A new book needs Name and Title (422).
type BookPut struct {
	Folder        string            `json:"folder"`
	Name          *string           `json:"name,omitempty"`
	Title         *string           `json:"title,omitempty"`
	Label         *string           `json:"label,omitempty"`
	Nav           *[]books.NavEntry `json:"nav,omitempty"`
	InternalAreas *[]string         `json:"internalAreas,omitempty"`
	Public        *bool             `json:"public,omitempty"`
}
type BookSettings struct { Trees books.TreeStore; Locks *BooksLocks; Bus signal.Bus }
// Put stores b for project p under its books lock, creating p's book set (on the block model) when it has none.
func (s *BookSettings) Put(ctx context.Context, p Project, b BookPut) (books.TreeBook, error)
const errNotTreeText = "this project's books aren't on the block model yet"
func WithBooksAdmin(store Store, sw *BooksSwitch, set *BookSettings) AdminOption
//   POST /admin/books/{project}/switch       body {"apply": bool} → 200 TreeSwitchReport; 409 + report on ErrSwitchProblems or ErrModel; 404 on ErrNotFound
//   PUT  /admin/books/{project}/books/{folder} body BookPut (folder from the path) → 200 TreeBook; 409 errNotTreeText; 422 ErrInvalid
func (c *Client) SwitchBooks(project string, apply bool) (jam.TreeSwitchReport, error) // a 409 still decodes the report
func (c *Client) PutBook(project string, b jam.BookPut) (books.TreeBook, error)
```

  CLI:
  - `jam books switch [--project p] [--apply]` (the `--app`, `--admin-url`, and `--token` flags as `cmdStanding`): prints `<level> <code>: <message>` per problem, then `<n> pages, <n> requests, <n> edits; switched` or `…; dry run, nothing stored`. It exits 0 when clean or switched, 1 on error problems or failure, and 2 on usage.
  - `jam books put-book --project p --folder f [--name n] [--title t] [--label l] [--public[=false]] [--internal-areas a,b]`: it sends only the flags given (`flag.Visit`), so a flag left out keeps the stored value: `--public` alone doesn't clear the label. `--label ""` and `--internal-areas ""` clear them.
  - `jam books` with no subcommand says `expected verify|switch|put-book`.

- [ ] **Step 1: Write the failing tests.**

```go
// internal/jam/books_tree_admin_test.go: NewAdminHandler(..., WithBooksAdmin(store, sw, set)) with LoopbackAuthenticator, as cmd/jam/modelspec_test.go:44 does
func TestAdminBooksSwitch(t *testing.T)       // dry run → 200, switched false; apply → 200 switched; again → 409; unknown project → 404
func TestAdminBooksSwitchProblems(t *testing.T) // a broken request → 409 whose body decodes to a report listing bad-request
func TestAdminPutBook(t *testing.T)           // a project with no books: PUT → 200, Model "tree"; a PUT with only {public: true} keeps the stored name, title, label, nav
                                              // and internalAreas; a new book with no title → 422; label "x" → 422; an imported (marks) project → 409 with errNotTreeText
// cmd/jam/books_tree_test.go (runJam against an httptest admin server)
func TestBooksSwitchCommand(t *testing.T)     // dry run: exit 0, "dry run, nothing stored"; --apply: exit 0, "switched"; again: exit 1
func TestBooksPutBookCommand(t *testing.T)    // exit 0 and the book stored; then `put-book --folder help --public` posts only {folder, public} and the label stays; no --folder → 2
```

- [ ] **Step 2: Run them and see them fail.** Run `go test ./internal/jam/ ./cmd/jam/ -run 'AdminBooks|AdminPutBook|BooksSwitchCommand|BooksPutBookCommand|TestBooksCommand'`. Expected: FAIL.

- [ ] **Step 3: Implement it.** `Put` works in this order:
  1. Lock the project.
  2. On `Model` → `ErrNotFound`, run `CreateBookSet`.
  3. Read `TreeBooks` and fill each nil field from the stored book. A new book with no name or title is `ErrInvalid` (422).
  4. Run `PutBook`, then publish the books signal.

  The handlers log the operator (`OperatorID(r)`), as `standing.go:206-209` does.

- [ ] **Step 4: Run them and see them pass.** Run the Step 2 command. Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/jam/books_tree_settings.go internal/jam/books_tree_admin.go internal/jam/books_tree_admin_test.go internal/jam/adminclient/adminclient.go cmd/jam/books_tree.go cmd/jam/books_tree_test.go cmd/jam/books_verify.go cmd/jam/books_verify_test.go cmd/jam/main.go
git commit -m "jam: jam books switch and put-book, over the admin API"
```

### Task 9: Docs, through a Jam request

**Files:**
- Modify (by `book_export`): `metafore/books/architecture/usage/jam/books.md`, `metafore/books/architecture/usage/jam/books-requests.md`, `metafore/books/help/commands/jam/command-syntax.md`

- [ ] **Step 1: Create the request.** Run `request_create(unit: <this phase's work item>, title: "The block model's store and the switch", changelog: "Books can be held as block trees; jam books switch moves a project onto them")`.
- [ ] **Step 2: Edit the owner pages** with `request_edit`:
  - `books.md`, "The records":
    - Each project's books are on one of two models, `book_sets.model` (`marks` or `tree`).
    - The tree tables, in one row each: books, pages (doc as ProseMirror JSON, revision), page revisions, files, and requests (edits).
    - Ids are `n`/`p` + base 36 from the project's counter, and are never reused.
    - A page's label is frozen when the page is made.
    - The as-is revision rises with each landing.
    - On a switched project, the marks rows are read-only, kept as the rollback until phase 6.
  - `books.md`: a new section, "The block model". It says that the switch is one-time, run by an operator (`jam books switch`, dry run by default), and that an operator starts books for a new project with `jam books put-book`, which puts it on the block model directly. Add the two `/admin/books/…` routes to "The books API". Sessions get no way to create or change books in this phase: phase 4 adds `book_put` once the tree routes are wired.
  - `books-requests.md`: a new section, "From marks to the block model". It describes `books.MarksToTree`:
    - As-is pages come from `anchors.StripMarks` + `tree.FromMarkdown`.
    - Links become page and node ids through phase 1's `ResolveLinks`; an unmatched fragment stays in `attrs.fragment` as `link-fragment` (info).
    - Each page is checked with phase 1's `RoundTrip`, and its problems are errors here.
    - Each open request's edits come from its `OverlayMarks` goal, matched by content at every level, then `tree.Diff`. A nav change is a `nav` edit.
    - Every page and every request's goal must render back to its source after normalisation, or the switch refuses.
    - List the problem codes and their levels.
  - `command-syntax.md`, next to `jam books verify` (`:223`): add `jam books switch [--project p] [--apply]` and `jam books put-book …`, with one line each.
- [ ] **Step 3: Propose and land the docs.** Run `request_propose`. After approval, run `book_export(dir: <checkout>, request: <id>)` and check that the diff holds only these three pages. Then run the docs-audit skill.
- [ ] **Step 4: Commit, and open PR 3c**

```bash
git add metafore/
git commit -m "docs: the block model's store and the switch"
```

---

## Contract notes

1. **Nav changes through op `nav`: resolved** (roadmap decision 16). This phase adds `Edit.Nav`, `tree.NavEntry` (`books.NavEntry` is an alias) and `books.NavHash`, and its conversion stores nav edits with phase 2's `Edit.Book`; phase 4 handles them outside phase 2's functions and stores the nav with `PutBook` after `ApplyTree`.
2. **`TreeBook` and `NavEntry` JSON tags: resolved.** In the roadmap's contract (`folder`, `name`, `title`, `label`, `nav`, `internalAreas,omitempty`, `public`; `NavEntry.url`).
3. **A book's several nav files become one list.** `TreeBook.Nav` joins the nav files' entries in `book.yml`'s order. The Books view shows them one after another with no divider today (`PageTree.tsx:20`), so nothing visible is lost.
4. **The read and write paths say a file's path differently.** `TreeStore` methods take files with a folder, but `File` has none. `SwitchToTree`'s and `ApplyTree`'s `files` use `Path` = `<folder>/<path>`, and `TreeFiles(folder)` answers paths inside the book.
5. **`TreeReader.TreePagesAt(revision)` and `TreeFindings`: resolved.** In the roadmap's contract; the store keeps page history so a request's `Base` revision can be read back.
6. **`TreeRequest.Standing`: resolved.** In the roadmap's contract; `ApplyTree` leaves a standing request's state alone (Task 2's `apply` row), and phase 4 clears its edits (roadmap decision 10) The conversion is the only source of `Standing`: Task 6 copies it from each `MarkRequest`, open or closed (`TestMarksToTreeOpenRequestFields`).
7. **Marks writes on a switched project answer `books.ErrModel`.** `SetMap` is the exception: the map is shared by both models. Old routes that write a switched project fail until phase 4 routes them: `map_edit` → `recheck` → `SetCheck`, the unit-done `applyDone`, and the editing tools. So `jam books switch` is a dry run unless `--apply` is given, and nobody switches a live project before phase 6.
8. **Requests in two tables: resolved.** Tree requests live in `book_tree_requests`, so the marks rows stay a clean rollback; phase 4's `ModelRequests` reads `TreeSpec`/`TreeRequests` on a switched project.
9. **`FindingsFromProblems` and `StatusFromState` live in `books`: resolved.** Phase 4's recheck calls them; it has no second mapping.
10. **A stale front edit's field: resolved.** Phase 2 adds `Problem.Field`, and `StatusFromState` maps it to `status.Stale.Field`.
11. **`RoundTrip`'s `round-trip-text` is an error in the conversion.** Phase 1 makes it a `decision` (a reformat a person may accept). The switch raises it to `error`, keeping the code, because the spec's "Conversion" step 3 requires every page to render back. Phase 6's dry run therefore sees it as an error.
12. **Book settings: operator path only in this phase.** Phase 3 ships `BookSettings`/`BookPut`, the admin route `PUT /admin/books/{project}/books/{folder}` and `jam books put-book`, and no session path. `BookSettings.Put` creates a tree book set on a project with none, so a session tool here would put projects on the block model before phase 4's tree routes are wired, and let a session publish a book or change what its export strips. `BooksBook`, `POST /squawks/books/book`, the MCP tool `book_put` and its `IntercomTools` entry are phase 4's (PR 4c, after the tree routes are wired), with its rules: a project already on the block model only, and no `public` or `internalAreas` from a session (roadmap decision 11).
