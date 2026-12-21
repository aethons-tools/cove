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
| --- | --- | --- |
| `draft` | Being written | `request_create`, or **New request** in the app |
| `proposed` | Ready for review and approval | `request_propose`, or **Propose**; or an edit to an `approved` request |
| `approved` | Agreed, not yet built | **Approve** |
| `building` | An `approved` request, a unit under whose parent is in progress | Jam, when the first such unit starts ([work-unit-stream](work-unit-stream.md#the-state)) |
| `applied` | Its text is the as-is text | Jam, on its build pull request's merge, or its parent unit's done ([Applying](#applying)); or **Apply** |
| `removed` | Dropped: its anchors are stripped | `request_remove`, or **Remove** |

`applied` and `removed` are final, and Jam keeps the request's record for its history.
A request is *open* in every other state.
Jam refuses a move the table doesn't list (409).
Only an `approved` request moves to `building`:
the Requisitioner doesn't dispatch a unit under the parent of a `draft` or `proposed` request,
and the status view shows the unit waiting, with `request: not approved` ([](status-view.md)).
`book_export` refuses a request that isn't `approved` or `building` ([](books-copy.md#the-export)).
The standing *Fixes* request applies and stays open, in `approved`, with no slots.

## Who may do what

A project's `books` settings name who may write and approve:

```yaml
books:
  importers: [editor]      # roles whose sessions may import (books.md)
  writers: [editor]        # roles whose sessions may create, edit, propose, and remove requests, and edit the map
  reviewer: reviewer       # the role Jam asks for a review when a request is proposed
  approvers: [you]         # the people who may approve, apply, and remove a request
```

Each field is editable in the console, in the project's **Books** section ([projects](projects.md)).
Every member of the project may create, edit, and propose a request in the app;
a session may only if its role is in `writers`.
Only a person in `approvers` approves, applies with **Apply**, or removes a request that isn't a `draft`;
a request's author may remove their own `draft`.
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
| --- | --- |
| `request_create(unit, title, changelog)` | A new request in `draft`, on the parent unit `unit` (its tracker key or `wrk_` id), with the unit's key as its id. Refused when the unit has a request or isn't the project's. |
| `request_edit(id, version, ops)` | Applies `ops` in order: all of them, or none. |
| `request_propose(id)` | `draft` to `proposed`. |
| `request_remove(id)` | Removes it: strips its anchors and keeps the as-is text. Refused when another open request has it in `after`. |

`request_read(id)` ([](books.md#the-reading-tools)) answers its fields, its state, its version,
its Check state, and its findings.

**The version.** Each request has a `version`, from 1, which every edit raises.
An edit names the version it was written against,
and Jam refuses it when the request has moved on (409, with the version now):
the writer reads the request again and redoes the edit.
Two people editing one request never merge their edits.

**The ops.** Jam places the anchors and computes their hashes, never the writer:

| Op | Does |
| --- | --- |
| `{op: page, page, text}` | Takes `text` as the whole page with the request applied, and writes the request's slots from the differences ([Editing a whole page](#editing-a-whole-page)) |
| `{op: change, page, find, text}` | Changes the text `find`, which must occur once in the page's text, to `text` |
| `{op: insert, page, find, before?, text}` | Inserts `text` after `find`, or before it |
| `{op: delete, page, find}` | Deletes the blocks `find` touches |
| `{op: slot, slot, text}` | Rewrites a slot's text |
| `{op: drop, slot}` | Drops a slot and its anchor |
| `{op: reanchor, slot}` | Takes the text a stale slot's anchor encloses now as its `anchored` |
| `{op: add-page, path, text}`, `{op: remove-page, path}` | Adds a new file, or removes a page, by its path under `metafore/books/` |
| `{op: fields, title?, changelog?}` | Changes the request's title or changelog |

A `find` that's inside another open request's slot text, or an `in: {request, slot}`, edits that slot's text instead,
and adds the other request to this one's `after`.
Jam refuses an edit that makes a format error, or a span it can't anchor:
in front matter, a table, or code; across part of an anchor; or around another request's anchor.
The refusal (422) names the op and the reason.

### Editing a whole page

The Jam app's editor edits the page as it looks,
and sends the result as one `page` op ([](books-view.md#editing)).
Jam compares `text` with the page as `book_read` gives it with the request applied, block by block:

1. It splits both into top-level blocks as the book build parses them.
2. It matches the blocks in order on their hashes, taken as an anchor's hash is ([The hash](books-requests.md#the-hash)),
   so text whose lines were only broken anew matches.
3. Each run of blocks that don't match becomes a slot:
   a container change for changed blocks, a leaf insert for new ones, and a delete for blocks that went.
   A run in one of the request's own slots rewrites that slot's text,
   and a run in another open request's slot writes into that slot's text, with that request in `after`.

A difference in front matter, or in a block the editor locks, is refused.
Two runs next to each other become one slot.

An edit to a `proposed` request keeps it `proposed`.
An edit to an `approved` request returns it to `proposed`, so what was approved is what is built,
except `reanchor`, which leaves the text alone.
A `building` request takes only `reanchor`.

The Jam app writes through `POST /app/user/api/projects/{project}/books/requests` (create),
and `…/books/requests/{id}/edit`, `…/propose`, `…/approve`, `…/apply`, and `…/remove`,
for a member, with the rights in [Who may do what](#who-may-do-what).

## Applying

Jam applies a request to its store when it is built:

- **With a generated copy.** When a pull request merges that changes a book's generated copy,
  the PR watcher ([pr-watcher](pr-watcher.md)) gives Jam its merge commit.
  Jam reads that copy's manifest at the merge commit, through the project's `github` or `gitlab` connection,
  and takes each request it names ([](books-copy.md#the-manifest)).
  It applies the request when the request is `building` and Check gives it `ready`,
  and each file's hash in the manifest is the hash of that file with the request applied to the store's text now.
- **With no generated copy.** When every book the request changes has no copy,
  Jam applies it when its parent unit is done,
  or when an approver presses **Apply** on an `approved` request.

Otherwise Jam doesn't apply it:
the request stays as it is, and Jam says why in its conversation.
Git never overrides the store: an approver fixes the request, or the copy is exported again.

Applying puts each slot's text in place, deletes what `mf-delete` encloses,
adds the new files, removes the listed pages, and strips the request's anchors,
in one transaction.
Each file whose as-is text or bytes change gets a revision,
recorded with the request's id and the merge commit, or none for **Apply**.
Then Jam runs Check, so requests written `after` it stop being after-blocked,
and sends a `books` signal.
