# The spec whiteboard

A Node server where a person and the editor session write a change to a book's goal together.
What it does and how to run it: [`manual-specboard.adoc`](../../docs/modules/ROOT/pages/manual-specboard.adoc).

```sh
just specboard --to <target> [--port 4410]              # serve every open topic on 127.0.0.1
just specboard new <topic> --title <title> [--to <target>]
just specboard pending                                  # exit 1 when nothing waits, 2 on error
just specboard-check                                    # the tests (node --test)
```

It uses no HTTP framework (`node:http` and a small router in `src/server.js`).
Its packages are pinned in its own `package.json`,
so the books' build never installs them.

## Modules

| Module | What it owns |
|--------|--------------|
| `bin/specboard.js` | The command line `just specboard` runs. |
| `src/server.js` | The HTTP server: the screen, the topic and page routes, and the seam each module below mounts on (`mount(app)`: `app.route`, `app.events`). |
| `src/topics.js` | Topics: their worktrees under `.specboard/worktrees/`, their branches, reopening, *Close*. |
| `src/books.js` | Both books' page trees in nav order, *New page* and *Remove*. |
| `src/jam.js` | `post(to, text)`: a message to a conversation through Jam's `/squawks`. |
| `src/git.js` | Running `git`. |
| `src/cosync.js` | Co-editing (Yjs). Not built yet. |
| `src/preview.js` | The preview. Not built yet. |
| `src/marks.js` | The change marks and the tree's flags. Not built yet. |
| `src/check.js` | *Check*. Not built yet. |
| `src/comments.js` | Comments and `pending`. Not built yet. |
| `src/checkpoints.js` | Checkpoints and *Propose*. Not built yet. |
| `client/` | The screen: the topic picker, the page tree, the CodeMirror editor (`asciidoc.js` highlights AsciiDoc), and the preview column. The server bundles it with esbuild at start. |

The server emits `page-saved`, `page-added` and `page-removed` on `app.events`
(each with `topic`, `file` and `by`, the viewer),
and `server` with the `http.Server` before it listens.
