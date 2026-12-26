# Books as a block tree, phase 4: the server on trees — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** On a project switched to the block model, every server path over the books (the squawk routes and MCP tools, book create and settings, the Jam app's books API, approval, building, landing, Check, the status card, the work page, the implementer's brief, publishing a public book's export to GitHub, and chat page links) reads and writes trees and edits; on an unswitched project nothing changes.

**Architecture:** Each entry point asks the project's model (`books.TreeReader.Model`) once and dispatches: `"marks"` keeps today's code path untouched, `"tree"` goes to new code in `internal/jam/books_tree_*.go` that reads one consistent snapshot (`ViewTree`), works on `tree.Pages` with phase 2's `Apply`/`Diff`/`Rebase`/`Mark`/`Changes`/`Check`, and writes through `books.TreeStore`. A model-aware `ModelRequests` adapter answers the existing `RequestReader`/`RequestMover` interfaces from either store, so the Requisitioner's hold, the request builds, and the status view need no tree knowledge. Agents keep Markdown: whole pages and find-text conveniences are resolved to node ids on the server.

**Tech Stack:** Go (`net/http` mux patterns, `books.Mem` for hermetic tests, `httptest`), MCP Go SDK (`cmd/jam-studio-agent`), tygo for the app's TS types.

**Spec:** `docs/superpowers/specs/2026-12-23-books-block-model-design.md` (the design) and `docs/superpowers/plans/2026-12-24-books-block-model.md` (the roadmap: decisions 1–14, Global Constraints, Shared Contract). Read both first.

## Global Constraints

- Every change is test-first and hermetic: `books.Mem` for store users, `httptest` for routes. No Postgres in this phase (the Pg tree store is phase 3's).
- Nothing changes for a project that isn't switched. Every new route, and every new body field (`edits`, `pages`, `ids`, `node`), refuses with **409 and the text `this project's books aren't on the block model yet`** on an unswitched project; every marks-only route or op refuses with **409 and `this project's books are on the block model: <what to use instead>`** on a switched one.
- The Shared Contract's names are fixed (`tree.*`, `books.TreeStore`/`TreeReader`/`TreeBook`/`TreeRequest`/`NavEntry`, `book_read`'s `{page, label, title, text}`, `request_edit`'s `{version, edits}`, `changes: []tree.Change`, `TreeBooksView`, `GET …/books/pages/{pageID}?v=next|goal|<id>`, `POST …/books/requests/{id}/edit` with `{version, pages}` or `{version, edits}`, `PublicBookExport`). This plan only adds names.
- New Go code: plain English doc comments citing the owner doc by section (`books-lifecycle.md, "Editing a request"`); plain `testing` table tests, no testify.
- Generated TS types: edit `internal/jam/userui/apitypes.go`, run `go generate ./internal/jam/userui/`, commit `web/app/src/api/types.ts`; `scripts/app-types-check.sh` must pass.
- Edit bodies keep the cap `jam.MaxBookEditBytes` (32 MiB); an add-file's bytes stay under `anchors.MaxFileSize` (10 MiB).
- Docs change through a Jam request on this phase's work item, exported with `book_export` into the PR (Task 19), never by hand under `metafore/`.
- Commits end with `Co-Authored-By: Claude Opus 5.5 (1M context) <noreply@anthropic.com>`; PR bodies end with `🤖 Generated with [Claude Code](https://claude.com/claude-code)`.
- Run Go tests as `go test ./<pkg>/ -run '<re>'`; when the module cache needs it, prefix `GOPROXY=direct GOSUMDB=off GOFLAGS=-mod=mod`.

## Review Focus

1. **The editor saves a page whose ids are duplicated** (ProseMirror copies `attrs.id` when a paragraph is split; a block pasted from another page carries that page's id). Expected: the occurrence where the id already was keeps it, every other gets a fresh id, and no block is moved or deleted from the page it was copied from. Pinned in Task 6 (`TestSettleIDsDuplicates`) and Task 15 (`TestTreeAppEditSplitParagraph`).
2. **An agent's whole-page Markdown drops an id tag, or carries one that names no block.** Expected: a dropped tag shows in `request_read`'s `changes` as one `removed` and one `added` line (never silently matched); an unknown tag is a 422 naming it. Pinned in Task 6 (`TestTreeOpsPageUnknownID`) and Task 7 (`TestTreeEditPageDroppedTag`).
3. **The published help export leaks team-only content.** Expected: no internal page (front `internal: true`, or under one of the book's `InternalAreas` folders), no `internal` block, no `internal_phrase` text, no link or title link to a dropped page and no dropped page's title anywhere (a link keeps only its own text), no container left empty, no file only dropped content used, no `InternalAreas` in the book; a non-public book is never published, and no route serves books without sign-in. Pinned in Task 17 (`TestStripTeamOnly`, `TestManualPublisherRefuses`).
4. **Another request lands while one is open.** Expected: edits on other nodes rebase silently (version and `base` move on); an edit on a node whose text changed shows as `stale`, blocks that request's landing with a plain reason in its work log, and an agent's next edit is refused (409, naming the node) until it drops the edit or resends the page. Pinned in Task 7 (`TestTreeEditRefusedOnStale`) and Task 10 (`TestTreeLandRebasesOthers`, `TestTreeLandStaleBlocks`).
5. **A switched project still holds its old marks requests** (the read-only rollback copy). Expected: the Requisitioner's hold, the request builds, the status card, the work page, and unit-done landing read only the tree request; a marks request of the same id is never moved to building or applied. Pinned in Task 1 (`TestModelRequestsReadsTheModel`) and Task 9 (`TestTreeBuildIgnoresMarksCopy`).

## Decisions made in this phase

These add to the roadmap's decisions; each is the planner's call.

1. **One store object, two interfaces.** `*books.Mem` and `*jam.PgBookStore` implement both `books.Store` and `books.TreeStore` (phase 3). Phase 4 adds explicit `Trees books.TreeStore` fields wherever a `books.Store` is held; `nil` means every project is on marks.
2. **Polymorphic routes.** The existing reading and editing routes keep their paths and answer the tree shape on a switched project (`GET /squawks/books/requests/{id}` answers `TreeRequestRead`; the app's `GET …/books` answers `TreeBooksView`). Only `GET …/books/pages/{pageID}` and the admin publish and export routes (Task 17) are new paths. Book create and settings are phase 3's `BookSettings.Put`/`BookPut` and its admin route; phase 4 adds the session path, `POST /squawks/books/book` (`BooksBook`) and the MCP tool `book_put`, with decision 8's rules (Task 12, in PR 4c after the wiring). Routes that only make sense on marks (`GET …/books/{book}/pages/{path...}`, `book_import`, `book_export`) refuse on a switched project.
3. **A save recomputes the whole edit list** against the request's base: the as-is pages now, plus its open `after` requests applied in order. The request's `Base` becomes the current as-is revision. Existing edits that no longer apply (stale) are never silently dropped: an edit is refused with 409 unless every stale edit is settled in the same call. You settle a stale edit with `{op: "drop", node}`, or by resending its page in full (a `page` op, or the app's `pages`).
4. **A building request takes only `drop` ops** (the tree equivalent of today's "a building request takes only reanchor"), so a stale edit found at landing can be settled without unapproving it. After a settling edit, if its unit is done, it lands at once.
5. **Approving a spec whose unit is already done lands it at once**, so "settle, re-approve, land" works without a second unit-done signal.
6. **Landing rebases every other open request** in the same lock, storing the result with the new `Base`. Each other open request q is rebased with `tree.Rebase(q's node edits, old.Base(q), now.Base(q))`, phase 2's contract: each base is the as-is pages (the old ones, or the landed ones) with q's open after-chain applied, never the bare as-is, so a request written after another open request keeps edits on that request's nodes. The requests go in `AllOpen` order, and each rebased request replaces its old edits in the new snapshot before the next is rebased, so a later request's after-chain is read already rebased. An open request written `after` an edited request is rebased the same way when that request is edited (Task 7's `rebaseAfter`, over the old and new snapshots).
7. **Nav: phase 3's `nav` edit, plus nav following pages.** Phase 3 adds op `nav` to `tree.Edit` (`Book`, `Nav`, `Base` = the hash of the old nav's JSON), and its conversion stores one in every converted request that changes a `nav.md`. Phase 2's `Apply`, `Check`, `Changes` and `Rebase` don't know the op, so phase 4 never hands them a nav edit: `splitNav` takes nav edits out first, and phase 4 handles them itself (Task 2's `TreeSnap`, Task 3's `navProblems`, Task 7's edit path, Task 10's landing). A request holds at most one nav edit per book (a later one replaces it). `Changes` gets one line of kind `nav` per nav edit. Two open requests' nav edits on one book are a `conflict` unless one is after the other; a nav edit whose `Base` isn't the hash of its base nav is `stale`; a nav naming a page id that isn't one of the book's pages in the request's goal is `bad-edit`. `Diff` and the editor never make nav edits: a save keeps the request's nav edits as they are, an agent sets one with a direct `{op: nav, book, nav}` edit, and `{op: drop, book}` takes it out. At landing, after `ApplyTree`, each touched book's nav is the request's nav edit's `Nav` if it has one, else the stored nav; then each `add-page` page not already listed is appended at the top level, and a removed page's entry is dropped. A move keeps its entry (nav is by page id). If the result differs from the stored nav, `PutBook` stores it (after `ApplyTree`, not before as phase 3's note 1 suggests, because `PutBook` refuses a nav naming a page that isn't stored yet). `book_put` can still replace a book's `Nav` wholesale.
8. **`public` and `internalAreas` are operators' settings.** `public` publishes a book's export as a GitHub release asset (Task 17), and `internalAreas` decides what that export strips, so a session changing either could publish team-only content with no request or approval, or stop a published book. A session's `book_put` may add a book and change its name, title, label and nav, and only on a project already on the block model: an operator switches a project (phase 3's `jam books switch`) or starts its books (`jam books put-book`), so a session can't put a project on the block model before phase 5 renders it, and nothing a person sees changes before phase 6. A body that carries `public` or `internalAreas` at all is a 403, and a field the body leaves out keeps its stored value. A session's `book_put` exists only from PR 4c (Task 12). Operators set both through phase 3's admin route (`PUT /admin/books/{project}/books/{folder}`, `jam books put-book --public --internal-areas …`), as phase 6 does for cove's help book. There is no app route for book settings in phases 3–6, so the operator path is the only person path (roadmap decision 9).
9. **Ids an agent or the editor sends.** An id must be unique in the resulting goal pages. When an id appears twice, the occurrence on the page where it already was keeps it and the others get fresh ids (a copy). An id that names no block in the base or the current goal is a 422 for agent Markdown, and gets a fresh id silently in the editor's `pages`.

---

## File Structure

| File | Responsibility |
| --- | --- |
| `internal/jam/books_model.go` (new) | `BooksModel`, the two model refusals, `ModelRequests` (model-aware `RequestMover`), `TreeRequestAsRequest`, `treeIDs` (batched `tree.IDs` over `NextIDs`) |
| `internal/jam/books_tree.go` (new) | `TreeSnap`: one consistent read of a tree project, and its `Order`/`Base`/`Goal`/`Changes`/`FindPage`/`PagePath` helpers (exported: userui reads them too); `splitNav` |
| `internal/books/tree/fillbase.go` (new) | `tree.FillBase`: an edit's `Base` (and a `text` edit's `Was`) per phase 2's "Each edit's `Base`" table, for direct edits sent without one |
| `internal/jam/books_tree_check.go` (new) | `checkTree`: Check over trees (with `navProblems`), the findings and states it stores, the books signal |
| `internal/jam/books_tree_read.go` (new) | Tree reading routes: `book_pages`, `book_read`, `request_read`, `spec_read`; `TreeRequestRead`, `TreePageText` |
| `internal/jam/books_tree_ops.go` (new) | `TreeOp` and `applyTreeOps`: the find-text and page-Markdown conveniences, `drop`, `front`, pages, files, `fields`; `settleIDs` |
| `internal/jam/books_tree_requests.go` (new) | The tree lifecycle on `BookRequests`: create, edit, propose, approve, apply, remove, the spec moves, `TreeRequestMoves` |
| `internal/jam/books_tree_land.go` (new) | Landing on unit done (`applyDoneTree`), the rebase of other requests, the nav update, standing requests |
| `internal/jam/squawks_books_book.go` (new), `internal/jam/setup_config.go`, `internal/jam/testdata/setup/*.golden` (modify) | `BooksBook` (`POST /squawks/books/book`) with decision 8's rules; `book_put` in `IntercomTools` |
| `internal/jam/books_export_public.go` (new) | `PublicBookExport`, `stripTeamOnly`, `ManualPublisher`: publish a public book's export |
| `internal/jam/github_releases.go` (new) | `ReleaseAssets`, `GitHubReleases`: put an asset on a GitHub pre-release through a `repos:` entry's connection |
| `internal/jam/books_tree_admin.go`, `internal/jam/adminclient/adminclient.go`, `cmd/jam/books_tree.go` (modify) | The admin publish and export routes, `jam books publish` |
| `internal/jam/books_brief.go` (new) | `(*BookRequests).SpecBrief`: the implementer's brief |
| `internal/books/check.go` (modify) | `MapFindings` extracted from `mapFindings`, so Check over trees reuses it |
| `internal/jam/books_requests.go`, `books_specs.go`, `squawks_books_requests.go`, `squawks_books_read.go`, `squawks_books_map.go`, `squawks.go`, `request_builds.go`, `specs.go` (modify) | Model dispatch, `Trees` fields, the building gate |
| `internal/jam/userui/books_tree.go` (new), `books.go`, `apitypes.go`, `status.go`, `work.go`, `userui.go` (modify) | The app's books API on trees, status and work changes |
| `web/app/src/api/tree.ts` (new), `tygo.yaml` (modify) | TS mirrors of the `tree` JSON for generated types |
| `internal/dispatcher/units.go` (modify) | `SpecBriefer`, `(*Units).SetBriefs`, the brief in `raiseClaimed` |
| `internal/jam/links/links.go`, `resolve.go`, `internal/jam/links_duty.go`, `internal/jam/intercom_books.go` (modify) | Chat page links to the Books view |
| `cmd/jam-studio-agent/mcp_books_read.go`, `mcp_books_requests.go` (modify), `mcp_books_book.go` (new, `book_put`) | MCP tools |
| `cmd/jam/main.go` | Wiring |

---

# PR 4a — reading and Check on trees

### Task 1: Model plumbing

**Files:**
- Create: `internal/jam/books_model.go`
- Test: `internal/jam/books_model_test.go`
- Modify: `internal/jam/books_requests.go:29` (add `Trees books.TreeStore` to `BookRequests`), `internal/jam/squawks_books_read.go:29` (add `Trees books.TreeReader` to `BookReader`), `internal/jam/squawks_books_map.go:27` (add exported `Trees books.TreeStore` to `BooksMap`)

**Interfaces:**
- Consumes: `books.TreeReader.Model`, `TreeRequest`, `TreeSpec`, `books.TreeStore.SetTreeRequestState`, `NextIDs`, `books.ModelMarks`/`books.ModelTree`, `errNotTreeText` (phase 3); `tree.IDs`, `tree.Counter` (phase 1).
- Produces:
  ```go
  // BooksModel is project's books model: books.ModelMarks when trees is nil or the project has no book set.
  func BooksModel(ctx context.Context, trees books.TreeReader, project string) (string, error)
  var errNotTree = refuseRequest(http.StatusConflict, errNotTreeText) // phase 3's text, one source
  func onTree(use string) *BookRequestError // 409 "this project's books are on the block model: " + use
  // ModelRequests reads and moves a project's requests from the store its model names.
  type ModelRequests struct { Marks RequestMover; Trees books.TreeStore }
  func (m ModelRequests) Request(ctx context.Context, project, id string) (books.Request, error)
  func (m ModelRequests) Spec(ctx context.Context, project, unit string) (books.Request, error)
  func (m ModelRequests) SetRequestState(ctx context.Context, project, id string, s books.State) (books.Request, error)
  // TreeRequestAsRequest is tr as the marks-shaped readers take it: ID, Unit, State, Version, Author, Check, Findings, and a Config that
  // anchors.WriteMarkRequest makes from tr's Title, Changelog and After, so readers that parse Config (userui's requestEntry, the work
  // page's and status card's spec title) see tr's title; Files empty.
  func TreeRequestAsRequest(tr books.TreeRequest) books.Request
  // treeIDs allocates node ids from project's counter in batches of treeIDBatch (64); call it under the project's books lock.
  type treeIDs struct { ctx context.Context; store books.TreeStore; project string; next []string; err error }
  func newTreeIDs(ctx context.Context, s books.TreeStore, project string) *treeIDs
  func (t *treeIDs) Next() string   // "" once err is set
  func (t *treeIDs) Err() error
  func (s *BookRequests) model(ctx context.Context, p Project) (string, error) // BooksModel(ctx, s.Trees, string(p.ID)), a store error as storeFailed
  func (s *BookRequests) specs() ModelRequests                                // {Marks: s.Books, Trees: s.Trees}
  ```

- [ ] **Step 1: Write the failing tests** in `books_model_test.go`. Fixture `newTreeFixture(t) *reqFixture`: `newReqFixture(t)`, then `f.rq.Trees = f.books` and `f.books.SwitchToTree(ctx, projectID, []books.TreeBook{{Folder: "help", Name: "help", Title: "Help", Label: "help/", Nav: []books.NavEntry{{Page: start.ID, Title: "Start"}}}}, []tree.Page{start}, nil, nil)`. `start` is `tree.FromMarkdown("help", "start.md", treeStart, &tree.Counter{}, nil)` with `const treeStart = "# Start\n\nHello.\n\nSign in first.\n"`, and then `start.Label = "help/start"` (`FromMarkdown` leaves `Label` empty). It can't use `newTreeIDs` here: before the switch the project is on marks, where `NextIDs` answers `books.ErrModel`. `SwitchToTree` moves the project's id counter past the fixture's `MaxTreeID`, so later `newTreeIDs` calls don't collide. The fixture also exposes `f.treePage(path) tree.Page` and `f.nodeOf(path, text) string` (the id of the block whose text is `text`).
  ```go
  func TestBooksModel(t *testing.T) // nil trees → "marks"; newReqFixture's project → "marks"; newTreeFixture's → "tree"; an unknown project → "marks"
  func TestModelRequestsReadsTheModel(t *testing.T) {
      // newTreeFixture still holds the marks request COV-1 (the rollback copy).
      // CreateTreeRequest ACME-7 on unit f.unit; ModelRequests.Request(…, "COV-1") is books.ErrNotFound;
      // Request(…, "ACME-7").State == books.Draft; Spec(…, f.unit.ID) answers ACME-7;
      // SetRequestState(…, "ACME-7", books.Proposed) moves the tree request; the marks COV-1 is unchanged.
  }
  func TestTreeRequestAsRequestKeepsTitle(t *testing.T) // anchors.ParseMarkRequest(rq.ID, string(TreeRequestAsRequest(tr).Config)) gives tr's Title, Changelog and After
  func TestTreeIDsBatches(t *testing.T) // 65 Next() calls give 65 distinct ids, all "n…", and call NextIDs twice
  ```

- [ ] **Step 2: Run them to verify they fail**

Run: `go test ./internal/jam/ -run 'TestBooksModel|TestModelRequests|TestTreeIDs' -v`
Expected: FAIL, `undefined: BooksModel`.

- [ ] **Step 3: Implement `books_model.go`.** `BooksModel` maps `books.ErrNotFound` to `books.ModelMarks`. `ModelRequests` calls `BooksModel` on each call and, on `books.ModelTree`, reads `TreeRequest`/`TreeSpec` and moves with `SetTreeRequestState`, converting with `TreeRequestAsRequest`.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/jam/ -run 'TestBooksModel|TestModelRequests|TestTreeIDs' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/jam/books_model.go internal/jam/books_model_test.go internal/jam/books_requests.go internal/jam/squawks_books_read.go internal/jam/squawks_books_map.go
git commit -m "feat(books): read a project's books model and its requests from either store"
```

### Task 2: The tree snapshot

**Files:**
- Create: `internal/jam/books_tree.go`
- Test: `internal/jam/books_tree_test.go`

**Interfaces:**
- Consumes: `books.TreeReader` (all reads), `tree.Apply`, `tree.Changes`, `tree.RequestEdits`; phase 3's `tree.Edit.Book`/`Nav`, op `nav`, `tree.NavEntry` (= `books.NavEntry`), `books.NavHash`.
- Produces:
  ```go
  // TreeSnap is one read of a tree project (books.TreeStore.ViewTree): its books, as-is pages, revision, files, and open requests.
  type TreeSnap struct {
      Books    []books.TreeBook
      AsIs     tree.Pages
      Revision int
      Files    map[string][]books.File             // by book folder
      Requests map[string]books.TreeRequest        // open ones, by id
  }
  func ReadTree(ctx context.Context, r books.TreeReader, project string) (TreeSnap, error)
  func (s TreeSnap) Order(ids []string) []string            // ids with their open after-chains, each after its afters, each once; a cycle is cut where it closes
  func (s TreeSnap) AllOpen() []string                       // order(every open id, sorted)
  func (s TreeSnap) Edits(ids []string) []tree.RequestEdits  // order(ids) as RequestEdits, each with its request's After, nav edits taken out (phase 2 doesn't know op nav)
  func (s TreeSnap) Base(id string) (tree.Pages, []tree.Problem)  // AsIs with id's after-chain applied (order(after) less id), nav edits taken out
  func (s TreeSnap) Goal(id string) (base, goal tree.Pages, problems []tree.Problem) // goal = Apply(base, Requests[id]'s edits less nav)
  func (s TreeSnap) BaseNav(id, book string) []books.NavEntry // book's stored nav, replaced by the last nav edit on it in id's after-chain
  func (s TreeSnap) Changes(id string) []tree.Change         // tree.Changes(base(id), edits less nav), then one nav line per nav edit; nil for an unknown id
  func (s TreeSnap) FindPage(pages tree.Pages, ref string) (*tree.Page, bool) // ref: a page id ("p…") or "<folder>/<path>.md"
  func (s TreeSnap) PagePath(p *tree.Page) string            // "<folder>/<path>"
  // splitNav is edits as phase 2 takes them, and the nav edits apart.
  func splitNav(edits []tree.Edit) (nodes, nav []tree.Edit)
  ```
  A nav line is `tree.Change{Page: "", Node: "", Kind: "nav", Line: "changed the nav of <book title>"}`, with `: added <titles>` and `; removed <titles>` (each `, `-joined, entries compared by page id or URL against `BaseNav`) when either is non-empty.

- [ ] **Step 1: Write the failing tests**
  ```go
  func TestTreeSnapOrder(t *testing.T) // A after [B], B after [C], C open, D applied: Order([A]) == [C B A]; a D in after is skipped; A after [B], B after [A]: Order([A]) == [B A]
  func TestTreeSnapGoal(t *testing.T)  // B inserts a paragraph; A, after [B], rewords it: Base(A) holds B's paragraph; Goal(A) holds A's words; Changes(A) is one "changed" line on that node
  func TestTreeSnapFindPage(t *testing.T) // by "p…" id, by "help/start.md"; "help/missing.md" and "nothing" are not found
  func TestTreeSnapNavEdits(t *testing.T) // A: add-page help/new.md plus a nav edit listing it: Edits([A]) holds no nav edit; Goal(A) has the page;
                                          // Changes(A) ends with {Kind "nav", Line "changed the nav of Help: added New"}; B after [A]: BaseNav(B, "help") == A's Nav
  ```

- [ ] **Step 2: Run them to verify they fail**

Run: `go test ./internal/jam/ -run 'TestTreeSnap' -v`
Expected: FAIL, `undefined: TreeSnap`.

- [ ] **Step 3: Implement `books_tree.go`.** `order` is a depth-first walk over `After`, visiting afters before the request, skipping ids not in `Requests` (applied, removed, unknown), and marking each id seen on entry so that a cycle ends. Every method that hands edits to phase 2 goes through `splitNav` first.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/jam/ -run 'TestTreeSnap' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/jam/books_tree.go internal/jam/books_tree_test.go
git commit -m "feat(books): read a tree project once, with each request's base, goal, and changes"
```

### Task 3: Check over trees

**Files:**
- Create: `internal/jam/books_tree_check.go`
- Modify: `internal/books/check.go:653` (extract `MapFindings`), `internal/jam/books_requests.go:674` (`recheck` dispatches), `internal/jam/squawks_books_map.go:156` (`save` dispatches)
- Test: `internal/jam/books_tree_check_test.go`, `internal/books/check_test.go`

**Interfaces:**
- Consumes: `tree.Check`, `tree.State`, `tree.Problem`; `books.TreeStore.SetTreeCheck`; `books.Reader.Map` (the map stays on the book set's row for both models; see Contract notes); `books.Finding.Page/Node`, `status.Stale.Node`, `books.FindingsFromProblems` and `books.StatusFromState` (phase 3: the switch and the recheck map Check's output through the same two functions); Task 2's `splitNav`, `BaseNav`, `books.NavHash`.
- Produces:
  ```go
  // books: the map's findings for any model.
  type LabelledPage struct{ File, Page, Label string } // File for marks ("metafore/books/…"), Page (id) for trees
  func MapFindings(mapYAML []byte, m *status.Map, pages []LabelledPage) []Finding
  // jam:
  func (s *BookRequests) checkTree(ctx context.Context, p Project) error  // Check, SetTreeCheck, books signal
  func checkTreeIn(ctx context.Context, ts books.TreeStore, marks books.Reader, project string) error // shared with BooksMap.save
  // navProblems is Check for the open requests' nav edits (decision 7), which tree.Check never sees: conflict, stale, bad-edit.
  func navProblems(s TreeSnap, order []string, goals map[string]tree.Pages) []tree.Problem
  ```
  `checkTreeIn` merges `navProblems` into `tree.Check`'s problems and states: a nav `conflict` adds the other request to `State.Conflicts`, a nav `stale` adds a `tree.Problem{Level: "decision", Code: "stale", Request, Message: "the nav of <book> has changed"}` to `State.Stale`, and a `bad-edit` counts in `State.Errors`; `Ready` is then recomputed by phase 2's rule. It maps the result with `books.FindingsFromProblems` and `books.StatusFromState`; there is no second mapping in `jam`.

- [ ] **Step 1: Write the failing tests**
  ```go
  // internal/books/check_test.go
  func TestMapFindingsByPageID(t *testing.T) // pages [{Page: "p1", Label: "help/start"}]; a district covering "arch/*" gives map-empty-district and map-uncovered-page with Finding.Page == "p1"
  // internal/jam/books_tree_check_test.go
  func TestTreeRecheckStoresFindings(t *testing.T) {
      // newTreeFixture; request A deletes the paragraph "Sign in first."; request B (not after A) rewords it.
      // f.rq.recheck(ctx, f.project): TreeRequest A and B have Check.Conflicts naming each other;
      // a Finding with Code "conflict", Request "A", Node == f.nodeOf("help/start.md", "Sign in first.");
      // a books signal is published (f.signalled()).
  }
  func TestTreeRecheckLeavesMarksAlone(t *testing.T) // on newReqFixture, recheck still stores marks findings (books.Check), and SetTreeCheck is never called (a TreeStore wrapper counts calls)
  func TestTreeMapEditRechecksTrees(t *testing.T)   // newMapFixture with a switched project: map_edit's save stores map findings through SetTreeCheck
  func TestTreeRecheckNavEdits(t *testing.T) {
      // A and B (neither after the other) each carry a nav edit on help: both have Conflicts naming the other, Ready false.
      // B after [A]: no conflict. A nav edit whose Base isn't NavHash(BaseNav) → Stale, not ready.
      // a nav naming page p999 → Errors 1 with Code "bad-edit". No Finding has Code "bad-edit" for op "nav" itself (phase 2 never saw it).
  }
  ```

- [ ] **Step 2: Run them to verify they fail**

Run: `go test ./internal/books/ ./internal/jam/ -run 'TestMapFindingsByPageID|TestTreeRecheck|TestTreeMapEdit' -v`
Expected: FAIL, `undefined: MapFindings`.

- [ ] **Step 3: Implement.** Make `mapFindings(set)` build `[]LabelledPage` and call `MapFindings`; its output for marks must not change (`go test ./internal/books/` stays green). `checkTreeIn` uses `ViewTree` and `ReadTree`, then `tree.Check(snap.AsIs, snap.Edits(snap.AllOpen()))` (nav edits taken out) plus `navProblems`. It adds `MapFindings(map's YAML, map, one LabelledPage{Page: p.ID, Label: p.Label} per as-is page)` and stores the result with `SetTreeCheck`. `recheck` calls `checkTree` when `s.model` is `books.ModelTree`, and the marks code otherwise; both publish the same signal. `BooksMap.save` does the same with `b.Trees`.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/books/ ./internal/jam/ -run 'Check|Map|TreeRecheck' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/books/check.go internal/books/check_test.go internal/jam/books_tree_check.go internal/jam/books_tree_check_test.go internal/jam/books_requests.go internal/jam/squawks_books_map.go
git commit -m "feat(books): run Check over a switched project's trees"
```

### Task 4: Reading routes on trees

**Files:**
- Create: `internal/jam/books_tree_read.go`
- Modify: `internal/jam/squawks_books_read.go:83-112` (`ServeRead` dispatch; `BookPageRef` gains `ID string \`json:"id,omitempty"\``), `internal/jam/books_specs.go:39` (`Spec` dispatch)
- Test: `internal/jam/books_tree_read_test.go`

**Interfaces:**
- Consumes: Task 1 (`BooksModel`, `ModelRequests`), Task 2 (`TreeSnap`), `tree.ToMarkdown`, `tree.MarkdownOptions{IDs, Links, Marks}`, `tree.MarkPages`.
- Produces:
  ```go
  // GET /squawks/books/pages/{ref}[?requests=][&ids=1] on a tree project; ref is "<folder>/<path>.md" or a page id.
  type TreePageText struct {
      Page    string   `json:"page"`  // "<folder>/<path>"
      ID      string   `json:"id"`
      Label   string   `json:"label"`
      Title   string   `json:"title"`
      Text    string   `json:"text"`
      Applied []string `json:"applied,omitempty"` // the requests marked, in order
  }
  // GET /squawks/books/requests/{id} and GET /squawks/books/specs/{item} on a tree project; every write route answers it too.
  type TreeRequestRead struct {
      ID        string          `json:"id"`
      Title     string          `json:"title"`
      Changelog string          `json:"changelog"`
      After     []string        `json:"after"`
      Lifecycle books.State     `json:"lifecycle"`
      Version   int             `json:"version"`
      Base      int             `json:"base"`
      State     *status.Request `json:"state"`
      Findings  []books.Finding `json:"findings"`
      Changes   []tree.Change   `json:"changes"`
      Pages     []string        `json:"pages"` // "<folder>/<path>" of each page it changes, for book_read
      Edits     []tree.Edit     `json:"edits"` // add-file Data left out
  }
  func TreeRequestReadOf(s TreeSnap, rq books.TreeRequest) TreeRequestRead
  func (b *BookReader) serveTree(ctx context.Context, w http.ResponseWriter, r *http.Request, project, rest string) // the four reading routes over trees
  func treeLinks(s TreeSnap, from *tree.Page) func(pageID, nodeID string) (string, bool) // relative path and heading slug, for ToMarkdown
  ```

- [ ] **Step 1: Write the failing tests.** Serve through `BookReader{Store: f.books, Trees: f.books, Units: f.units}`, as `newBooksReadFixture` does.
  ```go
  func TestTreeBookPages(t *testing.T)   // BookPagesView: help's page has Path "help/start.md", ID "p…", Label "help/start", Title "Start"
  func TestTreeBookRead(t *testing.T) {
      // GET /pages/help/start.md: Text == "# Start\n\nHello.\n\nSign in first.\n", ID set, no id tags.
      // ?ids=1: Text == "# Start {#n…}\n\nHello. {#n…}\n\nSign in first. {#n…}\n" with start's ids (phase 1's tag table: a trailing tag on these
      //   text blocks); and on a page with a list and a table, the list item's tag leads ("* {#n…} Item. {#n…}"), the row's tag leads its
      //   first cell, and the list and the table each have a "<!-- {#n…} -->" line before them.
      // the same page by its id: the same answer.
      // request A rewords "Sign in first." → "Sign in with your key first.": ?requests=A gives Applied [A] and Text carrying the change marks.
      // ?requests=ACME-7 (A's item) resolves through SpecIDs the same way.
      // an unknown request → 404 "unknown request X".
  }
  func TestTreeRequestRead(t *testing.T) // TreeRequestRead: Changes has one line of Kind "changed", Page == start's id; Pages == [help/start.md]; an add-file edit's Data is ""
  func TestTreeSpecRead(t *testing.T)    // GET /specs/ACME-7 answers the tree request; an item with no spec → 404 "…has no spec: its first spec_edit makes one"
  func TestMarksBookReadRefusesIDs(t *testing.T) // newBooksReadFixture (marks): ?ids=1 → 409 "this project's books aren't on the block model yet"; without ids the answer is unchanged
  ```

- [ ] **Step 2: Run them to verify they fail**

Run: `go test ./internal/jam/ -run 'TestTreeBook|TestTreeRequestRead|TestTreeSpecRead|TestMarksBookReadRefusesIDs' -v`
Expected: FAIL.

- [ ] **Step 3: Implement.** `ServeRead` reads `BooksModel(ctx, b.Trees, project)` after its route match and calls `serveTree` on `books.ModelTree`. `SpecIDs` there takes `ModelRequests{Marks: b.Store, Trees: b.Trees}`. In `book_read` with requests, `all` marks `snap.AllOpen()`, and any other list marks `snap.Order(ids)`, with `Marks: tree.MarkPages(snap.AsIs, snap.Edits(…))`. A page only a marked request adds is found in the overlay's pages. `BookRequests.Spec` and `BookRequestWrites.serveSpec`'s GET dispatch on the model and answer `TreeRequestReadOf`.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/jam/ -run 'BookRead|TreeBook|TreeRequestRead|TreeSpecRead|Spec' -v`
Expected: PASS, the marks tests included.

- [ ] **Step 5: Commit**

```bash
git add internal/jam/books_tree_read.go internal/jam/books_tree_read_test.go internal/jam/squawks_books_read.go internal/jam/books_specs.go internal/jam/squawks_books_requests.go
git commit -m "feat(books): book_pages, book_read, request_read and spec_read on trees"
```

### Task 5: MCP reading tools

**Files:**
- Modify: `cmd/jam-studio-agent/mcp_books_read.go:26-140`
- Test: `cmd/jam-studio-agent/mcp_books_read_test.go`

**Interfaces:**
- Consumes: Task 4's routes.
- Produces: `bookReadIn` gains `IDs bool \`json:"ids,omitempty"\``, sent as `ids=1`. `bookPagePath` accepts a page id (`^p[0-9a-z]+$`, a single segment) as well as a path. Description changes: `book_read` says that on the block model a page can be named by its id, that `ids: true` tags each block with its id as `{#n…}` (at the end of a text block, at the start of a list item, quote or table row, and as a `<!-- {#n…} -->` line before a list or table; keep the tags in a whole page you send to `spec_edit`), and that `specs` shows their changes as marks. `request_read`/`spec_read` say they answer `changes` and `edits` on the block model.

- [ ] **Step 1: Write the failing test**
  ```go
  func TestBookReadToolsIDs(t *testing.T) // booksJam: book_read {page: "help/start.md", ids: true} sends ".../pages/help/start.md?ids=1" (*uri); {page: "p1a"} sends ".../pages/p1a"; {page: "p1a/../x"} is refused before Jam is called
  ```

- [ ] **Step 2: Run it to verify it fails**

Run: `go test ./cmd/jam-studio-agent/ -run TestBookReadToolsIDs -v`
Expected: FAIL.

- [ ] **Step 3: Implement** the field, the query, and the descriptions.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./cmd/jam-studio-agent/ -run 'BookRead' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add cmd/jam-studio-agent/mcp_books_read.go cmd/jam-studio-agent/mcp_books_read_test.go
git commit -m "feat(studio-agent): book_read takes page ids and ids: true"
```

---

# PR 4b — writing on trees

### Task 6: Tree ops and id hygiene

**Files:**
- Create: `internal/jam/books_tree_ops.go`, `internal/books/tree/fillbase.go`
- Test: `internal/jam/books_tree_ops_test.go`, `internal/books/tree/fillbase_test.go`

**Interfaces:**
- Consumes: `tree.FromMarkdown` (honouring `{#n…}` tags, phase 1's "The Markdown form, with id tags"), `tree.IDPattern`, `tree.ToMarkdown`, `tree.Apply`, `tree.IDs`, `tree.Validate(doc *Node)` (phase 1's `schema.go`: ids present, well-formed and unique in the doc, the schema), `books.PageLabel` (decision 4: a new page's label), `books.NavHash`, Task 2's `TreeSnap`.
- Produces:
  ```go
  // TreeOp is one of request_edit's ops on the block model; its JSON is anchors.Op's plus node.
  type TreeOp struct {
      Op        string    `json:"op"`              // page, change, insert, delete, drop, front, add-page, remove-page, move-page, add-file, fields
      Page      string    `json:"page,omitempty"`  // a page id or "<folder>/<path>.md"
      Path      string    `json:"path,omitempty"`  // add-page, move-page (the new path), add-file: "<folder>/<path>"
      Field     string    `json:"field,omitempty"`
      Find      string    `json:"find,omitempty"`
      Before    bool      `json:"before,omitempty"`
      In        string    `json:"in,omitempty"`    // refused on trees (422): edit the goal instead
      Node      string    `json:"node,omitempty"`  // drop: the node whose edits go
      Book      string    `json:"book,omitempty"`  // drop: the book whose nav edit goes (decision 7)
      Text      *string   `json:"text,omitempty"`
      Data      string    `json:"data,omitempty"`
      Title     *string   `json:"title,omitempty"`
      Changelog *string   `json:"changelog,omitempty"`
      After     *[]string `json:"after,omitempty"`
  }
  func (o TreeOp) Marks() (anchors.Op, error) // the same op for the marks engine; Node set → error
  // treeWork is what a tree edit works on: the goal pages, the request's own edits, its fields, and its file edits.
  type treeWork struct {
      Base, Goal tree.Pages
      Edits      []tree.Edit // the request's node edits before the ops (nav edits taken out)
      Files      []tree.Edit // add-file edits, by path, the latest kept
      Nav        []tree.Edit // nav edits, one per book, the latest kept (decision 7); a save keeps them as they are
      Title, Changelog string
      After      []string
      Settled    map[string]bool // page ids resent whole: their stale edits are settled
  }
  func applyTreeOps(s TreeSnap, w *treeWork, ops []TreeOp, ids tree.IDs) error // each op in order; a refusal is a *BookRequestError 422 "op N (<op>): <why>"
  func applyDirectEdits(s TreeSnap, w *treeWork, edits []tree.Edit, ids tree.IDs) error // nav edits to w.Nav; add-file edits to w.Files (by path, the latest kept, as the add-file op); the rest FillBase'd on Goal, then tree.Apply; a stale edit is 409 naming its node
  func settleIDs(before, goal tree.Pages, sent map[string]bool, strict bool, ids tree.IDs) error // decision 9; strict: unknown id → 422
  // package tree: FillBase is e with an empty Base set per "Each edit's Base" (phase 2) against pages: hashRuns(Was) for text (Was, when empty,
  // set to the node's current runs first), hashAttrs of the keys it sets for attrs, Hash(node) for delete, hashText(old value) for front,
  // PageHash for remove-page; insert, move, add-page, move-page and add-file keep "". A target that isn't there leaves e as it is (Apply reports it).
  func FillBase(pages Pages, e Edit) Edit
  ```

**The find conveniences** (`change`, `insert`, `delete`), because the signature doesn't determine them. The tags are phase 1's (its tag table): a trailing ` {#n…}` at the end of a heading, paragraph, term, cell or image paragraph; a leading `{#n…} ` right after a list marker (and task box), `> `, `: `, `[^1]: `, and at the start of a table row's first cell; a container directive's `{#n…}` attribute (`:::note{#n9}`); a code block's last info-string word; and a `<!-- {#n…} -->` line before a list, table, definition list, rule or HTML block. `withoutTags` and `tagsInside` match every one of these with a regexp built from `tree.IDPattern`, and nothing else (a `\{#n5}` escape, or a tag inside a code span, is text).
```
md     := ToMarkdown(page, {IDs: true})                     // every block tagged, in phase 1's forms above
plain, at := withoutTags(md)                                // tags and tag-comment lines removed; at[i] is plain[i]'s offset in md
k      := occurrences of op.Find in plain; k != 1 → 422 "find occurs k times in <page>"
span   := [at[start], at[end-1]+1) in md
change: md' = md[:span.lo] + text + tagsInside(span) + md[span.hi:]   // tags inside the span move to its end, so ids survive
insert: text placed at span.lo (before) or span.hi (after)            // text ending in "\n" is blocks: placed at the end (or start) of the enclosing block's line(s)
delete: md' = md[:span.lo] + tagsInside(span) + md[span.hi:]          // a block left empty but for its tag is dropped with the tag
page'  := FromMarkdown(book, path, md', ids, links)         // ids kept from tags, fresh for untagged blocks
```
A `find` that touches front matter is 422 (`front` sets fields). `FromMarkdown` reads a malformed or misplaced tag as literal text, and reports a reused id as `duplicate-id` (the block gets a fresh id); after a convenience, a page whose text now holds tag-shaped text it didn't before, or any `duplicate-id`, is a 422 naming the op, so an id is never lost silently.

- [ ] **Step 1: Write the failing tests** (pure, on a `TreeSnap` built in the test):
  ```go
  func TestTreeOpsChange(t *testing.T)   // change "Sign in" → "Log in" on start: Goal's paragraph keeps its id; Diff(Base, Goal) is one text edit on it;
                                          // on a page with a table, change "Blocked" (the row's first cell, "| {#n23} Blocked {#n24} |") → "Held": the row keeps n23, the cell n24, one text edit
  func TestTreeOpsInsertBlocks(t *testing.T) // insert after "Hello.", text "New para.\n": one insert edit, parent doc, after = Hello's id, a fresh "n…" id
  func TestTreeOpsDeleteBlock(t *testing.T)  // delete "Sign in first.": one delete edit on that node
  func TestTreeOpsFindTwice(t *testing.T)    // find "in" occurs 2 times → 422 "find occurs 2 times in help/start.md"
  func TestTreeOpsPage(t *testing.T)         // page op with ToMarkdown(start, IDs) and one word changed: one text edit; a new untagged paragraph: one insert
  func TestTreeOpsPageUnknownID(t *testing.T) // a tag {#nzzz} naming no block → 422 "unknown block id nzzz: leave the tag off a new block"
  func TestSettleIDsDuplicates(t *testing.T) {
      // editor pages (strict false): a paragraph split into two both carrying n5 → the first keeps n5, the second gets a fresh id.
      // a block of page Q's (n7) pasted into P while Q isn't sent → the copy in P gets a fresh id; Q still has n7.
      // n7 moved: in P, and missing from a sent Q → it keeps n7 (a move).
  }
  func TestTreeOpsDrop(t *testing.T)       // Edits [text on n5, insert n9]; drop n9 → Goal == Apply(Base, [text on n5]); Nav [a nav edit on help]; {op: drop, book: help} → Nav empty
  func TestTreeDirectEditsFillBase(t *testing.T) // direct edits with Base "": text (and Was ""), attrs, delete, front, remove-page, insert each apply;
                                                  // a text edit with a wrong Base → 409 naming the node; {op: nav, book: help, nav: […]} lands in w.Nav with Base NavHash(BaseNav);
                                                  // a nav naming a page id the book's goal lacks → 422;
                                                  // a direct {op: add-file, path: help/images/x.png, data} lands in w.Files, and a second one on that path replaces it
  // internal/books/tree/fillbase_test.go
  func TestFillBase(t *testing.T)          // one row per op of phase 2's Base table: FillBase then Apply gives no problem; a set Base is kept; a missing node leaves Base ""
  func TestTreeOpsPages(t *testing.T)      // add-page "help/new.md" "# New\n" → a page "p…" with Label "help/new"; move-page → same id, new Path; remove-page → gone from Goal
  func TestTreeOpsFrontAndFields(t *testing.T) // front summary "x" sets Field{summary, "x"}; text null deletes it; fields sets title, changelog, after
  func TestTreeOpsRefuseIn(t *testing.T)   // in: "B" → 422 "op 1 (change): in isn't used on the block model: edit the goal pages, which hold B's changes"
  func TestTreeOpsValidate(t *testing.T)   // a direct insert edit whose content holds a "video" node → 422 naming the op, never stored (phase 2's bad-edit or phase 1's schema problem, whichever comes first)
  ```

- [ ] **Step 2: Run them to verify they fail**

Run: `go test ./internal/jam/ ./internal/books/tree/ -run 'TestTreeOps|TestSettleIDs|TestTreeDirectEdits|TestFillBase' -v`
Expected: FAIL.

- [ ] **Step 3: Implement `books_tree_ops.go` and `fillbase.go`.** Every page in `Goal` after the ops passes phase 1's `tree.Validate(p.Doc)`, or the edit is 422 with its problems. Ids across pages are `settleIDs`'s job.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/jam/ ./internal/books/tree/ -run 'TestTreeOps|TestSettleIDs|TestTreeDirectEdits|TestFillBase' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/jam/books_tree_ops.go internal/jam/books_tree_ops_test.go internal/books/tree/fillbase.go internal/books/tree/fillbase_test.go
git commit -m "feat(books): resolve request_edit's Markdown conveniences to tree edits by node id"
```

### Task 7: The tree lifecycle writes

**Files:**
- Create: `internal/jam/books_tree_requests.go`
- Modify: `internal/jam/squawks_books_requests.go:49-160` (`BookRequestEdit` becomes `{Version int; Ops []TreeOp; Edits []tree.Edit; Pages []tree.Page}`; `Serve` and `serveSpec` dispatch on the model), `internal/jam/books_requests.go:270` (`Edit` takes `[]anchors.Op` from `TreeOp.Marks`), `internal/jam/books_specs.go` (spec moves dispatch)
- Test: `internal/jam/books_tree_requests_test.go`

**Interfaces:**
- Consumes: Tasks 1–3 and 6; `CreateTreeRequest`, `UpdateTreeRequest`, `SetTreeRequestState`, `TreeRequest`, `TreeSpec`.
- Produces:
  ```go
  // TreeEditBody is a tree edit: ops (conveniences), edits (direct, by node id), and pages (whole goal pages, the app's).
  type TreeEditBody struct { Ops []TreeOp; Edits []tree.Edit; Pages []tree.Page }
  func (s *BookRequests) TreeCreate(ctx context.Context, p Project, w BookWriter, unit, title, changelog string) (books.TreeRequest, error)
  func (s *BookRequests) TreeEdit(ctx context.Context, p Project, w BookWriter, id string, version int, body TreeEditBody) (books.TreeRequest, error)
  func (s *BookRequests) TreePropose(ctx context.Context, p Project, w BookWriter, id string) (books.TreeRequest, error)
  func (s *BookRequests) TreeRemove(ctx context.Context, p Project, w BookWriter, id string) (books.TreeRequest, error)
  func (s *BookRequests) TreeSpec(ctx context.Context, p Project, item string) (books.TreeRequest, error)
  func (s *BookRequests) TreeSpecEdit(ctx context.Context, p Project, w BookWriter, item string, version int, body TreeEditBody) (books.TreeRequest, error)
  func (s *BookRequests) TreeSpecPropose(ctx context.Context, p Project, w BookWriter, item string) (books.TreeRequest, error)
  func (s *BookRequests) TreeSpecRemove(ctx context.Context, p Project, w BookWriter, item string) (books.TreeRequest, error)
  func (s *BookRequests) treeRead(ctx context.Context, p Project, rq books.TreeRequest) TreeRequestRead // a fresh snapshot's TreeRequestReadOf
  func (s *BookRequests) rebaseAfter(ctx context.Context, project string, old, now TreeSnap, edited string) error // decision 6: open requests with edited in their after-chain
  ```

**`TreeEdit`'s order of work**, under `s.locked` with up to `maxEditTries`:
```
refuse a role not in books.writers (mayWrite, books_requests.go:157: 403), as the marks writes do
rq := TreeRequest(id); refuse: not open (409); Version != version (409 with Version);
     Building and any op other than drop, or any edits/pages (409 "request X is building: it takes only drop");
     any field of body on a marks project never reaches here (route dispatch)
snap := ReadTree(…); nodes, nav := splitNav(rq.Edits)
w := treeWork{Base: snap.Base(id), Edits: nodes less add-file, Files: the add-file edits of nodes, Nav: nav, …}   // Diff never makes add-file, so files ride in w.Files
drop ops first: w.Edits filtered by node, w.Nav by book
w.Goal, problems := tree.Apply(w.Base, w.Edits)
body.Pages replace their pages in w.Goal (settleIDs strict=false) and mark Settled; page ops do the same (strict=true)
stale := problems whose page isn't Settled, plus each w.Nav edit whose Base != NavHash(snap.BaseNav(id, book)) and that body doesn't replace
      → 409 "request X has stale edits: <page>: node <n>…; the nav of <book> — drop them ({op: drop, node} / {op: drop, book}) or resend the page (or the nav)", Findings with Code "stale"
applyTreeOps(other ops); applyDirectEdits(body.Edits)      // a direct nav edit replaces w.Nav's edit on its book; a direct add-file goes to w.Files
edits := tree.Diff(w.Base, w.Goal) + w.Files + w.Nav       // Diff never makes a nav edit, so the request's nav edits survive every save
UpdateTreeRequest(version, set Edits, Base = snap.Revision, Title/Changelog/After, State: Approved → Proposed)
rebaseAfter(old snap, new snap, id); then recheck (locked does it)
```
`TreeSpecEdit` on an item with no spec, at version 0, runs the same work on an empty request. Only when it succeeds does it call `CreateTreeRequest` with the resulting edits, so a refused first edit makes nothing (as `createSpec` does today). `TreeRemove` refuses (409) while another open request has it in its `after`. `askReview` on a tree project asks for `request_read(<id>)` (its `changes`) and `book_read(<page>, specs: [<id>], ids: true)`.

- [ ] **Step 1: Write the failing tests** (`newTreeFixture`, `f.do`/`f.refused` through `BookRequestWrites`; add `f.okTree(inst, rest, body) TreeRequestRead`, and `f.landDirect(id)`, which lands a request straight through the store, because `UnitDone`'s tree landing and Task 10's `f.landTree` arrive only in PR 4c: it moves the request to approved with `SetTreeRequestState`, reads `ReadTree`, computes the goal with `tree.Apply(snap.AsIs, nodes)` over the request's node edits, calls `ApplyTree(project, id, the changed goal pages, nil, nil)`, then `f.rq.recheck(ctx, f.project)`. It rebases nothing, so the other open requests keep their old base, which is what a stale case needs):
  ```go
  func TestTreeCreateEditPropose(t *testing.T) {
      // POST /requests {unit: ACME-7, …} → TreeRequestRead{ID: "ACME-7", Lifecycle: draft, Version: 1, Changes: []}.
      // /requests/ACME-7/edit {version: 1, ops: [{op: change, page: help/start.md, find: "Sign in", text: "Log in"}]} → Version 2, one Change of Kind changed, Base == revision.
      // /requests/ACME-7/propose → proposed; the work log has "proposed request ACME-7"; rev is called in and asked with "request_read(ACME-7)".
  }
  func TestTreeEditDirectEdits(t *testing.T) // {version, edits: [{op: delete, page: <start>, node: <Sign in node>}]} → one "removed" change;
                                             // {version, edits: [{op: add-file, path: help/images/x.png, data}]} → the stored Edits still hold that add-file after the save,
                                             // and a later pages save (phase 5's saveBody) keeps it
  func TestTreeEditPageDroppedTag(t *testing.T) // a page op whose Markdown drops one block's tag: Changes holds one "removed" and one "added" line for that text
  func TestTreeEditStaleVersion(t *testing.T)   // version 1 after version 2 → 409 with Version 2
  func TestTreeEditRefusedOnStale(t *testing.T) {
      // A rewords "Hello."; B rewords it too and lands (f.landDirect(B)); A's text edit is stale.
      // an edit adding a paragraph → 409, message names the node, Findings code stale.
      // {ops: [{op: drop, node: <Hello>}]} → 200; Changes no longer holds the Hello line.
  }
  func TestTreeEditApprovedGoesBackToProposed(t *testing.T) // approve (Task 9's TreeApprove, or SetTreeRequestState in this PR), then edit → proposed, the log says so
  func TestTreeBuildingTakesOnlyDrop(t *testing.T)          // building: a change op → 409 "…takes only drop"; a drop → 200, still building
  func TestTreeSpecEditFirstEdit(t *testing.T)              // /specs/ACME-7/edit version 0 with a change op makes ACME-7 at version 2 on unit ACME-7; a refused first edit (find twice) makes no request
  func TestTreeRemoveRefusedWhileAfter(t *testing.T)        // B after [A]: remove A → 409; remove B, then A → removed
  func TestTreeEditRebasesDependents(t *testing.T)          // B after [A]; A inserts a paragraph, B rewords it; A rewords another node: B's version moves on, its edits still apply
  func TestTreeEditKeepsNavEdit(t *testing.T)               // a request stored with a nav edit on help (as the conversion makes): a change op, then a pages save, each keep the nav edit;
                                                            // Changes ends with the "nav" line; {op: drop, book: help} removes it
  func TestMarksRoutesRefuseTreeFields(t *testing.T)        // newReqFixture: edit with "edits" or "pages" → 409 "…aren't on the block model yet"; with ops only → today's answer
  func TestTreeRoutesRefuseMarksOps(t *testing.T)           // newTreeFixture: ops [{op: change, in: "B", …}] → 422 naming in
  func TestTreeWritesNeedWriters(t *testing.T)              // a session whose role isn't in books.writers: create, edit (ops, edits and pages), propose, remove,
                                                            // spec_edit and spec_remove on the tree routes each → 403 naming books.writers, nothing stored
  ```
  `TreeCreate`, `TreeEdit`, `TreePropose`, `TreeRemove` and the spec forms each call `mayWrite(p, w)` first, as their marks counterparts do.

- [ ] **Step 2: Run them to verify they fail**

Run: `go test ./internal/jam/ -run 'TestTree(Create|Edit|Building|Spec|Remove|Routes)|TestMarksRoutesRefuseTreeFields' -v`
Expected: FAIL.

- [ ] **Step 3: Implement** `books_tree_requests.go` and the route dispatch. Each write route answers `s.treeRead(…)` on success and `WriteBookRequestError` on refusal.

- [ ] **Step 4: Run the whole books suite**

Run: `go test ./internal/jam/ -run 'Book|Spec|Tree' -v`
Expected: PASS, the marks tests unchanged.

- [ ] **Step 5: Commit**

```bash
git add internal/jam/books_tree_requests.go internal/jam/books_tree_requests_test.go internal/jam/squawks_books_requests.go internal/jam/books_requests.go internal/jam/books_specs.go
git commit -m "feat(books): create, edit, propose and remove requests as tree edits"
```

### Task 8: MCP writing tools

**Files:**
- Modify: `cmd/jam-studio-agent/mcp_books_requests.go:20-240`
- Test: `cmd/jam-studio-agent/mcp_books_requests_test.go`

**Interfaces:**
- Consumes: Task 7's routes.
- Produces:
  - `requestEditOp` gains `Node string \`json:"node,omitempty"\`` and `Book string \`json:"book,omitempty"\``.
  - `requestEditIn` and `specEditIn` gain `Edits []json.RawMessage \`json:"edits,omitempty"\`` (forwarded as they are, so the tool doesn't pin `tree.Edit`'s schema twice), and their `Ops` field becomes `json:"ops,omitempty"` (`mcp_books_requests.go:29,56`): the SDK makes every field without `omitempty` required in the input schema, so without it a call with only `edits` is refused before the handler runs. Each needs ops or edits, not neither (the handler's check).
  - `editOps` gains a block-model paragraph: edits by node id (`insert {page, parent, after, content}`, `delete {page, node}`, `move {page, node, parent, after}`, `text {page, node, now}`, `attrs {page, node, attrs}`), and `nav {book, nav}`, which sets a book's whole nav when the request lands (`base` may be left out: Jam fills it); `{op: page}` takes Markdown with `ids: true` tags, where an untagged block is new and a missing tag is a delete; `{op: drop, node}` takes a node's edits out and `{op: drop, book}` the book's nav edit; `in` isn't used. A page the request adds joins the end of its book's nav at landing without a nav edit.
  - New helper `treeRequestsJam(t)`, like `requestsJam` but on a switched project.

- [ ] **Step 1: Write the failing test**
  ```go
  func TestSpecToolsOnTrees(t *testing.T) {
      // treeRequestsJam: spec_edit {item: ACME-7, version: 0, ops: [{op: change, page: help/start.md, find: "Sign in", text: "Log in"}]} → text has "\"changes\"" and "\"version\":2".
      // spec_edit {item: ACME-7, version: 2, edits: [{"op":"delete","page":…,"node":…}]} → version 3.
      // spec_edit with neither ops nor edits → tool error "spec_edit needs ops or edits".
      // request_edit {id, version, edits: […]} with no ops key passes the tool's input-schema validation (ops isn't required) and reaches Jam.
  }
  ```

- [ ] **Step 2: Run it to verify it fails**

Run: `go test ./cmd/jam-studio-agent/ -run TestSpecToolsOnTrees -v`
Expected: FAIL.

- [ ] **Step 3: Implement** the fields, the forwarding, and the descriptions.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./cmd/jam-studio-agent/ -run 'BookRequest|SpecTools' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add cmd/jam-studio-agent/mcp_books_requests.go cmd/jam-studio-agent/mcp_books_requests_test.go
git commit -m "feat(studio-agent): spec_edit and request_edit take tree edits"
```

---

# PR 4c — gates, landing, wiring, `book_put`, and the brief

### Task 9: Approval and building gated on Check

**Files:**
- Modify: `internal/jam/books_tree_requests.go` (`TreeApprove`, `TreeRequestMoves`), `internal/jam/request_builds.go:86` (`build`), `internal/jam/books_requests.go:440` (`Approve` uses `s.specs()` for `RequestBuilds.Books`)
- Test: `internal/jam/books_tree_gates_test.go`, `internal/jam/request_builds_test.go`

**Interfaces:**
- Consumes: Task 1's `ModelRequests`; Task 3's stored Check.
- Produces:
  ```go
  func (s *BookRequests) TreeApprove(ctx context.Context, p Project, w BookWriter, id string, version int) (books.TreeRequest, error)
  func TreeRequestMoves(p Project, w BookWriter, rq books.TreeRequest) []string // as RequestMoves; "apply" only when approved and rq.Check.Ready
  // RequestBuilds gains: Trees books.TreeReader // nil: no project is on trees
  ```
  `TreeApprove` keeps `Approve`'s rules: approvers only, version required and current, 409 with the findings on any `error` finding, `Check.Errors > 0`, or a non-empty `Check.DeadLinks`. Dead links block approval here because the spec says link checks gate approval, while phase 2 files `dead-link` at level `decision` (it also blocks landing, through `Ready`). Then it calls `StartedUnder` with `Books: s.specs()`. If the spec's unit is already done, it lands (Task 10's `applyDoneTree`, decision 5). `RequestBuilds.build`, on a tree project (`BooksModel(ctx, b.Trees, project)`), leaves an approved spec with Check errors or dead links as it is and logs `books: spec not building: Check has errors` (or `…: it has dead links`) at Info. A marks project keeps today's behaviour exactly.

- [ ] **Step 1: Write the failing tests**
  ```go
  func TestTreeApproveRefusedOnCheckErrors(t *testing.T) // a request inserting an image with alt "" (phase 2's no-alt, level error) → 409 with Findings; after setting the alt → approved
  func TestTreeApproveRefusedOnDeadLinks(t *testing.T)   // a request adding a link to page:p999 (phase 2's dead-link, level decision, in Check.DeadLinks) → 409 naming the link; after removing it → approved
  func TestTreeApproveStartedUnit(t *testing.T)          // ACME-7 in progress, approve → building at once
  func TestTreeBuildGatedOnCheck(t *testing.T)           // newBuildsRig on a switched project: an approved spec with Check.Errors 1, or with one DeadLinks entry, stays approved when its unit starts; with neither it moves to building
  func TestTreeBuildIgnoresMarksCopy(t *testing.T)       // the switched project still holds an approved marks request ACME-7: the unit starting moves only the tree request; the marks copy stays approved
  func TestTreeRequestMoves(t *testing.T)                // alice on approved, Check.Ready false: [edit approve…] lacks "apply"; Ready true: has it
  ```

- [ ] **Step 2: Run them to verify they fail**

Run: `go test ./internal/jam/ -run 'TestTreeApprove|TestTreeBuild|TestTreeRequestMoves' -v`
Expected: FAIL.

- [ ] **Step 3: Implement.**

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/jam/ -run 'Approve|Build|Moves' -v`
Expected: PASS, the marks tests included.

- [ ] **Step 5: Commit**

```bash
git add internal/jam/books_tree_requests.go internal/jam/books_tree_gates_test.go internal/jam/request_builds.go internal/jam/request_builds_test.go internal/jam/books_requests.go
git commit -m "feat(books): Check errors block approving a tree request and its move to building"
```

### Task 10: Landing on unit done

**Files:**
- Create: `internal/jam/books_tree_land.go`
- Modify: `internal/jam/books_requests.go:793` (`unitDoneIn` uses `UnitSpec(ctx, s.specs(), u)` and dispatches on the model), `internal/jam/books_tree_requests.go` (`TreeApply`), `internal/jam/books_apply_merge.go` (`unitMerges` :125, `sweepMerges` :154, `checkMerge` :253, `followCopies` :486, `pushed` :576: skip a tree project)
- Test: `internal/jam/books_tree_land_test.go`

**Interfaces:**
- Consumes: `tree.Apply`, `tree.Rebase`, `books.TreeStore.ApplyTree`, `PutBook`, `UpdateTreeRequest`, `TreeRequest.Standing` (phase 3); Task 2's `TreeSnap`, `splitNav`, `BaseNav`, `books.NavHash`.
- Produces:
  ```go
  func (s *BookRequests) applyDoneTree(ctx context.Context, p Project, id string, tell bool) string // what to say in the work log, "" for nothing
  func (s *BookRequests) landTree(ctx context.Context, p Project, id string) error                // under the lock: apply, store, nav, rebase others
  func (s *BookRequests) TreeApply(ctx context.Context, p Project, w BookWriter, id string) (books.TreeRequest, error) // the app's Apply: approvers, approved and ready only
  func landedPages(old, now tree.Pages) (changed []tree.Page, removed []string) // pages whose doc hash, path, label, or front differ; ids gone
  ```
  `landTree`: refuse 409 unless approved or building and `rq.Check != nil && rq.Check.Ready`. The reason names what isn't ready: stale nodes, conflicts, blocked by, not after, dead links, errors. Then `nodes, nav := splitNav(rq.Edits)` and `now, problems := tree.Apply(snap.AsIs, nodes)`. Any decision problem, or a nav edit whose `Base` isn't `NavHash` of the stored nav, is a 409 naming the stale nodes (or the nav), and nothing is stored. Otherwise call `ApplyTree(project, id, changed, removed, the add-file edits as []books.File)`, then set each touched book's nav as decision 7 says (the nav edit's `Nav`, or the stored nav, then the request's new pages appended and its removed pages dropped) with `PutBook` when it changed. A `PutBook` failure after `ApplyTree` is logged at Warn and said in the work log (`…its nav wasn't updated: <why>; book_put fixes it`); the pages stay applied. Then rebase every other open request as decision 6 says: `next` is `snap` with `AsIs = now`, `Revision` the new revision, and `id` taken out of `Requests` (or, for a standing request, its edits emptied). For each q in `snap.AllOpen()` less `id`, in that order: `old, _ := snap.Base(q)`, `nb, _ := next.Base(q)`, `edits, stale := tree.Rebase(q's node edits, old, nb)`; store `edits` plus q's nav edits with `Base` = the new revision, and put them in `next.Requests[q]` before the next q. Rebasing from bare `snap.AsIs` to `now` would be wrong: a node that q's open after-chain inserts is in neither, so q's edits on it would come back stale on every landing. `rebaseAfter` (Task 7) runs this same loop over the requests with `edited` in their after-chain. Another request's nav edit on a touched book is rebased too: when its `Base` was the old nav's hash and the landed request had no nav edit on that book, the landing's appended pages are appended to its `Nav` and its removed pages dropped, and its `Base` becomes `NavHash` of the new nav; otherwise it is left for Check to report `stale`.

A **standing** request (`rq.Standing`, the *Fixes* request) stays open when it lands, as marks' `anchors.ApplyMarks` keeps it: after `ApplyTree`, `UpdateTreeRequest` clears its `Edits`, sets `Base` to the new revision, bumps its version, and leaves its state as it was (approved or building). Phase 3's `ApplyTree` leaves a `Standing` request's state alone (Contract note 12). Today's marks path refuses to apply a standing request at all (`books_requests.go:555`); the tree path lands it. `applyDoneTree` says `Jam applied request X, as X is done: its changes are the books' now.`, or `Jam didn't apply request X when X was done: <reason>.` when `tell` is set. `WatchUnits` and `unitChanged` are unchanged. Merge following and merge checks read `p.Books.Copies` from the project config, not from the marks store, so on their own they would keep running on a switched project (cove keeps `books.copies` until phase 6's 6h) against a marks store that refuses `SetCopyCursor`/`Apply` with `ErrModel`, and against PR 6f's commit that deletes every `.manifest`. So each of them skips a project whose `s.model` is `books.ModelTree`: `unitMerges` returns before `checkMerge` and `followCopies`, `checkMerge` and `followCopies` return at once, `pushed` skips the project, and `sweepMerges` neither follows its copies nor counts them (their follows are forgotten). A model read that fails is logged and the project skipped this round. Phase 6's 6g then deletes this code.

- [ ] **Step 1: Write the failing tests** (add `f.landTree(id)`, which approves through `SetTreeRequestState` and calls `UnitDone`):
  ```go
  func TestTreeLandOnUnitDone(t *testing.T) {
      // ACME-7 rewords "Sign in first." and adds page help/new.md; approved; Check ready; f.rq.UnitDone(ctx, ACME-7 done).
      // TreePage(start) holds the new words; help/new.md is a page with its label; help's Nav ends with its id;
      // ACME-7 is applied; AsIsRevision moved on; the log has "Jam applied request ACME-7".
  }
  func TestTreeLandNotReady(t *testing.T)       // Check.Ready false (blocked by B) → nothing stored; log "Jam didn't apply request ACME-7 when ACME-7 was done: it's blocked by B"
  func TestTreeLandStaleBlocks(t *testing.T)    // A and B reword the same words; B lands; A's unit done → not applied, log names the node; a drop on A (building) then lands it
  func TestTreeLandRebasesOthers(t *testing.T)  // A rewords node x, B rewords node y; A lands: B's Version moved on, B.Base == the new revision, B's goal still holds its words
  func TestTreeLandRebasesAfterChain(t *testing.T) // A (open, not landing) inserts paragraph n50; B, after [A], rewords n50; unrelated C lands:
                                                   // B's edit is not stale, B's goal still holds its words on n50, and B's Check has no stale finding
  func TestTreeLandRemovedPageDropsNav(t *testing.T)   // a remove-page lands: the page and its nav entry are gone
  func TestTreeLandConvertedNavEdit(t *testing.T) {
      // a request stored as phase 3's conversion makes it: add-page help/new.md plus {op: nav, book: help, nav: [Start, {New, under a "Guides" heading entry}], Base: NavHash(stored nav)}.
      // it lands: help's Nav == the nav edit's (New not appended a second time); Changes before landing had the "nav" line; no bad-edit finding ever.
      // another open request C with a nav edit on help, Base the old nav's hash: after the landing C is stale on the nav and doesn't land; {op: drop, book: help} on C settles it.
      // another open request D that only adds help/other.md: after the landing D's Check is ready; D lands and other.md is appended after New.
  }
  func TestTreeLandKeepsStandingOpen(t *testing.T) // a Standing request on a standing unit rewords a line and lands: the page holds the words; the request is still approved,
                                                   // Edits empty, Base == the new revision, Version moved on; a second edit and landing work the same way
  func TestTreeLandMovePageKeepsLinksLabelDistrict(t *testing.T) {
      // the map has a district covering "help/*"; page other.md links to start's id (page:<start>); ticket COV-1 carries label page:help/start.
      // a request move-pages start.md → help/guides/start.md and lands.
      // book_read(help/other.md) links to "guides/start.md"; start's Label is still "help/start"; checkTree adds no map-uncovered-page finding;
      // the status card's Pages for COV-1 resolve page:help/start to BookPageRoute(acme, "help", "guides/start.md");
      // LinkMap(inst).Pages("help/guides/start.md") finds it, and "help/start.md" no longer does.
  }
  func TestTreeApplyApproverOnly(t *testing.T)  // impl's TreeApply → 403; alice's on a proposed request → 409; on approved and ready → applied
  func TestTreeApproveLandsDoneUnit(t *testing.T) // ACME-7 done while A was proposed; alice approves → applied at once
  func TestTreeProjectSkipsMergeFollowing(t *testing.T) {
      // newTreeFixture with books.copies set (folder help, repo acme/app) and a fake Repos that records calls.
      // a unit with a merged PR whose files change help's .manifest: unitChanged, sweepMerges and a push signal on acme/app
      // make no ManifestCommits, PullFiles or FileAt call and no CopyCursor/SetCopyCursor call, and post nothing in any log.
      // the same on newReqFixture (marks) still follows, as today.
  }
  ```

- [ ] **Step 2: Run them to verify they fail**

Run: `go test ./internal/jam/ -run 'TestTreeLand|TestTreeApply|TestTreeApproveLands|TestTreeProjectSkipsMergeFollowing' -v`
Expected: FAIL. (`TestTreeLandMovePageKeepsLinksLabelDistrict`'s status-card and `LinkMap` asserts need Tasks 16 and 18: write them there, in `internal/jam/userui/status_test.go` and `internal/jam/links_duty_test.go`, on the same landed fixture; Task 10's version asserts the `book_read`, label and map parts.)

- [ ] **Step 3: Implement `books_tree_land.go`** and the dispatch.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/jam/ -run 'UnitDone|WatchUnits|TreeLand|TreeApply|TreeApprove|TreeProjectSkips|PRMerged|Follow' -v`
Expected: PASS, `TestBookRequestUnitDone`, `TestBookRequestWatchUnits*` and the `books_apply_merge_test.go` tests (marks projects) unchanged.

- [ ] **Step 5: Commit**

```bash
git add internal/jam/books_tree_land.go internal/jam/books_tree_land_test.go internal/jam/books_requests.go internal/jam/books_tree_requests.go
git commit -m "feat(books): land a ready tree request when its unit is done, rebasing the others"
```

### Task 11: Model-aware readers everywhere, and wiring

**Files:**
- Modify: `cmd/jam/main.go:2303-2330,2459-2472` (`Trees: bookStore` on `BookRequests`, `BookReader`, `BooksMap.Trees`, `RequestBuilds.Trees`; `reqs.requests = jam.ModelRequests{Marks: bookStore, Trees: bookStore}`; `RequestBuilds.Books` the same), `internal/jam/userui/userui.go:68` (add `Trees books.TreeStore` to `Deps`), the userui wiring near `cmd/jam/main.go:3108`, `internal/jam/userui/status.go:211-230` (`heldBySpecs`'s `specCache` wraps `jam.ModelRequests`), `internal/jam/userui/work.go:193` (`unitSpec` reads through `ModelRequests`), `internal/jam/squawks.go:256` (`/import` and `/export` refuse on a tree project with `onTree("the book tools")`)
- Test: `internal/jam/userui/status_test.go`, `internal/jam/userui/work_test.go`, `internal/jam/squawks_books_import_test.go`

**Interfaces:**
- Consumes: Task 1.
- Produces: `userui.Deps.Trees`; no new functions.

- [ ] **Step 1: Write the failing tests**
  ```go
  func TestStatusHeldByTreeSpec(t *testing.T)    // statusEnv on a switched project with a draft tree spec on COV-1: the ticket's status is "waiting" and WaitsOn names the spec, as for marks
  func TestWorkUnitAPITreeSpec(t *testing.T)     // unitsEnv + a tree spec on COV-1 titled "Say more": WorkUnit.Spec == {ID: COV-1, Title: "Say more", State: draft, Version: 1, URL: "/app/user/p/<proj>/books?v=COV-1"}
                                                 // (the title comes through TreeRequestAsRequest's Config: work.go:205 reads it with requestEntry)
  func TestBooksImportRefusedOnTree(t *testing.T) // POST /squawks/books/import on a switched project → 409 "this project's books are on the block model: use the book tools"
  ```

- [ ] **Step 2: Run them to verify they fail**

Run: `go test ./internal/jam/ ./internal/jam/userui/ -run 'TestStatusHeldByTreeSpec|TestWorkUnitAPITreeSpec|TestBooksImportRefusedOnTree' -v`
Expected: FAIL.

- [ ] **Step 3: Implement** the fields and the wiring. `go build ./...` must pass.

- [ ] **Step 4: Run the packages**

Run: `go test ./internal/jam/... ./internal/dispatcher/ ./cmd/jam/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add cmd/jam/main.go internal/jam/userui internal/jam/squawks.go internal/jam/squawks_books_import_test.go
git commit -m "feat(books): read specs from a project's own model everywhere, and wire the tree store"
```

### Task 12: `book_put` for writers; `public` and `internalAreas` stay operators'

Phase 3 ships book create and settings for operators only: `BookSettings.Put`, `BookPut` (JSON `folder`, and the optional `name`, `title`, `label`, `nav`, `internalAreas`, `public`, each kept as stored when left out), and the admin route `PUT /admin/books/{project}/books/{folder}` with `jam books put-book`. Phase 3's `PutBook` already refuses a bad folder, label or nav (`ErrInvalid` → 422). This task gives writer sessions a narrower path, `POST /squawks/books/book` and the MCP tool `book_put`, with decision 8's rules. It lands here, after Task 11's wiring, and it refuses a project that has no book set, because `Put` would put such a project on the block model (phase 3, Contract note 12).

**Files:**
- Create: `internal/jam/squawks_books_book.go`, `internal/jam/squawks_books_book_test.go`, `cmd/jam-studio-agent/mcp_books_book.go`, `cmd/jam-studio-agent/mcp_books_book_test.go`
- Modify: `internal/jam/squawks.go` (`BooksRoutes` gets `Book *BooksBook`; route `rest == "/book" && POST`), `internal/jam/squawks_books_read_test.go` (the route table), `cmd/jam-studio-agent/mcp.go` (`addBookPutTool`), `internal/jam/setup_config.go:20` (`IntercomTools` gets `"book_put"` after `"book_pages"`), `internal/jam/testdata/setup/role.golden` and `studio.golden` (regenerated), `cmd/jam/main.go` (`BooksRoutes{… Book: &jam.BooksBook{…}}`, next to the `Trees` fields Task 11 wires)

**Interfaces:**
- Consumes: phase 3's `BookSettings.Put`, `BookPut`, `errNotTreeText` and `TreeBooks`; `ProjectBooks.Writers`; and the `BooksMap.Handle` shape (`squawks_books_map.go:73-100`).
- Produces: `type BooksBook struct{ Store Store; Trees books.TreeReader; Settings *BookSettings }` with `Handle(w, r, inst Instance)`, and the MCP tool `book_put` (in: `folder`, and optional `name`, `title`, `label`, `nav`; no `public` or `internalAreas`; out: the `TreeBook`). The tool's input struct holds the optional fields as pointers with `omitempty` (`Name, Title, Label *string`, `Nav *[]json.RawMessage`), so the schema doesn't require them and the tool forwards only the keys the session sent: a left-out `label` stays absent, while `label: ""` is sent and clears it. The body is phase 3's `BookPut`, so a field left out keeps its stored value. `BooksBook.Handle` refuses, in this order:
  - a role not in `books.writers`: 403 naming `books.writers`;
  - a project with no book set: 409 `this project has no books in Jam yet: an operator starts them with jam books put-book`; a marks project: 409 `errNotTreeText`;
  - a body that carries the key `public` or `internalAreas`, whatever its value: 403 `only an operator may change a book's public or internalAreas: jam books put-book`;
  - a new book without `name` and `title`, or a bad setting: 422.

  The admin route is unchanged: operators set `public` and `internalAreas`, and each change of either is logged at Info with the operator.

- [ ] **Step 1: Write the failing tests**
  ```go
  func TestBooksBookPut(t *testing.T)     // on newTreeFixture: a writer's POST {folder: "guide", name, title} → 200 TreeBook; a role not in books.writers → 403 naming books.writers;
                                          // a marks project → 409 errNotTreeText; a project with no book set → 409 naming jam books put-book, and Model is still ErrNotFound;
                                          // label "x" → 422; a new book with no title → 422; GET → 405
  func TestBooksBookKeepsWhatItLeavesOut(t *testing.T) // help has label "help/", nav [Start] and public true (set by the admin PUT): a session's {folder: "help", title: "Help!"}
                                                      // → title changed, label, nav, internalAreas and public unchanged
  func TestBooksBookPublicAndAreasAreOperators(t *testing.T) {
      // a writer session's POST {folder: "guide", name, title, public: true} → 403 naming jam books put-book; nothing stored.
      // on the public book help: {folder: "help", public: false} → 403; {folder: "help", internalAreas: []} → 403; {…, public: true} (no change) → 403 too;
      // help stays public with its internal areas. The admin PUT with public and internalAreas → 200, both set.
  }
  func TestMCPBookPut(t *testing.T)       // fake Jam (as mapEditSession in mcp_books_map_test.go): the tool posts BookPut to /squawks/books/book and returns the book;
                                          // {folder: "help", title: "T"} posts exactly the keys folder and title; {folder: "help", label: ""} posts label ""
  func TestMCPBookPutRefused(t *testing.T) // 403, 409 and 422 reach the session with "(403)" / "(409)" / "(422)" and Jam's reason; no folder → "folder is required"
  ```
  `TestIntercomToolsMatchJam` already fails until `IntercomTools` lists `book_put`.

- [ ] **Step 2: Run them to verify they fail**

Run: `go test ./internal/jam/ ./cmd/jam-studio-agent/ -run 'BooksBook|MCPBookPut|IntercomTools' -v`
Expected: FAIL.

- [ ] **Step 3: Implement** the handler, with its refusals before it calls `Settings.Put` (decode the body once into a `map[string]json.RawMessage` to see which keys it carries, then into `BookPut`), the route, the tool and the wiring. The tool description reads: "Add or change a book of your project on the block model: folder, and any of name, title, label (empty or a prefix ending in /) and nav (entries by page id); a field you leave out keeps its value. A new book needs name and title. Whether a book is published (public) and which folders are team-only (internalAreas) are an operator's settings: ask a person. Refused for a project with no books in Jam or whose books aren't on the block model yet (409), a bad setting (422), and a role not in books.writers (403)."

- [ ] **Step 4: Regenerate the setup goldens.** `role.golden` and `studio.golden` list the intercom tools, so `TestRoleSetupGolden` and `TestInstanceSetupGolden` fail once `IntercomTools` has `book_put`. Run `go test ./internal/jam -run 'RoleSetupGolden|InstanceSetupGolden' -update-setup`, then review the diff: the only change is `book_put` after `book_pages` on each file's `intercom` line.

- [ ] **Step 5: Run the tests to verify they pass**

Run: `go test ./internal/jam/ ./cmd/jam-studio-agent/ ./cmd/jam/ -run 'BooksBook|AdminPutBook|MCPBookPut|IntercomTools|SetupGolden' -v`, then `go test ./...`
Expected: PASS, phase 3's `TestAdminPutBook` included.

- [ ] **Step 6: Commit**

```bash
git add internal/jam/squawks_books_book.go internal/jam/squawks_books_book_test.go internal/jam/squawks.go internal/jam/squawks_books_read_test.go internal/jam/setup_config.go internal/jam/testdata/setup/role.golden internal/jam/testdata/setup/studio.golden cmd/jam-studio-agent/ cmd/jam/main.go
git commit -m "feat(books): book_put for writers; public and internal areas stay operators'"
```

### Task 13: The implementer's brief

**Files:**
- Create: `internal/jam/books_brief.go`
- Modify: `internal/dispatcher/units.go:26-45,385-398` (`briefs SpecBriefer` on `Units`, `SetBriefs`, the brief in `raiseClaimed`), `cmd/jam/requisitioners.go:64,330` (pass `bookRequests` as the briefer), `cmd/jam/main.go:2469`
- Test: `internal/jam/books_brief_test.go`, `internal/dispatcher/units_test.go`

**Interfaces:**
- Consumes: Task 2 (`TreeSnap.Changes`, `TreeSnap.PagePath`), `lineage` (`specs.go:67`).
- Produces:
  ```go
  // dispatcher:
  type SpecBriefer interface{ SpecBrief(ctx context.Context, u jam.UnitState) (string, error) }
  func (u *Units) SetBriefs(b SpecBriefer)
  // jam: the brief section for u: each open tree spec from u up its lineage, nearest first; "" on a marks project or with none.
  func (s *BookRequests) SpecBrief(ctx context.Context, u UnitState) (string, error)
  const maxBriefChanges = 50
  ```
  The brief's exact text (one section per spec):
  ```
  ## The spec: <id> (<state>)

  <"This work item's spec" | "The spec of <key>, a work item over this one">, "<title>". It changes the books like this:

  - <page title>: <change line>
  …(at most 50; then "- … and N more: spec_read(<item>) lists them all")

  Read the pages as they will be, with the changes marked: `book_read(<page>, specs: [<item>], ids: true)` for <page>, … . `spec_read(<item>)` has the whole spec. Build what it says; the books take its changes when <item> is done.
  ```
  `raiseClaimed` puts the brief between `AssembleBrief` and `logHistory`. A briefer error is logged, the brief is left out, and the raise goes on.

- [ ] **Step 1: Write the failing tests**
  ```go
  func TestSpecBrief(t *testing.T) // newTreeFixture, approved ACME-7 rewording a line: the brief has "## The spec: ACME-7 (approved)", "- Start: ", "book_read(help/start.md, specs: [ACME-7], ids: true)"; on newReqFixture it's ""
  func TestSpecBriefCaps(t *testing.T) // 60 changes → 50 lines and "… and 10 more"
  func TestUnitsBriefInPrompt(t *testing.T) // dispatcher: a fake SpecBriefer answering "## The spec: X" → the raise's Prompt holds it after "body of AET-1" and before "work:AET-1"; a failing briefer still raises
  ```

- [ ] **Step 2: Run them to verify they fail**

Run: `go test ./internal/jam/ ./internal/dispatcher/ -run 'TestSpecBrief|TestUnitsBriefInPrompt' -v`
Expected: FAIL.

- [ ] **Step 3: Implement.**

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/jam/ ./internal/dispatcher/ ./cmd/jam/ -run 'Brief|Units|Requisitioner' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/jam/books_brief.go internal/jam/books_brief_test.go internal/dispatcher/units.go internal/dispatcher/units_test.go cmd/jam/requisitioners.go cmd/jam/main.go
git commit -m "feat(dispatcher): hand a ticket session its spec's changes and how to read them"
```

---

# PR 4d — the app's books API on trees

### Task 14: App types and reading routes

**Files:**
- Create: `internal/jam/userui/books_tree.go`, `web/app/src/api/tree.ts`
- Modify: `internal/jam/userui/apitypes.go:941-1060` (`BooksView` gains `Model string \`json:"model"\``, set to `"marks"`; new types below), `internal/jam/userui/books.go:23-31,62,167,233,260` (dispatch), `tygo.yaml`
- Test: `internal/jam/userui/books_tree_test.go`

**Interfaces:**
- Consumes: Task 2 (`jam.ReadTree`, `jam.TreeSnap` and its methods), Task 9's `TreeRequestMoves`.
- Produces (in `apitypes.go`; `tree.*` types map in `tygo.yaml` to the TS names in `web/app/src/api/tree.ts`, which the `frontmatter` imports):
  ```go
  type TreeBooksView struct {
      Model    string             `json:"model"` // "tree"
      Project  string             `json:"project"`
      Books    []TreeBook         `json:"books"`
      Pages    []TreePageEntry    `json:"pages"`
      Requests []TreeRequestEntry `json:"requests"`
  }
  type TreeBook struct { // books.TreeBook, as the app reads it
      Folder        string          `json:"folder"`
      Name          string          `json:"name"`
      Title         string          `json:"title"`
      Label         string          `json:"label"`
      Nav           []TreeNavEntry  `json:"nav"`
      InternalAreas []string        `json:"internalAreas"`
      Public        bool            `json:"public"`
  }
  type TreeNavEntry struct { Page string `json:"page,omitempty"`; URL string `json:"url,omitempty"`; Title string `json:"title,omitempty"`; Children []TreeNavEntry `json:"children,omitempty"` } // URL: an entry linking outside the books (phase 3's NavEntry.URL)
  type TreePageEntry struct { ID, Book, Path, Label, Title string } // json: id, book, path, label, title
  type TreeRequestEntry struct {
      ID        string        `json:"id"`
      Title     string        `json:"title"`
      Lifecycle string        `json:"lifecycle"`
      State     *BookCheck    `json:"state,omitempty"`
      Changes   []tree.Change `json:"changes"`
  }
  type TreeBookPage struct { // GET …/books/pages/{pageID}?v=
      Page     tree.Page          `json:"page"`              // the as-is page; for a page only the version has, the version's
      Overlay  *tree.Page         `json:"overlay,omitempty"` // v=goal or v=<id>: the marked page (tree.MarkPages)
      Requests []TreeRequestEntry `json:"requests"`          // open requests that change this page
  }
  type TreeBookRequest struct { // GET …/books/requests/{id} on a tree project, and every write's answer
      ID        string        `json:"id"`
      Unit      string        `json:"unit"` // the request's work item, for the panel's Work item link
      Title     string        `json:"title"`
      Changelog string        `json:"changelog"`
      After     []string      `json:"after"`
      Lifecycle string        `json:"lifecycle"`
      Version   int           `json:"version"`
      Base      int           `json:"base"`
      State     *BookCheck    `json:"state,omitempty"`
      Findings  []BookFinding `json:"findings"`
      Moves     []string      `json:"moves"`
      Changes   []tree.Change `json:"changes"`
      Edits     []tree.Edit   `json:"edits"` // add-file Data left out
  }
  // BookFinding gains Page, Node string (json page, node, omitempty).
  ```
  `web/app/src/api/tree.ts` declares `TreeNode`, `TreeMark`, `TreeField`, `TreePage`, `TreeEdit`, `TreeChange`, with exactly the Shared Contract's JSON names. `tygo.yaml` userui `type_mappings`: `tree.Page: TreePage`, `tree.Node: TreeNode`, `tree.Edit: TreeEdit`, `tree.Change: TreeChange`; `frontmatter: 'import type { TreeChange, TreeEdit, TreeNode, TreePage } from "./tree";'`.

  Routes: `GET …/books` answers `TreeBooksView` on a tree project. New `GET /app/user/api/projects/{project}/books/pages/{pageID}`: 409 (`conflict`) on marks, 404 for an unknown page or version, and `v` defaults to `next`. `GET …/books/requests/{id}` answers `TreeBookRequest`. `GET …/books/{book}/files/{path...}` reads `TreeFiles(folder)`, and then, when `?v=<id>` names an open request, that request's add-file edits. `GET …/books/{book}/pages/{path...}` is 409 on a tree project.

- [ ] **Step 1: Write the failing tests** (fixture `treeBooksEnv(t)`: `fixture()`, a `books.Mem` switched with book help (a page `start.md` whose nav lists it, and an image `img/shot.png`), open request COV-9 rewording a line and adding a file, `e.Deps.Books = st; e.Deps.Trees = st`):
  ```go
  func TestTreeBooksView(t *testing.T)    // Model "tree"; Books[0].Nav[0].Page == start's id; a nav entry {URL: "https://example.com", Title: "Site"} comes through with its url; Pages[0] == {id, "help", "start.md", "help/start", "Start"}; Requests[0].Changes has one line
  func TestTreeBookPageVersions(t *testing.T) // v=next: no overlay; v=COV-9: overlay whose changed paragraph has attrs.change "changed"; v=goal: same; v=COV-404 → 404; an unknown page → 404
  func TestTreeBookRequest(t *testing.T)  // TreeBookRequest: lowercase JSON keys ("id", "unit": "COV-9", "version"), Changes, Moves for a member ["edit","propose","remove"] on a draft they wrote
  func TestTreeBookFile(t *testing.T)     // as-is img/shot.png served with jam.SafeFileHeaders; img/new.png only with ?v=COV-9
  func TestMarksBooksRoutesOnTree(t *testing.T) // GET …/books/help/pages/start → 409 code conflict; on booksEnv (marks) GET …/books/pages/p1 → 409; booksEnv's BooksView has Model "marks"
  ```

- [ ] **Step 2: Run them to verify they fail**

Run: `go test ./internal/jam/userui/ -run 'TestTreeBook|TestMarksBooksRoutesOnTree' -v`
Expected: FAIL.

- [ ] **Step 3: Implement**, then `go generate ./internal/jam/userui/` and `cd web/app && npx tsc --noEmit`.

- [ ] **Step 4: Run the checks**

Run: `go test ./internal/jam/userui/ && ./scripts/app-types-check.sh && (cd web/app && npx tsc --noEmit)`
Expected: PASS. `app-types-check` passes only after the regenerated `types.ts` is committed, so run it again after Step 5.

- [ ] **Step 5: Commit**

```bash
git add internal/jam/userui/books_tree.go internal/jam/userui/books_tree_test.go internal/jam/userui/apitypes.go internal/jam/userui/books.go internal/jam/books_tree.go tygo.yaml web/app/src/api/tree.ts web/app/src/api/types.ts
git commit -m "feat(app): the books API reads a switched project's trees"
```

### Task 15: App writes

**Files:**
- Modify: `internal/jam/userui/books.go:320-390` (`apiBookRequestCreate` and `apiBookRequestMove` dispatch; `engineOps` maps through `jam.TreeOp.Marks`), `internal/jam/userui/apitypes.go:1080-1103` (`BookEditOp` gains `Node`; `BookRequestEdit` gains `Edits []tree.Edit \`json:"edits,omitempty"\``, `Pages []tree.Page \`json:"pages,omitempty"\``), `internal/jam/userui/books_tree.go`
- Test: `internal/jam/userui/books_tree_test.go`

**Interfaces:**
- Consumes: Task 7 (`TreeCreate`, `TreeEdit`, `TreePropose`, `TreeRemove`), Task 9 (`TreeApprove`), Task 10 (`TreeApply`).
- Produces: `func (h *handler) treeMoved(w http.ResponseWriter, r *http.Request, proj jam.Project, rq books.TreeRequest, err error)`, which answers a `TreeBookRequest` or a `BookRequestRefusal` with the existing `refusalCode`s.

- [ ] **Step 1: Write the failing tests**
  ```go
  func TestTreeAppEditPages(t *testing.T) // POST …/requests/COV-9/edit {version: 1, pages: [goal start with one word changed]} → 200, Version 2, one change line
  func TestTreeAppEditSplitParagraph(t *testing.T) // pages with a paragraph split in two, both carrying its id → 200; the change list is one "changed" and one "added", and the second block has a fresh id
  func TestTreeAppEditConflict(t *testing.T)  // a stale version → 409 code conflict with version
  func TestTreeAppMoves(t *testing.T)         // propose, then approve as an approver (version required), then apply refused while not ready (409 conflict), then remove as an approver
  func TestMarksAppEditRefusesPages(t *testing.T) // booksEnv with BookRequests: {version, pages} → 409 "…aren't on the block model yet"
  ```

- [ ] **Step 2: Run them to verify they fail**

Run: `go test ./internal/jam/userui/ -run 'TestTreeApp|TestMarksAppEditRefusesPages' -v`
Expected: FAIL.

- [ ] **Step 3: Implement**, and regenerate the types.

- [ ] **Step 4: Run the checks**

Run: `go test ./internal/jam/userui/ && go generate ./internal/jam/userui/ && (cd web/app && npx tsc --noEmit)`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/jam/userui web/app/src/api/types.ts
git commit -m "feat(app): save a tree request from the editor's whole goal pages"
```

### Task 16: Status card and work page changes

**Files:**
- Modify: `internal/jam/userui/status.go:126-200,314-425` (`statusBooks` on trees: pages by stored label, URL `jam.BookPageRoute`, and its `reqs` map filled from `TreeRequests` through `jam.TreeRequestAsRequest`, never from the frozen marks rows; `parentRequests` reads each parent's project through `jam.ModelRequests` the same way; so `ticketRequest` and `holdingSpec` (:373-425) see the tree request's lifecycle and Check state; `statusView` fills `Changes` for a ticket that is a tree request's unit), `internal/jam/userui/work.go:193-210` (`WorkSpec.Changes`), `internal/jam/userui/apitypes.go:132,905` (`WorkSpec` and `StatusTicket` gain `Changes []tree.Change \`json:"changes"\``, never null), `internal/jam/books_tree.go` (`BookPageRoute`, moved from `userui.bookPageRoute`, which now calls it)
- Test: `internal/jam/userui/status_test.go`, `internal/jam/userui/work_test.go`

**Interfaces:**
- Consumes: Task 14's `jam.ReadTree`/`TreeSnap.Changes`.
- Produces: `func BookPageRoute(project, folder, path string) string` in package jam, a single source for userui and Task 18.

- [ ] **Step 1: Write the failing tests**
  ```go
  func TestStatusTreeTicketChanges(t *testing.T) // switched statusEnv: COV-1's own tree spec rewords a line → its StatusTicket.Changes has one line; a ticket with no spec has Changes []; Pages resolve page:help/start to the Books route
  func TestStatusMarksTicketChangesEmpty(t *testing.T) // marks statusEnv: every ticket's Changes is [] (not null)
  func TestWorkUnitAPITreeSpecChanges(t *testing.T)    // WorkUnit.Spec.Changes has the spec's lines
  func TestStatusPageLabelAfterMove(t *testing.T)      // Task 10's move: after help/start.md lands at help/guides/start.md, COV-1's page:help/start resolves to BookPageRoute(acme, "help", "guides/start.md")
  func TestStatusTreeSpecStateIsLive(t *testing.T)     // switched statusEnv whose marks rows still hold COV-1's spec as draft: the tree spec is approved and Check ready →
                                                       // the card shows the spec approved and its Check ready, and the ticket isn't held; a tree spec on a parent in another
                                                       // project (parentRequests) is read from that project's tree store too
  ```

- [ ] **Step 2: Run them to verify they fail**

Run: `go test ./internal/jam/userui/ -run 'TestStatusTreeTicketChanges|TestStatusMarksTicketChangesEmpty|TestWorkUnitAPITreeSpecChanges|TestStatusPageLabelAfterMove|TestStatusTreeSpecStateIsLive' -v`
Expected: FAIL.

- [ ] **Step 3: Implement.** Read the snapshot once per status call (`ViewTree`), and compute changes only for tickets with their own open tree request. Then regenerate the types.

- [ ] **Step 4: Run the checks**

Run: `go test ./internal/jam/userui/ && go generate ./internal/jam/userui/ && (cd web/app && npx tsc --noEmit && npx vitest run src/status src/work)`
Expected: PASS. The web fixtures that build `StatusTicket`/`WorkSpec` objects (for example `statusTicket(...)` in `src/shots/mocks.ts`) get `changes: []`.

- [ ] **Step 5: Commit**

```bash
git add internal/jam/userui internal/jam/books_tree.go web/app/src
git commit -m "feat(app): a work item's card and page list its spec's changes"
```

---

# PR 4e — publishing, chat links, docs

### Task 17: Publishing a public book's export to GitHub

Roadmap decision 9: the release must not depend on reaching Jam, which may sit on a private network that GitHub-hosted runners can't reach. So Jam pushes: it publishes a public book's export as an asset of a fixed GitHub pre-release, `manual`, in the project's first `repos:` entry, and phase 6's release downloads it from GitHub. There is no unauthenticated books route.

**Files:**
- Create: `internal/jam/books_export_public.go`, `internal/jam/github_releases.go`
- Modify: `internal/jam/identity.go:505-510` (`ProjectRepo` gains `Publish`, and its doc comment changes, below), `internal/jam/config_files.go:694-700` (`RepoFile` gains `Publish string \`yaml:"publish,omitempty"\``), `internal/jam/config_plan.go:862-875` (`resolveRepos` resolves `publish:` to a live github connection, as it does `connection:`), `internal/jam/config_export.go:259-260` (exports it), `internal/jam/books_tree_land.go` (publish after a landing that touched a public book), `internal/jam/books_tree_admin.go` (phase 3's `WithBooksAdmin` gains the publish and export routes), `internal/jam/adminclient/adminclient.go` (`PublishBook`, `BookExport`), `cmd/jam/books_tree.go` (`jam books publish`; `cmdBooks` says `expected verify|switch|put-book|publish`, and the `books` entry's `Brief` at `cmd/jam/main.go:177` names `publish`), `cmd/jam/books_verify_test.go` (`TestBooksCommand`'s usage wants), `cmd/jam/main.go` (build `GitHubReleases` and `ManualPublisher`; `BookRequests.Publish`; pass the publisher to `WithBooksAdmin`)
- Test: `internal/jam/books_export_public_test.go`, `internal/jam/github_releases_test.go`, `internal/jam/books_tree_admin_test.go`, `cmd/jam/books_tree_test.go`, `internal/jam/config_plan_test.go`

**The credential.** Uploading a release asset needs a token with `contents: write` on the repository, and on GitHub that permission also allows pushing commits and tags. Today a `repos:` entry's connection only reads (`GitHubCommits`). So publishing needs its own connection: a `repos:` entry may name `publish:`, a github connection whose token is meant only for publishing the manual, and the entry's `connection:` stays read-only. Branch protection on `main` and `release` is the backstop if the publish token leaks. `publish:` is required for publishing: with it unset, Jam never publishes and never falls back to `connection:`. A landing on a public book then logs one Warn (`<project> has no publish connection: the <book> book's export wasn't published; give its first repos: entry a publish: connection`) and says the same in the work log, and `jam books publish` is a 409 with that text. Phase 6a configures it for cove.

**Interfaces:**
- Consumes: `TreeBooks`, `TreePages`, `TreeFiles`, `Model`, `ViewTree`; `Project.Repos` (the first entry's `Repo`, `Publish` and `Connection`); `Store.GetConnection`, `CredResolver`, `tracker.Gates` (the same connection, credential and rate-limit gate as `GitHubCommits` uses, without sharing its code: PR 6h deletes `squawks_books_import.go`).
- Produces:
  ```go
  // ProjectRepo is one of a project's GitHub repositories: owner/name, the github connection whose
  // credential reads it (Connection, read-only), and optionally the github connection whose credential
  // publishes the manual pre-release (Publish: contents: write, which also allows pushing commits and
  // tags, so it is kept apart from Connection; "": the project doesn't publish, never Connection).
  type ProjectRepo struct {
      Repo       string   `json:"repo"`
      Connection ident.ID `json:"connection"`
      Publish    ident.ID `json:"publish,omitempty"`
  }
  type PublicBookExport struct {
      Book  books.TreeBook    `json:"book"`  // InternalAreas emptied
      Pages []tree.Page       `json:"pages"`
      Files map[string]string `json:"files"` // path in the book → base64
  }
  func stripTeamOnly(b books.TreeBook, pages []tree.Page, files []books.File) PublicBookExport

  // ReleaseAssets puts a file on a release of a project's repository.
  type ReleaseAssets interface {
      // PutReleaseAsset makes sure repo has a pre-release tagged tag (creating it on the default branch,
      // with a body saying Jam publishes it), and replaces its asset name with data.
      PutReleaseAsset(ctx context.Context, repo ProjectRepo, tag, name string, data []byte) error
  }
  // GitHubReleases is ReleaseAssets on GitHub's API, with the repos: entry's connection's credential, through its gate.
  type GitHubReleases struct {
      Store Store; Creds CredResolver; Gates *tracker.Gates
      API     string       // "" = https://api.github.com
      Uploads string       // "" = https://uploads.github.com
      HTTP    *http.Client // nil = a client with a 30s timeout
  }
  const ManualRelease = "manual" // the pre-release's tag
  // ManualPublisher publishes a public book's export as the asset <folder>.json of the manual pre-release.
  type ManualPublisher struct { Store Store; Trees books.TreeStore; Releases ReleaseAssets; Log *slog.Logger }
  func (m *ManualPublisher) Export(ctx context.Context, p Project, folder string) (PublicBookExport, error)  // any book on a tree project, stripped
  func (m *ManualPublisher) Publish(ctx context.Context, p Project, folder string) (asset string, err error) // public books only
  var errNotPublic = errors.New("the book isn't public")
  var errNoRepo = errors.New("the project has no repos: entry to publish to")
  var errNoPublish = errors.New("the project has no publish connection: give its first repos: entry a publish: connection")
  // BookRequests gains: Publish *ManualPublisher // nil: nothing is published
  //   POST /admin/books/{project}/books/{folder}/publish → 200 {"asset": "<owner/repo> manual <folder>.json", "pages": n};
  //        409 not on trees, not public, no repos: entry, or no publish: connection; 404 unknown project or book; 502 GitHub's refusal, its status and message
  //   GET  /admin/books/{project}/books/{folder}/export  → 200 PublicBookExport (what Publish would send; any book); 409 not on trees; 404 unknown
  func (c *Client) PublishBook(project, folder string) (asset string, pages int, err error)
  func (c *Client) BookExport(project, folder string) (jam.PublicBookExport, error)
  ```
  `stripTeamOnly` drops, in this order:
  1. pages whose front has `internal: true`, and pages whose path is under one of `b.InternalAreas`;
  2. `internal` nodes and their subtrees, and text runs carrying an `internal_phrase` mark;
  3. `link` marks whose `href` is `page:<dropped page>[#…]`, keeping the run's own text, and `title_link` nodes whose `attrs.href` names a dropped page, which go entirely: a title link has no text of its own, and the export never looks up a dropped page's title or path;
  4. containers left empty by steps 2–3, repeated up the tree: a textblock that had inline content and has none, and a block that had children and has none (a list item, a list, a blockquote, a note, a definition description and its term, a table row whose cells were all emptied, a table left with no body row). A table cell is emptied, never removed, so rows keep their shape. A node that was empty before stripping stays;
  5. the nav entries of dropped pages (an entry with children keeps them and loses its page);
  6. every file but those a kept `image` node's `src`, or a kept `link`'s relative `href`, names.

  `GitHubReleases` resolves the token only from `repo.Publish` (an empty one is `errNoPublish`, never a call with `repo.Connection`). `Publish` reads one `ViewTree` snapshot, refuses a book that isn't `public` (`errNotPublic`), a project with no `repos:` entry (`errNoRepo`), or one whose first entry has no `publish:` (`errNoPublish`, before any call to `Releases`), marshals `stripTeamOnly`'s answer, and calls `Releases.PutReleaseAsset(ctx, p.Repos[0], ManualRelease, folder+".json", data)`. `GitHubReleases.PutReleaseAsset` works in this order: `GET /repos/{repo}/releases/tags/manual`; on 404, `POST /repos/{repo}/releases` with `{tag_name: "manual", name: "Help manual (published by Jam)", prerelease: true, body}`, so `releases/latest` (which `install.sh` reads) never answers it; `DELETE` the release's existing asset of that name; `POST {Uploads}/repos/{repo}/releases/{id}/assets?name=<name>` with `Content-Type: application/json`. A connection that isn't a live github connection is an error naming the `repos:` entry; GitHub's refusals keep their status and message (a token without `contents: write` is a 403).

  After a landing (Task 10's `landTree`, once the lock is released), when the landed request changed a page or the nav of a public book, `applyDoneTree` calls `s.Publish.Publish` for each such book. A failure is logged at Warn and said in the work log (`…the <book> book's export wasn't published: <why>; an operator runs jam books publish`); the landing stands. `jam books publish --project p --folder f [--dry-run]` posts the publish route and prints `published <asset>: <n> pages`; with `--dry-run` it reads the export route instead and prints `<n> pages, <n> files; dry run, nothing published`. It exits 0 on success, 1 on a refusal, 2 on usage.

- [ ] **Step 1: Write the failing tests**
  ```go
  func TestStripTeamOnly(t *testing.T) {
      // book "help", InternalAreas ["team"], with: page a (a :::internal block, a paragraph holding only an :internal[…] phrase, a list whose only item holds only an
      // :internal[…] phrase, a link [see b](b.md) and a title link to page b, an image img/a.png, an empty table cell), page b (front internal: true, title "Secret plans"),
      // page c under "team/", file img/b.png used only by b; nav [a, b, {title: "Team", children: [c]}].
      // Pages == [a]; a has no internal node and no internal_phrase text; the link to b is the plain text "see b"; the title link is gone;
      // the paragraph and the list that held only team-only phrases are gone; the empty table cell is still there;
      // the JSON holds neither "Secret plans" nor b's id nor "b.md"; Files has img/a.png only; Book.InternalAreas is empty; Book.Nav is [a].
  }
  func TestManualPublisherPublishes(t *testing.T) // a fake ReleaseAssets records calls: Publish(acme, "help") puts tag "manual", name "help.json", the repo acme's first repos: entry,
                                                  // and data that decodes to stripTeamOnly's answer
  func TestManualPublisherRefuses(t *testing.T)   // a book that isn't public → errNotPublic, nothing put; no repos: entry → errNoRepo; an entry without publish: → errNoPublish, nothing put; a marks project → errNotTree; an unknown book → books.ErrNotFound
  func TestTreeLandPublishesPublicBook(t *testing.T) // newTreeFixture with help public and a fake ReleaseAssets: a request on help lands → one put of help.json;
                                                     // a request on a non-public book lands → none; a request on help lands while the repos: entry has no publish: → no put,
                                                     // exactly one Warn record naming "no publish connection" for that landing, and the work log says so; a failing put → the landing stands and the work log says "jam books publish"
  // github_releases_test.go: an httptest server as GitHub's API and uploads host, a live github connection and a credential in the Store
  func TestGitHubReleasesCreatesThePreRelease(t *testing.T) // tags/manual 404 → POST /releases with tag_name manual and prerelease true, then the upload with the token and Content-Type application/json
  func TestGitHubReleasesReplacesTheAsset(t *testing.T)    // an existing release holding help.json → DELETE that asset, then upload; no POST /releases
  func TestGitHubReleasesRefusals(t *testing.T)            // a 403 from the upload → an error carrying 403 and GitHub's message; a connection that isn't github → an error naming the repos: entry
  func TestGitHubReleasesUsesThePublishConnection(t *testing.T) // an entry with publish: sends the publish credential's token, never the read one; an entry without
                                                                // publish: → errNoPublish and no request reaches the fake GitHub
  // config_plan_test.go
  func TestPlanProjectRepoPublish(t *testing.T) // repos: [{repo, connection: gh-read, publish: gh-release}] stores Publish = gh-release's id and exports it back;
                                                // a publish: naming no live github connection is refused like a bad connection:
  // books_tree_admin_test.go
  func TestAdminPublishBook(t *testing.T)  // operator POST …/books/help/publish → 200 with the asset; a non-public book → 409; GitHub's 403 → 502 with its message; no operator credentials → 401
  func TestAdminBookExport(t *testing.T)   // operator GET …/books/architecture/export (not public) → 200, stripped; no credentials → 401
  // cmd/jam/books_tree_test.go
  func TestBooksPublishCommand(t *testing.T) // exit 0 and "published"; --dry-run → "dry run, nothing published" and no publish request; a 409 → exit 1; no --folder → 2
  ```

- [ ] **Step 2: Run them to verify they fail**

Run: `go test ./internal/jam/ ./cmd/jam/ -run 'TestStripTeamOnly|TestManualPublisher|TestTreeLandPublishes|TestGitHubReleases|TestAdminPublishBook|TestAdminBookExport|TestBooksPublishCommand|TestBooksCommand' -v`
Expected: FAIL.

- [ ] **Step 3: Implement**, and wire it in `main.go`: `ghReleases := &jam.GitHubReleases{Store: st, Creds: creds, Gates: trackerGates}`, `publisher := &jam.ManualPublisher{Store: st, Trees: bookStore, Releases: ghReleases, Log: log}`, `bookRequests.Publish = publisher`, and `jam.WithBooksAdmin(st, booksSwitch, bookSettings, publisher)`.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/jam/ ./cmd/jam/ -run 'Strip|ManualPublisher|TreeLand|GitHubReleases|AdminPublish|AdminBook|BooksPublish|BooksCommand' -v && go build ./cmd/jam/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/jam/identity.go internal/jam/config_files.go internal/jam/config_plan.go internal/jam/config_export.go internal/jam/config_plan_test.go internal/jam/books_export_public.go internal/jam/books_export_public_test.go internal/jam/github_releases.go internal/jam/github_releases_test.go internal/jam/books_tree_land.go internal/jam/books_tree_admin.go internal/jam/books_tree_admin_test.go internal/jam/adminclient/adminclient.go cmd/jam/books_tree.go cmd/jam/books_tree_test.go cmd/jam/books_verify_test.go cmd/jam/main.go
git commit -m "feat(books): publish a public book's export, team-only content removed, as a GitHub release asset"
```

### Task 18: Chat page links to the Books view

**Files:**
- Modify: `internal/jam/links/links.go:58-100` (`Map` gains `Pages func(path string) (url string, ok bool)`; `Kinds` offers `KindPage` when `Pages != nil` or `DocsSite != ""`), `internal/jam/links/resolve.go:434` (`page` uses `m.Pages` first), `internal/jam/links_duty.go:73-110` (`LinkMap` sets `m.Pages` on a tree project), `internal/jam/intercom_books.go` (`(*Intercom).SetBooks(trees books.TreeReader)`), `cmd/jam/main.go` (`ic.SetBooks(bookStore)`)
- Test: `internal/jam/links/links_test.go`, `internal/jam/links_duty_test.go`

**Interfaces:**
- Consumes: Task 16's `BookPageRoute`.
- Produces: `func (ic *Intercom) bookPageLinks(project Project) func(path string) (string, bool)`. It resolves `"<folder>/<path>.md"`, or a path within a book (`"usage/jam/books.md"`), that names exactly one page across the project's books, to `BookPageRoute(project.Name, folder, path)`. A path in two books, or in none, stays plain.

- [ ] **Step 1: Write the failing tests**
  ```go
  func TestPageThroughPagesFunc(t *testing.T) // links: Map{Pages: func(p) → "/app/user/p/acme/books/help/start", p == "start.md"}: "see start.md" links there; the DocsSite fake isn't hit
  func TestLinkMapTreePages(t *testing.T)     // a switched project: LinkMap(inst).Pages("help/start.md") == ("/app/user/p/acme/books/help/start", true); a path in two books → false; a marks project → Pages nil;
                                              // after Task 10's move lands, Pages("help/guides/start.md") finds the page and Pages("help/start.md") is false
  ```

- [ ] **Step 2: Run them to verify they fail**

Run: `go test ./internal/jam/links/ ./internal/jam/ -run 'TestPageThroughPagesFunc|TestLinkMapTreePages' -v`
Expected: FAIL.

- [ ] **Step 3: Implement.**

- [ ] **Step 4: Run the tests to verify they pass**

Run: `go test ./internal/jam/links/ ./internal/jam/ -run 'Link|Page' -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/jam/links internal/jam/links_duty.go internal/jam/links_duty_test.go internal/jam/intercom_books.go cmd/jam/main.go
git commit -m "feat(links): link a switched project's book pages to the Books view"
```

### Task 19: The docs request

**Files:**
- Modify (through Jam, then `book_export`): pages under `metafore/books/architecture/usage/jam/`

- [ ] **Step 1: Write the request.** With `spec_edit` on this phase's work item (marks-model tools, since cove isn't switched yet), change each owner page in the section that owns the subject:
  - `books.md` ("The reading tools", "The books API"): on the block model, `book_pages` lists each page's `id`. `book_read` takes a path or a page id, `ids: true` adds `{#n…}` tags, and `specs` shows changes as marks. `request_read`/`spec_read` answer `changes`, `pages` and `edits`. New: `TreeBooksView` and `GET …/books/pages/{pageID}?v=`. New too: publishing (a public book's export, with what it strips, uploaded as the asset `<folder>.json` of the `manual` pre-release in the project's first `repos:` entry on every landing on the book, and by `jam books publish`; the entry's `publish:` connection, required for publishing (unset: nothing is published, with a warning on each landing), kept apart from its read-only `connection:` because `contents: write` also allows pushing commits and tags, with branch protection on `main` and `release` as the backstop; the admin publish and export routes; no unauthenticated books route), and `book_put` and `POST /squawks/books/book`, by which a writer session adds or changes a book on a project already on the block model, a field left out keeping its value; `public` and `internalAreas` are an operator's (`jam books put-book --public --internal-areas …`). Add them next to phase 3's operator path in "The block model".
  - `books-lifecycle.md` ("Editing a request", "The states", "Applying", "Who may do what"): the edit table, the conveniences, page Markdown with id tags (untagged means new, a missing tag means deleted, an unknown tag is refused), and the rule that a save recomputes the list against the base. It also covers stale edits and how to settle them (`drop`, or resending the page), that a building request takes only `drop`, landing on unit done only when Check is ready, the rebase of other requests, the nav (a `nav` edit sets a book's whole nav at landing, `{op: drop, book}` removes it, and a new page joins the end of the nav without one), a standing request staying open after it lands, approving a done unit's spec landing it, that a landing on a public book publishes its export, and that only an operator sets `public` and `internalAreas`.
  - `books-edits.md` (phase 2's owner page for edits and Check over trees; "The edits", "Check over trees"): the `nav` op as phase 4 handles it (its `Base` is `books.NavHash`, a `nav` change line, nav conflicts and stale navs), and that a direct edit may leave `Base` empty for Jam to fill.
  - `books-requests.md` ("A request's Check state", "Check in Go"): Check over trees, with findings by page and node id and `Stale.Node`, pointing at `books-edits.md` for the codes. A dead link blocks approval as well as landing.
  - `specs.md` ("The spec tools", "The approval gate"): the spec tools on trees, Check errors and dead links blocking approval and the move to building, and the implementer's brief in the ticket session's prompt.
  - `status-page.md` ("Board", the card): a ticket's card carries its spec's `changes`.
  - `books-view.md` ("The books API" pointer only): the tree shapes the view reads; the rendering itself is phase 5's.
  - `books-copy.md`: copies and `book_export`/`book_import` don't apply to a project on the block model.
  - `help/projects/change-a-book.md`: no change in this phase (nothing a person sees changes until phase 5).
- [ ] **Step 2: Check it.** `spec_read(<item>)` has no `error` findings; `book_read(<page>, specs: [<item>])` reads right for each page.
- [ ] **Step 3: Propose it** (`spec_propose`), and have it approved.
- [ ] **Step 4: Export it** with `book_export {dir: "/home/agent/workspace/cove", request: <item>}` (the request's id is the work item's key) into the PR branch, and commit what it wrote.

```bash
git add metafore/
git commit -m "docs(books): the server on trees (request <item>)"
```

---

## Shared Contract additions

Phase 4 adds these names; later phases may rely on them.

- **Go, package `jam`:** `BooksModel`, `ModelRequests`, `TreeRequestAsRequest`, `TreeOp` (with `node` and `book`), `TreeEditBody`, `TreeRequestRead`, `TreePageText`, `PublicBookExport`, `ManualPublisher`, `ManualRelease`, `ReleaseAssets`, `GitHubReleases`, `BookPageRoute`, `ReadTree`/`TreeSnap` (`Order`, `AllOpen`, `Edits`, `Base`, `Goal`, `BaseNav`, `Changes`, `FindPage`, `PagePath`), `TreeRequestMoves`. Methods on `BookRequests`: `TreeCreate`, `TreeEdit`, `TreePropose`, `TreeApprove`, `TreeApply`, `TreeRemove`, `TreeSpec`, `TreeSpecEdit`, `TreeSpecPropose`, `TreeSpecRemove`, `SpecBrief`. The model names (`books.ModelMarks`/`ModelTree`), the findings mapping (`books.FindingsFromProblems`, `books.StatusFromState`), the 409 text (`errNotTreeText`) and book settings (`BookSettings`, `BookPut`) are phase 3's and aren't redeclared. `BooksBook` is this phase's (Task 12). Fields: `BookRequests.Trees`, `BookRequests.Publish`, `BookReader.Trees`, `BooksMap.Trees`, `RequestBuilds.Trees`. `BookRequestEdit` becomes `{version, ops []TreeOp, edits, pages}`. `BookPageRef.ID`.
- **Go, other packages:** `books.MapFindings` and `books.LabelledPage` (`books.NavHash` is phase 3's); `tree.FillBase`; `dispatcher.SpecBriefer` and `(*Units).SetBriefs`; `links.Map.Pages`; `(*Intercom).SetBooks`; `userui.Deps.Trees`.
- **Wire:** `POST /squawks/books/book` and the MCP tool `book_put` (Task 12, with decision 8's rules; `IntercomTools` gains `book_put`); the admin routes `POST /admin/books/{project}/books/{folder}/publish` and `GET …/export`, and `jam books publish` (Task 17); the `manual` pre-release's `<folder>.json` asset; `book_read`'s `ids` and page-id form; `edits` on `spec_edit`/`request_edit`, including `{op: nav, book, nav}`; `{op: drop, node}` and `{op: drop, book}`; `{op: move-page, page, path}`; a change line of kind `nav`. `book_read`'s tree answer is `{page, id, label, title, text, applied?}`.
- **App JSON:** `BooksView.model` (`"marks"`); `TreeBooksView{model, project, books: []TreeBook, pages: []TreePageEntry, requests: []TreeRequestEntry{id, title, lifecycle, state, changes}}`; `TreeBook{folder, name, title, label, nav, internalAreas, public}`; `TreeNavEntry{page?, url?, title?, children?}`; `TreeBookPage{page, overlay?, requests}` (phase 5 adds `goal?`, `base?`); `TreeBookRequest{id, unit, title, changelog, after, lifecycle, version, base, state?, findings, moves, changes, edits}`; `BookFinding.page/node`; `BookEditOp.node`; `BookRequestEdit.edits/pages`; `StatusTicket.changes`; `WorkSpec.changes`.
- **TS:** `web/app/src/api/tree.ts` with `TreeNode`, `TreeMark`, `TreeField`, `TreePage`, `TreeEdit`, `TreeChange`. Phase 5 extends this file rather than redeclaring the types.

## Contract notes

1. **One store, both interfaces: resolved.** Phase 3's `Mem` and `PgBookStore` implement both; `Model` answers `ErrNotFound` with no book set (read as marks) and `CreateBookSet` makes a tree set (phase 3's contract suite).
2. **The map stays on the book set's row: resolved.** Phase 3 keeps `Reader.Map`/`SetMap` working after `SwitchToTree` (its suite's `switch` row), so Check and `map_read`/`map_edit` use them on both models.
3. **Id tags are phase 1's.** Decision 9 and the find conveniences rely on phase 1's `FromMarkdown` reading `{#n…}` tags in the forms of its tag table (trailing on text blocks and cells, leading after a list marker, `> `, `: `, `[^1]: ` and in a row's first cell, a directive's attribute, a code block's info string, and a `<!-- {#n…} -->` line before lists, tables and the like) and allocating fresh ids only for untagged blocks. A malformed or misplaced tag is literal text, and a reused id is a `duplicate-id` error with a fresh id. Phase 4 matches tags with `tree.IDPattern` and refuses (422) a convenience whose result holds new tag-shaped text or a `duplicate-id`.
4. **`tree.Rebase`'s answer: resolved** by phase 2 Task 5: it returns every edit that still has an effect (clean ones rebased, stale ones unchanged, each with one `stale` Problem whose `Request` the caller sets) and drops edits the new base already has, so storing its answer never loses an edit.
5. **Nav edits: resolved** as roadmap decision 16: phase 3's op `nav` and `books.NavHash`; phase 4 takes nav edits out with `splitNav`, adds the `nav` change line and `navProblems`, and stores the nav with `PutBook` after `ApplyTree`; phase 5 renders a `nav` change as a plain line.
6. **`TreeBooksView.books`: resolved.** A userui mirror `TreeBook` (`internalAreas` and `nav` never null) with `TreeNavEntry.url`, which phase 5 renders as an external link; `requests[].state` is the Check state and `lifecycle` is added (roadmap Wire).
7. **`GET …/books/pages/{pageID}`'s `page`** is the as-is page. For a page that only the requested version has, it is that version's page, since the contract makes `page` non-optional.
8. **`status.Request.DeadLinks` is `[]string`,** while `tree.State.DeadLinks` is `[]Problem`. Phase 3's `books.StatusFromState` stores each problem's `Message`; the node ids stay in the findings. Dead links also block approval (Task 9), though phase 2 files them at `decision`.
9. **Direct edits' `Base`.** An agent's edit may leave `Base` empty, in which case `tree.FillBase` sets it per op against the current goal, exactly as phase 2's "Each edit's `Base`" table says (`hashRuns(Was)` for text, the old values of the keys for attrs, `Hash(node)` for delete, `hashText(old value)` for front, `PageHash` for remove-page, `""` for the rest); a nav edit's empty `Base` becomes `NavHash` of its base nav. A given `Base` that doesn't match is a 409 naming the node. After the direct edits apply, the stored list is rebuilt with `tree.Diff(w.Base, w.Goal)` anyway, so every stored edit carries phase 2's `Base`. `FillBase` lives in `tree` because `hashRuns` and the rest are unexported there.
10. **`request_read` on a tree project** answers `TreeRequestRead`. It carries the contract's `changes` but not `request_yml`/`files`, which have no meaning on trees; `pages` and `edits` take their place.
11. **Book create and settings: phase 3's operator path, phase 4's session path** (roadmap decision 11): phase 3 ships `BookSettings.Put`, `BookPut` and the admin route with `jam books put-book`. Phase 4 adds `BooksBook` (`POST /squawks/books/book`) and `book_put` in PR 4c, after the tree routes are wired, with decision 8's rules (Task 12). Phase 6's "phase 3's book settings path" (`jam books put-book --public`) is the operator path the rules leave open.
13. **Publishing, not serving: resolved** (roadmap decision 9). Phase 6's release can't count on reaching Jam from a GitHub-hosted runner, so Jam uploads each public book's export to the `manual` pre-release (Task 17) and phase 6 downloads it with `gh release download`. No books route answers without sign-in; operators read the export through the admin API.
12. **A standing request stays open when it lands: resolved.** Phase 3's `ApplyTree` leaves a `Standing` request's state alone (its contract suite pins it); Task 10 then clears its edits with `UpdateTreeRequest`.
