---
summary: "metafore's map, metafore/map.yml: its format (districts, their place and size, the pages and teams each covers, and the links), page labels in the tickets' page: form, the glob rule, the checks on it (bad-map, map-empty-district, map-uncovered-page), manual/bookbuild/metafore/map.js's API, and the two files the team site publishes from it and the requests, map.json and requests.json."
read_when: You are drawing or changing metafore/map.yml, a check reports bad-map, map-empty-district or map-uncovered-page, you are calling readMap or pageLabel, or you are reading or changing map.json, requests.json or a catalog.json page's label.
owns: the map's format (metafore/map.yml), page labels, the glob rule, the map's findings, manual/bookbuild/metafore/map.js's API, and the shape of map.json and requests.json. Does NOT own how the status view draws the map or places tickets (the status view design, docs/superpowers/specs/2026-12-11-metafore-status-view-design.md), the request states in requests.json (metafore-requests.md), or the rest of the site (book-build.md).
prereqs: metafore-requests.md; the status view design's §1, docs/superpowers/specs/2026-12-11-metafore-status-view-design.md
tier: leaf
updated: 2026-12-11
---
# The map

The map is the picture of a project in Jam's status view:
districts on an isometric grid, each covering some of the books' pages,
with lines between them.
It lives at `metafore/map.yml`, next to `books/` and `requests/`.
The status view design (`docs/superpowers/specs/2026-12-11-metafore-status-view-design.md`, §1)
says why the map exists and how the view places tickets on it.
Jam's own map is cove's `metafore/map.yml`.

## The format

```yaml
title: Jam
districts:
  - id: intercom
    name: Intercom & sessions
    at: [0, 0]          # grid position of the back corner
    size: [4, 3]        # width and depth, in grid units
    height: 1.2         # default 1
    pages:              # page labels this district covers; globs allowed
      - arch/usage/jam/session-*
      - ROOT/concepts/intercom
  - id: process
    name: Process (jam-config)
    outside: true       # drawn grey and low: a system Jam talks to (default false)
    teams: [AET]        # tickets from these tracker teams or repositories land here
    at: [-4.6, 7]
    size: [3.4, 4]
links:                  # lines between districts, by id
  - [process, intercom]
```

`title`, and each district's `id`, `name`, `at` and `size`, are required.
`teams` and `pages` default to empty lists.
The id `_unplaced` is the view's own lot for tickets on no district, so a district can't take it.

## Page labels

A page's label is its name in a ticket's `page:` label,
so a district's `pages` match a ticket's labels without translation.
It is the page's catalog id ([](book-build.md), "The catalog"):
the front matter's `id`, or else the page's path without `.md`.
The architecture book's labels take `arch/` in front, such as `arch/usage/jam/projects`.
The help book's labels are the ids as they are,
such as `ROOT/concepts/spec-board`, or `projects/agent-context` for a page with no `id`.

A page belongs to the first district whose `pages` match it,
so list the narrower districts first.

## Globs

A district's `pages` match as Go's `path.Match` does,
because Jam places tickets with it:
`*` matches any run of characters but `/`, `?` one character but `/`,
and `[…]` (or `[^…]`) a class.
So `arch/usage/jam/*` matches `arch/usage/jam/projects` but not `arch/usage/jam-hub/gcp`.

## The findings

Check (`just request check`, [](metafore-requests.md)) reports these on the map, in `metafore/map.yml` unless the table says otherwise.
A repository with no `map.yml` has none.

| Code | Level | Meaning |
|---|---|---|
| `bad-map` | error | `map.yml` isn't valid YAML, a field is missing or of the wrong type, two districts share an id, or a link names no district. It fails the gate and the team site's build. |
| `map-empty-district` | info | A district whose `pages` match no page in the books. An `outside` district usually has none. |
| `map-uncovered-page` | info | A page, at its file, that no district covers. |

## The module: metafore/map.js

`manual/bookbuild/metafore/map.js` exports:

* `readMap(root)` returns `{map, problems, lines}` for the repository at `root`.
`map` is the map with its defaults filled in, or `null` when there is no `map.yml` or it has an error;
`problems` are the `bad-map` findings, `{level, code, line, message}`;
`lines` is each district's line in `map.yml`.
* `pageLabel(book, id)` returns a page's label from its book's name and its catalog id.
* `matches(glob, label)` says whether a label matches a glob.

## map.json and requests.json

The team site's build writes both at the site's root, next to `catalog.json`,
from the working tree of the repository at `--root`.
The customer site gets neither.
Jam reads them through Cloudflare Access with a service token, for the status view.

* **`map.json`** is `readMap`'s map, as JSON.
With no `map.yml`, the site has no `map.json`; with a `bad-map`, the build fails.

  ```json
  {"title":"Jam",
   "districts":[{"id":"intercom","name":"Intercom & sessions","at":[0,0],"size":[4,3],"height":1.2,
                 "outside":false,"teams":[],"pages":["arch/usage/jam/session-*"]}],
   "links":[["linear","dispatch"]]}
  ```

* **`requests.json`** holds each open request's state, keyed by its id:
`requests/model.js`'s state, unchanged ([](metafore-requests.md), "The module").

  ```json
  {"requests":{"COV-586":{"ready":false,"conflicts":[],"stale":[{"slot":"2","anchored":"sha256:…","actual":"sha256:…"}],
                           "blockedBy":["COV-555"],"unanchored":[],"notAfter":[],"errors":0}}}
  ```

Both builds give each page in `catalog.json` its `label`.
