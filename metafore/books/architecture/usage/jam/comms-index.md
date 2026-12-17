---
summary: Section index for the comms docs — the intercom tools and channel log, wake-on, turn end and alarms, the Jam app (`/app/user`), addressing, project members and rooms, push, Discord, whiteboards, attachments, asks and escalation.
read_when: You are working on how sessions and people talk through Jam — an agent's intercom tools, waking and ending turns, the Jam app, who may address whom, notifications, Discord, whiteboards, files, asks or escalation — and need to know which doc to open.
owns: the map of the comms docs
prereqs: INDEX.md for the rest of the jam operator docs
tier: section
updated: 2026-12-17
---
# Sessions and people talking—section index

Sessions and people talk in **channels** of Jam's channel log. An agent uses the [intercom](intercom.md) tools; a person uses the [Jam app](intercom-ui.md), Discord, or the tracker. Open the doc for your task.

| Doc | Read when |
| --- | --- |
| [intercom](intercom.md) | You want a raised studio's agent to read/send comments on its own ticket (the brokered intercom MCP), or you're wiring the `/squawks` endpoint + its `jam-studio-agent mcp` delivery, wake-on (`runtime.wake`), or running the intercom without a Requisitioner. |
| [wake-on](wake-on.md) | You need to know why a waiting studio did or did not wake on a reply or was paused, you are tuning `runtime.wake`, or sessions stopped waking each other. |
| [work-log-history](work-log-history.md) | A re-dispatched ticket's session needs the history on its work log, or you are changing `read`'s `channel` (reading a unit's log from the start) or the brief line about it. |
| [structured-turn-end.md](structured-turn-end.md) | You want to know what a woken agent is shown, why a session's reply was (or wasn't) posted or its messages committed, how an agent keeps a preview running between turns, or you're changing `turn_end`/`keep_*` or the turn-protocol switch. |
| [assistant-specs.md](assistant-specs.md) | You are authoring, listing, changing or deleting an assistant spec, naming one from a model-spec, or an assistant-spec write or delete was refused. |
| [session-assistant-links.md](session-assistant-links.md) | A reference in a session's message was or wasn't linked, a link went to the wrong place or commit, or you are changing the links duty or the link map. |
| [session-assistant-triage.md](session-assistant-triage.md) | A message didn't wake a session and you want to know why, a reply came from a session's assistant, a message starting with `!!` behaved unexpectedly, or you are changing triage. |
| [session-assistant.md](session-assistant.md) | A session's cost or Thinking tab shows an assistant call and you want to know what it was, a focus line came from a session's assistant, or you are changing the assistant's client, its context, the focus duty, its event, or how a call fails. |
| [turn-end.md](turn-end.md) | You want a ticket session to report its ticket's state or a session to end itself, to be woken at a time or on a schedule (optionally gated by a check), or to be woken (or torn down) after sitting idle; or you need to know why a studio shows `holding`, what a woken agent is told about why it woke, or how Jam decides a session whose turn ended may be woken, paused, or torn down. |
| [alarms.md](alarms.md) | You want a session woken at a time, on a schedule, or when a pull request, a branch, a ticket, or a channel changes (optionally only once a check passes), or you need to know why an alarm did or didn't fire. |
| [intercom-ui](intercom-ui.md) | You want a project member to read/reply to their studios and channels in a browser—the `/app/user` Jam app (attention-grouped rail, conversations, New message, New session, asks, the composer, unread, live refresh, the session status strip)—or you're operating it (its URLs and old-link redirects). |
| [rail-api](rail-api.md) | You are building a client on the rail's sections (`me`, `work`, `agents`, `history`), its saved order (`PUT /app/user/api/rail/order`), or its lookup of finished conversations and ended sessions (`GET /app/user/api/lookup`), changing the Jam app's rail (`web/app/src/rail`), or changing them or the `rail_orders` table. |

| [app-scope](app-scope.md) | You are building a client that shows a person's scope (the projects the Jam app shows them), changing the scope picker, or changing what a scope limits: the rail's sections, the Status tab, the Agents list, and the Config tree. |

| [work-units](work-units.md) | You are reading or changing what Jam records about a unit of work (its workers, pull requests, and last reported state), its tables, or `GET /app/user/api/work/{key}`. |
| [pr-watcher](pr-watcher.md) | You are changing how Jam watches a unit's pull requests or merge requests, how it reads their CI and reduces it to one result, what it posts to the work log, or what it costs a connection's rate limit (`prWatcher`, `cmd/jam/relay_prs.go`). |
| [intercom-composer](intercom-composer.md) | You are writing or changing how a person sends a message in the Jam app—Send, its keys, Plain text, the saved reply, the draft stack, or attaching a file. |
| [session-card.md](session-card.md) | You are reading or changing a session's status card (rail row and extension Session Status pane)—its state and pill, counts, context bar, mission/focus, sparkline—or its data and live refresh. |
| [session-colors.md](session-colors.md) | You want to know why a session or studio window has the color it has, or you are changing the session palette, its assignment, the `session_colors` table, or where the color shows (title bar, bubbles, composer, card icon). |
| [session-activity.md](session-activity.md) | You're using or extending the activity in a session's view: its route and paging, the thinking folds, Resume, or the composer that DMs the session. |
| [session-view.md](session-view.md) | You're using or extending a session's view in `/app/user`—who may open it, its header and actions, the Previews (View here)/Artifacts/Status/Thinking pane (what the agent thinks and does), its per-session layout memory, or who sees a session's cost. |
| [push.md](push.md) | You want Jam to send push notifications to members' phones and desktops—`jam push keygen`, the VAPID credential, `runtime.push`, the push-service egress hosts—or a member asks about the Notifications menu item (missing, `Blocked`, the iOS Home Screen rule), what buzzes them, lock-screen previews, the app badge, or sign-out on a shared device. |
| [push-delivery.md](push-delivery.md) | You're debugging push delivery (`push:relay` open, `push: send refused`, a subscription vanished, a late or missing push) or extending the `/app/user/push/*` routes (key, subscriptions, focus) or the endpoint allowlist. |
| [comms-addressing](comms-addressing.md) | You want a studio's agent to send to someone other than its own ticket (a named human or a channel), or you're granting/scoping who a studio may address, or managing a Project's members and rooms. |
| [ids](ids.md) | You are showing a name, a short id (`blb_aa1032`) or a full id to a person or a session, taking an id as input, adding a kind of id, or a short id doesn't resolve. |
| [project-members](project-members.md) | You are adding or changing a project's members or rooms, linking a user's login, OIDC identity or tracker/Discord account, using `jam user\|account\|connection\|room`, or a members or rooms change was refused. |
| [discord](discord.md) | You are setting up a human's Discord inbox or binding them to their Discord user id (a member's `delivery` in the config repo, `account add --connection discord --uid`), setting a project's chat service, or a Discord reply was routed or attributed (to a member vs a display name) differently than you expected. |
| [whiteboards.md](whiteboards.md) | You want people and agents to sketch together on a shared canvas in a conversation—board access, per-element merge, sync routes, the board_* agent tools, the server-side renderer, and the board editor in the Jam app. |
| [attachments](attachments.md) | You want people or agents to share files (screenshots, logs, PDFs) in a conversation, you're setting up the attachments bucket (Garage/S3/R2), or an upload or download is refused—upload → reference → access-checked download, `attach`/`fetch`. |
| [asks](asks.md) | You want an agent to ask people a question with answers to pick from (approve, choose A/B/C) and get the answer through `read`—the `ask`/`amend`/`withdraw`/`asks` tools, who may answer, and how open asks count as asking for a person. |
| [escalation](escalation.md) | You want a waiting session that asked for a person to actively reach people—configuring a Project's ordered, category-keyed escalation tiers (messaged in a dm or group with the session) + per-tier timeouts, the `escalate(category)` tool, and operating the resident escalation engine. |
