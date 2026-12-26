# Books block model, phase 1: the tree package — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A new package `internal/books/tree` that holds a book page as a tree of nodes with stable ids, converts a page's Markdown to that tree and back, and proves the round trip over all 195 pages of cove's books snapshot (its 200 `.md` files under `metafore/books/` less the 5 `nav.md` files, which are book data, not pages).

**Architecture:** `internal/books/anchors` already has a remark-faithful Markdown parser (`parse` and `parseText`), but it isn't exported. A new file, `anchors/syntax.go`, exports a read-only view of that parser's output with the gaps filled (`anchors.ParseSyntax`). `tree.FromMarkdown` maps that view to ProseMirror-shaped nodes. `tree.ToMarkdown` writes Markdown in cove's house style, with optional `{#n12}` id tags. `tree.RoundTrip` checks a conversion against a closed list of normalisations. Nothing outside the two packages changes, and nothing calls the new code yet.

**Tech Stack:** Go 1.26 (plain `testing`, table tests, no testify), `gopkg.in/yaml.v3` (already a dependency of `anchors`), and Node 22 with `web/app/node_modules/github-slugger` 2.0.0. Node runs only to regenerate the slug golden file.

**Spec:** `docs/superpowers/specs/2026-12-23-books-block-model-design.md` (the design) and `docs/superpowers/plans/2026-12-24-books-block-model.md` (the roadmap: decisions 2, 3, 5, 6, 7, 8 and the Shared Contract's "Go: `internal/books/tree`" block, phase 1 part).

## Global Constraints

- Every change is test-first and hermetic: `books.Mem` for store users, `httptest` for routes, MSW for the web. Postgres-only tests carry `//go:build integration`.
- Nothing in phases 1–5 changes behaviour for a project that isn't switched. Phase 1 adds code that nothing calls.
- New Go code follows the house style: plain English doc comments citing the owner doc by section; plain `testing` table tests, no testify.
- Docs: the architecture book is Jam data. The owner pages are updated through a Jam request on each phase's work item, exported with `book_export` while that still exists (phases 1–5).
- Commits end with `Co-Authored-By: Claude Opus 5.5 (1M context) <noreply@anthropic.com>`; PR bodies end with `🤖 Generated with [Claude Code](https://claude.com/claude-code)`.
- The Shared Contract's names are fixed: `Node`, `Mark`, `(*Node).ID`, `Field`, `Page`, `IDs`, `Problem`, `FromMarkdown`, `LinkResolver`, `ToMarkdown`, `MarkdownOptions`, `Slug`. This plan adds names; it renames none.
- `internal/books/tree` must not import `internal/books`, because `internal/books` imports `tree` in phase 3. It may import `internal/books/anchors`. `anchors` must never import `tree`.
- The owner doc for the new code is a new architecture page, `usage/jam/books-tree.md` (Task 10). Doc comments cite it by section, for example `(books-tree.md, "The Markdown form")`.
- Run the tests with `go test ./internal/books/tree/ ./internal/books/anchors/`. Run `just lint` before each PR.

## Review Focus

1. **Prose that looks like markup or like an id tag.** Examples: `snake_case`, `a * b`, a soft-wrapped line that starts with `1. ` or `# `, `host:443`, and `{#n5}` at the end of a sentence. Each must render so that it reparses to the same text. Tested in Task 8, `TestToMarkdownEscapesOnlyWhatWouldParse`.
2. **Whole-page Markdown from an agent with a broken tag.** A tag that is dropped, duplicated, malformed, or put on the wrong side of a row's first cell must have a defined outcome: a fresh id, a `duplicate-id` error, or literal text, never a silent mismatch. Tested in Task 7, `TestFromMarkdownTagMistakes`.
3. **Two sibling lists of the same kind,** which the editor makes when a paragraph between them is deleted, must stay two lists after `ToMarkdown`. Tested in Task 8, `TestToMarkdownKeepsAdjacentListsApart`.
4. **Links that point nowhere:** a dead `.md` link, a fragment that matches no heading, a `.html` link, or a `page:` link with no `Links` func. Each keeps its target exactly through a round trip. Tested in Task 6, `TestResolveLinksKeepsWhatItCannotResolve`, and Task 8, `TestToMarkdownRendersUnresolvedLinksVerbatim`.
5. **Pages that aren't tidy:** CRLF line endings, a BOM, no front matter, no level-1 heading, or code that contains ```` ``` ```` or `:::` lines. Tested in Task 5, `TestFromMarkdownUntidyPages`, and Task 8, `TestToMarkdownFencesOutlastTheirContent`.

---

## Decisions this phase makes

### Where the converter lives

The converter lives in `internal/books/tree` and is built on a new exported view of the parser, `anchors.ParseSyntax(src) *anchors.Syntax` (new file `internal/books/anchors/syntax.go`).

It can't live inside `anchors` behind a thin `tree` entry. `anchors` would have to import `tree` for the node types while `tree.FromMarkdown` imports `anchors`, which is a cycle. Exporting a view, rather than the whole parser, keeps `anchors`' 12,000 lines unchanged.

When phase 6 removes `anchors`, it keeps `markdown.go`, `inline.go`, `front.go` (`readFront`) and `syntax.go`, or moves them to `internal/books/markdown`. Agents' whole-page saves need `FromMarkdown` for good.

### The schema

The schema follows ProseMirror's model. Every block node has `attrs.id` except `doc`, which has none because `Page.ID` names it. Text nodes have no id.

`FromMarkdown` and `NewNode` write **every** attr in the table below, with its default where needed. A tree's JSON then equals ProseMirror's `toJSON` for the same document. Two trees are equal when their JSON is equal. Code compares attr values through JSON, so an `int` 2 and a `float64` 2 are the same.

| Type | Content (ProseMirror expression) | Attrs: default | Read from Markdown |
| --- | --- | --- | --- |
| `doc` | `block*` | — | the page body |
| `heading` | `inline*` | `id`, `level`: 1 | ATX or setext heading |
| `paragraph` | `inline*` | `id` | paragraph |
| `blockquote` | `block+` | `id` | `>` |
| `bullet_list` | `list_item+` | `id`, `tight`: true | `*`, `-` or `+` list |
| `ordered_list` | `list_item+` | `id`, `start`: 1, `tight`: true | `1.` or `1)` list |
| `list_item` | `block*` | `id`, `checked`: null | item; `checked` true/false for `[x]`/`[ ]` |
| `table` | `table_row+` | `id` | GFM table |
| `table_row` | `table_header* \| table_cell*` | `id` | a row; the first row holds `table_header` cells |
| `table_header`, `table_cell` | `inline*` | `id`, `align`: null (`"left"`, `"center"`, `"right"`) | a cell, with its column's alignment |
| `code_block` | `text*` (no marks) | `id`, `language`: `""` | a fenced or indented code block; `language` is the info string's first word |
| `diagram` | `text*` (no marks) | `id`, `alt`: `""` | a code block whose language is `mermaid`; `alt` is the info string's `alt="…"` (or `alt='…'`), the image's alt text |
| `image` | atom | `id`, `src`, `alt`: null, `title`: null | a paragraph holding only one image |
| `note`, `internal` | `block+` | `id` | `:::note`, `:::internal` (any fence length) |
| `definition_list` | `(definition_term+ definition_description+)+` | `id` | remark-definition-list |
| `definition_term` | `inline*` | `id` | a term (a paragraph) |
| `definition_description` | `block+` | `id` | `: …` |
| `horizontal_rule` | — | `id` | thematic break |
| `html_block` | — | `id`, `raw` | an HTML block, its lines as written |
| `footnote_definition` | `block+` | `id`, `label` | a paragraph starting `[^label]:` (one paragraph only) |

Inline nodes:

| Type | Attrs | Read from Markdown |
| --- | --- | --- |
| `text` | — (has `text` and `marks`) | text; a soft line break stays as `"\n"` in the text |
| `hard_break` | — | `\` or two spaces at a line's end |
| `footnote_ref` | `label` | `[^label]` |
| `inline_html` | `raw` | inline HTML, as written |
| `title_link` (**new**) | `href`, `title`: null, `fragment`: null | a link with no text, `[](x.md)`. The Books view shows the target page's title, and cove's snapshot has 285 of them in its pages |

Marks, in nesting rank from outermost to innermost: `internal_phrase`, `directive` (`name`, `attrs`: null, or a string map), `strong`, `em`, `strike`, `link` (`href`, `title`: null, `fragment`: null), `code`. A text node's `marks` are always sorted in this order.

A link's `href` takes one of these forms:

- `page:<page id>` or `page:<page id>#<node id>` for a book page, once its links are resolved.
- The URL as written, for anything else: external URLs, `.html` and other non-page files, dead `.md` links, and links not yet resolved.

`fragment` holds a `#fragment` that matches no heading in the target page, kept verbatim. An image's `src` is the path under the page's book for a relative image (for example `images/status.png`), or the URL as written.

These constructs aren't supported:

- a container directive other than `note` or `internal`, or one with a label or attributes other than `#id`;
- a leaf directive;
- a table used as a definition term;
- an image mixed with other inline content;
- an image whose relative `src` leaves its book;
- a table row with more cells than its header.

Each becomes an `html_block` whose `raw` is the construct's source, so nothing is lost, plus an `unsupported-markdown` **error**. Cove's books have none of them.

These aren't errors:

- A text directive with no label and no attributes, such as `host:443`, is text.
- Reference links become inline links, and each reference definition is dropped with a `link-definition` info problem.
- Footnote references and one-paragraph footnote definitions convert as in the tables above.

### Ids

`IDs.Next()` returns `n` + base 36. A page takes its id first, as `"p" + Next()[1:]`, then its blocks take theirs in **document pre-order**: a parent before its children, children in order. `RoundTrip` replays ids in this order, so `FromMarkdown` must allocate them exactly this way.

`FromMarkdown` always makes that one call for the page id, even when every block carries a tag; a caller that knows the page's id sets `p.ID` afterwards (phase 3 and `RoundTrip` do). So "no fresh id" means exactly one `Next()` call, the page's: the tests and `RoundTrip`'s check 2 allow that one and no other.

`Counter` is the in-memory `IDs` for tests and for the conversion's dry runs.

### The Markdown form, with id tags

A tag is `{#` + id + `}`, where an id matches `n[0-9a-z]+`. `ToMarkdown` with `IDs: true` writes a tag on every block. `FromMarkdown` **always** reads tags, whatever the options: a tagged block keeps its id, and an untagged block gets a fresh one.

| Block | Where its tag goes | Example |
| --- | --- | --- |
| `heading`, `paragraph`, `definition_term` | at the end of its text, after a space | `## Statuses {#n12}` · `Text that\nwraps. {#n13}` |
| `table_header`, `table_cell` | at the end of the cell's text | `\| Waiting {#n25} \|` |
| `table_row` | at the start of the row's first cell, before the cell's text | `\| {#n23} Blocked {#n24} \| Waiting {#n25} \|` |
| `list_item` | right after the marker (after a task box) | `* {#n12} Install it. {#n13}` · `1. {#n12} …` · `* [x] {#n12} …` |
| `blockquote` | right after the first `> ` | `> {#n7} Quoted. {#n8}` |
| `definition_description` | right after `: ` | `: {#n15} An outside service. {#n16}` |
| `footnote_definition` | right after `[^1]: ` | `[^1]: {#n17} See there. {#n18}` |
| `note`, `internal` | as the directive's id attribute | `:::note{#n9}` |
| `code_block`, `diagram` | as the info string's last word | ```` ```yaml {#n30} ```` · ```` ``` {#n30} ```` · ```` ```mermaid alt="Flow" {#n31} ```` |
| `image` | after the image, as its paragraph's last text | `![Alt](../images/x.png) {#n31}` |
| `bullet_list`, `ordered_list`, `table`, `definition_list`, `horizontal_rule`, `html_block` | a tag comment on the line directly before the block | `<!-- {#n9} -->` |

Rules for reading tags:

- **Trailing tags.** A trailing tag is the end of the block's last unmarked top-level text node, after a space or tab, or as that node's whole text. A tag inside a mark or a code span is text.
- **Leading tags.** A leading tag is the start of a container's first paragraph's first unmarked text node (the row's first cell, for a row). It must be followed by whitespace or the end of the text.
- **Lone tags.** If that paragraph holds only the container's tag, the paragraph isn't a paragraph: `* {#n12}` is an empty item. `* {#n12}` followed by an indented code block is an item that starts with code. In a row's first cell, one lone tag is the row's. An empty first cell carries both tags: `| {#n23} {#n24} |`.
- **Tag comments.** A tag comment is an `html` block whose raw text, trimmed, matches `<!--\s*\{#(n[0-9a-z]+)\}\s*-->`. It tags the next sibling block, if that block has no tag of its own. With no next sibling, it's dropped.
- **Malformed and duplicate tags.** A tag-shaped string with a malformed id, such as `{#x1}`, is text. An id that appears twice on a page is a `duplicate-id` **error** on the second block, which gets a fresh id.

`ToMarkdown` escapes text that would read as a tag at a tag position (`\{#n5}`), with or without `IDs`.

### Links in Markdown

**Reading.** `FromMarkdown` resolves a relative link against the page's path under the books root, with `anchors.ResolveLink(book+"/"+path, target)`. The first segment of the result is the target's book. Then:

- `x.md` → `page:<id>`.
- `x.md#slug` and `#slug` → `page:<id>#<heading node id>`. A heading matches by `Slug`; failing that, a node matches when the fragment is its id.
- An unknown page keeps its href as written, with a `dead-link` info problem.
- An unknown fragment keeps the page link and puts the fragment in `attrs.fragment`, with a `link-fragment` info problem.
- A `page:` href is already resolved and stays as written.

**Writing.** `MarkdownOptions.Links(pageID, nodeID)` returns the relative path and `#slug` to write. A `page:` href that `Links` can't resolve, or any `page:` href when `Links` is nil, is written verbatim, and it reads back as the same href.

**Helpers.** `RelativeLinks(from, pages)` is the standard `Links`:

- A link to `from` itself with a node writes `#slug`.
- A link to `from` itself without a node writes its base name.
- Any other link writes the shortest relative path from `from`'s directory (books root included, so a cross-book link works), plus `#slug`.
- A non-heading node writes `#<node id>`.

`PagesResolver(pages)` is the standard `LinkResolver` over a set of pages.

### Canonical output (`ToMarkdown` without tags)

- **Front matter** is `---`, then each field in order, then `---`. A field is `key: value`; or `key:` and the value indented by two spaces when the value starts with `- ` or matches `^[^\s:]+:( |$)`; or `key:` alone when the value is empty. (This reproduces all 195 front matters in the snapshot.)
- **Blocks** are separated by one blank line. In a tight list there's no blank line between items, or between an item's children when the next child can interrupt a paragraph (a list, a fenced code block, a blockquote, an ATX heading, a tag comment, or a `:::` fence). Otherwise there is one. A loose list puts a blank line between items and between children.
- **Lists:**
  - A bullet is `*`. A bullet list that directly follows a bullet list writes `-`, and alternates.
  - Ordered items are numbered `start`, `start+1`, and so on, with `.`, or `)` for an ordered list that directly follows another.
  - Content is indented by the marker's width plus one space.
  - A task box is `[ ] ` or `[x] `.
- **Headings** are ATX: `#` × level, a space, then the text.
- **Code** uses a backtick fence one longer than the longest backtick run at the start of any content line, and at least three. A diagram's info string is `mermaid alt="<alt>"`, or `mermaid alt='<alt>'` when the alt holds a `"`, or `mermaid` alone when the alt is `""`. An alt can't hold both quotes: `FromMarkdown` never makes one (today's reader refuses it too), and `Validate` reports one as a `schema` error, so no stored tree holds one.
- **A container** uses a colon fence 3 + the depth of the containers nested in it (`::::internal` around a `:::note`).
- **A table** is `| a | b |` with no padding. The delimiter row is `---`, `:--`, `--:` or `:-:`, taken from the header cells' `align`. A `|` in a cell is written `\|`, and a `"\n"` in a cell becomes a space.
- **A definition list** is written tight: each term on its own line, then each description as `: ` with its continuation lines indented by two spaces.
- **A horizontal rule** is `---`, always after a blank line.
- **An HTML block** is its `raw`, unchanged.
- **Inline:**
  - `**strong**`, and `_em_` (or `*em*` when a letter or digit touches the outside of either delimiter).
  - `~~strike~~`.
  - Code spans use a backtick run one longer than the longest run in the code, padded with a space when the code starts or ends with a backtick, or starts and ends with a space.
  - `[text](href "title")`, with `<…>` around an href that holds a space or an unbalanced parenthesis.
  - A link whose text equals its `http(s)` href, with no title and no other mark, is written bare, as GFM autolinks it.
  - A `title_link` is `[](href)`.
  - `:internal[…]`, and `:name[…]{k="v"}` with keys sorted.
  - A hard break is `\` followed by a newline.
  - A soft break is a newline, followed by the container's indent prefix.
- **Escaping** (only what would otherwise parse; Task 8 tests every row):
  - `\` before ASCII punctuation;
  - `` ` `` always;
  - `*`, and `_` when it could open or close emphasis (CommonMark left-flanking or right-flanking; an intraword `_` stays bare);
  - `~` always;
  - `[` and `]` always; `!` before `[`;
  - `<` before a letter, `/`, `!` or `?`;
  - `&` before what reads as a character reference;
  - `:` when it starts a text directive with a label or attributes (`:name[`, `:name{`);
  - `|` in cells;
  - at the start of a text line: `#`, `>`, `+`/`-`/`*` followed by a space, digits followed by `.` or `)` and a space (written `1\.`), a run of `=` or `-` alone on its line, ```` ``` ````, `~~~` and `:::`;
  - tag-shaped text at a tag position.

### The normalisation the round trip tolerates

`NormalizeMarkdown(pagePath, src)` applies these rules, in this order, to both the original page and `ToMarkdown`'s output. The list is **closed**. Any other difference is a converter bug, or a new rule. A new rule needs the reviewer's agreement and a line in `books-tree.md`, "Converting and the round trip".

Rules 1–4 are structural. They edit bytes at offsets from `anchors.ParseSyntax(src)`, collected first and applied together:

1. **Emphasis delimiters** go. The delimiter runs of every `emphasis` (1 byte each side), `strong` (2) and `delete` (the run of `~` at its start and end) are deleted. This covers `*em*` against `_em_`, and `**[x](u)**` against `[**x**](u)`. The snapshot has 2 of the first nesting and the live books 5 of the second.
2. **List markers** are rewritten. A bullet item's marker and the spaces after it become `* `. An ordered item's spaces after `N.` or `N)` become one, and `)` becomes `.`. A task box `[X]` becomes `[x]`.
3. **Tables** lose their padding. Each table line becomes `| ` + its trimmed cells joined by ` | ` + ` |`. Delimiter cells become `---`, `:--`, `--:` or `:-:`.
4. **Self links** are shortened. Each `](<page's base name>.md#` becomes `](#`. Neither the snapshot nor the live books has one today; the rule keeps a page that links to its own headings by file name from failing the round trip.

Rules 5–9 are textual:

5. **Line endings and BOM.** `\r\n` becomes `\n`, and a leading BOM is removed.
6. **Escapes and character references.** A backslash before ASCII punctuation, and a backslash at a line's end, are removed. Character references (`&lt;`, `&#60;`, `&#x3C;`, `&amp;` and the rest) are decoded with `html.UnescapeString`.
7. **Container fences.** A line's leading run of 3 or more `:` becomes `:::`.
8. **Whitespace.** Each line is trimmed at both ends.
9. **Blank lines** are deleted.

Rules 1 and 6–9 also apply inside code. That's safe, because the tree checks in `RoundTrip` compare code exactly. Setext headings, indented code, `~~~` fences, other thematic-break forms, two-space hard breaks and reference links aren't in cove's books. A page that uses them fails only the textual check, which `RoundTrip` reports as a `decision` (see Task 9).

### Problems

| Code | Level | From | Means |
| --- | --- | --- | --- |
| `unsupported-markdown` | error | `FromMarkdown` | kept as an `html_block` holding the source |
| `duplicate-id` | error | `FromMarkdown` | a tag's id was already used on the page; the block got a fresh id |
| `table-cells` | info | `FromMarkdown` | a short row was padded with empty cells |
| `link-definition` | info | `FromMarkdown` | a reference definition was inlined into its links and dropped |
| `inline-marks` | info | `FromMarkdown` | a hard break, inline HTML, footnote reference or title link sits inside a mark; marks sit on text only, so `ToMarkdown` writes it outside them |
| `dead-link` | info | `ResolveLinks` | a relative `.md` link names no page; the href is kept as written |
| `link-fragment` | info | `ResolveLinks` | a fragment names no heading; it's kept in `attrs.fragment` |
| `schema` | error | `Validate` | the tree breaks the schema |
| `round-trip-tree`, `round-trip-ids` | error | `RoundTrip` | a reparse gives a different tree |
| `round-trip-text` | decision | `RoundTrip` | the trees match, but the normalised texts differ: a reformat a person must accept |

`Problem.Page` is the page id. `Problem.Node` is the node id where there is one. `Message` names the line, or the first differing line.

## File structure

| File | Responsibility |
| --- | --- |
| `internal/books/anchors/syntax.go` (new) | `ParseSyntax`: the exported view of `parseText` |
| `internal/books/anchors/syntax_test.go` (new) | its tests |
| `internal/books/tree/tree.go` | package doc; `Node`, `Mark`, `Field`, `Page`, `Pages`, `IDs`, `Counter`, `Problem`; attr accessors |
| `internal/books/tree/schema.go` | type names, the attrs and content table, `NewNode`, `Text`, `Validate` |
| `internal/books/tree/slug.go` | `Slug`, `HeadingText`, `HeadingSlugs` |
| `internal/books/tree/frommd.go` | `FromMarkdown` and reading tags |
| `internal/books/tree/links.go` | `LinkResolver`, `ResolveLinks`, `PagesResolver`, `RelativeLinks` |
| `internal/books/tree/tomd.go` | `ToMarkdown`, `MarkdownOptions`, escaping |
| `internal/books/tree/roundtrip.go` | `NormalizeMarkdown`, `RoundTrip` |
| `internal/books/tree/*_test.go` | one test file per source file, plus `snapshot_test.go` |
| `internal/books/tree/testdata/slugs.mjs`, `slugs.json` | the github-slugger golden |
| `internal/books/tree/testdata/cove-metafore.tar.gz` | a byte-for-byte copy of `internal/books/anchors/testdata/cove-metafore.tar.gz`, the snapshot every tree test over cove's books reads (roadmap decision 15) |

---

## PR 1a — types, schema, slugs, and the parser view

### Task 1: The tree types

**Files:**
- Create: `internal/books/tree/tree.go`
- Test: `internal/books/tree/tree_test.go`

**Interfaces:**
- Produces: the Shared Contract's `Node`, `Mark`, `(*Node).ID() string`, `Field`, `Page`, `IDs`, and `Problem`, exactly as written there. Also these additions:

```go
type Pages map[string]*Page                // by page id (Shared Contract phase 2 name, defined here)
type Counter struct{ N int64 }             // IDs in memory: Next increments N and returns "n"+base36(N)
func (c *Counter) Next() string
func (n *Node) Attr(key string) any        // nil when absent
func (n *Node) AttrString(key string) string // "" when absent or nil
func (n *Node) AttrInt(key string) int     // accepts int, int64, float64
func (p *Page) Internal() bool             // Front "internal" is YAML true
func (p *Page) Normative() bool            // Front "normative" is YAML true
```

- [ ] **Step 1: Write the failing tests**

`TestNodeJSONIsProseMirrorJSON` marshals a `doc` with a heading (`attrs {id:"n1", level:2}`) holding text `"Hi"` with marks `[{type:"strong"}]`. It asserts the bytes equal `{"type":"doc","content":[{"type":"heading","attrs":{"id":"n1","level":2},"content":[{"type":"text","text":"Hi","marks":[{"type":"strong"}]}]}]}`, and that unmarshalling them gives a node whose `JSON` re-marshals byte-identically.

`TestCounterNext` asserts that `&Counter{}` gives `n1, n2, …`, that the 36th call gives `"n10"`, and that `&Counter{N: 35}` gives `"n10"` first.

`TestAttrIntAcceptsJSONNumbers` checks that `AttrInt("level")` is 2 for `int(2)`, `int64(2)` and `float64(2)`.

`TestPageFlags` checks that `Front {internal: "true"}` gives `Internal()` true, `"false"` or a missing key gives false, and `normative` works the same way.

- [ ] **Step 2: Run them and see them fail**

Run: `go test ./internal/books/tree/ -run 'TestNodeJSON|TestCounter|TestAttrInt|TestPageFlags'`
Expected: FAIL (package doesn't exist).

- [ ] **Step 3: Implement `tree.go`**

Write the package doc comment: what the package is, the owner doc (`books-tree.md`), and that it stores nothing. Parse YAML booleans with `yaml.Unmarshal` into `bool`.

- [ ] **Step 4: Run the tests and see them pass**

Run: `go test ./internal/books/tree/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/books/tree/tree.go internal/books/tree/tree_test.go
git commit -m "books/tree: the node, page and id types (block model phase 1)

Co-Authored-By: Claude Opus 5.5 (1M context) <noreply@anthropic.com>"
```

### Task 2: The schema and `Validate`

**Files:**
- Create: `internal/books/tree/schema.go`
- Test: `internal/books/tree/schema_test.go`

**Interfaces:**
- Consumes: Task 1's types.
- Produces:

```go
// Node types: Type + the type name in CamelCase, one per row of "The schema"'s two node tables.
const ( TypeDoc = "doc"; TypeHeading = "heading"; TypeParagraph = "paragraph"; TypeBlockquote = "blockquote"
	TypeBulletList = "bullet_list"; TypeOrderedList = "ordered_list"; TypeListItem = "list_item"
	TypeTable = "table"; TypeTableRow = "table_row"; TypeTableHeader = "table_header"; TypeTableCell = "table_cell"
	TypeCodeBlock = "code_block"; TypeDiagram = "diagram"; TypeImage = "image"; TypeNote = "note"; TypeInternal = "internal"
	TypeDefinitionList = "definition_list"; TypeDefinitionTerm = "definition_term"; TypeDefinitionDescription = "definition_description"
	TypeHorizontalRule = "horizontal_rule"; TypeHTMLBlock = "html_block"; TypeFootnoteDefinition = "footnote_definition"
	TypeText = "text"; TypeHardBreak = "hard_break"; TypeFootnoteRef = "footnote_ref"; TypeInlineHTML = "inline_html"; TypeTitleLink = "title_link" )
// Mark types: Mark + the mark name in CamelCase. The prefixes keep TypeText apart from func Text, and MarkLink from type Mark's uses.
const ( MarkInternalPhrase = "internal_phrase"; MarkDirective = "directive"; MarkStrong = "strong"; MarkEm = "em"
	MarkStrike = "strike"; MarkLink = "link"; MarkCode = "code" )
func NewNode(typ string, attrs map[string]any, content ...*Node) *Node // fills every default attr of typ; attrs override
func Text(s string, marks ...Mark) *Node                             // sorts marks by rank
func SortMarks(marks []Mark)                                         // by the rank in "The schema"
func Validate(doc *Node) []Problem                                   // code "schema", level error
```

- [ ] **Step 1: Write the failing tests**

`TestNewNodeFillsDefaults` is a table, one row per type. For example, `NewNode(TypeOrderedList, map[string]any{"id":"n1"})` has attrs `{id:"n1", start:1, tight:true}`, and `NewNode(TypeListItem, …)` has `checked: nil` present as a key.

`TestTextSortsMarks` checks that `Text("x", Mark{Type:MarkCode}, Mark{Type:MarkLink, …}, Mark{Type:MarkStrong})` gives marks in the order `strong, link, code`.

`TestValidate` is a table of `{name, doc, wantMessages []string}`. A valid tree that uses every type gives none. One case for each rule:
- a block without an id;
- a duplicate id;
- an id not matching `^n[0-9a-z]+$`;
- `doc` with an id;
- a child type its parent's content expression doesn't allow (for example a `paragraph` in a `table_row`);
- `heading.level` 0 or 7;
- `align: "middle"`;
- a `diagram` whose `alt` holds both `"` and `'`;
- a marked text inside `code_block`;
- an unknown node type;
- an unknown mark type;
- an empty text node;
- a `definition_list` starting with a description.

- [ ] **Step 2: Run them and see them fail**

Run: `go test ./internal/books/tree/ -run 'TestNewNode|TestTextSorts|TestValidate'`
Expected: FAIL.

- [ ] **Step 3: Implement `schema.go`**

Hold the schema as a `map[string]spec`, where `spec` is `{block bool; inline bool; children func([]string) bool; attrs map[string]any (defaults); required []string}`. Write content expressions as small Go funcs, not a regexp engine. Messages read like `n12: a paragraph can't be in a table_row`.

- [ ] **Step 4: Run the tests and see them pass**

Run: `go test ./internal/books/tree/`
Expected: PASS.

- [ ] **Step 5: Commit**

Commit `schema.go` and `schema_test.go` with the message `books/tree: the schema and Validate`, plus the trailer.

### Task 3: Slugs

**Files:**
- Create: `internal/books/tree/slug.go`, `internal/books/tree/testdata/slugs.mjs`, `internal/books/tree/testdata/slugs.json`
- Test: `internal/books/tree/slug_test.go`

**Interfaces:**
- Consumes: Task 1's types.
- Produces:

```go
func Slug(text string, seen map[string]int) string // GitHub-slugger 2.0.0's BananaSlug.slug; seen is its occurrences
func HeadingText(n *Node) string                   // text nodes' text concatenated (any marks); hard_break, inline_html, footnote_ref, title_link give ""
func HeadingSlugs(p *Page) map[string]string       // heading node id -> slug, one seen map, document order, all headings at any depth
```

- [ ] **Step 1: Write the golden generator and the failing test**

`testdata/slugs.mjs` imports `../../../../web/app/node_modules/github-slugger/index.js` and holds a list of runs: each run is an array of heading texts slugged with **one** `BananaSlug`. It writes `slugs.json` as `[{"texts":[…], "slugs":[…]}]`. Cover:
- ASCII punctuation, and `_` and `-` kept;
- leading, trailing, double and tab whitespace;
- `é`, `ß`, `İ` (JS lowercases it to `i̇`), `ΣΑΣ` (JS gives final `ς`), CJK, combining marks, emoji, `©`, `·`, `–`;
- the number categories: `a²b¹c½dⅫe` → `abcdⅻe` (github-slugger keeps `Nd` and `Nl` but removes `No`);
- the duplicate runs `["Intro","Intro","Intro"]` → `intro, intro-1, intro-2` and `["Intro-1","Intro","Intro"]` → `intro-1, intro, intro-2`;
- the empty string.

Run it once: `node internal/books/tree/testdata/slugs.mjs > internal/books/tree/testdata/slugs.json`.

`TestSlugMatchesGithubSlugger` replays every run through `Slug` with a fresh `seen` per run and compares.

`TestHeadingText` checks that the heading `Use **the** \`jam\` [tool](x.md)` gives `"Use the jam tool"`, and that inline HTML and footnote refs give nothing.

`TestHeadingSlugsCountsDuplicatesAcrossDepths` checks that two headings named "Usage", one inside an `internal` block, slug to `usage` and `usage-1` in document order.

- [ ] **Step 2: Run the tests and see them fail**

Run: `go test ./internal/books/tree/ -run 'TestSlug|TestHeading'`
Expected: FAIL.

- [ ] **Step 3: Implement `slug.go`**

`Slug` lowercases like JS `toLowerCase`: `strings.ToLower`, plus U+0130 → `i̇` and Σ → `ς` at the end of a word. It then keeps a rune only if `unicode.IsLetter(r) || unicode.In(r, unicode.Mn, unicode.Mc, unicode.Me, unicode.Nd, unicode.Nl, unicode.Pc) || r == '-' || r == ' '`, and replaces each ASCII space with `-`. Not `unicode.IsNumber`: that keeps `No` (`²`, `½`), which github-slugger removes. Then it applies BananaSlug's duplicate loop, quoted here because the signature doesn't determine it:

```go
s := base; for { if _, dup := seen[s]; !dup { break }; seen[base]++; s = base + "-" + strconv.Itoa(seen[base]) }; seen[s] = 0
```

- [ ] **Step 4: Run the tests and see them pass**

Run: `go test ./internal/books/tree/`
Expected: PASS.

- [ ] **Step 5: Commit**

Commit `slug.go`, `slug_test.go` and `testdata/slugs.*` with the message `books/tree: GitHub-slugger slugs`, plus the trailer.

### Task 4: `anchors.ParseSyntax`, the exported view of the parser

**Files:**
- Create: `internal/books/anchors/syntax.go`
- Test: `internal/books/anchors/syntax_test.go`

**Interfaces:**
- Consumes: `parseText` (`inline.go`, around `:910`), `parse` (`markdown.go:109`), `tableCells` (`markdown.go:815`), `readFront`/`keyName` (`front.go:44`), `reTaskCheck` (`markdown.go:1207`), `textTree.defs`, and the existing exported `Span{Start, End int}` (`anchors.go`).
- Produces:

```go
type Syntax struct {
	Front  []FrontField // in order; nil without front matter
	Blocks []*Block     // top-level blocks; front matter and link reference definitions left out
	Defs   int          // how many link reference definitions the page had (for link-definition problems)
}
type FrontField struct{ Name, Value string } // readFront's name and value
type Block struct {
	Kind       string // paragraph heading code html thematicBreak blockquote list listItem table
	                  // defList defListTerm defListDescription containerDirective leafDirective footnoteDefinition
	Start, End int
	Children   []*Block
	Inlines    []*Inline     // paragraph, heading, defListTerm, footnoteDefinition (the text after "[^label]:" and its spaces)
	Label      string        // footnoteDefinition: the label as written, without "[^" and "]"
	Level      int           // heading 1–6 (ATX # count, or setext = → 1, - → 2)
	Fenced     bool          // code
	Info       string        // code: the info string, trimmed; "" for indented code
	Text       string        // code: content lines joined by "\n" (fences left out); html: its lines as written, joined by "\n"
	Ordered    bool          // list
	ListStart  int           // list: the first item's number (1 for bullets)
	Tight      bool          // list: no line between two items, nor between two children of an item
	Checked    *bool         // listItem: a task box ([x]/[X] true, [ ] false)
	Name       string        // directive
	Attrs      map[string]string
	DirLabel   []*Inline     // containerDirective (its label paragraph, removed from Children) or leafDirective
	HasLabel   bool
	Align      []string      // table: per column "", "left", "center", "right"
	Rows       [][][]*Inline // table: header row first, the delimiter row and empty rows left out
	Cells      [][]Span      // table: each line's raw cell spans, the delimiter row included at index 1
}
type Inline struct {
	Kind       string // text break inlineCode html emphasis strong delete link image footnoteReference textDirective
	Start, End int
	Value      string // text (unescaped, "\n" for a soft break), inlineCode, html
	URL, Title string // link, image (reference forms resolved through the page's definitions); image alt is Value
	Label      string // footnoteReference
	Name       string // textDirective
	Attrs      map[string]string
	HasLabel   bool   // textDirective: written with [...]
	Children   []*Inline
}
func ParseSyntax(src string) *Syntax
```

- [ ] **Step 1: Write the failing tests**

`TestParseSyntax` is a table of `{name, src, check func(t, *Syntax)}`. Each case asserts the fields it names:
- the ATX and setext levels;
- ```` ```yaml title ```` → `Info "yaml title"`, with `Text` lacking the fences and the fence indent (for a fence indented by 2 in a list item);
- `3. a\n4. b` → `Ordered, ListStart 3`;
- `* a\n\n* b` → `Tight false`;
- `* a\n* b` → `Tight true`;
- `* a\n\n  b` → `Tight false`;
- a nested loose list doesn't make its parent loose;
- `* [x] done` → `Checked` true, with the first text `"done"`;
- `| a | b |\n|:--|--:|\n| c |` → `Align ["left","right"]`, 2 `Rows`, the second row 1 cell, and `Cells[1]` the delimiter spans;
- a deflist → `defList`, with children `defListTerm`, `defListDescription`;
- `:::note[Hi]{#n9}` → `Name "note"`, `Attrs {id:"n9"}`, `HasLabel`, `DirLabel` text `"Hi"`;
- `[a][r]\n\n[r]: /u "T"` → one `paragraph` whose link has `URL "/u"`, `Title "T"`, and `Defs 1`;
- `host:443` → a `textDirective` with `HasLabel` false;
- `:c[x]` → `HasLabel` true;
- front matter → `Front [{summary, "x"}, {owns, "- a\n- b"}]`;
- `a\nb` → one text `"a\nb"`;
- `x[^1].\n\n[^1]: Note.` → a `paragraph` whose inlines hold a `footnoteReference` `Label "1"`, then a `footnoteDefinition` with `Label "1"` and one text `"Note."`; and `[^2]: Note.` with no `[^2]` defined elsewhere is still a `footnoteDefinition` (micromark records the label when it reads the definition).

`TestParseSyntaxCoversCovesBooks` walks `testdata/cove-metafore.tar.gz` (helper `tarFS`, `golden_test.go:306`). Its pages are the `.md` files under `metafore/books/` whose base name is neither `nav.md` nor `changes.md` (a path check, as `books.IsNav` does: `anchors` can't import `internal/books`, which imports it): 195 of them (the tarball's 3 other `.md` files are under `metafore/requests/`). It asserts the page count is 195 and, for every page, `Strip`ped:
- every `parseText` paragraph, heading and table appears once in the view, at the same `Start`;
- no block has an empty `Kind`;
- the counts of tables (166), fenced code blocks (172), task items (98) and loose lists (9) over the 195 pages match.

(These are the counts measured over the tarball while planning; the live `metafore/books` differs, for example 181 tables.)

- [ ] **Step 2: Run them and see them fail**

Run: `go test ./internal/books/anchors/ -run TestParseSyntax`
Expected: FAIL.

- [ ] **Step 3: Implement `syntax.go`**

Walk `parseText(src)` once, mapping `node` to `Block` and `inline` to `Inline`. Read the gaps from `src` and offsets:
- the heading `#` count, or the setext underline character;
- the opening fence line's info string;
- the first item's digits;
- `Tight`, from line numbers: `lineOf(starts, next.Start) - lineOf(starts, prev.End) > 1` between adjacent items and between adjacent children of an item;
- `Align`, from `lines[1]`'s cells;
- references, from `t.defs.links`;
- a footnote definition: a `parseText` paragraph whose text (after a task box, if any) starts `[^label]:`, with `label` in `t.defs.feet`, becomes a `footnoteDefinition` with that `Label`. Its `Inlines` are the paragraph's inlines with the leading `footnoteReference` and the `:` and spaces after it removed. Only the paragraph's first definition counts, as in `definitions`.

Doc comment: "for `internal/books/tree`; read-only; offsets are the page's".

- [ ] **Step 4: Run the tests and see them pass, and that nothing else broke**

Run: `go test ./internal/books/anchors/`
Expected: PASS (all existing tests too).

- [ ] **Step 5: Commit, then open PR 1a**

Commit `syntax.go` and `syntax_test.go` with the message `books/anchors: ParseSyntax, the parser's view for the block model`, plus the trailer. Then open PR 1a with the title `<unit>: books/tree types, schema, slugs; anchors.ParseSyntax (block model 1a)`, and end the body with the Claude Code line.

---

## PR 1b — Markdown to tree

### Task 5: `FromMarkdown`, blocks and inlines

**Files:**
- Create: `internal/books/tree/frommd.go`
- Test: `internal/books/tree/frommd_test.go`

**Interfaces:**
- Consumes: `anchors.ParseSyntax` (Task 4), `NewNode`/`Text`/`SortMarks` (Task 2), `HeadingText` (Task 3), `IDs` and `Counter` (Task 1).
- Produces: `func FromMarkdown(book, path, src string, ids IDs, links LinkResolver) (*Page, []Problem)`.
  - It sets `ID`, `Book`, `Path`, `Title` (the `HeadingText` of the first top-level level-1 heading, trimmed), `Front` and `Doc`.
  - It leaves `Label` empty; phase 3 sets it.
  - It normalises `\r\n` to `\n` and drops a BOM before parsing.
  - When `links` is nil, links stay as written. Otherwise it calls `ResolveLinks` (Task 6).

- [ ] **Step 1: Write the failing tests**

`TestFromMarkdown` is a table of `{name, src, want string}`. `want` is the expected `Doc` JSON with ids from `&Counter{}`; the page takes `p1`, so the first block is `n2`. Compare with a local helper `jsonEqual(t, got any, want string)` that reports the first differing line. Rows:
- a heading and a paragraph with a soft break (`"a\nb"`);
- every mark, including nesting `**_x_**` → one text with marks `[strong, em]`;
- `**[x](u)**` and `[**x**](u)` → the **same** JSON;
- a `hard_break`;
- `inline_html` `<kbd>`;
- `[](x.md)` → a `title_link`;
- a bullet list and an ordered list starting at 3, tight and loose;
- a task list;
- a blockquote;
- a table with alignment → `table_header` cells in row 1, `align` copied to every cell of the column;
- a short row → padded, plus a `table-cells` info problem;
- ```` ```go ```` → `code_block` `language "go"`, with its text;
- ```` ```mermaid alt="Flow" ```` → `diagram` with `alt "Flow"`; ```` ```mermaid alt='Say "hi"' ```` → `alt 'Say "hi"'`; ```` ```mermaid ```` → `alt ""`;
- `![A](../images/x.png "T")` on page `usage/p.md` → `image` with `src "images/x.png"`, `alt "A"`, `title "T"`;
- an image mixed with text → an `unsupported-markdown` error and an `html_block` holding the paragraph's source;
- `:::note` and `::::internal` holding a `:::note`;
- a definition list with two descriptions;
- `---` → `horizontal_rule`;
- `<!-- c -->` → `html_block` with `raw "<!-- c -->"`;
- `[^1]` and `[^1]: Note.` → `footnote_ref` and `footnote_definition`;
- `host:443` → text;
- `:c[x]{k=v}` → text `x` with mark `directive {name:"c", attrs:{k:"v"}}`;
- `:internal[x]` → mark `internal_phrase`;
- `:::other` → `unsupported-markdown`;
- `[a][r]` with a definition → an inline `link` mark, plus a `link-definition` info problem.

`TestFromMarkdownPageFields` checks that front matter gives an ordered `Front`, that `Title` is the first top-level H1, and that a page with no H1 gives `Title ""`.

`TestFromMarkdownAllocatesInPreorder` uses a recording `IDs`. It asserts the page id is first and the order is `doc` children depth-first.

`TestFromMarkdownUntidyPages` (Review Focus 5) checks that the same page with `\r\n` and a BOM gives JSON identical to the clean page. It also checks that a page that is only body text and a page that is only front matter both convert with no problems.

- [ ] **Step 2: Run them and see them fail**

Run: `go test ./internal/books/tree/ -run TestFromMarkdown`
Expected: FAIL.

- [ ] **Step 3: Implement `frommd.go`**

Map each `Block.Kind` and `Inline.Kind` to the schema tables above. A `footnoteDefinition` block becomes a `footnote_definition` with `label` from `Block.Label`, holding one `paragraph` of its `Inlines`; `frommd.go` doesn't look at the source for it.

To build inline content, flatten the `Inline` tree into text runs carrying the marks of their ancestors (sorted with `SortMarks`), merging adjacent runs with equal marks. `inlineCode` becomes a run with a `code` mark.

To resolve a relative image `src`, use `anchors.ResolveLink(book+"/"+path, src)`. When it stays in the same book, keep the path under the book. When it leaves the book, the paragraph becomes an `html_block` holding its source, with an `unsupported-markdown` error. Keep a `src` with a scheme, a leading `/` or a leading `#` as written.

For an unsupported construct, take the raw source from `src[Block.Start:Block.End]`.

- [ ] **Step 4: Run the tests and see them pass**

Run: `go test ./internal/books/tree/`
Expected: PASS.

- [ ] **Step 5: Commit**

Commit with the message `books/tree: FromMarkdown`, plus the trailer.

### Task 6: Resolving links

**Files:**
- Create: `internal/books/tree/links.go`
- Test: `internal/books/tree/links_test.go`

**Interfaces:**
- Consumes: Task 5's pages, `HeadingSlugs` (Task 3), `anchors.ResolveLink` (`links.go:65`).
- Produces: the Shared Contract's `LinkResolver`, plus:

```go
func ResolveLinks(p *Page, links LinkResolver) []Problem // rewrites relative link/title_link hrefs in place;
	// a link to p's own book+path, or a bare #slug, resolves against p itself (p.ID as it is now);
	// idempotent: page: and external hrefs are left alone
func PagesResolver(pages Pages) LinkResolver // Page by Book+Path; Heading by HeadingSlugs, else a node with that id
func RelativeLinks(from *Page, pages Pages) func(pageID, nodeID string) (string, bool) // as "Links in Markdown"
```

- [ ] **Step 1: Write the failing tests**

`TestResolveLinks` uses three pages: `architecture/usage/jam/a.md` with headings "Zoom" and "Zoom", `architecture/usage/b.md`, and `help/c.md`. It is a table of href → want:
- `b.md` from `a.md`'s directory is dead, but `../b.md` → `page:<b>`;
- `#zoom-1` → `page:<a>#<second heading id>`;
- `a.md#zoom` → `page:<a>#<first>`;
- `../../../help/c.md` → `page:<c>`;
- `https://x/y.md` is unchanged;
- `page:p9` is unchanged;
- a `title_link` resolves the same way;
- the link's `title` attr survives.

`TestResolveLinksKeepsWhatItCannotResolve` (Review Focus 4):
- `nope.md` keeps its href and gives one `dead-link` info problem;
- `b.md#gone` → `page:<b>` with `attrs.fragment "gone"` and one `link-fragment` info problem;
- `x.html` is unchanged with no problem.

`TestResolveLinksIsIdempotent` checks that a second call changes nothing and returns no problems.

`TestRelativeLinks` checks, from `a.md`:
- `(a, "")` → `a.md`;
- `(a, zoom-1 heading)` → `#zoom-1`;
- `(b, "")` → `../b.md`;
- `(c, "")` → `../../../help/c.md`;
- `(b, a non-heading node)` → `../b.md#<node id>`;
- an unknown page → `ok false`.

`TestFromMarkdownWithResolver` checks that `FromMarkdown(…, PagesResolver(pages))` gives the same `Doc` as `FromMarkdown(…, nil)` followed by `ResolveLinks`.

- [ ] **Step 2: Run them and see them fail**

Run: `go test ./internal/books/tree/ -run 'TestResolveLinks|TestRelativeLinks|TestFromMarkdownWithResolver'`
Expected: FAIL.

- [ ] **Step 3: Implement `links.go`, and wire `ResolveLinks` into `FromMarkdown`**

Decode with `url.PathUnescape` before resolving, as `anchors.PageLinks` does. A relative path is computed by trimming the common directory prefix of the two paths under the books root.

- [ ] **Step 4: Run the tests and see them pass**

Run: `go test ./internal/books/tree/`
Expected: PASS.

- [ ] **Step 5: Commit**

Commit with the message `books/tree: links to page and node ids`, plus the trailer.

### Task 7: Reading id tags

**Files:**
- Modify: `internal/books/tree/frommd.go`
- Test: `internal/books/tree/idtags_test.go`

**Interfaces:**
- Consumes: Task 5.
- Produces: `FromMarkdown` honours tags as specified in "The Markdown form, with id tags". It also exports `const IDPattern = "n[0-9a-z]+"` (phases 4–5 validate agent input with it).

- [ ] **Step 1: Write the failing tests**

`TestFromMarkdownReadsTags` is a table with one row per row of the tag table. Each row is the example Markdown, and asserts that the tagged nodes have exactly those ids, that the tags are gone from the text, and that a `pageIDOnly` (an `IDs` whose first `Next` gives the page's id and whose every later call runs `t.Fatal`) is called exactly once when every block is tagged: the page id, and no block id. Extra rows:
- `* {#n12}` → an empty `list_item`;
- `* {#n12}\n\n      code` → an item whose first child is the code;
- `| {#n23} {#n24} | b {#n25} |` → an empty first cell;
- `:::note{#n9}`;
- ```` ``` {#n30} ```` → `language ""`;
- ```` ```mermaid alt="Flow" {#n31} ```` → a `diagram` `n31` with `alt "Flow"`;
- a tag comment before a table;
- a tag comment as the last child → dropped;
- a heading whose text ends in `` `{#n5}` `` (code) → not a tag.

`TestFromMarkdownTagMistakes` (Review Focus 2):
- the same id on two paragraphs → the second gets a fresh id and a `duplicate-id` error with `Node` set;
- `{#x1}` → stays as text;
- `text{#n5}` with no space → text;
- a row whose leading tag was dropped, `| b {#n24} |` → the row gets a fresh id and the cell keeps `n24`;
- an item with only its paragraph tag, `* text {#n13}` → a fresh item id and the paragraph `n13`.

- [ ] **Step 2: Run them and see them fail**

Run: `go test ./internal/books/tree/ -run 'TestFromMarkdownReadsTags|TestFromMarkdownTagMistakes'`
Expected: FAIL.

- [ ] **Step 3: Implement tag reading in `frommd.go`**

Strip tags from the built inline runs, not from the source, so that offsets in the parser view stay valid. Track the ids used on the page in a set.

- [ ] **Step 4: Run all tree tests and see them pass**

Run: `go test ./internal/books/tree/`
Expected: PASS.

- [ ] **Step 5: Commit, then open PR 1b**

Commit with the message `books/tree: read {#id} tags`, plus the trailer. Open PR 1b with the title `<unit>: books/tree FromMarkdown, links and id tags (block model 1b)`.

---

## PR 1c — tree to Markdown, the round trip, and the docs

### Task 8: `ToMarkdown`

**Files:**
- Create: `internal/books/tree/tomd.go`
- Test: `internal/books/tree/tomd_test.go`

**Interfaces:**
- Consumes: Tasks 1–7.
- Produces: `func ToMarkdown(p *Page, o MarkdownOptions) string` and `type MarkdownOptions struct{ IDs bool; Links func(pageID, nodeID string) (string, bool) }`. `Marks *Overlay` is added by phase 2; see "Contract notes".

- [ ] **Step 1: Write the failing tests**

`TestToMarkdown` is a table of `{name, md}` in canonical form, one row per bullet of "Canonical output". Each row asserts `ToMarkdown(FromMarkdown(md)) == md`. With `IDs: true`, it asserts the output equals the row's `tagged` column, and that `FromMarkdown` of that gives the same JSON.

`TestToMarkdownEscapesOnlyWhatWouldParse` (Review Focus 1) is a table of `{text, wantMD}` for a paragraph holding one plain text node:
- `snake_case` → `snake_case`;
- `a * b` → `a \* b`;
- `"x\n1. y"` → `"x\n1\\. y"`;
- `"x\n# y"` → `"x\n\\# y"`;
- `host:443` → unchanged;
- `:c[x]` → `\:c\[x\]`;
- `<name>` → `\<name>`;
- `a & b` → unchanged;
- `&amp;` → `\&amp;`;
- `ends {#n5}` → `ends \{#n5}`;
- `` `x` `` → `` \`x\` ``;
- `[x]` → `\[x\]`;
- `~a~` → `\~a\~`.

Every row also asserts that `FromMarkdown(wantMD)` gives back exactly `text`.

`TestToMarkdownKeepsAdjacentListsApart` (Review Focus 3) checks two sibling `bullet_list` nodes:
- with `IDs: false`, they render with `*` then `-` and reparse to two lists;
- two `ordered_list` nodes render with `.` then `)`;
- with `IDs: true`, they still reparse to two lists with their ids.

`TestToMarkdownFencesOutlastTheirContent` (Review Focus 5) checks that a code block holding a ```` ``` ```` line gets a ```` ```` ```` fence, that an `internal` holding a `note` gets `::::`, and that a code block holding `:::` inside a `note` reparses unchanged.

`TestToMarkdownRendersUnresolvedLinksVerbatim` (Review Focus 4) checks that `page:p9#n4` with nil `Links` is written `[t](page:p9#n4)` and reads back the same. It also checks that a link with `attrs.fragment "gone"` writes `../b.md#gone`, and that a dead `nope.md` link is unchanged.

`TestToMarkdownFrontMatter` covers the three field forms, and checks that the 195 front matters of the snapshot reproduce through `Front` (they're compared in Task 9).

- [ ] **Step 2: Run them and see them fail**

Run: `go test ./internal/books/tree/ -run TestToMarkdown`
Expected: FAIL.

- [ ] **Step 3: Implement `tomd.go`**

Write a block writer that carries the indent prefix, such as `"  "` or `"> "`, and a tight flag. The tests determine everything except how inline marks are opened and closed, which works like this:

```text
runs := the block's inline nodes; stack := open marks, outermost first
for i, run := range runs:
    close from the top of stack every mark not in run.marks, and every mark above it (remember the ones above that run still has)
    to open := run.marks not on stack, plus the remembered ones
    sort to open by how many consecutive runs from i carry the mark (longest first), ties by rank
    write each opening delimiter, push it; write the run (escaped, or as a code span when it has the code mark)
close everything left
```

Choose the `_` or `*` delimiter for `em` when the closing position is known: look ahead to the run where the mark ends.

- [ ] **Step 4: Run the tests and see them pass**

Run: `go test ./internal/books/tree/`
Expected: PASS.

- [ ] **Step 5: Commit**

Commit with the message `books/tree: ToMarkdown with id tags`, plus the trailer.

### Task 9: The round trip, and the test over cove's books

**Files:**
- Create: `internal/books/tree/roundtrip.go`, `internal/books/tree/roundtrip_test.go`, `internal/books/tree/snapshot_test.go`, and `internal/books/tree/testdata/cove-metafore.tar.gz` (`cp internal/books/anchors/testdata/cove-metafore.tar.gz internal/books/tree/testdata/`, so that phases 2–3 read the tree copy and phase 6 can delete `anchors`' copy)

**Interfaces:**
- Consumes: everything above, plus `anchors.Strip` (`anchors.go:175`), `anchors.StripMarks` (`markapply.go:26`) and `anchors.ParseSyntax`.
- Produces:

```go
func NormalizeMarkdown(pagePath, src string) string // the nine rules of "The normalisation the round trip tolerates"
func RoundTrip(src string, p *Page, links LinkResolver, o MarkdownOptions) []Problem
```

`RoundTrip` makes three checks, and reports at most one problem for each:
1. **Text.** `NormalizeMarkdown(ToMarkdown(p, o without IDs))` must equal `NormalizeMarkdown(src)`. Otherwise it reports `round-trip-text`, a decision, naming the first differing line.
2. **Ids.** It reparses `ToMarkdown(p, o with IDs)` with an `IDs` that records every call, sets `q.ID = p.ID`, and runs `ResolveLinks(q, links)`. The JSON of `q.Doc`, `q.Front` and `q.Title` must equal `p`'s, and exactly one id may have been allocated: the page's (see "Ids"), which `q.ID = p.ID` replaces. A second call means a block lost its tag. Otherwise it reports `round-trip-ids`, an error.
3. **Tree.** It reparses the untagged text with an `IDs` that replays `p`'s ids in pre-order (page id first), sets `q.ID`, and runs `ResolveLinks`. The JSON must be equal. Otherwise it reports `round-trip-tree`, an error.

- [ ] **Step 1: Write the failing tests**

`TestNormalizeMarkdown` is a table with one row per rule. Each row gives two inputs that must normalise equal and one near miss that must not (for example, a changed word in a table cell).

`TestRoundTripReportsEachKind` covers four cases:
- a page whose tree drops a link title (built by hand) gives `round-trip-text` plus `round-trip-tree`;
- a setext heading page gives only `round-trip-text` (decision);
- a tree with an untaggable block (for example a hand-built `paragraph` without an id) gives `round-trip-ids`;
- a clean page gives none.

`TestRoundTripOverCovesBooks` in `snapshot_test.go`:
- Read `testdata/cove-metafore.tar.gz` (the copy this task adds) with a local `snapshotFS(t)`, a copy of `anchors`' `tarFS` (`golden_test.go:306`), because test helpers don't cross packages.
- For every `.md` file under `metafore/books/` except those whose base name is `nav.md` or `changes.md` (phase 3 holds nav as book data, and the changes page is generated; use a path check like `books.IsNav`'s, because `tree` must not import `internal/books`), set `src := anchors.Strip(text)`, book = first segment, path = the rest.
- Pass 1: `FromMarkdown(book, path, src, counter, nil)`, with one shared `Counter`, collected into `Pages`.
- Pass 2: `ResolveLinks(p, PagesResolver(pages))`. Assert no `link-fragment` problem and no error. The snapshot's pages have no dead links; assert `dead-link` count == 0.
- Assert `Validate(p.Doc)` is empty.
- Assert `RoundTrip(src, p, PagesResolver(pages), MarkdownOptions{Links: RelativeLinks(p, pages)})` is empty for every page. Each failure reports `t.Errorf("%s: %s", path, problem.Message)`.
- Assert the page count is 195, and that 195 pages have a non-empty `Front`.

`TestRoundTripOverLiveBooks` does the same over `../../../metafore/books`, with `src := anchors.StripMarks(text)` and the same `nav.md` and `changes.md` exclusions. It calls `t.Skip` when the directory doesn't exist (phase 6 removes it), and makes no assertion on the dead-link count.

- [ ] **Step 2: Run them and see them fail**

Run: `go test ./internal/books/tree/ -run 'TestNormalize|TestRoundTrip'`
Expected: FAIL.

- [ ] **Step 3: Implement `roundtrip.go`, then make the corpus pass**

Fix failures in `FromMarkdown` or `ToMarkdown`, never by widening `NormalizeMarkdown` beyond its nine rules (see "The normalisation the round trip tolerates").

- [ ] **Step 4: Run the whole package and anchors, and see them pass**

Run: `go test ./internal/books/tree/ ./internal/books/anchors/ && just lint`
Expected: PASS, with `TestRoundTripOverCovesBooks` covering 195 pages.

- [ ] **Step 5: Commit**

Commit with the message `books/tree: RoundTrip, and the round trip over cove's books`, plus the trailer.

### Task 10: The owner doc, through a Jam request

**Files:**
- Modify (via `book_export`): `metafore/books/architecture/usage/jam/books-tree.md` (new), `metafore/books/architecture/nav.md`, `metafore/books/architecture/INDEX.md`, `metafore/books/architecture/usage/jam/books.md` (front matter only), and the books' `.manifest` lines `book_export` rewrites.

- [ ] **Step 1: Create the request**

Call `request_create` with unit = this phase's work item, title `The block model's tree package`, and changelog `New page: books-tree.md, the block model's nodes, ids, and Markdown form.`

- [ ] **Step 2: Write the pages with `request_edit`, in one call**

- `add-page` `architecture/usage/jam/books-tree.md`:
  - Front matter:
    - `summary`: "The block model's tree (`internal/books/tree`): node and mark types and their attrs, node and page ids, the Markdown form with `{#id}` tags, links to page and node ids, and the conversion's round trip and its normalisation."
    - `read_when`: "You are changing `internal/books/tree` or `anchors.ParseSyntax`, reading or writing a page's Markdown with id tags, or a conversion reports a round-trip problem."
    - `owns`: "the block model's schema, ids, Markdown form and round trip. Does NOT own how trees are stored (books.md) or requests' edits (books-requests.md)."
    - `prereqs`: `books.md`
    - `tier`: `leaf`
    - `updated`: the day.
  - Sections, each holding only what this plan decides:
    - "The node model": the two schema tables and the mark ranks, and the note that JSON is ProseMirror's.
    - "Ids": the format and the pre-order allocation.
    - "The Markdown form": the tag table and the reading rules, the link forms, and the canonical output.
    - "Converting and the round trip": the nine normalisation rules, the problem table, and the fact that the model isn't live until a project is switched (phase 3).
- `insert` into `architecture/nav.md`, after `* [](usage/jam/books-map.md)`: `    * [](usage/jam/books-tree.md)`.
- `insert` into `architecture/INDEX.md`, after the `books-map.md` row: a row `| [](usage/jam/books-tree.md) | <read_when above> |`.
- `front` on `architecture/usage/jam/books.md`, field `owns`: append "the block model's tree and its Markdown form (books-tree.md)" to its "Does NOT own" list.

- [ ] **Step 3: Check it, and propose it**

Call `request_read`. Expected: Check state ready, with no findings. Then call `request_propose`, and wait for approval in the unit's work log.

- [ ] **Step 4: Export and commit**

After approval, run `book_export` with `dir` = the checkout root and `request` = the request's id. Then run `git add metafore/` and commit with the message `docs: books-tree.md, the block model's tree (block model phase 1)`, plus the trailer.

- [ ] **Step 5: Open PR 1c**

Title: `<unit>: books/tree ToMarkdown and the round trip over cove's books (block model 1c)`. The body links this plan and states the round trip's result (195 pages, 0 problems). It ends with the Claude Code line.

---

## Contract notes

1. **Additions to the Shared Contract: resolved.** The roadmap's contract lists them (`Pages` in phase 1; `Counter`, the attr accessors, `NewNode`, `Text`, `SortMarks`, `Validate`, `HeadingText`, `HeadingSlugs`, `ResolveLinks`, `PagesResolver`, `RelativeLinks`, `IDPattern`, `NormalizeMarkdown`, `RoundTrip`, `anchors.ParseSyntax`; `title_link`, `tight`, `fragment`).
2. **`MarkdownOptions.Marks *Overlay`: resolved.** The roadmap marks the field and `Overlay` as phase 2's; this phase's struct has `IDs` and `Links` only.
3. **`links` may be nil and `ResolveLinks` is a second pass: resolved.** Phase 3's conversion runs `FromMarkdown(…, nil)` then `ResolveLinks(p, PagesResolver(all))`; a caller that needs a page id sets `p.ID` first.
4. **Id-tag positions: resolved.** Roadmap decision 8 now says this plan's table: at the end of a text block's text, after a container's marker, and leading the first cell for a table row.
5. **Untagged cells: resolved, no positional matching.** Phase 4 reads tags only through `FromMarkdown`; an untagged cell in a tagged row gets a fresh id, so it shows as a removed and an added cell.
6. **Soft line breaks stay `"\n"`: resolved** (roadmap decision 17): phase 2's word diff treats them as whitespace, and phase 5 shows them as spaces (Tasks 2 and 8).
7. **`Page.Title` is the H1's rendered text (`HeadingText`): resolved.** Phases 2 and 3 take titles from the tree with the same rule.
8. **The snapshot: resolved.** Task 9 copies it to `internal/books/tree/testdata/cove-metafore.tar.gz` (roadmap decision 15); Task 4's anchors test keeps reading `anchors`' copy.
9. **`diagram` and `html_block`: resolved.** A diagram's source is its text child, like `code_block`, and its alt text is `attrs.alt`, read from and written to the fence's info string as `alt="…"`, since today's books require it (`web/app/src/books/render/diagrams.ts` makes a fence without one an error); `html_block` keeps `attrs.raw` (roadmap decision 6). Phase 2's Check reports a diagram without alt, and phase 5 renders and edits it.
10. **One `Next()` call for the page id: resolved.** `FromMarkdown` takes no page-id parameter and always allocates the page's id first ("Ids"); tests that forbid fresh ids allow that one call.
