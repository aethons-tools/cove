---
summary: "How the spec whiteboard's editors and the session edit a request at once: each open slot and each page the request adds a Yjs document synced over /sync/<id>/… (y-websocket), selections on a page in the books as awareness, the server's 500 ms write, the watcher that merges the session's file edits, reconnects, and the limits."
read_when: Two editors of a whiteboard slot or new page disagree, an edit is lost or shows twice, the session's file edits don't show in the editors, or you are changing manual/specboard/src/cosync.js or the editor's sync.
owns: the whiteboard's co-editing and file sync (manual/specboard/src/cosync.js). Does NOT own the rest of the whiteboard (manual-specboard.md) or how `request.yml` is written (manual-specboard-marks.md).
prereqs: manual-specboard.md
tier: leaf
updated: 2026-12-13
---
# Spec whiteboard: co-editing

Each open slot's text, in a change's panel, and each open page the request adds, is a Yjs document on the server,
synced to each editor over a WebSocket (`/sync/<id>/slot/<slot>` for a slot, `/sync/<id>/<path>` for a page; y-websocket),
where `<id>` is the request's.
A page in the books is never typed in: it renders from its as-is text and the slots ([](manual-specboard-marks.md)).
Its WebSocket, `/sync/<id>/<path>` too, carries only awareness: everyone's selection on the rendered page, which shows under their name.
Edits merge character by character, so two people never overwrite each other.
The server writes the merged text 500 ms after the last edit:
a page to its file, and a slot to its request's `request.yml` ([Slots](manual-specboard-marks.md#slots)).
The anchors the server places in a page in the books are written to the file at once.

The session edits the same files with its own tools.
The server watches the directory of each open page, and the request's directory:
when a file changes on disk and its text differs from what the server last wrote,
the server diffs the two and applies the difference to the document as the session's edit,
so it shows in every editor and merges with typing in flight.
For `request.yml`, it diffs each slot's text, and the title and changelog line.
The server writes a file by renaming a whole new file over it, so no reader sees it half written.
What a checkpoint merges from `origin` ([Checkpoints](manual-specboard-checkpoints.md)) shows in the editors too,
credited to no one.
A page or slot that no one has had open for a minute leaves the server's memory,
and is read from disk when someone opens it again.
An editor that reconnects to a server that restarted, or let its document go, loads it again
rather than merging its old copy back in;
while it is offline, it is read-only, so no typing is lost that way.
A page whose file is gone from disk (removed or renamed by the session) is not written until the file comes back,
and a slot that is gone from `request.yml` closes in every editor.
**Close** writes the request's pending edits first, and closes the request in every editor;
**Remove** closes the page in every editor, and **Drop** the slot.
The server refuses a WebSocket whose `Origin` is not its own host.

## Limits

* The server reads the file just before it writes it;
a session edit that lands between the two is lost.
* An editor on a page whose file is gone shows no sign of it;
what it types is lost if the file does not come back before the page leaves the server's memory.
* An edit the session makes while a checkpoint merges from `origin` is credited to no one.
