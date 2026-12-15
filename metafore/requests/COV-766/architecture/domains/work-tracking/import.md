---
summary: The one-time import that turns a project's open issues in Linear, GitHub Issues, or GitLab Issues into Jam's own work items, and switches the project's tracker off.
read_when: You are moving a project off an issue tracker, or changing `jam units import`.
owns: "`jam units import` and what it carries over. Does NOT own the events it appends (events.md) or the work item's identity and keys (stream.md)."
prereqs: events.md for `created` and the events it appends
tier: leaf
updated: 2026-12-14
normative: true
---
# The import from an issue tracker

Jam keeps no issue tracker.
A project that used one moves its open issues into Jam once, with `jam units import <project>`,
then its `requisitioner` block drops its tracker.

## What it carries over

For each open issue in the project's tracker scope, and each done or canceled issue that an open one is blocked by,
the import MUST append to a native work item:

* `created`, with the issue's key, title, body, priority, labels, `dispatch` and `class` (from the label prefixes), as the issue had them;
* `blockers_added`: a `depends-on` blocker for each issue it is blocked by, once every work item it names exists,
and a `needs-planning` blocker when the issue is in a backlog or triage state;
* each comment, as a work-log entry whose actor is the comment's author (`directory.author`), at the comment's time;
* `completed` or `canceled` for a done or canceled blocker.

An issue that already has a work item (a tracker-backed one) becomes native in place:
its `ref` is dropped, and its events and log are kept.
An imported work item keeps its key, so a target or a link that names `COV-812` still reaches it;
a new work item's key continues from the project's highest number.

## Running it

The import reads through the project's tracker connection,
once, and appends at most one `created` per issue key,
so running it again appends nothing it already appended.
It prints each issue it imported and each it skipped, with why.
After it, the project's `requisitioner` block names no tracker,
and Jam reads and writes no issue tracker for it.
