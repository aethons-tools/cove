---
summary: "The metafore status view's model: the tracker's board (`tracker.BoardLister`, `BoardIssue`, `BoardBlocker`, `BoardRole`), the five statuses and how `status.Classify` picks one, what a blocked ticket waits on (`status.WaitsOn`), how `status.Place` and `status.PlaceBlocker` put tickets and outside blockers on the map's districts, the `map.json` and `requests.json` files the team site publishes, the API types `StatusView` and `StatusTicket`, and the status API (`GET /app/user/api/projects/{project}/status`, `userui.StatusSource`) with its team-site fetcher (`internal/metafore/site`)."
read_when: You are implementing or changing a tracker's `ListBoard`, the status rules, placement on the map, the shape of `map.json` or `requests.json` as Jam reads them, the status API's types (`userui.StatusView` and its parts, `web/app/src/api/types.ts`), or the status API's handler and how it reads the team site.
owns: "the board types in `internal/tracker/board.go`, the `internal/metafore/status` package (statuses, `Classify`, `WaitsOn`, `Place`, `PlaceBlocker`, `Unplaced`), the JSON shapes of `map.json` and `requests.json` as Jam reads them, the `Status*` API types, the status API (`internal/jam/userui/status.go`), and the team-site fetcher (`internal/metafore/site`). Does NOT own the `requisitioner` block or a tracker's state map (requisitioner-config.md), or how the Requisitioner dispatches (requisitioner.md)."
prereqs: requisitioner.md for the trackers and their state map
tier: leaf
updated: 2026-12-12
---
# The status view

The status view shows a project's tickets by status as markers on a map of the project's metaphor.
Jam's server joins three sources per project:
the tracker's tickets (the board),
the map (`map.json`),
and Check's state for each open request (`requests.json`).
This page owns the model those sources feed:
the board types, the five statuses, and the placement on the map.
The design is `docs/superpowers/specs/2026-12-11-metafore-status-view-design.md`.

## The board

A tracker client that serves the view implements `tracker.BoardLister`:

```go
type BoardLister interface {
	ListBoard(ctx context.Context, doneSince time.Time) ([]BoardIssue, error)
}
```

`ListBoard` returns the team's open tickets, not only those with a `dispatch:` label,
plus the tickets done since `doneSince`.
It never returns a canceled ticket.

A `BoardIssue` carries the ticket's `Identifier`, `Title`, `URL`,
the tracker's state name (`State`), its `Role`, its tracker team key or repository (`Team`),
its `Labels`, `Updated`, `DoneAt` (zero unless done), and its `Blockers`.

`Role` is a `BoardRole`, read through the tracker's state map in the `requisitioner` block
([requisitioner-config](requisitioner-config.md)):
`ready`, `in-progress`, `in-review`, `needs-input`, `blocked`, or `done`.
Two roles come from the tracker itself, because the state map has none for them:

| Role | Linear | GitHub | GitLab |
| --- | --- | --- | --- |
| `done` | state type `completed` | closed, any reason but `not_planned` | closed |
| `canceled` | state type `canceled` | closed, reason `not_planned` | never |

An open ticket in none of the mapped states, such as the backlog in Linear, has the role `unmapped`.
On GitHub and GitLab, whose states are labels, `State` is the ticket's status label,
or `open` (GitLab: `opened`) when it has none, or `closed`.

A `BoardBlocker` is one ticket the issue waits on:
`Identifier`, `Title`, `URL`, `State`, `Team`, and `Satisfied`.
`Satisfied` follows the Requisitioner:
a completed Linear issue satisfies its dependents, and a canceled one still blocks;
a closed GitHub or GitLab issue satisfies them.
When the token can't read a blocker (another team, or a deleted issue),
its `State` is `unknown` and its `Team` is empty; the ticket still counts as blocked.
For Linear, `ListBoard` resolves blockers by id in a separate lookup, as dispatch does,
and the relation carries only the blocker's id,
so an unreadable Linear blocker's `Identifier` is its Linear issue id.
GitHub and GitLab blockers come from the `Blocked by #N` convention in the issue body,
so they name issues in the same repository only.

## Statuses

`status.Classify(issue, req)` gives one of five statuses.
A ticket takes the first that fits:

| Status | Value | Rule |
| --- | --- | --- |
| Done | `done` | role `done` (the board holds only those done since `doneSince`, 48 hours) |
| Blocked | `blocked` | not done, and blocked (below), whatever its role |
| In progress | `progress` | role `in-progress` or `in-review` |
| Ready | `ready` | role `ready` |
| Needs planning | `plan` | any other open ticket |

A ticket is *blocked* when any of these holds:

- One of its blockers isn't `Satisfied`.
- Its role is `needs-input` or `blocked`.
- Its request isn't `ready`. `req` is the ticket's entry in `requests.json`,
  or nil when the ticket has no request directory under `metafore/requests/`.
  A request that is `ready` doesn't block the ticket.

`status.WaitsOn(issue, req)` lists what a blocked ticket waits on, for people:

| Cause | Reason |
| --- | --- |
| An unsatisfied blocker | `COV-601 (In Review)`: its identifier and state |
| Role `needs-input` or `blocked` | `an answer from its owner` |
| A request in conflict | `request: conflict` |
| A stale request | `request: stale` |
| A request in `not-after` | `request: not-after` |
| A slot with no anchor | `request: unanchored slot` |
| A format error | `request: format error` |
| A request in its `after` still open | `request: after COV-555`, one per request |
| A request not ready for no listed finding | `request: not ready` |

## Placement on the map

`status.Place(m, issue)` gives the id of the district a ticket stands on:

1. A district whose `teams` names the ticket's `Team` (a ticket from another tracker team or repository).
2. Otherwise, the first of the ticket's `page:` labels that a district's `pages` glob matches
   (`path.Match`), taking the first such district in the map's order.
3. Otherwise `_unplaced` (`status.Unplaced`), the lot the view always draws, named *Not on any page*.

A ticket is never placed by its title.
Page labels have the tickets' form:
`arch/<path>` for the architecture book, and `<module>/<path>` (such as `ROOT/concepts/intercom`) for the help book.

`status.PlaceBlocker(m, ownTeam, blocker)` gives the district an outside blocker is drawn on:
the one whose `teams` names the blocker's `Team`.
`ownTeam` is the project's tracker team key or repository
(the `requisitioner` block's `team`, `repo`, or `project`).
It gives `""` when the blocker is the project's own, unreadable, or named by no district;
such a blocker isn't drawn on its own.
The blocked ticket stays on its own district either way.

## The JSON files

The book build publishes both files at the team site's root, next to `catalog.json`,
and never on the customer site.
Jam reads them with the Cloudflare Access service token that the project's `team-site` connection holds.
The `status` package decodes them as `status.Map` and `status.Requests`.

`map.json` is `metafore/map.yml` as JSON:

```json
{"title":"Jam",
 "districts":[{"id":"intercom","name":"Intercom & sessions","at":[0,0],"size":[4,3],"height":1.2,
               "outside":false,"teams":[],"pages":["arch/usage/jam/session-*"]}],
 "links":[["linear","dispatch"]]}
```

`at` is the grid position of the district's back corner, `size` its width and depth,
`outside` marks a system the project talks to,
and each pair in `links` is a line between two districts.

`requests.json` holds Check's state for each open request, keyed by request id,
as `analyze()` in `manual/bookbuild/requests/model.js` gives it:

```json
{"requests":{"COV-586":{"ready":false,"conflicts":[],"stale":[{"slot":"2","anchored":"sha256:…","actual":"sha256:…"}],
                         "blockedBy":["COV-555"],"unanchored":[],"notAfter":[],"errors":0}}}
```

A `stale` entry names a `slot` or a `page`; `errors` is a count.

## The API types

`internal/jam/userui/apitypes.go` holds the status API's answer, mirrored in `web/app/src/api/types.ts`:

| Type | Holds |
| --- | --- |
| `StatusView` | `project`; `docsSite`, the project's docs site for **Books**; `map`, absent when there is none, and `mapMissing`; `tickets`; `outside`, each blocker that `PlaceBlocker` puts on a district, once; and `fetched` |
| `StatusMap`, `StatusDistrict` | `map.json`, as in [The JSON files](#the-json-files) |
| `StatusTicket` | `identifier`, `title`, `url`, `state`; `status` (a `Classify` value); `district` (a `Place` value); `pages`; `labels`; `waitsOn` (`WaitsOn`); `blockers` |
| `StatusPage` | a `page:` label's `label`, `title`, and `url` on the team site; `url` is `""` when the site's `catalog.json` doesn't list the page |
| `StatusBlocker` | a `BoardBlocker`'s fields, plus `district` (a `PlaceBlocker` value) |

Every text from the tracker is shown escaped; the view offers no action on a blocker.

## The status API

`GET /app/user/api/projects/{project}/status` answers a `StatusView`
(`internal/jam/userui/status.go`).
`{project}` is the project's name; a viewer who isn't a member gets 404, as for an unknown project.
`userui.Deps.Status`, a `StatusSource`, gives the project's board:

```go
type StatusSource interface {
	Board(ctx context.Context, projectID string) (tracker.BoardLister, site.Site, string /*ownTeam*/, error)
}
```

It returns `userui.ErrNoBoard` for a project with no requisitioner (the API answers 404),
and a `*site.ConnectionError` when the team site's credential isn't demanded, can't be resolved, or has no `:`.
The handler asks `ListBoard` for the tickets done in the last 48 hours,
drops canceled tickets and older done ones,
and joins the board with the three files that `site.Fetcher` reads from the team site:
`Map`, `Requests`, and `Pages` (`catalog.json` as page `label` → title and absolute URL, the `next` version first).
A page that the catalog doesn't list keeps its label as its title and has no URL.

The fetcher sends `site.Site.Header` (`CF-Access-Client-Id` and `CF-Access-Client-Secret`)
to the site's host only: a redirect to another host drops them.
It caches each answer, a failure included, for 60 seconds (`site.CacheTTL`).

| The team site answers | Result |
| --- | --- |
| 404, or the project has no team site (`Site.URL` empty) | no file: `mapMissing` is true and every ticket is on `_unplaced` |
| 401, 403, or a 200 that isn't JSON (Access's login page) | 502, `team site: Cloudflare Access refused connection <name>'s token` |
| any other failure | 502, `team site: …` |

A failing tracker answers 502 with `tracker: …`, and a `ConnectionError` with `team site: connection <name>: …`.
The view never shows an empty map for a failure.
No error or log line carries the Access headers' values.
