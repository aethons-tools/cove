---
name: board-attend
description: Use when you want an interactive session to continuously pull and work this project's attended board tickets (lane `attended` on Jam's own units, or labeled `class:attended` on a tracker), with you in the loop — the attended, human-supervised counterpart to Jam's autonomous Requisitioner. Triggers: "work my attended queue", "loop over the attended tickets", "run an interactive agent that finds and works class:attended work while I supervise". Run it under `/loop`.
---

# board-attend

Continuously work the board's **attended** queue in an interactive session, one
ticket at a time, with the user present. Each iteration claims one ready
attended ticket and carries it to a PR; `/loop` repeats the iteration.

This is the **attended** counterpart to Jam's Requisitioner: the Requisitioner
raises ticket sessions only for ready work in the autonomous lane (a unit with
lane `autonomous`, or a tracker issue with a `dispatch:` label), so attended
tickets are never raised, and the two paths share the board without colliding
on work. You plan nothing new here and file nothing new here — you *work*
tickets that already exist.

## Learn which board the project uses first

As in the other `board-*` skills, your session tells you which board holds the
project's work:

- **Jam's own units** — your session has the `item_create`, `item_edit`,
  `item_move`, `item_read`, and `item_list` tools, and your context names a key
  prefix, not a tracker. Read and write units only with those tools — never the
  Linear MCP or API, or `gh` issues. The statuses are Jam's: `todo` is ready,
  then `in-progress`, `in-review`, `needs-input`, `blocked`, `done`.
- **A tracker** (until the project's cutover) — learn the tracker (a Linear team
  or a GitHub repo), the real state names (ready, in-progress, in-review,
  needs-input, blocked, done) and the `class:` / `dispatch:` label prefixes from
  your session context (the Project layer) or the ticket. Do all board
  reads/writes through your session's connections (the Linear MCP or API, or
  `gh` for GitHub Issues).

If neither your context nor the ticket names a key prefix or a tracker, ask a
human; never guess.

## Each iteration works one attended ticket

1. **Find the next ticket.** Skip any with an unfinished blocker — the same
   "ready = workable now" rule the Requisitioner uses. Pick by priority, then
   oldest.
   - **Jam's units:** `item_list(status: todo, lane: attended)`, then
     `item_read` each candidate and skip it unless every unit in its
     `blockers` is `done` (a `canceled` blocker still blocks). Priority `1` is
     urgent, `4` low, `0` none.
   - **A tracker:** query for issues in the ready state carrying the
     `class:attended` label and **no** `dispatch:` label. Skip any with a
     Linear blocking relation, or a GitHub `Depends on #N`, whose blocker isn't
     done.
2. **Nothing ready → stop this iteration.** Say so plainly and let `/loop` wait
   for the next tick. Do not invent work or pull a non-attended ticket.
3. **Claim it, then announce.** Move the ticket ready → in-progress
   (Jam's units: `item_move(key, in-progress)`) and tell the user which one you
   took, with its key or link — you don't need to wait for their go-ahead first;
   claiming is what makes you the single writer, and the conversation happens
   while you work it (step 5). (A collision with another attender is possible
   and accepted for now; claiming first just narrows the window.)
4. **Start clean from `main`.** `git checkout main`, pull, then cut a fresh
   branch. Attended work always starts from an up-to-date `main`.
5. **Work it with the user, via board-execute.** Use the **board-execute** skill
   (collaborator entry). An attended ticket is the sanctioned scope for
   *supervised* interactive work — including feature/greenfield work — because a
   human is in the loop. When something is unclear or blocked, **ask the user
   inline and continue**; do not park the ticket in needs-input.
6. **Finish at in-review.** Open the PR against `main` via `gh` or your
   connection, link it on the ticket, and move it in-progress → in-review.
   On Jam's units, do both at once: `item_move(key, in-review, note: <PR URL>)`
   posts the note to the unit's work log with the move. **Stop there** — never
   merge and never move to done. The human reviews and merges, so review stays
   independent of the hand that wrote the change.
7. **Loop** to the next ticket.

## Deliberately unlike the autonomous path

- **Needs-input is resolved by asking you**, not by parking the ticket.
- **No reaper** — Jam does not release a stale claim you made; you manage it.
- **Collision on claim is accepted** for now; the claim narrows but doesn't close
  the window.
- **You are the reviewer** — the loop ends at in-review, never done.

## Launch

Run in an interactive collaborator session:

```
claude "/loop board-attend"
```

The loop only advances while the session is attended — which is the point: a
human is present to answer, steer, and review. When you hit a wall you can't
resolve with the user, stop and surface it; don't thrash or silently widen scope.
