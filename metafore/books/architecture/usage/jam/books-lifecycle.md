---
summary: "A request's lifecycle in Jam: its states (`draft`, `proposed`, `approved`, `building`, `applied`, `removed`) and what moves it between them, who may write, propose, approve, apply, and remove (`books.writers`, `books.reviewer`, `books.approvers`), its conversation, the editing tools (`request_create`, `request_edit`, `request_propose`, `request_remove`) and their routes, the request's version, applying a request when its build pull request merges or its parent unit is done, and the revisions that applying makes."
read_when: You are changing how a request is created, edited, proposed, approved, applied, or removed in Jam, the editing tools or the books API's write routes, who may do which, a request didn't apply when its pull request merged and you need why, or you are adding an op to `request_edit`.
owns: "a request's lifecycle states and moves, the rights over them (the `books` settings `writers`, `reviewer`, and `approvers`), the request's conversation, the editing tools and the books API's write routes, the request's version, and applying a request to the store. Does NOT own a request's format or Check (books-requests.md), the generated copy, `book_export`, or `jam books verify` (books-copy.md), the records and the reading tools (books.md), or the editor in the Jam app (books-view.md)."
prereqs: books.md for the records; books-requests.md for the format and Check
tier: leaf
updated: 2026-12-21
---

# A request's lifecycle

People and sessions write a project's requests in Jam:
people in the Books view's editor ([](books-view.md#editing)), sessions through tools.
Jam checks each change ([](books-requests.md#check-in-go)),
asks for a review and an approval,
and applies the request to its store when the request is built.
The design is `docs/superpowers/specs/2026-12-21-protophor-in-jam-design.md`, §3.



## The states

| State | Means | Moves to it |
| - | - | - |
| `draft` | Being written | `request_create`, or **New request** in the app |
| `proposed` | Ready for review and approval | `request_propose`, or **Propose**; or an edit to an `approved` request |
| `approved` | Agreed, not yet built | **Approve** |
| `building` | An `approved` request, a unit under whose parent is in progress | Jam, when the first such unit starts ([work-unit-stream](work-unit-stream.md#the-state)) |
| `applied` | Its text is the as-is text | Jam, on its build pull request's merge, or its parent unit's done ([Applying](#applying)); or **Apply** |
| `removed` | Dropped: its anchors are stripped | `request_remove`, or **Remove** |

`applied` and `removed` are final, and Jam keeps the request's record for its history.
A request is _open_ in every other state.
Jam refuses a move the table doesn't list (409).
Only an `approved` request moves to `building`:
the Requisitioner doesn't dispatch a unit whose parent unit's request is `draft` or `proposed` ([requisitioner](requisitioner.md)),
and the status view shows the unit waiting, with `request: not approved` ([](status-view.md)).
A unit's state gains `parent`, its parent unit's id, which the tracker adapter reads with the unit's relations
([work-unit-stream](work-unit-stream.md#the-state), [tracker-adapters](tracker-adapters.md)); a unit with no parent has none.
`book_export` refuses a request that isn't `approved` or `building` ([](books-copy.md#the-export)).
The standing _Fixes_ request applies and stays open, in `approved`, with no slots.

## Who may do what

A project's `books` settings name who may write and approve:

```yaml
books:
  importers: [editor]      # roles whose sessions may import (books.md)
  writers: [editor]        # roles whose sessions may create, edit, and propose requests, remove their own drafts, and edit the map
  reviewer: reviewer       # the role Jam asks for a review when a request is proposed
  approvers: [you]         # the people who may approve, apply, and remove a request
```

Each field is editable in the console, in the project's **Books** section ([projects](projects.md)).
Every member of the project may create, edit, and propose a request in the app;
a session may only if its role is in `writers`.
Only a person in `approvers` approves, applies with **Apply**, or removes a request that isn't a `draft`;
a request's author, a person or a session, may remove their own `draft`.
A session never approves.
A refused move answers 403.

## The conversation

A request's conversation is its parent unit's work log, `work:<id>` ([work-unit-stream](work-unit-stream.md)),
which the tracker mirrors as comments.
Jam posts each move there, who made it, and why it refused to apply a request.
When a request is proposed, Jam calls the `reviewer` role's standing session into the conversation
and asks it for a review;
the reviewer's notes are messages there, and the approver reads them before approving.
With no `reviewer`, Jam asks no one.

## Editing a request

A session edits a request with these tools,
each a route under `/squawks/books/requests/`
(`internal/jam/squawks_books_requests.go`, `cmd/jam-studio-agent/mcp_books_requests.go`):

| Tool | Does |
| - | - |
| `request_create(unit, title, changelog)` | A new request in `draft`, on the parent unit `unit` (its tracker key or `wrk_` id), with the unit's key as its id. Refused when the unit has a request or isn't the project's. |
| `request_edit(id, version, ops)` | Applies `ops` in order: all of them, or none. |
| `request_propose(id)` | `draft` to `proposed`. |
| `request_remove(id)` | Removes a `draft` the session created: strips its anchors and keeps the as-is text. Refused when another open request has it in `after`. |

`request_read(id)` ([](books.md#the-reading-tools)) answers its fields, its state, its version,
its Check state, and its findings.

**The version.** Each request has a `version`, from 1, which every edit raises.
An edit names the version it was written against,
and Jam refuses it when the request has moved on (409, with the version now):
the writer reads the request again and redoes the edit.
Two people editing one request never merge their edits.
An approval names the version the approver read too, and must (400 without it):
Jam refuses it when the request has moved on (409), so what is approved is what they read.

**The ops.** Jam places the anchors and computes their hashes, never the writer:

| Op | Does |
| - | - |
| `{op: page, page, text}` | Takes `text` as the whole page with the request applied, and writes the request's slots from the differences ([Editing a whole page](#editing-a-whole-page)) |
| `{op: change, page, find, text}` | Changes the text `find`, which must occur once in the page's text, to `text` |
| `{op: insert, page, find, before?, text}` | Inserts `text` after `find`, or before it |
| `{op: delete, page, find}` | Deletes the blocks `find` touches |
| `{op: slot, slot, text}` | Rewrites a slot's text |
| `{op: drop, slot}` | Drops a slot and its anchor |
| `{op: reanchor, slot}` | Takes the text a stale slot's anchor encloses now as its `anchored` |
| `{op: add-page, path, text}`, `{op: remove-page, path}` | Adds a new page, or removes a page, by its path under `metafore/books/` |
| `{op: add-file, path, data}` | Adds an image or an attachment, its bytes in base64, by its path under `metafore/books/`; up to 10 MiB |
| `{op: fields, title?, changelog?, after?}` | Changes the request's title, changelog, or `after` |

`{op: front, page, field, text}` sets the front-matter field `field` of `page` to `text`, a YAML value,
or deletes the field when `text` is null or left out ([Front matter](books-requests.md#front-matter)).
Jam writes the `front` entry and its `anchored` hash.

With `in: {request, slot}`, a `change`, `insert`, or `delete` finds its text in that request's slot text and edits it there;
the request must be in this one's `after`.
A `find` inside another open request's anchor is refused, as in [Editing a whole page](#editing-a-whole-page).
Jam refuses an edit that makes a format error, or a span it can't anchor:
in front matter, which only a `front` op changes, a table, or code; across part of an anchor; or around another request's anchor.
The refusal (422) names the op and the reason.

### Editing a whole page

The Jam app's editor edits the page as it looks,
and sends the result as one `page` op ([](books-view.md#editing)).
The op's **base** is the page with the request applied, and the requests in its `after` before it,
as `book_read(page, [id])` gives it:
Jam works it out from its own records, so it knows which request's slot each block of the base came from.
Other open requests' anchors stay in the base as they are.
Jam compares `text` with the base, block by block:

1. It splits both into top-level blocks as the book build parses them.
2. It matches the blocks in order.
   A code block or a table matches only on its exact text;
   any other block matches on its hash, taken as an anchor's hash is ([The hash](books-requests.md#the-hash)),
   so a paragraph whose lines were only broken anew matches.
3. Each run of blocks that don't match becomes one slot:
   a leaf insert when the run only adds blocks, a delete when it only drops them,
   and a container change for any other run, which covers the base's blocks in the run.

Where the run's base blocks came from decides where the slot goes:

* **The as-is text.** The slot is the request's own, with its anchor in the page.
  A run that touches one of the request's own slots takes it in:
  the new slot covers that slot's blocks, and the old slot and its anchor go,
  so a run over an inline change becomes one container change.
* **A request in `after`.** The slot goes in that request's slot text, as [After](books-requests.md#after) writes it.
* **Another open request's anchor.** Jam refuses the op:
  the editor shows such a block locked, and the writer adds that request to `after` first
  (`{op: fields, after}`), which puts its text in the base.

A difference in front matter becomes the request's `front` entries, one for each field that differs, as a `front` op writes them.
A field that another open request's `front` changes is refused, as a block in its anchor is,
until the writer adds that request to `after`.

Jam refuses front matter that a `front` entry can't write:

* YAML that doesn't parse as a whole, such as `summary: a: b`.
* An opening `---` with no closing one, on a page that had front matter.
* Front matter that differs from the base's in more than its fields' values, a deleted field, or a new field after the others:
  a comment, the fields' order, or a new field anywhere but after the others.

Blank lines in front matter don't count, so an edit that only adds or drops one is accepted.

An edit to a `proposed` request keeps it `proposed`.
An edit to an `approved` request returns it to `proposed`, so what was approved is what is built,
except `reanchor`, which leaves the text alone.
A `building` request takes only `reanchor`.

The Jam app writes through `POST /app/user/api/projects/{project}/books/requests` (create),
and `…/books/requests/{id}/edit`, `…/propose`, `…/approve`, `…/apply`, and `…/remove`,
for a member, with the rights in [Who may do what](#who-may-do-what).

## Applying

Jam applies a request to its store when it is built:

* **With a generated copy.** Jam follows the copy's manifest on the repository's default branch.
  For each commit there that changes the copy's `.manifest`, oldest first,
  Jam reads the manifest at that commit, through the `repos:` entry's `github` connection,
  and takes each request it names ([](books-copy.md#the-manifest)),
    and each open request that `removes` a page whose manifest line the commit drops,
    since a removed page has no line to name it.
  It applies the request when the request is `approved` or `building` and Check gives it `ready`,
  and each file's hash in the manifest is the hash of that file with the request applied to the store's text now.
  So a build pull request applies its request whoever opened it,
  and whether or not a unit reported it.
* **With no generated copy.** When every book the request changes has no copy,
  Jam applies it when its parent unit is done,
  or when an approver presses **Apply** on an `approved` request.

Otherwise Jam doesn't apply it:
the request stays as it is, and Jam says why in its conversation, once for each commit:
the request isn't `approved` or `building`, Check doesn't give it `ready`, or the files whose hashes differ.
Git never overrides the store: an approver fixes the request, or the copy is exported again.
While the request is `approved` or `building`, Jam checks the commit again, so it applies once fixed:
the wait between checks doubles from 10 minutes up to 40,
or up to 5h20m while the check fails on a GitHub or store read.
Jam reads the first 3000 files a pull request changes, as GitHub lists no more, and logs a pull request with that many.

Jam lists the commits that change a copy's `.manifest` on the default branch
(`RepoFiles.ManifestCommits`, `internal/jam/books_apply_merge.go`)
at once on a `github` `push` signal for the repository's default branch
([signal-format](signal-format.md)) whose `sha` isn't the last commit Jam read for the copy,
and when the PR watcher gives Jam a merged pull request's merge commit
([pr-watcher](pr-watcher.md)): `pr.observed` gains `merge_commit`.
A push whose `sha` is the last commit read costs no GitHub call.
The merge sweep lists them too: every 10 minutes,
or every `runtime.dispatch.backstop-interval` while the connection's signals are healthy
([webhooks](requisitioner.md#webhooks-and-the-backstop-poll)).
The repository's webhook must send `push` events for the signal to arrive;
without them, the sweep still finds every commit.
It lists from the last commit it read for that copy,
which it keeps with the project's books, so a restart goes on from there.
When Jam first follows a copy, it starts from the latest commit that changes the manifest.
The connection's token needs Contents read on the repository, as for reading the manifest.

Applying puts each slot's text in place, sets and deletes the `front` fields, deletes what `mf-delete` encloses,
adds the new files, removes the listed pages, and strips the request's anchors,
in one transaction.
Each file whose as-is text or bytes change gets a revision,
recorded with the request's id and the merge commit, or none for **Apply**.
Then Jam runs Check, so requests written `after` it stop being after-blocked,
and sends a `books` signal.
