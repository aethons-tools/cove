---
summary: "The Jam manual in metafore/books/help/: the user-facing manual in Markdown built by the book build, taking its screenshots (`just manual-shot`), its Released, Next and Goal versions (release, main, and main with its requests applied), the page shape, marking content internal (team-only pages, areas and passages the customer build drops), a pointer to marking a request's changes, and `just manual` / `manual-site` / `manual-check`."
read_when: You are changing anything a Jam user can see (its manual page changes in the same PR), writing or editing a manual page, taking or refreshing a screenshot, marking content team-only, proposing a change to the manual as a request, or building the manual.
owns: the metafore/books/help/ tree, its screenshots (just manual-shot, web/app/src/shots), its builds (just manual, manual-site and scripts/manual.sh), the branch-to-version model, and marking content internal (the two builds and the leak checks). Does NOT own the format (protophor's markdown-books.md) or the book build's code (protophor's book-build.md)
prereqs: superpowers/specs/2026-11-05-manual-first-operating-model-design.md for why the manual leads the work
tier: leaf
updated: 2026-12-17
---

# The Jam manual (`metafore/books/help/`)

`metafore/books/help/` is the **user-facing** manual: what each part of the Jam app does,
for the person using it. `metafore/books/architecture/` is the developer documentation.
It is Markdown ([The books' Markdown](https://aethons-tools.github.io/protophor/architecture/next/markdown-books.html)),
built into a static site by the book build ([The book build](https://aethons-tools.github.io/protophor/architecture/next/book-build.html)).

## Three versions

The version comes from the **branch**, not the files: `metafore/books/help/book.yml` has
no version, and the build maps branch to version
(`release` is `released`, `main` is `next`; any other
branch builds under its own name). Goal is `main` with its requests applied.
Manual files are identical on every
branch, so merges never change version names.

* **Released**: The manual on `release`. What the latest release does.
  The default version; no banner.
* **Next**: The manual on `main`. Merged, not released yet. It describes the
  product as it works today and changes **in the same PR** as the code it
  describes. A page that no longer matches the app is a bug.
* **Goal**: `main` with All requests applied, each request's changes marked. It describes the
  product the team is steering toward. A feature is proposed as a **request** written in Jam,
  with anchors in the pages it changes ([](usage/jam/books-requests.md));
  a person in `books.approvers` approves it, which means "agreed" ([](usage/jam/books-lifecycle.md)).
  Since cove's cutover, `main` holds no requests, so the team site's Goal is the same as Next,
  and Jam's Books view shows the requests instead ([](usage/jam/books-view.md)).
* **The work to do** is the open requests in Jam.
  `git diff origin/release origin/main -- metafore/books/help/` is what the next release
  ships. When a feature ships, its build PR writes its request into the pages with `book_export`,
  in the same PR as the code ([](usage/jam/books-copy.md));
  a person in `books.approvers` removes a request that won't ship.

## Marking a request's changes

A request's anchors mark each place it changes, and Jam's Books view shows its text marked with its name ([](usage/jam/books-view.md)).
The team site's Goal marks requests the same way (the "Goal's changes" section of [](manual-books.md)),
but since cove's cutover it has none to mark.

## Pages

The manual is the Markdown book in `metafore/books/help/`:
its layout, its pages' front matter and ids, and how to write them are in [The books' Markdown](https://aethons-tools.github.io/protophor/architecture/next/markdown-books.html).
Content for the team only is marked internal (below).
Images in the pages are real screenshots; a request's new images can be mockups.

## Screenshots

A PR that changes a page refreshes its screenshots with `just manual-shot`
(`scripts/manual-shot.sh` → `web/app/scripts/shot.mjs`):

```sh
just manual-shot 'admin/config/projects/acme?branch=jam/docs' \
  --selector 'main > .mantine-Stack-root' --width 1000 \
  --out metafore/books/help/projects/images/project-page.png
just manual-shot 'admin/config/projects/acme?branch=jam/docs' \
  --selector '.mantine-Card-root:has(.jam-ctx-rows)' --width 1200 \
  --click '[data-action="edit"]' --click '[data-leaf="manual.md"] .toggle' \
  --out metafore/books/help/projects/images/agent-context-edit.png
```

* It serves the app with Vite on mock data (`web/app/vite.shot.config.ts`):
  the API answers from `web/app/src/shots/mocks.ts`, a map of
  `"METHOD /path"` (query optional) to JSON built from the tests'
  `fixtures.ts`, or to a function of the request's JSON body that returns it,
  for state a `--click` changes, such as the scope the picker saves.
  A request with no entry answers 404, is logged as
  `mock-api: no mock for …` and fails the shot (non-zero exit, no PNG
  written): add the entry. `?branch=<name>` in the route
  opens a config branch, so edit controls show.
* It shoots with the kit's headless Chrome
  (`/opt/chrome-headless-shell/chrome-headless-shell`; `JAM_BROWSER`
  overrides), which resolves no host but loopback.
* Flags: `--out` (from the repo root), `--selector` (crop to the first match,
  plus `--pad`, default 8 CSS pixels; without it, the whole page), `--width`
  (default 1280) and `--height` (800; grown to the page), `--scale` (device
  pixels per CSS pixel, default 2), `--click <css>` (click the first match
  once the view is ready, before the shot; repeat it to click in order, for
  example a card's Edit button, then a row's toggle), and `--type <css>=<text>`
  (type text into the first input matching the CSS selector, which is everything before
  the last `=`, such as the rail's lookup box; clicks and types run in the order given).
* Output is deterministic: light scheme, no animations or caret, fonts
  (the bundled IBM Plex) loaded, the network quiet. Rerunning on unchanged
  code and mocks, with the same Chrome, gives the same bytes.
* To refresh, rerun the command that made the image; record a new image's
  command in the PR.

## Marking content internal

The build decides: the team build shows internal content, marked;
the customer build drops it.
A page can't change which build it is in.
How to mark each size of content, from a phrase to a whole area, is in [Team-only content](https://aethons-tools.github.io/protophor/architecture/next/markdown-books.html#team-only-content).

| What | Customer build |
| - | - |
| A `:::internal` container, or an `:internal[phrase]` | removed |
| A page with `internal: true` | the page and its nav entry dropped |
| An area in `book.yml`'s `internal_areas` | every page in it, and its nav, dropped |
| A nav heading whose entries are all dropped | dropped |
| An image or attachment used only from internal content | not published |
| A diagram in internal content | its SVG file not published, as any image ([Diagrams in the books](https://aethons-tools.github.io/protophor/architecture/next/manual-diagrams.html)) |

* **The team build marks it**: a dashed "Team" box around a container, a dotted underline under a phrase,
  and a "Team only" badge on internal pages and areas in the nav.
* **Leaks fail the customer build**, each an error naming the page and line:
  a kept page that links to a dropped page or to a section the build dropped;
  a book whose start page is internal;
  and, as a backstop, any published page still carrying the class `internal`.
* **How**: the book build's `internal.js` plugin drops the content, and its site step drops the pages, areas, nav entries, and files
  ([The book build](https://aethons-tools.github.io/protophor/architecture/next/book-build.html)).
* **Tests**: `just manual-check` builds the fixture book as customer and as team, and checks each leak ([Tests](https://aethons-tools.github.io/protophor/architecture/next/book-build.html#tests)).

## Building

* `just manual` builds your working tree (uncommitted edits included) into
  `manual/build/site/`: one version, the one checked out (named from the
  branch, so `main` builds as _Next_), with the architecture book (`metafore/books/architecture/`)
  of the same tree.
  `just manual --requests <id>` builds it with that request applied and marked,
  to review one request (ids comma-separated, or `all`).
* `just manual-site` builds the **team site**: `release` as _Released_, `main` as _Next_,
  and `main` with All requests applied as _Goal_, with a switcher, opening on Released:
  your local branch of each name if you have one, else origin's, as committed
  (Goal from a temporary worktree of `main`). Fetch first. It adds the architecture book
  from each branch that has `metafore/books/architecture/book.yml` ([](manual-books.md)); a missing book or
  branch is a warning, not a failure.
* The **team site** is the same build, deployed to Cloudflare Pages at
  https://aethons-tools-jam.pages.dev (behind Cloudflare Access) by
  `.github/workflows/manual-site.yml` on every push to `release` or `main`. It needs the secret `CLOUDFLARE_API_TOKEN` and the repository
  variable `CLOUDFLARE_ACCOUNT_ID`; the deploy runs `wrangler`, pinned in the
  workflow (not in `third_party/protophor/package.json`, so manual builds never install it).
  The build always uses `main`'s book build, whichever branch
  pushed. A branch that does not exist yet is skipped.
  Every site has a `404.html`, so Pages answers a missing path with it.
  _The deployed site includes internal content and is safe only because
  Cloudflare Access gates it._ Never remove the Access policy (it must cover
  the production host `aethons-tools-jam.pages.dev`, not just preview
  deployments), and never deploy the customer build there.
* The **customer manual** (Released only, without internal content) is built by
  `scripts/manual.sh` with the customer layout into
  `internal/jam/uiassets/manual/` (git-ignored), which `jam` embeds and serves
  at `/app/manual/` ([](web-app.md)). The build drops internal content and
  fails on a leak, on a warning, and on inline script or style
  ([The site](https://aethons-tools.github.io/protophor/architecture/next/book-build.html#the-site)).
  It has no search. `just build` and the
  release run it; it reads your working tree's `HEAD` but names the version
  `released`.

Both need Node/npm (the book build's packages are pinned in `third_party/protophor/package.json`; [](protophor.md)),
and a headless Chrome for diagrams ([Diagrams in the books](https://aethons-tools.github.io/protophor/architecture/next/manual-diagrams.html)).

The team site's books (the architecture book included; the process book is its own site, at https://process.aethons.tools) and search: [](manual-books.md).

Vale lints the prose of every book's pages, locally (`just vale`) and in the gate: [](manual-vale.md).

The pages are kept in the Markdown MDXEditor writes, which the Books view's page editor is built on, and the gate checks it on the pages a change touches: [](manual-mdxeditor.md).
