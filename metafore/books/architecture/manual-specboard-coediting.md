---
summary: "How the spec whiteboard's editors and the session edit one page at once: each open page a Yjs document synced over /sync/<topic>/<path> (y-websocket), the server's 500 ms write, the watcher that merges the session's file edits, reconnects, and the limits."
read_when: Two editors of a whiteboard page disagree, an edit is lost or shows twice, the session's file edits don't show in the editors, or you are changing manual/specboard/src/cosync.js or the editor's sync.
owns: the whiteboard's co-editing and file sync (manual/specboard/src/cosync.js). Does NOT own the rest of the whiteboard (manual-specboard.md).
prereqs: manual-specboard.md
tier: leaf
updated: 2026-12-10
---
# Spec whiteboard: co-editing

:::mf-change{req=COV-661 id=6}

Each open page is a Yjs document on the server,
synced to each editor over a WebSocket (`/sync/<topic>/<path>`; y-websocket).
Edits merge character by character, so two people never overwrite each other.
The server writes the merged text to the file 500 ms after the last edit.

The session edits the same files with its own tools.
The server watches the directory of each open page:
when a file changes on disk and its text differs from what the server last wrote,
the server diffs the two and applies the difference to the page's document as the session's edit,
so it shows in every editor and merges with typing in flight.
The server writes a page by renaming a whole new file over it, so no reader sees it half written.
What a checkpoint merges from `origin` ([Checkpoints](manual-specboard-checkpoints.md)) shows in the editors too,
credited to no one.
A page that no one has had open for a minute leaves the server's memory,
and is read from disk when someone opens it again.
An editor that reconnects to a server that restarted, or let its page go, loads the page again
rather than merging its old copy back in;
while it is offline, it is read-only, so no typing is lost that way.
A page whose file is gone from disk (removed or renamed by the session) is not written until the file comes back.
**Close** writes the topic's pending edits first, and closes the topic in every editor;
**Remove** closes the page in every editor.
The server refuses a WebSocket whose `Origin` is not its own host.

## Limits

* The server reads the file just before it writes it;
a session edit that lands between the two is lost.
* An editor on a page whose file is gone shows no sign of it;
what it types is lost if the file does not come back before the page leaves the server's memory.
* An edit the session makes while a checkpoint merges from `origin` is credited to no one.

:::
