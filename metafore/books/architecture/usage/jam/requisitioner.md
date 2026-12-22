---
summary: The Requisitioner — the loop that raises a managed cove for each ready unit of work in Jam's store, one Requisitioner per project that sets one up, bounded by a concurrency cap, with a pass on each `unit` signal and a backstop poll. Covers the flow (list ready units, holding back a unit whose parent unit's request isn't approved → claim by a conditional append → raise), the elastic-raise-under-a-cap model, and tracker webhooks with the backstop poll.
read_when: You are enabling or operating Jam's automatic intake — having it raise a managed studio for each ready unit of work its tracker adapter imports (Linear, GitHub Issues or GitLab Issues) — or tuning its concurrency cap and poll interval, or setting up tracker webhooks, or asking why a ready ticket wasn't raised (among the reasons, its parent unit's request is `draft` or `proposed`).
owns: the operator-facing Requisitioner story — the flow over Jam's units (list ready, holding back a unit whose parent unit's request is `draft` or `proposed` → claim by appending `unit.claimed` while the unit's stream is unchanged → raise), the pass on each `unit` signal and the poll, the concurrency-cap model, and webhook nudges, as signal-hub signals, with the backstop poll. Does NOT own the `runtime.requisitioner` block and the trackers' specifics (requisitioner-trackers.md), a project's `requisitioner` block (requisitioner-config.md), the units' state (work-unit-stream.md), or a request's lifecycle (books-lifecycle.md).
prereqs: coves.md for what a raised managed studio does (the supervisor + Launcher own its lifecycle); studio-managers.md for the Studio Manager a raised studio needs; roster.md for the role tickets are raised for
tier: leaf
updated: 2026-12-22
---

# The Requisitioner

The **Requisitioner** is an always-on loop inside `jam serve` that
turns ready units of work into managed-cove raises—the automatic counterpart
to `jam studio raise` ([coves](coves.md)); the supervisor + Launcher
own everything after the raise (run → report → teardown).
Jam runs **one Requisitioner per project** that sets one up—a `requisitioner` block in its `project.yml`
([requisitioner-config](requisitioner-config.md)), `runtime.requisitioner` counting as its project's—each with its own tracker, role, cap, and poll.
It reads the units' state ([](work-unit-stream.md)),
and calls its tracker only through the adapter, to read a raised session's comments for its brief:
a claim, a raise failure, a session's `report`, and wake-on's block of an unfinished ticket are events on the unit,
which its tracker adapter pushes to the tracker ([](tracker-adapters.md#the-outbox)).

## The flow (per poll)

1. **List ready**—list the project's units (`UnitStore.List`) whose `status` is `ready`,
   that aren't reference units or `gone`, whose `ref` is on the block's connection and in its tracker scope,
   whose blockers are all satisfied, that isn't `held`,
   and whose parent unit's request, if it has one, isn't `draft` or `proposed`
   ([the state](work-unit-stream.md#the-state)).
   On Linear, the list is in **priority order**, and the Requisitioner claims ready units in that order:
   Urgent, High, Medium, Low, then No priority, the oldest issue first within a priority.
   GitHub and GitLab issues have no priority field, so their units are oldest first.
2. **Gate on the dispatch label**—skip any unit whose `dispatch` is false:
   its issue carries no label matching `dispatch-label-prefix` (default `dispatch:`).
   Only tickets explicitly tagged for dispatch are worked; an unlabeled READY backlog is left
   alone. Presence-only—the value after the prefix is unused.
3. **Dedup**—skip any unit with a claim (released when its session ends, when the raise fails, or when a pass finds it lost), or a live or recovering session on it
   (an Instance whose unit is the ticket), so a ticket is never raised twice. Each dispatch
   starts a new session (a minted `ses_…` id): a re-dispatch after the earlier
   one ended does not inherit its inbox.
4. **Cap**—ask Jam's Allocator for an ephemeral reservation; stop raising
   once it denies; the rest (on Linear, the lower-priority units) wait for the next pass. A raise needs room under both caps:
   the project's—the role's roster `max-ephemeral`
   ([Roles](roster.md#roles)), falling back to `max-concurrent` when the role
   sets none—and the Jam-wide one, `runtime.dispatch.max-concurrent`: ticket sessions
   running at once across every project (unset, there is none;
   [requisitioner-config](requisitioner-config.md#config-runtimedispatch)).
   Both counts are durable (the Postgres allocation ledger, else the
   Instance registry—see [](serve.md)), so the caps hold across a
   Jam restart. When the Jam-wide cap is reached, every project's ready units wait;
   the next free slot goes to whichever Requisitioner asks first. There is no fair share
   between projects: give a project a smaller cap of its own to keep it from taking every slot.
5. **Claim**—append `unit.claimed`, with the block's `role`, _before_ raising,
   only while the unit's stream is still where the list read it (`UnitStore.AppendAt`),
   so a crash between claim and raise leaves the unit claimed (recoverable), never
   double-raised, and the claim drops it from the next list.
   The adapter moves the issue to IN PROGRESS from the outbox.
6. **Raise**—set the session's starting [mission](intercom.md#what-the-tools-do) and its `UnitTitle` (the rail's [Work](rail-api.md#sections) row) to the unit's title, and its `UnitURL` to the issue's page, then build the prompt (the unit's title and body, its issue's comments read through the adapter (`Adapter.Comments`), and the turn-end protocol: own the
   branch and PR through merge, keep the ticket current with `report`, `end` only
   once the work has landed, and wait for people rather than exit when stuck—
   see [Reporting a ticket](turn-end.md#reporting-a-ticket)) and call the supervisor's raise
   with the block's `role`, the block's project, `unit = <ticket key>` (`AET-42`; GitHub
   `owner/repo#<n>`; GitLab `group/project#<iid>`), and `UnitID`, the unit's `wrk_` id, which the session's report, own-ticket checks, log, and teardown resolve the unit by ([identity](work-unit-stream.md#identity)). On a raise
   failure, the Requisitioner appends `raise.failed` with the raise error and the block's `role`,
   which moves the unit to NEEDS INPUT (surfaced, not silently retried),
   and the adapter comments the error, with the Requisitioner's project and role, and moves the issue.

The Requisitioner makes a pass on every `unit` [signal](signal-format.md) that names its project,
and at its `poll-interval` in case it missed one.
A pass reads Jam's store, and the adapter only for the comments of a unit it raises.

## The model: elastic raise under a cap

Studios are **ephemeral, one per ticket**—each raised studio works one ticket
through merge and then ends itself—so there is no pool of idle actors to assign to; each ready ticket
is a fresh raise, bounded by `max-concurrent`. The units' state, which the tracker's READY column feeds, is the durable queue; the Requisitioner is the bounded consumer. This is the middle ground
between the old single-task dispatcher and raising without bound.

## Config and the trackers

The deprecated `runtime.requisitioner` serve block, what each tracker (Linear, GitHub Issues, GitLab Issues) needs and how Jam treats it,
and the per-ticket dispatch opt-in are in [requisitioner-trackers](requisitioner-trackers.md).
A project's `requisitioner` block is in [requisitioner-config](requisitioner-config.md).

## Webhooks and the backstop poll

A tracker can push its changes to Jam instead of waiting for the next poll.
Its webhooks reach Jam as [signals](signal-hub.md):
through the signal hub's receiver, when Jam runs where the tracker can't reach it,
or through Jam's own route.
A signal is only a **nudge**:
a `github`, `linear` or `gitlab` signal on a connection
makes that connection's tracker adapter read the tracker's changes at once
([import](tracker-adapters.md#import)),
and the tracker relay's comment feed too.
The adapter's read is still the one path that reads the tracker,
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
  the GitHub repo's webhook (issues, issue comments, pull requests, pull request reviews, check suites, check runs, and statuses; media type `application/json`),
  or the GitLab project's webhook (issues events, comments, merge request events, and pipeline events, with the secret token set) at it,
  and, when the block's `pull-requests` names a connection, a webhook on each repository or project whose pull requests the [PR watcher](pr-watcher.md) reads
  at that connection's own route, `/hooks/tracker/<pull-requests connection>`, signed with its `webhook-cred`.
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
  the connection's adapter reads the tracker every `runtime.dispatch.backstop-interval`
  (default `10m`) instead of at the `poll-interval`,
  so a missed webhook is still picked up.
  A connection is healthy once a signal on it has arrived within the last `backstop-interval`;
  until then, and whenever one hasn't, the adapter reads at the shortest `poll-interval` of the blocks that name the connection.
  A Requisitioner's status reports its connection's webhooks as
  `off` (no `webhook-cred` and no Google Cloud hub), `healthy`, or `not heard from`.

## What each project's Requisitioner owns

Each project's Requisitioner brings its own tracker relay, carrying comments both ways on its project's tickets only ([intercom](intercom.md#enabling-it)).
The tracker adapters and PR watchers are per connection, shared by the projects that name it,
and each keeps a project's units to that project; a reference unit, which has no project, is shown to each project whose units it blocks ([](tracker-adapters.md)).
Jam resolves a session's ticket, its `work:` and `worker:` targets, a person's handle, and an unbound room by the project's tracker connection (its block's; with no Requisitioner anywhere, the store's Linear connection, else GitHub's); while some project has a tracker, a session in a project with none has no ticket.
A work log is keyed by `<connection>/<unit>` within its project, so two projects' tickets never share a log.

## Not yet (deferred)

* **Multiple Jam instances**—the Requisitioner is single-instance
  (the claim is a conditional append to the unit's stream, plus registry deduplication);
  multi-instance ticket-leasing is deferred.
* **Per-role/class caps.**
