---
summary: The composer of a conversation in the `/app/user` Jam app — how a message is sent, its quick and document modes, its keyboard shortcuts, the saved reply, the draft stack and attachments.
read_when: You are writing or changing how a person sends a message in the Jam app — Send, ⌘↵ or ⌘⇧V, quick or document mode (Enter, ⌘⇧↵, Insert, `jam-composer-mode`), Plain text, the saved reply, the draft stack (⌘↓/⌘↑), or attaching a file — or a send or upload from it behaved unexpectedly.
owns: the `/app/user` composer — the send path, keys, modes, saved reply, draft stack and attachments
prereqs: intercom-ui.md for the Jam app around it
tier: leaf
updated: 2026-12-16
---

# The composer in the Jam app

The composer sits below an open conversation in the [Jam app](intercom-ui.md); a person writes and sends messages with it.

* **Sending** posts `{to, body}` through the participant send path
  ([intercom](intercom.md)): `to` is the open channel, or for New message
  one of these:
  `user:<id>` (the `dm` with that person),
  `chat:user:<id>,user:<id>…` (the `dm` or `group` with those people, in the first project all of them are members of),
  `session:<id|label>` (the `dm` with that live session; a session view's composer always sends this),
  a unit of work's log id (its **Log**),
  or `worker:<key>` (its **Worker**: the `dm` with the unit's current worker; `409` with `code: "no-worker"` when it has no live worker).
  The intercom decides whether the person may
  post there and who hears it.
  A finished conversation has no composer, and a post to it is `409`
  ([rail-api](rail-api.md#looking-up)). A reply to a waiting studio **wakes it** exactly
  as a relayed reply does ([wake-on](wake-on.md)).
  Messages are markdown; tick **Plain text** to send one as `text/plain`. A
  message is trimmed at both ends.
* **Keys:** in **quick** mode, the default, Enter sends;
  in **document** mode, Enter inserts a newline
  ([Modes](#modes)).
  In both modes, **⌘↵** (Ctrl+Enter off a Mac) sends and Shift+Enter inserts
  a newline. **⌘⇧V** (Ctrl+Shift+V) pastes as a fenced code block on its own
  lines, its fence longer than any backtick run in the text; it rides the
  browser's own paste-as-plain-text shortcut, so no permission prompt. VS
  Code's webview swallows that shortcut, so there the pane reads the clipboard
  instead.
* **Saved reply:** what you type is kept per conversation in the tab's session
  storage, so it survives switching conversations; a send or emptying the box
  clears it. It never leaves the browser.
* **Draft stack:** **⌘↓** (Ctrl+↓) pushes the draft onto a per-conversation
  stack and clears the box; sending pops the top draft back, cursor and all;
  **⌘↑** or the "↩ N stacked drafts" chip pops by hand. A pop never overwrites
  text in the box. Stacks live in session storage, never sent to Jam.
* **Attachments** (with [attachments](attachments.md) on): **📎**, **paste**
  (a screenshot) or **drag-and-drop**. Each file uploads at once as a chip with
  progress and ✕; Send waits until they finish, then sends their refs (the text
  may be empty). A refused upload says why on its chip. In the stream, images
  show as thumbnails that open full size; other files as a download chip.
  New message attaches files too.

## Modes

A composer is in **quick** mode, its default, or **document** mode,
where the box is taller.
**⌘⇧↵** (Ctrl+Shift+Enter), **Insert** on a keyboard that has one,
or the mode button at the composer's lower left
switches modes and keeps the text.
The mode button reads **Quick** or **Document**,
and is highlighted in document mode.
A hint line beside it names the current mode's keys,
and **Send** shows no shortcut.
Document mode doesn't change the box's left edge,
which shows the session's color in a session's conversation
([session-colors](session-colors.md)).

The mode is kept in `localStorage` (`jam-composer-mode`),
so one mode holds for every composer in that browser.
In VS Code, each webview kind
(`jam.rail`, `jam.conversationTab`, `jam.sessionTab`)
has storage of its own, so each keeps its own mode.
No key event with `isComposing` set (an input method editor's)
sends or switches modes.
