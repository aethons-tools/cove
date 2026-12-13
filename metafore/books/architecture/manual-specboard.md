---
summary: "The spec whiteboard (`manual/specboard/`, `just specboard`): a server the editor session runs in its studio and exposes as a preview, where a person and the session write a request on `main` together: running it, the request picker and the `manual/request-<id>` branches and worktrees, the screen (the page tree, the rendered page, the change panel, the side tabs), the page rendered with the request applied, and the `jam-point` messages it posts when the status page frames it; changes and slots, Check, co-editing and checkpoints have pages of their own."
read_when: You are writing a request with someone on the spec whiteboard, running or exposing it, its request picker, page tree or rendered page misbehave, what a person points at on the board doesn't reach the session, or you are changing manual/specboard/.
owns: manual/specboard/ and `just specboard`, the whiteboard's requests (`new`, `open`, Close, the `manual/request-<id>` branches and `.specboard/worktrees/`), its screen, the rendered page, and the `jam-point` message. Does NOT own anchors, slots, New page and Remove (manual-specboard-marks.md), Check (manual-specboard-check.md), co-editing (manual-specboard-coediting.md), checkpoints and proposing (manual-specboard-checkpoints.md), the `spec-board` skill and `specboard.yml` (specboard-skill.md), the request format (metafore-requests.md), the book build (book-build.md), the status page's Board view (usage/jam/status-page.md), or previews (usage/jam/previews.md).
prereqs: metafore-requests.md for what a request is; usage/jam/previews.md for exposing a port
tier: leaf
updated: 2026-12-13
---
# The spec whiteboard

A **spec whiteboard** is where a person and the editor session write a request together:
a change to the books that hasn't landed yet ([](metafore-requests.md)).
It shows both books' pages as they are on `main`, with the anchors of every open request,
each page rendered as the book renders it with the request applied and its changes marked,
where both of them place changes and type a change's text at once.
It works on Markdown books in `metafore/books/` ([](markdown-books.md)) and requests in `metafore/requests/`,
so a repository without them can't use it.
It is a Node server, built from `manual/specboard/` into the `spec-board` skill that every studio has ([](specboard-skill.md)); it runs in the editor's studio and is opened as a studio preview,
on its own or framed in the **Board** view of the project's status page, beside the agent chats.
There, what a person points at on the board, a page, a change, or a selection, goes with each message they send the session ([In the status page](#in-the-status-page)).

## Running it

`just specboard serve [--port 4410] [--session <name>]` installs its pinned packages (its own `package.json`, so the books' build never installs them)
and serves every open request on `127.0.0.1:4410`.
The whiteboard posts to no conversation.
The session runs it with `keep_start` and calls `expose(4410, "specboard")` ([previews](usage/jam/previews.md)),
so whoever has the `preview` right on the studio can open it.
`--session` is the session's name, which the whiteboard credits with the edits it finds on disk (default `session`).
The proxy's `X-Jam-User` header names the viewer:
the whiteboard shows it at the top and on their cursor;
with no header, the viewer is `unknown`.
The server listens on loopback only, so outside the studio it is reached only through the preview.
On SIGINT, SIGTERM or SIGHUP (Ctrl-C, `keep_stop`, or its terminal closing), it writes what the editors typed, then exits 0.

The board is for editing only: a person tells the session in the conversation when the request is ready to propose.
`just specboard-check` runs its tests.

## Requests

The whiteboard works on one request per branch, `manual/request-<id>`,
in a worktree under `.specboard/worktrees/<id>/`.
**New request**, in the request picker, asks for the request's id, a title, and a changelog line ([request.yml](metafore-requests.md#requestyml)).
The id is the request's parent issue, such as `COV-700` (`[A-Za-z0-9_-]`).
The server fetches `origin/main`, adds the worktree on a new branch from it,
writes `metafore/requests/<id>/request.yml` with the title, the changelog line, and no slots,
and opens it.
The session does the same with `just specboard new <id> --title <title> --changelog <line>`,
which works whether the server runs or not.

**Open**, in the picker, lists the requests on `origin/main` and the `manual/request-*` branches on `origin`,
and `just specboard open <id>` opens one as the session.
A request whose branch exists opens from it:
the local branch, caught up with `origin` when it is only behind, or else the branch on `origin`.
A request on `main` with no branch opens on a new branch from `origin/main`,
so a request that has merged can change again before it's built.
When a request opens, the server merges `origin/main` into its branch;
when that conflicts, it opens nothing, and says which files to merge by hand.
**New request** refuses an id that is already a request, on `main` or on a branch.
**Close** removes the worktree but keeps the branch;
it asks first when the worktree has edits not committed yet.
When the server starts, it adds back the worktree of each open request that lost it.

## The screen

The screen follows [the whiteboard prototype](attachments/specboard-prototype.html).

![The whiteboard with a request open: the pages, the page rendered with the request applied, and a change's panel](images/specboard-request.png)

* **Request**, across the top: the request picker, the open request's title and changelog line, which anyone can edit,
and its `after` list, which the server keeps ([](manual-specboard-marks.md)).
The bar also shows the last checkpoint, or when the next one is due,
and whether the request has changes not committed or commits not pushed,
and **Check**.
When a checkpoint fails, it says so; hover for why, such as a merge to do by hand.
* **Pages**, on the left: both books' trees in nav order, as the book build's catalog has the pages and nav ([The catalog](book-build.md#the-catalog)),
with the request applied,
under the headings in its `nav.md` files,
then the pages no nav lists,
each page indented by its nav depth and labelled as the book's nav shows it:
the nav entry's text, else the page's title, else its filename;
with its path in the book as the tooltip.
A book that doesn't load shows why under its title, with no pages: a `book.yml` that doesn't parse, say,
or whose `nav`, `exclude` or `internal_areas` is not a list.
A page the request adds is flagged `+`, a page the request changes `●`,
and the pages it removes are listed, struck through, under **Removed** at the end of their book,
and only there, even when a nav lists them.
**New page** and **Remove** change the request's pages ([Pages](manual-specboard-marks.md#pages)).
* **Page**, in the middle: the open page rendered with the request applied ([The rendered page](#the-rendered-page)),
which is where the request is edited.
The page shows the request's text, colored by kind:
text a change puts in place of other text is orange, and hovering over it shows the text it replaces;
text the request inserts is green;
and text it deletes stays, struck through in red.
Clicking on the page puts a caret there, as in a text editor, so `+` has a place to insert;
typing doesn't change the page.
The gutter beside each change shows its request's id:
this request's in its color, and another open request's in grey.
Clicking a change opens its panel,
and keys on the page place a change: `+` inserts, **Enter** changes the selection, and **Delete** or **Backspace** deletes it
([Editing on the page](manual-specboard-marks.md#editing-on-the-page)).
Everyone's selection shows under their name ([Co-editing](manual-specboard-coediting.md)),
and Check's findings ([](manual-specboard-check.md)) show in the gutter.
The page's bar shows who else has it open, and has **Source**, on a page the request adds.
* **Panel**, floating beside the change it opens from:
the original text, read-only, and the current text, the slot's, in a Markdown editor that everyone types in at once;
the change's request and slot; and **Drop**, which removes the change.
The page renders the slot's text as it's typed.
* **Side**, on the right: Check's findings,
and tabs for **Request** (the pages the request changes, adds and removes, each a link to its page)
and for each prototype (an `.html` file) in the `attachments/` folder beside the open page, served as is.

Dropping or pasting an image on the panel's editor saves it in the `images/` folder beside the page, in the request's directory
(a lower-case name, with `-2` added when the name is taken),
and inserts a `![](images/<name>)` line after the line it landed on.

## The rendered page

At start, the server loads each open request's catalog of both books with the book build ([The catalog](book-build.md#the-catalog)):
pages, nav, images, and attachments, from the request's worktree,
with the request and the requests in its `after` applied, as `overlay(root, [<id>])` applies them ([Applying requests](book-build.md#applying-requests)),
so links and images, the request's new ones included, resolve as the build with the request applied resolves them.
The server updates the catalog when a page, slot, image or attachment is added, removed or renamed,
by **New page**, **Remove**, a change, a dropped image, or on disk,
so a link to a new page resolves at once.

The server renders the open page with the request applied and marked,
with the book build's `render`, the function and plugins the site uses ([Rendering a page](book-build.md#rendering-a-page)),
with its `places` option, so each rendered block and text says where its text comes from:
the page's own text, or a slot's ([Rendering a page](book-build.md#rendering-a-page)).
That is how a click, the caret, or a selection on the page becomes a place in a page or a slot.
The build with the request applied marks a change as the old text, in a `<del>`, and the new, in an `<ins>`, both with the slot's place.
The screen pairs them by that place: it hides the `<del>`, shows the `<ins>` in orange,
and shows the `<del>`'s text in the `<ins>`'s tooltip.
An `<ins>` with no `<del>` of its slot is an insert, and a `<del>` with no `<ins>` a delete.
Another open request's anchors on the page, of a request not in this one's `after`, render as the as-is text, with that request's id in the gutter.
On each edit, anyone's, to a slot on the page, the server renders the page again.
The screen shows it in the books' own style sheet, `manual/bookbuild/ui/book.css`.
A link that names no page or section shows red, and the line under the page counts them.
A `mermaid` fence shows its source until typing pauses for 2 s;
then the book build's `diagrams.js` renders it with headless Chrome and, run from source, the books' `mmdc` (`manual/node_modules`; the skill: [](specboard-skill.md)),
in a worker thread, caching in `manual/build/diagrams/` as the books' build does.
A link on the page to another page opens that page, and one to a place on the page scrolls there.
A request that `overlay` leaves out, because it has format errors or is in conflict, renders its pages as-is,
and the page says why before its title.

`just specboard` installs `manual/`'s packages when they are missing;
without them, the page lacks its diagrams, and says so.
When the book build doesn't load, pages don't render, and the server logs why once.
After fixing it, restart the whiteboard: Node keeps a module that failed to load, so the server can't load it again.
When applying the request fails, pages don't render and say why until the next change to the request's files applies it; no restart is needed.
A page of a book whose `book.yml` doesn't parse doesn't render either: the page names `book.yml` and the error,
and the server logs it once, and again only when it changes.

## In the status page

The project's status page frames the board in its **Board** view, from the preview that the session exposes as `specboard`
([Board](usage/jam/status-page.md#board)).
The board has no comments: a person talks to the session in the agent chats beside it, and points at what they mean.
When the board is framed, each click and selection on it tells the status page what it points at,
by `postMessage` to the frame's parent:

```json
{"type": "jam-point", "point": {"request": "COV-700", "page": "help/concepts/releases.md", "lines": [12, 14], "slot": "3", "text": "Each release has ship notes"}}
```

`page` is the page's path under `metafore/books/`;
`lines` are the first and last lines of the page's source that the point covers, a change's being the lines of its anchor;
`slot` is there only for a point in a change;
and `text` is the text selected, or the change's text, cut to 80 characters.
Clicking a page in the tree points at the page alone, with no `lines`.
The board posts to the Jam app's origins only, never to `*`:
the proxy's `X-Jam-UI-Origins` header names them (Jam's `ui-origins`, [What the app sees](usage/jam/previews.md#what-the-app-sees)),
and `/api/me` hands them to the screen, which posts to each, so the browser delivers the message only to a parent that is one of them.
Without the header, the board posts nothing.
Every response of the board also sends `Content-Security-Policy: frame-ancestors 'self'` and those origins,
beside the proxy's own ([Framing](usage/jam/previews.md#framing-the-jam-pane)):
only the Jam app, and the board itself (the screen frames the page), may frame it.

## Its other pages

* [](manual-specboard-marks.md): how the server writes the request's anchors, hashes, and `request.yml`, so nobody types one.
* [](manual-specboard-check.md): **Check**, what the gate runs on a request, with the request applied, and `vale` on its text.
* [](manual-specboard-coediting.md): each open slot, and each page the request adds, as a Yjs document that everyone's edits merge into.
* [](manual-specboard-checkpoints.md): the commit and push two minutes after a request's last edit, and how the session proposes it when a person says it's ready.

## Limits

* One server per studio; every request shares it.
* The whiteboard renders the open page only.
Nav and the site's search show in the books' build.
* Front matter and a table can't take an anchor, and a nav entry can't be removed with one,
so the whiteboard can't make those changes ([Where a change can't go](manual-specboard-marks.md#where-a-change-cant-go)).
* What a person points at reaches the session only from the status page: the board alone has no chat.
* The server trusts `X-Jam-User` for names only;
who may open the whiteboard is the preview's `preview` right.
