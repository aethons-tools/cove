# The spec whiteboard

A Node server where a person and the editor session write a request together:
a change to the books in `metafore/books/`, kept in `metafore/requests/<id>/` until it is built.
What it does and how to run it: [`manual-specboard.md`](../../metafore/books/architecture/manual-specboard.md).

```sh
just specboard serve [--port 4410] [--session <name>]   # serve every open request on 127.0.0.1
just specboard new <id> --title <title> --changelog <line>  # start a request on a branch from main
just specboard open <id>                                # open a request from main or its branch
just specboard tidy <id> [--done | --abort]             # pause checkpoints to squash; push the result
just specboard build [--ref <ref>] [--against <ref>] [--book <dir>]... [--json]
                                                        # the book build of the books, for Check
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

Until editing on the page lands, the screen renders the open page with the request applied, read-only:
the session edits the request's files, and the board shows them.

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
| `src/cosync.js` | Co-editing ([`manual-specboard-coediting.md`](../../metafore/books/architecture/manual-specboard-coediting.md)): each open page's Yjs document, the `/sync/<id>/<path>` WebSocket (the y-websocket protocol), the debounced write, and the watcher that merges the session's edits from disk. It sets `app.cosync` (`flush(id)`, `drop(id, abs)`, `pageAt(at)`, `close()`). The screen doesn't use it until editing on the page lands. |
| `src/preview.js` | The rendered page: the render, frame, site-file routes, each request's catalog (`app.preview.catalog(id)`), and the diagram worker. |
| `src/render.js` | A page to HTML with the book build's `render()` and its `overlay` option (`renderMarkdown`; `bookbuild()` loads `manual/bookbuild/` and its `requests/overlay.js`, whose packages are `manual/`'s). |
| `src/diagram-worker.js` | Runs the book build's render with its diagrams plugin, and so `mmdc`, off the main thread, warming its cache. |
| `src/ui.js` | The styles for the rendered page: the book build's `ui/` (`book.css`), under `/ui/markdown/`. |
| `src/check.js` | *Check* ([`manual-specboard-check.md`](../../metafore/books/architecture/manual-specboard-check.md)): the book build, `checks.vale` and the docs audit in the request's worktree, their output parsed into findings by file and line (the parsers are exported for the tests), and the check routes. Its tools run through `app.options.check.exec` when set (the tests'), and the build through `app.options.check.build`. |
| `src/checkpoints.js` | Checkpoints (`.specboard/checkpoints/`) and `tidy`, against `main`. |
| `client/` | The screen: the request picker and bar, the page tree, the page rendered with the request applied in a frame (`preview.html`), and the side: Check's findings, the Request tab and the prototypes. The server bundles it with esbuild at start. `markdown.js` is the Markdown highlighting the panel's editor will use. |

The server emits `request-opened` (`id`, `created`, `by`) and `request-closed` (`id`) on `app.events`,
`page-saved` when co-editing changes a page's file (`id`, `files`, and `by`: one event per editor since the last write, or the `--session` name for an edit from disk; none for a checkpoint's merge, which the checkpoints bracket with `merging` and `merged`, each with `id`),
and `server` with the `http.Server` before it listens.
A request from the session's commands (`checkpoints.call`) has `x-specboard-by: session` and no `X-Jam-User`.
A route can take its body raw: `app.route(method, pattern, handler, { raw: true, maxBody })`.
The checkpoints module emits `checkpoint` (`id`, `sha`).
An edit the server finds on disk with no event to explain it is credited to `--session`.
