---
summary: "The team site's books (\"Jam books\": the Jam manual and the architecture book, each a folder under metafore/books/ that the book build builds; the process book is its own site, built by aethons-tools/jam-config), the book and version panel, goal's changes (Goal as main with its requests applied, the frozen goal branch, and the book build's Changes page and change marks), its full-text search (Pagefind, team site only), and its look (the book build's style sheet, with Jam's accent)."
read_when: You are adding a book to the team site (Jam books) or changing how this one is published, looking for the process book, touching search or the book switcher, writing a Changes page or change marks, how Goal shows requests, or changing the team site's look.
owns: the team site's books (the folders scripts/manual-books.sh builds, and the book and version panel), the architecture book's branch-to-version mapping, goal's changes (how Goal shows requests, the Changes page, the change marks and IDs), search (Pagefind on the team site, and the check that keeps it out of the customer manual), and the team site's look (Jam's accent in the book build's style sheet). Does NOT own the book build (protophor's book-build.md) or the versions and builds (manual.md).
prereqs: manual.md for the manual, its versions and its builds
tier: leaf
updated: 2026-12-13
---

# Books and search on the team site

* **Books.** The team site, titled _Jam books_ (the customer
  manual stays _Jam manual_), hosts several books,
  each a folder under `metafore/books/` with a `book.yml` ([The books' Markdown](https://aethons-tools.github.io/protophor/architecture/next/markdown-books.html)):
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
* **Search** is [Pagefind](https://pagefind.app) (pinned in `third_party/protophor/package.json`),
  on the team site only ([The site](https://aethons-tools.github.io/protophor/architecture/next/book-build.html#the-site) says why),
  and `scripts/manual-books.sh` fails if a search index ends up in the customer manual.
  After the team site is written, Pagefind indexes every book and version, internal content included
  (the site is Access-gated), into `pagefind/` at the site root.
  The team layout has the search box and an "In this book" filter, which filters on the book's name.
* **The look** of both sites is the book build's style sheet, `third_party/protophor/bookbuild/ui/book.css`
  ([The site](https://aethons-tools.github.io/protophor/architecture/next/book-build.html#the-site)),
  with Jam's accent, `#a8285a`, and `#e07aa5` in the dark theme.
  The books don't use the shared UI layer in `standards/ui/`.

## Goal's changes

Goal is `main` with All requests applied
(`scripts/manual-books.sh site`, [](manual.md)): each request's text is in place,
marked with its name and title, and what it removes is shown struck out
([Applying requests](https://aethons-tools.github.io/protophor/architecture/next/book-build.html#applying-requests)).
A request in conflict is left out, with a warning.
The requests' format, and the anchors that mark what each changes, are in [Requests](https://aethons-tools.github.io/protophor/architecture/next/metafore-requests.html).
Since cove's cutover, `metafore/requests/` is gone: cove's requests are written in Jam,
and Goal is the same as Next ([Cutting over](usage/jam/books-copy.md#cutting-over)).
The gate's `books verify` step runs `jam books verify` instead of the requests' Check:
it fails when a page under `metafore/books/` differs from its book's `.manifest` ([](usage/jam/books-copy.md)).

Before requests, Goal was the `goal` branch.
That branch is frozen (COV-586): its open changes became requests,
and its books are still in AsciiDoc.
Nothing on `main` builds or checks them, and the team site's Goal is built from `main`.
A push to `goal`, or a pull request into it, still runs that branch's own copy of the `gate` workflow,
whose `changes` job checks `goal`'s change marks with Antora.
A push to `goal` also runs its copy of the team site's workflow,
which builds the site from `main` and deploys it.

The book build can still show change marks in a Markdown book
([Goal's change marks](https://aethons-tools.github.io/protophor/architecture/next/markdown-books.html#goals-change-marks)),
though no book has them.
When a page is compared with its text in another version,
`changes.js` shows each place where the two differ as a _change site_:
the old text, the new text marked, and links to the change and to its previous and next site
([Rendering a page](https://aethons-tools.github.io/protophor/architecture/next/book-build.html#rendering-a-page)).
Each mark names a section of the book's Changes page, `changes.md`.
The page has one level-2 section per change, whose heading starts with the change's ID (`## COV-508: A title`),
with a description of the change and links to its proposal and build issue.
The build puts the page at the top of the nav and ends each section with links to its change sites.
