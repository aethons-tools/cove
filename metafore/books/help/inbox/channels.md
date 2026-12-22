---
id: ROOT/inbox/channels
conventions: [labels-are-in-sentence-case]
---

# Reading and replying

The **Inbox** is where you read and answer your [conversations](../concepts/intercom.md).
Open it from the **Inbox** tab in the title bar.

The rail on the left lists your conversations.
The conversation you open fills the rest of the page.

![The Inbox, with the ops room open](../images/channels-inbox.png)

## The rail

The rail has three sections:
**`Me`**, **Work**, and **Agents**.
If your Jam was upgraded from the old message log,
**History (before the upgrade)** below them shows those old conversations.
You can only read them.
Click its heading to show them.
The rail looks the same in the Jam app and in VS Code.

![The rail and its three sections](../images/channels-rail-sections.png)

### `Me`

**`Me`** lists the conversations you take part in that are alive:
your DMs and group DMs,
the rooms you're in,
and the work logs you follow.
Each is one compact row:

* its name;
* for a DM with an agent, the agent's status, such as **working** or **idle**;
  otherwise, its kind;
* a dot when it needs you:
  an agent in it asked for a person or is blocked,
  or it has an open ask you can answer;
* the number of unread messages.

Drag a row to put it where you want it.
The toggle at the top of **`Me`** shows **All** your conversations,
or only those that are **Unread** or need you.

A DM with an agent leaves **`Me`** when the agent ends.
Finished conversations are kept;
to read them, look them up
([Looking up](#looking-up)).

### Work

**Work** lists the units of work in your projects
that an agent is working on now
([Units of work](../concepts/work.md)):
the ticket's key and title,
its worker and the worker's status,
and the number of unread entries.
Click the row to open the unit's page,
with its work log
([Seeing the work](../concepts/work.md#seeing-the-work)),
or the worker to open its session view.

### Agents

**Agents** lists the active sessions whose session view you can open,
as status cards:
the name, what it's doing, its mission, and its open asks.
Click a card to open the session's view
([Watching a session](session.md)).
Drag a card to put it where you want it;
a new session joins at the bottom.

Your order of **`Me`** and **Agents** is saved for you,
so the Jam app and VS Code show the same order,
on any device.

The rail's **`Me`**, **Work**, and **Agents** sections show only what's in your scope
([Choosing which projects you see](../start/signing-in.md#choosing-which-projects-you-see)).

The rail plays a sound when a conversation starts to need you
or gets new messages.
You can change the sounds under **Sounds…** in your account menu.

### Looking up

The box at the top of the rail looks up
the conversations that finished
and the sessions that ended.
Type a name, a ticket's key, or words from a message.
While you type,
the results take the place of the rail's sections;
clear the box to get them back.

![The rail looking up login, with ACME-40's finished work log open](../images/channels-lookup.png)

The results come in two groups:

Finished conversations
: DMs with an agent that ended,
group DMs you left,
rooms that were archived,
and the work logs of units of work that are done.
Each shows when it finished and why.

Ended sessions
: Sessions that ended whose session view you may open
([Watching a session](session.md)).

Click **Conversations** or **Sessions** to narrow the results to one group,
or **All** to show both.
When a message matches,
the result shows that message,
with the words you typed highlighted.

Click a finished conversation to read it.
You can't post to it.
Click an ended session to open its view.

You find only what you may read:
the conversations you took part in or may read,
and the sessions whose view you may open.

## Opening a channel

Click a row to open its conversation.
The header shows the conversation's name, its project, and its kind:
**DM**, **group**, **room**, or **work**.

The messages show oldest first, with a line for each day.
The page opens at the newest message.
If older messages exist, **Load earlier** at the top shows them.
Your own messages are on the right.
A message from a session has the session's color on its left edge.
A message that the session's [assistant](../concepts/session-assistant.md) wrote is lighter,
with a small `✻` after its time.

![A session's message with links, and its assistant's reply to thanks](../images/channels-assistant-reply.png)

Notes from Jam, such as `alice called in carol`, are a short line in the middle.

Point at a message to copy it:
**Text** copies what you see,
and **Markdown** copies the message exactly as it was sent.
A code block has its own copy button.
A file in a message shows as a link that downloads it.
An image shows small. Click it to open it full size.

Below the messages, one line for each session in the channel says what it is doing,
such as `spider is running Bash` or `spider needs you`.
The [composer](composer.md) is at the bottom.

When a session in the channel needs you,
the header shows **Needs you**.
The open asks of the channel show preceding the messages
([Answering asks](asks.md)).

## Unread

When you open a channel,
Jam marks it read up to its newest message.
A message that arrives while you look at the channel is read too.
If the browser tab is in the background, nothing is marked read until you come back.

The Inbox updates live.
New messages, unread counts and session status change without a reload.

## Joining, leaving, and calling in

The header has the controls for who is in the conversation:

* **Join** shows on a room or a work log that you can see but are not in.
* **Leave** shows on one you are in.
  DMs and group DMs have neither, because their members are fixed.
* **Call in…** lists the people of the project who are not in the conversation,
  and the live agents you can reach.
  Pick one and click **Call in**.
  An agent you call into a room wakes only for messages that mention it.

A room's header also lists its members,
with its agents marked **(agent)**.

![The header of a work log you are not in, with Join](../images/channels-join.png)

You also join a room or a work log when you post in it.

:::internal
## Notes for the team

* The Inbox is the web app under `/app/user/` (`web/app/src/rail`, `conversation`).
  A conversation is `/app/user/c/<channel>`.
  The old Inbox's `?c=` links redirect.
* The rail is `GET /app/user/api/rail`'s sections (`web/app/src/rail/RailSections.tsx`, shared with the VS Code rail);
  the saved order is `PUT /app/user/api/rail/order`.
* Looking up is `GET /app/user/api/lookup` (`web/app/src/rail/Lookup.tsx`; the app only, not yet the VS Code rail),
  built by COV-409; its interface is `metafore/books/architecture/usage/jam/rail-api.md#looking-up`.
  A finished conversation's `Conversation.finished` says why; it has no composer, and a post to it is `409`.
* The header shows the conversation kind (`dm`, `group`, `room`, `work`);
  an archived session channel an older Jam made reads **agent**.
  Jam archives them at serve start (`Intercom.Reconcile`): their members can still read them, and they take no posts.
* Live refresh is the `/app/user/events` stream, with a 30-second poll as fallback.
* Architecture page: `metafore/books/architecture/usage/jam/intercom-ui.md`.
* Screenshots: the mock Inbox in `web/app/src/shots/mocks.ts`.
:::
