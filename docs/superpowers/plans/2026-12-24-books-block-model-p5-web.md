# Books as a block tree, phase 5: the web app on trees — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** On a project whose books are on the block model, the Books view renders pages from tree JSON with the server's change marks, edits them in a ProseMirror editor that saves whole goal pages with node ids intact, shows each spec's change list (request panel, status ticket card, work page), points agents at node ids, and `/app/manual/` renders the embedded help export with the same renderer.

**Architecture:** A new `web/app/src/books/tree/` holds everything tree-shaped. The read-only renderer (`TreeDoc`) is plain React over the stored JSON, with no ProseMirror, so the Books chunk and the manual stay light; the ProseMirror schema, plugins and editor live in a lazy chunk (`tree/editor/`). `BooksPage` branches on `view.model === "tree"` to a `TreeView`. Marks projects keep every existing component unchanged until phase 6. Two small Go tasks extend phase 4's JSON where the web needs more, and serve the embedded help export at `/app/manual/`.

**Tech Stack:** React 19, Vite, Vitest + MSW + Testing Library (jsdom), Mantine 9, TanStack Query 5; new: `prosemirror-model`, `prosemirror-state`, `prosemirror-view`, `prosemirror-transform`, `prosemirror-commands`, `prosemirror-keymap`, `prosemirror-history`, `prosemirror-schema-list`, `prosemirror-tables`. Go for the server additions (`internal/jam/userui`, `internal/jam/appui`, `internal/jam/uiassets`, `internal/books/tree`).

**Spec:** `docs/superpowers/specs/2026-12-23-books-block-model-design.md` (the design) and `docs/superpowers/plans/2026-12-24-books-block-model.md` (the roadmap: decisions, Global Constraints, Shared Contract). Read both first.

## Global Constraints

The roadmap's Global Constraints apply to every task. These are the ones this phase leans on, plus its own:

- Nothing changes for a project that isn't switched: when `GET …/books` has no `model: "tree"`, the Books view, the editor (MDXEditor), `point.ts`'s line form, `TicketCard` and `WorkPanel` behave exactly as today, and their existing tests pass unchanged.
- Node JSON is ProseMirror's JSON (roadmap decision 2). The editor loads the stored JSON with `Node.fromJSON` and saves `toStored(node)` (Task 6), which only drops the empty `id` and `prosemirror-tables`' `colspan`/`rowspan`/`colwidth` attributes. It keeps every other attribute, `null`-valued ones included, because phase 1 writes every attr with its default (phase 1, "The schema"). Phase 1's schema tables are the single source for the ProseMirror schema. No other mapping layer.
- Ids: every block the editor keeps holds its `attrs.id`. A block the editor creates has no `id` attribute in what it saves; the server assigns one. A save never sends one id twice.
- The editor library loads lazily: `npm run build && npm run size` stays under 350 KB gzipped initial JS (`web/app/scripts/size-budget.mjs`). No file outside `web/app/src/books/tree/editor/` imports a `prosemirror-*` package at runtime; `import type` is fine.
- Generated TS types: change `internal/jam/userui/apitypes.go`, then `go generate ./internal/jam/userui/`; never edit `web/app/src/api/types.ts` by hand. `./scripts/app-types-check.sh` must pass.
- The tree view and the manual import nothing from `web/app/src/books/render/` but `render/path.ts` (pure, no dependencies), and nothing from `web/app/src/books/edit/` but `edit/PageMenu.tsx`. The rest of both folders is the marks view, which pulls in unified and remark at load (`render/tree.ts`) and which phase 6's PR 6j deletes. Task 12 checks this with a grep.
- Web tests: MSW handlers through `server.use(...)` (`web/app/src/test/server.ts`), full-app renders through `renderApp` (`web/app/src/test/render.tsx`), pure logic under `// @vitest-environment node`.
- Go tests: plain `testing` table tests, `httptest`, no testify. Run Go with `GOPROXY=direct GOSUMDB=off GOFLAGS=-mod=mod`.
- Commits end with `Co-Authored-By: Claude Opus 5.5 (1M context) <noreply@anthropic.com>`; PR bodies end with `🤖 Generated with [Claude Code](https://claude.com/claude-code)`.
- Docs change only through a Jam request on this phase's work item, exported with `book_export` into the PR (Task 14).

## Review Focus

1. **Splitting a block in the editor** (Enter in the middle of a paragraph, a list item, or a table row added by copy) makes two nodes with the same id. The first must keep the id and the second must save with none, so the server sees one insert, not a duplicate-id refusal or a silent move. Pinned in Task 7 (`uniqueIds` tests) and Task 9 (the save test asserts that no id repeats).
2. **Pasting content copied from another page or another request** must not carry that content's ids into this page, which would turn a copy into a move of somebody else's block. Pinned in Task 7 (`transformPasted` strips ids unless the slice is this editor's own drag-move).
3. **A link to a page that isn't in the version shown** (a removed page, an internal page left out of the manual export, a typo'd id) shows as a broken link, never as a link to `undefined`. Pinned in Task 2 (`renders a link to an unknown page as a broken link`) and Task 12.
4. **An edit refused with 409 after someone else saved** keeps what the person typed and offers Reload, as today. Pinned in Task 9 (`a 409 keeps the draft and offers Reload`).
5. **Opening a change from the status card or the work page after the page was renamed** still reaches the page and the node, because the link names the page id, not its path. Pinned in Task 3 (the `-/<pageID>` route test) and Task 10.

---

## File structure

| File | Responsibility |
| --- | --- |
| `web/app/src/books/tree/api.ts` | Tree queries and writes: `isTree`, `useTreePage`, `editTreeRequest`, `moveTreeRequest` |
| `web/app/src/books/tree/model.ts` | Pure helpers over tree JSON: `textOf`, `walkTree`, `byId`, `pageLink`, `sameTree` |
| `web/app/src/books/tree/url.ts` | `safeUrl`, the tree view's own copy (the marks renderer's, in `render/blocks.ts`, pulls in unified and remark, and phase 6 deletes it) |
| `web/app/src/books/tree/TreeDoc.tsx` | The read-only renderer: tree JSON to React, with change marks and `data-node` |
| `web/app/src/books/tree/TreeView.tsx` | The Books view on a tree project: nav, version switch, page, panels, edit mode |
| `web/app/src/books/tree/nav.ts` | `treeNav`: `TreeBook.nav` to `PageTree`'s `NavItem`s |
| `web/app/src/books/tree/TreeRequestPanel.tsx` | The request panel for a tree request: state, Check, findings, changes, moves, Save |
| `web/app/src/books/ChangeList.tsx` | One spec's change list, each line a link to the node (shared by the panel, card and work page) |
| `web/app/src/books/tree/editor/schema.ts` | The ProseMirror schema, `toStored`, `fromStored` |
| `web/app/src/books/tree/editor/ids.ts` | `uniqueIds` plugin and `stripIds` for paste |
| `web/app/src/books/tree/editor/marks.ts` | `wordDiff`, `changeDecorations`: live marks against the base |
| `web/app/src/books/tree/editor/TreeEditor.tsx` | The lazy editor component, its toolbar and keymaps |
| `web/app/src/books/tree/useTreeEdit.ts` | The edit session: drafts by page id, images, Save, 409, refusals |
| `web/app/src/books/tree/fixtures.ts` | Shared tree fixtures (MSW tests and shot mocks) |
| `web/app/src/books/tree/testdata/every-node.json` | Go-generated golden: a page with every node and mark type |
| `web/app/src/manual/start.tsx`, `web/app/src/manual/ManualApp.tsx` | `/app/manual/` from the embedded help export |
| `internal/books/tree/webfixture_test.go` | Writes and checks `every-node.json` |
| `internal/jam/appui/manual.go` | Serves `book.json`, its files, and the app at `/app/manual/` when the export is embedded |

## Interfaces consumed from phase 4 (generated into `web/app/src/api/types.ts`)

`TreeNode {type; attrs?; content?; text?; marks?}`, `TreeMark {type; attrs?}`, `TreeField {key; value}`, `TreePage {id; book; path; label; title; front?; doc}`, `TreeNavEntry {page?; url?; title?; children?}`, `TreeBook {folder; name; title; label; nav; internalAreas; public}`, `TreeChange {page; node?; kind; line}`, `TreeEdit` (the Shared Contract's `Edit`), `TreeBooksView {project; model: "tree"; books: TreeBook[]; pages: TreePageEntry[]; requests: TreeRequestEntry[]}`, `TreePageEntry {id; book; path; label; title}`, `TreeRequestEntry {id; title; lifecycle; state?: BookCheck; changes: TreeChange[]}`, `TreeBookPage {page; overlay?; requests}` (`page` is the as-is page, or the version's page for a page only the version has; phase 4 contract note 7), `TreeBookRequest {id; unit; title; changelog; after; lifecycle; version; base; state?; findings: BookFinding[]; moves; changes; edits}`, `BookRequestEdit {version; ops: BookEditOp[]; edits?; pages?}` (phase 4's userui type: `ops` are the find-text and page conveniences, including `add-page`, `remove-page` and `fields`; all three may come in one body, as phase 4's `TreeEditBody`), `BookFinding` with `page` and `node`, `StatusTicket.changes`, `WorkSpec.changes`. These are phase 4's names (phase 4 Task 14). Task 1 adds `TreeBookPage.goal`/`.base` and the userui mirror `PublicBookExport {book; pages; files}`.

---

## PR 5a: read-only Books view on trees

### Task 1: Server JSON the web needs, and the Go golden fixture

**Files:**
- Modify: `internal/jam/userui/apitypes.go` (the tree types phase 4 added, and `StatusTicket` at about :905)
- Modify: phase 4's tree handlers in `internal/jam/userui/` (the `GET …/books`, `GET …/books/pages/{pageID}`, and `POST …/books/requests/{id}/edit` handlers for a tree project), and `internal/jam/userui/status.go` (`statusView` / `ticketRequest`, :314 and :373)
- Create: `internal/books/tree/webfixture_test.go`, `internal/books/tree/testdata/every-node.md`
- Create: `web/app/src/books/tree/testdata/every-node.json` (written by the test)
- Test: phase 4's tree route tests in `internal/jam/userui/` (they use its tree counterpart of `booksEnv(t)` from `books_test.go:36`), `internal/jam/userui/status_test.go`

**Interfaces:**
- Produces (Go, in `apitypes.go`, and so in TS):
  - `TreeRequestEntry.Added []TreePageEntry \`json:"added"\``: the pages the request's `add-page` edits add, with the ids, paths and labels the server gave them, and the title from the added doc.
  - `TreeBookPage` gains `Goal *tree.Page \`json:"goal,omitempty"\`` and `Base *tree.Page \`json:"base,omitempty"\``. With `?v=<request id>`, `goal` is the request's goal page unmarked, and `base` is the page with only the requests in its `after` applied. `base` is absent for a page the request adds. `page` stays as phase 4 defines it (contract note 7 there): the as-is page, or, for a page only the version has, the version's page.
  - `PublicBookExport {Book TreeBook \`json:"book"\`; Pages []tree.Page \`json:"pages"\`; Files map[string]string \`json:"files"\`}`: a userui mirror of `jam.PublicBookExport` (which lives in package `jam`, so tygo never sees it), so the manual (Task 12) has a generated type. Nothing serves it from userui; it is the shape of the `<folder>.json` asset Jam publishes (phase 4 Task 17) and of `manual/book.json`.
  - No change to `BookRequestEdit`: phase 4's body already takes `ops`, `edits` and `pages` together. The editor sets `after` with a `fields` op and adds or removes a page with the `add-page` and `remove-page` ops, which phase 4's `applyTreeOps` gives a page id, a label, ids for the new blocks, and a `Base`.
  - `StatusTicket.SpecURL string \`json:"specUrl"\``: the ticket's spec in the Books view (`/app/user/p/<project>/books?v=<id>`, the project the spec lives in), or `""`.
- Produces (fixture): `web/app/src/books/tree/testdata/every-node.json`, a `TreePage` with every block type, mark and inline node in roadmap decision 6, with ids `n1`…, made by `tree.FromMarkdown` from `every-node.md`.

- [ ] **Step 1: Write the failing route tests**

```go
func TestTreeBooksViewListsAddedPages(t *testing.T)      // a request with add-page "help/new.md": requests[0].added == [{id: <assigned>, book: "help", path: "new.md", title: "New"}]
func TestTreePageGoalAndBase(t *testing.T)               // COV-2 after COV-1, both edit n3: ?v=COV-2 → goal has COV-2's text, base has COV-1's, page has as-is; ?v=next → only page
func TestTreePageTheVersionAdds(t *testing.T)            // ?v=COV-1 on the page COV-1 adds → 200, page == the version's page (phase 4 note 7), goal present, base absent; ?v=next → 404
func TestTreeRequestEditOneBody(t *testing.T)            // one body {version: 1, pages: [p], ops: [{op: fields, after: ["COV-1"]}, {op: add-page, path: "help/new.md", text: "# New\n"}], edits: [add-file]} → version 2, one text edit, the new page with an id, a label and a heading id, the file, after == ["COV-1"]
func TestStatusTicketSpecURL(t *testing.T)               // a ticket with a spec → specUrl "/app/user/p/jam/books?v=COV-9"; without → ""
```

- [ ] **Step 2: Run them to verify they fail**

Run: `GOPROXY=direct GOSUMDB=off GOFLAGS=-mod=mod go test ./internal/jam/userui/ -run 'TestTree|TestStatusTicketSpecURL'`
Expected: FAIL, because the fields don't exist yet.

- [ ] **Step 3: Implement the fields in the handlers.** `goal` and `base` come from `tree.Apply` over the as-is pages, with the request's after-closure, with and without the request. `Added` comes from the request's `add-page` edits. `SpecURL` uses the same request lookup as `ticketRequest`. Add `PublicBookExport` to `apitypes.go`. Then run `go generate ./internal/jam/userui/`.

- [ ] **Step 4: Write the golden fixture test**

`every-node.md` holds one of each node, mark and attr in phase 1's "The schema" tables: headings 1–3; a paragraph with em, strong, code, strike, a book link and a URL link, `:internal[…]`, `:c[…]`, a hard break, a soft break (`"a\nb"`), a footnote ref and `<name>`; a run carrying two marks (`**[bold link](https://x)**`), so the mark order is checked; a title link `[](every-node.md)`; a book link with a fragment that matches no heading (`[x](every-node.md#gone)`, kept in `attrs.fragment`); a blockquote; a tight bullet list, a loose bullet list, and an ordered list (start 3), with a task item, an empty item, and an item that starts with a code block; a table with header, alignment and two rows; a code block with a language and one without; a mermaid diagram with `alt="…"`; a standalone image with alt and one without; `:::note`; `:::internal`; a definition list with two terms before one description; a horizontal rule; an HTML block; a footnote definition.

```go
var update = flag.Bool("update", false, "rewrite the web fixture")

// TestWebFixture keeps web/app/src/books/tree/testdata/every-node.json the
// JSON FromMarkdown makes of testdata/every-node.md, ids from a fresh counter.
func TestWebFixture(t *testing.T) // -update writes it; otherwise compares bytes and fails with "run go test ./internal/books/tree -run TestWebFixture -update"
```

A test-local `counter` type implements `IDs`. A `LinkResolver` resolves `every-node.md` to itself.

- [ ] **Step 5: Run with -update, then without**

Run: `GOPROXY=direct GOSUMDB=off GOFLAGS=-mod=mod go test ./internal/books/tree -run TestWebFixture -update && GOPROXY=direct GOSUMDB=off GOFLAGS=-mod=mod go test ./internal/books/tree ./internal/jam/userui/`
Expected: PASS; `every-node.json` exists.

- [ ] **Step 6: Commit**

```bash
git add internal/jam/userui internal/books/tree/webfixture_test.go internal/books/tree/testdata/every-node.md web/app/src/books/tree/testdata/every-node.json web/app/src/api/types.ts
git commit -m "feat(books): tree JSON for the web: added pages, goal and base, export type, spec URL"
```

### Task 2: The read-only renderer, `TreeDoc`

**Files:**
- Create: `web/app/src/books/tree/model.ts`, `web/app/src/books/tree/TreeDoc.tsx`
- Modify: `web/app/src/books/books.css` (a "Tree changes" section)
- Test: `web/app/src/books/tree/model.test.ts`, `web/app/src/books/tree/TreeDoc.test.tsx`

**Interfaces:**
- Consumes: `TreeNode`, `TreePage`, `TreePageEntry` (types.ts); `Mermaid` (`books/Mermaid.tsx`); `BooksLink` (`books/where.tsx`). Not `render/blocks.ts`'s `safeUrl`: it imports `render/tree.ts`, which loads unified and remark, and phase 6 deletes it.
- Produces:
  - `model.ts`:
    - `textOf(n: TreeNode): string`: plain text, with atoms as `""`.
    - `walkTree(n: TreeNode, fn: (n: TreeNode, parent?: TreeNode) => void): void`.
    - `byId(doc: TreeNode): Map<string, TreeNode>`.
    - `pageLink(href: string): { page: string; node?: string } | undefined`: parses `page:<id>[#<node>]`.
    - `sameTree(a: TreeNode, b: TreeNode): boolean`: deep equality where an absent attr equals `null`.
    - `url.ts`: `safeUrl(url: unknown): boolean`, a copy of `render/blocks.ts:151`'s (relative, or `http`, `https` or `mailto`, read as a browser reads it), with its own test.
    - `const POINTABLE: ReadonlySet<string>`: heading, paragraph, list_item, table_row, code_block, diagram, image, html_block, definition_term, definition_description, footnote_definition, horizontal_rule, note, internal, blockquote.
  - `TreeDoc.tsx`:
    - `type TreeContext = { pageHref: (page: string, node?: string) => string | undefined; pageTitle: (page: string) => string | undefined; fileUrl: (src: string) => string; titles: Map<string, string> }`. `pageHref` and `pageTitle` give `undefined` for a page that isn't there, and `titles` maps request ids to titles.
    - `function TreeDoc({ page, context, pointAt }: { page: TreePage; context: TreeContext; pointAt?: (at: TreePointAt) => void }): ReactNode`.
    - `type TreePointAt = { request?: string; nodes?: [string, string]; text?: string }`.

Rendering rules (the tests pin each):
- Every block renders to its HTML element: `heading`→`h1`–`h6`, `bullet_list`→`ul`, `ordered_list`→`ol start`, `list_item`→`li` (a `checked` item gets a disabled checkbox), `table`→`table>tbody`, `table_header`→`th`, `table_cell`→`td` with `style.textAlign` from `align`, `code_block`→`pre>code` with `data-lang`, `diagram`→`Mermaid` with `alt={attrs.alt}` (phase 1's `diagram.alt`, the fence's `alt="…"`; never a made-up text), `image`→`figure>img` (raster, `src` = `context.fileUrl(attrs.src)`) or a download link for `.svg` and other files (the same rule as `books/render/images.ts`, written here, not imported), `note`→`div.note`, `internal`→`div.internal`, `definition_list`→`dl/dt/dd`, `horizontal_rule`→`hr`, `blockquote`→`blockquote`, `footnote_definition`→`div.footnote#fn-<label>`, `html_block`→`pre.book-raw` showing the raw text (never parsed as HTML).
- A block in `POINTABLE` gets `data-node=<id>`. A paragraph that is the first child of a `list_item` doesn't: its item is what's pointed at. A heading also gets `id=<id>`.
- Marks: `em`, `strong`, `code`, `strike`→`s`, `internal_phrase`→`span.internal`, `directive`→`span` with `data-directive=<name>`, and `link`→`BookLink`. A `page:` href resolves through `pageHref` and renders as `BooksLink`, or as `span.broken-link` when `pageHref` gives `undefined`. Any other href goes through `safeUrl` (`url.ts`), else it renders as plain text. Inline nodes: `hard_break`→`br`, `footnote_ref`→`sup>a[href="#fn-<label>"]`, `inline_html`→its raw text, and `title_link`→a link whose text is the target page's title: a `page:` href renders as `BooksLink` with `pageTitle(page)` as its text, or as `span.broken-link` showing the href when `pageHref` gives `undefined`; any other href (a dead `.md` link) renders as text showing the href. A link's or title link's `attrs.fragment` (a fragment that matched no heading) is appended to the page route as `#<fragment>`.
- A soft break (`"\n"` inside a text node, phase 1 contract note 6) renders as a space: `article.book-doc` keeps `white-space: normal`.
- Change marks (from the overlay): a block with `attrs.change` gets `className="change-<change>"`, `data-req=<attrs.req>`, and `title` set to that request's title from `titles`. `attrs.change` takes four values: `new`, `old`, `changed` and `moved` (a block at its new place; phase 2 leaves no copy at the old place). Text marked `ins` renders as `ins.change-ins[data-req]`, and text marked `del` as `del.change-del[data-req]`. A doc with `attrs.change` `"new"` or `"old"` gets the class on the `article`.
- A `#<node id>` hash (from `useWhere().hash`) that matches `/^n[0-9a-z]+$/` scrolls `[data-node="<id>"]` (or `#<id>`) into view once drawn.
- `article.book-doc` wraps the page, so the existing CSS applies.

- [ ] **Step 1: Write the failing tests**

```ts
// model.test.ts (node env)
it("parses page links", () => { expect(pageLink("page:p7#n12")).toEqual({ page: "p7", node: "n12" }); expect(pageLink("page:p7")).toEqual({ page: "p7" }); expect(pageLink("https://x")).toBeUndefined(); });
it("treats an absent attr as null", () => { expect(sameTree({ type: "list_item", attrs: { id: "n1" } }, { type: "list_item", attrs: { id: "n1", checked: null } })).toBe(true); });
it("finds nodes by id", () => { expect(byId(fixture.doc).get("n1")?.type).toBe("heading"); });

// TreeDoc.test.tsx (jsdom), fixture = every-node.json
it("renders every node type of the Go fixture", ...)        // h1, ol[start="3"], input[type=checkbox][checked], th, td[style*=text-align], pre code[data-lang], .note, div.internal, dl dt, hr, blockquote, .footnote, pre.book-raw; no element is <script>
it("gives pointable blocks data-node and headings their id", ...)  // document.getElementById("n1") is the h1; a table_row has data-node, a td doesn't
it("renders a book link to its route with its node", ...)    // pageHref("p1","n4") → "/app/user/p/jam/books/help/a#n4"; the <a> has that href
it("renders a link to an unknown page as a broken link", ...) // pageHref → undefined: span.broken-link with the link text, no <a>
it("renders a javascript: URL as text", ...)
it("gives a diagram its alt text", ...)                        // the fixture's diagram renders Mermaid with alt equal to its attrs.alt; no element has alt "Diagram"
// url.test.ts (node env): safeUrl's cases, copied from render's tests for it: relative, https, mailto pass; javascript:, " javascript:", "java\tscript:" fail
it("renders a title link with the target page's title", ...) // title_link href "page:p1", pageTitle("p1") → "Start": an <a> with text "Start"; unknown page → span.broken-link
it("shows a soft break as a space", ...)                     // paragraph text "a\nb": textContent "a\nb", no <br>, article style white-space normal
it("marks a request's changes", ...)                         // overlay with paragraph change="new" req="COV-1" → p.change-new[data-req="COV-1"][title="Say more"]; ins.change-ins, del.change-del; tr.change-old
it("marks a page the request adds", ...)                     // doc.attrs.change="new" → article.change-new
it("marks a moved block", ...)                               // list_item change="moved" req="COV-1" → li.change-moved[data-req="COV-1"], once in the page
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd web/app && npx vitest run src/books/tree`
Expected: FAIL, because the modules don't exist.

- [ ] **Step 3: Implement `model.ts` and `TreeDoc.tsx`.** Use one recursive `block(n)` and one `inline(n)` switch on `n.type`. Nest the marks of a text node outermost-first in schema order (Task 6's `MARK_ORDER`). Add CSS for `.change-new`, `.change-changed`, `.change-old` and `.change-moved` (a left border in the changed colour), reusing the colours of the existing "A request's changes" rules, with backgrounds on `tr` and `li`, `ins.change-ins`, `del.change-del`, and `pre.book-raw`.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `cd web/app && npx vitest run src/books/tree`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add web/app/src/books/tree web/app/src/books/books.css
git commit -m "feat(books): render tree pages with change marks"
```

### Task 3: `TreeView`: the Books view on a tree project

**Files:**
- Create: `web/app/src/books/tree/api.ts`, `web/app/src/books/tree/nav.ts`, `web/app/src/books/tree/TreeView.tsx`, `web/app/src/books/tree/fixtures.ts`
- Modify: `web/app/src/books/BooksPage.tsx:42-57` (`Books` branches), `web/app/src/books/api.ts` (`useBooks` type, export `write`), `web/app/src/books/VersionSwitch.tsx` (`requests: { id: string; title: string }[]`; its `left` prop becomes optional, and its type is declared in the file instead of `import type { Left } from "./render/apply"`; it imports `GOAL` and `NEXT` from `./where` (`where.tsx:7-8`) instead of `./version`, whose `render/apply` and `render/model` imports load `render/tree` and so unified and remark), `web/app/src/books/PageTree.tsx` (the `NavItem` type moves here from `books/nav.ts`, which now imports it from `PageTree`), `web/app/src/books/PagePanel.tsx` (`revisions?`: hide Revisions when undefined), `web/app/src/paths.ts` (add `booksPagePath`)
- Test: `web/app/src/books/tree/TreeView.test.tsx`, `web/app/src/books/tree/nav.test.ts`, `web/app/src/paths.test.ts`

**Interfaces:**
- Consumes: `TreeDoc`, `TreeContext`, `safeUrl` (`tree/url.ts`) (Task 2); `PageTree`, `NavItem` (both `books/PageTree.tsx`; not `books/nav.ts`, the marks nav, which imports `render/tree`); `VersionSwitch`; `PagePanel`; `useWhere`, `useGo`, `useEmbed`, `NEXT`, `GOAL` (`books/where.tsx`); `fileUrl` (`books/api.ts`).
- Produces:
  - `api.ts`:
    - `isTree(v: BooksView | TreeBooksView): v is TreeBooksView`
    - `useTreePage(p: string, pageID: string, v: string): UseQueryResult<TreeBookPage, ApiError>`, with key `["books", p, "tree-page", pageID, v]` and route `GET projects/{p}/books/pages/{pageID}?v=…`
    - `useTreeRequest(p: string, id: string, enabled: boolean)`, with key `["books", p, "request", id]`
    - `editTreeRequest(p: string, id: string, body: BookRequestEdit): Promise<TreeBookRequest>`
    - `moveTreeRequest(p, id, move, version): Promise<TreeBookRequest>`
  - `books/api.ts`: `useBooks(p)` is typed `BooksView | TreeBooksView`; `write<T = BookRequest>(p, path, body): Promise<T>` is exported.
  - `paths.ts`: `booksPagePath(project: string, pageID: string, v?: string, node?: string): string` gives `/app/user/p/<project>/books/-/<pageID>[?v=<v>][#<node>]`.
  - `nav.ts`: `treeNav(book: TreeBook, pages: TreePageEntry[], marks: Map<string, "new" | "old">): { navs: NavItem[][]; other: NavItem[] }`. `NavItem.path` is the page's path in the book, with `.md`. An entry's `title` falls back to the page's title. Pages that no entry lists go under `other`, sorted by path. `marks` maps page ids to their nav mark. An entry with `url` (phase 3's `NavEntry.url`, a link outside the books) becomes a `NavItem` with `url` (the URL through `tree/url.ts`'s `safeUrl`) and no `path`, which `PageTree` already renders as an external link (`PageTree.tsx:41`); an unsafe URL is dropped, leaving a plain heading.
  - `TreeView.tsx`: `function TreeView({ project, view }: { project: string; view: TreeBooksView }): ReactNode`.
  - `fixtures.ts`:
    - `treeView: TreeBooksView`: project `jam`, books `help` and `architecture`, and request `COV-1` "Say more", which changes a paragraph and adds a table row on `help/start.md` and adds `help/new.md`.
    - `treePages: Record<string, TreeBookPage>`: keyed by `` `${pageID}?v=${v}` ``.
    - `treeRequest(version?: number): TreeBookRequest`.
    - `serveTree(opts?): { posted: { path: string; body: unknown }[] }`: the MSW handlers.

Behaviour:
- The route `books/:book/*` resolves a path to a page id through `view.pages` (with `book` and `path`), then through the shown request's `added`.
- `books/-/<pageID>` resolves through `view.pages`, then through every request's `added`, and replaces the URL with the canonical `books/<book>/<path>`, keeping `?v=` and `#`.
- The version is `?v=`. NEXT shows `page`, and GOAL or a request id shows `overlay`. A 404 (a page the version doesn't have) is NotFound.
- The nav marks the shown request's `added` pages `new`, and the pages named by its `removed-page` changes `old`. With GOAL, every request counts.
- While a request is shown, the side panel is `TreeRequestPanel` (Task 4). Otherwise it is `PagePanel` with the page's label and `requests` set to `view.requests.filter((r) => r.changes.some((c) => c.page === page.id))`.
- An embed (status Board) works as in `BooksPage`: `useWhere` and `useGo`, and `onPoint` is told about the shown page (`{ request, page: "<book>/<path>" }`).

- [ ] **Step 1: Write the failing tests**

```ts
// nav.test.ts (node env)
it("lists nav entries by page, headings without one, and the rest under other", ...) // nav [{page:"p1"},{title:"Usage",children:[{page:"p2",title:"Books!"}]}] → [[{title:"Start",path:"start.md"},{title:"Usage",items:[{title:"Books!",path:"usage/books.md"}]}]]; other = [stray]
it("renders a url entry as an external link", ...) // nav [{url:"https://example.com", title:"Site"}] → [[{title:"Site", url:"https://example.com", items:[]}]]; {url:"javascript:x"} → no url
it("marks added and removed pages", ...)
// paths.test.ts
it("builds a page-id route", () => expect(booksPagePath("jam", "p7", "COV-1", "n12")).toBe("/app/user/p/jam/books/-/p7?v=COV-1#n12"));
// TreeView.test.tsx: renderApp with tabs and projects ["jam"], serveTree()
it("shows the as-is page on Next", ...)                 // article.book-doc has "Old words."; no .change-new
it("shows a request's overlay with its marks", ...)     // ?v=COV-1 → ins.change-ins "New words.", tr.change-new; Spec panel shows
it("lists the page a request adds, marked new, and opens it", ...) // nav li.mark-new "New page"; click → article.change-new
it("opens a page by id and rewrites the URL to its path", ...)     // /books/-/p2?v=COV-1#n9 → router.state.location.pathname "/app/user/p/jam/books/help/start", search "?v=COV-1", hash "#n9"
it("keeps a marks project on the old view", ...)        // BooksView without model → MDXEditor path untouched: the existing BooksPage.test fixture still renders "Pages it changes"
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd web/app && npx vitest run src/books src/paths.test.ts`
Expected: the new tests FAIL; the existing `BooksPage.test.tsx` and `Editing.test.tsx` pass.

- [ ] **Step 3: Implement.** `Books` (`BooksPage.tsx:42`) renders `<TreeView key={project} project={project} view={q.data} />` when `isTree(q.data)`, and `View` otherwise. With no books, a tree project says "This project has no books in Jam yet." (without "book_import"). `TreeContext.pageHref` maps a page id to `to(book, path, v, "#" + node)` through `view.pages` and the shown request's `added`, and `pageTitle` gives the same entry's `title`.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `cd web/app && npx vitest run src/books src/paths.test.ts && npx tsc --noEmit`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add web/app/src/books web/app/src/paths.ts web/app/src/paths.test.ts
git commit -m "feat(books): the Books view on tree projects"
```

### Task 4: The change list and the tree request panel

**Files:**
- Create: `web/app/src/books/ChangeList.tsx`, `web/app/src/books/tree/TreeRequestPanel.tsx`
- Modify: `web/app/src/books/tree/TreeView.tsx` (use the panel)
- Test: `web/app/src/books/ChangeList.test.tsx`, `web/app/src/books/tree/TreeView.test.tsx`

**Interfaces:**
- Consumes: `TreeChange`, `TreeBookRequest`, `TreeRequestEntry`; `moveTreeRequest`, `editTreeRequest` (Task 3); `stateOf` (`books/PagePanel.tsx`); `workPath` (`paths.ts`); `BooksLink`.
- Produces:
  - `ChangeList({ changes, href, label = "Changes" }: { changes: TreeChange[]; href: (c: TreeChange) => string | undefined; label?: string })`: `<ul aria-label={label}>`, one `<li>` per change showing `c.line`, as a link when `href` gives one. With no changes it shows "No changes yet."
  - `changeHref(specUrl: string, c: TreeChange): string | undefined`: from a spec URL `/app/user/p/<project>/books?v=<id>`, gives `booksPagePath(project, c.page, id, c.node)`; `undefined` for a URL that isn't one, and for a change with no `page` (kind `nav`, phase 4), which `ChangeList` shows as a plain line.
  - `TreeRequestPanel({ project, request, edit, href, onMoved }: { project: string; request: TreeBookRequest; edit: TreeEditing | null; href: (c: TreeChange) => string | undefined; onMoved: (r: TreeBookRequest) => void })`. `edit` is Task 9's session; pass `null` until then.

The panel shows what `RequestPanel` (`books/edit/RequestPanel.tsx:23`) shows: title, id, Work item link, version, lifecycle badge, Check badge, findings, changelog, and Written after. In place of "Pages it changes" it shows `ChangeList` with the label "Changes". A finding with `node` links to it, and one with `page` alone links to the page. The moves buttons work as today, with Approve off while there are errors. For each id in `request.state.conflicts` and `request.state.notAfter` that isn't in `request.after`, a "Write after <id>" button sends `editTreeRequest(p, id, { version, ops: [{ op: "fields", after: [...after, other] }] })`.

**Stale edits** (phase 4 decisions 3 and 4: while any stale edit is unsettled, every save is refused with 409, and a building request takes only `drop`). Each finding with `code === "stale"` and a `node` is shown under the heading "Changes that no longer apply", with the line "Another change landed on these words. Drop your change, or keep the page as you see it now." It has:
- a link to its node (`booksPagePath(project, f.page, request.id, f.node)`);
- a "Drop this change" button that sends `editTreeRequest(p, id, { version, ops: [{ op: "drop", node: f.node }] })` and calls `onMoved` with the answer. It is shown in every open lifecycle, building included, because phase 4 accepts `drop` on a building request;
- a "Keep the page as shown" button, shown when `edit` is set and the request isn't building: it calls `edit.keepPage(f.page)` (Task 9), which resends that page whole on the next Save and so settles every stale edit on it.

A stale finding with no `node` (a nav edit, phase 4 decision 7) is listed with its message only: the app has no nav editor, so an agent settles it with `{op: drop, book}`.

- [ ] **Step 1: Write the failing tests**

```ts
it("lists one line per change, each a link to its node", ...)  // ChangeList with 2 changes → 2 links; first href "/app/user/p/jam/books/-/p2?v=COV-1#n7"
it("says when there are no changes", ...)
it("shows a nav change as a plain line", ...)                 // {page: "", kind: "nav", line: "changed the nav of Help: added New"} → an <li> with that text and no link
it("makes change links from a spec URL", () => expect(changeHref("/app/user/p/jam/books?v=COV-1", { page: "p2", node: "n7", kind: "changed", line: "x" })).toBe("/app/user/p/jam/books/-/p2?v=COV-1#n7"));
// TreeView.test.tsx
it("shows the spec's changes in its panel and opens one at its node", ...) // panel list "Changes" has `added row "Blocked" to the table under Statuses`; click → hash "#n9"
it("offers Write after for a conflicting request", ...)       // state.conflicts ["COV-2"] → button "Write after COV-2" posts {version: 3, ops: [{op: "fields", after: ["COV-2"]}]}
it("approves, and turns Approve off on errors", ...)
it("drops a stale change", ...)                               // findings [{level:"decision", code:"stale", page:"p2", node:"n7", message:"…"}] → a link to "#n7" and "Drop this change" posts {version: 3, ops: [{op: "drop", node: "n7"}]}
it("drops a stale change on a building request", ...)         // lifecycle building, same finding → "Drop this change" is shown, posts the drop, the answer (still building) replaces the panel; no "Keep the page" button
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd web/app && npx vitest run src/books/ChangeList.test.tsx src/books/tree`
Expected: FAIL

- [ ] **Step 3: Implement both components and wire the panel into `TreeView`.**

- [ ] **Step 4: Run the tests to verify they pass**

Run: `cd web/app && npx vitest run src/books`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add web/app/src/books
git commit -m "feat(books): a spec's change list in the request panel"
```

### Task 5: Pointing by node id

**Files:**
- Modify: `web/app/src/books/point.ts` (`Point`, `cleanPoint`, `pointLabel`), `web/app/src/books/tree/TreeDoc.tsx` (`pointAt`), `web/app/src/books/tree/TreeView.tsx`
- Test: `web/app/src/books/point.test.ts`, `web/app/src/books/tree/TreeDoc.test.tsx`, `web/app/src/status/StatusPage.test.tsx`

**Interfaces:**
- Produces:
  - `Point` gains `nodes?: [string, string]`. It is set only on a tree project, and never together with `lines`.
  - `cleanPoint` keeps `nodes` when both match `/^n[0-9a-z]+$/`, and keeps `text` with `nodes` as with `lines`.
  - `pointLabel` gives `<request> <page>#<first>` when `first === last`, else `<request> <page>#<first>..<last>`, followed by ` "<text>"` when there is text.
- `TreeDoc`'s `pointed(article, target)`:
  1. With a non-collapsed selection, find the closest `[data-node]` of its start and end containers inside the article. That gives `{ nodes: [start, end], text: sel.toString() }`.
  2. Otherwise, a mouse-up inside `[data-req]` points at that change: `{ request: el.dataset.req, nodes: [n, n] }`, where `n` is the change element's own `data-node` or its closest one.
  3. Otherwise, nothing.

- [ ] **Step 1: Write the failing tests**

```ts
// point.test.ts
it("names a node", () => expect(pointLabel({ request: "COV-1", page: "help/start.md", nodes: ["n7", "n7"] })).toBe("COV-1 help/start.md#n7"));
it("names a run of nodes and the text", () => expect(pointLabel({ page: "help/start.md", nodes: ["n7", "n9"], text: "Each release" })).toBe('help/start.md#n7..n9 "Each release"'));
it("drops malformed node ids", () => expect(cleanPoint({ page: "a.md", nodes: ["n7", "x y"] })).toEqual({ page: "a.md" }));
// TreeDoc.test.tsx
it("points at a clicked change by its node", ...)  // mouseUp on ins.change-ins inside p[data-node=n7] → pointAt({request:"COV-1", nodes:["n7","n7"]})
it("points at a selection by its first and last nodes", ...) // select across n7..n9 → nodes ["n7","n9"], text
// StatusPage.test.tsx (Board on a tree project, serveTree + status)
it("sends a node point to the agent chats", ...)   // body ends "Pointing at: COV-1 help/start.md#n7"
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd web/app && npx vitest run src/books/point.test.ts src/books/tree src/status/StatusPage.test.tsx`
Expected: the new tests FAIL; the existing line-form tests pass.

- [ ] **Step 3: Implement.** `TreeView` passes `pointAt`, which calls `onPoint({ request: shownIn, page: "<book>/<path>", ...at })`.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `cd web/app && npx vitest run src/books src/status`
Expected: PASS

- [ ] **Step 5: Commit, and open PR 5a**

```bash
git add web/app/src/books web/app/src/status
git commit -m "feat(books): point agents at node ids on tree pages"
```

Run `just app-check`. Expected: PASS. Then open PR 5a.

---

## PR 5b: the editor

### Task 6: The ProseMirror schema and the stored form

**Files:**
- Modify: `web/app/package.json` and `package-lock.json` (the nine `prosemirror-*` packages, pinned exact as the file does)
- Create: `web/app/src/books/tree/editor/schema.ts`
- Test: `web/app/src/books/tree/editor/schema.test.ts`

**Interfaces:**
- Produces:
  - `export const schema: Schema`
  - `export const MARK_ORDER = ["internal_phrase", "directive", "strong", "em", "strike", "link", "code"] as const`. This is phase 1's mark rank (outermost to innermost, the order `tree.SortMarks` sorts a text node's marks in), the marks spec order, and so ProseMirror's mark order.
  - `fromStored(doc: TreeNode): PMNode`, which is `schema.nodeFromJSON`.
  - `toStored(n: PMNode): TreeNode`, which is `n.toJSON()` with only these removed: `id: ""`, and `colspan`, `rowspan` and `colwidth` on cells (phase 1's cells have none of them). Every other attr stays, `null`-valued ones included, because phase 1's `FromMarkdown` and `NewNode` write every attr with its default (`checked: null`, `align: null`, `title: null`, `fragment: null`, …). An `attrs` object left empty is dropped.

The schema, node by node. It is phase 1's "The schema" tables exactly: the same types, content expressions, attrs and defaults. Every block has `id: { default: "" }`.

| Node | content | other attrs |
| --- | --- | --- |
| `doc` | `block*` | none (no `id`) |
| `heading` | `inline*` | `level` (default 1) |
| `paragraph` | `inline*` | none |
| `blockquote`, `note`, `internal` | `block+` | none |
| `bullet_list` | `list_item+` | `tight` (default true) |
| `ordered_list` | `list_item+` | `start` (default 1), `tight` (default true) |
| `list_item` | `block*` | `checked` (default null) |
| `table`, `table_row`, `table_header`, `table_cell` | from `tableNodes({ tableGroup: "block", cellContent: "inline*", cellAttributes: { id: {default: ""}, align: {default: null} } })`; the cells get `id` through `cellAttributes`; the `table` and `table_row` specs `tableNodes` returns each get `id: { default: "" }` added to their `attrs` (ProseMirror drops an attr its spec doesn't declare, so without it every table and row would lose its id on load), and `table_row`'s content is set to `(table_header* \| table_cell*)` | none |
| `code_block` | `text*`, `code: true`, `marks: ""` | `language` (default `""`) |
| `diagram` | `text*`, `code: true`, `marks: ""` | `alt` (default `""`) |
| `image` | atom, no content | `src`, `alt` (default null), `title` (default null) |
| `definition_list` | `(definition_term+ definition_description+)+` | none |
| `definition_term` | `inline*` | none |
| `definition_description` | `block+` | none |
| `horizontal_rule` | atom | none |
| `html_block` | atom | `raw` |
| `footnote_definition` | `block+` | `label` |

Inline nodes: `text`; `hard_break`; `footnote_ref` (atom, `label`); `inline_html` (atom, `raw`); `title_link` (atom, `href`, `title` default null, `fragment` default null; its `toDOM` shows the target page's title, as `TreeDoc` does).

Marks, in this order (`MARK_ORDER`): `internal_phrase`, `directive` (`name`, `attrs` default null), `strong`, `em`, `strike`, `link` (`href`, `title` default null, `fragment` default null), `code`.

`prosemirror-tables` adds `colspan`, `rowspan` and `colwidth` to cells, and `toStored` drops them. A merged cell can't be stored (phase 1 has no spans), so the toolbar offers no merge or split.

`toDOM` matches `TreeDoc`'s elements and classes, so the editor looks like the page.

- [ ] **Step 1: Write the failing test**

```ts
import fixture from "../testdata/every-node.json";
it("loads the Go fixture and saves it unchanged", () => {
  const doc = fromStored(fixture.doc);
  doc.check();                                   // valid against the schema
  expect(toStored(doc)).toEqual(fixture.doc);    // the round trip is exact
  const ids = (n: any, t: string): string[] => [...(n.type === t ? [n.attrs?.id] : []), ...(n.content ?? []).flatMap((c: any) => ids(c, t))];
  for (const t of ["table", "table_row", "table_header", "table_cell"]) {
    expect(ids(fixture.doc, t).length).toBeGreaterThan(0);
    expect(ids(toStored(doc), t)).toEqual(ids(fixture.doc, t)); // every table, row and cell keeps its id
  }
});
it("drops a new block's empty id", () => {
  const p = schema.nodes.paragraph.create(null, schema.text("x"));
  expect(toStored(p)).toEqual({ type: "paragraph", content: [{ type: "text", text: "x" }] });
});
it("keeps null-valued attrs", () => {
  const li = schema.nodes.list_item.create({ id: "n4" }, schema.nodes.paragraph.create({ id: "n5" }));
  expect(toStored(li).attrs).toEqual({ id: "n4", checked: null });
});
it("drops prosemirror-tables' span attrs", () => { /* a cell made by addRowAfter stores {type:"table_cell", attrs:{align:null}, content:[…]}: no id, colspan, rowspan or colwidth */ });
it("orders marks as phase 1's rank", () => {
  expect([...MARK_ORDER]).toEqual(["internal_phrase", "directive", "strong", "em", "strike", "link", "code"]);
  expect(Object.keys(schema.marks)).toEqual([...MARK_ORDER]);
});
it("keeps a two-mark run's mark order on a round trip", () => {
  const run = { type: "text", text: "x", marks: [{ type: "strong" }, { type: "link", attrs: { href: "https://x", title: null, fragment: null } }] };
  const p = { type: "paragraph", attrs: { id: "n1" }, content: [run] };
  expect(toStored(fromStored({ type: "doc", content: [p] }))).toEqual({ type: "doc", content: [p] });
});
```

- [ ] **Step 2: Run it to verify it fails**

Run: `cd web/app && npm install prosemirror-model prosemirror-state prosemirror-view prosemirror-transform prosemirror-commands prosemirror-keymap prosemirror-history prosemirror-schema-list prosemirror-tables --save-exact && npx vitest run src/books/tree/editor/schema.test.ts`
Expected: FAIL, because `schema.ts` doesn't exist.

- [ ] **Step 3: Implement `schema.ts` from the table above.**

- [ ] **Step 4: Run it to verify it passes**

Run: `cd web/app && npx vitest run src/books/tree/editor/schema.test.ts`
Expected: PASS. If the fixture round trip fails, this table departs from phase 1's "The schema" tables, which are the single source: fix this table to match phase 1.

- [ ] **Step 5: Commit**

```bash
git add web/app/package.json web/app/package-lock.json web/app/src/books/tree/editor
git commit -m "feat(books): the ProseMirror schema for book trees"
```

### Task 7: Ids through edits, and live change marks

**Files:**
- Create: `web/app/src/books/tree/editor/ids.ts`, `web/app/src/books/tree/editor/marks.ts`
- Test: `web/app/src/books/tree/editor/ids.test.ts`, `web/app/src/books/tree/editor/marks.test.ts` (both node env; prosemirror-state works without a DOM)

**Interfaces:**
- Consumes: `schema`, `fromStored`, `toStored` (Task 6).
- Produces:
  - `uniqueIds(): Plugin`: an `appendTransaction` that walks the new doc in document order. Each block whose `id` has been seen before gets `id: ""` through `tr.setNodeAttribute(pos, "id", "")`. The first occurrence keeps its id. It returns `null` when nothing repeats.
  - `stripIds(slice: Slice): Slice`: the slice with every block's `id` set to `""`.
  - `pasteIds(): Plugin`: `props.transformPasted(slice, view)` returns `view.dragging?.move ? slice : stripIds(slice)`.
  - `wordDiff(a: string, b: string): { op: "same" | "ins" | "del"; text: string }[]`: an LCS over tokens `/\s+|[^\s]+/g`, with adjacent parts of the same op merged.
  - `changeDecorations(base: TreeNode | undefined, doc: PMNode): DecorationSet`. With no `base`, it returns `DecorationSet.empty`.

`changeDecorations` works like this. Let `old = byId(base)` and `seen = set()`.

1. Walk `doc`. For each block, if `id` is `""` or not in `old`, add `Decoration.node(pos, end, { class: "change-new" })`.
2. Otherwise, if `!sameTree(toStored(node), old.get(id))`:
   - For a textblock, compare `node.textBetween(0, node.content.size, "\n", "￼")` with the base node's text, made the same way through `fromStored`. Each `ins` part becomes `Decoration.inline(start + 1 + offset, …, { nodeName: "ins", class: "change-ins" })`. Each `del` part becomes a widget at its offset that renders `<del class="change-del">text</del>`. The block gets `change-changed` when any part isn't `same`.
   - For a non-textblock, compare attrs only (children are judged on their own), and give the block `change-changed` when they differ.
3. For each id in `old` that isn't in `doc` and whose parent is still in `doc` (only the outermost deleted block), add a widget `Decoration.widget(at, renderDeleted)`. `at` is the end position of its nearest preceding base sibling still in `doc`, else the start of its parent's content. `renderDeleted` draws the base node's text struck through in `div.change-old`, or in `tr.change-old` inside a table.

- [ ] **Step 1: Write the failing tests**

```ts
// ids.test.ts
it("keeps the first id when a paragraph is split", ...)    // state with p{id:n3}"Hello world"; splitBlock at 6 → two paragraphs, ids ["n3", ""]
it("keeps ids when a row is added by copy", ...)          // addRowAfter in a table with rows n5,n6 → row ids ["n5","n6",""]; every cell of the new row has no id
it("strips ids from a pasted slice", ...)                 // stripIds(slice of p{id:n9}) → id ""
it("keeps ids for the editor's own drag-move", ...)       // transformPasted with view.dragging = {move: true} keeps n9
// marks.test.ts
it("diffs words", () => expect(wordDiff("one two three", "one 2 three")).toEqual([{op:"same",text:"one "},{op:"del",text:"two"},{op:"ins",text:"2"},{op:"same",text:" three"}]));
it("marks a new block, a changed word, and a deleted block", ...) // base [n1 "a b", n2 "gone", n3 "c"], doc [n1 "a B", n3 "c", new "d"]: change-changed on n1 with one ins "B" and one del widget "b"; a change-old widget after n1; change-new on the last block
it("marks nothing against an identical base", ...)        // DecorationSet.find() is empty
it("marks a table row the person added and nothing else", ...) // base table n5,n6; doc adds row → exactly one change-new decoration
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd web/app && npx vitest run src/books/tree/editor`
Expected: FAIL

- [ ] **Step 3: Implement `ids.ts` and `marks.ts`.**

- [ ] **Step 4: Run them to verify they pass**

Run: `cd web/app && npx vitest run src/books/tree/editor`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add web/app/src/books/tree/editor
git commit -m "feat(books): keep node ids through edits and mark changes live"
```

### Task 8: `TreeEditor`, the lazy editor component

**Files:**
- Create: `web/app/src/books/tree/editor/TreeEditor.tsx`, `web/app/src/books/tree/editor/Toolbar.tsx`
- Modify: `web/app/src/books/books.css` (editor rules: reuse `.book-editor`, `.book-editor-doc`)
- Test: `web/app/src/books/tree/editor/TreeEditor.test.tsx`

**Interfaces:**
- Consumes: `schema`, `fromStored`, `toStored` (Task 6); `uniqueIds`, `pasteIds`, `changeDecorations` (Task 7); `TreeContext` (Task 2, for `fileUrl` in the image node view).
- Produces:
  - `type TreeEditorHandle = { doc: () => TreeNode; view: () => EditorView | null }`
  - `export default function TreeEditor(props: { handle: Ref<TreeEditorHandle>; initial: TreeNode; base?: TreeNode; context: TreeContext; pages: TreePageEntry[]; refusedNode?: string; addImage: (file: File) => Promise<string>; onChange: (doc: TreeNode) => void }): ReactNode`
    - `addImage` gives the src: a path in the book.
    - `pages` feeds the link picker.
    - `onChange` is debounced 250 ms and flushed on unmount from a layout effect, as `PageEditor.tsx:74-75` does (the `useLayoutEffect` cleanup that calls `flush.current()`).
- Plugins, in order:
  1. `history()`
  2. `keymap({ "Mod-z": undo, "Shift-Mod-z": redo, "Mod-b": toggleMark(strong), "Mod-i": toggleMark(em), "Mod-e": toggleMark(code), Enter: splitListItem(list_item), Tab: goToNextCell(1), "Shift-Tab": goToNextCell(-1) })`
  3. `keymap(baseKeymap)`
  4. `tableEditing()` (no `columnResizing`)
  5. `uniqueIds()`
  6. `pasteIds()`
  7. a decorations plugin that recomputes `changeDecorations(base, doc)` on each doc change, plus `Decoration.node(…, { class: "book-refused" })` on `refusedNode`
  8. `softBreaks()`: an inline decoration `Decoration.inline(pos, pos + 1, { class: "soft-break" })` over each `"\n"` in a textblock's text (phase 1 keeps soft breaks as `"\n"`, contract note 6 there). CSS `.book-editor-doc .soft-break { white-space: normal; }` makes it show as a space, as in `TreeDoc`, while the editor keeps ProseMirror's `white-space: pre-wrap` everywhere else. The text is never rewritten, so a save keeps the `"\n"`.
- Node views:
  - `image` renders `<img src={context.fileUrl(src)} alt>` and, under it, a text input labelled "Alt text" bound to `attrs.alt` (it dispatches `setNodeMarkup` on change). Phase 2's Check refuses an image without alt, so an image added from the toolbar must be able to get one here.
  - `diagram` renders its source as code (the editable content) and, under it, the same "Alt text" input bound to `attrs.alt`. The read-only view draws the diagram with that alt (Task 2).
- The toolbar buttons have these accessible names, and each is one command:
  - "Paragraph"; "Heading 1", "Heading 2", "Heading 3" (`setBlockType`)
  - "Bold", "Italic", "Code", "Team only" (`toggleMark(internal_phrase)`)
  - "Link" (a Mantine Popover with a page `Select` that sets `page:<id>`, or a URL field)
  - "Bullet list", "Numbered list" (`wrapInList`)
  - "Note", "Team-only block" (`wrapIn`)
  - "Table" (inserts a 2×2 table with a header row)
  - "Add row after", "Delete row", "Add column after", "Delete column" (prosemirror-tables)
  - "Image" (file input, then `addImage`, then insert an `image` node)
  - "Undo", "Redo"

- [ ] **Step 1: Write the failing tests**

```ts
it("loads the page and gives it back unchanged", ...)      // handle.doc() toEqual initial (fixture doc)
it("adds a row with the toolbar, the new row without an id", ...) // put the selection in a cell via view.dispatch(TextSelection.create(...)); click "Add row after"; handle.doc() table rows' ids == ["n5","n6",undefined]
it("marks the new row as new", ...)                        // container has tr.change-new once
it("tells onChange after typing, debounced", ...)          // vi.useFakeTimers; view.dispatch(insertText); advance 250 ms; onChange called once
it("outlines the refused node", ...)                       // refusedNode "n3" → [data-node... ] element has class book-refused
it("shows a soft break as a space and saves it unchanged", ...) // initial paragraph "a\nb": the "\n" sits in span.soft-break (white-space normal); no <br>; handle.doc() toEqual initial
it("edits a diagram's and an image's alt text", ...)       // type "Flow" into the diagram's "Alt text" input → handle.doc()'s diagram has attrs.alt "Flow"; the same for the image
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd web/app && npx vitest run src/books/tree/editor/TreeEditor.test.tsx`
Expected: FAIL

- [ ] **Step 3: Implement.** Create the `EditorView` in a `useLayoutEffect` on a `div.book-editor-doc.book-doc` and destroy it on cleanup. `handle.doc()` returns `toStored(view.state.doc)`.

- [ ] **Step 4: Run them to verify they pass**

Run: `cd web/app && npx vitest run src/books/tree/editor`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add web/app/src/books/tree/editor web/app/src/books/books.css
git commit -m "feat(books): the tree page editor"
```

### Task 9: The edit session, saving whole goal pages

**Files:**
- Create: `web/app/src/books/tree/useTreeEdit.ts`, `web/app/src/books/tree/TreeEditPage.tsx`
- Modify: `web/app/src/books/tree/TreeView.tsx` (edit mode; `PageMenu` add and remove), `web/app/src/books/tree/TreeRequestPanel.tsx` (Edit, Save, Cancel, conflict, refusal; same copy as `RequestPanel.tsx:106-135`)
- Test: `web/app/src/books/tree/useTreeEdit.test.ts` (node env, pure helpers), `web/app/src/books/tree/TreeEditing.test.tsx`

**Interfaces:**
- Consumes: `TreeEditor`, `TreeEditorHandle` (Task 8, through `lazy(() => import("./editor/TreeEditor"))`); `editTreeRequest` (Task 3); `TreeBookPage.goal`, `.base` (Task 1); `sameTree` (Task 2); `PageMenu` (`books/edit/PageMenu.tsx`); `RequestRefused` (`books/api.ts`).
- Produces:
  - `type TreeDraft = { page: TreePage; loaded: TreeNode; doc: TreeNode; base?: TreeNode }`. `page` is the goal page as loaded, and `loaded` is its doc as the editor first gave it back.
  - `type TreeSession = { id: string; version: number; after: string[]; drafts: Map<string, TreeDraft>; files: Map<string, AddedFile>; keep: Set<string> }`. `drafts` is keyed by page id, and `files` by path under the books. `AddedFile` (`{ data: string; url: string }`) is declared here, as `books/edit/session.ts` declares its own: the tree view doesn't import the marks session, which phase 6 deletes. `keep` holds the page ids the person chose to keep as shown (Task 4's "Keep the page as shown"), which settles their stale edits.
  - `treeImagePath(book: string, name: string, taken: (path: string) => boolean): { path: string; src: string }`. `path` is `"<book>/images/<file>"` and `src` is `"images/<file>"`. The name is made safe as `imagePath` (`session.ts:118`) does.
  - `saveBody(s: TreeSession): BookRequestEdit | undefined`. `pages` holds every draft where `!sameTree(doc, loaded)` or whose page id is in `keep`, as `{ ...page, doc }`. `edits` holds an `add-file` for each added file whose `src` an `image` node in any draft still holds. `ops` is `[]`. It is `undefined` when `pages` and `edits` are both empty.
  - `type TreeEditing = ReturnType<typeof useTreeEdit>` (not `TreeEdit`, which is the generated edit-op type), with `{ session, gen, handle, saving, refused, conflict, dirty, start(r: TreeBookRequest), cancel, draft(pageID, make), edited(pageID, doc), save, addPage(book, path, title), removePage(pageID), writeAfter(id), keepPage(pageID), reload }`. `keepPage` starts the session if it isn't started, opens the page's draft from its goal (`GET …/books/pages/{pageID}?v=<id>`) if there is none, adds the id to `keep`, and sets `dirty`.
  - `type TreeRefused = { message: string; page?: string; node?: string }`. `page` and `node` come from the refusal's first finding that has them.
  - `addPage` sends `ops: [{ op: "add-page", path: "<book folder>/<path in book>.md", text: "# <title>\n" }]` together with the current `saveBody`, then restarts the session. It goes through phase 4's `add-page` op, not a raw `tree.Edit`, because the op is what gives the page its id, its label (`books.PageLabel`) and its heading an id (`settleIDs`); a raw `add-page` edit with no page id, `book` or block ids is refused by `tree.Apply`.
  - `removePage` sends `ops: [{ op: "remove-page", page: <page id> }]` in the same way; the op fills the edit's `Base` (`PageHash`).

Behaviour, as `useEdit` (`books/edit/useEdit.ts:15`) does today:
- Save sends one `editTreeRequest` and ends the session on success.
- A 409 with a version sets `conflict`, keeps the drafts, and Reload restarts from the request as Jam has it.
- A 409 with no version whose findings include `code === "stale"` keeps the drafts, refetches the request so the panel lists the stale changes (Task 4), and sets `refused` to "Some of this request's changes no longer apply: drop them or keep their pages as shown, then save again."
- Any other refusal sets `refused`, and the editor outlines `refused.node`.
- An edit after a refusal on that page clears it.
- A page the request adds opens with no `base` and the note "This request adds this page: it's all new."

- [ ] **Step 1: Write the failing tests**

```ts
// useTreeEdit.test.ts (node env)
it("sends only the pages that changed", ...)              // two drafts, one changed → body.pages has one page, its id kept
it("sends an added image only while a page still shows it", ...)
it("sends nothing when nothing changed", () => expect(saveBody(session)).toBeUndefined());
// TreeEditing.test.tsx (serveTree; the lazy editor loads in jsdom)
it("edits a request and saves its whole goal page with ids kept", ...)
  // Edit → editor shows goal; add a row (toolbar) → Save → posted[0].body: {version: 3, pages: [page p2]}
  // the posted doc deep-equals goal.doc except one extra table_row with no id; collect every attrs.id in it: no duplicates (Review Focus 1, 2 of the roadmap)
it("a 409 keeps the draft and offers Reload", ...)        // edit answers 409 {version: 4} → alert "Someone else saved this spec"; Reload → GET request again, editor restarts
it("shows a refusal at its node", ...)                    // 422 with findings [{level:"error", page:"p2", node:"n7", message:"…"}] → message in panel; element for n7 has class book-refused
it("adds a page and opens it", ...)                       // PageMenu add "new-thing", "New thing" in book help → body.ops[0] {op:"add-page", path:"help/new-thing.md", text:"# New thing\n"}; body.edits has no add-page
it("removes a page", ...)                                 // PageMenu remove on p2 → body.ops[0] {op:"remove-page", page:"p2"}
it("cancels without sending", ...)
it("a stale refusal lists the stale changes", ...)        // edit answers 409 {findings: [{code:"stale", page:"p2", node:"n7"}]} (no version) → drafts kept; GET request again; panel shows "Drop this change" for n7
it("keeping a page resends it whole", ...)                // stale finding on p2, no draft of p2: "Keep the page as shown" → Save → posted body.pages has p2 with its goal doc unchanged
// useTreeEdit.test.ts
it("sends a kept page even when unchanged", ...)          // session.keep has p2, its draft unchanged → body.pages has p2
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd web/app && npx vitest run src/books/tree`
Expected: FAIL

- [ ] **Step 3: Implement `useTreeEdit` and `TreeEditPage`.** `TreeEditPage` is the analogue of `EditPage.tsx`: it makes the draft from `useTreePage(p, id, request.id)` as `{ page: goal, loaded: goal.doc, doc: goal.doc, base: base?.doc }`, renders the lazy `TreeEditor` in `Suspense`, and puts the panel beside it. Wire them into `TreeView` and `TreeRequestPanel`.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `cd web/app && npx vitest run src/books && npx tsc --noEmit`
Expected: PASS

- [ ] **Step 5: Check that the editor stays out of the initial bundle**

Run: `cd web/app && npm run build && npm run size && grep -L prosemirror dist/assets/index-*.js`
Expected: size-budget passes for both areas, and `grep -L` prints the entry file, which holds no `prosemirror`.

- [ ] **Step 6: Commit, and open PR 5b**

```bash
git add web/app/src/books
git commit -m "feat(books): edit tree pages and save whole goal pages"
```

Run `just app-check`. Expected: PASS. Then open PR 5b.

---

## PR 5c: the status card, the work page, the manual, shots and docs

### Task 10: Changes on the status ticket card and the work page

**Files:**
- Modify: `web/app/src/status/TicketCard.tsx:11-42`, `web/app/src/work/WorkPanel.tsx` (the Spec section of `WorkPanel`, under the spec's `Item`)
- Test: `web/app/src/status/StatusPage.test.tsx`, `web/app/src/work/WorkPage.test.tsx`

**Interfaces:**
- Consumes: `ChangeList`, `changeHref` (Task 4); `StatusTicket.changes`, `StatusTicket.specUrl` (Task 1); `WorkSpec.changes`, `WorkSpec.url`.
- Produces:
  - In `TicketCard`, after "Book pages": when `t.changes.length > 0`, a `div.kv` "Changes" followed by `<ChangeList changes={t.changes} href={(c) => changeHref(t.specUrl, c)} label="Changes" />`.
  - In `WorkPanel`, under the spec's `Item`: when `u.spec.changes.length > 0`, `<ChangeList changes={u.spec.changes} href={(c) => changeHref(u.spec!.url, c)} label="Spec changes" />`.
  - With no changes (every marks project), neither shows anything new.

- [ ] **Step 1: Write the failing tests**

```ts
// StatusPage.test.tsx
it("lists a ticket's spec changes on its card, each opening the Books view at its node", ...)
  // ticket with specUrl "/app/user/p/jam/books?v=COV-1", changes [{page:"p2",node:"n9",kind:"added",line:'added row "Blocked" to the table under Statuses'}]
  // card list "Changes" has that line; its href "/app/user/p/jam/books/-/p2?v=COV-1#n9"
it("shows no Changes on a ticket without them", ...)
// WorkPage.test.tsx
it("lists the spec's changes under it", ...)               // list "Spec changes" has the line, linked as above
```

- [ ] **Step 2: Run them to verify they fail**

Run: `cd web/app && npx vitest run src/status src/work`
Expected: the new tests FAIL; the existing ones pass.

- [ ] **Step 3: Implement both.**

- [ ] **Step 4: Run them to verify they pass**

Run: `cd web/app && npx vitest run src/status src/work`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add web/app/src/status web/app/src/work
git commit -m "feat(status): a spec's changes on the ticket card and the work page"
```

### Task 11: Serving the embedded help export at `/app/manual/`

**Files:**
- Modify: `internal/jam/uiassets/uiassets.go:42-62`, `internal/jam/appui/manual.go`, `internal/jam/appui/mux.go:56-61`
- Test: `internal/jam/appui/manual_test.go`, `internal/jam/uiassets/uiassets_test.go`

**Interfaces:**
- Produces:
  - `uiassets.ManualBook() ([]byte, bool)` reads `manual/book.json` from the embedded FS. It is the `PublicBookExport` JSON that phase 6's release build will write there.
  - `uiassets.ManualBuilt()` is true when `index.html` or `book.json` is present.
  - `appui.manualTree(book []byte, app fs.FS, brand string) (http.Handler, error)` parses the export once and decodes its `files`. It serves:
    - `GET /app/manual/book.json`: the bytes, `Content-Type: application/json`, `Cache-Control: no-store`
    - `GET /app/manual/files/{path...}`: a decoded file, with `jam.SafeFileHeaders(h, mime.TypeByExtension(ext), base)`, or 404
    - every other path under `/app/manual/`: `webapp.Handler(webapp.Config{Prefix: "/app/manual/", FS: app, Name: "the Jam app", Head: HeadMeta, Bootstrap: func(*http.Request) (any, error) { return manualBoot{Brand: brand}, nil }})`
  - `type manualBoot struct { Brand string \`json:"brand"\` }`
  - `Deps.ManualBook []byte` (nil means `uiassets.ManualBook()`). `Handler` mounts `manualTree` behind `d.Gate.Wrap(RequireSignedIn(…))` when the export is present, and today's `manualHandler` otherwise. `d.Shell.Manual` is true in both cases.
  - A malformed `book.json` is a startup error from `manualTree`. `Handler` then logs it and falls back to `manualHandler`.

- [ ] **Step 1: Write the failing tests**

```go
func TestManualTreeServesTheExport(t *testing.T)      // book.json 200 application/json, body as given
func TestManualTreeServesFiles(t *testing.T)          // files/images/a.png → 200 image/png inline, sandbox CSP; files/../x → 404; files/nope.png → 404
func TestManualTreeServesTheApp(t *testing.T)         // /app/manual/projects/change-a-book → 200 text/html with `"brand":"Acme"` in the bootstrap; /app/manual/assets/x.js → 404
func TestManualTreeRefusesBadJSON(t *testing.T)       // manualTree([]byte("{"), …) → error
func TestManualFallsBackToTheStaticSite(t *testing.T) // Deps{ManualBook: nil, Manual: MapFS{index.html}} → today's behaviour (TestManualPaths still passes)
```

- [ ] **Step 2: Run them to verify they fail**

Run: `GOPROXY=direct GOSUMDB=off GOFLAGS=-mod=mod go test ./internal/jam/appui/ ./internal/jam/uiassets/ -run Manual`
Expected: FAIL

- [ ] **Step 3: Implement.**

- [ ] **Step 4: Run them to verify they pass**

Run: `GOPROXY=direct GOSUMDB=off GOFLAGS=-mod=mod go test ./internal/jam/appui/ ./internal/jam/uiassets/`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/jam/uiassets internal/jam/appui
git commit -m "feat(manual): serve the embedded help export at /app/manual/"
```

### Task 12: Rendering `/app/manual/` in the web app

**Files:**
- Modify: `web/app/src/main.tsx` (a third area)
- Create: `web/app/src/manual/start.tsx`, `web/app/src/manual/ManualApp.tsx`, `web/app/src/manual/manual.css`
- Test: `web/app/src/manual/ManualApp.test.tsx`

**Interfaces:**
- Consumes: `TreeDoc`, `TreeContext` (Task 2); `treeNav` (Task 3); `PageTree`; `PublicBookExport` (types.ts, the userui mirror from Task 1).
- Produces:
  - In `main.tsx`: `if (location.pathname.startsWith("/app/manual/")) void import("./manual/start").then((m) => m.start(root));`. It is a lazy chunk, like admin.
  - `start(root: HTMLElement): void` reads `#jam-bootstrap` as `{ brand: string }` and renders `ManualApp` inside `MantineProvider` and `QueryClientProvider`, with a browser router whose basename is `/app/manual`.
  - `export function ManualApp(): ReactNode`, with routes `/` (the start page: the first page the nav lists) and `/*` (a page by its path in the book, without `.md`).
    - It loads `GET /app/manual/book.json` once (`staleTime: Infinity`).
    - The left side is `PageTree` from `treeNav(book, pages, new Map())`.
    - The middle is `TreeDoc`, with `pageHref(page, node)` giving `/app/manual/<path without .md>[#node]` for a page in the export and `undefined` otherwise, `pageTitle(page)` giving that page's title, `fileUrl(src)` giving `/app/manual/files/<src>`, and no `pointAt`.
    - The document title is `<page title> · <book title>`.
    - An unknown path shows "No such page in the manual."

- [ ] **Step 1: Write the failing tests**

```ts
// MSW: GET /app/manual/book.json → a PublicBookExport with two pages (p1 start "Welcome", p2 "projects/change-a-book.md" linking page:p1#n2 and page:p404)
it("shows the start page and the nav", ...)               // heading "Welcome"; navigation "Pages" lists both titles
it("opens a page by its path", ...)                       // initial /projects/change-a-book → its h1
it("links to another page of the manual at its node", ...) // <a href="/app/manual/#n2"> (start page path "")
it("shows a link to a page left out of the export as broken", ...) // span.broken-link
it("loads images from the manual's files", ...)           // img src "/app/manual/files/images/a.png"
it("says when a page isn't there", ...)
```

`ManualApp` takes an optional `router` for the test (a memory router), so the test needn't touch `location`.

- [ ] **Step 2: Run them to verify they fail**

Run: `cd web/app && npx vitest run src/manual`
Expected: FAIL

- [ ] **Step 3: Implement.**

- [ ] **Step 4: Run them to verify they pass, and check the budget**

Run: `cd web/app && npx vitest run src/manual && npm run build && npm run size && grep -rnE 'from "(\.\./)+(render|edit)/|from "\./(nav|version)"' src/books/tree src/manual src/books/ChangeList.tsx src/books/PageTree.tsx src/books/VersionSwitch.tsx | grep -vE 'render/path"|edit/PageMenu"|src/books/tree/.*from "\./nav"'`
Expected: PASS, with the budget unchanged (the manual is a lazy chunk), and the grep prints nothing: the tree view and the manual reach no marks-view module, directly or through `books/nav.ts` or `books/version.ts` (`tree/nav.ts`, the tree's own, is allowed), so neither loads unified or remark, and phase 6's PR 6j can delete them.

- [ ] **Step 5: Commit**

```bash
git add web/app/src/main.tsx web/app/src/manual
git commit -m "feat(manual): render /app/manual/ from the help export with the Books renderer"
```

### Task 13: Shot mocks for a tree project

**Files:**
- Modify: `web/app/src/shots/mocks.ts` (the `mocks` map at :685 and the `statusTicket` helper at :664)
- Modify: `web/app/src/books/tree/fixtures.ts` (export `treeShotView`, `treeShotPages`, `treeShotRequest` for project `acme-tree`)
- Test: `web/app/scripts/shot.test.mjs` (existing; it must still pass)

**Interfaces:**
- Produces mock keys:
  - `GET /app/user/api/projects/acme-tree/books`
  - `GET /app/user/api/projects/acme-tree/books/pages/<pageID>?v=next`, `?v=COV-1000`
  - `GET /app/user/api/projects/acme-tree/books/requests/COV-1000`
  - `GET /app/user/api/manual-preview` is **not** added. The manual has no shot in this phase.
- One `acmeStatus` ticket (`COV-1006`) gains `specUrl: "/app/user/p/acme-tree/books?v=COV-1000"` and two `changes`. `statusTicket(...)` gives `changes: []` and `specUrl: ""` by default.
- The marks mocks for `acme` (the help screenshot `help/projects/change-a-book.md`, `images/books-edit.png`) are unchanged. That screenshot is retaken in phase 6, when cove switches.

- [ ] **Step 1: Add the fixtures and mocks.**

- [ ] **Step 2: Check them**

Run: `cd web/app && npx tsc --noEmit && node --test scripts/shot.test.mjs && npx vitest run src/books`
Expected: PASS

- [ ] **Step 3: Check the shot by hand**

Run: `just manual-shot user/p/acme-tree/books/help/concepts/books?v=COV-1000 --selector .books-view --out /tmp/tree-books.png`
Expected: the image shows the page with green, orange and struck-through marks and the "Changes" list in the panel.

- [ ] **Step 4: Commit**

```bash
git add web/app/src/shots/mocks.ts web/app/src/books/tree/fixtures.ts
git commit -m "test(shots): mocks for a tree project's Books view"
```

### Task 14: Docs, through a Jam request

**Files:**
- Modify (by `book_export`): the copies under `metafore/books/` of the pages the request changes

Steps:

- [ ] **Step 1: Create the request.** Call `request_create` on this phase's work item, with title "The Books view on the block model" and changelog "On a project on the block model, the Books view renders and edits page trees, specs list their changes, and the manual renders from Jam's export."

- [ ] **Step 2: Edit the owner pages with `request_edit`.** Find each page with `book_pages` first.
  - `architecture/usage/jam/books-view.md`:
    - "Rendering": on a project on the block model, pages render from tree JSON (`TreeDoc`). The marks come from the server's overlay: `change-new`, `change-changed`, `change-old` and `change-moved` on blocks (the four values of `attrs.change`), and `ins.change-ins` / `del.change-del` on words. Every pointable block carries `data-node`. A link names a page id and shows as broken when the page isn't in the version shown.
    - "Routes and the tab": `books/-/<page id>` opens a page by id and rewrites the URL to its path.
    - "Editing": the ProseMirror editor, a lazy chunk, edits the request's goal page with marks against its base as you type, and Save sends whole goal pages with ids kept. A block you create has no id until the server gives it one. Splitting a block leaves the id on the first part. A paste carries no ids, except a drag inside the page, which is a move. Write after is offered for each conflicting request. A refusal outlines its node. A change that no longer applies, because another request landed on the same words, is listed in the panel with a link to its node: "Drop this change" removes it (also on a building request), and "Keep the page as shown" resends that page whole on the next save; until each is settled, saving is refused.
    - "With the status page": pointing names node ids.
    - Marks projects: unchanged until the switch.
  - `architecture/usage/jam/status-page.md`, "Board": the pointing line is `<request> <book>/<path>#<first>[..<last>] "<text>"` on a project on the block model, and lines on the others. "The page": the ticket card lists its spec's changes, each opening the Books view at the node.
  - `architecture/usage/jam/specs.md`: the work page lists the spec's changes under it, each linked to its node. On the status card and the work page, a change links by page id, so a renamed page still opens.
  - `architecture/usage/jam/books.md`, "The books API": `requests[].added`; the page view's `goal` and `base`; one edit body with `pages`, `edits` and `after`; `StatusTicket.specUrl`.
  - `architecture/manual.md`, "Building": when the binary embeds `manual/book.json` (the help book's export), `/app/manual/` renders it with the Books view's renderer, as a lazy area of the app, and serves its images from `/app/manual/files/`. Without the export, the static site is served as today, until phase 6.
  - `architecture/web-app.md`: the third area, `/app/manual/`, and that the ProseMirror editor is a lazy chunk.
  - `help/projects/change-a-book.md`: no change in this phase. Its screenshot and steps change in phase 6, when cove switches.

- [ ] **Step 3: Propose the request, and fix its Check findings.** Use `request_propose`, then `request_read`. Expected: Check state ready.

- [ ] **Step 4: Export the request into the checkout**

Run (the tool): `book_export` with `dir: /home/agent/workspace/cove` and `request: <this work item's key>`.
Expected: only the pages above, and their `.manifest` lines, change under `metafore/`.

- [ ] **Step 5: Commit, run the gate, and open PR 5c**

```bash
git add metafore
git commit -m "docs(books): the Books view, status card, work page and manual on the block model"
```

Run: `just app-check && GOPROXY=direct GOSUMDB=off GOFLAGS=-mod=mod go test ./internal/jam/... ./internal/books/...`
Expected: PASS. Then open PR 5c.

---

## Contract notes

1. **JSON tags: resolved.** Phase 3 tags `books.TreeBook`, phase 4's userui mirrors `TreeBook` and `TreeBookRequest` are camelCase, and phase 4's `TreeBookRequest` carries `unit` (roadmap Wire).
2. **The TS type names are phase 4's:** `TreeBooksView`, `TreeBookPage`, `TreeBookRequest`, `BookRequestEdit`, `TreePageEntry`, `TreeRequestEntry`. `jam.PublicBookExport` lives in package `jam`, so it is never generated; Task 1 adds a userui mirror `PublicBookExport` to `apitypes.go` for the manual.
3. **Added to the contract (Task 1):** `TreeRequestEntry.added`; `TreeBookPage.goal` and `.base`; the userui `PublicBookExport`; `StatusTicket.specUrl`. `TreeBookPage.page` stays as phase 4 defines it (phase 4 contract note 7: for a page only the version has, the version's page). Without `added`, the nav can't list or route to a page a request adds, because `TreeBooksView.pages` is as-is only. Without `goal` and `base`, the editor would have to undo the overlay's marks client-side, and the overlay can't give back the attributes a request changed. Nothing is added to `BookRequestEdit`: phase 4 already takes `ops`, `edits` and `pages` in one body, and the editor sets `after` with the `fields` op.
4. **Attribute equality:** phase 1 writes every attr with its default, `null`-valued ones included, so a stored tree's JSON equals ProseMirror's `toJSON` (phase 1, "The schema"). `toStored` keeps every attr and drops only the empty `id` of a block the editor created and `prosemirror-tables`' `colspan`/`rowspan`/`colwidth`. `sameTree` still treats an absent attr as `null`, so a tree from an older writer compares equal. Task 6's round trip over the Go fixture enforces this.
5. **Inline normal form:** ProseMirror merges adjacent text nodes with the same marks and orders marks by the schema. `MARK_ORDER` is phase 1's rank (internal_phrase, directive, strong, em, strike, link, code), the order `tree.SortMarks` sorts in, so an untouched paragraph with two marks saves exactly as stored and `Diff` sees no edit. Task 6's fixture test (which holds a two-mark run) catches a mismatch.
6. **The schema is phase 1's.** Task 6's table copies phase 1's "The schema" tables: `doc` is `block*`; `list_item` is `block*`; `definition_list` is `(definition_term+ definition_description+)+`; `bullet_list`/`ordered_list` have `tight`; `link` and `title_link` have `fragment`; `code_block.language` defaults to `""` and `image.alt` to `null`; `diagram.alt` defaults to `""` (the fence's `alt="…"`); `title_link` is an inline atom; `code_block` and `diagram` hold their source as a text child; `html_block` and `inline_html` keep `attrs.raw`; cells hold `inline*`; a whole-page overlay marks `doc.attrs.change`. When phase 1's tables change, Task 6's table and Task 2's rules follow them; this plan never changes phase 1's schema.
7. **Page adds and removes go through phase 4's ops.** `tree.Edit` has `Book`, and `tree.Apply` wants an `add-page` edit to carry a page id, `Book`, a `Path` in the book, a label, and block ids, and a `remove-page` edit to carry `Base` (phase 2). Phase 4 passes direct `edits` to `tree.Apply` unchanged. So the editor sends `{op: "add-page", path: "<book folder>/<path>.md", text}` and `{op: "remove-page", page}` in `ops`, where phase 4's `applyTreeOps` fills all of that in. Direct `edits` carry only `add-file`.
8. **Pointing by id: resolved.** Phase 1's `ToMarkdown` with `IDs` tags every block (roadmap decision 8), so every `POINTABLE` type's id shows in `book_read`; `POINTABLE` stays a subset (a list item, not its first paragraph).
9. **Libraries: resolved.** The roadmap's stack now lists `prosemirror-commands`, `prosemirror-keymap` and `prosemirror-history` too (Task 6).
10. **What's left out:** the editor drops two things MDXEditor has today, per-block Undo buttons and locked blocks. History undo covers the first. For the second, a tree edit can't damage another request's marks, so the server's Check (conflicts, Write after) replaces locking. `VersionSwitch`'s "Left out" note shows nothing on tree projects, because `TreeBooksView` doesn't say which requests the overlay left out. Phase 4 could add `left` to `TreeBookPage` later.
