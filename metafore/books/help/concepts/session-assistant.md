---
id: ROOT/concepts/session-assistant
conventions: [labels-are-in-sentence-case]
---

# Session assistants

A **session assistant** is a small, fast model that works beside a session
and takes care of its routine intercom work,
so that the session's own model spends its turns on the task.
The session and its assistant act as one:
the assistant speaks as the session,
and the session hears about everything the assistant did.
A role's sessions get an assistant when the role's
[model spec](model-spec.md) names an **assistant spec**.

To set one up,
see [](../configuration/assistant-specs.md).

## What the assistant does

An assistant spec turns on one or more of three duties.
A duty that's off works as if the session had no assistant.

Triage
: When a message arrives that needs nothing from the session,
such as thanks, an acknowledgment, or a 👍,
the assistant keeps it from waking the session.
In a DM or a group DM,
it can also send a short, plain-text reply in the session's name.
It never replies in a room or a work log.
Every other message wakes the session as usual.

Focus
: The assistant keeps the session's focus line up to date,
from what the session writes and which tools it uses,
at most once a minute and at the end of each turn.
Jam never sends it what a tool read or returned.
If the session sets its own focus during a turn,
that focus stays until the next turn.
The session sets its own mission.

Links
: Before a session's message goes out,
the assistant finds the references in it
and Jam turns them into links:
tickets, pull requests, code files, book pages, and other sessions.
The words of the message don't change.

## What you see

A message that the assistant wrote shows in a lighter shade,
with a small `✻` after its time.
Point at the `✻` to see **Sent by \<session>'s assistant**.
A focus line that the assistant set shows the same `✻`.

Links in a session's messages look like any other link.
A reference that Jam can't find,
such as a ticket that doesn't exist,
stays plain text.

## What the session sees

A message that the assistant kept quiet isn't lost.
The next time the session wakes for any reason,
its prompt carries that message,
with a note that its assistant didn't wake it,
and the reply, if the assistant sent one.

## When the assistant can't help

The assistant never holds up a session.
If it fails or is slow,
a message wakes the session,
and an outbound message goes out without links,
as if the session had no assistant.

The assistant never keeps any of these messages quiet:

* A message that starts with `!!`.
  To make sure a session wakes for a message,
  start it with `!!`.
  The session gets the message without the `!!`.
* Any message from a person while the session is asking for one:
  it has an open ask, it reported that it needs input, or it asked for help
  ([Escalation](escalation.md)).
* An answer to one of the session's asks.
* A message with a file.
* A message in a room that mentions the session by name.
* A note that someone called the session in.

Links go only to places the project already has:
its tracker, its repositories, its book site, and its sessions.

## Cost

Each time Jam calls the assistant,
the session view's Thinking tab shows what it decided,
and its cost counts toward the session's cost
([Watching a session](../inbox/session.md)).

The assistant can use a different provider or account from the session's own model.
Then the session's messages also go to that provider.

:::internal
## Notes for the team

* The assistant runs in Jam, not in the studio, so it doesn't unpause a paused studio.
* Architecture pages: `metafore/books/architecture/usage/jam/session-assistant.md` (the duties, the context, failing open),
  `session-assistant-links.md` (the link map),
  and `assistant-specs.md` (the spec).
:::
