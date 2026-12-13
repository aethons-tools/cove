---
summary: "The metafore status view's model: the tracker's board (`tracker.BoardLister`, `BoardIssue`, `BoardBlocker`, `BoardRole`), the seven statuses and how `status.Classify` picks one, what a blocked or waiting ticket waits on (`status.WaitsOn`), how `status.Place` and `status.PlaceBlocker` put tickets and outside blockers on the map's districts, the `map.json` and `requests.json` files the team site publishes, the API types `StatusView` and `StatusTicket`, the status API (`GET /app/user/api/projects/{project}/status`, `userui.StatusSource`) with its team-site fetcher (`internal/metafore/site`), and the status page in the Jam app (`web/app/src/status/`)."
read_when: You are implementing or changing a tracker's `ListBoard`, the status rules, placement on the map, the shape of `map.json` or `requests.json` as Jam reads them, the status API's types (`userui.StatusView` and its parts, `web/app/src/api/types.ts`), the status API's handler and how it reads the team site, or the status page in the Jam app (`web/app/src/status/`).
owns: "the board types in `internal/tracker/board.go`, the `internal/metafore/status` package (statuses, `Classify`, `WaitsOn`, `Place`, `PlaceBlocker`, `Unplaced`), the JSON shapes of `map.json` and `requests.json` as Jam reads them, the `Status*` API types, the status API (`internal/jam/userui/status.go`), the team-site fetcher (`internal/metafore/site`), the `StatusSource` in `jam serve` (`cmd/jam/status_adapter.go`), and the app's status page (`web/app/src/status/`, `src/routes/Status.tsx`, its route and the **Status** tab). Does NOT own the `requisitioner` block or a tracker's state map (requisitioner-config.md), or how the Requisitioner dispatches (requisitioner.md)."
prereqs: requisitioner.md for the trackers and their state map
tier: leaf
updated: 2026-12-13
---
# The status view

The status view shows a project's tickets by status as markers on a map of the project's metaphor.
Jam's server joins three sources per project:
the tracker's tickets (the board),
the map (`map.json`),
and Check's state for each open request (`requests.json`).
This page owns the model those sources feed:
the board types, the seven statuses, and the placement on the map.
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
its `State` is `unknown` and its `Team` is empty; the ticket still waits ([Statuses](#statuses)).
For Linear, `ListBoard` resolves blockers by id in a separate lookup, as dispatch does,
and the relation carries only the blocker's id,
so an unreadable Linear blocker's `Identifier` is its Linear issue id.
The lookup, dispatch's included, takes archived issues too,
so a completed blocker that Linear archived on its own still satisfies its dependents.
GitHub and GitLab blockers come from the `Blocked by #N` convention in the issue body,
so they name issues in the same repository only.
A blocker that `ListBoard` has already listed is taken from the listing; any other is read on its own.
A GitHub blocker transferred to another repository is read through GitHub's redirect,
and its `Team` is the repository it is in now.

`ListBoard` reads a bounded board:

| Tracker | Reads at most | Past the cap |
| --- | --- | --- |
| GitHub, GitLab | 1,000 issues per list, open and closed (10 pages of 100) | a warning is logged, and the rest are left off the board |
| Linear | 1,000 issues (40 pages of 25); 50 relations and 50 labels per issue | a warning is logged for the issues; an issue with more relations gets a blocker named `more relations than read`, in the state `unknown`, so the ticket still waits |

Paging on Linear also ends when Linear gives no cursor, or the same cursor twice.
Dispatch's `ListReady` reads the same 50 relations per issue, and holds an issue with more.

## Statuses

`status.Classify(issue, req)` gives one of seven statuses.
A ticket takes the first that fits:

| Status | Value | Rule |
| --- | --- | --- |
| Done | `done` | role `done` (the board holds only those done since `doneSince`, 48 hours) |
| Blocked | `blocked` | role `needs-input` or `blocked`; or role `in-progress` or `in-review`, and waiting (below) |
| In review | `review` | role `in-review` |
| In progress | `progress` | role `in-progress` |
| Ready, blocked | `waiting` | role `ready`, and waiting |
| Ready | `ready` | role `ready` |
| Needs planning | `plan` | any other open ticket, including one that waits |

So *Blocked* holds the tickets that wait on a person:
their owner's answer, or the blocker or request that holds up work someone has started.
*Ready, blocked* holds the tickets in the ready state that wait on another ticket or on a request.
The Requisitioner holds back a ticket with an unsatisfied blocker ([requisitioner](requisitioner.md)),
but it doesn't read `requests.json`:
it dispatches a ticket whose request isn't `ready`.
A ticket in the backlog that waits is still *Needs planning*.

A ticket is *waiting* when either of these holds:

- One of its blockers isn't `Satisfied`.
- Its request isn't `ready`. `req` is the ticket's entry in `requests.json`,
  or nil when the ticket has no request directory under `metafore/requests/`.
  A request that is `ready` doesn't hold up the ticket.

`status.WaitsOn(issue, req)` lists what a ticket that `Classify` gives `blocked` or `waiting` waits on, for people.
It is nil for any other ticket, such as a done ticket with a canceled blocker,
or a ticket in the backlog with an open blocker, whose card still shows each blocker with its state.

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

`status.Place(m, ownTeam, issue)` gives the id of the district a ticket stands on:

1. For a ticket from another tracker team or repository than `ownTeam` (as for `PlaceBlocker`, below),
   a district whose `teams` names the ticket's `Team`.
   The project's own tickets are never placed by `teams`.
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
The ticket it blocks stays on its own district either way.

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
and a `*site.ConnectionError` when the team site's connection is missing, isn't live, or isn't a `cloudflare-access` connection,
or its credential isn't demanded, can't be resolved, or has no `:`.
The error names the connection, or gives its id when the connection is missing.
The handler asks `ListBoard` for the tickets done in the last 48 hours,
drops canceled tickets and older done ones,
and joins the board with the three files that `site.Fetcher` reads from the team site:
`Map`, `Requests`, and `Pages` (`catalog.json` as page `label` → title and absolute URL, the `next` version first).
A page that the catalog doesn't list keeps its label as its title and has no URL.

The fetcher sends `site.Site.Header` (`CF-Access-Client-Id` and `CF-Access-Client-Secret`)
to the site's host only: a redirect to another host drops them.
It caches each answer, a failure included, for 60 seconds (`site.CacheTTL`).
On a cache miss, concurrent page loads share one fetch of each file,
which runs on for the others when the viewer who started it goes away, for at most 30 seconds.

| The team site answers | Result |
| --- | --- |
| 404 for `map.json`, or the project has no team site (`Site.URL` empty) | no map: `mapMissing` is true and every ticket is on `_unplaced` |
| 404 for `requests.json` | no request states: a ticket waits only on its blockers |
| 404 for `catalog.json` | no page links: each page keeps its label as its title |
| a file larger than 16 MiB | 502, `team site: <file>: larger than 16 MiB` |
| 401, 403, or a 200 that isn't JSON (Access's login page) | 502, `team site: Cloudflare Access refused connection <name>'s token` |
| any other failure | 502, `team site: …` |

A failing tracker answers 502 with `tracker: …`, and a `ConnectionError` with `team site: connection <name>: …`.
The view never shows an empty map for a failure.
No error or log line carries the Access headers' values.

In `jam serve`, `statusBoards` (`cmd/jam/status_adapter.go`) is the `StatusSource`.
It takes the project's tracker from the tracker lookup of `jam serve` (`trackerLookup.forProject`),
the one its Requisitioner holds, and answers `ErrNoBoard` when there is none, its block was removed, or the tracker has no `ListBoard`.
The own team is the requisitioner block's Linear `team`, GitHub `repo`, or GitLab `project`, as the tracker names a blocker's team.
The project's `team-site` gives the `site.Site`; a project without one gets the empty `Site`, so it has no map.
Its connection must be a live `cloudflare-access` connection whose credential the serve config demands;
the credential is resolved on each request, as `serveTrackerOpener` resolves a tracker's,
and split at its first `:` into the two Access headers.

## The page

The Jam app draws the view in `web/app/src/status/`; `src/routes/Status.tsx` is its route component, reading `:project`.
Its route is `p/:project/status` in `src/App.tsx` (`statusPath(project)` in `src/paths.ts`), and `p/:project` redirects to it.
The title bar's **Status** tab (`appui.TitlebarFor`) opens the status view of the member's first project; a principal who is no member has no such tab.
A `changed` signal invalidates `["status"]` (`src/live/useLiveEvents.ts`), so the view refreshes as the Inbox does.
`StatusPage` reads the API under the query key `statusQueryKey(project)`, `["status", project]`,
and shows the API's error text (`team site: …`, `tracker: …`) in place of the map when it fails.
When a later refresh fails, the page keeps the last answer and says it couldn't refresh.

| Part | File | Shows |
| --- | --- | --- |
| Top bar | `StatusPage.tsx` | the map's title, a meter per status with its count (clicking one hides or shows that status's markers), and **Books**, linking to `docsSite` when there is one |
| Status lists | `StatusLists.tsx` | the tickets by status, in the order `done`, `review`, `progress`, `ready`, `waiting`, `blocked`, `plan`; a `blocked` or `waiting` row adds its `waitsOn`, in its status's color, and hovering a row highlights its marker |
| Map | `IsoMap.tsx`, `iso.ts` | the districts as isometric blocks in SVG, drawn back to front, with the `links` as dashed lines and the labels on a layer over the markers |
| Ticket card | `TicketCard.tsx` | a marker's ticket: title, status, state, district, each blocker with its state and the other reasons it waits, its pages, its labels, **Open in Linear** (the tracker's name), and **Ask the editor** when an agent's name says it is the editor; an outside blocker's card lists the tickets it blocks |
| District window | `DrillWindow.tsx` | a clicked district's tickets by status and the pages they name; the camera zooms onto the district, and clicking the ground zooms back out |
| Agent chats | `AgentChats.tsx` | a tab per agent in the rail's Agents section, less the ticket sessions (the current workers of units of work); each tab is the viewer's dm with the session, read as the Inbox reads it |

`iso.ts` holds the projection and `markerSlots(district, n)`,
which puts `n` markers in rows on a district's top face, inset from its edges,
and packs them closer when they don't fit, so a busy district never draws a marker outside its face.
`layoutDistricts` adds the *Not on any page* lot right of the map, or alone when the project has no map;
then a note at the top of the map says the project has no map yet.
A done ticket is a small dot, the other statuses are pins in their colors, and in-progress pins pulse.
An in-review pin is teal, and doesn't pulse: the ticket waits on its reviewer.
A ready pin that waits is orange, between the yellow of a ready pin and the red of a blocked one.
A district's markers, and the lists of its window, go in the order
`blocked`, `review`, `progress`, `waiting`, `ready`, `plan`, `done`.
An outside blocker is a grey pin on its district.

![The status view with its seven statuses: the meters, the lists by status, and the pins on the map](../../images/status-statuses.png)

The [prototype of the seven statuses](../../attachments/status-statuses-prototype.html) shows the meters, the lists, and the pins.

Clicking a marker, a row, or a district points the chats at it,
and each message sent carries it as a last line,
`Pointing at: <identifier> <url>` for a ticket, or `Pointing at: the <name> district`.
The windows float over the map and drag by their title bar.
A page links to its `url` on the team site, resolved by the server, since the app's CSP allows no fetch from another origin,
and shows as plain text when it has none.

## Board

The top bar's **Map | Board** switch shows the map or the spec board ([](../../manual-specboard.md)):
the request bar, the books' page tree, and a page rendered with a request applied, where a person and the editor session write a request.
The board runs in a studio, the editor's, which exposes it as the preview `specboard` ([previews](previews.md)).
`StatusView` has `board`, absent when no such preview is open:
`session`, the id of the first session in the agent chats' list whose studio has a preview named `specboard`,
and `preview`, that preview's URL.
The status API lists only a preview that the viewer has the `preview` right on, as the session view's Previews list does ([](session-view.md)).
The view frames the board as the session view's **View here** frames a preview:
`useFrame` mints a frame ticket with `POST /app/user/api/sessions/{session}/frame` ([Framing](previews.md#framing-the-jam-pane)).
With no `board`, the view says that no board is open, and that the editor opens one when asked in its chat.
The frame needs previews on and the Jam app's origin in `ui-origins` ([Framing](previews.md#framing-the-jam-pane));
with previews off, `board` is always absent, and the view says previews are off.

The agent chats float over the board as they do over the map.
The board posts each point a person makes on it, a page, a change, or a selection, to the view as a `jam-point` message
([In the status page](../../manual-specboard.md#in-the-status-page)).
The view takes a message only from the board's frame (`event.source`) and the preview's origin,
and points the chats at it, as clicking a marker does:
each message sent carries it as a last line,
`Pointing at: <request> <page>:<first>-<last>[, slot <slot>] "<text>"`, with the page's lines,
or `Pointing at: <request> <page>` for a page alone.
