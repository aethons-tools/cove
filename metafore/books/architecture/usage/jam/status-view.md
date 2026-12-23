---
summary: "The metafore status view's model: the board (`tracker.BoardLister`, `BoardIssue`, `BoardBlocker`, `BoardRole`), which `ListBoard` lists from the project's units in Jam's store, the seven statuses and how `status.Classify` picks one, what a blocked or waiting ticket waits on (`status.WaitsOn`), among them a request that isn't `ready` and a parent's request that isn't approved, how `status.Place` and `status.PlaceBlocker` put tickets and outside blockers on the map's districts, the JSON shapes of the map and the requests' Check states (`status.Map`, `status.Requests`) that Jam reads from its books store, and the API types `StatusView` and `StatusTicket`; the status API and the page that serve and draw it have a page of their own."
read_when: "You are implementing or changing a tracker's `ListBoard`, the status rules, why a ticket waits on its request (`request: not approved`), placement on the map, the shape of the map or the requests' states as Jam reads them, or the status API's types (`userui.StatusView` and its parts, `web/app/src/api/types.ts`)."
owns: "the board types in `internal/tracker/board.go` and what `ListBoard` lists from Jam's units, the `internal/metafore/status` package (statuses, `Classify`, `WaitsOn`, `Place`, `PlaceBlocker`, `Unplaced`), the JSON shapes of the map and the requests' states as Jam reads them, and the `Status*` API types. Does NOT own the status API or the status page in the Jam app (status-page.md), the map's format (books-map.md), a request's Check state (books-requests.md) or its lifecycle (books-lifecycle.md), the `requisitioner` block or a tracker's state map (requisitioner-config.md), or how the Requisitioner dispatches (requisitioner.md)."
prereqs: requisitioner.md for the trackers and their state map
tier: leaf
updated: 2026-12-22
---

# The status view

The status view shows a project's tickets by status as markers on a map of the project's metaphor.
Jam's server joins three sources per project, all from Jam's store:
the tracker's tickets (the board),
the map,
and Check's state for each open request ([](books.md)).
This page owns the model those sources feed:
the board types, the seven statuses, and the placement on the map.
The status API that joins them, and the page in the Jam app that draws the view, are in [](status-page.md).
The design is `docs/superpowers/specs/2026-12-11-metafore-status-view-design.md`.

## The board

A tracker client that serves the view implements `tracker.BoardLister`:

```go
type BoardLister interface {
	ListBoard(ctx context.Context, doneSince time.Time) ([]BoardIssue, error)
}
```

In `jam serve`, `ListBoard` lists the project's units from Jam's store ([status-page](status-page.md)): its open units, not only those with a `dispatch:` label,
plus the units done since `doneSince`, and never a canceled one.
A tracker adapter reads the tracker into units as the rest of this section says ([tracker-adapters](tracker-adapters.md#import)).

A `BoardIssue` carries the ticket's `Identifier`, `Title`, `URL`,
the tracker's state name (`State`), its `Role`, its tracker team key or repository (`Team`),
its `Labels`, `Updated`, `DoneAt` (zero unless done), its `Blockers`,
its `Parent`, the parent ticket's identifier (empty for none),
and its `ParentProject`, the Jam project id of the parent's unit.
An empty `ParentProject`, as from a lister that doesn't read it, names the board's own project.

`Role` is a `BoardRole`, read through the tracker's state map in the `requisitioner` block
([requisitioner-config](requisitioner-config.md)):
`ready`, `in-progress`, `in-review`, `needs-input`, `blocked`, or `done`.
Two roles come from the tracker itself, because the state map has none for them:

| Role | Linear | GitHub | GitLab |
| - | - | - | - |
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
its `State` is `unknown` and its `Team` is empty; the ticket still waits ([Statuses](#statuses)).
A tracker adapter reads each blocker into a unit, archived issues included
([reference units](tracker-adapters.md#reference-units)),
and `ListBoard` takes the blocker from its unit.
For Linear, the relation carries only the blocker's id,
so an unreadable Linear blocker's `Identifier` is its Linear issue id.
GitHub and GitLab blockers come from the `Blocked by #N` convention in the issue body,
so they name issues in the same repository only.
A GitHub blocker transferred to another repository is read through GitHub's redirect,
and its `Team` and `Identifier` name the repository it is in now.

A tracker's `Snapshot` reads a bounded board:

| Tracker | Reads at most | Past the cap |
| - | - | - |
| GitHub, GitLab | 1,000 issues per list, open and closed (10 pages of 100) | a warning is logged, and the rest are left off the board |
| Linear | 1,000 issues (40 pages of 25); 50 relations and 50 labels per issue | a warning is logged for the issues; an issue with more relations gets a blocker named `more relations than read`, in the state `unknown`, so the ticket still waits. A tracker adapter's `Changes` reads on past the cap while its cursor would otherwise stick ([tracker-adapters](tracker-adapters.md#import)) |

Paging on Linear also ends when Linear gives no cursor, or the same cursor twice.
A tracker adapter reads the same 50 relations per issue, and marks an issue with more `held`, so the Requisitioner holds it ([tracker-adapters](tracker-adapters.md#import)).
It also marks `held` an issue whose relations Linear answers with an error, such as a blocker the token can't read.
The 50 count relations of every type, `related` and `duplicate` as well as `blocks`, because Linear can't filter an issue's `inverseRelations` by type:
an issue with more than 50 incoming relations is held, and shows `more relations than read`, even when none of them blocks it.

## Statuses

`status.Classify(issue, req)` gives one of seven statuses.
A ticket takes the first that fits:

| Status | Value | Rule |
| - | - | - |
| Done | `done` | role `done` (the board holds only those done since `doneSince`, 48 hours) |
| Blocked | `blocked` | role `needs-input` or `blocked`; or role `in-progress` or `in-review`, and waiting (below) |
| In review | `review` | role `in-review` |
| In progress | `progress` | role `in-progress` |
| Ready, blocked | `waiting` | role `ready`, and waiting |
| Ready | `ready` | role `ready` |
| Needs planning | `plan` | any other open ticket, including one that waits |

So _Blocked_ holds the tickets that wait on a person:
their owner's answer, or the blocker or request that holds up work someone has started.
_Ready, blocked_ holds the tickets in the ready state that wait on another ticket or on a request.
The Requisitioner holds back a ticket with an unsatisfied blocker ([requisitioner](requisitioner.md)),
and a ticket under the parent of a request that isn't approved,
but it doesn't read the requests' Check states:
it dispatches a ticket whose request isn't `ready`.
A ticket in the backlog that waits is still _Needs planning_.

A ticket is _waiting_ when either of these holds:

* One of its blockers isn't `Satisfied`.
* Its request isn't `ready`. A ticket's request is its own when the ticket is a request's parent unit,
  or else its parent unit's request.
  `req` is that request's Check state in Jam's store ([](books-requests.md#a-requests-check-state)),
  or nil when the ticket has no request.
* Its parent unit's request is `draft` or `proposed`:
  its reason is `request: not approved`, and the Requisitioner doesn't dispatch it ([](books-lifecycle.md#the-states)).
  The parent's request is read from the books of the parent unit's project, `ParentProject`, as `jam.ParentRequest` reads it,
  so a sub-issue under another project's draft or proposed request is _waiting_ too.

`status.WaitsOn(issue, req)` lists what a ticket that `Classify` gives `blocked` or `waiting` waits on, for people.
It is nil for any other ticket, such as a done ticket with a canceled blocker,
or a ticket in the backlog with an open blocker, whose card still shows each open blocker with its state;
a done ticket's card shows none ([status page](status-page.md)).

| Cause | Reason |
| - | - |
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

`status.Place(m, ownTeam, issue)` gives the id of the district a ticket stands on:

1. For a ticket from another tracker team or repository than `ownTeam` (as for `PlaceBlocker`, below),
   a district whose `teams` names the ticket's `Team`.
   The project's own tickets are never placed by `teams`.
2. Otherwise, the first of the ticket's `page:` labels that a district's `pages` glob matches
   (`path.Match`), taking the first such district in the map's order.
3. Otherwise `_unplaced` (`status.Unplaced`), the lot the view always draws, named _Not on any page_.

A ticket is never placed by its title.
Page labels have the tickets' form:
`arch/<path>` for the architecture book, and `<module>/<path>` (such as `ROOT/concepts/intercom`) for the help book.

`status.PlaceBlocker(m, ownTeam, blocker)` gives the district an outside blocker is drawn on:
the one whose `teams` names the blocker's `Team`.
`ownTeam` is the project's tracker team key or repository
(the `requisitioner` block's `team`, `repo`, or `project`).
It gives `""` when the blocker is the project's own, unreadable, or named by no district;
such a blocker isn't drawn on its own.
The ticket it blocks stays on its own district either way.

## The JSON files

Jam's store holds the map ([](books-map.md)), which Jam parses as `status.Map`,
and each open request's Check state ([](books-requests.md#check-in-go)), which it reads as `status.Requests`.
The shapes below are the ones the team site published, which the `status` package keeps.

`map.json` is the project's map, `map.yml`, as JSON:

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
as `anchors.Analyze` gives it:

```json
{"requests":{"COV-586":{"ready":false,"conflicts":[],"stale":[{"slot":"2","anchored":"sha256:…","actual":"sha256:…"}],
                         "blockedBy":["COV-555"],"unanchored":[],"notAfter":[],"deadLinks":[],"errors":0}}}
```

A `stale` entry names a `slot` or a `page`; `deadLinks` lists the links that name no page; `errors` is a count.

## The API types

`internal/jam/userui/apitypes.go` holds the status API's answer, mirrored in `web/app/src/api/types.ts`:

| Type | Holds |
| - | - |
| `StatusView` | `project`; `map`, absent when there is none, and `mapMissing`; `tickets`; `outside`, each blocker that `PlaceBlocker` puts on a district, once; `agents`, the agent chats' sessions ([status-page](status-page.md)); and `fetched` |
| `StatusMap`, `StatusDistrict` | `map.json`, as in [The JSON files](#the-json-files) |
| `StatusTicket` | `identifier`, `title`, `url`, `state`; `status` (a `Classify` value); `district` (a `Place` value); `pages`; `labels`; `waitsOn` (`WaitsOn`); `blockers` |
| `StatusPage` | a `page:` label's `label`, `title`, and `url`, its route in the Books view; `url` is `""` when no page in the project's books has the label |
| `StatusBlocker` | a `BoardBlocker`'s fields, plus `district` (a `PlaceBlocker` value) |

Every text from the tracker is shown escaped; the view offers no action on a blocker.
