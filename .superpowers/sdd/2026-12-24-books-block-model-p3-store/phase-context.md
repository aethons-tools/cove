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
