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

