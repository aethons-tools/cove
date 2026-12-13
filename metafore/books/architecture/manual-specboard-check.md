---
summary: "The spec whiteboard's Check (manual/specboard/src/check.js): what the gate runs on a request, in its worktree: `just request check`, the book build with the request applied, the `vale` check on the request's text, and the docs audit, as `specboard.yml` sets them; their findings by page or slot and line, and the gutter, the panel and the list that show them."
read_when: Check on a whiteboard request lists a finding at the wrong line or slot, misses one the gate fails on, or fails to run, or you are changing manual/specboard/src/check.js or the screen's findings.
owns: the whiteboard's Check (manual/specboard/src/check.js and its routes) and its findings on the screen. Does NOT own the rest of the whiteboard (manual-specboard.md), the request findings (metafore-requests.md), the book build (book-build.md), Vale's rules (manual-vale.md), or the `audit` check's settings (specboard-skill.md).
prereqs: manual-specboard.md; metafore-requests.md for the findings
tier: leaf
updated: 2026-12-13
---
# Spec whiteboard: Check

**Check**, in the top bar, runs what the gate runs on a request, in the request's worktree, on its files as they are, edits not committed yet included:

* `just request check` ([The commands](metafore-requests.md#the-commands)): the findings about this request, and any `error` in the repository, since an error fails the gate.
A `decision` about this request, such as a stale slot or a conflict, is a warning: the request can merge with it, but not be applied.
* The book build ([](book-build.md)) with the request and the requests in its `after` applied, as `just manual --requests <id>` builds it,
so a link that names no page, a directive the books don't use, or a Mermaid error in the request's text is a finding.
* The `vale` check on the request's text: each page it changes, with the request applied, and each page it adds.
Vale skips `metafore/requests/`, so Check writes those pages to a temporary folder in their book, checks them there, and deletes the folder after.
* The docs audit (the docs-audit skill's `docs_audit.py`) on the folder and with the flags of the `audit` check, when `specboard.yml` sets one.

Each finding has its tool, its level, and its place where there is one: a page and its line, or a slot and its line.
A finding at a line of a page with the request applied goes to the line it came from:
in a slot's text, the slot and the line there;
anywhere else, the page's own line.
Errors and warnings show; Vale's suggestions don't.
A finding on the open page shows in the page's gutter, beside the text its line renders,
and one in a slot also in the slot's panel, at its line;
edits move it until the next Check.
The list on the side has them all, by page and line; click one to open its page or slot at its line.
A finding with no line goes on the list only.
A tool that fails to run is a finding too, as is the request tooling still running after 10 minutes.
In a studio with no headless Chrome, diagrams are neither drawn nor checked, and one finding says so; a `mermaid` fence without `alt` still fails ([](specboard-skill.md)).

Check takes about 10 s: the build and the other tools run at once.
A second Check of a request while one runs waits for it;
the last result shows to everyone who opens the request.
Run from source, it needs `manual/`'s packages, which `just specboard` installs; the `spec-board` skill carries them ([](specboard-skill.md)).
