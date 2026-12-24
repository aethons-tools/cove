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

