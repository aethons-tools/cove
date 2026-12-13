---
summary: "How the spec whiteboard writes a request as a person edits the page rendered with it applied (`requests/edit.js`): placing an insert, a change or a delete with `+`, Enter and Delete, where a change can't go, the slots and their hashes in `request.yml`, stale slots and Re-anchor, New page, Remove and Restore, writing after another request, the page tree's flags, the Request tab, and `GET /api/requests/<id>/changes`."
read_when: A whiteboard change lands in the wrong place, is refused, or its slot goes stale, a page the request adds or removes looks wrong, the request's `after` or its flags and Request tab look wrong, or you are changing how manual/specboard/ places anchors and writes `request.yml`.
owns: How the whiteboard places and drops anchors and writes slots, where a change can't go, Re-anchor, New page, Remove and Restore, writing after a request, the page tree's flags, the Request tab, and GET /api/requests/<id>/changes. Does NOT own the request format and the hash (metafore-requests.md), the writer `requests/edit.js` (metafore-requests.md), the rendered page and the screen (manual-specboard.md), or the slots' co-editing (manual-specboard-coediting.md).
prereqs: manual-specboard.md for the screen and the rendered page; metafore-requests.md for the anchors, slots, and hashes
tier: leaf
updated: 2026-12-13
---

# Spec whiteboard: changes, anchors, and slots

The whiteboard writes a request in the format of [](metafore-requests.md):
the anchors in the pages, the slots and their hashes in `request.yml`, and the request's new files,
with the book build's `requests/edit.js` ([The writer](metafore-requests.md#the-writer)),
so nobody types an anchor or a hash.
A person edits on the page rendered with the request applied ([The screen](manual-specboard.md#the-screen)):
each change they make there is an anchor in the page and a slot in `request.yml`.
A page in the books keeps its as-is text: a request never changes it.

## Editing on the page

Each rendered block and text carries its place, from the book build's `places` ([Rendering a page](book-build.md#rendering-a-page)),
so a click or a selection on the page is a span of the page's source, or of a slot's text.
A selection that cuts an inline element (a link, a code span, emphasis) widens to the whole element,
and a selection across blocks widens to the whole blocks it touches.

* **`+`**: click in the page, which puts the caret there, and press `+`, and the insert dialog asks for the text, in Markdown.
A click between blocks, or at the start or end of a block, inserts blocks there, as a `::mf-insert` leaf;
a click inside a line inserts text in the line, as an inline `:mf-insert`.
* **Enter**: select text and press **Enter**, and the change dialog shows the selected text, in Markdown, to edit.
A selection within one block is an inline `:mf-change[…]`,
and a selection across blocks a `:::mf-change` container around them.
* **Delete** or **Backspace**: select text and press either, and it's deleted at once.
Whole blocks take a `:::mf-delete` container;
text within a block takes an inline `:mf-change[…]` with empty text.
The deleted text shows struck through, so a click opens its panel, where **Drop** brings it back.

In either dialog, **Save** places the anchor, naming the request (`req=<id>`) and a new slot, one more than its highest slot id,
writes the slot with its text and its `anchored` hash, taken by [The hash](metafore-requests.md#the-hash),
and the page renders again with the change.
**Escape** closes a dialog and places nothing.
The server places a change only where the text still holds what the page showed there, with up to 24 characters round it on each side.
On text that has changed since, it refuses the change with 409, and a span that isn't in the text with 422.
The anchor is the server's edit, credited to the person who saved it ([Checkpoints](manual-specboard-checkpoints.md)).

Clicking a change opens its panel: the original text, read-only, and the slot's text, to edit.
Typing there edits the slot, co-edited as a Yjs document of its own ([Co-editing](manual-specboard-coediting.md)),
and the page renders the change as it's typed.
**Drop** strips the anchor, keeps the as-is text, and removes the slot.
Pressing `+`, **Enter** or **Delete** inside this request's change opens that change's panel instead of placing a new one.

## Where a change can't go

The server refuses a change, and the screen says why, where the format doesn't allow an anchor:

* In front matter, a table, or inside code.
* Across part of another change.
* Inside or around another request's change that isn't in this request's `after`:
an anchor there would put this request in conflict with it ([Conflicts](metafore-requests.md#conflicts)).
The page says to open that change's panel and change its text there ([Writing after a request](#writing-after-a-request)).

An edit that no anchor can hold, such as a new row in a table, waits for the build that applies the request:
the person and the session write it in the request's parent issue.

## Slots

The server writes `request.yml` whole, with `edit.js`,
500 ms after the last edit to any of its slots, its title, or its changelog line,
keeping its fields in the format's order and its slots by id.
A change that also writes a page or a nav (placing or dropping an anchor, New page, Remove) writes them in the same turn as `request.yml`:
the page and the nav go back if `request.yml` then fails to write.
When the session edits `request.yml` on disk, the server reads it again
and applies each slot's difference to the slot's document as the session's edit.

A slot whose anchor encloses text that no longer matches its `anchored` hash is stale ([The findings](metafore-requests.md#the-findings)),
which happens when a merge from `origin/main` changes the as-is text.
Its gutter mark and its panel show **Stale**, and the panel's original text is what the anchor encloses now.
After the person or the session checks the slot's text against it, **Re-anchor** writes the hash of that text.

## Pages

**New page** asks the book, area, path and title,
and creates the page in the request's directory, at its path under `metafore/books/`
(`metafore/requests/<id>/<book>/<path>.md`),
with its front matter (the manual's `id` and `conventions`, or the architecture book's metadata) and its title.
It adds the page's nav entry to the area's `nav.md`,
after the last entry in the same directory, at its depth,
as a `::mf-insert` entry whose slot's text is the link.
A new image or attachment is a file in the request's directory too.

A page the request adds is the request's text throughout, so it renders all green, and its file is what's edited:
clicking a block opens the panel with the block's Markdown,
`+`, **Enter** and **Delete** edit the file where they land,
and **Source** opens the whole file, front matter included, in the panel.

**Remove**, on a page the request adds, deletes its file and its nav entry's slot.
On a page in the books, it lists the page under `removes` with its hash ([request.yml](metafore-requests.md#requestyml)).
The page's nav entry stays: a nav entry can't be removed with an anchor,
so the build that applies the request removes it.
**Restore**, on a removed page, takes it off `removes`.

## Writing after a request

Another open request's change shows its id in the gutter, in grey.
Clicking it opens its panel read-only.
Selecting text in the panel's current text and pressing **Enter**, `+` or **Delete** places this request's anchor in that request's slot text, in its `request.yml`,
and adds that request to this request's `after` ([After](metafore-requests.md#after)),
so its changes render applied from then on.
Dropping the last anchor of this request in another request's slot text takes that request off `after`.
The server never adds an `after` that leads back to this request, and refuses the change instead.

## In the screen

* **Pages**: `+` on each page the request adds, `●` on each page it changes,
and the removed pages, struck through, under **Removed** at the end of their book.
* **Page**: each change in orange (with the text it replaces as its tooltip), each insert in green, and each delete struck through in red, with its request's id in the gutter, and **Stale** on a stale slot's.
* **Request** tab: the pages the request changes, adds, and removes, in nav order;
a page opens at its first change.

`GET /api/requests/<id>/changes` returns the same:
`pages` (each page the request changes, `changed`, or `new`), `removed`,
and `slots` (`slot`, `page`, `line`, `kind`, `form`, `stale`), with a slot in another request's text placed by that request and slot.

## Limits

* In a dialog and in this request's panel, `+`, **Enter**, and **Delete** type as usual.
They place a change on the page, and in another request's panel, which is read-only ([Writing after a request](#writing-after-a-request)).
* The hash covers the enclosed text with whitespace collapsed, so a stale slot means the words changed;
re-wrapping the lines of a page doesn't make a slot stale.
