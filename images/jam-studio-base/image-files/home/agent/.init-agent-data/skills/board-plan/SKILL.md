---
name: board-plan
description: Use when decomposing an issue into dispatchable, session-sized sub-issues (or sizing a single issue) and moving them to the ready state so Jam's Requisitioner picks them up. This is the "turn a plan into tickets a session implements — do NOT implement it here" exit ramp of a planning session.
---

# board-plan

Take an issue and make it — or its parts — **dispatchable**: each unit sized for
one ticket session, in the right lane, and in the ready state. You plan; ticket
sessions build. You write no feature code here.

## Learn which board the project uses first

As in board-intake, your session tells you which board holds the project's work:

- **Jam's own units** — your session has the `item_create`, `item_edit`,
  `item_move`, `item_read`, and `item_list` tools, and your context names a key
  prefix, not a tracker. Read and write units only with those tools — never the
  Linear MCP or API, or `gh` issues. The ready state is status `todo`; the
  statuses are Jam's (`backlog`, `todo`, `in-progress`, `in-review`,
  `needs-input`, `blocked`, `done`, `canceled`).
- **A tracker** (until the project's cutover) — the tracker (a Linear team or a
  GitHub repo), its state names, and the `class:` and `dispatch:` label prefixes
  come from your session context (the Project layer) or the ticket. Read and
  write the board through your session's connections (the Linear MCP or API, or
  `gh` for GitHub Issues).

If neither your context nor the ticket names a key prefix or a tracker, ask a
human; never guess.

## How dispatch works

Jam's Requisitioner picks up ready work in the autonomous lane. It claims each
issue (ready → in-progress) and raises one ticket session per issue, with the
issue as the session's brief. An issue with an unfinished blocker is not
dispatchable.

- **Jam's units:** it dispatches units with lane `autonomous` and status
  `todo` whose blockers are all `done` (a `canceled` blocker still blocks).
  Record blockers in the unit's `blockers` field. It also holds a unit while
  its own spec, or the spec of any unit over it, is draft or proposed.
- **A tracker:** it polls for issues in the ready state that carry a
  `dispatch:` label. Record blockers as Linear blocking relations, or as
  `Depends on #N` in a GitHub issue body.

## Size each unit for one ticket session

A ticket session does one thing and opens **one PR** (branch-first, never the
default branch). So each dispatchable issue must be:

- **One PR's worth** — a change a competent implementer finishes and tests in a
  single focused run. Needs more than one PR? Split it.
- **Self-contained** — carries its own What to do / Constraints / Definition of
  done (the board-intake shape). A session sees only the issue, no chat context.
- **Independently mergeable** where you can — minimize cross-issue ordering; record
  genuine dependencies as blockers.

## Decompose

- **Single session-sized issue** → size-check it, ensure it's in the intake
  shape, set its lane, move it to the ready state. Done.
- **Larger issue / epic** → keep it as the tracking parent (leave it out of the
  ready state); create a sub-issue per session-sized unit, each in the intake
  shape, each in its lane and moved to ready. Add blockers for real ordering.
  - **Jam's units:** `item_create` each one with `parent` set to the parent's
    key, its `lane`, `blockers` (unit keys) where needed, and `status: todo`;
    or create them in `backlog` and `item_move` each to `todo` once all exist.
    Fix a unit you already made with `item_edit` (`add_blockers` adds blockers
    without restating the list). A unit already in `todo` can be raised before
    you add its blockers: move it to `backlog` first, or give each unit its
    blockers before it reaches `todo`.
  - **A tracker:** create sub-issues of the parent, label them, and move them
    to the ready state.

Pick the **lane** for each unit:

- **Autonomous** — a self-contained unit a session finishes alone. Use this
  whenever the issue's contract is complete enough to execute with **no human
  in the loop**; Jam's Requisitioner picks it up from the ready state.
  - **Jam's units:** lane `autonomous`.
  - **A tracker:** a `dispatch:` label (any `dispatch:*` works; Jam checks only
    presence, so use the project's existing one).
- **Attended** — a unit that wants a human in the loop (UX/design choices,
  exploratory or judgment-heavy work, or anything you'd want to supervise). The
  **board-attend** loop works these from the ready state in an interactive
  session, and Jam never raises them.
  - **Jam's units:** lane `attended`.
  - **A tracker:** `class:attended` and **no** `dispatch:` label.

A unit of Jam's with no lane is picked up by nothing; leave the tracking parent
that way.

Keep separation of duties: the session that implements an issue should not be
the one that reviews its PR. (In the attended lane the human present is the
reviewer — the board-attend loop stops at the in-review state and never merges.)

## Hand off to dispatch

Once the ready issues exist in their lanes, Jam's Requisitioner picks up the
autonomous ones on its next pass, and the board-attend loop takes the attended
ones. You are done — do not implement. Post the list of unit keys (Jam's units)
or issue URLs (a tracker).
