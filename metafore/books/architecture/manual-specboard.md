---
summary: "The spec whiteboard (`manual/specboard/`, `just specboard`)—a server the editor session runs in its studio and exposes as a preview, where a person and the session write a change to a book's goal: running it and the specboard alarm, topics and their branches, the screen (the page tree, New page and Remove, the editor, the preview column), the preview (the books' catalog, the render, Mermaid, dropped images), `just specboard pending`, and AsciiDoc books; checkpoints and Propose, co-editing, comments, change marks and Check have pages of their own."
read_when: You are proposing a change to a book's goal with someone, running or exposing the spec whiteboard, its topics, page tree or preview misbehave, the specboard alarm wakes you, or you are changing manual/specboard/.
owns: manual/specboard/ and `just specboard`, the specboard alarm, whiteboard topics and their branches, the whiteboard's screen, New page and Remove, its preview, `pending`, and how it treats AsciiDoc books. Does NOT own checkpoints, Propose and tidy (manual-specboard-checkpoints.md), the `spec-board` skill and `specboard.yml` (specboard-skill.md), the comments (manual-specboard-comments.md), Check (manual-specboard-check.md), how it keeps change marks, its change sites and flags (manual-specboard-marks.md), the marks' meaning or the Changes page (manual-books.md), the book build (book-build.md), the goal branch model (manual.md), or previews (usage/jam/previews.md).
prereqs: manual.md for the goal branch and the books' build; usage/jam/previews.md for exposing a port
tier: leaf
updated: 2026-12-12
---
# The spec whiteboard

:::mf-change{req=COV-661 id=1}

A **spec whiteboard** is where a person and the editor session write a change to a book's goal together.
It shows both books' pages from a `goal` branch,
an editor that both of them type in at once,
and a preview of the page as the book renders it, with every change from `goal` marked.
A book is a Markdown book ([](markdown-books.md)), which this page describes,
or an AsciiDoc book on Antora, which works as it did before Markdown books ([AsciiDoc books](#asciidoc-books)).
It is a Node server, built from `manual/specboard/` into the `spec-board` skill that every studio has ([](specboard-skill.md)); it runs in the editor's studio and is opened as a studio preview.
Jam needs no change for it: it uses the preview, `/squawks`, and an alarm, as any session can.

## Running it

`just specboard --to <target> [--port 4410] [--session <name>]` installs its pinned packages (its own `package.json`, so the books' build never installs them)
and serves every open topic on `127.0.0.1:4410`.
`--to` is the conversation a topic posts to (a `send` target: [comms-addressing](usage/jam/comms-addressing.md)),
usually where the person asked for the whiteboard.
The session runs it with `keep_start` and calls `expose(4410, "specboard")` ([previews](usage/jam/previews.md)),
so whoever has the `preview` right on the studio can open it.
`--session` is the session's name, which the whiteboard credits with the edits it finds on disk (default `session`).
The proxy's `X-Jam-User` header names the viewer:
the whiteboard shows it at the top and on their cursor;
with no header, the viewer is `unknown`.
The server listens on loopback only, so outside the studio it is reached only through the preview.
On SIGINT, SIGTERM or SIGHUP (Ctrl-C, `keep_stop`, or its terminal closing), it writes what the editors typed, then exits 0.

`just specboard pending` prints what waits for the session and exits 0, exits 1 when nothing does, and exits 2 when it fails:
each comment and reply that the session has not marked seen, with the commit it last saw ([Comments](#comments)),
and each **Propose** not listed before ([Checkpoints and Propose](#checkpoints-and-propose)).
It needs no running server.
While the server runs, the session keeps an alarm named `specboard`, schedule `* * * * *`, gate `just specboard pending`,
so it wakes with what `pending` prints:
the whiteboard posts as the session, and a session's own posts never wake it.
`just specboard-check` runs its tests.

## Topics

A topic is one proposal.
**New topic** in the topic picker asks for a name (`[a-z0-9-]`), a title, and optionally a change id;
the session opens one with `just specboard new <topic> --title <title> [--change <id>] [--to <target>]`,
which works whether the server runs or not.
A topic keeps the conversation it posts to (by default the server's `--to`).
The server fetches `origin/goal`,
adds a worktree under `.specboard/worktrees/<topic>/` on the branch `manual/goal-<topic>`,
and opens it.
The topic's change id (`[A-Za-z0-9_-]`, such as `COV-555`) names its marks and its section of the Changes pages;
by default it is the topic's name.
The server adds the change's section to each book's Changes page (`changes.md`)—a `## <id>: <title>` heading and an empty description to write—
and that section is the first thing the topic changes.
A book with no Changes page yet is skipped, with a warning.

A topic whose branch exists reopens from it:
the local branch, caught up with `origin` when it is only behind, or else the branch on `origin`.
Its change id is the one it had, else the section the branch adds to the books' Changes pages against `goal`,
else its name.
When the branch adds more than one section, the server opens nothing and asks for `--change`.
**Close** removes the worktree but keeps the branch;
it asks first when the worktree has edits not committed yet.
When the server starts, it adds back the worktree of each open topic that lost it,
and the topic's comments file from its `specboard/<topic>` branch when the file is gone.

## The screen

The screen follows the prototype on `goal` (`metafore/books/architecture/attachments/specboard-prototype.html`).

* **Pages**, on the left: both books' trees in nav order, as the book build's catalog has the pages and nav ([The catalog](book-build.md#the-catalog)),
under the headings in its `nav.md` files,
then the pages no nav lists,
each page indented by its nav depth and labelled as the book's nav shows it:
the nav entry's text, else the page's title, else its filename;
with its path in the book as the tooltip.
A book that doesn't load shows why under its title, with no pages: a `book.yml` that doesn't parse, say.
Each new, changed, or removed page is flagged ([Change marks](#change-marks)).
**New page** asks the book, area, path and title,
creates the page with its front matter
(the manual's `id` and `conventions`, or the architecture book's metadata) and its title,
and adds it to the area's `nav.md`,
after the last entry in the same directory, at its depth.
**Remove** removes the open page and its nav entry; the entry's children move up a level.
* **Editor**, in the middle: CodeMirror with Markdown highlighting,
everyone's cursor and selection under their name ([Co-editing](manual-specboard-coediting.md)), and [Check](#check)'s findings in the gutter.
The top bar shows who else has the page open; the editor's own bar has **Comment**.
A comment shows in the margin on its first line, with its lines tinted ([Comments](#comments)).
* **Preview**, on the right: the rendered page with its change sites ([Preview](#preview)),
with the open page's comments beside it and Check's findings under it;
it follows the editor's scroll.
Its tabs are **Page**, **Changes** (every change site of the topic, in nav order),
and one tab for each prototype (an `.html` file) in the `attachments/` folder beside the open page, served as is.
Dropping or pasting an image on the editor saves it in the `images/` folder beside the page
(a lower-case name, with `-2` added when the name is taken)
and inserts a `![](images/<name>)` line after the line it landed on.
* The top bar shows the topic's last checkpoint, or when the next one is due
and whether the topic has changes not committed or commits not pushed,
**Check**, and **Propose**.
When a checkpoint fails, it says so; hover for why, such as a merge to do by hand.

## Preview

At start, the server loads each open topic's catalog of both books with the book build ([The catalog](book-build.md#the-catalog)):
pages, nav, images, and attachments, from the topic's worktree,
so links and images resolve as the books' build resolves them,
under the version `goal`.
The server updates the catalog when a page, image or attachment is added, removed or renamed,
by **New page**, **Remove**, a dropped image, or on disk,
so a link to a new page resolves at once.

On each edit, anyone's, the screen sends the page's text, and the server renders it with the book build's `render`,
the function and plugins the site uses ([Rendering a page](book-build.md#rendering-a-page)).
The screen shows it in the books' own style sheet, `manual/bookbuild/ui/book.css`.
A link that names no page or section shows red, and the line under the preview counts them.
A `mermaid` fence shows its source until typing pauses for 2 s;
then the book build's `diagrams.js` renders it with headless Chrome and, run from source, the books' `mmdc` (`manual/node_modules`; the skill: [](specboard-skill.md)),
in a worker thread, caching in `manual/build/diagrams/` as the books' build does.
A link in the preview to another page opens that page in the editor, and one to a place on the page scrolls there.

`just specboard` installs `manual/`'s packages when they are missing;
without them, the preview lacks its diagrams, and says so.
When the book build doesn't load, Markdown pages don't render, and the server logs why once.
After fixing it, restart the whiteboard: Node keeps a module that failed to load, so the server can't load it again.
A page of a book whose `book.yml` doesn't parse doesn't render either: the preview names `book.yml` and the error,
and the server logs it once, and again only when it changes.
A page that differs from `goal` renders with its change sites ([Change marks](#change-marks)).

## AsciiDoc books

A book folder with an `antora.yml` instead of a `book.yml` is an AsciiDoc book on Antora.
For it, the whiteboard works as it did before Markdown books:
its nav is `nav.adoc`, its Changes page `changes.adoc`, and a dropped image inserts an `image::` line;
the preview loads the book's Antora catalog with the site attributes of the playbook that `specboard.yml` names,
and renders a page with Antora's AsciiDoc loader and the extensions in the repository's `standards/extensions/`,
in the team site's UI styles: the UI bundle that `scripts/manual-ui.sh` fetches, and `standards/ui/`'s `book.css`;
`just specboard` fetches the UI bundle when it is missing, and without it the preview lacks the site's styles and says so;
the marks are AsciiDoc's ([](manual-specboard-marks.md)), and Check builds with Antora ([](manual-specboard-check.md)).
New editing features, such as editing in place, come to Markdown books only ([](decisions/0003-markdown-books.md)).

## Change marks

1 s after the last edit, the server brings the topic's change marks in step with its difference from `goal`,
as an edit of its own that shows in every editor, so nobody types a mark: [](manual-specboard-marks.md).

## Check

**Check**, in the top bar, runs in the topic's worktree what the gate on `goal` runs
(the books' build with `changes.js`, `just vale` and the docs audit) and shows its findings at their lines: [](manual-specboard-check.md).

## Comments

Select lines and click **Comment**; replies thread under it, and **Resolve** closes the thread.
A person's comment or reply posts to the topic's conversation, and `pending` lists it until the session marks it seen:
[](manual-specboard-comments.md).

## Co-editing

Each open page is a Yjs document that everyone's editor and the session's file edits merge into,
written to the file 500 ms after the last edit:
[](manual-specboard-coediting.md).

## Checkpoints and Propose

Two minutes after a topic's last edit, the server commits and pushes it;
**Propose** asks the session to tidy the topic's commits and open the pull request into `goal`:
[](manual-specboard-checkpoints.md).

## Limits

* One server per studio; every topic shares it.
* The preview renders the open page only.
Nav and the site's search show in the books' build.
* The server trusts `X-Jam-User` for names only;
who may open the whiteboard is the preview's `preview` right.

:::
