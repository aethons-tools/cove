# Books as a block tree — roadmap and shared contract

> **For agentic workers:** this is the roadmap. Each phase has its own plan, linked below; implement a phase from its plan with superpowers:subagent-driven-development or superpowers:executing-plans. Every phase plan's tasks implicitly include this document's Global Constraints and Shared Contract.

**Goal:** Jam stores each book page as a tree of nodes with stable ids, and a request (a work item's spec) as a list of edits to those trees, so the change list, the highlighting, and the implementer's briefing all come straight from the data; the git copy of the books goes away.

**Spec:** `docs/superpowers/specs/2026-12-23-books-block-model-design.md`. Read it first: this roadmap only adds the decisions a builder needs on top of it.

**Tech stack:** Go (the `jam` service, Postgres via pgx, hermetic tests with `books.Mem`), React 19 + Vite + Vitest (`web/app`), ProseMirror (new; `prosemirror-model`, `prosemirror-state`, `prosemirror-view`, `prosemirror-transform`, plus `prosemirror-tables`, `prosemirror-schema-list`, `prosemirror-commands`, `prosemirror-keymap` and `prosemirror-history`; npm is reachable from the studio).

## Phases

Each phase is one or more pull requests, merged in order. Phases 1–4 add the new model next to the old one, behind the per-project switch; nothing user-visible changes until phase 6 flips cove.

| Phase | Plan | Delivers |
| --- | --- | --- |
| 1 | `2026-12-24-books-block-model-p1-tree.md` | `internal/books/tree`: the node model, ids, Markdown → tree (from the `anchors` parser), tree → Markdown, round-trip over cove's books snapshot |
| 2 | `2026-12-24-books-block-model-p2-edits.md` | In `internal/books/tree`: diff trees by id into edits (word-level inside text), apply and rebase edits, the marked goal tree, the change list, Check over trees |
| 3 | `2026-12-24-books-block-model-p3-store.md` | The tree store: Postgres tables, `books.TreeStore` with Mem and Pg and a contract suite, book create and settings for operators, the one-time conversion of a project (pages and open requests), the per-project switch |
| 4 | `2026-12-24-books-block-model-p4-server.md` | On a switched project: the squawk and app routes and the MCP tools over trees, edits, approval and building gated on Check, landing on unit done, `book_put` for writers, the implementer's brief, publishing a public book's export as a GitHub release asset, chat links to the Books view |
| 5 | `2026-12-24-books-block-model-p5-web.md` | The Books view on trees: the ProseMirror schema, the read-only renderer with marks, the editor, the change list in the request panel, the status card and the work page, pointing by node id, `/app/manual/` rendered from the embedded help export |
| 6 | `2026-12-24-books-block-model-p6-cutover.md` | Switch cove, build the manual at release from the help export Jam publishes on GitHub, switch every remaining project when Jam starts, then remove the git copy, `book_export`/`book_import`, manifest following, protophor, the team site, Vale and the docs audit, MDXEditor, and the marks engine |

## Decisions made while planning

These are additions to the spec, made from the codebase recon. Each is the planner's call unless marked otherwise.

1. **The code is on the marks model today, not anchors and slots.** Pages hold `:::mf-ins{req=…}` / `:mf-del[…]{req=…}` marks and requests are `anchors.MarkRequest`; protophor's format survives only as `Convert` input. The conversion (phase 3) reads the marks model: as-is pages via `anchors.StripMarks`, a request's goal via `anchors.OverlayMarks`.
2. **Node JSON is ProseMirror's JSON.** A node is `{type, attrs, content, text, marks}`; every block node has `attrs.id`; text nodes have no id (inline content belongs to its block). The Go types in the Shared Contract marshal to exactly this, so the web editor loads and saves the stored JSON with `Node.fromJSON` / `toJSON` and no mapping layer.
3. **Node ids** are `n` + a base-36 counter, unique per project and never reused, allocated from a per-project counter on the `book_sets` row (which is already the write lock). **Page ids** are `p` + the same counter's next value. Ids are stable across edits, moves and renames.
4. **Page labels are stored, not derived.** The conversion freezes each page's label (today's `books.PageLabel`: the book's label plus the front-matter `id:` or the path without `.md`) into `Page.Label`. Renaming a page keeps its label, so tickets' `page:<label>` labels and map district globs keep working. A new page's label is derived once at creation.
5. **Front matter is an ordered list of raw-YAML fields.** `Page.Front` keeps every key in order, each value as raw YAML text (as `anchors/front.go` does), so nothing is lost. `internal` and `normative` are read from it, not separate fields.
6. **Node types.** Block: `doc`, `heading` (level), `paragraph`, `blockquote`, `bullet_list`, `ordered_list` (start), `list_item` (checked: null|true|false, for task items), `table`, `table_row`, `table_header`, `table_cell` (align), `code_block` (language), `diagram` (mermaid source, alt: the fence's `alt="…"`, default `""`), `image` (src file path, alt, title), `note` (container `:::note`), `internal` (container `:::internal`), `definition_list`, `definition_term`, `definition_description`, `horizontal_rule`, `html_block` (raw), `footnote_definition` (label). Inline marks: `em`, `strong`, `code`, `strike`, `link` (href: `page:<page id>[#<node id>]` for a book link, else the URL), `internal_phrase` (`:internal[…]`), `directive` (name, attrs: other text directives such as `:c[…]`); inline nodes: `text`, `hard_break`, `footnote_ref` (label), `inline_html` (raw, for `<name>`-style placeholders), `title_link` (href, title, fragment: a link written with no text, `[](x.md)`, shown with the target page's title). A standalone image paragraph becomes an `image` block. Lists carry `tight`, `link` and `title_link` carry `fragment` (a `#fragment` that matches no heading), table cells hold inline content only, and `code_block` and `diagram` hold their source as a text child. Phase 1's "The schema" tables are the exact schema (content expressions, attrs and defaults; every attr is written, defaults included); phase 5's ProseMirror schema copies them.
7. **Links target ids.** The conversion maps `x.md` to `page:<page id>`, and `x.md#slug` / `#slug` to the heading node whose slug (GitHub-slugger rules, as `rehype-slug` makes them) matches; a fragment that matches nothing keeps the page link, with the fragment in `attrs.fragment`, and is reported as an info-level `link-fragment` problem. Rendering to Markdown turns ids back into relative paths and slugs.
8. **A whole page an agent sends as Markdown** must carry each existing block's id tag, `{#n12}`, as phase 1's "The Markdown form, with id tags" table places it: at the **end** of a text block's text (headings, paragraphs, definition terms, table cells, an image's line), at the start of a container right after its marker (`* {#n12} …`, `> {#n7} …`, `: {#n15} …`, `[^1]: {#n17} …`), leading the first cell for a table row (`| {#n23} Blocked {#n24} | …`), as the directive's id for `:::note{#n9}`, as the info string's last word for a code block, and as a `<!-- {#n9} -->` line before a list, table, definition list, rule or HTML block. A block without an id is an insert; an id that's missing is a delete; a malformed tag is literal text; a reused id is a `duplicate-id` error. Saving never matches by content; only the conversion does.
9. **The help manual.** `/app/manual/` keeps working in every installation, behind sign-in as today. Its content is a public book's export: **tree JSON with team-only content removed** (internal pages, `internal` blocks, `internal_phrase` text, `internal_areas`, and links and `title_link`s to dropped pages, a link becoming its own text and a `title_link` going; containers left empty are pruned). **Jam publishes it; nothing in CI reaches Jam** (phase 4 Task 17): whenever a request lands on a public book, and on demand (`jam books publish`), Jam commits the export as `<folder>.json` (`help.json` for cove's help book) to the root of the branch `books-export` in the project's first `repos:` entry (fast-forward, history kept, no commit for an unchanged export, other books' files left alone; a branch because the repository's releases are immutable and can't take new assets), through that entry's `publish:` connection, which publishing requires (unset, Jam publishes nothing and warns on each landing; it never falls back to the read connection) (a dedicated github connection: `contents: write` also allows pushing commits and tags anywhere in the repository, so the entry's read `connection:` stays read-only, and branch protection on `main` and `release` is the backstop; a ruleset covering all branches needs a bypass for `books-export`). `release.yml` and `scripts/manual.sh` read it with `gh api -H "Accept: application/vnd.github.raw" "repos/$MANUAL_REPO/contents/help.json?ref=books-export"` and the workflow's `GITHUB_TOKEN` (phase 6), and embed it verbatim as `internal/jam/uiassets/manual/book.json` (`uiassets.ManualBook`, served at `/app/manual/book.json`); each release also carries the same bytes as its own `help.json` asset. The web app renders `/app/manual/` with the same renderer as the Books view, read-only. This replaces protophor's HTML bookbuild, which goes. Publishing a book is safe because the export holds only what every binary already ships (public books, team-only content removed); Jam serves no unauthenticated books route. `public` and `internalAreas` are operators' settings (phase 3's admin route `PUT /admin/books/{project}/books/{folder}` or `jam books put-book --public`); a session's `book_put` can't change either (phase 4 decision 8). There is no app route for book settings in phases 3–6. Snapshot builds (PRs, main) that can't read the file embed an empty manual, as `APP_OPTIONAL` does today; the release cut must read it.
10. **Landing** happens only on unit done (the existing `WatchUnits` → `applyDone` path), and only for a request whose Check state is ready. The move to building is gated on Check errors too (`RequestBuilds.build` today checks nothing). Approval and building also refuse while the request's Check state has dead links, although phase 2 files `dead-link` at `decision` level. A standing request (`TreeRequest.Standing`) stays open when it lands: its pages are stored and the revision bumps, but its state is left alone, and phase 4 then clears its edits. Only a converted request can be standing: phase 3's conversion copies `standing` from each marks request.yml, and no tree write (create, ops, `fields`) sets it.
11. **Book creation.** `book_import` was the only way to create a project's books. Phase 3 adds a book-set create and book create/settings path for operators (store methods `CreateBookSet`/`PutBook`; `BookSettings`/`BookPut`; the admin routes `PUT /admin/books/{project}/books/{folder}` and `POST /admin/books/{project}/switch`, with `jam books put-book` and `jam books switch`), so a new project can start books without git. Phase 3 gives sessions no way to create books, because `BookSettings.Put` puts a project with no books on the block model. Phase 4 adds the writers' path, `POST /squawks/books/book` (`BooksBook`) and the MCP tool `book_put`, in PR 4c after the tree routes are wired, with its rules: it works only on a project already on the block model, a session can't change `public` or `internalAreas`, and a field it leaves out keeps its stored value (phase 4 decision 8, Task 12). Phase 3's `BookPut` and `jam books put-book` keep stored values for absent fields too. There is no other settings route or tool. The switch is phase 3's `(*jam.BooksSwitch).Switch(ctx, project, apply bool)`: a dry run unless `--apply` is given.
12. **Implementer brief.** The ticket session's prompt (`internal/dispatcher/units.go` `raiseClaimed`) gets the spec's change list and the `book_read` call that shows the marked pages, when the unit or a parent has a spec.
13. **Chat page links** (`internal/jam/links/resolve.go` `(*message).page`, via `Project.DocsSite`) resolve against the project's Books view (`/app/user/p/<project>/books/<folder>/<path>`) instead of a site index, once a project is switched.
14. **Postgres tests can't run in the studio** (Docker Hub is blocked). The Pg store is written to pass `bookstest`'s contract suite in CI (`store-integration.yml`); everything else stays hermetic on `books.Mem`.
15. **The cove books snapshot.** Phase 1 copies `internal/books/anchors/testdata/cove-metafore.tar.gz` to `internal/books/tree/testdata/cove-metafore.tar.gz`. Every new test over cove's books (phases 1–3) reads the tree copy, so phase 6 can delete `anchors`' copy with the anchors tests that read it, without touching the tree tests.
16. **Nav is a request edit.** A book's nav changes through op `nav` (phase 3: `Edit.Book` names the book, `Edit.Nav` is the whole new nav, `Base` is `books.NavHash` of the old nav). Phase 2's functions don't know the op; phase 4 takes nav edits out before calling them, reports a change line of kind `nav` (its `page` is `""`), checks nav conflicts and stale navs, and at landing stores the nav with `PutBook` **after** `ApplyTree` (a nav naming a page the landing adds is refused before it). A request's new pages join the end of the nav even without a nav edit.
17. **Soft line breaks** stay as `"\n"` inside text nodes. Phase 2's word diff treats them as whitespace; phase 5 shows them as spaces, never as line breaks.

## Global Constraints

- Every change is test-first and hermetic: `books.Mem` for store users, `httptest` for routes, MSW for the web. Postgres-only tests carry `//go:build integration`.
- Migrations: next number is `0043`; plain SQL, embedded, one transaction, header comment naming the owner doc; no down migrations.
- Nothing in phases 1–5 changes behaviour for a project that isn't switched. The switch is per project (`book_sets.model = 'tree'`), and every new route refuses (409, "this project's books aren't on the block model yet") on an unswitched project, and vice versa.
- New Go code follows the house style: plain English doc comments citing the owner doc by section; plain `testing` table tests, no testify.
- The web editor library loads lazily (the initial-JS budget in `web/app/scripts/size-budget.mjs` is 350 KB gzipped).
- Generated TS types: `internal/jam/userui/apitypes.go` → `web/app/src/api/types.ts` via `go generate ./internal/jam/userui/`; `scripts/app-types-check.sh` fails the gate when stale.
- Docs: the architecture book is Jam data; the owner pages (`books.md`, `books-tree.md` (new in phase 1: the node model and the Markdown form), `books-edits.md` (new in phase 2: edits, the change list and Check over trees; `books-requests.md` is over its size budget), `books-lifecycle.md`, `books-requests.md`, `books-view.md`, `specs.md`, `books-copy.md`, `status-page.md`, `help/projects/change-a-book.md`) are updated through one Jam request on each phase's work item, written across the phase's PRs and proposed and exported with `book_export` once, in the phase's last PR, while that still exists (phases 1–5; a request applied by a build PR's merge can't be edited again); through the tree tools afterwards.
- Commits end with `Co-Authored-By: Claude Opus 5.5 (1M context) <noreply@anthropic.com>`; PR bodies end with `🤖 Generated with [Claude Code](https://claude.com/claude-code)`.

## Shared Contract

The names below are fixed across phases. A phase may add to them, but not rename them.

### Go: `internal/books/tree` (phases 1–2)

```go
// Node is a ProseMirror JSON node.
type Node struct {
	Type    string         `json:"type"`
	Attrs   map[string]any `json:"attrs,omitempty"` // a block's "id" is here
	Content []*Node        `json:"content,omitempty"`
	Text    string         `json:"text,omitempty"`  // text nodes only
	Marks   []Mark         `json:"marks,omitempty"` // text nodes only
}
type Mark struct {
	Type  string         `json:"type"`
	Attrs map[string]any `json:"attrs,omitempty"`
}
func (n *Node) ID() string

// Field is a front-matter key and its value as raw YAML.
type Field struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Page is a book page.
type Page struct {
	ID    string  `json:"id"`    // "p…"
	Book  string  `json:"book"`  // the book's folder
	Path  string  `json:"path"`  // under the book, e.g. "usage/jam/books.md"; display and URLs only
	Label string  `json:"label"` // frozen at creation
	Title string  `json:"title"` // the level-1 heading's text
	Front []Field `json:"front,omitempty"`
	Doc   *Node   `json:"doc"`   // type "doc"
}

// IDs allocates node and page ids from a project's counter.
type IDs interface{ Next() string } // "n1a"; pages use "p" + Next()[1:]

// Problem is something a conversion or check reports.
type Problem struct {
	Level   string `json:"level"` // error | decision | info
	Code    string `json:"code"`
	Page    string `json:"page,omitempty"` // page id
	Node    string `json:"node,omitempty"` // node id
	Request string `json:"request,omitempty"`
	Field   string `json:"field,omitempty"` // a front edit's field (phase 2)
	Message string `json:"message"`
}
type Pages map[string]*Page // by page id (phase 1)

// Phase 1
func FromMarkdown(book, path, src string, ids IDs, links LinkResolver) (*Page, []Problem)
type LinkResolver interface {
	Page(book, path string) (pageID string, ok bool)        // a relative .md target, resolved from the linking page
	Heading(pageID, slug string) (nodeID string, ok bool)
}
func ToMarkdown(p *Page, o MarkdownOptions) string
type MarkdownOptions struct {
	IDs   bool                                        // write {#n12} id tags (decision 8)
	Links func(pageID, nodeID string) (string, bool)  // a page link's relative path and slug
	Marks *Overlay                                    // phase 2 adds this field: render a marked goal tree's changes as text marks
}
func Slug(text string, seen map[string]int) string    // GitHub-slugger rules
// Also phase 1 (its plan has the signatures): Counter (the in-memory IDs), Node.Attr/AttrString/AttrInt,
// Page.Internal/Normative, NewNode, Text, SortMarks, Validate, HeadingText, HeadingSlugs, ResolveLinks,
// PagesResolver, RelativeLinks, IDPattern, NormalizeMarkdown, RoundTrip, the Type*/Mark* name constants,
// and anchors.ParseSyntax. FromMarkdown always reads id tags; links may be nil, with ResolveLinks as a second pass.

// Phase 2
type Edit struct {
	Op      string         `json:"op"`              // insert | delete | move | text | attrs | add-page | remove-page | move-page | front | add-file | nav (phase 3)
	Page    string         `json:"page,omitempty"`  // page id
	Book    string         `json:"book,omitempty"`  // add-page, move-page: the page's book folder; nav: the book
	Node    string         `json:"node,omitempty"`
	Parent  string         `json:"parent,omitempty"`
	After   string         `json:"after,omitempty"` // sibling id; "" = first
	Content *Node          `json:"content,omitempty"` // insert: the subtree; add-page: the doc
	Was     []*Node        `json:"was,omitempty"`   // text: the inline content before
	Now     []*Node        `json:"now,omitempty"`   // text: the inline content after
	Attrs   map[string]any `json:"attrs,omitempty"`
	Base    string         `json:"base,omitempty"`  // hash of what the edit was written against
	Path    string         `json:"path,omitempty"`  // add-page, move-page, add-file
	Label   string         `json:"label,omitempty"` // add-page
	Field   string         `json:"field,omitempty"` // front
	Value   *string        `json:"value,omitempty"` // front: raw YAML, nil deletes
	Data    string         `json:"data,omitempty"`  // add-file: base64
	Nav     []NavEntry     `json:"nav,omitempty"`   // nav (phase 3): the book's whole new nav; Base = books.NavHash(old nav)
} // phase 2's Edit has every field but Nav; phase 3 adds Nav with NavEntry, as phase 2 adds MarkdownOptions.Marks
type NavEntry struct { // phase 3; books.NavEntry is an alias
	Page     string     `json:"page,omitempty"`
	URL      string     `json:"url,omitempty"` // an entry linking outside the books
	Title    string     `json:"title,omitempty"`
	Children []NavEntry `json:"children,omitempty"`
}
func Hash(n *Node) string
func Diff(base, goal Pages) []Edit
func Apply(base Pages, edits []Edit) (Pages, []Problem)              // stale edits are decision problems and don't apply
func Rebase(edits []Edit, oldBase, newBase Pages) ([]Edit, []Problem)
type Overlay struct {                                                // the goal pages, changed nodes carrying attrs.change = "new"|"old"|"changed"|"moved" and text carrying ins/del marks, each with attrs.req
	Pages    Pages
	Problems []Problem // the stale edits MarkPages skipped
}
func MarkPages(base Pages, requests []RequestEdits) *Overlay         // requests in after order; not Mark, which is phase 1's type
type RequestEdits struct {
	ID    string
	After []string // the request's after (TreeRequest.After)
	Edits []Edit   // nav edits taken out (decision 16)
}
type Change struct {
	Page string `json:"page"`
	Node string `json:"node,omitempty"`
	Kind string `json:"kind"` // added | removed | changed | moved | new-page | removed-page | renamed-page | front | nav (phase 4; Page "")
	Line string `json:"line"` // one line, e.g. `added row "Blocked" to the table under Statuses`
}
func Changes(base Pages, edits []Edit) []Change
func Check(base Pages, requests []RequestEdits) ([]Problem, map[string]State)
type State struct {
	Ready     bool
	Conflicts []string // request ids
	Stale     []Problem
	BlockedBy []string
	NotAfter  []string
	DeadLinks []Problem
	Errors    int
}
// Also phase 2: the Op*/Attr*/Change*/MarkIns/MarkDel constants, MaxFileSize, PageHash, PlainText, Segment, WordDiff,
// AssignIDs, Goal, ValidFront; phase 4 adds FillBase. Each op's Base is phase 2's table ("Each edit's Base").
```

### Store: `internal/books` (phase 3)

```go
type TreeBook struct {
	Folder        string     `json:"folder"`
	Name          string     `json:"name"`
	Title         string     `json:"title"`
	Label         string     `json:"label"`
	Nav           []NavEntry `json:"nav"` // the book's tree of nav entries, by page id
	InternalAreas []string   `json:"internalAreas,omitempty"`
	Public        bool       `json:"public"`
}
type NavEntry = tree.NavEntry
type TreeRequest struct {
	ID, Unit, Title, Changelog string
	After    []string
	Base     int        // the as-is revision it's written against
	Edits    []tree.Edit
	State    State; Version int; Author string
	Standing bool       // the standing Fixes request: stays open when it lands (decision 10)
	Check    *status.Request; Findings []Finding
}
type TreeReader interface {
	Model(ctx context.Context, project string) (string, error) // "marks" | "tree"
	TreeBooks(ctx context.Context, project string) ([]TreeBook, error)
	TreePages(ctx context.Context, project, folder string) ([]tree.Page, error)
	TreePage(ctx context.Context, project, pageID string) (tree.Page, error)
	TreePagesAt(ctx context.Context, project string, revision int) ([]tree.Page, error) // page history, for a request's Base
	AsIsRevision(ctx context.Context, project string) (int, error)
	TreeFiles(ctx context.Context, project, folder string) ([]File, error)
	TreeRequests(ctx context.Context, project string) ([]TreeRequest, error)
	TreeRequest(ctx context.Context, project, id string) (TreeRequest, error)
	TreeSpec(ctx context.Context, project, unit string) (TreeRequest, error)
	TreeFindings(ctx context.Context, project string) ([]Finding, error)
}
type TreeStore interface {
	TreeReader
	ViewTree(ctx context.Context, project string, read func(TreeReader) error) error
	CreateBookSet(ctx context.Context, project string) error
	PutBook(ctx context.Context, project string, b TreeBook) error
	NextIDs(ctx context.Context, project string, n int) ([]string, error)
	CreateTreeRequest(ctx context.Context, project string, r TreeRequest) (TreeRequest, error)
	UpdateTreeRequest(ctx context.Context, project, id string, version int, edit func(*TreeRequest) error) (TreeRequest, error)
	SetTreeRequestState(ctx context.Context, project, id string, s State) (TreeRequest, error)
	ApplyTree(ctx context.Context, project, id string, pages []tree.Page, removed []string, files []File) (TreeRequest, error) // bumps the as-is revision; sets Applied unless Standing
	SetTreeCheck(ctx context.Context, project string, findings []Finding, states map[string]status.Request) error
	SwitchToTree(ctx context.Context, project string, books []TreeBook, pages []tree.Page, files []File, requests []TreeRequest) error
}
```

`Finding` gains `Page` and `Node` (ids) next to `File`/`Line`, and `status.Stale` gains `Node`. After phase 6 page findings use only `Page`/`Node`; map findings keep `File`/`Line` (they point into `map.yml`).

Also phase 3 (its plan has the signatures): `ModelMarks`/`ModelTree`, `ErrModel`, `ErrInvalid`, `ValidateTree`, `ParseTreeID`, `MaxTreeID`, `NavHash`, `FindingsFromProblems`, `StatusFromState` (stale problems map to `status.Stale{Page, Node, Field}`), `MarksToTree`, `TreeSet`; in `jam`, `BooksSwitch`, `TreeSwitchReport`, `BookSettings`, `BookPut`, `WithBooksAdmin` (phase 4 adds `BooksBook`). `Model` answers `ErrNotFound` with no book set, `CreateBookSet` makes a tree set, and `Reader.Map`/`SetMap` keep working on a switched project. On the switch, the conversion raises `round-trip-text` to `error`.

### Wire: routes and tools (phase 4) and TS (phase 5)

- `book_read` (on a tree project; `page` is `<folder>/<path>.md` or a page id) returns `TreePageText{page, id, label, title, text, applied?}` where `text` is `ToMarkdown` with `IDs` when `ids: true`, with `Marks` (from `MarkPages`) when `specs` is set.
- `request_edit` / `spec_edit` take `{version, ops?: []TreeOp, edits?: []tree.Edit}` in one body. `edits` are direct edits (an empty `Base` is filled by `tree.FillBase`), including `{op: "nav", book, nav}`. `ops` are the conveniences, resolved to node ids on the server: `{op: "page", page, text}` (Markdown with id tags, decision 8), today's `change` / `insert` / `delete` by `find`, `{op: "drop", node}` and `{op: "drop", book}` (settle a stale edit, or remove a nav edit), `add-page` (`path` = `<folder>/<path>.md`, `text`), `remove-page`, `move-page` (`page`, `path`), `front`, `add-file`, and `fields` (`title`, `changelog`, `after`).
- `request_read` / `spec_read` answer `TreeRequestRead{…, changes: []tree.Change, pages, edits}` (no `request_yml`/`files`).
- Book settings: phase 3's admin `PUT /admin/books/{project}/books/{folder}` (`jam books put-book`; absent fields keep their stored values), and phase 4's `POST /squawks/books/book` and `book_put` (writers, from PR 4c, on a project already on the block model; a session can't change `public` or `internalAreas`); no other route or tool.
- App JSON: `GET …/books` returns `TreeBooksView{model: "tree", project, books: []TreeBook, pages: []TreePageEntry{id, book, path, label, title}, requests: []TreeRequestEntry{id, title, lifecycle, state?, changes, added}}` (`state` is the Check state; `TreeBook` and `TreeNavEntry{page?, url?, title?, children?}` are userui mirrors with `nav` and `internalAreas` never null); `GET …/books/pages/{pageID}?v=next|goal|<id>` returns `TreeBookPage{page, overlay?, goal?, base?, requests}` (`page` is the as-is page, or the version's page for a page only the version has); `GET …/books/requests/{id}` and every write return `TreeBookRequest{id, unit, title, changelog, after, lifecycle, version, base, state?, findings, moves, changes, edits}`; `POST …/books/requests/{id}/edit` takes `BookRequestEdit{version, ops?, edits?, pages?}` in one body (`pages` are the editor's whole goal pages; the server diffs by id; the editor adds and removes pages and sets `after` through `ops`).
- `StatusTicket` gains `changes: []tree.Change` and `specUrl`; `WorkSpec` gains `changes`. `BookFinding` gains `page` and `node`.
- Publishing (phase 4 Task 17): `PublicBookExport{book: TreeBook, pages: []tree.Page, files: {path: base64}}`, team-only content removed (decision 9), is committed by `jam.ManualPublisher` as `<folder>.json` to the branch `books-export` (`jam.ExportBranch`); operators publish on demand with `POST /admin/books/{project}/books/{folder}/publish` (`jam books publish`) and read what would be published with `GET /admin/books/{project}/books/{folder}/export`. There is no unauthenticated books route. The web reads the same JSON from `/app/manual/book.json` through a userui mirror `PublicBookExport`.
- TS: `web/app/src/api/tree.ts` (phase 4) declares `TreeNode`, `TreeMark`, `TreeField`, `TreePage`, `TreeEdit`, `TreeChange`; the rest is generated into `types.ts`.

## Review Focus

Cross-phase failure modes a person would hit, with the phase whose tests pin them:

1. A page converted and rendered back loses content (a definition list, a footnote, a `:c[…]` directive, a `<name>` placeholder, a task item): phase 1's round trip over `internal/books/tree/testdata/cove-metafore.tar.gz` must reproduce every page byte-for-byte after normalisation.
2. Adding one table row, list item, or word produces exactly one small edit and one change line, never a whole-table edit: phase 2 diff tests, and phase 5's editor save test.
3. Another request lands on the same page while a request is open: edits on other nodes rebase silently; an edit on a node whose text changed under it shows as stale and blocks landing: phase 2 `Rebase` tests and phase 4's landing test.
4. A page is renamed or moved: its links, its label, its tickets and its district all keep working: phases 2–4.
5. An agent's whole-page Markdown drops an id tag by accident: the block shows as deleted plus inserted in the change list (not silently matched), and the agent sees it in `request_read`: phase 4.
