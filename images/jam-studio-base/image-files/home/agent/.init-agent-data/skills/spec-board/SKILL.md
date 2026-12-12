---
name: spec-board
description: Use when a person asks to write or change a docs page with the whiteboard, or asks for a spec board. Runs the spec whiteboard (/opt/spec-board/bin/specboard) in the docs repository, shares it as a preview, and answers its comments.
---

# Spec board

The spec whiteboard is a server where a person and you write a change to a book's goal together:
co-edited pages, a live preview, comments, checkpoints, *Check* and *Propose*.
It ships at `/opt/spec-board/`; its command is `/opt/spec-board/bin/specboard`
(written `specboard` below).

## Running it

1. Find the root of the docs repository (its `specboard.yml`, or cove's layout without one), say `<repo>`.
   It needs an `origin` you can push to, with the `goal` and `main` branches.
   Every `specboard` command runs there: `keep_start` and alarm gates run in your workspace unless told otherwise.
2. Start the server with `keep_start`, so it keeps running while you wait:
   `keep_start(name: "specboard", workdir: "<repo>", command: "/opt/spec-board/bin/specboard --to <target> --session <your session name>")`.
   `<target>` is the conversation a topic posts to (a `send` target),
   usually where the person asked for the whiteboard.
   It serves every open topic on `127.0.0.1:4410`.
3. Call `expose(4410, "specboard")` and post the link it returns to that conversation.
4. While the server runs, keep an alarm named `specboard`:
   `alarm_set(name: "specboard", schedule: "* * * * *", gate: "cd <repo> || { echo 'specboard alarm: <repo> is not a folder: fix the gate'; exit 0; }; /opt/spec-board/bin/specboard pending")`.
   `pending` exits 0 and prints what waits for you (new comments and replies, each new *Propose*),
   1 when nothing does (and outside a repository), and 2 when it fails, so the alarm wakes you with its output.
   A wrong `<repo>` wakes you too, with the gate's message, rather than leaving the alarm asleep.
   The whiteboard posts as you, and your own posts never wake you: this alarm is how you hear it.
5. When the person is done, `keep_stop("specboard")`, `unexpose("specboard")` and `alarm_clear("specboard")`.

## Answering comments

`pending` lists each unseen comment as `<topic> <id>: <name> on <path>:<lines>: <text>`,
then the commit you last saw and the `git diff` from it.
Answer in the thread or in the conversation, edit the page, and resolve:

- `specboard reply <topic> <id> <text>`: reply in the thread as you; it does not post.
- `specboard resolve <topic> <id>`: resolve the comment.
- `specboard seen <topic> [<n>]`: mark the topic's comments and replies seen up to `<n>`, the number `pending` names (all without it).
  Until you do, they stay listed and the alarm keeps waking you.

Run them in `<repo>`. `reply` and `resolve` need the running server.

## Building a site

`specboard site --out <dir>` writes the repository's Markdown books (each folder in `books` with a `book.yml`)
as a team site from the `release`, `main` and `goal` branches, as Released, Next and Goal;
`specboard site --customer --out <dir>` writes the customer site, from `release` only, without team-only content.
Each branch is the working tree when it is checked out, else the local branch, else origin's.
It prints the build's messages and exits 1 on an error.
The repository publishes the folder; the site has no server of its own.

## Other commands

`specboard new <topic> --title <title> [--change <id>] [--to <target>]`, `tidy <topic> [--done | --abort]`,
`build` (the book build of the Markdown books, as Check runs it; `build <playbook>` for an AsciiDoc book),
and `--version`.
