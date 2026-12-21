# Protophor in Jam — design

Issue: COV-875.
Agreed with the user in chat on 2026-12-21.
Builds on the book-as-home design (`2026-12-11-book-as-home-design.md`)
and the status view design (`2026-12-11-metafore-status-view-design.md`),
and reverses part of request COV-674 (protophor as a plugin in its own repository).

In this document, **Jam** is the product and **cove** is the project that builds it.

## Intent

Protophor is how a team writes its books, plans changes to them as requests,
and sees its work on a map of its metaphor.
It works, but it's spread out:
its tools live in a plugin and a separate repository,
each repository holds its books as files with a pinned copy of the tools,
a GitHub workflow builds a team site on GitHub Pages,
Jam's status page fetches `map.json` and `requests.json` from that site,
and the spec board runs in the editor's studio as a preview that the status page frames.
So the relationships between pages, requests, tickets, and the map
exist only after a build publishes them,
and nobody can see them in one place.

The user wants protophor served by Jam itself, not by sessions:
the map, the books, and the UI around them,
for every project in Jam, not only cove.
Jam becomes the home of a project's books, requests, and map,
and sessions become clients of it, as they already are of tickets and messages.

## Goals

- Jam stores each project's books, requests, and map as its own records, and is their source of truth.
- People read and edit them in the Jam app; sessions read and edit them through Jam tools.
- A request is a Jam record with a lifecycle, approved in Jam on the rendered page,
  and linked to the units of work that build it.
- The status page reads the map and requests from Jam's store, not from a published site.
- Every project in Jam can have books, requests, and a map.

## Non-goals

- Protophor outside Jam. The plugin and the `aethons-tools/protophor` repository retire.
- A public read view. Only a project's members read its books, in Jam, behind sign-in.
- Changing the Markdown format, the request format, or the map format.
  They move into Jam unchanged; only where they're stored changes.
- Changing how tickets are planned and dispatched.

## Anti-goals

- **Two sources of truth.** Once a project's books are in Jam,
  nothing edits the copy in git by hand, and no tool reads books from anywhere but Jam
  except through the generated copy.
- **A second runtime in Jam's server.** Jam's server stays Go; no Node subprocess.
- **Losing what requests give today:** a page changes in the same pull request as the code it describes,
  and an approved request can't be applied over text it wasn't written against (stale, conflict, after).
- **Losing the book in a session's checkout.** Sessions working on code still read the architecture book as files.

## Approaches

Three decisions shaped this design. The user chose each one.

**Where the books live.**

1. *Git stays the source*: Jam reads each project's `metafore/` and serves it;
   edits become commits and pull requests that Jam makes.
2. *Jam's store is the source*: books, requests, and maps are Jam records;
   git gets a generated copy.

The user chose 2, for fast editing and relationships that are real links inside Jam.
To keep pages versioned with code, Jam writes a generated copy into the repository
in each build pull request (see [The generated copy](#the-generated-copy)).
If the link between books and `main` still falls short,
a later step can write the resolved books to `main` on every merge.

**Protophor outside Jam.**

1. *Protophor becomes a Jam feature*, and its repository and plugin retire.
2. *Protophor stays a library* that Jam embeds, still usable outside Jam.

The user chose 1: option 2 keeps a second home, which is the split this work removes.
The name *protophor* stays as the feature's name in Jam.

**Where Markdown becomes pages.**

1. *Go owns the model, the app renders*: Jam's server stores the records
   and ports the request logic (anchors, slots, hashes, check, apply) to Go;
   the Jam app renders Markdown in the browser with the unified pipeline the book build uses.
2. *Everything in Go*: the server renders HTML too (goldmark and extensions).
3. *Run the Node book build inside Jam* as a subprocess.

The user chose 1.
It follows the pattern of Jam's whiteboards
(stored by Jam, edited live in the app, read and edited by sessions through compact tools),
keeps the server in one language,
and ports only what must be authoritative: what a request is, and whether it applies.
Option 2 is the largest port and still needs a headless browser for diagrams;
option 3 moves the two-language split inside Jam.

## 1. The records

Each project in Jam has zero or more **books**, zero or more **requests**, and at most one **map**.

**A book** has a name (`help`, `architecture`), a `label` (book.yml's, such as `arch/`),
its `book.yml` settings, and its **files**: pages (Markdown), `nav.md`, images, and attachments,
each by its path in the book.
A page's record holds its text with the open requests' anchors in it, as a page in `metafore/books/` does today.
Its **as-is text** is that text with the anchors stripped (`metafore-requests.md`'s strip).
A file has **revisions** of its as-is text only:
placing, editing, or dropping an anchor changes the record but makes no revision,
so writing or deleting a draft request leaves a page's history alone.
A revision is made when a request is applied,
and is recorded with that request and the merge commit that landed it.

**A request** has the fields of `request.yml` (`title`, `changelog`, `standing`, `after`, `removes`, `slots`),
its new files, its anchors in the as-is pages, and three things that are new:

- **Its unit.** The request's parent unit of work (`wrk_…`), whose tracker issue is the request's id today (such as `COV-1000`).
  The units under that parent are the request's build.
- **Its state**, one of:
  `draft` (being written),
  `proposed` (ready for review and approval),
  `approved` (agreed, not yet built),
  `building` (a build pull request that applies it is open),
  `applied` (that pull request merged; the request's text is now the as-is text),
  or `removed` (dropped; its anchors are stripped).
  The Check state (`ready`, `stale`, `conflicts`, `blockedBy`, and so on)
  is computed, as today, and shown alongside.
- **Its conversation.** A channel where people and sessions discuss the request,
  as a unit's work log is for a unit.

The id stays the parent issue's key, so `req=` in anchors and the `page:` labels don't change.

**The map** is `map.yml`'s content, unchanged, as one record per project.

Jam keeps all of these in Postgres, like units and whiteboards.
The request model's rules (anchors, the hash, conflicts, after, the findings)
are those of protophor's `metafore-requests.md` and `metafore-map.md`, unchanged,
and their pages move into cove's architecture book.

## 2. Reading

**In the Jam app**, a project gets a **Books** view:
the books' page tree, a page rendered, its versions, and the open requests on it.
The app renders a page from its Markdown with the same unified pipeline the book build uses
(remark, remark-directive, GFM, definition lists, front matter),
including request anchors rendered as-is, or with requests applied and marked as changes,
and Mermaid diagrams drawn in the browser.
The Books view and the status page link to each other:
a district on the map opens its pages, and a page shows its district and its tickets.

**Versions.** *Next* is the as-is text.
*Goal* is the as-is text with every open request applied, as today.
*Released* is each file's latest revision whose merge commit is in the project's release branch.

**Sessions** read through tools (see [Sessions](#5-sessions)),
or, for a repository with a generated copy, from their checkout.

## 3. Requests

A request is written in the Jam app, on the rendered page, as on the spec board today:
a person selects text and inserts, changes, or deletes it,
and Jam places the anchor, writes the slot, and computes its hash.
Sessions edit the same request through tools.
The spec board's features move into the app's Books view:
the change marks, slots, stale slots and re-anchoring, new and removed pages,
`after` for overlapping requests, and Check.

**Check** runs in Jam's server, in Go:
the request findings of `metafore-requests.md` and the map findings of `metafore-map.md`,
plus the links a request's text makes to pages that don't exist.
Vale and the docs audit run in the repository's gate on the generated copy,
and a session can run them on a request through the export (see below).

**Lifecycle.**

1. A person or a session creates a request on a parent unit: `draft`.
2. Its author proposes it: `proposed`. Jam asks the project's reviewer for a review in the request's conversation.
3. A person with the right to approve presses **Approve** on the rendered request: `approved`.
   Approving replaces merging a request pull request.
   Jam refuses approval while Check reports an `error` for the request.
4. The request is planned into build units under its parent, as today.
5. When a build unit starts, the request is `building`.
   One build pull request applies it, with the code:
   in a plan of several units, the wire-up unit's, as today.
   Jam knows it from the export's manifest in its diff (see [The generated copy](#4-the-generated-copy)).
6. When that pull request merges, Jam applies the request to its store: `applied`.
   The PR watcher already sees the merge on the unit.
   Jam compares the merged files with the result of applying the request to its current as-is text.
   If they differ, or the request isn't `ready`, Jam doesn't apply it:
   the request stays `building`, and Jam says why in the request's conversation.
   Git never overrides the store.

A book with no generated copy has no build pull request to wait for:
its request is applied when its parent unit is done, or at approval when it has no build.

A request a person drops is `removed`: Jam strips its anchors and keeps the as-is text.
The standing *Fixes* request applies and stays open, as today.

## 4. The generated copy

A project's settings name, for each book, the repository and path of its **generated copy**
(cove: `aethons-tools/cove`, `metafore/books/<book>/`).
The copy holds each page's as-is text without anchors,
the book's images and attachments, and a **manifest**:
for each file, its hash, the store revision it was exported from, and the request that exported it.
No person or session edits it by hand.
A generated copy is optional per book:
a project can keep books in Jam with no repository at all.

**Writing it.** The build pull request that applies a request carries the copy's change.
The build session calls `book_export(request)`;
Jam answers with the files the request changes, with it applied,
and the session commits them with the code.
So a page still changes in the same pull request as the code it describes.

**The gate.** `jam books verify`, run in the repository's gate, fails a pull request that changes the copy
other than as `book_export` wrote it: each file must match the manifest's hash.
It reads only the checkout, so the gate needs no access to Jam,
and any project's repository can run it.

**Two pull requests on one file.** Each export changes the file's line in the manifest,
so two open build pull requests that change one page conflict in git.
The second to merge must call `book_export` again on its rebased branch,
which exports from the store's current text, the first request applied.
That conflict is what keeps git and the store from parting.

**Who reads it.**

- Sessions working on code read the architecture book in their checkout, as today.
- Jam's release build ships the help book in the `jam` binary.
  Jam serves it at `/app/manual/` with the Jam app's own renderer, from the pages embedded in the binary,
  so every Jam installation has its manual, and no separate customer build is needed.
- The repository's gate runs Vale and the docs audit on it.

## 5. Sessions

Jam gives sessions tools, as it does for whiteboards:

| Tool | Does |
| --- | --- |
| `book_pages(project?, book?)` | The books and their page trees, with labels |
| `book_read(page, version?, requests?)` | A page's Markdown, as-is, in a version, or with requests applied |
| `request_create(unit, title, changelog)` | A new request on a parent unit, in `draft` |
| `request_read(id)` | The request: fields, slots, state, and Check's findings |
| `request_edit(id, ops)` | Places, changes, and drops anchors and slots; adds and removes pages. All or nothing, with Check's reason on refusal |
| `request_propose(id)` | Moves a request to `proposed` |
| `book_export(id)` | The generated copy's files for a request applied, for the build pull request |
| `map_read`, `map_edit` | The project's map |
| `book_import(dir)` | Imports a checkout's `metafore/`: books, open requests, and map. For moving in, and for re-importing until cove cuts over |

Jam never clones or pushes to a repository:
sessions carry files both ways, through `book_import` and `book_export`.
*Released* reads the release branch's commits through the project's existing `github` or `gitlab` connection.

The `protophor` skill's content becomes a session-context leaf for roles that write books.
`spec-board` goes: there's no board to run.

## 6. The status page

The status view's sources become Jam's own:
the map and each request's state come from the store, not from `map.json` and `requests.json`.
A ticket's request is found through its unit's parent, not through a request directory's name.
The team-site fetcher (`internal/metafore/site`) and its `cloudflare-access` connection retire.
The **Board** view stops framing a preview: it shows the Books view, in the same place,
and a point a person makes on it reaches the agent chats directly, with no `jam-point` message across a frame.

## 7. Project settings

Each project gets a **Books** section in its settings, editable in the console:
its books (name, label), each book's generated copy (repository, path), its release branch,
which book is the customer manual, and who may approve requests.
These replace `protophor.yml` and `book.yml`'s repository-level settings.

## 8. Moving in

1. **Import.** A session imports a project's `metafore/` from its checkout once, with `book_import`:
   books, open requests (anchors and `request.yml`), and `map.yml`.
   Cove's imports from `main`; protophor's architecture book folds into cove's architecture book,
   under `protophor/`.
2. **Cut over** per project: once imported, the repository's `metafore/books/` becomes the generated copy,
   and `metafore/requests/` and `metafore/map.yml` go.
3. **Retire:** the GitHub Pages sites (cove's team site and protophor's),
   `third_party/protophor/` and its pin, the `just manual*` and `just request` recipes,
   the specboard preview, the plugin in model specs, and the `aethons-tools/protophor` repository (archived).

## 9. Order of work

Each stage leaves today's behavior working.

1. **Records and read.** The store, `book_import`, the Books view (read-only), and the reading tools.
   The status page reads the map and requests from the store.
   Git stays the source: a session re-imports cove's `metafore/` after each merge to `main` that changes it.
2. **Requests in Jam, and the generated copy.** Check in Go, the editing tools and the app's editor,
   the lifecycle and approval, `book_export`, `jam books verify`, and apply on merge.
   They ship together, because once requests are written only in Jam,
   the generated copy is how a request reaches git.
   Cove cuts over at the end of this stage.
3. **Versions and the manual.** *Released* from the store, and the manual served from embedded pages.
4. **Retire** what [Moving in](#8-moving-in) lists.

The books change with each stage, as requests:
the architecture book's protophor pages, `OVERVIEW.md`, the status pages,
and the help book's pages on the spec board and requests.

## Decisions from the builder check

A builder read this design and asked six questions; these answers are the editor's calls, for the user to check:

1. **A merged copy that disagrees with the store** can't happen silently:
   the manifest makes two build pull requests on one file conflict in git, so the later one re-exports,
   and Jam refuses to apply a request whose merged files differ from its own result ([Requests](#3-requests)).
2. **A request with several build units** applies with the wire-up unit's pull request, as cove plans requests today,
   found by the export's manifest.
3. **Between stages**, git stays the source until requests and the generated copy ship together (stage 2).
4. **Anchors aren't revisions.** A revision is of the as-is text, made only on apply.
5. **Other projects** can keep books with or without a generated copy; `jam books verify` runs in any repository's gate.
6. **Repository access:** Jam never reads or writes a repository's files; sessions carry them with `book_import` and `book_export`.

## What's left to the builder

- The tables, and the API routes the app and tools use.
- How two people editing one slot at once combine their edits (the spec board uses Yjs today).
- How the app's editor places anchors from a selection on the rendered page
  (the spec board's `requests/edit.js` logic, which moves to Go or stays in the app).
- How screenshots from `just manual-shot` reach the store.
- How Jam finds the merge commits in the release branch for *Released*.
