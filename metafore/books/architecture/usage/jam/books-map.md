---
summary: "A project's map in Jam: its format (districts, their place and size, the pages and teams each covers, and the links), page labels, the glob rule, the map's findings (`bad-map`, `bad-label`, `map-empty-district`, `map-uncovered-page`), and how a session reads and changes it (`map_read`, `map_edit`)."
read_when: You are drawing or changing a project's map, Check reports `bad-map`, `bad-label`, `map-empty-district`, or `map-uncovered-page`, you are changing `books.ParseMap` or the map tools, or you need how a page's label matches a district.
owns: "the map's format, page labels, the glob rule, the map's findings, and `map_edit`. Does NOT own how the status view draws the map or places tickets on it (status-view.md), the map's JSON shape (status-view.md), or the records (books.md)."
prereqs: books.md for the records
tier: leaf
updated: 2026-12-21
---

# The map

The map is the picture of a project in Jam's status view:
districts on a grid, drawn as a white model, each covering some of the books' pages,
with lines between them.
A project has at most one map, a record in Jam's store ([](books.md)).
The status view design (`docs/superpowers/specs/2026-12-11-metafore-status-view-design.md`, §1)
says why the map exists, and [](status-view.md) how the view places tickets on it.
The format is protophor's ([The map](https://aethons-tools.github.io/protophor/architecture/next/metafore-map.html)), unchanged,
and this page owns it from stage 2 of the design
(`docs/superpowers/specs/2026-12-21-protophor-in-jam-design.md`).

## The format

The map is YAML:

```yaml
title: Jam
districts:
  - id: intercom
    name: Intercom & sessions
    at: [0, 0]          # grid position of the back corner
    size: [4, 3]        # width and depth, in grid units
    height: 1.2         # default 1; the status map draws districts flat
    pages:              # page labels this district covers; globs allowed
      - arch/usage/jam/session-*
      - ROOT/concepts/intercom
  - id: process
    name: Process (jam-config)
    outside: true       # drawn grey: a system Jam talks to (default false)
    teams: [AET]        # tickets from these tracker teams or repositories land here
    at: [-4.6, 7]
    size: [3.4, 4]
links:                  # lines between districts, by id
  - [process, intercom]
```

`title`, and each district's `id`, `name`, `at`, and `size`, are required.
`teams` and `pages` default to empty lists.
The id `_unplaced` is the view's own lot for tickets on no district, so a district can't take it.
Jam keeps the map's YAML as it was written, comments and all,
and `books.ParseMap` parses it into `status.Map`.

## Page labels

A page's label is its name in a ticket's `page:` label,
so a district's `pages` match a ticket's labels without translation.
It is the book's `label` followed by the page's id:
the front matter's `id`, or else the page's path without `.md` ([](books.md#the-records)).
A `label` ends in `/`, such as `arch/`,
and has no space and none of `*`, `?`, `[`, or `\`, so a glob never reads it as a pattern
(`label` in `internal/books/check.go`).
Cove's architecture book's labels are such as `arch/usage/jam/projects`,
and its help book's, which has no `label`, such as `ROOT/concepts/books`.

A page belongs to the first district whose `pages` match it,
so list the narrower districts first.

## Globs

A district's `pages` match as Go's `path.Match` does:
`*` matches any run of characters but `/`, `?` one character but `/`,
and `[…]` (or `[^…]`) a class.
So `arch/usage/jam/*` matches `arch/usage/jam/projects` but not `arch/usage/jam-hub/gcp`.

## The findings

Check ([](books-requests.md#check-in-go)) reports these on the map.
A project with no map has none of them but `bad-label`.

| Code | Level | Meaning |
| - | - | - |
| `bad-map` | error | The map isn't valid YAML, a field is missing or of the wrong type, two districts share an id, or a link names no district. |
| `bad-label` | error | A book's `label` isn't one ([Page labels](#page-labels)). Its pages' labels go without it. |
| `map-empty-district` | info | A district whose `pages` match no page in the books. An `outside` district usually has none. |
| `map-uncovered-page` | info | A page that no district covers. |

## Reading and changing it

A session reads the map with `map_read()` ([](books.md#the-reading-tools)),
which answers `status.Map`, and its YAML as written.
It changes it with `map_edit`:

```text
map_edit(yaml, version)
```

`yaml` is the whole map, which replaces the project's.
`version` is the map's version as `map_read` gave it:
Jam refuses an edit on an older version (409);
the refusal's body has the map's version now (`Store.MapVersion`),
so a session reads the map again and redoes its change against that version.
When the project has no map, `map_read`'s 404 names the version that `map_edit` adds one at.
Jam refuses a map with a `bad-map` finding (422, with the findings),
and an edit from a session whose role isn't one of the project's `books.writers` (403).
An edit that stands raises the version, runs Check, and sends a `books` signal, so the status page redraws.
The tool posts to `POST /squawks/books/map` (`internal/jam/squawks_books_map.go`, `cmd/jam-studio-agent/mcp_books_map.go`).
The map isn't part of a request, and it has no revisions.
