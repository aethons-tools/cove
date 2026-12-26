# Books as a block tree, requests as edits — design

Issue: COV-1017.
Agreed with the user in chat on 2026-12-23.
Builds on the protophor-in-Jam design (`2026-12-21-protophor-in-jam-design.md`)
and on specs (COV-977, COV-978: a request is a work item's spec, gated by approval).
Replaces the Markdown-and-marks format inside Jam (and protophor's anchors format, which it replaced).

## Intent

A request (a work item's spec) should be a clear delta to the books:
small enough to see at a glance, exact enough to agree on,
and precise enough for an implementer to build from.

Today it isn't. Pages are Markdown, and a request is marks in the page text
(`:::mf-ins{req=…}` around added blocks, `:mf-del[…]{req=…}` around removed text) plus a `request.yml` of its fields (`anchors.MarkRequest`).
(The earlier protophor format, anchors in the page text plus slots in `request.yml`, survives only as input to a one-time conversion.)
The editor (MDXEditor) saves whole pages, and the `page` op (`internal/books/anchors/diff.go`)
recovers the request by an LCS over **top-level blocks**, comparing tables and code exactly.
So adding one row marks the whole table changed, one word marks the whole paragraph,
and the editor's re-serialising (table padding, escapes) turns unchanged text into changes.
A request's change is still worked out afterwards from two copies of the page, and a mark can't wrap a table row on its own, so no diff could do much better within this format.
Reviewers can't see the real change, and implementers can't tell what to build.

The books are now Jam's data. Nobody edits them by hand, and the git copy exists only so agents can read them.
The team and customer manual sites are being deprecated: all reading happens in the Jam UI.
So nothing holds us to Markdown as the storage format.

## How the user works with a request

1. **Briefing, on the status page.** The user sorts work by area and status.
   A work item's card shows its id, title, status, work log and **a list of changes**,
   one line each ("*Status page*: added row "Blocked" to the status table").
   This is for briefing, not review.
2. **Review and collaboration, in the books.** The user opens the spec and reads the pages
   as they will be, with the changes highlighted. Discussion happens here.
   Sometimes the user types changes directly, and sometimes they ask an agent to make them.
3. **Implementation.** An approved spec gates its work item.
   The implementer is handed the list of changes, the pages with the changes marked, and the work log.
4. **Landing.** The request's changes become the books' as-is text when its work is done
   (the unit is done, or its pull request merges), as today.

## Goals

- A request **is** its list of edits: block-level and inline, each small and exact.
  Nothing about the delta is worked out afterwards from two copies of a page.
- Every block, list item, table row and table cell has a **stable id** that survives edits, moves and renames.
- People (in the editor) and agents (through tools) produce **the same kind of edit**.
- The change list, the highlighting, and the implementer's briefing all come straight from the stored edits.
- Two requests that touch different blocks never conflict. Two that touch the same block conflict
  only where they actually overlap, and say so precisely.
- The git copy of the books (`metafore/`), `book_export`, `book_import`, the manifest following,
  and the team site are **removed**. The help manual built into the binary stays: Jam publishes the help book's export, and the release embeds it.
- Book checks (links resolve, images have alt text, and the rest of today's Check) run in Jam
  and gate **approval**, not CI.

## Non-goals

- Threaded comments attached to a change or block. The ids make them possible later; they're not in this project.
- Real-time co-editing of one request by several people at once. One editor saves at a time, as today (versioned edits, refused when stale).
- A "Released" version of the books. The Jam UI shows as-is (NEXT), GOAL, and a single request, as `version.ts` does today.
- Changing the status map (`map.yml` content) beyond where it's stored.

## Anti-goals

- A delta that is bigger than the edit the person made, for any edit the editor offers.
- A format agents can't read and write easily. Agents must keep a plain Markdown reading of any page and spec.
- Losing content or open requests in the move.

## Constraints

- Jam's store is Postgres (`internal/jam/pgstore_books.go`, migrations `0039`–`0042`). The books and requests are per project, for every project in Jam, not only cove.
- Specs (COV-977) stay: a request is on a unit, its approval gates the unit and those under it, and its lifecycle is draft → proposed → approved → building → applied (or removed).
- Request edits are versioned, and a stale edit is refused (409), as today.
- The web app is React 19 + Vite. Pages render in the Books view (`web/app/src/books/`).
- Agents reach the books through the studio agent's MCP tools (`cmd/jam-studio-agent/mcp_books_*.go`) and Jam's squawks (`internal/jam/squawks_books_*.go`).

## Approaches

**A. Keep Markdown, sharpen the diff.** Diff inside tables, lists and paragraphs; normalise every page through the editor's serialiser once; add row- and item-level anchors.
Cheapest, but changes are still inferred from two texts, so moves and repeated rewording still come out wrong, and table rows need a new anchor syntax.

**B. Pages as a block tree with stable ids; a request is a list of edits.** (Chosen.)
The delta is what is stored, not what is reconstructed. It's the biggest build: it replaces most of `internal/books/anchors`
and the editor, and needs a one-time conversion.

**C. Markdown with hidden block ids.** Ids make the diff match blocks exactly, but changes are still inferred,
and the editor has to carry ids it doesn't know about.

The user chose B. Hand-editing is gone, the git copy is optional, and B is the only option where the spec is the delta.

## Design

### The page model

A book keeps its metadata (name, title, label, nav order, internal areas) as data, not `book.yml` and `nav.md`.

A page is a record: a stable **page id**, its path (for display and URLs; renaming it doesn't change the id),
its front-matter fields (`internal`, `normative`, `summary`, `read_when`, …) as typed fields, its title, and a **tree of nodes**.

A node has an id (unique in the project, never reused), a type, attributes, and either child nodes or inline content.
Node types cover what the books use today: heading, paragraph, list and list item, table, table row, table cell,
code block, mermaid diagram, image, note, internal (team-only) block, definition list, term and description, thematic break.
Inline content is text runs with marks: emphasis, strong, code, link, the internal (team-only) phrase.

A **link** targets a page id and, optionally, a node id, never a path, so renaming or moving a page breaks no links.
Images and attachments are files with ids, stored as today.

My call: the tree's shape follows the ProseMirror document model (a schema of node and mark types),
so the editor and the store share one schema, and the server validates every saved tree against it.

### Requests as edits

A request keeps what it has today (id, unit, title, changelog, after, lifecycle, version) and, in place of anchors and slots, **a list of edits**:

| Edit | Says |
| --- | --- |
| insert | insert node N (with its subtree, fresh ids) under parent P, after sibling S (or first) |
| delete | delete node N (and its subtree) |
| move | move node N under parent P, after sibling S |
| text | replace the inline content of node N, given as the runs before and after, with the change marked within |
| attrs | set attributes of node N (a heading's level, a code block's language, a cell's alignment) |
| add page / remove page / move page | a page, by page id |
| front | set or clear a page's front-matter field |
| add file | an image or attachment |

Each edit records what it was written against (the node's content hash or version), so landing can tell when the base moved under it.

A request's **goal** version of a page is the as-is page with the edits of the requests in its `after`, then its own, applied.

A request records the as-is revision it was last written against.
A save recomputes the request's whole edit list against that base (the as-is tree at that revision, plus its `after` requests), replacing the list:
the list is always "this request versus its base", never a log of saves.
When another request lands, the base doesn't move silently: the request's edits are rebased onto the new as-is only when they still apply cleanly (see Conflicts and landing), and the ones that don't are `stale` decisions shown in the editor.

My call: the editor doesn't log keystrokes. On save it sends its tree, with ids intact.
The server works out the edits by **comparing trees by id**: nodes added, removed or moved by id, and a word-level diff inside each text node whose content changed.
Because ids are stable, this is exact, not a guess, and it's one code path for the editor and for agents sending whole pages.
Agents can also send edits directly.

My call: a whole page an agent sends as Markdown must carry every existing block's id (`{#n123}`, as `book_read` gives it).
A block without an id is new, so it's an insert; an id that's missing is a delete. There is no matching by content when saving.
So the Markdown parser stays (for agents and the conversion), but the content-matching diff is used only by the conversion.

### The change list

Each edit, or a run of edits on one node, summarises to one line from the data: the page title, what kind of node, and a short identifying text
("added row "Blocked" to the table under *Statuses*", "reworded a paragraph under *Zoom*", "new page *Telling agents what they need to know*").
The status page's work item card and the books' request panel show this list, and clicking a line opens the books at that node.

### Highlighting and review

The Books view renders a request's goal version with its edits marked: inserted blocks, deleted blocks shown struck through, and inline word-level insertions and deletions.
The editor opens on the same goal version, so the user edits in place, and the marks update as they type.

### Agents

- `book_read` returns a page as Markdown, as today, optionally with a request's edits shown as marks, and with each node's id available so an agent can target it.
  My call: ids appear as a compact attribute after each block (for example `{#n123}`), only when the agent asks for them.
- `request_edit` takes the edits in the table above, addressed by node id, and keeps today's convenience forms (`change`, `insert`, `delete` by finding text) by resolving the text to node ids on the server.
- A new tool, or a field on `request_read`, returns the change list and the pages with the edits marked: the implementer's briefing.

### Conflicts and landing

- Two requests' edits conflict only when they touch the same node: both change its text in overlapping words, or one deletes a node the other edits.
  A request that edits text another open request adds names it in `after`, as today.
- A request lands when its unit is done, by the existing unit-done path (`books_requests.go`, the `WatchUnits` apply). That's the only trigger.
  A pull request merging lands nothing by itself, since nothing in the pull request carries the books any more; a unit goes done when its work merges, as today.
  The move from approved to building stays as COV-977 made it (the first item under the spec starts).
  Its edits are applied to the as-is tree. An edit whose base moved since it was written, and that still applies cleanly (different words, a node that still exists), applies.
  One that doesn't is a `stale` decision, as today, and stops the landing until someone settles it.

### Checks in approval

Today's Check findings (broken links, missing alt text, invalid front matter, conflicts, stale edits) run in Jam on every request edit, as now,
and a request with an error can't be approved or move to building.
Many of today's checks become impossible by construction: a link to a page id can't dangle unless the page is removed, and removing a page checks for links to it.

### Removals

Once the conversion has run for every project:

- `metafore/` in cove and the `books.copies` configuration; `book_export` and `book_import`, their squawks and MCP tools.
- The manifest following and merge checks in `internal/jam/books_apply_merge.go`, and `books_copy_cursors`.
- `internal/books/anchors` and the client-side apply in `web/app/src/books/render/`, except what the conversion needs.
- The team site (`.github/workflows/manual-site.yml`), `third_party/protophor/`, `protophor.yml`, and the gate's books jobs: the docs audit and Vale (decided with the user; Vale may come back later as an approval check, as a follow-up).
- The project docs that describe the old flow (book_export steps in `pull-requests.md`, the protophor skill's use in cove).

### The built-in help manual

Every Jam installation serves the help book at `/app/manual/`, embedded in the `jam` binary (`scripts/manual.sh`, `uiassets.go`), including installations that don't hold cove's books.
That stays (decided with the user): the release build embeds cove's help book from Jam, as it embeds the build from `metafore/books/help/` today.

Decided while planning (roadmap decision 9):

- **The export is tree JSON**, not Markdown: the book's settings, its pages as stored, and its images, with team-only content removed (internal pages and areas, `internal` blocks, `internal_phrase` text, and links to dropped pages, which become their own text).
  The web app renders `/app/manual/` from it with the Books view's renderer, read-only. Protophor's HTML build goes.
- **Jam publishes it; the release doesn't reach Jam.** Only books an operator marks `public` are published. Whenever a request lands on a public book, and when an operator asks (`jam books publish`), Jam commits the export as `<book folder>.json` (`help.json` for the help book) to the root of the branch `books-export` in the project's first `repos:` entry, through a dedicated publish connection on that `repos:` entry (the token needs `contents: write`, which also allows pushing commits and tags anywhere in the repository, so the entry's read connection stays read-only; without a publish connection Jam publishes nothing and says so). Each publish fast-forwards the branch: history is kept, nothing is force-pushed, an unchanged export makes no commit, and other books' files stay. It is a branch, not a release asset, because cove's repository has GitHub immutable releases on, and a published release can't take new assets.
  `release.yml` and `scripts/manual.sh` read that file with `gh api` (`contents/help.json?ref=books-export`, raw media type) and the workflow's `GITHUB_TOKEN`, so a GitHub-hosted runner never needs to reach Jam, which may sit on a private network.
- **Why publishing is safe.** The export holds only content that every installation already ships in its binary: public books, with everything team-only removed. That's the reason it may sit on a branch of the repository and in each release's assets.
  It isn't a reason to serve it from Jam without sign-in: `/app/manual/` stays behind sign-in (`RequireSignedIn`), as today, and Jam serves no unauthenticated books route.

### Readers outside Jam

Nothing outside Jam reads the books from the repo (confirmed with the user), so no snapshot stays in git.
Coding sessions read the architecture book through the book tools; `AGENTS.md` and the docs rules say so.

### Cutover

My call: the new model is built alongside the old one, behind a per-project switch, and nobody writes the new store until the switch.
Until then, the Markdown store stays the source of truth and the new model is only exercised in tests and on converted copies.
When the editor, the agent tools, landing, and checks are all in, a project is switched: the conversion runs once, the old store becomes read-only, and it stays as a rollback until the removals PR.
There's no syncing between the two stores in either direction.

### Conversion

A one-time conversion per project, run by Jam:

1. Parse each as-is page's Markdown (today's `internal/books/anchors` parser) into the tree, assigning fresh ids. Links become page-id links; nav and `book.yml` become book data.
2. For each open request, build its goal pages with today's overlay, parse them, and compute its edits by comparing with the as-is tree.
   The comparison for this one step can't rely on ids, so it matches blocks by content as today's diff does, but at every level (rows, items, words).
   A request whose edits come out coarse after conversion stays correct; its author can refine it.
3. Check the result: rendering each converted page back to Markdown must match the original, apart from normalised syntax.
   Decided while planning (phase 1, "The normalisation the round trip tolerates"): the text check tolerates a closed list of nine syntax variants that parse to the same tree
   (emphasis delimiters, list markers, table padding, self links by file name, line endings and BOM, escapes and character references, container fence length, line-end whitespace, blank lines).
   That is wider than whitespace and table padding, so the editor's and agents' Markdown can differ in those spellings without counting as a change.
   The tree checks are exact: the reparsed tree, ids included, must equal the converted one, so no normalisation can hide lost content.

## Left to the builder

- The exact schema (node and mark types, attributes) and its JSON form in Postgres (a row per page holding its tree, or a row per node).
- How edits are stored: a JSON list on the request row, or rows of their own.
- The editor: ProseMirror (directly or through Tiptap's open-source core) is my call, for its schema, node ids, and the decoration support the highlighting needs. MDXEditor goes.
- The word-level diff algorithm and the wording of change-list lines.
- How the work is split into pull requests. A sensible order: the model, store and conversion (tests only); edits and the agent tools; rendering and the editor; landing and checks in approval; the switch; the removals.
- Rewriting what reads `metafore/` files today: `AGENTS.md` and the docs rules point sessions at the book tools; tests that read book pages (`internal/usersecret/doc_example_test.go`, `cmd/jam/rename_test.go`) get their own fixtures.
