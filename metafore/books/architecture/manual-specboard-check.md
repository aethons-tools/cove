---
summary: "The spec whiteboard's Check (manual/specboard/src/check.js): the book build with its change check twice (against goal and against main) from a temporary branch of the worktree, the `vale` check on the topic's pages and the docs audit, as `specboard.yml` sets them, their output as findings by file and line, and the gutter and the list that show them."
read_when: Check on a whiteboard topic lists a finding at the wrong line, misses one the gate fails on, or fails to run, or you are changing manual/specboard/src/check.js or the screen's findings.
owns: the whiteboard's Check (manual/specboard/src/check.js, its routes, the specboardcheck/ branches and manual/build/specboard-check/) and its findings on the screen. Does NOT own the rest of the whiteboard (manual-specboard.md), the marks' meaning and the gate's check on goal (manual-books.md), Vale's rules (manual-vale.md), or the docs audit (docs-asciidoc.md).
prereqs: manual-specboard.md; manual-books.md ("Goal's changes")
tier: leaf
updated: 2026-12-11
---
# Spec whiteboard: Check

:::mf-change{req=COV-661 id=3}

**Check**, in the top bar, runs what the gate on `goal` runs, in the topic's worktree, on its files as they are, edits not committed yet included:

* The book build ([](book-build.md)), with unmarked differences as errors, twice
(for an AsciiDoc book, Antora, with the playbook that `specboard.yml` names and `changes.js` set to `unmarked: error`):
once against the topic's merge base with `origin/goal`, so it checks this topic's marks,
and once against its merge base with the `main` branch, as the gate on `goal` does (`just manual-changes`).
The build reads branches, so Check first commits the worktree to a temporary branch (with an index of its own: the topic's branch and index stay as they are),
and deletes the branch after.
Against `goal`, a section of the Changes page with no change site counts only when it is this topic's.
* The `vale` check on the pages the topic changed or added since `goal`.
* The docs audit (the docs-audit skill's `docs_audit.py`, the checker the gate tests) on the folder and with the flags of the `audit` check.

Each finding has its tool, its level, and its file and line where there is one.
The build's messages come with their page and line, and so does a difference with no mark.
Errors and warnings show; Vale's suggestions don't, and the audit's warnings show only on the topic's pages.
A finding on the open page shows in the editor's gutter at its line, and edits move it until the next Check.
The list under the preview has them all, by file and line; click one to open its page at its line.
A finding with no line goes on the list only.
A tool that fails to run is a finding too.
In a studio with no headless Chrome, diagrams are neither drawn nor checked, and one finding says so; a `mermaid` fence without `alt` still fails ([](specboard-skill.md)).

Check takes about 10 s: the two builds and the other tools run at once.
A second Check of a topic while one runs waits for it;
the last result shows to everyone who opens the topic.
Run from source, it needs `manual/`'s packages, and for an AsciiDoc book the UI bundle, which `just specboard` installs; the `spec-board` skill carries them ([](specboard-skill.md)).

:::
