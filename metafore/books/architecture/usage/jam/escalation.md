---
summary: The escalation engine—a per-project, category-keyed ordered policy of human tiers + per-tier timeouts that messages people in a dm or group with a waiting session when it asks for a person, opt-in and independent of wake-on's reply/max-wait clock.
read_when: You want a waiting session that asked for a person to actively reach people instead of passively waiting—configuring ordered tiers of people to call in with per-tier timeouts, routing by block category, or operating/tuning the resident escalation engine.
owns: the per-project escalation policy (ordered human tiers + per-tier timeout, category-keyed via `EscalationByCategory`), when an escalation opens (needs-input or `escalate`), tiers as a dm or group, and the escalation notice with its work-log copy (immediate tier 0, advance-on-timeout, advance-on-empty-tier), the brokered `escalate(category)` tool, the `runtime.escalation-poll-interval` config, and where it is set (`escalation:` / `escalation-by-category:` in project.yml; `jam project escalation list`).
prereqs: intercom.md for the wake-on engine, the Waiting/suspend model, the dms, groups, and work logs escalation posts in, and the other brokered studio tools `escalate` sits alongside; comms-addressing.md for the Project members tiers resolve against
tier: leaf
updated: 2026-12-10
---

# Escalation (human tiers)

While a session is **Waiting** and has asked for a person, a separate resident
**escalation engine** can actively bring people in instead of leaving it to wait
passively. A **Project** opts in with an ordered **escalation policy**: tiers of
people, each with a timeout. Each tier
opens a `dm` between the session and the tier's one person,
or a `group` of the session and the tier's people,
and posts an escalation notice there. Tier 0 is called the moment the
session starts waiting, the next tier if nobody answers in time. It is opt-in—a
Project with no policy behaves exactly as before (see
[wake-on](wake-on.md)). Every kind of session
escalates: ticket, standing, personal, and manual.

## The policy: ordered tiers + per-tier timeout

A Project's `Escalation` is an ordered list of tiers, each `{Targets, Timeout}`.
`Targets` name people (`user:<name>` or `user:<usr_id>`; `human:<name>` is read as `user:`), resolved against the
same Project [members](project-members.md) used for addressed
`send(to=…)`. Tiers are
**people only**: a `channel:` or `session:` target (or anything malformed) in a tier is skipped
with a logged warning, never a hard failure. `Timeout` is how long the engine
waits after calling that tier in before moving to the next one.

## Categories: routing by block kind

A Project's escalation policy is **category-keyed**, additive over the single
preceding chain. `Project.Escalation` (the policy described earlier) is specifically
the **default/uncategorized** chain; `EscalationByCategory` maps a **free-form**
category name (for example `infra`, `ticket-blocked`, `code-architecture`) to its own
ordered tier chain, same `{Targets, Timeout}` shape. An unset category, an
unknown category, or a category with no configured chain all fall back to the
default chain—a cove-supplied category can only ever select among
operator-configured chains, never a recipient the operator didn't set up.

A studio declares its current block's category with the brokered **`escalate`**
tool (`escalate(category)`), one of the studio's [brokered intercom
tools](intercom.md#what-the-tools-do): Jam stamps
`Instance.EscalationCategory` on the caller's _own_ instance—self-scoped, like
`read`; there's no actor/target parameter. The category **persists** until the
studio re-declares it or the instance tears down—entering Waiting does not clear
it (only the per-tier state below resets there). Calling `escalate` also _asks for
a person_ until the session is next woken, which opens an escalation once it
waits (below). A session typically calls `escalate` before ending its turn, so the
category is set before Jam evaluates who to call in.

A project sets a chain per category under `escalation-by-category`—see
[Setting the policy](#setting-the-policy) below. Jam
**auto-detecting** a category itself (for example stamping `infra` on an egress-wall
denial or a `401`, without the studio calling `escalate`) is not implemented yet—
see [Not yet](#not-yet-deferred).

## When it opens: Waiting and asking for a person

Every turn ends in Waiting, so an escalation opens only when the waiting session
**asked for a person**: a ticket session's **`needs-input`**
[report](turn-end.md#reporting-a-ticket), **any** session's open
[ask](asks.md) (until its last one closes), or **any** session's `escalate` call
since it was last woken (a resume after background work, Holding, doesn't count as
a wake). A session that asked to `end`, or that is ending or gone, is never
escalated. Then:

1. **Tier 0 is called in immediately**, with no grace period. If you want a delay
   before the first nudge, give tier 0 a longer timeout—there is no separate
   pre-tier-0 wait.
2. If tier 0's timeout elapses with no reply, the engine calls in tier 1, and so on.
3. Once the **last** tier has been called in, the engine stops advancing—it does
   not loop, re-call, or tear the session down. No session is torn down for
   waiting; ending one nobody answers is the role's idle timeout's or an
   operator's call.

Each fresh Waiting-entry starts a new escalation from tier 0—the engine's
per-cove tier state resets whenever a studio re-enters Waiting.

## Two independent clocks

Escalation's per-tier timer and wake-on's clocks (the warm-timeout pause, the
role's idle timeout) are **independent**, run by two separate engines:

* **Escalation** only calls tiers in on a schedule; it never reads replies, never
  wakes a session, and never tears one down.
* **Wake-on** (see [wake-on](wake-on.md)) owns
  reply detection, waking, pausing, and the idle timeout—unchanged by escalation.

A person's answer—in the dm or group, on any surface, at _any_ tier—
wakes it like any other reply. Escalation has no reply handling of its own; the
two engines share only the `Activity == Waiting` gate.

## Delivery: a dm or group and an escalation notice

A tier's `user:` targets and the session make up a `dm` (one person) or a `group` (more).
Jam opens or reuses it,
and the session posts an **escalation notice** there.
For tier 0, it reads: `+Needs input from
worker-3 on ACME-7—called in alice, bob (escalation tier 0, infra)+`.
The notice reaches each person like any `dm` or `group` message:
on their Discord inbox when the project chats on Discord,
by Jam push, and in [`/app/user`](intercom-ui.md).
When the session works on a unit,
the session also posts the notice to the unit's work log
(created if it has none yet),
which the tracker relay mirrors as one comment on the issue.
The notice's id records the people it asked
(`escalate:<session>:<tier>:<nanos>:<usr>,<usr>…`, read by `jam.EscalationNoticeTargets`),
so push notifies each of them with the **Needs you** reason.
The work log's copy records nobody (`…:<nanos>:log:`),
so it notifies no one twice,
and the dm or group's notice takes no tracker @-mention fallback,
so the issue gets one comment.

Jam acts on the operator's policy here, so the comms access-graph
(`Scope.Addressing`) is not consulted. The notice is for people: it never wakes
another session. The engine needs no Requisitioner—it runs whenever Jam does.

## A mis-configured tier can't wedge a session

A tier whose targets don't resolve to any known human (a mistyped name, a
`channel:` target, an empty tier) posts nothing—but the engine still _advances
the timer_ as if it had called someone in, so escalation keeps moving to the next tier
instead of getting stuck forever on a broken one.

## Config: `runtime.escalation-poll-interval`

How often Jam checks waiting sessions for a tier due to call in:

```yaml
runtime:
  escalation-poll-interval: 30s   # default 30s
```

`runtime.requisitioner.escalation-poll-interval` (where it used to live) is still
read; the top-level key wins when both are set, and an invalid one stops `serve`
at startup. The engine only does anything
for a Project that has an escalation policy set.

## Setting the policy

A project's chains are in its `project.yml` in the config repo, changed by a
commit (or on the admin console's project Escalation page, on a branch:
[ui-projects.md](ui-projects.md#sections)):

```yaml
# projects/acme/project.yml
escalation:                       # the default chain, tier 0 first
  - {targets: ["user:alice", "user:bob"], timeout: 15m}
  - {targets: ["user:carol"], timeout: 1h}
escalation-by-category:           # a chain per category (see Categories above)
  infra: [{targets: ["user:sre"], timeout: 10m}]
```

* Each tier is a list of `user:<name>` targets and a positive
  `time.ParseDuration` timeout (for example `15m`, `1h`); a tier with no targets is
  refused. A chain left out reverts the Project to today's passive wait for it.
* `jam project escalation list <project>` prints the default chain (labeled
  `default`), then each configured category's chain (labeled by category
  name), each tier's index, targets, and timeout. It takes the same
  admin-client flags (`--app`/`--admin-url`/`--token`) as every other `jam`
  verb—see [operators.md](operators.md).

## Not yet (deferred)

* **Jam auto-detection**—the _implicit_ setter: Jam stamping a
  category itself (for example `infra` on an egress-wall denial or a `401`) without
  the studio calling `escalate`. Only the agent-declared setter (`escalate`,
  [earlier](#categories-routing-by-block-kind)) has shipped so far. Likewise,
  populating human tiers from CODEOWNERS or a tracker's owner/assignee field is
  not wired—tiers are set by hand today.
* **Session and room tiers**—a tier that calls another session in (an on-call
  agent) or posts into a room.
* **The reserved Attach `TierChanged` control**—the session itself gets no signal
  about its escalation state; this is the hook for a future model where it reacts
  to its own escalation tier.
* **Escalation observability**—surfacing a studio's current tier in
  `jam studio list` or the UI is a nice-to-have follow-up, not done yet.

Design rationale lives in
[`../../superpowers/specs/2026-09-14-harbor-escalation.md`](https://github.com/aethons-tools/cove/blob/main/docs/superpowers/specs/2026-09-14-harbor-escalation.md)
(the default-chain engine), for categories,
[`../../superpowers/specs/2026-09-14-harbor-escalation-categories.md`](https://github.com/aethons-tools/cove/blob/main/docs/superpowers/specs/2026-09-14-harbor-escalation-categories.md),
and for the call-in that DMs and groups replaced,
[`../../superpowers/specs/2026-10-07-intercom-slice4-escalation-call-in-design.md`](https://github.com/aethons-tools/cove/blob/main/docs/superpowers/specs/2026-10-07-intercom-slice4-escalation-call-in-design.md).
