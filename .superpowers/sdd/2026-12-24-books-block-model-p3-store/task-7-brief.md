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

