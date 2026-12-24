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

