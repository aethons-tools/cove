# The spec whiteboard

A Node server where a person and the editor session write a change to a book's goal together.
What it does and how to run it: [`manual-specboard.md`](../../metafore/books/architecture/manual-specboard.md).

```sh
just specboard --to <target> [--port 4410] [--session <name>]  # serve every open topic on 127.0.0.1
just specboard new <topic> --title <title> [--change <id>] [--to <target>]
just specboard pending                                  # exit 1 when nothing waits, 2 on error
just specboard seen <topic> [<n>]                       # mark comments seen up to n (all without it)
just specboard reply <topic> <id> <text>                # reply to a comment as the session
just specboard resolve <topic> <id>
just specboard tidy <topic> [--done | --abort]          # pause checkpoints to squash; push the result
just specboard build [--ref <ref>] [--against <ref>] [--book <dir>]... [--json]
                                                        # the book build of the Markdown books, for Check
just specboard build <playbook> [<antora option>...]    # an AsciiDoc book's build: Antora's generate, in manual/
just specboard site [--customer] --out <dir>            # the Markdown books' site from release, main and goal
just specboard --version                                # its version, unified's, Antora's and mermaid-cli's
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

## Modules

| Module | What it owns |
|--------|--------------|
| `bin/cli.js` | The commands, for both entries; `build` runs Antora's command as the main module. |
| `bin/specboard.js` | The command line `just specboard` runs, from source. |
| `sea/main.js` | `dist/bin/specboard`'s main: runs a `.js` file as `node` would, or the commands, with the client, the diagram worker and the packages from the executable and `lib/`. |
| `sea/build.js` | `just specboard-dist`: installs `lib/`, bundles `sea/main.js`, the client and the diagram worker with esbuild, and makes the executable (postject). |
| `src/server.js` | The HTTP server: the screen, the topic and page routes, and the seam each module below mounts on (`mount(app)`: `app.route`, `app.events`, `app.page(topic, file)` (`{file, abs}`), `app.viewer(req)`). |
| `src/topics.js` | Topics: their worktrees under `.specboard/worktrees/`, their branches, reopening, *Close*. |
| `src/books.js` | The books' page trees in nav order, *New page* and *Remove*: an AsciiDoc book's from its `nav.adoc` files, a Markdown book's (a `book.yml`) from the topic's `Catalog` (`src/catalog.js`): the book build's `catalog()`, its nav and pages as the site has them. |
| `src/jam.js` | `post(to, text)`: a message to a conversation through Jam's `/squawks`. |
| `src/git.js` | Running `git`. |
| `src/cosync.js` | Co-editing ([`manual-specboard-coediting.md`](../../metafore/books/architecture/manual-specboard-coediting.md)): each open page's Yjs document, the `/sync` WebSocket (the y-websocket protocol), the debounced write, and the watcher that merges the session's edits from disk. It sets `app.cosync` (`flush(topic)`, `drop(topic, abs)`, `pageAt(at)`, `close()`). |
| `src/preview.js` | The preview: the render, frame, site-file and dropped-image routes, each topic's catalog (`app.preview.catalog(topic)`), the diagram worker; a page that differs from goal renders through `app.preview.compare`, which `marks.js` sets. |
| `src/catalog.js` | The books' catalogs for a worktree, kept in step with its files: the AsciiDoc books' Antora content catalog, and each Markdown book's book build `catalog()` (`markdownPage`, `markdownView`, `markdownAt`, and `markdownState` for the page tree), read again only when a file comes or goes, or with `sync({nav: true})` its `book.yml` or a nav file changes. |
| `src/render.js` | A page to HTML: an AsciiDoc page with Antora's AsciiDoc loader and `standards/extensions/` (`internal-blocks.js`, `diagrams.js`), `extensions()` being the list it renders with; a Markdown page with the book build's `render()` (`renderMarkdown`; `bookbuild()` loads `manual/bookbuild/`, whose packages are `manual/`'s). |
| `src/diagram-worker.js` | Runs `diagrams.js` (an AsciiDoc page's) or the book build's render with its diagrams plugin (a Markdown page's), and so `mmdc`, off the main thread, warming its cache. |
| `src/ui.js` | The styles for the preview: the team site's, from the UI bundle (`manual/build/ui-spring.zip`) and `standards/ui/`, for AsciiDoc pages; the book build's `ui/` (`book.css`), under `/ui/markdown/`, for Markdown pages. |
| `src/compare.js` | Runs `standards/extensions/changes.js` over a topic's changed pages, as Antora would, and reads what it found on each page ([`manual-specboard-marks.md`](../../metafore/books/architecture/manual-specboard-marks.md)). |
| `src/marks.js` | The change marks: brings each topic's marks in step with its difference from goal as an edit of the server's own, the preview's change sites (`app.preview.compare`), the tree's flags (`app.flags`) and `GET /api/topics/<topic>/changes`. |
| `src/check.js` | *Check* ([`manual-specboard-check.md`](../../metafore/books/architecture/manual-specboard-check.md)): the books' build with `changes.js` (twice, against goal and against main), `scripts/vale.sh` and the docs audit in the topic's worktree, their output parsed into findings by file and line (the parsers are exported for the tests), and the check routes. Its tools run through `app.options.check.exec` when set (the tests'). |
| `src/comments.js` | Comments (`.specboard/comments/`): anchoring to each page's Yjs document, the comment, reply and resolve routes, their posts, and `pending` and `seen` (`.specboard/seen/`). It sets `app.comments`. |
| `src/checkpoints.js` | Checkpoints (`.specboard/checkpoints/`), the comments' branch `specboard/<topic>`, *Propose* (`.specboard/proposals/`, listed by `pending`), and `tidy`. |
| `client/` | The screen: the topic picker, the page tree, the CodeMirror editor bound to the page's Yjs document (`asciidoc.js` highlights AsciiDoc, `markdown.js` Markdown), and the preview column (`preview.html` is the Page tab's frame). The server bundles it with esbuild at start. |

The server emits `page-added` and `page-removed` on `app.events`
(each with `topic`, `files`, the files it changed, and `by`, the viewer),
`page-saved` when co-editing changes a page's file (`topic`, `files`, and `by`: one event per editor since the last write, or the `--session` name for an edit from disk; none for a checkpoint's merge, which the checkpoints bracket with `merging` and `merged`, each with `topic`),
`image-added` (`topic`, `file` and `by`),
`topic-opened` (`topic`, `reopened`, `by`) and `topic-closed` (`topic`),
`page-loaded` with a page's co-editing state when its Yjs document loads (`topic`, `file`, `abs`, `doc`, `text`, `epoch`),
and `server` with the `http.Server` before it listens.
A request from the session's commands (`checkpoints.call`) has `x-specboard-by: session` and no `X-Jam-User`.
A route can take its body raw: `app.route(method, pattern, handler, { raw: true, maxBody })`.
The checkpoints module emits `checkpoint` (`topic`, `sha`).
The marks module emits `marked` (`topic`, `files`) when it marks open pages; a checkpoint credits that edit to nobody.
An edit the server finds on disk with no event to explain it is credited to `--session`.
