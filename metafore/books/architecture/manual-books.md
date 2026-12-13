---
summary: "The team site's books (\"Jam books\": the Jam manual and the architecture book, each a folder under metafore/books/ that the book build builds; the process book is its own site, built by aethons-tools/jam-config), the book and version panel, goal's changes (Goal as main with its requests applied, and the goal branch's Changes page and change marks), its full-text search (Pagefind, team site only), and its look (the book build's style sheet, with Jam's accent)."
read_when: You are adding a book to the team site (Jam books) or changing how this one is published, looking for the process book, touching search or the book switcher, writing goal's Changes page or change marks, the gate's change-mark check on goal, how Goal shows requests, or changing the team site's look.
owns: the team site's books (the folders scripts/manual-books.sh builds, and the book and version panel), the architecture book's branch-to-version mapping, goal's changes (how Goal shows requests, the Changes page, the change marks and IDs), search (Pagefind on the team site, and the check that keeps it out of the customer manual), and the team site's look (Jam's accent in the book build's style sheet). Does NOT own the book build (book-build.md) or the versions and builds (manual.md).
prereqs: manual.md for the manual, its versions and its builds
tier: leaf
updated: 2026-12-12
---
# Books and search on the team site

* **Books.** The team site, titled _Jam books_ (the customer
manual stays _Jam manual_), hosts several books,
each a folder under `metafore/books/` with a `book.yml` ([](markdown-books.md)):
this manual is `jam`, in `help/`.
The "…" button beside the book's name in the nav opens
the book and version panel: every book and each of its versions.
To add a book, add its folder to `books` in `scripts/manual-books.sh`.
Its pages use the book build; `internal` applies to it as to `jam`.
Never add one to the customer build: the customer manual is `help/` alone
(`scripts/manual-books.sh customer`).
* **The process book** (how the team runs Jam's development) is not on this
site: it is its own site, built by `aethons-tools/jam-config`, at
https://process.aethons.tools.
* **The architecture book** (`architecture`, _Architecture_: how cove is
built) is this repo's `metafore/books/architecture/`.
Its versions are the manual's ([Three versions](manual.md#three-versions)).
A branch without `metafore/books/architecture/book.yml`, such as one from before the book existed,
is skipped with a warning.
It's never in the customer manual, which is `help/` alone.
* **Search** is [Pagefind](https://pagefind.app) (pinned in `manual/package.json`),
on the team site only ([The site](book-build.md#the-site) says why),
and `scripts/manual-books.sh` fails if a search index ends up in the customer manual.
After the team site is written, Pagefind indexes every book and version, internal content included
(the site is Access-gated), into `pagefind/` at the site root.
The team layout has the search box and an "In this book" filter, which filters on the book's name.
* **The look** of both sites is the book build's style sheet, `manual/bookbuild/ui/book.css`
([The site](book-build.md#the-site)),
with Jam's accent, `#a8285a`, and `#e07aa5` in the dark theme.
The books don't use the shared UI layer in `standards/ui/`.

## Goal's changes

:::mf-change{req=COV-691 id=3}
**With `metafore/books/`**, Goal is `main` with All requests applied
(`scripts/manual-books.sh site`, [](manual.md)): each request's text is in place,
marked with its name and title, and what it removes is shown struck out
([Applying requests](book-build.md#applying-requests)).
A request in conflict is left out, with a warning.
The requests' format, and the anchors that mark what each changes, are in [](metafore-requests.md).
To review one request, `just manual --requests <id>` builds your working tree with it applied.
The gate's `requests check` step runs `just request check`, the requests' Check:
it prints every finding, and fails only on an error, a request the format can't read.
Goal built this way isn't compared with Next, so the change marks below don't apply to it.
The rest of this section is the `goal` branch's, which retires (COV-586).

Each book on `goal` (the manual and the architecture book) lists what
`goal` changes in it, and marks every place where it differs from `main`
(the goal branch: [](manual.md)). `antora-playbook.yml` loads the
shared `standards/extensions/changes.js` with `versions: {goal: next}`: it
compares each Goal page with its Next page, block by block, and shows each
marked place as a _change site_: the old text, the new text marked, and links
to the change and to its previous and next site.

* **The Changes page** is `changes.adoc` in each book's ROOT module, on `goal`
only. It has one level-2 section per change: the change ID as the section
ID (`[#COV-508]`), a title, a description of the change, and links to its
proposal and build issue. The extension puts the page at the top of the
nav and ends each section with links to its change sites, so the page is
not in `nav.adoc` or the docs map (the docs audit excludes it:
[Auditing the architecture book](markdown-books.md#auditing-the-architecture-book)).
* **The marks** name a section of the Changes page:
  * `:page-change: COV-508` in a page header marks the whole page; a new page
  needs it.
  * `[change=COV-508]` on a block marks that block; on a section, it marks
  the section's blocks too.
  * `change::COV-508[]` marks where text was removed with no new text in its
  place, and `change::COV-508[removed=old-page.adoc]`, on the Changes page,
  a page that `goal` removed.
* **Change IDs** are the build issue's key, in upper case (`COV-508`), not
`cov-508`: Vale's `Terms` rule flags `cov-` in a `change::` macro.
* **When a change ships**, its marks have no difference left to mark: drop its
section from the Changes page and its marks.
* **On the site**, the playbook sets `unmarked: show`: because `goal` can lag
`main` until the next merge, a difference with no mark is listed under the
change _Not marked_, and the site still builds.
* **The gate on `goal`** (the `changes` job in `.github/workflows/gate.yml`, on
pushes to `goal` and pull requests into it) runs
`scripts/manual-changes.sh`. It builds the commit under test as `goal`
against its merge base with `origin/main` as `next`, with `unmarked: error`.
It fails on a difference with no mark, a mark that names no section, and a
section with no change site. It reads committed content, not your working
tree: commit, then run `just manual-changes` before you push to `goal` or
open a pull request into it.
A commit with `metafore/books/` has no change marks: the job only builds its books,
and an error fails it ([Cove's builds of metafore/books/](book-build.md#coves-builds-of-metaforebooks)).
Its requests are checked by `just request check`, in every gate run.

:::
