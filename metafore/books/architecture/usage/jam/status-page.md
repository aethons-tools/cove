---
summary: "How Jam serves and draws a project's status view: the status API (`GET /app/user/api/projects/{project}/status`, `userui.StatusSource`) with its team-site fetcher (`internal/metafore/site`) and `statusBoards` in `jam serve` with its board cache, and the status page in the Jam app (`web/app/src/status/`): its route and **Status** tab, its parts, the agent chats' `Pointing at:` lines, and the **Board** view, which frames the spec board from the editor's `specboard` preview and takes its `jam-point` messages."
read_when: You are changing the status API's handler or how it reads the team site or caches the board, the status page in the Jam app (`web/app/src/status/`, `src/routes/Status.tsx`), its map, cards or agent chats, what a message's `Pointing at:` line says, or the **Board** view and how it frames the spec board.
owns: "the status API (`internal/jam/userui/status.go`), the team-site fetcher (`internal/metafore/site`), the `StatusSource` in `jam serve` (`cmd/jam/status_adapter.go`) and its board cache (`cmd/jam/status_board_cache.go`), the app's status page (`web/app/src/status/`, `src/routes/Status.tsx`, its route and the **Status** tab), the `Pointing at:` lines, and the **Board** view (`StatusView.board`, framing the board, taking its `jam-point` messages). Does NOT own the board types, the statuses, placement, the JSON files or the API types (status-view.md), the board itself and the `jam-point` message (protophor's manual-specboard.md), or framing a preview (previews.md)."
prereqs: status-view.md for the statuses, the map, and the API types
tier: leaf
updated: 2026-12-13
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
| no answer within 30 seconds | 502, `team site: …: context deadline exceeded`, cached for 60 seconds like any other failure |
| a file larger than 16 MiB | 502, `team site: <file>: larger than 16 MiB` |
| 401, 403, or a 200 that isn't JSON (Access's login page) | 502, `team site: Cloudflare Access refused connection <name>'s token` |
| any other failure | 502, `team site: …` |

:mf-change[A failing tracker answers 502 with `tracker: …`, and a `ConnectionError` with]{req=COV-719 id=19} `team site: connection <name>: …`.
The view never shows an empty map for a failure.
No error or log line carries the Access headers' values.

In `jam serve`, `statusBoards` (`cmd/jam/status_adapter.go`) is the `StatusSource`.
:mf-change[It takes the project's tracker from the tracker lookup of `jam serve` (`trackerLookup.forProject`),
the one its Requisitioner holds, and answers `ErrNoBoard` when there is none, its block was removed, or the tracker has no `ListBoard`.
The own team is the requisitioner block's Linear `team`, GitHub `repo`, or GitLab `project`, as the tracker names a blocker's team.]{req=COV-719 id=20}
The project's `team-site` gives the `site.Site`; a project without one gets the empty `Site`, so it has no map.
Its connection must be a live `cloudflare-access` connection whose credential the serve config demands;
the credential is resolved on each request, as `serveTrackerOpener` resolves a tracker's,
and split at its first `:` into the two Access headers.

:mf-change[The board answer is cached as the team-site files are.
`statusBoards` wraps the tracker's `ListBoard` in its `boardCache` (`cmd/jam/status_board_cache.go`),
which `jam serve` holds across requests, so every status request for a project goes through it.
It reuses a project's answer, a failure included, for 60 seconds (`site.CacheTTL`),
for a done window rounded down to the minute, so consecutive requests share it.
On a cache miss, concurrent page loads share one `ListBoard` call,
which runs on for the others when the viewer who started it goes away, for at most 30 seconds.
So a `changed` signal that refreshes every open status page reads the board from the tracker at most once a minute per project,
which keeps the page from spending the tracker token's request budget that the Requisitioner and the tracker relay share.]{req=COV-719 id=33}

## The page

The Jam app draws the view in `web/app/src/status/`; `src/routes/Status.tsx` is its route component, reading `:project`.
Its route is `p/:project/status` in `src/App.tsx` (`statusPath(project)` in `src/paths.ts`), and `p/:project` redirects to it.
The title bar's **Status** tab (`appui.TitlebarFor`) opens the status view of the member's first project; a principal who is no member has no such tab.
A `changed` signal invalidates `["status"]` (`src/live/useLiveEvents.ts`), so the view refreshes as the Inbox does.
`StatusPage` reads the API under the query key `statusQueryKey(project)`, `["status", project]`,
and :mf-change[shows the API's error text (`team site: …`, `tracker: …`)]{req=COV-719 id=36} in place of the map when it fails.
When a later refresh fails, the page keeps the last answer and says it couldn't refresh.

| Part | File | Shows |
| --- | --- | --- |
| Top bar | `StatusPage.tsx` | the map's title, a meter per status with its count (clicking one hides or shows that status's markers), and **Books**, linking to `docsSite` when there is one |
| Status lists | `StatusLists.tsx` | the tickets by status, in the order `done`, `review`, `progress`, `ready`, `waiting`, `blocked`, `plan`; a `blocked` or `waiting` row adds its `waitsOn`, in its status's color, and hovering a row highlights its marker |
| Map | `IsoMap.tsx`, `iso.ts` | the districts as isometric blocks in SVG, drawn back to front, with the `links` as dashed lines and the labels on a layer over the markers |
| Ticket card | `TicketCard.tsx` | a marker's ticket: title, status, state, district, each open blocker with its state (none for a done ticket) and the other reasons it waits, its pages, its labels, **Open in Linear** (the tracker's name), and **Ask the editor** when an agent's name says it is the editor; an outside blocker's card lists the tickets it blocks |
| District window | `DrillWindow.tsx` | a clicked district's tickets by status and the pages they name; the camera zooms onto the district, and clicking the ground zooms back out |
| Agent chats | `AgentChats.tsx` | a tab per session in `StatusView.agents`, as the rail's Agents section shows it; each tab is the viewer's dm with the session, read as the Inbox reads it |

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

`StatusView.agents` is the agent chats' list:
the sessions of the rail's Agents section in the viewed project, less the ticket sessions (the current workers of units of work), in the rail's order.
An admin's rail lists every project's sessions; the chats, **Ask the editor**, and the board keep to the viewed project's.

Clicking a marker, a row, or a district points the chats at it,
and each message sent carries it as a last line,
`Pointing at: <identifier> <url>` for a ticket, or `Pointing at: the <name> district`.
The windows float over the map and drag by their title bar.
A page links to its `url` on the team site, resolved by the server, since the app's CSP allows no fetch from another origin,
and shows as plain text when it has none.

## Board

The top bar's **Map | Board** switch shows the map or the spec board ([The spec whiteboard](https://aethons-tools.github.io/protophor/architecture/next/manual-specboard.html)):
the request bar, the books' page tree, and a page rendered with a request applied, where a person and the editor session write a request.
The board runs in a studio, the editor's, which exposes it as the preview `specboard` ([previews](previews.md)).
`StatusView` has `board`, absent when no such preview is open:
`session`, the id of the first session in the agent chats' list (`agents`) whose studio has a preview named `specboard`, so never another project's,
and `preview`, that preview's URL.
The status API lists only a preview that the viewer has the `preview` right on, as the session view's Previews list does ([](session-view.md)).
The view frames the board as the session view's **View here** frames a preview:
`useFrame` mints a frame ticket with `POST /app/user/api/sessions/{session}/frame` ([Framing](previews.md#framing-the-jam-pane)).
With no `board`, the view says that no board is open, and that the editor opens one when asked in its chat.
The frame needs previews on and the Jam app's origin in `ui-origins` ([Framing](previews.md#framing-the-jam-pane)).
With previews off, or for a viewer without the `preview` right, `board` is always absent,
and the view says that previews are off or aren't the viewer's to open: the Previews list says `previewsOff` for both.
With framing off, the session's Previews list has the `specboard` preview with `frame` false,
and the view says framing needs `ui-origins`, with a link that opens the board in a new tab.

The view mounts the board when it first shows it, and from then keeps both the board and the map mounted, hiding the one not on screen:
a switch mints no new frame ticket, and the board keeps its page and scroll, and the map keeps its zoom, its lists, and its windows.

The agent chats float over the board as they do over the map; the frame's bar leaves room for them on its right, so **Reload** and **Open in new tab** stay clear.
The board posts each point a person makes on it, a page, a change, or a selection, to the view as a `jam-point` message
([In the status page](https://aethons-tools.github.io/protophor/architecture/next/manual-specboard.html#in-the-status-page)).
The view takes a message only from the board's frame (`event.source`) and the preview's origin,
and points the chats at it, as clicking a marker does:
each message sent carries it as a last line,
`Pointing at: <request> <page>:<first>-<last>[, slot <slot>] "<text>"`, with the page's lines,
or `Pointing at: <request> <page>` for a page alone.
A point whose lines are out of order counts as the page alone.
The map and the board each keep their own target, and the chats point at the one on screen.
