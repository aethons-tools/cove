---
summary: The user area under `/app/user` — the Jam app, a single-page web app where a person reads and replies to their intercom channels (and their legacy History), in a rail of Me, Work, and Agents, with New message, asks, attachments, whiteboards, per-(participant,channel) unread and a live status strip for the sessions in each conversation. It reads the user area's JSON API (`/app/user/api/`) and refreshes live over an SSE signal stream (`GET /app/user/events`), with a 30 s poll as fallback.
read_when: You want a project member to read/reply to their studios and channels in a browser (not via the Discord/tracker relays), or you're operating the `/app/user` area — what it shows, its URLs, asks and copy controls, unread, membership, the live refresh, or the session status strip. The composer is in intercom-composer.md.
owns: what the `/app/user` user area shows and does—the rail's place in it (its sections are rail-api.md), the conversation view, New message, New session, asks in a conversation, copy controls, membership controls, unread and mark-read, the live refresh and fallback poll, its URLs and old-link redirects, and the session status strip and how it maps session state to a status
prereqs: ../../web-app.md for how the app is built and served; session-events.md for the event stream the status strip derives from; ui.md for the `/app` login and who counts as a user; intercom.md for the squawk Log + wake-on; coves.md for the session phases and activity the "Needs you" treatment reflects; escalation.md for asking for a person
tier: leaf
updated: 2026-12-21
---

# The user area (`/app/user`)

A **project member** reads and replies to their intercom channels in the _Jam
app_, a single-page web app served under `/app/user`, rather than through the
Discord/tracker relays. It is the human analog of a studio agent's `/squawks`
tools: the same durable squawk Log, seen from the human's side. It sits behind
the `/app` gate, which admits a roster member—see
[ui.md](ui.md#signing-in-one-login-one-principal). How it's built, served and
tested: [web-app](../../web-app.md).

## URLs

| URL | Shows |
| - | - |
| `/app/user/` | the rail, no conversation open |
| `/app/user/c/<channel>` | a conversation (a session's conversation adds its header and pane, [session-view.md](session-view.md)) |
| `/app/user/s/<session>` | a [session view](session-view.md): its header, its pane, and its activity in every conversation |
| `/app/user/w/<key>` | a [unit of work's page](work-units.md#the-page) (`<key>` URL-escaped, so a GitHub `owner/repo#<n>` is one segment) |
| `/app/user/new` | New message |
| `/app/user/boards/<id>` | a [whiteboard](whiteboards.md) |
| `/app/user/p/<project>/status` | a project's [status view](status-page.md#the-page): its tickets by status on the project's map (`/app/user/p/<project>` redirects to it) |

Old links still work: the old Inbox's `/app/user/?c=<channel>` (with `&board=`
or `&tab=`) redirects to the new form, and `/app/next/…` (the app's preview
address) redirects to `/app/user/…`. Any other path says "Nothing here." with a
link back.

## What it shows

The page carries the shared app title bar (logo, `{display name} Jam`, tabs,
principal menu; see [ui.md](ui.md)) with **Inbox** current.

* **Left rail—`Me`, `Work`, and `Agents`**, then **History (before the upgrade)** collapsed,
  with **New message** (and **New session**) in its header:
  what each row shows, the **All**/**Unread** filter, and reordering are in
  [rail-api](rail-api.md#how-the-clients-show-it).
  Each row carries its conversation kind (`kind`: `dm`, `group`, `room`, `work`, or `session`);
  a `dm` or `group` is labelled with the others in it.
  Leaving a project takes its channels away at once.
* **The open conversation:** a header with its name, its project, and its kind
  (**DM**, **group**, **room**, or **work**; an archived session channel an older Jam made reads **agent**),
  then its messages (the viewer's own on one side) with
  day dividers and **Load earlier** for older pages, a **"Needs you"** chip
  when a session in it asked for a person or is blocked, the **Open asks**
  panel, the session status strip, and a composer. Each message renders per
  its [media type](intercom.md#media-type-markdown-or-plain-text): markdown
  as sanitized HTML, plain text as-is with its whitespace. A message with a `by: assistant` part (`application/vnd.jam.by+json`, `{"by": "assistant"}`; the conversation API returns it as the message row's `by`) shows in a lighter shade of the session's color, with `✻` after its time and the tooltip **Sent by \<session>'s assistant**; a focus line the assistant set (the card's `focus_by`, [session-card](session-card.md)) shows the same `✻` on the status card ([assistant-specs](assistant-specs.md)). A wide code block
  scrolls sideways inside its bubble. It opens at the latest message; a new
  message scrolls into view only if you were already at the bottom, and Send
  always scrolls there.
* **Copy controls:** hovering a message (or tabbing to it) shows **Text** and
  **Markdown** beside the sender: what the bubble shows, or the body exactly as
  sent; a note says whether it copied. Each code block has a copy icon for
  just the code.
* **New message:** a picker of who to start a conversation with in the
  person's projects (`GET /app/user/api/recipients`, `userui.newMessageOptions`):
  other members, marked **person** (click one for a `dm`, or tick several for a `group`, all of one project);
  the live sessions they may reach, marked **agent** (a standing or ticket session; a personal session only if they started it or
  are already in a `dm` with it), whose message goes to the `dm` with the session;
  the project's units of work, marked **work**, each with **Log** (post to its work log)
  and, while the unit has a live worker they may reach, **Worker** (a `dm` with the agent working on it now);
  and rooms.
  The `to` forms are in [intercom-composer](intercom-composer.md).
* **New session:** start a [personal session](personal-sessions.md#starting-one-from-the-inbox)
  of a role, with an optional first message, and land in its conversation.

**Writes are same-origin only.** Every `/app/user` write is refused (`403`)
unless its `Origin` (or `Referer`) is the page's own host or one of
[`ui-origins`](serve.md)—the same check as `/app/admin` writes—so another
site, a sibling subdomain included, can't post as you.

## Asks

A session's [ask](asks.md) renders as a **card** where it was asked: the
question, a button per option (with its detail), **Other…** and a comment box.
The card renders the question as markdown:
the API's `questionHtml` is sanitized HTML from `squawkrender`, like a message body.
Option labels and details are plain text.
An answer is `409` if the ask changed since the card loaded (`review the new
version`) or was already answered (`already answered by alice: …`), `403` if
it isn't yours to answer. An answered card collapses to `✓ alice chose …`, a
withdrawn one says so, an amended one is marked _edited_, and an ask for
someone else (`of`) is read-only, `for carol`. Its later events are one-line
system notes. **Discuss** starts a reply about the ask: the reply carries
`reply_to` and shows a **re:** chip linking the card. The **Open asks** panel
preceding the messages lists the conversation's open asks.
It shows each question as one line of plain text (`questionLine`),
with the markdown markers stripped.
So do the **re:** chip, the composer's **Replying about** line and the `re:` line
**Discuss** puts in an empty box, and a session pane's **Asks** list.

The composer—sending, keys, saved reply, draft stack and attachments: [intercom-composer](intercom-composer.md).

## Membership controls

The conversation header offers **Join** (a room or a work log the person can see but
isn't in), **Leave** (one they're in) and **Call in…** (the
project's people not yet in it, and the live sessions they may reach,
[membership](intercom.md#channel-membership)).
A room's header also lists its current members (`Conversation.members`),
people first, each session marked **(agent)**
([sessions in rooms](intercom.md#sessions-in-rooms)).
A `dm` and a `group` have none, because their members are fixed.
The rules are the intercom's
([membership](intercom.md#channel-membership)).

## Unread and refresh

* **Unread** is a per-(participant, channel) cursor. Showing a conversation
  marks it read up to its latest message (forward only); unread is the
  person's deliveries after it. The rail and the app badge count the open
  conversation as read from the moment it's shown.
* **Refresh is live:** the app holds an SSE stream (`GET /app/user/events`).
  It carries payload-free signals—`changed` (the squawk Log grew, a unit of work changed, or the person saved their app scope),
  `presence` (a session's status changed, or what its status
  [card](session-card.md#freshness) shows; at
  most one per 250 ms, the last always sent; it refetches the rail too), `board` (a whiteboard changed), and `books` (an import changed the books of a project the person is a member of)—and one event with
  content, `event: notify`: the viewer's own notification, as a push would
  show it ([VS Code](vscode-notifications.md)); the web app
  ignores it. The app refetches what each names through the API, which checks access again. A
  reconnect refetches too, and a **30 s poll** covers state that appends
  nothing and a dropped stream. A half-typed reply is never touched.
* The stream's `changed`, `board`, `books`, and phase or activity `presence` signals come from the
  [signal hub](signal-hub.md)'s `intercom`, `board`, `books`, and `studio` signals:
  every writer of the channel log (agent send, relay ingress, the user
  area, Jam's notices) publishes one, in-process or through the hub alike.
  `presence` for a session's events stays in-process (`sessionevents.Presence`).
  A saved app scope's `changed` stays in-process too: it goes only to that person's own open streams.
  With neither the Log nor presence configured, `/app/user/events` answers
  `204` and the app just polls.

## Session status

Each session that is a member of the open conversation gets one line:
**`<name> is <status>`** (or **`<name> needs you`**). The name is the session's
declared name, else its actor id. Busy states show animated dots; idle, paused
and done are dimmed; needs you and blocked use the attention color. A session
whose turn ended is **idle**: it needs you only once it asks.

| Status | When |
| - | - |
| starting / recovering | the session is raising / being re-raised after it was lost |
| preparing its kit image—_\<step>_ | it is raising or recovering and its manager reports building exactly the kit image its raise builds ([kit-prepare progress](studio-managers.md#activities)), for example `building step 7/12`; it wins over starting and recovering |
| paused | it is idled |
| needs you | it is waiting (live or paused) and asked for a person since it was last woken; this wins over paused |
| idle | it is waiting without having asked (its turn ended) |
| blocked / done | its reported activity says so (this and the two preceding win over its events) |
| thinking | its latest event began a turn, was a thinking block, or was a tool result |
| running **\<Tool>** | its latest event was a tool call |
| writing | its latest event was assistant text |
| idle | its turn finished (`result`) |
| working | live, but no event seen since Jam started |

Terminating, lost, and gone sessions are left out. The status comes from the
session's phase and activity plus its [session events](session-events.md),
summarized by an in-memory tracker every published event passes through
(`sessionevents.Presence`, fed via `Hub.Observe`). The strip shows only the
status and a **tool name**; event content is for the people who may open the session's view,
in its Thinking tab ([Sensitivity](session-events.md#sensitivity)). After a restart a running session reads "working" until its next event.

## Enabling it

The user area is always mounted; reaching it takes a login that names a roster
member (or a loopback [`dev-identity`](serve.md)—see
[ui.md](ui.md#signing-in-one-login-one-principal)). Its conversations come from
the channel log, which is always available. A Jam built without the app bundle
answers "not built" ([web-app](../../web-app.md)). Phone and desktop
notifications, and the app badge: [push.md](push.md).

## Not yet

* **Per-participant push filtering:** every signal reaches every connected
  participant, who then refetch only what they may see.
* **Multi-process Jam:** each serve process gets every signal through its own hub subscription,
  but session-event `presence` is still each process's own.
* **A project-grouping toggle** (the read-model already carries the tags).
