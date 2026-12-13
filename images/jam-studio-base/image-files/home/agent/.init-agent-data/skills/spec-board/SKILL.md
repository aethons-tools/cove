---
name: spec-board
description: Use when a person asks to write or change a docs page with the whiteboard, or asks for a spec board. Runs the spec whiteboard (/opt/spec-board/bin/specboard) in the docs repository and shares it as a preview, where you and the person write a request together.
---

# Spec board

The spec whiteboard is a server where a person and you write a request together:
a change to the books in `metafore/books/` that hasn't landed yet, in `metafore/requests/<id>/`.
It shows each page rendered with the request applied, where both of you place changes and type their text at once,
and checkpoints the request to its branch, `manual/request-<id>`.
It ships at `/opt/spec-board/`; its command is `/opt/spec-board/bin/specboard`
(written `specboard` below).

## Running it

1. Find the root of the docs repository, the one with `metafore/books/`, say `<repo>`.
   It needs an `origin` you can push to, with a `main` branch.
   Every `specboard` command runs there: `keep_start` runs in your workspace unless told otherwise.
2. Start the server with `keep_start`, so it keeps running while you wait:
   `keep_start(name: "specboard", workdir: "<repo>", command: "/opt/spec-board/bin/specboard serve --session <your session name>")`.
   It serves every open request on `127.0.0.1:4410`.
   It posts to no conversation: the person talks to you in the conversation.
3. Call `expose(4410, "specboard")` and post the link it returns where the person asked for the whiteboard.
4. When the person is done, `keep_stop("specboard")` and `unexpose("specboard")`.

## Requests

- `specboard new <id> --title <title> --changelog <line>` starts a request on a new branch from `origin/main`.
  The id is the request's parent issue, such as `COV-700`.
- `specboard open <id>` opens a request from its branch, or from `main`.

The server keeps each open request in a worktree under `.specboard/worktrees/<id>/`.
Edit the request's files there with your own tools; the server credits the edits to `--session`.

## Proposing

The board has no button to propose a request: the person tells you when it is ready.
With the server running:

1. Merge `origin/main` into the request's branch in its worktree, and commit the merge.
2. `specboard tidy <id>` commits what is pending, pauses the request's checkpoints,
   and prints the `git reset --soft` and `git commit` that squash its commits.
3. Squash with those commands only: a command that checks out older files shows them in the open editors.
4. `specboard tidy <id> --done` pushes the result, or exits 2 and puts the branch back;
   `specboard tidy <id> --abort` puts the branch back without pushing.

Then open the request's pull request to `main` and request its review.

## Building a site

`specboard site --out <dir>` writes the repository's books as a team site from the `release` and `main` branches;
`specboard site --customer --out <dir>` writes the customer site, from `release` only, without team-only content.
It prints the build's messages and exits 1 on an error.
The repository publishes the folder; the site has no server of its own.

## Other commands

`build` (the book build of the books, with requests applied, as Check runs it)
and `--version`, which prints the versions of the packages it carries.
