---
id: ROOT/inbox/composer
conventions: [labels-are-in-sentence-case]
---

# Writing a message

You write in the **composer**, the box at the bottom of a conversation.
To start a new conversation, click **New message** at the top of the rail.

![The composer in quick mode](../images/composer-quick-mode.png)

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

Type your message and press **Enter**,
or click **Send**.
To start a new line, press **Shift+Enter**.
That's the composer's quick mode;
for a longer message, switch to document mode
([Quick and document modes](#quick-and-document-modes)).

Messages are markdown, so `**bold**`, lists, links, and code blocks show formatted.
To send text exactly as typed, such as a log,
tick **Plain text** before you send.

To paste text as a code block,
press **Ctrl+Shift+V** (**⇧⌘V** on a Mac).

If the send fails,
your text stays in the box and a note says why.
A message to a session that waits for an answer wakes the session.

### Quick and document modes

The composer has two modes.
The button at its lower left shows which one you're in,
and the line next to it names the keys:

Quick
: **Enter** sends, and **Shift+Enter** starts a new line.
The composer starts in this mode.

Document
: **Enter** starts a new line.
The box is taller,
so you can write a longer message with lists and code blocks.

In both modes, **Ctrl+Enter** (**⌘↵** on a Mac) sends.

To switch modes, press **Ctrl+Shift+Enter** (**⌘⇧↵** on a Mac),
press **Insert** if your keyboard has one,
or click the mode button.
What you've typed stays in the box.
Your browser remembers your mode for every conversation.
In VS Code, the rail, conversation tabs, and session tabs each remember their own.

![The composer in document mode](../images/composer-document-mode.png)

While you type in an input method editor,
such as for Japanese or Chinese,
**Enter** picks the word you're composing and never sends,
and no key you press switches modes.

Try the [composer modes prototype](../attachments/composer-modes-prototype.html).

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
* Drafts and the draft stack are in the tab's `sessionStorage` (`me-reply:` and `me-drafts:` keys). For the composer's modes and where it keeps the mode, see `metafore/books/architecture/usage/jam/intercom-composer.md#modes`.
* Architecture pages: `metafore/books/architecture/usage/jam/intercom-ui.md` (the composer)
  and `attachments.md`.
:::
