---
summary: What happens when a managed session's turn ends—it waits for wake conditions or ends—covering `end(reason)`, a ticket session's `report`, alarms in brief (alarms.md has them), the role's idle timeout and the agent's `idle_timeout` override, the `holding` activity, and the reasons a Wake carries into the agent's resume prompt.
read_when: You want a ticket session to report its ticket's state or a session to end itself, to be woken at a time or on a schedule (optionally gated by a check), or to be woken (or torn down) after sitting idle; or you need to know why a studio shows `holding`, what a woken agent is told about why it woke, or how Jam decides a session whose turn ended may be woken, paused, or torn down.
owns: the turn-end model, the `end`, `idle_timeout` and `report` tools and their `/end`, `/idle`, `/report` endpoints, how a ticket session finishes (blocked when ended without a final report), the role's turn-end policy (`--idle-timeout`/`--on-idle`/`--time-zone` semantics), the `holding` activity (its wake/pause/teardown semantics and the WaitSeq rule), and wake reasons (kinds, rendering, the legacy fallback). Does NOT own the `alarm_*` tools, gates, or signal filters (alarms.md), reply detection, wait-max, or warm-timeout pausing — see intercom.md.
prereqs: coves.md for Phase vs Activity; intercom.md for the wake-on engine and how a reply is detected
tier: leaf
updated: 2026-12-04
---

# Turn end

When a managed session's turn ends, it either **ends** (it called `end`) or
**waits** for something worth another turn—an inbound squawk
([wake-on](wake-on.md)), one of its
**alarms**, or its **idle timeout**—and every Wake tells the agent **why** it
was woken. A ticket session also reports its ticket's state. The design is in
the [turn-end spec](https://github.com/aethons-tools/cove/blob/main/docs/superpowers/specs/2026-10-05-turn-end-lifecycle-design.md).

## Ending a session

`end(reason)` (an intercom tool, `POST /end`) asks Jam to end the session for
good. Any session kind may call it—for example, a personal session told to "wrap it
up" does its housekeeping, then calls `end` as its last action.

* It takes effect at **turn end**: Jam tears the session down once it reports
  `waiting`. A `holding` session first finishes its background tasks (bounded by
  `BackgroundWait`).
* From the moment it is requested, the session is **never woken again**—not by
  a squawk, nor by its idle timeout. The first request's reason wins.
* A personal session's owner gets a squawk: _ended itself: \<reason>_. A standing
  or ticket session has no owner: the end is logged, and a ticket without a final
  report is first marked blocked ([below](#reporting-a-ticket)).

## Reporting a ticket

A ticket session (raised by the [Requisitioner](requisitioner.md)) owns its
ticket through merge: it works on a branch, pushes, opens the PR itself, keeps
the ticket current with `report`, and calls `end` only once its work has landed.
When it can't land the work it doesn't exit: it reports `needs-input` or
`blocked`, says why in its ticket's work log, `call_in`s who can help, and
waits—[escalation](escalation.md) brings people to it. No result file is
read.

* **`report(state, summary, pr?)`** (`POST /report`): `state` is `in-progress`,
  `in-review` (needs `pr`), `needs-input` (the question goes in `summary`),
  `blocked` or `done`. Jam records the report on the unit (`unit.reported`), and its tracker adapter moves the issue to that state ([](tracker-adapters.md#the-outbox)),
  then posts `**<state>** — <summary>` (plus `PR: <url>`) to the unit's work log as the session.
  The tracker relay mirrors that entry to the issue as a comment
  ([intercom](intercom.md)); Jam doesn't comment on the issue itself.
  A `report` counts as a message the turn sent
  ([the turn-end rule](structured-turn-end.md#the-turn-end-rule)).
  Call it whenever the state changes; it never ends the session.
* **Errors:** a session with no ticket, or bad input, is a `400`; a failed append to the unit's stream, or a failed post to the work log, is a `502`—retry.
  A retry appends and posts nothing twice:
  a report the same as the unit's last status change, from the same session, appends nothing,
  and the entry's id names the event.
  The same report after another change of state is a new report.
* **Ending without a final report:** when Jam ends a ticket session—`end`, the
  idle timeout's teardown, an operator's teardown, or a lost studio—and its
  last report is not `done` or `blocked`, Jam first records the unit as **blocked** (`unit.blocked`),
  and its tracker adapter moves the issue there with a comment saying why.
  The teardown goes ahead even if that append fails;
  once marked, the session's report is `blocked`, so a retried teardown doesn't
  mark it again.
* **Escalation** ([escalation](escalation.md)) pings people only while a
  ticket session's last report is `needs-input`—every turn ends in `waiting`,
  so waiting alone no longer means it needs someone.
* **A typical ticket:** work → `report(in-review, pr=…)` → `alarm_set` a PR-watch
  alarm whose [gate](alarms.md#gates) passes on new review comments, failing CI, a branch
  behind main, or the merge, and whose [`on`](alarms.md#alarm-signals-on) names the pull request
  and `main` → end the turn → woken within seconds when there is something
  to do → … → merged → `report(done)` → `end`.

## Alarms

An agent sets named alarms that wake it after its turn ends:
at a time, on a schedule, or when a matching signal arrives,
optionally only once a gate passes.
The tools, their limits, gates, and signal filters are in [alarms](alarms.md).

## Idle timeout

A role can give its sessions an idle timeout: `turn-end: {idle-timeout: D, on-idle: wake|teardown}` in its file in the config repo ([Roles](roster.md#roles) has the field reference).

* It is **armed when a turn ends** (the session leaves `running` for `holding` or
  `waiting`): the deadline is that moment plus the agent's override, or else the
  role's timeout. No timeout → nothing armed. A role edit applies from the next
  turn end. Jam tells the studio each deadline, which keeps its agent's process running until then ([open-episode](../jam-studio-agent/open-episode.md)).
* The agent overrides it with `idle_timeout(duration | "off", scope)` (`PUT /idle`): `scope: next` applies to the next turn end only, `always` until the
  session ends. Durations go up to `720h`.
* When the deadline passes with nothing else having woken the session:
  * **`wake`** (the default) wakes it with the `idle` reason—a paused session is
    resumed first and woken on a later tick;
  * **`teardown`** ends a `waiting` session (never a `holding` one: it waits until
    the hold is over).
* It stays armed until the session next **runs**—whatever woke it—so an
  idle wake that could not be delivered is re-sent each wake-on tick, and a
  reply pending on the same tick wakes it as a squawk instead (never both).
* With no idle deadline armed (no role timeout, or the agent turned it `off`)
  a waiting session waits indefinitely: no kind is torn down for waiting
  (`wait-max` is deprecated and ignored).

## Holding

`holding` is the Activity a studio reports when its agent's _turn has ended
but background tasks are still running_—jam-studio-agent keeps the episode open
(up to `BackgroundWait`, 30m by default) so those tasks can finish.

| | `running` | `holding` | `waiting` |
| - | - | - | - |
| Woken by a squawk | yes, between turns | yes, at once | yes |
| Paused at `warm-timeout` | no | no | yes |

* A holding studio is never paused: `docker pause` would freeze its background work.
* `holding → running` (a delivered Wake, or a background task's completion starting
  a turn) is the **same run resuming**: Jam keeps the wake baseline (`WaitSeq`), so a
  reply that landed while holding still wakes the agent. Only a run that starts from
  `waiting` (or a raise) re-baselines.
* Only the agent's own background tasks (those listed in `background_tasks_changed`)
  count: a Workflow subagent's tool calls also emit `task_notification`, but start no
  turn, so they leave the hold—and its `BackgroundWait` timer—alone.
* When the episode finally ends, the studio reports `waiting` as before.
* In `/app/user`, a holding session reads `is working in the background`.

## Wake reasons

A Wake carries a list of reasons; the agent's resume prompt names them.

| Kind | Rendered as |
| - | - |
| `squawk` | the pending messages ([structured turn end](structured-turn-end.md)), else the session kind's usual "a message may have arrived—`read`…" prompt |
| `returned` | its detail: why the last turn was returned (it ended with text it sent nowhere, or its `to` was refused)—a local wake ([the turn-end rule](structured-turn-end.md#the-turn-end-rule)) |
| `process-exited` | ``Kept process `<name>` exited (status N); last lines:``—a [kept process](structured-turn-end.md#kept-processes) (raised in the studio, not by Jam) |
| `alarm` | `Alarm "<name>" fired: <note>` (plus the gate's output, when gated); `fired on signal <source>:<subject> <what>: <note>` when a [signal](alarms.md#alarm-signals-on) fired it |
| `gate-failed` | `Alarm "<name>" gate could not run: <detail>`, with `on signal <source>:<subject> <what>` after `run` when a signal brought it due |
| `idle` | `Idle timeout: no other wake arrived.` |
| `keep-warm`, `compact-due` | the role's cache profile ([prompt-cache](prompt-cache.md)) |
| `context-changed` | nothing extra: the context-changed notice is appended separately |
| anything else | `Woken (<kind>): <detail>` |

* Wakes that arrive mid-turn coalesce into one resume prompt that carries **every**
  distinct reason; none is dropped.
* When no `squawk` is among the reasons, the prompt ends with `Continue.` instead of
  the read-your-inbox prompt; a `keep-warm` alone is the whole prompt.
* A Wake with **no** reasons (from an older Jam) gets the session kind's usual prompt, unchanged.
* `turn_end` sets a turn's ending in one call (recipient, no reply, deny, compact, end, mute, wake
  time, idle timeout)—see [`turn_end`](structured-turn-end.md#turn_end).
