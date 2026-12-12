---
summary: How the spec whiteboard commits and pushes a topic (checkpoints, their Edited-by trailers, the session's edits, merges from origin, the checkpoints file, the comments branch), and Propose with `just specboard tidy`, which squashes a topic's commits before its pull request into goal.
read_when: A whiteboard topic didn't commit or push, a checkpoint failed or credited the wrong person, someone clicked Propose, or you are tidying a topic's commits.
owns: the whiteboard's checkpoints, the specboard/<topic> comments branch pushes, Propose, and `just specboard tidy`. Does NOT own the rest of the whiteboard (manual-specboard.md) or the comments themselves (manual-specboard-comments.md).
prereqs: manual-specboard.md for topics and the screen
tier: leaf
updated: 2026-12-11
---
# Spec whiteboard: checkpoints and :mf-change[Propose]{req=COV-661 id=23}

:::mf-change{req=COV-661 id=4}

Two minutes after a topic's last edit, the server commits the topic (`<topic>: checkpoint`)
and pushes its branch,
with an `Edited-by:` trailer for each person and the session that edited since the last checkpoint.
A person's edit is typing the server writes ([Co-editing](manual-specboard-coediting.md)), **New page**, **Remove**, a dropped image, or opening the topic (its Changes section).
Every 15 s the server also compares each worktree with what it last saw,
and credits the session (`--session`) with a change to any file no edit explains
by the next comparison or checkpoint.
Before it pushes, a checkpoint merges commits that `origin` has on the branch and the topic lacks;
if they conflict, the checkpoint fails, logs the commit to merge by hand, and tries again two minutes later.
The editors not yet in a commit are kept in `.specboard/checkpoints/<topic>.json`,
so a restart loses none:
when the server starts, a topic with edits not committed, or commits not pushed, checkpoints two minutes later.
After a restart the session runs `just specboard` again, and the topics reopen from their branches.

Each checkpoint also pushes the topic's comments file, `.specboard/comments/<topic>.json`, when it exists and has changed,
as the only file (`<topic>.json`) of a commit on the branch `specboard/<topic>`,
so comments survive a restart and never enter the topic's branch.

**Propose**, in the top bar, asks for nothing and posts `<name> proposes <topic>` to the topic's conversation.
`just specboard pending` lists it once, as `<name> proposes <topic>: run just specboard tidy <topic>`.

The session then tidies the topic's commits, while the server is running:

1. `just specboard tidy <topic>` commits what is pending, pauses the topic's checkpoints,
and prints the worktree, the merge base with `origin/goal`, and a `git reset --soft` and `git commit` that squash the commits
and keep their `Edited-by:` trailers.
2. The session squashes the commits in the worktree with `git reset --soft` and `git commit` only:
a command that checks out older files, such as `git rebase -i`, shows them in the open editors ([Co-editing](manual-specboard-coediting.md)).
Edits made meanwhile stay in the worktree for the next checkpoint.
3. `just specboard tidy <topic> --done` checks the result:
if its tree differs from the one the tidy started from, it refuses (a tidy changes history, never text),
puts the branch back at the commit the tidy started from (`git reset --soft`, so the files stay as they are),
and exits 2.
Otherwise it pushes the branch with `--force-with-lease` against what `origin` had when the tidy started.
If that push fails, usually because someone else pushed meanwhile,
it puts the branch back the same way and exits 2;
the next checkpoint, due at once, merges their commits, and the session runs `just specboard tidy <topic>` again.
Either way checkpoints resume.
`just specboard tidy <topic> --abort` puts the branch back and resumes checkpoints without pushing;
the next checkpoint pushes what the tidy committed.

The session then opens the pull request into `goal` ([the goal branch](manual.md))
and requests the review.
Checkpoints after that add commits on top and update the pull request.
When it merges, the session closes the topic.

:::
