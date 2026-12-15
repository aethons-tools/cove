---
id: ROOT/inbox/composer
conventions: [labels-are-in-sentence-case]
---
# Writing a message

You write in the **composer**, the box at the bottom of a conversation.
To start a new conversation, click **New message** at the top of the rail.

:mf-change[![The composer](../images/composer-box.png)]{req=COV-801 id=4}

## Starting a conversation

**New message** lists everyone you can write to, grouped by project:

* People, marked **person**.
Click one for a DM.
For a group DM, tick the boxes of several people in one project,
then click **Message** and their names.
* Live agents, marked **agent**. Your message goes to a DM with the agent.
* Units of work, marked **work**.
Choose **Log** to post to the work log,
or **Worker** to DM the agent working on it now
([Reaching the work](../concepts/work.md#reaching-the-work)).
* Rooms, marked **room**.

Type in the search box to filter the list,
then click a name.

![The New message list](../images/composer-new-message-list.png)

The page then says **New message** and who it is to.
Write your message and send it.
The Inbox then opens the conversation.
If a DM or group DM with the same people exists already,
your message goes into it.

![A new message to bob](../images/composer-new-message.png)

If your Jam lets you start your own sessions,
**New session** is next to **New message**
([Watching a session](session.md)).

## Sending

:::mf-change{req=COV-801 id=1}
Type your message and press **Ctrl+Enter** (**⌘↵** on a Mac),
or click **Send**.
Enter starts a new line.
:::

Messages are markdown, so `**bold**`, lists, links, and code blocks show formatted.
To send text exactly as typed, such as a log,
tick **Plain text** before you send.

To paste text as a code block,
press **Ctrl+Shift+V** (**⇧⌘V** on a Mac).

If the send fails,
your text stays in the box and a note says why.
A message to a session that waits for an answer wakes the session.

::mf-insert{req=COV-801 id=5}

## Drafts

What you type is kept for each conversation,
so you can switch to another one and come back.
It stays in this browser tab only, and Jam never gets it.

To put a draft aside and write something else first,
press **Ctrl+↓** (**⌘↓** on a Mac).
The box clears, and a chip shows how many drafts you put aside.
When you send, the last draft comes back into the box.
To get it back sooner, empty the box and press **Ctrl+↑** (**⌘↑**),
or click the chip.

## Attachments

If your Jam has attachments on,
the composer has a **📎** button.
To attach files, do one of these:

* Click **📎** and pick files.
* Paste a screenshot into the box.
* Drag files onto the composer.

Each file uploads at once, as a chip with its progress.
Click **✕** on a chip to remove the file.
**Send** waits until all files are uploaded.
You can send files with no text.
If Jam refuses a file, for example because it is too large,
its chip says why, and the file is not sent.

Attachments also work in a new message.

:::internal

## Notes for the team

* The composer is `web/app/src/composer/Composer.tsx`;
New message is `web/app/src/compose` (`RecipientPicker`, `NewMessage`, route `/app/user/new?to=…`).
* A send is `POST /app/user/api/messages`
(`to`: a channel id, `user:<id>`, `chat:user:<id>,user:<id>…`, `session:<actor>`, or `worker:<key>`);
uploads are `POST /app/user/uploads`.
* Drafts and the draft stack are in the tab's `sessionStorage` (`me-reply:` and `me-drafts:` keys).
* :mf-insert{req=COV-801 id=6}
* Architecture pages: `metafore/books/architecture/usage/jam/intercom-ui.md` (the composer)
and `attachments.md`.

:::
