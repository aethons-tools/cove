---
summary: "The Books view in the Jam app (`web/app/src/books/`): its routes and the **Books** tab, the page tree, a page rendered in the browser with the book build's unified plugins (anchors as-is, or requests applied and marked), Mermaid in the browser, links between pages, Next and Goal, a page's requests and revisions, its editor (`web/app/src/books/edit/`, on MDXEditor), where a member writes a request on the page as it looks, and how the view links to and from the status page, whose **Board** shows it."
read_when: You are changing the Books view in the Jam app, how it renders a page or a request's changes, its editor (**New request**, the request panel, the page editor, locked blocks, change marks), its routes or the **Books** tab, or how the status page links to a page.
owns: "the Books view (`web/app/src/books/`, `src/routes/Books.tsx`), its routes and the **Books** tab, its rendering of pages in the browser (`web/app/src/books/render/`), its editor (`web/app/src/books/edit/`), and its links to and from the status page. Does NOT own the books records or the books API's read routes (books.md), a request's lifecycle, its rights, or the write routes the editor calls (books-lifecycle.md), the page format (protophor's markdown-books.md), MDXEditor's settings and the round trip (manual-mdxeditor.md), or the status page (status-page.md)."
prereqs: books.md for the records and the API the view reads; books-lifecycle.md for the moves and edits the editor makes
tier: leaf
updated: 2026-12-22
---

# The Books view

The Books view shows a project's books in the Jam app:
the page tree, a page rendered, its versions, and the requests that change it.
It reads the books API ([](books.md#the-books-api)),
and its editor writes requests through it ([Editing](#editing)).

## Routes and the tab

| Route | Shows |
| - | - |
| `p/:project/books` | the first book's start page, the first entry in its `nav.md` |
| `p/:project/books/:book/*` | the page at that path in the book, such as `p/jam/books/architecture/usage/jam/books` |

`booksPath(project, book?, path?)` in `src/paths.ts` builds them.
A path names a page without `.md`; a `#` fragment is a heading's slug.
The query `?v=goal`, or `?v=` and a request's id, names the version shown; with none, it is **Next**, and a link between pages keeps it.
The title bar's **Books** tab opens the Books view of the project that the **Status** tab opens ([app-scope](app-scope.md)),
and a principal who is no member has no such tab.
A `books` live event invalidates `["books"]`, so the view refreshes when a project's books are imported.
When the status page's **Board** shows the view ([status-page](status-page.md#board)), the status page's route stays:
the view keeps the page it shows itself, as an `Embed` (`src/books/where.tsx`), and its links to its own pages go there, not to the routes, unless opened in a new tab.

## The screen

| Part | File | Shows |
| - | - | - |
| Book switcher | `BookSwitcher.tsx` | the project's books by name, with the open book selected |
| Page tree | `PageTree.tsx` | the book's nav, from its `nav.md` files, with the open page highlighted; a page no `nav.md` lists goes under **Other pages** |
| Version | `VersionSwitch.tsx` | **Next** (as-is) and **Goal** (every open request applied and marked), and a request picker that applies one request and those in its `after` |
| Page | `BookPage.tsx` | the page, rendered |
| Page panel | `PagePanel.tsx` | the page's label and its district on the map, the tickets labeled with the page and their statuses (from the status API), the open requests with a mark in it and their states, and its revisions with their commits |

## Rendering

The view renders a page in the browser from its text,
with the book build's unified pipeline (`web/app/src/books/render/`):
remark with remark-directive, GFM, definition lists, and front matter,
then the book build's plugins for blocks, internal content, links, and requests,
copied from `third_party/protophor/bookbuild/plugins/`.
So a page looks as the team site's build shows it, with these differences:

* Internal content shows, marked, as on the team site: only the project's members read the view.
* A link to another page goes to its route in the view; a link that names no page shows as plain text, marked as broken.
* A `mermaid` fence is drawn in the browser by Mermaid, loaded as a lazy chunk, with its `alt` as the image's text.
* An image loads from the books API ([](books.md#the-books-api)).
  An SVG image or an attachment, such as a prototype in HTML, is a link that downloads it:
  the books API serves only raster images inline.

With **Next**, the page shows its as-is text.
With **Goal** or a request, it shows its text with those requests applied, as `book_read` gives it,
in `after` order, leaving out a request whose state has errors, conflicts, or `notAfter`, and those after it,
and their changes marked as the team site's Goal marks them:
changed text in orange, added text in green, and removed text struck through in red.
A page that a request adds shows in the tree, in its place, all in green.

## Editing

A member writes a request on the page as it looks,
with the request picked in the version switch ([](books-lifecycle.md)).
`web/app/src/books/edit/` holds the editor,
built on `@mdxeditor/editor` (MIT), loaded as a lazy chunk.

| Part | File | Shows |
| - | - | - |
| **New request** | `NewRequest.tsx` | in the version switch: a parent unit, picked by its key or title, and the title and changelog; **Create** makes a `draft` and shows it |
| Request panel | `RequestPanel.tsx` | in place of the page panel while a request is shown: its title, changelog, lifecycle state, Check state and findings, the requests it's written after, the pages it changes, a link to its conversation, and the buttons that its state and the viewer's rights allow: **Edit**, **Propose**, **Approve**, **Apply**, and **Remove** |
| Page editor | `PageEditor.tsx` | in edit mode, the page with the request applied, in the editor library, with its toolbar: text styles, headings, lists, links, tables, images, and code |
| Locked block | `LockedBlock.tsx` | in the page editor, a block it locks, drawn as the view draws it, and its button: **Edit source** or **Write after** |
| Team-only block | `TeamOnlyBlock.tsx` | in the page editor, team-only content in a frame labeled **Team only**, its blocks edited in place |
| Change mark | `ChangeMarks.tsx` | in the page editor, beside each block this request adds or changes, and as a struck-through copy where it deletes one: the mark and its **Undo** |

**Edit** turns the request's view into edit mode, in the same layout.
The page editor loads the page with the request applied, as `book_read` gives it.
Team-only content (`:::internal`) is a directive descriptor with a nested editor,
so its blocks are edited in place like the rest of the page.
The editor locks two kinds of block, each a directive descriptor of the editor library that keeps its Markdown as it is:

* Blocks the editor library doesn't keep as written: definition lists and diagrams.
  Each has **Edit source**, which opens its Markdown in a code editor.
* Blocks with another open request's mark.
  That request's change shows as two locked blocks, its `mf-del` and its `mf-ins`, drawn as the view marks them.
  Each has **Write after**, which adds that request to this one's `after`, saves, and reloads,
  so that request's text is in the page and can be edited ([Editing a whole page](books-lifecycle.md#editing-a-whole-page)).

The editor marks this request's changes as you type.
It compares the page's blocks with the base's, as Jam does on **Save** ([Editing a whole page](books-lifecycle.md#editing-a-whole-page)),
and draws the marks as decorations, so they're never part of the page's Markdown:
a bar beside a block the request adds or changes, and a struck-through copy where it deletes one.
A mark's **Undo** puts the base's block back.
A team-only frame is one block for its mark and its **Undo**.
Inside a frame, a block with another open request's mark is locked as it is outside one,
and the frame's other blocks stay editable.
Changes inside a block are marked in the view, not in the editor.

Front matter isn't shown.
An image added from the toolbar is sent as an `add-file` op, under the book's `images/`, in the same `edit`,
while a page still links it: one deleted from the page again isn't sent.
In edit mode, a page's menu in the tree offers **Add page** and **Remove page**;
a page the request adds opens in the page editor whole.

On **Save**, the editor sends each page it changed as one `page` op, with the version it read, in one `edit`
([Editing a whole page](books-lifecycle.md#editing-a-whole-page)).
**Cancel** drops the changes.
A refusal shows at its block, and **Save** stays off until there's none;
a 409 on the version says that someone else saved the request, with **Reload**.
Outside edit mode, a `books` live event refreshes the request.

## With the status page

The status page and the Books view link to each other:

* The status page's **Books** opens the Books view of the same project.
* The status page's **Board** shows the Books view in its place, with the agent chats over it ([status-page](status-page.md#board)).
* A page on a ticket's card, or in a district's window, opens its route in the view ([status-page](status-page.md#the-page)).
* The page panel's district opens the status page with that district's window open (`?district=` and its id),
  and a ticket opens its card there (`?ticket=` and its key).
