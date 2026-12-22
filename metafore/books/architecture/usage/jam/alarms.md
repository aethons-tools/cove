---
summary: Alarms a managed session sets to be woken after its turn ends — `alarm_set`/`alarm_clear`/`alarm_list` and their `/alarms` endpoints, one-shot or cron in the role's time zone, the limits and firing rules, gates (a shell command run in the cove; `RunGate`/`GateResult`), and `on` filters that bring an alarm due at once on a matching signal-hub signal.
read_when: You want a session woken at a time, on a schedule, or when a pull request, a branch, a ticket, or a channel changes (optionally only once a check passes), or you need to know why an alarm did or didn't fire.
owns: the `alarm_*` tools and their `/alarms` endpoints, the alarm limits and firing rules, gates (`RunGate`/`GateResult`), and alarm signal filters (`on`). Does NOT own what happens at turn end (turn-end.md) or the signal format (signal-format.md).
prereqs: turn-end.md for how a turn ends and what wakes a session; signal-format.md for what a signal names
tier: leaf
updated: 2026-12-09
---

# Alarms

An agent sets named alarms that wake it after its turn ends
([turn-end](turn-end.md))—for example, a custodian
with several duties at different times, or "wake on a review of this PR."

| Tool | Endpoint | |
| - | - | - |
| `alarm_set(name, schedule, note?, gate?, on?)` | `PUT /alarms/{name}` | set, or replace the same name |
| `alarm_clear(name)` | `DELETE /alarms/{name}` | `404` if absent |
| `alarm_list()` | `GET /alarms` | name, schedule, note, gate, `on`, next fire time, whether fired, last gate result, last matching signal |

* **`schedule`** is an RFC 3339 time (fires once; future, within 366 days) or a
  5-field cron expression or descriptor (`*/5 * * * *`, `@daily`), evaluated in
  the role's time zone (`turn-end.time-zone` in its file, IANA name, default UTC). A
  recurring alarm may fire at most once a minute (`@every 10s` and 6-field cron
  are refused). **`note`** (≤ 1000 bytes) is what the wake tells the agent.
* **Limits:** 20 alarms per session; names are lowercase letters, digits, `-`
  and `_` (≤ 64). Anything invalid is a `400` and nothing is stored.
* **When they fire:** only once the session's turn is over (`holding` or
  `waiting`); an alarm due while it is `running` waits for the turn to end. A
  paused session is resumed first and woken on a later tick. No catch-up: a cron
  alarm whose matches were missed (for example, Jam was down) fires once.
* **Delivery:** a fired alarm stays pending—its wake is re-sent each wake-on
  tick—until the session next runs; then a one-shot alarm is removed and a cron
  alarm waits for its next match. One wake carries a pending reply and every
  fired alarm together, and an alarm wake pre-empts the idle timeout.

## Gates

A **gate** is an optional shell command that decides whether a due alarm wakes
the session—for example, a `*/5 * * * *` alarm with gate `gh run view --exit-status`
wakes the agent only once CI is green, at no turn cost while it isn't.

* When the alarm comes due (the session `holding` or `waiting`; a paused one is
  resumed first, and re-paused by the usual warm-timeout afterwards), Jam asks
  jam-studio-agent over the Attach stream to run it: `sh -c <gate>` in the agent's
  workspace with the agent's environment, killed after **60 s**, stdout+stderr
  capped at **4 KiB**. No agent turn is spent.
* **exit 0** → the alarm fires and the wake includes the gate's output.
* **timed out, exit 126/127 (not executable / not found), or no result** within
  60 s + 30 s grace (an older jam-studio-agent, a dropped stream, a Jam restart) → the
  alarm fires as **`gate-failed`**, and the wake says what went wrong, with the
  output. A broken gate never silently never-fires.
* **any other exit** → not yet: a cron alarm waits for its next match; a
  one-shot alarm is dropped.
* One run per alarm at a time; replacing or clearing the alarm drops a run in
  flight. `alarm_list` shows the latest gate result (`pass`, `failed`,
  `not-yet`, exit, output). Gates are at most 4096 bytes.

## Alarm signals (`on`)

An alarm's **`on`** lists the [signals](signal-format.md) that make it come due at once,
besides its `schedule`.
A PR-watch alarm can then check every hour and still wake within seconds of a review or a CI result:

```
alarm_set(name: "pr", schedule: "@hourly",
          gate: "./pr-gate.sh 812",
          on: ["unit:COV-812 ci.changed,pr.reviewed", "github:aethons-tools/cove@main push"])
```

To watch its own pull request, a session names its unit, as here:
the unit's events are what Jam made of the tracker's webhooks, each once,
and a CI result is one event however many check runs it took.
A `github` or `gitlab` entry that names a unit's PR still works.

* **The match.** Each entry is `<source>:<subject>[ <what>,…]`;
  a signal matches the alarm when it matches any entry:
  | Entry | Matches a signal whose |
  | - | - |
  | `github:<owner/repo>` | `repo` is it |
  | `github:<owner/repo>#<n>` | `repo` is it, and `number` is `n` or `numbers` holds `n` |
  | `github:<owner/repo>@<ref>` | `repo` is it, and `ref` is `ref` |
  | `linear:<TEAM>`, `linear:<KEY-n>` | `team`, or `issue`, is it |
  | `gitlab:<group/project>` | `project` (the full path, subgroups and all) is it |
  | `gitlab:<group/project>#<iid>` | `project` is it, and `number` is `iid`: `gitlab:acme/ops/board#12` |
  | `intercom:<channel>` | `channel` is it |
  | `studio:<session>` | `session` is it |
  | `gitlab:<group/project>!<iid>` | `project` is it, and `mr` is that merge request: `gitlab:acme/ops/app!7`, and its merge request pipelines; a branch pipeline names no merge request, so to wake on its CI, name the unit |
  | `unit:<key>`, `unit:<wrk id>` | `unit` is that unit: by its issue's key (`unit:COV-812`, `unit:acme/app#12`) or its id |

  The optional `<what>` list narrows an entry to those GitHub or GitLab `event` names
  (`issues.labeled`, `issue_comment`),
  Linear `type` names, `studio` activities, or unit event kinds (`unit:COV-812 ci.changed`),
  optionally with `.<action>` (`pull_request_review.submitted`, `check_suite.completed`)
  ([the blocks](signal-format.md#the-blocks)).
  Matching is case-insensitive.
  A `unit` entry's `<what>` is a whole event `kind`: `ci.changed` has no action part.
* **What a match does.** The alarm comes due now:
  it waits for the turn to end, then its gate runs,
  and the alarm fires only if the gate passes.
  An alarm without a gate fires on every matching signal.
  A gate that doesn't pass on a signal's run keeps the alarm as it was,
  one-shot or cron:
  only a run at the alarm's own `schedule` drops a one-shot alarm.
  A cron alarm's next scheduled match is unchanged;
  a one-shot alarm that fires on a signal is removed.
* **At most once a minute.** After a signal makes an alarm due,
  further matches wait until a minute after that gate run,
  then count once.
* **The schedule is the backstop.** `schedule` stays required,
  so an alarm still fires if a signal is lost or the hub is down.
* **Limits:** at most 8 entries, each at most 200 bytes, no `*`.
  An entry that doesn't parse is a `400`, and nothing is stored.
* **What a session may name.** A `github`, `linear` or `gitlab` entry MUST name a repository, team, or project
  on one of its project's connections (its Requisitioner's tracker or `pull-requests`):
  a `pull-requests` connection names no repositories, so any repository is on it,
  and a GitHub Issues tracker without one is on its own repository only;
  a `gitlab` entry, the project of its GitLab Issues tracker,
  or with `!<iid>`, any project on its `pull-requests` connection, as a `github` entry may;
  a `unit` entry, a live unit in its own project;
  an `intercom` entry, a channel the session is a member of, by its id or short id (`chn_aa0042`);
  a `studio` entry, a live session in its own project: its id or short id.
  Anything else is a `400`.
  Jam checks membership again when a signal matches,
  so a session that has left a channel no longer wakes on it,
  and a `github`, `linear` or `gitlab` signal counts only when its `connection` is one of the project's.
* **What an agent learns.** A matching signal tells the agent nothing beyond its gate's output and the wake:
  the wake names the signal's source and subject (`github:aethons-tools/cove#812 pull_request_review.submitted`),
  never more of the signal.
