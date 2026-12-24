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

