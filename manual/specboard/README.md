# The spec whiteboard

A Node server where a person and the editor session write a request together:
a change to the books in `metafore/books/`, kept in `metafore/requests/<id>/` until it is built.
What it does and how to run it: [`manual-specboard.md`](../../metafore/books/architecture/manual-specboard.md).

```sh
just specboard serve [--port 4410] [--session <name>]   # serve every open request on 127.0.0.1
just specboard new <id> --title <title> --changelog <line>  # start a request on a branch from main
just specboard open <id>                                # open a request from main or its branch
just specboard tidy <id> [--done | --abort]             # pause checkpoints to squash; push the result
just specboard build [[--ref <ref>] [--against <ref>] [--book <dir>]... | --requests <id> [--cache <dir>]] [--json]
                                                        # the book build of the books, or with a request applied
                                                        # (each message at its page or slot line), for Check
just specboard site [--customer] --out <dir>            # the books' site from release and main
just specboard --version                                # its version, unified's and mermaid-cli's
just specboard-check                                    # the tests (node --test)
just specboard-dist                                     # dist/: bin/specboard, one executable, and the lib/ it loads
```

`just specboard-dist` builds the whiteboard as the `spec-board` skill ships it
([`specboard-skill.md`](../../metafore/books/architecture/specboard-skill.md)),
with Node 22, the major `sea/build.js` pins.
`test/dist.test.js` tests what it built; without `dist/` it skips.

It uses no HTTP framework (`node:http` and a small router in `src/server.js`).
Its packages are pinned in its own `package.json`,
so the books' build never installs them.

The screen renders the open page with the request applied, and the request is edited there
([`manual-specboard-marks.md`](../../metafore/books/architecture/manual-specboard-marks.md)):
`+`, **Enter** and **Delete** place a change, and a change's floating panel edits its slot.

## Modules

| Module | What it owns |
|--------|--------------|
| `bin/cli.js` | The commands, for both entries. |
| `bin/specboard.js` | The command line `just specboard` runs, from source. |
| `sea/main.js` | `dist/bin/specboard`'s main: runs a `.js` file as `node` would, or the commands, with the client, the diagram worker and the packages from the executable and `lib/`. |
| `sea/build.js` | `just specboard-dist`: installs `lib/`, bundles `sea/main.js`, the client and the diagram worker with esbuild, and makes the executable (postject). |
| `src/server.js` | The HTTP server: the screen, the request routes (New request, Open, Close, the tree, prototypes), and the seam each module below mounts on (`mount(app)`: `app.route`, `app.events`, `app.page(id, file)` (`{file, abs}`: a page in the books or the request's directory), `app.viewer(req)`). |
| `src/config.js` | `specboard.yml`: `main`, `release`, `request_branch` and `checks`; a key it no longer reads is an error. |
| `src/requests.js` | Requests: their worktrees under `.specboard/worktrees/`, their branches (`request_branch`), New request, Open (merging `origin/main`), what Open lists, reopening, *Close*. |
| `src/catalog.js` | A request's catalog: `overlay(root, [id])` (the request tooling's `requests/overlay.js`), each book in `metafore/books/` written applied under `.specboard/tmp/catalogs/` and read with the book build's `catalog()`, its pages' text marked; read again when a file in the worktree's `metafore/` changes. |
| `src/books.js` | The books' page trees in nav order, with the request applied, from the request's catalog: the request's flags, and the pages it removes. |
| `src/git.js` | Running `git`. |
| `src/cosync.js` | Co-editing ([`manual-specboard-coediting.md`](../../metafore/books/architecture/manual-specboard-coediting.md)): the Yjs document of each open page the request adds and each open slot, the `/sync/<id>/<path>` and `/sync/<id>/slot/<slot>` WebSockets (the y-websocket protocol; a page in the books carries only awareness), the debounced write, and the watcher that merges the session's edits from disk. Every write of a `request.yml` goes through `updateRequest`, one at a time, with the book build's `requests/edit.js`. It sets `app.cosync` (`flush(id)`, `drop(id, abs)`, `dropSlot(id, slot)`, `pageAt(at)`, `updateRequest(id, fn, by, {req})`, `edit(id, at, fn, by)`, `write(abs, text)`, `notify(id, generation)`, `close()`). |
| `src/marks.js` | Editing on the page ([`manual-specboard-marks.md`](../../metafore/books/architecture/manual-specboard-marks.md)): placing a change (`POST /place`, from a place on the rendered page, refused with 409 where the span no longer holds the text that render showed; `file` must be a `.md` page of a book), *Drop*, *Re-anchor*, writing after another request, *New page*, *Remove* and *Restore*, all through `requests/edit.js`, and `GET /changes` and `GET /slots/<req>/<slot>`. |
| `src/preview.js` | The rendered page: the render (with each block's and text's place, the texts the places name, and the anchors of requests not applied), frame, site-file routes, each request's catalog (`app.preview.catalog(id)`, `app.preview.resync(id)`), and the diagram worker. |
| `src/render.js` | A page to HTML with the book build's `render()` and its `overlay` option (`renderMarkdown`; `bookbuild()` loads `manual/bookbuild/` and its `requests/overlay.js`, whose packages are `manual/`'s). |
| `src/check-worker.js` | Runs the request tooling for Check (`requests/check.js` and `overlay` with places) off the main thread. |
| `src/diagram-worker.js` | Runs the book build's render with its diagrams plugin, and so `mmdc`, off the main thread, warming its cache. |
| `src/ui.js` | The styles for the rendered page: the book build's `ui/` (`book.css`), under `/ui/markdown/`. |
| `src/check.js` | *Check* ([`manual-specboard-check.md`](../../metafore/books/architecture/manual-specboard-check.md)): `just request check` (in `src/check-worker.js`), the book build with the request applied (`specboard build --requests`), `checks.vale` on the request's pages applied (in a `.specboard-check-*` folder of their book, which the audit, the catalog watcher and checkpoints skip) and the docs audit, in the request's worktree; their output parsed into findings, each line of a page applied placed at its slot's line in `request.yml` or the page's own (`placer`; the parsers are exported for the tests), and the check routes. Its tools run through `app.options.check.exec` when set (the tests'), and the build through `app.options.check.build`. |
| `src/checkpoints.js` | Checkpoints (`.specboard/checkpoints/`) and `tidy`, against `main`. |
| `client/` | The screen: the request picker and bar, the page tree with *New page*, *Remove* and *Restore*, the page rendered with the request applied in a frame (`preview.html`), its changes marked, a caret, and the keys that place changes, the floating panel, and the side: Check's findings, the Request tab and the prototypes. The server bundles it with esbuild at start. `places.js` maps a point on the page to a place and back (its tests run it in Node); `markdown.js` is the panel editor's Markdown highlighting. |

The server emits `request-opened` (`id`, `created`, `by`) and `request-closed` (`id`) on `app.events`,
`page-saved` when co-editing or a change placed on the page changes a file (`id`, `files`, and `by`: one event per editor since the last write, or the `--session` name for an edit from disk; none for a checkpoint's merge, which the checkpoints bracket with `merging` and `merged`, each with `id`),
`page-added` and `page-removed` for *New page* and *Remove* (`id`, `files`, `by`),
and `server` with the `http.Server` before it listens.
A request from the session's commands (`checkpoints.call`) has `x-specboard-by: session` and no `X-Jam-User`.
A route can take its body raw: `app.route(method, pattern, handler, { raw: true, maxBody })`.
The checkpoints module emits `checkpoint` (`id`, `sha`).
An edit the server finds on disk with no event to explain it is credited to `--session`.
