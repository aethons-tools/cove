---
summary: The per-project Requisitioner config — the `requisitioner` block in `project.yml` (Linear, GitHub Issues or GitLab Issues) and its validation, the serve config's Jam-wide `runtime.dispatch` block, a connection's `webhook-cred`, how a change to a block applies with no restart, and how the old `runtime.requisitioner` block maps onto a project.
read_when: You are writing or changing a project's `requisitioner` block, setting `runtime.dispatch` or a connection's `webhook-cred`, a config plan refused a requisitioner block, or serve refused the old `runtime.requisitioner` block beside a project's.
owns: the `requisitioner` block in `project.yml` and its validation, the `runtime.dispatch` block, a connection's `webhook-cred`, and the mapping of the deprecated `runtime.requisitioner` block onto its project
prereqs: requisitioner.md for what each project's Requisitioner does; projects.md for `project.yml`; config-git.md for how the config repo applies
tier: leaf
updated: 2026-12-14
---

# Requisitioner config

Jam runs **one Requisitioner per project** that sets one up:
a `requisitioner` block in the project's `project.yml`
([requisitioner](requisitioner.md)).
Omit it and Jam runs no intake for that project.

## How a change applies

The config follower applies a change within a minute
([config-git](config-git.md);
it logs `requisitioner: project block applied`),
and serve reads the blocks from its store right after each apply
and every 15 seconds,
with no restart:

* A new block starts that project's Requisitioner
  (`requisitioner: resident`), which polls at once.
* A changed block is used from its next poll:
  its role, cap, and poll interval,
  and its connection's tracker adapter, shared with every block that names the connection
  ([tracker-adapters](tracker-adapters.md)), starts a resync when its tracker scope or connection changed ([the resync](tracker-adapters.md#the-resync)).
  A connection's adapter starts when a block first names it.
  It keeps running for a removed block until that block's last ticket session ends:
  it still pushes those sessions' reports and blocks to the block's scope, and its PR watcher still runs.
  The removed block's scope keeps only the units already in its project,
  and only while no running block reads that scope;
  when another project's block takes the scope over, the units move to that block at once.
  No unit moves into a removed block's project or is created there:
  a unit that leaves a running block's scope, or whose removed block's sessions have all ended, goes out of scope.
  When no block names the connection and the last of those sessions has ended,
  the adapter runs its last resync, for at most 10 minutes, and stops ([the resync](tracker-adapters.md#the-resync)).
  Its tracker relay restarts when its tracker or poll interval changed.
* A removed block stops raising,
  and so does a block whose project is removed
  or whose role is no longer in the project
  (`requisitioner: stopped`; a missing role is logged once,
  and the block runs again once the role is back).
  A poll under way claims no further tickets;
  a ticket it already claimed is raised,
  or moved to Needs Input if the raise fails.
  Sessions already raised keep running,
  and Jam keeps their project's tracker open for `report` and wake-on
  until the last of them ends.

A block whose connection or credential can't be resolved
keeps serve from starting;
one the follower applies later is logged,
and the project keeps its last good block (or runs none)
until the block changes.

## The `requisitioner` block in `project.yml`

Add a `requisitioner` block to a project's `projects/<p>/project.yml`
in the config repo
([projects](projects.md)).
The fields are the old block's
without `project`
and without the wake and escalation fallbacks:

```yaml
# projects/donuts/project.yml
requisitioner:
  role: jam-go              # required—a role in this project; raised coves get it (must grant anthropic + git)
  max-concurrent: 3         # required, > 0—this project's cap (the role's roster max-ephemeral wins when set)
  poll-interval: 30s        # optional; defaults to 30s
  connection: linear-don    # a connection of the tracker's kind, `linear`, `github` or `gitlab` (connections/linear-don.yml: service: linear, cred: linear-don-bot)
  pull-requests: gh-donuts  # optional; a `github` or `gitlab` connection the PR watcher reads units' pull requests with (unset: a GitHub or GitLab tracker's own connection; a Linear tracker has no PR watcher)
  linear:                   # the Linear team + lifecycle-state map
    team: DON
    class-label-prefix: "class:"
    dispatch-label-prefix: "dispatch:"   # only issues carrying a dispatch:* label are raised (default: dispatch:)
    states: { ready: "Todo", in-progress: "In Progress", in-review: "In Review", done: "Done", needs-input: "Needs Input", blocked: "Blocked" }
```

A GitHub Issues block sets `github:` instead,
with the same fields as the old block's
([GitHub Issues](requisitioner-trackers.md#github-issues-github)):
`repo: owner/name` and its five status labels.

A GitLab Issues block sets `gitlab:` on a `gitlab` connection
([GitLab Issues](requisitioner-trackers.md#gitlab-issues-gitlab)).
It holds `url` (optional, default `https://gitlab.com`), `project` (the full path, `acme/sub/donuts`),
the two label prefixes, and five status labels in `states`, as GitHub's: a closed issue is done.
Its ticket keys are the lowercased path and the issue `iid`, `acme/sub/donuts#12`.

### Validation

The config plan refuses a block that breaks a rule here,
naming the project's file and the field
(for example, `projects/donuts/project.yml: requisitioner.role: ops is not a role of project donuts`),
and the follower keeps the last good config
([config-plan](config-plan.md)).
Jam checks every project's block on every plan,
changed or not,
so a role, connection, or credential a block needs
can't be removed from under it.

* `role` and `connection` are required, `max-concurrent` is > 0,
  and `poll-interval` is a positive duration.
* Set **exactly one** of `linear:`, `github:` or `gitlab:`.
  A Linear block needs its `team`;
  a GitHub block needs a valid `repo` and its five status labels;
  a GitLab block ([GitLab Issues](requisitioner-config.md)) a `project` of two or more segments (none empty, `.` or `..`),
  a valid `url` when set (no user, password, query or fragment), and its five status labels.
  Neither a Linear nor a GitHub block may carry the old `secrets:` map
  or its own `poll-interval`
  (set the block's `poll-interval`).
* `role` must be a role in the same project.
* The `connection` and `pull-requests` connections must exist
  and be of the right kind
  (the tracker's for `connection`, `github` or `gitlab` for `pull-requests`),
  and their credentials (`cred`, and `webhook-cred` when set)
  must be supplied by a [secret store](secret-stores.md).
  A connection a block names can't be deleted.
* **One tracker, one project.** No two projects may name the same Linear team,
  the same GitHub repo, or the same GitLab project on one host (case-insensitive),
  whatever the connection:
  both would claim the same tickets.

Two projects may share a connection
(one Linear workspace, two teams).

## A connection's `webhook-cred`

A tracker connection may name the credential that holds its webhooks' signing secret
(a `gitlab` connection's: the secret token GitLab sends in `X-Gitlab-Token`):

```yaml
# connections/linear-don.yml
kind: connection
version: 1
service: linear
cred: linear-don-bot
webhook-cred: linear-don-hook
```

The config plan refuses a `webhook-cred`
that no [secret store](secret-stores.md) supplies.
Serve resolves it when it starts the connection
and checks webhooks to Jam's own route with it
([requisitioner](requisitioner.md#webhooks-and-the-backstop-poll)).
A `github` or `gitlab` connection named as `pull-requests` may set one too.
Blocks whose GitLab tracker uses the same `gitlab` connection MUST agree on its `gitlab.url`;
a `gitlab` connection that blocks name only as `pull-requests` is on `https://gitlab.com`.
A `gitlab` connection's is checked the same way ([GitLab Issues](requisitioner-config.md)).
With a [signal hub](signal-hub.md),
the receiver holds the secret, under the connection's name,
and Jam needs `webhook-cred` only if webhooks also come to its own route.

## Config (`runtime.dispatch`)

The serve config holds what is Jam-wide
(see [](serve.md)):

```yaml
runtime:
  dispatch:
    max-concurrent: 8         # optional—the Jam-wide cap on ticket sessions, > 0; unset: none
    backstop-interval: 10m    # optional—the poll interval while a tracker's webhooks are healthy; defaults to 10m
    resync-interval: 6h       # optional—how often each tracker adapter resyncs; defaults to 6h
```

Serve refuses to start on a `max-concurrent` of 0 or less,
or a `backstop-interval` or `resync-interval` that isn't a positive duration.
Each tracker adapter uses `resync-interval` ([the resync](tracker-adapters.md#the-resync)).
Each Requisitioner uses `backstop-interval`
([requisitioner](requisitioner.md#webhooks-and-the-backstop-poll));
`max-concurrent` caps the ticket sessions (ephemeral reservations) running across every project,
on top of each project's own cap ([requisitioner](requisitioner.md), the **Cap** step);
standing and personal sessions don't count.
A project's Dispatch status shows it beside the project's count (`jam_wide`: `running` of `cap`).

## The old `runtime.requisitioner` block

A serve config's `runtime.requisitioner` block still works as before,
with a warning:
Jam reads it as the `requisitioner` block of its `project`
(`default` when unset),
with the same fields.
Like a project's block, it stops with no restart
when a config removes its project or its role
([How a change applies](#how-a-change-applies)).
A project created again under the same name
picks it up only when serve restarts.
Serve refuses to start when that project's `project.yml` also has a block
(`runtime.requisitioner: project "<p>" sets its own requisitioner; remove one`).
To move, copy the block into the project's `project.yml`
without its `project` field,
let the follower apply it,
and remove it from the serve config.
The block's `wake-poll-interval`, `warm-timeout` and `escalation-poll-interval`
stay fallbacks for `runtime.wake` and `runtime.escalation-poll-interval` as before
([wake-on](wake-on.md), [escalation](escalation.md));
the per-project block has no such fields.
