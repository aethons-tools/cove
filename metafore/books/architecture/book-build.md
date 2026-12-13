---
summary: "Jam's book build (manual/bookbuild/, shipped in the spec-board skill): the unified plugins that turn a Markdown page into HTML (request anchors rendered as the as-is text, or with requests applied and marked, with a Requests page), the page catalog and nav, the render API that the site and the spec board share, the two layouts (team and customer, neither with inline script or style), how versions and books are assembled into a site, the site's catalog.json that Jam's page links read, its tests, and the one-time conversion from AsciiDoc."
read_when: You are changing how a book page renders, adding a Markdown extension or a layout, the book build fails on a page, the spec board's preview differs from the site, or you are converting a page from AsciiDoc.
owns: manual/bookbuild/ (its plugins, catalog, render API, layouts, site assembly, catalog.json and checks), its command line (cli.js) and cove's builds of metafore/books/ (scripts/manual-books.sh), their tests, manual/tools/adoc-to-md.js and the conversion. Does NOT own the format (markdown-books.md), the versions and the Antora builds and commands (manual.md), the team site, search's place in it and goal's changes (manual-books.md), or diagrams (manual-diagrams.md).
prereqs: markdown-books.md for the format; decisions/0003-markdown-books.md for why Jam has its own
tier: leaf
updated: 2026-12-12
---
# The book build

The book build is the part of Jam that turns Markdown books ([](markdown-books.md)) into sites.
It is a Node package in `manual/bookbuild/`,
and it ships in the `spec-board` skill ([](specboard-skill.md)),
so any repository's books can use it.
Its dependencies are pinned in `manual/package.json`:
`unified`, `remark-parse`, `remark-gfm`, `remark-frontmatter`, `remark-directive`, `remark-definition-list`,
`remark-rehype`, `hast-util-raw`, `rehype-slug`, `rehype-stringify`, `yaml`, and `pagefind`,
with `@mermaid-js/mermaid-cli` and `puppeteer` for diagrams.
It has no other framework.

## Rendering a page

`render(catalog, path, options)` turns the page at `path` into its HTML, its title, and its messages,
each message with the page and the line it is about.
The site build calls it for every page, and the spec board's preview for the open page,
so both render a page the same way.
Its plugins, in `manual/bookbuild/plugins/`, run in this order:

1. `remark-parse`, `remark-gfm`, `remark-frontmatter`, `remark-directive`, and `remark-definition-list` parse the page.
2. `frontmatter.js` checks the front matter's fields ([Front matter](markdown-books.md#front-matter)).
3. `requests.js` renders each request anchor as the as-is text it encloses ([Request anchors](#request-anchors)).
4. `overlay.js`, when `options` has `overlay`, marks the text of the requests applied ([Applying requests](#applying-requests)).
5. `internal.js` drops team-only content in the customer build and marks it in the team build:
a dashed **Team** box around a container, a dotted underline under a phrase.
6. `links.js` resolves each link to a page in the catalog,
fills in an empty link's text with the page's title,
and reports a link to a page or a section that isn't there.
7. `images.js` resolves each image and attachment and adds it to the files the site publishes.
8. `diagrams.js` renders each `mermaid` fence to an SVG file ([](manual-diagrams.md)).
An `mmdc` run that takes longer than two minutes is an error, so a hung Chrome fails the page instead of the build hanging.
9. `changes.js`, when `options` has the compared text, marks the change sites of goal's changes
([Goal's changes](manual-books.md#goals-changes)).
10. `blocks.js` reports what the books don't use: raw HTML other than a comment or a table, an unknown directive, a second level-1 heading.
11. `remark-rehype` turns the page into HTML (hast).
12. `tableHtml`, in `blocks.js`, parses the tables' raw HTML into the tree with `hast-util-raw`,
and drops, reporting it, what a table's HTML may not have ([Tables](markdown-books.md#tables)).
13. `rehype-slug` and `rehype-stringify` write the HTML, with the headings' GitHub slugs as their ids.

`options` says which build it is (`team` or `customer`),
and, for goal's changes, the page's text in the version it is compared with
([Goal's changes](manual-books.md#goals-changes)).
With `options.places`, every rendered block and text node says where its text comes from, in a `data-place` attribute:
`p:<start>-<end>`, offsets in the page's own source, or `s:<req>/<slot>:<start>-<end>`, offsets in a slot's text,
kept through `overlay.js` for the text a request puts in, so the spec board maps a click or a selection on the page to a page or a slot ([](manual-specboard-marks.md)).
The site build leaves it out.

## The catalog

`catalog(dir, ref)` reads a book (its `book.yml`, `nav.md` files, pages, images, and attachments)
from a working tree, or from a branch without checking it out (`git ls-tree` and `git cat-file`).
It is what a link resolves against, and the nav is built from it.
A page that no `nav.md` lists is still published, and the build reports it as a warning.
The Changes page, `changes.md`, is the exception: the team build puts it at the top of the nav,
and the customer build leaves it out, so neither warns.

## The site

`manual/bookbuild/site.js` writes a site from a list of books, each with the branches to build and the version each branch is.
A repository runs it as `specboard site`, with its books and branches from `specboard.yml` ([](specboard-skill.md)).

* **Versions**: each branch builds on its own into `<book>/<version>/`.
A book missing from a branch, or a branch that isn't there, is skipped, with a warning;
a book that is there but can't be read (a bad `book.yml`, a git error) is an error.
* **Layouts** (`manual/bookbuild/layouts/`) are plain functions from a rendered page and its nav to a whole HTML page,
with one style sheet, `manual/bookbuild/ui/book.css`, shared by both layouts and the spec board's preview.
The team layout has the book switcher, the version switcher, the **Next** and **Goal** banners, and search.
The customer layout has the page, the nav, and links back into Jam, as `manual/ui/` does today.
A layout loads its scripts as files from the site, never inline:
both load `book.js`, for the light and dark theme switch and collapsible sections in the nav.
* **The start page** of each book is its first nav entry, and the site opens on Released.
Every site has a `404.html`.
* **Search** is Pagefind, on the team site only.
Pagefind runs WebAssembly, which the customer manual's policy doesn't allow.
* **`catalog.json`**, at the site's root, lists each book,
its versions with whether each is a prerelease (Next and Goal are),
and each page with its book, version, source path, label, title, and URL.
A page's label is its name in the tickets' `page:` labels ([](metafore-map.md)).
Jam's `page` links read it ([](usage/jam/session-assistant-links.md)).
* **`map.json` and `requests.json`**, on the team site only, at its root:
the repository's map and its requests' states, for Jam's status view ([](metafore-map.md)).

**No inline script or style.**
No HTML page that either build writes has an inline `<script>`, a `<style>` element, a `style` attribute, or an event-handler attribute,
and both builds fail on any they find in their HTML pages.
So the customer manual fits Jam's policy for `/app/manual/`, `script-src 'self'` ([](web-app.md)).
Images, such as a diagram's SVG with its own `<style>`, are not checked: a page loads them as images, which run no script.

## Request anchors

A page in `metafore/books/` holds its as-is text and the anchors of the requests that change it
(the book-as-home design, §6, `docs/superpowers/specs/2026-12-11-book-as-home-design.md`).
The build renders the as-is text, and `requests.js` drops each anchor:
a `:::mf-change` or `:::mf-delete` container gives way to the blocks it encloses,
an `:mf-change[…]` phrase to its text,
and an `::mf-insert` line or `:mf-insert` in a line to nothing.
An anchor inside another request's anchor goes the same way.
An `mf-` directive in any other form is an unknown directive.
The requests themselves are checked by `just request check` ([](metafore-requests.md)), in the gate.

### Applying requests

`site()`'s `requests` option, `cli.js --requests <id,…|all>`,
builds the working tree's versions with requests applied,
so a reviewer reads a request rendered.
A Goal built this way isn't compared with Next: changes.js's marks are the `goal` branch's.
`manual/bookbuild/requests/overlay.js`'s `overlay(root, ids)` applies them in memory,
in `after` order, by the rules of Overlay ([](metafore-requests.md)):
it returns each page's text applied, the same text marked, the new files,
and the requests it applied and left out, with why.
The site reads the catalog from the text applied, renders the marked text,
and reports each request left out as a warning.
`overlay.js` renders the marks in both layouts, each naming its request, as a change site does:
a request's blocks in an `<ins>`, the blocks it removes struck through in a `<del>`,
and its text in a line in an `<ins>` with the request as its title.
A book needs to be in `metafore/books/` to take requests.

Each version built with requests applied gets a **Requests** page, `requests.md`, first in its nav;
Released, Next and any version built without requests don't.
`overlay()` returns, for each request applied, the pages whose text it changed, the pages it added,
and the pages it removed, so the site doesn't look for anchors again.
The page has a heading for each request applied, in the order applied, with its id, title and `changelog` line,
and under it a list of the pages it changes in the book, each a link to the page with the request's marks.
A page it adds is marked new; a page it removes is named, not linked, and marked removed
(only a page of the book: not a nav file, nor a page in an `exclude` folder).
A request that changes no page in the book says so.
A title or `changelog` shows on one line, whatever its line breaks.
The customer build leaves out the team-only pages.
A book with a page of its own at `requests.md` is an error in a build with requests applied.

## Cove's builds of metafore/books/

:::mf-change{req=COV-594 id=30}
When a tree has `metafore/books/`,
cove builds its books, `help/` (the product manual) and `architecture/` (the architecture book),
with the book build instead of Antora.
A tree without it, such as `release` until the next release, builds with Antora ([Building](manual.md#building)).
`scripts/manual-books.sh has` tells the two apart for each caller, by `metafore/books/help/book.yml`:
:::

| Caller | With `metafore/books/` |
| --- | --- |
| `just manual [--requests <id,…\|all>]` | `manual-books.sh local [--requests …]`: the working tree as the version its branch is; `--requests` applies those requests and marks them |
| `just manual-site`, the team site's workflow | `manual-books.sh site`: `release` and `main` as Released and Next, and `main` with All requests applied as Goal (`--tree goal --requests all`, in a temporary worktree of `main` whose detached `HEAD` makes `release` and `main` build from their branches); a branch without the book is skipped, with a warning |
| `scripts/manual.sh`, the gate's customer manual | `manual-books.sh customer <dir>`: `help/` from the working tree as Released, customer build; a warning fails it, and so does search |
| `just manual-check` | `manual-books.sh check`, after the tests: the working tree's team and customer builds |
| `just manual-changes`, the gate's `changes` job | `manual-books.sh changes`: the committed `HEAD`'s books; an error fails it |

The team site's workflow decides by `main`'s tree:
once `main` has `metafore/books/`, the team site is the book build's,
and a branch still in AsciiDoc has no version on it.
Each runs `manual/bookbuild/cli.js`, which runs `site()` on the books and branches it is given,
prints the messages, and exits 1 on an error.
Its usage is in its header: `--tree` and `--branch` can be given together, and the working tree's version comes last.
With `--tree`, a `--branch` of the branch checked out builds its commit, not the working tree,
so only the `--tree` version has requests applied.
The request commands, `just request` and the gate's `requests check`, are `manual/bookbuild/requests/cli.js` ([](metafore-requests.md)).

## Tests

`just manual-check` runs the book build's tests (`manual/bookbuild/test/`):
each plugin on small pages,
the customer and team builds of a fixture book (`manual/bookbuild/test/fixture/`),
the leak checks ([Marking content internal](manual.md#marking-content-internal)),
goal's changes on two versions of the fixture,
the request anchors (`test/requests.test.js`),
the requests applied, on `test/fixture-requests-overlay/` (`test/requests-overlay.test.js`),
the request commands' command line (`test/requests-cli.test.js`),
the map, its checks, `map.json`, `requests.json` and the pages' labels (`test/map.test.js`),
and the check for inline script and style.
`just test-manual-books` (`scripts/manual-books.test.sh`, in the gate) runs each of the builds in the table on a fixture `metafore/books/` in a temporary repository, with a request on `main`,
and checks that the gate and the team site's workflow call `manual-books.sh`, and that the gate runs `just request check`.

## Converting from AsciiDoc

`node manual/tools/adoc-to-md.js <book>` converts a book in place, once:

* Each page's text goes through `downdoc` (pinned in `manual/package.json`),
then a fix-up pass for what `downdoc` doesn't do:
header attributes become front matter,
`Term::` lists become definition lists,
`ifdef::internal[]`, `[.internal]`, and `NOTE:` become directives,
change marks become change directives,
`[mermaid]` blocks become fences,
`//` comment lines become `<!-- … -->` comments,
and `xref:` targets become relative links to `.md` files,
with each explicit id turned into its heading's slug.
* Mentions of :mf-change[`docs-asciidoc.adoc`, which the conversion retires,]{req=COV-594 id=1} point at `markdown-books.adoc`,
and the audit flags in `AGENTS.md` become :mf-change[the flags for a Markdown docs tree]{req=COV-594 id=2}.
* Every mention of an old page path, `docs/modules/ROOT/pages/<path>.adoc` or `manual/modules/<area>/pages/<path>.adoc`,
becomes the new path, in the pages and in every other file of the repository:
`AGENTS.md`, code comments, scripts, and `specboard.yml`.
* `antora.yml` becomes `book.yml`, and each `nav.adoc` a `nav.md`.
The manual's pages move from `manual/modules/<area>/pages/` to `manual/book/<area>/` (the `ROOT` area's to `manual/book/`),
and the architecture book's from `metafore/books/architecture/` to `docs/`.
Images and attachments move beside them.
* It lists, for a person to finish by hand:
each mention of an old path it couldn't rewrite,
each table that doesn't fit a GitHub table,
each explicit id with no heading,
and each AsciiDoc construct it left as text.

Each converted page is then reviewed rendered, side by side with its AsciiDoc page on the team site.
The tool stays until `goal` is converted too ([](decisions/0003-markdown-books.md)), then :mf-change[it is removed.
So are `manual/tools/docs-to-adoc.js` and `just docs-to-adoc`, which convert Markdown docs to AsciiDoc ([](docs-asciidoc.md)):
the books no longer need them once they are Markdown.]{req=COV-594 id=3}
