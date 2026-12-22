---
summary: "The session assistant's triage duty—whether an inbound message wakes the session: where it runs in the wake-on check, what the assistant gets and answers (wake or quiet, with an optional reply), the cases Jam never asks about, the `!!` bypass, the reply's rules, and what the session sees of a quiet message."
read_when: A message didn't wake a session and you want to know why, a reply came from a session's assistant, a message starting with `!!` behaved unexpectedly, or you are changing triage.
owns: the triage duty in the wake-on check, the triage result and its cache, the `!!` bypass and its stripping, the assistant's reply, and the line a quiet message adds to a wake batch. Does NOT own the client, the context, the cost record or failing open—see session-assistant.md; nor who wakes—see wake-on.md.
prereqs: session-assistant.md for the assistant; wake-on.md for who wakes
tier: leaf
updated: 2026-12-10
---

# Session assistant triage

Triage decides whether an inbound message wakes the session.
It runs in the [wake-on](wake-on.md) check,
after Jam has found that the message would wake the session
([who wakes](wake-on.md#who-wakes-depends-on-the-conversations-kind)) and that the
[agent-to-agent limit](wake-on.md#sessions-wake-sessions-up-to-the-agent-to-agent-limit) doesn't hold it,
and before the message counts as a reply past `WaitSeq`.
The model call runs on its own worker, so a check for other sessions doesn't wait for it;
the message's own wake waits at most `timeouts.triage`,
and a call that hasn't returned 2 seconds past it wakes the session anyway.

The assistant gets the message,
the conversation's last 10 messages before it,
the session's mission and focus,
and answers with one **triage result**:

* **Wake.** The message wakes the session, exactly as without an assistant.
* **Quiet.** The message stays in the session's inbox but doesn't wake it.
  The result can carry a short **reply**.

The assistant is told to answer **quiet** only for a message that needs nothing from the session:
thanks, an acknowledgment, a greeting, or an emoji.
Jam doesn't ask the assistant, and the message wakes, in each of these cases:

* The session is [asking for a person](escalation.md#when-it-opens-waiting-and-asking-for-a-person)
  (a `needs-input` report, an open ask, or an `escalate` since its last wake),
  and the message is from a person or an account.
* The message starts with `!!` ([Bypassing the assistant](#bypassing-the-assistant-)).
* The message answers one of the session's asks (it carries an ask `answer` part),
  even when that answer closed the session's last open ask.
* The message is a call-in notice, or has an attachment.
* The message is in a room and mentions the session.

Nor does it ask for a session whose messages are muted,
or about a `keep` or `release` reply to one of a personal session's nags.
From the session's owner, Jam acts on that reply and doesn't wake the session;
from anyone else, it wakes the session as an ordinary reply
([wake-on](wake-on.md)).

Jam caches results in memory, by session and message `seq`,
so a later check doesn't call the model again.
After a Jam restart, a message is triaged again.
A **quiet** message never advances `WaitSeq`:
the session wakes for the next message that needs it, or for any other wake reason.
A running or holding session isn't woken for a quiet message,
so it isn't coalesced into the resume prompt.

## Bypassing the assistant: `!!`

A message whose body starts with `!!`, after any leading whitespace,
goes straight to the session: triage doesn't run, and it wakes the session as without an assistant.
The stored message keeps the `!!`, so the conversation shows what was typed.
When Jam delivers it to any session, in a wake batch or through `read`,
it strips the `!!` and one space after it.
It does this for every session, with or without an assistant,
so a sender doesn't need to know which sessions have one.
A plain-text message is stripped the same way.

## The reply

A reply is posted only in a `dm` or a `group`,
never in a room or a work log,
which can be mirrored to a tracker or to Discord.
Jam posts it as the session, with `content_type: text/plain` and the `by` part
([session-assistant](session-assistant.md#the-marks-it-leaves)),
at most once per message,
and drops it, keeping the result quiet, when it is over 280 characters,
or holds a URL, an `@`, or a line break.
Jam resolves no mentions in it, and it never wakes another session
or counts toward the agent-to-agent limit.

## What the session sees

A quiet message stays past the commit cursor,
so the next [wake batch](structured-turn-end.md#delivery-messages-in-the-wake) shows it,
with one more line after the body:
`[your assistant didn't wake you for this; it replied: "…"]`,
or `[your assistant didn't wake you for this]`.
`read` marks it with `"quiet": {}`,
or with `"quiet": {"reply": "…"}` when the assistant replied.
