---
summary: The team site's books (Antora components on "Jam books"—the Jam manual and the architecture book from docs/, pulled in by manual/extensions/books.js; the process book is its own site, built by aethons-tools/jam-config), goal's changes (the Changes page, `:page-change:`, `[change=…]` and `change::…[]` marks, upper-case change IDs, standards/extensions/changes.js) with the gate's check on goal (`just manual-changes`), its full-text search (@antora/lunr-extension) with the UI contract it needs, and its UI (spring-io/antora-ui-spring, pinned and sha256-verified, plus the shared supplemental files in standards/ui/supplemental).
read_when: You are adding a book to the team site, looking for the process book, touching search or the book switcher, writing goal's Changes page or change marks, the gate's change-mark check on goal, how Goal shows requests, or changing or bumping the team site's UI bundle.
owns: the team site's books (the content sources and manual/extensions/books.js), the architecture book's branch-to-version mapping, goal's changes (the Changes page, the change marks and IDs, changes.js on the team site, and the gate's check on goal, scripts/manual-changes.sh), search (@antora/lunr-extension and the UI's side of it), and how the team site uses the shared UI (scripts/manual-ui.sh, the playbooks' ui and site.keys)
prereqs: manual.md for the manual, its versions and its builds
tier: leaf
updated: 2026-12-12
---
# Books and search on the team site

:::mf-change{req=COV-594 id=6}
* **Books.** The team site, titled _Jam books_ (`site.title`; the customer
manual stays _Jam manual_), hosts several books, each an Antora component:
this manual is `jam`. The "…" button beside the book's name in the nav opens
the book and version panel: every component (`site.components`) and each of
its versions. To add a book, add a content source to
`antora-playbook.yml` (and `antora-playbook.local.yml` if it should build
locally): a repo `url`, `start_path` to the dir holding its `antora.yml`
(its own `name`, `title`, `nav`), and `branches`—or, for a book some
branches don't have yet, an entry in the `books` list of
`manual/extensions/books.js` (below). Its pages use this repo's UI and
extensions; `internal` applies to it as to `jam`. Never add one to
`antora-playbook.jam.yml`: the customer manual is `jam` alone
(`scripts/manual.sh` and the extension tests check it).
* **The process book** (how the team runs Jam's development) is not on this
site: it is its own site, built by `aethons-tools/jam-config`, at
https://process.aethons.tools.
* **The architecture book** (`architecture`, _Architecture_: how cove is
built) is this repo's `docs/` (`metafore/books/architecture/book.yml`; its layout is in
[](docs-asciidoc.md)). Its versions are the manual's: `release` is
`released`, `main` is `next`, `goal` is `goal`. On the team site it is an
entry in the `books` list (`dir: ..`, cove itself), not a content source,
because a branch without `metafore/books/architecture/book.yml` would fail the build (`release`
until the book is released; `goal` until `main` is merged in): `books.js`
skips such a branch with a warning (tests:
`manual/extensions/test/books.test.js`). The local playbook adds it as a content
source from your working tree, like the manual. Never in the customer
manual: `scripts/manual.sh` fails if an `architecture/` directory ends up in
it, and the extension tests check the customer playbook.
* **Search** is `@antora/lunr-extension` (pinned in `manual/package.json`),
enabled in the team and local playbooks only, as its index holds internal
content: the customer manual, embedded in Jam, has no search, and
`scripts/manual.sh` fails if a search index ends up in it. It writes `search-index.js` at the site
root (all books and versions, internal content included—the site is
Access-gated; about 50 KB today). The UI's side of the contract, in
`standards/ui/supplemental/partials/header-content.hbs` and `search.hbs`, all under `{{#if env.SITE_SEARCH_PROVIDER}}`:
`<input id="search-input" type="text">` inside `#search-field` (the results
dropdown attaches to it), an "In this book" checkbox
(`data-facet-filter="component:<name>"`), and
`{{> search-scripts}}` before `</body>` (the extension supplies that partial,
`lunr.js`, `search-ui.js` and `search.css`; the UI must not ship them). The
indexer reads only `article.doc` and takes the title from its `h1.page`, so
keep page content in them.
* **The team site's UI** (team and local playbooks) is
[`spring-io/antora-ui-spring`](https://github.com/spring-io/antora-ui-spring)
v0.4.26 (MPL-2.0); the customer manual keeps `manual/ui`, which has no
scripts (Jam's CSP, `script-src 'self'`, allows only script files from Jam's
origin), and must never use it. Antora's own `ui.bundle.url` fetch can't check
a checksum, so `scripts/manual-ui.sh` (run by `just manual`, `just
manual-site` and `manual-site.yml`) runs the shared `standards/scripts/ui.sh`,
which downloads the release's `ui-bundle.zip` pinned in `standards/ui/spring.pin`
to `manual/build/ui-spring.zip` (git-ignored), checks its sha256
(it fails, keeping nothing, on a mismatch); the playbooks read that path, and
`runtime.fetch` stays false. **To bump it**, change the pin in jam-config
(`standards/README.md`, "Changing it").
* **The additions on the theme** are shared: `standards/ui/supplemental/`
(`ui.supplemental_files`), a copy from `aethons-tools/jam-config` that this
repo never edits (`standards/README.md` says what each partial does, and
its licence). The playbooks give it the site's look: the brand in the header
is `site.title`, and `site.keys.book_accent` and `book_accent_dark` set the
accent, Jam's `#a8285a` and `#e07aa5`. Never edit the zip itself.
:::

## Goal's changes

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
:mf-change[[](docs-asciidoc.md)]{req=COV-594 id=7}).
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

:::mf-delete{req=COV-594 id=8}
For a build like the gate's:

* Antora camel-cases the keys of an extension's config, so a branch name
with `-` or `_` doesn't match its key in the `books` list's `version` map.
The script builds from two temporary branches, `jamchanges/base` and
`jamchanges/goal`, and maps them to `next` and `goal` in both the content
source and `books.js`. Without the map, `books.js` names a version after its
branch (`manual/goal-changes` builds as `manual-goal-changes`), and
`changes.js` compares only the versions it names.
* `books.js` skips `HEAD` as a branch, so a playbook that names `HEAD` builds
no architecture book to compare.
:::
