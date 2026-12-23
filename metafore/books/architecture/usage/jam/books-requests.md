---
summary: "A request's format in Jam and Check: a request's fields (`title`, `changelog`, `standing`, `after`, `removes`, `slots`) and new files, the anchors in a page, the hash rule, conflicts and `after`, the findings and their levels, a request's Check state, and Check in Go (`anchors.Analyze`, `books.Check`), which Jam runs on every change to a project's books."
read_when: You are changing a request's format, the anchors, the hash, or Check in Jam (`internal/books/anchors`, `internal/books`), a finding is reported on a request or the map and you need what it means, or you need what makes a request `ready`.
owns: "a request's format (its fields, new files, and anchors), the hash rule, the rules for conflicts and `after`, the findings and their levels, a request's Check state, and Check in Go. Does NOT own a request's lifecycle or the editing tools (books-lifecycle.md), the records and the store (books.md), the map's format and findings (books-map.md), or a page's Markdown (protophor's markdown-books.md)."
prereqs: books.md for the records
tier: leaf
updated: 2026-12-21
---

# Requests and Check

A request is a change to a project's books that hasn't been applied:
its fields, its new files,
and anchors in the as-is pages that mark the text it changes.
Jam keeps requests in its store ([](books.md)),
and its lifecycle is in [](books-lifecycle.md).
The format is protophor's ([Requests](https://aethons-tools.github.io/protophor/architecture/next/metafore-requests.html)), unchanged,
and this page owns it from stage 2 of the design
(`docs/superpowers/specs/2026-12-21-protophor-in-jam-design.md`, §1),
because Jam's Go code reads and writes it.

## A request's fields

A request's id is its parent unit's tracker key, such as `COV-1000`,
or `fixes` for the standing _Fixes_ request.
An anchor's `req` is that id.

| Field | Value |
| - | - |
| `title` | Text; required. |
| `changelog` | Text, one line for the Changes pages; required. |
| `standing` | `true` for a request that applying empties but keeps, such as _Fixes_; `false` by default. |
| `after` | The ids of the requests this one is written against; empty by default. It can't name the request itself. |
| `removes` | Each page the request removes, by its path under `metafore/books/`, with the hash of the whole page. |
| `slots` | Each slot id with its `anchored` hash, its `text`, or both, as the anchor's kind needs ([Anchors](#anchors)). |
| `front` | The front-matter fields the request changes, by page ([Front matter](#front-matter)); empty by default. |

A slot id is a string, unique within the request.
A hash is `sha256:` and 64 lowercase hexadecimal digits.
A request's **new files** are pages, images, and attachments it adds,
each by its path under `metafore/books/`.
The fields read and write as `request.yml`,
so `book_import` and `request_read` carry them in that form.
`front` is Jam's own: protophor's format has no such field,
so a request that `book_import` reads never has one.

## Anchors

A page holds its as-is text and anchors.
Each anchor names its request (`req`) and a slot (`id`).

| Anchor | Form | Its slot has |
| - | - | - |
| `:::mf-change{req=… id=…}` … `:::` | container | `anchored` and `text`: the text replaces the enclosed blocks |
| `:mf-change[…]{req=… id=…}` | inline | `anchored` and `text`: the text replaces the enclosed text |
| `::mf-insert{req=… id=…}` | leaf | `text` only: it's inserted here, as blocks |
| `:mf-insert{req=… id=…}` | inline | `text` only: it's inserted here, in the line |
| `:::mf-delete{req=… id=…}` … `:::` | container | `anchored` only: the enclosed blocks go |

Jam finds anchors as the book build parses a page,
with remark-directive's rules, so text in code is never an anchor
(`anchors.FindAnchors`).
A slot's `text` is Markdown, parsed the same way,
so another request's anchors can sit in it ([After](#after)).
An `mf-` directive in a form the table doesn't list,
or without a `req` or an `id`, is a format error.

## The hash

A slot's `anchored` hash is over the text its anchor encloses, taken this way:


1. Take the source text between the anchor's opening and its closing.
2. Strip every other anchor in it: a change or delete keeps what it encloses, and an insert goes.
3. Collapse each run of whitespace to one space, and drop whitespace at the start and end.
4. Hash the result with SHA-256, as UTF-8.



A `removes` hash is over the whole page, front matter and all, taken the same way.
An insert has no hash.

## Front matter

A page's front matter is YAML, so no anchor can sit in it.
A request changes it with `front` instead:
for each page, by its path under `metafore/books/`,
the fields it changes, each with the parts a slot has:

| An entry has | It |
| - | - |
| `anchored` and `text` | Changes the field's value to `text`. |
| `text` only | Adds the field, after the page's other fields. |
| `anchored` only | Deletes the field. |

```yaml
front:
  architecture/protophor.md:
    summary:
      anchored: sha256:…
      text: "Protophor in cove: the books' build and requests in Jam."
```

`text` is the field's value as YAML, so a list, a quoted string, or a block scalar keeps its form.
`anchored` is the hash of the field's as-is value as YAML,
taken as [The hash](#the-hash) takes an anchor's text.
A page that the request adds has its front matter in its new file, and no `front` entry.
A `front` entry for a page the request removes,
or one that adds a field the page has, is a `bad-request`.

Two open requests that change one field of one page are in conflict with each other,
unless one has the other in its `after`:
then the later one's `anchored` is over the earlier one's `text`.
Jam's editing refuses such an entry until the writer adds the earlier request to `after`,
as it does for an anchor ([](books-lifecycle.md#editing-a-whole-page)).

## Conflicts

An anchor inside another request's anchor, in a page or in a slot's text,
puts its own request _in conflict_ with the outer one.
The outer request isn't held up.
Jam never applies a request in conflict, and the overlay leaves it out.
An anchor inside an anchor of its own request, or in its own request's slot text, is a format error.
Jam's editing never encloses another request's anchor:
it refuses such an edit until the writer adds that request to `after`,
and then writes the new text in that request's slot ([](books-lifecycle.md#editing-a-whole-page)).

## After

An edit to text an open request changes is written against that request's text:
its anchors sit in the earlier request's slot text, and its `after` names the earlier request.
A request is _after-blocked_ until each request in its `after` is applied,
or, for a standing request such as _Fixes_, has no slots:
applying a standing request empties it and keeps it open,
so it blocks only while it holds text.
Jam refuses to remove a request while another open request has it in `after`,
so a request in an `after` is never removed while it blocks.
A request with an anchor in another request's slot text, without that request in its `after`,
is `not-after`.
A request whose `after` leads back to itself is on an `after-cycle`.

## The findings

Check reports these.
Level `error` is what makes the format unreadable:
Jam refuses an edit that would make one, and refuses to approve a request with one.
Level `decision` is for the request's writer to settle:
Jam doesn't apply a request with one.

| Code | Level | Meaning |
| - | - | - |
| `bad-request` | error | A request's fields aren't valid. |
| `bad-anchor` | error | An `mf-` directive that isn't an anchor. |
| `no-request` | error | An anchor of a request Jam doesn't have, or one that is `applied` or `removed`. |
| `duplicate-slot` | error | Two anchors of one request with one slot id. |
| `unknown-slot` | error | An anchor whose `id` isn't one of its request's slots. |
| `self-nested` | error | An anchor inside an anchor of its own request, or in its own request's slot text. |
| `slot-mismatch` | error | A slot's fields don't fit its anchor's kind. |
| `conflict` | decision | The request is in conflict. |
| `stale` | decision | A slot's, `front` entry's, or removed page's text no longer matches its hash, or a removed page or a changed field is gone. |
| `unanchored` | decision | A slot with no anchor. |
| `not-after` | decision | See [After](#after). |
| `after-cycle` | decision | See [After](#after). |
| `dead-link` | decision | A link in the request's text or new pages to a page that isn't in the books with the request applied. |

Check also reports the map's findings ([](books-map.md#the-findings)).
After-blocked isn't a finding: it settles itself when the earlier request is applied.

## A request's Check state

Check gives each open request a state:
the requests it's in conflict with (`conflicts`), its stale slots, `front` entries, and pages (`stale`),
the open requests in its `after` (`blockedBy`), its slots with no anchor (`unanchored`),
the requests whose slot text holds its anchors outside its `after` (`notAfter`),
its links to no page (`deadLinks`), its count of format errors (`errors`),
and `ready`: all of them empty, and no errors.
`status.Request` holds it, as the status view reads it ([](status-view.md#the-json-files)).
The Check state is apart from the request's lifecycle state
([](books-lifecycle.md#the-states)): the app shows both.

## Check in Go

`anchors.Analyze(b anchors.Books)` (`internal/books/anchors/model.go`) works out the anchors,
the findings, and each request's Check state,
as protophor's `model.js` did, and checks the `front` entries, which `model.js` has no part in.
Its tests compare it with protophor's on the same trees (`golden_test.go`) until protophor retires.
`books.Check(set)` (`internal/books/check.go`) adds the map's findings and `dead-link`,
and returns `[]books.Finding` and the states by request id.

Jam runs Check on the project's whole set after every change to it:
an edit, a state change, an apply, a removal, or an import.
It stores the findings and the states with the set, in the same transaction,
so `request_read`, the books API, and the status page read them and never run Check.
A change that would add a finding at level `error` is refused, and changes nothing.


