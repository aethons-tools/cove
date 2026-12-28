---
name: board-execute
description: The implementation procedure for a single board issue — used by a ticket session raised by Jam, and by a collaborator making a direct fix during review or troubleshooting. Make exactly the change the issue describes, keep it minimal, verify it, and end in one PR against main.
---

# board-execute

Implement one issue. Three entry points share this procedure:

- **Ticket session** (raised by Jam's Requisitioner): your prompt is the issue
  brief. You own the work end to end — clone or enter the repo, cut a fresh
  branch (branch first; never work on or push to the default branch), make the
  change, verify, push, and open the PR yourself, then see it through to merge.
  Keep the ticket current with `report(state, summary, pr?)` as its state
  changes (`in-progress`, `in-review` with the PR url, `needs-input`, `blocked`,
  `done`) — on Jam's own units too, a ticket session moves its unit with
  `report`, never `item_move`. Talk in your own session channel (`send`
  without `to`); `call_in` the people you need. Call `end` only once your work has landed (merged, or the
  PR handed off) and is reported — never end with work that is not pushed. While
  the PR is open, `alarm_set` a PR-watch alarm so you are woken for review
  comments, failing CI, or the merge instead of polling.
- **Collaborator direct fix** (interactive, during review/troubleshooting): you
  make a small fix in place and open/update the PR yourself with `gh` or your
  connection. Do this **only** for review/troubleshoot fixes — greenfield and
  feature work go through board-intake → board-plan → dispatch, not here.
- **Attended loop** (interactive, driven by **board-attend**): you work an
  attended ticket (lane `attended` on Jam's own units, `class:attended` on a
  tracker) with the user present. Because the work is *supervised*,
  feature/greenfield work is legitimate here — the review/troubleshoot-only limit
  above is for *unsupervised* collaborator fixes. board-attend owns the surrounding
  claim → start-from-`main` → PR → in-review flow; this skill is just the "make
  the change and verify" core.

Read and write the issue on the project's board: with the `item_read`,
`item_edit`, and `item_move` tools when your session has them and your context
names a key prefix (Jam's own units — never the Linear MCP or API, or `gh`
issues, for those), else through your session's connections to its tracker
(the Linear MCP or API, or `gh` for GitHub Issues). A ticket session reads the
issue but never moves it with `item_move`: it moves it with `report`.

## Procedure

1. **The issue is the whole contract.** Its What to do / Constraints / Definition
   of done are authoritative. Do exactly that — no more (honor the Constraints;
   don't touch what it says not to), no less.
2. **Branch first.** Start from an up-to-date `main` on a fresh branch.
3. **Make the change**, matching the repo's conventions and surrounding code. Use
   the repo's own sub-skills where they apply (e.g. test-driven-development).
4. **Verify** — run the project's tests and the issue's stated checks. It isn't
   done until they pass.
5. **Stay minimal and focused** — one issue, one PR's worth. Don't scope-creep into
   unrelated fixes you notice; capture those as new issues via board-intake.
6. **Finish**: push the branch and open the PR against main (one PR per issue),
   and link it on the issue. A ticket session reports `in-review` with the PR and
   follows it to merge. On Jam's own units, a collaborator making a direct fix
   links it by posting the PR URL to the unit's work log (`send` to
   `work:<key>`); in the attended loop, board-attend's move to in-review
   carries it.

## When you hit a wall

Don't guess or thrash, and don't exit. A ticket session calls
`report(needs-input, <the specific question or blocker, and what you tried>)`
(use `blocked` if it cannot proceed at all), says the same in its session
channel, `call_in`s whoever can help, and ends its turn to wait — its studio
and work stay alive, and escalation brings people to it. A human's reply wakes
it to resume. Otherwise comment on the issue and move it to the needs-input
state (Jam's own units: `item_move(key, needs-input, note: <the question>)`).
Never silently widen scope to route around a blocker.
