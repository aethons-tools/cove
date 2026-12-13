---
summary: The Requisitioner — the poll loop that turns ready tracker tickets (Linear, GitHub Issues or GitLab Issues) into managed-cove raises, one per project that sets one up, bounded by a concurrency cap. Covers the flow, the `runtime.requisitioner` serve-config block, the elastic-raise-under-a-cap model, and webhooks with a backstop poll.
read_when: You are enabling or operating Jam's automatic intake — having it poll a tracker (Linear, GitHub Issues or GitLab Issues) and raise a managed studio per ready ticket — tuning its concurrency cap and poll interval, or setting up tracker webhooks.
owns: the operator-facing Requisitioner story — the poll→claim→raise flow, the `runtime.requisitioner` serve-config block, the concurrency-cap model, and webhook nudges, as signal-hub signals, with the backstop poll
prereqs: coves.md for what a raised managed studio does (the supervisor + Launcher own its lifecycle); studio-managers.md for the Studio Manager a raised studio needs; roster.md for the role tickets are raised for
tier: leaf
updated: 2026-12-13
---
# The Requisitioner

The **Requisitioner** is an always-on loop inside `jam serve` that
:mf-change[turns ready tracker tickets into managed-cove raises]{req=COV-719 id=8}—the automatic counterpart
to `jam studio raise` ([coves](coves.md)); the supervisor + Launcher
own everything after the raise (run → report → teardown).
Jam runs **one Requisitioner per project** that sets one up—a `requisitioner` block in its `project.yml`
([requisitioner-config](requisitioner-config.md)), `runtime.requisitioner` counting as its project's—each with its own tracker, role, cap, and poll.
:mf-change[A session's `report`, and wake-on's block of an unfinished ticket, go to its own project's tracker ([What each project's Requisitioner owns](#what-each-projects-requisitioner-owns)).]{req=COV-719 id=9}

## The flow (per poll)

:::mf-change{req=COV-719 id=10}

1. **List ready**—poll the tracker for issues in its READY state (GitHub: open
issues with the ready status label, pull requests never count; GitLab: open
issues with the ready status label).
The list is in **priority order**, and the Requisitioner claims ready issues in that order:
on Linear, Urgent, High, Medium, Low, then No priority, the oldest issue first within a priority.
On Linear, the poll reads every page of ready issues, up to 1,000 (40 pages of 25), before it sorts, so the order holds across pages;
past that cap it logs a warning, and the issues it did not read are not dispatched on that poll.
GitHub and GitLab issues have no priority field, so they keep the order the tracker lists them in
(GitHub's search order; GitLab's newest first).
2. **Gate on the dispatch label**—skip any issue that does _not_ carry a label
matching `dispatch-label-prefix` (default `dispatch:`). Only tickets
explicitly tagged for dispatch are worked; an unlabeled READY backlog is left
alone. Presence-only—the value after the prefix is unused.
3. **Dedup**—skip any issue that already has a live or recovering session on it (an Instance
whose unit is the ticket), so a ticket is never raised twice. Each dispatch
starts a new session (a minted `ses_…` id): a re-dispatch after the earlier
one ended does not inherit its inbox.
4. **Cap**—ask Jam's Allocator for an ephemeral reservation; stop raising
once it denies; the rest, the lower-priority issues, wait for the next poll. A raise needs room under both caps:
the project's—the role's roster `max-ephemeral`
([Roles](roster.md#roles)), falling back to `max-concurrent` when the role
sets none—and the Jam-wide one, `runtime.dispatch.max-concurrent`: ticket sessions
running at once across every project (unset, there is none;
[requisitioner-config](requisitioner-config.md#config-runtimedispatch)).
Both counts are durable (the Postgres allocation ledger, else the
Instance registry—see [](serve.md)), so the caps hold across a
Jam restart. When the Jam-wide cap is reached, every project's ready tickets wait;
the next free slot goes to whichever Requisitioner asks first. There is no fair share
between projects: give a project a smaller cap of its own to keep it from taking every slot.
5. **Claim**—transition the issue READY → IN PROGRESS _before_ raising, so a
crash between claim and raise leaves the ticket claimed (recoverable), never
double-raised. The transition also drops it from the next `ListReady`.
6. **Raise**—set the session's starting [mission](intercom.md#what-the-tools-do) and its `UnitTitle` (the rail's [Work](rail-api.md#sections) row) to the issue's title, and its `UnitURL` (the unit's [record](work-units.md)) to the issue's page, then build the prompt (the issue brief + the turn-end protocol: own the
branch and PR through merge, keep the ticket current with `report`, `end` only
once the work has landed, and wait for people rather than exit when stuck—
see [Reporting a ticket](turn-end.md#reporting-a-ticket)) and call the supervisor's raise
with the block's `role`, the block's project, and `unit = <ticket key>` (`AET-42`; GitHub
`owner/repo#<n>`; GitLab `group/project#<iid>`). On a raise
failure the issue is moved to NEEDS INPUT (surfaced, not silently retried), with a
comment that gives the raise error and the Requisitioner's project and role; a comment
that fails to post is logged, and the move still happens.

:::

## The model: elastic raise under a cap

Studios are **ephemeral, one per ticket**—each raised studio works one ticket
through merge and then ends itself—so there is no pool of idle actors to assign to; each ready ticket
is a fresh raise, bounded by `max-concurrent`. :mf-change[The tracker's READY column is the
durable queue]{req=COV-719 id=11}; the Requisitioner is the bounded consumer. This is the middle ground
between the old single-task dispatcher and raising without bound.

## Config (`runtime.requisitioner`)

A serve config's `runtime.requisitioner` block (see [](serve.md))
runs its project's Requisitioner, as a `project.yml` block does.
The block is deprecated:
serve warns that it is read as its project's `requisitioner` block,
and refuses to start when that project's `project.yml` sets one too
([the old block](requisitioner-config.md#the-old-runtimerequisitioner-block)). The Requisitioner needs a connected
[Studio Manager](studio-managers.md) to raise real studios
(without `runtime.studio-managers` it exercises intake only).

```yaml
runtime:
  requisitioner:
    role: worker              # required—role raised coves get (must grant anthropic + git)
    project: acme             # optional
    max-concurrent: 5         # required, > 0—the backpressure cap (fallback: the role's roster max-ephemeral wins when set)
    poll-interval: 30s        # optional; defaults to 30s
    connection: linear-acme   # a connection of the tracker's kind, `linear`, `github` or `gitlab` (`connections/linear-acme.yml` in the config repo: `service: linear`, `cred: linear-bot`); its credential is demanded in credentials.adoc, never inline here
    pull-requests: gh-acme    # optional; a `github` connection the PR watcher reads units' pull requests with (unset: a GitHub tracker's own connection; a Linear or GitLab tracker has no PR watcher)
    linear:                   # the Linear team + lifecycle-state map
      team: AET
      class-label-prefix: "class:"
      dispatch-label-prefix: "dispatch:"   # only issues carrying a dispatch:* label are raised (default: dispatch:)
      states: { ready: "Ready", in-progress: "In Progress", in-review: "In Review", done: "Done", needs-input: "Needs Input", blocked: "Blocked" }
```

Set **exactly one** of `linear:`, `github:` or `gitlab:`; serve refuses to start otherwise
(`runtime.requisitioner: set exactly one of linear, github or gitlab`). `poll-interval` falls back
to the tracker block's when unset (GitHub's; a Linear block's `poll-interval` is
not read).

The block also accepts `wake-poll-interval`, `wait-max` (deprecated and ignored),
and `warm-timeout` (the wake-on engine) and `escalation-poll-interval` (the escalation engine). These are now a
**fallback**: the matching `runtime.wake` field, or `runtime.escalation-poll-interval`,
wins when set—see [wake-on](wake-on.md) and
[escalation](escalation.md). The Requisitioner also brings the tracker relay (Linear or GitHub comments, GitLab notes), which
needs its tracker; the intercom itself (`/squawks`, wake-on, escalation, the Discord
relay) runs without a Requisitioner.
:mf-change[It also brings the PR watcher, which posts]{req=COV-719 id=34} the reviews, merge, and close of a unit's pull requests to its work log
([work-units](work-units.md#the-pr-watcher)).
Its token needs Pull requests read on the repos the units' pull requests are in.
Each open PR costs two GitHub calls a poll,
so many open PRs at a short `poll-interval` use a noticeable share of the token's hourly limit;
with a GitHub tracker, that's the tracker's own token.

### GitHub Issues (`github:`)

```yaml
runtime:
  requisitioner:
    role: worker
    max-concurrent: 5
    connection: gh-acme       # connections/gh-acme.yml in the config repo: service: github, cred: github-bot
    github:
      repo: acme/board        # owner/name
      class-label-prefix: "class:"
      dispatch-label-prefix: "dispatch:"   # default dispatch:
      states: { ready: "status:ready", in-progress: "status:in-progress", in-review: "status:in-review", needs-input: "status:needs-input", blocked: "status:blocked" }
```

* **States are status labels.** Jam keeps exactly one on an issue, and done
closes the issue (`states.done` is unused).
* **Blockers.** Blockers are `Depends on #N` / `Blocked by #N` in the body, in the
same repo; a cross-repo blocker is ignored with a warning.
* **Ticket keys and the token.** Ticket keys are `owner/repo#<n>`, on the
tracker's repo: a session whose unit names another repo has no ticket,
and a delivery there is skipped. The token needs
Issues read/write and Metadata read on the repo (a fine-grained PAT).
`tracker-token-cred` is Linear-only.
* **The relay.** The tracker relay carries the issue's comments both ways; what it
drops and how it waits out rate limits is in [intercom](intercom.md#enabling-it).

### GitLab Issues (`gitlab:`)

```yaml
runtime:
  requisitioner:
    role: worker
    max-concurrent: 5
    connection: gl-acme       # connections/gl-acme.yml in the config repo: service: gitlab, cred: gitlab-bot
    pull-requests: gh-acme    # optional; a github connection for the PR watcher (unset: none)
    gitlab:
      url: https://gitlab.example.com   # optional; default https://gitlab.com
      project: acme/sub/board # the project's full path
      class-label-prefix: "class:"
      dispatch-label-prefix: "dispatch:"   # default dispatch:
      states: { ready: "status::ready", in-progress: "status::in-progress", in-review: "status::in-review", needs-input: "status::needs-input", blocked: "status::blocked" }
```

* **States are status labels**, as on GitHub. Jam moves an issue between them
in one edit, adding the new label and removing the others,
so an open issue never carries two. Done closes the issue (`states.done` is unused).
* **Blockers.** Blockers are `Depends on #N` / `Blocked by #N` in the description,
in the same project; a cross-project blocker is ignored with a warning.
* **Ticket keys and the token.** Ticket keys are the project's lowercased path and the issue's `iid`,
`acme/sub/board#12`, on the tracker's project:
a session whose unit names another project has no ticket,
and a delivery there is skipped.
The token (a project or group access token, or a personal one) needs the `api` scope,
and a role that can edit issues (Reporter or higher).
`tracker-token-cred` is Linear-only.
* **The relay.** The tracker relay carries the issue's notes both ways.
Inbound, it reads the notes on each issue updated since its last poll,
skips system notes (label and state changes) and internal notes,
and drops Jam's own notes (by its username) and any bot user's
(an access token's bot, or a user GitLab marks as a bot; Jam looks each author up once).
* **Pull requests.** GitLab merge requests aren't watched.
`pull-requests` may name a `github` connection whose pull requests the PR watcher reads;
unset, there's no PR watcher.

The role must grant the `anthropic` and `git` destinations so the raised studio's
agent can reach them ([](roster.md)).

**Dispatch is opt-in per ticket.** Only issues in the READY state that _also_
carry a label matching `dispatch-label-prefix` (default `dispatch:`) are raised—
so pointing `states.ready` at a shared column (for example, `Todo`) does not sweep the
whole backlog into studios; tag the specific tickets with `dispatch:*`. The gate is
presence-only (any `dispatch:<anything>` counts). It is distinct from
`class-label-prefix`, which parses a handler _class_ but does not gate.

## Webhooks and the backstop poll

A tracker can push its changes to Jam instead of waiting for the next poll.
Its webhooks reach Jam as [signals](signal-hub.md):
through the signal hub's receiver, when Jam runs where the tracker can't reach it,
or through Jam's own route.
A signal is only a **nudge**:
a `github`, `linear` or `gitlab` signal on a connection
:mf-change[runs a poll at once for every Requisitioner on that connection
(and the tracker relay's comment feed).
The poll is still the one path that reads and claims tickets,]{req=COV-719 id=12}
so Jam trusts nothing in the signal beyond "something changed."

* **Through the hub.** Point the tracker's webhook at the receiver's `/hooks/<connection>`
([jam-hub/gcp](../jam-hub/gcp.md#point-the-webhooks-at-the-receiver)).
Jam needs no inbound route.
* **Jam's own route.** `POST /hooks/tracker/<connection>` (the connection's name),
on the listener that serves the Admin API;
the tracker must be able to reach it.
It needs no admin session: the signature (GitLab's token) is its only check.
It checks, reduces, and publishes the webhook as the receiver does ([signal-format](signal-format.md#from-a-webhook-to-a-signal)).
Point the Linear workspace's webhook (issues and comments),
the GitHub repo's webhook (issues, issue comments, and pull requests; media type `application/json`),
or the GitLab project's webhook (issues events and comments, with the secret token set) at it.
It answers **200**, **401** (bad or missing signature or token), **404** (unknown connection, or no `webhook-cred`), or **413** (over 5 MiB).
* **The secret.** GitLab signs nothing:
it sends its webhook's secret token as is, in `X-Gitlab-Token`,
and Jam compares that with the secret in constant time.
The connection names the secret:
`webhook-cred: <credential>` in `connections/<c>.yml`
([requisitioner-config](requisitioner-config.md#a-connections-webhook-cred)),
supplied by a [secret store](secret-stores.md) like any other;
serve resolves it when it starts the connection,
and refuses to start if it can't, or if the secret is empty.
The receiver holds the same secret under the connection's name;
with a hub, Jam needs `webhook-cred` only for its own route.
* **The backstop poll.** While a connection's signals are healthy,
:mf-change[each Requisitioner on it polls every `runtime.dispatch.backstop-interval`
(default `10m`) instead of its `poll-interval`,
so a missed webhook is still picked up.
A connection is healthy once a signal on it has arrived within the last `backstop-interval`;
until then, and whenever one hasn't, each polls at its `poll-interval`.]{req=COV-719 id=13}
A Requisitioner's status reports its connection's webhooks as
`off` (no `webhook-cred` and no Google Cloud hub), `healthy`, or `not heard from`.

## What each project's Requisitioner owns

:mf-change[Each project's Requisitioner brings its own tracker relay, carrying comments both ways on its project's tickets only ([intercom](intercom.md#enabling-it)), and its own PR watcher ([work-units](work-units.md#the-pr-watcher)).]{req=COV-719 id=14}
Jam resolves a session's ticket, its `work:` and `worker:` targets, a person's handle, and an unbound room by the project's tracker connection (its block's; with no Requisitioner anywhere, the store's Linear connection, else GitHub's); while some project has a tracker, a session in a project with none has no ticket.
A work log is keyed by `<connection>/<unit>` within its project, so two projects' tickets never share a log.

## Not yet (deferred)

:::mf-change{req=COV-719 id=15}

* **Outcome → tracker writeback**—a ticket stays IN PROGRESS after its studio
finishes; writing Done/Needs-Input back (with a result comment) on completion is
the next slice (it needs the studio's outcome propagated over the Attach stream).
* **Multiple Jam instances**—the Requisitioner is single-instance today (the
tracker-transition claim + registry deduplication); multi-instance ticket-leasing is
deferred.
* **Per-role/class caps.**

:::
