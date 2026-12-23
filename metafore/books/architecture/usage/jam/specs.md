---
summary: "A work item's spec: what a spec is (a work item's changes to the books), the one record it makes with its work item, the spec's own states and the approval gate it puts on the item, what approving a spec approves (all the work to complete it), child items and building, applying from the copy's manifest, the spec tools (`spec_read`, `spec_edit`, `spec_propose`, `spec_remove`), and how each request becomes its parent unit's spec."
read_when: You are changing how a work item carries its changes to the books, the approval gate, which items the Requisitioner holds for an unapproved spec, the spec tools, or moving requests onto their units; or you wonder how a spec relates to a request, a unit, and a pull request.
owns: "a work item's spec, the spec's states and the approval gate, what an approval covers, how a spec builds through an item and its children, the spec tools and their routes, and the move from requests to specs. Does NOT own the spec's format and Check (books-requests.md), editing and applying text (books-lifecycle.md), the generated copy (books-copy.md), a unit's events and status (work-unit-stream.md), or how Jam's own operations write them (work-units.md)."
prereqs: work-unit-stream.md for a unit's status; books-requests.md for the format
tier: leaf
updated: 2026-12-23
---

# A work item's spec

A **spec** is a work item's change to the project's books:
the text it removes and adds ([Marks](books-requests.md#marks)),
the pages and files it adds or removes, and the front-matter fields it changes.
A work item with a spec says what will change and does the work to change it,
in one record:
the work item is a unit of work ([](work-unit-stream.md)),
and its spec is that unit's field `spec`.
A spec was called a _request_, a record of its own on a parent unit;
each request becomes its parent unit's spec ([Moving requests to specs](#moving-requests-to-specs)).
The format of a spec's marks and fields, and Check, are a request's ([](books-requests.md)).

So the chain is **work item, spec, pull requests**:

* A work item with no spec changes code only.
* A work item with a spec waits for the spec's approval before its work starts.
* Its pull requests build the work, and the one that exports the spec applies it ([Building and applying](#building-and-applying)).
* An idea is a work item in the backlog with no spec yet:
  the editor writes the spec on the same item.

## The spec's states

A spec has its own state, apart from its item's `status`:

| Spec state | Means | Moves to it |
| - | - | - |
| `draft` | Being written | The first `spec_edit` on the item, or **New spec** in the app |
| `proposed` | Ready for review and approval | `spec_propose`, or **Propose**; or an edit to an `approved` spec |
| `approved` | Agreed, not yet built | **Approve** |
| `building` | An `approved` spec whose item, or one of its children, is in progress | Jam, when the first such item starts |
| `applied` | Its text is the as-is text | Jam, when its export lands ([Building and applying](#building-and-applying)), or **Apply** |
| `removed` | Dropped: its marks are taken out | `spec_remove`, or **Remove** |

Who may write, propose, approve, apply, and remove a spec is the project's `books` settings,
as for a request ([](books-lifecycle.md#who-may-do-what)).
The spec's conversation is its item's work log.

## The approval gate

An item whose spec is `draft` or `proposed` can't start:
the Requisitioner doesn't dispatch it, or any item under it,
and the status view shows each waiting with `spec: not approved` ([](status-view.md)).
Approving the spec approves all the work needed to complete it:
the item and every child item under it, those planned already and those planned later.
Adding a child to an item with an `approved` or `building` spec needs no new approval.
An edit to an `approved` spec returns it to `proposed`, which holds again each item under it that hasn't started;
the items already in progress go on.
A `building` spec takes no edit.

## Child items

An item splits into child items when one pull request isn't enough.
A child item has no spec of its own: its parent's spec covers it.
A child with a change of its own to the books is an item of its own, with its own spec, not a child.

## Building and applying

A spec is `building` once its item, or one of the item's children, is in progress.
Any pull request in that work may export the spec (`book_export(dir, item)`, [](books-copy.md#the-export)).
Jam applies the spec when the export lands on the default branch,
whoever opened the pull request, as it applies a request ([](books-lifecycle.md#applying)).
No item has to report that pull request,
so a spec needs no item made only to build it.
An item with a spec is done when its spec is `applied` and its own work is done.

## The spec tools

A session edits a spec with these tools, each a route under `/squawks/books/specs/`;
`books-lifecycle.md` gives each op ([](books-lifecycle.md#editing-a-request)):

| Tool | Does |
| - | - |
| `spec_read(item)` | The item's spec: its fields, its state, its version, its Check state, and its findings |
| `spec_edit(item, version, ops)` | Applies `ops` to the item's spec, all or none; the first edit on an item with no spec makes a `draft` one |
| `spec_propose(item)` | `draft` to `proposed` |
| `spec_remove(item)` | Removes a `draft` spec its author made |

`item` is the item's tracker key or its `wrk_` id.
`book_read(page, specs?)` and `book_export(dir, item)` take items for the specs they apply.
The `request_*` tools stay as other names for these until the next release, and `request_create` makes the item's spec.

## Moving requests to specs

A request's id is its parent unit's key, so each request maps to one unit.
Jam moves each request in its store to its parent unit's `spec` once, at upgrade:
its fields, its marks, its state, its version, and its Check state.
A unit made only to build a request keeps its history, and nothing new is made like it.
