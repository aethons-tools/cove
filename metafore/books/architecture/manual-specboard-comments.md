---
summary: "The spec whiteboard's line comments (manual/specboard/src/comments.js): anchoring with Yjs relative positions and finding the text again in a reloaded page, the margin and the list, replies and Resolve, .specboard/comments/<topic>.json, the post to the topic's conversation, and how the session reads them: `just specboard pending`, `seen`, `reply` and `resolve`."
read_when: A whiteboard comment is in the wrong place, posts twice or never, the `specboard` alarm wakes you with comments, you are answering them, or you are changing manual/specboard/src/comments.js or the screen's comments.
owns: the whiteboard's comments (manual/specboard/src/comments.js, .specboard/comments/, .specboard/seen/) and the comment lines of `just specboard pending`, `seen`, `reply` and `resolve`. Does NOT own the rest of the whiteboard, the specboard alarm or the specboard/<topic> branches (manual-specboard.md), or the Yjs documents (manual-specboard-coediting.md).
prereqs: manual-specboard.md
tier: leaf
updated: 2026-12-10
---
# Spec whiteboard: comments

:::mf-change{req=COV-661 id=5}

Select lines and click **Comment**.
A comment is anchored to its text:
two Yjs relative positions, the start of its first line and the end of its last,
in the page's Yjs document ([Co-editing](manual-specboard-coediting.md)).
So it moves with every edit, typed or made on disk, and text typed just outside its lines stays outside.
A page that loads again from its file (after a restart, or when nobody had it open) is a new document:
there each comment finds its text again, the place nearest its old lines, or else keeps its old line numbers.
It shows in the editor's margin and in the list beside the preview;
clicking it in the margin shows it in the list, and clicking it in the list selects its lines.
Replies thread under it, and **Resolve** closes the thread and hides it.

Comments live outside the worktree, in `.specboard/comments/<topic>.json`:
each comment's file, lines, text and anchors, its replies, and who resolved it.
Each checkpoint pushes the file to the branch `specboard/<topic>` ([Checkpoints and Propose](manual-specboard-checkpoints.md)).

A new comment or reply from a person posts to the topic's conversation, once,
as `<name> on <path>:<lines>: <text>` (lines `3` or `3-5`),
sent by the session through Jam's `/squawks` with the studio's identity token.
When the post fails, the comment is kept, the screen says why, and nothing tries again; `pending` still lists it.

The session reads them with `just specboard pending`, which lists, for each topic,
each comment and reply from a person that the session has not marked seen, as `<topic> <id>: <name> on <path>:<lines>: <text>` (with `(a reply)` after the id for a reply),
then the commit the session last saw, with the `git diff` from it
(before the session marks any, the commit the topic branched from `goal` at).
They stay listed, and the `specboard` alarm ([](manual-specboard.md)) keeps waking the session, until it marks them seen.
The session answers in the thread or in the conversation, edits, and resolves:

* `just specboard reply <topic> <id> <text>` replies in the thread as the session (`--session`), and does not post.
* `just specboard resolve <topic> <id>` resolves it.
* `just specboard seen <topic> [<n>]` marks the topic's comments and replies seen up to `<n>`, the number `pending` names
(all, without it), and records the topic's commit now as the one it last saw, in `.specboard/seen/<topic>.json`.
A reply that came after the list stays new.

`reply` and `resolve` go through the running server:
a request that comes over loopback with `x-specboard-by: session` and without `X-Jam-User` is the session's.
Plain edits wake nobody.

:::
