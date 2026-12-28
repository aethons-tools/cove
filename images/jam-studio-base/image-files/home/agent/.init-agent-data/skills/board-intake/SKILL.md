---
name: board-intake
description: Use when turning a raw idea, bug report, or feature request into ONE well-formed issue on this project's board (Jam's own units of work, or a Linear or GitHub Issues tracker) — captured in the house task shape (what to do / constraints / definition-of-done → a PR) so a ticket session can pick it up. Use it whenever you're about to "file a ticket", "add this to the board", or "open an issue" for this project.
---

# board-intake

Turn an idea into one crisp, self-contained issue. You capture *intent and
shape*, never implementation. Sizing and dispatch belong to board-plan; here you
produce a well-formed issue it (or a ticket session) can act on.

## Learn which board the project uses first

The board is not configured in a workspace file. A project's work lives in one
of two places, and your session tells you which:

- **Jam's own units** — your session has the `item_create`, `item_edit`,
  `item_move`, `item_read`, and `item_list` tools, and your session context (the
  Project layer) names a key prefix (such as `COV`), not a tracker. Read and
  write units only with those tools — never the Linear MCP or API, or `gh`
  issues. A unit's status is one of Jam's: `backlog`, `todo`, `in-progress`,
  `in-review`, `needs-input`, `blocked`, `done`, `canceled`. How it is picked up
  is its **lane**: `autonomous` (Jam's Requisitioner dispatches it), `attended`
  (the **board-attend** loop works it), or none (nothing picks it up).
- **A tracker** (until the project's cutover to Jam's units) — an operator
  configures Jam's Requisitioner with one tracker (a Linear team or a GitHub
  repo), its state names, and two label prefixes: `class:` (Jam parses it into
  the brief; it does not gate on it) and `dispatch:` (opts an issue into
  autonomous dispatch). You learn the team or repo and the real state names
  (ready, in-progress, in-review, done, needs-input, blocked) from your session
  context (the Project layer) or from the ticket itself. Do all board reads and
  writes through your session's connections: the Linear MCP or API for Linear,
  `gh` for GitHub Issues.

If neither your context nor the ticket names a key prefix or a tracker, ask a
human. Never guess a team, repo, state, or label.

## Shape the issue (the house form)

One issue = one outcome. Title: imperative and specific ("Add X", "Fix Y in Z").
Body — exactly these three sections:

- **What to do** — the concrete change, in a few sentences. Enough that a fresh
  session with zero chat context can act on it alone.
- **Constraints** — what to touch and, especially, what NOT to ("add only the new
  file", "don't modify existing tests/config", "no new dependencies"). This is
  your main lever for keeping a run small and safe.
- **Definition of done** — the observable end state, always ending in **a pull
  request against the repo's main branch** (one PR per issue). Say how to verify
  (tests pass, etc.).

Keep it minimal and unambiguous: a ticket session treats the issue as its whole
contract and does exactly what it says.

## File it

1. Create the issue in the **backlog/default** state — NOT the ready state.
   Intake produces a shaped issue; promoting it to dispatchable is board-plan's
   job.
   - **Jam's units:** `item_create(title, body)`; a new unit is `backlog`
     unless you give a `status`. Add `parent` (the parent unit's key) when it
     belongs under one, and `blockers` (unit keys) for work that must land
     first. When it waits on a specific person or standing session rather than
     a ticket session, set `owner` (`user:<name>` or `session:<name>`) — not an
     `owner:` label.
   - **A tracker:** create it on the project's team or repo in its backlog or
     default state.
2. **Fast path** (only if the request is already a single session-sized unit —
   one PR's worth, no decomposition): you may pick its lane and move it to the
   ready state yourself. Choose autonomous for work Jam's Requisitioner raises
   into a ticket session, or attended for supervised work the **board-attend**
   loop runs.
   - **Jam's units:** set `lane` to `autonomous` or `attended` and the status
     to `todo` — either in the `item_create` call, or afterwards with
     `item_edit` (the key, with `lane` in `fields`) and `item_move(key, todo)`.
   - **A tracker:** add a `dispatch:` label (any `dispatch:*` works; Jam checks
     only that one is present, so use the project's existing one) for
     autonomous, or `class:attended` for attended, and move it to the ready
     state.

   Otherwise, hand off — tell the user it's ready for **board-plan**.
3. Post the issue back: the unit's key (Jam's units) or the issue URL (a
   tracker).

You implement nothing here. If the idea is large or fuzzy, file the shaped issue
and route to board-plan.
