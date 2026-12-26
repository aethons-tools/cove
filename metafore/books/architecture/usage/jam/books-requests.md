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
and marks in the pages that hold the text it removes and the text it adds.
Jam keeps requests in its store ([](books.md)),
and its lifecycle is in [](books-lifecycle.md).
The format began as protophor's ([Requests](https://aethons-tools.github.io/protophor/architecture/next/metafore-requests.html)),
and this page owns it from stage 2 of the design
(`docs/superpowers/specs/2026-12-21-protophor-in-jam-design.md`, §1),
because Jam's Go code reads and writes it.
Jam is the only writer of a project's books, so a mark holds all of its change, old text and new:
a request has no slots and no hashes ([Marks](#marks)).
`book_import` reads protophor's format and converts it ([From protophor's format](#from-protophors-format)).

## A request's fields

A request's id is its parent unit's tracker key, such as `COV-1000`,
or `fixes` for the standing _Fixes_ request.
A mark's `req` is that id.

| Field | Value |
| - | - |
| `title` | Text; required. |
| `changelog` | Text, one line for the Changes pages; required. |
| `standing` | `true` for a request that applying empties but keeps, such as _Fixes_; `false` by default. |
| `after` | The ids of the requests this one is written against; empty by default. It can't name the request itself. |
| `removes` | Each page the request removes, by its path under `metafore/books/`, with the id of the page's revision it was written against. |
| `front` | The front-matter fields the request changes, by page ([Front matter](#front-matter)); empty by default. |

A request's **new files** are pages, images, and attachments it adds,
each by its path under `metafore/books/`.
The fields read and write as `request.yml`,
so `request_read` carries them in that form.
The text a request changes isn't in its fields: it's in its marks.

## Marks

A page in Jam's store holds its as-is text and the marks of the open requests.
A mark names its request (`req`), and holds text:

| Mark | Form | Holds |
| - | - | - |
| `:::mf-del{req=…}` … `:::` | container | Blocks of the as-is text that the request removes |
| `:::mf-ins{req=…}` … `:::` | container | Blocks that the request adds |
| `:mf-del[…]{req=…}` | inline | As-is text in a line that the request removes |
| `:mf-ins[…]{req=…}` | inline | Text that the request adds in a line |

A change is an `mf-del` followed at once by an `mf-ins` of the same request:

```markdown
:::mf-del{req=COV-1000}

Jam polls the tracker every 10 minutes.

:::

:::mf-ins{req=COV-1000}

Jam reads the tracker when a webhook arrives,
and polls it every 10 minutes as a backstop.

:::

The poll reads :mf-del[every open]{req=COV-1000}:mf-ins[each assigned]{req=COV-1000} issue.
```

The page as-is drops each `mf-ins` with what it holds, and keeps what each `mf-del` holds.
The page with a request applied keeps what its `mf-ins` hold and drops its `mf-del`,
and reads the other requests' marks as-is.
Text that holds a blank line is blocks, so it takes a container mark.

Jam finds marks as the book build parses a page,
with remark-directive's rules, so text in code is never a mark
(`anchors.FindMarks`).
An `mf-` directive in a form the table doesn't list,
one without a `req`, or a container whose fence another container takes,
is a format error.
A mark can hold another request's marks ([Conflicts](#conflicts), [After](#after)),
but not its own request's.

**Stale.** The text a mark removes is in the mark,
so a mark's own text can't change behind it.
Jam keeps the rest of a request's ground in step as it writes:
when it changes the as-is text of a page that a request `removes`,
or a front-matter field that a request's `front` entry changes,
that request is `stale` until its writer settles it.

## Front matter

A page's front matter is YAML, so no mark can sit in it.
A request changes it with `front` instead:
for each page, by its path under `metafore/books/`,
the fields it changes, each with the field's as-is value it was written against (`was`), its new value (`text`), or both:

| An entry has | It |
| - | - |
| `was` and `text` | Changes the field's value to `text`. |
| `text` only | Adds the field, after the page's other fields. |
| `was` only | Deletes the field. |

```yaml
front:
  architecture/protophor.md:
    summary:
      was: "Protophor in cove: the book build, the spec board, and requests in git."
      text: "Protophor in cove: the books' build and requests in Jam."
```

`was` and `text` are the field's value as YAML, so a list, a quoted string, or a block scalar keeps its form.
An entry whose `was` isn't the field's as-is value, or whose field is gone, is `stale`.
A page that the request adds has its front matter in its new file, and no `front` entry.
A `front` entry for a page the request removes,
or one that adds a field the page has, is a `bad-request`.

Two open requests that change one field of one page are in conflict with each other,
unless one has the other in its `after`:
then the later one's `was` is the earlier one's `text`.
Jam's editing refuses such an entry until the writer adds the earlier request to `after`,
as it does for a mark ([](books-lifecycle.md#editing-a-whole-page)).

## Conflicts

A mark inside another request's `mf-del` puts its own request _in conflict_ with the outer one:
it changes text that the outer request removes.
The outer request isn't held up.
Jam never applies a request in conflict, and the overlay leaves it out.
Jam's editing never writes a mark inside another request's `mf-del`, or around another request's mark:
it refuses such an edit ([](books-lifecycle.md#editing-a-whole-page)).

## After

An edit to text that an open request adds is written against that request's text:
its marks sit inside the earlier request's `mf-ins`, and its `after` names the earlier request.
A request is _after-blocked_ until each request in its `after` is applied,
or, for a standing request such as _Fixes_, has no marks:
applying a standing request empties it and keeps it open,
so it blocks only while it holds text.
Jam refuses to remove a request while another open request has it in `after`,
so a request in an `after` is never removed while it blocks.
A request with a mark inside another request's `mf-ins`, without that request in its `after`,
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
| `bad-mark` | error | An `mf-` directive that isn't a mark ([Marks](#marks)). |
| `no-request` | error | A mark of a request Jam doesn't have, or one that is `applied` or `removed`. |
| `self-nested` | error | A mark inside a mark of its own request. |
| `conflict` | decision | The request is in conflict. |
| `stale` | decision | A page the request removes, or a field its `front` changes, has changed or is gone since the request was written. |
| `not-after` | decision | See [After](#after). |
| `after-cycle` | decision | See [After](#after). |
| `dead-link` | decision | A link in the request's text or new pages to a page that isn't in the books with the request applied. A new page is one that the book's catalog counts: as in protophor, a link in a new nav file (a `nav.md`, or the file a `book.yml`'s `nav` names) or in a new file in an `exclude` folder isn't checked. |

Check also reports the map's findings ([](books-map.md#the-findings)).
After-blocked isn't a finding: it settles itself when the earlier request is applied.

## A request's Check state

Check gives each open request a state:
the requests it's in conflict with (`conflicts`), its stale pages and `front` entries (`stale`),
the open requests in its `after` (`blockedBy`),
the requests whose `mf-ins` hold its marks outside its `after` (`notAfter`),
its links to no page (`deadLinks`), its count of format errors (`errors`),
and `ready`: all of them empty, and no errors.
A `stale` entry names a `page`, and a `field` for a `front` entry.
`status.Request` holds it, as the status view reads it ([](status-view.md#the-json-files)).
The Check state is apart from the request's lifecycle state
([](books-lifecycle.md#the-states)): the app shows both.

## Check in Go

`anchors.Analyze(b anchors.Books)` (`internal/books/anchors/model.go`) works out the marks,
the findings, and each request's Check state.
`books.Check(set)` (`internal/books/check.go`) adds the map's findings and `dead-link`,
and returns `[]books.Finding` and the states by request id.

Jam runs Check on the project's whole set after every change to it:
an edit, a state change, an apply, a removal, or an import.
It stores the findings and the states with the set, in the same transaction,
so `request_read`, the books API, and the status page read them and never run Check.
A change that would add a finding at level `error` is refused, and changes nothing.

## From protophor's format

Protophor's format keeps a request's new text in slots in `request.yml`,
tied by a hash to anchors in the page (`mf-change`, `mf-insert`, `mf-delete`).
Jam converts it, mark by mark (`anchors.Convert`):

| Protophor's anchor | Becomes |
| - | - |
| `mf-change` (container or inline) | An `mf-del` of the text it encloses, then an `mf-ins` of its slot's text, in the same form |
| `mf-insert` (leaf or inline) | An `mf-ins` of its slot's text: a container for a leaf, inline for inline |
| `mf-delete` | An `mf-del` of the blocks it encloses |

Another request's anchors in a slot's text become marks inside the new `mf-ins`.
A `removes` entry's page hash becomes the id of the page's revision at the conversion.

`book_import` converts the requests it reads.
Jam converted the requests in its store once, when it started on this format:
a slot that was `stale` then converted with the text its anchor enclosed,
and Jam said so in the request's conversation, for its writer to check.
