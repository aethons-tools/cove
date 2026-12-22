---
summary: "The books' pages kept in the Markdown MDXEditor writes, so the Books view's page editor changes only what a person changes: web/app/scripts/books-roundtrip.ts (the measurement and its report, --check and --write), scripts/books-roundtrip-check.sh picking the pages, `just books-roundtrip`, `books-roundtrip-check` and `books-roundtrip-write`, the gate's books leg, and what MDXEditor changes that the check can't see."
read_when: The gate's books leg fails on a page you changed, you are writing a book page and want it in the editor's form, you are changing MDXEditor's settings or version, or you are reading the round trip's report.
owns: web/app/scripts/books-roundtrip.ts and its comparison (books-roundtrip-compare.ts and its test), web/app/books-roundtrip-report.md, scripts/books-roundtrip-check.sh and its test, and the gate's books leg
prereqs: manual.md for the books and their builds
tier: leaf
updated: 2026-12-22
---

# The books in MDXEditor's form

The Books view's page editor is built on MDXEditor (`@mdxeditor/editor`).
It loads a page's Markdown and writes Markdown back,
in a form of its own:
`_` for emphasis, `| - |` delimiter rows in tables, a strong link as `[**x**](y)`, its own escapes,
and list items' continuation lines indented.
The pages under `metafore/books/` are kept in that form (COV-916),
so an edit in the editor changes only the blocks a person changes.

## The round trip

`web/app/scripts/books-roundtrip.ts` loads each page into MDXEditor, rendered in jsdom with the page editor's settings and locks, which it imports from the editor's `web/app/src/books/edit/markdown.ts`,
takes its Markdown back, and compares the two block by block,
as Jam compares an edited page with its base:
code blocks and tables on their exact text, any other block on its anchor hash
(`web/app/scripts/books-roundtrip-compare.ts`, which `npm test` tests).
A block that comes back where the page had none counts as changed, as one that comes back changed or not at all does.
The page editor locks some blocks, and MDXEditor writes them back as they are:
definition lists, `mermaid` fences, request anchors (`mf-*`), and team-only content.
A second pass edits team-only content in place, and compares the blocks in `:::internal` blocks
and the blocks with `:internal[]` in a line too.

It has three modes:

* **Measure** (`just books-roundtrip`): every page, into the report `web/app/books-roundtrip-report.md`, with each changed block.
  It prints PASS or FAIL and exits 0 either way.
* **Check** (`just books-roundtrip-check`): no report;
  it fails naming each block that came back changed, with its page, its kind, and what changed.
  `--changed REF` checks the pages changed since `REF`,
  or every page when the round trip, the parser and editor settings it imports, or `web/app/package-lock.json` changed;
  paths check the pages among them
  (`scripts/books-roundtrip-check.sh` picks them: the Markdown under `metafore/books/`, but `nav.md`).
* **Write** (`just books-roundtrip-write <page>…`): writes back to each page what MDXEditor gives back for it,
  with team-only content edited in place.
  Normalize a page this way, not by hand.

A full run takes minutes, so the gate's `books` leg checks only the pages a change touches ([](DEVELOPMENT.md#ci-the-merge-gate)).
When the check fails on your page, run the write on it, and read the diff:
the write changes the form, but a few sources come back reading differently.
Fix those by hand first:

* An HTML comment is dropped: make it a `:::internal` block ([](manual.md#marking-content-internal)).
* Emphasis inside a word, such as `*n*th`, comes back as character references: reword it so the emphasis covers whole words, such as `*n*-th`.
* A `\` at a line's end is a hard break: write what was meant.

## What the check can't see

The anchor hash ignores whitespace, so the check passes a block whose spacing changed.
MDXEditor writes every list tight: it drops the blank lines between the blocks in a list item,
so a loose list renders with less space between its items.
Three pages keep loose lists, as the editor would tighten them:
`usage/jam/push.md`, `usage/jam-colima/docker-in-sandbox.md` and `usage/jam-hub/gcp.md`.
