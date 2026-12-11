# The metafore status view — design

**Status:** draft for the user's review, from a design conversation between the user and `j.editor` on 2026-12-11.
Decisions the user made are marked *(user)*.
Everything else is a proposal, marked *(proposal)*, that the user can correct.
**Context:** this designs part D, the project home, of [the book as the project's home](2026-12-11-book-as-home-design.md#5-the-project-home-part-d).
That design left part D's layout and interaction to mockups.
The mockup is [the status view prototype](assets/2026-12-11-metafore-status-view-mockup.html), built with COV's tickets as of 2026-12-11.

## Intent

The user opens a project each morning and works in three steps *(user)*:

1. **Status:** what finished recently, what's in progress, what's queued and not blocked, what's blocked, and what needs planning.
2. **Blockers:** what each blocked item is waiting on.
3. **Planning:** sitting in front of a book, editing it directly or with the editor agent.

Step 3 is the book editor that the book-as-home design already covers (parts A to C).
This design covers the screen for steps 1 and 2, the *status view*, and how it leads into step 3.

The view is a picture of the project's metaphor, not a list *(user)*.
For Jam, the picture is its context diagram, drawn in isometric view.
Markers on each part of the picture show the work against that part.
The model is the donuts workbench and *The Farmer Was Replaced*: the world fills the screen, seen from a fixed high camera, and panels and windows float over it *(user)*.

## Goals

- The status view is the screen a project opens on; the book is one click away, under **Books**. This replaces the book-as-home design's "the default screen of a project is its book". *(user)*
- One screen shows the state of all of a project's work, placed on the part of the system it changes. *(user)*
- Lists sit beside the picture, as heads-up panels on the left and right. *(user)*
- The standing agents' chats are on the same screen. *(user)*
- Clicking a part of the picture drills in: its tickets, and the book sections that describe it. *(user)*
- Every blocked item shows what it waits on, and that thing's state. *(user)*

## Non-goals

- **Acting on blockers.** A blocker can be anything from dispatching another ticket to configuring a service. The view shows them; clearing one happens where it always has. *(user: "Visibility is the key here, not specifically any operations for now")*
- **Editing the picture in the view.** The map is a file (below), edited like any other file.
- **Kinds of metaphor other than a map of districts.** The book-as-home design keeps "book" as the only kind of metaphor, and this design keeps the map of districts as the only kind of picture.

## Anti-goals

- **A dashboard that hides the system.** If the picture becomes decoration next to the lists, and the user reads only the lists, the view has failed.
- **Work that can't be placed, hidden.** A ticket that names no book page must still show on the picture, on its own lot, not drop out of the count.

## Approaches

**How a ticket finds its place on the picture.**

| Approach | Trade-off | Outcome |
|---|---|---|
| **A map file in metafore** lists the districts, where each one sits, and the book pages each one covers. A ticket's `page:` label leads to its page, and the page to its district. | Someone draws and keeps the map, and the books are reorganized toward it over time. The picture is the project's metaphor, chosen on purpose. | **Chosen** *(user: "The map will work nicely")* |
| The map comes from the book: each top-level section of the architecture book becomes a district, laid out by the view. | Nothing to maintain, but the picture is only as good as the book's structure. Today most of Jam is one `usage/jam/` folder, so it would be one district. | Rejected: the book should follow the metaphor, not the other way around |

**Where the view lives.** *(proposal)*
The Jam app already has the intercom chats, the unit-of-work pages, and the tracker's tickets through the Requisitioner.
The view is a page of its own in the Jam app, so its chat panel is the app's intercom, not a copy.
Jam's Inbox stays as it is, as the book-as-home design says.
The book editor (step 3) is the spec board, and the view links into it.

## 1. The map file

The map lives at `metafore/map.yml`, next to `books/` and `requests/`. *(proposal)*

```yaml
title: Jam
districts:
  - id: intercom
    name: Intercom & sessions
    at: [0, 0]          # grid position of the back corner
    size: [4, 3]        # width and depth, in grid units
    height: 1.2
    pages:              # page labels this district covers, as in `page:` labels; globs allowed
      - arch/usage/jam/session-*
      - arch/usage/jam/intercom*
      - ROOT/concepts/intercom
  - id: linear
    name: Linear
    outside: true       # drawn grey and low: a system Jam talks to
    at: [-4.6, 0]
    size: [3.4, 3]
  - id: process
    name: Process (jam-config)
    outside: true
    teams: [AET]        # tickets from these tracker teams or repos land here
    at: [-4.6, 7]
    size: [3.4, 4]
links:                  # the context diagram's lines
  - [linear, dispatch]
  - [github, studios]
```

- `pages` holds page labels in the form the tickets' `page:` labels use (`arch/…` for the architecture book, `ROOT/…` and the other modules for the help book), so a label matches without translation. *(proposal: the builder check's call)*
- A page belongs to the first district whose `pages` match it. *(proposal)*
- A ticket from another tracker team or repository belongs to the district whose `teams` names it. *(proposal: the builder check's call)*
- A ticket belongs to the district of its first `page:` label that matches. A ticket with no `page:` label, or none that matches, goes on the *Not on any page* lot, which the view always draws. *(proposal; the lot itself is the user's anti-goal)*
- The mockup also places unlabeled tickets by words in their titles. The real view doesn't: a ticket is placed by its pages only, so the lot shows honestly what the books don't cover. *(proposal)*
- Check (part B's tooling) also reports a district whose `pages` match no page, and a page that no district covers. *(proposal)*

## 2. The status view

The screen has four parts, as in the mockup:

```
┌──────────────────────── top bar: project · meters · Books ───────────────────────┐
│ left HUD          │                                         │ right HUD          │
│ status lists      │      isometric map, markers on top      │ agent chats        │
│                   │                                         │ "pointing at …"    │
└───────────────────┴─────────────────────────────────────────┴────────────────────┘
```

- **The top bar** shows the project's name, one meter per status with its count, and **Books**. Clicking a meter hides or shows that status's markers. *(proposal)*
- **The map** fills the middle. Districts are blocks; Jam's own parts are one color, the books another, and outside systems are grey and low. The `links` are dashed lines between districts. *(proposal)*
- **Markers** stand on each district's top, one per ticket: a pin for blocked, in progress, ready, and needs planning, each in its own color, and a small dot for done. In-progress pins pulse. *(proposal)*
- **The left HUD** lists the tickets by status, in the order of the morning: done, in progress, ready, blocked, needs planning. Hovering a row highlights its marker. A blocked row shows what it waits on, in the same line. *(proposal)*
- **The right HUD** holds the standing agents' chats as tabs: the editor, the PM, and the reviewer. Each message you send carries what you're pointing at: the last district or ticket you clicked. *(user: chats on this screen; the pointing is the book-as-home design's "each conversation can point at a passage")*

**The statuses** come from the tracker *(proposal)*:

| Status | Rule |
|---|---|
| Done | completed in the last 48 hours |
| In progress | started or in review, and not blocked |
| Ready | in the ready state, and not blocked |
| Blocked | any open blocker, whatever its own state |
| Needs planning | in the backlog |

The view shows the whole team's tickets, not only those with a `dispatch:` label, because planning is about tickets that aren't ready yet. Canceled tickets don't show. A ticket waiting for a person's answer (the needs-input state) counts as blocked, and waits on "an answer from" its owner. *(proposal: the builder check's call)*

**Drill-in.** Clicking a district zooms the camera onto it and opens a window with its tickets by status and the book pages they touch, each linking into the spec board. *(user: drill-in and links to issues and book sections)* Clicking a marker opens its ticket's card: the title, the state, the district, what it waits on, its book pages, and **Open in Linear** and **Ask the editor**. Windows float, and you drag them by their title bar, as the donuts workbench does. Clicking empty ground zooms back out. *(proposal)*

## 3. Blockers

A blocked ticket shows, on its row and its card, each open blocker with its state *(user: visibility)*.
A blocker can live outside the project: COV-586 waits on AET-66, in the process team.
The blocked ticket stays on its own district.
Its outside blocker is drawn too, on the district whose `teams` names that team, such as *Process (jam-config)* for Jam, so the picture shows where the wait is. *(proposal)*
For the GitHub and GitLab trackers, a blocker in another repository shows only if the tracker reports it; the view doesn't search other repositories. *(proposal)*
The view doesn't offer to clear a blocker. *(user)*

## 4. Where the data comes from

*(proposal)*

- **Tickets and blockers:** the tracker, through the connection the Requisitioner already holds for the project. That connection lists only ready tickets today, so the view needs new queries per tracker: the team's open and recently completed tickets, and their blocking relations.
- **The map and the book pages:** `metafore/map.yml` and `metafore/books/` on the project's `main`.
- **Chats:** the project's standing sessions, through intercom, as the Jam app reads them today. Each tab is your direct conversation with one standing session, the same conversation the Inbox shows. What you're pointing at goes into the message as a line with a link to the ticket or district, so agents need no change to read it; a structured field can come later. *(proposal: the builder check's call)*
- **Freshness:** the view refreshes on the app's live signal stream, as the Inbox does.

## What's left to the builder

- The rendering: SVG, as in the mockup, or canvas or WebGL; and how a busy district shows dozens of markers.
- The exact URL of the view in the Jam app, and how a project with no `metafore/map.yml` shows (a flat list, or a one-district map).
- How the tracker's state names map to the five statuses for a tracker other than Linear.
