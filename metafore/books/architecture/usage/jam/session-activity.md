---
summary: The session view's activity — every message a session authored or was delivered, in every conversation (`GET /app/user/api/sessions/\{id}/activity`, paged like `read`), its turns of thinking folded between, Resume where the agent-to-agent limit is tripped, and the DM composer.
read_when: "You're using or extending the activity in a session's view: its route and paging, the thinking folds, Resume, or the composer that DMs the session."
owns: "`GET /app/user/api/sessions/\\{id}/activity`, the channel log's activity reads (`ActivitySince`, `ActivityBefore`), the session-event store's turn spans (`Turns`), the thinking folds, the Resume notice, and the session view's composer"
prereqs: session-view.md for who may open a session view and its header and pane; comms-addressing.md for the `session:` target
tier: leaf
updated: 2026-11-16
---

# A session's activity

The activity is the body of a [session view](session-view.md)
(`internal/jam/userui/api_activity.go`; the app's `web/app/src/session/ActivityList.tsx`, `TurnFold.tsx`, and `SessionPage.tsx`).
Who may read it is who may open the view
([Who may open it](session-view.md#who-may-open-it)),
and it stays after the session ends.

`GET /app/user/api/sessions/{id}/activity` is every message the session authored or was delivered,
from every kind of conversation
(`ActivitySince` and `ActivityBefore` on the channel log, `intercom.Store`),
oldest first, each with its conversation (id, kind, and label)
and whether the session wrote it.
It pages like the session's `read`:
`anchor` is `end` (the default), `start`, or `id` (with `id`),
`dir` is `forward` (the default) or `backward` from an id,
and `limit` defaults to 50, at most 500.
A page carries its first and last message ids,
and whether messages exist before and after it.
Legacy squawks from before the cutover aren't part of it.

The app shows each message under its conversation's name, a link to the conversation,
and loads earlier pages with **Load earlier**.
It refetches on the events stream's `changed`, and every 30 seconds.

## Thinking folds

A page also lists the session's turns whose thinking falls into it:
those starting from its first message up to the next page's first
(the oldest page from the beginning, the newest on to now),
across all the session's streams, at most 500
(`Turns` on `sessionevents.Store`: each turn's sequence numbers, time span, and count).
The app places each turn between the messages by time,
as one collapsed line ("Thinking · turn 3 · 10\:12\:04 · 10 events").
Opening it fetches the turn's events from the Thinking page route
with `after=` and `before=` around the turn's sequence numbers,
and shows them as narrative lines.
Thinking is never part of a search.

## Resume

A page names its conversations where the agent-to-agent limit is tripped now
(`Deps.AgentLimit`, the wake-on engine's `Tripped(conversation)`:
a session post there would wake no session).
The app says so over the composer, with **Resume**,
which posts `POST /app/user/api/conversations/{id}/resume`
([wake-on](wake-on.md#sessions-wake-sessions-up-to-the-agent-to-agent-limit) has the limit and who may press it).

## Composer

The page's composer sends to `session:<id>` (`sendTo`): the DM between the viewer and the session
([comms-addressing](comms-addressing.md)).
Once the session ends, `sendTo` is empty and the composer is gone.
`dmChannel` is that DM's channel ID, or empty while there is none yet
(`Intercom.SessionDM`, which creates none).
Never a ticket session's work log, even though that log is the session's conversation.
VS Code's session tab reports it as the open conversation
([vscode-hub](vscode-hub.md#session-tabs)).
