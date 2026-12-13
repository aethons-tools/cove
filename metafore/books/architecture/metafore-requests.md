---
summary: "The interface of metafore's requests, which every request command builds on: the layout under metafore/requests/, the anchors in a page, the request.yml fields, the hash rule, conflicts and after, the API of manual/bookbuild/requests/model.js, and the command lines of apply, remove, check and overlay."
read_when: You are writing or reviewing a request, running `just request` (apply, remove, check, overlay), writing a request command (apply, remove, check, overlay) or the view's checklist, calling requests/model.js, or a request is reported in conflict, stale, after-blocked or with a slot with no anchor.
owns: the request format (metafore/requests/<id>/, request.yml, the anchors' attributes and slots), the hash rule, the rules for conflicts and after, the findings and their levels, requests/model.js's API, and the commands' command lines. Does NOT own why requests replace goal (the book-as-home design, §3 and §6), how the build renders anchors (book-build.md), or the Markdown of a page (markdown-books.md).
prereqs: the book-as-home design's §6, docs/superpowers/specs/2026-12-11-book-as-home-design.md; markdown-books.md
tier: leaf
updated: 2026-12-13
---
# Requests

A request is a change to the books that hasn't landed yet:
a directory under `metafore/requests/`,
plus anchors in the pages that mark the text it changes.
This page is the interface that every request command builds on.
Its rules come from §6 of the book-as-home design
(`docs/superpowers/specs/2026-12-11-book-as-home-design.md`),
which says why requests replace the `goal` branch.
Where §6 leaves a detail open, this page chooses it, and marks the choice **(chosen here)**.

## The layout

```text
metafore/
  books/<book>/…           the pages, as-is
  requests/<id>/
    request.yml            the request
    <book>/<path>.md       a new page, at its path under metafore/books/
```

The directory's name is the request's id, such as `COV-1000`,
or `fixes` for the standing *Fixes* request.
An anchor's `req` is that name.
Every file in the directory but `request.yml` is a new file,
and its path in the directory is its path under `metafore/books/`.
Dot files are left out **(chosen here)**.

## Anchors

A page holds its as-is text and anchors.
Each anchor names its request (`req`) and a slot (`id`) that's unique within the request.

| Anchor | Form | Its slot has |
|---|---|---|
| `:::mf-change{req=… id=…}` … `:::` | container | `anchored` and `text`: the text replaces the enclosed blocks |
| `:mf-change[…]{req=… id=…}` | inline | `anchored` and `text`: the text replaces the enclosed text |
| `::mf-insert{req=… id=…}` | leaf | `text` only: it's inserted here, as blocks |
| `:mf-insert{req=… id=…}` | inline | `text` only: it's inserted here, in the line |
| `:::mf-delete{req=… id=…}` … `:::` | container | `anchored` only: the enclosed blocks go |

Anchors are found the way the book build parses a page:
remark with remark-directive, so text in code is never an anchor.
A slot's `text` is Markdown, and is parsed the same way,
so another request's anchors can sit in it (see [After](#after)).
An `mf-` directive in a form the table doesn't list,
or without a `req` or an `id`, is a format error **(chosen here)**.

## request.yml

```yaml
title: Improve ADR 0001
changelog: Updated the prerequisites for ADR 0001
standing: false
after: []
removes:
  architecture/decisions/0002-old.md: sha256:9b1c…
slots:
  1:
    anchored: sha256:3f2a…
    text: |
      * A live run on an API-key principal,
      to measure cost per session and check prompt caching from several different strategies.
  3:
    anchored: sha256:c04e…
```

| Field | Value |
|---|---|
| `title` | Text; required. |
| `changelog` | Text, one line for the Changes pages; required **(chosen here)**. |
| `standing` | `true` for a request that Apply empties but keeps, such as *Fixes*; `false` when left out. |
| `after` | The ids of the requests this one is written against; `[]` when left out. It can't name the request itself. |
| `removes` | A mapping of each page the request removes, by its path under `metafore/books/`, to the hash of the whole page. |
| `slots` | A mapping of each slot id to its `anchored` hash, its `text`, or both, as the anchor's kind needs (see [Anchors](#anchors)). |

Any other field is an error **(chosen here)**, and so is a duplicate key.
A slot id is a string: the key `1:` in YAML is slot `"1"`, which `id=1` names.
A hash is `sha256:` and 64 lowercase hexadecimal digits.

## The hash

A slot's `anchored` hash is over the text its anchor encloses, taken this way:

1. Take the source text between the anchor's opening and its closing:
   the blocks inside a container, or the text in an inline change's brackets.
2. Strip every other anchor in it: a change or delete keeps what it encloses and loses its markup, and an insert goes.
3. Collapse each run of whitespace to one space, and drop whitespace at the start and end **(chosen here)**.
4. Hash the result with SHA-256, as UTF-8.

So breaking a passage's lines anew, re-indenting it, or stripping an inline anchor from it, doesn't change its hash.
A `removes` hash is over the whole page, front matter and all, taken the same way **(chosen here)**.
An insert has no hash.
The anchors of a request written `after` another are in that request's slot text,
so their hashes are over that text.

## Conflicts

An anchor inside another request's anchor, in a page or in a slot's text,
puts its own request *in conflict* with the outer one.
The outer request isn't held up.
A request in conflict isn't worked: Apply refuses it, and Overlay leaves it out.
An anchor inside an anchor of its own request, or in its own request's slot text, is a format error.
The tooling that writes a request's anchors never encloses another request's anchor;
it writes the new request `after` the other one instead.

## After

An edit to text an open request changes is written against that request's text:
its anchors sit in the earlier request's slot text, and its `after` names the earlier request.
A request is *after-blocked* while a request in its `after` is still open, that is, still has a directory.
An `after` entry whose request has landed or been removed doesn't block **(chosen here)**.
A request with an anchor in another request's slot text, without that request in its `after`,
is reported as `not-after` **(chosen here)**: Overlay couldn't order the two.
A request whose `after` leads back to itself, directly or through other requests,
is reported as `after-cycle` **(chosen here)**: the requests on the cycle block each other for good.

## The findings

Check reports these; `requests/model.js` works them out.
Level `error` is what makes the format unreadable, and fails the gate;
`decision` is for the editor agent to settle, and makes Apply refuse the request.

| Code | Level | Meaning |
|---|---|---|
| `bad-request` | error | A request directory has no `request.yml`, or it isn't valid **(chosen here)**. |
| `bad-anchor` | error | An `mf-` directive that isn't an anchor **(chosen here)**. |
| `no-request` | error | An anchor of a request that has no directory. |
| `duplicate-slot` | error | Two anchors of one request with one slot id. |
| `unknown-slot` | error | An anchor whose `id` isn't one of its request's slots. |
| `self-nested` | error | An anchor inside an anchor of its own request, or in its own request's slot text. |
| `slot-mismatch` | error | A slot's fields don't fit its anchor's kind **(chosen here)**. |
| `conflict` | decision | The request is in conflict. |
| `stale` | decision | A slot's or removed page's text no longer matches its hash, or a removed page is gone. |
| `unanchored` | decision | A slot with no anchor. |
| `not-after` | decision | See [After](#after). |
| `after-cycle` | decision | See [After](#after). |

Check also reports the map's findings, `bad-map` and two at level `info` ([](metafore-map.md)).
After-blocked isn't a finding: it settles itself when the earlier request lands,
unless its `after` leads to a cycle.
`after-cycle` reports only the requests on the cycle:
a request after one of them, but not on it, is blocked for good with no finding of its own.
A new page's path isn't checked against the books.

## The module: requests/model.js

`manual/bookbuild/requests/model.js` reads and works out; it writes nothing.
Its tests are `manual/bookbuild/test/requests-model.test.js`, on the tree in `test/fixture-requests/`.

| Export | What it does |
|---|---|
| `model(root)` | `load`, then `analyze`: `{pages, requests, broken, anchors, problems, states}`. |
| `load(root)` | Reads the working tree at `root`: `pages` (a `Map` of each `.md` file under `metafore/books/`, by its path there, to its text), `requests` (a `Map` of id to request), `broken` (the ids of directories with no readable `request.yml`), and `problems`. |
| `parseRequest(id, text)` | Validates a `request.yml`: `{request, problems}`. A request is `{id, title, changelog, standing, after, removes: Map, slots: Map<id, {anchored?, text?}>, files}`. |
| `analyze({pages, requests, broken?})` | The anchors (each with its `place`, `{page}` or `{req, slot}`), the findings (`{level, code, req, slot?, place?, line?, message}`), and `states`. |
| `findAnchors(text)` | The anchors in a page or a slot's text, in source order: `{req, id, kind, form, start, end, inner, line, within}`. `start` and `end` are offsets in `text`, `inner` is the span the anchor encloses (`null` for an insert), and `within` lists the indexes of the anchors around it. |
| `strip(text, anchors?, start?, end?)` | The text from `start` to `end` with its anchors stripped. |
| `hash(text)`, `enclosedHash(text, anchors, anchor)`, `pageHash(text)` | The hash of stripped text, of what an anchor encloses, and of a whole page. |

A request's state is `{conflicts, stale, blockedBy, unanchored, notAfter, errors, ready}`:
the requests it's in conflict with, its stale slots and pages, the open requests in its `after`,
its slots with no anchor, the requests whose slot text holds its anchors outside its `after`,
its count of format errors, and whether Apply may take it (all of them empty, and no errors).

## The writer

`manual/bookbuild/requests/edit.js` writes requests in this format for the spec whiteboard ([](manual-specboard-marks.md)) and any other tool that writes one.
Each function takes text and returns text: it reads and writes no file.
What it writes has no format error that `analyze` would find,
and where the format doesn't allow an edit, it throws a `Refusal` that says why.
Its tests are `manual/bookbuild/test/requests-edit.test.js`.

| Export | What it does |
|---|---|
| `newRequest({title, changelog})` | The text of a `request.yml` with those fields and no slots. |
| `writeRequest(request)` | The text of a `request.yml` for a request in `parseRequest`'s shape: its fields in this page's order, `after` and `standing` only when they aren't the defaults, the slots by id, and each slot's text as a literal block. |
| `nextSlot(request)` | One more than the request's highest slot id that is a number, or `1`. |
| `placeAnchor(text, {req, slot, kind, start, end})` | `{text, anchored, form}`: `text` (a page or a slot's text) with an anchor of `kind` (`change`, `insert` or `delete`) placed on the span from `start` to `end`, an insert at `start`. A span within one block takes the inline form, and a span across blocks a container around the whole blocks it touches; a delete is a container only. A container's fence is longer than any colon fence it holds, and a blank line goes before and after each fence. For a change or a delete, `anchored` is the hash of what it encloses. It refuses a span in front matter, a table, or code, across part of an anchor, or inside or around an anchor of another request, or of `req` itself. |
| `dropAnchor(text, req, slot)` | `text` with that anchor stripped: a change or delete keeps what it encloses, and an insert goes. |
| `reanchor(text, req, slot)` | The hash of what that anchor encloses in `text` now, to write as the slot's `anchored`. |

## The commands

Each is `node manual/bookbuild/requests/cli.js <command> [--root <dir>] …`, or `just request <command> …` in cove,
run from a repository's root by default, and exits 1 when it refuses or fails, saying why, and 2 on a bad command line.
The gate's `requests check` step runs `just request check`.

| Command line | What it does |
|---|---|
| `apply <id>` | Puts each slot's text in place, deletes what `mf-delete` encloses, copies the new pages, removes the listed pages, strips the request's anchors wherever they are, and deletes its directory (a standing request's directory stays, with no slots). It refuses a request that isn't `ready`. |
| `remove <id>` | Strips the request's anchors wherever they are, keeps the as-is text, and deletes its directory. It refuses a request that another request lists in `after`. |
| `check [--json]` | Lists the findings, one a line: `level: file:line: code: message`, then a count of each level. It exits 1 only on an `error`. `--json` prints `{problems, states}` for the view and the editor agent. |
| `overlay <page> (<id>… \| --all)` | Prints the page (its path under `metafore/books/`) with the requests applied in memory, in `after` order, and marked, for the view to render. Naming a request also names those in its `after`. A request in conflict can't be named; `--all` leaves it out, and any request whose `after` names one it leaves out. |
