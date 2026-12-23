---
id: ROOT/work/specs
conventions: [labels-are-in-sentence-case]
---

# Work item specs

A **work item spec** is the complete set of changes to the project's books that makes them describe the product as it will be **after** the work is complete. It includes:

* The text it adds, removes, or changes
* The pages and files it adds or removes
* The front-matter fields it changes

A work item with a spec says what will change and does the work to change it, in one record:
the work item is a unit of work and its spec is that unit's `spec` field.

So the chain is **work item → spec → pull requests**, and the spec is optional:

* A work item with no spec changes code only (bug fix, refactor, performance improvement).
* A work item with a spec waits for the spec's approval before its work starts.
* Its pull requests build the work, and the one that exports the spec applies it ([Building and applying](#building-and-applying)).
* An idea starts in the backlog as a work item with no spec. The spec is written during design or planning.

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
as for a request.
The spec's conversation is its item's work log.

## The approval gate

An item whose spec is `draft` or `proposed` can't start:
the Requisitioner doesn't dispatch it, or any item under it,
and the status view shows each waiting with `spec: not approved`.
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
Any pull request in that work may export the spec (`book_export(dir, item)`).
Jam applies the spec when the export lands on the default branch,
whoever opened the pull request, as it applies a request.
No item has to report that pull request,
so a spec needs no item made only to build it.
An item with a spec is done when its spec is `applied` and its own work is done.
