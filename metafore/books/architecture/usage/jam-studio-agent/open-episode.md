---
summary: "How jam-studio-agent keeps an agent episode's process running after a turn ends, until the session's idle deadline: the `IdleTimeout` and `IdleDeadline` Attach messages, when an open episode closes, and how wakes, session controls, connector refresh, and pausing treat one."
read_when: You are building or debugging what a studio does between turns, need to know why a woken agent did or did not start a new `claude` process, or are changing the idle timeout or the Attach stream's control messages.
owns: the open episode (a live process between turns), the `IdleTimeout` and `IdleDeadline` control messages, the rules that close an open episode, and how wakes, `Interrupt`, `Compact`, `Clear`, and connector refresh act on one. Does NOT own the idle timeout itself (jam/turn-end.adoc), episodes, holds, and session controls in general (attach.md), or pausing (jam/wake-on.adoc).
prereqs: attach.md for episodes and session controls; ../jam/turn-end.md for the idle timeout and wake reasons
tier: leaf
updated: 2026-11-18
normative: true
---

# Keeping an episode open until the idle deadline

An episode whose process stopped as soon as its turn was over
would make every wake start a new process with `claude --continue`,
which starts its MCP servers and reloads the conversation before the agent can answer;
a `keep-warm` wake ([prompt cache](../jam/prompt-cache.md#keeping-it-warm)) would pay that again every `ttl`.
Nothing requires the process to stop before the session's idle timeout (Linear COV-368),
so jam-studio-agent keeps it running.
An **open episode** is one whose process keeps running between turns, until the idle deadline.

## The idle timeout and deadline

Jam tells jam-studio-agent about the session's idle timeout
([idle timeout](../jam/turn-end.md#idle-timeout))
with two new `ControlDown` messages on the Attach stream.
Each push of a message replaces that message's last push.
A jam-studio-agent that predates them ignores them,
so its episodes end at the turn's end;
so does any jam-studio-agent that has received no `IdleTimeout`.

* `IdleTimeout{ms}`: the timeout that applies at the next turn end,
  in milliseconds, `0` for none.
  That is the role's timeout, or the agent's `idle_timeout` override when one applies to that turn end.
  Jam MUST send it first on every Attach stream and each time that value changes,
  including when an override is set during a turn.
* `IdleDeadline{at}`: the armed deadline, a Unix time in milliseconds, `0` for none.
  Jam MUST send it each time it arms, changes, or disarms the deadline
  while the session is `holding` or `waiting`.
  Jam MUST NOT push the deadline it clears when a turn starts:
  jam-studio-agent drops its deadline itself when it starts a turn,
  so a late push can't close an episode that should stay open.

Jam sees a role edit's new timeout on its next reconcile tick, and pushes it then.
It pushes the deadline at every turn end, `0` included, so a studio never keeps one from an earlier turn,
and a stream that attaches while a deadline is armed gets it right after its first messages.

## Keeping it open

When a turn ends with no background task outstanding,
jam-studio-agent sets its deadline to the turn's end plus the last `IdleTimeout`,
keeps stdin open while that deadline is in the future,
and reports `waiting`.
With an `IdleTimeout` of `0`, or none received, it closes stdin at once.
Jam arms its own deadline only after it receives the report,
so the agent's deadline is a little earlier than Jam's,
and Jam's `IdleDeadline` push then replaces it.
A [hold](../jam/turn-end.md#holding) whose tasks finish is kept open the same way;
a hold whose `BackgroundWait` elapses closes stdin.

jam-studio-agent MUST close an open episode's stdin when:

* its deadline passes;
* Jam pushes an `IdleDeadline` of `0`, or one already past;
* a wake needs a new episode ([Wakes into an open episode](#wakes-into-an-open-episode));
* someone presses **Clear** ([Session controls on an open episode](#session-controls-on-an-open-episode)).

Closing ends the episode as any episode ends:
the process exits, and the next wake starts a new one.
A teardown cancels an open episode's run, as it cancels any run.
A studio that restarts has no open episode; its next wake starts one with `--continue`.

An open episode is `waiting`, so Jam pauses its studio at the `warm-timeout`
as it pauses any waiting studio
([wake-on](../jam/wake-on.md));
`docker pause` freezes the idle process, and it carries on when the studio resumes.
The agent's deadline timer is frozen with it,
so the deadline may have passed by the time a wake resumes the studio.
That wake needs a new episode ([Wakes into an open episode](#wakes-into-an-open-episode)).

## Wakes into an open episode

A wake that reaches an open episode MUST be written to its stdin as the resume prompt,
as a wake is while holding,
unless it needs a new episode.
It needs one when:

* the deadline has passed, whichever side saw it first:
  the wake's reasons include `idle`,
  or the agent's deadline is past when the wake arrives (for example, after its studio was paused);
* the connector or the model spec changed since the episode started.
  Before writing a wake into an open episode,
  jam-studio-agent re-fetches the connector (`GET /connector`),
  as it re-fetches the session context
  ([session-context](../jam/session-context.md#refresh)).

For a wake that needs a new episode, jam-studio-agent closes stdin,
waits for the process to exit,
and starts the next episode with `--continue` and that wake,
so the new episode picks up the current connector and model spec.
A failed connector fetch keeps the open episode, as a failed fetch keeps the last connector before a spawn.

`keep-warm` and `compact-due` wakes are written into an open episode like any other wake,
so keeping the cache warm starts no process.

## Session controls on an open episode

* **Interrupt** is ignored as `not in a turn`, as it is between turns.
* **Compact** is written into the open episode at once, as it is while holding;
  no maintenance episode runs.
  The episode stays open afterward, until the deadline.
* **Clear** closes the open episode, then applies as it does while waiting:
  the next episode starts without `--continue`
  ([session controls](attach.md#session-controls-interrupt-compact-clear)).
