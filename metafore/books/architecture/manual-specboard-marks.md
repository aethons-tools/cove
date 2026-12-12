---
summary: "How the spec whiteboard keeps a topic's change marks in step with its difference from goal (`manual/specboard/src/marks.js`), running the book build's comparison, `changes.js`, per topic (`src/compare.js`): the mark rules, when they apply and as whose edit, the preview's change sites, the page tree's flags and the Changes tab."
read_when: A whiteboard topic's marks are missing, wrong or keep changing, its preview shows Not marked, its change sites, flags or Changes tab look wrong, or you are changing manual/specboard/src/marks.js or src/compare.js.
owns: How the whiteboard places and removes change marks, its per-topic run of the book build's changes.js, the preview's change sites, the tree's change flags, the Changes tab and GET /api/topics/<topic>/changes. Does NOT own what the marks mean or the Changes page (manual-books.md), the marks' syntax (markdown-books.md), or the whiteboard's screen and preview (manual-specboard.md).
prereqs: manual-specboard.md for topics, the screen and the preview; manual-books.md ("Goal's changes") for the marks changes.js reads
tier: leaf
updated: 2026-12-12
---
:::mf-change{req=COV-661 id=2}

# Spec whiteboard: change marks

The whiteboard keeps a topic's change marks in step with its difference from `goal`,
so the books' build with its check for unmarked differences passes on the topic, and nobody types a mark.
The difference is the topic's against its merge base with `origin/goal`.

## The marks

The server uses the marks of [Goal's change marks](markdown-books.md#goals-change-marks),
each naming the topic's change id, `<id>` ([Topics](manual-specboard.md#topics)):

* A block whose text differs goes inside a `:::change{id=<id>}` container,
whose fence is longer than any colon fence in the blocks it holds (`::::change` around a `:::note`),
and a run of such blocks, or a section whose blocks all differ, goes inside one.
A block that differs only by its mark is not a difference.
* A new page gets `change: <id>` in its front matter.
So does a page whose title changed, since a title takes no mark of its own;
another change's `change:` on it becomes this topic's.
* Removed text with no new text in its place gets a `::change{id=<id>}` line where it was,
and a removed page gets `::change{id=<id> removed=<path>.md}`
at the end of the topic's section of its book's Changes page.
* A block that goes back to its `goal` text loses its mark, and so does a removed text or page that comes back.

A block already marked with another change, that this topic edits, takes this topic's mark:
a block has one change.
Where this topic removes text at another change's `::change` mark, its own mark goes first.
If the other change has no site left, the build fails on its section of the Changes page,
and the person and the session decide what that section says.
On a block this topic changed, a mark typed by hand is kept if it names this topic's change id and is replaced if not.
On a block it didn't change, the server removes a mark that names this topic's change id and leaves any other.

In an AsciiDoc book ([AsciiDoc books](manual-specboard.md#asciidoc-books)),
the marks are the ones `standards/extensions/changes.js` reads, by the same rules:
`[change=<id>]` on a block or section, `:page-change: <id>` in a page header,
and `change::<id>[]` for removed text or, with `removed=<page>.adoc`, a removed page.

## When and as whose edit

The server marks a topic 1 s after the last edit:
typing, the session's edit to an open page, **New page**, or **Remove**.
Every 15 s it also compares each open topic, for the session's edits to pages nobody has open.
It compares only the pages that differ from the merge base, and skips a topic whose pages have not changed since it last looked.

On an open page, the marks are an edit of the server's own to the page's Yjs document,
so they show in every editor at once and move nobody's cursor or comment
([Co-editing](manual-specboard-coediting.md)).
A page nobody has open is written on disk, unless it changed since the server read it.
A checkpoint credits the marks to nobody: the edit that caused them is already credited.
The exception is a page on disk that the session changed since the server last looked (every 15 s):
its marks go with the session's edit, credited to the session.

## Running the comparison per topic

`src/compare.js` runs the book build's `changes.js` ([Goal's changes](manual-books.md#goals-changes))
on the topic's changed pages, each against its text on `goal` (as the version `base`), and each book's Changes page.
Links and images resolve against the topic's own catalog, for both versions.
So what counts as a difference, a change site's old text, its anchor, and its previous and next links are the book build's own;
the whiteboard has no comparison of its own.
`changes.js` returns, for each page, the blocks it found new or changed, with their source offsets, and where text was removed,
and `src/marks.js` turns that into the marks ([The marks](#the-marks)).
A preview runs it on the open page and the Changes pages only.
For an AsciiDoc book, `src/compare.js` runs `standards/extensions/changes.js` as Antora would, with the same results.

## In the screen

* **Preview**: a page that differs from `goal` renders with its change sites, as the team site shows them:
the old text, the anchor, and the links to the change and to the previous and next site of the topic, in nav order.
Until the marks land, 1 s after typing stops, a new difference shows under the change **Not marked**.
* **Pages**: each new page is flagged `+`, each changed one `●`,
and the removed pages are listed, struck through, under **Removed** at the end of their book.
* **Changes** tab: every change site of the topic, in nav order, and its removed pages.
A site opens its page at the site.

`GET /api/topics/<topic>/changes` returns the same:
`pages` (each changed page, `new` or `changed`), `removed`, and `sites` (`file`, `anchor`, `change`, `n`, `title`).

## Limits

* In an AsciiDoc book, a block that comes from an `include::` is compared but never marked: its lines are another file's.
* A container's fences go on their own lines, and a blank line separates each fence from the text around it.
* The `goal` the topic is compared with is the newest the server has fetched:
when it opens the topic, when it merges origin's topic branch into it, and at Propose.
After the session merges a `goal` the server hasn't fetched, the marks treat that `goal`'s changes as the topic's
until the next of these.
* With no `origin/goal` to compare with, the preview renders the page without its change sites.

:::
