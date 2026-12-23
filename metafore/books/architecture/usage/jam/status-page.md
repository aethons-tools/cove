---
summary: "How Jam serves and draws a project's status view: the status API (`GET /app/user/api/projects/{project}/status`, `userui.StatusSource`) which joins the board with the project's map, requests' states, and pages from Jam's books store (`userui.Deps.Books`), and `statusBoards` in `jam serve`, whose board reads the project's units from Jam's store (`unitBoard`) and isn't cached, and the status page in the Jam app (`web/app/src/status/`): its route and **Status** tab, its parts, the agent chats' `Pointing at:` lines, and the **Board** view, which shows the project's Books view, with its editor, in the map's place, and points the chats at what the viewer points at in it."
read_when: You are changing the status API's handler, how it reads the map, requests, and pages from Jam's books store, or how `jam serve` lists a project's board from its units (`cmd/jam/status_units.go`), the status page in the Jam app (`web/app/src/status/`, `src/routes/Status.tsx`), its map, cards or agent chats, what a message's `Pointing at:` line says, or the **Board** view, which shows the Books view.
owns: "the status API (`internal/jam/userui/status.go`) and how it reads Jam's books store, the `StatusSource` in `jam serve` (`cmd/jam/status_adapter.go`) and its board over Jam's units (`cmd/jam/status_units.go`), the app's status page (`web/app/src/status/`, `src/routes/Status.tsx`, its route and the **Status** tab), the `Pointing at:` lines, and the **Board** view (`src/status/BoardView.tsx`, showing the Books view, and the points it gives, `src/books/point.ts`). Does NOT own the board types, the statuses, placement, the JSON shapes or the API types (status-view.md), the books store and its import (books.md), the Books view (books-view.md)."
prereqs: status-view.md for the statuses, the map, and the API types
tier: leaf
updated: 2026-12-22
---

# The status page and its API

This page is how Jam serves a project's status view and draws it:
the status API that joins the board, the map, and the requests,
and the page in the Jam app that shows them, with its **Board** view.
The model they share, the statuses, placement, and the API types, is in [](status-view.md).

## The status API

`GET /app/user/api/projects/{project}/status` answers a `StatusView`
(`internal/jam/userui/status.go`).
`{project}` is the project's name; a viewer who isn't a member gets 404, as for an unknown project.
`userui.Deps.Status`, a `StatusSource`, gives the project's board,
and `userui.Deps.Books`, a `books.Store`, its map, its requests' states, and its pages ([](books.md)):

```go
type StatusSource interface {
	Board(ctx context.Context, projectID string) (tracker.BoardLister, string /*ownTeam*/, error)
}
```

It returns `userui.ErrNoBoard` for a project with no requisitioner (the API answers 404).
The handler asks `ListBoard` for the tickets done in the last 48 hours,
drops canceled tickets and older done ones,
and joins the board with the project's map, its requests' states, and its pages' labels and titles, all from Jam's store.
A page's URL is its route in the Books view ([](books-view.md)).
A label that no page in the project's books has keeps its label as its title, and has no URL.
The handler reads each book's pages with `books.Store.Pages`;
a book that a re-import removes while it reads is left out.

| Jam's store has | Result |
| - | - |
| no map for the project | no map: `mapMissing` is true and every ticket is on `_unplaced` |
| no state for a request | the ticket waits only on its blockers |
| no books for the project | no page links: each page keeps its label as its title |

A ticket whose parent unit is in another project waits on that parent's request as it stands in that project's books ([](status-view.md#statuses)):
the handler reads those requests from the books store by `ParentProject` (`parentRequests`).

The store is read on each request, as the board is.

In `jam serve`, `statusBoards` (`cmd/jam/status_adapter.go`) is the `StatusSource`.
Its `BoardLister` lists the project's units from Jam's store (`UnitStore.List`) and calls no tracker
([work-unit-stream](work-unit-stream.md#the-state)):
each open unit that isn't `gone` or a reference unit, of the project now ([`unit.moved`](work-unit-stream.md#events)), and each unit done since `doneSince`, never a canceled one, as a `BoardIssue`,
with its parent unit's key as `Parent` and that unit's project as `ParentProject`, its blockers' units as `BoardBlocker`s, and, for a `held` unit, a blocker named `more relations than read`, in the state `unknown`.
It answers `ErrNoBoard` when the project has no Requisitioner, or its block was removed.
The own team is the requisitioner block's Linear `team`, GitHub `repo`, or GitLab `project`, as a blocker's unit names its team.

The board answer isn't cached: it reads Jam's store, not the tracker,
so a `unit` signal's `changed` refresh shows the change at once,
and a page load spends none of the tracker token's request budget.

## The page

The Jam app draws the view in `web/app/src/status/`; `src/routes/Status.tsx` is its route component, reading `:project`.
Its route is `p/:project/status` in `src/App.tsx` (`statusPath(project)` in `src/paths.ts`), and `p/:project` redirects to it.
The title bar's **Status** tab (`appui.TitlebarFor`) opens the status view of the member's first project in their [scope](app-scope.md); a principal who is no member has no such tab.
For how a scope change moves an open Status page to another project,
see [What a scope limits](app-scope.md#what-a-scope-limits).
A `changed` signal invalidates `["status"]` (`src/live/useLiveEvents.ts`), so the view refreshes as the Inbox does.
`StatusPage` reads the API under the query key `statusQueryKey(project)`, `["status", project]`,
and shows the API's error text in place of the map when it fails.
When a later refresh fails, the page keeps the last answer and says it couldn't refresh.

| Part | File | Shows |
| - | - | - |
| Top bar | `StatusPage.tsx` | the map's title, a meter per status with its count (clicking one hides or shows that status's markers), and **Books**, which opens the project's Books view ([](books-view.md)) |
| Status lists | `StatusLists.tsx` | the tickets by status, in the order `done`, `review`, `progress`, `ready`, `waiting`, `blocked`, `plan`; a `blocked` or `waiting` row adds its `waitsOn`, in its status's color, and hovering a row highlights its marker |
| Map | `model/ModelMap.tsx`, `model/scene.ts`, `model/camera.ts`, `map.ts`, `iso.ts` | the map as a white study model in SVG, seen through a perspective camera from the front right: each district a flat slab with its name printed along its front edge, the project's own districts white on a plinth and outside systems and the lot grey, the `links` as strips on the plinth, with soft shadows; the wheel zooms, and clicking the ground zooms back out |
| Ticket card | `TicketCard.tsx` | a marker's ticket: title, status, state, district, each open blocker with its state (none for a done ticket) and the other reasons it waits, its pages, each opening its page in the Books view, its labels, **Open in Linear** (the tracker's name), and **Ask the editor** when an agent's name says it is the editor; an outside blocker's card lists the tickets it blocks |
| District window | `DrillWindow.tsx` | a clicked district's tickets by status and the pages they name; the district is outlined and the camera stays put, and clicking the ground closes the window |
| Agent chats | `AgentChats.tsx` | a tab per session in `StatusView.agents`, as the rail's Agents section shows it; each tab is the viewer's dm with the session, read as the Inbox reads it |

`model/scene.ts` lays the map out in world units, and `model/camera.ts` frames the whole map and projects it onto the screen.
`pinsOf` stands a district's markers like a column chart:
a column per status, running back from the district's name,
left to right in the order `done`, `review`, `progress`, `ready`, `waiting`, `blocked`, `plan`, then outside blockers.
A column with more markers than fit between the name and the back edge widens,
and a crowded district packs them closer, so a busy district never draws a marker off its slab.
The map draws every district flat, whatever its `height`.
`layoutDistricts` adds the _Not on any page_ lot right of the map, or alone when the project has no map;
then a note at the top of the map says the project has no map yet.
A done ticket is a flat dot, the other statuses are shaded balls in their colors, and in-progress balls pulse.
An in-review ball is teal, and doesn't pulse: the ticket waits on its reviewer.
A ready ball that waits is orange, between the yellow of a ready ball and the red of a blocked one.
The lists of a district's window go in the order
`blocked`, `review`, `progress`, `waiting`, `ready`, `plan`, `done`.
An outside blocker is a grey ball on its district.

![The status view with its seven statuses: the meters, the lists by status, and the pins on the map](../../images/status-statuses.png)

The [prototype of the seven statuses](../../attachments/status-statuses-prototype.html) shows the meters, the lists, and the pins.

`StatusView.agents` is the agent chats' list:
the sessions of the rail's Agents section in the viewed project, less the ticket sessions (the current workers of units of work), in the rail's order.
The rail can list several projects' sessions (an admin's, or a person's own personal sessions in several projects); the chats, **Ask the editor**, and the board keep to the viewed project's.

Clicking a marker, a row, or a district points the chats at it,
and each message sent carries it as a last line,
`Pointing at: <identifier> <url>` for a ticket, or `Pointing at: the <name> district`.
The windows float over the map and drag by their title bar.
A page links to its `url`, its route in the Books view,
and shows as plain text when it has none.

## Board

The top bar's **Map | Board** switch shows the map or the project's Books view ([](books-view.md)), in the same place,
with its editor, where a person writes a request and the agent chats help.
The view mounts the Books view when it first shows it, and from then keeps both mounted, hiding the one not on screen,
so the Books view keeps its page and scroll, and the map keeps its zoom, its lists, and its windows.
The agent chats float over the Books view as they do over the map.

A point a person makes in the Books view, a page, a change, or a selection, points the chats at it, as clicking a marker does:
each message sent carries it as a last line,
`Pointing at: <request> <page>:<first>-<last> "<text>"`, with the lines of the page with the request applied,
`Pointing at: <request> <page>` for a page alone,
or the same without `<request>` when the view shows **Next**.
A point whose lines are out of order counts as the page alone.
The map and the Books view each keep their own target, and the chats point at the one on screen.
No studio runs the board: `StatusView.board`, the `specboard` preview, and the `jam-point` message are gone.
