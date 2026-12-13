---
summary: "How the spec whiteboard commits and pushes a request's branch (checkpoints, their Edited-by trailers, the session's edits, merges from origin, the checkpoints file), and how the session proposes a request when a person says it's ready: the merge from `origin/main`, `just specboard tidy`, which squashes its commits, and the pull request to `main`."
read_when: A whiteboard request didn't commit or push, a checkpoint failed or credited the wrong person, a person says a request is ready to propose, or you are tidying a request's commits.
owns: the whiteboard's checkpoints, `.specboard/checkpoints/`, proposing a request, and `just specboard tidy`. Does NOT own the rest of the whiteboard, its requests and their branches (manual-specboard.md), or the co-editing that the checkpoints credit (manual-specboard-coediting.md).
prereqs: manual-specboard.md for requests, their branches, and the screen
tier: leaf
updated: 2026-12-13
---
# Spec whiteboard: checkpoints and proposing

Two minutes after a request's last edit, the server commits the request (`<id>: checkpoint`)
and pushes its branch, `manual/request-<id>`,
with an `Edited-by:` trailer for each person and the session that edited since the last checkpoint.
A person's edit is typing the server writes ([Co-editing](manual-specboard-coediting.md)), an anchor placed or dropped,
**New page**, **Remove**, a dropped image, a change to the request's title or changelog line, or opening the request (its `request.yml`).
Every 15 s the server also compares each worktree with what it last saw,
and credits the session (`--session`) with a change to any file no edit explains
by the next comparison or checkpoint.
Before it pushes, a checkpoint merges commits that `origin` has on the branch and the request lacks;
if they conflict, the checkpoint fails, logs the commit to merge by hand, and tries again two minutes later.
The editors not yet in a commit are kept in `.specboard/checkpoints/<id>.json`,
so a restart loses none:
when the server starts, a request with edits not committed, or commits not pushed, checkpoints two minutes later.
After a restart the session runs `just specboard serve` again, and the requests reopen from their branches.

The board has no button to propose a request.
A person tells the session in the conversation that the request is ready,
and the session proposes it, while the server is running:

1. The session merges `origin/main` into the request's branch in its worktree, and commits the merge.
2. `just specboard tidy <id>` commits what is pending, pauses the request's checkpoints,
and prints the worktree, the merge base with `origin/main`, and a `git reset --soft` and `git commit` that squash the commits
and keep their `Edited-by:` trailers.
3. The session squashes the commits in the worktree with `git reset --soft` and `git commit` only:
a command that checks out older files, such as `git rebase -i`, shows them in the open editors ([Co-editing](manual-specboard-coediting.md)).
Edits made meanwhile stay in the worktree for the next checkpoint.
4. `just specboard tidy <id> --done` checks the result:
if its tree differs from the one the tidy started from, it refuses (a tidy changes history, never text),
puts the branch back at the commit the tidy started from (`git reset --soft`, so the files stay as they are),
and exits 2.
Otherwise it pushes the branch with `--force-with-lease` against what `origin` had when the tidy started.
If that push fails, usually because someone else pushed meanwhile,
it puts the branch back the same way and exits 2;
the next checkpoint, due at once, merges their commits, and the session runs `just specboard tidy <id>` again.
Either way checkpoints resume.
`just specboard tidy <id> --abort` puts the branch back and resumes checkpoints without pushing;
the next checkpoint pushes what the tidy committed.

The session then opens the request's pull request to `main`, which adds `metafore/requests/<id>/` and the request's anchors ([](metafore-requests.md)),
and requests the review.
Checkpoints after that add commits on top and update the pull request.
When it merges, the request is on `main`, and the session closes it on the whiteboard.
